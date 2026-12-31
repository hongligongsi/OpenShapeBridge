// IfcOpenShell C++ 桥接层：通过 CGO 直接链接 IfcOpenShell 0.7.1 静态库（LGPL-3.0，
// 以外部进程库形式静态链接，未修改其源码），把 IFC 的参数化 / B-Rep 几何
// 精确转换为 OCCT TopoDS_Shape，再复用 occt_bridge.cpp 的共享写出 helper。
//
// 为什么需要这一层：内置轻量 IFC-SPF 解析器（ifc.go）只能提取「已经三角化 / 面片化」的几何
// （IFCTRIANGULATEDFACESET / IFCPOLYGONALFACESET / IFCFACETEDBREP），遇到只含
// 参数化定义（IfcExtrudedAreaSolid、IfcBooleanResult 等）的 IFC 只能如实报错。
// IfcOpenShell 在 OCCT 内核里逐实体求解参数化几何，覆盖全部常规构件，是 BIM 行业事实标准。
//
// 单位约定：IfcOpenShell 内部统一以「米」工作（无论 IFC 文件用毫米还是米），settings 不开
// CONVERT_BACK_UNITS 时 as_compound() 返回米制坐标。本项目 STEP 输出统一为 mm，
// 因此对每个构件整体做 ×1000 的 BRepBuilderAPI_Transform（Copy=true，非刚体变换必须复制）。
//
// schema 覆盖：本机构建（scripts/build-ifcopenshell.ps1）只编译 IfcGeom_ifc2x3 / IfcGeom_ifc4
// 两个几何实现——两者覆盖了工程实践中绝大多数 IFC 文件；全 schema 编译会产生 12 份巨型模板代码，
// MinGW g++ 并行编译极易内存耗尽。其他 schema（IFC4X1/4X2/4X3...）在 iterator_implementations()
// 注册表里查不到，这里主动检测并返回 E_IFC_SCHEMA，由上层回退轻量解析器或给出明确提示，
// 而不是抛出难以理解的内部异常。
//
// 错误码约定与 occt_bridge.cpp 一致：失败时往 err 缓冲区写入简短错误码字符串，
// Go 侧（ifcopenshell.go）据此映射为面向用户的中文错误。
//
// 编译开关 OSB_NO_IFCOPENSHELL：IfcOpenShell + Boost 静态库链接负担较重（全 schema
// 几何实现），Linux/Docker 构建默认不带（build-linux.sh 检测 IFCO_ROOT 缺失时定义
// 此宏），此时导出 stub 返回 E_IFC_UNAVAILABLE，Go 侧收到后自动回退轻量 IFC-SPF
// 解析器，功能降级但不失效。
#ifndef _USE_MATH_DEFINES
#define _USE_MATH_DEFINES
#endif
#include <cmath>
#include <cstring>
#include <exception>
#include <string>
#include <thread>

static void ifs_set_err(char* err, int errLen, const char* msg) {
  if (!err || errLen <= 0 || !msg) return;
  std::strncpy(err, msg, static_cast<size_t>(errLen - 1));
  err[errLen - 1] = '\0';
}

#ifdef OSB_NO_IFCOPENSHELL

// stub：未链接 IfcOpenShell 的构建（Docker / 无 IFCO_ROOT 的 Linux）。统一错误码，
// Go 侧 ifcOpenShellError 映射为「精确内核未编译」并回退轻量解析器。
extern "C" {

// 供启动横幅 / 能力接口判断当前二进制是否真的链接了 IfcOpenShell 精确内核（stub 构建返回 0）。
int ifcopenshell_available(void) { return 0; }

int ifcopenshell_to_step(const char*, const char*, int* stats, char* err, int errLen) {
  if (stats) { stats[0] = 0; stats[1] = 0; }
  ifs_set_err(err, errLen, "E_IFC_UNAVAILABLE");
  return 8;
}

int ifcopenshell_preview_stl(const char*, const char*, int*, char* err, int errLen) {
  ifs_set_err(err, errLen, "E_IFC_UNAVAILABLE");
  return 8;
}

} // extern "C"

#else // OSB_NO_IFCOPENSHELL

#include <ifcparse/IfcFile.h>
#include <ifcgeom_schema_agnostic/IfcGeomIterator.h>
#include <ifcgeom_schema_agnostic/IfcGeomElement.h>
#include <ifcgeom_schema_agnostic/IfcGeomIteratorSettings.h>

#include <TopoDS_Shape.hxx>
#include <TopoDS_Compound.hxx>
#include <BRep_Builder.hxx>
#include <BRepBuilderAPI_Transform.hxx>
#include <TopExp_Explorer.hxx>
#include <TopAbs_ShapeEnum.hxx>
#include <gp_Trsf.hxx>
#include <gp_Pnt.hxx>

// occt_bridge.cpp 提供的跨编译单元共享 helper（外部链接，与 opennurbs_bridge.cpp 同一套约定）。
extern int cx_write_step_ap214(const TopoDS_Shape& shape, const char* outPath, char* err, int errLen);
extern int cx_mesh_write_stl(const TopoDS_Shape& shape, const char* outPath, int* triangles, char* err, int errLen);

// 读 IFC 文件 → IfcGeom::Iterator 逐构件求精确几何 → 汇成单个毫米制 TopoDS_Compound。
// 返回 0 成功（elements / faces 写出统计）；失败返回非零并写错误码：
//   2 = E_IFC_READ        文件读取 / 解析失败（损坏、非 IFC-SPF）
//   3 = E_IFC_NO_GEOMETRY 文件合法但没有任何可转换的三维几何
//   6 = E_IFC_SCHEMA      schema 不在已编译的几何实现范围内（仅支持 IFC2x3 / IFC4）
//   7 = E_IFC_ENGINE      内核处理失败（求交 / 变换异常）
static int ifs_build_compound_mm(const char* inPath, TopoDS_Shape& out, int* elements, int* faces,
                                 char* err, int errLen) {
  try {
    // IfcFile 构造器只登记路径，真正的 SPF 解析在首次访问时惰性进行——因此损坏文件
    // 在这里以 schema() 返回空指针的形式显形，而不是抛异常；必须先判空再判版本，
    // 否则损坏文件会被下面的 schema 门禁误报为「版本不支持」。
    IfcParse::IfcFile file(inPath);
    const IfcParse::schema_definition* schemaDef = file.schema();

    // 本机构建只注册了 IFC2X3 / IFC4 的几何迭代器实现，提前给出可理解的错误。
    if (!schemaDef) {
      ifs_set_err(err, errLen, "E_IFC_READ");
      return 2;
    }
    const std::string schema = schemaDef->name();
    if (schema != "IFC2X3" && schema != "IFC4") {
      ifs_set_err(err, errLen, "E_IFC_SCHEMA");
      return 6;
    }

    IfcGeom::IteratorSettings settings;
    // 坐标直接应用到顶点上（不保留局部 placement 矩阵），预览与转换都省一次变换。
    settings.set(IfcGeom::IteratorSettings::USE_WORLD_COORDS, true);
    // 把 IfcConnectedFaceSet 缝合成 TopoDS_Shell，输出的 STEP 才可能是封闭实体而非散面集合。
    settings.set(IfcGeom::IteratorSettings::SEW_SHELLS, true);
    // 关闭三角化：get_native() 直接给出 BRepElement（OCCT 拓扑），而不是网格近似。
    settings.set(IfcGeom::IteratorSettings::DISABLE_TRIANGULATION, true);
    // 转换链路用不到顶点法线，省去计算。
    settings.set(IfcGeom::IteratorSettings::NO_NORMALS, true);

    // IfcOpenShell 的 Iterator 按线程建独立 Kernel 并行求解各构件几何；
    // 注意：0 不是「自动」（内部按 conc_threads=0 会死循环），必须传正数。
    // 按硬件线程数取上限 4：既能在多核机上加速，又避免每个 Kernel 一份 OCCT 缓冲导致内存叠加。
    int ifcThreads = 1;
    unsigned hw = std::thread::hardware_concurrency();
    if (hw > 1) {
      ifcThreads = static_cast<int>(hw < 4 ? hw : 4);
    }
    IfcGeom::Iterator iterator(settings, &file, ifcThreads);
    // initialize() 找可处理的表达上下文；没有可用表达（或 schema 未注册）返回 false。
    if (!iterator.initialize()) {
      ifs_set_err(err, errLen, "E_IFC_NO_GEOMETRY");
      return 3;
    }

    BRep_Builder builder;
    TopoDS_Compound compound;
    builder.MakeCompound(compound);

    // IfcOpenShell 内部以米为单位；输出 STEP 统一 mm，整体放大 1000。
    gp_Trsf scale;
    scale.SetScale(gp_Pnt(0, 0, 0), 1000.0);

    int elemCount = 0;
    int faceCount = 0;
    do {
      // get_native() 返回 BRepElement（DISABLE_TRIANGULATION 下是精确 B-Rep）。
      IfcGeom::BRepElement* elem = iterator.get_native();
      if (!elem) continue;
      const TopoDS_Compound meters = elem->geometry().as_compound();
      if (meters.IsNull()) continue;
      // 非刚体缩放必须 Copy=true：同一 shape 可能被多次引用，原地改会互相污染。
      BRepBuilderAPI_Transform xform(meters, scale, Standard_True);
      if (!xform.IsDone()) continue;
      builder.Add(compound, xform.Shape());
      elemCount++;
      for (TopExp_Explorer exp(xform.Shape(), TopAbs_FACE); exp.More(); exp.Next()) {
        faceCount++;
      }
    } while (iterator.next());

    if (elemCount == 0) {
      ifs_set_err(err, errLen, "E_IFC_NO_GEOMETRY");
      return 3;
    }
    if (elements) *elements = elemCount;
    if (faces) *faces = faceCount;
    out = compound;
    return 0;
  } catch (const IfcParse::IfcException&) {
    ifs_set_err(err, errLen, "E_IFC_READ");
    return 2;
  } catch (const std::exception&) {
    ifs_set_err(err, errLen, "E_IFC_ENGINE");
    return 7;
  } catch (...) {
    ifs_set_err(err, errLen, "E_IFC_ENGINE");
    return 7;
  }
}

extern "C" {

// 精确内核已链接：返回 1，供启动横幅如实报告内核状态。
int ifcopenshell_available(void) { return 1; }

// IFC → STEP AP214（精确几何）。stats[0] = 构件数，stats[1] = 面（IfcFace）数。
// STEP 写出复用 occt_bridge.cpp 的 cx_write_step_ap214（AP214 schema、mm 单位）。
int ifcopenshell_to_step(const char* inPath, const char* outPath, int* stats, char* err, int errLen) {
  TopoDS_Shape shape;
  int rc = ifs_build_compound_mm(inPath, shape, &stats[0], &stats[1], err, errLen);
  if (rc != 0) return rc;
  return cx_write_step_ap214(shape, outPath, err, errLen);
}

// IFC → 二进制 STL 预览（复用 cx_mesh_write_stl 的并行三角化，0.5 mm 偏差）。
// triangles 返回三角面总数。
int ifcopenshell_preview_stl(const char* inPath, const char* outPath, int* triangles, char* err, int errLen) {
  TopoDS_Shape shape;
  int elements = 0, faces = 0;
  int rc = ifs_build_compound_mm(inPath, shape, &elements, &faces, err, errLen);
  if (rc != 0) return rc;
  return cx_mesh_write_stl(shape, outPath, triangles, err, errLen);
}

} // extern "C"

#endif // OSB_NO_IFCOPENSHELL

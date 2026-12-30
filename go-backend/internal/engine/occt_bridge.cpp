// OpenCascade C++ 桥接层：通过 CGO 直接链接 OpenCascade 7.9 动态库（MinGW UCRT 构建），
// 让 Go 单二进制无需 Node.js / WASM 即可读取 IGES 并写出 STEP AP214。
// MinGW UCRT 下 OCCT 7.4 头文件使用 M_PI，需先定义该宏并包含 cmath。
#ifndef _USE_MATH_DEFINES
#define _USE_MATH_DEFINES
#endif
#include <cmath>

#include <IGESControl_Reader.hxx>
#include <IGESControl_Writer.hxx>
#include <STEPControl_Writer.hxx>
#include <STEPControl_Reader.hxx>
#include <STEPControl_StepModelType.hxx>
#include <IFSelect_ReturnStatus.hxx>
#include <Interface_Static.hxx>
#include <TopExp_Explorer.hxx>
#include <TopAbs_ShapeEnum.hxx>
#include <TopoDS.hxx>
#include <TopoDS_Face.hxx>
#include <BRep_Tool.hxx>
#include <BRepMesh_IncrementalMesh.hxx>
#include <Poly_Triangulation.hxx>
#include <Poly_Array1OfTriangle.hxx>
#include <TColgp_Array1OfPnt.hxx>
#include <TopLoc_Location.hxx>
#include <gp_Pnt.hxx>
#include <StlAPI_Writer.hxx>
#include <VrmlAPI_Writer.hxx>
#include <VrmlAPI_RepresentationOfShape.hxx>
#include <Standard_Failure.hxx>
#include <new>
#include <utility>
#include <vector>
#include <fstream>
#include <Message.hxx>
#include <Message_Messenger.hxx>
// 网格类格式（OBJ / glTF / GLB）读取：OCCT 7.9 的 DE 读取器（TKDEOBJ / TKDEGLTF）。
// 这两个读取器把网格读成带 Poly_Triangulation 的 TopoDS_Shape，这里只提取三角面，
// 之后复用与 STL 完全相同的「焊点 → 共面合并 → 写 STEP」链路，保证精度口径一致。
#include <RWObj_CafReader.hxx>
#include <RWGltf_CafReader.hxx>
#include <RWMesh_CafReader.hxx>
#include <XCAFApp_Application.hxx>
#include <TDocStd_Document.hxx>
// STEP 装配体拆分：XCAF 结构树读取（产品名 + 层级组件 + 实例位置）与逐件写出。
#include <STEPCAFControl_Reader.hxx>
#include <XCAFDoc_DocumentTool.hxx>
#include <XCAFDoc_ShapeTool.hxx>
#include <TDF_LabelSequence.hxx>
#include <TDataStd_Name.hxx>
#include <TCollection_ExtendedString.hxx>
#include <TopoDS_Shape.hxx>
// CNC 制造分析：读取 STEP 单零件的 B-Rep 解析特征（圆柱面/平面尖角/包围盒）。
#include <BRepAdaptor_Surface.hxx>
#include <BRepAdaptor_Curve.hxx>
#include <BRepTools.hxx>
#include <BRepBndLib.hxx>
#include <Bnd_Box.hxx>
#include <TopExp.hxx>
#include <TopExp_Explorer.hxx>
#include <TopTools_IndexedDataMapOfShapeListOfShape.hxx>
#include <BRepClass3d_SolidClassifier.hxx>
#include <TopAbs.hxx>
#include <gp_Pnt.hxx>
#include <gp_Dir.hxx>
#include <gp_Vec.hxx>
#include <TopoDS_Face.hxx>
#include <TopoDS_Edge.hxx>
#include <TopoDS_Solid.hxx>
#include <string>
#include <set>
#include <cstring>
#include <algorithm>

static void cx_set_err(char* err, int errLen, const char* msg) {
  if (!err || errLen <= 0 || !msg) return;
  std::strncpy(err, msg, static_cast<size_t>(errLen - 1));
  err[errLen - 1] = '\0';
}

// OCCT 默认把统计/警告打印到标准输出。Go worker 用 stdout 传输 JSON 协议，
// 这里清空默认消息打印器，避免任何内核日志混进协议流。
// 这两个辅助函数同时被 occt_bridge.cpp 与 third_party/opennurbs/opennurbs_bridge.cpp 使用，
// 因此采用 C++ 外部链接（不放进下面的 extern "C" 块，也不加 static）。
void cx_silence_occt() {
  Handle(Message_Messenger) messenger = Message::DefaultMessenger();
  if (!messenger.IsNull()) {
    messenger->ChangePrinters().Clear();
  }
}

// 把已读入内存的 TopoDS_Shape 按 STEP AP214 写出到 outPath。
// 成功返回 0；失败返回非零并把简短错误码写入 err。
int cx_write_step_ap214(const TopoDS_Shape& shape, const char* outPath, char* err, int errLen) {
  STEPControl_Writer writer;
  Interface_Static::SetCVal("write.step.schema", "AP214");
  if (writer.Transfer(shape, STEPControl_AsIs, Standard_True) != IFSelect_RetDone) {
    cx_set_err(err, errLen, "E_STEP_TRANSFER");
    return 4;
  }
  if (writer.Write(outPath) != IFSelect_RetDone) {
    cx_set_err(err, errLen, "E_STEP_WRITE");
    return 5;
  }
  return 0;
}

// 对形状做并行三角化（线性偏转 0.5 mm 兼顾精度与体积）并写出二进制 STL。
// 与 cx_write_step_ap214 同为跨编译单元的共享 helper：occt_bridge.cpp 与 opennurbs_bridge.cpp 都会用。
// 返回 0 成功（triangles 写入三角面总数）；失败返回非零并在 err 写错误码。
int cx_mesh_write_stl(const TopoDS_Shape& shape, const char* outPath, int* triangles, char* err, int errLen) {
  // isInParallel = true：OCCT 在多核上并行网格化各面（OpenCascade 7.9 IMeshTools 并行管线）。
  BRepMesh_IncrementalMesh mesher(shape, 0.5, Standard_False, 0.5, Standard_True);
  mesher.Perform();
  if (triangles) {
    int count = 0;
    for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) {
      TopLoc_Location loc;
      Handle(Poly_Triangulation) tri = BRep_Tool::Triangulation(TopoDS::Face(exp.Current()), loc);
      if (!tri.IsNull()) count += tri->NbTriangles();
    }
    *triangles = count;
  }
  StlAPI_Writer writer;
  writer.ASCIIMode() = Standard_False;
  if (!writer.Write(shape, outPath)) {
    cx_set_err(err, errLen, "E_STL_WRITE");
    return 5;
  }
  return 0;
}

extern "C" {

// 读取中间 STEP 文件，供多格式写出器复用。
static int cx_read_step_shape(const char* inPath, TopoDS_Shape& shape, char* err, int errLen) {
  STEPControl_Reader reader;
  if (reader.ReadFile(inPath) != IFSelect_RetDone) {
    cx_set_err(err, errLen, "E_STEP_READ");
    return 2;
  }
  if (reader.TransferRoots() <= 0) {
    cx_set_err(err, errLen, "E_STEP_EMPTY");
    return 3;
  }
  shape = reader.OneShape();
  if (shape.IsNull()) {
    cx_set_err(err, errLen, "E_STEP_EMPTY");
    return 3;
  }
  return 0;
}

// 把已三角化的形状按 DXF R12 3DFACE 实体写出（单位 mm）。
// 3DFACE 的第 4 点与第 3 点重合即可表达三角面，绝大多数 CAD 与查看器都能读取。
static bool cx_write_dxf_r12(const TopoDS_Shape& shape, const char* outPath) {
  std::ofstream out(outPath, std::ios::out | std::ios::trunc);
  if (!out) return false;
  out << "0\nSECTION\n2\nHEADER\n9\n$ACADVER\n1\nAC1009\n0\nENDSEC\n";
  out << "0\nSECTION\n2\nENTITIES\n";
  for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) {
    TopoDS_Face face = TopoDS::Face(exp.Current());
    TopLoc_Location loc;
    Handle(Poly_Triangulation) tri = BRep_Tool::Triangulation(face, loc);
    if (tri.IsNull()) continue;
    for (Standard_Integer t = 1; t <= tri->NbTriangles(); ++t) {
      Standard_Integer n1, n2, n3;
      tri->Triangle(t).Get(n1, n2, n3);
      gp_Pnt p1 = tri->Node(n1).Transformed(loc);
      gp_Pnt p2 = tri->Node(n2).Transformed(loc);
      gp_Pnt p3 = tri->Node(n3).Transformed(loc);
      out << "0\n3DFACE\n8\n0\n"
          << "10\n" << p1.X() << "\n20\n" << p1.Y() << "\n30\n" << p1.Z() << "\n"
          << "11\n" << p2.X() << "\n21\n" << p2.Y() << "\n31\n" << p2.Z() << "\n"
          << "12\n" << p3.X() << "\n22\n" << p3.Y() << "\n32\n" << p3.Z() << "\n"
          << "13\n" << p3.X() << "\n23\n" << p3.Y() << "\n33\n" << p3.Z() << "\n";
    }
  }
  out << "0\nENDSEC\n0\nEOF\n";
  return out.good();
}

// 返回 0 表示成功；非零时 err 写入简短错误码或 OCCT 异常文本。
int occt_iges_to_step(const char* inPath, const char* outPath, char* err, int errLen) {
  cx_silence_occt();
  try {
    IGESControl_Reader reader;
    if (reader.ReadFile(inPath) != IFSelect_RetDone) {
      cx_set_err(err, errLen, "E_IGES_READ");
      return 2;
    }
    reader.TransferRoots();
    TopoDS_Shape shape = reader.OneShape();
    if (shape.IsNull()) {
      cx_set_err(err, errLen, "E_IGES_TRANSFER");
      return 3;
    }
    return cx_write_step_ap214(shape, outPath, err, errLen);
  } catch (const Standard_Failure& e) {
    cx_set_err(err, errLen, e.GetMessageString());
    return 1;
  } catch (...) {
    cx_set_err(err, errLen, "OCCT unknown exception");
    return 1;
  }
}

// STEP / STP 输入：OpenCascade 读入后按 AP214 重新写出（几何不变，仅规范化文件结构）。
// 用于把 AP203 或其他 CAD 导出的 STEP 统一成同一种 AP214 输出，顺带做结构校验。
int occt_step_to_step(const char* inPath, const char* outPath, char* err, int errLen) {
  cx_silence_occt();
  try {
    STEPControl_Reader reader;
    if (reader.ReadFile(inPath) != IFSelect_RetDone) {
      cx_set_err(err, errLen, "E_STEP_READ");
      return 2;
    }
    if (reader.TransferRoots() <= 0) {
      cx_set_err(err, errLen, "E_STEP_EMPTY");
      return 3;
    }
    TopoDS_Shape shape = reader.OneShape();
    if (shape.IsNull()) {
      cx_set_err(err, errLen, "E_STEP_EMPTY");
      return 3;
    }
    return cx_write_step_ap214(shape, outPath, err, errLen);
  } catch (const Standard_Failure& e) {
    cx_set_err(err, errLen, e.GetMessageString());
    return 1;
  } catch (...) {
    cx_set_err(err, errLen, "OCCT unknown exception");
    return 1;
  }
}

// STEP / STP 源文件的预览直读通道：读入 shape 后直接并行三角化写 STL，
// 跳过「STEP→规范化 STEP→再读回」的中间文件往返（规范化对预览无增益，几何不变）。
// 与 OcctStepToStep + OcctExportFromStep 两段式相比，省掉一次 STEP 写盘与一次 STEP 读盘。
// 返回 0 成功（triangles 写入三角面总数）；非零时 err 写入错误码。
int occt_step_preview_stl(const char* inPath, const char* outPath, int* triangles, char* err, int errLen) {
  cx_silence_occt();
  try {
    TopoDS_Shape shape;
    int rc = cx_read_step_shape(inPath, shape, err, errLen);
    if (rc != 0) return rc;
    return cx_mesh_write_stl(shape, outPath, triangles, err, errLen);
  } catch (const Standard_Failure& e) {
    cx_set_err(err, errLen, e.GetMessageString());
    return 1;
  } catch (...) {
    cx_set_err(err, errLen, "OCCT unknown exception");
    return 1;
  }
}

// 用 OpenCascade 独立回读 STEP，返回面数与顶层形状类型（TopAbs_SOLID = 2）。
int occt_verify_solid(const char* path, int* faces, int* shapeType, char* err, int errLen) {
  cx_silence_occt();
  try {
    STEPControl_Reader reader;
    if (reader.ReadFile(path) != IFSelect_RetDone) {
      cx_set_err(err, errLen, "E_STEP_READ");
      return 2;
    }
    if (reader.TransferRoots() <= 0) {
      cx_set_err(err, errLen, "E_STEP_EMPTY");
      return 3;
    }
    TopoDS_Shape shape = reader.OneShape();
    if (shape.IsNull()) {
      cx_set_err(err, errLen, "E_STEP_EMPTY");
      return 3;
    }
    int count = 0;
    for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) count++;
    if (faces) *faces = count;
    if (shapeType) *shapeType = static_cast<int>(shape.ShapeType());
    return 0;
  } catch (const Standard_Failure& e) {
    cx_set_err(err, errLen, e.GetMessageString());
    return 1;
  } catch (...) {
    cx_set_err(err, errLen, "OCCT unknown exception");
    return 1;
  }
}

// 从中间 STEP 读取几何并按目标格式写出：IGES 5.3 / 二进制 STL / VRML 2.0 / DXF R12。
// 成功返回 0；非零时 err 写入简短错误码。
int occt_export_from_step(const char* inPath, const char* outPath, const char* format,
                          int* triangles, char* err, int errLen) {
  cx_silence_occt();
  try {
    TopoDS_Shape shape;
    int rc = cx_read_step_shape(inPath, shape, err, errLen);
    if (rc != 0) return rc;
    std::string fmt = format ? format : "";
    if (fmt == "IGES") {
      Interface_Static::SetCVal("write.iges.unit", "MM");
      IGESControl_Writer writer("MM", 0);
      if (!writer.AddShape(shape)) {
        cx_set_err(err, errLen, "E_IGES_TRANSFER");
        return 4;
      }
      writer.ComputeModel();
      if (!writer.Write(outPath)) {
        cx_set_err(err, errLen, "E_IGES_WRITE");
        return 5;
      }
      return 0;
    }

    // 网格类输出统一先做三角化（并行），再按格式写出。
    if (fmt == "STL") {
      return cx_mesh_write_stl(shape, outPath, triangles, err, errLen);
    }
    BRepMesh_IncrementalMesh mesher(shape, 0.5, Standard_False, 0.5, Standard_True);
    mesher.Perform();
    if (triangles) {
      int count = 0;
      for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) {
        TopLoc_Location loc;
        Handle(Poly_Triangulation) tri = BRep_Tool::Triangulation(TopoDS::Face(exp.Current()), loc);
        if (!tri.IsNull()) count += tri->NbTriangles();
      }
      *triangles = count;
    }
    if (fmt == "WRL") {
      VrmlAPI_Writer writer;
      writer.SetRepresentation(VrmlAPI_ShadedRepresentation);
      if (!writer.Write(shape, outPath, 2)) {
        cx_set_err(err, errLen, "E_WRL_WRITE");
        return 5;
      }
      return 0;
    }
    if (fmt == "DXF") {
      if (!cx_write_dxf_r12(shape, outPath)) {
        cx_set_err(err, errLen, "E_DXF_WRITE");
        return 5;
      }
      return 0;
    }
    cx_set_err(err, errLen, "E_OUTPUT_FORMAT");
    return 6;
  } catch (const Standard_Failure& e) {
    cx_set_err(err, errLen, e.GetMessageString());
    return 1;
  } catch (...) {
    cx_set_err(err, errLen, "OCCT unknown exception");
    return 1;
  }
}

// 读取网格类格式（OBJ / GLB / GLTF）并提取三角面。
//
// 设计要点：
//   1. 用 OCCT 7.9 自带的 RWObj_CafReader / RWGltf_CafReader 解析（不再引入第三方库）；
//      PLY 读取 OCCT 不支持，由 Go 侧 ply.go 解析。
//   2. 顶点坐标保持源文件数值，不做单位换算——单位换算统一由 Go 侧 WriteFacetedStep 的 unitScale 完成，
//      与 STL 路径保持同一份代码与同一套容差。
//   3. 三角面已应用节点 / 面位置变换（世界坐标），并尊重面方向（TopAbs_REVERSED 交换绕序）。
//   4. 输出缓冲由本函数用 new[] 分配，调用方用 occt_free_double_array 释放；
//      每 9 个 double 描述一个三角面（顺序与 ParseSTL 的扁平布局一致）。
//
// 返回：0 成功；2 读取失败（E_MESH_READ）；3 无三角面（E_MESH_EMPTY）；
//       4 面数超限（E_MESH_TOO_DENSE）；5 内存分配失败（E_MESH_MEMORY）；6 不支持的格式（E_MESH_FORMAT）。
int occt_mesh_to_triangles(const char* inPath, const char* format, int maxTriangles,
                           double** outTriangles, int* outTriangleCount, int* outParts,
                           char* err, int errLen) {
  cx_silence_occt();
  if (outTriangles) *outTriangles = nullptr;
  if (outTriangleCount) *outTriangleCount = 0;
  if (outParts) *outParts = 0;
  try {
    std::string fmt = format ? format : "";
    if (fmt != "OBJ" && fmt != "GLB" && fmt != "GLTF") {
      cx_set_err(err, errLen, "E_MESH_FORMAT");
      return 6;
    }
    if (!inPath || !*inPath) {
      cx_set_err(err, errLen, "E_MESH_READ");
      return 2;
    }

    // 在内部作用域完成读取与提取：形状与文档在本函数返回前释放，
    // 只把独立分配的三角面缓冲交回 Go 侧，避免大模型峰值内存叠加。
    double* buffer = nullptr;
    int triCount = 0;
    int partCount = 0;
    {
      Handle(RWMesh_CafReader) reader;
      if (fmt == "OBJ") {
        reader = new RWObj_CafReader();
      } else {
        Handle(RWGltf_CafReader) gltf = new RWGltf_CafReader();
        // 多线程解析 glTF 的 accessor 数据（OCCT 自带并行管线）。
        gltf->SetParallel(true);
        reader = gltf;
      }
      Handle(XCAFApp_Application) app = XCAFApp_Application::GetApplication();
      Handle(TDocStd_Document) doc;
      app->NewDocument("MDTV-XCAF", doc);
      reader->SetDocument(doc);
      if (!reader->Perform(TCollection_AsciiString(inPath), Message_ProgressRange())) {
        cx_set_err(err, errLen, "E_MESH_READ");
        return 2;
      }
      TopoDS_Shape shape = reader->SingleShape();
      if (shape.IsNull()) {
        cx_set_err(err, errLen, "E_MESH_EMPTY");
        return 3;
      }

      // 第一遍：统计三角面总数与含三角化的面数，用于超限拦截与一次性分配。
      size_t total = 0;
      int parts = 0;
      for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) {
        TopoDS_Face face = TopoDS::Face(exp.Current());
        TopLoc_Location loc;
        Handle(Poly_Triangulation) tri = BRep_Tool::Triangulation(face, loc);
        if (tri.IsNull()) continue;
        total += static_cast<size_t>(tri->NbTriangles());
        parts++;
      }
      if (total == 0) {
        cx_set_err(err, errLen, "E_MESH_EMPTY");
        return 3;
      }
      if (maxTriangles > 0 && total > static_cast<size_t>(maxTriangles)) {
        cx_set_err(err, errLen, "E_MESH_TOO_DENSE");
        return 4;
      }
      buffer = new (std::nothrow) double[total * 9];
      if (!buffer) {
        cx_set_err(err, errLen, "E_MESH_MEMORY");
        return 5;
      }

      // 第二遍：填充三角面坐标。
      double* out = buffer;
      for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) {
        TopoDS_Face face = TopoDS::Face(exp.Current());
        TopLoc_Location loc;
        Handle(Poly_Triangulation) tri = BRep_Tool::Triangulation(face, loc);
        if (tri.IsNull()) continue;
        const gp_Trsf trsf = loc.Transformation();
        const bool reversed = (face.Orientation() == TopAbs_REVERSED);
        // OCCT 7.9 的 Poly_Triangulation 已弃用批量 Triangles()/Nodes() 访问器，改用逐项访问。
        const Standard_Integer nbTri = tri->NbTriangles();
        for (Standard_Integer t = 1; t <= nbTri; ++t) {
          Standard_Integer n1, n2, n3;
          tri->Triangle(t).Get(n1, n2, n3);
          gp_Pnt p1 = tri->Node(n1).Transformed(trsf);
          gp_Pnt p2 = tri->Node(n2).Transformed(trsf);
          gp_Pnt p3 = tri->Node(n3).Transformed(trsf);
          // 面被反向引用时交换后两点，保持三角面绕序与法向一致。
          if (reversed) std::swap(p2, p3);
          out[0] = p1.X(); out[1] = p1.Y(); out[2] = p1.Z();
          out[3] = p2.X(); out[4] = p2.Y(); out[5] = p2.Z();
          out[6] = p3.X(); out[7] = p3.Y(); out[8] = p3.Z();
          out += 9;
        }
      }
      triCount = static_cast<int>(total);
      partCount = parts;
    }

    if (outTriangles) *outTriangles = buffer;
    if (outTriangleCount) *outTriangleCount = triCount;
    if (outParts) *outParts = partCount;
    return 0;
  } catch (const Standard_Failure&) {
    cx_set_err(err, errLen, "E_MESH_READ");
    return 2;
  } catch (...) {
    cx_set_err(err, errLen, "E_MESH_READ");
    return 2;
  }
}

// 释放 occt_mesh_to_triangles 分配的三角面缓冲。
void occt_free_double_array(double* p) {
  delete[] p;
}

/* ---------------------- STEP 装配体按结构树拆分 ---------------------- */

struct StepSplitSession {
  std::vector<TopoDS_Shape> shapes;
  std::vector<std::string> names;
};

// 把 XCAF 名称（UTF-16 扩展字符串）转为 UTF-8；非法代理对按原码位安全输出。
static std::string cx_ext_to_utf8(const TCollection_ExtendedString& es) {
  std::string out;
  const int len = es.Length();
  const Standard_ExtString ext = es.ToExtString();
  for (int i = 0; i < len; ++i) {
    uint32_t cp = static_cast<uint16_t>(ext[i]);
    if (cp >= 0xD800 && cp <= 0xDBFF && i + 1 < len) {
      uint32_t lo = static_cast<uint16_t>(ext[i + 1]);
      if (lo >= 0xDC00 && lo <= 0xDFFF) {
        cp = 0x10000 + ((cp - 0xD800) << 10) + (lo - 0xDC00);
        ++i;
      }
    }
    if (cp < 0x80) {
      out.push_back(static_cast<char>(cp));
    } else if (cp < 0x800) {
      out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp < 0x10000) {
      out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else {
      out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    }
  }
  return out;
}

// 读取标签上的 TDataStd_Name；自动命名生成的 "=>[0:1:1:2]"、"ASSEMBLY" 等占位名不采用。
static std::string cx_label_name(const TDF_Label& label) {
  Handle(TDataStd_Name) attr;
  if (label.IsNull() || !label.FindAttribute(TDataStd_Name::GetID(), attr) || attr.IsNull()) return "";
  std::string name = cx_ext_to_utf8(attr->Get());
  // 去掉首尾空白
  size_t b = name.find_first_not_of(" \t\r\n");
  if (b == std::string::npos) return "";
  size_t e = name.find_last_not_of(" \t\r\n");
  name = name.substr(b, e - b + 1);
  if (name.empty() || name == "ASSEMBLY" || name == "SHUO" || name.rfind("=>[", 0) == 0) return "";
  return name;
}

// 递归遍历 XCAF 结构树：装配体节点展开为叶子零件，实例位置（含嵌套装配体累积位置）应用到几何。
static void cx_collect_parts(const Handle(XCAFDoc_ShapeTool)& shapeTool, const TDF_Label& label,
                             const TopLoc_Location& parentLoc, const std::string& parentName,
                             std::vector<TopoDS_Shape>& outShapes, std::vector<std::string>& outNames) {
  if (label.IsNull()) return;
  TDF_Label referred;
  const Standard_Boolean isRef = XCAFDoc_ShapeTool::GetReferredShape(label, referred);
  const TDF_Label defLabel = isRef ? referred : label;
  TopLoc_Location instanceLoc = XCAFDoc_ShapeTool::GetLocation(label);
  const TopLoc_Location accLoc = parentLoc * instanceLoc;

  std::string ownName = cx_label_name(label);
  if (ownName.empty() && isRef) ownName = cx_label_name(defLabel);
  if (ownName.empty()) ownName = parentName;

  if (XCAFDoc_ShapeTool::IsAssembly(defLabel)) {
    TDF_LabelSequence comps;
    shapeTool->GetComponents(defLabel, comps, Standard_False);
    for (Standard_Integer i = 1; i <= comps.Length(); ++i) {
      cx_collect_parts(shapeTool, comps.Value(i), accLoc, ownName, outShapes, outNames);
    }
    return;
  }

  TopoDS_Shape shape;
  if (!XCAFDoc_ShapeTool::GetShape(defLabel, shape) || shape.IsNull()) return;
  if (!accLoc.IsIdentity()) shape.Move(accLoc);
  outShapes.push_back(shape);
  outNames.push_back(ownName);
}

// 打开 STEP 装配体并按结构树拆出叶子零件。返回不透明会话指针；失败返回 nullptr 并写 err。
// 调用方负责用 occt_split_step_close 释放会话。
void* occt_split_step_open(const char* inPath, int maxParts, int* outCount, char* err, int errLen) {
  if (!inPath) {
    cx_set_err(err, errLen, "E_STEP_READ");
    return nullptr;
  }
  try {
    Handle(XCAFApp_Application) app = XCAFApp_Application::GetApplication();
    Handle(TDocStd_Document) doc;
    app->NewDocument("MDTV-XCAF", doc);
    if (doc.IsNull()) {
      cx_set_err(err, errLen, "E_STEP_READ");
      return nullptr;
    }
    STEPCAFControl_Reader reader;
    reader.SetNameMode(Standard_True);
    reader.SetColorMode(Standard_False);
    reader.SetLayerMode(Standard_False);
    reader.SetPropsMode(Standard_False);
    if (reader.ReadFile(inPath) != IFSelect_RetDone) {
      cx_set_err(err, errLen, "E_STEP_READ");
      return nullptr;
    }
    if (!reader.Transfer(doc)) {
      cx_set_err(err, errLen, "E_STEP_TRANSFER");
      return nullptr;
    }
    Handle(XCAFDoc_ShapeTool) shapeTool = XCAFDoc_DocumentTool::ShapeTool(doc->Main());
    TDF_LabelSequence roots;
    shapeTool->GetFreeShapes(roots);
    std::vector<TopoDS_Shape> shapes;
    std::vector<std::string> names;
    for (Standard_Integer i = 1; i <= roots.Length(); ++i) {
      cx_collect_parts(shapeTool, roots.Value(i), TopLoc_Location(), "", shapes, names);
    }
    if (shapes.empty()) {
      cx_set_err(err, errLen, "E_STEP_NO_PARTS");
      return nullptr;
    }
    if (maxParts > 0 && static_cast<int>(shapes.size()) > maxParts) {
      cx_set_err(err, errLen, "E_STEP_TOO_MANY_PARTS");
      return nullptr;
    }
    StepSplitSession* session = new StepSplitSession();
    session->shapes = std::move(shapes);
    session->names = std::move(names);
    if (outCount) *outCount = static_cast<int>(session->shapes.size());
    return session;
  } catch (const Standard_Failure&) {
    cx_set_err(err, errLen, "E_STEP_READ");
    return nullptr;
  } catch (...) {
    cx_set_err(err, errLen, "E_STEP_READ");
    return nullptr;
  }
}

// 取第 index 个零件名称（UTF-8）；成功返回 0。名称过长时截断。
int occt_split_step_part_name(void* sessionPtr, int index, char* buf, int bufLen) {
  if (!sessionPtr || !buf || bufLen <= 0) return 1;
  StepSplitSession* session = static_cast<StepSplitSession*>(sessionPtr);
  if (index < 0 || index >= static_cast<int>(session->names.size())) return 1;
  const std::string& name = session->names[static_cast<size_t>(index)];
  std::strncpy(buf, name.c_str(), static_cast<size_t>(bufLen - 1));
  buf[bufLen - 1] = '\0';
  return 0;
}

// 把第 index 个零件以 STEP AP214 写到 outPath；成功返回 0。
int occt_split_step_export_part(void* sessionPtr, int index, const char* outPath, char* err, int errLen) {
  if (!sessionPtr || !outPath) {
    cx_set_err(err, errLen, "E_SPLIT_EXPORT");
    return 1;
  }
  StepSplitSession* session = static_cast<StepSplitSession*>(sessionPtr);
  if (index < 0 || index >= static_cast<int>(session->shapes.size())) {
    cx_set_err(err, errLen, "E_SPLIT_EXPORT");
    return 1;
  }
  try {
    return cx_write_step_ap214(session->shapes[static_cast<size_t>(index)], outPath, err, errLen);
  } catch (const Standard_Failure&) {
    cx_set_err(err, errLen, "E_SPLIT_EXPORT");
    return 5;
  } catch (...) {
    cx_set_err(err, errLen, "E_SPLIT_EXPORT");
    return 5;
  }
}

void occt_split_step_close(void* sessionPtr) {
  delete static_cast<StepSplitSession*>(sessionPtr);
}

/* --------------------------- CNC 制造分析特征提取 --------------------------- */

typedef struct {
  double cx, cy, cz;   // 轴线中点
  double dx, dy, dz;   // 轴向单位向量
  double radius;       // 半径（mm）
  double height;       // 圆柱面轴向高度（mm）
} CncCylinder;

typedef struct {
  double x0, y0, z0;   // 尖角边端点 0
  double x1, y1, z1;   // 尖角边端点 1
  double angleDeg;     // 两平面法向夹角（度，越小越尖）
} CncSharpEdge;

int occt_cnc_extract(const char* inPath, char* err, int errLen,
                     double* outMin, double* outMax,
                     int* outIsAssembly, int* outSolidCount, int* outFaceCount, int* outEdgeCount,
                     void** outCylPtr, int* outCylCount,
                     void** outSharpPtr, int* outSharpCount) {
  if (!inPath || !outMin || !outMax) {
    cx_set_err(err, errLen, "E_CNC_READ");
    return 1;
  }
  *outIsAssembly = 0;
  *outSolidCount = *outFaceCount = *outEdgeCount = 0;
  *outCylPtr = nullptr;
  *outCylCount = 0;
  *outSharpPtr = nullptr;
  *outSharpCount = 0;
  try {
    Handle(XCAFApp_Application) app = XCAFApp_Application::GetApplication();
    Handle(TDocStd_Document) doc;
    app->NewDocument("MDTV-XCAF", doc);
    if (doc.IsNull()) {
      cx_set_err(err, errLen, "E_CNC_READ");
      return 1;
    }
    STEPCAFControl_Reader reader;
    reader.SetNameMode(Standard_True);
    reader.SetColorMode(Standard_False);
    reader.SetLayerMode(Standard_False);
    reader.SetPropsMode(Standard_False);
    if (reader.ReadFile(inPath) != IFSelect_RetDone) {
      cx_set_err(err, errLen, "E_CNC_READ");
      return 1;
    }
    if (!reader.Transfer(doc)) {
      cx_set_err(err, errLen, "E_CNC_TRANSFER");
      return 1;
    }
    Handle(XCAFDoc_ShapeTool) shapeTool = XCAFDoc_DocumentTool::ShapeTool(doc->Main());
    TDF_LabelSequence roots;
    shapeTool->GetFreeShapes(roots);
    bool isAssembly = false;
    std::vector<TopoDS_Shape> shapes;
    std::vector<std::string> names;
    for (Standard_Integer i = 1; i <= roots.Length(); ++i) {
      const TDF_Label& root = roots.Value(i);
      TDF_Label referred;
      const TDF_Label defLabel = XCAFDoc_ShapeTool::GetReferredShape(root, referred) ? referred : root;
      if (XCAFDoc_ShapeTool::IsAssembly(defLabel)) isAssembly = true;
      cx_collect_parts(shapeTool, root, TopLoc_Location(), "", shapes, names);
    }
    if (shapes.size() > 1) isAssembly = true;
    if (isAssembly) {
      *outIsAssembly = 1;
      return 0;
    }
    if (shapes.empty()) {
      cx_set_err(err, errLen, "E_CNC_EMPTY");
      return 1;
    }
    TopoDS_Shape shape = shapes[0];
    Bnd_Box box;
    BRepBndLib::Add(shape, box, Standard_False);
    if (box.IsVoid()) {
      cx_set_err(err, errLen, "E_CNC_EMPTY");
      return 1;
    }
    Standard_Real xmin, ymin, zmin, xmax, ymax, zmax;
    box.Get(xmin, ymin, zmin, xmax, ymax, zmax);
    outMin[0] = xmin; outMin[1] = ymin; outMin[2] = zmin;
    outMax[0] = xmax; outMax[1] = ymax; outMax[2] = zmax;
    const double diag = std::sqrt((xmax - xmin) * (xmax - xmin) + (ymax - ymin) * (ymax - ymin) + (zmax - zmin) * (zmax - zmin));

    int solids = 0;
    for (TopExp_Explorer ex(shape, TopAbs_SOLID); ex.More(); ex.Next()) solids++;
    int faces = 0;
    for (TopExp_Explorer ex(shape, TopAbs_FACE); ex.More(); ex.Next()) faces++;
    TopTools_IndexedDataMapOfShapeListOfShape edgeFaceMap;
    TopExp::MapShapesAndAncestors(shape, TopAbs_EDGE, TopAbs_FACE, edgeFaceMap);
    *outSolidCount = solids;
    *outFaceCount = faces;
    *outEdgeCount = edgeFaceMap.Extent();

    // 1) 圆柱面 → 只保留向内凹的孔壁（法向指向轴线 = 孔；背离轴线 = 外圆凸台）。
    std::vector<CncCylinder> cyls;
    for (TopExp_Explorer ex(shape, TopAbs_FACE); ex.More() && cyls.size() < 2000; ex.Next()) {
      TopoDS_Face face = TopoDS::Face(ex.Current());
      BRepAdaptor_Surface surf(face, Standard_True);
      if (surf.GetType() != GeomAbs_Cylinder) continue;
      gp_Cylinder cyl = surf.Cylinder();
      const double r = cyl.Radius();
      if (r <= 1e-6) continue;
      Standard_Real u1, u2, v1, v2;
      BRepTools::UVBounds(face, u1, u2, v1, v2);
      const double h = std::abs(v2 - v1);
      if (h <= 1e-6) continue;
      const double um = (u1 + u2) / 2, vm = (v1 + v2) / 2;
      gp_Pnt p;
      gp_Vec du, dv;
      surf.D1(um, vm, p, du, dv);
      gp_Vec normal = du.Crossed(dv);
      if (normal.Magnitude() <= 1e-12) continue;
      normal.Normalize();
      if (face.Orientation() == TopAbs_REVERSED) normal.Reverse();
      gp_Dir axisDir = cyl.Axis().Direction();
      gp_Pnt loc = cyl.Location();
      gp_Vec dvec(axisDir);
      gp_Vec rel(loc, p);
      const double along = rel.Dot(dvec);
      gp_Vec radial = rel - dvec * along;
      if (radial.Magnitude() <= 1e-9) continue;
      radial.Normalize();
      if (normal.Dot(radial) >= 0.0) continue; // 外圆（凸台）不是孔
      gp_Pnt center = loc.Translated(dvec * along);
      CncCylinder c;
      c.cx = center.X(); c.cy = center.Y(); c.cz = center.Z();
      c.dx = axisDir.X(); c.dy = axisDir.Y(); c.dz = axisDir.Z();
      c.radius = r;
      c.height = h;
      cyls.push_back(c);
    }

    // 2) 尖角：两相邻平面之间的凹棱（法向夹角 ≤ 120°），用实体分类器判定凹凸。
    std::vector<CncSharpEdge> sharps;
    if (solids > 0) {
      BRepClass3d_SolidClassifier classifier(shape);
      const double eps = std::min(0.2, std::max(0.01, diag * 1e-4));
      for (Standard_Integer i = 1; i <= edgeFaceMap.Extent() && sharps.size() < 400; ++i) {
        const TopTools_ListOfShape& fl = edgeFaceMap.FindFromIndex(i);
        if (fl.Extent() != 2) continue;
        TopoDS_Edge edge = TopoDS::Edge(edgeFaceMap.FindKey(i));
        if (BRep_Tool::Degenerated(edge)) continue;
        BRepAdaptor_Curve crv(edge);
        if (crv.GetType() != GeomAbs_Line) continue;
        Standard_Real first, last;
        BRep_Tool::Range(edge, first, last);
        if (last <= first) continue;
        TopTools_ListIteratorOfListOfShape it(fl);
        TopoDS_Face f1 = TopoDS::Face(it.Value());
        it.Next();
        TopoDS_Face f2 = TopoDS::Face(it.Value());
        BRepAdaptor_Surface s1(f1, Standard_True), s2(f2, Standard_True);
        if (s1.GetType() != GeomAbs_Plane || s2.GetType() != GeomAbs_Plane) continue;
        gp_Pnt p0 = crv.Value(first), p1 = crv.Value(last);
        if (p0.Distance(p1) < 1.0) continue;
        gp_Pnt pm = crv.Value((first + last) / 2);
        gp_Vec n1 = s1.Plane().Axis().Direction();
        gp_Vec n2 = s2.Plane().Axis().Direction();
        if (f1.Orientation() == TopAbs_REVERSED) n1.Reverse();
        if (f2.Orientation() == TopAbs_REVERSED) n2.Reverse();
        const double angRad = n1.Angle(n2);
        const double angDeg = angRad * 180.0 / 3.14159265358979323846;
        if (angDeg > 120.5) continue;
        // 凹边判定：沿 (-n1 + n2) 偏移一点，落在材料内部说明是凹角。
        gp_Pnt q = pm.Translated((n2 - n1) * eps);
        classifier.Perform(q, 1e-5);
        if (classifier.State() != TopAbs_IN) continue;
        CncSharpEdge e;
        e.x0 = p0.X(); e.y0 = p0.Y(); e.z0 = p0.Z();
        e.x1 = p1.X(); e.y1 = p1.Y(); e.z1 = p1.Z();
        e.angleDeg = angDeg;
        sharps.push_back(e);
      }
    }

    if (!cyls.empty()) {
      CncCylinder* arr = new CncCylinder[cyls.size()];
      for (size_t i = 0; i < cyls.size(); ++i) arr[i] = cyls[i];
      *outCylPtr = arr;
      *outCylCount = static_cast<int>(cyls.size());
    }
    if (!sharps.empty()) {
      CncSharpEdge* arr = new CncSharpEdge[sharps.size()];
      for (size_t i = 0; i < sharps.size(); ++i) arr[i] = sharps[i];
      *outSharpPtr = arr;
      *outSharpCount = static_cast<int>(sharps.size());
    }
    return 0;
  } catch (const Standard_Failure&) {
    cx_set_err(err, errLen, "E_CNC_READ");
    return 1;
  } catch (...) {
    cx_set_err(err, errLen, "E_CNC_READ");
    return 1;
  }
}

void occt_cnc_free_cyls(void* p) { delete[] static_cast<CncCylinder*>(p); }
void occt_cnc_free_sharps(void* p) { delete[] static_cast<CncSharpEdge*>(p); }

}

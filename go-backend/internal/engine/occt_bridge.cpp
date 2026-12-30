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
#include <cstring>
#include <fstream>
#include <Message.hxx>
#include <Message_Messenger.hxx>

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

}

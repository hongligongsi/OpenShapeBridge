// OpenCascade C++ 桥接层：通过 CGO 直接链接 OpenCascade 7.9 动态库（MinGW UCRT 构建），
// 让 Go 单二进制无需 Node.js / WASM 即可读取 IGES 并写出 STEP AP214。
// MinGW UCRT 下 OCCT 7.4 头文件使用 M_PI，需先定义该宏并包含 cmath。
#ifndef _USE_MATH_DEFINES
#define _USE_MATH_DEFINES
#endif
#include <cmath>

#include <IGESControl_Reader.hxx>
#include <STEPControl_Writer.hxx>
#include <STEPControl_Reader.hxx>
#include <STEPControl_StepModelType.hxx>
#include <IFSelect_ReturnStatus.hxx>
#include <Interface_Static.hxx>
#include <TopExp_Explorer.hxx>
#include <TopAbs_ShapeEnum.hxx>
#include <Standard_Failure.hxx>
#include <cstring>
#include <Message.hxx>
#include <Message_Messenger.hxx>

static void cx_set_err(char* err, int errLen, const char* msg) {
  if (!err || errLen <= 0 || !msg) return;
  std::strncpy(err, msg, static_cast<size_t>(errLen - 1));
  err[errLen - 1] = '\0';
}

// OCCT 默认把统计/警告打印到标准输出。Go worker 用 stdout 传输 JSON 协议，
// 这里清空默认消息打印器，避免任何内核日志混进协议流。
static void cx_silence_occt() {
  Handle(Message_Messenger) messenger = Message::DefaultMessenger();
  if (!messenger.IsNull()) {
    messenger->ChangePrinters().Clear();
  }
}

extern "C" {

// 把已读入内存的 TopoDS_Shape 按 STEP AP214 写出到 outPath。
// 成功返回 0；失败返回非零并把简短错误码写入 err。
static int cx_write_step_ap214(const TopoDS_Shape& shape, const char* outPath, char* err, int errLen) {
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

}

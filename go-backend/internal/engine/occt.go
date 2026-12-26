package engine

/*
#cgo CXXFLAGS: -std=c++17
#include <stdlib.h>

// 由 occt_bridge.cpp 实现，通过 CGO 直接调用本机 OpenCascade 7.9 动态库（MSYS2 UCRT 构建）。
int occt_iges_to_step(const char* inPath, const char* outPath, char* err, int errLen);
int occt_step_to_step(const char* inPath, const char* outPath, char* err, int errLen);
int occt_verify_solid(const char* path, int* faces, int* shapeType, char* err, int errLen);
int occt_export_from_step(const char* inPath, const char* outPath, const char* format, int* triangles, char* err, int errLen);
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

// OcctVerifyResult 是 OpenCascade 独立回读 STEP 的结果。
type OcctVerifyResult struct {
	Faces     int
	ShapeType int // TopAbs_SOLID = 2
	IsSolid   bool
}

// OCCTResult 是 OpenCascade 读取输入并重写为 STEP 的结果摘要（IGES 与 STEP 输入共用）。
type OCCTResult struct {
	Engine         string
	Faces          int
	Closed         bool
	Representation string
	Bytes          int64
	SHA256         string
}

// OcctIgesToStep 通过本机 OpenCascade C++ 库读取 IGES 并写出 STEP AP214。
// 返回错误码映射为与 Node 版一致的中文可展示错误。
func OcctIgesToStep(inPath, outPath string) error {
	cin := C.CString(inPath)
	cout := C.CString(outPath)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	var errBuf [512]C.char
	rc := C.occt_iges_to_step(cin, cout, &errBuf[0], C.int(len(errBuf)))
	if rc == 0 {
		return nil
	}
	detail := C.GoString(&errBuf[0])
	switch detail {
	case "E_IGES_READ":
		return newError("E_IGES_READ", "无法读取该 IGES 文件，文件可能已损坏或不是有效的 IGES。", 400,
			"请用原建模软件重新导出 IGES（推荐 IGES 5.3），再重试转换。")
	case "E_IGES_TRANSFER":
		return newError("E_IGES_TRANSFER", "IGES 文件里没有可转换的几何体。", 400,
			"请确认文件中包含三维曲面或实体，而不是空白图纸或仅注释数据。")
	case "E_STEP_WRITE":
		return newError("E_STEP_WRITE", "STEP 写出失败，未能生成输出文件。", 500,
			"请重试；若仍失败，可先在原软件中将 IGES 导出为 STEP 再使用。")
	default:
		return newError("E_IGES_ENGINE", fmt.Sprintf("OpenCascade 转换失败（%s）。", detail), 500,
			"请确认 IGES 文件内容完整后重试。")
	}
}

// OcctStepToStep 通过本机 OpenCascade C++ 库读取 STEP/STP 并按 STEP AP214 重新写出。
// 几何不变，只做结构规范化，顺带验证源文件可被内核完整读取。
func OcctStepToStep(inPath, outPath string) error {
	cin := C.CString(inPath)
	cout := C.CString(outPath)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	var errBuf [512]C.char
	rc := C.occt_step_to_step(cin, cout, &errBuf[0], C.int(len(errBuf)))
	if rc == 0 {
		return nil
	}
	detail := C.GoString(&errBuf[0])
	switch detail {
	case "E_STEP_READ":
		return newError("E_STEP_READ", "无法读取该 STEP 文件，文件可能已损坏或不是有效的 STEP。", 400,
			"请用原建模软件重新导出 STEP（AP203 / AP214），再重试转换。")
	case "E_STEP_EMPTY":
		return newError("E_STEP_EMPTY", "STEP 文件里没有可转换的几何体。", 400,
			"请确认文件中包含三维实体或曲面，而不是空白或仅有注释数据。")
	case "E_STEP_WRITE":
		return newError("E_STEP_WRITE", "STEP 写出失败，未能生成输出文件。", 500,
			"请重试；若仍失败，请在原软件中重新导出后重试。")
	default:
		return newError("E_STEP_ENGINE", fmt.Sprintf("OpenCascade 转换失败（%s）。", detail), 500,
			"请确认 STEP 文件内容完整后重试。")
	}
}

// OcctExportFromStep 读取中间 STEP 并按目标格式写出（IGES / STL / WRL / DXF）。
// 返回三角面数（仅网格类输出有效）与错误。
func OcctExportFromStep(inPath, outPath, format string) (int, error) {
	cin := C.CString(inPath)
	cout := C.CString(outPath)
	cformat := C.CString(format)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	defer C.free(unsafe.Pointer(cformat))
	var triangles C.int
	var errBuf [512]C.char
	rc := C.occt_export_from_step(cin, cout, cformat, &triangles, &errBuf[0], C.int(len(errBuf)))
	if rc == 0 {
		return int(triangles), nil
	}
	detail := C.GoString(&errBuf[0])
	switch detail {
	case "E_STEP_READ":
		return 0, newError("E_STEP_READ", "无法读取中间 STEP 模型，转换无法继续。", 400,
			"请确认源文件包含有效的三维几何后重试。")
	case "E_STEP_EMPTY":
		return 0, newError("E_STEP_EMPTY", "源模型中没有可转换的三维几何体。", 400,
			"请确认文件中包含实体或曲面，而不是空白或仅注释数据。")
	case "E_IGES_TRANSFER":
		return 0, newError("E_IGES_WRITE", "IGES 写出失败，模型不适合以 IGES 表达。", 500, "")
	default:
		return 0, newError("E_OUTPUT_WRITE", fmt.Sprintf("写出 %s 失败（%s）。", format, detail), 500,
			"请重试；若仍失败，可先输出为 STP，再在目标软件中另存为所需格式。")
	}
}

// OcctVerifySolid 用 OpenCascade 独立回读 STEP 并检查是否为封闭实体。
func OcctVerifySolid(path string) (*OcctVerifyResult, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var faces, shapeType C.int
	var errBuf [512]C.char
	rc := C.occt_verify_solid(cpath, &faces, &shapeType, &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		return nil, newError("E_STEP_VERIFY", fmt.Sprintf("OpenCascade 回读 STEP 失败：%s", C.GoString(&errBuf[0])), 500, "")
	}
	return &OcctVerifyResult{
		Faces: int(faces), ShapeType: int(shapeType), IsSolid: int(shapeType) == 2,
	}, nil
}

// ConvertIGESToStep 使用本机 OpenCascade C++ 库把 IGES/IGS 转为 STEP AP214。
// IGES 通常以曲面/壳体为主，这里按原样转写，不强行缝合为封闭实体。
func ConvertIGESToStep(inputPath, tempOutputPath string, emit ProgressEmitter) (*OCCTResult, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	// IGES 内核不提供可度量的完成比例，只上报阶段状态，不伪造百分比。
	emit(nil, "reading", "正在加载本机 CAD 内核")
	emit(nil, "reading", "正在读取 IGES 曲面")

	if err := OcctIgesToStep(inputPath, tempOutputPath); err != nil {
		return nil, err
	}
	emit(nil, "writing", "正在写出 STEP AP214")
	data, err := os.ReadFile(tempOutputPath)
	if err != nil {
		return nil, newError("E_STEP_WRITE", "STEP 写出失败，未能生成输出文件。", 500, "")
	}
	emit(nil, "verifying", "正在校验 STEP 完整性")
	verified, err := VerifyStepFile(tempOutputPath, "E_STEP_WRITE")
	if err != nil {
		if !containsASCII(string(data), "ADVANCED_FACE") {
			return nil, newError("E_IGES_EMPTY_GEOMETRY",
				"IGES 文件中未发现可用的三维曲面或实体（可能仅含曲线、点或二维图形）。", 400,
				"请在建模软件中确认导出的是三维曲面/实体，再重试。")
		}
		return nil, err
	}
	sha, err := SHA256File(tempOutputPath)
	if err != nil {
		return nil, err
	}
	return &OCCTResult{
		Engine: "OpenCascade (CGO 原生内核)", Faces: verified.Faces,
		Closed: verified.Closed, Representation: verified.Representation,
		Bytes: verified.Bytes, SHA256: sha,
	}, nil
}

// ConvertStepToStep 使用本机 OpenCascade 把 STEP/STP 读入后按 STEP AP214 重新写出。
// 几何保持不变，仅统一文件结构与版本（适合把 AP203 等输入规范化为 AP214）。
func ConvertStepToStep(inputPath, tempOutputPath string, emit ProgressEmitter) (*OCCTResult, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	emit(nil, "reading", "正在加载本机 CAD 内核")
	emit(nil, "reading", "正在读取 STEP 模型")

	if err := OcctStepToStep(inputPath, tempOutputPath); err != nil {
		return nil, err
	}
	emit(nil, "writing", "正在写出 STEP AP214")
	data, err := os.ReadFile(tempOutputPath)
	if err != nil {
		return nil, newError("E_STEP_WRITE", "STEP 写出失败，未能生成输出文件。", 500, "")
	}
	emit(nil, "verifying", "正在校验 STEP 完整性")
	verified, err := VerifyStepFile(tempOutputPath, "E_STEP_WRITE")
	if err != nil {
		if !containsASCII(string(data), "ADVANCED_FACE") {
			return nil, newError("E_STEP_EMPTY_GEOMETRY",
				"STEP 文件中未发现可用的三维曲面或实体。", 400,
				"请确认源 STEP 包含实体或曲面，而不是空白或仅注释数据。")
		}
		return nil, err
	}
	sha, err := SHA256File(tempOutputPath)
	if err != nil {
		return nil, err
	}
	return &OCCTResult{
		Engine: "OpenCascade (CGO 原生内核)", Faces: verified.Faces,
		Closed: verified.Closed, Representation: verified.Representation,
		Bytes: verified.Bytes, SHA256: sha,
	}, nil
}

func containsASCII(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

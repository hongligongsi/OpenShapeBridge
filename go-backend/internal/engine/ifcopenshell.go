package engine

/*
ifcopenshell.go 是 IfcOpenShell 桥接层的 Go 一侧；C++ 一侧在 ifcopenshell_bridge.cpp。

与 occt.go / opennurbs（opennurbs_bridge）同一套 CGO 约定：
  - 入参路径用 C 字符串（CString 分配、defer free）；
  - 失败时 C++ 侧往 err 缓冲区写错误码字符串（如 "E_IFC_SCHEMA"），Go 侧映射为中文错误；
  - 返回值 rc 非 0 表示失败；
  - 本层只做「调用 + 错误码翻译」，业务逻辑（校验、结果组装）在 worker.go / preview.go。

IfcOpenShell 以 LGPL-3.0 静态库形式链接（未经修改的官方 0.7.1 源码），构建依赖见
scripts/build-ifcopenshell.ps1 与 scripts/build-go.ps1 的 IFCO_ROOT 段。

注意：本说明块与下面的 import "C" 之间必须空一行；紧邻 import "C" 的注释会被
cgo 当作 C 前言，其中的中文会导致编译失败（详见 occt.go 顶部说明）。
*/

/*
#cgo CXXFLAGS: -std=c++17
#include <stdlib.h>

// 由 ifcopenshell_bridge.cpp 实现，静态链接 IfcOpenShell 0.7.1（IFC2x3 / IFC4）。
// ifcopenshell_available 返回 1 表示本二进制链接了精确内核，0 表示 stub（未编译）。
int ifcopenshell_available(void);
int ifcopenshell_to_step(const char* inPath, const char* outPath, int* stats, char* err, int errLen);
int ifcopenshell_preview_stl(const char* inPath, const char* outPath, int* triangles, char* err, int errLen);
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// IfcOpenShellResult 是 IfcOpenShell 精确几何转换的源文件统计。
//   - Elements：成功求解几何的构件（IfcProduct，墙 / 柱 / 板等）数。
//   - Faces：输出的 STEP 中 B-Rep 面总数。
type IfcOpenShellResult struct {
	Elements int
	Faces    int
}

// IfcOpenShellToStep 用 IfcOpenShell 把 IFC 的参数化 / B-Rep 几何精确转换为 STEP AP214。
// 单位换算（米 → mm）在 C++ 侧完成，调用方无需关心。
func IfcOpenShellToStep(inPath, outPath string) (*IfcOpenShellResult, error) {
	cin, cout := C.CString(inPath), C.CString(outPath)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	var stats [2]C.int
	var errBuf [512]C.char
	rc := C.ifcopenshell_to_step(cin, cout, &stats[0], &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		return nil, ifcOpenShellError(C.GoString(&errBuf[0]))
	}
	return &IfcOpenShellResult{Elements: int(stats[0]), Faces: int(stats[1])}, nil
}

// IfcOpenShellPreviewToSTL 把 IFC 转成二进制 STL 预览网格（并行三角化，0.5 mm 偏差）。
// 返回三角面总数。与轻量解析器（ParseIFCToSTL）互为回退。
func IfcOpenShellPreviewToSTL(inPath, outPath string) (int, error) {
	cin, cout := C.CString(inPath), C.CString(outPath)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	var triangles C.int
	var errBuf [512]C.char
	rc := C.ifcopenshell_preview_stl(cin, cout, &triangles, &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		return 0, ifcOpenShellError(C.GoString(&errBuf[0]))
	}
	return int(triangles), nil
}

// ifcOpenShellLinked 报告当前二进制是否链接了 IfcOpenShell 精确内核。
// Windows 发行包为 true；Linux / Docker 构建（OSB_NO_IFCOPENSHELL stub）为 false，
// 此时 IFC 走轻量面片回退——启动横幅与 /api/capabilities 据此如实说明，避免用户误判。
func ifcOpenShellLinked() bool {
	return C.ifcopenshell_available() != 0
}

// ifcOpenShellError 把 IfcOpenShell 桥接层（ifcopenshell_bridge.cpp）的错误码
// 翻译成面向用户的中文错误。code 与 C 侧 err 缓冲区内容一一对应。
func ifcOpenShellError(code string) error {
	switch code {
	case "E_IFC_UNAVAILABLE":
		// 仅出现在未链接 IfcOpenShell 的构建（Linux/Docker 默认；OSB_NO_IFCOPENSHELL stub）。
		// worker / preview 收到后都会先回退轻量解析器；只有两边都失败才会把这里透传给用户。
		return newError(code, "本二进制未编译 IfcOpenShell 精确内核，无法精确求解该 IFC 的参数化几何。", 415,
			"若文件不含面片几何，请在源码构建时链接 IfcOpenShell（见 scripts/build-ifcopenshell.ps1）。")
	case "E_IFC_READ":
		return newError(code, "无法读取该 IFC 文件，文件可能已损坏或不是有效的 IFC-SPF 文本。", 400,
			"请确认文件为 ISO-10303-21 格式的 .ifc，而非 IFCXML 或压缩包；可在 BIM 软件中重新导出后重试。")
	case "E_IFC_SCHEMA":
		return newError(code, "该 IFC 文件的 schema 版本不在内置 IfcOpenShell 支持范围内（目前支持 IFC2x3 与 IFC4）。", 415,
			"请在 BIM 软件中另存为 IFC2x3 或 IFC4 格式后重试。")
	case "E_IFC_NO_GEOMETRY":
		return newError(code, "该 IFC 文件中没有可转换的三维几何。", 400,
			"请确认文件中的构件带有三维几何表达（Body representation），而不是纯属性 / 空间结构数据。")
	case "E_IFC_TRANSFER", "E_IFC_ENGINE":
		return newError(code, "IfcOpenShell 几何求解失败，部分构件无法重建。", 500,
			"请在 BIM 软件中检查模型完整性后重试；问题持续时建议改用 IFC2x3 / IFC4 导出。")
	default:
		return newError("E_IFC_ENGINE", fmt.Sprintf("IfcOpenShell 转换失败（%s）。", code), 500,
			"请确认文件几何完整后重试。")
	}
}

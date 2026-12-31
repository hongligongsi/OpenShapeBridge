package engine

/*
occt.go 是 CGO 绑定层的 Go 一侧；C++ 一侧在 occt_bridge.cpp。

为什么要经 CGO 而不是自己实现：IGES 与 STEP 的解析、写出、三角化都是 OpenCascade（OCCT）几十年积累
的 C++ 代码，自己写不现实。Go 没有官方 OCCT 绑定，所以用 CGO 直接链接本机 DLL。

与 C++ 侧的约定（所有四个函数都遵循）：
  - 入参路径用 C 字符串（CString 分配、defer free）；调用方必须保证路径存在 / 可写。
  - 出参 err 是调用方提供的缓冲区（errLen 字节），C++ 侧失败时往里写一个错误码字符串
    （如 "E_IGES_READ"），Go 侧据此映射成面向用户的中文 ConversionError。
    用错误码字符串而不是数字：错误种类会增加，字符串比魔法数字可读，且两侧不用同步一个枚举。
  - 返回值 rc：0 成功，非 0 失败。
  - 这一层不做任何业务判断，只做「调用 + 错误码翻译」；业务逻辑（读进度、校验、组装结果）在上层函数。

编译要求：需要 OCCT 头文件（CGO_CXXFLAGS 由构建脚本注入 -I<occt>/include/opencascade）
与导入库（CGO_LDFLAGS 注入 libTK*.dll.a）。运行期需要同目录的 libTK*.dll。

注意：本说明块与下面的 import "C" 之间必须空一行。紧邻 import "C" 的注释块会被 cgo 当作 C 前言
传给 gcc，里面的中文会成为裸字符导致编译失败；空行隔开后它只是普通的 Go 注释。
*/

/*
#cgo CXXFLAGS: -std=c++17
#include <stdlib.h>

// 由 occt_bridge.cpp 实现，通过 CGO 直接调用本机 OpenCascade 7.9 动态库（MSYS2 UCRT 构建）。
int occt_iges_to_step(const char* inPath, const char* outPath, char* err, int errLen);
int occt_step_to_step(const char* inPath, const char* outPath, char* err, int errLen);
int occt_verify_solid(const char* path, int* faces, int* shapeType, char* err, int errLen);
int occt_export_from_step(const char* inPath, const char* outPath, const char* format, int* triangles, char* err, int errLen);
int occt_step_preview_stl(const char* inPath, const char* outPath, int* triangles, char* err, int errLen);
int on_3dm_to_step(const char* inPath, const char* outPath, int* stats, char* err, int errLen);
// 网格类格式（OBJ / GLB / GLTF）读取：返回 C 侧分配的三角面数组（每 9 个 double 一个面）。
int occt_mesh_to_triangles(const char* inPath, const char* format, int maxTriangles,
                           double** outTriangles, int* outTriangleCount, int* outParts,
                           char* err, int errLen);
void occt_free_double_array(double* p);
// STEP 装配体按结构树拆分（XCAF）：打开会话 → 逐个取名称 / 导出零件 → 释放。
void* occt_split_step_open(const char* inPath, int maxParts, int* outCount, char* err, int errLen);
int occt_split_step_part_name(void* session, int index, char* buf, int bufLen);
int occt_split_step_export_part(void* session, int index, const char* outPath, char* err, int errLen);
// 零件几何元数据（包围盒/质心/体积/表面积）与三角化网格（供整体装配体联动预览）。
int occt_split_step_part_props(void* session, int index, double* out, char* err, int errLen);
int occt_split_step_part_mesh(void* session, int index, double** outTris, int* outCount, char* err, int errLen);
void occt_split_step_close(void* session);
// CNC 制造分析：提取 STEP 单零件的面级 B-Rep 描述、凹棱与封闭内腔。
// C++ 侧只导出几何事实，全部制造规则在 Go 侧实现（见 cnc.go / cnc_rules.go）。
enum {
  CNC_SURFACE_PLANE = 0, CNC_SURFACE_CYLINDER = 1, CNC_SURFACE_CONE = 2,
  CNC_SURFACE_SPHERE = 3, CNC_SURFACE_TORUS = 4, CNC_SURFACE_OTHER = 5
};
typedef struct {
  int type, concave;
  double normal[3], origin[3];
  double radius, minorRadius, halfAngle, uSpan, vSpan;
  double bmin[3], bmax[3];
  double area;
} CncFaceDesc;
typedef struct {
  double x0, y0, z0, x1, y1, z1, angleDeg;
  int through;
} CncEdgeDesc;
typedef struct { double center[3], size[3]; int cells; } CncVoidDesc;
void* occt_cnc_extract(const char* inPath, char* err, int errLen);
void occt_cnc_summary(void* handle, double* outMin, double* outMax,
                      int* outIsAssembly, int* outSolidCount, int* outFaceCount,
                      int* outEdgeCount, int* outShellCount);
const CncFaceDesc* occt_cnc_faces(void* handle, int* outCount);
const CncEdgeDesc* occt_cnc_sharps(void* handle, int* outCount);
const CncVoidDesc* occt_cnc_voids(void* handle, int* outCount);
void occt_cnc_free(void* handle);
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

// OcctVerifyResult 是 OpenCascade 独立回读 STEP 的结果（用 OCCT 的 BRepCheck 之类的内核能力，而不只是正则）。
//   - Faces：面数。
//   - ShapeType：OCCT 的 TopAbs_ShapeEnum，2 = TopAbs_SOLID（实体），其余值为壳 / 面 / 边等。
//   - IsSolid：ShapeType == 2 的便捷布尔。
type OcctVerifyResult struct {
	Faces     int
	ShapeType int // TopAbs_SOLID = 2
	IsSolid   bool
}

// ThreeDMResult contains geometry counts collected by the openNURBS reader.
type ThreeDMResult struct {
	Breps, Extrusions, Surfaces, BrepFaces, FailedFaces int
	Meshes, MeshTriangles, SubDFaces, SubDSkipped       int
	Curves, InstanceRefs, Skipped                       int
}

// OpenNURBSThreeDMToStep converts Rhino geometry to STEP AP214 through OCCT.
func OpenNURBSThreeDMToStep(inPath, outPath string) (*ThreeDMResult, error) {
	cin, cout := C.CString(inPath), C.CString(outPath)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	var stats [13]C.int
	var errBuf [512]C.char
	rc := C.on_3dm_to_step(cin, cout, &stats[0], &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		return nil, threeDMError(C.GoString(&errBuf[0]))
	}
	return &ThreeDMResult{Breps: int(stats[0]), Extrusions: int(stats[1]), Surfaces: int(stats[2]), BrepFaces: int(stats[3]), FailedFaces: int(stats[4]), Meshes: int(stats[5]), MeshTriangles: int(stats[6]), SubDFaces: int(stats[7]), SubDSkipped: int(stats[8]), Curves: int(stats[9]), InstanceRefs: int(stats[10]), Skipped: int(stats[11])}, nil
}

// threeDMError 把 openNURBS 桥接层（on_3dm_to_step）的原始错误码翻译成中文可展示错误。
// code 与 err 缓冲区里的内容一一对应。
func threeDMError(code string) error {
	switch code {
	case "E_3DM_READ":
		return newError(code, "无法读取该 3DM 文件，文件可能已损坏或不是有效的 Rhino 文件。", 400, "请在 Rhino 中重新打开并另存为 3DM 后重试。")
	case "E_3DM_NO_SURFACE", "E_3DM_TRANSFER":
		return newError(code, "3DM 文件中没有可转换的三维曲面或实体。", 400, "请确认文件中包含 NURBS 曲面、B-rep、挤出体、网格或 SubD。")
	default:
		return newError("E_3DM_ENGINE", fmt.Sprintf("openNURBS / OpenCascade 转换失败（%s）。", code), 500, "请确认文件几何完整后重试。")
	}
}

// StepPreviewToSTL 是 STEP 源文件的预览直读通道：读入 shape 后直接并行三角化写 STL，
// 跳过「规范化 STEP → 再读回」的中间往返（规范化对预览无增益，几何不变）。
// 返回三角面总数。
func StepPreviewToSTL(inPath, outPath string) (int, error) {
	cin, cout := C.CString(inPath), C.CString(outPath)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cout))
	var triangles C.int
	var errBuf [512]C.char
	rc := C.occt_step_preview_stl(cin, cout, &triangles, &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		code := C.GoString(&errBuf[0])
		switch code {
		case "E_STEP_READ":
			return 0, newError(code, "无法读取该 STEP 文件，文件可能已损坏或不是有效的 STEP。", 400,
				"请用原建模软件重新导出 STEP（AP203 / AP214），再重试转换。")
		case "E_STEP_EMPTY":
			return 0, newError(code, "STEP 文件里没有可预览的三维几何体。", 400,
				"请确认文件中包含三维实体或曲面，而不是空白或仅注释数据。")
		case "E_STL_WRITE":
			return 0, newError(code, "STL 预览写出失败。", 500, "请重试；若仍失败，请检查输出目录是否可写。")
		default:
			return 0, newError("E_STEP_ENGINE", fmt.Sprintf("OpenCascade 预览失败（%s）。", code), 500,
				"请确认文件几何完整后重试。")
		}
	}
	return int(triangles), nil
}

// OCCTResult 是 OpenCascade 读取输入并重写为 STEP 的结果摘要（IGES 与 STEP 输入共用）。
// 由 ConvertIGESToStep / ConvertStepToStep 填充，再经 worker.go 的 occtWorkerResult 组装进任务结果。
//   - Engine：固定 "OpenCascade (CGO 原生内核)"，前端据此显示引擎名。
//   - Faces / Closed / Representation：来自 VerifyStepFile 的回读结论。
//   - Bytes / SHA256：输出文件大小与指纹（来自磁盘，不是内存）。
type OCCTResult struct {
	Engine         string
	Faces          int
	Closed         bool
	Representation string
	Bytes          int64
	SHA256         string
}

// OcctIgesToStep 通过本机 OpenCascade C++ 库读取 IGES 并写出 STEP AP214。
// inPath / outPath 是绝对路径。失败时把 C++ 侧的错误码翻译成中文可展示错误：
//   - E_IGES_READ (400)：文件读不进来（损坏、不是 IGES）。
//   - E_IGES_TRANSFER (400)：读进来了但没有三维几何（只有曲线、点、注释）。
//   - E_STEP_WRITE (500)：写出失败。
//   - E_IGES_ENGINE (500)：其他内核错误，括号里带原始错误码供排查。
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
//
// 这是「非 STP 输出」的后半段（前半段是 produceStep 产出中间 STEP，见 worker.go）。
// format 是 OutputFormat.Key；商业格式（X_T / SAT / 3DM / C4D）不走这里，走 bridge.go。
// 网格类输出（STL / WRL / DXF）会由 OCCT 对模型做三角化，返回值 triangles 是三角化后的面数，
// 供前端显示「输出 N 三角面」；IGES 是精确曲面格式，不三角化，返回 0。
//
// 错误码：E_STEP_READ / E_STEP_EMPTY（中间文件问题，通常是源文件就没有三维几何）、
// E_IGES_WRITE（模型含 IGES 无法表达的元素）、E_OUTPUT_WRITE（其他）。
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
// 与 VerifyStepFile（正则统计关键字）的区别：这里是真正的内核级回读——OCCT 会完整解析文件并判断
// 顶层形状类型，能发现「关键字齐全但拓扑错误」的情况。目前主要在测试里用（occt_test.go），
// 用来证明自研写出器的输出能被 OCCT 当作实体读回；生产路径为了速度只用 VerifyStepFile。
// 回读失败返回 E_STEP_VERIFY（500），错误信息带 C++ 侧的原始描述。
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

// MeshFacetedResult 是 OBJ / GLB / GLTF 经 OCCT 读取并写出 STEP 的结果摘要。
//   - Written：网格→STEP 写出器的完整统计（面数、封闭性、共面合并等）。
//   - TriangleCount：从源文件读出的三角面数。
//   - Parts：含三角化的 OCCT 面数（近似为源文件里的对象/网格分块数）。
type MeshFacetedResult struct {
	Written       *StepWriteResult
	TriangleCount int
	Parts         int
}

// occtRawTriangles 用 OCCT 网格读取器读出 OBJ / GLB / GLTF 的三角面。
// 返回的切片直接指向 C 侧内存，调用方必须在用完后调用 free()（通常 defer）；
// emptyErr/readErr 的文案由调用方按场景（转换 / 拆分）提供，避免把格式名写死在这里。
func occtRawTriangles(inputPath, formatKey string, maxTriangles int) (flat []float64, parts int, free func(), err error) {
	cin := C.CString(inputPath)
	cformat := C.CString(formatKey)
	defer C.free(unsafe.Pointer(cin))
	defer C.free(unsafe.Pointer(cformat))
	var ptr *C.double
	var count, partCount C.int
	var errBuf [512]C.char
	rc := C.occt_mesh_to_triangles(cin, cformat, C.int(maxTriangles), &ptr, &count, &partCount,
		&errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		detail := C.GoString(&errBuf[0])
		switch detail {
		case "E_MESH_EMPTY":
			return nil, 0, nil, newError("E_MESH_EMPTY", fmt.Sprintf("%s 文件中没有可转换的三角面几何。", formatKey), 400,
				"请确认文件包含三角面网格，而不是仅点、线、曲线或空场景。")
		case "E_MESH_TOO_DENSE":
			return nil, 0, nil, newError("E_MESH_TOO_DENSE",
				fmt.Sprintf("模型三角面数超过本机稳定转换上限 %s 面。", formatInt(maxTriangles)), 422,
				"请先在建模软件中减面或简化网格后重试；上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。")
		case "E_MESH_MEMORY":
			return nil, 0, nil, newError("E_MESH_MEMORY", "模型过大，读取三角面时内存不足。", 500,
				"请先在建模软件中减面或拆分模型后重试。")
		case "E_MESH_FORMAT":
			return nil, 0, nil, newError("E_UNSUPPORTED_FORMAT", "不支持的网格格式："+formatKey, 415, "")
		default:
			return nil, 0, nil, newError("E_MESH_READ",
				fmt.Sprintf("无法读取该 %s 文件，文件可能已损坏或格式不受支持。", formatKey), 400,
				"请确认文件完整且为有效的 "+formatKey+" 网格文件，或先用其他软件导出为 STL 后重试。")
		}
	}
	freed := false
	freeFn := func() {
		if ptr != nil && !freed {
			freed = true
			C.occt_free_double_array(ptr)
		}
	}
	if ptr == nil || int(count) == 0 {
		freeFn()
		return nil, 0, nil, newError("E_MESH_EMPTY", fmt.Sprintf("%s 文件中没有可转换的三角面几何。", formatKey), 400,
			"请确认文件包含三角面网格，而不是仅点、线、曲线或空场景。")
	}
	return unsafe.Slice((*float64)(unsafe.Pointer(ptr)), int(count)*9), int(partCount), freeFn, nil
}

// OcctMeshToFacetedStep 用 OCCT 的 DE 网格读取器（RWObj_CafReader / RWGltf_CafReader）读取
// OBJ / GLB / GLTF 的三角面，再复用与 STL 相同的网格→B-Rep 写出器生成 STEP AP214。
// 坐标保持源文件数值，unitScale 由调用方按格式语义提供（glTF 规范单位为米 → 1000；OBJ 类无单位格式默认 1）。
// 读取结果直接以 C 缓冲包装为 Go 切片消费，避免百万面时再拷贝一份数百 MB 的数据。
func OcctMeshToFacetedStep(inputPath, outputPath, productName, formatKey string, unitScale float64,
	maxTriangles int, emit ProgressEmitter) (*MeshFacetedResult, error) {
	flat, parts, free, err := occtRawTriangles(inputPath, formatKey, maxTriangles)
	if err != nil {
		return nil, err
	}
	defer free()
	// 三角面数量 = float64 个数 / 9。
	triangleCount := len(flat) / 9
	written, err := WriteFacetedStep(flat, outputPath, productName, unitScale, func(p int, _ string) {
		if emit != nil {
			emit(intPtr(p), "writing", "正在生成 STEP 实体")
		}
	})
	if err != nil {
		return nil, err
	}
	return &MeshFacetedResult{Written: written, TriangleCount: triangleCount, Parts: parts}, nil
}

// StepSplitSession 是 STEP 装配体的 XCAF 结构树会话（C 侧持有已定位的叶子零件形状）。
// 必须调用 Close 释放；典型用法是 Open 后 defer Close，再循环 PartName / ExportPart。
type StepSplitSession struct {
	ptr   unsafe.Pointer
	Count int
}

// OpenStepAssembly 用 XCAF 读取 STEP/STP 并按产品结构树展开出全部叶子零件（实例位置已应用）。
// maxParts <= 0 表示不限制（调用方应给上限，防止异常文件拆出海量零件）。
func OpenStepAssembly(inPath string, maxParts int) (*StepSplitSession, error) {
	cin := C.CString(inPath)
	defer C.free(unsafe.Pointer(cin))
	var count C.int
	var errBuf [512]C.char
	ptr := C.occt_split_step_open(cin, C.int(maxParts), &count, &errBuf[0], C.int(len(errBuf)))
	if ptr == nil {
		detail := C.GoString(&errBuf[0])
		switch detail {
		case "E_STEP_READ":
			return nil, newError("E_STEP_READ", "无法读取该 STEP 文件，文件可能已损坏或不是有效的 STEP。", 400,
				"请用原建模软件重新导出 STEP（AP203 / AP214），再重试拆分。")
		case "E_STEP_TRANSFER":
			return nil, newError("E_STEP_TRANSFER", "STEP 文件无法解析出模型结构。", 400,
				"请确认文件包含有效的三维实体或装配结构后重试。")
		case "E_STEP_NO_PARTS":
			return nil, newError("E_SPLIT_EMPTY", "该 STEP 文件中没有可拆分的零件几何。", 400,
				"请确认文件包含三维实体或曲面，而不是空白或仅有注释数据。")
		case "E_STEP_TOO_MANY_PARTS":
			return nil, newError("E_SPLIT_TOO_MANY_PARTS",
				fmt.Sprintf("装配体包含的零件数超过上限 %d 个。", maxParts), 400,
				"请先在 CAD 软件中合并或精简装配结构后再拆分。")
		default:
			return nil, newError("E_STEP_SPLIT", fmt.Sprintf("解析 STEP 装配结构失败（%s）。", detail), 500,
				"请确认 STEP 文件完整后重试。")
		}
	}
	return &StepSplitSession{ptr: ptr, Count: int(count)}, nil
}

// PartName 返回第 index 个零件在结构树里的名称（为空时调用方生成默认名）。
func (s *StepSplitSession) PartName(index int) string {
	if s == nil || s.ptr == nil {
		return ""
	}
	buf := make([]byte, 512)
	if C.occt_split_step_part_name(s.ptr, C.int(index), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))) != 0 {
		return ""
	}
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

// ExportPart 把第 index 个零件按 STEP AP214 写到 outPath。
func (s *StepSplitSession) ExportPart(index int, outPath string) error {
	if s == nil || s.ptr == nil {
		return newError("E_STEP_SPLIT", "STEP 装配体会话已关闭。", 500, "")
	}
	cout := C.CString(outPath)
	defer C.free(unsafe.Pointer(cout))
	var errBuf [512]C.char
	rc := C.occt_split_step_export_part(s.ptr, C.int(index), cout, &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		detail := C.GoString(&errBuf[0])
		return newError("E_STEP_SPLIT", fmt.Sprintf("导出第 %d 个零件失败（%s）。", index+1, detail), 500,
			"请重试；若仍失败，请先在 CAD 软件中检查该零件几何。")
	}
	return nil
}

// PartProps 返回第 index 个零件的包围盒、质心、体积与表面积（模型单位，mm）。
// 体积 / 表面积由 OCCT 的 BRepGProp 按 B-Rep 精确计算；失败时回退到三角化估算。
func (s *StepSplitSession) PartProps(index int) (box SplitBox, centroid SplitVec3, volume, area float64, err error) {
	if s == nil || s.ptr == nil {
		return box, centroid, 0, 0, newError("E_STEP_SPLIT", "STEP 装配体会话已关闭。", 500, "")
	}
	var out [11]C.double
	var errBuf [512]C.char
	if rc := C.occt_split_step_part_props(s.ptr, C.int(index), &out[0], &errBuf[0], C.int(len(errBuf))); rc != 0 {
		return box, centroid, 0, 0, newError("E_STEP_SPLIT", fmt.Sprintf("读取第 %d 个零件几何属性失败（%s）。", index+1, C.GoString(&errBuf[0])), 500, "")
	}
	box = SplitBox{Min: [3]float64{float64(out[0]), float64(out[1]), float64(out[2])}, Max: [3]float64{float64(out[3]), float64(out[4]), float64(out[5])}}
	centroid = SplitVec3{float64(out[6]), float64(out[7]), float64(out[8])}
	return box, centroid, float64(out[9]), float64(out[10]), nil
}

// PartMesh 三角化第 index 个零件并返回扁平三角面坐标（每个面 9 个 double：3 顶点 × xyz）。
// 返回的切片是 Go 内存副本；C 侧缓冲已在此处释放。
func (s *StepSplitSession) PartMesh(index int) ([]float64, error) {
	if s == nil || s.ptr == nil {
		return nil, newError("E_STEP_SPLIT", "STEP 装配体会话已关闭。", 500, "")
	}
	var tris *C.double
	var count C.int
	var errBuf [512]C.char
	rc := C.occt_split_step_part_mesh(s.ptr, C.int(index), &tris, &count, &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		return nil, newError("E_STEP_SPLIT", fmt.Sprintf("三角化第 %d 个零件失败（%s）。", index+1, C.GoString(&errBuf[0])), 500, "")
	}
	defer func() {
		if tris != nil {
			C.occt_free_double_array(tris)
		}
	}()
	if tris == nil || count <= 0 {
		return nil, nil
	}
	// 先拷贝到 Go 切片再交给 defer 释放 C 缓冲，避免悬空引用。
	n := int(count) * 9
	out := make([]float64, n)
	cSlice := unsafe.Slice((*float64)(unsafe.Pointer(tris)), n)
	copy(out, cSlice)
	return out, nil
}

// Close 释放 XCAF 会话及其持有的形状，可重复调用。
func (s *StepSplitSession) Close() {
	if s != nil && s.ptr != nil {
		C.occt_split_step_close(s.ptr)
		s.ptr = nil
	}
}

// ConvertIGESToStep 使用本机 OpenCascade C++ 库把 IGES/IGS 转为 STEP AP214。
// IGES 通常以曲面/壳体为主，这里按原样转写，不强行缝合为封闭实体。
//
// 流程：调内核 → 读回文件做结构校验 → 算指纹 → 组装摘要。
// 进度：全程 emit(nil, …)，即只报阶段不报百分比——OCCT 不提供可度量的进度，
// 与其编一个假数字不如显示不定进度条（需求 §4.3：不伪造百分比）。
//
// 校验失败时的一个细节：若输出里连 ADVANCED_FACE 都没有，说明不是写出器的问题，
// 而是源 IGES 本身只有曲线、点或二维图形——这种情况单独报 E_IGES_EMPTY_GEOMETRY（400）并给出
// 「请确认导出的是三维曲面/实体」的提示，比笼统的「写出失败」有用得多。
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
// 结构与 ConvertIGESToStep 完全平行：调内核 → 校验 → 指纹 → 摘要；校验失败时同样区分「源文件没有三维几何」。
// 用途是「规范化 + 顺带校验源文件可读」：用户拿到的是一个已知能被 OCCT 读入、AP214 结构的干净文件。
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

// containsASCII 报告 s 是否包含子串 sub，功能等价于 strings.Contains（纯 ASCII 子串，无编码问题）。
// s 可能是几十 MB 的文件内容，这里是 O(n) 单遍扫描；它只在校验失败的路径上被调用，不影响正常流程性能。
func containsASCII(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// 曲面类型常量：与 occt_bridge.cpp 的 CNC_SURFACE_* 一一对应。
const (
	CNCFacePlane    = 0
	CNCFaceCylinder = 1
	CNCFaceCone     = 2
	CNCFaceSphere   = 3
	CNCFaceTorus    = 4
	CNCFaceOther    = 5
)

// CNCFace 是 STEP B-Rep 单个面的几何描述（全部长度单位 mm）。
// Concave 由 OCCT 实体分类器判定：外法向指向实体内部即为凹面（孔壁 / 内圆角 / 内腔面）。
type CNCFace struct {
	Type        int
	Concave     bool
	Normal      [3]float64 // 平面外法向；圆柱/圆锥/圆环的轴向
	Origin      [3]float64 // 平面采样点 / 轴线点 / 球心 / 圆环中心
	Radius      float64    // 圆柱半径 / 圆环主半径 / 球半径 / 圆锥参考半径
	MinorRadius float64    // 圆环小半径（内圆角半径）
	HalfAngle   float64    // 圆锥半角（弧度）
	USpan       float64    // 参数 u 跨度（弧度；≈2π 表示整圈）
	VSpan       float64    // 参数 v 跨度（圆柱=轴向高度 mm；圆环=管截面角跨度 rad）
	BMin        [3]float64
	BMax        [3]float64
	Area        float64
}

// CNCSharpEdge 是两相邻平面构成的凹棱（加工内尖角候选）。
// Through 由相邻面的朝向判定：两面均近似竖直 → 通尖角边；含水平面 → 盲尖角边。
type CNCSharpEdge struct {
	P0       [3]float64
	P1       [3]float64
	AngleDeg float64
	Through  bool
}

// CNCVoid 是实体分类器网格采样发现的封闭内腔（外部空气不可达的 TopAbs_OUT 连通块）。
type CNCVoid struct {
	Center [3]float64
	Size   [3]float64
	Cells  int
}

// StepCNCFeatures 是 CNC 制造分析从 STEP B-Rep 中提取的全部几何事实。
type StepCNCFeatures struct {
	Min          [3]float64
	Max          [3]float64
	IsAssembly   bool
	SolidCount   int
	ShellCount   int
	FaceCount    int
	EdgeCount    int
	Faces        []CNCFace
	SharpCorners []CNCSharpEdge
	Voids        []CNCVoid
}

// ExtractStepCNCFeatures 调用 OCCT 读取 STEP 单零件的 B-Rep 特征。
// 若输入是多零件装配体，返回 IsAssembly=true（不视为错误，由上层决定如何提示用户）。
func ExtractStepCNCFeatures(inPath string) (*StepCNCFeatures, error) {
	cin := C.CString(inPath)
	defer C.free(unsafe.Pointer(cin))
	var errBuf [512]C.char
	handle := C.occt_cnc_extract(cin, &errBuf[0], C.int(len(errBuf)))
	if handle == nil {
		detail := C.GoString(&errBuf[0])
		switch detail {
		case "E_CNC_TRANSFER":
			return nil, newError("E_CNC_READ", "STEP 文件无法解析出实体结构。", 400,
				"请确认文件包含有效的三维实体后重试。")
		case "E_CNC_EMPTY":
			return nil, newError("E_CNC_EMPTY", "该 STEP 文件中没有可分析的三维零件几何。", 400,
				"请确认导出的是单个三维零件实体，而不是空白或仅注释数据。")
		default:
			return nil, newError("E_CNC_READ", "无法读取该 STEP 文件，文件可能已损坏或不是有效的 STEP。", 400,
				"请用原建模软件重新导出 STEP（AP203 / AP214），再重试。")
		}
	}
	defer C.occt_cnc_free(handle)

	var outMin, outMax [3]C.double
	var isAssembly, solidCount, faceCount, edgeCount, shellCount C.int
	C.occt_cnc_summary(handle, &outMin[0], &outMax[0],
		&isAssembly, &solidCount, &faceCount, &edgeCount, &shellCount)
	out := &StepCNCFeatures{
		IsAssembly: isAssembly != 0,
		SolidCount: int(solidCount),
		ShellCount: int(shellCount),
		FaceCount:  int(faceCount),
		EdgeCount:  int(edgeCount),
	}
	for i := 0; i < 3; i++ {
		out.Min[i] = float64(outMin[i])
		out.Max[i] = float64(outMax[i])
	}
	// 装配体无需继续读取数组（C 侧已提前返回）；Go 侧直接返回结果供上层提示。
	if out.IsAssembly {
		return out, nil
	}

	var faceCountC, sharpCountC, voidCountC C.int
	fp := C.occt_cnc_faces(handle, &faceCountC)
	if fp != nil && faceCountC > 0 {
		raw := unsafe.Slice(fp, int(faceCountC))
		out.Faces = make([]CNCFace, 0, len(raw))
		for _, f := range raw {
			cf := CNCFace{
				Type:        int(f._type),
				Concave:     f.concave != 0,
				Radius:      float64(f.radius),
				MinorRadius: float64(f.minorRadius),
				HalfAngle:   float64(f.halfAngle),
				USpan:       float64(f.uSpan),
				VSpan:       float64(f.vSpan),
				Area:        float64(f.area),
			}
			for k := 0; k < 3; k++ {
				cf.Normal[k] = float64(f.normal[k])
				cf.Origin[k] = float64(f.origin[k])
				cf.BMin[k] = float64(f.bmin[k])
				cf.BMax[k] = float64(f.bmax[k])
			}
			out.Faces = append(out.Faces, cf)
		}
	}
	sp := C.occt_cnc_sharps(handle, &sharpCountC)
	if sp != nil && sharpCountC > 0 {
		raw := unsafe.Slice(sp, int(sharpCountC))
		out.SharpCorners = make([]CNCSharpEdge, 0, len(raw))
		for _, e := range raw {
			out.SharpCorners = append(out.SharpCorners, CNCSharpEdge{
				P0:       [3]float64{float64(e.x0), float64(e.y0), float64(e.z0)},
				P1:       [3]float64{float64(e.x1), float64(e.y1), float64(e.z1)},
				AngleDeg: float64(e.angleDeg),
				Through:  e.through != 0,
			})
		}
	}
	vp := C.occt_cnc_voids(handle, &voidCountC)
	if vp != nil && voidCountC > 0 {
		raw := unsafe.Slice(vp, int(voidCountC))
		out.Voids = make([]CNCVoid, 0, len(raw))
		for _, v := range raw {
			cv := CNCVoid{Cells: int(v.cells)}
			for k := 0; k < 3; k++ {
				cv.Center[k] = float64(v.center[k])
				cv.Size[k] = float64(v.size[k])
			}
			out.Voids = append(out.Voids, cv)
		}
	}
	return out, nil
}

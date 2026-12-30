package engine

import (
	"path/filepath"
	"strings"
)

// Format 描述一种输入格式；builtin=false 表明需接入已授权的桥接引擎。
//
// 这张表是「支持哪些输入」的唯一事实来源：服务端用它校验上传扩展名（FormatForFilename），
// 前端用它渲染文件选择器的 accept、拖拽校验与「支持转换的文件格式」文案（经 /api/capabilities 下发）。
// 新增一种输入格式从这里开始，步骤见 docs/project-structure.md §10.3。
//
// 字段：
//   - Key：格式的内部标识，也是前端 FormatKey 联合类型的成员（如 "STL"、"SLDPRT"）。
//   - Label / Name：短标签（徽标、列表用）与完整名称（提示文案用）。
//   - Exts：可接受的扩展名（小写、不含点）。同一格式可有多个（IGES 的 igs / iges）。
//   - Builtin：true 表示本仓库自带引擎能转换为 STEP；false 表示转换需由本机桥接引擎处理。
//   - BridgeInput：传给桥接引擎的「输入格式名」（CrossManager 的格式代码），仅 Builtin=false 时有意义。
//     json:"-"：这是实现细节，不下发给前端。
//   - Note：面向用户的一句话转换说明。
//   - ViewEngine：查看器采用哪条解码链路，与 Builtin 相互独立（浏览器直读格式未必能转 STEP）：
//       browser  Three.js loader 在浏览器内直读（STL / OBJ / PLY / GLB / GLTF / 3MF）
//       canvas   浏览器内 Canvas 2D 解析（DXF）
//       occt     本机 OpenCascade 三角化为预览网格（STEP / IGES）
//       ifc      本机轻量 IFC-SPF 解析器提取三角面（IFC）
//       bridge   本机授权桥接引擎先转 STEP，再由 OCCT 三角化（X_T / SAT / JT / PRT / SLDPRT / SLDASM）
//       external 外部 DWG 解码器（ODA / LibreDWG）先转 DXF，再由 2D 视图渲染
//   - ViewMode / ViewNote：默认视图（3d / 2d）与如实标注的解码说明，供查看器页面展示。
type Format struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Name        string   `json:"name"`
	Exts        []string `json:"exts"`
	Builtin     bool     `json:"builtin"`
	BridgeInput string   `json:"-"`
	Note        string   `json:"note"`
	ViewEngine  string   `json:"viewEngine"`
	ViewMode    string   `json:"viewMode"`
	ViewNote    string   `json:"viewNote"`
}

// FORMATS 是全部输入格式，顺序即前端列表的默认顺序。
// 与 Node 版 server/formats.mjs 保持一致——两版的 Key、Exts、Builtin 必须相同，否则切换后端时
// 同一个文件会在一边被接受、另一边被拒绝。
var FORMATS = []Format{
	{Key: "STEP", Label: "STEP", Name: "STEP / STP 模型", Exts: []string{"step", "stp"}, Builtin: true, BridgeInput: "STEP",
		Note:       "内置 OpenCascade 读取并按 STEP AP214 规范化写出",
		ViewEngine: "occt", ViewMode: "3d", ViewNote: "本机 OpenCascade 读取并三角化，以三维网格预览"},
	{Key: "STL", Label: "STL", Name: "STL 三角网格", Exts: []string{"stl"}, Builtin: true, BridgeInput: "STL",
		Note:       "内置网格转 B-Rep 引擎，单文件上限 200 MB",
		ViewEngine: "browser", ViewMode: "3d", ViewNote: "浏览器本地直接解析并渲染三维网格"},
	{Key: "OBJ", Label: "OBJ", Name: "OBJ 网格模型", Exts: []string{"obj"}, Builtin: true, BridgeInput: "OBJ",
		Note:       "内置网格读取并转为 STEP（按毫米处理）",
		ViewEngine: "browser", ViewMode: "3d", ViewNote: "浏览器本地直接解析 OBJ 网格；附带 .mtl 时一并读取"},
	{Key: "3MF", Label: "3MF", Name: "3MF 增材制造模型", Exts: []string{"3mf"}, Builtin: false, BridgeInput: "3MF",
		Note:       "浏览器可直接查看；转 STEP 需要桥接引擎",
		ViewEngine: "browser", ViewMode: "3d", ViewNote: "浏览器本地解包 ZIP/3MF 并渲染三维网格与材质"},
	{Key: "PLY", Label: "PLY", Name: "PLY 点云 / 网格", Exts: []string{"ply"}, Builtin: true, BridgeInput: "PLY",
		Note:       "内置 PLY 解析并转为 STEP（按毫米处理；点云不可转换）",
		ViewEngine: "browser", ViewMode: "3d", ViewNote: "浏览器本地直接解析 PLY 网格或点云"},
	{Key: "GLB", Label: "GLB", Name: "GLB 二进制 glTF", Exts: []string{"glb"}, Builtin: true, BridgeInput: "GLTF",
		Note:       "内置 glTF 2.0 读取并转为 STEP（规范单位为米→毫米）",
		ViewEngine: "browser", ViewMode: "3d", ViewNote: "浏览器本地解析 glTF 2.0 二进制场景"},
	{Key: "IGES", Label: "IGES", Name: "IGES / IGS 曲面", Exts: []string{"igs", "iges"}, Builtin: true, BridgeInput: "IGES",
		Note:       "内置 OpenCascade IGES 读取引擎",
		ViewEngine: "occt", ViewMode: "3d", ViewNote: "本机 OpenCascade 读取并三角化，以三维网格预览"},
	{Key: "X_T", Label: "X_T", Name: "Parasolid 模型", Exts: []string{"x_t"}, Builtin: false, BridgeInput: "PARASOLID",
		Note:       "需要桥接引擎（如 CrossManager Advanced）",
		ViewEngine: "bridge", ViewMode: "3d", ViewNote: "无开源解码器；需本机授权桥接引擎转 STEP 后预览"},
	{Key: "JT", Label: "JT", Name: "JT 轻量化模型", Exts: []string{"jt"}, Builtin: false, BridgeInput: "JT",
		Note:       "需要桥接引擎（如 CrossManager Advanced）",
		ViewEngine: "bridge", ViewMode: "3d", ViewNote: "无开源解码器；需本机授权桥接引擎转 STEP 后预览"},
	{Key: "SAT", Label: "SAT", Name: "ACIS 实体模型", Exts: []string{"sat"}, Builtin: false, BridgeInput: "ACIS",
		Note:       "需要桥接引擎（如 CrossManager Advanced）",
		ViewEngine: "bridge", ViewMode: "3d", ViewNote: "无开源解码器；需本机授权桥接引擎转 STEP 后预览"},
	{Key: "3DM", Label: "3DM", Name: "Rhino 3DM 模型", Exts: []string{"3dm"}, Builtin: true,
		Note:       "内置 openNURBS 解码器读取并转换为 STEP AP214",
		ViewEngine: "occt", ViewMode: "3d", ViewNote: "内置 openNURBS / OpenCascade 读取并三角化预览"},
	{Key: "GLTF", Label: "GLTF", Name: "glTF 场景", Exts: []string{"gltf"}, Builtin: true, BridgeInput: "GLTF",
		Note:       "内置 glTF 2.0 读取并转为 STEP（米→毫米；外链 .bin 请改用 GLB）",
		ViewEngine: "browser", ViewMode: "3d", ViewNote: "浏览器本地解析 glTF 2.0 场景；外链贴图不会向网络请求"},
	{Key: "PRT", Label: "PRT", Name: "Creo / NX 零件", Exts: []string{"prt"}, Builtin: false, BridgeInput: "CREO",
		Note:       "需要桥接引擎；可用 CX_BRIDGE_PRT_FORMAT 指定 CREO 或 UNIGRAPHICS",
		ViewEngine: "bridge", ViewMode: "3d", ViewNote: "无开源解码器；需本机授权桥接引擎转 STEP 后预览"},
	{Key: "SLDPRT", Label: "SLDPRT", Name: "SolidWorks 零件", Exts: []string{"sldprt"}, Builtin: false, BridgeInput: "SOLIDWORKS",
		Note:       "需要桥接引擎（如 CrossManager Advanced）",
		ViewEngine: "bridge", ViewMode: "3d", ViewNote: "无开源解码器；需本机授权桥接引擎转 STEP 后预览"},
	{Key: "SLDASM", Label: "SLDASM", Name: "SolidWorks 装配体", Exts: []string{"sldasm"}, Builtin: false, BridgeInput: "SOLIDWORKS",
		Note:       "需要桥接引擎；装配层级是否保留取决于引擎与配置",
		ViewEngine: "bridge", ViewMode: "3d", ViewNote: "无开源解码器；需本机授权桥接引擎转 STEP 后预览"},
	{Key: "IFC", Label: "IFC", Name: "IFC 建筑信息模型", Exts: []string{"ifc"}, Builtin: true,
		Note:       "内置 IfcOpenShell 精确几何转换（IFC2x3 / IFC4；其余 schema 回退面片解析）",
		ViewEngine: "ifc", ViewMode: "3d", ViewNote: "本机 IfcOpenShell 求解参数化几何后三角化预览"},
	{Key: "DWG", Label: "DWG", Name: "DWG 二维图纸", Exts: []string{"dwg"}, Builtin: false, BridgeInput: "DWG",
		Note:       "需要本机外部 DWG 解码器（ODA / LibreDWG）",
		ViewEngine: "external", ViewMode: "2d", ViewNote: "二进制专有格式；需配置 CX_DWG_CONVERTER_CMD 转为 DXF 后查看"},
	{Key: "DXF", Label: "DXF", Name: "DXF 二维图纸", Exts: []string{"dxf"}, Builtin: false, BridgeInput: "DXF",
		Note:       "浏览器可直接查看二维图纸；转 STEP 需要桥接引擎",
		ViewEngine: "canvas", ViewMode: "2d", ViewNote: "浏览器本地解析 DXF 图元，以二维图纸视图渲染"},
}

// OutputFormat 描述一种可选的输出目标格式。
// Status: "ready" 表示本机可直接写出；"bridge-required" 表示需接入已授权的桥接引擎。
//
// 字段：
//   - Key：格式标识（"STP" / "IGES" / "STL" / "WRL" / "DXF" / "X_T" / "SAT" / "3DM" / "C4D"），
//     同时是 /api/convert 请求体 outputFormat 字段的取值（大小写不敏感，见 OutputFormatForKey）。
//   - Label / Name / Ext：短标签、完整名称、输出文件扩展名。Ext 决定落盘文件名、下载名与 Content-Type。
//   - Status：见上。"bridge-required" 的格式在没有桥接引擎时会被 Manager.startLocked 直接拒绝
//     （E_BRIDGE_REQUIRED），不会启动子进程。
//   - Badge：卡片上的角标文案（如「热门」「桥接」），可空；omitempty 让空值不出现在 JSON 里。
//   - BridgeCode：传给桥接引擎的「输出格式名」，仅 bridge-required 时有意义；json:"-"。
//   - Note：面向用户的一句话说明，卡片上直接显示。
type OutputFormat struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Ext        string `json:"ext"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Badge      string `json:"badge,omitempty"`
	Note       string `json:"note"`
	BridgeCode string `json:"-"`
}

// OUTPUT_FORMATS 按模型格式转换页的格式卡片顺序排列：前 5 个内置直接写出，后 4 个经授权桥接写出。
// 商业专有格式（Parasolid / ACIS / Rhino / Cinema 4D）不能由开源内核写出，必须如实标注。
// 第一个（STP）是默认输出格式——CreateJobs 在 outputKey 为空时用它。
var OUTPUT_FORMATS = []OutputFormat{
	{Key: "STP", Label: "STP", Ext: "stp", Name: "STEP AP214 标准模型", Status: "ready",
		Note: "内置：STL 网格重建 B-Rep，IGES/STEP 经 OpenCascade 规范化写出"},
	{Key: "STL", Label: "STL", Ext: "stl", Name: "STL 三角网格", Status: "ready",
		Note: "内置：OpenCascade 三角化后写出二进制 STL，单位 mm"},
	{Key: "X_T", Label: "X_T", Ext: "x_t", Name: "Parasolid 模型", Status: "bridge-required",
		BridgeCode: "PARASOLID", Note: "需要本机已授权的桥接引擎支持 Parasolid 输出"},
	{Key: "IGES", Label: "IGES", Ext: "igs", Name: "IGES 5.3 曲面", Status: "ready", Badge: "热门",
		Note: "内置：OpenCascade 写出 IGES 5.3，单位 mm"},
	{Key: "SAT", Label: "SAT", Ext: "sat", Name: "ACIS 实体模型", Status: "bridge-required",
		BridgeCode: "ACIS", Note: "需要本机已授权的桥接引擎支持 ACIS SAT 输出"},
	{Key: "WRL", Label: "WRL", Ext: "wrl", Name: "VRML 2.0 网页三维", Status: "ready",
		Note: "内置：OpenCascade 三角化后写出 VRML 2.0 场景，单位 mm"},
	{Key: "C4D", Label: "C4D", Ext: "c4d", Name: "Cinema 4D 场景", Status: "bridge-required",
		BridgeCode: "C4D", Note: "需要自定义桥接命令（CX_BRIDGE_CMD）支持 Cinema 4D 输出"},
	{Key: "DXF", Label: "DXF", Ext: "dxf", Name: "DXF R12 三维面", Status: "ready",
		Note: "内置：按三角网格写出 DXF R12 3DFACE 实体，单位 mm"},
	{Key: "3DM", Label: "3DM", Ext: "3dm", Name: "Rhino 3DM 模型", Status: "bridge-required", Badge: "桥接",
		BridgeCode: "RHINO", Note: "需要本机已授权的桥接引擎支持 Rhino 3DM 输出"},
}

// ARCHIVE_EXTS 是允许导入的压缩包扩展名（小写、不含点）。用 map 而不是切片：调用方只需要「是不是」的判断。
// ZIP 由 Go 标准库解包；RAR / 7Z 需要 7za.exe（见 server/archive.go 的 find7za）。
var ARCHIVE_EXTS = map[string]bool{"zip": true, "rar": true, "7z": true}

// 下面四个是包初始化时建好的查找表，把「线性扫描切片」变成「O(1) 查 map」。
// 用 func() 立即执行是为了在初始化时用循环填充，而不必手写每个条目（漏一个就是运行时 bug）。

// outputByKey：输出格式 Key → OutputFormat。
var outputByKey = func() map[string]OutputFormat {
	m := make(map[string]OutputFormat, len(OUTPUT_FORMATS))
	for _, f := range OUTPUT_FORMATS {
		m[f.Key] = f
	}
	return m
}()

// PublicOutputFormats 返回输出格式清单的副本（浅拷贝：OutputFormat 没有引用类型字段，浅拷贝即安全），
// 供 /api/capabilities 下发。返回副本是为了让调用方无法修改全局 OUTPUT_FORMATS。
func PublicOutputFormats() []OutputFormat {
	out := make([]OutputFormat, len(OUTPUT_FORMATS))
	copy(out, OUTPUT_FORMATS)
	return out
}

// OutputFormatForKey 查找目标输出格式，未命中时返回 ok=false。
func OutputFormatForKey(key string) (OutputFormat, bool) {
	f, ok := outputByKey[strings.ToUpper(strings.TrimSpace(key))]
	return f, ok
}

var extToFormat = func() map[string]Format {
	m := make(map[string]Format)
	for _, f := range FORMATS {
		for _, ext := range f.Exts {
			m[ext] = f
		}
	}
	return m
}()

var formatByKey = func() map[string]Format {
	m := make(map[string]Format)
	for _, f := range FORMATS {
		m[f.Key] = f
	}
	return m
}()

// ExtOf 返回文件名的扩展名（小写、不含点）。无扩展名时返回空串。
// 用 filepath.Ext 而不是手找 "."：它能正确处理 "a.b/c" 这类路径里的点。
func ExtOf(filename string) string {
	ext := filepath.Ext(filename)
	return strings.ToLower(strings.TrimPrefix(ext, "."))
}

// FormatForFilename 由文件名的扩展名查输入格式。ok=false 表示扩展名不在支持列表里（调用方应返回 415）。
// 只看扩展名、不看内容：内容校验留给解析阶段（如 ParseSTL 会识别真实格式）。
func FormatForFilename(filename string) (Format, bool) {
	f, ok := extToFormat[ExtOf(filename)]
	return f, ok
}

// FormatForKey 由 Key 查输入格式（精确匹配、区分大小写）。ok=false 表示未知 Key。
// Job.FormatKey 等内部字段存的就是 Key，用这个函数反查 Builtin 等属性。
func FormatForKey(key string) (Format, bool) {
	f, ok := formatByKey[key]
	return f, ok
}

// PublicFormats 返回全部输入格式的副本，供 /api/capabilities 序列化下发。
// 返回副本而不是 FORMATS 本身：防止调用方（或 JSON 序列化过程中的意外）修改全局表。
// Exts 切片也单独拷贝一份，否则副本与原表仍共享底层数组。
func PublicFormats() []Format {
	out := make([]Format, len(FORMATS))
	for i, f := range FORMATS {
		cp := f
		cp.Exts = append([]string(nil), f.Exts...)
		out[i] = cp
	}
	return out
}

// AllowedExts 返回全部受支持的输入扩展名（按 FORMATS 顺序展开，含同一格式的多个别名）。
// 前端用它拼文件选择器的 accept 属性与「当前支持 …」的错误提示。
func AllowedExts() []string {
	out := make([]string, 0, len(extToFormat))
	for _, f := range FORMATS {
		out = append(out, f.Exts...)
	}
	return out
}

// BridgeInfo 描述外部桥接引擎的接入状态（解析逻辑见 bridge.go 的 ResolveBridge）。
//   - Configured：是否已配置好可用的桥接引擎。false 时所有 Builtin=false 的输入与 bridge-required 的输出都会被拒绝。
//   - Kind："custom"（CX_BRIDGE_CMD）、"crossmanager"（CrossManager CLI）或空串（未配置）。
//   - Label：引擎的短名，会出现在错误信息里（「当前未接入桥接引擎」）。
//   - Detail：面向用户的状态说明，显示在「引擎状态」卡片里。
//   - Hint：未配置或配置有误时给用户的接入建议，显示在错误提示下方。
type BridgeInfo struct {
	Configured bool   `json:"configured"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	Detail     string `json:"detail"`
	Hint       string `json:"hint"`
}

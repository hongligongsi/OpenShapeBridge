package engine

import (
	"path/filepath"
	"strings"
)

// Format 描述一种输入格式；builtin=false 表明需接入已授权的桥接引擎。
type Format struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Name        string   `json:"name"`
	Exts        []string `json:"exts"`
	Builtin     bool     `json:"builtin"`
	BridgeInput string   `json:"-"`
	Note        string   `json:"note"`
}

// FORMATS 与 Node 版 server/formats.mjs 完全一致。
var FORMATS = []Format{
	{Key: "STL", Label: "STL", Name: "STL 三角网格", Exts: []string{"stl"}, Builtin: true, BridgeInput: "STL",
		Note: "内置网格转 B-Rep 引擎，单文件上限 100 MB"},
	{Key: "SLDPRT", Label: "SLDPRT", Name: "SolidWorks 零件", Exts: []string{"sldprt"}, Builtin: false, BridgeInput: "SOLIDWORKS",
		Note: "需要桥接引擎（如 CrossManager Advanced）"},
	{Key: "SLDASM", Label: "SLDASM", Name: "SolidWorks 装配体", Exts: []string{"sldasm"}, Builtin: false, BridgeInput: "SOLIDWORKS",
		Note: "需要桥接引擎；装配层级是否保留取决于引擎与配置"},
	{Key: "PRT", Label: "PRT", Name: "Creo / NX 零件", Exts: []string{"prt"}, Builtin: false, BridgeInput: "CREO",
		Note: "需要桥接引擎；可用 CX_BRIDGE_PRT_FORMAT 指定 CREO 或 UNIGRAPHICS"},
	{Key: "IGES", Label: "IGES", Name: "IGES 曲面", Exts: []string{"igs", "iges"}, Builtin: true, BridgeInput: "IGES",
		Note: "内置 OpenCascade IGES 读取引擎"},
	{Key: "STEP", Label: "STEP", Name: "STEP 模型", Exts: []string{"step", "stp"}, Builtin: true, BridgeInput: "STEP",
		Note: "内置 OpenCascade 读取并按 STEP AP214 规范化写出"},
	{Key: "X_T", Label: "X_T", Name: "Parasolid 模型", Exts: []string{"x_t"}, Builtin: false, BridgeInput: "PARASOLID",
		Note: "需要桥接引擎（如 CrossManager Advanced）"},
	{Key: "JT", Label: "JT", Name: "JT 轻量化模型", Exts: []string{"jt"}, Builtin: false, BridgeInput: "JT",
		Note: "需要桥接引擎（如 CrossManager Advanced）"},
	{Key: "SAT", Label: "SAT", Name: "ACIS 实体模型", Exts: []string{"sat"}, Builtin: false, BridgeInput: "ACIS",
		Note: "需要桥接引擎（如 CrossManager Advanced）"},
	{Key: "3DM", Label: "3DM", Name: "Rhino 3DM 模型", Exts: []string{"3dm"}, Builtin: false, BridgeInput: "RHINO",
		Note: "需要桥接引擎（如 CrossManager Advanced，需支持 Rhino 3DM）"},
}

// OutputFormat 描述一种可选的输出目标格式。
// Status: "ready" 表示本机可直接写出；"bridge-required" 表示需接入已授权的桥接引擎。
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

// OUTPUT_FORMATS 按工作台格式卡片顺序排列：前 5 个内置直接写出，后 4 个经授权桥接写出。
// 商业专有格式（Parasolid / ACIS / Rhino / Cinema 4D）不能由开源内核写出，必须如实标注。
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

// ARCHIVE_EXTS 是允许导入的压缩包扩展名。
var ARCHIVE_EXTS = map[string]bool{"zip": true, "rar": true, "7z": true}

var outputByKey = func() map[string]OutputFormat {
	m := make(map[string]OutputFormat, len(OUTPUT_FORMATS))
	for _, f := range OUTPUT_FORMATS {
		m[f.Key] = f
	}
	return m
}()

// PublicOutputFormats 返回输出格式清单的副本。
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

func ExtOf(filename string) string {
	ext := filepath.Ext(filename)
	return strings.ToLower(strings.TrimPrefix(ext, "."))
}

func FormatForFilename(filename string) (Format, bool) {
	f, ok := extToFormat[ExtOf(filename)]
	return f, ok
}

func FormatForKey(key string) (Format, bool) {
	f, ok := formatByKey[key]
	return f, ok
}

func PublicFormats() []Format {
	out := make([]Format, len(FORMATS))
	for i, f := range FORMATS {
		cp := f
		cp.Exts = append([]string(nil), f.Exts...)
		out[i] = cp
	}
	return out
}

func AllowedExts() []string {
	out := make([]string, 0, len(extToFormat))
	for _, f := range FORMATS {
		out = append(out, f.Exts...)
	}
	return out
}

// BridgeInfo 描述外部桥接引擎的接入状态（解析逻辑见 bridge.go）。
type BridgeInfo struct {
	Configured bool   `json:"configured"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	Detail     string `json:"detail"`
	Hint       string `json:"hint"`
}

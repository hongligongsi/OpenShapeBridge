package engine

import (
	"path/filepath"
	"strings"
)

// Format 描述一种输入格式；builtin=false 表明需接入已授权的桥接引擎。
type Format struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Name       string   `json:"name"`
	Exts       []string `json:"exts"`
	Builtin    bool     `json:"builtin"`
	BridgeInput string  `json:"-"`
	Note       string   `json:"note"`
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

// ARCHIVE_EXTS 是允许导入的压缩包扩展名。
var ARCHIVE_EXTS = map[string]bool{"zip": true, "rar": true, "7z": true}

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

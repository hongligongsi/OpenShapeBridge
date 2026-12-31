package engine

import "strings"

// EngineStatus 是右侧「引擎状态」卡片的一行。
//
// 与 KernelStatus 的区别：内核（OCCT / openNURBS / IfcOpenShell…）描述「底层库在不在」，
// 引擎按「输入格式 → 输出 / 查看链路」组织，用户一眼就能看出某个扩展名由谁处理、当前能不能用。
//
// Status 取值：
//   - ready：本机可直接处理；
//   - bridge-required：需要已授权的商业桥接引擎（可选的原生 CAD 链路）；
//   - decoder-required：需要外部解码器（DWG → DXF 的 LibreDWG / 自定义命令）。
type EngineStatus struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Status  string   `json:"status"`
	Tag     string   `json:"tag"`
	Detail  string   `json:"detail"`
	Formats []string `json:"formats"`
}

// ResolveEngines 汇总「引擎状态」卡片的数据，顺序固定：
// STL → IGES → STEP → 3DM → 网格（OBJ / PLY / GLB / GLTF）→ IFC → DXF → DWG → 原生 CAD 桥接。
//
// 前四行是单格式内置链路，保持与启动横幅 / 文档一致的表述；
// 网格与 IFC 两行补齐其余可转 STEP 的内置输入，DXF / DWG 两行如实说明 2D 图纸查看链路。
// IFC 是否走精确内核、DWG 解码器是否可用、桥接是否接入，都按本机实况动态给出，不写死。
func ResolveEngines() []EngineStatus {
	bridge := ResolveBridge()
	dwgReady, dwgLabel, dwgHint := resolveDwgDecoder()
	ifcReady := ifcOpenShellLinked()

	// IFC 始终可转 STEP（精确内核或轻量面片回退），只是标签与说明按实况区分。
	ifcTag, ifcDetail := "内置", "IfcOpenShell 精确求解 IFC2x3 / IFC4 几何（米 → 毫米）并转写为 STEP AP214。"
	if !ifcReady {
		ifcTag = "内置 · 轻量回退"
		ifcDetail = "本二进制未链接 IfcOpenShell，IFC 走内置轻量面片解析回退并转写为 STEP AP214。"
	}

	// DWG 是查看链路：需要外部解码器先转 DXF，不参与 STEP 转换。
	dwgStatus, dwgTag, dwgDetail := "decoder-required", "需外部解码器", dwgHint
	if dwgHint != "" && !strings.HasSuffix(dwgHint, "。") {
		dwgDetail += "。" // 统一以句号结尾，与卡片其它说明保持一致
	}
	if dwgReady {
		dwgStatus, dwgTag = "ready", "已接入 · "+dwgLabel
		dwgDetail = dwgLabel + " 已就绪：DWG 先转为 DXF，再在查看器以 2D 图纸渲染（其余格式不受影响）。"
	}

	return []EngineStatus{
		{ID: "stl", Label: "STL → STP", Status: "ready", Tag: "内置",
			Detail: "流式重建 B-Rep：封闭网格输出实体，存在开放边时如实输出曲面壳体。", Formats: []string{"STL"}},
		{ID: "iges", Label: "IGES / IGS → STP", Status: "ready", Tag: "内置",
			Detail: "OpenCascade C++ 读取并转写为 STEP AP214；按源文件的曲面/壳体结构输出。", Formats: []string{"IGES"}},
		{ID: "step", Label: "STEP / STP → STP", Status: "ready", Tag: "内置",
			Detail: "OpenCascade 读取 STEP 并按 AP214 重新写出，几何不变，用于规范化与完整性校验。", Formats: []string{"STEP"}},
		{ID: "3dm", Label: "Rhino 3DM → STP", Status: "ready", Tag: "内置",
			Detail: "内置 openNURBS 读取 NURBS / B-rep / 挤出 / 网格 / SubD 并转换为 STEP AP214。", Formats: []string{"3DM"}},
		{ID: "mesh", Label: "OBJ / PLY / GLB / GLTF → STP", Status: "ready", Tag: "内置",
			Detail: "内置网格读取并转为 STEP AP214：OBJ / PLY 按毫米处理，glTF 2.0 按规范米→毫米；PLY 点云仅查看不转换。",
			Formats: []string{"OBJ", "PLY", "GLB", "GLTF"}},
		{ID: "ifc", Label: "IFC → STP", Status: "ready", Tag: ifcTag, Detail: ifcDetail, Formats: []string{"IFC"}},
		{ID: "dxf", Label: "DXF → 2D 图纸查看", Status: "ready", Tag: "内置",
			Detail: "浏览器内 Canvas 2D 解析 DXF 图元并渲染；DXF 不参与 STEP 转换（转 STEP 需桥接引擎）。", Formats: []string{"DXF"}},
		{ID: "dwg", Label: "DWG → DXF（图纸查看）", Status: dwgStatus, Tag: dwgTag, Detail: dwgDetail, Formats: []string{"DWG"}},
		{ID: "native", Label: "原生 CAD → STP",
			Status: map[bool]string{true: "ready", false: "bridge-required"}[bridge.Configured],
			Tag:    map[bool]string{true: "桥接已接入", false: "需桥接引擎"}[bridge.Configured],
			Detail: bridge.Detail, Formats: []string{"SLDPRT", "SLDASM", "PRT", "X_T", "JT", "SAT"}},
	}
}

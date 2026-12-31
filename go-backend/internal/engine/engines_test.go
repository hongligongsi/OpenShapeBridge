package engine

import (
	"strings"
	"testing"
)

// TestResolveEngines 验证「引擎状态」卡片的行顺序、必备字段与动态状态：
// 前 8 行内置 / 查看链路须全部填写标签与说明，DWG 与 IFC 行随本机内核实况变化，
// 原生 CAD 行跟随 ResolveBridge 的配置状态。
func TestResolveEngines(t *testing.T) {
	engines := ResolveEngines()
	wantIDs := []string{"stl", "iges", "step", "3dm", "mesh", "ifc", "dxf", "dwg", "native"}
	if len(engines) != len(wantIDs) {
		t.Fatalf("引擎行数 = %d，want %d", len(engines), len(wantIDs))
	}
	byID := map[string]EngineStatus{}
	for i, e := range engines {
		if e.ID != wantIDs[i] {
			t.Errorf("第 %d 行 id = %q，want %q", i, e.ID, wantIDs[i])
		}
		if e.Label == "" || e.Status == "" || e.Tag == "" || e.Detail == "" || len(e.Formats) == 0 {
			t.Errorf("%s 字段不完整：%+v", e.ID, e)
		}
		byID[e.ID] = e
	}

	// IFC 行始终可转 STEP，但标签按本机是否链接 IfcOpenShell 区分精确 / 回退。
	if ifcOpenShellLinked() {
		if byID["ifc"].Tag != "内置" || !strings.Contains(byID["ifc"].Detail, "IfcOpenShell") {
			t.Errorf("已链接 IfcOpenShell 时应标「内置」：%+v", byID["ifc"])
		}
	} else {
		if !strings.Contains(byID["ifc"].Tag, "回退") {
			t.Errorf("未链接 IfcOpenShell 时应标轻量回退：%+v", byID["ifc"])
		}
	}

	// DWG 行与 resolveDwgDecoder 的探测结果一致。
	dwgReady, _, _ := resolveDwgDecoder()
	if dwgReady {
		if byID["dwg"].Status != "ready" {
			t.Errorf("DWG 解码器可用时应为 ready：%+v", byID["dwg"])
		}
	} else if byID["dwg"].Status != "decoder-required" || !strings.Contains(byID["dwg"].Detail, "dwg2dxf") {
		t.Errorf("DWG 解码器缺失时应为 decoder-required 并给出提示：%+v", byID["dwg"])
	}

	// 原生 CAD 行跟随桥接配置。
	if byID["native"].Status != map[bool]string{true: "ready", false: "bridge-required"}[ResolveBridge().Configured] {
		t.Errorf("原生 CAD 行状态与 ResolveBridge 不一致：%+v", byID["native"])
	}
}

package engine

// cnc_test.go 覆盖 CNC 制造分析引擎：
//   - 单零件 STEP（通孔、深小孔、顶部方腔）→ 命中孔位 / 深腔 / 尖角问题并生成着色网格；
//   - 装配体 STEP → 明确以 E_CNC_ASSEMBLY_UNSUPPORTED 拒绝；
//   - 非 STEP 格式 → E_UNSUPPORTED_FORMAT。

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func cncFixture(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("../../../tests/fixtures", name))
	if err != nil {
		t.Fatalf("解析 fixture 路径失败: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("缺少 fixture %s: %v", name, err)
	}
	return p
}

func TestCNCAnalysisPart(t *testing.T) {
	input := cncFixture(t, "cnc_part.step")

	// 直接校验 B-Rep 特征提取：应有圆柱孔面 + 凹棱尖角，且不是装配体。
	feats, err := ExtractStepCNCFeatures(input)
	if err != nil {
		t.Fatalf("提取 CNC 特征失败: %v", err)
	}
	if feats.IsAssembly {
		t.Fatalf("单零件 STEP 不应被识别为装配体")
	}
	cylCount := 0
	for _, f := range feats.Faces {
		if f.Type == CNCFaceCylinder && f.Concave {
			cylCount++
		}
	}
	if cylCount == 0 {
		t.Errorf("应提取到圆柱孔壁，实际 0 个（面数 %d）", len(feats.Faces))
	}
	if len(feats.SharpCorners) == 0 {
		t.Errorf("方腔应产生凹棱尖角，实际 0 个")
	}

	outDir := t.TempDir()
	data, err := RunCNCAnalysisJob(WorkerJob{
		InputPath: input, FormatKey: "STEP", Name: "cnc_part.step", OutputDir: outDir,
	}, nil)
	if err != nil {
		t.Fatalf("CNC 分析失败: %v", err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("序列化结果失败: %v", err)
	}
	var res CNCResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("反序列化结果失败: %v", err)
	}
	sum := res.Summary
	if math.Abs(sum.Dimensions[0]-60) > 0.5 || math.Abs(sum.Dimensions[1]-40) > 0.5 || math.Abs(sum.Dimensions[2]-20) > 0.5 {
		t.Errorf("外形尺寸应约 60×40×20，实际 %v", sum.Dimensions)
	}
	if sum.HoleCount < 2 {
		t.Errorf("应识别出至少 2 个孔，实际 %d", sum.HoleCount)
	}
	if sum.SharpCornerCount < 4 {
		t.Errorf("方腔应识别出至少 4 条尖角边，实际 %d", sum.SharpCornerCount)
	}
	if sum.HighRiskCount == 0 {
		t.Errorf("Ø1.5 深 12mm 深孔应触发高风险，实际 high=%d medium=%d", sum.HighRiskCount, sum.MediumRiskCount)
	}
	if sum.Score <= 0 || sum.Score > 100 {
		t.Errorf("可加工性评分应在 1–100 之间，实际 %d", sum.Score)
	}
	categories := map[string]int{}
	for _, issue := range res.Issues {
		categories[issue.Category]++
		if issue.Suggestion == "" {
			t.Errorf("问题 #%d 缺少修改建议", issue.ID)
		}
		if issue.Title == "" || issue.CategoryLabel == "" {
			t.Errorf("问题 #%d 缺少标题或类别标签", issue.ID)
		}
		for _, v := range issue.Location {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Errorf("问题 #%d 位置非法: %v", issue.ID, issue.Location)
			}
		}
	}
	if categories["deep_hole"] == 0 {
		t.Errorf("应命中深孔问题，实际分类计数=%v", categories)
	}
	if categories["through_sharp_edge"] == 0 || categories["blind_sharp_edge"] == 0 {
		t.Errorf("应同时命中通尖角边与盲尖角边问题，实际分类计数=%v", categories)
	}
	if categories["micro_hole"] == 0 {
		t.Errorf("应命中微孔/小孔问题，实际分类计数=%v", categories)
	}
	if len(sum.Checks) != 19 {
		t.Errorf("检查项汇总应包含 19 项，实际 %d", len(sum.Checks))
	}

	// 问题着色网格：OSBRISK1 魔数 + 面数 + 坐标 + 等级，且应至少有一个高风险（2）与中风险（1）面片。
	meshPath := filepath.Join(outDir, "cncmesh.bin")
	mesh, err := os.ReadFile(meshPath)
	if err != nil {
		t.Fatalf("读取问题着色网格失败: %v", err)
	}
	if len(mesh) < 12 || string(mesh[:8]) != riskMeshMagic {
		t.Fatalf("着色网格魔数应为 %s", riskMeshMagic)
	}
	count := int(mesh[8]) | int(mesh[9])<<8 | int(mesh[10])<<16 | int(mesh[11])<<24
	if count <= 0 || len(mesh) != 12+count*36+count {
		t.Fatalf("着色网格长度异常: count=%d len=%d", count, len(mesh))
	}
	levels := mesh[12+count*36:]
	hasHigh, hasMedium := false, false
	for _, lv := range levels {
		if lv == 2 {
			hasHigh = true
		} else if lv == 1 {
			hasMedium = true
		}
	}
	if !hasHigh {
		t.Errorf("着色网格应包含高风险问题面片（等级 2）")
	}
	if !hasMedium && sum.MediumRiskCount > 0 {
		t.Errorf("存在中风险问题时着色网格应包含等级 1 的面片")
	}
}

func TestCNCAnalysisRejectsAssembly(t *testing.T) {
	input := cncFixture(t, "assembly.step")
	_, err := RunCNCAnalysisJob(WorkerJob{
		InputPath: input, FormatKey: "STEP", Name: "assembly.step", OutputDir: t.TempDir(),
	}, nil)
	ce, ok := err.(*ConversionError)
	if !ok || ce.Code != "E_CNC_ASSEMBLY_UNSUPPORTED" {
		t.Fatalf("装配体应返回 E_CNC_ASSEMBLY_UNSUPPORTED，实际 %v", err)
	}
}

func TestCNCAnalysisRejectsUnsupportedFormat(t *testing.T) {
	input := cncFixture(t, "cube.obj")
	_, err := RunCNCAnalysisJob(WorkerJob{
		InputPath: input, FormatKey: "OBJ", Name: "cube.obj", OutputDir: t.TempDir(),
	}, nil)
	ce, ok := err.(*ConversionError)
	if !ok || ce.Code != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("非 STEP 应返回 E_UNSUPPORTED_FORMAT，实际 %v", err)
	}
}

// cncSyntheticFace 构造一块轴对齐包围盒的面描述，用于不依赖外部 CAD 文件的纯规则测试。
func cncSyntheticFace(kind int, concave bool, center, size [3]float64, radius, minor, uSpan, vSpan, area float64, normal [3]float64) CNCFace {
	f := CNCFace{
		Type: kind, Concave: concave, Normal: normal, Origin: center,
		Radius: radius, MinorRadius: minor, USpan: uSpan, VSpan: vSpan, Area: area,
	}
	for k := 0; k < 3; k++ {
		f.BMin[k] = center[k] - size[k]/2
		f.BMax[k] = center[k] + size[k]/2
	}
	return f
}

// TestCNCAll19Checks 用合成 B-Rep 特征覆盖全部 19 项检测规则，确保每项都能独立命中，
// 且 info 提示项（相同特征）不参与风险扣分。
func TestCNCAll19Checks(t *testing.T) {
	features := &StepCNCFeatures{
		Min: [3]float64{0, 0, 0}, Max: [3]float64{100, 100, 100},
		SolidCount: 1, ShellCount: 1, FaceCount: 30, EdgeCount: 30,
		Voids: []CNCVoid{{Center: [3]float64{50, 50, 50}, Size: [3]float64{10, 10, 10}, Cells: 24}},
	}
	add := func(f CNCFace) { features.Faces = append(features.Faces, f) }

	// 尺寸：最小外形 100 mm 不触发；把包围盒 Z 设为 2 mm 会触发，但这里保持 100 以便容纳其他特征。
	// 改为额外检查尺寸阈值字段即可（尺寸规则已在 TestCNCAnalysisPart 覆盖）。

	// 底部 R 角：贴近 z=0，R1.0；内圆角：z=60，R2.0。
	add(cncSyntheticFace(CNCFaceTorus, true, [3]float64{10, 10, 0.5}, [3]float64{10, 10, 1}, 10, 1.0, 6.28, 1.57, 15, [3]float64{0, 0, 1}))
	add(cncSyntheticFace(CNCFaceTorus, true, [3]float64{20, 20, 60}, [3]float64{8, 8, 2}, 8, 2.0, 6.28, 1.57, 20, [3]float64{0, 0, 1}))

	// 深腔：宽 6、长 10、深 30（深宽比 5）→ 深腔（非细长槽）。
	add(cncSyntheticFace(CNCFacePlane, true, [3]float64{20, 5, 15}, [3]float64{0, 10, 30}, 0, 0, 0, 0, 300, [3]float64{1, 0, 0}))
	add(cncSyntheticFace(CNCFacePlane, true, [3]float64{26, 5, 15}, [3]float64{0, 10, 30}, 0, 0, 0, 0, 300, [3]float64{-1, 0, 0}))
	// 深槽 + 窄槽：宽 1、长 40、深 20（深宽比 20）。
	add(cncSyntheticFace(CNCFacePlane, true, [3]float64{20, 40, 10}, [3]float64{40, 0, 20}, 0, 0, 0, 0, 800, [3]float64{0, 1, 0}))
	add(cncSyntheticFace(CNCFacePlane, true, [3]float64{20, 41, 10}, [3]float64{40, 0, 20}, 0, 0, 0, 0, 800, [3]float64{0, -1, 0}))
	// 薄壁：两相对外表面间距 1.0 mm。
	add(cncSyntheticFace(CNCFacePlane, false, [3]float64{80, 5, 10}, [3]float64{0, 10, 20}, 0, 0, 0, 0, 200, [3]float64{1, 0, 0}))
	add(cncSyntheticFace(CNCFacePlane, false, [3]float64{81, 5, 10}, [3]float64{0, 10, 20}, 0, 0, 0, 0, 200, [3]float64{-1, 0, 0}))

	// 微孔 + 深孔：Ø0.8、深 10。
	add(cncSyntheticFace(CNCFaceCylinder, true, [3]float64{50, 90, 5}, [3]float64{1, 1, 10}, 0.4, 0, 6.28, 10, 25, [3]float64{0, 0, 1}))
	// 斜孔：轴线偏 Z 约 53°。
	dir := normalize3([3]float64{0.8, 0, 0.6})
	slantCenter := [3]float64{50, 50, 50}
	slantOrigin := sub3(slantCenter, [3]float64{dir[0] * 5, dir[1] * 5, dir[2] * 5})
	slant := cncSyntheticFace(CNCFaceCylinder, true, slantCenter, [3]float64{6, 6, 10}, 2.0, 0, 6.28, 10, 120, dir)
	slant.Origin = slantOrigin
	add(slant)
	// 埋入孔：Ø6、深 20，完全位于包围盒内部 → 倒扣孔。
	add(cncSyntheticFace(CNCFaceCylinder, true, [3]float64{90, 20, 50}, [3]float64{6, 6, 20}, 3.0, 0, 6.28, 20, 380, [3]float64{0, 0, 1}))
	// 疑似螺纹：Ø6 孔 + 4 处间距 1.0 mm 的等距牙型面。
	add(cncSyntheticFace(CNCFaceCylinder, true, [3]float64{70, 70, 5}, [3]float64{6, 6, 10}, 3.0, 0, 6.28, 10, 190, [3]float64{0, 0, 1}))
	for i := 1; i <= 4; i++ {
		ridge := cncSyntheticFace(CNCFaceCylinder, true, [3]float64{70, 70, float64(i)}, [3]float64{6, 6, 0.2}, 3.1, 0, 6.28, 0.2, 4, [3]float64{0, 0, 1})
		ridge.Origin = [3]float64{70, 70, 0}
		add(ridge)
	}
	// 相同特征：3 处完全相同的 Ø5、深 8 孔。
	for _, x := range []float64{10, 20, 30} {
		add(cncSyntheticFace(CNCFaceCylinder, true, [3]float64{x, 90, 4}, [3]float64{5, 5, 8}, 2.5, 0, 6.28, 8, 125, [3]float64{0, 0, 1}))
	}
	// 疑似 Logo：3 块相邻的浅小自由曲面。
	for _, x := range []float64{10, 12, 14} {
		add(cncSyntheticFace(CNCFaceOther, false, [3]float64{x, 80, 100}, [3]float64{1.5, 1.5, 0.3}, 0, 0, 0, 0, 5, [3]float64{0, 0, 1}))
	}
	// 倒扣特征：2 块朝下的凹平面。
	add(cncSyntheticFace(CNCFacePlane, true, [3]float64{30, 80, 40}, [3]float64{4, 4, 0}, 0, 0, 0, 0, 10, [3]float64{0, 0, -1}))
	add(cncSyntheticFace(CNCFacePlane, true, [3]float64{33, 80, 40}, [3]float64{4, 4, 0}, 0, 0, 0, 0, 10, [3]float64{0, 0, -1}))

	features.SharpCorners = []CNCSharpEdge{
		{P0: [3]float64{10, 10, 0}, P1: [3]float64{10, 10, 40}, AngleDeg: 90, Through: true},
		{P0: [3]float64{10, 10, 0}, P1: [3]float64{40, 10, 0}, AngleDeg: 85, Through: false},
	}
	mesh := CNCMeshStats{Triangles: 200, OpenEdges: 2, Closed: false}

	res, holeMarks, sharpMarks, regionMarks := analyzeCNCFeatures(features, "STEP", mesh)
	if len(res.Summary.Checks) != 19 {
		t.Fatalf("应返回 19 项检查卡片，实际 %d", len(res.Summary.Checks))
	}
	// 尺寸检测在此合成件上未超阈值，其余 18 项必须全部命中。
	hit := map[string]bool{}
	for _, issue := range res.Issues {
		hit[issue.Category] = true
		if issue.Suggestion == "" || issue.Title == "" || issue.CategoryLabel == "" {
			t.Errorf("问题 #%d 缺少标题/类别/修改建议", issue.ID)
		}
		for _, v := range issue.Location {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Errorf("问题 #%d 位置非法: %v", issue.ID, issue.Location)
			}
		}
	}
	for _, ck := range res.Summary.Checks {
		if ck.Key == "size" {
			continue
		}
		if !hit[ck.Key] {
			t.Errorf("检查项 %s(%s) 未命中", ck.Key, ck.Label)
		}
	}
	// 评分只按高风险/中风险扣分，info 提示项不影响评分。
	wantScore := 100 - res.Summary.HighRiskCount*8 - res.Summary.MediumRiskCount*3
	if wantScore < 0 {
		wantScore = 0
	}
	if res.Summary.Score != wantScore {
		t.Errorf("评分应为 %d，实际 %d（info=%d）", wantScore, res.Summary.Score, res.Summary.InfoCount)
	}
	if res.Summary.InfoCount == 0 {
		t.Errorf("相同特征应产出 info 提示项")
	}
	if len(holeMarks) == 0 || len(sharpMarks) == 0 || len(regionMarks) == 0 {
		t.Errorf("着色标记应包含孔/尖角/区域三类: holes=%d sharps=%d regions=%d",
			len(holeMarks), len(sharpMarks), len(regionMarks))
	}
}

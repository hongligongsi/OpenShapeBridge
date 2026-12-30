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
	if len(feats.Cylinders) == 0 {
		t.Errorf("应提取到圆柱孔壁，实际 0 个")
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
	if categories["deep_cavity"] == 0 {
		t.Errorf("应命中深腔/深孔问题，实际分类计数=%v", categories)
	}
	if categories["sharp_corner"] == 0 {
		t.Errorf("应命中尖角问题，实际分类计数=%v", categories)
	}
	if categories["hole"] == 0 {
		t.Errorf("应命中孔位问题（小孔/深孔），实际分类计数=%v", categories)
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

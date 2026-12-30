package engine

// printrisk_test.go 覆盖「打印风险分析」引擎（Go 射线壁厚检测）：
//   - 厚实体（10×20×30 mm 立方体）：全部低风险、无薄壁区域，壁厚统计正确；
//   - 薄板（20×20×0.5 mm）：高风险面片、薄壁区域合并为 1 处、壁厚≈0.5 mm；
//   - OBJ / 3MF / STEP 输入链路与风险着色网格格式；
//   - 开放面片按中风险提示、非法格式拒绝。

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// prBoxTriangles 生成一个长宽高为 sx/sy/sz 的长方体 12 个三角面（flat []float64）。
func prBoxTriangles(ox, oy, oz, sx, sy, sz float64) []float64 {
	v := func(x, y, z float64) [3]float64 { return [3]float64{ox + x, oy + y, oz + z} }
	p := [8][3]float64{
		v(0, 0, 0), v(sx, 0, 0), v(sx, sy, 0), v(0, sy, 0),
		v(0, 0, sz), v(sx, 0, sz), v(sx, sy, sz), v(0, sy, sz),
	}
	faces := [][3]int{
		{0, 2, 1}, {0, 3, 2}, // z=0
		{4, 5, 6}, {4, 6, 7}, // z=sz
		{0, 1, 5}, {0, 5, 4}, // y=0
		{1, 2, 6}, {1, 6, 5}, // x=sx
		{2, 3, 7}, {2, 7, 6}, // y=sy
		{3, 0, 4}, {3, 4, 7}, // x=0
	}
	out := make([]float64, 0, len(faces)*9)
	for _, f := range faces {
		for _, idx := range f {
			out = append(out, p[idx][0], p[idx][1], p[idx][2])
		}
	}
	return out
}

// runPrintRisk 是测试辅助：以 Operation=print-risk 运行分析并解包结果。
func runPrintRisk(t *testing.T, input, name, formatKey string) (*PrintRiskResult, string) {
	t.Helper()
	outDir := filepath.Join(t.TempDir(), "risk")
	data, err := RunPrintRiskJob(WorkerJob{
		Operation: "print-risk", InputPath: input, OutputDir: outDir,
		Name: name, FormatKey: formatKey,
	}, nil)
	if err != nil {
		t.Fatalf("%s 打印风险分析失败: %v", formatKey, err)
	}
	res := &PrintRiskResult{}
	if v, ok := data["thresholds"].(PrintRiskThresholds); ok {
		res.Thresholds = v
	}
	if v, ok := data["summary"].(PrintRiskSummary); ok {
		res.Summary = v
	}
	if v, ok := data["bins"].([]PrintRiskBin); ok {
		res.Bins = v
	}
	if v, ok := data["regions"].([]PrintRiskRegion); ok {
		res.Regions = v
	}
	if v, ok := data["warnings"].([]string); ok {
		res.Warnings = v
	}
	return res, filepath.Join(outDir, "riskmesh.bin")
}

// readRiskMeshLevels 校验风险网格二进制头魔数/面数，并统计各风险等级的面数。
func readRiskMeshLevels(t *testing.T, path string, expectFaces int) (low, medium, high int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取风险网格失败: %v", err)
	}
	if len(raw) < 12 || string(raw[:8]) != "OSBRISK1" {
		t.Fatalf("风险网格魔数错误: %q", string(raw[:min(len(raw), 8)]))
	}
	count := int(binary.LittleEndian.Uint32(raw[8:12]))
	if count != expectFaces {
		t.Fatalf("风险网格面数应为 %d，实际 %d", expectFaces, count)
	}
	wantLen := 12 + count*36 + count
	if len(raw) != wantLen {
		t.Fatalf("风险网格长度应为 %d，实际 %d", wantLen, len(raw))
	}
	for _, lv := range raw[12+count*36:] {
		switch lv {
		case 0:
			low++
		case 1:
			medium++
		case 2:
			high++
		default:
			t.Fatalf("非法风险等级字节: %d", lv)
		}
	}
	return
}

// TestPrintRiskThickCube 厚实体全部低风险、无薄壁，壁厚统计正确。
func TestPrintRiskThickCube(t *testing.T) {
	tmp := t.TempDir()
	input := filepath.Join(tmp, "cube.stl")
	if err := writeSplitBinarySTL(input, prBoxTriangles(0, 0, 0, 10, 20, 30)); err != nil {
		t.Fatal(err)
	}
	res, meshPath := runPrintRisk(t, input, "cube.stl", "STL")
	sum := res.Summary
	if res.Thresholds.HighMM != PrintRiskHighMM || res.Thresholds.MediumMM != PrintRiskMediumMM {
		t.Errorf("阈值不符: %+v", res.Thresholds)
	}
	if sum.Faces != 12 {
		t.Errorf("应分析 12 个三角面，实际 %d", sum.Faces)
	}
	if sum.HighFaces != 0 || sum.MediumFaces != 0 || sum.LowFaces != 12 {
		t.Errorf("厚实体应全部低风险，实际 high=%d medium=%d low=%d", sum.HighFaces, sum.MediumFaces, sum.LowFaces)
	}
	if sum.ThinWallCount != 0 {
		t.Errorf("厚实体不应有薄壁区域，实际 %d 处", sum.ThinWallCount)
	}
	if !sum.Watertight {
		t.Errorf("立方体应为封闭流形")
	}
	if math.Abs(sum.MinThicknessMM-10) > 1e-3 {
		t.Errorf("最小壁厚应为 10 mm，实际 %v", sum.MinThicknessMM)
	}
	if math.Abs(sum.AvgThicknessMM-20) > 1e-2 {
		t.Errorf("平均壁厚应为 20 mm，实际 %v", sum.AvgThicknessMM)
	}
	if math.Abs(sum.VolumeMM3-6000) > 0.5 {
		t.Errorf("体积应为 6000 mm³，实际 %v", sum.VolumeMM3)
	}
	binsTotal := 0
	for _, b := range res.Bins {
		binsTotal += b.Count
	}
	if binsTotal != sum.MeasuredFaces {
		t.Errorf("直方图合计 %d 应等于已测厚面数 %d", binsTotal, sum.MeasuredFaces)
	}
	low, medium, high := readRiskMeshLevels(t, meshPath, sum.Faces)
	if low != 12 || medium != 0 || high != 0 {
		t.Errorf("风险网格着色统计不符: low=%d medium=%d high=%d", low, medium, high)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("封闭厚实体不应有警告，实际 %v", res.Warnings)
	}
}

// TestPrintRiskThinPlate 薄板（0.5 mm）应检出高风险薄壁区域，且上下表面合并为同一处。
func TestPrintRiskThinPlate(t *testing.T) {
	tmp := t.TempDir()
	input := filepath.Join(tmp, "plate.stl")
	if err := writeSplitBinarySTL(input, prBoxTriangles(0, 0, 0, 20, 20, 0.5)); err != nil {
		t.Fatal(err)
	}
	res, meshPath := runPrintRisk(t, input, "plate.stl", "STL")
	sum := res.Summary
	if sum.HighFaces == 0 {
		t.Fatalf("0.5 mm 薄板应存在高风险面片，实际 summary=%+v", sum)
	}
	if math.Abs(sum.MinThicknessMM-0.5) > 0.02 {
		t.Errorf("最小壁厚应约 0.5 mm，实际 %v", sum.MinThicknessMM)
	}
	if sum.ThinWallCount != 1 {
		t.Errorf("薄板上下表面应合并为 1 处薄壁区域，实际 %d 处（%+v）", sum.ThinWallCount, res.Regions)
	}
	if len(res.Regions) == 0 {
		t.Fatal("应返回薄壁区域明细")
	}
	r := res.Regions[0]
	if r.Risk != "high" || math.Abs(r.MinMM-0.5) > 0.02 {
		t.Errorf("首处薄壁区域应为高风险且最小壁厚约 0.5 mm，实际 %+v", r)
	}
	low, medium, high := readRiskMeshLevels(t, meshPath, sum.Faces)
	if low != sum.LowFaces || medium != sum.MediumFaces || high != sum.HighFaces {
		t.Errorf("风险网格着色统计与摘要不一致: mesh=%d/%d/%d summary=%d/%d/%d",
			low, medium, high, sum.LowFaces, sum.MediumFaces, sum.HighFaces)
	}
}

// TestPrintRiskMeshFormats 验证 OBJ / 3MF / STEP 输入链路。
func TestPrintRiskMeshFormats(t *testing.T) {
	tmp := t.TempDir()
	objPath := filepath.Join(tmp, "two.obj")
	writeTwoCubeOBJ(t, objPath)
	resOBJ, _ := runPrintRisk(t, objPath, "two.obj", "OBJ")
	if resOBJ.Summary.Faces != 24 || resOBJ.Summary.HighFaces != 0 || resOBJ.Summary.ThinWallCount != 0 {
		t.Errorf("OBJ 两个 10/5 mm 立方体应 24 面全低风险无薄壁，实际 %+v", resOBJ.Summary)
	}
	if math.Abs(resOBJ.Summary.MinThicknessMM-5) > 0.05 {
		t.Errorf("OBJ 最小壁厚应约 5 mm，实际 %v", resOBJ.Summary.MinThicknessMM)
	}

	zmfPath := filepath.Join(tmp, "two.3mf")
	writeTwoCube3MF(t, zmfPath)
	res3MF, _ := runPrintRisk(t, zmfPath, "two.3mf", "3MF")
	if res3MF.Summary.Faces != 24 || res3MF.Summary.ThinWallCount != 0 {
		t.Errorf("3MF 两个 10/5 mm 立方体应 24 面全低风险无薄壁，实际 %+v", res3MF.Summary)
	}
	if math.Abs(res3MF.Summary.MinThicknessMM-5) > 0.05 {
		t.Errorf("3MF 最小壁厚应约 5 mm，实际 %v", res3MF.Summary.MinThicknessMM)
	}

	fixture := splitTestFixture(t)
	resSTEP, _ := runPrintRisk(t, fixture, "assembly.step", "STEP")
	if resSTEP.Summary.Faces <= 0 {
		t.Fatalf("STEP 分析应得到有效面片")
	}
	if resSTEP.Summary.HighFaces != 0 || resSTEP.Summary.ThinWallCount != 0 {
		t.Errorf("装配体 STEP 两个盒子壁厚 5–30 mm 不应有高风险，实际 %+v", resSTEP.Summary)
	}
}

// TestPrintRiskOpenSurface 开放面片（无相对表面）按中风险提示并给出警告。
func TestPrintRiskOpenSurface(t *testing.T) {
	tmp := t.TempDir()
	input := filepath.Join(tmp, "sheet.stl")
	raw := []float64{0, 0, 0, 10, 0, 0, 0, 10, 0}
	if err := writeSplitBinarySTL(input, raw); err != nil {
		t.Fatal(err)
	}
	res, _ := runPrintRisk(t, input, "sheet.stl", "STL")
	sum := res.Summary
	if sum.UnmeasuredFaces != 1 || sum.MediumFaces != 1 || sum.HighFaces != 0 {
		t.Errorf("单面片应未测到壁厚并按中风险提示，实际 %+v", sum)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, ""), "开放") {
		t.Errorf("开放面片应给出非封闭/未测到壁厚警告，实际 %v", res.Warnings)
	}
}

// TestPrintRiskUnsupportedFormat 不支持的格式（PLY）应明确拒绝。
func TestPrintRiskUnsupportedFormat(t *testing.T) {
	_, err := RunPrintRiskJob(WorkerJob{
		Operation: "print-risk", InputPath: "x.ply", OutputDir: t.TempDir(),
		Name: "x.ply", FormatKey: "PLY",
	}, nil)
	if err == nil {
		t.Fatal("PLY 不在打印风险分析支持范围，应失败")
	}
	ce, ok := err.(*ConversionError)
	if !ok || ce.Code != "E_UNSUPPORTED_FORMAT" {
		t.Errorf("期望 E_UNSUPPORTED_FORMAT，实际 %v", err)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

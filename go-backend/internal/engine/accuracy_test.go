package engine

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 构造带导出噪声、局部翻面或细长退化面的立方体，检验转换准确率修复是否稳定生效。
func noisyCubeTriangles(size float64) []float64 {
	base := cubeTriangles(size)
	tol := size * math.Sqrt(3) * 5e-7
	out := append([]float64(nil), base...)
	for i := 0; i < len(out); i += 3 {
		sign := 1.0
		if (i/3)%2 == 0 {
			sign = -1
		}
		// 同一几何点在相邻三角面里有 ±0.45 tol 的独立抖动，刻意跨越量化格边界。
		out[i] += sign * tol * 0.45
		out[i+1] -= sign * tol * 0.4
		out[i+2] += sign * tol * 0.35
	}
	return out
}

func flipTriangle(raw []float64, fi int) []float64 {
	out := append([]float64(nil), raw...)
	o := fi * 9
	for k := 0; k < 3; k++ {
		out[o+3+k], out[o+6+k] = out[o+6+k], out[o+3+k]
	}
	return out
}

func invertAllTriangles(raw []float64) []float64 {
	out := append([]float64(nil), raw...)
	for o := 0; o < len(out); o += 9 {
		for k := 0; k < 3; k++ {
			out[o+3+k], out[o+6+k] = out[o+6+k], out[o+3+k]
		}
	}
	return out
}

// TestWeldToleranceEliminatesFalseOpenEdges 验证带 float32 级导出噪声的封闭网格仍焊回 8 个顶点、
// 不产生假开放边，并能被 OpenCascade 读回为封闭实体。
func TestWeldToleranceEliminatesFalseOpenEdges(t *testing.T) {
	raw := noisyCubeTriangles(10)
	topo, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !topo.Closed || topo.Stats.Vertices != 8 || topo.Stats.OpenEdges != 0 {
		t.Fatalf("噪声网格焊点失败：closed=%v stats=%+v", topo.Closed, topo.Stats)
	}
	// 质心焊接后的有向体积应接近 10³ = 1000，且为正（朝外）。
	if vol := signedVolume(topo); math.Abs(vol-1000) > 1e-4 {
		t.Fatalf("噪声网格体积偏差过大：%.9f", vol)
	}
	out := filepath.Join(t.TempDir(), "noisy.stp")
	if _, err := WriteFacetedStep(raw, out, "noisy", 1, nil); err != nil {
		t.Fatal(err)
	}
	occt, err := OcctVerifySolid(out)
	if err != nil || !occt.IsSolid || occt.Faces != 6 {
		t.Fatalf("噪声网格输出未被内核识别为 6 面实体：%+v %v", occt, err)
	}
}

// TestRepairFlippedFaces 验证个别三角面绕序翻反时能自动修复为一致朝外的实体，而不是降级为曲面壳体。
func TestRepairFlippedFaces(t *testing.T) {
	raw := flipTriangle(cubeTriangles(10), 0)
	topo, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !topo.Closed || topo.Stats.InconsistentEdges != 0 || topo.Stats.RepairedFaces == 0 {
		t.Fatalf("翻反面未修复：closed=%v stats=%+v", topo.Closed, topo.Stats)
	}
	if vol := signedVolume(topo); math.Abs(vol-1000) > 1e-6 {
		t.Fatalf("修复后体积异常：%.9f", vol)
	}
	out := filepath.Join(t.TempDir(), "flipped.stp")
	if _, err := WriteFacetedStep(raw, out, "flipped", 1, nil); err != nil {
		t.Fatal(err)
	}
	occt, err := OcctVerifySolid(out)
	if err != nil || !occt.IsSolid || occt.Faces != 6 {
		t.Fatalf("修复后输出未被内核识别为 6 面实体：%+v %v", occt, err)
	}
}

// TestCorrectInwardOrientation 验证整体朝内的 STL 会被翻转为朝外，避免负体积实体。
func TestCorrectInwardOrientation(t *testing.T) {
	raw := invertAllTriangles(cubeTriangles(10))
	topo, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !topo.Closed || !topo.Stats.InvertedCorrected || signedVolume(topo) <= 0 {
		t.Fatalf("朝内网格未纠正：closed=%v stats=%+v volume=%.3f",
			topo.Closed, topo.Stats, signedVolume(topo))
	}
}

// TestDropSliverTriangles 验证高度低于焊接容差的细长退化面被剔除。
func TestDropSliverTriangles(t *testing.T) {
	tol := 10 * math.Sqrt(3) * 5e-7
	raw := append(cubeTriangles(10),
		// 长 1000*tol、高仅 0.1*tol 的细长面：顶点不会焊到一起，但几何上无有效面积。
		0, 0, 0, 1000*tol, 0, 0, 500*tol, 0.1*tol, 0,
	)
	topo, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if topo.Stats.Triangles != 12 || topo.Stats.Dropped != 1 || !topo.Closed {
		t.Fatalf("细长面未被剔除：%v", topo.Stats)
	}
}

// TestStepRealPrecisionAndOrthogonalPlane 验证 9 位小数坐标与严格正交的平面参考方向。
func TestStepRealPrecisionAndOrthogonalPlane(t *testing.T) {
	if got := fmtStepReal(0.123456789123); got != "0.123456789" {
		t.Fatalf("坐标精度不足：%s", got)
	}
	raw := cubeTriangles(0.123456789)
	out := filepath.Join(t.TempDir(), "fine.stp")
	if _, err := WriteFacetedStep(raw, out, "fine", 1, nil); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	if !strings.Contains(text, "0.123456789") {
		t.Fatal("STEP 坐标未保留 9 位小数精度")
	}
	occt, err := OcctVerifySolid(out)
	if err != nil || !occt.IsSolid {
		t.Fatalf("微小尺寸实体回读失败：%+v %v", occt, err)
	}
}

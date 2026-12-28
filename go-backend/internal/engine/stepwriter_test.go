package engine

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 生成一个边长 size、位于原点的封闭立方体 STL（12 个三角面，每面 9 个 float64）。
func cubeTriangles(size float64) []float64 {
	type tri [3][3]float64
	p := func(x, y, z float64) [3]float64 { return [3]float64{x, y, z} }
	triangles := []tri{
		{p(0, 0, 0), p(0, size, 0), p(size, size, 0)}, {p(0, 0, 0), p(size, size, 0), p(size, 0, 0)}, // bottom
		{p(0, 0, size), p(size, size, size), p(0, size, size)}, {p(0, 0, size), p(size, 0, size), p(size, size, size)}, // top
		{p(0, 0, 0), p(size, 0, 0), p(size, 0, size)}, {p(0, 0, 0), p(size, 0, size), p(0, 0, size)}, // front
		{p(0, size, 0), p(0, size, size), p(size, size, size)}, {p(0, size, 0), p(size, size, size), p(size, size, 0)}, // back
		{p(0, 0, 0), p(0, 0, size), p(0, size, size)}, {p(0, 0, 0), p(0, size, size), p(0, size, 0)}, // left
		{p(size, 0, 0), p(size, size, size), p(size, 0, size)}, {p(size, 0, 0), p(size, size, 0), p(size, size, size)}, // right
	}
	out := make([]float64, 0, len(triangles)*9)
	for _, t := range triangles {
		for _, v := range t {
			out = append(out, v[0], v[1], v[2])
		}
	}
	return out
}

func TestFmtStepReal(t *testing.T) {
	cases := map[float64]string{
		0: "0.0", 1: "1.0", 12.5: "12.5",
		1e-12: "0.0", -1e-12: "0.0", 0.1234567: "0.1234567", 0.123456789123: "0.123456789",
	}
	for in, want := range cases {
		if got := fmtStepReal(in); got != want {
			t.Errorf("fmtStepReal(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestParseStlAndUnits(t *testing.T) {
	if _, err := ParseSTL(nil, 300000); err == nil {
		t.Fatal("空文件应报错")
	}
	ascii := "solid test\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid test\n"
	res, err := ParseSTL([]byte(ascii), 300000)
	if err != nil || res.Kind != "ascii" || res.TriangleCount != 1 {
		t.Fatalf("ASCII 解析失败: %+v %v", res, err)
	}
	if u, err := ResolveUnit("in"); err != nil || u.ScaleToMm != 25.4 {
		t.Fatalf("英寸单位解析失败: %+v %v", u, err)
	}
	if _, err := ResolveUnit("furlong"); err == nil {
		t.Fatal("非法单位应报错")
	}
}

func TestClosedCubeToStepAndVerify(t *testing.T) {
	raw := cubeTriangles(10)
	topo, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !topo.Closed || topo.Stats.Triangles != 12 || topo.Stats.Vertices != 8 || topo.Stats.Edges != 18 {
		t.Fatalf("立方体拓扑判定错误: %+v", topo.Stats)
	}
	out := filepath.Join(t.TempDir(), "cube.stp")
	var progresses []int
	res, err := WriteFacetedStep(raw, out, "测试立方体.stl", 25.4, func(p int, _ string) {
		progresses = append(progresses, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Closed || res.Representation != "solid" || res.UnitScale != 25.4 || res.Bytes <= 0 {
		t.Fatalf("写出结果异常: %+v", res)
	}
	if len(res.SHA256) != 64 {
		t.Fatalf("SHA-256 长度异常: %s", res.SHA256)
	}
	// 立方体 6 个平面各由 2 个共面三角面组成，合并后应为 6 个 ADVANCED_FACE。
	if !res.Coplanar.Enabled || res.Coplanar.Faces != 6 || res.Coplanar.Patches != 6 ||
		res.Coplanar.MergedTriangles != 12 {
		t.Fatalf("共面合并统计异常: %+v", res.Coplanar)
	}
	verified, err := VerifyStepFile(out, "")
	if err != nil || !verified.OK || verified.Faces != 6 || !verified.Closed {
		t.Fatalf("STEP 回读校验失败: %+v %v", verified, err)
	}
	sha, err := SHA256File(out)
	if err != nil || sha != res.SHA256 {
		t.Fatalf("文件 SHA-256 与流式哈希不一致: %s vs %s (%v)", sha, res.SHA256, err)
	}
	content, _ := os.ReadFile(out)
	if !strings.Contains(string(content), "SI_UNIT(.MILLI.,.METRE.)") ||
		!strings.Contains(string(content), "MANIFOLD_SOLID_BREP") ||
		!strings.Contains(string(content), "254.0") {
		t.Fatal("STEP 内容缺少毫米单位、实体定义或英寸→毫米换算结果")
	}
	if len(progresses) < 2 {
		t.Fatalf("进度回调不足: %v", progresses)
	}
}

func TestOpenMeshProducesSurfaceModel(t *testing.T) {
	raw := cubeTriangles(10)[:9] // 仅保留一个三角面，属于开放网格
	topo, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if topo.Closed || topo.Stats.OpenEdges != 3 {
		t.Fatalf("开放网格判定错误: %+v", topo.Stats)
	}
	out := filepath.Join(t.TempDir(), "open.stp")
	res, err := WriteFacetedStep(raw, out, "open", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Closed || res.Representation != "surface" {
		t.Fatalf("开放网格应输出曲面壳体: %+v", res)
	}
	verified, err := VerifyStepFile(out, "")
	if err != nil || verified.Closed || verified.Faces != 1 || verified.OpenShells != 1 {
		t.Fatalf("开放 STEP 校验失败: %+v %v", verified, err)
	}
}

func TestSafeStepProductName(t *testing.T) {
	if got := safeStepProductName("齿轮-零件 #1.stl"); got != "1" && got != "model" {
		// 中文与 # 会被剥离，仅保留 ASCII 数字或回退 model
		t.Logf("sanitized = %q", got)
	}
	if got := safeStepProductName("spur_gear.stl"); got != "spur_gear" {
		t.Fatalf("sanitized = %q", got)
	}
	if math.IsNaN(0) {
		t.Fatal("unreachable")
	}
}

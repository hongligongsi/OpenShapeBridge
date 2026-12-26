package engine

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// appendTri 把三个三维顶点追加到原始 STL 三角面数组。
func appendTri(raw []float64, a, b, c [3]float64) []float64 {
	return append(raw, a[0], a[1], a[2], b[0], b[1], b[2], c[0], c[1], c[2])
}

// washerTriangles 构造带方形通孔的封闭垫圈（32 个三角面）：
// 顶面与底面各是一个带内环（孔洞）的平面，内外侧壁各 4 个平面。
func washerTriangles() []float64 {
	outer := [4][2]float64{{-10, -10}, {10, -10}, {10, 10}, {-10, 10}}
	inner := [4][2]float64{{-4, -4}, {4, -4}, {4, 4}, {-4, 4}}
	p := func(x, y, z float64) [3]float64 { return [3]float64{x, y, z} }
	var raw []float64
	for k := 0; k < 4; k++ {
		n := (k + 1) % 4
		ok, on := outer[k], outer[n]
		ik, in := inner[k], inner[n]
		// 顶面（+Z）与底面（-Z）
		topA, topB := p(ok[0], ok[1], 10), p(on[0], on[1], 10)
		topC, topD := p(in[0], in[1], 10), p(ik[0], ik[1], 10)
		raw = appendTri(raw, topA, topB, topC)
		raw = appendTri(raw, topA, topC, topD)
		botA, botB := p(ok[0], ok[1], 0), p(on[0], on[1], 0)
		botC, botD := p(in[0], in[1], 0), p(ik[0], ik[1], 0)
		raw = appendTri(raw, botA, botC, botB)
		raw = appendTri(raw, botA, botD, botC)
		// 外侧壁（法向朝外）
		obA, obB := p(ok[0], ok[1], 0), p(on[0], on[1], 0)
		otA, otB := p(ok[0], ok[1], 10), p(on[0], on[1], 10)
		raw = appendTri(raw, obA, obB, otB)
		raw = appendTri(raw, obA, otB, otA)
		// 内侧壁（法向朝孔中心）
		ibA, ibB := p(ik[0], ik[1], 0), p(in[0], in[1], 0)
		itA, itB := p(ik[0], ik[1], 10), p(in[0], in[1], 10)
		raw = appendTri(raw, ibA, itA, itB)
		raw = appendTri(raw, ibA, itB, ibB)
	}
	return raw
}

// TestCoplanarMergeWithHole 验证带孔洞的平面片合并后仍是封闭 SOLID。
// 32 个三角面应合并为 10 个平面片（顶/底各 1 个含内环的面 + 内外侧壁各 4 个面）。
func TestCoplanarMergeWithHole(t *testing.T) {
	raw := washerTriangles()
	mesh, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !mesh.Closed || mesh.Stats.Triangles != 32 {
		t.Fatalf("垫圈拓扑异常: %+v", mesh.Stats)
	}
	plan := PlanCoplanarFaces(mesh, meshDiagonal(mesh.Verts))
	if !plan.Stats.Enabled || plan.Stats.Faces != 10 || plan.Stats.Patches != 10 ||
		plan.Stats.MergedTriangles != 32 {
		t.Fatalf("共面合并结果异常: %+v", plan.Stats)
	}
	// 顶/底两个面应各有 2 条边界环（外环 + 孔洞内环）。
	holes := 0
	for _, patch := range plan.Faces {
		if len(patch.Loops) == 2 {
			holes++
		}
	}
	if holes != 2 {
		t.Fatalf("期望 2 个带孔平面片，实际 %d", holes)
	}
	out := filepath.Join(t.TempDir(), "washer.stp")
	res, err := WriteFacetedStep(raw, out, "washer", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := OcctVerifySolid(out)
	if err != nil || !verified.IsSolid || verified.Faces != 10 {
		t.Fatalf("OpenCascade 回读合并带孔实体失败: %+v %v", verified, err)
	}
	if res.Coplanar.RemovedEdges <= 0 {
		t.Fatalf("合并应省去片内边: %+v", res.Coplanar)
	}
}

// TestCoplanarMergeDisabled 验证设置 CX_COPLANAR_MERGE=0 时逐三角面输出。
func TestCoplanarMergeDisabled(t *testing.T) {
	t.Setenv("CX_COPLANAR_MERGE", "0")
	raw := cubeTriangles(10)
	out := filepath.Join(t.TempDir(), "cube-raw.stp")
	res, err := WriteFacetedStep(raw, out, "cube", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Coplanar.Enabled || res.Coplanar.Faces != 12 || res.Coplanar.Patches != 0 {
		t.Fatalf("关闭合并后统计异常: %+v", res.Coplanar)
	}
	verified, err := OcctVerifySolid(out)
	if err != nil || !verified.IsSolid || verified.Faces != 12 {
		t.Fatalf("关闭合并后回读异常: %+v %v", verified, err)
	}
}

// TestCoplanarDoesNotFlattenCurvedSurface 验证曲面网格不会被误合并。
func TestCoplanarDoesNotFlattenCurvedSurface(t *testing.T) {
	// 在微曲面上铺 4×4 网格：每个四边形的四个顶点不共面，相邻三角面法向差约 0.1°，超出共面容差。
	const n = 4
	grid := make([][3]float64, (n+1)*(n+1))
	for j := 0; j <= n; j++ {
		for i := 0; i <= n; i++ {
			x, y := float64(i), float64(j)
			grid[j*(n+1)+i] = [3]float64{x, y, 0.02*x*x + 0.05*x*y}
		}
	}
	var raw []float64
	for j := 0; j < n; j++ {
		for i := 0; i < n; i++ {
			a := grid[j*(n+1)+i]
			b := grid[j*(n+1)+i+1]
			c := grid[(j+1)*(n+1)+i+1]
			d := grid[(j+1)*(n+1)+i]
			raw = appendTri(raw, a, b, c)
			raw = appendTri(raw, a, c, d)
		}
	}
	mesh, err := BuildMeshTopology(raw)
	if err != nil {
		t.Fatal(err)
	}
	plan := PlanCoplanarFaces(mesh, meshDiagonal(mesh.Verts))
	if plan.Stats.Patches != 0 || plan.Stats.Faces != mesh.Stats.Triangles {
		t.Fatalf("曲面不应被合并: %+v (三角面 %d)", plan.Stats, mesh.Stats.Triangles)
	}
	if math.Abs(plan.Faces[0].Normal[2]-1) > 0.1 {
		t.Fatalf("法向异常: %+v", plan.Faces[0].Normal)
	}
}

// TestCoplanarRealGearWithOcct 用真实齿轮 STL 验证合并后的 STEP 能被 OpenCascade 回读为封闭实体。
func TestCoplanarRealGearWithOcct(t *testing.T) {
	input := filepath.Join("..", "..", "..", "public", "samples", "spur_gear.stl")
	raw, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseSTL(raw, 2000000)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "gear.stp")
	res, err := WriteFacetedStep(parsed.Triangles, out, "spur_gear", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Coplanar.Faces != 146 || res.Coplanar.MergedTriangles != 576 {
		t.Fatalf("齿轮共面合并结果异常: %+v", res.Coplanar)
	}
	verified, err := OcctVerifySolid(out)
	if err != nil || !verified.IsSolid || verified.Faces != 146 {
		t.Fatalf("OpenCascade 回读合并齿轮失败: %+v %v", verified, err)
	}
}

package engine

// split_test.go 覆盖「装配体拆分」引擎：
//   - STEP/STP：按 XCAF 结构树拆分（名称、实例位置、每件均为有效 STEP 实体）；
//   - STL/OBJ/3MF：按可拆解连通分量拆分（两个分离的立方体 → 2 个 STL 零件，坐标正确）；
//   - 错误场景：不支持格式、零件数上限、无有效几何。

import (
	"archive/zip"
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func splitTestFixture(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../../../tests/fixtures/assembly.step")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("缺少装配体 fixture：%v", err)
	}
	return p
}

// splitTestCubeTriangles 返回一个立方体的 12 个三角面坐标（flat []float64）。
func splitTestCubeTriangles(ox, oy, oz, size float64) []float64 {
	v := func(x, y, z float64) [3]float64 { return [3]float64{ox + x*size, oy + y*size, oz + z*size} }
	// 8 个顶点
	p := [8][3]float64{
		v(0, 0, 0), v(1, 0, 0), v(1, 1, 0), v(0, 1, 0),
		v(0, 0, 1), v(1, 0, 1), v(1, 1, 1), v(0, 1, 1),
	}
	faces := [][3]int{
		{0, 2, 1}, {0, 3, 2}, // z=0
		{4, 5, 6}, {4, 6, 7}, // z=1
		{0, 1, 5}, {0, 5, 4}, // y=0
		{1, 2, 6}, {1, 6, 5}, // x=1
		{2, 3, 7}, {2, 7, 6}, // y=1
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

// splitTestBBox 读取 STL 零件并计算包围盒。
func splitTestBBox(t *testing.T, path string) [3][2]float64 {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mesh, err := ParseSTL(data, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	box := [3][2]float64{{math.Inf(1), math.Inf(-1)}, {math.Inf(1), math.Inf(-1)}, {math.Inf(1), math.Inf(-1)}}
	for i := 0; i+2 < len(mesh.Triangles); i += 3 {
		for k := 0; k < 3; k++ {
			v := mesh.Triangles[i+k]
			if v < box[k][0] {
				box[k][0] = v
			}
			if v > box[k][1] {
				box[k][1] = v
			}
		}
	}
	return box
}

func assertBBox(t *testing.T, label string, got, want [3][2]float64, tol float64) {
	t.Helper()
	for k := 0; k < 3; k++ {
		if math.Abs(got[k][0]-want[k][0]) > tol || math.Abs(got[k][1]-want[k][1]) > tol {
			t.Errorf("%s 第 %d 轴包围盒期望 [%g, %g]，实际 [%g, %g]",
				label, k, want[k][0], want[k][1], got[k][0], got[k][1])
		}
	}
}

// TestSplitStepAssembly 验证 STEP 装配体按结构树拆成两个命名零件，且实例位置正确应用。
func TestSplitStepAssembly(t *testing.T) {
	fixture := splitTestFixture(t)
	outDir := filepath.Join(t.TempDir(), "parts")
	data, err := RunSplitJob(WorkerJob{
		Operation: "split", InputPath: fixture, OutputDir: outDir,
		Name: "assembly.step", FormatKey: "STEP",
	}, nil)
	if err != nil {
		t.Fatalf("STEP 拆分失败: %v", err)
	}
	parts, _ := data["parts"].([]SplitPartInfo)
	if len(parts) != 2 {
		t.Fatalf("已装配体含 2 个零件，实际 %d 个（%+v）", len(parts), parts)
	}
	byName := map[string]SplitPartInfo{}
	for _, p := range parts {
		byName[p.Name] = p
	}
	boxA, okA := byName["BoxA"]
	boxB, okB := byName["BoxB"]
	if !okA || !okB {
		t.Fatalf("应保留结构树中的零件名 BoxA / BoxB，实际：%v", parts)
	}
	if boxA.Faces != 6 || boxB.Faces != 6 {
		t.Errorf("每个长方体零件应有 6 个 B-Rep 面，实际 BoxA=%d BoxB=%d", boxA.Faces, boxB.Faces)
	}
	if boxA.Ext != "stp" || boxB.Ext != "stp" {
		t.Errorf("STEP 拆分零件应输出 stp，实际 %s / %s", boxA.Ext, boxB.Ext)
	}
	if data["splitMode"] != "structure" {
		t.Errorf("splitMode 应为 structure，实际 %v", data["splitMode"])
	}
	// 通过 STEP → STL 预览回读校验世界坐标：BoxA 10×20×30，BoxB 平移 x=100 后为 5×5×5。
	partPath := func(id string) string { return filepath.Join(outDir, id+".stp") }
	gotA := meshStepBBox(t, partPath(boxA.ID))
	assertBBox(t, "BoxA", gotA, [3][2]float64{{0, 10}, {0, 20}, {0, 30}}, 0.6)
	gotB := meshStepBBox(t, partPath(boxB.ID))
	assertBBox(t, "BoxB", gotB, [3][2]float64{{100, 105}, {0, 5}, {0, 5}}, 0.6)

	// 增强产物：每个零件带 B-Rep 包围盒 / 体积 / 面积，并写出整体联动网格。
	if boxA.BBox == nil || boxB.BBox == nil {
		t.Fatalf("STEP 零件应带包围盒元数据，实际 %+v / %+v", boxA.BBox, boxB.BBox)
	}
	if math.Abs(boxB.BBox.Min[0]-100) > 0.6 || math.Abs(boxB.BBox.Max[0]-105) > 0.6 {
		t.Errorf("BoxB 包围盒 x 应约 [100,105]，实际 %+v", boxB.BBox)
	}
	if math.Abs(boxA.Volume-6000) > 1e-3 || math.Abs(boxB.Volume-125) > 1e-3 {
		t.Errorf("BoxA/BoxB 体积应约 6000/125，实际 %g / %g", boxA.Volume, boxB.Volume)
	}
	if data["hasAssembly"] != true {
		t.Errorf("STEP 拆分应生成整体联动网格，实际 %v", data["hasAssembly"])
	}
	asm := readSplitAssembly(t, filepath.Join(outDir, SplitAssemblyFileName))
	if len(asm) != 2 || len(asm[1]) == 0 || len(asm[2]) == 0 {
		t.Errorf("整体网格应包含两个非空零件，实际零件数 %d", len(asm))
	}
}

// writeTwoCubeSTL 写出一个含两个分离立方体的二进制 STL fixture。
func writeTwoCubeSTL(t *testing.T, path string) {
	t.Helper()
	raw := append(splitTestCubeTriangles(0, 0, 0, 10), splitTestCubeTriangles(100, 0, 0, 5)...)
	if err := writeSplitBinarySTL(path, raw); err != nil {
		t.Fatal(err)
	}
}

// writeTwoCubeOBJ 写出一个含两个分离立方体的 ASCII OBJ fixture。
func writeTwoCubeOBJ(t *testing.T, path string) {
	t.Helper()
	var b strings.Builder
	vertOffset := 1
	for _, box := range []struct{ x, size float64 }{{0, 10}, {100, 5}} {
		for k := 0; k < 8; k++ {
			x := box.x
			if k == 1 || k == 2 || k == 5 || k == 6 {
				x += box.size
			}
			y := 0.0
			if k == 2 || k == 3 || k == 6 || k == 7 {
				y += box.size
			}
			z := 0.0
			if k >= 4 {
				z += box.size
			}
			fmt.Fprintf(&b, "v %g %g %g\n", x, y, z)
		}
		faces := [][3]int{{0, 2, 1}, {0, 3, 2}, {4, 5, 6}, {4, 6, 7}, {0, 1, 5}, {0, 5, 4}, {1, 2, 6}, {1, 6, 5}, {2, 3, 7}, {2, 7, 6}, {3, 0, 4}, {3, 4, 7}}
		for _, f := range faces {
			fmt.Fprintf(&b, "f %d %d %d\n", f[0]+vertOffset, f[1]+vertOffset, f[2]+vertOffset)
		}
		vertOffset += 8
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTwoCube3MF 生成一个含两个 build item（第二个带平移变换）的 3MF fixture。
func writeTwoCube3MF(t *testing.T, path string) {
	t.Helper()
	// 两个对象共用同一份单位立方体网格，由 build item 的 transform 平移/缩放。
	cube := splitTestCubeTriangles(0, 0, 0, 1)
	var verts, tris strings.Builder
	for i := 0; i < len(cube); i += 3 {
		fmt.Fprintf(&verts, `<vertex x="%.9g" y="%.9g" z="%.9g"/>`, cube[i], cube[i+1], cube[i+2])
	}
	triCount := len(cube) / 9
	for i := 0; i < triCount*3; i += 3 {
		// 顶点已经是三角面平铺，每个面 3 个独立顶点。
		fmt.Fprintf(&tris, `<triangle v1="%d" v2="%d" v3="%d"/>`, i, i+1, i+2)
	}
	model := `<?xml version="1.0" encoding="UTF-8"?>
<model unit="millimeter" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
 <resources>
  <object id="1" type="model" name="UnitCube"><mesh><vertices>` + verts.String() + `</vertices><triangles>` + tris.String() + `</triangles></mesh></object>
  <object id="2" type="model" name="TransformedCube"><components><component objectid="1" transform="5 0 0 0 5 0 0 0 5 100 0 0"/></components></object>
 </resources>
 <build>
  <item objectid="1" transform="10 0 0 0 10 0 0 0 10 0 0 0"/>
  <item objectid="2"/>
 </build>
</model>`
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("3D/3dmodel.model")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(model)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSplitMeshComponents 验证 STL / OBJ / 3MF 按连通分量拆出 2 个零件，坐标一致。
func TestSplitMeshComponents(t *testing.T) {
	tmp := t.TempDir()
	cases := []struct {
		key  string
		name string
		ext  string
		make func(t *testing.T, path string)
	}{
		{"STL", "two_cubes.stl", "stl", writeTwoCubeSTL},
		{"OBJ", "two_cubes.obj", "obj", writeTwoCubeOBJ},
		{"3MF", "two_cubes.3mf", "3mf", writeTwoCube3MF},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			input := filepath.Join(tmp, tc.name)
			tc.make(t, input)
			outDir := filepath.Join(tmp, "out_"+tc.key)
			data, err := RunSplitJob(WorkerJob{
				Operation: "split", InputPath: input, OutputDir: outDir,
				Name: tc.name, FormatKey: tc.key,
			}, nil)
			if err != nil {
				t.Fatalf("%s 拆分失败: %v", tc.key, err)
			}
			parts, _ := data["parts"].([]SplitPartInfo)
			if len(parts) != 2 {
				t.Fatalf("%s 应拆出 2 个零件，实际 %d 个（%+v）", tc.key, len(parts), parts)
			}
			if data["splitMode"] != "components" || data["outputExt"] != "stl" {
				t.Errorf("splitMode/outputExt 不符：%v / %v", data["splitMode"], data["outputExt"])
			}
			for _, p := range parts {
				if p.Ext != "stl" || p.Triangles != 12 {
					t.Errorf("%s 零件 %s 应为 12 三角面的 stl，实际 ext=%s tris=%d", tc.key, p.ID, p.Ext, p.Triangles)
				}
			}
			box1 := splitTestBBox(t, filepath.Join(outDir, parts[0].ID+".stl"))
			box2 := splitTestBBox(t, filepath.Join(outDir, parts[1].ID+".stl"))
			assertBBox(t, tc.key+" 零件1", box1, [3][2]float64{{0, 10}, {0, 10}, {0, 10}}, 1e-3)
			assertBBox(t, tc.key+" 零件2", box2, [3][2]float64{{100, 105}, {0, 5}, {0, 5}}, 1e-3)
			if parts[0].FileName == parts[1].FileName {
				t.Errorf("两个零件的下载文件名不应相同：%s", parts[0].FileName)
			}
		})
	}
}

// TestSplitSingleMeshWarns 单一连通体应输出 1 个零件并附带提示。
func TestSplitSingleMeshWarns(t *testing.T) {
	tmp := t.TempDir()
	input := filepath.Join(tmp, "one.stl")
	if err := writeSplitBinarySTL(input, splitTestCubeTriangles(0, 0, 0, 10)); err != nil {
		t.Fatal(err)
	}
	data, err := RunSplitJob(WorkerJob{
		Operation: "split", InputPath: input, OutputDir: filepath.Join(tmp, "out"),
		Name: "one.stl", FormatKey: "STL",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parts, _ := data["parts"].([]SplitPartInfo)
	if len(parts) != 1 {
		t.Fatalf("单连通体应输出 1 个零件，实际 %d", len(parts))
	}
	warnings, _ := data["warnings"].([]string)
	if len(warnings) == 0 {
		t.Errorf("应给出「未检测到多个可拆解零件」的提示")
	}
}

// TestSplitUnsupportedFormat 不支持的格式应返回 E_UNSUPPORTED_FORMAT。
func TestSplitUnsupportedFormat(t *testing.T) {
	_, err := RunSplitJob(WorkerJob{
		Operation: "split", InputPath: "x.ply", OutputDir: t.TempDir(),
		Name: "x.ply", FormatKey: "PLY",
	}, nil)
	if err == nil {
		t.Fatal("PLY 不在拆分支持范围，应失败")
	}
	ce, ok := err.(*ConversionError)
	if !ok || ce.Code != "E_UNSUPPORTED_FORMAT" {
		t.Errorf("期望 E_UNSUPPORTED_FORMAT，实际 %v", err)
	}
}

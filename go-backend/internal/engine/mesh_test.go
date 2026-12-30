package engine

// mesh_test.go 验证新增的内置网格转换链路：OBJ / PLY / GLB → STEP。
//
// 三个 fixture 都是 10 × 20 × 30 mm 的长方体（GLB 按 glTF 规范以米存储为 0.01 × 0.02 × 0.03）：
//   - 三角化后 12 个三角面，共面合并后应为 6 个平面、封闭实体；
//   - 输出 STEP 的包围盒应为 (0,0,0)–(10,20,30) mm，验证 PLY/OBJ 默认毫米、
//     GLB 米→毫米的换算口径。

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// meshFixturePath 返回 tests/fixtures 下的样本路径；缺失时跳过测试。
func meshFixturePath(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("../../../tests/fixtures", name))
	if err != nil {
		t.Fatalf("解析 fixture 路径失败: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("缺少测试 fixture %s：%v", path, err)
	}
	return path
}

// meshStepBBox 把输出 STEP 经 OCCT 三角化后回读 STL，计算整体包围盒（mm）。
func meshStepBBox(t *testing.T, stepPath string) [3][2]float64 {
	t.Helper()
	stlPath := filepath.Join(t.TempDir(), "preview.stl")
	if _, err := StepPreviewToSTL(stepPath, stlPath); err != nil {
		t.Fatalf("STEP 预览三角化失败: %v", err)
	}
	data, err := os.ReadFile(stlPath)
	if err != nil {
		t.Fatalf("读取预览 STL 失败: %v", err)
	}
	parsed, err := ParseSTL(data, 1_000_000)
	if err != nil {
		t.Fatalf("解析预览 STL 失败: %v", err)
	}
	box := [3][2]float64{
		{math.Inf(1), math.Inf(-1)},
		{math.Inf(1), math.Inf(-1)},
		{math.Inf(1), math.Inf(-1)},
	}
	for i := 0; i+2 < len(parsed.Triangles); i += 3 {
		for k := 0; k < 3; k++ {
			v := parsed.Triangles[i+k]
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

// TestMeshFormatsBuiltin 确认四种网格格式已标记为内置可转换。
func TestMeshFormatsBuiltin(t *testing.T) {
	for _, key := range []string{"OBJ", "PLY", "GLB", "GLTF"} {
		f, ok := FormatForKey(key)
		if !ok {
			t.Fatalf("格式表缺少 %s", key)
		}
		if !f.Builtin {
			t.Errorf("%s 应标记为 Builtin=true（内置可转换）", key)
		}
	}
}

// TestMeshFormatsConvertToStep 端到端转换 OBJ / PLY / GLB 三个盒体 fixture 并校验封闭性、面数与包围盒。
func TestMeshFormatsConvertToStep(t *testing.T) {
	cases := []struct {
		key    string
		ext    string
		file   string
		unit   string
		expect string // 期望的 sourceUnit 关键字，用于确认单位换算口径
	}{
		{"OBJ", "obj", "cube.obj", "mm", "mm"},
		{"PLY", "ply", "cube.ply", "mm", "mm"},
		{"GLB", "glb", "cube.glb", "m", "米"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			fixture := meshFixturePath(t, tc.file)
			tmp := t.TempDir()
			job := WorkerJob{
				InputPath:      fixture,
				TempOutputPath: filepath.Join(tmp, "out.stp"),
				Name:           "Box",
				Ext:            tc.ext,
				FormatKey:      tc.key,
				UnitScale:      1,
			}
			data, err := RunJob(job, nil)
			if err != nil {
				t.Fatalf("%s 转换失败: %v", tc.key, err)
			}
			if closed, _ := data["closed"].(bool); !closed {
				t.Errorf("%s 盒体应转出封闭实体，closed=%v", tc.key, data["closed"])
			}
			// 12 个三角面共面合并后应为 6 个平面。
			if faces, _ := data["faces"].(int); faces != 6 {
				t.Errorf("%s 盒体应合并为 6 个面，实际 %d", tc.key, faces)
			}
			srcUnit, _ := data["sourceUnit"].(string)
			if !strings.Contains(srcUnit, tc.expect) {
				t.Errorf("%s 的 sourceUnit 应包含 %q，实际 %q", tc.key, tc.expect, srcUnit)
			}
			// 包围盒：GLB 源为 0.01×0.02×0.03 m，换算后应与 OBJ/PLY 一样是 10×20×30 mm。
			box := meshStepBBox(t, job.TempOutputPath)
			want := [3][2]float64{{0, 10}, {0, 20}, {0, 30}}
			for k := 0; k < 3; k++ {
				if math.Abs(box[k][0]-want[k][0]) > 0.6 || math.Abs(box[k][1]-want[k][1]) > 0.6 {
					t.Errorf("%s 第 %d 轴包围盒期望 [%g, %g] mm，实际 [%g, %g]（单位换算可能不正确）",
						tc.key, k, want[k][0], want[k][1], box[k][0], box[k][1])
				}
			}
		})
	}
}

// TestMeshFormatsReadError 非法/空网格应返回可读错误而不是崩溃。
func TestMeshFormatsReadError(t *testing.T) {
	tmp := t.TempDir()
	bad := filepath.Join(tmp, "bad.obj")
	if err := os.WriteFile(bad, []byte("this is not an obj mesh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	job := WorkerJob{
		InputPath:      bad,
		TempOutputPath: filepath.Join(tmp, "out.stp"),
		Name:           "Bad",
		Ext:            "obj",
		FormatKey:      "OBJ",
	}
	_, err := RunJob(job, nil)
	if err == nil {
		t.Fatal("非法 OBJ 应转换失败")
	}
	ce, ok := err.(*ConversionError)
	if !ok || (ce.Code != "E_MESH_READ" && ce.Code != "E_MESH_EMPTY") {
		t.Errorf("期望 E_MESH_READ 或 E_MESH_EMPTY，实际 %v", err)
	}
}

// TestPlyASCIIFixture 校验 ASCII PLY fixture 的解析结果。
func TestPlyASCIIFixture(t *testing.T) {
	data, err := os.ReadFile(meshFixturePath(t, "cube.ply"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ParsePLY(data, 1_000_000)
	if err != nil {
		t.Fatalf("解析 cube.ply 失败: %v", err)
	}
	if res.Kind != "ascii" {
		t.Errorf("编码应为 ascii，实际 %s", res.Kind)
	}
	if res.Vertices != 8 || res.Faces != 12 || res.TriangleCount != 12 {
		t.Errorf("期望 8 顶点 / 12 面 / 12 三角面，实际 %d / %d / %d",
			res.Vertices, res.Faces, res.TriangleCount)
	}
}

// TestPlyBinaryLittleEndian 用手工构造的二进制 PLY 验证四边形面被扇形三角化为 2 个三角面。
func TestPlyBinaryLittleEndian(t *testing.T) {
	var buf bytes.Buffer
	header := "ply\n" +
		"format binary_little_endian 1.0\n" +
		"element vertex 4\n" +
		"property float x\nproperty float y\nproperty float z\n" +
		"element face 1\n" +
		"property list uchar int vertex_indices\n" +
		"end_header\n"
	buf.WriteString(header)
	verts := [][3]float32{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}}
	for _, v := range verts {
		if err := binary.Write(&buf, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	buf.WriteByte(4)                                              // 面顶点个数 uchar
	binary.Write(&buf, binary.LittleEndian, [4]int32{0, 1, 2, 3}) // 索引列表 int32

	res, err := ParsePLY(buf.Bytes(), 1_000_000)
	if err != nil {
		t.Fatalf("解析二进制 PLY 失败: %v", err)
	}
	if res.Kind != "binary_little_endian" || res.TriangleCount != 2 || len(res.Triangles) != 18 {
		t.Fatalf("期望 2 个三角面 / 18 个坐标，实际 kind=%s tris=%d len=%d",
			res.Kind, res.TriangleCount, len(res.Triangles))
	}
}

// TestPlyPointCloudRejected 无面元素的 PLY（点云）应明确报 E_PLY_NO_FACE。
func TestPlyPointCloudRejected(t *testing.T) {
	ply := "ply\nformat ascii 1.0\nelement vertex 1\n" +
		"property float x\nproperty float y\nproperty float z\nend_header\n0 0 0\n"
	_, err := ParsePLY([]byte(ply), 1_000_000)
	if err == nil {
		t.Fatal("点云 PLY 应转换失败")
	}
	ce, ok := err.(*ConversionError)
	if !ok || ce.Code != "E_PLY_NO_FACE" {
		t.Errorf("期望 E_PLY_NO_FACE，实际 %v", err)
	}
}

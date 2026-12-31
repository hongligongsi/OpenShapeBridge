package engine

// split_assembly_test.go 覆盖装配体拆分的增强产物：
//   - 每个零件的包围盒 / 质心 / 体积 / 面积（网格走散度定理近似，STEP 走 OCCT BRepGProp）；
//   - 整体联动网格 assembly.bin（OSBPART1）的结构与内容；
//   - 超过三角面上限时跳过整体网格但保留逐件零件。

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// readSplitAssembly 解析 OSBPART1 文件，返回零件序号 → 三角面坐标（float32 转 float64）。
func readSplitAssembly(t *testing.T, path string) map[int][]float64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("打开整体网格失败: %v", err)
	}
	defer f.Close()
	r := bufio.NewReader(f)
	magic := make([]byte, 8)
	if _, err := r.Read(magic); err != nil {
		t.Fatalf("读取魔数失败: %v", err)
	}
	if string(magic) != splitAssemblyMagic {
		t.Fatalf("魔数应为 %q，实际 %q", splitAssemblyMagic, string(magic))
	}
	var partCount uint32
	if err := binary.Read(r, binary.LittleEndian, &partCount); err != nil {
		t.Fatalf("读取零件数失败: %v", err)
	}
	out := make(map[int][]float64, partCount)
	for i := uint32(0); i < partCount; i++ {
		var index, triCount uint32
		if err := binary.Read(r, binary.LittleEndian, &index); err != nil {
			t.Fatalf("读取零件序号失败: %v", err)
		}
		if err := binary.Read(r, binary.LittleEndian, &triCount); err != nil {
			t.Fatalf("读取三角面数失败: %v", err)
		}
		coords := make([]float64, triCount*9)
		for k := range coords {
			var v float32
			if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
				t.Fatalf("读取坐标失败: %v", err)
			}
			coords[k] = float64(v)
		}
		out[int(index)] = coords
	}
	return out
}

func TestSplitMeshStats(t *testing.T) {
	cube := splitTestCubeTriangles(0, 0, 0, 10)
	st, ok := splitMeshStats(cube)
	if !ok {
		t.Fatal("立方体三角面应可统计")
	}
	if math.Abs(st.Volume-1000) > 1e-6 {
		t.Errorf("10³ 立方体体积应为 1000，实际 %g", st.Volume)
	}
	if math.Abs(st.Area-600) > 1e-6 {
		t.Errorf("10³ 立方体表面积应为 600，实际 %g", st.Area)
	}
	if math.Abs(st.Centroid[0]-5) > 1e-6 || math.Abs(st.Centroid[1]-5) > 1e-6 || math.Abs(st.Centroid[2]-5) > 1e-6 {
		t.Errorf("立方体质心应为 (5,5,5)，实际 %v", st.Centroid)
	}
	if math.Abs(st.BBox.Min[0]) > 1e-9 || math.Abs(st.BBox.Max[2]-10) > 1e-9 {
		t.Errorf("包围盒不符：%+v", st.BBox)
	}
	if _, ok := splitMeshStats(nil); ok {
		t.Error("空三角面不应返回有效统计")
	}
}

func TestSplitMeshAssemblyOutput(t *testing.T) {
	tmp := t.TempDir()
	input := filepath.Join(tmp, "two.stl")
	writeTwoCubeSTL(t, input)
	outDir := filepath.Join(tmp, "out")
	data, err := RunSplitJob(WorkerJob{
		Operation: "split", InputPath: input, OutputDir: outDir,
		Name: "two.stl", FormatKey: "STL",
	}, nil)
	if err != nil {
		t.Fatalf("STL 拆分失败: %v", err)
	}
	if data["hasAssembly"] != true {
		t.Errorf("应生成整体联动网格（hasAssembly=true），实际 %v", data["hasAssembly"])
	}
	parts, _ := data["parts"].([]SplitPartInfo)
	if len(parts) != 2 {
		t.Fatalf("应拆出 2 个零件，实际 %d", len(parts))
	}
	// 第二个零件是 5³ 立方体，位于 x=100..105。
	p2 := parts[1]
	if p2.BBox == nil || math.Abs(p2.BBox.Min[0]-100) > 1e-6 || math.Abs(p2.BBox.Max[0]-105) > 1e-6 {
		t.Errorf("第二个零件包围盒不符：%+v", p2.BBox)
	}
	if math.Abs(p2.Volume-125) > 1e-6 || math.Abs(p2.Area-150) > 1e-6 {
		t.Errorf("第二个零件体积/面积应为 125/150，实际 %g/%g", p2.Volume, p2.Area)
	}
	if p2.Centroid == nil || math.Abs((*p2.Centroid)[0]-102.5) > 1e-6 {
		t.Errorf("第二个零件质心 x 应为 102.5，实际 %v", p2.Centroid)
	}
	asm := readSplitAssembly(t, filepath.Join(outDir, SplitAssemblyFileName))
	if len(asm) != 2 {
		t.Fatalf("整体网格应包含 2 个零件，实际 %d", len(asm))
	}
	if len(asm[1])/9 != 12 || len(asm[2])/9 != 12 {
		t.Errorf("每个零件应为 12 个三角面，实际 %d / %d", len(asm[1])/9, len(asm[2])/9)
	}
}

func TestSplitAssemblyOverflowSkipsAssembly(t *testing.T) {
	tmp := t.TempDir()
	input := filepath.Join(tmp, "one.stl")
	if err := writeSplitBinarySTL(input, splitTestCubeTriangles(0, 0, 0, 10)); err != nil {
		t.Fatal(err)
	}
	// 12 个三角面，超过注入的上限 5 → 应标记 overflow、Finish 返回 false 并删除半成品文件。
	outDir := filepath.Join(tmp, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := newSplitAssemblyWriter(outDir, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	w.AddPart(1, splitTestCubeTriangles(0, 0, 0, 10))
	if !w.Overflow() {
		t.Fatal("超过三角面上限应标记 overflow")
	}
	if w.Finish() {
		t.Fatal("超限时 Finish 应返回 false")
	}
	if _, err := os.Stat(filepath.Join(outDir, SplitAssemblyFileName)); !os.IsNotExist(err) {
		t.Errorf("超限后不应保留 assembly.bin，实际 stat err=%v", err)
	}
}

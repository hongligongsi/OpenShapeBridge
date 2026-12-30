package engine

// ifcopenshell_test.go 验证 IfcOpenShell 精确 IFC 链路的端到端行为。
//
// 两个核心断言：
//  1. wall.ifc（0.2m × 3m 轮廓、挤出 2.5m，单位显式声明为米）转 STEP 后应为
//     6 面封闭实体——验证参数化几何（IfcExtrudedAreaSolid）真的被 OCCT 求解；
//  2. 预览 STL 的包围盒应为 (0,0,0)–(200,3000,2500) mm——验证 IfcOpenShell
//     米制输出 × 1000 的单位换算，这是 IFC 链路最容易出错的地方。
//
// IfcOpenShell 静态库由构建脚本链接；本测试与 occt_test.go 一样要求 CGO 环境。
import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// 仓库根的 tests/fixtures（测试二进制的工作目录是 go-backend/internal/engine，向上三级到根）。
const ifcFixtureRelPath = "../../../tests/fixtures/wall.ifc"

func ifcFixturePath(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(ifcFixtureRelPath)
	if err != nil {
		t.Fatalf("解析 fixture 路径失败: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("缺少测试 fixture %s：%v", path, err)
	}
	return path
}

// skipIfUnavailable 在未链接 IfcOpenShell 的构建（OSB_NO_IFCOPENSHELL stub）里跳过
// 精确内核测试，避免 Docker / 无 IfcOpenShell 环境的 CI 误报失败。
func skipIfUnavailable(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if ce, ok := err.(*ConversionError); ok && ce.Code == "E_IFC_UNAVAILABLE" {
		t.Skip("本二进制未编译 IfcOpenShell 精确内核（OSB_NO_IFCOPENSHELL）")
	}
}

// TestIfcFacetedConvertFlow 面片类 IFC（IFCTRIANGULATEDFACESET）端到端转换：
// 无论精确内核是否编译，RunJob 都应产出封闭实体 STEP——
// 有精确内核走 IfcOpenShell，没有则自动回退轻量解析器 + 网格重建。
func TestIfcFacetedConvertFlow(t *testing.T) {
	fixture, err := filepath.Abs("../../../tests/fixtures/wall_facets.ifc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fixture); err != nil {
		t.Skipf("缺少测试 fixture %s：%v", fixture, err)
	}
	tmp := t.TempDir()
	job := WorkerJob{
		InputPath:      fixture,
		TempOutputPath: filepath.Join(tmp, "out.stp"),
		Name:           "FacetedWall",
		Ext:            "ifc",
		FormatKey:      "IFC",
	}
	data, err := RunJob(job, nil)
	if err != nil {
		t.Fatalf("面片 IFC 转换失败: %v", err)
	}
	if closed, _ := data["closed"].(bool); !closed {
		t.Errorf("0.2m × 3m × 2.5m 盒体应转出封闭实体，closed=%v", data["closed"])
	}
	// 两种链路的单位换算最终都应为毫米：轻量回退走共面合并得 6 面；
	// IfcOpenShell 对 tessellation 是逐三角面重建，缝合后可能保留 12 面——两种都算通过。
	faces, _ := data["faces"].(int)
	if faces != 6 && faces != 12 {
		t.Errorf("盒体应输出 6 面（合并）或 12 面（逐三角缝合），实际 %d（engine=%v）", faces, data["engine"])
	}
}

// TestIfcOpenShellToStep 转换最小 IFC4 墙体并校验 STEP 输出为封闭实体。
func TestIfcOpenShellToStep(t *testing.T) {
	fixture := ifcFixturePath(t)
	out := filepath.Join(t.TempDir(), "wall.step")

	res, err := IfcOpenShellToStep(fixture, out)
	skipIfUnavailable(t, err)
	if err != nil {
		t.Fatalf("IfcOpenShellToStep 失败: %v", err)
	}
	if res.Elements != 1 {
		t.Errorf("应求解 1 个构件，实际 %d", res.Elements)
	}
	// 挤出矩形轮廓 = 4 个侧面 + 2 个端面 = 6 个 B-Rep 面。
	if res.Faces != 6 {
		t.Errorf("墙面数应为 6，实际 %d（参数化挤出可能未被完整求解）", res.Faces)
	}
	verified, err := VerifyStepFile(out, "E_IFC_ENGINE")
	if err != nil {
		t.Fatalf("输出 STEP 校验失败: %v", err)
	}
	if !verified.Closed {
		t.Errorf("0.2m × 3m × 2.5m 挤出体应为封闭实体，实际 representation=%s closed=%v",
			verified.Representation, verified.Closed)
	}
	if verified.Faces != 6 {
		t.Errorf("STEP 回读面数应为 6，实际 %d", verified.Faces)
	}
}

// TestIfcOpenShellPreviewSTLUnits 验证预览 STL 的包围盒是毫米制（×1000 换算正确）。
func TestIfcOpenShellPreviewSTLUnits(t *testing.T) {
	fixture := ifcFixturePath(t)
	out := filepath.Join(t.TempDir(), "wall.stl")

	triangles, err := IfcOpenShellPreviewToSTL(fixture, out)
	skipIfUnavailable(t, err)
	if err != nil {
		t.Fatalf("IfcOpenShellPreviewToSTL 失败: %v", err)
	}
	if triangles <= 0 {
		t.Fatalf("预览三角面数应大于 0，实际 %d", triangles)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("读取 STL 失败: %v", err)
	}
	parsed, err := ParseSTL(data, 1_000_000)
	if err != nil {
		t.Fatalf("解析回读 STL 失败: %v", err)
	}
	// 包围盒期望：0–200 / 0–3000 / 0–2500（mm）。留 1mm 容差吸收网格化噪声。
	expect := [][2]float64{{0, 200}, {0, 3000}, {0, 2500}}
	got := [3][2]float64{{math.Inf(1), math.Inf(-1)}, {math.Inf(1), math.Inf(-1)}, {math.Inf(1), math.Inf(-1)}}
	for i := 0; i+2 < len(parsed.Triangles); i += 3 {
		for k := 0; k < 3; k++ {
			v := parsed.Triangles[i+k]
			if v < got[k][0] {
				got[k][0] = v
			}
			if v > got[k][1] {
				got[k][1] = v
			}
		}
	}
	for k := 0; k < 3; k++ {
		if math.Abs(got[k][0]-expect[k][0]) > 1 || math.Abs(got[k][1]-expect[k][1]) > 1 {
			t.Errorf("第 %d 轴包围盒期望 [%g, %g] mm，实际 [%g, %g]（单位换算可能不正确）",
				k, expect[k][0], expect[k][1], got[k][0], got[k][1])
		}
	}
}

// TestIfcOpenShellReadError 非法输入应返回可读的 E_IFC_READ 而不是 panic / 崩溃。
func TestIfcOpenShellReadError(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.ifc")
	if err := os.WriteFile(bad, []byte("this is not an IFC file at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := IfcOpenShellToStep(bad, filepath.Join(t.TempDir(), "out.step"))
	if err == nil {
		t.Fatal("非法 IFC 应转换失败")
	}
	// stub 构建（OSB_NO_IFCOPENSHELL）不读文件、统一返回 E_IFC_UNAVAILABLE，同样算「如实失败」。
	if ce, ok := err.(*ConversionError); ok && ce.Code != "E_IFC_READ" && ce.Code != "E_IFC_UNAVAILABLE" {
		t.Errorf("期望错误码 E_IFC_READ（或 stub 的 E_IFC_UNAVAILABLE），实际 %s", ce.Code)
	}
}

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 3DM 测试样本取自 openNURBS 官方仓库自带的 example_files（Rhino 各版本的真实文件），
// 按 openNURBS 许可证允许随项目再分发；放在 tests/fixtures/opennurbs/ 下，不依赖本机工具链目录。
// 覆盖四类几何来源：B-rep、挤出体、网格、SubD，正好对应桥接层里四条独立的转换分支。
func threeDMFixtures(t *testing.T) map[string]string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "tests", "fixtures", "opennurbs")
	names := []string{"v5_my_brep.3dm", "v5_extrusions.3dm", "v5_my_mesh.3dm", "v7_rhino_logo_subd.3dm"}
	out := make(map[string]string, len(names))
	for _, name := range names {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("缺少 3DM 测试样本 %s: %v", path, err)
		}
		out[name] = path
	}
	return out
}

// TestOpenNURBSTrianglesToStep 验证四类 Rhino 几何都能经内置 openNURBS + OCCT 转出可被内核回读的 STEP。
// 不写死具体面数：openNURBS 版本与精度策略变化时数值会变，这里只要求「确实转出了几何」且输出可回读。
func TestOpenNURBSThreeDMToStep(t *testing.T) {
	for name, input := range threeDMFixtures(t) {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), strings.TrimSuffix(name, ".3dm")+".stp")
			res, err := OpenNURBSThreeDMToStep(input, out)
			if err != nil {
				t.Fatalf("3DM 转换失败: %v", err)
			}
			// 至少有一种几何来源被识别；否则说明读取或遍历逻辑退化成空转。
			if res.Breps+res.Extrusions+res.Surfaces+res.Meshes+res.SubDFaces == 0 {
				t.Fatalf("未识别到任何 3DM 几何: %+v", res)
			}
			info, err := os.Stat(out)
			if err != nil || info.Size() < 500 {
				t.Fatalf("STEP 输出缺失或过小: %v %v", info, err)
			}
			content, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			text := string(content)
			if !strings.Contains(text, "ISO-10303-21") || !strings.Contains(text, "MANIFOLD_SOLID_BREP") &&
				!strings.Contains(text, "ADVANCED_FACE") && !strings.Contains(text, "CLOSED_SHELL") {
				t.Fatal("STEP 输出中没有实体/曲面拓扑")
			}
			// 单位约定：桥接层按 Rhino 文件单位换算后统一以毫米写出，STEP 里必须是 mm。
			if !strings.Contains(text, ".MILLI.") {
				t.Fatal("STEP 输出未使用毫米单位")
			}
			verified, err := OcctVerifySolid(out)
			if err != nil || verified.Faces < 1 {
				t.Fatalf("OpenCascade 无法回读 3DM 转出的 STEP: %+v %v", verified, err)
			}
		})
	}
}

// TestOpenNURBSThreeDMBadInput 验证损坏/不存在的文件走 E_3DM_READ，而不是崩溃或写出空文件。
func TestOpenNURBSThreeDMBadInput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "bad.stp")
	_, err := OpenNURBSThreeDMToStep(filepath.Join(t.TempDir(), "missing.3dm"), out)
	if err == nil {
		t.Fatal("不存在的文件竟然转换成功")
	}
	ce, ok := err.(*ConversionError)
	if !ok || ce.Code != "E_3DM_READ" {
		t.Fatalf("错误码不符合预期: %v", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("失败时不应留下输出文件")
	}
}

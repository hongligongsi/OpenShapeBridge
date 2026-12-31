package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveKernels 验证内核实况汇总：顺序固定、基础内核始终就绪、可选内核标记正确，
// 未就绪的项必须给出可读的处理建议（横幅与能力接口直接依赖这些字段）。
func TestResolveKernels(t *testing.T) {
	kernels := ResolveKernels()
	ids := []string{"occt", "opennurbs", "ifcopenshell", "libredwg", "bridge"}
	if len(kernels) != len(ids) {
		t.Fatalf("内核数量 = %d，want %d", len(kernels), len(ids))
	}
	byID := map[string]KernelStatus{}
	for i, k := range kernels {
		if k.ID != ids[i] {
			t.Errorf("第 %d 项 id = %q，want %q", i, k.ID, ids[i])
		}
		if k.Label == "" || k.Detail == "" {
			t.Errorf("%s 缺少 Label / Detail：%+v", k.ID, k)
		}
		if !k.Ready && k.Hint == "" {
			t.Errorf("%s 未就绪但没有 Hint：%+v", k.ID, k)
		}
		byID[k.ID] = k
	}
	for _, id := range []string{"occt", "opennurbs"} {
		if !byID[id].Ready {
			t.Errorf("%s 应始终就绪（CGO 静态链接）：%+v", id, byID[id])
		}
	}
	if byID["ifcopenshell"].Ready != ifcOpenShellLinked() {
		t.Errorf("IfcOpenShell 就绪状态 %v 与底层链接状态 %v 不一致", byID["ifcopenshell"].Ready, ifcOpenShellLinked())
	}
	if !byID["bridge"].Optional {
		t.Errorf("商业桥接引擎应标记为可选（缺失不影响内置格式）")
	}
	if byID["bridge"].Ready != ResolveBridge().Configured {
		t.Errorf("桥接引擎就绪状态与 ResolveBridge 不一致")
	}
}

// TestResolveDwgDecoder 验证 DWG 解码器的优先级与未安装时的提示：
// 显式 CX_DWG_CONVERTER_CMD 优先于 PATH 探测；都没有时返回未就绪并给出中文建议。
func TestResolveDwgDecoder(t *testing.T) {
	// 用一个空目录充当 PATH，避免本机恰好装了 dwg2dxf 影响断言。
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CX_DWG_CONVERTER_CMD", "\"C:\\Tools\\oda.exe\" {input} {output}")
	if ready, label, hint := resolveDwgDecoder(); !ready || label != "自定义 DWG 解码器" || hint != "" {
		t.Errorf("显式配置应就绪：ready=%v label=%q hint=%q", ready, label, hint)
	}

	t.Setenv("CX_DWG_CONVERTER_CMD", "")
	ready, label, hint := resolveDwgDecoder()
	if ready {
		t.Fatalf("PATH 为空且未配置时应未就绪，实际 ready label=%q", label)
	}
	if label != "LibreDWG" || !strings.Contains(hint, "dwg2dxf") || !strings.Contains(hint, "CX_DWG_CONVERTER_CMD") {
		t.Errorf("未就绪提示不完整：label=%q hint=%q", label, hint)
	}

	// PATH 中放一个假的 dwg2dxf（不执行，仅探测文件名），应被识别为 LibreDWG。
	// 同时写无扩展名与 .exe 两个文件名，让测试在 Windows 与类 Unix 上都能命中。
	dir := t.TempDir()
	for _, name := range []string{"dwg2dxf", "dwg2dxf.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	if ready, label, _ := resolveDwgDecoder(); !ready || label != "LibreDWG dwg2dxf" {
		t.Errorf("PATH 中存在 dwg2dxf 时应识别为 LibreDWG：ready=%v label=%q", ready, label)
	}
}

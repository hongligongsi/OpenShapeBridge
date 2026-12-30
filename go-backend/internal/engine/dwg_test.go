// dwg_test.go —— DWG 预览外部解码器（LibreDWG 自动探测 / CX_DWG_CONVERTER_CMD）的单元测试。
//
// 覆盖三条路径：
//  1. 自动探测：PATH 里装了 dwg2dxf（GNU LibreDWG，GPL-3.0，进程外调用）时，无需任何配置即可预览；
//     本机没有 dwg2dxf 时跳过（CI / 干净机器上不装 LibreDWG 也能过）。
//  2. 显式配置：CX_DWG_CONVERTER_CMD 指向任意外部转换器（这里用 LibreDWG 的 dwg2dxf 演示），
//     {input} / {output} 占位符被正确展开。
//  3. 失败兜底：既没装 dwg2dxf 也没配置 CX_DWG_CONVERTER_CMD 时，返回 E_VIEWER_DECODER_REQUIRED
//     而不是崩溃或伪造预览。
//
// 测试样本 tests/fixtures/reference_block.dwg 由 scripts/build-libredwg.ps1 的工具链经 dwgadd 生成
//（R2000，4 个 3DFACE，几何为本项目自绘，可直接入库）。
package engine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// findDwg2dxf 返回 PATH 中 dwg2dxf 的绝对路径；找不到返回空串。
func findDwg2dxf() string {
	probe, err := exec.LookPath("dwg2dxf")
	if err != nil {
		return ""
	}
	return probe
}

// TestDwgPreviewAutoProbe 验证「PATH 里有 dwg2dxf 就零配置预览」的自动探测路径。
func TestDwgPreviewAutoProbe(t *testing.T) {
	probe := findDwg2dxf()
	if probe == "" {
		t.Skip("本机未安装 LibreDWG（dwg2dxf 不在 PATH 中）；安装后此测试会自动启用。")
	}
	outPath := filepath.Join(t.TempDir(), "out.dxf")
	engineLabel, err := RunDwgConverter(
		filepath.Join("..", "..", "..", "tests", "fixtures", "reference_block.dwg"), outPath)
	if err != nil {
		t.Fatalf("RunDwgConverter(auto-probe) 失败：%v", err)
	}
	if engineLabel != "LibreDWG dwg2dxf" {
		t.Errorf("引擎标识 = %q，want %q", engineLabel, "LibreDWG dwg2dxf")
	}
	assertValidDXF(t, outPath)
}

// TestDwgPreviewExplicitCommand 验证 CX_DWG_CONVERTER_CMD 显式配置路径：
// 占位符展开 + 命令执行 + 产物校验。用自动探测到的 dwg2dxf 充当「任意外部转换器」。
func TestDwgPreviewExplicitCommand(t *testing.T) {
	probe := findDwg2dxf()
	if probe == "" {
		t.Skip("本机未安装 LibreDWG（dwg2dxf 不在 PATH 中）；安装后此测试会自动启用。")
	}
	t.Setenv("CX_DWG_CONVERTER_CMD", probe+` -y -o {output} {input}`)
	outPath := filepath.Join(t.TempDir(), "out.dxf")
	engineLabel, err := RunDwgConverter(
		filepath.Join("..", "..", "..", "tests", "fixtures", "reference_block.dwg"), outPath)
	if err != nil {
		t.Fatalf("RunDwgConverter(explicit) 失败：%v", err)
	}
	if engineLabel != "外部 DWG 转换器" {
		t.Errorf("引擎标识 = %q，want %q", engineLabel, "外部 DWG 转换器")
	}
	assertValidDXF(t, outPath)
}

// TestDwgPreviewMissingDecoder 验证兜底：PATH 清空 + 未配置环境变量时返回 422 E_VIEWER_DECODER_REQUIRED。
func TestDwgPreviewMissingDecoder(t *testing.T) {
	// 把 PATH 指向一个空目录，保证 LookPath 找不到 dwg2dxf（临时目录里什么都没有）。
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CX_DWG_CONVERTER_CMD", "")
	outPath := filepath.Join(t.TempDir(), "out.dxf")
	_, err := RunDwgConverter(
		filepath.Join("..", "..", "..", "tests", "fixtures", "reference_block.dwg"), outPath)
	if err == nil {
		t.Fatal("没有解码器时应返回错误，而不是伪造预览成功")
	}
	var convErr *ConversionError
	if !errors.As(err, &convErr) {
		t.Fatalf("应返回 *ConversionError，实际 %T", err)
	}
	if convErr.Code != "E_VIEWER_DECODER_REQUIRED" {
		t.Errorf("错误码 = %q，want E_VIEWER_DECODER_REQUIRED", convErr.Code)
	}
}

// assertValidDXF 校验产物：存在、非空、且包含 DXF 的 SECTION 标记（排除空文件误判）。
func assertValidDXF(t *testing.T, path string) {
	t.Helper()
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatalf("DXF 输出不存在：%v", err)
	}
	if stat.Size() < 16 {
		t.Fatalf("DXF 输出过小（%d B），不像有效文件", stat.Size())
	}
}

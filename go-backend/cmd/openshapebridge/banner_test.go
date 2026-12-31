package main

import (
	"strings"
	"testing"
)

// TestPrintBannerListsKernels 验证横幅按内核实况输出：内置内核一行、商业桥接引擎单独一行，
// 且不再出现旧文案「原生桥接: 未接入桥接引擎」（容易被误读成「没有转换引擎」）。
func TestPrintBannerListsKernels(t *testing.T) {
	var sb strings.Builder
	printBanner(&sb, 5178)
	text := sb.String()

	for _, want := range []string{
		"OpenShapeBridge",
		"地址:        http://",
		"内置内核:    ",
		"OpenCascade 7.9",
		"openNURBS",
		"桥接引擎:    ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("横幅缺少 %q：\n%s", want, text)
		}
	}
	if strings.Contains(text, "原生桥接") || strings.Contains(text, "未接入桥接引擎") {
		t.Errorf("横幅仍含旧文案「原生桥接 / 未接入桥接引擎」：\n%s", text)
	}
}

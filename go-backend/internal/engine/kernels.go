package engine

import (
	"os"
	"os/exec"
	"strings"
)

// KernelStatus 描述一项内核在「当前这份二进制 + 这台机器」上的真实状态。
//
// 为什么要单独做一层探测，而不是在界面 / 横幅里写死能力表：
//   - Windows 发行包链接了 IfcOpenShell 精确内核，Docker / Linux 构建是 stub，IFC 走轻量回退；
//   - LibreDWG（dwg2dxf）在容器镜像里随镜像分发，Windows 上由用户自备或配置 CX_DWG_CONVERTER_CMD；
//   - 商业桥接引擎（SLDPRT / SLDASM / PRT / X_T / JT / SAT）是可选项，未接入不影响其余格式。
//
// 三者组合出多种实际形态，启动横幅与 /api/capabilities 必须如实反映，让「为什么某个格式不能用」一眼可查。
type KernelStatus struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Ready    bool   `json:"ready"`
	Optional bool   `json:"optional"` // true 表示缺失不影响核心功能（目前仅商业桥接引擎）
	Detail   string `json:"detail"`
	Hint     string `json:"hint,omitempty"` // 仅未就绪时给出：原因与处理建议
}

// ResolveKernels 汇总内核状态，顺序固定：OCCT → openNURBS → IfcOpenShell → LibreDWG → 桥接引擎。
func ResolveKernels() []KernelStatus {
	bridge := ResolveBridge()
	dwgReady, dwgLabel, dwgHint := resolveDwgDecoder()
	ifcReady := ifcOpenShellLinked()

	kernels := []KernelStatus{
		{
			ID: "occt", Label: "OpenCascade 7.9", Ready: true,
			Detail: "STEP / IGES / STL / 3DM 读写、装配体拆分、打印风险与 CNC 面级分析",
		},
		{
			ID: "opennurbs", Label: "openNURBS", Ready: true,
			Detail: "Rhino 3DM 读取并转 STEP AP214",
		},
		{
			ID: "ifcopenshell", Label: "IfcOpenShell", Ready: ifcReady,
			Detail: "IFC2x3 / IFC4 精确几何求解（米 → 毫米）",
		},
		{
			ID: "libredwg", Label: dwgLabel, Ready: dwgReady,
			Detail: "DWG → DXF 预览解码（GPL 外部进程，不链接进主程序）",
		},
		{
			ID: "bridge", Label: bridge.Label, Ready: bridge.Configured, Optional: true,
			Detail: bridge.Detail,
		},
	}
	if !ifcReady {
		kernels[2].Hint = "本二进制未链接 IfcOpenShell 精确内核（Linux / Docker 构建默认），IFC 走轻量面片回退"
	}
	if !dwgReady {
		kernels[3].Hint = dwgHint
	}
	if !bridge.Configured {
		kernels[4].Hint = "可选：SLDPRT / SLDASM / PRT / X_T / JT / SAT 需要商用桥接引擎（CrossManager CLI 或 CX_BRIDGE_CMD）"
	}
	return kernels
}

// resolveDwgDecoder 判断 DWG 预览解码器的实际来源，与 RunDwgConverter 的优先级保持一致：
//  1. CX_DWG_CONVERTER_CMD 显式模板（可指向 ODA 等任意命令行转换器）；
//  2. PATH 中的 LibreDWG dwg2dxf（零配置自动探测）。
//
// 都没有时返回未就绪与处理建议；这里只做探测，不执行任何子进程。
func resolveDwgDecoder() (ready bool, label, hint string) {
	if strings.TrimSpace(os.Getenv("CX_DWG_CONVERTER_CMD")) != "" {
		return true, "自定义 DWG 解码器", ""
	}
	if _, err := exec.LookPath("dwg2dxf"); err == nil {
		return true, "LibreDWG dwg2dxf", ""
	}
	return false, "LibreDWG", "未安装 dwg2dxf 且未配置 CX_DWG_CONVERTER_CMD，DWG 需先另存为 DXF 预览（其余格式不受影响）"
}

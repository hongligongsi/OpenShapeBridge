package engine

// preview.go 为查看器生成预览数据：把 CAD / IFC / DWG 等浏览器不能直接读取的格式
// 在本机转换成可渲染的二进制 STL（三维）或 DXF（二维），全程不联网。
//
// 为什么单独设计一个 --preview 子进程模式：
//   - STEP / IGES 的三角化、桥接引擎调用都可能耗时很久或崩溃；放在独立进程里，
//     主服务与 SSE 队列不会被拖住，超时可直接强杀（与 --worker 的设计一脉相承）；
//   - 与 --worker 共用同一个 exe，发行版不需要额外依赖。
import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PreviewJob 是通过 stdin 传给 --preview 子进程的作业描述。
type PreviewJob struct {
	InputPath  string `json:"inputPath"`
	OutputPath string `json:"outputPath"`
	FormatKey  string `json:"formatKey"`
	Ext        string `json:"ext"`
}

// PreviewResult 是 --preview 子进程通过 stdout 返回的结果。
type PreviewResult struct {
	Kind      string `json:"kind"` // "stl" 三维网格 / "dxf" 二维图纸
	Triangles int    `json:"triangles,omitempty"`
	Engine    string `json:"engine,omitempty"`
}

// PreviewMessage 是子进程最后一行 JSON 输出（与 WorkerMessage 同风格）。
type PreviewMessage struct {
	OK    bool           `json:"ok"`
	Data  *PreviewResult `json:"data,omitempty"`
	Error *ConversionError `json:"error,omitempty"`
}

// RunPreviewCLI 以 --preview 参数运行单任务预览子进程。
// stdin 一行 PreviewJob JSON，stdout 一行 PreviewMessage JSON；退出码 0 成功，1 失败，2 输入错误。
func RunPreviewCLI() int {
	line, err := bufio.NewReaderSize(os.Stdin, 64*1024).ReadBytes('\n')
	if err != nil && err != io.EOF {
		return 2
	}
	var job PreviewJob
	if err := json.Unmarshal(line, &job); err != nil {
		return 2
	}
	data, err := BuildPreview(job)
	msg := PreviewMessage{}
	if err != nil {
		msg.Error = ToPublicError(err)
	} else {
		msg.OK = true
		msg.Data = data
	}
	b, _ := json.Marshal(msg)
	fmt.Fprintln(os.Stdout, string(b))
	if err != nil {
		return 1
	}
	return 0
}

// BuildPreview 按格式的 ViewEngine 选择解码链路并写出预览文件。
func BuildPreview(job PreviewJob) (*PreviewResult, error) {
	format, ok := FormatForKey(job.FormatKey)
	if !ok {
		return nil, newError("E_UNSUPPORTED_FORMAT", "不支持的预览格式："+job.Ext, 415, "")
	}
	switch format.ViewEngine {
	case "occt":
		return buildOcctPreview(job)
	case "ifc":
		n, err := ParseIFCToSTL(job.InputPath, job.OutputPath)
		if err != nil {
			return nil, err
		}
		return &PreviewResult{Kind: "stl", Triangles: n, Engine: "IFC-SPF 轻量解析器"}, nil
	case "bridge":
		return buildBridgePreview(job, format)
	case "external":
		if err := RunDwgConverter(job.InputPath, job.OutputPath); err != nil {
			return nil, err
		}
		return &PreviewResult{Kind: "dxf", Engine: "外部 DWG 转换器"}, nil
	default:
		return nil, newError("E_VIEWER_USE_RAW", "该格式应由浏览器直接读取原始文件。", 400, "")
	}
}

// buildOcctPreview 按源格式选择解码链路：
//   - STEP：直读通道——读入 shape 后直接并行三角化写 STL，跳过「规范化 STEP → 再读回」往返
//     （规范化几何不变，直读结果与旧两段式逐字节一致）；
//   - 3DM / IGES：保留「源格式 → 中间 STEP → STL」两段式。这不是多余的中转：
//     STEP 写读过程会执行 OCCT 的 ShapeFix 修复（补 pcurves、缝合检查），
//     实测 3DM compound 跳过修复直接网格化会漏面（外圈部位缺失，包围盒 447 vs 714 mm），
//     IGES 则依赖写出侧做单位规范化。中转文件在函数返回前删除。
func buildOcctPreview(job PreviewJob) (*PreviewResult, error) {
	if job.FormatKey != "STEP" {
		// 3DM / IGES：先规范成中间 STEP（修复 + mm 单位 + AP214 结构），再三角化写 STL。
		stepPath := job.OutputPath + ".step.tmp"
		defer os.Remove(stepPath)
		var err error
		if job.FormatKey == "IGES" {
			err = OcctIgesToStep(job.InputPath, stepPath)
		} else {
			_, err = OpenNURBSThreeDMToStep(job.InputPath, stepPath)
		}
		if err != nil {
			return nil, err
		}
		triangles, err := OcctExportFromStep(stepPath, job.OutputPath, "STL")
		if err != nil {
			return nil, err
		}
		return stlPreviewResult(triangles)
	}
	// STEP / STP：直读通道。
	triangles, err := StepPreviewToSTL(job.InputPath, job.OutputPath)
	if err != nil {
		return nil, err
	}
	return stlPreviewResult(triangles)
}

// stlPreviewResult 组装三维预览结果；triangles == 0 说明模型没有可渲染的面。
func stlPreviewResult(triangles int) (*PreviewResult, error) {
	if triangles == 0 {
		return nil, newError("E_STEP_EMPTY", "模型中没有可预览的三角面。", 400,
			"请确认文件中包含三维实体或曲面，而不是空白或仅注释数据。")
	}
	return &PreviewResult{Kind: "stl", Triangles: triangles, Engine: "OpenCascade (CGO 原生内核)"}, nil
}

// buildBridgePreview 用本机授权桥接引擎把商业 CAD 转为中间 STEP，再三角化为 STL 预览。
func buildBridgePreview(job PreviewJob, format Format) (*PreviewResult, error) {
	bridge := ResolveBridge()
	if !bridge.Configured {
		return nil, newError("E_VIEWER_DECODER_REQUIRED",
			fmt.Sprintf("「%s」没有可内置分发的开源解码器，当前%s，无法生成预览。", format.Label, bridge.Label),
			422, bridge.Hint)
	}
	stepPath := job.OutputPath + ".step.tmp"
	defer os.Remove(stepPath)
	stp, ok := OutputFormatForKey("STP")
	if !ok {
		return nil, newError("E_INTERNAL", "缺少 STEP 输出格式定义。", 500, "")
	}
	if err := RunBridgeConversion(job.InputPath, stepPath, format, job.Ext, stp); err != nil {
		return nil, err
	}
	triangles, err := OcctExportFromStep(stepPath, job.OutputPath, "STL")
	if err != nil {
		return nil, err
	}
	if triangles == 0 {
		return nil, newError("E_STEP_EMPTY", "桥接转换后的模型中没有可预览的三角面。", 400,
			"请确认源模型包含三维几何，或检查桥接引擎配置。")
	}
	return &PreviewResult{Kind: "stl", Triangles: triangles, Engine: bridge.Label}, nil
}

// RunDwgConverter 调用用户配置的外置 DWG 解码器（如 ODA File Converter 或 LibreDWG）
// 将 .dwg 转换为 .dxf。不能内置 GPLv3 的 LibreDWG 或禁止再分发的 ODA 二进制，
// 因此采用「用户自备、本机调用」的方式，与授权桥接引擎的边界一致。
//
// CX_DWG_CONVERTER_CMD 必须包含 {input} 与 {output} 占位符，例如：
//
//	CX_DWG_CONVERTER_CMD="C:\Program Files\ODA\ODAFileConverter.exe" {input} {output}
func RunDwgConverter(inputPath, outputPath string) error {
	template := strings.TrimSpace(os.Getenv("CX_DWG_CONVERTER_CMD"))
	if template == "" {
		return newError("E_VIEWER_DECODER_REQUIRED",
			"DWG 是二进制专有格式，无法内置合法开源解码器；当前未配置外部 DWG 转换器，无法生成预览。", 422,
			"请安装 ODA File Converter 或 LibreDWG，并设置 CX_DWG_CONVERTER_CMD（需含 {input} 与 {output} 占位符）；或先将 DWG 另存为 DXF 后查看。")
	}
	tokens, err := TokenizeCommand(template)
	if err != nil {
		return err
	}
	vars := map[string]string{"input": inputPath, "output": outputPath}
	hasIn, hasOut := false, false
	for i, token := range tokens {
		if strings.Contains(token, "{input}") {
			hasIn = true
		}
		if strings.Contains(token, "{output}") {
			hasOut = true
		}
		tokens[i] = bridgeVarRe.ReplaceAllStringFunc(token, func(match string) string {
			return vars[strings.Trim(match, "{}")]
		})
	}
	if !hasIn || !hasOut || len(tokens) < 2 {
		return newError("E_BRIDGE_CONFIG", "CX_DWG_CONVERTER_CMD 必须包含可执行程序，并同时包含 {input} 与 {output}。", 400,
			`示例：CX_DWG_CONVERTER_CMD="C:\Tools\dwg2dxf.exe" {input} {output}`)
	}
	cmd := exec.Command(tokens[0], tokens[1:]...)
	cmd.Dir = filepath.Dir(outputPath)
	var stderr, stdout strings.Builder
	cmd.Stderr = &stderr
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		hint := summarizeBridgeOutput(stderr.String())
		if hint == "" {
			hint = summarizeBridgeOutput(stdout.String())
		}
		if hint == "" {
			hint = "请检查 CX_DWG_CONVERTER_CMD 的命令与参数是否正确。"
		}
		return newError("E_DWG_CONVERT_FAILED", fmt.Sprintf("外部 DWG 解码器执行失败：%v", err), 500, hint)
	}
	if stat, err := os.Stat(outputPath); err != nil || stat.Size() < 16 {
		return newError("E_DWG_CONVERT_FAILED", "外部 DWG 解码器没有生成有效的 DXF 文件。", 500,
			"请确认命令输出为 DXF 格式且路径可写。")
	}
	return nil
}

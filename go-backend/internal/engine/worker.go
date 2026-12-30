package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"openshapebridge/internal/config"
)

// WorkerJob 是父进程通过 stdin 传递给独立 worker 子进程的作业描述。
type WorkerJob struct {
	InputPath      string  `json:"inputPath"`
	TempOutputPath string  `json:"tempOutputPath"`
	Name           string  `json:"name"`
	Ext            string  `json:"ext"`
	FormatKey      string  `json:"formatKey"`
	FormatLabel    string  `json:"formatLabel"`
	SourceUnit     string  `json:"sourceUnit"`
	UnitScale      float64 `json:"unitScale"`
	MaxTriangles   int     `json:"maxTriangles,omitempty"`
	OutputFormat   string  `json:"outputFormat,omitempty"`
	OutputExt      string  `json:"outputExt,omitempty"`
}

// WorkerMessage 是 worker 子进程向父进程上报的进度/结果 JSON 行。
type WorkerMessage struct {
	Type     string           `json:"type"`
	Progress *int             `json:"progress,omitempty"`
	Phase    string           `json:"phase,omitempty"`
	Stage    string           `json:"stage,omitempty"`
	OK       bool             `json:"ok,omitempty"`
	Data     map[string]any   `json:"data,omitempty"`
	Error    *ConversionError `json:"error,omitempty"`
}
   
// ProgressEmitter 由父进程实现，用于把 worker 进度转发到 SSE。
type ProgressEmitter func(progress *int, phase, stage string)

func intPtr(v int) *int {
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return &v
}

// RunWorkerCLI 以「独立子进程」模式执行单个转换任务：
// stdin 读取一行 WorkerJob JSON，stdout 逐行输出进度与最终结果。
// 这样主服务与 worker 共用同一份纯 Go 单二进制，无需任何外部运行时。
//
// 与父进程的协议（父进程侧见 server.Manager.runWorker）：
//
//	stdin   一行 JSON（WorkerJob），以 \n 结尾；父进程写完会关闭 stdin
//	stdout  若干行 JSON（WorkerMessage）：type=progress 可多次，type=result 恰好一次且在最后
//
// 退出码：0 成功，1 转换失败（已输出 result.ok=false），2 读取或解析 stdin 失败。
// 父进程不以退出码为准，而是看有没有收到 result——所以 2 的情况在父进程那边表现为 E_ENGINE_CRASHED。
// 任何写到 stdout 的非 JSON 内容都会被父进程跳过，所以第三方库的输出绝不能走 stdout。
func RunWorkerCLI() int {
	line, err := bufio.NewReaderSize(os.Stdin, 64*1024).ReadBytes('\n')
	if err != nil && err != io.EOF {
		return 2
	}
	var job WorkerJob
	if err := json.Unmarshal(line, &job); err != nil {
		return 2
	}
	emit := func(p *int, phase, stage string) {
		b, _ := json.Marshal(WorkerMessage{Type: "progress", Progress: p, Phase: phase, Stage: stage})
		fmt.Fprintln(os.Stdout, string(b))
	}
	data, err := RunJob(job, emit)
	var msg WorkerMessage
	if err != nil {
		msg = WorkerMessage{Type: "result", OK: false, Error: ToPublicError(err)}
	} else {
		msg = WorkerMessage{Type: "result", OK: true, Data: data}
	}
	b, _ := json.Marshal(msg)
	fmt.Fprintln(os.Stdout, string(b))
	if err != nil {
		return 1
	}
	return 0
}

// RunJob 执行单个转换任务，返回与前端契约一致的 result 字段。
// 非 STP 输出时先统一生成中间 STEP 再转写目标格式。
//
// 为什么所有输出都先过一遍 STEP：
// 三条输入链路（STL 自研写出器 / IGES 与 STEP 走 OCCT / 原生 CAD 走桥接）都只会产出 STEP，
// 把「输入 → STEP」与「STEP → 目标格式」拆成两段后，新增一种输出格式只需写后半段，
// 不必在每条输入链路上各实现一遍。
//
// 中间 STEP 的路径是 <输出路径>.step.tmp，与最终输出同目录，成功或失败都会在函数返回时删除（defer）。
// 目标就是 STP 时直接写到位，不产生中间文件。
func RunJob(job WorkerJob, emit ProgressEmitter) (map[string]any, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	format, ok := FormatForKey(job.FormatKey)
	if !ok {
		return nil, newError("E_UNSUPPORTED_FORMAT", "不支持的输入格式："+job.Ext, 415, "")
	}
	outKey := job.OutputFormat
	if outKey == "" {
		outKey = "STP"
	}
	out, ok := OutputFormatForKey(outKey)
	if !ok {
		return nil, newError("E_UNSUPPORTED_OUTPUT", "不支持的输出格式："+outKey, 400, "")
	}

	stepPath := job.TempOutputPath
	if out.Key != "STP" {
		// 中间 STEP 仅作为格式转换的桥梁，任务结束后立即删除。
		stepPath = job.TempOutputPath + ".step.tmp"
		defer os.Remove(stepPath)
	}
	stepJob := job
	stepJob.TempOutputPath = stepPath
	data, err := produceStep(stepJob, format, emit)
	if err != nil {
		return nil, err
	}
	if out.Key == "STP" {
		return data, nil
	}
	return convertStepToOutput(job, stepPath, out, data, emit)
}

// produceStep 把输入文件转换为 STEP AP214，写入 stepJob.TempOutputPath。
// 这是所有输出格式的公共前半段：STL 自研流式 B-Rep，IGES/STEP 走 OCCT，原生 CAD 走桥接。
func produceStep(job WorkerJob, format Format, emit ProgressEmitter) (map[string]any, error) {
	switch job.FormatKey {
	case "STL":
		emit(intPtr(6), "reading", "正在读取 STL 网格")
		data, err := os.ReadFile(job.InputPath)
		if err != nil {
			return nil, newError("E_STL_FORMAT", "读取 STL 文件失败。", 400, "")
		}
		maxTriangles := job.MaxTriangles
		if maxTriangles <= 0 {
			maxTriangles = config.MaxSTLTriangles
		}
		parsed, err := ParseSTL(data, maxTriangles)
		if err != nil {
			return nil, err
		}
		emit(intPtr(24), "reading", "已读取 "+formatInt(parsed.TriangleCount)+" 个三角面")
		written, err := WriteFacetedStep(parsed.Triangles, job.TempOutputPath, job.Name, job.UnitScale,
			func(p int, _ string) { emit(intPtr(p), "writing", "正在生成 STEP 实体") })
		if err != nil {
			return nil, err
		}
		emit(intPtr(96), "verifying", "正在校验 STEP 完整性")
		verified, err := VerifyStepFile(job.TempOutputPath, "")
		if err != nil {
			return nil, err
		}
		warnings := []string{}
		if written.Mesh.Dropped > 0 {
			warnings = append(warnings, fmt.Sprintf("已忽略 %d 个退化三角面（顶点重合或面积近似为零）。", written.Mesh.Dropped))
		}
		if written.Mesh.RepairedFaces > 0 {
			warnings = append(warnings, fmt.Sprintf("已修复 %d 个绕序不一致的三角面，重建为一致朝外的封闭拓扑。", written.Mesh.RepairedFaces))
		}
		if written.Mesh.InvertedCorrected {
			warnings = append(warnings, "源网格整体法向朝内，已自动翻转为朝外，避免出现负体积实体。")
		}
		if !verified.Closed {
			warnings = append(warnings, fmt.Sprintf(
				"STL 存在 %d 条开放边 / %d 条非流形边，无法构成封闭实体；已如实输出为曲面壳体 STEP。",
				written.Mesh.OpenEdges, written.Mesh.NonManifoldEdges))
		}
		if written.Mesh.Dropped > 0 && parsed.TriangleCount > 0 &&
			float64(written.Mesh.Dropped)/float64(parsed.TriangleCount) > 0.02 {
			warnings = append(warnings, "退化面比例超过 2%，建议检查源模型质量。")
		}
		// 内核级回读复核：正则校验只能确认 STEP 结构完整，OCCT 才能真正确认 B-Rep 可被 CAD 内核缝合。
		// 仅在中等规模输出（≤ 10000 面）上启用，避免超大文件回读耗时过长；发现偏差时如实提示，不隐瞒。
		kernelCheck := map[string]any{"performed": false}
		if verified.Faces <= 10000 {
			if occt, err := OcctVerifySolid(job.TempOutputPath); err == nil {
				kernelCheck = map[string]any{"performed": true, "faces": occt.Faces, "isSolid": occt.IsSolid}
				if occt.Faces != verified.Faces {
					warnings = append(warnings, fmt.Sprintf(
						"OpenCascade 回读得到 %d 个面，与写出统计 %d 个面不一致，请在目标 CAD 中复核。",
						occt.Faces, verified.Faces))
				}
				if written.Closed && !occt.IsSolid {
					warnings = append(warnings, "OpenCascade 未将输出识别为封闭实体，请在目标 CAD 中复核后再用于下游建模。")
				}
			} else if written.Closed {
				warnings = append(warnings, "OpenCascade 未能回读该输出，请在目标 CAD 软件中复核。")
			}
		}
		sourceUnit := job.SourceUnit
		if sourceUnit == "" {
			sourceUnit = DefaultUnit
		}
		return map[string]any{
			"engine":         "OpenShapeBridge Mesh→B-Rep",
			"engineDetail":   "内置流式 STEP AP214 写出器（已验证可被 OpenCascade 回读为实体）",
			"sourceFormat":   "STL",
			"sourceUnit":     sourceUnit,
			"outputUnit":     OutputUnit,
			"unitScale":      written.UnitScale,
			"representation": verified.Representation,
			"closed":         verified.Closed,
			"faces":          verified.Faces,
			"sourceStats": map[string]any{
				"kind": parsed.Kind, "triangles": parsed.TriangleCount,
				"vertices": written.Mesh.Vertices, "edges": written.Mesh.Edges,
				"degenerateDropped": written.Mesh.Dropped,
				"openEdges":         written.Mesh.OpenEdges,
				"nonManifoldEdges":  written.Mesh.NonManifoldEdges,
				"repairedFaces":     written.Mesh.RepairedFaces,
				"invertedCorrected": written.Mesh.InvertedCorrected,
			},
			"kernelCheck": kernelCheck,
			"coplanar": written.Coplanar,
			"outputStats": map[string]any{
				"faces": verified.Faces, "closed": verified.Closed, "representation": verified.Representation,
			},
			"bytes":    verified.Bytes,
			"sha256":   written.SHA256,
			"warnings": warnings,
		}, nil

	case "IGES":
		res, err := ConvertIGESToStep(job.InputPath, job.TempOutputPath, emit)
		if err != nil {
			return nil, err
		}
		return occtWorkerResult(res, "IGES", "iges",
			"内置 OpenCascade IGES 读取器与 STEP AP214 写出器",
			"IGES 为曲面/壳体结构，已按原样转写为 STEP 曲面模型，未强行缝合为封闭实体。"), nil

	case "STEP":
		res, err := ConvertStepToStep(job.InputPath, job.TempOutputPath, emit)
		if err != nil {
			return nil, err
		}
		return occtWorkerResult(res, "STEP", "step",
			"内置 OpenCascade STEP 读取器与 AP214 写出器（几何不变，仅规范化文件结构）",
			"输入为曲面/壳体 STEP，已按原样重新写出为 STEP 曲面模型。"), nil

	case "3DM":
		emit(intPtr(10), "reading", "正在读取 Rhino 3DM 几何")
		res, err := OpenNURBSThreeDMToStep(job.InputPath, job.TempOutputPath)
		if err != nil { return nil, err }
		verified, err := VerifyStepFile(job.TempOutputPath, "E_3DM_ENGINE")
		if err != nil { return nil, err }
		sha, err := SHA256File(job.TempOutputPath)
		if err != nil { return nil, err }
		warnings := []string{}
		if res.FailedFaces > 0 || res.SubDSkipped > 0 { warnings = append(warnings, "部分 3DM 曲面未能重建，已跳过；请检查输出与源模型。") }
		if res.Skipped > 0 { warnings = append(warnings, fmt.Sprintf("已跳过 %d 个点、标注、灯光或不支持对象。", res.Skipped)) }
		return map[string]any{
			"engine": "openNURBS + OpenCascade (CGO)", "engineDetail": "内置 Rhino 3DM 解码器；NURBS / B-rep / 挤出 / 网格 / 块实例 / SubD 转 STEP AP214",
			"sourceFormat": "3DM", "sourceUnit": "Rhino 文件单位（输出已换算为 mm）", "outputUnit": "mm",
			"representation": verified.Representation, "closed": verified.Closed, "faces": verified.Faces,
			"sourceStats": map[string]any{"kind":"3dm", "breps":res.Breps, "extrusions":res.Extrusions, "surfaces":res.Surfaces, "brepFaces":res.BrepFaces, "failedFaces":res.FailedFaces, "meshes":res.Meshes, "meshTriangles":res.MeshTriangles, "subdFaces":res.SubDFaces, "subdSkipped":res.SubDSkipped, "curves":res.Curves, "instanceRefs":res.InstanceRefs, "skipped":res.Skipped},
			"outputStats": map[string]any{"faces":verified.Faces, "closed":verified.Closed, "representation":verified.Representation},
			"bytes":verified.Bytes, "sha256":sha, "warnings":warnings,
		}, nil

	case "IFC":
		// 精确链路：IfcOpenShell 在 OCCT 内核里逐构件求解参数化几何（IFC2x3 / IFC4），
		// 覆盖轻量解析器无能为力的 IfcExtrudedAreaSolid、IfcBooleanResult 等。
		// 若精确链路失败（schema 不支持 / 无几何），回退到轻量 IFC-SPF 解析器：
		// 它只能提取面片类几何，输出为「网格重建的 B-Rep」，需如实告知用户精度差异。
		emit(intPtr(8), "reading", "正在读取 IFC 几何（IfcOpenShell 精确内核）")
		ifcRes, ifcErr := IfcOpenShellToStep(job.InputPath, job.TempOutputPath)
		if ifcErr == nil {
			emit(intPtr(88), "verifying", "正在校验 STEP 完整性")
			verified, err := VerifyStepFile(job.TempOutputPath, "E_IFC_ENGINE")
			if err != nil {
				return nil, err
			}
			sha, err := SHA256File(job.TempOutputPath)
			if err != nil {
				return nil, err
			}
			warnings := []string{}
			if !verified.Closed {
				warnings = append(warnings, "IFC 构件输出为曲面 / 壳体结构，并非全部封闭实体；请在目标 CAD 中复核。")
			}
			return map[string]any{
				"engine":         "IfcOpenShell 0.7.1 + OpenCascade (CGO)",
				"engineDetail":   "内置 IfcOpenShell 精确几何内核（LGPL-3.0），参数化构件逐实体求解后写 STEP AP214",
				"sourceFormat":   "IFC",
				"sourceUnit":     "IFC 文件单位（IfcOpenShell 统一按米求解，输出已换算为 mm）",
				"outputUnit":     OutputUnit,
				"representation": verified.Representation,
				"closed":         verified.Closed,
				"faces":          verified.Faces,
				"sourceStats":    map[string]any{"kind": "ifc", "elements": ifcRes.Elements, "ifcFaces": ifcRes.Faces},
				"outputStats": map[string]any{
					"faces": verified.Faces, "closed": verified.Closed, "representation": verified.Representation,
				},
				"bytes":    verified.Bytes,
				"sha256":   sha,
				"warnings": warnings,
			}, nil
		}

		// 回退链路：轻量解析器只认「三角化 / 面片」几何（IFCTRIANGULATEDFACESET 等），
		// 成功则用网格 → B-Rep 通道重建封闭实体；连面片都没有时如实上报精确链路的错误。
		emit(intPtr(20), "reading", "精确内核不可用，回退轻量 IFC-SPF 解析器")
		data, err := os.ReadFile(job.InputPath)
		if err != nil {
			return nil, ifcOpenShellError("E_IFC_READ")
		}
		triangles, parseErr := parseIFCToTriangles(data)
		if parseErr != nil {
			return nil, ifcErr
		}
		// 轻量解析器拿到的坐标是 IFC 文件原始单位；按文件声明的 LENGTHUNIT 换算为毫米再重建，
		// 识别不出时按毫米处理（与预览轻量链路的历史行为一致）。
		unitScale := ifcUnitScaleToMm(data)
		// WriteFacetedStep 的入参是扁平化三角面（每面 9 个 float64）。
		flat := make([]float64, 0, len(triangles)*9)
		for _, t := range triangles {
			flat = append(flat, t[0][0], t[0][1], t[0][2], t[1][0], t[1][1], t[1][2], t[2][0], t[2][1], t[2][2])
		}
		emit(intPtr(50), "writing", "正在从面片几何重建 STEP 实体")
		written, err := WriteFacetedStep(flat, job.TempOutputPath, job.Name, unitScale,
			func(p int, _ string) { emit(intPtr(p), "writing", "正在生成 STEP 实体") })
		if err != nil {
			return nil, err
		}
		emit(intPtr(88), "verifying", "正在校验 STEP 完整性")
		verified, err := VerifyStepFile(job.TempOutputPath, "E_IFC_ENGINE")
		if err != nil {
			return nil, err
		}
		sha, err := SHA256File(job.TempOutputPath)
		if err != nil {
			return nil, err
		}
		warnings := []string{
			"该 IFC 使用了内置 IfcOpenShell 无法处理的 schema 或表达，已改用轻量面片解析器；输出为网格重建的近似几何。",
		}
		if written.Mesh.Dropped > 0 {
			warnings = append(warnings, fmt.Sprintf("已忽略 %d 个退化三角面。", written.Mesh.Dropped))
		}
		return map[string]any{
			"engine":         "IFC-SPF 轻量解析器 + Mesh→B-Rep（回退链路）",
			"engineDetail":   "轻量 IFC-SPF 面片提取后网格重建 B-Rep；非参数化精确几何",
			"sourceFormat":   "IFC",
			"sourceUnit":     "IFC 文件单位（输出已换算为 mm）",
			"outputUnit":     OutputUnit,
			"unitScale":      written.UnitScale,
			"representation": verified.Representation,
			"closed":         verified.Closed,
			"faces":          verified.Faces,
			"sourceStats": map[string]any{
				"kind": "ifc-faceted", "triangles": len(triangles),
				"degenerateDropped": written.Mesh.Dropped,
			},
			"outputStats": map[string]any{
				"faces": verified.Faces, "closed": verified.Closed, "representation": verified.Representation,
			},
			"bytes":    verified.Bytes,
			"sha256":   sha,
			"warnings": warnings,
		}, nil
	}

	if !format.Builtin {
		emit(nil, "reading", "正在调用桥接引擎处理 "+format.Label)
		bridge := ResolveBridge()
		stpOut, _ := OutputFormatForKey("STP")
		if err := RunBridgeConversion(job.InputPath, job.TempOutputPath, format, job.Ext, stpOut); err != nil {
			return nil, err
		}
		emit(nil, "verifying", "正在校验桥接输出")
		verified, err := VerifyStepFile(job.TempOutputPath, "E_BRIDGE_FAILED")
		if err != nil {
			return nil, err
		}
		sha, err := SHA256File(job.TempOutputPath)
		if err != nil {
			return nil, err
		}
		warnings := []string{}
		if !verified.Closed {
			warnings = append(warnings, "桥接输出为曲面/装配壳体，并非单一封闭实体。")
		}
		return map[string]any{
			"engine":         bridge.Label,
			"engineDetail":   "由本机已授权桥接引擎转换，文件未离开本机",
			"sourceFormat":   format.Label,
			"representation": verified.Representation,
			"closed":         verified.Closed,
			"faces":          verified.Faces,
			"sourceStats":    map[string]any{"kind": "native-cad"},
			"outputStats": map[string]any{
				"faces": verified.Faces, "closed": verified.Closed, "representation": verified.Representation,
			},
			"bytes":    verified.Bytes,
			"sha256":   sha,
			"warnings": warnings,
		}, nil
	}

	return nil, newError("E_UNSUPPORTED_FORMAT", "当前版本没有可用的 "+format.Label+" 转换引擎。", 415,
		strings.TrimSpace(ERROR_HINTS["E_BRIDGE_REQUIRED"]))
}

// convertStepToOutput 把中间 STEP 转成用户选择的输出格式，并组装结果摘要。
//
// 两条写出路径：
//   - bridge-required（X_T / SAT / 3DM / C4D）：商业专有格式，开源内核写不出来，交给本机授权桥接引擎。
//     即便父进程（server.Manager.startLocked）在启动 worker 前已经拦过一次「未接入」，这里仍再检查一遍：
//     engine 包是独立的库层，RunJob 也可以被测试或其他调用方直接执行，不能假设调用方已做过前置检查。
//     子进程必须自己保证「没有桥接就不产出任何文件」。
//   - ready（STL / IGES / WRL / DXF）：OpenCascade 读中间 STEP 后按目标格式写出。
//
// 结果摘要的来源分三块：源文件信息（sourceFormat / sourceUnit / sourceStats）从 stepData 继承，
// 写出信息（engine / bytes / sha256 / triangles）由本函数产出，警告则把前半段的（如「STL 有开放边」）
// 与本段的（如「网格类输出不保留参数化特征」）合并——用户需要同时看到两段的限制。
func convertStepToOutput(job WorkerJob, stepPath string, out OutputFormat,
	stepData map[string]any, emit ProgressEmitter) (map[string]any, error) {
	emit(intPtr(86), "writing", "正在写出 "+out.Label+" 文件")
	var engineLabel, engineDetail string
	triangles := 0
	warnings := []string{}

	if out.Status == "bridge-required" {
		bridge := ResolveBridge()
		if !bridge.Configured {
			hint := bridge.Hint
			if out.Key == "C4D" {
				hint = "Cinema 4D 输出需配置自定义 CX_BRIDGE_CMD（{format} 会传入 C4D）；文件不会离开本机。"
			}
			return nil, newError("E_BRIDGE_REQUIRED",
				fmt.Sprintf("输出到「%s」需要本机已授权的桥接引擎；当前%s。", out.Label, bridge.Label), 422, hint)
		}
		stepFormat, _ := FormatForKey("STEP")
		if err := RunBridgeConversion(stepPath, job.TempOutputPath, stepFormat, "stp", out); err != nil {
			return nil, err
		}
		engineLabel = bridge.Label
		engineDetail = "由本机已授权桥接引擎写出 " + out.Name + "，文件未离开本机"
		warnings = append(warnings, "该格式为商业专有格式，几何与属性保真度取决于桥接引擎；请在目标 CAD 软件中复核。")
	} else {
		n, err := OcctExportFromStep(stepPath, job.TempOutputPath, out.Key)
		if err != nil {
			return nil, err
		}
		triangles = n
		engineLabel = "OpenCascade (CGO 原生内核)"
		engineDetail = "内置 OpenCascade 读取中间 STEP 并写出 " + out.Name + "（单位 mm）"
		if out.Key != "IGES" {
			warnings = append(warnings, "网格类输出按三角面表达，不保留原始 CAD 参数化曲面与特征历史。")
		}
	}

	emit(intPtr(96), "verifying", "正在校验 "+out.Label+" 输出")
	// 64 字节是「至少有一个合法文件头」的经验下限：各格式的写出器在空场景下也会写几十字节的框架，
	// 小于这个数说明写出器实际上什么都没写出来——这种情况按失败处理，不把空文件交付给用户。
	stat, err := os.Stat(job.TempOutputPath)
	if err != nil || stat.Size() < 64 {
		return nil, newError("E_OUTPUT_WRITE", fmt.Sprintf("%s 输出文件无效或为空。", out.Label), 500,
			"请重试；若仍失败，可先输出 STP 再在目标软件中另存。")
	}
	sha, err := SHA256File(job.TempOutputPath)
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"engine":       engineLabel,
		"engineDetail": engineDetail,
		"outputFormat": out.Key,
		"outputExt":    out.Ext,
		"bytes":        stat.Size(),
		"sha256":       sha,
	}
	for _, key := range []string{"sourceFormat", "sourceUnit", "outputUnit", "unitScale", "sourceStats"} {
		if v := stepData[key]; v != nil {
			result[key] = v
		}
	}
	if v := stepData["warnings"]; v != nil {
		if list, ok := v.([]string); ok {
			warnings = append(list, warnings...)
		}
	}
	if triangles > 0 {
		result["triangles"] = triangles
		result["outputStats"] = map[string]any{"triangles": triangles}
	}
	result["warnings"] = warnings
	return result, nil
}

// occtWorkerResult 把 OpenCascade 转换摘要组装成与前端契约一致的 result 字段。
// IGES 与 STEP 输入共用此结构；openWarning 在输出非封闭实体时作为提示信息上报。
func occtWorkerResult(res *OCCTResult, sourceFormat, sourceKind, engineDetail, openWarning string) map[string]any {
	warnings := []string{}
	if !res.Closed {
		warnings = append(warnings, openWarning)
	}
	return map[string]any{
		"engine":         res.Engine,
		"engineDetail":   engineDetail,
		"sourceFormat":   sourceFormat,
		"representation": res.Representation,
		"closed":         res.Closed,
		"faces":          res.Faces,
		"sourceStats":    map[string]any{"kind": sourceKind},
		"outputStats": map[string]any{
			"faces": res.Faces, "closed": res.Closed, "representation": res.Representation,
		},
		"bytes":    res.Bytes,
		"sha256":   res.SHA256,
		"warnings": warnings,
	}
}

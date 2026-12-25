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
}

// WorkerMessage 是 worker 子进程向父进程上报的进度/结果 JSON 行。
type WorkerMessage struct {
	Type     string         `json:"type"`
	Progress *int           `json:"progress,omitempty"`
	Phase    string         `json:"phase,omitempty"`
	Stage    string         `json:"stage,omitempty"`
	OK       bool           `json:"ok,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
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

// RunJob 执行单个转换任务，返回与 Node 版 worker.mjs 完全一致的 result 字段。
func RunJob(job WorkerJob, emit ProgressEmitter) (map[string]any, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	format, ok := FormatForKey(job.FormatKey)
	if !ok {
		return nil, newError("E_UNSUPPORTED_FORMAT", "不支持的输入格式："+job.Ext, 415, "")
	}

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
			warnings = append(warnings, fmt.Sprintf("已忽略 %d 个退化三角面（顶点重合或面积为零）。", written.Mesh.Dropped))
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
		sourceUnit := job.SourceUnit
		if sourceUnit == "" {
			sourceUnit = DefaultUnit
		}
		return map[string]any{
			"engine":       "OpenShapeBridge Mesh→B-Rep",
			"engineDetail": "内置流式 STEP AP214 写出器（已验证可被 OpenCascade 回读为实体）",
			"sourceFormat": "STL",
			"sourceUnit":   sourceUnit,
			"outputUnit":   OutputUnit,
			"unitScale":    written.UnitScale,
			"representation": verified.Representation,
			"closed":         verified.Closed,
			"faces":          verified.Faces,
			"sourceStats": map[string]any{
				"kind": parsed.Kind, "triangles": parsed.TriangleCount,
				"vertices": written.Mesh.Vertices, "edges": written.Mesh.Edges,
				"degenerateDropped": written.Mesh.Dropped,
				"openEdges":         written.Mesh.OpenEdges,
				"nonManifoldEdges":  written.Mesh.NonManifoldEdges,
			},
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
	}

	if !format.Builtin {
		emit(nil, "reading", "正在调用桥接引擎处理 "+format.Label)
		bridge := ResolveBridge()
		if err := RunBridgeConversion(job.InputPath, job.TempOutputPath, format, job.Ext); err != nil {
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

// occtWorkerResult 把 OpenCascade 转换摘要组装成与 Node 版一致的 result 字段。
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

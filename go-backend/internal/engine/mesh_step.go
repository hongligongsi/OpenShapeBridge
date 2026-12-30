package engine

// mesh_step.go 汇聚所有「三角网格 → STEP」路径的公共实现：
//   - STL：ParseSTL（Go 解析 ASCII / 二进制）
//   - OBJ / GLB / GLTF：OcctMeshToFacetedStep（OCCT DE 网格读取器提取三角面）
//   - PLY：ParsePLY（Go 解析 ASCII / 二进制 PLY）
// 三者最终都得到扁平三角面，交给同一份 WriteFacetedStep 写出 STEP AP214，
// 再共用这里统一的回读校验、告警与 OCCT 内核复核逻辑，保证各格式精度口径一致。

import (
	"fmt"
	"os"
	"strings"

	"openshapebridge/internal/config"
)

// facetedMaxTriangles 返回三角形面数上限：优先用任务级覆盖值，否则取全局配置。
func facetedMaxTriangles(job WorkerJob) int {
	if job.MaxTriangles > 0 {
		return job.MaxTriangles
	}
	return config.MaxSTLTriangles
}

// finishFacetedStep 是所有网格转 STEP 路径的公共收尾：
// 回读校验、告警收集、中等规模模型的 OCCT 内核复核，以及结果 map 组装。
func finishFacetedStep(job WorkerJob, written *StepWriteResult, sourceFormat, engineDetail, sourceUnit string,
	triangleCount int, sourceStats map[string]any, extraWarnings []string, emit ProgressEmitter) (map[string]any, error) {
	emit(intPtr(96), "verifying", "正在校验 STEP 完整性")
	verified, err := VerifyStepFile(job.TempOutputPath, "")
	if err != nil {
		return nil, err
	}
	warnings := append([]string{}, extraWarnings...)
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
			"%s 存在 %d 条开放边 / %d 条非流形边，无法构成封闭实体；已如实输出为曲面壳体 STEP。",
			sourceFormat, written.Mesh.OpenEdges, written.Mesh.NonManifoldEdges))
	}
	if written.Mesh.Dropped > 0 && triangleCount > 0 &&
		float64(written.Mesh.Dropped)/float64(triangleCount) > 0.02 {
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
	if sourceStats == nil {
		sourceStats = map[string]any{}
	}
	sourceStats["triangles"] = triangleCount
	sourceStats["vertices"] = written.Mesh.Vertices
	sourceStats["edges"] = written.Mesh.Edges
	sourceStats["degenerateDropped"] = written.Mesh.Dropped
	sourceStats["openEdges"] = written.Mesh.OpenEdges
	sourceStats["nonManifoldEdges"] = written.Mesh.NonManifoldEdges
	sourceStats["repairedFaces"] = written.Mesh.RepairedFaces
	sourceStats["invertedCorrected"] = written.Mesh.InvertedCorrected
	return map[string]any{
		"engine":         "OpenShapeBridge Mesh→B-Rep",
		"engineDetail":   engineDetail,
		"sourceFormat":   sourceFormat,
		"sourceUnit":     sourceUnit,
		"outputUnit":     OutputUnit,
		"unitScale":      written.UnitScale,
		"representation": verified.Representation,
		"closed":         verified.Closed,
		"faces":          verified.Faces,
		"sourceStats":    sourceStats,
		"kernelCheck":    kernelCheck,
		"coplanar":       written.Coplanar,
		"outputStats": map[string]any{
			"faces": verified.Faces, "closed": verified.Closed, "representation": verified.Representation,
		},
		"bytes":    verified.Bytes,
		"sha256":   written.SHA256,
		"warnings": warnings,
	}, nil
}

// produceSTLStep 是 STL 的专用前半段：读文件 → ParseSTL → 通用网格写出器，之后交给 finishFacetedStep。
func produceSTLStep(job WorkerJob, emit ProgressEmitter) (map[string]any, error) {
	emit(intPtr(6), "reading", "正在读取 STL 网格")
	data, err := os.ReadFile(job.InputPath)
	if err != nil {
		return nil, newError("E_STL_FORMAT", "读取 STL 文件失败。", 400, "")
	}
	parsed, err := ParseSTL(data, facetedMaxTriangles(job))
	if err != nil {
		return nil, err
	}
	emit(intPtr(24), "reading", "已读取 "+formatInt(parsed.TriangleCount)+" 个三角面")
	written, err := WriteFacetedStep(parsed.Triangles, job.TempOutputPath, job.Name, job.UnitScale,
		func(p int, _ string) { emit(intPtr(p), "writing", "正在生成 STEP 实体") })
	if err != nil {
		return nil, err
	}
	sourceUnit := job.SourceUnit
	if sourceUnit == "" {
		sourceUnit = DefaultUnit
	}
	return finishFacetedStep(job, written, "STL",
		"内置流式 STEP AP214 写出器（已验证可被 OpenCascade 回读为实体）",
		sourceUnit, parsed.TriangleCount,
		map[string]any{"kind": parsed.Kind}, nil, emit)
}

// produceMeshStep 处理 OBJ / PLY / GLB / GLTF：读取三角面后复用 STL 的 STEP 写出与校验链路。
// 单位口径：
//   - GLB / GLTF：glTF 2.0 规范规定线性距离单位为米，固定按 1m = 1000mm 换算后写出；
//   - OBJ / PLY：与 STL 相同——无内置单位，按 job.UnitScale（默认 1，即源坐标数值按毫米处理）。
func produceMeshStep(job WorkerJob, format Format, emit ProgressEmitter) (map[string]any, error) {
	maxTriangles := facetedMaxTriangles(job)
	var written *StepWriteResult
	var triangleCount int
	var sourceStats map[string]any
	var sourceUnit string
	var extraWarnings []string

	switch job.FormatKey {
	case "PLY":
		emit(intPtr(8), "reading", "正在读取 PLY 网格")
		data, err := os.ReadFile(job.InputPath)
		if err != nil {
			return nil, newError("E_PLY_FORMAT", "读取 PLY 文件失败。", 400, "")
		}
		parsed, err := ParsePLY(data, maxTriangles)
		if err != nil {
			return nil, err
		}
		triangleCount = parsed.TriangleCount
		sourceStats = map[string]any{"kind": "ply:" + parsed.Kind, "polygons": parsed.Faces}
		sourceUnit = job.SourceUnit
		if sourceUnit == "" {
			sourceUnit = DefaultUnit
		}
		emit(intPtr(24), "reading", "已读取 "+formatInt(parsed.TriangleCount)+" 个三角面")
		unitScale := job.UnitScale
		if unitScale <= 0 {
			unitScale = 1
		}
		written, err = WriteFacetedStep(parsed.Triangles, job.TempOutputPath, job.Name, unitScale,
			func(p int, _ string) { emit(intPtr(p), "writing", "正在生成 STEP 实体") })
		if err != nil {
			return nil, err
		}
	default: // OBJ / GLB / GLTF：OCCT DE 网格读取器
		emit(intPtr(8), "reading", "正在读取 "+format.Label+" 网格")
		unitScale := job.UnitScale
		if unitScale <= 0 {
			unitScale = 1
		}
		sourceUnit = job.SourceUnit
		if job.FormatKey == "GLB" || job.FormatKey == "GLTF" {
			// glTF 2.0 规范：线性距离单位为米 → 输出毫米
			unitScale = 1000
			sourceUnit = "米（glTF 2.0 规范，输出已换算为 mm）"
		} else if sourceUnit == "" {
			sourceUnit = DefaultUnit
		}
		res, err := OcctMeshToFacetedStep(job.InputPath, job.TempOutputPath, job.Name, job.FormatKey,
			unitScale, maxTriangles, emit)
		if err != nil {
			return nil, err
		}
		written = res.Written
		triangleCount = res.TriangleCount
		sourceStats = map[string]any{"kind": strings.ToLower(job.FormatKey), "parts": res.Parts}
		if job.FormatKey == "GLTF" {
			extraWarnings = append(extraWarnings,
				"glTF 的外链 .bin 缓冲不会随单文件上传；若转换缺失几何，请改用自包含的 GLB。")
		}
	}
	return finishFacetedStep(job, written, job.FormatKey,
		"内置 OCCT 网格读取器（DE 组件）与流式 STEP AP214 写出器",
		sourceUnit, triangleCount, sourceStats, extraWarnings, emit)
}

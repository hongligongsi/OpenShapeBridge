
// cnc.go 实现「CNC 制造分析」引擎（Go 语言）：
//   - 仅支持 STEP / STP 单零件模型（装配体直接拒绝，错误码 E_CNC_ASSEMBLY_UNSUPPORTED）；
//   - 通过 OCCT B-Rep 提取圆柱孔壁、平面凹棱尖角与包围盒，Go 侧按制造经验阈值检查：
//       尺寸（外形过小/超出常规行程）、孔位（微孔/小孔/斜孔/边距过小）、
//       尖角（平面凹棱 ≤120°）、深腔/深孔（深径比过大）；
//   - 输出问题列表（含位置、说明与修改建议）、统计摘要，并生成带问题着色的二进制网格
//     （沿用 OSBRISK1 格式：0=正常、1=中风险、2=高风险），供前端在模型上标出问题位置；
//   - 结果与报告由服务端持久化，在文件有效期内随时可查看。

package engine

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"openshapebridge/internal/config"
)

// CNC 制造分析阈值：按常见三轴加工中心与钻削经验设定，并随结果返回，界面/报告如实展示。
const (
	CNCEnvelopeMediumMM  = 600.0 // 任一外形尺寸超过此值：中风险（接近/超出小型加工中心行程）
	CNCEnvelopeHighMM    = 1000.0 // 任一外形尺寸超过此值：高风险（需大型设备或分序加工）
	CNCMinDimMediumMM    = 3.0   // 最小外形尺寸低于此值：中风险（装夹困难）
	CNCMinDimHighMM      = 1.0   // 最小外形尺寸低于此值：高风险（极难装夹/易变形）
	CNCSmallHoleMediumMM = 2.0   // 孔径小于此值：中风险（小孔易断钻头）
	CNCSmallHoleHighMM   = 1.0   // 孔径小于此值：高风险（微孔需特种工艺）
	CNCDeepRatioMedium   = 3.0   // 深径比大于此值：中风险（深孔/深腔排屑偏难）
	CNCDeepRatioHigh     = 5.0   // 深径比大于此值：高风险（排屑与刚性风险大）
	CNCEdgeMarginMedium  = 1.0   // 孔壁到外形边界的材料余量小于此值：中风险（易破边）
	CNCEdgeMarginHigh    = 0.5   // 余量小于此值：高风险
	CNCSharpHighDeg      = 90.5  // 凹棱法向夹角 ≤ 此值（约 90° 内直角）：高风险
	CNCSharpMediumDeg    = 120.0 // 凹棱法向夹角 ≤ 此值：中风险（立铣刀无法清根）
	CNCSharpMinLengthMM  = 1.0   // 短于此长度的尖角边忽略
	CNCSharpMarkRadiusMM = 1.5   // 尖角着色标记半径（mm）

	maxCNCIssues      = 200
	maxCNCHoleIssues  = 120
	maxCNCSharpIssues = 150
)

// CNCThresholds 是本次分析使用的阈值快照（随结果返回，便于界面与报告如实展示）。
type CNCThresholds struct {
	EnvelopeMediumMM  float64 `json:"envelopeMediumMM"`
	EnvelopeHighMM    float64 `json:"envelopeHighMM"`
	MinDimMediumMM    float64 `json:"minDimMediumMM"`
	MinDimHighMM      float64 `json:"minDimHighMM"`
	SmallHoleMediumMM float64 `json:"smallHoleMediumMM"`
	SmallHoleHighMM   float64 `json:"smallHoleHighMM"`
	DeepRatioMedium   float64 `json:"deepRatioMedium"`
	DeepRatioHigh     float64 `json:"deepRatioHigh"`
	EdgeMarginMedium  float64 `json:"edgeMarginMediumMM"`
	EdgeMarginHigh    float64 `json:"edgeMarginHighMM"`
	SharpMediumDeg    float64 `json:"sharpMediumDeg"`
	SharpHighDeg      float64 `json:"sharpHighDeg"`
}

// CNCIssue 是一条加工风险问题：类型、严重级别、位置与修改建议。
type CNCIssue struct {
	ID            int        `json:"id"`
	Category      string     `json:"category"`      // size | hole | sharp_corner | deep_cavity
	CategoryLabel string     `json:"categoryLabel"` // 尺寸 | 孔位 | 尖角 | 深腔
	Severity      string     `json:"severity"`      // high | medium
	Title         string     `json:"title"`
	Detail        string     `json:"detail"`
	Location      [3]float64 `json:"location"`
	Suggestion    string     `json:"suggestion"`
}

// CNCCheckStat 是单项检查的统计（供界面卡片与报告表格展示）。
type CNCCheckStat struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Issues int    `json:"issues"`
	High   int    `json:"high"`
	Medium int    `json:"medium"`
}

// CNCSummary 是整体检测摘要。
type CNCSummary struct {
	BRepFaces       int            `json:"brepFaces"`
	BRepEdges       int            `json:"brepEdges"`
	Solids          int            `json:"solids"`
	Faces           int            `json:"faces"` // 着色网格三角面数
	Vertices        int            `json:"vertices"`
	Dimensions      [3]float64     `json:"dimensions"`
	BBoxMin         [3]float64     `json:"bboxMin"`
	BBoxMax         [3]float64     `json:"bboxMax"`
	VolumeMM3       float64        `json:"volumeMM3"`
	HoleCount       int            `json:"holeCount"`
	SharpCornerCount int           `json:"sharpCornerCount"`
	HighRiskCount   int            `json:"highRiskCount"`
	MediumRiskCount int            `json:"mediumRiskCount"`
	OverallRisk     string         `json:"overallRisk"` // low | medium | high
	Score           int            `json:"score"`       // 可加工性评分 0–100
	Checks          []CNCCheckStat `json:"checks"`
}

// CNCResult 是 CNC 制造分析任务的完整结果（worker → 服务端 → 前端 / 报告）。
type CNCResult struct {
	SourceFormat string        `json:"sourceFormat"`
	Thresholds   CNCThresholds `json:"thresholds"`
	Summary      CNCSummary    `json:"summary"`
	Issues       []CNCIssue    `json:"issues"`
	Warnings     []string      `json:"warnings,omitempty"`
}

// cncHoleMark 是用于给三角面着色的孔特征几何（分组并合并同轴同径圆柱面之后）。
type cncHoleMark struct {
	Center     [3]float64
	Dir        [3]float64
	Radius     float64
	HalfHeight float64
	Level      uint8
}

// cncSharpMark 是用于给三角面着色的尖角边线段。
type cncSharpMark struct {
	P0    [3]float64
	P1    [3]float64
	Level uint8
}

// cncHoleGroup 是同轴同径圆柱面聚合后的一处孔。
type cncHoleGroup struct {
	Dir    [3]float64
	Origin [3]float64
	Radius float64
	TMin   float64
	TMax   float64
}

// RunCNCAnalysisJob 执行一次 CNC 制造分析（--worker 子进程，Operation = "cnc-analysis"）。
// 会把问题着色网格写到 <OutputDir>/cncmesh.bin，并返回结果 map。
func RunCNCAnalysisJob(job WorkerJob, emit ProgressEmitter) (map[string]any, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	if strings.TrimSpace(job.InputPath) == "" || strings.TrimSpace(job.OutputDir) == "" {
		return nil, newError("E_BAD_REQUEST", "缺少 CNC 制造分析所需的输入或输出路径。", 400, "")
	}
	if err := os.MkdirAll(job.OutputDir, 0o755); err != nil {
		return nil, newError("E_CNC_OUTPUT", "无法创建分析输出目录，请检查磁盘空间与权限。", 500, "")
	}
	if job.FormatKey != "STEP" {
		return nil, newError("E_UNSUPPORTED_FORMAT",
			fmt.Sprintf("CNC 制造分析暂不支持 %s 格式。", job.FormatKey), 415,
			"请上传 STEP / STP 单零件实体文件；STL / OBJ / 3MF 等网格格式请先转换为 STEP 实体。")
	}
	maxTriangles := job.MaxTriangles
	if maxTriangles <= 0 {
		maxTriangles = config.MaxSTLTriangles
	}

	// 1) 读取 STEP 的 B-Rep 特征。
	emit(intPtr(6), "reading", "正在读取 STEP 实体与加工特征")
	features, err := ExtractStepCNCFeatures(job.InputPath)
	if err != nil {
		return nil, err
	}
	if features.IsAssembly {
		return nil, newError("E_CNC_ASSEMBLY_UNSUPPORTED",
			"CNC 制造分析暂不支持装配体格式的 STEP 文件。", 415,
			"请在 CAD 软件中只保留需要加工的单个零件（其余零件隐藏或删除），另存为 STEP 后再重新上传。")
	}

	// 2) 三角化模型，供问题位置着色与体积统计使用。
	emit(intPtr(18), "meshing", "正在三角化模型以标出问题位置")
	tmpSTL := filepath.Join(job.OutputDir, ".step-preview.stl")
	defer func() { _ = os.Remove(tmpSTL) }()
	if _, err := StepPreviewToSTL(job.InputPath, tmpSTL); err != nil {
		return nil, err
	}
	stat, err := os.Stat(tmpSTL)
	if err != nil {
		return nil, newError("E_CNC_READ", "STEP 三角化结果读取失败。", 500, "")
	}
	if maxTriangles > 0 && stat.Size() > int64(maxTriangles)*50+84 {
		return nil, newError("E_MESH_TOO_DENSE",
			fmt.Sprintf("STEP 三角化后的面数超过本机分析上限 %s 面。", formatInt(maxTriangles)), 422,
			"请先在建模软件中简化模型或降低曲面细分后再分析；上限可通过 CX_MAX_STL_TRIANGLES 调整。")
	}
	data, err := os.ReadFile(tmpSTL)
	if err != nil {
		return nil, newError("E_CNC_READ", "无法读取 STEP 三角化结果。", 500, "")
	}
	parsed, err := ParseSTL(data, maxTriangles)
	if err != nil {
		return nil, err
	}
	emit(intPtr(36), "building", "正在重建网格拓扑")
	topo, err := BuildMeshTopology(parsed.Triangles)
	if err != nil {
		if ce, ok := err.(*ConversionError); ok && ce.Code == "E_STL_FORMAT" {
			return nil, newError("E_CNC_EMPTY", "模型中没有可分析的有效几何。", 400,
				"请确认 STEP 文件包含有效的三维零件实体后重试。")
		}
		return nil, err
	}
	faceCount := len(topo.Faces) / 3
	if faceCount == 0 {
		return nil, newError("E_CNC_EMPTY", "模型中没有可分析的有效几何。", 400, "")
	}

	// 3) 按制造规则检查并生成问题与着色数据。
	emit(intPtr(55), "analyzing", "正在检查尺寸、孔位、尖角与深腔")
	result, holeMarks, sharpMarks := analyzeCNCFeatures(features, job.FormatKey)
	// 补充网格统计与体积。
	result.Summary.Faces = faceCount
	result.Summary.Vertices = len(topo.Verts)
	if result.Summary.Solids == 0 {
		result.Warnings = append(result.Warnings,
			"模型不是封闭实体（可能为曲面/片体），尖角与深腔检查可能不准确，建议导出实体 STEP。")
	}
	if !topo.Closed {
		result.Warnings = append(result.Warnings,
			"三角化网格不是封闭流形，着色与位置标记仅供辅助参考，请以 CAD 实体为准。")
	}
	if topo.Closed {
		result.Summary.VolumeMM3 = math.Abs(signedVolume(topo))
	}

	// 4) 生成问题着色网格（OSBRISK1：0 正常 / 1 中风险 / 2 高风险）。
	emit(intPtr(78), "marking", "正在模型上标出问题位置")
	levels := make([]uint8, faceCount)
	for fi := 0; fi < faceCount; fi++ {
		v0 := topo.Verts[topo.Faces[fi*3]]
		v1 := topo.Verts[topo.Faces[fi*3+1]]
		v2 := topo.Verts[topo.Faces[fi*3+2]]
		cen := [3]float64{(v0[0] + v1[0] + v2[0]) / 3, (v0[1] + v1[1] + v2[1]) / 3, (v0[2] + v1[2] + v2[2]) / 3}
		lvl := uint8(0)
		for _, h := range holeMarks {
			if cncPointNearHole(cen, h) || cncPointNearHole(v0, h) || cncPointNearHole(v1, h) || cncPointNearHole(v2, h) {
				if h.Level > lvl {
					lvl = h.Level
				}
			}
		}
		for _, s := range sharpMarks {
			d := math.Min(
				distPointSegment3(cen, s.P0, s.P1),
				math.Min(distPointSegment3(v0, s.P0, s.P1),
					math.Min(distPointSegment3(v1, s.P0, s.P1), distPointSegment3(v2, s.P0, s.P1))))
			if d <= CNCSharpMarkRadiusMM && s.Level > lvl {
				lvl = s.Level
			}
		}
		levels[fi] = lvl
	}
	meshPath := filepath.Join(job.OutputDir, "cncmesh.bin")
	if err := writeRiskMesh(meshPath, topo, levels); err != nil {
		return nil, newError("E_CNC_OUTPUT", "写入问题着色网格失败，请检查磁盘空间。", 500, "")
	}

	emit(intPtr(96), "finalizing", "正在汇总检测结果")
	return map[string]any{
		"sourceFormat": result.SourceFormat,
		"thresholds":   result.Thresholds,
		"summary":      result.Summary,
		"issues":       result.Issues,
		"warnings":     result.Warnings,
	}, nil
}

// groupCNCHoles 把同轴、同半径的圆柱孔壁聚合成一处孔（处理被分割成多段的孔壁）。
func groupCNCHoles(cyls []CNCCylinder) []cncHoleGroup {
	groups := make([]cncHoleGroup, 0, len(cyls))
	const cosTol = 0.99985 // 约 1°
	for _, c := range cyls {
		if c.Radius <= 1e-6 || c.Height <= 0 {
			continue
		}
		dir := normalize3(c.Dir)
		// 统一方向符号，保证同轴反向的两个圆柱面能归入同一组。
		for k := 0; k < 3; k++ {
			if math.Abs(dir[k]) > 1e-9 {
				if dir[k] < 0 {
					dir = [3]float64{-dir[0], -dir[1], -dir[2]}
				}
				break
			}
		}
		matched := false
		for gi := range groups {
			g := &groups[gi]
			if math.Abs(dot3(dir, g.Dir)) < cosTol {
				continue
			}
			if math.Abs(c.Radius-g.Radius) > 0.05 {
				continue
			}
			w := sub3(c.Center, g.Origin)
			t := dot3(w, g.Dir)
			perp := sub3(w, [3]float64{g.Dir[0] * t, g.Dir[1] * t, g.Dir[2] * t})
			if math.Hypot(math.Hypot(perp[0], perp[1]), perp[2]) > 0.2 {
				continue
			}
			if t-c.Height/2 < g.TMin {
				g.TMin = t - c.Height/2
			}
			if t+c.Height/2 > g.TMax {
				g.TMax = t + c.Height/2
			}
			matched = true
			break
		}
		if !matched {
			groups = append(groups, cncHoleGroup{
				Dir:    dir,
				Origin: c.Center,
				Radius: c.Radius,
				TMin:   -c.Height / 2,
				TMax:   c.Height / 2,
			})
		}
	}
	return groups
}

// analyzeCNCFeatures 按尺寸 / 孔位 / 尖角 / 深腔四类规则产出问题列表与标记几何。
func analyzeCNCFeatures(features *StepCNCFeatures, sourceFormat string) (*CNCResult, []cncHoleMark, []cncSharpMark) {
	result := &CNCResult{
		SourceFormat: sourceFormat,
		Thresholds: CNCThresholds{
			EnvelopeMediumMM: CNCEnvelopeMediumMM, EnvelopeHighMM: CNCEnvelopeHighMM,
			MinDimMediumMM: CNCMinDimMediumMM, MinDimHighMM: CNCMinDimHighMM,
			SmallHoleMediumMM: CNCSmallHoleMediumMM, SmallHoleHighMM: CNCSmallHoleHighMM,
			DeepRatioMedium: CNCDeepRatioMedium, DeepRatioHigh: CNCDeepRatioHigh,
			EdgeMarginMedium: CNCEdgeMarginMedium, EdgeMarginHigh: CNCEdgeMarginHigh,
			SharpMediumDeg: CNCSharpMediumDeg, SharpHighDeg: CNCSharpHighDeg,
		},
		Issues: make([]CNCIssue, 0, 32),
	}
	summary := &result.Summary
	summary.BRepFaces = features.FaceCount
	summary.BRepEdges = features.EdgeCount
	summary.Solids = features.SolidCount
	for i := 0; i < 3; i++ {
		summary.BBoxMin[i] = features.Min[i]
		summary.BBoxMax[i] = features.Max[i]
		summary.Dimensions[i] = features.Max[i] - features.Min[i]
	}

	checkCounts := map[string][2]int{} // key -> [high, medium]
	checkOrder := []struct{ key, label string }{
		{"size", "尺寸"}, {"hole", "孔位"}, {"sharp_corner", "尖角"}, {"deep_cavity", "深腔"},
	}
	categoryLabel := map[string]string{
		"size": "尺寸", "hole": "孔位", "sharp_corner": "尖角", "deep_cavity": "深腔",
	}
	totalIssues := 0
	truncated := false
	appendIssue := func(category, severity, title, detail string, loc [3]float64, suggestion string) bool {
		if totalIssues >= maxCNCIssues {
			truncated = true
			return false
		}
		totalIssues++
		result.Issues = append(result.Issues, CNCIssue{
			ID:            totalIssues,
			Category:      category,
			CategoryLabel: categoryLabel[category],
			Severity:      severity,
			Title:         title,
			Detail:        detail,
			Location:      loc,
			Suggestion:    suggestion,
		})
		c := checkCounts[category]
		if severity == "high" {
			c[0]++
			summary.HighRiskCount++
		} else {
			c[1]++
			summary.MediumRiskCount++
		}
		checkCounts[category] = c
		return true
	}

	// ---------- 1) 尺寸检查 ----------
	bboxCenter := [3]float64{
		(features.Min[0] + features.Max[0]) / 2,
		(features.Min[1] + features.Max[1]) / 2,
		(features.Min[2] + features.Max[2]) / 2,
	}
	axisNames := [3]string{"X", "Y", "Z"}
	for i := 0; i < 3; i++ {
		d := summary.Dimensions[i]
		if d > CNCEnvelopeHighMM {
			appendIssue("size", "high",
				fmt.Sprintf("外形尺寸 %s 向 %.1f mm 超出常规加工行程", axisNames[i], d),
				fmt.Sprintf("该方向外形尺寸 %.1f mm 超过 %.0f mm，普通小型三轴加工中心无法一次装夹完成。", d, CNCEnvelopeHighMM),
				bboxCenter,
				"确认目标机床行程；必要时分序加工或改用大型设备，并在图纸注明允许的接刀/翻面基准。")
		} else if d > CNCEnvelopeMediumMM {
			appendIssue("size", "medium",
				fmt.Sprintf("外形尺寸 %s 向 %.1f mm 接近/超出小型加工中心行程", axisNames[i], d),
				fmt.Sprintf("该方向外形尺寸 %.1f mm 超过 %.0f mm，需确认机床工作台与行程是否满足。", d, CNCEnvelopeMediumMM),
				bboxCenter,
				"核对设备 X/Y/Z 行程与夹具空间；必要时缩小外形、调整装夹方向或分序加工。")
		}
	}
	minDim := math.Min(summary.Dimensions[0], math.Min(summary.Dimensions[1], summary.Dimensions[2]))
	if minDim < CNCMinDimHighMM {
		appendIssue("size", "high",
			fmt.Sprintf("零件最小外形尺寸仅 %.2f mm", minDim),
			fmt.Sprintf("最小外形尺寸 %.2f mm 小于 %.1f mm，装夹、对刀与刚性都难以保证。", minDim, CNCMinDimHighMM),
			bboxCenter,
			"评估是否可放大零件局部尺寸或增加工艺余量/夹持凸台，必要时改用精密微加工设备。")
	} else if minDim < CNCMinDimMediumMM {
		appendIssue("size", "medium",
			fmt.Sprintf("零件最小外形尺寸偏小（%.2f mm）", minDim),
			fmt.Sprintf("最小外形尺寸 %.2f mm 小于 %.1f mm，装夹与薄向变形风险偏高。", minDim, CNCMinDimMediumMM),
			bboxCenter,
			"建议增加工艺夹持余量或使用专用软爪/真空吸盘装夹，并控制切削参数减小变形。")
	}

	// ---------- 2) 孔位 / 深腔检查 ----------
	groups := groupCNCHoles(features.Cylinders)
	summary.HoleCount = len(groups)
	holeMarks := make([]cncHoleMark, 0, len(groups))
	holeIssueCount := 0
	cosAxis := 0.99985 // 约 1°
	for _, g := range groups {
		height := g.TMax - g.TMin
		if height < 0 {
			height = 0
		}
		diam := 2 * g.Radius
		ratio := 0.0
		if diam > 1e-9 {
			ratio = height / diam
		}
		center := [3]float64{
			g.Origin[0] + g.Dir[0]*(g.TMin+g.TMax)/2,
			g.Origin[1] + g.Dir[1]*(g.TMin+g.TMax)/2,
			g.Origin[2] + g.Dir[2]*(g.TMin+g.TMax)/2,
		}
		level := uint8(0)
		bump := func(l uint8) {
			if l > level {
				level = l
			}
		}
		canAppend := func() bool { return holeIssueCount < maxCNCHoleIssues && totalIssues < maxCNCIssues }

		// 微孔 / 小孔
		if diam < CNCSmallHoleHighMM {
			if canAppend() && appendIssue("hole", "high",
				fmt.Sprintf("微孔 Ø%.2f mm", diam),
				fmt.Sprintf("孔径 %.2f mm 小于 %.1f mm，常规钻头极易断刀，排屑困难。", diam, CNCSmallHoleHighMM),
				center,
				"建议将孔径放大到 ≥ 2 mm；若结构必须保留微孔，请改用激光钻孔、电火花或精密微钻并降低进给。") {
				holeIssueCount++
				bump(2)
			}
		} else if diam < CNCSmallHoleMediumMM {
			if canAppend() && appendIssue("hole", "medium",
				fmt.Sprintf("小孔 Ø%.2f mm", diam),
				fmt.Sprintf("孔径 %.2f mm 小于 %.1f mm，小直径钻头刚性弱、易偏斜与断刀。", diam, CNCSmallHoleMediumMM),
				center,
				"建议孔径放大到 ≥ 2 mm，或选用合适钻头、先打中心孔并降低进给与转速。") {
				holeIssueCount++
				bump(1)
			}
		}

		// 斜孔（轴线与 X/Y/Z 主方向不重合）
		maxAxis := 0.0
		axisIdx := 0
		for k := 0; k < 3; k++ {
			if math.Abs(g.Dir[k]) > maxAxis {
				maxAxis = math.Abs(g.Dir[k])
				axisIdx = k
			}
		}
		if maxAxis < cosAxis {
			angle := math.Acos(math.Max(-1, math.Min(1, maxAxis))) * 180 / math.Pi
			if canAppend() && appendIssue("hole", "medium",
				fmt.Sprintf("斜孔（轴线偏离主轴 %.1f°）", angle),
				fmt.Sprintf("孔轴线与最近的 X/Y/Z 主方向夹角 %.1f°，普通三轴机床无法直接钻削，需要五轴或专用夹具。", angle),
				center,
				"若结构允许，改为沿 X/Y/Z 方向的正交孔；否则安排五轴加工或设计斜孔夹具，并在图纸注明角度公差。") {
				holeIssueCount++
				bump(1)
			}
		}

		// 孔边距：孔壁到包围盒外表面的最小材料余量（仅正交孔有明确意义）。
		margin := math.Inf(1)
		for k := 0; k < 3; k++ {
			if k == axisIdx {
				continue
			}
			d1 := center[k] - features.Min[k]
			d2 := features.Max[k] - center[k]
			side := math.Min(d1, d2)
			if side-g.Radius < margin {
				margin = side - g.Radius
			}
		}
		if margin < math.Inf(1) && margin < CNCEdgeMarginHigh {
			if canAppend() && appendIssue("hole", "high",
				fmt.Sprintf("孔边距过小（壁厚余量 %.2f mm）", margin),
				fmt.Sprintf("孔壁到外形边界仅剩 %.2f mm 材料，小于 %.1f mm，钻孔时容易破边或让刀。", margin, CNCEdgeMarginHigh),
				center,
				"将孔位向零件内部移动或减小孔径，使孔壁到外形边至少保留 ≥ 1 mm（建议 1.5–2 倍孔径）的材料。") {
				holeIssueCount++
				bump(2)
			}
		} else if margin < math.Inf(1) && margin < CNCEdgeMarginMedium {
			if canAppend() && appendIssue("hole", "medium",
				fmt.Sprintf("孔边距偏小（壁厚余量 %.2f mm）", margin),
				fmt.Sprintf("孔壁到外形边界的材料余量 %.2f mm 小于 %.1f mm，存在破边与薄壁让刀风险。", margin, CNCEdgeMarginMedium),
				center,
				"建议增大孔位边距或减小孔径，保证孔边到外形边界有足够壁厚（推荐 ≥ 1.5–2 倍孔径）。") {
				holeIssueCount++
				bump(1)
			}
		}

		// 深腔 / 深孔（按深径比）
		if ratio > CNCDeepRatioHigh {
			if canAppend() && appendIssue("deep_cavity", "high",
				fmt.Sprintf("深腔/深孔（深径比 %.1f）", ratio),
				fmt.Sprintf("深度 %.1f mm、直径 %.2f mm，深径比 %.1f 超过 %.1f，排屑困难且刀具易偏摆、折断。", height, diam, ratio, CNCDeepRatioHigh),
				center,
				"建议减小深径比（增大孔径或降低深度）；必须加工时采用啄钻分段排屑、高压内冷，深腔选用长刃铣刀并分层下刀。") {
				holeIssueCount++
				bump(2)
			}
		} else if ratio > CNCDeepRatioMedium {
			if canAppend() && appendIssue("deep_cavity", "medium",
				fmt.Sprintf("深腔/深孔偏深（深径比 %.1f）", ratio),
				fmt.Sprintf("深度 %.1f mm、直径 %.2f mm，深径比 %.1f 超过 %.1f，需注意排屑与让刀。", height, diam, ratio, CNCDeepRatioMedium),
				center,
				"建议适当增大孔径或减小深度；加工时使用啄钻/分段进给并保证充分冷却与排屑。") {
				holeIssueCount++
				bump(1)
			}
		}

		if level > 0 {
			holeMarks = append(holeMarks, cncHoleMark{
				Center:     center,
				Dir:        g.Dir,
				Radius:     g.Radius,
				HalfHeight: height / 2,
				Level:      level,
			})
		}
	}

	// ---------- 3) 尖角检查（两相邻平面构成的凹棱） ----------
	sharpMarks := make([]cncSharpMark, 0, len(features.SharpCorners))
	if features.SolidCount > 0 {
		sharpIssueCount := 0
		for _, e := range features.SharpCorners {
			diff := sub3(e.P1, e.P0)
			length := math.Hypot(math.Hypot(diff[0], diff[1]), diff[2])
			if length < CNCSharpMinLengthMM {
				continue
			}
			if sharpIssueCount >= maxCNCSharpIssues || totalIssues >= maxCNCIssues {
				truncated = true
				break
			}
			sev := "medium"
			lvl := uint8(1)
			if e.AngleDeg <= CNCSharpHighDeg {
				sev = "high"
				lvl = 2
			}
			mid := [3]float64{(e.P0[0] + e.P1[0]) / 2, (e.P0[1] + e.P1[1]) / 2, (e.P0[2] + e.P1[2]) / 2}
			if !appendIssue("sharp_corner", sev,
				fmt.Sprintf("内尖角（法向夹角 %.0f°）", e.AngleDeg),
				fmt.Sprintf("相邻平面形成约 %.0f° 的尖锐内角（边长 %.1f mm），立铣刀会残留刀具半径圆角，无法清根。", e.AngleDeg, length),
				mid,
				"建议增加内圆角 R ≥ 刀具半径（例如 R3–R5），或在图纸注明清根工艺（电火花 / 成型刀）与允许的残留圆角。") {
				break
			}
			sharpIssueCount++
			summary.SharpCornerCount++
			sharpMarks = append(sharpMarks, cncSharpMark{P0: e.P0, P1: e.P1, Level: lvl})
		}
	}

	// ---------- 4) 汇总检查表、综合风险等级与评分 ----------
	summary.Checks = make([]CNCCheckStat, 0, len(checkOrder))
	for _, ck := range checkOrder {
		c := checkCounts[ck.key]
		summary.Checks = append(summary.Checks, CNCCheckStat{
			Key: ck.key, Label: ck.label, Issues: c[0] + c[1], High: c[0], Medium: c[1],
		})
	}
	switch {
	case summary.HighRiskCount > 0:
		summary.OverallRisk = "high"
	case summary.MediumRiskCount > 0:
		summary.OverallRisk = "medium"
	default:
		summary.OverallRisk = "low"
	}
	// 评分口径：每个高风险扣 8 分、每个中风险扣 3 分，最低 0 分、最高 100 分。
	score := 100 - summary.HighRiskCount*8 - summary.MediumRiskCount*3
	if score < 0 {
		score = 0
	}
	summary.Score = score
	if truncated {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("问题数量较多，仅列出前 %d 条；请优先处理高风险项并参考同类修改建议。", maxCNCIssues))
	}
	return result, holeMarks, sharpMarks
}

// cncPointNearHole 判断点是否落在孔壁圆柱面附近（用于把问题着色到孔壁三角面上）。
func cncPointNearHole(p [3]float64, h cncHoleMark) bool {
	rel := sub3(p, h.Center)
	axial := dot3(rel, h.Dir)
	if math.Abs(axial) > h.HalfHeight+0.8 {
		return false
	}
	radial := sub3(rel, [3]float64{h.Dir[0] * axial, h.Dir[1] * axial, h.Dir[2] * axial})
	dist := math.Hypot(math.Hypot(radial[0], radial[1]), radial[2])
	tol := math.Max(0.8, h.Radius*0.35)
	return dist <= h.Radius+tol
}

// distPointSegment3 返回点 p 到线段 ab 的最短距离。
func distPointSegment3(p, a, b [3]float64) float64 {
	ab := sub3(b, a)
	ap := sub3(p, a)
	den := dot3(ab, ab)
	t := 0.0
	if den > 1e-18 {
		t = dot3(ap, ab) / den
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}
	closest := [3]float64{a[0] + ab[0]*t, a[1] + ab[1]*t, a[2] + ab[2]*t}
	d := sub3(p, closest)
	return math.Hypot(math.Hypot(d[0], d[1]), d[2])
}

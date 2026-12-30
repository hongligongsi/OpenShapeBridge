// cnc.go 实现「CNC 制造分析」引擎（Go 语言）：
//   - 仅支持 STEP / STP 单零件模型（装配体直接拒绝，错误码 E_CNC_ASSEMBLY_UNSUPPORTED）；
//   - OCCT 侧只导出面级 B-Rep 事实（occt_bridge.cpp），cnc_rules.go 组合出孔、圆角、槽、
//     薄壁、螺纹、Logo、倒扣、内腔等特征；
//   - 本文件按 19 项制造检查规则产出问题列表（含位置、说明、启发式局限与修改建议）、
//     统计摘要，并生成带问题着色的二进制网格（OSBRISK1：0=正常、1=中风险、2=高风险）；
//   - 结果与报告由服务端持久化，在文件有效期内随时可查看。

package engine

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"openshapebridge/internal/config"
)

// CNC 制造分析阈值：按常见三轴加工中心与钻削/铣削经验设定，并随结果返回，界面/报告如实展示。
const (
	CNCEnvelopeMediumMM    = 600.0  // 任一外形尺寸超过此值：中风险（接近/超出小型加工中心行程）
	CNCEnvelopeHighMM      = 1000.0 // 任一外形尺寸超过此值：高风险（需大型设备或分序加工）
	CNCMinDimMediumMM      = 3.0    // 最小外形尺寸低于此值：中风险（装夹困难）
	CNCMinDimHighMM        = 1.0    // 最小外形尺寸低于此值：高风险（极难装夹/易变形）
	CNCSmallHoleMediumMM   = 2.0    // 孔径小于此值：中风险（小孔易断钻头）
	CNCSmallHoleHighMM     = 1.0    // 孔径小于此值：高风险（微孔需特种工艺）
	CNCDeepRatioMedium     = 3.0    // 孔深径比大于此值：中风险（深孔排屑偏难）
	CNCDeepRatioHigh       = 5.0    // 孔深径比大于此值：高风险（排屑与刚性风险大）
	CNCEdgeMarginMedium    = 1.0    // 孔壁到外形边界的材料余量小于此值：中风险（易破边）
	CNCEdgeMarginHigh      = 0.5    // 余量小于此值：高风险
	CNCSharpHighDeg        = 90.5   // 凹棱法向夹角 ≤ 此值（约 90° 内直角）：高风险
	CNCSharpMediumDeg      = 120.0  // 凹棱法向夹角 ≤ 此值：中风险（立铣刀无法清根）
	CNCSharpMinLengthMM    = 1.0    // 短于此长度的尖角边忽略
	CNCSharpMarkRadiusMM   = 1.5    // 尖角着色标记半径（mm）
	CNCFilletHighMM        = 1.5    // 内圆角 / 底部 R 小于此值：高风险（刀具半径受限、应力集中）
	CNCFilletMediumMM      = 3.0    // 内圆角 / 底部 R 小于此值：中风险
	CNCSlotWidthHighMM     = 1.5    // 槽宽小于此值：高风险（刀具刚性差）
	CNCSlotWidthMediumMM   = 3.0    // 槽宽小于此值：中风险
	CNCDeepSlotRatioMedium = 4.0    // 槽深宽比大于此值：中风险
	CNCDeepSlotRatioHigh   = 6.0    // 槽深宽比大于此值：高风险
	CNCThinWallHighMM      = 0.8    // 壁厚小于此值：高风险（切削振刀/变形）
	CNCThinWallMediumMM    = 1.5    // 壁厚小于此值：中风险
	CNCDuplicateMinCount   = 3      // 相同特征达到此数量时提示批量加工优化

	maxCNCIssues     = 300
	maxCNCPerCheck   = 45 // 单项检查最多输出的问题数，避免尖角/孔刷屏淹没其他类别
	maxCNCSharpTotal = 120
)

// CNCThresholds 是本次分析使用的阈值快照（随结果返回，便于界面与报告如实展示）。
type CNCThresholds struct {
	EnvelopeMediumMM    float64 `json:"envelopeMediumMM"`
	EnvelopeHighMM      float64 `json:"envelopeHighMM"`
	MinDimMediumMM      float64 `json:"minDimMediumMM"`
	MinDimHighMM        float64 `json:"minDimHighMM"`
	SmallHoleMediumMM   float64 `json:"smallHoleMediumMM"`
	SmallHoleHighMM     float64 `json:"smallHoleHighMM"`
	DeepRatioMedium     float64 `json:"deepRatioMedium"`
	DeepRatioHigh       float64 `json:"deepRatioHigh"`
	EdgeMarginMedium    float64 `json:"edgeMarginMediumMM"`
	EdgeMarginHigh      float64 `json:"edgeMarginHighMM"`
	SharpMediumDeg      float64 `json:"sharpMediumDeg"`
	SharpHighDeg        float64 `json:"sharpHighDeg"`
	FilletHighMM        float64 `json:"filletHighMM"`
	FilletMediumMM      float64 `json:"filletMediumMM"`
	SlotWidthHighMM     float64 `json:"slotWidthHighMM"`
	SlotWidthMediumMM   float64 `json:"slotWidthMediumMM"`
	DeepSlotRatioMedium float64 `json:"deepSlotRatioMedium"`
	DeepSlotRatioHigh   float64 `json:"deepSlotRatioHigh"`
	ThinWallHighMM      float64 `json:"thinWallHighMM"`
	ThinWallMediumMM    float64 `json:"thinWallMediumMM"`
	DuplicateMinCount   int     `json:"duplicateMinCount"`
}

// CNCIssue 是一条加工风险问题：类型、严重级别、位置与修改建议。
// Severity 取值为 high / medium / info（info 为提示性发现，不计入风险扣分）。
type CNCIssue struct {
	ID            int        `json:"id"`
	Category      string     `json:"category"`
	CategoryLabel string     `json:"categoryLabel"`
	Severity      string     `json:"severity"`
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
	Info   int    `json:"info"`
}

// CNCMeshStats 是 STEP 三角化生成的 STL 网格质量统计（对应「STL模型检测」）。
type CNCMeshStats struct {
	Triangles         int  `json:"triangles"`
	OpenEdges         int  `json:"openEdges"`
	NonManifoldEdges  int  `json:"nonManifoldEdges"`
	InconsistentEdges int  `json:"inconsistentEdges"`
	Dropped           int  `json:"dropped"`
	RepairedFaces     int  `json:"repairedFaces"`
	Closed            bool `json:"closed"`
}

// CNCSummary 是整体检测摘要。
type CNCSummary struct {
	BRepFaces         int            `json:"brepFaces"`
	BRepEdges         int            `json:"brepEdges"`
	Solids            int            `json:"solids"`
	Shells            int            `json:"shells"`
	Faces             int            `json:"faces"` // 着色网格三角面数
	Vertices          int            `json:"vertices"`
	Dimensions        [3]float64     `json:"dimensions"`
	BBoxMin           [3]float64     `json:"bboxMin"`
	BBoxMax           [3]float64     `json:"bboxMax"`
	VolumeMM3         float64        `json:"volumeMM3"`
	HoleCount         int            `json:"holeCount"`
	SharpCornerCount  int            `json:"sharpCornerCount"`
	ThroughSharpCount int            `json:"throughSharpCount"`
	BlindSharpCount   int            `json:"blindSharpCount"`
	FilletCount       int            `json:"filletCount"`
	SlotCount         int            `json:"slotCount"`
	ThreadCount       int            `json:"threadCount"`
	UndercutCount     int            `json:"undercutCount"`
	LogoCount         int            `json:"logoCount"`
	InternalVoidCount int            `json:"internalVoidCount"`
	DuplicateGroups   int            `json:"duplicateGroups"`
	HighRiskCount     int            `json:"highRiskCount"`
	MediumRiskCount   int            `json:"mediumRiskCount"`
	InfoCount         int            `json:"infoCount"`
	OverallRisk       string         `json:"overallRisk"` // low | medium | high
	Score             int            `json:"score"`       // 可加工性评分 0–100
	MeshStats         CNCMeshStats   `json:"meshStats"`
	Checks            []CNCCheckStat `json:"checks"`
}

// CNCResult 是 CNC 制造分析任务的完整结果（worker → 服务端 → 前端 / 报告）。
type CNCResult struct {
	SourceFormat string        `json:"sourceFormat"`
	Thresholds   CNCThresholds `json:"thresholds"`
	Summary      CNCSummary    `json:"summary"`
	Issues       []CNCIssue    `json:"issues"`
	Warnings     []string      `json:"warnings,omitempty"`
}

// cncCheckDef 定义 19 项检查的展示顺序、类别 key 与中文标签。
// key 一旦发布即视为稳定接口（前端统计卡片与 HTML 报告按 key 匹配说明文案）。
var cncCheckDefs = []struct{ Key, Label string }{
	{"size", "尺寸检测"},
	{"bottom_fillet", "底部R角检测"},
	{"deep_cavity", "深腔检测"},
	{"deep_slot", "深槽检测"},
	{"deep_hole", "深孔检测"},
	{"micro_hole", "微孔检测"},
	{"inner_fillet", "内圆角检测"},
	{"narrow_slot", "窄槽检测"},
	{"thin_wall", "薄壁检测"},
	{"through_sharp_edge", "通尖角边检测"},
	{"blind_sharp_edge", "盲尖角边检测"},
	{"undercut_hole", "倒扣孔特征检测"},
	{"slanted_hole", "斜孔检测"},
	{"logo", "Logo检测"},
	{"undercut_feature", "倒扣特征检测"},
	{"thread", "螺纹检测"},
	{"stl_mesh", "STL模型检测"},
	{"duplicate_feature", "检测相同特征"},
	{"internal_structure", "内部结构检测"},
}

var cncCategoryLabels = func() map[string]string {
	m := make(map[string]string, len(cncCheckDefs))
	for _, d := range cncCheckDefs {
		m[d.Key] = d.Label
	}
	return m
}()

// cncHoleMark / cncSharpMark / cncRegionMark 用于给三角面着色：
// 孔用圆柱邻域、尖角用线段邻域、其他特征用球形邻域。
type cncHoleMark struct {
	Center     [3]float64
	Dir        [3]float64
	Radius     float64
	HalfHeight float64
	Level      uint8
}

type cncSharpMark struct {
	P0    [3]float64
	P1    [3]float64
	Level uint8
}

type cncRegionMark struct {
	Center [3]float64
	Radius float64
	Level  uint8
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

	// 1) 读取 STEP 的 B-Rep 面级特征。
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

	// 2) 三角化模型，供问题位置着色、体积统计与「STL模型检测」使用。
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

	// 3) 执行 19 项制造规则检查并生成着色标记。
	emit(intPtr(55), "analyzing", "正在执行 19 项 CNC 可加工性检查")
	meshStats := CNCMeshStats{
		Triangles: faceCount, OpenEdges: topo.Stats.OpenEdges,
		NonManifoldEdges:  topo.Stats.NonManifoldEdges,
		InconsistentEdges: topo.Stats.InconsistentEdges,
		Dropped:           topo.Stats.Dropped, RepairedFaces: topo.Stats.RepairedFaces,
		Closed: topo.Closed,
	}
	result, holeMarks, sharpMarks, regionMarks := analyzeCNCFeatures(features, job.FormatKey, meshStats)
	result.Summary.Faces = faceCount
	result.Summary.Vertices = len(topo.Verts)
	if result.Summary.Solids == 0 {
		result.Warnings = append(result.Warnings,
			"模型不是封闭实体（可能为曲面/片体），尖角、圆角、深腔与倒扣检查可能不准确，建议导出实体 STEP。")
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
		for _, r := range regionMarks {
			if distPoint3(cen, r.Center) <= r.Radius && r.Level > lvl {
				lvl = r.Level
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

// cncAnalyzer 封装一次分析所需的特征、问题收集器与着色标记。
// 拆出结构体的原因：19 项检查共享特征推导结果与问题上限控制，
// 避免 fuzz 地传 10 个参数，也方便单元测试单独调用某项规则。
type cncAnalyzer struct {
	features  *StepCNCFeatures
	result    *CNCResult
	checks    map[string][3]int // key -> [high, medium, info]
	perCheck  map[string]int
	total     int
	sharp     int
	truncated bool

	holes     []cncHoleFeature
	fillets   []cncFilletFeature
	slots     []cncSlotFeature
	walls     []cncWallFeature
	threads   []cncRidgeFeature
	logos     []cncLogoFeature
	undercuts []cncUndercutFeature

	holeMarks   []cncHoleMark
	sharpMarks  []cncSharpMark
	regionMarks []cncRegionMark
}

// add 记录一条问题并同步风险统计；超过全局或单项上限时置 truncated 标记。
func (a *cncAnalyzer) add(category, severity, title, detail string, loc [3]float64, suggestion string) bool {
	if a.total >= maxCNCIssues || a.perCheck[category] >= maxCNCPerCheck {
		a.truncated = true
		return false
	}
	a.total++
	a.perCheck[category]++
	a.result.Issues = append(a.result.Issues, CNCIssue{
		ID: a.total, Category: category, CategoryLabel: cncCategoryLabels[category],
		Severity: severity, Title: title, Detail: detail, Location: loc, Suggestion: suggestion,
	})
	c := a.checks[category]
	switch severity {
	case "high":
		c[0]++
		a.result.Summary.HighRiskCount++
	case "medium":
		c[1]++
		a.result.Summary.MediumRiskCount++
	default:
		c[2]++
		a.result.Summary.InfoCount++
	}
	a.checks[category] = c
	return true
}

func (a *cncAnalyzer) bumpHole(h cncHoleFeature, level uint8) {
	for i := range a.holeMarks {
		m := &a.holeMarks[i]
		if distPoint3(m.Center, h.Center) < 0.3 && math.Abs(m.Radius-h.Radius) < 0.05 {
			if level > m.Level {
				m.Level = level
			}
			return
		}
	}
	a.holeMarks = append(a.holeMarks, cncHoleMark{
		Center: h.Center, Dir: h.Dir, Radius: h.Radius,
		HalfHeight: h.Height / 2, Level: level,
	})
}

func (a *cncAnalyzer) bumpRegion(center [3]float64, radius float64, level uint8) {
	a.regionMarks = append(a.regionMarks, cncRegionMark{Center: center, Radius: radius, Level: level})
}

// analyzeCNCFeatures 是 19 项检查的总入口。
func analyzeCNCFeatures(features *StepCNCFeatures, sourceFormat string, meshStats CNCMeshStats) (
	*CNCResult, []cncHoleMark, []cncSharpMark, []cncRegionMark) {
	result := &CNCResult{
		SourceFormat: sourceFormat,
		Thresholds: CNCThresholds{
			EnvelopeMediumMM: CNCEnvelopeMediumMM, EnvelopeHighMM: CNCEnvelopeHighMM,
			MinDimMediumMM: CNCMinDimMediumMM, MinDimHighMM: CNCMinDimHighMM,
			SmallHoleMediumMM: CNCSmallHoleMediumMM, SmallHoleHighMM: CNCSmallHoleHighMM,
			DeepRatioMedium: CNCDeepRatioMedium, DeepRatioHigh: CNCDeepRatioHigh,
			EdgeMarginMedium: CNCEdgeMarginMedium, EdgeMarginHigh: CNCEdgeMarginHigh,
			SharpMediumDeg: CNCSharpMediumDeg, SharpHighDeg: CNCSharpHighDeg,
			FilletHighMM: CNCFilletHighMM, FilletMediumMM: CNCFilletMediumMM,
			SlotWidthHighMM: CNCSlotWidthHighMM, SlotWidthMediumMM: CNCSlotWidthMediumMM,
			DeepSlotRatioMedium: CNCDeepSlotRatioMedium, DeepSlotRatioHigh: CNCDeepSlotRatioHigh,
			ThinWallHighMM: CNCThinWallHighMM, ThinWallMediumMM: CNCThinWallMediumMM,
			DuplicateMinCount: CNCDuplicateMinCount,
		},
		Issues: make([]CNCIssue, 0, 64),
	}
	sum := &result.Summary
	sum.BRepFaces, sum.BRepEdges, sum.Solids, sum.Shells = features.FaceCount, features.EdgeCount, features.SolidCount, features.ShellCount
	sum.MeshStats = meshStats
	for i := 0; i < 3; i++ {
		sum.BBoxMin[i], sum.BBoxMax[i] = features.Min[i], features.Max[i]
		sum.Dimensions[i] = features.Max[i] - features.Min[i]
	}
	a := &cncAnalyzer{
		features: features, result: result,
		checks:   make(map[string][3]int, len(cncCheckDefs)),
		perCheck: make(map[string]int, len(cncCheckDefs)),
	}
	// 推导共享特征（只算一次，19 项规则复用）。
	a.holes = deriveCNCHoles(features.Faces, features.Min, features.Max)
	a.fillets = deriveCNCFillets(features.Faces, features.Min[2])
	a.slots, a.walls = deriveCNCParallelFeatures(features.Faces)
	a.threads = deriveCNCThreads(features.Faces, a.holes)
	a.logos = deriveCNCLogos(features.Faces)
	a.undercuts = deriveCNCUndercuts(features.Faces)
	sum.HoleCount = len(a.holes)
	sum.FilletCount = len(a.fillets)
	sum.SlotCount = len(a.slots)
	sum.ThreadCount = len(a.threads)
	sum.LogoCount = len(a.logos)
	sum.UndercutCount = len(a.undercuts) + a.undercutHoleCount()
	sum.InternalVoidCount = len(features.Voids)

	a.checkSize()
	a.checkBottomFillets()
	a.checkDeepCavitiesAndSlots()
	a.checkHoles()
	a.checkFillets()
	a.checkThinWalls()
	a.checkSharpEdges()
	a.checkUndercutHoles()
	a.checkLogos()
	a.checkUndercutFeatures()
	a.checkThreads()
	a.checkMesh(meshStats)
	a.checkDuplicates()
	a.checkInternalStructure()

	// 汇总检查卡片（固定 19 项顺序，0 问题也展示「通过」）。
	sum.Checks = make([]CNCCheckStat, 0, len(cncCheckDefs))
	for _, d := range cncCheckDefs {
		c := a.checks[d.Key]
		sum.Checks = append(sum.Checks, CNCCheckStat{
			Key: d.Key, Label: d.Label, Issues: c[0] + c[1] + c[2], High: c[0], Medium: c[1], Info: c[2],
		})
	}
	switch {
	case sum.HighRiskCount > 0:
		sum.OverallRisk = "high"
	case sum.MediumRiskCount > 0:
		sum.OverallRisk = "medium"
	default:
		sum.OverallRisk = "low"
	}
	// 评分口径：每个高风险扣 8 分、每个中风险扣 3 分（info 提示不扣分），最低 0、最高 100。
	score := 100 - sum.HighRiskCount*8 - sum.MediumRiskCount*3
	if score < 0 {
		score = 0
	}
	sum.Score = score
	if a.truncated {
		result.Warnings = append(result.Warnings,
			"问题数量较多，单项或总数超过展示上限；请优先处理高风险项并参考同类修改建议。")
	}
	return result, a.holeMarks, a.sharpMarks, a.regionMarks
}

// checkSize：外形尺寸与最小装夹尺寸（原「尺寸检测」）。
func (a *cncAnalyzer) checkSize() {
	sum := &a.result.Summary
	bboxCenter := [3]float64{
		(a.features.Min[0] + a.features.Max[0]) / 2,
		(a.features.Min[1] + a.features.Max[1]) / 2,
		(a.features.Min[2] + a.features.Max[2]) / 2,
	}
	axisNames := [3]string{"X", "Y", "Z"}
	for i := 0; i < 3; i++ {
		d := sum.Dimensions[i]
		if d > CNCEnvelopeHighMM {
			a.add("size", "high",
				fmt.Sprintf("外形尺寸 %s 向 %.1f mm 超出常规加工行程", axisNames[i], d),
				fmt.Sprintf("该方向外形尺寸 %.1f mm 超过 %.0f mm，普通小型三轴加工中心无法一次装夹完成。", d, CNCEnvelopeHighMM),
				bboxCenter,
				"确认目标机床行程；必要时分序加工或改用大型设备，并在图纸注明允许的接刀/翻面基准。")
		} else if d > CNCEnvelopeMediumMM {
			a.add("size", "medium",
				fmt.Sprintf("外形尺寸 %s 向 %.1f mm 接近/超出小型加工中心行程", axisNames[i], d),
				fmt.Sprintf("该方向外形尺寸 %.1f mm 超过 %.0f mm，需确认机床工作台与行程是否满足。", d, CNCEnvelopeMediumMM),
				bboxCenter,
				"核对设备 X/Y/Z 行程与夹具空间；必要时缩小外形、调整装夹方向或分序加工。")
		}
	}
	minDim := math.Min(sum.Dimensions[0], math.Min(sum.Dimensions[1], sum.Dimensions[2]))
	if minDim < CNCMinDimHighMM {
		a.add("size", "high", fmt.Sprintf("零件最小外形尺寸仅 %.2f mm", minDim),
			fmt.Sprintf("最小外形尺寸 %.2f mm 小于 %.1f mm，装夹、对刀与刚性都难以保证。", minDim, CNCMinDimHighMM),
			bboxCenter, "评估是否可放大零件局部尺寸或增加工艺余量/夹持凸台，必要时改用精密微加工设备。")
	} else if minDim < CNCMinDimMediumMM {
		a.add("size", "medium", fmt.Sprintf("零件最小外形尺寸偏小（%.2f mm）", minDim),
			fmt.Sprintf("最小外形尺寸 %.2f mm 小于 %.1f mm，装夹与薄向变形风险偏高。", minDim, CNCMinDimMediumMM),
			bboxCenter, "建议增加工艺夹持余量或使用专用软爪/真空吸盘装夹，并控制切削参数减小变形。")
	}
}

// checkBottomFillets：底部 R 角过小（底面/槽底与侧壁过渡圆角）。
func (a *cncAnalyzer) checkBottomFillets() {
	for _, f := range a.fillets {
		if !f.IsBottom {
			continue
		}
		if f.Radius < CNCFilletHighMM {
			if a.add("bottom_fillet", "high", fmt.Sprintf("底部 R 角过小（R%.2f mm）", f.Radius),
				fmt.Sprintf("底面/腔底过渡圆角 R%.2f mm 小于 %.1f mm，立铣刀难以清根且根部应力集中明显。", f.Radius, CNCFilletHighMM),
				f.Center, fmt.Sprintf("建议将底部 R 角增大到 ≥ %.1f mm（尽量匹配刀具半径），或注明清根工艺；如为装配避让需确认刀具可达性。", CNCFilletMediumMM)) {
				a.bumpRegion(f.Center, f.Radius+2.0, 2)
			}
		} else if f.Radius < CNCFilletMediumMM {
			if a.add("bottom_fillet", "medium", fmt.Sprintf("底部 R 角偏小（R%.2f mm）", f.Radius),
				fmt.Sprintf("底部过渡圆角 R%.2f mm 小于 %.1f mm，需确认清根刀具半径与加工余量。", f.Radius, CNCFilletMediumMM),
				f.Center, fmt.Sprintf("建议底部 R 角 ≥ %.1f mm，或采用圆角铣刀/成型刀并适当降低进给。", CNCFilletMediumMM)) {
				a.bumpRegion(f.Center, f.Radius+2.0, 1)
			}
		}
	}
}

// checkDeepCavitiesAndSlots：深腔（近似方形凹腔）与深槽（细长槽）按深宽比检查。
func (a *cncAnalyzer) checkDeepCavitiesAndSlots() {
	for _, s := range a.slots {
		if s.Width <= 1e-6 {
			continue
		}
		ratio := s.Depth / s.Width
		isSlot := s.Length > 2.5*s.Width
		if isSlot {
			if ratio > CNCDeepSlotRatioHigh {
				if a.add("deep_slot", "high", fmt.Sprintf("深槽（深宽比 %.1f）", ratio),
					fmt.Sprintf("槽宽 %.2f mm、槽深 %.1f mm、长 %.1f mm，深宽比 %.1f 超过 %.1f，细长立铣刀极易振刀与折断。", s.Width, s.Depth, s.Length, ratio, CNCDeepSlotRatioHigh),
					s.Center, "加深槽宽、分层下刀并缩短悬伸；长深槽可考虑分侧铣或改用专项深槽刀具与高压冷却。") {
					a.bumpRegion(s.Center, math.Max(2.0, s.Width*1.5), 2)
				}
			} else if ratio > CNCDeepSlotRatioMedium {
				if a.add("deep_slot", "medium", fmt.Sprintf("深槽偏深（深宽比 %.1f）", ratio),
					fmt.Sprintf("槽宽 %.2f mm、槽深 %.1f mm，深宽比 %.1f 超过 %.1f，需注意排屑与让刀。", s.Width, s.Depth, ratio, CNCDeepSlotRatioMedium),
					s.Center, "建议分层铣削、控制每刀切深，并确认刀具悬伸与刚性足够。") {
					a.bumpRegion(s.Center, math.Max(2.0, s.Width*1.5), 1)
				}
			}
		} else if ratio > CNCDeepSlotRatioMedium {
			sev, limit, lvl := "medium", CNCDeepSlotRatioMedium, uint8(1)
			if ratio > CNCDeepSlotRatioHigh {
				sev, limit, lvl = "high", CNCDeepSlotRatioHigh, 2
			}
			if a.add("deep_cavity", sev, fmt.Sprintf("深腔（深宽比 %.1f）", ratio),
				fmt.Sprintf("腔宽 %.2f mm、腔深 %.1f mm，深宽比 %.1f 超过 %.1f，排屑困难且刀具刚性不足。", s.Width, s.Depth, ratio, limit),
				s.Center, "建议增大腔宽或减小深度；采用分层开粗、啄铣排屑与短悬伸刀具，必要时增加工艺排屑孔。") {
				a.bumpRegion(s.Center, math.Max(2.0, s.Width*1.2), lvl)
			}
		}
	}
}

// checkHoles：微孔 / 小孔、斜孔、深孔、孔边距（壁厚余量）。
func (a *cncAnalyzer) checkHoles() {
	for _, h := range a.holes {
		diam := 2 * h.Radius
		ratio := 0.0
		if diam > 1e-9 {
			ratio = h.Height / diam
		}
		level := uint8(0)
		bump := func(l uint8) {
			if l > level {
				level = l
			}
		}
		// 微孔 / 小孔
		if diam < CNCSmallHoleHighMM {
			if a.add("micro_hole", "high", fmt.Sprintf("微孔 Ø%.2f mm", diam),
				fmt.Sprintf("孔径 %.2f mm 小于 %.1f mm，常规钻头极易断刀，排屑困难。", diam, CNCSmallHoleHighMM),
				h.Center, "建议将孔径放大到 ≥ 2 mm；若结构必须保留微孔，请改用激光钻孔、电火花或精密微钻并降低进给。") {
				bump(2)
			}
		} else if diam < CNCSmallHoleMediumMM {
			if a.add("micro_hole", "medium", fmt.Sprintf("小孔 Ø%.2f mm", diam),
				fmt.Sprintf("孔径 %.2f mm 小于 %.1f mm，小直径钻头刚性弱、易偏斜与断刀。", diam, CNCSmallHoleMediumMM),
				h.Center, "建议孔径放大到 ≥ 2 mm，或选用合适钻头、先打中心孔并降低进给与转速。") {
				bump(1)
			}
		}
		// 主轴偏离 → 斜孔
		maxAxis, axisIdx := 0.0, 0
		for k := 0; k < 3; k++ {
			if math.Abs(h.Dir[k]) > maxAxis {
				maxAxis, axisIdx = math.Abs(h.Dir[k]), k
			}
		}
		if maxAxis < 0.99985 {
			angle := math.Acos(math.Max(-1, math.Min(1, maxAxis))) * 180 / math.Pi
			if a.add("slanted_hole", "medium", fmt.Sprintf("斜孔（轴线偏离主轴 %.1f°）", angle),
				fmt.Sprintf("孔轴线与最近的 X/Y/Z 主方向夹角 %.1f°，普通三轴机床无法直接钻削，需要五轴或专用夹具。", angle),
				h.Center, "若结构允许，改为沿 X/Y/Z 方向的正交孔；否则安排五轴加工或设计斜孔夹具，并在图纸注明角度公差。") {
				bump(1)
			}
		}
		// 孔边距：孔壁到包围盒外表面的最小材料余量（仅正交孔有明确意义）。
		margin := math.Inf(1)
		for k := 0; k < 3; k++ {
			if k == axisIdx {
				continue
			}
			side := math.Min(h.Center[k]-a.features.Min[k], a.features.Max[k]-h.Center[k])
			if side-h.Radius < margin {
				margin = side - h.Radius
			}
		}
		if margin < CNCEdgeMarginHigh {
			if a.add("thin_wall", "high", fmt.Sprintf("孔边距过小（壁厚余量 %.2f mm）", margin),
				fmt.Sprintf("孔壁到外形边界仅剩 %.2f mm 材料，小于 %.1f mm，钻孔时容易破边或让刀。", margin, CNCEdgeMarginHigh),
				h.Center, "将孔位向零件内部移动或减小孔径，使孔壁到外形边至少保留 ≥ 1 mm（建议 1.5–2 倍孔径）的材料。") {
				bump(2)
			}
		} else if margin < CNCEdgeMarginMedium {
			if a.add("thin_wall", "medium", fmt.Sprintf("孔边距偏小（壁厚余量 %.2f mm）", margin),
				fmt.Sprintf("孔壁到外形边界的材料余量 %.2f mm 小于 %.1f mm，存在破边与薄壁让刀风险。", margin, CNCEdgeMarginMedium),
				h.Center, "建议增大孔位边距或减小孔径，保证孔边到外形边界有足够壁厚（推荐 ≥ 1.5–2 倍孔径）。") {
				bump(1)
			}
		}
		// 深孔：按孔深 / 孔径比
		if ratio > CNCDeepRatioHigh {
			if a.add("deep_hole", "high", fmt.Sprintf("深孔（深径比 %.1f）", ratio),
				fmt.Sprintf("孔深 %.1f mm、直径 %.2f mm，深径比 %.1f 超过 %.1f，排屑困难且钻头易偏摆、折断。", h.Height, diam, ratio, CNCDeepRatioHigh),
				h.Center, "建议减小深径比（增大孔径或降低孔深）；必须加工时采用啄钻分段排屑、高压内冷与刚性好的刀柄。") {
				bump(2)
			}
		} else if ratio > CNCDeepRatioMedium {
			if a.add("deep_hole", "medium", fmt.Sprintf("深孔偏深（深径比 %.1f）", ratio),
				fmt.Sprintf("孔深 %.1f mm、直径 %.2f mm，深径比 %.1f 超过 %.1f，需注意排屑与让刀。", h.Height, diam, ratio, CNCDeepRatioMedium),
				h.Center, "建议适当增大孔径或减小深度；加工时使用啄钻/分段进给并保证充分冷却与排屑。") {
				bump(1)
			}
		}
		if level > 0 {
			a.bumpHole(h, level)
		}
	}
}

// checkFillets：内圆角与窄槽（非底部圆角按内圆角半径检查）。
func (a *cncAnalyzer) checkFillets() {
	for _, f := range a.fillets {
		if f.IsBottom {
			continue // 已在底部R角检测中报告
		}
		if f.Radius < CNCFilletHighMM {
			if a.add("inner_fillet", "high", fmt.Sprintf("内圆角过小（R%.2f mm）", f.Radius),
				fmt.Sprintf("内壁过渡圆角 R%.2f mm 小于 %.1f mm，常规立铣刀无法一次清根。", f.Radius, CNCFilletHighMM),
				f.Center, "建议内圆角 R ≥ 刀具半径（通常 R3–R5），或注明电火花 / 成型刀清根工艺。") {
				a.bumpRegion(f.Center, f.Radius+2.0, 2)
			}
		} else if f.Radius < CNCFilletMediumMM {
			if a.add("inner_fillet", "medium", fmt.Sprintf("内圆角偏小（R%.2f mm）", f.Radius),
				fmt.Sprintf("内圆角 R%.2f mm 小于 %.1f mm，需要较小直径刀具清根，刚性偏弱。", f.Radius, CNCFilletMediumMM),
				f.Center, "建议增大内圆角或选用短刃小径圆角刀，分层清根并控制切削负载。") {
				a.bumpRegion(f.Center, f.Radius+2.0, 1)
			}
		}
	}
	for _, s := range a.slots {
		if s.Width < CNCSlotWidthHighMM {
			if a.add("narrow_slot", "high", fmt.Sprintf("窄槽（宽 %.2f mm）", s.Width),
				fmt.Sprintf("槽宽 %.2f mm 小于 %.1f mm，只能用很小直径铣刀，排屑与刚性都很差。", s.Width, CNCSlotWidthHighMM),
				s.Center, "建议槽宽放大到 ≥ 3 mm（至少 2–3 倍刀具直径）；必须保留时采用线切割、激光或专用微铣工艺。") {
				a.bumpRegion(s.Center, math.Max(2.0, s.Width*1.5), 2)
			}
		} else if s.Width < CNCSlotWidthMediumMM {
			if a.add("narrow_slot", "medium", fmt.Sprintf("窄槽偏窄（宽 %.2f mm）", s.Width),
				fmt.Sprintf("槽宽 %.2f mm 小于 %.1f mm，需选小径刀具并限制切深。", s.Width, CNCSlotWidthMediumMM),
				s.Center, "建议槽宽 ≥ 3 mm，或采用小径短刃铣刀分层加工、充分冷却排屑。") {
				a.bumpRegion(s.Center, math.Max(2.0, s.Width*1.5), 1)
			}
		}
	}
}

// checkThinWalls：平行相对面之间的薄壁与同心薄壁圆筒。
func (a *cncAnalyzer) checkThinWalls() {
	for _, w := range a.walls {
		if w.Thickness < CNCThinWallHighMM {
			if a.add("thin_wall", "high", fmt.Sprintf("薄壁（厚 %.2f mm）", w.Thickness),
				fmt.Sprintf("相对表面间距仅 %.2f mm，小于 %.1f mm，精加工时极易振刀、让刀或烧刀。", w.Thickness, CNCThinWallHighMM),
				w.Center, "建议加厚至 ≥ 1.5 mm，或增加支撑/工艺筋、采用低切削力参数与真空/软爪辅助装夹。") {
				a.bumpRegion(w.Center, 2.0, 2)
			}
		} else if w.Thickness < CNCThinWallMediumMM {
			if a.add("thin_wall", "medium", fmt.Sprintf("薄壁偏薄（厚 %.2f mm）", w.Thickness),
				fmt.Sprintf("壁厚 %.2f mm 小于 %.1f mm，需控制铣削力与装夹变形。", w.Thickness, CNCThinWallMediumMM),
				w.Center, "建议适当加厚；加工时采用顺铣、小切深与分层对称去料，避免一侧集中受力。") {
				a.bumpRegion(w.Center, 2.0, 1)
			}
		}
	}
}

// checkSharpEdges：通尖角边（两竖直凹棱）与盲尖角边（含水平底面的凹棱）。
func (a *cncAnalyzer) checkSharpEdges() {
	if a.features.SolidCount <= 0 {
		return
	}
	for _, e := range a.features.SharpCorners {
		if a.sharp >= maxCNCSharpTotal {
			a.truncated = true
			break
		}
		diff := sub3(e.P1, e.P0)
		length := math.Hypot(math.Hypot(diff[0], diff[1]), diff[2])
		if length < CNCSharpMinLengthMM {
			continue
		}
		cat := "blind_sharp_edge"
		label := "盲尖角边"
		limit := CNCSharpHighDeg + 10 // 盲角底部清根更困难，略收紧高风险线
		if e.Through {
			cat, label, limit = "through_sharp_edge", "通尖角边", CNCSharpHighDeg
		}
		sev, lvl := "medium", uint8(1)
		if e.AngleDeg <= limit {
			sev, lvl = "high", 2
		}
		mid := [3]float64{(e.P0[0] + e.P1[0]) / 2, (e.P0[1] + e.P1[1]) / 2, (e.P0[2] + e.P1[2]) / 2}
		if a.add(cat, sev,
			fmt.Sprintf("%s（法向夹角 %.0f°）", label, e.AngleDeg),
			fmt.Sprintf("%s长 %.1f mm、法向夹角约 %.0f°，立铣刀会残留刀具半径圆角，无法清根。", label, length, e.AngleDeg),
			mid,
			"建议增加内圆角 R ≥ 刀具半径（例如 R3–R5），或在图纸注明清根工艺（电火花 / 成型刀）与允许的残留圆角。") {
			a.sharp++
			if e.Through {
				a.result.Summary.ThroughSharpCount++
			} else {
				a.result.Summary.BlindSharpCount++
			}
			a.result.Summary.SharpCornerCount++
			a.sharpMarks = append(a.sharpMarks, cncSharpMark{P0: e.P0, P1: e.P1, Level: lvl})
		}
	}
}

func (a *cncAnalyzer) undercutHoleCount() int {
	n := 0
	for _, h := range a.holes {
		if h.Buried || h.Undercut {
			n++
		}
	}
	return n
}

// checkUndercutHoles：埋入式 / 局部扩径的倒扣孔特征（三轴刀具无法直接从端面加工）。
func (a *cncAnalyzer) checkUndercutHoles() {
	for _, h := range a.holes {
		why := ""
		if h.Undercut {
			why = "同轴存在局部扩径（阶梯孔/内凹槽），钻头与铰刀无法从孔口一次成形"
		} else if h.Buried {
			why = "孔沿轴向两端均不通向零件外表面，属于埋入孔或仅侧向开口的内腔"
		}
		if why == "" {
			continue
		}
		diam := 2 * h.Radius
		if a.add("undercut_hole", "high",
			fmt.Sprintf("倒扣孔特征（Ø%.2f mm）", diam),
			fmt.Sprintf("%s（孔径 %.2f mm、深度 %.1f mm），普通三轴钻削无法直接加工。", why, diam, h.Height),
			h.Center,
			"优先改为贯通/开口孔或拆分结构；必须保留时评估侧向加工、电火花、线切割或专用倒扣刀具，并在图纸标明加工方向。") {
			a.bumpHole(h, 2)
		}
	}
}

// checkLogos：疑似 Logo / 文字 / 雕刻区域（启发式识别，明确告知局限）。
func (a *cncAnalyzer) checkLogos() {
	for _, lg := range a.logos {
		if a.add("logo", "medium",
			fmt.Sprintf("疑似 Logo / 文字雕刻区域（%d 个曲面片）", lg.Patches),
			fmt.Sprintf("在表面发现面积约 %.1f mm²、深度 ≤ 1.2 mm 的浅小曲面/刻字特征，可能需雕刻或激光打标。【启发式识别，需人工复核】", lg.Area),
			lg.Center,
			"确认该区域是否为 Logo、铭文或装饰纹理；若是加工特征，请明确雕刻深度与最小笔划宽度，优先安排雕刻/激光工序。") {
			r := math.Max(2.0, math.Max(lg.Size[0], math.Max(lg.Size[1], lg.Size[2]))/2+1.0)
			a.bumpRegion(lg.Center, r, 1)
		}
	}
}

// checkUndercutFeatures：朝下凹面聚合的倒扣区域（按 +Z 退刀方向启发式判定）。
func (a *cncAnalyzer) checkUndercutFeatures() {
	for _, u := range a.undercuts {
		sev, lvl := "medium", uint8(1)
		if u.Faces >= 3 {
			sev, lvl = "high", 2
		}
		if a.add("undercut_feature", sev,
			fmt.Sprintf("倒扣特征（%d 个朝下凹面）", u.Faces),
			"检测到朝下的内凹面，相对 +Z 方向退刀存在干涉，三轴立铣刀无法直接下刀。【按 +Z 加工方向启发式识别，需人工复核】",
			u.Center,
			"调整零件装夹方向使该面朝上，或拆分为可加工组件；无法调整时采用五轴摆角、侧铣或电火花加工。") {
			a.bumpRegion(u.Center, math.Max(2.5, math.Max(u.Size[0], math.Max(u.Size[1], u.Size[2]))), lvl)
		}
	}
}

// checkThreads：疑似螺纹（启发式识别，明确告知 STEP 近似表达的局限）。
func (a *cncAnalyzer) checkThreads() {
	for _, t := range a.threads {
		if a.add("thread", "medium",
			fmt.Sprintf("疑似螺纹特征（Ø%.1f mm，约 %d 牙）", t.Diameter, t.Ridges),
			fmt.Sprintf("在孔壁附近检测到约 %d 处等间距（约 %.2f mm）牙型曲面，疑似内螺纹。【启发式识别；STEP 常将螺纹简化为近似曲面，牙型与规格需人工复核】", t.Ridges, t.Pitch),
			t.Center,
			"确认螺纹标准与公称规格（如 M6×1.0），安排攻丝/铣螺纹工序；如前序已简化建模，请勿直接按光滑孔加工。") {
			a.bumpRegion(t.Center, t.Diameter/2+2.0, 1)
		}
	}
}

// checkMesh：「STL模型检测」——检查 STEP 三角化生成的 STL 网格质量。
// 注意：这里检查的是中间 STL 网格，不开放 STL 文件上传；B-Rep 精度仍以 STEP 实体为准。
func (a *cncAnalyzer) checkMesh(m CNCMeshStats) {
	defects := m.OpenEdges + m.NonManifoldEdges + m.InconsistentEdges
	if defects > 0 {
		sev := "medium"
		if defects > 20 {
			sev = "high"
		}
		a.add("stl_mesh", sev, fmt.Sprintf("STL 网格缺陷（开放边 %d / 非流形边 %d）", m.OpenEdges, m.NonManifoldEdges),
			fmt.Sprintf("STEP 三角化后的 %s 面 STL 网格存在 %d 条开放边、%d 条非流形边、%d 条方向不一致边，可能影响着色定位与下游网格用途。【STL 中间网格检测，不代表原始 B-Rep 精度】",
				formatInt(m.Triangles), m.OpenEdges, m.NonManifoldEdges, m.InconsistentEdges),
			[3]float64{(a.features.Min[0] + a.features.Max[0]) / 2, (a.features.Min[1] + a.features.Max[1]) / 2, (a.features.Min[2] + a.features.Max[2]) / 2},
			"优先检查 STEP 实体是否为封闭有效体；若仅用于下游网格处理，可在 CAD 中重新导出或修复网格后重试。")
		// 网格级缺陷没有单一几何位置，不强行大面积着色（避免误导用户）。
	} else if m.Dropped > 0 || m.RepairedFaces > 0 {
		a.add("stl_mesh", "info", fmt.Sprintf("STL 三角化提示（%d 个退化面已忽略）", m.Dropped),
			fmt.Sprintf("三角化时忽略 %d 个退化三角面、修正 %d 个面片朝向；网格已封闭流形。【STL 中间网格检测】", m.Dropped, m.RepairedFaces),
			[3]float64{(a.features.Min[0] + a.features.Max[0]) / 2, (a.features.Min[1] + a.features.Max[1]) / 2, (a.features.Min[2] + a.features.Max[2]) / 2},
			"通常无需处理；如退化面数量异常偏多，建议检查模型是否存在极细碎面。")
	}
}

// checkDuplicates：把相同孔 / 相同圆角 / 相同槽聚组，提示合并刀具与固定循环。
func (a *cncAnalyzer) checkDuplicates() {
	type group struct {
		key   string
		count int
		loc   [3]float64
		desc  string
	}
	groups := make(map[string]*group)
	addSample := func(key, desc string, loc [3]float64) {
		if g, ok := groups[key]; ok {
			g.count++
			return
		}
		groups[key] = &group{key: key, count: 1, loc: loc, desc: desc}
	}
	for _, h := range a.holes {
		if h.Dir[2] < 0 {
			h.Dir = [3]float64{-h.Dir[0], -h.Dir[1], -h.Dir[2]}
		}
		key := fmt.Sprintf("hole:%.2f:%.1f:%.2f:%.2f:%.2f", 2*h.Radius, h.Height, h.Dir[0], h.Dir[1], h.Dir[2])
		addSample(key, fmt.Sprintf("Ø%.2f mm、深 %.1f mm 的孔", 2*h.Radius, h.Height), h.Center)
	}
	for _, f := range a.fillets {
		key := fmt.Sprintf("fillet:%.2f:%t", f.Radius, f.IsBottom)
		addSample(key, fmt.Sprintf("R%.2f mm 的%s圆角", f.Radius, map[bool]string{true: "底部", false: "内"}[f.IsBottom]), f.Center)
	}
	for _, s := range a.slots {
		key := fmt.Sprintf("slot:%.2f:%.1f:%.1f", s.Width, s.Depth, s.Length)
		addSample(key, fmt.Sprintf("宽 %.2f mm、深 %.1f mm、长 %.1f mm 的槽", s.Width, s.Depth, s.Length), s.Center)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := groups[k]
		if g.count < CNCDuplicateMinCount {
			continue
		}
		a.result.Summary.DuplicateGroups++
		if a.add("duplicate_feature", "info",
			fmt.Sprintf("相同特征：%d 处%s", g.count, g.desc),
			fmt.Sprintf("检测到 %d 处几何参数一致的%s，可统一刀具与加工循环。", g.count, g.desc),
			g.loc,
			"建议使用同一把刀具与固定循环（G81/G83 等）批量加工，减少换刀与对刀次数；如为阵列特征可优先采用阵列刀路。") {
			a.bumpRegion(g.loc, 1.5, 1)
		}
	}
}

// checkInternalStructure：封闭内腔与多余壳结构（3D 网格采样，含分辨率局限说明）。
func (a *cncAnalyzer) checkInternalStructure() {
	for i, v := range a.features.Voids {
		a.add("internal_structure", "high",
			fmt.Sprintf("封闭内腔 #%d（约 %.1f × %.1f × %.1f mm）", i+1, v.Size[0], v.Size[1], v.Size[2]),
			fmt.Sprintf("实体内部检测到与外界不通的封闭空腔，估计尺寸 %.1f × %.1f × %.1f mm，常规切削刀具无法直接进入。【基于 14³ 网格采样估计，小腔可能漏检】",
				v.Size[0], v.Size[1], v.Size[2]),
			v.Center,
			"确认是否为铸造/3D 打印保留的内腔；如需切削成形，应改为开口结构或拆分后加工，必要时采用电火花/内窥加工。")
		a.bumpRegion(v.Center, math.Max(v.Size[0], math.Max(v.Size[1], v.Size[2]))/2+2.0, 2)
	}
	if len(a.features.Voids) == 0 && a.features.ShellCount > 1 {
		a.add("internal_structure", "info",
			fmt.Sprintf("检测到 %d 个壳结构", a.features.ShellCount),
			fmt.Sprintf("实体包含 %d 个壳，但 14³ 网格采样未发现明显封闭内腔，可能为小腔或开放嵌套壳。", a.features.ShellCount),
			[3]float64{(a.features.Min[0] + a.features.Max[0]) / 2, (a.features.Min[1] + a.features.Max[1]) / 2, (a.features.Min[2] + a.features.Max[2]) / 2},
			"如设计存在内部通道或腔体，请核对 STEP 是否导出为封闭实体并提高采样检查或人工复核。")
	}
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

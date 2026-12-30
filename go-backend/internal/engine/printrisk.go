package engine

// printrisk.go 实现「打印风险分析」引擎（Go 语言）：
//   - 支持 STEP / STP、STL、3MF、OBJ：STEP 先由 OCCT 三角化，3MF 用内置解析器，OBJ 用 OCCT DE 读取，STL 直接解析；
//   - 焊点后对每个三角面沿法向内侧发射一条射线，用 BVH 加速求最近交点，得到该面处的壁厚；
//   - 按壁厚分三档风险（高 <0.8 mm、中 0.8–1.6 mm、低 ≥1.6 mm；未测到壁厚的面按中风险提示）；
//   - 用「共享边 + 相对面命中」并查集合并薄壁面片，统计薄壁区域数量与每处壁厚数据；
//   - 输出带风险着色的二进制风险网格（OSBRISK1）与完整统计结果，供前端着色渲染与生成报告。

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"openshapebridge/internal/config"
)

// 风险阈值：按常见 0.4 mm 喷嘴 FDM 打印经验设定，并在结果中随阈值一起返回，界面/报告如实展示。
const (
	PrintRiskHighMM   = 0.8 // 低于此值：高风险（低于两倍喷嘴直径，难以成形）
	PrintRiskMediumMM = 1.6 // 低于此值（且 ≥ 高风险）：中风险（壁偏薄、强度不足）
)

// riskMeshMagic 是风险着色网格二进制格式的魔数；前端 ViewerStage 按此解析。
const riskMeshMagic = "OSBRISK1"

// PrintRiskThresholds 是本次分析使用的风险阈值（毫米）。
type PrintRiskThresholds struct {
	HighMM   float64 `json:"highMM"`
	MediumMM float64 `json:"mediumMM"`
}

// PrintRiskBin 是壁厚分布直方图的一个区间。
type PrintRiskBin struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// PrintRiskRegion 是一处薄壁区域（连通的薄壁面片簇，已把相对面配对合并）。
type PrintRiskRegion struct {
	ID       int        `json:"id"`
	Risk     string     `json:"risk"` // high | medium
	Faces    int        `json:"faces"`
	MinMM    float64    `json:"minMM"`
	AvgMM    float64    `json:"avgMM"`
	MaxMM    float64    `json:"maxMM"`
	AreaMM2  float64    `json:"areaMM2"`
	Center   [3]float64 `json:"center"`
}

// PrintRiskSummary 是整体检测摘要。
type PrintRiskSummary struct {
	Faces             int        `json:"faces"`
	Vertices          int        `json:"vertices"`
	DroppedFaces      int        `json:"droppedFaces"`
	Watertight        bool       `json:"watertight"`
	OpenEdges         int        `json:"openEdges"`
	NonManifoldEdges  int        `json:"nonManifoldEdges"`
	MeasuredFaces     int        `json:"measuredFaces"`
	UnmeasuredFaces   int        `json:"unmeasuredFaces"`
	HighFaces         int        `json:"highFaces"`
	MediumFaces       int        `json:"mediumFaces"` // 包含未测到壁厚按中风险标出的面
	LowFaces          int        `json:"lowFaces"`
	ThinWallCount     int        `json:"thinWallCount"`
	MinThicknessMM    float64    `json:"minThicknessMM"`
	AvgThicknessMM    float64    `json:"avgThicknessMM"`
	MedianThicknessMM float64    `json:"medianThicknessMM"`
	MaxThicknessMM    float64    `json:"maxThicknessMM"`
	ThinMinThicknessMM float64   `json:"thinMinThicknessMM"`
	ThinAvgThicknessMM float64   `json:"thinAvgThicknessMM"`
	SizeMM            [3]float64 `json:"sizeMM"`
	VolumeMM3         float64    `json:"volumeMM3"`
}

// PrintRiskResult 是打印风险分析任务的完整结果（worker → 服务端 → 前端 / 报告）。
type PrintRiskResult struct {
	SourceFormat string                   `json:"sourceFormat"`
	Thresholds   PrintRiskThresholds      `json:"thresholds"`
	Summary      PrintRiskSummary         `json:"summary"`
	Bins         []PrintRiskBin           `json:"bins"`
	Regions      []PrintRiskRegion        `json:"regions"`
	ThinWall     *PrintRiskThinWallResult `json:"thinWall,omitempty"`
	Warnings     []string                 `json:"warnings,omitempty"`
}

/* ------------------------------ 薄壁检测结果（可配置区间） ------------------------------ */
//
// 「薄壁检测结果」与上方 0.8 / 1.6 mm 的风险着色并存，拥有独立的可配置区间：
//   - 高风险面片 = 薄壁；默认区间 0~0.5 mm（#ff1200）、0.5~1.2 mm（#ff9529）、1.2 mm 以上（#a5a5a5）；
//   - 统计单位是 pcs（连通薄壁区域数），而非三角面片数；
//   - 面积阈值（默认 > 1 mm²）用于滤掉零碎网格噪点，只有面积大于该值的区域才计入对应区间。

const (
	PrintRiskDefaultAreaThresholdMM2 = 1.0
	PrintRiskThinBandHighMM          = 0.5
	PrintRiskThinBandMediumMM        = 1.2
	PrintRiskColorHigh               = "#ff1200"
	PrintRiskColorMedium             = "#ff9529"
	PrintRiskColorLow                = "#a5a5a5"
	thinWallDataMagic                = "OSBTHK01"
)

// PrintRiskThinBand 是「薄壁区间设置」中的一档壁厚区间与显示色值。
type PrintRiskThinBand struct {
	Key   string  `json:"key"`   // high | medium | low
	Label string  `json:"label"` // 展示用区间，如 "(0, 0.5)"、"(1.2, 以上)"
	MinMM float64 `json:"minMM"` // 下界（含）
	MaxMM float64 `json:"maxMM"` // 上界（不含）；0 表示无上限（仅 low 档）
	Color string  `json:"color"` // 十六进制色值
}

// PrintRiskThinWallSettings 是用户可保存的薄壁区间设置。
type PrintRiskThinWallSettings struct {
	AreaThresholdMM2 float64             `json:"areaThresholdMM2"`
	Bands            []PrintRiskThinBand `json:"bands"`
}

// PrintRiskThinWallResult 是「薄壁检测结果」汇总，数量单位均为 pcs（连通区域数）。
type PrintRiskThinWallResult struct {
	HasRisk        bool                      `json:"hasRisk"`
	Settings       PrintRiskThinWallSettings `json:"settings"`
	BandCounts     map[string]int            `json:"bandCounts"`    // high | medium | low 的区域数 pcs
	ThinWallCount  int                       `json:"thinWallCount"` // 高风险档薄壁区域数量 pcs
	MaxThicknessMM float64                   `json:"maxThicknessMM"`
	MinThicknessMM float64                   `json:"minThicknessMM"`
}

// DefaultPrintRiskThinWallSettings 返回默认的薄壁区间设置（与设置面板初值一致）。
func DefaultPrintRiskThinWallSettings() PrintRiskThinWallSettings {
	return PrintRiskThinWallSettings{
		AreaThresholdMM2: PrintRiskDefaultAreaThresholdMM2,
		Bands: []PrintRiskThinBand{
			{Key: "high", MinMM: 0, MaxMM: PrintRiskThinBandHighMM, Color: PrintRiskColorHigh},
			{Key: "medium", MinMM: PrintRiskThinBandHighMM, MaxMM: PrintRiskThinBandMediumMM, Color: PrintRiskColorMedium},
			{Key: "low", MinMM: PrintRiskThinBandMediumMM, MaxMM: 0, Color: PrintRiskColorLow},
		},
	}.withLabels()
}

// withLabels 根据上下界生成人类可读的区间文案。
func (s PrintRiskThinWallSettings) withLabels() PrintRiskThinWallSettings {
	for i := range s.Bands {
		if s.Bands[i].MaxMM <= 0 {
			s.Bands[i].Label = fmt.Sprintf("(%s, 以上)", formatThinMM(s.Bands[i].MinMM))
		} else {
			s.Bands[i].Label = fmt.Sprintf("(%s, %s)", formatThinMM(s.Bands[i].MinMM), formatThinMM(s.Bands[i].MaxMM))
		}
	}
	return s
}

func formatThinMM(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
}

// ValidatePrintRiskThinWallSettings 校验并规范化用户提交的薄壁区间设置。
// 三档必须首尾相接、边界严格递增；这样任意壁厚都有唯一归属，不会出现空档或重复计数。
func ValidatePrintRiskThinWallSettings(s PrintRiskThinWallSettings) (PrintRiskThinWallSettings, error) {
	if math.IsNaN(s.AreaThresholdMM2) || math.IsInf(s.AreaThresholdMM2, 0) || s.AreaThresholdMM2 < 0 || s.AreaThresholdMM2 > 1e6 {
		return s, newError("E_BAD_REQUEST", "薄壁区域面积阈值无效。", 400, "请输入 0 到 1000000 之间的数值（mm²）。")
	}
	if len(s.Bands) != 3 {
		return s, newError("E_BAD_REQUEST", "薄壁区间必须包含高/中/低三档。", 400, "")
	}
	keys := [3]string{"high", "medium", "low"}
	var prev float64
	for i, b := range s.Bands {
		if b.Key != keys[i] {
			return s, newError("E_BAD_REQUEST", "薄壁区间档位顺序无效。", 400, "")
		}
		if math.IsNaN(b.MinMM) || math.IsNaN(b.MaxMM) || math.IsInf(b.MinMM, 0) || math.IsInf(b.MaxMM, 0) || b.MinMM < 0 || b.MaxMM < 0 {
			return s, newError("E_BAD_REQUEST", "薄壁区间边界无效。", 400, "请输入非负数值（mm）。")
		}
		if math.Abs(b.MinMM-prev) > 1e-9 {
			return s, newError("E_BAD_REQUEST", "薄壁区间必须连续衔接，不能留空档或重叠。", 400, "")
		}
		if i < 2 {
			if b.MaxMM <= b.MinMM {
				return s, newError("E_BAD_REQUEST", "薄壁区间上界必须大于下界。", 400, "")
			}
			if b.MaxMM > 1000 {
				return s, newError("E_BAD_REQUEST", "薄壁区间上界不能超过 1000 mm。", 400, "")
			}
			prev = b.MaxMM
		} else if b.MaxMM != 0 {
			return s, newError("E_BAD_REQUEST", "低风险档必须无上限。", 400, "")
		}
		if !thinColorPattern.MatchString(b.Color) {
			return s, newError("E_BAD_REQUEST", "薄壁区间颜色格式无效。", 400, "请使用 #RRGGBB 格式。")
		}
	}
	return s.withLabels(), nil
}

var thinColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ThinWallSnapshot 保存重算薄壁检测结果所需的紧凑快照：每面壁厚/面积/命中面 + 相邻面片对。
// 设置保存后直接基于该快照重算，无需重新读取源模型或做射线检测。
type ThinWallSnapshot struct {
	Thickness []float64
	Area      []float64
	HitFace   []int32
	Pairs     [][2]int32
	MinMM     float64
	MaxMM     float64
}

// BuildThinWallSnapshot 从拓扑、壁厚与对侧命中关系构造快照。
func BuildThinWallSnapshot(topo *Topology, thickness []float64, hitFace []int32, minMM, maxMM float64) *ThinWallSnapshot {
	faceCount := len(thickness)
	adj := &ThinWallSnapshot{
		Thickness: append([]float64(nil), thickness...),
		Area:      make([]float64, faceCount),
		HitFace:   append([]int32(nil), hitFace...),
		MinMM:     minMM,
		MaxMM:     maxMM,
	}
	for fi := 0; fi < faceCount; fi++ {
		_, area := triNormalArea(
			topo.Verts[topo.Faces[fi*3]],
			topo.Verts[topo.Faces[fi*3+1]],
			topo.Verts[topo.Faces[fi*3+2]],
		)
		adj.Area[fi] = area
	}
	for _, e := range topo.Edges {
		uses := e.Uses
		for i := 0; i < len(uses); i++ {
			for j := i + 1; j < len(uses); j++ {
				a, b := uses[i].Fi, uses[j].Fi
				if a >= 0 && a < faceCount && b >= 0 && b < faceCount && a != b {
					adj.Pairs = append(adj.Pairs, [2]int32{int32(a), int32(b)})
				}
			}
		}
	}
	for fi := 0; fi < faceCount; fi++ {
		h := int(hitFace[fi])
		if h >= 0 && h < faceCount && h != fi {
			adj.Pairs = append(adj.Pairs, [2]int32{int32(fi), int32(h)})
		}
	}
	return adj
}

// WriteThinWallSnapshot 将薄壁重算快照写入 <OutputDir>/thinwall.bin。
// 二进制布局：魔数 8B + uint32 面数 + uint32 邻接对数 + float64 最小/最大壁厚
// + 每面 (float64 壁厚, float64 面积, int32 命中面) + 每对 (int32 a, int32 b)。
func WriteThinWallSnapshot(path string, adj *ThinWallSnapshot) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(file, 256*1024)
	head := make([]byte, 32)
	copy(head[:8], thinWallDataMagic)
	binary.LittleEndian.PutUint32(head[8:12], uint32(len(adj.Thickness)))
	binary.LittleEndian.PutUint32(head[12:16], uint32(len(adj.Pairs)))
	binary.LittleEndian.PutUint64(head[16:24], math.Float64bits(adj.MinMM))
	binary.LittleEndian.PutUint64(head[24:32], math.Float64bits(adj.MaxMM))
	if _, err := bw.Write(head); err != nil {
		file.Close()
		return err
	}
	var rec [20]byte
	for fi, t := range adj.Thickness {
		binary.LittleEndian.PutUint64(rec[0:8], math.Float64bits(t))
		binary.LittleEndian.PutUint64(rec[8:16], math.Float64bits(adj.Area[fi]))
		binary.LittleEndian.PutUint32(rec[16:20], uint32(adj.HitFace[fi]))
		if _, err := bw.Write(rec[:]); err != nil {
			file.Close()
			return err
		}
	}
	var pair [8]byte
	for _, p := range adj.Pairs {
		binary.LittleEndian.PutUint32(pair[0:4], uint32(p[0]))
		binary.LittleEndian.PutUint32(pair[4:8], uint32(p[1]))
		if _, err := bw.Write(pair[:]); err != nil {
			file.Close()
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// ReadThinWallSnapshot 读取薄壁重算快照（供设置保存后重算使用）。
func ReadThinWallSnapshot(path string) (*ThinWallSnapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 32 || string(raw[:8]) != thinWallDataMagic {
		return nil, fmt.Errorf("invalid thin wall snapshot magic")
	}
	faceCount := int(binary.LittleEndian.Uint32(raw[8:12]))
	pairCount := int(binary.LittleEndian.Uint32(raw[12:16]))
	want := 32 + faceCount*20 + pairCount*8
	if faceCount <= 0 || len(raw) != want {
		return nil, fmt.Errorf("invalid thin wall snapshot size: %d vs %d", len(raw), want)
	}
	adj := &ThinWallSnapshot{
		Thickness: make([]float64, faceCount),
		Area:      make([]float64, faceCount),
		HitFace:   make([]int32, faceCount),
		Pairs:     make([][2]int32, pairCount),
		MinMM:     math.Float64frombits(binary.LittleEndian.Uint64(raw[16:24])),
		MaxMM:     math.Float64frombits(binary.LittleEndian.Uint64(raw[24:32])),
	}
	off := 32
	for fi := 0; fi < faceCount; fi++ {
		adj.Thickness[fi] = math.Float64frombits(binary.LittleEndian.Uint64(raw[off : off+8]))
		adj.Area[fi] = math.Float64frombits(binary.LittleEndian.Uint64(raw[off+8 : off+16]))
		adj.HitFace[fi] = int32(binary.LittleEndian.Uint32(raw[off+16 : off+20]))
		off += 20
	}
	for pi := 0; pi < pairCount; pi++ {
		adj.Pairs[pi] = [2]int32{
			int32(binary.LittleEndian.Uint32(raw[off : off+4])),
			int32(binary.LittleEndian.Uint32(raw[off+4 : off+8])),
		}
		off += 8
	}
	return adj, nil
}

// ComputeThinWallResult 按用户设置的壁厚区间与面积阈值统计「薄壁检测结果」。
// 高风险面片 = 薄壁：仅高风险档中面积 > 阈值的连通区域计入「薄壁区域数量」(pcs)；
// 三档数量分别统计各区间内面积 > 阈值的连通区域数。
func ComputeThinWallResult(adj *ThinWallSnapshot, settings PrintRiskThinWallSettings) *PrintRiskThinWallResult {
	// 射线测厚会在法向内侧偏移 eps（约对角线 ×1e-6），边界值可能略大于设定分界；
	// 给上界留 0.0001 mm 容差，让 0.500 mm 薄板稳定归入「0~0.5 mm」高风险档。
	const bandToleranceMM = 1e-4
	faceCount := len(adj.Thickness)
	bandOf := make([]int, faceCount)
	for i := range bandOf {
		bandOf[i] = -1
	}
	for fi, t := range adj.Thickness {
		if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 {
			continue
		}
		bi := len(settings.Bands) - 1 // 默认落入最后一档（低风险，无上限）
		for i, b := range settings.Bands {
			if b.MaxMM > 0 && t <= b.MaxMM+bandToleranceMM {
				bi = i
				break
			}
		}
		bandOf[fi] = bi
	}

	parent := make([]int, faceCount)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	// 只合并同档面片：不同风险档之间不跨界聚合，保证三档 pcs 统计口径清晰。
	for _, p := range adj.Pairs {
		a, b := int(p[0]), int(p[1])
		if a < 0 || a >= faceCount || b < 0 || b >= faceCount || bandOf[a] < 0 || bandOf[a] != bandOf[b] {
			continue
		}
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}

	type cluster struct {
		band   int
		area   float64
		minT   float64
		faces  int
	}
	groups := make(map[int]*cluster)
	for fi := 0; fi < faceCount; fi++ {
		if bandOf[fi] < 0 || adj.Area[fi] <= 0 {
			continue
		}
		root := find(fi)
		c := groups[root]
		if c == nil {
			c = &cluster{band: bandOf[fi], minT: math.Inf(1)}
			groups[root] = c
		}
		c.area += adj.Area[fi]
		c.faces++
		if adj.Thickness[fi] < c.minT {
			c.minT = adj.Thickness[fi]
		}
	}
	counts := map[string]int{"high": 0, "medium": 0, "low": 0}
	for _, c := range groups {
		if c.area <= settings.AreaThresholdMM2 {
			continue // 面积未超过「薄壁区域定义」阈值，视为噪点忽略
		}
		counts[settings.Bands[c.band].Key]++
	}
	return &PrintRiskThinWallResult{
		HasRisk:        counts["high"] > 0,
		Settings:       settings,
		BandCounts:     counts,
		ThinWallCount:  counts["high"],
		MaxThicknessMM: round3(adj.MaxMM),
		MinThicknessMM: round3(adj.MinMM),
	}
}

// RunPrintRiskJob 执行一次打印风险分析（--worker 子进程，Operation = "print-risk"）。
// 会把风险着色网格写到 <OutputDir>/riskmesh.bin，并返回结果 map。
func RunPrintRiskJob(job WorkerJob, emit ProgressEmitter) (map[string]any, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	if strings.TrimSpace(job.InputPath) == "" || strings.TrimSpace(job.OutputDir) == "" {
		return nil, newError("E_BAD_REQUEST", "缺少打印风险分析所需的输入或输出路径。", 400, "")
	}
	if err := os.MkdirAll(job.OutputDir, 0o755); err != nil {
		return nil, newError("E_PRINT_RISK_OUTPUT", "无法创建分析输出目录，请检查磁盘空间与权限。", 500, "")
	}
	maxTriangles := job.MaxTriangles
	if maxTriangles <= 0 {
		maxTriangles = config.MaxSTLTriangles
	}

	emit(intPtr(4), "reading", "正在读取模型几何")
	var raw []float64
	var freeRaw func()
	switch job.FormatKey {
	case "STEP":
		tmpSTL := filepath.Join(job.OutputDir, ".step-preview.stl")
		defer func() { _ = os.Remove(tmpSTL) }()
		if _, err := StepPreviewToSTL(job.InputPath, tmpSTL); err != nil {
			return nil, err
		}
		stat, err := os.Stat(tmpSTL)
		if err != nil {
			return nil, newError("E_PRINT_RISK_READ", "STEP 三角化结果读取失败。", 500, "")
		}
		if maxTriangles > 0 && stat.Size() > int64(maxTriangles)*50+84 {
			return nil, newError("E_MESH_TOO_DENSE",
				fmt.Sprintf("STEP 三角化后的面数超过本机分析上限 %s 面。", formatInt(maxTriangles)), 422,
				"请先在建模软件中简化模型或降低曲面细分后再分析；上限可通过 CX_MAX_STL_TRIANGLES 调整。")
		}
		data, err := os.ReadFile(tmpSTL)
		if err != nil {
			return nil, newError("E_PRINT_RISK_READ", "无法读取 STEP 三角化结果。", 500, "")
		}
		parsed, err := ParseSTL(data, maxTriangles)
		if err != nil {
			return nil, err
		}
		raw = parsed.Triangles
	case "STL":
		data, err := os.ReadFile(job.InputPath)
		if err != nil {
			return nil, newError("E_MESH_READ", "无法读取 STL 文件。", 400, "")
		}
		parsed, err := ParseSTL(data, maxTriangles)
		if err != nil {
			return nil, err
		}
		raw = parsed.Triangles
	case "OBJ":
		flat, _, free, err := occtRawTriangles(job.InputPath, "OBJ", maxTriangles)
		if err != nil {
			return nil, err
		}
		raw = flat
		freeRaw = free
	case "3MF":
		flat, err := Parse3MFTriangles(job.InputPath, maxTriangles)
		if err != nil {
			return nil, err
		}
		raw = flat
	default:
		return nil, newError("E_UNSUPPORTED_FORMAT",
			fmt.Sprintf("打印风险分析暂不支持 %s 格式。", job.FormatKey), 415,
			"请上传 STEP / STP、STL、3MF 或 OBJ 文件。")
	}

	emit(intPtr(14), "building", "正在焊接顶点并重建网格拓扑")
	topo, err := BuildMeshTopology(raw)
	if freeRaw != nil {
		freeRaw()
	}
	if err != nil {
		if ce, ok := err.(*ConversionError); ok && ce.Code == "E_STL_FORMAT" {
			return nil, newError("E_PRINT_RISK_EMPTY", "模型中没有可分析的有效三角面。", 400,
				"请确认文件包含三维网格几何，而不是空白、仅点线或全部退化的面片。")
		}
		return nil, err
	}
	faceCount := len(topo.Faces) / 3
	if faceCount == 0 {
		return nil, newError("E_PRINT_RISK_EMPTY", "模型中没有可分析的有效三角面。", 400, "")
	}

	emit(intPtr(18), "building", "正在构建空间加速结构")
	analysis, err := analyzePrintRisk(topo, emit)
	if err != nil {
		return nil, err
	}

	emit(intPtr(94), "writing", "正在生成风险着色网格")
	meshPath := filepath.Join(job.OutputDir, "riskmesh.bin")
	if err := writeRiskMesh(meshPath, topo, analysis.levels); err != nil {
		return nil, newError("E_PRINT_RISK_OUTPUT", "写入风险着色网格失败，请检查磁盘空间与权限。", 500, "")
	}
	// 保存薄壁重算快照：用户在「薄壁区间设置」中保存新区间时，服务端无需重跑射线检测即可重算 pcs。
	if err := WriteThinWallSnapshot(filepath.Join(job.OutputDir, "thinwall.bin"), analysis.thinAdj); err != nil {
		return nil, newError("E_PRINT_RISK_OUTPUT", "写入薄壁检测快照失败，请检查磁盘空间与权限。", 500, "")
	}

	result := analysis.result
	result.SourceFormat = job.FormatKey
	return map[string]any{
		"sourceFormat": result.SourceFormat,
		"thresholds":   result.Thresholds,
		"summary":      result.Summary,
		"bins":         result.Bins,
		"regions":      result.Regions,
		"thinWall":     result.ThinWall,
		"warnings":     result.Warnings,
	}, nil
}

type printRiskAnalysis struct {
	levels  []uint8 // 每个面 0=低 1=中 2=高
	thinAdj *ThinWallSnapshot
	result  PrintRiskResult
}

// analyzePrintRisk 对拓扑做 BVH 射线壁厚测量、风险分级与薄壁区域聚类。
func analyzePrintRisk(topo *Topology, emit ProgressEmitter) (*printRiskAnalysis, error) {
	faceCount := len(topo.Faces) / 3
	var emitMu sync.Mutex
	emitP := func(p int, phase, stage string) {
		emitMu.Lock()
		defer emitMu.Unlock()
		emit(intPtr(p), phase, stage)
	}

	// 包围盒与对角线（用于偏移量与射线最大长度）。
	minV := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	maxV := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, v := range topo.Verts {
		for k := 0; k < 3; k++ {
			if v[k] < minV[k] {
				minV[k] = v[k]
			}
			if v[k] > maxV[k] {
				maxV[k] = v[k]
			}
		}
	}
	diag := math.Sqrt(sq(maxV[0]-minV[0]) + sq(maxV[1]-minV[1]) + sq(maxV[2]-minV[2]))
	if diag <= 0 || math.IsInf(diag, 0) || math.IsNaN(diag) {
		return nil, newError("E_PRINT_RISK_EMPTY", "模型尺寸无效，无法进行壁厚分析。", 400, "")
	}
	eps := math.Max(diag*1e-6, 1e-7)

	bvh := buildRiskBVH(topo.Verts, topo.Faces)
	emitP(25, "analyzing", "正在检测薄壁区域（射线壁厚测量）")

	thickness := make([]float64, faceCount)
	for i := range thickness {
		thickness[i] = math.NaN()
	}
	hitFace := make([]int32, faceCount)
	for i := range hitFace {
		hitFace[i] = -1
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > 4 {
		workers = 4
	}
	if workers < 1 || faceCount < 40000 {
		workers = 1
	}
	const chunkSize = 1024
	var next atomic.Int64
	var done atomic.Int64
	lastPct := int32(25)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				start := int(next.Add(chunkSize)) - chunkSize
				if start >= faceCount {
					return
				}
				end := start + chunkSize
				if end > faceCount {
					end = faceCount
				}
				for fi := start; fi < end; fi++ {
					v0 := topo.Verts[topo.Faces[fi*3]]
					v1 := topo.Verts[topo.Faces[fi*3+1]]
					v2 := topo.Verts[topo.Faces[fi*3+2]]
					n, area := triNormalArea(v0, v1, v2)
					if area <= 0 || (n[0] == 0 && n[1] == 0 && n[2] == 0) {
						continue // 退化面：保持未测到（按中风险提示）
					}
					cx, cy, cz := (v0[0]+v1[0]+v2[0])/3, (v0[1]+v1[1]+v2[1])/3, (v0[2]+v1[2]+v2[2])/3
					// 沿法向内侧偏移 eps 后发射射线，避免与自身三角面相交。
					origin := [3]float64{cx - n[0]*eps, cy - n[1]*eps, cz - n[2]*eps}
					dir := [3]float64{-n[0], -n[1], -n[2]}
					t, hit := bvh.cast(origin, dir, int32(fi), diag)
					if hit >= 0 && t > 0 {
						thickness[fi] = t + eps
						hitFace[fi] = hit
					}
				}
				d := done.Add(int64(end - start))
				pct := 25 + int(d*60/int64(faceCount))
				if pct > 85 {
					pct = 85
				}
				old := atomic.LoadInt32(&lastPct)
				if int32(pct) > old && atomic.CompareAndSwapInt32(&lastPct, old, int32(pct)) {
					emitP(pct, "analyzing", fmt.Sprintf("正在检测薄壁区域 %d/%d 面", int(d), faceCount))
				}
			}
		}()
	}
	wg.Wait()

	emitP(88, "analyzing", "正在统计壁厚分布与薄壁区域")
	levels := make([]uint8, faceCount)
	measured := make([]float64, 0, faceCount)
	thinFlags := make([]bool, faceCount)
	summary := PrintRiskSummary{Faces: faceCount, Vertices: len(topo.Verts)}
	summary.DroppedFaces = topo.Stats.Dropped
	summary.Watertight = topo.Closed
	summary.OpenEdges = topo.Stats.OpenEdges
	summary.NonManifoldEdges = topo.Stats.NonManifoldEdges
	summary.SizeMM = [3]float64{maxV[0] - minV[0], maxV[1] - minV[1], maxV[2] - minV[2]}

	thinSum := 0.0
	thinMin := math.Inf(1)
	for fi := 0; fi < faceCount; fi++ {
		t := thickness[fi]
		if math.IsNaN(t) {
			summary.UnmeasuredFaces++
			summary.MediumFaces++ // 未测到壁厚按中风险着色提示
			levels[fi] = 1
			continue
		}
		summary.MeasuredFaces++
		measured = append(measured, t)
		switch {
		case t < PrintRiskHighMM:
			summary.HighFaces++
			levels[fi] = 2
			thinFlags[fi] = true
		case t < PrintRiskMediumMM:
			summary.MediumFaces++
			levels[fi] = 1
			thinFlags[fi] = true
		default:
			summary.LowFaces++
			levels[fi] = 0
		}
		if thinFlags[fi] {
			thinSum += t
			if t < thinMin {
				thinMin = t
			}
		}
	}

	minT := math.Inf(1)
	maxT := 0.0
	if len(measured) > 0 {
		sum := 0.0
		for _, t := range measured {
			sum += t
			if t < minT {
				minT = t
			}
			if t > maxT {
				maxT = t
			}
		}
		summary.MinThicknessMM = round3(minT)
		summary.MaxThicknessMM = round3(maxT)
		summary.AvgThicknessMM = round3(sum / float64(len(measured)))
		sorted := append([]float64(nil), measured...)
		sort.Float64s(sorted)
		summary.MedianThicknessMM = round3(sorted[len(sorted)/2])
	}
	if thinSum > 0 {
		thinAvg := thinSum / float64(summary.HighFaces+summary.MediumFaces-summary.UnmeasuredFaces)
		summary.ThinMinThicknessMM = round3(thinMin)
		summary.ThinAvgThicknessMM = round3(thinAvg)
	}

	// 薄壁区域聚类：相邻薄壁面合并；同时把「相对命中面」也合并（同一薄壁的两个对侧表面算一处薄壁）。
	regionsAll := clusterThinRegions(topo, thinFlags, thickness, hitFace)
	summary.ThinWallCount = len(regionsAll)
	const maxRegionDetails = 200
	regions := regionsAll
	if len(regions) > maxRegionDetails {
		regions = regions[:maxRegionDetails]
	}
	summary.VolumeMM3 = 0
	if topo.Closed {
		summary.VolumeMM3 = round3(math.Abs(signedVolume(topo)))
	}

	warnings := make([]string, 0, 2)
	if !topo.Closed {
		warnings = append(warnings, fmt.Sprintf(
			"模型不是封闭流形（开放边 %d 条、非流形边 %d 条），未测到壁厚的面已按中风险提示；建议先修复网格再打印。",
			summary.OpenEdges, summary.NonManifoldEdges))
	} else if summary.UnmeasuredFaces > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"有 %d 个面未在法向内侧找到相对表面（可能为薄壁边缘或异常法向），已按中风险提示。", summary.UnmeasuredFaces))
	}
	if len(regionsAll) > maxRegionDetails {
		warnings = append(warnings, fmt.Sprintf("共检测到 %d 处薄壁区域，明细仅列出风险最高的前 %d 处。", len(regionsAll), maxRegionDetails))
	}

	// 构造「薄壁检测结果」及其重算快照（默认区间 0~0.5 / 0.5~1.2 / 1.2 以上 mm）。
	thinAdj := BuildThinWallSnapshot(topo, thickness, hitFace, summary.MinThicknessMM, summary.MaxThicknessMM)
	thinWall := ComputeThinWallResult(thinAdj, DefaultPrintRiskThinWallSettings())

	result := PrintRiskResult{
		Thresholds: PrintRiskThresholds{HighMM: PrintRiskHighMM, MediumMM: PrintRiskMediumMM},
		Summary:    summary,
		Bins:       thicknessBins(measured),
		Regions:    regions,
		ThinWall:   thinWall,
		Warnings:   warnings,
	}
	return &printRiskAnalysis{levels: levels, thinAdj: thinAdj, result: result}, nil
}

// clusterThinRegions 用并查集把薄壁面片合并成区域，返回按风险/厚度排序后的区域列表。
func clusterThinRegions(topo *Topology, thin []bool, thickness []float64, hitFace []int32) []PrintRiskRegion {
	faceCount := len(topo.Faces) / 3
	parent := make([]int, faceCount)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	for _, e := range topo.Edges {
		if len(e.Uses) < 2 {
			continue
		}
		first := -1
		for _, u := range e.Uses {
			if u.Fi < 0 || u.Fi >= faceCount || !thin[u.Fi] {
				continue
			}
			if first < 0 {
				first = u.Fi
			} else {
				union(first, u.Fi)
			}
		}
	}
	// 对侧命中面同样属于同一处薄壁（例如平板的上下表面）。
	for fi := 0; fi < faceCount; fi++ {
		if !thin[fi] {
			continue
		}
		h := int(hitFace[fi])
		if h >= 0 && h < faceCount && thin[h] {
			union(fi, h)
		}
	}

	type acc struct {
		faces                  int
		minT, maxT, sumT       float64
		area                   float64
		cx, cy, cz             float64
		hasHigh                bool
	}
	groups := make(map[int]*acc)
	order := make([]int, 0, 16)
	for fi := 0; fi < faceCount; fi++ {
		if !thin[fi] {
			continue
		}
		root := find(fi)
		a := groups[root]
		if a == nil {
			a = &acc{minT: math.Inf(1)}
			groups[root] = a
			order = append(order, root)
		}
		t := thickness[fi]
		v0 := topo.Verts[topo.Faces[fi*3]]
		v1 := topo.Verts[topo.Faces[fi*3+1]]
		v2 := topo.Verts[topo.Faces[fi*3+2]]
		_, area := triNormalArea(v0, v1, v2)
		a.faces++
		a.sumT += t
		if t < a.minT {
			a.minT = t
		}
		if t > a.maxT {
			a.maxT = t
		}
		if t < PrintRiskHighMM {
			a.hasHigh = true
		}
		if area > 0 {
			a.area += area
			a.cx += ((v0[0] + v1[0] + v2[0]) / 3) * area
			a.cy += ((v0[1] + v1[1] + v2[1]) / 3) * area
			a.cz += ((v0[2] + v1[2] + v2[2]) / 3) * area
		}
	}
	regions := make([]PrintRiskRegion, 0, len(order))
	for _, root := range order {
		a := groups[root]
		risk := "medium"
		if a.hasHigh {
			risk = "high"
		}
		center := [3]float64{0, 0, 0}
		if a.area > 0 {
			center = [3]float64{round3(a.cx / a.area), round3(a.cy / a.area), round3(a.cz / a.area)}
		}
		regions = append(regions, PrintRiskRegion{
			Risk: risk, Faces: a.faces,
			MinMM: round3(a.minT), AvgMM: round3(a.sumT / float64(a.faces)), MaxMM: round3(a.maxT),
			AreaMM2: round3(a.area), Center: center,
		})
	}
	sort.SliceStable(regions, func(i, j int) bool {
		if regions[i].Risk != regions[j].Risk {
			return regions[i].Risk == "high"
		}
		if regions[i].MinMM != regions[j].MinMM {
			return regions[i].MinMM < regions[j].MinMM
		}
		return regions[i].AreaMM2 > regions[j].AreaMM2
	})
	for i := range regions {
		regions[i].ID = i + 1
	}
	return regions
}

// thicknessBins 生成壁厚直方图（按固定区间统计已测到壁厚的面）。
func thicknessBins(measured []float64) []PrintRiskBin {
	type bucket struct {
		label    string
		min, max float64
	}
	buckets := []bucket{
		{"< 0.4 mm", 0, 0.4},
		{"0.4 – 0.8 mm", 0.4, 0.8},
		{"0.8 – 1.2 mm", 0.8, 1.2},
		{"1.2 – 1.6 mm", 1.2, 1.6},
		{"1.6 – 2.0 mm", 1.6, 2.0},
		{"2 – 3 mm", 2.0, 3.0},
		{"3 – 5 mm", 3.0, 5.0},
		{"≥ 5 mm", 5.0, math.Inf(1)},
	}
	counts := make([]int, len(buckets))
	for _, t := range measured {
		for i, b := range buckets {
			if t >= b.min && t < b.max {
				counts[i]++
				break
			}
		}
	}
	out := make([]PrintRiskBin, len(buckets))
	for i, b := range buckets {
		out[i] = PrintRiskBin{Label: b.label, Count: counts[i]}
	}
	return out
}

/* ------------------------------ 风险网格写出 ------------------------------ */

// writeRiskMesh 写出二进制风险网格：魔数 8B + uint32 面数 + float32 顶点坐标(面数×9) + uint8 风险等级(面数)。
func writeRiskMesh(path string, topo *Topology, levels []uint8) error {
	faceCount := len(topo.Faces) / 3
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(file, 256*1024)
	head := make([]byte, 12)
	copy(head[:8], riskMeshMagic)
	binary.LittleEndian.PutUint32(head[8:12], uint32(faceCount))
	if _, err := bw.Write(head); err != nil {
		file.Close()
		return err
	}
	var buf [36]byte
	for fi := 0; fi < faceCount; fi++ {
		for k := 0; k < 3; k++ {
			v := topo.Verts[topo.Faces[fi*3+k]]
			for c := 0; c < 3; c++ {
				binary.LittleEndian.PutUint32(buf[(k*3+c)*4:], math.Float32bits(float32(v[c])))
			}
		}
		if _, err := bw.Write(buf[:]); err != nil {
			file.Close()
			return err
		}
	}
	if _, err := bw.Write(levels[:faceCount]); err != nil {
		file.Close()
		return err
	}
	if err := bw.Flush(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

/* ------------------------------ BVH 与射线求交 ------------------------------ */

type riskNode struct {
	min, max       [3]float64
	left, right    int32
	start, count   int32
}

type riskBVH struct {
	verts     [][3]float64
	faces     []uint32
	order     []int32
	centroids [][3]float64
	nodes     []riskNode
}

func buildRiskBVH(verts [][3]float64, faces []uint32) *riskBVH {
	n := len(faces) / 3
	b := &riskBVH{
		verts: verts, faces: faces,
		order: make([]int32, n), centroids: make([][3]float64, n),
	}
	for i := 0; i < n; i++ {
		b.order[i] = int32(i)
		v0, v1, v2 := verts[faces[i*3]], verts[faces[i*3+1]], verts[faces[i*3+2]]
		b.centroids[i] = [3]float64{
			(v0[0] + v1[0] + v2[0]) / 3,
			(v0[1] + v1[1] + v2[1]) / 3,
			(v0[2] + v1[2] + v2[2]) / 3,
		}
	}
	b.nodes = make([]riskNode, 0, maxInt(1, n/2))
	if n > 0 {
		b.build(0, n, 0)
	}
	b.centroids = nil // 构建完成后释放质心表，节省内存
	return b
}

func (b *riskBVH) build(start, end, depth int) int32 {
	idx := int32(len(b.nodes))
	b.nodes = append(b.nodes, riskNode{start: int32(start), count: int32(end - start)})
	node := &b.nodes[idx]
	for k := 0; k < 3; k++ {
		node.min[k] = math.Inf(1)
		node.max[k] = math.Inf(-1)
	}
	cmin := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	cmax := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for p := start; p < end; p++ {
		fi := int(b.order[p])
		for k := 0; k < 3; k++ {
			v0 := b.verts[b.faces[fi*3]][k]
			v1 := b.verts[b.faces[fi*3+1]][k]
			v2 := b.verts[b.faces[fi*3+2]][k]
			mn, mx := v0, v0
			if v1 < mn {
				mn = v1
			}
			if v2 < mn {
				mn = v2
			}
			if v1 > mx {
				mx = v1
			}
			if v2 > mx {
				mx = v2
			}
			if mn < node.min[k] {
				node.min[k] = mn
			}
			if mx > node.max[k] {
				node.max[k] = mx
			}
			c := b.centroids[fi][k]
			if c < cmin[k] {
				cmin[k] = c
			}
			if c > cmax[k] {
				cmax[k] = c
			}
		}
	}
	count := end - start
	if count <= 8 || depth >= 48 {
		return idx
	}
	axis := 0
	ext := cmax[0] - cmin[0]
	if e := cmax[1] - cmin[1]; e > ext {
		axis, ext = 1, e
	}
	if e := cmax[2] - cmin[2]; e > ext {
		axis = 2
	}
	if ext <= 1e-12 {
		return idx
	}
	mid := (start + end) / 2
	quickselectOrder(b.order, b.centroids, axis, start, mid, end-1)
	left := b.build(start, mid, depth+1)
	right := b.build(mid, end, depth+1)
	// b.nodes 可能已扩容，重新取指针。
	b.nodes[idx].left = left
	b.nodes[idx].right = right
	b.nodes[idx].count = 0
	return idx
}

func quickselectOrder(order []int32, centroids [][3]float64, axis, left, k, right int) {
	for left < right {
		mid := left + (right-left)/2
		pv := centroids[order[mid]][axis]
		i, j := left, right
		for i <= j {
			for centroids[order[i]][axis] < pv {
				i++
			}
			for centroids[order[j]][axis] > pv {
				j--
			}
			if i <= j {
				order[i], order[j] = order[j], order[i]
				i++
				j--
			}
		}
		if k <= j {
			right = j
		} else if k >= i {
			left = i
		} else {
			return
		}
	}
}

// cast 从 origin 沿 dir 求最近交点（跳过 skip 号面），最远距离 maxDist；返回距离 t 与命中面。
func (b *riskBVH) cast(origin, dir [3]float64, skip int32, maxDist float64) (float64, int32) {
	if len(b.nodes) == 0 {
		return 0, -1
	}
	bestT := maxDist
	best := int32(-1)
	var stack [64]int32
	top := 0
	stack[top] = 0
	top++
	for top > 0 {
		top--
		node := &b.nodes[stack[top]]
		if !rayBox(origin, dir, node.min, node.max, bestT) {
			continue
		}
		if node.count > 0 {
			for p := node.start; p < node.start+node.count; p++ {
				fi := b.order[p]
				if fi == skip {
					continue
				}
				v0 := b.verts[b.faces[fi*3]]
				v1 := b.verts[b.faces[fi*3+1]]
				v2 := b.verts[b.faces[fi*3+2]]
				if t, ok := rayTriangle(origin, dir, v0, v1, v2); ok && t > 1e-9 && t < bestT {
					bestT = t
					best = fi
				}
			}
			continue
		}
		if node.left < 0 || node.right < 0 {
			continue
		}
		// 先压远节点，再压近节点（栈后进先出 → 先遍历近节点）。
		lNode := &b.nodes[node.left]
		rNode := &b.nodes[node.right]
		lHit := rayBox(origin, dir, lNode.min, lNode.max, bestT)
		rHit := rayBox(origin, dir, rNode.min, rNode.max, bestT)
		if lHit && rHit {
			// 用包围盒最小 t 粗判哪个更近
			if boxEntryT(origin, dir, lNode.min, lNode.max) <= boxEntryT(origin, dir, rNode.min, rNode.max) {
				if top < len(stack) {
					stack[top] = node.right
					top++
				}
				if top < len(stack) {
					stack[top] = node.left
					top++
				}
			} else {
				if top < len(stack) {
					stack[top] = node.left
					top++
				}
				if top < len(stack) {
					stack[top] = node.right
					top++
				}
			}
		} else if lHit {
			if top < len(stack) {
				stack[top] = node.left
				top++
			}
		} else if rHit {
			if top < len(stack) {
				stack[top] = node.right
				top++
			}
		}
	}
	if best < 0 {
		return 0, -1
	}
	return bestT, best
}

func rayBox(o, d [3]float64, mn, mx [3]float64, limit float64) bool {
	tmin, tmax := 0.0, limit
	for k := 0; k < 3; k++ {
		if math.Abs(d[k]) < 1e-15 {
			if o[k] < mn[k] || o[k] > mx[k] {
				return false
			}
			continue
		}
		inv := 1 / d[k]
		t1 := (mn[k] - o[k]) * inv
		t2 := (mx[k] - o[k]) * inv
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tmin {
			tmin = t1
		}
		if t2 < tmax {
			tmax = t2
		}
		if tmin > tmax {
			return false
		}
	}
	return true
}

func boxEntryT(o, d [3]float64, mn, mx [3]float64) float64 {
	tmin := 0.0
	for k := 0; k < 3; k++ {
		if math.Abs(d[k]) < 1e-15 {
			continue
		}
		inv := 1 / d[k]
		t1 := (mn[k] - o[k]) * inv
		t2 := (mx[k] - o[k]) * inv
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tmin {
			tmin = t1
		}
	}
	return tmin
}

// rayTriangle 返回 Möller–Trumbore 交点参数 t（射线 o + t*d），双面求交。
func rayTriangle(o, d [3]float64, v0, v1, v2 [3]float64) (float64, bool) {
	e1 := [3]float64{v1[0] - v0[0], v1[1] - v0[1], v1[2] - v0[2]}
	e2 := [3]float64{v2[0] - v0[0], v2[1] - v0[1], v2[2] - v0[2]}
	pvec := cross3(d, e2)
	det := e1[0]*pvec[0] + e1[1]*pvec[1] + e1[2]*pvec[2]
	if math.Abs(det) < 1e-12 {
		return 0, false
	}
	inv := 1 / det
	tvec := [3]float64{o[0] - v0[0], o[1] - v0[1], o[2] - v0[2]}
	u := (tvec[0]*pvec[0] + tvec[1]*pvec[1] + tvec[2]*pvec[2]) * inv
	if u < -1e-9 || u > 1+1e-9 {
		return 0, false
	}
	qvec := cross3(tvec, e1)
	v := (d[0]*qvec[0] + d[1]*qvec[1] + d[2]*qvec[2]) * inv
	if v < -1e-9 || u+v > 1+1e-9 {
		return 0, false
	}
	t := (e2[0]*qvec[0] + e2[1]*qvec[1] + e2[2]*qvec[2]) * inv
	if t <= 1e-9 {
		return 0, false
	}
	return t, true
}

// triNormalArea 返回单位法向与三角形面积（0 面积返回零法向）。
func triNormalArea(v0, v1, v2 [3]float64) ([3]float64, float64) {
	e1 := [3]float64{v1[0] - v0[0], v1[1] - v0[1], v1[2] - v0[2]}
	e2 := [3]float64{v2[0] - v0[0], v2[1] - v0[1], v2[2] - v0[2]}
	n := cross3(e1, e2)
	length := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
	if length <= 0 {
		return [3]float64{}, 0
	}
	return [3]float64{n[0] / length, n[1] / length, n[2] / length}, length / 2
}

func sq(v float64) float64 { return v * v }

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

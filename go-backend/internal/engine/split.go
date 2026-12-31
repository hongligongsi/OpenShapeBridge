package engine

// split.go 实现「装配体拆分」引擎：把上传的装配体模型拆成独立零件文件。
//
// 两条拆分策略：
//   - STEP / STP：按 XCAF 产品结构树拆分（OpenStepAssembly），每个叶子零件（实例位置已应用）
//     导出为独立的 STEP AP214 文件；
//   - 3MF / OBJ / STL：按「可拆解」连通分量拆分 —— 焊点后按共享边做并查集，各自连通的壳体
//     成为一个零件，输出为二进制 STL（与源格式同属网格域，不引入额外精度损失）。
//
// 所有逻辑运行在 --worker 子进程中（WorkerJob.Operation = "split"），主服务通过 stdout 的
// WorkerMessage 逐行接收进度与最终结果；拆分结果目录由调用方（SplitManager）传入 OutputDir。

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"openshapebridge/internal/config"
)

// maxSplitParts 是一次拆分允许产出的零件文件数上限。
// 独立三角面的恶意网格（每个三角面互不相连）会产生百万级「零件」，必须提前拦住。
const maxSplitParts = 2000

// SplitPartInfo 是拆分结果中的一个零件文件描述（worker → 服务端 → 前端共用契约）。
type SplitPartInfo struct {
	ID        string `json:"id"`
	Index     int    `json:"index"`
	Name      string `json:"name"`
	FileName  string `json:"fileName"`
	Ext       string `json:"ext"`
	Size      int64  `json:"size"`
	Faces     int    `json:"faces,omitempty"`
	Triangles int    `json:"triangles,omitempty"`
	// 以下几何元数据用于前端结构树 / 质量估算 / 爆炸方向 / 选中定位；
	// 旧版本生成的拆分记录可能缺省，前端需容错。
	BBox     *SplitBox  `json:"bbox,omitempty"`
	Centroid *SplitVec3 `json:"centroid,omitempty"`
	Volume   float64    `json:"volume,omitempty"`
	Area     float64    `json:"area,omitempty"`
}

// SplitRunData 是拆分任务成功时 worker 返回的数据体。
type SplitRunData struct {
	SourceFormat   string          `json:"sourceFormat"`
	SplitMode      string          `json:"splitMode"` // structure（STEP 结构树） / components（网格连通分量）
	OutputExt      string          `json:"outputExt"`
	OutputLabel    string          `json:"outputLabel"`
	Parts          []SplitPartInfo `json:"parts"`
	Warnings       []string        `json:"warnings,omitempty"`
	TotalTriangles int             `json:"totalTriangles,omitempty"`
	// HasAssembly 表示输出目录中存在 assembly.bin（整体联动网格，OSBPART1）。
	HasAssembly bool `json:"hasAssembly,omitempty"`
}

// RunSplitJob 执行装配体拆分任务，返回可被 JSON 序列化的结果 map。
func RunSplitJob(job WorkerJob, emit ProgressEmitter) (map[string]any, error) {
	if emit == nil {
		emit = func(*int, string, string) {}
	}
	if strings.TrimSpace(job.InputPath) == "" || strings.TrimSpace(job.OutputDir) == "" {
		return nil, newError("E_BAD_REQUEST", "缺少拆分任务所需的输入或输出路径。", 400, "")
	}
	if err := os.MkdirAll(job.OutputDir, 0o755); err != nil {
		return nil, newError("E_SPLIT_OUTPUT", "无法创建拆分输出目录。", 500, "")
	}
	maxTriangles := job.MaxTriangles
	if maxTriangles <= 0 {
		maxTriangles = config.MaxSTLTriangles
	}
	maxParts := job.MaxParts
	if maxParts <= 0 {
		maxParts = maxSplitParts
	}
	base := splitBaseName(job.Name)

	switch job.FormatKey {
	case "STEP":
		data, err := splitStepAssembly(job.InputPath, job.OutputDir, base, maxParts, emit)
		if err != nil {
			return nil, err
		}
		return splitDataToMap(data), nil
	case "STL", "OBJ", "3MF":
		data, err := splitMeshModel(job.FormatKey, job.InputPath, job.OutputDir, base, maxParts, maxTriangles, emit)
		if err != nil {
			return nil, err
		}
		return splitDataToMap(data), nil
	default:
		return nil, newError("E_UNSUPPORTED_FORMAT",
			fmt.Sprintf("装配体拆分暂不支持 %s 格式。", job.FormatKey), 415,
			"请上传 STEP / STP、3MF、OBJ 或 STL 文件。")
	}
}

func splitDataToMap(data *SplitRunData) map[string]any {
	return map[string]any{
		"sourceFormat":   data.SourceFormat,
		"splitMode":      data.SplitMode,
		"outputExt":      data.OutputExt,
		"outputLabel":    data.OutputLabel,
		"parts":          data.Parts,
		"warnings":       data.Warnings,
		"totalTriangles": data.TotalTriangles,
		"hasAssembly":    data.HasAssembly,
	}
}

/* ---------------------------- STEP 结构树拆分 ---------------------------- */

func splitStepAssembly(inputPath, outDir, base string, maxParts int, emit ProgressEmitter) (*SplitRunData, error) {
	emit(intPtr(5), "reading", "正在读取 STEP 装配结构")
	session, err := OpenStepAssembly(inputPath, maxParts)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	total := session.Count
	emit(intPtr(15), "splitting", fmt.Sprintf("已识别 %d 个零件，开始逐件导出", total))

	parts := make([]SplitPartInfo, 0, total)
	usedNames := make(map[string]int, total)
	warnings := []string{}
	// 整体联动网格是增强项：创建失败不阻断拆分，后续只跳过整体画布联动。
	aw, _ := newSplitAssemblyWriter(outDir, total, SplitAssemblyMaxTriangles)
	for i := 0; i < total; i++ {
		rawName := strings.TrimSpace(session.PartName(i))
		displayName := rawName
		if displayName == "" {
			displayName = fmt.Sprintf("零件 %03d", i+1)
		}
		id := fmt.Sprintf("p%04d", i+1)
		outPath := filepath.Join(outDir, id+".stp")
		pct := 15 + (i*80)/maxInt(total, 1)
		emit(intPtr(pct), "splitting", fmt.Sprintf("正在按结构树拆分零件 %d/%d：%s", i+1, total, truncateLabel(displayName, 24)))
		if err := session.ExportPart(i, outPath); err != nil {
			if aw != nil {
				_ = aw.Finish()
			}
			return nil, err
		}
		verified, err := VerifyStepFile(outPath, "E_STEP_SPLIT")
		if err != nil {
			if aw != nil {
				_ = aw.Finish()
			}
			return nil, newError("E_STEP_SPLIT", fmt.Sprintf("零件「%s」导出的 STEP 未通过完整性校验。", displayName), 500,
				"请重试；若仍失败，请先在 CAD 软件中修复该零件几何。")
		}
		stat, err := os.Stat(outPath)
		if err != nil {
			if aw != nil {
				_ = aw.Finish()
			}
			return nil, newError("E_SPLIT_OUTPUT", "读取拆分产物失败。", 500, "")
		}
		fileName := splitPartFileName(base, displayName, "stp", i+1, usedNames)
		info := SplitPartInfo{
			ID: id, Index: i + 1, Name: displayName, FileName: fileName, Ext: "stp",
			Size: stat.Size(), Faces: verified.Faces,
		}
		// B-Rep 精确属性（OCCT BRepGProp）；仅在属性失败且需要联动网格时用三角化结果兜底。
		if box, centroid, vol, area, perr := session.PartProps(i); perr == nil {
			info.BBox = &box
			c := centroid
			info.Centroid = &c
			info.Volume = vol
			info.Area = area
		}
		if aw != nil && !aw.Overflow() {
			if meshTris, merr := session.PartMesh(i); merr == nil && len(meshTris) > 0 {
				if info.BBox == nil {
					if st, ok := splitMeshStats(meshTris); ok {
						info.BBox = &st.BBox
						c := st.Centroid
						info.Centroid = &c
						info.Volume = st.Volume
						info.Area = st.Area
					}
				}
				aw.AddPart(i+1, meshTris)
			}
		}
		parts = append(parts, info)
	}
	hasAssembly := aw != nil && aw.Finish()
	if aw != nil && aw.Overflow() {
		warnings = append(warnings, fmt.Sprintf(
			"装配体三角面超过整体联动预览上限（%d 面），已跳过整体联动网格；仍可逐件预览与下载。", SplitAssemblyMaxTriangles))
	}
	if total == 1 {
		warnings = append(warnings, "未检测到多个零件（模型不是装配体或只包含一个零件），已输出 1 个零件文件。")
	}
	emit(intPtr(98), "finalizing", "正在整理零件列表")
	return &SplitRunData{
		SourceFormat: "STEP", SplitMode: "structure", OutputExt: "stp", OutputLabel: "STEP",
		Parts: parts, Warnings: warnings, HasAssembly: hasAssembly,
	}, nil
}

/* --------------------------- 网格连通分量拆分 --------------------------- */

func splitMeshModel(formatKey, inputPath, outDir, base string, maxParts, maxTriangles int, emit ProgressEmitter) (*SplitRunData, error) {
	emit(intPtr(5), "reading", "正在读取网格模型")
	var raw []float64
	var freeRaw func()
	switch formatKey {
	case "STL":
		data, err := os.ReadFile(inputPath)
		if err != nil {
			return nil, newError("E_MESH_READ", "无法读取 STL 文件。", 400, "")
		}
		parsed, err := ParseSTL(data, maxTriangles)
		if err != nil {
			return nil, err
		}
		raw = parsed.Triangles
	case "OBJ":
		flat, _, free, err := occtRawTriangles(inputPath, "OBJ", maxTriangles)
		if err != nil {
			return nil, err
		}
		// flat 指向 C 内存，BuildMeshTopology 会复制焊接后的顶点；拓扑建好后立即释放 C 缓冲。
		raw = flat
		freeRaw = free
	case "3MF":
		flat, err := Parse3MFTriangles(inputPath, maxTriangles)
		if err != nil {
			return nil, err
		}
		raw = flat
	default:
		return nil, newError("E_UNSUPPORTED_FORMAT", "不支持的网格拆分格式："+formatKey, 415, "")
	}

	emit(intPtr(20), "splitting", "正在焊接顶点并分析可拆解壳体")
	topo, err := BuildMeshTopology(raw)
	if freeRaw != nil {
		freeRaw()
	}
	if err != nil {
		if ce, ok := err.(*ConversionError); ok && ce.Code == "E_STL_FORMAT" {
			return nil, newError("E_SPLIT_EMPTY", "模型中没有可拆分的有效三角面。", 400,
				"请确认文件包含三维网格几何，而不是空白、仅点线或全部退化的面片。")
		}
		return nil, err
	}
	faceCount := len(topo.Faces) / 3
	if faceCount == 0 {
		return nil, newError("E_SPLIT_EMPTY", "模型中没有可拆分的有效三角面。", 400, "")
	}

	// 并查集：共享一条边的三角面属于同一连通壳体（可拆解零件）。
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
		first := e.Uses[0].Fi
		for k := 1; k < len(e.Uses); k++ {
			union(first, e.Uses[k].Fi)
		}
	}

	rootToComp := make(map[int]int)
	comps := make([][]int, 0, 8)
	for fi := 0; fi < faceCount; fi++ {
		root := find(fi)
		idx, ok := rootToComp[root]
		if !ok {
			idx = len(comps)
			rootToComp[root] = idx
			comps = append(comps, nil)
		}
		comps[idx] = append(comps[idx], fi)
	}
	if len(comps) == 0 {
		return nil, newError("E_SPLIT_EMPTY", "模型中没有可拆分的零件。", 400, "")
	}
	if len(comps) > maxParts {
		return nil, newError("E_SPLIT_TOO_MANY_PARTS",
			fmt.Sprintf("模型可拆解出 %d 个独立壳体，超过单次拆分上限 %d 个。", len(comps), maxParts), 400,
			"请先在建模软件中合并过于琐碎的碎片网格后再拆分。")
	}

	emit(intPtr(28), "splitting", fmt.Sprintf("识别到 %d 个可拆解零件，开始写出零件文件", len(comps)))
	parts := make([]SplitPartInfo, 0, len(comps))
	usedNames := make(map[string]int, len(comps))
	warnings := []string{}
	// 整体联动网格（OSBPART1）与零件 STL 同步流式写出；三角面超限时只跳过整体网格。
	aw, _ := newSplitAssemblyWriter(outDir, len(comps), SplitAssemblyMaxTriangles)
	for ci, faceIdxs := range comps {
		id := fmt.Sprintf("p%04d", ci+1)
		outPath := filepath.Join(outDir, id+".stl")
		rawPart := make([]float64, 0, len(faceIdxs)*9)
		for _, fi := range faceIdxs {
			a := topo.Verts[topo.Faces[fi*3]]
			b := topo.Verts[topo.Faces[fi*3+1]]
			c := topo.Verts[topo.Faces[fi*3+2]]
			rawPart = append(rawPart,
				a[0], a[1], a[2],
				b[0], b[1], b[2],
				c[0], c[1], c[2],
			)
		}
		if err := writeSplitBinarySTL(outPath, rawPart); err != nil {
			if aw != nil {
				_ = aw.Finish()
			}
			return nil, newError("E_SPLIT_OUTPUT", "写入零件 STL 文件失败，请检查磁盘空间与权限。", 500, "")
		}
		stat, err := os.Stat(outPath)
		if err != nil {
			if aw != nil {
				_ = aw.Finish()
			}
			return nil, newError("E_SPLIT_OUTPUT", "读取拆分产物失败。", 500, "")
		}
		displayName := fmt.Sprintf("零件 %03d", ci+1)
		fileName := splitPartFileName(base, displayName, "stl", ci+1, usedNames)
		info := SplitPartInfo{
			ID: id, Index: ci+1, Name: displayName, FileName: fileName, Ext: "stl",
			Size: stat.Size(), Triangles: len(faceIdxs),
		}
		if st, ok := splitMeshStats(rawPart); ok {
			info.BBox = &st.BBox
			c := st.Centroid
			info.Centroid = &c
			info.Volume = st.Volume
			info.Area = st.Area
		}
		if aw != nil {
			aw.AddPart(ci+1, rawPart)
		}
		parts = append(parts, info)
		pct := 28 + ((ci+1)*68)/maxInt(len(comps), 1)
		emit(intPtr(pct), "splitting", fmt.Sprintf("正在写出零件 %d/%d", ci+1, len(comps)))
	}
	hasAssembly := aw != nil && aw.Finish()
	if aw != nil && aw.Overflow() {
		warnings = append(warnings, fmt.Sprintf(
			"装配体三角面超过整体联动预览上限（%d 面），已跳过整体联动网格；仍可逐件预览与下载。", SplitAssemblyMaxTriangles))
	}
	if len(comps) == 1 {
		warnings = append(warnings, "未检测到多个可拆解零件（网格是单一连通体），已输出 1 个零件文件。")
	}
	emit(intPtr(98), "finalizing", "正在整理零件列表")
	return &SplitRunData{
		SourceFormat: formatKey, SplitMode: "components", OutputExt: "stl", OutputLabel: "STL",
		Parts: parts, Warnings: warnings, TotalTriangles: faceCount, HasAssembly: hasAssembly,
	}, nil
}

/* ------------------------------- 小工具 ------------------------------- */

// splitBaseName 从源文件名取不含扩展名的展示用主体，用于拼接零件下载文件名。
func splitBaseName(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := filepath.Ext(base)
	if ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	base = splitSafeComponent(base)
	if base == "" || base == "model" {
		return "model"
	}
	return base
}

// splitSafeComponent 清洗文件名片段：替换 Windows 非法字符与控制字符，去掉首尾空白与点。
func splitSafeComponent(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == '/' || r == '*' || r == '?' || r == ':' || r == '|' || r == '<' || r == '>' {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(s, " .")
	if utf8.RuneCountInString(s) > 60 {
		runes := []rune(s)
		s = string(runes[:60])
	}
	return s
}

// splitPartFileName 生成不重复的下载文件名：<源文件主体>_<零件名>.<ext>。
func splitPartFileName(base, displayName, ext string, index int, used map[string]int) string {
	comp := splitSafeComponent(displayName)
	if comp == "" {
		comp = fmt.Sprintf("零件%03d", index)
	}
	name := base + "_" + comp + "." + ext
	key := strings.ToLower(name)
	if count := used[key]; count > 0 {
		name = fmt.Sprintf("%s_%d.%s", base+"_"+comp, count+1, ext)
		used[key] = count + 1
	} else {
		used[key] = 1
	}
	return name
}

func truncateLabel(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// writeSplitBinarySTL 把扁平三角面数组写成二进制 STL（每个顶点 float32，法向按右手定则计算）。
func writeSplitBinarySTL(path string, triangles []float64) error {
	count := len(triangles) / 9
	buf := make([]byte, 80+4+count*50)
	// 80 字节头：写入标识，便于排查产物来源（二进制 STL 不要求可打印）。
	copy(buf[:80], []byte("OpenShapeBridge assembly part"))
	binary.LittleEndian.PutUint32(buf[80:84], uint32(count))
	off := 84
	for i := 0; i < count; i++ {
		o := i * 9
		x1, y1, z1 := triangles[o], triangles[o+1], triangles[o+2]
		x2, y2, z2 := triangles[o+3], triangles[o+4], triangles[o+5]
		x3, y3, z3 := triangles[o+6], triangles[o+7], triangles[o+8]
		ux, uy, uz := x2-x1, y2-y1, z2-z1
		vx, vy, vz := x3-x1, y3-y1, z3-z1
		nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		length := math.Sqrt(nx*nx + ny*ny + nz*nz)
		if length > 0 {
			nx, ny, nz = nx/length, ny/length, nz/length
		} else {
			nx, ny, nz = 0, 0, 0
		}
		vals := [12]float64{nx, ny, nz, x1, y1, z1, x2, y2, z2, x3, y3, z3}
		for k, v := range vals {
			binary.LittleEndian.PutUint32(buf[off+k*4:], math.Float32bits(float32(v)))
		}
		// 属性字节数（0）
		binary.LittleEndian.PutUint16(buf[off+48:], 0)
		off += 50
	}
	return os.WriteFile(path, buf, 0o644)
}

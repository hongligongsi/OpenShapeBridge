// 本文件是 OpenShapeBridge 的核心算法：把 STL 三角网格写成 STEP AP214（AUTOMOTIVE_DESIGN）的 B-Rep 文本。
//
// 它分为三段，按一个任务的实际执行顺序排列：
//
//  1. 数值 / 向量工具（fmtStepReal、escStepString、sub3 / dot3 / cross3 …）
//     负责把 float64 与字符串变成下游 CAD 软件能接受的 STEP 文本形式。
//
//  2. 网格预处理（BuildMeshTopology）
//     把「每 9 个 float64 一个三角面」的原始坐标整理成共享顶点的拓扑：焊接重合顶点、
//     丢掉退化面、建边表，并据此判定网格是不是封闭流形。这一步的结论直接决定输出
//     MANIFOLD_SOLID_BREP（实体）还是 OPEN_SHELL（壳体）。
//
//  3. 流式写出（WriteFacetedStep）
//     先做共面合并（见 coplanar.go）减少面数，再预分配全部 STEP 实体编号，最后按
//     HEADER → 产品上下文 → 顶点 → 面 → 边 → 环 的顺序流式写盘。全部写出过程中
//     同步计算 SHA-256，不把整个文件攒在内存里。
//
// 与 Node 版 server/engine/step-writer.mjs 的关系：算法逐项对齐（同样的量化容差、同样的
// 实体结构），但 Go 版多了共面合并与流式写出。两版输出的 STEP 在 OpenCascade 回读下等价。
//
// 阅读建议：先看 BuildMeshTopology 理解「边被两个面以相反方向使用 = 封闭」这个判定，
// 再看 WriteFacetedStep 里「实体编号预分配」那段注释，之后其余代码都是机械的格式化输出。
package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

/* ------------------------------------------------------------------ *
 *  数值 / 向量工具（与 Node 版 step-writer.mjs 逐项对齐）
 * ------------------------------------------------------------------ */

// fmtStepReal 把一个 float64 格式化成 STEP 实数的字符串形式。
//
// STEP 标准要求实数字面量必须带小数点（"1" 不合法，"1.0" 才合法），而部分 CAD 软件对
// "-0.0" 和科学计数法（"1E-7"）的兼容性很差，所以这里做了四层处理：
//   - NaN / ±Inf 一律写成 0：它们来自退化三角形的法向计算，没有几何意义，写进去只会让文件无法解析。
//   - 绝对值小于 1e-10 的数视为 0：吸收浮点噪声，避免出现 "-0.000000" 这种难看又可能被拒的值。
//   - 固定 6 位小数后再去掉尾随 0：精度对毫米级模型足够（1e-6 mm），同时文件体积最小。
//     注意 TrimRight 可能把 "1." 这种只剩小数点的情况留到最后，所以末尾再补一个 0。
//   - 最终结果若是 "-0.0" 则改成 "0.0"。
//
// 输入 value 可以是任意 float64（包括 NaN 与 Inf），本函数保证返回值总是一个合法的 STEP 实数字面量。
func fmtStepReal(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		value = 0
	}
	if math.Abs(value) < 1e-10 {
		value = 0
	}
	s := strconv.FormatFloat(value, 'f', 6, 64)
	s = strings.TrimRight(s, "0")
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	if s == "-0.0" {
		return "0.0"
	}
	return s
}

// escStepString 把任意字符串转义成可以安全放进 STEP 单引号字符串字面量的形式。
//
// STEP 字符串用单引号包裹，内部的单引号要双写（''）表示转义；此外 STEP 文件的
// HEADER 段按标准只允许 ASCII 可打印字符，所以非 ASCII 字符（中文文件名、控制字符等）
// 一律替换成下划线。中文文件名在下载时仍会保留（由 HTTP 层的 downloadName 负责），
// 这里只是为了保证文件本身能被严格的解析器读入。
func escStepString(value string) string {
	value = strings.ReplaceAll(value, "'", "''")
	var b strings.Builder
	for _, r := range value {
		if r >= 0x20 && r <= 0x7e {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// safeStepProductName 由用户上传的文件名推导一个可写入 STEP 的 ASCII 产品名（PRODUCT 实体的 name 与 id）。
//
// 处理规则：去掉扩展名 → 只保留字母、数字、点、下划线、空格、连字符 → 连续空白折叠成单个下划线 →
// 截断到 60 字符（PRODUCT id 过长会被某些软件截断显示）→ 全部被过滤掉时回落到 "model"。
// 注意它比 escStepString 更严格：这里直接丢弃不合规字符而不是替换，因为产品名会显示在 CAD 的
// 模型树里，一串下划点比没有更难看。
func safeStepProductName(filename string) string {
	base := filename
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	var b strings.Builder
	for _, r := range base {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == ' ' || r == '-' {
			b.WriteRune(r)
		}
	}
	ascii := strings.Join(strings.Fields(strings.TrimSpace(b.String())), "_")
	if len(ascii) > 60 {
		ascii = ascii[:60]
	}
	if ascii == "" {
		return "model"
	}
	return ascii
}

// jsRound 是「四舍五入到最近整数」：floor(v + 0.5)。
// 之所以叫 jsRound 而不是 round：它刻意与 JavaScript 的 Math.round 语义一致（.5 向正无穷方向进位），
// 而 Go 1.10+ 的 math.Round 是「半个向远离零方向」，两者只在负数的 .5 处不同。
// 顶点量化（BuildMeshTopology 的 vertexID）必须与 Node 版得到相同的整数格坐标，否则同一 STL
// 在两版后端会焊出不同的顶点数，所以这里不能用 math.Round。
func jsRound(v float64) int64 { return int64(math.Floor(v + 0.5)) }

// sub3 返回 a - b（三维向量）。顶点与边方向都用 [3]float64 表示，避免引入向量库依赖。
func sub3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]}
}

// dot3 返回 a · b（点积）。
func dot3(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

// cross3 返回 a × b（叉积）。用于从三角形的两条边算面法向，以及从两个方向算平面的参考方向。
func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

// normalize3 返回 v 的单位向量。零向量没有方向，返回零向量本身（把长度当作 1 避免除零），
// 调用方若需要判断零向量应自行检查原向量长度。
func normalize3(v [3]float64) [3]float64 {
	len := math.Hypot(math.Hypot(v[0], v[1]), v[2])
	if len == 0 {
		len = 1
	}
	return [3]float64{v[0] / len, v[1] / len, v[2] / len}
}

/* ------------------------------------------------------------------ *
 *  网格预处理：焊点、去退化面、建立边拓扑
 * ------------------------------------------------------------------ */

// EdgeUse 记录「某一个三角面以某个方向使用了这条边」。
//   - Fi 是面的下标（faces 切片中每 3 个 uint32 为一个面，Fi 对应第 Fi 组）。
//   - Dir 是 +1 表示该面按 A→B 方向走过这条边，-1 表示按 B→A。封闭流形的判定就靠它：
//     一条边恰好被两个面使用、且方向相反，说明两个面在这条边上「背靠背」地接上了。
type EdgeUse struct {
	Fi  int
	Dir int
}

// Edge 是网格里的一条无向边（已按顶点下标升序归一化，A < B）。
// Uses 按出现顺序记录所有使用它的面；len(Uses) 为 1 是开放边，为 2 是正常的内部边，≥3 是非流形边。
type Edge struct {
	A    int
	B    int
	Uses []EdgeUse
}

// MeshStats 是网格质量的统计数据，会原样放进任务结果的 sourceStats 字段展示给前端。
// 各字段含义：
//   - Triangles / Vertices / Edges：去退化后仍然有效的三角面数、焊接后的顶点数、边数。
//   - Dropped：因顶点重合（a==b、b==c 或 a==c）而被丢弃的退化三角面数。
//   - OpenEdges：只被一个面使用的边——网格在这里有「洞」。
//   - NonManifoldEdges：被三个及以上面使用的边——比如三个面共用一条边（T 形接缝）。
//   - InconsistentEdges：被两个面使用但方向相同的边——两个面的法向不一致（有一面翻反了）。
//
// OpenEdges、NonManifoldEdges、InconsistentEdges 三者任一不为 0，网格就不是封闭流形，
// 输出会退化为 OPEN_SHELL（曲面壳体）并附带质量提示。
type MeshStats struct {
	Triangles         int `json:"triangles"`
	Vertices          int `json:"vertices"`
	Edges             int `json:"edges"`
	Dropped           int `json:"dropped"`
	OpenEdges         int `json:"openEdges"`
	NonManifoldEdges  int `json:"nonManifoldEdges"`
	InconsistentEdges int `json:"inconsistentEdges"`
}

// Topology 是 BuildMeshTopology 的产出，也是共面合并与 STEP 写出的共同输入。
//   - Verts：焊接后的顶点坐标表，下标即顶点 id。
//   - Faces：每 3 个 uint32 为一个三角面的三个顶点 id（已去掉退化面）。
//   - Edges：全部无向边及其使用记录。
//   - Closed：是否为封闭流形（见 MeshStats 的判定条件）。
//   - Stats：上面这些数量的汇总，用于展示与诊断。
type Topology struct {
	Verts  [][3]float64
	Faces  []uint32
	Edges  []Edge
	Closed bool
	Stats  MeshStats
}

// edgeKey 由一条边的两个顶点下标生成 map 用的 uint64 键：把较小的下标放在高 32 位。
// 边是无向的，(a,b) 与 (b,a) 必须落到同一个键上，所以先排序再打包。
// 用整数键而不是 "a,b" 字符串：一个百万面的网格有约 150 万条边，字符串拼接 + 哈希的开销
// 在这里非常可观，整数键快一个数量级。
func edgeKey(a, b int) uint64 {
	if a > b {
		a, b = b, a
	}
	return (uint64(uint32(a)) << 32) | uint64(uint32(b))
}

// BuildMeshTopology 把原始三角面整理成共享顶点的拓扑结构，并判断是否为封闭流形。
//
// 输入 raw 是 ParseSTL 的产出：每 9 个 float64 为一个三角面的三个顶点 (x,y,z)，已经按单位换算为毫米。
// 一个三角面都没有、或全部是退化面时返回 E_STL_FORMAT 错误（这两种情况下不可能重建任何实体）。
//
// 算法分四步：
//
//  1. 算包围盒，得到对角线长度 diag。量化容差 tol = diag × 5e-7（下限 1e-9）——这是相对精度，
//     与模型尺度无关：一个 1000 mm 的零件容差约 0.5 μm，一个 10 mm 的零件约 5 nm，都远小于
//     任何 CAD 导出的浮点误差，又不会把真正不同的两个顶点焊到一起。
//
//  2. 顶点焊接：每个顶点坐标除以 tol 后四舍五入到整数格，格坐标相同的视为同一个顶点。
//     STL 不共享顶点索引（每个三角面独立写三个坐标），同一个几何点在不同三角面里坐标有微小差异，
//     不焊接的话每条边都会被判定为「开放边」，网格永远不封闭。
//
//  3. 去退化面：三个顶点焊接后如果有任意两个相同，这个三角形面积为零，丢弃并计数。
//
//  4. 建边表并统计：对每个面的三条有向边 (a→b, b→c, c→a) 登记「哪个面、朝哪个方向」使用了它，
//     然后按 Uses 的数量与方向分类计数（见 Edge 与 MeshStats 的说明）。
//
// 性能：整个过程是 O(面数)，内存主要花在顶点 map 与边 map 上；百万面网格约几百 MB，
// 这也是 MaxSTLTriangles 上限存在的原因。
func BuildMeshTopology(raw []float64) (*Topology, error) {
	rawCount := len(raw) / 9
	if rawCount == 0 {
		return nil, newError("E_STL_FORMAT", "STL 中没有可转换的三角面。", 400, "")
	}

	minX, minY, minZ := math.Inf(1), math.Inf(1), math.Inf(1)
	maxX, maxY, maxZ := math.Inf(-1), math.Inf(-1), math.Inf(-1)
	for i := 0; i < rawCount; i++ {
		for v := 0; v < 3; v++ {
			o := i*9 + v*3
			x, y, z := raw[o], raw[o+1], raw[o+2]
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
			if z < minZ {
				minZ = z
			}
			if z > maxZ {
				maxZ = z
			}
		}
	}
	diag := math.Hypot(math.Hypot(maxX-minX, maxY-minY), maxZ-minZ) // 三轴包围盒对角线
	if diag == 0 {
		diag = 1 // 单点或完全平坦的退化模型：给个非零值避免 tol 为 0 导致除零
	}
	tol := math.Max(diag*5e-7, 1e-9)

	// vertexMap：量化格坐标 → 顶点 id。第一次遇到的格坐标分配新 id，之后相同格坐标直接复用。
	// 注意 verts 里存的是「第一次遇到时的原始坐标」而不是格中心：焊接只是让它们共享 id，
	// 坐标本身不动，这样输出几何与源文件一致（误差不超过 tol）。
	vertexMap := make(map[string]int, rawCount)
	verts := make([][3]float64, 0, rawCount/2)
	faces := make([]uint32, 0, rawCount*3)
	dropped := 0

	vertexID := func(x, y, z float64) int {
		key := fmt.Sprintf("%d,%d,%d", jsRound(x/tol), jsRound(y/tol), jsRound(z/tol))
		if id, ok := vertexMap[key]; ok {
			return id
		}
		id := len(verts)
		vertexMap[key] = id
		verts = append(verts, [3]float64{x, y, z})
		return id
	}

	for i := 0; i < rawCount; i++ {
		o := i * 9
		a := vertexID(raw[o], raw[o+1], raw[o+2])
		b := vertexID(raw[o+3], raw[o+4], raw[o+5])
		c := vertexID(raw[o+6], raw[o+7], raw[o+8])
		// 三个顶点焊接后任意两个相同 → 面积为零的退化面，无法构成 B-Rep 面，丢弃。
		if a == b || b == c || a == c {
			dropped++
			continue
		}
		faces = append(faces, uint32(a), uint32(b), uint32(c))
	}
	if len(faces) == 0 {
		return nil, newError("E_STL_FORMAT", "STL 中只有退化三角面，无法重建实体。", 400, "")
	}

	// 边表：键为排序后的顶点对，Uses 记录「哪个面、朝哪个方向」使用了这条边。
	// 每个面按顶点顺序走三条有向边 (a→b, b→c, c→a)，方向由顶点下标大小决定（小→大 为 +1），
	// 这样两个相邻面若法向一致，它们对公共边的遍历方向必然相反（一个 +1 一个 -1）。
	edgeMap := make(map[uint64]int, len(faces)/2)
	edges := make([]Edge, 0, len(faces)/2)
	faceCount := len(faces) / 3
	for fi := 0; fi < faceCount; fi++ {
		a, b, c := int(faces[fi*3]), int(faces[fi*3+1]), int(faces[fi*3+2])
		pairs := [][2]int{{a, b}, {b, c}, {c, a}}
		for _, p := range pairs {
			u, v := p[0], p[1]
			key := edgeKey(u, v)
			ei, ok := edgeMap[key]
			if !ok {
				ei = len(edges)
				edgeMap[key] = ei
				edges = append(edges, Edge{A: minInt(u, v), B: maxInt(u, v)})
			}
			dir := -1
			if u < v {
				dir = 1
			}
			edges[ei].Uses = append(edges[ei].Uses, EdgeUse{Fi: fi, Dir: dir})
		}
	}

	// 按「被几个面使用」给每条边分类：
	//   1 个 → 开放边（有洞）；2 个且方向相同 → 法向不一致（有面翻反）；≥3 个 → 非流形。
	// 三类都为 0 才是封闭流形。注意方向不一致的面并不阻止写出，只是降级为壳体。
	openEdges, nonManifoldEdges, inconsistentEdges := 0, 0, 0
	for _, e := range edges {
		switch len(e.Uses) {
		case 1:
			openEdges++
		case 2:
			if e.Uses[0].Dir == e.Uses[1].Dir {
				inconsistentEdges++
			}
		default:
			nonManifoldEdges++
		}
	}
	closed := openEdges == 0 && nonManifoldEdges == 0 && inconsistentEdges == 0

	return &Topology{
		Verts:  verts,
		Faces:  faces,
		Edges:  edges,
		Closed: closed,
		Stats: MeshStats{
			Triangles:         faceCount,
			Vertices:          len(verts),
			Edges:             len(edges),
			Dropped:           dropped,
			OpenEdges:         openEdges,
			NonManifoldEdges:  nonManifoldEdges,
			InconsistentEdges: inconsistentEdges,
		},
	}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

/* ------------------------------------------------------------------ *
 *  流式 STEP 写出
 * ------------------------------------------------------------------ */

// StepWriteResult 是写出结果的统计信息。
type StepWriteResult struct {
	Bytes          int64         `json:"bytes"`
	SHA256         string        `json:"sha256"`
	Closed         bool          `json:"closed"`
	Representation string        `json:"representation"`
	Entities       int           `json:"entities"`
	Mesh           MeshStats     `json:"mesh"`
	Coplanar       CoplanarStats `json:"coplanar"`
	UnitScale      float64       `json:"unitScale"`
	OutputUnit     string        `json:"outputUnit"`
}

type stepLineWriter struct {
	w     io.Writer
	buf   []byte
	bytes int64
}

func (lw *stepLineWriter) line(s string) error {
	lw.buf = append(lw.buf, s...)
	lw.buf = append(lw.buf, '\n')
	if len(lw.buf) >= 512*1024 {
		return lw.flush()
	}
	return nil
}

func (lw *stepLineWriter) flush() error {
	if len(lw.buf) == 0 {
		return nil
	}
	n, err := lw.w.Write(lw.buf)
	lw.bytes += int64(n)
	lw.buf = lw.buf[:0]
	return err
}

// faceIDs 保存每个平面片的 STEP 实体编号（不含原点与参考方向：二者直接复用顶点和边的实体）。
// 一个平面片可能含外环与若干内环，因此 bound / loop / oe 均为按环存储的切片。
type faceIDs struct {
	dn, ax, plane, face int
	loops, bounds       []int
	oe                  [][]int
}

// edgeIDs 保存每条边的 STEP 实体编号；起点复用顶点 CARTESIAN_POINT，不重复写点。
type edgeIDs struct {
	dn, vec, line, curve int
}

// WriteFacetedStep 把 STL 网格写成 STEP AP214（AUTOMOTIVE_DESIGN）文件。
// 封闭网格输出 ADVANCED_BREP_SHAPE_REPRESENTATION + MANIFOLD_SOLID_BREP + CLOSED_SHELL；
// 开放网格输出 MANIFOLD_SURFACE_SHAPE_REPRESENTATION + SHELL_BASED_SURFACE_MODEL + OPEN_SHELL。
// 相邻共面三角面先合并为多边形 ADVANCED_FACE（见 coplanar.go），减少片内边与重复平面定义；
// 边为携带 3D 直线几何的 EDGE_CURVE，不写可选的 PCURVE 参数曲线（可由 3D 边线重算参数），
// 并复用顶点、边的实体，保证 OpenCascade / SolidWorks 等下游能读回封闭实体。
func WriteFacetedStep(rawTriangles []float64, outputPath, productName string,
	unitScale float64, onProgress func(int, string)) (*StepWriteResult, error) {

	if outputPath == "" {
		return nil, fmt.Errorf("WriteFacetedStep: outputPath is required")
	}
	if onProgress == nil {
		onProgress = func(int, string) {}
	}
	if !math.IsNaN(unitScale) && !math.IsInf(unitScale, 0) && unitScale > 0 {
		// 保持传入系数
	} else {
		unitScale = 1
	}
	// 源 STL 坐标按用户声明的单位换算为毫米后，再统一建拓扑与写出 STEP。
	scaled := rawTriangles
	if unitScale != 1 {
		scaled = make([]float64, len(rawTriangles))
		for i, v := range rawTriangles {
			scaled[i] = v * unitScale
		}
	}
	mesh, err := BuildMeshTopology(scaled)
	if err != nil {
		return nil, err
	}
	plan := PlanCoplanarFaces(mesh, meshDiagonal(mesh.Verts))
	verts, edges := mesh.Verts, mesh.Edges
	keptVerts, keptEdges := plan.KeptVerts, plan.KeptEdges
	closed := mesh.Closed
	faceCount := len(plan.Faces)
	name := safeStepProductName(productName)

	// —— 实体编号预分配：STEP 允许实体以任意顺序出现，先分配编号让流式写出无需回填。 ——
	nextID := 0
	alloc := func() int { nextID++; return nextID }
	top := make(map[string]int, 24)
	for _, key := range []string{
		"appCtx", "appProto", "prodCtx", "prod", "pdf", "pdCtx", "pd", "pds", "sdr", "rep",
		"shape", "shell", "axis", "ctx", "len", "ang", "solidAng", "unc",
		"oP", "oZ", "oX",
	} {
		top[key] = alloc()
	}
	vPoint := make([]int, len(keptVerts))
	vVertex := make([]int, len(keptVerts))
	for i := range keptVerts {
		vPoint[i] = alloc()
		vVertex[i] = alloc()
	}
	// 边与面片编号先分配好，面片才能引用边方向做平面参考方向（STEP 实体可任意顺序出现）。
	ed := make([]edgeIDs, len(keptEdges))
	for i := range keptEdges {
		ed[i] = edgeIDs{dn: alloc(), vec: alloc(), line: alloc(), curve: alloc()}
	}
	f := make([]faceIDs, faceCount)
	for i, patch := range plan.Faces {
		o := faceIDs{
			dn: alloc(), ax: alloc(), plane: alloc(), face: alloc(),
			loops:  make([]int, len(patch.Loops)),
			bounds: make([]int, len(patch.Loops)),
			oe:     make([][]int, len(patch.Loops)),
		}
		for li, loop := range patch.Loops {
			o.loops[li] = alloc()
			o.bounds[li] = alloc()
			o.oe[li] = make([]int, len(loop))
			for j := range loop {
				o.oe[li][j] = alloc()
			}
		}
		f[i] = o
	}

	// —— 文件写出基础设施：批量写入 + 增量 SHA-256，避免为几十万面拼一个巨大字符串。 ——
	file, err := os.OpenFile(outputPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	hasher := sha256.New()
	lw := &stepLineWriter{w: io.MultiWriter(file, hasher)}
	write := func(format string, args ...any) error {
		return lw.line(fmt.Sprintf(format, args...))
	}
	check := func(err error) error { return err }

	defer func() {
		if file != nil {
			_ = file.Close()
		}
	}()

	// —— HEADER：明确 AP214 与毫米单位 ——
	stmts := []string{
		"ISO-10303-21;",
		"HEADER;",
		"FILE_DESCRIPTION(('STEP AP214 faceted B-rep exported by OpenShapeBridge STP'),'2;1');",
		fmt.Sprintf("FILE_NAME('%s.stp','%s',('OpenShapeBridge STP'),('Local user'),'OpenShapeBridge STP 1.0','OpenShapeBridge STP','');",
			escStepString(name), time.Now().UTC().Format("2006-01-02T15:04:05")),
		"FILE_SCHEMA(('AUTOMOTIVE_DESIGN { 1 0 10303 214 1 1 1 1 }'));",
		"ENDSEC;",
		"DATA;",
	}
	for _, s := range stmts {
		if err := check(lw.line(s)); err != nil {
			return nil, err
		}
	}

	// —— 产品与表示上下文 ——
	contextLines := []string{
		fmt.Sprintf("#%d=APPLICATION_CONTEXT('core data for automotive mechanical design processes');", top["appCtx"]),
		fmt.Sprintf("#%d=APPLICATION_PROTOCOL_DEFINITION('international standard','automotive_design',2000,#%d);", top["appProto"], top["appCtx"]),
		fmt.Sprintf("#%d=PRODUCT_CONTEXT('',#%d,'mechanical');", top["prodCtx"], top["appCtx"]),
		fmt.Sprintf("#%d=PRODUCT('%s','%s','',(#%d));", top["prod"], name, name, top["prodCtx"]),
		fmt.Sprintf("#%d=PRODUCT_DEFINITION_FORMATION('','',#%d);", top["pdf"], top["prod"]),
		fmt.Sprintf("#%d=PRODUCT_DEFINITION_CONTEXT('part definition',#%d,'design');", top["pdCtx"], top["appCtx"]),
		fmt.Sprintf("#%d=PRODUCT_DEFINITION('design','',#%d,#%d);", top["pd"], top["pdf"], top["pdCtx"]),
		fmt.Sprintf("#%d=PRODUCT_DEFINITION_SHAPE('','',#%d);", top["pds"], top["pd"]),
		fmt.Sprintf("#%d=SHAPE_DEFINITION_REPRESENTATION(#%d,#%d);", top["sdr"], top["pds"], top["rep"]),
	}
	if closed {
		contextLines = append(contextLines,
			fmt.Sprintf("#%d=ADVANCED_BREP_SHAPE_REPRESENTATION('%s',(#%d,#%d),#%d);", top["rep"], name, top["shape"], top["axis"], top["ctx"]),
			fmt.Sprintf("#%d=MANIFOLD_SOLID_BREP('',#%d);", top["shape"], top["shell"]),
		)
	} else {
		contextLines = append(contextLines,
			fmt.Sprintf("#%d=MANIFOLD_SURFACE_SHAPE_REPRESENTATION('%s',(#%d,#%d),#%d);", top["rep"], name, top["shape"], top["axis"], top["ctx"]),
			fmt.Sprintf("#%d=SHELL_BASED_SURFACE_MODEL('',(#%d));", top["shape"], top["shell"]),
		)
	}
	contextLines = append(contextLines,
		fmt.Sprintf("#%d=(GEOMETRIC_REPRESENTATION_CONTEXT(3) GLOBAL_UNCERTAINTY_ASSIGNED_CONTEXT((#%d)) GLOBAL_UNIT_ASSIGNED_CONTEXT((#%d,#%d,#%d)) REPRESENTATION_CONTEXT('Context3D','3D Context with UNIT and UNCERTAINTY'));",
			top["ctx"], top["unc"], top["len"], top["ang"], top["solidAng"]),
		fmt.Sprintf("#%d=(LENGTH_UNIT() NAMED_UNIT(*) SI_UNIT(.MILLI.,.METRE.));", top["len"]),
		fmt.Sprintf("#%d=(NAMED_UNIT(*) PLANE_ANGLE_UNIT() SI_UNIT($,.RADIAN.));", top["ang"]),
		fmt.Sprintf("#%d=(NAMED_UNIT(*) SI_UNIT($,.STERADIAN.) SOLID_ANGLE_UNIT());", top["solidAng"]),
		fmt.Sprintf("#%d=UNCERTAINTY_MEASURE_WITH_UNIT(LENGTH_MEASURE(1.0E-5),#%d,'distance_accuracy_value','confusion accuracy');", top["unc"], top["len"]),
		fmt.Sprintf("#%d=CARTESIAN_POINT('',(0.0,0.0,0.0));", top["oP"]),
		fmt.Sprintf("#%d=DIRECTION('',(0.0,0.0,1.0));", top["oZ"]),
		fmt.Sprintf("#%d=DIRECTION('',(1.0,0.0,0.0));", top["oX"]),
		fmt.Sprintf("#%d=AXIS2_PLACEMENT_3D('',#%d,#%d,#%d);", top["axis"], top["oP"], top["oZ"], top["oX"]),
	)
	for _, s := range contextLines {
		if err := check(lw.line(s)); err != nil {
			return nil, err
		}
	}
	faceRefs := make([]string, faceCount)
	for i := 0; i < faceCount; i++ {
		faceRefs[i] = fmt.Sprintf("#%d", f[i].face)
	}
	shellKeyword := "CLOSED_SHELL"
	if !closed {
		shellKeyword = "OPEN_SHELL"
	}
	if err := check(write("#%d=%s('',(%s));", top["shell"], shellKeyword, strings.Join(faceRefs, ","))); err != nil {
		return nil, err
	}

	// —— 顶点：只写出仍被边界边引用的顶点 ——
	for i, orig := range keptVerts {
		p := verts[orig]
		if err := check(write("#%d=CARTESIAN_POINT('',(%s,%s,%s));",
			vPoint[i], fmtStepReal(p[0]), fmtStepReal(p[1]), fmtStepReal(p[2]))); err != nil {
			return nil, err
		}
		if err := check(write("#%d=VERTEX_POINT('',#%d);", vVertex[i], vPoint[i])); err != nil {
			return nil, err
		}
	}

	// —— 每个平面片的平面：原点复用首个边界顶点 CARTESIAN_POINT，参考方向复用首条边界边的方向 ——
	for i, patch := range plan.Faces {
		first := patch.Loops[0][0]
		normal := patch.Normal
		// 首条边界边的方向必在平面内且与法向垂直，可直接作为平面参考方向。
		refEdge := ed[plan.EdgeLocal[first.EI]]
		o := f[i]
		lines := []string{
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.dn, fmtStepReal(normal[0]), fmtStepReal(normal[1]), fmtStepReal(normal[2])),
			fmt.Sprintf("#%d=AXIS2_PLACEMENT_3D('',#%d,#%d,#%d);", o.ax, vPoint[plan.VertLocal[first.From]], o.dn, refEdge.dn),
			fmt.Sprintf("#%d=PLANE('',#%d);", o.plane, o.ax),
		}
		for _, s := range lines {
			if err := check(lw.line(s)); err != nil {
				return nil, err
			}
		}
	}
	onProgress(45, "正在写入 STEP 曲面片")
	if err := check(lw.flush()); err != nil {
		return nil, err
	}

	// —— 边：只写出平面片边界上的边，3D 直线几何直接挂在 EDGE_CURVE 上 ——
	for i, origEI := range keptEdges {
		edge := edges[origEI]
		o := ed[i]
		va, vb := plan.VertLocal[edge.A], plan.VertLocal[edge.B]
		A, B := verts[edge.A], verts[edge.B]
		dir := normalize3(sub3(B, A))
		lines := []string{
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.dn, fmtStepReal(dir[0]), fmtStepReal(dir[1]), fmtStepReal(dir[2])),
			fmt.Sprintf("#%d=VECTOR('',#%d,1.0);", o.vec, o.dn),
			// 起点直接引用顶点坐标点，终点由 EDGE_CURVE 的顶点引用给出。
			fmt.Sprintf("#%d=LINE('',#%d,#%d);", o.line, vPoint[va], o.vec),
			fmt.Sprintf("#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);", o.curve, vVertex[va], vVertex[vb], o.line),
		}
		for _, s := range lines {
			if err := check(lw.line(s)); err != nil {
				return nil, err
			}
		}
	}
	onProgress(68, "正在缝合面片拓扑")
	if err := check(lw.flush()); err != nil {
		return nil, err
	}

	// —— 每个平面片的有向边环（外环 + 孔洞内环）与 ADVANCED_FACE ——
	for fi, patch := range plan.Faces {
		o := f[fi]
		boundRefs := make([]string, len(patch.Loops))
		for li, loop := range patch.Loops {
			oeRefs := make([]string, len(loop))
			for j, de := range loop {
				curve := ed[plan.EdgeLocal[de.EI]].curve
				flag := ".F."
				if de.From == edges[de.EI].A {
					flag = ".T."
				}
				if err := check(write("#%d=ORIENTED_EDGE('',*,*,#%d,%s);", o.oe[li][j], curve, flag)); err != nil {
					return nil, err
				}
				oeRefs[j] = fmt.Sprintf("#%d", o.oe[li][j])
			}
			if err := check(write("#%d=EDGE_LOOP('',(%s));", o.loops[li], strings.Join(oeRefs, ","))); err != nil {
				return nil, err
			}
			// 外环为 .T.，内环（孔洞）为 .F.。
			orientation := ".F."
			if li == 0 {
				orientation = ".T."
			}
			if err := check(write("#%d=FACE_BOUND('',#%d,%s);", o.bounds[li], o.loops[li], orientation)); err != nil {
				return nil, err
			}
			boundRefs[li] = fmt.Sprintf("#%d", o.bounds[li])
		}
		if err := check(write("#%d=ADVANCED_FACE('',(%s),#%d,.T.);",
			o.face, strings.Join(boundRefs, ","), o.plane)); err != nil {
			return nil, err
		}
		// 每 5000 面刷新一次缓冲，避免大文件占用过多内存，也让进度更平滑。
		if fi > 0 && fi%5000 == 0 {
			if err := check(lw.flush()); err != nil {
				return nil, err
			}
			pct := 68 + minInt(27, int(float64(fi)/float64(faceCount)*27))
			onProgress(pct, "正在生成 STEP 实体")
		}
	}

	if err := check(lw.line("ENDSEC;")); err != nil {
		return nil, err
	}
	if err := check(lw.line("END-ISO-10303-21;")); err != nil {
		return nil, err
	}
	if err := check(lw.flush()); err != nil {
		return nil, err
	}
	if err := file.Sync(); err != nil {
		return nil, err
	}

	representation := "surface"
	if closed {
		representation = "solid"
	}
	return &StepWriteResult{
		Bytes:          lw.bytes,
		SHA256:         hex.EncodeToString(hasher.Sum(nil)),
		Closed:         closed,
		Representation: representation,
		Entities:       nextID,
		Mesh:           mesh.Stats,
		Coplanar:       plan.Stats,
		UnitScale:      unitScale,
		OutputUnit:     OutputUnit,
	}, nil
}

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
//   - 固定 9 位小数后再去掉尾随 0：坐标精度从 1e-6 mm 提升到 1e-9 mm，
//     让微小特征、单位换算后的小坐标与大坐标上的精细面不因写出舍入而失真；
//     由于整数部分直接输出、尾随 0 被裁掉，普通毫米坐标的文件体积几乎不变。
//     注意 TrimRight 可能把 "1." 这种只剩小数点的情况留到最后，所以末尾再补一个 0。
//   - 最终结果若是 "-0.0" 则改成 "0.0"。
//
// 输入 value 可以是任意 float64（包括 NaN 与 Inf），本函数保证返回值总是一个合法的 STEP 实数字面量。
func fmtStepReal(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		value = 0
	}
	if math.Abs(value) < 1e-12 {
		value = 0
	}
	s := strconv.FormatFloat(value, 'f', 9, 64)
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
// STEP 字符串用单引号包裹，内部的单引号要双写（”）表示转义；此外 STEP 文件的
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

// orthogonalRef 把候选方向投影到与 normal 垂直的平面上并归一化，用作 STEP 平面的参考方向。
// 若候选恰好与法向平行（退化情况），换一个与法向不平行的基轴做叉积兜底。
func orthogonalRef(normal, candidate [3]float64) [3]float64 {
	p := dot3(candidate, normal)
	r := [3]float64{candidate[0] - p*normal[0], candidate[1] - p*normal[1], candidate[2] - p*normal[2]}
	if math.Hypot(math.Hypot(r[0], r[1]), r[2]) < 1e-6 {
		r = cross3(normal, [3]float64{0, 0, 1})
		if math.Hypot(math.Hypot(r[0], r[1]), r[2]) < 0.1 {
			r = cross3(normal, [3]float64{1, 0, 0})
		}
	}
	return normalize3(r)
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
	Triangles         int  `json:"triangles"`
	Vertices          int  `json:"vertices"`
	Edges             int  `json:"edges"`
	Dropped           int  `json:"dropped"`
	OpenEdges         int  `json:"openEdges"`
	NonManifoldEdges  int  `json:"nonManifoldEdges"`
	InconsistentEdges int  `json:"inconsistentEdges"`
	// 经一致性修复翻转的三角面数（仅在封闭流形候选上执行，见 repairOrientation）。
	RepairedFaces int `json:"repairedFaces"`
	// 整体法向朝内时是否已自动翻转为朝外，保证 STEP 实体的有向体积为正。
	InvertedCorrected bool `json:"invertedCorrected"`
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

// cellKey 是空间哈希的三维整数格坐标。与原来的字符串键相比，[3]int64 不产生任何堆分配，
// 百万面网格的焊点阶段因此比 fmt.Sprintf 更快。
type cellKey [3]int64

// BuildMeshTopology 把原始三角面整理成共享顶点的拓扑结构，并判断是否为封闭流形。
//
// 输入 raw 是 ParseSTL 的产出：每 9 个 float64 为一个三角面的三个顶点 (x,y,z)，已经按单位换算为毫米。
// 一个三角面都没有、或全部是退化面时返回 E_STL_FORMAT 错误（这两种情况下不可能重建任何实体）。
//
// 算法分六步：
//
//  1. 算包围盒，得到对角线长度 diag。焊接容差 tol = diag × 5e-7（下限 1e-9）——这是相对精度，
//     与模型尺度无关：一个 1000 mm 的零件容差约 0.5 μm，一个 10 mm 的零件约 5 nm。
//
//  2. 容差感知的顶点焊接：先按 tol 求整数格坐标，再搜索该格及相邻 26 格中距离 ≤ tol 的最近顶点。
//     相比「只用单格量化键」，这消除了两个本应重合的点恰好落在格子分界线两侧而被拆成两个顶点的
//     经典缺陷（在带 float32 导出噪声的真实 STL 上尤其常见，会造成大量假开放边）。
//     每个顶点类保存所有成员坐标的累加和，最后取质心作为输出坐标，比「取第一个遇到的坐标」更准确。
//
//  3. 去退化面：焊接后顶点重复，或三角形高度 ≤ tol（细长零厚度面）时丢弃并计数。
//
//  4. 建边表并统计开放边、非流形边与法向不一致边。
//
//  5. 对「仅存在少量法向不一致边」的封闭候选做朝向一致性修复（BFS 传播），并统一为外朝向。
//     这一步能把常见导出器造成的个别反向三角面修好，避免整件模型降级为曲面壳体。
//
// 性能：整个过程 O(面数)，内存主要在顶点 map 与边 map；百万面网格约几百 MB，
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

	// cells 保存「首次落入某格」的顶点 id 列表；查找时看邻近 27 格，插入时只需放进自己的格。
	// 因为格边长就是 tol，任何各轴差 ≤ tol 的两个点，其格坐标各轴之差必然 ≤ 1，27 格搜索是完备的。
	// 焊接判据用切比雪夫距离（每轴差 ≤ tol）而非欧氏距离 ≤ tol：这与原「量化到边长 tol 的格」
	// 所表达的容差语义一致（各轴独立允许 tol 的导出误差），又能彻底消除格边界处把同一点拆成两点的缺陷。
	cells := make(map[cellKey][]int, rawCount/2)
	verts := make([][3]float64, 0, rawCount/2)
	sums := make([][3]float64, 0, rawCount/2)
	counts := make([]int, 0, rawCount/2)
	faces := make([]uint32, 0, rawCount*3)
	dropped := 0

	vertexID := func(x, y, z float64) int {
		base := cellKey{jsRound(x / tol), jsRound(y / tol), jsRound(z / tol)}
		bestID, bestD2 := -1, math.Inf(1)
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				for dz := int64(-1); dz <= 1; dz++ {
					for _, id := range cells[cellKey{base[0] + dx, base[1] + dy, base[2] + dz}] {
						d := sub3(verts[id], [3]float64{x, y, z})
						if math.Abs(d[0]) > tol || math.Abs(d[1]) > tol || math.Abs(d[2]) > tol {
							continue
						}
						if d2 := dot3(d, d); d2 < bestD2 {
							bestD2 = d2
							bestID = id
						}
					}
				}
			}
		}
		if bestID >= 0 {
			// 累加重复点的坐标，最后取质心，抵消导出时的浮点抖动。
			sums[bestID][0] += x
			sums[bestID][1] += y
			sums[bestID][2] += z
			counts[bestID]++
			return bestID
		}
		id := len(verts)
		verts = append(verts, [3]float64{x, y, z})
		sums = append(sums, [3]float64{x, y, z})
		counts = append(counts, 1)
		cells[base] = append(cells[base], id)
		return id
	}

	for i := 0; i < rawCount; i++ {
		o := i * 9
		a := vertexID(raw[o], raw[o+1], raw[o+2])
		b := vertexID(raw[o+3], raw[o+4], raw[o+5])
		c := vertexID(raw[o+6], raw[o+7], raw[o+8])
		if a == b || b == c || a == c {
			dropped++
			continue
		}
		// 细长退化面：面积 = 0.5 × 底 × 高；若高 ≤ 焊接容差，说明它比顶点定位精度还薄，
		// 写进 B-Rep 只会制造无法稳定缝合的零厚度面，直接剔除。
		pa, pb, pc := verts[a], verts[b], verts[c]
		cross := cross3(sub3(pb, pa), sub3(pc, pa))
		area2 := math.Hypot(math.Hypot(cross[0], cross[1]), cross[2])
		longest := math.Max(
			math.Hypot(math.Hypot(pb[0]-pa[0], pb[1]-pa[1]), pb[2]-pa[2]),
			math.Max(
				math.Hypot(math.Hypot(pc[0]-pb[0], pc[1]-pb[1]), pc[2]-pb[2]),
				math.Hypot(math.Hypot(pa[0]-pc[0], pa[1]-pc[1]), pa[2]-pc[2]),
			),
		)
		if area2 <= longest*tol {
			dropped++
			continue
		}
		faces = append(faces, uint32(a), uint32(b), uint32(c))
	}
	if len(faces) == 0 {
		return nil, newError("E_STL_FORMAT", "STL 中只有退化三角面，无法重建实体。", 400, "")
	}
	for i := range verts {
		n := float64(counts[i])
		verts[i] = [3]float64{sums[i][0] / n, sums[i][1] / n, sums[i][2] / n}
	}

	mesh := &Topology{Verts: verts, Faces: faces}
	rebuildEdgeTable(mesh)
	mesh.Stats.Dropped = dropped

	// 朝向一致性修复：只在同一批顶点已完整闭合、仅有少量反向面时启用，避免误改真正开放的壳体。
	// 容忍上限：最多 max(6, 边数/50) 条不一致边（约为 2 个翻反三角面，或大网格的 2%）。
	if mesh.Stats.OpenEdges == 0 && mesh.Stats.NonManifoldEdges == 0 &&
		mesh.Stats.InconsistentEdges > 0 &&
		mesh.Stats.InconsistentEdges <= maxInt(6, mesh.Stats.Edges/50) {
		mesh.Stats.RepairedFaces = repairOrientation(mesh)
	}
	// 封闭实体要求法向朝外（有向体积 > 0）：整体朝内的 STL 会被部分 CAD 判为无效实体。
	if mesh.Closed {
		if vol := signedVolume(mesh); vol < 0 {
			for i := 0; i+2 < len(mesh.Faces); i += 3 {
				mesh.Faces[i+1], mesh.Faces[i+2] = mesh.Faces[i+2], mesh.Faces[i+1]
			}
			rebuildEdgeTable(mesh)
			mesh.Stats.InvertedCorrected = true
		}
	}
	return mesh, nil
}

// rebuildEdgeTable 由 Verts / Faces 重建无向边表与 MeshStats 的拓扑计数。
// 焊接、朝向修复与外部调用方改动 Faces 后都通过它保持边表与统计一致。
func rebuildEdgeTable(mesh *Topology) {
	faceCount := len(mesh.Faces) / 3
	edgeMap := make(map[uint64]int, faceCount*3/2)
	edges := make([]Edge, 0, faceCount*3/2)
	for fi := 0; fi < faceCount; fi++ {
		a, b, c := int(mesh.Faces[fi*3]), int(mesh.Faces[fi*3+1]), int(mesh.Faces[fi*3+2])
		for _, p := range [][2]int{{a, b}, {b, c}, {c, a}} {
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
	mesh.Edges = edges
	mesh.Closed = openEdges == 0 && nonManifoldEdges == 0 && inconsistentEdges == 0
	mesh.Stats.Triangles = faceCount
	mesh.Stats.Vertices = len(mesh.Verts)
	mesh.Stats.Edges = len(edges)
	mesh.Stats.OpenEdges = openEdges
	mesh.Stats.NonManifoldEdges = nonManifoldEdges
	mesh.Stats.InconsistentEdges = inconsistentEdges
}

// orientLink 描述「面 from 与面 to 共享一条边，且是否需要翻转其中一个面」。
type orientLink struct {
	to   int
	flip bool
}

// repairOrientation 用广度优先传播修复少量翻反的三角面。
// 在一致朝外的封闭流形中，相邻两个面遍历公共边的方向必然相反；若同向，说明其中一个面绕序翻反。
// 从 0 号面出发按约束给每个面分配符号；若全图可达且无矛盾才真正翻面，否则保守地放弃修复。
// 返回实际翻转的面数。调用成功后应重建边表。
func repairOrientation(mesh *Topology) int {
	faceCount := mesh.Stats.Triangles
	adj := make([][]orientLink, faceCount)
	for _, e := range mesh.Edges {
		if len(e.Uses) != 2 {
			continue
		}
		f0, f1 := e.Uses[0].Fi, e.Uses[1].Fi
		flip := e.Uses[0].Dir == e.Uses[1].Dir
		adj[f0] = append(adj[f0], orientLink{to: f1, flip: flip})
		adj[f1] = append(adj[f1], orientLink{to: f0, flip: flip})
	}
	signs := make([]int8, faceCount)
	visited := make([]bool, faceCount)
	queue := []int{0}
	signs[0], visited[0] = 1, true
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, link := range adj[cur] {
			want := signs[cur]
			if link.flip {
				want = -want
			}
			if !visited[link.to] {
				visited[link.to] = true
				signs[link.to] = want
				queue = append(queue, link.to)
			} else if signs[link.to] != want {
				return 0 // 约束矛盾，说明网格存在更复杂的朝向冲突，保持原样更诚实
			}
		}
	}
	for _, ok := range visited {
		if !ok {
			return 0 // 非连通，不做整体修复
		}
	}
	flipped := 0
	for fi, s := range signs {
		if s < 0 {
			mesh.Faces[fi*3+1], mesh.Faces[fi*3+2] = mesh.Faces[fi*3+2], mesh.Faces[fi*3+1]
			flipped++
		}
	}
	if flipped > 0 {
		rebuildEdgeTable(mesh)
	}
	return flipped
}

// signedVolume 用散度定理计算封闭网格的有向体积；正值表示法向朝外，负值表示整体朝内。
func signedVolume(mesh *Topology) float64 {
	vol := 0.0
	for i := 0; i+2 < len(mesh.Faces); i += 3 {
		a := mesh.Verts[mesh.Faces[i]]
		b := mesh.Verts[mesh.Faces[i+1]]
		c := mesh.Verts[mesh.Faces[i+2]]
		vol += dot3(a, cross3(b, c)) / 6.0
	}
	return vol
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

// StepWriteResult 是 WriteFacetedStep 的产出摘要，字段会合并进任务结果的 result 展示给前端。
//   - Bytes / SHA256：写出文件的字节数与指纹（在写的过程中同步算出，不需要再读一遍文件）。
//   - Closed / Representation：是否封闭；"solid" 对应 MANIFOLD_SOLID_BREP，"surface" 对应 OPEN_SHELL。
//   - Entities：写出的 STEP 实体总数（#1 到 #Entities），可用于估算复杂度。
//   - Mesh / Coplanar：网格质量统计与共面合并统计（见 MeshStats、CoplanarStats）。
//   - UnitScale / OutputUnit：实际应用的毫米换算系数与输出单位（固定 "mm"）。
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

// stepLineWriter 是面向「一行一个 STEP 语句」的带缓冲写出器。
//
// 为什么要自己写而不用 bufio.Writer：
//   - 它同时把字节数记在 bytes 里，写完直接得到文件大小，不用再 Stat；
//   - 底层的 w 是 io.MultiWriter(file, hasher)，每刷一次缓冲就同步喂给 SHA-256，
//     文件写完指纹也算完了，省掉一次完整读盘（大文件这一遍可能要几秒）；
//   - 缓冲阈值 512 KB 是在「系统调用次数」与「内存占用」之间的折中，与 bufio 默认的 4 KB 相比
//     对几十万行的 STEP 文件能把 write 调用减少两个数量级。
//
// 调用方通过 line 追加一行，缓冲满了会自动 flush；写出结束前必须再调一次 flush 把剩余内容推出去。
type stepLineWriter struct {
	w     io.Writer
	buf   []byte
	bytes int64
}

// line 追加一行文本（自动补换行）。返回值来自底层 Writer；缓冲未满时总是 nil。
func (lw *stepLineWriter) line(s string) error {
	lw.buf = append(lw.buf, s...)
	lw.buf = append(lw.buf, '\n')
	if len(lw.buf) >= 512*1024 {
		return lw.flush()
	}
	return nil
}

// flush 把缓冲区内容写给底层 Writer，并把成功写入的字节数累加到 bytes。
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
//
// STEP 实体之间靠 #编号 互相引用，而文件是流式写出的——写到面时需要引用边的编号，
// 写到边时又需要引用顶点的编号。所以全部编号在写第一个字节之前就一次性分配好（见 WriteFacetedStep
// 中的「实体编号预分配」），之后各段只管按编号输出，不必回头修改已写出的内容。
//
//   - dn / ax / plane / face：面的法向 DIRECTION、AXIS2_PLACEMENT_3D、PLANE、ADVANCED_FACE 的编号。
//   - loops[li] / bounds[li]：第 li 个环的 EDGE_LOOP 与 FACE_BOUND 编号。
//   - oe[li][j]：第 li 个环里第 j 条有向边的 ORIENTED_EDGE 编号。
type faceIDs struct {
	// refDN 是与平面法向严格正交的参考方向 DIRECTION，避免直接复用边方向带来的微小非正交误差。
	dn, refDN, ax, plane, face int
	loops, bounds              []int
	oe                         [][]int
}

// edgeIDs 保存每条边的 STEP 实体编号；起点复用顶点 CARTESIAN_POINT，不重复写点。
//   - dn：边方向的 DIRECTION；vec：单位 VECTOR；line：起点 + 方向构成的 LINE；curve：挂在上面的 EDGE_CURVE。
type edgeIDs struct {
	dn, vec, line, curve int
}

// WriteFacetedStep 把 STL 网格写成 STEP AP214（AUTOMOTIVE_DESIGN）文件。
//
// 参数：
//   - rawTriangles：ParseSTL 的产出，每 9 个 float64 为一个三角面，坐标为 STL 源单位。
//   - outputPath：目标文件路径；父目录必须已存在，已有文件会被覆盖。为空时返回错误。
//   - productName：用户上传的文件名，经 safeStepProductName 收敛后写入 PRODUCT 实体。
//   - unitScale：源坐标 → 毫米的换算系数（1 表示已是毫米）。NaN / Inf / ≤0 一律按 1 处理。
//     换算在建拓扑之前完成，这样焊接容差与输出坐标都基于毫米。
//   - onProgress：进度回调，在整个写出过程中被调用若干次（0–100），传 nil 表示不关心进度。
//
// 返回写出摘要与 error。可能的 error：建拓扑失败（E_STL_FORMAT，全部退化）、
// 创建 / 写入文件失败（磁盘满、无权限，为原始 os 错误）、file.Sync 失败。
//
// 输出的实体结构：
//
//	封闭网格：ADVANCED_BREP_SHAPE_REPRESENTATION → MANIFOLD_SOLID_BREP → CLOSED_SHELL → ADVANCED_FACE*
//	开放网格：MANIFOLD_SURFACE_SHAPE_REPRESENTATION → SHELL_BASED_SURFACE_MODEL → OPEN_SHELL → ADVANCED_FACE*
//
// 每个 ADVANCED_FACE 对应一个经共面合并后的平面片（见 coplanar.go），有若干 EDGE_LOOP
// （第 0 个是外环，其余是孔洞）；每条 ORIENTED_EDGE 引用一条 EDGE_CURVE，其 3D 几何是 LINE。
//
// 几个刻意的取舍：
//   - 不写 PCURVE：参数曲线可由 3D 直线重算，省掉它能让文件体积减少约三分之一，OpenCascade 与
//     SolidWorks 都能正常读回。
//   - 顶点与边实体复用：每个顶点只写一个 CARTESIAN_POINT + VERTEX_POINT，每条边只写一个 EDGE_CURVE，
//     多个面通过 ORIENTED_EDGE 的方向标志共享同一条边，而不是每个面各写一份。
//   - 平面的原点与参考方向也复用顶点与边的实体，不为每个面单独写 AXIS2_PLACEMENT_3D 的三个点。
//
// 内存：所有坐标数据在 BuildMeshTopology 与 PlanCoplanarFaces 阶段常驻，写出阶段本身只占 512 KB 缓冲；
// 百万面模型的峰值内存主要在拓扑与合并阶段。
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
	// 只有系数不为 1 时才分配新切片：绝大多数任务都是毫米，省一次百万元素的拷贝。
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
	// 共面合并：把相邻且共面的三角形归并为多边形平面片，同时给出哪些顶点 / 边仍在边界上（需要写出）。
	plan := PlanCoplanarFaces(mesh, meshDiagonal(mesh.Verts))
	verts, edges := mesh.Verts, mesh.Edges
	keptVerts, keptEdges := plan.KeptVerts, plan.KeptEdges
	closed := mesh.Closed
	faceCount := len(plan.Faces)
	name := safeStepProductName(productName)

	// —— 实体编号预分配：STEP 允许实体以任意顺序出现，先分配编号让流式写出无需回填。 ——
	// 这里的 alloc 只是递增计数器；每类实体的编号范围在后面写各段时直接引用。
	// 顺序：顶层上下文实体 → 每个顶点 2 个（点 + 顶点）→ 每条边 4 个（方向 / 向量 / 直线 / 边曲线）
	//       → 每个面 4 个 + 每个环 2 个 + 每条有向边 1 个。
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
			dn: alloc(), refDN: alloc(), ax: alloc(), plane: alloc(), face: alloc(),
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

	// 无论成功失败都关闭文件；失败时由调用方（Manager.failJobLocked）负责删除半成品。
	defer func() {
		if file != nil {
			_ = file.Close()
		}
	}()

	// —— HEADER：明确 AP214 与毫米单位 ——
	// FILE_SCHEMA 的 AUTOMOTIVE_DESIGN 就是 AP214；FILE_NAME 的时间戳用 UTC 避免时区歧义，
	// 它是输出文件里唯一随时间变化的内容（同样的输入两次转换 SHA-256 会不同，这是正常的）。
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
	// 这一段是 STEP 文件的「元数据骨架」：APPLICATION_CONTEXT 说明用途领域，PRODUCT / PRODUCT_DEFINITION
	// 是模型树里显示的产品节点，SHAPE_DEFINITION_REPRESENTATION 把产品定义挂到几何表示上。
	// 封闭与开放两种情况只在 rep 与 shape 两个实体上不同，其余完全一致。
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
		// 复合实体：几何上下文（3D）+ 不确定度 + 三个单位（长度 / 平面角 / 立体角）+ 表示上下文。
		// 不确定度 1e-5 mm 是 OCCT 与多数 CAD 的默认「公差」，下游用它判断顶点是否重合。
		fmt.Sprintf("#%d=(GEOMETRIC_REPRESENTATION_CONTEXT(3) GLOBAL_UNCERTAINTY_ASSIGNED_CONTEXT((#%d)) GLOBAL_UNIT_ASSIGNED_CONTEXT((#%d,#%d,#%d)) REPRESENTATION_CONTEXT('Context3D','3D Context with UNIT and UNCERTAINTY'));",
			top["ctx"], top["unc"], top["len"], top["ang"], top["solidAng"]),
		// 长度单位固定为毫米——这是「输出统一为 mm」承诺的落点；源单位换算已在函数开头对坐标做过。
		fmt.Sprintf("#%d=(LENGTH_UNIT() NAMED_UNIT(*) SI_UNIT(.MILLI.,.METRE.));", top["len"]),
		fmt.Sprintf("#%d=(NAMED_UNIT(*) PLANE_ANGLE_UNIT() SI_UNIT($,.RADIAN.));", top["ang"]),
		fmt.Sprintf("#%d=(NAMED_UNIT(*) SI_UNIT($,.STERADIAN.) SOLID_ANGLE_UNIT());", top["solidAng"]),
		fmt.Sprintf("#%d=UNCERTAINTY_MEASURE_WITH_UNIT(LENGTH_MEASURE(1.0E-5),#%d,'distance_accuracy_value','confusion accuracy');", top["unc"], top["len"]),
		// 全局坐标系：原点、Z 轴、X 轴各一个实体，供顶层 AXIS2_PLACEMENT_3D 引用。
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
	// 壳体实体先写：它一次性引用全部面。面的实体在后面才出现，STEP 允许前向引用，所以没问题。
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
	// 共面合并后，平面片内部的顶点（四周全是被合并掉的三角形）不再属于任何边，没必要写出。
	// 每个顶点两个实体：CARTESIAN_POINT 给坐标，VERTEX_POINT 把它标记为拓扑顶点。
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

	// —— 每个平面片的平面：原点复用首个边界顶点 CARTESIAN_POINT，参考方向取首条边方向的严格正交分量 ——
	// AXIS2_PLACEMENT_3D 要求「轴向 + 参考方向」正交。直接复用边方向虽在理论上位于平面内，
	// 但边方向与法向都经过 9 位小数舍入，点积会残留 ~1e-9 的非正交量；先对边方向做 Gram-Schmidt
	// 正交化再写出，可避免严格解析器把它判成斜置平面。
	for i, patch := range plan.Faces {
		first := patch.Loops[0][0]
		normal := patch.Normal
		// 首条边界边的方向理论上是平面内的参考方向；这里从原顶点重新算并正交化，避免二次舍入。
		A, B := verts[edges[first.EI].A], verts[edges[first.EI].B]
		ref := orthogonalRef(normal, normalize3(sub3(B, A)))
		o := f[i]
		lines := []string{
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.dn, fmtStepReal(normal[0]), fmtStepReal(normal[1]), fmtStepReal(normal[2])),
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.refDN, fmtStepReal(ref[0]), fmtStepReal(ref[1]), fmtStepReal(ref[2])),
			fmt.Sprintf("#%d=AXIS2_PLACEMENT_3D('',#%d,#%d,#%d);", o.ax, vPoint[plan.VertLocal[first.From]], o.dn, o.refDN),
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
	// 每条边 4 个实体：DIRECTION（单位方向）→ VECTOR（方向 × 长度 1）→ LINE（起点 + 向量）
	// → EDGE_CURVE（起点顶点 + 终点顶点 + 曲线）。同样只写共面合并后仍在边界上的边。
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
			// 末尾的 .T. 是 same_sense：曲线方向与边本身的起→终方向一致。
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
	// 这是拓扑的「缝合」步骤：把边按顺序串成环，再把环围成面。
	// ORIENTED_EDGE 的方向标志：环的遍历方向与 EDGE_CURVE 本身方向一致为 .T.，反之为 .F.——
	// 两个相邻面共享同一条 EDGE_CURVE，靠这个标志各走各的方向，而不必各写一份边。
	for fi, patch := range plan.Faces {
		o := f[fi]
		boundRefs := make([]string, len(patch.Loops))
		for li, loop := range patch.Loops {
			oeRefs := make([]string, len(loop))
			for j, de := range loop {
				curve := ed[plan.EdgeLocal[de.EI]].curve
				// 环里这条有向边的起点若是边的 A 端，说明与 EDGE_CURVE 同向。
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
			// 外环为 .T.，内环（孔洞）为 .F.。面的法向由外环的绕向按右手定则决定；
			// 内环取反表示「材质在环的另一侧」，这正是孔洞的语义。
			orientation := ".F."
			if li == 0 {
				orientation = ".T."
			}
			if err := check(write("#%d=FACE_BOUND('',#%d,%s);", o.bounds[li], o.loops[li], orientation)); err != nil {
				return nil, err
			}
			boundRefs[li] = fmt.Sprintf("#%d", o.bounds[li])
		}
		// ADVANCED_FACE 末尾的 .T. 是 same_sense：面法向与 PLANE 轴向一致（法向就是从平面片算出来的，必然一致）。
		if err := check(write("#%d=ADVANCED_FACE('',(%s),#%d,.T.);",
			o.face, strings.Join(boundRefs, ","), o.plane)); err != nil {
			return nil, err
		}
		// 每 5000 面刷新一次缓冲，避免大文件占用过多内存，也让进度更平滑。
		// 进度映射到 68–95：前面阶段已用掉 0–68，95–100 留给校验阶段（见 worker.go 的 96）。
		if fi > 0 && fi%5000 == 0 {
			if err := check(lw.flush()); err != nil {
				return nil, err
			}
			pct := 68 + minInt(27, int(float64(fi)/float64(faceCount)*27))
			onProgress(pct, "正在生成 STEP 实体")
		}
	}

	// 文件尾标记 + 最后一次 flush。file.Sync 强制落盘：调用方随后会把 tmp 里的文件 rename 到 outputs/，
	// 在某些文件系统上不 fsync 的话 rename 后内容可能尚未持久化，断电会得到一个空壳文件。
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

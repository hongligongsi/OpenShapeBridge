package engine

import (
	"math"
	"os"
	"sort"
	"strconv"
)

/* ------------------------------------------------------------------ *
 *  共面三角形合并规划
 *
 *  STL 网格常把 CAD 的大平面细分成成千上万个共面三角面。若逐面输出
 *  ADVANCED_FACE，STEP 文件会包含大量重复的平面定义与内部边。
 *  这里把「相邻且共面」的三角面聚成连通平面片，每片输出一个多边形
 *  ADVANCED_FACE：
 *    - 片内共享边被删除（连同其 DIRECTION / VECTOR / LINE / EDGE_CURVE）；
 *    - 片内顶点若不再被任何边界边引用也被删除；
 *    - 片边界上的每条边、每个顶点原样保留，保证相邻平面片仍通过
 *      同一个 EDGE_CURVE 实体缝合，CLOSED_SHELL 拓扑依然闭合。
 * ------------------------------------------------------------------ */

// 默认共面判定容差：法向夹角约 0.057°（cos 0.9999995），
// 顶点到公共平面的距离不超过包围盒对角线 × 1e-6。
// 该阈值足以吸收 CAD 导出 STL 时的浮点噪声，又不会把明显弯曲的曲面压平。
//
// 两个阈值各管一件事：
//   - defaultCoplanarCos 管方向：两个三角形法向的夹角余弦大于它才算「朝向一致」。
//     调大会合并得更激进（曲面被压平成平面片），调小则更保守（更多三角形保持原样）。
//   - defaultCoplanarDist 管位置：顶点离公共平面的距离 / 包围盒对角线小于它才算「在同一平面上」。
//     用相对值是为了与模型尺度无关。实际距离容差 = max(diagonal × ratio, 1e-7)。
//
// 运行时可用环境变量覆盖，见 coplanarTolerance。
const (
	defaultCoplanarCos  = 0.9999995
	defaultCoplanarDist = 1e-6
)

// CoplanarStats 记录共面合并的成效，供结果摘要与界面展示。
// 前端据此显示「共面合并 576 → 146 面」「省去 N 条片内边」。
type CoplanarStats struct {
	Enabled         bool `json:"enabled"`
	Triangles       int  `json:"triangles"`       // 焊点后的三角面总数
	Faces           int  `json:"faces"`           // 合并后输出的 ADVANCED_FACE 数
	Patches         int  `json:"patches"`         // 成功合并的多三角面平面片数（≥2 个三角面）
	MergedTriangles int  `json:"mergedTriangles"` // 被合并进上述平面片的三角面数
	RemovedEdges    int  `json:"removedEdges"`    // 省去的片内边数
	RemovedVertices int  `json:"removedVertices"` // 省去的片内顶点数
}

// DirectedEdge 表示面边界环上的一条有向边。
// EI 指向原拓扑边表（mesh.Edges）的下标，From / To 是这条有向边的起点与终点顶点下标。
// 同一条无向边 EI 在两个相邻面的环里会以相反方向各出现一次。
type DirectedEdge struct {
	EI   int
	From int
	To   int
}

// FacePatch 对应 STEP 中的一个 ADVANCED_FACE。
//   - Normal：平面片的单位法向，由成员三角形的法向按面积加权平均得到（见 PlanCoplanarFaces 第 3 步）。
//   - Loops[0] 为外环（绕向与法向成右手定则），Loops[1:] 为内环即孔洞（绕向相反）。
//   - Triangles：合并前的三角面数。等于 1 表示这个片是没合并的孤立三角形（回退路径）。
type FacePatch struct {
	Normal    [3]float64
	Loops     [][]DirectedEdge
	Triangles int
}

// CoplanarPlan 是写出器可直接消费的平面片方案，包含紧凑化后的顶点/边索引映射。
//   - Faces：全部平面片，每个对应一个 ADVANCED_FACE。
//   - KeptEdges / KeptVerts：仍需写出的原拓扑边 / 顶点下标（升序）。片内的边与只被片内边引用的顶点不在其中。
//   - EdgeLocal / VertLocal：「原拓扑下标 → 紧凑下标」的映射。写出器为 KeptEdges / KeptVerts 分配实体编号时
//     用的是紧凑下标，所以引用某条原拓扑边时要先经 EdgeLocal 转换。
//   - Stats：成效统计。
type CoplanarPlan struct {
	Faces     []FacePatch
	KeptEdges []int // 原拓扑边索引（升序）
	KeptVerts []int // 原拓扑顶点索引（升序）
	EdgeLocal map[int]int
	VertLocal map[int]int
	Stats     CoplanarStats
}

// coplanarTolerance 读取可选的环境变量覆盖，并返回 (cosTol, distTol, enabled)。
//   - CX_COPLANAR_MERGE=0：完全关闭合并（每个三角形各输出一个 ADVANCED_FACE，与 Node 版行为一致）。
//   - CX_COPLANAR_COS：法向余弦阈值，合法范围 (0, 1)，越接近 1 越保守。
//   - CX_COPLANAR_DIST_RATIO：距离容差比例，合法范围 (0, 1e-3)。
//   非法值（非数字、超出范围）一律回落到默认值，不报错——这是给高级用户微调用的旋钮，不该因为填错让转换失败。
//
// diagonal 是网格包围盒对角线长度，用来把距离比例换算成绝对容差；返回的 distTol 下限为 1e-7。
func coplanarTolerance(diagonal float64) (float64, float64, bool) {
	cosTol := defaultCoplanarCos
	distRatio := defaultCoplanarDist
	if v, err := strconv.ParseFloat(os.Getenv("CX_COPLANAR_COS"), 64); err == nil && v > 0 && v < 1 {
		cosTol = v
	}
	if v, err := strconv.ParseFloat(os.Getenv("CX_COPLANAR_DIST_RATIO"), 64); err == nil && v > 0 && v < 1e-3 {
		distRatio = v
	}
	distTol := math.Max(diagonal*distRatio, 1e-7)
	enabled := os.Getenv("CX_COPLANAR_MERGE") != "0"
	return cosTol, distTol, enabled
}

// add3 是向量加法，供平面法向求平均使用。
func add3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] + b[0], a[1] + b[1], a[2] + b[2]}
}

// meshDiagonal 返回网格顶点包围盒的对角线长度，用于确定与尺度无关的容差。
// 空网格或所有顶点重合（对角线为 0）时返回 1，避免后续除零。
func meshDiagonal(verts [][3]float64) float64 {
	if len(verts) == 0 {
		return 1
	}
	minX, minY, minZ := math.Inf(1), math.Inf(1), math.Inf(1)
	maxX, maxY, maxZ := math.Inf(-1), math.Inf(-1), math.Inf(-1)
	for _, p := range verts {
		if p[0] < minX {
			minX = p[0]
		}
		if p[0] > maxX {
			maxX = p[0]
		}
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
		if p[2] < minZ {
			minZ = p[2]
		}
		if p[2] > maxZ {
			maxZ = p[2]
		}
	}
	d := math.Hypot(math.Hypot(maxX-minX, maxY-minY), maxZ-minZ)
	if d == 0 {
		return 1
	}
	return d
}

// triNormal 返回三角面 fi 的单位法向，方向由顶点绕序按右手定则决定（a→b→c 逆时针时法向朝观察者）。
// 退化面（面积为 0）的法向是零向量，normalize3 对零向量返回零向量；调用方 trianglesCoplanar 会因
// 点积小于阈值而判定不共面，所以退化面永远不会被合并进任何平面片。
func triNormal(mesh *Topology, fi int) [3]float64 {
	a, b, c := int(mesh.Faces[fi*3]), int(mesh.Faces[fi*3+1]), int(mesh.Faces[fi*3+2])
	return normalize3(cross3(sub3(mesh.Verts[b], mesh.Verts[a]), sub3(mesh.Verts[c], mesh.Verts[a])))
}

// triArea 返回三角面 fi 的面积，用于合并片法向的面积加权平均。
// 大三角形在平均法向里占更大权重，这样一片里混有几个细长小三角形时不会被它们带偏。
func triArea(mesh *Topology, fi int) float64 {
	a, b, c := int(mesh.Faces[fi*3]), int(mesh.Faces[fi*3+1]), int(mesh.Faces[fi*3+2])
	cross := cross3(sub3(mesh.Verts[b], mesh.Verts[a]), sub3(mesh.Verts[c], mesh.Verts[a]))
	return 0.5 * math.Hypot(math.Hypot(cross[0], cross[1]), cross[2])
}

// trianglesCoplanar 判断两个共边三角面 f1、f2 是否落在同一平面上。
//
// 两步检查，任一不满足即不共面：
//  1. 法向夹角：n1·n2 ≥ cosTol。方向差超过约 0.057° 就不算——这正是「圆柱面不会被压平」的保证：
//     一个 64 段的圆柱相邻两面夹角约 5.6°，远大于阈值。
//  2. 顶点离面距离：取两个法向的平均方向作为公共平面法向 n，以 f1 的第一个顶点为原点，
//     两个三角形全部 6 个顶点到该平面的距离都不得超过 distTol。
//     只查法向不够——两个平行但错开一个薄间距的三角形法向完全一致，却不是同一个平面。
//
// cosTol / distTol 来自 coplanarTolerance。
func trianglesCoplanar(mesh *Topology, f1, f2 int, cosTol, distTol float64) bool {
	n1, n2 := triNormal(mesh, f1), triNormal(mesh, f2)
	if dot3(n1, n2) < cosTol {
		return false
	}
	n := normalize3(add3(n1, n2))
	origin := mesh.Verts[mesh.Faces[f1*3]]
	offset := dot3(n, origin)
	for k := 0; k < 3; k++ {
		if math.Abs(dot3(n, mesh.Verts[mesh.Faces[f1*3+k]])-offset) > distTol {
			return false
		}
		if math.Abs(dot3(n, mesh.Verts[mesh.Faces[f2*3+k]])-offset) > distTol {
			return false
		}
	}
	return true
}

// dsu 是并查集（Disjoint Set Union），用于把共面相邻三角面聚成连通区域。
// 每个三角面初始自成一个集合；每发现一对共面相邻面就把它们所在的集合合并。
// 最后 find 得到相同根的面就属于同一个平面片。
//
// 实现用了两个标准优化：find 做路径减半（每跳两步，顺便把路径上的节点直接挂到祖父上），
// union 按秩合并（矮树挂到高树下），两者合起来让单次操作接近 O(1)。
// 百万面的网格约 150 万条边，每条边最多一次 union，并查集不是瓶颈。
type dsu struct {
	parent []int
	rank   []int
}

// newDSU 创建 n 个各自独立的集合（下标 0 到 n-1）。
func newDSU(n int) *dsu {
	p := make([]int, n)
	r := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &dsu{parent: p, rank: r}
}

// find 返回 x 所在集合的根节点。路径减半：查找过程中把途经节点的 parent 改指向其祖父。
func (d *dsu) find(x int) int {
	for d.parent[x] != x {
		d.parent[x] = d.parent[d.parent[x]]
		x = d.parent[x]
	}
	return x
}

// union 把 a、b 所在的两个集合合并；已在同一集合时不做任何事。
func (d *dsu) union(a, b int) {
	ra, rb := d.find(a), d.find(b)
	if ra == rb {
		return
	}
	if d.rank[ra] < d.rank[rb] {
		ra, rb = rb, ra
	}
	d.parent[rb] = ra
	if d.rank[ra] == d.rank[rb] {
		d.rank[ra]++
	}
}

// triDirectedEdges 返回三角面 fi 的三条有向边（含原拓扑边索引）。
func triDirectedEdges(mesh *Topology, fi int, edgeIndexByKey map[uint64]int) [3]DirectedEdge {
	a, b, c := int(mesh.Faces[fi*3]), int(mesh.Faces[fi*3+1]), int(mesh.Faces[fi*3+2])
	return [3]DirectedEdge{
		{EI: edgeIndexByKey[edgeKey(a, b)], From: a, To: b},
		{EI: edgeIndexByKey[edgeKey(b, c)], From: b, To: c},
		{EI: edgeIndexByKey[edgeKey(c, a)], From: c, To: a},
	}
}

// traceLoops 把一组边界有向边串成若干条简单闭合环。
//
// 输入 boundary 是某个平面片的全部边界边（在片内只被一个三角形使用的那种）。
// 一个合法的平面片，其边界应能组成若干个互不相交的闭合环：一个外环 + 零个或多个孔洞环。
// 算法：从任意未访问的边出发，沿着「这条边的终点 = 下一条边的起点」一直走，直到回到起点形成一个环；
//      换下一条未访问的边重复，直到所有边都被访问。
//
// 返回 ok=false 的情况（调用方会回退为逐三角面输出，而不是冒险写出一个拓扑错误的平面片）：
//   - 某个顶点有多条出边或多条入边：说明平面片在自己身上「碰」到了自己（例如两个区域只共享一个顶点，
//     构成 8 字形），或者输入本身是非流形的；
//   - 走着走着找不到下一条边，或者一条边被访问两次：边界不是闭合的或分叉了。
//
// 这是整个合并算法里唯一「可能失败」的地方，而失败是安全的——回退后输出仍然正确，只是体积大一些。
func traceLoops(boundary []DirectedEdge) ([][]DirectedEdge, bool) {
	outByFrom := make(map[int][]DirectedEdge, len(boundary))
	inCount := make(map[int]int, len(boundary))
	for _, de := range boundary {
		outByFrom[de.From] = append(outByFrom[de.From], de)
		inCount[de.To]++
		if len(outByFrom[de.From]) > 1 || inCount[de.To] > 1 {
			return nil, false
		}
	}
	indexByEdge := make(map[DirectedEdge]int, len(boundary))
	for i, de := range boundary {
		indexByEdge[de] = i
	}
	visited := make([]bool, len(boundary))
	loops := make([][]DirectedEdge, 0, 1)
	for start := 0; start < len(boundary); start++ {
		if visited[start] {
			continue
		}
		loop := make([]DirectedEdge, 0, 8)
		cur := boundary[start]
		for step := 0; step <= len(boundary); step++ {
			idx, exists := indexByEdge[cur]
			if !exists || visited[idx] {
				return nil, false
			}
			visited[idx] = true
			loop = append(loop, cur)
			next := outByFrom[cur.To]
			if len(next) != 1 {
				return nil, false
			}
			cur = next[0]
			if cur == boundary[start] {
				break
			}
		}
		if cur != boundary[start] {
			return nil, false
		}
		loops = append(loops, loop)
	}
	return loops, true
}

// loopSignedArea 计算环在给定法向平面上的有符号面积，用于区分外环与孔洞环。
//
// 把三维顶点投影到平面的局部二维坐标系（ref / binorm 两个正交基，原点取环的第一个顶点），
// 然后用鞋带公式累加叉积。面积的正负号由环的绕向相对于法向决定：逆时针为正，顺时针为负。
// 调用方据此判断：|面积| 最大的环是外环，其余是孔洞；再把外环翻成正绕向、孔洞翻成负绕向。
//
// 基向量 ref 取法向与 Z 轴的叉积；法向恰好与 Z 轴平行时叉积退化，改用 X 轴。
func loopSignedArea(mesh *Topology, loop []DirectedEdge, normal [3]float64) float64 {
	ref := normalize3(cross3(normal, [3]float64{0, 0, 1}))
	if math.Hypot(math.Hypot(ref[0], ref[1]), ref[2]) < 0.1 {
		ref = normalize3(cross3(normal, [3]float64{1, 0, 0}))
	}
	binorm := cross3(normal, ref)
	area := 0.0
	for _, de := range loop {
		p, q := mesh.Verts[de.From], mesh.Verts[de.To]
		// 去掉公共平面偏移，仅保留面内二维坐标
		px, py := dot3(sub3(p, mesh.Verts[loop[0].From]), ref), dot3(sub3(p, mesh.Verts[loop[0].From]), binorm)
		qx, qy := dot3(sub3(q, mesh.Verts[loop[0].From]), ref), dot3(sub3(q, mesh.Verts[loop[0].From]), binorm)
		area += px*qy - qx*py
	}
	return area * 0.5
}

// singleTrianglePatch 构造一个未合并的三角面片（回退路径）：一个外环、三条边、法向就是三角形法向。
// 写出器对它与其他平面片一视同仁，所以「回退」在输出层面只是多了一个 ADVANCED_FACE，没有任何特殊形态。
func singleTrianglePatch(mesh *Topology, fi int, edgeIndexByKey map[uint64]int) FacePatch {
	es := triDirectedEdges(mesh, fi, edgeIndexByKey)
	return FacePatch{
		Normal:    triNormal(mesh, fi),
		Loops:     [][]DirectedEdge{es[:]},
		Triangles: 1,
	}
}

// PlanCoplanarFaces 为拓扑网格规划合并后的平面片与紧凑顶点/边集合。
// diagonal 为网格包围盒对角线，决定绝对距离容差（见 coplanarTolerance）。
//
// 这是共面合并的主算法，分三步：
//
//  1. 聚类：遍历全部边。只看「被恰好两个面使用、且方向相反」的边——这是两个面背靠背正常相接的标志；
//     开放边（只有一个面）、非流形边（≥3 个面）、法向不一致的边（同向）都不能作为合并的桥梁，
//     否则会把本不该相连的面粘到一起。对每条合格边，若两侧三角形共面就用并查集合并。
//
//  2. 分组：按并查集的根把三角面归入各自的平面片。单成员的片就是一个孤立三角形，直接走回退路径。
//
//  3. 描边：对每个多成员的片，统计每条边在片内被使用了几次——被用 2 次的是片内边（合并后消失），
//     被用 1 次的是边界边。把边界边交给 traceLoops 串成环；成功则用面积加权平均算法向、
//     按有符号面积排好外环 / 内环的次序与绕向，形成一个 FacePatch；失败则整个片回退为逐三角形。
//
// 关键的不变量：片边界上的每条边、每个顶点都原样保留。相邻两个平面片共享的正是这些边界边，
// 所以写出后它们仍通过同一个 EDGE_CURVE 实体缝合，CLOSED_SHELL 的拓扑闭合性不受合并影响。
//
// 返回值永不为 nil；合并被关闭时返回每个三角形各一片的方案（Stats.Enabled=false）。
// 复杂度 O(边数 + 面数)，内存主要是并查集与每面 3 条有向边的缓存。
func PlanCoplanarFaces(mesh *Topology, diagonal float64) *CoplanarPlan {
	faceCount := mesh.Stats.Triangles
	edgeIndexByKey := make(map[uint64]int, len(mesh.Edges))
	for i, e := range mesh.Edges {
		edgeIndexByKey[edgeKey(e.A, e.B)] = i
	}
	triEdges := make([][3]DirectedEdge, faceCount)
	cosTol, distTol, enabled := coplanarTolerance(diagonal)
	stats := CoplanarStats{Enabled: enabled, Triangles: faceCount}

	if !enabled {
		faces := make([]FacePatch, faceCount)
		for fi := 0; fi < faceCount; fi++ {
			triEdges[fi] = triDirectedEdges(mesh, fi, edgeIndexByKey)
			faces[fi] = singleTrianglePatch(mesh, fi, edgeIndexByKey)
		}
		return finalizePlan(mesh, faces, stats)
	}

	// 1) 用并查集把「共享一致方向边 + 共面」的三角面聚成连通平面片。
	uf := newDSU(faceCount)
	for _, e := range mesh.Edges {
		if len(e.Uses) != 2 || e.Uses[0].Dir == e.Uses[1].Dir {
			continue
		}
		f1, f2 := e.Uses[0].Fi, e.Uses[1].Fi
		if trianglesCoplanar(mesh, f1, f2, cosTol, distTol) {
			uf.union(f1, f2)
		}
	}

	// 2) 按根分组。
	groups := make(map[int][]int, faceCount/4+1)
	for fi := 0; fi < faceCount; fi++ {
		triEdges[fi] = triDirectedEdges(mesh, fi, edgeIndexByKey)
		root := uf.find(fi)
		groups[root] = append(groups[root], fi)
	}
	// 按根下标升序处理各平面片。Go 的 map 迭代顺序是随机的，若直接 range groups，同样的输入
	// 两次运行会得到不同顺序的面，进而不同的 STEP 实体编号与不同的输出 SHA-256——「输出指纹」
	// 就失去了比对意义。排序后输出除 HEADER 里的时间戳外完全可复现。
	roots := make([]int, 0, len(groups))
	for root := range groups {
		roots = append(roots, root)
	}
	sort.Ints(roots)

	// 3) 每个平面片追踪边界环；无法形成简单环时回退为逐三角面输出。
	faces := make([]FacePatch, 0, len(groups))
	for _, root := range roots {
		members := groups[root]
		if len(members) == 1 {
			faces = append(faces, singleTrianglePatch(mesh, members[0], edgeIndexByKey))
			continue
		}
		useCount := make(map[int]int, len(members)*3)
		for _, fi := range members {
			for _, de := range triEdges[fi] {
				useCount[de.EI]++
			}
		}
		boundary := make([]DirectedEdge, 0, len(members)+4)
		for _, fi := range members {
			for _, de := range triEdges[fi] {
				if useCount[de.EI] == 1 {
					boundary = append(boundary, de)
				}
			}
		}
		loops, ok := traceLoops(boundary)
		if !ok {
			for _, fi := range members {
				faces = append(faces, singleTrianglePatch(mesh, fi, edgeIndexByKey))
			}
			continue
		}
		// 面积加权平均法向，比单片法向更稳定；按有符号面积排序外环/内环。
		nx, ny, nz := 0.0, 0.0, 0.0
		for _, fi := range members {
			n, w := triNormal(mesh, fi), triArea(mesh, fi)
			nx += n[0] * w
			ny += n[1] * w
			nz += n[2] * w
		}
		normal := normalize3([3]float64{nx, ny, nz})
		signed := make([]float64, len(loops))
		for li, loop := range loops {
			signed[li] = loopSignedArea(mesh, loop, normal)
		}
		// 外环按法向取正面积，内环取负面积；STEP 的 FACE_BOUND 方向由环序决定。
		best := 0
		for li := 1; li < len(loops); li++ {
			if math.Abs(signed[li]) > math.Abs(signed[best]) {
				best = li
			}
		}
		ordered := make([][]DirectedEdge, 0, len(loops))
		outer := loops[best]
		if signed[best] < 0 {
			outer = reverseLoop(outer)
		}
		ordered = append(ordered, outer)
		for li, loop := range loops {
			if li == best {
				continue
			}
			if signed[li] > 0 {
				loop = reverseLoop(loop)
			}
			ordered = append(ordered, loop)
		}
		patch := FacePatch{Normal: normal, Loops: ordered, Triangles: len(members)}
		faces = append(faces, patch)
		stats.Patches++
		stats.MergedTriangles += len(members)
	}
	stats.Faces = len(faces)
	return finalizePlan(mesh, faces, stats)
}

// reverseLoop 反转环的绕序：把边顺序倒过来，并把每条边的 From / To 互换。
// EI（指向哪条无向边）保持不变——反转的只是「环以哪个方向走过这条边」，
// 这正是写出器决定 ORIENTED_EDGE 取 .T. 还是 .F. 的依据。
func reverseLoop(loop []DirectedEdge) []DirectedEdge {
	out := make([]DirectedEdge, len(loop))
	for i, de := range loop {
		out[len(loop)-1-i] = DirectedEdge{EI: de.EI, From: de.To, To: de.From}
	}
	return out
}

// finalizePlan 从所有面片收集需要保留的边与顶点，并生成紧凑索引映射与省去量统计。
//
// 遍历每个面片的每条环的每条有向边，把边与两端顶点标记为「保留」；然后按原下标升序收集成
// KeptEdges / KeptVerts，并建立「原下标 → 紧凑下标」的映射。升序保证了边与顶点的写出顺序确定；
// 面片的顺序由调用方 PlanCoplanarFaces 按并查集根排序保证。两者合起来让同样的输入得到同样的输出。
// 没被任何面片边界引用的边与顶点就是合并省下来的部分，计入 Stats。
//
// 这个函数是两条路径（合并开启 / 关闭）的共同出口，所以统计口径一致。
func finalizePlan(mesh *Topology, faces []FacePatch, stats CoplanarStats) *CoplanarPlan {
	keptEdges := make([]bool, len(mesh.Edges))
	keptVerts := make([]bool, len(mesh.Verts))
	for _, patch := range faces {
		for _, loop := range patch.Loops {
			for _, de := range loop {
				keptEdges[de.EI] = true
				keptVerts[de.From] = true
				keptVerts[de.To] = true
			}
		}
	}
	edgeList := make([]int, 0, len(mesh.Edges))
	edgeLocal := make(map[int]int, len(mesh.Edges))
	for i, keep := range keptEdges {
		if keep {
			edgeLocal[i] = len(edgeList)
			edgeList = append(edgeList, i)
		}
	}
	vertList := make([]int, 0, len(mesh.Verts))
	vertLocal := make(map[int]int, len(mesh.Verts))
	for i, keep := range keptVerts {
		if keep {
			vertLocal[i] = len(vertList)
			vertList = append(vertList, i)
		}
	}
	stats.Faces = len(faces)
	stats.RemovedEdges = len(mesh.Edges) - len(edgeList)
	stats.RemovedVertices = len(mesh.Verts) - len(vertList)
	return &CoplanarPlan{
		Faces:     faces,
		KeptEdges: edgeList,
		KeptVerts: vertList,
		EdgeLocal: edgeLocal,
		VertLocal: vertLocal,
		Stats:     stats,
	}
}

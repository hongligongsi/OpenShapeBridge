package engine

import (
	"math"
	"os"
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
const (
	defaultCoplanarCos  = 0.9999995
	defaultCoplanarDist = 1e-6
)

// CoplanarStats 记录共面合并的成效，供结果摘要与界面展示。
type CoplanarStats struct {
	Enabled         bool `json:"enabled"`
	Triangles       int  `json:"triangles"`       // 焊点后的三角面总数
	Faces           int  `json:"faces"`           // 合并后输出的 ADVANCED_FACE 数
	Patches         int  `json:"patches"`         // 成功合并的多三角面平面片数（≥2 个三角面）
	MergedTriangles int  `json:"mergedTriangles"` // 被合并进上述平面片的三角面数
	RemovedEdges    int  `json:"removedEdges"`    // 省去的片内边数
	RemovedVertices int  `json:"removedVertices"` // 省去的片内顶点数
}

// DirectedEdge 表示面边界环上的一条有向边，EI 指向原拓扑边表。
type DirectedEdge struct {
	EI   int
	From int
	To   int
}

// FacePatch 对应 STEP 中的一个 ADVANCED_FACE。
// Loops[0] 为外环，Loops[1:] 为内环（孔洞）；Triangles > 1 表示由共面三角面合并而成。
type FacePatch struct {
	Normal    [3]float64
	Loops     [][]DirectedEdge
	Triangles int
}

// CoplanarPlan 是写出器可直接消费的平面片方案，包含紧凑化后的顶点/边索引映射。
type CoplanarPlan struct {
	Faces     []FacePatch
	KeptEdges []int // 原拓扑边索引（升序）
	KeptVerts []int // 原拓扑顶点索引（升序）
	EdgeLocal map[int]int
	VertLocal map[int]int
	Stats     CoplanarStats
}

// coplanarTolerance 读取可选的环境变量覆盖，并返回 (cosTol, distTol, enabled)。
// CX_COPLANAR_MERGE=0 可完全关闭合并；CX_COPLANAR_COS 与 CX_COPLANAR_DIST_RATIO
// 分别覆盖法向余弦阈值和距离容差比例，便于针对特殊模型微调。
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

// triNormal 返回三角面的单位法向（按顶点绕序决定方向）。
func triNormal(mesh *Topology, fi int) [3]float64 {
	a, b, c := int(mesh.Faces[fi*3]), int(mesh.Faces[fi*3+1]), int(mesh.Faces[fi*3+2])
	return normalize3(cross3(sub3(mesh.Verts[b], mesh.Verts[a]), sub3(mesh.Verts[c], mesh.Verts[a])))
}

// triArea 返回三角面面积，用于合并片法向的面积加权平均。
func triArea(mesh *Topology, fi int) float64 {
	a, b, c := int(mesh.Faces[fi*3]), int(mesh.Faces[fi*3+1]), int(mesh.Faces[fi*3+2])
	cross := cross3(sub3(mesh.Verts[b], mesh.Verts[a]), sub3(mesh.Verts[c], mesh.Verts[a]))
	return 0.5 * math.Hypot(math.Hypot(cross[0], cross[1]), cross[2])
}

// trianglesCoplanar 判断两个共边三角面是否落在同一平面上：
// 法向足够接近，且双方全部顶点到公共平面的距离都在容差内。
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

// dsu 是并查集，用于把共面相邻三角面聚成连通区域。
type dsu struct {
	parent []int
	rank   []int
}

func newDSU(n int) *dsu {
	p := make([]int, n)
	r := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &dsu{parent: p, rank: r}
}

func (d *dsu) find(x int) int {
	for d.parent[x] != x {
		d.parent[x] = d.parent[d.parent[x]]
		x = d.parent[x]
	}
	return x
}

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
// 若某个顶点出现多条出边或入边（共面片自接触、非流形等），返回 false 让调用方回退到三角面。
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

// singleTrianglePatch 构造一个未合并的三角面片（回退路径）。
func singleTrianglePatch(mesh *Topology, fi int, edgeIndexByKey map[uint64]int) FacePatch {
	es := triDirectedEdges(mesh, fi, edgeIndexByKey)
	return FacePatch{
		Normal:    triNormal(mesh, fi),
		Loops:     [][]DirectedEdge{es[:]},
		Triangles: 1,
	}
}

// PlanCoplanarFaces 为拓扑网格规划合并后的平面片与紧凑顶点/边集合。
// diagonal 为网格包围盒对角线，决定绝对距离容差。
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

	// 3) 每个平面片追踪边界环；无法形成简单环时回退为逐三角面输出。
	faces := make([]FacePatch, 0, len(groups))
	for _, members := range groups {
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

// reverseLoop 反转环的绕序（上下环的角色不变，仅方向相反）。
func reverseLoop(loop []DirectedEdge) []DirectedEdge {
	out := make([]DirectedEdge, len(loop))
	for i, de := range loop {
		out[len(loop)-1-i] = DirectedEdge{EI: de.EI, From: de.To, To: de.From}
	}
	return out
}

// finalizePlan 从所有面片收集需要保留的边与顶点，并生成紧凑索引映射与省去量统计。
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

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

// fmtStepReal 输出 STEP 实数：必须带小数点，并避免 -0.0 与科学计数法带来的兼容性问题。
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

// escStepString 转义 STEP 字符串：单引号双写，并剥离非 ASCII 字符，避免编码问题。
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

// safeStepProductName 把用户文件名收敛成可安全写入 STEP 文本的 ASCII 产品名。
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

func jsRound(v float64) int64 { return int64(math.Floor(v + 0.5)) }

func sub3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]}
}
func dot3(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}
func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}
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

type EdgeUse struct {
	Fi  int
	Dir int
}

type Edge struct {
	A    int
	B    int
	Uses []EdgeUse
}

type MeshStats struct {
	Triangles          int `json:"triangles"`
	Vertices           int `json:"vertices"`
	Edges              int `json:"edges"`
	Dropped            int `json:"dropped"`
	OpenEdges          int `json:"openEdges"`
	NonManifoldEdges   int `json:"nonManifoldEdges"`
	InconsistentEdges  int `json:"inconsistentEdges"`
}

type Topology struct {
	Verts    [][3]float64
	Faces    []uint32
	Edges    []Edge
	Closed   bool
	Stats    MeshStats
}

// edgeKey 使用排序后的顶点对生成 uint64 键，避免大量字符串拼接。
func edgeKey(a, b int) uint64 {
	if a > b {
		a, b = b, a
	}
	return (uint64(uint32(a)) << 32) | uint64(uint32(b))
}

// BuildMeshTopology 把原始三角面整理成共享顶点的拓扑结构，并判断是否为封闭流形。
// - 顶点按包围盒对角线 × 5e-7 量化焊接，兼容 STL 中同一顶点坐标的细微浮点差异。
// - 一条边恰好被两个方向相反的三角面使用时，才视为封闭流形的一部分。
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
			if x < minX { minX = x }
			if x > maxX { maxX = x }
			if y < minY { minY = y }
			if y > maxY { maxY = y }
			if z < minZ { minZ = z }
			if z > maxZ { maxZ = z }
		}
	}
	diag := math.Hypot(math.Hypot(maxX-minX, maxY-minY), maxZ-minZ) // 三轴包围盒对角线
	if diag == 0 {
		diag = 1
	}
	tol := math.Max(diag*5e-7, 1e-9)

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
	if a < b { return a }
	return b
}
func maxInt(a, b int) int {
	if a > b { return a }
	return b
}

/* ------------------------------------------------------------------ *
 *  流式 STEP 写出
 * ------------------------------------------------------------------ */

// StepWriteResult 是写出结果的统计信息。
type StepWriteResult struct {
	Bytes          int64     `json:"bytes"`
	SHA256         string    `json:"sha256"`
	Closed         bool      `json:"closed"`
	Representation string    `json:"representation"`
	Entities       int       `json:"entities"`
	Mesh           MeshStats `json:"mesh"`
	UnitScale      float64   `json:"unitScale"`
	OutputUnit     string    `json:"outputUnit"`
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

// faceIDs 保存每个面的 STEP 实体编号。
type faceIDs struct {
	pp, dn, dr, ax, plane, bound, loop, face int
	oe                                       [3]int
}

// edgeIDs 保存每条边的 STEP 实体编号及每侧 PCURVE 编号。
type edgeIDs struct {
	sp, dn, vec, line, surf, curve int
	pcs                            []pcurveIDs
}

type pcurveIDs struct {
	pc, def, line2, cp2, vec2, dir2 int
}

type faceGeo struct {
	a, b, c int
	A       [3]float64
	normal  [3]float64
	xAxis   [3]float64
	yAxis   [3]float64
}

// WriteFacetedStep 把 STL 网格写成 STEP AP214（AUTOMOTIVE_DESIGN）文件。
// 封闭网格输出 ADVANCED_BREP_SHAPE_REPRESENTATION + MANIFOLD_SOLID_BREP + CLOSED_SHELL；
// 开放网格输出 MANIFOLD_SURFACE_SHAPE_REPRESENTATION + SHELL_BASED_SURFACE_MODEL + OPEN_SHELL。
// 每个三角面是一个 ADVANCED_FACE，边使用 SURFACE_CURVE 并附带两侧面的 PCURVE，
// 保证 OpenCascade、SolidWorks 等下游 CAD 能正确读回封闭实体。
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
	verts, faces, edges, closed := mesh.Verts, mesh.Faces, mesh.Edges, mesh.Closed
	faceCount := mesh.Stats.Triangles
	name := safeStepProductName(productName)

	// —— 实体编号预分配：STEP 允许实体以任意顺序出现，先分配编号让流式写出无需回填。 ——
	nextID := 0
	alloc := func() int { nextID++; return nextID }
	top := make(map[string]int, 24)
	for _, key := range []string{
		"appCtx", "appProto", "prodCtx", "prod", "pdf", "pdCtx", "pd", "pds", "sdr", "rep",
		"shape", "shell", "axis", "ctx", "len", "ang", "solidAng", "unc", "ctx2d",
		"oP", "oZ", "oX", "oVz", "oVx",
	} {
		top[key] = alloc()
	}
	vPoint := make([]int, len(verts))
	vVertex := make([]int, len(verts))
	for i := range verts {
		vPoint[i] = alloc()
		vVertex[i] = alloc()
	}
	f := make([]faceIDs, faceCount)
	for i := 0; i < faceCount; i++ {
		f[i] = faceIDs{
			pp: alloc(), dn: alloc(), dr: alloc(), ax: alloc(),
			plane: alloc(), bound: alloc(), loop: alloc(), face: alloc(),
			oe: [3]int{alloc(), alloc(), alloc()},
		}
	}
	ed := make([]edgeIDs, len(edges))
	for i := range edges {
		ed[i] = edgeIDs{sp: alloc(), dn: alloc(), vec: alloc(), line: alloc(), surf: alloc(), curve: alloc()}
		for range edges[i].Uses {
			ed[i].pcs = append(ed[i].pcs, pcurveIDs{
				pc: alloc(), def: alloc(), line2: alloc(), cp2: alloc(), vec2: alloc(), dir2: alloc(),
			})
		}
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
		fmt.Sprintf("#%d=(GEOMETRIC_REPRESENTATION_CONTEXT(2) PARAMETRIC_REPRESENTATION_CONTEXT() REPRESENTATION_CONTEXT('2D SPACE',''));", top["ctx2d"]),
		fmt.Sprintf("#%d=CARTESIAN_POINT('',(0.0,0.0,0.0));", top["oP"]),
		fmt.Sprintf("#%d=DIRECTION('',(0.0,0.0,1.0));", top["oZ"]),
		fmt.Sprintf("#%d=DIRECTION('',(1.0,0.0,0.0));", top["oX"]),
		fmt.Sprintf("#%d=VECTOR('',#%d,1.0);", top["oVz"], top["oZ"]),
		fmt.Sprintf("#%d=VECTOR('',#%d,1.0);", top["oVx"], top["oX"]),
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

	// —— 顶点 ——
	for i, p := range verts {
		if err := check(write("#%d=CARTESIAN_POINT('',(%s,%s,%s));",
			vPoint[i], fmtStepReal(p[0]), fmtStepReal(p[1]), fmtStepReal(p[2]))); err != nil {
			return nil, err
		}
		if err := check(write("#%d=VERTEX_POINT('',#%d);", vVertex[i], vPoint[i])); err != nil {
			return nil, err
		}
	}

	// —— 每个面的局部坐标系与平面：用第一个顶点作原点、第一条边作参考方向 ——
	faceGeoList := make([]faceGeo, faceCount)
	for i := 0; i < faceCount; i++ {
		a, b, c := int(faces[i*3]), int(faces[i*3+1]), int(faces[i*3+2])
		A, B, C := verts[a], verts[b], verts[c]
		normal := normalize3(cross3(sub3(B, A), sub3(C, A)))
		xAxis := normalize3(sub3(B, A))
		yAxis := cross3(normal, xAxis)
		faceGeoList[i] = faceGeo{a: a, b: b, c: c, A: A, normal: normal, xAxis: xAxis, yAxis: yAxis}
		o := f[i]
		lines := []string{
			fmt.Sprintf("#%d=CARTESIAN_POINT('',(%s,%s,%s));", o.pp, fmtStepReal(A[0]), fmtStepReal(A[1]), fmtStepReal(A[2])),
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.dn, fmtStepReal(normal[0]), fmtStepReal(normal[1]), fmtStepReal(normal[2])),
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.dr, fmtStepReal(xAxis[0]), fmtStepReal(xAxis[1]), fmtStepReal(xAxis[2])),
			fmt.Sprintf("#%d=AXIS2_PLACEMENT_3D('',#%d,#%d,#%d);", o.ax, o.pp, o.dn, o.dr),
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

	// —— 边、3D 直线与两侧面的 2D 参数曲线（PCURVE）——
	for ei, edge := range edges {
		o := ed[ei]
		A, B := verts[edge.A], verts[edge.B]
		delta := sub3(B, A)
		dir := normalize3(delta)
		lines := []string{
			fmt.Sprintf("#%d=CARTESIAN_POINT('',(%s,%s,%s));", o.sp, fmtStepReal(A[0]), fmtStepReal(A[1]), fmtStepReal(A[2])),
			fmt.Sprintf("#%d=DIRECTION('',(%s,%s,%s));", o.dn, fmtStepReal(dir[0]), fmtStepReal(dir[1]), fmtStepReal(dir[2])),
			fmt.Sprintf("#%d=VECTOR('',#%d,1.0);", o.vec, o.dn),
			fmt.Sprintf("#%d=LINE('',#%d,#%d);", o.line, o.sp, o.vec),
		}
		for _, s := range lines {
			if err := check(lw.line(s)); err != nil {
				return nil, err
			}
		}

		pcRefs := make([]string, 0, len(edge.Uses))
		for ui, use := range edge.Uses {
			geo := faceGeoList[use.Fi]
			pc := o.pcs[ui]
			rel := sub3(A, geo.A)
			u0 := dot3(rel, geo.xAxis)
			v0 := dot3(rel, geo.yAxis)
			du := dot3(delta, geo.xAxis)
			dv := dot3(delta, geo.yAxis)
			len2d := math.Hypot(du, dv)
			if len2d == 0 {
				len2d = 1
			}
			pcLines := []string{
				fmt.Sprintf("#%d=DIRECTION('',(%s,%s));", pc.dir2, fmtStepReal(du/len2d), fmtStepReal(dv/len2d)),
				fmt.Sprintf("#%d=VECTOR('',#%d,1.0);", pc.vec2, pc.dir2),
				fmt.Sprintf("#%d=CARTESIAN_POINT('',(%s,%s));", pc.cp2, fmtStepReal(u0), fmtStepReal(v0)),
				fmt.Sprintf("#%d=LINE('',#%d,#%d);", pc.line2, pc.cp2, pc.vec2),
				fmt.Sprintf("#%d=DEFINITIONAL_REPRESENTATION('',(#%d),#%d);", pc.def, pc.line2, top["ctx2d"]),
				fmt.Sprintf("#%d=PCURVE('',#%d,#%d);", pc.pc, f[use.Fi].plane, pc.def),
			}
			for _, s := range pcLines {
				if err := check(lw.line(s)); err != nil {
					return nil, err
				}
			}
			pcRefs = append(pcRefs, fmt.Sprintf("#%d", pc.pc))
		}
		if err := check(write("#%d=SURFACE_CURVE('',#%d,(%s),.PCURVE_S1.);", o.surf, o.line, strings.Join(pcRefs, ","))); err != nil {
			return nil, err
		}
		if err := check(write("#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);", o.curve, vVertex[edge.A], vVertex[edge.B], o.surf)); err != nil {
			return nil, err
		}
	}
	onProgress(68, "正在缝合面片拓扑")
	if err := check(lw.flush()); err != nil {
		return nil, err
	}

	// —— 每个三角面的有向边环与 ADVANCED_FACE ——
	edgeIndexByKey := make(map[uint64]int, len(edges))
	for i, e := range edges {
		edgeIndexByKey[edgeKey(e.A, e.B)] = i
	}
	for fi := 0; fi < faceCount; fi++ {
		a, b, c := int(faces[fi*3]), int(faces[fi*3+1]), int(faces[fi*3+2])
		o := f[fi]
		pairs := [][2]int{{a, b}, {b, c}, {c, a}}
		oeRefs := make([]string, 3)
		for j, p := range pairs {
			u, v := p[0], p[1]
			ei := edgeIndexByKey[edgeKey(u, v)]
			edge := edges[ei]
			flag := ".F."
			if u == edge.A {
				flag = ".T."
			}
			if err := check(write("#%d=ORIENTED_EDGE('',*,*,#%d,%s);", o.oe[j], ed[ei].curve, flag)); err != nil {
				return nil, err
			}
			oeRefs[j] = fmt.Sprintf("#%d", o.oe[j])
		}
		if err := check(write("#%d=EDGE_LOOP('',(%s));", o.loop, strings.Join(oeRefs, ","))); err != nil {
			return nil, err
		}
		if err := check(write("#%d=FACE_BOUND('',#%d,.T.);", o.bound, o.loop)); err != nil {
			return nil, err
		}
		if err := check(write("#%d=ADVANCED_FACE('',(#%d),#%d,.T.);", o.face, o.bound, o.plane)); err != nil {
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
		UnitScale:      unitScale,
		OutputUnit:     OutputUnit,
	}, nil
}

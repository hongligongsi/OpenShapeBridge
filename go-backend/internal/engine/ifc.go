package engine

// ifc.go 实现轻量 IFC-SPF（ISO-10303-21）几何提取，直接写出二进制 STL 供查看器渲染。
//
// 为什么自己解析而不捆绑 IfcOpenShell：
//   - IfcOpenShell 采用 LGPLv3 并依赖 Boost / OCCT，在 Windows MinGW 单二进制里构建与分发负担很重；
//   - 大多数 BIM 软件导出的 IFC 都会携带「三角化面集」或「面片 B-Rep」表达（IFCTRIANGULATEDFACESET /
//     IFCPOLYGONALFACESET / IFCFACETEDBREP + IFCCLOSEDSHELL），这些是纯数据，可以稳定解析；
//   - 对于只含参数化构件定义、没有网格/面片几何的 IFC，本解析器会明确报 E_IFC_NO_GEOMETRY，
//     绝不伪造预览，用户可改用授权转换器或从 BIM 软件重新导出带面片的 IFC。
//
// 支持的实体（IFC4 / IFC2x3 共有部分）：
//   IFCCARTESIANPOINT、IFCPOLYLOOP、IFCFACEBOUND、IFCFACEOUTERBOUND、
//   IFCFACESURFACE、IFCFACE、IFCCLOSEDSHELL、IFCOPENSHELL、
//   IFCSHELLBASEDSURFACEMODEL、IFCFACETEDBREP、
//   IFCTRIANGULATEDFACESET、IFCPOLYGONALFACESET。
import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
	"strconv"
	"strings"

	"openshapebridge/internal/config"
)

type ifcEntity struct {
	name string
	args []string // 顶层参数（括号与字符串已剥离）
}

// ifcSplitTopLevel 按逗号切分 IFC 参数列表，忽略嵌套括号与单引号字符串里的逗号。
func ifcSplitTopLevel(s string) []string {
	var out []string
	depth := 0
	inStr := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			inStr = !inStr
		case '(', '[':
			if !inStr {
				depth++
			}
		case ')', ']':
			if !inStr && depth > 0 {
				depth--
			}
		case ',':
			if !inStr && depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	return out
}

// ifcRef 从参数里提取 "#123" 形式的实体引用；$ / * / 空值返回 0。
func ifcRef(s string) int {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '#' {
		return 0
	}
	n, err := strconv.Atoi(s[1:])
	if err != nil {
		return 0
	}
	return n
}

// ifcRefList 从 "#1,#2,#3" 或 "(#1,#2,#3)" 中提取全部实体引用。
func ifcRefList(s string) []int {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "(")
	s = strings.TrimSuffix(s, ")")
	var out []int
	for _, part := range ifcSplitTopLevel(s) {
		if id := ifcRef(part); id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// ifcNum 解析 IFC 实数（支持科学计数法与负号）。
func ifcNum(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ifcParseEntities 扫描 DATA 段，按实体编号建立索引。
// 逐字符切分 ';' 而不是按行：IFC-SPF 允许一条实体语句跨多行。
func ifcParseEntities(data []byte) map[int]ifcEntity {
	text := string(data)
	// 只用 DATA 段，跳过 HEADER 中的 FILE_NAME 等同样带括号的语句
	lower := strings.ToLower(text)
	dataStart := strings.Index(lower, "data;")
	if dataStart < 0 {
		return nil
	}
	text = text[dataStart+len("data;"):]
	if end := strings.Index(strings.ToLower(text), "endsec;"); end >= 0 {
		text = text[:end]
	}
	entities := make(map[int]ifcEntity)
	for _, stmt := range strings.Split(text, ";") {
		stmt = strings.TrimSpace(stmt)
		if len(stmt) < 4 || stmt[0] != '#' {
			continue
		}
		eq := strings.IndexByte(stmt, '=')
		if eq < 0 {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(stmt[1:eq]))
		if err != nil {
			continue
		}
		rest := strings.TrimSpace(stmt[eq+1:])
		open := strings.IndexByte(rest, '(')
		closeIdx := strings.LastIndexByte(rest, ')')
		if open < 0 || closeIdx <= open {
			continue
		}
		name := strings.ToUpper(strings.TrimSpace(rest[:open]))
		entities[id] = ifcEntity{name: name, args: ifcSplitTopLevel(rest[open+1 : closeIdx])}
	}
	return entities
}

// ifcPoint 解析 IFCCARTESIANPOINT 的 (x,y[,z]) 坐标。
func ifcPoint(e ifcEntity) ([3]float64, bool) {
	var p [3]float64
	if len(e.args) == 0 {
		return p, false
	}
	coords := strings.TrimSpace(e.args[0])
	coords = strings.TrimPrefix(coords, "(")
	coords = strings.TrimSuffix(coords, ")")
	parts := ifcSplitTopLevel(coords)
	if len(parts) < 2 {
		return p, false
	}
	x, okX := ifcNum(parts[0])
	y, okY := ifcNum(parts[1])
	z, okZ := 0.0, true
	if len(parts) >= 3 {
		z, okZ = ifcNum(parts[2])
	}
	if !okX || !okY || !okZ {
		return p, false
	}
	return [3]float64{x, y, z}, true
}

// ifcGeometry 收集出的三角面顶点序列（每 9 个 float64 为一个三角形）。
type ifcGeometry struct {
	triangles [][3][3]float64
	points    map[int][3]float64
	capped    bool
}

func (g *ifcGeometry) point(id int) ([3]float64, bool) {
	p, ok := g.points[id]
	return p, ok
}

// addTriangle 写入一个三角形并做退化面与上限检查。
func (g *ifcGeometry) addTriangle(a, b, c [3]float64) {
	ax, ay, az := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	bx, by, bz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	nx, ny, nz := ay*bz-az*by, az*bx-ax*bz, ax*by-ay*bx
	if nx*nx+ny*ny+nz*nz < 1e-20 || len(g.triangles) >= configMaxPreviewTriangles() {
		return
	}
	g.triangles = append(g.triangles, [3][3]float64{a, b, c})
}

// addPolygon 用扇形剖分把一个多边形（点引用列表）拆成三角形。
func (g *ifcGeometry) addPolygon(ids []int) {
	if len(ids) < 3 {
		return
	}
	p0, ok := g.point(ids[0])
	if !ok {
		return
	}
	for i := 1; i+1 < len(ids) && !g.capped; i++ {
		p1, ok1 := g.point(ids[i])
		p2, ok2 := g.point(ids[i+1])
		if !ok1 || !ok2 {
			continue
		}
		g.addTriangle(p0, p1, p2)
		if len(g.triangles) >= configMaxPreviewTriangles() {
			g.capped = true
		}
	}
}

// configMaxPreviewTriangles 复用 STL 三角面上限，避免 IFC 面片耗尽内存。
func configMaxPreviewTriangles() int {
	return config.MaxSTLTriangles
}

// ifcCollectLoops 递归收集某个实体引用的所有 IFCPOLYLOOP 点列表（外轮廓优先，跳过内孔避免重复面）。
func ifcCollectLoops(entities map[int]ifcEntity, id int, depth int, out *[][]int) {
	if depth > 16 || id <= 0 {
		return
	}
	e, ok := entities[id]
	if !ok {
		return
	}
	switch e.name {
	case "IFCPOLYLOOP":
		*out = append(*out, ifcRefList(e.args[0]))
	case "IFCFACEOUTERBOUND", "IFCFACEBOUND":
		if len(e.args) > 0 {
			ifcCollectLoops(entities, ifcRef(e.args[0]), depth+1, out)
		}
	case "IFCFACESURFACE":
		// IFC 2x3 的常见表达：IFCFACESURFACE(outer_bound)
		if len(e.args) > 0 {
			ifcCollectLoops(entities, ifcRef(e.args[0]), depth+1, out)
		}
	case "IFCFACE", "IFCCLOSEDSHELL", "IFCOPENSHELL", "IFCSHELLBASEDSURFACEMODEL", "IFCFACETEDBREP", "IFCOPENINGSHELL":
		var refs []int
		if len(e.args) == 1 {
			refs = ifcRefList(e.args[0])
		} else {
			for _, a := range e.args {
				if ref := ifcRef(a); ref > 0 {
					refs = append(refs, ref)
				}
			}
		}
		for _, ref := range refs {
			ifcCollectLoops(entities, ref, depth+1, out)
		}
	}
}

// ifcUnitScaleToMm 从 IFC 单位定义中提取 LENGTHUNIT → mm 的换算系数。
// 只认 IFCSIUNIT（SI 单位 + 词头）；识别不出时按毫米（系数 1）处理——与轻量解析器
// 旧版行为一致，宁可保守也不猜测造成尺寸突变。用于回退链路的网格重建 STEP。
func ifcUnitScaleToMm(data []byte) float64 {
	entities := ifcParseEntities(data)
	for _, e := range entities {
		if e.name != "IFCSIUNIT" || len(e.args) < 4 {
			continue
		}
		if !strings.Contains(strings.ToUpper(e.args[1]), "LENGTHUNIT") {
			continue
		}
		// IFCSIUNIT(dimensions, .LENGTHUNIT., prefix, .NAME.)
		prefix := strings.ToUpper(strings.Trim(e.args[2], "."))
		name := strings.ToUpper(strings.Trim(e.args[3], "."))
		if name != "METRE" {
			return 1
		}
		switch prefix {
		case "MILLI":
			return 1
		case "CENTI":
			return 10
		case "", "$":
			return 1000
		case "KILO":
			return 1000000
		default:
			return 1
		}
	}
	return 1
}

// parseIFCToTriangles 解析 IFC 文本并提取三角面。
func parseIFCToTriangles(data []byte) ([][3][3]float64, error) {
	entities := ifcParseEntities(data)
	if len(entities) == 0 {
		return nil, newError("E_IFC_FORMAT", "无法解析该 IFC 文件，可能不是有效的 IFC-SPF 文本。", 400,
			"请确认文件为 STEP Physical File 格式的 .ifc（ISO-10303-21），而非 IFCXML 或压缩包。")
	}
	g := &ifcGeometry{points: make(map[int][3]float64)}
	for id, e := range entities {
		if e.name == "IFCCARTESIANPOINT" {
			if p, ok := ifcPoint(e); ok {
				g.points[id] = p
			}
		}
	}
	// 先处理显式三角化面集（精度最高，且不会有扇形剖分的凹多边形问题）
	for _, e := range entities {
		if e.name != "IFCTRIANGULATEDFACESET" || len(e.args) < 4 {
			continue
		}
		pointIDs := ifcRefList(e.args[0])
		triLists := ifcSplitTopLevel(strings.Trim(e.args[3], "()"))
		for _, tri := range triLists {
			idx := ifcRefList("(" + strings.Trim(tri, "()") + ")")
			// IFCTRIANGULATEDFACESET 的索引是 1-based 的 points 数组下标，不是 #id
			if len(idx) != 3 {
				continue
			}
			var vs [3][3]float64
			valid := true
			for k, pos := range idx {
				if pos < 1 || pos > len(pointIDs) {
					valid = false
					break
				}
				p, ok := g.point(pointIDs[pos-1])
				if !ok {
					valid = false
					break
				}
				vs[k] = p
			}
			if valid {
				g.addTriangle(vs[0], vs[1], vs[2])
			}
			if g.capped {
				break
			}
		}
	}
	// 处理多边形面集（索引同样为 1-based）
	for _, e := range entities {
		if e.name != "IFCPOLYGONALFACESET" || len(e.args) < 4 || g.capped {
			continue
		}
		pointIDs := ifcRefList(e.args[0])
		for _, poly := range ifcSplitTopLevel(strings.Trim(e.args[3], "()")) {
			pos := ifcRefList("(" + strings.Trim(poly, "()") + ")")
			var ids []int
			for _, p := range pos {
				if p >= 1 && p <= len(pointIDs) {
					ids = append(ids, pointIDs[p-1])
				}
			}
			g.addPolygon(ids)
			if g.capped {
				break
			}
		}
	}
	// 再处理面片 B-Rep（IFCFACETEDBREP 等）引用到的 POLYLOOP
	if len(g.triangles) == 0 {
		for id, e := range entities {
			switch e.name {
			case "IFCFACETEDBREP", "IFCSHELLBASEDSURFACEMODEL", "IFCCLOSEDSHELL", "IFCOPENSHELL", "IFCFACE":
				var loops [][]int
				ifcCollectLoops(entities, id, 0, &loops)
				for _, loop := range loops {
					g.addPolygon(loop)
					if g.capped {
						break
					}
				}
			}
			if g.capped {
				break
			}
		}
	}
	if len(g.triangles) == 0 {
		return nil, newError("E_IFC_NO_GEOMETRY",
			"该 IFC 文件中没有可提取的三角化或面片几何。", 400,
			"部分 IFC 仅保存参数化墙/柱定义，不含网格；请从 BIM 软件导出带面片几何的 IFC，或使用本机授权转换器。")
	}
	return g.triangles, nil
}

// writeBinarySTL 把三角面写出为标准二进制 STL（80 字节头 + uint32 面数 + 每面 50 字节）。
func writeBinarySTL(path string, triangles [][3][3]float64, header string) error {
	file, err := os.Create(path)
	if err != nil {
		return newError("E_PREVIEW_WRITE", "无法写入预览网格文件。", 500, "请检查本机临时目录权限与磁盘空间。")
	}
	defer file.Close()
	w := bufio.NewWriterSize(file, 256*1024)
	var head [80]byte
	copy(head[:], header)
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(len(triangles))); err != nil {
		return err
	}
	var rec [50]byte
	for _, tri := range triangles {
		a, b, c := tri[0], tri[1], tri[2]
		ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
		vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
		nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		lenSq := nx*nx + ny*ny + nz*nz
		if lenSq > 0 {
			inv := 1 / math.Sqrt(lenSq)
			nx, ny, nz = nx*inv, ny*inv, nz*inv
		}
		vals := [12]float32{
			float32(nx), float32(ny), float32(nz),
			float32(a[0]), float32(a[1]), float32(a[2]),
			float32(b[0]), float32(b[1]), float32(b[2]),
			float32(c[0]), float32(c[1]), float32(c[2]),
		}
		for i, v := range vals {
			binary.LittleEndian.PutUint32(rec[i*4:], math.Float32bits(v))
		}
		binary.LittleEndian.PutUint16(rec[48:], 0)
		if _, err := w.Write(rec[:]); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return nil
}

// ParseIFCToSTL 解析 IFC 文件并写出二进制 STL，返回三角面数。
func ParseIFCToSTL(inputPath, outputPath string) (int, error) {
	data, err := os.ReadFile(inputPath)
	if err != nil {
		return 0, newError("E_IFC_READ", "读取 IFC 文件失败。", 400, "")
	}
	triangles, err := parseIFCToTriangles(data)
	if err != nil {
		return 0, err
	}
	if err := writeBinarySTL(outputPath, triangles, "OpenShapeBridge IFC Preview"); err != nil {
		return 0, err
	}
	return len(triangles), nil
}

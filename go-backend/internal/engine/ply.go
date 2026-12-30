package engine

// ply.go 是内置 PLY 网格解析器。
//
// 为什么自己写：OCCT 7.9 的 DE 组件只支持 PLY「写出」、不支持读取（DEPLY_Provider 明确
// 标注 import isn't supported），因此 PLY 在 Go 侧解析；解析后得到的扁平三角面与 STL
// 走完全相同的「焊点 → 共面合并 → 流式 STEP AP214」链路，保证精度口径一致。
//
// 支持范围：ASCII、binary_little_endian、binary_big_endian 三种编码；顶点属性按名称
// 读取 x / y / z（顺序任意、可有其他属性）；面按 vertex_indices / vertex_index 列表属性
// 读取，任意多边形面以扇形三角化；其它 element / 属性按类型完整跳过。
// 不支持：面元素出现在顶点元素之前、顶点缺少 x/y/z、点云（无面片）——均返回可读错误。

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"unsafe"
)

// PLYResult 是 ParsePLY 的产出。
//   - Kind："ascii" / "binary_little_endian" / "binary_big_endian"，记录实际编码。
//   - Vertices / Faces：源文件声明的顶点数与多边形面数。
//   - TriangleCount / Triangles：三角化后的面数与扁平坐标（每 9 个 float64 一个三角面）。
type PLYResult struct {
	Kind          string
	Vertices      int
	Faces         int
	TriangleCount int
	Triangles     []float64
}

// plyEncoding 表示 PLY 数据区的编码方式。
type plyEncoding int

const (
	plyASCII plyEncoding = iota
	plyBinaryLE
	plyBinaryBE
)

// plyScalar 是 PLY 标量属性的类型枚举。
type plyScalar int

const (
	plyScalarUnknown plyScalar = iota
	plyScalarInt8
	plyScalarUInt8
	plyScalarInt16
	plyScalarUInt16
	plyScalarInt32
	plyScalarUInt32
	plyScalarFloat32
	plyScalarFloat64
)

// plyScalarSize 返回标量类型在二进制编码中的字节数；未知类型返回 0。
func plyScalarSize(t plyScalar) int {
	switch t {
	case plyScalarInt8, plyScalarUInt8:
		return 1
	case plyScalarInt16, plyScalarUInt16:
		return 2
	case plyScalarInt32, plyScalarUInt32, plyScalarFloat32:
		return 4
	case plyScalarFloat64:
		return 8
	default:
		return 0
	}
}

// parsePLYScalarType 把属性类型名映射为枚举，兼容 PLY 标准名与常见别名。
func parsePLYScalarType(name string) (plyScalar, bool) {
	switch name {
	case "char", "int8":
		return plyScalarInt8, true
	case "uchar", "uint8":
		return plyScalarUInt8, true
	case "short", "int16":
		return plyScalarInt16, true
	case "ushort", "uint16":
		return plyScalarUInt16, true
	case "int", "int32":
		return plyScalarInt32, true
	case "uint", "uint32":
		return plyScalarUInt32, true
	case "float", "float32":
		return plyScalarFloat32, true
	case "double", "float64":
		return plyScalarFloat64, true
	default:
		return plyScalarUnknown, false
	}
}

// plyProperty 描述 element 的一个属性：标量属性只填 scalar；列表属性填 isList + countType + itemType。
type plyProperty struct {
	name      string
	scalar    plyScalar
	isList    bool
	countType plyScalar
	itemType  plyScalar
}

// plyElement 描述一个 element：名字、行数与属性列表。
type plyElement struct {
	name  string
	count int
	props []plyProperty
}

// plyHeader 是解析后的文件头。
type plyHeader struct {
	enc          plyEncoding
	elements     []plyElement
	vertexElem   int // elements 下标；-1 表示不存在
	faceElem     int // elements 下标；-1 表示不存在
	faceListProp int // face element 里承载顶点索引的列表属性下标
	faceCount    int
	vertexCount  int
	headerEnd    int // 数据区起始字节偏移
}

// plyError 构造面向用户的 PLY 解析错误。
func plyError(code, msg, hint string) error {
	return newError(code, msg, 400, hint)
}

// ParsePLY 解析 PLY 字节流并三角化为扁平顶点坐标（每 9 个 float64 一个三角面）。
// maxTriangles 是三角面上限（≤0 时用 config.MaxSTLTriangles 由调用方传入的默认值）。
func ParsePLY(data []byte, maxTriangles int) (*PLYResult, error) {
	if len(data) == 0 {
		return nil, plyError("E_PLY_FORMAT", "PLY 文件为空，无法解析。", "")
	}
	hdr, err := parsePLYHeader(data)
	if err != nil {
		return nil, err
	}
	if hdr.faceElem < 0 || hdr.faceCount == 0 {
		return nil, plyError("E_PLY_NO_FACE", "该 PLY 文件不含面片（可能是点云），无法转换为 STEP 实体。",
			"请确认源文件包含三角面 / 多边形面，而不仅是顶点坐标。")
	}
	if hdr.vertexElem < 0 || hdr.vertexCount == 0 {
		return nil, plyError("E_PLY_FORMAT", "PLY 文件缺少顶点数据。", "")
	}
	if hdr.vertexElem > hdr.faceElem {
		return nil, plyError("E_PLY_FORMAT", "PLY 文件中面元素出现在顶点元素之前，当前解析器不支持该顺序。",
			"请用常见建模软件重新导出 PLY。")
	}

	kindName := map[plyEncoding]string{
		plyASCII:    "ascii",
		plyBinaryLE: "binary_little_endian",
		plyBinaryBE: "binary_big_endian",
	}[hdr.enc]

	// 顶点坐标：每顶点 3 个 float64，按顶点下标索引供面引用。
	verts := make([]float64, 0, hdr.vertexCount*3)
	triangles := make([]float64, 0, 512*9)
	triCount := 0

	// 每个 face 行的临时索引缓冲，复用避免逐面分配。
	indices := make([]int, 0, 8)

	appendTriangle := func(a, b, c int) error {
		if a < 0 || b < 0 || c < 0 || a >= hdr.vertexCount || b >= hdr.vertexCount || c >= hdr.vertexCount {
			return plyError("E_PLY_FORMAT", "PLY 面片引用了不存在的顶点下标。", "请确认文件未被截断或损坏。")
		}
		if maxTriangles > 0 && triCount >= maxTriangles {
			return plyError("E_MESH_TOO_DENSE", "模型三角面数超过本机稳定转换上限。",
				"请先在建模软件中减面或简化网格后重试；上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。")
		}
		ao, bo, co := a*3, b*3, c*3
		triangles = append(triangles,
			verts[ao], verts[ao+1], verts[ao+2],
			verts[bo], verts[bo+1], verts[bo+2],
			verts[co], verts[co+1], verts[co+2])
		triCount++
		return nil
	}

	if hdr.enc == plyASCII {
		sc := &plyASCIIScanner{data: data, pos: hdr.headerEnd}
		for ei := range hdr.elements {
			elem := &hdr.elements[ei]
			isVertex := ei == hdr.vertexElem
			isFace := ei == hdr.faceElem
			for row := 0; row < elem.count; row++ {
				if isVertex {
					var x, y, z float64
					hasX, hasY, hasZ := false, false, false
					for pi := range elem.props {
						p := &elem.props[pi]
						if p.isList {
							// 顶点里出现列表属性：完整跳过。
							cnt, err := sc.nextInt(p.countType)
							if err != nil {
								return nil, err
							}
							if err := sc.skipTokens(cnt); err != nil {
								return nil, err
							}
							continue
						}
						if p.name == "x" || p.name == "y" || p.name == "z" {
							v, err := sc.nextFloat()
							if err != nil {
								return nil, err
							}
							switch p.name {
							case "x":
								x, hasX = v, true
							case "y":
								y, hasY = v, true
							case "z":
								z, hasZ = v, true
							}
						} else if _, err := sc.next(); err != nil {
							return nil, err
						}
					}
					if !hasX || !hasY || !hasZ {
						return nil, plyError("E_PLY_FORMAT", "PLY 顶点缺少 x / y / z 坐标属性。", "")
					}
					verts = append(verts, x, y, z)
				} else if isFace {
					indices = indices[:0]
					for pi := range elem.props {
						p := &elem.props[pi]
						if p.isList {
							cnt, err := sc.nextInt(p.countType)
							if err != nil {
								return nil, err
							}
							if cnt < 0 {
								return nil, plyError("E_PLY_FORMAT", "PLY 面片的顶点个数为负数。", "")
							}
							if pi == hdr.faceListProp {
								for j := 0; j < cnt; j++ {
									idx, err := sc.nextIndex(p.itemType)
									if err != nil {
										return nil, err
									}
									indices = append(indices, idx)
								}
							} else if err := sc.skipTokens(cnt); err != nil {
								return nil, err
							}
						} else if _, err := sc.next(); err != nil {
							return nil, err
						}
					}
					if err := triangulateFace(indices, appendTriangle); err != nil {
						return nil, err
					}
				} else {
					// 其他 element：按属性类型完整跳过整行。
					if err := sc.skipASCIIScalarRow(elem.props); err != nil {
						return nil, err
					}
				}
			}
		}
	} else {
		rd := &plyBinaryScanner{data: data, pos: hdr.headerEnd, order: binary.ByteOrder(binary.LittleEndian)}
		if hdr.enc == plyBinaryBE {
			rd.order = binary.BigEndian
		}
		for ei := range hdr.elements {
			elem := &hdr.elements[ei]
			isVertex := ei == hdr.vertexElem
			isFace := ei == hdr.faceElem
			for row := 0; row < elem.count; row++ {
				if isVertex {
					var x, y, z float64
					hasX, hasY, hasZ := false, false, false
					for pi := range elem.props {
						p := &elem.props[pi]
						if p.isList {
							cnt, err := rd.readInt(p.countType)
							if err != nil {
								return nil, err
							}
							if cnt < 0 {
								return nil, plyError("E_PLY_FORMAT", "PLY 列表属性长度为负数。", "")
							}
							if err := rd.skip(int64(cnt) * int64(plyScalarSize(p.itemType))); err != nil {
								return nil, err
							}
							continue
						}
						if p.name == "x" || p.name == "y" || p.name == "z" {
							v, err := rd.readFloat(p.scalar)
							if err != nil {
								return nil, err
							}
							switch p.name {
							case "x":
								x, hasX = v, true
							case "y":
								y, hasY = v, true
							case "z":
								z, hasZ = v, true
							}
						} else if err := rd.skip(int64(plyScalarSize(p.scalar))); err != nil {
							return nil, err
						}
					}
					if !hasX || !hasY || !hasZ {
						return nil, plyError("E_PLY_FORMAT", "PLY 顶点缺少 x / y / z 坐标属性。", "")
					}
					verts = append(verts, x, y, z)
				} else if isFace {
					indices = indices[:0]
					for pi := range elem.props {
						p := &elem.props[pi]
						if p.isList {
							cnt, err := rd.readInt(p.countType)
							if err != nil {
								return nil, err
							}
							if cnt < 0 {
								return nil, plyError("E_PLY_FORMAT", "PLY 面片的顶点个数为负数。", "")
							}
							if pi == hdr.faceListProp {
								for j := 0; j < cnt; j++ {
									idx, err := rd.readInt(p.itemType)
									if err != nil {
										return nil, err
									}
									indices = append(indices, int(idx))
								}
							} else if err := rd.skip(int64(cnt) * int64(plyScalarSize(p.itemType))); err != nil {
								return nil, err
							}
						} else if err := rd.skip(int64(plyScalarSize(p.scalar))); err != nil {
							return nil, err
						}
					}
					if err := triangulateFace(indices, appendTriangle); err != nil {
						return nil, err
					}
				} else {
					// 其他 element：按属性定义跳过整行（列表属性先读计数再跳过元素）。
					for pi := range elem.props {
						p := &elem.props[pi]
						if p.isList {
							cnt, err := rd.readInt(p.countType)
							if err != nil {
								return nil, err
							}
							if cnt < 0 {
								return nil, plyError("E_PLY_FORMAT", "PLY 列表属性长度为负数。", "")
							}
							if err := rd.skip(int64(cnt) * int64(plyScalarSize(p.itemType))); err != nil {
								return nil, err
							}
						} else if err := rd.skip(int64(plyScalarSize(p.scalar))); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}

	if int64(len(verts)/3) != int64(hdr.vertexCount) {
		return nil, plyError("E_PLY_FORMAT", "PLY 顶点数据不完整，与文件头声明的数量不一致。", "请确认文件未被截断。")
	}
	if triCount == 0 {
		return nil, plyError("E_PLY_NO_FACE", "该 PLY 文件的顶点未能组成任何三角面。", "")
	}
	return &PLYResult{
		Kind: kindName, Vertices: hdr.vertexCount, Faces: hdr.faceCount,
		TriangleCount: triCount, Triangles: triangles,
	}, nil
}

// triangulateFace 把任意多边形面（顶点下标列表）按扇形三角化后逐个回调输出。
// 少于 3 个顶点的面直接忽略；空面或退化面不报错，交给后续拓扑修复统一告警。
func triangulateFace(indices []int, add func(a, b, c int) error) error {
	if len(indices) < 3 {
		return nil
	}
	v0 := indices[0]
	for i := 1; i+1 < len(indices); i++ {
		if err := add(v0, indices[i], indices[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// parsePLYHeader 解析 ASCII 文件头：校验 "ply"、format、element/property，
// 定位顶点 / 面元素与面索引列表属性，并返回数据区起始偏移。
func parsePLYHeader(data []byte) (*plyHeader, error) {
	hdr := &plyHeader{vertexElem: -1, faceElem: -1, faceListProp: -1}
	pos := 0
	lineNo := 0
	formatSeen := false
	if len(data) < 3 || string(data[:3]) != "ply" {
		return nil, plyError("E_PLY_FORMAT", "无法识别该 PLY 文件：缺少 ply 文件头。",
			"请确认文件为有效的 PLY 网格文件，或重新从建模软件导出。")
	}
	for pos < len(data) {
		lineEnd := pos
		for lineEnd < len(data) && data[lineEnd] != '\n' {
			lineEnd++
		}
		line := strings.TrimSpace(string(data[pos:lineEnd]))
		nextPos := lineEnd
		if nextPos < len(data) {
			nextPos++ // 跳过 '\n'
		}
		lineNo++
		if lineNo == 1 {
			if line != "ply" {
				return nil, plyError("E_PLY_FORMAT", "无法识别该 PLY 文件：文件头第一行不是 ply。", "")
			}
			pos = nextPos
			continue
		}
		if line == "" || strings.HasPrefix(line, "comment") || strings.HasPrefix(line, "obj_info") {
			pos = nextPos
			continue
		}
		fields := strings.Fields(line)
		switch fields[0] {
		case "format":
			if len(fields) < 2 {
				return nil, plyError("E_PLY_FORMAT", "PLY 文件头的 format 行不完整。", "")
			}
			switch fields[1] {
			case "ascii":
				hdr.enc = plyASCII
			case "binary_little_endian":
				hdr.enc = plyBinaryLE
			case "binary_big_endian":
				hdr.enc = plyBinaryBE
			default:
				return nil, plyError("E_PLY_FORMAT", "不支持的 PLY 编码格式："+fields[1]+"。",
					"支持 ascii / binary_little_endian / binary_big_endian。")
			}
			formatSeen = true
		case "element":
			if len(fields) < 3 {
				return nil, plyError("E_PLY_FORMAT", "PLY 文件头的 element 行不完整。", "")
			}
			count, err := strconv.Atoi(fields[2])
			if err != nil || count < 0 {
				return nil, plyError("E_PLY_FORMAT", "PLY element 的元素个数不是合法非负整数。", "")
			}
			// 防御恶意/损坏头：声明的元素数不可能超过数据字节数（每个顶点/面至少占几个字节）。
			if count > len(data) {
				return nil, plyError("E_PLY_FORMAT", "PLY 文件头声明的元素数量远大于文件实际长度，文件可能已损坏。", "")
			}
			hdr.elements = append(hdr.elements, plyElement{name: fields[1], count: count})
		case "property":
			if len(hdr.elements) == 0 {
				return nil, plyError("E_PLY_FORMAT", "PLY 文件头中的 property 出现在 element 之前。", "")
			}
			elem := &hdr.elements[len(hdr.elements)-1]
			if len(fields) >= 2 && fields[1] == "list" {
				if len(fields) < 5 {
					return nil, plyError("E_PLY_FORMAT", "PLY 列表属性定义不完整。", "")
				}
				ct, ok1 := parsePLYScalarType(fields[2])
				it, ok2 := parsePLYScalarType(fields[3])
				if !ok1 || !ok2 {
					return nil, plyError("E_PLY_FORMAT", "PLY 列表属性使用了不支持的类型："+fields[2]+" / "+fields[3]+"。", "")
				}
				elem.props = append(elem.props, plyProperty{name: fields[4], isList: true, countType: ct, itemType: it})
			} else {
				if len(fields) < 3 {
					return nil, plyError("E_PLY_FORMAT", "PLY 属性定义不完整。", "")
				}
				st, ok := parsePLYScalarType(fields[1])
				if !ok {
					return nil, plyError("E_PLY_FORMAT", "PLY 属性使用了不支持的类型："+fields[1]+"。", "")
				}
				elem.props = append(elem.props, plyProperty{name: fields[2], scalar: st})
			}
		case "end_header":
			if !formatSeen {
				return nil, plyError("E_PLY_FORMAT", "PLY 文件头缺少 format 定义。", "")
			}
			hdr.headerEnd = nextPos
			// 定位顶点与面元素，并检查面索引列表属性。
			for i := range hdr.elements {
				switch hdr.elements[i].name {
				case "vertex":
					hdr.vertexElem = i
					hdr.vertexCount = hdr.elements[i].count
				case "face":
					hdr.faceElem = i
					hdr.faceCount = hdr.elements[i].count
				}
			}
			if hdr.vertexElem < 0 {
				return nil, plyError("E_PLY_FORMAT", "PLY 文件缺少 vertex 元素。", "")
			}
			if err := checkVertexProps(&hdr.elements[hdr.vertexElem]); err != nil {
				return nil, err
			}
			if hdr.faceElem >= 0 {
				face := &hdr.elements[hdr.faceElem]
				// 优先按标准名单查找，其次取第一个列表属性。
				for pi := range face.props {
					if !face.props[pi].isList {
						continue
					}
					if face.props[pi].name == "vertex_indices" || face.props[pi].name == "vertex_index" {
						hdr.faceListProp = pi
						break
					}
					if hdr.faceListProp < 0 {
						hdr.faceListProp = pi
					}
				}
				if face.count > 0 && hdr.faceListProp < 0 {
					return nil, plyError("E_PLY_FORMAT", "PLY 面元素缺少顶点索引列表属性。", "")
				}
			}
			return hdr, nil
		default:
			return nil, plyError("E_PLY_FORMAT", "PLY 文件头出现无法识别的行："+line+"。", "")
		}
		pos = nextPos
	}
	return nil, plyError("E_PLY_FORMAT", "PLY 文件头不完整：缺少 end_header。", "")
}

// checkVertexProps 校验 vertex 元素包含标量类型的 x / y / z 属性。
func checkVertexProps(elem *plyElement) error {
	hasX, hasY, hasZ := false, false, false
	for i := range elem.props {
		p := &elem.props[i]
		if p.isList {
			continue
		}
		switch p.name {
		case "x":
			hasX = true
		case "y":
			hasY = true
		case "z":
			hasZ = true
		}
	}
	if !hasX || !hasY || !hasZ {
		return plyError("E_PLY_FORMAT", "PLY 顶点元素缺少 x / y / z 坐标属性。", "")
	}
	return nil
}

// plyASCIIScanner 是 ASCII 数据区的零分配分词器：每次调用返回 data 的子切片。
type plyASCIIScanner struct {
	data []byte
	pos  int
}

func (s *plyASCIIScanner) skipSpace() {
	for s.pos < len(s.data) {
		c := s.data[s.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			s.pos++
			continue
		}
		break
	}
}

// next 读取下一个空白分隔的 token。
func (s *plyASCIIScanner) next() ([]byte, error) {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return nil, plyError("E_PLY_FORMAT", "PLY 数据区提前结束，文件可能已被截断。", "")
	}
	start := s.pos
	for s.pos < len(s.data) {
		c := s.data[s.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			break
		}
		s.pos++
	}
	return s.data[start:s.pos], nil
}

// nextFloat 读取下一个浮点数（整数写法也兼容）。
func (s *plyASCIIScanner) nextFloat() (float64, error) {
	tok, err := s.next()
	if err != nil {
		return 0, err
	}
	v, perr := strconv.ParseFloat(unsafe.String(unsafe.SliceData(tok), len(tok)), 64)
	if perr != nil {
		return 0, plyError("E_PLY_FORMAT", "PLY 坐标不是合法的数字。", "")
	}
	return v, nil
}

// nextInt 读取下一个整数（用于列表计数 / 索引）。
func (s *plyASCIIScanner) nextInt(_ plyScalar) (int, error) {
	tok, err := s.next()
	if err != nil {
		return 0, err
	}
	v, perr := strconv.ParseInt(unsafe.String(unsafe.SliceData(tok), len(tok)), 10, 64)
	if perr != nil {
		return 0, plyError("E_PLY_FORMAT", "PLY 面片索引不是合法的整数。", "")
	}
	return int(v), nil
}

// nextIndex 读取面顶点索引：ASCII 编码下与整数相同，独立出来是为了与二进制读取接口对齐。
func (s *plyASCIIScanner) nextIndex(t plyScalar) (int, error) {
	return s.nextInt(t)
}

// skipTokens 跳过 n 个 token。
func (s *plyASCIIScanner) skipTokens(n int) error {
	for i := 0; i < n; i++ {
		if _, err := s.next(); err != nil {
			return err
		}
	}
	return nil
}

// skipASCIIScalarRow 跳过一个非顶点 / 非面 element 的整行属性数据。
func (s *plyASCIIScanner) skipASCIIScalarRow(props []plyProperty) error {
	for i := range props {
		p := &props[i]
		if p.isList {
			cnt, err := s.nextInt(p.countType)
			if err != nil {
				return err
			}
			if cnt < 0 {
				return plyError("E_PLY_FORMAT", "PLY 列表属性长度为负数。", "")
			}
			if err := s.skipTokens(cnt); err != nil {
				return err
			}
		} else if _, err := s.next(); err != nil {
			return err
		}
	}
	return nil
}

// plyBinaryScanner 是二进制数据区扫描器，按指定字节序读取标量。
type plyBinaryScanner struct {
	data  []byte
	pos   int
	order binary.ByteOrder
}

func (r *plyBinaryScanner) ensure(n int) error {
	if n < 0 || r.pos < 0 || r.pos+n > len(r.data) {
		return plyError("E_PLY_FORMAT", "PLY 二进制数据区提前结束，文件可能已被截断。", "")
	}
	return nil
}

func (r *plyBinaryScanner) skip(n int64) error {
	if n < 0 || n > int64(len(r.data)-r.pos) {
		return plyError("E_PLY_FORMAT", "PLY 二进制数据区提前结束，文件可能已被截断。", "")
	}
	r.pos += int(n)
	return nil
}

// readFloat 读取一个标量并转成 float64（整数类型按有符号 / 无符号正确解释）。
func (r *plyBinaryScanner) readFloat(t plyScalar) (float64, error) {
	switch t {
	case plyScalarInt8:
		if err := r.ensure(1); err != nil {
			return 0, err
		}
		v := float64(int8(r.data[r.pos]))
		r.pos++
		return v, nil
	case plyScalarUInt8:
		if err := r.ensure(1); err != nil {
			return 0, err
		}
		v := float64(r.data[r.pos])
		r.pos++
		return v, nil
	case plyScalarInt16:
		if err := r.ensure(2); err != nil {
			return 0, err
		}
		v := float64(int16(r.order.Uint16(r.data[r.pos:])))
		r.pos += 2
		return v, nil
	case plyScalarUInt16:
		if err := r.ensure(2); err != nil {
			return 0, err
		}
		v := float64(r.order.Uint16(r.data[r.pos:]))
		r.pos += 2
		return v, nil
	case plyScalarInt32:
		if err := r.ensure(4); err != nil {
			return 0, err
		}
		v := float64(int32(r.order.Uint32(r.data[r.pos:])))
		r.pos += 4
		return v, nil
	case plyScalarUInt32:
		if err := r.ensure(4); err != nil {
			return 0, err
		}
		v := float64(r.order.Uint32(r.data[r.pos:]))
		r.pos += 4
		return v, nil
	case plyScalarFloat32:
		if err := r.ensure(4); err != nil {
			return 0, err
		}
		v := float64(math.Float32frombits(r.order.Uint32(r.data[r.pos:])))
		r.pos += 4
		return v, nil
	case plyScalarFloat64:
		if err := r.ensure(8); err != nil {
			return 0, err
		}
		v := math.Float64frombits(r.order.Uint64(r.data[r.pos:]))
		r.pos += 8
		return v, nil
	default:
		return 0, plyError("E_PLY_FORMAT", "PLY 属性类型未知。", "")
	}
}

// readInt 读取一个整数（列表计数或面索引）。
func (r *plyBinaryScanner) readInt(t plyScalar) (int, error) {
	v, err := r.readFloat(t)
	if err != nil {
		return 0, err
	}
	return int(v), nil
}

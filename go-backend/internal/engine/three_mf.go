package engine

// three_mf.go 是内置 3MF（3D Manufacturing Format）几何读取器，供「装配体拆分」使用。
//
// 3MF 本质是一个 ZIP 容器，核心几何在 3D/3dmodel.model（XML）：
//   - <resources> 里是对象：<mesh> 直接给顶点 / 三角面，或用 <components> 引用其他对象并带变换；
//   - <build> 里是摆放的 <item>（同样带变换）；
//   - 变换为 12 个浮点数的行向量 4×3 矩阵，单位由 <model unit> 指定（默认毫米）。
//
// 解析后把 build 中的所有对象按世界坐标展开成逐三角面的扁平数组（每 9 个 float64 一个三角面），
// 与 STL / OBJ 走同一套连通分量拆分逻辑。这里只读取几何，不处理材质 / 颜色 / 切片扩展。

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

// 3MF 模型 XML 解压后的体积上限：150 MB 输入若为高压缩比 XML 也必须有界，防止内存被拖垮。
const max3MFModelXMLBytes = 512 << 20

type mfComponent struct {
	objectID  int
	transform [12]float64
}

type mfObject struct {
	name     string
	verts    []float64 // x,y,z 平铺（模型单位）
	tris     []uint32  // 每 3 个顶点索引
	comps    []mfComponent
	hasBuild bool
}

// 单位换算到毫米。
var mfUnitScale = map[string]float64{
	"micron":     0.001,
	"millimeter": 1,
	"centimeter": 10,
	"inch":       25.4,
	"foot":       304.8,
	"meter":      1000,
}

func mfIdentity() [12]float64 {
	return [12]float64{1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0}
}

func mfParseTransform(raw string) ([12]float64, error) {
	t := mfIdentity()
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return t, nil
	}
	if len(fields) != 12 {
		return t, fmt.Errorf("变换应包含 12 个数字，实际 %d 个", len(fields))
	}
	for i := 0; i < 12; i++ {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return t, err
		}
		t[i] = v
	}
	return t, nil
}

// mfMul 计算行向量 4×3 矩阵的复合：先应用 a、再应用 b（点乘 a 再乘 b）。
// 布局与 3MF 规范一致：m[row*3+col]，第 4 行是平移，第 4 列恒为 [0,0,0,1]。
func mfMul(a, b [12]float64) [12]float64 {
	var out [12]float64
	for r := 0; r < 4; r++ {
		ar0, ar1, ar2 := a[r*3], a[r*3+1], a[r*3+2]
		ar3 := 0.0
		if r == 3 {
			ar3 = 1
		}
		for c := 0; c < 3; c++ {
			out[r*3+c] = ar0*b[c] + ar1*b[3+c] + ar2*b[6+c] + ar3*b[9+c]
		}
	}
	return out
}

func mfApply(t [12]float64, x, y, z, scale float64) (float64, float64, float64) {
	x, y, z = x*scale, y*scale, z*scale
	return x*t[0] + y*t[3] + z*t[6] + t[9]*scale,
		x*t[1] + y*t[4] + z*t[7] + t[10]*scale,
		x*t[2] + y*t[5] + z*t[8] + t[11]*scale
}

// find3MFModelEntry 在 ZIP 中找到 3D 模型 XML：优先标准路径 3D/3dmodel.model，其次任意 .model。
func find3MFModelEntry(zr *zip.Reader) *zip.File {
	var modelFiles []*zip.File
	for _, f := range zr.File {
		lower := strings.ToLower(f.Name)
		if lower == "3d/3dmodel.model" {
			return f
		}
		if strings.HasSuffix(lower, ".model") && !strings.HasSuffix(lower, "/.model") {
			modelFiles = append(modelFiles, f)
		}
	}
	if len(modelFiles) > 0 {
		return modelFiles[0]
	}
	return nil
}

// Parse3MFTriangles 读取 3MF 文件并返回按世界坐标展开的毫米制三角面数组（每 9 个 float64 一个面）。
// 超出 maxTriangles 时返回 E_MESH_TOO_DENSE；无几何返回 E_3MF_EMPTY；非 ZIP / 非法 XML 返回 E_3MF_FORMAT。
func Parse3MFTriangles(path string, maxTriangles int) ([]float64, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, newError("E_3MF_FORMAT", "无法打开 3MF 文件。", 400, "")
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return nil, newError("E_3MF_FORMAT", "无法读取 3MF 文件信息。", 400, "")
	}
	zr, err := zip.NewReader(file, stat.Size())
	if err != nil {
		return nil, newError("E_3MF_FORMAT", "该 3MF 文件不是有效的 ZIP 容器，可能已损坏。", 400,
			"请重新导出 3MF 后再试；也可以先导出为 STL / OBJ 再拆分。")
	}
	entry := find3MFModelEntry(zr)
	if entry == nil {
		return nil, newError("E_3MF_FORMAT", "3MF 压缩包内缺少 3D 模型文件（3D/3dmodel.model）。", 400, "")
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, newError("E_3MF_FORMAT", "无法解压 3MF 模型文件。", 400, "")
	}
	defer rc.Close()
	limited := io.LimitReader(rc, max3MFModelXMLBytes+1)

	dec := xml.NewDecoder(limited)
	objects := make(map[int]*mfObject)
	var order []int
	buildItems := make([]mfComponent, 0, 4)
	unit := "millimeter"
	var cur *mfObject
	triCount := 0
	var xmlErr error

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			xmlErr = err
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			switch local {
			case "model":
				if u := attrValue(t.Attr, "unit"); u != "" {
					unit = strings.ToLower(u)
				}
			case "object":
				id, perr := strconv.Atoi(attrValue(t.Attr, "id"))
				if perr != nil {
					xmlErr = fmt.Errorf("object 缺少有效 id")
					break
				}
				cur = &mfObject{name: attrValue(t.Attr, "name")}
				objects[id] = cur
				order = append(order, id)
			case "vertex":
				if cur == nil {
					break
				}
				x, e1 := parseAttrFloat(t.Attr, "x")
				y, e2 := parseAttrFloat(t.Attr, "y")
				z, e3 := parseAttrFloat(t.Attr, "z")
				if e1 != nil || e2 != nil || e3 != nil {
					xmlErr = fmt.Errorf("vertex 坐标无效")
					break
				}
				if len(cur.verts) > maxTriangles*9*4 {
					xmlErr = fmt.Errorf("顶点数量异常")
					break
				}
				cur.verts = append(cur.verts, x, y, z)
			case "triangle":
				if cur == nil {
					break
				}
				v1, e1 := parseAttrInt(t.Attr, "v1")
				v2, e2 := parseAttrInt(t.Attr, "v2")
				v3, e3 := parseAttrInt(t.Attr, "v3")
				if e1 != nil || e2 != nil || e3 != nil {
					xmlErr = fmt.Errorf("triangle 索引无效")
					break
				}
				cur.tris = append(cur.tris, uint32(v1), uint32(v2), uint32(v3))
				triCount++
				if maxTriangles > 0 && triCount > maxTriangles {
					// 资源里的三角面已经超过上限，无需继续解析。
					return nil, newError("E_MESH_TOO_DENSE",
						fmt.Sprintf("3MF 模型三角面数超过本机稳定上限 %s 面。", formatInt(maxTriangles)), 422,
						"请先在建模软件中减面或拆分后重试；上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。")
				}
			case "component":
				if cur == nil {
					break
				}
				oid, e := parseAttrInt(t.Attr, "objectid")
				if e != nil {
					xmlErr = fmt.Errorf("component 缺少 objectid")
					break
				}
				tr, te := mfParseTransform(attrValue(t.Attr, "transform"))
				if te != nil {
					xmlErr = te
					break
				}
				cur.comps = append(cur.comps, mfComponent{objectID: oid, transform: tr})
			case "item":
				oid, e := parseAttrInt(t.Attr, "objectid")
				if e != nil {
					xmlErr = fmt.Errorf("build item 缺少 objectid")
					break
				}
				tr, te := mfParseTransform(attrValue(t.Attr, "transform"))
				if te != nil {
					xmlErr = te
					break
				}
				buildItems = append(buildItems, mfComponent{objectID: oid, transform: tr})
			}
		case xml.EndElement:
			if t.Name.Local == "object" {
				cur = nil
			}
		}
		if xmlErr != nil {
			break
		}
	}
	if xmlErr != nil {
		// 超限错误已提前返回；这里处理格式错误。
		return nil, newError("E_3MF_FORMAT", "3MF 模型 XML 解析失败："+xmlErr.Error(), 400,
			"请重新导出 3MF 后再试。")
	}
	scale, ok := mfUnitScale[unit]
	if !ok {
		scale = 1
	}

	// 没有 build 时，把没有被组件引用的对象当作根对象（宽松兼容简化导出器）。
	if len(buildItems) == 0 {
		referenced := map[int]bool{}
		for _, obj := range objects {
			for _, c := range obj.comps {
				referenced[c.objectID] = true
			}
		}
		ids := make([]int, 0, len(order))
		for _, id := range order {
			if !referenced[id] {
				ids = append(ids, id)
			}
		}
		sort.Ints(ids)
		for _, id := range ids {
			buildItems = append(buildItems, mfComponent{objectID: id, transform: mfIdentity()})
		}
	}

	out := make([]float64, 0, triCount*9)
	var flatten func(id int, parent [12]float64, stack map[int]bool)
	flatten = func(id int, parent [12]float64, stack map[int]bool) {
		obj := objects[id]
		if obj == nil || stack[id] {
			return
		}
		if len(obj.tris) > 0 && len(obj.verts) >= 9 {
			vertexCount := len(obj.verts) / 3
			for i := 0; i+2 < len(obj.tris); i += 3 {
				okIdx := true
				var p [3][3]float64
				for k := 0; k < 3; k++ {
					vi := int(obj.tris[i+k])
					if vi < 0 || vi >= vertexCount {
						okIdx = false
						break
					}
					x, y, z := mfApply(parent, obj.verts[vi*3], obj.verts[vi*3+1], obj.verts[vi*3+2], scale)
					p[k] = [3]float64{x, y, z}
				}
				if !okIdx {
					continue
				}
				out = append(out, p[0][0], p[0][1], p[0][2], p[1][0], p[1][1], p[1][2], p[2][0], p[2][1], p[2][2])
				if maxTriangles > 0 && len(out)/9 > maxTriangles {
					return
				}
			}
		}
		stack[id] = true
		for _, c := range obj.comps {
			combined := mfMul(c.transform, parent)
			flatten(c.objectID, combined, stack)
		}
		delete(stack, id)
	}
	for _, item := range buildItems {
		flatten(item.objectID, item.transform, map[int]bool{})
		if maxTriangles > 0 && len(out)/9 > maxTriangles {
			return nil, newError("E_MESH_TOO_DENSE",
				fmt.Sprintf("3MF 模型展开后的三角面数超过本机稳定上限 %s 面。", formatInt(maxTriangles)), 422,
				"请先在建模软件中减面或拆分后重试；上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。")
		}
	}
	if len(out) == 0 {
		return nil, newError("E_3MF_EMPTY", "3MF 文件中没有可拆分的三角面几何。", 400,
			"请确认 3MF 中包含三维网格对象，而不是空模型。")
	}
	return out, nil
}

func attrValue(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func parseAttrFloat(attrs []xml.Attr, name string) (float64, error) {
	raw := attrValue(attrs, name)
	if raw == "" {
		return 0, fmt.Errorf("缺少属性 %s", name)
	}
	return strconv.ParseFloat(raw, 64)
}

func parseAttrInt(attrs []xml.Attr, name string) (int, error) {
	raw := attrValue(attrs, name)
	if raw == "" {
		return 0, fmt.Errorf("缺少属性 %s", name)
	}
	return strconv.Atoi(raw)
}

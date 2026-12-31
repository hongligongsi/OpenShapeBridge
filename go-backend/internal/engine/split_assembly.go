package engine

// split_assembly.go 负责装配体拆分结果里的「几何元数据」与「整体联动网格」：
//
//   - 每个零件输出包围盒 / 质心 / 体积 / 表面积（写入 SplitPartInfo，供前端结构树、
//     质量估算、爆炸方向与选中定位使用）。STEP 走 OCCT 的 BRepGProp 精确计算；
//     3MF / OBJ / STL 由三角面用散度定理近似求和。
//   - 额外写出 assembly.bin（OSBPART1）：把全部零件的三角面按零件顺序放进同一个文件，
//     前端一次请求即可把整个装配体渲染成「可按零件高亮 / 隐藏 / 爆炸 / 拖动」的多零件场景，
//     而不必逐件请求 STL。
//
// OSBPART1 二进制布局（小端）：
//   magic     8 字节  "OSBPART1"
//   partCount uint32  零件总数（与 meta.json 的 parts 顺序一致）
//   之后依次为每个零件：
//     index    uint32  零件序号（1 起，与 SplitPartInfo.Index 一致）
//     triCount uint32  该零件的三角面数
//     coords   float32 × triCount × 9  每面 3 顶点 × xyz（模型原始坐标，mm）
//
// 该文件是增强项：写不出来或三角面超过上限时只跳过联动预览，不影响逐件下载与逐件预览。

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

const (
	// splitAssemblyMagic 是整体联动网格文件的魔数（8 字节 ASCII）。
	splitAssemblyMagic = "OSBPART1"
	// SplitAssemblyFileName 是拆分目录内的整体网格文件名。
	SplitAssemblyFileName = "assembly.bin"
	// SplitAssemblyMaxTriangles 是整体联动网格的三角面上限：超过后浏览器画布会明显卡顿，
	// 因此跳过整体网格，改为逐件预览（逐件文件与下载不受影响）。
	SplitAssemblyMaxTriangles = 2_000_000
)

// SplitBox 是轴对齐包围盒（模型原始坐标系，mm）。
type SplitBox struct {
	Min [3]float64 `json:"min"`
	Max [3]float64 `json:"max"`
}

// SplitVec3 是三维点 / 向量（模型原始坐标系，mm）。
type SplitVec3 [3]float64

// splitGeomStats 是一个零件的几何统计。
type splitGeomStats struct {
	BBox     SplitBox
	Centroid SplitVec3
	Volume   float64
	Area     float64
}

// splitMeshStats 由扁平三角面坐标（每个面 9 个数：3 顶点 × xyz）计算几何统计。
// 体积与质心按有符号四面体（散度定理）累计，适用于封闭网格；开放网格的体积为近似值。
func splitMeshStats(tris []float64) (splitGeomStats, bool) {
	triCount := len(tris) / 9
	if triCount == 0 {
		return splitGeomStats{}, false
	}
	st := splitGeomStats{
		BBox: SplitBox{Min: [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}, Max: [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}},
	}
	var vol6Sum float64
	var cAcc [3]float64
	var vSum [3]float64
	var vCount float64
	for i := 0; i < triCount; i++ {
		o := i * 9
		ax, ay, az := tris[o], tris[o+1], tris[o+2]
		bx, by, bz := tris[o+3], tris[o+4], tris[o+5]
		cx, cy, cz := tris[o+6], tris[o+7], tris[o+8]
		for _, x := range [3]float64{ax, bx, cx} {
			if x < st.BBox.Min[0] {
				st.BBox.Min[0] = x
			}
			if x > st.BBox.Max[0] {
				st.BBox.Max[0] = x
			}
		}
		for _, y := range [3]float64{ay, by, cy} {
			if y < st.BBox.Min[1] {
				st.BBox.Min[1] = y
			}
			if y > st.BBox.Max[1] {
				st.BBox.Max[1] = y
			}
		}
		for _, z := range [3]float64{az, bz, cz} {
			if z < st.BBox.Min[2] {
				st.BBox.Min[2] = z
			}
			if z > st.BBox.Max[2] {
				st.BBox.Max[2] = z
			}
		}
		// 面积：|(b-a) × (c-a)| / 2。
		ux, uy, uz := bx-ax, by-ay, bz-az
		vx, vy, vz := cx-ax, cy-ay, cz-az
		nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		st.Area += 0.5 * math.Sqrt(nx*nx+ny*ny+nz*nz)
		// 有符号体积（六倍）：a · (b × c)；质心按四面体 (原点,a,b,c) 的体积加权。
		vol6 := ax*(by*cz-bz*cy) + ay*(bz*cx-bx*cz) + az*(bx*cy-by*cx)
		vol6Sum += vol6
		cAcc[0] += vol6 * (ax + bx + cx) * 0.25
		cAcc[1] += vol6 * (ay + by + cy) * 0.25
		cAcc[2] += vol6 * (az + bz + cz) * 0.25
		vSum[0] += ax + bx + cx
		vSum[1] += ay + by + cy
		vSum[2] += az + bz + cz
		vCount += 3
	}
	st.Volume = math.Abs(vol6Sum) / 6
	if math.Abs(vol6Sum) > 1e-9 {
		st.Centroid = SplitVec3{cAcc[0] / vol6Sum, cAcc[1] / vol6Sum, cAcc[2] / vol6Sum}
	} else {
		// 退化/开放网格：用顶点平均作为质心兜底。
		st.Centroid = SplitVec3{vSum[0] / vCount, vSum[1] / vCount, vSum[2] / vCount}
	}
	return st, true
}

// splitAssemblyWriter 以流式方式写出 OSBPART1：先写文件头（含零件总数），
// 随后每个零件处理完立即追加，避免把整个装配体的三角面都留在内存里。
type splitAssemblyWriter struct {
	path     string
	file     *os.File
	w        *bufio.Writer
	written  int // 已写入的三角面总数
	max      int
	overflow bool // 超过三角面上限，放弃本次整体网格
	broken   bool // 写盘出错
}

// newSplitAssemblyWriter 创建整体联动网格文件并写入文件头。
func newSplitAssemblyWriter(outDir string, partCount, maxTriangles int) (*splitAssemblyWriter, error) {
	if partCount <= 0 {
		return nil, fmt.Errorf("split assembly: empty part list")
	}
	if maxTriangles <= 0 {
		maxTriangles = SplitAssemblyMaxTriangles
	}
	path := filepath.Join(outDir, SplitAssemblyFileName)
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	w := bufio.NewWriterSize(f, 256*1024)
	if _, err := w.WriteString(splitAssemblyMagic); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, err
	}
	var head [4]byte
	binary.LittleEndian.PutUint32(head[:], uint32(partCount))
	if _, err := w.Write(head[:]); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return &splitAssemblyWriter{path: path, file: f, w: w, max: maxTriangles}, nil
}

// Overflow 返回是否因三角面超限而放弃整体网格。
func (w *splitAssemblyWriter) Overflow() bool { return w != nil && w.overflow }

// AddPart 写入一个零件的三角面（float64 坐标转 float32 以压缩体积）。
// 超过总三角面上限时只把 overflow 置位并停止写入，调用方在 Finish 中丢弃该文件。
func (w *splitAssemblyWriter) AddPart(index int, tris []float64) {
	if w == nil || w.overflow || w.broken {
		return
	}
	count := len(tris) / 9
	if count <= 0 {
		return
	}
	if w.written+count > w.max {
		w.overflow = true
		return
	}
	var head [8]byte
	binary.LittleEndian.PutUint32(head[0:4], uint32(index))
	binary.LittleEndian.PutUint32(head[4:8], uint32(count))
	if _, err := w.w.Write(head[:]); err != nil {
		w.broken = true
		return
	}
	// 每次转换 4096 个 float32，控制临时缓冲与内存峰值。
	buf := make([]byte, 0, 4096*4)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		if _, err := w.w.Write(buf); err != nil {
			w.broken = true
		}
		buf = buf[:0]
	}
	for _, v := range tris[:count*9] {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32(v)))
		buf = append(buf, b[:]...)
		if len(buf) >= cap(buf) {
			flush()
			if w.broken {
				return
			}
		}
	}
	flush()
	w.written += count
}

// Finish 收尾：刷盘并关闭。返回 true 表示 assembly.bin 可交付；
// 超限、写盘失败或没有任何三角面时删除半成品并返回 false。
func (w *splitAssemblyWriter) Finish() bool {
	if w == nil || w.file == nil {
		return false
	}
	if !w.broken && !w.overflow {
		if err := w.w.Flush(); err != nil {
			w.broken = true
		}
	}
	_ = w.file.Close()
	w.file = nil
	ok := !w.broken && !w.overflow && w.written > 0
	if !ok {
		_ = os.Remove(w.path)
	}
	return ok
}

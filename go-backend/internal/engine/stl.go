package engine

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"openshapebridge/internal/config"
)

// STLResult 是 STL 解析结果，Triangles 为连续的 9 元组（每 9 个数一个三角面）。
type STLResult struct {
	Kind          string    `json:"kind"`
	TriangleCount int       `json:"triangleCount"`
	Triangles     []float64 `json:"-"`
	Header        string    `json:"header"`
}

func tooDense(count, maxTriangles int) error {
	return newError("E_MESH_TOO_DENSE",
		fmt.Sprintf("模型包含约 %s 个三角面，超过本机稳定转换上限 %s 面。",
			formatInt(count), formatInt(maxTriangles)), 422,
		"请先在建模软件中减面或简化网格，再导出 STL。上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。")
}

func formatInt(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

var (
	asciiFacetRe  = regexp.MustCompile(`(?i)facet\s+normal`)
	asciiVertexRe = regexp.MustCompile(`(?i)vertex\s+`)
	asciiCoordRe  = regexp.MustCompile(`(?i)vertex\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)`)
)

// ParseSTL 解析 STL（自动识别二进制 / ASCII），返回每 9 个 float64 为一面的连续切片。
func ParseSTL(data []byte, maxTriangles int) (*STLResult, error) {
	if maxTriangles <= 0 {
		// 与 config.MaxSTLTriangles 的默认值保持一致，避免调用方漏传时回落到旧上限。
		maxTriangles = config.MaxSTLTriangles
	}
	if len(data) == 0 {
		return nil, newError("E_STL_FORMAT", "STL 文件为空，无法解析。", 400, "")
	}

	// 二进制 STL 布局：80 字节头 + 4 字节三角面数 + n × 50 字节。
	if len(data) >= 84 {
		declared := int(binary.LittleEndian.Uint32(data[80:84]))
		if declared > 0 && 84+declared*50 == len(data) {
			if declared > maxTriangles {
				return nil, tooDense(declared, maxTriangles)
			}
			triangles := make([]float64, declared*9)
			out := 0
			for i := 0; i < declared; i++ {
				// 跳过 12 字节法向量与面属性，仅取三个顶点；几何拓扑比法线更可靠。
				offset := 84 + i*50 + 12
				for v := 0; v < 9; v++ {
					value := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[offset : offset+4])))
					offset += 4
					if !math.IsNaN(value) && !math.IsInf(value, 0) {
						triangles[out] = value
					}
					out++
				}
			}
			header := strings.TrimSpace(strings.ReplaceAll(string(data[:80]), "\x00", ""))
			return &STLResult{Kind: "binary", TriangleCount: declared, Triangles: triangles, Header: header}, nil
		}
	}

	// 其余按 ASCII 解析；不是合法 ASCII STL 时给出明确错误。
	text := string(data)
	if !asciiFacetRe.MatchString(text) || !asciiVertexRe.MatchString(text) {
		return nil, newError("E_STL_FORMAT",
			"无法识别该 STL：既不是完整的二进制 STL，也不包含 ASCII STL 的 facet / vertex 结构。", 400,
			"请确认源文件未损坏，或重新从建模软件导出 STL。")
	}
	coords := make([]float64, 0, 512)
	for _, m := range asciiCoordRe.FindAllStringSubmatch(text, -1) {
		for k := 1; k <= 3; k++ {
			v, err := strconv.ParseFloat(m[k], 64)
			if err == nil {
				coords = append(coords, v)
			}
		}
		// 提前拦截，避免为超密 ASCII STL 分配数百 MB 内存。
		if len(coords) > maxTriangles*9 {
			return nil, tooDense(len(coords)/9, maxTriangles)
		}
	}
	if len(coords) < 9 || len(coords)%9 != 0 {
		return nil, newError("E_STL_FORMAT", "ASCII STL 的顶点数据不完整，无法组成三角面。", 400, "")
	}
	return &STLResult{Kind: "ascii", TriangleCount: len(coords) / 9, Triangles: coords}, nil
}

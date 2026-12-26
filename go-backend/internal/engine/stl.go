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

// STLResult 是 STL 解析结果。
//   - Kind："binary" 或 "ascii"，记录实际识别到的格式（与扩展名无关，由内容判定）。
//   - TriangleCount：三角面数。
//   - Triangles：连续的 9 元组（每 9 个 float64 为一个三角面的三个顶点 x,y,z），供 BuildMeshTopology 消费。
//     刻意用扁平切片而不是 [][]float64：百万面时有 900 万个数，扁平切片只有一次分配、缓存友好，
//     且能直接按索引算偏移（第 i 面第 v 个顶点的第 k 个坐标 = Triangles[i*9+v*3+k]）。
//     标 json:"-" 是因为它不该被序列化——几百 MB 的数字进 JSON 没有意义。
//   - Header：二进制 STL 的 80 字节文件头文本（去掉 NUL 与空白），通常是建模软件名，仅用于诊断。
type STLResult struct {
	Kind          string    `json:"kind"`
	TriangleCount int       `json:"triangleCount"`
	Triangles     []float64 `json:"-"`
	Header        string    `json:"header"`
}

// tooDense 构造「三角面数超限」错误（E_MESH_TOO_DENSE，422）。
// count 是实际（或预估）面数，maxTriangles 是上限；两者都会被千分位格式化后写进面向用户的提示。
// 提示里顺带告诉用户上限可用 CX_MAX_STL_TRIANGLES 调整，而不是让他们以为这是写死的。
func tooDense(count, maxTriangles int) error {
	return newError("E_MESH_TOO_DENSE",
		fmt.Sprintf("模型包含约 %s 个三角面，超过本机稳定转换上限 %s 面。",
			formatInt(count), formatInt(maxTriangles)), 422,
		"请先在建模软件中减面或简化网格，再导出 STL。上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。")
}

// formatInt 把整数格式化为带千分位逗号的字符串（1234567 → "1,234,567"），只用于错误提示的可读性。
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

// ASCII STL 的三个正则。大小写不敏感（规范允许 solid / facet / vertex 任意大小写）。
//   - asciiFacetRe / asciiVertexRe：只用来判断「这看起来像不像 ASCII STL」——必须同时出现 facet normal 与 vertex。
//   - asciiCoordRe：抓取每个 vertex 后面的三个坐标。数字格式接受 "1" "1." "1.5" ".5" "1e-3" "-1.5E+2" 等
//     C 风格浮点写法，覆盖主流建模软件的导出习惯。
//     把它写成一个大正则而不是按行 split + 字段切分：正则由 Go 的 regexp 引擎一次扫描完成，
//     对几十 MB 的 ASCII 文件比逐行分配字符串快得多，也不会为一行里的多余空白出错。
var (
	asciiFacetRe  = regexp.MustCompile(`(?i)facet\s+normal`)
	asciiVertexRe = regexp.MustCompile(`(?i)vertex\s+`)
	asciiCoordRe  = regexp.MustCompile(`(?i)vertex\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)`)
)

// ParseSTL 解析 STL 文件内容，自动识别二进制与 ASCII 两种格式。
//
// 参数：
//   - data：文件全部字节（由调用方读入；100 MB 上限保证了它的大小可控）。
//   - maxTriangles：三角面数上限，≤0 时用 config.MaxSTLTriangles。超出上限返回 E_MESH_TOO_DENSE 而不是继续解析，
//     这是对抗「超密网格拖垮内存」的第一道防线（前端 quickBinaryStlTriangles 是第零道）。
//
// 返回 STLResult；可能的错误（都是可展示给用户的 ConversionError）：
//   - E_STL_FORMAT (400)：文件为空；既不是完整二进制也不是 ASCII 结构；ASCII 顶点数不是 3 的倍数。
//   - E_MESH_TOO_DENSE (422)：面数超过上限。
//
// 格式识别策略——先试二进制，不中再按 ASCII：
// 二进制 STL 的布局是固定的「80 字节头 + uint32 面数 + n × 50 字节」，所以只要
// 「84 + 声明面数 × 50 恰好等于文件长度」就可以确定它是二进制——这个等式对随机内容几乎不可能偶然成立。
// 不满足就按 ASCII 处理；ASCII 的判定标准是同时含 "facet normal" 与 "vertex" 关键字。
// 注意有些二进制 STL 的 80 字节头以 "solid" 开头（违反规范但很常见），用上述长度等式判定就不会误判为 ASCII。
//
// 二进制路径刻意跳过每个面的 12 字节法向量与 2 字节属性：法向量由顶点绕序重新算出（见 triNormal），
// 比 trusting 文件里的法向更可靠——很多导出器把它们写成 0 或方向不一致。
// 单个坐标若是 NaN / Inf 则写成 0，避免一个坏值污染整个文件。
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

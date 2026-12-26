package engine

import "strings"

// Unit 描述 STL 源坐标单位到输出毫米的换算关系。
// STL 文件本身不携带可靠的单位信息，因此由用户显式声明「STL 中 1 个坐标单位代表什么」。
//   - Key：传给接口的短标识（mm / cm / m / in），大小写不敏感。
//   - Label：界面显示名。
//   - ScaleToMm：乘以源坐标得到毫米的系数。
type Unit struct {
	Key       string  `json:"key"`
	Label     string  `json:"label"`
	ScaleToMm float64 `json:"scaleToMm"`
}

// UNITS 是全部支持的单位。英寸用 25.4（国际英寸的精确定义值），不是 25.4000…的近似。
// 新增单位只需在这里加一项并加入 PublicUnits 的顺序；换算逻辑（stepwriter 的 unitScale）不用改。
var UNITS = map[string]Unit{
	"mm": {Key: "mm", Label: "毫米 (mm)", ScaleToMm: 1},
	"cm": {Key: "cm", Label: "厘米 (cm)", ScaleToMm: 10},
	"m":  {Key: "m", Label: "米 (m)", ScaleToMm: 1000},
	"in": {Key: "in", Label: "英寸 (in)", ScaleToMm: 25.4},
}

const (
	// DefaultUnit 是用户未指定时假定的 STL 源单位。选毫米因为机械 CAD 领域的事实标准是毫米。
	DefaultUnit = "mm"
	// OutputUnit 是输出 STEP 固定使用的单位，不随源单位变化——这是「输出统一为 mm」承诺的来源。
	OutputUnit = "mm"
)

// ResolveUnit 校验并解析单位参数。
// value 为空串时返回默认单位（毫米）；大小写不敏感；非法值返回 E_UNIT_INVALID（400），提示里列出全部可选项。
// 返回的 Unit 是值拷贝，调用方可安全使用。
func ResolveUnit(value string) (Unit, error) {
	if value == "" {
		return UNITS[DefaultUnit], nil
	}
	unit, ok := UNITS[strings.ToLower(value)]
	if !ok {
		return Unit{}, newError("E_UNIT_INVALID", "不支持的单位「"+value+"」。", 400,
			"可选单位：mm / cm / m / in；默认毫米 (mm)。")
	}
	return unit, nil
}

// PublicUnits 返回供 /api/capabilities 使用的单位清单。
// 顺序固定为 mm / cm / m / in（从最常用到较少用），前端下拉框按此顺序渲染。
// 不直接遍历 UNITS map，因为 map 迭代顺序随机，会让下拉框每次刷新顺序都不同。
func PublicUnits() []Unit {
	return []Unit{UNITS["mm"], UNITS["cm"], UNITS["m"], UNITS["in"]}
}

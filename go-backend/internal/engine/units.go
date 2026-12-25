package engine

import "strings"

// Unit 描述 STL 源坐标单位到输出毫米的换算关系。
// STL 文件本身不携带可靠的单位信息，因此由用户显式声明「STL 中 1 个坐标单位代表什么」。
type Unit struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	ScaleToMm  float64 `json:"scaleToMm"`
}

var UNITS = map[string]Unit{
	"mm": {Key: "mm", Label: "毫米 (mm)", ScaleToMm: 1},
	"cm": {Key: "cm", Label: "厘米 (cm)", ScaleToMm: 10},
	"m":  {Key: "m", Label: "米 (m)", ScaleToMm: 1000},
	"in": {Key: "in", Label: "英寸 (in)", ScaleToMm: 25.4},
}

const (
	DefaultUnit = "mm"
	OutputUnit  = "mm"
)

// ResolveUnit 校验并解析单位参数；非法值直接抛出可展示的错误。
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

// PublicUnits 返回供 /api/capabilities 使用的单位清单（按固定顺序）。
func PublicUnits() []Unit {
	return []Unit{UNITS["mm"], UNITS["cm"], UNITS["m"], UNITS["in"]}
}

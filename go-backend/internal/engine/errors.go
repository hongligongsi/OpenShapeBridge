package engine

import "fmt"

// ConversionError 是可直接展示给用户的结构化错误，携带错误码、提示与 HTTP 状态。
type ConversionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Status  int    `json:"-"`
}

func (e *ConversionError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func newError(code, message string, status int, hint string) *ConversionError {
	return &ConversionError{Code: code, Message: message, Status: status, Hint: hint}
}

// NewError 构造可展示给用户的结构化错误（供 server 层调用）。
func NewError(code, message string, status int, hint string) *ConversionError {
	return newError(code, message, status, hint)
}

// ERROR_HINTS 与 Node 版 server/engine/errors.mjs 保持一致的中文错误提示。
var ERROR_HINTS = map[string]string{
	"E_BRIDGE_REQUIRED":   "原生 CAD 格式需要已授权的桥接引擎。请安装 DATKIT CrossManager Advanced 并配置 CX_CROSSMANAGER_CMD，或配置自定义 CX_BRIDGE_CMD。",
	"E_FILE_TOO_LARGE":    "STL 等所有输入文件上限为 100 MB，请压缩网格或拆分模型后重试。",
	"E_MESH_TOO_DENSE":    "请先在建模软件中减面，再导出 STL 进行转换。",
	"E_TIMEOUT":           "可尝试简化模型后重试；超大模型转换耗时更长。",
	"E_ARCHIVE_ENCRYPTED": "加密压缩包无法在不接触明文口令的前提下检查内容，请先解压后再逐个添加。",
	"E_ARCHIVE_NESTED":    "压缩包内不允许再包含压缩包，请先解压后逐个添加。",
	"E_CANCELLED":         "任务已由用户取消，未生成输出文件。",
}

// ToPublicError 把任意 error 归一化为可安全返回给前端的结构。
func ToPublicError(err error) *ConversionError {
	if ce, ok := err.(*ConversionError); ok && ce != nil {
		out := *ce
		if out.Hint == "" {
			out.Hint = ERROR_HINTS[out.Code]
		}
		if out.Status == 0 {
			out.Status = 500
		}
		return &out
	}
	return newError("E_INTERNAL", fmt.Sprintf("转换失败：%v", err), 500, "")
}

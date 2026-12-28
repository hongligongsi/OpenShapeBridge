package engine

import "fmt"

// ConversionError 是可直接展示给用户的结构化错误，携带错误码、提示与 HTTP 状态。
//
// 这是引擎层与 HTTP 层之间唯一的错误类型：engine 的所有函数失败时都返回 *ConversionError，
// HTTP 层用 ToPublicError 归一化后写成 {ok:false, code, message, hint}。前端 src/lib/api.ts 把它
// 还原成 ApiError，再按 code 做分支（如 E_FILE_NOT_FOUND 触发重新上传、E_BRIDGE_REQUIRED 弹桥接指引）。
//
// 字段：
//   - Code：稳定的机器可读错误码（"E_STL_FORMAT"、"E_MESH_TOO_DENSE"…）。前端按它分支，所以一旦发布就不能改名。
//   - Message：一句话说明发生了什么，直接显示给用户。
//   - Hint：下一步建议（「请先在建模软件中减面…」），可为空；ToPublicError 会用 ERROR_HINTS 补默认值。
//   - Status：建议的 HTTP 状态码（400 输入问题 / 413 超限 / 415 格式 / 422 不可处理 / 500 内部）。
//     json:"-"：状态码走 HTTP 头，不进响应体。
//
// 新增错误码时：在这里定义常量用法（直接写字符串），在 ERROR_HINTS 加默认提示，
// 在前端 RejectedFile['code']（src/types.ts）加类型（如果它会在上传前被拦截的话）。
type ConversionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Status  int    `json:"-"`
}

// Error 实现 error 接口。nil 接收者返回空串，让「err != nil 再调 err.Error()」之外的直接调用也不会崩。
func (e *ConversionError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// newError 是包内构造 ConversionError 的简写。参数顺序固定为 (code, message, status, hint)。
func newError(code, message string, status int, hint string) *ConversionError {
	return &ConversionError{Code: code, Message: message, Status: status, Hint: hint}
}

// NewError 构造可展示给用户的结构化错误（供 server 层调用）。
// 与 newError 等价，只是导出版本——server 包在自己的校验逻辑（如 CreateJobs）里也需要构造同类错误。
func NewError(code, message string, status int, hint string) *ConversionError {
	return newError(code, message, status, hint)
}

// ERROR_HINTS 与 Node 版 server/engine/errors.mjs 保持一致的中文错误提示。
// 这是「错误码 → 默认建议」的兜底表：构造错误时若没给 hint，ToPublicError 会从这里补。
// 不是每个错误码都在这里——只在「所有场合的建议都一样」时才放进来（例如超时永远是「简化模型」）；
// 场景相关的建议（如桥接未配置）在构造错误时就写明。
var ERROR_HINTS = map[string]string{
	"E_BRIDGE_REQUIRED":   "原生 CAD 格式需要已授权的桥接引擎。请安装 DATKIT CrossManager Advanced 并配置 CX_CROSSMANAGER_CMD，或配置自定义 CX_BRIDGE_CMD。",
	"E_FILE_TOO_LARGE":    "STL 等所有输入文件上限为 200 MB，请压缩网格或拆分模型后重试。",
	"E_MESH_TOO_DENSE":    "请先在建模软件中减面，再导出 STL 进行转换。",
	"E_TIMEOUT":           "可尝试简化模型后重试；超大模型转换耗时更长。",
	"E_ARCHIVE_ENCRYPTED": "加密压缩包无法在不接触明文口令的前提下检查内容，请先解压后再逐个添加。",
	"E_ARCHIVE_NESTED":    "压缩包内不允许再包含压缩包，请先解压后逐个添加。",
	"E_CANCELLED":         "任务已由用户取消，未生成输出文件。",
	"E_VIEWER_DECODER_REQUIRED": "该格式没有可内置分发的开源解码器；请配置本机已授权的桥接引擎（CX_BRIDGE_CMD / CrossManager Advanced）或外部 DWG 转换器（CX_DWG_CONVERTER_CMD）。",
	"E_PREVIEW_FAILED":          "无法生成该文件的预览网格，请确认文件完整后重试，或先用授权工具转为 STEP / STL 再查看。",
}

// ToPublicError 把任意 error 归一化为可安全返回给前端的结构。
//
// 三件事：
//  1. 已经是 *ConversionError：补默认 hint（ERROR_HINTS）与默认状态码（500），返回副本（不改原对象）。
//  2. 不是（例如 os.Open 的 PathError、JSON 解码错误）：包装成 E_INTERNAL / 500，Message 带原始错误文本。
//     注意这里会把 err.Error() 拼进 Message——对 os 错误这意味着本地路径可能出现在响应里。
//     本服务只监听回环地址、用户就是本机主人，所以这是可接受的；但不要把含密钥的 error 传进来。
//  3. nil：当前实现会走第 2 条路径返回 "转换失败：<nil>"，调用方应先判 nil。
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

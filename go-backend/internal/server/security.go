package server

import (
	"embed"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
)

// 单二进制内嵌默认认证登记；外部 compliance/certificate.json 优先，确保更新证书无需重编译。
//
//go:embed certificate.json
var embeddedCert embed.FS

const fallbackStatement = "本软件按 ISO/IEC 27001 与 ISO/IEC 27701 的控制域进行设计与自评；认证须由认可的第三方认证机构对运营组织审核后签发。当前版本尚未取得证书。"

func defaultCertificate() map[string]any {
	return map[string]any{
		"standard":          "ISO/IEC 27001 & ISO/IEC 27701",
		"status":            "not_certified",
		"statusLabel":       "待认证机构签发",
		"certificateNumber": nil,
		"certificationBody": nil,
		"validUntil":        nil,
		"scope":             nil,
		"certificateFile":   nil,
		"statement":         fallbackStatement,
	}
}

// ReadCertificate 读取认证登记。ISO/IEC 证书只能由第三方机构签发，
// 没有真实编号与机构信息时一律按「未认证」展示，绝不自动生成证书。
func ReadCertificate() map[string]any {
	fallback := defaultCertificate()
	var raw []byte
	if path := os.Getenv("CX_CERT_FILE"); path != "" {
		raw, _ = os.ReadFile(path)
	}
	if len(raw) == 0 {
		exe, err := os.Executable()
		if err == nil {
			raw, _ = os.ReadFile(filepath.Join(filepath.Dir(exe), "compliance", "certificate.json"))
		}
	}
	if len(raw) == 0 {
		wd, _ := os.Getwd()
		raw, _ = os.ReadFile(filepath.Join(wd, "compliance", "certificate.json"))
	}
	if len(raw) == 0 {
		raw, _ = embeddedCert.ReadFile("certificate.json")
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed == nil {
		return fallback
	}
	merged := make(map[string]any, len(fallback)+len(parsed))
	for k, v := range fallback {
		merged[k] = v
	}
	for k, v := range parsed {
		merged[k] = v
	}
	required := []string{"certificateNumber", "certificationBody", "validUntil", "scope"}
	claimsCertified := parsed["status"] == "certified"
	for _, key := range required {
		s, ok := parsed[key].(string)
		if !ok || s == "" {
			claimsCertified = false
			break
		}
	}
	if !claimsCertified {
		if parsed["status"] == "in_progress" {
			merged["status"] = "in_progress"
		} else {
			merged["status"] = "not_certified"
		}
		if label, ok := parsed["statusLabel"].(string); !ok || label == "" {
			merged["statusLabel"] = fallback["statusLabel"]
		}
	} else {
		merged["status"] = "certified"
		if label, ok := parsed["statusLabel"].(string); !ok || label == "" {
			merged["statusLabel"] = "已认证"
		}
	}
	return merged
}

func buildControlMapping() []map[string]any {
	return []map[string]any{
		{"id": "A.5 / 数据最小化", "title": "只保留完成任务所需的最少数据",
			"detail": "转换成功后立即删除输入副本；输出与未完成任务的输入最多保留 24 小时，之后自动清除。", "implemented": true},
		{"id": "A.8 / 资产管理", "title": "模型内容不进入日志与遥测",
			"detail": "转换记录只保存文件名、大小、哈希与状态等元数据；不记录几何内容，也不上报任何使用数据。", "implemented": true},
		{"id": "A.8 / 访问控制", "title": "仅本机回环可访问",
			"detail": "服务只绑定 127.0.0.1，并校验 Host 请求头，阻断 DNS 重绑定与局域网访问；不启用 CORS。", "implemented": true},
		{"id": "A.8 / 传输保护", "title": "数据不经过网络传输",
			"detail": "浏览器与本机服务之间的通信不离开设备；页面不加载任何外部脚本、字体、统计或 CDN 资源。", "implemented": true},
		{"id": "A.8 / 恶意软件防护", "title": "每个任务独立进程与超时终止",
			"detail": "解析在受限的子进程中执行，单任务超时会被强制终止，不会波及其他文件或主服务。", "implemented": true},
		{"id": "A.5 / 隐私权利响应", "title": "一键彻底清除本机数据",
			"detail": "“隐私与安全”页提供立即清除入口，删除全部输入、输出、临时文件与历史记录，无需等待保留期。", "implemented": true},
		{"id": "PIMS / 组织治理", "title": "认证审核所需的管理体系材料",
			"detail": "适用范围声明、风险评估、内部审核、管理评审与纠正措施等属于运营组织的管理责任，需在认证审核前另行准备（软件本身不构成认证）。", "implemented": false},
	}
}

// BuildPosture 生成「隐私与安全」页使用的运行时姿态快照。
// data 为本地数据统计摘要（LocalDataSummary 或其映射形式），原样透传给页面。
func BuildPosture(port int, data any) map[string]any {
	retention := config.RetentionHours
	checks := []map[string]any{
		{"id": "loopback", "title": "仅回环地址监听",
			"detail": "服务绑定在 127.0.0.1:" + itoa(port) + "，局域网与其他设备无法访问。", "ok": true},
		{"id": "host-guard", "title": "Host 请求头校验",
			"detail": "只接受 localhost / 127.0.0.1 的请求，阻断 DNS 重绑定攻击。", "ok": true},
		{"id": "csp", "title": "严格内容安全策略",
			"detail": "connect-src 'self'，页面无法向任何外部域发起请求；无内联脚本、无外部资源。", "ok": true},
		{"id": "no-telemetry", "title": "零遥测、零统计、零外链",
			"detail": "内置转换引擎不发起任何出站网络请求；不集成分析 SDK、错误上报或广告组件。", "ok": true},
		{"id": "retention", "title": "自动保留策略：" + formatHours(retention) + " 小时",
			"detail": "到期自动删除输入副本与输出文件；记录仅保留不含模型内容的元数据。", "ok": true},
		{"id": "wipe", "title": "一键清除本机数据",
			"detail": "无需等待保留期，可立即删除全部上传、输出、临时文件与历史记录。", "ok": true},
	}
	return map[string]any{
		"generatedAt": time.Now().UTC().Format(time.RFC3339),
		"app":         map[string]any{"name": config.AppName, "version": config.AppVersion},
		"runtime": map[string]any{
			"bindAddress":                config.Host,
			"port":                       port,
			"hostGuard":                  true,
			"csp":                        true,
			"telemetry":                  false,
			"externalAssets":             false,
			"builtinEngineNetworkAccess": false,
			"note":                       "内置引擎全程离线；若接入第三方桥接命令，其行为由接入方负责，请仅连接可信的本机转换器。",
		},
		"policy": map[string]any{
			"maxFileMB":            config.MaxFileMB,
			"largeFileMB":          config.LargeFileMB,
			"retentionHours":       retention,
			"maxStlTriangles":      config.MaxSTLTriangles,
			"maxBatchFiles":        config.MaxBatchFiles,
			"deleteInputOnSuccess": true,
		},
		"checks":      checks,
		"certificate": ReadCertificate(),
		"controls":    buildControlMapping(),
		"data":        data,
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func formatHours(v float64) string {
	s := strconvFormatFloat(v)
	return s
}

func strconvFormatFloat(v float64) string {
	// 整数小时直接输出整数形式，与 JS 数字序列化保持一致。
	if v == float64(int64(v)) {
		return itoa(int(v))
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// 保留对 engine 包的引用，确保未来证书状态与引擎错误提示共享同一来源。
var _ = engine.ERROR_HINTS

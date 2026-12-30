// security.go 构建「隐私与安全」页（/privacy）展示的全部信息：运行时姿态、策略上限、检查项、
// ISO 控制域映射与认证状态。
//
// 这个文件的核心原则是「诚实」：
//   - 每一条检查项（checks）描述的都必须是代码里真实存在的机制，不能写没落实的承诺。
//     例：「仅回环地址监听」对应 app.go 的 Host 校验；「零遥测」对应代码里根本没有网络上报调用。
//   - 认证状态只认 compliance/certificate.json。没有真实证书就显示「待认证机构签发」，
//     绝不生成假的证书编号——ReadCertificate 里有一段专门的逻辑防止配置文件「声称已认证但材料不全」。
//   - 控制项映射（controls）里 implemented=false 的条目如实标注：组织治理类材料（风险评估、内部审核等）
//     是运营方的责任，软件本身做不到，就不假装做到。
//
// 对应的前端类型是 src/types.ts 的 Posture / CheckItem / ControlItem / CertificateInfo。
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
// 构建时 go:embed 要求 certificate.json 与本文件同目录，所以仓库里有一份副本在 internal/server/ 下。
//
//go:embed certificate.json
var embeddedCert embed.FS

// fallbackStatement 是没有任何证书信息时的默认声明文案。措辞刻意明确：「尚未取得证书」，
// 而不是模糊的「符合标准」。
const fallbackStatement = "本软件按 ISO/IEC 27001 与 ISO/IEC 27701 的控制域进行设计与自评；认证须由认可的第三方认证机构对运营组织审核后签发。当前版本尚未取得证书。"

// defaultCertificate 返回「未认证」状态的完整登记：所有证书字段为 nil，只有标准名、状态与声明。
// 用 map 而不是 struct：这个结构要和 JSON 文件合并（ReadCertificate），map 合并更直接。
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
//
// 查找顺序（先找到的生效）：
//  1. CX_CERT_FILE 环境变量指向的文件（部署时不想把证书放进固定位置）。
//  2. 可执行文件同级的 compliance/certificate.json（发行包的常规位置）。
//  3. 当前工作目录下的 compliance/certificate.json（从仓库根目录运行时）。
//  4. 编译期内嵌的副本（以上都没有时的兜底）。
//
// 读到后与默认值合并（文件里有的字段覆盖默认值），然后做一致性修正——这是防「配置错误导致虚假宣称」的关键：
//   - 若 status 写的是 "certified"，但 certificateNumber / certificationBody / validUntil / scope 任一缺失，
//     强制降级为 "not_certified"（或 "in_progress"）。证书不能只有一句话，得有编号、机构、有效期和范围。
//   - statusLabel 为空时按 status 给默认文案（「待认证机构签发」或「已认证」）。
//
// 文件不存在、无法解析或为空 → 返回默认的未认证登记。本函数永不返回 nil。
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

// buildControlMapping 返回 ISO/IEC 27001 & 27701 控制域与本软件功能的对应表，显示在隐私页的「控制项」区。
//
// 每一项的 id 是标准里的控制域编号（A.5 信息策略 / A.8 技术安全 / PIMS 隐私信息管理），
// implemented 标记本软件是否落实了该项。前六项是软件能做且已做到的；最后一项 implemented=false 是刻意的：
// 认证审核需要的组织治理材料（适用范围声明、风险评估、内部审核、管理评审）是运营方的责任，
// 软件做不了，如实标注比全部打勾更可信。测试 TestPostureAndStats 会断言至少有一项是 false。
//
// 改动这里的文案时要同步 docs/compliance-self-assessment.md。
func buildControlMapping() []map[string]any {
	return []map[string]any{
		{"id": "A.5 / 数据最小化", "title": "只保留完成任务所需的最少数据",
			"detail": "转换成功后立即删除输入副本；输出与未完成任务的输入最多保留 24 小时，之后自动清除。", "implemented": true},
		{"id": "A.8 / 资产管理", "title": "模型内容不进入日志与遥测",
			"detail": "任务工作记录只保存文件名、大小、哈希与状态等元数据；不记录几何内容，也不上报任何使用数据。", "implemented": true},
		{"id": "A.8 / 访问控制", "title": "仅本机回环可访问",
			"detail": "服务只绑定 127.0.0.1，并校验 Host 请求头，阻断 DNS 重绑定与局域网访问；不启用 CORS。", "implemented": true},
		{"id": "A.8 / 传输保护", "title": "数据不经过网络传输",
			"detail": "浏览器与本机服务之间的通信不离开设备；页面不加载任何外部脚本、字体、统计或 CDN 资源。", "implemented": true},
		{"id": "A.8 / 恶意软件防护", "title": "每个任务独立进程与超时终止",
			"detail": "解析在受限的子进程中执行，单任务超时会被强制终止，不会波及其他文件或主服务。", "implemented": true},
		{"id": "A.5 / 隐私权利响应", "title": "一键彻底清除本机数据",
			"detail": "“隐私与安全”页提供立即清除入口，删除全部输入、输出、临时文件与任务工作记录，无需等待保留期。", "implemented": true},
		{"id": "PIMS / 组织治理", "title": "认证审核所需的管理体系材料",
			"detail": "适用范围声明、风险评估、内部审核、管理评审与纠正措施等属于运营组织的管理责任，需在认证审核前另行准备（软件本身不构成认证）。", "implemented": false},
	}
}

// BuildPosture 生成「隐私与安全」页使用的运行时姿态快照。
//
// 参数：
//   - port：实际监听的端口（从连接的本地地址取，不是配置值——端口被占用时会顺延）。
//   - data：本地数据统计摘要（Manager.LocalDataSummary 的返回值），原样透传给页面展示占用情况。
//
// 返回的 map 直接作为 /api/security/posture 的 posture 字段，结构见 src/types.ts 的 Posture。
// 五个区块：runtime（运行时事实）、policy（上限数值）、checks（检查项，全部 ok=true——
// 它们描述的是已经落实的机制，若哪天某个机制被移除，这里要同步改成 false 而不是删掉检查项）、
// certificate（ReadCertificate 的结果）、controls（控制域映射）、data。
//
// runtime.note 那句「若接入第三方桥接命令，其行为由接入方负责」是必要的边界说明：
// 本软件能保证自己的引擎离线，但用户自己接的 CrossManager 会不会联网，本软件管不到。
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
			"detail": "无需等待保留期，可立即删除全部上传、输出、临时文件与任务工作记录。", "ok": true},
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

// itoa 是整数转十进制字符串的手写实现，功能等价于 strconv.Itoa。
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

// formatHours 把保留小时数格式化为展示用字符串（24 → "24"，0.5 → "0.5"）。
func formatHours(v float64) string {
	s := strconvFormatFloat(v)
	return s
}

// strconvFormatFloat 把浮点数转成 JSON 风格的字符串：整数不带小数部分，非整数用标准 JSON 序列化。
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

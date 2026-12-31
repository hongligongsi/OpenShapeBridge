// Package config 集中管理运行时上限与本地路径，与 Node 版 server/config.mjs 保持完全一致。
//
// 两类配置：
//
//  1. 常量（const 块）：需求硬约束或产品决策，改了要重新编译。前端通过 /api/capabilities 拿到它们的值
//     来渲染界面（如「单文件 ≤ 200 MB」），所以改这里等于改了用户看到的承诺，README 也要同步。
//
//  2. 环境变量覆盖（var 块）：运维 / 高级用户可在不改代码的前提下调整的运行时参数。
//     在进程启动时读一次（包初始化），运行中改环境变量不生效，需要重启服务。
//     非法值（非数字、≤0）一律回落到默认值而不报错——配置错了不该让服务起不来。
//
// 与 Node 版的同步义务：server/config.mjs 是同名常量的 Node 实现，两版的值必须一致
// （历史例外：Node 版 MAX_STL_TRIANGLES 默认 300,000，因为其 WASM 引擎内存压力更大）。
// 改任何一项都要看一眼另一边。
//
// 完整的环境变量清单（含 engine 包读取的那些）见 docs/project-structure.md §11.1。
package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// AppName 是展示给用户的产品名（启动横幅、/api/health、/api/capabilities）。
	AppName = "OpenShapeBridge"
	// AppVersion 是版本号，同时出现在 package.json 与启动横幅里。发新版时两处一起改。
	AppVersion = "1.1.2"

	// 需求硬约束：任意输入文件不超过 200 MB（含查看器上传与模型格式转换上传）。
	// 两道防线：streamUpload 先看声明的 Content-Length，再边读边计数——客户端可能谎报长度。
	// 前端在浏览器里也按同一上限预检（limits.maxFileBytes），被拦的文件一个字节都不发。
	MaxFileMB    = 200
	MaxFileBytes = MaxFileMB * 1024 * 1024

	// 装配体拆分对单文件更严格：≤ 150 MB（文件越大拆分耗时越长）。
	SplitMaxFileMB    = 150
	SplitMaxFileBytes = SplitMaxFileMB * 1024 * 1024

	// 打印风险分析单文件上限：≤ 100 MB（文件越大射线壁厚检测耗时越长）。
	PrintRiskMaxFileMB    = 100
	PrintRiskMaxFileBytes = PrintRiskMaxFileMB * 1024 * 1024

	// CNC 制造分析单文件上限：≤ 150 MB，仅支持 STEP / STP 单零件模型（不支持装配体）。
	CNCMaxFileMB    = 150
	CNCMaxFileBytes = CNCMaxFileMB * 1024 * 1024

	// 超过该体积即提示「文件较大，处理耗时更长」。只是提醒，不是拒绝——用户确认后照常处理。
	// 前端把整批候选文件里 ≥ 此值的挑出来走确认弹窗（Workbench 的 pendingLarge）。
	LargeFileMB    = 20
	LargeFileBytes = LargeFileMB * 1024 * 1024

	// 单次最多同时添加 24 个文件，避免浏览器与队列过载。
	// 前端 handleFiles 与后端 CreateJobs 各校验一次。压缩包不占这个名额（它有自己的 MaxArchiveFiles）。
	MaxBatchFiles = 24
	// 压缩包内文件数量上限（需求文档 §11 / §17.3，也是查看器上传规格）。超过则整包拒绝。
	MaxArchiveFiles = 50
	// 压缩包解压后总字节上限，防止压缩炸弹：一个 1 MB 的 zip 可以解出几 GB 的零字节文件。
	// 600 MB ≈ 3 个满额文件的量，与 200 MB 单文件上限配套。
	MaxArchiveTotalBytes = 600 * 1024 * 1024
	// MaxHistory 是历史记录条数上限。超过后最旧的记录（连同其输出文件）被丢弃。
	// 前端 AppContext 也按同一数字裁剪本地列表。
	MaxHistory = 200

	// 仅监听回环地址：不做局域网共享，默认也不暴露到公网。
	// 这是本地模式的安全基石（见 server/app.go 的 hostAllowed）：默认值不要改。
	// 服务器 / 容器部署时用 CX_HOST=0.0.0.0 显式覆盖，且必须同时设置 CX_AUTH_TOKEN（main.go 会强制检查）。
	// DefaultPort 是首选端口；被占用时 main.go 会自动向后尝试最多 12 个端口。
	DefaultPort = 5178
)

// 可从环境变量覆盖的运行时参数。每个变量的含义、默认值与适用范围：
//
//	CX_HOST                 监听地址。默认 127.0.0.1（本地模式）。服务器 / 容器部署设 0.0.0.0，此时必须设置 CX_AUTH_TOKEN。
//	CX_ALLOWED_HOSTS        Host 头白名单（逗号分隔，支持 * 通配全部）。默认空 = 仅本机回环（防 DNS 重绑定）。
//	                        服务器部署按实际访问域名填写，例如 "converter.example.com"。
//	CX_AUTH_TOKEN           访问令牌。非空即进入「服务器部署」模式：除 /api/health 外的全部 API 需携带
//	                        Authorization: Bearer <token>（SSE / 下载可用 ?token= 查询参数）。
//	                        公开部署（无需登录、任何人可上传）：不设令牌，改设 CX_ALLOW_NO_TOKEN=1。
//	CX_ALLOW_NO_TOKEN       无令牌公开部署的显式豁免开关。仅当监听非回环地址且未设 CX_AUTH_TOKEN 时生效；
//	                        设 1 / true / yes 后服务不带任何鉴权对外开放，启动横幅给出醒目风险提示。
//	                        这是给「信任网络内共享」或「刻意完全公开」场景的后门：默认关闭，公网裸奔仍拒绝启动。
//	CX_MAX_STL_TRIANGLES    STL 三角面上限。默认 4,000,000（对齐 200 MB 二进制 STL ≈ 4,194,304 面）。合法值：正整数。
//	CX_RETENTION_HOURS      文件保留小时数。默认 24。合法值：正数（可带小数）。越小越隐私安全，但用户回来下载时文件可能已没了。
//	CX_CONVERT_TIMEOUT_MS   单任务转换超时（毫秒）。默认 180,000（3 分钟）。到时子进程被强杀，任务标 E_TIMEOUT。
//	CX_BRIDGE_TIMEOUT_MS    桥接任务超时（毫秒）。默认 300,000（5 分钟）。桥接要启动商业软件，给更长时间。
//
// 下面是 engine 包自己读的环境变量（不在这里，避免 config 依赖 engine）：
//
//	CX_COPLANAR_MERGE / CX_COPLANAR_COS / CX_COPLANAR_DIST_RATIO   共面合并开关与阈值（coplanar.go）
//	CX_BRIDGE_CMD / CX_CROSSMANAGER_CMD / …                        桥接引擎配置（bridge.go）
//	CX_7ZA_CMD                                                    7za.exe 路径（server/archive.go）
//	CX_CERT_FILE                                                  认证登记路径（server/security.go）
var (
	// Host 是监听地址：默认 127.0.0.1（本地模式，安全基石）；服务器 / 容器部署用 CX_HOST=0.0.0.0 显式覆盖。
	// 覆盖为非回环地址时必须同时设置 AuthToken（见 main.go 的启动前检查），否则服务拒绝启动。
	Host = envDefault("CX_HOST", "127.0.0.1")
	// AllowedHosts 是 Host 头白名单（逗号分隔，支持 * 通配全部，不区分大小写）。
	// 默认空 = 仅本机回环，保持防 DNS 重绑定的本地安全姿态；服务器部署按实际访问域名填写。
	AllowedHosts = strings.TrimSpace(os.Getenv("CX_ALLOWED_HOSTS"))
	// AuthToken 是服务器 / 公网部署的访问令牌。非空即进入「服务器部署」模式：
	// 除 /api/health 外全部 API 需携带 Authorization: Bearer <token>（SSE / 下载可用 ?token=）。
	AuthToken = strings.TrimSpace(os.Getenv("CX_AUTH_TOKEN"))
	// AllowNoToken 是无令牌公开部署的显式豁免开关（见上方变量注释）。只有在 main.go 的
	// 「非回环监听且无令牌」检查里被消费：设为真值才放行完全公开的无鉴权部署。
	AllowNoToken = envTrue("CX_ALLOW_NO_TOKEN")

	// STL 三角面上限：默认 4,000,000 面，与「单文件 ≤ 200 MB」的体积上限对齐
	// （200 MB 二进制 STL 约 4,194,304 面）。精简写出后每面约 0.72 KB STEP。
	MaxSTLTriangles  = envPositiveInt("CX_MAX_STL_TRIANGLES", 4000000)
	RetentionHours   = envPositiveFloat("CX_RETENTION_HOURS", 24)
	ConvertTimeoutMs = envPositiveInt("CX_CONVERT_TIMEOUT_MS", 180000)
	BridgeTimeoutMs  = envPositiveInt("CX_BRIDGE_TIMEOUT_MS", 300000)
)

// DeployMode 返回部署形态："local"（默认，仅本机回环、零上传）或 "server"（文件上传到服务器处理）。
// 两种 "server" 形态都算：设了 CX_AUTH_TOKEN 的鉴权部署，或 CX_ALLOW_NO_TOKEN=1 的无登录公开部署——
// 对用户的隐私语义完全一致（模型离开浏览器、上传到这台服务器），前端文案不需要区分是否需要登录。
func DeployMode() string {
	if AuthToken != "" {
		return "server"
	}
	// 无令牌公开部署：监听非回环地址 + 显式豁免开关，文件同样会上传到服务器，按 server 模式如实告示。
	if !IsLoopbackBind() && AllowNoToken {
		return "server"
	}
	return "local"
}

// IsLoopbackBind 判断监听地址是否为本机回环。true 时保持本地模式，无需访问令牌。
func IsLoopbackBind() bool {
	h := strings.ToLower(strings.TrimSpace(Host))
	h = strings.Trim(h, "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// envTrue 读取布尔环境变量（1 / true / yes / y，不区分大小写）；未设置或其它值视为 false。
// 用于 CX_ALLOW_NO_TOKEN 这类「显式开门」型开关——宽松匹配反而危险，宁可要求写清楚。
func envTrue(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "y":
		return true
	}
	return false
}

// envDefault 读取字符串环境变量；未设置时返回 fallback。
func envDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// envPositiveInt 读环境变量 key 并解析为正整数；未设置、非数字或 ≤0 时返回 fallback。
func envPositiveInt(key string, fallback int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

// envPositiveFloat 是 envPositiveInt 的浮点版，用于允许小数的参数（如 0.5 小时的保留期）。
func envPositiveFloat(key string, fallback float64) float64 {
	v, err := strconv.ParseFloat(os.Getenv(key), 64)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

// DataDir 返回本地数据目录的绝对路径。
// 优先级：CX_DATA_DIR 环境变量 → 可执行文件同级的 .openshapebridge/ → 当前工作目录下的 .openshapebridge/。
// 选「exe 同级」而不是用户目录（如 %APPDATA%）：这是个绿色软件，数据跟着程序走，拷走整个目录就带走了全部痕迹。
// 目录本身由 server.NewManager 创建，这里只负责算路径。
func DataDir() string {
	if dir := os.Getenv("CX_DATA_DIR"); dir != "" {
		return dir
	}
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), ".openshapebridge")
	}
	wd, _ := os.Getwd()
	return filepath.Join(wd, ".openshapebridge")
}

// Port 返回首选监听端口：PORT 环境变量（正整数）或 DefaultPort。
// 注意这只是起点，main.go 在端口被占时会继续尝试 port+1、port+2…。
func Port() int {
	return envPositiveInt("PORT", DefaultPort)
}

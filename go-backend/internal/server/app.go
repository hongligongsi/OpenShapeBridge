package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
)

// App 是 HTTP 服务与 SSE 广播的容器。
//
// 请求处理链：Handler()（Host 校验 + 访问令牌 + 安全响应头）→ mux 路由 → 各 handle* 方法。
// 任务状态变化通过 Manager.emit 回调进入 broadcast，再分发给所有 SSE 客户端。
type App struct {
	Manager *Manager
	// Split 管理「装配体拆分」任务队列与零件产物（独立于格式转换队列）。
	Split *SplitManager
	// PrintRisk 管理「打印风险分析」任务队列、风险网格与报告（独立于格式转换队列）。
	PrintRisk *PrintRiskManager
	// CNC 管理「CNC 制造分析」任务队列、问题着色网格与报告（独立于格式转换队列）。
	CNC *CNCManager
	mux       *http.ServeMux
	// webFS 是前端静态资源来源。开发时优先用磁盘上的 dist/（改完前端不用重新编译 Go）；
	// 找不到时回落到编译期内嵌的 webdist/，这正是发行版单文件的工作方式。
	webFS   fs.FS
	mu      sync.Mutex
	clients map[chan []byte]struct{} // 每个已连接的 SSE 客户端一个带缓冲 channel
}

// hostOnly 从 Host 头中剥离端口与 IPv6 方括号，返回小写主机名。
// 兼容 IPv6 字面量 [::1]:port 与 host:port 两种写法。
func hostOnly(hostHeader string) string {
	host := strings.ToLower(strings.TrimSpace(hostHeader))
	if strings.HasPrefix(host, "[") {
		if end := strings.IndexByte(host, ']'); end > 0 {
			host = host[1:end]
		}
	} else {
		if i := strings.IndexByte(host, ':'); i >= 0 {
			host = host[:i]
		}
	}
	return host
}

// isLoopbackHost 判断请求的 Host 头是否指向本机回环地址。
//
// 这是防 DNS 重绑定的关键：恶意网页可以把某个域名解析到 127.0.0.1，然后浏览器就会带着那个域名
// 向本服务发请求；而浏览器对跨域响应有同源限制，攻击者拿不到数据——除非服务自己把 Host 当作无所谓。
// 只放行 127.0.0.1 / localhost / ::1，其他一律 403。空 Host 也拒绝（HTTP/1.1 必须带 Host）。
func isLoopbackHost(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
	host := hostOnly(hostHeader)
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// hostAllowed 按部署模式校验 Host 头：
//   - 本地模式（CX_ALLOWED_HOSTS 未配置）：仅本机回环，见 isLoopbackHost；
//   - 服务器模式（CX_ALLOWED_HOSTS 已配置）：按白名单放行（逗号分隔，支持 * 通配全部）。
//
// 空 Host 一律拒绝（HTTP/1.1 必须带 Host）。
func hostAllowed(hostHeader string) bool {
	if config.AllowedHosts == "" {
		return isLoopbackHost(hostHeader)
	}
	if hostHeader == "" {
		return false
	}
	host := hostOnly(hostHeader)
	for _, allowed := range strings.Split(config.AllowedHosts, ",") {
		a := strings.ToLower(strings.TrimSpace(allowed))
		if a == "" {
			continue
		}
		if a == "*" || a == host {
			return true
		}
	}
	return false
}

// tokenValid 校验请求是否携带正确的访问令牌（服务器模式，config.AuthToken 非空时启用）。
// 令牌按优先级从三处读取：Authorization: Bearer <token>、X-Auth-Token 头、?token= 查询参数
// （SSE EventSource 与直接打开的下载链接无法自定义请求头，只能走查询参数）。
// 比较用 subtle.ConstantTimeCompare，避免时序侧信道。
func tokenValid(r *http.Request) bool {
	want := config.AuthToken
	if want == "" {
		return true
	}
	got := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		got = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("X-Auth-Token"))
	}
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// SanitizeUploadName 清洗上传文件名：去掉路径、控制字符与首尾空白，只保留展示名。
//
// 这个名字只用于展示与推导下载名，真实落盘文件名用的是随机 id（见 handleUpload），
// 所以这里不需要防 Windows 保留名之类的问题，重点是：
//   - 剥掉任何路径部分（浏览器可能发来含目录的相对路径，也可能是刻意构造的穿越尝试）
//   - 去掉控制字符，避免它们进入日志或 JSON 响应
//   - 超长名字截断但保留扩展名，否则后续按扩展名识别格式会失败
//
// 返回空字符串表示名字无效，调用方应拒绝请求。
func SanitizeUploadName(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	name := raw
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimSpace(b.String())
	if name == "." || name == ".." {
		name = ""
	}
	if len(name) > 180 {
		ext := engine.ExtOf(name)
		if len(ext) > 16 {
			ext = ext[:16]
		}
		name = name[:180-len(ext)] + ext
	}
	return name
}

// 统一的 JSON 响应出口。所有接口的成功响应都带 "ok": true，错误响应都带 "ok": false + code + message + hint，
// 前端 src/lib/api.ts 的 request() 依赖这一约定来判断成败并构造 ApiError。

// writeJSON 写出成功或任意状态的 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeError 把 engine 层返回的任意 error 归一化（engine.ToPublicError）后写成错误响应。
// 非 ConversionError 的意外错误会被包装成 E_INTERNAL / 500，不会把 Go 原始错误文本直接吐给前端。
func writeError(w http.ResponseWriter, err error) {
	pe := engine.ToPublicError(err)
	writeJSON(w, pe.Status, map[string]any{"ok": false, "code": pe.Code, "message": pe.Message, "hint": pe.Hint})
}

// writeErrCode 是 HTTP 层自己产生错误时的出口（如 Host 校验失败、路由不存在），直接指定状态码与错误码。
func writeErrCode(w http.ResponseWriter, status int, code, message, hint string) {
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "message": message, "hint": hint})
}

// findDistDir 寻找磁盘上的前端构建产物目录，供开发模式下免编译刷新页面。
// 按优先级依次尝试：可执行文件同级的 dist/、当前工作目录的 dist/、上一级目录的 dist/。
// 都找不到时返回空串，buildWebFS 会改用内嵌资源——发行版就是这种情况。
func findDistDir() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "dist"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "dist"))
	}
	// 兼容从 go-backend 目录直接运行或开发模式。
	candidates = append(candidates, filepath.Join("..", "dist"))
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "index.html")); err == nil {
			return c
		}
	}
	return ""
}

// NewApp 创建 HTTP 应用（不监听端口，便于测试时用随机端口启动）。
// Manager 的 SSE 回调直接绑定到 app.broadcast，这样任务状态变化能实时推到页面。
func NewApp(dataDir string) (*App, error) {
	app := &App{
		mux:     http.NewServeMux(),
		clients: make(map[chan []byte]struct{}),
	}
	manager, err := NewManager(dataDir, app.broadcast)
	if err != nil {
		return nil, err
	}
	app.Manager = manager
	splitMgr, err := NewSplitManager(dataDir)
	if err != nil {
		return nil, err
	}
	app.Split = splitMgr
	riskMgr, err := NewPrintRiskManager(dataDir)
	if err != nil {
		return nil, err
	}
	app.PrintRisk = riskMgr
	cncMgr, err := NewCNCManager(dataDir)
	if err != nil {
		return nil, err
	}
	app.CNC = cncMgr
	app.webFS = buildWebFS(findDistDir())
	app.routes()
	return app, nil
}

// broadcast 向所有 SSE 客户端推送事件，非阻塞。
//
// 为什么不是「发不出去就等」：broadcast 是在 Manager 持有 mu 的调用栈里被触发的（emitJobLocked 等），
// 一旦在这里阻塞，整个任务队列都会卡住——一个打开着页面却切到后台的浏览器标签页就能让所有人的转换停摆。
//
// 每个客户端 channel 有 64 个缓冲。满了说明该客户端消费不过来（通常是页面在后台被节流），
// 此时丢弃它最旧的一条事件、再把新事件塞进去：
//   - 丢的是进度类中间状态，前端收到更新的状态后自然会覆盖，不会留下错误的最终状态；
//   - 真正重要的最终状态（done / error）是最新事件，一定在队列末尾被保留。
//
// 极端情况下若第二条也塞不进（缓冲为 0，目前不会出现），事件被丢弃；前端刷新页面时会通过 /api/jobs 重新拉全量。
func (a *App) broadcast(event map[string]any) {
	b, err := json.Marshal(event)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for ch := range a.clients {
		select {
		case ch <- b:
		default:
			// 客户端消费过慢时丢弃最旧事件，避免阻塞转换队列。
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- b:
			default:
			}
		}
	}
}

// Handler 返回带有全局安全中间件的 HTTP handler。
//
// 每个请求进来先过两道门，再进路由：
//  1. Host 校验（见 isLoopbackHost）——不通过直接 403，连静态文件也不给。
//  2. 一组安全响应头，对所有响应（包括静态资源与下载）生效：
//     - CSP：脚本 / 样式 / 连接全部限制在同源。前端因此不能用 eval / 内联脚本，
//     e2e 测试也只能用定位器等待而不是 page.waitForFunction（见 scripts/e2e.mjs 的注释）。
//     style-src 开 'unsafe-inline' 是因为 React 会把动态进度条宽度写成内联 style。
//     - nosniff：禁止浏览器嗅探 MIME，配合下载接口显式设置的 Content-Type 防止 .stp 被当 HTML 执行。
//     - frame-ancestors 'none' + X-Frame-Options DENY：防点击劫持。
//     - Permissions-Policy：本应用用不到摄像头 / 麦克风 / 定位 / 支付 / USB，全部显式关闭。
//     - COOP / CORP same-origin：切断跨窗口引用与跨站资源复用。
//
// 注意这里没有 CORS 头：本服务只应被自己的页面访问，任何跨域请求都该被浏览器拦下。
func (a *App) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1) Host 校验：本地模式只接受本机回环 Host（防 DNS 重绑定）；服务器模式按 CX_ALLOWED_HOSTS 白名单放行。
		if !hostAllowed(r.Host) {
			writeErrCode(w, http.StatusForbidden, "E_FORBIDDEN_HOST", "该 Host 不在允许列表内。", "")
			return
		}
		// 2) 访问令牌（服务器模式）：设置了 CX_AUTH_TOKEN 时，除健康检查外的全部 API 需携带正确令牌。
		//    静态页面不拦（登录页需要先加载），敏感数据一律只在 API 后面。
		if config.AuthToken != "" && strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/health" {
			if r.Header.Get("Authorization") == "" && r.Header.Get("X-Auth-Token") == "" && r.URL.Query().Get("token") == "" {
				writeErrCode(w, http.StatusUnauthorized, "E_AUTH_REQUIRED", "需要访问令牌。", "请输入部署者提供的访问令牌。")
				return
			}
			if !tokenValid(r) {
				writeErrCode(w, http.StatusUnauthorized, "E_AUTH_INVALID", "访问令牌不正确。", "")
				return
			}
		}
		// 3) 安全响应头：CSP 限制在同源，禁止任何外部连接与内联脚本。
		h := w.Header()
		h.Set("Content-Security-Policy", strings.Join([]string{
			"default-src 'self'",
			"script-src 'self'",
			"style-src 'self' 'unsafe-inline'",
			"img-src 'self' data: blob:",
			"font-src 'self' data:",
			"connect-src 'self'",
			"worker-src 'self' blob:",
			"object-src 'none'",
			"base-uri 'self'",
			"form-action 'self'",
			"frame-ancestors 'none'",
		}, "; "))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		a.mux.ServeHTTP(w, r)
	})
}

// routes 注册全部 HTTP 路由。
//
// 用 Go 1.22+ 的「方法 + 路径」模式注册，不匹配的方法会由 ServeMux 自动返回 405，
// 不需要自己写方法判断。/api/ 前缀的兜底 404 放在最后：Go 1.22 的 mux 按「最具体优先」匹配，
// 所以它只接住真正不存在的 /api/ 路径，不会抢走上面注册的具体路由。
// "/" 兜底交给 handleStatic 处理前端页面（含 SPA 路由回落）。
// /api/jobs/cancel-all 与 /api/jobs/{id}/cancel 段数不同，不会互相误匹配。
//
// 路由总览（与 README「主要 API」一节保持一致）：
//
//	GET    /api/health                      健康检查
//	GET    /api/capabilities                格式矩阵、限制、引擎与桥接状态（前端首屏据此渲染）
//	POST   /api/files?name=                 流式上传单个文件
//	GET    /api/files/{id}/raw              读取原始暂存字节（浏览器直读格式）
//	GET    /api/preview?fileId=             生成本机解码的预览网格 / 二维图纸
//	DELETE /api/files/{id}                  移除尚未转换的暂存文件
//	POST   /api/archive?name=               导入 ZIP / RAR / 7Z
//	POST   /api/convert                     提交文件 id 列表，创建转换任务
//	POST   /api/jobs/cancel-all             取消整个批次
//	POST   /api/jobs/{id}/cancel            取消单个任务
//	GET    /api/jobs                        全部任务（历史）
//	GET    /api/jobs/{id}                   单个任务
//	GET    /api/jobs/{id}/download          下载输出
//	POST   /api/jobs/{id}/reveal            在文件管理器中定位输出
//	GET    /api/events                      SSE 实时事件流
//	GET    /api/security/posture            安全姿态与本地数据概览
//	POST   /api/maintenance/clear           一键彻底清除
//	GET    /api/stats                       任务统计
func (a *App) routes() {
	m := a.mux
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"ok": true, "app": config.AppName, "version": config.AppVersion,
			"time": time.Now().UTC().Format(time.RFC3339),
		})
	})
	m.HandleFunc("GET /api/capabilities", a.handleCapabilities)
	m.HandleFunc("POST /api/files", a.handleUpload)
	m.HandleFunc("GET /api/files/{id}/raw", a.handleRawFile)
	m.HandleFunc("DELETE /api/files/{id}", a.handleDeleteFile)
	m.HandleFunc("GET /api/preview", a.handlePreview)
	m.HandleFunc("POST /api/archive", a.handleArchive)
	m.HandleFunc("POST /api/convert", a.handleConvert)
	// 装配体拆分：创建任务 → 轮询状态 → 逐件下载 / 预览 / 取消。
	m.HandleFunc("POST /api/split", a.handleSplitCreate)
	m.HandleFunc("GET /api/split/{id}", a.handleSplitGet)
	m.HandleFunc("POST /api/split/{id}/cancel", a.handleSplitCancel)
	m.HandleFunc("GET /api/split/{id}/parts/{partId}/download", a.handleSplitDownload)
	m.HandleFunc("GET /api/split/{id}/parts/{partId}/preview", a.handleSplitPartPreview)
	m.HandleFunc("GET /api/split/{id}/assembly", a.handleSplitAssembly)
	// 打印风险分析：提交 → 轮询结果 → 最近记录 / 取消 / 风险着色网格 / 一键生成报告。
	m.HandleFunc("POST /api/print-risk", a.handlePrintRiskCreate)
	m.HandleFunc("GET /api/print-risk", a.handlePrintRiskList)
	m.HandleFunc("GET /api/print-risk/{id}", a.handlePrintRiskGet)
	m.HandleFunc("POST /api/print-risk/{id}/cancel", a.handlePrintRiskCancel)
	m.HandleFunc("GET /api/print-risk/{id}/mesh", a.handlePrintRiskMesh)
	m.HandleFunc("POST /api/print-risk/{id}/thin-wall", a.handlePrintRiskThinWallSettings)
	m.HandleFunc("GET /api/print-risk/{id}/report", a.handlePrintRiskReport)
	// CNC 制造分析：提交 → 轮询结果 → 最近记录 / 取消 / 问题着色网格 / 一键生成报告。
	m.HandleFunc("POST /api/cnc-analysis", a.handleCNCCreate)
	m.HandleFunc("GET /api/cnc-analysis", a.handleCNCList)
	m.HandleFunc("GET /api/cnc-analysis/{id}", a.handleCNCGet)
	m.HandleFunc("POST /api/cnc-analysis/{id}/cancel", a.handleCNCCancel)
	m.HandleFunc("GET /api/cnc-analysis/{id}/mesh", a.handleCNCMesh)
	m.HandleFunc("GET /api/cnc-analysis/{id}/report", a.handleCNCReport)
	m.HandleFunc("POST /api/jobs/cancel-all", a.handleCancelAll)
	m.HandleFunc("POST /api/jobs/{id}/cancel", a.handleCancelJob)
	m.HandleFunc("GET /api/jobs", a.handleJobs)
	// 任务工作记录：聚合四个模块（格式转换 / 装配体拆分 / 打印风险 / CNC）的全部记录。
	m.HandleFunc("GET /api/work-records", a.handleWorkRecords)
	m.HandleFunc("GET /api/jobs/{id}", a.handleJob)
	m.HandleFunc("GET /api/jobs/{id}/download", a.handleDownload)
	m.HandleFunc("POST /api/jobs/{id}/reveal", a.handleReveal)
	m.HandleFunc("GET /api/events", a.handleEvents)
	m.HandleFunc("GET /api/security/posture", a.handlePosture)
	m.HandleFunc("POST /api/maintenance/clear", a.handleClear)
	m.HandleFunc("GET /api/stats", a.handleStats)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErrCode(w, 404, "E_NOT_FOUND", "接口不存在。", "")
	})
	m.HandleFunc("/", a.handleStatic)
}

// handleCapabilities 返回前端渲染首屏所需的全部「能力」信息。
// 前端 Workbench 不硬编码任何格式或限额：支持哪些扩展名、几种输出格式、各引擎是否就绪、
// 单文件上限多少，全部来自这里。这样新增格式只需改 engine 包，页面自动跟上（需求 §19 的可扩展要求）。
//
// engines 是右侧「引擎状态」卡片的数据源，按固定顺序给出 STL / IGES / STEP / 原生 CAD 四行；
// native 那行的 status 与 tag 跟随桥接是否配置实时变化。
func (a *App) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	bridge := engine.ResolveBridge()
	engines := []map[string]any{
		{"id": "stl", "label": "STL → STP", "status": "ready", "tag": "内置",
			"detail": "流式重建 B-Rep：封闭网格输出实体，存在开放边时如实输出曲面壳体。", "formats": []string{"STL"}},
		{"id": "iges", "label": "IGES / IGS → STP", "status": "ready", "tag": "内置",
			"detail": "OpenCascade C++ 读取并转写为 STEP AP214；按源文件的曲面/壳体结构输出。", "formats": []string{"IGES"}},
		{"id": "step", "label": "STEP / STP → STP", "status": "ready", "tag": "内置",
			"detail": "OpenCascade 读取 STEP 并按 AP214 重新写出，几何不变，用于规范化与完整性校验。", "formats": []string{"STEP"}},
		{"id": "3dm", "label": "Rhino 3DM → STP", "status": "ready", "tag": "内置",
			"detail": "内置 openNURBS 读取 NURBS / B-rep / 挤出 / 网格 / SubD 并转换为 STEP AP214。", "formats": []string{"3DM"}},
		{"id": "native", "label": "原生 CAD → STP", "status": map[bool]string{true: "ready", false: "bridge-required"}[bridge.Configured],
			"tag":    map[bool]string{true: "桥接已接入", false: "需桥接引擎"}[bridge.Configured],
			"detail": bridge.Detail, "formats": []string{"SLDPRT", "SLDASM", "PRT", "X_T", "JT", "SAT"}},
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "app": map[string]any{"name": config.AppName, "version": config.AppVersion},
		// 部署模式：local = 本机回环零上传；server = 需访问令牌、文件仅在部署者的服务器上处理。
		// 前端据此渲染登录门与隐私文案（见 src/lib/deploy.ts）。
		"authRequired": config.AuthToken != "",
		"deployMode":   config.DeployMode(),
		"limits": map[string]any{
			"maxFileMB": config.MaxFileMB, "maxFileBytes": config.MaxFileBytes,
			"largeFileMB": config.LargeFileMB, "maxStlTriangles": config.MaxSTLTriangles,
			"maxBatchFiles": config.MaxBatchFiles, "maxArchiveFiles": config.MaxArchiveFiles,
			"retentionHours": config.RetentionHours,
		},
		"allowedExts": engine.AllowedExts(),
		"archiveExts": []string{"zip", "rar", "7z"},
		"formats":     engine.PublicFormats(),
		"units":       engine.PublicUnits(),
		"defaultUnit": engine.DefaultUnit,
		"output": map[string]any{
			"key": "STP", "ext": "stp", "label": "STP", "standard": "STEP AP214",
			"schema": "AUTOMOTIVE_DESIGN", "unit": engine.OutputUnit,
		},
		"outputFormats": engine.PublicOutputFormats(),
		"engines":       engines,
		// kernels 是「这份二进制 + 这台机器」的内核实况（OCCT / openNURBS / IfcOpenShell / LibreDWG / 桥接引擎），
		// 与启动横幅同一数据源：Docker 未链接 IfcOpenShell、Windows 未装 dwg2dxf 等差异都在这里如实呈现。
		"kernels": engine.ResolveKernels(),
		"bridge":  bridge,
		"split": map[string]any{
			"maxFileMB": config.SplitMaxFileMB, "maxFileBytes": config.SplitMaxFileBytes,
			"formats": []string{"STEP", "3MF", "OBJ", "STL"},
		},
		"printRisk": map[string]any{
			"maxFileMB": config.PrintRiskMaxFileMB, "maxFileBytes": config.PrintRiskMaxFileBytes,
			"formats":    []string{"STEP", "STL", "3MF", "OBJ"},
			"thresholds": map[string]float64{"highMM": engine.PrintRiskHighMM, "mediumMM": engine.PrintRiskMediumMM},
		},
		"cnc": map[string]any{
			"maxFileMB": config.CNCMaxFileMB, "maxFileBytes": config.CNCMaxFileBytes,
			"formats": []string{"STEP"},
			"note":    "仅支持 STEP / STP 单零件模型，不支持装配体格式",
			// 与 engine.CNCThresholds 保持一致：19 项检查的全部阈值一次性下发给前端。
			"thresholds": map[string]float64{
				"envelopeMediumMM": engine.CNCEnvelopeMediumMM, "envelopeHighMM": engine.CNCEnvelopeHighMM,
				"minDimMediumMM": engine.CNCMinDimMediumMM, "minDimHighMM": engine.CNCMinDimHighMM,
				"smallHoleMediumMM": engine.CNCSmallHoleMediumMM, "smallHoleHighMM": engine.CNCSmallHoleHighMM,
				"deepRatioMedium": engine.CNCDeepRatioMedium, "deepRatioHigh": engine.CNCDeepRatioHigh,
				"edgeMarginMediumMM": engine.CNCEdgeMarginMedium, "edgeMarginHighMM": engine.CNCEdgeMarginHigh,
				"sharpMediumDeg": engine.CNCSharpMediumDeg, "sharpHighDeg": engine.CNCSharpHighDeg,
				"filletHighMM": engine.CNCFilletHighMM, "filletMediumMM": engine.CNCFilletMediumMM,
				"slotWidthHighMM": engine.CNCSlotWidthHighMM, "slotWidthMediumMM": engine.CNCSlotWidthMediumMM,
				"deepSlotRatioMedium": engine.CNCDeepSlotRatioMedium, "deepSlotRatioHigh": engine.CNCDeepSlotRatioHigh,
				"thinWallHighMM": engine.CNCThinWallHighMM, "thinWallMediumMM": engine.CNCThinWallMediumMM,
				"duplicateMinCount": engine.CNCDuplicateMinCount,
			},
		},
	})
}

/* ----------------------------- 上传 ----------------------------- */

// streamUpload 流式接收请求体到目标路径，同时做 200 MB 硬限制与 SHA-256 计算。
// 返回 (size, sha256, error)；超限或空文件时删除 .part，不留下残留。
//
// 两道体积防线（需求硬约束：任意输入 ≤ 200 MB）：
//  1. 看声明的 Content-Length，超过就直接拒绝，一个字节都不落盘。
//  2. 边读边计数——客户端可能撒谎（声明小、实际发大），这是真正的硬限制；一旦越界立即停止并删除 .part。
//
// 为什么先写 .part 再 rename：写到一半的文件不希望被任何扫描目录的逻辑（如 cleanupExpired）当成完整文件。
// rename 在同一卷上是原子的，所以目标路径上要么没有文件、要么是完整文件。
// 顺带在同一遍读取里算出 SHA-256，供前端展示「输出指纹」并与源文件比对。
//
// 上传是流式的，全程只用 256 KB 缓冲，内存占用与文件大小无关。
func streamUpload(r *http.Request, finalPath string) (int64, string, error) {
	declared := r.ContentLength
	if declared > config.MaxFileBytes {
		return 0, "", engine.NewError("E_FILE_TOO_LARGE",
			fmt.Sprintf("文件超过 %d MB 上限，未写入本机磁盘。", config.MaxFileMB), 413,
			engine.ERROR_HINTS["E_FILE_TOO_LARGE"])
	}
	partPath := finalPath + ".part"
	file, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return 0, "", engine.NewError("E_UPLOAD_FAILED", "写入本地暂存文件失败，请检查磁盘空间与权限。", 500, "")
	}
	hasher := sha256.New()
	var size int64
	buf := make([]byte, 256*1024)
	for {
		n, readErr := r.Body.Read(buf)
		if n > 0 {
			size += int64(n)
			if size > config.MaxFileBytes {
				_ = file.Close()
				_ = os.Remove(partPath)
				return 0, "", engine.NewError("E_FILE_TOO_LARGE",
					fmt.Sprintf("文件超过 %d MB 上限，已停止接收。", config.MaxFileMB), 413,
					engine.ERROR_HINTS["E_FILE_TOO_LARGE"])
			}
			_, _ = hasher.Write(buf[:n])
			if _, werr := file.Write(buf[:n]); werr != nil {
				_ = file.Close()
				_ = os.Remove(partPath)
				return 0, "", engine.NewError("E_UPLOAD_FAILED", "写入本地暂存文件失败。", 500, "")
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = file.Close()
			_ = os.Remove(partPath)
			return 0, "", engine.NewError("E_UPLOAD_FAILED", "读取上传数据失败。", 400, "")
		}
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(partPath)
		return 0, "", engine.NewError("E_UPLOAD_FAILED", "保存上传文件失败。", 500, "")
	}
	if size == 0 {
		_ = os.Remove(partPath)
		return 0, "", engine.NewError("E_EMPTY_FILE", "文件内容为空，无法转换。", 400, "")
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return 0, "", engine.NewError("E_UPLOAD_FAILED", "保存上传文件失败。", 500, "")
	}
	return size, hex.EncodeToString(hasher.Sum(nil)), nil
}

// handleUpload 处理单个文件上传：POST /api/files?name=<原始文件名>，请求体即文件内容。
//
// 文件名走 query 而不是请求头或 multipart：前端用 XHR 直接把 File 对象当 body 发（见 api.ts 的
// uploadFileWithProgress），这样才能拿到稳定的上传进度事件；原始名字只需用于识别格式与展示。
// 真实落盘路径是 uploads/<随机id>.<ext>，与用户给的文件名完全无关——既避开中文 / 空格 / 非法字符，
// 也让并发上传同名文件互不覆盖。返回 201 与暂存记录（含 sha256、是否需要桥接）。
func (a *App) handleUpload(w http.ResponseWriter, r *http.Request) {
	name := SanitizeUploadName(r.URL.Query().Get("name"))
	if name == "" {
		writeErrCode(w, 400, "E_INVALID_FILENAME", "缺少有效的文件名。", "")
		return
	}
	format, ok := engine.FormatForFilename(name)
	if !ok {
		writeErrCode(w, 415, "E_UNSUPPORTED_FORMAT",
			fmt.Sprintf("不支持的文件类型「.%s」。", engine.ExtOf(name)),
			"当前支持："+strings.Join(engine.AllowedExts(), "、"))
		return
	}
	id := newID()
	finalPath := filepath.Join(a.Manager.UploadsDir(), id+"."+engine.ExtOf(name))
	size, sha, err := streamUpload(r, finalPath)
	if err != nil {
		writeError(w, err)
		return
	}
	rec := a.Manager.RegisterFile(&FileRecord{
		ID: id, Name: name, Ext: engine.ExtOf(name), FormatKey: format.Key,
		FormatLabel: format.Label, Size: size, SHA256: sha,
		InputPath: finalPath, CreatedAt: nowMs(),
	})
	writeJSON(w, 201, map[string]any{"ok": true, "file": a.Manager.ToPublicFile(rec)})
}

// handleDeleteFile 移除一个尚未转换的暂存文件（用户从模型格式转换列表点 × 时调用）。
// 若该文件已有任务在排队或转换中，返回 409 而不是强行删除——否则 worker 会在读文件时突然失败。
// 想停止一个已入队的任务应当用取消接口，而不是删文件。
func (a *App) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec := a.Manager.GetFileRecord(id)
	if rec == nil {
		writeErrCode(w, 404, "E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已被移除或已过期。", "")
		return
	}
	if a.Manager.fileInUse(id) {
		writeErrCode(w, 409, "E_FILE_IN_USE", "该文件正在队列中或正在转换，暂时不能移除。", "")
		return
	}
	a.Manager.RemoveFileRecord(id)
	writeJSON(w, 200, map[string]any{"ok": true, "removed": true})
}

// handleArchive 导入压缩包：POST /api/archive?name=<包名>，请求体即压缩包字节。
//
// 流程：压缩包先流式落到 tmp/（同样受 200 MB 限制），交给 ExtractArchive 逐条目校验并解出受支持的模型文件
// 到 uploads/，最后无论成败都删掉压缩包本身（defer os.Remove）——只保留解出来的模型。
// 「部分成功」是常态：包里混有无关文件时，能转的入列、不能转的进 rejected 列表，各自带原因，不会整包拒绝。
// 整包级别的失败（加密、嵌套、损坏、超限）才返回错误，详见 archive.go。
func (a *App) handleArchive(w http.ResponseWriter, r *http.Request) {
	name := SanitizeUploadName(r.URL.Query().Get("name"))
	ext := engine.ExtOf(name)
	if name == "" || !engine.ARCHIVE_EXTS[ext] {
		writeErrCode(w, 415, "E_ARCHIVE_UNSUPPORTED",
			fmt.Sprintf("不支持的压缩包类型「.%s」。", ext),
			"当前支持 ZIP、RAR、7Z 压缩包，单包不超过 200 MB，包内不超过 50 个文件。")
		return
	}
	archivePath := filepath.Join(a.Manager.TmpDir(), "arc_"+newID()+"."+ext)
	if _, _, err := streamUpload(r, archivePath); err != nil {
		writeError(w, err)
		return
	}
	defer os.Remove(archivePath)
	files, rejected, err := ExtractArchive(a.Manager, archivePath, name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{
		"ok": true, "archive": name, "files": files,
		"rejected": rejected, "maxArchiveFiles": config.MaxArchiveFiles,
	})
}

/* ----------------------------- 转换任务 ----------------------------- */

// handleConvert 创建转换任务：POST /api/convert，JSON 体 {fileIds, unit, outputFormat}。
// 请求体限制 256 KB——fileIds 最多 24 个 32 字符的 id，正常远小于此，设限只是防御。
// 返回 202 Accepted：任务只是被接受并排队，真正进度通过 SSE 推送，这与「转换是异步的」语义一致。
func (a *App) handleConvert(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var body struct {
		FileIDs      []string `json:"fileIds"`
		Unit         string   `json:"unit"`
		OutputFormat string   `json:"outputFormat"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&body); err != nil {
		writeErrCode(w, 400, "E_BAD_REQUEST", "请求格式不正确或内容过大。", "")
		return
	}
	jobs, err := a.Manager.CreateJobs(body.FileIDs, body.Unit, body.OutputFormat)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true, "jobs": jobs})
}

// handleCancelJob 取消单个任务，返回取消后的任务状态（前端用它立即更新该行，不等 SSE）。
func (a *App) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	job, err := a.Manager.CancelJob(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "job": job})
}

// handleCancelAll 取消整个批次，返回实际取消的数量与取消后的队列快照。
func (a *App) handleCancelAll(w http.ResponseWriter, r *http.Request) {
	cancelled := a.Manager.CancelAll()
	writeJSON(w, 200, map[string]any{
		"ok": true, "cancelled": cancelled, "queue": a.Manager.QueueState(),
	})
}

// handleJobs 返回全部任务与队列快照。前端在首次加载、手动刷新、SSE 重连后用它拉全量，
// 弥补断线期间可能丢掉的事件。Cache-Control: no-store 防止浏览器缓存历史列表。
func (a *App) handleJobs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{
		"ok": true, "jobs": a.Manager.GetHistory(), "queue": a.Manager.QueueState(),
	})
}

func (a *App) handleJob(w http.ResponseWriter, r *http.Request) {
	job := a.Manager.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_JOB_NOT_FOUND", "找不到该任务工作记录。", "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "job": job})
}

// handleDownload 输出任务的成品文件。
//
// 文件名同时给两种形式：filename= 是纯 ASCII 回退（给不认 RFC 5987 的老客户端），
// filename*=UTF-8” 是标准写法，支持中文文件名（需求：输出名保留源文件主体）。
// ASCII 版把非可打印字符与引号、反斜杠替换掉，防止破坏 Content-Disposition 头的语法。
// Content-Type 按扩展名显式指定为 model/*，配合全局 nosniff 头，浏览器只会下载而不会尝试渲染。
func (a *App) handleDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job := a.Manager.GetJob(id)
	if job == nil {
		writeErrCode(w, 404, "E_JOB_NOT_FOUND", "找不到该任务工作记录。", "")
		return
	}
	path, jerr := a.Manager.GetOutputPath(id)
	if jerr != nil {
		writeErrCode(w, 410, jerr.Code, jerr.Message, "")
		return
	}
	downloadName, _ := job["downloadName"].(string)
	if downloadName == "" {
		downloadName = "model.stp"
	}
	asciiFallback := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, downloadName)
	h := w.Header()
	h.Set("Content-Type", downloadContentType(strings.ToLower(filepath.Ext(downloadName))))
	h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s",
		asciiFallback, url.PathEscape(downloadName)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

// handleReveal 在系统文件管理器中定位已生成的输出文件（对应需求 §4.4 与 §22.1）。
// 路径只来自服务端查询结果，不接收任何用户传入路径——这是本接口不做任何「参数校验」也安全的原因：
// 客户端只能提供一个 job id，能定位到哪个文件完全由服务端决定。
//
// 三个平台的命令语义不同：Windows 的 explorer /select, 是「打开目录并选中该文件」，
// macOS 的 open -R 同义，Linux 的 xdg-open 没有统一的「选中」能力，只能打开所在目录。
// 用 Start 而不是 Run：不等待文件管理器退出，否则用户关掉资源管理器窗口前这个请求都会挂着。
func (a *App) handleReveal(w http.ResponseWriter, r *http.Request) {
	path, jerr := a.Manager.GetOutputPath(r.PathValue("id"))
	if jerr != nil {
		writeErrCode(w, 410, jerr.Code, "输出文件尚不可用，无法打开所在位置。", "请等待转换完成，或重新转换后再试。")
		return
	}
	var cmd *exec.Cmd
	switch osAndArch() {
	case "windows":
		cmd = exec.Command("explorer", "/select,"+path)
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	_ = cmd.Start()
	writeJSON(w, 200, map[string]any{
		"ok": true, "revealed": true, "directory": filepath.Dir(path), "platform": osAndArch(),
	})
}

func osAndArch() string {
	return runtime.GOOS
}

/* ----------------------------- 事件流与维护 ----------------------------- */

// handleEvents 是 SSE 事件流：前端页面的实时进度、队列变化与「已清除」通知全部走这一条长连接。
//
// 连接建立后的时序：
//  1. 先写 retry: 2000 —— 告诉浏览器断线后 2 秒自动重连（EventSource 自己会重试，不需要前端写重连逻辑）。
//  2. 立刻推一条 hello 事件带当前队列快照，让刚连上的页面不必再等下一个事件就能显示正确状态。
//  3. 把自己的 channel 注册进 a.clients，之后 broadcast 推的每条事件都会写到这里并立即 Flush。
//  4. 每 20 秒写一行注释帧（: keep-alive）——SSE 没有内置心跳，没有它的话反向代理 / 浏览器
//     会在空闲一段时间后悄悄断开连接。
//
// 事件格式是标准的 data: <json>\n\n，JSON 里用 type 字段区分 hello / job / queue / reset，
// 前端 AppContext 据此分发。请求上下文结束（页面关闭、网络断开）时从 a.clients 注销并返回。
func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrCode(w, 500, "E_SSE_UNAVAILABLE", "当前连接不支持事件流。", "")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	_, _ = io.WriteString(w, "retry: 2000\n\n")
	hello, _ := json.Marshal(map[string]any{
		"type": "hello", "queue": a.Manager.QueueState(), "serverTime": nowMs(),
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", hello)
	flusher.Flush()

	ch := make(chan []byte, 64)
	a.mu.Lock()
	a.clients[ch] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.clients, ch)
		a.mu.Unlock()
	}()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			flusher.Flush()
		case msg := <-ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}

// handlePosture 返回「隐私与安全」页需要的全部信息：运行时姿态、策略上限、检查项、认证状态与本地数据概览。
// 端口从连接的本地地址取而不是配置值——端口被占用时会自动顺延，只有实际监听的端口才是真的。
// 认证状态来自 compliance/certificate.json（见 security.go），页面如实显示「尚未认证」，不展示虚构证书。
func (a *App) handlePosture(w http.ResponseWriter, r *http.Request) {
	port := 0
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if tcp, ok := addr.(*net.TCPAddr); ok {
			port = tcp.Port
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{
		"ok": true, "posture": BuildPosture(port, a.Manager.LocalDataSummary()),
	})
}

// handleClear 是隐私页「一键彻底清除」： uploads/ outputs/ tmp/ 全部清空，任务工作记录归零。
// Manager.ClearAll 会广播 type=reset，所有打开的页面（包括发起请求的那个）都会据此清空本地列表。
// 这是不可逆操作，前端在调用前会弹确认框。
func (a *App) handleClear(w http.ResponseWriter, r *http.Request) {
	a.Manager.ClearAll()
	a.Split.Clear()
	a.PrintRisk.Clear()
	a.CNC.Clear()
	writeJSON(w, 200, map[string]any{
		"ok": true, "cleared": true, "message": "本机上传、输出、临时文件与任务工作记录已全部清除。",
	})
}

// handleStats 给出任务统计（总数 / 已完成 / 失败）、实时队列与本地数据概览。
// 一个接口把「现在怎么样」说清楚，便于外部脚本或排障时一次拿到全貌，而不用分别请求多个接口。
func (a *App) handleStats(w http.ResponseWriter, r *http.Request) {
	history := a.Manager.GetHistory()
	done, failed := 0, 0
	for _, job := range history {
		switch job["status"] {
		case "done":
			done++
		case "error":
			failed++
		}
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "total": len(history), "done": done, "failed": failed,
		"queue": a.Manager.QueueState(), "data": a.Manager.LocalDataSummary(),
	})
}

// handleStatic 提供前端静态资源，并兜住所有非 /api/ 的路径。
//
// 安全要点：请求路径先经过 path.Clean("/"+path) 规范化——把 /../、/./、// 这类片段折叠掉，
// 再去掉开头的 /，得到的 name 只可能是资源根目录内的相对路径，无法用 .. 逃逸到 webFS 之外。
// （fs.ReadFile 本身也会拒绝包含 .. 的路径，这里是双保险。）
//
// SPA 回落：前端用了 react-router 的 /history 与 /privacy 两个路由，但磁盘上只有 index.html。
// 任何找不到的路径都回落到 index.html，由前端路由接管——这样用户在 /history 刷新页面不会 404。
// 注意回落只针对「文件不存在」；真不存在的 /api/ 路径在函数开头已经被拦下返回 JSON 404。
//
// 缓存策略按目录区分：assets/ 下的文件名带内容哈希，内容变了名字就变，可以放心缓存一年且 immutable；
// index.html 等其他文件用 no-cache（每次都向服务端确认），保证发新版后用户不会卡在旧页面上。
func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErrCode(w, 404, "E_NOT_FOUND", "接口不存在。", "")
		return
	}
	if a.webFS == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(503)
		_, _ = io.WriteString(w, "前端尚未构建：请先运行 npm run build。")
		return
	}
	// path.Clean 处理 "." ".." 等片段，确保只能访问资源根目录内的文件
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	data, err := fs.ReadFile(a.webFS, name)
	if err != nil {
		// 未命中具体文件时回落到 index.html，SPA 路由刷新不会 404
		name = "index.html"
		data, err = fs.ReadFile(a.webFS, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if ct := staticContentType(name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	_, _ = w.Write(data)
}

// downloadContentType 按输出格式返回下载响应的 MIME 类型。
// 优先用 IANA 注册的 model/* 类型；桥接写出的商业格式（x_t / sat / 3dm / c4d）没有通用 MIME，统一给 octet-stream。
func downloadContentType(ext string) string {
	switch ext {
	case ".stp", ".step":
		return "model/step"
	case ".igs", ".iges":
		return "model/iges"
	case ".stl":
		return "model/stl"
	case ".wrl":
		return "model/vrml"
	case ".dxf":
		return "image/vnd.dxf"
	default:
		return "application/octet-stream"
	}
}

// staticContentType 补充 Windows 注册表缺少 MIME 映射的常见前端类型。
func staticContentType(name string) string {
	if ct := mime.TypeByExtension(strings.ToLower(path.Ext(name))); ct != "" {
		return ct
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	}
	return ""
}

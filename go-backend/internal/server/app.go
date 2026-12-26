package server

import (
	"crypto/sha256"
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
type App struct {
	Manager *Manager
	mux     *http.ServeMux
	webFS   fs.FS // 前端静态资源：优先磁盘 dist/，否则为内嵌资源
	mu      sync.Mutex
	clients map[chan []byte]struct{}
}

func isLoopbackHost(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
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
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// SanitizeUploadName 清洗上传文件名：去掉路径、控制字符与首尾空白，只保留展示名。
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

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, err error) {
	pe := engine.ToPublicError(err)
	writeJSON(w, pe.Status, map[string]any{"ok": false, "code": pe.Code, "message": pe.Message, "hint": pe.Hint})
}

func writeErrCode(w http.ResponseWriter, status int, code, message, hint string) {
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "message": message, "hint": hint})
}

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
	app.webFS = buildWebFS(findDistDir())
	app.routes()
	return app, nil
}

// broadcast 向所有 SSE 客户端推送事件，非阻塞。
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
func (a *App) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1) Host 校验：只接受本机回环 Host，防 DNS 重绑定与局域网访问。
		if !isLoopbackHost(r.Host) {
			writeErrCode(w, http.StatusForbidden, "E_FORBIDDEN_HOST", "仅允许通过本机回环地址访问。", "")
			return
		}
		// 2) 安全响应头：CSP 限制在同源，禁止任何外部连接与内联脚本。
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
	m.HandleFunc("DELETE /api/files/{id}", a.handleDeleteFile)
	m.HandleFunc("POST /api/archive", a.handleArchive)
	m.HandleFunc("POST /api/convert", a.handleConvert)
	m.HandleFunc("POST /api/jobs/cancel-all", a.handleCancelAll)
	m.HandleFunc("POST /api/jobs/{id}/cancel", a.handleCancelJob)
	m.HandleFunc("GET /api/jobs", a.handleJobs)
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

func (a *App) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	bridge := engine.ResolveBridge()
	engines := []map[string]any{
		{"id": "stl", "label": "STL → STP", "status": "ready", "tag": "内置",
			"detail": "流式重建 B-Rep：封闭网格输出实体，存在开放边时如实输出曲面壳体。", "formats": []string{"STL"}},
		{"id": "iges", "label": "IGES / IGS → STP", "status": "ready", "tag": "内置",
			"detail": "OpenCascade C++ 读取并转写为 STEP AP214；按源文件的曲面/壳体结构输出。", "formats": []string{"IGES"}},
		{"id": "step", "label": "STEP / STP → STP", "status": "ready", "tag": "内置",
			"detail": "OpenCascade 读取 STEP 并按 AP214 重新写出，几何不变，用于规范化与完整性校验。", "formats": []string{"STEP"}},
		{"id": "native", "label": "原生 CAD → STP", "status": map[bool]string{true: "ready", false: "bridge-required"}[bridge.Configured],
			"tag": map[bool]string{true: "桥接已接入", false: "需桥接引擎"}[bridge.Configured],
			"detail": bridge.Detail, "formats": []string{"SLDPRT", "SLDASM", "PRT", "X_T", "JT", "SAT", "3DM"}},
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "app": map[string]any{"name": config.AppName, "version": config.AppVersion},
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
		"engines": engines,
		"bridge":  bridge,
	})
}

/* ----------------------------- 上传 ----------------------------- */

// streamUpload 流式接收请求体到目标路径，同时做 100 MB 硬限制与 SHA-256 计算。
// 返回 (size, sha256, error)；超限或空文件时删除 .part，不留下残留。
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

func (a *App) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec := a.Manager.GetFileRecord(id)
	if rec == nil {
		writeErrCode(w, 404, "E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已被移除或已过期。", "")
		return
	}
	for _, job := range a.Manager.GetHistory() {
		if job["fileId"] == id && (job["status"] == "queued" || job["status"] == "converting") {
			writeErrCode(w, 409, "E_FILE_IN_USE", "该文件正在队列中或正在转换，暂时不能移除。", "")
			return
		}
	}
	a.Manager.RemoveFileRecord(id)
	writeJSON(w, 200, map[string]any{"ok": true, "removed": true})
}

func (a *App) handleArchive(w http.ResponseWriter, r *http.Request) {
	name := SanitizeUploadName(r.URL.Query().Get("name"))
	ext := engine.ExtOf(name)
	if name == "" || !engine.ARCHIVE_EXTS[ext] {
		writeErrCode(w, 415, "E_ARCHIVE_UNSUPPORTED",
			fmt.Sprintf("不支持的压缩包类型「.%s」。", ext),
			"当前支持 ZIP、RAR、7Z 压缩包，单包不超过 100 MB，包内不超过 50 个文件。")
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

func (a *App) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	job, err := a.Manager.CancelJob(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "job": job})
}

func (a *App) handleCancelAll(w http.ResponseWriter, r *http.Request) {
	cancelled := a.Manager.CancelAll()
	writeJSON(w, 200, map[string]any{
		"ok": true, "cancelled": cancelled, "queue": a.Manager.QueueState(),
	})
}

func (a *App) handleJobs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{
		"ok": true, "jobs": a.Manager.GetHistory(), "queue": a.Manager.QueueState(),
	})
}

func (a *App) handleJob(w http.ResponseWriter, r *http.Request) {
	job := a.Manager.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_JOB_NOT_FOUND", "找不到该转换记录。", "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "job": job})
}

func (a *App) handleDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job := a.Manager.GetJob(id)
	if job == nil {
		writeErrCode(w, 404, "E_JOB_NOT_FOUND", "找不到该转换记录。", "")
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

// handleReveal 在系统文件管理器中定位已生成的 STEP（对应需求 §4.4）。
// 路径只来自服务端查询结果，不接收任何用户传入路径。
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

func (a *App) handleClear(w http.ResponseWriter, r *http.Request) {
	a.Manager.ClearAll()
	writeJSON(w, 200, map[string]any{
		"ok": true, "cleared": true, "message": "本机上传、输出、临时文件与历史记录已全部清除。",
	})
}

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

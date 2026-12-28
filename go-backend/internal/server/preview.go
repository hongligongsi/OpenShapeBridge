package server

// preview.go 提供查看器专用的两个只读接口：
//   GET /api/files/{id}/raw   读取原始暂存文件（浏览器直读 STL / OBJ / PLY / GLB / GLTF / 3MF / DXF）
//   GET /api/preview?fileId=  由独立 --preview 子进程生成 STL 三维网格或 DXF 二维图纸
//
// 两个接口的路径都只来自服务端 FileRecord，不接受用户传入路径，不暴露本地磁盘位置。
// 预览结果不写入历史、不占用输出目录，请求结束后立即删除临时文件。
import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
)

// handleRawFile 把暂存的原始文件字节直接交给浏览器，供 Three.js / Canvas 本地解析。
// 仅用于 ViewEngine 为 browser / canvas 的格式；其它格式走 handlePreview。
func (a *App) handleRawFile(w http.ResponseWriter, r *http.Request) {
	rec := a.Manager.GetFileRecord(r.PathValue("id"))
	if rec == nil {
		writeErrCode(w, 404, "E_FILE_NOT_FOUND", "找不到对应的文件，可能已被清理或页面已刷新。", "请重新拖入文件。")
		return
	}
	format, _ := engine.FormatForKey(rec.FormatKey)
	if format.ViewEngine != "browser" && format.ViewEngine != "canvas" {
		writeErrCode(w, 415, "E_VIEWER_USE_RAW", "该格式需要本机解码，不能直接读取原始字节。", "请通过 /api/preview?fileId= 获取预览。")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "inline")
	h.Set("Cache-Control", "no-store")
	http.ServeFile(w, r, rec.InputPath)
}

// handlePreview 为需要本机解码的格式生成预览：
//
//   - occt（STEP / STP / IGES / IGS）：OpenCascade 三角化 → 二进制 STL
//   - ifc：轻量 IFC-SPF 解析器 → 二进制 STL
//   - bridge（X_T / SAT / JT / PRT / SLDPRT / SLDASM）：授权桥接 → STEP → STL
//   - external（DWG）：用户配置的外部 DWG 转换器 → DXF
//
// 所有解码都在独立 --preview 子进程里执行，带超时强杀，防止大模型或卡住的商业软件拖垮主服务。
func (a *App) handlePreview(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("fileId"))
	rec := a.Manager.GetFileRecord(id)
	if rec == nil {
		writeErrCode(w, 404, "E_FILE_NOT_FOUND", "找不到对应的文件，可能已被清理或页面已刷新。", "请重新拖入文件。")
		return
	}
	format, ok := engine.FormatForKey(rec.FormatKey)
	if !ok {
		writeErrCode(w, 415, "E_UNSUPPORTED_FORMAT", "不支持的预览格式。", "")
		return
	}
	if format.ViewEngine == "browser" || format.ViewEngine == "canvas" {
		writeErrCode(w, 400, "E_VIEWER_USE_RAW", "该格式由浏览器本地解析，无需服务端转换。", "")
		return
	}

	// 用短小的纯英文临时文件名：商业转换器对中文路径兼容性差，同时避免路径穿越。
	ext := "stl"
	if format.ViewEngine == "external" {
		ext = "dxf"
	}
	outPath := filepath.Join(a.Manager.TmpDir(), fmt.Sprintf("prev_%s_%d.%s", newID(), time.Now().UnixNano(), ext))
	defer func() { _ = os.Remove(outPath) }()

	job := engine.PreviewJob{
		InputPath:  rec.InputPath,
		OutputPath: outPath,
		FormatKey:  rec.FormatKey,
		Ext:        rec.Ext,
	}
	payload, err := json.Marshal(job)
	if err != nil {
		writeErrCode(w, 500, "E_INTERNAL", "无法构造预览任务。", "")
		return
	}
	timeoutMs := config.ConvertTimeoutMs
	if format.ViewEngine == "bridge" || format.ViewEngine == "external" {
		timeoutMs = config.BridgeTimeoutMs
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(ctx, a.Manager.exePath, "--preview")
	cmd.Dir = filepath.Dir(a.Manager.UploadsDir())
	cmd.Stderr = nil // OCCT 调试输出含本地路径，按隐私策略丢弃
	stdin, err := cmd.StdinPipe()
	if err != nil {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "无法启动本地预览引擎。", "请重试。")
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "无法读取本地预览引擎输出。", "请重试。")
		return
	}
	if err := cmd.Start(); err != nil {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "无法启动本地预览引擎。", "请重试。")
		return
	}
	_, _ = stdin.Write(append(payload, '\n'))
	_ = stdin.Close()

	var line []byte
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		candidate := scanner.Bytes()
		if strings.Contains(string(candidate), `"ok"`) || strings.Contains(string(candidate), `"error"`) {
			line = append([]byte(nil), candidate...)
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		writeErrCode(w, 504, "E_TIMEOUT", "生成预览超时，已终止本地解码进程。", "可尝试简化模型，或先转为 STEP / STL 后查看。")
		return
	}
	if len(line) == 0 {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "本地预览引擎意外退出，未能生成预览。", "请重试，或先转为 STEP / STL 后查看。")
		return
	}
	var msg engine.PreviewMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "本地预览引擎返回了无效结果。", "请重试。")
		return
	}
	// 子进程以非零退出码返回业务错误是正常协议（见 RunPreviewCLI）；
	// 优先透传具体错误码与提示，不要一律覆写成「意外退出」。
	if msg.Error != nil {
		writeError(w, msg.Error)
		return
	}
	if waitErr != nil || msg.Data == nil || (msg.Data.Kind != "stl" && msg.Data.Kind != "dxf") {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "本地预览引擎意外退出，未能生成预览。", "请重试，或先转为 STEP / STL 后查看。")
		return
	}

	h := w.Header()
	h.Set("X-Preview-Kind", msg.Data.Kind)
	if msg.Data.Engine != "" {
		h.Set("X-Preview-Engine", msg.Data.Engine)
	}
	if msg.Data.Triangles > 0 {
		h.Set("X-Preview-Triangles", fmt.Sprintf("%d", msg.Data.Triangles))
	}
	if msg.Data.Kind == "dxf" {
		h.Set("Content-Type", "application/dxf")
	} else {
		h.Set("Content-Type", "model/stl")
	}
	h.Set("Cache-Control", "no-store")
	http.ServeFile(w, r, outPath)
}

// cnc.go 实现「CNC 制造分析」服务端子系统：
//   - CNCManager：分析任务队列（单并发）、结果持久化（cnc/<id>/meta.json + cncmesh.bin）、
//     保留期清理、最近记录列表；
//   - HTTP 接口：创建分析、查询进度与结果、最近记录、取消、问题着色网格、一键生成 HTML 报告。
//
// 分析本身在独立子进程（本二进制 --worker，Operation=cnc-analysis）内完成，主服务只负责调度与产物保管。

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
)

// cncTimeout 是单个 CNC 制造分析任务的硬超时；150 MB 的 STEP 读取与三角化可能较久，给 20 分钟。
const cncTimeout = 20 * time.Minute

// cncAllowedFormats 是按需求开放的 CNC 制造分析输入格式（不支持装配体，在 worker 内判定后拒绝）。
var cncAllowedFormats = map[string]bool{"STEP": true}

// CNCJob 是一次 CNC 制造分析任务的完整状态（同时持久化到 cnc/<id>/meta.json）。
type CNCJob struct {
	ID          string            `json:"id"`
	FileID      string            `json:"fileId"`
	SourceName  string            `json:"sourceName"`
	FormatKey   string            `json:"formatKey"`
	FormatLabel string            `json:"formatLabel"`
	Size        int64             `json:"size"`
	Status      string            `json:"status"` // queued | analyzing | done | error | cancelled
	Progress    *int              `json:"progress"`
	Phase       string            `json:"phase"`
	Stage       string            `json:"stage"`
	Result      *engine.CNCResult `json:"result,omitempty"`
	Error       *JobError         `json:"error,omitempty"`
	CreatedAt   int64             `json:"createdAt"`
	FinishedAt  *int64            `json:"finishedAt,omitempty"`

	inputPath string `json:"-"`
	dir       string `json:"-"`
}

// CNCListItem 是「最近分析记录」列表项（不包含问题明细）。
type CNCListItem struct {
	ID              string `json:"id"`
	SourceName      string `json:"sourceName"`
	FormatLabel     string `json:"formatLabel"`
	Size            int64  `json:"size"`
	Status          string `json:"status"`
	HighRiskCount   int    `json:"highRiskCount"`
	MediumRiskCount int    `json:"mediumRiskCount"`
	OverallRisk     string `json:"overallRisk"`
	Score           int    `json:"score"`
	CreatedAt       int64  `json:"createdAt"`
	FinishedAt      *int64 `json:"finishedAt,omitempty"`
}

// CNCManager 管理 CNC 制造分析任务队列与产物。
type CNCManager struct {
	mu          sync.Mutex
	dataDir     string
	cncDir      string
	exePath     string
	retentionMs time.Duration

	jobs    map[string]*CNCJob
	order   []string
	queue   []string
	active  *CNCJob
	cancel  context.CancelFunc
	stopCh  chan struct{}
	stopped bool
}

// NewCNCManager 创建管理器：恢复磁盘上未过期的已完成结果，清理残留，并启动保留期清理。
func NewCNCManager(dataDir string) (*CNCManager, error) {
	cncDir := filepath.Join(dataDir, "cnc")
	if err := os.MkdirAll(cncDir, 0o755); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if override := strings.TrimSpace(os.Getenv("CX_WORKER_BIN")); override != "" {
		exe = override
	}
	m := &CNCManager{
		dataDir: dataDir, cncDir: cncDir, exePath: exe,
		retentionMs: time.Duration(config.RetentionHours * float64(time.Hour)),
		jobs:        make(map[string]*CNCJob),
		stopCh:      make(chan struct{}),
	}
	m.loadExisting()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.mu.Lock()
				if !m.stopped {
					m.cleanupExpiredLocked(time.Now().UnixMilli())
				}
				m.mu.Unlock()
			}
		}
	}()
	return m, nil
}

// CNCDir 返回 CNC 制造分析根目录（测试 / 清理用）。
func (m *CNCManager) CNCDir() string { return m.cncDir }

func (m *CNCManager) loadExisting() {
	entries, err := os.ReadDir(m.cncDir)
	if err != nil {
		return
	}
	cutoff := time.Now().UnixMilli() - m.retentionMs.Milliseconds()
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(m.cncDir, ent.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
		if err != nil {
			_ = os.RemoveAll(dir)
			continue
		}
		var job CNCJob
		if err := json.Unmarshal(raw, &job); err != nil || job.ID == "" || job.Status != "done" || job.Result == nil {
			_ = os.RemoveAll(dir)
			continue
		}
		if job.FinishedAt != nil && *job.FinishedAt < cutoff {
			_ = os.RemoveAll(dir)
			continue
		}
		job.dir = dir
		m.jobs[job.ID] = &job
		m.order = append(m.order, job.ID)
	}
}

// Shutdown 停止后台清理并终止正在运行的分析进程。
func (m *CNCManager) Shutdown() {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.stopped = true
	if m.cancel != nil {
		m.cancel()
	}
	close(m.stopCh)
	m.mu.Unlock()
}

func cloneCNCJobLocked(job *CNCJob) *CNCJob {
	if job == nil {
		return nil
	}
	cp := *job
	if job.Progress != nil {
		p := *job.Progress
		cp.Progress = &p
	}
	if job.FinishedAt != nil {
		t := *job.FinishedAt
		cp.FinishedAt = &t
	}
	if job.Error != nil {
		e := *job.Error
		cp.Error = &e
	}
	if job.Result != nil {
		r := *job.Result
		r.Issues = append([]engine.CNCIssue(nil), job.Result.Issues...)
		r.Warnings = append([]string(nil), job.Result.Warnings...)
		s := job.Result.Summary
		s.Checks = append([]engine.CNCCheckStat(nil), job.Result.Summary.Checks...)
		r.Summary = s
		cp.Result = &r
	}
	return &cp
}

// Create 为已上传文件创建 CNC 制造分析任务并入队。
func (m *CNCManager) Create(rec *FileRecord) (*CNCJob, error) {
	if rec == nil {
		return nil, engine.NewError("E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已被清理或页面已刷新。", 410, "请重新上传文件。")
	}
	if !cncAllowedFormats[rec.FormatKey] {
		return nil, engine.NewError("E_CNC_UNSUPPORTED",
			fmt.Sprintf("CNC 制造分析暂不支持 %s 格式。", rec.FormatLabel), 415,
			"本功能仅支持 STEP / STP 单零件实体文件（不支持装配体）；其他格式请先转换为 STEP 实体。")
	}
	if rec.Size > config.CNCMaxFileBytes {
		return nil, engine.NewError("E_CNC_TOO_LARGE",
			fmt.Sprintf("文件大小超过分析上限 %d MB，无法进行 CNC 制造分析。", config.CNCMaxFileMB), 413,
			"请先在 CAD 软件中精简模型或拆分后再上传。")
	}
	if _, err := os.Stat(rec.InputPath); err != nil {
		return nil, engine.NewError("E_FILE_NOT_FOUND", "上传的源文件已不存在，请重新上传。", 410, "")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupExpiredLocked(now.UnixMilli())
	id := newID()
	dir := filepath.Join(m.cncDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, engine.NewError("E_CNC_OUTPUT", "无法创建分析输出目录，请检查磁盘空间与权限。", 500, "")
	}
	p := 0
	job := &CNCJob{
		ID: id, FileID: rec.ID, SourceName: rec.Name, FormatKey: rec.FormatKey, FormatLabel: rec.FormatLabel,
		Size: rec.Size, Status: "queued", Progress: &p, Phase: "queued", Stage: "等待分析",
		CreatedAt: now.UnixMilli(), inputPath: rec.InputPath, dir: dir,
	}
	m.jobs[id] = job
	m.order = append(m.order, id)
	m.queue = append(m.queue, id)
	m.pumpLocked()
	return cloneCNCJobLocked(job), nil
}

// GetJob 返回任务当前状态快照。
func (m *CNCManager) GetJob(id string) *CNCJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneCNCJobLocked(m.jobs[id])
}

// ListJobs 返回最近的任务列表（按创建时间倒序，最多 30 条，不含问题明细）。
func (m *CNCManager) ListJobs() []CNCListItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := append([]string(nil), m.order...)
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := m.jobs[ids[i]], m.jobs[ids[j]]
		if a == nil || b == nil {
			return a != nil
		}
		return a.CreatedAt > b.CreatedAt
	})
	out := make([]CNCListItem, 0, len(ids))
	for _, id := range ids {
		job := m.jobs[id]
		if job == nil {
			continue
		}
		if job.Status == "queued" || job.Status == "analyzing" || job.Status == "cancelled" {
			continue
		}
		item := CNCListItem{
			ID: job.ID, SourceName: job.SourceName, FormatLabel: job.FormatLabel, Size: job.Size,
			Status: job.Status, CreatedAt: job.CreatedAt, FinishedAt: job.FinishedAt,
		}
		if job.Result != nil {
			item.HighRiskCount = job.Result.Summary.HighRiskCount
			item.MediumRiskCount = job.Result.Summary.MediumRiskCount
			item.OverallRisk = job.Result.Summary.OverallRisk
			item.Score = job.Result.Summary.Score
		}
		out = append(out, item)
		if len(out) >= 30 {
			break
		}
	}
	return out
}

// Cancel 取消排队或执行中的任务。
func (m *CNCManager) Cancel(id string) (*CNCJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return nil, engine.NewError("E_CNC_NOT_FOUND", "找不到该分析记录，可能已被清理。", 404, "")
	}
	switch job.Status {
	case "queued":
		m.removeFromQueueLocked(id)
		job.Status = "cancelled"
		job.Phase = "cancelled"
		job.Stage = "已取消"
		now := time.Now().UnixMilli()
		job.FinishedAt = &now
		_ = os.RemoveAll(job.dir)
	case "analyzing":
		job.Status = "cancelled"
		job.Phase = "cancelled"
		job.Stage = "正在取消…"
		if m.active == job && m.cancel != nil {
			m.cancel()
		}
	}
	return cloneCNCJobLocked(job), nil
}

func (m *CNCManager) removeFromQueueLocked(id string) {
	next := m.queue[:0]
	for _, qid := range m.queue {
		if qid != id {
			next = append(next, qid)
		}
	}
	m.queue = next
}

func (m *CNCManager) pumpLocked() {
	if m.stopped || m.active != nil {
		return
	}
	for len(m.queue) > 0 {
		id := m.queue[0]
		m.queue = m.queue[1:]
		job := m.jobs[id]
		if job == nil || job.Status != "queued" {
			continue
		}
		job.Status = "analyzing"
		p := 0
		job.Progress = &p
		job.Phase = "starting"
		job.Stage = "正在启动分析进程"
		ctx, cancel := context.WithTimeout(context.Background(), cncTimeout)
		m.active = job
		m.cancel = cancel
		wjob := engine.WorkerJob{
			InputPath: job.inputPath, Name: job.SourceName, FormatKey: job.FormatKey,
			Operation: "cnc-analysis", OutputDir: job.dir, MaxTriangles: config.MaxSTLTriangles,
		}
		go m.execute(ctx, cancel, job, wjob)
		return
	}
}

// execute 在子进程中运行 CNC 制造分析并逐行读取进度与最终结果。
func (m *CNCManager) execute(ctx context.Context, cancel context.CancelFunc, job *CNCJob, wjob engine.WorkerJob) {
	defer cancel()
	payload, err := json.Marshal(wjob)
	if err != nil {
		m.failJob(job, engine.NewError("E_CNC_FAILED", "无法构造分析任务。", 500, ""))
		return
	}
	cmd := exec.CommandContext(ctx, m.exePath, "--worker")
	cmd.Dir = m.dataDir
	cmd.Stderr = nil
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.failJob(job, engine.NewError("E_CNC_FAILED", "无法启动分析引擎。", 500, "请重试。"))
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.failJob(job, engine.NewError("E_CNC_FAILED", "无法读取分析引擎输出。", 500, "请重试。"))
		return
	}
	if err := cmd.Start(); err != nil {
		m.failJob(job, engine.NewError("E_CNC_FAILED", "无法启动分析引擎。", 500, "请确认程序文件完整后重试。"))
		return
	}
	_, _ = stdin.Write(append(payload, '\n'))
	_ = stdin.Close()

	var final *struct {
		OK    bool
		Data  engine.CNCResult
		Error *engine.ConversionError
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var envelope struct {
			Type     string                  `json:"type"`
			Progress *int                    `json:"progress"`
			Phase    string                  `json:"phase"`
			Stage    string                  `json:"stage"`
			OK       bool                    `json:"ok"`
			Data     json.RawMessage         `json:"data"`
			Error    *engine.ConversionError `json:"error"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			continue
		}
		switch envelope.Type {
		case "progress":
			m.mu.Lock()
			if job.Status == "analyzing" {
				job.Progress = clampProgress(envelope.Progress)
				job.Phase = envelope.Phase
				job.Stage = envelope.Stage
			}
			m.mu.Unlock()
		case "result":
			res := &struct {
				OK    bool
				Data  engine.CNCResult
				Error *engine.ConversionError
			}{OK: envelope.OK, Error: envelope.Error}
			if envelope.OK && len(envelope.Data) > 0 {
				if err := json.Unmarshal(envelope.Data, &res.Data); err != nil {
					res.OK = false
					res.Error = &engine.ConversionError{Code: "E_CNC_FAILED", Message: "分析引擎返回了无法识别的结果。", Status: 500}
				}
			}
			final = res
		}
	}
	_ = cmd.Wait()

	m.mu.Lock()
	if m.active == job {
		m.active = nil
	}
	if job.Status == "cancelled" {
		_ = os.RemoveAll(job.dir)
		now := time.Now().UnixMilli()
		job.FinishedAt = &now
		job.Stage = "已取消"
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if ctx.Err() == context.DeadlineExceeded {
		m.finishWithErrorLocked(job, engine.NewError("E_CNC_TIMEOUT", "CNC 制造分析超时，已终止本地分析进程。", 504,
			"请先在 CAD 软件中简化模型或降低曲面细分后重试。"))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if final == nil {
		m.finishWithErrorLocked(job, engine.NewError("E_CNC_CRASHED", "分析进程意外退出，未能完成分析。", 500,
			"请重试；若文件较大，可先在 CAD 软件中简化模型后重新上传。"))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if !final.OK || final.Error != nil {
		ce := final.Error
		if ce == nil {
			ce = &engine.ConversionError{Code: "E_CNC_FAILED", Message: "CNC 制造分析失败。", Status: 500}
		}
		m.finishWithErrorLocked(job, ce)
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	data := final.Data
	if data.Summary.Faces <= 0 {
		m.finishWithErrorLocked(job, engine.NewError("E_CNC_EMPTY", "模型中没有可分析的几何。", 400, ""))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	p := 100
	now := time.Now().UnixMilli()
	job.Status = "done"
	job.Progress = &p
	job.Phase = "done"
	job.Result = &data
	if data.Summary.HighRiskCount+data.Summary.MediumRiskCount > 0 {
		job.Stage = fmt.Sprintf("检测完成：发现 %d 项高风险、%d 项中风险问题",
			data.Summary.HighRiskCount, data.Summary.MediumRiskCount)
	} else {
		job.Stage = "检测完成：未发现常见加工风险"
	}
	job.FinishedAt = &now
	job.Error = nil
	m.persistLocked(job)
	m.pumpLocked()
	m.mu.Unlock()
}

func (m *CNCManager) failJob(job *CNCJob, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == job {
		m.active = nil
	}
	m.finishWithErrorLocked(job, err)
	m.pumpLocked()
}

func (m *CNCManager) finishWithErrorLocked(job *CNCJob, err error) {
	pe := engine.ToPublicError(err)
	job.Status = "error"
	job.Phase = "error"
	job.Stage = "分析失败"
	job.Error = &JobError{Code: pe.Code, Message: pe.Message, Hint: pe.Hint}
	job.Result = nil
	now := time.Now().UnixMilli()
	job.FinishedAt = &now
	_ = os.RemoveAll(job.dir)
}

func (m *CNCManager) persistLocked(job *CNCJob) {
	if job.dir == "" {
		return
	}
	raw, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return
	}
	tmp := filepath.Join(job.dir, "meta.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(job.dir, "meta.json"))
}

func (m *CNCManager) cleanupExpiredLocked(nowMs int64) {
	cutoff := nowMs - m.retentionMs.Milliseconds()
	for id, job := range m.jobs {
		if job.Status == "analyzing" || job.Status == "queued" || job.Status == "cancelled" {
			continue
		}
		if job.FinishedAt != nil && *job.FinishedAt < cutoff {
			_ = os.RemoveAll(job.dir)
			delete(m.jobs, id)
			m.order = removeString(m.order, id)
		}
	}
	entries, err := os.ReadDir(m.cncDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		id := ent.Name()
		if _, ok := m.jobs[id]; ok {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if info.ModTime().UnixMilli() < cutoff {
			_ = os.RemoveAll(filepath.Join(m.cncDir, id))
		}
	}
}

// Clear 取消全部任务并删除所有分析产物（一键彻底清除时调用）。
func (m *CNCManager) Clear() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.queue = nil
	m.jobs = make(map[string]*CNCJob)
	m.order = nil
	m.mu.Unlock()
	_ = os.RemoveAll(m.cncDir)
	_ = os.MkdirAll(m.cncDir, 0o755)
}

// ResolveMesh 返回任务的问题着色网格文件路径（任务必须已完成且产物仍在保留期内）。
func (m *CNCManager) ResolveMesh(id string) (*CNCJob, string, error) {
	job := m.GetJob(id)
	if job == nil {
		return nil, "", engine.NewError("E_CNC_NOT_FOUND", "找不到该分析记录，可能已被清理。", 404, "")
	}
	if job.Status != "done" || job.Result == nil {
		return job, "", engine.NewError("E_CNC_NOT_READY", "分析尚未完成，暂时无法获取问题着色网格。", 409, "")
	}
	path := filepath.Join(m.cncDir, job.ID, "cncmesh.bin")
	if _, err := os.Stat(path); err != nil {
		return job, "", engine.NewError("E_CNC_EXPIRED", "该分析结果已被清理，请重新上传文件分析。", 410, "")
	}
	return job, path, nil
}

/* ------------------------------ HTTP 处理 ------------------------------ */

func (a *App) handleCNCCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FileID string `json:"fileId"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64*1024))
	if err := dec.Decode(&req); err != nil {
		writeErrCode(w, 400, "E_BAD_REQUEST", "请求格式无效，缺少 fileId。", "")
		return
	}
	req.FileID = strings.TrimSpace(req.FileID)
	if req.FileID == "" {
		writeErrCode(w, 400, "E_BAD_REQUEST", "缺少 fileId。", "")
		return
	}
	rec := a.Manager.GetFileRecord(req.FileID)
	if rec == nil {
		writeErrCode(w, 410, "E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已被清理或页面已刷新。", "请重新上传文件。")
		return
	}
	job, err := a.CNC.Create(rec)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true, "cnc": job})
}

func (a *App) handleCNCGet(w http.ResponseWriter, r *http.Request) {
	job := a.CNC.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_CNC_NOT_FOUND", "找不到该分析记录，可能已被清理。", "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "cnc": job})
}

func (a *App) handleCNCList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "jobs": a.CNC.ListJobs()})
}

func (a *App) handleCNCCancel(w http.ResponseWriter, r *http.Request) {
	job, err := a.CNC.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "cnc": job})
}

func (a *App) handleCNCMesh(w http.ResponseWriter, r *http.Request) {
	_, path, err := a.CNC.ResolveMesh(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-CNC-Mesh", "OSBRISK1")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

func (a *App) handleCNCReport(w http.ResponseWriter, r *http.Request) {
	job := a.CNC.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_CNC_NOT_FOUND", "找不到该分析记录，可能已被清理。", "")
		return
	}
	if job.Status != "done" || job.Result == nil {
		writeErrCode(w, 409, "E_CNC_NOT_READY", "分析尚未完成，无法生成报告。", "")
		return
	}
	html, err := renderCNCReport(job)
	if err != nil {
		writeErrCode(w, 500, "E_CNC_REPORT", "生成分析报告失败。", "请重试。")
		return
	}
	name := safeDownloadName("CNC制造分析报告_"+job.SourceName, "html")
	asciiFallback := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s",
		asciiFallback, url.PathEscape(name)))
	h.Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, html)
}

/* ------------------------------ HTML 报告 ------------------------------ */

type cncReportView struct {
	SourceName  string
	FormatLabel string
	SizeText    string
	AnalyzedAt  string
	Thresholds  engine.CNCThresholds
	Summary     engine.CNCSummary
	Issues      []engine.CNCIssue
	Warnings    []string
}

// cncCheckDescriptions 是 19 项检查在 HTML 报告表格中的一句话说明（按稳定 key 索引）。
var cncCheckDescriptions = map[string]string{
	"size":               "外形尺寸是否过小或超出常规加工行程",
	"bottom_fillet":      "底面/腔底过渡 R 角是否过小、能否清根",
	"deep_cavity":        "近似方形凹腔按深宽比检查排屑与刚性",
	"deep_slot":          "细长槽按深宽比检查铣刀悬伸与振刀风险",
	"deep_hole":          "孔深与孔径之比过大时排屑与断刀风险",
	"micro_hole":         "微孔/小孔直径过小导致钻头刚性不足",
	"inner_fillet":       "内壁凹圆角是否小于常规刀具半径",
	"narrow_slot":        "槽宽过小导致小径刀具刚性差",
	"thin_wall":          "相对表面间距/孔边余量过小导致让刀变形",
	"through_sharp_edge": "两竖直平面凹棱（通尖角边）无法清根",
	"blind_sharp_edge":   "含水平底面的凹棱（盲尖角边）清根困难",
	"undercut_hole":      "埋入孔或局部扩径倒扣孔无法从端面加工",
	"slanted_hole":       "孔轴线偏离 X/Y/Z 主轴超过 1°，需五轴或夹具",
	"logo":               "疑似 Logo/文字雕刻浅小曲面（启发式，需复核）",
	"undercut_feature":   "朝下凹面形成倒扣，+Z 刀具无法直接下刀（启发式）",
	"thread":             "孔壁附近周期性牙型曲面（启发式，需复核）",
	"stl_mesh":           "STEP 三角化中间 STL 网格的流形与退化面质量",
	"duplicate_feature":  "聚合同参数孔/圆角/槽，提示批量加工（提示项）",
	"internal_structure": "封闭内腔与壳结构（14³ 网格采样估计）",
}

// CheckDesc 供报告模板按检查项 key 取说明文案。
func (v cncReportView) CheckDesc(key string) string {
	return cncCheckDescriptions[key]
}

var cncReportTmpl = template.Must(template.New("cnc-report").Parse(cncReportHTML))

func renderCNCReport(job *CNCJob) (string, error) {
	res := job.Result
	if res == nil {
		return "", fmt.Errorf("missing result")
	}
	view := cncReportView{
		SourceName: job.SourceName, FormatLabel: job.FormatLabel, SizeText: formatBytesHuman(job.Size),
		AnalyzedAt: time.UnixMilli(job.CreatedAt).Format("2006-01-02 15:04:05"),
		Thresholds: res.Thresholds, Summary: res.Summary, Issues: res.Issues, Warnings: res.Warnings,
	}
	var sb strings.Builder
	if err := cncReportTmpl.Execute(&sb, view); err != nil {
		return "", err
	}
	return sb.String(), nil
}

const cncReportHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>CNC 制造分析报告 - {{.SourceName}}</title>
<style>
  :root { color-scheme: light; }
  * { box-sizing: border-box; }
  body { margin: 0; padding: 32px 20px; background: #f4f6f9; color: #1c2430; font: 14px/1.65 -apple-system, "Segoe UI", "Microsoft YaHei", sans-serif; }
  .page { max-width: 960px; margin: 0 auto; background: #fff; border-radius: 16px; padding: 36px 40px; box-shadow: 0 8px 32px rgba(20, 35, 60, .08); }
  h1 { margin: 0 0 6px; font-size: 24px; }
  .sub { color: #5b6878; margin: 0 0 18px; }
  .meta { display: flex; flex-wrap: wrap; gap: 8px 24px; padding: 12px 16px; background: #f7f9fc; border: 1px solid #e5eaf1; border-radius: 10px; margin-bottom: 22px; color: #435063; }
  .meta b { color: #1c2430; }
  .cards { display: grid; grid-template-columns: repeat(4, 1fr); gap: 12px; margin-bottom: 24px; }
  .card { border: 1px solid #e3e8ef; border-radius: 12px; padding: 14px 16px; background: #fbfcfe; }
  .card .k { color: #6a7687; font-size: 12px; }
  .card .v { font-size: 22px; font-weight: 700; margin-top: 4px; }
  .risk-high { color: #d4383f; } .risk-medium { color: #d98117; } .risk-low { color: #138a68; }
  h2 { font-size: 16px; margin: 26px 0 10px; padding-left: 10px; border-left: 3px solid #3d6fd8; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; }
  th, td { border: 1px solid #e3e8ef; padding: 8px 10px; text-align: left; vertical-align: top; }
  th { background: #f5f8fc; color: #435063; font-weight: 600; }
  .badge { display: inline-block; padding: 1px 8px; border-radius: 999px; font-size: 12px; font-weight: 600; white-space: nowrap; }
  .badge.high { background: #fde8e8; color: #c22b32; }
  .badge.medium { background: #fdf1de; color: #b36a0c; }
  .badge.info { background: #e9f0ff; color: #1c4f9c; }
  .badge.low { background: #e3f6ee; color: #0f7a5b; }
  .suggestion { color: #1c4f9c; }
  .loc { font-family: ui-monospace, Consolas, monospace; font-size: 12px; color: #5b6878; white-space: nowrap; }
  .warn { background: #fff8e8; border: 1px solid #f2d79c; border-radius: 10px; padding: 10px 14px; color: #7a5512; margin-top: 10px; }
  .note { color: #6a7687; font-size: 12px; margin-top: 22px; border-top: 1px solid #e5eaf1; padding-top: 14px; }
  @media print { body { background: #fff; padding: 0; } .page { box-shadow: none; padding: 12px; } }
</style>
</head>
<body>
<div class="page">
  <h1>CNC 制造分析报告</h1>
  <p class="sub">智能检测加工风险，降低返工成本 · 自动执行 19 项 CNC 可加工性检查</p>
  <div class="meta">
    <span>源文件：<b>{{.SourceName}}</b></span>
    <span>格式：<b>{{.FormatLabel}}</b></span>
    <span>大小：<b>{{.SizeText}}</b></span>
    <span>分析时间：<b>{{.AnalyzedAt}}</b></span>
  </div>
  <div class="cards">
    <div class="card"><div class="k">综合风险等级</div><div class="v {{if eq .Summary.OverallRisk "high"}}risk-high{{else if eq .Summary.OverallRisk "medium"}}risk-medium{{else}}risk-low{{end}}">{{if eq .Summary.OverallRisk "high"}}高风险{{else if eq .Summary.OverallRisk "medium"}}中风险{{else}}低风险{{end}}</div></div>
    <div class="card"><div class="k">可加工性评分</div><div class="v">{{.Summary.Score}}<span style="font-size:13px;color:#6a7687"> / 100</span></div></div>
    <div class="card"><div class="k">高风险问题</div><div class="v risk-high">{{.Summary.HighRiskCount}}</div></div>
    <div class="card"><div class="k">中风险问题</div><div class="v risk-medium">{{.Summary.MediumRiskCount}}</div></div>
  </div>
  <div class="meta">
    <span>外形尺寸：<b>{{printf "%.1f × %.1f × %.1f mm" (index .Summary.Dimensions 0) (index .Summary.Dimensions 1) (index .Summary.Dimensions 2)}}</b></span>
    <span>孔数量：<b>{{.Summary.HoleCount}}</b></span>
    <span>圆角：<b>{{.Summary.FilletCount}}</b></span>
    <span>槽：<b>{{.Summary.SlotCount}}</b></span>
    <span>尖角边：<b>{{.Summary.SharpCornerCount}}（通 {{.Summary.ThroughSharpCount}} / 盲 {{.Summary.BlindSharpCount}}）</b></span>
    <span>封闭内腔：<b>{{.Summary.InternalVoidCount}}</b></span>
    <span>B-Rep 面数：<b>{{.Summary.BRepFaces}}</b></span>
    <span>三角面数：<b>{{.Summary.Faces}}</b></span>
    {{if gt .Summary.VolumeMM3 0.0}}<span>体积：<b>{{printf "%.1f mm³" .Summary.VolumeMM3}}</b></span>{{end}}
  </div>

  <h2>检查项汇总（19 项）</h2>
  <table>
    <thead><tr><th>检查项</th><th>问题数</th><th>高风险</th><th>中风险</th><th>提示</th><th>说明</th></tr></thead>
    <tbody>
      {{range .Summary.Checks}}
      <tr>
        <td><b>{{.Label}}</b></td>
        <td>{{.Issues}}</td>
        <td class="risk-high">{{.High}}</td>
        <td class="risk-medium">{{.Medium}}</td>
        <td>{{.Info}}</td>
        <td>{{$.CheckDesc .Key}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>

  <h2>问题清单与修改建议</h2>
  {{if .Issues}}
  <table>
    <thead><tr><th style="width:44px">#</th><th style="width:72px">类型</th><th style="width:72px">级别</th><th>问题与位置</th><th>修改建议</th></tr></thead>
    <tbody>
      {{range .Issues}}
      <tr>
        <td>{{.ID}}</td>
        <td>{{.CategoryLabel}}</td>
        <td><span class="badge {{if eq .Severity "high"}}high{{else if eq .Severity "medium"}}medium{{else}}info{{end}}">{{if eq .Severity "high"}}高风险{{else if eq .Severity "medium"}}中风险{{else}}提示{{end}}</span></td>
        <td><b>{{.Title}}</b><br>{{.Detail}}<br><span class="loc">位置 ({{printf "%.1f, %.1f, %.1f" (index .Location 0) (index .Location 1) (index .Location 2)}}) mm</span></td>
        <td class="suggestion">{{.Suggestion}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p>19 项检查均未发现加工风险。</p>
  {{end}}

  {{if .Warnings}}
  <h2>补充提示</h2>
  {{range .Warnings}}<div class="warn">{{.}}</div>{{end}}
  {{end}}

  <h2>判定阈值说明</h2>
  <ul style="color:#435063;font-size:13px;margin:8px 0 0;padding-left:20px">
    <li>尺寸：任一外形尺寸 &gt; {{printf "%.0f" .Thresholds.EnvelopeMediumMM}} mm 记中风险，&gt; {{printf "%.0f" .Thresholds.EnvelopeHighMM}} mm 记高风险；最小外形尺寸 &lt; {{printf "%.1f" .Thresholds.MinDimMediumMM}} mm 记中风险，&lt; {{printf "%.1f" .Thresholds.MinDimHighMM}} mm 记高风险。</li>
    <li>孔与深孔：孔径 &lt; {{printf "%.1f" .Thresholds.SmallHoleMediumMM}} mm 记中风险，&lt; {{printf "%.1f" .Thresholds.SmallHoleHighMM}} mm 记高风险（微孔）；孔深径比 &gt; {{printf "%.1f" .Thresholds.DeepRatioMedium}} 记中风险，&gt; {{printf "%.1f" .Thresholds.DeepRatioHigh}} 记高风险；孔轴线偏离 X/Y/Z 主轴超过 1° 记斜孔中风险；孔壁到外形边界余量 &lt; {{printf "%.1f" .Thresholds.EdgeMarginMedium}} mm 记中风险，&lt; {{printf "%.1f" .Thresholds.EdgeMarginHigh}} mm 记高风险。</li>
    <li>圆角、槽与薄壁：内圆角 / 底部 R &lt; {{printf "%.1f" .Thresholds.FilletMediumMM}} mm 记中风险，&lt; {{printf "%.1f" .Thresholds.FilletHighMM}} mm 记高风险；槽宽 &lt; {{printf "%.1f" .Thresholds.SlotWidthMediumMM}} / {{printf "%.1f" .Thresholds.SlotWidthHighMM}} mm、深宽比 &gt; {{printf "%.1f" .Thresholds.DeepSlotRatioMedium}} / {{printf "%.1f" .Thresholds.DeepSlotRatioHigh}} 分别记中/高风险；壁厚 &lt; {{printf "%.1f" .Thresholds.ThinWallMediumMM}} / {{printf "%.1f" .Thresholds.ThinWallHighMM}} mm 记中/高风险。</li>
    <li>尖角边：两相邻平面凹棱按相邻面朝向分为通尖角边与盲尖角边；法向夹角 ≤ {{printf "%.0f" .Thresholds.SharpMediumDeg}}° 记中风险，≤ {{printf "%.0f" .Thresholds.SharpHighDeg}}° 记高风险（盲尖角边因底面清根更困难，高风险线额外收紧 10°）。</li>
    <li>启发式与局限：Logo、螺纹、倒扣特征由 B-Rep 曲面类型与朝向近似识别；内部空腔由 14³ 网格采样估计（小腔可能漏检）；STL模型检测针对 STEP 三角化生成的中间网格（不开放 STL 上传）；相同特征聚合为不计扣分的提示项。相关条目均在问题详情中标注，需结合工程图人工复核。</li>
  </ul>
  <p class="note">检测结果与报告可在文件有效期内随时查看；免费使用，不限次数。本报告由 OpenShapeBridge 在本地生成，模型文件未离开本机。评分仅按高风险每项扣 8 分、中风险每项扣 3 分计算（提示项不扣分）；分析结果基于几何规则自动判定，仅供加工前自查参考，具体工艺请结合设备、材料与装夹条件确认。</p>
</div>
</body>
</html>`

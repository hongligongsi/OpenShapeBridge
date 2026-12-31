package server

// split.go 实现「装配体拆分」的服务端子系统：
//   - SplitManager：拆分任务队列（单并发）、持久化元数据、保留期清理与取消；
//   - HTTP 接口：创建拆分、查询进度、取消、逐件下载、逐件预览（STEP 零件按需三角化为 STL）。
//
// 每个拆分任务同样通过独立子进程（本二进制 --worker，Operation=split）执行，主服务只负责
// 排队、转发进度与保管产物；这样大装配体拆分崩溃或超时不会拖垮主服务。

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"openshapebridge/internal/config"
	"openshapebridge/internal/engine"
)

// splitTimeout 是单个拆分任务的硬超时；150 MB 装配体逐个导出零件可能较久，给 15 分钟。
const splitTimeout = 15 * time.Minute

// splitAllowedFormats 是按需求开放的拆分输入格式（STEP 按结构树，3MF/OBJ/STL 按可拆解）。
var splitAllowedFormats = map[string]bool{"STEP": true, "3MF": true, "OBJ": true, "STL": true}

// SplitJob 是一次装配体拆分任务的前端可见状态（同时持久化到 splits/<id>/meta.json）。
type SplitJob struct {
	ID             string                 `json:"id"`
	FileID         string                 `json:"fileId"`
	SourceName     string                 `json:"sourceName"`
	FormatKey      string                 `json:"formatKey"`
	FormatLabel    string                 `json:"formatLabel"`
	Size           int64                  `json:"size"`
	Status         string                 `json:"status"` // queued | splitting | done | error | cancelled
	Progress       *int                   `json:"progress"`
	Phase          string                 `json:"phase"`
	Stage          string                 `json:"stage"`
	Parts          []engine.SplitPartInfo `json:"parts"`
	Warnings       []string               `json:"warnings,omitempty"`
	SplitMode      string                 `json:"splitMode,omitempty"`
	OutputLabel    string                 `json:"outputLabel,omitempty"`
	TotalTriangles int                    `json:"totalTriangles,omitempty"`
	// HasAssembly 表示 splits/<id>/assembly.bin（OSBPART1 多零件整体网格）存在，画布可做装配体联动。
	HasAssembly bool `json:"hasAssembly,omitempty"`
	Error       *JobError `json:"error,omitempty"`
	CreatedAt      int64                  `json:"createdAt"`
	FinishedAt     *int64                 `json:"finishedAt,omitempty"`

	// 内部字段：不暴露给前端，也不写入 meta.json。
	inputPath string `json:"-"`
	dir       string `json:"-"`
}

// SplitManager 管理拆分任务队列与产物。
type SplitManager struct {
	mu          sync.Mutex
	dataDir     string
	splitsDir   string
	exePath     string
	retentionMs time.Duration

	jobs   map[string]*SplitJob
	order  []string
	queue  []string
	active *SplitJob
	cancel context.CancelFunc
	stopCh chan struct{}
	stopped bool
}

// NewSplitManager 创建拆分管理器：加载磁盘上未过期的已完成后端记录，清理残留，并启动保留期清理。
func NewSplitManager(dataDir string) (*SplitManager, error) {
	splitsDir := filepath.Join(dataDir, "splits")
	if err := os.MkdirAll(splitsDir, 0o755); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if override := strings.TrimSpace(os.Getenv("CX_WORKER_BIN")); override != "" {
		exe = override
	}
	m := &SplitManager{
		dataDir: dataDir, splitsDir: splitsDir, exePath: exe,
		retentionMs: time.Duration(config.RetentionHours * float64(time.Hour)),
		jobs:        make(map[string]*SplitJob),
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

// SplitsDir 返回拆分会话根目录（测试 / 清理用）。
func (m *SplitManager) SplitsDir() string { return m.splitsDir }

// loadExisting 启动时恢复已完成任务，删除未完成残留（进程已退出）与过期目录。
func (m *SplitManager) loadExisting() {
	entries, err := os.ReadDir(m.splitsDir)
	if err != nil {
		return
	}
	now := time.Now().UnixMilli()
	cutoff := now - m.retentionMs.Milliseconds()
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(m.splitsDir, ent.Name())
		metaPath := filepath.Join(dir, "meta.json")
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			_ = os.RemoveAll(dir)
			continue
		}
		var job SplitJob
		if err := json.Unmarshal(raw, &job); err != nil || job.ID == "" || job.Status != "done" {
			_ = os.RemoveAll(dir)
			continue
		}
		if job.FinishedAt != nil && *job.FinishedAt < cutoff {
			_ = os.RemoveAll(dir)
			continue
		}
		job.dir = dir
		job.Parts = normalizePersistedParts(job.Parts)
		// 兼容旧记录：以磁盘上是否实际存在整体网格为准。
		if _, statErr := os.Stat(filepath.Join(dir, engine.SplitAssemblyFileName)); statErr == nil {
			job.HasAssembly = true
		} else {
			job.HasAssembly = false
		}
		m.jobs[job.ID] = &job
		m.order = append(m.order, job.ID)
	}
}

// normalizePersistedParts 确保从磁盘恢复的零件列表不为 nil（空列表也要序列化为 [] 而不是 null）。
func normalizePersistedParts(parts []engine.SplitPartInfo) []engine.SplitPartInfo {
	if parts == nil {
		return []engine.SplitPartInfo{}
	}
	return parts
}

// Shutdown 停止后台清理协程并终止正在运行的拆分进程。
func (m *SplitManager) Shutdown() {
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

// cloneJobLocked 返回可在锁外安全序列化的任务副本。
func cloneJobLocked(job *SplitJob) *SplitJob {
	if job == nil {
		return nil
	}
	cp := *job
	if job.Progress != nil {
		p := *job.Progress
		cp.Progress = &p
	}
	cp.Parts = append([]engine.SplitPartInfo{}, job.Parts...)
	cp.Warnings = append([]string(nil), job.Warnings...)
	if job.FinishedAt != nil {
		t := *job.FinishedAt
		cp.FinishedAt = &t
	}
	if job.Error != nil {
		e := *job.Error
		cp.Error = &e
	}
	return &cp
}

// Create 为一个已上传文件创建拆分任务并入队。
// 校验：格式在 STEP / 3MF / OBJ / STL 内，文件 ≤ 150 MB，且暂存文件仍存在。
func (m *SplitManager) Create(rec *FileRecord) (*SplitJob, error) {
	if rec == nil {
		return nil, engine.NewError("E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已被清理或页面已刷新。", 410, "请重新上传文件。")
	}
	if !splitAllowedFormats[rec.FormatKey] {
		return nil, engine.NewError("E_SPLIT_UNSUPPORTED",
			fmt.Sprintf("装配体拆分暂不支持 %s 格式。", rec.FormatLabel), 415,
			"请上传 STEP / STP、3MF、OBJ 或 STL 文件。")
	}
	if rec.Size > config.SplitMaxFileBytes {
		return nil, engine.NewError("E_SPLIT_TOO_LARGE",
			fmt.Sprintf("文件大小超过拆分上限 %d MB，无法拆分。", config.SplitMaxFileMB), 413,
			"请先在建模软件中精简模型，或先拆成多个较小的装配体再上传。")
	}
	if _, err := os.Stat(rec.InputPath); err != nil {
		return nil, engine.NewError("E_FILE_NOT_FOUND", "上传的源文件已不存在，请重新上传。", 410, "")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupExpiredLocked(now.UnixMilli())
	id := newID()
	dir := filepath.Join(m.splitsDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, engine.NewError("E_SPLIT_OUTPUT", "无法创建拆分输出目录，请检查磁盘空间与权限。", 500, "")
	}
	p := 0
	job := &SplitJob{
		ID: id, FileID: rec.ID, SourceName: rec.Name, FormatKey: rec.FormatKey, FormatLabel: rec.FormatLabel,
		Size: rec.Size, Status: "queued", Progress: &p, Phase: "queued", Stage: "等待拆分",
		Parts: []engine.SplitPartInfo{}, CreatedAt: now.UnixMilli(),
		inputPath: rec.InputPath, dir: dir,
	}
	m.jobs[id] = job
	m.order = append(m.order, id)
	m.queue = append(m.queue, id)
	m.pumpLocked()
	return cloneJobLocked(job), nil
}

// GetJob 返回任务的当前快照；不存在返回 nil。
func (m *SplitManager) GetJob(id string) *SplitJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneJobLocked(m.jobs[id])
}

// Cancel 取消排队中或正在执行的拆分任务；对已结束任务幂等返回当前状态。
func (m *SplitManager) Cancel(id string) (*SplitJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return nil, engine.NewError("E_SPLIT_NOT_FOUND", "找不到该拆分记录，可能已被清理。", 404, "")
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
	case "splitting":
		job.Status = "cancelled"
		job.Phase = "cancelled"
		job.Stage = "正在取消…"
		if m.active == job && m.cancel != nil {
			m.cancel()
		}
	}
	return cloneJobLocked(job), nil
}

func (m *SplitManager) removeFromQueueLocked(id string) {
	next := m.queue[:0]
	for _, qid := range m.queue {
		if qid != id {
			next = append(next, qid)
		}
	}
	m.queue = next
}

// pumpLocked 启动队首任务（单并发）。
func (m *SplitManager) pumpLocked() {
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
		job.Status = "splitting"
		p := 0
		job.Progress = &p
		job.Phase = "starting"
		job.Stage = "正在启动拆分进程"
		ctx, cancel := context.WithTimeout(context.Background(), splitTimeout)
		m.active = job
		m.cancel = cancel
		wjob := engine.WorkerJob{
			InputPath: job.inputPath, Name: job.SourceName, FormatKey: job.FormatKey,
			Operation: "split", OutputDir: job.dir, MaxTriangles: config.MaxSTLTriangles,
		}
		go m.execute(ctx, cancel, job, wjob)
		return
	}
}

// splitWorkerResult 是拆分 worker 最终一行的结果体。
type splitWorkerResult struct {
	OK    bool
	Data  engine.SplitRunData
	Error *engine.ConversionError
}

// execute 在子进程中运行拆分任务，逐行读取进度与最终结果。
func (m *SplitManager) execute(ctx context.Context, cancel context.CancelFunc, job *SplitJob, wjob engine.WorkerJob) {
	defer cancel()
	payload, err := json.Marshal(wjob)
	if err != nil {
		m.failJob(job, engine.NewError("E_SPLIT_FAILED", "无法构造拆分任务。", 500, ""))
		return
	}
	cmd := exec.CommandContext(ctx, m.exePath, "--worker")
	cmd.Dir = m.dataDir
	cmd.Stderr = nil // 内核调试输出含本地路径，按隐私策略丢弃
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.failJob(job, engine.NewError("E_SPLIT_FAILED", "无法启动拆分引擎。", 500, "请重试。"))
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.failJob(job, engine.NewError("E_SPLIT_FAILED", "无法读取拆分引擎输出。", 500, "请重试。"))
		return
	}
	if err := cmd.Start(); err != nil {
		m.failJob(job, engine.NewError("E_SPLIT_FAILED", "无法启动拆分引擎。", 500, "请确认程序文件完整后重试。"))
		return
	}
	_, _ = stdin.Write(append(payload, '\n'))
	_ = stdin.Close()

	var final *splitWorkerResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var envelope struct {
			Type     string          `json:"type"`
			Progress *int            `json:"progress"`
			Phase    string          `json:"phase"`
			Stage    string          `json:"stage"`
			OK       bool            `json:"ok"`
			Data     json.RawMessage `json:"data"`
			Error    *engine.ConversionError `json:"error"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			continue
		}
		switch envelope.Type {
		case "progress":
			m.mu.Lock()
			if job.Status == "splitting" {
				job.Progress = clampProgress(envelope.Progress)
				job.Phase = envelope.Phase
				job.Stage = envelope.Stage
			}
			m.mu.Unlock()
		case "result":
			res := &splitWorkerResult{OK: envelope.OK, Error: envelope.Error}
			if envelope.OK && len(envelope.Data) > 0 {
				if err := json.Unmarshal(envelope.Data, &res.Data); err != nil {
					res.OK = false
					res.Error = &engine.ConversionError{Code: "E_SPLIT_FAILED", Message: "拆分引擎返回了无法识别的结果。", Status: 500}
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
		// 取消：清理半成品并保留取消记录（不持久化）。
		_ = os.RemoveAll(job.dir)
		now := time.Now().UnixMilli()
		job.FinishedAt = &now
		job.Stage = "已取消"
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if ctx.Err() == context.DeadlineExceeded {
		m.finishWithErrorLocked(job, engine.NewError("E_SPLIT_TIMEOUT", "拆分超时，已终止本地拆分进程。", 504,
			"请先在建模软件中精简模型或拆成更小的装配体后重试。"))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if final == nil {
		m.finishWithErrorLocked(job, engine.NewError("E_SPLIT_CRASHED", "拆分进程意外退出，未能完成拆分。", 500,
			"请重试；若文件较大，可先在建模软件中简化模型后重新上传。"))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if !final.OK || final.Error != nil {
		ce := final.Error
		if ce == nil {
			ce = &engine.ConversionError{Code: "E_SPLIT_FAILED", Message: "拆分失败。", Status: 500}
		}
		m.finishWithErrorLocked(job, ce)
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	data := final.Data
	if len(data.Parts) == 0 {
		m.finishWithErrorLocked(job, engine.NewError("E_SPLIT_EMPTY", "模型中没有可拆分的零件。", 400, ""))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	p := 100
	now := time.Now().UnixMilli()
	job.Status = "done"
	job.Progress = &p
	job.Phase = "done"
	job.Parts = data.Parts
	job.Warnings = data.Warnings
	job.SplitMode = data.SplitMode
	job.OutputLabel = data.OutputLabel
	job.TotalTriangles = data.TotalTriangles
	if data.HasAssembly {
		if _, statErr := os.Stat(filepath.Join(job.dir, engine.SplitAssemblyFileName)); statErr == nil {
			job.HasAssembly = true
		} else {
			job.HasAssembly = false
		}
	} else {
		job.HasAssembly = false
	}
	job.Stage = fmt.Sprintf("拆分完成，共 %d 个零件", len(data.Parts))
	job.FinishedAt = &now
	job.Error = nil
	m.persistLocked(job)
	m.pumpLocked()
	m.mu.Unlock()
}

// failJob 处理启动阶段就失败的情况（尚未进入扫描循环）。
func (m *SplitManager) failJob(job *SplitJob, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == job {
		m.active = nil
	}
	m.finishWithErrorLocked(job, err)
	m.pumpLocked()
}

// finishWithErrorLocked 把任务置为失败并清理半成品目录（调用方须持锁）。
func (m *SplitManager) finishWithErrorLocked(job *SplitJob, err error) {
	pe := engine.ToPublicError(err)
	job.Status = "error"
	job.Phase = "error"
	job.Stage = "拆分失败"
	job.Error = &JobError{Code: pe.Code, Message: pe.Message, Hint: pe.Hint}
	job.Parts = []engine.SplitPartInfo{}
	now := time.Now().UnixMilli()
	job.FinishedAt = &now
	_ = os.RemoveAll(job.dir)
}

// persistLocked 把已完成任务元数据写盘（原子写），供服务重启后仍能下载/预览零件。
func (m *SplitManager) persistLocked(job *SplitJob) {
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

// cleanupExpiredLocked 删除超过保留期的拆分任务及产物目录（调用方须持锁）。
func (m *SplitManager) cleanupExpiredLocked(nowMs int64) {
	cutoff := nowMs - m.retentionMs.Milliseconds()
	for id, job := range m.jobs {
		if job.Status == "splitting" || job.Status == "queued" || job.Status == "cancelled" {
			continue
		}
		if job.FinishedAt != nil && *job.FinishedAt < cutoff {
			_ = os.RemoveAll(job.dir)
			delete(m.jobs, id)
			m.order = removeString(m.order, id)
		}
	}
	// 清理磁盘上的孤儿目录（例如上次进程异常退出留下的未完成任务目录）。
	entries, err := os.ReadDir(m.splitsDir)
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
			_ = os.RemoveAll(filepath.Join(m.splitsDir, id))
		}
	}
}

func removeString(list []string, target string) []string {
	out := list[:0]
	for _, v := range list {
		if v != target {
			out = append(out, v)
		}
	}
	return out
}

func clampProgress(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return &v
}

// Clear 取消全部任务并删除所有拆分产物（一键彻底清除时调用）。
func (m *SplitManager) Clear() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.queue = nil
	m.jobs = make(map[string]*SplitJob)
	m.order = nil
	m.mu.Unlock()
	_ = os.RemoveAll(m.splitsDir)
	_ = os.MkdirAll(m.splitsDir, 0o755)
}

// ResolvePart 查找任务内某个零件的磁盘路径与描述，并校验 ID 安全性。
func (m *SplitManager) ResolvePart(jobID, partID string) (*SplitJob, *engine.SplitPartInfo, string, error) {
	job := m.GetJob(jobID)
	if job == nil {
		return nil, nil, "", engine.NewError("E_SPLIT_NOT_FOUND", "找不到该拆分记录，可能已被清理。", 404, "")
	}
	if !isSafePartID(partID) {
		return nil, nil, "", engine.NewError("E_SPLIT_NOT_FOUND", "找不到该零件文件。", 404, "")
	}
	for i := range job.Parts {
		if job.Parts[i].ID == partID {
			part := job.Parts[i]
			path := filepath.Join(m.splitsDir, job.ID, part.ID+"."+part.Ext)
			return job, &part, path, nil
		}
	}
	return nil, nil, "", engine.NewError("E_SPLIT_NOT_FOUND", "找不到该零件文件。", 404, "")
}

// isSafePartID 只允许引擎生成的 p + 数字形式（如 p0001），杜绝路径穿越。
func isSafePartID(id string) bool {
	if len(id) < 2 || len(id) > 16 || id[0] != 'p' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
}

/* ------------------------------ HTTP 处理 ------------------------------ */

// handleSplitCreate 处理 POST /api/split：{ "fileId": "..." } → 202 + 任务快照。
func (a *App) handleSplitCreate(w http.ResponseWriter, r *http.Request) {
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
	job, err := a.Split.Create(rec)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true, "split": job})
}

// handleSplitGet 处理 GET /api/split/{id}：轮询拆分进度与零件列表。
func (a *App) handleSplitGet(w http.ResponseWriter, r *http.Request) {
	job := a.Split.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_SPLIT_NOT_FOUND", "找不到该拆分记录，可能已被清理。", "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "split": job})
}

// handleSplitCancel 处理 POST /api/split/{id}/cancel。
func (a *App) handleSplitCancel(w http.ResponseWriter, r *http.Request) {
	job, err := a.Split.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "split": job})
}

// handleSplitDownload 下载单个零件文件。
func (a *App) handleSplitDownload(w http.ResponseWriter, r *http.Request) {
	_, part, path, err := a.Split.ResolvePart(r.PathValue("id"), r.PathValue("partId"))
	if err != nil {
		writeError(w, err)
		return
	}
	if _, statErr := os.Stat(path); statErr != nil {
		writeErrCode(w, 410, "E_SPLIT_EXPIRED", "该零件文件已被清理，请重新拆分。", "")
		return
	}
	downloadName := part.FileName
	if downloadName == "" {
		downloadName = part.ID + "." + part.Ext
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

// handleSplitAssembly 返回拆分的整体联动网格（OSBPART1：全部零件按顺序排列的三角面）。
// 文件是增强项：旧任务、超限任务或写盘失败时不存在，返回 410 + E_SPLIT_NO_ASSEMBLY。
func (a *App) handleSplitAssembly(w http.ResponseWriter, r *http.Request) {
	job := a.Split.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_SPLIT_NOT_FOUND", "找不到该拆分记录，可能已被清理。", "")
		return
	}
	if job.Status != "done" {
		writeErrCode(w, 409, "E_SPLIT_NOT_READY", "拆分尚未完成，无法加载整体装配体网格。", "")
		return
	}
	path := filepath.Join(a.Split.SplitsDir(), job.ID, engine.SplitAssemblyFileName)
	if _, err := os.Stat(path); err != nil {
		writeErrCode(w, 410, "E_SPLIT_NO_ASSEMBLY", "该拆分没有整体联动预览网格（可能是旧记录或三角面超过上限），请使用逐件预览。", "")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

// handleSplitPartPreview 逐件预览：STL 零件直接返回；STEP 零件用独立 --preview 子进程按需三角化为 STL。
func (a *App) handleSplitPartPreview(w http.ResponseWriter, r *http.Request) {
	job, part, path, err := a.Split.ResolvePart(r.PathValue("id"), r.PathValue("partId"))
	if err != nil {
		writeError(w, err)
		return
	}
	if job.Status != "done" {
		writeErrCode(w, 409, "E_SPLIT_NOT_READY", "拆分尚未完成，无法预览该零件。", "")
		return
	}
	if _, statErr := os.Stat(path); statErr != nil {
		writeErrCode(w, 410, "E_SPLIT_EXPIRED", "该零件文件已被清理，请重新拆分。", "")
		return
	}
	if part.Ext == "stl" {
		h := w.Header()
		h.Set("Content-Type", "model/stl")
		h.Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
		return
	}

	// STEP 零件：复用 --preview 子进程直接三角化（直读 STEP → 并行网格化 → 二进制 STL）。
	outPath := filepath.Join(a.Manager.TmpDir(), fmt.Sprintf("splitprev_%s_%s_%d.stl", newID(), part.ID, time.Now().UnixNano()))
	defer func() { _ = os.Remove(outPath) }()
	pjob := engine.PreviewJob{InputPath: path, OutputPath: outPath, FormatKey: "STEP", Ext: "stp"}
	payload, err := json.Marshal(pjob)
	if err != nil {
		writeErrCode(w, 500, "E_INTERNAL", "无法构造预览任务。", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(config.ConvertTimeoutMs)*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.Manager.exePath, "--preview")
	cmd.Dir = filepath.Dir(a.Manager.UploadsDir())
	cmd.Stderr = nil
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
	_ = cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		writeErrCode(w, 504, "E_TIMEOUT", "生成零件预览超时，已终止本地解码进程。", "可先下载零件后再查看。")
		return
	}
	if len(line) == 0 {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "本地预览引擎意外退出，未能生成预览。", "请重试，或先下载零件后再查看。")
		return
	}
	var msg engine.PreviewMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "本地预览引擎返回了无效结果。", "请重试。")
		return
	}
	if msg.Error != nil {
		writeError(w, msg.Error)
		return
	}
	if msg.Data == nil || msg.Data.Kind != "stl" {
		writeErrCode(w, 500, "E_PREVIEW_FAILED", "本地预览引擎未能生成三维预览。", "请重试，或先下载零件后再查看。")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "model/stl")
	h.Set("X-Preview-Kind", "stl")
	if msg.Data.Triangles > 0 {
		h.Set("X-Preview-Triangles", fmt.Sprintf("%d", msg.Data.Triangles))
	}
	h.Set("Cache-Control", "no-store")
	http.ServeFile(w, r, outPath)
}

package server

// printrisk.go 实现「打印风险分析」服务端子系统：
//   - PrintRiskManager：分析任务队列（单并发）、结果持久化（risks/<id>/meta.json + riskmesh.bin）、
//     保留期清理、最近记录列表；
//   - HTTP 接口：创建分析、查询进度与结果、最近记录、取消、风险着色网格、一键生成 HTML 报告。
//
// 分析本身在独立子进程（本二进制 --worker，Operation=print-risk）内完成，主服务只负责调度与产物保管，
// 与格式转换、装配体拆分采用相同的进程隔离约定。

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

// printRiskTimeout 是单个打印风险分析任务的硬超时；100 MB 网格射线检测可能较久，给 20 分钟。
const printRiskTimeout = 20 * time.Minute

// printRiskAllowedFormats 是按需求开放的打印风险分析输入格式。
var printRiskAllowedFormats = map[string]bool{"STEP": true, "STL": true, "3MF": true, "OBJ": true}

// PrintRiskJob 是一次打印风险分析任务的完整状态（同时持久化到 risks/<id>/meta.json）。
type PrintRiskJob struct {
	ID          string                  `json:"id"`
	FileID      string                  `json:"fileId"`
	SourceName  string                  `json:"sourceName"`
	FormatKey   string                  `json:"formatKey"`
	FormatLabel string                  `json:"formatLabel"`
	Size        int64                   `json:"size"`
	Status      string                  `json:"status"` // queued | analyzing | done | error | cancelled
	Progress    *int                    `json:"progress"`
	Phase       string                  `json:"phase"`
	Stage       string                  `json:"stage"`
	Result      *engine.PrintRiskResult `json:"result,omitempty"`
	Error       *JobError               `json:"error,omitempty"`
	CreatedAt   int64                   `json:"createdAt"`
	FinishedAt  *int64                  `json:"finishedAt,omitempty"`

	inputPath string `json:"-"`
	dir       string `json:"-"`
}

// PrintRiskListItem 是「最近分析记录」列表项（不包含大体积的 regions/bins 明细）。
type PrintRiskListItem struct {
	ID             string `json:"id"`
	SourceName     string `json:"sourceName"`
	FormatLabel    string `json:"formatLabel"`
	Size           int64  `json:"size"`
	Status         string `json:"status"`
	ThinWallCount  int    `json:"thinWallCount"`
	HighFaces      int    `json:"highFaces"`
	MediumFaces    int    `json:"mediumFaces"`
	LowFaces       int    `json:"lowFaces"`
	MinThicknessMM float64 `json:"minThicknessMM"`
	CreatedAt      int64  `json:"createdAt"`
	FinishedAt     *int64 `json:"finishedAt,omitempty"`
}

// PrintRiskManager 管理打印风险分析任务队列与产物。
type PrintRiskManager struct {
	mu          sync.Mutex
	dataDir     string
	risksDir    string
	exePath     string
	retentionMs time.Duration

	jobs    map[string]*PrintRiskJob
	order   []string
	queue   []string
	active  *PrintRiskJob
	cancel  context.CancelFunc
	stopCh  chan struct{}
	stopped bool
}

// NewPrintRiskManager 创建管理器：恢复磁盘上未过期的已完成结果，清理残留，并启动保留期清理。
func NewPrintRiskManager(dataDir string) (*PrintRiskManager, error) {
	risksDir := filepath.Join(dataDir, "risks")
	if err := os.MkdirAll(risksDir, 0o755); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if override := strings.TrimSpace(os.Getenv("CX_WORKER_BIN")); override != "" {
		exe = override
	}
	m := &PrintRiskManager{
		dataDir: dataDir, risksDir: risksDir, exePath: exe,
		retentionMs: time.Duration(config.RetentionHours * float64(time.Hour)),
		jobs:        make(map[string]*PrintRiskJob),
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

// RisksDir 返回风险分析根目录（测试 / 清理用）。
func (m *PrintRiskManager) RisksDir() string { return m.risksDir }

func (m *PrintRiskManager) loadExisting() {
	entries, err := os.ReadDir(m.risksDir)
	if err != nil {
		return
	}
	cutoff := time.Now().UnixMilli() - m.retentionMs.Milliseconds()
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(m.risksDir, ent.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
		if err != nil {
			_ = os.RemoveAll(dir)
			continue
		}
		var job PrintRiskJob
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
func (m *PrintRiskManager) Shutdown() {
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

func clonePrintRiskJobLocked(job *PrintRiskJob) *PrintRiskJob {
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
		// 用非 nil 的空切片承接拷贝：append([]T(nil), 空...) 会得到 nil，
		// 序列化后变成 JSON null，而前端按数组渲染（regions.length）会直接报错。
		r.Bins = append([]engine.PrintRiskBin{}, job.Result.Bins...)
		r.Regions = append([]engine.PrintRiskRegion{}, job.Result.Regions...)
		r.Warnings = append([]string{}, job.Result.Warnings...)
		cp.Result = &r
	}
	return &cp
}

// Create 为已上传文件创建打印风险分析任务并入队。
func (m *PrintRiskManager) Create(rec *FileRecord) (*PrintRiskJob, error) {
	if rec == nil {
		return nil, engine.NewError("E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已被清理或页面已刷新。", 410, "请重新上传文件。")
	}
	if !printRiskAllowedFormats[rec.FormatKey] {
		return nil, engine.NewError("E_PRINT_RISK_UNSUPPORTED",
			fmt.Sprintf("打印风险分析暂不支持 %s 格式。", rec.FormatLabel), 415,
			"请上传 STEP / STP、STL、3MF 或 OBJ 文件。")
	}
	if rec.Size > config.PrintRiskMaxFileBytes {
		return nil, engine.NewError("E_PRINT_RISK_TOO_LARGE",
			fmt.Sprintf("文件大小超过分析上限 %d MB，无法进行打印风险分析。", config.PrintRiskMaxFileMB), 413,
			"请先在建模软件中精简模型或拆成更小的模型后再上传。")
	}
	if _, err := os.Stat(rec.InputPath); err != nil {
		return nil, engine.NewError("E_FILE_NOT_FOUND", "上传的源文件已不存在，请重新上传。", 410, "")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupExpiredLocked(now.UnixMilli())
	id := newID()
	dir := filepath.Join(m.risksDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, engine.NewError("E_PRINT_RISK_OUTPUT", "无法创建分析输出目录，请检查磁盘空间与权限。", 500, "")
	}
	p := 0
	job := &PrintRiskJob{
		ID: id, FileID: rec.ID, SourceName: rec.Name, FormatKey: rec.FormatKey, FormatLabel: rec.FormatLabel,
		Size: rec.Size, Status: "queued", Progress: &p, Phase: "queued", Stage: "等待分析",
		CreatedAt: now.UnixMilli(), inputPath: rec.InputPath, dir: dir,
	}
	m.jobs[id] = job
	m.order = append(m.order, id)
	m.queue = append(m.queue, id)
	m.pumpLocked()
	return clonePrintRiskJobLocked(job), nil
}

// GetJob 返回任务当前状态快照。
func (m *PrintRiskManager) GetJob(id string) *PrintRiskJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	return clonePrintRiskJobLocked(m.jobs[id])
}

// ListJobs 返回最近的任务列表（按创建时间倒序，最多 30 条，不含大体积明细）。
func (m *PrintRiskManager) ListJobs() []PrintRiskListItem {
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
	out := make([]PrintRiskListItem, 0, len(ids))
	for _, id := range ids {
		job := m.jobs[id]
		if job == nil {
			continue
		}
		if job.Status == "queued" || job.Status == "analyzing" || job.Status == "cancelled" {
			continue
		}
		item := PrintRiskListItem{
			ID: job.ID, SourceName: job.SourceName, FormatLabel: job.FormatLabel, Size: job.Size,
			Status: job.Status, CreatedAt: job.CreatedAt, FinishedAt: job.FinishedAt,
		}
		if job.Result != nil {
			item.ThinWallCount = job.Result.Summary.ThinWallCount
			item.HighFaces = job.Result.Summary.HighFaces
			item.MediumFaces = job.Result.Summary.MediumFaces
			item.LowFaces = job.Result.Summary.LowFaces
			item.MinThicknessMM = job.Result.Summary.MinThicknessMM
		}
		out = append(out, item)
		if len(out) >= 30 {
			break
		}
	}
	return out
}

// Cancel 取消排队或执行中的任务。
func (m *PrintRiskManager) Cancel(id string) (*PrintRiskJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return nil, engine.NewError("E_PRINT_RISK_NOT_FOUND", "找不到该分析记录，可能已被清理。", 404, "")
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
	return clonePrintRiskJobLocked(job), nil
}

func (m *PrintRiskManager) removeFromQueueLocked(id string) {
	next := m.queue[:0]
	for _, qid := range m.queue {
		if qid != id {
			next = append(next, qid)
		}
	}
	m.queue = next
}

func (m *PrintRiskManager) pumpLocked() {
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
		ctx, cancel := context.WithTimeout(context.Background(), printRiskTimeout)
		m.active = job
		m.cancel = cancel
		wjob := engine.WorkerJob{
			InputPath: job.inputPath, Name: job.SourceName, FormatKey: job.FormatKey,
			Operation: "print-risk", OutputDir: job.dir, MaxTriangles: config.MaxSTLTriangles,
		}
		go m.execute(ctx, cancel, job, wjob)
		return
	}
}

// execute 在子进程中运行风险分析并逐行读取进度与最终结果。
func (m *PrintRiskManager) execute(ctx context.Context, cancel context.CancelFunc, job *PrintRiskJob, wjob engine.WorkerJob) {
	defer cancel()
	payload, err := json.Marshal(wjob)
	if err != nil {
		m.failJob(job, engine.NewError("E_PRINT_RISK_FAILED", "无法构造分析任务。", 500, ""))
		return
	}
	cmd := exec.CommandContext(ctx, m.exePath, "--worker")
	cmd.Dir = m.dataDir
	cmd.Stderr = nil
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.failJob(job, engine.NewError("E_PRINT_RISK_FAILED", "无法启动分析引擎。", 500, "请重试。"))
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.failJob(job, engine.NewError("E_PRINT_RISK_FAILED", "无法读取分析引擎输出。", 500, "请重试。"))
		return
	}
	if err := cmd.Start(); err != nil {
		m.failJob(job, engine.NewError("E_PRINT_RISK_FAILED", "无法启动分析引擎。", 500, "请确认程序文件完整后重试。"))
		return
	}
	_, _ = stdin.Write(append(payload, '\n'))
	_ = stdin.Close()

	var final *struct {
		OK    bool
		Data  engine.PrintRiskResult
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
				Data  engine.PrintRiskResult
				Error *engine.ConversionError
			}{OK: envelope.OK, Error: envelope.Error}
			if envelope.OK && len(envelope.Data) > 0 {
				if err := json.Unmarshal(envelope.Data, &res.Data); err != nil {
					res.OK = false
					res.Error = &engine.ConversionError{Code: "E_PRINT_RISK_FAILED", Message: "分析引擎返回了无法识别的结果。", Status: 500}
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
		m.finishWithErrorLocked(job, engine.NewError("E_PRINT_RISK_TIMEOUT", "打印风险分析超时，已终止本地分析进程。", 504,
			"请先在建模软件中简化模型或减少曲面细分后重试。"))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if final == nil {
		m.finishWithErrorLocked(job, engine.NewError("E_PRINT_RISK_CRASHED", "分析进程意外退出，未能完成分析。", 500,
			"请重试；若文件较大，可先在建模软件中简化模型后重新上传。"))
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	if !final.OK || final.Error != nil {
		ce := final.Error
		if ce == nil {
			ce = &engine.ConversionError{Code: "E_PRINT_RISK_FAILED", Message: "打印风险分析失败。", Status: 500}
		}
		m.finishWithErrorLocked(job, ce)
		m.pumpLocked()
		m.mu.Unlock()
		return
	}
	data := final.Data
	if data.Summary.Faces <= 0 {
		m.finishWithErrorLocked(job, engine.NewError("E_PRINT_RISK_EMPTY", "模型中没有可分析的面片。", 400, ""))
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
	if data.Summary.ThinWallCount > 0 {
		job.Stage = fmt.Sprintf("分析完成：检测到 %d 处薄壁区域", data.Summary.ThinWallCount)
	} else {
		job.Stage = "分析完成：未检测到薄壁风险"
	}
	job.FinishedAt = &now
	job.Error = nil
	m.persistLocked(job)
	m.pumpLocked()
	m.mu.Unlock()
}

func (m *PrintRiskManager) failJob(job *PrintRiskJob, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == job {
		m.active = nil
	}
	m.finishWithErrorLocked(job, err)
	m.pumpLocked()
}

func (m *PrintRiskManager) finishWithErrorLocked(job *PrintRiskJob, err error) {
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

func (m *PrintRiskManager) persistLocked(job *PrintRiskJob) {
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

func (m *PrintRiskManager) cleanupExpiredLocked(nowMs int64) {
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
	entries, err := os.ReadDir(m.risksDir)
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
			_ = os.RemoveAll(filepath.Join(m.risksDir, id))
		}
	}
}

// Clear 取消全部任务并删除所有分析产物（一键彻底清除时调用）。
func (m *PrintRiskManager) Clear() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.queue = nil
	m.jobs = make(map[string]*PrintRiskJob)
	m.order = nil
	m.mu.Unlock()
	_ = os.RemoveAll(m.risksDir)
	_ = os.MkdirAll(m.risksDir, 0o755)
}

// ResolveMesh 返回任务的风险着色网格文件路径（任务必须已完成且产物仍在保留期内）。
func (m *PrintRiskManager) ResolveMesh(id string) (*PrintRiskJob, string, error) {
	job := m.GetJob(id)
	if job == nil {
		return nil, "", engine.NewError("E_PRINT_RISK_NOT_FOUND", "找不到该分析记录，可能已被清理。", 404, "")
	}
	if job.Status != "done" || job.Result == nil {
		return job, "", engine.NewError("E_PRINT_RISK_NOT_READY", "分析尚未完成，暂时无法获取风险着色网格。", 409, "")
	}
	path := filepath.Join(m.risksDir, job.ID, "riskmesh.bin")
	if _, err := os.Stat(path); err != nil {
		return job, "", engine.NewError("E_PRINT_RISK_EXPIRED", "该分析结果已被清理，请重新上传文件分析。", 410, "")
	}
	return job, path, nil
}

// UpdateThinWall 按用户保存的「薄壁区间设置」重算薄壁检测结果并写回任务结果。
// 依托分析时保存的 thinwall.bin 紧凑快照，无需重新读取源文件或重跑射线检测。
func (m *PrintRiskManager) UpdateThinWall(id string, settings engine.PrintRiskThinWallSettings) (*engine.PrintRiskThinWallResult, error) {
	settings, err := engine.ValidatePrintRiskThinWallSettings(settings)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return nil, engine.NewError("E_PRINT_RISK_NOT_FOUND", "找不到该分析记录，可能已被清理。", 404, "")
	}
	if job.Status != "done" || job.Result == nil {
		return nil, engine.NewError("E_PRINT_RISK_NOT_READY", "分析尚未完成，暂时无法更新薄壁区间设置。", 409, "")
	}
	adj, err := engine.ReadThinWallSnapshot(filepath.Join(m.risksDir, id, "thinwall.bin"))
	if err != nil {
		return nil, engine.NewError("E_PRINT_RISK_EXPIRED", "该分析的薄壁重算数据已不可用，请重新上传文件分析。", 410, "")
	}
	res := engine.ComputeThinWallResult(adj, settings)
	job.Result.ThinWall = res
	m.persistLocked(job)
	return res, nil
}

/* ------------------------------ HTTP 处理 ------------------------------ */

func (a *App) handlePrintRiskCreate(w http.ResponseWriter, r *http.Request) {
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
	job, err := a.PrintRisk.Create(rec)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true, "risk": job})
}

func (a *App) handlePrintRiskGet(w http.ResponseWriter, r *http.Request) {
	job := a.PrintRisk.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_PRINT_RISK_NOT_FOUND", "找不到该分析记录，可能已被清理。", "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "risk": job})
}

func (a *App) handlePrintRiskList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"ok": true, "jobs": a.PrintRisk.ListJobs()})
}

func (a *App) handlePrintRiskCancel(w http.ResponseWriter, r *http.Request) {
	job, err := a.PrintRisk.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "risk": job})
}

func (a *App) handlePrintRiskMesh(w http.ResponseWriter, r *http.Request) {
	_, path, err := a.PrintRisk.ResolveMesh(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Risk-Mesh", "OSBRISK1")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

// handlePrintRiskThinWallSettings 保存「薄壁区间设置」，基于分析快照重算并返回薄壁检测结果。
func (a *App) handlePrintRiskThinWallSettings(w http.ResponseWriter, r *http.Request) {
	var req engine.PrintRiskThinWallSettings
	dec := json.NewDecoder(io.LimitReader(r.Body, 32*1024))
	if err := dec.Decode(&req); err != nil {
		writeErrCode(w, 400, "E_BAD_REQUEST", "薄壁区间设置格式无效。", "")
		return
	}
	res, err := a.PrintRisk.UpdateThinWall(r.PathValue("id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "thinWall": res})
}

func (a *App) handlePrintRiskReport(w http.ResponseWriter, r *http.Request) {
	job := a.PrintRisk.GetJob(r.PathValue("id"))
	if job == nil {
		writeErrCode(w, 404, "E_PRINT_RISK_NOT_FOUND", "找不到该分析记录，可能已被清理。", "")
		return
	}
	if job.Status != "done" || job.Result == nil {
		writeErrCode(w, 409, "E_PRINT_RISK_NOT_READY", "分析尚未完成，无法生成报告。", "")
		return
	}
	html, err := renderPrintRiskReport(job)
	if err != nil {
		writeErrCode(w, 500, "E_PRINT_RISK_REPORT", "生成分析报告失败。", "请重试。")
		return
	}
	name := safeDownloadName("打印风险分析报告_"+job.SourceName, "html")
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

type printRiskReportView struct {
	SourceName     string
	FormatLabel    string
	SizeText       string
	AnalyzedAt     string
	Thresholds     engine.PrintRiskThresholds
	Summary        engine.PrintRiskSummary
	ThinWall       *engine.PrintRiskThinWallResult
	Bins           []printRiskReportBin
	Regions        []engine.PrintRiskRegion
	Warnings       []string
	HighPct        float64
	MediumPct      float64
	LowPct         float64
	WatertightText string
	HasRegions     bool
}

type printRiskReportBin struct {
	Label    string
	Count    int
	WidthPct int
}

var printRiskReportTmpl = template.Must(template.New("print-risk-report").Parse(printRiskReportHTML))

func renderPrintRiskReport(job *PrintRiskJob) (string, error) {
	res := job.Result
	if res == nil {
		return "", fmt.Errorf("missing result")
	}
	sum := res.Summary
	total := sum.Faces
	if total < 1 {
		total = 1
	}
	maxBin := 1
	for _, b := range res.Bins {
		if b.Count > maxBin {
			maxBin = b.Count
		}
	}
	bins := make([]printRiskReportBin, 0, len(res.Bins))
	for _, b := range res.Bins {
		bins = append(bins, printRiskReportBin{Label: b.Label, Count: b.Count, WidthPct: int(float64(b.Count)*100/float64(maxBin) + 0.5)})
	}
	view := printRiskReportView{
		SourceName: job.SourceName, FormatLabel: job.FormatLabel, SizeText: formatBytesHuman(job.Size),
		AnalyzedAt: time.UnixMilli(job.CreatedAt).Format("2006-01-02 15:04:05"),
		Thresholds: res.Thresholds, Summary: sum, ThinWall: res.ThinWall,
		Bins: bins, Regions: res.Regions, Warnings: res.Warnings,
		HighPct:   round1(float64(sum.HighFaces) * 100 / float64(total)),
		MediumPct: round1(float64(sum.MediumFaces) * 100 / float64(total)),
		LowPct:    round1(float64(sum.LowFaces) * 100 / float64(total)),
		HasRegions: len(res.Regions) > 0,
	}
	if sum.Watertight {
		view.WatertightText = "封闭流形（可打印）"
	} else {
		view.WatertightText = fmt.Sprintf("非封闭流形（开放边 %d）", sum.OpenEdges)
	}
	var sb strings.Builder
	if err := printRiskReportTmpl.Execute(&sb, view); err != nil {
		return "", err
	}
	return sb.String(), nil
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func formatBytesHuman(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

const printRiskReportHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>打印风险分析报告 - {{.SourceName}}</title>
<style>
  :root { color-scheme: light; }
  * { box-sizing: border-box; }
  body { margin: 0; padding: 32px 20px 48px; background: #f4f6fb; color: #182233;
    font-family: "Segoe UI", "Microsoft YaHei", "PingFang SC", Arial, sans-serif; line-height: 1.6; }
  .sheet { max-width: 960px; margin: 0 auto; background: #fff; border: 1px solid #e3e8f2; border-radius: 16px;
    padding: 36px 40px; box-shadow: 0 12px 32px rgba(24, 34, 51, 0.08); }
  h1 { margin: 0 0 6px; font-size: 26px; letter-spacing: 0.01em; }
  .sub { color: #5c6a82; font-size: 13px; }
  .sub strong { color: #182233; }
  h2 { margin: 30px 0 12px; font-size: 16px; border-left: 4px solid #2f6bf0; padding-left: 10px; }
  .cards { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-top: 22px; }
  .card { border: 1px solid #e3e8f2; border-radius: 12px; padding: 14px 16px; background: #fafbff; }
  .card .label { font-size: 12px; color: #6b7890; }
  .card .value { font-size: 22px; font-weight: 700; margin-top: 4px; }
  .card .hint { font-size: 11px; color: #8390a6; margin-top: 2px; }
  .legend { display: flex; gap: 18px; flex-wrap: wrap; font-size: 12.5px; color: #3c4a61; margin: 10px 0 8px; }
  .dot { display: inline-block; width: 10px; height: 10px; border-radius: 3px; margin-right: 6px; vertical-align: -1px; }
  .low { background: #2fbf8f; } .medium { background: #f2a93b; } .high { background: #e5484d; }
  .distbar { display: flex; height: 14px; border-radius: 999px; overflow: hidden; background: #eef1f7; }
  .distbar span { display: block; height: 100%; }
  .distmeta { display: flex; justify-content: space-between; font-size: 12px; color: #5c6a82; margin-top: 6px; gap: 8px; flex-wrap: wrap; }
  table { width: 100%; border-collapse: collapse; margin-top: 10px; font-size: 12.5px; }
  th, td { border-bottom: 1px solid #edf0f6; padding: 7px 8px; text-align: left; }
  th { color: #6b7890; font-weight: 600; background: #fafbff; }
  td.num, th.num { text-align: right; font-variant-numeric: tabular-nums; }
  .bar-row { display: flex; align-items: center; gap: 8px; }
  .bar-track { flex: 1; height: 8px; background: #eef1f7; border-radius: 999px; overflow: hidden; }
  .bar-fill { height: 100%; background: linear-gradient(90deg, #2f6bf0, #6f97ff); border-radius: 999px; }
  .badge { display: inline-block; padding: 1px 8px; border-radius: 999px; font-size: 11.5px; font-weight: 600; }
  .badge.high { background: #fde8e8; color: #b42318; }
  .badge.medium { background: #fff1d9; color: #9a5b00; }
  .muted { color: #6b7890; font-size: 12px; }
  .warn-box { background: #fff8e8; border: 1px solid #f6dfae; color: #7a5514; border-radius: 10px; padding: 10px 14px; font-size: 12.5px; margin-top: 10px; }
  .empty { background: #f2fbf6; border: 1px solid #ccebd9; color: #176b46; border-radius: 10px; padding: 12px 14px; font-size: 13px; }
  .thin-flags { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; margin: 8px 0 4px; }
  .thin-flag { display: inline-flex; align-items: center; padding: 5px 12px; border-radius: 999px; font-size: 13px; font-weight: 600; }
  .thin-flag.risk { background: #fde8e8; color: #b42318; }
  .thin-flag.safe { background: #e7f8f0; color: #176b46; }
  .thin-metrics { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; margin: 12px 0 14px; }
  .thin-metric { border: 1px solid #e3e8f2; border-radius: 10px; padding: 10px 12px; background: #fafbff; }
  .thin-metric .label { font-size: 11.5px; color: #6b7890; }
  .thin-metric .value { font-size: 18px; font-weight: 700; margin-top: 2px; font-variant-numeric: tabular-nums; }
  .band-swatch { display: inline-block; width: 10px; height: 10px; border-radius: 3px; margin-right: 6px; vertical-align: -1px; }
  .foot { margin-top: 30px; padding-top: 14px; border-top: 1px dashed #dbe2ee; font-size: 11.5px; color: #8390a6; }
  @media print { body { background: #fff; padding: 0; } .sheet { border: 0; box-shadow: none; padding: 10mm; max-width: none; } }
  @media (max-width: 720px) { .sheet { padding: 22px 16px; } .cards, .thin-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
</head>
<body>
<div class="sheet">
  <h1>打印风险分析报告</h1>
  <div class="sub">
    源文件：<strong>{{.SourceName}}</strong> · {{.FormatLabel}} · {{.SizeText}} · 分析时间：{{.AnalyzedAt}}
  </div>

  <div class="cards">
    <div class="card"><div class="label">薄壁区域</div><div class="value">{{.Summary.ThinWallCount}} 处</div><div class="hint">高风险 {{.Summary.HighFaces}} 面 · 中风险 {{.Summary.MediumFaces}} 面</div></div>
    <div class="card"><div class="label">最小壁厚</div><div class="value">{{printf "%.2f" .Summary.MinThicknessMM}} mm</div><div class="hint">薄壁平均 {{printf "%.2f" .Summary.ThinAvgThicknessMM}} mm</div></div>
    <div class="card"><div class="label">网格水密性</div><div class="value" style="font-size:16px">{{.WatertightText}}</div><div class="hint">三角面 {{.Summary.Faces}} · 顶点 {{.Summary.Vertices}}</div></div>
    <div class="card"><div class="label">模型尺寸</div><div class="value" style="font-size:16px">{{printf "%.1f" (index .Summary.SizeMM 0)}} × {{printf "%.1f" (index .Summary.SizeMM 1)}} × {{printf "%.1f" (index .Summary.SizeMM 2)}} mm</div><div class="hint">体积 {{printf "%.1f" .Summary.VolumeMM3}} mm³</div></div>
  </div>

  {{if .ThinWall}}
  <h2>薄壁检测结果</h2>
  <div class="thin-flags">
    <span class="thin-flag {{if .ThinWall.HasRisk}}risk{{else}}safe{{end}}">有无风险：{{if .ThinWall.HasRisk}}有风险{{else}}无风险{{end}}</span>
    <span class="muted">Tips：高风险面片 = 薄壁；数量按连通薄壁区域数（pcs）统计</span>
  </div>
  <div class="thin-metrics">
    <div class="thin-metric"><div class="label">最大壁厚</div><div class="value">{{printf "%.2f" .ThinWall.MaxThicknessMM}} mm</div></div>
    <div class="thin-metric"><div class="label">最小壁厚</div><div class="value">{{printf "%.2f" .ThinWall.MinThicknessMM}} mm</div></div>
    <div class="thin-metric"><div class="label">薄壁区域定义</div><div class="value">面积 &gt; {{printf "%.2f" .ThinWall.Settings.AreaThresholdMM2}} mm²</div></div>
    <div class="thin-metric"><div class="label">薄壁区域数量</div><div class="value">{{.ThinWall.ThinWallCount}} pcs</div></div>
  </div>
  <table>
    <thead><tr><th>薄壁区间 (mm)</th><th>风险等级</th><th class="num">数量 (pcs)</th></tr></thead>
    <tbody>
      {{range .ThinWall.Settings.Bands}}
      <tr>
        <td><i class="band-swatch" style="background: {{.Color}}"></i>{{.Label}}</td>
        <td>{{if eq .Key "high"}}高风险{{else if eq .Key "medium"}}中风险{{else}}低风险{{end}}</td>
        <td class="num">{{index $.ThinWall.BandCounts .Key}} pcs</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{end}}

  <h2>风险色谱与面片占比</h2>
  <div class="legend">
    <span><i class="dot low"></i>低风险：壁厚 ≥ {{printf "%.1f" .Thresholds.MediumMM}} mm（{{.Summary.LowFaces}} 面，{{.LowPct}}%）</span>
    <span><i class="dot medium"></i>中风险：{{printf "%.1f" .Thresholds.HighMM}}–{{printf "%.1f" .Thresholds.MediumMM}} mm 或未测到壁厚（{{.Summary.MediumFaces}} 面，{{.MediumPct}}%）</span>
    <span><i class="dot high"></i>高风险：&lt; {{printf "%.1f" .Thresholds.HighMM}} mm（{{.Summary.HighFaces}} 面，{{.HighPct}}%）</span>
  </div>
  <div class="distbar">
    <span class="high" style="width: {{.HighPct}}%"></span><span class="medium" style="width: {{.MediumPct}}%"></span><span class="low" style="width: {{.LowPct}}%"></span>
  </div>
  <div class="distmeta">
    <span>已成功测厚 {{.Summary.MeasuredFaces}} 面 · 未测到 {{.Summary.UnmeasuredFaces}} 面</span>
    <span>平均壁厚 {{printf "%.2f" .Summary.AvgThicknessMM}} mm · 中位数 {{printf "%.2f" .Summary.MedianThicknessMM}} mm · 最大 {{printf "%.2f" .Summary.MaxThicknessMM}} mm</span>
  </div>
  {{if .Warnings}}
  <div class="warn-box">
    {{range .Warnings}}<div>· {{.}}</div>{{end}}
  </div>
  {{end}}

  <h2>壁厚分布直方图</h2>
  <table>
    <thead><tr><th>壁厚区间</th><th class="num">面片数</th><th>占比</th></tr></thead>
    <tbody>
      {{range .Bins}}
      <tr>
        <td>{{.Label}}</td><td class="num">{{.Count}}</td>
        <td><div class="bar-row"><div class="bar-track"><div class="bar-fill" style="width: {{.WidthPct}}%"></div></div></div></td>
      </tr>
      {{end}}
    </tbody>
  </table>

  <h2>薄壁区域明细</h2>
  {{if .HasRegions}}
  <table>
    <thead><tr><th>#</th><th>风险等级</th><th class="num">面片数</th><th class="num">最小壁厚 (mm)</th><th class="num">平均壁厚 (mm)</th><th class="num">最大壁厚 (mm)</th><th class="num">面积 (mm²)</th><th>中心位置 (mm)</th></tr></thead>
    <tbody>
      {{range .Regions}}
      <tr>
        <td>{{.ID}}</td>
        <td>{{if eq .Risk "high"}}<span class="badge high">高风险</span>{{else}}<span class="badge medium">中风险</span>{{end}}</td>
        <td class="num">{{.Faces}}</td>
        <td class="num">{{printf "%.3f" .MinMM}}</td>
        <td class="num">{{printf "%.3f" .AvgMM}}</td>
        <td class="num">{{printf "%.3f" .MaxMM}}</td>
        <td class="num">{{printf "%.2f" .AreaMM2}}</td>
        <td>({{printf "%.1f" (index .Center 0)}}, {{printf "%.1f" (index .Center 1)}}, {{printf "%.1f" (index .Center 2)}})</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <div class="empty">未检测到薄壁区域：所有已测厚面片的壁厚均不低于 {{printf "%.1f" .Thresholds.MediumMM}} mm。</div>
  {{end}}

  <div class="foot">
    <div>判定阈值：高风险 &lt; {{printf "%.1f" .Thresholds.HighMM}} mm；中风险 {{printf "%.1f" .Thresholds.HighMM}}–{{printf "%.1f" .Thresholds.MediumMM}} mm；低风险 ≥ {{printf "%.1f" .Thresholds.MediumMM}} mm。阈值按常见 0.4 mm 喷嘴 FDM 打印经验设定，仅供参考。</div>
    <div>检测方法：对每个三角面沿法向内侧发射射线并求最近交点距离作为局部壁厚（BVH 加速）；未命中相对表面的面按中风险提示。结果受网格质量与曲面三角化精度影响，不等同于切片软件仿真，请结合打印材料与工艺综合判断。</div>
  </div>
</div>
</body>
</html>`

package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// FileRecord 是尚未转换的上传文件记录。
type FileRecord struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Ext         string `json:"ext"`
	FormatKey   string `json:"formatKey"`
	FormatLabel string `json:"formatLabel"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	InputPath   string `json:"inputPath"`
	CreatedAt   int64  `json:"createdAt"`
}

// JobError 是可展示给用户的任务错误。
type JobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Docs    string `json:"docs,omitempty"`
}

// Job 是转换任务的内部完整状态。
type Job struct {
	ID            string         `json:"id"`
	FileID        string         `json:"fileId"`
	Name          string         `json:"name"`
	Ext           string         `json:"ext"`
	FormatKey     string         `json:"formatKey"`
	FormatLabel   string         `json:"formatLabel"`
	Size          int64          `json:"size"`
	InputSha256   string         `json:"inputSha256,omitempty"`
	OutputFormat  string         `json:"outputFormat,omitempty"`
	OutputExt     string         `json:"outputExt,omitempty"`
	DownloadName  string         `json:"downloadName"`
	Status        string         `json:"status"`
	Progress      *int           `json:"progress"`
	SourceUnit    *string        `json:"sourceUnit"`
	UnitScale     float64        `json:"unitScale"`
	OutputUnit    string         `json:"outputUnit"`
	Phase         string         `json:"phase"`
	Stage         string         `json:"stage"`
	CreatedAt     int64          `json:"createdAt"`
	StartedAt     *int64         `json:"startedAt"`
	FinishedAt    *int64         `json:"finishedAt"`
	DurationMs    *int64         `json:"durationMs"`
	NeedsBridge   bool           `json:"needsBridge"`
	Result        map[string]any `json:"result"`
	Error         *JobError      `json:"error"`
	OutputFile    string         `json:"outputFile,omitempty"`
	OutputExpired bool           `json:"outputExpired"`
	InputPath     string         `json:"-"`
	TempOutput    string         `json:"-"`
}

type QueueState struct {
	ActiveID   *string `json:"activeId"`
	Queued     int     `json:"queued"`
	Converting int     `json:"converting"`
}

type DirSummary struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

type LocalDataSummary struct {
	Uploads        DirSummary `json:"uploads"`
	Outputs        DirSummary `json:"outputs"`
	Temp           DirSummary `json:"temp"`
	HistoryRecords int        `json:"historyRecords"`
}

// Manager 管理上传文件、串行转换队列与历史记录。
// 每个任务通过「自身二进制 --worker」在独立子进程执行，崩溃与超时不会波及主服务。
type Manager struct {
	mu          sync.Mutex
	dataDir     string
	uploadsDir  string
	outputsDir  string
	tmpDir      string
	historyFile string
	exePath     string
	emit        func(map[string]any)
	retentionMs time.Duration

	files   map[string]*FileRecord
	jobs    map[string]*Job
	history []string // 最新在前
	queue   []string
	active  *Job
	cancel  context.CancelFunc
	stopped bool
	ticker  *time.Ticker
}

// NewManager 创建任务管理器并加载历史记录，同时启动定期过期清理。
func NewManager(dataDir string, emit func(map[string]any)) (*Manager, error) {
	if emit == nil {
		emit = func(map[string]any) {}
	}
	uploads := filepath.Join(dataDir, "uploads")
	outputs := filepath.Join(dataDir, "outputs")
	tmp := filepath.Join(dataDir, "tmp")
	for _, dir := range []string{dataDir, uploads, outputs, tmp} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// 测试时 go test 的测试二进制不认识 --worker 参数，可用 CX_WORKER_BIN 指向真实主程序。
	if override := strings.TrimSpace(os.Getenv("CX_WORKER_BIN")); override != "" {
		exe = override
	}
	m := &Manager{
		dataDir:     dataDir,
		uploadsDir:  uploads,
		outputsDir:  outputs,
		tmpDir:      tmp,
		historyFile: filepath.Join(dataDir, "history.json"),
		exePath:     exe,
		emit:        emit,
		retentionMs: time.Duration(config.RetentionHours * float64(time.Hour)),
		files:       make(map[string]*FileRecord),
		jobs:        make(map[string]*Job),
	}
	m.loadHistory()
	m.sweepTmp()
	m.cleanupExpired(true)
	m.ticker = time.NewTicker(time.Hour)
	go func() {
		for range m.ticker.C {
			m.mu.Lock()
			stopped := m.stopped
			m.mu.Unlock()
			if stopped {
				return
			}
			m.cleanupExpired(false)
		}
	}()
	return m, nil
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func nowMs() int64 { return time.Now().UnixMilli() }

func ptrInt(v int) *int          { return &v }
func ptrInt64(v int64) *int64    { return &v }
func ptrString(v string) *string { return &v }

// Emit 发送 SSE 事件；调用方不得持有 mu。
func (m *Manager) Emit(event map[string]any) {
	m.emit(event)
}

func (m *Manager) emitJobLocked(job *Job) {
	pub := m.toPublicJobLocked(job)
	m.emit(map[string]any{"type": "job", "job": pub})
}

func (m *Manager) emitQueueLocked() {
	q := m.queueStateLocked()
	m.emit(map[string]any{
		"type": "queue", "activeId": q.ActiveID,
		"queued": q.Queued, "converting": q.Converting,
	})
}

/* ----------------------------- 文件登记 ----------------------------- */

func (m *Manager) RegisterFile(rec *FileRecord) *FileRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[rec.ID] = rec
	return rec
}

func (m *Manager) GetFileRecord(id string) *FileRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.files[id]
}

func (m *Manager) RemoveFileRecord(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.files[id]
	if rec != nil {
		_ = os.Remove(rec.InputPath)
		delete(m.files, id)
	}
}

func (m *Manager) ToPublicFile(rec *FileRecord) map[string]any {
	format, _ := engine.FormatForKey(rec.FormatKey)
	return map[string]any{
		"id": rec.ID, "name": rec.Name, "ext": rec.Ext,
		"formatKey": rec.FormatKey, "formatLabel": rec.FormatLabel,
		"size": rec.Size, "sha256": rec.SHA256, "createdAt": rec.CreatedAt,
		// 与 Node 版契约保持一致：前端据此决定是否提示「需要桥接引擎」
		"needsBridge":      !format.Builtin,
		"bridgeConfigured": engine.ResolveBridge().Configured,
	}
}

func (m *Manager) UploadsDir() string { return m.uploadsDir }
func (m *Manager) TmpDir() string     { return m.tmpDir }

func (m *Manager) fileInUse(id string) bool {
	for _, job := range m.jobs {
		if job.FileID == id && (job.Status == "queued" || job.Status == "converting") {
			return true
		}
	}
	return false
}

/* ----------------------------- 任务创建与队列 ----------------------------- */

func safeDownloadName(name, ext string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == '/' || r == '*' || r == '?' || r == ':' || r == '|' || r == '<' || r == '>' {
			return '_'
		}
		return r
	}, base)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	if ext == "" {
		ext = "stp"
	}
	return base + "." + ext
}

// CreateJobs 为一批已上传文件创建串行转换任务。
// outputKey 决定目标输出格式；省略时按默认 STP 处理，保持旧接口兼容。
func (m *Manager) CreateJobs(fileIDs []string, unitKey, outputKey string) ([]map[string]any, error) {
	unit, err := engine.ResolveUnit(unitKey)
	if err != nil {
		return nil, err
	}
	if outputKey == "" {
		outputKey = "STP"
	}
	output, ok := engine.OutputFormatForKey(outputKey)
	if !ok {
		return nil, engine.NewError("E_UNSUPPORTED_OUTPUT",
			fmt.Sprintf("不支持的输出格式「%s」。", outputKey), 400,
			"可选输出格式："+strings.Join(outputKeys(), "、"))
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(fileIDs) == 0 {
		return nil, engine.NewError("E_BAD_REQUEST", "请至少选择一个文件。", 400, "")
	}
	if len(fileIDs) > config.MaxBatchFiles {
		return nil, engine.NewError("E_BAD_REQUEST",
			fmt.Sprintf("一次最多转换 %d 个文件，请分批进行。", config.MaxBatchFiles), 400, "")
	}
	// 去重并保持顺序。
	seen := make(map[string]bool, len(fileIDs))
	unique := make([]string, 0, len(fileIDs))
	for _, id := range fileIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	// 预检：暂存副本可能已被磁盘清理或外部删除。登记记录在、文件不在时同样按「找不到」处理，
	// 这样前端重试会回退为重新上传，而不是排一个注定在读文件时失败的任务。
	// 校验放在创建之前，避免中途失败导致部分任务已入队而客户端只收到错误。
	for _, id := range unique {
		if rec := m.files[id]; rec != nil {
			if _, statErr := os.Stat(rec.InputPath); statErr != nil {
				delete(m.files, id)
			}
		}
	}
	created := make([]*Job, 0, len(unique))
	for _, id := range unique {
		rec := m.files[id]
		if rec == nil {
			return nil, engine.NewError("E_FILE_NOT_FOUND", "找不到对应的上传文件，可能已转换完成或已过期。", 410,
				"请重新把源文件拖入工作台。")
		}
		// 同一个文件已在队列中时直接返回已有任务，避免重复排队。
		existing := m.findActiveByFileLocked(id)
		if existing != nil {
			created = append(created, existing)
			continue
		}
		format, _ := engine.FormatForKey(rec.FormatKey)
		now := nowMs()
		job := &Job{
			ID: newID(), FileID: id, Name: rec.Name, Ext: rec.Ext,
			FormatKey: rec.FormatKey, FormatLabel: rec.FormatLabel,
			Size: rec.Size, InputSha256: rec.SHA256,
			OutputFormat: output.Key, OutputExt: output.Ext,
			DownloadName: safeDownloadName(rec.Name, output.Ext),
			Status:       "queued", Progress: ptrInt(0), Phase: "queued", Stage: "等待转换",
			UnitScale: 1, OutputUnit: engine.OutputUnit,
			CreatedAt: now, NeedsBridge: !format.Builtin || output.Status == "bridge-required",
			Result: nil, Error: nil, InputPath: rec.InputPath,
		}
		if rec.FormatKey == "STL" {
			job.SourceUnit = ptrString(unit.Key)
			job.UnitScale = unit.ScaleToMm
		}
		m.jobs[job.ID] = job
		m.history = append([]string{job.ID}, m.history...)
		m.queue = append(m.queue, job.ID)
		created = append(created, job)
		m.emitJobLocked(job)
	}
	m.trimHistoryLocked()
	m.persistLocked()
	m.emitQueueLocked()
	m.pumpLocked()
	out := make([]map[string]any, 0, len(created))
	for _, j := range created {
		out = append(out, m.toPublicJobLocked(j))
	}
	return out, nil
}

func (m *Manager) findActiveByFileLocked(fileID string) *Job {
	for _, id := range m.history {
		job := m.jobs[id]
		if job != nil && job.FileID == fileID && (job.Status == "queued" || job.Status == "converting") {
			return job
		}
	}
	return nil
}

func (m *Manager) pumpLocked() {
	if m.active != nil {
		return
	}
	for len(m.queue) > 0 {
		id := m.queue[0]
		m.queue = m.queue[1:]
		job := m.jobs[id]
		if job == nil || job.Status != "queued" {
			continue
		}
		m.startLocked(job)
		return
	}
	m.emitQueueLocked()
}

func (m *Manager) startLocked(job *Job) {
	format, _ := engine.FormatForKey(job.FormatKey)
	m.active = job
	job.Status = "converting"
	job.StartedAt = ptrInt64(nowMs())
	if job.FormatKey == "STL" {
		job.Progress = ptrInt(3)
	} else {
		job.Progress = nil
	}
	job.Phase = "starting"
	job.Stage = "正在启动转换引擎"
	m.emitJobLocked(job)
	m.emitQueueLocked()

	// 输入为原生 CAD 或目标为商业专有格式时，没有桥接引擎就立即失败，不启动无意义的子进程。
	bridge := engine.ResolveBridge()
	output, _ := engine.OutputFormatForKey(job.OutputFormat)
	needsBridge := !format.Builtin || output.Status == "bridge-required"
	if needsBridge && !bridge.Configured {
		message := fmt.Sprintf("「%s」是原生 CAD 格式，需要桥接引擎才能转换为 STEP；当前%s。", job.FormatLabel, bridge.Label)
		if output.Status == "bridge-required" {
			message = fmt.Sprintf("输出到「%s」需要本机已授权的桥接引擎；当前%s。", output.Label, bridge.Label)
		}
		errCopy := message
		hintCopy := bridge.Hint
		if output.Key == "C4D" {
			hintCopy = "Cinema 4D 输出需配置自定义 CX_BRIDGE_CMD（{format} 会传入 C4D）；文件不会离开本机。"
		}
		go func() {
			m.mu.Lock()
			if m.active == job {
				m.failJobLocked(job, &JobError{
					Code: "E_BRIDGE_REQUIRED", Message: errCopy,
					Hint: hintCopy, Docs: "docs/bridge-engine.md",
				})
			}
			m.mu.Unlock()
		}()
		return
	}

	ext := job.OutputExt
	if ext == "" {
		ext = "stp"
	}
	tempOutput := filepath.Join(m.tmpDir, job.ID+"."+ext)
	_ = os.Remove(tempOutput)
	job.TempOutput = tempOutput
	unit := "mm"
	if job.SourceUnit != nil {
		unit = *job.SourceUnit
	}
	payload := engine.WorkerJob{
		InputPath: job.InputPath, TempOutputPath: tempOutput,
		Name: job.Name, Ext: job.Ext, FormatKey: job.FormatKey,
		FormatLabel: job.FormatLabel, SourceUnit: unit, UnitScale: job.UnitScale,
		OutputFormat: job.OutputFormat, OutputExt: ext,
	}
	inputJSON, _ := json.Marshal(payload)
	timeout := time.Duration(config.ConvertTimeoutMs) * time.Millisecond
	if job.NeedsBridge {
		timeout = time.Duration(config.BridgeTimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.cancel = cancel
	go m.runWorker(ctx, cancel, job, string(inputJSON)+"\n", timeout, tempOutput)
}

// runWorker 在独立子进程中执行转换，逐行接收进度与最终结果。
// tempOutput 是子进程写入中间产物的路径：作为参数传入，避免与 CancelJob 清空 job.TempOutput 产生数据竞争。
func (m *Manager) runWorker(ctx context.Context, cancel context.CancelFunc, job *Job, inputJSON string, timeout time.Duration, tempOutput string) {
	defer cancel()
	cmd := exec.CommandContext(ctx, m.exePath, "--worker")
	cmd.Dir = m.dataDir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.finishWithError(job, &JobError{Code: "E_ENGINE_CRASHED", Message: "无法启动本地转换引擎。", Hint: "请重试。"})
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.finishWithError(job, &JobError{Code: "E_ENGINE_CRASHED", Message: "无法读取转换引擎输出。", Hint: "请重试。"})
		return
	}
	cmd.Stderr = nil // 子进程不写日志到标准错误，防止模型信息泄漏到终端
	if err := cmd.Start(); err != nil {
		m.finishWithError(job, &JobError{Code: "E_ENGINE_CRASHED", Message: "无法启动本地转换引擎。", Hint: "请重试。"})
		return
	}
	_, _ = stdin.Write([]byte(inputJSON))
	_ = stdin.Close()

	var final *engine.WorkerMessage
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		var msg engine.WorkerMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Type == "progress" {
			m.mu.Lock()
			if m.active == job {
				job.Progress = msg.Progress
				job.Phase = msg.Phase
				job.Stage = msg.Stage
				m.emitJobLocked(job)
			}
			m.mu.Unlock()
		} else if msg.Type == "result" {
			final = &msg
		}
	}
	_ = cmd.Wait() // 退出状态通过 final 消息体现，异常退出由下方 final == nil 分支兜底
	if ctx.Err() == context.DeadlineExceeded {
		m.finishWithError(job, &JobError{
			Code:    "E_TIMEOUT",
			Message: fmt.Sprintf("转换超时（超过 %d 秒），任务已安全停止，队列会继续处理下一个文件。", int(timeout.Seconds())),
			Hint:    engine.ERROR_HINTS["E_TIMEOUT"],
		})
		return
	}
	m.mu.Lock()
	cancelled := m.active != job
	m.mu.Unlock()
	if cancelled {
		// 已被用户取消或彻底清除。此时子进程已经退出、句柄已释放，是清理中间产物最可靠的时机。
		removeTempOutput(tempOutput)
		return
	}
	if final == nil {
		// 子进程未产出结构化结果：多为崩溃或被系统终止，统一按引擎异常退出处理
		m.finishWithError(job, &JobError{
			Code:    "E_ENGINE_CRASHED",
			Message: "转换引擎异常退出，任务已安全停止。",
			Hint:    "不会影响其他排队文件；请重试该文件，若仍失败请检查源文件是否损坏。",
		})
		return
	}
	if !final.OK {
		pe := engine.ToPublicError(final.Error)
		m.finishWithError(job, &JobError{Code: pe.Code, Message: pe.Message, Hint: pe.Hint,
			Docs: docsForError(pe.Code)})
		return
	}
	m.finishJob(job, final.Data)
}

func docsForError(code string) string {
	if code == "E_BRIDGE_REQUIRED" {
		return "docs/bridge-engine.md"
	}
	return ""
}

func (m *Manager) finishWithError(job *Job, err *JobError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == job {
		m.failJobLocked(job, err)
	}
}

func (m *Manager) finishJob(job *Job, data map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != job {
		return
	}
	ext := job.OutputExt
	if ext == "" {
		ext = "stp"
	}
	outputName := job.ID + "." + ext
	finalPath := filepath.Join(m.outputsDir, outputName)
	if err := os.Rename(job.TempOutput, finalPath); err != nil {
		m.failJobLocked(job, &JobError{
			Code: "E_OUTPUT_WRITE", Message: "转换已完成，但保存输出文件失败。",
			Hint: "请检查本机磁盘空间与目录权限后重试。",
		})
		return
	}
	stat, err := os.Stat(finalPath)
	if err != nil {
		m.failJobLocked(job, &JobError{Code: "E_OUTPUT_WRITE", Message: "读取输出文件信息失败。", Hint: "请重试。"})
		return
	}
	job.OutputFile = outputName
	job.Status = "done"
	job.Progress = ptrInt(100)
	job.Phase = "done"
	job.Stage = "转换完成"
	job.FinishedAt = ptrInt64(nowMs())
	if job.StartedAt != nil {
		job.DurationMs = ptrInt64(*job.FinishedAt - *job.StartedAt)
	} else {
		job.DurationMs = ptrInt64(0)
	}
	job.Error = nil
	if data == nil {
		data = map[string]any{}
	}
	data["bytes"] = stat.Size()
	job.Result = data

	// 成功交付后立即删除输入副本，减少敏感文件在本机的停留时间。
	if rec := m.files[job.FileID]; rec != nil {
		_ = os.Remove(rec.InputPath)
		delete(m.files, job.FileID)
	}
	job.InputPath = ""
	m.settleLocked(job)
	m.persistLocked()
	m.emitJobLocked(job)
	m.emitQueueLocked()
	m.pumpLocked()
}

func (m *Manager) settleLocked(job *Job) {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.active == job {
		m.active = nil
	}
	job.TempOutput = ""
}

func (m *Manager) failJobLocked(job *Job, e *JobError) {
	if m.active != job {
		return
	}
	tempOutput := job.TempOutput
	m.settleLocked(job)
	job.Status = "error"
	job.FinishedAt = ptrInt64(nowMs())
	if job.StartedAt != nil {
		job.DurationMs = ptrInt64(*job.FinishedAt - *job.StartedAt)
	} else {
		job.DurationMs = ptrInt64(0)
	}
	job.Stage = "转换失败"
	job.Progress = nil
	job.Error = e
	job.Result = nil
	removeTempOutput(tempOutput)
	m.persistLocked()
	m.emitJobLocked(job)
	m.emitQueueLocked()
	m.pumpLocked()
}

// removeTempOutput 删除任务在 tmp 目录下的全部中间产物：部分写出的目标文件，以及非 STP 输出时的中间 STEP。
// 调用方须在 settleLocked 之前取出 job.TempOutput（settle 会把它清空）。
func removeTempOutput(tempOutput string) {
	if tempOutput == "" {
		return
	}
	_ = os.Remove(tempOutput)
	_ = os.Remove(tempOutput + ".step.tmp")
}

// CancelJob 取消单个未完成任务；排队中直接移出，转换中终止子进程。
func (m *Manager) CancelJob(id string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return nil, engine.NewError("E_JOB_NOT_FOUND", "找不到该转换任务。", 404, "")
	}
	if job.Status == "cancelled" {
		return m.toPublicJobLocked(job), nil
	}
	if job.Status != "queued" && job.Status != "converting" {
		return nil, engine.NewError("E_JOB_NOT_CANCELLABLE", "该任务已经结束，无法取消。", 409,
			"只有排队中或转换中的任务可以取消。")
	}
	if job.Status == "converting" {
		tempOutput := job.TempOutput
		m.settleLocked(job)
		// 子进程可能尚未释放文件句柄（Windows 上会删除失败），这里先尽力清理；
		// runWorker 在 cmd.Wait 返回后会再清理一次作为兜底。
		removeTempOutput(tempOutput)
	} else {
		for i, qid := range m.queue {
			if qid == id {
				m.queue = append(m.queue[:i], m.queue[i+1:]...)
				break
			}
		}
	}
	job.Status = "cancelled"
	job.Phase = "cancelled"
	job.Stage = "已取消"
	job.Progress = nil
	job.FinishedAt = ptrInt64(nowMs())
	if job.StartedAt != nil {
		job.DurationMs = ptrInt64(*job.FinishedAt - *job.StartedAt)
	} else {
		job.DurationMs = ptrInt64(0)
	}
	job.Error = nil
	job.Result = nil
	m.persistLocked()
	m.emitJobLocked(job)
	m.emitQueueLocked()
	m.pumpLocked()
	return m.toPublicJobLocked(job), nil
}

func (m *Manager) CancelAll() int {
	m.mu.Lock()
	ids := append([]string(nil), m.queue...)
	if m.active != nil {
		ids = append(ids, m.active.ID)
	}
	m.mu.Unlock()
	seen := make(map[string]bool)
	count := 0
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, err := m.CancelJob(id); err == nil {
			count++
		}
	}
	return count
}

/* ----------------------------- 查询 / 下载 ----------------------------- */

func (m *Manager) toPublicJobLocked(job *Job) map[string]any {
	hasOutput := job.Status == "done" && job.OutputFile != ""
	outputExpired := job.Status == "done" && !hasOutput
	if outputExpired {
		job.OutputExpired = true
	}
	var downloadURL any = nil
	if hasOutput {
		downloadURL = "/api/jobs/" + job.ID + "/download"
	}
	return map[string]any{
		"id": job.ID, "fileId": job.FileID, "name": job.Name, "ext": job.Ext,
		"formatKey": job.FormatKey, "formatLabel": job.FormatLabel, "size": job.Size,
		"inputSha256": nullString(job.InputSha256), "downloadName": job.DownloadName,
		"outputFormat": job.OutputFormat, "outputExt": job.OutputExt,
		"status": job.Status, "progress": job.Progress,
		"sourceUnit": job.SourceUnit, "unitScale": job.UnitScale, "outputUnit": job.OutputUnit,
		"phase": job.Phase, "stage": job.Stage,
		"createdAt": job.CreatedAt, "startedAt": job.StartedAt,
		"finishedAt": job.FinishedAt, "durationMs": job.DurationMs,
		"needsBridge": job.NeedsBridge, "outputAvailable": hasOutput,
		"outputExpired": outputExpired, "downloadUrl": downloadURL,
		"result": job.Result, "error": job.Error,
	}
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func outputKeys() []string {
	keys := make([]string, 0, len(engine.OUTPUT_FORMATS))
	for _, f := range engine.OUTPUT_FORMATS {
		keys = append(keys, f.Label)
	}
	return keys
}

func (m *Manager) GetHistory() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]map[string]any, 0, len(m.history))
	for _, id := range m.history {
		if job := m.jobs[id]; job != nil {
			out = append(out, m.toPublicJobLocked(job))
		}
	}
	return out
}

func (m *Manager) GetJob(id string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job := m.jobs[id]; job != nil {
		return m.toPublicJobLocked(job)
	}
	return nil
}

func (m *Manager) GetJobRaw(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

func (m *Manager) GetOutputPath(id string) (string, *JobError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return "", &JobError{Code: "E_JOB_NOT_FOUND", Message: "找不到该转换记录。"}
	}
	if job.Status != "done" || job.OutputFile == "" {
		code := "E_OUTPUT_NOT_READY"
		msg := "转换尚未完成，暂时无法下载。"
		if job.Status == "done" {
			code = "E_OUTPUT_EXPIRED"
			msg = "该输出文件已超过保留期并被自动清除，请重新转换。"
		}
		return "", &JobError{Code: code, Message: msg}
	}
	full := filepath.Join(m.outputsDir, job.OutputFile)
	if _, err := os.Stat(full); err != nil {
		job.OutputFile = ""
		job.OutputExpired = true
		return "", &JobError{Code: "E_OUTPUT_EXPIRED", Message: "该输出文件已超过保留期并被自动清除，请重新转换。"}
	}
	return full, nil
}

func (m *Manager) QueueState() QueueState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queueStateLocked()
}

func (m *Manager) queueStateLocked() QueueState {
	var activeID *string
	converting := 0
	if m.active != nil {
		activeID = ptrString(m.active.ID)
		converting = 1
	}
	return QueueState{ActiveID: activeID, Queued: len(m.queue), Converting: converting}
}

func countDir(dir string) DirSummary {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return DirSummary{}
	}
	var s DirSummary
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		s.Files++
		if info, err := e.Info(); err == nil {
			s.Bytes += info.Size()
		}
	}
	return s
}

func (m *Manager) LocalDataSummary() LocalDataSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return LocalDataSummary{
		Uploads: countDir(m.uploadsDir), Outputs: countDir(m.outputsDir),
		Temp: countDir(m.tmpDir), HistoryRecords: len(m.history),
	}
}

/* ----------------------------- 清理与持久化 ----------------------------- */

func (m *Manager) sweepTmp() {
	entries, err := os.ReadDir(m.tmpDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(m.tmpDir, e.Name()))
	}
}

func (m *Manager) cleanupExpired(silent bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := nowMs()
	cutoff := m.retentionMs.Milliseconds()
	changed := false
	for _, job := range m.jobs {
		if job.Status == "queued" || job.Status == "converting" {
			continue
		}
		if job.FinishedAt != nil && now-*job.FinishedAt > cutoff {
			if job.OutputFile != "" {
				_ = os.Remove(filepath.Join(m.outputsDir, job.OutputFile))
				job.OutputFile = ""
				job.OutputExpired = true
				changed = true
				m.emitJobLocked(job)
			}
			if job.InputPath != "" {
				_ = os.Remove(job.InputPath)
				job.InputPath = ""
			}
		}
	}
	uploads, err := os.ReadDir(m.uploadsDir)
	if err == nil {
		for _, e := range uploads {
			if !e.Type().IsRegular() {
				continue
			}
			full := filepath.Join(m.uploadsDir, e.Name())
			info, err := e.Info()
			if err != nil || now-info.ModTime().UnixMilli() <= cutoff || m.isInputReferencedLocked(full) {
				continue
			}
			_ = os.Remove(full)
		}
	}
	// tmp 目录的残留（异常退出时来不及删的中间文件、压缩包导入中断的副本）同样受保留期约束，
	// 兑现隐私页「临时文件最多保留 N 小时」的承诺。刚写入的文件跳过：导入与转换进行中会短暂使用 tmp。
	tmps, err := os.ReadDir(m.tmpDir)
	if err == nil {
		for _, e := range tmps {
			if !e.Type().IsRegular() {
				continue
			}
			info, err := e.Info()
			if err != nil || now-info.ModTime().UnixMilli() <= cutoff {
				continue
			}
			_ = os.Remove(filepath.Join(m.tmpDir, e.Name()))
		}
	}
	if changed {
		m.persistLocked()
		if !silent {
			m.emitQueueLocked()
		}
	}
}

func (m *Manager) isInputReferencedLocked(full string) bool {
	for _, rec := range m.files {
		if rec.InputPath == full {
			return true
		}
	}
	for _, job := range m.jobs {
		if job.InputPath == full && (job.Status == "queued" || job.Status == "converting" || job.Status == "error") {
			return true
		}
	}
	return false
}

// ClearAll 彻底清除本机数据：终止当前任务、清空队列与历史、删除全部内容文件。
func (m *Manager) ClearAll() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.active != nil {
		m.active.Status = "error"
		m.active.Error = &JobError{Code: "E_CLEARED", Message: "任务已取消，本地数据已清除。"}
	}
	m.active = nil
	m.queue = nil
	m.jobs = make(map[string]*Job)
	m.history = nil
	m.files = make(map[string]*FileRecord)
	for _, dir := range []string{m.uploadsDir, m.outputsDir, m.tmpDir} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	m.persistLocked()
	m.emit(map[string]any{"type": "reset"})
	m.mu.Unlock()
}

func (m *Manager) persistLocked() {
	records := make([]map[string]any, 0, len(m.history))
	for _, id := range m.history {
		if job := m.jobs[id]; job != nil {
			records = append(records, map[string]any{
				"id": job.ID, "fileId": job.FileID, "name": job.Name, "ext": job.Ext,
				"formatKey": job.FormatKey, "formatLabel": job.FormatLabel, "size": job.Size,
				"inputSha256": nullString(job.InputSha256), "downloadName": job.DownloadName,
				"status": job.Status, "progress": job.Progress,
				"sourceUnit": job.SourceUnit, "unitScale": job.UnitScale, "outputUnit": job.OutputUnit,
				"phase": job.Phase, "stage": job.Stage, "createdAt": job.CreatedAt,
				"startedAt": job.StartedAt, "finishedAt": job.FinishedAt, "durationMs": job.DurationMs,
				"needsBridge": job.NeedsBridge, "outputFile": job.OutputFile,
				"outputExpired": job.OutputExpired, "result": job.Result, "error": job.Error,
			})
		}
	}
	payload := map[string]any{"version": 1, "savedAt": nowMs(), "jobs": records}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	tmp := m.historyFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, m.historyFile)
}

func (m *Manager) loadHistory() {
	b, err := os.ReadFile(m.historyFile)
	if err != nil {
		return
	}
	var payload struct {
		Jobs []*Job `json:"jobs"`
	}
	if err := json.Unmarshal(b, &payload); err != nil {
		return
	}
	sort.SliceStable(payload.Jobs, func(i, j int) bool {
		return payload.Jobs[i].CreatedAt > payload.Jobs[j].CreatedAt
	})
	for _, job := range payload.Jobs {
		if job == nil || job.ID == "" {
			continue
		}
		if len(m.history) >= config.MaxHistory {
			break
		}
		if job.Status == "queued" || job.Status == "converting" {
			job.Status = "error"
			job.Error = &JobError{Code: "E_INTERRUPTED",
				Message: "应用上次退出时任务尚未完成，请重新添加文件并转换。"}
			job.Progress = nil
			job.Stage = "转换失败"
		}
		if job.Status == "done" {
			job.Progress = ptrInt(100)
			job.Stage = "转换完成"
			if job.OutputFile != "" {
				if _, err := os.Stat(filepath.Join(m.outputsDir, job.OutputFile)); err != nil {
					job.OutputFile = ""
					job.OutputExpired = true
				}
			}
		}
		m.jobs[job.ID] = job
		m.history = append(m.history, job.ID)
	}
}

func (m *Manager) trimHistoryLocked() {
	for len(m.history) > config.MaxHistory {
		id := m.history[len(m.history)-1]
		m.history = m.history[:len(m.history)-1]
		if job := m.jobs[id]; job != nil && job.OutputFile != "" {
			_ = os.Remove(filepath.Join(m.outputsDir, job.OutputFile))
		}
		delete(m.jobs, id)
	}
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ticker != nil {
		m.ticker.Stop()
	}
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.stopped = true
}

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
// 带 json 标签的字段中，只有 OutputFile / OutputExpired 会随 history.json 持久化（见 persistLocked，
// 它手工挑字段）；OutputFormat / OutputExt 等在旧记录里可能为空，读取时要按默认值兜底。
type Job struct {
	ID           string         `json:"id"`
	FileID       string         `json:"fileId"`
	Name         string         `json:"name"`
	Ext          string         `json:"ext"`
	FormatKey    string         `json:"formatKey"`
	FormatLabel  string         `json:"formatLabel"`
	Size         int64          `json:"size"`
	InputSha256  string         `json:"inputSha256,omitempty"`
	OutputFormat string         `json:"outputFormat,omitempty"`
	OutputExt    string         `json:"outputExt,omitempty"`
	DownloadName string         `json:"downloadName"`
	Status       string         `json:"status"`
	Progress     *int           `json:"progress"`
	SourceUnit   *string        `json:"sourceUnit"`
	UnitScale    float64        `json:"unitScale"`
	OutputUnit   string         `json:"outputUnit"`
	Phase        string         `json:"phase"`
	Stage        string         `json:"stage"`
	CreatedAt    int64          `json:"createdAt"`
	StartedAt    *int64         `json:"startedAt"`
	FinishedAt   *int64         `json:"finishedAt"`
	DurationMs   *int64         `json:"durationMs"`
	NeedsBridge  bool           `json:"needsBridge"`
	Result       map[string]any `json:"result"`
	Error        *JobError      `json:"error"`
	// OutputFile 是成品在 outputs/ 下的文件名（<jobID>.<ext>），不是绝对路径。
	// 为空表示尚无输出或已被保留期清理。
	OutputFile string `json:"outputFile,omitempty"`
	// OutputExpired 标记「曾完成、但输出已被清理」，与「从未完成」区分开，前端据此显示不同提示。
	OutputExpired bool `json:"outputExpired"`
	// InputPath 是输入副本的绝对路径。不持久化：重启后即使 uploads/ 里文件还在也不复用，避免路径失效。
	InputPath string `json:"-"`
	// TempOutput 是子进程正在写入的中间产物路径；仅 converting 期间有值，settle 时清空。
	TempOutput string `json:"-"`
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
//
// 一个任务从进入到结束的数据流：
//
//	POST /api/files      → files[id]            上传落盘到 uploads/，只登记不排队
//	POST /api/convert    → jobs[id] + queue     CreateJobs 创建任务并入队，pumpLocked 触发调度
//	pumpLocked           → active               队首任务出队，startLocked 启动 worker 子进程
//	runWorker(goroutine) → 子进程 stdout         逐行接收 progress / result 两种 JSON 消息
//	finishJob / failJobLocked / CancelJob → active = nil，pumpLocked 取下一个
//
// 锁约定：带 Locked 后缀的方法要求调用方已持有 mu；其余方法自己加锁。
// emit 回调允许在持锁状态下调用——App.broadcast 内部只做非阻塞投递，不会反向获取 mu。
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

	files map[string]*FileRecord // 上传暂存区：id → 文件记录。转换成功或被删除后移除
	jobs  map[string]*Job        // 全部任务（含已结束）：id → 任务。受 MaxHistory 上限约束
	// history 是任务的展示顺序（最新在前），与 jobs 的键集合一致但保留顺序；
	// 持久化到 history.json 时按此顺序写入，重启后据此恢复。
	history []string
	// queue 是等待执行的任务 id（FIFO）。只有队首会被 startLocked 取走。
	queue []string
	// active 是当前正在转换的唯一任务；nil 表示队列空闲。串行设计保证了它最多只有一个，
	// 因此 cancel 也只需要保存一个 context.CancelFunc。
	active  *Job
	cancel  context.CancelFunc
	stopped bool
	ticker  *time.Ticker
}

// NewManager 创建任务管理器并加载历史记录，同时启动定期过期清理。
//
// 启动时的三步恢复：
//  1. loadHistory     从 history.json 恢复任务列表；上次退出时未完成的任务标记为 E_INTERRUPTED
//  2. sweepTmp        清空 tmp/：其中只可能是上次异常退出遗留的半成品，没有保留价值
//  3. cleanupExpired  清掉超过保留期的输出、上传副本与临时文件
//
// 之后每小时执行一次 cleanupExpired，兑现「文件最多保留 N 小时」的承诺。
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

// emitJobLocked 把任务转成前端契约的公开结构（剔除服务器路径等内部字段）并广播。
// 前端 AppContext 收到 type=job 事件后按 id 合并进本地任务列表。
func (m *Manager) emitJobLocked(job *Job) {
	pub := m.toPublicJobLocked(job)
	m.emit(map[string]any{"type": "job", "job": pub})
}

// emitQueueLocked 广播队列快照（当前活跃任务 id、排队数、转换中数）。
// 前端用它渲染「转换中 N · 排队 M」以及「取消全部」按钮的显隐。
func (m *Manager) emitQueueLocked() {
	q := m.queueStateLocked()
	m.emit(map[string]any{
		"type": "queue", "activeId": q.ActiveID,
		"queued": q.Queued, "converting": q.Converting,
	})
}

/* ----------------------------- 文件登记 ----------------------------- */
// 这组方法管理「已上传、尚未进入转换」的暂存文件。上传成功只做登记，
// 要等前端显式调用 /api/convert 才会创建任务，这样用户可以在转换前调整单位或输出格式。

// RegisterFile 登记一个刚落盘的上传文件，之后 /api/convert 用它的 id 创建任务。
func (m *Manager) RegisterFile(rec *FileRecord) *FileRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[rec.ID] = rec
	return rec
}

// GetFileRecord 返回暂存文件记录；调用方拿到的是内部指针，不得修改。
func (m *Manager) GetFileRecord(id string) *FileRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.files[id]
}

// RemoveFileRecord 删除暂存文件及其磁盘副本（用户从列表移除、或校验失败时调用）。
// 调用前应先用 fileInUse 确认没有排队 / 转换中的任务引用它。
func (m *Manager) RemoveFileRecord(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.files[id]
	if rec != nil {
		_ = os.Remove(rec.InputPath)
		delete(m.files, id)
	}
}

// ToPublicFile 把暂存记录转成前端 FileRecord 契约。
// 刻意不输出 inputPath：服务器本地路径属于实现细节，不该暴露给页面。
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

// fileInUse 判断某个暂存文件是否正被排队或转换中的任务占用。
// 占用期间不允许 DELETE /api/files/:id，否则 worker 会在读文件时突然失败。
func (m *Manager) fileInUse(id string) bool {
	for _, job := range m.jobs {
		if job.FileID == id && (job.Status == "queued" || job.Status == "converting") {
			return true
		}
	}
	return false
}

/* ----------------------------- 任务创建与队列 ----------------------------- */

// safeDownloadName 由源文件名推导下载文件名：去掉路径部分与控制字符、替换 Windows 非法字符，
// 再换成目标格式扩展名。真实落盘文件用的是 <jobID>.<ext>，这里只决定浏览器保存时显示的名字。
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
//
// 单位策略：unitKey 只对 STL 生效——STL 本身不携带单位，必须由用户指定源坐标单位；
// IGES / STEP / 原生 CAD 文件自带单位声明，沿用源文件，不做换算。
//
// 错误码契约（前端据此分支处理）：
//   - E_FILE_NOT_FOUND (410)：暂存文件已不存在。前端收到后会用内存里的源文件重新上传。
//   - E_UNSUPPORTED_OUTPUT / E_BAD_REQUEST：请求本身有误，直接提示用户。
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
				"请重新把源文件拖入模型格式转换页。")
		}
		// 同一个文件已在队列中时直接返回已有任务，避免重复排队。
		// 这让「连点两次开始转换」得到的是同一个任务，而不是两份相同的工作。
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
	// 先裁剪再持久化：确保写盘的历史条数不超过 MaxHistory，输出文件也随记录一起删除。
	m.trimHistoryLocked()
	m.persistLocked()
	m.emitQueueLocked()
	// 队列可能刚从空变为非空，这里尝试启动队首任务。
	m.pumpLocked()
	out := make([]map[string]any, 0, len(created))
	for _, j := range created {
		out = append(out, m.toPublicJobLocked(j))
	}
	return out, nil
}

// findActiveByFileLocked 查找引用同一暂存文件的「排队中 / 转换中」任务。
// 已结束（完成 / 失败 / 取消）的任务不算：对它们再次提交应当创建新任务，这正是「重试」的实现基础。
func (m *Manager) findActiveByFileLocked(fileID string) *Job {
	for _, id := range m.history {
		job := m.jobs[id]
		if job != nil && job.FileID == fileID && (job.Status == "queued" || job.Status == "converting") {
			return job
		}
	}
	return nil
}

// pumpLocked 是串行队列的调度核心：空闲时取队首任务启动。
// 每个任务结束（成功、失败、取消）后都会再调用一次，把下一个任务接上。
// 跳过已被取消（从 queue 中没来得及摘除、但状态已不是 queued）的条目。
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
	// 队列排空：广播一次队列状态，让前端把「排队 N」归零。
	m.emitQueueLocked()
}

// startLocked 把任务标记为转换中并启动执行。
//
// 两条执行路径：
//   - 需要桥接但未配置：不开子进程，异步走 failJobLocked 立即失败。
//     之所以用 goroutine 而不是直接调用，是为了让当前调用栈先退出：
//     failJobLocked 内部会经 pumpLocked → startLocked 递归调度下一个任务，而那是另一条分支。
//   - 正常路径：起一个 worker 子进程（自身二进制 --worker），由 runWorker 负责后续。
//
// 进度策略：只有 STL 路径有可度量的阶段百分比，其余格式 progress 置 nil，
// 前端据此显示不定进度条，而不是伪造一个数字（需求 §4.3：不伪造百分比）。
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
	// 中间产物统一写到 tmp/<jobID>.<ext>，成功后由 finishJob 原子重命名到 outputs/。
	// 用 jobID 而不是源文件名：避免中文 / 空格 / 非法字符路径问题，也天然不会重名。
	tempOutput := filepath.Join(m.tmpDir, job.ID+"."+ext)
	_ = os.Remove(tempOutput)
	job.TempOutput = tempOutput
	unit := "mm"
	if job.SourceUnit != nil {
		unit = *job.SourceUnit
	}
	// WorkerJob 经 stdin 传给子进程（一行 JSON），不经过命令行参数：
	// 文件名可能含空格、中文或引号，走命令行会被分词与转义搞坏。
	payload := engine.WorkerJob{
		InputPath: job.InputPath, TempOutputPath: tempOutput,
		Name: job.Name, Ext: job.Ext, FormatKey: job.FormatKey,
		FormatLabel: job.FormatLabel, SourceUnit: unit, UnitScale: job.UnitScale,
		OutputFormat: job.OutputFormat, OutputExt: ext,
	}
	inputJSON, _ := json.Marshal(payload)
	// 桥接任务要启动外部商业软件，耗时明显更长，给单独的更长超时。
	timeout := time.Duration(config.ConvertTimeoutMs) * time.Millisecond
	if job.NeedsBridge {
		timeout = time.Duration(config.BridgeTimeoutMs) * time.Millisecond
	}
	// ctx 到期时 exec.CommandContext 会自动 Kill 子进程；m.cancel 也用于用户主动取消。
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.cancel = cancel
	go m.runWorker(ctx, cancel, job, string(inputJSON)+"\n", timeout, tempOutput)
}

// runWorker 在独立子进程中执行转换，逐行接收进度与最终结果。
// tempOutput 是子进程写入中间产物的路径：作为参数传入，避免与 CancelJob 清空 job.TempOutput 产生数据竞争。
//
// 与子进程的协议（见 engine.RunWorkerCLI）：
//
//	stdin   一行 WorkerJob JSON
//	stdout  若干行 WorkerMessage JSON：type=progress（进度，可多次）→ type=result（最终，恰好一次）
//
// 结束时的判定顺序很重要：
//  1. ctx 超时          → E_TIMEOUT
//  2. m.active != job   → 用户已取消 / 已彻底清除，这里只负责清理中间产物
//  3. 没有 result 消息  → 子进程崩溃或被系统杀死，E_ENGINE_CRASHED
//  4. result.ok=false   → 引擎返回的结构化错误，原样透传给前端
//  5. result.ok=true    → finishJob 落盘交付
func (m *Manager) runWorker(ctx context.Context, cancel context.CancelFunc, job *Job, inputJSON string, timeout time.Duration, tempOutput string) {
	// 释放 context 资源；对已结束的任务调用 cancel 是 no-op。
	defer cancel()
	cmd := exec.CommandContext(ctx, m.exePath, "--worker")
	// 工作目录设为数据目录：桥接引擎等外部程序若写相对路径的临时文件，也落在可控范围内。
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
	// 子进程的 stderr 直接丢弃：OpenCascade 会往 stderr 打印大量调试信息，其中可能带文件路径；
	// 这既符合「不把模型信息泄漏到终端」的隐私姿态，也避免它污染 stdout 的 JSON 协议。
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		m.finishWithError(job, &JobError{Code: "E_ENGINE_CRASHED", Message: "无法启动本地转换引擎。", Hint: "请重试。"})
		return
	}
	// 写完立即关闭 stdin，子进程读到 EOF 才会开始处理（RunWorkerCLI 用 ReadBytes('\n') 等一行）。
	_, _ = stdin.Write([]byte(inputJSON))
	_ = stdin.Close()

	var final *engine.WorkerMessage
	scanner := bufio.NewScanner(stdout)
	// 单行上限 2 MB：result 消息里带 sha256、统计信息与警告文本，正常远小于此；
	// 设上限是为了防止失控的子进程把内存吃光。
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		var msg engine.WorkerMessage
		// 无法解析的行直接跳过：子进程里链接的第三方库可能往 stdout 打了非 JSON 内容。
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Type == "progress" {
			m.mu.Lock()
			// 只有当它仍是当前活跃任务时才更新：用户可能在子进程运行期间已经取消了它。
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
	// Wait 回收子进程并释放其文件句柄；退出码本身不可靠（见下方 final == nil 分支），
	// 所以这里不看返回值，统一以是否收到结构化 result 为准。
	_ = cmd.Wait()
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

// docsForError 返回某个错误码对应的说明文档路径，前端会在错误提示旁给出「查看接入指引」链接。
// 目前只有桥接相关错误有专门的文档。
func docsForError(code string) string {
	if code == "E_BRIDGE_REQUIRED" {
		return "docs/bridge-engine.md"
	}
	return ""
}

// finishWithError 是 runWorker goroutine 的失败出口：加锁后只在任务仍是活跃任务时才标记失败。
// 若任务已被取消（active 已指向别处或为空），说明用户抢先一步，这里静默返回即可。
func (m *Manager) finishWithError(job *Job, err *JobError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == job {
		m.failJobLocked(job, err)
	}
}

// finishJob 是任务成功的收尾：把 tmp 里的成品原子地搬到 outputs/，再更新任务状态。
//
// 落盘顺序刻意是「先 rename 再改状态」：rename 在同一卷上是原子的，
// 这样 outputs/ 里要么没有这个文件，要么是完整文件，不会出现半截的 .stp 被用户下载走。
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
	// 以落盘后的真实大小为准，覆盖 worker 上报的 bytes（两者应一致，但磁盘是最终事实）。
	data["bytes"] = stat.Size()
	job.Result = data

	// 成功交付后立即删除输入副本，减少敏感文件在本机的停留时间（隐私承诺：成功即删输入）。
	// 失败 / 取消的任务则保留输入，这样用户可以直接「重试」而不必重新上传。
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

// settleLocked 结束任务的「活跃」状态：取消其 context、让出 active 位、清空中间产物路径。
// 成功、失败、取消三条路径都先经过这里，所以与「是否 active」相关的判断必须在它之前完成。
// 注意它会清空 job.TempOutput：需要删除中间产物的调用方必须先把这个路径取出来。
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

// failJobLocked 把活跃任务标记为失败，并接续调度下一个。
// 输入文件刻意保留在 uploads/：失败原因多为可修复的（桥接未接入、超时），用户点「重试」可直接复用。
func (m *Manager) failJobLocked(job *Job, e *JobError) {
	if m.active != job {
		return
	}
	// 必须在 settle 之前取出：settle 会把 job.TempOutput 清空。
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
	// 走到这里时子进程已经退出（runWorker 在 cmd.Wait 之后才调用），文件句柄已释放，删除是可靠的。
	removeTempOutput(tempOutput)
	m.persistLocked()
	m.emitJobLocked(job)
	m.emitQueueLocked()
	m.pumpLocked()
}

// removeTempOutput 删除任务在 tmp 目录下的全部中间产物：部分写出的目标文件，以及非 STP 输出时的中间 STEP
// （engine.RunJob 在目标不是 STP 时会先写 <输出路径>.step.tmp 再转写）。
// 调用方须在 settleLocked 之前取出 job.TempOutput（settle 会把它清空）。
func removeTempOutput(tempOutput string) {
	if tempOutput == "" {
		return
	}
	_ = os.Remove(tempOutput)
	_ = os.Remove(tempOutput + ".step.tmp")
}

// CancelJob 取消单个未完成任务；排队中直接移出，转换中终止子进程。
//
// 两种情况的处理方式不同：
//   - 排队中：还没启动子进程，只需从 queue 里摘掉并把状态改为 cancelled。
//   - 转换中：settleLocked 会调用 m.cancel() 让 exec.CommandContext 杀掉子进程并让出 active 位。
//     子进程被杀后 runWorker 会在 cmd.Wait 返回后发现 m.active != job，走「已取消」分支做兜底清理。
//
// 取消后保留输入文件：用户可以对已取消的任务点「重试」，不必重新上传。
// 重复取消是幂等的（直接返回当前状态），已结束的任务则返回 409。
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
		// 同样要在 settle 之前取出中间产物路径。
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
	// 若取消的是活跃任务，这里把队列里的下一个接上。
	m.pumpLocked()
	return m.toPublicJobLocked(job), nil
}

// CancelAll 取消整个批次：队列里全部排队任务 + 当前正在转换的任务。已完成的结果不受影响。
//
// 先在锁内拍一张 id 快照，再逐个调用 CancelJob（它自己会加锁），避免持锁重入。
// 每取消一个活跃任务，pumpLocked 会立刻启动下一个排队任务，所以快照必须包含启动前 queue 里的所有 id，
// 否则刚被顶上来的那个任务会漏掉。返回实际取消的数量（不含早已结束的任务）。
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

// toPublicJobLocked 把内部 Job 投影成前端 Job 契约（src/types.ts 的 Job 接口）。
// 这是任务状态到达前端的唯一出口——SSE 事件、/api/jobs 列表、创建任务响应都经这里。
// 刻意不输出 outputFile / inputPath / tempOutput：这些是服务器本地路径，前端只需要 downloadUrl。
//
// 下载可用性的两个标志：
//   - outputAvailable：status=done 且输出文件名仍在（cleanupExpired 清理后会把 OutputFile 置空）。
//   - outputExpired：  曾完成、但输出已被清理。前端据此把按钮从「下载」换成「已清理」并提示重新转换。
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

// nullString 把空字符串输出为 JSON null，避免前端收到 "" 后误判为「有值」。
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// outputKeys 列出全部可选输出格式的显示名，用于拼装「可选输出格式：…」这类错误提示。
func outputKeys() []string {
	keys := make([]string, 0, len(engine.OUTPUT_FORMATS))
	for _, f := range engine.OUTPUT_FORMATS {
		keys = append(keys, f.Label)
	}
	return keys
}

// GetHistory 按展示顺序（最新在前）返回全部任务的公开视图，供 /api/jobs 与「任务工作记录」页使用。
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

// GetJob 返回单个任务的公开视图；不存在时返回 nil（由 HTTP 层转成 404）。
func (m *Manager) GetJob(id string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job := m.jobs[id]; job != nil {
		return m.toPublicJobLocked(job)
	}
	return nil
}

// GetJobRaw 返回内部任务指针，供同包需要读取 outputFile 等内部字段的代码使用。调用方不得修改。
func (m *Manager) GetJobRaw(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

// GetOutputPath 解析任务的输出文件绝对路径，供下载与「在文件管理器中定位」使用。
// 路径只由服务端根据 outputsDir + OutputFile 拼出，不接受任何客户端传入的路径片段。
//
// 错误码区分三种情况，前端据此给出不同提示：
//   - E_JOB_NOT_FOUND   记录不存在（404）
//   - E_OUTPUT_NOT_READY 任务尚未完成（410）
//   - E_OUTPUT_EXPIRED   曾完成但文件已被清理（410，提示重新转换）
func (m *Manager) GetOutputPath(id string) (string, *JobError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return "", &JobError{Code: "E_JOB_NOT_FOUND", Message: "找不到该任务工作记录。"}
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
	// 记录说有、磁盘上却没有（被用户手动删了、或磁盘清理工具清掉了）：就地纠正记录并按已过期处理，
	// 这样下一次查询不必再碰磁盘。
	if _, err := os.Stat(full); err != nil {
		job.OutputFile = ""
		job.OutputExpired = true
		return "", &JobError{Code: "E_OUTPUT_EXPIRED", Message: "该输出文件已超过保留期并被自动清除，请重新转换。"}
	}
	return full, nil
}

// QueueState 返回队列快照：当前活跃任务 id（无则 nil）、排队数、转换中数（0 或 1）。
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

// countDir 统计一个目录里普通文件的个数与总字节数，子目录不计入。
// 读不到目录时返回零值而不是报错：统计只用于隐私页展示，不该因为它让整个接口失败。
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

// sweepTmp 在启动时清空 tmp/ 目录。这里只可能是上次异常退出遗留的半成品，
// 没有任何任务还会引用它们，所以不做年龄判断、直接全部删除。
func (m *Manager) sweepTmp() {
	entries, err := os.ReadDir(m.tmpDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(m.tmpDir, e.Name()))
	}
}

// cleanupExpired 按保留期清理本机数据，是「文件最多保留 N 小时」承诺的实际执行者。
// 启动时（silent=true）与之后每小时（silent=false）各跑一次，依次处理三类内容：
//
//  1. 已结束的任务记录：超过保留期就删掉它的输出文件与输入副本，输出被删的任务广播一次让前端刷新。
//     排队中 / 转换中的任务不碰——它们的 FinishedAt 还是 nil。
//  2. uploads/ 里的孤儿文件：按文件修改时间判断，且跳过仍被任何任务或暂存记录引用的文件。
//     这是兜底：正常流程里成功即删输入、失败 / 取消的输入在第 1 步随记录过期删除。
//  3. tmp/ 里的残留：子进程被强杀时来不及删的中间文件、导入中断的压缩包副本。
//
// silent 只影响是否广播队列事件：启动时前端还没连上 SSE，广播没有意义。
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

// isInputReferencedLocked 判断 uploads/ 里的某个文件是否仍被需要：被暂存记录引用，
// 或被一个「尚未结束、或结束后仍可重试」的任务引用。
// 失败与已取消的任务都保留输入以支持「重试」，所以都算引用；已完成任务的输入本就已删除。
func (m *Manager) isInputReferencedLocked(full string) bool {
	for _, rec := range m.files {
		if rec.InputPath == full {
			return true
		}
	}
	for _, job := range m.jobs {
		if job.InputPath == full && (job.Status == "queued" || job.Status == "converting" || job.Status == "error" || job.Status == "cancelled") {
			return true
		}
	}
	return false
}

// ClearAll 彻底清除本机数据：终止当前任务、清空队列与历史、删除全部内容文件。
// 这是隐私页「一键彻底清除」的实现，对应前端 SSE 的 type=reset 事件，前端收到后清空本地列表。
//
// 与逐个取消不同，这里不做任何保留：活跃任务直接标记为 E_CLEARED（随后整个 jobs map 都会被丢弃），
// 三个内容目录整体清空。子进程被 cancel 后可能还活一小会儿，但它写的文件在 tmp/ 里、
// 且 runWorker 会在退出后发现 m.active != job 而放弃交付，不会把文件挪回 outputs/。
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

// persistLocked 把全部任务记录写入 history.json（先写 .tmp 再 rename，避免断电留下半截文件）。
// 只持久化任务记录；暂存文件登记（m.files）不落盘——它们在成功后即删、重启后也没法续用。
// 序列化失败或磁盘写入失败都静默忽略：历史记录只是便利功能，不该让转换流程因此中断。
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

// loadHistory 在启动时从 history.json 恢复任务列表，并修正「重启后不再成立」的状态：
//
//   - 上次退出时还在排队 / 转换中的任务：子进程早已不在，统一标为 E_INTERRUPTED 并提示重新添加。
//     输入副本不随之删除（仍可能在 uploads/），但 InputPath 不持久化，所以只能靠重新上传来重试。
//   - 已完成的任务：若输出文件已不在磁盘上（被清理或用户删除），标为「输出已过期清理」。
//
// 文件缺失或解析失败时静默当作没有历史，服务照常启动。
// 最多只恢复 MaxHistory 条，按创建时间倒序。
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

// trimHistoryLocked 把历史裁剪到 MaxHistory 条以内，从最旧的开始丢弃。
// 被丢弃任务的输出文件一并删除：记录都没了，再留着文件就成了无人认领的孤儿数据。
// 在 CreateJobs 入队后调用，所以被裁掉的永远是最旧、最久远的任务。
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

// Shutdown 在服务退出时停止定时清理并终止当前任务的子进程。
// 不删除任何文件：下次启动时 loadHistory 会把未完成任务标为 E_INTERRUPTED，sweepTmp 会清掉 tmp/。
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

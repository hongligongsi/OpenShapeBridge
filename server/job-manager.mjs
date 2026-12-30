import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { fork } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import {
  RETENTION_MS,
  CONVERT_TIMEOUT_MS,
  BRIDGE_TIMEOUT_MS,
  MAX_HISTORY,
  MAX_BATCH_FILES,
} from './config.mjs';
import { FORMATS } from './formats.mjs';
import { resolveUnit, DEFAULT_UNIT, OUTPUT_UNIT } from './units.mjs';
import { resolveBridge } from './engine/bridge.mjs';
import { ConversionError, ERROR_HINTS } from './engine/errors.mjs';

const WORKER_PATH = fileURLToPath(new URL('./engine/worker.mjs', import.meta.url));
const FORMAT_BY_KEY = new Map(FORMATS.map((format) => [format.key, format]));
const DOCS_BRIDGE = 'docs/bridge-engine.md';

/** 给浏览器下载用的安全文件名（保留中文等 Unicode 字符，去掉路径分隔符与控制字符）。 */
function safeDownloadName(name) {
  const base = String(name || 'model').replace(/\.[^.]+$/, '').replace(/[\\/:*?"<>|\u0000-\u001f]/g, '_').trim().slice(0, 120) || 'model';
  return `${base}.stp`;
}

/**
 * 本地任务队列。
 *
 * 设计目标：
 *  - 严格串行执行：大文件转换不会互相抢内存，队列状态清晰；
 *  - 每个任务一个子进程：崩溃 / 超时只影响当前文件，符合“稳定不中断”的批量转换原则；
 *  - 元数据落盘（history.json），模型内容只放在 .openshapebridge 下并按保留期自动清理；
 *  - 成功转换后立即删除输入副本，失败时保留输入以便用户重试，到期后统一清除。
 */
export class JobManager {
  constructor(options = {}) {
    this.dataDir = options.dataDir;
    this.uploadsDir = path.join(this.dataDir, 'uploads');
    this.outputsDir = path.join(this.dataDir, 'outputs');
    this.tmpDir = path.join(this.dataDir, 'tmp');
    this.historyFile = path.join(this.dataDir, 'history.json');
    this.retentionMs = options.retentionMs ?? RETENTION_MS;
    this.convertTimeoutMs = options.convertTimeoutMs ?? CONVERT_TIMEOUT_MS;
    this.bridgeTimeoutMs = options.bridgeTimeoutMs ?? BRIDGE_TIMEOUT_MS;
    this.maxHistory = options.maxHistory ?? MAX_HISTORY;
    this.workerPath = options.workerPath ?? WORKER_PATH;
    this.emit = options.emit ?? (() => {});

    for (const dir of [this.dataDir, this.uploadsDir, this.outputsDir, this.tmpDir]) {
      fs.mkdirSync(dir, { recursive: true });
    }

    /** @type {Map<string, any>} 本次会话上传的文件记录 */
    this.files = new Map();
    /** @type {Map<string, any>} 所有在内存中的任务（含历史） */
    this.jobs = new Map();
    /** @type {string[]} 新 → 旧 */
    this.history = [];
    /** @type {string[]} 等待执行的 job id */
    this.queue = [];
    this.active = null;
    this.activeChild = null;
    this.activeTimer = null;

    this._loadHistory();
    this._sweepTmp();
    this.cleanupExpired({ silent: true });
    this.retentionTimer = setInterval(() => this.cleanupExpired(), 10 * 60 * 1000);
    this.retentionTimer.unref?.();
  }

  /* ----------------------------- 文件侧 ----------------------------- */

  /** 登记一个已上传完成的文件（仅供服务端内部使用）。 */
  registerFile(record) {
    this.files.set(record.id, record);
    return this.toPublicFile(record);
  }

  getFileRecord(fileId) {
    return this.files.get(fileId) || null;
  }

  removeFileRecord(fileId) {
    const record = this.files.get(fileId);
    if (!record) return;
    this.files.delete(fileId);
    try { fs.rmSync(record.inputPath, { force: true }); } catch { /* ignore */ }
  }

  /** 去掉服务器路径后的文件信息，可安全返回给前端。 */
  toPublicFile(record) {
    if (!record) return null;
    const format = FORMAT_BY_KEY.get(record.formatKey);
    const bridge = resolveBridge(process.env);
    return {
      id: record.id,
      name: record.name,
      ext: record.ext,
      formatKey: record.formatKey,
      formatLabel: record.formatLabel,
      size: record.size,
      sha256: record.sha256,
      createdAt: record.createdAt,
      builtin: format?.builtin ?? false,
      needsBridge: !(format?.builtin ?? false),
      bridgeConfigured: (format?.builtin ?? false) || bridge.configured,
      engine: (format?.builtin ?? false)
        ? (record.formatKey === 'STL' ? 'OpenShapeBridge Mesh→B-Rep' : 'OpenCascade 7.4 (WASM)')
        : (bridge.configured ? bridge.label : '未接入桥接引擎'),
    };
  }

  /* ----------------------------- 任务侧 ----------------------------- */

  /**
   * 为一批已上传文件创建转换任务并加入队列。
   * @param {string[]} fileIds
   * @param {{ unit?: string }} [options] STL 源坐标单位假设（默认 mm；输出 STEP 统一为 mm）
   * @returns {object[]} 公开任务对象
   */
  createJobs(fileIds, options = {}) {
    const unit = resolveUnit(options.unit);
    if (!Array.isArray(fileIds) || fileIds.length === 0) {
      throw new ConversionError('E_BAD_REQUEST', '请选择至少一个待转换的文件。', { status: 400 });
    }
    if (fileIds.length > MAX_BATCH_FILES) {
      throw new ConversionError('E_BAD_REQUEST', `一次最多转换 ${MAX_BATCH_FILES} 个文件，请分批进行。`, { status: 400 });
    }
    const unique = [...new Set(fileIds)];
    const created = [];
    for (const fileId of unique) {
      const file = this.files.get(fileId);
      if (!file) {
        throw new ConversionError('E_FILE_NOT_FOUND', '找不到对应的上传文件，可能已转换完成或已过期。', {
          status: 410,
          hint: '请重新把源文件拖入模型格式转换页。',
        });
      }
      // 同一个文件已在队列中或正在转换时，直接返回已有任务，避免重复排队。
      const existing = this.history.map((id) => this.jobs.get(id)).find(
        (job) => job && job.fileId === fileId && (job.status === 'queued' || job.status === 'converting'),
      );
      if (existing) { created.push(existing); continue; }

      const format = FORMAT_BY_KEY.get(file.formatKey);
      const now = Date.now();
      const job = {
        id: crypto.randomUUID(),
        fileId,
        name: file.name,
        ext: file.ext,
        formatKey: file.formatKey,
        formatLabel: file.formatLabel,
        size: file.size,
        inputSha256: file.sha256,
        downloadName: safeDownloadName(file.name),
        status: 'queued',
        progress: 0,
        phase: 'queued',
        stage: '等待转换',
        // 仅 STL 使用用户声明的源坐标单位；IGES / 原生 CAD 沿用文件自身单位。
        sourceUnit: file.formatKey === 'STL' ? unit.key : null,
        unitScale: file.formatKey === 'STL' ? unit.scaleToMm : 1,
        outputUnit: OUTPUT_UNIT,
        createdAt: now,
        startedAt: null,
        finishedAt: null,
        durationMs: null,
        result: null,
        error: null,
        needsBridge: !format.builtin,
        outputExpired: false,
        _inputPath: file.inputPath,
        _outputFile: null,
      };
      this.jobs.set(job.id, job);
      this.history.unshift(job.id);
      this.queue.push(job.id);
      created.push(job);
      this._emitJob(job);
    }
    this._trimHistory();
    this._persist();
    this._emitQueue();
    this._pump();
    return created.map((job) => this.toPublicJob(job));
  }

  _pump() {
    if (this.active) return;
    while (this.queue.length > 0) {
      const id = this.queue.shift();
      const job = this.jobs.get(id);
      if (!job || job.status !== 'queued') continue;
      this._start(job);
      return;
    }
    this._emitQueue();
  }

  _start(job) {
    const format = FORMAT_BY_KEY.get(job.formatKey);
    this.active = job;
    job.status = 'converting';
    job.startedAt = Date.now();
    // 只有 STL 引擎能度量真实百分比；其他引擎只显示阶段状态。
    job.progress = job.formatKey === 'STL' ? 3 : null;
    job.phase = 'starting';
    job.stage = '正在启动转换引擎';
    this._emitJob(job);
    this._emitQueue();

    // 原生 CAD 格式：没有桥接引擎时立即失败，不启动无意义的子进程。
    if (!format?.builtin) {
      const bridge = resolveBridge(process.env);
      if (!bridge.configured) {
        setImmediate(() => {
          if (this.active !== job) return;
          this._failJob(job, {
            code: 'E_BRIDGE_REQUIRED',
            message: `「${job.formatLabel}」是原生 CAD 格式，需要桥接引擎才能转换为 STEP；当前${bridge.label}。`,
            hint: bridge.hint || ERROR_HINTS.E_BRIDGE_REQUIRED,
          });
        });
        return;
      }
    }

    const tempOutputPath = path.join(this.tmpDir, `${job.id}.stp`);
    try { fs.rmSync(tempOutputPath, { force: true }); } catch { /* ignore */ }
    job._tempOutputPath = tempOutputPath;

    let child;
    try {
      child = fork(this.workerPath, [], {
        stdio: ['ignore', 'pipe', 'pipe', 'ipc'],
        windowsHide: true,
        env: { ...process.env },
      });
    } catch (error) {
      this._failJob(job, {
        code: 'E_ENGINE_CRASHED',
        message: '无法启动本地转换引擎。',
        hint: '请确认依赖完整（npm install）并重试。',
      });
      return;
    }
    this.activeChild = child;
    // 消费子进程日志，防止管道写满导致子进程阻塞；仅在调试时输出到服务端终端。
    if (process.env.CX_DEBUG) {
      child.stdout?.on('data', (d) => process.stderr.write(d));
      child.stderr?.on('data', (d) => process.stderr.write(d));
    } else {
      child.stdout?.resume();
      child.stderr?.resume();
    }

    const timeoutMs = job.needsBridge ? this.bridgeTimeoutMs : this.convertTimeoutMs;
    this.activeTimer = setTimeout(() => {
      if (this.active !== job) return;
      this._failJob(job, {
        code: 'E_TIMEOUT',
        message: `转换超时（超过 ${Math.round(timeoutMs / 1000)} 秒），任务已安全停止，队列会继续处理下一个文件。`,
        hint: ERROR_HINTS.E_TIMEOUT,
      });
      try { child.kill('SIGKILL'); } catch { /* 进程可能已退出 */ }
    }, timeoutMs);
    this.activeTimer.unref?.();

    child.on('message', (message) => {
      if (this.active !== job || !message) return;
      if (message.type === 'progress') {
        job.progress = message.progress;
        job.phase = message.phase;
        job.stage = message.stage;
        this._emitJob(job);
      } else if (message.type === 'result') {
        if (message.ok) this._finishJob(job, message.data);
        else this._failJob(job, message.error || { code: 'E_INTERNAL', message: '转换失败。' });
      }
    });
    child.on('error', () => {
      if (this.active === job) {
        this._failJob(job, { code: 'E_ENGINE_CRASHED', message: '本地转换引擎启动失败。', hint: '请检查应用安装是否完整后重试。' });
      }
    });
    child.on('exit', (code, signal) => {
      if (this.active === job) {
        this._failJob(job, {
          code: 'E_ENGINE_CRASHED',
          message: `转换引擎异常退出（${signal || `退出码 ${code}`}），任务已安全停止。`,
          hint: '不会影响其他排队文件；请重试该文件，若仍失败请检查源文件是否损坏。',
        });
      }
    });

    try {
      child.send({
        type: 'run',
        job: {
          inputPath: job._inputPath,
          tempOutputPath,
          name: job.name,
          ext: job.ext,
          formatKey: job.formatKey,
          formatLabel: job.formatLabel,
          sourceUnit: job.sourceUnit || DEFAULT_UNIT,
          unitScale: job.unitScale ?? 1,
          maxTriangles: undefined, // 由 worker 侧的 FORMATS / 默认值决定；服务端 config 可通过环境变量覆盖
        },
      });
    } catch (error) {
      this._failJob(job, { code: 'E_ENGINE_CRASHED', message: '无法向转换引擎派发任务。', hint: '请重试。' });
    }
  }

  /** 解除当前任务占用（不修改任务状态）。 */
  _settle(job) {
    if (this.activeTimer) clearTimeout(this.activeTimer);
    this.activeTimer = null;
    if (this.active === job) this.active = null;
    this.activeChild = null;
  }

  _finishJob(job, data) {
    if (this.active !== job) return;
    try {
      const outputFile = `${job.id}.stp`;
      const finalPath = path.join(this.outputsDir, outputFile);
      fs.renameSync(job._tempOutputPath, finalPath);
      const bytes = fs.statSync(finalPath).size;
      job._outputFile = outputFile;
      job.status = 'done';
      job.progress = 100;
      job.phase = 'done';
      job.stage = '转换完成';
      job.finishedAt = Date.now();
      job.durationMs = job.finishedAt - (job.startedAt || job.finishedAt);
      job.error = null;
      job.result = { ...data, bytes };

      // 成功交付后立即删除输入副本，减少敏感文件在本机的停留时间。
      const file = this.files.get(job.fileId);
      if (file) {
        this.files.delete(job.fileId);
        try { fs.rmSync(file.inputPath, { force: true }); } catch { /* ignore */ }
      }
      job._inputPath = null;
      this._settle(job);
      this._persist();
      this._emitJob(job);
      this._emitQueue();
      this._pump();
    } catch (error) {
      if (this.active === job) {
        this._failJob(job, {
          code: 'E_OUTPUT_WRITE',
          message: '转换已完成，但保存输出文件失败。',
          hint: '请检查本机磁盘空间与目录权限后重试。',
        });
      }
    }
  }

  _failJob(job, error) {
    if (this.active !== job) return;
    this._settle(job);
    job.status = 'error';
    job.finishedAt = Date.now();
    job.durationMs = job.finishedAt - (job.startedAt || job.finishedAt);
    job.stage = '转换失败';
    job.error = {
      code: error?.code || 'E_INTERNAL',
      message: error?.message || '转换失败。',
      hint: error?.hint || ERROR_HINTS[error?.code] || '',
      docs: error?.code === 'E_BRIDGE_REQUIRED' ? DOCS_BRIDGE : undefined,
    };
    job.result = null;
    if (job._tempOutputPath) {
      try { fs.rmSync(job._tempOutputPath, { force: true }); } catch { /* ignore */ }
    }
    // 失败时保留输入副本，方便用户调整环境后直接重试；同样受保留期约束。
    this._persist();
    this._emitJob(job);
    this._emitQueue();
    this._pump();
  }

  /**
   * 取消单个任务：排队中直接移出；转换中终止独立子进程。
   * 已完成的结果与其他任务不受影响；输入副本保留以便重试（仍受保留期约束）。
   */
  cancelJob(id) {
    const job = this.jobs.get(id);
    if (!job) throw new ConversionError('E_JOB_NOT_FOUND', '找不到该转换任务。', { status: 404 });
    if (job.status === 'cancelled') return this.toPublicJob(job);
    if (job.status !== 'queued' && job.status !== 'converting') {
      throw new ConversionError('E_JOB_NOT_CANCELLABLE', '该任务已经结束，无法取消。', {
        status: 409,
        hint: '只有排队中或转换中的任务可以取消。',
      });
    }

    if (job.status === 'converting') {
      const child = this.activeChild;
      // 先解除 active 绑定，避免子进程 exit 事件把状态覆盖为失败。
      this._settle(job);
      if (child) { try { child.kill('SIGKILL'); } catch { /* 进程可能已退出 */ } }
      if (job._tempOutputPath) {
        try { fs.rmSync(job._tempOutputPath, { force: true }); } catch { /* ignore */ }
      }
    } else {
      const index = this.queue.indexOf(job.id);
      if (index >= 0) this.queue.splice(index, 1);
    }

    job.status = 'cancelled';
    job.phase = 'cancelled';
    job.stage = '已取消';
    job.progress = null;
    job.finishedAt = Date.now();
    job.durationMs = job.finishedAt - (job.startedAt || job.finishedAt);
    job.error = null;
    job.result = null;
    this._persist();
    this._emitJob(job);
    this._emitQueue();
    this._pump();
    return this.toPublicJob(job);
  }

  /** 取消所有排队中与正在转换的任务，返回实际取消数量。 */
  cancelAll() {
    const ids = [...this.queue, ...(this.active ? [this.active.id] : [])];
    let count = 0;
    for (const id of new Set(ids)) {
      try { this.cancelJob(id); count++; } catch { /* 状态在并发中已改变 */ }
    }
    return count;
  }

  /* ----------------------------- 查询 / 下载 ----------------------------- */

  toPublicJob(job) {
    const hasOutput = job.status === 'done' && !!job._outputFile;
    return {
      id: job.id,
      fileId: job.fileId,
      name: job.name,
      ext: job.ext,
      formatKey: job.formatKey,
      formatLabel: job.formatLabel,
      size: job.size,
      inputSha256: job.inputSha256 || null,
      downloadName: job.downloadName,
      status: job.status,
      progress: job.progress ?? null,
      sourceUnit: job.sourceUnit || null,
      unitScale: job.unitScale ?? 1,
      outputUnit: OUTPUT_UNIT,
      phase: job.phase,
      stage: job.stage,
      createdAt: job.createdAt,
      startedAt: job.startedAt,
      finishedAt: job.finishedAt,
      durationMs: job.durationMs,
      needsBridge: job.needsBridge,
      outputAvailable: hasOutput,
      outputExpired: job.status === 'done' && !hasOutput,
      downloadUrl: hasOutput ? `/api/jobs/${job.id}/download` : null,
      result: job.result || null,
      error: job.error || null,
    };
  }

  getHistory() {
    return this.history.map((id) => this.jobs.get(id)).filter(Boolean).map((job) => this.toPublicJob(job));
  }

  getJob(id) {
    const job = this.jobs.get(id);
    return job ? this.toPublicJob(job) : null;
  }

  /** 返回可下载的输出文件路径；过期、不存在或未完成时返回 null。 */
  getOutputPath(id) {
    const job = this.jobs.get(id);
    if (!job || job.status !== 'done' || !job._outputFile) return null;
    const filePath = path.join(this.outputsDir, job._outputFile);
    if (!fs.existsSync(filePath)) {
      job._outputFile = null;
      job.outputExpired = true;
      return null;
    }
    return filePath;
  }

  getQueueState() {
    return {
      activeId: this.active?.id || null,
      queued: this.queue.length,
      converting: this.active ? 1 : 0,
    };
  }

  /** 供隐私页展示的本地数据概况（不包含任何文件内容）。 */
  getLocalDataSummary() {
    const countDir = (dir) => {
      let files = 0, bytes = 0;
      try {
        for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
          if (!entry.isFile()) continue;
          files++;
          try { bytes += fs.statSync(path.join(dir, entry.name)).size; } catch { /* ignore */ }
        }
      } catch { /* ignore */ }
      return { files, bytes };
    };
    return {
      uploads: countDir(this.uploadsDir),
      outputs: countDir(this.outputsDir),
      temp: countDir(this.tmpDir),
      historyRecords: this.history.length,
    };
  }

  /* ----------------------------- 清理 ----------------------------- */

  _sweepTmp() {
    try {
      for (const name of fs.readdirSync(this.tmpDir)) {
        try { fs.rmSync(path.join(this.tmpDir, name), { recursive: true, force: true }); } catch { /* ignore */ }
      }
    } catch { /* ignore */ }
  }

  /** 清掉保留期之外的输入、输出与临时文件；只留下不含模型内容的元数据记录。 */
  cleanupExpired(options = {}) {
    const now = Date.now();
    let changed = false;
    for (const job of this.jobs.values()) {
      if (job.status === 'queued' || job.status === 'converting') continue;
      if (job.finishedAt && now - job.finishedAt > this.retentionMs) {
        if (job._outputFile) {
          try { fs.rmSync(path.join(this.outputsDir, job._outputFile), { force: true }); } catch { /* ignore */ }
          job._outputFile = null;
          job.outputExpired = true;
          changed = true;
          this._emitJob(job);
        }
        if (job._inputPath) {
          try { fs.rmSync(job._inputPath, { force: true }); } catch { /* ignore */ }
          job._inputPath = null;
        }
      }
    }
    // 清理过期的上传文件与孤儿文件（例如应用异常退出后遗留的副本）。
    for (const name of (() => { try { return fs.readdirSync(this.uploadsDir); } catch { return []; } })()) {
      const full = path.join(this.uploadsDir, name);
      try {
        const stat = fs.statSync(full);
        if (now - stat.mtimeMs > this.retentionMs && !this._isInputReferenced(full)) fs.rmSync(full, { force: true });
      } catch { /* ignore */ }
    }
    if (changed) this._persist();
    if (!options.silent && changed) this._emitQueue();
  }

  _isInputReferenced(fullPath) {
    for (const record of this.files.values()) if (record.inputPath === fullPath) return true;
    for (const job of this.jobs.values()) {
      if (job._inputPath === fullPath && (job.status === 'queued' || job.status === 'converting' || job.status === 'error')) return true;
    }
    return false;
  }

  /** 彻底清除本机数据：终止当前任务、清空队列、删除所有上载/输出/临时文件与历史记录。 */
  clearAll() {
    const active = this.active;
    const child = this.activeChild;
    if (this.activeTimer) clearTimeout(this.activeTimer);
    this.activeTimer = null;
    this.active = null;
    this.activeChild = null;
    if (active) {
      active.status = 'error';
      active.error = { code: 'E_CLEARED', message: '任务已取消，本地数据已清除。', hint: '' };
    }
    if (child) {
      try { child.kill('SIGKILL'); } catch { /* ignore */ }
    }
    this.queue = [];
    this.jobs.clear();
    this.history = [];
    this.files.clear();
    for (const dir of [this.uploadsDir, this.outputsDir, this.tmpDir]) {
      for (const name of (() => { try { return fs.readdirSync(dir); } catch { return []; } })()) {
        try { fs.rmSync(path.join(dir, name), { recursive: true, force: true }); } catch { /* ignore */ }
      }
    }
    this._persist();
    this.emit({ type: 'reset' });
  }

  /* ----------------------------- 持久化 ----------------------------- */

  _persistRecord(job) {
    return {
      id: job.id,
      fileId: job.fileId,
      name: job.name,
      ext: job.ext,
      formatKey: job.formatKey,
      formatLabel: job.formatLabel,
      size: job.size,
      inputSha256: job.inputSha256 || null,
      downloadName: job.downloadName,
      status: job.status,
      progress: job.progress ?? null,
      sourceUnit: job.sourceUnit || null,
      unitScale: job.unitScale ?? 1,
      outputUnit: OUTPUT_UNIT,
      phase: job.phase,
      stage: job.stage,
      createdAt: job.createdAt,
      startedAt: job.startedAt,
      finishedAt: job.finishedAt,
      durationMs: job.durationMs,
      needsBridge: job.needsBridge,
      outputFile: job._outputFile || null,
      outputExpired: job.outputExpired || false,
      result: job.result || null,
      error: job.error || null,
    };
  }

  _persist() {
    const payload = { version: 1, savedAt: Date.now(), jobs: this.history.map((id) => this.jobs.get(id)).filter(Boolean).map((job) => this._persistRecord(job)) };
    const tmp = `${this.historyFile}.tmp`;
    try {
      fs.writeFileSync(tmp, JSON.stringify(payload, null, 2), 'utf8');
      fs.renameSync(tmp, this.historyFile);
    } catch { /* 磁盘写入失败不应中断队列；下次状态变化会再次尝试 */ }
  }

  _loadHistory() {
    let payload;
    try {
      payload = JSON.parse(fs.readFileSync(this.historyFile, 'utf8'));
    } catch {
      return;
    }
    if (!payload || !Array.isArray(payload.jobs)) return;
    for (const record of payload.jobs.slice(0, this.maxHistory)) {
      if (!record || typeof record.id !== 'string') continue;
      const job = {
        ...record,
        // 上次进程退出时还没结束的任务无法自动续跑，如实标为中断，避免永远停在“转换中”。
        status: record.status === 'queued' || record.status === 'converting' ? 'error' : record.status,
        error: record.status === 'queued' || record.status === 'converting'
          ? { code: 'E_INTERRUPTED', message: '应用上次退出时任务尚未完成，请重新添加文件并转换。', hint: '' }
          : (record.error || null),
        progress: record.status === 'done' ? 100 : (record.progress || 0),
        stage: record.status === 'done' ? '转换完成' : (record.status === 'error' ? '转换失败' : record.stage),
        _outputFile: record.outputFile || null,
        _inputPath: null,
      };
      if (job.status === 'done' && job._outputFile && !fs.existsSync(path.join(this.outputsDir, job._outputFile))) {
        job._outputFile = null;
        job.outputExpired = true;
      }
      this.jobs.set(job.id, job);
      this.history.push(job.id);
    }
  }

  _trimHistory() {
    while (this.history.length > this.maxHistory) {
      const id = this.history.pop();
      const job = this.jobs.get(id);
      if (job && job._outputFile) {
        try { fs.rmSync(path.join(this.outputsDir, job._outputFile), { force: true }); } catch { /* ignore */ }
      }
      this.jobs.delete(id);
    }
  }

  _emitJob(job) {
    this.emit({ type: 'job', job: this.toPublicJob(job) });
  }

  _emitQueue() {
    this.emit({ type: 'queue', ...this.getQueueState() });
  }

  shutdown() {
    if (this.retentionTimer) clearInterval(this.retentionTimer);
    if (this.activeTimer) clearTimeout(this.activeTimer);
    if (this.activeChild) { try { this.activeChild.kill('SIGKILL'); } catch { /* ignore */ } }
  }
}

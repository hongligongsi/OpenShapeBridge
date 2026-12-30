import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { spawn } from 'node:child_process';
import express from 'express';
import {
  APP_NAME,
  APP_VERSION,
  DATA_DIR,
  MAX_FILE_MB,
  MAX_FILE_BYTES,
  LARGE_FILE_MB,
  MAX_STL_TRIANGLES,
  MAX_BATCH_FILES,
  RETENTION_HOURS,
  HOST,
} from './config.mjs';
import { publicFormats, formatForFilename, extOf, ALLOWED_EXTS } from './formats.mjs';
import { publicUnits, DEFAULT_UNIT, OUTPUT_UNIT } from './units.mjs';
import { JobManager } from './job-manager.mjs';
import { resolveBridge } from './engine/bridge.mjs';
import { extractArchive, ARCHIVE_EXTS, MAX_ARCHIVE_FILES } from './engine/archive.mjs';
import { ConversionError, toPublicError, ERROR_HINTS } from './engine/errors.mjs';
import { buildPosture } from './security.mjs';

const ROOT_DIR = fileURLToPath(new URL('..', import.meta.url));
const DIST_DIR = path.join(ROOT_DIR, 'dist');

/** 只在 Host 为本机回环地址时放行：防止 DNS 重绑定与局域网访问。 */
function isLoopbackHost(hostHeader) {
  if (!hostHeader) return false;
  let host = String(hostHeader).trim().toLowerCase();
  if (host.startsWith('[')) {
    const end = host.indexOf(']');
    host = end > 0 ? host.slice(1, end) : host;
  } else {
    host = host.split(':')[0];
  }
  return host === '127.0.0.1' || host === 'localhost' || host === '::1';
}

/** 清洗上传文件名：去掉路径、控制字符与首尾空白，只保留展示名（不用于磁盘寻址）。 */
export function sanitizeUploadName(raw) {
  let name = String(raw || '').replace(/\\/g, '/').split('/').pop() || '';
  // eslint-disable-next-line no-control-regex
  name = name.replace(/[\u0000-\u001f\u007f]/g, '').trim();
  if (name === '.' || name === '..') name = '';
  if (name.length > 180) {
    const ext = path.extname(name).slice(0, 16);
    name = name.slice(0, 180 - ext.length) + ext;
  }
  return name;
}

function errorPayload(error) {
  return { ok: false, ...toPublicError(error) };
}

/**
 * 创建 Express 应用（不监听端口，便于测试时用随机端口启动）。
 *
 * @param {{ dataDir?: string, managerOptions?: object }} [options]
 */
export function createApp(options = {}) {
  const dataDir = options.dataDir || DATA_DIR;
  fs.mkdirSync(dataDir, { recursive: true });

  const app = express();
  app.disable('x-powered-by');

  /** @type {Set<import('http').ServerResponse>} */
  const sseClients = new Set();
  const broadcast = (event) => {
    const payload = `data: ${JSON.stringify(event)}\n\n`;
    for (const client of sseClients) {
      try { client.write(payload); } catch { sseClients.delete(client); }
    }
  };

  const manager = new JobManager({ dataDir, emit: broadcast, ...(options.managerOptions || {}) });
  app.locals.manager = manager;

  // 1) Host 校验：只接受本机回环 Host。
  app.use((req, res, next) => {
    if (!isLoopbackHost(req.headers.host)) {
      return res.status(403).json({ ok: false, code: 'E_FORBIDDEN_HOST', message: '仅允许通过本机回环地址访问。' });
    }
    next();
  });

  // 2) 安全响应头：CSP 把页面限制在同源，禁止任何外部连接与内联脚本。
  app.use((req, res, next) => {
    res.setHeader('Content-Security-Policy', [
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
    ].join('; '));
    res.setHeader('X-Content-Type-Options', 'nosniff');
    res.setHeader('Referrer-Policy', 'no-referrer');
    res.setHeader('X-Frame-Options', 'DENY');
    res.setHeader('Permissions-Policy', 'camera=(), microphone=(), geolocation=(), payment=(), usb=()');
    res.setHeader('Cross-Origin-Opener-Policy', 'same-origin');
    res.setHeader('Cross-Origin-Resource-Policy', 'same-origin');
    next();
  });

  app.use(express.json({ limit: '256kb' }));

  /* ----------------------------- 基础信息 ----------------------------- */

  app.get('/api/health', (req, res) => {
    res.json({ ok: true, app: APP_NAME, version: APP_VERSION, time: new Date().toISOString() });
  });

  app.get('/api/capabilities', (req, res) => {
    const bridge = resolveBridge(process.env);
    const engines = [
      {
        id: 'stl',
        label: 'STL → STP',
        status: 'ready',
        tag: '内置',
        detail: '流式重建 B-Rep：封闭网格输出实体，存在开放边时如实输出曲面壳体。',
        formats: ['STL'],
      },
      {
        id: 'iges',
        label: 'IGES / IGS → STP',
        status: 'ready',
        tag: '内置',
        detail: 'OpenCascade 读取并转写为 STEP AP214；按源文件的曲面/壳体结构输出。',
        formats: ['IGES'],
      },
      {
        id: 'native',
        label: '原生 CAD → STP',
        status: bridge.configured ? 'ready' : 'bridge-required',
        tag: bridge.configured ? '桥接已接入' : '需桥接引擎',
        detail: bridge.detail,
        formats: ['SLDPRT', 'SLDASM', 'PRT', 'X_T', 'JT', 'SAT'],
      },
    ];
    res.json({
      ok: true,
      app: { name: APP_NAME, version: APP_VERSION },
      limits: {
        maxFileMB: MAX_FILE_MB,
        maxFileBytes: MAX_FILE_BYTES,
        largeFileMB: LARGE_FILE_MB,
        maxStlTriangles: MAX_STL_TRIANGLES,
        maxBatchFiles: MAX_BATCH_FILES,
        maxArchiveFiles: 50,
        retentionHours: RETENTION_HOURS,
      },
      allowedExts: ALLOWED_EXTS,
      archiveExts: ['zip', 'rar', '7z'],
      formats: publicFormats(),
      units: publicUnits(),
      defaultUnit: DEFAULT_UNIT,
      output: { ext: 'stp', label: 'STP', standard: 'STEP AP214', schema: 'AUTOMOTIVE_DESIGN', unit: OUTPUT_UNIT },
      engines,
      bridge,
    });
  });

  /* ----------------------------- 文件上传 ----------------------------- */

  app.post('/api/files', (req, res) => {
    const name = sanitizeUploadName(req.query.name);
    if (!name) {
      req.resume();
      return res.status(400).json({ ok: false, code: 'E_INVALID_FILENAME', message: '缺少有效的文件名。' });
    }
    const format = formatForFilename(name);
    if (!format) {
      req.resume();
      return res.status(415).json({
        ok: false,
        code: 'E_UNSUPPORTED_FORMAT',
        message: `不支持的文件类型「.${extOf(name) || '未知'}」。`,
        hint: `当前支持：${ALLOWED_EXTS.map((ext) => '.' + ext).join('、')}`,
      });
    }
    const ext = extOf(name);

    // 先看 Content-Length，超限直接拒绝，不把 200MB+ 数据写入磁盘。
    const declared = Number(req.headers['content-length']);
    if (Number.isFinite(declared) && declared > MAX_FILE_BYTES) {
      req.resume();
      res.setHeader('Connection', 'close');
      res.status(413).json({
        ok: false,
        code: 'E_FILE_TOO_LARGE',
        message: `文件超过 ${MAX_FILE_MB} MB 上限，未写入本机磁盘。`,
        hint: ERROR_HINTS.E_FILE_TOO_LARGE,
      });
      res.once('finish', () => { try { req.destroy(); } catch { /* ignore */ } });
      return;
    }

    const id = crypto.randomUUID();
    const finalPath = path.join(manager.uploadsDir, `${id}.${ext}`);
    const partPath = `${finalPath}.part`;
    const writeStream = fs.createWriteStream(partPath, { flags: 'wx' });
    const hash = crypto.createHash('sha256');
    let size = 0;
    let finished = false;

    const abortWith = (status, code, message, hint) => {
      if (finished) return;
      finished = true;
      try { writeStream.destroy(); } catch { /* ignore */ }
      fs.rm(partPath, { force: true }, () => {});
      if (!res.headersSent) res.status(status).json({ ok: false, code, message, hint });
      // 继续消费/丢弃剩余请求体，避免浏览器收到连接重置而不是错误 JSON。
      req.resume();
    };

    req.on('data', (chunk) => {
      if (finished) return;
      size += chunk.length;
      if (size > MAX_FILE_BYTES) {
        abortWith(413, 'E_FILE_TOO_LARGE', `文件超过 ${MAX_FILE_MB} MB 上限，已停止接收。`, ERROR_HINTS.E_FILE_TOO_LARGE);
        return;
      }
      hash.update(chunk);
      if (!writeStream.write(chunk)) {
        req.pause();
        writeStream.once('drain', () => { if (!finished) req.resume(); });
      }
    });
    req.on('end', () => {
      if (!finished) writeStream.end();
    });
    req.on('aborted', () => abortWith(499, 'E_UPLOAD_ABORTED', '上传已中断，文件未保存。'));
    req.on('error', () => abortWith(400, 'E_UPLOAD_FAILED', '读取上传数据失败。'));
    writeStream.on('error', () => abortWith(500, 'E_UPLOAD_FAILED', '写入本地暂存文件失败，请检查磁盘空间与权限。'));
    writeStream.on('finish', () => {
      if (finished) return;
      if (size === 0) {
        finished = true;
        // 同步清理空文件再响应，避免调用方紧接着读取上传目录时看到残留的 .part。
        try { fs.rmSync(partPath, { force: true }); } catch { /* ignore */ }
        if (!res.headersSent) res.status(400).json({ ok: false, code: 'E_EMPTY_FILE', message: '文件内容为空，无法转换。' });
        return;
      }
      fs.rename(partPath, finalPath, (error) => {
        if (error) {
          abortWith(500, 'E_UPLOAD_FAILED', '保存上传文件失败。');
          return;
        }
        finished = true;
        const record = {
          id,
          name,
          ext,
          formatKey: format.key,
          formatLabel: format.label,
          size,
          sha256: hash.digest('hex'),
          inputPath: finalPath,
          createdAt: Date.now(),
        };
        const file = manager.registerFile(record);
        res.status(201).json({ ok: true, file });
      });
    });
  });

  /**
   * 读取暂存文件原始字节，供查看器在浏览器内直读 STL / OBJ / PLY / GLB / GLTF / 3MF / DXF。
   * 路径只来自服务端登记记录，不接受客户端传入路径。
   */
  app.get('/api/files/:id/raw', (req, res) => {
    const record = manager.getFileRecord(req.params.id);
    if (!record) {
      return res.status(404).json({ ok: false, code: 'E_FILE_NOT_FOUND', message: '找不到对应的文件，可能已被清理或页面已刷新。' });
    }
    const format = formatForFilename(record.name);
    if (!format || (format.viewEngine !== 'browser' && format.viewEngine !== 'canvas')) {
      return res.status(415).json({ ok: false, code: 'E_VIEWER_USE_RAW', message: '该格式需要本机解码，不能直接读取原始字节。' });
    }
    res.set('Content-Type', 'application/octet-stream');
    res.set('Content-Disposition', 'inline');
    res.set('Cache-Control', 'no-store');
    res.sendFile(record.inputPath);
  });

  /**
   * Node 回退后端不提供服务端三角化预览（STEP / IGES / IFC / 商业 CAD）。
   * 如实告知用户切换到默认 Go 后端，而不伪造预览结果。
   */
  app.get('/api/preview', (req, res) => {
    res.status(501).json({
      ok: false,
      code: 'E_PREVIEW_BACKEND_REQUIRED',
      message: '当前使用 Node 回退后端，不支持本机几何预览；请运行 npm start 切换到默认 Go 后端。',
      hint: '浏览器直读格式（STL / OBJ / PLY / GLB / GLTF / 3MF / DXF）仍可正常查看。',
    });
  });

  // 装配体拆分依赖 Go 后端的 OCCT / XCAF / 网格引擎，Node 回退后端明确返回 501。
  const splitBackendRequired = (req, res) => {
    res.status(501).json({
      ok: false,
      code: 'E_SPLIT_BACKEND_REQUIRED',
      message: '当前使用 Node 回退后端，不支持装配体拆分；请运行 npm start 切换到默认 Go 后端。',
      hint: '装配体拆分需要内置 OCCT / IfcOpenShell 等本机引擎。',
    });
  };
  app.post('/api/split', splitBackendRequired);
  app.get('/api/split/:id', splitBackendRequired);
  app.post('/api/split/:id/cancel', splitBackendRequired);
  app.get('/api/split/:id/parts/:partId/download', splitBackendRequired);
  app.get('/api/split/:id/parts/:partId/preview', splitBackendRequired);

  // 打印风险分析依赖 Go 后端的射线壁厚检测引擎，Node 回退后端明确返回 501。
  const printRiskBackendRequired = (req, res) => {
    res.status(501).json({
      ok: false,
      code: 'E_PRINT_RISK_BACKEND_REQUIRED',
      message: '当前使用 Node 回退后端，不支持打印风险分析；请运行 npm start 切换到默认 Go 后端。',
      hint: '打印风险分析需要内置 Go 语言壁厚检测引擎。',
    });
  };
  app.post('/api/print-risk', printRiskBackendRequired);
  app.get('/api/print-risk', printRiskBackendRequired);
  app.get('/api/print-risk/:id', printRiskBackendRequired);
  app.post('/api/print-risk/:id/cancel', printRiskBackendRequired);
  app.get('/api/print-risk/:id/mesh', printRiskBackendRequired);
  app.get('/api/print-risk/:id/report', printRiskBackendRequired);

  // CNC 制造分析依赖 Go + OCCT 的 STEP B-Rep 特征提取，Node 回退后端明确返回 501。
  const cncBackendRequired = (req, res) => {
    res.status(501).json({
      ok: false,
      code: 'E_CNC_BACKEND_REQUIRED',
      message: '当前使用 Node 回退后端，不支持 CNC 制造分析；请运行 npm start 切换到默认 Go 后端。',
      hint: 'CNC 制造分析需要内置 Go + OCCT 的 STEP B-Rep 加工风险检测引擎。',
    });
  };
  app.post('/api/cnc-analysis', cncBackendRequired);
  app.get('/api/cnc-analysis', cncBackendRequired);
  app.get('/api/cnc-analysis/:id', cncBackendRequired);
  app.post('/api/cnc-analysis/:id/cancel', cncBackendRequired);
  app.get('/api/cnc-analysis/:id/mesh', cncBackendRequired);
  app.get('/api/cnc-analysis/:id/report', cncBackendRequired);

  // 任务工作记录聚合接口依赖 Go 后端的全部业务管理器；Node 回退后端明确返回 501，
  // 前端收到后会退回只展示格式转换记录。
  app.get('/api/work-records', (req, res) => {
    res.status(501).json({
      ok: false,
      code: 'E_WORK_RECORDS_BACKEND_REQUIRED',
      message: '当前使用 Node 回退后端，仅能显示格式转换记录；请运行 npm start 切换到默认 Go 后端查看全部工作记录。',
      hint: '完整任务工作记录需要聚合 Go 后端的拆分、打印风险与 CNC 制造分析记录。',
    });
  });

  // 移除一个尚未开始转换的上传文件（用户在队列中点“移除”时调用）。
  app.delete('/api/files/:id', (req, res) => {
    const record = manager.getFileRecord(req.params.id);
    if (!record) {
      return res.status(404).json({ ok: false, code: 'E_FILE_NOT_FOUND', message: '找不到对应的上传文件，可能已被移除或已过期。' });
    }
    const busy = manager.getHistory().some(
      (job) => job.fileId === record.id && (job.status === 'queued' || job.status === 'converting'),
    );
    if (busy) {
      return res.status(409).json({ ok: false, code: 'E_FILE_IN_USE', message: '该文件正在队列中或正在转换，暂时不能移除。' });
    }
    manager.removeFileRecord(record.id);
    res.json({ ok: true, removed: true });
  });

  /**
   * 导入 ZIP / RAR / 7Z 压缩包：先流式接收（≤200 MB），再在本机解包并逐项校验。
   * 包内文件会被登记为普通上传文件，随后走与单文件完全一致的转换队列。
   */
  app.post('/api/archive', (req, res, next) => {
    const name = sanitizeUploadName(req.query.name);
    const ext = extOf(name);
    if (!name || !ARCHIVE_EXTS.has(ext)) {
      req.resume();
      return res.status(415).json({
        ok: false,
        code: 'E_ARCHIVE_UNSUPPORTED',
        message: `不支持的压缩包类型「.${ext || '未知'}」。`,
        hint: '当前支持 ZIP、RAR、7Z 压缩包，单包不超过 200 MB，包内不超过 50 个文件。',
      });
    }
    const declared = Number(req.headers['content-length']);
    if (Number.isFinite(declared) && declared > MAX_FILE_BYTES) {
      req.resume();
      res.setHeader('Connection', 'close');
      res.status(413).json({
        ok: false,
        code: 'E_FILE_TOO_LARGE',
        message: `压缩包超过 ${MAX_FILE_MB} MB 上限，未写入本机磁盘。`,
        hint: ERROR_HINTS.E_FILE_TOO_LARGE,
      });
      res.once('finish', () => { try { req.destroy(); } catch { /* ignore */ } });
      return;
    }

    const archivePath = path.join(manager.tmpDir, `arc_${crypto.randomUUID()}.${ext}`);
    const writeStream = fs.createWriteStream(archivePath, { flags: 'wx' });
    let size = 0;
    let finished = false;

    const abortWith = (status, code, message, hint) => {
      if (finished) return;
      finished = true;
      try { writeStream.destroy(); } catch { /* ignore */ }
      fs.rm(archivePath, { force: true }, () => {});
      if (!res.headersSent) res.status(status).json({ ok: false, code, message, hint });
      req.resume();
    };

    req.on('data', (chunk) => {
      if (finished) return;
      size += chunk.length;
      if (size > MAX_FILE_BYTES) {
        abortWith(413, 'E_FILE_TOO_LARGE', `压缩包超过 ${MAX_FILE_MB} MB 上限，已停止接收。`, ERROR_HINTS.E_FILE_TOO_LARGE);
        return;
      }
      if (!writeStream.write(chunk)) {
        req.pause();
        writeStream.once('drain', () => { if (!finished) req.resume(); });
      }
    });
    req.on('end', () => { if (!finished) writeStream.end(); });
    req.on('aborted', () => abortWith(499, 'E_UPLOAD_ABORTED', '压缩包上传已中断，未保存。'));
    req.on('error', () => abortWith(400, 'E_UPLOAD_FAILED', '读取压缩包数据失败。'));
    writeStream.on('error', () => abortWith(500, 'E_UPLOAD_FAILED', '写入本地暂存文件失败，请检查磁盘空间与权限。'));
    writeStream.on('finish', () => {
      if (finished) return;
      finished = true;
      if (size === 0) {
        try { fs.rmSync(archivePath, { force: true }); } catch { /* ignore */ }
        return res.status(400).json({ ok: false, code: 'E_EMPTY_FILE', message: '压缩包内容为空，无法读取。' });
      }
      extractArchive({ archivePath, archiveName: name, manager })
        .then(({ files, rejected }) => {
          res.status(201).json({
            ok: true,
            archive: name,
            files: files.map((file) => manager.toPublicFile(file)),
            rejected,
            maxArchiveFiles: MAX_ARCHIVE_FILES,
          });
        })
        .catch((error) => next(error))
        .finally(() => {
          try { fs.rmSync(archivePath, { force: true }); } catch { /* ignore */ }
        });
    });
  });

  /* ----------------------------- 转换任务 ----------------------------- */

  app.post('/api/convert', (req, res, next) => {
    try {
      const fileIds = req.body?.fileIds;
      const jobs = manager.createJobs(fileIds, { unit: req.body?.unit });
      res.status(202).json({ ok: true, jobs });
    } catch (error) {
      next(error);
    }
  });

  // 取消单个未完成任务；排队中直接移除，转换中终止其独立子进程。
  app.post('/api/jobs/:id/cancel', (req, res, next) => {
    try {
      const job = manager.cancelJob(req.params.id);
      res.json({ ok: true, job });
    } catch (error) {
      next(error);
    }
  });

  // 取消整个批次（排队中 + 正在转换的任务）；已完成结果保留。
  app.post('/api/jobs/cancel-all', (req, res, next) => {
    try {
      const cancelled = manager.cancelAll();
      res.json({ ok: true, cancelled, queue: manager.getQueueState() });
    } catch (error) {
      next(error);
    }
  });

  app.get('/api/jobs', (req, res) => {
    res.setHeader('Cache-Control', 'no-store');
    res.json({ ok: true, jobs: manager.getHistory(), queue: manager.getQueueState() });
  });

  app.get('/api/jobs/:id', (req, res) => {
    const job = manager.getJob(req.params.id);
    if (!job) return res.status(404).json({ ok: false, code: 'E_JOB_NOT_FOUND', message: '找不到该任务工作记录。' });
    res.setHeader('Cache-Control', 'no-store');
    res.json({ ok: true, job });
  });

  app.get('/api/jobs/:id/download', (req, res) => {
    const job = manager.getJob(req.params.id);
    if (!job) return res.status(404).json({ ok: false, code: 'E_JOB_NOT_FOUND', message: '找不到该任务工作记录。' });
    const filePath = manager.getOutputPath(req.params.id);
    if (!filePath) {
      return res.status(410).json({
        ok: false,
        code: job.outputExpired ? 'E_OUTPUT_EXPIRED' : 'E_OUTPUT_NOT_READY',
        message: job.outputExpired ? '该输出文件已超过保留期并被自动清除，请重新转换。' : '转换尚未完成，暂时无法下载。',
      });
    }
    const asciiFallback = job.downloadName.replace(/[^\x20-\x7e]/g, '_').replace(/["\\]/g, '_') || 'model.stp';
    res.setHeader('Content-Type', 'model/step');
    res.setHeader('Content-Disposition', `attachment; filename="${asciiFallback}"; filename*=UTF-8''${encodeURIComponent(job.downloadName)}`);
    res.setHeader('Cache-Control', 'no-store');
    res.setHeader('X-Content-Type-Options', 'nosniff');
    const stream = fs.createReadStream(filePath);
    stream.on('error', () => { if (!res.headersSent) res.status(500).json({ ok: false, code: 'E_OUTPUT_READ', message: '读取输出文件失败。' }); else res.destroy(); });
    stream.pipe(res);
  });

  /**
   * 在系统文件管理器中定位已生成的 STEP 文件（对应需求 §4.4「打开输出位置」）。
   * 路径只能来自服务端查询结果，不接收任何用户传入的路径，避免任意命令/路径注入。
   */
  app.post('/api/jobs/:id/reveal', (req, res, next) => {
    try {
      const filePath = manager.getOutputPath(req.params.id);
      if (!filePath) {
        throw new ConversionError('E_OUTPUT_NOT_READY', '输出文件尚不可用，无法打开所在位置。', {
          status: 410,
          hint: '请等待转换完成，或重新转换后再试。',
        });
      }
      const platform = process.platform;
      let command;
      let args;
      if (platform === 'win32') {
        command = 'explorer';
        args = [`/select,${filePath}`];
      } else if (platform === 'darwin') {
        command = 'open';
        args = ['-R', filePath];
      } else {
        command = 'xdg-open';
        args = [path.dirname(filePath)];
      }
      const child = spawn(command, args, { shell: false, windowsHide: true, stdio: 'ignore' });
      child.on('error', () => { /* 桌面环境不可用时仍返回目录信息供界面展示 */ });
      child.unref?.();
      res.json({ ok: true, revealed: true, directory: path.dirname(filePath), platform });
    } catch (error) {
      next(error);
    }
  });

  /* ----------------------------- 事件流 ----------------------------- */

  app.get('/api/events', (req, res) => {
    res.setHeader('Content-Type', 'text/event-stream; charset=utf-8');
    res.setHeader('Cache-Control', 'no-cache, no-transform');
    res.setHeader('Connection', 'keep-alive');
    res.setHeader('X-Accel-Buffering', 'no');
    res.flushHeaders?.();
    res.write('retry: 2000\n\n');
    res.write(`data: ${JSON.stringify({ type: 'hello', queue: manager.getQueueState(), serverTime: Date.now() })}\n\n`);
    sseClients.add(res);
    const heartbeat = setInterval(() => {
      try { res.write(': keep-alive\n\n'); } catch { /* ignore */ }
    }, 20_000);
    heartbeat.unref?.();
    req.on('close', () => {
      clearInterval(heartbeat);
      sseClients.delete(res);
    });
  });

  /* ----------------------------- 隐私 / 清理 ----------------------------- */

  app.get('/api/security/posture', (req, res) => {
    const port = req.socket.localPort || 0;
    res.setHeader('Cache-Control', 'no-store');
    res.json({ ok: true, posture: buildPosture({ manager, port }) });
  });

  app.post('/api/maintenance/clear', (req, res) => {
    manager.clearAll();
    res.json({ ok: true, cleared: true, message: '本机上传、输出、临时文件与任务工作记录已全部清除。' });
  });

  app.get('/api/stats', (req, res) => {
    const history = manager.getHistory();
    res.json({
      ok: true,
      total: history.length,
      done: history.filter((job) => job.status === 'done').length,
      failed: history.filter((job) => job.status === 'error').length,
      queue: manager.getQueueState(),
      data: manager.getLocalDataSummary(),
    });
  });

  // API 404：不要落到 SPA fallback。
  app.use('/api', (req, res) => {
    res.status(404).json({ ok: false, code: 'E_NOT_FOUND', message: '接口不存在。' });
  });

  /* ----------------------------- 静态前端 ----------------------------- */

  const hasDist = fs.existsSync(path.join(DIST_DIR, 'index.html'));
  if (hasDist) {
    app.use(express.static(DIST_DIR, {
      index: false,
      etag: true,
      lastModified: true,
      setHeaders(res, filePath) {
        if (filePath.includes(`${path.sep}assets${path.sep}`)) {
          res.setHeader('Cache-Control', 'public, max-age=31536000, immutable');
        } else {
          res.setHeader('Cache-Control', 'no-cache');
        }
      },
    }));
  }
  app.get('*', (req, res, next) => {
    if (req.path.startsWith('/api/')) return next();
    if (!hasDist) {
      return res.status(503).type('text/plain; charset=utf-8').send('前端尚未构建：请先运行 npm run build，或使用 npm run dev 启动开发服务器。');
    }
    res.setHeader('Cache-Control', 'no-cache');
    res.sendFile(path.join(DIST_DIR, 'index.html'));
  });

  // 统一错误出口：绝不把内部堆栈返回给浏览器。
  // eslint-disable-next-line no-unused-vars
  app.use((error, req, res, next) => {
    if (res.headersSent) return res.destroy();
    if (error?.type === 'entity.parse.failed' || error?.type === 'entity.too.large') {
      return res.status(error.status || 400).json({ ok: false, code: 'E_BAD_REQUEST', message: '请求格式不正确或内容过大。' });
    }
    if (process.env.CX_DEBUG) console.error('[api]', error);
    if (error instanceof ConversionError) {
      return res.status(error.status || 400).json({ ok: false, code: error.code, message: error.message, hint: error.hint || ERROR_HINTS[error.code] || '' });
    }
    res.status(500).json(errorPayload(error));
  });

  app.locals.manager = manager;
  return app;
}

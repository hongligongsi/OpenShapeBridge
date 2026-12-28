import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { ConversionError } from './errors.mjs';
import { formatForFilename, extOf } from '../formats.mjs';
import { MAX_FILE_BYTES } from '../config.mjs';

const require = createRequire(import.meta.url);
const sevenBin = require('7zip-bin');
const { createExtractorFromData } = await import('node-unrar-js');

/** 需求 §12.3 / §22.2：压缩包内文件数量上限 50 个。 */
export const MAX_ARCHIVE_FILES = 50;
/** 解压炸弹防护：单个压缩包解出的总字节数上限（单文件仍受 200 MB 约束）。 */
/** 与 Go 版 MaxArchiveTotalBytes 一致：200 MB 单文件上限下放宽到 600 MB。 */
export const MAX_EXTRACTED_BYTES = 600 * 1024 * 1024;
/** 压缩包类型 → 格式名（与需求 §17.3 一致）。 */
export const ARCHIVE_EXTS = new Set(['zip', 'rar', '7z']);
const NESTED_ARCHIVE_EXTS = new Set(['zip', 'rar', '7z', 'tar', 'gz', 'bz2', 'xz']);
const EXTRACT_TIMEOUT_MS = 120_000;

/** 校验压缩包内条目路径，阻止 ../ 与绝对路径穿越。 */
function safeEntryName(rawName) {
  const name = String(rawName || '').replace(/\\/g, '/').replace(/^\.\//, '');
  if (!name || name.startsWith('/') || name.includes(':/') || name.split('/').some((part) => part === '..' || part === '.')) {
    throw new ConversionError('E_ARCHIVE_UNSAFE_PATH', '压缩包包含不安全的文件路径，已拒绝处理。', {
      hint: '请重新打包，确保包内不含相对上级目录或绝对路径。',
    });
  }
  return name;
}

/** 运行 7za 并限制执行时间；返回 stdout / stderr / 退出码。 */
function run7za(args, timeoutMs = EXTRACT_TIMEOUT_MS) {
  return new Promise((resolve, reject) => {
    let child;
    try {
      child = spawn(sevenBin.path7za, args, {
        shell: false,
        windowsHide: true,
        stdio: ['ignore', 'pipe', 'pipe'],
      });
    } catch (error) {
      reject(new ConversionError('E_ARCHIVE_ENGINE', '无法启动本机 ZIP/7Z 解包组件。', { status: 500 }));
      return;
    }
    let stdout = '';
    let stderr = '';
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      try { child.kill('SIGKILL'); } catch { /* ignore */ }
      reject(new ConversionError('E_ARCHIVE_TIMEOUT', '压缩包读取超时，可能文件过大或已损坏。', {
        hint: '请精简压缩包内容后重试。',
      }));
    }, timeoutMs);
    child.stdout.on('data', (chunk) => { stdout += chunk.toString('utf8').slice(0, 2 * 1024 * 1024); });
    child.stderr.on('data', (chunk) => { stderr += chunk.toString('utf8').slice(-8192); });
    child.on('error', () => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      reject(new ConversionError('E_ARCHIVE_ENGINE', '无法启动本机 ZIP/7Z 解包组件。', { status: 500 }));
    });
    child.on('close', (code) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve({ code, stdout, stderr });
    });
  });
}

/**
 * 解析 `7za l -slt -ba` 的技术清单输出。
 * 注意：该输出在条目之间没有空行，甚至可能出现 `Offset = 0Path = ...` 的紧邻形式，
 * 因此以 `Path = ` 作为条目边界切分，再解析紧随其后的字段块。
 */
function parse7zList(output) {
  const text = output.replace(/\r\n/g, '\n');
  const entries = [];
  for (const chunk of text.split('Path = ').slice(1)) {
    const nl = chunk.indexOf('\n');
    const name = (nl >= 0 ? chunk.slice(0, nl) : chunk).trim();
    if (!name) continue;
    const fields = {};
    if (nl >= 0) {
      for (const line of chunk.slice(nl + 1).split('\n')) {
        const eq = line.indexOf(' = ');
        if (eq > 0) fields[line.slice(0, eq).trim()] = line.slice(eq + 3).trim();
      }
    }
    entries.push({
      name: safeEntryName(name),
      folder: fields.Folder === '+',
      size: Number(fields.Size) || 0,
      encrypted: fields.Encrypted === '+',
    });
  }
  return entries;
}

/** 统一校验文件清单：加密、嵌套压缩包、数量、单文件大小、总大小、扩展名。 */
function validateEntries(entries) {
  const fileEntries = entries.filter((entry) => !entry.folder);
  if (fileEntries.length === 0) {
    throw new ConversionError('E_ARCHIVE_EMPTY', '压缩包内没有可转换的文件。', {
      hint: '请确认压缩包中包含 STL、IGES 或其他受支持的模型文件。',
    });
  }
  if (fileEntries.some((entry) => entry.encrypted)) {
    throw new ConversionError('E_ARCHIVE_ENCRYPTED', '压缩包已加密或包含加密条目，无法读取，请检查文件是否设有密码。', {
      hint: '首期不支持加密压缩包，请解压后再单独上传模型文件。',
    });
  }
  if (fileEntries.length > MAX_ARCHIVE_FILES) {
    throw new ConversionError('E_ARCHIVE_TOO_MANY_FILES', `压缩包内共有 ${fileEntries.length} 个文件，超过 ${MAX_ARCHIVE_FILES} 个上限。`, {
      hint: '请精简压缩包内容，或解压后分批上传。',
    });
  }
  let total = 0;
  for (const entry of fileEntries) {
    const ext = extOf(entry.name);
    if (NESTED_ARCHIVE_EXTS.has(ext)) {
      throw new ConversionError('E_ARCHIVE_NESTED', '压缩包内包含嵌套压缩包，当前不支持递归解压。', {
        hint: '请先解压嵌套包，再单独上传其中的模型文件。',
      });
    }
    if (entry.size > MAX_FILE_BYTES) {
      throw new ConversionError('E_FILE_TOO_LARGE', `压缩包内「${path.basename(entry.name)}」超过单文件 ${MAX_FILE_BYTES / 1024 / 1024} MB 上限。`, {
        hint: '请压缩或拆分该模型后重试。',
      });
    }
    total += entry.size;
    if (total > MAX_EXTRACTED_BYTES) {
      throw new ConversionError('E_ARCHIVE_TOO_LARGE', `压缩包解压后的总大小超过 ${MAX_EXTRACTED_BYTES / 1024 / 1024} MB 安全上限。`, {
        hint: '请分批打包后上传。',
      });
    }
  }
  return fileEntries;
}

/** 把解压得到的内容登记为本机上传文件，返回 { files, rejected }。 */
function registerExtracted(manager, items, archiveName) {
  const files = [];
  const rejected = [];
  items.forEach((item, index) => {
    const displayName = `${path.basename(item.name)}`;
    const format = formatForFilename(displayName);
    if (!format) {
      rejected.push({ name: displayName, size: item.size, code: 'E_UNSUPPORTED_FORMAT', reason: `压缩包内不支持 .${extOf(displayName) || '未知'} 格式` });
      return;
    }
    if (item.size === 0) {
      rejected.push({ name: displayName, size: 0, code: 'E_EMPTY_FILE', reason: '压缩包内该文件为空，没有可转换的几何数据' });
      return;
    }
    if (item.size > MAX_FILE_BYTES) {
      rejected.push({ name: displayName, size: item.size, code: 'E_FILE_TOO_LARGE', reason: `超过单文件 ${MAX_FILE_BYTES / 1024 / 1024} MB 上限` });
      return;
    }
    const id = crypto.randomUUID();
    const finalPath = path.join(manager.uploadsDir, `${id}.${extOf(displayName)}`);
    fs.writeFileSync(finalPath, item.data);
    const record = manager.registerFile({
      id,
      name: displayName,
      ext: extOf(displayName),
      formatKey: format.key,
      formatLabel: format.label,
      size: item.size,
      sha256: crypto.createHash('sha256').update(item.data).digest('hex'),
      inputPath: finalPath,
      createdAt: Date.now(),
      sourceArchive: archiveName,
    });
    files.push(record);
  });
  return { files, rejected };
}

/** 用 7za 处理 ZIP / 7Z。 */
async function extractWith7za(archivePath, archiveName, manager, ext) {
  const listing = await run7za(['l', '-slt', '-ba', archivePath], 30_000);
  if (listing.code !== 0 || !listing.stdout.includes('Path =')) {
    throw new ConversionError('E_ARCHIVE_CORRUPTED', '压缩包无法读取，请检查文件是否损坏、设有密码或格式不受支持。', {
      hint: '可尝试重新打包为标准 ZIP 或 7Z 格式后上传。',
    });
  }
  const entries = parse7zList(listing.stdout);
  const fileEntries = validateEntries(entries);
  const stagingDir = path.join(manager.tmpDir, `arc_${crypto.randomBytes(6).toString('hex')}`);
  fs.mkdirSync(stagingDir, { recursive: true });
  try {
    const extraction = await run7za(['x', '-y', '-bd', `-o${stagingDir}`, archivePath]);
    if (extraction.code !== 0) {
      throw new ConversionError('E_ARCHIVE_CORRUPTED', '压缩包解压失败，文件可能已损坏或包含不支持的压缩算法。', {
        hint: '请重新打包后重试；首期不支持加密压缩包。',
      });
    }
    const items = fileEntries.map((entry) => {
      const target = path.join(stagingDir, ...entry.name.split('/'));
      if (!fs.existsSync(target)) {
        throw new ConversionError('E_ARCHIVE_CORRUPTED', `压缩包内缺少文件「${path.basename(entry.name)}」，可能已损坏。`);
      }
      const data = fs.readFileSync(target);
      return { name: entry.name, size: data.length, data };
    });
    return registerExtracted(manager, items, archiveName);
  } finally {
    try { fs.rmSync(stagingDir, { recursive: true, force: true }); } catch { /* ignore */ }
  }
}

/** 用纯 JS 的 node-unrar-js 处理 RAR（RAR3 / RAR5，仅解压，不生成 RAR）。 */
async function extractRar(archivePath, archiveName, manager) {
  const buffer = fs.readFileSync(archivePath);
  let extractor;
  try {
    extractor = await createExtractorFromData({ data: buffer.buffer.slice(buffer.byteOffset, buffer.byteOffset + buffer.byteLength) });
  } catch {
    throw new ConversionError('E_ARCHIVE_CORRUPTED', 'RAR 压缩包无法读取，请检查文件是否损坏或设有密码。', {
      hint: '首期不支持加密或分卷 RAR，请解压后单独上传。',
    });
  }
  let entries;
  try {
    entries = [...extractor.getFileList().fileHeaders].map((header) => ({
      name: safeEntryName(header.name),
      folder: !!header.flags.directory,
      size: header.unpSize || 0,
      encrypted: !!header.flags.encrypted,
    }));
  } catch {
    throw new ConversionError('E_ARCHIVE_CORRUPTED', 'RAR 目录信息无法解析，文件可能已损坏或已加密。');
  }
  const fileEntries = validateEntries(entries);
  let extracted;
  try {
    extracted = extractor.extract();
  } catch {
    throw new ConversionError('E_ARCHIVE_CORRUPTED', 'RAR 解压失败，文件可能已损坏或设有密码。');
  }
  const byName = new Map();
  try {
    for (const arcFile of extracted.files) {
      if (arcFile.extraction) byName.set(safeEntryName(arcFile.fileHeader.name), arcFile.extraction);
    }
  } catch {
    throw new ConversionError('E_ARCHIVE_CORRUPTED', 'RAR 解压过程中出错，文件可能已损坏或已加密。');
  }
  const items = fileEntries.map((entry) => {
    const data = byName.get(entry.name);
    if (!data) throw new ConversionError('E_ARCHIVE_CORRUPTED', `RAR 中缺少文件「${path.basename(entry.name)}」。`);
    return { name: entry.name, size: data.length, data };
  });
  return registerExtracted(manager, items, archiveName);
}

/**
 * 解包一个已落盘的压缩包，并把其中受支持的文件登记为本机上传文件。
 *
 * @param {{ archivePath: string, archiveName: string, manager: import('../job-manager.mjs').JobManager }} options
 * @returns {Promise<{ files: object[], rejected: object[] }>}
 */
export async function extractArchive({ archivePath, archiveName, manager }) {
  const ext = extOf(archiveName);
  if (!ARCHIVE_EXTS.has(ext)) {
    throw new ConversionError('E_ARCHIVE_UNSUPPORTED', `不支持的压缩包格式「.${ext || '未知'}」。`, {
      status: 415,
      hint: '当前支持 ZIP、RAR、7Z 压缩包。',
    });
  }
  if (ext === 'rar') return extractRar(archivePath, archiveName, manager);
  return extractWith7za(archivePath, archiveName, manager, ext);
}

import fs from 'node:fs';
import crypto from 'node:crypto';
import { ConversionError } from './errors.mjs';

/**
 * 以流式方式校验生成的 STEP 文件：不把几百 MB 的文件一次性读进内存。
 * 检查项：ISO-10303-21 头尾、DATA 段、ADVANCED_FACE 数量，以及实体/曲面表示类型。
 *
 * @param {string} filePath
 * @param {{ code?: string }} [options]
 */
export function verifyStepFile(filePath, options = {}) {
  const code = options.code || 'E_STEP_VERIFY';
  const stat = fs.statSync(filePath);
  if (!stat.isFile() || stat.size < 200) {
    throw new ConversionError(code, '生成的 STEP 文件为空或不完整。');
  }
  const fd = fs.openSync(filePath, 'r');
  const chunk = Buffer.allocUnsafe(1024 * 1024);
  const overlap = 96;
  const patterns = {
    face: /ADVANCED_FACE\s*\(/g,
    manifoldSolid: /MANIFOLD_SOLID_BREP\s*\(/g,
    closedShell: /CLOSED_SHELL\s*\(/g,
    openShell: /OPEN_SHELL\s*\(/g,
    surfaceModel: /SHELL_BASED_SURFACE_MODEL\s*\(/g,
  };
  const counts = { face: 0, manifoldSolid: 0, closedShell: 0, openShell: 0, surfaceModel: 0 };
  let head = '';
  let tail = '';
  let position = 0;
  try {
    for (;;) {
      const read = fs.readSync(fd, chunk, 0, chunk.length, position);
      if (read <= 0) break;
      const text = chunk.toString('utf8', 0, read);
      if (position === 0) head = text.slice(0, 4096);
      const window = tail + text;
      for (const [name, re] of Object.entries(patterns)) {
        re.lastIndex = 0;
        let m;
        while ((m = re.exec(window)) !== null) {
          // 只统计“在本次新读入的文本里才结束”的匹配，避免 overlap 区域被重复计数；
          // 若关键字恰好在块边界被截断，它的结尾落在新文本中，仍会被正确计入。
          if (m.index + m[0].length > tail.length) counts[name]++;
        }
      }
      tail = window.slice(-overlap);
      position += read;
    }
  } finally {
    fs.closeSync(fd);
  }
  const tailText = tail;

  const hasHeader = head.includes('ISO-10303-21;') && head.includes('HEADER;') && head.includes('DATA;');
  const hasTrailer = tailText.includes('END-ISO-10303-21;');
  const closed = counts.manifoldSolid > 0 && counts.closedShell > 0;
  const surface = counts.surfaceModel > 0 || counts.openShell > 0;
  if (!hasHeader || !hasTrailer || counts.face === 0 || (!closed && !surface)) {
    throw new ConversionError(code, '生成的 STEP 文件未通过完整性校验，已阻止交付半成品。', {
      hint: '请重试；若仍失败，请尝试在建模软件中修复或简化模型。',
    });
  }
  return {
    ok: true,
    bytes: stat.size,
    faces: counts.face,
    closed,
    representation: closed ? 'solid' : 'surface',
    surfaceModels: counts.surfaceModel,
    openShells: counts.openShell,
  };
}

/** 计算文件 SHA-256（流式）。 */
export function sha256File(filePath) {
  const hash = crypto.createHash('sha256');
  const fd = fs.openSync(filePath, 'r');
  const chunk = Buffer.allocUnsafe(1024 * 1024);
  let pos = 0;
  try {
    for (;;) {
      const read = fs.readSync(fd, chunk, 0, chunk.length, pos);
      if (read <= 0) break;
      hash.update(chunk.subarray(0, read));
      pos += read;
    }
  } finally {
    fs.closeSync(fd);
  }
  return hash.digest('hex');
}

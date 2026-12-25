import type { FormatKey } from '../types';

/** 1536 → "1.5 KB"；用于文件大小、缓存占用等展示。 */
export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes)) return '—';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  const units = ['KB', 'MB', 'GB'];
  let value = bytes / 1024;
  let unit = units[0];
  for (let i = 1; i < units.length && value >= 1024; i++) {
    value /= 1024;
    unit = units[i];
  }
  const digits = value >= 100 ? 0 : value >= 10 ? 1 : 2;
  return `${value.toFixed(digits)} ${unit}`;
}

/** 毫秒 → 适合中文界面的时长。 */
export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—';
  if (ms < 1000) return `${Math.max(1, Math.round(ms))} 毫秒`;
  const seconds = ms / 1000;
  if (seconds < 60) return `${seconds.toFixed(seconds < 10 ? 1 : 0)} 秒`;
  const minutes = Math.floor(seconds / 60);
  const rest = Math.round(seconds % 60);
  return `${minutes} 分 ${String(rest).padStart(2, '0')} 秒`;
}

/** 时间戳 → "12月25日 12:30"；跨年时附带年份。 */
export function formatDateTime(timestamp: number | null | undefined): string {
  if (!timestamp) return '—';
  const date = new Date(timestamp);
  const now = new Date();
  const base = `${date.getMonth() + 1}月${date.getDate()}日 ${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`;
  return date.getFullYear() === now.getFullYear() ? base : `${date.getFullYear()}年${base}`;
}

/** 记录页用的完整时间。 */
export function formatFullDateTime(timestamp: number | null | undefined): string {
  if (!timestamp) return '—';
  const d = new Date(timestamp);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`;
}

/** 缩短哈希用于列表展示。 */
export function shortHash(hash: string | null | undefined, length = 10): string {
  if (!hash) return '—';
  return hash.length > length + 1 ? `${hash.slice(0, length)}…` : hash;
}

export function extOf(name: string): string {
  const index = name.lastIndexOf('.');
  return index > 0 ? name.slice(index + 1).toLowerCase() : '';
}

export function stripExt(name: string): string {
  const index = name.lastIndexOf('.');
  return index > 0 ? name.slice(0, index) : name;
}

/** 格式徽标的色调分类，CSS 中用 data-tone 选择。 */
export function formatTone(key: FormatKey | string): string {
  switch (key) {
    case 'STL': return 'stl';
    case 'IGES': return 'iges';
    case 'STEP': return 'step';
    case '3DM': return 'rhino';
    case 'SLDPRT':
    case 'SLDASM': return 'solidworks';
    case 'PRT': return 'prt';
    case 'X_T': return 'parasolid';
    case 'JT': return 'jt';
    case 'SAT': return 'sat';
    default: return 'stl';
  }
}

/** 32 位哈希（FNV-1a），用于给列表项生成稳定的装饰性渐变序号。 */
export function hashHue(text: string): number {
  let hash = 2166136261;
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return Math.abs(hash);
}

/**
 * 二进制 STL 的三角面数可以直接从前 84 字节读出，无需读取整个文件。
 * 对 ASCII STL 返回 undefined（真正的数量在服务端解析后给出）。
 */
export async function quickBinaryStlTriangles(file: File): Promise<number | undefined> {
  try {
    if (file.size < 84) return undefined;
    const head = await file.slice(0, 84).arrayBuffer();
    const view = new DataView(head);
    const count = view.getUint32(80, true);
    if (84 + count * 50 === file.size) return count;
  } catch {
    /* 忽略预览信息失败 */
  }
  return undefined;
}

/** 通过临时 <a> 触发同源下载（由服务端设置 Content-Disposition 文件名）。 */
export function triggerDownload(url: string): void {
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  setTimeout(() => anchor.remove(), 500);
}

/** 复制文本到剪贴板；不支持时返回 false。 */
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

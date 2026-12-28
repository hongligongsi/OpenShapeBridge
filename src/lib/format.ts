import type { FormatKey } from '../types';
import { authUrl } from './deploy';

/**
 * format.ts 是前端的纯函数工具箱：格式化展示、文件名处理、格式色调、两个轻量 I/O。
 *
 * 这里的函数都是无副作用的（除了最后两个触发浏览器行为的 triggerDownload / copyText），
 * 不依赖 React，可以在任何地方调用，也最容易单测。
 * 所有格式化函数对 null / undefined / NaN 都返回占位符「—」而不是抛错——
 * 它们直接出现在 JSX 里，一个坏数据不该让整页崩掉。
 */

/**
 * 把字节数格式化成人类可读的体积。
 *
 * 1536 → "1.5 KB"；1048576 → "1.0 MB"。用于文件大小、缓存占用等展示。
 * 小数位数随量级递减（<10 两位、<100 一位、≥100 零位），保证字符串长度稳定、列表对齐。
 *
 * @param bytes 字节数；null / undefined / NaN 返回「—」
 * @returns 带单位的字符串，单位在 B / KB / MB / GB 中自动选择
 */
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

/**
 * 把毫秒时长格式化成适合中文界面的文案。
 *
 * 三档：<1 秒显示「N 毫秒」（至少 1，避免「0 毫秒」）；<60 秒显示「N 秒」；否则「M 分 SS 秒」。
 *
 * @param ms 毫秒数；null / undefined / NaN 返回「—」
 */
export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—';
  if (ms < 1000) return `${Math.max(1, Math.round(ms))} 毫秒`;
  const seconds = ms / 1000;
  if (seconds < 60) return `${seconds.toFixed(seconds < 10 ? 1 : 0)} 秒`;
  const minutes = Math.floor(seconds / 60);
  const rest = Math.round(seconds % 60);
  return `${minutes} 分 ${String(rest).padStart(2, '0')} 秒`;
}

/**
 * 把毫秒时间戳格式化成列表用的短时间："12月25日 12:30"。
 * 与当前年份不同时附带年份（"2025年12月25日 12:30"），避免跨年记录让人误以为是今年的。
 *
 * @param timestamp 毫秒时间戳；0 / null / undefined 返回「—」
 */
export function formatDateTime(timestamp: number | null | undefined): string {
  if (!timestamp) return '—';
  const date = new Date(timestamp);
  const now = new Date();
  const base = `${date.getMonth() + 1}月${date.getDate()}日 ${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`;
  return date.getFullYear() === now.getFullYear() ? base : `${date.getFullYear()}年${base}`;
}

/**
 * 把毫秒时间戳格式化成完整时间 "2026-12-25 12:30:45"，作为短时间的 title 提示（鼠标悬停时显示）。
 *
 * @param timestamp 毫秒时间戳；0 / null / undefined 返回「—」
 */
export function formatFullDateTime(timestamp: number | null | undefined): string {
  if (!timestamp) return '—';
  const d = new Date(timestamp);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`;
}

/**
 * 把 SHA-256 之类的长哈希截短用于列表展示："a1b2c3d4e5…"。
 *
 * @param hash 完整哈希；空值返回「—」
 * @param length 保留的前缀长度，默认 10。只有哈希明显更长（多出至少 2 个字符）时才截断并加省略号
 */
export function shortHash(hash: string | null | undefined, length = 10): string {
  if (!hash) return '—';
  return hash.length > length + 1 ? `${hash.slice(0, length)}…` : hash;
}

/**
 * 返回文件名的扩展名（小写、不含点）。无扩展名或以点开头（如 ".gitignore"）时返回空串。
 * 用 lastIndexOf 而不是 split('.')：文件名本身可能含点（"model.v2.stl"）。
 */
export function extOf(name: string): string {
  const index = name.lastIndexOf('.');
  return index > 0 ? name.slice(index + 1).toLowerCase() : '';
}

/**
 * 去掉文件名的最后一个扩展名（"model.v2.stl" → "model.v2"）。无扩展名时原样返回。
 * 用于拼装输出文件名：stripExt(源名) + '.' + 输出扩展名。
 */
export function stripExt(name: string): string {
  const index = name.lastIndexOf('.');
  return index > 0 ? name.slice(0, index) : name;
}

/**
 * 把格式 Key 映射成格式徽标的色调名。CSS 里用 `[data-tone="iges"]` 之类选择器定义每种格式的颜色。
 * 未知格式（将来新增但还没配色的）回落到 STL 的颜色，不会没有颜色。
 */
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
    case 'OBJ':
    case 'PLY':
    case '3MF':
    case 'GLB':
    case 'GLTF': return 'mesh';
    case 'IFC': return 'bim';
    case 'DWG':
    case 'DXF': return 'drawing';
    default: return 'stl';
  }
}

/**
 * FNV-1a 32 位哈希，返回非负整数。用于给列表项生成稳定的装饰性渐变序号——
 * 同样的文本永远得到同样的数字，刷新页面不会变色。
 * 不是加密用途，只求分布均匀。Math.imul 保证 32 位乘法不溢出成浮点。
 */
export function hashHue(text: string): number {
  let hash = 2166136261;
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return Math.abs(hash);
}

/**
 * 只读二进制 STL 的前 84 字节，瞬间得出三角面数，用于在上传前拦截超密网格。
 *
 * 二进制 STL 布局固定：80 字节头 + uint32 面数（偏移 80）+ n × 50 字节。
 * 所以「84 + 面数 × 50 === 文件大小」成立时就能确定它是二进制 STL 且面数可信；
 * 不成立说明是 ASCII STL（或损坏文件），返回 undefined 让服务端去解析真实面数。
 * 这避免了对一个 200 MB 的文件做完整读取只为数一下面数。
 *
 * @param file 用户选择的文件
 * @returns 三角面数；无法快速判定时返回 undefined（调用方不要把它当成 0）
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

/**
 * 通过临时 <a> 触发同源下载。文件名由服务端 Content-Disposition 决定，这里不设 download 属性。
 * 用完延迟移除节点：部分浏览器在 click 之后立刻移除 <a> 会取消下载。
 *
 * 服务器模式下经 authUrl 附带 ?token=（直接导航无法带请求头，服务端按查询参数校验）。
 *
 * @param url 同源的下载地址（/api/jobs/:id/download）
 */
export function triggerDownload(url: string): void {
  const anchor = document.createElement('a');
  anchor.href = authUrl(url);
  anchor.rel = 'noopener';
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  setTimeout(() => anchor.remove(), 500);
}

/**
 * 复制文本到系统剪贴板。
 *
 * @returns 成功为 true。浏览器不支持 Clipboard API、或用户拒绝权限、或页面不在安全上下文
 *          （非 https / 非 localhost）时返回 false，调用方据此提示「请手动复制」。
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

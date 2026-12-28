/**
 * 极简 ZIP 打包器（仅 Store，不压缩）。
 *
 * 为什么不用 fflate（项目里已经有）或 JSZip：
 *   STEP 是文本格式，本身已足够大；用户要的只是「一个包」而不是「更小的包」，
 *   不压缩反而省掉 CPU 时间，解压也更快。Store 模式的 ZIP 格式简单到可以在 100 行内手写，
 *   不值得为此多带一个运行时依赖（fflate 只在 e2e 测试脚本里用来构造测试用的 zip）。
 *
 * 产出的 ZIP 结构（三段顺序拼接）：
 *   [本地文件头 + 数据] × N   每个条目一段
 *   [中央目录条目] × N         每个条目一条，记录它在文件中的偏移
 *   [中央目录结束记录]         一条，告诉解压软件目录在哪、有几个条目
 *
 * 文件名用 UTF-8 并置通用标志位（bit 11），中文文件名在 Windows / macOS / Linux 上都能正确显示。
 * 所有整数用小端写入（DataView 的 littleEndian 参数恒为 true），这是 ZIP 规范的要求。
 *
 * 没有实现的东西（不需要）：压缩（Deflate）、分卷、ZIP64（>4 GB）、目录条目、注释。
 */

// CRC-32 查找表：标准多项式 0xEDB88320（反转形式）。初始化一次，之后每个字节查一次表。
const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    table[n] = c >>> 0;
  }
  return table;
})();

/**
 * 计算一段字节的 CRC-32 校验值。ZIP 的每个条目都要带 CRC，解压软件用它验证完整性。
 * 初值与终值各异或 0xFFFFFFFF 是 CRC-32 的标准做法；`>>> 0` 保证结果是无符号 32 位。
 */
function crc32(data: Uint8Array): number {
  let crc = 0xffffffff;
  for (let i = 0; i < data.length; i++) crc = CRC_TABLE[(crc ^ data[i]) & 0xff] ^ (crc >>> 8);
  return (crc ^ 0xffffffff) >>> 0;
}

/**
 * 把 Date 转成 ZIP 使用的 DOS 时间/日期两个 16 位字段。
 * DOS 格式的限制：年份从 1980 起（更早的年份被夹到 1980），秒精度为 2 秒。
 * 用本地时区而不是 UTC——用户解压后看到的修改时间应与本地直觉一致。
 */
function dosDateTime(date: Date): { time: number; date: number } {
  const year = Math.max(1980, date.getFullYear());
  return {
    time: (date.getHours() << 11) | (date.getMinutes() << 5) | Math.floor(date.getSeconds() / 2),
    date: ((year - 1980) << 9) | ((date.getMonth() + 1) << 5) | date.getDate(),
  };
}

const encoder = new TextEncoder();

/** ZIP 里的一个条目：文件名（可含中文）与原始字节。 */
import { authHeaders } from './deploy';

export interface ZipEntry {
  name: string;
  data: Uint8Array;
}

/**
 * 将若干条目打成 ZIP Blob。全部在内存中完成——本软件的输出受单文件 200 MB 限制，
 * 一次打包几个文件对浏览器内存来说完全可控。
 *
 * @param entries 要打包的条目，顺序即 ZIP 内的顺序
 * @returns 可直接用于下载的 Blob（type: application/zip）
 */
export function buildZip(entries: ZipEntry[]): Blob {
  const parts: Uint8Array[] = [];   // 本地文件头 + 数据
  const central: Uint8Array[] = []; // 中央目录条目
  const stamp = dosDateTime(new Date());
  let offset = 0;                   // 下一条目在 ZIP 中的起始偏移，中央目录要记录它

  for (const entry of entries) {
    const nameBytes = encoder.encode(entry.name);
    const crc = crc32(entry.data);
    const size = entry.data.length;

    // 本地文件头（30 字节固定 + 文件名）。各字段偏移见 ZIP 规范 APPNOTE 的 "Local file header"。
    const local = new Uint8Array(30 + nameBytes.length);
    const lv = new DataView(local.buffer);
    lv.setUint32(0, 0x04034b50, true);   // 签名 "PK\x03\x04"
    lv.setUint16(4, 20, true);           // 解压所需最低版本 2.0
    lv.setUint16(6, 0x0800, true);       // 通用标志位：bit 11 = 文件名是 UTF-8
    lv.setUint16(8, 0, true);            // 压缩方法 0 = Store
    lv.setUint16(10, stamp.time, true);
    lv.setUint16(12, stamp.date, true);
    lv.setUint32(14, crc, true);
    lv.setUint32(18, size, true);        // 压缩后大小（Store 模式下等于原大小）
    lv.setUint32(22, size, true);        // 原大小
    lv.setUint16(26, nameBytes.length, true);
    lv.setUint16(28, 0, true);           // 扩展字段长度
    local.set(nameBytes, 30);

    parts.push(local, entry.data);

    // 中央目录条目（46 字节固定 + 文件名）：内容基本是本地头的复制，外加「本地头在文件中的偏移」。
    const cd = new Uint8Array(46 + nameBytes.length);
    const cv = new DataView(cd.buffer);
    cv.setUint32(0, 0x02014b50, true);   // 签名 "PK\x01\x02"
    cv.setUint16(4, 20, true);           // 制作方版本
    cv.setUint16(6, 20, true);           // 解压所需版本
    cv.setUint16(8, 0x0800, true);       // UTF-8 标志
    cv.setUint16(10, 0, true);           // Store
    cv.setUint16(12, stamp.time, true);
    cv.setUint16(14, stamp.date, true);
    cv.setUint32(16, crc, true);
    cv.setUint32(20, size, true);
    cv.setUint32(24, size, true);
    cv.setUint16(28, nameBytes.length, true);
    cv.setUint16(30, 0, true);           // 扩展字段长度
    cv.setUint16(32, 0, true);           // 文件注释长度
    cv.setUint16(34, 0, true);           // 磁盘号
    cv.setUint16(36, 0, true);           // 内部属性
    cv.setUint32(38, 0, true);           // 外部属性
    cv.setUint32(42, offset, true);      // 本地文件头的偏移 ← 解压软件靠它定位
    cd.set(nameBytes, 46);
    central.push(cd);

    offset += local.length + size;
  }

  // 中央目录结束记录（EOCD，固定 22 字节）：解压软件从文件末尾倒着找到它，再据此找到中央目录。
  const centralSize = central.reduce((sum, part) => sum + part.length, 0);
  const end = new Uint8Array(22);
  const ev = new DataView(end.buffer);
  ev.setUint32(0, 0x06054b50, true);     // 签名 "PK\x05\x06"
  ev.setUint16(4, 0, true);              // 当前磁盘号
  ev.setUint16(6, 0, true);              // 中央目录所在磁盘号
  ev.setUint16(8, entries.length, true); // 本磁盘上的条目数
  ev.setUint16(10, entries.length, true); // 总条目数
  ev.setUint32(12, centralSize, true);   // 中央目录大小
  ev.setUint32(16, offset, true);        // 中央目录起始偏移
  ev.setUint16(20, 0, true);             // 注释长度

  return new Blob([...parts, ...central, end] as BlobPart[], { type: 'application/zip' });
}

/**
 * 逐个取回同源输出文件并打包下载。
 *
 * 串行而非并行 fetch：与本机服务的连接数有限（通常 6 个），并行反而让单个文件更慢；
 * 而且串行能保证 ZIP 内的顺序与用户在列表里看到的顺序一致。
 *
 * 同名文件自动加 " (2)"、" (3)" 后缀（扩展名之前），避免在压缩包内互相覆盖——
 * 用户把 "a.stl" 和另一个目录的 "a.stl" 一起转，输出都叫 "a.stp"，不加区分会丢一个。
 *
 * @param items 要打包的文件：name 是 ZIP 内的文件名，url 是同源下载地址
 * @param zipName 浏览器保存时显示的压缩包名
 * @throws 任一文件 fetch 失败（非 2xx）时抛出 Error，由调用方提示用户
 */
export async function downloadOutputsAsZip(items: { name: string; url: string }[], zipName: string): Promise<void> {
  const entries: ZipEntry[] = [];
  const used = new Set<string>();
  for (const item of items) {
    const response = await fetch(item.url, { headers: authHeaders() });
    if (!response.ok) throw new Error(`读取「${item.name}」的输出失败（HTTP ${response.status}）`);
    const data = new Uint8Array(await response.arrayBuffer());
    // 避免同名文件在压缩包内互相覆盖
    let name = item.name;
    let seq = 2;
    while (used.has(name.toLowerCase())) {
      const dot = item.name.lastIndexOf('.');
      name = dot > 0 ? `${item.name.slice(0, dot)} (${seq})${item.name.slice(dot)}` : `${item.name} (${seq})`;
      seq++;
    }
    used.add(name.toLowerCase());
    entries.push({ name, data });
  }
  const blob = buildZip(entries);
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = zipName;
  anchor.style.display = 'none';
  document.body.appendChild(anchor);
  anchor.click();
  setTimeout(() => {
    anchor.remove();
    URL.revokeObjectURL(url);
  }, 1500);
}

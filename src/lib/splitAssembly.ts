/**
 * 解析装配体拆分产物 assembly.bin（OSBPART1）。
 *
 * 格式（小端）：
 *   magic     8 字节  "OSBPART1"
 *   partCount uint32
 *   每个零件：index uint32 + triCount uint32 + coords float32 × triCount × 9
 *
 * 坐标是模型原始坐标系（mm），一个零件一个 Float32Array，供 Three.js 直接建 BufferGeometry。
 * 与后端 go-backend/internal/engine/split_assembly.go 的写出逻辑一一对应。
 */
export interface SplitAssemblyPart {
  /** 零件序号（1 起，与 SplitPart.index 对齐）。 */
  index: number;
  /** 扁平三角面坐标（每面 3 顶点 × xyz）。 */
  positions: Float32Array;
  /** 三角面数。 */
  triangles: number;
}

export interface SplitAssemblyData {
  parts: SplitAssemblyPart[];
}

const MAGIC = 'OSBPART1';
/** 防御性上限：拆分引擎单次最多 2000 个零件，这里放宽到 5000 以免误伤。 */
const MAX_PARTS = 5000;

/** 解析 OSBPART1；数据损坏时抛出可展示的中文错误。 */
export function parseSplitAssembly(buffer: ArrayBuffer): SplitAssemblyData {
  if (buffer.byteLength < 12) throw new Error('整体装配体网格数据不完整');
  const magic = new TextDecoder().decode(new Uint8Array(buffer, 0, 8));
  if (magic !== MAGIC) throw new Error('整体装配体网格格式无效');
  const view = new DataView(buffer);
  const partCount = view.getUint32(8, true);
  if (partCount === 0) throw new Error('整体装配体网格中没有零件');
  if (partCount > MAX_PARTS) throw new Error('整体装配体网格的零件数量异常');

  const parts: SplitAssemblyPart[] = [];
  let offset = 12;
  for (let i = 0; i < partCount; i++) {
    if (offset + 8 > buffer.byteLength) throw new Error('整体装配体网格数据在零件头处截断');
    const index = view.getUint32(offset, true);
    const triCount = view.getUint32(offset + 4, true);
    offset += 8;
    const coordBytes = triCount * 36;
    if (offset + coordBytes > buffer.byteLength) throw new Error('整体装配体网格数据在三角面处截断');
    // 每个零件单独拷贝一份 Float32Array：后续对单个零件的操作不会互相影响。
    const positions = new Float32Array(triCount * 9);
    for (let k = 0; k < positions.length; k++) {
      positions[k] = view.getFloat32(offset + k * 4, true);
    }
    offset += coordBytes;
    parts.push({ index, positions, triangles: triCount });
  }
  return { parts };
}

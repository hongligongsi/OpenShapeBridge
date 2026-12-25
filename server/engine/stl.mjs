import { ConversionError } from './errors.mjs';

/** 三角面数超限时抛出的统一错误，方便上层给出“减面后重试”的提示。 */
function tooDense(count, maxTriangles) {
  return new ConversionError(
    'E_MESH_TOO_DENSE',
    `模型包含约 ${count.toLocaleString('en-US')} 个三角面，超过本机稳定转换上限 ${maxTriangles.toLocaleString('en-US')} 面。`,
    {
      hint: `请先在建模软件中减面或简化网格，再导出 STL。上限可通过环境变量 CX_MAX_STL_TRIANGLES 调整。`,
    },
  );
}

/**
 * 解析 STL（自动识别二进制 / ASCII）。
 * 返回连续的 Float64Array：每 9 个数为一个三角面（v0x,v0y,v0z,v1x,...）。
 *
 * @param {Buffer} buffer 文件内容
 * @param {{ maxTriangles?: number }} [options]
 */
export function parseStlBuffer(buffer, options = {}) {
  const maxTriangles = options.maxTriangles ?? 300_000;
  if (!buffer || buffer.length === 0) {
    throw new ConversionError('E_STL_FORMAT', 'STL 文件为空，无法解析。');
  }

  // 二进制 STL 的布局：80 字节头 + 4 字节三角面数 + n × 50 字节。
  if (buffer.length >= 84) {
    const declared = buffer.readUInt32LE(80);
    const expected = 84 + declared * 50;
    if (expected === buffer.length && declared > 0) {
      if (declared > maxTriangles) throw tooDense(declared, maxTriangles);
      const triangles = new Float64Array(declared * 9);
      let out = 0;
      for (let i = 0; i < declared; i++) {
        // 跳过 12 字节法向量与面属性，仅取三个顶点；几何拓扑比法线更可靠。
        let offset = 84 + i * 50 + 12;
        for (let v = 0; v < 9; v++) {
          const value = buffer.readFloatLE(offset);
          offset += 4;
          triangles[out++] = Number.isFinite(value) ? value : 0;
        }
      }
      return {
        kind: 'binary',
        triangleCount: declared,
        triangles,
        header: buffer.toString('latin1', 0, 80).replace(/\0/g, '').trim(),
      };
    }
  }

  // 其余一律按 ASCII 解析；不是合法 ASCII STL 时给出明确错误。
  const text = buffer.toString('utf8');
  if (!/facet\s+normal/i.test(text) || !/vertex\s+/i.test(text)) {
    throw new ConversionError(
      'E_STL_FORMAT',
      '无法识别该 STL：既不是完整的二进制 STL，也不包含 ASCII STL 的 facet / vertex 结构。',
      { hint: '请确认源文件未损坏，或重新从建模软件导出 STL。' },
    );
  }
  const vertexRe = /vertex\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)\s+([-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?)/gi;
  const coords = [];
  let match;
  while ((match = vertexRe.exec(text)) !== null) {
    coords.push(Number(match[1]), Number(match[2]), Number(match[3]));
    // 提前拦截，避免为超密 ASCII STL 分配数百 MB 内存。
    if (coords.length > maxTriangles * 9) throw tooDense(Math.floor(coords.length / 9), maxTriangles);
  }
  if (coords.length < 9 || coords.length % 9 !== 0) {
    throw new ConversionError('E_STL_FORMAT', 'ASCII STL 的顶点数据不完整，无法组成三角面。');
  }
  return {
    kind: 'ascii',
    triangleCount: coords.length / 9,
    triangles: Float64Array.from(coords),
    header: '',
  };
}

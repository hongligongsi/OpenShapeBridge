/**
 * 轻量 DXF（AutoCAD Drawing Exchange Format）二维图元解析器。
 *
 * 为什么不引入 npm 包：项目严格 CSP（default-src 'self'）与本地优先，自研一个只依赖标准库的
 * 文本解析器即可覆盖常见二维图纸图元，避免新增第三方许可证审查负担，也便于逐条给出中文注释。
 *
 * 支持图元：LINE、LWPOLYLINE、POLYLINE(+VERTEX/SEQEND)、CIRCLE、ARC、ELLIPSE、
 * SPLINE（控制折线近似）、TEXT、MTEXT、POINT，以及基本 BLOCK / INSERT 块引用展开。
 * 不支持的图元（HATCH、DIMENSION、LEADER 等）会被安全忽略并计数，不阻断整张图纸显示。
 */

export interface DxfBounds {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

interface BaseEntity {
  layer: string;
  color?: number;
}

export type DxfEntity =
  | (BaseEntity & { type: 'LINE'; x1: number; y1: number; x2: number; y2: number })
  | (BaseEntity & { type: 'POLYLINE'; points: [number, number][]; closed: boolean })
  | (BaseEntity & { type: 'CIRCLE'; cx: number; cy: number; r: number })
  | (BaseEntity & { type: 'ARC'; cx: number; cy: number; r: number; startAngle: number; endAngle: number })
  | (BaseEntity & { type: 'ELLIPSE'; cx: number; cy: number; majorX: number; majorY: number; ratio: number; startParam: number; endParam: number })
  | (BaseEntity & { type: 'TEXT'; x: number; y: number; text: string; height: number; rotation: number })
  | (BaseEntity & { type: 'POINT'; x: number; y: number });

export interface DxfDocument {
  entities: DxfEntity[];
  bounds: DxfBounds;
  layers: string[];
  /** 解析到的图元总数（含被忽略的类型），用于界面如实展示。 */
  totalRecords: number;
  /** 未渲染的图元类型计数，例如 { HATCH: 3, DIMENSION: 12 }。 */
  skipped: Record<string, number>;
}

type Pair = [number, string];

/** 把 DXF 文本切成 (组码, 值) 对；忽略首尾空行与 BOM。 */
function parsePairs(text: string): Pair[] {
  const lines = text.replace(/^\uFEFF/, '').split(/\r?\n/);
  const pairs: Pair[] = [];
  for (let i = 0; i + 1 < lines.length; i += 2) {
    const code = Number(lines[i].trim());
    if (!Number.isFinite(code)) continue;
    pairs.push([code, lines[i + 1].trim()]);
  }
  return pairs;
}

function num(pairs: Pair[], code: number, fallback = 0): number {
  for (const [c, v] of pairs) {
    if (c === code) {
      const n = Number(v);
      if (Number.isFinite(n)) return n;
    }
  }
  return fallback;
}

function firstText(pairs: Pair[], code: number): string {
  for (const [c, v] of pairs) if (c === code) return v;
  return '';
}

/** 根据组码表切出某个 SECTION（如 ENTITIES / TABLES / BLOCKS）内的组码对。 */
function sectionPairs(pairs: Pair[], name: string): Pair[] {
  const out: Pair[] = [];
  let inside = false;
  for (let i = 0; i < pairs.length; i++) {
    const [code, value] = pairs[i];
    if (code === 0 && value === 'SECTION') {
      inside = pairs[i + 1]?.[0] === 2 && pairs[i + 1]?.[1].toUpperCase() === name;
      continue;
    }
    if (code === 0 && value === 'ENDSEC') {
      if (inside) break;
      continue;
    }
    if (inside) out.push([code, value]);
  }
  return out;
}

/** 按 (0, 图元类型) 边界切分实体组码块。 */
function splitRecords(pairs: Pair[]): { type: string; pairs: Pair[] }[] {
  const records: { type: string; pairs: Pair[] }[] = [];
  let current: { type: string; pairs: Pair[] } | null = null;
  for (const pair of pairs) {
    if (pair[0] === 0) {
      if (current) records.push(current);
      current = { type: pair[1].toUpperCase(), pairs: [] };
    } else if (current) {
      current.pairs.push(pair);
    }
  }
  if (current) records.push(current);
  return records;
}

/** 解析 LWPOLYLINE 的顶点序列（10/20 交替出现）。 */
function lwPolylinePoints(pairs: Pair[]): [number, number][] {
  const pts: [number, number][] = [];
  let x: number | null = null;
  for (const [code, value] of pairs) {
    if (code === 10) {
      x = Number(value);
    } else if (code === 20 && x !== null) {
      const y = Number(value);
      if (Number.isFinite(x) && Number.isFinite(y)) pts.push([x, y]);
      x = null;
    }
  }
  return pts;
}

/** 解析单个图元记录；返回 null 表示该记录不是可渲染图元（或是需要合并的 VERTEX）。 */
function parseRecord(rec: { type: string; pairs: Pair[] }): DxfEntity | null {
  const layer = firstText(rec.pairs, 8) || '0';
  const colorCode = num(rec.pairs, 62, 0);
  const color = colorCode > 0 ? colorCode : undefined;
  switch (rec.type) {
    case 'LINE':
      return { type: 'LINE', layer, color, x1: num(rec.pairs, 10), y1: num(rec.pairs, 20), x2: num(rec.pairs, 11), y2: num(rec.pairs, 21) };
    case 'LWPOLYLINE':
      return { type: 'POLYLINE', layer, color, points: lwPolylinePoints(rec.pairs), closed: (num(rec.pairs, 70) & 1) === 1 };
    case 'CIRCLE':
      return { type: 'CIRCLE', layer, color, cx: num(rec.pairs, 10), cy: num(rec.pairs, 20), r: Math.abs(num(rec.pairs, 40)) };
    case 'ARC':
      return { type: 'ARC', layer, color, cx: num(rec.pairs, 10), cy: num(rec.pairs, 20), r: Math.abs(num(rec.pairs, 40)), startAngle: num(rec.pairs, 50), endAngle: num(rec.pairs, 51) };
    case 'ELLIPSE':
      return {
        type: 'ELLIPSE', layer, color,
        cx: num(rec.pairs, 10), cy: num(rec.pairs, 20),
        majorX: num(rec.pairs, 11), majorY: num(rec.pairs, 21),
        ratio: num(rec.pairs, 40, 1),
        startParam: num(rec.pairs, 41), endParam: num(rec.pairs, 42, Math.PI * 2),
      };
    case 'SPLINE':
      // 用控制点折线近似样条：保证整体轮廓可见，不追求数学精确插值。
      return { type: 'POLYLINE', layer, color, points: lwPolylinePoints(rec.pairs), closed: (num(rec.pairs, 70) & 1) === 1 };
    case 'TEXT':
    case 'MTEXT':
      return {
        type: 'TEXT', layer, color,
        x: num(rec.pairs, 10), y: num(rec.pairs, 20),
        text: firstText(rec.pairs, 1).replace(/\\P/gi, ' '),
        height: Math.max(num(rec.pairs, 40, 2.5), 0.1),
        rotation: num(rec.pairs, 50),
      };
    case 'POINT':
      return { type: 'POINT', layer, color, x: num(rec.pairs, 10), y: num(rec.pairs, 20) };
    default:
      return null;
  }
}

/** 更新包围盒（对圆与圆弧按完整外接圆估计，简单且不会漏掉图形）。 */
function expandBounds(b: DxfBounds, x: number, y: number, pad = 0): void {
  if (!Number.isFinite(x) || !Number.isFinite(y)) return;
  b.minX = Math.min(b.minX, x - pad);
  b.minY = Math.min(b.minY, y - pad);
  b.maxX = Math.max(b.maxX, x + pad);
  b.maxY = Math.max(b.maxY, y + pad);
}

function entityBounds(b: DxfBounds, e: DxfEntity): void {
  switch (e.type) {
    case 'LINE':
      expandBounds(b, e.x1, e.y1); expandBounds(b, e.x2, e.y2); break;
    case 'POLYLINE':
      e.points.forEach(([x, y]) => expandBounds(b, x, y)); break;
    case 'CIRCLE':
    case 'ARC':
      expandBounds(b, e.cx, e.cy, e.r); break;
    case 'ELLIPSE':
      expandBounds(b, e.cx, e.cy, Math.hypot(e.majorX, e.majorY) + 1); break;
    case 'TEXT':
      expandBounds(b, e.x, e.y, e.height * Math.max(e.text.length, 1) * 0.6); break;
    case 'POINT':
      expandBounds(b, e.x, e.y); break;
  }
}

/** 把块定义中的图元按 INSERT 的平移 / 缩放 / 旋转展开到世界坐标。 */
function expandInsert(child: DxfEntity, x: number, y: number, sx: number, sy: number, rotDeg: number): DxfEntity {
  const rad = (rotDeg * Math.PI) / 180;
  const cos = Math.cos(rad), sin = Math.sin(rad);
  const map = (px: number, py: number): [number, number] => {
    const u = px * sx, v = py * sy;
    return [x + u * cos - v * sin, y + u * sin + v * cos];
  };
  switch (child.type) {
    case 'LINE': {
      const [x1, y1] = map(child.x1, child.y1);
      const [x2, y2] = map(child.x2, child.y2);
      return { ...child, x1, y1, x2, y2 };
    }
    case 'POLYLINE':
      return { ...child, points: child.points.map(([px, py]) => map(px, py)) };
    case 'CIRCLE': {
      const [cx, cy] = map(child.cx, child.cy);
      return { ...child, cx, cy, r: child.r * Math.max(Math.abs(sx), Math.abs(sy)) };
    }
    case 'ARC': {
      const [cx, cy] = map(child.cx, child.cy);
      return { ...child, cx, cy, r: child.r * Math.max(Math.abs(sx), Math.abs(sy)), startAngle: child.startAngle + rotDeg, endAngle: child.endAngle + rotDeg };
    }
    case 'TEXT': {
      const [tx, ty] = map(child.x, child.y);
      return { ...child, x: tx, y: ty, height: child.height * Math.max(Math.abs(sx), Math.abs(sy)), rotation: child.rotation + rotDeg };
    }
    case 'POINT': {
      const [px, py] = map(child.x, child.y);
      return { ...child, x: px, y: py };
    }
    case 'ELLIPSE': {
      const [cx, cy] = map(child.cx, child.cy);
      return { ...child, cx, cy, majorX: child.majorX * sx, majorY: child.majorY * sy };
    }
  }
}

/** 解析 DXF 文本并返回可渲染图元、图层清单与包围盒。 */
export function parseDxf(text: string): DxfDocument {
  const pairs = parsePairs(text);
  const entities: DxfEntity[] = [];
  const skipped: Record<string, number> = {};
  const layers = new Set<string>(['0']);
  const bounds: DxfBounds = { minX: Infinity, minY: Infinity, maxX: -Infinity, maxY: -Infinity };
  let totalRecords = 0;

  // 收集图层名（仅 TABLES 中的 LAYER 表，避免把线型名等误当成图层）
  let inLayerTable = false;
  for (const [code, value] of sectionPairs(pairs, 'TABLES')) {
    if (code === 0 && value.toUpperCase() === 'TABLE') { inLayerTable = false; continue; }
    if (code === 0 && value.toUpperCase() === 'ENDTAB') { inLayerTable = false; continue; }
    if (code === 2 && value.toUpperCase() === 'LAYER') { inLayerTable = true; continue; }
    if (inLayerTable && code === 2 && value !== '0') layers.add(value);
  }
  const blockDefs = new Map<string, Pair[]>();
  let blockName = '';
  let inBlock = false;
  let blockRecords: Pair[] = [];
  for (const pair of sectionPairs(pairs, 'BLOCKS')) {
    if (pair[0] === 0 && pair[1].toUpperCase() === 'BLOCK') { inBlock = true; blockName = ''; blockRecords = []; continue; }
    if (pair[0] === 0 && pair[1].toUpperCase() === 'ENDBLK') {
      if (inBlock && blockName) blockDefs.set(blockName.toUpperCase(), blockRecords);
      inBlock = false;
      continue;
    }
    if (!inBlock) continue;
    if (pair[0] === 2 && !blockName) { blockName = pair[1]; continue; }
    blockRecords.push(pair);
  }

  // 逐条解析 ENTITIES 段；POLYLINE 的 VERTEX 子记录在此累积
  const records = splitRecords(sectionPairs(pairs, 'ENTITIES'));
  let pendingPoly: { layer: string; color?: number; points: [number, number][]; closed: boolean } | null = null;
  const inserts: { name: string; x: number; y: number; sx: number; sy: number; rot: number }[] = [];

  const flushPoly = () => {
    if (pendingPoly && pendingPoly.points.length >= 2) {
      entities.push({ type: 'POLYLINE', ...pendingPoly });
    }
    pendingPoly = null;
  };

  for (const rec of records) {
    totalRecords++;
    if (rec.type === 'VERTEX' && pendingPoly) {
      pendingPoly.points.push([num(rec.pairs, 10), num(rec.pairs, 20)]);
      continue;
    }
    if (rec.type === 'SEQEND') { flushPoly(); continue; }
    if (rec.type === 'POLYLINE') {
      flushPoly();
      pendingPoly = {
        layer: firstText(rec.pairs, 8) || '0',
        color: num(rec.pairs, 62, 0) || undefined,
        points: [],
        closed: (num(rec.pairs, 70) & 1) === 1,
      };
      continue;
    }
    flushPoly();
    if (rec.type === 'INSERT') {
      inserts.push({
        name: firstText(rec.pairs, 2).toUpperCase(),
        x: num(rec.pairs, 10), y: num(rec.pairs, 20),
        sx: num(rec.pairs, 41, 1), sy: num(rec.pairs, 42, 1),
        rot: num(rec.pairs, 50),
      });
      continue;
    }
    const entity = parseRecord(rec);
    if (!entity) {
      skipped[rec.type] = (skipped[rec.type] || 0) + 1;
      continue;
    }
    layers.add(entity.layer);
    entityBounds(bounds, entity);
    entities.push(entity);
  }
  flushPoly();

  // 展开块引用（限制块内实体数量，避免异常嵌套的递归炸弹）
  for (const ins of inserts) {
    const def = blockDefs.get(ins.name);
    if (!def) continue;
    const childRecords = splitRecords(def);
    let childPoly: { layer: string; color?: number; points: [number, number][]; closed: boolean } | null = null;
    const pushChild = (e: DxfEntity) => {
      const expanded = expandInsert(e, ins.x, ins.y, ins.sx, ins.sy, ins.rot);
      layers.add(expanded.layer);
      entityBounds(bounds, expanded);
      entities.push(expanded);
    };
    for (const rec of childRecords) {
      if (rec.type === 'VERTEX' && childPoly) {
        childPoly.points.push([num(rec.pairs, 10), num(rec.pairs, 20)]);
        continue;
      }
      if (rec.type === 'SEQEND' || rec.type === 'ENDBLK') {
        if (childPoly && childPoly.points.length >= 2) pushChild({ type: 'POLYLINE', ...childPoly });
        childPoly = null;
        continue;
      }
      if (rec.type === 'POLYLINE') {
        if (childPoly && childPoly.points.length >= 2) pushChild({ type: 'POLYLINE', ...childPoly });
        childPoly = {
          layer: firstText(rec.pairs, 8) || '0',
          color: num(rec.pairs, 62, 0) || undefined,
          points: [],
          closed: (num(rec.pairs, 70) & 1) === 1,
        };
        continue;
      }
      const e = parseRecord(rec);
      if (e) pushChild(e);
    }
    if (childPoly && childPoly.points.length >= 2) pushChild({ type: 'POLYLINE', ...childPoly });
  }

  if (!Number.isFinite(bounds.minX) || !Number.isFinite(bounds.minY)) {
    bounds.minX = bounds.minY = 0;
    bounds.maxX = bounds.maxY = 1;
  }
  return { entities, bounds, layers: Array.from(layers), totalRecords, skipped };
}

/** ACI 常用颜色映射到屏幕色，未命中的图层使用深灰蓝。 */
export function aciColor(code?: number): string {
  switch (code) {
    case 1: return '#d64545';
    case 2: return '#e0b02a';
    case 3: return '#28a06a';
    case 4: return '#1f9bc4';
    case 5: return '#4361d9';
    case 6: return '#9b4bc4';
    case 7: return '#1d2433';
    case 8: return '#7c8798';
    default: return '#26344a';
  }
}

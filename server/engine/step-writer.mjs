import fs from 'node:fs';
import crypto from 'node:crypto';
import { ConversionError } from './errors.mjs';

/* ------------------------------------------------------------------ *
 *  数值 / 向量工具
 * ------------------------------------------------------------------ */

/** STEP 实数：必须带小数点，避免 -0.0 与科学计数法；保留 9 位小数提升细小特征精度。 */
export function fmtStepReal(value) {
  if (!Number.isFinite(value)) value = 0;
  if (Math.abs(value) < 1e-12) value = 0;
  let s = value.toFixed(9).replace(/0+$/, '');
  if (s.endsWith('.')) s += '0';
  return s === '-0.0' ? '0.0' : s;
}

/** STEP 字符串转义：单引号双写，并剥离非 ASCII 字符，避免编码问题导致下游 CAD 读不出。 */
export function escStepString(value) {
  return String(value ?? '')
    .replace(/[']/g, "''")
    .replace(/[^\x20-\x7e]/g, '_');
}

/** 把用户文件名收敛成可安全写入 STEP 文本的 ASCII 产品名。 */
export function safeStepProductName(filename) {
  const base = String(filename || 'model').replace(/\.[^.]+$/, '');
  const ascii = base.replace(/[^A-Za-z0-9._ -]/g, '').trim().replace(/\s+/g, '_').slice(0, 60);
  return ascii || 'model';
}

const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a, b) => [
  a[1] * b[2] - a[2] * b[1],
  a[2] * b[0] - a[0] * b[2],
  a[0] * b[1] - a[1] * b[0],
];
const normalize = (v) => {
  const len = Math.hypot(v[0], v[1], v[2]) || 1;
  return [v[0] / len, v[1] / len, v[2] / len];
};

/* ------------------------------------------------------------------ *
 *  网格预处理：焊点、去退化面、建立边拓扑
 * ------------------------------------------------------------------ */

/**
 * 把原始三角面整理成共享顶点的拓扑结构，并判断是否为封闭流形。
 * 与 Go 版 BuildMeshTopology 保持同一套准确率策略：
 * - 容差感知焊接（27 邻格 + 每轴差 ≤ tol），消除量化格边界把同一点拆成两点的缺陷；
 * - 焊接点取质心、剔除高度 ≤ tol 的细长退化面；
 * - 对仅含少量反向面的封闭候选做一致性修复，并把整体朝内的实体翻转为朝外。
 *
 * @param {Float64Array} raw 每 9 个数一个三角面
 */
export function buildMeshTopology(raw) {
  const rawCount = Math.floor(raw.length / 9);
  if (rawCount === 0) throw new ConversionError('E_STL_FORMAT', 'STL 中没有可转换的三角面。');

  let minX = Infinity, minY = Infinity, minZ = Infinity;
  let maxX = -Infinity, maxY = -Infinity, maxZ = -Infinity;
  for (let i = 0; i < rawCount; i++) {
    for (let v = 0; v < 3; v++) {
      const o = i * 9 + v * 3;
      const x = raw[o], y = raw[o + 1], z = raw[o + 2];
      if (x < minX) minX = x; if (x > maxX) maxX = x;
      if (y < minY) minY = y; if (y > maxY) maxY = y;
      if (z < minZ) minZ = z; if (z > maxZ) maxZ = z;
    }
  }
  const diag = Math.hypot(maxX - minX, maxY - minY, maxZ - minZ) || 1;
  const tol = Math.max(diag * 5e-7, 1e-9);

  const cells = new Map(); // 格坐标 -> 该格首次落入的顶点 id 列表
  const verts = []; // [[x,y,z], ...]
  const sums = [];
  const counts = [];
  const faceList = []; // 展平的 [a,b,c,...]
  let dropped = 0;

  const vertexId = (x, y, z) => {
    const gx = Math.round(x / tol), gy = Math.round(y / tol), gz = Math.round(z / tol);
    let bestId = -1, bestD2 = Infinity;
    for (let dx = -1; dx <= 1; dx++) {
      for (let dy = -1; dy <= 1; dy++) {
        for (let dz = -1; dz <= 1; dz++) {
          const bucket = cells.get(`${gx + dx},${gy + dy},${gz + dz}`);
          if (!bucket) continue;
          for (const id of bucket) {
            const p = verts[id];
            const ex = p[0] - x, ey = p[1] - y, ez = p[2] - z;
            if (Math.abs(ex) > tol || Math.abs(ey) > tol || Math.abs(ez) > tol) continue;
            const d2 = ex * ex + ey * ey + ez * ez;
            if (d2 < bestD2) { bestD2 = d2; bestId = id; }
          }
        }
      }
    }
    if (bestId >= 0) {
      sums[bestId][0] += x; sums[bestId][1] += y; sums[bestId][2] += z;
      counts[bestId]++;
      return bestId;
    }
    const id = verts.length;
    verts.push([x, y, z]);
    sums.push([x, y, z]);
    counts.push(1);
    const key = `${gx},${gy},${gz}`;
    if (!cells.has(key)) cells.set(key, []);
    cells.get(key).push(id);
    return id;
  };

  for (let i = 0; i < rawCount; i++) {
    const o = i * 9;
    const a = vertexId(raw[o], raw[o + 1], raw[o + 2]);
    const b = vertexId(raw[o + 3], raw[o + 4], raw[o + 5]);
    const c = vertexId(raw[o + 6], raw[o + 7], raw[o + 8]);
    if (a === b || b === c || a === c) { dropped++; continue; }
    const pa = verts[a], pb = verts[b], pc = verts[c];
    const cr = cross(sub(pb, pa), sub(pc, pa));
    const area2 = Math.hypot(cr[0], cr[1], cr[2]);
    const longest = Math.max(
      Math.hypot(...sub(pb, pa)),
      Math.hypot(...sub(pc, pb)),
      Math.hypot(...sub(pa, pc)),
    );
    if (area2 <= longest * tol) { dropped++; continue; }
    faceList.push(a, b, c);
  }
  if (faceList.length === 0) throw new ConversionError('E_STL_FORMAT', 'STL 中只有退化三角面，无法重建实体。');
  for (let i = 0; i < verts.length; i++) {
    const n = counts[i];
    verts[i] = [sums[i][0] / n, sums[i][1] / n, sums[i][2] / n];
  }
  let faces = Uint32Array.from(faceList);

  // 边表：键为排序后的顶点对，uses 记录“哪个面、朝哪个方向”使用了这条边。
  const edgeKey = (a, b) => (a < b ? `${a}_${b}` : `${b}_${a}`);
  let edgeMap = new Map();
  let edges = [];
  let openEdges = 0, nonManifoldEdges = 0, inconsistentEdges = 0;
  let repairedFaces = 0, invertedCorrected = false;

  const rebuildEdges = () => {
    edgeMap = new Map();
    const faceCount = faces.length / 3;
    for (let fi = 0; fi < faceCount; fi++) {
      const a = faces[fi * 3], b = faces[fi * 3 + 1], c = faces[fi * 3 + 2];
      for (const [u, v] of [[a, b], [b, c], [c, a]]) {
        const key = edgeKey(u, v);
        let edge = edgeMap.get(key);
        if (!edge) {
          edge = { a: Math.min(u, v), b: Math.max(u, v), uses: [] };
          edgeMap.set(key, edge);
        }
        edge.uses.push({ fi, dir: u < v ? 1 : -1 });
      }
    }
    edges = [...edgeMap.values()];
    openEdges = 0; nonManifoldEdges = 0; inconsistentEdges = 0;
    for (const edge of edges) {
      if (edge.uses.length === 1) openEdges++;
      else if (edge.uses.length > 2) nonManifoldEdges++;
      else if (edge.uses[0].dir === edge.uses[1].dir) inconsistentEdges++;
    }
    return openEdges === 0 && nonManifoldEdges === 0 && inconsistentEdges === 0;
  };

  let closed = rebuildEdges();
  if (openEdges === 0 && nonManifoldEdges === 0 && inconsistentEdges > 0 &&
      inconsistentEdges <= Math.max(6, Math.floor(edges.length / 50))) {
    // BFS 传播绕序约束：同向共边说明需翻转其中一个面；有矛盾或非连通则保守放弃。
    const faceCount = faces.length / 3;
    const adj = Array.from({ length: faceCount }, () => []);
    for (const edge of edges) {
      if (edge.uses.length !== 2) continue;
      const [u0, u1] = edge.uses;
      const flip = u0.dir === u1.dir;
      adj[u0.fi].push({ to: u1.fi, flip });
      adj[u1.fi].push({ to: u0.fi, flip });
    }
    const signs = new Int8Array(faceCount).fill(0);
    const queue = [0];
    signs[0] = 1;
    let conflict = false;
    for (let head = 0; head < queue.length; head++) {
      const cur = queue[head];
      for (const link of adj[cur]) {
        const want = signs[cur] * (link.flip ? -1 : 1);
        if (signs[link.to] === 0) { signs[link.to] = want; queue.push(link.to); }
        else if (signs[link.to] !== want) { conflict = true; break; }
      }
      if (conflict) break;
    }
    if (!conflict && queue.length === faceCount) {
      const flipped = new Uint32Array(faces);
      for (let fi = 0; fi < faceCount; fi++) {
        if (signs[fi] < 0) {
          const t = flipped[fi * 3 + 1];
          flipped[fi * 3 + 1] = flipped[fi * 3 + 2];
          flipped[fi * 3 + 2] = t;
          repairedFaces++;
        }
      }
      if (repairedFaces > 0) {
        faces = flipped;
        closed = rebuildEdges();
      }
    }
  }
  if (closed) {
    let volume = 0;
    for (let fi = 0; fi < faces.length / 3; fi++) {
      const a = verts[faces[fi * 3]], b = verts[faces[fi * 3 + 1]], c = verts[faces[fi * 3 + 2]];
      volume += dot(a, cross(b, c)) / 6;
    }
    if (volume < 0) {
      for (let fi = 0; fi < faces.length / 3; fi++) {
        const t = faces[fi * 3 + 1];
        faces[fi * 3 + 1] = faces[fi * 3 + 2];
        faces[fi * 3 + 2] = t;
      }
      invertedCorrected = true;
      closed = rebuildEdges();
    }
  }

  return {
    verts,
    faces,
    edges,
    edgeMap,
    edgeKey,
    closed,
    stats: {
      triangles: faces.length / 3,
      vertices: verts.length,
      edges: edges.length,
      dropped,
      openEdges,
      nonManifoldEdges,
      inconsistentEdges,
      repairedFaces,
      invertedCorrected,
    },
  };
}

/* ------------------------------------------------------------------ *
 *  流式 STEP 写出
 * ------------------------------------------------------------------ */

/**
 * 把 STL 网格写成 STEP AP214（AUTOMOTIVE_DESIGN）文件。
 *
 * 采用 ADVANCED_BREP_SHAPE_REPRESENTATION + MANIFOLD_SOLID_BREP（封闭网格）
 * 或 MANIFOLD_SURFACE_SHAPE_REPRESENTATION + SHELL_BASED_SURFACE_MODEL（开放网格）。
 * 每个三角面是一个 ADVANCED_FACE，边使用 SURFACE_CURVE 并附带两侧面的 PCURVE，
 * 这样 OpenCascade、SolidWorks 等下游 CAD 才能正确读回封闭实体。
 * 该写出器已在测试中通过 OpenCascade STEPControl_Reader 回读验证。
 *
 * @param {Float64Array} rawTriangles 每 9 个数一个三角面
 * @param {{ outputPath: string, productName?: string, unitScale?: number, onProgress?: (p: number, phase: string) => void }} options
 */
export function writeFacetedStep(rawTriangles, options) {
  const { outputPath } = options;
  if (!outputPath) throw new Error('writeFacetedStep: outputPath is required');
  const onProgress = options.onProgress || (() => {});
  const unitScale = Number.isFinite(options.unitScale) && options.unitScale > 0 ? options.unitScale : 1;
  // 源 STL 坐标按用户声明的单位换算为毫米后，再统一建拓扑与写出 STEP。
  const scaledTriangles = unitScale === 1
    ? rawTriangles
    : Float64Array.from(rawTriangles, (value) => value * unitScale);
  const mesh = buildMeshTopology(scaledTriangles);
  const { verts, faces, edges, closed, stats: meshStats } = mesh;
  const faceCount = meshStats.triangles;
  const productName = safeStepProductName(options.productName || 'model');

  // —— 实体编号预分配：STEP 允许实体以任意顺序出现，先分配编号能让流式写出无需回填。 ——
  let nextId = 0;
  const alloc = () => ++nextId;
  const top = {};
  for (const key of ['appCtx', 'appProto', 'prodCtx', 'prod', 'pdf', 'pdCtx', 'pd', 'pds', 'sdr', 'rep', 'shape', 'shell', 'axis', 'ctx', 'len', 'ang', 'solidAng', 'unc', 'ctx2d', 'oP', 'oZ', 'oX', 'oVz', 'oVx']) top[key] = alloc();
  const vPoint = new Array(verts.length), vVertex = new Array(verts.length);
  for (let i = 0; i < verts.length; i++) { vPoint[i] = alloc(); vVertex[i] = alloc(); }
  const f = new Array(faceCount);
  for (let i = 0; i < faceCount; i++) {
    f[i] = { pp: alloc(), dn: alloc(), dr: alloc(), ax: alloc(), plane: alloc(), bound: alloc(), loop: alloc(), face: alloc(), oe: [alloc(), alloc(), alloc()] };
  }
  const ed = new Array(edges.length);
  for (let i = 0; i < edges.length; i++) {
    ed[i] = { sp: alloc(), dn: alloc(), vec: alloc(), line: alloc(), surf: alloc(), curve: alloc(), pcs: [] };
    for (let k = 0; k < edges[i].uses.length; k++) {
      ed[i].pcs.push({ pc: alloc(), def: alloc(), line2: alloc(), cp2: alloc(), vec2: alloc(), dir2: alloc() });
    }
  }

  // —— 文件写出基础设施：批量写入 + 增量 SHA-256，避免为几十万面拼一个巨大字符串。 ——
  const fd = fs.openSync(outputPath, 'w');
  const hash = crypto.createHash('sha256');
  let buffer = '';
  let bytes = 0;
  const flush = () => {
    if (!buffer) return;
    const chunk = Buffer.from(buffer, 'utf8');
    let offset = 0;
    while (offset < chunk.length) offset += fs.writeSync(fd, chunk, offset, chunk.length - offset);
    hash.update(chunk);
    bytes += chunk.length;
    buffer = '';
  };
  const line = (text) => {
    buffer += text + '\n';
    if (buffer.length >= 512 * 1024) flush();
  };

  try {
    // —— HEADER：明确 AP214 与毫米单位 ——
    line('ISO-10303-21;');
    line('HEADER;');
    line("FILE_DESCRIPTION(('STEP AP214 faceted B-rep exported by OpenShapeBridge STP'),'2;1');");
    const stamp = new Date().toISOString().replace(/\.\d+Z$/, '');
    line(`FILE_NAME('${escStepString(productName)}.stp','${stamp}',('OpenShapeBridge STP'),('Local user'),'OpenShapeBridge STP 1.0','OpenShapeBridge STP','');`);
    line("FILE_SCHEMA(('AUTOMOTIVE_DESIGN { 1 0 10303 214 1 1 1 1 }'));");
    line('ENDSEC;');
    line('DATA;');

    // —— 产品与表示上下文 ——
    line(`#${top.appCtx}=APPLICATION_CONTEXT('core data for automotive mechanical design processes');`);
    line(`#${top.appProto}=APPLICATION_PROTOCOL_DEFINITION('international standard','automotive_design',2000,#${top.appCtx});`);
    line(`#${top.prodCtx}=PRODUCT_CONTEXT('',#${top.appCtx},'mechanical');`);
    line(`#${top.prod}=PRODUCT('${productName}','${productName}','',(#${top.prodCtx}));`);
    line(`#${top.pdf}=PRODUCT_DEFINITION_FORMATION('','',#${top.prod});`);
    line(`#${top.pdCtx}=PRODUCT_DEFINITION_CONTEXT('part definition',#${top.appCtx},'design');`);
    line(`#${top.pd}=PRODUCT_DEFINITION('design','',#${top.pdf},#${top.pdCtx});`);
    line(`#${top.pds}=PRODUCT_DEFINITION_SHAPE('','',#${top.pd});`);
    line(`#${top.sdr}=SHAPE_DEFINITION_REPRESENTATION(#${top.pds},#${top.rep});`);
    line(`#${top.rep}=${closed ? 'ADVANCED_BREP_SHAPE_REPRESENTATION' : 'MANIFOLD_SURFACE_SHAPE_REPRESENTATION'}('${productName}',(#${top.shape},#${top.axis}),#${top.ctx});`);
    line(`#${top.shape}=${closed ? `MANIFOLD_SOLID_BREP('',#${top.shell})` : `SHELL_BASED_SURFACE_MODEL('',(#${top.shell}))`};`);
    line(`#${top.ctx}=(GEOMETRIC_REPRESENTATION_CONTEXT(3) GLOBAL_UNCERTAINTY_ASSIGNED_CONTEXT((#${top.unc})) GLOBAL_UNIT_ASSIGNED_CONTEXT((#${top.len},#${top.ang},#${top.solidAng})) REPRESENTATION_CONTEXT('Context3D','3D Context with UNIT and UNCERTAINTY'));`);
    line(`#${top.len}=(LENGTH_UNIT() NAMED_UNIT(*) SI_UNIT(.MILLI.,.METRE.));`);
    line(`#${top.ang}=(NAMED_UNIT(*) PLANE_ANGLE_UNIT() SI_UNIT($,.RADIAN.));`);
    line(`#${top.solidAng}=(NAMED_UNIT(*) SI_UNIT($,.STERADIAN.) SOLID_ANGLE_UNIT());`);
    line(`#${top.unc}=UNCERTAINTY_MEASURE_WITH_UNIT(LENGTH_MEASURE(1.0E-5),#${top.len},'distance_accuracy_value','confusion accuracy');`);
    line(`#${top.ctx2d}=(GEOMETRIC_REPRESENTATION_CONTEXT(2) PARAMETRIC_REPRESENTATION_CONTEXT() REPRESENTATION_CONTEXT('2D SPACE',''));`);
    line(`#${top.oP}=CARTESIAN_POINT('',(0.0,0.0,0.0));`);
    line(`#${top.oZ}=DIRECTION('',(0.0,0.0,1.0));`);
    line(`#${top.oX}=DIRECTION('',(1.0,0.0,0.0));`);
    line(`#${top.oVz}=VECTOR('',#${top.oZ},1.0);`);
    line(`#${top.oVx}=VECTOR('',#${top.oX},1.0);`);
    line(`#${top.axis}=AXIS2_PLACEMENT_3D('',#${top.oP},#${top.oZ},#${top.oX});`);
    const faceRefs = new Array(faceCount);
    for (let i = 0; i < faceCount; i++) faceRefs[i] = `#${f[i].face}`;
    line(`#${top.shell}=${closed ? 'CLOSED_SHELL' : 'OPEN_SHELL'}('',(${faceRefs.join(',')}));`);

    // —— 顶点 ——
    for (let i = 0; i < verts.length; i++) {
      const p = verts[i];
      line(`#${vPoint[i]}=CARTESIAN_POINT('',(${fmtStepReal(p[0])},${fmtStepReal(p[1])},${fmtStepReal(p[2])}));`);
      line(`#${vVertex[i]}=VERTEX_POINT('',#${vPoint[i]});`);
    }

    // —— 每个面的局部坐标系与平面：用第一个顶点作原点、第一条边作参考方向 ——
    const faceGeo = new Array(faceCount);
    for (let i = 0; i < faceCount; i++) {
      const a = faces[i * 3], b = faces[i * 3 + 1], c = faces[i * 3 + 2];
      const A = verts[a], B = verts[b], C = verts[c];
      const normal = normalize(cross(sub(B, A), sub(C, A)));
      const xAxis = normalize(sub(B, A));
      const yAxis = cross(normal, xAxis);
      faceGeo[i] = { a, b, c, A, normal, xAxis, yAxis };
      const o = f[i];
      line(`#${o.pp}=CARTESIAN_POINT('',(${fmtStepReal(A[0])},${fmtStepReal(A[1])},${fmtStepReal(A[2])}));`);
      line(`#${o.dn}=DIRECTION('',(${fmtStepReal(normal[0])},${fmtStepReal(normal[1])},${fmtStepReal(normal[2])}));`);
      line(`#${o.dr}=DIRECTION('',(${fmtStepReal(xAxis[0])},${fmtStepReal(xAxis[1])},${fmtStepReal(xAxis[2])}));`);
      line(`#${o.ax}=AXIS2_PLACEMENT_3D('',#${o.pp},#${o.dn},#${o.dr});`);
      line(`#${o.plane}=PLANE('',#${o.ax});`);
    }
    onProgress(45, '正在写入 STEP 曲面片');
    flush();

    // —— 边、3D 直线与两侧面的 2D 参数曲线（PCURVE）——
    for (let ei = 0; ei < edges.length; ei++) {
      const edge = edges[ei];
      const o = ed[ei];
      const A = verts[edge.a], B = verts[edge.b];
      const delta = sub(B, A);
      const dir = normalize(delta);
      line(`#${o.sp}=CARTESIAN_POINT('',(${fmtStepReal(A[0])},${fmtStepReal(A[1])},${fmtStepReal(A[2])}));`);
      line(`#${o.dn}=DIRECTION('',(${fmtStepReal(dir[0])},${fmtStepReal(dir[1])},${fmtStepReal(dir[2])}));`);
      line(`#${o.vec}=VECTOR('',#${o.dn},1.0);`);
      line(`#${o.line}=LINE('',#${o.sp},#${o.vec});`);

      const pcRefs = [];
      for (let ui = 0; ui < edge.uses.length; ui++) {
        const use = edge.uses[ui];
        const geo = faceGeo[use.fi];
        const pc = o.pcs[ui];
        const rel = sub(A, geo.A);
        const u0 = dot(rel, geo.xAxis);
        const v0 = dot(rel, geo.yAxis);
        const du = dot(delta, geo.xAxis);
        const dv = dot(delta, geo.yAxis);
        const len2d = Math.hypot(du, dv) || 1;
        line(`#${pc.dir2}=DIRECTION('',(${fmtStepReal(du / len2d)},${fmtStepReal(dv / len2d)}));`);
        line(`#${pc.vec2}=VECTOR('',#${pc.dir2},1.0);`);
        line(`#${pc.cp2}=CARTESIAN_POINT('',(${fmtStepReal(u0)},${fmtStepReal(v0)}));`);
        line(`#${pc.line2}=LINE('',#${pc.cp2},#${pc.vec2});`);
        line(`#${pc.def}=DEFINITIONAL_REPRESENTATION('',(#${pc.line2}),#${top.ctx2d});`);
        line(`#${pc.pc}=PCURVE('',#${f[use.fi].plane},#${pc.def});`);
        pcRefs.push(`#${pc.pc}`);
      }
      line(`#${o.surf}=SURFACE_CURVE('',#${o.line},(${pcRefs.join(',')}),.PCURVE_S1.);`);
      line(`#${o.curve}=EDGE_CURVE('',#${vVertex[edge.a]},#${vVertex[edge.b]},#${o.surf},.T.);`);
    }
    onProgress(68, '正在缝合面片拓扑');
    flush();

    // —— 每个三角面的有向边环与 ADVANCED_FACE ——
    const edgeIndexByKey = new Map();
    for (let i = 0; i < edges.length; i++) edgeIndexByKey.set(mesh.edgeKey(edges[i].a, edges[i].b), i);
    for (let fi = 0; fi < faceCount; fi++) {
      const a = faces[fi * 3], b = faces[fi * 3 + 1], c = faces[fi * 3 + 2];
      const o = f[fi];
      const pairs = [[a, b], [b, c], [c, a]];
      const oeRefs = new Array(3);
      for (let j = 0; j < 3; j++) {
        const [u, v] = pairs[j];
        const ei = edgeIndexByKey.get(mesh.edgeKey(u, v));
        const edge = edges[ei];
        const flag = u === edge.a ? '.T.' : '.F.';
        line(`#${o.oe[j]}=ORIENTED_EDGE('',*,*,#${ed[ei].curve},${flag});`);
        oeRefs[j] = `#${o.oe[j]}`;
      }
      line(`#${o.loop}=EDGE_LOOP('',(${oeRefs.join(',')}));`);
      line(`#${o.bound}=FACE_BOUND('',#${o.loop},.T.);`);
      line(`#${o.face}=ADVANCED_FACE('',(#${o.bound}),#${o.plane},.T.);`);
      // 每 5000 面刷新一次缓冲，避免大文件占用过多内存，也让进度更平滑。
      if (fi > 0 && fi % 5000 === 0) {
        flush();
        onProgress(68 + Math.min(27, Math.round((fi / faceCount) * 27)), '正在生成 STEP 实体');
      }
    }

    line('ENDSEC;');
    line('END-ISO-10303-21;');
    flush();
    fs.fsyncSync(fd);
  } catch (error) {
    try { fs.closeSync(fd); } catch { /* 已关闭则忽略 */ }
    throw error;
  }
  fs.closeSync(fd);

  return {
    bytes,
    sha256: hash.digest('hex'),
    closed,
    representation: closed ? 'solid' : 'surface',
    entities: nextId,
    mesh: meshStats,
    unitScale,
    outputUnit: 'mm',
  };
}

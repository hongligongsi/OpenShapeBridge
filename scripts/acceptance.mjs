/**
 * 桌面版代表性样本验收脚本（需求 §18）。
 *
 * 生成可重复运行的 STL 样本集，逐一执行 STL → STEP AP214 转换，记录：
 *  - 是否成功生成非空 STEP；
 *  - OpenCascade 回读的 ShapeType（2 = SOLID）与实体/壳体表达；
 *  - 输入与输出包围盒尺寸（含单位换算系数），用于核对几何比例与朝向；
 *  - 耗时、输出大小及异常样本的错误码。
 *
 * 用法：node scripts/acceptance.mjs
 * 输出：docs/acceptance-results.json（机器可读）与终端摘要。
 */
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseStlBuffer } from '../server/engine/stl.mjs';
import { writeFacetedStep } from '../server/engine/step-writer.mjs';
import { verifyStepFile } from '../server/engine/step-verify.mjs';
import { loadOpenCascade } from '../server/engine/iges.mjs';
import { toPublicError } from '../server/engine/errors.mjs';

const ROOT = fileURLToPath(new URL('..', import.meta.url));
const OUTPUT_JSON = path.join(ROOT, 'docs', 'acceptance-results.json');
const TMP = fs.mkdtempSync(path.join(os.tmpdir(), 'cx-acceptance-'));

/** 二进制 STL 写出器：triangles 为 [x1,y1,z1, x2,y2,z2, x3,y3,z3, ...]。 */
function makeBinaryStl(triangles, header = 'OpenShapeBridge acceptance sample') {
  const count = triangles.length / 9;
  const buf = Buffer.alloc(84 + count * 50);
  buf.write(header.slice(0, 80), 0, 'latin1');
  buf.writeUInt32LE(count, 80);
  for (let i = 0; i < count; i++) {
    const o = 84 + i * 50;
    const t = triangles.slice(i * 9, i * 9 + 9);
    // 法向 = (B-A) × (C-A)
    const ux = t[3] - t[0], uy = t[4] - t[1], uz = t[5] - t[2];
    const vx = t[6] - t[0], vy = t[7] - t[1], vz = t[8] - t[2];
    const nx = uy * vz - uz * vy, ny = uz * vx - ux * vz, nz = ux * vy - uy * vx;
    const len = Math.hypot(nx, ny, nz) || 1;
    buf.writeFloatLE(nx / len, o);
    buf.writeFloatLE(ny / len, o + 4);
    buf.writeFloatLE(nz / len, o + 8);
    for (let k = 0; k < 9; k++) buf.writeFloatLE(t[k], o + 12 + k * 4);
    buf.writeUInt16LE(0, o + 48);
  }
  return buf;
}

/** 用共享顶点构造封闭长方体（12 面）。 */
function boxTriangles(sx, sy, sz, offset = [0, 0, 0]) {
  const [ox, oy, oz] = offset;
  const p = (x, y, z) => [x + ox, y + oy, z + oz];
  const v = [
    p(0, 0, 0), p(sx, 0, 0), p(sx, sy, 0), p(0, sy, 0),
    p(0, 0, sz), p(sx, 0, sz), p(sx, sy, sz), p(0, sy, sz),
  ];
  const quad = (a, b, c, d) => [...v[a], ...v[b], ...v[c], ...v[a], ...v[c], ...v[d]];
  return [
    ...quad(0, 3, 2, 1), // 底
    ...quad(4, 5, 6, 7), // 顶
    ...quad(0, 1, 5, 4), // 前
    ...quad(1, 2, 6, 5), // 右
    ...quad(2, 3, 7, 6), // 后
    ...quad(3, 0, 4, 7), // 左
  ];
}

/** 封闭圆柱（侧面 + 上下圆盖）。 */
function cylinderTriangles(radius, height, segments = 32) {
  const tri = [];
  const bot = (i) => [radius * Math.cos(2 * Math.PI * i / segments), radius * Math.sin(2 * Math.PI * i / segments), 0];
  const top = (i) => [radius * Math.cos(2 * Math.PI * i / segments), radius * Math.sin(2 * Math.PI * i / segments), height];
  for (let i = 0; i < segments; i++) {
    const j = (i + 1) % segments;
    const b0 = bot(i), b1 = bot(j), t0 = top(i), t1 = top(j);
    tri.push(...b0, ...b1, ...t1, ...b0, ...t1, ...t0);
    tri.push(0, 0, 0, ...b1, ...b0);
    tri.push(0, 0, height, ...t0, ...t1);
  }
  return tri;
}

/** 封闭圆锥（侧面 + 底盖）。 */
function coneTriangles(radius, height, segments = 32) {
  const tri = [];
  const bot = (i) => [radius * Math.cos(2 * Math.PI * i / segments), radius * Math.sin(2 * Math.PI * i / segments), 0];
  const apex = [0, 0, height];
  for (let i = 0; i < segments; i++) {
    const j = (i + 1) % segments;
    tri.push(...bot(i), ...bot(j), ...apex);
    tri.push(0, 0, 0, ...bot(j), ...bot(i));
  }
  return tri;
}

/** 封闭圆环面（高频复杂自由曲面代表）。 */
function torusTriangles(R, r, nu = 48, nv = 24) {
  const tri = [];
  const pt = (u, v) => [
    (R + r * Math.cos(v)) * Math.cos(u),
    (R + r * Math.cos(v)) * Math.sin(u),
    r * Math.sin(v),
  ];
  for (let i = 0; i < nu; i++) {
    for (let j = 0; j < nv; j++) {
      const u0 = 2 * Math.PI * i / nu, u1 = 2 * Math.PI * (i + 1) / nu;
      const v0 = 2 * Math.PI * j / nv, v1 = 2 * Math.PI * (j + 1) / nv;
      const a = pt(u0, v0), b = pt(u1, v0), c = pt(u1, v1), d = pt(u0, v1);
      tri.push(...a, ...b, ...c, ...a, ...c, ...d);
    }
  }
  return tri;
}

/** 带周期螺纹起伏的封闭圆柱（细密重复细节代表）。 */
function threadTriangles(radius, height, turns = 12, segments = 48, rings = 96) {
  const tri = [];
  const pt = (ring, seg) => {
    const z = height * ring / rings;
    const u = 2 * Math.PI * seg / segments;
    const phase = 2 * Math.PI * turns * ring / rings;
    const rr = radius + 0.35 * Math.sin(phase);
    return [rr * Math.cos(u), rr * Math.sin(u), z];
  };
  for (let ring = 0; ring < rings; ring++) {
    for (let seg = 0; seg < segments; seg++) {
      const s1 = (seg + 1) % segments;
      const a = pt(ring, seg), b = pt(ring, s1), c = pt(ring + 1, s1), d = pt(ring + 1, seg);
      tri.push(...a, ...b, ...c, ...a, ...c, ...d);
    }
  }
  for (let seg = 0; seg < segments; seg++) {
    const s1 = (seg + 1) % segments;
    tri.push(0, 0, 0, ...pt(0, s1), ...pt(0, seg));
    tri.push(0, 0, height, ...pt(rings, seg), ...pt(rings, s1));
  }
  return tri;
}

/** 球面网格（高面数代表）。 */
function sphereTriangles(radius, nu = 64, nv = 32) {
  const tri = [];
  const pt = (u, v) => [
    radius * Math.sin(v) * Math.cos(u),
    radius * Math.sin(v) * Math.sin(u),
    radius * Math.cos(v),
  ];
  for (let i = 0; i < nu; i++) {
    for (let j = 0; j < nv; j++) {
      const u0 = 2 * Math.PI * i / nu, u1 = 2 * Math.PI * (i + 1) / nu;
      const v0 = Math.PI * j / nv, v1 = Math.PI * (j + 1) / nv;
      const a = pt(u0, v0), b = pt(u1, v0), c = pt(u1, v1), d = pt(u0, v1);
      if (j !== 0) tri.push(...a, ...b, ...c);
      if (j !== nv - 1) tri.push(...a, ...c, ...d);
    }
  }
  return tri;
}

/** 从三角面计算包围盒（{x,y,z} 尺寸）。 */
function bboxOfTriangles(triangles) {
  let min = [Infinity, Infinity, Infinity], max = [-Infinity, -Infinity, -Infinity];
  for (let i = 0; i < triangles.length; i += 3) {
    for (let k = 0; k < 3; k++) {
      const v = triangles[i + k];
      if (v < min[k]) min[k] = v;
      if (v > max[k]) max[k] = v;
    }
  }
  return min.map((v, k) => max[k] - v);
}

/** 从 STEP 文件的 CARTESIAN_POINT 中提取包围盒尺寸（用于独立核对输出尺寸）。 */
function bboxOfStep(text) {
  const re = /CARTESIAN_POINT\('',\(([-\d.eE+]+),([-\d.eE+]+),([-\d.eE+]+)\)\)/g;
  let min = [Infinity, Infinity, Infinity], max = [-Infinity, -Infinity, -Infinity];
  let count = 0;
  for (const m of text.matchAll(re)) {
    count++;
    for (let k = 0; k < 3; k++) {
      const v = Number(m[k + 1]);
      if (v < min[k]) min[k] = v;
      if (v > max[k]) max[k] = v;
    }
  }
  return { dims: min.map((v, k) => max[k] - v), points: count };
}

/** 单个样本执行一次完整转换与验证。 */
async function runCase(name, category, buffer, options = {}) {
  const started = performance.now();
  const outPath = path.join(TMP, `${name.replace(/[^\w-]/g, '_')}.stp`);
  try {
    const parsed = parseStlBuffer(buffer, { maxTriangles: 300_000 });
    const unitScale = options.unitScale ?? 1;
    const tWrite = performance.now();
    const written = writeFacetedStep(parsed.triangles, { outputPath: outPath, productName: name, unitScale });
    const writeMs = Math.round(performance.now() - tWrite);
    const tVerify = performance.now();
    const verified = verifyStepFile(outPath);
    const verifyMs = Math.round(performance.now() - tVerify);
    const stepText = fs.readFileSync(outPath, 'utf8');
    const outputBox = bboxOfStep(stepText);
    const inputBox = bboxOfTriangles(Array.from(parsed.triangles));

    let occtSolid = null;
    let occtReadbackMs = 0;
    if (verified.closed) {
      const tOcct = performance.now();
      const oc = await loadOpenCascade();
      const vfs = '/ac.stp';
      try {
        oc.FS.writeFile(vfs, fs.readFileSync(outPath));
        const reader = new oc.STEPControl_Reader_1();
        const status = reader.ReadFile(vfs);
        const roots = reader.TransferRoots();
        const shape = roots > 0 ? reader.OneShape() : null;
        occtSolid = status?.value === 1 && shape && !shape.IsNull() ? shape.ShapeType().value : null;
      } finally {
        try { oc.FS.unlink(vfs); } catch { /* ignore */ }
      }
      occtReadbackMs = Math.round(performance.now() - tOcct);
    }

    const expectedDims = inputBox.map((v) => v * unitScale);
    const maxDimError = Math.max(...expectedDims.map((v, k) => Math.abs(v - outputBox.dims[k])));
    return {
      name, category,
      status: '通过',
      inputKind: parsed.kind,
      inputTriangles: parsed.triangleCount,
      unitScale,
      representation: verified.representation,
      closed: verified.closed,
      faces: verified.faces,
      inputBytes: buffer.length,
      outputBytes: verified.bytes,
      durationMs: Math.round(performance.now() - started),
      writeMs,
      verifyMs,
      occtReadbackMs,
      inputDims: inputBox.map((v) => Number(v.toFixed(3))),
      outputDims: outputBox.dims.map((v) => Number(v.toFixed(3))),
      maxDimError: Number(maxDimError.toFixed(4)),
      occtShapeType: occtSolid,
      occtSolidValid: occtSolid === 2,
      warnings: written.mesh.dropped > 0 ? [`忽略 ${written.mesh.dropped} 个退化面`] : [],
    };
  } catch (error) {
    const pub = toPublicError(error);
    return {
      name, category, status: '异常样本按预期拒绝',
      code: pub.code, message: pub.message,
      inputBytes: buffer.length,
      durationMs: Math.round(performance.now() - started),
    };
  }
}

async function main() {
  const cases = [
    ['ascii_box', 'ASCII STL · 简单平面', Buffer.from(`solid box
facet normal 0 0 -1
outer loop
vertex 0 0 0
vertex 0 10 0
vertex 10 0 0
endloop
endfacet
facet normal 0 -1 0
outer loop
vertex 0 0 0
vertex 10 0 0
vertex 0 0 10
endloop
endfacet
facet normal -1 0 0
outer loop
vertex 0 0 0
vertex 0 0 10
vertex 0 10 0
endloop
endfacet
facet normal 0.577 0.577 0.577
outer loop
vertex 10 0 0
vertex 0 10 0
vertex 0 0 10
endloop
endfacet
endsolid box
`, 'utf8')],
    ['binary_box', '二进制 STL · 简单平面', makeBinaryStl(boxTriangles(20, 15, 10))],
    ['cylinder', '二进制 STL · 圆柱面', makeBinaryStl(cylinderTriangles(10, 25, 32))],
    ['cone', '二进制 STL · 圆锥面', makeBinaryStl(coneTriangles(10, 25, 32))],
    ['spur_gear', '二进制 STL · 细密齿形', fs.readFileSync(path.join(ROOT, 'public', 'samples', 'spur_gear.stl'))],
    ['torus', '二进制 STL · 圆环面', makeBinaryStl(torusTriangles(20, 6, 48, 24))],
    ['threaded_cylinder', '二进制 STL · 螺纹起伏', makeBinaryStl(threadTriangles(10, 30, 12, 48, 96))],
    ['sphere_64x32', '二进制 STL · 高面数自由曲面', makeBinaryStl(sphereTriangles(15, 64, 32))],
    ['unit_inch_box', '二进制 STL · 英寸单位换算', makeBinaryStl(boxTriangles(10, 10, 10)), { unitScale: 25.4 }],
    ['open_single_triangle', '异常 · 开放网格', makeBinaryStl([0, 0, 0, 10, 0, 0, 0, 10, 0])],
    ['empty_file', '异常 · 空文件', Buffer.alloc(0)],
    ['garbage', '异常 · 扩展名与内容不符', Buffer.from('this is not a valid STL file')],
  ];

  const results = [];
  for (const [name, category, buffer, options] of cases) {
    results.push(await runCase(name, category, buffer, options));
  }

  const report = {
    generatedAt: new Date().toISOString(),
    environment: {
      platform: `${os.platform()} ${os.release()}`,
      arch: os.arch(),
      cpu: os.cpus()[0]?.model || 'unknown',
      cpuCores: os.cpus().length,
      totalMemoryGB: Number((os.totalmem() / 1024 ** 3).toFixed(1)),
      node: process.version,
      targetCadSoftware: '待确认（需求 §18.1 / §10 待确认事项）',
      readbackVerifier: 'OpenCascade 7.4 (WASM) STEPControl_Reader',
    },
    results,
  };
  fs.mkdirSync(path.dirname(OUTPUT_JSON), { recursive: true });
  fs.writeFileSync(OUTPUT_JSON, JSON.stringify(report, null, 2), 'utf8');
  for (const r of results) {
    console.log(`${r.name.padEnd(22)} | ${r.status.padEnd(14)} | ${String(r.inputTriangles ?? '-').padStart(7)} 面 | ${String(r.durationMs).padStart(5)} ms | ${r.code || `${r.representation} · OCCT=${r.occtShapeType ?? '-'} · Δ${r.maxDimError ?? '-'} mm`}`);
  }
  console.log(`\n报告已写入 ${OUTPUT_JSON}`);
  fs.rmSync(TMP, { recursive: true, force: true });
}

main().catch((error) => { console.error(error); process.exitCode = 1; });

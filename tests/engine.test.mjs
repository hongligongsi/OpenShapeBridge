import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseStlBuffer } from '../server/engine/stl.mjs';
import { writeFacetedStep, fmtStepReal, buildMeshTopology } from '../server/engine/step-writer.mjs';
import { verifyStepFile } from '../server/engine/step-verify.mjs';
import { convertIgesToStep, loadOpenCascade } from '../server/engine/iges.mjs';
import { resolveBridge, tokenizeCommand } from '../server/engine/bridge.mjs';
import { MAX_FILE_BYTES, MAX_FILE_MB } from '../server/config.mjs';
import { resolveUnit, UNITS, DEFAULT_UNIT, OUTPUT_UNIT } from '../server/units.mjs';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const GEAR = path.join(ROOT, 'public', 'samples', 'spur_gear.stl');
const IGES = path.join(ROOT, 'tests', 'fixtures', 'mounting_block.igs');
const TMP = fs.mkdtempSync(path.join(os.tmpdir(), 'cx-engine-test-'));
const TETRA_ASCII = `solid t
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
endsolid t
`;

test.after(() => { fs.rmSync(TMP, { recursive: true, force: true }); });

test('上限配置：200 MB 是硬约束', () => {
  assert.equal(MAX_FILE_MB, 200);
  assert.equal(MAX_FILE_BYTES, 200 * 1024 * 1024);
});

test('格式化 STEP 实数时总带小数点且没有 -0.0', () => {
  assert.equal(fmtStepReal(0), '0.0');
  assert.equal(fmtStepReal(-0.00000000001), '0.0');
  assert.equal(fmtStepReal(12), '12.0');
  assert.equal(fmtStepReal(1.23456789), '1.23456789');
  assert.equal(fmtStepReal(-3.5), '-3.5');
});

test('STL 解析：ASCII 与二进制都能得到正确的三角面数量', () => {
  const ascii = parseStlBuffer(Buffer.from(TETRA_ASCII, 'utf8'), { maxTriangles: 100 });
  assert.equal(ascii.kind, 'ascii');
  assert.equal(ascii.triangleCount, 4);
  assert.equal(ascii.triangles.length, 36);

  const binary = parseStlBuffer(fs.readFileSync(GEAR), { maxTriangles: 1000 });
  assert.equal(binary.kind, 'binary');
  assert.equal(binary.triangleCount, 576);
  assert.equal(binary.triangles.length, 576 * 9);
  assert.match(binary.header, /OpenShapeBridge sample/);
});

test('STL 解析：损坏文件与超密网格会给出稳定错误码', () => {
  assert.throws(
    () => parseStlBuffer(Buffer.from('not an stl at all'), { maxTriangles: 100 }),
    (error) => error.code === 'E_STL_FORMAT',
  );
  assert.throws(
    () => parseStlBuffer(fs.readFileSync(GEAR), { maxTriangles: 10 }),
    (error) => error.code === 'E_MESH_TOO_DENSE',
  );
  assert.throws(
    () => parseStlBuffer(Buffer.alloc(0), { maxTriangles: 100 }),
    (error) => error.code === 'E_STL_FORMAT',
  );
});

test('STL → STEP：齿轮输出为封闭实体，并通过 OpenCascade 回读为 solid', async () => {
  const out = path.join(TMP, 'gear.stp');
  const parsed = parseStlBuffer(fs.readFileSync(GEAR), { maxTriangles: 300_000 });
  const written = writeFacetedStep(parsed.triangles, { outputPath: out, productName: '测试 齿轮.STL' });
  assert.equal(written.closed, true);
  assert.equal(written.representation, 'solid');
  assert.equal(written.mesh.triangles, 576);
  assert.equal(written.mesh.dropped, 0);
  assert.match(written.sha256, /^[0-9a-f]{64}$/);
  assert.equal(fs.statSync(out).size, written.bytes);

  const verified = verifyStepFile(out);
  assert.equal(verified.ok, true);
  assert.equal(verified.faces, 576);
  assert.equal(verified.closed, true);
  assert.equal(verified.representation, 'solid');

  const text = fs.readFileSync(out, 'utf8');
  assert.match(text, /FILE_SCHEMA\(\('AUTOMOTIVE_DESIGN/);
  assert.match(text, /PRODUCT\('model'/); // 中文产品名会被安全地收敛为 ASCII
  assert.match(text, /MANIFOLD_SOLID_BREP/);
  assert.match(text, /CLOSED_SHELL/);
  assert.match(text, /SI_UNIT\(\.MILLI\.,\.METRE\.\)/);

  // 关键质量门：用 OpenCascade 的 STEP 读取器独立回读，确认真的是有效封闭实体。
  const oc = await loadOpenCascade();
  oc.FS.writeFile('/vg.stp', fs.readFileSync(out));
  const reader = new oc.STEPControl_Reader_1();
  const status = reader.ReadFile('/vg.stp');
  assert.equal(status.value, 1, 'STEP 读取状态应为 IFSelect_RetDone');
  const roots = reader.TransferRoots();
  assert.equal(roots, 1);
  const shape = reader.OneShape();
  assert.equal(shape.IsNull(), false);
  assert.equal(shape.ShapeType().value, 2, 'ShapeType 2 = TopAbs_SOLID');
  oc.FS.unlink('/vg.stp');
});

test('STL → STEP：开放网格如实输出为曲面壳体而非伪造成实体', () => {
  const open = `solid open
facet normal 0 0 1
outer loop
vertex 0 0 0
vertex 10 0 0
vertex 0 10 0
endloop
endfacet
endsolid open
`;
  const parsed = parseStlBuffer(Buffer.from(open, 'utf8'), { maxTriangles: 100 });
  const out = path.join(TMP, 'open.stp');
  const written = writeFacetedStep(parsed.triangles, { outputPath: out, productName: 'open' });
  assert.equal(written.closed, false);
  assert.equal(written.mesh.openEdges, 3);
  const text = fs.readFileSync(out, 'utf8');
  assert.match(text, /SHELL_BASED_SURFACE_MODEL/);
  assert.match(text, /OPEN_SHELL/);
  assert.doesNotMatch(text, /MANIFOLD_SOLID_BREP/);
  const verified = verifyStepFile(out);
  assert.equal(verified.representation, 'surface');
  assert.equal(verified.faces, 1);
});

test('IGES → STEP：内置 OpenCascade 引擎可完成真实转换', async () => {
  const out = path.join(TMP, 'block.stp');
  const result = await convertIgesToStep(IGES, out);
  assert.equal(result.representation, 'surface');
  assert.equal(result.faces, 6);
  assert.ok(result.bytes > 5000);
  const verified = verifyStepFile(out);
  assert.equal(verified.faces, 6);
  const text = fs.readFileSync(out, 'utf8');
  assert.match(text, /ISO-10303-21;/);
  assert.match(text, /ADVANCED_FACE/);
});

test('单位策略：默认毫米，可选源坐标单位按系数换算为毫米 STEP', () => {
  assert.equal(DEFAULT_UNIT, 'mm');
  assert.equal(OUTPUT_UNIT, 'mm');
  assert.equal(resolveUnit(undefined).scaleToMm, 1);
  assert.equal(resolveUnit('cm').scaleToMm, 10);
  assert.equal(resolveUnit('m').scaleToMm, 1000);
  assert.equal(resolveUnit('in').scaleToMm, 25.4);
  assert.equal(UNITS.mm.label, '毫米 (mm)');
  assert.throws(() => resolveUnit('furlong'), (error) => error.code === 'E_UNIT_INVALID');

  const parsed = parseStlBuffer(Buffer.from(TETRA_ASCII, 'utf8'), { maxTriangles: 100 });
  const out = path.join(TMP, 'inch.stp');
  const written = writeFacetedStep(parsed.triangles, { outputPath: out, unitScale: 25.4 });
  assert.equal(written.unitScale, 25.4);
  assert.equal(written.outputUnit, 'mm');
  assert.equal(written.closed, true);
  const text = fs.readFileSync(out, 'utf8');
  // 源坐标 10 英寸 = 254 毫米；STEP 中单位声明仍为毫米。
  assert.match(text, /CARTESIAN_POINT\('',\(254\.0,0\.0,0\.0\)\)/);
  assert.match(text, /SI_UNIT\(\.MILLI\.,\.METRE\.\)/);
});

test('桥接配置解析：默认未接入，自定义模板需要 {input} 与 {output}', () => {
  const empty = resolveBridge({ PATH: '' });
  assert.equal(empty.configured, false);
  assert.equal(empty.kind, null);

  const custom = resolveBridge({ CX_BRIDGE_CMD: '"C:\\Tools\\cad conv.exe" --in {input} --out {output} --format {format}' });
  assert.equal(custom.configured, true);
  assert.equal(custom.kind, 'custom');
  assert.deepEqual(tokenizeCommand('"C:\\Tools\\cad conv.exe" --in {input}'), ['C:\\Tools\\cad conv.exe', '--in', '{input}']);

  const invalid = resolveBridge({ CX_BRIDGE_CMD: 'converter.exe --in {input}' });
  assert.equal(invalid.configured, false);
  assert.match(invalid.detail, /\{output\}/);

  const cm = resolveBridge({ CX_CROSSMANAGER_CMD: path.join(TMP, 'missing.exe') });
  assert.equal(cm.configured, false);
  assert.match(cm.detail, /缺少/);
});

test('网格准确率：噪声焊点、翻反面修复与朝外法向', () => {
  const size = 10;
  const tol = size * Math.sqrt(3) * 5e-7;
  // 构造边长 10 的封闭立方体（12 面），并给同一几何点施加跨量化格边界的抖动。
  const v = [
    [0, 0, 0], [size, 0, 0], [size, size, 0], [0, size, 0],
    [0, 0, size], [size, 0, size], [size, size, size], [0, size, size],
  ];
  const quad = (a, b, c, d) => [v[a], v[b], v[c], v[a], v[c], v[d]].flat();
  const cube = [
    ...quad(0, 3, 2, 1), ...quad(4, 5, 6, 7),
    ...quad(0, 1, 5, 4), ...quad(1, 2, 6, 5),
    ...quad(2, 3, 7, 6), ...quad(3, 0, 4, 7),
  ];
  const noisy = cube.map((val, i) => {
    const axis = i % 3;
    const sign = Math.floor(i / 3) % 2 === 0 ? -1 : 1;
    return val + sign * tol * (axis === 0 ? 0.45 : axis === 1 ? -0.4 : 0.35);
  });
  const mesh = buildMeshTopology(Float64Array.from(noisy));
  assert.equal(mesh.closed, true);
  assert.equal(mesh.stats.vertices, 8);
  assert.equal(mesh.stats.openEdges, 0);

  // 翻反一个三角面后应自动修复为一致朝外实体
  const flipped = Float64Array.from(cube);
  [flipped[3], flipped[6]] = [flipped[6], flipped[3]];
  [flipped[4], flipped[7]] = [flipped[7], flipped[4]];
  [flipped[5], flipped[8]] = [flipped[8], flipped[5]];
  const repaired = buildMeshTopology(flipped);
  assert.equal(repaired.closed, true);
  assert.equal(repaired.stats.inconsistentEdges, 0);
  assert.equal(repaired.stats.repairedFaces > 0, true);
});

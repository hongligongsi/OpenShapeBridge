import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import http from 'node:http';
import { fileURLToPath } from 'node:url';
import { createApp } from '../server/app.mjs';
import { MAX_FILE_BYTES } from '../server/config.mjs';
import { zipSync, strToU8 } from 'fflate';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const GEAR = fs.readFileSync(path.join(ROOT, 'public', 'samples', 'spur_gear.stl'));
const IGES = fs.readFileSync(path.join(ROOT, 'tests', 'fixtures', 'mounting_block.igs'));
const REF_STEP = fs.readFileSync(path.join(ROOT, 'tests', 'fixtures', 'reference_block.stp'));
const MOCK_BRIDGE = path.join(ROOT, 'tests', 'fixtures', 'mock-bridge.mjs');
const TMP_ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'cx-api-test-'));

let server;
let manager;
let base;
let dataDir;

test.before(async () => {
  dataDir = path.join(TMP_ROOT, 'data');
  const app = createApp({ dataDir });
  manager = app.locals.manager;
  server = http.createServer(app);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  base = `http://127.0.0.1:${server.address().port}`;
});

test.after(async () => {
  manager.shutdown();
  await new Promise((resolve) => server.close(resolve));
  fs.rmSync(TMP_ROOT, { recursive: true, force: true });
});

async function upload(name, buffer) {
  return fetch(`${base}/api/files?name=${encodeURIComponent(name)}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/octet-stream' },
    body: buffer,
  });
}

async function waitJob(id, timeoutMs = 45_000) {
  const start = Date.now();
  for (;;) {
    const res = await fetch(`${base}/api/jobs/${id}`);
    const body = await res.json();
    if (body.job && (body.job.status === 'done' || body.job.status === 'error')) return body.job;
    if (Date.now() - start > timeoutMs) throw new Error(`job ${id} timeout, last=${JSON.stringify(body.job?.status)}`);
    await new Promise((r) => setTimeout(r, 150));
  }
}

test('基础接口与安全响应头', async () => {
  const health = await fetch(`${base}/api/health`);
  assert.equal(health.status, 200);
  assert.match(health.headers.get('content-security-policy'), /default-src 'self'/);
  assert.match(health.headers.get('content-security-policy'), /connect-src 'self'/);
  assert.equal(health.headers.get('x-content-type-options'), 'nosniff');
  assert.equal(health.headers.get('x-frame-options'), 'DENY');
  assert.equal((await health.json()).ok, true);

  const capsRes = await fetch(`${base}/api/capabilities`);
  const caps = await capsRes.json();
  assert.equal(caps.limits.maxFileMB, 200);
  assert.equal(caps.limits.maxFileBytes, 200 * 1024 * 1024);
  assert.equal(caps.output.ext, 'stp');
  assert.deepEqual(
    caps.formats.map((f) => f.key),
    ['STEP', 'STL', 'OBJ', '3MF', 'PLY', 'GLB', 'IGES', 'X_T', 'JT', 'SAT', '3DM', 'GLTF', 'PRT', 'SLDPRT', 'SLDASM', 'IFC', 'DWG', 'DXF'],
  );
  const stl = caps.engines.find((e) => e.id === 'stl');
  assert.equal(stl.status, 'ready');
  assert.equal(caps.engines.find((e) => e.id === 'iges').status, 'ready');
});

test('Host 白名单阻断非本机请求', async () => {
  const status = await new Promise((resolve, reject) => {
    const req = http.request({ host: '127.0.0.1', port: server.address().port, path: '/api/health', headers: { Host: 'evil.example' } }, (res) => {
      res.resume();
      res.on('end', () => resolve(res.statusCode));
    });
    req.on('error', reject);
    req.end();
  });
  assert.equal(status, 403);
});

test('STL 拒绝：不支持的扩展名与空文件', async () => {
  const bad = await upload('payload.exe', Buffer.from('MZ'));
  assert.equal(bad.status, 415);
  assert.equal((await bad.json()).code, 'E_UNSUPPORTED_FORMAT');

  const empty = await upload('empty.stl', Buffer.alloc(0));
  assert.equal(empty.status, 400);
  assert.equal((await empty.json()).code, 'E_EMPTY_FILE');
});

test('超过 200 MB 的 STL 在写入磁盘前被拒绝（413）', async () => {
  const result = await new Promise((resolve) => {
    const req = http.request({
      host: '127.0.0.1',
      port: server.address().port,
      path: '/api/files?name=toolarge.stl',
      method: 'POST',
      headers: { 'Content-Type': 'application/octet-stream', 'Content-Length': String(MAX_FILE_BYTES + 1) },
    }, (res) => {
      let data = '';
      res.on('data', (c) => { data += c; });
      res.on('end', () => resolve({ status: res.statusCode, body: data }));
    });
    req.on('error', () => resolve({ status: 0, body: '' }));
    req.end();
  });
  assert.equal(result.status, 413);
  const body = JSON.parse(result.body);
  assert.equal(body.code, 'E_FILE_TOO_LARGE');
  assert.match(body.message, /200 MB/);
  // 没有留下任何部分文件
  assert.deepEqual(fs.readdirSync(path.join(dataDir, 'uploads')), []);
});

test('完整流程：上传 STL → 转换 → 下载 STP → 在历史记录中可见', async () => {
  const uploadRes = await upload('齿轮 样件.STL', GEAR);
  assert.equal(uploadRes.status, 201);
  const { file } = await uploadRes.json();
  assert.equal(file.name, '齿轮 样件.STL');
  assert.equal(file.formatKey, 'STL');
  assert.equal(file.needsBridge, false);
  assert.equal(file.bridgeConfigured, true);
  assert.match(file.sha256, /^[0-9a-f]{64}$/);
  assert.equal(file.inputPath, undefined, '不应向前端暴露服务器路径');
  assert.equal(fs.existsSync(path.join(dataDir, 'uploads', `${file.id}.stl`)), true);

  const convertRes = await fetch(`${base}/api/convert`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ fileIds: [file.id] }),
  });
  assert.equal(convertRes.status, 202);
  const { jobs } = await convertRes.json();
  assert.equal(jobs.length, 1);
  const job = await waitJob(jobs[0].id);
  assert.equal(job.status, 'done', JSON.stringify(job.error));
  assert.equal(job.progress, 100);
  assert.equal(job.result.representation, 'solid');
  assert.equal(job.result.outputStats.faces, 576);
  assert.equal(job.result.outputStats.closed, true);
  assert.equal(job.outputAvailable, true);
  assert.match(job.downloadName, /\.stp$/);

  // 成功后输入副本立即删除，减少敏感数据驻留。
  assert.equal(fs.existsSync(path.join(dataDir, 'uploads', `${file.id}.stl`)), false);
  assert.equal(fs.readdirSync(path.join(dataDir, 'uploads')).length, 0);

  const dl = await fetch(`${base}${job.downloadUrl}`);
  assert.equal(dl.status, 200);
  assert.equal(dl.headers.get('content-type'), 'model/step');
  assert.match(dl.headers.get('content-disposition'), /filename\*=UTF-8''/);
  const stepText = await dl.text();
  assert.match(stepText, /ISO-10303-21;/);
  assert.match(stepText, /MANIFOLD_SOLID_BREP/);
  assert.match(stepText, /CLOSED_SHELL/);
  assert.match(stepText, /END-ISO-10303-21;/);

  const historyRes = await fetch(`${base}/api/jobs`);
  const history = await historyRes.json();
  assert.equal(history.jobs[0].id, job.id);
  assert.equal(history.jobs[0].status, 'done');
});

test('完整流程：上传 IGES → 转换 → 曲面模型 STEP', async () => {
  const uploadRes = await upload('mounting_block.igs', IGES);
  assert.equal(uploadRes.status, 201);
  const { file } = await uploadRes.json();
  assert.equal(file.formatKey, 'IGES');
  const convertRes = await fetch(`${base}/api/convert`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ fileIds: [file.id] }),
  });
  const { jobs } = await convertRes.json();
  const job = await waitJob(jobs[0].id);
  assert.equal(job.status, 'done', JSON.stringify(job.error));
  assert.equal(job.result.engine, 'OpenCascade 7.4 (WASM)');
  assert.equal(job.result.outputStats.faces, 6);
  assert.equal(job.result.representation, 'surface');
  assert.ok(job.result.warnings.some((w) => /曲面/.test(w)));
  const dl = await fetch(`${base}${job.downloadUrl}`);
  assert.equal(dl.status, 200);
  assert.match(await dl.text(), /ADVANCED_FACE/);
});

test('原生 CAD 格式：未接入桥接引擎时明确报 E_BRIDGE_REQUIRED，不伪造输出', async () => {
  delete process.env.CX_BRIDGE_CMD;
  delete process.env.CX_CROSSMANAGER_CMD;
  const uploadRes = await upload('assembly.x_t', Buffer.from('PARASOLID placeholder for test'));
  assert.equal(uploadRes.status, 201);
  const { file } = await uploadRes.json();
  assert.equal(file.formatKey, 'X_T');
  assert.equal(file.needsBridge, true);
  assert.equal(file.bridgeConfigured, false);

  const convertRes = await fetch(`${base}/api/convert`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ fileIds: [file.id] }),
  });
  const { jobs } = await convertRes.json();
  const job = await waitJob(jobs[0].id);
  assert.equal(job.status, 'error');
  assert.equal(job.error.code, 'E_BRIDGE_REQUIRED');
  assert.match(job.error.message, /原生 CAD/);
  assert.ok(job.error.hint.length > 10);
  assert.equal(job.outputAvailable, false);
  const dl = await fetch(`${base}/api/jobs/${job.id}/download`);
  assert.equal(dl.status, 410);

  // 失败时保留输入，便于用户接入桥接后直接重试。
  assert.equal(fs.existsSync(path.join(dataDir, 'uploads', `${file.id}.x_t`)), true);
});

test('自定义桥接命令：接通后 X_T 可转换并校验输出', async () => {
  const previous = process.env.CX_BRIDGE_CMD;
  process.env.CX_BRIDGE_CMD = `"${process.execPath}" "${MOCK_BRIDGE}" {input} {output} {format}`;
  try {
    const caps = await (await fetch(`${base}/api/capabilities`)).json();
    assert.equal(caps.bridge.configured, true);
    assert.equal(caps.bridge.kind, 'custom');
    const uploadRes = await upload('assembly.x_t', Buffer.from('PARASOLID placeholder for test'));
    const { file } = await uploadRes.json();
    assert.equal(file.bridgeConfigured, true);

    const convertRes = await fetch(`${base}/api/convert`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ fileIds: [file.id] }),
    });
    const { jobs } = await convertRes.json();
    const job = await waitJob(jobs[0].id);
    assert.equal(job.status, 'done', JSON.stringify(job.error));
    assert.equal(job.result.engine, '自定义桥接命令');
    assert.equal(job.result.representation, 'solid');
    assert.equal(job.result.outputStats.faces, 4);
  } finally {
    if (previous === undefined) delete process.env.CX_BRIDGE_CMD;
    else process.env.CX_BRIDGE_CMD = previous;
  }
});

test('隐私姿态：如实展示未认证状态与已落实的技术控制', async () => {
  const res = await fetch(`${base}/api/security/posture`);
  const { posture } = await res.json();
  assert.equal(posture.runtime.bindAddress, '127.0.0.1');
  assert.equal(posture.runtime.telemetry, false);
  assert.equal(posture.runtime.externalAssets, false);
  assert.ok(posture.checks.length >= 6);
  assert.ok(posture.checks.every((c) => c.ok === true));
  assert.equal(posture.certificate.status, 'not_certified');
  assert.equal(posture.certificate.certificateNumber, null);
  assert.match(posture.certificate.statement, /尚未取得证书/);
  assert.ok(posture.controls.some((c) => c.implemented === false), '应如实标注需组织层面准备的控制项');
  assert.ok(posture.data.historyRecords >= 3);
});

test('移除上传文件：DELETE /api/files/:id 删除暂存文件并同步释放磁盘', async () => {
  const up = await upload('remove-me.x_t', Buffer.from('placeholder parasolid'));
  assert.equal(up.status, 201);
  const { file } = await up.json();
  const stored = path.join(dataDir, 'uploads', `${file.id}.x_t`);
  assert.equal(fs.existsSync(stored), true);

  const del = await fetch(`${base}/api/files/${file.id}`, { method: 'DELETE' });
  assert.equal(del.status, 200);
  assert.equal((await del.json()).removed, true);
  assert.equal(fs.existsSync(stored), false, '暂存文件应被删除');

  const again = await fetch(`${base}/api/files/${file.id}`, { method: 'DELETE' });
  assert.equal(again.status, 404);
  assert.equal((await again.json()).code, 'E_FILE_NOT_FOUND');
});

test('单位换算：STL 源英寸经 API 转换后 STEP 坐标放大 25.4 倍', async () => {
  const asciiTetra = `solid t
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
  const up = await upload('inch-tetra.stl', Buffer.from(asciiTetra, 'utf8'));
  assert.equal(up.status, 201);
  const { file } = await up.json();
  const res = await fetch(`${base}/api/convert`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fileIds: [file.id], unit: 'in' }),
  });
  assert.equal(res.status, 202);
  const job = await waitJob((await res.json()).jobs[0].id);
  assert.equal(job.status, 'done');
  assert.equal(job.sourceUnit, 'in');
  assert.equal(job.outputUnit, 'mm');
  assert.equal(job.result.unitScale, 25.4);
  const step = Buffer.from(await (await fetch(`${base}/api/jobs/${job.id}/download`)).arrayBuffer()).toString('utf8');
  assert.match(step, /CARTESIAN_POINT\('',\(254\.0,0\.0,0\.0\)\)/);
  assert.match(step, /SI_UNIT\(\.MILLI\.,\.METRE\.\)/);
});

test('取消任务：排队中取消不会启动，也不影响后续任务', async () => {
  const up1 = await upload('cancel-first.stl', GEAR);
  const up2 = await upload('cancel-second.stl', GEAR);
  const f1 = (await up1.json()).file;
  const f2 = (await up2.json()).file;
  const created = await (await fetch(`${base}/api/convert`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fileIds: [f1.id, f2.id] }),
  })).json();
  const [first, second] = created.jobs;
  assert.ok(['queued', 'converting'].includes(first.status));

  const cancel = await fetch(`${base}/api/jobs/${first.id}/cancel`, { method: 'POST' });
  assert.equal(cancel.status, 200);
  assert.equal((await cancel.json()).job.status, 'cancelled');

  const done = await waitJob(second.id);
  assert.equal(done.status, 'done');
  const cancelled = (await (await fetch(`${base}/api/jobs/${first.id}`)).json()).job;
  assert.equal(cancelled.status, 'cancelled');
  assert.equal(cancelled.downloadUrl, null);

  const again = await fetch(`${base}/api/jobs/${first.id}/cancel`, { method: 'POST' });
  assert.equal((await again.json()).job.status, 'cancelled');
});

test('压缩包导入：ZIP 内有效 STL 入队，不支持文件单独拒绝；加密与嵌套被拦截', async () => {
  const zip = zipSync({
    'models/gear.stl': new Uint8Array(GEAR),
    'notes/readme.txt': strToU8('not a model'),
  });
  const res = await fetch(`${base}/api/archive?name=${encodeURIComponent('models.zip')}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/octet-stream' },
    body: Buffer.from(zip),
  });
  assert.equal(res.status, 201);
  const body = await res.json();
  assert.equal(body.files.length, 1);
  assert.equal(body.files[0].name, 'gear.stl');
  assert.equal(body.rejected.length, 1);
  assert.equal(body.rejected[0].code, 'E_UNSUPPORTED_FORMAT');

  const converted = await (await fetch(`${base}/api/convert`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fileIds: [body.files[0].id] }),
  })).json();
  assert.equal((await waitJob(converted.jobs[0].id)).status, 'done');

  // 把 ZIP 的通用位标志置为加密（bit 0 = 1），验证加密包被明确拒绝。
  const encrypted = Buffer.from(zip);
  encrypted.writeUInt16LE(0x0001, 6); // 本地文件头通用位标志
  const cd = encrypted.indexOf(Buffer.from([0x50, 0x4b, 0x01, 0x02]));
  assert.ok(cd > 0);
  encrypted.writeUInt16LE(0x0001, cd + 8); // 中央目录通用位标志
  const encRes = await fetch(`${base}/api/archive?name=${encodeURIComponent('locked.zip')}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/octet-stream' },
    body: encrypted,
  });
  assert.equal(encRes.status, 400);
  assert.equal((await encRes.json()).code, 'E_ARCHIVE_ENCRYPTED');

  const nestedZip = zipSync({ 'inner.zip': new Uint8Array(zip) });
  const nestedRes = await fetch(`${base}/api/archive?name=${encodeURIComponent('nested.zip')}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/octet-stream' },
    body: Buffer.from(nestedZip),
  });
  assert.equal(nestedRes.status, 400);
  assert.equal((await nestedRes.json()).code, 'E_ARCHIVE_NESTED');
});

test('IGES 进度不伪造百分比；输出定位接口可返回目录', async () => {
  const up = await upload('block.igs', IGES);
  const { file } = await up.json();
  const created = await (await fetch(`${base}/api/convert`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fileIds: [file.id] }),
  })).json();
  const job = await waitJob(created.jobs[0].id);
  assert.equal(job.status, 'done');
  assert.equal(job.progress, 100);
  const reveal = await fetch(`${base}/api/jobs/${job.id}/reveal`, { method: 'POST' });
  assert.equal(reveal.status, 200);
  const revealed = await reveal.json();
  assert.equal(revealed.directory, path.join(dataDir, 'outputs'));
});

test('彻底清除：删除全部上传、输出、临时文件与历史记录', async () => {
  const clearRes = await fetch(`${base}/api/maintenance/clear`, { method: 'POST' });
  assert.equal(clearRes.status, 200);
  assert.equal((await clearRes.json()).cleared, true);
  const history = await (await fetch(`${base}/api/jobs`)).json();
  assert.equal(history.jobs.length, 0);
  for (const sub of ['uploads', 'outputs', 'tmp']) {
    assert.deepEqual(fs.readdirSync(path.join(dataDir, sub)), [], `${sub} 应为空`);
  }
  const posture = (await (await fetch(`${base}/api/security/posture`)).json()).posture;
  assert.equal(posture.data.historyRecords, 0);
});

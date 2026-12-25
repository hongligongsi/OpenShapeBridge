/**
 * 生成演示用的直齿轮 STL（二进制、封闭流形）。
 * 用法：npm run samples
 * 输出：public/samples/spur_gear.stl
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const OUT = path.join(ROOT, 'public', 'samples', 'spur_gear.stl');

const TEETH = 18;
const R_TIP = 28;
const R_ROOT = 21.5;
const R_BORE = 8;
const HALF_H = 5;

const segments = []; // 每个齿 4 个外轮廓点：[根部起点, 齿顶起点, 齿顶终点, 根部终点]
const pitch = (Math.PI * 2) / TEETH;
for (let k = 0; k < TEETH; k++) {
  const base = k * pitch;
  const pts = [
    [R_ROOT, base],
    [R_TIP, base + pitch * 0.2],
    [R_TIP, base + pitch * 0.5],
    [R_ROOT, base + pitch * 0.72],
  ];
  for (const [r, a] of pts) segments.push([r * Math.cos(a), r * Math.sin(a), a]);
}
const N = segments.length;
const outerTop = segments.map(([x, y]) => [x, y, HALF_H]);
const outerBot = segments.map(([x, y]) => [x, y, -HALF_H]);
const innerTop = segments.map(([, , a]) => [R_BORE * Math.cos(a), R_BORE * Math.sin(a), HALF_H]);
const innerBot = segments.map(([, , a]) => [R_BORE * Math.cos(a), R_BORE * Math.sin(a), -HALF_H]);

const triangles = [];
const tri = (a, b, c) => triangles.push([a, b, c]);
for (let i = 0; i < N; i++) {
  const j = (i + 1) % N;
  // 顶面（+Z 朝外）与底面（-Z 朝外）
  tri(outerTop[i], outerTop[j], innerTop[j]);
  tri(outerTop[i], innerTop[j], innerTop[i]);
  tri(outerBot[i], innerBot[j], outerBot[j]);
  tri(outerBot[i], innerBot[i], innerBot[j]);
  // 外齿侧壁（法线朝外）与内孔侧壁（法线朝孔轴）
  tri(outerTop[i], outerBot[i], outerBot[j]);
  tri(outerTop[i], outerBot[j], outerTop[j]);
  tri(innerTop[i], innerTop[j], innerBot[j]);
  tri(innerTop[i], innerBot[j], innerBot[i]);
}

function normal(a, b, c) {
  const ux = b[0] - a[0], uy = b[1] - a[1], uz = b[2] - a[2];
  const vx = c[0] - a[0], vy = c[1] - a[1], vz = c[2] - a[2];
  let nx = uy * vz - uz * vy, ny = uz * vx - ux * vz, nz = ux * vy - uy * vx;
  const len = Math.hypot(nx, ny, nz) || 1;
  return [nx / len, ny / len, nz / len];
}

const buffer = Buffer.alloc(84 + triangles.length * 50);
buffer.write('OpenShapeBridge sample · spur gear 18T (units: mm)', 0, 'utf8');
buffer.writeUInt32LE(triangles.length, 80);
let offset = 84;
for (const [a, b, c] of triangles) {
  const n = normal(a, b, c);
  for (const v of [...n, ...a, ...b, ...c]) { buffer.writeFloatLE(v, offset); offset += 4; }
  buffer.writeUInt16LE(0, offset);
  offset += 2;
}
fs.mkdirSync(path.dirname(OUT), { recursive: true });
fs.writeFileSync(OUT, buffer);
console.log(`已生成 ${path.relative(ROOT, OUT)}：${triangles.length} 个三角面，${buffer.length} 字节`);

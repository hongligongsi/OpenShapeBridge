import * as THREE from 'three';

/**
 * 近似 OBB（有向包围盒）：对顶点做 PCA（协方差矩阵 + Jacobi 特征分解），
 * 以三个主成分方向作为盒子的局部坐标轴，再投影求各轴范围。
 *
 * 说明：这不是「最小体积包围盒」的严格解，但对机械零件 / 装配体足够稳定，
 * 与截图里的 OBB 观感一致；计算量只与采样点数线性相关。
 */
export interface ObbResult {
  /** 盒子的中心（模型原始坐标系）。 */
  center: THREE.Vector3;
  /** 三个主轴上的尺寸（长宽高，按主成分从大到小）。 */
  size: THREE.Vector3;
  /** 局部坐标轴相对原始坐标系的旋转。 */
  quaternion: THREE.Quaternion;
  /** 局部坐标系下的包围盒（以中心为原点，helper 直接挂到 center+quaternion 的 Group 上）。 */
  localBox: THREE.Box3;
}

/** 3×3 对称矩阵的 Jacobi 特征分解；返回按特征值降序排列的特征向量（列向量）。 */
function jacobiEigen3(m: number[][], maxSweeps = 32): { values: number[]; vectors: number[][] } {
  // a 会被原地对角化；v 累积旋转，初始为单位阵。
  const a = m.map((row) => row.slice());
  const v = [
    [1, 0, 0],
    [0, 1, 0],
    [0, 0, 1],
  ];
  for (let sweep = 0; sweep < maxSweeps; sweep++) {
    let p = 0;
    let q = 1;
    let maxOff = Math.abs(a[0][1]);
    if (Math.abs(a[0][2]) > maxOff) {
      maxOff = Math.abs(a[0][2]);
      p = 0;
      q = 2;
    }
    if (Math.abs(a[1][2]) > maxOff) {
      maxOff = Math.abs(a[1][2]);
      p = 1;
      q = 2;
    }
    if (maxOff < 1e-12) break;
    const app = a[p][p];
    const aqq = a[q][q];
    const apq = a[p][q];
    const theta = 0.5 * Math.atan2(2 * apq, aqq - app);
    const c = Math.cos(theta);
    const s = Math.sin(theta);
    // 对行列 p/q 做 Givens 旋转：A' = G^T A G，V' = V G。
    for (let k = 0; k < 3; k++) {
      const akp = a[k][p];
      const akq = a[k][q];
      a[k][p] = c * akp - s * akq;
      a[k][q] = s * akp + c * akq;
    }
    for (let k = 0; k < 3; k++) {
      const apk = a[p][k];
      const aqk = a[q][k];
      a[p][k] = c * apk - s * aqk;
      a[q][k] = s * apk + c * aqk;
    }
    for (let k = 0; k < 3; k++) {
      const vkp = v[k][p];
      const vkq = v[k][q];
      v[k][p] = c * vkp - s * vkq;
      v[k][q] = s * vkp + c * vkq;
    }
  }
  const items = [0, 1, 2].map((i) => ({
    value: a[i][i],
    vec: [v[0][i], v[1][i], v[2][i]],
  }));
  items.sort((x, y) => y.value - x.value);
  return {
    values: items.map((it) => it.value),
    vectors: items.map((it) => it.vec),
  };
}

/**
 * 计算点集的近似 OBB。
 * @param positions 扁平坐标数组（每 stride 个数一个点）
 * @param stride 步长（3 表示 xyz）
 * @param maxSamples 采样上限（大网格等距抽样，控制 PCA 与投影耗时）
 */
export function computeOBB(positions: ArrayLike<number>, stride = 3, maxSamples = 20000): ObbResult | null {
  const pointCount = Math.floor(positions.length / stride);
  if (pointCount < 4) return null;
  const step = Math.max(1, Math.ceil(pointCount / maxSamples));

  // 第一遍：均值。
  let mx = 0;
  let my = 0;
  let mz = 0;
  let n = 0;
  for (let i = 0; i < pointCount; i += step) {
    const o = i * stride;
    mx += positions[o];
    my += positions[o + 1];
    mz += positions[o + 2];
    n++;
  }
  mx /= n;
  my /= n;
  mz /= n;

  // 第二遍：协方差。
  let cxx = 0;
  let cxy = 0;
  let cxz = 0;
  let cyy = 0;
  let cyz = 0;
  let czz = 0;
  for (let i = 0; i < pointCount; i += step) {
    const o = i * stride;
    const dx = positions[o] - mx;
    const dy = positions[o + 1] - my;
    const dz = positions[o + 2] - mz;
    cxx += dx * dx;
    cxy += dx * dy;
    cxz += dx * dz;
    cyy += dy * dy;
    cyz += dy * dz;
    czz += dz * dz;
  }
  const { vectors } = jacobiEigen3([
    [cxx / n, cxy / n, cxz / n],
    [cxy / n, cyy / n, cyz / n],
    [cxz / n, cyz / n, czz / n],
  ]);
  let ax = new THREE.Vector3(vectors[0][0], vectors[0][1], vectors[0][2]).normalize();
  let ay = new THREE.Vector3(vectors[1][0], vectors[1][1], vectors[1][2]).normalize();
  let az = new THREE.Vector3(vectors[2][0], vectors[2][1], vectors[2][2]).normalize();
  // 保证右手系（行列式为 +1），否则 quaternion 会出现镜像翻转。
  if (ax.clone().cross(ay).dot(az) < 0) {
    az = az.clone().negate();
  }

  // 投影到主轴方向求范围。
  let minX = Infinity;
  let minY = Infinity;
  let minZ = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  let maxZ = -Infinity;
  for (let i = 0; i < pointCount; i += step) {
    const o = i * stride;
    const px = positions[o] - mx;
    const py = positions[o + 1] - my;
    const pz = positions[o + 2] - mz;
    const lx = px * ax.x + py * ax.y + pz * ax.z;
    const ly = px * ay.x + py * ay.y + pz * ay.z;
    const lz = px * az.x + py * az.y + pz * az.z;
    if (lx < minX) minX = lx;
    if (lx > maxX) maxX = lx;
    if (ly < minY) minY = ly;
    if (ly > maxY) maxY = ly;
    if (lz < minZ) minZ = lz;
    if (lz > maxZ) maxZ = lz;
  }
  const lcx = (minX + maxX) / 2;
  const lcy = (minY + maxY) / 2;
  const lcz = (minZ + maxZ) / 2;
  const center = new THREE.Vector3(mx, my, mz)
    .addScaledVector(ax, lcx)
    .addScaledVector(ay, lcy)
    .addScaledVector(az, lcz);
  const localBox = new THREE.Box3(
    new THREE.Vector3(minX - lcx, minY - lcy, minZ - lcz),
    new THREE.Vector3(maxX - lcx, maxY - lcy, maxZ - lcz),
  );
  const quaternion = new THREE.Quaternion().setFromRotationMatrix(
    new THREE.Matrix4().makeBasis(ax, ay, az),
  );
  return {
    center,
    size: new THREE.Vector3(maxX - minX, maxY - minY, maxZ - minZ),
    quaternion,
    localBox,
  };
}

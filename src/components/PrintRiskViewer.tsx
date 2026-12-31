/**
 * PrintRiskViewer —— 打印风险分析页专属三维画布。
 *
 * 与装配体拆分页的 AssemblyViewer 共用同一套画布外壳（ViewerToolbar / ViewerSettingsPanel /
 * ViewerModal，以及 viewerShared 里的设置项、文案与格式化），但渲染对象不同：
 *   - 这里加载后端生成的 OSBRISK1 风险着色网格（面片坐标 + 低/中/高风险等级）；
 *   - 按等级拆成高 / 中 / 低三档分组 Mesh，保留分析结果的着色，而不是统一模型颜色；
 *   - 「结构树」对应风险分层：可逐档显示 / 隐藏，方便只看有风险的面片。
 *
 * 结构分两层（与 AssemblyViewer 一致）：
 *   1. createRiskScene：纯 Three.js 控制器，管理渲染器 / 相机 / 指针交互；
 *   2. PrintRiskViewer：React 组件，负责加载网格、工具栏、图例、风险分层、弹窗等界面与状态。
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import * as THREE from 'three';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
import {
  Box,
  Camera,
  Check,
  Compass,
  Crosshair,
  Eye,
  EyeOff,
  Home,
  Info,
  Layers,
  ListTree,
  Maximize2,
  Minimize2,
  Move,
  RotateCw,
  Ruler,
  Scissors,
  Sparkles,
  SwatchBook,
  Trash2,
  X,
  ZoomIn,
} from 'lucide-react';
import { fetchPrintRiskMesh } from '../lib/api';
import { computeOBB } from '../lib/obb';
import type { PrintRiskResult } from '../types';
import {
  DEFAULT_SETTINGS,
  EFFECT_OPTIONS,
  MATERIALS,
  SHARED_STR,
  cloneSettings,
  disposeObject,
  formatLen,
  formatMass,
  formatVolume,
  makeLabelSprite,
  unitLabel,
  useViewerSettings,
} from './viewer/viewerShared';
import type {
  BBoxType,
  EffectKey,
  SectionAxis,
  ViewerSettings,
} from './viewer/viewerShared';
import { ViewerToolbar } from './viewer/ViewerToolbar';
import type { ViewerTool } from './viewer/ViewerToolbar';
import { ViewerRotateDock } from './viewer/ViewerRotateDock';
import { ViewerSettingsPanel } from './viewer/ViewerSettingsPanel';
import { ViewerModal } from './viewer/ViewerModal';
import { ViewerPropsDialog } from './viewer/ViewerPropsDialog';

/* ------------------------------------------------------------------ *
 *  类型与常量
 * ------------------------------------------------------------------ */

export type RiskBandKey = 'high' | 'medium' | 'low';

export interface RiskViewerStats {
  triangles: number;
  vertices: number;
  /** 模型总表面积（mm²），由风险着色网格逐面累加。 */
  areaMM2: number;
  dims?: [number, number, number];
  /** 每档风险实际渲染的三角面数（用于结构树与提示条）。 */
  bandFaces: Record<RiskBandKey, number>;
}

export interface PrintRiskViewerProps {
  jobId: string;
  sourceName: string;
  formatLabel?: string;
  appVersion: string;
  /** 分析结果：图例阈值、薄壁区间与弹窗数据都取自这里（薄壁设置保存后会自动刷新）。 */
  result: PrintRiskResult;
  onStats?: (stats: RiskViewerStats) => void;
}

/** 画布着色（与结果卡片里的图例色点一致）与对应的 CSS 色值。 */
const RISK_HEX: Record<RiskBandKey, number> = { high: 0xe5484d, medium: 0xf5a423, low: 0x29bf8e };
const RISK_CSS: Record<RiskBandKey, string> = { high: '#e5484d', medium: '#f5a423', low: '#29bf8e' };
/** 风险分层固定按「高 → 中 → 低」展示。 */
const BAND_KEYS: RiskBandKey[] = ['high', 'medium', 'low'];
/** 薄壁区间设置单独持久化，避免与装配体画布互相影响。 */
const RISK_SETTINGS_STORAGE_KEY = 'osb.printrisk.viewer.settings.v1';

/* ------------------------------------------------------------------ *
 *  打印风险专属文案（与共享文案合并后使用）
 * ------------------------------------------------------------------ */

const RISK_STR = {
  zh: {
    riskLegend: '色标图示', riskTreeTitle: '结构树',
    riskHigh: '高风险', riskMedium: '中风险', riskLow: '低风险',
    riskThinTitle: '薄壁区间', showAll: '全部显示', hideAll: '全部隐藏',
    riskOnlyHint: '已隐藏低风险区域，仅显示中 / 高风险区域',
    riskShowAllHint: '已恢复显示全部风险区域',
    loading: '正在加载风险着色网格…',
    errorTitle: '风险着色预览不可用',
    propsTitle: '模型属性', propsFile: '文件名称',
    infoTitle: '基本信息', infoDims: '包围盒尺寸', infoVolume: '模型体积',
    infoWeight: '估算质量', infoMaterial: '预设材料', infoTriangles: '三角面数',
    infoRiskFaces: '风险面片', infoThreshold: '风险阈值', infoThin: '薄壁区域',
    infoNote: '体积取自分析结果统计；质量按预设材料密度估算，仅供打印用料参考。',
    helpTitle: '操作帮助',
    helpLines: [
      '左键拖拽旋转，右键拖拽平移，滚轮缩放；滚轮缩放中心可在设置里切换为鼠标位置。',
      '底部 ↺ / ↻ 悬浮按钮：点击向左 / 向右步进旋转 45°。',
      '快捷键：M 切换测量；Esc 退出当前工具 / 关闭弹窗。',
      '测量：开启后依次点击模型上两点，显示两点距离（标签前缀按圆心距显示默认值 d / dmin / dmax，小数位 2–5 位可调）；再次点击「测量」或清除按钮可清空。',
      '色标图示：显示 / 隐藏左下角的风险色标与薄壁区间图例（与侧栏结果卡片一致）；结构树可按高 / 中 / 低风险逐档显示或隐藏，也可全部显示 / 全部隐藏。',
      '剖切：开启后在画布下方拖动滑块，可查看模型内部薄壁。',
      '显示 / 隐藏：一键隐藏低风险面片只看中高风险区域，再点一次恢复。',
      '模型属性：分基础属性（体积、表面积、包围盒、包围盒体积、预设材料、重量，数值可一键复制）与场景属性（实体数、顶点数、线条数、三角面数）；切换预设材料后重量即时重算。',
      '设置面板：可调背景色、语言、单位、测量小数位、原点模式、缩放中心、菜单模式、圆心距显示默认值、包围盒默认与预设材料，支持恢复原始设置并本地持久化。',
      '模型效果：在工具栏「模型效果」中切换标准 / 金属 / 塑料 / 哑光 / 半透明 / 线框。',
    ],
    faceUnit: '面',
  },
  en: {
    riskLegend: 'Color legend', riskTreeTitle: 'Structure',
    riskHigh: 'High risk', riskMedium: 'Medium risk', riskLow: 'Low risk',
    riskThinTitle: 'Thin-wall bands', showAll: 'Show all', hideAll: 'Hide all',
    riskOnlyHint: 'Low-risk faces hidden — showing medium / high risk only',
    riskShowAllHint: 'All risk layers visible again',
    loading: 'Loading risk-colored mesh…',
    errorTitle: 'Risk preview unavailable',
    propsTitle: 'Model properties', propsFile: 'File',
    infoTitle: 'Basic info', infoDims: 'Bounding box', infoVolume: 'Volume',
    infoWeight: 'Estimated mass', infoMaterial: 'Material preset', infoTriangles: 'Triangles',
    infoRiskFaces: 'Risk faces', infoThreshold: 'Thresholds', infoThin: 'Thin-wall regions',
    infoNote: 'Volume comes from the analysis summary; mass is estimated with the preset material density.',
    helpTitle: 'Help',
    helpLines: [
      'Left-drag to rotate, right-drag to pan, wheel to zoom; the zoom anchor can be switched to the pointer in Settings.',
      'The ↺ / ↻ dock at the bottom rotates the view 45° per click (left / right).',
      'Shortcuts: M toggles Measure; Esc exits the active tool or closes dialogs.',
      'Measure: click two points on the model to see the distance (label prefix follows the center-distance display: d / dmin / dmax; 2–5 decimals); clear from the panel.',
      'Legend: show / hide the risk color legend and thin-wall bands in the lower-left corner; the structure panel toggles high / medium / low layers individually or all at once.',
      'Section: drag the bottom slider to inspect internal thin walls.',
      'Show / Hide: hides low-risk faces to focus on risky areas; click again to restore.',
      'Model properties: basic properties (volume, surface area, bounding box, bounding-box volume, material preset, weight; each value copyable) and scene properties (solids, vertices, lines, triangles); weight recalculates when the preset changes.',
      'Settings: background, language, unit, measurement decimals, origin mode, zoom anchor, menu mode, center-distance display, default bounding box and material preset; restore defaults supported and persisted locally.',
      'Effects: switch Standard / Metal / Plastic / Matte / Glass / Wireframe from the Effect menu in the toolbar.',
    ],
    faceUnit: 'faces',
  },
} as const;

const STR = {
  zh: { ...SHARED_STR.zh, ...RISK_STR.zh },
  en: { ...SHARED_STR.en, ...RISK_STR.en },
} as const;

type StrKey = keyof typeof STR.zh;

/** 每档风险在结构树 / 图例里的文案 key。 */
const BAND_LABEL_KEY: Record<RiskBandKey, 'riskHigh' | 'riskMedium' | 'riskLow'> = {
  high: 'riskHigh', medium: 'riskMedium', low: 'riskLow',
};

/* ------------------------------------------------------------------ *
 *  OSBRISK1 网格解析
 * ------------------------------------------------------------------ */

interface ParsedRiskMesh {
  /** 三角面顶点坐标（count × 9 个 float32，单位 mm）。 */
  positions: Float32Array;
  /** 每个三角面的风险等级：0 低 / 1 中 / 2 高。 */
  levels: Uint8Array;
  count: number;
}

/**
 * 解析 OSBRISK1：8B 魔数 + uint32 面数 + float32 坐标(面数×9) + uint8 等级(面数)。
 * 与 ViewerStage 的着色网格解析保持同一套格式；解析失败抛出中文错误供界面展示。
 */
function parseRiskMesh(buffer: ArrayBuffer): ParsedRiskMesh {
  if (buffer.byteLength < 12) throw new Error('风险着色网格数据不完整');
  const magic = new TextDecoder().decode(new Uint8Array(buffer, 0, 8));
  if (magic !== 'OSBRISK1') throw new Error('风险着色网格格式无效');
  const view = new DataView(buffer);
  const count = view.getUint32(8, true);
  if (count <= 0) throw new Error('模型中没有可显示的三角面');
  const levelOffset = 12 + count * 36;
  if (buffer.byteLength < levelOffset + count) throw new Error('风险着色网格数据不完整');
  return {
    positions: new Float32Array(buffer, 12, count * 9),
    levels: new Uint8Array(buffer, levelOffset, count),
    count,
  };
}

/** 计算三角网格总表面积（mm²）：逐面用两边叉积的一半累加。 */
function meshAreaMM2(positions: Float32Array): number {
  let sum = 0;
  for (let i = 0; i < positions.length; i += 9) {
    const ax = positions[i + 3] - positions[i];
    const ay = positions[i + 4] - positions[i + 1];
    const az = positions[i + 5] - positions[i + 2];
    const bx = positions[i + 6] - positions[i];
    const by = positions[i + 7] - positions[i + 1];
    const bz = positions[i + 8] - positions[i + 2];
    const cx = ay * bz - az * by;
    const cy = az * bx - ax * bz;
    const cz = ax * by - ay * bx;
    sum += Math.sqrt(cx * cx + cy * cy + cz * cz) * 0.5;
  }
  return sum;
}

/** 把网格按风险等级拆成三组顶点数组（每组只保留该档的三角面，供独立显隐）。 */
function splitByBand(mesh: ParsedRiskMesh): Record<RiskBandKey, Float32Array> {
  const levelToKey = (level: number): RiskBandKey => (level === 2 ? 'high' : level === 1 ? 'medium' : 'low');
  const counts: Record<RiskBandKey, number> = { high: 0, medium: 0, low: 0 };
  for (let i = 0; i < mesh.count; i++) counts[levelToKey(mesh.levels[i])] += 1;
  const buckets: Record<RiskBandKey, Float32Array> = {
    high: new Float32Array(counts.high * 9),
    medium: new Float32Array(counts.medium * 9),
    low: new Float32Array(counts.low * 9),
  };
  const cursor: Record<RiskBandKey, number> = { high: 0, medium: 0, low: 0 };
  for (let i = 0; i < mesh.count; i++) {
    const key = levelToKey(mesh.levels[i]);
    const dst = buckets[key];
    const at = cursor[key];
    const src = i * 9;
    for (let j = 0; j < 9; j++) dst[at + j] = mesh.positions[src + j];
    cursor[key] = at + 9;
  }
  return buckets;
}

/* ------------------------------------------------------------------ *
 *  Three.js 场景控制器
 * ------------------------------------------------------------------ */

interface RiskBandRuntime {
  key: RiskBandKey;
  mesh: THREE.Mesh;
  geometry: THREE.BufferGeometry;
  material: THREE.MeshStandardMaterial;
  faces: number;
}

interface Measurement {
  id: string;
  a: [number, number, number];
  b: [number, number, number];
  /** 两点距离（mm） */
  distance: number;
}

interface RiskPointerMode {
  measure: boolean;
  areaZoom: boolean;
  livePos: boolean;
}

interface RiskSceneHooks {
  onMeasurePoint: (point: [number, number, number]) => void;
  onLivePos: (pos: { x: number; y: number; raw: [number, number, number] } | null) => void;
  onRect: (rect: { x: number; y: number; w: number; h: number } | null) => void;
}

interface RiskController {
  stats: RiskViewerStats;
  home: () => void;
  /** 左右旋转：相机绕目标点竖直轴步进（正值向右 / 负值向左，弧度）。 */
  rotate: (angle: number) => void;
  setSettings: (s: ViewerSettings) => void;
  setHiddenBands: (keys: RiskBandKey[]) => void;
  setSection: (on: boolean, axis: SectionAxis, offset: number) => void;
  setAxes: (on: boolean) => void;
  setBBox: (on: boolean, type: BBoxType) => void;
  setAutoRotate: (on: boolean) => void;
  setPanMode: (on: boolean) => void;
  setPointerMode: (mode: RiskPointerMode) => void;
  setMeasurements: (list: Measurement[], pending: [number, number, number] | null) => void;
  screenshot: (filename: string) => void;
  dispose: () => void;
}

const ACCENT = 0x2f6bf0;
const ORANGE = 0xf97316;

/** 创建打印风险场景控制器并返回句柄（装配体场景的精简版：单模型三档分组，无零件级交互）。 */
function createRiskScene(
  container: HTMLDivElement,
  mesh: ParsedRiskMesh,
  initialSettings: ViewerSettings,
  hooks: RiskSceneHooks,
): RiskController {
  /* ---------- 基础渲染器 / 场景 / 相机 ---------- */
  const renderer = new THREE.WebGLRenderer({ antialias: true, preserveDrawingBuffer: true, powerPreference: 'high-performance' });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.outputColorSpace = THREE.SRGBColorSpace;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.04;
  renderer.localClippingEnabled = true;
  renderer.setSize(Math.max(container.clientWidth, 320), Math.max(container.clientHeight, 320));
  renderer.domElement.setAttribute('aria-label', '打印风险三维预览');
  renderer.domElement.style.display = 'block';
  renderer.domElement.style.width = '100%';
  renderer.domElement.style.height = '100%';
  container.appendChild(renderer.domElement);

  const scene = new THREE.Scene();
  scene.background = new THREE.Color(initialSettings.background);

  const cadGroup = new THREE.Group();
  // 与通用 ViewerStage 一致：CAD 以 Z 轴向上，转到 Three.js 的 Y-up。
  cadGroup.rotation.x = -Math.PI / 2;
  scene.add(cadGroup);

  /* ---------- 按风险等级构建分组 Mesh ---------- */
  const buckets = splitByBand(mesh);
  const bands: RiskBandRuntime[] = [];
  const bandFaces: Record<RiskBandKey, number> = { high: 0, medium: 0, low: 0 };
  let totalTriangles = 0;

  for (const key of BAND_KEYS) {
    const positions = buckets[key];
    const faces = Math.floor(positions.length / 9);
    bandFaces[key] = faces;
    totalTriangles += faces;
    if (faces === 0) continue;

    const color = new THREE.Color(RISK_HEX[key]);
    const colors = new Float32Array(positions.length);
    for (let i = 0; i < positions.length; i += 3) {
      colors[i] = color.r;
      colors[i + 1] = color.g;
      colors[i + 2] = color.b;
    }
    const geometry = new THREE.BufferGeometry();
    geometry.setAttribute('position', new THREE.BufferAttribute(positions, 3));
    geometry.setAttribute('color', new THREE.BufferAttribute(colors, 3));
    geometry.computeVertexNormals();
    geometry.computeBoundingBox();
    geometry.computeBoundingSphere();

    // 顶点色决定风险着色，材质颜色保持白色，避免把三档颜色染偏。
    const material = new THREE.MeshStandardMaterial({
      color: 0xffffff,
      vertexColors: true,
      roughness: 0.5,
      metalness: 0.1,
      side: THREE.DoubleSide,
    });
    const bandMesh = new THREE.Mesh(geometry, material);
    bandMesh.name = key;
    bandMesh.userData.bandKey = key;
    cadGroup.add(bandMesh);
    bands.push({ key, mesh: bandMesh, geometry, material, faces });
  }

  // 整体原始包围盒 / 尺寸 / 中心 / 半径（原始 CAD 坐标，单位 mm）。
  const rootBoxRaw = new THREE.Box3();
  for (const b of bands) {
    if (b.geometry.boundingBox) rootBoxRaw.union(b.geometry.boundingBox);
  }
  if (rootBoxRaw.isEmpty()) {
    rootBoxRaw.set(new THREE.Vector3(-1, -1, -1), new THREE.Vector3(1, 1, 1));
  }
  const dimsVec = rootBoxRaw.getSize(new THREE.Vector3());
  const centerRaw = rootBoxRaw.getCenter(new THREE.Vector3());
  const radius = Math.max(rootBoxRaw.getBoundingSphere(new THREE.Sphere()).radius, 0.5);

  cadGroup.updateMatrixWorld(true);
  const worldBox = new THREE.Box3().setFromObject(cadGroup);
  const worldCenter = worldBox.getCenter(new THREE.Vector3());

  /* ---------- 灯光 / 网格 / 坐标轴 ---------- */
  scene.add(new THREE.HemisphereLight(0xffffff, 0xaeb8c8, 1.15));
  const keyLight = new THREE.DirectionalLight(0xffffff, 2.3);
  keyLight.position.set(6, 10, 7);
  scene.add(keyLight);
  const fillLight = new THREE.DirectionalLight(0xbdd4ff, 1.0);
  fillLight.position.set(-8, 4, -5);
  scene.add(fillLight);
  const rimLight = new THREE.DirectionalLight(0xffefd8, 0.55);
  rimLight.position.set(1, -6, -6);
  scene.add(rimLight);

  const grid = new THREE.GridHelper(radius * 5.6, 24, 0xb9c4d4, 0xdde3eb);
  const gridMat = grid.material as THREE.Material;
  gridMat.transparent = true;
  gridMat.opacity = 0.55;
  grid.position.set(worldCenter.x, worldBox.min.y - radius * 0.012, worldCenter.z);
  scene.add(grid);

  const axesHelper = new THREE.AxesHelper(radius * 0.9);
  axesHelper.position.set(0, 0, 0).applyMatrix4(cadGroup.matrixWorld);
  axesHelper.visible = false;
  scene.add(axesHelper);

  /* ---------- 相机 / 控制器 ---------- */
  const width = Math.max(container.clientWidth, 320);
  const height = Math.max(container.clientHeight, 320);
  const camera = new THREE.PerspectiveCamera(36, width / height, Math.max(radius / 500, 0.01), radius * 60);
  const controls = new OrbitControls(camera, renderer.domElement);
  controls.enableDamping = true;
  controls.dampingFactor = 0.08;
  controls.minDistance = Math.max(radius * 0.04, 0.05);
  controls.maxDistance = radius * 14;
  controls.autoRotateSpeed = 1.0;
  controls.zoomToCursor = initialSettings.zoomCenter === 'mouse';
  controls.addEventListener('start', () => {
    // 用户开始手动交互时停止相机飞行动画，避免「抢镜头」。
    camAnim = null;
  });

  /* ---------- 相机飞行 / 视角操作 ---------- */
  let camAnim: {
    start: number;
    dur: number;
    fromPos: THREE.Vector3;
    toPos: THREE.Vector3;
    fromTarget: THREE.Vector3;
    toTarget: THREE.Vector3;
  } | null = null;

  const flyTo = (toPos: THREE.Vector3, toTarget: THREE.Vector3, dur = 460) => {
    camAnim = {
      start: performance.now(),
      dur,
      fromPos: camera.position.clone(),
      toPos,
      fromTarget: controls.target.clone(),
      toTarget,
    };
  };

  /** 计算「回到原点」的家位相机与目标点（原点模式不同，目标点不同）。 */
  const computeHomeView = (s: ViewerSettings) => {
    let target = worldCenter.clone();
    if (s.originMode === 'model') target = new THREE.Vector3(0, 0, 0).applyMatrix4(cadGroup.matrixWorld);
    if (s.originMode === 'world') target = new THREE.Vector3(0, 0, 0);
    const dir = new THREE.Vector3(1.55, 1.15, 1.85).normalize();
    const dist = Math.max(radius * 2.55, target.distanceTo(worldCenter) + radius * 2.35);
    return { position: target.clone().addScaledVector(dir, dist), target };
  };

  let settings: ViewerSettings = cloneSettings(initialSettings);
  let currentMeasurements: Measurement[] = [];
  let currentPending: [number, number, number] | null = null;
  let hiddenBands = new Set<RiskBandKey>();
  let sectionOn = false;
  let sectionAxis: SectionAxis = 'z';
  let sectionOffset = 0.5;

  const home = () => {
    const v = computeHomeView(settings);
    flyTo(v.position, v.target, 420);
  };

  /** 左右旋转：相机位置绕目标点的竖直轴（世界 Y 轴）步进，复用 flyTo 缓动；视觉上即模型左右转动。 */
  const rotateStep = (angle: number) => {
    const offset = camera.position.clone().sub(controls.target);
    offset.applyAxisAngle(new THREE.Vector3(0, 1, 0), angle);
    flyTo(controls.target.clone().add(offset), controls.target.clone(), 300);
  };

  /** 在屏幕框选矩形内放大（局部放大工具）。 */
  const zoomToRect = (x0: number, y0: number, x1: number, y1: number) => {
    const rect = renderer.domElement.getBoundingClientRect();
    const minX = Math.min(x0, x1);
    const maxX = Math.max(x0, x1);
    const minY = Math.min(y0, y1);
    const maxY = Math.max(y0, y1);
    const w = maxX - minX;
    const h = maxY - minY;
    const centerX = (minX + maxX) / 2;
    const centerY = (minY + maxY) / 2;
    raycaster.setFromCamera(
      new THREE.Vector2((centerX / rect.width) * 2 - 1, -(centerY / rect.height) * 2 + 1),
      camera,
    );
    const hit = pickFromRay();
    const targetWorld = hit ? hit.clone() : controls.target.clone();
    const dir = camera.position.clone().sub(controls.target).normalize();
    const curDist = camera.position.distanceTo(controls.target);
    const tiny = w < 14 && h < 14;
    const factor = tiny ? 0.55 : Math.max(0.18, Math.min(0.82, Math.max(w / rect.width, h / rect.height) * 1.18));
    flyTo(targetWorld.clone().addScaledVector(dir, Math.max(curDist * factor, radius * 0.05)), targetWorld, 380);
  };

  /* ---------- 材质效果 / 显隐 ---------- */
  let lastEffect: EffectKey | null = null;
  /** 各风险面片的本体色快照（首次 updateMaterials 时记录，供 flat 效果与恢复使用）。 */
  const bandBaseColors = new Map<string, THREE.Color>();

  /* ---------- 轮廓线：特征边叠加线框（挂在各风险面片网格下） ---------- */
  const edgeMaterial = new THREE.LineBasicMaterial({ color: 0x1f2937, transparent: true, opacity: 0.85 });
  const setEdgeOverlays = (on: boolean) => {
    for (const b of bands) {
      const existing = b.mesh.getObjectByName('osbOutlineEdges') as THREE.LineSegments | undefined;
      if (on && !existing) {
        const edges = new THREE.LineSegments(new THREE.EdgesGeometry(b.mesh.geometry, 25), edgeMaterial);
        edges.name = 'osbOutlineEdges';
        b.mesh.add(edges);
      } else if (!on && existing) {
        b.mesh.remove(existing);
        existing.geometry.dispose();
      }
    }
  };

  const updateMaterials = () => {
    const effect = settings.effect;
    const flagsChanged = lastEffect !== effect;
    for (const b of bands) {
      const m = b.material;
      // flat（无阴影）会把本体色改写成自发光；首次调用时快照各面片原色，切换回来时恢复。
      let baseColor = bandBaseColors.get(b.key);
      if (!baseColor) {
        baseColor = m.color.clone();
        bandBaseColors.set(b.key, baseColor);
      }
      switch (effect) {
        case 'metal':
          m.roughness = 0.26; m.metalness = 0.86;
          break;
        case 'plastic':
          m.roughness = 0.62; m.metalness = 0.0;
          break;
        case 'matte':
          m.roughness = 0.94; m.metalness = 0.02;
          break;
        case 'glass':
          m.roughness = 0.12; m.metalness = 0.1;
          break;
        case 'wire':
          m.roughness = 0.5; m.metalness = 0.1;
          break;
        default:
          m.roughness = 0.5; m.metalness = 0.1;
      }
      const glass = effect === 'glass';
      m.wireframe = effect === 'wire';
      m.transparent = glass;
      m.opacity = glass ? 0.38 : 1;
      m.depthWrite = !glass;
      if (effect === 'flat') {
        // 无阴影：本体色转黑 + 自发光 = 原色，呈现不受光照渐变影响的均匀纯色。
        m.color.set('#0b0f19');
        m.emissive.copy(baseColor);
        m.emissiveIntensity = 1;
      } else {
        // 非 flat：恢复快照原色并关闭自发光（从 flat 切出时颜色不丢）。
        m.color.copy(baseColor);
        if (m.emissiveIntensity !== 0 || m.emissive.getHex() !== 0x000000) {
          m.emissive.setHex(0x000000);
          m.emissiveIntensity = 0;
        }
      }
      if (flagsChanged) m.needsUpdate = true;
    }
    if (flagsChanged) setEdgeOverlays(effect === 'outline');
    lastEffect = effect;
  };

  const applyVisibility = () => {
    for (const b of bands) b.mesh.visible = !hiddenBands.has(b.key);
  };

  /* ---------- 包围盒（AABB / OBB） ---------- */
  let bboxOn = false;
  let bboxType: BBoxType = settings.bboxType;
  let bboxHelper: THREE.Object3D | null = null;

  // 启动时对顶点等距采样一次，供 OBB 计算使用（避免每次切换都重扫全部三角面）。
  const obb = (() => {
    const budget = 18000;
    const perBand = Math.max(1, Math.floor(budget / Math.max(bands.length, 1)));
    const sample: number[] = [];
    for (const b of bands) {
      const pos = b.geometry.getAttribute('position') as THREE.BufferAttribute;
      const total = pos.count;
      const step = Math.max(1, Math.ceil(total / perBand));
      for (let i = 0; i < total; i += step) {
        sample.push(pos.getX(i), pos.getY(i), pos.getZ(i));
      }
    }
    return computeOBB(sample, 3);
  })();

  const rebuildBBoxHelper = () => {
    if (bboxHelper) {
      cadGroup.remove(bboxHelper);
      disposeObject(bboxHelper);
      bboxHelper = null;
    }
    if (!bboxOn) return;
    if (bboxType === 'aabb' || !obb) {
      const helper = new THREE.Box3Helper(rootBoxRaw, ACCENT);
      (helper.material as THREE.LineBasicMaterial).transparent = true;
      (helper.material as THREE.LineBasicMaterial).opacity = 0.9;
      cadGroup.add(helper);
      bboxHelper = helper;
      return;
    }
    const group = new THREE.Group();
    group.position.copy(obb.center);
    group.quaternion.copy(obb.quaternion);
    const helper = new THREE.Box3Helper(obb.localBox, ACCENT);
    (helper.material as THREE.LineBasicMaterial).transparent = true;
    (helper.material as THREE.LineBasicMaterial).opacity = 0.9;
    group.add(helper);
    cadGroup.add(group);
    bboxHelper = group;
  };

  /* ---------- 剖切 ---------- */
  const sectionPlane = new THREE.Plane(new THREE.Vector3(0, 1, 0), 0);
  const planeHelper = new THREE.PlaneHelper(sectionPlane, radius * 2.6, ORANGE);
  planeHelper.visible = false;
  scene.add(planeHelper);

  const updateSection = () => {
    if (!sectionOn) {
      planeHelper.visible = false;
      for (const b of bands) {
        if (b.material.clippingPlanes && b.material.clippingPlanes.length > 0) {
          b.material.clippingPlanes = [];
          b.material.needsUpdate = true;
        }
      }
      return;
    }
    const axisIndex = sectionAxis === 'x' ? 0 : sectionAxis === 'y' ? 1 : 2;
    const min = rootBoxRaw.min.getComponent(axisIndex);
    const max = rootBoxRaw.max.getComponent(axisIndex);
    const value = min + (max - min) * sectionOffset;
    const rawPoint = new THREE.Vector3();
    rawPoint.setComponent(axisIndex, value);
    const worldPoint = cadGroup.localToWorld(rawPoint.clone());
    const rawNormal = new THREE.Vector3();
    rawNormal.setComponent(axisIndex, 1);
    const worldNormal = rawNormal.clone().applyQuaternion(cadGroup.quaternion).normalize();
    sectionPlane.normal.copy(worldNormal);
    sectionPlane.constant = -worldNormal.dot(worldPoint);
    planeHelper.visible = true;
    planeHelper.size = radius * 2.2;
    for (const b of bands) {
      if (!b.material.clippingPlanes || b.material.clippingPlanes.length !== 1) {
        b.material.clippingPlanes = [sectionPlane];
      }
      // 材质首次启用 / 取消裁剪面后需要重新编译着色器。
      b.material.needsUpdate = true;
    }
  };

  /* ---------- 测量渲染（线段 + 端点球 + Sprite 标签） ---------- */
  const measureGroup = new THREE.Group();
  cadGroup.add(measureGroup);

  const renderMeasurements = () => {
    for (const child of [...measureGroup.children]) {
      measureGroup.remove(child);
      disposeObject(child);
    }
    if (currentMeasurements.length === 0 && !currentPending) return;
    const pointGeo = new THREE.SphereGeometry(radius * 0.014, 12, 12);
    const pointMat = new THREE.MeshBasicMaterial({ color: ORANGE, depthTest: false });
    const lineMat = new THREE.LineBasicMaterial({ color: ORANGE, depthTest: false, transparent: true, opacity: 0.95 });
    const prefix = settings.circleDisplay;
    const labelHeight = Math.max(radius * 0.085, 0.01);

    if (currentPending) {
      const p = new THREE.Vector3(...currentPending);
      const dot = new THREE.Mesh(pointGeo, pointMat);
      dot.position.copy(p);
      dot.renderOrder = 998;
      measureGroup.add(dot);
    }
    for (const item of currentMeasurements) {
      const va = new THREE.Vector3(...item.a);
      const vb = new THREE.Vector3(...item.b);
      const lineGeo = new THREE.BufferGeometry().setFromPoints([va, vb]);
      const line = new THREE.Line(lineGeo, lineMat);
      line.renderOrder = 997;
      measureGroup.add(line);
      for (const v of [va, vb]) {
        const dot = new THREE.Mesh(pointGeo, pointMat);
        dot.position.copy(v);
        dot.renderOrder = 998;
        measureGroup.add(dot);
      }
      const mid = va.clone().add(vb).multiplyScalar(0.5);
      const text = `${prefix} = ${formatLen(item.distance, settings)} ${unitLabel(settings.unit)}`;
      const sprite = makeLabelSprite(text, labelHeight);
      sprite.position.copy(mid);
      measureGroup.add(sprite);
    }
  };

  /* ---------- 射线拾取 / 指针交互 ---------- */
  const raycaster = new THREE.Raycaster();
  const pointerNdc = new THREE.Vector2();
  let pointerMode: RiskPointerMode = { measure: false, areaZoom: false, livePos: false };
  let areaStart: { x: number; y: number } | null = null;
  let lastLiveTs = 0;

  const visibleMeshes = () => bands.filter((b) => b.mesh.visible).map((b) => b.mesh);

  const pickAtClient = (clientX: number, clientY: number): THREE.Vector3 | null => {
    const rect = renderer.domElement.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return null;
    pointerNdc.set(((clientX - rect.left) / rect.width) * 2 - 1, -((clientY - rect.top) / rect.height) * 2 + 1);
    raycaster.setFromCamera(pointerNdc, camera);
    const hits = raycaster.intersectObjects(visibleMeshes(), false);
    return hits.length > 0 ? hits[0].point.clone() : null;
  };

  const pickFromRay = (): THREE.Vector3 | null => {
    const hits = raycaster.intersectObjects(visibleMeshes(), false);
    return hits.length > 0 ? hits[0].point.clone() : null;
  };

  /** 世界坐标 → 原始 CAD 坐标（mm），用于测量距离与实时位置读数。 */
  const worldPointToRaw = (worldPoint: THREE.Vector3): [number, number, number] => {
    const local = cadGroup.worldToLocal(worldPoint.clone());
    return [local.x, local.y, local.z];
  };

  /** 测量 / 局部放大需要独占左键，此时暂停轨道控制器，避免旋转与点选打架。 */
  const syncControlsEnabled = () => {
    controls.enabled = !(pointerMode.measure || pointerMode.areaZoom);
  };

  const setCursor = () => {
    const c = renderer.domElement.style.cursor;
    if (pointerMode.measure || pointerMode.areaZoom || pointerMode.livePos) renderer.domElement.style.cursor = 'crosshair';
    else if (c === 'crosshair') renderer.domElement.style.cursor = 'default';
  };

  const localXY = (ev: PointerEvent) => {
    const rect = renderer.domElement.getBoundingClientRect();
    return { x: ev.clientX - rect.left, y: ev.clientY - rect.top };
  };

  const onPointerDown = (ev: PointerEvent) => {
    if (ev.button !== 0) return;
    camAnim = null;
    if (pointerMode.areaZoom) {
      const { x, y } = localXY(ev);
      areaStart = { x, y };
      renderer.domElement.setPointerCapture(ev.pointerId);
    }
  };

  const onPointerMove = (ev: PointerEvent) => {
    const { x, y } = localXY(ev);
    if (areaStart) {
      hooks.onRect({
        x: Math.min(areaStart.x, x),
        y: Math.min(areaStart.y, y),
        w: Math.abs(x - areaStart.x),
        h: Math.abs(y - areaStart.y),
      });
      return;
    }
    if (pointerMode.livePos) {
      const now = performance.now();
      if (now - lastLiveTs > 36) {
        lastLiveTs = now;
        const hit = pickAtClient(ev.clientX, ev.clientY);
        const rect = renderer.domElement.getBoundingClientRect();
        hooks.onLivePos(hit ? { x: ev.clientX - rect.left, y: ev.clientY - rect.top, raw: worldPointToRaw(hit) } : null);
      }
    }
  };

  const onPointerUp = (ev: PointerEvent) => {
    if (ev.button !== 0 || !areaStart) return;
    const { x, y } = localXY(ev);
    const start = areaStart;
    areaStart = null;
    hooks.onRect(null);
    // 拖出矩形就框选放大；单击则围绕点击处放大。
    zoomToRect(start.x, start.y, x, y);
    setCursor();
  };

  const onPointerLeave = () => {
    if (pointerMode.livePos) hooks.onLivePos(null);
  };

  renderer.domElement.addEventListener('pointerdown', onPointerDown);
  renderer.domElement.addEventListener('pointermove', onPointerMove);
  renderer.domElement.addEventListener('pointerup', onPointerUp);
  renderer.domElement.addEventListener('pointercancel', onPointerUp);
  renderer.domElement.addEventListener('pointerleave', onPointerLeave);

  /* ---------- 初始化默认外观 ---------- */
  updateMaterials();
  {
    const v = computeHomeView(settings);
    camera.position.copy(v.position);
    controls.target.copy(v.target);
    controls.update();
  }
  camAnim = null;

  /* ---------- 渲染循环 ---------- */
  let rafId = 0;
  let running = true;
  const renderLoop = () => {
    if (!running) return;
    rafId = requestAnimationFrame(renderLoop);
    if (camAnim) {
      const t = Math.min(1, (performance.now() - camAnim.start) / camAnim.dur);
      const e = t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
      camera.position.lerpVectors(camAnim.fromPos, camAnim.toPos, e);
      controls.target.lerpVectors(camAnim.fromTarget, camAnim.toTarget, e);
      if (t >= 1) camAnim = null;
    }
    controls.update();
    renderer.render(scene, camera);
  };
  renderLoop();

  /* ---------- 尺寸监听 ---------- */
  const resizeObserver = new ResizeObserver(() => {
    if (!running) return;
    const w = Math.max(container.clientWidth, 240);
    const h = Math.max(container.clientHeight, 240);
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
  });
  resizeObserver.observe(container);

  /* ---------- 控制器对外接口 ---------- */
  const controller: RiskController = {
    stats: {
      triangles: totalTriangles,
      vertices: totalTriangles * 3,
      areaMM2: meshAreaMM2(mesh.positions),
      dims: [dimsVec.x, dimsVec.y, dimsVec.z],
      bandFaces,
    },
    home,
    rotate(angle) {
      rotateStep(angle);
    },
    setSettings(next) {
      const prev = settings;
      settings = cloneSettings(next);
      scene.background = new THREE.Color(settings.background);
      controls.zoomToCursor = settings.zoomCenter === 'mouse';
      if (prev.effect !== settings.effect) updateMaterials();
      if (prev.decimals !== settings.decimals || prev.unit !== settings.unit || prev.circleDisplay !== settings.circleDisplay) {
        renderMeasurements();
      }
      if (prev.bboxType !== settings.bboxType) {
        bboxType = settings.bboxType;
        if (bboxOn) rebuildBBoxHelper();
      }
    },
    setHiddenBands(keys) {
      hiddenBands = new Set(keys);
      applyVisibility();
    },
    setSection(on, axis, offset) {
      sectionOn = on;
      sectionAxis = axis;
      sectionOffset = offset;
      updateSection();
    },
    setAxes(on) {
      axesHelper.visible = on;
    },
    setBBox(on, type) {
      bboxOn = on;
      bboxType = type;
      rebuildBBoxHelper();
    },
    setAutoRotate(on) {
      controls.autoRotate = on;
    },
    setPanMode(on) {
      controls.mouseButtons.LEFT = on ? THREE.MOUSE.PAN : THREE.MOUSE.ROTATE;
    },
    setPointerMode(mode) {
      pointerMode = { ...mode };
      syncControlsEnabled();
      setCursor();
    },
    setMeasurements(list, pending) {
      currentMeasurements = list;
      currentPending = pending;
      renderMeasurements();
    },
    screenshot(filename) {
      renderer.render(scene, camera);
      const url = renderer.domElement.toDataURL('image/png');
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
    },
    dispose() {
      running = false;
      cancelAnimationFrame(rafId);
      resizeObserver.disconnect();
      renderer.domElement.removeEventListener('pointerdown', onPointerDown);
      renderer.domElement.removeEventListener('pointermove', onPointerMove);
      renderer.domElement.removeEventListener('pointerup', onPointerUp);
      renderer.domElement.removeEventListener('pointercancel', onPointerUp);
      renderer.domElement.removeEventListener('pointerleave', onPointerLeave);
      controls.dispose();
      disposeObject(cadGroup);
      disposeObject(planeHelper);
      planeHelper.visible = false;
      disposeObject(measureGroup);
      grid.geometry.dispose();
      if (Array.isArray(grid.material)) grid.material.forEach((m) => m.dispose()); else grid.material.dispose();
      axesHelper.geometry.dispose();
      if (Array.isArray(axesHelper.material)) axesHelper.material.forEach((m) => m.dispose()); else axesHelper.material.dispose();
      renderer.dispose();
      if (renderer.domElement.parentElement === container) container.removeChild(renderer.domElement);
    },
  };

  bboxType = settings.bboxType;
  return controller;
}

/* ------------------------------------------------------------------ *
 *  React 组件
 * ------------------------------------------------------------------ */

interface RectOverlay {
  x: number;
  y: number;
  w: number;
  h: number;
}

export default function PrintRiskViewer({
  jobId,
  sourceName,
  formatLabel,
  appVersion,
  result,
  onStats,
}: PrintRiskViewerProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const controllerRef = useRef<RiskController | null>(null);
  const onStatsRef = useRef(onStats);
  onStatsRef.current = onStats;

  const [settings, setSettings] = useViewerSettings(RISK_SETTINGS_STORAGE_KEY);
  const settingsRef = useRef(settings);
  settingsRef.current = settings;

  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [errorMsg, setErrorMsg] = useState('');
  const [stats, setStats] = useState<RiskViewerStats | null>(null);

  // 工具状态
  const [autoRotate, setAutoRotate] = useState(false);
  const [panMode, setPanMode] = useState(false);
  const [measureOn, setMeasureOn] = useState(false);
  const [sectionOn, setSectionOn] = useState(false);
  const [sectionAxis, setSectionAxis] = useState<SectionAxis>('z');
  const [sectionOffset, setSectionOffset] = useState(0.5);
  const [bboxOn, setBBoxOn] = useState(false);
  const [treeOpen, setTreeOpen] = useState(false);
  const [areaZoomOn, setAreaZoomOn] = useState(false);
  const [livePosOn, setLivePosOn] = useState(false);
  const [axesOn, setAxesOn] = useState(false);
  const [legendOn, setLegendOn] = useState(true);
  const [effectOpen, setEffectOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [modal, setModal] = useState<'props' | 'info' | 'help' | null>(null);

  // 交互数据
  const [measurements, setMeasurements] = useState<Measurement[]>([]);
  const [pendingPoint, setPendingPoint] = useState<[number, number, number] | null>(null);
  const pendingRef = useRef<[number, number, number] | null>(null);
  pendingRef.current = pendingPoint;
  const [hiddenBands, setHiddenBands] = useState<RiskBandKey[]>([]);
  const [livePos, setLivePos] = useState<{ x: number; y: number; raw: [number, number, number] } | null>(null);
  const [rect, setRect] = useState<RectOverlay | null>(null);
  const [notice, setNotice] = useState('');

  const t = useCallback((key: Exclude<StrKey, 'helpLines'>): string => STR[settings.language][key] as string, [settings.language]);

  const showNotice = useCallback((message: string) => {
    setNotice(message);
    window.setTimeout(() => setNotice((cur) => (cur === message ? '' : cur)), 2200);
  }, []);

  /* ---------- 创建 / 销毁场景 ---------- */
  useEffect(() => {
    let disposed = false;
    let cleanup: (() => void) | null = null;
    controllerRef.current = null;
    setPhase('loading');
    setErrorMsg('');
    setStats(null);
    setMeasurements([]);
    setPendingPoint(null);
    setHiddenBands([]);
    setLivePos(null);
    setRect(null);
    setAutoRotate(false);
    setPanMode(false);
    setSectionOn(false);
    setBBoxOn(false);
    setAxesOn(false);
    setAreaZoomOn(false);
    setLivePosOn(false);
    setMeasureOn(false);
    setTreeOpen(false);

    (async () => {
      try {
        const buffer = await fetchPrintRiskMesh(jobId);
        if (disposed) return;
        const parsed = parseRiskMesh(buffer);
        const container = stageRef.current;
        if (!container) return;
        const controller = createRiskScene(container, parsed, settingsRef.current, {
          onMeasurePoint: (point) => {
            const pending = pendingRef.current;
            if (!pending) {
              setPendingPoint(point);
              return;
            }
            const a = new THREE.Vector3(...pending);
            const b = new THREE.Vector3(...point);
            const distance = a.distanceTo(b);
            if (distance < 1e-6) return;
            const item: Measurement = {
              id: `m${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
              a: pending, b: point, distance,
            };
            setMeasurements((prev) => [...prev, item]);
            setPendingPoint(null);
          },
          onLivePos: (pos) => setLivePos(pos),
          onRect: (r) => setRect(r),
        });
        if (disposed) {
          controller.dispose();
          return;
        }
        controllerRef.current = controller;
        setStats(controller.stats);
        onStatsRef.current?.(controller.stats);
        setPhase('ready');
        cleanup = () => {
          controller.dispose();
          controllerRef.current = null;
        };
      } catch (error) {
        if (disposed) return;
        setPhase('error');
        setErrorMsg(error instanceof Error ? error.message : '无法加载风险着色网格');
      }
    })();

    return () => {
      disposed = true;
      cleanup?.();
    };
    // 仅任务变化时重建场景；设置、工具状态等通过下方同步 effect 驱动控制器。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jobId]);

  // 同步设置到控制器。
  useEffect(() => {
    controllerRef.current?.setSettings(settings);
  }, [settings]);

  // 风险分层显隐。
  useEffect(() => {
    controllerRef.current?.setHiddenBands(hiddenBands);
  }, [hiddenBands, phase]);

  // 爆炸以外的工具状态同步：剖切 / 坐标轴 / 包围盒 / 自动旋转 / 平移 / 指针模式。
  useEffect(() => {
    controllerRef.current?.setSection(sectionOn, sectionAxis, sectionOffset);
  }, [sectionOn, sectionAxis, sectionOffset, phase]);
  useEffect(() => {
    controllerRef.current?.setAxes(axesOn);
  }, [axesOn, phase]);
  useEffect(() => {
    controllerRef.current?.setBBox(bboxOn, settings.bboxType);
  }, [bboxOn, settings.bboxType, phase]);
  useEffect(() => {
    controllerRef.current?.setAutoRotate(autoRotate);
  }, [autoRotate, phase]);
  useEffect(() => {
    controllerRef.current?.setPanMode(panMode);
  }, [panMode, phase]);
  useEffect(() => {
    controllerRef.current?.setPointerMode({ measure: measureOn, areaZoom: areaZoomOn, livePos: livePosOn });
  }, [measureOn, areaZoomOn, livePosOn, phase]);

  // 测量列表同步。
  useEffect(() => {
    controllerRef.current?.setMeasurements(measurements, pendingPoint);
  }, [measurements, pendingPoint, phase]);

  // 关闭 / 切换工具时的联动清理。
  const toggleExclusiveTool = (next: 'measure' | 'areaZoom') => {
    setMeasureOn(next === 'measure' ? (v) => !v : false);
    setAreaZoomOn(next === 'areaZoom' ? (v) => !v : false);
    if (next === 'measure') setPendingPoint(null);
  };

  // 全屏状态监听。
  useEffect(() => {
    const onChange = () => setFullscreen(document.fullscreenElement === rootRef.current);
    document.addEventListener('fullscreenchange', onChange);
    return () => document.removeEventListener('fullscreenchange', onChange);
  }, []);

  const toggleFullscreen = () => {
    if (document.fullscreenElement === rootRef.current) {
      void document.exitFullscreen();
    } else {
      void rootRef.current?.requestFullscreen?.();
    }
  };

  const takeScreenshot = () => {
    const ctrl = controllerRef.current;
    if (!ctrl) return;
    const base = sourceName.replace(/\.[^.]+$/, '') || 'print-risk';
    const stamp = new Date();
    const pad = (n: number) => String(n).padStart(2, '0');
    const fileName = `${base}_${stamp.getFullYear()}${pad(stamp.getMonth() + 1)}${pad(stamp.getDate())}_${pad(stamp.getHours())}${pad(stamp.getMinutes())}${pad(stamp.getSeconds())}.png`;
    ctrl.screenshot(fileName);
    showNotice(`${t('shot')} ✓ ${fileName}`);
  };

  const exitAllModes = useCallback(() => {
    setMeasureOn(false);
    setAreaZoomOn(false);
    setLivePosOn(false);
    setPanMode(false);
    setEffectOpen(false);
    setPendingPoint(null);
  }, []);

  // 键盘：M 切换测量，Esc 关闭弹窗 / 退出当前工具。
  useEffect(() => {
    const onKey = (ev: KeyboardEvent) => {
      const target = ev.target as HTMLElement | null;
      if (target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)) return;
      if (ev.key === 'm' || ev.key === 'M') {
        toggleExclusiveTool('measure');
        return;
      }
      if (ev.key === 'Escape') {
        if (modal) { setModal(null); return; }
        if (settingsOpen) { setSettingsOpen(false); return; }
        if (effectOpen) { setEffectOpen(false); return; }
        if (measureOn || areaZoomOn || livePosOn || panMode) {
          exitAllModes();
        }
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [modal, settingsOpen, effectOpen, measureOn, areaZoomOn, livePosOn, panMode, exitAllModes]);

  const material = useMemo(
    () => MATERIALS.find((m) => m.key === settings.materialKey) || MATERIALS[0],
    [settings.materialKey],
  );

  const clearMeasurements = () => {
    setMeasurements([]);
    setPendingPoint(null);
  };

  const resetSettings = () => setSettings(cloneSettings(DEFAULT_SETTINGS));

  const updateSetting = <K extends keyof ViewerSettings>(key: K, value: ViewerSettings[K]) => {
    setSettings((prev) => ({ ...prev, [key]: value }));
  };

  /* ---------- 结果派生数据（图例 / 结构树 / 弹窗共用） ---------- */
  const sum = result.summary;
  const thin = result.thinWall;
  const thresholds = result.thresholds;
  const faceUnit = t('faceUnit');
  const bandFaces: Record<RiskBandKey, number> = stats?.bandFaces ?? {
    high: sum.highFaces, medium: sum.mediumFaces, low: sum.lowFaces,
  };
  /** 每档风险的壁厚范围文案（按当前判定阈值）。 */
  const bandRange = (key: RiskBandKey): string => {
    if (key === 'high') return `< ${thresholds.highMM.toFixed(1)} mm`;
    if (key === 'medium') return `${thresholds.highMM.toFixed(1)}–${thresholds.mediumMM.toFixed(1)} mm`;
    return `≥ ${thresholds.mediumMM.toFixed(1)} mm`;
  };
  const thresholdText = `${t('riskHigh')} < ${thresholds.highMM.toFixed(1)} mm · ${t('riskMedium')} ${thresholds.highMM.toFixed(1)}–${thresholds.mediumMM.toFixed(1)} mm · ${t('riskLow')} ≥ ${thresholds.mediumMM.toFixed(1)} mm`;
  const volumeMM3 = sum.volumeMM3;

  /** 显示/隐藏快捷键：全部显示 ↔ 只看中/高风险（隐藏低风险）。 */
  const toggleQuickHide = () => {
    if (hiddenBands.length > 0) {
      setHiddenBands([]);
      showNotice(t('riskShowAllHint'));
    } else {
      setHiddenBands(['low']);
      showNotice(t('riskOnlyHint'));
    }
  };

  const toggleBand = (key: RiskBandKey) => {
    setHiddenBands((prev) => (prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]));
  };

  /* ---------- 工具栏定义 ---------- */
  const tools: ViewerTool[] = [
    { key: 'home', icon: Home, label: t('home'), primary: true, onClick: () => { controllerRef.current?.home(); } },
    { key: 'rotate', icon: RotateCw, label: t('rotate'), active: autoRotate, groupStart: true, primary: true, onClick: () => setAutoRotate((v) => !v) },
    {
      key: 'pan', icon: Move, label: t('pan'), active: panMode,
      onClick: () => {
        setPanMode((v) => !v);
        setMeasureOn(false); setAreaZoomOn(false); setLivePosOn(false);
      },
    },
    { key: 'legend', icon: SwatchBook, label: t('riskLegend'), active: legendOn, groupStart: true, onClick: () => setLegendOn((v) => !v) },
    { key: 'measure', icon: Ruler, label: t('measure'), active: measureOn, primary: true, onClick: () => toggleExclusiveTool('measure') },
    { key: 'props', icon: Info, label: t('props'), onClick: () => setModal('props') },
    { key: 'section', icon: Scissors, label: t('section'), active: sectionOn, primary: true, onClick: () => setSectionOn((v) => !v) },
    { key: 'bbox', icon: Box, label: t('bbox'), active: bboxOn, primary: true, onClick: () => setBBoxOn((v) => !v) },
    { key: 'tree', icon: ListTree, label: t('tree'), active: treeOpen, onClick: () => setTreeOpen((v) => !v) },
    { key: 'areaZoom', icon: ZoomIn, label: t('areaZoom'), active: areaZoomOn, compactHidden: true, onClick: () => toggleExclusiveTool('areaZoom') },
    {
      key: 'livePos', icon: Crosshair, label: t('livePos'), active: livePosOn, compactHidden: true,
      onClick: () => {
        setLivePosOn((v) => !v); setLivePos(null);
        setMeasureOn(false); setAreaZoomOn(false);
      },
    },
    { key: 'axes', icon: Compass, label: t('axes'), active: axesOn, compactHidden: true, onClick: () => setAxesOn((v) => !v) },
    { key: 'info', icon: Layers, label: t('info'), compactHidden: true, onClick: () => setModal('info') },
    { key: 'effect', icon: Sparkles, label: t('effect'), active: effectOpen, compactHidden: true, onClick: () => setEffectOpen((v) => !v) },
    {
      key: 'hide', icon: hiddenBands.length > 0 ? EyeOff : Eye, label: t('hide'), active: hiddenBands.length > 0,
      onClick: toggleQuickHide,
    },
    { key: 'shot', icon: Camera, label: t('shot'), onClick: takeScreenshot },
    { key: 'fullscreen', icon: fullscreen ? Minimize2 : Maximize2, label: fullscreen ? t('exitFullscreen') : t('fullscreen'), onClick: toggleFullscreen },
  ];

  const hint = measureOn ? t('hintMeasure')
    : areaZoomOn ? t('hintAreaZoom')
      : sectionOn ? t('hintSection')
        : t('hintDefault');

  const formatDims = (dims?: [number, number, number]) => {
    if (!dims) return '—';
    const u = unitLabel(settings.unit);
    return `${formatLen(dims[0], settings)} × ${formatLen(dims[1], settings)} × ${formatLen(dims[2], settings)} ${u}`;
  };

  /* ---------- 渲染 ---------- */
  return (
    <div className={`av-root ${fullscreen ? 'is-fullscreen' : ''}`} ref={rootRef}>
      <div className="av-stage" ref={stageRef} />

      {/* 底部悬浮左右旋转按钮（模型加载完成后显示） */}
      {phase === 'ready' ? (
        <ViewerRotateDock onRotate={(angle) => controllerRef.current?.rotate(angle)} t={t} />
      ) : null}

      {phase === 'loading' ? (
        <div className="av-overlay"><div className="spinner" /><span>{t('loading')}</span></div>
      ) : null}
      {phase === 'error' ? (
        <div className="av-overlay av-overlay--error">
          <Info size={22} />
          <strong>{t('errorTitle')}</strong>
          <span>{errorMsg}</span>
        </div>
      ) : null}

      {/* 框选放大矩形 */}
      {rect && rect.w > 2 && rect.h > 2 ? (
        <div className="av-zoom-rect" style={{ left: rect.x, top: rect.y, width: rect.w, height: rect.h }} />
      ) : null}

      {/* 实时位置气泡 */}
      {livePos && livePosOn ? (
        <div className="av-livepos" style={{ left: livePos.x + 14, top: livePos.y + 14 }}>
          <span className="av-livepos__title">{t('livePosTitle')}</span>
          <span>X {formatLen(livePos.raw[0], settings)} · Y {formatLen(livePos.raw[1], settings)} · Z {formatLen(livePos.raw[2], settings)} {unitLabel(settings.unit)}</span>
        </div>
      ) : null}

      {/* 顶部工具栏 */}
      {phase === 'ready' ? (
        <ViewerToolbar
          tools={tools}
          menuMode={settings.menuMode}
          collapsed={collapsed}
          onCollapsedChange={setCollapsed}
          settingsOpen={settingsOpen}
          onToggleSettings={() => { setSettingsOpen((v) => !v); setEffectOpen(false); }}
          t={t}
        />
      ) : null}

      {/* 工具参数面板：剖切 */}
      {phase === 'ready' && sectionOn ? (
        <div className="av-float-panel av-float-panel--bottom">
          <div className="av-slider-group">
            <button type="button" className="av-mini-btn" onClick={() => setSectionOn(false)} title={t('sectionOff')}>
              <Scissors size={13} /> {t('sectionAxis')}
            </button>
            {(['x', 'y', 'z'] as SectionAxis[]).map((axis) => (
              <button
                key={axis}
                type="button"
                className={`av-axis-btn ${sectionAxis === axis ? 'is-active' : ''}`}
                onClick={() => setSectionAxis(axis)}
              >
                {axis.toUpperCase()}
              </button>
            ))}
            <span className="av-slider-label">{t('sectionPos')}</span>
            <input
              type="range" min={0} max={1} step={0.005} value={sectionOffset}
              onChange={(ev) => setSectionOffset(Number(ev.target.value))}
              aria-label={t('sectionPos')}
            />
            <em>{Math.round(sectionOffset * 100)}%</em>
          </div>
        </div>
      ) : null}

      {/* 测量条 */}
      {phase === 'ready' && (measureOn || measurements.length > 0 || pendingPoint) ? (
        <div className="av-float-panel av-float-panel--bottom av-measure-bar">
          <button type="button" className={`av-mini-btn ${measureOn ? 'is-active' : ''}`} onClick={() => { setMeasureOn((v) => !v); setPendingPoint(null); }}>
            <Ruler size={13} /> {t('measure')}
          </button>
          <span className="av-slider-label">
            {measurements.length > 0 ? `${measurements.length} ${settings.language === 'en' ? 'pairs' : '组'}` : (pendingPoint ? (settings.language === 'en' ? 'Pick the second point' : '已选起点，请点击第二点') : '')}
          </span>
          <button type="button" className="av-mini-btn" onClick={clearMeasurements}>
            <Trash2 size={13} /> {t('clearMeasure')}
          </button>
        </div>
      ) : null}

      {/* 模型效果下拉 */}
      {settingsOpen ? null : effectOpen && phase === 'ready' ? (
        <div className="av-effect-menu">
          {EFFECT_OPTIONS.map((opt) => (
            <button
              key={opt.key}
              type="button"
              className={`av-effect-item ${settings.effect === opt.key ? 'is-active' : ''}`}
              onClick={() => { updateSetting('effect', opt.key); setEffectOpen(false); }}
            >
              <span>{settings.language === 'en' ? opt.en : opt.zh}</span>
              {settings.effect === opt.key ? <Check size={14} /> : null}
            </button>
          ))}
        </div>
      ) : null}

      {/* 色标图示（左下角浮动图例，默认显示与侧栏结果卡片一致） */}
      {phase === 'ready' && legendOn ? (
        <div className="av-legend" role="note" aria-label={t('riskLegend')}>
          <div className="av-legend__title"><SwatchBook size={13} /> {t('riskLegend')}</div>
          <ul className="av-legend__list">
            {BAND_KEYS.map((key) => (
              <li key={key}>
                <i style={{ background: RISK_CSS[key] }} />
                <span>{t(BAND_LABEL_KEY[key])} {bandRange(key)}</span>
                <strong>{bandFaces[key].toLocaleString()} {faceUnit}</strong>
              </li>
            ))}
          </ul>
          {thin ? (
            <>
              <p className="av-legend__sub">{t('riskThinTitle')}（pcs）</p>
              <ul className="av-legend__list">
                {thin.settings.bands.map((band) => (
                  <li key={band.key}>
                    <i style={{ background: band.color }} />
                    <span>{band.label} mm</span>
                    <strong>{thin.bandCounts?.[band.key] ?? 0} pcs</strong>
                  </li>
                ))}
              </ul>
            </>
          ) : null}
        </div>
      ) : null}

      {/* 结构树 = 风险分层：按高 / 中 / 低风险逐档显隐 */}
      {phase === 'ready' && treeOpen ? (
        <aside className="av-tree av-tree--risk">
          <div className="av-panel-head">
            <strong><ListTree size={15} /> {t('riskTreeTitle')}</strong>
            <button type="button" className="av-icon-btn" onClick={() => setTreeOpen(false)} aria-label={t('close')}><X size={14} /></button>
          </div>
          <div className="av-tree-actions">
            <button type="button" className="av-mini-btn" onClick={() => setHiddenBands([])}>{t('showAll')}</button>
            <button type="button" className="av-mini-btn" onClick={() => setHiddenBands([...BAND_KEYS])}>{t('hideAll')}</button>
          </div>
          <div className="av-tree-list">
            {BAND_KEYS.map((key) => {
              const visible = !hiddenBands.includes(key);
              return (
                <div key={key} className={`av-tree-item ${visible ? '' : 'is-hidden'}`}>
                  <button type="button" className="av-tree-eye" onClick={() => toggleBand(key)} aria-label={visible ? 'hide' : 'show'}>
                    {visible ? <Eye size={14} /> : <EyeOff size={14} />}
                  </button>
                  <div className="av-tree-main av-tree-main--static" title={`${t(BAND_LABEL_KEY[key])} ${bandRange(key)}`}>
                    <i className="av-tree-dot" style={{ background: RISK_CSS[key] }} />
                    <span className="av-tree-name">{t(BAND_LABEL_KEY[key])}</span>
                    <span className="av-tree-count">{bandFaces[key].toLocaleString()} {faceUnit}</span>
                  </div>
                </div>
              );
            })}
          </div>
        </aside>
      ) : null}

      {/* 设置面板（共享组件：颜色由分析结果决定，因此隐藏「模型颜色」一行） */}
      {settingsOpen ? (
        <ViewerSettingsPanel
          settings={settings}
          onChange={updateSetting}
          onReset={resetSettings}
          onClose={() => setSettingsOpen(false)}
          onHelp={() => { setSettingsOpen(false); setModal('help'); }}
          appVersion={appVersion}
          t={t}
          hideModelColor
        />
      ) : null}

      {/* 底部提示条 */}
      {phase === 'ready' ? (
        <div className="av-hint">
          <span>{hint}</span>
          {stats ? (
            <em>
              {stats.triangles.toLocaleString()} {settings.language === 'en' ? 'triangles' : '三角面'} · {t('riskHigh')} {bandFaces.high.toLocaleString()} {faceUnit}
            </em>
          ) : null}
        </div>
      ) : null}

      {notice ? <div className="av-notice">{notice}</div> : null}

      {/* 弹窗：模型属性 / 基本信息 / 帮助 */}
      {modal ? (
        <ViewerModal
          title={modal === 'props' ? t('propsTitle') : modal === 'info' ? t('infoTitle') : t('helpTitle')}
          closeLabel={t('close')}
          onClose={() => setModal(null)}
        >
          {modal === 'props' ? (
            <ViewerPropsDialog
              settings={settings}
              onChange={updateSetting}
              stats={{
                volumeMM3,
                areaMM2: stats?.areaMM2 ?? 0,
                dims: stats?.dims ?? sum.sizeMM,
                // 风险画布是一份整体网格（源文件不论含多少壳体都合并显示），实体数记 1；
                // 纯三角网格场景没有线条对象，线条数记 0。
                solids: 1,
                vertices: stats?.vertices ?? sum.vertices,
                lines: 0,
                triangles: stats?.triangles ?? sum.faces,
              }}
              t={t}
            />
          ) : null}
          {modal === 'info' ? (
            <>
              <dl className="av-kv">
                <dt>{t('infoDims')}</dt><dd>{formatDims(stats?.dims)}</dd>
                <dt>{t('infoVolume')}</dt><dd>{volumeMM3 > 0 ? formatVolume(volumeMM3, settings.unit) : '—'}</dd>
                <dt>{t('infoMaterial')}</dt><dd>{settings.language === 'en' ? material.en : material.zh}</dd>
                <dt>{t('infoWeight')}</dt><dd>{volumeMM3 > 0 ? formatMass(volumeMM3, material.density) : '—'}</dd>
                <dt>{t('infoTriangles')}</dt><dd>{(stats?.triangles ?? sum.faces).toLocaleString()}</dd>
                <dt>{t('infoRiskFaces')}</dt>
                <dd>
                  {t('riskHigh')} {bandFaces.high.toLocaleString()} · {t('riskMedium')} {bandFaces.medium.toLocaleString()} · {t('riskLow')} {bandFaces.low.toLocaleString()} {faceUnit}
                </dd>
                <dt>{t('infoThreshold')}</dt><dd>{thresholdText}</dd>
                <dt>{t('infoThin')}</dt><dd>{thin ? `${thin.thinWallCount} pcs` : '—'}</dd>
                <dt>{t('propsFile')}</dt><dd>{sourceName}</dd>
              </dl>
              <p className="av-modal-note">{t('infoNote')}</p>
            </>
          ) : null}
          {modal === 'help' ? (
            <ul className="av-help-list">
              {STR[settings.language].helpLines.map((line) => <li key={line}>{line}</li>)}
            </ul>
          ) : null}
        </ViewerModal>
      ) : null}
    </div>
  );
}

/**
 * AssemblyViewer —— 装配体拆分页专属的三维画布。
 *
 * 与通用的 ViewerStage（用于转换预览等）不同，这里加载后端生成的 OSBPART1 整体联动网格：
 * 每个零件是独立 Mesh，因而支持选中高亮、聚焦、显隐、爆炸、拖动、按零件上色等联动操作。
 *
 * 结构分两层：
 *   1. createAssemblyScene：纯 Three.js 控制器（模块级函数），管理场景 / 相机 / 交互；
 *   2. AssemblyViewer：React 组件，负责工具栏、设置面板、结构树、弹窗等界面与状态持久化。
 *
 * 工具（对照参考截图）：回到原点、旋转、平移、测量(M)、模型属性、剖切、包围盒、爆炸、结构树、
 * 拖动、局部放大、自由上色、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏。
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
  MousePointer2,
  Move,
  MessageSquareText,
  Palette,
  RotateCw,
  Ruler,
  Scissors,
  Share2,
  Sparkles,
  Trash2,
  Undo2,
  X,
  ZoomIn,
} from 'lucide-react';
import { fetchSplitAssembly } from '../lib/api';
import { parseSplitAssembly } from '../lib/splitAssembly';
import { computeOBB } from '../lib/obb';
import type { SplitPart } from '../types';
import {
  ASSEMBLY_SETTINGS_STORAGE_KEY,
  DEFAULT_SETTINGS,
  EFFECT_OPTIONS,
  MATERIALS,
  PAINT_COLORS,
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
  ViewerIcon,
  ViewerSettings,
} from './viewer/viewerShared';
import { ViewerToolbar } from './viewer/ViewerToolbar';
import type { ViewerTool } from './viewer/ViewerToolbar';
import { ViewerRotateDock } from './viewer/ViewerRotateDock';
import { ViewerSettingsPanel } from './viewer/ViewerSettingsPanel';
import { ViewerModal } from './viewer/ViewerModal';
import { ViewerPropsDialog } from './viewer/ViewerPropsDialog';

/* ------------------------------------------------------------------ *
 *  组件对外类型
 * ------------------------------------------------------------------ */

export interface AssemblyViewerStats {
  triangles: number;
  vertices: number;
  dims?: [number, number, number];
  partCount: number;
}

export interface AssemblyViewerProps {
  jobId: string;
  parts: SplitPart[];
  sourceName: string;
  formatLabel?: string;
  splitMode?: string;
  appVersion: string;
  selectedPartId: string | null;
  onSelectPart: (partId: string | null) => void;
  onStats?: (stats: AssemblyViewerStats) => void;
  /** 整体网格加载 / 解析失败时通知父组件回退到逐件预览模式。 */
  onUnavailable?: (message: string) => void;
}

/* ------------------------------------------------------------------ *
 *  装配体专属文案（与共享文案合并后使用）
 * ------------------------------------------------------------------ */

const ASM_STR = {
  zh: {
    explode: '爆炸', drag: '拖动', paint: '自由上色',
    annotate: '批注', hintAnno: '批注：可先输入说明文字，再点击模型放置标注；二级条可撤销 / 清空 / 完成',
    annoUndo: '撤销', annoClear: '清空', annoDone: '完成', annoPlaceholder: '输入标注说明（可选），点击模型放置',
    dragSingle: '单个拖动', dragResetOne: '单个复位', dragResetAll: '全部复位', dragUndo: '撤销',
    dragResetOneHint: '将选中的零件复位到原始位置',
    dragResetAllHint: '将所有零件复位到原始位置',
    dragUndoHint: '撤销上一次拖动或复位',
    hintDrag: '拖动：按住零件并移动鼠标；可单个复位 / 全部复位，Esc 退出',
    hintPaint: '自由上色：选择颜色后点击零件',
    hintExplode: '爆炸：拖动滑块调整零件分离距离',
    loading: '正在加载装配体联动网格…',
    empty: '整体网格中没有可显示的零件',
    treeTitle: '结构树', showAll: '全部显示', hideAll: '全部隐藏',
    partPrefix: '零件', noName: '未命名', clearPaint: '清除上色',
    explodeAmount: '爆炸强度', explodeOff: '收起爆炸',
    propsTitle: '模型属性', propsFile: '文件名称',
    modeStructure: 'STEP 结构树', modeComponents: '网格连通分量',
    infoTitle: '基本信息', infoDims: '包围盒尺寸', infoVolume: '总体积', infoArea: '总表面积',
    infoWeight: '估算质量', infoMaterial: '预设材料', infoParts: '零件数量',
    infoVolumeNote: '体积由各零件 B-Rep / 三角面统计累加',
    helpTitle: '操作帮助',
    helpLines: [
      '左键拖拽旋转，右键拖拽平移，滚轮缩放；点击零件可选中并高亮。',
      '底部 ↺ / ↻ 悬浮按钮：点击向左 / 向右步进旋转 45°。',
      '快捷键：M 切换测量；Esc 退出当前工具 / 关闭弹窗。',
      '测量：开启后依次点击模型上两点，显示两点距离（标签前缀按圆心距显示默认值 d / dmin / dmax，小数位 2–5 位可调）；再次点击「测量」或清除按钮可清空。',
      '剖切 / 爆炸：开启后在画布下方拖动滑块调整；结构树可逐件显示或隐藏，也可全部显示 / 全部隐藏。',
      '拖动：按住零件移动鼠标；二级条可撤销、单个复位或全部复位（仅改变画布中的摆放，不会改写下载文件）。',
      '模型属性：分基础属性（体积、表面积、包围盒、包围盒体积、预设材料、重量，数值可一键复制）与场景属性（实体数、顶点数、线条数、三角面数）；切换预设材料后重量即时重算。',
      '设置面板：可调背景色、模型颜色、语言、单位、测量小数位、原点模式、缩放中心、菜单模式、圆心距显示默认值、包围盒默认与预设材料，支持恢复原始设置并本地持久化。',
      '模型效果：在工具栏「模型效果」弹层中切换透明 / 轮廓线 / 线框模式 / 无阴影，点左侧撤销图标恢复标准效果。',
      '批注：开启后点击模型放置编号标注，可在二级条先输入说明文字；支持撤销、清空与完成；「分享」复制当前页面链接。',
    ],
  },
  en: {
    explode: 'Explode', drag: 'Drag', paint: 'Paint',
    annotate: 'Annotate', hintAnno: 'Annotate: type an optional note, then click the model to place a numbered pin; undo / clear / finish in the sub-bar',
    annoUndo: 'Undo', annoClear: 'Clear', annoDone: 'Finish', annoPlaceholder: 'Type a note (optional), click the model to place',
    dragSingle: 'Drag one', dragResetOne: 'Reset one', dragResetAll: 'Reset all', dragUndo: 'Undo',
    dragResetOneHint: 'Reset the selected part to its original position',
    dragResetAllHint: 'Reset all parts to their original positions',
    dragUndoHint: 'Undo the last drag or reset',
    hintDrag: 'Drag: hold a part and move the mouse; reset one or all; Esc exits',
    hintPaint: 'Paint: pick a color, then click a part',
    hintExplode: 'Explode: drag the slider to separate parts',
    loading: 'Loading assembly mesh…',
    empty: 'No renderable parts in the assembly mesh',
    treeTitle: 'Structure tree', showAll: 'Show all', hideAll: 'Hide all',
    partPrefix: 'Part', noName: 'Unnamed', clearPaint: 'Clear colors',
    explodeAmount: 'Explode amount', explodeOff: 'Disable explode',
    propsTitle: 'Model properties', propsFile: 'File',
    modeStructure: 'STEP structure tree', modeComponents: 'Mesh connected components',
    infoTitle: 'Basic info', infoDims: 'Bounding box', infoVolume: 'Total volume', infoArea: 'Total area',
    infoWeight: 'Estimated mass', infoMaterial: 'Material preset', infoParts: 'Parts',
    infoVolumeNote: 'Volume sums per-part B-Rep / triangle statistics',
    helpTitle: 'Help',
    helpLines: [
      'Left-drag to rotate, right-drag to pan, wheel to zoom; click a part to select it.',
      'The ↺ / ↻ dock at the bottom rotates the view 45° per click (left / right).',
      'Shortcuts: M toggles Measure; Esc exits the active tool or closes dialogs.',
      'Measure: click two points on the model to see the distance (label prefix follows the center-distance display: d / dmin / dmax; 2–5 decimals); clear from the panel.',
      'Section / Explode: adjust with the slider at the bottom; the structure tree toggles parts individually or all at once.',
      'Drag: hold a part to move it; the sub-bar can undo, reset one or reset all (visual only; downloaded files are unchanged).',
      'Model properties: basic properties (volume, surface area, bounding box, bounding-box volume, material preset, weight; each value copyable) and scene properties (solids, vertices, lines, triangles); weight recalculates when the preset changes.',
      'Settings: background, model color, language, unit, measurement decimals, origin mode, zoom anchor, menu mode, center-distance display, default bounding box and material preset; restore defaults supported and persisted locally.',
      'Effects: switch Transparent / Outline / Wireframe / No shading from the Effect popup in the toolbar; the undo icon restores the standard look.',
      'Annotate: click the model to drop numbered pins (type an optional note in the sub-bar first); undo, clear and finish supported; Share copies the page link.',
    ],
  },
} as const;

/** 合并共享文案与本页专属文案，得到完整的多语言字典。 */
const STR = {
  zh: { ...SHARED_STR.zh, ...ASM_STR.zh },
  en: { ...SHARED_STR.en, ...ASM_STR.en },
} as const;

type StrKey = keyof typeof STR.zh;

/* ------------------------------------------------------------------ *
 *  Three.js 场景控制器
 * ------------------------------------------------------------------ */

interface PartMeta {
  id: string;
  index: number;
  name: string;
  triangles: number;
  volume?: number;
  area?: number;
  centroid?: [number, number, number];
  bbox?: { min: [number, number, number]; max: [number, number, number] };
}

interface PartRuntime {
  id: string;
  index: number;
  name: string;
  mesh: THREE.Mesh;
  geometry: THREE.BufferGeometry;
  material: THREE.MeshStandardMaterial;
  /** 质心（cadGroup 原始坐标 mm） */
  centroid: THREE.Vector3;
  /** 零件包围盒中心（原始坐标 mm） */
  centerRaw: THREE.Vector3;
  partRadius: number;
  triangles: number;
  volume: number;
  area: number;
  /** 拖动产生的偏移（原始坐标 mm） */
  userOffset: THREE.Vector3;
}

interface Measurement {
  id: string;
  a: [number, number, number];
  b: [number, number, number];
  /** 两点距离（mm） */
  distance: number;
}

/** 批注标注：模型表面一点（cadGroup 原始坐标 mm）+ 可选说明文字，编号在渲染时按顺序生成。 */
interface Annotation {
  id: string;
  text: string;
  pos: [number, number, number];
}

interface PointerMode {
  measure: boolean;
  paint: boolean;
  areaZoom: boolean;
  drag: boolean;
  livePos: boolean;
  annotate: boolean;
}

/** 拖动二级工具条所需状态：能否撤销 + 当前被拖动过的零件 id 列表。 */
interface DragUiState {
  canUndo: boolean;
  movedIds: string[];
}

interface SceneHooks {
  onSelect: (partId: string | null) => void;
  onMeasurePoint: (point: [number, number, number]) => void;
  onPaintPart: (partId: string) => void;
  onLivePos: (pos: { x: number; y: number; raw: [number, number, number] } | null) => void;
  onRect: (rect: { x: number; y: number; w: number; h: number } | null) => void;
  onDragState: (state: DragUiState) => void;
  /** 批注模式下点击模型表面：回传 cadGroup 原始坐标，由 React 层维护标注列表。 */
  onAnnotatePoint: (point: [number, number, number]) => void;
}

interface AssemblyController {
  stats: AssemblyViewerStats;
  dims: [number, number, number];
  totalVolume: number;
  totalArea: number;
  hasMetaVolume: boolean;
  home: () => void;
  /** 左右旋转：相机绕目标点竖直轴步进（正值向右 / 负值向左，弧度）。 */
  rotate: (angle: number) => void;
  focusPart: (partId: string) => void;
  setSettings: (s: ViewerSettings) => void;
  setSelection: (partId: string | null, focus: boolean) => void;
  setHidden: (ids: string[]) => void;
  setCustomColors: (colors: Record<string, string>) => void;
  setExploded: (on: boolean, amount: number) => void;
  setSection: (on: boolean, axis: SectionAxis, offset: number) => void;
  setAxes: (on: boolean) => void;
  setBBox: (on: boolean, type: BBoxType) => void;
  setAutoRotate: (on: boolean) => void;
  setPanMode: (on: boolean) => void;
  setPointerMode: (mode: PointerMode) => void;
  setMeasurements: (list: Measurement[], pending: [number, number, number] | null) => void;
  /** 同步批注标注列表（全量替换，按数组顺序编号）。 */
  setAnnotations: (list: Annotation[]) => void;
  /** 复位拖动偏移：不传 partId 复位全部零件，返回是否真的发生了变化。 */
  resetDrag: (partId?: string) => boolean;
  /** 撤销上一步拖动 / 复位，返回是否成功撤销。 */
  undoDrag: () => boolean;
  screenshot: (filename: string) => void;
  dispose: () => void;
}

const ACCENT = 0x2f6bf0;
const ORANGE = 0xf97316;


/** 创建装配体场景控制器并返回句柄。 */
function createAssemblyScene(
  container: HTMLDivElement,
  assembly: ReturnType<typeof parseSplitAssembly>,
  metaList: SplitPart[],
  initialSettings: ViewerSettings,
  hooks: SceneHooks,
): AssemblyController {
  /* ---------- 基础渲染器 / 场景 / 相机 ---------- */
  const renderer = new THREE.WebGLRenderer({ antialias: true, preserveDrawingBuffer: true, powerPreference: 'high-performance' });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.outputColorSpace = THREE.SRGBColorSpace;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.04;
  renderer.localClippingEnabled = true;
  renderer.setSize(Math.max(container.clientWidth, 320), Math.max(container.clientHeight, 320));
  renderer.domElement.setAttribute('aria-label', '装配体三维预览');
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

  /* ---------- 构建零件 Mesh ---------- */
  const metaByIndex = new Map<number, SplitPart>();
  for (const p of metaList) metaByIndex.set(p.index, p);
  const usedIds = new Set<string>();
  const parts: PartRuntime[] = [];
  let totalTriangles = 0;
  let totalVertices = 0;
  let totalVolume = 0;
  let totalArea = 0;
  let hasMetaVolume = false;
  let metaVolumeCount = 0;

  for (const ap of assembly.parts) {
    const meta = metaByIndex.get(ap.index);
    let id = meta?.id || `p${String(ap.index).padStart(4, '0')}`;
    if (usedIds.has(id)) id = `${id}_${ap.index}`;
    usedIds.add(id);
    const name = meta?.name || `零件 ${ap.index}`;

    const geometry = new THREE.BufferGeometry();
    geometry.setAttribute('position', new THREE.BufferAttribute(ap.positions, 3));
    geometry.computeVertexNormals();
    geometry.computeBoundingBox();
    geometry.computeBoundingSphere();

    let partBox: THREE.Box3;
    if (meta?.bbox) {
      partBox = new THREE.Box3(
        new THREE.Vector3(...meta.bbox.min),
        new THREE.Vector3(...meta.bbox.max),
      );
    } else {
      partBox = geometry.boundingBox ? geometry.boundingBox.clone() : new THREE.Box3(new THREE.Vector3(-1, -1, -1), new THREE.Vector3(1, 1, 1));
    }
    const centerRaw = partBox.getCenter(new THREE.Vector3());
    const centroidRaw = meta?.centroid
      ? new THREE.Vector3(meta.centroid[0], meta.centroid[1], meta.centroid[2])
      : centerRaw.clone();
    const partRadius = geometry.boundingSphere ? Math.max(geometry.boundingSphere.radius, 1e-3) : 1;

    const material = new THREE.MeshStandardMaterial({
      color: initialSettings.modelColor,
      roughness: 0.5,
      metalness: 0.1,
      side: THREE.DoubleSide,
    });
    const mesh = new THREE.Mesh(geometry, material);
    mesh.name = name;
    mesh.userData.partId = id;
    cadGroup.add(mesh);

    parts.push({
      id, index: ap.index, name, mesh, geometry, material,
      centroid: centroidRaw, centerRaw, partRadius,
      triangles: ap.triangles, volume: meta?.volume ?? 0, area: meta?.area ?? 0,
      userOffset: new THREE.Vector3(),
    });
    totalTriangles += ap.triangles;
    totalVertices += ap.positions.length / 3;
    if (typeof meta?.volume === 'number' && meta.volume > 0) {
      totalVolume += meta.volume;
      metaVolumeCount += 1;
    }
    if (typeof meta?.area === 'number') totalArea += meta.area;
  }
  hasMetaVolume = metaVolumeCount === parts.length && parts.length > 0;
  const partById = new Map<string, PartRuntime>();
  for (const p of parts) partById.set(p.id, p);

  // 整体原始包围盒 / 尺寸 / 中心 / 半径。
  const rootBoxRaw = new THREE.Box3();
  for (const p of parts) {
    if (p.geometry.boundingBox) rootBoxRaw.union(p.geometry.boundingBox);
  }
  if (rootBoxRaw.isEmpty()) {
    rootBoxRaw.set(new THREE.Vector3(-1, -1, -1), new THREE.Vector3(1, 1, 1));
  }
  const dimsVec = rootBoxRaw.getSize(new THREE.Vector3());
  const centerRaw = rootBoxRaw.getCenter(new THREE.Vector3());
  const radius = Math.max(rootBoxRaw.getBoundingSphere(new THREE.Sphere()).radius, 0.5);

  // 把模型整体平移到世界坐标（不移动原点，只是让 cadGroup 保持原始坐标便于测量）。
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
  axesHelper.position.copy(centerRaw).applyMatrix4(cadGroup.matrixWorld);
  // 让坐标轴原点落在模型处的世界坐标；不随旋转变化（cadGroup 初值即最终值）。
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
  const computeHomeView = (settings: ViewerSettings) => {
    let target = worldCenter.clone();
    if (settings.originMode === 'model') target = new THREE.Vector3(0, 0, 0).applyMatrix4(cadGroup.matrixWorld);
    if (settings.originMode === 'world') target = new THREE.Vector3(0, 0, 0);
    const dir = new THREE.Vector3(1.55, 1.15, 1.85).normalize();
    const dist = Math.max(radius * 2.55, target.distanceTo(worldCenter) + radius * 2.35);
    return { position: target.clone().addScaledVector(dir, dist), target };
  };

  let settings: ViewerSettings = cloneSettings(initialSettings);
  let currentMeasurements: Measurement[] = [];
  let currentPending: [number, number, number] | null = null;
  let selectedId: string | null = null;
  let hiddenIds = new Set<string>();
  let customColors: Record<string, string> = {};
  let explodeOn = false;
  let explodeAmount = 0;
  let sectionOn = false;
  let sectionAxis: SectionAxis = 'z';
  let sectionOffset = 0.5;

  const applyTransform = (part: PartRuntime) => {
    const offset = new THREE.Vector3();
    if (explodeOn && explodeAmount > 0) {
      const dir = part.centroid.clone().sub(centerRaw);
      const len = dir.length();
      if (len < radius * 0.02) {
        // 质心几乎在装配中心（例如同心套筒）：沿 Z 轴向上散开，避免堆叠在一起。
        dir.set(0, 0, 1);
      } else {
        dir.multiplyScalar(1 / len);
      }
      offset.copy(dir).multiplyScalar(radius * 1.15 * explodeAmount);
    }
    part.mesh.position.copy(part.userOffset).add(offset);
  };
  const applyAllTransforms = () => {
    for (const p of parts) applyTransform(p);
  };

  /* ---------- 拖动历史（撤销 / 单个复位 / 全部复位） ---------- */
  // 只记录被移动过的零件偏移，快照体积小；每步操作前压栈，撤销时整体恢复。
  type OffsetSnapshot = Map<string, [number, number, number]>;
  const DRAG_HISTORY_LIMIT = 50;
  const dragHistory: OffsetSnapshot[] = [];
  const DRAG_EPS = 1e-12;

  /** 生成偏移快照；override 用于记录「拖动前」的起始偏移。 */
  const snapshotOffsets = (override?: { part: PartRuntime; offset: THREE.Vector3 }): OffsetSnapshot => {
    const snap: OffsetSnapshot = new Map();
    for (const p of parts) {
      const off = override && override.part.id === p.id ? override.offset : p.userOffset;
      if (off.lengthSq() > DRAG_EPS) snap.set(p.id, [off.x, off.y, off.z]);
    }
    return snap;
  };

  const pushDragHistory = (snap: OffsetSnapshot) => {
    dragHistory.push(snap);
    if (dragHistory.length > DRAG_HISTORY_LIMIT) dragHistory.shift();
  };

  /** 把工具条状态（能否撤销、哪些零件被移动过）同步给 React。 */
  const emitDragState = () => {
    const movedIds: string[] = [];
    for (const p of parts) if (p.userOffset.lengthSq() > DRAG_EPS) movedIds.push(p.id);
    hooks.onDragState({ canUndo: dragHistory.length > 0, movedIds });
  };

  const resetDragOffset = (partId?: string): boolean => {
    const targets = partId ? parts.filter((p) => p.id === partId) : parts;
    if (!targets.some((p) => p.userOffset.lengthSq() > DRAG_EPS)) return false;
    pushDragHistory(snapshotOffsets());
    for (const p of targets) {
      p.userOffset.set(0, 0, 0);
      applyTransform(p);
    }
    emitDragState();
    return true;
  };

  const undoDragOffset = (): boolean => {
    const snap = dragHistory.pop();
    if (!snap) return false;
    for (const p of parts) {
      const v = snap.get(p.id);
      if (v) p.userOffset.set(v[0], v[1], v[2]); else p.userOffset.set(0, 0, 0);
      applyTransform(p);
    }
    emitDragState();
    return true;
  };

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

  const focusPart = (partId: string) => {
    const part = partById.get(partId);
    if (!part) return;
    // 以零件的包围盒中心（加当前拖动 / 爆炸偏移）为目标点。
    const localCenter = part.centerRaw.clone().add(part.mesh.position);
    const target = cadGroup.localToWorld(localCenter);
    const dir = camera.position.clone().sub(controls.target);
    if (dir.lengthSq() < 1e-9) dir.set(1.55, 1.15, 1.85);
    dir.normalize();
    // 3.9 倍外接球半径：垂直视场 36° 下给零件四周留约 25% 边距，避免大零件贴边裁切。
    const dist = Math.min(Math.max(part.partRadius * 3.9, radius * 0.34), radius * 6);
    flyTo(target.clone().addScaledVector(dir, dist), target, 480);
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
    const targetWorld = hit ? hit.point.clone() : controls.target.clone();
    const tv = new THREE.Vector3().copy(targetWorld);
    // 把世界坐标目标点转成局部，方便与动画 / 控制器共享（controls.target 用世界坐标）。
    const dir = camera.position.clone().sub(controls.target).normalize();
    const curDist = camera.position.distanceTo(controls.target);
    const tiny = w < 14 && h < 14;
    const factor = tiny ? 0.55 : Math.max(0.18, Math.min(0.82, Math.max(w / rect.width, h / rect.height) * 1.18));
    flyTo(tv.clone().addScaledVector(dir, Math.max(curDist * factor, radius * 0.05)), tv, 380);
  };

  /* ---------- 选择 / 显示隐藏 / 材质 ---------- */
  let lastEffect: EffectKey | null = null;

  /* ---------- 轮廓线：折角 ≥25° 的特征边叠加线框，挂在零件网格下（跟随拖动 / 爆炸偏移） ---------- */
  const edgeMaterial = new THREE.LineBasicMaterial({ color: 0x1f2937, transparent: true, opacity: 0.85 });
  const setEdgeOverlays = (on: boolean) => {
    for (const p of parts) {
      const existing = p.mesh.getObjectByName('osbOutlineEdges') as THREE.LineSegments | undefined;
      if (on && !existing) {
        const edges = new THREE.LineSegments(new THREE.EdgesGeometry(p.geometry, 25), edgeMaterial);
        edges.name = 'osbOutlineEdges';
        p.mesh.add(edges);
      } else if (!on && existing) {
        p.mesh.remove(existing);
        existing.geometry.dispose();
      }
    }
  };

  const updateMaterials = () => {
    const effect = settings.effect;
    const flagsChanged = lastEffect !== effect;
    for (const p of parts) {
      const m = p.material;
      const base = customColors[p.id] || settings.modelColor;
      m.color.set(base);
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
      const selected = p.id === selectedId;
      if (effect === 'flat') {
        // 无阴影：本体色转黑 + 自发光 = 材质本色，得到不受光照渐变影响的均匀纯色；选中高亮优先。
        m.color.set('#0b0f19');
        m.emissive.set(selected ? '#2f6bf0' : base);
        m.emissiveIntensity = selected ? 0.55 : 1;
      } else {
        m.emissive.setHex(selected ? ACCENT : 0x000000);
        m.emissiveIntensity = selected ? 0.55 : 0;
      }
      if (flagsChanged) m.needsUpdate = true;
    }
    if (flagsChanged) setEdgeOverlays(effect === 'outline');
    lastEffect = effect;
  };

  const applyVisibility = () => {
    for (const p of parts) p.mesh.visible = !hiddenIds.has(p.id);
  };

  /* ---------- 包围盒（AABB / OBB） ---------- */
  let bboxOn = false;
  let bboxType: BBoxType = settings.bboxType;
  let bboxHelper: THREE.Object3D | null = null;

  // 启动时对整体顶点等距采样一次，供 OBB 计算使用（避免每次切换都重扫全部三角面）。
  const obb = (() => {
    const budget = 18000;
    const perPart = Math.max(1, Math.floor(budget / Math.max(parts.length, 1)));
    const sample: number[] = [];
    for (const p of parts) {
      const pos = p.geometry.getAttribute('position') as THREE.BufferAttribute;
      const total = pos.count;
      const step = Math.max(1, Math.ceil(total / perPart));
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
      for (const p of parts) {
        if (p.material.clippingPlanes && p.material.clippingPlanes.length > 0) {
          p.material.clippingPlanes = [];
          p.material.needsUpdate = true;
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
    for (const p of parts) {
      if (!p.material.clippingPlanes || p.material.clippingPlanes.length !== 1) {
        p.material.clippingPlanes = [sectionPlane];
      }
      // 材质首次启用 / 取消裁剪面后需要重新编译着色器。
      p.material.needsUpdate = true;
    }
  };

  /* ---------- 测量渲染（线段 + 端点球 + Sprite 标签） ---------- */
  const measureGroup = new THREE.Group();
  cadGroup.add(measureGroup);

  const renderMeasurements = () => {
    // 先清空旧内容（disposeObject 会一并释放旧线段 / 端点 / 标签贴图）。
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

  /* ---------- 批注渲染（编号 Sprite，可选说明文字） ---------- */
  const annotationGroup = new THREE.Group();
  cadGroup.add(annotationGroup);
  let currentAnnotations: Annotation[] = [];

  const renderAnnotations = () => {
    for (const child of [...annotationGroup.children]) {
      annotationGroup.remove(child);
      disposeObject(child);
    }
    const labelHeight = Math.max(radius * 0.085, 0.01);
    currentAnnotations.forEach((item, i) => {
      const text = item.text ? `${i + 1}. ${item.text}` : `${i + 1}`;
      const sprite = makeLabelSprite(text, labelHeight);
      sprite.position.set(item.pos[0], item.pos[1], item.pos[2]);
      sprite.renderOrder = 999;
      annotationGroup.add(sprite);
    });
  };

  /* ---------- 射线拾取 / 指针交互 ---------- */
  const raycaster = new THREE.Raycaster();
  const pointerNdc = new THREE.Vector2();
  let pointerMode: PointerMode = { measure: false, paint: false, areaZoom: false, drag: false, livePos: false, annotate: false };

  const visibleMeshes = () => parts.filter((p) => p.mesh.visible).map((p) => p.mesh);

  const pickAtClient = (clientX: number, clientY: number): { part: PartRuntime; point: THREE.Vector3 } | null => {
    const rect = renderer.domElement.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return null;
    pointerNdc.set(((clientX - rect.left) / rect.width) * 2 - 1, -((clientY - rect.top) / rect.height) * 2 + 1);
    raycaster.setFromCamera(pointerNdc, camera);
    const hits = raycaster.intersectObjects(visibleMeshes(), false);
    if (hits.length === 0) return null;
    const hit = hits[0];
    const id = (hit.object as THREE.Mesh).userData.partId as string | undefined;
    const part = id ? partById.get(id) : undefined;
    if (!part) return null;
    return { part, point: hit.point.clone() };
  };

  const worldPointToRaw = (worldPoint: THREE.Vector3): [number, number, number] => {
    const local = cadGroup.worldToLocal(worldPoint.clone());
    return [local.x, local.y, local.z];
  };

  const pickFromRay = (): { part: PartRuntime; point: THREE.Vector3 } | null => {
    const hits = raycaster.intersectObjects(visibleMeshes(), false);
    if (hits.length === 0) return null;
    const hit = hits[0];
    const id = (hit.object as THREE.Mesh).userData.partId as string | undefined;
    const part = id ? partById.get(id) : undefined;
    if (!part) return null;
    return { part, point: hit.point.clone() };
  };

  interface PointerState {
    downX: number;
    downY: number;
    moved: boolean;
    dragging: PartRuntime | null;
    dragPlane: THREE.Plane | null;
    dragLast: THREE.Vector3 | null;
    startOffset: THREE.Vector3 | null;
    areaStart: { x: number; y: number } | null;
  }
  let pointerState: PointerState | null = null;
  let lastLiveTs = 0;

  /** 测量 / 上色 / 局部放大 / 批注 / 正在拖动零件时暂停轨道控制器，避免旋转与点击冲突。 */
  const syncControlsEnabled = () => {
    const busy = pointerMode.measure || pointerMode.paint || pointerMode.areaZoom || pointerMode.annotate
      || (pointerState !== null && pointerState.dragging !== null && pointerState.dragPlane !== null);
    controls.enabled = !busy;
  };

  const setCursor = () => {
    const c = renderer.domElement.style.cursor;
    if (pointerMode.measure || pointerMode.areaZoom || pointerMode.annotate) renderer.domElement.style.cursor = 'crosshair';
    else if (pointerMode.drag) renderer.domElement.style.cursor = 'grab';
    else if (pointerMode.paint) renderer.domElement.style.cursor = 'pointer';
    else if (pointerMode.livePos) renderer.domElement.style.cursor = 'crosshair';
    else if (c === 'crosshair' || c === 'grab' || c === 'pointer') renderer.domElement.style.cursor = 'default';
  };

  const onPointerDown = (ev: PointerEvent) => {
    if (ev.button !== 0) return;
    const rect = renderer.domElement.getBoundingClientRect();
    const x = ev.clientX - rect.left;
    const y = ev.clientY - rect.top;
    camAnim = null;
    if (pointerMode.areaZoom) {
      pointerState = { downX: x, downY: y, moved: false, dragging: null, dragPlane: null, dragLast: null, startOffset: null, areaStart: { x, y } };
      renderer.domElement.setPointerCapture(ev.pointerId);
      return;
    }
    if (pointerMode.drag) {
      const picked = pickAtClient(ev.clientX, ev.clientY);
      if (picked) {
        hooks.onSelect(picked.part.id);
        const dir = camera.getWorldDirection(new THREE.Vector3());
        const worldCenter = cadGroup.localToWorld(picked.part.centerRaw.clone().add(picked.part.mesh.position));
        const plane = new THREE.Plane().setFromNormalAndCoplanarPoint(dir, worldCenter);
        raycaster.setFromCamera(
          new THREE.Vector2(((ev.clientX - rect.left) / rect.width) * 2 - 1, -((ev.clientY - rect.top) / rect.height) * 2 + 1),
          camera,
        );
        const hit = new THREE.Vector3();
        raycaster.ray.intersectPlane(plane, hit);
        pointerState = {
          downX: x, downY: y, moved: false, dragging: picked.part, dragPlane: plane,
          dragLast: hit, startOffset: picked.part.userOffset.clone(), areaStart: null,
        };
        renderer.domElement.setPointerCapture(ev.pointerId);
        renderer.domElement.style.cursor = 'grabbing';
        syncControlsEnabled();
        return;
      }
    }
    pointerState = { downX: x, downY: y, moved: false, dragging: null, dragPlane: null, dragLast: null, startOffset: null, areaStart: null };
  };

  const onPointerMove = (ev: PointerEvent) => {
    const rect = renderer.domElement.getBoundingClientRect();
    const x = ev.clientX - rect.left;
    const y = ev.clientY - rect.top;

    if (pointerState) {
      if (Math.abs(x - pointerState.downX) > 4 || Math.abs(y - pointerState.downY) > 4) pointerState.moved = true;
      if (pointerState.areaStart) {
        hooks.onRect({
          x: Math.min(pointerState.areaStart.x, x),
          y: Math.min(pointerState.areaStart.y, y),
          w: Math.abs(x - pointerState.areaStart.x),
          h: Math.abs(y - pointerState.areaStart.y),
        });
        return;
      }
      if (pointerState.dragging && pointerState.dragPlane && pointerState.dragLast && pointerState.startOffset) {
        raycaster.setFromCamera(
          new THREE.Vector2((x / rect.width) * 2 - 1, -(y / rect.height) * 2 + 1),
          camera,
        );
        const hit = new THREE.Vector3();
        if (raycaster.ray.intersectPlane(pointerState.dragPlane, hit)) {
          const deltaWorld = hit.clone().sub(pointerState.dragLast);
          const invQ = cadGroup.quaternion.clone().invert();
          const deltaLocal = deltaWorld.applyQuaternion(invQ);
          pointerState.dragging.userOffset.copy(pointerState.startOffset).add(deltaLocal);
          applyTransform(pointerState.dragging);
        }
        return;
      }
    }

    if (pointerMode.livePos) {
      const now = performance.now();
      if (now - lastLiveTs > 36) {
        lastLiveTs = now;
        const picked = pickAtClient(ev.clientX, ev.clientY);
        if (picked) {
          hooks.onLivePos({ x, y, raw: worldPointToRaw(picked.point) });
        } else {
          hooks.onLivePos(null);
        }
      }
    }
  };

  const onPointerUp = (ev: PointerEvent) => {
    if (ev.button !== 0 || !pointerState) return;
    const rect = renderer.domElement.getBoundingClientRect();
    const x = ev.clientX - rect.left;
    const y = ev.clientY - rect.top;
    const state = pointerState;
    pointerState = null;
    syncControlsEnabled();

    if (state.areaStart) {
      hooks.onRect(null);
      // 只有拖动出了矩形才框选放大；单击则围绕点击处放大。
      zoomToRect(state.areaStart.x, state.areaStart.y, x, y);
      setCursor();
      return;
    }
    if (state.dragging) {
      // 真正挪动过才记一步历史；只点击选中零件不产生空的撤销记录。
      if (state.startOffset && state.dragging.userOffset.distanceToSquared(state.startOffset) > DRAG_EPS) {
        pushDragHistory(snapshotOffsets({ part: state.dragging, offset: state.startOffset }));
      }
      emitDragState();
      setCursor();
      return;
    }
    if (state.moved) return;

    // 未拖动 = 点击：按当前工具决定行为。
    if (pointerMode.measure) {
      const picked = pickAtClient(ev.clientX, ev.clientY);
      if (picked) hooks.onMeasurePoint(worldPointToRaw(picked.point));
      return;
    }
    if (pointerMode.paint) {
      const picked = pickAtClient(ev.clientX, ev.clientY);
      if (picked) hooks.onPaintPart(picked.part.id);
      return;
    }
    if (pointerMode.annotate) {
      const picked = pickAtClient(ev.clientX, ev.clientY);
      if (picked) hooks.onAnnotatePoint(worldPointToRaw(picked.point));
      return;
    }
    if (pointerMode.areaZoom) return;
    const picked = pickAtClient(ev.clientX, ev.clientY);
    hooks.onSelect(picked ? picked.part.id : null);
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
  // 初始视角直接落位，不做「飞入」动画。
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
  const controller: AssemblyController = {
    stats: { triangles: totalTriangles, vertices: totalVertices, dims: [dimsVec.x, dimsVec.y, dimsVec.z], partCount: parts.length },
    dims: [dimsVec.x, dimsVec.y, dimsVec.z],
    totalVolume,
    totalArea,
    hasMetaVolume,
    home,
    rotate(angle) {
      rotateStep(angle);
    },
    focusPart,
    setSettings(next) {
      const prev = settings;
      settings = cloneSettings(next);
      scene.background = new THREE.Color(settings.background);
      controls.zoomToCursor = settings.zoomCenter === 'mouse';
      if (prev.modelColor !== settings.modelColor || prev.effect !== settings.effect || prev.language !== settings.language) {
        updateMaterials();
      }
      if (prev.decimals !== settings.decimals || prev.unit !== settings.unit || prev.circleDisplay !== settings.circleDisplay) {
        renderMeasurements();
      }
      if (prev.bboxType !== settings.bboxType) {
        bboxType = settings.bboxType;
        if (bboxOn) rebuildBBoxHelper();
      }
    },
    setSelection(partId, focus) {
      selectedId = partId;
      updateMaterials();
      if (partId && focus) focusPart(partId);
    },
    setHidden(ids) {
      hiddenIds = new Set(ids);
      applyVisibility();
    },
    setCustomColors(colors) {
      customColors = { ...colors };
      updateMaterials();
    },
    setExploded(on, amount) {
      explodeOn = on;
      explodeAmount = amount;
      applyAllTransforms();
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
      // 测量 / 上色 / 局部放大需要独占左键，暂停轨道控制器；其余工具仍可旋转缩放。
      syncControlsEnabled();
      setCursor();
    },
    setMeasurements(list, pending) {
      currentMeasurements = list;
      currentPending = pending;
      renderMeasurements();
    },
    setAnnotations(list) {
      currentAnnotations = [...list];
      renderAnnotations();
    },
    resetDrag(partId) {
      return resetDragOffset(partId);
    },
    undoDrag() {
      return undoDragOffset();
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
      disposeObject(annotationGroup);
      grid.geometry.dispose();
      if (Array.isArray(grid.material)) grid.material.forEach((m) => m.dispose()); else grid.material.dispose();
      axesHelper.geometry.dispose();
      if (Array.isArray(axesHelper.material)) axesHelper.material.forEach((m) => m.dispose()); else axesHelper.material.dispose();
      renderer.dispose();
      if (renderer.domElement.parentElement === container) container.removeChild(renderer.domElement);
    },
  };

  // 初始状态：把外部可能已传入的设置细节（bbox 默认类型等）同步给控制器。
  bboxType = settings.bboxType;
  return controller;
}

/* ------------------------------------------------------------------ *
 *  React 组件
 * ------------------------------------------------------------------ */

/** 拖动二级工具条的三个小图标：两只零件方框 + 方向箭头（贴近参考截图，不额外引入图标）。 */
function DragBarIcon({ kind }: { kind: 'drag' | 'resetOne' | 'resetAll' }) {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="2.5" y="5" width="6" height="14" rx="1.4" />
      <rect x="15.5" y="5" width="6" height="14" rx="1.4" />
      {kind === 'drag' ? <path d="M9 12h6m-2.2-2.2L15 12l-2.2 2.2" /> : null}
      {kind === 'resetOne' ? <path d="M15 12H9m2.2-2.2L9 12l2.2 2.2" /> : null}
      {kind === 'resetAll' ? <path d="M15 9.6H9m2.2-2L9 9.6l2.2 2M9 14.4h6m-2.2-2L15 14.4l-2.2 2" /> : null}
    </svg>
  );
}

interface RectOverlay {
  x: number;
  y: number;
  w: number;
  h: number;
}

export default function AssemblyViewer({
  jobId,
  parts,
  sourceName,
  formatLabel,
  splitMode,
  appVersion,
  selectedPartId,
  onSelectPart,
  onStats,
  onUnavailable,
}: AssemblyViewerProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const controllerRef = useRef<AssemblyController | null>(null);
  const partsRef = useRef(parts);
  partsRef.current = parts;
  const onSelectRef = useRef(onSelectPart);
  onSelectRef.current = onSelectPart;
  const onStatsRef = useRef(onStats);
  onStatsRef.current = onStats;
  const onUnavailableRef = useRef(onUnavailable);
  onUnavailableRef.current = onUnavailable;

  const [settings, setSettings] = useViewerSettings(ASSEMBLY_SETTINGS_STORAGE_KEY);
  const settingsRef = useRef(settings);
  settingsRef.current = settings;

  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [errorMsg, setErrorMsg] = useState('');
  const [stats, setStats] = useState<AssemblyViewerStats | null>(null);
  const [totalVolume, setTotalVolume] = useState(0);
  const [totalArea, setTotalArea] = useState(0);

  // 工具状态
  const [autoRotate, setAutoRotate] = useState(false);
  const [panMode, setPanMode] = useState(false);
  const [measureOn, setMeasureOn] = useState(false);
  const [sectionOn, setSectionOn] = useState(false);
  const [sectionAxis, setSectionAxis] = useState<SectionAxis>('z');
  const [sectionOffset, setSectionOffset] = useState(0.5);
  const [bboxOn, setBBoxOn] = useState(false);
  const [explodeOn, setExplodeOn] = useState(false);
  const [explodeAmount, setExplodeAmount] = useState(0.5);
  const [treeOpen, setTreeOpen] = useState(false);
  const [dragOn, setDragOn] = useState(false);
  const [areaZoomOn, setAreaZoomOn] = useState(false);
  const [paintOn, setPaintOn] = useState(false);
  const [paintColor, setPaintColor] = useState(PAINT_COLORS[0]);
  const [livePosOn, setLivePosOn] = useState(false);
  const [axesOn, setAxesOn] = useState(false);
  const [effectOpen, setEffectOpen] = useState(false);
  // 批注：工具开启后点击模型放置编号标注；输入框内容作为下一个标注的说明文字。
  const [annotateOn, setAnnotateOn] = useState(false);
  const [annotations, setAnnotations] = useState<Annotation[]>([]);
  const [annoDraft, setAnnoDraft] = useState('');
  const annoDraftRef = useRef(annoDraft);
  annoDraftRef.current = annoDraft;
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [modal, setModal] = useState<'props' | 'info' | 'help' | null>(null);

  // 交互数据
  const [measurements, setMeasurements] = useState<Measurement[]>([]);
  const [pendingPoint, setPendingPoint] = useState<[number, number, number] | null>(null);
  const pendingRef = useRef<[number, number, number] | null>(null);
  pendingRef.current = pendingPoint;
  const measurementsRef = useRef(measurements);
  measurementsRef.current = measurements;
  const [hiddenIds, setHiddenIds] = useState<string[]>([]);
  const [customColors, setCustomColors] = useState<Record<string, string>>({});
  const [livePos, setLivePos] = useState<{ x: number; y: number; raw: [number, number, number] } | null>(null);
  const [rect, setRect] = useState<RectOverlay | null>(null);
  const [notice, setNotice] = useState('');
  // 拖动二级工具条状态：能否撤销 + 被拖动过的零件（单个复位按钮据此判断是否可用）。
  const [dragState, setDragState] = useState<DragUiState>({ canUndo: false, movedIds: [] });

  const t = useCallback((key: Exclude<StrKey, 'helpLines'>): string => STR[settings.language][key] as string, [settings.language]);

  const showNotice = useCallback((message: string) => {
    setNotice(message);
    window.setTimeout(() => setNotice((cur) => (cur === message ? '' : cur)), 2200);
  }, []);

  // 供场景加载回调读取的最新值（画布选中 / 上色颜色）。
  const selectedPartIdRef = useRef<string | null>(selectedPartId);
  selectedPartIdRef.current = selectedPartId;
  const paintColorRef = useRef(paintColor);
  paintColorRef.current = paintColor;

  /* ---------- 创建 / 销毁场景 ---------- */
  useEffect(() => {
    let disposed = false;
    let cleanup: (() => void) | null = null;
    controllerRef.current = null;
    setPhase('loading');
    setErrorMsg('');
    setMeasurements([]);
    setPendingPoint(null);
    setHiddenIds([]);
    setCustomColors({});
    setLivePos(null);
    setRect(null);
    setDragState({ canUndo: false, movedIds: [] });
    setAutoRotate(false);
    setPanMode(false);
    setSectionOn(false);
    setExplodeOn(false);
    setBBoxOn(false);
    setAxesOn(false);
    setPaintOn(false);
    setDragOn(false);
    setAreaZoomOn(false);
    setLivePosOn(false);
    setMeasureOn(false);
    setTreeOpen(false);
    setAnnotateOn(false);
    setAnnotations([]);
    setAnnoDraft('');

    (async () => {
      try {
        const buffer = await fetchSplitAssembly(jobId);
        if (disposed) return;
        const data = parseSplitAssembly(buffer);
        if (data.parts.length === 0) throw new Error('整体网格中没有可显示的零件');
        const container = stageRef.current;
        if (!container) return;

        const controller = createAssemblyScene(container, data, partsRef.current, settingsRef.current, {
          onSelect: (id) => onSelectRef.current(id),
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
          onPaintPart: (partId) => {
            setCustomColors((prev) => ({ ...prev, [partId]: paintColorRef.current }));
          },
          onAnnotatePoint: (point) => {
            // 说明文字取当前输入框内容（可为空，仅显示编号），放置后清空输入框。
            setAnnotations((prev) => [
              ...prev,
              {
                id: `a${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
                text: annoDraftRef.current.trim(),
                pos: point,
              },
            ]);
            setAnnoDraft('');
          },
          onLivePos: (pos) => setLivePos(pos),
          onRect: (r) => setRect(r),
          onDragState: (state) => setDragState(state),
        });
        if (disposed) {
          controller.dispose();
          return;
        }
        controllerRef.current = controller;
        const st = controller.stats;
        setStats(st);
        setTotalVolume(controller.totalVolume);
        setTotalArea(controller.totalArea);
        onStatsRef.current?.(st);
        // 初始化时同步外部选中态（不自动聚焦，避免打开就拉近）。
        if (selectedPartIdRef.current) controller.setSelection(selectedPartIdRef.current, false);
        setPhase('ready');
        cleanup = () => {
          controller.dispose();
          controllerRef.current = null;
        };
      } catch (error) {
        if (disposed) return;
        const message = error instanceof Error ? error.message : '无法加载装配体联动网格';
        setPhase('error');
        setErrorMsg(message);
        onUnavailableRef.current?.(message);
      }
    })();

    return () => {
      disposed = true;
      cleanup?.();
    };
    // 仅 jobId 变化时重建场景；其余状态通过下方同步 effect 驱动控制器。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jobId]);

  // 同步设置到控制器。
  useEffect(() => {
    controllerRef.current?.setSettings(settings);
  }, [settings]);

  // 同步选中态（来自列表点击或画布点击）。
  const lastFocusedRef = useRef<string | null>(null);
  useEffect(() => {
    const ctrl = controllerRef.current;
    if (!ctrl) return;
    // 点击画布选中（不是列表触发）时也聚焦一次；同一零件不重复飞行。
    const focus = selectedPartId !== null && lastFocusedRef.current !== selectedPartId;
    ctrl.setSelection(selectedPartId, focus);
    if (selectedPartId) lastFocusedRef.current = selectedPartId;
  }, [selectedPartId, phase]);

  // 父组件点击「查看整体装配体」把 selectedPartId 置空时，清空聚焦记录，下次点击同一零件仍可聚焦。
  useEffect(() => {
    if (selectedPartId === null) lastFocusedRef.current = null;
  }, [selectedPartId]);

  // 显示 / 隐藏。
  useEffect(() => {
    controllerRef.current?.setHidden(hiddenIds);
  }, [hiddenIds, phase]);

  // 自定义颜色。
  useEffect(() => {
    controllerRef.current?.setCustomColors(customColors);
  }, [customColors, phase]);

  // 爆炸 / 剖切 / 坐标轴 / 包围盒 / 自动旋转 / 平移。
  useEffect(() => {
    controllerRef.current?.setExploded(explodeOn, explodeAmount);
  }, [explodeOn, explodeAmount, phase]);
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
    controllerRef.current?.setPointerMode({
      measure: measureOn, paint: paintOn, areaZoom: areaZoomOn, drag: dragOn, livePos: livePosOn, annotate: annotateOn,
    });
  }, [measureOn, paintOn, areaZoomOn, dragOn, livePosOn, annotateOn, phase]);

  // 测量列表同步。
  useEffect(() => {
    controllerRef.current?.setMeasurements(measurements, pendingPoint);
  }, [measurements, pendingPoint, phase]);

  // 批注列表同步。
  useEffect(() => {
    controllerRef.current?.setAnnotations(annotations);
  }, [annotations, phase]);

  // 关闭 / 切换工具时的联动清理。
  const toggleExclusiveTool = (next: 'measure' | 'paint' | 'areaZoom' | 'drag' | 'annotate') => {
    setMeasureOn(next === 'measure' ? (v) => !v : false);
    setPaintOn(next === 'paint' ? (v) => !v : false);
    setAreaZoomOn(next === 'areaZoom' ? (v) => !v : false);
    setDragOn(next === 'drag' ? (v) => !v : false);
    setAnnotateOn(next === 'annotate' ? (v) => !v : false);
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
    const base = sourceName.replace(/\.[^.]+$/, '') || 'assembly';
    const stamp = new Date();
    const pad = (n: number) => String(n).padStart(2, '0');
    const fileName = `${base}_${stamp.getFullYear()}${pad(stamp.getMonth() + 1)}${pad(stamp.getDate())}_${pad(stamp.getHours())}${pad(stamp.getMinutes())}${pad(stamp.getSeconds())}.png`;
    ctrl.screenshot(fileName);
    showNotice(`${t('shot')} ✓ ${fileName}`);
  };

  /* ---------- 拖动二级工具条：撤销 / 单个复位 / 全部复位 ---------- */
  const selectedMoved = selectedPartId !== null && dragState.movedIds.includes(selectedPartId);
  const resetSelectedDrag = () => {
    if (!selectedPartId) return;
    if (controllerRef.current?.resetDrag(selectedPartId)) showNotice(`${t('dragResetOne')} ✓`);
  };
  const resetAllDrag = () => {
    if (controllerRef.current?.resetDrag()) showNotice(`${t('dragResetAll')} ✓`);
  };
  const undoDrag = () => {
    if (controllerRef.current?.undoDrag()) showNotice(`${t('dragUndo')} ✓`);
  };

  /* ---------- 批注二级工具条：撤销 / 清空 / 完成 ---------- */
  const undoAnnotation = () => setAnnotations((prev) => prev.slice(0, -1));
  const clearAnnotations = () => setAnnotations([]);

  /* ---------- 分享：复制当前页面链接 ---------- */
  const sharePage = () => {
    const href = window.location.href;
    if (navigator.clipboard?.writeText) {
      navigator.clipboard.writeText(href).then(() => showNotice(t('shareCopied'))).catch(() => showNotice(href));
    } else {
      showNotice(href);
    }
  };

  /** 尾部「分享」按钮（展开态排在设置之后，收起态保留在「更多」之前）。 */
  const shareButton = (
    <button type="button" className="av-tool" onClick={sharePage} title={t('share')}>
      <Share2 size={17} strokeWidth={1.7} />
      <span>{t('share')}</span>
    </button>
  );

  const exitAllModes = useCallback(() => {
    setMeasureOn(false);
    setPaintOn(false);
    setAreaZoomOn(false);
    setDragOn(false);
    setLivePosOn(false);
    setAnnotateOn(false);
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
        if (measureOn || paintOn || areaZoomOn || dragOn || livePosOn || panMode || annotateOn) {
          exitAllModes();
          return;
        }
        onSelectRef.current(null);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [modal, settingsOpen, effectOpen, measureOn, paintOn, areaZoomOn, dragOn, livePosOn, panMode, annotateOn, exitAllModes]);

  // 选中零件被隐藏时提示：仍保留选中，但画布不可见。
  const material = useMemo(
    () => MATERIALS.find((m) => m.key === settings.materialKey) || MATERIALS[0],
    [settings.materialKey],
  );

  const hiddenSet = useMemo(() => new Set(hiddenIds), [hiddenIds]);
  const togglePartVisible = (partId: string) => {
    setHiddenIds((prev) => (prev.includes(partId) ? prev.filter((id) => id !== partId) : [...prev, partId]));
  };
  const hideSelected = () => {
    if (selectedPartId) {
      setHiddenIds((prev) => (prev.includes(selectedPartId) ? prev : [...prev, selectedPartId]));
    } else if (hiddenIds.length > 0) {
      setHiddenIds([]);
    }
  };

  const clearMeasurements = () => {
    setMeasurements([]);
    setPendingPoint(null);
  };
  const clearColors = () => setCustomColors({});

  const resetSettings = () => setSettings(cloneSettings(DEFAULT_SETTINGS));

  const updateSetting = <K extends keyof ViewerSettings>(key: K, value: ViewerSettings[K]) => {
    setSettings((prev) => ({ ...prev, [key]: value }));
  };

  /* ---------- 工具栏定义（菜单精简规则由 ViewerToolbar 内部处理；顺序与分组对照参考截图） ---------- */
  const tools: ViewerTool[] = [
    { key: 'home', icon: Home, label: t('home'), primary: true, onClick: () => { controllerRef.current?.home(); } },
    { key: 'rotate', icon: RotateCw, label: t('rotate'), active: autoRotate, groupStart: true, primary: true, onClick: () => setAutoRotate((v) => !v) },
    {
      key: 'pan', icon: Move, label: t('pan'), active: panMode,
      onClick: () => { setPanMode((v) => !v); setMeasureOn(false); setPaintOn(false); setAreaZoomOn(false); setDragOn(false); setLivePosOn(false); setAnnotateOn(false); },
    },
    { key: 'measure', icon: Ruler, label: t('measure'), active: measureOn, groupStart: true, primary: true, onClick: () => toggleExclusiveTool('measure') },
    { key: 'props', icon: Info, label: t('props'), onClick: () => setModal('props') },
    { key: 'section', icon: Scissors, label: t('section'), active: sectionOn, onClick: () => setSectionOn((v) => !v) },
    { key: 'tree', icon: ListTree, label: t('tree'), active: treeOpen, primary: true, onClick: () => setTreeOpen((v) => !v) },
    { key: 'explode', icon: Sparkles, label: t('explode'), active: explodeOn, primary: true, badge: 'NEW', onClick: () => setExplodeOn((v) => !v) },
    { key: 'bbox', icon: Box, label: t('bbox'), active: bboxOn, onClick: () => setBBoxOn((v) => !v) },
    { key: 'drag', icon: MousePointer2, label: t('drag'), active: dragOn, compactHidden: true, onClick: () => toggleExclusiveTool('drag') },
    { key: 'areaZoom', icon: ZoomIn, label: t('areaZoom'), active: areaZoomOn, compactHidden: true, onClick: () => toggleExclusiveTool('areaZoom') },
    { key: 'paint', icon: Palette, label: t('paint'), active: paintOn, compactHidden: true, onClick: () => toggleExclusiveTool('paint') },
    { key: 'annotate', icon: MessageSquareText, label: t('annotate'), active: annotateOn, primary: true, badge: 'NEW', onClick: () => toggleExclusiveTool('annotate') },
    { key: 'livePos', icon: Crosshair, label: t('livePos'), active: livePosOn, compactHidden: true, onClick: () => { setLivePosOn((v) => !v); setLivePos(null); setMeasureOn(false); setPaintOn(false); setAreaZoomOn(false); setDragOn(false); setAnnotateOn(false); } },
    { key: 'axes', icon: Compass, label: t('axes'), active: axesOn, compactHidden: true, onClick: () => setAxesOn((v) => !v) },
    { key: 'info', icon: Layers, label: t('info'), compactHidden: true, onClick: () => setModal('info') },
    { key: 'effect', icon: Sparkles, label: t('effect'), active: effectOpen, compactHidden: true, onClick: () => setEffectOpen((v) => !v) },
    { key: 'hide', icon: hiddenIds.length > 0 ? EyeOff : Eye, label: t('hide'), onClick: hideSelected },
    { key: 'shot', icon: Camera, label: t('shot'), onClick: takeScreenshot },
    { key: 'fullscreen', icon: fullscreen ? Minimize2 : Maximize2, label: fullscreen ? t('exitFullscreen') : t('fullscreen'), onClick: toggleFullscreen },
  ];

  const hint = measureOn ? t('hintMeasure')
    : areaZoomOn ? t('hintAreaZoom')
      : paintOn ? t('hintPaint')
        : dragOn ? t('hintDrag')
          : annotateOn ? t('hintAnno')
            : sectionOn ? t('hintSection')
              : explodeOn ? t('hintExplode')
                : t('hintDefault');

  const formatDims = (dims?: [number, number, number]) => {
    if (!dims) return '—';
    const u = unitLabel(settings.unit);
    return `${formatLen(dims[0], settings)} × ${formatLen(dims[1], settings)} × ${formatLen(dims[2], settings)} ${u}`;
  };

  const splitModeLabel = splitMode === 'structure' ? t('modeStructure') : splitMode === 'components' ? t('modeComponents') : (splitMode || '—');

  /* ---------- 渲染 ---------- */
  return (
    <div className={`av-root ${fullscreen ? 'is-fullscreen' : ''}`} ref={rootRef}>
      <div className="av-stage" ref={stageRef} />

      {phase === 'loading' ? (
        <div className="av-overlay"><div className="spinner" /><span>{t('loading')}</span></div>
      ) : null}
      {phase === 'error' ? (
        <div className="av-overlay av-overlay--error">
          <Info size={22} />
          <strong>{settings.language === 'en' ? 'Assembly preview unavailable' : '装配体联动预览不可用'}</strong>
          <span>{errorMsg}</span>
        </div>
      ) : null}

      {/* 底部悬浮左右旋转按钮（模型加载完成后显示） */}
      {phase === 'ready' ? (
        <ViewerRotateDock onRotate={(angle) => controllerRef.current?.rotate(angle)} t={t} />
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

      {/* 顶部工具栏 +（拖动开启时的）拖动二级工具条 */}
      {phase === 'ready' ? (
        <ViewerToolbar
          tools={tools}
          menuMode={settings.menuMode}
          collapsed={collapsed}
          onCollapsedChange={setCollapsed}
          settingsOpen={settingsOpen}
          onToggleSettings={() => { setSettingsOpen((v) => !v); setEffectOpen(false); }}
          t={t}
          trailing={shareButton}
          subbar={dragOn ? (
            <div className="av-dragbar" role="toolbar" aria-label={t('drag')}>
              <button
                type="button"
                className="av-dragbar__undo"
                onClick={undoDrag}
                disabled={!dragState.canUndo}
                title={t('dragUndoHint')}
                aria-label={t('dragUndo')}
              >
                <Undo2 size={17} strokeWidth={1.9} />
              </button>
              <span className="av-dragbar__sep" aria-hidden="true" />
              <button
                type="button"
                className="av-dragbar__item is-active"
                aria-pressed="true"
                onClick={() => setDragOn(true)}
                title={t('hintDrag')}
              >
                <DragBarIcon kind="drag" />
                <span>{t('dragSingle')}</span>
              </button>
              <button
                type="button"
                className="av-dragbar__item"
                onClick={resetSelectedDrag}
                disabled={!selectedMoved}
                title={t('dragResetOneHint')}
              >
                <DragBarIcon kind="resetOne" />
                <span>{t('dragResetOne')}</span>
              </button>
              <button
                type="button"
                className="av-dragbar__item"
                onClick={resetAllDrag}
                disabled={dragState.movedIds.length === 0}
                title={t('dragResetAllHint')}
              >
                <DragBarIcon kind="resetAll" />
                <span>{t('dragResetAll')}</span>
              </button>
            </div>
          ) : annotateOn ? (
            <div className="av-dragbar" role="toolbar" aria-label={t('annotate')}>
              <input
                className="av-anno-input"
                value={annoDraft}
                maxLength={60}
                placeholder={t('annoPlaceholder')}
                onChange={(ev) => setAnnoDraft(ev.target.value)}
                aria-label={t('annotate')}
              />
              <span className="av-dragbar__sep" aria-hidden="true" />
              <button
                type="button"
                className="av-dragbar__item"
                onClick={undoAnnotation}
                disabled={annotations.length === 0}
                title={t('annoUndo')}
              >
                <Undo2 size={17} strokeWidth={1.9} />
                <span>{t('annoUndo')}</span>
              </button>
              <button
                type="button"
                className="av-dragbar__item"
                onClick={clearAnnotations}
                disabled={annotations.length === 0}
                title={t('annoClear')}
              >
                <Trash2 size={16} strokeWidth={1.9} />
                <span>{t('annoClear')}</span>
              </button>
              <button
                type="button"
                className="av-dragbar__item"
                onClick={() => setAnnotateOn(false)}
                title={t('annoDone')}
              >
                <Check size={16} strokeWidth={1.9} />
                <span>{t('annoDone')}</span>
              </button>
            </div>
          ) : undefined}
        />
      ) : null}

      {/* 工具参数面板：剖切 / 爆炸 */}
      {phase === 'ready' && (sectionOn || explodeOn) ? (
        <div className="av-float-panel av-float-panel--bottom">
          {sectionOn ? (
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
          ) : null}
          {explodeOn ? (
            <div className="av-slider-group">
              <button type="button" className="av-mini-btn" onClick={() => setExplodeOn(false)} title={t('explodeOff')}>
                <Sparkles size={13} /> {t('explodeAmount')}
              </button>
              <input
                type="range" min={0} max={1.5} step={0.01} value={explodeAmount}
                onChange={(ev) => setExplodeAmount(Number(ev.target.value))}
                aria-label={t('explodeAmount')}
              />
              <em>{Math.round(explodeAmount * 100)}%</em>
            </div>
          ) : null}
        </div>
      ) : null}

      {/* 上色调色板 */}
      {phase === 'ready' && paintOn ? (
        <div className="av-float-panel av-float-panel--bottom av-paint-bar">
          <span className="av-slider-label">{t('paint')}</span>
          <div className="av-swatches">
            {PAINT_COLORS.map((color) => (
              <button
                key={color}
                type="button"
                className={`av-swatch ${paintColor === color ? 'is-active' : ''}`}
                style={{ background: color }}
                onClick={() => setPaintColor(color)}
                aria-label={color}
              />
            ))}
          </div>
          <button type="button" className="av-mini-btn" onClick={clearColors}>
            <Trash2 size={13} /> {t('clearPaint')}
          </button>
        </div>
      ) : null}

      {/* 测量条 */}
      {phase === 'ready' && (measureOn || measurements.length > 0 || pendingPoint) ? (
        <div className="av-float-panel av-float-panel--bottom av-measure-bar">
          <button type="button" className={`av-mini-btn ${measureOn ? 'is-active' : ''}`} onClick={() => { setMeasureOn((v) => !v); setPendingPoint(null); }}>
            <Ruler size={13} /> {t('measure')}
          </button>
          <span className="av-slider-label">
            {measurements.length > 0 ? `${measurements.length} 组` : (pendingPoint ? (settings.language === 'en' ? 'Pick the second point' : '已选起点，请点击第二点') : '')}
          </span>
          <button type="button" className="av-mini-btn" onClick={clearMeasurements}>
            <Trash2 size={13} /> {t('clearMeasure')}
          </button>
        </div>
      ) : null}

      {/* 模型效果下拉 */}
      {settingsOpen ? null : effectOpen && phase === 'ready' ? (
        <div className="av-effect-pill" role="toolbar" aria-label={t('effect')}>
          <button
            type="button"
            className="av-dragbar__undo"
            onClick={() => updateSetting('effect', 'standard')}
            title={t('effectReset')}
            aria-label={t('effectReset')}
          >
            <Undo2 size={17} strokeWidth={1.9} />
          </button>
          <span className="av-dragbar__sep" aria-hidden="true" />
          {EFFECT_OPTIONS.map((opt) => (
            <button
              key={opt.key}
              type="button"
              className={`av-effect-item ${settings.effect === opt.key ? 'is-active' : ''}`}
              onClick={() => updateSetting('effect', opt.key)}
            >
              <span>{settings.language === 'en' ? opt.en : opt.zh}</span>
            </button>
          ))}
        </div>
      ) : null}

      {/* 结构树 */}
      {phase === 'ready' && treeOpen ? (
        <aside className="av-tree">
          <div className="av-panel-head">
            <strong><ListTree size={15} /> {t('treeTitle')}</strong>
            <button type="button" className="av-icon-btn" onClick={() => setTreeOpen(false)} aria-label={t('close')}><X size={14} /></button>
          </div>
          <div className="av-tree-actions">
            <button type="button" className="av-mini-btn" onClick={() => setHiddenIds([])}>{t('showAll')}</button>
            <button type="button" className="av-mini-btn" onClick={() => setHiddenIds(parts.map((p) => p.id))}>{t('hideAll')}</button>
          </div>
          <div className="av-tree-list">
            {parts.map((p) => {
              const visible = !hiddenSet.has(p.id);
              const active = selectedPartId === p.id;
              return (
                <div key={p.id} className={`av-tree-item ${active ? 'is-active' : ''} ${visible ? '' : 'is-hidden'}`}>
                  <button type="button" className="av-tree-eye" onClick={() => togglePartVisible(p.id)} aria-label={visible ? 'hide' : 'show'}>
                    {visible ? <Eye size={14} /> : <EyeOff size={14} />}
                  </button>
                  <button type="button" className="av-tree-main" onClick={() => onSelectPart(p.id)}>
                    <span className="av-tree-index">{p.index}</span>
                    <span className="av-tree-name">{p.name}</span>
                  </button>
                </div>
              );
            })}
          </div>
        </aside>
      ) : null}

      {/* 设置面板（共享组件：字段与参考截图一致，存储键沿用装配体页） */}
      {settingsOpen ? (
        <ViewerSettingsPanel
          settings={settings}
          onChange={updateSetting}
          onReset={resetSettings}
          onClose={() => setSettingsOpen(false)}
          onHelp={() => { setSettingsOpen(false); setModal('help'); }}
          appVersion={appVersion}
          t={t}
        />
      ) : null}

      {/* 底部提示条 */}
      {phase === 'ready' ? (
        <div className="av-hint">
          <span>{hint}</span>
          {stats ? <em>{stats.triangles.toLocaleString()} {settings.language === 'en' ? 'triangles' : '三角面'} · {stats.partCount} {t('partPrefix')}</em> : null}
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
                volumeMM3: totalVolume,
                areaMM2: totalArea,
                dims: stats?.dims,
                // 装配体画布里每个零件就是一个可选实体；纯三角网格场景没有线条对象，线条数记 0。
                solids: stats?.partCount ?? parts.length,
                vertices: stats?.vertices ?? 0,
                lines: 0,
                triangles: stats?.triangles ?? 0,
              }}
              t={t}
            />
          ) : null}
          {modal === 'info' ? (
            <>
              <dl className="av-kv">
                <dt>{t('infoDims')}</dt><dd>{formatDims(stats?.dims)}</dd>
                <dt>{t('infoParts')}</dt><dd>{stats?.partCount ?? parts.length}</dd>
                <dt>{t('infoVolume')}</dt><dd>{totalVolume > 0 ? formatVolume(totalVolume, settings.unit) : '—'}</dd>
                <dt>{t('infoArea')}</dt>
                <dd>{totalArea > 0 ? `${(totalArea / (settings.unit === 'inch' ? 645.16 : settings.unit === 'm' ? 1e6 : 1)).toFixed(2)} ${settings.unit === 'inch' ? 'in²' : settings.unit === 'm' ? 'm²' : 'mm²'}` : '—'}</dd>
                <dt>{t('infoMaterial')}</dt><dd>{settings.language === 'en' ? material.en : material.zh}</dd>
                <dt>{t('infoWeight')}</dt><dd>{totalVolume > 0 ? formatMass(totalVolume, material.density) : '—'}</dd>
                <dt>{t('propsFile')}</dt><dd>{sourceName}</dd>
              </dl>
              <p className="av-modal-note">{t('infoVolumeNote')}{totalVolume > 0 ? '' : `（${settings.language === 'en' ? 'no volume data' : '当前没有体积数据'}）`}</p>
            </>
          ) : null}
          {modal === 'help' ? (
            <ul className="av-help-list">
              {STR[settings.language].helpLines.map((line) => <li key={line}>{line}</li>)}
            </ul>
          ) : null}
        </ViewerModal>
      ) : null}

      {/* 底部工具状态角标：仅在隐藏了部分零件时提示 */}
      {phase === 'ready' && hiddenIds.length > 0 ? (
        <button type="button" className="av-hidden-pill" onClick={() => setHiddenIds([])}>
          <EyeOff size={13} /> {settings.language === 'en' ? `${hiddenIds.length} hidden · show all` : `已隐藏 ${hiddenIds.length} 个零件 · 全部显示`}
        </button>
      ) : null}
    </div>
  );
}

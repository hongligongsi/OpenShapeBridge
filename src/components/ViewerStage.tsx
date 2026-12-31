import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import * as THREE from 'three';
import { STLLoader } from 'three/examples/jsm/loaders/STLLoader.js';
import { OBJLoader } from 'three/examples/jsm/loaders/OBJLoader.js';
import { PLYLoader } from 'three/examples/jsm/loaders/PLYLoader.js';
import { GLTFLoader } from 'three/examples/jsm/loaders/GLTFLoader.js';
// Three.js 实际导出的类名是 ThreeMFLoader（并非 3MFLoader，后者不能作为 TS 标识符）。
import { ThreeMFLoader } from 'three/examples/jsm/loaders/3MFLoader.js';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
import {
  AlertTriangle, Eye, EyeOff, Hand, Home, Info, Layers, Loader2, Maximize2, Palette, Ruler,
  Scan, Share2, SquareDashed, X, ZoomIn,
} from 'lucide-react';
import { aciColor, parseDxf } from '../lib/dxf';
import type { DxfEntity } from '../lib/dxf';
import { formatBytes } from '../lib/format';
import type { FormatKey } from '../types';
import {
  BACKGROUND_SWATCHES, DEFAULT_SETTINGS, SHARED_STR, cloneSettings, disposeObject, formatLen,
  makeLabelSprite, unitLabel, useViewerSettings,
} from './viewer/viewerShared';
import type { ViewerSettings } from './viewer/viewerShared';
import { ViewerToolbar } from './viewer/ViewerToolbar';
import type { ViewerTool } from './viewer/ViewerToolbar';
import { ViewerRotateDock } from './viewer/ViewerRotateDock';
import { ViewerSettingsPanel } from './viewer/ViewerSettingsPanel';
import { ViewerModal } from './viewer/ViewerModal';

/** 查看器渲染源：浏览器原始字节、后端三角化 STL，或 DXF 文本。 */
export interface ViewerSource {
  name: string;
  formatKey: FormatKey;
  /** raw = 原始文件；stl-preview = 后端 STL 网格；dxf-preview = 后端 DXF 图纸；risk-mesh = 打印风险着色；cnc-mesh = CNC 问题位置着色（同为 OSBRISK1，色板不同）。 */
  sourceKind: 'raw' | 'stl-preview' | 'dxf-preview' | 'risk-mesh' | 'cnc-mesh';
  data: ArrayBuffer | string;
  /** 后端给出的解码引擎名称（仅预览格式有）。 */
  engine?: string;
  /** 后端给出的三角面数（仅 STL 预览有）。 */
  hintTriangles?: number;
}

export type ViewerMode = '3d' | '2d';

/** 画布工具当前激活的工具（null = 未激活任何工具，三维下左键旋转）。 */
type ViewerToolKey = 'pan' | 'measure' | 'zoom' | 'region';

/** 渲染完成的统计信息，交由查看器页面显示在信息栏。 */
export interface ViewerStats {
  mode: ViewerMode;
  triangles?: number;
  vertices?: number;
  dims?: [number, number, number];
  entities?: number;
  layers?: number;
  width?: number;
  height?: number;
  skipped?: Record<string, number>;
}

interface StageProps {
  source: ViewerSource;
  mode: ViewerMode;
  wireframe: boolean;
  autoRotate: boolean;
  /** 每次点击「适配视图」递增，用于触发相机 / 画布复位。 */
  fitSignal: number;
  onStats: (stats: ViewerStats) => void;
  /** 启用查看器页的浮动工具栏、设置面板与画布工具（仅 /viewer 页面使用）。 */
  withToolbar?: boolean;
  /** 应用版本号，显示在设置面板底部。 */
  appVersion?: string;
  /** 原始文件信息，供「基本信息」弹窗展示。 */
  fileMeta?: { size?: number; formatLabel?: string };
}

/** 查看器页启用浮动工具栏时，父组件下发给画布舞台的交互属性。 */
interface StageToolProps {
  tool?: ViewerToolKey | null;
  settings?: ViewerSettings;
  /** 是否显示测量标签与文字标注（隐藏标注工具）。 */
  annotationsVisible?: boolean;
  /** 是否显示包围盒 / 图纸范围框。 */
  showBBox?: boolean;
  /** 二维图纸中被隐藏的图层名。 */
  hiddenLayers?: Set<string>;
  /** 底部提示文案（由父组件按工具与语言生成）。 */
  hint?: string;
  /** 是否显示底部悬浮的左右旋转按钮（仅三维画布）。 */
  rotateDock?: boolean;
  /** 二维图纸解析出的图层列表（供图层面板展示）。 */
  onLayers?: (layers: { name: string; count: number }[]) => void;
  /** 画布内的临时提示（区域识别结果、未命中模型等）。 */
  onNotice?: (message: string) => void;
  /** 递增时清空全部测量（再次点击「测量」退出时触发）。 */
  clearMeasureSignal?: number;
}

type ThreeStageProps = Omit<StageProps, 'mode' | 'withToolbar' | 'appVersion' | 'fileMeta'> & StageToolProps;
type DxfStageProps = Pick<StageProps, 'source' | 'fitSignal' | 'onStats'> & StageToolProps;

/** 通用查看器的设置存储键，与装配体 / 打印风险的设置互不影响。 */
const VIEWER_SETTINGS_STORAGE_KEY = 'osb.viewer.settings.v1';

/** 工具栏强调色（与全局 --accent 一致，供 Three 场景直接使用数值）。 */
const ACCENT_HEX = 0x2f6bf0;
const ACCENT_CSS = '#2f6bf0';

/* ------------------------------------------------------------------ *
 *  查看器专属文案（与共享 SHARED_STR 合并后使用）
 * ------------------------------------------------------------------ */

const VIEWER_STR = {
  zh: {
    restore: '还原', zoom: '缩放', hideAnnotations: '隐藏标注', layers: '图层', region: '区域识别',
    share: '分享', shareCopied: '当前页面链接已复制到剪贴板',
    infoTitle: '基本信息', helpTitle: '操作帮助',
    file: '文件名称', format: '源格式', size: '文件大小', viewMode: '查看模式',
    mode3d: '三维模型', mode2d: '二维图纸', triangles: '三角面数', vertices: '顶点数',
    dims: '包围盒尺寸', entities: '图元数', layerCount: '图层数', range: '图纸范围',
    engine: '解码引擎', engineBrowser: '浏览器本地解析',
    skipped: '未渲染图元', mesh: '画布网格',
    mesh3d: 'Three.js 浏览器本地渲染', mesh2d: 'Canvas 2D 浏览器本地渲染',
    noLayers3d: '三维模型没有图层列表', layerTitle: '图层', layerAll: '全部显示', layerNone: '全部隐藏',
    noLayers: '当前图纸没有图层信息', showLayer: '显示图层', hideLayer: '隐藏图层',
    hint3dPan: '拖拽平移 · 右键旋转 · 滚轮缩放', hint3dRotate: '拖拽旋转 · 滚轮缩放 · 右键平移',
    hint2d: '拖拽平移 · 滚轮缩放',
    hintMeasure3d: '测量：依次点击模型上两点；Esc 退出测量',
    hintMeasure2d: '测量：依次点击图纸上两点；Esc 退出测量',
    hintZoom: '缩放：框选要放大的区域', hintRegion: '区域识别：框选要识别的区域',
    hintRegion2d: '区域识别：框选要识别的图纸区域',
    helpLines: [
      '左键拖拽平移、右键拖拽旋转（激活「平移」时左键平移、右键旋转；未激活工具时左键旋转、右键平移），滚轮缩放；缩放中心可在设置里切换为场景中心或鼠标位置。',
      '三维模型底部 ↺ / ↻ 悬浮按钮：点击向左 / 向右步进旋转 45°。',
      '还原：恢复初始视角 / 图纸适配视图。',
      '测量（M）：依次点击模型或图纸上两点显示距离（标签前缀按圆心距显示默认值 d / dmin / dmax，小数位 2–5 位可调）；再次点击「测量」或按 Esc 退出并清除本次测量。',
      '缩放 / 区域识别：框选矩形区域放大查看；区域识别统计选区内图元（二维）或顶点数与范围（三维）。',
      '隐藏标注：隐藏 / 显示测量标签与图纸中的文字标注。',
      '图层：二维图纸可按图层显示或隐藏（三维模型不适用）。',
      '包围盒：显示 / 隐藏模型包围盒（按设置 OBB / AABB）或图纸范围框。',
      '背景色：快速切换画布背景色；语言、单位、测量小数位、原点模式、模型颜色、模型效果、预设材料、菜单样式与默认包围盒在「设置」面板里。',
      '全屏：画布全屏显示，Esc 退出；分享：复制当前页面链接。',
      '收起：折叠为只保留常用工具的精简工具条，点击「更多 »」恢复全部工具。',
    ],
  },
  en: {
    restore: 'Reset view', zoom: 'Zoom', hideAnnotations: 'Hide labels', layers: 'Layers', region: 'Region inspect',
    share: 'Share', shareCopied: 'Page link copied to clipboard',
    infoTitle: 'Basic info', helpTitle: 'Help',
    file: 'File', format: 'Format', size: 'File size', viewMode: 'View mode',
    mode3d: '3D model', mode2d: '2D drawing', triangles: 'Triangles', vertices: 'Vertices',
    dims: 'Bounding box', entities: 'Entities', layerCount: 'Layers', range: 'Drawing extent',
    engine: 'Decoder', engineBrowser: 'Browser (local)',
    skipped: 'Skipped entities', mesh: 'Canvas mesh',
    mesh3d: 'Three.js (local)', mesh2d: 'Canvas 2D (local)',
    noLayers3d: '3D models have no layer list', layerTitle: 'Layers', layerAll: 'Show all', layerNone: 'Hide all',
    noLayers: 'No layer information in this drawing', showLayer: 'Show layer', hideLayer: 'Hide layer',
    hint3dPan: 'Drag to pan · right-drag to rotate · wheel to zoom', hint3dRotate: 'Drag to rotate · wheel to zoom · right-drag to pan',
    hint2d: 'Drag to pan · wheel to zoom',
    hintMeasure3d: 'Measure: click two points on the model; Esc exits',
    hintMeasure2d: 'Measure: click two points on the drawing; Esc exits',
    hintZoom: 'Zoom: drag a rectangle to zoom into', hintRegion: 'Region inspect: drag a rectangle on the canvas',
    hintRegion2d: 'Region inspect: drag a rectangle on the drawing',
    helpLines: [
      'Left-drag pans and right-drag rotates (with Pan active: left-drag pans, right-drag rotates; with no tool: left-drag rotates, right-drag pans); wheel zooms. The zoom anchor can be set to scene centre or mouse pointer in Settings.',
      'For 3D models, the ↺ / ↻ dock at the bottom rotates the view 45° per click (left / right).',
      'Reset view: restore the initial camera / fit the drawing.',
      'Measure (M): click two points on the model or drawing to see the distance (prefix follows d / dmin / dmax, 2–5 decimals); click Measure again or press Esc to exit and clear this measurement.',
      'Zoom / Region inspect: drag a rectangle to zoom into it; Region inspect reports the entities (2D) or vertices and extent (3D) inside the selection.',
      'Hide labels: hide / show measurement labels and drawing text annotations.',
      'Layers: show or hide 2D drawing layers (not applicable to 3D models).',
      'Bounding box: show / hide the model bounding box (OBB / AABB from Settings) or the drawing extents.',
      'Background: quickly change the canvas background; language, unit, decimals, origin mode, model colour, effect, material preset, toolbar style and default bounding box live in Settings.',
      'Fullscreen: show the canvas fullscreen, Esc exits; Share: copy the current page link.',
      'Collapse: fold the toolbar into a compact bar with the key tools; click More » to show all tools.',
    ],
  },
} as const;

/* ------------------------------------------------------------------ *
 *  小工具
 * ------------------------------------------------------------------ */

/** 判断十六进制颜色是否为深色（用于二维画布网格 / 默认图元配色）。 */
function isDarkHex(hex: string): boolean {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim());
  if (!m) return false;
  const n = parseInt(m[1], 16);
  const r = (n >> 16) & 255;
  const g = (n >> 8) & 255;
  const b = n & 255;
  return 0.299 * r + 0.587 * g + 0.114 * b < 110;
}

interface Box2D {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

/** 估算单个 DXF 图元的世界坐标包围盒（用于区域识别与框选缩放）。 */
function entityWorldBox(e: DxfEntity): Box2D | null {
  const box = (xs: number[], ys: number[]): Box2D => ({
    minX: Math.min(...xs), maxX: Math.max(...xs), minY: Math.min(...ys), maxY: Math.max(...ys),
  });
  switch (e.type) {
    case 'LINE':
      return box([e.x1, e.x2], [e.y1, e.y2]);
    case 'POLYLINE':
      if (e.points.length === 0) return null;
      return box(e.points.map((p) => p[0]), e.points.map((p) => p[1]));
    case 'CIRCLE':
    case 'ARC':
      return { minX: e.cx - e.r, maxX: e.cx + e.r, minY: e.cy - e.r, maxY: e.cy + e.r };
    case 'ELLIPSE': {
      const rx = Math.abs(e.majorX) + Math.abs(e.majorY * e.ratio);
      const ry = Math.abs(e.majorY) + Math.abs(e.majorX * e.ratio);
      return { minX: e.cx - rx, maxX: e.cx + rx, minY: e.cy - ry, maxY: e.cy + ry };
    }
    case 'TEXT': {
      const w = e.height * Math.max(e.text.length, 1) * 0.6;
      return { minX: e.x, maxX: e.x + w, minY: e.y, maxY: e.y + e.height };
    }
    case 'POINT':
      return { minX: e.x, maxX: e.x, minY: e.y, maxY: e.y };
    default:
      return null;
  }
}

/** 在 Canvas 2D 上绘制圆角深色底白字的测量标签（与三维 Sprite 标签风格一致）。 */
function drawCanvasLabel(ctx: CanvasRenderingContext2D, text: string, cx: number, cy: number): void {
  ctx.save();
  ctx.font = '600 11px -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif';
  const padX = 8;
  const h = 20;
  const w = Math.ceil(ctx.measureText(text).width) + padX * 2;
  const x = cx - w / 2;
  const y = cy - h / 2;
  const r = 7;
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.arcTo(x + w, y, x + w, y + h, r);
  ctx.arcTo(x + w, y + h, x, y + h, r);
  ctx.arcTo(x, y + h, x, y, r);
  ctx.arcTo(x, y, x + w, y, r);
  ctx.closePath();
  ctx.fillStyle = 'rgba(15, 23, 42, 0.86)';
  ctx.fill();
  ctx.fillStyle = '#ffffff';
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  ctx.fillText(text, cx, cy + 1);
  ctx.restore();
}

/* ------------------------------------------------------------------ *
 *  三维 / 二维解析
 * ------------------------------------------------------------------ */

/** 把 ViewerSource 解析成 Three.js 可渲染的对象；不支持或语法错误时抛出中文错误。 */
async function parseThreeSource(
  source: ViewerSource,
  defaultColor: number,
): Promise<{ object: THREE.Object3D; triangles: number; vertices: number }> {
  const buffer = typeof source.data === 'string' ? new TextEncoder().encode(source.data).buffer : source.data;
  /** 标记「由查看器补的默认材质」，让模型颜色 / 模型效果设置只作用于这些材质。 */
  const markDefault = (mat: THREE.Material) => {
    (mat.userData as Record<string, unknown>).osbDefault = true;
    return mat;
  };
  // 着色网格（打印风险 / CNC 制造分析共用 OSBRISK1 格式）：
  // 8B 魔数 + uint32 面数 + float32 坐标(面数×9) + uint8 等级(0/1/2)。
  if (source.sourceKind === 'risk-mesh' || source.sourceKind === 'cnc-mesh') {
    if (buffer.byteLength < 12) throw new Error('着色网格数据不完整');
    const magic = new TextDecoder().decode(new Uint8Array(buffer, 0, 8));
    if (magic !== 'OSBRISK1') throw new Error('着色网格格式无效');
    const view = new DataView(buffer);
    const count = view.getUint32(8, true);
    const levelOffset = 12 + count * 36;
    if (count <= 0) throw new Error('模型中没有可显示的三角面');
    if (buffer.byteLength < levelOffset + count) throw new Error('着色网格数据不完整');
    const positions = new Float32Array(buffer, 12, count * 9);
    const levels = new Uint8Array(buffer, levelOffset, count);
    const colors = new Float32Array(count * 9);
    // 打印风险：低风险绿、中风险橙、高风险红；
    // CNC 制造分析：正常金属灰蓝、中风险橙、高风险红（与界面图例一致）。
    const palette: [number, number, number][] = source.sourceKind === 'cnc-mesh'
      ? [
          [0.55, 0.63, 0.72],
          [0.96, 0.62, 0.18],
          [0.9, 0.24, 0.28],
        ]
      : [
          [0.16, 0.74, 0.55],
          [0.96, 0.66, 0.22],
          [0.9, 0.28, 0.3],
        ];
    for (let i = 0; i < count; i++) {
      const c = palette[levels[i]] || palette[1];
      for (let k = 0; k < 3; k++) {
        const idx = (i * 3 + k) * 3;
        colors[idx] = c[0];
        colors[idx + 1] = c[1];
        colors[idx + 2] = c[2];
      }
    }
    const geometry = new THREE.BufferGeometry();
    geometry.setAttribute('position', new THREE.BufferAttribute(new Float32Array(positions), 3));
    geometry.setAttribute('color', new THREE.BufferAttribute(colors, 3));
    geometry.computeVertexNormals();
    const material = new THREE.MeshStandardMaterial({ vertexColors: true, roughness: 0.55, metalness: 0.08 });
    return { object: new THREE.Mesh(geometry, material), triangles: count, vertices: count * 3 };
  }
  // 后端生成的预览与 STL 原始文件统一交给 STLLoader（它同时支持二进制与 ASCII）。
  if (source.sourceKind === 'stl-preview' || source.formatKey === 'STL') {
    const geometry = new STLLoader().parse(buffer);
    const count = geometry.getAttribute('position')?.count || 0;
    if (count === 0) throw new Error('模型中没有可显示的三角面');
    const material = markDefault(new THREE.MeshStandardMaterial({ color: defaultColor, roughness: 0.4, metalness: 0.28 }));
    return { object: new THREE.Mesh(geometry, material), triangles: Math.floor(count / 3), vertices: count };
  }
  switch (source.formatKey) {
    case 'OBJ': {
      const text = new TextDecoder('utf-8', { fatal: false }).decode(buffer);
      const group = new OBJLoader().parse(text);
      if (!group.children.length) throw new Error('OBJ 文件中没有可显示的网格');
      return { object: group, ...countObject(group) };
    }
    case 'PLY': {
      const geometry = new PLYLoader().parse(buffer);
      const count = geometry.getAttribute('position')?.count || 0;
      if (count === 0) throw new Error('PLY 文件中没有顶点数据');
      const material = new THREE.PointsMaterial({ color: 0x3a6bd6, size: 0.06, sizeAttenuation: true });
      // 有面索引时按网格渲染，纯点云按 Points 渲染。
      const object = geometry.index || geometry.getAttribute('normal')
        ? new THREE.Mesh(geometry, markDefault(new THREE.MeshStandardMaterial({ color: defaultColor, roughness: 0.42, metalness: 0.25 })))
        : new THREE.Points(geometry, material);
      return { object, ...countObject(object) };
    }
    case 'GLB':
    case 'GLTF': {
      // GLTFLoader 在 parse 时会解析内嵌 buffer / 贴图；外链资源会走同源请求（CSP 禁止外部主机）。
      const gltf = await new GLTFLoader().parseAsync(buffer, '');
      if (!gltf.scene.children.length) throw new Error('glTF 场景中没有可显示的节点');
      return { object: gltf.scene, ...countObject(gltf.scene) };
    }
    case '3MF': {
      const group = new ThreeMFLoader().parse(buffer);
      if (!group.children.length) throw new Error('3MF 文件中没有可显示的对象');
      return { object: group, ...countObject(group) };
    }
    default:
      throw new Error(`浏览器无法直接解析 .${source.formatKey.toLowerCase()} 原始文件，请使用本机预览通道`);
  }
}

/** 遍历场景统计三角面数与顶点数（同时兼容 Mesh / Line / Points）。 */
function countObject(root: THREE.Object3D): { triangles: number; vertices: number } {
  let triangles = 0;
  let vertices = 0;
  root.traverse((node) => {
    const anyNode = node as THREE.Mesh;
    const geom = anyNode.geometry as THREE.BufferGeometry | undefined;
    if (!geom) return;
    const pos = geom.getAttribute('position');
    if (pos) vertices += pos.count;
    if (geom.index) triangles += Math.floor(geom.index.count / 3);
    else if (pos) triangles += Math.floor(pos.count / 3);
  });
  return { triangles, vertices };
}

/** 给场景里所有网格材质切换线框显示；保留原材质的其他视觉属性。 */
function setWireframe(root: THREE.Object3D, enabled: boolean): void {
  root.traverse((node) => {
    const mesh = node as THREE.Mesh;
    if (!mesh.isMesh || !mesh.material) return;
    const mats = Array.isArray(mesh.material) ? mesh.material : [mesh.material];
    mats.forEach((m) => {
      if ('wireframe' in m) (m as THREE.MeshStandardMaterial).wireframe = enabled;
    });
  });
}

/** 释放一个 Sprite 及其贴图。 */
function disposeSprite(sprite: THREE.Sprite): void {
  const mat = sprite.material as THREE.SpriteMaterial;
  mat.map?.dispose();
  mat.dispose();
}

/* ------------------------------------------------------------------ *
 *  三维渲染舞台
 * ------------------------------------------------------------------ */

/**
 * 三维渲染舞台：使用 Three.js 在本地解析并渲染模型。
 * 支持看器页下发的平移 / 测量 / 框选缩放 / 区域识别 / 包围盒 / 背景色 / 模型颜色与效果。
 */
function ThreeStage({
  source, wireframe, autoRotate, fitSignal, onStats,
  tool, settings, annotationsVisible, showBBox, hint, onNotice, clearMeasureSignal, rotateDock,
}: ThreeStageProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [message, setMessage] = useState('');
  const [rect, setRect] = useState<{ x: number; y: number; w: number; h: number } | null>(null);

  // 场景对象放在 ref 里，供工具栏按钮直接操作而不触发重解析。
  const sceneRef = useRef<THREE.Scene | null>(null);
  const cameraRef = useRef<THREE.PerspectiveCamera | null>(null);
  const controlsRef = useRef<OrbitControls | null>(null);
  const modelRef = useRef<THREE.Group | null>(null);
  const radiusRef = useRef(1);
  const fitRef = useRef<() => void>(() => {});
  /** 左右旋转：相机绕目标点竖直轴步进（初始化闭包内实现，source 重建时刷新）。 */
  const rotateStageRef = useRef<(angle: number) => void>(() => {});

  /* —— 画布工具相关 —— */
  const pendingRef = useRef<{ point: THREE.Vector3; dot: THREE.Mesh } | null>(null);
  const measurementsRef = useRef<{ a: THREE.Vector3; b: THREE.Vector3; line: THREE.Line; sprite: THREE.Sprite }[]>([]);
  const measureGroupRef = useRef<THREE.Group | null>(null);
  const bboxHelperRef = useRef<THREE.Object3D | null>(null);
  const defaultMatsRef = useRef<THREE.MeshStandardMaterial[]>([]);
  const boxSizeRef = useRef<THREE.Vector3 | null>(null);

  // 供初始化闭包 / 事件回调读取的最新 props。
  const settingsRef = useRef(settings);
  settingsRef.current = settings;
  const toolRef = useRef(tool);
  toolRef.current = tool;
  const annotationsRef = useRef(annotationsVisible);
  annotationsRef.current = annotationsVisible;
  const showBBoxRef = useRef(showBBox);
  showBBoxRef.current = showBBox;
  const wireframeRef = useRef(wireframe);
  wireframeRef.current = wireframe;
  const onNoticeRef = useRef(onNotice);
  onNoticeRef.current = onNotice;

  // 初始化闭包安装的回调（source 重建时刷新）。
  const applyAppearanceRef = useRef<() => void>(() => {});
  const applyToolControlsRef = useRef<() => void>(() => {});
  const rebuildBBoxRef = useRef<() => void>(() => {});
  const applyAnnotationsRef = useRef<() => void>(() => {});
  const rebuildLabelsRef = useRef<() => void>(() => {});
  const clearMeasureRef = useRef<() => void>(() => {});
  const clearPendingRef = useRef<() => void>(() => {});

  useEffect(() => {
    let disposed = false;
    let cleanup: () => void = () => {};
    setPhase('loading');
    setMessage('');
    measurementReset();

    (async () => {
      try {
        const s0 = settingsRef.current;
        const parsed = await parseThreeSource(source, new THREE.Color(s0?.modelColor ?? '#d9e0ea').getHex());
        if (disposed) return;
        const container = containerRef.current;
        if (!container) return;

        parsed.object.updateMatrixWorld(true);
        parsed.object.traverse((node) => {
          const m = node as THREE.Mesh;
          if (m.isMesh && m.geometry && !m.geometry.getAttribute('normal')) m.geometry.computeVertexNormals();
          // GLB / 3MF 自带材质，STL / OBJ（无 mtl）则给一个柔和的默认金属材质。
          if (m.isMesh && (!m.material || (Array.isArray(m.material) && m.material.length === 0))) {
            const mat = new THREE.MeshStandardMaterial({ color: s0?.modelColor ?? '#d9e0ea', roughness: 0.4, metalness: 0.28 });
            (mat.userData as Record<string, unknown>).osbDefault = true;
            m.material = mat;
          }
        });

        // 收集由查看器补的默认材质：模型颜色 / 模型效果只改这些，不动 GLB 自带的贴图材质。
        const defaults: THREE.MeshStandardMaterial[] = [];
        parsed.object.traverse((node) => {
          const m = node as THREE.Mesh;
          if (!m.isMesh || !m.material) return;
          const mats = Array.isArray(m.material) ? m.material : [m.material];
          mats.forEach((mat) => {
            if ((mat.userData as Record<string, unknown>).osbDefault) defaults.push(mat as THREE.MeshStandardMaterial);
          });
        });
        defaultMatsRef.current = defaults;

        // 包围盒取模型整体尺寸，再把模型居中到原点，旋转缩放都围绕中心进行。
        const rawBox = new THREE.Box3().setFromObject(parsed.object);
        if (rawBox.isEmpty()) throw new Error('无法计算模型包围盒');
        const dims: [number, number, number] = [
          rawBox.max.x - rawBox.min.x, rawBox.max.y - rawBox.min.y, rawBox.max.z - rawBox.min.z,
        ];
        boxSizeRef.current = rawBox.getSize(new THREE.Vector3());
        const center = rawBox.getCenter(new THREE.Vector3());
        const model = new THREE.Group();
        parsed.object.position.sub(center);
        model.add(parsed.object);
        // 多数 CAD / STL 以 Z 轴向上，转到 Three.js 的 Y-up 更符合直觉。
        if (source.formatKey !== 'GLB' && source.formatKey !== 'GLTF') model.rotation.x = -Math.PI / 2;

        // 线框轮廓只在面数适中时绘制：EdgesGeometry 对大模型很慢，且面多了也看不清。
        const showEdges = parsed.triangles > 0 && parsed.triangles <= 120_000;
        const edgeGeoms: THREE.EdgesGeometry[] = [];
        const edgeMats: THREE.LineBasicMaterial[] = [];
        if (showEdges) {
          parsed.object.traverse((node) => {
            const m = node as THREE.Mesh;
            if (!m.isMesh || !m.geometry) return;
            const eg = new THREE.EdgesGeometry(m.geometry, 26);
            const em = new THREE.LineBasicMaterial({ color: 0x475569, transparent: true, opacity: 0.22 });
            edgeGeoms.push(eg);
            edgeMats.push(em);
            const lines = new THREE.LineSegments(eg, em);
            lines.position.copy(m.position);
            lines.rotation.copy(m.rotation);
            lines.scale.copy(m.scale);
            m.parent?.add(lines);
          });
        }

        model.updateMatrixWorld(true);
        const box = new THREE.Box3().setFromObject(model);
        const sphere = box.getBoundingSphere(new THREE.Sphere());
        const radius = Math.max(sphere.radius, 0.5);
        radiusRef.current = radius;
        onStats({
          mode: '3d',
          triangles: source.hintTriangles || parsed.triangles,
          vertices: parsed.vertices,
          dims,
        });

        const width = Math.max(container.clientWidth, 320);
        const height = Math.max(container.clientHeight, 320);
        const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'high-performance' });
        renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
        renderer.setSize(width, height);
        renderer.outputColorSpace = THREE.SRGBColorSpace;
        renderer.toneMapping = THREE.ACESFilmicToneMapping;
        renderer.toneMappingExposure = 1.04;
        renderer.domElement.setAttribute('aria-label', `${source.name} 的三维预览`);
        container.appendChild(renderer.domElement);

        const scene = new THREE.Scene();
        if (s0) scene.background = new THREE.Color(s0.background);
        scene.add(new THREE.HemisphereLight(0xffffff, 0xaeb8c8, 1.15));
        const key = new THREE.DirectionalLight(0xffffff, 2.35);
        key.position.set(6, 10, 7);
        scene.add(key);
        const fill = new THREE.DirectionalLight(0xbdd4ff, 1.05);
        fill.position.set(-8, 4, -5);
        scene.add(fill);
        const rim = new THREE.DirectionalLight(0xffefd8, 0.55);
        rim.position.set(1, -6, -6);
        scene.add(rim);
        scene.add(model);

        const grid = new THREE.GridHelper(radius * 5.2, 22, 0xb9c4d4, 0xdde3eb);
        const gridMat = grid.material as THREE.Material;
        gridMat.transparent = true;
        gridMat.opacity = 0.55;
        grid.position.y = box.min.y - radius * 0.015;
        scene.add(grid);

        const camera = new THREE.PerspectiveCamera(34, width / height, radius / 100, radius * 60);
        const controls = new OrbitControls(camera, renderer.domElement);
        controls.target.set(0, -radius * 0.04, 0);
        controls.enableDamping = true;
        controls.dampingFactor = 0.08;
        controls.minDistance = radius * 0.6;
        controls.maxDistance = radius * 8;
        controls.autoRotate = autoRotate;
        controls.autoRotateSpeed = 1.1;
        controls.addEventListener('start', () => { controls.autoRotate = false; });
        setWireframe(model, wireframe);

        const fit = () => {
          camera.position.set(radius * 1.75, radius * 1.35, radius * 2.05);
          controls.target.set(0, -radius * 0.04, 0);
          controls.update();
        };

        /** 左右旋转：相机位置绕目标点的竖直轴（世界 Y 轴）步进；视觉上即模型左右转动。 */
        const rotateStage = (angle: number) => {
          const offset = camera.position.clone().sub(controls.target);
          offset.applyAxisAngle(new THREE.Vector3(0, 1, 0), angle);
          camera.position.copy(controls.target).add(offset);
          controls.update();
        };

        /* —— 画布工具：测量 / 平移 / 框选缩放 / 区域识别 / 包围盒 —— */

        const measureGroup = new THREE.Group();
        measureGroupRef.current = measureGroup;
        scene.add(measureGroup);

        const currentSettings = () => settingsRef.current ?? DEFAULT_SETTINGS;
        const notify = (msg: string) => onNoticeRef.current?.(msg);
        const isEnglish = () => settingsRef.current?.language === 'en';

        const makeLabel = (distance: number) => {
          const s = currentSettings();
          const text = `${s.circleDisplay} = ${formatLen(distance, s)} ${unitLabel(s.unit)}`;
          return makeLabelSprite(text, radius * 0.12);
        };

        const makeDot = (point: THREE.Vector3) => {
          const geo = new THREE.SphereGeometry(Math.max(radius * 0.012, 0.01), 12, 12);
          const mat = new THREE.MeshBasicMaterial({ color: ACCENT_HEX, depthTest: false });
          const dot = new THREE.Mesh(geo, mat);
          dot.position.copy(point);
          dot.renderOrder = 998;
          return dot;
        };

        const clearPending = () => {
          const p = pendingRef.current;
          if (!p) return;
          measureGroup.remove(p.dot);
          p.dot.geometry.dispose();
          (p.dot.material as THREE.Material).dispose();
          pendingRef.current = null;
        };

        const clearMeasurements = () => {
          clearPending();
          for (const m of measurementsRef.current) {
            measureGroup.remove(m.sprite);
            disposeSprite(m.sprite);
            measureGroup.remove(m.line);
            m.line.geometry.dispose();
            (m.line.material as THREE.Material).dispose();
          }
          measurementsRef.current = [];
        };

        const applyAnnotations = () => {
          const show = annotationsRef.current !== false;
          for (const m of measurementsRef.current) m.sprite.visible = show;
        };

        const rebuildLabels = () => {
          for (const m of measurementsRef.current) {
            const mid = m.a.clone().add(m.b).multiplyScalar(0.5);
            measureGroup.remove(m.sprite);
            disposeSprite(m.sprite);
            const sprite = makeLabel(m.a.distanceTo(m.b));
            sprite.position.copy(mid);
            sprite.visible = annotationsRef.current !== false;
            measureGroup.add(sprite);
            m.sprite = sprite;
          }
        };

        const onMeasureClick = (point: THREE.Vector3) => {
          const pending = pendingRef.current;
          if (!pending) {
            const dot = makeDot(point);
            measureGroup.add(dot);
            pendingRef.current = { point: point.clone(), dot };
            return;
          }
          measureGroup.remove(pending.dot);
          pending.dot.geometry.dispose();
          (pending.dot.material as THREE.Material).dispose();
          const a = pending.point;
          const b = point.clone();
          pendingRef.current = null;
          if (a.distanceTo(b) < 1e-6) return;
          const lineGeo = new THREE.BufferGeometry().setFromPoints([a, b]);
          const lineMat = new THREE.LineBasicMaterial({ color: ACCENT_HEX, depthTest: false, transparent: true, opacity: 0.95 });
          const line = new THREE.Line(lineGeo, lineMat);
          line.renderOrder = 997;
          measureGroup.add(line);
          const sprite = makeLabel(a.distanceTo(b));
          sprite.position.copy(a.clone().add(b).multiplyScalar(0.5));
          sprite.visible = annotationsRef.current !== false;
          measureGroup.add(sprite);
          measurementsRef.current.push({ a, b, line, sprite });
        };

        const applyToolControls = () => {
          const t = toolRef.current ?? null;
          const capture = t === 'measure' || t === 'zoom' || t === 'region';
          if (t === 'pan') {
            controls.mouseButtons.LEFT = THREE.MOUSE.PAN;
            controls.mouseButtons.RIGHT = THREE.MOUSE.ROTATE;
          } else if (capture) {
            controls.mouseButtons.LEFT = null as unknown as THREE.MOUSE;
            controls.mouseButtons.RIGHT = null as unknown as THREE.MOUSE;
          } else {
            controls.mouseButtons.LEFT = THREE.MOUSE.ROTATE;
            controls.mouseButtons.RIGHT = THREE.MOUSE.PAN;
          }
          controls.mouseButtons.MIDDLE = THREE.MOUSE.DOLLY;
          controls.zoomToCursor = settingsRef.current?.zoomCenter === 'mouse';
          renderer.domElement.style.cursor = t === 'pan' ? 'grab' : capture ? 'crosshair' : '';
        };

        /** 轮廓线叠加：对模型内每个网格生成特征边线框（折角 ≥25°），只在 effect === 'outline' 时挂载。 */
        const outlineEdgesRef = { current: null as THREE.Group | null };
        const setOutlineEdges = (on: boolean) => {
          const model = modelRef.current;
          if (!model) return;
          // 模型重建后旧引用可能已脱离场景树，视为失效。
          if (outlineEdgesRef.current && outlineEdgesRef.current.parent !== model) {
            outlineEdgesRef.current = null;
          }
          if (on && !outlineEdgesRef.current) {
            const group = new THREE.Group();
            group.name = 'osbOutlineEdges';
            const edgeMat = new THREE.LineBasicMaterial({ color: 0x1f2937, transparent: true, opacity: 0.85 });
            model.traverse((child) => {
              const mesh = child as THREE.Mesh;
              if (!mesh.isMesh || !mesh.geometry) return;
              const lines = new THREE.LineSegments(new THREE.EdgesGeometry(mesh.geometry, 25), edgeMat);
              group.add(lines);
            });
            model.add(group);
            outlineEdgesRef.current = group;
          } else if (!on && outlineEdgesRef.current) {
            const group = outlineEdgesRef.current;
            group.removeFromParent();
            group.traverse((child) => {
              const lines = child as THREE.LineSegments;
              if (lines.geometry) lines.geometry.dispose();
            });
            group.children[0] && ((group.children[0] as THREE.LineSegments).material as THREE.Material)?.dispose();
            outlineEdgesRef.current = null;
          }
        };

        const applyAppearance = () => {
          const s = settingsRef.current;
          if (!s) return;
          const color = new THREE.Color(s.modelColor);
          // outline（轮廓线）：特征边叠加线框；flat（无阴影）：自发光替代光照渐变。
          setOutlineEdges(s.effect === 'outline');
          for (const mat of defaultMatsRef.current) {
            mat.color.copy(color);
            mat.wireframe = wireframeRef.current || s.effect === 'wire';
            mat.transparent = s.effect === 'glass';
            mat.opacity = s.effect === 'glass' ? 0.45 : 1;
            mat.depthWrite = s.effect !== 'glass';
            if (s.effect === 'metal') { mat.metalness = 0.85; mat.roughness = 0.22; }
            else if (s.effect === 'plastic') { mat.metalness = 0.05; mat.roughness = 0.35; }
            else if (s.effect === 'matte') { mat.metalness = 0.03; mat.roughness = 0.9; }
            else if (s.effect === 'glass') { mat.metalness = 0.1; mat.roughness = 0.12; }
            else { mat.metalness = 0.28; mat.roughness = 0.4; }
            if (s.effect === 'flat') {
              // 无阴影：本体色转黑 + 自发光 = 模型色，得到不受光照渐变影响的均匀纯色。
              mat.color.set('#0b0f19');
              mat.emissive.copy(color);
              mat.emissiveIntensity = 1;
            } else if (mat.emissiveIntensity !== 0) {
              mat.emissive.setHex(0x000000);
              mat.emissiveIntensity = 0;
            }
            mat.needsUpdate = true;
          }
        };

        const rebuildBBox = () => {
          if (bboxHelperRef.current) {
            bboxHelperRef.current.removeFromParent();
            disposeObject(bboxHelperRef.current);
            bboxHelperRef.current = null;
          }
          if (!showBBoxRef.current) return;
          const s = settingsRef.current;
          if (s?.bboxType === 'obb' && boxSizeRef.current) {
            // OBB：模型局部坐标轴对齐的包围盒，跟着 model 一起旋转。
            const size = boxSizeRef.current;
            const src = new THREE.BoxGeometry(Math.max(size.x, 1e-3), Math.max(size.y, 1e-3), Math.max(size.z, 1e-3));
            const geo = new THREE.EdgesGeometry(src);
            src.dispose();
            const lines = new THREE.LineSegments(geo, new THREE.LineBasicMaterial({ color: ACCENT_HEX }));
            model.add(lines);
            bboxHelperRef.current = lines;
          } else {
            const worldBox = new THREE.Box3().setFromObject(model);
            const helper = new THREE.Box3Helper(worldBox, new THREE.Color(ACCENT_HEX));
            scene.add(helper);
            bboxHelperRef.current = helper;
          }
        };

        const raycaster = new THREE.Raycaster();
        let dragSelect: { x: number; y: number } | null = null;

        const finishSelect = (rx: number, ry: number, rw: number, rh: number) => {
          const t = toolRef.current;
          const w = container.clientWidth;
          const h = container.clientHeight;
          if (t === 'zoom') {
            const nx0 = (rx / w) * 2 - 1;
            const nx1 = ((rx + rw) / w) * 2 - 1;
            const nyTop = -((ry / h) * 2 - 1);
            const nyBottom = -(((ry + rh) / h) * 2 - 1);
            const dir = new THREE.Vector3().subVectors(controls.target, camera.position);
            const distance = dir.length();
            if (distance < 1e-6) return;
            const normal = dir.clone().normalize();
            const plane = new THREE.Plane().setFromNormalAndCoplanarPoint(normal, controls.target);
            const ray = new THREE.Raycaster();
            const hitAt = (nx: number, ny: number) => {
              ray.setFromCamera(new THREE.Vector2(nx, ny), camera);
              const out = new THREE.Vector3();
              return ray.ray.intersectPlane(plane, out) ? out : null;
            };
            const p1 = hitAt(nx0, nyTop);
            const p2 = hitAt(nx1, nyBottom);
            if (!p1 || !p2) return;
            const centerP = p1.clone().add(p2).multiplyScalar(0.5);
            const factor = Math.min(w / Math.max(rw, 1), h / Math.max(rh, 1));
            const newDist = Math.max(distance / Math.max(factor, 1e-3), radius * 0.05);
            camera.position.copy(centerP).addScaledVector(normal, -newDist);
            controls.target.copy(centerP);
            controls.update();
            return;
          }
          if (t === 'region') {
            // 统计屏幕框选矩形内的投影顶点数与包围尺寸（大模型按步长抽样）。
            model.updateMatrixWorld(true);
            camera.updateMatrixWorld(true);
            const min = new THREE.Vector3(Infinity, Infinity, Infinity);
            const max = new THREE.Vector3(-Infinity, -Infinity, -Infinity);
            let sampled = 0;
            let hits = 0;
            const v = new THREE.Vector3();
            model.traverse((node) => {
              const mesh = node as THREE.Mesh;
              const geom = mesh.geometry as THREE.BufferGeometry | undefined;
              if (!geom) return;
              const pos = geom.getAttribute('position') as THREE.BufferAttribute | undefined;
              if (!pos) return;
              const step = Math.max(1, Math.ceil(pos.count / 300000));
              for (let i = 0; i < pos.count; i += step) {
                sampled += 1;
                const world = new THREE.Vector3().fromBufferAttribute(pos, i).applyMatrix4(mesh.matrixWorld);
                v.copy(world).project(camera);
                const sx = (v.x * 0.5 + 0.5) * w;
                const sy = (-v.y * 0.5 + 0.5) * h;
                if (sx >= rx && sx <= rx + rw && sy >= ry && sy <= ry + rh) {
                  hits += 1;
                  min.min(world);
                  max.max(world);
                }
              }
            });
            if (hits === 0) {
              notify(isEnglish() ? 'No model vertices inside the selected region' : '选区内没有模型顶点');
              return;
            }
            const s = currentSettings();
            const size = max.clone().sub(min);
            const fmt = [size.x, size.y, size.z].map((n) => formatLen(n, s)).join(' × ');
            const pct = ((hits / Math.max(sampled, 1)) * 100).toFixed(1);
            notify(isEnglish()
              ? `Region: ${hits.toLocaleString()} / ${sampled.toLocaleString()} vertices (${pct}%) · extent ${fmt} ${unitLabel(s.unit)}`
              : `区域识别：${hits.toLocaleString()} / ${sampled.toLocaleString()} 个顶点（${pct}%）· 范围 ${fmt} ${unitLabel(s.unit)}`);
          }
        };

        const onPointerDown = (ev: PointerEvent) => {
          if (ev.button !== 0) return;
          const t = toolRef.current;
          if (t === 'measure') {
            const bounds = container.getBoundingClientRect();
            const nx = ((ev.clientX - bounds.left) / bounds.width) * 2 - 1;
            const ny = -(((ev.clientY - bounds.top) / bounds.height) * 2 - 1);
            scene.updateMatrixWorld(true);
            camera.updateMatrixWorld(true);
            raycaster.setFromCamera(new THREE.Vector2(nx, ny), camera);
            const hits = raycaster.intersectObject(parsed.object, true);
            if (hits.length === 0) {
              notify(isEnglish() ? 'Click a point on the model surface' : '请点击模型表面上的点');
              return;
            }
            onMeasureClick(hits[0].point.clone());
            return;
          }
          if (t === 'zoom' || t === 'region') {
            dragSelect = { x: ev.clientX, y: ev.clientY };
            renderer.domElement.setPointerCapture(ev.pointerId);
          }
        };

        const onPointerMove = (ev: PointerEvent) => {
          if (!dragSelect) return;
          const bounds = container.getBoundingClientRect();
          setRect({
            x: Math.min(dragSelect.x, ev.clientX) - bounds.left,
            y: Math.min(dragSelect.y, ev.clientY) - bounds.top,
            w: Math.abs(ev.clientX - dragSelect.x),
            h: Math.abs(ev.clientY - dragSelect.y),
          });
        };

        const onStagePointerUp = (ev: PointerEvent) => {
          if (!dragSelect) return;
          const start = dragSelect;
          dragSelect = null;
          setRect(null);
          const rw = Math.abs(ev.clientX - start.x);
          const rh = Math.abs(ev.clientY - start.y);
          if (rw < 6 || rh < 6) return;
          const bounds = container.getBoundingClientRect();
          finishSelect(
            Math.min(start.x, ev.clientX) - bounds.left,
            Math.min(start.y, ev.clientY) - bounds.top,
            rw,
            rh,
          );
        };

        renderer.domElement.addEventListener('pointerdown', onPointerDown);
        renderer.domElement.addEventListener('pointermove', onPointerMove);
        renderer.domElement.addEventListener('pointerup', onStagePointerUp);
        renderer.domElement.addEventListener('pointercancel', onStagePointerUp);

        fit();
        fitRef.current = fit;
        rotateStageRef.current = rotateStage;
        sceneRef.current = scene;
        cameraRef.current = camera;
        controlsRef.current = controls;
        modelRef.current = model;

        // 首帧前把当前设置与工具状态应用到新场景。
        applyToolControls();
        applyAppearance();
        rebuildBBox();

        // 供后续 props 变化调用（source 重建时覆盖）。
        applyAppearanceRef.current = applyAppearance;
        applyToolControlsRef.current = applyToolControls;
        rebuildBBoxRef.current = rebuildBBox;
        applyAnnotationsRef.current = applyAnnotations;
        rebuildLabelsRef.current = rebuildLabels;
        clearMeasureRef.current = clearMeasurements;
        clearPendingRef.current = clearPending;

        let frame = 0;
        let running = true;
        const renderFrame = () => {
          if (!running) return;
          frame = requestAnimationFrame(renderFrame);
          controls.update();
          renderer.render(scene, camera);
        };
        renderFrame();

        const ro = new ResizeObserver(() => {
          if (!running) return;
          const w = Math.max(container.clientWidth, 240);
          const h = Math.max(container.clientHeight, 240);
          renderer.setSize(w, h, false);
          camera.aspect = w / h;
          camera.updateProjectionMatrix();
        });
        ro.observe(container);

        setPhase('ready');
        cleanup = () => {
          running = false;
          cancelAnimationFrame(frame);
          ro.disconnect();
          renderer.domElement.removeEventListener('pointerdown', onPointerDown);
          renderer.domElement.removeEventListener('pointermove', onPointerMove);
          renderer.domElement.removeEventListener('pointerup', onStagePointerUp);
          renderer.domElement.removeEventListener('pointercancel', onStagePointerUp);
          controls.dispose();
          clearMeasurements();
          scene.remove(measureGroup);
          measureGroupRef.current = null;
          if (bboxHelperRef.current) {
            bboxHelperRef.current.removeFromParent();
            disposeObject(bboxHelperRef.current);
            bboxHelperRef.current = null;
          }
          parsed.object.traverse((node) => {
            const m = node as THREE.Mesh;
            if (m.isMesh || (node as THREE.Points).isPoints) {
              m.geometry?.dispose();
              if (Array.isArray(m.material)) m.material.forEach((mat) => mat.dispose());
              else m.material?.dispose();
            }
          });
          edgeGeoms.forEach((g) => g.dispose());
          edgeMats.forEach((m) => m.dispose());
          grid.geometry.dispose();
          if (Array.isArray(grid.material)) grid.material.forEach((m) => m.dispose()); else grid.material.dispose();
          renderer.dispose();
          if (renderer.domElement.parentElement === container) container.removeChild(renderer.domElement);
          sceneRef.current = cameraRef.current = controlsRef.current = modelRef.current = null;
        };
      } catch (error) {
        if (disposed) return;
        setPhase('error');
        setMessage(error instanceof Error ? error.message : '无法解析该模型');
      }
    })();
    return () => { disposed = true; cleanup(); };
    // source 变化时才重新解析；其余 props 由下面的独立 effect 处理。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  /** 清空上一份场景遗留的测量引用（在解析前调用，避免旧对象残留）。 */
  function measurementReset() {
    pendingRef.current = null;
    measurementsRef.current = [];
    bboxHelperRef.current = null;
    defaultMatsRef.current = [];
  }

  useEffect(() => { if (modelRef.current) setWireframe(modelRef.current, wireframe); applyAppearanceRef.current(); }, [wireframe]);
  useEffect(() => { applyAppearanceRef.current(); }, [settings?.modelColor, settings?.effect]);
  useEffect(() => { applyToolControlsRef.current(); }, [tool, settings?.zoomCenter]);
  useEffect(() => { rebuildBBoxRef.current(); }, [showBBox, settings?.bboxType]);
  useEffect(() => { applyAnnotationsRef.current(); }, [annotationsVisible]);
  useEffect(() => {
    // 单位 / 小数位 / 圆心距口径变化时重建标签文字。
    applyAnnotationsRef.current();
    rebuildLabelsRef.current();
  }, [settings?.unit, settings?.decimals, settings?.circleDisplay]);
  useEffect(() => {
    if (!settings) return;
    const scene = sceneRef.current;
    if (scene) scene.background = new THREE.Color(settings.background);
  }, [settings?.background]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { clearPendingRef.current(); setRect(null); }, [tool]);
  useEffect(() => {
    if (clearMeasureSignal) {
      clearMeasureRef.current();
      setRect(null);
    }
  }, [clearMeasureSignal]);
  useEffect(() => { if (controlsRef.current) controlsRef.current.autoRotate = autoRotate; }, [autoRotate]);
  useEffect(() => { if (fitSignal > 0) fitRef.current(); }, [fitSignal]);

  return (
    <div className="viewer-stage">
      <div ref={containerRef} className="viewer-canvas" />
      {rect ? <div className="av-zoom-rect" style={{ left: rect.x, top: rect.y, width: rect.w, height: rect.h }} /> : null}
      {phase === 'loading' ? (
        <div className="viewer-overlay"><Loader2 size={22} className="spin" /><span>正在本地解析三维模型…</span></div>
      ) : null}
      {phase === 'error' ? (
        <div className="viewer-overlay viewer-overlay--error"><AlertTriangle size={22} /><span>{message}</span></div>
      ) : null}
      {phase === 'ready' ? <div className="viewer-hint">{hint ?? '拖拽旋转 · 滚轮缩放 · 右键平移'}</div> : null}
      {phase === 'ready' && rotateDock ? (
        <ViewerRotateDock
          onRotate={(angle) => rotateStageRef.current(angle)}
          t={(key) => SHARED_STR[settings?.language === 'en' ? 'en' : 'zh'][key]}
        />
      ) : null}
    </div>
  );
}

/* ------------------------------------------------------------------ *
 *  二维渲染舞台
 * ------------------------------------------------------------------ */

/** 二维 DXF 图纸渲染舞台：Canvas 2D 自绘图元，支持拖拽平移、滚轮缩放、测量与框选。 */
function DxfStage({
  source, fitSignal, onStats,
  tool, settings, annotationsVisible, showBBox, hiddenLayers, hint, onLayers, onNotice, clearMeasureSignal,
}: DxfStageProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [phase, setPhase] = useState<'loading' | 'ready' | 'error'>('loading');
  const [message, setMessage] = useState('');
  const [rect, setRect] = useState<{ x: number; y: number; w: number; h: number } | null>(null);
  const docRef = useRef<ReturnType<typeof parseDxf> | null>(null);
  const viewRef = useRef({ scale: 1, panX: 0, panY: 0 });
  const drawRef = useRef<() => void>(() => {});
  const fitRef = useRef<() => void>(() => {});
  const dragRef = useRef<{ x: number; y: number } | null>(null);
  const selectRef = useRef<{ x: number; y: number } | null>(null);
  const pendingRef = useRef<[number, number] | null>(null);
  const measurementsRef = useRef<{ a: [number, number]; b: [number, number] }[]>([]);

  // 供 draw / 事件读取的最新 props。
  const settingsRef = useRef(settings);
  settingsRef.current = settings;
  const toolRef = useRef(tool);
  toolRef.current = tool;
  const annotationsRef = useRef(annotationsVisible);
  annotationsRef.current = annotationsVisible;
  const showBBoxRef = useRef(showBBox);
  showBBoxRef.current = showBBox;
  const hiddenLayersRef = useRef(hiddenLayers);
  hiddenLayersRef.current = hiddenLayers;
  const onLayersRef = useRef(onLayers);
  onLayersRef.current = onLayers;
  const onNoticeRef = useRef(onNotice);
  onNoticeRef.current = onNotice;

  useEffect(() => {
    setPhase('loading');
    setMessage('');
    pendingRef.current = null;
    measurementsRef.current = [];
    try {
      const text = typeof source.data === 'string'
        ? source.data
        : new TextDecoder('utf-8', { fatal: false }).decode(source.data);
      const doc = parseDxf(text);
      if (doc.entities.length === 0) throw new Error('未在该 DXF 文件中找到可显示的二维图元');
      docRef.current = doc;
      onStats({
        mode: '2d',
        entities: doc.entities.length,
        layers: doc.layers.length,
        width: doc.bounds.maxX - doc.bounds.minX,
        height: doc.bounds.maxY - doc.bounds.minY,
        skipped: doc.skipped,
      });
      if (onLayersRef.current) {
        const counts = new Map<string, number>();
        for (const e of doc.entities) counts.set(e.layer, (counts.get(e.layer) ?? 0) + 1);
        const list = doc.layers.map((name) => ({ name, count: counts.get(name) ?? 0 }));
        for (const [name, count] of counts) {
          if (!doc.layers.includes(name)) list.push({ name, count });
        }
        onLayersRef.current(list);
      }
      setPhase('ready');
      // 画布挂载后由下面的 effect 触发首帧绘制与适配。
      drawRef.current();
    } catch (error) {
      setPhase('error');
      setMessage(error instanceof Error ? error.message : '无法解析该 DXF 图纸');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  useEffect(() => {
    const canvas = canvasRef.current;
    const container = canvas?.parentElement;
    if (!canvas || !container) return;

    const metrics = () => ({
      w: Math.max(container.clientWidth, 240),
      h: Math.max(container.clientHeight, 240),
    });

    /** 屏幕坐标（相对画布）→ DXF 世界坐标。 */
    const toWorld = (sx: number, sy: number): [number, number] | null => {
      const doc = docRef.current;
      if (!doc) return null;
      const { w, h } = metrics();
      const { scale, panX, panY } = viewRef.current;
      const cx = (doc.bounds.minX + doc.bounds.maxX) / 2;
      const cy = (doc.bounds.minY + doc.bounds.maxY) / 2;
      return [(sx - w / 2 - panX) / scale + cx, cy - (sy - h / 2 - panY) / scale];
    };

    const fit = () => {
      const doc = docRef.current;
      if (!doc) return;
      const { w, h } = metrics();
      const spanX = Math.max(doc.bounds.maxX - doc.bounds.minX, 1e-6);
      const spanY = Math.max(doc.bounds.maxY - doc.bounds.minY, 1e-6);
      viewRef.current = {
        scale: Math.min((w * 0.82) / spanX, (h * 0.82) / spanY),
        panX: 0,
        panY: 0,
      };
      draw();
    };

    const zoomToWorldRect = (r: { minX: number; minY: number; maxX: number; maxY: number }) => {
      const doc = docRef.current;
      if (!doc) return;
      const { w, h } = metrics();
      const spanX = Math.max(r.maxX - r.minX, 1e-6);
      const spanY = Math.max(r.maxY - r.minY, 1e-6);
      const scale = Math.min((w * 0.92) / spanX, (h * 0.92) / spanY);
      const cwx = (r.minX + r.maxX) / 2;
      const cwy = (r.minY + r.maxY) / 2;
      const dcx = (doc.bounds.minX + doc.bounds.maxX) / 2;
      const dcy = (doc.bounds.minY + doc.bounds.maxY) / 2;
      viewRef.current = {
        scale,
        panX: -(cwx - dcx) * scale,
        panY: (cwy - dcy) * scale,
      };
      draw();
    };

    const inspectRegion = (r: { minX: number; minY: number; maxX: number; maxY: number }) => {
      const doc = docRef.current;
      if (!doc) return;
      const notify = onNoticeRef.current ?? (() => {});
      const hidden = hiddenLayersRef.current;
      const showText = annotationsRef.current !== false;
      let count = 0;
      let minX = Infinity;
      let minY = Infinity;
      let maxX = -Infinity;
      let maxY = -Infinity;
      const byType = new Map<string, number>();
      const layerSet = new Set<string>();
      for (const e of doc.entities) {
        if (hidden?.has(e.layer)) continue;
        if (!showText && e.type === 'TEXT') continue;
        const b = entityWorldBox(e);
        if (!b) continue;
        if (b.maxX < r.minX || b.minX > r.maxX || b.maxY < r.minY || b.minY > r.maxY) continue;
        count += 1;
        byType.set(e.type, (byType.get(e.type) ?? 0) + 1);
        layerSet.add(e.layer);
        minX = Math.min(minX, b.minX);
        minY = Math.min(minY, b.minY);
        maxX = Math.max(maxX, b.maxX);
        maxY = Math.max(maxY, b.maxY);
      }
      const en = settingsRef.current?.language === 'en';
      if (count === 0) {
        notify(en ? 'No entities inside the selected region' : '选区内没有图元');
        return;
      }
      const typeText = Array.from(byType.entries()).map(([t, n]) => `${t} ×${n}`).join(' / ');
      const s = settingsRef.current;
      const extent = s ? ` · ${formatLen(maxX - minX, s)} × ${formatLen(maxY - minY, s)} ${unitLabel(s.unit)}` : '';
      notify(en
        ? `Region: ${count} entities · ${layerSet.size} layers · ${typeText}${extent}`
        : `区域识别：${count} 个图元 · ${layerSet.size} 个图层 · ${typeText}${extent}`);
    };

    const draw = () => {
      const doc = docRef.current;
      const ctx = canvas.getContext('2d');
      if (!doc || !ctx) return;
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const { w, h } = metrics();
      if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
        canvas.width = Math.round(w * dpr);
        canvas.height = Math.round(h * dpr);
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      const s = settingsRef.current;
      if (s) {
        ctx.fillStyle = s.background;
        ctx.fillRect(0, 0, w, h);
      } else {
        ctx.clearRect(0, 0, w, h);
      }
      const dark = s ? isDarkHex(s.background) : false;

      const { scale, panX, panY } = viewRef.current;
      const cx = (doc.bounds.minX + doc.bounds.maxX) / 2;
      const cy = (doc.bounds.minY + doc.bounds.maxY) / 2;
      const toX = (x: number) => (x - cx) * scale + w / 2 + panX;
      const toY = (y: number) => h / 2 - (y - cy) * scale + panY;

      // 淡灰网格 + 中心十字线，给工程图纸一个安静的参照系。
      const gridStep = Math.pow(10, Math.floor(Math.log10(Math.max(40 / scale, 1e-6))));
      const stepPx = gridStep * scale;
      ctx.strokeStyle = dark ? '#334155' : '#eef1f6';
      ctx.lineWidth = 1;
      ctx.beginPath();
      for (let x = w / 2 + panX + (stepPx - (((w / 2 + panX) % stepPx) + stepPx) % stepPx); x < w; x += stepPx) {
        ctx.moveTo(x, 0); ctx.lineTo(x, h);
      }
      for (let y = h / 2 + panY + (stepPx - (((h / 2 + panY) % stepPx) + stepPx) % stepPx); y < h; y += stepPx) {
        ctx.moveTo(0, y); ctx.lineTo(w, y);
      }
      ctx.stroke();

      ctx.strokeStyle = dark ? '#475569' : '#cbd5e5';
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(w / 2 + panX - 7, h / 2 + panY); ctx.lineTo(w / 2 + panX + 7, h / 2 + panY);
      ctx.moveTo(w / 2 + panX, h / 2 + panY - 7); ctx.lineTo(w / 2 + panX, h / 2 + panY + 7);
      ctx.stroke();

      ctx.lineWidth = 1.35;
      ctx.lineJoin = 'round';
      ctx.lineCap = 'round';
      const showText = annotationsRef.current !== false;
      const hidden = hiddenLayersRef.current;
      for (const e of doc.entities) {
        if (hidden?.has(e.layer)) continue;
        if (!showText && e.type === 'TEXT') continue;
        const color = dark && e.color == null ? '#dbe4f0' : aciColor(e.color);
        ctx.strokeStyle = color;
        ctx.fillStyle = color;
        switch (e.type) {
          case 'LINE':
            ctx.beginPath(); ctx.moveTo(toX(e.x1), toY(e.y1)); ctx.lineTo(toX(e.x2), toY(e.y2)); ctx.stroke();
            break;
          case 'POLYLINE':
            if (e.points.length < 2) break;
            ctx.beginPath();
            ctx.moveTo(toX(e.points[0][0]), toY(e.points[0][1]));
            for (let i = 1; i < e.points.length; i++) ctx.lineTo(toX(e.points[i][0]), toY(e.points[i][1]));
            if (e.closed) ctx.closePath();
            ctx.stroke();
            break;
          case 'CIRCLE':
            ctx.beginPath();
            ctx.arc(toX(e.cx), toY(e.cy), Math.max(e.r * scale, 0.5), 0, Math.PI * 2);
            ctx.stroke();
            break;
          case 'ARC': {
            let start = (e.startAngle * Math.PI) / 180;
            let end = (e.endAngle * Math.PI) / 180;
            if (end <= start) end += Math.PI * 2;
            // Canvas Y 向下，DXF 角度按 Y 向上逆时针，因此取反并用 anticlockwise=true。
            ctx.beginPath();
            ctx.arc(toX(e.cx), toY(e.cy), Math.max(e.r * scale, 0.5), -start, -end, true);
            ctx.stroke();
            break;
          }
          case 'ELLIPSE': {
            const steps = 64;
            const span = e.endParam - e.startParam || Math.PI * 2;
            ctx.beginPath();
            for (let i = 0; i <= steps; i++) {
              const t = e.startParam + (span * i) / steps;
              const x = e.cx + e.majorX * Math.cos(t) * Math.cos(t) - e.ratio * e.majorY * Math.sin(t) * Math.sin(t);
              const y = e.cy + e.majorX * Math.cos(t) * Math.sin(t) + e.ratio * e.majorY * Math.sin(t) * Math.cos(t);
              if (i === 0) ctx.moveTo(toX(x), toY(y)); else ctx.lineTo(toX(x), toY(y));
            }
            ctx.stroke();
            break;
          }
          case 'TEXT': {
            const fontSize = Math.max(Math.min(e.height * scale, 28), 7);
            ctx.font = `${fontSize}px -apple-system, BlinkMacSystemFont, "Helvetica Neue", sans-serif`;
            ctx.save();
            ctx.translate(toX(e.x), toY(e.y));
            ctx.rotate((-e.rotation * Math.PI) / 180);
            ctx.fillText(e.text, 0, 0);
            ctx.restore();
            break;
          }
          case 'POINT':
            ctx.beginPath();
            ctx.arc(toX(e.x), toY(e.y), 1.8, 0, Math.PI * 2);
            ctx.fill();
            break;
        }
      }

      // 图纸范围框（包围盒）
      if (showBBoxRef.current) {
        const left = toX(doc.bounds.minX);
        const right = toX(doc.bounds.maxX);
        const top = toY(doc.bounds.maxY);
        const bottom = toY(doc.bounds.minY);
        ctx.save();
        ctx.strokeStyle = ACCENT_CSS;
        ctx.lineWidth = 1.2;
        ctx.setLineDash([6, 4]);
        ctx.strokeRect(left, top, Math.max(right - left, 1), Math.max(bottom - top, 1));
        ctx.restore();
      }

      // 测量线、端点与标签
      const pending = pendingRef.current;
      if (measurementsRef.current.length > 0 || pending) {
        ctx.save();
        ctx.lineWidth = 1.4;
        ctx.strokeStyle = ACCENT_CSS;
        ctx.fillStyle = ACCENT_CSS;
        for (const m of measurementsRef.current) {
          const ax = toX(m.a[0]);
          const ay = toY(m.a[1]);
          const bx = toX(m.b[0]);
          const by = toY(m.b[1]);
          ctx.beginPath();
          ctx.moveTo(ax, ay);
          ctx.lineTo(bx, by);
          ctx.stroke();
          ctx.beginPath(); ctx.arc(ax, ay, 3.2, 0, Math.PI * 2); ctx.fill();
          ctx.beginPath(); ctx.arc(bx, by, 3.2, 0, Math.PI * 2); ctx.fill();
          if (annotationsRef.current !== false) {
            const dist = Math.hypot(m.b[0] - m.a[0], m.b[1] - m.a[1]);
            const text = s
              ? `${s.circleDisplay} = ${formatLen(dist, s)} ${unitLabel(s.unit)}`
              : `d = ${dist.toFixed(2)}`;
            drawCanvasLabel(ctx, text, (ax + bx) / 2, (ay + by) / 2 - 14);
          }
        }
        if (pending) {
          const px = toX(pending[0]);
          const py = toY(pending[1]);
          ctx.beginPath();
          ctx.arc(px, py, 4, 0, Math.PI * 2);
          ctx.fill();
        }
        ctx.restore();
      }
    };

    drawRef.current = draw;
    fitRef.current = fit;
    fit();
    const ro = new ResizeObserver(draw);
    ro.observe(container);

    const onPointerDown = (ev: PointerEvent) => {
      if (ev.button !== 0) return;
      const t = toolRef.current;
      const rectC = canvas.getBoundingClientRect();
      const sx = ev.clientX - rectC.left;
      const sy = ev.clientY - rectC.top;
      if (t === 'measure') {
        const world = toWorld(sx, sy);
        if (!world) return;
        const pending = pendingRef.current;
        if (!pending) {
          pendingRef.current = world;
          draw();
          return;
        }
        pendingRef.current = null;
        if (Math.hypot(world[0] - pending[0], world[1] - pending[1]) < 1e-9) {
          draw();
          return;
        }
        measurementsRef.current.push({ a: pending, b: world });
        draw();
        return;
      }
      if (t === 'zoom' || t === 'region') {
        selectRef.current = { x: ev.clientX, y: ev.clientY };
        canvas.setPointerCapture(ev.pointerId);
        return;
      }
      dragRef.current = { x: ev.clientX, y: ev.clientY };
      canvas.setPointerCapture(ev.pointerId);
    };
    const onPointerMove = (ev: PointerEvent) => {
      const sel = selectRef.current;
      if (sel) {
        const bounds = canvas.getBoundingClientRect();
        setRect({
          x: Math.min(sel.x, ev.clientX) - bounds.left,
          y: Math.min(sel.y, ev.clientY) - bounds.top,
          w: Math.abs(ev.clientX - sel.x),
          h: Math.abs(ev.clientY - sel.y),
        });
        return;
      }
      if (!dragRef.current) return;
      viewRef.current.panX += ev.clientX - dragRef.current.x;
      viewRef.current.panY += ev.clientY - dragRef.current.y;
      dragRef.current = { x: ev.clientX, y: ev.clientY };
      draw();
    };
    const onPointerUp = (ev: PointerEvent) => {
      const sel = selectRef.current;
      if (sel) {
        selectRef.current = null;
        setRect(null);
        const rw = Math.abs(ev.clientX - sel.x);
        const rh = Math.abs(ev.clientY - sel.y);
        if (rw < 6 || rh < 6) return;
        const bounds = canvas.getBoundingClientRect();
        const rx = Math.min(sel.x, ev.clientX) - bounds.left;
        const ry = Math.min(sel.y, ev.clientY) - bounds.top;
        const p1 = toWorld(rx, ry);
        const p2 = toWorld(rx + rw, ry + rh);
        if (!p1 || !p2) return;
        const worldRect = {
          minX: Math.min(p1[0], p2[0]), maxX: Math.max(p1[0], p2[0]),
          minY: Math.min(p1[1], p2[1]), maxY: Math.max(p1[1], p2[1]),
        };
        if (toolRef.current === 'zoom') zoomToWorldRect(worldRect);
        else if (toolRef.current === 'region') inspectRegion(worldRect);
        return;
      }
      dragRef.current = null;
    };
    const onWheel = (ev: WheelEvent) => {
      ev.preventDefault();
      const rectC = canvas.getBoundingClientRect();
      const { w, h } = metrics();
      // 有设置时按「缩放操作中心点」；未启用工具栏（无设置）时沿用鼠标位置锚点。
      const useScene = settingsRef.current?.zoomCenter === 'scene';
      const ax = useScene ? w / 2 : ev.clientX - rectC.left;
      const ay = useScene ? h / 2 : ev.clientY - rectC.top;
      const v = viewRef.current;
      const factor = ev.deltaY < 0 ? 1.12 : 1 / 1.12;
      // 以锚点为缩放中心，缩放时图纸不会“跑掉”。
      v.panX = ax - (ax - v.panX) * factor;
      v.panY = ay - (ay - v.panY) * factor;
      v.scale = Math.max(v.scale * factor, 1e-6);
      draw();
    };
    canvas.addEventListener('pointerdown', onPointerDown);
    canvas.addEventListener('pointermove', onPointerMove);
    canvas.addEventListener('pointerup', onPointerUp);
    canvas.addEventListener('pointercancel', onPointerUp);
    canvas.addEventListener('wheel', onWheel, { passive: false });

    return () => {
      ro.disconnect();
      canvas.removeEventListener('pointerdown', onPointerDown);
      canvas.removeEventListener('pointermove', onPointerMove);
      canvas.removeEventListener('pointerup', onPointerUp);
      canvas.removeEventListener('pointercancel', onPointerUp);
      canvas.removeEventListener('wheel', onWheel);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  // 外观 / 标注 / 图层变化时重绘（draw 内部读取最新 refs）。
  useEffect(() => {
    drawRef.current();
  }, [
    settings?.background, settings?.unit, settings?.decimals, settings?.circleDisplay, settings?.language,
    annotationsVisible, showBBox, hiddenLayers,
  ]);
  useEffect(() => {
    pendingRef.current = null;
    setRect(null);
    drawRef.current();
  }, [tool]);
  useEffect(() => {
    if (clearMeasureSignal) {
      measurementsRef.current = [];
      pendingRef.current = null;
      drawRef.current();
    }
  }, [clearMeasureSignal]);
  useEffect(() => { if (fitSignal > 0 && docRef.current) fitRef.current(); }, [fitSignal]);

  return (
    <div className="viewer-stage">
      <canvas ref={canvasRef} className="viewer-canvas viewer-canvas--2d" aria-label={`${source.name} 的二维图纸预览`} />
      {rect ? <div className="av-zoom-rect" style={{ left: rect.x, top: rect.y, width: rect.w, height: rect.h }} /> : null}
      {phase === 'loading' ? (
        <div className="viewer-overlay"><Loader2 size={22} className="spin" /><span>正在本地解析二维图纸…</span></div>
      ) : null}
      {phase === 'error' ? (
        <div className="viewer-overlay viewer-overlay--error"><AlertTriangle size={22} /><span>{message}</span></div>
      ) : null}
      {phase === 'ready' ? <div className="viewer-hint">{hint ?? '拖拽平移 · 滚轮缩放'}</div> : null}
    </div>
  );
}

/* ------------------------------------------------------------------ *
 *  带浮动工具栏的查看器外壳（/viewer 页面使用）
 * ------------------------------------------------------------------ */

/**
 * 查看器画布外壳：复用装配体 / 打印风险同一套 av-* 浮动工具栏与设置面板，
 * 按参考截图提供：还原 / 测量(M) / 平移 / 缩放 / 背景色 / 隐藏标注 / 图层 /
 * 区域识别 / 基本信息 / 包围盒 / 全屏 / 设置 / 分享 / « 收起。
 */
function TooledViewerStage(props: StageProps) {
  const { source, mode, wireframe, autoRotate, fitSignal, onStats, appVersion, fileMeta } = props;
  const [settings, setSettings] = useViewerSettings(VIEWER_SETTINGS_STORAGE_KEY);
  const [tool, setTool] = useState<ViewerToolKey | null>('pan');
  const [annotationsVisible, setAnnotationsVisible] = useState(true);
  const [showBBox, setShowBBox] = useState(false);
  const [layers, setLayers] = useState<{ name: string; count: number }[]>([]);
  const [hiddenLayers, setHiddenLayers] = useState<Set<string>>(new Set());
  const [layerOpen, setLayerOpen] = useState(false);
  const [colorOpen, setColorOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [modal, setModal] = useState<'info' | 'help' | null>(null);
  const [notice, setNotice] = useState('');
  const [stats, setStats] = useState<ViewerStats | null>(null);
  const [localFit, setLocalFit] = useState(0);
  const [clearMeasureSignal, setClearMeasureSignal] = useState(0);
  const rootRef = useRef<HTMLDivElement>(null);
  const noticeTimer = useRef<number | null>(null);

  const dict = useMemo(
    () => ({ ...SHARED_STR[settings.language], ...VIEWER_STR[settings.language] }),
    [settings.language],
  );
  const t = useCallback((key: string): string => (dict as unknown as Record<string, string>)[key] ?? key, [dict]);

  const showNotice = useCallback((message: string) => {
    setNotice(message);
    if (noticeTimer.current) window.clearTimeout(noticeTimer.current);
    noticeTimer.current = window.setTimeout(() => setNotice(''), 3200);
  }, []);
  useEffect(() => () => { if (noticeTimer.current) window.clearTimeout(noticeTimer.current); }, []);

  // 切换文件 / 切换 3D·2D 模式时重置画布工具与弹层。
  // 注意：图层与统计由子舞台解析完成后回调（handleLayers / handleStats）覆盖，
  // 不能在这里清空——子组件的 effect 先于父组件执行，清空会把刚回调的数据抹掉。
  useEffect(() => {
    setTool('pan');
    setShowBBox(false);
    setLayerOpen(false);
    setColorOpen(false);
    setModal(null);
  }, [source, mode]);

  const handleStats = useCallback((next: ViewerStats) => {
    setStats(next);
    onStats(next);
  }, [onStats]);

  const handleLayers = useCallback((list: { name: string; count: number }[]) => {
    setLayers(list);
    setHiddenLayers(new Set());
  }, []);

  // 全屏状态同步
  useEffect(() => {
    const onChange = () => {
      const el = rootRef.current;
      setFullscreen(!!el && document.fullscreenElement === el);
    };
    document.addEventListener('fullscreenchange', onChange);
    return () => document.removeEventListener('fullscreenchange', onChange);
  }, []);

  const toggleFullscreen = () => {
    const el = rootRef.current;
    if (!el) return;
    if (document.fullscreenElement === el) {
      void document.exitFullscreen?.();
    } else {
      void el.requestFullscreen?.().catch(() => {});
    }
  };

  const toggleTool = (key: ViewerToolKey) => {
    setSettingsOpen(false);
    setColorOpen(false);
    if (key === 'pan') {
      setTool((current) => (current === 'pan' ? null : 'pan'));
      return;
    }
    if (tool === key) {
      if (key === 'measure') setClearMeasureSignal((n) => n + 1);
      setTool('pan');
      return;
    }
    setTool(key);
  };

  // 键盘：M 切换测量；Esc 关闭弹层 / 退出工具
  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent) => {
      const target = ev.target as HTMLElement | null;
      if (target && ['INPUT', 'SELECT', 'TEXTAREA'].includes(target.tagName)) return;
      if (ev.key === 'm' || ev.key === 'M') {
        ev.preventDefault();
        toggleTool('measure');
      } else if (ev.key === 'Escape') {
        if (modal) { setModal(null); return; }
        if (settingsOpen) { setSettingsOpen(false); return; }
        if (colorOpen) { setColorOpen(false); return; }
        if (layerOpen) { setLayerOpen(false); return; }
        if (tool) setTool('pan');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
    // toggleTool 由本轮渲染的 tool / 弹层状态决定，依赖变化时重新绑定即可
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tool, modal, settingsOpen, colorOpen, layerOpen]);

  const changeSetting = <K extends keyof ViewerSettings>(key: K, value: ViewerSettings[K]) => {
    setSettings((prev) => ({ ...prev, [key]: value }));
  };
  const resetSettings = () => setSettings(cloneSettings(DEFAULT_SETTINGS));

  const toggleLayer = (name: string) => {
    setHiddenLayers((prev) => {
      const next = new Set(prev);
      if (next.has(name)) next.delete(name); else next.add(name);
      return next;
    });
  };

  const share = async () => {
    try {
      await navigator.clipboard.writeText(window.location.href);
      showNotice(t('shareCopied'));
    } catch {
      showNotice(window.location.href);
    }
  };

  const hint = mode === '2d'
    ? tool === 'measure' ? t('hintMeasure2d')
      : tool === 'zoom' ? t('hintZoom')
        : tool === 'region' ? t('hintRegion2d')
          : t('hint2d')
    : tool === 'measure' ? t('hintMeasure3d')
      : tool === 'zoom' ? t('hintZoom')
        : tool === 'region' ? t('hintRegion')
          : tool === 'pan' ? t('hint3dPan')
            : t('hint3dRotate');

  const tools: ViewerTool[] = [
    { key: 'restore', icon: Home, label: t('restore'), primary: true, onClick: () => setLocalFit((n) => n + 1) },
    { key: 'measure', icon: Ruler, label: t('measure'), active: tool === 'measure', groupStart: true, primary: true, onClick: () => toggleTool('measure') },
    { key: 'pan', icon: Hand, label: t('pan'), active: tool === 'pan', primary: true, onClick: () => toggleTool('pan') },
    { key: 'zoom', icon: ZoomIn, label: t('zoom'), active: tool === 'zoom', primary: true, onClick: () => toggleTool('zoom') },
    { key: 'bg', icon: Palette, label: t('bgColor'), active: colorOpen, groupStart: true, onClick: () => { setColorOpen((v) => !v); setLayerOpen(false); setSettingsOpen(false); } },
    { key: 'annotations', icon: EyeOff, label: t('hideAnnotations'), active: !annotationsVisible, compactHidden: true, onClick: () => setAnnotationsVisible((v) => !v) },
    {
      key: 'layers', icon: Layers, label: t('layers'), active: layerOpen,
      onClick: () => {
        if (mode !== '2d') { showNotice(t('noLayers3d')); return; }
        setLayerOpen((v) => !v); setColorOpen(false);
      },
    },
    { key: 'region', icon: Scan, label: t('region'), active: tool === 'region', onClick: () => toggleTool('region') },
    { key: 'info', icon: Info, label: t('info'), groupStart: true, onClick: () => { setModal('info'); setSettingsOpen(false); } },
    { key: 'bbox', icon: SquareDashed, label: t('bbox'), active: showBBox, compactHidden: true, primary: true, onClick: () => setShowBBox((v) => !v) },
    { key: 'fullscreen', icon: Maximize2, label: t(fullscreen ? 'exitFullscreen' : 'fullscreen'), onClick: toggleFullscreen },
  ];

  const shareButton = (
    <button type="button" className="av-tool" onClick={share} title={t('share')}>
      <Share2 size={17} strokeWidth={1.7} />
      <span>{t('share')}</span>
    </button>
  );

  /* —— 基本信息弹窗内容 —— */
  const byteLength = typeof source.data === 'string'
    ? new TextEncoder().encode(source.data).byteLength
    : source.data.byteLength;
  const sizeText = fileMeta?.size != null ? formatBytes(fileMeta.size) : formatBytes(byteLength);
  const dimsText = stats?.dims
    ? `${stats.dims.map((d) => formatLen(d, settings)).join(' × ')} ${unitLabel(settings.unit)}`
    : '—';
  const rangeText = `${formatLen(stats?.width ?? 0, settings)} × ${formatLen(stats?.height ?? 0, settings)} ${unitLabel(settings.unit)}`;
  const skippedText = stats?.skipped && Object.keys(stats.skipped).length > 0
    ? `${t('skipped')}：${Object.entries(stats.skipped).map(([k, v]) => `${k} ×${v}`).join('、')}`
    : '';

  const commonStageProps = {
    source,
    fitSignal: fitSignal + localFit,
    onStats: handleStats,
    tool,
    settings,
    annotationsVisible,
    showBBox,
    hiddenLayers,
    hint,
    rotateDock: mode === '3d',
    onLayers: handleLayers,
    onNotice: showNotice,
    clearMeasureSignal,
  };

  return (
    <div ref={rootRef} className={`viewer-stage av-root viewer-tooled ${fullscreen ? 'is-fullscreen' : ''}`}>
      {mode === '2d'
        ? <DxfStage {...commonStageProps} />
        : <ThreeStage {...commonStageProps} wireframe={wireframe} autoRotate={autoRotate} />}

      <ViewerToolbar
        tools={tools}
        menuMode={settings.menuMode}
        collapsed={collapsed}
        onCollapsedChange={setCollapsed}
        settingsOpen={settingsOpen}
        onToggleSettings={() => { setSettingsOpen((v) => !v); setColorOpen(false); setLayerOpen(false); }}
        t={t}
        trailing={shareButton}
      />

      {colorOpen ? (
        <div className="av-float-panel viewer-bg-pop" role="dialog" aria-label={t('bgColor')}>
          <span className="viewer-bg-pop__title">{t('bgColor')}</span>
          <div className="av-bg-colors">
            {BACKGROUND_SWATCHES.map((color) => (
              <button
                key={color}
                type="button"
                className={`av-bg-swatch ${settings.background.toLowerCase() === color.toLowerCase() ? 'is-active' : ''}`}
                style={{ background: color }}
                onClick={() => changeSetting('background', color)}
                aria-label={color}
              />
            ))}
            <input
              type="color"
              className="av-color-input"
              value={settings.background}
              onChange={(ev) => changeSetting('background', ev.target.value)}
              aria-label={t('bgColor')}
            />
          </div>
        </div>
      ) : null}

      {layerOpen ? (
        <div className="av-tree viewer-layer-panel" role="dialog" aria-label={t('layerTitle')}>
          <div className="av-panel-head">
            <strong>{t('layerTitle')}</strong>
            <button type="button" className="av-icon-btn" onClick={() => setLayerOpen(false)} aria-label={t('close')}>
              <X size={15} />
            </button>
          </div>
          <div className="av-tree-actions">
            <button type="button" className="av-mini-btn" onClick={() => setHiddenLayers(new Set())}>{t('layerAll')}</button>
            <button
              type="button"
              className="av-mini-btn"
              onClick={() => setHiddenLayers(new Set(layers.map((layer) => layer.name)))}
            >
              {t('layerNone')}
            </button>
          </div>
          <div className="av-tree-list">
            {layers.length === 0 ? (
              <p className="viewer-layer-empty">{t('noLayers')}</p>
            ) : layers.map((layer) => {
              const hidden = hiddenLayers.has(layer.name);
              return (
                <div key={layer.name} className={`av-tree-item ${hidden ? 'is-hidden' : ''}`}>
                  <button
                    type="button"
                    className="av-tree-eye"
                    onClick={() => toggleLayer(layer.name)}
                    title={hidden ? t('showLayer') : t('hideLayer')}
                  >
                    {hidden ? <EyeOff size={14} /> : <Eye size={14} />}
                  </button>
                  <span className="av-tree-name">{layer.name}</span>
                  <span className="av-tree-count">{layer.count}</span>
                </div>
              );
            })}
          </div>
        </div>
      ) : null}

      {settingsOpen ? (
        <ViewerSettingsPanel
          settings={settings}
          onChange={changeSetting}
          onReset={resetSettings}
          onClose={() => setSettingsOpen(false)}
          onHelp={() => { setSettingsOpen(false); setModal('help'); }}
          appVersion={appVersion || ''}
          t={t}
          hideModelColor={mode === '2d'}
        />
      ) : null}

      {modal === 'info' ? (
        <ViewerModal title={t('infoTitle')} closeLabel={t('close')} onClose={() => setModal(null)}>
          <dl className="av-kv">
            <dt>{t('file')}</dt><dd>{source.name}</dd>
            <dt>{t('format')}</dt><dd>{fileMeta?.formatLabel || source.formatKey}</dd>
            <dt>{t('size')}</dt><dd>{sizeText}</dd>
            <dt>{t('viewMode')}</dt><dd>{mode === '2d' ? t('mode2d') : t('mode3d')}</dd>
            {mode === '3d' ? (
              <>
                <dt>{t('triangles')}</dt><dd>{(stats?.triangles ?? 0).toLocaleString('en-US')}</dd>
                <dt>{t('vertices')}</dt><dd>{(stats?.vertices ?? 0).toLocaleString('en-US')}</dd>
                <dt>{t('dims')}</dt><dd>{dimsText}</dd>
              </>
            ) : (
              <>
                <dt>{t('entities')}</dt><dd>{(stats?.entities ?? 0).toLocaleString('en-US')}</dd>
                <dt>{t('layerCount')}</dt><dd>{stats?.layers ?? layers.length}</dd>
                <dt>{t('range')}</dt><dd>{rangeText}</dd>
              </>
            )}
            <dt>{t('engine')}</dt><dd>{source.engine || t('engineBrowser')}</dd>
            <dt>{t('mesh')}</dt><dd>{mode === '2d' ? t('mesh2d') : t('mesh3d')}</dd>
          </dl>
          {skippedText ? <p className="av-modal-note">{skippedText}</p> : null}
        </ViewerModal>
      ) : null}

      {modal === 'help' ? (
        <ViewerModal title={t('helpTitle')} closeLabel={t('close')} onClose={() => setModal(null)}>
          <ul className="av-help-list">
            {VIEWER_STR[settings.language].helpLines.map((line) => <li key={line}>{line}</li>)}
          </ul>
        </ViewerModal>
      ) : null}

      {notice ? <div className="av-notice">{notice}</div> : null}
    </div>
  );
}

/** 统一渲染入口：查看器页启用浮动工具栏，其余页面沿用不带工具栏的轻量舞台。 */
export function ViewerStage(props: StageProps) {
  if (props.withToolbar) return <TooledViewerStage {...props} />;
  return props.mode === '2d'
    ? <DxfStage source={props.source} fitSignal={props.fitSignal} onStats={props.onStats} />
    : (
      <ThreeStage
        source={props.source}
        wireframe={props.wireframe}
        autoRotate={props.autoRotate}
        fitSignal={props.fitSignal}
        onStats={props.onStats}
      />
    );
}

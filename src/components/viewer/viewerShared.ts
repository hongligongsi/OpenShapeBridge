/**
 * 查看器共享层 —— 装配体拆分（AssemblyViewer）与打印风险分析（PrintRiskViewer）共用。
 *
 * 两个页面的画布外壳保持一致：顶部浮动工具栏、右侧设置面板、底部提示条与弹窗。
 * 这里集中放置：
 *   1. 设置项类型 / 默认值 / 可选材料与模型效果等常量；
 *   2. 共享多语言文案（工具栏通用词、设置面板全部字段）；
 *   3. 长度 / 体积 / 质量格式化与 localStorage 读写；
 *   4. 两个查看器都会用到的 Three.js 小工具（文字标签 Sprite、资源释放）。
 *
 * 各查看器自己的文案（工具栏项名称、属性弹窗字段等）留在各自文件里，与这里的
 * 共享文案合并后使用，避免把页面专属术语塞进公共层。
 */
import { useEffect, useState } from 'react';
import type { LucideIcon } from 'lucide-react';
import * as THREE from 'three';

/* ------------------------------------------------------------------ *
 *  类型与常量
 * ------------------------------------------------------------------ */

export type Lang = 'zh' | 'en';
export type UnitKey = 'mm' | 'm' | 'inch';
export type OriginMode = 'bbox' | 'model' | 'world';
export type ZoomCenter = 'scene' | 'mouse';
export type MenuMode = 'standard' | 'compact';
/** 测量标签的圆心距显示口径：d 圆心距、dmin 圆心距的最短距离、dmax 圆心距的最大距离。 */
export type CircleDisplay = 'd' | 'dmin' | 'dmax';
export type BBoxType = 'obb' | 'aabb';
/**
 * 模型效果。工具栏「模型效果」菜单只暴露 4 个新选项（透明 / 轮廓线 / 线框模式 / 无阴影），
 * 但旧版本持久化的 metal / plastic / matte 等取值仍要能通过校验，因此保留在类型里。
 */
export type EffectKey = 'standard' | 'metal' | 'plastic' | 'matte' | 'glass' | 'wire' | 'outline' | 'flat';
export type SectionAxis = 'x' | 'y' | 'z';

/** 工具图标：直接复用 lucide 的图标组件类型（size / strokeWidth / className 等均可传）。 */
export type ViewerIcon = LucideIcon;

/** 画布设置（设置面板里的全部字段）。 */
export interface ViewerSettings {
  background: string;
  modelColor: string;
  language: Lang;
  unit: UnitKey;
  /** 测量小数位：与设置面板一致，可选 2 / 3 / 4 / 5 位。 */
  decimals: 2 | 3 | 4 | 5;
  originMode: OriginMode;
  zoomCenter: ZoomCenter;
  menuMode: MenuMode;
  circleDisplay: CircleDisplay;
  bboxType: BBoxType;
  materialKey: string;
  effect: EffectKey;
}

export interface MaterialPreset {
  key: string;
  zh: string;
  en: string;
  /** 密度 g/cm³ */
  density: number;
}

/**
 * 预设材料（密度 g/cm³），用于按体积估算重量。
 * 清单与模型属性弹窗的「预设材料」下拉一致，设置面板与弹窗共用同一份 materialKey。
 */
export const MATERIALS: MaterialPreset[] = [
  { key: 'aluminum', zh: '铝合金(2.7g/cm³)', en: 'Aluminum (2.7 g/cm³)', density: 2.7 },
  { key: 'carbonSteel', zh: '碳钢(7.85g/cm³)', en: 'Carbon steel (7.85 g/cm³)', density: 7.85 },
  { key: 'stainlessSteel', zh: '不锈钢(7.93g/cm³)', en: 'Stainless steel (7.93 g/cm³)', density: 7.93 },
  { key: 'copper', zh: '铜材(8.9g/cm³)', en: 'Copper (8.9 g/cm³)', density: 8.9 },
  { key: 'brass', zh: '黄铜(8.5g/cm³)', en: 'Brass (8.5 g/cm³)', density: 8.5 },
  { key: 'abs', zh: '工程塑料(ABS)(1.05g/cm³)', en: 'Engineering plastic (ABS) (1.05 g/cm³)', density: 1.05 },
  { key: 'nylon', zh: '尼龙(PA12)(1.02g/cm³)', en: 'Nylon (PA12) (1.02 g/cm³)', density: 1.02 },
];

/** 旧版本存储过的材料 key → 现行 key：v1 的 steel（7.85 g/cm³）密度与碳钢一致，直接归到碳钢。 */
const LEGACY_MATERIAL_KEYS: Record<string, string> = {
  steel: 'carbonSteel',
};

export const DEFAULT_SETTINGS: ViewerSettings = {
  background: '#eef2f7',
  modelColor: '#d9e0ea',
  language: 'zh',
  unit: 'mm',
  decimals: 2,
  originMode: 'bbox',
  zoomCenter: 'scene',
  menuMode: 'standard',
  circleDisplay: 'd',
  bboxType: 'obb',
  materialKey: 'aluminum',
  effect: 'standard',
};

export const BACKGROUND_SWATCHES = ['#eef2f7', '#ffffff', '#f6efe3', '#dce9fb', '#cfe3fb', '#1f2937'];

/** 装配体「自由上色」调色板（打印风险画布颜色由分析结果决定，不使用此色板）。 */
export const PAINT_COLORS = ['#2f6bf0', '#e5484d', '#f59e0b', '#22a06b', '#8b5cf6', '#ec4899', '#111827', '#d9e0ea'];

/** 「模型效果」菜单选项（与参考截图一致：透明 / 轮廓线 / 线框模式 / 无阴影）。 */
export const EFFECT_OPTIONS: { key: EffectKey; zh: string; en: string }[] = [
  { key: 'glass', zh: '透明', en: 'Transparent' },
  { key: 'outline', zh: '轮廓线', en: 'Outline' },
  { key: 'wire', zh: '线框模式', en: 'Wireframe' },
  { key: 'flat', zh: '无阴影', en: 'No shading' },
];

/** 设置校验用的全量取值：包含菜单已下线的旧效果，避免旧持久化数据被误重置。 */
const ALL_EFFECT_KEYS: EffectKey[] = ['standard', 'metal', 'plastic', 'matte', 'glass', 'wire', 'outline', 'flat'];

/** 装配体页沿用 v1 的存储键，保持用户已保存的设置不丢。 */
export const ASSEMBLY_SETTINGS_STORAGE_KEY = 'osb.split.viewer.settings.v1';

/* ------------------------------------------------------------------ *
 *  共享多语言文案（工具栏通用词 + 设置面板 + 弹窗外壳）
 * ------------------------------------------------------------------ */

export const SHARED_STR = {
  zh: {
    home: '回到原点', rotate: '旋转', pan: '平移', measure: '测量 (M)', section: '剖切',
    rotateLeft: '向左旋转', rotateRight: '向右旋转',
    bbox: '包围盒', tree: '结构树', areaZoom: '局部放大', livePos: '实时位置', axes: '坐标轴',
    props: '模型属性', info: '基本信息', effect: '模型效果', hide: '显示/隐藏', shot: '截图',
    fullscreen: '全屏', exitFullscreen: '退出全屏',
    settings: '设置', collapse: '收起', expand: '展开', more: '更多', close: '关闭',
    share: '分享', shareCopied: '当前页面链接已复制到剪贴板', effectReset: '恢复标准效果',
    scrollLeft: '向左滚动查看其余工具', scrollRight: '向右滚动查看其余工具',
    settingsTitle: '设置', restoreDefaults: '恢复原始设置', basic: '基本设置', advanced: '高级设置',
    bgColor: '背景色', modelColor: '模型颜色', language: '语言切换', langZh: '中文（简体）', langEn: 'English',
    unit: '单位设置', unitMM: '公制单位(mm)', unitM: '公制单位(m)', unitInch: '英制单位(in)',
    decimals: '测量小数位', decimals2: '保留2位小数', decimals3: '保留3位小数',
    decimals4: '保留4位小数', decimals5: '保留5位小数',
    originMode: '原点模式切换', originBbox: '包围盒中心点', originModel: '模型原点', originWorld: '世界原点',
    zoomCenter: '缩放操作中心点设定', zoomScene: '场景为中心', zoomMouse: '鼠标位置',
    menuMode: '功能菜单自定义', menuStandard: '标准菜单', menuCompact: '精简菜单',
    circleDisplay: '圆心距显示默认值', circleD: 'd（圆心距）',
    circleDmin: 'dmin（圆心距的最短距离）', circleDmax: 'dmax（圆心距的最大距离）',
    bboxDefault: '默认包围盒子', obb: 'OBB', aabb: 'AABB',
    material: '预设材料', help: '帮助', version: '版本号',
    propsBasic: '基础属性', propsScene: '场景属性',
    propVolume: '体积', propArea: '表面积', propBbox: '包围盒', propBboxVolume: '包围盒体积', propWeight: '重量',
    propSolids: '实体数', propVertices: '顶点数', propLines: '线条数', propTriangles: '三角面数',
    materialTip: '重量按体积 × 材料密度估算，仅供选材与用料参考',
    copy: '复制', copied: '已复制',
    clearMeasure: '清除测量', sectionAxis: '剖切方向', sectionPos: '剖切位置', sectionOff: '关闭剖切',
    hintDefault: '拖拽旋转 · 滚轮缩放 · 右键平移',
    hintMeasure: '测量：依次点击模型上两点，Esc 取消当前测量',
    hintAreaZoom: '局部放大：在画布上框选要放大的区域',
    hintSection: '剖切：拖动滑块调整剖切位置',
    livePosTitle: '实时位置',
  },
  en: {
    home: 'Home', rotate: 'Rotate', pan: 'Pan', measure: 'Measure (M)', section: 'Section',
    rotateLeft: 'Rotate left', rotateRight: 'Rotate right',
    bbox: 'Bounding box', tree: 'Structure', areaZoom: 'Zoom area', livePos: 'Live position', axes: 'Axes',
    props: 'Model properties', info: 'Basic info', effect: 'Material effect', hide: 'Show / Hide', shot: 'Screenshot',
    fullscreen: 'Fullscreen', exitFullscreen: 'Exit fullscreen',
    settings: 'Settings', collapse: 'Collapse', expand: 'Expand', more: 'More', close: 'Close',
    share: 'Share', shareCopied: 'Page link copied to clipboard', effectReset: 'Reset to standard',
    scrollLeft: 'Scroll left for more tools', scrollRight: 'Scroll right for more tools',
    settingsTitle: 'Settings', restoreDefaults: 'Restore defaults', basic: 'Basic', advanced: 'Advanced',
    bgColor: 'Background', modelColor: 'Model color', language: 'Language', langZh: '中文（简体）', langEn: 'English',
    unit: 'Unit', unitMM: 'Metric (mm)', unitM: 'Metric (m)', unitInch: 'Imperial (in)',
    decimals: 'Decimals', decimals2: '2 decimals', decimals3: '3 decimals',
    decimals4: '4 decimals', decimals5: '5 decimals',
    originMode: 'Origin mode', originBbox: 'Bounding box center', originModel: 'Model origin', originWorld: 'World origin',
    zoomCenter: 'Zoom anchor', zoomScene: 'Scene center', zoomMouse: 'Mouse pointer',
    menuMode: 'Toolbar style', menuStandard: 'Standard', menuCompact: 'Compact',
    circleDisplay: 'Center-distance display', circleD: 'd (center distance)',
    circleDmin: 'dmin (shortest distance between circles)', circleDmax: 'dmax (longest distance between circles)',
    bboxDefault: 'Default bounding box', obb: 'OBB', aabb: 'AABB',
    material: 'Material preset', help: 'Help', version: 'Version',
    propsBasic: 'Basic properties', propsScene: 'Scene properties',
    propVolume: 'Volume', propArea: 'Surface area', propBbox: 'Bounding box', propBboxVolume: 'Bounding box volume', propWeight: 'Weight',
    propSolids: 'Solids', propVertices: 'Vertices', propLines: 'Lines', propTriangles: 'Triangles',
    materialTip: 'Weight = volume × material density, for reference only',
    copy: 'Copy', copied: 'Copied',
    clearMeasure: 'Clear measurements', sectionAxis: 'Section axis', sectionPos: 'Section position', sectionOff: 'Disable section',
    hintDefault: 'Drag to rotate · wheel to zoom · right-drag to pan',
    hintMeasure: 'Measure: click two points on the model; Esc cancels the pending point',
    hintAreaZoom: 'Zoom area: drag a rectangle on the canvas',
    hintSection: 'Section: drag the slider to change the cut position',
    livePosTitle: 'Position',
  },
} as const;

export type SharedStrKey = keyof typeof SHARED_STR.zh;

/** 查看器通用文案：key 至少包含共享键，具体查看器可扩展自己的键。 */
export type ViewerTranslate<K extends string = SharedStrKey> = (key: K) => string;

/* ------------------------------------------------------------------ *
 *  纯工具函数：设置读写 / 单位格式化
 * ------------------------------------------------------------------ */

export function cloneSettings(s: ViewerSettings): ViewerSettings {
  return { ...s };
}

/** 从 localStorage 读取设置并与默认值合并（字段类型不合法时回退默认值）。 */
export function loadSettings(storageKey: string = ASSEMBLY_SETTINGS_STORAGE_KEY): ViewerSettings {
  try {
    const raw = window.localStorage.getItem(storageKey);
    if (!raw) return cloneSettings(DEFAULT_SETTINGS);
    const parsed = JSON.parse(raw) as Partial<ViewerSettings>;
    const merged = { ...DEFAULT_SETTINGS, ...parsed };
    if (merged.language !== 'zh' && merged.language !== 'en') merged.language = 'zh';
    if (!['mm', 'm', 'inch'].includes(merged.unit)) merged.unit = 'mm';
    // 旧版本存的 1 位小数已下线，统一回落到默认 2 位。
    if (![2, 3, 4, 5].includes(merged.decimals)) merged.decimals = 2;
    if (!['bbox', 'model', 'world'].includes(merged.originMode)) merged.originMode = 'bbox';
    if (!['scene', 'mouse'].includes(merged.zoomCenter)) merged.zoomCenter = 'scene';
    if (!['standard', 'compact'].includes(merged.menuMode)) merged.menuMode = 'standard';
    // 旧版本的 r / D 选项已替换为 dmin / dmax，旧值回落到默认 d。
    if (!['d', 'dmin', 'dmax'].includes(merged.circleDisplay)) merged.circleDisplay = 'd';
    if (!['obb', 'aabb'].includes(merged.bboxType)) merged.bboxType = 'aabb';
    if (!ALL_EFFECT_KEYS.includes(merged.effect)) merged.effect = 'standard';
    if (typeof merged.materialKey === 'string' && LEGACY_MATERIAL_KEYS[merged.materialKey]) {
      merged.materialKey = LEGACY_MATERIAL_KEYS[merged.materialKey];
    }
    if (!MATERIALS.some((m) => m.key === merged.materialKey)) merged.materialKey = 'aluminum';
    return merged;
  } catch {
    return cloneSettings(DEFAULT_SETTINGS);
  }
}

/**
 * 查看器设置状态：初始化读取 localStorage，变更时写回；读写失败（隐私模式）时仅在本次会话生效。
 * 两个查看器使用各自的存储键，互不影响。
 */
export function useViewerSettings(storageKey: string) {
  const [settings, setSettings] = useState<ViewerSettings>(() => loadSettings(storageKey));
  useEffect(() => {
    try {
      window.localStorage.setItem(storageKey, JSON.stringify(settings));
    } catch {
      /* localStorage 不可用（隐私模式）时忽略，设置仅在本次会话生效 */
    }
  }, [settings, storageKey]);
  return [settings, setSettings] as const;
}

export function unitFactor(unit: UnitKey): number {
  if (unit === 'm') return 0.001;
  if (unit === 'inch') return 1 / 25.4;
  return 1;
}

export function unitLabel(unit: UnitKey): string {
  return unit === 'm' ? 'm' : unit === 'inch' ? 'in' : 'mm';
}

/** 把模型坐标（mm）格式化为当前单位与小数位。 */
export function formatLen(mm: number, settings: ViewerSettings): string {
  return (mm * unitFactor(settings.unit)).toFixed(settings.decimals);
}

/** 体积（mm³）格式化：按当前单位显示 mm³ / cm³ / in³，保留 2 位。 */
export function formatVolume(mm3: number, unit: UnitKey): string {
  if (unit === 'inch') return `${(mm3 / 25.4 ** 3).toFixed(2)} in³`;
  if (unit === 'm') return `${(mm3 / 1e9).toFixed(4)} m³`;
  return mm3 >= 1000 ? `${(mm3 / 1000).toFixed(2)} cm³` : `${mm3.toFixed(2)} mm³`;
}

/** 质量（mm³ × 密度 g/cm³）：自动 g / kg。 */
export function formatMass(mm3: number, density: number): string {
  const grams = (mm3 / 1000) * density;
  if (!Number.isFinite(grams) || grams <= 0) return '—';
  if (grams >= 1000) return `${(grams / 1000).toFixed(2)} kg`;
  return `${grams.toFixed(grams >= 10 ? 1 : 2)} g`;
}

/* ------------------------------------------------------------------ *
 *  Three.js 小工具
 * ------------------------------------------------------------------ */

/** 生成带文字的 Sprite 标签（测量距离等），会随相机缩放保持屏幕可读尺寸。 */
export function makeLabelSprite(text: string, worldHeight: number): THREE.Sprite {
  const canvas = document.createElement('canvas');
  const ctx = canvas.getContext('2d');
  const font = '600 44px -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif';
  if (!ctx) {
    const mat = new THREE.SpriteMaterial({ color: 0xffffff });
    return new THREE.Sprite(mat);
  }
  ctx.font = font;
  const textWidth = Math.ceil(ctx.measureText(text).width);
  const padX = 24;
  const height = 76;
  canvas.width = textWidth + padX * 2;
  canvas.height = height;
  ctx.font = font;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  // 圆角深色底 + 白字，与 Apple 风格界面一致。
  const r = 20;
  const w = canvas.width;
  const h = canvas.height;
  ctx.beginPath();
  ctx.moveTo(r, 0);
  ctx.arcTo(w, 0, w, h, r);
  ctx.arcTo(w, h, 0, h, r);
  ctx.arcTo(0, h, 0, 0, r);
  ctx.arcTo(0, 0, w, 0, r);
  ctx.closePath();
  ctx.fillStyle = 'rgba(15, 23, 42, 0.86)';
  ctx.fill();
  ctx.fillStyle = '#ffffff';
  ctx.fillText(text, w / 2, h / 2 + 2);
  const texture = new THREE.CanvasTexture(canvas);
  texture.colorSpace = THREE.SRGBColorSpace;
  texture.minFilter = THREE.LinearFilter;
  texture.needsUpdate = true;
  const material = new THREE.SpriteMaterial({ map: texture, transparent: true, depthTest: false });
  const sprite = new THREE.Sprite(material);
  sprite.scale.set(worldHeight * (w / h), worldHeight, 1);
  sprite.renderOrder = 999;
  return sprite;
}

/** 释放一个材质及其贴图。 */
export function disposeMaterial(mat: THREE.Material): void {
  const anyMat = mat as THREE.MeshStandardMaterial & { map?: THREE.Texture | null };
  if (anyMat.map) anyMat.map.dispose();
  mat.dispose();
}

/** 释放一个 Object3D 子树里的几何体 / 材质 / 贴图。 */
export function disposeObject(root: THREE.Object3D): void {
  root.traverse((node) => {
    const anyNode = node as THREE.Mesh;
    if (anyNode.geometry) anyNode.geometry.dispose();
    const mat = anyNode.material as THREE.Material | THREE.Material[] | undefined;
    if (Array.isArray(mat)) mat.forEach((m) => disposeMaterial(m));
    else if (mat) disposeMaterial(mat);
  });
}

import path from 'node:path';

/**
 * 输入格式清单（与 Go 版 go-backend/internal/engine/formats.go 保持完全一致）。
 * builtin=true 的格式由本机内置引擎完成转换；其余需本机授权桥接引擎。
 * viewEngine 描述查看器采用的解码链路，与 builtin 相互独立：
 *   browser / canvas 由浏览器直读；occt / ifc 由本机内核解析；bridge / external 需本机授权工具。
 * bridgeInput 是传给 DATKIT CrossManager 的输入格式名（以实际安装版本的格式列表为准）。
 */
export const FORMATS = [
  {
    key: 'STEP', label: 'STEP', name: 'STEP / STP 模型', exts: ['step', 'stp'],
    builtin: true, bridgeInput: 'STEP',
    note: '内置 OpenCascade 读取并按 STEP AP214 规范化写出',
    viewEngine: 'occt', viewMode: '3d', viewNote: '本机 OpenCascade 读取并三角化，以三维网格预览',
  },
  {
    key: 'STL', label: 'STL', name: 'STL 三角网格', exts: ['stl'],
    builtin: true, bridgeInput: 'STL',
    note: '内置网格转 B-Rep 引擎，单文件上限 200 MB',
    viewEngine: 'browser', viewMode: '3d', viewNote: '浏览器本地直接解析并渲染三维网格',
  },
  {
    key: 'OBJ', label: 'OBJ', name: 'OBJ 网格模型', exts: ['obj'],
    builtin: false, bridgeInput: 'OBJ',
    note: '浏览器可直接查看；转 STEP 需要桥接引擎',
    viewEngine: 'browser', viewMode: '3d', viewNote: '浏览器本地直接解析 OBJ 网格；附带 .mtl 时一并读取',
  },
  {
    key: '3MF', label: '3MF', name: '3MF 增材制造模型', exts: ['3mf'],
    builtin: false, bridgeInput: '3MF',
    note: '浏览器可直接查看；转 STEP 需要桥接引擎',
    viewEngine: 'browser', viewMode: '3d', viewNote: '浏览器本地解包 ZIP/3MF 并渲染三维网格与材质',
  },
  {
    key: 'PLY', label: 'PLY', name: 'PLY 点云 / 网格', exts: ['ply'],
    builtin: false, bridgeInput: 'PLY',
    note: '浏览器可直接查看；转 STEP 需要桥接引擎',
    viewEngine: 'browser', viewMode: '3d', viewNote: '浏览器本地直接解析 PLY 网格或点云',
  },
  {
    key: 'GLB', label: 'GLB', name: 'GLB 二进制 glTF', exts: ['glb'],
    builtin: false, bridgeInput: 'GLTF',
    note: '浏览器可直接查看；转 STEP 需要桥接引擎',
    viewEngine: 'browser', viewMode: '3d', viewNote: '浏览器本地解析 glTF 2.0 二进制场景',
  },
  {
    key: 'IGES', label: 'IGES', name: 'IGES / IGS 曲面', exts: ['igs', 'iges'],
    builtin: true, bridgeInput: 'IGES',
    note: '内置 OpenCascade IGES 读取引擎',
    viewEngine: 'occt', viewMode: '3d', viewNote: '本机 OpenCascade 读取并三角化，以三维网格预览',
  },
  {
    key: 'X_T', label: 'X_T', name: 'Parasolid 模型', exts: ['x_t'],
    builtin: false, bridgeInput: 'PARASOLID',
    note: '需要桥接引擎（如 CrossManager Advanced）',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '无开源解码器；需本机授权桥接引擎转 STEP 后预览',
  },
  {
    key: 'JT', label: 'JT', name: 'JT 轻量化模型', exts: ['jt'],
    builtin: false, bridgeInput: 'JT',
    note: '需要桥接引擎（如 CrossManager Advanced）',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '无开源解码器；需本机授权桥接引擎转 STEP 后预览',
  },
  {
    key: 'SAT', label: 'SAT', name: 'ACIS 实体模型', exts: ['sat'],
    builtin: false, bridgeInput: 'ACIS',
    note: '需要桥接引擎（如 CrossManager Advanced）',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '无开源解码器；需本机授权桥接引擎转 STEP 后预览',
  },
  // 3DM 在默认 Go 后端已由 openNURBS 内置解码（见 formats.go）；Node 回退后端不含该 C++ 依赖，
  // 因此这里如实标 builtin=false / bridge，由 capabilities 按当前后端下发，避免虚假承诺。
  {
    key: '3DM', label: '3DM', name: 'Rhino 3DM 模型', exts: ['3dm'],
    builtin: false, bridgeInput: 'RHINO',
    note: '需要桥接引擎（如 CrossManager Advanced，需支持 Rhino 3DM）',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '需本机授权桥接引擎或 openNURBS 解码器转 STEP 后预览',
  },
  {
    key: 'GLTF', label: 'GLTF', name: 'glTF 场景', exts: ['gltf'],
    builtin: false, bridgeInput: 'GLTF',
    note: '浏览器可直接查看；转 STEP 需要桥接引擎',
    viewEngine: 'browser', viewMode: '3d', viewNote: '浏览器本地解析 glTF 2.0 场景；外链贴图不会向网络请求',
  },
  {
    key: 'PRT', label: 'PRT', name: 'Creo / NX 零件', exts: ['prt'],
    builtin: false, bridgeInput: 'CREO',
    note: '需要桥接引擎；可用 CX_BRIDGE_PRT_FORMAT 指定 CREO 或 UNIGRAPHICS',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '无开源解码器；需本机授权桥接引擎转 STEP 后预览',
  },
  {
    key: 'SLDPRT', label: 'SLDPRT', name: 'SolidWorks 零件', exts: ['sldprt'],
    builtin: false, bridgeInput: 'SOLIDWORKS',
    note: '需要桥接引擎（如 CrossManager Advanced）',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '无开源解码器；需本机授权桥接引擎转 STEP 后预览',
  },
  {
    key: 'SLDASM', label: 'SLDASM', name: 'SolidWorks 装配体', exts: ['sldasm'],
    builtin: false, bridgeInput: 'SOLIDWORKS',
    note: '需要桥接引擎；装配层级是否保留取决于引擎与配置',
    viewEngine: 'bridge', viewMode: '3d', viewNote: '无开源解码器；需本机授权桥接引擎转 STEP 后预览',
  },
  {
    key: 'IFC', label: 'IFC', name: 'IFC 建筑信息模型', exts: ['ifc'],
    builtin: false, bridgeInput: 'IFC',
    note: '查看器内置轻量 IFC 几何解析；转 STEP 需要桥接引擎',
    viewEngine: 'ifc', viewMode: '3d', viewNote: '本机解析 IFC-SPF 中的三角化 / 面片几何并预览',
  },
  {
    key: 'DWG', label: 'DWG', name: 'DWG 二维图纸', exts: ['dwg'],
    builtin: false, bridgeInput: 'DWG',
    note: '需要本机外部 DWG 解码器（ODA / LibreDWG）',
    viewEngine: 'external', viewMode: '2d', viewNote: '二进制专有格式；需配置 CX_DWG_CONVERTER_CMD 转为 DXF 后查看',
  },
  {
    key: 'DXF', label: 'DXF', name: 'DXF 二维图纸', exts: ['dxf'],
    builtin: false, bridgeInput: 'DXF',
    note: '浏览器可直接查看二维图纸；转 STEP 需要桥接引擎',
    viewEngine: 'canvas', viewMode: '2d', viewNote: '浏览器本地解析 DXF 图元，以二维图纸视图渲染',
  },
];

const EXT_TO_FORMAT = new Map();
for (const format of FORMATS) {
  for (const ext of format.exts) EXT_TO_FORMAT.set(ext, format);
}

/** 返回文件扩展名（不含点，小写）。 */
export function extOf(filename) {
  return path.extname(String(filename || '')).replace(/^\./, '').toLowerCase();
}

/** 按扩展名查找格式定义，不支持则返回 null。 */
export function formatForFilename(filename) {
  return EXT_TO_FORMAT.get(extOf(filename)) || null;
}

/** 前端使用的精简格式表（不暴露内部路径与桥接代码）。 */
export function publicFormats() {
  return FORMATS.map((format) => ({
    key: format.key,
    label: format.label,
    name: format.name,
    exts: [...format.exts],
    builtin: format.builtin,
    note: format.note,
    viewEngine: format.viewEngine,
    viewMode: format.viewMode,
    viewNote: format.viewNote,
  }));
}

/** 所有允许的扩展名（用于前端 accept 属性）。 */
export const ALLOWED_EXTS = FORMATS.flatMap((format) => format.exts);

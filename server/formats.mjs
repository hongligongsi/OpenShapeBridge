import path from 'node:path';

/**
 * 输入格式清单（全部输出 .stp / STEP AP214）。
 * builtin=true 的格式由本机内置引擎完成；其余原生 CAD 格式需要接入已授权的桥接引擎。
 * bridgeInput 是传给 DATKIT CrossManager 的输入格式名（以实际安装版本的格式列表为准）。
 */
export const FORMATS = [
  {
    key: 'STL',
    label: 'STL',
    name: 'STL 三角网格',
    exts: ['stl'],
    builtin: true,
    bridgeInput: 'STL',
    note: '内置网格转 B-Rep 引擎，单文件上限 100 MB',
  },
  {
    key: 'SLDPRT',
    label: 'SLDPRT',
    name: 'SolidWorks 零件',
    exts: ['sldprt'],
    builtin: false,
    bridgeInput: 'SOLIDWORKS',
    note: '需要桥接引擎（如 CrossManager Advanced）',
  },
  {
    key: 'SLDASM',
    label: 'SLDASM',
    name: 'SolidWorks 装配体',
    exts: ['sldasm'],
    builtin: false,
    bridgeInput: 'SOLIDWORKS',
    note: '需要桥接引擎；装配层级是否保留取决于引擎与配置',
  },
  {
    key: 'PRT',
    label: 'PRT',
    name: 'Creo / NX 零件',
    exts: ['prt'],
    builtin: false,
    bridgeInput: 'CREO',
    note: '需要桥接引擎；可用 CX_BRIDGE_PRT_FORMAT 指定 CREO 或 UNIGRAPHICS',
  },
  {
    key: 'IGES',
    label: 'IGES',
    name: 'IGES 曲面',
    exts: ['igs', 'iges'],
    builtin: true,
    bridgeInput: 'IGES',
    note: '内置 OpenCascade IGES 读取引擎',
  },
  {
    key: 'X_T',
    label: 'X_T',
    name: 'Parasolid 模型',
    exts: ['x_t'],
    builtin: false,
    bridgeInput: 'PARASOLID',
    note: '需要桥接引擎（如 CrossManager Advanced）',
  },
  {
    key: 'JT',
    label: 'JT',
    name: 'JT 轻量化模型',
    exts: ['jt'],
    builtin: false,
    bridgeInput: 'JT',
    note: '需要桥接引擎（如 CrossManager Advanced）',
  },
  {
    key: 'SAT',
    label: 'SAT',
    name: 'ACIS 实体模型',
    exts: ['sat'],
    builtin: false,
    bridgeInput: 'ACIS',
    note: '需要桥接引擎（如 CrossManager Advanced）',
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

/** 前端使用的精简格式表（不暴露内部路径）。 */
export function publicFormats() {
  return FORMATS.map((format) => ({
    key: format.key,
    label: format.label,
    name: format.name,
    exts: [...format.exts],
    builtin: format.builtin,
    note: format.note,
  }));
}

/** 所有允许的扩展名（用于前端 accept 属性）。 */
export const ALLOWED_EXTS = FORMATS.flatMap((format) => format.exts);

import { ConversionError } from './engine/errors.mjs';

/**
 * STL 坐标单位假设 → 输出 STEP 的毫米换算系数。
 *
 * STL 文件本身不携带可靠的单位信息，因此这里让用户显式声明「STL 中 1 个坐标单位代表什么」，
 * 并在写出 STEP 时统一换算为毫米（SI_UNIT(.MILLI.,.METRE.)），
 * 使下游 CAD 软件打开后得到正确的物理尺寸，同时保持 STEP 单位定义简单、通用。
 */
export const UNITS = Object.freeze({
  mm: { key: 'mm', label: '毫米 (mm)', scaleToMm: 1 },
  cm: { key: 'cm', label: '厘米 (cm)', scaleToMm: 10 },
  m: { key: 'm', label: '米 (m)', scaleToMm: 1000 },
  in: { key: 'in', label: '英寸 (in)', scaleToMm: 25.4 },
});

export const DEFAULT_UNIT = 'mm';
export const OUTPUT_UNIT = 'mm';

/** 校验并解析单位参数；非法值直接抛出可展示的错误。 */
export function resolveUnit(value) {
  if (value === undefined || value === null || value === '') return UNITS[DEFAULT_UNIT];
  const key = String(value).toLowerCase();
  const unit = UNITS[key];
  if (!unit) {
    throw new ConversionError('E_UNIT_INVALID', `不支持的单位「${value}」。`, {
      status: 400,
      hint: `可选单位：${Object.keys(UNITS).join(' / ')}；默认毫米 (mm)。`,
    });
  }
  return unit;
}

/** 供 /api/capabilities 使用的单位清单。 */
export function publicUnits() {
  return Object.values(UNITS).map((unit) => ({ ...unit }));
}

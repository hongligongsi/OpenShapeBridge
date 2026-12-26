import { Check, Info, LockKeyhole } from 'lucide-react';
import type { OutputFormatInfo, OutputFormatKey } from '../types';

/**
 * OutputFormatPicker 的属性。
 *   - formats：后端声明的输出格式（来自 capabilities.outputFormats），顺序即展示顺序。
 *   - value：当前选中的格式 Key（受控组件）。
 *   - onChange：用户点选另一张卡片时的回调；实际状态由 Workbench 持有。
 *   - bridgeConfigured：桥接引擎是否已接入。决定底部提示是「需授权桥接」还是只显示格式说明。
 *   - onBridgeGuide：点击「桥接指引」链接时的回调，由 Workbench 打开 BridgeGuideDialog。
 */
interface OutputFormatPickerProps {
  /** 后端声明的输出格式，顺序即展示顺序。 */
  formats: OutputFormatInfo[];
  value: OutputFormatKey;
  onChange: (key: OutputFormatKey) => void;
  bridgeConfigured: boolean;
  onBridgeGuide: () => void;
}

/**
 * 彩色图标里的短标识，保持卡片在窄屏下也有清晰的格式识别度。
 * 键是 OutputFormatKey，所以新增输出格式时 TypeScript 会强制在这里加一项。
 * IGES 显示为 "IGS" 是因为三个字母在方形图标里比四个更整齐。
 */
const ICON_TEXT: Record<OutputFormatKey, string> = {
  STP: 'STP',
  STL: 'STL',
  X_T: 'X_T',
  IGES: 'IGS',
  SAT: 'SAT',
  WRL: 'WRL',
  C4D: 'C4D',
  DXF: 'DXF',
  '3DM': '3DM',
};

/**
 * 输出格式选择区：按参考图做 2 行卡片网格，全部格式都可点选。
 * 内置格式直接写出；商业专有格式选中后如实提示需授权桥接，不伪装成已支持。
 *
 * 为什么需桥接的格式也可以点选（而不是禁用）：用户可能已经配好了桥接引擎，或者想先看看需要什么。
 * 选中后底部会明确写出「本机尚未接入桥接引擎，提交后会明确提示失败」——
 * 不在这里阻止，而是在真正提交时由服务端以 E_BRIDGE_REQUIRED 拒绝，保证不会生成错误文件。
 *
 * 可访问性：外层 role="radiogroup"，每张卡片 role="radio" + aria-checked，读屏软件把它当作单选组。
 */
export function OutputFormatPicker({
  formats,
  value,
  onChange,
  bridgeConfigured,
  onBridgeGuide,
}: OutputFormatPickerProps) {
  if (formats.length === 0) return null;
  // value 不在列表里时（理论上不该发生）回落到第一个格式，保证 current 不为 undefined。
  const current = formats.find((item) => item.key === value) || formats[0];
  const needsBridge = current.status === 'bridge-required';
  const builtinCount = formats.filter((item) => item.status === 'ready').length;

  return (
    <section className="output-picker" aria-label="选择输出格式">
      <header className="output-picker__head">
        <div className="output-picker__title-wrap">
          <h2 className="output-picker__title">选择输出格式</h2>
          <span className="output-picker__count">
            {builtinCount} 种内置直接输出 · {formats.length - builtinCount} 种需授权桥接
          </span>
        </div>
        <span className="output-picker__selected">当前：转换为 {current.label}</span>
      </header>

      <div className="output-picker__grid" role="radiogroup" aria-label="目标输出格式">
        {formats.map((format) => {
          const selected = format.key === current.key;
          const bridgeOnly = format.status === 'bridge-required';
          return (
            <button
              key={format.key}
              type="button"
              role="radio"
              aria-checked={selected}
              title={format.note}
              className={`of-card ${selected ? 'is-selected' : ''} ${bridgeOnly ? 'is-bridge' : ''}`}
              onClick={() => onChange(format.key)}
              data-testid={`output-format-${format.key}`}
            >
              <span className={`of-card__icon of-card__icon--${format.key.toLowerCase()}`} aria-hidden="true">
                {ICON_TEXT[format.key] || format.label}
              </span>
              <span className="of-card__label">转换为 {format.label}</span>
              {selected ? (
                <span className="of-card__check" aria-hidden="true"><Check size={11} strokeWidth={3} /></span>
              ) : null}
              {format.badge ? (
                <span className={`of-card__badge ${bridgeOnly ? 'of-card__badge--bridge' : ''}`}>
                  {format.badge}
                </span>
              ) : null}
            </button>
          );
        })}
      </div>

      <div className={`output-picker__note ${needsBridge ? 'is-warn' : ''}`}>
        {needsBridge ? <LockKeyhole size={14} /> : <Info size={14} />}
        <span>
          <strong>{current.name}</strong>：{current.note}
          {needsBridge && !bridgeConfigured
            ? ' 本机尚未接入桥接引擎，提交后会明确提示失败并给出接入指引，不会生成错误文件。'
            : ''}
        </span>
        {needsBridge ? (
          <button type="button" className="output-picker__link" onClick={onBridgeGuide}>桥接指引</button>
        ) : null}
      </div>
    </section>
  );
}

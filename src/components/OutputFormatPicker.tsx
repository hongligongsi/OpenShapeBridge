import { Check, Info, LockKeyhole } from 'lucide-react';
import type { OutputFormatInfo, OutputFormatKey } from '../types';

interface OutputFormatPickerProps {
  /** 后端声明的输出格式，顺序即展示顺序。 */
  formats: OutputFormatInfo[];
  value: OutputFormatKey;
  onChange: (key: OutputFormatKey) => void;
  bridgeConfigured: boolean;
  onBridgeGuide: () => void;
}

/** 彩色图标里的短标识，保持卡片在窄屏下也有清晰的格式识别度。 */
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
 */
export function OutputFormatPicker({
  formats,
  value,
  onChange,
  bridgeConfigured,
  onBridgeGuide,
}: OutputFormatPickerProps) {
  if (formats.length === 0) return null;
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

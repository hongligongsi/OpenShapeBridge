import { formatTone } from '../lib/format';

/** 已知格式键：徽标优先显示规范简称（例如 IGES 而不是扩展名 IGS），保证列表整齐可辨。 */
const KNOWN_KEYS = new Set(['STL', 'SLDPRT', 'SLDASM', 'PRT', 'IGES', 'STEP', 'X_T', 'JT', 'SAT', '3DM']);

/** 彩色格式徽标：用首字母色块代替通用文件图标，让 SLDPRT / IGES / X_T 一眼可辨。 */
export function FormatBadge({ formatKey, label, size = 'md' }: { formatKey: string; label: string; size?: 'sm' | 'md' | 'lg' }) {
  const base = KNOWN_KEYS.has(formatKey) ? formatKey : (label.split(/[\s/]+/)[0] || label);
  const text = base.length > 6 ? base.slice(0, 6) : base;
  const fontClass = text.length >= 5 ? 'is-long' : text.length >= 4 ? 'is-medium' : '';
  return (
    <span className={`format-badge format-badge--${size} ${fontClass}`} data-tone={formatTone(formatKey)} aria-label={`${label} 格式`}>
      <span>{text}</span>
    </span>
  );
}

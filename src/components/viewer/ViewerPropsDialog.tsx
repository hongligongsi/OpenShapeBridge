/**
 * ViewerPropsDialog —— 「模型属性」弹窗内容（装配体拆分 / 打印风险分析共用）。
 *
 * 布局对齐参考截图，分两组：
 *   基础属性：体积 / 表面积 / 包围盒 / 包围盒体积 / 预设材料 / 重量
 *   场景属性：实体数 / 顶点数 / 线条数 / 三角面数
 *
 * 约定：
 *   - 基础属性的数值右侧带复制按钮，点击写入剪贴板（复制内容含单位）。
 *   - 「预设材料」与设置面板绑定同一个 settings.materialKey，切换后重量立即重算并按设置持久化。
 *   - 体积 / 表面积 / 包围盒随设置里的单位与小数位换算；单位与数值之间不留空格，与截图一致。
 */
import { useEffect, useRef, useState } from 'react';
import { Check, Copy, HelpCircle } from 'lucide-react';
import { MATERIALS, formatLen, formatMass, unitLabel } from './viewerShared';
import type { ViewerSettings, ViewerTranslate } from './viewerShared';

/** 本组件用到的共享文案 key。 */
type PropsKey =
  | 'propsBasic' | 'propsScene'
  | 'propVolume' | 'propArea' | 'propBbox' | 'propBboxVolume' | 'propWeight'
  | 'propSolids' | 'propVertices' | 'propLines' | 'propTriangles'
  | 'material' | 'materialTip' | 'copy' | 'copied';

/** 弹窗展示所需的模型统计（两个查看器各自从场景 / 分析结果里取值传入）。 */
export interface ViewerPropsStats {
  /** 总体积（mm³）；为 0 表示暂无体积数据。 */
  volumeMM3: number;
  /** 总表面积（mm²）。 */
  areaMM2: number;
  /** 包围盒尺寸（mm，模型原始坐标轴长）。 */
  dims?: [number, number, number];
  /** 实体 / 模型数量。 */
  solids: number;
  vertices: number;
  /** 画布中的线条数（纯三角网格场景为 0）。 */
  lines: number;
  triangles: number;
}

export interface ViewerPropsDialogProps {
  settings: ViewerSettings;
  onChange: <K extends keyof ViewerSettings>(key: K, value: ViewerSettings[K]) => void;
  stats: ViewerPropsStats;
  t: ViewerTranslate<PropsKey>;
}

/** 立方英寸对应的 mm³ 换算系数。 */
const MM3_PER_IN3 = 25.4 ** 3;
const MM2_PER_IN2 = 25.4 ** 2;

/** 体积文案：按单位换算，数值与单位之间不留空格（如 679695.40mm³）。 */
function volumeText(mm3: number, unit: ViewerSettings['unit']): string {
  if (!Number.isFinite(mm3) || mm3 <= 0) return '—';
  if (unit === 'm') return `${(mm3 / 1e9).toFixed(4)}m³`;
  if (unit === 'inch') return `${(mm3 / MM3_PER_IN3).toFixed(2)}in³`;
  return `${mm3.toFixed(2)}mm³`;
}

/** 表面积文案：按单位换算，保留 2 位小数。 */
function areaText(mm2: number, unit: ViewerSettings['unit']): string {
  if (!Number.isFinite(mm2) || mm2 <= 0) return '—';
  if (unit === 'm') return `${(mm2 / 1e6).toFixed(4)}m²`;
  if (unit === 'inch') return `${(mm2 / MM2_PER_IN2).toFixed(2)}in²`;
  return `${mm2.toFixed(2)}mm²`;
}

/** 包围盒文案：长*宽*高 + 单位（如 128.37*142.97*148.01mm）。 */
function dimsText(dims: [number, number, number], settings: ViewerSettings): string {
  return `${formatLen(dims[0], settings)}*${formatLen(dims[1], settings)}*${formatLen(dims[2], settings)}${unitLabel(settings.unit)}`;
}

/** 写入剪贴板：优先 Clipboard API，非安全上下文回退到临时 textarea + execCommand。 */
async function writeClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    /* 权限被拒或非安全上下文时走下方回退 */
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.top = '0';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

/** 数值行右侧的复制按钮：复制成功后短暂变成对勾。 */
function CopyButton({ value, t }: { value: string; t: ViewerPropsDialogProps['t'] }) {
  const [done, setDone] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => () => {
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
  }, []);

  const handleCopy = async () => {
    const ok = await writeClipboard(value);
    if (!ok) return;
    setDone(true);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setDone(false), 1400);
  };

  return (
    <button
      type="button"
      className={`av-copy-btn ${done ? 'is-done' : ''}`}
      onClick={handleCopy}
      title={done ? t('copied') : t('copy')}
      aria-label={done ? t('copied') : t('copy')}
    >
      {done ? <Check size={13} /> : <Copy size={13} />}
    </button>
  );
}

/** 可复制的数值行：标签 / 数值 / 复制按钮。 */
function CopyRow({
  label, value, copyValue, t,
}: {
  label: string;
  value: string;
  copyValue?: string;
  t: ViewerPropsDialogProps['t'];
}) {
  return (
    <div className="av-props__row">
      <span className="av-props__label">{label}</span>
      <span className="av-props__val">{value}</span>
      {copyValue ? <CopyButton value={copyValue} t={t} /> : <span className="av-copy-btn" aria-hidden="true" />}
    </div>
  );
}

/** 只读数值行（场景属性用，无复制按钮）。 */
function PlainRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="av-props__row av-props__row--plain">
      <span className="av-props__label">{label}</span>
      <span className="av-props__val">{value}</span>
    </div>
  );
}

export function ViewerPropsDialog({ settings, onChange, stats, t }: ViewerPropsDialogProps) {
  const material = MATERIALS.find((m) => m.key === settings.materialKey) ?? MATERIALS[0];
  const dims = stats.dims;
  const bboxVolume = dims ? dims[0] * dims[1] * dims[2] : 0;

  const volumeValue = volumeText(stats.volumeMM3, settings.unit);
  const areaValue = areaText(stats.areaMM2, settings.unit);
  const dimsValue = dims ? dimsText(dims, settings) : '—';
  const bboxVolumeValue = volumeText(bboxVolume, settings.unit);
  const weightValue = stats.volumeMM3 > 0 ? formatMass(stats.volumeMM3, material.density) : '—';

  // 只有真实存在的数值才给复制按钮（缺口用 '—' 时不复制）。
  const copy = (value: string) => (value === '—' ? undefined : value);

  return (
    <div className="av-props">
      <section className="av-props__section">
        <h4 className="av-props__title">{t('propsBasic')}</h4>
        <CopyRow label={t('propVolume')} value={volumeValue} copyValue={copy(volumeValue)} t={t} />
        <CopyRow label={t('propArea')} value={areaValue} copyValue={copy(areaValue)} t={t} />
        <CopyRow label={t('propBbox')} value={dimsValue} copyValue={copy(dimsValue)} t={t} />
        <CopyRow label={t('propBboxVolume')} value={bboxVolumeValue} copyValue={copy(bboxVolumeValue)} t={t} />
        <div className="av-props__row av-props__row--material">
          <span className="av-props__label">
            {t('material')}
            <span className="av-props__help" title={t('materialTip')} aria-label={t('materialTip')}>
              <HelpCircle size={12} />
            </span>
          </span>
          <select
            className="av-props__select"
            value={settings.materialKey}
            onChange={(ev) => onChange('materialKey', ev.target.value)}
            aria-label={t('material')}
          >
            {MATERIALS.map((m) => (
              <option key={m.key} value={m.key}>{settings.language === 'en' ? m.en : m.zh}</option>
            ))}
          </select>
        </div>
        <CopyRow label={t('propWeight')} value={weightValue} copyValue={copy(weightValue)} t={t} />
      </section>

      <section className="av-props__section">
        <h4 className="av-props__title">{t('propsScene')}</h4>
        <PlainRow label={t('propSolids')} value={String(stats.solids)} />
        <PlainRow label={t('propVertices')} value={String(stats.vertices)} />
        <PlainRow label={t('propLines')} value={String(stats.lines)} />
        <PlainRow label={t('propTriangles')} value={String(stats.triangles)} />
      </section>
    </div>
  );
}

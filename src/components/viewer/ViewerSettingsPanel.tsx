/**
 * ViewerSettingsPanel —— 查看器右侧设置面板（装配体拆分 / 打印风险分析共用）。
 *
 * 字段与参考截图一致：基本设置（背景色、模型颜色、语言切换、单位设置、测量小数位、
 * 原点模式切换）与高级设置（缩放操作中心点设定、功能菜单自定义、圆心距显示默认值、
 * 预设材料），底部是帮助入口与版本号；右上角可一键恢复原始设置。
 */
import { HelpCircle, RotateCcw, X } from 'lucide-react';
import {
  BACKGROUND_SWATCHES,
  MATERIALS,
} from './viewerShared';
import type {
  BBoxType,
  CircleDisplay,
  Lang,
  MenuMode,
  OriginMode,
  UnitKey,
  ViewerSettings,
  ViewerTranslate,
  ZoomCenter,
} from './viewerShared';

export interface ViewerSettingsPanelProps {
  settings: ViewerSettings;
  onChange: <K extends keyof ViewerSettings>(key: K, value: ViewerSettings[K]) => void;
  onReset: () => void;
  onClose: () => void;
  onHelp: () => void;
  appVersion: string;
  t: ViewerTranslate;
  /**
   * 是否隐藏「模型颜色」一行。
   * 打印风险画布的颜色由分析结果（高/中/低风险）决定，不能整体替换为单色，因此隐藏该行。
   */
  hideModelColor?: boolean;
}

export function ViewerSettingsPanel({
  settings,
  onChange,
  onReset,
  onClose,
  onHelp,
  appVersion,
  t,
  hideModelColor,
}: ViewerSettingsPanelProps) {
  return (
    <div className="av-settings" role="dialog" aria-label={t('settingsTitle')}>
      <div className="av-panel-head">
        <strong>{t('settingsTitle')}</strong>
        <button type="button" className="av-icon-btn" onClick={onClose} aria-label={t('close')}><X size={15} /></button>
      </div>
      <div className="av-settings-body">
        <div className="av-settings-reset-row">
          <button type="button" className="av-link-btn" onClick={onReset}>
            <RotateCcw size={13} /> {t('restoreDefaults')}
          </button>
        </div>

        <h4>{t('basic')}</h4>
        <div className="av-field">
          <label>{t('bgColor')}</label>
          <div className="av-bg-colors">
            {BACKGROUND_SWATCHES.map((color) => (
              <button
                key={color}
                type="button"
                className={`av-bg-swatch ${settings.background.toLowerCase() === color.toLowerCase() ? 'is-active' : ''}`}
                style={{ background: color }}
                onClick={() => onChange('background', color)}
                aria-label={color}
              />
            ))}
            <input
              type="color"
              className="av-color-input"
              value={settings.background}
              onChange={(ev) => onChange('background', ev.target.value)}
              aria-label={t('bgColor')}
            />
          </div>
        </div>
        {hideModelColor ? null : (
          <div className="av-field">
            <label>{t('modelColor')}</label>
            <div className="av-model-color">
              <input
                type="color"
                className="av-color-input"
                value={settings.modelColor}
                onChange={(ev) => onChange('modelColor', ev.target.value)}
                aria-label={t('modelColor')}
              />
              <span>{settings.modelColor}</span>
            </div>
          </div>
        )}
        <div className="av-field">
          <label>{t('language')}</label>
          <select value={settings.language} onChange={(ev) => onChange('language', ev.target.value as Lang)}>
            <option value="zh">{t('langZh')}</option>
            <option value="en">{t('langEn')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('unit')}</label>
          <select value={settings.unit} onChange={(ev) => onChange('unit', ev.target.value as UnitKey)}>
            <option value="mm">{t('unitMM')}</option>
            <option value="m">{t('unitM')}</option>
            <option value="inch">{t('unitInch')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('decimals')}</label>
          <select value={settings.decimals} onChange={(ev) => onChange('decimals', Number(ev.target.value) as 2 | 3 | 4 | 5)}>
            <option value={2}>{t('decimals2')}</option>
            <option value={3}>{t('decimals3')}</option>
            <option value={4}>{t('decimals4')}</option>
            <option value={5}>{t('decimals5')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('originMode')}</label>
          <select value={settings.originMode} onChange={(ev) => onChange('originMode', ev.target.value as OriginMode)}>
            <option value="bbox">{t('originBbox')}</option>
            <option value="model">{t('originModel')}</option>
            <option value="world">{t('originWorld')}</option>
          </select>
        </div>

        <h4>{t('advanced')}</h4>
        <div className="av-field">
          <label>{t('zoomCenter')}</label>
          <select value={settings.zoomCenter} onChange={(ev) => onChange('zoomCenter', ev.target.value as ZoomCenter)}>
            <option value="scene">{t('zoomScene')}</option>
            <option value="mouse">{t('zoomMouse')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('menuMode')}</label>
          <select value={settings.menuMode} onChange={(ev) => onChange('menuMode', ev.target.value as MenuMode)}>
            <option value="standard">{t('menuStandard')}</option>
            <option value="compact">{t('menuCompact')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('circleDisplay')}</label>
          <select value={settings.circleDisplay} onChange={(ev) => onChange('circleDisplay', ev.target.value as CircleDisplay)}>
            <option value="d">{t('circleD')}</option>
            <option value="dmin">{t('circleDmin')}</option>
            <option value="dmax">{t('circleDmax')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('bboxDefault')}</label>
          <select value={settings.bboxType} onChange={(ev) => onChange('bboxType', ev.target.value as BBoxType)}>
            <option value="obb">{t('obb')}</option>
            <option value="aabb">{t('aabb')}</option>
          </select>
        </div>
        <div className="av-field">
          <label>{t('material')}</label>
          <select value={settings.materialKey} onChange={(ev) => onChange('materialKey', ev.target.value)}>
            {MATERIALS.map((m) => (
              <option key={m.key} value={m.key}>{settings.language === 'en' ? m.en : m.zh}</option>
            ))}
          </select>
        </div>
      </div>
      <div className="av-settings-foot">
        <button type="button" className="av-link-btn" onClick={onHelp}>
          <HelpCircle size={14} /> {t('help')}
        </button>
        <span>{t('version')} v{appVersion}</span>
      </div>
    </div>
  );
}

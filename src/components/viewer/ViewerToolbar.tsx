/**
 * ViewerToolbar —— 查看器顶部浮动工具栏（装配体拆分 / 打印风险分析 / 通用查看器共用）。
 *
 * 默认（两行堆叠）：第一行并排工具项（图标 + 文字，激活态高亮），第二行「设置 / 收起」；
 * 收起后只保留一个胶囊状的「展开」按钮，把画布顶部空间让给模型。
 * inline（单行胶囊，查看器页使用）：工具项按 groupStart 分组用竖线隔开，尾部依次是
 * 「设置」、可选 trailing（如分享）与「« 收起」。
 * 菜单自定义为「精简菜单」时隐藏 compactHidden 的工具。
 */
import { Fragment } from 'react';
import type { ReactNode } from 'react';
import { ChevronDown, ChevronUp, ChevronsLeft, Settings } from 'lucide-react';
import type { MenuMode, ViewerIcon, ViewerTranslate } from './viewerShared';

export interface ViewerTool {
  key: string;
  icon: ViewerIcon;
  label: string;
  /** 是否处于激活态（如测量、平移开启时高亮）。 */
  active?: boolean;
  /** 精简菜单下隐藏。 */
  compactHidden?: boolean;
  /** 在工具前画一条分组竖线（单行布局使用）。 */
  groupStart?: boolean;
  onClick: () => void;
}

export interface ViewerToolbarProps {
  tools: ViewerTool[];
  menuMode: MenuMode;
  collapsed: boolean;
  onCollapsedChange: (collapsed: boolean) => void;
  settingsOpen: boolean;
  onToggleSettings: () => void;
  t: ViewerTranslate<'settings' | 'collapse' | 'expand'>;
  /** 可选二级工具条（如装配体拖动的撤销 / 单个复位 / 全部复位），显示在主工具栏正下方。 */
  subbar?: ReactNode;
  /** 单行胶囊布局：工具与「设置 / trailing / « 收起」同处一行；默认两行堆叠。 */
  inline?: boolean;
  /** 单行布局下追加在「设置」之后的按钮（例如查看器的「分享」）。 */
  trailing?: ReactNode;
}

export function ViewerToolbar({
  tools,
  menuMode,
  collapsed,
  onCollapsedChange,
  settingsOpen,
  onToggleSettings,
  t,
  subbar,
  inline,
  trailing,
}: ViewerToolbarProps) {
  const visibleTools = menuMode === 'compact' ? tools.filter((tool) => !tool.compactHidden) : tools;

  return (
    <div className={`av-toolbar-wrap ${collapsed ? 'is-collapsed' : ''}`}>
      {collapsed ? (
        <button type="button" className="av-toolbar-expand" onClick={() => onCollapsedChange(false)}>
          <ChevronDown size={15} /> {t('expand')}
        </button>
      ) : inline ? (
        <div className="av-toolbar av-toolbar--inline">
          {visibleTools.map((tool) => {
            const Icon = tool.icon;
            return (
              <Fragment key={tool.key}>
                {tool.groupStart ? <span className="av-tool-sep" aria-hidden="true" /> : null}
                <button
                  type="button"
                  className={`av-tool ${tool.active ? 'is-active' : ''}`}
                  onClick={tool.onClick}
                  title={tool.label}
                >
                  <Icon size={17} strokeWidth={1.7} />
                  <span>{tool.label}</span>
                </button>
              </Fragment>
            );
          })}
          <span className="av-tool-sep" aria-hidden="true" />
          <button
            type="button"
            className={`av-tool ${settingsOpen ? 'is-active' : ''}`}
            onClick={onToggleSettings}
            title={t('settings')}
          >
            <Settings size={17} strokeWidth={1.7} />
            <span>{t('settings')}</span>
          </button>
          {trailing}
          <button
            type="button"
            className="av-tool av-tool--collapse"
            onClick={() => onCollapsedChange(true)}
            title={t('collapse')}
          >
            <ChevronsLeft size={15} strokeWidth={1.8} />
            <span>{t('collapse')}</span>
          </button>
        </div>
      ) : (
        <div className="av-toolbar">
          <div className="av-toolbar-row">
            {visibleTools.map((tool) => {
              const Icon = tool.icon;
              return (
                <button
                  key={tool.key}
                  type="button"
                  className={`av-tool ${tool.active ? 'is-active' : ''}`}
                  onClick={tool.onClick}
                  title={tool.label}
                >
                  <Icon size={18} strokeWidth={1.8} />
                  <span>{tool.label}</span>
                </button>
              );
            })}
          </div>
          <div className="av-toolbar-row av-toolbar-row--secondary">
            <button
              type="button"
              className={`av-tool av-tool--plain ${settingsOpen ? 'is-active' : ''}`}
              onClick={onToggleSettings}
            >
              <Settings size={15} strokeWidth={1.8} /><span>{t('settings')}</span>
            </button>
            <button type="button" className="av-tool av-tool--plain" onClick={() => onCollapsedChange(true)}>
              <ChevronUp size={15} strokeWidth={1.8} /><span>{t('collapse')}</span>
            </button>
          </div>
        </div>
      )}
      {subbar}
    </div>
  );
}

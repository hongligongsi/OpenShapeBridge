/**
 * ViewerToolbar —— 画布顶部浮动工具栏（装配体拆分 / 打印风险分析 / 通用查看器共用）。
 *
 * 统一为单行胶囊：工具项（图标 + 文字，激活态高亮）横向排列，按 groupStart 用竖线分组，
 * 尾部依次是「设置」、可选 trailing（如分享）与「« 收起」。窄屏时整条胶囊横向滚动
 * （纵向滚轮转横向滚动，左右溢出时显示渐隐提示），避免隐藏的工具难以到达。
 * 收起后保留一条精简胶囊：只显示 primary 工具、可选 trailing（如分享）与「更多 »」，
 * 点击「更多 »」恢复全部工具。菜单自定义为「精简菜单」时隐藏 compactHidden 的工具。
 */
import { Fragment, useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { ChevronLeft, ChevronRight, ChevronsLeft, ChevronsRight, Settings } from 'lucide-react';
import type { MenuMode, ViewerIcon, ViewerTranslate } from './viewerShared';

export interface ViewerTool {
  key: string;
  icon: ViewerIcon;
  label: string;
  /** 是否处于激活态（如测量、平移开启时高亮）。 */
  active?: boolean;
  /** 精简菜单下隐藏。 */
  compactHidden?: boolean;
  /** 在工具前画一条分组竖线。 */
  groupStart?: boolean;
  /** 收起后仍保留在精简工具条里（建议每页 4–6 个常用工具）。 */
  primary?: boolean;
  /** 图标右上角的角标文字（如 NEW），红色小胶囊。 */
  badge?: string;
  onClick: () => void;
}

export interface ViewerToolbarProps {
  tools: ViewerTool[];
  menuMode: MenuMode;
  collapsed: boolean;
  onCollapsedChange: (collapsed: boolean) => void;
  settingsOpen: boolean;
  onToggleSettings: () => void;
  t: ViewerTranslate<'settings' | 'collapse' | 'expand' | 'more' | 'scrollLeft' | 'scrollRight'>;
  /** 可选二级工具条（如装配体拖动的撤销 / 单个复位 / 全部复位），显示在主工具栏正下方。 */
  subbar?: ReactNode;
  /** 追加在「设置」之后的按钮（例如查看器的「分享」）。 */
  trailing?: ReactNode;
}

/** 收起后精简工具条最多保留的常用工具数（仅在工具未标 primary 时兜底）。 */
const FALLBACK_PRIMARY_COUNT = 5;

export function ViewerToolbar({
  tools,
  menuMode,
  collapsed,
  onCollapsedChange,
  settingsOpen,
  onToggleSettings,
  t,
  subbar,
  trailing,
}: ViewerToolbarProps) {
  const pillRef = useRef<HTMLDivElement>(null);
  /** 胶囊左右两侧是否还有被横向滚动隐藏的内容（用于渐隐提示）。 */
  const [overflow, setOverflow] = useState({ left: false, right: false });
  const visibleTools = menuMode === 'compact' ? tools.filter((tool) => !tool.compactHidden) : tools;
  // 收起态只显示 primary 工具；页面没标 primary 时回退到前几个工具，保证精简条不为空。
  const primaryTools = (() => {
    const marked = visibleTools.filter((tool) => tool.primary);
    return marked.length > 0 ? marked : visibleTools.slice(0, FALLBACK_PRIMARY_COUNT);
  })();

  const updateOverflow = useCallback(() => {
    const el = pillRef.current;
    if (!el) return;
    const left = el.scrollLeft > 1;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
    setOverflow((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
  }, []);

  // 每次渲染后校正一次渐隐提示（语言切换、工具数量变化都会改变胶囊宽度）。
  useEffect(() => {
    updateOverflow();
  });

  // 窄屏时胶囊可横向滚动：纵向滚轮转横向滚动（React 的 wheel 监听是被动的，这里直接挂原生监听），
  // 同时监听滚动与尺寸变化来更新左右渐隐提示。
  useEffect(() => {
    const el = pillRef.current;
    if (!el) return;
    const onWheel = (event: WheelEvent) => {
      if (el.scrollWidth <= el.clientWidth + 1) return;
      if (Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return;
      el.scrollLeft += event.deltaY;
      event.preventDefault();
    };
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(updateOverflow) : null;
    observer?.observe(el);
    el.addEventListener('wheel', onWheel, { passive: false });
    el.addEventListener('scroll', updateOverflow, { passive: true });
    return () => {
      observer?.disconnect();
      el.removeEventListener('wheel', onWheel);
      el.removeEventListener('scroll', updateOverflow);
    };
  }, [updateOverflow]);

  /** 点击左右滚动按钮时，一次滚动约 80% 的可见宽度（通常一次即可滑到末尾的「设置 / 收起」）。 */
  const scrollByDir = (dir: -1 | 1) => {
    const el = pillRef.current;
    if (!el) return;
    el.scrollBy({ left: dir * Math.max(200, el.clientWidth * 0.8), behavior: 'smooth' });
  };

  /** 渲染单个工具项（含可选的分组竖线）。 */
  const renderTool = (tool: ViewerTool) => {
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
          {tool.badge ? <i className="av-tool-badge">{tool.badge}</i> : null}
        </button>
      </Fragment>
    );
  };

  return (
    <div className={`av-toolbar-wrap ${collapsed ? 'is-collapsed' : ''}`}>
      <div
        className={`av-toolbar-shell ${overflow.left ? 'has-left' : ''} ${overflow.right ? 'has-right' : ''}`}
      >
        <div
          ref={pillRef}
          className={`av-toolbar ${collapsed ? 'av-toolbar--compact' : ''}`}
          role="toolbar"
        >
          {collapsed ? (
            <>
              {primaryTools.map(renderTool)}
              {trailing}
              <button
                type="button"
                className="av-tool av-tool--more"
                onClick={() => onCollapsedChange(false)}
                title={t('expand')}
              >
                <span>{t('more')}</span>
                <ChevronsRight size={15} strokeWidth={1.8} />
              </button>
            </>
          ) : (
            <>
              {visibleTools.map(renderTool)}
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
            </>
          )}
        </div>
        {overflow.left ? (
          <button
            type="button"
            className="av-toolbar-scroll av-toolbar-scroll--left"
            onClick={() => scrollByDir(-1)}
            aria-label={t('scrollLeft')}
          >
            <ChevronLeft size={16} strokeWidth={2} />
          </button>
        ) : null}
        {overflow.right ? (
          <button
            type="button"
            className="av-toolbar-scroll av-toolbar-scroll--right"
            onClick={() => scrollByDir(1)}
            aria-label={t('scrollRight')}
          >
            <ChevronRight size={16} strokeWidth={2} />
          </button>
        ) : null}
      </div>
      {subbar}
    </div>
  );
}

import { NavLink } from 'react-router-dom';
import { LayoutGrid, Eye, History, ShieldCheck, Lock, LogOut, Scissors, ShieldAlert, Factory } from 'lucide-react';
import { BrandMark } from './BrandMark';
import { useApp } from '../state/AppContext';
import { clearToken, getToken, privacyCopy } from '../lib/deploy';

/** 左侧导航：安静、克制，只保留三个主入口与一块随部署模式切换的信任提示。 */
export function Sidebar() {
  const { caps, connected, queue } = useApp();
  const version = caps?.app.version || '1.0.0';
  const busy = queue.converting > 0 || queue.queued > 0;
  const privacy = privacyCopy(caps?.deployMode);
  const showLogout = caps?.deployMode === 'server' && getToken() !== '';

  return (
    <aside className="sidebar">
      <NavLink to="/" className="brand" aria-label="OpenShapeBridge 首页">
        <BrandMark size={36} />
        <span className="brand__text">
          <span className="brand__name">OpenShapeBridge</span>
          <span className="brand__sub">STP CONVERTER</span>
        </span>
      </NavLink>

      <nav className="sidebar__nav" aria-label="主导航">
        <div className="sidebar__label">工作区</div>
        <NavLink to="/" end className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <LayoutGrid size={18} strokeWidth={1.9} />
          <span>模型格式转换</span>
          {busy ? <span className="nav-item__badge" aria-label="有任务正在处理">{queue.converting + queue.queued}</span> : null}
        </NavLink>
        <NavLink to="/viewer" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <Eye size={18} strokeWidth={1.9} />
          <span>模型查看器</span>
        </NavLink>
        <NavLink to="/split" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <Scissors size={18} strokeWidth={1.9} />
          <span>装配体拆分</span>
        </NavLink>
        <NavLink to="/print-risk" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <ShieldAlert size={18} strokeWidth={1.9} />
          <span>打印风险分析</span>
        </NavLink>
        <NavLink to="/cnc-analysis" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <Factory size={18} strokeWidth={1.9} />
          <span>CNC制造分析</span>
        </NavLink>
        <NavLink to="/history" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <History size={18} strokeWidth={1.9} />
          <span>任务工作记录</span>
        </NavLink>
        <NavLink to="/privacy" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <ShieldCheck size={18} strokeWidth={1.9} />
          <span>隐私与安全</span>
        </NavLink>
      </nav>

      <div className="sidebar__spacer" />

      <div className="sidebar__trust" aria-label="隐私状态">
        <div className="sidebar__trust-head">
          <span className="trust-icon"><Lock size={14} strokeWidth={2.2} /></span>
          <span>{privacy.badge}</span>
        </div>
        <p>{privacy.badgeDesc}</p>
        {showLogout ? (
          <button
            type="button"
            className="button button--ghost sidebar__logout"
            onClick={() => { clearToken(); window.location.reload(); }}
          >
            <LogOut size={13} /> 退出登录
          </button>
        ) : null}
        <div className="sidebar__trust-meta">
          <span className={`live-dot ${connected ? 'is-on' : ''}`} />
          <span>{connected ? '本地服务已连接' : '正在连接本地服务'}</span>
          <span className="sep">·</span>
          <span>v{version}</span>
        </div>
      </div>
    </aside>
  );
}

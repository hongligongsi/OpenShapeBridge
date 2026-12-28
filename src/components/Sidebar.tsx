import { NavLink } from 'react-router-dom';
import { LayoutGrid, Eye, History, ShieldCheck, Lock } from 'lucide-react';
import { BrandMark } from './BrandMark';
import { useApp } from '../state/AppContext';

/** 左侧导航：安静、克制，只保留三个主入口与一块“本机处理”信任提示。 */
export function Sidebar() {
  const { caps, connected, queue } = useApp();
  const version = caps?.app.version || '1.0.0';
  const busy = queue.converting > 0 || queue.queued > 0;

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
          <span>转换工作台</span>
          {busy ? <span className="nav-item__badge" aria-label="有任务正在处理">{queue.converting + queue.queued}</span> : null}
        </NavLink>
        <NavLink to="/viewer" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <Eye size={18} strokeWidth={1.9} />
          <span>模型查看器</span>
        </NavLink>
        <NavLink to="/history" className={({ isActive }) => `nav-item ${isActive ? 'is-active' : ''}`}>
          <History size={18} strokeWidth={1.9} />
          <span>转换记录</span>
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
          <span>本机处理 · 零上传</span>
        </div>
        <p>模型只在这台设备上完成转换与查看，不经过任何云端服务器。</p>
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

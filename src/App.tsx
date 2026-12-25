import { useEffect } from 'react';
import { Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { AlertTriangle } from 'lucide-react';
import { Sidebar } from './components/Sidebar';
import { ToastViewport } from './components/ToastViewport';
import { BrandMark } from './components/BrandMark';
import { Workbench } from './pages/Workbench';
import { HistoryPage } from './pages/History';
import { Privacy } from './pages/Privacy';
import { useApp } from './state/AppContext';

/** 切换页面时回到顶部，避免长列表滚动位置残留。 */
function ScrollToTop() {
  const { pathname } = useLocation();
  useEffect(() => { window.scrollTo({ top: 0, behavior: 'auto' }); }, [pathname]);
  return null;
}

/** 应用外壳：左侧固定导航 + 右侧内容区 + 全局浮层。 */
export function App() {
  const { caps, capsError } = useApp();

  // 启动阶段读取能力信息；若失败则给出可重试的说明页。
  if (!caps) {
    return (
      <div className="app-shell app-shell--booting">
        {capsError ? (
          <div className="boot-error" role="alert">
            <span className="boot-error__icon"><AlertTriangle size={22} /></span>
            <h1>无法连接本机服务</h1>
            <p>{capsError}</p>
            <p className="boot-error__hint">请确认已通过 <code>npm start</code> 启动 OpenShapeBridge，然后重试。</p>
            <button type="button" className="button button--primary" onClick={() => window.location.reload()}>重新加载</button>
          </div>
        ) : (
          <div className="boot-splash" aria-live="polite">
            <BrandMark size={44} />
            <span className="spinner" />
            <p>正在连接本机服务…</p>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="app-shell">
      <ScrollToTop />
      <Sidebar />
      <main className="main">
        <div className="main__inner">
          <Routes>
            <Route path="/" element={<Workbench />} />
            <Route path="/history" element={<HistoryPage />} />
            <Route path="/privacy" element={<Privacy />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </div>
      </main>
      <ToastViewport />
    </div>
  );
}

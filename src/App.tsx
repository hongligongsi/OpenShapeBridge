import { useEffect } from 'react';
import { Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { AlertTriangle } from 'lucide-react';
import { Sidebar } from './components/Sidebar';
import { ToastViewport } from './components/ToastViewport';
import { BrandMark } from './components/BrandMark';
import { LoginGate } from './components/LoginGate';
import { Workbench } from './pages/Workbench';
import { Viewer } from './pages/Viewer';
import { HistoryPage } from './pages/History';
import { Privacy } from './pages/Privacy';
import Split from './pages/Split';
import PrintRisk from './pages/PrintRisk';
import CNCAnalysis from './pages/CNCAnalysis';
import { useApp } from './state/AppContext';

/**
 * 路由变化时把页面滚回顶部。
 * 没有它的话，从「任务工作记录」的长列表底部切到「模型格式转换」，新页面会停在同样的滚动位置，看起来像空白。
 */
function ScrollToTop() {
  const { pathname } = useLocation();
  useEffect(() => { window.scrollTo({ top: 0, behavior: 'auto' }); }, [pathname]);
  return null;
}

/**
 * 应用外壳：左侧固定导航 + 右侧内容区 + 全局浮层。
 *
 * 五个路由对应五个页面，未知路径重定向到模型格式转换：
 *   /          模型格式转换（主页）：添加文件、转换、下载
 *   /viewer    模型查看器：3D 模型 / 2D 图纸本地预览
 *   /split     装配体拆分：上传装配体拆出独立零件文件，逐件预览 / 下载
 *   /print-risk 打印风险分析：薄壁区域着色、壁厚数据与一键生成报告
 *   /history   任务工作记录：全部任务的列表、筛选、重新下载
 *   /privacy   隐私与安全：运行时姿态、认证状态、一键清除
 *
 * 启动门禁：能力表（caps）到达之前不渲染任何页面，而是显示启动画面或错误页。
 * 因为所有页面都依赖 caps 里的格式表、限额、单位选项——没有它渲染出来的页面是残缺的。
 * 加载失败（服务没启动）时给出明确的「请先 npm start」提示和重试按钮，而不是白屏。
 *
 * 注意 <App> 本身不包 <AppProvider>：那在 main.tsx 里。这里假定 useApp() 总能拿到上下文。
 */
export function App() {
  const { caps, capsError, authNeeded } = useApp();

  // 服务器模式未登录（或令牌错误）：显示登录门，而不是「无法连接本机服务」错误页。
  if (!caps && authNeeded) {
    return <LoginGate error={capsError} />;
  }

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
            <Route path="/viewer" element={<Viewer />} />
            <Route path="/split" element={<Split />} />
            <Route path="/print-risk" element={<PrintRisk />} />
            <Route path="/cnc-analysis" element={<CNCAnalysis />} />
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

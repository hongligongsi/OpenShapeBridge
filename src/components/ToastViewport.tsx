import { AlertCircle, CheckCircle2, Info, X } from 'lucide-react';
import { useApp } from '../state/AppContext';

/** 右下角浮层通知；aria-live 让读屏软件也能获知操作结果。 */
export function ToastViewport() {
  const { toasts, dismissToast } = useApp();
  if (toasts.length === 0) return null;
  return (
    <div className="toast-viewport" aria-live="polite" aria-atomic="false">
      {toasts.map((toast) => {
        const Icon = toast.tone === 'success' ? CheckCircle2 : toast.tone === 'error' ? AlertCircle : Info;
        return (
          <div key={toast.id} className={`toast toast--${toast.tone}`} role="status">
            <span className="toast__icon"><Icon size={18} strokeWidth={2.2} /></span>
            <div className="toast__body">
              <div className="toast__title">{toast.title}</div>
              {toast.description ? <div className="toast__desc">{toast.description}</div> : null}
            </div>
            <button type="button" className="toast__close" aria-label="关闭通知" onClick={() => dismissToast(toast.id)}>
              <X size={15} />
            </button>
          </div>
        );
      })}
    </div>
  );
}

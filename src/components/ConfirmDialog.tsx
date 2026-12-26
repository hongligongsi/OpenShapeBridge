import { AlertTriangle } from 'lucide-react';
import type { ReactNode } from 'react';
import { Modal } from './Modal';

/**
 * ConfirmDialog 的属性。
 *   - open：是否显示。
 *   - title：标题（如「彻底清除本机数据？」）。
 *   - description：正文，说明影响范围。ReactNode，可以放列表、强调等富文本。
 *   - confirmLabel / cancelLabel：两个按钮的文案；取消默认「取消」。
 *   - danger：true 时确认按钮用红色警示样式并显示警告图标，用于不可逆操作。
 *   - busy：执行中：禁用两个按钮、禁止 Esc / 遮罩关闭、确认按钮显示「正在处理…」，防止重复提交。
 *   - onConfirm / onCancel：确认与取消的回调。实际状态由调用方控制。
 */
interface ConfirmDialogProps {
  open: boolean;
  title: string;
  description: ReactNode;
  confirmLabel: string;
  cancelLabel?: string;
  danger?: boolean;
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

/**
 * 破坏性操作确认框：明确说明影响范围，默认聚焦「取消」。
 *
 * 「默认聚焦取消」是通过给取消按钮加 data-autofocus 实现的（见 Modal 的初始聚焦逻辑）：
 * 用户连按回车不会误触确认。busy 期间把 onClose 换成空函数、closeOnOverlay 关掉，
 * 保证异步操作进行中弹窗不会意外消失、让用户不知道操作到底完成没有。
 */
export function ConfirmDialog({ open, title, description, confirmLabel, cancelLabel = '取消', danger = false, busy = false, onConfirm, onCancel }: ConfirmDialogProps) {
  return (
    <Modal
      open={open}
      onClose={busy ? () => {} : onCancel}
      title={title}
      size="sm"
      closeOnOverlay={!busy}
      footer={(
        <>
          <button type="button" className="button button--ghost" onClick={onCancel} disabled={busy} data-autofocus>
            {cancelLabel}
          </button>
          <button
            type="button"
            className={`button ${danger ? 'button--danger' : 'button--primary'}`}
            onClick={onConfirm}
            disabled={busy}
          >
            {busy ? '正在处理…' : confirmLabel}
          </button>
        </>
      )}
    >
      <div className={`confirm-body ${danger ? 'is-danger' : ''}`}>
        {danger ? <span className="confirm-body__icon"><AlertTriangle size={20} /></span> : null}
        <div className="confirm-body__text">{description}</div>
      </div>
    </Modal>
  );
}

import { AlertTriangle } from 'lucide-react';
import type { ReactNode } from 'react';
import { Modal } from './Modal';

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

/** 破坏性操作确认框：明确说明影响范围，默认聚焦“取消”。 */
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

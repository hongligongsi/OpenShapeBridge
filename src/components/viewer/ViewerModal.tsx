/**
 * ViewerModal —— 查看器弹窗外壳（模型属性 / 基本信息 / 帮助共用）。
 *
 * 只负责遮罩、圆角卡片与标题栏（含关闭按钮）；内容由调用方传入。
 * 点击遮罩或关闭按钮都会触发 onClose，卡片内部的点击不会冒泡到遮罩。
 */
import type { ReactNode } from 'react';
import { X } from 'lucide-react';

export interface ViewerModalProps {
  title: string;
  closeLabel?: string;
  onClose: () => void;
  children: ReactNode;
}

export function ViewerModal({ title, closeLabel = '关闭', onClose, children }: ViewerModalProps) {
  return (
    <div className="av-modal-mask" onClick={onClose}>
      <div className="av-modal" role="dialog" aria-label={title} onClick={(ev) => ev.stopPropagation()}>
        <div className="av-panel-head">
          <strong>{title}</strong>
          <button type="button" className="av-icon-btn" onClick={onClose} aria-label={closeLabel}>
            <X size={15} />
          </button>
        </div>
        {children}
      </div>
    </div>
  );
}

import { useEffect, useId, useRef } from 'react';
import type { ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { X } from 'lucide-react';

/**
 * Modal 的属性。
 *   - open：是否显示。为 false 时返回 null（不渲染 DOM），所以不需要调用方做条件渲染。
 *   - onClose：用户请求关闭时的回调（Esc、右上角 ×、点遮罩）。真正的关闭状态由调用方控制。
 *   - title / eyebrow：标题与其上方的小字标签（如「大文件提醒」）。不传 title 则整个头部不渲染。
 *   - children：主体内容。
 *   - footer：底部按钮区；不传则不渲染。
 *   - size：宽度档位，对应 CSS 类 modal--sm / md / lg / xl。
 *   - closeOnOverlay：点击遮罩是否关闭；破坏性确认框通常关闭，避免误触。
 *   - className：附加到对话框根元素的额外类名。
 *   - headerFlush：头部与主体之间不留间距（预览这类内容自带留白的场景）。
 */
interface ModalProps {
  open: boolean;
  onClose: () => void;
  title?: ReactNode;
  eyebrow?: string;
  children: ReactNode;
  footer?: ReactNode;
  size?: 'sm' | 'md' | 'lg' | 'xl';
  /** 点击遮罩是否关闭；破坏性确认框通常关闭，避免误触。 */
  closeOnOverlay?: boolean;
  className?: string;
  headerFlush?: boolean;
}

/**
 * 基础模态框：Portal 渲染到 body，支持 Esc 关闭、背景滚动锁定、
 * 初始聚焦与简单的 Tab 焦点循环，尽量贴近原生对话框的可访问性体验。
 *
 * 为什么用 Portal：模态框要覆盖整个视口，若渲染在组件树原位，会被父级的 overflow / transform / z-index
 * 影响。挂到 body 下就没这些问题。
 *
 * 可访问性细节（对应需求 §7「支持键盘操作及辅助技术识别」）：
 *   - role="dialog" + aria-modal="true" + aria-labelledby 指向标题：读屏软件能识别这是个对话框并读出标题。
 *   - 打开时记住之前的焦点元素，关闭后还回去：用户关掉弹窗后焦点回到触发它的按钮，不会丢失。
 *   - 初始聚焦优先落在带 data-autofocus 的元素上：确认框可以把默认焦点放在「取消」而不是「确认」，
 *     这样连按回车不会误触破坏性操作。延迟 30ms 是等 Portal 渲染完成。
 *   - Tab 焦点循环：焦点在对话框内的可聚焦元素之间转，不会跑到背后的页面上。Shift+Tab 从第一个跳到最后一个。
 *     过滤 offsetParent !== null 是排除隐藏元素。
 *   - 背景滚动锁定：body overflow: hidden，关闭时恢复原值。
 */
export function Modal({ open, onClose, title, eyebrow, children, footer, size = 'md', closeOnOverlay = true, className = '', headerFlush = false }: ModalProps) {
  const dialogRef = useRef<HTMLDivElement>(null);
  // useId 生成稳定的唯一 id 用于 aria-labelledby，避免多个 Modal 同时存在时 id 冲突。
  const titleId = useId();

  useEffect(() => {
    if (!open) return undefined;
    // 记住打开前的状态，关闭时原样恢复。
    const previousActive = document.activeElement as HTMLElement | null;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const focusTimer = window.setTimeout(() => {
      const target = dialogRef.current?.querySelector<HTMLElement>('[data-autofocus]') || dialogRef.current;
      target?.focus({ preventScroll: true });
    }, 30);

    // 键盘处理：Esc 关闭；Tab / Shift+Tab 在对话框内循环。
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        onClose();
        return;
      }
      if (event.key !== 'Tab' || !dialogRef.current) return;
      // 只收集可见的、未禁用的可聚焦元素。
      const focusables = Array.from(
        dialogRef.current.querySelectorAll<HTMLElement>('button:not([disabled]), [href], input:not([disabled]), select, textarea, [tabindex]:not([tabindex="-1"])'),
      ).filter((el) => el.offsetParent !== null || el === document.activeElement);
      if (focusables.length === 0) { event.preventDefault(); dialogRef.current.focus(); return; }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      // 在第一个元素上 Shift+Tab → 跳到最后一个；在最后一个元素上 Tab → 跳到第一个。
      if (event.shiftKey && (document.activeElement === first || document.activeElement === dialogRef.current)) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      // 清理：恢复滚动、还回焦点。previousActive?.focus?. 可选链是因为 activeElement 可能是 body。
      window.clearTimeout(focusTimer);
      document.removeEventListener('keydown', onKeyDown);
      document.body.style.overflow = previousOverflow;
      previousActive?.focus?.({ preventScroll: true });
    };
  }, [open, onClose]);

  if (!open) return null;

  // 遮罩用 onMouseDown 而不是 onClick：用户从对话框内部按下鼠标、拖到遮罩上松开，不该触发关闭。
  // event.target === event.currentTarget 确保只有直接点在遮罩上才算。
  return createPortal(
    <div
      className="modal-overlay"
      onMouseDown={(event) => {
        if (closeOnOverlay && event.target === event.currentTarget) onClose();
      }}
    >
      <div
        ref={dialogRef}
        className={`modal modal--${size} ${className}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby={title ? titleId : undefined}
        tabIndex={-1}
      >
        {title ? (
          <div className={`modal__header ${headerFlush ? 'is-flush' : ''}`}>
            <div>
              {eyebrow ? <div className="eyebrow">{eyebrow}</div> : null}
              <h2 id={titleId} className="modal__title">{title}</h2>
            </div>
            <button type="button" className="icon-button" aria-label="关闭对话框" onClick={onClose}>
              <X size={18} />
            </button>
          </div>
        ) : null}
        <div className={`modal__body ${headerFlush ? 'is-flush' : ''}`}>{children}</div>
        {footer ? <div className="modal__footer">{footer}</div> : null}
      </div>
    </div>,
    document.body,
  );
}

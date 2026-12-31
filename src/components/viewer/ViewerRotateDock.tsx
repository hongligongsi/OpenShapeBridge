/**
 * ViewerRotateDock —— 画布底部悬浮的左右旋转按钮（↺ / ↻）。
 *
 * 装配体拆分、打印风险分析与通用查看器三个画布共用，样式贴近参考截图：
 * 两枚白色圆形悬浮按钮并排放在模型下方，点击一次步进旋转 45°。
 *
 * 纯展示组件：旋转逻辑由各查看器通过 onRotate 回调实现——统一约定为
 * 「相机绕目标点竖直轴（世界 Y 轴）步进」，视觉上即模型左右转动，
 * 同时保证测量标签 / 剖切面 / 批注等场景元素不会与视角脱节。
 */
import { RotateCcw, RotateCw } from 'lucide-react';
import type { ViewerTranslate } from './viewerShared';

/** 单步旋转角度（弧度）：45°，与主流三维查看器的步进习惯一致。 */
export const ROTATE_STEP = Math.PI / 4;

interface ViewerRotateDockProps {
  /** 旋转回调：angle 为弧度，正值向右（顺时针俯视）、负值向左。 */
  onRotate: (angle: number) => void;
  t: ViewerTranslate<'rotateLeft' | 'rotateRight'>;
}

export function ViewerRotateDock({ onRotate, t }: ViewerRotateDockProps) {
  return (
    <div className="av-rotate-dock" role="toolbar" aria-label={`${t('rotateLeft')} / ${t('rotateRight')}`}>
      <button
        type="button"
        className="av-rotate-btn"
        title={t('rotateLeft')}
        aria-label={t('rotateLeft')}
        onClick={() => onRotate(-ROTATE_STEP)}
      >
        <RotateCcw size={17} strokeWidth={1.7} />
      </button>
      <button
        type="button"
        className="av-rotate-btn"
        title={t('rotateRight')}
        aria-label={t('rotateRight')}
        onClick={() => onRotate(ROTATE_STEP)}
      >
        <RotateCw size={17} strokeWidth={1.7} />
      </button>
    </div>
  );
}

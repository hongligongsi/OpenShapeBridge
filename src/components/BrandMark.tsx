import { useId } from 'react';

/**
 * 品牌标记：一个“网格 → 实体”的立方体。
 * 左面保留三角网格刻线，右面是光滑实体，恰好呼应 STL 转 STP 的产品含义。
 */
export function BrandMark({ size = 34 }: { size?: number }) {
  const id = useId().replace(/:/g, '');
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" fill="none" aria-hidden="true" className="brand-mark-svg">
      <defs>
        <linearGradient id={`bg-${id}`} x1="0" y1="0" x2="32" y2="32" gradientUnits="userSpaceOnUse">
          <stop stopColor="#2B303B" />
          <stop offset="1" stopColor="#0F1115" />
        </linearGradient>
      </defs>
      <rect width="32" height="32" rx="9" fill={`url(#bg-${id})`} />
      <path d="M16 6.2 23.2 10.4 16 14.6 8.8 10.4 16 6.2Z" fill="#FFFFFF" fillOpacity="0.96" />
      <path d="M8.8 10.4 16 14.6V24.4L8.8 20.2V10.4Z" fill="#FFFFFF" fillOpacity="0.72" />
      <path d="M23.2 10.4 16 14.6V24.4L23.2 20.2V10.4Z" fill="#8FB4FF" />
      <path d="M8.8 10.4 16 14.6M12.4 12.5v9.6M16 14.6l7.2-4.2" stroke="#1B2230" strokeWidth="0.9" strokeOpacity="0.55" />
      <path d="M16 14.6 8.8 20.2M16 14.6l7.2 5.6M16 14.6v9.8" stroke="#10151F" strokeWidth="0.7" strokeOpacity="0.35" />
    </svg>
  );
}

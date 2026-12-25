/**
 * 首页主视觉：左边是带三角网格的宝石（STL），右边是光滑的实体方块（STEP），
 * 中间以流动的箭头连接。纯内联 SVG，不加载任何外部资源。
 */
export function MeshToSolidArt() {
  return (
    <svg className="mesh-art" viewBox="0 0 180 148" role="img" aria-label="三角网格转换为 STEP 实体的示意图">
      <defs>
        <linearGradient id="art-solid-top" x1="116" y1="48" x2="164" y2="66" gradientUnits="userSpaceOnUse">
          <stop stopColor="#7FA8FF" />
          <stop offset="1" stopColor="#4B7FEF" />
        </linearGradient>
        <linearGradient id="art-solid-left" x1="104" y1="60" x2="140" y2="112" gradientUnits="userSpaceOnUse">
          <stop stopColor="#2F62D8" />
          <stop offset="1" stopColor="#1E47AC" />
        </linearGradient>
        <linearGradient id="art-solid-right" x1="140" y1="70" x2="170" y2="106" gradientUnits="userSpaceOnUse">
          <stop stopColor="#4B82F5" />
          <stop offset="1" stopColor="#2E62DA" />
        </linearGradient>
        <linearGradient id="art-arrow" x1="72" y1="76" x2="102" y2="76" gradientUnits="userSpaceOnUse">
          <stop stopColor="#9DB9EC" />
          <stop offset="1" stopColor="#2F6BF0" />
        </linearGradient>
        <radialGradient id="art-glow" cx="0.5" cy="0.5" r="0.5">
          <stop stopColor="#DCE9FF" stopOpacity="0.9" />
          <stop offset="1" stopColor="#DCE9FF" stopOpacity="0" />
        </radialGradient>
        <filter id="art-shadow" x="-30%" y="-30%" width="160%" height="180%">
          <feDropShadow dx="0" dy="6" stdDeviation="5" floodColor="#1D4FA8" floodOpacity="0.18" />
        </filter>
      </defs>

      {/* 背景：柔和光晕 + 细线轨道 + 点阵，保持安静不抢戏 */}
      <circle cx="90" cy="76" r="62" fill="url(#art-glow)" />
      <circle cx="90" cy="76" r="56" fill="none" stroke="#D6E2F8" strokeWidth="1" strokeDasharray="3 6" />
      <circle cx="90" cy="76" r="71" fill="none" stroke="#E5ECF8" strokeWidth="1" />
      <g fill="#C5D5F2">
        <circle cx="22" cy="34" r="1.5" /><circle cx="164" cy="28" r="1.5" /><circle cx="170" cy="118" r="1.5" />
        <circle cx="14" cy="112" r="1.2" /><circle cx="78" cy="18" r="1.2" /><circle cx="104" cy="132" r="1.4" />
      </g>

      {/* 左侧：STL 三角网格低多边形宝石 */}
      <g className="mesh-art__mesh">
        <ellipse cx="37" cy="118" rx="25" ry="5" fill="#1D4FA8" opacity="0.08" />
        <polygon points="37,39 16,71 37,78" fill="#F3F8FF" stroke="#2F6BF0" strokeWidth="1.6" strokeLinejoin="round" />
        <polygon points="37,39 58,71 37,78" fill="#DDEAFF" stroke="#2F6BF0" strokeWidth="1.6" strokeLinejoin="round" />
        <polygon points="16,71 37,78 37,111" fill="#E8F1FF" stroke="#2F6BF0" strokeWidth="1.6" strokeLinejoin="round" />
        <polygon points="58,71 37,78 37,111" fill="#CFE1FF" stroke="#2F6BF0" strokeWidth="1.6" strokeLinejoin="round" />
        {/* 刻线：强调“由三角面片拼成” */}
        <path d="M37 39V78M16 71 37 78 58 71M37 78v33" stroke="#6C97EE" strokeWidth="1" opacity="0.75" />
        <path d="M26.5 55 37 62 47.5 55M26.5 94.5 37 87 47.5 94.5" fill="none" stroke="#8FB2F4" strokeWidth="0.9" opacity="0.8" />
        <g fill="#FFFFFF" stroke="#2F6BF0" strokeWidth="1.6">
          <circle cx="37" cy="39" r="2.6" /><circle cx="16" cy="71" r="2.6" /><circle cx="58" cy="71" r="2.6" />
          <circle cx="37" cy="78" r="2.6" /><circle cx="37" cy="111" r="2.6" />
        </g>
        <g fill="#2457C9" fontSize="9.5" fontWeight="700" letterSpacing="1.2" textAnchor="middle" fontFamily="inherit">
          <text x="37" y="131">STL</text>
        </g>
        <text x="37" y="20" fill="#8296B8" fontSize="8" textAnchor="middle" fontFamily="inherit" letterSpacing="0.6">三角网格</text>
      </g>

      {/* 中间：转换箭头 */}
      <g className="mesh-art__arrow">
        <path d="M73 78c9-9 20-9 29 0" fill="none" stroke="url(#art-arrow)" strokeWidth="2" strokeLinecap="round" strokeDasharray="1 5.5" />
        <path d="m97 73 6 5-7.5 2.6" fill="none" stroke="#2F6BF0" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
        <circle r="2.6" fill="#2F6BF0" className="mesh-art__dot">
          <animateMotion dur="2.6s" repeatCount="indefinite" path="M73 78c9-9 20-9 29 0" />
        </circle>
      </g>

      {/* 右侧：STP 光滑实体 */}
      <g className="mesh-art__solid" filter="url(#art-shadow)">
        <ellipse cx="137" cy="120" rx="29" ry="5.5" fill="#1D4FA8" opacity="0.10" />
        <polygon points="137,47 164,61 137,75 110,61" fill="url(#art-solid-top)" />
        <polygon points="110,61 137,75 137,111 110,97" fill="url(#art-solid-left)" />
        <polygon points="164,61 137,75 137,111 164,97" fill="url(#art-solid-right)" />
        <path d="M137 47 164 61v9M137 75v36M110 61v9" fill="none" stroke="#FFFFFF" strokeOpacity="0.28" strokeWidth="1" />
        <path d="M137 47 164 61 137 75 110 61Z" fill="#FFFFFF" fillOpacity="0.14" />
        <g fill="#1C44A6" fontSize="9.5" fontWeight="700" letterSpacing="1.2" textAnchor="middle" fontFamily="inherit">
          <text x="137" y="133">STP</text>
        </g>
        <text x="137" y="20" fill="#8296B8" fontSize="8" textAnchor="middle" fontFamily="inherit" letterSpacing="0.6">CAD 实体</text>
      </g>
    </svg>
  );
}

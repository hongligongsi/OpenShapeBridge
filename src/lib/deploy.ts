/**
 * deploy.ts —— 部署模式（本地 / 服务器）与访问令牌的统一出口。
 *
 * 背景：OpenShapeBridge 默认是「本地模式」——服务只监听 127.0.0.1，模型零上传。
 * 部署到 Docker / 公网服务器时进入「服务器模式」（服务端设置了 CX_AUTH_TOKEN）：
 * 所有 API 需携带访问令牌，隐私文案也如实改为「文件仅上传到你的服务器处理」。
 *
 * 令牌保存在 localStorage，刷新页面不丢失；「退出登录」即清除。
 * 令牌传递两条路：
 *   - fetch / XHR：Authorization: Bearer <token> 请求头（见 authHeaders）
 *   - EventSource / 直接导航下载：?token= 查询参数（浏览器不允许自定义头，见 authUrl）
 */

const TOKEN_KEY = 'osb.token';

/** 读取保存的访问令牌；没有则返回空串。 */
export function getToken(): string {
  try {
    return window.localStorage.getItem(TOKEN_KEY) || '';
  } catch {
    return ''; // 隐私模式下 localStorage 可能不可用，当作未登录
  }
}

/** 保存访问令牌（登录门提交时调用）。 */
export function setToken(token: string): void {
  try {
    window.localStorage.setItem(TOKEN_KEY, token.trim());
  } catch {
    /* 保存失败时退化为「每次会话需重新登录」，不阻断流程 */
  }
}

/** 清除访问令牌（退出登录）。 */
export function clearToken(): void {
  try {
    window.localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* 同上 */
  }
}

/**
 * 生成带访问令牌的请求头。本地模式（无令牌）返回空对象，行为与改造前完全一致。
 * 供 request() / XHR 上传 / zip 下载等所有携带自定义头的请求复用。
 */
export function authHeaders(): Record<string, string> {
  const token = getToken();
  return token ? { Authorization: `Bearer ${token}` } : {};
}

/**
 * 给 URL 追加 ?token=（EventSource 与直接导航的下载链接专用）。
 * 已带查询参数时用 & 连接；无令牌时原样返回（本地模式零开销）。
 */
export function authUrl(url: string): string {
  const token = getToken();
  if (!token) return url;
  return url + (url.includes('?') ? '&' : '?') + 'token=' + encodeURIComponent(token);
}

/** 部署模式：'local' = 本机零上传；'server' = 服务器模式（需令牌）。 */
export type DeployMode = 'local' | 'server';

/** 判断错误是否为「需要 / 错误的访问令牌」（401），登录门据此显示。 */
export function isAuthError(status: number, code: string): boolean {
  return status === 401 || code === 'E_AUTH_REQUIRED' || code === 'E_AUTH_INVALID';
}

/** 隐私文案：随部署模式切换，避免在服务器模式下仍宣称「零上传」。
 * 长段落（hero 导语、隐私声明正文）在各页面内按模式做 JSX 条件渲染，这里只放短文案。 */
export function privacyCopy(mode?: DeployMode) {
  if (mode === 'server') {
    return {
      badge: '服务器部署 · 零遥测',
      badgeDesc: '模型仅上传到你的服务器完成转换与查看，不经过任何第三方云服务，也无统计遥测。',
      hero: '私有部署 · 零遥测',
      statementTitle: '服务器部署 · 零遥测',
    };
  }
  return {
    badge: '本机处理 · 零上传',
    badgeDesc: '模型只在这台设备上完成转换与查看，不经过任何云端服务器。',
    hero: '本地优先 · 零上传',
    statementTitle: '本机处理 · 零上传',
  };
}

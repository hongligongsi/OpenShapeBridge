import type { Capabilities, FileRecord, Job, Posture, QueueState } from '../types';
import { authHeaders } from './deploy';

/** 带稳定错误码的接口异常，便于界面区分“桥接未接入”“超过 200 MB”等情况。 */
export class ApiError extends Error {
  code: string;
  hint: string;
  status: number;

  constructor(code: string, message: string, hint = '', status = 0) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.hint = hint;
    this.status = status;
  }
}

/**
 * 所有 JSON 接口的统一出口。与服务端的契约（见 server/app.go 的 writeJSON / writeError）：
 *   - 成功：2xx 且 body.ok !== false，原样返回 JSON
 *   - 失败：非 2xx 或 body.ok === false，抛 ApiError，code / message / hint 全部来自服务端
 *
 * 两种「不是服务端说的」失败也在这里归一化：
 *   - fetch 本身抛异常（服务没启动、端口不对）→ E_NETWORK，提示用户重启应用
 *   - 响应不是 JSON（比如端口上跑的是别的服务，返回了 HTML）→ E_BAD_RESPONSE
 * 这保证了调用方拿到的永远是 ApiError，可以直接读 .code 做分支，不用再 try/catch 判类型。
 */
async function request<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    // 服务器模式（CX_AUTH_TOKEN）下统一附带 Authorization 头；本地模式 authHeaders() 返回空对象。
    response = await fetch(url, {
      ...init,
      headers: { ...authHeaders(), ...(init?.headers as Record<string, string> | undefined) },
    });
  } catch {
    throw new ApiError('E_NETWORK', '无法连接本机服务，请确认应用仍在运行。', '重新启动 OpenShapeBridge 后重试。', 0);
  }
  let data: any = null;
  try {
    data = await response.json();
  } catch {
    throw new ApiError('E_BAD_RESPONSE', '本机服务返回了无法识别的内容。', '', response.status);
  }
  if (!response.ok || data?.ok === false) {
    throw new ApiError(data?.code || 'E_UNKNOWN', data?.message || '请求失败。', data?.hint || '', response.status);
  }
  return data as T;
}

/** 能力表：前端渲染首屏所需的全部信息。Workbench 在它到达前不渲染。 */
export function getCapabilities(): Promise<Capabilities> {
  return request<Capabilities>('/api/capabilities');
}

/** 安全姿态与本地数据概览，供「隐私与安全」页使用。 */
export function getPosture(): Promise<{ posture: Posture }> {
  return request<{ posture: Posture }>('/api/security/posture');
}

/** 全部任务 + 队列快照。首次加载、手动刷新、SSE 重连后用它拉全量。 */
export function getJobs(): Promise<{ jobs: Job[]; queue: QueueState }> {
  return request<{ jobs: Job[]; queue: QueueState }>('/api/jobs');
}

/** 不带进度的上传（测试或小文件用）。生产路径走下面的 uploadFileWithProgress。 */
export function uploadFile(file: File): Promise<{ file: FileRecord }> {
  return request<{ file: FileRecord }>(`/api/files?name=${encodeURIComponent(file.name)}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/octet-stream' },
    body: file,
  });
}

/**
 * 带上传进度的文件上传。用 XMLHttpRequest 而不是 fetch，
 * 因为只有 XHR 能提供稳定的 upload.onprogress 事件。
 *
 * 文件走请求体而不是 multipart 表单：服务端用流式读取 + 边读边算 SHA-256，不需要解析 multipart 边界，
 * 也不会把整个文件先攒在内存里。原始文件名放 query（服务端只拿它识别扩展名与展示）。
 * 错误处理与 request() 对齐：网络错误 → E_NETWORK，非 JSON → E_BAD_RESPONSE，服务端错误码原样透传。
 */
export function uploadFileWithProgress(
  file: File,
  onProgress: (loaded: number, total: number) => void,
): Promise<{ file: FileRecord }> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `/api/files?name=${encodeURIComponent(file.name)}`);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    // 服务器模式下附带访问令牌（本地模式为空，行为不变）。
    for (const [k, v] of Object.entries(authHeaders())) xhr.setRequestHeader(k, v);
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(event.loaded, event.total);
    };
    xhr.onerror = () => {
      reject(new ApiError('E_NETWORK', '无法连接本机服务，请确认应用仍在运行。', '重新启动 OpenShapeBridge 后重试。', 0));
    };
    xhr.onabort = () => reject(new ApiError('E_UPLOAD_ABORTED', '上传已取消。', '', 0));
    xhr.onload = () => {
      let data: any = null;
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        reject(new ApiError('E_BAD_RESPONSE', '本机服务返回了无法识别的内容。', '', xhr.status));
        return;
      }
      if (xhr.status >= 200 && xhr.status < 300 && data?.ok !== false) resolve(data);
      else reject(new ApiError(data?.code || 'E_UNKNOWN', data?.message || '上传失败。', data?.hint || '', xhr.status));
    };
    xhr.send(file);
  });
}

export interface ArchiveResult {
  archive: string;
  files: FileRecord[];
  rejected: { name: string; size: number; code: string; reason: string }[];
  maxArchiveFiles: number;
}

/**
 * 导入 ZIP / RAR / 7Z 压缩包（带上传进度）。
 * 返回值是「部分成功」结构：files 是解出来并入列的模型，rejected 是包里被拒绝的条目（各带原因）。
 * 只有整包级别的失败（加密、嵌套、损坏、超限）才会 reject，由 Workbench 的 ingestArchive 分发处理。
 */
export function uploadArchiveWithProgress(
  file: File,
  onProgress: (loaded: number, total: number) => void,
): Promise<ArchiveResult> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `/api/archive?name=${encodeURIComponent(file.name)}`);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    // 服务器模式下附带访问令牌（本地模式为空，行为不变）。
    for (const [k, v] of Object.entries(authHeaders())) xhr.setRequestHeader(k, v);
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(event.loaded, event.total);
    };
    xhr.onerror = () => reject(new ApiError('E_NETWORK', '无法连接本机服务，请确认应用仍在运行。', '', 0));
    xhr.onabort = () => reject(new ApiError('E_UPLOAD_ABORTED', '上传已取消。', '', 0));
    xhr.onload = () => {
      let data: any = null;
      try { data = JSON.parse(xhr.responseText); } catch {
        reject(new ApiError('E_BAD_RESPONSE', '本机服务返回了无法识别的内容。', '', xhr.status));
        return;
      }
      if (xhr.status >= 200 && xhr.status < 300 && data?.ok !== false) resolve(data as ArchiveResult);
      else reject(new ApiError(data?.code || 'E_UNKNOWN', data?.message || '压缩包读取失败。', data?.hint || '', xhr.status));
    };
    xhr.send(file);
  });
}

/**
 * 提交转换任务；unit 为 STL 源坐标单位假设，outputFormat 为目标输出格式（默认 STP）。
 * 返回 202 与任务的初始快照（status=queued）。真正的进度走 SSE，这里不等转换完成。
 *
 * 错误码里最需要调用方关心的是 E_FILE_NOT_FOUND (410)：表示暂存副本已不在服务端，
 * Workbench.retryItem 收到它会回退为重新上传源文件。
 */
export function createJobs(fileIds: string[], unit?: string, outputFormat?: string): Promise<{ jobs: Job[] }> {
  return request<{ jobs: Job[] }>('/api/convert', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fileIds, unit, outputFormat }),
  });
}

/** 取消单个任务，返回取消后的任务状态（调用方可据此立即更新该行，不等 SSE）。 */
export function cancelJob(jobId: string): Promise<{ ok: true; job: Job }> {
  return request<{ ok: true; job: Job }>(`/api/jobs/${jobId}/cancel`, { method: 'POST' });
}

/** 取消整个批次，返回实际取消的数量。 */
export function cancelAllJobs(): Promise<{ ok: true; cancelled: number }> {
  return request<{ ok: true; cancelled: number }>('/api/jobs/cancel-all', { method: 'POST' });
}

/** 在系统文件管理器中定位某个任务的输出文件，返回输出目录的绝对路径（用于通知文案）。 */
export function revealOutput(jobId: string): Promise<{ ok: true; directory: string; platform: string }> {
  return request<{ ok: true; directory: string; platform: string }>(`/api/jobs/${jobId}/reveal`, { method: 'POST' });
}

/** 移除一个尚未入队的暂存文件（用户从列表删掉它时调用）。已在队列中的文件服务端会回 409。 */
export function deleteUploadedFile(fileId: string): Promise<{ ok: true }> {
  return request<{ ok: true }>(`/api/files/${fileId}`, { method: 'DELETE' });
}

/** 一键彻底清除本机全部数据。不可逆，调用前应由 UI 弹确认框。 */
export function clearAllData(): Promise<{ ok: true; cleared: boolean; message: string }> {
  return request('/api/maintenance/clear', { method: 'POST' });
}

/* ------------------------------------------------------------------ *
 *  查看器专用：读取原始字节与本机解码预览
 * ------------------------------------------------------------------ */

/** 预览返回的数据：stl 为二进制/ASCII 三维网格，dxf 为二维图纸文本。 */
export interface PreviewPayload {
  buffer: ArrayBuffer;
  kind: 'stl' | 'dxf';
  engine: string;
  triangles: number;
}

/** 把二进制接口的失败响应统一转成 ApiError，与 request() 的错误契约保持一致。 */
async function binaryError(response: Response): Promise<ApiError> {
  try {
    const data = await response.json();
    return new ApiError(data?.code || 'E_UNKNOWN', data?.message || '读取文件失败。', data?.hint || '', response.status);
  } catch {
    return new ApiError('E_BAD_RESPONSE', '本机服务返回了无法识别的内容。', '', response.status);
  }
}

/** 读取暂存文件的原始字节，供浏览器直读格式（STL / OBJ / PLY / GLB / GLTF / 3MF / DXF）使用。 */
export async function fetchRawFile(fileId: string): Promise<ArrayBuffer> {
  let response: Response;
  try {
    response = await fetch(`/api/files/${fileId}/raw`, { cache: 'no-store', headers: authHeaders() });
  } catch {
    throw new ApiError('E_NETWORK', '无法连接本机服务，请确认应用仍在运行。', '', 0);
  }
  if (!response.ok) throw await binaryError(response);
  return response.arrayBuffer();
}

/**
 * 请求本机把 CAD / IFC / DWG 解码成可渲染的预览（STL 三维网格或 DXF 二维图纸）。
 * 解码引擎所在行与三角面数通过响应头回传，供界面如实展示「由什么引擎生成」。
 */
export async function fetchPreview(fileId: string): Promise<PreviewPayload> {
  let response: Response;
  try {
    response = await fetch(`/api/preview?fileId=${encodeURIComponent(fileId)}`, { cache: 'no-store', headers: authHeaders() });
  } catch {
    throw new ApiError('E_NETWORK', '无法连接本机服务，请确认应用仍在运行。', '', 0);
  }
  if (!response.ok) throw await binaryError(response);
  const kindHeader = (response.headers.get('X-Preview-Kind') || 'stl').toLowerCase();
  const kind: 'stl' | 'dxf' = kindHeader === 'dxf' ? 'dxf' : 'stl';
  const engine = response.headers.get('X-Preview-Engine') || '本机解码引擎';
  const triangles = Number(response.headers.get('X-Preview-Triangles') || '0') || 0;
  return { buffer: await response.arrayBuffer(), kind, engine, triangles };
}

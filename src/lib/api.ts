import type { Capabilities, FileRecord, Job, Posture, QueueState } from '../types';

/** 带稳定错误码的接口异常，便于界面区分“桥接未接入”“超过 100 MB”等情况。 */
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

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(url, init);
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

export function getCapabilities(): Promise<Capabilities> {
  return request<Capabilities>('/api/capabilities');
}

export function getPosture(): Promise<{ posture: Posture }> {
  return request<{ posture: Posture }>('/api/security/posture');
}

export function getJobs(): Promise<{ jobs: Job[]; queue: QueueState }> {
  return request<{ jobs: Job[]; queue: QueueState }>('/api/jobs');
}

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
 */
export function uploadFileWithProgress(
  file: File,
  onProgress: (loaded: number, total: number) => void,
): Promise<{ file: FileRecord }> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `/api/files?name=${encodeURIComponent(file.name)}`);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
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

/** 导入 ZIP / RAR / 7Z 压缩包（带上传进度）。 */
export function uploadArchiveWithProgress(
  file: File,
  onProgress: (loaded: number, total: number) => void,
): Promise<ArchiveResult> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `/api/archive?name=${encodeURIComponent(file.name)}`);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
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

/** 提交转换任务；unit 为 STL 源坐标单位假设，outputFormat 为目标输出格式（默认 STP）。 */
export function createJobs(fileIds: string[], unit?: string, outputFormat?: string): Promise<{ jobs: Job[] }> {
  return request<{ jobs: Job[] }>('/api/convert', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fileIds, unit, outputFormat }),
  });
}

export function cancelJob(jobId: string): Promise<{ ok: true; job: Job }> {
  return request<{ ok: true; job: Job }>(`/api/jobs/${jobId}/cancel`, { method: 'POST' });
}

export function cancelAllJobs(): Promise<{ ok: true; cancelled: number }> {
  return request<{ ok: true; cancelled: number }>('/api/jobs/cancel-all', { method: 'POST' });
}

export function revealOutput(jobId: string): Promise<{ ok: true; directory: string; platform: string }> {
  return request<{ ok: true; directory: string; platform: string }>(`/api/jobs/${jobId}/reveal`, { method: 'POST' });
}

export function deleteUploadedFile(fileId: string): Promise<{ ok: true }> {
  return request<{ ok: true }>(`/api/files/${fileId}`, { method: 'DELETE' });
}

export function clearAllData(): Promise<{ ok: true; cleared: boolean; message: string }> {
  return request('/api/maintenance/clear', { method: 'POST' });
}

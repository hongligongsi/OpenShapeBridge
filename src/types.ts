/** 后端接口返回的数据结构（与 server/ 输出一一对应）。 */

export type FormatKey = 'STL' | 'SLDPRT' | 'SLDASM' | 'PRT' | 'IGES' | 'STEP' | 'X_T' | 'JT' | 'SAT' | '3DM';

export type OutputFormatKey = 'STP' | 'STL' | 'X_T' | 'IGES' | 'SAT' | 'WRL' | 'C4D' | 'DXF' | '3DM';

export interface FormatInfo {
  key: FormatKey;
  label: string;
  name: string;
  exts: string[];
  builtin: boolean;
  note: string;
}

/** 后端声明的可选输出格式；status 决定是否需要本机授权桥接。 */
export interface OutputFormatInfo {
  key: OutputFormatKey;
  label: string;
  ext: string;
  name: string;
  status: 'ready' | 'bridge-required';
  badge?: string;
  note: string;
}

export interface BridgeInfo {
  configured: boolean;
  kind: 'custom' | 'crossmanager' | null;
  label: string;
  detail: string;
  hint: string;
}

export interface EngineInfo {
  id: 'stl' | 'iges' | 'step' | 'native';
  label: string;
  status: 'ready' | 'bridge-required';
  tag: string;
  detail: string;
  formats: string[];
}

export interface UnitInfo {
  key: string;
  label: string;
  scaleToMm: number;
}

export interface Capabilities {
  ok: true;
  app: { name: string; version: string };
  limits: {
    maxFileMB: number;
    maxFileBytes: number;
    largeFileMB: number;
    maxStlTriangles: number;
    maxBatchFiles: number;
    maxArchiveFiles: number;
    retentionHours: number;
  };
  allowedExts: string[];
  archiveExts: string[];
  formats: FormatInfo[];
  outputFormats: OutputFormatInfo[];
  units: UnitInfo[];
  defaultUnit: string;
  output: { key?: string; ext: string; label: string; standard: string; schema: string; unit: string };
  engines: EngineInfo[];
  bridge: BridgeInfo;
}

export interface FileRecord {
  id: string;
  name: string;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  size: number;
  sha256: string;
  createdAt: number;
  builtin: boolean;
  needsBridge: boolean;
  bridgeConfigured: boolean;
  engine: string;
}

export interface JobError {
  code: string;
  message: string;
  hint?: string;
  docs?: string;
}

export interface SourceStats {
  kind?: string;
  triangles?: number;
  vertices?: number;
  edges?: number;
  degenerateDropped?: number;
  openEdges?: number;
  nonManifoldEdges?: number;
}

export interface OutputStats {
  faces?: number;
  closed?: boolean;
  representation?: 'solid' | 'surface';
}

/** STL→STEP 共面三角面合并统计。 */
export interface CoplanarStats {
  enabled: boolean;
  triangles: number;
  faces: number;
  patches: number;
  mergedTriangles: number;
  removedEdges: number;
  removedVertices: number;
}

export interface JobResult {
  engine: string;
  engineDetail?: string;
  sourceFormat?: string;
  sourceUnit?: string;
  outputUnit?: string;
  unitScale?: number;
  representation?: 'solid' | 'surface';
  closed?: boolean;
  faces?: number;
  triangles?: number;
  outputFormat?: string;
  outputExt?: string;
  bytes: number;
  sha256?: string;
  sourceStats?: SourceStats;
  outputStats?: OutputStats;
  coplanar?: CoplanarStats;
  warnings?: string[];
}

export type JobStatus = 'queued' | 'converting' | 'done' | 'error' | 'cancelled';

export interface Job {
  id: string;
  fileId: string;
  name: string;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  size: number;
  inputSha256: string | null;
  outputFormat?: string;
  outputExt?: string;
  downloadName: string;
  status: JobStatus;
  progress: number | null;
  sourceUnit: string | null;
  unitScale: number;
  outputUnit: string;
  phase: string;
  stage: string;
  createdAt: number;
  startedAt: number | null;
  finishedAt: number | null;
  durationMs: number | null;
  needsBridge: boolean;
  outputAvailable: boolean;
  outputExpired: boolean;
  downloadUrl: string | null;
  result: JobResult | null;
  error: JobError | null;
}

export interface QueueState {
  activeId: string | null;
  queued: number;
  converting: number;
}

export interface CheckItem {
  id: string;
  title: string;
  detail: string;
  ok: boolean;
}

export interface CertificateInfo {
  standard: string;
  status: 'certified' | 'in_progress' | 'not_certified';
  statusLabel: string;
  certificateNumber: string | null;
  certificationBody: string | null;
  validUntil: string | null;
  scope: string | null;
  certificateFile?: string | null;
  statement: string;
}

export interface ControlItem {
  id: string;
  title: string;
  detail: string;
  implemented: boolean;
}

export interface LocalDataSummary {
  uploads: { files: number; bytes: number };
  outputs: { files: number; bytes: number };
  temp: { files: number; bytes: number };
  historyRecords: number;
}

export interface Posture {
  generatedAt: string;
  app: { name: string; version: string };
  runtime: {
    bindAddress: string;
    port: number;
    hostGuard: boolean;
    csp: boolean;
    telemetry: boolean;
    externalAssets: boolean;
    builtinEngineNetworkAccess: boolean;
    note: string;
  };
  policy: {
    maxFileMB: number;
    largeFileMB: number;
    retentionHours: number;
    maxStlTriangles: number;
    maxBatchFiles: number;
    deleteInputOnSuccess: boolean;
  };
  checks: CheckItem[];
  certificate: CertificateInfo;
  controls: ControlItem[];
  data: LocalDataSummary;
}

/** 事件流推送的任务事件。 */
export type JobEvent =
  | { type: 'hello'; queue: QueueState; serverTime: number }
  | { type: 'job'; job: Job }
  | { type: 'queue'; activeId: string | null; queued: number; converting: number }
  | { type: 'reset' };

export type ToastTone = 'success' | 'error' | 'info';

export interface ToastMessage {
  id: string;
  tone: ToastTone;
  title: string;
  description?: string;
}

/** 工作台中的一行文件（包含尚未上传成功的本地文件）。 */
export interface WorkbenchItem {
  key: string;
  file: File;
  /** 服务端文件 id；上传成功后才有。 */
  id?: string;
  name: string;
  size: number;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  status: 'uploading' | 'ready' | 'queued' | 'converting' | 'done' | 'error' | 'cancelled';
  progress: number | null;
  phase: string;
  stage: string;
  sha256?: string;
  outputFormat?: string;
  outputExt?: string;
  jobId?: string;
  needsBridge?: boolean;
  bridgeConfigured?: boolean;
  localTriangles?: number;
  result?: JobResult | null;
  error?: JobError | null;
  downloadUrl?: string | null;
  durationMs?: number | null;
  /** 创建任务接口返回的快照：SSE 推送到达前先用它渲染，避免状态短暂回退。 */
  snapshot?: Job | null;
}

/** 在添加阶段就被本机校验拦截的文件。 */
export interface RejectedFile {
  key: string;
  name: string;
  size: number;
  reason: string;
  code:
    | 'E_FILE_TOO_LARGE'
    | 'E_UNSUPPORTED_FORMAT'
    | 'E_EMPTY_FILE'
    | 'E_TOO_MANY_FILES'
    | 'E_DUPLICATE'
    | 'E_MESH_TOO_DENSE'
    | 'E_ARCHIVE_ENCRYPTED'
    | 'E_ARCHIVE_NESTED'
    | 'E_ARCHIVE_CORRUPTED'
    | 'E_ARCHIVE_TOO_MANY_FILES'
    | 'E_ARCHIVE_UNSAFE_PATH';
}

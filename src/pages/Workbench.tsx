import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ChangeEvent, DragEvent } from 'react';
import { Link } from 'react-router-dom';
import {
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  Ban,
  BookOpen,
  CheckCircle2,
  Cpu,
  Download,
  Eye,
  FileWarning,
  FolderArchive,
  FolderOpen,
  FolderUp,
  Gauge,
  HelpCircle,
  Info,
  Layers3,
  Link2,
  LockKeyhole,
  RotateCw,
  Ruler,
  ShieldCheck,
  Sparkles,
  Trash2,
  UploadCloud,
  X,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import { FormatBadge } from '../components/FormatBadge';
import { MeshToSolidArt } from '../components/MeshToSolidArt';
import type { PreviewTarget } from '../components/PreviewSheet';

// Three.js（构建后约 500 KB）只在真正打开预览时才加载，首屏不为它付出代价。
// 代价是预览弹窗第一次打开会有短暂的加载延迟（Suspense fallback 为 null，用户看不到任何占位）。
const PreviewSheet = lazy(() => import('../components/PreviewSheet').then((module) => ({ default: module.PreviewSheet })));
import { Modal } from '../components/Modal';
import { BridgeGuideDialog } from '../components/BridgeGuideDialog';
import { OutputFormatPicker } from '../components/OutputFormatPicker';
import {
  ApiError,
  cancelAllJobs,
  cancelJob,
  createJobs,
  deleteUploadedFile,
  revealOutput,
  uploadArchiveWithProgress,
  uploadFileWithProgress,
} from '../lib/api';
import { extOf, formatBytes, formatDuration, quickBinaryStlTriangles, stripExt, triggerDownload } from '../lib/format';
import { downloadOutputsAsZip } from '../lib/zip';
import type { FormatInfo, FormatKey, Job, JobError, OutputFormatInfo, OutputFormatKey, RejectedFile, WorkbenchItem as WorkItem } from '../types';

/** 由能力表解析当前输出格式对应的扩展名，供队列展示与打包下载使用。能力表未就绪时回落到 stp。 */
function outputExtOf(formats: OutputFormatInfo[] | undefined, key: OutputFormatKey): string {
  return formats?.find((item) => item.key === key)?.ext || 'stp';
}

/**
 * 源文件本身是否还在内存里、可用来重新上传。
 *
 * 为什么不直接判断 item.file 存在：从压缩包解出的条目也带一个 file 字段，但那是压缩包本身，
 * 不是解出来的模型——拿它去「重新上传」会把整个 zip 当成一个 .stl 发给服务端。
 * 所以用两个条件一起判断：大小一致（解出的文件大小 ≠ 压缩包大小）且扩展名一致（zip ≠ stl）。
 */
function canReupload(item: WorkItem): boolean {
  return item.file.size === item.size && extOf(item.file.name).toLowerCase() === item.ext.toLowerCase();
}

/** 一次添加里通过本机校验、等待上传的候选文件。 */
interface Candidate {
  key: string;
  file: File;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  localTriangles?: number;
}

/**
 * 浏览器把拖入的文件夹暴露为 FileSystemEntry；DOM 类型里没有 webkitGetAsEntry，
 * 这里只声明实际用到的字段：文件取 file()、目录取 createReader()。
 */
interface FsEntry {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
  file?: (success: (file: File) => void, error?: (err: unknown) => void) => void;
  createReader?: () => {
    readEntries: (success: (entries: FsEntry[]) => void, error?: (err: unknown) => void) => void;
  };
}

/** 递归展开拖入的文件夹：readEntries 每次只返回一批，需要循环读到空批；层级限制 6 层防止异常嵌套。 */
async function collectDroppedFiles(entry: FsEntry, out: File[], depth = 0): Promise<void> {
  if (depth > 6) return;
  if (entry.isFile && entry.file) {
    const file = await new Promise<File | null>((resolve) => {
      entry.file!((value) => resolve(value), () => resolve(null));
    });
    if (file) out.push(file);
    return;
  }
  if (!entry.isDirectory || !entry.createReader) return;
  const reader = entry.createReader();
  const children: FsEntry[] = [];
  for (;;) {
    const batch = await new Promise<FsEntry[]>((resolve) => {
      reader.readEntries((entries) => resolve(entries), () => resolve([]));
    });
    if (batch.length === 0) break;
    children.push(...batch);
  }
  for (const child of children) await collectDroppedFiles(child, out, depth + 1);
}

const SAMPLE_GEAR = { path: '/samples/spur_gear.stl', name: 'spur_gear.stl', label: '直齿轮 STL' };
const SAMPLE_BLOCK = { path: '/samples/mounting_block.igs', name: 'mounting_block.igs', label: '安装块 IGES' };

/** 首屏「支持转换的文件格式」展示顺序：优先对齐需求清单，未知的新格式自动追加到末尾。 */
const FORMAT_SUMMARY_ORDER: FormatKey[] = ['STEP', 'SLDPRT', 'SLDASM', 'PRT', 'IGES', 'X_T', 'JT', '3DM', 'SAT', 'STL'];
/** 同一格式的常见别名合并展示，避免列表里出现两个含义相同的名字。 */
const FORMAT_SUMMARY_ALIAS: Partial<Record<FormatKey, string>> = {
  STEP: 'STEP / STP',
  IGES: 'IGES / IGS',
};

/** 把能力接口返回的格式表压成一行可读清单，内容完全由后端驱动。 */
function summarizeFormats(formats: FormatInfo[]): string {
  const byKey = new Map(formats.map((item) => [item.key, item]));
  const ordered = [
    ...FORMAT_SUMMARY_ORDER.filter((key) => byKey.has(key)),
    ...formats.map((item) => item.key).filter((key) => !FORMAT_SUMMARY_ORDER.includes(key)),
  ];
  return ordered.map((key) => FORMAT_SUMMARY_ALIAS[key] || byKey.get(key)?.label || key).join('、');
}

/**
 * 把后端 Job 的实时状态投射到列表行上（SSE 推送的 jobs 始终是最新数据源）。
 *
 * 列表里每一行（WorkbenchItem）有两份可能的状态来源，按优先级取：
 *   1. AppContext 里由 SSE 维护的 jobs：任务一旦创建，后续所有进度都从这里来，永远是最新。
 *   2. item.snapshot：创建任务接口同步返回的那份快照。SSE 事件有可能比 HTTP 响应晚到几毫秒，
 *      这段时间用快照渲染可以避免状态短暂回退（例如先显示 ready 再跳到 queued）。
 * 都没有（还没上传完 / 上传失败）就直接用 item 自身的本地状态（uploading / error）。
 *
 * status=done 时进度强制为 100：worker 最后一条 progress 可能是 96（校验阶段），done 事件里 progress
 * 字段虽然也是 100，但这里不依赖它，保证视觉上进度条一定走满。
 */
function resolveView(item: WorkItem, jobs: Job[]): WorkItem {
  const job = item.jobId ? jobs.find((entry) => entry.id === item.jobId) : undefined;
  const source = job || item.snapshot;
  if (!source) return item;
  return {
    ...item,
    status: source.status,
    progress: source.status === 'done' ? 100 : source.progress,
    phase: source.phase,
    stage: source.stage,
    result: source.result,
    error: source.error,
    downloadUrl: source.downloadUrl,
    durationMs: source.durationMs,
    outputFormat: source.outputFormat,
    outputExt: source.outputExt,
  };
}

/**
 * 把任意异常归一化成可展示的 JobError。
 * ApiError（api.ts 抛出的）保留服务端给的 code / hint——前端靠 code 做分支（如 E_FILE_NOT_FOUND 触发重新上传）；
 * 其他异常（网络错误、JSON 解析失败等）统一记为 E_UNKNOWN，只保证有一句人话可显示。
 */
function toJobError(error: unknown, fallback: string): JobError {
  if (error instanceof ApiError) return { code: error.code, message: error.message, hint: error.hint };
  const message = error instanceof Error && error.message ? error.message : fallback;
  return { code: 'E_UNKNOWN', message };
}

interface RowProps {
  item: WorkItem;
  onPreview: () => void;
  onDownload: () => void;
  onRemove: () => void;
  onRetry: () => void;
  onCancel: () => void;
  onReveal: () => void;
  onBridge: () => void;
}

/** 队列中的一行文件：左侧格式徽标，中间名称/元信息/进度，右侧操作。 */
function FileRow({ item, onPreview, onDownload, onRemove, onRetry, onCancel, onReveal, onBridge }: RowProps) {
  const busy = item.status === 'uploading' || item.status === 'queued' || item.status === 'converting';
  const cancellable = item.status === 'queued' || item.status === 'converting';
  const needsBridge = item.status === 'ready' && !!item.needsBridge && !item.bridgeConfigured;
  // 只有能真实度量的阶段才有百分比；其余显示无数字的处理中状态。
  const pct = item.progress === null || item.progress === undefined
    ? null
    : Math.max(0, Math.min(100, Math.round(item.progress)));
  const triangles = item.result?.sourceStats?.triangles ?? item.localTriangles;
  const coplanar = item.result?.coplanar;
  const outputExt = (item.outputExt || 'stp').toUpperCase();

  const meta: string[] = [formatBytes(item.size), item.formatLabel];
  if (triangles) meta.push(`${triangles.toLocaleString('en-US')} 三角面`);
  if (item.result?.faces) {
    meta.push(coplanar?.enabled && coplanar.mergedTriangles > 0
      ? `共面合并 ${coplanar.triangles.toLocaleString('en-US')} → ${item.result.faces.toLocaleString('en-US')} 面`
      : `STEP ${item.result.faces.toLocaleString('en-US')} 面`);
  }
  if (item.result?.triangles) meta.push(`输出 ${item.result.triangles.toLocaleString('en-US')} 三角面`);
  if (item.durationMs) meta.push(formatDuration(item.durationMs));

  const pill: Record<WorkItem['status'], { label: string; tone: string }> = {
    uploading: { label: '上传中', tone: 'progress' },
    ready: { label: needsBridge ? '需授权桥接' : '已就绪', tone: needsBridge ? 'warn' : 'neutral' },
    queued: { label: '排队中', tone: 'neutral' },
    converting: { label: '转换中', tone: 'progress' },
    done: { label: '已完成', tone: 'ok' },
    error: { label: '失败', tone: 'error' },
    cancelled: { label: '已取消', tone: 'neutral' },
  };

  const warnings = item.result?.warnings?.length || 0;

  return (
    <li className={`file-row file-row--${item.status}`} data-testid="file-row">
      <FormatBadge formatKey={item.formatKey} label={item.formatLabel} size="md" />
      <div className="file-row__main">
        <div className="file-row__top">
          <span className="file-row__name" title={item.name}>{item.name}</span>
          <span className={`status-pill status-pill--${pill[item.status].tone}`}>
            {busy ? <span className="status-pill__dot" aria-hidden="true" /> : null}
            {pill[item.status].label}
          </span>
        </div>
        <div className="file-row__meta">{meta.join(' · ')}</div>

        {busy ? (
          <div className="file-row__progress">
            <div
              className={`progress ${pct === null ? 'progress--indeterminate' : ''}`}
              role="progressbar"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={pct ?? undefined}
              aria-label={`${item.name} ${pct === null ? '处理中' : '处理进度'}`}
            >
              <span className="progress__fill" style={pct === null ? undefined : { width: `${Math.max(4, pct)}%` }} />
            </div>
            <span className="file-row__stage">
              {item.stage || (item.status === 'queued' ? '等待前一个文件完成' : '处理中…')}
              {pct !== null && (item.status === 'converting' || item.status === 'uploading') ? ` · ${pct}%` : ''}
            </span>
          </div>
        ) : null}

        {item.status === 'done' ? (
          <div className="file-row__stage file-row__stage--done">
            <CheckCircle2 size={13} />
            <span>
              {outputExt === 'STP'
                ? item.result?.representation === 'solid'
                  ? '封闭实体（网格型 STEP），可在 CAD 中作为实体打开'
                  : item.result?.representation === 'surface'
                    ? '曲面壳体（网格型 STEP）：源模型存在开放边或非流形边'
                    : '转换完成（网格型 STEP）'
                : `转换完成，已输出 ${outputExt} 文件；请在目标软件中复核几何与尺寸`}
              {item.result?.sourceUnit && item.result.sourceUnit !== 'mm'
                ? ` · 源单位 ${item.result.sourceUnit} → mm`
                : ''}
              {coplanar?.enabled && coplanar.mergedTriangles > 0
                ? ` · 共面合并省去 ${coplanar.removedEdges.toLocaleString('en-US')} 条片内边`
                : ''}
              {warnings > 0 ? ` · ${warnings} 条质量提示` : ''}
            </span>
          </div>
        ) : null}

        {item.status === 'error' ? (
          <div className="file-row__error" role="alert">
            <AlertCircle size={14} />
            <div>
              <strong>{item.error?.message || '转换失败'}</strong>
              {item.error?.hint ? <span>{item.error.hint}</span> : null}
            </div>
          </div>
        ) : null}

        {needsBridge ? (
          <div className="file-row__stage file-row__stage--bridge">
            <LockKeyhole size={13} />
            <span>文件已暂存在本机。该格式需要接入你拥有合法授权的本机转换引擎后才能输出 {outputExt}。</span>
          </div>
        ) : null}
      </div>

      <div className="file-row__actions">
        {item.status === 'done' && item.downloadUrl ? (
          <>
            {item.formatKey === 'STL' ? (
              <button type="button" className="button button--ghost button--sm" onClick={onPreview}>
                <Eye size={15} /> 预览
              </button>
            ) : null}
            <button type="button" className="button button--ghost button--sm" onClick={onReveal} title="在系统文件管理器中定位输出文件">
              <FolderOpen size={15} /> 输出位置
            </button>
            <button type="button" className="button button--primary button--sm" onClick={onDownload}>
              <Download size={15} /> 下载 {outputExt}
            </button>
          </>
        ) : null}
        {item.status === 'error' || item.status === 'cancelled' ? (
          <button type="button" className="button button--ghost button--sm" onClick={onRetry}>
            <RotateCw size={15} /> 重试
          </button>
        ) : null}
        {cancellable ? (
          <button type="button" className="button button--ghost button--sm" onClick={onCancel}>
            <Ban size={14} /> 取消
          </button>
        ) : null}
        {needsBridge ? (
          <button type="button" className="button button--ghost button--sm" onClick={onBridge}>
            <LockKeyhole size={15} /> 桥接指引
          </button>
        ) : null}
        <button
          type="button"
          className="icon-button icon-button--quiet"
          aria-label={`从列表移除 ${item.name}`}
          title={busy ? '任务进行中，暂时无法移除' : '从列表移除'}
          disabled={busy}
          onClick={onRemove}
        >
          <X size={16} />
        </button>
      </div>
    </li>
  );
}

/** 转换工作台：拖拽 → 本机校验 → 上传暂存 → 串行转换 → 预览与下载。 */
export function Workbench() {
  const { caps, jobs, connected, resetToken, notify } = useApp();

  const [items, setItems] = useState<WorkItem[]>([]);
  const [rejected, setRejected] = useState<RejectedFile[]>([]);
  const [dragActive, setDragActive] = useState(false);
  const [pendingLarge, setPendingLarge] = useState<{ candidates: Candidate[]; large: Candidate[] } | null>(null);
  const [bridgeOpen, setBridgeOpen] = useState(false);
  const [sampleBusy, setSampleBusy] = useState<string | null>(null);
  const [preview, setPreview] = useState<PreviewTarget | null>(null);
  const [zipBusy, setZipBusy] = useState(false);
  const [retryBusy, setRetryBusy] = useState(false);
  const [unit, setUnit] = useState('mm');
  const [outputFormat, setOutputFormat] = useState<OutputFormatKey>('STP');
  const [guideOpen, setGuideOpen] = useState(false);

  const inputRef = useRef<HTMLInputElement>(null);
  const dragDepth = useRef(0);
  const keyRef = useRef(0);

  // 异步回调（上传、SSE）中需要读到最新的 items 与 caps，用 ref 镜像避免闭包过期。
  const itemsRef = useRef<WorkItem[]>([]);
  itemsRef.current = items;
  const capsRef = useRef(caps);
  capsRef.current = caps;
  const unitRef = useRef(unit);
  unitRef.current = unit;
  const outputFormatRef = useRef(outputFormat);
  outputFormatRef.current = outputFormat;

  // 首次拿到 capabilities 后以服务端默认值初始化单位与输出格式。
  useEffect(() => {
    if (caps?.defaultUnit) setUnit(caps.defaultUnit);
  }, [caps?.defaultUnit]);
  useEffect(() => {
    const key = caps?.output?.key;
    if (key && caps?.outputFormats?.some((item) => item.key === key)) {
      setOutputFormat(key as OutputFormatKey);
    }
  }, [caps?.output?.key, caps?.outputFormats]);

  /** 扩展名 → 格式定义（小写）。 */
  const formatByExt = useMemo(() => {
    const map = new Map<string, FormatInfo>();
    (caps?.formats || []).forEach((format) => format.exts.forEach((ext) => map.set(ext.toLowerCase(), format)));
    return map;
  }, [caps]);
  const formatByExtRef = useRef(formatByExt);
  formatByExtRef.current = formatByExt;

  /** 仅更新某一行；函数式 setState 保证并发上传时互不覆盖。 */
  const patchItem = useCallback((key: string, patch: Partial<WorkItem>) => {
    setItems((prev) => prev.map((item) => (item.key === key ? { ...item, ...patch } : item)));
  }, []);

  /**
   * 按当前选中的单位与输出格式提交一个已上传文件；失败时抛出异常，由调用方决定如何呈现。
   * 用 ref 读取而不是把 unit / outputFormat 放进依赖：这两人是用户随时可改的设置，
   * 如果作为依赖，每次切换都会让 startUploads / retryItem 等下游回调全部重建，没有必要。
   */
  const submitJob = useCallback(async (fileId: string): Promise<Job> => {
    const { jobs: created } = await createJobs([fileId], unitRef.current, outputFormatRef.current);
    const job = created[0];
    if (!job) throw new ApiError('E_BAD_RESPONSE', '本机服务没有返回任务信息。', '', 0);
    return job;
  }, []);

  /**
   * 为已上传的文件创建转换任务；结果先写入 snapshot，SSE 推送后由 jobs 覆盖（见 resolveView）。
   * 失败时把该行标为 error 并弹通知——这是「上传成功但没能入队」的情况，文件仍在暂存区，
   * 用户看到的错误提示会说明原因，点重试会再次尝试入队。
   */
  const startJob = useCallback(async (key: string, fileId: string) => {
    try {
      const job = await submitJob(fileId);
      patchItem(key, { jobId: job.id, snapshot: job });
    } catch (error) {
      const jobError = toJobError(error, '无法开始转换');
      patchItem(key, { status: 'error', stage: '无法开始转换', error: jobError, progress: 0, jobId: undefined, snapshot: null });
      notify('error', '无法开始转换', jobError.message);
    }
  }, [notify, patchItem, submitJob]);

  /**
   * 逐个上传候选文件：上传完成立即创建转换任务，
   * 这样第一个文件开始转换时，后面的文件仍在安静地上传。
   *
   * 为什么上传是串行（for + await）而不是并行：
   *   - 浏览器对同一主机只允许有限并发连接（通常 6 个），并行传多个大文件会互相挤占，单个进度反而更慢；
   *   - 串行让进度条一个接一个地走，用户能清楚知道「现在在传哪个」；
   *   - 服务端本来就是串行转换，先传完的先转换，整体吞吐与并行上传基本一致。
   *
   * 上传进度上限钉在 99：只有服务端返回 201 才算真的完成，避免进度条走到 100 却紧接着显示失败。
   * 原生 CAD 格式若未接入桥接引擎，文件仍会上传暂存（needsBridge），但不创建任务——
   * 这样用户接入桥接后可以直接重试，不必重新找文件。
   *
   * 同 key 的旧行会被替换：retryItem 走重新上传路径时复用原 key，列表里不会多出一行。
   */
  const startUploads = useCallback(async (candidates: Candidate[]) => {
    const fresh: WorkItem[] = candidates.map((candidate) => ({
      key: candidate.key,
      file: candidate.file,
      name: candidate.file.name,
      size: candidate.file.size,
      ext: candidate.ext,
      formatKey: candidate.formatKey,
      formatLabel: candidate.formatLabel,
      outputFormat: outputFormatRef.current,
      outputExt: outputExtOf(capsRef.current?.outputFormats, outputFormatRef.current),
      status: 'uploading',
      progress: 0,
      phase: 'upload',
      stage: '正在上传到本机暂存区…',
      localTriangles: candidate.localTriangles,
      error: null,
      snapshot: null,
    }));
    setItems((prev) => [...prev.filter((item) => !fresh.some((row) => row.key === item.key)), ...fresh]);

    for (const candidate of candidates) {
      try {
        const { file: record } = await uploadFileWithProgress(candidate.file, (loaded, total) => {
          const pct = Math.min(99, Math.round((loaded / Math.max(total, 1)) * 100));
          setItems((prev) => prev.map((item) => (
            item.key === candidate.key && item.status === 'uploading'
              ? { ...item, progress: pct, stage: pct >= 99 ? '正在校验并写入暂存区…' : '正在上传到本机暂存区…' }
              : item
          )));
        });
        const bridgeMissing = record.needsBridge && !record.bridgeConfigured;
        patchItem(candidate.key, {
          id: record.id,
          sha256: record.sha256,
          size: record.size,
          needsBridge: record.needsBridge,
          bridgeConfigured: record.bridgeConfigured,
          status: 'ready',
          progress: 100,
          stage: bridgeMissing ? '需要接入桥接引擎后才能转换' : '已就绪，正在加入队列',
          error: null,
        });
        if (!bridgeMissing) await startJob(candidate.key, record.id);
      } catch (error) {
        const jobError = toJobError(error, '上传失败');
        patchItem(candidate.key, { status: 'error', progress: 0, stage: '上传失败', error: jobError });
        notify('error', `「${candidate.file.name}」未能加入队列`, jobError.message);
      }
    }
  }, [notify, patchItem, startJob]);

  /**
   * 解包 ZIP / RAR / 7Z，把包内每个受支持文件登记为独立上传项并依次加入队列。
   *
   * 解包完全在服务端完成（见 archive.go）：浏览器只负责把压缩包发过去，再按返回的 files / rejected
   * 两张列表分别渲染。所以这些条目一出生就是 ready 状态、带着服务端分配的 id，不经过 uploading。
   *
   * 每个条目的 file 字段存的是压缩包本身（浏览器拿不到解出来的 File 对象），因此：
   *   - 预览按钮对它们不可用（openPreview 里按大小 / 扩展名判断后会把 file 置空）；
   *   - 暂存副本丢失后不能靠 canReupload 重新上传，只能让用户重新拖压缩包。
   *
   * rejected 列表最多保留 40 条，避免一个装了几百个无关文件的压缩包把页面撑爆。
   */
  const ingestArchive = useCallback(async (file: File) => {
    try {
      const result = await uploadArchiveWithProgress(file, () => {});
      const fresh: WorkItem[] = result.files.map((record) => ({
        key: `w${++keyRef.current}`,
        file,
        name: record.name,
        size: record.size,
        ext: record.ext,
        formatKey: record.formatKey,
        formatLabel: record.formatLabel,
        outputFormat: outputFormatRef.current,
        outputExt: outputExtOf(capsRef.current?.outputFormats, outputFormatRef.current),
        status: 'ready',
        progress: 100,
        phase: 'upload',
        stage: '已从压缩包解出，正在加入队列',
        id: record.id,
        sha256: record.sha256,
        needsBridge: record.needsBridge,
        bridgeConfigured: record.bridgeConfigured,
        error: null,
        snapshot: null,
      }));
      if (fresh.length > 0) {
        setItems((prev) => [...prev, ...fresh]);
        for (const item of fresh) {
          if (item.needsBridge && !item.bridgeConfigured) continue;
          await startJob(item.key, item.id as string);
        }
      }
      if (result.rejected.length > 0) {
        setRejected((prev) => [...prev, ...result.rejected.map((row) => ({
          key: `r${++keyRef.current}`,
          name: row.name,
          size: row.size,
          reason: row.reason,
          code: (row.code as RejectedFile['code']) || 'E_UNSUPPORTED_FORMAT',
        }))].slice(-40));
      }
      notify('success', `已从 ${file.name} 解出 ${result.files.length} 个文件`,
        result.rejected.length ? `另有 ${result.rejected.length} 个文件未加入队列。` : undefined);
    } catch (error) {
      const jobError = toJobError(error, '压缩包读取失败');
      setRejected((prev) => [...prev, {
        key: `r${++keyRef.current}`,
        name: file.name,
        size: file.size,
        reason: `${jobError.message}${jobError.hint ? `。${jobError.hint}` : ''}`,
        code: (jobError.code as RejectedFile['code']) || 'E_ARCHIVE_CORRUPTED',
      }].slice(-40));
      notify('error', `「${file.name}」无法导入`, jobError.message);
    }
  }, [notify, startJob]);

  /**
   * 在添加到队列前做完整本机校验：格式、空文件、大小、重复、数量、STL 面数。
   *
   * 所有校验都在浏览器里完成，被拦下的文件一个字节都不会发给服务端（隐私页「本机校验阶段就被拦截」的说法由此而来）。
   * 校验顺序按「越便宜越先」排：扩展名与大小只看元数据，STL 面数需要读文件头（quickBinaryStlTriangles），
   * 所以放在最后、且只对二进制 STL 做（ASCII STL 的面数要解析全文，成本高，交给服务端）。
   *
   * 去重签名是「文件名 + 大小」：不做内容哈希——对 100 MB 文件算哈希要读完整文件，不值得；
   * 同名同大小在实际使用中已经足够区分「用户重复拖了同一个文件」这种情况。
   *
   * 压缩包不占 maxBatchFiles 名额：它的文件数由服务端按 maxArchiveFiles 单独限制，这里只做去重。
   * ingestArchive 是 fire-and-forget（void）：压缩包上传与解包耗时长，不该阻塞其他文件的校验与上传。
   *
   * 只要有任何一个候选文件达到「大文件」阈值，整批都先不传，交给确认弹窗（pendingLarge）让用户决定。
   */
  const handleFiles = useCallback(async (fileList: File[]) => {
    const current = capsRef.current;
    if (!current || fileList.length === 0) return;
    const { limits } = current;
    const existing = itemsRef.current;
    const seen = new Set(existing.map((item) => `${item.name.toLowerCase()}::${item.size}`));
    const candidates: Candidate[] = [];
    const rejects: RejectedFile[] = [];

    for (const file of fileList) {
      const key = `w${++keyRef.current}`;
      const ext = extOf(file.name);
      const format = formatByExtRef.current.get(ext);
      const isArchive = current.archiveExts.includes(ext);
      const reject = (code: RejectedFile['code'], reason: string) => {
        rejects.push({ key, name: file.name || '未命名文件', size: file.size, reason, code });
      };

      if (!format && !isArchive) {
        reject('E_UNSUPPORTED_FORMAT', `不支持 .${ext || '未知'} 格式，当前支持 ${[...current.allowedExts, ...current.archiveExts].map((item) => '.' + item).join('、')}`);
        continue;
      }
      if (file.size === 0) {
        reject('E_EMPTY_FILE', '文件内容为空，没有可转换的几何数据');
        continue;
      }
      if (file.size > limits.maxFileBytes) {
        reject('E_FILE_TOO_LARGE', `文件 ${formatBytes(file.size)}，超过单文件 ${limits.maxFileMB} MB 上限`);
        continue;
      }
      const signature = `${file.name.toLowerCase()}::${file.size}`;
      if (seen.has(signature)) {
        reject('E_DUPLICATE', '列表中已有同名同大小的文件');
        continue;
      }
      if (existing.length + candidates.length >= limits.maxBatchFiles && !isArchive) {
        reject('E_TOO_MANY_FILES', `一次最多处理 ${limits.maxBatchFiles} 个文件，请分批添加`);
        continue;
      }
      if (isArchive) {
        seen.add(signature);
        void ingestArchive(file);
        continue;
      }
      if (!format) continue;

      let localTriangles: number | undefined;
      if (format.key === 'STL') {
        localTriangles = await quickBinaryStlTriangles(file);
        if (localTriangles !== undefined && localTriangles > limits.maxStlTriangles) {
          const approxMb = Math.round((limits.maxStlTriangles * 50) / (1024 * 1024));
          reject(
            'E_MESH_TOO_DENSE',
            `约 ${localTriangles.toLocaleString('en-US')} 个三角面，超过内置引擎上限 ${limits.maxStlTriangles.toLocaleString('en-US')} 面（约 ${approxMb} MB 的二进制 STL）；请先在建模软件中简化网格`,
          );
          continue;
        }
      }

      seen.add(signature);
      candidates.push({ key, file, ext, formatKey: format.key, formatLabel: format.label, localTriangles });
    }

    if (rejects.length > 0) {
      setRejected((prev) => [...prev, ...rejects].slice(-40));
      notify('info', `${rejects.length} 个文件未加入队列`, '已在列表下方说明原因，文件没有上传。');
    }
    if (candidates.length === 0) return;

    const largeBytes = limits.largeFileMB * 1024 * 1024;
    const large = candidates.filter((candidate) => candidate.file.size >= largeBytes);
    if (large.length > 0) {
      setPendingLarge({ candidates, large });
      return;
    }
    void startUploads(candidates);
  }, [ingestArchive, notify, startUploads]);

  // “彻底清除”后同步清空工作台列表（服务端已删除全部文件与记录）。
  const lastReset = useRef(resetToken);
  useEffect(() => {
    if (lastReset.current === resetToken) return;
    lastReset.current = resetToken;
    setItems([]);
    setRejected([]);
    setPendingLarge(null);
    setPreview(null);
  }, [resetToken]);

  const onPickFiles = (event: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(event.target.files || []);
    event.target.value = '';
    void handleFiles(files);
  };

  const onDragEnter = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    dragDepth.current += 1;
    if (event.dataTransfer?.types?.includes('Files')) setDragActive(true);
  };
  const onDragOver = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
  };
  const onDragLeave = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    dragDepth.current = Math.max(0, dragDepth.current - 1);
    if (dragDepth.current === 0) setDragActive(false);
  };
  const onDrop = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    dragDepth.current = 0;
    setDragActive(false);
    // 必须在 drop 回调的同步阶段读取 entry：一旦进入异步，浏览器会清空 DataTransferItem。
    const entries: FsEntry[] = [];
    for (const item of Array.from(event.dataTransfer?.items || [])) {
      const withEntry = item as DataTransferItem & { webkitGetAsEntry?: () => FsEntry | null };
      if (typeof withEntry.webkitGetAsEntry !== 'function') continue;
      const entry = withEntry.webkitGetAsEntry();
      if (entry) entries.push(entry);
    }
    // 拖入文件夹时浏览器把它当成单个文件，这里展开目录后走同一套校验与上传流程
    if (entries.some((entry) => entry.isDirectory)) {
      void (async () => {
        const collected: File[] = [];
        for (const entry of entries) await collectDroppedFiles(entry, collected);
        if (collected.length === 0) {
          notify('info', '文件夹里没有可读取的文件', '请确认文件夹非空，并有读取权限。');
          return;
        }
        await handleFiles(collected);
      })();
      return;
    }
    const files = Array.from(event.dataTransfer?.files || []);
    void handleFiles(files);
  };

  const loadSample = async (sample: { path: string; name: string; label: string }) => {
    setSampleBusy(sample.path);
    try {
      const response = await fetch(sample.path);
      if (!response.ok) throw new Error('示例文件缺失');
      const blob = await response.blob();
      const file = new File([blob], sample.name, { type: 'application/octet-stream' });
      await handleFiles([file]);
    } catch (error) {
      notify('error', '示例加载失败', error instanceof Error ? error.message : '请稍后重试');
    } finally {
      setSampleBusy(null);
    }
  };

  /**
   * 从列表移除一行（行尾的 × 按钮）。正在上传 / 排队 / 转换中的行不允许移除——那会给用户
   * 「任务已停止」的错觉，而服务端其实还在跑；想停止应当用「取消」。
   * 已上传但尚未成功转换的文件顺手通知服务端删掉暂存副本；已完成的不用删，服务端成功时已经删了。
   * 失败 / 取消但有 jobId 的也不删：它们的暂存副本是「重试」的前提，交给服务端按保留期处理。
   */
  const removeItem = useCallback((item: WorkItem) => {
    if (item.status === 'uploading' || item.status === 'queued' || item.status === 'converting') return;
    // 已上传但尚未成功转换的文件，同时通知服务端删除暂存副本，避免占用磁盘。
    if (item.id && item.status !== 'done') void deleteUploadedFile(item.id).catch(() => {});
    setItems((prev) => prev.filter((entry) => entry.key !== item.key));
  }, []);

  /**
   * 重试失败或已取消的条目。三条路径，按「尽量少让用户等待」排序：
   *
   *   1. 有 id（文件已上传过）→ 直接重新提交任务。失败与取消都不会删服务端的输入副本，这是最快的路径。
   *      提交前把 jobId / snapshot 清掉：否则 resolveView 会继续用旧任务的 error / cancelled 状态覆盖
   *      我们刚设置的 ready，行看起来像没反应。
   *   2. 提交时服务端回 E_FILE_NOT_FOUND（410）→ 暂存副本已不在（服务重启、超过保留期、磁盘清理）。
   *      此前这里会原样报错，而 id 又不会被清掉，用户再点还是同一个错——永远修不好。
   *      现在只要源文件还在内存里（canReupload）就自动走重新上传，用户无感。
   *   3. 没有 id（当初上传就失败）→ 重新上传。
   *
   * 重试用的是「当前」选中的单位与输出格式，而不是原任务的：用户可能正是为了换个格式才重试。
   * 成功后用返回的 job 同步 outputFormat / outputExt，让行上的「下载 XX」按钮立即反映新格式。
   */
  const retryItem = useCallback(async (item: WorkItem) => {
    if (item.status !== 'error' && item.status !== 'cancelled') return;
    if (item.id) {
      // 文件仍在本机暂存区：直接重新排队（失败与取消都不会删除输入文件）。
      patchItem(item.key, { status: 'ready', stage: '正在重新加入队列…', error: null, jobId: undefined, snapshot: null, progress: 0 });
      try {
        const job = await submitJob(item.id);
        patchItem(item.key, { jobId: job.id, snapshot: job, outputFormat: job.outputFormat, outputExt: job.outputExt });
        return;
      } catch (error) {
        const jobError = toJobError(error, '无法开始转换');
        // 暂存副本已被清理（服务重启、超过保留期或磁盘清理）：源文件还在内存里就直接重新上传，
        // 不让用户对着同一个「找不到文件」反复点重试却始终失败。
        if (jobError.code === 'E_FILE_NOT_FOUND' && canReupload(item)) {
          await startUploads([{
            key: item.key, file: item.file, ext: item.ext,
            formatKey: item.formatKey, formatLabel: item.formatLabel, localTriangles: item.localTriangles,
          }]);
          return;
        }
        patchItem(item.key, { status: 'error', stage: '无法开始转换', error: jobError, progress: 0, jobId: undefined, snapshot: null });
        notify('error', '无法开始转换', jobError.message);
        return;
      }
    }
    const candidate: Candidate = {
      key: item.key,
      file: item.file,
      ext: item.ext,
      formatKey: item.formatKey,
      formatLabel: item.formatLabel,
      localTriangles: item.localTriangles,
    };
    await startUploads([candidate]);
  }, [notify, patchItem, startUploads, submitJob]);

  /**
   * 需求 §22.1 第 5 条：一键重试全部失败项。逐个串行提交，暂存副本已清理的会自动重新上传。
   *
   * 从 itemsRef 读而不是 items：这是事件处理器，拿到的 items 可能是上一次渲染的闭包；
   * ref 每次渲染都同步更新，保证看到的失败列表是最新的。
   * retryBusy 锁防止重复点击：retryItem 一开始就把行改成 ready，但 React 状态更新是异步的，
   * 连点两下会让同一行被提交两次（服务端会去重返回同一任务，但前端会多弹一次通知）。
   */
  const retryFailed = useCallback(async () => {
    if (retryBusy) return;
    const failed = itemsRef.current.filter((item) => item.status === 'error');
    if (failed.length === 0) return;
    setRetryBusy(true);
    try {
      for (const item of failed) await retryItem(item);
    } finally {
      setRetryBusy(false);
    }
  }, [retryBusy, retryItem]);

  /**
   * 移除所有已结束的条目（完成 / 失败 / 已取消 / 待桥接 / 上传失败）；仍在处理的保留。
   *
   * 与「继续转换」的区别只有一点：这里不清空下方的「未加入队列」提示、也不聚焦文件选择框，
   * 纯粹是整理列表。「继续转换」则是完整的「回到初始状态」。两者对已结束条目的处理完全一致。
   *
   * 只对「有暂存 id 但从未成功入队」的条目调删除接口：这类文件在服务端只有暂存登记、没有任务记录，
   * 服务不重启的话保留期清理不会碰它们（登记本身就算「仍被引用」），不清就会一直躺在 uploads/ 里。
   * 有 jobId 的条目交给服务端按保留期处理。
   */
  const clearList = () => {
    const keep = (item: WorkItem) =>
      item.status === 'uploading' || item.status === 'queued' || item.status === 'converting';
    // 尚未进入队列的暂存文件顺手通知服务端删除，避免占用磁盘；有任务的条目由服务端按保留期处理。
    items.forEach((item) => {
      if (!keep(item) && item.id && !item.jobId) void deleteUploadedFile(item.id).catch(() => {});
    });
    const kept = items.filter(keep);
    setItems(kept);
    if (kept.length > 0) notify('info', '已清空已结束的条目', '正在上传或转换的文件会继续完成。');
  };

  /**
   * 需求 §4.4「继续转换」：清理已完成/失败/取消的条目，回到初始选择状态。
   * 清理逻辑与 clearList 相同，额外做两件事：清空「未加入队列」提示、把焦点放回文件选择框——
   * 用户点这个按钮的意图就是「我还要转别的」，直接把下一步递到手边。
   */
  const continueConverting = () => {
    const active = items.filter((item) =>
      item.status === 'uploading' || item.status === 'queued' || item.status === 'converting');
    items.forEach((item) => {
      if (item.id && !item.jobId && item.status !== 'uploading') void deleteUploadedFile(item.id).catch(() => {});
    });
    setItems(active);
    setRejected([]);
    inputRef.current?.focus();
  };

  /** 取消单个排队中或正在转换的任务。 */
  const cancelItem = async (item: WorkItem) => {
    if (!item.jobId) return;
    try {
      await cancelJob(item.jobId);
      notify('info', `已取消「${item.name}」`, '已完成的其他文件不受影响，可重新加入队列。');
    } catch (error) {
      notify('error', '取消失败', error instanceof Error ? error.message : '请稍后重试');
    }
  };

  /** 取消整个批次（排队中 + 正在转换），已完成结果保留。 */
  const cancelBatch = async () => {
    try {
      const { cancelled } = await cancelAllJobs();
      notify('info', `已取消 ${cancelled} 个任务`, '已完成的结果保留，未完成的任务不会显示为成功。');
    } catch (error) {
      notify('error', '取消批次失败', error instanceof Error ? error.message : '请稍后重试');
    }
  };

  /** 在系统文件管理器中定位输出文件。 */
  const revealItem = async (item: WorkItem) => {
    if (!item.jobId) return;
    try {
      const result = await revealOutput(item.jobId);
      notify('success', '已打开输出所在位置', result.directory);
    } catch (error) {
      notify('error', '无法打开输出位置', error instanceof Error ? error.message : '请直接下载输出文件');
    }
  };

  const viewItems = useMemo(() => items.map((item) => resolveView(item, jobs)), [items, jobs]);

  const stats = useMemo(() => {
    const done = viewItems.filter((item) => item.status === 'done').length;
    const converting = viewItems.filter((item) => item.status === 'converting').length;
    const queued = viewItems.filter((item) => item.status === 'queued').length;
    const uploading = viewItems.filter((item) => item.status === 'uploading').length;
    const failed = viewItems.filter((item) => item.status === 'error').length;
    const waitingBridge = viewItems.filter((item) => item.status === 'ready' && item.needsBridge && !item.bridgeConfigured).length;
    return { total: viewItems.length, done, converting, queued, uploading, failed, waitingBridge };
  }, [viewItems]);

  const downloadable = viewItems.filter((item) => item.status === 'done' && item.downloadUrl);

  /** 需求 §22.1 第 5 条：批量完成后打开输出目录。所有输出都在同一目录，借任一已完成任务定位即可。 */
  const revealOutputs = async () => {
    const done = viewItems.find((item) => item.status === 'done' && item.jobId);
    if (!done?.jobId) return;
    try {
      const result = await revealOutput(done.jobId);
      notify('success', '已打开输出目录', result.directory);
    } catch (error) {
      notify('error', '无法打开输出目录', error instanceof Error ? error.message : '请直接下载输出文件');
    }
  };

  const handleZip = async () => {
    if (downloadable.length < 2 || zipBusy) return;
    setZipBusy(true);
    try {
      // 列表里各文件可能在中途切换过输出格式：以实际完成的第一个输出为准命名压缩包。
      const ext = (downloadable[0].outputExt || outputFormat).toLowerCase();
      await downloadOutputsAsZip(
        downloadable.map((item) => ({
          name: `${stripExt(item.name)}.${item.outputExt || ext}`,
          url: item.downloadUrl as string,
        })),
        `openshapebridge-${ext}.zip`,
      );
      notify('success', `已打包 ${downloadable.length} 个 ${ext.toUpperCase()} 文件`);
    } catch (error) {
      notify('error', '打包下载失败', error instanceof Error ? error.message : '请稍后重试');
    } finally {
      setZipBusy(false);
    }
  };

  const openPreview = (item: WorkItem) => {
    const tone: PreviewTarget['tone'] = item.status === 'done' ? 'done' : item.status === 'error' ? 'error' : item.status === 'ready' ? 'ready' : 'progress';
    const statusLabel = item.status === 'done'
      ? '转换完成'
      : item.status === 'error'
        ? '转换失败'
        : item.status === 'ready'
          ? '已上传，等待转换'
          : '转换进行中';
    setPreview({
      name: item.name,
      formatKey: item.formatKey,
      formatLabel: item.formatLabel,
      size: item.size,
      // 压缩包内解出的 STL 没有独立源 File 对象，因此只显示转换结果与下载入口。
      file: item.formatKey === 'STL' && extOf(item.file.name) === 'stl' && item.file.size === item.size ? item.file : null,
      statusLabel,
      tone,
      result: item.result || null,
      errorMessage: item.error?.message,
      localTriangles: item.localTriangles,
      downloadUrl: item.downloadUrl || null,
      durationMs: item.durationMs || null,
    });
  };

  if (!caps) return null;
  const { limits, bridge } = caps;
  const summaryParts = [`共 ${stats.total} 个`];
  if (stats.uploading) summaryParts.push(`上传中 ${stats.uploading}`);
  if (stats.converting) summaryParts.push(`转换中 ${stats.converting}`);
  if (stats.queued) summaryParts.push(`排队 ${stats.queued}`);
  if (stats.done) summaryParts.push(`已完成 ${stats.done}`);
  if (stats.failed) summaryParts.push(`失败 ${stats.failed}`);
  if (stats.waitingBridge) summaryParts.push(`待桥接 ${stats.waitingBridge}`);
  const smallCount = pendingLarge ? pendingLarge.candidates.length - pendingLarge.large.length : 0;
  const formatSummary = summarizeFormats(caps.formats);
  const currentOutput = caps.outputFormats.find((item) => item.key === outputFormat) || caps.outputFormats[0];
  /** 打开系统文件选择框（卡片空白处、中央「点击此处」以及拖拽都走同一入口）。 */
  const openPicker = () => inputRef.current?.click();

  return (
    <div className="page workbench">
      <section className="hero">
        <div className="hero__copy">
          <div className="eyebrow"><span className="eyebrow__dot" aria-hidden="true" /> 本地优先 · 零上传</div>
          <h1 className="hero__title">把三维模型，<br />转成需要的 <span className="hero__accent">格式</span>。</h1>
          <p className="hero__lede">
            可选 STP、IGES、STL、WRL、DXF 内置直接输出，X_T、SAT、3DM、C4D 经本机授权桥接输出；
            输入支持 STL、IGES/IGS、STEP/STP 与原生 CAD。解析、重建拓扑与写出文件全部在这台电脑上完成，模型不会离开本机。
          </p>
          <div className="hero__chips">
            <span className="chip"><Gauge size={14} /> 单文件 ≤ {limits.maxFileMB} MB，越大越慢</span>
            <span className="chip"><Layers3 size={14} /> {caps.outputFormats.length} 种输出格式 · 默认 {caps.output.standard}</span>
            <span className="chip"><ShieldCheck size={14} /> 无云端 · 无遥测</span>
          </div>
        </div>
        <div className="hero__art"><MeshToSolidArt /></div>
      </section>

      {!connected ? (
        <div className="inline-banner" role="status">
          <AlertTriangle size={16} />
          <span>正在重新连接本机服务，实时进度可能短暂延迟。已提交的任务不会中断。</span>
        </div>
      ) : null}

      <div className="stage">
        <div className="stage__main">
          <section className="setup-strip" aria-label="转换设置">
            <div className="setup-strip__left">
              <label className="setup-strip__label" htmlFor="stl-unit"><Ruler size={15} /> STL 源坐标单位</label>
              <select
                id="stl-unit"
                className="setup-strip__select"
                value={unit}
                onChange={(event) => setUnit(event.target.value)}
                data-testid="unit-select"
              >
                {caps.units.map((item) => <option key={item.key} value={item.key}>{item.label}</option>)}
              </select>
              <span className="setup-strip__note">默认 {caps.units.find((item) => item.key === caps.defaultUnit)?.label || '毫米 (mm)'}；输出统一为 mm，按所选比例换算坐标</span>
            </div>
            <button type="button" className="setup-strip__link" onClick={() => setGuideOpen(true)}>
              <BookOpen size={14} /> 适用模型与保真度说明
            </button>
          </section>

          <OutputFormatPicker
            formats={caps.outputFormats}
            value={outputFormat}
            onChange={setOutputFormat}
            bridgeConfigured={bridge.configured}
            onBridgeGuide={() => setBridgeOpen(true)}
          />

          <div
            className={`dropzone ${dragActive ? 'is-dragging' : ''}`}
            onDragEnter={onDragEnter}
            onDragOver={onDragOver}
            onDragLeave={onDragLeave}
            onDrop={onDrop}
            onClick={(event) => {
              // 点击卡片空白处等同点击「点击此处」；样例按钮等交互控件由自己处理，避免重复弹窗
              if ((event.target as HTMLElement).closest('button, a, input')) return;
              openPicker();
            }}
            data-testid="dropzone"
          >
            <input
              ref={inputRef}
              type="file"
              multiple
              accept={[...caps.allowedExts, ...caps.archiveExts].map((ext) => `.${ext}`).join(',')}
              onChange={onPickFiles}
              hidden
              data-testid="file-input"
            />
            {/* 文件 + 立体块 + 上传箭头：对应当前任务的「上传模型转 STEP」 */}
            <span className="dropzone__icon" aria-hidden="true">
              <svg viewBox="0 0 72 72" width="72" height="72" fill="none">
                <path d="M16 6h25l15 15v39a6 6 0 0 1-6 6H16a6 6 0 0 1-6-6V12a6 6 0 0 1 6-6Z" className="dz-doc" />
                <path d="M41 6v11a4 4 0 0 0 4 4h11" className="dz-fold" />
                <path d="m38 28 10 5.4L38 38.8 28 33.4 38 28Z" className="dz-cube-top" />
                <path d="m28 33.4 10 5.4V50l-10-5.4V33.4Z" className="dz-cube-left" />
                <path d="m48 33.4-10 5.4V50l10-5.4V33.4Z" className="dz-cube-right" />
                <circle cx="52" cy="54" r="12" className="dz-badge" />
                <path d="M52 60V48m-4.8 4.6L52 47.8l4.8 4.8" className="dz-arrow" />
              </svg>
            </span>
            <h2 className="dropzone__title">
              {dragActive ? '松开鼠标，添加到队列' : (
                <>
                  <button type="button" className="dropzone__cta" onClick={openPicker}>点击此处</button>
                  <span>或拖拽上传</span>
                </>
              )}
            </h2>
            <p className="dropzone__meta">文件大小：≤ {limits.maxFileMB} MB（文件越大耗时越长）</p>
            <p className="dropzone__meta">支持转换的文件格式：{formatSummary}</p>
            <p className="dropzone__meta dropzone__meta--fine">
              可一次选择或拖入多个文件 / 整个文件夹（单次最多 {limits.maxBatchFiles} 个）；也支持 {caps.archiveExts.map((ext) => ext.toUpperCase()).join(' / ')} 压缩包，包内不超过 {limits.maxArchiveFiles} 个
            </p>
            <div className="dropzone__samples">
              <span className="dropzone__samples-label">没有现成文件？</span>
              <button type="button" className="dropzone__sample" disabled={!!sampleBusy} onClick={() => void loadSample(SAMPLE_GEAR)}>
                {sampleBusy === SAMPLE_GEAR.path ? <span className="spinner spinner--sm" /> : <Sparkles size={13} />} 试试：{SAMPLE_GEAR.label}
              </button>
              <button type="button" className="dropzone__sample" disabled={!!sampleBusy} onClick={() => void loadSample(SAMPLE_BLOCK)}>
                {sampleBusy === SAMPLE_BLOCK.path ? <span className="spinner spinner--sm" /> : <Sparkles size={13} />} 试试：{SAMPLE_BLOCK.label}
              </button>
            </div>
            <p className="dropzone__hint">
              <Info size={13} />
              {currentOutput?.status === 'bridge-required'
                ? `当前目标格式为 ${currentOutput.label}，需本机已授权桥接引擎；未接入时会明确提示失败并给出接入指引。`
                : outputFormat === 'STP'
                  ? 'STL 输出为三角面组成的「网格型 STEP」，不会恢复原始参数化曲面、尺寸约束或特征历史；文件越大、三角面越多耗时越长，达到 ' + limits.largeFileMB + ' MB 时会先请你确认。'
                  : `当前输出为 ${currentOutput?.label || outputFormat}（${currentOutput?.name || '三维模型'}），按三角面或曲面转写，不恢复原始参数化特征；建议在目标软件中复核几何与尺寸。`}
            </p>
            <p className="dropzone__privacy">
              <ShieldCheck size={14} />
              文件只在本机转换、不上传云端；转换成功即删除输入副本，其余临时文件最多保留 {limits.retentionHours} 小时。
            </p>
          </div>

          {viewItems.length > 0 ? (
            <section className="panel queue-panel" aria-label="转换队列">
              <header className="panel__head">
                <div>
                  <h2 className="panel__title">转换队列</h2>
                  <p className="panel__sub">{summaryParts.join(' · ')}。任务逐个在本机执行，互不影响。</p>
                </div>
                <div className="panel__actions">
                  {stats.queued + stats.converting > 0 ? (
                    <button type="button" className="button button--ghost button--sm" onClick={() => void cancelBatch()} data-testid="cancel-all">
                      <Ban size={14} /> 取消全部
                    </button>
                  ) : null}
                  {stats.failed > 0 ? (
                    <button
                      type="button"
                      className="button button--ghost button--sm"
                      onClick={() => void retryFailed()}
                      disabled={retryBusy}
                      title="重新排队所有失败的文件；暂存副本已清理的会自动重新上传"
                      data-testid="retry-failed"
                    >
                      {retryBusy ? <span className="spinner spinner--sm" /> : <RotateCw size={14} />} 重试失败项 ({stats.failed})
                    </button>
                  ) : null}
                  {downloadable.length >= 2 ? (
                    <button type="button" className="button button--ghost button--sm" onClick={() => void handleZip()} disabled={zipBusy}>
                      {zipBusy ? <span className="spinner spinner--sm" /> : <FolderArchive size={15} />} 打包下载 ZIP
                    </button>
                  ) : null}
                  {stats.done > 0 ? (
                    <button type="button" className="button button--ghost button--sm" onClick={() => void revealOutputs()} title="在系统文件管理器中打开所有输出文件所在的目录">
                      <FolderOpen size={15} /> 输出目录
                    </button>
                  ) : null}
                  <button type="button" className="button button--ghost button--sm" onClick={continueConverting} data-testid="continue-convert">
                    <UploadCloud size={14} /> 继续转换
                  </button>
                  <button type="button" className="button button--ghost button--sm" onClick={clearList}>
                    <Trash2 size={15} /> 清空列表
                  </button>
                </div>
              </header>
              <ul className="file-list">
                {viewItems.map((item) => (
                  <FileRow
                    key={item.key}
                    item={item}
                    onPreview={() => openPreview(item)}
                    onDownload={() => { if (item.downloadUrl) triggerDownload(item.downloadUrl); }}
                    onRemove={() => removeItem(item)}
                    onRetry={() => void retryItem(item)}
                    onCancel={() => void cancelItem(item)}
                    onReveal={() => void revealItem(item)}
                    onBridge={() => setBridgeOpen(true)}
                  />
                ))}
              </ul>
              {stats.done > 0 ? (
                <footer className="panel__foot">
                  <Link to="/history" className="rail-card__link">
                    查看转换记录 <ArrowRight size={14} />
                  </Link>
                  <span>输出文件名自动加唯一后缀，不会静默覆盖已有文件；下载链接在 {limits.retentionHours} 小时后失效。</span>
                </footer>
              ) : null}
            </section>
          ) : null}

          {rejected.length > 0 ? (
            <section className="panel rejected-panel" aria-label="未加入队列的文件">
              <header className="panel__head">
                <div>
                  <h2 className="panel__title"><FileWarning size={17} /> 未加入队列</h2>
                  <p className="panel__sub">这些文件在本机校验阶段就被拦截，没有上传，也不会占用磁盘。</p>
                </div>
                <div className="panel__actions">
                  <button type="button" className="button button--ghost button--sm" onClick={() => setRejected([])}>清除提示</button>
                </div>
              </header>
              <ul className="rejected-list" data-testid="rejected-list">
                {rejected.map((entry) => (
                  <li key={entry.key} className="rejected-row">
                    <span className="rejected-row__icon"><AlertTriangle size={15} /></span>
                    <div className="rejected-row__body">
                      <strong>{entry.name}</strong>
                      <span>{formatBytes(entry.size)} · {entry.reason}</span>
                    </div>
                    <button
                      type="button"
                      className="icon-button icon-button--quiet"
                      aria-label={`移除提示 ${entry.name}`}
                      onClick={() => setRejected((prev) => prev.filter((row) => row.key !== entry.key))}
                    >
                      <X size={15} />
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          {viewItems.length === 0 && rejected.length === 0 ? (
            <section className="steps-strip" aria-label="工作方式">
              <div className="step-card">
                <span className="step-card__num">01</span>
                <h3>添加模型</h3>
                <p>拖入 STL、IGES/IGS、STEP/STP、原生 CAD 文件或 ZIP/RAR/7Z 压缩包，确认 STL 源单位。超过 {limits.maxFileMB} MB 的文件会被直接拒绝。</p>
              </div>
              <div className="step-card">
                <span className="step-card__num">02</span>
                <h3>本机重建</h3>
                <p>STL 经焊点与边拓扑封装为网格型 STEP AP214 B-Rep；IGES 与 STEP 由 OpenCascade 内核读取并规范化写出，再按所选格式输出。不会重建参数化特征。</p>
              </div>
              <div className="step-card">
                <span className="step-card__num">03</span>
                <h3>检查与保存</h3>
                <p>完成后可旋转查看、核对输出指纹、定位输出位置并下载 .{(currentOutput?.ext || 'stp').toLowerCase()}；建议在目标 CAD 软件中复核尺寸与细节。</p>
              </div>
            </section>
          ) : null}
        </div>

        <aside className="stage__rail" aria-label="运行状态">
          <section className="rail-card">
            <header className="rail-card__head">
              <h3><Cpu size={15} /> 引擎状态</h3>
              <span className={`rail-badge ${bridge.configured ? 'is-ok' : 'is-warn'}`}>{bridge.configured ? '全部就绪' : '部分需桥接'}</span>
            </header>
            <ul className="engine-list">
              {caps.engines.map((engine) => (
                <li key={engine.id} className="engine-row">
                  <span className={`engine-row__dot engine-row__dot--${engine.status}`} aria-hidden="true" />
                  <div className="engine-row__body">
                    <div className="engine-row__title">
                      <strong>{engine.label}</strong>
                      <span className={`tag ${engine.status === 'ready' ? 'tag--ok' : 'tag--warn'}`}>
                        {engine.id === 'native' && !bridge.configured ? '需授权桥接（未接入）' : engine.tag}
                      </span>
                    </div>
                    <p>{engine.detail}</p>
                  </div>
                </li>
              ))}
            </ul>
            {!bridge.configured ? (
              <button type="button" className="rail-card__link" onClick={() => setBridgeOpen(true)}>
                查看原生格式桥接指引 <ArrowRight size={14} />
              </button>
            ) : null}
          </section>

          <section className="rail-card">
            <header className="rail-card__head">
              <h3><Gauge size={15} /> 转换限额</h3>
            </header>
            <dl className="limit-list">
              <div><dt>单文件上限</dt><dd>{limits.maxFileMB} MB</dd></div>
              <div><dt>大文件提醒</dt><dd>≥ {limits.largeFileMB} MB</dd></div>
              <div><dt>STL 三角面上限</dt><dd>{limits.maxStlTriangles.toLocaleString('en-US')} 面</dd></div>
              <div><dt>单批文件数</dt><dd>{limits.maxBatchFiles} 个</dd></div>
              <div><dt>压缩包内文件数</dt><dd>≤ {limits.maxArchiveFiles} 个</dd></div>
              <div><dt>输出单位 / 保留</dt><dd>mm · {limits.retentionHours} 小时</dd></div>
            </dl>
            <p className="rail-note">
              <Info size={13} />
              文件越大，转换耗时越长。二进制 STL 每增加约 1 MB，就多出约 2 万个三角面。
            </p>
          </section>

          <section className="rail-card rail-card--privacy">
            <header className="rail-card__head">
              <h3><ShieldCheck size={15} /> 隐私设计</h3>
            </header>
            <ul className="privacy-points">
              <li><CheckCircle2 size={14} /> 仅监听 127.0.0.1，拒绝非本机 Host</li>
              <li><CheckCircle2 size={14} /> 转换成功即删除上传的源文件</li>
              <li><CheckCircle2 size={14} /> 输出与记录 {limits.retentionHours} 小时后自动清理</li>
              <li><CheckCircle2 size={14} /> 无遥测、无外链资源、无第三方请求</li>
            </ul>
            <Link to="/privacy" className="rail-card__link">
              查看隐私与安全姿态 <ArrowRight size={14} />
            </Link>
          </section>
        </aside>
      </div>

      <Modal
        open={!!pendingLarge}
        onClose={() => setPendingLarge(null)}
        size="md"
        eyebrow="大文件提醒"
        title="转换大文件需要更长时间"
        footer={pendingLarge ? (
          <>
            <button
              type="button"
              className="button button--ghost"
              onClick={() => {
                const small = pendingLarge.candidates.filter((candidate) => candidate.file.size < limits.largeFileMB * 1024 * 1024);
                setPendingLarge(null);
                if (small.length > 0) {
                  void startUploads(small);
                  notify('info', `已跳过 ${pendingLarge.large.length} 个大文件`, `继续转换 ${small.length} 个较小的文件。`);
                }
              }}
              data-autofocus
            >
              {smallCount > 0 ? `仅转换较小的 ${smallCount} 个` : '取消'}
            </button>
            <button
              type="button"
              className="button button--primary"
              onClick={() => {
                const { candidates } = pendingLarge;
                setPendingLarge(null);
                void startUploads(candidates);
              }}
            >
              继续转换 {pendingLarge.large.length} 个大文件
            </button>
          </>
        ) : null}
      >
        {pendingLarge ? (
          <div className="large-body">
            <p className="large-lead">
              <Info size={16} />
              以下文件达到或超过 {limits.largeFileMB} MB。STL 文件越大、三角面越多，读取、焊点、重建边拓扑与写出 STEP 的耗时就越长。
            </p>
            <ul className="large-list">
              {pendingLarge.large.map((candidate) => (
                <li key={candidate.key}>
                  <FormatBadge formatKey={candidate.formatKey} label={candidate.formatLabel} size="sm" />
                  <div>
                    <strong>{candidate.file.name}</strong>
                    <span>
                      {formatBytes(candidate.file.size)}
                      {candidate.localTriangles ? ` · ${candidate.localTriangles.toLocaleString('en-US')} 三角面` : ''}
                    </span>
                  </div>
                </li>
              ))}
            </ul>
            <p className="large-note">
              转换会在本机逐个串行执行，期间其他文件排队等待。你可以离开当前页面，完成后回到「转换记录」下载。
            </p>
          </div>
        ) : null}
      </Modal>

      <BridgeGuideDialog open={bridgeOpen} onClose={() => setBridgeOpen(false)} />
      <Modal
        open={guideOpen}
        onClose={() => setGuideOpen(false)}
        size="md"
        eyebrow="转换预期"
        title="网格型 STEP 与适用模型说明"
        footer={<button type="button" className="button button--primary" data-autofocus onClick={() => setGuideOpen(false)}>我已了解</button>}
      >
        <div className="guide">
          <p className="guide__lead">
            STL 只保存三角网格表面数据，通常不含原始 CAD 曲面、尺寸约束或特征历史。本软件输出的是由三角面组成的
            <strong>网格型 STEP AP214</strong>，不会把网格自动还原为可编辑的螺纹、自由曲面或参数化特征。
          </p>
          <h4>较适合的模型</h4>
          <ul>
            <li>由简单平面、圆柱面、圆锥面等基础几何构成，网格质量良好且闭合的零件。</li>
            <li>结构简单、细节较少，关键尺寸可在目标 CAD 软件中复核的模型。</li>
          </ul>
          <h4>需要谨慎检查的模型</h4>
          <ul>
            <li>带螺纹、细密齿形或大量重复细节；复杂自由曲面、圆环面及多种曲面组合。</li>
            <li>面数很高，或存在破洞、自交、非流形边、法向异常的网格。</li>
          </ul>
          <p className="guide__note">
            <HelpCircle size={14} />
            以上为基于网格表达方式的已知限制说明，不代表某类形状绝对成功或失败。软件不显示未经验证的“保真度等级/置信度分数”，
            而是如实给出“转换完成”“输出文件检查通过”“检测到开放边”等具体检查结果；最终请在目标 CAD 软件中检查形状、尺寸、方向与细节。
          </p>
          <p className="guide__note">
            <Link2 size={14} />
            单位策略：STL 通常不携带可靠单位。请选择「STL 源坐标单位」（默认毫米），输出 STEP 统一为毫米并按比例换算坐标，
            以尽量保证导入 CAD 后显示正确的物理尺寸。
          </p>
        </div>
      </Modal>
      {preview ? (
        <Suspense fallback={null}>
          <PreviewSheet target={preview} onClose={() => setPreview(null)} />
        </Suspense>
      ) : null}
    </div>
  );
}

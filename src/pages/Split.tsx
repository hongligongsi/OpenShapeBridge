import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import type { ChangeEvent, DragEvent } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  CheckCircle2,
  Download,
  Eye,
  Info,
  Layers3,
  RotateCw,
  Scissors,
  ShieldCheck,
  UploadCloud,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import { ApiError, cancelSplitJob, createSplitJob, fetchPreview, fetchRawFile, fetchSplitPartPreview, getSplitJob, uploadFileWithProgress } from '../lib/api';
import { authUrl } from '../lib/deploy';
import { formatBytes } from '../lib/format';
import type { FileRecord, SplitJob, SplitPart } from '../types';
import type { ViewerSource, ViewerStats } from '../components/ViewerStage';

const ViewerStage = lazy(() => import('../components/ViewerStage').then((m) => ({ default: m.ViewerStage })));
const AssemblyViewer = lazy(() => import('../components/AssemblyViewer'));

const SPLIT_EXTS = ['stp', 'step', '3mf', 'obj', 'stl'];
const DEFAULT_MAX_MB = 150;

function toPublicError(error: unknown, fallback: string): { message: string; hint: string } {
  if (error instanceof ApiError) return { message: error.message || fallback, hint: error.hint || '' };
  if (error instanceof Error) return { message: error.message || fallback, hint: '' };
  return { message: fallback, hint: '' };
}

/** 读取零件三角面统计的展示文本。 */
function partMeta(part: SplitPart): string {
  const bits: string[] = [];
  if (part.triangles) bits.push(`${part.triangles.toLocaleString()} 个三角面`);
  else if (part.faces) bits.push(`${part.faces} 个面`);
  bits.push(formatBytes(part.size));
  return bits.join(' · ');
}

/** 零件列表的尺寸 / 体积摘要（有几何元数据时展示）。 */
function partDims(part: SplitPart): string {
  if (!part.bbox) return '';
  const { min, max } = part.bbox;
  const d = [max[0] - min[0], max[1] - min[1], max[2] - min[2]];
  const text = d.map((v) => (v >= 100 ? v.toFixed(0) : v.toFixed(1))).join(' × ');
  return part.volume && part.volume > 0 ? `${text} mm · ${(part.volume / 1000).toFixed(1)} cm³` : `${text} mm`;
}

/**
 * 装配体拆分页面：上传装配体 → 一键拆出独立零件文件 → 列表逐件预览 / 下载。
 *
 * 拆分完成后优先使用「装配体联动视图」（AssemblyViewer）：画布显示全部零件，可在列表 / 结构树
 * 中选中高亮并定位、显隐、爆炸、测量等；若整体网格不可用（旧任务或三角面超限），自动回退到
 * 通用 ViewerStage 的整体 / 单件预览模式。
 */
export default function Split() {
  const { caps, notify } = useApp();
  const maxMB = caps?.split?.maxFileMB ?? DEFAULT_MAX_MB;
  const maxBytes = caps?.split?.maxFileBytes ?? DEFAULT_MAX_MB * 1024 * 1024;
  const appVersion = caps?.app?.version ?? '';

  const [dragActive, setDragActive] = useState(false);
  const dragDepth = useRef(0);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [fileName, setFileName] = useState('');
  const [uploadPct, setUploadPct] = useState<number | null>(null);
  const [job, setJob] = useState<SplitJob | null>(null);
  const [error, setError] = useState<{ message: string; hint: string } | null>(null);
  /** 整体联动网格加载失败时置位，回退到逐件预览模式。 */
  const [assemblyFailed, setAssemblyFailed] = useState(false);

  const [assemblySource, setAssemblySource] = useState<ViewerSource | null>(null);
  const [assemblyLoading, setAssemblyLoading] = useState(false);
  const [assemblyError, setAssemblyError] = useState('');

  const [selectedPartId, setSelectedPartId] = useState<string | null>(null);
  const [partSource, setPartSource] = useState<ViewerSource | null>(null);
  const [partLoading, setPartLoading] = useState(false);
  const [partError, setPartError] = useState('');
  const partCache = useRef(new Map<string, ArrayBuffer>());
  const autoPickedJob = useRef('');

  const [wireframe, setWireframe] = useState(false);
  const [autoRotate, setAutoRotate] = useState(true);
  const [fitSignal, setFitSignal] = useState(0);
  const [stats, setStats] = useState<ViewerStats | null>(null);

  // 每次重新选文件自增，用来丢弃上一次上传 / 预览的迟到结果。
  const runSeq = useRef(0);

  /** 拆分完成且后端给出了整体联动网格时，使用多零件画布。 */
  const useAssembly = Boolean(job && job.status === 'done' && job.hasAssembly && !assemblyFailed);

  const resetAll = () => {
    runSeq.current += 1;
    setFileName('');
    setUploadPct(null);
    setJob(null);
    setError(null);
    setAssemblyFailed(false);
    setAssemblySource(null);
    setAssemblyLoading(false);
    setAssemblyError('');
    setSelectedPartId(null);
    setPartSource(null);
    setPartLoading(false);
    setPartError('');
    setStats(null);
    partCache.current.clear();
    autoPickedJob.current = '';
  };

  const startWithFile = async (file: File) => {
    const seq = ++runSeq.current;
    setError(null);
    setJob(null);
    setAssemblyFailed(false);
    setFileName(file.name);
    setUploadPct(0);
    setAssemblySource(null);
    setAssemblyLoading(false);
    setAssemblyError('');
    setSelectedPartId(null);
    setPartSource(null);
    setPartError('');
    setPartLoading(false);
    setStats(null);
    partCache.current.clear();
    autoPickedJob.current = '';

    const ext = file.name.includes('.') ? file.name.split('.').pop()!.toLowerCase() : '';
    if (!SPLIT_EXTS.includes(ext)) {
      setUploadPct(null);
      setError({ message: `不支持的文件格式${ext ? `（.${ext}）` : ''}。`, hint: '请上传 STEP / STP、3MF、OBJ 或 STL 模型文件。' });
      return;
    }
    if (file.size > maxBytes) {
      setUploadPct(null);
      setError({
        message: `文件大小 ${formatBytes(file.size)} 超过拆分上限 ${maxMB} MB。`,
        hint: '请先在建模软件中精简模型，或拆成更小的装配体后再上传。',
      });
      return;
    }

    try {
      const uploaded = await uploadFileWithProgress(file, (loaded, total) => {
        if (runSeq.current !== seq) return;
        setUploadPct(total > 0 ? Math.round((loaded / total) * 100) : 0);
      });
      if (runSeq.current !== seq) return;
      const record: FileRecord = uploaded.file;
      setUploadPct(100);

      // 整体装配体预览与拆分任务并行：拆分过程中画布即显示整个装配体。
      const previewPromise = (async () => {
        setAssemblyLoading(true);
        setAssemblyError('');
        try {
          if (record.formatKey === 'STEP') {
            const payload = await fetchPreview(record.id);
            if (runSeq.current !== seq) return;
            setAssemblySource({
              name: record.name, formatKey: record.formatKey, sourceKind: 'stl-preview',
              data: payload.buffer, engine: payload.engine, hintTriangles: payload.triangles || undefined,
            });
          } else {
            const data = await fetchRawFile(record.id);
            if (runSeq.current !== seq) return;
            setAssemblySource({ name: record.name, formatKey: record.formatKey, sourceKind: 'raw', data });
          }
        } catch (previewError) {
          if (runSeq.current !== seq) return;
          setAssemblyError(toPublicError(previewError, '整体装配体预览生成失败').message);
        } finally {
          if (runSeq.current === seq) setAssemblyLoading(false);
        }
      })();

      const created = await createSplitJob(record.id);
      if (runSeq.current !== seq) return;
      setUploadPct(null);
      setJob(created.split);
      void previewPromise;
    } catch (uploadError) {
      if (runSeq.current !== seq) return;
      setUploadPct(null);
      const pe = toPublicError(uploadError, '上传或提交拆分失败');
      setError(pe);
      notify('error', '无法开始拆分', pe.message);
    }
  };

  const onPickFiles = (event: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(event.target.files || []);
    event.target.value = '';
    if (files.length === 0) return;
    void startWithFile(files[0]);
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
    const file = event.dataTransfer?.files?.[0];
    if (file) void startWithFile(file);
  };

  // 轮询拆分状态直到结束（queued / splitting 阶段）。
  useEffect(() => {
    if (!job || (job.status !== 'queued' && job.status !== 'splitting')) return;
    const jobId = job.id;
    let cancelled = false;
    const tick = async () => {
      try {
        const res = await getSplitJob(jobId);
        if (cancelled) return;
        setJob(res.split);
        if (res.split.status === 'error' && res.split.error) {
          notify('error', '拆分失败', res.split.error.message);
        }
      } catch (pollError) {
        if (cancelled) return;
        const pe = toPublicError(pollError, '查询拆分进度失败');
        setError(pe);
        cancelled = true;
      }
    };
    const timer = window.setInterval(() => { if (!cancelled) void tick(); }, 650);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [job?.id, job?.status]); // eslint-disable-line react-hooks/exhaustive-deps

  // 旧模式（无整体联动网格）下，拆分完成后自动选中第一个零件展示预览。
  // 装配体联动模式下默认展示整体，不自动选中，方便先看全貌。
  useEffect(() => {
    if (!job || job.status !== 'done' || job.parts.length === 0) return;
    if (job.hasAssembly && !assemblyFailed) return;
    if (autoPickedJob.current === job.id) return;
    autoPickedJob.current = job.id;
    setSelectedPartId(job.parts[0].id);
  }, [job, assemblyFailed]);

  // 选中零件后按需加载（并缓存）该零件的 STL 预览——仅回退模式需要。
  useEffect(() => {
    if (!job || job.status !== 'done' || useAssembly) {
      setPartSource(null);
      if (!useAssembly) return;
      return;
    }
    if (!selectedPartId) {
      setPartSource(null);
      setPartError('');
      setPartLoading(false);
      return;
    }
    const part = job.parts.find((p) => p.id === selectedPartId);
    if (!part) return;
    const cached = partCache.current.get(selectedPartId);
    if (cached) {
      setPartSource({ name: part.fileName, formatKey: 'STL', sourceKind: 'stl-preview', data: cached });
      setPartError('');
      setPartLoading(false);
      return;
    }
    let cancelled = false;
    setPartLoading(true);
    setPartError('');
    setPartSource(null);
    fetchSplitPartPreview(job.id, selectedPartId)
      .then((buffer) => {
        if (cancelled) return;
        partCache.current.set(selectedPartId, buffer);
        setPartSource({ name: part.fileName, formatKey: 'STL', sourceKind: 'stl-preview', data: buffer });
      })
      .catch((previewError) => {
        if (cancelled) return;
        setPartError(toPublicError(previewError, '无法生成零件预览').message);
      })
      .finally(() => {
        if (!cancelled) setPartLoading(false);
      });
    return () => { cancelled = true; };
  }, [job, selectedPartId, useAssembly]);

  const onCancel = async () => {
    if (!job || (job.status !== 'queued' && job.status !== 'splitting')) return;
    try {
      const res = await cancelSplitJob(job.id);
      setJob(res.split);
      notify('info', '已取消拆分', '不会生成任何零件文件。');
    } catch (cancelError) {
      const pe = toPublicError(cancelError, '取消失败');
      notify('error', '取消失败', pe.message);
    }
  };

  const isBusy = uploadPct !== null || (job !== null && (job.status === 'queued' || job.status === 'splitting'));
  const selectedPart = job?.status === 'done' && selectedPartId
    ? job.parts.find((p) => p.id === selectedPartId) || null
    : null;
  // 回退模式下选中零件 = 单件预览；联动模式下始终是装配体画布（选中仅高亮定位）。
  const showingSingle = !useAssembly && selectedPart !== null;
  const canvasSource = showingSingle ? partSource : assemblySource;
  const canvasLoading = showingSingle ? partLoading : (assemblyLoading || (uploadPct !== null));
  const canvasError = showingSingle ? partError : assemblyError;
  const canvasTitle = useAssembly
    ? (selectedPart ? selectedPart.name : '整体装配体')
    : (showingSingle && selectedPart ? selectedPart.name : '整体装配体');
  const progressPct = uploadPct !== null ? uploadPct : (job?.progress ?? (job?.status === 'done' ? 100 : 0));
  const partCountLabel = useMemo(() => (job?.status === 'done' ? `${job.parts.length} 个零件` : ''), [job]);

  const onSelectPart = (partId: string | null) => {
    setSelectedPartId(partId);
  };

  return (
    <div className="page split-page">
      <section className="split-hero">
        <div className="split-hero__head">
          <span className="split-eyebrow"><Scissors size={14} /> 装配体拆分</span>
          <h1 className="page-title">装配体拆分</h1>
          <p className="page-lede">上传装配体模型，一键拆出零件文件，免费使用，不限次数</p>
        </div>
        <div className="split-chips">
          <span className="split-chip"><Layers3 size={14} /> 文件大小：≤ {maxMB}M（文件越大时间越长）</span>
          <span className="split-chip"><Layers3 size={14} /> 支持格式：STEP、STP（按结构树拆分）、3MF、OBJ、STL（按可拆解拆分）</span>
          <span className="split-chip split-chip--ok"><ShieldCheck size={14} /> 仅本机处理 · 零上传 · 零遥测</span>
        </div>
      </section>

      <section className="split-guide">
        <p className="split-guide__lead">
          <Info size={15} />
          <span><strong>装配体拆分说明：</strong>自动将装配体拆分为独立零件文件，生成文件列表逐件预览/下载；拆分过程中画布显示整个装配体预览。</span>
        </p>
        <div className="split-guide__steps">
          <div><span className="split-step-num">1</span><strong>上传 STP / 3MF / OBJ / STL 模型文件</strong><span>支持点击或拖拽；单文件 ≤ {maxMB} MB</span></div>
          <div><span className="split-step-num">2</span><strong>装配体自动分离为独立零件文件</strong><span>STEP / STP 按产品结构树；3MF / OBJ / STL 按可拆解连通壳体</span></div>
          <div><span className="split-step-num">3</span><strong>零件文件支持单独预览或下载</strong><span>STEP 零件输出 .stp，网格零件输出 .stl；完成后可整体联动查看</span></div>
        </div>
      </section>

      {!job && uploadPct === null ? (
        <div
          className={`split-dropzone ${dragActive ? 'is-dragging' : ''}`}
          onDragEnter={onDragEnter}
          onDragOver={onDragOver}
          onDragLeave={onDragLeave}
          onDrop={onDrop}
          onClick={() => fileInputRef.current?.click()}
          role="button"
          tabIndex={0}
          onKeyDown={(ev) => { if (ev.key === 'Enter' || ev.key === ' ') fileInputRef.current?.click(); }}
        >
          <div className="split-dropzone__icon"><UploadCloud size={34} /></div>
          <div className="split-dropzone__text">
            <strong>点击或拖拽上传装配体模型</strong>
            <span>文件大小：≤ {maxMB}M（文件越大时间越长）</span>
            <span>支持格式：STEP、STP（按结构树拆分）、3MF、OBJ、STL（按可拆解拆分）</span>
          </div>
          <button
            type="button"
            className="button button--primary"
            onClick={(ev) => { ev.stopPropagation(); fileInputRef.current?.click(); }}
          >
            <UploadCloud size={16} /> 选择模型文件
          </button>
          <input
            ref={fileInputRef} type="file" hidden
            accept=".step,.stp,.3mf,.obj,.stl" onChange={onPickFiles}
          />
          {error ? (
            <div className="split-error" role="alert" onClick={(ev) => ev.stopPropagation()}>
              <AlertCircle size={16} />
              <div><strong>{error.message}</strong>{error.hint ? <span>{error.hint}</span> : null}</div>
            </div>
          ) : null}
        </div>
      ) : null}

      {uploadPct !== null ? (
        <div className="split-progress-card">
          <div className="split-progress-head">
            <strong>正在上传 {fileName}</strong>
            <span>{uploadPct}%</span>
          </div>
          <div className="progress-bar"><span style={{ width: `${Math.min(100, uploadPct)}%` }} /></div>
          <p className="split-muted">上传完成后将立即开始拆分，拆出的零件会逐个列出。</p>
        </div>
      ) : null}

      {job ? (
        <section className="split-workspace">
          <div className="split-canvas-panel">
            <div className="split-canvas-toolbar">
              <div className="split-canvas-title">
                <strong>{canvasTitle}</strong>
                {stats?.triangles ? <span className="measure-chip">{stats.triangles.toLocaleString()} 三角面</span> : null}
                {stats?.dims ? (
                  <span className="measure-chip">
                    {stats.dims.map((v) => v.toFixed(1)).join(' × ')}
                  </span>
                ) : null}
                {useAssembly ? <span className="measure-chip measure-chip--accent">装配体联动</span> : null}
                {job.status === 'done' ? (
                  <button
                    type="button"
                    className={`button button--ghost button--sm ${!selectedPart ? 'is-toggled' : ''}`}
                    onClick={() => setSelectedPartId(null)}
                    disabled={!selectedPart}
                  >
                    查看整体装配体
                  </button>
                ) : null}
              </div>
              {/* 装配体联动模式自带完整工具栏；回退模式保留原有的三个快捷按钮。 */}
              {!useAssembly ? (
                <div className="split-canvas-actions">
                  <button type="button" className={`button button--ghost button--sm ${wireframe ? 'is-toggled' : ''}`} onClick={() => setWireframe((v) => !v)} disabled={!canvasSource}>
                    线框
                  </button>
                  <button type="button" className={`button button--ghost button--sm ${autoRotate ? 'is-toggled' : ''}`} onClick={() => setAutoRotate((v) => !v)} disabled={!canvasSource}>
                    <RotateCw size={14} /> 自动旋转
                  </button>
                  <button type="button" className="button button--ghost button--sm" onClick={() => setFitSignal((v) => v + 1)} disabled={!canvasSource}>
                    适配视图
                  </button>
                </div>
              ) : null}
            </div>
            <div className={`split-canvas-body ${useAssembly ? 'split-canvas-body--assembly' : ''}`}>
              {useAssembly && job.status === 'done' ? (
                <Suspense fallback={<div className="split-canvas-empty"><div className="spinner" /><span>正在加载装配体联动视图…</span></div>}>
                  <AssemblyViewer
                    jobId={job.id}
                    parts={job.parts}
                    sourceName={job.sourceName}
                    formatLabel={job.formatLabel}
                    splitMode={job.splitMode}
                    appVersion={appVersion}
                    selectedPartId={selectedPartId}
                    onSelectPart={onSelectPart}
                    onStats={(s) => setStats({ mode: '3d', triangles: s.triangles, vertices: s.vertices, dims: s.dims })}
                    onUnavailable={() => {
                      // 整体网格不可用时回退到通用预览（整体预览 + 逐件单件预览）。
                      setAssemblyFailed(true);
                      setSelectedPartId(null);
                      setStats(null);
                    }}
                  />
                </Suspense>
              ) : canvasSource ? (
                <Suspense fallback={<div className="split-canvas-empty">正在加载三维预览组件…</div>}>
                  <ViewerStage
                    source={canvasSource} mode="3d" wireframe={wireframe}
                    autoRotate={autoRotate} fitSignal={fitSignal} onStats={setStats}
                  />
                </Suspense>
              ) : (
                <div className="split-canvas-empty">
                  {canvasError ? (
                    <>
                      <AlertTriangle size={22} />
                      <strong>预览暂不可用</strong>
                      <span>{canvasError}</span>
                    </>
                  ) : canvasLoading ? (
                    <>
                      <div className="spinner" />
                      <span>{showingSingle ? '正在生成零件预览…' : '正在生成整体装配体预览…'}</span>
                    </>
                  ) : (
                    <span>{showingSingle ? '选择左侧零件查看单独预览' : '拆分进行中，画布将显示整个装配体预览'}</span>
                  )}
                </div>
              )}
              {!useAssembly && canvasSource && canvasLoading ? (
                <div className="split-canvas-loading"><div className="spinner" /><span>{showingSingle ? '正在生成零件预览…' : '正在生成整体装配体预览…'}</span></div>
              ) : null}
              {job.status === 'queued' || job.status === 'splitting' ? (
                <div className="split-canvas-overlay">
                  <div className="split-overlay-card">
                    <strong><Scissors size={16} /> 正在拆分装配体</strong>
                    <span>{job.stage || '准备中…'}</span>
                    <div className="progress-bar"><span style={{ width: `${Math.max(2, Math.min(100, progressPct))}%` }} /></div>
                    <em>{progressPct}%</em>
                  </div>
                </div>
              ) : null}
            </div>
          </div>

          <aside className="split-side">
            <div className="split-status-card">
              <div className="split-status-head">
                <strong>{job.sourceName}</strong>
                <span className="measure-chip">{job.formatLabel} · {formatBytes(job.size)}</span>
              </div>
              <p className="split-muted">{job.stage}</p>
              {job.status === 'done' ? (
                <>
                  <div className="split-success-line"><CheckCircle2 size={16} /> 拆分完成：共 {job.parts.length} 个零件（{job.outputLabel} 输出）</div>
                  {useAssembly ? (
                    <p className="split-muted">画布已按零件联动：点击列表或画布中的零件可高亮并定位；结构树可逐件显示 / 隐藏，工具栏支持测量、剖切、爆炸等。</p>
                  ) : null}
                  {job.warnings?.map((w) => (
                    <div className="split-warning" key={w}><AlertTriangle size={14} /> {w}</div>
                  ))}
                </>
              ) : null}
              {job.error ? (
                <div className="split-error" role="alert">
                  <AlertCircle size={16} />
                  <div><strong>{job.error.message}</strong>{job.error.hint ? <span>{job.error.hint}</span> : null}</div>
                </div>
              ) : null}
              {error ? (
                <div className="split-error" role="alert">
                  <AlertCircle size={16} />
                  <div><strong>{error.message}</strong>{error.hint ? <span>{error.hint}</span> : null}</div>
                </div>
              ) : null}
              <div className="split-status-actions">
                {job.status === 'queued' || job.status === 'splitting' ? (
                  <button type="button" className="button button--ghost button--sm" onClick={() => void onCancel()}>取消拆分</button>
                ) : null}
                <button type="button" className="button button--ghost button--sm" onClick={resetAll} disabled={isBusy}>
                  重新上传 / 新的拆分
                </button>
                {isBusy ? <span className="split-muted">拆分期间画布显示整个装配体预览</span> : null}
              </div>
            </div>

            <div className="split-parts-card">
              <div className="split-parts-head">
                <strong>零件文件</strong>
                <span>{job.status === 'done' ? `${partCountLabel} · ${job.outputLabel}` : '拆分完成后逐件列出'}</span>
              </div>
              {job.status === 'queued' || job.status === 'splitting' ? (
                <div className="split-parts-empty">
                  <div className="spinner" />
                  <span>{job.stage || '正在拆分…'}</span>
                </div>
              ) : null}
              {job.status === 'error' || job.status === 'cancelled' ? (
                <div className="split-parts-empty">
                  <AlertCircle size={20} />
                  <span>{job.status === 'cancelled' ? '拆分已取消，没有生成零件文件。' : '拆分未完成，没有生成可下载的零件。'}</span>
                </div>
              ) : null}
              {job.status === 'done' ? (
                <div className="split-parts">
                  {job.parts.map((part) => {
                    const active = selectedPartId === part.id;
                    return (
                      <div className={`split-part ${active ? 'is-active' : ''}`} key={part.id}>
                        <button type="button" className="split-part-main" onClick={() => onSelectPart(part.id)} title="在画布中选中并定位该零件">
                          <span className="split-part-index">{part.index}</span>
                          <span className="split-part-meta">
                            <strong>{part.name}</strong>
                            <span>{partMeta(part)}</span>
                            {partDims(part) ? <span className="split-part-dims">{partDims(part)}</span> : null}
                          </span>
                        </button>
                        <div className="split-part-actions">
                          <button
                            type="button"
                            className="button button--ghost button--sm"
                            onClick={() => onSelectPart(part.id)}
                            title={useAssembly ? '在画布中高亮并定位' : '单独预览'}
                          >
                            <Eye size={14} /> 预览
                          </button>
                          <a
                            className="button button--ghost button--sm"
                            href={authUrl(`/api/split/${job.id}/parts/${part.id}/download`)}
                            download={part.fileName}
                          >
                            <Download size={14} /> 下载
                          </a>
                        </div>
                      </div>
                    );
                  })}
                </div>
              ) : null}
            </div>
          </aside>
        </section>
      ) : null}
    </div>
  );
}

import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import type { ChangeEvent, DragEvent } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  CheckCircle2,
  Download,
  FileText,
  Info,
  Layers3,
  RotateCw,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  UploadCloud,
  X,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import {
  ApiError,
  cancelPrintRiskJob,
  createPrintRiskJob,
  fetchPreview,
  fetchPrintRiskMesh,
  fetchRawFile,
  getPrintRiskJob,
  listPrintRiskJobs,
  savePrintRiskThinWall,
  uploadFileWithProgress,
} from '../lib/api';
import { authUrl } from '../lib/deploy';
import { formatBytes } from '../lib/format';
import type { FileRecord, PrintRiskJob, PrintRiskListItem, PrintRiskThinWallSettings } from '../types';
import type { ViewerSource, ViewerStats } from '../components/ViewerStage';

const ViewerStage = lazy(() => import('../components/ViewerStage').then((m) => ({ default: m.ViewerStage })));

const RISK_EXTS = ['stp', 'step', 'stl', '3mf', 'obj'];
const DEFAULT_MAX_MB = 100;

/** 「薄壁区间设置」弹窗的可编辑草稿（边界用字符串以便输入过程不丢小数点）。 */
interface ThinSettingsDraft {
  highMM: string;
  mediumMM: string;
  areaMM2: string;
  highColor: string;
  mediumColor: string;
  lowColor: string;
}

function thinDraftFrom(settings?: PrintRiskThinWallSettings): ThinSettingsDraft {
  const bands = settings?.bands;
  return {
    highMM: String(bands?.[0]?.maxMM ?? 0.5),
    mediumMM: String(bands?.[1]?.maxMM ?? 1.2),
    areaMM2: String(settings?.areaThresholdMM2 ?? 1),
    highColor: bands?.[0]?.color ?? '#ff1200',
    mediumColor: bands?.[1]?.color ?? '#ff9529',
    lowColor: bands?.[2]?.color ?? '#a5a5a5',
  };
}

function toPublicError(error: unknown, fallback: string): { message: string; hint: string } {
  if (error instanceof ApiError) return { message: error.message || fallback, hint: error.hint || '' };
  if (error instanceof Error) return { message: error.message || fallback, hint: '' };
  return { message: fallback, hint: '' };
}

function fmtDate(ms: number): string {
  try {
    const d = new Date(ms);
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
  } catch {
    return '';
  }
}

/**
 * 打印风险分析页面：上传 STEP / STL / 3MF / OBJ 模型，Go 引擎按壁厚分低/中/高风险着色面片，
 * 给出薄壁数量与壁厚数据；支持查看最近记录与一键生成 HTML 报告。
 */
export default function PrintRisk() {
  const { caps, notify } = useApp();
  const maxMB = caps?.printRisk?.maxFileMB ?? DEFAULT_MAX_MB;
  const maxBytes = caps?.printRisk?.maxFileBytes ?? DEFAULT_MAX_MB * 1024 * 1024;

  const [dragActive, setDragActive] = useState(false);
  const dragDepth = useRef(0);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [fileName, setFileName] = useState('');
  const [uploadPct, setUploadPct] = useState<number | null>(null);
  const [job, setJob] = useState<PrintRiskJob | null>(null);
  const [error, setError] = useState<{ message: string; hint: string } | null>(null);

  const [source, setSource] = useState<ViewerSource | null>(null);
  const [meshLoading, setMeshLoading] = useState(false);
  const [meshError, setMeshError] = useState('');

  const [recent, setRecent] = useState<PrintRiskListItem[]>([]);

  const [wireframe, setWireframe] = useState(false);
  const [autoRotate, setAutoRotate] = useState(true);
  const [fitSignal, setFitSignal] = useState(0);
  const [stats, setStats] = useState<ViewerStats | null>(null);

  // 「薄壁区间设置」弹窗：保存后由服务端基于分析快照重算 pcs，并同步到结果卡片与 HTML 报告。
  const [thinSettingsOpen, setThinSettingsOpen] = useState(false);
  const [thinDraft, setThinDraft] = useState<ThinSettingsDraft>(() => thinDraftFrom());
  const [savingThinSettings, setSavingThinSettings] = useState(false);

  const runSeq = useRef(0);
  const meshLoadedJob = useRef('');

  const refreshRecent = async () => {
    try {
      const res = await listPrintRiskJobs();
      setRecent(res.jobs || []);
    } catch {
      // 最近记录加载失败不影响主流程（例如 Node 回退后端）
    }
  };

  useEffect(() => {
    void refreshRecent();
    const params = new URLSearchParams(window.location.search);
    const resumeId = params.get('id');
    if (resumeId) void openJob(resumeId, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const clearCurrent = () => {
    runSeq.current += 1;
    setFileName('');
    setUploadPct(null);
    setJob(null);
    setError(null);
    setSource(null);
    setMeshLoading(false);
    setMeshError('');
    setStats(null);
    meshLoadedJob.current = '';
    window.history.replaceState(null, '', window.location.pathname);
  };

  /** 打开一个已有分析任务（最近记录 / 刷新恢复）。 */
  const openJob = async (id: string, silent = false) => {
    const seq = ++runSeq.current;
    setError(null);
    setMeshError('');
    setSource(null);
    setStats(null);
    meshLoadedJob.current = '';
    try {
      const res = await getPrintRiskJob(id);
      if (runSeq.current !== seq) return;
      setJob(res.risk);
      setFileName(res.risk.sourceName);
      setUploadPct(null);
      window.history.replaceState(null, '', `${window.location.pathname}?id=${encodeURIComponent(id)}`);
    } catch (openError) {
      if (runSeq.current !== seq) return;
      const pe = toPublicError(openError, '打开分析记录失败');
      if (!silent) notify('error', '无法打开记录', pe.message);
      else setError(pe);
    }
  };

  const startWithFile = async (file: File) => {
    const seq = ++runSeq.current;
    setError(null);
    setJob(null);
    setFileName(file.name);
    setUploadPct(0);
    setSource(null);
    setMeshLoading(false);
    setMeshError('');
    setStats(null);
    meshLoadedJob.current = '';
    window.history.replaceState(null, '', window.location.pathname);

    const ext = file.name.includes('.') ? file.name.split('.').pop()!.toLowerCase() : '';
    if (!RISK_EXTS.includes(ext)) {
      setUploadPct(null);
      setError({ message: `不支持的文件格式${ext ? `（.${ext}）` : ''}。`, hint: '请上传 STEP / STP、STL、3MF 或 OBJ 模型文件。' });
      return;
    }
    if (file.size > maxBytes) {
      setUploadPct(null);
      setError({
        message: `文件大小 ${formatBytes(file.size)} 超过分析上限 ${maxMB} MB。`,
        hint: '请先在建模软件中简化模型或拆成更小的模型后再上传。',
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

      // 分析进行中先显示原始模型预览；完成后切换为风险着色网格。
      const previewPromise = (async () => {
        try {
          if (record.formatKey === 'STEP') {
            const payload = await fetchPreview(record.id);
            if (runSeq.current !== seq) return;
            setSource({
              name: record.name, formatKey: record.formatKey, sourceKind: 'stl-preview',
              data: payload.buffer, engine: payload.engine, hintTriangles: payload.triangles || undefined,
            });
          } else {
            const data = await fetchRawFile(record.id);
            if (runSeq.current !== seq) return;
            setSource({ name: record.name, formatKey: record.formatKey, sourceKind: 'raw', data });
          }
        } catch {
          // 整体预览失败不影响分析本身；完成后仍会加载风险着色网格。
        }
      })();

      const created = await createPrintRiskJob(record.id);
      if (runSeq.current !== seq) return;
      setUploadPct(null);
      setJob(created.risk);
      window.history.replaceState(null, '', `${window.location.pathname}?id=${encodeURIComponent(created.risk.id)}`);
      void previewPromise;
    } catch (flowError) {
      if (runSeq.current !== seq) return;
      setUploadPct(null);
      const pe = toPublicError(flowError, '上传或提交分析失败');
      setError(pe);
      notify('error', '无法开始分析', pe.message);
    }
  };

  // 轮询分析状态直到结束。
  useEffect(() => {
    if (!job || (job.status !== 'queued' && job.status !== 'analyzing')) return;
    const jobId = job.id;
    let cancelled = false;
    const tick = async () => {
      try {
        const res = await getPrintRiskJob(jobId);
        if (cancelled) return;
        setJob(res.risk);
        if (res.risk.status === 'error' && res.risk.error) {
          notify('error', '分析失败', res.risk.error.message);
          void refreshRecent();
        }
      } catch (pollError) {
        if (cancelled) return;
        const pe = toPublicError(pollError, '查询分析进度失败');
        setError(pe);
        cancelled = true;
      }
    };
    const timer = window.setInterval(() => { if (!cancelled) void tick(); }, 700);
    return () => { cancelled = true; clearInterval(timer); };
  }, [job?.id, job?.status]); // eslint-disable-line react-hooks/exhaustive-deps

  // 分析完成后加载风险着色网格，并刷新最近记录。
  useEffect(() => {
    if (!job || job.status !== 'done') return;
    void refreshRecent();
    if (meshLoadedJob.current === job.id) return;
    meshLoadedJob.current = job.id;
    let cancelled = false;
    setMeshLoading(true);
    setMeshError('');
    fetchPrintRiskMesh(job.id)
      .then((buffer) => {
        if (cancelled) return;
        setSource({
          name: job.sourceName, formatKey: 'STL', sourceKind: 'risk-mesh',
          data: buffer, hintTriangles: job.result?.summary.faces,
        });
        setFitSignal((v) => v + 1);
      })
      .catch((meshErr) => {
        if (cancelled) return;
        meshLoadedJob.current = '';
        setMeshError(toPublicError(meshErr, '风险着色网格加载失败').message);
      })
      .finally(() => {
        if (!cancelled) setMeshLoading(false);
      });
    return () => { cancelled = true; };
  }, [job]); // eslint-disable-line react-hooks/exhaustive-deps

  // 如果直接打开已完成的记录（刷新恢复），上面的 effect 会加载网格；无需额外处理。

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

  const onCancel = async () => {
    if (!job || (job.status !== 'queued' && job.status !== 'analyzing')) return;
    try {
      const res = await cancelPrintRiskJob(job.id);
      setJob(res.risk);
      notify('info', '已取消分析', '不会生成分析结果与报告。');
    } catch (cancelError) {
      notify('error', '取消失败', toPublicError(cancelError, '取消失败').message);
    }
  };

  const isBusy = uploadPct !== null || (job !== null && (job.status === 'queued' || job.status === 'analyzing'));
  const result = job?.status === 'done' ? job.result : undefined;
  const sum = result?.summary;
  const thin = result?.thinWall;

  /** 打开「薄壁区间设置」弹窗，用当前结果中的设置作为初值。 */
  const openThinSettings = () => {
    setThinDraft(thinDraftFrom(thin?.settings));
    setThinSettingsOpen(true);
  };

  /** 保存薄壁区间设置：服务端基于 thinwall.bin 快照重算三档 pcs 与薄壁区域数量。 */
  const saveThinSettings = async () => {
    if (!job || !result) return;
    const high = Number(thinDraft.highMM);
    const medium = Number(thinDraft.mediumMM);
    const area = Number(thinDraft.areaMM2);
    if (!Number.isFinite(high) || !Number.isFinite(medium) || !Number.isFinite(area) ||
        high <= 0 || medium <= high || medium > 1000 || area < 0 || area > 1e6) {
      notify('error', '薄壁区间设置无效', '请填写连续递增的区间边界（0 < 高风险上限 < 中风险上限 ≤ 1000 mm），面积阈值不为负。');
      return;
    }
    const settings: PrintRiskThinWallSettings = {
      areaThresholdMM2: area,
      bands: [
        { key: 'high', label: `(0, ${high})`, minMM: 0, maxMM: high, color: thinDraft.highColor },
        { key: 'medium', label: `(${high}, ${medium})`, minMM: high, maxMM: medium, color: thinDraft.mediumColor },
        { key: 'low', label: `(${medium}, 以上)`, minMM: medium, maxMM: 0, color: thinDraft.lowColor },
      ],
    };
    setSavingThinSettings(true);
    try {
      const res = await savePrintRiskThinWall(job.id, settings);
      setJob((prev) => (prev && prev.id === job.id && prev.result
        ? { ...prev, result: { ...prev.result, thinWall: res.thinWall } }
        : prev));
      setThinSettingsOpen(false);
      notify('success', '薄壁区间设置已保存', '已按新区间重新统计薄壁检测结果与报告。');
    } catch (saveErr) {
      notify('error', '保存失败', toPublicError(saveErr, '保存薄壁区间设置失败').message);
    } finally {
      setSavingThinSettings(false);
    }
  };
  const progressPct = uploadPct !== null ? uploadPct : (job?.progress ?? (job?.status === 'done' ? 100 : 0));
  const totalFaces = Math.max(1, sum?.faces || 1);
  const highPct = sum ? Math.round((sum.highFaces / totalFaces) * 1000) / 10 : 0;
  const mediumPct = sum ? Math.round((sum.mediumFaces / totalFaces) * 1000) / 10 : 0;
  const lowPct = sum ? Math.max(0, Math.round((100 - highPct - mediumPct) * 10) / 10) : 0;
  const maxBinCount = Math.max(1, ...(result?.bins.map((b) => b.count) || [1]));
  const thresholds = result?.thresholds || { highMM: 0.8, mediumMM: 1.6 };

  return (
    <div className="page split-page print-risk-page">
      <section className="split-hero">
        <div className="split-hero__head">
          <span className="split-eyebrow"><ShieldAlert size={14} /> 打印风险分析</span>
          <h1 className="page-title">打印风险分析</h1>
          <p className="page-lede">智能检测薄壁区域，规避打印风险，免费使用，不限次数</p>
        </div>
        <div className="split-chips">
          <span className="split-chip"><Layers3 size={14} /> 文件大小：≤ {maxMB}M（文件越大时间越长）</span>
          <span className="split-chip"><Layers3 size={14} /> 支持格式：STEP、STP、STL、3MF、OBJ</span>
          <span className="split-chip split-chip--ok"><ShieldCheck size={14} /> ISO/IEC 安全隐私证书</span>
        </div>
      </section>

      <section className="split-guide">
        <p className="split-guide__lead">
          <Info size={15} />
          按低/中/高三档给模型面片着色，标出有风险的区域，并给出薄壁数量与壁厚数据；打印前就能发现风险。
        </p>
        <p className="split-guide__lead split-guide__lead--sub">
          <CheckCircle2 size={15} />
          检测结果与报告可在文件有效期内随时查看；免费使用，不限次数。
        </p>
        <div className="split-guide__steps">
          <div><span className="split-step-num">1</span><strong>上传 STP/STL/3MF/OBJ 模型文件</strong><span>支持点击或拖拽上传；单文件 ≤ {maxMB} MB</span></div>
          <div><span className="split-step-num">2</span><strong>风险色谱与壁厚数据自动生成</strong><span>Go 射线壁厚检测：低风险绿 / 中风险橙 / 高风险红</span></div>
          <div><span className="split-step-num">3</span><strong>一键生成报告</strong><span>自包含 HTML 报告，可查看、下载或打印为 PDF</span></div>
        </div>
      </section>

      {!job && uploadPct === null ? (
        <>
          <div
            className={`split-dropzone ${dragActive ? 'is-dragging' : ''}`}
            onDragEnter={onDragEnter}
            onDragOver={onDragOver}
            onDragLeave={onDragLeave}
            onDrop={onDrop}
          >
            <div className="split-dropzone__icon"><ShieldAlert size={34} /></div>
            <div className="split-dropzone__text">
              <strong>点击此处 或拖拽上传</strong>
              <span>STEP / STP、STL、3MF、OBJ（单文件 ≤ {maxMB} MB）</span>
            </div>
            <button type="button" className="button button--primary" onClick={() => fileInputRef.current?.click()}>
              <UploadCloud size={16} /> 上传 STP/STL/3MF/OBJ 模型文件
            </button>
            <input ref={fileInputRef} type="file" hidden accept=".step,.stp,.stl,.3mf,.obj" onChange={onPickFiles} />
            {error ? (
              <div className="split-error" role="alert">
                <AlertCircle size={16} />
                <div><strong>{error.message}</strong>{error.hint ? <span>{error.hint}</span> : null}</div>
              </div>
            ) : null}
          </div>

          {recent.length > 0 ? (
            <div className="split-parts-card pr-recent">
              <div className="split-parts-head">
                <strong>最近分析记录</strong>
                <span>文件有效期内可随时查看结果与报告</span>
              </div>
              <div className="pr-recent-list">
                {recent.map((item) => (
                  <div className="pr-recent-item" key={item.id}>
                    <button type="button" className="pr-recent-main" onClick={() => void openJob(item.id)}>
                      <strong>{item.sourceName}</strong>
                      <span>
                        {item.formatLabel} · {formatBytes(item.size)} · {fmtDate(item.createdAt)}
                        {item.status === 'done'
                          ? ` · 薄壁 ${item.thinWallCount} 处 · 最小 ${item.minThicknessMM.toFixed(2)} mm`
                          : ' · 分析失败'}
                      </span>
                    </button>
                    <button type="button" className="button button--ghost button--sm" onClick={() => void openJob(item.id)}>
                      查看结果
                    </button>
                  </div>
                ))}
              </div>
            </div>
          ) : null}
        </>
      ) : null}

      {uploadPct !== null ? (
        <div className="split-progress-card">
          <div className="split-progress-head">
            <strong>正在上传 {fileName}</strong>
            <span>{uploadPct}%</span>
          </div>
          <div className="progress-bar"><span style={{ width: `${Math.min(100, uploadPct)}%` }} /></div>
          <p className="split-muted">上传完成后将自动进行薄壁检测与风险着色。</p>
        </div>
      ) : null}

      {job ? (
        <section className="split-workspace">
          <div className="split-canvas-panel">
            <div className="split-canvas-toolbar">
              <div className="split-canvas-title">
                <strong>{job.sourceName}</strong>
                {stats?.triangles ? <span className="measure-chip">{stats.triangles.toLocaleString()} 三角面</span> : null}
                {stats?.dims ? <span className="measure-chip">{stats.dims.map((v) => v.toFixed(1)).join(' × ')}</span> : null}
              </div>
              <div className="split-canvas-actions">
                <button type="button" className={`button button--ghost button--sm ${wireframe ? 'is-toggled' : ''}`} onClick={() => setWireframe((v) => !v)} disabled={!source}>线框</button>
                <button type="button" className={`button button--ghost button--sm ${autoRotate ? 'is-toggled' : ''}`} onClick={() => setAutoRotate((v) => !v)} disabled={!source}><RotateCw size={14} /> 自动旋转</button>
                <button type="button" className="button button--ghost button--sm" onClick={() => setFitSignal((v) => v + 1)} disabled={!source}>适配视图</button>
              </div>
            </div>
            <div className="split-canvas-body">
              {source ? (
                <Suspense fallback={<div className="split-canvas-empty">正在加载三维预览组件…</div>}>
                  <ViewerStage
                    source={source} mode="3d" wireframe={wireframe}
                    autoRotate={autoRotate} fitSignal={fitSignal} onStats={setStats}
                  />
                </Suspense>
              ) : (
                <div className="split-canvas-empty">
                  {meshError ? (
                    <>
                      <AlertTriangle size={22} />
                      <strong>风险着色预览加载失败</strong>
                      <span>{meshError}</span>
                    </>
                  ) : meshLoading ? (
                    <>
                      <div className="spinner" />
                      <span>正在加载风险着色网格…</span>
                    </>
                  ) : (
                    <span>分析进行中，完成后将在此显示风险色谱</span>
                  )}
                </div>
              )}
              {source && result ? (
                <div className="pr-legend-overlay">
                  <span><i className="pr-dot pr-dot--low" />低风险 ≥ {thresholds.mediumMM.toFixed(1)} mm</span>
                  <span><i className="pr-dot pr-dot--medium" />中风险 {thresholds.highMM.toFixed(1)}–{thresholds.mediumMM.toFixed(1)} mm</span>
                  <span><i className="pr-dot pr-dot--high" />高风险 &lt; {thresholds.highMM.toFixed(1)} mm</span>
                </div>
              ) : null}
              {source && meshLoading ? (
                <div className="split-canvas-loading"><div className="spinner" /><span>正在加载风险着色网格…</span></div>
              ) : null}
              {job.status === 'queued' || job.status === 'analyzing' ? (
                <div className="split-canvas-overlay">
                  <div className="split-overlay-card">
                    <strong><ShieldAlert size={16} /> 正在进行打印风险分析</strong>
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
                {job.status === 'queued' || job.status === 'analyzing' ? (
                  <button type="button" className="button button--ghost button--sm" onClick={() => void onCancel()}>取消分析</button>
                ) : null}
                {rankDone(job) ? (
                  <a className="button button--primary button--sm" href={authUrl(`/api/print-risk/${job.id}/report`)} download>
                    <FileText size={14} /> 一键生成报告
                  </a>
                ) : null}
                <button type="button" className="button button--ghost button--sm" onClick={clearCurrent} disabled={isBusy}>
                  重新上传 / 新的分析
                </button>
              </div>
              {job.status === 'cancelled' ? <p className="split-muted">分析已取消，没有生成结果与报告。</p> : null}
            </div>

            {result && sum ? (
              <>
                {thin ? (
                  <div className="split-parts-card pr-thin-card">
                    <div className="split-parts-head">
                      <strong>薄壁检测结果</strong>
                      <button type="button" className="button button--ghost button--sm" onClick={openThinSettings}>
                        <SlidersHorizontal size={13} /> 薄壁区间设置
                      </button>
                    </div>
                    <div className="pr-thin-risk">
                      <span>有无风险</span>
                      <strong className={thin.hasRisk ? 'is-danger' : 'is-ok'}>{thin.hasRisk ? '有风险' : '无风险'}</strong>
                    </div>
                    <div className="pr-thin-bands">
                      <div className="pr-thin-bands-head"><span>薄壁区间 (mm)</span><span>数量显示</span></div>
                      {thin.settings.bands.map((band) => (
                        <div className="pr-thin-band-row" key={band.key}>
                          <span className="pr-thin-band-label">
                            <i className="pr-thin-swatch" style={{ background: band.color }} />
                            {band.label}
                          </span>
                          <strong>{thin.bandCounts[band.key] ?? 0} pcs</strong>
                        </div>
                      ))}
                    </div>
                    <div className="pr-thin-metrics">
                      <div><span>最大壁厚</span><strong>{thin.maxThicknessMM.toFixed(2)} mm</strong></div>
                      <div><span>最小壁厚</span><strong>{thin.minThicknessMM.toFixed(2)} mm</strong></div>
                      <div>
                        <span>薄壁区域</span>
                        <em>薄壁区域定义 &gt; {formatThinArea(thin.settings.areaThresholdMM2)} mm²</em>
                      </div>
                      <div>
                        <span>薄壁区域数量</span>
                        <strong className={thin.hasRisk ? 'is-danger' : ''}>{thin.thinWallCount} pcs</strong>
                      </div>
                    </div>
                    <p className="pr-thin-tip">Tips：高风险面片 = 薄壁；按连通薄壁区域数（pcs）统计</p>
                  </div>
                ) : null}
                <div className="pr-summary-grid">
                  <div className="pr-card">
                    <span>薄壁区域</span>
                    <strong className={sum.thinWallCount > 0 ? 'is-danger' : 'is-ok'}>{sum.thinWallCount} 处</strong>
                    <em>高风险 {sum.highFaces} 面 · 中风险 {sum.mediumFaces} 面</em>
                  </div>
                  <div className="pr-card">
                    <span>最小壁厚</span>
                    <strong>{sum.minThicknessMM.toFixed(2)} mm</strong>
                    <em>薄壁平均 {sum.thinAvgThicknessMM.toFixed(2)} mm</em>
                  </div>
                  <div className="pr-card">
                    <span>网格水密性</span>
                    <strong className={sum.watertight ? 'is-ok' : 'is-warn'}>{sum.watertight ? '封闭流形' : `开放边 ${sum.openEdges}`}</strong>
                    <em>{sum.faces.toLocaleString()} 面 · {sum.vertices.toLocaleString()} 顶点</em>
                  </div>
                  <div className="pr-card">
                    <span>模型尺寸</span>
                    <strong>{sum.sizeMM.map((v) => v.toFixed(1)).join(' × ')}</strong>
                    <em>mm · 体积 {sum.volumeMM3.toFixed(1)} mm³</em>
                  </div>
                </div>

                <div className="split-parts-card">
                  <div className="split-parts-head">
                    <strong>风险色谱与壁厚分布</strong>
                    <span>平均 {sum.avgThicknessMM.toFixed(2)} mm · 中位 {sum.medianThicknessMM.toFixed(2)} mm</span>
                  </div>
                  <div className="pr-legend">
                    <span><i className="pr-dot pr-dot--low" />低风险 {sum.lowFaces} 面（{lowPct}%）</span>
                    <span><i className="pr-dot pr-dot--medium" />中风险 {sum.mediumFaces} 面（{mediumPct}%）</span>
                    <span><i className="pr-dot pr-dot--high" />高风险 {sum.highFaces} 面（{highPct}%）</span>
                  </div>
                  <div className="pr-distbar" title="面片风险占比">
                    <span className="pr-distbar__high" style={{ width: `${highPct}%` }} />
                    <span className="pr-distbar__medium" style={{ width: `${mediumPct}%` }} />
                    <span className="pr-distbar__low" style={{ width: `${lowPct}%` }} />
                  </div>
                  <p className="split-muted">
                    已测厚 {sum.measuredFaces.toLocaleString()} 面 · 未测到 {sum.unmeasuredFaces} 面（按中风险提示）· 最大壁厚 {sum.maxThicknessMM.toFixed(2)} mm
                  </p>
                  <div className="pr-hist">
                    {result.bins.map((bin) => (
                      <div className="pr-hist-row" key={bin.label}>
                        <span className="pr-hist-label">{bin.label}</span>
                        <div className="pr-hist-track"><span style={{ width: `${Math.round((bin.count / maxBinCount) * 100)}%` }} /></div>
                        <span className="pr-hist-count">{bin.count}</span>
                      </div>
                    ))}
                  </div>
                  {result.warnings?.length ? (
                    <div className="pr-warnings">
                      {result.warnings.map((w) => (
                        <div className="split-warning" key={w}><AlertTriangle size={14} /> {w}</div>
                      ))}
                    </div>
                  ) : null}
                </div>

                <div className="split-parts-card">
                  <div className="split-parts-head">
                    <strong>薄壁区域明细</strong>
                    <span>{sum.thinWallCount > 0 ? `共 ${sum.thinWallCount} 处${sum.thinWallCount > result.regions.length ? `，列出前 ${result.regions.length} 处` : ''}` : '未检测到薄壁'}</span>
                  </div>
                  {result.regions.length === 0 ? (
                    <div className="pr-clear">
                      <CheckCircle2 size={18} />
                      <span>未检测到薄壁区域：所有已测厚面片的壁厚均不低于 {thresholds.mediumMM.toFixed(1)} mm。</span>
                    </div>
                  ) : (
                    <div className="pr-regions">
                      {result.regions.map((region) => (
                        <div className="pr-region" key={region.id}>
                          <div className="pr-region-head">
                            <span className="pr-region-id">#{region.id}</span>
                            <span className={`pr-badge ${region.risk === 'high' ? 'pr-badge--high' : 'pr-badge--medium'}`}>
                              {region.risk === 'high' ? '高风险' : '中风险'}
                            </span>
                            <span className="pr-region-faces">{region.faces} 面 · {region.areaMM2.toFixed(1)} mm²</span>
                          </div>
                          <div className="pr-region-data">
                            <span>最小 <strong>{region.minMM.toFixed(3)} mm</strong></span>
                            <span>平均 <strong>{region.avgMM.toFixed(3)} mm</strong></span>
                            <span>最大 <strong>{region.maxMM.toFixed(3)} mm</strong></span>
                          </div>
                          <div className="pr-region-center">
                            中心位置 ({region.center.map((v) => v.toFixed(1)).join(', ')}) mm
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                <div className="split-parts-card pr-info-card">
                  <div className="split-parts-head">
                    <strong>检测说明</strong>
                    <span>结果可在文件有效期内随时查看</span>
                  </div>
                  <p className="split-muted">
                    判定阈值：高风险 &lt; {thresholds.highMM.toFixed(1)} mm；中风险 {thresholds.highMM.toFixed(1)}–{thresholds.mediumMM.toFixed(1)} mm；低风险 ≥ {thresholds.mediumMM.toFixed(1)} mm（按常见 0.4 mm 喷嘴 FDM 打印经验设定）。
                  </p>
                  <p className="split-muted">
                    检测方法：对每个三角面沿法向内侧发射射线，以最近交点距离作为局部壁厚（BVH 加速）；未命中相对表面的面按中风险提示。结果受网格质量影响，不等同于切片仿真，请结合实际材料与工艺判断。
                  </p>
                  <div className="split-status-actions">
                    <a className="button button--primary button--sm" href={authUrl(`/api/print-risk/${job.id}/report`)} download>
                      <Download size={14} /> 一键生成报告
                    </a>
                  </div>
                </div>
              </>
            ) : (
              <div className="split-parts-card">
                <div className="split-parts-head">
                  <strong>分析结果</strong>
                  <span>{job.status === 'error' ? '分析失败' : '分析完成后展示风险色谱与壁厚数据'}</span>
                </div>
                {job.status === 'queued' || job.status === 'analyzing' ? (
                  <div className="split-parts-empty">
                    <div className="spinner" />
                    <span>{job.stage || '正在分析…'}</span>
                  </div>
                ) : null}
                {job.status === 'error' || job.status === 'cancelled' ? (
                  <div className="split-parts-empty">
                    <AlertCircle size={20} />
                    <span>{job.status === 'cancelled' ? '分析已取消。' : '分析未完成，没有可查看的结果。'}</span>
                  </div>
                ) : null}
              </div>
            )}
          </aside>
        </section>
      ) : null}

      {thinSettingsOpen ? (
        <div className="pr-modal-backdrop" onClick={() => { if (!savingThinSettings) setThinSettingsOpen(false); }}>
          <div className="pr-modal" role="dialog" aria-modal="true" aria-label="薄壁区间设置" onClick={(e) => e.stopPropagation()}>
            <div className="pr-modal-head">
              <strong>薄壁区间设置</strong>
              <button type="button" className="pr-modal-close" aria-label="关闭" onClick={() => setThinSettingsOpen(false)} disabled={savingThinSettings}>
                <X size={16} />
              </button>
            </div>
            <p className="pr-modal-tip">Tips：高风险面片 = 薄壁</p>
            <div className="pr-modal-rows">
              <div className="pr-modal-row">
                <input type="color" className="pr-modal-color" aria-label="高风险颜色" value={thinDraft.highColor}
                  onChange={(e) => setThinDraft((d) => ({ ...d, highColor: e.target.value }))} />
                <span className="pr-modal-name">高风险</span>
                <span className="pr-modal-range">0 ~</span>
                <input type="number" className="pr-modal-input" aria-label="高风险上限 mm" step="0.1" min="0" max="1000"
                  value={thinDraft.highMM} onChange={(e) => setThinDraft((d) => ({ ...d, highMM: e.target.value }))} />
                <span className="pr-modal-unit">mm</span>
              </div>
              <div className="pr-modal-row">
                <input type="color" className="pr-modal-color" aria-label="中风险颜色" value={thinDraft.mediumColor}
                  onChange={(e) => setThinDraft((d) => ({ ...d, mediumColor: e.target.value }))} />
                <span className="pr-modal-name">中风险</span>
                <span className="pr-modal-range">{thinDraft.highMM} ~</span>
                <input type="number" className="pr-modal-input" aria-label="中风险上限 mm" step="0.1" min="0" max="1000"
                  value={thinDraft.mediumMM} onChange={(e) => setThinDraft((d) => ({ ...d, mediumMM: e.target.value }))} />
                <span className="pr-modal-unit">mm</span>
              </div>
              <div className="pr-modal-row">
                <input type="color" className="pr-modal-color" aria-label="低风险颜色" value={thinDraft.lowColor}
                  onChange={(e) => setThinDraft((d) => ({ ...d, lowColor: e.target.value }))} />
                <span className="pr-modal-name">低风险</span>
                <span className="pr-modal-range">{thinDraft.mediumMM} mm 以上</span>
              </div>
              <div className="pr-modal-row pr-modal-row--area">
                <span className="pr-modal-name">薄壁区域定义</span>
                <span className="pr-modal-range">面积 &gt;</span>
                <input type="number" className="pr-modal-input" aria-label="薄壁区域面积阈值 mm²" step="0.5" min="0" max="1000000"
                  value={thinDraft.areaMM2} onChange={(e) => setThinDraft((d) => ({ ...d, areaMM2: e.target.value }))} />
                <span className="pr-modal-unit">mm²</span>
              </div>
            </div>
            <p className="pr-modal-note">三档区间首尾相接；保存后按连通区域数重新统计薄壁检测结果，并同步更新 HTML 报告。</p>
            <div className="pr-modal-actions">
              <button type="button" className="button button--ghost button--sm" onClick={() => setThinSettingsOpen(false)} disabled={savingThinSettings}>
                取消
              </button>
              <button type="button" className="button button--primary button--sm" onClick={() => void saveThinSettings()} disabled={savingThinSettings}>
                {savingThinSettings ? '保存中…' : '保存'}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </div>
  );
}

function formatThinArea(v: number): string {
  return Number.isInteger(v) ? String(v) : String(Math.round(v * 100) / 100);
}

function rankDone(job: PrintRiskJob | null): boolean {
  return !!job && job.status === 'done' && !!job.result;
}

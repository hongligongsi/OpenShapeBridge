import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import type { ChangeEvent, DragEvent } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  CheckCircle2,
  Download,
  Factory,
  FileText,
  Info,
  Layers3,
  Lightbulb,
  RotateCw,
  ShieldCheck,
  UploadCloud,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import {
  ApiError,
  cancelCNCJob,
  createCNCJob,
  fetchCNCMesh,
  fetchPreview,
  getCNCJob,
  listCNCJobs,
  uploadFileWithProgress,
} from '../lib/api';
import { authUrl } from '../lib/deploy';
import { formatBytes } from '../lib/format';
import type { CNCJob, CNCListItem, FileRecord } from '../types';
import type { ViewerSource, ViewerStats } from '../components/ViewerStage';

const ViewerStage = lazy(() => import('../components/ViewerStage').then((m) => ({ default: m.ViewerStage })));

// CNC 制造分析仅支持 STEP / STP 单零件模型；装配体会在分析时被拒绝并给出明确提示。
const CNC_EXTS = ['stp', 'step'];
const DEFAULT_MAX_MB = 150;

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

/** 把综合风险等级映射为界面文案与样式类。 */
function riskLabel(risk?: string): { text: string; cls: string } {
  if (risk === 'high') return { text: '高风险', cls: 'is-danger' };
  if (risk === 'medium') return { text: '中风险', cls: 'is-warn' };
  return { text: '低风险', cls: 'is-ok' };
}

/**
 * CNC 制造分析页面：上传 STEP / STP 单零件模型，Go + OCCT 引擎自动执行 19 项可加工性检查
 * （尺寸、底部 R 角、深腔、深槽、深孔、微孔、内圆角、窄槽、薄壁、通/盲尖角边、倒扣孔、
 * 斜孔、Logo、倒扣特征、螺纹、STL 网格、相同特征、内部结构），在模型上着色标出问题位置，
 * 逐条给出修改建议与自包含 HTML 报告，检测完成后第一时间通知用户。
 */
export default function CNCAnalysis() {
  const { caps, notify } = useApp();
  const maxMB = caps?.cnc?.maxFileMB ?? DEFAULT_MAX_MB;
  const maxBytes = caps?.cnc?.maxFileBytes ?? DEFAULT_MAX_MB * 1024 * 1024;

  const [dragActive, setDragActive] = useState(false);
  const dragDepth = useRef(0);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [fileName, setFileName] = useState('');
  const [uploadPct, setUploadPct] = useState<number | null>(null);
  const [job, setJob] = useState<CNCJob | null>(null);
  const [error, setError] = useState<{ message: string; hint: string } | null>(null);

  const [source, setSource] = useState<ViewerSource | null>(null);
  const [meshLoading, setMeshLoading] = useState(false);
  const [meshError, setMeshError] = useState('');

  const [recent, setRecent] = useState<CNCListItem[]>([]);

  const [wireframe, setWireframe] = useState(false);
  const [autoRotate, setAutoRotate] = useState(true);
  const [fitSignal, setFitSignal] = useState(0);
  const [stats, setStats] = useState<ViewerStats | null>(null);

  const runSeq = useRef(0);
  const meshLoadedJob = useRef('');
  const activeJobRef = useRef('');
  const notifiedJobRef = useRef('');

  const refreshRecent = async () => {
    try {
      const res = await listCNCJobs();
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
    activeJobRef.current = '';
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
      const res = await getCNCJob(id);
      if (runSeq.current !== seq) return;
      setJob(res.cnc);
      setFileName(res.cnc.sourceName);
      setUploadPct(null);
      if (res.cnc.status === 'done') {
        // 恢复历史记录时不重复弹完成通知。
        activeJobRef.current = '';
        notifiedJobRef.current = res.cnc.id;
      }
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
    activeJobRef.current = '';
    notifiedJobRef.current = '';
    window.history.replaceState(null, '', window.location.pathname);

    const ext = file.name.includes('.') ? file.name.split('.').pop()!.toLowerCase() : '';
    if (!CNC_EXTS.includes(ext)) {
      setUploadPct(null);
      setError({
        message: `不支持的文件格式${ext ? `（.${ext}）` : ''}。`,
        hint: 'CNC 制造分析仅支持 STEP / STP 单零件实体文件（不支持装配体）；其他格式请先转换为 STEP。',
      });
      return;
    }
    if (file.size > maxBytes) {
      setUploadPct(null);
      setError({
        message: `文件大小 ${formatBytes(file.size)} 超过分析上限 ${maxMB} MB。`,
        hint: '请先在 CAD 软件中精简模型或简化几何后再上传。',
      });
      return;
    }

    // 在用户触发上传时申请浏览器通知权限，检测完成后第一时间提醒。
    if (typeof Notification !== 'undefined' && Notification.permission === 'default') {
      void Notification.requestPermission().catch(() => {});
    }

    try {
      const uploaded = await uploadFileWithProgress(file, (loaded, total) => {
        if (runSeq.current !== seq) return;
        setUploadPct(total > 0 ? Math.round((loaded / total) * 100) : 0);
      });
      if (runSeq.current !== seq) return;
      const record: FileRecord = uploaded.file;
      setUploadPct(100);

      // 分析进行中先显示模型整体预览；完成后切换为带问题位置着色的网格。
      const previewPromise = (async () => {
        try {
          const payload = await fetchPreview(record.id);
          if (runSeq.current !== seq) return;
          setSource({
            name: record.name, formatKey: record.formatKey, sourceKind: 'stl-preview',
            data: payload.buffer, engine: payload.engine, hintTriangles: payload.triangles || undefined,
          });
        } catch {
          // 整体预览失败不影响分析本身；完成后仍会加载问题着色网格。
        }
      })();

      const created = await createCNCJob(record.id);
      if (runSeq.current !== seq) return;
      setUploadPct(null);
      activeJobRef.current = created.cnc.id;
      setJob(created.cnc);
      window.history.replaceState(null, '', `${window.location.pathname}?id=${encodeURIComponent(created.cnc.id)}`);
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
        const res = await getCNCJob(jobId);
        if (cancelled) return;
        setJob(res.cnc);
        if (res.cnc.status === 'error' && res.cnc.error) {
          notify('error', '分析失败', res.cnc.error.message);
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

  // 分析完成后：加载问题着色网格、刷新最近记录，并在首次完成时提醒用户。
  useEffect(() => {
    if (!job || job.status !== 'done') return;
    void refreshRecent();
    if (activeJobRef.current === job.id && notifiedJobRef.current !== job.id) {
      notifiedJobRef.current = job.id;
      const sum = job.result?.summary;
      const message = sum
        ? `可加工性评分 ${sum.score} 分，发现 ${sum.highRiskCount} 项高风险、${sum.mediumRiskCount} 项中风险问题。`
        : '检测已完成，可查看问题位置与修改建议。';
      notify(sum && sum.highRiskCount > 0 ? 'info' : 'success', 'CNC 制造分析完成', message);
      if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        try {
          new Notification('CNC 制造分析完成', { body: `${job.sourceName}：${message}` });
        } catch {
          // 某些环境（如无头浏览器）不允许构造系统通知，忽略即可。
        }
      }
    }
    if (meshLoadedJob.current === job.id) return;
    meshLoadedJob.current = job.id;
    let cancelled = false;
    setMeshLoading(true);
    setMeshError('');
    fetchCNCMesh(job.id)
      .then((buffer) => {
        if (cancelled) return;
        setSource({
          name: job.sourceName, formatKey: 'STL', sourceKind: 'cnc-mesh',
          data: buffer, hintTriangles: job.result?.summary.faces,
        });
        setFitSignal((v) => v + 1);
      })
      .catch((meshErr) => {
        if (cancelled) return;
        meshLoadedJob.current = '';
        setMeshError(toPublicError(meshErr, '问题着色网格加载失败').message);
      })
      .finally(() => {
        if (!cancelled) setMeshLoading(false);
      });
    return () => { cancelled = true; };
  }, [job]); // eslint-disable-line react-hooks/exhaustive-deps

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
      const res = await cancelCNCJob(job.id);
      setJob(res.cnc);
      notify('info', '已取消分析', '不会生成分析结果与报告。');
    } catch (cancelError) {
      notify('error', '取消失败', toPublicError(cancelError, '取消失败').message);
    }
  };

  const isBusy = uploadPct !== null || (job !== null && (job.status === 'queued' || job.status === 'analyzing'));
  const result = job?.status === 'done' ? job.result : undefined;
  const sum = result?.summary;
  const progressPct = uploadPct !== null ? uploadPct : (job?.progress ?? (job?.status === 'done' ? 100 : 0));
  const risk = riskLabel(sum?.overallRisk);
  const issueCount = sum ? sum.highRiskCount + sum.mediumRiskCount : 0;
  const deepCount = (sum?.checks ?? [])
    .filter((c) => c.key === 'deep_cavity' || c.key === 'deep_slot' || c.key === 'deep_hole')
    .reduce((acc, c) => acc + c.issues, 0);

  return (
    <div className="page split-page print-risk-page cnc-page">
      <section className="split-hero">
        <div className="split-hero__head">
          <span className="split-eyebrow"><Factory size={14} /> CNC制造分析</span>
          <h1 className="page-title">CNC制造分析</h1>
          <p className="page-lede">智能检测加工风险，降低返工成本，免费使用，不限次数</p>
        </div>
        <div className="split-chips">
          <span className="split-chip"><Layers3 size={14} /> 文件大小：≤ {maxMB}M（文件越大时间越长）</span>
          <span className="split-chip"><Layers3 size={14} /> 支持格式：STEP、STP（不支持装配体格式）</span>
          <span className="split-chip split-chip--ok"><ShieldCheck size={14} /> ISO/IEC 安全隐私证书</span>
        </div>
      </section>

      <section className="split-guide">
        <p className="split-guide__lead">
          <Info size={15} />
          CNC制造分析说明：自动执行 19 项可加工性检查（尺寸、底部R角、深腔/深槽/深孔、微孔、内圆角、窄槽、薄壁、通/盲尖角边、倒扣孔与倒扣特征、斜孔、Logo、螺纹、STL网格、相同特征、内部结构），在模型上标出问题位置并给出修改建议；检测完成后第一时间通知你。
        </p>
        <p className="split-guide__lead split-guide__lead--sub">
          <CheckCircle2 size={15} />
          检测结果与报告可在文件有效期内随时查看；免费使用，不限次数。
        </p>
        <div className="split-guide__steps">
          <div><span className="split-step-num">1</span><strong>上传 STEP / STP 单零件模型文件</strong><span>不支持装配体格式；单文件 ≤ {maxMB} MB</span></div>
          <div><span className="split-step-num">2</span><strong>自动检查，在模型上标出问题位置</strong><span>19 项检查逐项判定，问题面片着色标记</span></div>
          <div><span className="split-step-num">3</span><strong>给出修改建议并一键生成报告</strong><span>自包含 HTML 报告，可查看、下载或打印为 PDF</span></div>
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
            <div className="split-dropzone__icon"><Factory size={34} /></div>
            <div className="split-dropzone__text">
              <strong>点击此处 或拖拽上传</strong>
              <span>STEP、STP（不支持装配体格式；单文件 ≤ {maxMB} MB）</span>
            </div>
            <button type="button" className="button button--primary" onClick={() => fileInputRef.current?.click()}>
              <UploadCloud size={16} /> 上传 STEP / STP 模型文件
            </button>
            <input ref={fileInputRef} type="file" hidden accept=".step,.stp" onChange={onPickFiles} />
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
                          ? ` · ${riskLabel(item.overallRisk).text} · 评分 ${item.score} 分 · 高风险 ${item.highRiskCount} / 中风险 ${item.mediumRiskCount}`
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
          <p className="split-muted">上传完成后将自动进行 CNC 制造分析并在模型上标出问题位置。</p>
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
                      <strong>问题着色预览加载失败</strong>
                      <span>{meshError}</span>
                    </>
                  ) : meshLoading ? (
                    <>
                      <div className="spinner" />
                      <span>正在加载问题着色网格…</span>
                    </>
                  ) : (
                    <span>分析进行中，完成后将在此标出问题位置</span>
                  )}
                </div>
              )}
              {source && result ? (
                <div className="pr-legend-overlay">
                  <span><i className="cnc-dot cnc-dot--normal" />正常</span>
                  <span><i className="cnc-dot cnc-dot--medium" />中风险</span>
                  <span><i className="cnc-dot cnc-dot--high" />高风险</span>
                </div>
              ) : null}
              {source && meshLoading ? (
                <div className="split-canvas-loading"><div className="spinner" /><span>正在加载问题着色网格…</span></div>
              ) : null}
              {job.status === 'queued' || job.status === 'analyzing' ? (
                <div className="split-canvas-overlay">
                  <div className="split-overlay-card">
                    <strong><Factory size={16} /> 正在进行 CNC 制造分析</strong>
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
                  <a className="button button--primary button--sm" href={authUrl(`/api/cnc-analysis/${job.id}/report`)} download>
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
                <div className="pr-summary-grid">
                  <div className="pr-card">
                    <span>综合风险等级</span>
                    <strong className={risk.cls}>{risk.text}</strong>
                    <em>可加工性评分 {sum.score} / 100</em>
                  </div>
                  <div className="pr-card">
                    <span>问题数量</span>
                    <strong className={sum.highRiskCount > 0 ? 'is-danger' : sum.mediumRiskCount > 0 ? 'is-warn' : 'is-ok'}>{issueCount} 项</strong>
                    <em>高风险 {sum.highRiskCount} · 中风险 {sum.mediumRiskCount}{sum.infoCount > 0 ? ` · 提示 ${sum.infoCount}` : ''}</em>
                  </div>
                  <div className="pr-card">
                    <span>外形尺寸</span>
                    <strong>{sum.dimensions.map((v) => v.toFixed(1)).join(' × ')}</strong>
                    <em>mm{sum.volumeMM3 > 0 ? ` · 体积 ${sum.volumeMM3.toFixed(1)} mm³` : ''}</em>
                  </div>
                  <div className="pr-card">
                    <span>特征统计</span>
                    <strong>{sum.holeCount} 孔 · {sum.filletCount} 圆角 · {sum.slotCount} 槽</strong>
                    <em>深腔/槽/孔 {deepCount} 项 · 内腔 {sum.internalVoidCount} 个 · 三角面 {sum.faces.toLocaleString()}</em>
                  </div>
                </div>

                <div className="split-parts-card">
                  <div className="split-parts-head">
                    <strong>检查项汇总（19 项）</strong>
                    <span>尺寸 · 圆角 · 槽/孔/薄壁 · 尖角边 · 倒扣 · 螺纹 · Logo · STL网格 · 内部结构</span>
                  </div>
                  <div className="cnc-checks">
                    {sum.checks.map((ck) => (
                      <div className="cnc-check" key={ck.key}>
                        <div className="cnc-check-head">
                          <strong>{ck.label}</strong>
                          <span className={`pr-badge ${ck.high > 0 ? 'pr-badge--high' : ck.medium > 0 ? 'pr-badge--medium' : ck.info > 0 ? 'cnc-badge--info' : 'cnc-badge--ok'}`}>
                            {ck.issues === 0 ? '通过' : `${ck.issues} 项`}
                          </span>
                        </div>
                        <span className="split-muted">
                          {ck.issues === 0
                            ? '未发现明显风险'
                            : [ck.high > 0 ? `高风险 ${ck.high}` : '', ck.medium > 0 ? `中风险 ${ck.medium}` : '', ck.info > 0 ? `提示 ${ck.info}` : ''].filter(Boolean).join(' · ')}
                        </span>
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
                    <strong>问题清单与修改建议</strong>
                    <span>{issueCount > 0 ? `共 ${issueCount} 项，已在模型上标出位置` : '未发现问题'}</span>
                  </div>
                  {result.issues.length === 0 ? (
                    <div className="pr-clear">
                      <CheckCircle2 size={18} />
                      <span>19 项检查均未发现加工风险。</span>
                    </div>
                  ) : (
                    <div className="pr-regions">
                      {result.issues.map((issue) => (
                        <div className="pr-region cnc-issue" key={issue.id}>
                          <div className="pr-region-head">
                            <span className="pr-region-id">#{issue.id}</span>
                            <span className={`pr-badge ${issue.severity === 'high' ? 'pr-badge--high' : issue.severity === 'medium' ? 'pr-badge--medium' : 'cnc-badge--info'}`}>
                              {issue.severity === 'high' ? '高风险' : issue.severity === 'medium' ? '中风险' : '提示'}
                            </span>
                            <span className="pr-region-faces">{issue.categoryLabel}</span>
                          </div>
                          <strong className="cnc-issue-title">{issue.title}</strong>
                          <p className="cnc-issue-detail">{issue.detail}</p>
                          <div className="pr-region-center">
                            问题位置 ({issue.location.map((v) => v.toFixed(1)).join(', ')}) mm
                          </div>
                          <div className="cnc-suggestion">
                            <Lightbulb size={14} />
                            <span><strong>修改建议：</strong>{issue.suggestion}</span>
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
                    检查项（19 项）：尺寸检测、底部R角检测、深腔检测、深槽检测、深孔检测、微孔检测、内圆角检测、窄槽检测、薄壁检测、通尖角边检测、盲尖角边检测、倒扣孔特征检测、斜孔检测、Logo检测、倒扣特征检测、螺纹检测、STL模型检测、检测相同特征、内部结构检测。模型上以灰蓝 = 正常、橙 = 中风险、红 = 高风险标出问题位置；提示性发现（如相同特征聚合）不参与风险扣分。
                  </p>
                  <p className="split-muted">
                    主要阈值：任一外形 &gt; {result.thresholds.envelopeMediumMM.toFixed(0)} mm 或最小外形 &lt; {result.thresholds.minDimMediumMM.toFixed(1)} mm；孔径 &lt; {result.thresholds.smallHoleMediumMM.toFixed(1)} mm；孔深径比 &gt; {result.thresholds.deepRatioMedium.toFixed(1)}；槽深宽比 &gt; {result.thresholds.deepSlotRatioMedium.toFixed(1)}；内圆角 / 底部 R &lt; {result.thresholds.filletMediumMM.toFixed(1)} mm；槽宽 &lt; {result.thresholds.slotWidthMediumMM.toFixed(1)} mm；壁厚 &lt; {result.thresholds.thinWallMediumMM.toFixed(1)} mm；凹棱法向夹角 ≤ {result.thresholds.sharpMediumDeg.toFixed(0)}°。
                  </p>
                  <p className="split-muted">
                    判定边界：Logo、螺纹、倒扣特征基于 B-Rep 曲面类型与朝向的几何启发式识别，内部空腔基于 14³ 采样网格估计，STL模型检测针对 STEP 三角化后的中间网格（不开放 STL 上传）；上述项目均在问题详情中标注局限，请结合工程图人工复核。全部结果基于几何规则自动判定，仅供加工前自查参考。
                  </p>
                  <div className="split-status-actions">
                    <a className="button button--primary button--sm" href={authUrl(`/api/cnc-analysis/${job.id}/report`)} download>
                      <Download size={14} /> 一键生成报告
                    </a>
                  </div>
                </div>
              </>
            ) : (
              <div className="split-parts-card">
                <div className="split-parts-head">
                  <strong>分析结果</strong>
                  <span>{job.status === 'error' ? '分析失败' : '分析完成后展示问题位置与修改建议'}</span>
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
    </div>
  );
}

function rankDone(job: CNCJob | null): boolean {
  return !!job && job.status === 'done' && !!job.result;
}

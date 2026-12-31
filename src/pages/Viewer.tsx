import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ChangeEvent, DragEvent } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  Box,
  CheckCircle2,
  Eye,
  FileWarning,
  Focus,
  Layers3,
  Loader2,
  Maximize2,
  RefreshCw,
  RotateCw,
  Ruler,
  ShieldCheck,
  Trash2,
  UploadCloud,
  X,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import { FormatBadge } from '../components/FormatBadge';
import { Modal } from '../components/Modal';
import type { ViewerMode, ViewerSource, ViewerStats } from '../components/ViewerStage';
import { collectDroppedFiles, readDroppedEntries } from '../lib/drop';
import { extOf, formatBytes, formatTone } from '../lib/format';
import { ApiError, fetchPreview, fetchRawFile, uploadArchiveWithProgress, uploadFileWithProgress } from '../lib/api';
import { privacyCopy } from '../lib/deploy';
import type { Capabilities, FormatInfo, FormatKey, RejectedFile } from '../types';

// Three.js + 各格式 loader 约 600 KB，只有真正打开查看器页面时才加载。
const ViewerStage = lazy(() => import('../components/ViewerStage').then((m) => ({ default: m.ViewerStage })));

/** 查看器列表中的一项：既可能是本机刚选的 File，也可能是压缩包解出的暂存条目。 */
interface ViewerItem {
  key: string;
  name: string;
  size: number;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  format: FormatInfo | null;
  /** 浏览器内存中的源文件；压缩包解出的条目为 null，需要从服务端 raw / preview 接口读取。 */
  file: File | null;
  /** 服务端暂存文件 id；上传成功后才有。 */
  id?: string;
  status: 'uploading' | 'ready' | 'error';
  progress: number;
  stage: string;
  error?: string;
  hint?: string;
}

/** 上传前通过本机校验的候选文件。 */
interface Candidate {
  key: string;
  file: File;
  ext: string;
  formatKey: FormatKey;
  formatLabel: string;
  format: FormatInfo | null;
}

/** 支持格式清单里的别名：按用户熟悉的写法展示（STEP/STP、IGS）。 */
const SUMMARY_ALIAS: Partial<Record<FormatKey, string>> = {
  STEP: 'STEP / STP',
  IGES: 'IGS',
};

/** 由 /api/capabilities 生成严格的格式清单文案，不硬编码上限与格式。 */
function formatSummary(caps: Capabilities): string {
  const formats = caps.formats.map((f) => SUMMARY_ALIAS[f.key] || f.label);
  const archives = caps.archiveExts.map((e) => e.toUpperCase());
  return [...formats, ...archives].join(' / ');
}

function toPublicError(error: unknown, fallback: string): { message: string; hint: string } {
  if (error instanceof ApiError) return { message: error.message, hint: error.hint };
  return { message: error instanceof Error && error.message ? error.message : fallback, hint: '' };
}

/** 三维模型 / 二维图纸查看器：点击或拖拽上传，全部解析与渲染均在本机完成。 */
export function Viewer() {
  const { caps, notify, resetToken } = useApp();
  const [items, setItems] = useState<ViewerItem[]>([]);
  const [activeKey, setActiveKey] = useState<string | null>(null);
  const [rejected, setRejected] = useState<RejectedFile[]>([]);
  const [pendingLarge, setPendingLarge] = useState<{ candidates: Candidate[]; large: Candidate[] } | null>(null);
  const [dragActive, setDragActive] = useState(false);
  const [mode, setMode] = useState<ViewerMode>('3d');
  const [wireframe, setWireframe] = useState(false);
  const [autoRotate, setAutoRotate] = useState(true);
  const [fitSignal, setFitSignal] = useState(0);
  const [reloadToken, setReloadToken] = useState(0);
  const [source, setSource] = useState<ViewerSource | null>(null);
  const [stats, setStats] = useState<ViewerStats | null>(null);
  const [viewError, setViewError] = useState<{ message: string; hint: string } | null>(null);
  const [viewLoading, setViewLoading] = useState(false);

  const inputRef = useRef<HTMLInputElement>(null);
  const dragDepth = useRef(0);
  const keyRef = useRef(0);
  const itemsRef = useRef<ViewerItem[]>([]);
  itemsRef.current = items;
  const capsRef = useRef(caps);
  capsRef.current = caps;

  const active = useMemo(() => items.find((item) => item.key === activeKey) || null, [items, activeKey]);
  const defaultMode: ViewerMode = active?.format?.viewMode === '2d' ? '2d' : '3d';

  /** 仅更新某一项；函数式更新保证并发上传互不覆盖。 */
  const patchItem = useCallback((key: string, patch: Partial<ViewerItem>) => {
    setItems((prev) => prev.map((item) => (item.key === key ? { ...item, ...patch } : item)));
  }, []);

  /** 把服务端解包出来的文件登记为独立查看项（不自动解码，等用户点选时按需解析）。 */
  const ingestArchive = useCallback(async (file: File) => {
    try {
      const result = await uploadArchiveWithProgress(file, () => {});
      const capsNow = capsRef.current;
      const byKey = new Map((capsNow?.formats || []).map((f) => [f.key, f]));
      const fresh: ViewerItem[] = result.files.map((record) => ({
        key: `v${++keyRef.current}`,
        name: record.name,
        size: record.size,
        ext: record.ext,
        formatKey: record.formatKey,
        formatLabel: record.formatLabel,
        format: byKey.get(record.formatKey) || null,
        file: null,
        id: record.id,
        status: 'ready',
        progress: 100,
        stage: '已从压缩包解出，点击即可查看',
      }));
      setItems((prev) => [...prev, ...fresh]);
      if (fresh.length > 0 && !activeKey) setActiveKey(fresh[0].key);
      if (result.rejected.length > 0) {
        setRejected((prev) => [...prev, ...result.rejected.map((row) => ({
          key: `r${++keyRef.current}`,
          name: row.name, size: row.size, reason: row.reason,
          code: (row.code as RejectedFile['code']) || 'E_UNSUPPORTED_FORMAT',
        }))].slice(-40));
      }
      notify('success', `已从 ${file.name} 解出 ${result.files.length} 个文件`,
        result.rejected.length ? `另有 ${result.rejected.length} 个文件未加入。` : undefined);
    } catch (error) {
      const pe = toPublicError(error, '压缩包读取失败');
      const row: RejectedFile = {
        key: `r${++keyRef.current}`, name: file.name, size: file.size,
        reason: `${pe.message}${pe.hint ? `。${pe.hint}` : ''}`,
        code: 'E_ARCHIVE_CORRUPTED',
      };
      setRejected((prev) => [...prev, row].slice(-40));
      notify('error', `「${file.name}」无法导入`, pe.message);
    }
  }, [activeKey, notify]);

  /**
   * 登记候选文件并按需上传：浏览器直读格式（STL/OBJ/PLY/GLB/GLTF/3MF/DXF）只留在内存里，
   * 连本机暂存区都不写；只有需要后端 OCCT / IFC / 桥接解码的格式才流式上传。
   */
  const startUploads = useCallback(async (candidates: Candidate[]) => {
    const isBrowserLocal = (c: Candidate) =>
      c.format?.viewEngine === 'browser' || c.format?.viewEngine === 'canvas';
    const fresh: ViewerItem[] = candidates.map((c) => ({
      key: c.key, name: c.file.name, size: c.file.size, ext: c.ext,
      formatKey: c.formatKey, formatLabel: c.formatLabel, format: c.format,
      file: c.file,
      status: isBrowserLocal(c) ? 'ready' : 'uploading',
      progress: isBrowserLocal(c) ? 100 : 0,
      stage: isBrowserLocal(c) ? '浏览器本地直读' : '正在上传到本机…',
    }));
    setItems((prev) => [...fresh, ...prev]);
    if (!activeKey && fresh.length > 0) setActiveKey(fresh[0].key);

    for (const c of candidates.filter((item) => !isBrowserLocal(item))) {
      try {
        const { file: record } = await uploadFileWithProgress(c.file, (loaded, total) => {
          const pct = Math.min(99, Math.round((loaded / Math.max(total, 1)) * 100));
          patchItem(c.key, { progress: pct, stage: '正在上传到本机…' });
        });
        patchItem(c.key, { id: record.id, status: 'ready', progress: 100, stage: '已就绪' });
      } catch (error) {
        const pe = toPublicError(error, '上传失败');
        patchItem(c.key, { status: 'error', progress: 0, stage: '上传失败', error: pe.message, hint: pe.hint });
        notify('error', `「${c.file.name}」上传失败`, pe.message);
      }
    }
  }, [activeKey, notify, patchItem]);

  /**
   * 添加文件前的本机校验：扩展名、空文件、200 MB 上限、去重、批次数量。
   * 压缩包走独立通道（包内 ≤ 50 文件由服务端严格执行，条目级拒绝不影响其他文件）。
   */
  const handleFiles = useCallback(async (fileList: File[]) => {
    const current = capsRef.current;
    if (!current || fileList.length === 0) return;
    const { limits } = current;
    const existing = itemsRef.current;
    const seen = new Set(existing.map((item) => `${item.name.toLowerCase()}::${item.size}`));
    const byKey = new Map(current.formats.map((f) => [f.key, f]));
    const candidates: Candidate[] = [];
    const rejects: RejectedFile[] = [];

    for (const file of fileList) {
      const key = `v${++keyRef.current}`;
      const ext = extOf(file.name);
      const format = current.formats.find((f) => f.exts.includes(ext)) || null;
      const isArchive = current.archiveExts.includes(ext);
      const reject = (code: RejectedFile['code'], reason: string) => {
        rejects.push({ key, name: file.name || '未命名文件', size: file.size, reason, code });
      };
      if (!format && !isArchive) {
        reject('E_UNSUPPORTED_FORMAT', `不支持 .${ext || '未知'} 格式；支持 ${formatSummary(current)}`);
        continue;
      }
      if (file.size === 0) { reject('E_EMPTY_FILE', '文件内容为空，无可读数据'); continue; }
      if (file.size > limits.maxFileBytes) {
        reject('E_FILE_TOO_LARGE', `文件 ${formatBytes(file.size)}，超过单文件 ${limits.maxFileMB} MB 上限`);
        continue;
      }
      const signature = `${file.name.toLowerCase()}::${file.size}`;
      if (seen.has(signature)) { reject('E_DUPLICATE', '列表中已有同名同大小的文件'); continue; }
      if (existing.length + candidates.length >= limits.maxBatchFiles && !isArchive) {
        reject('E_TOO_MANY_FILES', `一次最多添加 ${limits.maxBatchFiles} 个文件，请分批查看`);
        continue;
      }
      seen.add(signature);
      if (isArchive) { void ingestArchive(file); continue; }
      if (!format) continue;
      candidates.push({ key, file, ext, formatKey: format.key, formatLabel: format.label, format: byKey.get(format.key) || null });
    }
    if (rejects.length > 0) {
      setRejected((prev) => [...prev, ...rejects].slice(-40));
      notify('info', `${rejects.length} 个文件未加入列表`, '已在下方说明原因，文件没有上传。');
    }
    if (candidates.length === 0) return;
    const largeBytes = limits.largeFileMB * 1024 * 1024;
    const large = candidates.filter((c) => c.file.size >= largeBytes);
    if (large.length > 0) { setPendingLarge({ candidates, large }); return; }
    void startUploads(candidates);
  }, [ingestArchive, notify, startUploads]);

  /** 选中项变化时按需加载预览数据；组件卸载 / 切换文件时用 disposed 丢弃过期结果。 */
  useEffect(() => {
    // 浏览器直读项只有内存 File、没有服务端 id；只有需要后端解码的项才必须等上传完成。
    if (!active || active.status !== 'ready' || (!active.id && !active.file)) {
      setSource(null);
      setStats(null);
      setViewError(null);
      setViewLoading(false);
      setMode(active?.format?.viewMode === '2d' ? '2d' : '3d');
      return;
    }
    let disposed = false;
    setViewLoading(true);
    setViewError(null);
    setStats(null);
    setSource(null);
    setMode(active.format?.viewMode === '2d' ? '2d' : '3d');

    (async () => {
      try {
        const engine = active.format?.viewEngine || 'browser';
        if (engine === 'browser' || engine === 'canvas') {
          // 浏览器直读格式：优先用内存里的 File；压缩包条目则通过 raw 接口取原始字节。
          const data = active.file ? await active.file.arrayBuffer() : await fetchRawFile(active.id as string);
          if (disposed) return;
          setSource({ name: active.name, formatKey: active.formatKey, sourceKind: 'raw', data });
        } else {
          const payload = await fetchPreview(active.id as string);
          if (disposed) return;
          setSource({
            name: active.name,
            formatKey: active.formatKey,
            sourceKind: payload.kind === 'dxf' ? 'dxf-preview' : 'stl-preview',
            data: payload.buffer,
            engine: payload.engine,
            hintTriangles: payload.triangles || undefined,
          });
          if (payload.kind === 'dxf') setMode('2d');
        }
      } catch (error) {
        if (disposed) return;
        setViewError(toPublicError(error, '无法生成预览'));
      } finally {
        if (!disposed) setViewLoading(false);
      }
    })();
    return () => { disposed = true; };
  }, [active?.key, active?.id, active?.status, reloadToken]); // eslint-disable-line react-hooks/exhaustive-deps

  // “彻底清除”后同步清空查看器列表与画布。
  const lastReset = useRef(resetToken);
  useEffect(() => {
    if (lastReset.current === resetToken) return;
    lastReset.current = resetToken;
    setItems([]);
    setRejected([]);
    setActiveKey(null);
    setSource(null);
  }, [resetToken]);

  const onPickFiles = (event: ChangeEvent<HTMLInputElement>) => {
    void handleFiles(Array.from(event.target.files || []));
    event.target.value = '';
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
    const entries = readDroppedEntries(Array.from(event.dataTransfer?.items || []));
    if (entries.some((entry) => entry.isDirectory)) {
      void (async () => {
        const collected: File[] = [];
        for (const entry of entries) await collectDroppedFiles(entry, collected);
        if (collected.length === 0) {
          notify('info', '文件夹里没有可读取的文件', '请确认文件夹非空并有读取权限。');
          return;
        }
        await handleFiles(collected);
      })();
      return;
    }
    void handleFiles(Array.from(event.dataTransfer?.files || []));
  };

  const removeItem = (item: ViewerItem) => {
    setItems((prev) => prev.filter((row) => row.key !== item.key));
    if (activeKey === item.key) setActiveKey(null);
  };

  if (!caps) return null;
  const { limits } = caps;
  const summary = formatSummary(caps);
  const smallCount = pendingLarge ? pendingLarge.candidates.length - pendingLarge.large.length : 0;
  const canShowStage = !!source && !viewError && !viewLoading;
  const mismatchHint = source
    ? mode === '2d' && source.sourceKind !== 'dxf-preview' && active?.format?.viewEngine !== 'canvas'
      ? '三维模型没有二维图纸视图'
      : mode === '3d' && (source.sourceKind === 'dxf-preview' || active?.format?.viewEngine === 'canvas')
        ? '二维图纸没有三维模型视图'
        : ''
    : '';

  return (
    <div className="page viewer-page">
      <section className="hero">
        <div className="hero__copy">
          <div className="eyebrow"><span className="eyebrow__dot" aria-hidden="true" /> {privacyCopy(caps?.deployMode).hero}</div>
          <h1 className="hero__title">3D 模型 / 2D 图纸，<br /><span className="hero__accent">直接查看</span>。</h1>
          <p className="hero__lede">
            {caps?.deployMode === 'server'
              ? '点击选择或拖入模型与图纸，文件只上传到你的服务器，在服务器的 CAD 内核中解析渲染，按保留期自动清理。'
              : '点击选择或拖入模型与图纸，在本机浏览器与 CAD 内核中解析渲染。无需登录，文件不会离开这台电脑。'}
            {' '}可直读的格式即时打开；专有 CAD 格式如实标注所需解码器，不伪造预览。
          </p>
          <div className="hero__chips">
            <span className="chip"><Box size={14} /> 三维模型 + 二维图纸</span>
            <span className="chip"><Ruler size={14} /> 单文件 ≤ {limits.maxFileMB} MB · 压缩包内容 ≤ {limits.maxArchiveFiles} 个</span>
            <span className="chip"><ShieldCheck size={14} /> 无云端 · 无遥测</span>
          </div>
        </div>
        <div className="hero__art" aria-hidden="true"><ViewerHeroArt /></div>
      </section>

      <div
        className={`dropzone dropzone--viewer ${dragActive ? 'is-dragging' : ''}`}
        onDragEnter={onDragEnter} onDragOver={onDragOver} onDragLeave={onDragLeave} onDrop={onDrop}
        onClick={(event) => {
          if ((event.target as HTMLElement).closest('button, a, input')) return;
          inputRef.current?.click();
        }}
        data-testid="viewer-dropzone"
      >
        <input
          ref={inputRef} type="file" multiple hidden
          accept={[...caps.allowedExts, ...caps.archiveExts].map((e) => `.${e}`).join(',')}
          onChange={onPickFiles} data-testid="viewer-file-input"
        />
        <span className="dropzone__icon" aria-hidden="true">
          <svg viewBox="0 0 72 72" width="72" height="72" fill="none">
            <path d="M14 10h28l14 14v34a6 6 0 0 1-6 6H14a6 6 0 0 1-6-6V16a6 6 0 0 1 6-6Z" className="dz-doc" />
            <path d="M42 10v10a4 4 0 0 0 4 4h10" className="dz-fold" />
            <circle cx="36" cy="41" r="14" className="dz-badge" />
            <path d="m31 41 3.5 3.5L42 37" className="dz-arrow" />
          </svg>
        </span>
        <h2 className="dropzone__title">
          {dragActive ? '松开鼠标，开始查看' : (
            <>
              <button type="button" className="dropzone__cta" onClick={() => inputRef.current?.click()}>点击此处</button>
              <span>或拖拽上传</span>
            </>
          )}
        </h2>
        <p className="dropzone__meta">文件大小：不超过 {limits.maxFileMB} MB（压缩包文件内容 ≤ {limits.maxArchiveFiles} 个）</p>
        <p className="dropzone__meta">支持的文件格式：{summary}</p>
        <p className="dropzone__meta dropzone__meta--fine">
          支持 {caps.archiveExts.map((ext) => ext.toUpperCase()).join(' / ')} 压缩包，包内文件逐个解析；一次最多 {limits.maxBatchFiles} 个文件，也支持拖入文件夹。
        </p>
        <p className="dropzone__hint">
          <InfoIcon />
          所有查看均在本机完成；浏览器直读 STL / OBJ / 3MF / PLY / GLB / GLTF / DXF，STEP / STP / IGS 由 OpenCascade 三角化，IFC 由 IfcOpenShell 精确求解几何（面片文件走轻量解析）。
        </p>
      </div>

      <div className="viewer-layout">
        <aside className="viewer-sidebar panel" aria-label="已添加的文件">
          <header className="panel__head">
            <div>
              <h2 className="panel__title">查看列表</h2>
              <p className="panel__sub">共 {items.length} 个 · 点选切换预览</p>
            </div>
            {items.length > 0 ? (
              <button type="button" className="button button--ghost button--sm" onClick={() => { setItems([]); setActiveKey(null); }}>
                <Trash2 size={14} /> 清空
              </button>
            ) : null}
          </header>
          {items.length === 0 ? (
            <p className="viewer-sidebar__empty">尚未添加文件。选择或拖入模型 / 图纸后，这里会列出每一项。</p>
          ) : (
            <ul className="viewer-file-list">
              {items.map((item) => (
                <li key={item.key} className={`viewer-file ${activeKey === item.key ? 'is-active' : ''}`}>
                  <button type="button" className="viewer-file__pick" onClick={() => setActiveKey(item.key)}>
                    <FormatBadge formatKey={item.formatKey} label={item.formatLabel} size="sm" />
                    <span className="viewer-file__body">
                      <strong title={item.name}>{item.name}</strong>
                      <span>{formatBytes(item.size)} · {item.formatLabel}</span>
                    </span>
                    {item.status === 'uploading' ? <Loader2 size={15} className="spin" /> : null}
                    {item.status === 'error' ? <AlertCircle size={15} className="viewer-file__err" /> : null}
                    {item.status === 'ready' ? <CheckCircle2 size={15} className="viewer-file__ok" /> : null}
                  </button>
                  <button type="button" className="icon-button icon-button--quiet" aria-label={`移除 ${item.name}`} onClick={() => removeItem(item)}>
                    <X size={14} />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {rejected.length > 0 ? (
            <div className="viewer-rejected">
              <h3><FileWarning size={15} /> 未加入列表 ({rejected.length})</h3>
              <ul>
                {rejected.map((row) => (
                  <li key={row.key}>
                    <strong>{row.name}</strong>
                    <span>{formatBytes(row.size)} · {row.reason}</span>
                  </li>
                ))}
              </ul>
              <button type="button" className="button button--ghost button--sm" onClick={() => setRejected([])}>清除提示</button>
            </div>
          ) : null}
        </aside>

        <section className="viewer-main panel" aria-label="预览画布">
          <header className="viewer-toolbar">
            <div className="viewer-toolbar__left">
              <div className="segmented" role="group" aria-label="视图模式">
                <button type="button" className={`segmented__item ${mode === '3d' ? 'is-active' : ''}`} onClick={() => setMode('3d')}>
                  <Box size={15} /> 3D 模型
                </button>
                <button type="button" className={`segmented__item ${mode === '2d' ? 'is-active' : ''}`} onClick={() => setMode('2d')}>
                  <Layers3 size={15} /> 2D 图纸
                </button>
              </div>
              {active ? <span className="viewer-toolbar__name" title={active.name}>{active.name}</span> : null}
            </div>
            <div className="viewer-toolbar__actions">
              {mode === '3d' ? (
                <>
                  <button type="button" className={`button button--ghost button--sm ${wireframe ? 'is-toggled' : ''}`} onClick={() => setWireframe((v) => !v)} disabled={!canShowStage}>
                    线框
                  </button>
                  <button type="button" className={`button button--ghost button--sm ${autoRotate ? 'is-toggled' : ''}`} onClick={() => setAutoRotate((v) => !v)} disabled={!canShowStage}>
                    <RotateCw size={14} /> 自动旋转
                  </button>
                </>
              ) : null}
              <button type="button" className="button button--ghost button--sm" onClick={() => setFitSignal((n) => n + 1)} disabled={!canShowStage}>
                <Maximize2 size={14} /> 适配视图
              </button>
              {active?.id ? (
                <button type="button" className="button button--ghost button--sm" onClick={() => setReloadToken((n) => n + 1)}>
                  <RefreshCw size={14} /> 重新加载
                </button>
              ) : null}
            </div>
          </header>

          <div className="viewer-body">
            {!active ? (
              <div className="viewer-empty"><Eye size={38} strokeWidth={1.4} /><strong>选择一个文件开始查看</strong><p>支持 3D 模型旋转缩放与 2D 图纸平移缩放，全程在本机渲染。</p></div>
            ) : viewLoading || active.status === 'uploading' ? (
              <div className="viewer-empty"><Loader2 size={30} className="spin" /><strong>正在准备预览…</strong><p>{active.status === 'uploading' ? `上传 ${active.progress}%` : active.format?.viewNote}</p></div>
            ) : viewError ? (
              <div className="viewer-empty viewer-empty--error" role="alert">
                <AlertTriangle size={30} />
                <strong>{viewError.message}</strong>
                {viewError.hint ? <p>{viewError.hint}</p> : null}
                {active.format?.viewNote ? <p className="viewer-empty__note">解码方式：{active.format.viewNote}</p> : null}
              </div>
            ) : mismatchHint ? (
              <div className="viewer-empty"><Focus size={30} /><strong>{mismatchHint}</strong><p>请切换到对应的视图模式。</p></div>
            ) : canShowStage && source ? (
              <Suspense fallback={<div className="viewer-empty"><Loader2 size={28} className="spin" /><strong>正在加载本地渲染引擎…</strong></div>}>
                <ViewerStage
                  source={source} mode={mode} wireframe={wireframe}
                  autoRotate={autoRotate} fitSignal={fitSignal} onStats={setStats}
                  withToolbar appVersion={caps.app?.version ?? ''}
                  fileMeta={{ size: active?.size, formatLabel: active?.formatLabel }}
                />
              </Suspense>
            ) : null}
          </div>

          {active ? (
            <footer className="viewer-footer">
              <div className="viewer-measures">
                {formatTone(active.formatKey) ? <span className="format-pill" data-tone={formatTone(active.formatKey)}>{active.formatLabel}</span> : null}
                <span className="measure-chip">{formatBytes(active.size)}</span>
                {stats?.mode === '3d' && stats.triangles ? <span className="measure-chip">{stats.triangles.toLocaleString('en-US')} 三角面</span> : null}
                {stats?.mode === '3d' && stats.vertices ? <span className="measure-chip">{stats.vertices.toLocaleString('en-US')} 顶点</span> : null}
                {stats?.dims ? (
                  <span className="measure-chip">尺寸 {stats.dims.map((d) => d.toFixed(1)).join(' × ')}</span>
                ) : null}
                {stats?.mode === '2d' ? (
                  <>
                    <span className="measure-chip">{stats.entities?.toLocaleString('en-US')} 图元</span>
                    <span className="measure-chip">{stats.layers} 图层</span>
                    <span className="measure-chip">范围 {(stats.width || 0).toFixed(1)} × {(stats.height || 0).toFixed(1)}</span>
                  </>
                ) : null}
                {source?.engine ? <span className="measure-chip">引擎 {source.engine}</span> : null}
              </div>
              <p className="viewer-footer__note">
                <ShieldCheck size={13} />
                {active.format?.viewNote || '在本机解析渲染，文件不上传云端。'}
                {stats?.skipped && Object.keys(stats.skipped).length > 0
                  ? ` · 未渲染图元：${Object.entries(stats.skipped).map(([k, v]) => `${k} ×${v}`).join('、')}`
                  : ''}
              </p>
            </footer>
          ) : null}
        </section>
      </div>

      <Modal
        open={!!pendingLarge}
        onClose={() => setPendingLarge(null)}
        size="md"
        eyebrow="大文件提醒"
        title="查看大文件需要更长时间"
        footer={pendingLarge ? (
          <>
            <button type="button" className="button button--ghost" onClick={() => {
              const small = pendingLarge.candidates.filter((c) => c.file.size < limits.largeFileMB * 1024 * 1024);
              setPendingLarge(null);
              if (small.length > 0) void startUploads(small);
            }} data-autofocus>
              {smallCount > 0 ? `仅查看较小的 ${smallCount} 个` : '取消'}
            </button>
            <button type="button" className="button button--primary" onClick={() => {
              const { candidates } = pendingLarge;
              setPendingLarge(null);
              void startUploads(candidates);
            }}>
              继续查看 {pendingLarge.large.length} 个大文件
            </button>
          </>
        ) : null}
      >
        {pendingLarge ? (
          <div className="large-body">
            <p className="large-lead"><AlertTriangle size={16} /> 以下文件达到或超过 {limits.largeFileMB} MB。几何解析与三角化会占用更多内存与时间。</p>
            <ul className="large-list">
              {pendingLarge.large.map((c) => (
                <li key={c.key}>
                  <FormatBadge formatKey={c.formatKey} label={c.formatLabel} size="sm" />
                  <div><strong>{c.file.name}</strong><span>{formatBytes(c.file.size)}</span></div>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </Modal>
    </div>
  );
}

/** 查看器首屏的轻量装饰图形（内联 SVG，无外链资源）。 */
function ViewerHeroArt() {
  return (
    <svg viewBox="0 0 240 180" fill="none" aria-hidden="true">
      <ellipse cx="120" cy="140" rx="80" ry="22" fill="#e8eef8" />
      <path d="m120 30 64 34v64l-64 34-64-34V64l64-34Z" fill="#e7efff" stroke="#9cb9f2" strokeWidth="1.5" />
      <path d="m120 30 64 34-64 34-64-34 64-34Z" fill="#d8e7ff" stroke="#9cb9f2" strokeWidth="1.5" />
      <path d="M120 98v64m0-64 64-34M120 98l-64-34" stroke="#9cb9f2" strokeWidth="1.5" />
      <circle cx="120" cy="30" r="4" fill="#2f66d8" />
      <circle cx="184" cy="64" r="4" fill="#2f66d8" />
      <circle cx="56" cy="64" r="4" fill="#2f66d8" />
      <circle cx="120" cy="98" r="4" fill="#2f66d8" />
      <rect x="16" y="108" width="70" height="48" rx="8" fill="#ffffff" stroke="#d6e0ef" strokeWidth="1.5" />
      <path d="M28 122h30M28 132h46M28 142h36M28 150h22" stroke="#b7c7e0" strokeWidth="2.5" strokeLinecap="round" />
      <circle cx="74" cy="118" r="5" fill="#dff0e9" stroke="#6eb79c" strokeWidth="1.5" />
    </svg>
  );
}

/** 小心图标的局部封装，避免为了一个图标额外引入依赖。 */
function InfoIcon() {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="10" /><path d="M12 16v-4M12 8h.01" />
    </svg>
  );
}

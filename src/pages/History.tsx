import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  AlertCircle,
  Archive,
  CheckCircle2,
  Clock3,
  Download,
  FolderOpen,
  Info,
  RefreshCw,
  Search,
  ShieldAlert,
  X,
} from 'lucide-react';
import { useApp } from '../state/AppContext';
import { FormatBadge } from '../components/FormatBadge';
import { revealOutput } from '../lib/api';
import { formatBytes, formatDateTime, formatDuration, formatFullDateTime, triggerDownload } from '../lib/format';
import type { Job } from '../types';

type FilterKey = 'all' | 'done' | 'active' | 'error' | 'cancelled';

const FILTERS: { key: FilterKey; label: string }[] = [
  { key: 'all', label: '全部' },
  { key: 'done', label: '已完成' },
  { key: 'active', label: '进行中' },
  { key: 'error', label: '失败' },
  { key: 'cancelled', label: '已取消' },
];

function matchesFilter(job: Job, filter: FilterKey): boolean {
  if (filter === 'all') return true;
  if (filter === 'done') return job.status === 'done';
  if (filter === 'error') return job.status === 'error';
  if (filter === 'cancelled') return job.status === 'cancelled';
  return job.status === 'queued' || job.status === 'converting';
}

/** 任务工作记录：所有任务都从本机 history.json 读取，可按状态筛选、按名称搜索、重新下载输出。 */
export function HistoryPage() {
  const { jobs, refreshJobs, caps, notify } = useApp();
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<FilterKey>('all');
  const [busy, setBusy] = useState(false);

  const retentionHours = caps?.limits.retentionHours ?? 24;

  const stats = useMemo(() => {
    const done = jobs.filter((job) => job.status === 'done').length;
    const failed = jobs.filter((job) => job.status === 'error').length;
    const active = jobs.filter((job) => job.status === 'queued' || job.status === 'converting').length;
    return { total: jobs.length, done, failed, active };
  }, [jobs]);

  const visible = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return jobs
      .filter((job) => matchesFilter(job, filter))
      .filter((job) => !keyword || job.name.toLowerCase().includes(keyword) || job.formatLabel.toLowerCase().includes(keyword))
      .slice()
      .sort((a, b) => b.createdAt - a.createdAt);
  }, [jobs, filter, query]);

  const handleRefresh = async () => {
    setBusy(true);
    await refreshJobs();
    setBusy(false);
  };

  const handleDownload = (job: Job) => {
    if (!job.downloadUrl) {
      notify('info', '暂时无法下载', job.outputExpired ? '下载链接已过期，请重新提交转换任务。' : '输出文件尚未生成。');
      return;
    }
    triggerDownload(job.downloadUrl);
  };

  const handleReveal = async (job: Job) => {
    try {
      const result = await revealOutput(job.id);
      notify('success', '已打开输出所在位置', result.directory);
    } catch (error) {
      notify('error', '无法打开输出位置', error instanceof Error ? error.message : '请直接下载输出文件');
    }
  };

  return (
    <div className="page history">
      <header className="page-head">
        <div>
          <div className="eyebrow">任务工作记录</div>
          <h1 className="page-title">每一次转换，都留有可追溯的记录。</h1>
          <p className="page-lede">
            记录只保存在这台电脑上。输出文件保留 {retentionHours} 小时，到期自动清理；你也可以随时在「隐私与安全」中一键彻底清除。
          </p>
        </div>
        <button type="button" className="button button--ghost" onClick={() => void handleRefresh()} disabled={busy}>
          {busy ? <span className="spinner spinner--sm" /> : <RefreshCw size={15} />} 刷新
        </button>
      </header>

      <section className="stat-grid" aria-label="记录概览">
        <div className="stat-card">
          <span className="stat-card__label"><Archive size={15} /> 全部记录</span>
          <strong className="stat-card__value">{stats.total}</strong>
          <span className="stat-card__hint">最近 200 条任务</span>
        </div>
        <div className="stat-card stat-card--ok">
          <span className="stat-card__label"><CheckCircle2 size={15} /> 已完成</span>
          <strong className="stat-card__value">{stats.done}</strong>
          <span className="stat-card__hint">可下载或已在保留期内</span>
        </div>
        <div className="stat-card">
          <span className="stat-card__label"><Clock3 size={15} /> 进行中</span>
          <strong className="stat-card__value">{stats.active}</strong>
          <span className="stat-card__hint">排队与转换中的任务</span>
        </div>
        <div className="stat-card stat-card--danger">
          <span className="stat-card__label"><ShieldAlert size={15} /> 失败</span>
          <strong className="stat-card__value">{stats.failed}</strong>
          <span className="stat-card__hint">失败不会影响其他文件</span>
        </div>
      </section>

      <section className="panel history-panel" aria-label="任务列表">
        <header className="panel__head panel__head--tools">
          <div>
            <h2 className="panel__title">任务列表</h2>
            <p className="panel__sub">共 {jobs.length} 条记录，当前显示 {visible.length} 条</p>
          </div>
          <div className="toolbar">
            <label className="search-field">
              <Search size={15} />
              <input
                type="search"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="按文件名或格式搜索"
                aria-label="按文件名或格式搜索"
              />
              {query ? (
                <button type="button" className="search-field__clear" aria-label="清空搜索" onClick={() => setQuery('')}>
                  <X size={14} />
                </button>
              ) : null}
            </label>
            <div className="segmented" role="tablist" aria-label="按状态筛选">
              {FILTERS.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  role="tab"
                  aria-selected={filter === item.key}
                  className={`segmented__item ${filter === item.key ? 'is-active' : ''}`}
                  onClick={() => setFilter(item.key)}
                >
                  {item.label}
                </button>
              ))}
            </div>
          </div>
        </header>

        {jobs.length === 0 ? (
          <div className="empty-state">
            <span className="empty-state__icon"><Archive size={26} strokeWidth={1.7} /></span>
            <h3>还没有任务工作记录</h3>
            <p>回到模型格式转换添加模型，转换完成后记录会自动出现在这里。</p>
            <Link to="/" className="button button--primary"><FolderOpen size={16} /> 前往模型格式转换</Link>
          </div>
        ) : visible.length === 0 ? (
          <div className="empty-state empty-state--compact">
            <span className="empty-state__icon"><Search size={22} strokeWidth={1.7} /></span>
            <h3>没有符合条件的记录</h3>
            <p>试试更换筛选条件，或清空搜索关键词。</p>
            <button
              type="button"
              className="button button--ghost"
              onClick={() => { setQuery(''); setFilter('all'); }}
            >
              重置筛选
            </button>
          </div>
        ) : (
          <ul className="history-list" data-testid="history-list">
            {visible.map((job) => {
              const done = job.status === 'done';
              const failed = job.status === 'error';
              const active = job.status === 'queued' || job.status === 'converting';
              const pct = job.progress === null || job.progress === undefined
                ? null
                : Math.max(0, Math.min(100, Math.round(job.progress)));
              const result = job.result;
              // 任务实际输出的格式：同一列表里可能混有 STP、IGES、STL 等多种输出，文案与按钮都按实际格式显示。
              const outputExt = (job.outputExt || 'stp').toUpperCase();

              return (
                <li key={job.id} className={`history-row history-row--${job.status}`} data-testid="history-row">
                  <FormatBadge formatKey={job.formatKey} label={job.formatLabel} size="md" />
                  <div className="history-row__main">
                    <div className="history-row__top">
                      <span className="history-row__name" title={job.name}>{job.name}</span>
                      <span className="history-row__time" title={formatFullDateTime(job.createdAt)}>{formatDateTime(job.createdAt)}</span>
                    </div>
                    <div className="history-row__meta">
                      {job.formatLabel} · {formatBytes(job.size)} → {job.downloadName}
                    </div>

                    {active ? (
                      <div className="history-row__progress">
                        <div className={`progress ${pct === null ? 'progress--indeterminate' : ''}`} role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct ?? undefined}>
                          <span className="progress__fill" style={pct === null ? undefined : { width: `${Math.max(4, pct)}%` }} />
                        </div>
                        <span className="history-row__stage">{job.stage}{pct !== null && job.status === 'converting' ? ` · ${pct}%` : ''}</span>
                      </div>
                    ) : null}

                    {done ? (
                      <div className="history-row__result">
                        <span className={`value-pill ${result?.representation === 'solid' ? 'value-pill--solid' : 'value-pill--surface'}`}>
                          {result?.representation === 'solid' ? '封闭实体' : result?.representation === 'surface' ? '曲面壳体' : `${outputExt} 输出`}
                        </span>
                        {result?.faces ? <span className="history-row__fact">{outputExt} {result.faces.toLocaleString('en-US')} 面</span> : null}
                        {result?.triangles ? <span className="history-row__fact">{result.triangles.toLocaleString('en-US')} 三角面</span> : null}
                        {result?.bytes ? <span className="history-row__fact">输出 {formatBytes(result.bytes)}</span> : null}
                        {job.durationMs ? <span className="history-row__fact">用时 {formatDuration(job.durationMs)}</span> : null}
                        {result?.warnings?.length ? (
                          <span className="history-row__fact history-row__fact--warn" title={result.warnings.join('；')}>
                            <Info size={13} /> {result.warnings.length} 条质量提示
                          </span>
                        ) : null}
                        {job.outputExpired ? <span className="history-row__fact history-row__fact--muted">输出已过期清理</span> : null}
                      </div>
                    ) : null}

                    {failed ? (
                      <div className="history-row__error">
                        <AlertCircle size={14} />
                        <div>
                          <strong>{job.error?.message || '转换失败'}</strong>
                          {job.error?.hint ? <span>{job.error.hint}</span> : null}
                        </div>
                      </div>
                    ) : null}
                  </div>

                  <div className="history-row__actions">
                    {done && job.outputAvailable && job.downloadUrl ? (
                      <>
                        <button type="button" className="button button--ghost button--sm" onClick={() => void handleReveal(job)} title="在系统文件管理器中定位输出文件">
                          <FolderOpen size={15} /> 输出位置
                        </button>
                        <button type="button" className="button button--primary button--sm" onClick={() => handleDownload(job)}>
                          <Download size={15} /> 下载 {outputExt}
                        </button>
                      </>
                    ) : null}
                    {active ? <span className="status-pill status-pill--progress"><span className="status-pill__dot" />{job.status === 'queued' ? '排队中' : '转换中'}</span> : null}
                    {failed ? <span className="status-pill status-pill--error">失败</span> : null}
                    {job.status === 'cancelled' ? <span className="status-pill status-pill--neutral">已取消</span> : null}
                    {done && !job.outputAvailable ? <span className="status-pill status-pill--neutral">已清理</span> : null}
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </div>
  );
}

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import type { Capabilities, Job, Posture, QueueState, ToastMessage, ToastTone } from '../types';
import { clearAllData, getCapabilities, getJobs, getPosture } from '../lib/api';
import { authUrl, isAuthError } from '../lib/deploy';

interface AppContextValue {
  caps: Capabilities | null;
  capsError: string | null;
  /** 服务器模式下未登录（或令牌错误）时为 true，App 据此渲染登录门而不是错误页。 */
  authNeeded: boolean;
  jobs: Job[];
  queue: QueueState;
  connected: boolean;
  posture: Posture | null;
  postureLoading: boolean;
  /** 每次“彻底清除”后自增，模型格式转换页据此清空本地列表。 */
  resetToken: number;
  refreshJobs: () => Promise<void>;
  refreshPosture: () => Promise<void>;
  clearAll: () => Promise<boolean>;
  notify: (tone: ToastTone, title: string, description?: string) => void;
  toasts: ToastMessage[];
  dismissToast: (id: string) => void;
}

const AppContext = createContext<AppContextValue | null>(null);

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error('useApp 必须在 AppProvider 内使用');
  return ctx;
}

export function AppProvider({ children }: { children: ReactNode }) {
  const [caps, setCaps] = useState<Capabilities | null>(null);
  const [capsError, setCapsError] = useState<string | null>(null);
  const [authNeeded, setAuthNeeded] = useState(false);
  const [jobs, setJobs] = useState<Job[]>([]);
  const [queue, setQueue] = useState<QueueState>({ activeId: null, queued: 0, converting: 0 });
  const [connected, setConnected] = useState(false);
  const [posture, setPosture] = useState<Posture | null>(null);
  const [postureLoading, setPostureLoading] = useState(true);
  const [resetToken, setResetToken] = useState(0);
  const [toasts, setToasts] = useState<ToastMessage[]>([]);
  const postureTimer = useRef<number | null>(null);

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((toast) => toast.id !== id));
  }, []);

  const notify = useCallback((tone: ToastTone, title: string, description?: string) => {
    const id = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    setToasts((prev) => [...prev.slice(-3), { id, tone, title, description }]);
    window.setTimeout(() => {
      setToasts((prev) => prev.filter((toast) => toast.id !== id));
    }, 5200);
  }, []);

  const refreshPosture = useCallback(async () => {
    try {
      const data = await getPosture();
      setPosture(data.posture);
    } catch {
      /* 姿态读取失败不打断主流程，保留上一次数据 */
    } finally {
      setPostureLoading(false);
    }
  }, []);

  const schedulePostureRefresh = useCallback(() => {
    if (postureTimer.current) window.clearTimeout(postureTimer.current);
    postureTimer.current = window.setTimeout(() => { void refreshPosture(); }, 350);
  }, [refreshPosture]);

  const refreshJobs = useCallback(async () => {
    try {
      const data = await getJobs();
      setJobs(data.jobs);
      setQueue(data.queue);
    } catch {
      /* 保留现有列表 */
    }
  }, []);

  /**
   * 首次加载：能力、历史记录、隐私姿态并行获取。
   * capabilities 必须先到——Workbench 在 caps 为 null 时直接 return null（不渲染），
   * 因为所有格式 / 限额 / 单位选项都来自它。jobs 与 posture 不阻塞首屏，并行取即可。
   * cancelled 标记防止组件已卸载后还 setState（React 18 虽然不再警告，但这是正确的习惯）。
   */
  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const capabilities = await getCapabilities();
        if (!cancelled) setCaps(capabilities);
      } catch (error: any) {
        if (cancelled) return;
        // 服务器模式下 401 表示未登录或令牌错误：交给登录门处理，而不是「无法连接本机服务」错误页。
        if (isAuthError(error?.status ?? 0, error?.code ?? '')) {
          setAuthNeeded(true);
          setCapsError(error?.code === 'E_AUTH_INVALID' ? '访问令牌不正确，请重新输入。' : null);
        } else {
          setCapsError(error?.message || '无法读取应用能力信息');
        }
      }
      await Promise.all([refreshJobs(), refreshPosture()]);
    })();
    return () => { cancelled = true; };
  }, [refreshJobs, refreshPosture]);

  /**
   * 事件流：本机服务推送任务进度、队列变化与清除事件。
   *
   * 这是页面与后端之间的唯一实时通道。EventSource 断线后浏览器会按服务端给的 retry: 2000 自动重连，
   * 不需要手写重连逻辑；重连成功后 onopen / hello 事件会把 connected 置回 true。
   *
   * 四种事件类型（与 server/app.go handleEvents 的注释对应）：
   *   hello  连接建立时服务端主动推的第一条，带队列快照，让页面立刻有正确的队列状态
   *   queue  队列快照变化（排队数 / 转换中数 / 活跃任务 id）
   *   job    单个任务的状态更新——按 id 合并进本地列表；新任务插到最前面
   *   reset  服务端执行了「彻底清除」，本地列表与队列状态全部清空，并自增 resetToken 让模型格式转换页跟着清
   *
   * jobs 最多保留 200 条，与服务端 MaxHistory 一致：SSE 只推增量，不推全量，所以这里不需要裁剪策略，
   * slice 只是一个防御上限。
   * 任务结束时顺带节流刷新一次隐私姿态（本地数据统计会变），350ms 合并多个任务同时结束的情况。
   */
  useEffect(() => {
    let source: EventSource | null = null;
    try {
      // 服务器模式下 EventSource 无法自定义请求头，令牌走 ?token= 查询参数（服务端已支持）。
      source = new EventSource(authUrl('/api/events'));
    } catch {
      setConnected(false);
      return undefined;
    }
    source.onopen = () => setConnected(true);
    source.onerror = () => setConnected(false);
    source.onmessage = (event) => {
      let data: any;
      try { data = JSON.parse(event.data); } catch { return; }
      if (!data || typeof data.type !== 'string') return;
      if (data.type === 'hello') {
        setConnected(true);
        if (data.queue) setQueue(data.queue);
      } else if (data.type === 'queue') {
        setQueue({ activeId: data.activeId ?? null, queued: data.queued ?? 0, converting: data.converting ?? 0 });
      } else if (data.type === 'job' && data.job) {
        const incoming: Job = data.job;
        setJobs((prev) => {
          const index = prev.findIndex((job) => job.id === incoming.id);
          if (index === -1) return [incoming, ...prev].slice(0, 200);
          const next = [...prev];
          next[index] = incoming;
          return next;
        });
        if (incoming.status === 'done' || incoming.status === 'error') schedulePostureRefresh();
      } else if (data.type === 'reset') {
        setJobs([]);
        setQueue({ activeId: null, queued: 0, converting: 0 });
        setResetToken((token) => token + 1);
        schedulePostureRefresh();
      }
    };
    return () => {
      source?.close();
      if (postureTimer.current) window.clearTimeout(postureTimer.current);
    };
  }, [schedulePostureRefresh]);

  const clearAll = useCallback(async () => {
    try {
      const result = await clearAllData();
      setJobs([]);
      setQueue({ activeId: null, queued: 0, converting: 0 });
      setResetToken((token) => token + 1);
      await refreshPosture();
      notify('success', '本机数据已全部清除', result.message);
      return true;
    } catch (error: any) {
      notify('error', '清除失败', error?.message || '请稍后重试');
      return false;
    }
  }, [notify, refreshPosture]);

  const value = useMemo<AppContextValue>(() => ({
    caps,
    capsError,
    authNeeded,
    jobs,
    queue,
    connected,
    posture,
    postureLoading,
    resetToken,
    refreshJobs,
    refreshPosture,
    clearAll,
    notify,
    toasts,
    dismissToast,
  }), [caps, capsError, authNeeded, jobs, queue, connected, posture, postureLoading, resetToken, refreshJobs, refreshPosture, clearAll, notify, toasts, dismissToast]);

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}

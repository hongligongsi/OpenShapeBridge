import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import type { Capabilities, Job, Posture, QueueState, ToastMessage, ToastTone } from '../types';
import { clearAllData, getCapabilities, getJobs, getPosture } from '../lib/api';

interface AppContextValue {
  caps: Capabilities | null;
  capsError: string | null;
  jobs: Job[];
  queue: QueueState;
  connected: boolean;
  posture: Posture | null;
  postureLoading: boolean;
  /** 每次“彻底清除”后自增，工作台据此清空本地列表。 */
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

  // 首次加载：能力、历史记录、隐私姿态并行获取。
  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const capabilities = await getCapabilities();
        if (!cancelled) setCaps(capabilities);
      } catch (error: any) {
        if (!cancelled) setCapsError(error?.message || '无法读取应用能力信息');
      }
      await Promise.all([refreshJobs(), refreshPosture()]);
    })();
    return () => { cancelled = true; };
  }, [refreshJobs, refreshPosture]);

  // 事件流：本机服务推送任务进度、队列变化与清除事件。
  useEffect(() => {
    let source: EventSource | null = null;
    try {
      source = new EventSource('/api/events');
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
  }), [caps, capsError, jobs, queue, connected, posture, postureLoading, resetToken, refreshJobs, refreshPosture, clearAll, notify, toasts, dismissToast]);

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}

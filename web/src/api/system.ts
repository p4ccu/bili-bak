export const getSystemInfo = () => {
    return fetch('/api/system/info').then((res) => res.json());
};

// 获取系统日志
export const getSystemLogs = (type: string = 'laravel') => {
  return fetch(`/api/system/logs?type=${type}`).then((res) => res.json());
}

// 清空系统日志
export const clearSystemLogs = (type: string = 'laravel') => {
  return fetch(`/api/system/logs/clear`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Accept': 'application/json'
    },
    body: JSON.stringify({ type })
  }).then((res) => res.json());
}

// 获取队列积压统计
export const getQueueStats = (queue: string = 'default') => {
  return fetch(`/api/system/queue-stats?queue=${queue}`).then((res) => res.json());
}

export const getMediaUsage = () => {
    return fetch('/api/system/media-usage').then((res) => res.json());
};

export type ScheduledTaskStatus =
    | 'idle'
    | 'running'
    | 'success'
    | 'failed'
    | 'skipped_disabled'
    | 'skipped_gate'
    | 'skipped_gate_error'
    | 'skipped_overlap'
    | 'skipped_no_handler'
    | 'disabled'

export interface ScheduledTaskProgressItem {
    key: string
    name: string
    description: string
    enabled: boolean
    frequency: string
    time: string
    cron: string
    without_overlapping: boolean
    gate_setting: string
    current_status: ScheduledTaskStatus
    running: boolean
    started_at: string | null
    elapsed_ms: number | null
    next_run: string | null
    next_run_in_seconds: number | null
    last_status: ScheduledTaskStatus
    last_message: string
    last_run_at: string | null
    last_finished_at: string | null
    last_duration_ms: number
    run_count: number
    success_count: number
    failure_count: number
}

export interface ScheduledTasksProgressResponse {
    now: string
    timezone: string
    scheduler_available: boolean
    summary: {
        total: number
        enabled: number
        running: number
        failed_last: number
    }
    tasks: ScheduledTaskProgressItem[]
}

/** 定时任务运行态进度：当前状态、最近结果、周期与下次执行时间 */
export const getScheduledTasksProgress = async (): Promise<ScheduledTasksProgressResponse> => {
    const res = await fetch('/api/system/scheduled-tasks/progress', { headers: { Accept: 'application/json' } });
    if (!res.ok) {
        throw new Error(`HTTP ${res.status}`);
    }
    return res.json();
};

export interface RunScheduledTaskResult {
    success: boolean;
    key?: string;
    running?: boolean;
    message?: string;
}

/** 手动单次触发指定定时任务（忽略定时启用开关且不修改配置；运行中返回 409） */
export const runScheduledTask = async (key: string): Promise<RunScheduledTaskResult> => {
    const res = await fetch(`/api/system/scheduled-tasks/${encodeURIComponent(key)}/run`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({}),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
        const err: any = new Error(data?.message ?? `HTTP ${res.status}`);
        err.status = res.status;
        err.data = data;
        throw err;
    }
    return data;
};

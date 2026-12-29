<template>
    <div class="mx-auto w-full max-w-[1440px] px-4 py-6 md:px-8 md:py-8">
        <header class="flex flex-col gap-4 md:flex-row md:items-end md:justify-between">
            <div class="flex items-start gap-3">
                <PageBackButton fallback="/progress" />
                <div>
                    <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-zinc-100 sm:text-2xl">
                        {{ t('scheduledProgress.title') }}
                    </h1>
                    <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">{{ t('scheduledProgress.subtitle') }}</p>
                    <p v-if="data.now" class="mt-1 text-xs tabular-nums text-gray-400 dark:text-zinc-500">
                        {{ data.now }} · {{ data.timezone }}
                    </p>
                </div>
            </div>
            <div class="flex items-center gap-2">
                <span v-if="autoRefresh" class="mr-1 inline-flex items-center gap-1.5 text-xs text-gray-500 dark:text-zinc-400">
                    <span class="h-1.5 w-1.5 rounded-full bg-blue-500"></span>{{ t('scheduledProgress.autoRefresh') }}
                </span>
                <button type="button" @click="load(true)" :disabled="loading"
                    class="inline-flex h-9 items-center gap-1.5 rounded-lg border border-gray-200 px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                    <svg class="h-4 w-4" :class="{ 'animate-spin': loading }" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M20 11a8 8 0 10-2.3 5.7M20 5v6h-6"></path>
                    </svg>
                    {{ loading ? t('scheduledProgress.refreshing') : t('scheduledProgress.refresh') }}
                </button>
            </div>
        </header>

        <div v-if="error" class="mt-4 rounded-lg border border-red-200/70 bg-red-50 px-3 py-2 text-xs text-red-600 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300">
            {{ error }}
        </div>
        <div v-if="!data.scheduler_available && !loading" class="mt-4 rounded-lg border border-amber-200/70 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
            {{ t('scheduledProgress.schedulerUnavailable') }}
        </div>

        <div class="mt-5 flex flex-col gap-3 border-b border-gray-200 pb-3 text-sm dark:border-white/[0.07] sm:flex-row sm:items-center sm:justify-between">
            <div class="flex flex-wrap items-center gap-x-5 gap-y-2">
                <span class="text-gray-500 dark:text-zinc-400">
                    {{ t('scheduledProgress.summaryTotal') }}
                    <strong class="ml-1 font-medium tabular-nums text-gray-900 dark:text-zinc-100">{{ data.summary.total }}</strong>
                </span>
                <span class="text-gray-500 dark:text-zinc-400">
                    {{ t('scheduledProgress.summaryEnabled') }}
                    <strong class="ml-1 font-medium tabular-nums text-gray-900 dark:text-zinc-100">{{ data.summary.enabled }}</strong>
                </span>
                <span class="text-gray-500 dark:text-zinc-400">
                    {{ t('scheduledProgress.summaryRunning') }}
                    <strong class="ml-1 font-medium tabular-nums" :class="data.summary.running > 0 ? 'text-blue-600 dark:text-blue-400' : 'text-gray-900 dark:text-zinc-100'">{{ data.summary.running }}</strong>
                </span>
                <span class="text-gray-500 dark:text-zinc-400">
                    {{ t('scheduledProgress.summaryFailed') }}
                    <strong class="ml-1 font-medium tabular-nums" :class="data.summary.failed_last > 0 ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-zinc-100'">{{ data.summary.failed_last }}</strong>
                </span>
            </div>
            <div class="inline-flex shrink-0 items-center gap-1 self-start rounded-full border border-gray-200 bg-white p-0.5 sm:self-auto dark:border-white/[0.12] dark:bg-zinc-800/75"
                role="group" :aria-label="t('scheduledProgress.sortBy')">
                <button type="button" @click="sortMode = 'nextRun'"
                    class="inline-flex h-7 items-center rounded-full px-3 text-xs font-medium transition-colors"
                    :class="sortMode === 'nextRun'
                        ? 'bg-gray-900 text-white dark:bg-zinc-700/70 dark:text-zinc-100'
                        : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-zinc-100'">
                    {{ t('scheduledProgress.sortNextRun') }}
                </button>
                <button type="button" @click="sortMode = 'frequency'"
                    class="inline-flex h-7 items-center rounded-full px-3 text-xs font-medium transition-colors"
                    :class="sortMode === 'frequency'
                        ? 'bg-gray-900 text-white dark:bg-zinc-700/70 dark:text-zinc-100'
                        : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-zinc-100'">
                    {{ t('scheduledProgress.sortFrequency') }}
                </button>
            </div>
        </div>

        <div v-if="loading && tasks.length === 0" class="flex justify-center py-20">
            <span class="h-6 w-6 animate-spin rounded-full border-2 border-gray-300 border-t-blue-600 dark:border-white/[0.12] dark:border-t-sky-400"></span>
        </div>
        <div v-else-if="tasks.length === 0" class="flex flex-col items-center justify-center py-24 text-gray-400 dark:text-zinc-400">
            <p class="text-sm">{{ t('scheduledProgress.noNextRun') }}</p>
        </div>
        <div v-else class="divide-y divide-gray-100 dark:divide-white/[0.07] dark:rounded-xl dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:px-4 dark:shadow-lg dark:shadow-black/30">
            <article v-for="task in sortedTasks" :key="task.key" class="py-4">
                <div class="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                    <div class="min-w-0 flex-1">
                        <div class="flex flex-wrap items-center gap-2">
                            <h2 class="text-sm font-medium text-gray-900 dark:text-zinc-100">{{ taskDisplayName(task) }}</h2>
                            <span class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">{{ task.key }}</span>
                            <span v-if="task.running"
                                class="inline-flex items-center gap-1 rounded-md bg-blue-50 px-2 py-0.5 text-[11px] font-medium text-blue-700 dark:bg-blue-500/10 dark:text-blue-300">
                                <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-current"></span>{{ t('scheduledProgress.statusRunning') }}
                            </span>
                            <span v-else-if="!task.enabled"
                                class="rounded-md bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-500 dark:bg-zinc-800 dark:text-zinc-400">
                                {{ t('scheduledProgress.statusDisabled') }}
                            </span>
                            <span v-else class="rounded-md px-2 py-0.5 text-[11px] font-medium" :class="statusClass(task.last_status)">
                                {{ statusLabel(task.last_status) }}
                            </span>
                        </div>
                        <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-zinc-400">{{ taskDisplayDescription(task) }}</p>
                        <div class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-zinc-400">
                            <span>
                                <span class="text-gray-400 dark:text-zinc-500">{{ t('scheduledProgress.frequency') }}</span>
                                <span class="ml-1.5 text-gray-700 dark:text-zinc-300">{{ frequencyLabel(task) }}</span>
                                <span class="mx-1 text-gray-300 dark:text-zinc-500">·</span>
                                <span class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">{{ task.cron }}</span>
                            </span>
                            <span>
                                <span class="text-gray-400 dark:text-zinc-500">{{ t('scheduledProgress.nextRun') }}</span>
                                <span class="ml-1.5 tabular-nums text-gray-700 dark:text-zinc-300">{{ nextRunLabel(task) }}</span>
                            </span>
                            <span>
                                <span class="text-gray-400 dark:text-zinc-500">{{ t('scheduledProgress.lastRun') }}</span>
                                <span class="ml-1.5 tabular-nums text-gray-700 dark:text-zinc-300">{{ lastRunLabel(task) }}</span>
                            </span>
                        </div>
                    </div>

                    <div class="w-full lg:w-[360px] lg:flex-shrink-0">
                        <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-zinc-400">
                            <span>{{ t('scheduledProgress.currentProgress') }}</span>
                            <span v-if="task.running" class="tabular-nums">{{ t('scheduledProgress.elapsed', { time: formatMs(task.elapsed_ms ?? 0) }) }}</span>
                            <span v-else-if="!task.enabled">{{ t('scheduledProgress.statusDisabled') }}</span>
                            <span v-else class="tabular-nums">
                                {{ statusLabel(task.last_status) }}<span v-if="task.last_finished_at"> · {{ formatDateTime(task.last_finished_at) }}</span>
                            </span>
                        </div>
                        <div class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-gray-100 dark:border dark:border-white/[0.08] dark:bg-zinc-950/80">
                            <div v-if="task.running" class="animate-progress h-full rounded-full bg-blue-500"></div>
                            <div v-else class="h-full rounded-full transition-all" :class="barClass(task)" :style="{ width: barWidth(task) }"></div>
                        </div>
                        <div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-gray-400 dark:text-zinc-500">
                            <span>{{ t('scheduledProgress.attempts', { run: task.run_count, success: task.success_count, fail: task.failure_count }) }}</span>
                            <span v-if="task.last_run_at">{{ t('scheduledProgress.duration', { time: formatMs(task.last_duration_ms) }) }}</span>
                        </div>
                        <div v-if="task.last_message"
                            class="mt-1.5 line-clamp-2 rounded-md bg-red-50 px-2 py-1 text-[11px] leading-relaxed text-red-600 dark:bg-red-500/10 dark:text-red-300"
                            :title="task.last_message">
                            {{ task.last_message }}
                        </div>
                    </div>
                </div>
            </article>
        </div>
    </div>
</template>

<script lang="ts" setup>
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import PageBackButton from '@/components/PageBackButton.vue';
import { getScheduledTasksProgress, type ScheduledTaskProgressItem, type ScheduledTaskStatus, type ScheduledTasksProgressResponse } from '@/api/system';

const { t, te } = useI18n();

/** 定时任务名称/描述：优先前端按任务 key 映射，未命中时回落后端原值 */
function taskDisplayName(task: ScheduledTaskProgressItem): string {
    const key = `settings.scheduled.tasks.${task.key}.name`;
    return te(key) ? t(key) : (task.name ?? task.key ?? '');
}
function taskDisplayDescription(task: ScheduledTaskProgressItem): string {
    const key = `settings.scheduled.tasks.${task.key}.description`;
    return te(key) ? t(key) : (task.description ?? '');
}
const loading = ref(true);
const error = ref('');
const data = ref<ScheduledTasksProgressResponse>({
    now: '',
    timezone: '',
    scheduler_available: false,
    summary: { total: 0, enabled: 0, running: 0, failed_last: 0 },
    tasks: [],
});

const tasks = computed(() => data.value.tasks ?? []);
const autoRefresh = computed(() => true);
type TaskSortMode = 'nextRun' | 'frequency';
const sortMode = ref<TaskSortMode>('nextRun');
const frequencyOrder: Record<string, number> = {
    everyMinute: 0,
    everyFiveMinutes: 1,
    everyTenMinutes: 2,
    everyThirtyMinutes: 3,
    hourly: 4,
    daily: 5,
    weekly: 6,
};
function nextRunEpochMs(task: ScheduledTaskProgressItem): number {
    if (task.next_run) {
        const parsed = Date.parse(task.next_run.replace(' ', 'T'));
        if (!Number.isNaN(parsed)) return parsed;
    }
    if (task.next_run_in_seconds != null) {
        return Date.now() + task.next_run_in_seconds * 1000;
    }
    return Number.MAX_SAFE_INTEGER;
}
const sortedTasks = computed(() => {
    const list = [...tasks.value];
    if (sortMode.value === 'frequency') {
        return list.sort((a, b) => {
            const rankDiff = (frequencyOrder[a.frequency] ?? 99) - (frequencyOrder[b.frequency] ?? 99);
            if (rankDiff !== 0) return rankDiff;
            const timeDiff = nextRunEpochMs(a) - nextRunEpochMs(b);
            if (timeDiff !== 0) return timeDiff;
            return a.key.localeCompare(b.key);
        });
    }
    return list.sort((a, b) => {
        const timeDiff = nextRunEpochMs(a) - nextRunEpochMs(b);
        if (timeDiff !== 0) return timeDiff;
        const rankDiff = (frequencyOrder[a.frequency] ?? 99) - (frequencyOrder[b.frequency] ?? 99);
        if (rankDiff !== 0) return rankDiff;
        return a.key.localeCompare(b.key);
    });
});

const load = async (manual = false) => {
    if (manual) loading.value = true;
    try {
        data.value = await getScheduledTasksProgress();
        error.value = '';
    } catch (e) {
        if (manual || tasks.value.length === 0) {
            error.value = e instanceof Error ? e.message : t('scheduledProgress.loadFailed');
        }
    } finally {
        loading.value = false;
    }
};

function formatDateTime(value: string | null): string {
    if (!value) return '-';
    const d = new Date(value.replace(' ', 'T'));
    if (Number.isNaN(d.getTime())) return value;
    const now = new Date();
    const pad = (n: number) => String(n).padStart(2, '0');
    const sameDay = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
    const day = sameDay ? '' : `${pad(d.getMonth() + 1)}-${pad(d.getDate())} `;
    return `${day}${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function formatMs(ms: number): string {
    if (!ms || ms < 0) return '0 ms';
    if (ms < 1000) return `${Math.round(ms)} ms`;
    if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`;
    const m = Math.floor(ms / 60_000);
    const s = Math.round((ms % 60_000) / 1000);
    return `${m}m ${s}s`;
}

function relativeTime(seconds: number | null): string {
    if (seconds == null) return '';
    if (seconds <= 0) return t('scheduledProgress.soon');
    if (seconds < 60) return t('scheduledProgress.seconds', { n: Math.round(seconds) });
    if (seconds < 3600) return t('scheduledProgress.minutes', { n: Math.round(seconds / 60) });
    if (seconds < 86400) return t('scheduledProgress.hours', { n: Math.round(seconds / 3600) });
    return t('scheduledProgress.days', { n: Math.round(seconds / 86400) });
}

function frequencyLabel(task: ScheduledTaskProgressItem): string {
    const base = t(`settings.scheduled.freq.${task.frequency}`);
    if (task.frequency === 'daily' && task.time) return `${base} ${task.time}`;
    if (task.frequency === 'weekly' && task.time) return t('scheduledProgress.weeklyAt', { time: task.time });
    return base;
}

function nextRunLabel(task: ScheduledTaskProgressItem): string {
    if (!task.next_run) return t('scheduledProgress.noNextRun');
    const rel = task.next_run_in_seconds != null ? relativeTime(task.next_run_in_seconds) : '';
    return rel ? `${formatDateTime(task.next_run)} · ${t('scheduledProgress.dueIn', { time: rel })}` : formatDateTime(task.next_run);
}

function lastRunLabel(task: ScheduledTaskProgressItem): string {
    if (task.last_run_at) return formatDateTime(task.last_run_at);
    if (task.last_finished_at) return formatDateTime(task.last_finished_at);
    return t('scheduledProgress.never');
}

function statusLabel(status: ScheduledTaskStatus | string): string {
    const map: Record<string, string> = {
        idle: 'scheduledProgress.statusIdle',
        running: 'scheduledProgress.statusRunning',
        success: 'scheduledProgress.statusSuccess',
        failed: 'scheduledProgress.statusFailed',
        skipped_disabled: 'scheduledProgress.statusSkippedDisabled',
        skipped_gate: 'scheduledProgress.statusSkippedGate',
        skipped_gate_error: 'scheduledProgress.statusSkippedGateError',
        skipped_overlap: 'scheduledProgress.statusSkippedOverlap',
        skipped_no_handler: 'scheduledProgress.statusSkippedNoHandler',
        disabled: 'scheduledProgress.statusDisabled',
    };
    const key = map[status] ?? 'scheduledProgress.statusIdle';
    return t(key);
}

function statusClass(status: ScheduledTaskStatus | string): string {
    return {
        idle: 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400',
        running: 'bg-blue-50 text-blue-700 dark:bg-blue-500/10 dark:text-blue-300',
        success: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300',
        failed: 'bg-red-50 text-red-700 dark:bg-red-500/10 dark:text-red-300',
        skipped_disabled: 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400',
        skipped_gate: 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300',
        skipped_gate_error: 'bg-red-50 text-red-700 dark:bg-red-500/10 dark:text-red-300',
        skipped_overlap: 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300',
        skipped_no_handler: 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300',
        disabled: 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400',
    }[status] ?? 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400';
}

function barWidth(task: ScheduledTaskProgressItem): string {
    if (!task.enabled) return '0%';
    if (task.last_status === 'idle' || task.last_status === 'running') return '0%';
    return '100%';
}

function barClass(task: ScheduledTaskProgressItem): string {
    if (task.last_status === 'success') return 'bg-emerald-500';
    if (task.last_status === 'failed' || task.last_status === 'skipped_gate_error') return 'bg-red-500';
    if (task.last_status.startsWith('skipped_')) return 'bg-amber-400';
    return 'bg-transparent';
}

let timer: number | undefined;

onMounted(() => {
    load(true);
    timer = window.setInterval(() => {
        if (!document.hidden) load(false);
    }, 3000);
});

onUnmounted(() => {
    if (timer !== undefined) window.clearInterval(timer);
});
</script>

<style scoped>
@keyframes progress-indeterminate {
    0% { transform: translateX(-100%) scaleX(0.5); }
    50% { transform: translateX(0%) scaleX(1); }
    100% { transform: translateX(100%) scaleX(0.5); }
}
.animate-progress {
    animation: progress-indeterminate 1.6s ease-in-out infinite;
    width: 40%;
}
</style>

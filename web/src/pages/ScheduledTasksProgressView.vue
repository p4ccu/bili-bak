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
                    class="inline-flex h-9 items-center gap-1.5 rounded-lg border border-gray-200 bg-white px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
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
        <div v-if="configError" class="mt-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200/70 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
            <span>{{ configError }}</span>
            <button type="button" @click="loadConfig" :disabled="configLoading"
                class="rounded-md border border-amber-300/70 px-2 py-1 text-[11px] font-medium transition-colors hover:bg-amber-100/60 disabled:opacity-50 dark:border-amber-500/30 dark:hover:bg-amber-500/10">
                {{ configLoading ? t('scheduledProgress.refreshing') : t('scheduledProgress.refresh') }}
            </button>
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

        <div class="mt-5 flex flex-col gap-1 sm:flex-row sm:items-end sm:justify-between">
            <div>
                <h2 class="flex items-center gap-2 text-base font-semibold text-gray-900 dark:text-zinc-100">
                    <svg class="h-4 w-4 text-blue-600 dark:text-sky-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M12 8v4l3 2M21 12a9 9 0 11-18 0 9 9 0 0118 0z"></path>
                    </svg>
                    {{ t('scheduledProgress.configTitle') }}
                </h2>
                <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ t('settings.scheduled.subtitle') }}</p>
            </div>
        </div>

        <div v-if="loading && tasks.length === 0" class="flex justify-center py-20">
            <span class="h-6 w-6 animate-spin rounded-full border-2 border-gray-300 border-t-blue-600 dark:border-white/[0.12] dark:border-t-sky-400"></span>
        </div>
        <div v-else-if="tasks.length === 0" class="flex flex-col items-center justify-center py-24 text-gray-400 dark:text-zinc-400">
            <p class="text-sm">{{ t('scheduledProgress.noNextRun') }}</p>
        </div>
        <div v-else class="mt-4 space-y-3">
            <article v-for="task in sortedTasks" :key="task.key"
                class="rounded-xl border border-gray-200 bg-white p-4 shadow-sm dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30 sm:p-5">
                <div class="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                    <div class="min-w-0 flex-1">
                        <div class="flex flex-wrap items-center gap-2">
                            <h3 class="text-sm font-semibold text-gray-900 dark:text-zinc-100">{{ taskDisplayName(task) }}</h3>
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
                            <span v-if="rowDirty(task.key)"
                                class="rounded-md bg-amber-50 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-500/10 dark:text-amber-300">
                                {{ t('scheduledProgress.pendingSave') }}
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

                    <div class="flex flex-wrap items-center gap-2 lg:flex-shrink-0 lg:justify-end">
                        <div v-if="draft[task.key]"
                            class="inline-flex items-center gap-2 rounded-lg border border-gray-200 bg-white px-2.5 py-1.5 dark:border-white/[0.12] dark:bg-zinc-800/75">
                            <button type="button" role="switch" :aria-checked="draft[task.key].enabled"
                                :aria-label="t('scheduledProgress.configEnable')" :disabled="saving"
                                class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                                :class="draft[task.key].enabled ? 'bg-blue-600' : 'bg-gray-300 dark:bg-zinc-700/70'"
                                @click="draft[task.key].enabled = !draft[task.key].enabled">
                                <span class="inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform"
                                    :class="draft[task.key].enabled ? 'translate-x-[18px]' : 'translate-x-[3px]'"></span>
                            </button>
                            <span class="text-xs text-gray-600 dark:text-zinc-300">{{ t('scheduledProgress.configEnable') }}</span>
                        </div>
                        <span v-else class="text-[11px] text-gray-400 dark:text-zinc-500">{{ t('common.loading') }}</span>
                        <button type="button" @click="triggerManualRun(task)" :disabled="isManualBusy(task)"
                            class="inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-60 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                            <svg v-if="isManualBusy(task)" class="h-3.5 w-3.5 animate-spin" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 11a8 8 0 10-2.3 5.7M20 5v6h-6"></path>
                            </svg>
                            <svg v-else class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M7 5l12 7-12 7V5z"></path>
                            </svg>
                            {{ isManualBusy(task) ? t('scheduledProgress.manualRunning') : t('scheduledProgress.manualRun') }}
                        </button>
                    </div>
                </div>

                <div v-if="draft[task.key]" class="mt-3 grid grid-cols-1 gap-3 rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-white/[0.08] dark:bg-zinc-800/75 sm:grid-cols-2 sm:max-w-xl">
                    <label class="block">
                        <span class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-zinc-400">{{ t('scheduledProgress.configFrequency') }}</span>
                        <select v-model="draft[task.key].frequency" :disabled="saving" :class="fieldClass">
                            <option v-for="freq in frequencies" :key="freq" :value="freq">{{ freqLabel(freq) }}</option>
                        </select>
                    </label>
                    <label class="block">
                        <span class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-zinc-400">{{ t('scheduledProgress.configTime') }}</span>
                        <input v-model="draft[task.key].time" type="time" :disabled="saving || !needsTime(draft[task.key].frequency)" :class="fieldClass" />
                    </label>
                </div>

                <div class="mt-4">
                    <div class="flex items-center justify-between gap-2 text-xs text-gray-500 dark:text-zinc-400">
                        <span>{{ t('scheduledProgress.currentProgress') }}</span>
                        <span v-if="task.running" class="tabular-nums">{{ t('scheduledProgress.elapsed', { time: formatMs(task.elapsed_ms ?? 0) }) }}</span>
                        <span v-else-if="!task.enabled">{{ t('scheduledProgress.statusDisabled') }}</span>
                        <span v-else class="tabular-nums">
                            {{ statusLabel(task.last_status) }}<span v-if="task.last_finished_at"> · {{ formatDateTime(task.last_finished_at) }}</span>
                        </span>
                    </div>
                    <div class="mt-1.5 h-1.5 overflow-hidden rounded-full border border-transparent bg-gray-100 dark:border-white/[0.08] dark:bg-zinc-950/80">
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
            </article>
        </div>

        <transition enter-active-class="transition duration-200 ease-out"
            enter-from-class="translate-y-2 opacity-0" enter-to-class="translate-y-0 opacity-100"
            leave-active-class="transition duration-150 ease-in"
            leave-from-class="translate-y-0 opacity-100" leave-to-class="translate-y-2 opacity-0">
            <div v-if="isDirty" class="sticky bottom-4 z-30 mt-6">
                <div class="flex flex-col gap-3 rounded-xl border border-amber-200 bg-white px-4 py-3 shadow-lg dark:border-white/[0.12] dark:bg-zinc-800 dark:shadow-black/40 sm:flex-row sm:items-center sm:justify-between">
                    <p class="flex items-center gap-2 text-sm text-gray-700 dark:text-zinc-200">
                        <span class="h-2 w-2 shrink-0 rounded-full bg-amber-500"></span>
                        <span>{{ t('scheduledProgress.unsavedHint') }}</span>
                        <span class="rounded-md bg-amber-50 px-1.5 py-0.5 text-[11px] font-medium text-amber-700 dark:bg-amber-500/10 dark:text-amber-300">{{ dirtyCount }}</span>
                    </p>
                    <div class="flex items-center justify-end gap-2">
                        <button type="button" @click="resetConfig" :disabled="saving"
                            class="inline-flex h-9 items-center justify-center rounded-lg border border-gray-200 bg-white px-4 text-sm font-medium text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-900/80 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-zinc-100">
                            {{ t('scheduledProgress.reset') }}
                        </button>
                        <button type="button" @click="saveConfig" :disabled="saving"
                            class="inline-flex h-9 items-center justify-center gap-1.5 rounded-lg bg-blue-600 px-4 text-sm font-medium text-white transition-colors hover:bg-blue-700 disabled:cursor-not-allowed disabled:opacity-60">
                            <svg v-if="saving" class="h-4 w-4 animate-spin" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 11a8 8 0 10-2.3 5.7M20 5v6h-6"></path>
                            </svg>
                            {{ saving ? t('scheduledProgress.saving') : t('scheduledProgress.save') }}
                        </button>
                    </div>
                </div>
            </div>
        </transition>
    </div>
</template>

<script lang="ts" setup>
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import PageBackButton from '@/components/PageBackButton.vue';
import { getScheduledTasksProgress, runScheduledTask, type ScheduledTaskProgressItem, type ScheduledTaskStatus, type ScheduledTasksProgressResponse } from '@/api/system';
import { getScheduledTasks, saveSettings } from '@/api/settings';
import { useToast } from '@/composables/toast';

const { t, te } = useI18n();
const toast = useToast();

/** 定时任务名称/描述：优先前端按任务 key 映射，未命中时回落后端原值 */
function taskDisplayName(task: ScheduledTaskProgressItem): string {
    const key = `settings.scheduled.tasks.${task.key}.name`;
    return te(key) ? t(key) : (task.name ?? task.key ?? '');
}
function taskDisplayDescription(task: ScheduledTaskProgressItem): string {
    const key = `settings.scheduled.tasks.${task.key}.description`;
    return te(key) ? t(key) : (task.description ?? '');
}

interface TaskConfigDraft {
    enabled: boolean;
    frequency: string;
    time: string;
}

const FALLBACK_FREQUENCIES = [
    'everyMinute',
    'everyFiveMinutes',
    'everyTenMinutes',
    'everyThirtyMinutes',
    'hourly',
    'daily',
    'weekly',
];

const fieldClass = 'w-full rounded-lg border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-800 transition-colors focus:border-blue-500 focus:outline-none focus:ring-2 focus:ring-blue-500/30 disabled:cursor-not-allowed disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100';

const loading = ref(true);
const error = ref('');
const configLoading = ref(true);
const configError = ref('');
const saving = ref(false);
const frequencies = ref<string[]>([...FALLBACK_FREQUENCIES]);
/** 用户编辑草稿（轮询刷新进度时严禁覆盖） */
const draft = ref<Record<string, TaskConfigDraft>>({});
/** 已保存基线（用于脏检查与重置） */
const baseline = ref<Record<string, TaskConfigDraft>>({});
/** 手动执行按钮的本地 loading（防连点） */
const manualBusy = ref<Record<string, boolean>>({});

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

const cloneDraft = (src: Record<string, TaskConfigDraft>): Record<string, TaskConfigDraft> => {
    const out: Record<string, TaskConfigDraft> = {};
    for (const key of Object.keys(src)) {
        out[key] = { ...src[key] };
    }
    return out;
};

const rowDirty = (key: string): boolean => {
    const cur = draft.value[key];
    const base = baseline.value[key];
    if (!cur || !base) return false;
    return cur.enabled !== base.enabled || cur.frequency !== base.frequency || cur.time !== base.time;
};

const dirtyCount = computed(() => {
    let count = 0;
    for (const key of Object.keys(draft.value)) {
        if (rowDirty(key)) count++;
    }
    return count;
});
const isDirty = computed(() => dirtyCount.value > 0);

const freqLabel = (freq: string) => t(`settings.scheduled.freq.${freq}`);
const needsTime = (frequency: string) => frequency === 'daily' || frequency === 'weekly';

/** 配置接口不可用时的兜底：用进度响应中的当前配置初始化草稿 */
const ensureDraftFromProgress = () => {
    if (Object.keys(draft.value).length > 0) return;
    const list = data.value.tasks ?? [];
    if (list.length === 0) return;
    const next: Record<string, TaskConfigDraft> = {};
    for (const task of list) {
        next[task.key] = {
            enabled: task.enabled,
            frequency: task.frequency || 'daily',
            time: task.time || '00:00',
        };
    }
    draft.value = cloneDraft(next);
    baseline.value = cloneDraft(next);
};

const loadConfig = async () => {
    configLoading.value = true;
    try {
        const res: any = await getScheduledTasks();
        const list: any[] = Array.isArray(res?.tasks) ? res.tasks : [];
        if (Array.isArray(res?.frequencies) && res.frequencies.length > 0) {
            frequencies.value = res.frequencies;
        } else {
            frequencies.value = [...FALLBACK_FREQUENCIES];
        }
        const next: Record<string, TaskConfigDraft> = {};
        for (const task of list) {
            next[task.key] = {
                enabled: task?.current?.enabled ?? true,
                frequency: task?.current?.frequency ?? task?.default?.frequency ?? 'daily',
                time: task?.current?.time ?? task?.default?.time ?? '00:00',
            };
        }
        if (Object.keys(next).length > 0) {
            draft.value = cloneDraft(next);
            baseline.value = cloneDraft(next);
        } else {
            ensureDraftFromProgress();
        }
        configError.value = '';
    } catch {
        configError.value = t('scheduledProgress.configLoadFailed');
        ensureDraftFromProgress();
    } finally {
        configLoading.value = false;
    }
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
        ensureDraftFromProgress();
    } catch (e) {
        if (manual || tasks.value.length === 0) {
            error.value = e instanceof Error ? e.message : t('scheduledProgress.loadFailed');
        }
    } finally {
        loading.value = false;
    }
};

const saveConfig = async () => {
    if (saving.value || !isDirty.value) return;
    saving.value = true;
    try {
        const payload: Record<string, TaskConfigDraft> = {};
        for (const key of Object.keys(draft.value)) {
            const cfg = draft.value[key];
            payload[key] = {
                enabled: !!cfg.enabled,
                frequency: cfg.frequency,
                time: cfg.time || '00:00',
            };
        }
        await saveSettings({ scheduled_tasks: payload });
        baseline.value = cloneDraft(draft.value);
        toast.success(t('scheduledProgress.saved'));
        await load(false);
    } catch (e) {
        const detail = e instanceof Error ? e.message : '';
        toast.error(detail ? `${t('scheduledProgress.saveFailed')}${t('common.colon')}${detail}` : t('scheduledProgress.saveFailed'));
    } finally {
        saving.value = false;
    }
};

const resetConfig = () => {
    if (saving.value) return;
    draft.value = cloneDraft(baseline.value);
};

const isManualBusy = (task: ScheduledTaskProgressItem): boolean => !!manualBusy.value[task.key] || task.running;

const triggerManualRun = async (task: ScheduledTaskProgressItem) => {
    if (manualBusy.value[task.key] || task.running) return;
    manualBusy.value = { ...manualBusy.value, [task.key]: true };
    try {
        await runScheduledTask(task.key);
        toast.success(t('scheduledProgress.manualTriggered'));
        await load(false);
    } catch (e: any) {
        const status = e?.status;
        if (status === 409) toast.error(t('scheduledProgress.manualAlreadyRunning'));
        else if (status === 404) toast.error(t('scheduledProgress.manualUnknown'));
        else if (status === 503) toast.error(t('scheduledProgress.manualUnavailable'));
        else toast.error(t('scheduledProgress.manualFailed'));
    } finally {
        const next = { ...manualBusy.value };
        delete next[task.key];
        manualBusy.value = next;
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

onMounted(async () => {
    loadConfig();
    await load(true);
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

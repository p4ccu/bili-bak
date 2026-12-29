<template>
    <div class="mx-auto w-full max-w-[1440px] px-4 py-6 md:px-8 md:py-8">
        <header class="flex flex-col gap-4 md:flex-row md:items-end md:justify-between">
            <div class="flex items-center gap-3">
                <PageBackButton fallback="/progress" />
                <div>
                    <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-zinc-100 sm:text-2xl">{{ t('download.queue') }}</h1>
                    <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">{{ t('download.subtitle') }}</p>
                </div>
            </div>
            <div class="flex flex-wrap items-center gap-2">
                <span v-if="autoRefresh" class="mr-1 inline-flex items-center gap-1.5 text-xs text-gray-500 dark:text-zinc-400">
                    <span class="h-1.5 w-1.5 rounded-full bg-blue-500"></span>{{ t('download.autoRefresh') }}
                </span>
                <button type="button" @click="loadData(true)" :disabled="loading"
                    class="inline-flex h-9 items-center gap-1.5 rounded-lg border border-gray-200 px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                    <svg class="h-4 w-4" :class="{ 'animate-spin': loading }" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M20 11a8 8 0 10-2.3 5.7M20 5v6h-6"></path>
                    </svg>
                    {{ t('common.refresh') }}
                </button>
                <button v-if="category === 'video'" type="button" @click="handlePruneInvalidQueue" :disabled="pruningInvalid"
                    class="inline-flex h-9 items-center rounded-lg border border-gray-200 px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                    {{ pruningInvalid ? t('download.pruningInvalid') : t('download.pruneInvalid') }}
                </button>
            </div>
        </header>

        <!-- 任务类型切换 -->
        <nav class="mt-6 flex items-center gap-6 overflow-x-auto border-b border-gray-200 dark:border-white/[0.07]">
            <button v-for="c in categories" :key="c.key" type="button" @click="switchCategory(c.key)"
                class="relative whitespace-nowrap pb-2.5 text-sm transition-colors"
                :class="category === c.key
                    ? 'font-medium text-gray-900 dark:text-zinc-100'
                    : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200'">
                {{ c.label }}
                <span v-if="category === c.key" class="absolute inset-x-0 bottom-0 h-0.5 bg-gray-900 dark:bg-zinc-100"></span>
            </button>
        </nav>

        <!-- 状态筛选 -->
        <div class="mt-4 flex flex-wrap items-center justify-between gap-3">
            <div class="flex items-center gap-5 overflow-x-auto">
                <button v-for="tab in statusTabs" :key="tab.key" type="button" @click="statusTab = tab.key"
                    class="whitespace-nowrap text-sm transition-colors"
                    :class="statusTab === tab.key
                        ? 'font-medium text-gray-900 dark:text-zinc-100'
                        : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200'">
                    {{ tab.label }}
                    <span class="ml-1 text-xs tabular-nums text-gray-400 dark:text-zinc-500">{{ tab.count }}</span>
                </button>
            </div>
            <span class="text-xs tabular-nums text-gray-400">{{ t('common.totalItems', { count: total }) }}</span>
        </div>

        <div v-if="loading && currentItemsEmpty" class="flex justify-center py-20">
            <span class="h-6 w-6 animate-spin rounded-full border-2 border-gray-300 border-t-blue-600 dark:border-white/[0.12]"></span>
        </div>

        <div v-else-if="currentItemsEmpty" class="flex flex-col items-center justify-center py-24 text-gray-400 dark:text-zinc-400">
            <svg class="h-8 w-8" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M4 7l8-4 8 4v10l-8 4-8-4V7zM4 7l8 4m0 0l8-4m-8 4v10"></path>
            </svg>
            <p class="mt-3 text-sm">{{ t('download.empty') }}</p>
        </div>

        <!-- 视频 / 音频下载 -->
        <div v-else-if="category === 'video'" class="divide-y divide-gray-100 dark:divide-white/[0.07] dark:rounded-xl dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:px-4 dark:shadow-lg dark:shadow-black/30">
            <article v-for="item in videoItems" :key="item.id" class="flex gap-4 py-4">
                <RouterLink :to="{ name: 'video-id', params: { id: item.video_id } }"
                    class="relative block h-20 w-28 flex-shrink-0 overflow-hidden rounded-lg bg-gray-100 dark:border dark:border-white/[0.12] dark:bg-zinc-800">
                    <img v-if="item.video_cover?.image_url" :src="item.video_cover.image_url" :alt="item.video_title ?? ''"
                        class="h-full w-full object-cover" loading="lazy" />
                    <span v-else class="flex h-full w-full items-center justify-center text-gray-400">
                        <svg class="h-6 w-6" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <rect x="3" y="5" width="18" height="14" rx="2" stroke-width="1.5"></rect>
                            <path stroke-linecap="round" stroke-width="1.5" d="M9 10l5 3-5 3v-6z"></path>
                        </svg>
                    </span>
                </RouterLink>

                <div class="min-w-0 flex-1">
                    <div class="flex items-start justify-between gap-3">
                        <RouterLink :to="{ name: 'video-id', params: { id: item.video_id } }"
                            class="min-w-0 flex-1 text-sm font-medium leading-snug text-gray-900 hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400 line-clamp-2"
                            :title="item.video_title ?? ''">
                            {{ item.video_title ?? `ID: ${item.video_id}` }}
                        </RouterLink>
                        <span class="flex-shrink-0 rounded-md px-2 py-0.5 text-xs font-medium" :class="statusClass(item.status)">
                            {{ statusLabel(item.status) }}
                        </span>
                    </div>

                    <div class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-zinc-400">
                        <span>{{ item.type === 'audio' ? t('download.typeAudio') : t('download.typeVideo') }}</span>
                        <span>{{ t('download.priority', { n: item.priority }) }}</span>
                        <span v-if="item.scheduled_at">{{ t('download.startedAt', { time: formatDate(item.scheduled_at) }) }}</span>
                        <span v-else>{{ t('download.enqueuedAt', { time: formatDate(item.created_at) }) }}</span>
                        <span v-if="item.completed_at">{{ t('download.completedAt', { time: formatDate(item.completed_at) }) }}</span>
                    </div>

                    <div v-if="item.error_msg" class="mt-2 rounded-md bg-red-50 px-2.5 py-1.5 text-xs text-red-600 dark:bg-red-500/10 dark:text-red-300" :title="item.error_msg">
                        {{ item.error_msg }}
                    </div>

                    <div v-if="item.status === 'running'" class="mt-2 flex items-center gap-2">
                        <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-gray-100 dark:border dark:border-white/[0.08] dark:bg-zinc-950/80">
                            <div v-if="videoProgress(item)?.progress" class="h-full rounded-full bg-blue-600"
                                :style="{ width: Math.max(2, Math.min(100, videoProgress(item)!.progress)) + '%' }"></div>
                            <div v-else class="animate-progress h-full rounded-full bg-blue-500"></div>
                        </div>
                        <span v-if="videoProgress(item)?.progress" class="w-10 text-right text-xs tabular-nums text-gray-500 dark:text-zinc-400">
                            {{ Math.round(videoProgress(item)!.progress) }}%
                        </span>
                        <span v-if="videoProgress(item)?.speed" class="w-20 text-right text-xs tabular-nums text-gray-500 dark:text-zinc-400">
                            {{ formatSpeed(videoProgress(item)!.speed) }}
                        </span>
                    </div>

                    <div class="mt-2 flex flex-wrap items-center gap-2">
                        <button v-if="item.status === 'pending'" type="button" @click="handleCancel(item)"
                            :disabled="actionLoading.has(item.id)"
                            class="rounded-md border border-gray-200 px-2.5 py-1 text-xs text-red-600 transition-colors hover:border-red-200 hover:bg-red-50 disabled:opacity-50 dark:border-white/[0.12] dark:hover:border-red-500/30 dark:hover:bg-red-500/10">
                            {{ t('common.cancel') }}
                        </button>
                        <button v-if="item.status === 'failed' || item.status === 'cancelled'" type="button" @click="handleRetry(item)"
                            :disabled="actionLoading.has(item.id)"
                            class="rounded-md border border-gray-200 px-2.5 py-1 text-xs text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 disabled:opacity-50 dark:border-white/[0.12] dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-800/75">
                            {{ t('download.requeue') }}
                        </button>
                        <template v-if="item.status === 'pending'">
                            <button type="button" @click="handlePriority(item, item.priority + 10)" :disabled="actionLoading.has(item.id)"
                                class="rounded-md border border-gray-200 px-2.5 py-1 text-xs text-gray-600 transition-colors hover:bg-gray-50 disabled:opacity-50 dark:border-white/[0.12] dark:text-zinc-300 dark:hover:bg-zinc-800/75">
                                {{ t('download.priorityUp') }}
                            </button>
                            <button v-if="item.priority > 0" type="button" @click="handlePriority(item, Math.max(0, item.priority - 10))" :disabled="actionLoading.has(item.id)"
                                class="rounded-md border border-gray-200 px-2.5 py-1 text-xs text-gray-600 transition-colors hover:bg-gray-50 disabled:opacity-50 dark:border-white/[0.12] dark:text-zinc-300 dark:hover:bg-zinc-800/75">
                                {{ t('download.priorityDown') }}
                            </button>
                        </template>
                        <a v-if="item.video_bvid" :href="`https://www.bilibili.com/video/${item.video_bvid}`" target="_blank" rel="noopener noreferrer"
                            class="ml-auto inline-flex items-center gap-1 text-xs text-gray-500 transition-colors hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200">
                            {{ t('download.openOnBilibili') }}
                            <svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 17L17 7M9 7h8v8"></path></svg>
                        </a>
                    </div>
                </div>
            </article>
        </div>

        <!-- 弹幕 / 评论 / 封面 / 转码任务 -->
        <div v-else class="divide-y divide-gray-100 dark:divide-white/[0.07] dark:rounded-xl dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:px-4 dark:shadow-lg dark:shadow-black/30">
            <article v-for="job in jobItems" :key="job.id" class="flex gap-4 py-4">
                <RouterLink v-if="job.video_id" :to="{ name: 'video-id', params: { id: job.video_id } }"
                    class="relative block h-20 w-28 flex-shrink-0 overflow-hidden rounded-lg bg-gray-100 dark:border dark:border-white/[0.12] dark:bg-zinc-800">
                    <img v-if="job.video_cover?.image_url" :src="job.video_cover.image_url" :alt="job.video_title ?? ''"
                        class="h-full w-full object-cover" loading="lazy" />
                    <span v-else class="flex h-full w-full items-center justify-center text-gray-400">
                        <svg class="h-6 w-6" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <rect x="3" y="5" width="18" height="14" rx="2" stroke-width="1.5"></rect>
                            <path stroke-linecap="round" stroke-width="1.5" d="M9 10l5 3-5 3v-6z"></path>
                        </svg>
                    </span>
                </RouterLink>
                <div v-else class="flex h-20 w-28 flex-shrink-0 items-center justify-center rounded-lg bg-gray-100 text-gray-400 dark:border dark:border-white/[0.12] dark:bg-zinc-800">
                    <svg class="h-6 w-6" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <rect x="4" y="4" width="16" height="16" rx="2" stroke-width="1.5"></rect>
                        <path stroke-linecap="round" stroke-width="1.5" d="M4 15l4.5-4 4 3.5L16 11l4 4M9 9h.01"></path>
                    </svg>
                </div>

                <div class="min-w-0 flex-1">
                    <div class="flex items-start justify-between gap-3">
                        <RouterLink v-if="job.video_id" :to="{ name: 'video-id', params: { id: job.video_id } }"
                            class="min-w-0 flex-1 text-sm font-medium leading-snug text-gray-900 hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400 line-clamp-2"
                            :title="job.video_title ?? ''">
                            {{ job.video_title || job.target || jobTypeLabel(job.job_type) }}
                        </RouterLink>
                        <span v-else class="min-w-0 flex-1 truncate text-sm font-medium text-gray-900 dark:text-zinc-100">
                            {{ job.target || jobTypeLabel(job.job_type) }}
                        </span>
                        <span class="flex-shrink-0 rounded-md px-2 py-0.5 text-xs font-medium" :class="statusClass(job.status)">
                            {{ statusLabel(job.status) }}
                        </span>
                    </div>

                    <div class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-zinc-400">
                        <span>{{ jobTypeLabel(job.job_type) }}</span>
                        <span v-if="job.part_title" class="truncate">{{ job.part_title }}</span>
                        <span>{{ t('download.attempts', { current: job.attempts, max: job.max_attempts }) }}</span>
                        <span>{{ t('download.updatedAt', { time: formatDate(job.updated_at || job.created_at) }) }}</span>
                    </div>

                    <div v-if="job.status === 'running'" class="mt-2 flex items-center gap-2">
                        <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-gray-100 dark:border dark:border-white/[0.08] dark:bg-zinc-950/80">
                            <div class="animate-progress h-full rounded-full bg-blue-500"></div>
                        </div>
                        <span class="text-xs text-gray-500 dark:text-zinc-400">{{ t('common.inProgress') }}</span>
                    </div>

                    <div v-if="job.error_msg" class="mt-2 rounded-md bg-red-50 px-2.5 py-1.5 text-xs text-red-600 dark:bg-red-500/10 dark:text-red-300" :title="job.error_msg">
                        {{ job.error_msg }}
                    </div>
                </div>
            </article>
        </div>

        <div v-if="hasMore" class="flex justify-center py-6">
            <button type="button" @click="loadMore" :disabled="loadingMore"
                class="rounded-lg border border-gray-200 px-4 py-2 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                {{ loadingMore ? t('common.loading') : t('common.loadMore') }}
            </button>
        </div>
    </div>
</template>

<script lang="ts" setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import PageBackButton from '@/components/PageBackButton.vue'
import {
    getQueueList, cancelQueueItem, retryQueueItem, setQueuePriority, getJobTaskList,
    type QueueItem, type QueueStat, type QueueStatus, type JobTaskItem, type JobTaskCategory, type JobTaskStat,
} from '@/api/downloadQueue'
import { getActiveDownloads } from '@/api/video'
import { confirmDialog } from '@/composables/dialog'
import { useToast } from '@/composables/toast'

const { t } = useI18n()
const toast = useToast()

type TaskCategory = 'video' | JobTaskCategory
type StatusTab = 'active' | 'done' | 'failed' | 'all'

const categories = computed<{ key: TaskCategory; label: string }[]>(() => [
    { key: 'video', label: t('download.categories.video') },
    { key: 'danmaku', label: t('download.categories.danmaku') },
    { key: 'comments', label: t('download.categories.comments') },
    { key: 'cover', label: t('download.categories.cover') },
    { key: 'transcode', label: t('download.categories.transcode') },
])

const category = ref<TaskCategory>('video')
const statusTab = ref<StatusTab>('active')
const videoItems = ref<QueueItem[]>([])
const jobItems = ref<JobTaskItem[]>([])
const videoStat = ref<QueueStat>({ pending: 0, running: 0, done: 0, failed: 0, cancelled: 0 })
const jobStat = ref<JobTaskStat>({ pending: 0, running: 0, done: 0, failed: 0, cancelled: 0 })
const total = ref(0)
const loading = ref(true)
const loadingMore = ref(false)
const actionLoading = ref<Set<number>>(new Set())
const pruningInvalid = ref(false)
const currentPage = ref(1)
const hasMore = ref(false)
const PER_PAGE = 30

const currentItemsEmpty = computed(() => category.value === 'video' ? videoItems.value.length === 0 : jobItems.value.length === 0)
const autoRefresh = computed(() => statusTab.value === 'active')

const videoStatusParam = computed(() => {
    switch (statusTab.value) {
        case 'active': return 'pending,running'
        case 'done': return 'done'
        case 'failed': return 'failed'
        default: return 'pending,running,done,failed,cancelled'
    }
})
const jobStatusParam = computed(() => {
    switch (statusTab.value) {
        case 'active': return 'pending,running'
        case 'all': return 'all'
        default: return statusTab.value
    }
})

const statusTabs = computed(() => {
    const s = category.value === 'video' ? videoStat.value : jobStat.value
    const active = s.pending + s.running
    return [
        { key: 'active' as StatusTab, label: t('download.tabs.active'), count: active },
        { key: 'done' as StatusTab, label: t('download.tabs.done'), count: s.done },
        { key: 'failed' as StatusTab, label: t('download.tabs.failed'), count: s.failed },
        { key: 'all' as StatusTab, label: t('download.tabs.all'), count: active + s.done + s.failed + s.cancelled },
    ]
})

function switchCategory(key: TaskCategory) {
    if (category.value === key) return
    category.value = key
    statusTab.value = 'active'
    videoItems.value = []
    jobItems.value = []
    total.value = 0
    hasMore.value = false
}

function formatDate(dateStr: string | null): string {
    if (!dateStr) return '-'
    const d = new Date(dateStr.replace(' ', 'T'))
    if (Number.isNaN(d.getTime())) return dateStr
    const now = new Date()
    const diff = now.getTime() - d.getTime()
    if (diff < 60_000) return t('common.justNow')
    if (diff < 3600_000) return t('common.minutesAgo', { n: Math.floor(diff / 60_000) })
    if (diff < 86400_000) return t('common.hoursAgo', { n: Math.floor(diff / 3600_000) })
    return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function formatSpeed(bytesPerSecond: number): string {
    if (!bytesPerSecond || bytesPerSecond <= 0) return ''
    const units = ['B/s', 'KiB/s', 'MiB/s', 'GiB/s']
    let value = bytesPerSecond
    let unit = 0
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024
        unit++
    }
    return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`
}

function statusLabel(s: QueueStatus): string {
    const map: Record<string, string> = {
        pending: 'download.status.pending',
        running: 'download.status.running',
        done: 'download.status.done',
        failed: 'download.status.failed',
        cancelled: 'download.status.cancelled',
    }
    return map[s] ? t(map[s]) : s
}

function statusClass(s: string): string {
    return {
        pending: 'bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300',
        running: 'bg-blue-50 text-blue-700 dark:bg-blue-500/10 dark:text-blue-300',
        done: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300',
        failed: 'bg-red-50 text-red-700 dark:bg-red-500/10 dark:text-red-300',
        cancelled: 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400',
    }[s] ?? 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400'
}

function jobTypeLabel(jobType: string): string {
    const map: Record<string, string> = {
        download_danmaku: 'download.job.danmaku',
        download_comments: 'download.job.comments',
        download_cover_image: 'download.job.cover',
        transcode_video: 'download.job.transcode',
    }
    return map[jobType] ? t(map[jobType]) : jobType
}

type ActiveDownloadState = { status: 'pending' | 'running'; progress: number; speed: number }
const activeDownloads = ref<Record<number, ActiveDownloadState>>({})
let activeTimer: number | undefined

async function refreshActiveDownloads() {
    try {
        const res = await getActiveDownloads()
        const next: Record<number, ActiveDownloadState> = {}
        for (const item of res.list ?? []) {
            const prev = next[item.video_id]
            if (!prev) {
                next[item.video_id] = { status: item.status, progress: item.progress ?? 0, speed: item.speed ?? 0 }
                continue
            }
            if (item.status === 'running') {
                prev.status = 'running'
                prev.progress = Math.max(prev.progress, item.progress ?? 0)
                prev.speed += item.speed ?? 0
            }
        }
        activeDownloads.value = next
    } catch {
        // 下载进度轮询失败不打断列表
    }
}

function videoProgress(item: QueueItem): ActiveDownloadState | null {
    return activeDownloads.value[item.video_id] ?? null
}

async function loadData(reset = false) {
    if (reset) {
        currentPage.value = 1
        hasMore.value = false
    }
    if (reset) loading.value = true
    try {
        if (category.value === 'video') {
            const res = await getQueueList({ status: videoStatusParam.value, page: currentPage.value, per_page: PER_PAGE })
            if (reset) videoItems.value = res.list
            else videoItems.value.push(...res.list)
            videoStat.value = res.stat
            total.value = res.total
            hasMore.value = videoItems.value.length < res.total
        } else {
            const res = await getJobTaskList({ category: category.value, status: jobStatusParam.value, page: currentPage.value, per_page: PER_PAGE })
            if (reset) jobItems.value = res.list
            else jobItems.value.push(...res.list)
            jobStat.value = res.stat
            total.value = res.total
            hasMore.value = jobItems.value.length < res.total
        }
    } finally {
        if (reset) loading.value = false
    }
}

async function loadMore() {
    if (loadingMore.value || !hasMore.value) return
    loadingMore.value = true
    currentPage.value++
    try {
        await loadData(false)
    } finally {
        loadingMore.value = false
    }
}

async function refreshSilently() {
    if (currentPage.value !== 1 || loading.value || loadingMore.value) return
    if (category.value === 'video') {
        const res = await getQueueList({
            status: videoStatusParam.value,
            page: 1,
            per_page: Math.max(PER_PAGE, videoItems.value.length),
        }).catch(() => null)
        if (!res) return
        videoItems.value = res.list
        videoStat.value = res.stat
        total.value = res.total
        hasMore.value = res.list.length < res.total
    } else {
        const res = await getJobTaskList({
            category: category.value,
            status: jobStatusParam.value,
            page: 1,
            per_page: Math.max(PER_PAGE, jobItems.value.length),
        }).catch(() => null)
        if (!res) return
        jobItems.value = res.list
        jobStat.value = res.stat
        total.value = res.total
        hasMore.value = res.list.length < res.total
    }
}

async function handlePruneInvalidQueue() {
    const ok = await confirmDialog({
        title: t('download.pruneTitle'),
        message: t('download.pruneMessage'),
        confirmText: t('download.pruneConfirm'),
        danger: true,
    })
    if (!ok) return
    pruningInvalid.value = true
    try {
        const response = await fetch('/api/system/maintenance/run-command', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ command: 'download-diagnose', pruneInvalid: true }),
        })
        const data = await response.json().catch(() => ({}))
        if (!response.ok || !data?.success) {
            throw new Error(data?.message || t('download.pruneFailed'))
        }
        toast.success(t('download.pruneSuccess'))
        await loadData(true)
    } catch (error) {
        toast.error(error instanceof Error ? error.message : t('download.pruneFailed'))
    } finally {
        pruningInvalid.value = false
    }
}

async function handleCancel(item: QueueItem) {
    actionLoading.value.add(item.id)
    try {
        const res = await cancelQueueItem(item.id)
        if (res.success) await loadData(true)
    } finally {
        actionLoading.value.delete(item.id)
    }
}

async function handleRetry(item: QueueItem) {
    actionLoading.value.add(item.id)
    try {
        const res = await retryQueueItem(item.id)
        if (res.success) await loadData(true)
    } finally {
        actionLoading.value.delete(item.id)
    }
}

async function handlePriority(item: QueueItem, newPriority: number) {
    actionLoading.value.add(item.id)
    try {
        const res = await setQueuePriority(item.id, newPriority)
        if (res.success) {
            item.priority = newPriority
            videoItems.value.sort((a, b) => b.priority - a.priority || a.id - b.id)
        }
    } finally {
        actionLoading.value.delete(item.id)
    }
}

let refreshTimer: number | undefined

onMounted(() => {
    loadData(true)
    refreshActiveDownloads()
    activeTimer = window.setInterval(() => {
        if (!document.hidden) refreshActiveDownloads()
    }, 2000)
    refreshTimer = window.setInterval(() => {
        if (!document.hidden && autoRefresh.value) refreshSilently()
    }, 4000)
})

onUnmounted(() => {
    if (activeTimer !== undefined) window.clearInterval(activeTimer)
    if (refreshTimer !== undefined) window.clearInterval(refreshTimer)
})

watch([category, statusTab], () => {
    loadData(true)
})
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

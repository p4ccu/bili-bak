<template>
    <div v-if="loading" class="fixed left-0 right-0 top-0 z-50 h-0.5 bg-transparent" role="progressbar"
        :aria-valuenow="loadingPercent" aria-valuemin="0" aria-valuemax="100">
        <div class="h-full bg-blue-600 transition-[width] duration-300 ease-out" :style="{ width: loadingPercent + '%' }"></div>
    </div>

    <div class="mx-auto w-full max-w-[1440px] px-3 py-5 sm:px-4 sm:py-6 md:px-8 md:py-8">
        <header class="flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
            <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-zinc-100 sm:text-2xl">
                {{ t('progress.title') }}
            </h1>
            <div class="flex flex-wrap items-center gap-2 lg:flex-nowrap lg:gap-2.5">
                <div class="min-w-[160px] flex-1 sm:flex-initial lg:w-60">
                    <SearchBar
                        ref="searchBarRef"
                        :model-value="searchQuery"
                        :placeholder="t('progress.searchPlaceholder')"
                        :result-count="searchResults.length"
                        :current-index="currentSearchIndex"
                        :result-found-text="t('progress.searchResultsFound', { count: searchResults.length })"
                        :navigate-hint-text="t('progress.searchNavigateHint')"
                        :no-result-text="t('progress.searchNoResults')"
                        @update:model-value="searchQuery = $event"
                        @enter="navigateToNextResult"
                        @esc="clearSearch"
                        @clear="clearSearch"
                    />
                </div>
                <RouterLink to="/videos"
                    class="inline-flex h-9 shrink-0 items-center rounded-lg border border-gray-200 px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                    {{ t('navigation.videoManagement') }}
                </RouterLink>
                <RouterLink to="/download-queue"
                    class="inline-flex h-9 shrink-0 items-center rounded-lg border border-gray-200 px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                    {{ t('download.queue') }}
                </RouterLink>
                <RouterLink to="/scheduled-tasks"
                    class="inline-flex h-9 shrink-0 items-center rounded-lg border border-gray-200 px-3 text-sm text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100">
                    {{ t('navigation.scheduledTasks') }}
                </RouterLink>
            </div>
        </header>

        <section class="mt-5">
            <div class="h-1.5 w-full overflow-hidden rounded-full border border-transparent bg-gray-200 dark:border-white/[0.08] dark:bg-zinc-950/80">
                <div class="h-full rounded-full bg-blue-600 transition-[width] duration-300" :style="{ width: progress + '%' }"></div>
            </div>
        </section>

        <div class="mt-4 flex flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b border-gray-200 dark:border-white/[0.07]">
            <div class="flex min-w-0 max-w-full items-center gap-4 overflow-x-auto sm:gap-5">
                <button v-for="tab in filterTabs" :key="tab.key ?? 'all'" type="button"
                    class="relative shrink-0 whitespace-nowrap pb-2.5 text-sm transition-colors"
                    :class="filter.class === tab.key
                        ? 'font-medium text-gray-900 dark:text-zinc-100'
                        : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200'"
                    @click="setFilter(tab.key)">
                    {{ tab.label }}
                    <span class="ml-1 text-xs tabular-nums text-gray-400 dark:text-zinc-500">{{ tab.count }}</span>
                    <span v-if="filter.class === tab.key" class="absolute inset-x-0 bottom-0 h-0.5 bg-gray-900 dark:bg-zinc-100"></span>
                </button>
            </div>
            <div class="mb-2 flex shrink-0 items-center gap-3">
                <span class="text-xs tabular-nums text-gray-500 dark:text-zinc-400">
                    {{ stat.downloaded.toLocaleString() }} / {{ stat.count.toLocaleString() }} · {{ progress }}%
                </span>
            </div>
        </div>

        <div v-if="!loading && displayedVideos.length === 0" class="flex flex-col items-center justify-center py-24 text-gray-400 dark:text-zinc-400">
            <svg class="h-8 w-8" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <rect x="3.5" y="5" width="17" height="14" rx="2" stroke-width="1.5"></rect>
                <path stroke-linecap="round" stroke-width="1.5" d="M8 10h8M8 14h5"></path>
            </svg>
            <p class="mt-3 text-sm">{{ searchQuery.trim() ? t('progress.searchNoResults') : t('progress.empty') }}</p>
        </div>

        <div v-else class="mt-5 grid grid-cols-2 gap-x-4 gap-y-6 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
            <article v-for="video in displayedVideos" :key="video.id" :data-video-id="video.id"
                class="group relative flex h-full min-w-0 flex-col rounded-xl border border-transparent p-3 dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                <RouterLink :to="{ name: 'video-id', params: { id: video.id } }"
                    class="relative block overflow-hidden rounded-lg border border-transparent bg-gray-100 dark:border-white/[0.08] dark:bg-zinc-800"
                    :style="{ aspectRatio: '4/3' }">
                    <Image class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-[1.03]"
                        :src="video.cover_image_url ?? video.cover_info?.image_url ?? '/assets/images/notfound.webp'"
                        :class="{ 'grayscale-image': video.video_downloaded_num == 0 && video.audio_downloaded_num == 0 }"
                        :title="video.title" />
                    <div v-if="activeDownloads[video.id]"
                        class="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center gap-1.5 bg-black/45 px-2 text-center text-white"
                        data-download-overlay>
                        <template v-if="activeDownloads[video.id].status === 'running'">
                            <span class="rounded-md bg-blue-600 px-2 py-0.5 text-xs font-medium tabular-nums">
                                {{ t('progress.overlayDownloading') }}<span v-if="activeDownloads[video.id].progress > 0">&nbsp;{{ Math.round(activeDownloads[video.id].progress) }}%</span>
                            </span>
                            <span v-if="activeDownloads[video.id].speed > 0" class="text-[11px] tabular-nums text-white/90">
                                {{ formatSpeed(activeDownloads[video.id].speed) }}
                            </span>
                            <span class="h-1 w-3/5 overflow-hidden rounded-full bg-white/30">
                                <span class="block h-full rounded-full bg-blue-400"
                                    :style="{ width: Math.max(3, Math.min(100, activeDownloads[video.id].progress || 0)) + '%' }"></span>
                            </span>
                        </template>
                        <span v-else class="rounded-md bg-amber-500 px-2 py-0.5 text-xs font-medium">{{ t('progress.overlayPending') }}</span>
                    </div>
                    <div class="pointer-events-none absolute inset-x-0 bottom-0 z-10 flex items-center justify-between bg-black/55 px-2 py-1 text-[11px] font-medium text-white">
                        <span class="inline-flex items-center gap-1 tabular-nums">
                            <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
                                <rect x="3" y="5" width="18" height="14" rx="2"></rect>
                                <path d="M10 9l5 3-5 3V9z" fill="currentColor" stroke="none"></path>
                            </svg>
                            {{ formatViewCount(video.view || video.stat?.view || 0) }}
                        </span>
                        <span class="tabular-nums">{{ formatDuration(video.duration || 0) }}</span>
                    </div>
                </RouterLink>

                <div v-if="video.invalid || video.frozen" class="pointer-events-none absolute left-1.5 top-1.5 z-10 flex flex-wrap gap-1">
                    <span v-if="video.invalid" class="rounded-md bg-red-600 px-1.5 py-0.5 text-[10px] font-medium text-white shadow-sm ring-1 ring-black/10 dark:ring-white/10">
                        {{ t('progress.invalidVideos') }}
                    </span>
                    <span v-if="video.frozen" class="rounded-md bg-amber-600 px-1.5 py-0.5 text-[10px] font-medium text-white shadow-sm ring-1 ring-black/10 dark:ring-white/10">
                        {{ t('progress.frozenVideos') }}
                    </span>
                </div>
                <div class="pointer-events-none absolute right-1.5 top-1.5 z-10 flex flex-col items-end gap-1">
                    <span v-if="video.page > 1"
                        class="rounded-md bg-black/65 px-1.5 py-0.5 text-[10px] font-medium text-white">
                        {{ video.page }}P
                    </span>
                    <span v-if="partialPartsProgress(video) > 0"
                        class="rounded-md bg-blue-600/90 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-white shadow-sm ring-1 ring-black/10 dark:ring-white/10"
                        :title="t('progress.partProgressTitle', { done: downloadedParts(video), total: video.page })">
                        {{ downloadedParts(video) }}/{{ video.page }}
                    </span>
                </div>

                <RouterLink :to="{ name: 'video-id', params: { id: video.id } }"
                    class="mt-2 line-clamp-2 text-sm leading-snug text-gray-800 transition-colors hover:text-blue-600 dark:text-zinc-200 dark:hover:text-blue-400"
                    :title="video.title">
                    {{ video.title }}
                </RouterLink>
                <div class="mt-auto flex shrink-0 flex-wrap items-center justify-between gap-x-2 gap-y-0.5 px-1 pt-2 text-[11px] tabular-nums text-gray-400 dark:text-zinc-400 sm:text-xs">
                    <span class="whitespace-nowrap">{{ t('progress.published') }}: {{ formatTimestamp(video.pubtime, "yyyy.mm.dd") }}</span>
                    <span v-if="video.fav_time > 0" class="whitespace-nowrap">{{ t('progress.favorited') }}: {{ formatTimestamp(video.fav_time, "yyyy.mm.dd") }}</span>
                </div>
            </article>
        </div>

        <div ref="sentinel" class="mt-8 flex h-10 items-center justify-center text-xs text-gray-400 dark:text-zinc-500">
            <span v-if="displayCount < dataList.length">{{ t('progress.loadingMore') }}</span>
            <span v-else-if="dataList.length > 0">{{ t('progress.allShown') }}</span>
        </div>

        <transition enter-active-class="transition duration-200 ease-out"
            enter-from-class="opacity-0" enter-to-class="opacity-100"
            leave-active-class="transition duration-150 ease-in"
            leave-from-class="opacity-100" leave-to-class="opacity-0">
            <button v-if="showBackToTop" type="button" @click="scrollToTop"
                class="fixed bottom-6 right-6 z-40 flex h-10 w-10 items-center justify-center rounded-lg border border-gray-200 bg-white text-gray-500 transition-colors hover:text-gray-900 dark:border-white/[0.12] dark:bg-zinc-900 dark:text-zinc-400 dark:hover:text-zinc-100"
                :aria-label="t('common.backToTop')">
                <svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M12 19V5M5 12l7-7 7 7"></path>
                </svg>
            </button>
        </transition>
    </div>
</template>

<script lang="ts" setup>
import { computed, ref, onMounted, onUnmounted, watch, nextTick } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useI18n } from 'vue-i18n';
import Image from '@/components/Image.vue';
import { formatTimestamp, formatViewCount, formatDuration } from '../lib/helper';
import type { ProgressVideo } from '../api/fav';
import { getActiveDownloads } from '../api/video';
import SearchBar from '../components/SearchBar.vue';

const { t } = useI18n();
const route = useRoute();
const router = useRouter();

const loading = ref(true);
const loadingPercent = ref(0);
const progress = ref(0);
const videoList = ref<ProgressVideo[]>([]);
const searchQuery = ref('');
const currentSearchIndex = ref(-1);
const scrollMemory = ref<Record<string, number>>({});
const currentScrollMemoryKey = ref('');
const searchBarRef = ref<any>(null);

const stat = ref({ count: 0, downloaded: 0, invalid: 0, valid: 0, frozen: 0, undownloaded: 0 });
const filter = ref<{ class: string | null }>({ class: null });

/** /api/progress stat 归一化：downloaded/undownloaded 互补口径（旧后端缺 undownloaded 时回落 count - downloaded） */
const normalizeStat = (raw: any) => {
    const count = Number(raw?.count) || 0;
    const downloaded = Number(raw?.downloaded) || 0;
    const undownloaded = typeof raw?.undownloaded === 'number'
        ? raw.undownloaded
        : Math.max(0, count - downloaded);
    return {
        count,
        downloaded,
        undownloaded,
        invalid: Number(raw?.invalid) || 0,
        valid: Number(raw?.valid) || 0,
        frozen: Number(raw?.frozen) || 0,
    };
};

const filterTabs = computed(() => [
    { key: null as string | null, label: t('progress.allVideos'), count: stat.value.count },
    { key: 'downloaded', label: t('progress.downloadedVideos'), count: stat.value.downloaded },
    { key: 'undownloaded', label: t('progress.undownloadedVideos'), count: stat.value.undownloaded },
]);

/** 已下载分 P 总数（视频分 P + 音频分 P，与后端 video_downloaded_num + audio_downloaded_num 口径一致） */
const downloadedParts = (video: ProgressVideo): number =>
    (Number(video.video_downloaded_num) || 0) + (Number(video.audio_downloaded_num) || 0);

/** 完整缓存判定：优先使用后端同一 SQL 口径的 is_downloaded，缺省时按 page/下载计数回落 */
const isFullyDownloaded = (video: ProgressVideo): boolean => {
    if (typeof video.is_downloaded === 'number') return video.is_downloaded === 1;
    const total = Number(video.page) || 0;
    return total > 0 && downloadedParts(video) >= total;
};

/** 多 P 部分下载时的进度角标：0 表示不展示（完全未下载或已全部完成） */
const partialPartsProgress = (video: ProgressVideo): number => {
    const total = Number(video.page) || 0;
    const done = downloadedParts(video);
    if (total <= 1 || done <= 0 || done >= total) return 0;
    return done;
};

type ActiveDownloadState = { status: 'pending' | 'running'; progress: number; speed: number };
const activeDownloads = ref<Record<number, ActiveDownloadState>>({});
let activeDownloadsTimer: number | undefined;

const refreshActiveDownloads = async () => {
    try {
        const res = await getActiveDownloads();
        const next: Record<number, ActiveDownloadState> = {};
        for (const item of res.list ?? []) {
            const prev = next[item.video_id];
            if (!prev) {
                next[item.video_id] = {
                    status: item.status,
                    progress: item.progress ?? 0,
                    speed: item.speed ?? 0,
                };
                continue;
            }
            if (item.status === 'running') {
                prev.status = 'running';
                prev.progress = Math.max(prev.progress, item.progress ?? 0);
                prev.speed += item.speed ?? 0;
            }
        }
        activeDownloads.value = next;
    } catch {
        // 轮询失败不打断浏览，下个周期重试
    }
};

const formatSpeed = (bytesPerSecond: number): string => {
    if (!bytesPerSecond || bytesPerSecond <= 0) return '';
    const units = ['B/s', 'KiB/s', 'MiB/s', 'GiB/s'];
    let value = bytesPerSecond;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit++;
    }
    return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
};

const initFilterFromUrl = () => {
    const filterParam = route.query.filter as string;
    if (filterParam && ['downloaded', 'undownloaded'].includes(filterParam)) {
        filter.value.class = filterParam;
    } else {
        filter.value.class = null;
    }
};

const buildScrollMemoryKey = (): string => {
    return filter.value.class ?? 'all';
};
const saveCurrentScrollPosition = () => {
    const key = currentScrollMemoryKey.value || buildScrollMemoryKey();
    scrollMemory.value[key] = window.scrollY || document.documentElement.scrollTop;
};
const restoreScrollPositionByCurrentState = () => {
    const key = buildScrollMemoryKey();
    currentScrollMemoryKey.value = key;
    window.scrollTo(0, scrollMemory.value[key] ?? 0);
};

const setFilter = (filterValue: string | null) => {
    saveCurrentScrollPosition();
    filter.value.class = filterValue;
    const query = { ...route.query };
    if (filterValue) query.filter = filterValue;
    else delete query.filter;
    router.replace({ query });
    nextTick(() => restoreScrollPositionByCurrentState());
};

const searchResults = computed(() => {
    if (!searchQuery.value.trim()) return [];
    const query = searchQuery.value.trim().toLowerCase();
    return videoList.value.filter(video => video.title.toLowerCase().includes(query));
});

const dataList = computed(() => {
    let list = videoList.value.filter(i => {
        if (filter.value.class === 'downloaded') return isFullyDownloaded(i);
        if (filter.value.class === 'undownloaded') return !isFullyDownloaded(i);
        return true;
    });
    if (searchQuery.value.trim()) {
        const query = searchQuery.value.trim().toLowerCase();
        list = list.filter(video => video.title.toLowerCase().includes(query));
    }
    return list;
});

const displayCount = ref(50);
const displayedVideos = computed(() => dataList.value.slice(0, displayCount.value));
const sentinel = ref<HTMLElement | null>(null);
let scrollObserver: IntersectionObserver | null = null;

const setupScrollObserver = () => {
    if (scrollObserver) scrollObserver.disconnect();
    scrollObserver = new IntersectionObserver((entries) => {
        if (entries[0].isIntersecting && displayCount.value < dataList.value.length) {
            displayCount.value += 50;
        }
    }, { rootMargin: '600px' });
    if (sentinel.value) scrollObserver.observe(sentinel.value);
};

const showBackToTop = ref(false);
const handleScroll = () => {
    showBackToTop.value = (window.scrollY || document.documentElement.scrollTop) > 600;
};
const scrollToTop = () => window.scrollTo({ top: 0, behavior: 'smooth' });

watch(() => filter.value.class, () => { displayCount.value = 50; });
watch(searchQuery, () => { currentSearchIndex.value = -1; displayCount.value = 50; });
watch(() => route.query.filter, () => {
    initFilterFromUrl();
    nextTick(() => restoreScrollPositionByCurrentState());
});

const clearSearch = () => {
    searchQuery.value = '';
    currentSearchIndex.value = -1;
};

const handleKeyDown = (e: KeyboardEvent) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        searchBarRef.value?.focusInput?.();
        return;
    }
    if (e.key === 'F3' && !e.shiftKey && searchQuery.value.trim() && searchResults.value.length > 0) {
        e.preventDefault();
        navigateToNextResult();
    }
    if (e.shiftKey && e.key === 'F3' && searchQuery.value.trim() && searchResults.value.length > 0) {
        e.preventDefault();
        navigateToPrevResult();
    }
};

const navigateToNextResult = () => {
    if (searchResults.value.length === 0) return;
    currentSearchIndex.value = currentSearchIndex.value < 0
        ? 0
        : (currentSearchIndex.value + 1) % searchResults.value.length;
    scrollToSearchResult();
};
const navigateToPrevResult = () => {
    if (searchResults.value.length === 0) return;
    currentSearchIndex.value = currentSearchIndex.value <= 0
        ? searchResults.value.length - 1
        : currentSearchIndex.value - 1;
    scrollToSearchResult();
};
const scrollToSearchResult = () => {
    if (currentSearchIndex.value < 0 || currentSearchIndex.value >= searchResults.value.length) return;
    const targetVideo = searchResults.value[currentSearchIndex.value];
    if (!targetVideo) return;
    const videoIndex = dataList.value.findIndex(v => v.id === targetVideo.id);
    if (videoIndex === -1) return;
    if (videoIndex >= displayCount.value) displayCount.value = videoIndex + 20;
    nextTick(() => {
        setTimeout(() => {
            const el = document.querySelector(`[data-video-id="${targetVideo.id}"]`) as HTMLElement | null;
            if (!el) return;
            window.scrollTo({ top: el.getBoundingClientRect().top + window.scrollY - 96, behavior: 'smooth' });
            el.classList.add('search-highlight');
            setTimeout(() => el.classList.remove('search-highlight'), 1800);
        }, 100);
    });
};

const CHUNK_SIZE = 3000;
(async () => {
    try {
        let offset = 0;
        let total = 0;
        do {
            const rsp = await fetch(`/api/progress?offset=${offset}&limit=${CHUNK_SIZE}`);
            if (!rsp.ok) break;
            const jsonData = await rsp.json();
            videoList.value.push(...jsonData.data);
            stat.value = normalizeStat(jsonData.stat);
            total = jsonData.total ?? videoList.value.length;
            offset += CHUNK_SIZE;
            loadingPercent.value = total > 0
                ? Math.min(100, Math.round((videoList.value.length / total) * 100))
                : 100;
        } while (offset < total);
        if (stat.value.count > 0) {
            progress.value = parseInt((stat.value.downloaded / stat.value.count * 100).toFixed(2));
        }
    } catch (e) {
        console.error('进度数据加载失败', e);
    } finally {
        loadingPercent.value = 100;
        loading.value = false;
    }
})();

onMounted(() => {
    initFilterFromUrl();
    setupScrollObserver();
    window.addEventListener('keydown', handleKeyDown);
    window.addEventListener('scroll', handleScroll, { passive: true });
    refreshActiveDownloads();
    activeDownloadsTimer = window.setInterval(() => {
        if (!document.hidden) refreshActiveDownloads();
    }, 2000);
    nextTick(() => {
        currentScrollMemoryKey.value = buildScrollMemoryKey();
        restoreScrollPositionByCurrentState();
    });
});

onUnmounted(() => {
    saveCurrentScrollPosition();
    if (activeDownloadsTimer !== undefined) {
        window.clearInterval(activeDownloadsTimer);
        activeDownloadsTimer = undefined;
    }
    if (scrollObserver) {
        scrollObserver.disconnect();
        scrollObserver = null;
    }
    window.removeEventListener('keydown', handleKeyDown);
    window.removeEventListener('scroll', handleScroll);
});
</script>

<style>
.search-highlight {
    position: relative;
    border-radius: 8px;
    background-color: rgba(59, 130, 246, 0.16);
    transition: background-color 0.2s ease;
}
</style>

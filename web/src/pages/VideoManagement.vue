<template>
    <div class="mx-auto w-full max-w-[1440px] px-3 py-5 sm:px-4 sm:py-6 md:px-8 md:py-8" id="main">
        <header class="mb-6 flex items-center gap-3">
            <PageBackButton fallback="/progress" />
            <div class="min-w-0">
                <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-zinc-100 sm:text-2xl">
                    {{ t('videoManagement.title') }}
                </h1>
            </div>
        </header>

        <section class="mb-6 space-y-3">
            <div class="relative">
                <input v-model="searchQuery" type="search"
                    :placeholder="t('videoManagement.searchPlaceholder')"
                    class="w-full rounded-2xl border border-gray-200 bg-white py-3 pl-11 pr-11 text-[15px] text-gray-900 shadow-[0_1px_2px_rgba(0,0,0,0.03)] outline-none transition-colors focus:border-blue-400 focus:ring-4 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500 dark:focus:border-sky-500/70"
                    @input="handleSearch" />
                <svg class="pointer-events-none absolute left-4 top-1/2 h-5 w-5 -translate-y-1/2 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <circle cx="11" cy="11" r="6.5" stroke-width="1.8"></circle>
                    <path stroke-linecap="round" stroke-width="1.8" d="M16 16l4 4"></path>
                </svg>
                <button v-if="searchQuery" @click="clearSearch" :aria-label="t('common.clearSearch')"
                    class="absolute right-3 top-1/2 flex h-7 w-7 -translate-y-1/2 items-center justify-center rounded-full text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-zinc-800/75 dark:hover:text-zinc-200">
                    <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-width="2" d="M6 6l12 12M18 6L6 18"></path>
                    </svg>
                </button>
            </div>

            <div class="flex flex-wrap items-center gap-2">
                <select v-model="filters.favId" :aria-label="t('videoManagement.favorite')"
                    class="h-9 max-w-full min-w-0 rounded-full border border-gray-200 bg-white px-3.5 text-sm text-gray-700 outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-200 dark:focus:border-sky-500/70">
                    <option value="">{{ t('videoManagement.allFavorites') }}</option>
                    <option v-for="fav in favList" :key="fav.id" :value="fav.id">
                        {{ fav.title }} ({{ fav.media_count }})
                    </option>
                </select>
                <select v-model="filters.status" :aria-label="t('videoManagement.status')"
                    class="h-9 max-w-full min-w-0 rounded-full border border-gray-200 bg-white px-3.5 text-sm text-gray-700 outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-200 dark:focus:border-sky-500/70">
                    <option value="all">{{ t('videoManagement.allStatus') }}</option>
                    <option value="valid">{{ t('videoManagement.validOnly') }}</option>
                    <option value="invalid">{{ t('videoManagement.invalidOnly') }}</option>
                    <option value="frozen">{{ t('videoManagement.frozenOnly') }}</option>
                </select>
                <select v-model="filters.sort" :aria-label="t('videoManagement.sortBy')"
                    class="h-9 max-w-full min-w-0 rounded-full border border-gray-200 bg-white px-3.5 text-sm text-gray-700 outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-200 dark:focus:border-sky-500/70">
                    <option value="">{{ t('videoManagement.sortDefault') }}</option>
                    <option value="view">{{ t('videoManagement.sortView') }}</option>
                    <option value="danmaku">{{ t('videoManagement.sortDanmaku') }}</option>
                    <option value="duration">{{ t('videoManagement.sortDuration') }}</option>
                    <option value="pubtime">{{ t('videoManagement.sortPubtime') }}</option>
                    <option value="favtime">{{ t('videoManagement.sortFavtime') }}</option>
                </select>
                <select v-if="filters.sort" v-model="filters.order" :aria-label="t('videoManagement.sortOrder')"
                    class="h-9 max-w-full min-w-0 rounded-full border border-gray-200 bg-white px-3.5 text-sm text-gray-700 outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-200 dark:focus:border-sky-500/70">
                    <option value="desc">{{ t('videoManagement.sortDesc') }}</option>
                    <option value="asc">{{ t('videoManagement.sortAsc') }}</option>
                </select>
                <select v-model="filters.downloaded" :aria-label="t('videoManagement.cacheStatus')"
                    class="h-9 max-w-full min-w-0 rounded-full border border-gray-200 bg-white px-3.5 text-sm text-gray-700 outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-200 dark:focus:border-sky-500/70">
                    <option value="all">{{ t('videoManagement.allCache') }}</option>
                    <option value="yes">{{ t('videoManagement.cachedOnly') }}</option>
                    <option value="no">{{ t('videoManagement.notCachedOnly') }}</option>
                </select>
                <select v-model="filters.multiPart" :aria-label="t('videoManagement.multiPart')"
                    class="h-9 max-w-full min-w-0 rounded-full border border-gray-200 bg-white px-3.5 text-sm text-gray-700 outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-500/10 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-200 dark:focus:border-sky-500/70">
                    <option value="all">{{ t('videoManagement.allParts') }}</option>
                    <option value="no">{{ t('videoManagement.singlePartOnly') }}</option>
                    <option value="yes">{{ t('videoManagement.multiPartOnly') }}</option>
                </select>
                <button type="button" @click="resetFilters"
                    class="ml-auto inline-flex h-9 items-center rounded-full border border-transparent px-3 text-sm text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-zinc-400 dark:hover:bg-zinc-800/75 dark:hover:text-zinc-100">
                    {{ t('videoManagement.resetFilters') }}
                </button>
            </div>

            <div class="flex flex-wrap items-center gap-2">
                <button type="button" @click="selectAll"
                    class="inline-flex h-9 items-center rounded-full bg-gray-900 px-4 text-sm font-medium text-white transition-colors hover:bg-gray-700 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-100 dark:hover:bg-zinc-700/70">
                    {{ selectedVideos.size === filteredVideos.length && filteredVideos.length > 0
                        ? t('videoManagement.deselectAll') : t('videoManagement.selectAll') }}
                </button>
                <button v-if="selectedVideos.size > 0" type="button" @click="confirmBatchDelete"
                    class="inline-flex h-9 items-center rounded-full bg-red-600 px-4 text-sm font-medium text-white transition-colors hover:bg-red-700">
                    {{ t('videoManagement.deleteSelected') }} ({{ selectedVideos.size }})
                </button>
            </div>
        </section>

        <section class="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-zinc-900">
                <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
                    <span class="h-2 w-2 rounded-full bg-blue-500"></span>{{ t('videoManagement.totalVideos') }}
                </div>
                <div class="mt-2 text-2xl font-semibold tracking-tight tabular-nums text-gray-900 dark:text-zinc-100 sm:text-3xl">{{ stat.count.toLocaleString() }}</div>
            </div>
            <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-zinc-900">
                <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
                    <span class="h-2 w-2 rounded-full bg-emerald-500"></span>{{ t('videoManagement.validVideos') }}
                </div>
                <div class="mt-2 text-2xl font-semibold tracking-tight tabular-nums text-gray-900 dark:text-zinc-100 sm:text-3xl">{{ stat.valid.toLocaleString() }}</div>
            </div>
            <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-zinc-900">
                <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
                    <span class="h-2 w-2 rounded-full bg-red-500"></span>{{ t('videoManagement.invalidVideos') }}
                </div>
                <div class="mt-2 text-2xl font-semibold tracking-tight tabular-nums text-gray-900 dark:text-zinc-100 sm:text-3xl">{{ stat.invalid.toLocaleString() }}</div>
            </div>
            <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-zinc-900">
                <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
                    <span class="h-2 w-2 rounded-full bg-amber-500"></span>{{ t('videoManagement.frozenVideos') }}
                </div>
                <div class="mt-2 text-2xl font-semibold tracking-tight tabular-nums text-gray-900 dark:text-zinc-100 sm:text-3xl">{{ stat.frozen.toLocaleString() }}</div>
            </div>
            <div class="col-span-2 rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-zinc-900 sm:col-span-1">
                <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
                    <span class="h-2 w-2 rounded-full bg-violet-500"></span>{{ t('videoManagement.filteredCount') }}
                </div>
                <div class="mt-2 text-2xl font-semibold tracking-tight tabular-nums text-gray-900 dark:text-zinc-100 sm:text-3xl">{{ filteredVideos.length.toLocaleString() }}</div>
            </div>
        </section>


        <div v-if="loading" class="flex flex-col items-center justify-center py-24 text-gray-500 dark:text-zinc-400">
            <div class="h-8 w-8 animate-spin rounded-full border-2 border-gray-200 border-t-blue-500 dark:border-white/[0.12] dark:border-t-blue-400"></div>
            <p class="mt-4 text-sm">{{ t('common.loading') }}</p>
        </div>

        <div v-else-if="filteredVideos.length === 0" class="flex flex-col items-center justify-center rounded-2xl border border-dashed border-gray-200 py-24 text-center dark:border-white/[0.12]">
            <svg class="h-10 w-10 text-gray-300 dark:text-zinc-500" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <rect x="3" y="5" width="18" height="14" rx="2" stroke-width="1.5"></rect>
                <path stroke-linecap="round" stroke-width="1.5" d="M8 10h8M8 14h5"></path>
            </svg>
            <p class="mt-3 text-base text-gray-500 dark:text-zinc-400">{{ t('videoManagement.noVideos') }}</p>
        </div>

        <div v-else class="grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4 lg:grid-cols-4 xl:grid-cols-5">
            <article v-for="item in filteredVideos" :key="item.id"
                class="group relative flex min-w-0 flex-col overflow-hidden rounded-2xl border border-gray-200/80 bg-white transition-all duration-200 hover:-translate-y-0.5 hover:shadow-lg dark:border-white/[0.08] dark:bg-zinc-900"
                :class="{ 'ring-2 ring-blue-500 ring-offset-2 ring-offset-gray-50 dark:ring-offset-zinc-950': selectedVideos.has(item.id) }">
                <div class="relative aspect-video cursor-pointer overflow-hidden bg-gray-100 dark:border-b dark:border-white/[0.07] dark:bg-zinc-800" @click="toggleSelection(item.id)">
                    <Image class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-[1.03]"
                        :src="item.cover_info?.image_url ?? '/assets/images/notfound.webp'"
                        :class="{ 'grayscale-image': item.video_downloaded_num == 0 && item.audio_downloaded_num == 0 }" :title="item.title" />
                    <div class="pointer-events-none absolute inset-0 bg-gradient-to-t from-black/45 via-black/0 to-black/0"></div>

                    <label class="absolute left-2.5 top-2.5 z-10 inline-flex cursor-pointer" @click.stop>
                        <input type="checkbox" :checked="selectedVideos.has(item.id)"
                            @change="toggleSelection(item.id)" class="peer sr-only" />
                        <span class="flex h-5 w-5 items-center justify-center rounded-full border border-white/80 bg-white/85 text-white shadow-sm backdrop-blur transition-colors peer-checked:border-blue-500 peer-checked:bg-blue-600">
                            <svg v-if="selectedVideos.has(item.id)" class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 12l5 5L20 7" />
                            </svg>
                        </span>
                    </label>

                    <div class="absolute right-2 top-2 z-10 flex flex-wrap justify-end gap-1">
                        <span v-if="item.page > 1" class="rounded-md bg-black/65 px-1.5 py-0.5 text-[10px] font-medium text-white backdrop-blur">{{ item.page }}P</span>
                        <span v-if="item.invalid" class="rounded-md bg-red-600/90 px-1.5 py-0.5 text-[10px] font-medium text-white">{{ t('videoManagement.invalid') }}</span>
                        <span v-else-if="item.frozen" class="rounded-md bg-amber-600/90 px-1.5 py-0.5 text-[10px] font-medium text-white">{{ t('videoManagement.frozen') }}</span>
                    </div>
                </div>
                <div class="flex flex-1 flex-col p-3 sm:p-3.5">
                    <RouterLink :to="{ name: 'video-id', params: { id: item.id } }" target="_blank"
                        class="line-clamp-2 text-sm font-semibold leading-snug text-gray-900 transition-colors hover:text-blue-600 dark:text-zinc-100 dark:hover:text-blue-400"
                        :title="item.title">
                        {{ item.title }}
                    </RouterLink>

                    <div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-gray-500 dark:text-zinc-400">
                        <span>{{ t('videoManagement.published') }}: {{ formatTimestamp(item.pubtime, "yyyy.mm.dd") }}</span>
                        <span v-if="item.fav_time > 0">{{ t('videoManagement.favorited') }}: {{ formatTimestamp(item.fav_time, "yyyy.mm.dd") }}</span>
                    </div>

                    <div class="mt-auto flex items-center justify-between gap-2 border-t border-gray-100 pt-3 dark:border-white/[0.08]">
                        <span v-if="item.video_downloaded_num > 0 || item.audio_downloaded_num > 0"
                            class="inline-flex items-center gap-1 text-xs font-medium text-emerald-600 dark:text-emerald-400">
                            <svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.4" d="M5 12l5 5L20 7"></path>
                            </svg>
                            {{ t('videoManagement.cached') }}
                        </span>
                        <span v-else class="text-xs text-gray-400 dark:text-zinc-500">{{ t('videoManagement.notCachedOnly') }}</span>
                        <button type="button" @click.stop="confirmDelete(item)"
                            class="inline-flex h-8 w-8 items-center justify-center rounded-full text-gray-400 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/10 dark:hover:text-red-400"
                            :title="t('videoManagement.delete')" :aria-label="t('videoManagement.delete')">
                            <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                            </svg>
                        </button>
                    </div>
                </div>
            </article>
        </div>

        <div v-if="!loading && filteredVideos.length > 0" class="flex items-center justify-center py-8 text-sm text-gray-500 dark:text-zinc-400">
            <div v-if="isLoadingMore" class="flex items-center gap-2">
                <div class="h-5 w-5 animate-spin rounded-full border-2 border-gray-200 border-t-blue-500 dark:border-white/[0.12] dark:border-t-blue-400"></div>
                <span>{{ t('common.loading') }}</span>
            </div>
            <span v-else-if="!hasMore">{{ t('videoManagement.noMoreVideos') }}</span>
        </div>

        <BaseModal v-model="showDeleteDialog" max-width-class="max-w-md">
            <h3 class="mb-4 text-base font-semibold text-gray-900 dark:text-zinc-100">
                {{ t('videoManagement.confirmDeleteTitle') }}
            </h3>
            <p class="mb-5 text-sm leading-relaxed text-gray-600 dark:text-zinc-300">
                {{ deleteTarget ? t('videoManagement.confirmDeleteMessage') :
                    t('videoManagement.confirmBatchDeleteMessage', { count: selectedVideos.size }) }}
            </p>
            <div v-if="deleteTarget" class="mb-5 rounded-lg bg-gray-50 p-3 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                <p class="text-sm font-medium line-clamp-2 text-gray-800 dark:text-zinc-200">{{ deleteTarget.title }}</p>
            </div>
            <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                <button type="button" @click="showDeleteDialog = false"
                    class="inline-flex h-10 items-center justify-center rounded-lg border border-gray-200 px-4 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 dark:border-white/[0.12] dark:bg-zinc-700/40 dark:text-zinc-200 dark:hover:bg-zinc-700/70">
                    {{ t('common.cancel') }}
                </button>
                <button type="button" @click="handleDelete"
                    class="inline-flex h-10 items-center justify-center rounded-lg bg-red-600 px-4 text-sm font-medium text-white transition-colors hover:bg-red-700">
                    {{ t('common.confirm') }}
                </button>
            </div>
        </BaseModal>
    </div>
</template>

<script lang="ts" setup>
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Image from '@/components/Image.vue'
import BaseModal from '@/components/BaseModal.vue'
import PageBackButton from '@/components/PageBackButton.vue'
import { formatTimestamp } from '../lib/helper'
import { deleteVideo, getVideoList } from '@/api/video'
import { getFavList, type Favorite, type Video as VideoType } from '@/api/fav'
import { useToast } from '@/composables/toast'

const { t } = useI18n()
const toast = useToast()

const videoList = ref<VideoType[]>([])
const loading = ref(true)
const searchQuery = ref('')
const selectedVideos = ref(new Set<number>())
const showDeleteDialog = ref(false)
const deleteTarget = ref<VideoType | null>(null)
const favList = ref<Favorite[]>([])

const currentPage = ref(1)
const hasMore = ref(true)
const isLoadingMore = ref(false)

const stat = ref({
    count: 0,
    downloaded: 0,
    invalid: 0,
    valid: 0,
    frozen: 0,
    undownloaded: 0,
})

const filters = ref({
    favId: '',
    // 第17项：默认隐藏已失效视频（切到 'all' / 'invalid' 可查看）
    status: 'valid',
    downloaded: 'all',
    multiPart: 'all',
    // 默认按视频发布时间降序：新视频在最前
    sort: 'pubtime',
    order: 'desc',
})

const filteredVideos = computed(() => videoList.value)

const handleSearch = () => resetAndLoad()

const clearSearch = () => {
    searchQuery.value = ''
    resetAndLoad()
}

const resetFilters = () => {
    searchQuery.value = ''
    filters.value = {
        favId: '',
        status: 'valid',
        downloaded: 'all',
        multiPart: 'all',
        sort: 'pubtime',
        order: 'desc',
    }
    selectedVideos.value.clear()
    resetAndLoad()
}

const resetAndLoad = () => {
    currentPage.value = 1
    hasMore.value = true
    videoList.value = []
    selectedVideos.value.clear()
    loadVideos(500, true)
}

const selectAll = () => {
    if (selectedVideos.value.size === filteredVideos.value.length && filteredVideos.value.length > 0) {
        selectedVideos.value.clear()
    } else {
        selectedVideos.value = new Set(filteredVideos.value.map(v => v.id))
    }
}

const toggleSelection = (id: number) => {
    if (selectedVideos.value.has(id)) {
        selectedVideos.value.delete(id)
    } else {
        selectedVideos.value.add(id)
    }
}

const confirmDelete = (video: VideoType) => {
    deleteTarget.value = video
    showDeleteDialog.value = true
}

const confirmBatchDelete = () => {
    if (selectedVideos.value.size === 0) return
    deleteTarget.value = null
    showDeleteDialog.value = true
}

const handleDelete = async () => {
    const idsToDelete = deleteTarget.value ? [deleteTarget.value.id] : Array.from(selectedVideos.value)

    try {
        await deleteVideo(idsToDelete[0], idsToDelete.slice(1))
        videoList.value = videoList.value.filter(v => !idsToDelete.includes(v.id))
        updateStats()
        selectedVideos.value.clear()
        deleteTarget.value = null
        showDeleteDialog.value = false
        toast.success(t('videoManagement.deleteSuccess'))
    } catch (error) {
        console.error('Delete failed:', error)
        toast.error(t('video.deleteFailed'))
    }
}

const updateStats = () => {
    stat.value.count = videoList.value.length
    stat.value.valid = videoList.value.filter(v => !v.invalid).length
    stat.value.invalid = videoList.value.filter(v => v.invalid).length
    stat.value.frozen = videoList.value.filter(v => v.frozen).length
    stat.value.downloaded = videoList.value.filter(v => v.video_downloaded_num > 0).length
}

const loadingTimeout = ref<ReturnType<typeof setTimeout> | null>(null)

const loadVideos = async (sleep: number = 500, isReset: boolean = false) => {
    if (!isReset && (isLoadingMore.value || !hasMore.value)) return

    if (loadingTimeout.value) clearTimeout(loadingTimeout.value)
    
    loadingTimeout.value = setTimeout(async () => {
        try {
            isReset ? (loading.value = true) : (isLoadingMore.value = true)

            const jsonData = await getVideoList({
                query: searchQuery.value,
                page: currentPage.value,
                status: filters.value.status,
                downloaded: filters.value.downloaded,
                multi_part: filters.value.multiPart,
                fav_id: filters.value.favId,
                sort: filters.value.sort,
                order: filters.value.order,
            })

            const newVideos = jsonData.list ?? []

            if (newVideos.length === 0) {
                hasMore.value = false
            } else {
                videoList.value = isReset ? newVideos : [...videoList.value, ...newVideos]
            }

            if (isReset || currentPage.value === 1) {
                stat.value = jsonData.stat ?? stat.value
            }
        } catch (error) {
            console.error('Failed to load videos:', error)
        } finally {
            loading.value = false
            isLoadingMore.value = false
        }
    }, sleep)
}

const loadNextPage = () => {
    if (hasMore.value && !isLoadingMore.value && !loading.value) {
        currentPage.value++
        loadVideos(0, false)
    }
}

const handleScroll = () => {
    const scrollTop = window.scrollY || document.documentElement.scrollTop
    const windowHeight = window.innerHeight
    const documentHeight = document.documentElement.scrollHeight

    if (scrollTop + windowHeight >= documentHeight - 300) {
        loadNextPage()
    }
}

watch(() => [filters.value.status, filters.value.downloaded, filters.value.multiPart, filters.value.favId, filters.value.sort, filters.value.order], resetAndLoad, { deep: true })

onMounted(() => {
    getFavList().then(res => favList.value = res)
    window.addEventListener('scroll', handleScroll)
    loadVideos(0, true)
})

onUnmounted(() => {
    window.removeEventListener('scroll', handleScroll)
    if (loadingTimeout.value) clearTimeout(loadingTimeout.value)
})
</script>

<style scoped>


.line-clamp-2 {
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
}
</style>

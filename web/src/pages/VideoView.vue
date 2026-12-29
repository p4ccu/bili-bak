<template>
    <div class="-mx-2 -mt-2 md:-mx-6 md:-mt-6">
        <div class="hidden md:block">
            <Breadcrumbs :items="breadcrumbItems" compact>
                <template #actions>
                    <div class="hidden rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-600 md:block dark:bg-zinc-800 dark:text-zinc-300">
                        {{ videoId }}
                    </div>
                </template>
            </Breadcrumbs>
        </div>

        <div class="flex flex-col gap-0 md:grid md:items-start md:gap-2"
            :class="hasSidebar ? 'md:grid-cols-[minmax(0,1fr)_16rem] lg:grid-cols-[minmax(0,1fr)_18rem]' : 'md:grid-cols-1'" v-if="videoInfo != null">
            <!-- 桌面/平板（>=768px，覆盖 macOS 与 iPad 横竖屏）：紧凑标题栏 + 单行连播栏 -->
            <div ref="titleHeaderRef" class="hidden md:col-span-2 md:row-start-1 md:block md:rounded-lg md:border md:border-gray-200/50 md:bg-white/90 md:px-3 md:py-1.5 md:shadow-sm md:backdrop-blur-sm md:dark:border-white/[0.08] md:dark:bg-zinc-900/90 md:dark:shadow-lg md:dark:shadow-black/30">
                <!-- 标题行：单行截断（hover 显示完整 title）+ 紧凑 UP 信息 -->
                <div class="flex min-w-0 items-center gap-2">
                    <h2 class="min-w-0 flex-1 truncate text-sm font-semibold leading-5 text-gray-900 dark:text-zinc-100 xl:text-base">
                        <a :href="bilibiliUrl(videoInfo)" target="_blank" rel="noopener noreferrer"
                            class="inline-flex min-w-0 max-w-full items-center gap-1 text-gray-900 transition-colors duration-200 hover:text-blue-600 dark:text-zinc-100"
                            :title="videoInfo.title">
                            <span class="truncate">{{ videoInfo.title }}</span>
                            <svg class="h-3 w-3 flex-shrink-0 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M7 17L17 7M9 7h8v8"></path>
                            </svg>
                        </a>
                    </h2>
                    <div v-if="videoInfo.upper" class="flex shrink-0 items-center gap-1.5 rounded-md border border-gray-200/50 bg-gray-50 px-1.5 py-0.5 dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <div class="h-5 w-5 flex-shrink-0 overflow-hidden rounded-full bg-gradient-to-br from-pink-400 to-purple-500">
                            <img :src="videoInfo.upper.cover_info?.image_url" :alt="t('video.upperAvatar')" class="h-full w-full object-cover">
                        </div>
                        <div class="flex min-w-0 cursor-pointer items-center gap-1.5" @click="openUpperSpace(videoInfo.upper.mid)">
                            <h3 class="max-w-[7rem] truncate text-xs font-semibold leading-4 text-gray-800 dark:text-zinc-100">{{ videoInfo.upper.name }}</h3>
                            <span class="hidden text-[11px] text-gray-500 lg:inline dark:text-zinc-400">UID: {{ videoInfo.upper.mid }}</span>
                        </div>
                        <a :href="upperSpaceUrl(videoInfo.upper.mid)" target="_blank" rel="noopener noreferrer"
                            class="inline-flex h-5 w-5 flex-shrink-0 items-center justify-center rounded text-gray-500 transition-colors hover:bg-gray-200 hover:text-gray-900 dark:text-zinc-400 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100"
                            :title="t('video.visitSpace')" :aria-label="t('video.visitSpace')">
                            <svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M7 17L17 7M9 7h8v8"></path>
                            </svg>
                        </a>
                    </div>
                </div>
                <!-- 连播栏：左侧状态+元信息截断，右侧全部连播按钮强制同一行不换行 -->
                <div class="mt-1 flex flex-nowrap items-center justify-between gap-2 border-t border-gray-100 pt-1 dark:border-white/[0.07]">
                    <div class="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
                        <span class="inline-flex shrink-0 items-center whitespace-nowrap rounded-full px-2 py-0.5 text-[11px] font-medium"
                            :class="autoPlayNext ? 'border border-green-200 bg-green-100 text-green-700 dark:border-green-500/30 dark:bg-green-500/15 dark:text-green-300' : 'border border-gray-200 bg-gray-100 text-gray-500 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-400'">
                            {{ autoPlayScopeLabel }}
                        </span>
                        <span class="min-w-0 flex-1 truncate text-[11px] leading-4 text-gray-500 dark:text-zinc-400" :title="videoMetaText">
                            <span class="mr-2">{{ t('video.viewCount') }} <span :title="fullCountText(videoInfo.view)">{{ formatViewCount(videoInfo.view ?? 0) }}</span></span>
                            <span class="mr-2">{{ t('video.danmakuCount') }} <span :title="fullCountText(videoInfo.danmaku_count)">{{ formatViewCount(videoInfo.danmaku_count ?? 0) }}</span></span>
                            <span class="hidden lg:inline">{{ t('video.publishTime') }} {{ formatTimestamp(videoInfo.pubtime, "yyyy-mm-dd hh:ii:ss") }}</span>
                        </span>
                    </div>
                    <div class="flex shrink-0 flex-nowrap items-center gap-1 whitespace-nowrap">
                        <template v-if="hasMultiParts">
                            <button type="button" @click="playPrevPart" :disabled="!canPlayPrevPart"
                                class="inline-flex h-6 items-center justify-center gap-0.5 rounded-md border border-gray-200 px-1.5 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-40 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70"
                                :title="t('video.prevPart')" :aria-label="t('video.prevPart')">
                                <svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 19l-7-7 7-7"></path></svg>
                                <span class="hidden xl:inline">{{ t('video.prevPart') }}</span>
                            </button>
                            <button type="button" @click="playNextPart" :disabled="!canPlayNextPart"
                                class="inline-flex h-6 items-center justify-center gap-0.5 rounded-md border border-gray-200 px-1.5 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-40 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70"
                                :title="t('video.nextPart')" :aria-label="t('video.nextPart')">
                                <span class="hidden xl:inline">{{ t('video.nextPart') }}</span>
                                <svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"></path></svg>
                            </button>
                        </template>
                        <button type="button" @click="togglePlayOrder"
                            class="inline-flex h-6 items-center justify-center gap-0.5 rounded-md border border-gray-200 px-1.5 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:bg-gray-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70"
                            :title="playOrderLabel" :aria-label="playOrderLabel">
                            <svg v-if="playOrder === 'shuffle'" class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h3l10 12h3M4 18h3L17 6h3M17 3l3 3-3 3M17 15l3 3-3 3"></path></svg>
                            <svg v-else class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h10M4 18h6"></path></svg>
                            <span class="hidden xl:inline">{{ playOrderLabel }}</span>
                        </button>
                        <label class="inline-flex h-6 shrink-0 cursor-pointer select-none items-center gap-1.5 rounded-md px-1 text-[11px] text-gray-600 dark:text-zinc-300"
                            :title="t('video.autoplay')" :aria-label="t('video.autoplay')">
                            <span class="hidden xl:inline">{{ t('video.autoplay') }}</span>
                            <span class="relative inline-block align-middle">
                                <input type="checkbox" v-model="autoPlayNext" class="peer sr-only" :aria-label="t('video.autoplay')">
                                <span class="block h-[18px] w-[32px] rounded-full bg-gray-200 transition-colors duration-200 peer-checked:bg-green-500 after:absolute after:left-[2px] after:top-[2px] after:h-[14px] after:w-[14px] after:rounded-full after:bg-white after:shadow-[0_1px_2px_rgba(0,0,0,0.25)] after:transition-transform after:duration-200 after:content-[''] peer-checked:after:translate-x-[14px]"></span>
                            </span>
                        </label>
                        <button v-if="hasSidebar" type="button" @click="scrollToPlaylist"
                            class="inline-flex h-6 items-center justify-center gap-0.5 rounded-md border border-gray-200 px-1.5 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:bg-gray-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70"
                            :title="t('video.playlist')" :aria-label="t('video.playlist')">
                            <svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h10"></path></svg>
                            <span class="hidden xl:inline">{{ t('video.playlist') }}</span>
                        </button>
                    </div>
                </div>
            </div>

            <!-- 移动端标题卡片（<768px，保持现有 B 站样式布局） -->
            <div class="order-3 mb-3 border-y border-gray-100 bg-white px-3 py-3 dark:border-white/[0.07] dark:bg-zinc-900 md:hidden"
                :class="mobileTab === 'comments' ? 'hidden' : ''">
                <div class="flex flex-col gap-3">
                    <div class="order-2 min-w-0">
                        <h2 class="min-w-0 text-base font-semibold leading-snug text-gray-900 dark:text-zinc-100 sm:text-lg">
                            <a :href="bilibiliUrl(videoInfo)" target="_blank" rel="noopener noreferrer"
                                class="flex min-w-0 max-w-full items-center gap-1.5 text-gray-900 transition-colors duration-200 hover:text-blue-600 dark:text-zinc-100"
                                :title="videoInfo.title">
                                <span class="truncate">{{ videoInfo.title }}</span>
                                <svg class="h-3.5 w-3.5 flex-shrink-0 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M7 17L17 7M9 7h8v8"></path>
                                </svg>
                            </a>
                        </h2>
                        <div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-600 sm:text-sm">
                            <span>{{ t('video.viewCount') }} <span :title="fullCountText(videoInfo.view)">{{ formatViewCount(videoInfo.view ?? 0) }}</span></span>
                            <span>{{ t('video.danmakuCount') }} <span :title="fullCountText(videoInfo.danmaku_count)">{{ formatViewCount(videoInfo.danmaku_count ?? 0) }}</span></span>
                            <span>{{ t('video.publishTime') }} {{ formatTimestamp(videoInfo.pubtime, "yyyy-mm-dd hh:ii:ss") }}</span>
                            <span class="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium"
                                :class="autoPlayNext ? 'bg-green-100 text-green-700 border border-green-200 dark:border-green-500/30 dark:bg-green-500/15 dark:text-green-300' : 'bg-gray-100 text-gray-500 border border-gray-200 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-400'">
                                {{ autoPlayScopeLabel }}
                            </span>
                            <label class="inline-flex items-center cursor-pointer select-none" :title="t('video.autoplay')">
                                <span class="text-xs sm:text-sm text-gray-600 mr-2">{{ t('video.autoplay') }}</span>
                                <span class="relative inline-block">
                                    <input type="checkbox" v-model="autoPlayNext" class="sr-only peer" :aria-label="t('video.autoplay')">
                                    <span class="block w-[50px] h-[30px] rounded-full bg-gray-200 peer-checked:bg-green-500 transition-colors duration-300 ease-in-out after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:h-[26px] after:w-[26px] after:rounded-full after:bg-white after:shadow-[0_2px_5px_rgba(0,0,0,0.25)] after:transition-transform after:duration-300 after:ease-in-out peer-checked:after:translate-x-[20px]"></span>
                                </span>
                            </label>
                        </div>
                    </div>
                    <div v-if="videoInfo.upper" class="order-1 flex flex-shrink-0 items-center space-x-2.5 rounded-lg border border-gray-200/50 bg-gray-50 px-2.5 py-1.5 dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <div class="w-10 h-10 rounded-full overflow-hidden flex-shrink-0 bg-gradient-to-br from-pink-400 to-purple-500">
                            <img :src="videoInfo.upper.cover_info?.image_url" :alt="t('video.upperAvatar')" class="w-full h-full object-cover">
                        </div>
                        <div class="min-w-0 cursor-pointer" @click="openUpperSpace(videoInfo.upper.mid)">
                            <h3 class="font-semibold text-gray-800 truncate dark:text-zinc-100">{{ videoInfo.upper.name }}</h3>
                            <span class="text-xs text-gray-500 dark:text-zinc-400">UID: {{ videoInfo.upper.mid }}</span>
                        </div>
                        <a :href="upperSpaceUrl(videoInfo.upper.mid)" target="_blank" rel="noopener noreferrer"
                            class="hidden items-center gap-1 rounded-lg border border-gray-300 bg-transparent px-2.5 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:border-gray-400 hover:bg-gray-100 hover:text-gray-900 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 flex-shrink-0">
                            <span>{{ t('video.visitSpace') }}</span>
                            <svg class="h-3 w-3 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M7 17L17 7M9 7h8v8"></path>
                            </svg>
                        </a>
                    </div>
                </div>
            </div>

            <!-- 左列整体（视频 + 简介 + 评论）：md 下作为单列纵向 flex，避免侧栏跨行撑高行距 -->
            <div class="contents md:col-start-1 md:row-start-2 md:flex md:min-w-0 md:flex-col md:gap-4">
            <!-- 播放器：移动端最上方；桌面/平板位于左列顶部 -->
            <div ref="playerContainer" id="playerContainer" 
                class="order-1 overflow-hidden bg-black md:border md:border-gray-200/50 md:bg-white md:shadow-lg dark:ring-1 dark:ring-white/10 md:dark:border-white/[0.08] md:dark:bg-black">
                <Player ref="playerRef" @ready="onPlayerReady" @ended="onPlayerEnded"
                    @playing="onPlayerPlaying" @waiting="onPlayerWaiting" @paused="onPlayerPaused"
                    @timeupdate="onPlayerTimeUpdate"
                    :danmaku="danmaku" :url="currentPart?.url ?? ''" />
            </div>

            <!-- 移动端 B 站样式：简介 / 评论 切换栏 -->
            <div class="order-2 flex h-11 items-center gap-6 border-b border-gray-100 bg-white px-3 md:hidden dark:border-white/[0.07] dark:bg-zinc-900">
                <button type="button" @click="mobileTab = 'intro'"
                    class="relative flex h-full items-center text-sm transition-colors"
                    :class="mobileTab === 'intro' ? 'font-semibold text-gray-900 dark:text-zinc-100' : 'text-gray-500 dark:text-zinc-400'">
                    {{ t('video.sectionIntro') }}
                    <span v-if="mobileTab === 'intro'" class="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-pink-500"></span>
                </button>
                <button type="button" @click="mobileTab = 'comments'"
                    class="relative flex h-full items-center text-sm transition-colors"
                    :class="mobileTab === 'comments' ? 'font-semibold text-gray-900 dark:text-zinc-100' : 'text-gray-500 dark:text-zinc-400'">
                    {{ t('video.sectionComments') }}
                    <span v-if="commentTotal > 0" class="ml-1 text-xs font-normal text-gray-400 dark:text-zinc-500">{{ commentTotal }}</span>
                    <span v-if="mobileTab === 'comments'" class="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-pink-500"></span>
                </button>
            </div>

            <!-- 简介内容（移动端简介页包含标题/操作/待播放清单，不包含评论） -->
            <div ref="descCardRef" 
                class="order-4 mb-3 bg-white px-3 py-3 dark:border-y dark:border-white/[0.07] dark:bg-zinc-900 md:mb-0 md:rounded-xl md:border md:border-gray-200/50 md:bg-white/90 md:p-4 md:shadow-lg md:backdrop-blur-sm md:dark:border-white/[0.08] md:dark:bg-zinc-900/90 md:dark:shadow-lg md:dark:shadow-black/30"
                :class="mobileTab === 'comments' ? 'hidden md:block' : ''">
                        <div class="space-y-3 md:space-y-4">
                            <!-- 收藏时间（其余元信息保留在描述卡片中） -->
                            <div class="hidden flex-wrap items-center gap-x-4 gap-y-1 text-sm text-gray-500 md:flex dark:text-zinc-400">
                                <span>
                                    {{ t('video.favoriteTime') }}{{ t('common.colon') }}
                                    {{ videoInfo.fav_time ? formatTimestamp(videoInfo.fav_time, "yyyy-mm-dd hh:ii:ss") : '-' }}
                                </span>
                            </div>

                            <div class="bg-transparent p-0 md:rounded-lg md:bg-gray-50 md:p-4 md:dark:border md:dark:border-white/[0.12] md:dark:bg-zinc-800/75">
                                <h3 class="mb-2 hidden items-center text-lg font-semibold text-gray-700 md:flex dark:text-zinc-200">
                                    <span class="w-1.5 h-1.5 bg-gray-400 rounded-full mr-2"></span>
                                    {{ t('video.videoDescription') }}
                                </h3>
                                <div class="text-sm text-gray-700 dark:text-zinc-300 md:mt-4">
                                    <p class="whitespace-pre-wrap leading-relaxed" :class="{ 'line-clamp-2 lg:line-clamp-none': !introExpanded }">{{ videoInfo?.intro || t('video.noIntro') }}</p>
                                    <button v-if="videoInfo?.intro" type="button" @click="introExpanded = !introExpanded"
                                        class="mt-1.5 inline-flex items-center gap-1 text-xs font-medium text-blue-600 lg:hidden dark:text-blue-400">
                                        {{ introExpanded ? t('video.collapse') : t('video.expand') }}
                                        <svg class="h-3 w-3 transition-transform" :class="{ 'rotate-180': introExpanded }" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 9l6 6 6-6" />
                                        </svg>
                                    </button>
                                    <div class="video-tag-container" :class="{ 'hidden lg:block': !introExpanded }" v-if="videoInfo?.tags && videoInfo.tags.length > 0">
                                        <div class="tag-panel">
                                            <div class="tag not-btn-tag" v-for="tag in videoInfo.tags" :key="tag.tag_id">
                                                <div v-if="tag.tag_type === 'bgm'" class="bgm-tag">
                                                    <a :href="tag.jump_url || `https://search.bilibili.com/all?keyword=${encodeURIComponent(tag.tag_name)}`" target="_blank" :title="tag.tag_name" class="tag-link bgm-link">
                                                        <svg width="14" height="14" viewBox="0 0 14 14" fill="none" xmlns="http://www.w3.org/2000/svg" class="tag-icon bgm-tag-icon"><path fill-rule="evenodd" clip-rule="evenodd" d="M12.4934 0.804517C12.1107 0.492939 11.6138 0.372384 11.1549 0.468068L4.9118 1.47082C4.18689 1.62246 3.66112 2.27118 3.66112 3.0135V9.53936C3.44543 9.46268 3.2139 9.41881 2.97203 9.41881C1.83057 9.41881 0.904785 10.347 0.904785 11.4914C0.904785 12.6361 1.83057 13.564 2.97203 13.564C4.10902 13.564 5.03067 12.6437 5.03859 11.5059L5.03928 4.16828C5.03928 4.07708 5.1044 3.99694 5.17055 3.98278L11.4133 2.98038C11.5156 2.95758 11.589 3.00318 11.6242 3.0315C11.6586 3.05983 11.7168 3.12304 11.7168 3.22771V7.81225C11.5012 7.73556 11.2696 7.69169 11.0278 7.69169C9.88629 7.69169 8.96051 8.61986 8.96051 9.76427C8.96051 10.909 9.88629 11.8369 11.0278 11.8369C12.1647 11.8369 13.0864 10.9166 13.0943 9.77878L13.095 2.07259C13.095 1.57828 12.8755 1.11609 12.4934 0.804517Z" fill="currentColor"></path></svg>
                                                        <span class="tag-txt">{{ tag.tag_name }}</span>
                                                    </a>
                                                </div>
                                                <div v-else-if="tag.tag_type === 'topic'" class="topic-tag">
                                                    <a :href="tag.jump_url || `https://search.bilibili.com/all?keyword=${encodeURIComponent(tag.tag_name)}`" target="_blank" :title="tag.tag_name" class="tag-link topic-link">
                                                        <svg width="16" height="16" viewBox="0 0 16 16" fill="none" xmlns="http://www.w3.org/2000/svg" class="tag-icon topic-tag-icon"><path fill-rule="evenodd" clip-rule="evenodd" d="M5.15142 1.70791C5.36429 1.56008 5.6567 1.61281 5.80453 1.82568L6.92003 3.432C7.26888 3.42615 7.62969 3.42286 8.00007 3.42286C8.3704 3.42286 8.73116 3.42615 9.07998 3.432L10.1955 1.82568C10.3433 1.61281 10.6357 1.56008 10.8486 1.70791C11.0615 1.85574 11.1142 2.14814 10.9664 2.36102L10.203 3.46026C10.9526 3.48536 11.6215 3.52013 12.1791 3.5552C13.4364 3.63429 14.4433 4.60659 14.5376 5.87199C14.5966 6.66359 14.648 7.66253 14.648 8.7412C14.648 9.82395 14.5962 10.8185 14.5369 11.6027C14.4427 12.8488 13.4594 13.8117 12.2205 13.903C11.156 13.9815 9.67595 14.0596 8.00007 14.0596C6.32435 14.0596 4.8444 13.9815 3.77995 13.903C2.54085 13.8117 1.55749 12.8486 1.46327 11.6024C1.40396 10.8179 1.35214 9.82325 1.35214 8.7412C1.35214 7.66322 1.40358 6.66415 1.46258 5.87228C1.55688 4.60679 2.56384 3.63427 3.82138 3.55518C4.3788 3.52012 5.04762 3.48536 5.79702 3.46027L5.03365 2.36102C4.88582 2.14814 4.93855 1.85574 5.15142 1.70791ZM8.00007 4.36139C6.36941 4.36139 4.92598 4.4261 3.88029 4.49186C3.08157 4.5421 2.45732 5.15291 2.39852 5.94202C2.34078 6.71684 2.29067 7.69194 2.29067 8.7412C2.29067 9.79434 2.34115 10.7648 2.39913 11.5316C2.45778 12.3074 3.06585 12.9093 3.84894 12.967C4.89619 13.0442 6.35249 13.121 8.00007 13.121C9.6478 13.121 11.1042 13.0442 12.1515 12.967C12.9345 12.9093 13.5424 12.3075 13.6011 11.5319C13.659 10.7654 13.7095 9.79506 13.7095 8.7412C13.7095 7.69122 13.6594 6.71625 13.6017 5.94173C13.5429 5.15277 12.9188 4.54211 12.1201 4.49188C11.0744 4.42611 9.63088 4.36139 8.00007 4.36139ZM4.55172 7.40615C4.55172 7.16699 4.74559 6.97312 4.98475 6.97312H6.52431L6.69171 5.74556C6.72402 5.5086 6.94231 5.3427 7.17928 5.37501C7.41624 5.40732 7.58214 5.62562 7.54983 5.86258L7.39839 6.97312H8.92735L9.09475 5.74556C9.12706 5.5086 9.34535 5.3427 9.58231 5.37501C9.81928 5.40732 9.98518 5.62562 9.95287 5.86258L9.80143 6.97312H10.8589C11.0981 6.97312 11.2919 7.16699 11.2919 7.40615C11.2919 7.64531 11.0981 7.83918 10.8589 7.83918H9.68333L9.43736 9.643H10.8589C11.0981 9.643 11.2919 9.83688 11.2919 10.076C11.2919 10.3152 11.0981 10.5091 10.8589 10.5091H9.31926L9.15184 11.7367C9.11953 11.9737 8.90124 12.1396 8.66428 12.1073C8.42731 12.075 8.26141 11.8567 8.29372 11.6197L8.44518 10.5091H6.91622L6.74881 11.7367C6.71649 11.9737 6.4982 12.1396 6.26124 12.1073C6.02427 12.075 5.85837 11.8567 5.89068 11.6197L6.04214 10.5091H4.98475C4.74559 10.5091 4.55172 10.3152 4.55172 10.076C4.55172 9.83688 4.74559 9.643 4.98475 9.643H6.16024L6.40621 7.83918H4.98475C4.74559 7.83918 4.55172 7.64531 4.55172 7.40615ZM8.56328 9.643L8.80925 7.83918H7.28029L7.03432 9.643H8.56328Z" fill="currentColor"></path></svg>
                                                        <span class="tag-txt">{{ tag.tag_name }}</span>
                                                    </a>
                                                </div>
                                                <div v-else class="ordinary-tag">
                                                    <a :href="`https://search.bilibili.com/all?keyword=${encodeURIComponent(tag.tag_name)}`" target="_blank" class="tag-link">
                                                        {{ tag.tag_name }}
                                                    </a>
                                                </div>
                                            </div>
                                        </div>
                                    </div>
                                </div>
                            </div>

                            <div class="flex flex-nowrap items-stretch gap-2 overflow-x-auto border-t border-gray-200/60 pt-3 dark:border-white/[0.07]">
                                <button type="button" @click="downloadVideo"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ t('video.downloadVideo') }}
                                </button>
                                <button type="button" @click="downloadDanmaku"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ t('video.downloadDanmaku') }}
                                </button>
                                <button type="button" @click="downloadCover"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ t('video.downloadCover') }}
                                </button>
                                <button type="button" @click="openDeleteModal"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-red-200 bg-white px-3 text-xs font-medium text-red-600 transition-colors hover:border-red-300 hover:bg-red-50 sm:text-sm dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300 dark:hover:border-red-500/50 dark:hover:bg-red-500/15">
                                    {{ t('video.deleteVideo') }}
                                </button>
                                <button type="button" @click="handleUpdateStats"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ t('video.updateStat') }}
                                </button>
                                <button type="button" @click="handleUpdateDanmaku"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ t('video.updateDanmaku') }}
                                </button>
                                <button type="button" @click="handleUpdateComments"
                                    class="inline-flex h-9 min-w-[84px] flex-1 items-center justify-center whitespace-nowrap rounded-lg border border-gray-200 bg-white px-3 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ t('video.updateComment') }}
                                </button>
                            </div>
                        </div>
                    </div>

            <!-- 评论：移动端评论页只显示评论；桌面/平板位于左列简介下方（归属左列纵向 flex） -->
            <div ref="commentsWrapRef" class="order-6 px-2 pb-4 md:px-0 md:pb-0"
                :class="mobileTab === 'intro' ? 'hidden md:block' : ''">
                <VideoComments v-if="videoInfo && videoInfo.id" :video-id="videoInfo.id" :upper-id="videoInfo.upper_id"
                    :hide-header="isMobileView" @total="commentTotal = $event" />
            </div>
            </div>

            <!-- 第21项：侧栏 = 分P列表（紧凑平铺） + 播放清单；移动端放在简介下方，评论页隐藏 -->
            <div ref="rightColRef" class="order-5 mb-3 flex w-full flex-col gap-3 px-3 md:col-start-2 md:row-start-2 md:mb-0 md:w-64 md:shrink-0 md:self-start md:px-0 lg:w-72"
                :class="mobileTab === 'comments' ? 'hidden md:flex' : 'flex'"
                v-if="videoInfo && ((videoInfo.video_parts && videoInfo.video_parts.length > 1) || playlist.length > 0)">
                    <!-- 多 P 选集：平铺列表但限制卡片高度，避免占用播放清单空间 -->
                    <div v-if="videoInfo.video_parts && videoInfo.video_parts.length > 1"
                        class="bg-white/90 backdrop-blur-sm rounded-xl shadow-lg border border-gray-200/50 p-3 dark:border-white/[0.08] dark:bg-zinc-900/90 dark:shadow-lg dark:shadow-black/30">
                        <h3 class="mb-2 flex items-center text-sm font-semibold text-gray-800 dark:text-zinc-100">
                            <span class="mr-2 h-2 w-2 rounded-full bg-gradient-to-r from-pink-500 to-purple-600"></span>
                            {{ t('video.videoParts') }}
                            <span class="ml-1.5 text-xs font-normal text-gray-500 dark:text-zinc-400">
                                ({{ videoInfo.video_parts.findIndex(part => part.id === currentPart?.id) + 1 }}/{{ videoInfo.video_parts.length }})
                            </span>
                        </h3>
                        <div class="max-h-28 space-y-1 overflow-y-auto pr-1 custom-scrollbar">
                            <button v-for="part in videoInfo.video_parts" :key="part.id" @click="playPart(part.id)"
                                class="w-full rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors"
                                :class="{
                                    'bg-gradient-to-r from-pink-500 to-purple-600 text-white shadow-sm': currentPart?.id === part.id && part.downloaded,
                                    'bg-gray-50 text-gray-700 hover:bg-gray-100 dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:bg-zinc-700/70': currentPart?.id !== part.id && part.downloaded,
                                    'bg-gray-100 text-gray-500 cursor-not-allowed dark:bg-zinc-800/40 dark:text-zinc-500': !part.downloaded
                                }">
                                <div class="flex items-center justify-between gap-2">
                                    <span class="truncate font-medium">{{ part.title }}</span>
                                    <span v-if="currentPart?.id === part.id" class="h-1.5 w-1.5 flex-shrink-0 rounded-full bg-current"></span>
                                </div>
                            </button>
                        </div>
                    </div>

                    <!-- 同收藏夹播放清单（平铺展示：不设内嵌滚轮，随页面滚动自动加载；
                         起点=当前视频前 2 条；封面+标题+UP主，播放量/弹幕以图标标识，不显示总数） -->
                    <div v-if="playlist.length > 0"
                        class="bg-white/90 backdrop-blur-sm rounded-xl shadow-lg border border-gray-200/50 p-3 dark:border-white/[0.08] dark:bg-zinc-900/90 dark:shadow-lg dark:shadow-black/30">
                        <h3 class="text-lg font-semibold mb-2 text-gray-800 flex items-center dark:text-zinc-100">
                            <span class="w-2 h-2 bg-gradient-to-r from-amber-400 to-orange-500 rounded-full mr-2"></span>
                            {{ t('video.playlist') }}
                            <span class="ml-1.5 text-xs font-normal text-gray-400 dark:text-zinc-500">{{ playlistSourceLabel }}</span>
                        </h3>
                        <div ref="playlistListRef" class="space-y-2">
                            <button v-for="item in displayedPlaylist" :key="item.id"
                                :data-active="item.id === currentVideoId ? 'true' : 'false'"
                                @click="onPlaylistItemClick(item.id)"
                                class="w-full flex gap-2.5 p-1.5 rounded-lg transition-all duration-200 text-left"
                                :class="item.id === currentVideoId
                                    ? 'bg-amber-50 ring-1 ring-amber-300 shadow-sm dark:bg-amber-500/10 dark:ring-amber-500/40'
                                    : 'hover:bg-gray-50 dark:hover:bg-zinc-800/75'">
                                <!-- 封面（右下角时长角标，照搬B站样式） -->
                                <div class="relative w-[112px] flex-shrink-0">
                                    <div class="w-full aspect-video rounded-md overflow-hidden bg-gray-100 dark:border dark:border-white/[0.08] dark:bg-zinc-800">
                                        <img v-if="item.cover_image_url || item.cover" :src="item.cover_image_url || item.cover"
                                            loading="lazy" class="w-full h-full object-cover" alt="">
                                        <div v-else class="w-full h-full flex items-center justify-center text-gray-300 text-xs">{{ t('video.noCover') }}</div>
                                    </div>
                                    <span class="absolute bottom-1 right-1 px-1 rounded bg-black/70 text-white text-[10px] leading-4 font-medium">
                                        {{ formatDuration(item.duration) }}
                                    </span>
                                </div>
                                <!-- 标题 + UP主 + 播放量·弹幕（图标标识） -->
                                <div class="flex-1 min-w-0 flex flex-col justify-between py-0.5">
                                    <h4 class="text-[13px] font-medium text-gray-800 leading-snug line-clamp-2 dark:text-zinc-100"
                                        :class="item.id === currentVideoId ? 'text-amber-700 dark:text-amber-300' : ''">
                                        {{ item.title }}
                                    </h4>
                                    <div class="text-[11px] text-gray-500 space-y-0.5 dark:text-zinc-400">
                                        <div class="truncate">{{ item.upper_name ?? '-' }}</div>
                                        <div class="flex items-center gap-2.5">
                                            <span class="inline-flex items-center gap-1 tabular-nums" :title="t('video.viewCount')">
                                                <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
                                                    <rect x="3" y="5" width="18" height="14" rx="2"></rect>
                                                    <path d="M10 9l5 3-5 3V9z" fill="currentColor" stroke="none"></path>
                                                </svg>
                                                <span :title="fullCountText(item.view)">{{ formatViewCount(item.view) }}</span>
                                            </span>
                                            <span class="inline-flex items-center gap-1 tabular-nums" :title="t('video.danmakuCount')">
                                                <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
                                                    <path stroke-linecap="round" stroke-linejoin="round" d="M20 12a7 7 0 01-7 7H8l-3 2 1-4.5A7 7 0 1120 12z"></path>
                                                </svg>
                                                <span :title="fullCountText(item.danmaku_count)">{{ formatViewCount(item.danmaku_count) }}</span>
                                            </span>
                                        </div>
                                    </div>
                                </div>
                            </button>
                            <!-- 随页面滚动自动加载（到底自动追加） -->
                            <div v-if="hasMorePlaylistItems"
                                class="text-center text-xs text-gray-400 py-2">
                                {{ t('video.playlistLoading') }}
                            </div>
                        </div>
                    </div>
            </div>
        </div>

        <div v-if="notfound" class="text-center py-16">
            <div class="text-3xl font-semibold text-gray-700 mb-2">{{ t('video.videoNotFound') }}</div>
            <div class="text-gray-500">{{ t('video.videoNotFoundDescription') }}</div>
            <RouterLink to="/"
                class="inline-block mt-6 px-6 py-3 bg-gradient-to-r from-pink-500 to-purple-600 text-white rounded-lg hover:from-pink-600 hover:to-purple-700 transition-all duration-300 shadow-lg hover:shadow-xl">
                {{ t('video.backToHome') }}
            </RouterLink>
        </div>

        <div class="m-4 relative"> <transition 
                enter-active-class="transition duration-300 ease-out"
                enter-from-class="translate-y-10 opacity-0"
                enter-to-class="translate-y-0 opacity-100"
                leave-active-class="transition duration-200 ease-in"
                leave-from-class="translate-y-0 opacity-100"
                leave-to-class="translate-y-10 opacity-0"
            >
                <button 
                    v-if="showBackToTop" 
                    @click="scrollToTop"
                    class="fixed bottom-20 right-4 z-50 p-3 bg-white border border-gray-200 rounded-full shadow-lg hover:shadow-xl hover:bg-gray-50 transition-all group dark:border-white/[0.12] dark:bg-zinc-900 dark:shadow-2xl dark:shadow-black/40 dark:hover:bg-zinc-800/75 sm:right-6"
                    :aria-label="t('common.backToTop')"
                >
                    <svg xmlns="http://www.w3.org/2000/svg" class="h-6 w-6 text-gray-500 group-hover:text-pink-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 10l7-7m0 0l7 7m-7-7v18" />
                    </svg>
                </button>
            </transition>
        </div>

        <BaseModal :model-value="showDeleteModal" max-width-class="max-w-md" @update:model-value="onDeleteModalChange">
            <h3 class="text-lg font-semibold text-gray-900 dark:text-zinc-100">{{ t('video.deleteVideoTitle') }}</h3>
            <p class="mt-2 text-sm text-gray-600 dark:text-zinc-300">
                {{ t('video.deleteVideoDescription') }}
            </p>

            <div class="mt-4 space-y-3">
                <label class="flex items-start gap-2 cursor-pointer">
                    <input type="checkbox" class="mt-0.5" v-model="deletePermanent" @change="onPermanentChange" />
                    <span class="text-sm text-gray-700 dark:text-zinc-300">
                        {{ t('video.deletePermanentLabel') }}
                    </span>
                </label>

                <label class="flex items-start gap-2 cursor-pointer">
                    <input type="checkbox" class="mt-0.5" v-model="deleteAndRequeue" :disabled="deletePermanent" />
                    <span class="text-sm text-gray-700 dark:text-zinc-300" :class="{ 'opacity-50': deletePermanent }">
                        {{ t('video.deleteRequeueLabel') }}
                    </span>
                </label>
            </div>

            <div class="mt-5 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                <button type="button" class="inline-flex h-10 items-center justify-center rounded-lg border border-gray-200 px-4 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 dark:border-white/[0.12] dark:bg-zinc-700/40 dark:text-zinc-200 dark:hover:bg-zinc-700/70"
                    :disabled="deletingVideo" @click="closeDeleteModal">
                    {{ t('video.deleteCancel') }}
                </button>
                <button type="button" class="inline-flex h-10 items-center justify-center rounded-lg bg-red-600 px-4 text-sm font-medium text-white transition-colors hover:bg-red-700 disabled:opacity-60"
                    :disabled="deletingVideo" @click="confirmDeleteVideo">
                    {{ deletingVideo ? t('video.deleting') : t('video.deleteConfirm') }}
                </button>
            </div>
        </BaseModal>
    </div>
</template>

<script lang="ts" setup>
import { computed, onMounted, ref, nextTick, onUnmounted, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useToast } from '@/composables/toast';
import { useI18n } from 'vue-i18n';
import { formatTimestamp, formatViewCount } from '../lib/helper';
import { getPrefetchedPlayback, putPrefetchedPlayback, updatePrefetchedDanmaku, removePrefetchedPlayback, clearPrefetchedPlayback, warmupVideoStream, type PrefetchedPlayback } from '../lib/videoPrefetch';
import Player from '../components/Player.vue';
import Breadcrumbs from '../components/Breadcrumbs.vue';
import BaseModal from '@/components/BaseModal.vue';
import type { FavVideo, Video, VideoPartType } from '@/api/fav';
import { getFavVideos } from '@/api/fav';
import { getSubscriptionDetail } from '@/api/subscription';
import { getVideoDanmaku, getVideoInfo, getVideoTags, getProgressPlaylist, triggerUpdateDanmaku, triggerUpdateComments, triggerUpdateStats, deleteVideo } from '@/api/video';
import VideoComments from '@/components/VideoComments.vue';

const { t } = useI18n();
const toast = useToast();
const playerRef = ref()
const playerContainer = ref<HTMLDivElement | null>(null)

const route = useRoute()

const readRouteVideoId = (): string => {
    if (route.name === 'subscription-video-id' || route.name === 'favlist-video-id') {
        return String(route.params.video_id ?? '');
    }
    return String(route.params.id ?? '');
}
const videoId = ref(readRouteVideoId())

const breadcrumbItems = computed(() => {
    if (route.name == "subscription-video-id") {
        let subscriptionId = route.params.id
        return [
            { text: t('navigation.home'), to: '/' },
            { text: videoInfo.value?.subscriptions?.[0]?.name ?? t('video.loading'), to: '/subscription/' + subscriptionId },
            { text: videoInfo.value?.title ?? t('video.loading') }
        ]
    } else if (route.name == "favlist-video-id") {
        let favId = route.params.id as string
        let title = t('video.favorite')
        let fav = videoInfo.value?.favorite?.find(fav => fav.id == parseInt(favId))
        if (fav) {
            title = fav.title
        } else {
            let subscription = videoInfo.value?.subscriptions?.find(sub => -sub.id == parseInt(favId))
            if (subscription) {
                title = subscription.name
            }
        }
        return [
            { text: t('navigation.home'), to: '/' },
            { text: title, to: '/fav/' + favId },
            { text: videoInfo.value?.title ?? t('video.loading') }
        ]
    } else {
        if (videoInfo.value?.favorite && videoInfo.value?.favorite?.length > 0) {
            return [
                { text: t('navigation.home'), to: '/' },
                { text: (videoInfo.value?.favorite?.[0]?.title ?? t('video.favorite')), to: '/fav/' + (videoInfo.value?.favorite?.[0]?.id ?? '') },
                { text: videoInfo.value?.title ?? t('video.loading') }
            ]
        } else if (videoInfo.value?.subscriptions && videoInfo.value?.subscriptions?.length > 0) {
            return [
                { text: t('navigation.home'), to: '/' },
                { text: (videoInfo.value?.subscriptions?.[0]?.name ?? t('video.favorite')), to: '/subscription/' + (videoInfo.value?.subscriptions?.[0]?.id ?? '') },
                { text: videoInfo.value?.title ?? t('video.loading') }
            ]
        } else {
            return [
                { text: t('navigation.home'), to: '/' },
                { text: videoInfo.value?.title ?? t('video.loading') }
            ]
        }

    }
})

const bilibiliUrl = (video: Video) => {
    if (video.type === 12) {
        return `https://www.bilibili.com/audio/au${video.id}`
    }
    return `https://www.bilibili.com/video/${video.bvid}`
}

const upperSpaceUrl = (mid: number) => {
    return `https://space.bilibili.com/${mid}`
}

const openUpperSpace = (mid: number) => {
    window.open(upperSpaceUrl(mid), '_blank')
}

const downloadFile = (url: string, name: string) => {
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
}

const getMediaExtension = (url: string) => {
    const ext = url.split('.').pop()?.split('?')[0]
    return ext || 'mp4'
}

const downloadVideo = () => {
    const parts = videoInfo.value?.video_parts
    if (parts) {
        for (let i in parts) {
            const part = parts[i]
            const url = part.url
            if (url) {
                downloadFile(url, part.title + '.' + getMediaExtension(url))
            }
        }
    }
    console.log('Download video clicked for:', videoInfo.value?.bvid)
}

const downloadDanmaku = () => {
    const parts = videoInfo.value?.video_parts
    if (parts) {
        for (let i in parts) {
            const part = parts[i]
            const partId = part.id
            getVideoDanmaku(partId).then((danmaku: any[]) => {
                if (danmaku) {
                    danmaku.sort((a: any, b: any) => a.time - b.time)
                    const json = JSON.stringify(danmaku)
                    const file = new File([json], part.title + ".json", { type: "application/json" })
                    const url = URL.createObjectURL(file)
                    downloadFile(url, part.title + ".json")
                }
            })
        }
    }
    console.log('Download danmaku clicked for:', videoInfo.value?.bvid)
}

const downloadCover = () => {
    const coverURL = videoInfo.value?.cover_info?.image_url
    if (coverURL) {
        downloadFile(coverURL, videoInfo.value?.title + ".jpg")
    }
    console.log('Download cover clicked for:', videoInfo.value?.bvid)
}

const showNotification = (msg: string) => {
    if (!msg) return;
    toast.info(msg);
};

const handleUpdateDanmaku = async () => {
    if (!videoInfo.value?.id) return;
    try {
        const res = await triggerUpdateDanmaku(videoInfo.value.id);
        if (res && res.code === 0) {
            showNotification(res.message || t('video.updateDanmakuQueued'));
        } else {
            showNotification(res?.message || t('video.updateDanmakuFailed'));
        }
    } catch (e) {
        showNotification(t('video.networkError'));
    }
};

const handleUpdateComments = async () => {
    if (!videoInfo.value?.id) return;
    try {
        const res = await triggerUpdateComments(videoInfo.value.id);
        if (res && res.code === 0) {
            showNotification(res.message || t('video.updateCommentsQueued'));
        } else {
            showNotification(res?.message || t('video.updateCommentsFailed'));
        }
    } catch (e) {
        showNotification(t('video.networkError'));
    }
};

const handleUpdateStats = async () => {
    if (!videoInfo.value?.id) return;
    try {
        const res = await triggerUpdateStats(videoInfo.value.id);
        if (res && res.code === 0) {
            showNotification(res.message || t('video.updateStatsQueued'));
        } else {
            showNotification(res?.message || t('video.updateStatsFailed'));
        }
    } catch (e) {
        showNotification(t('video.networkError'));
    }
};

const videoInfo = ref<Video | null>()
const isAudioVideo = computed(() => Number(videoInfo.value?.type) === 12)
const notfound = ref(false)

const currentPart = ref<VideoPartType | null>(null)

const danmaku = ref<any[]>([])
const showDeleteModal = ref(false)
const deletePermanent = ref(false)
const deleteAndRequeue = ref(false)
const deletingVideo = ref(false)

const onPlayerReady = () => {
    playPart(videoInfo.value?.video_parts?.[0]?.id ?? 0)
}

// ===== 自动连播：下一个目标预取（剩余 <=15s 或短视频过半）+ 媒体流温和预热 =====
const PREFETCH_REMAINING_SEC = 15
const PREFETCH_SHORT_VIDEO_SEC = 30
const isPlayerPlaying = ref(false)
const isPlayerBuffering = ref(false)
let prefetchAbort: AbortController | null = null
let prefetchAttemptKey = ''
let activeNextSwitchAbort: AbortController | null = null
let activeRouteLoadAbort: AbortController | null = null
let pendingSyncSwitch: { videoId: number; detail: Video; part: VideoPartType; danmaku: any[] | null } | null = null
let playbackEpoch = 0
let plannedNextVideoId: number | null = null

type NextPlaybackTarget =
    | { kind: 'part'; key: string; detail: Video; part: VideoPartType }
    | { kind: 'video'; key: string; next: FavVideo }

const fullCountText = (value?: number | string | null): string => Number(value ?? 0).toLocaleString()

const videoMetaText = computed(() => {
    const info = videoInfo.value
    if (!info) return ''
    return `${t('video.viewCount')} ${fullCountText(info.view)} · ${t('video.danmakuCount')} ${fullCountText(info.danmaku_count)} · ${t('video.publishTime')} ${formatTimestamp(info.pubtime, 'yyyy-mm-dd hh:ii:ss')}`
})

const cancelPrefetch = () => {
    if (prefetchAbort) {
        prefetchAbort.abort()
        prefetchAbort = null
    }
}
const resetPrefetchState = () => {
    cancelPrefetch()
    prefetchAttemptKey = ''
}
const cancelNextSwitchFetch = () => {
    if (activeNextSwitchAbort) {
        activeNextSwitchAbort.abort()
        activeNextSwitchAbort = null
    }
}
const cancelRouteLoad = () => {
    if (activeRouteLoadAbort) {
        activeRouteLoadAbort.abort()
        activeRouteLoadAbort = null
    }
}
const useCompatiblePlaybackSource = () => {
    const isSmallScreen = document.documentElement.clientWidth < 768
    const isMobileDevice = /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent)
        || (navigator.userAgent.includes('Mac') && navigator.maxTouchPoints > 0)
    return isSmallScreen || isMobileDevice
}
const playbackUrlForPart = (part?: VideoPartType | null): string => {
    if (!part) return ''
    if (useCompatiblePlaybackSource() && part.mobile_url) return part.mobile_url
    return part.url || ''
}

const nextPartTarget = (): NextPlaybackTarget | null => {
    const detail = videoInfo.value
    if (!detail) return null
    const parts = detail.video_parts ?? []
    const idx = parts.findIndex(p => p.id === currentPart.value?.id)
    if (idx < 0 || idx + 1 >= parts.length) return null
    const part = parts[idx + 1]
    return { kind: 'part', key: `part:${detail.id}:${part.id}`, detail, part }
}
const nextPlaylistTarget = (): NextPlaybackTarget | null => {
    const next = nextPlaylistVideo()
    if (!next) return null
    return { kind: 'video', key: `video:${next.id}`, next }
}
const resolvePrefetchTarget = (): NextPlaybackTarget | null =>
    nextPartTarget() ?? (autoPlayNext.value ? nextPlaylistTarget() : null)

const preparePrefetchTarget = async (target: NextPlaybackTarget, signal: AbortSignal): Promise<PrefetchedPlayback | null> => {
    let detail: Video
    let part: VideoPartType
    if (target.kind === 'part') {
        detail = target.detail
        part = target.part
    } else {
        const fetched = await getVideoInfo(target.next.id, { signal })
        if (!fetched || signal.aborted) return null
        detail = fetched
        const parts = fetched.video_parts ?? []
        part = parts.find((p) => p.downloaded !== false && p.url) ?? parts[0]
        if (!part) return null
    }
    const playUrl = playbackUrlForPart(part)
    if (!playUrl || signal.aborted) return null
    const entry: PrefetchedPlayback = {
        key: target.key,
        videoId: Number(detail.id),
        partId: Number(part.id),
        detail,
        part,
        playUrl,
        mobileUrl: part.mobile_url,
        danmaku: null,
        danmakuPromise: null,
        createdAt: Date.now(),
    }
    putPrefetchedPlayback(entry)
    // 弹幕在后台回填缓存；ended 命中时若仍未完成则沿用该 Promise 异步更新播放器
    entry.danmakuPromise = getVideoDanmaku(part.id)
        .then((list) => {
            const safeList = Array.isArray(list) ? list : []
            // 即使预热已被中止，也保留结果供已切到该目标的播放器回填（缓存条目被移除时自动 no-op）
            updatePrefetchedDanmaku(target.key, safeList)
            return safeList
        })
        .catch(() => null)
    // 温和预热媒体流（桌面端附加离屏 video 首段缓冲），不阻塞 ended 同步切源
    warmupVideoStream(playUrl, signal)
    return entry
}
const prefetchNextVideo = async () => {
    if (!autoPlayNext.value || !isPlayerPlaying.value || isPlayerBuffering.value || document.hidden) return
    const target = resolvePrefetchTarget()
    if (!target || prefetchAttemptKey === target.key || getPrefetchedPlayback(target.key)) return
    const connection = (navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } }).connection
    if (connection?.saveData || connection?.effectiveType === 'slow-2g' || connection?.effectiveType === '2g') return
    cancelPrefetch()
    prefetchAttemptKey = target.key
    const controller = new AbortController()
    prefetchAbort = controller
    try {
        await preparePrefetchTarget(target, controller.signal)
    } catch (error) {
        if ((error as { name?: string })?.name !== 'AbortError') {
            console.debug('预加载下一视频失败（忽略）', error)
        }
    }
}
const onPlayerTimeUpdate = (currentTime: number, duration: number) => {
    if (!autoPlayNext.value || !Number.isFinite(duration) || duration <= 0) return
    if (!isPlayerPlaying.value || isPlayerBuffering.value || document.hidden) return
    const remaining = duration - currentTime
    const shouldPrefetch = duration < PREFETCH_SHORT_VIDEO_SEC
        ? currentTime >= duration / 2
        : remaining <= PREFETCH_REMAINING_SEC
    if (!shouldPrefetch) return
    void prefetchNextVideo()
}
const onPlayerPlaying = () => {
    isPlayerPlaying.value = true
    isPlayerBuffering.value = false
}
const onPlayerWaiting = () => {
    isPlayerPlaying.value = false
    isPlayerBuffering.value = true
}
const onPlayerPaused = () => {
    isPlayerPlaying.value = false
}

const attachDanmakuForPart = (partId: number, token: number, cached?: PrefetchedPlayback | null) => {
    if (cached?.danmaku) return
    const pending = cached?.danmakuPromise ?? getVideoDanmaku(partId).catch(() => null)
    void pending.then((list) => {
        if (token !== playbackEpoch || currentPart.value?.id !== partId) return
        const safeList = Array.isArray(list) ? list : []
        danmaku.value = safeList
        playerRef.value?.updateDanmaku?.(safeList)
    })
}

/** 切换分P：复用现有播放器实例，命中预取时同步切源并立即 play()，弹幕异步补全 */
const switchToPart = (part: VideoPartType, options?: { fromAutoPlay?: boolean }) => {
    const detail = videoInfo.value
    if (!detail || !playerRef.value) return
    const key = `part:${detail.id}:${part.id}`
    const cached = getPrefetchedPlayback(key)
    cancelPrefetch()
    if (!options?.fromAutoPlay) cancelNextSwitchFetch()
    resetPrefetchState()
    plannedNextVideoId = null
    playbackEpoch += 1
    const token = playbackEpoch
    const list = cached?.danmaku ?? []
    currentPart.value = part
    danmaku.value = list
    isPlayerPlaying.value = false
    playerRef.value.switchVideo({
        url: cached?.playUrl ?? part.url,
        mobileUrl: cached ? undefined : part.mobile_url,
        danmaku: list,
    })
    removePrefetchedPlayback(key)
    clearPrefetchedPlayback()
    attachDanmakuForPart(part.id, token, cached)
}

const playPart = (partId: number) => {
    const part = videoInfo.value?.video_parts?.find(p => p.id === partId)
    if (!part) return
    pendingSyncSwitch = null
    switchToPart(part)
}

const currentPartIndex = computed(() => {
    const parts = videoInfo.value?.video_parts ?? []
    return parts.findIndex(p => p.id === currentPart.value?.id)
})
const hasMultiParts = computed(() => (videoInfo.value?.video_parts?.length ?? 0) > 1)
const canPlayPrevPart = computed(() => currentPartIndex.value > 0)
const canPlayNextPart = computed(() => {
    const len = videoInfo.value?.video_parts?.length ?? 0
    return currentPartIndex.value >= 0 && currentPartIndex.value + 1 < len
})
const playPrevPart = () => {
    const parts = videoInfo.value?.video_parts ?? []
    if (canPlayPrevPart.value) playPart(parts[currentPartIndex.value - 1].id)
}
const playNextPart = () => {
    const parts = videoInfo.value?.video_parts ?? []
    if (canPlayNextPart.value) playPart(parts[currentPartIndex.value + 1].id)
}
const scrollToPlaylist = () => {
    if (!rightColRef.value) return
    if (isMobileView.value && mobileTab.value !== 'intro') {
        mobileTab.value = 'intro'
        nextTick(() => rightColRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' }))
        return
    }
    rightColRef.value.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

// ============================================================================
// 第21项：同收藏夹连播 + 播放清单侧栏
// ============================================================================
// 设计红线（docs/optimization-round2.md 第三批）：
//   1. 分P连播优先：ended → ① 下一分P → ② 收藏夹清单下一项（需开启连播）→ ③ 停止；
//   2. 单一连播开关 + 胶囊标签显示当前连播范围（不出现两个开关）；
//   3. 播放清单：分P列表置顶固定，收藏夹清单在下方分组展示，当前项高亮并自动滚动到可视区；
//   4. 用户手动暂停/停止后不自动续播（仅响应播放器 ended 事件）。
const router = useRouter()
// 连播开关持久化到 localStorage：切换视频（组件可能被重建）后自动连播不再被错误关闭
const AUTOPLAY_STORAGE_KEY = 'mybili_autoplay_next'
const autoPlayNext = ref(localStorage.getItem(AUTOPLAY_STORAGE_KEY) === '1')
const PLAY_ORDER_STORAGE_KEY = 'mybili_play_order'
const playOrder = ref<'sequential' | 'shuffle'>(localStorage.getItem(PLAY_ORDER_STORAGE_KEY) === 'shuffle' ? 'shuffle' : 'sequential')
const playOrderLabel = computed(() => (playOrder.value === 'shuffle' ? t('video.playOrderShuffle') : t('video.playOrderSequential')))
const togglePlayOrder = () => {
    playOrder.value = playOrder.value === 'shuffle' ? 'sequential' : 'shuffle'
}
watch(autoPlayNext, (value) => {
    localStorage.setItem(AUTOPLAY_STORAGE_KEY, value ? '1' : '0')
    if (!value) {
        // 关闭连播：立即中止下一目标预取/预热并释放引用
        cancelPrefetch()
        resetPrefetchState()
    }
})
watch(playOrder, (value) => {
    localStorage.setItem(PLAY_ORDER_STORAGE_KEY, value)
    // 顺序/随机切换后下一目标改变：清理计划目标并重新预取
    plannedNextVideoId = null
    resetPrefetchState()
})
const playlist = ref<FavVideo[]>([])        // 当前入口上下文的播放清单（隐藏已失效）
// 是否存在右侧栏（多分P或播放清单）：无侧栏时网格改为单列，避免右侧留出 16rem 空白
const hasSidebar = computed(() => (videoInfo.value?.video_parts?.length ?? 0) > 1 || playlist.value.length > 0)
const playlistAnchorPending = ref(true)      // 新清单加载后首次默认定位到当前视频前 2 条
const playlistFavId = ref<string>('')    // 清单所属收藏夹 ID
type PlaylistContext = 'fav' | 'subscription' | 'progress'
const playlistContext = computed<PlaylistContext>(() => {
    if (route.name === 'favlist-video-id') return 'fav'
    if (route.name === 'subscription-video-id') return 'subscription'
    return 'progress'
})
const playlistSourceLabel = computed(() => {
    if (playlistContext.value === 'subscription') return t('video.playlistSourceSubscription')
    if (playlistContext.value === 'progress') return t('video.playlistSourceProgress')
    return t('video.playlistSourceFav')
})
const autoplayContextLabel = computed(() => {
    if (playlistContext.value === 'subscription') return t('video.autoplaySubscription')
    if (playlistContext.value === 'progress') return t('video.autoplayProgress')
    return t('video.autoplayFav')
})
const titleHeaderRef = ref<HTMLElement | null>(null)
const descCardRef = ref<HTMLElement | null>(null)
const commentsWrapRef = ref<HTMLElement | null>(null)
const rightColRef = ref<HTMLElement | null>(null)
const playlistListRef = ref<HTMLElement | null>(null)
let alignObserver: ResizeObserver | null = null
let fillTimer: number | null = null

// ===== 移动端 B 站样式布局状态（<768px 手机为 B 站样式；>=768 平板/PC 保持双栏） =====
const isMobileView = ref(window.innerWidth < 768)
const mobileTab = ref<'intro' | 'comments'>('intro')
const commentTotal = ref(0)
const introExpanded = ref(false)
const onViewportResize = () => {
    isMobileView.value = window.innerWidth < 768
}

/** 进入页面/切集后：移动端回到页面顶部；桌面/平板使标题与浏览器窗口顶部齐平。 */
const scrollTitleToTop = () => {
    nextTick(() => {
        if (isMobileView.value) {
            window.scrollTo({ top: 0, behavior: 'auto' })
            return
        }
        const el = titleHeaderRef.value
        if (!el) return
        window.scrollTo({ top: el.getBoundingClientRect().top + window.scrollY, behavior: 'auto' })
    })
}

/** 当前视频 ID（路由参数驱动，确保清单点击后高亮立即更新） */
const currentVideoId = computed(() => parseInt(videoId.value as string))
/** 收藏夹清单当前索引（-1 表示不在清单中） */
const playlistIndex = computed(() => {
    const id = currentVideoId.value
    return playlist.value.findIndex(v => v.id === id)
})

/** 胶囊标签：显示当前连播范围（分P优先于入口清单） */
const autoPlayScopeLabel = computed(() => {
    if (!autoPlayNext.value) return t('video.autoplayOff')
    const parts = videoInfo.value?.video_parts ?? []
    const idx = parts.findIndex(p => p.id === currentPart.value?.id)
    if (parts.length > 1 && idx >= 0 && idx < parts.length - 1) {
        return t('video.autoplayPart', { current: idx + 1, total: parts.length })
    }
    if (playlist.value.length > 1 && playlistIndex.value >= 0 && (playOrder.value === 'shuffle' || playlistIndex.value < playlist.value.length - 1)) {
        return autoplayContextLabel.value
    }
    return t('video.autoplayIdle')
})

/** 收藏夹上下文：按收藏夹内部排序加载（隐藏已失效视频）。 */
const fetchFavPlaylist = (favId: number) => {
    getFavVideos(favId).then((list) => {
        playlist.value = (list ?? []).filter((v: any) => v?.invalid !== 1)
        resetPlaylistWindow()
    })
}

/** 订阅上下文：按订阅详情内部排序加载（pubtime DESC），侧栏显示连播清单。 */
const fetchSubscriptionPlaylist = (subId: number) => {
    getSubscriptionDetail(subId).then((detail) => {
        const list: FavVideo[] = ((detail?.videos ?? []) as any[])
            .filter((v) => v?.invalid !== 1)
            .map((v) => ({
                id: v.id,
                title: v.title,
                bvid: v.bvid ?? '',
                pubtime: v.pubtime ?? 0,
                fav_time: v.fav_time ?? 0,
                page: v.page ?? 1,
                video_downloaded_num: v.video_downloaded_num ?? 0,
                audio_downloaded_num: v.audio_downloaded_num ?? 0,
                frozen: v.frozen ?? 0,
                invalid: v.invalid ?? 0,
                cover: v.cover ?? '',
                cover_image_url: v.cover_info?.image_url ?? v.cover_image?.[0]?.image_url ?? null,
                created_at: v.created_at ?? '',
                duration: v.duration ?? 0,
                view: v.view ?? 0,
                upper_name: detail?.name ?? null,
                danmaku_count: v.danmaku_count ?? 0,
            }))
        playlist.value = list
        resetPlaylistWindow()
    }).catch(() => {
        playlist.value = []
        resetPlaylistWindow()
    })
}

/** 进度页上下文：按最近下载时间倒序加载已下载视频。 */
const fetchProgressPlaylist = () => {
    getProgressPlaylist()
        .then((list) => {
            playlist.value = (list ?? []).filter((v: any) => v?.invalid !== 1)
            resetPlaylistWindow()
        })
        .catch(() => {
            playlist.value = []
            resetPlaylistWindow()
        })
}

/** 自动连播范围完全由进入播放页的入口决定：
 *  - 收藏夹播放页 → 收藏夹内部排序
 *  - 订阅播放页 → 订阅内部排序
 *  - 进度页 / 直链 → 进度页最近下载顺序 */
const loadPlaylist = () => {
    playlistAnchorPending.value = true
    if (playlistContext.value === 'fav') {
        const favId = route.params.id as string
        playlistFavId.value = favId
        fetchFavPlaylist(parseInt(favId))
        return
    }
    if (playlistContext.value === 'subscription') {
        playlistFavId.value = ''
        fetchSubscriptionPlaylist(Number(route.params.id))
        return
    }
    playlistFavId.value = ''
    fetchProgressPlaylist()
}

/** 播放清单下一项（顺序：当前位置+1；随机：稳定返回同一计划目标，保证预取与 ended 命中一致） */
const nextPlaylistVideo = (): FavVideo | null => {
    const idx = playlistIndex.value
    if (idx < 0) return null
    if (playOrder.value === 'shuffle') {
        if (plannedNextVideoId !== null) {
            const planned = playlist.value.find(v => v.id === plannedNextVideoId)
            if (planned && planned.id !== currentVideoId.value) return planned
            plannedNextVideoId = null
        }
        const candidates = playlist.value.filter(v => v.id !== currentVideoId.value)
        if (candidates.length === 0) return null
        const pick = candidates[Math.floor(Math.random() * candidates.length)]
        plannedNextVideoId = pick.id
        return pick
    }
    if (idx + 1 >= playlist.value.length) return null
    return playlist.value[idx + 1]
}

/** 跳转到清单中的下一个视频（复用当前路由形态；自动连播使用 replace 保持历史干净） */
const navigateToVideo = (targetId: number, options?: { replace?: boolean }) => {
    let target = `/video/${targetId}`
    if (route.name === 'favlist-video-id') {
        target = `/fav/${route.params.id}/video/${targetId}`
    } else if (route.name === 'subscription-video-id') {
        target = `/subscription/${route.params.id}/video/${targetId}`
    }
    if (options?.replace) {
        void router.replace(target)
    } else {
        void router.push(target)
    }
}

const onPlaylistItemClick = (targetId: number) => {
    cancelPrefetch()
    cancelNextSwitchFetch()
    cancelRouteLoad()
    resetPrefetchState()
    clearPrefetchedPlayback()
    plannedNextVideoId = null
    pendingSyncSwitch = null
    navigateToVideo(targetId)
}

/** 同步切源完成后的路由/清单/标题收尾（播放器已在新源上开始播放） */
const applyPlaylistTarget = (detail: Video, part: VideoPartType, cached: PrefetchedPlayback | null) => {
    const targetVideoId = Number(detail.id)
    cancelPrefetch()
    cancelNextSwitchFetch()
    cancelRouteLoad()
    resetPrefetchState()
    plannedNextVideoId = null
    playbackEpoch += 1
    const token = playbackEpoch
    const list = cached?.danmaku ?? []
    // 标记：本次路由变化由同步切源驱动，route watcher 只做收尾，禁止重复请求/再次切源
    pendingSyncSwitch = { videoId: targetVideoId, detail, part, danmaku: cached?.danmaku ?? null }
    videoId.value = String(targetVideoId)
    videoInfo.value = detail
    currentPart.value = part
    danmaku.value = list
    isPlayerPlaying.value = false
    playerRef.value?.switchVideo({
        url: cached?.playUrl ?? part.url,
        mobileUrl: cached ? undefined : part.mobile_url,
        danmaku: list,
    })
    if (cached) removePrefetchedPlayback(cached.key)
    clearPrefetchedPlayback()
    attachDanmakuForPart(part.id, token, cached)
    navigateToVideo(targetVideoId, { replace: true })
    nextTick(() => {
        anchorPlaylistWindowToCurrent()
        setupAlignObserver()
        fillPlaylist()
        if (!document.fullscreenElement) scrollTitleToTop()
    })
}

/** 自动连播下一视频：命中预取则同步切源并立即 play()；未命中则异步拉取详情后切源回退 */
const startAutoPlayNextVideo = (next: FavVideo) => {
    const key = `video:${next.id}`
    const cached = getPrefetchedPlayback(key)
    if (cached && cached.detail && cached.videoId === Number(next.id)) {
        applyPlaylistTarget(cached.detail, cached.part, cached)
        return
    }
    cancelPrefetch()
    resetPrefetchState()
    cancelNextSwitchFetch()
    playbackEpoch += 1
    const token = playbackEpoch
    const controller = new AbortController()
    activeNextSwitchAbort = controller
    playerRef.value?.suppressControlsUntilPlaying?.()
    void getVideoInfo(next.id, { signal: controller.signal }).then((detail) => {
        if (!detail || controller.signal.aborted) return
        if (activeNextSwitchAbort === controller) activeNextSwitchAbort = null
        if (token !== playbackEpoch) return
        const parts = detail.video_parts ?? []
        const part = parts.find((p) => p.downloaded !== false && p.url) ?? parts[0]
        if (!part) {
            playerRef.value?.cancelPlaybackSuppression?.()
            return
        }
        applyPlaylistTarget(detail, part, null)
    }).catch((error) => {
        if ((error as { name?: string })?.name === 'AbortError') return
        if (activeNextSwitchAbort === controller) activeNextSwitchAbort = null
        playerRef.value?.cancelPlaybackSuppression?.()
        console.debug('自动连播加载下一视频失败（忽略）', error)
    })
}

/**
 * 播放结束状态机：① 下一分P → ② 清单下一项（需开启连播）→ ③ 停止。
 * 仅由播放器 ended 事件触发；用户手动暂停/停止不进入此流程。
 */
const onPlayerEnded = () => {
    isPlayerPlaying.value = false
    cancelPrefetch()
    // ① 分P连播（优先级最高，属同一视频的自然续播）
    const parts = videoInfo.value?.video_parts ?? []
    const idx = parts.findIndex(p => p.id === currentPart.value?.id)
    if (idx >= 0 && idx + 1 < parts.length) {
        playerRef.value?.suppressControlsUntilPlaying?.()
        switchToPart(parts[idx + 1], { fromAutoPlay: true })
        return
    }
    // ② 清单连播（需开启连播开关）
    if (!autoPlayNext.value) return
    const next = nextPlaylistVideo()
    if (next) {
        playerRef.value?.suppressControlsUntilPlaying?.()
        startAutoPlayNextVideo(next)
        return
    }
    // ③ 停止：播放器停留在重播界面
}

// ===== 播放清单：平铺展示 + 与左侧评论区高度对齐自动填充 =====
// 起点 = 当前视频前 2 条；DOM 增量渲染（数据在内存，切片零开销）。
const PLAYLIST_PAGE_SIZE = 30
const playlistDisplayCount = ref(PLAYLIST_PAGE_SIZE)
// 清单窗口起点只在「初始化」或「当前视频落出已渲染窗口」时调整；
// 在窗口内点击下一个视频时保持原起点与顺序不变，避免列表跳动/看似重排。
const playlistWindowStart = ref(0)
const displayedPlaylist = computed(() =>
    playlist.value.slice(playlistWindowStart.value, playlistWindowStart.value + playlistDisplayCount.value)
)
const hasMorePlaylistItems = computed(() =>
    playlistWindowStart.value + displayedPlaylist.value.length < playlist.value.length
)
// 播放页默认/切换视频时，清单窗口始终重新锚定到当前视频前 2 条开始
const anchorPlaylistWindowToCurrent = () => {
    const idx = playlistIndex.value
    playlistWindowStart.value = idx >= 0 ? Math.max(0, idx - 2) : 0
}

/**
 * 清单超前加载（v4·按用户规则简化）：
 *  核心规则 —— 列表底边始终保持在视口底部下方 5 条视频处：
 *    · 初始加载即自然达到"超前 60%"（1 屏 + 5 条 ≈ 1.6 屏内容）；
 *    · 鼠标滚轮下滑过程持续满足（滑一点补一点），全程无需等评论区到底；
 *  保底规则 —— 右列整体高度不低于左列（评论区），杜绝"左边有内容右边空"。
 *  单条高度实测（清单首条 offsetHeight+间距）；增量=差额+1 条余量，数量受控。
 */
const LEAD_ITEMS = 5
const itemHeightPx = (): number => {
    const el = playlistListRef.value?.querySelector('button') as HTMLElement | null
    return el ? el.offsetHeight + 8 /* space-y-2 间距 */ : 96
}

const fillPlaylist = () => {
    if (!hasMorePlaylistItems.value) return
    const list = playlistListRef.value
    const right = rightColRef.value
    if (!list || !right) return
    const itemH = itemHeightPx()

    // 规则1：列表底边 ≥ 视口底部 + 5 条（初始≈超前 60%，滚动中持续超前 5 条）
    const wantBottom = window.innerHeight + LEAD_ITEMS * itemH
    let add = Math.ceil((wantBottom - list.getBoundingClientRect().bottom) / itemH)

    // 规则2（保底）：桌面/平板右列覆盖左列高度（移动端右列在简介下方，无需与左列等高）
    const leftH = isMobileView.value
        ? 0
        : (playerContainer.value?.offsetHeight ?? 0)
            + (descCardRef.value?.offsetHeight ?? 0)
            + (commentsWrapRef.value?.offsetHeight ?? 0)
    if (leftH > right.scrollHeight) {
        add = Math.max(add, Math.ceil((leftH - right.scrollHeight) / itemH))
    }

    if (add > 0) {
        playlistDisplayCount.value += add + 1
    }
}

/** 滚动/尺寸变化时保持右列超前填充 */
const maybeLoadMorePlaylist = () => fillPlaylist()

/** 观察左列（播放器/简介/评论懒加载）与右列高度变化，实时补齐清单保持对齐 */
const setupAlignObserver = () => {
    alignObserver?.disconnect()
    if (typeof ResizeObserver === 'undefined') return
    alignObserver = new ResizeObserver(() => fillPlaylist())
    if (playerContainer.value) alignObserver.observe(playerContainer.value)
    if (descCardRef.value) alignObserver.observe(descCardRef.value)
    if (commentsWrapRef.value) alignObserver.observe(commentsWrapRef.value)
    if (rightColRef.value) alignObserver.observe(rightColRef.value)
}

/** 保底轮询：清单未渲染完时每 400ms 检查一次覆盖情况（漏事件兜底，开销可忽略） */
const startFillPolling = () => {
    stopFillPolling()
    fillTimer = window.setInterval(() => {
        if (hasMorePlaylistItems.value) {
            fillPlaylist()
        }
    }, 400)
}
const stopFillPolling = () => {
    if (fillTimer !== null) {
        window.clearInterval(fillTimer)
        fillTimer = null
    }
}

/** 重置清单窗口（默认起点=当前视频前 2 条）并立即按目标高度铺满 */
const resetPlaylistWindow = () => {
    anchorPlaylistWindowToCurrent()
    playlistDisplayCount.value = 6
    playlistAnchorPending.value = false
    nextTick(() => {
        setupAlignObserver()
        fillPlaylist()
    })
}

// 视频/清单异步数据（先后顺序任意）就绪后重建观察、铺满并开启保底轮询 ——
// 修复"清单先于模板渲染完成导致观察器挂在空 ref 上"的死角
watch([videoInfo, playlist], () => {
    if (playlistAnchorPending.value && playlist.value.length > 0) {
        resetPlaylistWindow()
    } else if (playlistIndex.value >= 0) {
        anchorPlaylistWindowToCurrent()
    }
    nextTick(() => {
        setupAlignObserver()
        fillPlaylist()
        startFillPolling()
    })
})

watch(mobileTab, () => {
    nextTick(() => {
        setupAlignObserver()
        fillPlaylist()
    })
})

/** 播放量格式化：由 lib/helper 的 formatViewCount 提供（中文 万/亿，英文 K/M/B，统一一位小数） */

/** 时长格式化（封面右下角角标：mm:ss 或 h:mm:ss） */
const formatDuration = (seconds: number | string | null | undefined): string => {
    const total = Math.max(0, Math.floor(Number(seconds ?? 0)))
    const h = Math.floor(total / 3600)
    const m = Math.floor((total % 3600) / 60)
    const s = total % 60
    const pad = (x: number) => String(x).padStart(2, '0')
    return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}

const openDeleteModal = () => {
    showDeleteModal.value = true
}

const closeDeleteModal = () => {
    if (deletingVideo.value) return
    showDeleteModal.value = false
}

const onDeleteModalChange = (value: boolean) => {
    if (value) showDeleteModal.value = true
    else closeDeleteModal()
}

const onPermanentChange = () => {
    if (deletePermanent.value) {
        deleteAndRequeue.value = false
    }
}

const confirmDeleteVideo = async () => {
    if (!videoInfo.value) return
    deletingVideo.value = true
    try {
        const res = await deleteVideo(Number(videoInfo.value.id), undefined, {
            permanent: deletePermanent.value,
            requeue: deleteAndRequeue.value,
        })
        if (res.code === 0) {
            toast.success(t('video.deleteSuccess'))
            showDeleteModal.value = false
        } else {
            toast.error(res.message ?? t('video.deleteFailed'))
        }
    } catch {
        toast.error(t('video.deleteFailed'))
    } finally {
        deletingVideo.value = false
    }
}

const showBackToTop = ref(false);

const handleScroll = () => {
    const scrollTop = window.scrollY || document.documentElement.scrollTop;
    showBackToTop.value = scrollTop > 600; 
};

const scrollToTop = () => {
    window.scrollTo({
        top: 0,
        behavior: 'smooth'
    });
};

const loadTags = async () => {
    if (!videoInfo.value?.id) return;
    try {
        const tagsData = await getVideoTags(videoInfo.value.id);
        videoInfo.value.tags = tagsData;
    } catch (e) {
        console.error('获取标签失败', e);
    }
};

watch(() => videoInfo.value?.id, (newId) => {
    if (newId) {
        loadTags();
    }
}, { immediate: true });

onMounted(() => {
    cancelRouteLoad()
    const controller = new AbortController()
    activeRouteLoadAbort = controller
    getVideoInfo(parseInt(videoId.value as string), { signal: controller.signal }).then((data) => {
        if (activeRouteLoadAbort === controller) activeRouteLoadAbort = null
        if (!data || controller.signal.aborted) return
        videoInfo.value = data
        // 数据渲染完成后：标题与窗口顶部齐平（此前在模板渲染前调用无效）
        scrollTitleToTop()
    }).catch((error) => {
        if (activeRouteLoadAbort === controller) activeRouteLoadAbort = null
        if ((error as { name?: string })?.name !== 'AbortError') {
            console.debug('加载视频详情失败', error)
        }
    })
    // 按进入入口加载自动连播清单
    loadPlaylist()
    window.addEventListener('scroll', handleScroll);
    // 清单平铺随页面滚动自动加载（超前填充）
    window.addEventListener('scroll', maybeLoadMorePlaylist);
    window.addEventListener('resize', onViewportResize);
    window.addEventListener('resize', maybeLoadMorePlaylist);
})

// 自动连播跳转时路由参数变化但组件被复用 —— 重新加载视频与首分P（覆盖收藏夹/订阅/进度页三种路由）
watch(() => [route.name as string, readRouteVideoId()] as const, (current, previous) => {
    const [currentName, newId] = current
    const [previousName, oldId] = previous
    if (!newId || (newId === oldId && currentName === previousName)) return
    videoId.value = newId
    mobileTab.value = 'intro'
    introExpanded.value = false
    commentTotal.value = 0
    isPlayerPlaying.value = false
    cancelNextSwitchFetch()
    const applied = pendingSyncSwitch
    pendingSyncSwitch = null
    if (applied && applied.videoId === Number(newId)) {
        // 同步切源已发生：只补齐状态与清单高亮，绝不再次 fetch / switchVideo
        videoInfo.value = applied.detail
        currentPart.value = applied.part
        danmaku.value = applied.danmaku ?? danmaku.value
        cancelRouteLoad()
        resetPrefetchState()
        if (currentName !== previousName) loadPlaylist()
        if (!playlistAnchorPending.value) {
            anchorPlaylistWindowToCurrent()
            nextTick(() => {
                setupAlignObserver()
                fillPlaylist()
            })
        }
        return
    }
    cancelPrefetch()
    resetPrefetchState()
    cancelRouteLoad()
    clearPrefetchedPlayback()
    plannedNextVideoId = null
    if (currentName !== previousName) {
        loadPlaylist()
    } else {
        // 同一清单内手动点击下一个视频：立即重锚清单窗口并刷新高亮
        anchorPlaylistWindowToCurrent()
        nextTick(() => {
            setupAlignObserver()
            fillPlaylist()
        })
    }
    const controller = new AbortController()
    activeRouteLoadAbort = controller
    getVideoInfo(parseInt(newId), { signal: controller.signal }).then((data) => {
        if (activeRouteLoadAbort === controller) activeRouteLoadAbort = null
        if (!data || controller.signal.aborted) return
        videoInfo.value = data
        playPart(data.video_parts?.[0]?.id ?? 0)
        if (!playlistAnchorPending.value) {
            anchorPlaylistWindowToCurrent()
            nextTick(() => {
                setupAlignObserver()
                fillPlaylist()
            })
        }
        scrollTitleToTop()
    }).catch((error) => {
        if (activeRouteLoadAbort === controller) activeRouteLoadAbort = null
        if ((error as { name?: string })?.name !== 'AbortError') {
            console.debug('加载视频详情失败', error)
        }
    })
})

onUnmounted(() => {
    cancelPrefetch()
    cancelNextSwitchFetch()
    cancelRouteLoad()
    resetPrefetchState()
    pendingSyncSwitch = null
    clearPrefetchedPlayback()
    window.removeEventListener('scroll', handleScroll);
    window.removeEventListener('scroll', maybeLoadMorePlaylist);
    window.removeEventListener('resize', onViewportResize);
    window.removeEventListener('resize', maybeLoadMorePlaylist);
    alignObserver?.disconnect();
    alignObserver = null;
    stopFillPolling();
})
</script>

<style scoped>
.custom-scrollbar {
    scrollbar-width: thin;
    scrollbar-color: #cbd5e1 #f1f5f9;
}

.custom-scrollbar::-webkit-scrollbar {
    width: 6px;
}

.custom-scrollbar::-webkit-scrollbar-track {
    background: #f1f5f9;
    border-radius: 3px;
}

.custom-scrollbar::-webkit-scrollbar-thumb {
    background: #cbd5e1;
    border-radius: 3px;
    transition: background-color 0.2s ease;
}

.custom-scrollbar::-webkit-scrollbar-thumb:hover {
    background: #94a3b8;
}

/* --- B站原生标签样式还原 --- */
.video-tag-container {
    margin: 16px 0 0px 0;
    padding-bottom: 0px;
}

.tag-panel {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
}

.tag.not-btn-tag {
    display: inline-flex;
}

.tag-link {
    display: flex;
    align-items: center;
    text-decoration: none;
    transition: all 0.3s;
}

.tag-icon {
    margin-right: 4px;
}

.tag-arrow-icon {
    margin-left: 4px;
    opacity: 0.6;
}

.tag-txt {
    font-size: 13px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 140px;
}

/* --- BGM 音乐标签 (粉色) --- */
.bgm-tag {
    background-color: var(--brand_pink_thin, #FFECF1);
    border-radius: 14px;
    padding: 0 12px;
    height: 28px;
    transition: background-color 0.2s;
}
.dark .bgm-tag {
    background-color: var(--darkreader-bg--brand_pink_thin, #3e0010);
}
.bgm-tag:hover {
    background-color: var(--brand_pink, #FF6699);
}
.dark .bgm-tag:hover {
    background-color: var(--darkreader-bg--brand_pink, #8f0030);
}

.bgm-link {
    color: var(--brand_pink, #FF6699);
    height: 100%;
}
.dark .bgm-link {
    color: var(--darkreader-text--brand_pink, #ff6196);
}
.bgm-tag:hover .bgm-link {
    color: #fff;
}


/* --- Topic 话题标签 (蓝色) --- */
.topic-tag {
    background-color: var(--brand_blue_thin, #DFF6FD);
    border-radius: 14px;
    padding: 0 12px;
    height: 28px;
    transition: background-color 0.2s;
}
.dark .topic-tag {
    background-color: var(--darkreader-bg--brand_blue_thin, #043443);
}
.topic-tag:hover {
    background-color: var(--brand_blue, #00AEEC);
}
.dark .topic-tag:hover {
    background-color: var(--darkreader-bg--brand_blue, #008bbd);
}

.topic-link {
    color: var(--brand_blue, #00AEEC);
    height: 100%;
}
.dark .topic-link {
    color: var(--darkreader-text--brand_blue, #27c6ff);
}
.topic-tag:hover .topic-link {
    color: #fff;
}

/* --- 普通标签 (灰色) --- */
.ordinary-tag {
    background: var(--graph_bg_regular, #F1F2F3);
    border-radius: 14px;
    padding: 0 12px;
    height: 28px;
    line-height: 28px; 
    transition: background-color 0.2s, color 0.2s;
}
.dark .ordinary-tag {
    background: #27272a;
    border: 1px solid rgba(255, 255, 255, 0.08);
}
.ordinary-tag:hover {
    background: var(--graph_bg_thick, #E3E5E7);
}
.dark .ordinary-tag:hover {
    background: #3f3f46;
    border-color: rgba(255, 255, 255, 0.14);
}

.ordinary-tag .tag-link {
    color: var(--text2, #61666D);
    font-size: 13px;
}
.dark .ordinary-tag .tag-link {
    color: #a1a1aa;
}
.ordinary-tag:hover .tag-link {
    color: var(--brand_blue, #00AEEC);
}
</style>
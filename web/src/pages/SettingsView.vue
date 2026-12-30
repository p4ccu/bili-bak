<template>
    <div class="min-h-screen bg-gray-100 p-3 sm:p-6 dark:bg-zinc-950">
        
        <div class="max-w-4xl mx-auto">
            <h1 class="text-2xl sm:text-3xl font-bold mb-6 sm:mb-8 text-gray-800 text-center dark:text-zinc-100">{{ t('settings.title') }}</h1>

            <!-- 设置分组导航（第13项：分组化设置页） -->
            <div class="flex flex-wrap justify-center gap-2 mb-6">
                <button v-for="tabItem in tabs" :key="tabItem.key" @click="tab = tabItem.key"
                    :class="[
                        'px-5 py-2.5 rounded-full text-sm font-semibold transition-all duration-200',
                        tab === tabItem.key
                            ? 'bg-gradient-to-r from-purple-600 to-indigo-600 text-white shadow-lg dark:bg-none dark:border dark:border-white/[0.12] dark:bg-zinc-800 dark:text-zinc-100'
                            : 'bg-white text-gray-600 hover:bg-gray-50 border border-gray-200 shadow-sm dark:border-white/[0.12] dark:bg-zinc-900/80 dark:text-zinc-300 dark:hover:bg-zinc-800/75'
                    ]">
                    {{ tabItem.label }}
                </button>
            </div>

            <!-- 功能开关分组 -->
            <div v-show="tab === 'general'" class="bg-white rounded-lg shadow-lg p-6 mb-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                <h2 class="text-xl font-semibold mb-6 text-gray-800 border-b border-gray-200 pb-3 dark:border-white/[0.07] dark:text-zinc-100">
                    <span class="inline-flex items-center">
                        <svg class="w-5 h-5 mr-2 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z"></path>
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z"></path>
                        </svg>
                        {{ t('settings.featureSwitches') }}
                    </span>
                </h2>
                
                <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
                    <!-- Favorite Sync -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.favoriteSync') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="favoriteSyncEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="favoriteSyncEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Video Download -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.videoDownload') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="videoDownloadEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="videoDownloadEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Danmaku Download -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.danmakuDownload') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="danmakuDownloadEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="danmakuDownloadEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Multi-Partition Download -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.multiPartitionDownload') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="multiPartitionDownloadEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="multiPartitionDownloadEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Human Readable Name -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.humanReadableName') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="humanReadableNameEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="humanReadableNameEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Comments download -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.downloadComments') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="downloadCommentsEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="downloadCommentsEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Transcode Video -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.transcodeVideo') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="transcodeVideoEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="transcodeVideoEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                    </div>

                    <!-- Usage Analytics -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.features.usageAnalytics') }}</label>
                        <div class="space-y-2">
                            <label class="flex items-center space-x-3">
                                <input v-model="usageAnalyticsEnabled" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.off') }}</span>
                            </label>
                            <label class="flex items-center space-x-3">
                                <input v-model="usageAnalyticsEnabled" type="radio" value="on"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('common.on') }}</span>
                            </label>
                        </div>
                        <p class="text-xs text-gray-500 mt-2">{{ t('settings.features.usageAnalyticsDescription') }}</p>
                    </div>
                </div>
            </div>

            <!-- 过滤设置分组 -->
            <div class="bg-white rounded-lg shadow-lg p-6 mb-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30" v-if="availableCollections" v-show="tab === 'filters'">
                <h2 class="text-xl font-semibold mb-6 text-gray-800 border-b border-gray-200 pb-3 dark:border-white/[0.07] dark:text-zinc-100">
                    <span class="inline-flex items-center">
                        <svg class="w-5 h-5 mr-2 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 4a1 1 0 011-1h16a1 1 0 011 1v2.586a1 1 0 01-.293.707l-6.414 6.414a1 1 0 00-.293.707V17l-4 4v-6.586a1 1 0 00-.293-.707L3.293 7.293A1 1 0 013 6.586V4z"></path>
                        </svg>
                        {{ t('settings.filterSettings') }}
                    </span>
                </h2>

                <div class="space-y-6">
                    <!-- Filter by Name -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.filters.byName') }}</label>
                        <div class="space-y-3">
                            <label class="flex items-center space-x-3">
                                <input v-model="nameExclude.type" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.noFilter') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="nameExclude.type" type="radio" value="contains"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.containsKeyword') }}</span>
                            </label>
                            <input v-if="nameExclude.type === 'contains'" v-model="nameExclude.contains" type="text"
                                class="ml-8 w-full px-4 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200"
                                :placeholder="t('settings.placeholders.enterKeyword')" />

                            <label class="flex items-center space-x-3">
                                <input v-model="nameExclude.type" type="radio" value="regex"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.regexPattern') }}</span>
                            </label>
                            <input v-if="nameExclude.type === 'regex'" v-model="nameExclude.regex" type="text"
                                class="ml-8 w-full px-4 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200"
                                :placeholder="t('settings.placeholders.enterRegex')" />
                        </div>
                    </div>

                    <!-- Filter by Video Size -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.filters.bySize') }}</label>
                        <div class="space-y-3">
                            <label class="flex items-center space-x-3">
                                <input v-model="sizeExclude.type" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.noFilter') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="sizeExclude.type" type="radio" value="1GB"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.largerThan1GB') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="sizeExclude.type" type="radio" value="2GB"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.largerThan2GB') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="sizeExclude.type" type="radio" value="custom"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.customSize') }}</span>
                            </label>
                            <input v-if="sizeExclude.type === 'custom'" v-model.number="sizeExclude.custom_size" type="number"
                                class="ml-8 w-full px-4 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200"
                                :placeholder="t('settings.placeholders.enterSizeMB')" />
                        </div>
                    </div>


                    <!-- Filter by Video Duration -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.filters.byDuration') }}</label>
                        <div class="space-y-3">
                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoExclude.type" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.noFilter') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoExclude.type" type="radio" value="30min"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.largerThan30min') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoExclude.type" type="radio" value="60min"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.largerThan60min') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoExclude.type" type="radio" value="custom"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.customDuration') }}</span>
                            </label>
                            <input v-if="durationVideoExclude.type === 'custom'" v-model.number="durationVideoExclude.custom_duration" type="number"
                                class="ml-8 w-full px-4 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200"
                                :placeholder="t('settings.placeholders.enterDuration')" />
                        </div>
                        <p class="text-xs text-gray-500 mt-2">{{ t('settings.filters.byDurationDescription') }}</p>

                    </div>

                    <!-- Filter by Video Part Duration -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.filters.byDurationPart') }}</label>
                        <div class="space-y-3">
                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoPartExclude.type" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.noFilter') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoPartExclude.type" type="radio" value="30min"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.largerThan30min') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoPartExclude.type" type="radio" value="60min"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.largerThan60min') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="durationVideoPartExclude.type" type="radio" value="custom"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.customDuration') }}</span>
                            </label>
                            <input v-if="durationVideoPartExclude.type === 'custom'" v-model.number="durationVideoPartExclude.custom_duration" type="number"
                                class="ml-8 w-full px-4 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200"
                                :placeholder="t('settings.placeholders.enterDuration')" />
                        </div>
                    </div>

                    <!-- Filter by Favorite Time -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.filters.byFavoriteTime') }}</label>
                        <div class="space-y-3">
                            <label class="flex items-center space-x-3">
                                <input v-model="favTimeExclude.type" type="radio" value="off"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.noFilter') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="favTimeExclude.type" type="radio" value="1m"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.before1Month') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="favTimeExclude.type" type="radio" value="3m"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.before3Month') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="favTimeExclude.type" type="radio" value="6m"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.before6Month') }}</span>
                            </label>

                            <label class="flex items-center space-x-3">
                                <input v-model="favTimeExclude.type" type="radio" value="custom"
                                    class="form-radio h-5 w-5 text-purple-600 rounded-full border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.customDate') }}</span>
                            </label>

                            <input v-if="favTimeExclude.type === 'custom'" v-model="favTimeExclude.custom_date" type="date"
                                class="ml-8 w-full px-4 py-2 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200"
                                :placeholder="t('settings.placeholders.enterDate')" />
                        </div>
                    </div>

                    <!-- Filter by Collections -->
                    <div class="bg-gray-50 rounded-lg p-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                        <label class="block text-sm font-medium text-gray-700 mb-3">{{ t('settings.filters.byFavorites') }}</label>
                        <div class="space-y-3">
                            <label class="flex items-center space-x-3">
                                <input v-model="favExclude.enabled" type="checkbox"
                                    class="form-checkbox h-5 w-5 text-purple-600 rounded border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                <span class="text-gray-700">{{ t('settings.filters.enableFavoritesFilter') }}</span>
                            </label>

                            <div v-if="favExclude.enabled" class="ml-8">
                                <p class="text-sm text-gray-600 mb-3">{{ t('settings.filters.selectExcludedFavorites') }}</p>
                                <div class="flex flex-wrap gap-2">
                                    <label v-for="collection in availableCollections" :key="collection.id"
                                        class="inline-flex items-center px-3 py-1.5 bg-white hover:bg-gray-50 rounded-full cursor-pointer transition duration-200 border border-gray-200 dark:border-white/[0.12] dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800">
                                        <input type="checkbox" v-model="favExclude.selected" :value="collection.id"
                                            class="form-checkbox h-4 w-4 text-purple-600 rounded border-2 border-gray-300 focus:ring-2 focus:ring-purple-500 transition duration-200" />
                                        <span class="ml-2 text-sm text-gray-700">{{ collection.name }}</span>
                                    </label>
                                </div>
                            </div>
                        </div>
                    </div>
                </div>
            </div>


            <!-- 通知设置分组 -->
            <div v-show="tab === 'notify'" class="mb-6 space-y-4">
                <h2 class="flex items-center text-xl font-semibold text-gray-800 dark:text-zinc-100">
                    <svg class="h-5 w-5 mr-2 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 17h5l-5 5v-5z"></path>
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 7h6m0 10v-3m-3 3h.01M9 17h.01M9 14h.01M12 14h.01M15 11h.01M12 11h.01M9 11h.01M7 21h10a2 2 0 002-2V5a2 2 0 00-2-2H7a2 2 0 00-2 2v14a2 2 0 002 2z"></path>
                    </svg>
                    {{ t('settings.notificationSettings') }}
                </h2>

                <!-- Telegram 渠道卡片 -->
                <section class="overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                    <div class="flex flex-col gap-3 border-b border-gray-200 px-4 py-4 dark:border-white/[0.07] sm:flex-row sm:items-center sm:justify-between sm:px-5">
                        <div class="flex min-w-0 items-start gap-3">
                            <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-blue-500 text-white">
                                <svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M6 12 3.269 3.125A59.769 59.769 0 0 1 21.485 12 59.768 59.768 0 0 1 3.27 20.875L5.999 12Zm0 0h7.5"></path>
                                </svg>
                            </div>
                            <div class="min-w-0">
                                <h3 class="text-base font-semibold text-gray-900 dark:text-zinc-100">{{ t('settings.notifications.telegramBot') }}</h3>
                                <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-zinc-400">{{ t('settings.notifications.enableDescription') }}</p>
                            </div>
                        </div>
                        <div class="flex shrink-0 flex-wrap items-center gap-3 sm:justify-end">
                            <span class="rounded-md px-2 py-0.5 text-[11px] font-medium"
                                :class="telegramBotEnabled === 'on'
                                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300'
                                    : 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400'">
                                {{ telegramBotEnabled === 'on' ? t('settings.notifications.statusEnabled') : t('settings.notifications.statusDisabled') }}
                            </span>
                            <button type="button" role="switch" :aria-checked="telegramBotEnabled === 'on'"
                                :aria-label="t('settings.notifications.telegramBot')"
                                class="relative inline-flex h-5 w-9 items-center rounded-full transition-colors"
                                :class="telegramBotEnabled === 'on' ? 'bg-blue-600' : 'bg-gray-300 dark:bg-zinc-700/70'"
                                @click="telegramBotEnabled = telegramBotEnabled === 'on' ? 'off' : 'on'">
                                <span class="inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform"
                                    :class="telegramBotEnabled === 'on' ? 'translate-x-[18px]' : 'translate-x-[3px]'"></span>
                            </button>
                        </div>
                    </div>

                    <div class="p-4 sm:p-5">
                        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
                            <div>
                                <label :class="labelClass">
                                    {{ t('settings.notifications.botApiUrl') }}
                                    <span class="ml-1 font-normal text-gray-400 dark:text-zinc-500">({{ t('common.optional') }})</span>
                                </label>
                                <input v-model="telegramBotApiUrl" type="url" :class="inputClass"
                                    :placeholder="t('settings.placeholders.enterBotApiUrl')" />
                                <p :class="hintClass">{{ t('settings.notifications.botApiUrlDescription') }}</p>
                            </div>
                            <div>
                                <label :class="labelClass">
                                    {{ t('settings.notifications.botToken') }}
                                    <span class="ml-0.5 text-red-500">*</span>
                                </label>
                                <div class="relative">
                                    <input v-model="telegramBotToken" :type="telegramTokenVisible ? 'text' : 'password'"
                                        autocomplete="new-password" :class="[inputClass, 'pr-16 font-mono']"
                                        :placeholder="t('settings.placeholders.enterBotToken')" />
                                    <button type="button" @click="telegramTokenVisible = !telegramTokenVisible"
                                        class="absolute right-2 top-1/2 -translate-y-1/2 rounded-md px-2 py-1 text-[11px] font-medium text-gray-500 transition-colors hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-100">
                                        {{ telegramTokenVisible ? t('settings.security.apiKeyHide') : t('settings.security.apiKeyShow') }}
                                    </button>
                                </div>
                                <p :class="hintClass">{{ t('settings.notifications.botTokenDescription') }}</p>
                            </div>
                            <div>
                                <label :class="labelClass">
                                    {{ t('settings.notifications.chatId') }}
                                    <span class="ml-0.5 text-red-500">*</span>
                                </label>
                                <input v-model="telegramChatId" type="text" :class="[inputClass, 'font-mono']"
                                    :placeholder="t('settings.placeholders.enterChatId')" />
                                <p :class="hintClass">{{ t('settings.notifications.chatIdDescription') }}</p>
                            </div>
                        </div>
                    </div>

                    <div class="flex flex-col gap-3 border-t border-gray-200 bg-gray-50/70 px-4 py-3 dark:border-white/[0.07] dark:bg-zinc-950/40 sm:flex-row sm:items-center sm:justify-between sm:px-5">
                        <p class="text-xs leading-relaxed text-gray-500 dark:text-zinc-400">{{ t('settings.notifications.testConnectionHint') }}</p>
                        <button type="button" @click="testTelegramConnection"
                            :disabled="telegramTesting || !telegramBotToken || !telegramChatId" :class="testButtonClass">
                            <svg v-if="telegramTesting" class="h-4 w-4 animate-spin" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 11a8 8 0 10-2.3 5.7M20 5v6h-6"></path>
                            </svg>
                            {{ telegramTesting ? t('settings.notifications.testing') : t('settings.notifications.testConnection') }}
                        </button>
                    </div>
                </section>

                <!-- 邮件 SMTP 渠道卡片 -->
                <section class="overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                    <div class="flex flex-col gap-3 border-b border-gray-200 px-4 py-4 dark:border-white/[0.07] sm:flex-row sm:items-center sm:justify-between sm:px-5">
                        <div class="flex min-w-0 items-start gap-3">
                            <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-emerald-500 text-white">
                                <svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M3 7l9 6 9-6M5 5h14a2 2 0 012 2v10a2 2 0 01-2 2H5a2 2 0 01-2-2V7a2 2 0 012-2z"></path>
                                </svg>
                            </div>
                            <div class="min-w-0">
                                <h3 class="text-base font-semibold text-gray-900 dark:text-zinc-100">{{ t('settings.notifications.mailChannel') }}</h3>
                                <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-zinc-400">{{ t('settings.mail.subtitle') }}</p>
                            </div>
                        </div>
                        <div class="flex shrink-0 flex-wrap items-center gap-3 sm:justify-end">
                            <span class="rounded-md px-2 py-0.5 text-[11px] font-medium"
                                :class="mailEnabled === 'on'
                                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300'
                                    : 'bg-gray-100 text-gray-500 dark:bg-zinc-800 dark:text-zinc-400'">
                                {{ mailEnabled === 'on' ? t('settings.notifications.statusEnabled') : t('settings.notifications.statusDisabled') }}
                            </span>
                            <button type="button" role="switch" :aria-checked="mailEnabled === 'on'"
                                :aria-label="t('settings.notifications.mailChannel')"
                                class="relative inline-flex h-5 w-9 items-center rounded-full transition-colors"
                                :class="mailEnabled === 'on' ? 'bg-blue-600' : 'bg-gray-300 dark:bg-zinc-700/70'"
                                @click="mailEnabled = mailEnabled === 'on' ? 'off' : 'on'">
                                <span class="inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform"
                                    :class="mailEnabled === 'on' ? 'translate-x-[18px]' : 'translate-x-[3px]'"></span>
                            </button>
                        </div>
                    </div>

                    <div class="p-4 sm:p-5">
                        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.host') }}</label>
                                <input v-model="mailConfig.host" type="text" placeholder="smtp.example.com" :class="inputClass" />
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.port') }}</label>
                                <input v-model.number="mailConfig.port" type="number" min="1" max="65535" :class="inputClass" />
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.username') }}</label>
                                <input v-model="mailConfig.username" type="text" autocomplete="off" :class="[inputClass, 'font-mono']" />
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.password') }}</label>
                                <div class="relative">
                                    <input v-model="mailConfig.password" :type="mailPasswordVisible ? 'text' : 'password'"
                                        autocomplete="new-password" :class="[inputClass, 'pr-16 font-mono']" />
                                    <button type="button" @click="mailPasswordVisible = !mailPasswordVisible"
                                        class="absolute right-2 top-1/2 -translate-y-1/2 rounded-md px-2 py-1 text-[11px] font-medium text-gray-500 transition-colors hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-100">
                                        {{ mailPasswordVisible ? t('settings.security.apiKeyHide') : t('settings.security.apiKeyShow') }}
                                    </button>
                                </div>
                                <p :class="hintClass">{{ t('settings.mail.passwordDescription') }}</p>
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.encryption') }}</label>
                                <select v-model="mailConfig.encryption" :class="inputClass">
                                    <option value="ssl">SSL</option>
                                    <option value="tls">STARTTLS</option>
                                    <option value="">NONE</option>
                                </select>
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.fromAddress') }}</label>
                                <input v-model="mailConfig.from_address" type="email" placeholder="noreply@example.com" :class="inputClass" />
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.fromName') }}</label>
                                <input v-model="mailConfig.from_name" type="text" :class="inputClass" />
                            </div>
                            <div>
                                <label :class="labelClass">{{ t('settings.mail.to') }}</label>
                                <input v-model="mailConfig.to" type="text" placeholder="me@example.com" :class="inputClass" />
                            </div>
                        </div>
                    </div>

                    <div class="flex flex-col gap-3 border-t border-gray-200 bg-gray-50/70 px-4 py-3 dark:border-white/[0.07] dark:bg-zinc-950/40 sm:flex-row sm:items-center sm:justify-between sm:px-5">
                        <p class="text-xs leading-relaxed text-gray-500 dark:text-zinc-400">
                            {{ mailEnabled === 'on' ? t('settings.mail.retryHint') : t('settings.notifications.mailEnableFirst') }}
                        </p>
                        <button type="button" @click="testMailConnection"
                            :disabled="mailTesting || mailEnabled !== 'on' || !mailConfig.host || !mailConfig.to" :class="testButtonClass">
                            <svg v-if="mailTesting" class="h-4 w-4 animate-spin" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 11a8 8 0 10-2.3 5.7M20 5v6h-6"></path>
                            </svg>
                            {{ mailTesting ? t('settings.notifications.testing') : t('settings.mail.testSend') }}
                        </button>
                    </div>
                </section>
            </div>


            <!-- 评论下载设置（第15项） -->
            <div v-show="tab === 'comments'" class="bg-white rounded-lg shadow-lg p-6 mb-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                <h2 class="text-xl font-semibold mb-2 text-gray-800 border-b border-gray-200 pb-3 dark:border-white/[0.07] dark:text-zinc-100">
                    {{ t('settings.comments.title') }}
                </h2>
                <p class="text-sm text-gray-500 mb-6">{{ t('settings.comments.subtitle') }}</p>

                <div class="space-y-5">
                    <!-- 智能模式 -->
                    <div class="flex items-center justify-between p-4 bg-blue-50 rounded-xl border border-blue-200/50 dark:border-blue-500/25 dark:bg-blue-500/10">
                        <div>
                            <h3 class="font-semibold text-gray-800">{{ t('settings.comments.autoUpdate') }}</h3>
                            <p class="text-sm text-gray-500">{{ t('settings.comments.autoUpdateDesc') }}</p>
                        </div>
                        <label class="relative inline-flex items-center cursor-pointer">
                            <input type="checkbox" v-model="commentConfig.auto_update" class="sr-only peer">
                            <div class="w-11 h-6 bg-gray-200 rounded-full peer peer-checked:after:translate-x-full after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-white after:border-gray-300 after:border after:rounded-full after:h-5 after:w-5 after:transition-all peer-checked:bg-blue-600"></div>
                        </label>
                    </div>

                    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
                        <div v-if="commentConfig.auto_update">
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.comments.percent') }}</label>
                            <input type="number" min="1" max="100" v-model.number="commentConfig.percent"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-400 focus:border-blue-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.comments.percentDesc') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.comments.incremental') }}</label>
                            <input type="number" min="0" max="1000" v-model.number="commentConfig.incremental"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-400 focus:border-blue-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.comments.incrementalDesc') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.comments.limit') }}</label>
                            <input type="number" min="0" max="20000" v-model.number="commentConfig.limit"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-400 focus:border-blue-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.comments.limitDesc') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.comments.maxVideos') }}</label>
                            <input type="number" min="0" max="5000" v-model.number="commentConfig.max_videos"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-400 focus:border-blue-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.comments.maxVideosDesc') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.comments.interval') }}</label>
                            <input type="number" min="0" max="3600" v-model.number="commentConfig.interval"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-400 focus:border-blue-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.comments.intervalDesc') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.comments.sleep') }}</label>
                            <input type="number" min="0" max="60" v-model.number="commentConfig.sleep"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 focus:ring-2 focus:ring-blue-400 focus:border-blue-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.comments.sleepDesc') }}</p>
                        </div>
                    </div>
                </div>
            </div>


            <!-- 转码设置（第19项） -->
            <div v-show="tab === 'transcode'" class="bg-white rounded-lg shadow-lg p-6 mb-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                <h2 class="text-xl font-semibold mb-2 text-gray-800 border-b border-gray-200 pb-3 dark:border-white/[0.07] dark:text-zinc-100">
                    {{ t('settings.transcode.title') }}
                </h2>
                <p class="text-sm text-gray-500 mb-6">{{ t('settings.transcode.subtitle') }}</p>

                <div class="space-y-5">
                    <div class="grid grid-cols-1 md:grid-cols-3 gap-4">
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.transcode.hwaccel') }}</label>
                            <select v-model="transcodeConfig.hwaccel"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 bg-white focus:ring-2 focus:ring-purple-400 focus:border-purple-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100">
                                <option value="auto">{{ t('settings.transcode.hwAuto') }}</option>
                                <option value="cpu">{{ t('settings.transcode.hwCpu') }}</option>
                                <option value="cuda">{{ t('settings.transcode.hwCuda') }}</option>
                                <option value="qsv">{{ t('settings.transcode.hwQsv') }}</option>
                            </select>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.transcode.qualityWithValue', { value: transcodeConfig.quality }) }}</label>
                            <input type="range" min="18" max="32" v-model.number="transcodeConfig.quality"
                                class="w-full accent-purple-600">
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.transcode.qualityDesc') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.transcode.preset') }}</label>
                            <select v-model="transcodeConfig.preset"
                                class="w-full border border-gray-300 rounded-lg px-3 py-2 bg-white focus:ring-2 focus:ring-purple-400 focus:border-purple-400 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100">
                                <option value="ultrafast">ultrafast</option>
                                <option value="veryfast">veryfast</option>
                                <option value="faster">faster</option>
                                <option value="fast">fast</option>
                                <option value="medium">medium</option>
                                <option value="slow">slow</option>
                            </select>
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.transcode.presetDesc') }}</p>
                        </div>
                    </div>
                    <div class="p-4 bg-amber-50 border border-amber-200/60 rounded-xl text-sm text-amber-800">
                        {{ t('settings.transcode.note') }}
                    </div>
                </div>
            </div>


            <!-- 安全设置分组（密码登录 + 接口 API Key）：功能开启才显示 -->
            <div v-show="tab === 'security'" v-if="passwordLoginEnabled || ssoEnabled" class="space-y-6 mb-6">
                <!-- 修改登录密码（仅密码登录开启时显示） -->
                <div v-if="passwordLoginEnabled" class="bg-white rounded-lg shadow-lg p-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                    <h2 class="text-xl font-semibold mb-2 text-gray-800 dark:text-zinc-100">
                        <span class="inline-flex items-center">
                            <svg class="w-5 h-5 mr-2 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                    d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"></path>
                            </svg>
                            {{ t('settings.security.loginPasswordTitle') }}
                        </span>
                    </h2>
                    <p class="text-sm text-gray-500 mb-6 border-b border-gray-200 pb-4 dark:border-white/[0.07] dark:text-zinc-400">{{ t('settings.security.loginPasswordSubtitle') }}</p>

                    <div class="max-w-md space-y-4">
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">
                                {{ t('settings.security.currentPassword') }}<span class="text-red-500 ml-1">*</span>
                            </label>
                            <input v-model="pwdForm.current" type="password" autocomplete="current-password"
                                class="w-full px-4 py-3 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200 text-sm dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500"
                                :placeholder="t('settings.security.currentPasswordPlaceholder')" />
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">
                                {{ t('settings.security.newPassword') }}<span class="text-red-500 ml-1">*</span>
                            </label>
                            <input v-model="pwdForm.next" type="password" autocomplete="new-password"
                                class="w-full px-4 py-3 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200 text-sm dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500"
                                :placeholder="t('settings.security.newPasswordPlaceholder')" />
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.security.passwordMin') }}</p>
                        </div>
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">
                                {{ t('settings.security.confirmPassword') }}<span class="text-red-500 ml-1">*</span>
                            </label>
                            <input v-model="pwdForm.confirm" type="password" autocomplete="new-password"
                                class="w-full px-4 py-3 border border-gray-300 rounded-lg focus:ring-2 focus:ring-purple-500 focus:border-purple-500 transition duration-200 text-sm dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500"
                                :placeholder="t('settings.security.confirmPasswordPlaceholder')" />
                        </div>
                        <button @click="changePasswordHandler" :disabled="pwdChanging"
                            class="w-full md:w-auto bg-gradient-to-r from-purple-500 to-pink-500 text-white py-3 px-8 rounded-lg hover:from-purple-600 hover:to-pink-600 focus:ring-2 focus:ring-purple-500 focus:ring-offset-2 transition duration-200 font-medium shadow-lg disabled:opacity-60 disabled:cursor-not-allowed">
                            {{ pwdChanging ? t('settings.security.changing') : t('settings.security.changeButton') }}
                        </button>
                    </div>
                </div>

                <!-- 接口 API Key（Cookie 等自动化接口凭证，密码登录/SSO 开启时显示） -->
                <div class="bg-white rounded-lg shadow-lg p-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                    <h2 class="text-xl font-semibold mb-2 text-gray-800 dark:text-zinc-100">
                        <span class="inline-flex items-center">
                            <svg class="w-5 h-5 mr-2 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                    d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964a6 6 0 119.95-3.023z"></path>
                            </svg>
                            {{ t('settings.security.apiKeyTitle') }}
                        </span>
                    </h2>
                    <p class="text-sm text-gray-500 mb-6 border-b border-gray-200 pb-4 dark:border-white/[0.07] dark:text-zinc-400">{{ t('settings.security.apiKeySubtitle') }}</p>

                    <div class="max-w-md space-y-4">
                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1">{{ t('settings.security.apiKeyLabel') }}</label>
                            <div class="flex items-center space-x-2">
                                <input :value="displayedApiKey()" readonly
                                    class="flex-1 px-4 py-3 border border-gray-300 rounded-lg bg-gray-50 text-sm font-mono text-gray-700 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100" />
                                <button @click="apiKeyMasked = !apiKeyMasked" :disabled="!apiKey"
                                    class="px-4 py-3 border border-gray-300 rounded-lg text-sm text-gray-600 hover:bg-gray-50 transition duration-200 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                                    {{ apiKeyMasked ? t('settings.security.apiKeyShow') : t('settings.security.apiKeyHide') }}
                                </button>
                            </div>
                            <p class="text-xs text-gray-400 mt-1">{{ t('settings.security.apiKeyUsage') }}</p>
                        </div>
                        <div class="flex flex-wrap gap-3">
                            <button @click="copyApiKey" :disabled="!apiKey"
                                class="bg-gradient-to-r from-purple-500 to-pink-500 text-white py-2.5 px-6 rounded-lg hover:from-purple-600 hover:to-pink-600 transition duration-200 font-medium shadow disabled:opacity-60 disabled:cursor-not-allowed">
                                {{ t('settings.security.apiKeyCopy') }}
                            </button>
                            <button @click="rotateApiKeyHandler" :disabled="apiKeyLoading"
                                class="border border-amber-200 text-amber-600 hover:bg-amber-50 py-2.5 px-6 rounded-lg transition duration-200 font-medium disabled:opacity-60 disabled:cursor-not-allowed dark:border-amber-500/30 dark:bg-zinc-800/75 dark:text-amber-300 dark:hover:bg-amber-500/15">
                                {{ t('settings.security.apiKeyRotate') }}
                            </button>
                            <button v-if="!apiKey" @click="loadApiKey" :disabled="apiKeyLoading"
                                class="border border-gray-200 text-gray-600 hover:bg-gray-50 py-2.5 px-6 rounded-lg transition duration-200 font-medium disabled:opacity-60 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:bg-zinc-700/70">
                                {{ t('settings.security.apiKeyLoad') }}
                            </button>
                        </div>
                    </div>
                </div>

                <!-- 退出登录 -->
                <div class="bg-white rounded-lg shadow-lg p-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                    <div class="flex flex-col md:flex-row md:items-center md:justify-between gap-4">
                        <div class="flex items-start space-x-3">
                            <div class="p-2 bg-red-100 rounded-lg flex-shrink-0">
                                <svg class="w-5 h-5 text-red-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                        d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1"></path>
                                </svg>
                            </div>
                            <div>
                                <h3 class="text-lg font-semibold text-gray-800">{{ t('settings.security.logoutTitle') }}</h3>
                                <p class="text-sm text-gray-600">{{ t('settings.security.logoutDesc') }}</p>
                            </div>
                        </div>
                        <button @click="logoutHandler"
                            class="md:flex-shrink-0 border border-red-200 text-red-600 hover:bg-red-50 py-2.5 px-6 rounded-lg transition duration-200 font-medium dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300 dark:hover:bg-red-500/15">
                            {{ t('settings.security.logoutButton') }}
                        </button>
                    </div>
                </div>
            </div>

            <div class="text-center" v-show="tab !== 'security'">
                <button @click="saveSettingHandler"
                    class="bg-gradient-to-r from-purple-500 to-pink-500 text-white py-3 px-8 rounded-lg hover:from-purple-600 hover:to-pink-600 focus:ring-2 focus:ring-purple-500 focus:ring-offset-2 transition duration-200 text-lg font-medium shadow-lg">
                    {{ t('settings.saveSettings') }}
                </button>
            </div>
        </div>

    </div>
</template>

<script lang="ts" setup>
import { getFavList } from '@/api/fav';
import { getSettings, saveSettings, testTelegramConnection as testTelegramAPI, testMailConnection as testMailAPI, getSecurityStatus, changePasswordLogin as changePasswordLoginAPI, getApiKey, rotateApiKey } from '@/api/settings';
import { withBase } from '@/lib/url';
import { computed, onMounted, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { useRoute } from 'vue-router';
import { confirmDialog } from '@/composables/dialog';
import { useToast } from '@/composables/toast';

const { t } = useI18n();
const route = useRoute();
const toast = useToast();

const showNotification = (msg: string, error = false) => {
    if (!msg) return;
    if (error) toast.error(msg);
    else toast.success(msg);
};

interface Collection {
    id: number;
    name: string;
}

const nameExclude = ref({
    type: 'off',
    contains: '',
    regex: ''
});

const sizeExclude = ref({
    type: 'off',
    custom_size: 0
});

const durationVideoExclude = ref({
    type: 'off',
    custom_duration: 0
});

const durationVideoPartExclude = ref({
    type: 'off',
    custom_duration: 0
});

const favTimeExclude = ref({
    type: 'off',
    custom_date: ''
});

const multiPartitionDownloadEnabled = ref('on'); // off, on
const danmakuDownloadEnabled = ref('on'); // off, on
const videoDownloadEnabled = ref('on'); // off, on
const favoriteSyncEnabled = ref('on'); // off, on
const humanReadableNameEnabled = ref('on'); // off, on
const downloadCommentsEnabled = ref('on'); // off, on
const transcodeVideoEnabled = ref('off'); // off, on
const usageAnalyticsEnabled = ref('off'); // on, off

// Telegram Bot 设置相关的响应式数据
const telegramBotEnabled = ref('off'); // off, on
const telegramBotToken = ref('');
const telegramChatId = ref('');
const telegramBotApiUrl = ref('');
// 通知渠道统一交互状态（测试发送 loading / 敏感字段掩码显示）
const telegramTesting = ref(false);
const mailTesting = ref(false);
const telegramTokenVisible = ref(false);
const mailPasswordVisible = ref(false);

// 通知渠道统一表单样式（L1 渠道卡片 + L0 内凹输入框）
const labelClass = 'mb-1 block text-sm font-medium text-gray-700 dark:text-zinc-300';
const hintClass = 'mt-1 text-xs leading-relaxed text-gray-500 dark:text-zinc-500';
const inputClass = 'w-full rounded-lg border border-gray-300 bg-gray-50 px-3 py-2 text-sm text-gray-800 transition-colors placeholder:text-gray-400 focus:border-blue-500 focus:bg-white focus:outline-none focus:ring-2 focus:ring-blue-500/30 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500';
const testButtonClass = 'inline-flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-lg border border-gray-200 bg-white px-4 text-sm font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-200 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100';

// 添加合集过滤相关的响应式数据
const favExclude = ref({
    enabled: false,
    selected: [] as number[]
});

const availableCollections = ref<Collection[]>([]);

// ===== 设置分组导航（第13项） =====
const tab = ref('general');

// ===== 安全设置状态（先声明，供分组导航 computed 使用） =====
const passwordLoginEnabled = ref(false);
const ssoEnabled = ref(false);

// 分组导航：computed 跟随 locale / 安全状态变化，切换语言无需刷新
const tabs = computed<{ key: string; label: string }[]>(() => {
    const list = [
        { key: 'general', label: t('settings.groups.general') },
        { key: 'filters', label: t('settings.groups.filters') },
        { key: 'comments', label: t('settings.groups.comments') },
        { key: 'transcode', label: t('settings.groups.transcode') },
        { key: 'notify', label: t('settings.groups.notify') },
    ];
    // 安全分组（密码登录/接口 API Key）：任一开启时出现，全部未开启整组隐藏
    if (passwordLoginEnabled.value || ssoEnabled.value) {
        list.push({ key: 'security', label: t('settings.groups.security') });
    }
    return list;
});

// ===== 评论下载配置（第15项） =====
const commentConfig = ref({
    auto_update: true,
    percent: 3,
    incremental: 20,
    limit: 0,
    max_videos: 0,
    interval: 0,
    sleep: 0,
});

// ===== 转码配置（第19项） =====
const transcodeConfig = ref({
    hwaccel: 'auto',
    quality: 26,
    preset: 'veryfast',
});

/** 支持 /settings?tab=xxx 直达指定分组 */
const applyInitialTab = () => {
    const queryTab = typeof route.query.tab === 'string' ? route.query.tab : '';
    if (queryTab && tabs.value.some((item) => item.key === queryTab)) {
        tab.value = queryTab;
    }
};

// ===== 安全设置（密码登录 + 接口 API Key，功能开启才显示） =====
const pwdChanging = ref(false);
const pwdForm = ref({ current: '', next: '', confirm: '' });
const apiKey = ref('');
const apiKeyMasked = ref(true);
const apiKeyLoading = ref(false);

const changePasswordHandler = async () => {
    if (!pwdForm.value.current) {
        showNotification(t('settings.security.currentRequired'), true);
        return;
    }
    if ((pwdForm.value.next || '').length < 8) {
        showNotification(t('settings.security.passwordMin'), true);
        return;
    }
    if (pwdForm.value.next !== pwdForm.value.confirm) {
        showNotification(t('settings.security.passwordMismatch'), true);
        return;
    }

    pwdChanging.value = true;
    try {
        await changePasswordLoginAPI(pwdForm.value.current, pwdForm.value.next);
        pwdForm.value = { current: '', next: '', confirm: '' };
        showNotification(t('settings.security.changed'));
    } catch (e: any) {
        const detail = e?.message ? t('common.colon') + e.message : '';
        showNotification(t('settings.security.changeFailed') + detail, true);
    } finally {
        pwdChanging.value = false;
    }
};

const logoutHandler = () => {
    window.location.href = withBase('/auth/logout');
};

/** 接口 API Key：查看/复制/轮换（Cookie 等自动化接口凭证） */
const loadApiKey = async () => {
    apiKeyLoading.value = true;
    try {
        const data = await getApiKey();
        apiKey.value = data?.api_key ?? '';
    } catch (e: any) {
        showNotification(t('settings.security.apiKeyLoadFailed'), true);
    } finally {
        apiKeyLoading.value = false;
    }
};

const displayedApiKey = () => {
    if (!apiKey.value) return '';
    return apiKeyMasked.value ? apiKey.value.slice(0, 6) + '••••••••' + apiKey.value.slice(-4) : apiKey.value;
};

const copyApiKey = async () => {
    if (!apiKey.value) return;
    try {
        await navigator.clipboard.writeText(apiKey.value);
        showNotification(t('settings.security.apiKeyCopied'));
    } catch (e: any) {
        showNotification(t('settings.security.apiKeyCopyFailed'), true);
    }
};

const rotateApiKeyHandler = async () => {
    const ok = await confirmDialog({
        title: t('common.confirm'),
        message: t('settings.security.apiKeyRotateConfirm'),
        danger: true,
    });
    if (!ok) return;
    apiKeyLoading.value = true;
    try {
        const data = await rotateApiKey();
        apiKey.value = data?.api_key ?? '';
        apiKeyMasked.value = true;
        showNotification(t('settings.security.apiKeyRotated'));
    } catch (e: any) {
        showNotification(t('settings.security.apiKeyRotateFailed'), true);
    } finally {
        apiKeyLoading.value = false;
    }
};

// ===== 邮件推送配置（第22项） =====
const mailEnabled = ref('off'); // off, on（settings.mail_enabled）
const mailConfig = ref({
    host: '',
    port: 465,
    username: '',
    password: '',
    encryption: 'ssl',
    from_address: '',
    from_name: 'Bili-bak',
    to: '',
});

/** 存量配置兼容默认：缺省 mail_enabled 时，host 且（发件人或收件人）非空视为启用 */
const resolveMailEnabled = (data: Record<string, any>): 'on' | 'off' => {
    if (data.mail_enabled === 'on' || data.mail_enabled === 'off') return data.mail_enabled;
    const cfg = data.mail_config ?? {};
    const host = String(cfg.host ?? '').trim();
    const sender = String(cfg.from_address ?? '').trim();
    const recipient = String(cfg.to ?? '').trim();
    return host && (sender || recipient) ? 'on' : 'off';
};

const testMailConnection = async () => {
    if (mailTesting.value) return;
    if (mailEnabled.value !== 'on') {
        showNotification(t('settings.notifications.mailEnableFirst'), true);
        return;
    }
    mailTesting.value = true;
    try {
        const res = await testMailAPI();
        showNotification(res?.message ?? '', res?.code !== 0);
    } catch (e: any) {
        showNotification(t('settings.mail.testFailed') + ' ' + (e?.message ?? ''), true);
    } finally {
        mailTesting.value = false;
    }
};

const saveSettingHandler = () => {
    // Telegram 启用前置校验：启用状态下必须填写 Token 与 Chat ID，
    // 在前端提前拦截并给出明确提示，避免后端 422 报出难以理解的英文错误。
    if (telegramBotEnabled.value === 'on' && (!telegramBotToken.value || !telegramChatId.value)) {
        showNotification(t('settings.notifications.fillRequiredFields'), true);
        return;
    }
    // 邮件启用前置校验：启用状态下必须填写 SMTP 服务器与收件人
    if (mailEnabled.value === 'on' && (!mailConfig.value.host || !mailConfig.value.to)) {
        showNotification(t('settings.notifications.mailRequiredFields'), true);
        return;
    }

    const payload = {
        name_exclude: nameExclude.value,
        size_exclude: sizeExclude.value,
        duration_video_exclude: durationVideoExclude.value,
        duration_video_part_exclude: durationVideoPartExclude.value,
        fav_time_exclude: favTimeExclude.value,
        fav_exclude: favExclude.value,
        multi_partition_download_enabled: multiPartitionDownloadEnabled.value,
        danmaku_download_enabled: danmakuDownloadEnabled.value,
        video_download_enabled: videoDownloadEnabled.value,
        favorite_sync_enabled: favoriteSyncEnabled.value,
        human_readable_name_enabled: humanReadableNameEnabled.value,
        download_comments_enabled: downloadCommentsEnabled.value,
        transcode_video_enabled: transcodeVideoEnabled.value,
        usage_analytics_enabled: usageAnalyticsEnabled.value,
        telegram_bot_enabled: telegramBotEnabled.value,
        telegram_bot_token: telegramBotToken.value,
        telegram_chat_id: telegramChatId.value,
        telegram_bot_api_url: telegramBotApiUrl.value,
        // 评论下载 / 转码配置（第15/19项；定时任务配置已迁移至定时任务进度页）
        comment_download_config: commentConfig.value,
        transcode_config: transcodeConfig.value,
        // 邮件推送配置（第22项）+ 独立总开关
        mail_enabled: mailEnabled.value,
        mail_config: mailConfig.value,
    };

    saveSettings(payload).then(()=>{
        showNotification(t('settings.settingsSaved'));
    }).catch((err)=>{
        // 422 校验错误：提取字段级错误信息，给出可读提示（而非英文 "Request failed"）
        const errors = err?.errors ?? err?.response?.data?.errors;
        if (errors) {
            const detail = Object.values(errors).flat().join(t('common.listSeparator'));
            showNotification(t('settings.settingsSaveFailed') + t('common.colon') + detail, true);
            return;
        }
        showNotification(t('settings.settingsSaveFailed') + ' ' + (err?.message ?? ''), true);
    });
};

const testTelegramConnection = async () => {
    if (telegramTesting.value) return;
    if (!telegramBotToken.value || !telegramChatId.value) {
        showNotification(t('settings.notifications.fillRequiredFields'), true);
        return;
    }

    telegramTesting.value = true;
    try {
        const response = await testTelegramAPI(
            telegramBotToken.value,
            telegramChatId.value,
            telegramBotApiUrl.value
        );

        if (response.result === true) {
            showNotification(t('settings.notifications.connectionSuccess'));
        } else {
            showNotification(t('settings.notifications.connectionFailed'), true);
        }
    } catch (error) {
        console.error('Connect Telegram Bot failed:', error);
        showNotification(t('settings.notifications.connectionError'), true);
    } finally {
        telegramTesting.value = false;
    }
};

onMounted(()=>{
    applyInitialTab();

    // 安全设置状态（密码登录/SSO）：任一开启时出现"安全"分组，全部未开启整组隐藏
    getSecurityStatus().then((data) => {
        passwordLoginEnabled.value = !!data?.password_login_enabled;
        ssoEnabled.value = !!data?.sso_enabled;
        applyInitialTab();
        if (passwordLoginEnabled.value || ssoEnabled.value) {
            loadApiKey();
        }
    }).catch(() => { /* 状态获取失败按未开启处理，界面不显示入口 */ });

    getFavList().then((data)=>{
        availableCollections.value = data.map((item:any)=>({
            id: item.id,
            name: item.title,
        }));
    })

    getSettings().then((data)=>{
        nameExclude.value = data.name_exclude;
        sizeExclude.value = data.size_exclude;
        favExclude.value = data.fav_exclude;
        durationVideoExclude.value = data.duration_video_exclude;
        durationVideoPartExclude.value = data.duration_video_part_exclude;
        favTimeExclude.value = data.fav_time_exclude;
        multiPartitionDownloadEnabled.value = data.multi_partition_download_enabled;
        danmakuDownloadEnabled.value = data.danmaku_download_enabled;
        videoDownloadEnabled.value = data.video_download_enabled;
        favoriteSyncEnabled.value = data.favorite_sync_enabled;
        humanReadableNameEnabled.value = data.human_readable_name_enabled;
        downloadCommentsEnabled.value = data.download_comments_enabled === 'off' ? 'off' : 'on';
        transcodeVideoEnabled.value = data.transcode_video_enabled || 'off';
        usageAnalyticsEnabled.value = data.usage_analytics_enabled;
        
        // 加载 Telegram Bot 设置
        telegramBotEnabled.value = data.telegram_bot_enabled || 'off';
        telegramBotToken.value = data.telegram_bot_token || '';
        telegramChatId.value = data.telegram_chat_id || '';
        telegramBotApiUrl.value = data.telegram_bot_api_url || '';

        // 加载定时任务/评论下载/转码配置（第14/15/19项，缺省用预设）
        if (data.comment_download_config) {
            commentConfig.value = { ...commentConfig.value, ...data.comment_download_config };
        }
        if (data.transcode_config) {
            transcodeConfig.value = { ...transcodeConfig.value, ...data.transcode_config };
        }
        // 加载邮件推送配置（第22项）与独立总开关（缺省按存量配置兼容默认）
        if (data.mail_config) {
            mailConfig.value = { ...mailConfig.value, ...data.mail_config };
        }
        mailEnabled.value = resolveMailEnabled(data);
    })
})

</script>

<style scoped>
/* 自定义单选按钮样式 */
.form-radio {
    -webkit-appearance: none;
    -moz-appearance: none;
    appearance: none;
    border-radius: 50%;
    width: 1.25rem;
    height: 1.25rem;
    border: 2px solid #d1d5db;
    /* 默认边框颜色 */
    transition: all 0.2s ease;
    flex-shrink: 0;
    /* 防止单选按钮被挤压 */
}

.form-radio:checked {
    border-color: #9333ea;
    /* 选中时的边框颜色 */
    background-color: #9333ea;
    /* 选中时的背景颜色 */
    background-image: url("data:image/svg+xml,%3csvg viewBox='0 0 16 16' fill='white' xmlns='http://www.w3.org/2000/svg'%3e%3ccircle cx='8' cy='8' r='3'/%3e%3c/svg%3e");
    background-position: center;
    background-repeat: no-repeat;
    background-size: 60%;
}

.form-radio:focus {
    outline: none;
    box-shadow: 0 0 0 2px rgba(147, 51, 234, 0.5);
    /* 聚焦时的阴影 */
}

:global(html.dark) .form-radio,
:global(html.dark) .form-checkbox {
    border-color: rgba(255, 255, 255, 0.22);
}

/* 添加复选框样式 */
.form-checkbox {
    -webkit-appearance: none;
    -moz-appearance: none;
    appearance: none;
    padding: 0;
    border-radius: 0.25rem;
    width: 1.25rem;
    height: 1.25rem;
    border: 2px solid #d1d5db;
    transition: all 0.2s ease;
    flex-shrink: 0;
}

.form-checkbox:checked {
    border-color: #9333ea;
    background-color: #9333ea;
    background-image: url("data:image/svg+xml,%3csvg viewBox='0 0 16 16' fill='white' xmlns='http://www.w3.org/2000/svg'%3e%3cpath d='M12.207 4.793a1 1 0 010 1.414l-5 5a1 1 0 01-1.414 0l-2-2a1 1 0 011.414-1.414L6.5 9.086l4.293-4.293a1 1 0 011.414 0z'/%3e%3c/svg%3e");
    background-position: center;
    background-repeat: no-repeat;
    background-size: 100% 100%;
}

.form-checkbox:focus {
    outline: none;
    box-shadow: 0 0 0 2px rgba(147, 51, 234, 0.5);
}
</style>
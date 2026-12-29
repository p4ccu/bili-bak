<template>
  <div class="max-w-2xl mx-auto px-4 py-16">
    <div class="text-center space-y-4">
      <h1 class="text-3xl font-bold dark:text-zinc-100">Bili-bak</h1>
      <p class="text-lg text-gray-600 dark:text-zinc-400">{{ t('about.subtitle') }}</p>
      
      <div class="mt-8">
        <p class="text-gray-700 mb-4 dark:text-zinc-300">
          {{ t('about.description') }}
        </p>
        
        <div class="space-y-2">
          <h2 class="text-xl font-semibold dark:text-zinc-100">{{ t('about.mainFeatures') }}</h2>
          <ul class="text-gray-600 list-disc list-inside dark:text-zinc-400">
            <li>{{ t('about.features.syncFavorites') }}</li>
            <li>{{ t('about.features.autoDownload') }}</li>
            <li>{{ t('about.features.onlinePlayback') }}</li>
            <li>{{ t('about.features.danmakuDownload') }}</li>
            <li>{{ t('about.features.commentsDownload') }}</li>
          </ul>
        </div>
      </div>

      <div class="mt-8" v-if="!loading">
        <div class="flex justify-center">
          <a 
            href="https://github.com/p4ccu/bili-bak" 
            target="_blank"
            class="inline-flex w-fit max-w-full items-center justify-center gap-2 whitespace-nowrap rounded-lg bg-gray-800 px-4 py-2 text-sm leading-none text-white transition hover:bg-gray-700 dark:border dark:border-white/[0.12] dark:bg-zinc-800 dark:hover:bg-zinc-700"
          >
            <svg class="h-5 w-5 shrink-0" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true">
              <path fill-rule="evenodd" d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.531 1.032 1.531 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0112 6.844c.85.004 1.705.115 2.504.337 1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.019 10.019 0 0022 12.017C22 6.484 17.522 2 12 2z" clip-rule="evenodd" />
            </svg>
            <span class="inline-flex items-center justify-center leading-none">{{ t('about.viewOnGitHub') }}</span>
          </a>
        </div>
      </div>

      <!-- 系统信息区域 -->
      <div class="mt-12 border-t pt-8 dark:border-white/[0.07]">
        <h2 class="text-xl font-semibold mb-6 dark:text-zinc-100">{{ t('about.systemInfo') }}</h2>
        
        <div v-if="loading" class="flex justify-center items-center py-8">
          <div class="animate-spin rounded-full h-8 w-8 border-b-2 border-gray-800 dark:border-zinc-300"></div>
        </div>
        
        <div v-else class="grid grid-cols-2 gap-4 text-left">
          <div class="flex flex-col justify-between">
            <div>
              <h3 class="text-lg font-medium mb-2 dark:text-zinc-200">{{ t('about.versionInfo') }}</h3>
              <div class="space-y-2 text-gray-600 dark:text-zinc-400">
                <p>{{ t('about.appVersion') }}{{ t('common.colon') }}{{ systemInfo.app_version }}</p>
                <p>{{ t('about.goVersion') }}{{ t('common.colon') }}{{ systemInfo.go_version }}</p>
                <p>{{ t('about.goPlatform') }}{{ t('common.colon') }}{{ systemInfo.go_os }}/{{ systemInfo.go_arch }}</p>
                <p>{{ t('about.goCPU') }}{{ t('common.colon') }}{{ systemInfo.num_cpu }}{{ t('about.gomaxprocs', { value: systemInfo.gomaxprocs }) }}</p>
                <p>{{ t('about.databaseVersion') }}{{ t('common.colon') }}{{ systemInfo.database_version }}</p>
              </div>
            </div>
            
            <div>
              <h3 class="text-lg font-medium mb-2 dark:text-zinc-200">{{ t('about.timeInfo') }}</h3>
              <div class="space-y-2 text-gray-600 dark:text-zinc-400">
                <p>{{ t('about.timezone') }}{{ t('common.colon') }}{{ systemInfo.timezone }}</p>
                <p>{{ t('about.currentTime') }}{{ t('common.colon') }}{{ systemInfo.time_now }}</p>
              </div>
            </div>
          </div>

          <div>
            <h3 class="text-lg font-medium mb-2 dark:text-zinc-200">{{ t('about.databaseUsage') }}</h3>
            <div class="space-y-2 text-gray-600 dark:text-zinc-400">
              <p>{{ t('about.favoriteLists') }}{{ t('common.colon') }}{{ withUnit(systemInfo.database_usage.favorite_lists, 'about.units.count') }}</p>
              <p>{{ t('about.videos') }}{{ t('common.colon') }}{{ withUnit(systemInfo.database_usage.videos, 'about.units.count') }}</p>
              <p>{{ t('about.videoParts') }}{{ t('common.colon') }}{{ withUnit(systemInfo.database_usage.video_parts, 'about.units.count') }}</p>
              <p>{{ t('about.emotes') }}{{ t('common.colon') }}{{ withUnit(systemInfo.database_usage.emotes?.toLocaleString(), 'about.units.count') }}</p>
              <p>{{ t('about.comments') }}{{ t('common.colon') }}{{ withUnit(systemInfo.database_usage.comments?.toLocaleString(), 'about.units.comment') }}</p>
              <p>{{ t('about.danmaku') }}{{ t('common.colon') }}{{ withUnit(systemInfo.database_usage.danmaku.toLocaleString(), 'about.units.danmaku') }}</p>
              <p>{{ t('about.databaseSize') }}{{ t('common.colon') }}{{ systemInfo.database_usage.db_size }}</p>
              <p>{{ t('about.mediaVideosUsage') }}{{ t('common.colon') }}{{ systemInfo.media_usage.videos_size }}</p>
              <p>{{ t('about.mediaImagesUsage') }}{{ t('common.colon') }}{{ systemInfo.media_usage.images_size }}</p>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script lang="ts" setup>
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { getSystemInfo } from '@/api/system'
import { useToast } from '@/composables/toast'

const { t } = useI18n();

/** 拼接「数值 + 单位」：英文等语言单位为空字符串时不留尾随空格 */
const withUnit = (value: unknown, unitKey: string): string => {
  const text = `${value ?? ''}`;
  const unit = t(unitKey);
  return unit ? `${text} ${unit}` : text;
};

interface DatabaseUsage {
  favorite_lists: number
  videos: number
  video_parts: number
  danmaku: number
  comments: number // 【新增】
  emotes: number   // 【新增】
  db_size: string  // 【修改】把 number 改成 string
}

interface MediaUsage {
  videos_size: string
  images_size: string
}

interface SystemInfo {
  app_version: string
  go_version: string
  go_os: string
  go_arch: string
  num_cpu: number
  gomaxprocs: number
  database_version: string
  timezone: string
  time_now: string
  database_usage: DatabaseUsage
  media_usage: MediaUsage
}

const loading = ref(true)
const systemInfo = ref<SystemInfo>({
  app_version: '',
  go_version: '',
  go_os: '',
  go_arch: '',
  num_cpu: 0,
  gomaxprocs: 0,
  database_version: '',
  timezone: '',
  time_now: '',
  database_usage: {
    favorite_lists: 0,
    videos: 0,
    video_parts: 0,
    danmaku: 0,
    comments: 0,    // 【新增】
    emotes: 0,      // 【新增】
    db_size: '0 B'  // 【修改】给一个默认字符串
  },
  media_usage:{
    videos_size: '0 B',  // 【修改】给一个默认字符串
    images_size: '0 B'   // 【修改】给一个默认字符串
  }
})

const toast = useToast()

const copyToClipboard = async (text: string) => {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(t('about.copiedToClipboard'))
  } catch (err) {
    console.error('复制失败:', err)
    // 降级方案：使用传统的复制方法
    const textArea = document.createElement('textarea')
    textArea.value = text
    document.body.appendChild(textArea)
    textArea.select()
    document.execCommand('copy')
    document.body.removeChild(textArea)
    toast.success(t('about.copiedToClipboard'))
  }
}

onMounted(async () => {
  try {
    const res = await getSystemInfo()
    systemInfo.value = res
  } catch (error) {
    console.error('获取系统信息失败:', error)
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
</style>
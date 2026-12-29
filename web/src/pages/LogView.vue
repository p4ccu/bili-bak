<template>
  <div class="mx-auto flex min-h-[calc(100vh-100px)] w-full max-w-7xl flex-col relative px-3 py-5 sm:px-4 sm:py-6 lg:px-8">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-xl font-bold text-gray-900 dark:text-zinc-100 sm:text-2xl">{{ t('log.title') }}</h2>
      <div class="flex items-center gap-2">
        <button @click="handleClearLogs" class="rounded-lg bg-red-600 px-3 py-2 text-sm font-medium text-white shadow-sm transition-colors hover:bg-red-700 sm:px-4">{{ t('log.clearLogs') }}</button>
        <button @click="fetchLogs" class="rounded-lg bg-blue-600 px-3 py-2 text-sm font-medium text-white shadow-sm transition-colors hover:bg-blue-700 sm:px-4">{{ t('log.refreshManual') }}</button>
      </div>
    </div>

    <div class="tool-panel mb-4 shrink-0">
      <div class="mb-3 flex flex-wrap items-center gap-y-1">
        <svg class="mr-2 h-5 w-5 text-blue-500" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 002-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10"></path></svg>
        <h3 class="text-base font-bold text-gray-800 dark:text-zinc-100">
          {{ t('log.probe.title') }}
          <span class="ml-2 text-xs font-normal text-gray-400 dark:text-zinc-500">{{ t('log.probe.subtitle') }}</span>
        </h3>
      </div>
      <div class="mb-3 inline-flex max-w-full flex-wrap gap-1 rounded-lg bg-gray-200/70 p-1 shadow-inner dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
        <button
          v-for="q in probeQueues"
          :key="q"
          @click="checkQueue(q)"
          :class="['rounded-md px-3 py-1.5 text-sm font-medium transition-all duration-200 sm:px-4', activeQueue === q ? 'bg-white text-gray-900 shadow dark:bg-zinc-700/70 dark:text-zinc-100' : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200']"
        >
          {{ q }}
        </button>
      </div>
      <div v-if="isQueryingQueue" class="flex items-center p-2 text-sm text-gray-500 dark:text-zinc-400">
        <svg class="-ml-1 mr-2 h-4 w-4 animate-spin text-blue-500" fill="none" viewBox="0 0 24 24"><circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle><path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path></svg>
        {{ t('log.probe.scanning') }}
      </div>
      <div v-else-if="queueStats !== null" class="rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-white/[0.12] dark:bg-zinc-800/75">
        <div class="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span class="font-semibold text-gray-700 dark:text-zinc-200">{{ t('log.probe.total') }}</span>
          <span class="rounded-md bg-indigo-100 px-2.5 py-0.5 text-sm font-bold text-indigo-700 dark:bg-indigo-500/20 dark:text-indigo-200">{{ queueTotal }}</span>
          <span class="text-xs text-gray-400">{{ t('log.probe.pending') }}</span>
          <span v-if="sampledCount > 0" class="ml-auto text-xs text-gray-400">
            {{ t('log.probe.sampled', { count: sampledCount, partial: queueTotal > sampledCount ? t('log.probe.partial') : '' }) }}
          </span>
        </div>
        <div v-if="queueStats.length === 0" class="flex items-center text-sm font-medium text-green-600 dark:text-green-400">
          <svg class="mr-1.5 h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path></svg>
          {{ t('log.probe.healthy') }}
        </div>
        <div v-else class="flex flex-wrap gap-2.5">
          <div v-for="stat in queueStats" :key="stat.name" class="inline-flex items-center rounded-lg border border-gray-200 bg-white px-3 py-1 shadow-sm dark:border-white/[0.12] dark:bg-zinc-900">
            <span class="mr-2 text-sm font-semibold text-gray-700 dark:text-zinc-200">{{ stat.name }}</span>
            <span class="rounded-md bg-blue-100 px-2 py-0.5 text-xs font-bold text-blue-700 dark:bg-blue-500/20 dark:text-blue-200">{{ stat.count }}</span>
          </div>
        </div>
      </div>
    </div>

    <div
      ref="logContainer"
      class="max-h-[50vh] min-h-[300px] flex-1 overflow-y-auto whitespace-pre-wrap rounded-xl bg-[#1e1e1e] p-3 font-mono text-xs leading-relaxed text-green-400 shadow-inner sm:p-4 sm:text-sm dark:border-white/[0.12] dark:bg-zinc-950/90 dark:text-emerald-300 dark:shadow-inner"
    >
      {{ logs || t('common.loading') }}
    </div>

    <div class="tool-panel mt-4 shrink-0">
      <h3 class="mb-4 flex items-center border-b border-gray-200 pb-3 text-base font-bold text-gray-800 dark:border-white/[0.07] dark:text-zinc-100 sm:mb-5">
        <svg class="mr-2 h-5 w-5 text-gray-600 dark:text-zinc-400" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z"></path><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z"></path></svg>
        {{ t('log.toolbox.title') }}
      </h3>

      <div class="grid grid-cols-1 gap-6 md:grid-cols-2 lg:grid-cols-3 lg:gap-8">
        <div class="tool-section">
          <h4 class="tool-title"><span class="mr-2 h-4 w-1.5 rounded-full bg-blue-400"></span>{{ t('log.toolbox.syncSection') }}</h4>
          <button @click="execCmd('sync-fav-list')" class="tool-btn tool-btn-blue">
            <span>{{ t('log.cmd.syncFavList') }}</span>
          </button>
          <div class="tool-subpanel">
            <div class="font-medium text-gray-700 dark:text-zinc-200">{{ t('log.cmd.syncTargetTitle') }}</div>
            <div class="flex gap-2">
              <select v-model="syncType" class="tool-input !w-1/3">
                <option value="fav">{{ t('subscription.favorite') }}</option>
                <option value="sub">{{ t('navigation.subscription') }}</option>
              </select>
              <select v-if="syncType === 'fav'" v-model="syncFavId" class="tool-input !w-2/3">
                <option v-for="fav in metaFavs" :key="fav.id" :value="fav.id">{{ fav.name }}</option>
              </select>
              <select v-else v-model="syncSubId" class="tool-input !w-2/3">
                <option v-for="sub in metaSubs" :key="sub.id" :value="sub.id">{{ sub.name }}</option>
              </select>
            </div>
            <label class="flex items-center text-xs text-gray-600 dark:text-zinc-400">
              <input type="checkbox" v-model="syncPage1" class="mr-1.5 rounded text-blue-500 focus:ring-blue-500" /> {{ t('log.cmd.syncPage1') }}
            </label>
            <label v-if="syncType === 'sub'" class="flex items-center text-xs text-gray-600 dark:text-zinc-400">
              <input type="checkbox" v-model="syncPullAll" class="mr-1.5 rounded text-blue-500 focus:ring-blue-500" /> {{ t('log.cmd.syncPullAll') }}
            </label>
            <button @click="execSyncTarget" class="tool-btn tool-btn-blue tool-btn-center font-bold">
              {{ t('log.cmd.runSyncTarget') }}
            </button>
          </div>
          <button @click="execCmdConfirm('sync-all-favs', t('log.confirm.syncAllFavsTitle'), t('log.confirm.syncAllFavsMessage'))" class="tool-btn tool-btn-blue">
            {{ t('log.cmd.syncAllFavs') }}
          </button>
          <button @click="execCmdConfirm('sync-all-subs', t('log.confirm.syncAllSubsTitle'), t('log.confirm.syncAllSubsMessage'), { pullAll: syncPullAll })" class="tool-btn tool-btn-blue">
            {{ t('log.cmd.syncAllSubs') }}
          </button>
        </div>

        <div class="tool-section">
          <h4 class="tool-title"><span class="mr-2 h-4 w-1.5 rounded-full bg-emerald-400"></span>{{ t('log.toolbox.imagesSection') }}</h4>
          <div class="grid grid-cols-2 gap-2">
            <button @click="execCmd('scan-cover', { target: 'video' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">{{ t('log.cmd.scanCoverVideo') }}</button>
            <button @click="execCmd('scan-cover', { target: 'favorite' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">{{ t('log.cmd.scanCoverFavorite') }}</button>
            <button @click="execCmd('scan-cover', { target: 'subscription' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">{{ t('log.cmd.scanCoverSubscription') }}</button>
            <button @click="execCmd('scan-cover', { target: 'upper' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">{{ t('log.cmd.scanCoverUpper') }}</button>
          </div>
          <button @click="execCmd('download-comments')" class="tool-btn tool-btn-emerald">
            <span>{{ t('log.cmd.downloadComments') }}</span>
          </button>
          <button @click="execCmd('download-tags')" class="tool-btn tool-btn-emerald">
            <span>{{ t('log.cmd.downloadTags') }}</span>
          </button>
          <button @click="execCmd('download-danmaku')" class="tool-btn tool-btn-emerald">
            <span>{{ t('log.cmd.downloadDanmaku') }}</span>
          </button>
          <button @click="execCmd('update-stats')" class="tool-btn tool-btn-emerald">
            <span>{{ t('log.cmd.updateStats') }}</span>
          </button>
        </div>

        <div class="tool-section">
          <h4 class="tool-title"><span class="mr-2 h-4 w-1.5 rounded-full bg-orange-400"></span>{{ t('log.toolbox.maintenanceSection') }}</h4>
          <button @click="execCmdConfirm('make-readable', t('log.confirm.makeReadableTitle'), t('log.confirm.makeReadableMessage'), {}, { danger: true })" class="tool-btn tool-btn-orange">
            {{ t('log.cmd.makeReadable') }}
          </button>
          <button @click="execCmdConfirm('transcode-all', t('log.confirm.transcodeAllTitle'), t('log.confirm.transcodeAllMessage'), {}, { danger: true })" class="tool-btn tool-btn-orange">
            {{ t('log.cmd.transcodeAll') }}
          </button>
          <button @click="execCmd('calc-stats')" class="tool-btn tool-btn-orange">
            {{ t('log.cmd.calcStats') }}
          </button>
          <div class="tool-subpanel">
            <div class="font-medium text-gray-700 dark:text-zinc-200">{{ t('log.cmd.clearQueueTitle') }}</div>
            <select v-model="clearQueueName" class="tool-input">
              <option v-for="q in metaQueues" :key="q" :value="q">{{ t('log.cmd.clearQueueOption', { queue: q }) }}</option>
              <option value="all">{{ t('log.cmd.clearAllQueues') }}</option>
            </select>
            <button @click="execClearQueue" class="tool-btn tool-btn-danger tool-btn-center font-bold">
              {{ t('log.cmd.clearQueueButton') }}
            </button>
          </div>
        </div>
      </div>

      <div class="mt-6 border-t border-gray-200 pt-5 dark:border-white/[0.07]">
        <h4 class="mb-4 text-base font-bold text-gray-800 dark:text-zinc-100">{{ t('log.toolbox.moreSection') }}</h4>
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">

          <div class="tool-subpanel">
            <div class="font-semibold text-gray-700 dark:text-zinc-200">{{ t('log.toolbox.mediaSection') }}</div>
            <button @click="execCmd('scan-video-file')" class="tool-btn tool-btn-emerald">{{ t('log.cmd.scanVideoFile') }}</button>
            <button @click="execCmdConfirm('sync-mobile-videos', t('log.confirm.syncMobileTitle'), t('log.confirm.syncMobileMessage'))" class="tool-btn tool-btn-emerald">{{ t('log.cmd.syncMobileVideos') }}</button>
            <button @click="execCmdConfirm('optimize-images', t('log.confirm.optimizeImagesTitle'), t('log.confirm.optimizeImagesMessage'))" class="tool-btn tool-btn-emerald">{{ t('log.cmd.optimizeImages') }}</button>
            <button @click="execCmdConfirm('fix-freeze-status', t('log.confirm.fixFreezeStatusTitle'), t('log.confirm.fixFreezeStatusMessage'))" class="tool-btn tool-btn-emerald">{{ t('log.cmd.fixFreezeStatus') }}</button>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-white/[0.12] dark:bg-zinc-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-zinc-400">{{ t('log.cmd.noPartsTitle') }}</div>
              <input v-model.trim="noPartsId" inputmode="numeric" :placeholder="t('log.cmd.noPartsPlaceholder')" class="tool-input" />
              <label class="mt-2 flex items-center text-xs text-gray-600 dark:text-zinc-400">
                <input type="checkbox" v-model="noPartsForce" class="mr-1.5 rounded" /> {{ t('log.cmd.noPartsForce') }}
              </label>
              <button @click="execUpdateNoParts" class="tool-btn tool-btn-emerald tool-btn-center mt-2">{{ t('log.cmd.runNoParts') }}</button>
            </div>
          </div>

          <div class="tool-subpanel">
            <div class="font-semibold text-gray-700 dark:text-zinc-200">{{ t('log.toolbox.coverQueueSection') }}</div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-white/[0.12] dark:bg-zinc-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-zinc-400">{{ t('log.cmd.scanCoverByTarget') }}</div>
              <div class="flex gap-2">
                <select v-model="scanTarget" class="tool-input !w-1/2">
                  <option value="video">{{ t('download.typeVideo') }}</option>
                  <option value="favorite">{{ t('subscription.favorite') }}</option>
                  <option value="subscription">{{ t('navigation.subscription') }}</option>
                  <option value="upper">{{ t('log.target.upper') }}</option>
                </select>
                <input v-model.trim="scanTargetId" inputmode="numeric" :placeholder="t('log.cmd.targetIdPlaceholder')" class="tool-input !w-1/2" />
              </div>
              <button @click="execScanCover" class="tool-btn tool-btn-blue tool-btn-center mt-2">{{ t('log.cmd.scanCoverButton') }}</button>
            </div>
            <button @click="execCmd('update-stats')" class="tool-btn tool-btn-blue">{{ t('log.cmd.updateStatsMissing') }}</button>
            <button @click="execCmdConfirm('process-download-queue', t('log.confirm.processQueueTitle'), t('log.confirm.processQueueMessage'))" class="tool-btn tool-btn-blue">{{ t('log.cmd.processQueue') }}</button>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-white/[0.12] dark:bg-zinc-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-zinc-400">{{ t('log.cmd.diagnoseTitle') }}</div>
              <label class="flex items-center text-xs text-gray-600 dark:text-zinc-400">
                <input type="checkbox" v-model="diagnoseResetStale" class="mr-1.5 rounded" /> {{ t('log.cmd.diagnoseResetStale') }}
              </label>
              <div v-if="diagnoseResetStale" class="mt-2 flex items-center gap-2 text-xs text-gray-600 dark:text-zinc-400">
                <span>{{ t('log.cmd.staleHours') }}</span>
                <input v-model.number="diagnoseStaleHours" type="number" min="1" max="720" class="tool-input !w-24 !py-1" />
              </div>
              <label class="mt-2 flex items-center text-xs text-gray-600 dark:text-zinc-400">
                <input type="checkbox" v-model="diagnosePruneInvalid" class="mr-1.5 rounded" /> {{ t('log.cmd.diagnosePruneInvalid') }}
              </label>
              <button @click="execDownloadDiagnose" class="tool-btn tool-btn-orange tool-btn-center mt-2">{{ t('log.cmd.runDiagnose') }}</button>
            </div>
          </div>

          <div class="tool-subpanel">
            <div class="font-semibold text-gray-700 dark:text-zinc-200">{{ t('log.toolbox.commentsSection') }}</div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-white/[0.12] dark:bg-zinc-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-zinc-400">{{ t('log.cmd.commentsBackfillTitle') }}</div>
              <div class="flex items-center gap-2">
                <span class="shrink-0 text-xs text-gray-500 dark:text-zinc-400">{{ t('log.cmd.batchSize') }}</span>
                <input v-model.number="backfillBatch" type="number" min="50" max="10000" class="tool-input !w-28 !py-1" />
                <button @click="execCommentsBackfill" class="tool-btn tool-btn-blue tool-btn-center !w-auto shrink-0">{{ t('log.cmd.runBackfill') }}</button>
              </div>
            </div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-white/[0.12] dark:bg-zinc-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-zinc-400">{{ t('log.cmd.commentsReclaimTitle') }}</div>
              <button @click="execCommentsReclaim" class="tool-btn tool-btn-orange tool-btn-center">{{ t('log.cmd.runReclaim') }}</button>
            </div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-white/[0.12] dark:bg-zinc-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-zinc-400">{{ t('log.cmd.danmakuMigrateTitle') }}</div>
              <div class="flex items-center gap-2">
                <span class="shrink-0 text-xs text-gray-500 dark:text-zinc-400">{{ t('log.cmd.limit') }}</span>
                <input v-model.number="danmakuLimit" type="number" min="0" class="tool-input !w-28 !py-1" />
              </div>
              <label class="mt-2 flex items-center text-xs text-gray-600 dark:text-zinc-400">
                <input type="checkbox" v-model="danmakuDryRun" class="mr-1.5 rounded" /> {{ t('log.cmd.dryRun') }}
              </label>
              <button @click="execDanmakuMigrate" class="tool-btn tool-btn-orange tool-btn-center mt-2">{{ t('log.cmd.runDanmakuMigrate') }}</button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script lang="ts" setup>
import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getSystemLogs, getQueueStats, clearSystemLogs } from '../api/system'
import { useToast } from '@/composables/toast'
import { confirmDialog } from '@/composables/dialog'

const { t } = useI18n()
const toast = useToast()
const logs = ref('')
const logContainer = ref<HTMLElement | null>(null)
const currentLogType = 'laravel'
let pollInterval: ReturnType<typeof setInterval> | null = null
let isUserScrolling = false

const probeQueues = ['default', 'fast', 'slow', 'comments', 'comments-batch', 'transcode']
const queueStats = ref<any[] | null>(null)
const queueTotal = ref(0)
const sampledCount = ref(0)
const isQueryingQueue = ref(false)
const activeQueue = ref('default')

const syncType = ref('fav')
const syncFavId = ref('')
const syncSubId = ref('')
const syncPage1 = ref(false)
const syncPullAll = ref(false)
const clearQueueName = ref('slow')
const metaFavs = ref<any[]>([])
const metaSubs = ref<any[]>([])
const metaQueues = ref<string[]>([])

const scanTarget = ref('video')
const scanTargetId = ref('')
const noPartsId = ref('')
const noPartsForce = ref(false)
const backfillBatch = ref(500)
const danmakuLimit = ref(200)
const danmakuDryRun = ref(false)
const diagnosePruneInvalid = ref(false)
const diagnoseResetStale = ref(false)
const diagnoseStaleHours = ref(6)

const isDigits = (value: string) => /^\d+$/.test(value)

const handleScroll = () => {
  if (!logContainer.value) return
  const { scrollTop, scrollHeight, clientHeight } = logContainer.value
  isUserScrolling = scrollHeight - scrollTop - clientHeight > 50
}

const handleClearLogs = async () => {
  try {
    await clearSystemLogs(currentLogType)
    logs.value = t('log.cleared')
    setTimeout(() => { fetchLogs() }, 500)
  } catch (error) {
    console.error('清空日志失败', error)
    toast.error(t('log.clearFailed'))
  }
}

const checkQueue = async (queue: string) => {
  activeQueue.value = queue
  isQueryingQueue.value = true
  try {
    const res: any = await getQueueStats(queue)
    queueStats.value = Array.isArray(res?.data) ? res.data : (res?.data?.data ?? [])
    queueTotal.value = res?.queue_total ?? res?.data?.queue_total ?? 0
    sampledCount.value = res?.sampled ?? res?.data?.sampled ?? 0
  } catch (error) {
    console.error('查询队列失败', error)
    queueStats.value = []
  } finally {
    isQueryingQueue.value = false
  }
}

const fetchLogs = async () => {
  try {
    const res: any = await getSystemLogs(currentLogType)
    logs.value = res.data?.data || res.data || res
    scrollToBottom()
  } catch (error) {
    console.error('获取日志失败', error)
    logs.value = t('log.loadFailed')
  }
}

const scrollToBottom = () => {
  if (isUserScrolling) return
  nextTick(() => {
    if (logContainer.value) {
      logContainer.value.scrollTop = logContainer.value.scrollHeight
    }
  })
}

const fetchMetadata = async () => {
  try {
    const res = await fetch('/api/system/maintenance/metadata')
    const json = await res.json()
    if (json.success) {
      metaFavs.value = json.data.favs
      metaSubs.value = json.data.subs
      metaQueues.value = json.data.queues
    }
  } catch (e) {
    console.error('Failed to load maintenance metadata', e)
  }
}

watch(metaFavs, (val) => { if (val.length > 0 && !syncFavId.value) syncFavId.value = val[0].id })
watch(metaSubs, (val) => { if (val.length > 0 && !syncSubId.value) syncSubId.value = val[0].id })

const execCmd = async (command: string, params: Record<string, any> = {}) => {
  toast.info(t('log.taskQueued', { command }))
  try {
    const res = await fetch('/api/system/maintenance/run-command', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Accept': 'application/json'
      },
      body: JSON.stringify({ command, ...params })
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok || !data.success) {
      toast.error(t('log.execFailed') + (data.message || `HTTP ${res.status}`))
      return
    }
    setTimeout(() => { fetchLogs() }, 1000)
  } catch (e) {
    console.error('Fetch caught an error:', e)
    toast.info(t('log.requestSent'))
  }
}

const execCmdConfirm = async (
  command: string,
  title: string,
  msg: string,
  params: Record<string, any> = {},
  opts: { danger?: boolean } = {}
) => {
  const ok = await confirmDialog({ title, message: msg, danger: opts.danger })
  if (!ok) return
  await execCmd(command, params)
}

const execSyncTarget = () => {
  if (syncType.value === 'fav') {
    if (!syncFavId.value) {
      toast.error(t('log.selectFavoriteFirst'))
      return
    }
    execCmd('sync-target', {
      type: 'fav',
      favId: syncFavId.value,
      page1: syncPage1.value,
    })
    return
  }
  if (!syncSubId.value) {
    toast.error(t('log.selectSubscriptionFirst'))
    return
  }
  execCmd('sync-target', {
    type: 'sub',
    subId: syncSubId.value,
    pullAll: syncPullAll.value,
  })
}

const execClearQueue = async () => {
  const qName = clearQueueName.value === 'all' ? t('log.queueAll') : clearQueueName.value
  const ok = await confirmDialog({
    title: t('log.confirm.clearQueueTitle'),
    message: t('log.confirm.clearQueueMessage', { queue: qName }),
    danger: true,
  })
  if (!ok) return
  execCmd('clear-queue', { queue: clearQueueName.value })
}

const scanTargetLabel = (target: string): string => {
  switch (target) {
    case 'favorite': return t('subscription.favorite')
    case 'subscription': return t('navigation.subscription')
    case 'upper': return t('log.target.upper')
    default: return t('download.typeVideo')
  }
}

const execScanCover = () => {
  const id = scanTargetId.value.trim()
  if (id && !isDigits(id)) {
    toast.error(t('log.invalidTargetId'))
    return
  }
  const params: Record<string, any> = { target: scanTarget.value }
  if (id) params.id = id
  const targetLabel = scanTargetLabel(scanTarget.value)
  const message = id
    ? t('log.confirm.scanCoverMessageWithId', { target: targetLabel, id })
    : t('log.confirm.scanCoverMessage', { target: targetLabel })
  execCmdConfirm('scan-cover', t('log.confirm.scanCoverTitle'), message, params)
}

const execUpdateNoParts = () => {
  const id = noPartsId.value.trim()
  if (id && !isDigits(id)) {
    toast.error(t('log.invalidVideoId'))
    return
  }
  const params: Record<string, any> = { force: noPartsForce.value }
  if (id) params.id = id
  const message = id ? t('log.confirm.noPartsMessageId', { id }) : t('log.confirm.noPartsMessageAll')
  execCmdConfirm('update-no-parts', t('log.confirm.noPartsTitle'), message, params)
}

const execCommentsBackfill = () => {
  const batch = Math.max(50, Number(backfillBatch.value) || 500)
  execCmdConfirm('comments-backfill', t('log.confirm.commentsBackfillTitle'), t('log.confirm.commentsBackfillMessage', { batch }), { batch })
}

const execCommentsReclaim = () => {
  execCmdConfirm('comments-reclaim', t('log.confirm.commentsReclaimTitle'), t('log.confirm.commentsReclaimMessage'), { vacuum: false })
}

const execDanmakuMigrate = () => {
  const limit = Math.max(0, Number(danmakuLimit.value) || 0)
  const dryRun = danmakuDryRun.value
  const message = t('log.confirm.danmakuMigrateMessage', {
    limit: limit ? t('log.confirm.danmakuMigrateLimit', { limit }) : '',
    dryRun: dryRun ? t('log.confirm.danmakuMigrateDryRun') : '',
  })
  execCmdConfirm('danmaku-migrate', t('log.confirm.danmakuMigrateTitle'), message, { limit, dryRun })
}

const execDownloadDiagnose = () => {
  const params: Record<string, any> = {
    pruneInvalid: diagnosePruneInvalid.value,
    resetStale: diagnoseResetStale.value,
    staleHours: diagnoseStaleHours.value,
  }
  if (!params.pruneInvalid && !params.resetStale) {
    execCmd('download-diagnose', params)
    return
  }
  const msgs: string[] = []
  if (params.resetStale) msgs.push(t('log.confirm.diagnoseResetStaleAction', { hours: params.staleHours }))
  if (params.pruneInvalid) msgs.push(t('log.confirm.diagnosePruneInvalidAction'))
  execCmdConfirm(
    'download-diagnose',
    t('log.confirm.diagnoseTitle'),
    t('log.confirm.diagnoseMessage', { actions: msgs.join(t('common.listSeparator')) }),
    params,
    { danger: params.pruneInvalid },
  )
}

onMounted(() => {
  fetchLogs()
  fetchMetadata()
  checkQueue('default')
  logContainer.value?.addEventListener('scroll', handleScroll)
  pollInterval = setInterval(fetchLogs, 5000)
})

onUnmounted(() => {
  logContainer.value?.removeEventListener('scroll', handleScroll)
  if (pollInterval) {
    clearInterval(pollInterval)
  }
})
</script>

<style scoped>
.tool-panel {
  border-radius: 0.75rem;
  border: 1px solid #e5e7eb;
  background-color: #ffffff;
  padding: 1rem;
  box-shadow: 0 1px 2px 0 rgb(0 0 0 / 0.05);
}
@media (min-width: 640px) {
  .tool-panel { padding: 1.5rem; }
}
html.dark .tool-panel {
  border-color: rgba(255, 255, 255, 0.08);
  background-color: #18181b;
  box-shadow: 0 12px 32px -12px rgba(0, 0, 0, 0.5);
}
.tool-section {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.tool-title {
  display: flex;
  align-items: center;
  margin-bottom: 0.75rem;
  font-size: 0.875rem;
  line-height: 1.25rem;
  font-weight: 600;
  letter-spacing: 0.025em;
  color: #4b5563;
}
html.dark .tool-title { color: #d4d4d8; }
.tool-btn {
  display: flex;
  width: 100%;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  border-radius: 0.5rem;
  border-width: 1px;
  padding: 0.625rem 1rem;
  font-size: 0.875rem;
  line-height: 1.25rem;
  font-weight: 500;
  box-shadow: 0 1px 2px 0 rgb(0 0 0 / 0.05);
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}
.tool-btn:disabled { opacity: 0.5; }
.tool-btn-center {
  justify-content: center;
  text-align: center;
}
.tool-btn-blue {
  border-color: #bfdbfe;
  background-color: #eff6ff;
  color: #1e3a8a;
}
.tool-btn-blue:hover { background-color: #dbeafe; }
html.dark .tool-btn-blue {
  border-color: rgba(56, 189, 248, 0.3);
  background-color: rgba(56, 189, 248, 0.12);
  color: #bae6fd;
  box-shadow: none;
}
html.dark .tool-btn-blue:hover { background-color: rgba(56, 189, 248, 0.22); }
.tool-btn-emerald {
  border-color: #a7f3d0;
  background-color: #ecfdf5;
  color: #064e3b;
}
.tool-btn-emerald:hover { background-color: #d1fae5; }
html.dark .tool-btn-emerald {
  border-color: rgb(16 185 129 / 0.3);
  background-color: rgb(16 185 129 / 0.12);
  color: #a7f3d0;
  box-shadow: none;
}
html.dark .tool-btn-emerald:hover { background-color: rgb(16 185 129 / 0.22); }
.tool-btn-orange {
  border-color: #fed7aa;
  background-color: #fff7ed;
  color: #7c2d12;
}
.tool-btn-orange:hover { background-color: #ffedd5; }
html.dark .tool-btn-orange {
  border-color: rgb(249 115 22 / 0.3);
  background-color: rgb(249 115 22 / 0.12);
  color: #fed7aa;
  box-shadow: none;
}
html.dark .tool-btn-orange:hover { background-color: rgb(249 115 22 / 0.22); }
.tool-btn-danger {
  border-color: #fecaca;
  background-color: #fef2f2;
  color: #991b1b;
}
.tool-btn-danger:hover { background-color: #fee2e2; }
html.dark .tool-btn-danger {
  border-color: rgb(239 68 68 / 0.3);
  background-color: rgb(239 68 68 / 0.12);
  color: #fecaca;
  box-shadow: none;
}
html.dark .tool-btn-danger:hover { background-color: rgb(239 68 68 / 0.22); }
.tool-subpanel {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  border-radius: 0.75rem;
  border: 1px solid #e5e7eb;
  background-color: #f9fafb;
  padding: 0.75rem;
  font-size: 0.875rem;
  box-shadow: 0 1px 2px 0 rgb(0 0 0 / 0.05);
}
html.dark .tool-subpanel {
  border-color: rgba(255, 255, 255, 0.12);
  background-color: rgba(39, 39, 42, 0.75);
  box-shadow: none;
}
.tool-input {
  display: block;
  width: 100%;
  border-radius: 0.5rem;
  border: 1px solid #d1d5db;
  background-color: #ffffff;
  padding: 0.5rem 0.75rem;
  font-size: 0.875rem;
  color: #1f2937;
  outline: none;
}
.tool-input:focus {
  border-color: #60a5fa;
  box-shadow: 0 0 0 2px rgb(191 219 254);
}
html.dark .tool-input {
  border-color: rgba(255, 255, 255, 0.12);
  background-color: rgba(9, 9, 11, 0.8);
  color: #f4f4f5;
}
html.dark .tool-input:focus {
  border-color: rgba(14, 165, 233, 0.7);
  box-shadow: 0 0 0 1px rgba(14, 165, 233, 0.25);
}
@media (max-width: 1023px) {
  .tool-input { font-size: 16px; }
}
</style>

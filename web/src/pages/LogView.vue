<template>
  <div class="mx-auto flex min-h-[calc(100vh-100px)] w-full max-w-7xl flex-col relative px-3 py-5 sm:px-4 sm:py-6 lg:px-8">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-xl font-bold text-gray-900 dark:text-gray-100 sm:text-2xl">系统日志</h2>
      <div class="flex items-center gap-2">
        <button @click="handleClearLogs" class="rounded-lg bg-red-600 px-3 py-2 text-sm font-medium text-white shadow-sm transition-colors hover:bg-red-700 sm:px-4">清空日志</button>
        <button @click="fetchLogs" class="rounded-lg bg-blue-600 px-3 py-2 text-sm font-medium text-white shadow-sm transition-colors hover:bg-blue-700 sm:px-4">手动刷新</button>
      </div>
    </div>

    <div class="tool-panel mb-4 shrink-0">
      <div class="mb-3 flex flex-wrap items-center gap-y-1">
        <svg class="mr-2 h-5 w-5 text-blue-500" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 002-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10"></path></svg>
        <h3 class="text-base font-bold text-gray-800 dark:text-gray-100">
          Go 队列积压探针
          <span class="ml-2 text-xs font-normal text-gray-400 dark:text-gray-500">(go_jobs，抽样前 500 条)</span>
        </h3>
      </div>
      <div class="mb-3 inline-flex max-w-full flex-wrap gap-1 rounded-lg bg-gray-200/70 p-1 shadow-inner dark:bg-gray-800">
        <button
          v-for="q in probeQueues"
          :key="q"
          @click="checkQueue(q)"
          :class="['rounded-md px-3 py-1.5 text-sm font-medium transition-all duration-200 sm:px-4', activeQueue === q ? 'bg-white text-gray-900 shadow dark:bg-gray-700 dark:text-white' : 'text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-gray-200']"
        >
          {{ q }}
        </button>
      </div>
      <div v-if="isQueryingQueue" class="flex items-center p-2 text-sm text-gray-500 dark:text-gray-400">
        <svg class="-ml-1 mr-2 h-4 w-4 animate-spin text-blue-500" fill="none" viewBox="0 0 24 24"><circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle><path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path></svg>
        正在扫描队列...
      </div>
      <div v-else-if="queueStats !== null" class="rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-gray-700 dark:bg-gray-800/50">
        <div class="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span class="font-semibold text-gray-700 dark:text-gray-200">队列总量：</span>
          <span class="rounded-md bg-indigo-100 px-2.5 py-0.5 text-sm font-bold text-indigo-700 dark:bg-indigo-500/20 dark:text-indigo-200">{{ queueTotal }}</span>
          <span class="text-xs text-gray-400">条待处理</span>
          <span v-if="sampledCount > 0" class="ml-auto text-xs text-gray-400">
            任务构成（抽样 {{ sampledCount }} 条{{ queueTotal > sampledCount ? '，非全量统计' : '' }}）
          </span>
        </div>
        <div v-if="queueStats.length === 0" class="flex items-center text-sm font-medium text-green-600 dark:text-green-400">
          <svg class="mr-1.5 h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path></svg>
          当前队列极其健康，无任何积压任务
        </div>
        <div v-else class="flex flex-wrap gap-2.5">
          <div v-for="stat in queueStats" :key="stat.name" class="inline-flex items-center rounded-lg border border-gray-200 bg-white px-3 py-1 shadow-sm dark:border-gray-700 dark:bg-gray-900">
            <span class="mr-2 text-sm font-semibold text-gray-700 dark:text-gray-200">{{ stat.name }}</span>
            <span class="rounded-md bg-blue-100 px-2 py-0.5 text-xs font-bold text-blue-700 dark:bg-blue-500/20 dark:text-blue-200">{{ stat.count }}</span>
          </div>
        </div>
      </div>
    </div>

    <div
      ref="logContainer"
      class="max-h-[50vh] min-h-[300px] flex-1 overflow-y-auto whitespace-pre-wrap rounded-xl bg-[#1e1e1e] p-3 font-mono text-xs leading-relaxed text-green-400 shadow-inner sm:p-4 sm:text-sm"
    >
      {{ logs || 'Loading logs...' }}
    </div>

    <div class="tool-panel mt-4 shrink-0">
      <h3 class="mb-4 flex items-center border-b border-gray-200 pb-3 text-base font-bold text-gray-800 dark:border-gray-700 dark:text-gray-100 sm:mb-5">
        <svg class="mr-2 h-5 w-5 text-gray-600 dark:text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z"></path><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z"></path></svg>
        高级运维工具箱
      </h3>

      <div class="grid grid-cols-1 gap-6 md:grid-cols-2 lg:grid-cols-3 lg:gap-8">
        <div class="tool-section">
          <h4 class="tool-title"><span class="mr-2 h-4 w-1.5 rounded-full bg-blue-400"></span>数据拉取与同步</h4>
          <button @click="execCmd('sync-fav-list')" class="tool-btn tool-btn-blue">
            <span>同步基础收藏夹元数据</span>
          </button>
          <div class="tool-subpanel">
            <div class="font-medium text-gray-700 dark:text-gray-200">同步指定目录视频信息</div>
            <div class="flex gap-2">
              <select v-model="syncType" class="tool-input !w-1/3">
                <option value="fav">收藏夹</option>
                <option value="sub">订阅</option>
              </select>
              <select v-if="syncType === 'fav'" v-model="syncFavId" class="tool-input !w-2/3">
                <option v-for="fav in metaFavs" :key="fav.id" :value="fav.id">{{ fav.name }}</option>
              </select>
              <select v-else v-model="syncSubId" class="tool-input !w-2/3">
                <option v-for="sub in metaSubs" :key="sub.id" :value="sub.id">{{ sub.name }}</option>
              </select>
            </div>
            <label class="flex items-center text-xs text-gray-600 dark:text-gray-400">
              <input type="checkbox" v-model="syncPage1" class="mr-1.5 rounded text-blue-500 focus:ring-blue-500" /> 追加仅更新最新一页
            </label>
            <label v-if="syncType === 'sub'" class="flex items-center text-xs text-gray-600 dark:text-gray-400">
              <input type="checkbox" v-model="syncPullAll" class="mr-1.5 rounded text-blue-500 focus:ring-blue-500" /> 全量拉取历史投稿（较慢）
            </label>
            <button @click="execSyncTarget" class="tool-btn tool-btn-blue tool-btn-center font-bold">
              执行单目录同步
            </button>
          </div>
          <button @click="execCmdConfirm('sync-all-favs', '同步所有收藏夹', '确定全量同步所有收藏夹下的视频？\n由于数据量庞大，此操作可能需要较长时间。')" class="tool-btn tool-btn-blue">
            同步所有收藏夹视频 (耗时操作)
          </button>
          <button @click="execCmdConfirm('sync-all-subs', '同步所有订阅', '确定全量同步所有订阅文件夹？\n由于数据量庞大，此操作可能需要较长时间。', { pullAll: syncPullAll })" class="tool-btn tool-btn-blue">
            同步所有订阅视频 (耗时操作)
          </button>
        </div>

        <div class="tool-section">
          <h4 class="tool-title"><span class="mr-2 h-4 w-1.5 rounded-full bg-emerald-400"></span>图片缺失与详情更新</h4>
          <div class="grid grid-cols-2 gap-2">
            <button @click="execCmd('scan-cover', { target: 'video' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">缺失视频封面修复</button>
            <button @click="execCmd('scan-cover', { target: 'favorite' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">缺失收藏夹封面修复</button>
            <button @click="execCmd('scan-cover', { target: 'subscription' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">缺失订阅封面修复</button>
            <button @click="execCmd('scan-cover', { target: 'upper' })" class="tool-btn tool-btn-emerald tool-btn-center px-1">缺失UP主头像修复</button>
          </div>
          <button @click="execCmd('download-comments')" class="tool-btn tool-btn-emerald">
            <span>全量视频评论下载</span>
          </button>
          <button @click="execCmd('download-tags')" class="tool-btn tool-btn-emerald">
            <span>全量视频标签下载</span>
          </button>
          <button @click="execCmd('download-danmaku')" class="tool-btn tool-btn-emerald">
            <span>全量视频弹幕下载</span>
          </button>
          <button @click="execCmd('update-stats')" class="tool-btn tool-btn-emerald">
            <span>全量视频统计信息下载(播放量/时长)</span>
          </button>
        </div>

        <div class="tool-section">
          <h4 class="tool-title"><span class="mr-2 h-4 w-1.5 rounded-full bg-orange-400"></span>系统维护与清理</h4>
          <button @click="execCmdConfirm('make-readable', '全量生成可读文件名', '确定为系统中所有视频重新生成可读文件名？\n此操作将对硬盘进行全量扫盘！', {}, { danger: true })" class="tool-btn tool-btn-orange">
            全量视频可读文件名生成(扫盘)
          </button>
          <button @click="execCmdConfirm('transcode-all', '全量视频转码', '确定执行手动全量视频转码？\n高 CPU 消耗，可能会占用设备极多性能！', {}, { danger: true })" class="tool-btn tool-btn-orange">
            全量视频转码
          </button>
          <button @click="execCmd('calc-stats')" class="tool-btn tool-btn-orange">
            重算系统信息页缓存数据
          </button>
          <div class="tool-subpanel">
            <div class="font-medium text-gray-700 dark:text-gray-200">清空积压 Job 任务</div>
            <select v-model="clearQueueName" class="tool-input">
              <option v-for="q in metaQueues" :key="q" :value="q">清空 {{ q }} 队列</option>
              <option value="all">强制清空所有队列 (Flush)</option>
            </select>
            <button @click="execClearQueue" class="tool-btn tool-btn-danger tool-btn-center font-bold">
              强制清理队列积压
            </button>
          </div>
        </div>
      </div>

      <div class="mt-6 border-t border-gray-200 pt-5 dark:border-gray-700">
        <h4 class="mb-4 text-base font-bold text-gray-800 dark:text-gray-100">更多常用命令</h4>
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">

          <div class="tool-subpanel">
            <div class="font-semibold text-gray-700 dark:text-gray-200">媒体文件与失效状态</div>
            <button @click="execCmd('scan-video-file')" class="tool-btn tool-btn-emerald">扫描本地视频分 P 文件</button>
            <button @click="execCmdConfirm('sync-mobile-videos', '回填移动端副本', '扫描磁盘已有 _mobile.mp4 并回填 mobile_download_path（不转码）。确定继续？')" class="tool-btn tool-btn-emerald">回填移动端副本</button>
            <button @click="execCmdConfirm('optimize-images', '图片优化', '批量派发评论图 / 封面 WebP 优化任务？')" class="tool-btn tool-btn-emerald">评论图 / 封面 WebP 优化</button>
            <button @click="execCmdConfirm('fix-freeze-status', '重算冻结状态', '重算失效视频的冻结状态与下载计数？')" class="tool-btn tool-btn-emerald">重算失效视频冻结状态</button>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">补全无分 P 有效视频（可选视频 ID）</div>
              <input v-model.trim="noPartsId" inputmode="numeric" placeholder="视频 ID（留空=全部）" class="tool-input" />
              <label class="mt-2 flex items-center text-xs text-gray-600 dark:text-gray-400">
                <input type="checkbox" v-model="noPartsForce" class="mr-1.5 rounded" /> 绕过 24h 去重缓存
              </label>
              <button @click="execUpdateNoParts" class="tool-btn tool-btn-emerald tool-btn-center mt-2">执行无分 P 检查</button>
            </div>
          </div>

          <div class="tool-subpanel">
            <div class="font-semibold text-gray-700 dark:text-gray-200">封面 / 播放量与下载队列</div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">按目标 ID 扫描缺失封面（可留空）</div>
              <div class="flex gap-2">
                <select v-model="scanTarget" class="tool-input !w-1/2">
                  <option value="video">视频</option>
                  <option value="favorite">收藏夹</option>
                  <option value="subscription">订阅</option>
                  <option value="upper">UP 主</option>
                </select>
                <input v-model.trim="scanTargetId" inputmode="numeric" placeholder="目标 ID" class="tool-input !w-1/2" />
              </div>
              <button @click="execScanCover" class="tool-btn tool-btn-blue tool-btn-center mt-2">扫描指定目标封面</button>
            </div>
            <button @click="execCmd('update-stats')" class="tool-btn tool-btn-blue">更新视频播放量 / 时长（缺统计项）</button>
            <button @click="execCmdConfirm('process-download-queue', '处理下载队列', '立即扫描 download_queue 并派发待处理下载任务？')" class="tool-btn tool-btn-blue">立即处理下载队列</button>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">下载队列诊断（不勾选=仅报告）</div>
              <label class="flex items-center text-xs text-gray-600 dark:text-gray-400">
                <input type="checkbox" v-model="diagnoseResetStale" class="mr-1.5 rounded" /> 重置滞留 running 任务
              </label>
              <div v-if="diagnoseResetStale" class="mt-2 flex items-center gap-2 text-xs text-gray-600 dark:text-gray-400">
                <span>超时小时数</span>
                <input v-model.number="diagnoseStaleHours" type="number" min="1" max="720" class="tool-input !w-24 !py-1" />
              </div>
              <label class="mt-2 flex items-center text-xs text-gray-600 dark:text-gray-400">
                <input type="checkbox" v-model="diagnosePruneInvalid" class="mr-1.5 rounded" /> 取消失效视频残留队列行
              </label>
              <button @click="execDownloadDiagnose" class="tool-btn tool-btn-orange tool-btn-center mt-2">运行下载队列诊断</button>
            </div>
          </div>

          <div class="tool-subpanel">
            <div class="font-semibold text-gray-700 dark:text-gray-200">评论 / 弹幕 / 数据库维护</div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">回填评论用户信息（只加不删）</div>
              <div class="flex items-center gap-2">
                <span class="shrink-0 text-xs text-gray-500 dark:text-gray-400">批大小</span>
                <input v-model.number="backfillBatch" type="number" min="50" max="10000" class="tool-input !w-28 !py-1" />
                <button @click="execCommentsBackfill" class="tool-btn tool-btn-blue tool-btn-center !w-auto shrink-0">执行回填</button>
              </div>
            </div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">评论空间回收</div>
              <label class="flex items-center text-xs text-gray-600 dark:text-gray-400">
                <input type="checkbox" v-model="reclaimVacuum" class="mr-1.5 rounded" /> 完成后执行 comments.sqlite VACUUM
              </label>
              <button @click="execCommentsReclaim" class="tool-btn tool-btn-orange tool-btn-center mt-2">执行空间回收</button>
            </div>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">旧弹幕迁移到磁盘 (.json.gz)</div>
              <div class="flex items-center gap-2">
                <span class="shrink-0 text-xs text-gray-500 dark:text-gray-400">上限</span>
                <input v-model.number="danmakuLimit" type="number" min="0" class="tool-input !w-28 !py-1" />
              </div>
              <label class="mt-2 flex items-center text-xs text-gray-600 dark:text-gray-400">
                <input type="checkbox" v-model="danmakuDryRun" class="mr-1.5 rounded" /> 仅统计（dry-run）
              </label>
              <button @click="execDanmakuMigrate" class="tool-btn tool-btn-orange tool-btn-center mt-2">执行弹幕迁移</button>
            </div>
            <button @click="execCmdConfirm('db-vacuum', '数据库 VACUUM', '对数据库执行 VACUUM 压缩空间（可能耗时并短暂阻塞写入）。确定继续？', {}, { danger: true })" class="tool-btn tool-btn-danger">数据库 VACUUM</button>
            <div class="rounded-lg border border-gray-200 bg-white p-3 dark:border-gray-700 dark:bg-gray-900">
              <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">孤儿数据扫描 / 清理</div>
              <label class="flex items-center text-xs text-gray-600 dark:text-gray-400">
                <input type="checkbox" v-model="cleanupOrphansForce" class="mr-1.5 rounded" /> 真正执行删除（--force）
              </label>
              <button @click="execCleanupOrphans" class="tool-btn tool-btn-danger tool-btn-center mt-2">
                {{ cleanupOrphansForce ? '扫描并清理孤儿数据' : '仅扫描孤儿数据' }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script lang="ts" setup>
import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { getSystemLogs, getQueueStats, clearSystemLogs } from '../api/system'
import { useToast } from '@/composables/toast'
import { confirmDialog } from '@/composables/dialog'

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
const reclaimVacuum = ref(false)
const danmakuLimit = ref(200)
const danmakuDryRun = ref(false)
const cleanupOrphansForce = ref(false)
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
    logs.value = '日志已清空...'
    setTimeout(() => { fetchLogs() }, 500)
  } catch (error) {
    console.error('清空日志失败', error)
    toast.error('清空日志失败，请查看控制台')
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
    logs.value = 'Failed to load logs. Please check network or server status.'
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
  toast.info(`任务 [${command}] 已下发...\n若是全量转码/同步等耗时任务，请直接观察上方日志进展！`)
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
      toast.error('执行失败: ' + (data.message || `HTTP ${res.status}`))
      return
    }
    setTimeout(() => { fetchLogs() }, 1000)
  } catch (e) {
    console.error('Fetch caught an error:', e)
    toast.info('请求已发出，若为耗时任务请在日志中观察进展。')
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
      toast.error('请先选择收藏夹！')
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
    toast.error('请先选择订阅！')
    return
  }
  execCmd('sync-target', {
    type: 'sub',
    subId: syncSubId.value,
    pullAll: syncPullAll.value,
  })
}

const execClearQueue = async () => {
  const qName = clearQueueName.value === 'all' ? '所有' : clearQueueName.value
  const ok = await confirmDialog({
    title: '强制清理队列',
    message: `危险操作：\n确认清空 ${qName} 队列中积压的任务吗？\n清空后未执行的任务将永久丢失！`,
    danger: true,
  })
  if (!ok) return
  execCmd('clear-queue', { queue: clearQueueName.value })
}

const execScanCover = () => {
  const id = scanTargetId.value.trim()
  if (id && !isDigits(id)) {
    toast.error('目标 ID 必须为数字')
    return
  }
  const params: Record<string, any> = { target: scanTarget.value }
  if (id) params.id = id
  execCmdConfirm('scan-cover', '扫描缺失封面', `扫描 ${scanTarget.value} 目标${id ? `（ID=${id}）` : ''}的缺失封面并派发下载任务？`, params)
}

const execUpdateNoParts = () => {
  const id = noPartsId.value.trim()
  if (id && !isDigits(id)) {
    toast.error('视频 ID 必须为数字')
    return
  }
  const params: Record<string, any> = { force: noPartsForce.value }
  if (id) params.id = id
  execCmdConfirm('update-no-parts', '无分 P 有效视频检查', id ? `检查视频 ${id} 的分 P 信息？` : '检查全部无有效分 P 的视频并补全？', params)
}

const execCommentsBackfill = () => {
  const batch = Math.max(50, Number(backfillBatch.value) || 500)
  execCmdConfirm('comments-backfill', '回填评论用户信息', `回填评论用户信息（batch=${batch}，只加不删）？`, { batch })
}

const execCommentsReclaim = () => {
  const vacuum = reclaimVacuum.value
  execCmdConfirm('comments-reclaim', '评论空间回收', `回收评论冗余字段并压缩表情映射${vacuum ? '，完成后执行 VACUUM' : ''}？`, { vacuum })
}

const execDanmakuMigrate = () => {
  const limit = Math.max(0, Number(danmakuLimit.value) || 0)
  const dryRun = danmakuDryRun.value
  execCmdConfirm('danmaku-migrate', '旧弹幕迁移到磁盘', `将旧弹幕迁移为 .json.gz 文件${limit ? `（上限 ${limit}）` : ''}${dryRun ? '，仅统计不写入' : ''}？`, { limit, dryRun })
}

const execCleanupOrphans = () => {
  const force = cleanupOrphansForce.value
  execCmdConfirm(
    'cleanup-orphans',
    force ? '清理孤儿数据' : '扫描孤儿数据',
    force ? '危险操作：将真正删除主库 / 评论库中的孤儿行，确定继续？' : '仅扫描并输出孤儿数据报告（不删除任何数据），确定继续？',
    { force },
    { danger: force }
  )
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
  if (params.resetStale) msgs.push(`重置超过 ${params.staleHours} 小时的 running 任务`)
  if (params.pruneInvalid) msgs.push('取消失效视频残留的 pending/running 队列行')
  execCmdConfirm('download-diagnose', '下载队列诊断与修复', `将执行：${msgs.join('；')}。确定继续？`, params, { danger: params.pruneInvalid })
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
  border-color: #1f2937;
  background-color: #111827;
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
html.dark .tool-title { color: #d1d5db; }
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
  border-color: rgb(59 130 246 / 0.3);
  background-color: rgb(59 130 246 / 0.12);
  color: #dbeafe;
}
html.dark .tool-btn-blue:hover { background-color: rgb(59 130 246 / 0.22); }
.tool-btn-emerald {
  border-color: #a7f3d0;
  background-color: #ecfdf5;
  color: #064e3b;
}
.tool-btn-emerald:hover { background-color: #d1fae5; }
html.dark .tool-btn-emerald {
  border-color: rgb(16 185 129 / 0.3);
  background-color: rgb(16 185 129 / 0.12);
  color: #d1fae5;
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
  color: #ffedd5;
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
  color: #fee2e2;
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
  border-color: #374151;
  background-color: rgb(31 41 55 / 0.5);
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
  border-color: #374151;
  background-color: #111827;
  color: #f3f4f6;
}
html.dark .tool-input:focus {
  border-color: #3b82f6;
  box-shadow: 0 0 0 2px rgb(59 130 246 / 0.25);
}
@media (max-width: 1023px) {
  .tool-input { font-size: 16px; }
}
</style>

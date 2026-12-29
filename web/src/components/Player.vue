<template>
    <div id="artplayer" ref="$container" class="w-full md:flex-1 artplayer-app"></div>
</template>
<script lang="ts" setup>
import { onMounted, ref, shallowRef, onBeforeUnmount } from 'vue';
import Artplayer from 'artplayer'
import artplayerPluginDanmuku, { type Option } from 'artplayer-plugin-danmuku';
import { type Option as DanmakuOption } from  'artplayer-plugin-danmuku';

const DANMAKU_CONFIG_KEY = 'mybili_danmaku_config'

const art = shallowRef<Artplayer | null>(null)
const $container = ref<HTMLDivElement | null>(null)

// 定义事件
const emit = defineEmits<{
    ready: []
    ended: []
    playing: []
    waiting: []
    paused: []
    timeupdate: [currentTime: number, duration: number]
}>()

const props = defineProps<{
    danmaku: any[]
    url: string
    mobileUrl?: string // 【新增】接收移动端地址
}>()

/**
 * 从 localStorage 读取弹幕配置
 */
const loadDanmakuConfig = (): Partial<Option> | null => {
    try {
        const saved = localStorage.getItem(DANMAKU_CONFIG_KEY)
        if (saved) {
            return JSON.parse(saved)
        }
    } catch (error) {
        console.error('读取弹幕配置失败:', error)
    }
    return null
}

/**
 * 保存弹幕配置到 localStorage
 * 只保存预设中的 key
 */
const saveDanmakuConfig = (config: DanmakuOption) => {
    try {
        const configToSave: Partial<Option> = {
            speed: config.speed,
            antiOverlap: config.antiOverlap,
            synchronousPlayback: config.synchronousPlayback,
            fontSize: config.fontSize,
            theme: config.theme,
            margin: config.margin,
            modes: config.modes,
        }
        localStorage.setItem(DANMAKU_CONFIG_KEY, JSON.stringify(configToSave))
        console.log('弹幕配置已保存:', configToSave)
    } catch (error) {
        console.error('保存弹幕配置失败:', error)
    }
}

/**
 * 移动端竖屏视频适配：当视频宽高比为竖屏（高 > 宽）时，让播放器容器本身改为竖屏尺寸
 * （按视频比例缩放到视口内居中，避免竖屏视频被塞进 16:9 横屏容器里两侧留黑）；
 * 横屏视频、桌面宽屏或全屏状态下恢复默认样式。
 */
const applyMobileAspectLayout = () => {
    const el = $container.value
    if (!el) return
    const clearInlineSize = () => {
        el.style.removeProperty('width')
        el.style.removeProperty('height')
        el.style.removeProperty('margin-left')
        el.style.removeProperty('margin-right')
        el.style.removeProperty('max-height')
        el.style.removeProperty('min-height')
    }
    const state = art.value?.state
    const video = art.value?.video as HTMLVideoElement | undefined
    const videoWidth = Number(video?.videoWidth || 0)
    const videoHeight = Number(video?.videoHeight || 0)
    const smallScreen = document.documentElement.clientWidth < 768
    if (!smallScreen || state !== 'standard' || !(videoWidth > 0) || !(videoHeight > 0) || videoHeight <= videoWidth) {
        clearInlineSize()
        art.value?.autoSize?.()
        return
    }
    const parentWidth = el.parentElement?.clientWidth || window.innerWidth
    const maxHeight = Math.min(Math.round(window.innerHeight * 0.78), 720)
    const width = Math.max(120, Math.min(parentWidth, Math.round(maxHeight * videoWidth / videoHeight)))
    const height = Math.round(width * videoHeight / videoWidth)
    el.style.width = `${width}px`
    el.style.height = `${height}px`
    el.style.marginLeft = 'auto'
    el.style.marginRight = 'auto'
    // 覆盖移动端 CSS 的 max-height: 360px 限制，让竖屏视频按比例完整展示
    el.style.maxHeight = 'none'
    el.style.minHeight = '0'
    art.value?.autoSize?.()
}

/**
 * 切换视频期间压制 Artplayer 自动升起的控制栏/遮罩：
 * Artplayer 会在 ended/loadstart/loadedmetadata/pause 等事件中把 controls.show、mask.show 置为 true，
 * 自动连播切到下一个视频时工具栏会“升起”。切集开始到新视频真正开始播放（video:playing）之间保持隐藏，
 * 之后恢复默认交互（鼠标移动/点击仍可正常唤出控制栏）。
 */
let keepControlsHidden = false
let keepControlsHiddenTimer: number | null = null
// 同步切源后旧 video 的 ended/timeupdate 可能延迟到达：在新源真正 playing 前忽略，避免串扰
let switchingSource = false

const clearControlsSuppressionTimer = () => {
    if (keepControlsHiddenTimer !== null) {
        window.clearTimeout(keepControlsHiddenTimer)
        keepControlsHiddenTimer = null
    }
}

const setPlayerChromeHidden = () => {
    const player = art.value as any
    if (!player) return
    if (player.controls) player.controls.show = false
    if (player.mask) player.mask.show = false
}

const suppressControlsUntilPlaying = () => {
    keepControlsHidden = true
    setPlayerChromeHidden()
    clearControlsSuppressionTimer()
    // 兜底：加载异常/自动播放被拦截时避免永久压制
    keepControlsHiddenTimer = window.setTimeout(() => {
        keepControlsHidden = false
        keepControlsHiddenTimer = null
    }, 15000)
}

const applyControlsSuppression = () => {
    if (!keepControlsHidden) return
    setPlayerChromeHidden()
}

const releaseControlsSuppression = () => {
    clearControlsSuppressionTimer()
    if (!keepControlsHidden) return
    setPlayerChromeHidden()
    keepControlsHidden = false
}

/**
 * 自动播放被浏览器策略拦截 / 加载失败时的优雅降级：
 * 立即停止压制并显示可点击的播放按钮（Artplayer 遮罩点击即触发播放），避免死锁。
 */
const revealPlaybackFallback = () => {
    switchingSource = false
    keepControlsHidden = false
    clearControlsSuppressionTimer()
    const player = art.value as any
    if (!player) return
    if (player.controls) player.controls.show = true
    if (player.mask) player.mask.show = true
}

const applyDanmaku = (list: any[]) => {
    const plugin = (art.value?.plugins as any)?.artplayerPluginDanmuku
    if (!plugin) return
    plugin.config({
        danmuku: Array.isArray(list) ? list : []
    });
    plugin.load();
}

const switchVideo = (param: { url: string, mobileUrl?: string, danmaku: any[] }) => {
    if (!art.value) return
    // 先清空并加载新弹幕，避免旧视频弹幕残留在切源瞬间
    applyDanmaku(param.danmaku ?? [])

    // 【修改】使用同样的通用判断
    const isSmallScreen = document.documentElement.clientWidth < 768
    const isMobileDevice = /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent)
                           || (navigator.userAgent.includes('Mac') && navigator.maxTouchPoints > 0);

    const useCompatibleSource = isSmallScreen || isMobileDevice

    let targetUrl = param.url
    if (useCompatibleSource && param.mobileUrl) {
        targetUrl = param.mobileUrl
    }

    // 切集前先压住控制栏，随后 loadstart/loadedmetadata 触发时由事件监听继续压制
    switchingSource = true
    suppressControlsUntilPlaying()
    art.value.url = targetUrl
    try {
        // URL 切换后进度显式归零（部分浏览器在元数据就绪前需重置）
        art.value.currentTime = 0
    } catch { /* ignore */ }
    applyControlsSuppression()
    const playResult = art.value.play() as unknown as Promise<void> | void
    if (playResult && typeof (playResult as Promise<void>).catch === 'function') {
        (playResult as Promise<void>).catch(() => revealPlaybackFallback())
    }
}

onMounted(async () => {
    // 1. 布局判断：仅用于 UI (是否显示大字体等)
    const isSmallScreen = document.documentElement.clientWidth < 768

    // 2. 兼容性判断：核心逻辑
    // 检测是否为移动端设备 (包含 Android, iPhone, iPad, Mac触屏版)
    const isMobileDevice = /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent)
                           || (navigator.userAgent.includes('Mac') && navigator.maxTouchPoints > 0); // iPadOS 13+ 伪装成 Mac

    // 只要是小屏，或者被识别为移动设备(Android/iOS)，就强制使用兼容源
    const useCompatibleSource = isSmallScreen || isMobileDevice

    // 3. 自动播放策略：移动端声音为1 PC端声音为0.5
    const volume = useCompatibleSource ? 1 : 0.5

    // 平板(iPad/Android Tablet)保留网页全屏功能，只有手机禁用
    const fullscreenWeb = isSmallScreen ? false : true

    // 默认配置
    const defaultDanmakuOption = {
        speed: isSmallScreen ? 4 : 7.5,
        antiOverlap: true,
        synchronousPlayback: false,
        fontSize: isSmallScreen ? 14 : 25,
        theme: "light",
        margin: isSmallScreen ? [10, '75%'] as [number | `${number}%`, number | `${number}%`] : [10, 10] as [number | `${number}%`, number | `${number}%`],
        modes: [0, 1, 2],
    } as Option

    // 读取已保存的配置
    const savedConfig = loadDanmakuConfig()

    // 合并配置：优先使用已保存的配置，其次使用默认配置
    const presetDanmakuOption = {
        ...defaultDanmakuOption,
        ...savedConfig,
        danmuku: props.danmaku, // 弹幕数据始终使用 props
    } as Option

    console.log('使用的弹幕配置:', presetDanmakuOption)

    const plugins: any[] = [
        artplayerPluginDanmuku(presetDanmakuOption),
    ]

    // 【新增】智能选源逻辑
    let playUrl = props.url
    if (useCompatibleSource && props.mobileUrl) {
        console.log('Mobile/Tablet device detected, using compatible video source.');
        playUrl = props.mobileUrl
    }

    art.value = new Artplayer({
        container: $container.value as HTMLDivElement,
        fullscreen: true,
        fullscreenWeb: fullscreenWeb, // 大屏平板可以使用网页全屏
        autoOrientation: true,
        url: playUrl,
        setting: true,
        volume: volume,
        flip: true,
        playbackRate: true,
        theme: "#e749a0",
        miniProgressBar: true,
        plugins: plugins
    })
    // 监听弹幕配置变化并保存
    art.value?.on('artplayerPluginDanmuku:config', (...args: unknown[]) => {
        const option = args[0] as DanmakuOption
        console.info('弹幕配置变化:', option);
        saveDanmakuConfig(option)
    });

    // 【第21项】播放结束事件：驱动分P连播与收藏夹连播状态机（VideoView 处理）
    art.value?.on('video:ended', () => {
        if (switchingSource) return
        emit('ended')
    });
    art.value?.on('video:playing', () => {
        switchingSource = false
        releaseControlsSuppression()
        emit('playing')
    });
    art.value?.on('video:waiting', () => {
        emit('waiting')
    });
    art.value?.on('video:pause', () => {
        emit('paused')
    });
    // 播放进度：供 VideoView 判定剩余时长并预取下一个视频/分P
    art.value?.on('video:timeupdate', () => {
        if (switchingSource) return
        const video = art.value?.video as HTMLVideoElement | undefined
        if (!video) return
        emit('timeupdate', Number(video.currentTime) || 0, Number(video.duration) || 0)
    });
    // 竖屏视频适配：元数据就绪、窗口尺寸变化、全屏状态切换时重新计算容器尺寸
    art.value?.on('video:loadedmetadata', () => applyMobileAspectLayout());
    art.value?.on('resize', () => applyMobileAspectLayout());
    art.value?.on('fullscreen', () => applyMobileAspectLayout());
    art.value?.on('fullscreenWeb', () => applyMobileAspectLayout());
    // 切集期间压制控制栏/遮罩（注册在 Artplayer 内部监听之后，确保在它显示之后再隐藏）
    art.value?.on('video:loadstart', () => applyControlsSuppression());
    art.value?.on('video:loadedmetadata', () => applyControlsSuppression());
    art.value?.on('video:canplay', () => applyControlsSuppression());
    art.value?.on('video:play', () => applyControlsSuppression());
    art.value?.on('video:pause', () => applyControlsSuppression());
    art.value?.on('video:error', () => revealPlaybackFallback());
    applyMobileAspectLayout();

    emit('ready')
})
onBeforeUnmount(() => {
    clearControlsSuppressionTimer();
    switchingSource = false
    art.value?.destroy(false)
})
defineExpose({
    switchVideo,
    suppressControlsUntilPlaying,
    updateDanmaku: applyDanmaku,
    cancelPlaybackSuppression: revealPlaybackFallback,
})
</script>
<style scoped>
.artplayer-app {
    width: 100%;
    height: 600px;
    position: relative;
    overflow: hidden;
}

/* iPad 竖屏/横屏（768px~1279px）按 16:9 自适应，避免固定 600px 高度挤出首屏 */
@media (min-width: 768px) and (max-width: 1279px) {
    .artplayer-app {
        height: auto;
        aspect-ratio: 16 / 9;
    }
}

@media (max-width: 767px) {
    .artplayer-app {
        height: 56.25vw;
        min-height: 210px;
        max-height: 360px;
    }
}
</style>

import type { Video, VideoPartType } from '../api/fav';

/**
 * 自动连播「下一个目标」的轻量内存缓存 + 媒体流预热。
 *
 * 仅缓存播放所需的只读数据（详情/分P/直链/弹幕），最多 2 条、短 TTL；
 * 所有异步任务均受 AbortSignal 控制，切换/卸载/关闭连播时立即中止并释放离屏 video 引用。
 */
export interface PrefetchedPlayback {
    /** 目标幂等键：part:{videoId}:{partId} 或 video:{videoId} */
    key: string;
    videoId: number;
    partId: number;
    detail: Video;
    part: VideoPartType;
    /** 已按当前设备（移动端/桌面端）解析好的可播放直链 */
    playUrl: string;
    mobileUrl?: string;
    danmaku: any[] | null;
    /** 弹幕仍在拉取时的共享 Promise（切源时用于回填） */
    danmakuPromise?: Promise<any[] | null> | null;
    createdAt: number;
}

const MAX_ENTRIES = 2;
const TTL_MS = 120_000;
const WARMUP_RANGE_BYTES = 2 * 1024 * 1024;
const OFFSCREEN_VIDEO_TIMEOUT_MS = 10_000;

const entries = new Map<string, PrefetchedPlayback>();

const pruneEntries = () => {
    const now = Date.now();
    for (const [key, entry] of entries) {
        if (now - entry.createdAt > TTL_MS) entries.delete(key);
    }
    while (entries.size > MAX_ENTRIES) {
        const oldest = entries.keys().next().value;
        if (oldest === undefined) break;
        entries.delete(oldest);
    }
};

export const putPrefetchedPlayback = (entry: PrefetchedPlayback) => {
    entries.delete(entry.key);
    entries.set(entry.key, entry);
    pruneEntries();
};

export const getPrefetchedPlayback = (key: string): PrefetchedPlayback | null => {
    const entry = entries.get(key);
    if (!entry) return null;
    if (Date.now() - entry.createdAt > TTL_MS) {
        entries.delete(key);
        return null;
    }
    return entry;
};

export const updatePrefetchedDanmaku = (key: string, danmaku: any[]) => {
    const entry = entries.get(key);
    if (!entry) return;
    entry.danmaku = danmaku;
    entry.danmakuPromise = null;
};

export const removePrefetchedPlayback = (key: string) => {
    entries.delete(key);
};

export const clearPrefetchedPlayback = () => {
    entries.clear();
};

const isMobileOrTablet = (): boolean => {
    const ua = navigator.userAgent || '';
    const touchMac = ua.includes('Mac') && navigator.maxTouchPoints > 0; // iPadOS 13+ 伪装 Mac
    return document.documentElement.clientWidth < 768
        || /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(ua)
        || touchMac;
};

/**
 * 温和预热下一个视频前段字节：
 *  1) Range 请求前 2MB，预热服务端磁盘 Page Cache 与浏览器 HTTP 缓存；
 *  2) 仅非移动/非 iPad 桌面端附加离屏 <video preload="auto" muted playsinline> 做首段缓冲，
 *     首帧可播（loadeddata/canplay）或超时后立即释放，避免长时间占用连接/内存。
 * signal abort 时立刻中止请求并清理 DOM 节点。
 */
export const warmupVideoStream = (url: string, signal: AbortSignal) => {
    if (!url || signal.aborted) return;

    void fetch(url, {
        method: 'GET',
        headers: { Range: `bytes=0-${WARMUP_RANGE_BYTES - 1}` },
        signal,
        priority: 'low',
    } as RequestInit).then(async (response) => {
        if (response.status === 206 || response.status === 200) {
            // 完整读完首段，确保进入浏览器缓存 + 服务端 Page Cache
            await response.arrayBuffer();
        } else {
            try { await response.body?.cancel(); } catch { /* ignore */ }
        }
    }).catch((error) => {
        if ((error as { name?: string })?.name !== 'AbortError') {
            console.debug('预热下一视频流失败（忽略）', error);
        }
    });

    if (isMobileOrTablet() || document.hidden || typeof document === 'undefined') return;

    const video = document.createElement('video');
    video.preload = 'auto';
    video.muted = true;
    video.playsInline = true;
    video.setAttribute('playsinline', '');
    video.setAttribute('aria-hidden', 'true');
    video.tabIndex = -1;
    video.style.position = 'fixed';
    video.style.left = '-9999px';
    video.style.top = '0';
    video.style.width = '2px';
    video.style.height = '2px';
    video.style.opacity = '0';
    video.style.pointerEvents = 'none';

    let timer: number | null = null;
    const cleanup = () => {
        if (timer !== null) {
            window.clearTimeout(timer);
            timer = null;
        }
        signal.removeEventListener('abort', cleanup);
        video.removeEventListener('loadeddata', cleanup);
        video.removeEventListener('canplay', cleanup);
        video.removeEventListener('error', cleanup);
        try {
            video.pause();
            video.removeAttribute('src');
            video.load();
        } catch { /* ignore */ }
        video.remove();
    };
    signal.addEventListener('abort', cleanup, { once: true });
    video.addEventListener('loadeddata', cleanup, { once: true });
    video.addEventListener('canplay', cleanup, { once: true });
    video.addEventListener('error', cleanup, { once: true });
    timer = window.setTimeout(cleanup, OFFSCREEN_VIDEO_TIMEOUT_MS);

    try {
        video.src = url;
        document.body.appendChild(video);
        video.load();
    } catch {
        cleanup();
    }
};

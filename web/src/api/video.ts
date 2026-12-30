import type { FavVideo, Video } from "./fav";

export interface ActiveDownloadItem {
    video_id: number;
    video_part_id: number;
    status: 'pending' | 'running';
    progress: number; // 0-100
    speed: number; // bytes/s
}

export interface ActiveDownloadsResponse {
    list: ActiveDownloadItem[];
    running: number;
    pending: number;
}

/** 进度页实时下载标注：当前待下载/下载中视频及 yt-dlp 百分比/速度（内存进度，不落库） */
export async function getActiveDownloads(): Promise<ActiveDownloadsResponse> {
    const response = await fetch('/api/progress/downloads');
    if (!response.ok) {
        return { list: [], running: 0, pending: 0 };
    }
    return response.json();
}

/** 进度页连播清单：仅已下载视频，按最近下载时间倒序（结构与收藏夹清单一致） */
export async function getProgressPlaylist(): Promise<FavVideo[]> {
    const response = await fetch('/api/progress/playlist');
    if (!response.ok) {
        return [];
    }
    return response.json();
}

export interface VideoListResponse {
    stat: {
        count: number;
        downloaded: number;
        invalid: number;
        valid: number;
        frozen: number;
        undownloaded: number;
    };
    list: Video[];
}

export interface VideoListParams {
    query?: string;
    page?: number;
    status?: string;
    downloaded?: string;
    multi_part?: string;
    fav_id?: string;
    /** 第18项：排序字段 view|danmaku|duration|pubtime|favtime */
    sort?: string;
    /** 排序方向 asc|desc */
    order?: string;
}

export interface DeleteVideoOptions {
    extend_ids?: number[];
    permanent?: boolean;
    requeue?: boolean;
}

export async function getVideoList(data: VideoListParams): Promise<VideoListResponse> {
    // 过滤掉空值，然后转换为 URL 查询字符串
    const filteredData = Object.fromEntries(
        Object.entries(data).filter(([_, v]) => v != null && v !== '')
    );
    const params = new URLSearchParams(filteredData as Record<string, string>);
    const url = `/api/videos${params.toString() ? '?' + params.toString() : ''}`;

    const response = await fetch(url, {
        method: 'GET',
        headers: {
            'Content-Type': 'application/json',
        },
    });
    return response.json();
}

export interface DeleteVideoResponse {
    code: number;
    message?: string;
    deleted_ids?: number[];
}

export async function deleteVideo(
    id: number,
    extend_ids?: number[],
    options?: Omit<DeleteVideoOptions, 'extend_ids'>,
): Promise<DeleteVideoResponse> {
    const response = await fetch(`/api/videos/${id}`, {
        method: 'DELETE',
        headers: {
            'Content-Type': 'application/json',
        },
        body: JSON.stringify({
            extend_ids: extend_ids,
            permanent: options?.permanent ?? true,
            requeue: options?.requeue ?? false,
        }),
    });
    return response.json() as Promise<DeleteVideoResponse>;
}

export async function getVideoDanmaku(id: number): Promise<any[]> {
    const response = await fetch(`/api/danmaku?id=${id}`, {
        method: 'GET',
    });
    const data = await response.json()
    return data.data;
}

export async function getVideoInfo(id: number, options?: { signal?: AbortSignal }): Promise<Video> {
    const response = await fetch(`/api/videos/${id}`, {
        method: 'GET',
        signal: options?.signal,
    });
    return response.json();
}

// 请求视频标签的接口
export async function getVideoTags(id: number): Promise<any[]> {
    const response = await fetch(`/api/videos/${id}/tags`, {
        method: 'GET',
    });
    const data = await response.json();
    return data.data || [];
}

// 手动触发更新弹幕
export async function triggerUpdateDanmaku(id: number): Promise<any> {
    const response = await fetch(`/api/videos/${id}/update-danmaku`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
    });
    return response.json();
}

// 手动触发更新评论
export async function triggerUpdateComments(id: number): Promise<any> {
    const response = await fetch(`/api/videos/${id}/update-comments`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
    });
    return response.json();
}

// 手动触发更新播放量等数据
export async function triggerUpdateStats(id: number): Promise<any> {
    const response = await fetch(`/api/videos/${id}/update-stats`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
    });
    return response.json();
}

export interface RefreshDanmakuResponse {
    code: number;
    /** 失败时由后端返回说明（如音频、无分 P） */
    message?: string;
    parts_queued: number;
}

export async function refreshVideoDanmaku(videoId: number): Promise<RefreshDanmakuResponse> {
    const response = await fetch(`/api/videos/${videoId}/danmaku/refresh`, {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
            Accept: 'application/json',
        },
    });
    return response.json() as Promise<RefreshDanmakuResponse>;
}
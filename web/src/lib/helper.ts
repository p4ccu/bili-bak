import { ref } from 'vue';
import { withBase } from './url';

export type SupportedLocale = 'zh-CN' | 'en-US';
export const APP_LOCALES: readonly SupportedLocale[] = ['zh-CN', 'en-US'];

/** 将任意浏览器/存储语言值归一化为应用支持的两种 locale */
export const normalizeLocale = (raw?: string | null): SupportedLocale => {
    const value = (raw ?? '').trim().toLowerCase();
    if (value.startsWith('zh')) return 'zh-CN';
    if (value.startsWith('en')) return 'en-US';
    return 'zh-CN';
};

/**
 * 图片地址归一化（子路径感知）：
 *  - 已带 /storage/ 等根绝对路径（本地图 URL）→ 只补子路径前缀；
 *  - 其余（历史相对文件名）→ 按 images/ 目录拼接后补前缀。
 * 根部署（BASE 为空）时 withBase 原样透传，行为与旧版完全一致。
 */
export const image = (path: string) => {
    if (path.startsWith('/')) {
        return withBase(path);
    }
    return withBase(`/storage/images/${path}`);
}

export const formatTimestamp = (timestamp: number, format: string) => {
    const date = new Date(timestamp * 1000);

    const map: Record<string, string | number> = {
        'yyyy': date.getFullYear(),
        'mm': String(date.getMonth() + 1).padStart(2, '0'),
        'dd': String(date.getDate()).padStart(2, '0'),
        'hh': String(date.getHours()).padStart(2, '0'),
        'ii': String(date.getMinutes()).padStart(2, '0'),
        'ss': String(date.getSeconds()).padStart(2, '0'),
    };

    return format.replace(/yyyy|mm|dd|hh|ii|ss/g, matched => String(map[matched]));
}


export const getLocale = (): SupportedLocale => {
    const saved = typeof localStorage !== 'undefined' ? localStorage.getItem('locale') : null;
    if (saved === 'zh-CN' || saved === 'en-US') {
        return saved;
    }
    const browser = typeof navigator !== 'undefined' ? navigator.language : undefined;
    return normalizeLocale(browser);
}

/**
 * 当前生效语言（响应式）：由 App.vue 在 locale 变化时通过 setActiveLocale 同步，
 * 供本文件中的格式化函数在模板渲染时读取（读取 .value 会建立响应式依赖，切换语言即刷新）。
 */
export const activeLocale = ref<SupportedLocale>('zh-CN');

export const setActiveLocale = (locale?: string | null) => {
    activeLocale.value = normalizeLocale(locale);
}

const trimDecimal = (value: number): string => value.toFixed(1).replace(/\.0$/, '');

/**
 * 数量缩写（语言感知）：
 *  - zh-CN：万 / 亿
 *  - en-US：K / M / B
 */
export const formatCount = (value: number | string | null | undefined): string => {
    const n = Number(value ?? 0);
    if (!Number.isFinite(n) || n <= 0) return '0';
    const rounded = Math.trunc(n);
    if (activeLocale.value === 'en-US') {
        if (rounded >= 1_000_000_000) return trimDecimal(rounded / 1_000_000_000) + 'B';
        if (rounded >= 1_000_000) return trimDecimal(rounded / 1_000_000) + 'M';
        if (rounded >= 1_000) return trimDecimal(rounded / 1_000) + 'K';
        return String(rounded);
    }
    if (rounded >= 100_000_000) return trimDecimal(rounded / 100_000_000) + '亿';
    if (rounded >= 10_000) return trimDecimal(rounded / 10_000) + '万';
    return String(rounded);
}

export const formatViewCount = (count: number): string => formatCount(count);

export const formatDuration = (seconds: number): string => {
    if (!seconds) return '00:00';
    const h = Math.floor(seconds / 3600);
    const m = Math.floor((seconds % 3600) / 60);
    const s = Math.floor(seconds % 60);

    const pad = (num: number) => num.toString().padStart(2, '0');

    if (h > 0) {
        return `${h}:${pad(m)}:${pad(s)}`;
    }
    return `${pad(m)}:${pad(s)}`;
}
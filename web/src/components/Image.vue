<template>
    <img
        ref="imgEle"
        class="bg-gray-200"
        :class="{ 'image-placeholder': isPlaceholder }"
        :src="src"
        :data-src="resolvedSrc"
        :alt="props.title"
        :loading="resolvedMode === 'direct' ? 'eager' : 'lazy'"
        decoding="async"
        @load="onLoad"
        @error="onError"
    >
</template>
<script lang="ts" setup>
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { withBase } from '@/lib/url';

const defaultSrc = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7';

const props = defineProps<{
    src?: string;
    originalSrc?: string;
    fallbackSrc?: string;
    title: string;
    directLoad?: boolean;
    mode?: 'observer' | 'observer-preload' | 'direct';
}>();
const emit = defineEmits<{
    (e: 'error'): void;
}>();

const imgEle = ref<HTMLImageElement | null>(null);
const src = ref(defaultSrc);
const isLoaded = ref(false);
const io = ref<IntersectionObserver | null>(null);
const fallbackTimer = ref<number | null>(null);
const observerRoot = ref<HTMLElement | null>(null);

const resolvedMode = computed(() => {
    if (props.mode) return props.mode;
    return props.directLoad ? 'direct' : 'observer';
});

// withBase：子路径部署（/mybili）补前缀；绝对地址/data URI 原样透传（根部署零变化）
const resolvedSrc = computed(() => withBase(props.originalSrc ?? props.src ?? ''));
// 缺省封面占位图为浅色图片；深色主题下压暗，避免订阅/进度等卡片出现大片亮白
const isPlaceholder = computed(() =>
    /\/assets\/images\/notfound\.webp(?:$|[?#])/.test(src.value) ||
    /\/assets\/images\/notfound\.webp(?:$|[?#])/.test(resolvedSrc.value)
);
const fallbackSrcValue = computed(() => props.fallbackSrc ? withBase(props.fallbackSrc) : '');
const fallbackTried = ref(false);
const notFoundSrc = withBase('/assets/images/notfound.webp');
const resolvedRootMargin = computed(() => resolvedMode.value === 'observer-preload' ? '800px 0px' : '0px');
const resolvedThreshold = computed(() => resolvedMode.value === 'observer-preload' ? 0 : 0.1);

const cleanupObserver = () => {
    if (io.value) {
        io.value.disconnect();
        io.value = null;
    }
};

const clearFallbackTimer = () => {
    if (fallbackTimer.value !== null) {
        window.clearTimeout(fallbackTimer.value);
        fallbackTimer.value = null;
    }
};

const loadImage = () => {
    if (!resolvedSrc.value) return;
    src.value = resolvedSrc.value;
    clearFallbackTimer();
};

const resetImage = () => {
    isLoaded.value = false;
    fallbackTried.value = false;
    src.value = defaultSrc;
    clearFallbackTimer();
};

// 主封面加载失败时切换到兜底封面，再失败则回落 notfound 占位图（深色会自动压暗）。
const onError = () => {
    emit('error');
    if (!fallbackTried.value && fallbackSrcValue.value && fallbackSrcValue.value !== resolvedSrc.value) {
        fallbackTried.value = true;
        isLoaded.value = false;
        src.value = fallbackSrcValue.value;
        return;
    }
    fallbackTried.value = true;
    if (src.value !== notFoundSrc) {
        isLoaded.value = false;
        src.value = notFoundSrc;
    }
};

const getPreloadOffset = () => {
    const firstMargin = resolvedRootMargin.value.trim().split(/\s+/)[0] ?? '0px';
    const value = Number.parseInt(firstMargin.replace('px', ''), 10);
    return Number.isNaN(value) ? 0 : value;
};

const getScrollParent = (element: HTMLElement | null): HTMLElement | null => {
    if (!element) return null;
    let parent = element.parentElement;
    while (parent) {
        const style = window.getComputedStyle(parent);
        const overflowY = style.overflowY;
        const canScrollY = overflowY === 'auto' || overflowY === 'scroll' || overflowY === 'overlay';
        if (canScrollY && parent.scrollHeight > parent.clientHeight) {
            return parent;
        }
        parent = parent.parentElement;
    }
    return null;
};

const tryLoadByPosition = () => {
    if (!(imgEle.value instanceof HTMLImageElement)) return;
    const rect = imgEle.value.getBoundingClientRect();
    const offset = getPreloadOffset();
    const root = observerRoot.value;

    let inRange = false;
    if (root) {
        const rootRect = root.getBoundingClientRect();
        inRange = rect.bottom >= rootRect.top - offset && rect.top <= rootRect.bottom + offset;
    } else {
        const viewportHeight = window.innerHeight || document.documentElement.clientHeight || 0;
        inRange = rect.bottom >= -offset && rect.top <= viewportHeight + offset;
    }

    if (inRange) {
        loadImage();
        cleanupObserver();
    }
};

const setupObserver = () => {
    if (!(imgEle.value instanceof HTMLImageElement)) return;
    cleanupObserver();
    observerRoot.value = getScrollParent(imgEle.value);

    if (resolvedMode.value === 'direct') {
        loadImage();
        return;
    }

    io.value = new IntersectionObserver((entries) => {
        const entry = entries[0];
        if (!entry) return;
        if (entry.isIntersecting || entry.intersectionRatio > 0) {
            loadImage();
            cleanupObserver();
        }
    }, {
        root: observerRoot.value,
        rootMargin: resolvedRootMargin.value,
        threshold: resolvedThreshold.value,
    });

    io.value.observe(imgEle.value);
    // 兜底：虚拟列表里偶发 observer 漏触发时，主动检查一次并延迟再检查一次
    requestAnimationFrame(() => {
        tryLoadByPosition();
    });
    fallbackTimer.value = window.setTimeout(() => {
        tryLoadByPosition();
    }, 120);
};

const onLoad = () => {
    isLoaded.value = true;
};

watch(
    () => [resolvedSrc.value, resolvedMode.value],
    async () => {
        if (resolvedMode.value === 'direct') {
            cleanupObserver();
            loadImage();
            return;
        }

        resetImage();
        await nextTick();
        setupObserver();
    },
    { immediate: true }
);

onMounted(() => {
    setupObserver();
});

onUnmounted(() => {
    cleanupObserver();
    clearFallbackTimer();
});
</script>

<style scoped>
/* 深色主题：将浅色缺省封面占位图压暗为深灰，避免卡片大片亮白 */
html.dark .image-placeholder {
    filter: brightness(0.16) contrast(1.15);
}
</style>
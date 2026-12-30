<template>
    <div class="m-3 sm:m-4">
        <div class="mb-5 flex flex-wrap items-center justify-end gap-2 sm:gap-3">
                    <!-- 删除模式切换按钮 -->
                    <button @click="deleteMode = !deleteMode"
                        :class="deleteMode ? 'bg-red-600 hover:bg-red-700' : 'bg-gray-600 hover:bg-gray-700'"
                        class="text-white px-3 md:px-4 py-2 rounded-lg transition-colors duration-200 flex items-center gap-2"
                        :title="deleteMode ? t('common.cancel') : t('subscription.editMode')">
                        <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path v-if="!deleteMode" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                d="M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z" />
                            <path v-else stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                d="M6 18L18 6M6 6l12 12" />
                        </svg>
                        <span class="hidden md:inline">{{ deleteMode ? t('common.cancel') : t('subscription.editMode') }}</span>
                    </button>

                    <!-- 创建订阅按钮 -->
                    <button @click="showCreateModal = true"
                        class="bg-purple-600 hover:bg-purple-700 text-white px-3 md:px-4 py-2 rounded-lg transition-colors duration-200 flex items-center gap-2"
                        :title="t('subscription.createSubscription')">
                        <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                d="M12 6v6m0 0v6m0-6h6m-6 0H6" />
                        </svg>
                        <span class="hidden md:inline">{{ t('subscription.createSubscription') }}</span>
                    </button>
        </div>

        <!-- 订阅列表 -->
        <div class="mb-12">
            <div class="grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4 lg:grid-cols-4 lg:gap-6">
                <div v-for="subscription in subscriptionList" :key="subscription.id"
                    class="bg-white rounded-lg shadow-lg overflow-hidden hover:shadow-xl transition-shadow duration-300 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">

                    <!-- 图片/头像区域 - 统一高度 -->
                    <div class="relative h-32 bg-gray-100 dark:border-b dark:border-white/[0.07] dark:bg-zinc-800 sm:h-48">
                        <!-- UP主类型 - 圆形头像 + 主色背景 -->
                        <div v-if="subscription.type === 'up'"
                            class="subscription-up-bg w-full h-full flex items-center justify-center transition-colors duration-300"
                            :style="{
                                '--subscription-tint': getDominantColor(subscription, false),
                                '--subscription-tint-dark': getDominantColor(subscription, true),
                            }">
                            <RouterLink :to="{ name: 'subscription-id', params: { id: subscription.id } }"
                                class="block hover:opacity-90 transition-opacity duration-200">
                                <div class="w-20 h-20 rounded-full overflow-hidden border-2 border-gray-100 shadow-lg dark:border-white/[0.08] sm:w-32 sm:h-32 sm:border-4">
                                    <Image :src="subscription.cover_info?.image_url || '/assets/images/notfound.webp'"
                                        :title="subscription.name"
                                        class="w-full h-full object-cover select-none pointer-events-none" />
                                </div>
                            </RouterLink>
                        </div>

                        <!-- 剧集/系列类型 - 横板封面 -->
                        <RouterLink v-else :to="{ name: 'subscription-id', params: { id: subscription.id } }"
                            class="block w-full h-full hover:opacity-90 transition-opacity duration-200">
                            <Image :src="subscription.cover_info?.image_url || '/assets/images/notfound.webp'"
                                :title="subscription.name"
                                class="w-full h-full object-cover select-none pointer-events-none" />
                        </RouterLink>

                        <!-- 状态标签 - 统一位置 -->
                        <div class="absolute top-2 right-2">
                            <button @click="toggleStatus(subscription.id, subscription.status)"
                                :class="subscription.status === 1 ? 'bg-green-500 hover:bg-green-600' : 'bg-red-500 hover:bg-red-600'"
                                class="text-white text-xs px-2 py-1 rounded-full select-none cursor-pointer transition-colors duration-200 shadow-md">
                                {{ subscription.status === 1 ? t('subscription.enabled') : t('subscription.disabled') }}
                            </button>
                        </div>

                        <!-- 类型标签 - 统一位置 -->
                        <div class="absolute top-2 left-2">
                            <span :class="{
                                    'bg-blue-500': subscription.type === 'up',
                                    'bg-pink-500': subscription.type === 'favorite',
                                    'bg-orange-500': ['series', 'seasons'].includes(subscription.type)
                                }"
                                class="text-white text-xs px-2 py-1 rounded-full select-none shadow-md">
                                {{ subscription.type === 'up' ? t('subscription.upMaster') : t('subscription.' + subscription.type) }}
                            </span>
                        </div>

                        <!-- 视频数量 - 统一位置 -->
                        <div class="absolute bottom-2 right-2">
                            <span class="bg-black bg-opacity-70 text-white text-sm px-2 py-1 rounded select-none shadow-md">
                                {{ subscription.total }} {{ t('subscription.videoCount') }}
                            </span>
                        </div>
                    </div>

                    <!-- 内容区域 - 统一样式 -->
                    <div class="p-3 sm:p-4">
                        <h3 class="font-semibold text-gray-800 mb-2 line-clamp-2 min-h-[2.5rem] flex items-center text-sm sm:text-base dark:text-zinc-100"
                            :title="subscription.name">
                            <RouterLink :to="{ name: 'subscription-id', params: { id: subscription.id } }"
                                class="hover:text-purple-600 transition-colors duration-200">
                                {{ subscription.name }}
                            </RouterLink>
                        </h3>

                        <p v-if="subscription.description"
                            class="text-xs sm:text-sm text-gray-600 mb-3 line-clamp-2 min-h-[2.5rem] dark:text-zinc-300">
                            {{ subscription.description }}
                        </p>
                        <p v-else class="text-sm text-gray-600 mb-3 min-h-[2.5rem] dark:text-zinc-300">
                            &nbsp;
                        </p>

                        <div class="text-xs text-gray-500 space-y-1 dark:text-zinc-400">
                            <div class="flex justify-between">
                                <span>ID:</span>
                                <span>{{ subscription.mid }}</span>
                            </div>
                            <div class="flex justify-between">
                                <span>{{ t('subscription.lastCheck') }}:</span>
                                <span>{{ subscription.last_check_at }}</span>
                            </div>
                        </div>

                        <!-- 操作按钮 - 只在删除模式下显示 -->
                        <div v-if="deleteMode" class="mt-4 flex gap-2">
                            <button @click="deleteSubscription(subscription.id)"
                                class="flex-1 bg-red-500 hover:bg-red-600 text-white px-3 py-2 rounded text-sm transition-colors duration-200 flex items-center justify-center gap-1">
                                <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" 
                                        d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                                </svg>
                                {{ t('subscription.delete') }}
                            </button>
                        </div>
                    </div>
                </div>
            </div>
        </div>

        <!-- 创建订阅模态框（固定高度 + 头尾固定 + 中间表单区滚动） -->
        <BaseModal v-model="showCreateModal" max-width-class="max-w-md"
            panel-class="subscription-modal-panel flex h-[520px] max-h-[calc(100vh-2rem)] flex-col overflow-hidden sm:h-[460px]">
            <!-- 固定标题栏 -->
            <div class="flex shrink-0 items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-white/[0.08] sm:px-6">
                <h2 class="min-w-0 truncate text-lg font-semibold text-gray-900 dark:text-zinc-100">{{ t('subscription.createNewSubscription') }}</h2>
                <button type="button" @click="showCreateModal = false"
                    class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-purple-500/60 dark:text-zinc-400 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100"
                    :aria-label="t('common.close')">
                    <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
                    </svg>
                </button>
            </div>

            <form @submit.prevent="createSubscription" class="flex min-h-0 flex-1 flex-col">
                <!-- 中间滚动表单体（px 预留聚焦 ring 空间） -->
                <div class="min-h-0 flex-1 overflow-y-auto px-5 py-4 sm:px-6">
                    <div class="mb-4">
                        <label class="mb-2 block text-sm font-medium text-gray-700 dark:text-zinc-300">
                            {{ t('subscription.subscriptionType') }}
                        </label>
                        <!-- 苹果风格分段滑块：等宽网格 + 绝对定位滑块，不依赖 DOM 像素测量 -->
                        <div role="radiogroup" :aria-label="t('subscription.subscriptionType')"
                            class="relative grid select-none rounded-xl border border-transparent bg-zinc-200/75 p-1 dark:border-white/[0.08] dark:bg-zinc-950/90"
                            :style="{ gridTemplateColumns: `repeat(${subscriptionTypeOptions.length}, minmax(0, 1fr))` }">
                            <span aria-hidden="true"
                                class="pointer-events-none absolute inset-y-1 left-1 rounded-[10px] border border-transparent bg-white shadow-sm ring-1 ring-black/[0.06] transition-transform duration-200 ease-[cubic-bezier(0.25,0.8,0.25,1)] motion-reduce:transition-none dark:border-white/[0.14] dark:bg-zinc-800 dark:shadow-sm dark:ring-0"
                                :style="segmentedThumbStyle"></span>
                            <button v-for="(option, index) in subscriptionTypeOptions" :key="option.value"
                                :ref="(el) => setTypeOptionRef(el, index)" type="button" role="radio"
                                :aria-checked="newSubscription.type === option.value"
                                :tabindex="activeTypeIndex === index ? 0 : -1" :title="option.label"
                                class="relative z-10 inline-flex h-8 min-w-0 items-center justify-center truncate whitespace-nowrap rounded-[10px] px-1 text-[11px] leading-none transition-colors duration-200 select-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-purple-500/60 sm:h-9 sm:text-xs"
                                :class="newSubscription.type === option.value
                                    ? 'font-medium text-zinc-900 dark:text-zinc-100'
                                    : 'text-zinc-500 hover:text-zinc-700 dark:text-zinc-400 dark:hover:text-zinc-200'"
                                @click="selectSubscriptionType(option.value)" @keydown="onTypeKeydown">
                                {{ option.label }}
                            </button>
                        </div>
                    </div>

                    <div>
                        <label class="mb-2 block text-sm font-medium text-gray-700 dark:text-zinc-300">
                            {{ t('subscription.subscriptionLink') }}
                        </label>
                        <input v-model="newSubscription.url" type="url" required
                            :placeholder="currentTypePlaceholder"
                            class="w-full rounded-lg border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 placeholder:text-gray-400 focus:border-transparent focus:ring-2 focus:ring-purple-500 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500" />
                        <!-- 当前类型真实支持的链接格式示例（随滑块联动；min-h 预留最高行数，避免切换时控件位移） -->
                        <div class="mt-2 min-h-[120px] rounded-lg border border-gray-200/80 bg-gray-50/80 px-3 py-2 dark:border-white/[0.08] dark:bg-zinc-950/60 sm:min-h-[80px]">
                            <p class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">{{ t('subscription.supportedFormats') }}</p>
                            <ul class="mt-1 space-y-0.5">
                                <li v-for="format in currentTypeFormats" :key="format"
                                    class="break-all font-mono text-xs leading-relaxed text-gray-600 dark:text-zinc-300">
                                    {{ format }}
                                </li>
                            </ul>
                        </div>
                    </div>
                </div>

                <!-- 固定底部操作栏 -->
                <div class="flex shrink-0 flex-col-reverse gap-2 border-t border-gray-200 px-5 py-3 dark:border-white/[0.08] sm:flex-row sm:px-6">
                    <button type="button" @click="showCreateModal = false"
                        class="inline-flex h-10 w-full shrink-0 items-center justify-center rounded-lg border border-gray-200 px-4 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 dark:border-white/[0.12] dark:bg-zinc-700/40 dark:text-zinc-200 dark:hover:bg-zinc-700/70 sm:flex-1 sm:w-auto">
                        {{ t('common.cancel') }}
                    </button>
                    <button type="submit"
                        class="inline-flex h-10 w-full shrink-0 items-center justify-center rounded-lg bg-purple-600 px-4 text-sm font-medium text-white transition-colors hover:bg-purple-700 sm:flex-1 sm:w-auto">
                        {{ t('subscription.createNewSubscription') }}
                    </button>
                </div>
            </form>
        </BaseModal>
        <div class="m-4 relative">
            <transition 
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
                    class="fixed bottom-20 right-4 z-50 p-3 bg-white border border-gray-200 rounded-full shadow-lg hover:shadow-xl hover:bg-gray-50 transition-all group dark:border-white/[0.12] dark:bg-zinc-900 dark:hover:bg-zinc-800/75 sm:right-6"
                    :aria-label="t('common.backToTop')"
                >
                    <svg xmlns="http://www.w3.org/2000/svg" class="h-6 w-6 text-gray-500 group-hover:text-purple-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 10l7-7m0 0l7 7m-7-7v18" />
                    </svg>
                </button>
            </transition>
        </div>
    </div>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted } from 'vue';
import { useI18n } from 'vue-i18n';
import Image from '@/components/Image.vue';
import BaseModal from '@/components/BaseModal.vue';
import { createNewSubscription, getSubscriptionList, removeSubscription, updateSubscription, type Subscription } from '@/api/subscription';
import { RouterLink } from 'vue-router';
import { confirmDialog } from '@/composables/dialog';
import { useToast } from '@/composables/toast';

const { t } = useI18n();
const toast = useToast();

// 响应式数据
const subscriptionList = ref<Subscription[]>([]);
const showCreateModal = ref(false);
const deleteMode = ref(false);
type SubscriptionType = 'up' | 'series' | 'seasons' | 'favorite';

const newSubscription = ref<{ type: SubscriptionType; url: string }>({
    type: 'up',
    url: ''
});

const subscriptionTypeOptions = computed<{ value: SubscriptionType; label: string }[]>(() => [
    { value: 'up', label: t('subscription.types.up') },
    { value: 'series', label: t('subscription.types.series') },
    { value: 'seasons', label: t('subscription.types.seasons') },
    { value: 'favorite', label: t('subscription.types.favorite') },
]);

const activeTypeIndex = computed(() => {
    const index = subscriptionTypeOptions.value.findIndex((option) => option.value === newSubscription.value.type);
    return index >= 0 ? index : 0;
});

/** 滑块宽度按选项数量等分（轨道 p-1 共 0.5rem），位移按 activeIndex × 滑块自身宽度计算 */
const segmentedThumbStyle = computed(() => {
    const count = subscriptionTypeOptions.value.length || 1;
    return {
        width: `calc(${100 / count}% - ${0.5 / count}rem)`,
        transform: `translateX(calc(${activeTypeIndex.value} * 100%))`,
    };
});

const currentTypeFormats = computed<string[]>(() => {
    switch (newSubscription.value.type) {
        case 'series':
            return [t('subscription.linkFormats.series')];
        case 'seasons':
            return [t('subscription.linkFormats.seasons')];
        case 'favorite':
            return [t('subscription.linkFormats.favoriteFid'), t('subscription.linkFormats.favoriteMl')];
        default:
            return [t('subscription.linkFormats.upPrimary'), t('subscription.linkFormats.upUpload')];
    }
});

const currentTypePlaceholder = computed(() => {
    switch (newSubscription.value.type) {
        case 'series':
            return t('subscription.linkPlaceholders.series');
        case 'seasons':
            return t('subscription.linkPlaceholders.seasons');
        case 'favorite':
            return t('subscription.linkPlaceholders.favorite');
        default:
            return t('subscription.linkPlaceholders.up');
    }
});

const typeOptionRefs = ref<HTMLButtonElement[]>([]);
const setTypeOptionRef = (el: any, index: number) => {
    if (el) typeOptionRefs.value[index] = el as HTMLButtonElement;
};

const selectSubscriptionType = (type: SubscriptionType) => {
    newSubscription.value.type = type;
};

const moveSubscriptionType = (offset: number) => {
    const count = subscriptionTypeOptions.value.length;
    if (count === 0) return;
    const next = (activeTypeIndex.value + offset + count) % count;
    newSubscription.value.type = subscriptionTypeOptions.value[next].value;
    typeOptionRefs.value[next]?.focus();
};

const onTypeKeydown = (event: KeyboardEvent) => {
    if (event.key === 'ArrowLeft') {
        event.preventDefault();
        moveSubscriptionType(-1);
    } else if (event.key === 'ArrowRight') {
        event.preventDefault();
        moveSubscriptionType(1);
    }
};

// 创建订阅
const createSubscription = async () => {
    if (!newSubscription.value.url.trim()) {
        toast.error(t('subscription.enterSubscriptionLink'));
        return;
    }
    try {
        await createNewSubscription(newSubscription.value);
    } catch (error) {
        console.error(error);
        toast.error(t('subscription.createSubscriptionFailed'));
        return;
    }

    refreshSubscriptionList();
    // 重置表单并关闭模态框
    newSubscription.value = { type: 'up', url: '' };
    showCreateModal.value = false;
};

// 删除订阅
const deleteSubscription = async (id: number) => {
    const ok = await confirmDialog({
        title: t('subscription.delete'),
        message: t('subscription.confirmDelete'),
        danger: true,
    });
    if (!ok) return;
    try {
        await removeSubscription(id);
        const index = subscriptionList.value.findIndex(sub => sub.id === id);
        if (index > -1) {
            subscriptionList.value.splice(index, 1);
        }
    } catch (error) {
        console.error('删除订阅失败:', error);
        toast.error(t('subscription.deleteSubscriptionFailed'));
    }
};

// 切换订阅状态
const toggleStatus = async (id: number, currentStatus: number) => {
    try {
        const newStatus = currentStatus === 1 ? 0 : 1;
        await updateSubscription(id, { status: newStatus });

        // 更新本地状态
        const subscription = subscriptionList.value.find(sub => sub.id === id);
        if (subscription) {
            subscription.status = newStatus;
        }

        console.log('状态切换成功:', id, newStatus);
    } catch (error) {
        console.error('状态切换失败:', error);
    }
};

// 获取并处理主色调：浅色模式提亮柔和，深色模式压暗避免大片亮白背景
const getDominantColor = (subscription: any, dark = false): string => {
    const dominantColor = subscription.dominant_color;
    if (!dominantColor) {
        return dark ? '#1b2028' : '#f3f4f6';
    }

    try {
        const hex = dominantColor.replace('#', '');
        const r = parseInt(hex.substring(0, 2), 16);
        const g = parseInt(hex.substring(2, 4), 16);
        const b = parseInt(hex.substring(4, 6), 16);
        if ([r, g, b].some(n => Number.isNaN(n))) {
            return dark ? '#1b2028' : '#f3f4f6';
        }

        if (dark) {
            const newR = Math.min(255, r * 0.26 + 14);
            const newG = Math.min(255, g * 0.26 + 14);
            const newB = Math.min(255, b * 0.26 + 14);
            return `rgb(${Math.round(newR)}, ${Math.round(newG)}, ${Math.round(newB)})`;
        }

        const lighten = 0.5;
        const newR = Math.min(255, r + (255 - r) * lighten);
        const newG = Math.min(255, g + (255 - g) * lighten);
        const newB = Math.min(255, b + (255 - b) * lighten);
        return `rgb(${Math.round(newR)}, ${Math.round(newG)}, ${Math.round(newB)})`;
    } catch (error) {
        console.error('处理颜色失败:', error);
        return dark ? '#1b2028' : '#f3f4f6';
    }
};


const refreshSubscriptionList = async () => {
    try {
        const data = await getSubscriptionList();
        subscriptionList.value = data;
    } catch (error) {
        console.error(error);
    }
}

// --- 新增：返回顶部功能状态与方法 ---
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

// 组件挂载时加载数据
onMounted(() => {
    refreshSubscriptionList();
    // 监听滚动事件
    window.addEventListener('scroll', handleScroll);
});

onUnmounted(() => {
    // 移除滚动监听
    window.removeEventListener('scroll', handleScroll);
});
</script>

<style scoped>
/* 本弹窗面板视口安全上限：vh 兜底 + dvh（移动端 Safari 地址栏/软键盘）增强 */
.subscription-modal-panel.subscription-modal-panel {
    max-height: calc(100vh - 2rem);
}
@supports (height: 100dvh) {
    .subscription-modal-panel.subscription-modal-panel {
        max-height: calc(100dvh - 2rem);
    }
}

.line-clamp-1 {
    display: -webkit-box;
    -webkit-line-clamp: 1;
    -webkit-box-orient: vertical;
    overflow: hidden;
}

.line-clamp-2 {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
}

</style>

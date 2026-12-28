<template>
    <div class="m-3 sm:m-4">
        <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 w-full gap-3 sm:gap-4" @dragover.prevent @drop="onDragEnd">
            
            <div class="flex flex-col relative bg-white dark:bg-gray-900 dark:border dark:border-gray-800 p-2 rounded-lg transition-transform duration-200 cursor-move select-none"
                 v-for="(item, index) in favList" :key="item.id"
                 draggable="true"
                 @dragstart="onDragStart(index, $event)" 
                 @dragenter.prevent="onDragEnter(index)"
                 @dragover.prevent
                 :class="{'opacity-40 scale-95 border-2 border-dashed border-blue-400': dragIndex === index}"
            >
                <RouterLink 
                    draggable="false"
                    :to="item.id > 0 ? `/fav/${item.id}` : `/subscription/${Math.abs(item.id)}`" 
                    :class="{'pointer-events-none': dragIndex !== null}"
                >
                    <div class="image-container rounded-lg overflow-hidden" :style="{ aspectRatio: '4/3' }">
                        <Image class="w-full h-full object-cover transition-all duration-300"
                            draggable="false"
                            :class="{'hover:scale-105': dragIndex === null}" 
                            :src="homeCover(item)"
                            :fallback-src="'/assets/images/notfound.webp'"
                            :title="item.title" 
                            referrerpolicy="no-referrer"
                            @error="onCoverError(item)" />
                    </div>
                </RouterLink>
                
                <span class="mt-2 sm:mt-4 text-center font-sans text-sm sm:text-base line-clamp-2" :title="item.title">{{ item.title }}</span>
                
                <div class="mt-2 flex flex-wrap justify-between gap-x-2 text-[11px] sm:text-xs text-gray-400 px-1">
                    <span>{{ t('home.created') }}: {{ formatTimestamp(item.ctime, "yyyy.mm.dd") }}</span>
                    <span>{{ t('home.updated') }}: {{ formatTimestamp(item.mtime, "yyyy.mm.dd") }}</span>
                </div>
                
                <span class="text-sm text-white bg-gray-600 rounded-lg w-10 text-center absolute top-4 right-4 pointer-events-none">
                    {{ item.media_count }}
                </span>
            </div>
        </div>
    </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onActivated, onDeactivated, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import type { Favorite } from '@/api/fav';

const { t } = useI18n();

const favList = ref<Favorite[]>([]);

// 收藏夹封面加载失败时，懒加载该收藏夹内最新视频的封面作为兜底（不改变 /api/fav 契约字段）
const fallbackCovers = ref<Record<number, string>>({});
const fallbackLoading = new Set<number>();
const homeCover = (item: Favorite): string => {
    const raw = fallbackCovers.value[item.id] || item.cover || '';
    if (!raw) return '/assets/images/notfound.webp';
    return raw.startsWith('http') ? raw : image(raw);
};
const onCoverError = async (item: Favorite) => {
    if (item.id <= 0 || fallbackLoading.has(item.id) || fallbackCovers.value[item.id]) return;
    fallbackLoading.add(item.id);
    try {
        const list = await getFavVideos(item.id);
        const latest = (list ?? []).find(video => (video.cover_image_url || video.cover || '').trim() !== '');
        const raw = latest?.cover_image_url || latest?.cover || '';
        if (raw) fallbackCovers.value = { ...fallbackCovers.value, [item.id]: raw };
    } catch (e) {
        console.error('加载收藏夹兜底封面失败:', e);
    } finally {
        fallbackLoading.delete(item.id);
    }
};

// 【第20项】首页滚动位置恢复：keep-alive 页面切走时记录窗口滚动位置，返回时还原
const savedScrollY = ref(0);
onActivated(() => {
    nextTick(() => window.scrollTo(0, savedScrollY.value));
});
onDeactivated(() => {
    savedScrollY.value = window.scrollY;
});

import { formatTimestamp, image } from "../lib/helper"
import Image from '@/components/Image.vue';
import { getFavList, getFavVideos, reorderFavs } from '@/api/fav';


getFavList().then((result) => {
    favList.value = result
})

// === 【新增】拖拽排序逻辑 ===
const dragIndex = ref<number | null>(null);

// 【修改】接收 event，并强制写入拖拽数据（标准 HTML5 拖拽要求）
const onDragStart = (index: number, event: DragEvent) => {
    dragIndex.value = index;
    if (event.dataTransfer) {
        event.dataTransfer.effectAllowed = 'move';
        // 写入一个空数据，这是激活完美拖拽的“钥匙”
        event.dataTransfer.setData('text/plain', index.toString());
    }
};

const onDragEnter = (index: number) => {
    // 移除 item.id < 0 的限制
    if (dragIndex.value === null || dragIndex.value === index) return;
    
    const draggedItem = favList.value[dragIndex.value];
    favList.value.splice(dragIndex.value, 1);
    favList.value.splice(index, 0, draggedItem);
    
    dragIndex.value = index; 
};

const onDragEnd = async () => {
    if (dragIndex.value === null) return;
    dragIndex.value = null;
    
    // 去掉 filter 拦截，直接把所有正负数混合的 ID 发给后端
    const newOrderIds = favList.value.map(item => item.id);
    
    try {
        await reorderFavs(newOrderIds);
    } catch (e) {
        console.error('排序保存失败！', e);
    }
};
</script>

<style scoped>
/* 样式代码 */
</style>
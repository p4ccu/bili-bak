<template>
    <div class="m-3 sm:m-4">
        <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 w-full gap-3 sm:gap-4" @dragover.prevent @drop="onDragEnd">
            
            <div class="flex flex-col relative bg-white dark:border dark:border-white/[0.08] dark:bg-zinc-900 p-2 rounded-lg transition-transform duration-200 cursor-move select-none dark:shadow-lg dark:shadow-black/30 dark:hover:border-white/[0.15]"
                 v-for="(item, index) in displayedFavList" :key="item.id"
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
                
                <span class="mt-2 sm:mt-4 text-center font-sans text-sm sm:text-base line-clamp-2 dark:text-zinc-200" :title="item.title">{{ item.title }}</span>
                
                <div class="mt-2 flex flex-wrap justify-between gap-x-2 text-[11px] sm:text-xs text-gray-400 px-1 dark:text-zinc-400">
                    <span>{{ t('home.created') }}: {{ formatTimestamp(item.ctime, "yyyy.mm.dd") }}</span>
                    <span>{{ t('home.updated') }}: {{ formatTimestamp(item.mtime, "yyyy.mm.dd") }}</span>
                </div>
                
                <span class="text-sm text-white bg-gray-600 rounded-lg w-10 text-center absolute top-4 right-4 pointer-events-none dark:bg-zinc-700">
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
import { getFavList, getFavVideos, reorderFavs } from '@/api/fav';
import { getSettings } from '@/api/settings';
import { formatTimestamp, image } from '../lib/helper';
import Image from '@/components/Image.vue';

const { t } = useI18n();

const favList = ref<Favorite[]>([]);
// 设置页「按收藏夹排除」选中的 ID（正数为收藏夹、负数为订阅）：首页隐藏这些条目
const excludedFavIds = ref<Set<number>>(new Set());
const isExcludedFav = (id: number | string) => excludedFavIds.value.has(Number(id));
const displayedFavList = computed(() => favList.value.filter((item) => !isExcludedFav(item.id)));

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

Promise.all([
    getFavList(),
    getSettings().catch(() => null),
]).then(([list, settings]) => {
    const favExclude = (settings as any)?.fav_exclude;
    if (favExclude?.enabled && Array.isArray(favExclude.selected)) {
        excludedFavIds.value = new Set(favExclude.selected.map((v: any) => Number(v)));
    }
    favList.value = list ?? [];
});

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
    if (dragIndex.value === null || dragIndex.value === index) return;

    const visible = displayedFavList.value;
    const draggedItem = visible[dragIndex.value];
    const targetItem = visible[index];
    if (!draggedItem || !targetItem) return;

    const movingDown = dragIndex.value < index;
    const fromFull = favList.value.findIndex((item) => item.id === draggedItem.id);
    if (fromFull < 0) return;
    favList.value.splice(fromFull, 1);
    const targetFull = favList.value.findIndex((item) => item.id === targetItem.id);
    if (targetFull < 0) {
        favList.value.splice(fromFull, 0, draggedItem);
        return;
    }
    // 在完整列表中移动（保持被隐藏的排除项相对位置不变）：向下拖时插到目标之后，向上拖时插到目标之前
    favList.value.splice(targetFull + (movingDown ? 1 : 0), 0, draggedItem);
    dragIndex.value = displayedFavList.value.findIndex((item) => item.id === draggedItem.id);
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
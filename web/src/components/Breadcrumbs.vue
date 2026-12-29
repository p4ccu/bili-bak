<template>
    <div :class="compact ? 'my-1 flex items-center justify-between gap-2' : 'my-4 flex flex-wrap items-center justify-between gap-2 md:my-6 md:mt-0'">
        <nav :aria-label="t('common.breadcrumb')" class="min-w-0 max-w-full">
            <ol class="flex items-center space-x-1 overflow-hidden" :class="compact ? '' : 'md:space-x-2'">
                <li v-for="(item, index) in items" :key="index" class="flex items-center">
                    <!-- Separator -->
                    <svg v-if="index > 0" class="text-gray-400 flex-shrink-0 dark:text-zinc-500" :class="compact ? 'mx-0.5 h-2.5 w-2.5' : 'mx-1 h-3 w-3'" aria-hidden="true"
                        xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 6 10">
                        <path stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="m1 9 4-4-4-4" />
                    </svg>
                    <!-- Link Item -->
                    <router-link v-if="item.to" :to="item.to"
                        class="inline-flex items-center font-medium text-gray-700 hover:text-blue-600 whitespace-nowrap dark:text-zinc-300 dark:hover:text-sky-400"
                        :class="compact ? 'gap-1 text-xs' : 'gap-1.5 text-sm'">
                        <svg v-if="index === 0" class="text-gray-400 dark:text-zinc-500" :class="compact ? 'h-3.5 w-3.5' : 'h-4 w-4'" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M3.5 10.5L12 3.5l8.5 7M5.5 9.5V20h13V9.5"></path>
                        </svg>
                        {{ item.text }}
                    </router-link>
                    <!-- Current Page Item -->
                    <span v-else class="block truncate font-medium text-gray-500 dark:text-zinc-400"
                        :class="compact ? 'ml-0.5 text-xs' : 'ml-1 text-sm md:ml-2'" :title="item.text">
                        {{ item.text }}
                    </span>
                </li>
            </ol>
        </nav>
        <!-- Actions Slot -->
        <div class="flex max-w-full flex-wrap items-center justify-end gap-2">
            <slot name="actions"></slot>
        </div>
    </div>
</template>

<script lang="ts" setup>
import { useI18n } from 'vue-i18n';

const { t } = useI18n();

interface BreadcrumbItem {
    to?: string;
    text: string;
}

withDefaults(defineProps<{
    items: BreadcrumbItem[];
    compact?: boolean;
}>(), {
    compact: false,
});
</script>

<style scoped></style>
<template>
    <div class="my-4 flex flex-wrap items-center justify-between gap-2 md:my-6 md:mt-0">
        <nav :aria-label="t('common.breadcrumb')" class="min-w-0 max-w-full">
            <ol class="flex items-center space-x-1 overflow-hidden md:space-x-2">
                <li v-for="(item, index) in items" :key="index" class="flex items-center">
                    <!-- Separator -->
                    <svg v-if="index > 0" class="w-3 h-3 text-gray-400 mx-1 flex-shrink-0" aria-hidden="true"
                        xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 6 10">
                        <path stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="m1 9 4-4-4-4" />
                    </svg>
                    <!-- Link Item -->
                    <router-link v-if="item.to" :to="item.to"
                        class="inline-flex items-center gap-1.5 text-sm font-medium text-gray-700 hover:text-blue-600 whitespace-nowrap">
                        <svg v-if="index === 0" class="h-4 w-4 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M3.5 10.5L12 3.5l8.5 7M5.5 9.5V20h13V9.5"></path>
                        </svg>
                        {{ item.text }}
                    </router-link>
                    <!-- Current Page Item -->
                    <span v-else class="ml-1 text-sm font-medium text-gray-500 md:ml-2 block truncate" :title="item.text">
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

defineProps<{
    items: BreadcrumbItem[];
}>();
</script>

<style scoped></style>
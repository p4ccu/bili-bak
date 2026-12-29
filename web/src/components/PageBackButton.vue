<template>
    <button
        type="button"
        @click="goBack"
        class="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-gray-200 text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100"
        :aria-label="t('common.back')"
        :title="t('common.back')"
    >
        <svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M15 19l-7-7 7-7" />
        </svg>
    </button>
</template>

<script lang="ts" setup>
import { useRouter } from 'vue-router';
import { useI18n } from 'vue-i18n';

const props = withDefaults(defineProps<{
    fallback?: string;
}>(), {
    fallback: '/progress',
});

const router = useRouter();
const { t } = useI18n();

const goBack = () => {
    if (window.history.length > 1) router.back();
    else router.push(props.fallback);
};
</script>

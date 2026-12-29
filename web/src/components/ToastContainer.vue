<template>
    <Teleport to="body">
        <div
            class="pointer-events-none fixed inset-x-0 bottom-0 z-[100] p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] md:inset-auto md:bottom-auto md:left-auto md:right-4 md:top-4 md:max-w-md md:p-0"
            role="region"
            aria-live="polite"
            :aria-label="regionLabel"
        >
            <TransitionGroup
                name="toast"
                tag="div"
                class="flex max-h-[50vh] flex-col-reverse gap-2 overflow-y-auto md:max-h-[min(80vh,32rem)] md:flex-col"
            >
                <div
                    v-for="item in toasts"
                    :key="item.id"
                    class="pointer-events-auto flex w-full items-start gap-3 rounded-xl border px-4 py-3 shadow-lg backdrop-blur-sm dark:shadow-2xl dark:shadow-black/60 dark:backdrop-blur-md"
                    :class="toastClass(item.type)"
                >
                    <span class="mt-0.5 shrink-0" aria-hidden="true">
                        <svg v-if="item.type === 'success'" class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.2" d="M5 12l5 5L20 7"></path>
                        </svg>
                        <svg v-else-if="item.type === 'error'" class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 7v6m0 4h.01"></path>
                            <circle cx="12" cy="12" r="9" stroke-width="1.8"></circle>
                        </svg>
                        <svg v-else class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                            <circle cx="12" cy="12" r="9" stroke-width="1.8"></circle>
                            <path stroke-linecap="round" stroke-width="1.8" d="M12 11v6m0-10h.01"></path>
                        </svg>
                    </span>
                    <p class="min-w-0 flex-1 whitespace-pre-line text-sm leading-relaxed">
                        {{ item.message }}
                    </p>
                    <button
                        type="button"
                        class="shrink-0 rounded-md p-1 text-current opacity-60 transition hover:bg-black/5 hover:opacity-100 dark:hover:bg-white/10"
                        :aria-label="closeLabel"
                        @click="dismiss(item.id)"
                    >
                        <span class="block text-lg leading-none">×</span>
                    </button>
                </div>
            </TransitionGroup>
        </div>
    </Teleport>
</template>

<script lang="ts" setup>
import { computed } from 'vue';
import { useI18n } from 'vue-i18n';
import { useToast, type ToastType } from '@/composables/toast';

const { toasts, dismiss } = useToast();
const { t } = useI18n();

const closeLabel = computed(() => t('common.close'));
const regionLabel = computed(() => t('common.notifications'));

function toastClass(type: ToastType): string {
    switch (type) {
        case 'success':
            return 'border-emerald-200/90 bg-emerald-50/95 text-emerald-950 dark:border-emerald-500/30 dark:bg-zinc-800 dark:text-emerald-100';
        case 'error':
            return 'border-red-200/90 bg-red-50/95 text-red-950 dark:border-red-500/30 dark:bg-zinc-800 dark:text-red-100';
        default:
            return 'border-slate-200/90 bg-white/95 text-slate-900 dark:border-white/[0.18] dark:bg-zinc-800 dark:text-zinc-100';
    }
}

</script>

<style scoped>
.toast-move,
.toast-enter-active,
.toast-leave-active {
    transition: opacity 0.25s ease, transform 0.25s ease;
}

.toast-enter-from {
    opacity: 0;
    transform: translateY(8px);
}

@media (min-width: 768px) {
    .toast-enter-from {
        transform: translateX(12px);
    }
}

.toast-leave-to {
    opacity: 0;
    transform: scale(0.98);
}
</style>

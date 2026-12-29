<template>
    <Teleport to="body">
        <Transition name="dialog">
            <div
                v-if="dialog"
                class="fixed inset-0 z-[300] flex items-end justify-center bg-gray-950/50 p-3 backdrop-blur-sm sm:items-center sm:p-4 dark:bg-black/70 dark:backdrop-blur-[2px]"
                role="presentation"
                @click.self="cancel"
            >
                <div
                    class="w-full max-w-sm overflow-hidden rounded-2xl border border-gray-200 bg-white p-5 shadow-2xl dark:border-white/[0.18] dark:bg-zinc-800 dark:shadow-2xl dark:shadow-black/60"
                    role="alertdialog"
                    aria-modal="true"
                    :aria-label="dialog.title || defaultTitle"
                >
                    <div class="flex items-start gap-3">
                        <span
                            class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-full"
                            :class="iconClass"
                            aria-hidden="true"
                        >
                            <svg v-if="dialog.danger || dialog.icon === 'danger'" class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M12 9v3.5m0 3.5h.01M10.3 4.6L3.2 17a2 2 0 001.7 3h14.2a2 2 0 001.7-3L13.7 4.6a2 2 0 00-3.4 0z" />
                            </svg>
                            <svg v-else-if="dialog.icon === 'success'" class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 12l5 5L20 7" />
                            </svg>
                            <svg v-else-if="dialog.icon === 'warning'" class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M12 8v5m0 3h.01M10.3 4.6L3.2 17a2 2 0 001.7 3h14.2a2 2 0 001.7-3L13.7 4.6a2 2 0 00-3.4 0z" />
                            </svg>
                            <svg v-else class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <circle cx="12" cy="12" r="9" stroke-width="1.8" />
                                <path stroke-linecap="round" stroke-width="1.8" d="M12 11v6m0-10h.01" />
                            </svg>
                        </span>
                        <div class="min-w-0 flex-1">
                            <h3 v-if="dialog.title" class="text-base font-semibold leading-snug text-gray-900 dark:text-zinc-100">
                                {{ dialog.title }}
                            </h3>
                            <p
                                class="whitespace-pre-line text-sm leading-relaxed text-gray-600 dark:text-zinc-300"
                                :class="dialog.title ? 'mt-1.5' : ''"
                            >
                                {{ dialog.message }}
                            </p>
                        </div>
                    </div>

                    <div class="mt-5 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                        <button
                            v-if="dialog.showCancel !== false"
                            ref="cancelButtonRef"
                            type="button"
                            class="inline-flex h-10 items-center justify-center rounded-lg border border-gray-200 px-4 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-gray-400 dark:border-white/[0.12] dark:bg-zinc-700/40 dark:text-zinc-200 dark:hover:bg-zinc-700/70"
                            @click="cancel"
                        >
                            {{ dialog.cancelText || t('common.cancel') }}
                        </button>
                        <button
                            ref="confirmButtonRef"
                            type="button"
                            class="inline-flex h-10 items-center justify-center rounded-lg px-4 text-sm font-medium text-white shadow-sm transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-offset-white dark:focus-visible:ring-offset-zinc-800"
                            :class="dialog.danger
                                ? 'bg-red-600 hover:bg-red-700 focus-visible:ring-red-500'
                                : 'bg-blue-600 hover:bg-blue-700 focus-visible:ring-blue-500'"
                            @click="confirm"
                        >
                            {{ dialog.confirmText || t('common.confirm') }}
                        </button>
                    </div>
                </div>
            </div>
        </Transition>
    </Teleport>
</template>

<script lang="ts" setup>
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { activeDialog, resolveDialog } from '@/composables/dialog';

const { t } = useI18n();
const dialog = activeDialog;
const confirmButtonRef = ref<HTMLButtonElement | null>(null);
const cancelButtonRef = ref<HTMLButtonElement | null>(null);
const defaultTitle = computed(() => t('common.info'));

const iconClass = computed(() => {
    if (dialog.value?.danger || dialog.value?.icon === 'danger') {
        return 'bg-red-50 text-red-600 dark:bg-red-500/15 dark:text-red-300';
    }
    if (dialog.value?.icon === 'success') {
        return 'bg-emerald-50 text-emerald-600 dark:bg-emerald-500/15 dark:text-emerald-300';
    }
    if (dialog.value?.icon === 'warning') {
        return 'bg-amber-50 text-amber-600 dark:bg-amber-500/15 dark:text-amber-300';
    }
    return 'bg-blue-50 text-blue-600 dark:bg-blue-500/15 dark:text-blue-300';
});

const confirm = () => resolveDialog(true);
const cancel = () => resolveDialog(false);

const onKeydown = (event: KeyboardEvent) => {
    if (!dialog.value) return;
    if (event.key === 'Escape') {
        event.preventDefault();
        cancel();
    }
};

watch(dialog, (value) => {
    document.body.classList.toggle('dialog-open', !!value);
    if (value) {
        nextTick(() => {
            if (value.showCancel === false) confirmButtonRef.value?.focus();
            else cancelButtonRef.value?.focus();
        });
    }
});

onMounted(() => window.addEventListener('keydown', onKeydown));
onUnmounted(() => {
    window.removeEventListener('keydown', onKeydown);
    document.body.classList.remove('dialog-open');
});
</script>

<style scoped>
.dialog-enter-active,
.dialog-leave-active {
    transition: opacity 0.18s ease;
}
.dialog-enter-active > div,
.dialog-leave-active > div {
    transition: transform 0.18s ease, opacity 0.18s ease;
}
.dialog-enter-from,
.dialog-leave-to {
    opacity: 0;
}
.dialog-enter-from > div,
.dialog-leave-to > div {
    opacity: 0;
    transform: translateY(8px) scale(0.98);
}
</style>


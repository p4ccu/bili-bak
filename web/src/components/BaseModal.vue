<template>
    <Teleport to="body">
        <Transition name="modal">
            <div
                v-if="modelValue"
                class="fixed inset-0 z-[200] flex items-end justify-center overflow-y-auto bg-gray-950/50 p-3 backdrop-blur-sm sm:items-center sm:p-4 dark:bg-black/70 dark:backdrop-blur-[2px]"
                role="presentation"
                @click.self="close"
            >
                <div
                    class="my-auto w-full overflow-y-auto rounded-2xl border border-gray-200 bg-white p-5 shadow-2xl dark:border-white/[0.18] dark:bg-zinc-800 dark:shadow-2xl dark:shadow-black/60 sm:p-6"
                    :class="maxWidthClass"
                    role="dialog"
                    aria-modal="true"
                >
                    <slot />
                </div>
            </div>
        </Transition>
    </Teleport>
</template>

<script lang="ts" setup>
import { onUnmounted, watch } from 'vue';

const props = withDefaults(defineProps<{
    modelValue: boolean;
    maxWidthClass?: string;
}>(), {
    maxWidthClass: 'max-w-md',
});

const emit = defineEmits<{
    (e: 'update:modelValue', value: boolean): void;
    (e: 'close'): void;
}>();

const close = () => {
    emit('update:modelValue', false);
    emit('close');
};

const onKeydown = (event: KeyboardEvent) => {
    if (event.key === 'Escape' && props.modelValue) {
        event.preventDefault();
        close();
    }
};

watch(() => props.modelValue, (open) => {
    document.body.classList.toggle('modal-open', open);
});

onUnmounted(() => {
    document.body.classList.remove('modal-open');
    window.removeEventListener('keydown', onKeydown);
});

window.addEventListener('keydown', onKeydown);
</script>

<style scoped>
.modal-enter-active,
.modal-leave-active {
    transition: opacity 0.18s ease;
}
.modal-enter-active > div,
.modal-leave-active > div {
    transition: transform 0.18s ease, opacity 0.18s ease;
}
.modal-enter-from,
.modal-leave-to {
    opacity: 0;
}
.modal-enter-from > div,
.modal-leave-to > div {
    opacity: 0;
    transform: translateY(8px) scale(0.98);
}
</style>

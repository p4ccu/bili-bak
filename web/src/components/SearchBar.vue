<template>
    <div>
        <div class="relative">
            <svg
                class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400 dark:text-zinc-500"
                fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"
            >
                <circle cx="11" cy="11" r="6.5" stroke-width="1.8"></circle>
                <path stroke-linecap="round" stroke-width="1.8" d="M16 16l4 4"></path>
            </svg>
            <input
                ref="inputRef"
                :value="modelValue"
                type="search"
                :placeholder="placeholder"
                class="w-full rounded-lg border border-gray-200 bg-gray-50 py-2 pl-9 pr-9 text-sm text-gray-800 outline-none transition-colors placeholder:text-gray-400 focus:border-gray-300 focus:bg-white focus:ring-0 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100 dark:placeholder:text-zinc-500 dark:focus:border-sky-500/70 dark:focus:bg-zinc-950/90"
                @input="onInput"
                @keydown.enter.prevent="$emit('enter')"
                @keydown.esc="$emit('esc')"
            />
            <button
                v-if="modelValue"
                type="button"
                @click="$emit('clear')"
                class="absolute right-2.5 top-1/2 flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded text-gray-400 transition-colors hover:bg-gray-200 hover:text-gray-600 dark:text-zinc-400 dark:hover:bg-zinc-700/70 dark:hover:text-zinc-100"
                :title="t('common.clearSearch')"
                :aria-label="t('common.clearSearch')"
            >
                <svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path stroke-linecap="round" stroke-width="2" d="M6 6l12 12M18 6L6 18"></path>
                </svg>
            </button>
        </div>

        <div v-if="modelValue && resultCount > 0" class="mt-1.5 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-zinc-400">
            <span>{{ resultFoundText }}</span>
            <span v-if="currentIndex >= 0" class="font-medium text-blue-600 dark:text-sky-400">
                {{ currentIndex + 1 }}/{{ resultCount }}
            </span>
            <span v-if="navigateHintText" class="text-gray-400 dark:text-zinc-500">{{ navigateHintText }}</span>
        </div>

        <div v-else-if="modelValue && resultCount === 0" class="mt-1.5 text-xs text-red-600 dark:text-red-300">
            {{ noResultText }}
        </div>

        <div v-else-if="idleHintText" class="mt-1.5 text-xs text-gray-500 dark:text-zinc-400">
            {{ idleHintText }}
        </div>
    </div>
</template>

<script lang="ts" setup>
import { ref } from 'vue';
import { useI18n } from 'vue-i18n';

const { t } = useI18n();

const props = withDefaults(defineProps<{
    modelValue: string;
    placeholder: string;
    resultCount: number;
    currentIndex: number;
    resultFoundText: string;
    noResultText: string;
    navigateHintText?: string;
    idleHintText?: string;
}>(), {
    navigateHintText: '',
    idleHintText: '',
});

const emit = defineEmits<{
    (e: 'update:modelValue', value: string): void;
    (e: 'enter'): void;
    (e: 'esc'): void;
    (e: 'clear'): void;
}>();

const inputRef = ref<HTMLInputElement | null>(null);

const onInput = (event: Event) => {
    emit('update:modelValue', (event.target as HTMLInputElement).value);
};

const focusInput = () => {
    inputRef.value?.focus();
};

const selectInput = () => {
    inputRef.value?.select();
};

defineExpose({
    focusInput,
    selectInput,
});
</script>

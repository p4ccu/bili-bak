import { ref } from 'vue';

export type DialogIcon = 'info' | 'warning' | 'danger' | 'success';

export interface DialogOptions {
    title?: string;
    message: string;
    confirmText?: string;
    cancelText?: string;
    /** 危险操作（红色确认按钮 + 警示图标） */
    danger?: boolean;
    /** 默认 true；false 为单按钮提示框 */
    showCancel?: boolean;
    icon?: DialogIcon;
}

export interface ActiveDialog extends DialogOptions {
    id: number;
    resolve: (confirmed: boolean) => void;
}

/** 当前展示的全局弹窗（由 AppDialog.vue 渲染） */
export const activeDialog = ref<ActiveDialog | null>(null);

let nextId = 1;
const queue: ActiveDialog[] = [];

function showNext(): void {
    activeDialog.value = queue.shift() ?? null;
}

/** 统一确认弹窗：替代 window.confirm，返回是否点击确认。
 *  所有页面共用同一套毛玻璃/深色适配样式，避免浏览器原生弹窗。 */
export function confirmDialog(input: string | DialogOptions): Promise<boolean> {
    const opts: DialogOptions = typeof input === 'string' ? { message: input } : input;
    return new Promise<boolean>((resolve) => {
        queue.push({ ...opts, id: nextId++, resolve });
        if (!activeDialog.value) showNext();
    });
}

/** 统一提示弹窗：替代 window.alert（单按钮，Promise 在关闭后 resolve）。 */
export function alertDialog(input: string | DialogOptions): Promise<void> {
    const opts: DialogOptions = typeof input === 'string' ? { message: input } : input;
    return confirmDialog({ ...opts, showCancel: false }).then(() => undefined);
}

/** 关闭当前弹窗并继续队列中的下一个。 */
export function resolveDialog(confirmed: boolean): void {
    const current = activeDialog.value;
    if (!current) return;
    activeDialog.value = null;
    current.resolve(confirmed);
    showNext();
}

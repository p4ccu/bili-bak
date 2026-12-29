<template>
    <div class="min-h-screen bg-gray-100 p-4 md:p-6 dark:bg-zinc-950">
        <div class="max-w-5xl mx-auto">
            <div class="flex flex-col md:flex-row md:items-end md:justify-between gap-4 mb-6">
                <div>
                    <h1 class="text-2xl md:text-3xl font-bold text-gray-800 flex items-center gap-2 dark:text-zinc-100">
                        {{ t('cookie.title') }}
                    </h1>
                    <p class="text-sm text-gray-500 mt-1 dark:text-zinc-400">{{ t('cookie.subtitle') }}</p>
                </div>
                <button @click="refreshAll" :disabled="refreshing"
                    class="inline-flex items-center justify-center gap-2 px-4 py-2 rounded-lg border border-gray-300 bg-white text-sm text-gray-600 hover:bg-gray-50 transition disabled:opacity-60 disabled:cursor-not-allowed dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:border-white/20 dark:hover:bg-zinc-700/70">
                    <svg :class="['w-4 h-4', refreshing ? 'animate-spin' : '']" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
                    </svg>
                    {{ refreshing ? t('cookie.refreshing') : t('cookie.refresh') }}
                </button>
            </div>

            <transition
                enter-active-class="transition duration-200 ease-out"
                enter-from-class="-translate-y-2 opacity-0"
                enter-to-class="translate-y-0 opacity-100"
                leave-active-class="transition duration-150 ease-in"
                leave-from-class="translate-y-0 opacity-100"
                leave-to-class="-translate-y-2 opacity-0">
                <div v-if="notice" :class="[
                    'mb-5 flex items-start justify-between gap-3 rounded-lg border px-4 py-3 text-sm shadow-sm',
                    notice.error ? 'bg-red-50 border-red-200 text-red-700'
                        : notice.warning ? 'bg-amber-50 border-amber-200 text-amber-800'
                            : 'bg-green-50 border-green-200 text-green-700'
                ]">
                    <span class="leading-relaxed">{{ notice.text }}</span>
                    <button @click="notice = null" class="text-current opacity-60 hover:opacity-100 transition" :aria-label="t('common.close')">
                        <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                            <path stroke-linecap="round" stroke-width="2" d="M6 6l12 12M18 6L6 18"></path>
                        </svg>
                    </button>
                </div>
            </transition>
            <div class="grid grid-cols-1 lg:grid-cols-2 gap-6">
                <!-- 左列：状态 + 手动上传 -->
                <div class="space-y-6">
                    <section class="bg-white rounded-lg shadow-lg overflow-hidden dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                        <div class="p-5 md:p-6 border-b border-gray-200 dark:border-white/[0.07]">
                            <h2 class="text-lg font-semibold text-gray-800 flex items-center gap-2 dark:text-zinc-100">
                                <svg class="w-5 h-5 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                                        d="M9 12l2 2 4-4m5.618-4.016A11.955 11.955 0 0112 2.944a11.955 11.955 0 01-8.618 3.04A12.02 12.02 0 003 9c0 5.591 3.824 10.29 9 11.622 5.176-1.332 9-6.03 9-11.622 0-1.042-.133-2.052-.382-3.016z"></path>
                                </svg>
                                {{ t('cookie.statusTitle') }}
                            </h2>
                            <p class="text-sm text-gray-500 mt-1 dark:text-zinc-400">{{ t('cookie.statusDesc') }}</p>
                        </div>
                        <div class="p-5 md:p-6 space-y-4">
                            <div class="flex items-center justify-between gap-4 p-4 bg-gray-50 rounded-lg dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                                <div>
                                    <div class="text-sm font-medium text-gray-700 dark:text-zinc-200">{{ t('cookie.fileStatus') }}</div>
                                    <div class="text-xs text-gray-500 mt-1 dark:text-zinc-400">
                                        {{ exist === true ? t('cookie.existDesc') : exist === false ? t('cookie.notExistDesc') : t('cookie.loading') }}
                                    </div>
                                </div>
                                <span :class="['inline-flex items-center px-3 py-1 rounded-full text-xs font-semibold', exist === true ? 'bg-green-100 text-green-700' : exist === false ? 'bg-red-100 text-red-700' : 'bg-gray-200 text-gray-600']">
                                    {{ exist === true ? t('cookie.exist') : exist === false ? t('cookie.notExist') : '—' }}
                                </span>
                            </div>
                            <!-- Cookie 格式/内容检查（与登录态分离，风控暂停时也能反馈格式内容是否正确） -->
                            <div class="flex items-center justify-between gap-4 p-4 bg-gray-50 rounded-lg dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                                <div>
                                    <div class="text-sm font-medium text-gray-700 dark:text-zinc-200">{{ t('cookie.contentStatus') }}</div>
                                    <div class="text-xs text-gray-500 mt-1 dark:text-zinc-400">
                                        <span v-if="formatValid === true && hasSessdata === true">{{ t('cookie.contentValidDesc', { count: cookieCount }) }}</span>
                                        <span v-else-if="formatValid === true && hasSessdata === false">{{ t('cookie.contentMissingSess') }}</span>
                                        <span v-else-if="formatValid === false">{{ validationReason || t('cookie.contentInvalidDesc') }}</span>
                                        <span v-else>{{ t('cookie.uncheckedDesc') }}</span>
                                    </div>
                                </div>
                                <span :class="['inline-flex items-center px-3 py-1 rounded-full text-xs font-semibold', formatValid === true && hasSessdata === true ? 'bg-green-100 text-green-700' : formatValid === false || hasSessdata === false ? 'bg-red-100 text-red-700' : 'bg-gray-200 text-gray-600']">
                                    {{ formatValid === true && hasSessdata === true ? t('cookie.contentValid') : formatValid === true && hasSessdata === false ? t('cookie.contentIncomplete') : formatValid === false ? t('cookie.contentInvalid') : t('cookie.unchecked') }}
                                </span>
                            </div>
                            <div class="flex items-center justify-between gap-4 p-4 bg-gray-50 rounded-lg dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                                <div>
                                    <div class="text-sm font-medium text-gray-700 dark:text-zinc-200">{{ t('cookie.cookieStatus') }}</div>
                                    <div class="text-xs text-gray-500 mt-1 dark:text-zinc-400">
                                        <span v-if="suspended">{{ t('cookie.suspendedDesc') }}<span v-if="suspendUntil"> · {{ t('cookie.suspendedUntil', { time: suspendUntil }) }}</span></span>
                                        <span v-else-if="valid === true">{{ t('cookie.validDesc') }}</span>
                                        <span v-else-if="valid === false">{{ validationReason || t('cookie.invalidDesc') }}</span>
                                        <span v-else>{{ t('cookie.uncheckedDesc') }}</span>
                                        <span v-if="lastChecked"> · {{ t('cookie.lastChecked') }} {{ lastChecked }}</span>
                                    </div>
                                </div>
                                <span :class="['inline-flex items-center px-3 py-1 rounded-full text-xs font-semibold', suspended ? 'bg-sky-100 text-sky-700' : valid === true ? 'bg-green-100 text-green-700' : valid === false ? 'bg-red-100 text-red-700' : 'bg-amber-100 text-amber-700']">
                                    {{ suspended ? t('cookie.suspended') : valid === true ? t('cookie.valid') : valid === false ? t('cookie.invalid') : t('cookie.unchecked') }}
                                </span>
                            </div>
                            <div class="flex flex-wrap gap-3 pt-1">
                                <button @click="chooseFile" :disabled="uploading"
                                    class="inline-flex items-center justify-center gap-2 bg-gradient-to-r from-purple-500 to-pink-500 text-white py-2.5 px-6 rounded-lg hover:from-purple-600 hover:to-pink-600 transition duration-200 text-sm font-medium shadow disabled:opacity-60 disabled:cursor-not-allowed">
                                    {{ uploading ? t('cookie.uploading') : t('cookie.upload') }}
                                </button>
                                <button @click="checkValid" :disabled="checking || uploading || exist !== true"
                                    class="inline-flex items-center justify-center gap-2 py-2.5 px-6 rounded-lg border border-purple-200 text-purple-700 bg-white hover:bg-purple-50 transition duration-200 text-sm font-medium disabled:opacity-60 disabled:cursor-not-allowed dark:border-purple-500/30 dark:bg-zinc-800/75 dark:text-purple-300 dark:hover:bg-purple-500/15">
                                    {{ checking ? t('cookie.checking') : t('cookie.check') }}
                                </button>
                            </div>
                        </div>
                    </section>
                    <section class="bg-white rounded-lg shadow-lg p-5 md:p-6 dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                        <div role="button" tabindex="0" @click="chooseFile" @keydown.enter.prevent="chooseFile"
                            @dragenter.prevent="dragActive = true" @dragover.prevent="dragActive = true"
                            @dragleave.prevent="dragActive = false" @drop.prevent="onDrop"
                            :class="[
                                'rounded-xl border-2 border-dashed p-6 text-center cursor-pointer transition duration-200',
                                dragActive ? 'border-purple-500 bg-purple-50 dark:border-sky-500/60 dark:bg-sky-500/10' : 'border-gray-300 hover:border-purple-400 hover:bg-gray-50 dark:border-white/[0.12] dark:bg-zinc-950/40 dark:hover:border-sky-500/50 dark:hover:bg-zinc-800/60',
                                uploading ? 'opacity-60 pointer-events-none' : ''
                            ]">
                            <div class="mb-2 flex justify-center text-gray-400">
                                <svg v-if="uploading" class="h-7 w-7 animate-spin" fill="none" viewBox="0 0 24 24" aria-hidden="true">
                                    <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2"></circle>
                                    <path class="opacity-75" fill="currentColor" d="M12 3a9 9 0 00-9 9h2a7 7 0 017-7V3z"></path>
                                </svg>
                                <svg v-else class="h-7 w-7" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M12 16V4m0 0L8 8m4-4l4 4M4 16v2a2 2 0 002 2h12a2 2 0 002-2v-2"></path>
                                </svg>
                            </div>
                            <div class="font-medium text-gray-700 dark:text-zinc-200">{{ uploading ? t('cookie.uploading') : t('cookie.dropTitle') }}</div>
                            <div class="text-xs text-gray-500 mt-1 dark:text-zinc-400">{{ t('cookie.dropDesc') }}</div>
                        </div>
                        <p class="text-xs text-gray-400 mt-3 leading-relaxed dark:text-zinc-500">{{ t('cookie.dropHint') }}</p>
                        <input ref="fileInput" class="hidden" type="file" accept=".txt,text/plain" @change="onFileChange" />
                    </section>
                </div>
                <!-- 右列：自动同步（密钥配置 + 推送地址 + 油猴脚本） -->
                <section class="bg-white rounded-lg shadow-lg overflow-hidden flex flex-col dark:border dark:border-white/[0.08] dark:bg-zinc-900 dark:shadow-lg dark:shadow-black/30">
                    <div class="p-5 md:p-6 border-b border-gray-200 dark:border-white/[0.07]">
                        <div class="flex items-start justify-between gap-3">
                            <div>
                                <h2 class="text-lg font-semibold text-gray-800 flex items-center gap-2 dark:text-zinc-100">
                                    <svg class="w-5 h-5 text-purple-600" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 10V3L4 14h7v7l9-11h-7z"></path>
                                    </svg>
                                    {{ t('cookie.autoSyncTitle') }}
                                </h2>
                                <p class="text-sm text-gray-500 mt-1 dark:text-zinc-400">{{ t('cookie.autoSyncDesc') }}</p>
                            </div>
                            <span :class="['inline-flex items-center px-3 py-1 rounded-full text-xs font-semibold flex-shrink-0', configured === true ? 'bg-green-100 text-green-700' : configured === false ? 'bg-amber-100 text-amber-700' : 'bg-gray-200 text-gray-600']">
                                {{ configured === true ? t('cookie.pushConfigured') : configured === false ? t('cookie.pushNotConfigured') : '—' }}
                            </span>
                        </div>
                    </div>
                    <div class="p-5 md:p-6 space-y-5 flex-1">
                        <!-- 推送密钥配置（从设置页迁入） -->
                        <div class="p-4 bg-gray-50 rounded-lg space-y-4 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                            <div>
                                <h3 class="text-sm font-semibold text-gray-800 dark:text-zinc-100">{{ t('settings.cookieSync.statusLabel') }}</h3>
                                <p class="text-xs text-gray-500 mt-1 dark:text-zinc-400">
                                    {{ configured === true ? t('settings.cookieSync.statusDescConfigured') : t('settings.cookieSync.statusDescUnconfigured') }}
                                </p>
                            </div>
                            <div>
                                <label class="block text-sm font-medium text-gray-700 mb-1 dark:text-zinc-200">{{ t('settings.cookieSync.currentKey') }}</label>
                                <div class="flex items-center gap-2">
                                    <input :value="displayedCookiePushKey()" readonly
                                        class="flex-1 min-w-0 px-3 py-2 border border-gray-300 rounded-lg bg-white text-xs md:text-sm font-mono text-gray-700 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100" />
                                    <button type="button" @click="cookiePushKeyMasked = !cookiePushKeyMasked" :disabled="!cookiePushKey"
                                        class="flex-shrink-0 px-3 py-2 border border-gray-300 rounded-lg text-sm text-gray-600 hover:bg-gray-50 transition disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:bg-zinc-700/70">
                                        {{ cookiePushKeyMasked ? t('settings.cookieSync.keyShow') : t('settings.cookieSync.keyHide') }}
                                    </button>
                                </div>
                                <div class="flex flex-wrap gap-2 mt-2">
                                    <button type="button" @click="copyCookiePushKey" :disabled="!cookiePushKey"
                                        class="rounded-lg border border-gray-300 bg-white px-3 py-1.5 text-xs font-medium text-gray-600 transition hover:bg-gray-50 disabled:opacity-50 dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:bg-zinc-700/70">
                                        {{ t('settings.cookieSync.keyCopy') }}
                                    </button>
                                    <button type="button" @click="rotateCookiePushKeyHandler" :disabled="cookiePushKeyLoading"
                                        class="rounded-lg border border-amber-200 bg-white px-3 py-1.5 text-xs font-medium text-amber-600 transition hover:bg-amber-50 disabled:opacity-50 dark:border-amber-500/30 dark:bg-zinc-800/75 dark:text-amber-300 dark:hover:bg-amber-500/15">
                                        {{ t('settings.cookieSync.keyRotate') }}
                                    </button>
                                </div>
                            </div>
                            <div>
                                <label class="block text-sm font-medium text-gray-700 mb-1 dark:text-zinc-200">{{ t('settings.cookieSync.customKey') }}</label>
                                <div class="flex flex-col sm:flex-row gap-2">
                                    <input v-model="cookiePushKeyInput" type="password" autocomplete="new-password"
                                        :placeholder="t('settings.cookieSync.customKeyPlaceholder')"
                                        class="flex-1 min-w-0 px-3 py-2 border border-gray-300 rounded-lg bg-white text-sm text-gray-700 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100" />
                                    <button type="button" @click="saveCookiePushKeyHandler" :disabled="cookiePushKeyLoading"
                                        class="flex-shrink-0 rounded-lg border border-purple-200 bg-white px-4 py-2 text-sm font-medium text-purple-700 transition hover:bg-purple-50 disabled:opacity-50 dark:border-purple-500/30 dark:bg-zinc-800/75 dark:text-purple-300 dark:hover:bg-purple-500/15">
                                        {{ cookiePushKeyLoading ? t('settings.cookieSync.saving') : t('settings.cookieSync.saveKey') }}
                                    </button>
                                </div>
                                <p class="text-xs text-gray-400 mt-1 dark:text-zinc-500">{{ t('settings.cookieSync.customKeyHint') }}</p>
                            </div>
                        </div>

                        <div>
                            <label class="block text-sm font-medium text-gray-700 mb-1 dark:text-zinc-200">{{ t('cookie.endpointLabel') }}</label>
                            <div class="flex items-center gap-2">
                                <input :value="endpoint" readonly
                                    class="flex-1 min-w-0 px-3 py-2 border border-gray-300 rounded-lg bg-gray-50 text-xs md:text-sm font-mono text-gray-700 dark:border-white/[0.12] dark:bg-zinc-950/80 dark:text-zinc-100" />
                                <button type="button" @click="copyCookiePushEndpoint"
                                    class="flex-shrink-0 px-3 py-2 border border-gray-300 rounded-lg text-sm text-gray-600 hover:bg-gray-50 transition dark:border-white/[0.12] dark:bg-zinc-800/75 dark:text-zinc-300 dark:hover:bg-zinc-700/70">
                                    {{ t('settings.cookieSync.copy') }}
                                </button>
                            </div>
                            <p class="text-xs text-gray-400 mt-1 leading-relaxed dark:text-zinc-500">{{ t('settings.cookieSync.endpointHint') }}</p>
                        </div>

                        <div class="p-4 bg-gray-50 rounded-lg space-y-3 dark:border dark:border-white/[0.12] dark:bg-zinc-800/75">
                            <div class="text-sm text-gray-700 dark:text-zinc-300">
                                {{ configured === true ? t('cookie.keyHintConfigured') : t('cookie.keyHintNotConfigured') }}
                            </div>
                            <div class="flex flex-wrap gap-2">
                                <a :href="userscriptUrl"
                                    class="inline-flex items-center justify-center gap-2 bg-gradient-to-r from-purple-500 to-pink-500 text-white py-2.5 px-5 rounded-lg hover:from-purple-600 hover:to-pink-600 transition text-sm font-medium shadow">
                                    {{ t('cookie.installScript') }}
                                </a>
                            </div>
                        </div>
                        <ol class="space-y-3 text-sm text-gray-600 dark:text-zinc-300">
                            <li v-for="(step, idx) in steps" :key="idx" class="flex items-start gap-3">
                                <span class="flex-shrink-0 w-6 h-6 rounded-full bg-purple-100 text-purple-700 text-xs font-bold flex items-center justify-center dark:bg-purple-500/15 dark:text-purple-300">{{ idx + 1 }}</span>
                                <span class="leading-relaxed">{{ step }}</span>
                            </li>
                        </ol>
                        <div class="p-3 bg-amber-50 border border-amber-200/60 rounded-lg text-xs text-amber-800 leading-relaxed">
                            {{ t('cookie.permissionHint') }}
                        </div>
                        <div class="p-4 bg-blue-50 border border-blue-200/60 rounded-xl text-xs text-blue-800 leading-relaxed">
                            <div class="font-semibold mb-1">{{ t('cookie.securityTitle') }}</div>
                            {{ t('cookie.securityDesc') }}
                        </div>
                    </div>
                </section>
            </div>
        </div>
    </div>
</template>
<script lang="ts" setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { withBase } from '@/lib/url';
import { getCookieExist, getCookieStatus, uploadCookieFile } from '@/api/cookie';
import { getCookiePushKey, saveCookiePushKey, rotateCookiePushKey } from '@/api/settings';
import { confirmDialog } from '@/composables/dialog';

const { t } = useI18n();

const exist = ref<boolean | null>(null);
const valid = ref<boolean | null>(null);
const formatValid = ref<boolean | null>(null);
const cookieCount = ref(0);
const hasSessdata = ref<boolean | null>(null);
const suspended = ref(false);
const suspendUntil = ref('');
const validationReason = ref('');
const configured = ref<boolean | null>(null);
const cookiePushKey = ref('');
const cookiePushKeyMasked = ref(true);
const cookiePushKeyInput = ref('');
const cookiePushKeyLoading = ref(false);
const checking = ref(false);
const uploading = ref(false);
const refreshing = ref(false);
const dragActive = ref(false);
const lastChecked = ref('');
const fileInput = ref<HTMLInputElement | null>(null);
const notice = ref<{ text: string; error: boolean; warning?: boolean } | null>(null);
let noticeTimer: ReturnType<typeof setTimeout> | null = null;

const endpoint = computed(() => `${window.location.origin}${withBase('/api/cookie/push')}`);
const userscriptUrl = computed(() => withBase('/userscript/bili-bak-cookie-sync.user.js'));
const steps = computed(() => [t('cookie.step1'), t('cookie.step2'), t('cookie.step3')]);
const displayedCookiePushKey = () => {
    if (!cookiePushKey.value) return '';
    return cookiePushKeyMasked.value
        ? cookiePushKey.value.slice(0, 6) + '••••••••' + cookiePushKey.value.slice(-4)
        : cookiePushKey.value;
};

const showNotice = (text: string, error = false, warning = false) => {
    notice.value = { text, error, warning };
    if (noticeTimer) clearTimeout(noticeTimer);
    noticeTimer = setTimeout(() => {
        notice.value = null;
    }, 6000);
};

const resetValidation = () => {
    valid.value = null;
    formatValid.value = null;
    cookieCount.value = 0;
    hasSessdata.value = null;
    suspended.value = false;
    suspendUntil.value = '';
    validationReason.value = '';
};

const applyValidation = (data: {
    logged?: boolean;
    valid?: boolean;
    format_valid?: boolean;
    cookie_count?: number;
    has_sessdata?: boolean;
    suspended?: boolean;
    suspend_until?: string;
    reason?: string;
}) => {
    valid.value = typeof data.logged === 'boolean' ? data.logged : !!data.valid;
    formatValid.value = typeof data.format_valid === 'boolean' ? data.format_valid : null;
    cookieCount.value = Number(data.cookie_count ?? 0);
    hasSessdata.value = typeof data.has_sessdata === 'boolean' ? data.has_sessdata : null;
    suspended.value = !!data.suspended;
    suspendUntil.value = data.suspend_until ?? '';
    validationReason.value = data.reason ?? '';
};

const errorText = (e: unknown, fallback: string) => {
    if (e instanceof Error && e.message) return e.message;
    return fallback;
};

const loadExist = async () => {
    try {
        const data = await getCookieExist();
        exist.value = !!data.exist;
        if (!data.exist) {
            resetValidation();
            lastChecked.value = '';
        }
    } catch (e) {
        showNotice(errorText(e, t('cookie.existFail')), true);
    }
};

const loadPushStatus = async () => {
    try {
        const data = await getCookiePushKey();
        cookiePushKey.value = data?.key ?? '';
        configured.value = !!data?.configured;
    } catch {
        configured.value = null;
    }
};

const checkValid = async () => {
    if (checking.value) return;
    checking.value = true;
    try {
        const data = await getCookieStatus();
        applyValidation(data);
        lastChecked.value = new Date().toLocaleTimeString();
    } catch (e) {
        showNotice(errorText(e, t('cookie.checkFailed')), true);
    } finally {
        checking.value = false;
    }
};

const refreshAll = async () => {
    if (refreshing.value) return;
    refreshing.value = true;
    try {
        await loadExist();
        if (exist.value) await checkValid();
        await loadPushStatus();
    } finally {
        refreshing.value = false;
    }
};
const chooseFile = () => {
    if (uploading.value) return;
    fileInput.value?.click();
};

const uploadFile = async (file: File) => {
    if (!file || uploading.value) return;
    if (!/\.txt$/i.test(file.name) && !file.type.startsWith('text/')) {
        showNotice(t('cookie.fileInvalid'), true);
        return;
    }
    uploading.value = true;
    try {
        const data = await uploadCookieFile(file);
        await loadExist();
        applyValidation(data);
        lastChecked.value = new Date().toLocaleTimeString();
        if (data.valid) {
            showNotice(t('cookie.uploadSuccess'));
        } else if (data.suspended) {
            showNotice(t('cookie.uploadSuccessSuspended', {
                count: data.cookie_count ?? cookieCount.value,
                until: data.suspend_until || '-',
            }), false, true);
        } else if (data.format_valid === true && data.has_sessdata === false) {
            showNotice(t('cookie.contentMissingSess'), true);
        } else if (data.reason) {
            showNotice(`${t('cookie.uploadSuccessInvalid')}${t('common.colon')}${data.reason}`, true);
        } else {
            showNotice(t('cookie.uploadSuccessInvalid'), true);
        }
    } catch (e) {
        showNotice(errorText(e, t('cookie.uploadFailed')), true);
    } finally {
        uploading.value = false;
    }
};

const onFileChange = (event: Event) => {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0];
    if (file) uploadFile(file);
    input.value = '';
};

const onDrop = (event: DragEvent) => {
    dragActive.value = false;
    const file = event.dataTransfer?.files?.[0];
    if (file) uploadFile(file);
};

const writeClipboard = async (text: string): Promise<boolean> => {
    try {
        if (navigator.clipboard?.writeText) {
            await navigator.clipboard.writeText(text);
        } else {
            const ta = document.createElement('textarea');
            ta.value = text;
            ta.style.position = 'fixed';
            ta.style.opacity = '0';
            document.body.appendChild(ta);
            ta.select();
            document.execCommand('copy');
            document.body.removeChild(ta);
        }
        return true;
    } catch {
        return false;
    }
};

const copyCookiePushKey = async () => {
    if (!cookiePushKey.value) return;
    const ok = await writeClipboard(cookiePushKey.value);
    showNotice(ok ? t('settings.cookieSync.keyCopied') : t('settings.cookieSync.keyCopyFailed'), !ok);
};

const copyCookiePushEndpoint = async () => {
    const ok = await writeClipboard(endpoint.value);
    showNotice(ok ? t('settings.cookieSync.copied') : t('settings.cookieSync.copyFailed'), !ok);
};

const saveCookiePushKeyHandler = async () => {
    const key = cookiePushKeyInput.value.trim();
    if (key.length < 16) {
        showNotice(t('settings.cookieSync.customKeyHint'), true);
        return;
    }
    cookiePushKeyLoading.value = true;
    try {
        const data = await saveCookiePushKey(key);
        cookiePushKey.value = data?.key ?? key;
        configured.value = !!data?.configured;
        cookiePushKeyMasked.value = true;
        cookiePushKeyInput.value = '';
        showNotice(t('settings.cookieSync.keySaved'));
    } catch (e: any) {
        const detail = e?.errors ? Object.values(e.errors).flat().join(t('common.listSeparator')) : (e?.message ?? '');
        showNotice(t('settings.cookieSync.keySaveFailed') + (detail ? t('common.colon') + detail : ''), true);
    } finally {
        cookiePushKeyLoading.value = false;
    }
};

const rotateCookiePushKeyHandler = async () => {
    const ok = await confirmDialog({
        title: t('settings.cookieSync.keyRotate'),
        message: t('settings.cookieSync.keyRotateConfirm'),
        danger: true,
    });
    if (!ok) return;
    cookiePushKeyLoading.value = true;
    try {
        const data = await rotateCookiePushKey();
        cookiePushKey.value = data?.key ?? '';
        configured.value = !!data?.configured;
        cookiePushKeyMasked.value = true;
        showNotice(t('settings.cookieSync.keyRotated'));
    } catch {
        showNotice(t('settings.cookieSync.keyRotateFailed'), true);
    } finally {
        cookiePushKeyLoading.value = false;
    }
};

onMounted(async () => {
    await Promise.all([loadExist(), loadPushStatus()]);
    if (exist.value) await checkValid();
});

onBeforeUnmount(() => {
    if (noticeTimer) clearTimeout(noticeTimer);
});
</script>
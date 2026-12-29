<template>
  <div class="min-h-[100dvh] bg-gray-50 dark:bg-zinc-950">
    <div :class="isVideoRoute ? 'w-full md:px-2 md:py-2' : 'container mx-auto md:px-4 md:py-4'">
      <nav class="bg-gradient-to-r from-purple-500 to-pink-500 md:rounded-lg shadow-lg dark:border-b dark:border-white/[0.09] dark:bg-none dark:bg-zinc-900/90 dark:shadow-lg dark:shadow-black/30 dark:backdrop-blur" :class="isVideoRoute ? 'md:mb-1.5' : 'md:mb-6'">
        <div class="flex items-center justify-between gap-3 p-3 sm:p-4">
          <!-- Logo -->
          <router-link to="/" class="flex min-w-0 shrink-0 items-center">
            <img :src="withBase('/assets/images/logo-white.svg')" alt="logo" class="h-8 w-8">
            <span class="ml-2 whitespace-nowrap text-lg font-bold text-white sm:text-xl">Bili-bak</span>
          </router-link>

          <!-- Desktop Nav Links (lg+：避免 iPad 竖屏导航溢出) -->
          <div class="hidden lg:flex items-center space-x-1 lg:space-x-3 xl:space-x-6">
            <router-link 
              v-for="(link, index) in navLinks" 
              :key="index"
              :to="link.path"
              class="nav-link px-3 py-2 rounded-md transition-all duration-300 hover:bg-white/20"
            >
              {{ t(`navigation.${link.key}`) }}
            </router-link>
            
            <!-- Theme Toggle (left of language selector) -->
            <button
              type="button"
              @click="toggleTheme"
              class="nav-link p-2 rounded-md transition-colors hover:bg-white/20 flex items-center justify-center"
              :title="themeToggleLabel"
              :aria-label="themeToggleLabel"
            >
              <svg v-if="isDarkTheme" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <circle cx="12" cy="12" r="4" stroke-width="1.8"></circle>
                <path stroke-linecap="round" stroke-width="1.8" d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M18.7 5.3l-1.4 1.4M6.7 17.3l-1.4 1.4"></path>
              </svg>
              <svg v-else class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M20.2 14.5A8.5 8.5 0 019.5 3.8a8.5 8.5 0 1010.7 10.7z"></path>
              </svg>
            </button>

            <!-- Language Selector -->
            <div class="relative">
              <button 
                @click="isLanguageDropdownOpen = !isLanguageDropdownOpen"
                class="nav-link px-3 py-2 rounded-md transition-all duration-300 hover:bg-white/20 flex items-center"
              >
                <svg class="w-4 h-4 mr-1.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                  <circle cx="12" cy="12" r="9" stroke-width="1.8"></circle>
                  <path stroke-linecap="round" stroke-width="1.8" d="M3 12h18M12 3c2.5 2.5 3.8 5.5 3.8 9S14.5 18.5 12 21c-2.5-2.5-3.8-5.5-3.8-9S9.5 5.5 12 3z"></path>
                </svg>
                {{ currentLanguageName }}
                <svg class="w-4 h-4 ml-1 transition-transform" :class="{ 'rotate-180': isLanguageDropdownOpen }" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
                </svg>
              </button>
              
              <!-- Language Dropdown -->
              <div v-if="isLanguageDropdownOpen" class="absolute right-0 mt-2 w-32 bg-white rounded-md shadow-lg z-50 dark:border dark:border-white/[0.18] dark:bg-zinc-800 dark:shadow-2xl dark:shadow-black/60">
                <div class="py-1">
                  <button 
                    v-for="lang in availableLanguages" 
                    :key="lang.code"
                    @click="changeLanguage(lang.code)"
                    class="block w-full text-left px-4 py-2 text-sm text-gray-700 hover:bg-gray-100 transition-colors dark:text-zinc-200 dark:hover:bg-zinc-700/70"
                    :class="{ 'bg-purple-100 text-purple-700 dark:bg-zinc-700/70 dark:text-zinc-100': currentLocale === lang.code }"
                  >
                    {{ lang.name }}
                  </button>
                </div>
              </div>
            </div>
          </div>

          <!-- Mobile Menu Button -->
          <div class="flex items-center space-x-1 lg:hidden sm:space-x-2">
            <!-- Mobile Theme Toggle -->
            <button
              type="button"
              @click="toggleTheme"
              class="text-white p-2 rounded-md hover:bg-white/20 transition-colors"
              :title="themeToggleLabel"
              :aria-label="themeToggleLabel"
            >
              <svg v-if="isDarkTheme" class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <circle cx="12" cy="12" r="4" stroke-width="1.8"></circle>
                <path stroke-linecap="round" stroke-width="1.8" d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M18.7 5.3l-1.4 1.4M6.7 17.3l-1.4 1.4"></path>
              </svg>
              <svg v-else class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M20.2 14.5A8.5 8.5 0 019.5 3.8a8.5 8.5 0 1010.7 10.7z"></path>
              </svg>
            </button>
            <!-- Mobile Language Selector -->
            <div class="relative">
              <button 
                @click="isMobileLanguageDropdownOpen = !isMobileLanguageDropdownOpen"
                class="text-white p-2 rounded-md hover:bg-white/20 transition-all duration-300"
                :aria-label="t('common.language')"
              >
                <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                  <circle cx="12" cy="12" r="9" stroke-width="1.8"></circle>
                  <path stroke-linecap="round" stroke-width="1.8" d="M3 12h18M12 3c2.5 2.5 3.8 5.5 3.8 9S14.5 18.5 12 21c-2.5-2.5-3.8-5.5-3.8-9S9.5 5.5 12 3z"></path>
                </svg>
              </button>
              
              <!-- Mobile Language Dropdown -->
              <div v-if="isMobileLanguageDropdownOpen" class="absolute right-0 mt-2 w-32 bg-white rounded-md shadow-lg z-50 dark:border dark:border-white/[0.18] dark:bg-zinc-800 dark:shadow-2xl dark:shadow-black/60">
                <div class="py-1">
                  <button 
                    v-for="lang in availableLanguages" 
                    :key="lang.code"
                    @click="changeLanguage(lang.code)"
                    class="block w-full text-left px-4 py-2 text-sm text-gray-700 hover:bg-gray-100 transition-colors dark:text-zinc-200 dark:hover:bg-zinc-700/70"
                    :class="{ 'bg-purple-100 text-purple-700 dark:bg-zinc-700/70 dark:text-zinc-100': currentLocale === lang.code }"
                  >
                    {{ lang.name }}
                  </button>
                </div>
              </div>
            </div>
            
            <button @click="isDrawerOpen = true">
              <svg class="w-6 h-6 text-white" fill="none" stroke="currentColor" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h16"></path></svg>
            </button>
          </div>
        </div>
      </nav>

      <!-- Drawer Overlay -->
      <transition name="fade">
        <div v-if="isDrawerOpen" @click="isDrawerOpen = false" class="fixed inset-0 z-50 bg-black/50 lg:hidden dark:bg-black/70 dark:backdrop-blur-[2px]"></div>
      </transition>

      <!-- Drawer Menu -->
      <transition name="slide">
        <div v-if="isDrawerOpen" class="fixed left-0 top-0 z-[60] h-full w-64 overflow-y-auto bg-white p-5 shadow-lg sm:p-6 lg:hidden dark:border-r dark:border-white/[0.18] dark:bg-zinc-800 dark:shadow-2xl dark:shadow-black/60">
          <h2 class="mb-6 text-xl font-bold text-gray-900 dark:text-zinc-100">{{ t('navigation.menu') }}</h2>
          <nav class="flex flex-col space-y-4">
            <router-link
              v-for="(link, index) in navLinks"
              :key="`drawer-${index}`"
              :to="link.path"
              @click="isDrawerOpen = false"
              class="drawer-link text-gray-700 hover:text-purple-600 p-2 rounded-md dark:text-zinc-300 dark:hover:text-zinc-100"
            >
              {{ t(`navigation.${link.key}`) }}
            </router-link>
          </nav>
        </div>
      </transition>

      <ToastContainer />
      <AppDialog />

      <main class="bg-white md:rounded-lg shadow-lg p-2 md:p-6 dark:border dark:border-white/[0.06] dark:bg-zinc-950 dark:shadow-xl dark:shadow-black/30">
        <router-view v-slot="{ Component }">
          <keep-alive>
            <component :is="Component" :key="$route.path" v-if="$route.meta.keepAlive"/>
          </keep-alive>
          <component :is="Component" :key="routeViewKey($route)" v-if="!$route.meta.keepAlive"/>
        </router-view>
      </main>
    </div>
  </div>
</template>

<script lang="ts" setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue';
import type { RouteLocationNormalizedLoaded } from 'vue-router';
import { useRoute } from 'vue-router';
import { useI18n } from 'vue-i18n';
import ToastContainer from './components/ToastContainer.vue';
import AppDialog from './components/AppDialog.vue';
import { withBase } from './lib/url';
import { normalizeLocale, setActiveLocale } from './lib/helper';
import { applyDocumentTitle } from './router';

const { t, locale } = useI18n();
const route = useRoute();
// 视频播放页使用全宽容器（缩短左右留白），其余页面保持 container 居中
const isVideoRoute = computed(() => ['video-id', 'favlist-video-id', 'subscription-video-id'].includes(String(route.name ?? '')));
// 播放页在同一入口上下文内切换视频时复用组件（不重建、不重拉右侧连播清单）；
// 仅当入口上下文变化（进度页 / 收藏夹 ID / 订阅 ID）才重建。
const routeViewKey = (route: RouteLocationNormalizedLoaded): string => {
  if (route.name === 'video-id') return 'video-view:progress';
  if (route.name === 'favlist-video-id') return `video-view:fav:${String(route.params.id ?? '')}`;
  if (route.name === 'subscription-video-id') return `video-view:subscription:${String(route.params.id ?? '')}`;
  return route.path;
};
const isDrawerOpen = ref(false);
const isLanguageDropdownOpen = ref(false);
const isMobileLanguageDropdownOpen = ref(false);

// 主题：浅色 / 深色（持久化到 localStorage，默认跟随系统）
const THEME_STORAGE_KEY = 'theme';
type ThemeMode = 'light' | 'dark';
const readInitialTheme = (): ThemeMode => {
  const saved = localStorage.getItem(THEME_STORAGE_KEY);
  if (saved === 'dark' || saved === 'light') return saved;
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
};
const theme = ref<ThemeMode>(readInitialTheme());
const isDarkTheme = computed(() => theme.value === 'dark');
const themeToggleLabel = computed(() => (isDarkTheme.value ? t('common.themeLight') : t('common.themeDark')));
const applyTheme = () => {
  const dark = theme.value === 'dark';
  document.documentElement.classList.toggle('dark', dark);
  document.documentElement.style.colorScheme = theme.value;
};
const toggleTheme = () => {
  theme.value = theme.value === 'dark' ? 'light' : 'dark';
};
watch(theme, (value) => {
  localStorage.setItem(THEME_STORAGE_KEY, value);
  applyTheme();
});
applyTheme();

const navLinks = [
  { key: 'home', path: '/' },
  { key: 'progress', path: '/progress' },
  { key: 'subscription', path: '/subscription' },
  { key: 'cookie', path: '/cookie' },
  { key: 'settings', path: '/settings' },
  { key: 'logs', path: '/logs' },
  { key: 'about', path: '/about' }
];

const availableLanguages = [
  { code: 'zh-CN', name: '中文' }, // i18n-ignore 语言自称：切换器固定显示各语言本名
  { code: 'en-US', name: 'English' }
];

const currentLocale = computed(() => normalizeLocale(locale.value));

const currentLanguageName = computed(() => {
  const lang = availableLanguages.find(l => l.code === currentLocale.value);
  return lang ? lang.name : availableLanguages[0].name;
});

const changeLanguage = (langCode: string) => {
  const normalized = normalizeLocale(langCode);
  locale.value = normalized;
  localStorage.setItem('locale', normalized);
  isLanguageDropdownOpen.value = false;
  isMobileLanguageDropdownOpen.value = false;
};

// 语言变化：同步 <html lang>、浏览器标题与格式化函数的当前语言（无需刷新页面）
watch(locale, (value) => {
  const normalized = normalizeLocale(value);
  setActiveLocale(normalized);
  document.documentElement.lang = normalized;
  applyDocumentTitle(typeof route.meta.titleKey === 'string' ? route.meta.titleKey : undefined);
}, { immediate: true });

// 移动端左->右滑动展开侧边菜单
const SWIPE_MIN_DISTANCE = 70;
const SWIPE_MAX_VERTICAL_OFFSET = 50;
let touchStartX = 0;
let touchStartY = 0;
let touchActive = false;

const isMobileViewport = () => window.innerWidth < 1024;

const handleTouchStart = (event: TouchEvent) => {
  if (!isMobileViewport() || isDrawerOpen.value) return;
  if (event.touches.length !== 1) return;

  const touch = event.touches[0];
  touchStartX = touch.clientX;
  touchStartY = touch.clientY;
  touchActive = true;
};

const handleTouchEnd = (event: TouchEvent) => {
  if (!touchActive || !isMobileViewport() || isDrawerOpen.value) {
    touchActive = false;
    return;
  }
  if (event.changedTouches.length !== 1) {
    touchActive = false;
    return;
  }

  const touch = event.changedTouches[0];
  const deltaX = touch.clientX - touchStartX;
  const deltaY = Math.abs(touch.clientY - touchStartY);

  // 仅识别明显的水平右滑，避免和页面垂直滚动冲突
  if (deltaX > SWIPE_MIN_DISTANCE && deltaY < SWIPE_MAX_VERTICAL_OFFSET) {
    isDrawerOpen.value = true;
  }

  touchActive = false;
};

// 点击外部关闭下拉菜单
const handleClickOutside = (event: Event) => {
  const target = event.target as HTMLElement;
  if (!target.closest('.relative')) {
    isLanguageDropdownOpen.value = false;
    isMobileLanguageDropdownOpen.value = false;
  }
};

onMounted(() => {
  document.addEventListener('click', handleClickOutside);
  document.addEventListener('touchstart', handleTouchStart, { passive: true });
  document.addEventListener('touchend', handleTouchEnd, { passive: true });
});

onUnmounted(() => {
  document.removeEventListener('click', handleClickOutside);
  document.removeEventListener('touchstart', handleTouchStart);
  document.removeEventListener('touchend', handleTouchEnd);
});
</script>

<style scoped>
.nav-link {
  @apply text-white font-medium;
}

.nav-link.router-link-active {
  @apply bg-white/20;
}

.drawer-link.router-link-active {
  @apply bg-purple-100 text-purple-700 font-semibold;
}

:global(html.dark) .drawer-link.router-link-active {
  background-color: #27272a;
  color: #f4f4f5;
}

/* Transitions for drawer */
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.3s ease;
}

.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}

.slide-enter-active,
.slide-leave-active {
  transition: transform 0.3s ease-in-out;
}

.slide-enter-from,
.slide-leave-to {
  transform: translateX(-100%);
}

@media (max-width: 640px) {
  .nav-link {
    @apply text-sm py-1;
  }
}
</style>
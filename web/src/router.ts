import { createRouter, createWebHistory } from 'vue-router';
import { BASE } from '@/lib/url';
import { i18n } from './i18n';
import Home from '@/pages/Home.vue';
import About from '@/pages/About.vue';
import FavlistView from './pages/FavlistView.vue';
import VideoView from './pages/VideoView.vue';
import ProgressView from './pages/ProgressView.vue';
import ScheduledTasksProgressView from './pages/ScheduledTasksProgressView.vue';
import CookieView from './pages/CookieView.vue';
import SettingsView from './pages/SettingsView.vue';
import SubscriptionView from './pages/Subscription.vue';
import SubscriptionVideoView from './pages/SubscriptionVideo.vue';
import VideoManagement from './pages/VideoManagement.vue';
import DownloadQueueView from './pages/DownloadQueueView.vue';
import LogView from './pages/LogView.vue'

const routes = [
  { path: '/', component: Home, meta: { keepAlive: true, titleKey: 'home.title' }  },
  { path: '/fav/:id', component: FavlistView, name:'favlist-id', meta: { keepAlive: true, titleKey: 'favorites.title' } },
  { path: '/fav/:id/video/:video_id', component: VideoView, name:'favlist-video-id', meta: { titleKey: 'video.title' } },
  { path: '/video/:id', component: VideoView, name:'video-id', meta: { titleKey: 'video.title' } },
  { path: '/about', component: About, meta: { titleKey: 'about.title' } },
  { path: '/progress', component: ProgressView, name: 'progress', meta: { keepAlive: true, titleKey: 'progress.title' } },
  { path: '/scheduled-tasks', component: ScheduledTasksProgressView, name: 'scheduled-tasks-progress', meta: { titleKey: 'scheduledProgress.title' } },
  { path: '/videos', component: VideoManagement, name: 'video-management', meta: { titleKey: 'videoManagement.title' } },
  { path: '/download-queue', component: DownloadQueueView, name: 'download-queue', meta: { titleKey: 'download.queue' } },
  { path: '/cookie', component: CookieView, meta: { titleKey: 'cookie.title' } },
  { path: '/settings', component: SettingsView, meta: { titleKey: 'settings.title' } },
  { path: '/subscription', component: SubscriptionView, name: 'subscription', meta: { titleKey: 'subscription.title' } },
  { path: '/subscription/:id', component: SubscriptionVideoView, name: 'subscription-id', meta: { keepAlive: true, titleKey: 'subscription.title' } },
  { path: '/subscription/:id/video/:video_id', component: VideoView, name: 'subscription-video-id', meta: { titleKey: 'video.title' } },
  { path: '/logs', component: LogView, name: 'LogView', meta: { titleKey: 'log.title' } },
];

const APP_TITLE = 'Bili-bak';

/** 按当前语言写出浏览器标题：`<页面名> - Bili-bak`；无 titleKey 时回落应用名 */
export const applyDocumentTitle = (titleKey?: string) => {
  const pageTitle = titleKey ? i18n.global.t(titleKey) : '';
  document.title = pageTitle ? `${pageTitle} - ${APP_TITLE}` : APP_TITLE;
};

const router = createRouter({
  // 子路径部署（/mybili）时 history base 必须带上前缀，否则刷新子路由 404；
  // 根部署时 BASE 为空 → undefined，行为与旧版完全一致
  history: createWebHistory(BASE || undefined),
  routes,
});

router.afterEach((to) => {
  applyDocumentTitle(typeof to.meta.titleKey === 'string' ? to.meta.titleKey : undefined);
});

export default router;
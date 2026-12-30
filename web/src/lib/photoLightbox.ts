import PhotoSwipeLightbox from 'photoswipe/lightbox';

/**
 * 评论图片预览（PhotoSwipe 5）统一封装。
 *
 * 修复背景（移动端点击图片两侧/上下空白无法退出预览）：
 *  - PhotoSwipe 默认 `bgClickAction: 'close'` 只作用于鼠标 click 分支（TapHandler.click，按 target class 判定
 *    pswp__img / pswp__item / pswp__zoom-wrap）；触摸单指轻点统一走 TapHandler.tap → 默认 `tapAction: 'toggle-controls'`，
 *    因此触摸设备上点空白区域只切换控件显隐、不会关闭。
 *  - 另外当链接上的 data-pswp-width/height 尚未就绪（为 0）时，PhotoSwipe 的 updateContentSize 会用
 *    `Math.round(width * zoom) || viewportSize.x` 回退为视口尺寸，导致 .pswp__img 的 DOM 盒子撑满整屏
 *    （空白区域消失，点击都落在图片本体上）。这里在 domItemData 过滤器里用缩略图 naturalWidth/Height（再退化为
 *    渲染尺寸）补齐，保证 `.pswp__img` 盒子紧贴图片本身。
 *
 * 交互约定：
 *  - 点空白区域（.pswp__item / .pswp__zoom-wrap 等）必关闭：桌面端沿用 bgClickAction=close；
 *    触摸端单指轻点由 pointerUp 立即关闭（无需等待双击判定的 300ms 延迟），tapAction 作为兜底；
 *  - 点图片本体不关闭：桌面端保持默认 zoom-or-close；触摸端保持「切换控件显隐」，双击图片缩放；
 *  - 点关闭/切换按钮等 UI 控件不触发空白关闭逻辑；
 *  - 真实滑动切图（isDragging / mainScroll.isShifted）、双指缩放（isZooming / isMultitouch）结束时不误触发关闭；
 *  - 桌面 Esc、背景滚动锁定、深色遮罩等均沿用 PhotoSwipe 原生机制。
 */

type LightboxOptions = ConstructorParameters<typeof PhotoSwipeLightbox>[0];

/** 目标是否落在图片本体（含加载占位图 .pswp__img--placeholder）上 */
const isPswpImageTarget = (target: EventTarget | null): boolean =>
    target instanceof Element && !!target.closest('.pswp__img');

/** 目标是否为 UI 控件（关闭/缩放/左右切图/计数等，各自有独立 onclick 处理） */
const isPswpControlTarget = (target: EventTarget | null): boolean =>
    target instanceof Element && !!target.closest(
        '.pswp__button, .pswp__top-bar, .pswp__counter, .pswp__ui, button, a[href], [role="button"]',
    );

/** 目标是否为遮罩/主内容区的空白区域（非图片、非控件） */
const isPswpBlankTarget = (target: EventTarget | null): boolean => {
    if (!(target instanceof Element)) return false;
    if (isPswpControlTarget(target) || isPswpImageTarget(target)) return false;
    return !!target.closest('.pswp');
};

/** data-pswp-width/height 为 0 时用缩略图真实尺寸补齐，避免 PhotoSwipe 回退为全视口尺寸 */
const ensureItemDimensions = (itemData: any, element: HTMLElement) => {
    const width = Number(itemData?.width ?? itemData?.w ?? 0) || 0;
    const height = Number(itemData?.height ?? itemData?.h ?? 0) || 0;
    if (width > 0 && height > 0) return itemData;
    const img = element?.querySelector?.('img') as HTMLImageElement | null;
    const naturalWidth = img?.naturalWidth || 0;
    const naturalHeight = img?.naturalHeight || 0;
    if (naturalWidth > 0 && naturalHeight > 0) {
        return { ...itemData, w: naturalWidth, h: naturalHeight, width: naturalWidth, height: naturalHeight };
    }
    const rect = img?.getBoundingClientRect?.();
    const fallbackWidth = Math.max(1, Math.round(rect?.width || 0));
    const fallbackHeight = Math.max(1, Math.round(rect?.height || 0));
    return { ...itemData, w: fallbackWidth, h: fallbackHeight, width: fallbackWidth, height: fallbackHeight };
};

export const buildCommentLightboxOptions = (gallery: string): LightboxOptions => ({
    gallery,
    children: 'a',
    pswpModule: () => import('photoswipe'),
    bgOpacity: 0.8,
    showHideOpacity: true,
    // 桌面端：点图片仍为默认 zoom-or-close；点空白（pswp__item）直接关闭
    imageClickAction: 'zoom-or-close',
    bgClickAction: 'close',
    // 移动端/触摸端：单指轻点（非拖动、非缩放）后由 PhotoSwipe 确认的 tap 动作
    tapAction(this: any, _point: any, originalEvent: PointerEvent) {
        const target = originalEvent?.target ?? null;
        if (isPswpControlTarget(target)) return;
        if (isPswpImageTarget(target)) {
            // 保持原有「点图片切换控件显隐」行为，不关闭
            this.element?.classList.toggle('pswp--ui-visible');
            return;
        }
        this.close();
    },
    doubleTapAction(this: any, point: any, originalEvent: PointerEvent) {
        // 双击仅缩放图片本体；空白区域双击不缩放、不误触
        if (isPswpImageTarget(originalEvent?.target ?? null)) {
            this.currSlide?.toggleZoom?.(point);
        }
    },
});

export const createCommentLightbox = (gallery: string): PhotoSwipeLightbox => {
    const lightbox = new PhotoSwipeLightbox(buildCommentLightboxOptions(gallery));

    lightbox.addFilter('domItemData', (itemData: any, element: any) =>
        ensureItemDimensions(itemData, element as HTMLElement),
    );

    // 触摸端点击空白区域：在 pointerUp 时立即关闭（避免等待双击判定的 300ms 延迟）。
    // 仅响应非鼠标指针；拖动/滑动（isDragging、mainScroll.isShifted）或双指缩放
    // （isZooming / isMultitouch）状态一律忽略，确保手势结束不会误关闭。
    lightbox.on('pointerUp', (event: any) => {
        const pswp: any = (lightbox as any).pswp;
        if (!pswp || !pswp.opener?.isOpen) return;
        const originalEvent = event?.originalEvent as PointerEvent | undefined;
        if (!originalEvent || originalEvent.pointerType === 'mouse') return;
        if (!isPswpBlankTarget(originalEvent.target)) return;
        const gestures = pswp.gestures;
        if (gestures && (gestures.isDragging || gestures.isZooming || gestures.isMultitouch)) return;
        if (typeof pswp.mainScroll?.isShifted === 'function' && pswp.mainScroll.isShifted()) return;
        pswp.close();
    });

    return lightbox;
};

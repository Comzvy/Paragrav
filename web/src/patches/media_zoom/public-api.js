/**
 * patches/media_zoom/public-api.js - Auto-installs Image & Diagram Zoom/Pan
 * enhancements and exposes a frozen public API on window.__agMediaZoom and
 * window.AGY.mediaZoom.
 */

if (typeof window !== 'undefined' && typeof document !== 'undefined') {
  try {
    installMediaZoom(window, document);
  } catch (_) {}

  var mediaZoomApi = Object.freeze({
    installed: true,
    MIN_ZOOM: MZ_MIN_ZOOM,
    MAX_ZOOM: MZ_MAX_ZOOM,
    ZOOM_STEPS: Object.freeze(MZ_ZOOM_STEPS.slice()),
    install: installMediaZoom,
    teardown: teardownMediaZoom,
    getCss: getMediaZoomCss,
    ensureStyles: ensureMediaZoomStyles,
    scan: scanAndEnhanceAll,
    enhanceMediaModal: enhanceMediaModal,
    enhanceMediaViewport: enhanceMediaViewport,
    createZoomController: createZoomController,
    buildZoomToolbar: buildZoomToolbar,
    buildGalleryControls: buildGalleryControls,
    collectGalleryForElement: collectGalleryForElement,
    findGalleryBySrcInDocument: findGalleryBySrcInDocument,
    openInlineLightbox: openInlineLightbox,
    closeInlineLightbox: closeInlineLightbox,
    isInlineLightboxOpen: isInlineLightboxOpen,
    getInlineLightboxState: getInlineLightboxState,
    isInspectableInlineMedia: isInspectableInlineMedia,
    findInspectableInlineTarget: findInspectableInlineTarget,
    extractInlineMediaInfo: extractInlineMediaInfo,
    isSafeMediaSrc: isSafeMediaSrc,
    serializeSvgToDataUrl: serializeSvgToDataUrl,
    downloadInlineMedia: downloadInlineMedia,
    copyInlineMediaToClipboard: copyInlineMediaToClipboard,
    math: Object.freeze({
      clamp: mzClamp,
      clampZoom: mzClampZoom,
      getNextZoomStep: mzGetNextZoomStep,
      computePanBounds: mzComputePanBounds,
      clampPan: mzClampPan,
      zoomAtPoint: mzZoomAtPoint,
      computePinchTransform: mzComputePinchTransform,
      computeActualSizeScale: mzComputeActualSizeScale,
      computeSmartDoubleTapScale: mzComputeSmartDoubleTapScale,
      normalizeWheelDelta: mzNormalizeWheelDelta,
      computeWheelScale: mzComputeWheelScale,
      stepInertia: mzStepInertia,
      rubberBandAxis: mzRubberBandAxis,
      applyRubberBandPan: mzApplyRubberBandPan,
      rubberBandZoom: mzRubberBandZoom,
      isAtFit: mzIsAtFit,
      computeSlideOffset: mzComputeSlideOffset,
      evaluateSlideGesture: mzEvaluateSlideGesture
    }),
    getActiveCount: function () {
      pruneDisconnectedEntries();
      return {
        modals: mzStageEntries.length,
        viewports: mzViewportEntries.length,
        inlineLightbox: isInlineLightboxOpen() ? 1 : 0
      };
    }
  });

  window.__agMediaZoom = mediaZoomApi;
  window.AGY = window.AGY || {};
  window.AGY.mediaZoom = mediaZoomApi;
}

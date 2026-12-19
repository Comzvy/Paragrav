/**
 * patches/media_zoom/config.js - Constants, selectors, and safe native helpers
 * for the Image & Diagram Zoom/Pan enhancement bundle.
 *
 * First fragment of patches/media_zoom.js: owns shared constants within the
 * bundle IIFE scope.
 */
'use strict';

var MZ_STYLE_ID = 'agy-media-zoom-styles';
var MZ_OVERLAY_ID = 'agy-media-zoom-overlay';

var MZ_MIN_ZOOM = 0.25;
var MZ_MAX_ZOOM = 10.0;
var MZ_ZOOM_STEPS = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 3, 4, 6, 8, 10];

var MZ_DOUBLE_TAP_DELAY_MS = 320;
var MZ_DOUBLE_TAP_MAX_DIST = 44;
var MZ_TAP_MAX_MOVE_PX = 12;
var MZ_TAP_MAX_DURATION_MS = 320;
var MZ_SYNTH_DBLCLICK_SUPPRESS_MS = 500;

var MZ_INERTIA_MIN_VELOCITY = 0.12;
var MZ_INERTIA_STOP_VELOCITY = 0.02;
var MZ_INERTIA_FRICTION = 0.92;
var MZ_VELOCITY_STALE_MS = 85;

var MZ_HOLD_REPEAT_DELAY_MS = 340;
var MZ_HOLD_REPEAT_INTERVAL_MS = 95;

var MZ_MIN_INLINE_IMG_PX = 48;
var MZ_MIN_INLINE_SVG_W = 96;
var MZ_MIN_INLINE_SVG_H = 64;

var MZ_ANIM_DURATION_MS = 210;
var MZ_SLIDE_ANIM_MS = 220;
var MZ_SLIDE_FLICK_VELOCITY = 0.38;
var MZ_SLIDE_FLICK_MIN_PX = 24;
var MZ_GALLERY_TRIGGER_MAX_AGE_MS = 4000;

var MZ_STAGE_SELECTOR = '[data-testid="media-modal-stage"]';
var MZ_MODAL_SELECTOR = '[data-testid="media-modal"]';
var MZ_MODAL_IMAGE_SELECTOR = '[data-testid="media-modal-image"]';
var MZ_MODAL_CLOSE_SELECTOR = '[data-testid="media-modal-close"]';
var MZ_MODAL_PREV_SELECTOR = '[data-testid="media-modal-previous"]';
var MZ_MODAL_NEXT_SELECTOR = '[data-testid="media-modal-next"]';
var MZ_MODAL_COPY_SELECTOR = '[data-testid="media-modal-copy"]';
var MZ_MODAL_DOWNLOAD_SELECTOR = '[data-testid="media-modal-download"]';
var MZ_VIEWPORT_SELECTOR = '[data-testid="zoomable-media-viewport"]';
var MZ_VIEWPORT_STAGE_SELECTOR = '[data-testid="media-viewport-stage"]';
var MZ_VIEWPORT_TOOLBAR_SELECTOR = '[data-testid="media-viewport-toolbar"]';
var MZ_VIEWPORT_CONTENT_SELECTOR = '[data-testid="image-file-viewer"]';
var MZ_CONTEXT_MENU_POPUP_SELECTOR = '[data-testid="context-menu-popup"]:not([data-closed])';

function triggerMzHaptic(type) {
  try {
    if (window.__AG_DESKTOP_PLATFORM__ === 'windows' ||
        (document.documentElement && document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows')) {
      return;
    }
    var k = String(type || 'tap');
    if (k === 'clock_tick' || k === 'light' || k === 'confirm' || k === 'reject') {
      if (window.AndroidBridge && typeof window.AndroidBridge.performTouchHaptic === 'function') {
        window.AndroidBridge.performTouchHaptic(k);
        return;
      }
      if (window.Android && typeof window.Android.performTouchHaptic === 'function') {
        window.Android.performTouchHaptic(k);
        return;
      }
    }
    var bridge = window.Android || window.AndroidBridge;
    if (bridge && typeof bridge.performHapticFeedback === 'function') {
      bridge.performHapticFeedback(window.__AG_NATIVE_BRIDGE_TOKEN__ || '', k === 'clock_tick' ? 'tick' : 'tap');
    }
  } catch (_) {}
}

function nowMs() {
  if (typeof performance !== 'undefined' && typeof performance.now === 'function') {
    return performance.now();
  }
  return Date.now();
}

function scheduleRaf(fn) {
  if (typeof requestAnimationFrame === 'function') {
    return requestAnimationFrame(fn);
  }
  return setTimeout(function () { fn(nowMs()); }, 16);
}

function cancelRaf(id) {
  if (!id) return;
  if (typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(id);
  } else {
    clearTimeout(id);
  }
}

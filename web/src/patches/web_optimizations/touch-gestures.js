/**
 * patches/web_optimizations/touch-gestures.js - Flagship 1:1 finger-tracking
 * touch gesture engine for Paragrav on Android WebView:
 *   1. 1:1 left-edge swipe-to-open & direct drag-to-close for the workbench
 *      mobile sidebar / drawer (plus settings drawer & right side-panel close).
 *   2. 1:1 vertical drag-to-dismiss with upward rubber-band damping and
 *      velocity-aware spring settle for workbench sheets, modals,
 *      dialogs, and bottom popovers (complementing __agAttachSwipeDismiss).
 *   3. Smart gesture exclusion (horizontally scrollable regions, <pre>/<code>,
 *      .xterm, range inputs, active text selection, zoomed media_zoom views).
 *   4. Subtle native Android touch haptics via performTouchHaptic().
 */

function installTouchGestures(global, doc) {
  if (!global || !doc) return null;
  if (global.__agTouchGestures && global.__agTouchGestures.installed) {
    return global.__agTouchGestures;
  }

  var EDGE_OPEN_ZONE_PX = 28;
  var RIGHT_EDGE_BACK_EXCLUSION_PX = 24;
  var PORTRAIT_OPEN_MAX_X_RATIO = 0.72;
  var PORTRAIT_RIGHT_OPEN_MIN_X_RATIO = 0.28;
  var TOUCH_SLOP_PX = 6;
  var TOUCH_SLOP_SQ = TOUCH_SLOP_PX * TOUCH_SLOP_PX;
  var AXIS_RATIO = 1.25;
  var INTERIOR_OPEN_AXIS_RATIO = 1.35;
  var DRAWER_COMMIT_PROGRESS = 0.28;
  var DRAWER_COMMIT_VELOCITY = 0.28; // px/ms
  var PORTRAIT_PUSH_MAX_WIDTH_PX = 520;
  var SHEET_COMMIT_PX = 80;
  var SHEET_COMMIT_RATIO = 0.24;
  var SHEET_COMMIT_VELOCITY = 0.36; // px/ms
  var VELOCITY_WINDOW_MS = 80;
  var DRAWER_PARALLAX_RATIO = 0.12;
  var ENTER_EASE = 'cubic-bezier(0.22, 1, 0.36, 1)';
  var EMPHASIZED_EASE = 'cubic-bezier(0.22, 1, 0.36, 1)';
  var SHEET_EXIT_EASE = 'cubic-bezier(0.2, 0.9, 0.3, 1)';
  var SPRING_EASE = EMPHASIZED_EASE;

  function setSchedulerMotion(active, key, maxMs) {
    try {
      if (global.__agDomScheduler && typeof global.__agDomScheduler.setMotionActive === 'function') {
        global.__agDomScheduler.setMotionActive(active, key, maxMs);
      }
    } catch (_) {}
  }

  function computeDrawerParallaxPx(kind, openProgress, width) {
    var clamped = Math.max(0, Math.min(1, openProgress));
    var isAmbient = Boolean(
      doc && doc.documentElement &&
      doc.documentElement.getAttribute('data-agy-ambient') === 'true'
    );
    // Under Ambient Glass, portrait 100vw push-drawers glide side-by-side (1:1)
    // directly over the ONE fixed root ambient light canvas so neither transparent
    // panel ever overlaps or bleeds through the other.
    var ratio = isAmbient ? 1 : DRAWER_PARALLAX_RATIO;
    var offset = (1 - clamped) * width * ratio;
    return kind === 'side-panel' ? offset : -offset;
  }

  function nowMs() {
    if (typeof performance !== 'undefined' && typeof performance.now === 'function') {
      return performance.now();
    }
    return Date.now();
  }

  function safeTanh(x) {
    if (typeof Math.tanh === 'function') return Math.tanh(x);
    if (x > 19) return 1;
    if (x < -19) return -1;
    var e2 = Math.exp(2 * x);
    return (e2 - 1) / (e2 + 1);
  }

  function rubberBandUp(dy) {
    return -32 * safeTanh(Math.abs(dy) / 110);
  }

  var metricsGeneration = 1;
  var cachedViewportW = 0;
  var cachedViewportH = 0;
  var cachedDrawerWidths = Object.create(null);
  var sheetMetricsCache = typeof WeakMap === 'function' ? new WeakMap() : null;

  function refreshViewportMetrics() {
    var vw = 0;
    var vh = 0;
    try {
      vw = global.innerWidth || (doc.documentElement && doc.documentElement.clientWidth) || 0;
      vh = global.innerHeight || (doc.documentElement && doc.documentElement.clientHeight) || 0;
    } catch (_) {}
    if (vw !== cachedViewportW || vh !== cachedViewportH) {
      cachedViewportW = vw;
      cachedViewportH = vh;
      metricsGeneration++;
      cachedDrawerWidths = Object.create(null);
    }
  }

  function getViewportWidth() {
    var shared = global.__agViewportMetrics;
    if (shared && shared.winWidth > 0) {
      if (shared.winWidth !== cachedViewportW) {
        cachedViewportW = shared.winWidth;
        metricsGeneration++;
        cachedDrawerWidths = Object.create(null);
      }
      return shared.winWidth;
    }
    if (cachedViewportW > 0) return cachedViewportW;
    refreshViewportMetrics();
    return cachedViewportW;
  }

  function getViewportHeight() {
    var shared = global.__agViewportMetrics;
    if (shared && shared.winHeight > 0) {
      if (shared.winHeight !== cachedViewportH) {
        cachedViewportH = shared.winHeight;
        metricsGeneration++;
        cachedDrawerWidths = Object.create(null);
      }
      return shared.winHeight;
    }
    if (cachedViewportH > 0) return cachedViewportH;
    refreshViewportMetrics();
    return cachedViewportH;
  }

  function peekCachedSheetRect(sheet) {
    if (!sheetMetricsCache || !sheet) return null;
    var entry = sheetMetricsCache.get(sheet);
    if (entry && entry.gen === metricsGeneration) return entry;
    return null;
  }

  function getCachedSheetRect(sheet) {
    var cached = peekCachedSheetRect(sheet);
    if (cached) return cached;
    if (!sheet) return null;
    var r = null;
    try {
      if (typeof sheet.getBoundingClientRect === 'function') {
        r = sheet.getBoundingClientRect();
      }
    } catch (_) {}
    var h = (r && r.height) || 0;
    if (!h) {
      try { h = sheet.offsetHeight || 0; } catch (_) {}
    }
    var entry = {
      top: r ? (r.top || 0) : 0,
      height: h,
      bottom: r ? (r.bottom || ((r.top || 0) + h)) : h,
      gen: metricsGeneration
    };
    if (sheetMetricsCache && h > 0) {
      try { sheetMetricsCache.set(sheet, entry); } catch (_) {}
    }
    return entry;
  }

  function invalidateSheetMetrics(sheet) {
    if (sheetMetricsCache && sheet) {
      try { sheetMetricsCache.delete(sheet); } catch (_) {}
    }
  }

  function isLitePerfMode() {
    try {
      if (doc && doc.documentElement && doc.documentElement.getAttribute('data-agy-perf') === 'lite') {
        return true;
      }
      if (typeof global.__agLiteMotionEnabled === 'function' && global.__agLiteMotionEnabled()) {
        return true;
      }
    } catch (_) {}
    return false;
  }

  function prefersReducedMotion() {
    try {
      if (typeof global.matchMedia === 'function') {
        var mql = global.matchMedia('(prefers-reduced-motion: reduce)');
        if (mql && mql.matches) return true;
      }
    } catch (_) {}
    return false;
  }

  function computeSettleDurationMs(remainingPx, velocityPxPerMs) {
    if (prefersReducedMotion()) return 0;
    if (isLitePerfMode()) {
      var liteSpeed = Math.max(2.6, Math.abs(velocityPxPerMs || 0) * 1.8);
      var liteMs = Math.round(Math.abs(remainingPx) / liteSpeed);
      if (liteMs < 55) return 55;
      if (liteMs > 90) return 90;
      return liteMs;
    }
    var speed = Math.max(1.25, Math.abs(velocityPxPerMs || 0) * 1.35);
    var ms = Math.round(Math.abs(remainingPx) / speed);
    if (ms < 100) return 100;
    if (ms > 220) return 220;
    return ms;
  }

  function computeSheetExitDurationMs(remainingPx, velocityPxPerMs) {
    if (prefersReducedMotion()) return 0;
    if (isLitePerfMode()) {
      var liteExitSpeed = Math.max(2.9, Math.abs(velocityPxPerMs || 0) * 1.85);
      var liteExitMs = Math.round(Math.abs(remainingPx) / liteExitSpeed);
      if (liteExitMs < 50) return 50;
      if (liteExitMs > 80) return 80;
      return liteExitMs;
    }
    var speed = Math.max(1.45, Math.abs(velocityPxPerMs || 0) * 1.4);
    var ms = Math.round(Math.abs(remainingPx) / speed);
    if (ms < 90) return 90;
    if (ms > 170) return 170;
    return ms;
  }

  function isPortraitPushDrawer(info) {
    if (!info || (info.kind !== 'sidebar' && info.kind !== 'settings' && info.kind !== 'side-panel')) return false;
    var vw = getViewportWidth();
    return vw > 0 && vw <= PORTRAIT_PUSH_MAX_WIDTH_PX;
  }

  function findShellElement(info) {
    try {
      if (info && info.shell) return info.shell;
      if (info && info.kind === 'settings') {
        var sp = findSettingsPartsLocal();
        if (sp && sp.shell) return sp.shell;
      }
      if (info && info.kind === 'side-panel') {
        var rp = findRightPartsLocal();
        if (rp && rp.host) return rp.host;
      }
      if (info && info.backdrop && typeof info.backdrop.closest === 'function') {
        var sh = info.backdrop.closest('.agy-shell');
        if (sh) return sh;
      }
      return doc.querySelector('.agy-shell');
    } catch (_) {
      return null;
    }
  }

  function findPushMainTarget(info) {
    if (!info) return null;
    if (info.kind === 'settings') {
      if (info.mainSheet && info.mainSheet !== info.drawer && info.mainSheet !== info.backdrop) return info.mainSheet;
      var sp = findSettingsPartsLocal();
      return (sp && sp.pane) || null;
    }
    if (info.kind === 'side-panel') {
      if (info.mainSheet && info.mainSheet !== info.drawer && info.mainSheet !== info.backdrop) return info.mainSheet;
      var rp = findRightPartsLocal();
      return (rp && rp.main) || null;
    }
    var shell = findShellElement(info);
    var root = (info && info.backdrop && info.backdrop.parentElement) || shell || doc;
    var sheet = null;
    try {
      sheet = (root && typeof root.querySelector === 'function' ? root.querySelector('.agy-sheet') : null) ||
        (shell && typeof shell.querySelector === 'function' ? shell.querySelector('.agy-sheet') : null) ||
        doc.querySelector('.agy-sheet');
    } catch (_) {}
    if (sheet && sheet !== info.drawer && sheet !== info.backdrop) return sheet;
    if (info && info.backdrop) {
      var sib = info.backdrop.previousElementSibling;
      if (sib && sib.nodeType === 1 && sib !== info.drawer) return sib;
    }
    try {
      var mainEl = doc.querySelector('main');
      if (mainEl && mainEl !== info.drawer && mainEl !== info.backdrop) return mainEl;
    } catch (_) {}
    return null;
  }

  function getPushTargets(info) {
    if (!info) return [];
    if (info.pushTargets && info.pushTargets.length > 0) return info.pushTargets;
    if (info.mainSheet) return [info.mainSheet];
    return [];
  }

  function fireTouchHaptic(kind) {
    try {
      var k = String(kind || 'light');
      if (typeof global.__agTouchHapticsEnabled === 'function' && !global.__agTouchHapticsEnabled()) {
        return;
      }
      if (typeof global.__agTriggerTouchHaptic === 'function') {
        global.__agTriggerTouchHaptic(k);
        return;
      }
      if (typeof triggerTouchHaptic === 'function') {
        triggerTouchHaptic(k);
        return;
      }
      if (global.AndroidBridge && typeof global.AndroidBridge.performTouchHaptic === 'function') {
        global.AndroidBridge.performTouchHaptic(k);
        return;
      }
      if (global.Android && typeof global.Android.performTouchHaptic === 'function') {
        global.Android.performTouchHaptic(k);
      }
    } catch (_) {}
  }

  function createVelocityTracker() {
    var samples = [];
    return {
      reset: function () {
        samples.length = 0;
      },
      push: function (pos, ts) {
        var t = typeof ts === 'number' ? ts : nowMs();
        samples.push({ p: pos, t: t });
        var cutoff = t - (VELOCITY_WINDOW_MS + 5);
        while (samples.length > 2 && samples[0].t < cutoff) {
          samples.shift();
        }
        if (samples.length > 14) {
          samples.splice(0, samples.length - 14);
        }
      },
      velocity: function (ts) {
        if (samples.length < 2) return 0;
        var now = typeof ts === 'number' ? ts : nowMs();
        var last = samples[samples.length - 1];
        if ((now - last.t) > 100) return 0;
        var first = samples[0];
        var dt = last.t - first.t;
        if (dt < 1) return 0;
        return (last.p - first.p) / dt;
      }
    };
  }

  function asElement(node) {
    if (!node) return null;
    return node.nodeType === 1 ? node : (node.parentElement || null);
  }

  function safeClosest(el, sel) {
    if (!el || typeof el.closest !== 'function') return null;
    try {
      return el.closest(sel);
    } catch (_) {
      return null;
    }
  }

  function hasActiveSelection() {
    try {
      if (typeof global.getSelection === 'function') {
        var sel = global.getSelection();
        if (sel && String(sel).trim().length > 0) return true;
      }
    } catch (_) {}
    return false;
  }

  function isMediaZoomActiveOrTargeted(el) {
    if (el && safeClosest(el, '.agy-mz-overlay, [data-testid="media-modal"]:not([data-closed]), [data-testid="zoomable-media-viewport"], .agy-mz-stage')) {
      return true;
    }
    try {
      if (doc.querySelector('.agy-mz-overlay, [data-testid="media-modal"]:not([data-closed])')) {
        return true;
      }
    } catch (_) {}
    return false;
  }

  function hasOpenCustomModal() {
    try {
      return Boolean(doc.querySelector(
        '.agy-ai-backdrop, .agy-cat-backdrop, .agy-ga-backdrop, .agy-remote-backdrop, ' +
        '.agy-picker-backdrop, .agy-cat-filter-backdrop, .agy-term-copy-backdrop, .agy-mz-overlay, ' +
        '.agy-tel-modal-backdrop, .agy-tel-picker-backdrop, .agy-tel-drawer-backdrop'
      ));
    } catch (_) {
      return false;
    }
  }

  function isToggleLikelyVisible(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.hasAttribute && (el.hasAttribute('hidden') || el.hasAttribute('data-closed'))) return false;
    if (el.getAttribute && el.getAttribute('aria-hidden') === 'true') return false;
    if (el.style && (el.style.display === 'none' || el.style.visibility === 'hidden' || el.style.pointerEvents === 'none')) {
      return false;
    }
    return true;
  }

  function isFastExcludedTarget(target, mode, kind) {
    if (hasActiveSelection()) return true;
    var el = asElement(target);
    if (!el) return false;
    if (safeClosest(el, '.agy-mz-overlay, [data-testid="media-modal"]:not([data-closed]), [data-testid="zoomable-media-viewport"], .agy-mz-stage, pre, code, .xterm, .monaco-editor, input[type="range"], [role="slider"], [data-agy-no-drawer-swipe], [data-testid="bottom-terminal-panel"]')) {
      return true;
    }
    if (mode === 'open-left' || mode === 'open-right' || mode === 'open-either') {
      var openExcl = '[data-testid="agent-message-bubble"], ' +
        'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"]';
      if (kind !== 'settings') {
        openExcl += ', [data-testid="settings-main-scroller"], [data-testid="settings-sidebar"]';
      }
      if (safeClosest(el, openExcl)) {
        return true;
      }
    }
    return false;
  }

  function isElementVisibleOpen(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.hasAttribute && (el.hasAttribute('hidden') || el.hasAttribute('data-closed'))) return false;
    if (el.getAttribute && el.getAttribute('aria-hidden') === 'true') return false;
    if (el.style && (el.style.display === 'none' || el.style.visibility === 'hidden' || el.style.pointerEvents === 'none')) {
      return false;
    }
    if (typeof el.getBoundingClientRect === 'function') {
      try {
        var r = el.getBoundingClientRect();
        if (r && (r.width <= 0 || r.height <= 0)) return false;
      } catch (_) {}
    }
    return true;
  }

  function hasOpenBlockingOverlay(leftDrawerEl, allowedContainer) {
    if (hasOpenCustomModal()) return true;
    try {
      var candidates = doc.querySelectorAll(
        '[data-bottom-sheet-popup][data-open], ' +
        '[data-popover-popup][data-open], ' +
        '[role="menu"][data-open], ' +
        '[role="dialog"][data-open], ' +
        '[role="dialog"][data-state="open"], ' +
        '[role="alertdialog"][data-open], ' +
        '[role="alertdialog"][data-state="open"], ' +
        '[data-testid="model-selector-panel"], ' +
        '[data-testid="permissions-menu"], ' +
        '[data-testid="settings-menu-backdrop"], ' +
        '[data-testid="plugin-source-caution-modal"], ' +
        '[data-testid="plugin-updates-popover"], ' +
        '[data-testid="rc-pairing-modal"], ' +
        '[data-testid="configure-branches-dialog"], ' +
        '[data-radix-popper-content-wrapper]'
      );
      for (var i = 0; i < candidates.length; i++) {
        var c = candidates[i];
        if (!c || c === leftDrawerEl) continue;
        if (allowedContainer && (c === allowedContainer || (typeof c.contains === 'function' && leftDrawerEl && c.contains(leftDrawerEl)))) {
          continue;
        }
        if (isElementVisibleOpen(c)) return true;
      }
    } catch (_) {}
    return false;
  }

  function isHorizontallyScrollableAncestor(target, stopEl) {
    var cur = asElement(target);
    var docEl = doc.documentElement;
    var body = doc.body;
    while (cur && cur !== stopEl && cur !== docEl && cur !== body) {
      if (cur.scrollWidth > cur.clientWidth + 2) {
        var tag = (cur.tagName || '').toLowerCase();
        if (tag === 'pre' || tag === 'code' || tag === 'table' || tag === 'textarea' || tag === 'input') {
          return true;
        }
        var ovX = '';
        try {
          ovX = global.getComputedStyle ? global.getComputedStyle(cur).overflowX : '';
        } catch (_) {}
        if (ovX === 'auto' || ovX === 'scroll' || ovX === 'overlay') {
          return true;
        }
      }
      cur = cur.parentElement;
    }
    return false;
  }

  function isExcludedFromDrawerSwipe(target, stopEl, mode, kind) {
    if (hasActiveSelection()) return true;
    var el = asElement(target);
    if (!el) return false;
    if (isMediaZoomActiveOrTargeted(el)) return true;
    if (safeClosest(el, 'pre, code, .xterm, .monaco-editor, input[type="range"], [role="slider"], [data-agy-no-drawer-swipe], [data-testid="bottom-terminal-panel"]')) {
      return true;
    }
    if (mode === 'open-left' || mode === 'open-right' || mode === 'open-either') {
      var openExcl = '[data-testid="agent-message-bubble"], ' +
        'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"]';
      if (kind !== 'settings') {
        openExcl += ', [data-testid="settings-main-scroller"], [data-testid="settings-sidebar"]';
      }
      if (safeClosest(el, openExcl)) {
        return true;
      }
    }
    if (isHorizontallyScrollableAncestor(el, stopEl)) {
      return true;
    }
    return false;
  }

  function isElementPointerAuto(el, allowComputed) {
    if (!el) return false;
    var pe = el.style ? el.style.pointerEvents : '';
    if (pe === 'auto') return true;
    if (pe === 'none') return false;
    if (allowComputed === false) return false;
    try {
      if (global.getComputedStyle) {
        return global.getComputedStyle(el).pointerEvents === 'auto';
      }
    } catch (_) {}
    return false;
  }

  function hasClassSub(el, sub) {
    if (!el || typeof el.className !== 'string') return false;
    return el.className.indexOf(sub) !== -1;
  }

  function findSettingsPartsLocal() {
    try {
      if (global.__agGeminiSidebarHooks && typeof global.__agGeminiSidebarHooks.findSettingsLayoutParts === 'function') {
        var fromHooks = global.__agGeminiSidebarHooks.findSettingsLayoutParts(doc);
        if (fromHooks && fromHooks.shell) return fromHooks;
      }
    } catch (_) {}

    var scroller = null;
    try {
      scroller = doc.querySelector('[data-testid="settings-main-scroller"]');
    } catch (_) {}
    if (!scroller) return null;

    var modalContainer = safeClosest(scroller, '.settings-modal-container');
    var shell = null;
    var cur = scroller.parentElement;
    var steps = 0;
    while (cur && cur !== modalContainer && cur !== doc.body && cur !== doc.documentElement && steps < 10) {
      steps++;
      if (cur.classList && cur.classList.contains('flex-col') && cur.children && cur.children.length >= 2) {
        for (var i = 0; i < cur.children.length; i++) {
          var ch = cur.children[i];
          if (!ch || ch.nodeType !== 1) continue;
          if (ch.classList && ch.classList.contains('agy-gem-settings-ghost')) continue;
          if ((ch.tagName || '').toUpperCase() === 'BUTTON' ||
              (ch.classList && ch.classList.contains('h-12')) ||
              (ch.classList && ch.classList.contains('surface-opaque') && ch.querySelector && ch.querySelector('[data-testid="settings-sidebar"]'))) {
            shell = cur;
            break;
          }
        }
        if (shell) break;
      }
      cur = cur.parentElement;
    }
    if (!shell) return null;

    var modalCloseBtn = null;
    if (modalContainer && modalContainer.children) {
      for (var m = 0; m < modalContainer.children.length; m++) {
        var mc = modalContainer.children[m];
        if (mc && mc.nodeType === 1 && (mc.tagName || '').toUpperCase() === 'BUTTON') {
          modalCloseBtn = mc;
          break;
        }
      }
    }

    var pane = null;
    var header = null;
    var menuBtn = null;
    var drawer = null;
    var backdrop = null;
    var kids = shell.children || [];
    for (var k = 0; k < kids.length; k++) {
      var kid = kids[k];
      if (!kid || kid.nodeType !== 1) continue;
      if (kid.classList && kid.classList.contains('agy-gem-settings-ghost')) continue;
      if (kid === scroller || (typeof kid.contains === 'function' && kid.contains(scroller))) {
        pane = kid;
        continue;
      }
      var tag = (kid.tagName || '').toUpperCase();
      if (tag === 'BUTTON' && !menuBtn) {
        menuBtn = kid;
        continue;
      }
      if (tag === 'DIV') {
        var hasSb = false;
        try { hasSb = Boolean(kid.querySelector && kid.querySelector('[data-testid="settings-sidebar"]')); } catch (_) {}
        if (hasSb) {
          drawer = kid;
          continue;
        }
        if (!header && ((kid.classList && kid.classList.contains('h-12')) || (!hasClassSub(kid, 'inset-0') && !hasClassSub(kid, 'bg-black')))) {
          header = kid;
          continue;
        }
        if (hasClassSub(kid, 'inset-0') || hasClassSub(kid, 'bg-black')) {
          backdrop = kid;
        }
      }
    }
    if (drawer && !backdrop) {
      var prev = drawer.previousElementSibling;
      if (prev && prev.nodeType === 1 && (prev.tagName || '').toUpperCase() === 'DIV' &&
          prev !== header && prev !== pane && !(prev.classList && prev.classList.contains('agy-gem-settings-ghost'))) {
        backdrop = prev;
      }
    }
    return {
      modalContainer: modalContainer,
      shell: shell,
      pane: pane,
      header: header,
      menuBtn: menuBtn,
      modalCloseBtn: modalCloseBtn,
      backdrop: backdrop,
      drawer: drawer,
      isOpen: Boolean(drawer)
    };
  }

  function findRightPartsLocal(skipComputed) {
    try {
      if (global.__agGeminiSidebarHooks && typeof global.__agGeminiSidebarHooks.findRightSidebarParts === 'function') {
        var fromHooks = global.__agGeminiSidebarHooks.findRightSidebarParts(doc);
        if (fromHooks && fromHooks.drawer && fromHooks.backdrop) return fromHooks;
      }
    } catch (_) {}

    var wrapper = null;
    try {
      wrapper = doc.querySelector('[data-testid="side-panel-popover"]');
    } catch (_) {}
    if (!wrapper) return null;
    var kids = wrapper.children;
    if (!kids || kids.length < 2) return null;
    var backdrop = null;
    try {
      backdrop = wrapper.querySelector('[data-testid="side-panel-popover-backdrop"]');
    } catch (_) {}
    if (!backdrop) backdrop = kids[0];
    var panel = (backdrop && backdrop.nextElementSibling) || kids[1];
    if (!backdrop || !panel || panel === backdrop) return null;

    var host = wrapper.parentElement || null;
    var main = wrapper.previousElementSibling || null;
    if (main && main.nodeType !== 1) main = null;

    var isOpen = false;
    if (main && main.getAttribute && main.getAttribute('data-split-overlaid') === 'true') {
      isOpen = true;
    } else if (panel.style && panel.style.visibility === 'visible') {
      isOpen = true;
    } else if (panel.style && panel.style.visibility === 'hidden') {
      isOpen = false;
    } else if ((host && host.classList && host.classList.contains('agy-gem-right-open')) ||
        (doc.body && doc.body.classList && doc.body.classList.contains('agy-gem-right-open'))) {
      isOpen = true;
    } else if (isElementPointerAuto(backdrop, !skipComputed) || isElementPointerAuto(panel, !skipComputed)) {
      isOpen = true;
    }

    return {
      popover: wrapper,
      host: host,
      main: main,
      backdrop: backdrop,
      drawer: panel,
      isOpen: isOpen
    };
  }

  function buildSettingsTargets(parts) {
    var out = [];
    if (!parts) return out;
    if (parts.pane) out.push(parts.pane);
    if (parts.header) out.push(parts.header);
    if (parts.menuBtn) out.push(parts.menuBtn);
    if (parts.modalCloseBtn) out.push(parts.modalCloseBtn);
    return out;
  }

  function findMainSidebarToggleButton() {
    try {
      var buttons = doc.querySelectorAll('[data-testid="sidebar-toggle"]');
      for (var i = 0; i < buttons.length; i++) {
        var b = buttons[i];
        if (!b || b.isConnected === false) continue;
        if (safeClosest(b, '[data-testid="side-panel-popover"], [data-testid="side-panel-popover-content"]')) {
          continue;
        }
        return b;
      }
      return doc.querySelector('button[aria-label*="sidebar" i]');
    } catch (_) {
      return null;
    }
  }

  function detectLeftDrawer(skipComputed) {
    // 1. Real upstream Mobile Settings sidebar drawer (open OR closed on portrait)
    var sp = findSettingsPartsLocal();
    if (sp && sp.shell && (sp.drawer || sp.menuBtn)) {
      var targets = buildSettingsTargets(sp);
      return {
        kind: 'settings',
        side: 'left',
        shell: sp.shell,
        modalContainer: sp.modalContainer,
        mainSheet: sp.pane,
        pushTargets: targets,
        backdrop: sp.backdrop,
        drawer: sp.drawer,
        toggleBtn: sp.menuBtn,
        isOpen: Boolean(sp.drawer)
      };
    }

    // 1b. Legacy fallback selector for synthetic tests/older markup
    var settingsBackdrop = null;
    try {
      settingsBackdrop = doc.querySelector('[data-testid="settings-menu-backdrop"]');
    } catch (_) {}
    if (settingsBackdrop) {
      var settingsDrawer = doc.querySelector('[data-testid="settings-menu-drawer"]:not(.agy-gem-settings-ghost)') || settingsBackdrop.nextElementSibling;
      if (settingsDrawer && settingsDrawer !== settingsBackdrop &&
          !(settingsDrawer.classList && settingsDrawer.classList.contains('agy-gem-settings-ghost'))) {
        return {
          kind: 'settings',
          side: 'left',
          shell: settingsBackdrop.parentElement,
          modalContainer: safeClosest(settingsBackdrop, '.settings-modal-container'),
          mainSheet: null,
          pushTargets: [],
          backdrop: settingsBackdrop,
          drawer: settingsDrawer,
          toggleBtn: null,
          isOpen: true
        };
      }
    }

    // 2. Primary workbench responsive sidebar drawer
    var backdrop = null;
    try {
      backdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
    } catch (_) {}
    if (!backdrop) return null;

    var drawer = backdrop.nextElementSibling;
    if (!drawer || drawer.nodeType !== 1) {
      try {
        drawer = backdrop.parentElement && backdrop.parentElement.querySelector('[role="dialog"]');
      } catch (_) {
        drawer = null;
      }
    }
    if (!drawer || drawer.nodeType !== 1 || drawer === backdrop) return null;

    var ariaHidden = drawer.getAttribute ? drawer.getAttribute('aria-hidden') : null;
    var isOpen = ariaHidden === 'false' ||
      (ariaHidden !== 'true' && (
        Boolean(doc.body && doc.body.classList && doc.body.classList.contains('agy-gem-drawer-open')) ||
        isElementPointerAuto(backdrop, !skipComputed)
      ));
    var toggleBtn = findMainSidebarToggleButton();

    return {
      kind: 'sidebar',
      side: 'left',
      backdrop: backdrop,
      drawer: drawer,
      toggleBtn: toggleBtn,
      isOpen: isOpen
    };
  }

  function detectRightDrawer(skipComputed) {
    var rp = findRightPartsLocal(skipComputed);
    if (!rp || !rp.drawer || !rp.backdrop) return null;
    var toggleBtn = null;
    try {
      toggleBtn = doc.querySelector('[data-testid="toggle-aux-sidebar"]') ||
        doc.querySelector('[data-testid="mobile-toggle-aux-sidebar"]');
    } catch (_) {}
    if (!rp.isOpen && (!toggleBtn || !isToggleLikelyVisible(toggleBtn))) {
      return null;
    }
    return {
      kind: 'side-panel',
      side: 'right',
      shell: rp.host,
      mainSheet: rp.main,
      pushTargets: rp.main ? [rp.main] : [],
      backdrop: rp.backdrop,
      drawer: rp.drawer,
      toggleBtn: toggleBtn,
      isOpen: rp.isOpen
    };
  }

  function detectOpenRightPanel() {
    var right = detectRightDrawer();
    if (!right || !right.isOpen) return null;
    return right;
  }

  // Inject stock-neutral styles for drawer dragging & touch drag handle bars
  function installTouchGestureStyles() {
    if (doc.querySelector('style[data-agy="touch-gestures"]')) return;
    var style = doc.createElement('style');
    style.setAttribute('data-agy', 'touch-gestures');
    style.textContent = [
      'html.agy-drawer-dragging,',
      'html.agy-drawer-dragging body,',
      'html.agy-drawer-dragging [data-testid="chat-container"],',
      'html.agy-drawer-dragging .prose {',
      '  user-select: none !important;',
      '  -webkit-user-select: none !important;',
      '}',
      'html.agy-drawer-dragging,',
      'html.agy-drawer-dragging body {',
      '  touch-action: none;',
      '}',
      'html.agy-sheet-dragging,',
      'html.agy-sheet-dragging body,',
      'html.agy-sheet-dragging [data-agy-sheet-dragging="1"] {',
      '  user-select: none !important;',
      '  -webkit-user-select: none !important;',
      '}',
      '@media (max-width: 520px) {',
      '  .agy-shell [data-testid="sidebar-split"] {',
      '    background: transparent !important;',
      '    background-color: transparent !important;',
      '  }',
      '  .agy-shell.agy-gem-drawer-pushing .agy-sheet {',
      '    z-index: 55 !important;',
      '    will-change: transform;',
      '    backface-visibility: hidden;',
      '    -webkit-backface-visibility: hidden;',
      '  }',
      '  html:not([data-agy-ambient="true"]) .agy-shell.agy-gem-drawer-pushing .agy-sheet {',
      '    background: var(--background) !important;',
      '  }',
      '  .agy-shell.agy-gem-drawer-pushing [data-testid="sidebar-popover-backdrop"] {',
      '    background: transparent !important;',
      '    opacity: 0 !important;',
      '  }',
      '  .agy-shell.agy-gem-drawer-pushing [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] {',
      '    visibility: visible !important;',
      '    animation: none !important;',
      '    will-change: transform;',
      '    backface-visibility: hidden;',
      '    -webkit-backface-visibility: hidden;',
      '  }',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-pane,',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-header {',
      '    z-index: 55 !important;',
      '    will-change: transform;',
      '    backface-visibility: hidden;',
      '    -webkit-backface-visibility: hidden;',
      '  }',
      '  html:not([data-agy-ambient="true"]) .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-pane,',
      '  html:not([data-agy-ambient="true"]) .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-header {',
      '    background-color: var(--background) !important;',
      '  }',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-menu-btn {',
      '    z-index: 56 !important;',
      '  }',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-backdrop,',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing > div.inset-0.z-40 {',
      '    background: transparent !important;',
      '    opacity: 0 !important;',
      '  }',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing [data-testid="settings-menu-drawer"],',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing .agy-gem-settings-drawer,',
      '  .agy-gem-settings-shell.agy-gem-settings-drawer-pushing > div.surface-opaque.z-50,',
      '  body.agy-gem-settings-drawer-pushing .settings-modal-container div.surface-opaque.z-50 {',
      '    animation: none !important;',
      '    transition: none !important;',
      '    will-change: transform;',
      '  }',
      '  .agy-gem-right-host.agy-gem-right-pushing .agy-gem-right-main {',
      '    z-index: 55 !important;',
      '    will-change: transform;',
      '    backface-visibility: hidden;',
      '    -webkit-backface-visibility: hidden;',
      '  }',
      '  html:not([data-agy-ambient="true"]) .agy-gem-right-host.agy-gem-right-pushing .agy-gem-right-main {',
      '    background-color: var(--background) !important;',
      '  }',
      '  .agy-gem-right-host.agy-gem-right-pushing [data-testid="side-panel-popover"] > div:first-child {',
      '    background: transparent !important;',
      '    opacity: 0 !important;',
      '  }',
      '  .agy-gem-right-host.agy-gem-right-pushing [data-testid="side-panel-popover"] > div:nth-child(2) {',
      '    transition: none !important;',
      '    visibility: visible !important;',
      '    will-change: transform;',
      '    backface-visibility: hidden;',
      '    -webkit-backface-visibility: hidden;',
      '  }',
      '  .agy-gem-right-host.agy-gem-right-pushing [data-testid="side-panel-popover-content"] {',
      '    width: 100% !important;',
      '  }',
      '}',
      '[data-agy-sheet-dragging="1"] {',
      '  will-change: transform;',
      '  touch-action: none;',
      '  backface-visibility: hidden;',
      '  -webkit-backface-visibility: hidden;',
      '}',
      '@media (pointer: coarse) {',
      '  [data-testid="bottom-sheet-grabber"] {',
      '    width: 36px;',
      '    height: 4px;',
      '    border-radius: 9999px;',
      '    flex-shrink: 0;',
      '  }',
      '}'
    ].join('\n');
    (doc.head || doc.documentElement).appendChild(style);
  }

  // =========================================================================
  // 1. 1:1 Finger-Tracking Sidebar / Drawer Swipe
  // =========================================================================
  var drawerDrag = null;
  var drawerSettleTimer = 0;
  var drawerRestoreTimer = 0;
  var drawerSettleEndCleanup = null;
  var pendingDrawerSettle = null;
  var drawerStylesDirty = false;

  function clearDrawerTimers() {
    if (drawerSettleTimer) {
      clearTimeout(drawerSettleTimer);
      drawerSettleTimer = 0;
    }
    if (drawerRestoreTimer) {
      clearTimeout(drawerRestoreTimer);
      drawerRestoreTimer = 0;
    }
    if (drawerSettleEndCleanup) {
      var clean = drawerSettleEndCleanup;
      drawerSettleEndCleanup = null;
      try { clean(); } catch (_) {}
    }
  }

  function cancelDrawerDragRaf(d) {
    if (d && d.rafId && typeof global.cancelAnimationFrame === 'function') {
      try { global.cancelAnimationFrame(d.rafId); } catch (_) {}
    }
    if (d) d.rafId = 0;
  }

  function flushOtherDrawerSettle(targetDrawerEl) {
    var pending = pendingDrawerSettle;
    if (!pending) return;
    if (targetDrawerEl && pending.drawerEl === targetDrawerEl) return;
    pendingDrawerSettle = null;
    clearDrawerTimers();
    if (typeof pending.flush === 'function') {
      try { pending.flush(); } catch (_) {}
    }
  }

  function cancelSameDrawerSettle(drawerEl) {
    var pending = pendingDrawerSettle;
    if (!pending || pending.drawerEl !== drawerEl) return;
    pendingDrawerSettle = null;
    clearDrawerTimers();
  }

  function isDrawerClosingSettle(drawerEl) {
    return Boolean(pendingDrawerSettle && pendingDrawerSettle.drawerEl === drawerEl && pendingDrawerSettle.isClosing);
  }

  function clearDrawerDragClasses() {
    try {
      if (doc.documentElement && doc.documentElement.classList) {
        doc.documentElement.classList.remove('agy-drawer-dragging');
      }
    } catch (_) {}
  }

  function setPushDrawerClasses(info, pushing) {
    try {
      if (!info) {
        if (doc.body && doc.body.classList) {
          doc.body.classList.remove('agy-gem-drawer-pushing');
          doc.body.classList.remove('agy-gem-settings-drawer-pushing');
          doc.body.classList.remove('agy-gem-right-pushing');
        }
        var els = doc.querySelectorAll('.agy-gem-drawer-pushing, .agy-gem-settings-drawer-pushing, .agy-gem-right-pushing');
        for (var i = 0; i < els.length; i++) {
          if (els[i] && els[i].classList) {
            els[i].classList.remove('agy-gem-drawer-pushing');
            els[i].classList.remove('agy-gem-settings-drawer-pushing');
            els[i].classList.remove('agy-gem-right-pushing');
          }
        }
        return;
      }
      var cls = info.kind === 'settings'
        ? 'agy-gem-settings-drawer-pushing'
        : (info.kind === 'side-panel' ? 'agy-gem-right-pushing' : 'agy-gem-drawer-pushing');
      var shell = (info && info.shell) || findShellElement(info);
      if (pushing) {
        drawerStylesDirty = true;
      }
      if (pushing && info.kind === 'side-panel') {
        if (shell && shell.classList) shell.classList.add('agy-gem-right-host');
        if (info.mainSheet && info.mainSheet.classList) info.mainSheet.classList.add('agy-gem-right-main');
      }
      if (shell && shell.classList) {
        if (pushing) shell.classList.add(cls);
        else shell.classList.remove(cls);
      }
      if (doc.body && doc.body.classList) {
        if (pushing) doc.body.classList.add(cls);
        else doc.body.classList.remove(cls);
      }
    } catch (_) {}
  }

  function syncDrawerOpenClasses(info, openState) {
    try {
      if (!info) return;
      var cls = info.kind === 'settings'
        ? 'agy-gem-settings-drawer-open'
        : (info.kind === 'side-panel' ? 'agy-gem-right-open' : 'agy-gem-drawer-open');
      var shell = (info && info.shell) || findShellElement(info);
      if (shell && shell.classList) {
        if (openState) shell.classList.add(cls);
        else shell.classList.remove(cls);
      }
      if (info.kind === 'settings' && info.modalContainer && info.modalContainer.classList) {
        if (openState) info.modalContainer.classList.add(cls);
        else info.modalContainer.classList.remove(cls);
      }
      if (doc.body && doc.body.classList) {
        if (openState) doc.body.classList.add(cls);
        else doc.body.classList.remove(cls);
      }
    } catch (_) {}
  }

  function markDrawerSettled(drawerEl, settled) {
    if (!drawerEl) return;
    try {
      if (settled) {
        if (typeof drawerEl.removeAttribute === 'function') {
          drawerEl.removeAttribute('data-agy-drawer-reveal');
        }
        if (typeof drawerEl.setAttribute === 'function') {
          drawerEl.setAttribute('data-agy-drawer-settled', '1');
        }
      } else {
        if (typeof drawerEl.removeAttribute === 'function') {
          drawerEl.removeAttribute('data-agy-drawer-settled');
          drawerEl.removeAttribute('data-agy-drawer-reveal');
        }
      }
    } catch (_) {}
  }

  function clearMainSheetInlineStyles(mainSheet) {
    if (!mainSheet || !mainSheet.style) return;
    try {
      mainSheet.style.transition = '';
      mainSheet.style.transform = '';
      mainSheet.style.opacity = '';
      mainSheet.style.zIndex = '';
      mainSheet.style.pointerEvents = '';
      mainSheet.style.willChange = '';
    } catch (_) {}
  }

  function clearPushTargetsInlineStyles(info) {
    var targets = getPushTargets(info);
    for (var i = 0; i < targets.length; i++) {
      clearMainSheetInlineStyles(targets[i]);
    }
  }

  function applyPushTargetsTransform(targets, xPx) {
    var tf = 'translate3d(' + xPx.toFixed(1) + 'px, 0, 0)';
    for (var i = 0; i < targets.length; i++) {
      if (targets[i] && targets[i].style) {
        targets[i].style.transform = tf;
      }
    }
  }

  function applyPushTargetsTransition(targets, transitionStr) {
    for (var i = 0; i < targets.length; i++) {
      if (targets[i] && targets[i].style) {
        targets[i].style.transition = transitionStr;
      }
    }
  }

  function preparePushTargetsForDrag(targets) {
    for (var i = 0; i < targets.length; i++) {
      var t = targets[i];
      if (!t || !t.style) continue;
      t.style.transition = 'none';
      if (!t.classList || !t.classList.contains('agy-gem-settings-modal-close')) {
        t.style.zIndex = (t.classList && t.classList.contains('agy-gem-settings-menu-btn')) ? '56' : '55';
      }
      t.style.pointerEvents = 'none';
    }
  }

  function suppressSettingsCloseGhost(ms) {
    try {
      if (global.__agGeminiSidebarHooks && typeof global.__agGeminiSidebarHooks.suppressSettingsGhost === 'function') {
        global.__agGeminiSidebarHooks.suppressSettingsGhost(ms);
      }
    } catch (_) {}
  }

  function isDrawerActuallyOpen(info) {
    if (!info) return false;
    try {
      if (info.kind === 'settings') {
        if (info.drawer && info.drawer.isConnected !== false) return true;
        var sp = findSettingsPartsLocal();
        return Boolean(sp && sp.drawer && sp.drawer.isConnected !== false);
      }
      if (!info.drawer || info.drawer.isConnected === false) return false;
      if (info.kind === 'sidebar') {
        return info.drawer.getAttribute('aria-hidden') === 'false';
      }
      if (info.kind === 'side-panel') {
        if (info.mainSheet && typeof info.mainSheet.getAttribute === 'function') {
          if (info.mainSheet.getAttribute('data-split-overlaid') === 'true') return true;
          if (info.drawer.style && info.drawer.style.visibility === 'hidden') return false;
          if (info.backdrop && info.backdrop.style && info.backdrop.style.pointerEvents === 'none') return false;
          return false;
        }
        if (info.drawer.style && info.drawer.style.visibility === 'hidden') return false;
        if (info.backdrop && info.backdrop.style && info.backdrop.style.pointerEvents === 'none') return false;
        return true;
      }
    } catch (_) {}
    return false;
  }

  function restoreDrawerInlineStyles(info, keepOpen) {
    if (!info) return;
    try {
      if (info.kind === 'settings' && (!info.drawer || info.drawer.isConnected === false)) {
        var latestSp = findSettingsPartsLocal();
        if (latestSp) {
          if (latestSp.drawer) info.drawer = latestSp.drawer;
          if (latestSp.backdrop) info.backdrop = latestSp.backdrop;
        }
      }
      // Never force a dark backdrop back to opacity:1 or strip React's inline
      // opacity:0 when the underlying React drawer/panel state is already closed.
      var openState = Boolean(keepOpen) && isDrawerActuallyOpen(info);
      var origDrawerTrans = typeof info.origDrawerTransition === 'string' ? info.origDrawerTransition : '';
      var origBackdropTrans = typeof info.origBackdropTransition === 'string' ? info.origBackdropTransition : '';

      // Mark swipe-settled BEFORE removing .agy-gem-*-drawer-pushing or clearing
      // inline animation so agyGemPushDrawerReveal NEVER replays after swipe settle.
      markDrawerSettled(info.drawer, openState);
      if (info.kind === 'side-panel' && !openState && info.drawer && info.drawer.style) {
        // Hide closed right drawer BEFORE dropping .agy-gem-right-pushing so releasing
        // the pushing visibility override never sparks a 230ms visibility-transition flash.
        info.drawer.style.transition = 'none';
        info.drawer.style.visibility = 'hidden';
        info.drawer.style.opacity = '0';
        info.drawer.style.pointerEvents = 'none';
      }
      syncDrawerOpenClasses(info, openState);
      clearPushTargetsInlineStyles(info);
      setPushDrawerClasses(info, false);
      try {
        var animCls = info.kind === 'settings'
          ? 'agy-gem-settings-drawer-animating'
          : (info.kind === 'side-panel' ? 'agy-gem-right-animating' : 'agy-gem-drawer-animating');
        var animShell = (info && info.shell) || findShellElement(info);
        if (animShell && animShell.classList) animShell.classList.remove(animCls);
        if (doc.body && doc.body.classList) doc.body.classList.remove(animCls);
      } catch (_) {}

      if (info.drawer && info.drawer.style) {
        info.drawer.style.opacity = '';
        info.drawer.style.animation = '';
        info.drawer.style.willChange = '';
        if (info.kind === 'sidebar') {
          info.drawer.style.visibility = '';
          info.drawer.style.transition = origDrawerTrans;
          info.drawer.style.transform = openState ? 'translateX(0)' : 'translateX(-100%)';
          info.drawer.style.pointerEvents = openState ? 'auto' : 'none';
        } else if (info.kind === 'side-panel') {
          info.drawer.style.transition = origDrawerTrans;
          info.drawer.style.transform = openState ? 'translateX(0%)' : 'translateX(100%)';
          info.drawer.style.visibility = openState ? 'visible' : 'hidden';
          info.drawer.style.pointerEvents = openState ? 'auto' : 'none';
        } else {
          info.drawer.style.visibility = '';
          info.drawer.style.transition = origDrawerTrans;
          info.drawer.style.transform = '';
          info.drawer.style.pointerEvents = openState ? 'auto' : '';
        }
      }
      if (info.backdrop && info.backdrop.style) {
        info.backdrop.style.background = '';
        if (info.kind === 'sidebar') {
          info.backdrop.style.transition = origBackdropTrans;
          info.backdrop.style.opacity = info.isPush ? '0' : (openState ? '1' : '0');
          info.backdrop.style.pointerEvents = openState ? 'auto' : 'none';
        } else if (info.kind === 'side-panel') {
          info.backdrop.style.transition = origBackdropTrans;
          info.backdrop.style.opacity = info.isPush ? '0' : (openState ? '1' : '0');
          info.backdrop.style.pointerEvents = openState ? 'auto' : 'none';
        } else {
          info.backdrop.style.transition = origBackdropTrans;
          info.backdrop.style.opacity = info.isPush ? '0' : (openState ? '' : '0');
        }
      }
      setSchedulerMotion(false, 'drawer-drag');
      drawerStylesDirty = false;
      if (global.__agGeminiUi && typeof global.__agGeminiUi.syncState === 'function') {
        try { global.__agGeminiUi.syncState(); } catch (_) {}
      }
    } catch (_) {}
  }

  function reconcileStaleDrawerBackdrops() {
    if (drawerDrag || drawerSettleTimer || drawerRestoreTimer) return;
    drawerStylesDirty = false;
    try {
      setPushDrawerClasses(null, false);
      var staleNodes = doc.querySelectorAll('.agy-sheet, .agy-gem-settings-pane, .agy-gem-settings-header, .agy-gem-settings-menu-btn, .agy-gem-settings-modal-close, .agy-gem-right-main');
      for (var i = 0; i < staleNodes.length; i++) {
        var st = staleNodes[i];
        if (st && st.style && (st.style.zIndex === '55' || st.style.zIndex === '56')) {
          clearMainSheetInlineStyles(st);
        }
      }
    } catch (_) {}
    try {
      var spWrapper = doc.querySelector('[data-testid="side-panel-popover"]');
      if (spWrapper && spWrapper.children && spWrapper.children.length >= 2) {
        var spBackdrop = spWrapper.querySelector('[data-testid="side-panel-popover-backdrop"]') || spWrapper.children[0];
        var spPanel = (spBackdrop && spBackdrop.nextElementSibling) || spWrapper.children[1];
        if (spBackdrop && spPanel && spPanel !== spBackdrop &&
            spPanel.style && spPanel.style.visibility === 'hidden' &&
            spBackdrop.style && spBackdrop.style.pointerEvents === 'none' &&
            spBackdrop.style.opacity !== '0') {
          spBackdrop.style.opacity = '0';
        }
      }
    } catch (_) {}
    try {
      var sbBackdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
      if (sbBackdrop) {
        var sbDrawer = sbBackdrop.nextElementSibling;
        if (sbDrawer && sbDrawer.getAttribute && sbDrawer.getAttribute('aria-hidden') === 'true' &&
            sbBackdrop.style && sbBackdrop.style.pointerEvents === 'none' &&
            sbBackdrop.style.opacity !== '0') {
          sbBackdrop.style.opacity = '0';
        }
      }
    } catch (_) {}
  }

  function prepareDrawerPushInfo(info) {
    var wantsPush = isPortraitPushDrawer(info);
    var pushMain = wantsPush ? findPushMainTarget(info) : null;
    var usePush = Boolean(wantsPush && pushMain);
    info.isPush = usePush;
    info.shell = findShellElement(info);
    info.mainSheet = usePush ? pushMain : null;
    if (usePush && (!info.pushTargets || info.pushTargets.length === 0) && pushMain) {
      info.pushTargets = [pushMain];
    }
    return usePush;
  }

  function measureDrawerWidth(info, usePush, allowLayoutRead) {
    var vw = getViewportWidth();
    if (usePush) {
      if (vw > 0) return Math.max(240, vw);
      if (allowLayoutRead !== false && info && info.shell && typeof info.shell.getBoundingClientRect === 'function') {
        var rectW = info.shell.getBoundingClientRect().width || 0;
        if (rectW > 0) return Math.max(240, rectW);
      }
      return 360;
    }
    var kindKey = (info && info.kind) || 'sidebar';
    if (cachedDrawerWidths[kindKey] > 0) {
      return cachedDrawerWidths[kindKey];
    }
    var dw = 0;
    if (allowLayoutRead !== false && info && info.drawer && typeof info.drawer.getBoundingClientRect === 'function') {
      try {
        dw = info.drawer.getBoundingClientRect().width || 0;
      } catch (_) {}
      if (dw > 0) {
        cachedDrawerWidths[kindKey] = dw;
      }
    }
    if (kindKey === 'side-panel') {
      return Math.max(240, dw || (vw * 0.86) || 340);
    }
    return Math.max(220, dw || Math.min(320, (vw || 640) * 0.84));
  }

  function onDrawerTouchStart(ev) {
    if (!ev.touches || ev.touches.length !== 1) {
      if (drawerDrag) finishDrawerDrag(true);
      return;
    }
    var touch = ev.touches[0];
    var startX = touch.clientX;
    var startY = touch.clientY;
    var target = ev.target;
    var viewportW = getViewportWidth() || 360;

    var left = detectLeftDrawer(true);
    var right = (left && left.kind === 'settings') ? null : detectRightDrawer(true);

    // 1a. Open Settings sidebar -> leftward drag to close 1:1
    if (left && left.kind === 'settings' && left.isOpen) {
      if (isFastExcludedTarget(target, 'close-left', 'settings')) return;
      if (isDrawerClosingSettle(left.drawer)) return;
      flushOtherDrawerSettle(left.drawer);
      var useSettingsPush = prepareDrawerPushInfo(left);
      drawerDrag = {
        info: left,
        mode: 'close-left',
        isPush: useSettingsPush,
        mainSheet: left.mainSheet,
        startTarget: target,
        stopEl: left.drawer,
        allowedOverlayContainer: null,
        needsOverlayCheck: false,
        needsWidthMeasure: !useSettingsPush && !cachedDrawerWidths.settings,
        startX: startX,
        startY: startY,
        width: measureDrawerWidth(left, useSettingsPush, false),
        locked: false,
        progress: 0,
        hapticFired: false,
        preMountedOnLock: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // 1b. Open Right side panel -> rightward drag to close 1:1
    if (right && right.isOpen) {
      if (isFastExcludedTarget(target, 'close-right', 'side-panel')) return;
      if (isDrawerClosingSettle(right.drawer)) return;
      flushOtherDrawerSettle(right.drawer);
      var useRightPush = prepareDrawerPushInfo(right);
      drawerDrag = {
        info: right,
        mode: 'close-right',
        isPush: useRightPush,
        mainSheet: right.mainSheet,
        startTarget: target,
        stopEl: right.drawer,
        allowedOverlayContainer: null,
        needsOverlayCheck: false,
        needsWidthMeasure: !useRightPush && !cachedDrawerWidths['side-panel'],
        startX: startX,
        startY: startY,
        width: measureDrawerWidth(right, useRightPush, false),
        locked: false,
        progress: 0,
        hapticFired: false,
        preMountedOnLock: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // 1c. Open Conversations left sidebar -> leftward drag to close 1:1
    if (left && left.kind === 'sidebar' && left.isOpen) {
      if (isFastExcludedTarget(target, 'close-left', 'sidebar')) return;
      if (isDrawerClosingSettle(left.drawer)) return;
      flushOtherDrawerSettle(left.drawer);
      var useSidebarPush = prepareDrawerPushInfo(left);
      drawerDrag = {
        info: left,
        mode: 'close-left',
        isPush: useSidebarPush,
        mainSheet: left.mainSheet,
        startTarget: target,
        stopEl: left.drawer,
        allowedOverlayContainer: null,
        needsOverlayCheck: false,
        needsWidthMeasure: !useSidebarPush && !cachedDrawerWidths.sidebar,
        startX: startX,
        startY: startY,
        width: measureDrawerWidth(left, useSidebarPush, false),
        locked: false,
        progress: 0,
        hapticFired: false,
        preMountedOnLock: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // 1d. Closed Settings sidebar (portrait <= 520px interior rightward swipe)
    if (left && left.kind === 'settings' && !left.isOpen) {
      // Skip swipe detection & forced layout reads when tapping the Settings hamburger or close button directly.
      if (target && (
        (left.toggleBtn && (target === left.toggleBtn || (typeof left.toggleBtn.contains === 'function' && left.toggleBtn.contains(target)))) ||
        (left.modalCloseBtn && (target === left.modalCloseBtn || (typeof left.modalCloseBtn.contains === 'function' && left.modalCloseBtn.contains(target)))) ||
        safeClosest(asElement(target), '[data-testid="open-settings-menu-btn"], .agy-gem-settings-menu-btn, .agy-gem-settings-modal-close')
      )) {
        return;
      }
      var useClosedSettingsPush = prepareDrawerPushInfo(left);
      if (!useClosedSettingsPush || !left.toggleBtn) return;
      var maxSettingsX = Math.max(EDGE_OPEN_ZONE_PX, Math.round(viewportW * PORTRAIT_OPEN_MAX_X_RATIO));
      if (startX > maxSettingsX) return;
      if (isFastExcludedTarget(target, 'open-left', 'settings')) return;
      flushOtherDrawerSettle(null);
      drawerDrag = {
        info: left,
        mode: 'open-left',
        isPush: true,
        isInteriorOpen: startX > EDGE_OPEN_ZONE_PX,
        mainSheet: left.mainSheet,
        startTarget: target,
        stopEl: null,
        allowedOverlayContainer: left.modalContainer,
        needsOverlayCheck: true,
        needsWidthMeasure: false,
        startX: startX,
        startY: startY,
        width: measureDrawerWidth(left, true, false),
        locked: false,
        progress: 0,
        hapticFired: false,
        preMountedOnLock: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // 1e. Closed Conversations left sidebar AND/OR closed Right sidebar
    var canOpenLeft = false;
    var leftUsePush = false;
    var fastExcludedOpen = false;
    var fastExcludedChecked = false;
    if (left && left.kind === 'sidebar' && !left.isOpen) {
      leftUsePush = prepareDrawerPushInfo(left);
      var maxLeftStartX = leftUsePush
        ? Math.max(EDGE_OPEN_ZONE_PX, Math.round(viewportW * PORTRAIT_OPEN_MAX_X_RATIO))
        : EDGE_OPEN_ZONE_PX;
      if (startX <= maxLeftStartX) {
        fastExcludedOpen = isFastExcludedTarget(target, 'open-left', 'sidebar');
        fastExcludedChecked = true;
        if (!fastExcludedOpen) {
          canOpenLeft = true;
        }
      }
    }

    var canOpenRight = false;
    var rightUsePush = false;
    if (right && !right.isOpen && isPortraitPushDrawer(right)) {
      rightUsePush = prepareDrawerPushInfo(right);
      var minRightStartX = Math.round(viewportW * PORTRAIT_RIGHT_OPEN_MIN_X_RATIO);
      var maxRightStartX = viewportW - RIGHT_EDGE_BACK_EXCLUSION_PX;
      if (rightUsePush && startX >= minRightStartX && startX <= maxRightStartX) {
        if (!fastExcludedChecked) {
          fastExcludedOpen = isFastExcludedTarget(target, 'open-right', 'side-panel');
        }
        if (!fastExcludedOpen) {
          canOpenRight = true;
        }
      }
    }

    if (!canOpenLeft && !canOpenRight) return;

    if (canOpenLeft && canOpenRight) {
      var leftW = measureDrawerWidth(left, leftUsePush, false);
      var rightW = measureDrawerWidth(right, rightUsePush, false);
      drawerDrag = {
        info: left,
        mode: 'open-either',
        leftCandidate: {
          info: left,
          isPush: leftUsePush,
          isInteriorOpen: leftUsePush && startX > EDGE_OPEN_ZONE_PX,
          mainSheet: left.mainSheet,
          needsWidthMeasure: !leftUsePush && !cachedDrawerWidths.sidebar,
          width: leftW
        },
        rightCandidate: {
          info: right,
          isPush: rightUsePush,
          isInteriorOpen: true,
          mainSheet: right.mainSheet,
          needsWidthMeasure: !rightUsePush && !cachedDrawerWidths['side-panel'],
          width: rightW
        },
        isPush: leftUsePush,
        isInteriorOpen: true,
        mainSheet: left.mainSheet,
        startTarget: target,
        stopEl: null,
        allowedOverlayContainer: null,
        needsOverlayCheck: true,
        needsWidthMeasure: !leftUsePush && !cachedDrawerWidths.sidebar,
        startX: startX,
        startY: startY,
        width: leftW,
        locked: false,
        progress: 0,
        hapticFired: false,
        preMountedOnLock: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    if (canOpenLeft) {
      flushOtherDrawerSettle(left.drawer);
      drawerDrag = {
        info: left,
        mode: 'open-left',
        isPush: leftUsePush,
        isInteriorOpen: leftUsePush && startX > EDGE_OPEN_ZONE_PX,
        mainSheet: left.mainSheet,
        startTarget: target,
        stopEl: null,
        allowedOverlayContainer: null,
        needsOverlayCheck: true,
        needsWidthMeasure: !leftUsePush && !cachedDrawerWidths.sidebar,
        startX: startX,
        startY: startY,
        width: measureDrawerWidth(left, leftUsePush, false),
        locked: false,
        progress: 0,
        hapticFired: false,
        preMountedOnLock: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // canOpenRight only
    flushOtherDrawerSettle(right.drawer);
    drawerDrag = {
      info: right,
      mode: 'open-right',
      isPush: rightUsePush,
      isInteriorOpen: true,
      mainSheet: right.mainSheet,
      startTarget: target,
      stopEl: null,
      allowedOverlayContainer: null,
      needsOverlayCheck: true,
      needsWidthMeasure: !rightUsePush && !cachedDrawerWidths['side-panel'],
      startX: startX,
      startY: startY,
      width: measureDrawerWidth(right, rightUsePush, false),
      locked: false,
      progress: 0,
      hapticFired: false,
      preMountedOnLock: false,
      tracker: createVelocityTracker()
    };
    drawerDrag.tracker.push(0, nowMs());
  }

  function syncSettingsDrawerNodesDuringDrag(d, openProgress) {
    if (!d || !d.info || d.info.kind !== 'settings') return;
    if (!d.info.drawer || d.info.drawer.isConnected === false) {
      var latest = findSettingsPartsLocal();
      if (latest && latest.drawer) {
        d.info.drawer = latest.drawer;
        d.info.backdrop = latest.backdrop;
        if (latest.drawer.style) {
          d.info.origDrawerTransition = latest.drawer.style.transition === 'none' ? '' : (latest.drawer.style.transition || '');
          markDrawerSettled(latest.drawer, true);
          latest.drawer.style.transition = 'none';
          latest.drawer.style.animation = 'none';
          latest.drawer.style.visibility = 'visible';
          latest.drawer.style.opacity = '1';
          latest.drawer.style.pointerEvents = 'auto';
        }
        if (latest.backdrop && latest.backdrop.style) {
          d.info.origBackdropTransition = latest.backdrop.style.transition === 'none' ? '' : (latest.backdrop.style.transition || '');
          latest.backdrop.style.transition = 'none';
          latest.backdrop.style.background = 'transparent';
          latest.backdrop.style.opacity = '0';
        }
      }
    }
    if (d.info.drawer && d.info.drawer.style) {
      var px = computeDrawerParallaxPx('settings', openProgress, d.width);
      d.info.drawer.style.transform = 'translate3d(' + px.toFixed(1) + 'px, 0, 0)';
    }
  }

  function flushDrawerDragFrame(d) {
    if (!d) return;
    d.rafId = 0;
    var frame = d.pendingFrame;
    if (!frame) return;
    d.pendingFrame = null;
    if (frame.isPush) {
      applyPushTargetsTransform(frame.targets, frame.dragXpx);
      if (d.info.kind === 'settings') {
        syncSettingsDrawerNodesDuringDrag(d, frame.openProgress);
      } else if (d.info.drawer && d.info.drawer.style) {
        var parallaxPx = computeDrawerParallaxPx(d.info.kind, frame.openProgress, d.width);
        d.info.drawer.style.transform = 'translate3d(' + parallaxPx.toFixed(1) + 'px, 0, 0)';
      }
    } else {
      if (d.info.drawer && d.info.drawer.style) {
        d.info.drawer.style.transform = 'translate3d(' + frame.tx.toFixed(1) + 'px, 0, 0)';
      }
      if (d.info.backdrop && d.info.backdrop.style) {
        d.info.backdrop.style.opacity = frame.backdropOpacity.toFixed(3);
      }
    }
    d.hasPaintedFrame = true;
  }

  function scheduleDrawerDragFrame(d, frame) {
    d.pendingFrame = frame;
    if (!d.hasPaintedFrame) {
      flushDrawerDragFrame(d);
      return;
    }
    if (typeof global.requestAnimationFrame === 'function') {
      if (!d.rafId) {
        var dragRef = d;
        d.rafId = global.requestAnimationFrame(function () {
          if (drawerDrag !== dragRef) {
            dragRef.rafId = 0;
            return;
          }
          flushDrawerDragFrame(dragRef);
        });
      }
    } else {
      flushDrawerDragFrame(d);
    }
  }

  function onDrawerTouchMove(ev, isPassiveEvent) {
    if (!drawerDrag) return;
    if (!ev.touches || ev.touches.length !== 1) {
      finishDrawerDrag(true);
      return;
    }

    var touch = ev.touches[0];
    var dx = touch.clientX - drawerDrag.startX;
    var dy = touch.clientY - drawerDrag.startY;
    var absDx = Math.abs(dx);
    var absDy = Math.abs(dy);

    if (!drawerDrag.locked) {
      // Browser compositor already claimed this touch for native vertical scroll — yield immediately.
      if (ev.cancelable === false) {
        drawerDrag = null;
        return;
      }
      if ((dx * dx + dy * dy) < TOUCH_SLOP_SQ) return;

      if (drawerDrag.mode === 'open-either') {
        if (dx > 0 && absDx > absDy * INTERIOR_OPEN_AXIS_RATIO) {
          var lc = drawerDrag.leftCandidate;
          drawerDrag.mode = 'open-left';
          drawerDrag.info = lc.info;
          drawerDrag.isPush = lc.isPush;
          drawerDrag.isInteriorOpen = lc.isInteriorOpen;
          drawerDrag.mainSheet = lc.mainSheet;
          drawerDrag.needsWidthMeasure = lc.needsWidthMeasure;
          drawerDrag.width = lc.width;
          flushOtherDrawerSettle(lc.info.drawer);
        } else if (dx < 0 && absDx > absDy * INTERIOR_OPEN_AXIS_RATIO) {
          var rc = drawerDrag.rightCandidate;
          drawerDrag.mode = 'open-right';
          drawerDrag.info = rc.info;
          drawerDrag.isPush = rc.isPush;
          drawerDrag.isInteriorOpen = rc.isInteriorOpen;
          drawerDrag.mainSheet = rc.mainSheet;
          drawerDrag.needsWidthMeasure = rc.needsWidthMeasure;
          drawerDrag.width = rc.width;
          flushOtherDrawerSettle(rc.info.drawer);
        } else {
          drawerDrag = null;
          return;
        }
      }

      var wantsRight = drawerDrag.mode === 'open-left' || drawerDrag.mode === 'close-right';
      var rightDir = wantsRight ? (dx > 0) : (dx < 0);
      var requiredRatio = drawerDrag.isInteriorOpen ? INTERIOR_OPEN_AXIS_RATIO : AXIS_RATIO;

      if (rightDir && absDx > absDy * requiredRatio) {
        // Deferred layout/overlay checks run ONCE here on confirmed horizontal swipe (zero touchstart cost on taps/scrolls)
        if (drawerDrag.needsOverlayCheck) {
          var allowedDrawer = drawerDrag.info.kind === 'settings' ? null : drawerDrag.info.drawer;
          if (hasOpenBlockingOverlay(allowedDrawer, drawerDrag.allowedOverlayContainer)) {
            drawerDrag = null;
            return;
          }
          if (drawerDrag.info.kind === 'side-panel' && !drawerDrag.info.isOpen &&
              (!drawerDrag.info.toggleBtn || !isElementVisibleOpen(drawerDrag.info.toggleBtn))) {
            drawerDrag = null;
            return;
          }
        }
        if (isMediaZoomActiveOrTargeted(asElement(drawerDrag.startTarget)) ||
            isHorizontallyScrollableAncestor(drawerDrag.startTarget, drawerDrag.stopEl)) {
          drawerDrag = null;
          return;
        }
        if (!drawerDrag.isPush && drawerDrag.needsWidthMeasure) {
          drawerDrag.width = measureDrawerWidth(drawerDrag.info, false, true);
          drawerDrag.needsWidthMeasure = false;
        }
        if (drawerDrag.info.drawer) {
          cancelSameDrawerSettle(drawerDrag.info.drawer);
        }
        drawerDrag.locked = true;
        // Upgrade passive probe to active non-passive listener now that horizontal drag is locked
        armTouchMove(true);
        drawerDrag.rafId = 0;
        drawerDrag.pendingFrame = null;
        drawerDrag.hasPaintedFrame = false;
        drawerDrag.targets = drawerDrag.isPush ? getPushTargets(drawerDrag.info) : [];
        // Re-zero origin at lock point for buttery 1:1 tracking without jump
        drawerDrag.startX = touch.clientX;
        dx = 0;
        drawerDrag.tracker.reset();
        drawerDrag.tracker.push(0, nowMs());
        setSchedulerMotion(true, 'drawer-drag', 2000);

        var dStyle = drawerDrag.info.drawer && drawerDrag.info.drawer.style ? drawerDrag.info.drawer.style : null;
        var bStyle = drawerDrag.info.backdrop && drawerDrag.info.backdrop.style ? drawerDrag.info.backdrop.style : null;
        if (dStyle) {
          if (typeof drawerDrag.info.origDrawerTransition !== 'string') {
            drawerDrag.info.origDrawerTransition = dStyle.transition === 'none' ? '' : (dStyle.transition || '');
          }
          dStyle.transition = 'none';
        }
        if (bStyle) {
          if (typeof drawerDrag.info.origBackdropTransition !== 'string') {
            drawerDrag.info.origBackdropTransition = bStyle.transition === 'none' ? '' : (bStyle.transition || '');
          }
          bStyle.transition = 'none';
        }

        if (drawerDrag.isPush && drawerDrag.targets.length > 0) {
          var targets = drawerDrag.targets;
          var wasDrawerAlreadyOpen = isDrawerActuallyOpen(drawerDrag.info);
          var initOpenProgress = (drawerDrag.mode === 'close-left' || drawerDrag.mode === 'close-right') ? 1 : 0;
          if (dStyle) {
            dStyle.visibility = 'visible';
            dStyle.pointerEvents = 'auto';
            dStyle.animation = 'none';
            dStyle.opacity = '1';
            var initParallax = computeDrawerParallaxPx(drawerDrag.info.kind, initOpenProgress, drawerDrag.width);
            dStyle.transform = 'translate3d(' + initParallax.toFixed(1) + 'px, 0, 0)';
          }
          setPushDrawerClasses(drawerDrag.info, true);
          preparePushTargetsForDrag(targets);
          if (drawerDrag.info.drawer) {
            markDrawerSettled(drawerDrag.info.drawer, true);
          }
          if (bStyle) {
            bStyle.background = 'transparent';
            bStyle.opacity = '0';
            if (drawerDrag.mode === 'open-left' || drawerDrag.mode === 'open-right') {
              bStyle.pointerEvents = 'auto';
            }
          }
          // Pre-mount real live Settings sidebar or Right sidebar launcher on drag lock
          if (drawerDrag.info.kind === 'settings' && drawerDrag.mode === 'open-left' &&
              drawerDrag.info.toggleBtn && typeof drawerDrag.info.toggleBtn.click === 'function') {
            drawerDrag.preMountedOnLock = true;
            try { drawerDrag.info.toggleBtn.click(); } catch (_) {}
            syncSettingsDrawerNodesDuringDrag(drawerDrag, drawerDrag.progress);
            var lockedDragRefS = drawerDrag;
            if (typeof global.requestAnimationFrame === 'function') {
              global.requestAnimationFrame(function () {
                if (drawerDrag === lockedDragRefS && lockedDragRefS.locked) {
                  syncSettingsDrawerNodesDuringDrag(lockedDragRefS, lockedDragRefS.progress);
                }
              });
            }
          } else if (drawerDrag.info.kind === 'side-panel' && drawerDrag.mode === 'open-right' &&
              drawerDrag.info.toggleBtn && typeof drawerDrag.info.toggleBtn.click === 'function' &&
              !wasDrawerAlreadyOpen) {
            drawerDrag.preMountedOnLock = true;
            try { drawerDrag.info.toggleBtn.click(); } catch (_) {}
            var syncRightLockFrame = function (dragRef) {
              if (!dragRef || !dragRef.info || !dragRef.info.drawer || !dragRef.info.drawer.style) return;
              var p = dragRef.progress;
              var rPx = computeDrawerParallaxPx('side-panel', p, dragRef.width);
              markDrawerSettled(dragRef.info.drawer, true);
              dragRef.info.drawer.style.transition = 'none';
              dragRef.info.drawer.style.visibility = 'visible';
              dragRef.info.drawer.style.opacity = '1';
              dragRef.info.drawer.style.transform = 'translate3d(' + rPx.toFixed(1) + 'px, 0, 0)';
              if (dragRef.info.backdrop && dragRef.info.backdrop.style) {
                dragRef.info.backdrop.style.opacity = '0';
              }
            };
            syncRightLockFrame(drawerDrag);
            var lockedDragRefR = drawerDrag;
            if (typeof global.requestAnimationFrame === 'function') {
              global.requestAnimationFrame(function () {
                if (drawerDrag === lockedDragRefR && lockedDragRefR.locked) {
                  syncRightLockFrame(lockedDragRefR);
                }
              });
            }
          }
        } else {
          if (drawerDrag.info.kind === 'sidebar' || drawerDrag.info.kind === 'side-panel') {
            setPushDrawerClasses(drawerDrag.info, true);
          }
          if (drawerDrag.info.drawer) {
            markDrawerSettled(drawerDrag.info.drawer, true);
          }
          if (dStyle) {
            dStyle.visibility = 'visible';
            if (drawerDrag.mode === 'open-left' || drawerDrag.mode === 'open-right') {
              dStyle.pointerEvents = 'auto';
            }
          }
          if (bStyle) {
            if (drawerDrag.mode === 'open-left' || drawerDrag.mode === 'open-right') {
              bStyle.pointerEvents = 'auto';
            }
          }
        }
        try {
          if (doc.documentElement && doc.documentElement.classList) {
            doc.documentElement.classList.add('agy-drawer-dragging');
          }
        } catch (_) {}
      } else {
        // Vertical scroll or opposite direction -> yield immediately
        drawerDrag = null;
        return;
      }
    }

    if (!isPassiveEvent && ev.cancelable) ev.preventDefault();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();

    var width = drawerDrag.width;
    var progress = 0;
    var targetsNow = drawerDrag.targets || getPushTargets(drawerDrag.info);

    if (drawerDrag.isPush && targetsNow.length > 0) {
      var openProgress = 0;
      var dragXpx = 0;
      if (drawerDrag.mode === 'open-left') {
        var clampedPushOpen = Math.max(0, Math.min(width, dx));
        progress = clampedPushOpen / width;
        openProgress = progress;
        dragXpx = clampedPushOpen;
        drawerDrag.tracker.push(clampedPushOpen, nowMs());
      } else if (drawerDrag.mode === 'close-left') {
        var clampedPushClose = Math.max(0, Math.min(width, -dx));
        progress = clampedPushClose / width;
        openProgress = 1 - progress;
        dragXpx = openProgress * width;
        drawerDrag.tracker.push(clampedPushClose, nowMs());
      } else if (drawerDrag.mode === 'open-right') {
        var clampedRightOpen = Math.max(0, Math.min(width, -dx));
        progress = clampedRightOpen / width;
        openProgress = progress;
        dragXpx = -clampedRightOpen;
        drawerDrag.tracker.push(clampedRightOpen, nowMs());
      } else if (drawerDrag.mode === 'close-right') {
        var clampedRightClose = Math.max(0, Math.min(width, dx));
        progress = clampedRightClose / width;
        openProgress = 1 - progress;
        dragXpx = -(openProgress * width);
        drawerDrag.tracker.push(clampedRightClose, nowMs());
      }
      drawerDrag.progress = progress;
      scheduleDrawerDragFrame(drawerDrag, {
        isPush: true,
        targets: targetsNow,
        dragXpx: dragXpx,
        openProgress: openProgress
      });
    } else {
      var tx = 0;
      var backdropOpacity = 0;
      if (drawerDrag.mode === 'open-left') {
        var clampedOpen = Math.max(0, Math.min(width, dx));
        progress = clampedOpen / width;
        tx = -width + clampedOpen;
        backdropOpacity = progress;
        drawerDrag.tracker.push(clampedOpen, nowMs());
      } else if (drawerDrag.mode === 'close-left') {
        var clampedClose = Math.max(0, Math.min(width, -dx));
        progress = clampedClose / width;
        tx = -clampedClose;
        backdropOpacity = 1 - progress;
        drawerDrag.tracker.push(clampedClose, nowMs());
      } else if (drawerDrag.mode === 'close-right') {
        var clampedRight = Math.max(0, Math.min(width, dx));
        progress = clampedRight / width;
        tx = clampedRight;
        backdropOpacity = 1 - progress;
        drawerDrag.tracker.push(clampedRight, nowMs());
      }

      drawerDrag.progress = progress;
      scheduleDrawerDragFrame(drawerDrag, {
        isPush: false,
        tx: tx,
        backdropOpacity: backdropOpacity
      });
    }

    if (!drawerDrag.hapticFired && progress >= DRAWER_COMMIT_PROGRESS) {
      drawerDrag.hapticFired = true;
      fireTouchHaptic('clock_tick');
    }
  }

  function finishDrawerDrag(isCancel) {
    if (!drawerDrag) return;
    var d = drawerDrag;
    drawerDrag = null;
    cancelDrawerDragRaf(d);
    clearDrawerDragClasses();

    if (!d.locked) return;

    // Always flush the latest pending frame so release never snaps back 1 frame;
    // only force a layout reflow in the rare 1-frame flick case where rAF never painted once.
    if (d.pendingFrame) {
      var needsDrawerReflow = !d.hasPaintedFrame;
      flushDrawerDragFrame(d);
      if (needsDrawerReflow) {
        try {
          var reflowEl = (d.targets && d.targets[0]) || d.info.drawer;
          if (reflowEl) void reflowEl.offsetWidth;
        } catch (_) {}
      }
    }

    if (d.info.kind === 'settings' && (!d.info.drawer || d.info.drawer.isConnected === false)) {
      var latestSp = findSettingsPartsLocal();
      if (latestSp) {
        if (latestSp.drawer) d.info.drawer = latestSp.drawer;
        if (latestSp.backdrop) d.info.backdrop = latestSp.backdrop;
      }
    }

    var vel = d.tracker.velocity(nowMs()); // positive = in gesture commit direction
    var canceledByReverseFling = vel <= -DRAWER_COMMIT_VELOCITY;
    var shouldCommit = !isCancel && !canceledByReverseFling && (d.progress > DRAWER_COMMIT_PROGRESS || vel >= DRAWER_COMMIT_VELOCITY);
    if (shouldCommit && !d.hapticFired) {
      d.hapticFired = true;
      fireTouchHaptic('clock_tick');
    }
    var width = d.width;
    var remainingPx = shouldCommit ? (width * (1 - d.progress)) : (width * d.progress);
    var dur = remainingPx < 1 ? 0 : computeSettleDurationMs(remainingPx, vel);
    var isOpeningFinal = (d.mode === 'open-left' || d.mode === 'open-right') ? shouldCommit : !shouldCommit;
    var settleEase = isOpeningFinal ? ENTER_EASE : EMPHASIZED_EASE;

    var drawerEl = d.info.drawer;
    var backdropEl = d.info.backdrop;
    var targets = d.isPush ? (d.targets || getPushTargets(d.info)) : [];
    var hasPushTargets = targets.length > 0;
    var primaryAnimEl = hasPushTargets ? targets[0] : drawerEl;
    setSchedulerMotion(true, 'drawer-drag', dur + 120);

    if (hasPushTargets) {
      applyPushTargetsTransition(targets, dur > 0 ? ('transform ' + dur + 'ms ' + settleEase) : 'none');
      if (drawerEl && drawerEl.style) {
        drawerEl.style.transition = dur > 0 ? ('transform ' + dur + 'ms ' + settleEase) : 'none';
      }
      if (backdropEl && backdropEl.style) {
        backdropEl.style.transition = 'none';
      }
    } else {
      if (drawerEl && drawerEl.style) {
        drawerEl.style.transition = dur > 0 ? ('transform ' + dur + 'ms ' + settleEase) : 'none';
      }
      if (backdropEl && backdropEl.style) {
        backdropEl.style.transition = dur > 0 ? ('opacity ' + dur + 'ms ' + settleEase) : 'none';
      }
    }

    function armSettleComplete(callback) {
      clearDrawerTimers();
      if (dur <= 0) {
        callback();
        return;
      }
      if (primaryAnimEl && typeof primaryAnimEl.addEventListener === 'function') {
        var onEnd = function (ev) {
          if (ev && ev.target !== primaryAnimEl) return;
          if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
          callback();
        };
        primaryAnimEl.addEventListener('transitionend', onEnd);
        drawerSettleEndCleanup = function () {
          try { primaryAnimEl.removeEventListener('transitionend', onEnd); } catch (_) {}
        };
      }
      drawerSettleTimer = setTimeout(callback, dur + 48);
    }

    function clickSettingsCloseBackdrop() {
      suppressSettingsCloseGhost(480);
      var latest = findSettingsPartsLocal();
      var bd = (latest && latest.backdrop) || backdropEl;
      if (bd && bd.isConnected !== false && typeof bd.click === 'function') {
        bd.click();
        return;
      }
      var dr = (latest && latest.drawer) || drawerEl;
      var closeBtn = dr && dr.querySelector ? dr.querySelector('button') : null;
      if (closeBtn && typeof closeBtn.click === 'function') {
        closeBtn.click();
      }
    }

    function clickRightCloseBackdrop() {
      var latest = findRightPartsLocal();
      var bd = (latest && latest.backdrop) || backdropEl;
      if (bd && bd.isConnected !== false && typeof bd.click === 'function') {
        bd.click();
        return;
      }
      if (isDrawerActuallyOpen(d.info) && d.info.toggleBtn && typeof d.info.toggleBtn.click === 'function') {
        d.info.toggleBtn.click();
      }
    }

    function scheduleDrawerCommit(triggerAction, keepOpenAfter) {
      var done = false;
      function runAction() {
        if (done) return;
        done = true;
        clearDrawerTimers();
        try {
          if (drawerEl && drawerEl.style) drawerEl.style.transition = 'none';
          if (backdropEl && backdropEl.style) backdropEl.style.transition = 'none';
          if (hasPushTargets) applyPushTargetsTransition(targets, 'none');
          triggerAction();
        } catch (_) {}
        drawerRestoreTimer = setTimeout(function () {
          drawerRestoreTimer = 0;
          pendingDrawerSettle = null;
          restoreDrawerInlineStyles(d.info, keepOpenAfter);
        }, 16);
      }
      pendingDrawerSettle = {
        drawerEl: drawerEl,
        isClosing: !keepOpenAfter,
        flush: function () {
          if (!done) {
            done = true;
            try { triggerAction(); } catch (_) {}
          }
          restoreDrawerInlineStyles(d.info, keepOpenAfter);
        }
      };
      armSettleComplete(runAction);
    }

    function scheduleDrawerRevert(keepOpenAfter, revertAction) {
      var done = false;
      function runRevert() {
        if (done) return;
        done = true;
        clearDrawerTimers();
        if (typeof revertAction === 'function') {
          try {
            if (drawerEl && drawerEl.style) drawerEl.style.transition = 'none';
            if (backdropEl && backdropEl.style) backdropEl.style.transition = 'none';
            if (hasPushTargets) applyPushTargetsTransition(targets, 'none');
            revertAction();
          } catch (_) {}
          drawerRestoreTimer = setTimeout(function () {
            drawerRestoreTimer = 0;
            pendingDrawerSettle = null;
            restoreDrawerInlineStyles(d.info, keepOpenAfter);
          }, 16);
          return;
        }
        pendingDrawerSettle = null;
        restoreDrawerInlineStyles(d.info, keepOpenAfter);
      }
      pendingDrawerSettle = {
        drawerEl: drawerEl,
        isClosing: false,
        flush: function () {
          if (!done) {
            done = true;
            if (typeof revertAction === 'function') {
              try { revertAction(); } catch (_) {}
            }
          }
          restoreDrawerInlineStyles(d.info, keepOpenAfter);
        }
      };
      armSettleComplete(runRevert);
    }

    var closedParallaxLeftPx = computeDrawerParallaxPx('sidebar', 0, width).toFixed(1) + 'px';
    var closedParallaxRightPx = computeDrawerParallaxPx('side-panel', 0, width).toFixed(1) + 'px';

    if (d.mode === 'open-left') {
      if (shouldCommit) {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, width);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(0px, 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(0px, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '1';
        }
        scheduleDrawerCommit(function () {
          if (d.info.kind === 'settings') {
            if (!isDrawerActuallyOpen(d.info) && d.info.toggleBtn && typeof d.info.toggleBtn.click === 'function') {
              d.info.toggleBtn.click();
            }
            return;
          }
          var stillClosed = drawerEl && drawerEl.getAttribute('aria-hidden') === 'true';
          var btn = (d.info.toggleBtn && d.info.toggleBtn.isConnected !== false)
            ? d.info.toggleBtn
            : findMainSidebarToggleButton();
          if (stillClosed && btn && typeof btn.click === 'function') {
            btn.click();
          }
        }, true);
      } else {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, 0);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(' + closedParallaxLeftPx + ', 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(-100%, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        }
        scheduleDrawerRevert(false, d.info.kind === 'settings' && d.preMountedOnLock ? clickSettingsCloseBackdrop : null);
      }
      return;
    }

    if (d.mode === 'close-left') {
      if (shouldCommit) {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, 0);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(' + closedParallaxLeftPx + ', 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(-100%, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        }
        scheduleDrawerCommit(function () {
          if (d.info.kind === 'settings') {
            clickSettingsCloseBackdrop();
            return;
          }
          if (backdropEl && backdropEl.isConnected !== false && typeof backdropEl.click === 'function') {
            backdropEl.click();
          }
        }, false);
      } else {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, width);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(0px, 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(0px, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '1';
        }
        scheduleDrawerRevert(true);
      }
      return;
    }

    if (d.mode === 'open-right') {
      if (shouldCommit) {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, -width);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(0px, 0, 0)';
            drawerEl.style.opacity = '1';
            drawerEl.style.visibility = 'visible';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(0px, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '1';
        }
        scheduleDrawerCommit(function () {
          if (!isDrawerActuallyOpen(d.info) && d.info.toggleBtn && typeof d.info.toggleBtn.click === 'function') {
            d.info.toggleBtn.click();
          }
        }, true);
      } else {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, 0);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(' + closedParallaxRightPx + ', 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(100%, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        }
        scheduleDrawerRevert(false, d.preMountedOnLock ? clickRightCloseBackdrop : null);
      }
      return;
    }

    if (d.mode === 'close-right') {
      if (shouldCommit) {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, 0);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(' + closedParallaxRightPx + ', 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(100%, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        }
        scheduleDrawerCommit(clickRightCloseBackdrop, false);
      } else {
        if (hasPushTargets) {
          applyPushTargetsTransform(targets, -width);
          if (drawerEl && drawerEl.style) {
            drawerEl.style.transform = 'translate3d(0px, 0, 0)';
            drawerEl.style.opacity = '1';
          }
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '0';
        } else {
          if (drawerEl && drawerEl.style) drawerEl.style.transform = 'translate3d(0px, 0, 0)';
          if (backdropEl && backdropEl.style) backdropEl.style.opacity = '1';
        }
        scheduleDrawerRevert(true);
      }
    }
  }

  // =========================================================================
  // 2. 1:1 Finger-Tracking Sheet / Modal Drag-to-Dismiss (Delegated Generic)
  // =========================================================================
  var GENERIC_SHEET_SELECTOR = [
    '.agy-modal',
    '[data-bottom-sheet-popup]',
    '[role="dialog"]',
    '[data-popover-popup]'
  ].join(', ');

  var sheetDrag = null;

  function isExcludedSheetCandidate(sheet, skipLayoutCheck) {
    if (!sheet || sheet.nodeType !== 1) return true;
    // Upstream .agy-sheet is the primary workspace container (not a dismissible modal sheet).
    if (sheet.classList && (
      sheet.classList.contains('agy-sheet') ||
      sheet.classList.contains('agy-shell') ||
      sheet.classList.contains('agy-home')
    )) return true;
    try {
      if (sheet.querySelector && sheet.querySelector('.agy-home, .agy-shell')) return true;
    } catch (_) {}
    // Already handled by __agAttachSwipeDismiss
    if (sheet.getAttribute && sheet.getAttribute('data-agy-swipe-managed') === '1') return true;
    // Left mobile sidebar drawer & right side panel popover
    var prev = sheet.previousElementSibling;
    var prevTid = prev && prev.getAttribute ? prev.getAttribute('data-testid') : '';
    if (prevTid === 'sidebar-popover-backdrop' || prevTid === 'side-panel-popover-backdrop') return true;
    // Settings mobile drawer & Right sidebar push-drawer
    var tid = sheet.getAttribute ? (sheet.getAttribute('data-testid') || '') : '';
    if (tid === 'settings-menu-drawer' || tid === 'media-modal' || tid === 'agy-media-zoom-lightbox') return true;
    if (sheet.classList && (
      sheet.classList.contains('agy-mz-overlay') ||
      sheet.classList.contains('agy-tel-modal-backdrop') ||
      sheet.classList.contains('agy-gem-settings-drawer') ||
      sheet.classList.contains('agy-gem-right-drawer')
    )) return true;
    if (sheet.getAttribute && sheet.getAttribute('aria-hidden') === 'true') return true;
    if (sheet.hasAttribute && sheet.hasAttribute('data-closed')) return true;
    // Skip tiny inline desktop popovers that aren't bottom sheets unless positioned in lower half
    if (!skipLayoutCheck && sheet.hasAttribute && sheet.hasAttribute('data-popover-popup') && !sheet.hasAttribute('data-bottom-sheet-popup')) {
      try {
        var r = getCachedSheetRect(sheet);
        var vh = getViewportHeight() || 640;
        if (!r || r.height < 120 || r.bottom < vh * 0.65) return true;
      } catch (_) {
        return true;
      }
    }
    return false;
  }

  function findSheetBackdrop(sheet) {
    if (!sheet) return null;
    var prev = sheet.previousElementSibling;
    if (prev && prev.nodeType === 1) {
      var prevCls = typeof prev.className === 'string' ? prev.className : '';
      if (prev.hasAttribute('data-backdrop') ||
          prevCls.indexOf('backdrop') !== -1 ||
          prevCls.indexOf('bg-black') !== -1 ||
          prevCls.indexOf('inset-0') !== -1) {
        return prev;
      }
    }
    var parent = sheet.parentElement;
    if (parent && parent !== doc.body && parent !== doc.documentElement) {
      var pCls = typeof parent.className === 'string' ? parent.className : '';
      if (pCls.indexOf('backdrop') !== -1 || pCls.indexOf('inset-0') !== -1) {
        return parent;
      }
    }
    return null;
  }

  function hasScrolledVerticalAncestor(target, sheet) {
    var cur = asElement(target);
    while (cur && cur !== sheet) {
      if (cur.scrollTop > 1 && cur.scrollHeight > cur.clientHeight + 1) {
        return true;
      }
      cur = cur.parentElement;
    }
    if (sheet && sheet.scrollTop > 1 && sheet.scrollHeight > sheet.clientHeight + 1) {
      return true;
    }
    return false;
  }

  function isInteractiveSheetControl(target, sheet) {
    var el = asElement(target);
    if (!el || el === sheet) return false;
    var match = safeClosest(el, 'button, input, select, textarea, a, label, [role="button"], [role="slider"], [contenteditable="true"], [data-agy-no-swipe-dismiss], pre, code, .xterm');
    return Boolean(match && match !== sheet);
  }

  function dismissGenericSheet(sheet, backdrop) {
    // 1. Try explicit close button inside dialog
    try {
      var closeBtn = sheet.querySelector(
        'button[aria-label="Close"], button[aria-label="Close (Esc)"], button[aria-label="Dismiss"], [data-testid*="close"]'
      );
      if (closeBtn && typeof closeBtn.click === 'function') {
        closeBtn.click();
        return;
      }
    } catch (_) {}

    // 2. Try clicking its dedicated backdrop (only if backdrop is not an ancestor wrapper containing sheet)
    try {
      if (backdrop && !backdrop.contains(sheet) && typeof backdrop.click === 'function') {
        backdrop.click();
        return;
      }
    } catch (_) {}

    // 3. Dispatch standard Escape keydown (handled cleanly by Radix / Base UI / workbench dialogs)
    try {
      var esc = new KeyboardEvent('keydown', {
        key: 'Escape',
        code: 'Escape',
        keyCode: 27,
        which: 27,
        bubbles: true,
        cancelable: true
      });
      sheet.dispatchEvent(esc);
      doc.dispatchEvent(esc);
    } catch (_) {}
  }

  function onSheetTouchStart(ev) {
    if (drawerDrag) return;
    if (global.__AG_DESKTOP_PLATFORM__ === 'windows' ||
        (doc.documentElement && doc.documentElement.getAttribute('data-agy-desktop-platform') === 'windows')) {
      return;
    }
    if (!ev.touches || ev.touches.length !== 1) {
      if (sheetDrag) finishSheetDrag(true);
      return;
    }
    if (hasActiveSelection()) return;

    var target = asElement(ev.target);
    if (!target) return;
    var sheet = safeClosest(target, GENERIC_SHEET_SELECTOR);
    if (!sheet || isExcludedSheetCandidate(sheet, true)) return;

    var onExplicitHandle = Boolean(
      safeClosest(target, '.agy-sheet-handle, [data-agy-drag-handle], [data-testid="bottom-sheet-grabber"]')
    );
    // Reject interactive controls BEFORE any layout/scroll reads so tapping buttons inside dialogs has zero reflow.
    if (!onExplicitHandle && isInteractiveSheetControl(target, sheet)) return;

    var touch = ev.touches[0];
    var isPopoverCheck = Boolean(
      sheet.hasAttribute && sheet.hasAttribute('data-popover-popup') && !sheet.hasAttribute('data-bottom-sheet-popup')
    );
    var cachedRect = peekCachedSheetRect(sheet);
    var onHandleOrHeader = onExplicitHandle;
    var needsRectCheck = !cachedRect;

    if (cachedRect) {
      if (isPopoverCheck) {
        var vh = getViewportHeight() || 640;
        if (cachedRect.height < 120 || cachedRect.bottom < vh * 0.65) return;
      }
      if (!onHandleOrHeader) {
        var relY = touch.clientY - cachedRect.top;
        if (relY >= 0 && relY <= 44) {
          onHandleOrHeader = true;
        }
      }
    }

    if (!onHandleOrHeader && !needsRectCheck && hasScrolledVerticalAncestor(target, sheet)) return;

    sheetDrag = {
      sheet: sheet,
      backdrop: findSheetBackdrop(sheet),
      startTarget: target,
      startX: touch.clientX,
      startY: touch.clientY,
      height: Math.max(200, (cachedRect && cachedRect.height) || 400),
      fromHeader: onHandleOrHeader,
      needsRectCheck: needsRectCheck,
      isPopoverCheck: isPopoverCheck,
      locked: false,
      currentDy: 0,
      hapticFired: false,
      rafId: 0,
      pendingDy: null,
      pendingBackdropOpacity: null,
      hasPaintedFrame: false,
      origTransition: sheet.style.transition || '',
      origTransform: sheet.style.transform || '',
      origBackdropOpacity: '',
      origBackdropTransition: '',
      tracker: createVelocityTracker()
    };
    if (sheetDrag.backdrop && sheetDrag.backdrop.style) {
      sheetDrag.origBackdropOpacity = sheetDrag.backdrop.style.opacity || '';
      sheetDrag.origBackdropTransition = sheetDrag.backdrop.style.transition || '';
    }
    sheetDrag.tracker.push(touch.clientY, nowMs());
  }

  function flushSheetDragFrame(s) {
    if (!s) return;
    s.rafId = 0;
    if (s.pendingDy === null) return;
    var dyVal = s.pendingDy;
    var bOp = s.pendingBackdropOpacity;
    s.pendingDy = null;
    s.pendingBackdropOpacity = null;
    s.sheet.style.transform = 'translate3d(0, ' + dyVal.toFixed(1) + 'px, 0)';
    if (bOp !== null && s.backdrop && !s.backdrop.contains(s.sheet)) {
      s.backdrop.style.opacity = bOp.toFixed(3);
    }
    s.hasPaintedFrame = true;
  }

  function scheduleSheetDragFrame(s, dyVal, bOp) {
    s.pendingDy = dyVal;
    s.pendingBackdropOpacity = bOp;
    if (!s.hasPaintedFrame) {
      flushSheetDragFrame(s);
      return;
    }
    if (typeof global.requestAnimationFrame === 'function') {
      if (!s.rafId) {
        var sRef = s;
        s.rafId = global.requestAnimationFrame(function () {
          if (sheetDrag !== sRef) {
            sRef.rafId = 0;
            return;
          }
          flushSheetDragFrame(sRef);
        });
      }
    } else {
      flushSheetDragFrame(s);
    }
  }

  function onSheetTouchMove(ev, isPassiveEvent) {
    if (!sheetDrag) return;
    if (!ev.touches || ev.touches.length !== 1) {
      finishSheetDrag(true);
      return;
    }

    var touch = ev.touches[0];
    var dx = touch.clientX - sheetDrag.startX;
    var dy = touch.clientY - sheetDrag.startY;

    if (!sheetDrag.locked) {
      if (ev.cancelable === false) {
        sheetDrag = null;
        return;
      }
      if (hasActiveSelection()) {
        sheetDrag = null;
        return;
      }
      if ((dx * dx + dy * dy) < TOUCH_SLOP_SQ) return;

      if (sheetDrag.needsRectCheck) {
        var rect = getCachedSheetRect(sheetDrag.sheet);
        sheetDrag.needsRectCheck = false;
        if (sheetDrag.isPopoverCheck) {
          var vh = getViewportHeight() || 640;
          if (!rect || rect.height < 120 || rect.bottom < vh * 0.65) {
            sheetDrag = null;
            return;
          }
        }
        if (rect && rect.height > 0) {
          sheetDrag.height = Math.max(200, rect.height);
        }
        if (!sheetDrag.fromHeader && rect) {
          var relY = sheetDrag.startY - rect.top;
          if (relY >= 0 && relY <= 44 && !isInteractiveSheetControl(sheetDrag.startTarget, sheetDrag.sheet)) {
            sheetDrag.fromHeader = true;
          }
        }
      }

      if (!sheetDrag.fromHeader && hasScrolledVerticalAncestor(ev.target, sheetDrag.sheet)) {
        sheetDrag = null;
        return;
      }

      var validDown = dy > 0 && Math.abs(dy) > Math.abs(dx) * AXIS_RATIO;
      var validUpFromHeader = sheetDrag.fromHeader && dy < 0 && Math.abs(dy) > Math.abs(dx) * AXIS_RATIO;

      if (validDown || validUpFromHeader) {
        sheetDrag.locked = true;
        armTouchMove(true);
        sheetDrag.startY = touch.clientY;
        dy = 0;
        sheetDrag.tracker.reset();
        sheetDrag.tracker.push(touch.clientY, nowMs());
        setSchedulerMotion(true, 'generic-sheet-drag', 2000);
        try { sheetDrag.sheet.setAttribute('data-agy-sheet-dragging', '1'); } catch (_) {}
        sheetDrag.sheet.style.transition = 'none';
        if (sheetDrag.backdrop && !sheetDrag.backdrop.contains(sheetDrag.sheet)) {
          sheetDrag.backdrop.style.transition = 'none';
        }
        try {
          if (doc.documentElement && doc.documentElement.classList) {
            doc.documentElement.classList.add('agy-sheet-dragging');
          }
        } catch (_) {}
      } else {
        sheetDrag = null;
        return;
      }
    }

    if (!isPassiveEvent && ev.cancelable) ev.preventDefault();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
    sheetDrag.tracker.push(touch.clientY, nowMs());

    var effectiveDy = dy < 0 ? rubberBandUp(dy) : dy;
    sheetDrag.currentDy = effectiveDy;

    var progress = Math.min(1, Math.max(0, effectiveDy) / sheetDrag.height);
    var bOp = (sheetDrag.backdrop && !sheetDrag.backdrop.contains(sheetDrag.sheet)) ? (1 - progress * 0.75) : null;
    scheduleSheetDragFrame(sheetDrag, effectiveDy, bOp);

    var threshold = Math.min(SHEET_COMMIT_PX, sheetDrag.height * SHEET_COMMIT_RATIO);
    if (!sheetDrag.hapticFired && effectiveDy >= threshold) {
      sheetDrag.hapticFired = true;
      fireTouchHaptic('clock_tick');
    }
  }

  function finishSheetDrag(isCancel) {
    if (!sheetDrag) return;
    var s = sheetDrag;
    sheetDrag = null;
    if (s.rafId && typeof global.cancelAnimationFrame === 'function') {
      try { global.cancelAnimationFrame(s.rafId); } catch (_) {}
      s.rafId = 0;
    }
    try {
      if (doc.documentElement && doc.documentElement.classList) {
        doc.documentElement.classList.remove('agy-sheet-dragging');
      }
    } catch (_) {}

    if (!s.locked) return;

    if (s.pendingDy !== null) {
      var needsSheetReflow = !s.hasPaintedFrame;
      flushSheetDragFrame(s);
      if (needsSheetReflow) {
        try { void s.sheet.offsetWidth; } catch (_) {}
      }
    }

    var velY = s.tracker.velocity(nowMs());
    var canceledByUpFling = velY <= -SHEET_COMMIT_VELOCITY;
    var shouldDismiss = !isCancel && !canceledByUpFling && (
      s.currentDy > SHEET_COMMIT_PX ||
      s.currentDy > s.height * SHEET_COMMIT_RATIO ||
      (velY > SHEET_COMMIT_VELOCITY && s.currentDy > 20)
    );

    function armSheetSettle(durMs, onDone) {
      var finished = false;
      var timer = 0;
      var onEnd = function (ev) {
        if (ev && ev.target !== s.sheet) return;
        if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
        finish();
      };
      function finish() {
        if (finished) return;
        finished = true;
        if (timer) { clearTimeout(timer); timer = 0; }
        try { s.sheet.removeEventListener('transitionend', onEnd); } catch (_) {}
        try { s.sheet.removeAttribute('data-agy-sheet-dragging'); } catch (_) {}
        setSchedulerMotion(false, 'generic-sheet-drag');
        onDone();
      }
      if (durMs <= 0) {
        finish();
        return;
      }
      try { s.sheet.addEventListener('transitionend', onEnd); } catch (_) {}
      timer = setTimeout(finish, durMs + 48);
    }

    if (shouldDismiss) {
      invalidateSheetMetrics(s.sheet);
      fireTouchHaptic('light');
      var remaining = Math.max(60, s.height - Math.max(0, s.currentDy));
      var dur = computeSheetExitDurationMs(remaining, velY);
      setSchedulerMotion(true, 'generic-sheet-drag', dur + 100);
      s.sheet.style.transition = dur > 0 ? ('transform ' + dur + 'ms ' + SHEET_EXIT_EASE) : 'none';
      s.sheet.style.transform = 'translate3d(0, 100%, 0)';
      if (s.backdrop && !s.backdrop.contains(s.sheet)) {
        s.backdrop.style.transition = dur > 0 ? ('opacity ' + dur + 'ms ' + SHEET_EXIT_EASE) : 'none';
        s.backdrop.style.opacity = '0';
      }
      armSheetSettle(dur, function () {
        dismissGenericSheet(s.sheet, s.backdrop);
        function resetSheetInlineStyles() {
          try {
            if (!s.sheet || s.sheet.isConnected === false) return;
            if (s.sheet.getAttribute && s.sheet.getAttribute('data-agy-sheet-dragging') === '1') return;
            s.sheet.style.transition = s.origTransition;
            s.sheet.style.transform = s.origTransform;
            s.sheet.style.opacity = '';
          } catch (_) {}
        }
        function resetBackdropInlineStyles(restoreOpacity) {
          try {
            if (!s.backdrop || s.backdrop.contains(s.sheet)) return;
            s.backdrop.style.transition = s.origBackdropTransition;
            var backdropClosed = Boolean(
              s.backdrop.isConnected === false ||
              (s.backdrop.hasAttribute && (
                s.backdrop.hasAttribute('data-closed') ||
                s.backdrop.hasAttribute('data-ending-style')
              )) ||
              (s.backdrop.style && s.backdrop.style.pointerEvents === 'none')
            );
            if (restoreOpacity && !backdropClosed) {
              s.backdrop.style.opacity = s.origBackdropOpacity;
            } else if (s.backdrop.style && s.backdrop.style.pointerEvents === 'none') {
              s.backdrop.style.opacity = '0';
            } else if (s.origBackdropOpacity === '') {
              s.backdrop.style.opacity = '';
            }
          } catch (_) {}
        }
        function inspectSheetCloseState() {
          if (!s.sheet || s.sheet.isConnected === false) {
            return { connected: false, isEnding: false, isClosedAttr: false, isHiddenVisually: true };
          }
          var isEnding = Boolean(s.sheet.hasAttribute && s.sheet.hasAttribute('data-ending-style'));
          var isClosedAttr = Boolean(
            (s.sheet.hasAttribute && s.sheet.hasAttribute('data-closed')) ||
            (s.sheet.getAttribute && s.sheet.getAttribute('aria-hidden') === 'true')
          );
          var cs = null;
          try {
            if (typeof global.getComputedStyle === 'function') {
              cs = global.getComputedStyle(s.sheet);
            }
          } catch (_) {}
          var isHiddenVisually = Boolean(
            (s.sheet.style && (s.sheet.style.visibility === 'hidden' || s.sheet.style.display === 'none')) ||
            (cs && (cs.visibility === 'hidden' || cs.display === 'none'))
          );
          return {
            connected: true,
            isEnding: isEnding,
            isClosedAttr: isClosedAttr,
            isHiddenVisually: isHiddenVisually
          };
        }
        setTimeout(function () {
          try {
            var st = inspectSheetCloseState();
            if (!st.connected) {
              resetBackdropInlineStyles(false);
              return;
            }
            if (st.isEnding || (st.isClosedAttr && !st.isHiddenVisually)) {
              // Sheet is animating unmount (e.g. Base UI [data-ending-style] 190ms exit):
              // do NOT snap transform back mid-exit; schedule one follow-up cleanup so
              // kept-mounted/reused sheets never inherit translate3d(0, 100%, 0) on reopen.
              setTimeout(function () {
                try {
                  var later = inspectSheetCloseState();
                  if (!later.connected) {
                    resetBackdropInlineStyles(false);
                    return;
                  }
                  if (!later.isEnding) {
                    resetSheetInlineStyles();
                    var laterOpen = !later.isClosedAttr && !later.isHiddenVisually;
                    resetBackdropInlineStyles(laterOpen);
                  }
                } catch (_) {}
              }, 240);
              return;
            }
            // Either kept-mounted & visually hidden (safe to reset now without flashing)
            // or still open because dismiss was blocked: restore inline styles cleanly.
            var sheetStillOpen = !st.isClosedAttr && !st.isHiddenVisually;
            resetSheetInlineStyles();
            resetBackdropInlineStyles(sheetStillOpen);
          } catch (_) {}
        }, 48);
      });
    } else {
      var backDur = computeSettleDurationMs(Math.max(80, Math.abs(s.currentDy)), velY);
      setSchedulerMotion(true, 'generic-sheet-drag', backDur + 100);
      s.sheet.style.transition = backDur > 0 ? ('transform ' + backDur + 'ms ' + SPRING_EASE) : 'none';
      s.sheet.style.transform = 'translate3d(0, 0px, 0)';
      if (s.backdrop && !s.backdrop.contains(s.sheet)) {
        s.backdrop.style.transition = backDur > 0 ? ('opacity ' + backDur + 'ms ' + SPRING_EASE) : 'none';
        s.backdrop.style.opacity = s.origBackdropOpacity || '1';
      }
      armSheetSettle(backDur, function () {
        try {
          s.sheet.style.transition = s.origTransition;
          s.sheet.style.transform = s.origTransform;
          if (s.backdrop && !s.backdrop.contains(s.sheet)) {
            s.backdrop.style.transition = s.origBackdropTransition;
            s.backdrop.style.opacity = s.origBackdropOpacity;
          }
        } catch (_) {}
      });
    }
  }

  var TOUCHMOVE_DISARMED = 0;
  var TOUCHMOVE_PASSIVE = 1;
  var TOUCHMOVE_ACTIVE = 2;
  var touchMoveMode = TOUCHMOVE_DISARMED;

  function armTouchMove(active) {
    var want = active ? TOUCHMOVE_ACTIVE : TOUCHMOVE_PASSIVE;
    if (touchMoveMode === want) return;
    if (touchMoveMode !== TOUCHMOVE_DISARMED) {
      if (typeof doc.removeEventListener === 'function') {
        doc.removeEventListener('touchmove', onTouchMove, true);
      } else {
        // Minimal mock environment without removeEventListener: listener is already registered
        touchMoveMode = want;
        return;
      }
    }
    touchMoveMode = want;
    doc.addEventListener('touchmove', onTouchMove, { passive: !active, capture: true });
  }

  function disarmTouchMove() {
    if (touchMoveMode === TOUCHMOVE_DISARMED) return;
    if (typeof doc.removeEventListener === 'function') {
      doc.removeEventListener('touchmove', onTouchMove, true);
      touchMoveMode = TOUCHMOVE_DISARMED;
    }
  }

  function onTouchStart(ev) {
    try {
      if (drawerStylesDirty) {
        reconcileStaleDrawerBackdrops();
      }
      onDrawerTouchStart(ev);
      if (!drawerDrag) {
        onSheetTouchStart(ev);
      }
      if (drawerDrag) {
        // Arm passive first so routine vertical scrolling stays 100% on Chromium's
        // GPU compositor thread; upgrades to { passive: false } on confirmed horizontal lock.
        armTouchMove(false);
      } else if (sheetDrag) {
        // Explicit drag handles never scroll; sheet body touches start passive so scrolling stays smooth.
        armTouchMove(Boolean(sheetDrag.fromHeader));
      } else {
        disarmTouchMove();
      }
    } catch (_) {}
  }

  function onTouchMove(ev) {
    try {
      var isPassiveEvent = (touchMoveMode === TOUCHMOVE_PASSIVE);
      if (drawerDrag) {
        onDrawerTouchMove(ev, isPassiveEvent);
      } else if (sheetDrag) {
        onSheetTouchMove(ev, isPassiveEvent);
      }
      if (!drawerDrag && !sheetDrag) {
        disarmTouchMove();
      }
    } catch (_) {}
  }

  function onTouchEnd() {
    try {
      if (drawerDrag) finishDrawerDrag(false);
      if (sheetDrag) finishSheetDrag(false);
      disarmTouchMove();
    } catch (_) {}
  }

  function onTouchCancel() {
    try {
      if (drawerDrag) finishDrawerDrag(true);
      if (sheetDrag) finishSheetDrag(true);
      disarmTouchMove();
    } catch (_) {}
  }

  installTouchGestureStyles();
  refreshViewportMetrics();

  if (typeof global.addEventListener === 'function') {
    global.addEventListener('resize', refreshViewportMetrics, { passive: true });
    global.addEventListener('orientationchange', refreshViewportMetrics, { passive: true });
  }
  if (global.visualViewport && typeof global.visualViewport.addEventListener === 'function') {
    global.visualViewport.addEventListener('resize', refreshViewportMetrics, { passive: true });
  }

  doc.addEventListener('touchstart', onTouchStart, { passive: true, capture: true });
  doc.addEventListener('touchend', onTouchEnd, { passive: true, capture: true });
  doc.addEventListener('touchcancel', onTouchCancel, { passive: true, capture: true });

  global.__agTouchGestures = {
    installed: true,
    rubberBandUp: rubberBandUp,
    computeSettleDurationMs: computeSettleDurationMs,
    computeSheetExitDurationMs: computeSheetExitDurationMs,
    isPortraitPushDrawer: isPortraitPushDrawer,
    findPushMainTarget: findPushMainTarget,
    isExcludedFromDrawerSwipe: isExcludedFromDrawerSwipe,
    detectLeftDrawer: detectLeftDrawer,
    detectRightDrawer: detectRightDrawer,
    detectOpenRightPanel: detectOpenRightPanel,
    restoreDrawerInlineStyles: restoreDrawerInlineStyles,
    reconcileStaleDrawerBackdrops: reconcileStaleDrawerBackdrops,
    invalidateMetrics: refreshViewportMetrics,
    fireTouchHaptic: fireTouchHaptic
  };

  return global.__agTouchGestures;
}

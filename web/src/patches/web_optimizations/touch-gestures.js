/**
 * patches/web_optimizations/touch-gestures.js - Flagship 1:1 finger-tracking
 * touch gesture engine for Paragrav on Android WebView:
 *   1. 1:1 left-edge swipe-to-open & direct drag-to-close for Antigravity's
 *      mobile sidebar / drawer (plus settings drawer & right side-panel close).
 *   2. 1:1 vertical drag-to-dismiss with upward rubber-band damping and
 *      velocity-aware spring settle for upstream Antigravity sheets, modals,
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
  var TOUCH_SLOP_PX = 8;
  var AXIS_RATIO = 1.25;
  var DRAWER_COMMIT_PROGRESS = 0.38;
  var DRAWER_COMMIT_VELOCITY = 0.35; // px/ms
  var SHEET_COMMIT_PX = 96;
  var SHEET_COMMIT_RATIO = 0.28;
  var SHEET_COMMIT_VELOCITY = 0.45; // px/ms
  var VELOCITY_WINDOW_MS = 80;
  var SPRING_EASE = 'cubic-bezier(0.22, 1, 0.36, 1)';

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
    var speed = Math.max(0.45, Math.abs(velocityPxPerMs || 0) * 1.15);
    var ms = Math.round(Math.abs(remainingPx) / speed);
    if (ms < 140) return 140;
    if (ms > 300) return 300;
    return ms;
  }

  function fireTouchHaptic(kind) {
    try {
      var k = String(kind || 'light');
      if (global.AndroidBridge && typeof global.AndroidBridge.performTouchHaptic === 'function') {
        global.AndroidBridge.performTouchHaptic(k);
        return;
      }
      if (global.Android && typeof global.Android.performTouchHaptic === 'function') {
        global.Android.performTouchHaptic(k);
        return;
      }
      if (typeof triggerTouchHaptic === 'function') {
        triggerTouchHaptic(k);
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
        '.agy-picker-backdrop, .agy-cat-filter-backdrop, .agy-term-copy-backdrop, .agy-mz-overlay'
      ));
    } catch (_) {
      return false;
    }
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

  function isExcludedFromDrawerSwipe(target, stopEl) {
    if (hasActiveSelection()) return true;
    var el = asElement(target);
    if (!el) return false;
    if (isMediaZoomActiveOrTargeted(el)) return true;
    if (safeClosest(el, 'pre, code, .xterm, .monaco-editor, input[type="range"], [role="slider"], [data-agy-no-drawer-swipe]')) {
      return true;
    }
    if (isHorizontallyScrollableAncestor(el, stopEl)) {
      return true;
    }
    return false;
  }

  function isElementPointerAuto(el) {
    if (!el) return false;
    var pe = el.style ? el.style.pointerEvents : '';
    if (pe === 'auto') return true;
    if (pe === 'none') return false;
    try {
      if (global.getComputedStyle) {
        return global.getComputedStyle(el).pointerEvents === 'auto';
      }
    } catch (_) {}
    return false;
  }

  function detectLeftDrawer() {
    // 1. Mobile Settings navigation drawer (when open)
    var settingsBackdrop = null;
    try {
      settingsBackdrop = doc.querySelector('[data-testid="settings-menu-backdrop"]');
    } catch (_) {}
    if (settingsBackdrop) {
      var settingsDrawer = doc.querySelector('[data-testid="settings-menu-drawer"]') || settingsBackdrop.nextElementSibling;
      if (settingsDrawer && settingsDrawer !== settingsBackdrop) {
        return {
          kind: 'settings',
          side: 'left',
          backdrop: settingsBackdrop,
          drawer: settingsDrawer,
          toggleBtn: null,
          isOpen: true
        };
      }
    }

    // 2. Primary Antigravity responsive sidebar drawer
    var backdrop = null;
    try {
      backdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
    } catch (_) {}
    if (!backdrop) return null;

    var drawer = backdrop.nextElementSibling;
    if (!drawer || drawer.nodeType !== 1) return null;

    var ariaHidden = drawer.getAttribute ? drawer.getAttribute('aria-hidden') : null;
    var isOpen = ariaHidden === 'false' || isElementPointerAuto(backdrop);
    var toggleBtn = null;
    try {
      toggleBtn = doc.querySelector('[data-testid="sidebar-toggle"]');
    } catch (_) {}

    return {
      kind: 'sidebar',
      side: 'left',
      backdrop: backdrop,
      drawer: drawer,
      toggleBtn: toggleBtn,
      isOpen: isOpen
    };
  }

  function detectOpenRightPanel() {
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
    if (panel.style && panel.style.visibility === 'hidden') return null;
    if (!isElementPointerAuto(backdrop) && !isElementPointerAuto(panel)) return null;
    return {
      kind: 'side-panel',
      side: 'right',
      backdrop: backdrop,
      drawer: panel,
      toggleBtn: null,
      isOpen: true
    };
  }

  // Inject stock-neutral styles for drawer dragging & touch drag handle bars
  function installTouchGestureStyles() {
    if (doc.querySelector('style[data-agy="touch-gestures"]')) return;
    var style = doc.createElement('style');
    style.setAttribute('data-agy', 'touch-gestures');
    style.textContent = [
      'html.agy-drawer-dragging, html.agy-drawer-dragging * {',
      '  user-select: none !important;',
      '  -webkit-user-select: none !important;',
      '}',
      'html.agy-sheet-dragging, html.agy-sheet-dragging * {',
      '  user-select: none !important;',
      '  -webkit-user-select: none !important;',
      '}',
      '@media (pointer: coarse) {',
      '  [data-bottom-sheet-popup]:not([data-agy-swipe-managed="1"])::before {',
      '    content: "";',
      '    display: block;',
      '    width: 40px;',
      '    height: 4px;',
      '    margin: 8px auto 4px auto;',
      '    border-radius: 999px;',
      '    background: var(--border, rgba(128, 128, 128, 0.45));',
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
  var pendingDrawerSettle = null;

  function clearDrawerTimers() {
    if (drawerSettleTimer) {
      clearTimeout(drawerSettleTimer);
      drawerSettleTimer = 0;
    }
    if (drawerRestoreTimer) {
      clearTimeout(drawerRestoreTimer);
      drawerRestoreTimer = 0;
    }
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

  function isDrawerActuallyOpen(info) {
    if (!info || !info.drawer) return false;
    try {
      if (info.drawer.isConnected === false) return false;
      if (info.kind === 'sidebar') {
        return info.drawer.getAttribute('aria-hidden') === 'false';
      }
      if (info.kind === 'side-panel') {
        if (info.drawer.style && info.drawer.style.visibility === 'hidden') return false;
        if (info.backdrop && info.backdrop.style && info.backdrop.style.pointerEvents === 'none') return false;
        return true;
      }
      if (info.kind === 'settings') {
        return Boolean(info.backdrop && info.backdrop.isConnected !== false);
      }
    } catch (_) {}
    return false;
  }

  function restoreDrawerInlineStyles(info, keepOpen) {
    if (!info) return;
    try {
      // Never force a dark backdrop back to opacity:1 or strip React's inline
      // opacity:0 when the underlying React drawer/panel state is already closed.
      var openState = Boolean(keepOpen) && isDrawerActuallyOpen(info);
      var origDrawerTrans = typeof info.origDrawerTransition === 'string' ? info.origDrawerTransition : '';
      var origBackdropTrans = typeof info.origBackdropTransition === 'string' ? info.origBackdropTransition : '';

      if (info.drawer && info.drawer.style) {
        info.drawer.style.willChange = '';
        if (info.kind === 'sidebar') {
          info.drawer.style.transition = origDrawerTrans;
          info.drawer.style.transform = openState ? 'translateX(0)' : 'translateX(-100%)';
          info.drawer.style.pointerEvents = openState ? 'auto' : 'none';
        } else if (info.kind === 'side-panel') {
          info.drawer.style.transition = origDrawerTrans;
          info.drawer.style.transform = openState ? 'translateX(0%)' : 'translateX(100%)';
          info.drawer.style.pointerEvents = openState ? 'auto' : 'none';
        } else {
          info.drawer.style.transition = origDrawerTrans;
          info.drawer.style.transform = '';
        }
      }
      if (info.backdrop && info.backdrop.style) {
        info.backdrop.style.willChange = '';
        if (info.kind === 'sidebar' || info.kind === 'side-panel') {
          info.backdrop.style.transition = origBackdropTrans;
          info.backdrop.style.opacity = openState ? '1' : '0';
          info.backdrop.style.pointerEvents = openState ? 'auto' : 'none';
        } else {
          info.backdrop.style.transition = origBackdropTrans;
          info.backdrop.style.opacity = openState ? '' : '0';
        }
      }
    } catch (_) {}
  }

  function reconcileStaleDrawerBackdrops() {
    if (drawerDrag || drawerSettleTimer || drawerRestoreTimer) return;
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

  function onDrawerTouchStart(ev) {
    if (!ev.touches || ev.touches.length !== 1) {
      drawerDrag = null;
      return;
    }
    var touch = ev.touches[0];
    var startX = touch.clientX;
    var startY = touch.clientY;
    var target = ev.target;

    // 1a. If right side panel is open, allow rightward drag to close it 1:1
    var rightPanel = detectOpenRightPanel();
    if (rightPanel && !isExcludedFromDrawerSwipe(target, rightPanel.drawer)) {
      if (isDrawerClosingSettle(rightPanel.drawer)) return;
      flushOtherDrawerSettle(rightPanel.drawer);
      var rpWidth = Math.max(240, (rightPanel.drawer.getBoundingClientRect && rightPanel.drawer.getBoundingClientRect().width) || (global.innerWidth * 0.9) || 320);
      drawerDrag = {
        info: rightPanel,
        mode: 'close-right',
        startX: startX,
        startY: startY,
        width: rpWidth,
        locked: false,
        progress: 0,
        hapticFired: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // 1b. Left mobile sidebar / settings drawer
    var left = detectLeftDrawer();
    if (!left) return;

    if (left.isOpen) {
      if (isExcludedFromDrawerSwipe(target, left.drawer)) return;
      if (isDrawerClosingSettle(left.drawer)) return;
      flushOtherDrawerSettle(left.drawer);
      var openW = Math.max(220, (left.drawer.getBoundingClientRect && left.drawer.getBoundingClientRect().width) || 280);
      drawerDrag = {
        info: left,
        mode: 'close-left',
        startX: startX,
        startY: startY,
        width: openW,
        locked: false,
        progress: 0,
        hapticFired: false,
        tracker: createVelocityTracker()
      };
      drawerDrag.tracker.push(0, nowMs());
      return;
    }

    // Closed left drawer: only arm from left screen edge (<= 28px) when no modal/lightbox is open
    if (startX > EDGE_OPEN_ZONE_PX) return;
    if (hasOpenCustomModal()) return;
    if (isExcludedFromDrawerSwipe(target, null)) return;

    flushOtherDrawerSettle(left.drawer);
    var closedW = Math.max(220, (left.drawer.getBoundingClientRect && left.drawer.getBoundingClientRect().width) || Math.min(300, (global.innerWidth || 360) * 0.85));
    drawerDrag = {
      info: left,
      mode: 'open-left',
      startX: startX,
      startY: startY,
      width: closedW,
      locked: false,
      progress: 0,
      hapticFired: false,
      tracker: createVelocityTracker()
    };
    drawerDrag.tracker.push(0, nowMs());
  }

  function onDrawerTouchMove(ev) {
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
      if (Math.hypot(dx, dy) < TOUCH_SLOP_PX) return;

      var wantsRight = drawerDrag.mode === 'open-left' || drawerDrag.mode === 'close-right';
      var rightDir = wantsRight ? (dx > 0) : (dx < 0);

      if (rightDir && absDx > absDy * AXIS_RATIO) {
        cancelSameDrawerSettle(drawerDrag.info.drawer);
        drawerDrag.locked = true;
        // Re-zero origin at lock point for buttery 1:1 tracking without jump
        drawerDrag.startX = touch.clientX;
        dx = 0;
        drawerDrag.tracker.reset();
        drawerDrag.tracker.push(0, nowMs());

        var dStyle = drawerDrag.info.drawer.style;
        var bStyle = drawerDrag.info.backdrop.style;
        if (typeof drawerDrag.info.origDrawerTransition !== 'string') {
          drawerDrag.info.origDrawerTransition = dStyle.transition === 'none' ? '' : (dStyle.transition || '');
        }
        if (typeof drawerDrag.info.origBackdropTransition !== 'string') {
          drawerDrag.info.origBackdropTransition = bStyle.transition === 'none' ? '' : (bStyle.transition || '');
        }
        dStyle.transition = 'none';
        bStyle.transition = 'none';
        dStyle.willChange = 'transform';
        bStyle.willChange = 'opacity';
        if (drawerDrag.mode === 'open-left') {
          dStyle.pointerEvents = 'auto';
          bStyle.pointerEvents = 'auto';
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

    if (ev.cancelable) ev.preventDefault();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();

    var width = drawerDrag.width;
    var progress = 0;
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
    drawerDrag.info.drawer.style.transform = 'translate3d(' + tx.toFixed(1) + 'px, 0, 0)';
    drawerDrag.info.backdrop.style.opacity = backdropOpacity.toFixed(3);

    if (!drawerDrag.hapticFired && progress >= DRAWER_COMMIT_PROGRESS) {
      drawerDrag.hapticFired = true;
      fireTouchHaptic('clock_tick');
    }
  }

  function finishDrawerDrag(isCancel) {
    if (!drawerDrag) return;
    var d = drawerDrag;
    drawerDrag = null;
    clearDrawerDragClasses();

    if (!d.locked) return;

    var vel = d.tracker.velocity(nowMs()); // positive = in gesture commit direction
    var shouldCommit = !isCancel && (d.progress > DRAWER_COMMIT_PROGRESS || vel > DRAWER_COMMIT_VELOCITY);
    var width = d.width;
    var remainingPx = shouldCommit ? (width * (1 - d.progress)) : (width * d.progress);
    var dur = computeSettleDurationMs(remainingPx, vel);

    var drawerEl = d.info.drawer;
    var backdropEl = d.info.backdrop;

    try { void drawerEl.offsetWidth; } catch (_) {}

    drawerEl.style.transition = dur > 0 ? ('transform ' + dur + 'ms ' + SPRING_EASE) : 'none';
    backdropEl.style.transition = dur > 0 ? ('opacity ' + dur + 'ms ' + SPRING_EASE) : 'none';

    function scheduleDrawerCommit(triggerAction, keepOpenAfter) {
      var done = false;
      function runAction() {
        if (done) return;
        done = true;
        drawerSettleTimer = 0;
        try {
          drawerEl.style.transition = 'none';
          backdropEl.style.transition = 'none';
          triggerAction();
        } catch (_) {}
        drawerRestoreTimer = setTimeout(function () {
          drawerRestoreTimer = 0;
          pendingDrawerSettle = null;
          restoreDrawerInlineStyles(d.info, keepOpenAfter);
        }, 32);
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
      drawerSettleTimer = setTimeout(runAction, dur + 16);
    }

    function scheduleDrawerRevert(keepOpenAfter) {
      pendingDrawerSettle = {
        drawerEl: drawerEl,
        isClosing: false,
        flush: function () {
          restoreDrawerInlineStyles(d.info, keepOpenAfter);
        }
      };
      drawerSettleTimer = setTimeout(function () {
        drawerSettleTimer = 0;
        pendingDrawerSettle = null;
        restoreDrawerInlineStyles(d.info, keepOpenAfter);
      }, dur + 16);
    }

    if (d.mode === 'open-left') {
      if (shouldCommit) {
        drawerEl.style.transform = 'translate3d(0px, 0, 0)';
        backdropEl.style.opacity = '1';
        scheduleDrawerCommit(function () {
          var stillClosed = drawerEl.getAttribute('aria-hidden') === 'true';
          if (stillClosed && d.info.toggleBtn && typeof d.info.toggleBtn.click === 'function') {
            d.info.toggleBtn.click();
          }
        }, true);
      } else {
        drawerEl.style.transform = 'translate3d(-100%, 0, 0)';
        backdropEl.style.opacity = '0';
        scheduleDrawerRevert(false);
      }
      return;
    }

    if (d.mode === 'close-left') {
      if (shouldCommit) {
        drawerEl.style.transform = 'translate3d(-100%, 0, 0)';
        backdropEl.style.opacity = '0';
        scheduleDrawerCommit(function () {
          if (backdropEl && backdropEl.isConnected !== false && typeof backdropEl.click === 'function') {
            backdropEl.click();
          }
        }, false);
      } else {
        drawerEl.style.transform = 'translate3d(0px, 0, 0)';
        backdropEl.style.opacity = '1';
        scheduleDrawerRevert(true);
      }
      return;
    }

    if (d.mode === 'close-right') {
      if (shouldCommit) {
        drawerEl.style.transform = 'translate3d(100%, 0, 0)';
        backdropEl.style.opacity = '0';
        scheduleDrawerCommit(function () {
          if (backdropEl && backdropEl.isConnected !== false && typeof backdropEl.click === 'function') {
            backdropEl.click();
          }
        }, false);
      } else {
        drawerEl.style.transform = 'translate3d(0px, 0, 0)';
        backdropEl.style.opacity = '1';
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

  function isExcludedSheetCandidate(sheet) {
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
    // Settings mobile drawer
    var tid = sheet.getAttribute ? (sheet.getAttribute('data-testid') || '') : '';
    if (tid === 'settings-menu-drawer' || tid === 'media-modal' || tid === 'agy-media-zoom-lightbox') return true;
    if (sheet.classList && sheet.classList.contains('agy-mz-overlay')) return true;
    if (sheet.getAttribute && sheet.getAttribute('aria-hidden') === 'true') return true;
    if (sheet.hasAttribute && sheet.hasAttribute('data-closed')) return true;
    // Skip tiny inline desktop popovers that aren't bottom sheets unless positioned in lower half
    if (sheet.hasAttribute && sheet.hasAttribute('data-popover-popup') && !sheet.hasAttribute('data-bottom-sheet-popup')) {
      try {
        var r = sheet.getBoundingClientRect();
        var vh = global.innerHeight || 640;
        if (r.height < 120 || r.bottom < vh * 0.65) return true;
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

    // 3. Dispatch standard Escape keydown (handled cleanly by Radix / Base UI / Antigravity dialogs)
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
    if (!ev.touches || ev.touches.length !== 1) {
      sheetDrag = null;
      return;
    }
    if (hasActiveSelection()) return;

    var target = asElement(ev.target);
    if (!target) return;
    var sheet = safeClosest(target, GENERIC_SHEET_SELECTOR);
    if (!sheet || isExcludedSheetCandidate(sheet)) return;

    var touch = ev.touches[0];
    var rect = sheet.getBoundingClientRect ? sheet.getBoundingClientRect() : { top: 0, height: 400 };
    var relY = touch.clientY - rect.top;
    var onHandleOrHeader = Boolean(
      safeClosest(target, '.agy-sheet-handle, [data-agy-drag-handle]') ||
      (relY >= 0 && relY <= 44 && !isInteractiveSheetControl(target, sheet))
    );

    if (!onHandleOrHeader) {
      if (isInteractiveSheetControl(target, sheet)) return;
      if (hasScrolledVerticalAncestor(target, sheet)) return;
    }

    sheetDrag = {
      sheet: sheet,
      backdrop: findSheetBackdrop(sheet),
      startX: touch.clientX,
      startY: touch.clientY,
      height: Math.max(200, rect.height || sheet.offsetHeight || 400),
      fromHeader: onHandleOrHeader,
      locked: false,
      currentDy: 0,
      hapticFired: false,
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

  function onSheetTouchMove(ev) {
    if (!sheetDrag) return;
    if (!ev.touches || ev.touches.length !== 1) {
      finishSheetDrag(true);
      return;
    }

    var touch = ev.touches[0];
    var dx = touch.clientX - sheetDrag.startX;
    var dy = touch.clientY - sheetDrag.startY;

    if (!sheetDrag.locked) {
      if (hasActiveSelection()) {
        sheetDrag = null;
        return;
      }
      if (!sheetDrag.fromHeader && hasScrolledVerticalAncestor(ev.target, sheetDrag.sheet)) {
        sheetDrag = null;
        return;
      }
      if (Math.hypot(dx, dy) < TOUCH_SLOP_PX) return;

      var validDown = dy > 0 && Math.abs(dy) > Math.abs(dx) * AXIS_RATIO;
      var validUpFromHeader = sheetDrag.fromHeader && dy < 0 && Math.abs(dy) > Math.abs(dx) * AXIS_RATIO;

      if (validDown || validUpFromHeader) {
        sheetDrag.locked = true;
        sheetDrag.startY = touch.clientY;
        dy = 0;
        sheetDrag.tracker.reset();
        sheetDrag.tracker.push(touch.clientY, nowMs());
        sheetDrag.sheet.style.transition = 'none';
        sheetDrag.sheet.style.willChange = 'transform';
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

    if (ev.cancelable) ev.preventDefault();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
    sheetDrag.tracker.push(touch.clientY, nowMs());

    var effectiveDy = dy < 0 ? rubberBandUp(dy) : dy;
    sheetDrag.currentDy = effectiveDy;
    sheetDrag.sheet.style.transform = 'translate3d(0, ' + effectiveDy.toFixed(1) + 'px, 0)';

    var progress = Math.min(1, Math.max(0, effectiveDy) / sheetDrag.height);
    if (sheetDrag.backdrop && !sheetDrag.backdrop.contains(sheetDrag.sheet)) {
      // Scrub dedicated sibling backdrop opacity 1 -> 0.25
      sheetDrag.backdrop.style.opacity = (1 - progress * 0.75).toFixed(3);
    }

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
    try {
      if (doc.documentElement && doc.documentElement.classList) {
        doc.documentElement.classList.remove('agy-sheet-dragging');
      }
    } catch (_) {}

    if (!s.locked) return;

    var velY = s.tracker.velocity(nowMs());
    var shouldDismiss = !isCancel && (
      s.currentDy > SHEET_COMMIT_PX ||
      s.currentDy > s.height * SHEET_COMMIT_RATIO ||
      (velY > SHEET_COMMIT_VELOCITY && s.currentDy > 20)
    );

    if (shouldDismiss) {
      fireTouchHaptic('light');
      var remaining = Math.max(60, s.height - Math.max(0, s.currentDy));
      var dur = computeSettleDurationMs(remaining, velY);
      try { void s.sheet.offsetWidth; } catch (_) {}
      s.sheet.style.transition = dur > 0 ? ('transform ' + dur + 'ms ' + SPRING_EASE + ', opacity ' + dur + 'ms ease') : 'none';
      s.sheet.style.transform = 'translate3d(0, 100%, 0)';
      s.sheet.style.opacity = '0.5';
      if (s.backdrop && !s.backdrop.contains(s.sheet)) {
        s.backdrop.style.transition = dur > 0 ? ('opacity ' + dur + 'ms ease') : 'none';
        s.backdrop.style.opacity = '0';
      }
      setTimeout(function () {
        dismissGenericSheet(s.sheet, s.backdrop);
        setTimeout(function () {
          try {
            var sheetStillOpen = Boolean(
              s.sheet &&
              s.sheet.isConnected !== false &&
              !(s.sheet.hasAttribute && s.sheet.hasAttribute('data-closed')) &&
              !(s.sheet.getAttribute && s.sheet.getAttribute('aria-hidden') === 'true') &&
              !(s.sheet.style && s.sheet.style.visibility === 'hidden')
            );
            s.sheet.style.transition = s.origTransition;
            s.sheet.style.transform = s.origTransform;
            s.sheet.style.opacity = '';
            s.sheet.style.willChange = '';
            if (s.backdrop && !s.backdrop.contains(s.sheet)) {
              s.backdrop.style.transition = s.origBackdropTransition;
              var backdropClosed = Boolean(
                s.backdrop.isConnected === false ||
                (s.backdrop.hasAttribute && s.backdrop.hasAttribute('data-closed')) ||
                (s.backdrop.style && s.backdrop.style.pointerEvents === 'none')
              );
              if (sheetStillOpen && !backdropClosed) {
                s.backdrop.style.opacity = s.origBackdropOpacity;
              } else if (s.backdrop.style && s.backdrop.style.pointerEvents === 'none') {
                s.backdrop.style.opacity = '0';
              } else if (s.origBackdropOpacity === '') {
                s.backdrop.style.opacity = '';
              }
            }
          } catch (_) {}
        }, 60);
      }, dur);
    } else {
      var backDur = computeSettleDurationMs(Math.max(80, Math.abs(s.currentDy)), velY);
      try { void s.sheet.offsetWidth; } catch (_) {}
      s.sheet.style.transition = backDur > 0 ? ('transform ' + backDur + 'ms ' + SPRING_EASE) : 'none';
      s.sheet.style.transform = 'translate3d(0, 0px, 0)';
      if (s.backdrop && !s.backdrop.contains(s.sheet)) {
        s.backdrop.style.transition = backDur > 0 ? ('opacity ' + backDur + 'ms ease') : 'none';
        s.backdrop.style.opacity = s.origBackdropOpacity || '1';
      }
      setTimeout(function () {
        try {
          s.sheet.style.transition = s.origTransition;
          s.sheet.style.transform = s.origTransform;
          s.sheet.style.willChange = '';
          if (s.backdrop && !s.backdrop.contains(s.sheet)) {
            s.backdrop.style.transition = s.origBackdropTransition;
            s.backdrop.style.opacity = s.origBackdropOpacity;
          }
        } catch (_) {}
      }, backDur + 20);
    }
  }

  var touchMoveArmed = false;

  function armTouchMove() {
    if (touchMoveArmed) return;
    touchMoveArmed = true;
    doc.addEventListener('touchmove', onTouchMove, { passive: false, capture: true });
  }

  function disarmTouchMove() {
    if (!touchMoveArmed) return;
    touchMoveArmed = false;
    doc.removeEventListener('touchmove', onTouchMove, true);
  }

  function onTouchStart(ev) {
    try {
      reconcileStaleDrawerBackdrops();
      onDrawerTouchStart(ev);
      if (!drawerDrag) {
        onSheetTouchStart(ev);
      }
      if (drawerDrag || sheetDrag) {
        armTouchMove();
      } else {
        disarmTouchMove();
      }
    } catch (_) {}
  }

  function onTouchMove(ev) {
    try {
      if (drawerDrag) {
        onDrawerTouchMove(ev);
      } else if (sheetDrag) {
        onSheetTouchMove(ev);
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

  doc.addEventListener('touchstart', onTouchStart, { passive: true, capture: true });
  doc.addEventListener('touchend', onTouchEnd, { passive: true, capture: true });
  doc.addEventListener('touchcancel', onTouchCancel, { passive: true, capture: true });

  global.__agTouchGestures = {
    installed: true,
    rubberBandUp: rubberBandUp,
    computeSettleDurationMs: computeSettleDurationMs,
    isExcludedFromDrawerSwipe: isExcludedFromDrawerSwipe,
    detectLeftDrawer: detectLeftDrawer,
    detectOpenRightPanel: detectOpenRightPanel,
    restoreDrawerInlineStyles: restoreDrawerInlineStyles,
    reconcileStaleDrawerBackdrops: reconcileStaleDrawerBackdrops,
    fireTouchHaptic: fireTouchHaptic
  };

  return global.__agTouchGestures;
}

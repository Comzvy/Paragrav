/**
 * patches/web_optimizations/mobile-ux.js - Android mobile UX enhancements:
 * 1. Smart Android Hardware Back Handler (`window.__agHandleAndroidBack`).
 * 2. Shared 1:1 finger-tracking swipe-down dismiss sheet controller (`window.__agAttachSwipeDismiss`).
 */

function isEditableInputTarget(el) {
  if (!el) return false;
  var tag = (el.tagName || '').toLowerCase();
  if (tag === 'textarea') return true;
  if (el.isContentEditable) return true;
  if (tag === 'input') {
    var type = (el.type || 'text').toLowerCase();
    return type === 'text' || type === 'search' || type === 'url' || type === 'email';
  }
  return false;
}

function agyTanh(x) {
  if (typeof Math.tanh === 'function') return Math.tanh(x);
  if (x > 19) return 1;
  if (x < -19) return -1;
  var e2 = Math.exp(2 * x);
  return (e2 - 1) / (e2 + 1);
}

function agyNowMs() {
  if (typeof performance !== 'undefined' && typeof performance.now === 'function') {
    return performance.now();
  }
  return Date.now();
}

function isReducedMotionPreferred(global) {
  try {
    if (global && typeof global.matchMedia === 'function') {
      var mql = global.matchMedia('(prefers-reduced-motion: reduce)');
      if (mql && mql.matches) return true;
    }
  } catch (_) {}
  return false;
}

function isLitePerfMode(global, doc) {
  try {
    if (doc && doc.documentElement && doc.documentElement.getAttribute('data-agy-perf') === 'lite') {
      return true;
    }
    if (global && typeof global.__agLiteMotionEnabled === 'function' && global.__agLiteMotionEnabled()) {
      return true;
    }
  } catch (_) {}
  return false;
}

function installSwipeSheetStyles(doc) {
  if (!doc || doc.querySelector('style[data-agy="swipe-sheet-styles"]')) return;
  var style = doc.createElement('style');
  style.setAttribute('data-agy', 'swipe-sheet-styles');
  style.textContent = [
    '@keyframes agySheetSlideUp {',
    '  from { transform: translate3d(0, 100%, 0); }',
    '  to { transform: translate3d(0, 0, 0); }',
    '}',
    '@keyframes agyBackdropFadeIn {',
    '  from { opacity: 0; }',
    '  to { opacity: 1; }',
    '}',
    '[data-agy-swipe-backdrop="1"] {',
    '  isolation: isolate;',
    '  background: transparent !important;',
    '  background-color: transparent !important;',
    '}',
    '.agy-swipe-scrim {',
    '  position: absolute;',
    '  top: 0; right: 0; bottom: 0; left: 0; inset: 0;',
    '  z-index: 0;',
    '  pointer-events: none;',
    '  background: var(--scrim, rgba(0, 0, 0, 0.21));',
    '  opacity: 1;',
    '  contain: strict;',
    '  transform: translate3d(0, 0, 0);',
    '  backface-visibility: hidden;',
    '  -webkit-backface-visibility: hidden;',
    '}',
    '.agy-swipe-scrim[data-agy-swipe-entering="1"] {',
    '  will-change: opacity;',
    '  animation: agyBackdropFadeIn 200ms cubic-bezier(0.22, 1, 0.36, 1) both;',
    '}',
    '.agy-swipe-scrim[data-agy-swipe-active="1"] {',
    '  will-change: opacity;',
    '}',
    '[data-agy-swipe-managed="1"] {',
    '  position: relative;',
    '  z-index: 2;',
    '  isolation: isolate;',
    '  overflow: visible !important;',
    '  transform: translate3d(0, 0, 0);',
    '  opacity: 1;',
    '  contain: layout style;',
    '  backface-visibility: hidden;',
    '  -webkit-backface-visibility: hidden;',
    '}',
    '[data-agy-swipe-managed="1"][data-agy-swipe-active="1"] {',
    '  will-change: transform;',
    '  backface-visibility: hidden;',
    '  -webkit-backface-visibility: hidden;',
    '}',
    '.agy-swipe-card-shield {',
    '  position: absolute;',
    '  left: 0;',
    '  right: 0;',
    '  top: 28px;',
    '  bottom: 0;',
    '  z-index: -1;',
    '  pointer-events: none;',
    '  border-radius: 0 !important;',
    '  border: none !important;',
    '  box-shadow: none !important;',
    '  outline: none !important;',
    '  overflow: visible !important;',
    '  background-color: var(--card, #ffffff);',
    '  opacity: 1;',
    '  transform: translate3d(0, 0, 0);',
    '  backface-visibility: hidden;',
    '  -webkit-backface-visibility: hidden;',
    '}',
    '[data-agy-swipe-managed="1"][data-agy-swipe-active="1"] > .agy-swipe-card-shield {',
    '  will-change: transform;',
    '}',
    'html.dark .agy-swipe-card-shield,',
    'body.theme-dark .agy-swipe-card-shield,',
    'body.dark .agy-swipe-card-shield {',
    '  background-color: var(--card, #1e1f20);',
    '}',
    '@media (min-width: 641px) {',
    '  .agy-cat-modal > .agy-swipe-card-shield,',
    '  .agy-ai-modal > .agy-swipe-card-shield,',
    '  .agy-ga-modal > .agy-swipe-card-shield,',
    '  .agy-remote-modal > .agy-swipe-card-shield,',
    '  .agy-picker-sheet > .agy-swipe-card-shield {',
    '    left: 1px;',
    '    right: 1px;',
    '    bottom: 28px;',
    '  }',
    '}',
    '.agy-sheet-handle {',
    '  display: flex; align-items: center; justify-content: center;',
    '  width: 100%; height: 28px; padding: 6px 0 4px 0;',
    '  border-radius: 28px 28px 0 0;',
    '  flex-shrink: 0; cursor: grab; touch-action: none;',
    '  user-select: none; -webkit-user-select: none;',
    '}',
    '.agy-sheet-handle:active { cursor: grabbing; }',
    '.agy-sheet-handle-pill {',
    '  width: 40px; height: 4px; border-radius: 999px;',
    '  background: var(--border, rgba(128,128,128,0.45));',
    '  transition: background-color 140ms ease, transform 140ms cubic-bezier(0.22, 1, 0.36, 1);',
    '}',
    '.agy-sheet-handle:active .agy-sheet-handle-pill {',
    '  transform: scaleX(1.2);',
    '  background: var(--muted-foreground, rgba(128,128,128,0.72));',
    '}',
    '@media (hover: hover) {',
    '  .agy-sheet-handle:hover .agy-sheet-handle-pill {',
    '    transform: scaleX(1.2);',
    '    background: var(--muted-foreground, rgba(128,128,128,0.72));',
    '  }',
    '}',
    '@media (pointer: coarse) {',
    '  .agy-sheet-handle { min-height: 32px; }',
    '}',
    '@media (prefers-reduced-motion: reduce) {',
    '  .agy-sheet-handle-pill { transition: none !important; }',
    '  .agy-swipe-scrim { animation: none !important; transition: none !important; }',
    '}',
    'html[data-agy-perf="lite"] .agy-swipe-scrim[data-agy-swipe-entering="1"] {',
    '  animation-duration: 90ms;',
    '}',
    'html[data-agy-perf="lite"] .agy-sheet-handle-pill {',
    '  transition: transform 70ms cubic-bezier(0.22, 1, 0.36, 1);',
    '}'
  ].join('\n');
  (doc.head || doc.documentElement).appendChild(style);
}

function installSwipeDismissHelper(global, doc) {
  var activeSheetStack = [];
  global.__agAttachSwipeDismiss = function (backdrop, sheet, onClose, opts) {
    if (!backdrop || !sheet || typeof onClose !== 'function') {
      return { destroy: function () {}, dismissAnimated: function () { if (typeof onClose === 'function') onClose(); } };
    }
    installSwipeSheetStyles(doc);
    var options = opts || {};
    var canDismissFn = typeof options.canDismiss === 'function' ? options.canDismiss : function () { return true; };
    var scrollSelector = options.scrollSelector || '';
    var headerSelector = options.headerSelector || '';

    var destroyed = false;
    var closed = false;
    var stackEntry = { backdrop: backdrop };
    activeSheetStack.push(stackEntry);
    function removeFromStack() {
      var idx = activeSheetStack.indexOf(stackEntry);
      if (idx !== -1) activeSheetStack.splice(idx, 1);
    }
    var tracking = false;
    var activeDrag = false;
    var fromHandle = false;
    var startX = 0;
    var startY = 0;
    var currentDy = 0;
    var cachedHeight = 0;
    var cachedScrollEl = null;
    var crossedThreshold = false;
    var samples = [];
    var dragRafId = 0;
    var shieldColorRafId = 0;
    var pendingDy = null;
    var pendingScrimOpacity = null;
    var hasPaintedDrag = false;
    var enterCleanupTimer = 0;
    var settleCleanupTimer = 0;
    var settleEndListener = null;
    var sheetTouchMoveMode = 0; // 0 = disarmed, 1 = passive, 2 = active
    var mouseDragArmed = false;
    var SHEET_ENTER_MS = 220;
    var SHEET_ENTER_LITE_MS = 90;
    var SHEET_ENTER_EASE = 'cubic-bezier(0.22, 1, 0.36, 1)';
    var SHEET_EXIT_MS = 170;
    var SHEET_EXIT_LITE_MS = 80;
    var SHEET_EXIT_EASE = 'cubic-bezier(0.2, 0.9, 0.3, 1)';
    var SHEET_SPRING_EASE = 'cubic-bezier(0.22, 1, 0.36, 1)';

    function getSheetHeight() {
      if (cachedHeight > 0) return cachedHeight;
      var h = 0;
      try { h = sheet && sheet.offsetHeight ? sheet.offsetHeight : 0; } catch (_) {}
      cachedHeight = Math.max(200, h || 420);
      return cachedHeight;
    }

    function onViewportResize() {
      cachedHeight = 0;
    }

    function armSheetTouchMove(active) {
      var want = active ? 2 : 1;
      if (sheetTouchMoveMode === want) return;
      if (sheetTouchMoveMode !== 0) {
        if (typeof sheet.removeEventListener === 'function') {
          sheet.removeEventListener('touchmove', onTouchMove);
        } else {
          sheetTouchMoveMode = want;
          return;
        }
      }
      sheetTouchMoveMode = want;
      sheet.addEventListener('touchmove', onTouchMove, { passive: !active });
    }

    function disarmSheetTouchMove() {
      if (sheetTouchMoveMode === 0) return;
      if (typeof sheet.removeEventListener === 'function') {
        sheet.removeEventListener('touchmove', onTouchMove);
        sheetTouchMoveMode = 0;
      }
    }

    function armMouseDrag() {
      if (mouseDragArmed) return;
      mouseDragArmed = true;
      doc.addEventListener('mousemove', onMouseMove);
      doc.addEventListener('mouseup', onMouseUp);
    }

    function disarmMouseDrag() {
      if (!mouseDragArmed) return;
      mouseDragArmed = false;
      if (typeof doc.removeEventListener === 'function') {
        doc.removeEventListener('mousemove', onMouseMove);
        doc.removeEventListener('mouseup', onMouseUp);
      }
    }

    function setSchedulerMotion(active, maxMs) {
      try {
        if (global.__agDomScheduler && typeof global.__agDomScheduler.setMotionActive === 'function') {
          global.__agDomScheduler.setMotionActive(active, 'swipe-sheet', maxMs);
        }
      } catch (_) {}
    }

    function isDarkSurface() {
      try {
        var root = doc.documentElement;
        var body = doc.body;
        if (body && body.classList) {
          if (body.classList.contains('theme-light')) return false;
          if (body.classList.contains('theme-dark') || body.classList.contains('dark')) return true;
        }
        if (root && root.classList) {
          if (root.classList.contains('light')) return false;
          if (root.classList.contains('dark')) return true;
        }
      } catch (_) {}
      return false;
    }

    function getBaseScrimAlpha() {
      return isDarkSurface() ? 0.52 : 0.21;
    }

    function getScrimBackground() {
      return 'var(--scrim, rgba(0, 0, 0, ' + getBaseScrimAlpha().toFixed(2) + '))';
    }

    // Dedicated zero-child leaf scrim element: animating opacity on this leaf
    // stays 100% on the GPU compositor without triggering full-subtree custom
    // property style recalculations across the sheet's DOM descendants.
    var scrimEl = null;
    try {
      if (doc && typeof doc.createElement === 'function' && backdrop && typeof backdrop.insertBefore === 'function') {
        scrimEl = doc.createElement('div');
        scrimEl.className = 'agy-swipe-scrim';
        scrimEl.setAttribute('data-agy', 'swipe-scrim');
        scrimEl.setAttribute('aria-hidden', 'true');
        scrimEl.style.background = getScrimBackground();
        scrimEl.style.opacity = '1';
        backdrop.insertBefore(scrimEl, backdrop.firstChild || null);
      }
    } catch (_) {
      scrimEl = null;
    }

    function parseOpaqueColor(raw) {
      if (!raw || typeof raw !== 'string') return '';
      var s = raw.trim();
      if (!s || s === 'transparent') return '';
      if (/^#[0-9a-fA-F]{3}$/.test(s) || /^#[0-9a-fA-F]{6}$/.test(s)) {
        return s;
      }
      if (/^#[0-9a-fA-F]{4}$/.test(s)) {
        return s.charAt(4).toLowerCase() === 'f' ? ('#' + s.slice(1, 4)) : '';
      }
      if (/^#[0-9a-fA-F]{8}$/.test(s)) {
        return s.slice(7).toLowerCase() === 'ff' ? ('#' + s.slice(1, 7)) : '';
      }
      var rgbMatch = s.match(/^rgba?\(\s*([0-9]+(?:\.[0-9]+)?)\s*[,\s]\s*([0-9]+(?:\.[0-9]+)?)\s*[,\s]\s*([0-9]+(?:\.[0-9]+)?)(?:\s*[,\/]\s*([0-9.]+%?))?\s*\)$/i);
      if (rgbMatch) {
        var alphaRaw = rgbMatch[4];
        if (alphaRaw !== undefined && alphaRaw !== '') {
          var alphaNum = alphaRaw.indexOf('%') !== -1
            ? (parseFloat(alphaRaw) / 100)
            : parseFloat(alphaRaw);
          if (!(alphaNum >= 0.999)) return '';
        }
        return 'rgb(' + Math.round(parseFloat(rgbMatch[1])) + ', ' + Math.round(parseFloat(rgbMatch[2])) + ', ' + Math.round(parseFloat(rgbMatch[3])) + ')';
      }
      return '';
    }

    // Zero-tile cc::SolidColorLayer / viz::SolidColorDrawQuad opaque backing behind sheet content
    var cardShieldEl = null;
    try {
      if (doc && typeof doc.createElement === 'function' && sheet && typeof sheet.insertBefore === 'function') {
        cardShieldEl = doc.createElement('div');
        cardShieldEl.className = 'agy-swipe-card-shield';
        cardShieldEl.setAttribute('data-agy', 'swipe-card-shield');
        cardShieldEl.setAttribute('aria-hidden', 'true');
        sheet.insertBefore(cardShieldEl, sheet.firstChild || null);
      }
    } catch (_) {
      cardShieldEl = null;
    }

    function cancelShieldColorRaf() {
      if (shieldColorRafId && typeof global.cancelAnimationFrame === 'function') {
        try { global.cancelAnimationFrame(shieldColorRafId); } catch (_) {}
      }
      shieldColorRafId = 0;
    }

    function syncCardShieldOpaqueColor() {
      if (!cardShieldEl || !cardShieldEl.style) return;
      try {
        if (doc && doc.documentElement && doc.documentElement.getAttribute('data-agy-ambient') === 'true') {
          cardShieldEl.style.backgroundColor = 'transparent';
          return;
        }
      } catch (_) {}
      var resolved = '';
      try {
        if (typeof global.getComputedStyle === 'function') {
          if (sheet && sheet.isConnected) {
            var sheetCs = global.getComputedStyle(sheet);
            if (sheetCs) {
              resolved = parseOpaqueColor(sheetCs.backgroundColor);
            }
          }
          if (!resolved && doc && doc.documentElement) {
            var rootCs = global.getComputedStyle(doc.documentElement);
            if (rootCs && typeof rootCs.getPropertyValue === 'function') {
              resolved = parseOpaqueColor(rootCs.getPropertyValue('--card'));
            }
          }
        }
      } catch (_) {}
      if (!resolved) {
        resolved = isDarkSurface() ? '#1e1f20' : '#ffffff';
      }
      cardShieldEl.style.backgroundColor = resolved;
    }

    syncCardShieldOpaqueColor();
    if (cardShieldEl && sheet && !sheet.isConnected && typeof global.requestAnimationFrame === 'function') {
      shieldColorRafId = global.requestAnimationFrame(function () {
        shieldColorRafId = 0;
        if (!destroyed && !closed) {
          syncCardShieldOpaqueColor();
        }
      });
    }

    var swipeActiveRootFlag = false;
    function setActiveWillChange(active) {
      var want = Boolean(active);
      try {
        if (want) {
          sheet.setAttribute('data-agy-swipe-active', '1');
          if (scrimEl) scrimEl.setAttribute('data-agy-swipe-active', '1');
        } else {
          sheet.removeAttribute('data-agy-swipe-active');
          if (scrimEl) scrimEl.removeAttribute('data-agy-swipe-active');
        }
        if (want !== swipeActiveRootFlag) {
          swipeActiveRootFlag = want;
          var rootEl = doc && doc.documentElement;
          if (rootEl && rootEl.classList) {
            var prevCount = Number(rootEl.__agySwipeActiveCount) || 0;
            var nextCount = Math.max(0, prevCount + (want ? 1 : -1));
            rootEl.__agySwipeActiveCount = nextCount;
            if (nextCount > 0) rootEl.classList.add('agy-swipe-active');
            else rootEl.classList.remove('agy-swipe-active');
          }
        }
      } catch (_) {}
    }

    function cancelDragRaf() {
      if (dragRafId && typeof global.cancelAnimationFrame === 'function') {
        try { global.cancelAnimationFrame(dragRafId); } catch (_) {}
      }
      dragRafId = 0;
    }

    function clearSettleListener() {
      if (settleCleanupTimer) {
        clearTimeout(settleCleanupTimer);
        settleCleanupTimer = 0;
      }
      if (settleEndListener) {
        try { sheet.removeEventListener('transitionend', settleEndListener); } catch (_) {}
        settleEndListener = null;
      }
    }

    var enterEndListener = null;

    function clearBackdropEntering() {
      if (enterCleanupTimer) {
        clearTimeout(enterCleanupTimer);
        enterCleanupTimer = 0;
      }
      if (enterEndListener) {
        try { sheet.removeEventListener('animationend', enterEndListener); } catch (_) {}
        enterEndListener = null;
      }
      try {
        if (scrimEl) scrimEl.removeAttribute('data-agy-swipe-entering');
        if (backdrop && typeof backdrop.removeAttribute === 'function') {
          backdrop.removeAttribute('data-agy-swipe-entering');
        }
      } catch (_) {}
    }

    function clearVisualAttrs() {
      cancelDragRaf();
      cancelShieldColorRaf();
      clearSettleListener();
      clearBackdropEntering();
      setActiveWillChange(false);
      setSchedulerMotion(false);
      try { sheet.removeAttribute('data-agy-swipe-managed'); } catch (_) {}
      try {
        if (cardShieldEl && cardShieldEl.parentNode) {
          cardShieldEl.parentNode.removeChild(cardShieldEl);
        }
      } catch (_) {}
      try {
        if (scrimEl && scrimEl.parentNode) {
          scrimEl.parentNode.removeChild(scrimEl);
        }
      } catch (_) {}
      try {
        if (backdrop && typeof backdrop.removeAttribute === 'function') {
          backdrop.removeAttribute('data-agy-swipe-backdrop');
          backdrop.removeAttribute('data-agy-swipe-entering');
          backdrop.removeAttribute('data-agy-swipe-scrim-transition');
        }
      } catch (_) {}
    }

    try {
      sheet.setAttribute('data-agy-swipe-managed', '1');
      backdrop.setAttribute('data-agy-swipe-backdrop', '1');
    } catch (_) {}

    if (backdrop && backdrop.style) {
      backdrop.style.isolation = 'isolate';
    }
    if (isReducedMotionPreferred(global)) {
      clearBackdropEntering();
      if (scrimEl && scrimEl.style) {
        scrimEl.style.animation = 'none';
        scrimEl.style.opacity = '1';
      }
      sheet.style.animation = 'none';
      sheet.style.transform = 'translate3d(0, 0px, 0)';
    } else {
      var enterMs = isLitePerfMode(global, doc) ? SHEET_ENTER_LITE_MS : SHEET_ENTER_MS;
      setActiveWillChange(true);
      if (scrimEl) {
        try { scrimEl.setAttribute('data-agy-swipe-entering', '1'); } catch (_) {}
      }
      sheet.style.animation = 'agySheetSlideUp ' + enterMs + 'ms ' + SHEET_ENTER_EASE + ' both';
      enterEndListener = function (ev) {
        if (ev && ev.target && ev.target !== sheet) return;
        clearBackdropEntering();
        if (!activeDrag && !closed && !destroyed) {
          sheet.style.animation = 'none';
          sheet.style.transform = 'translate3d(0, 0px, 0)';
          setActiveWillChange(false);
        }
      };
      try { sheet.addEventListener('animationend', enterEndListener); } catch (_) {}
      enterCleanupTimer = setTimeout(enterEndListener, enterMs + 60);
    }

    function pushVelSample(y, now) {
      samples.push({ y: y, t: now });
      var cutoff = now - 85;
      while (samples.length > 2 && samples[0].t < cutoff) {
        samples.shift();
      }
      if (samples.length > 12) {
        samples.splice(0, samples.length - 12);
      }
    }

    function readVelocityY(now) {
      if (samples.length < 2) return 0;
      var last = samples[samples.length - 1];
      if ((now - last.t) > 100) return 0;
      var first = samples[0];
      var dt = last.t - first.t;
      if (dt < 1) return 0;
      return (last.y - first.y) / dt;
    }

    function computeSettleMs(remainingPx, vel) {
      if (isReducedMotionPreferred(global)) return 0;
      if (isLitePerfMode(global, doc)) {
        var liteSpeed = Math.max(2.6, Math.abs(vel) * 1.8);
        return Math.max(55, Math.min(90, Math.round(Math.abs(remainingPx) / liteSpeed)));
      }
      var speed = Math.max(1.15, Math.abs(vel) * 1.35);
      return Math.max(100, Math.min(220, Math.round(Math.abs(remainingPx) / speed)));
    }

    function computeExitMs(remainingPx, vel) {
      if (isReducedMotionPreferred(global)) return 0;
      if (isLitePerfMode(global, doc)) {
        if (currentDy <= 0) return SHEET_EXIT_LITE_MS;
        var liteExitSpeed = Math.max(2.9, Math.abs(vel) * 1.85);
        return Math.max(50, Math.min(SHEET_EXIT_LITE_MS, Math.round(Math.abs(remainingPx) / liteExitSpeed)));
      }
      if (currentDy <= 0) return SHEET_EXIT_MS;
      var speed = Math.max(1.45, Math.abs(vel) * 1.4);
      return Math.max(90, Math.min(SHEET_EXIT_MS, Math.round(Math.abs(remainingPx) / speed)));
    }

    function canDismiss() {
      try {
        return Boolean(canDismissFn());
      } catch (_) {
        return true;
      }
    }

    function normalizeTargetEl(target) {
      if (!target) return null;
      return target.nodeType === 1 ? target : (target.parentElement || null);
    }

    function hasActiveTextSelection() {
      try {
        if (typeof global.getSelection === 'function') {
          var sel = global.getSelection();
          if (sel && String(sel).length > 0) return true;
        }
      } catch (_) {}
      return false;
    }

    function isInteractiveTarget(target) {
      var el = normalizeTargetEl(target);
      if (!el || typeof el.closest !== 'function') return false;
      return Boolean(el.closest('button, input, select, textarea, a, label, [role="button"], [contenteditable="true"], [data-agy-no-swipe-dismiss], .agy-term-copy-pre'));
    }

    function getScrollEl() {
      if (options.scrollEl && sheet.contains(options.scrollEl)) return options.scrollEl;
      return scrollSelector ? sheet.querySelector(scrollSelector) : null;
    }

    function getHeaderEl() {
      if (options.headerEl && sheet.contains(options.headerEl)) return options.headerEl;
      return headerSelector ? sheet.querySelector(headerSelector) : null;
    }

    function getHandleEl() {
      if (options.handleEl && sheet.contains(options.handleEl)) return options.handleEl;
      return sheet.querySelector('.agy-sheet-handle');
    }

    function hasScrolledAncestor(target) {
      var el = normalizeTargetEl(target);
      while (el && el !== sheet) {
        if (el.scrollTop > 1 && el.scrollHeight > el.clientHeight + 1) {
          return true;
        }
        el = el.parentElement;
      }
      return false;
    }

    function cleanup(keepVisualAttrs) {
      removeFromStack();
      if (!keepVisualAttrs) {
        clearVisualAttrs();
      }
      if (destroyed) return;
      destroyed = true;
      disarmSheetTouchMove();
      disarmMouseDrag();
      try {
        sheet.removeEventListener('touchstart', onTouchStart);
        sheet.removeEventListener('touchend', onTouchEnd);
        sheet.removeEventListener('touchcancel', onTouchCancel);
        sheet.removeEventListener('mousedown', onMouseDown);
      } catch (_) {}
      try { doc.removeEventListener('keydown', onKeyDown); } catch (_) {}
      try {
        if (typeof global.removeEventListener === 'function') {
          global.removeEventListener('resize', onViewportResize);
          global.removeEventListener('orientationchange', onViewportResize);
        }
      } catch (_) {}
    }

    function flushDragFrame() {
      dragRafId = 0;
      if (pendingDy === null) return;
      var dyVal = pendingDy;
      var opVal = pendingScrimOpacity;
      pendingDy = null;
      pendingScrimOpacity = null;
      sheet.style.transform = 'translate3d(0, ' + dyVal.toFixed(1) + 'px, 0)';
      if (scrimEl && scrimEl.style && opVal !== null) {
        scrimEl.style.opacity = opVal.toFixed(3);
      }
      hasPaintedDrag = true;
    }

    function scheduleDragFrame(dyVal, scrimOpacity) {
      pendingDy = dyVal;
      pendingScrimOpacity = scrimOpacity;
      if (!hasPaintedDrag) {
        flushDragFrame();
        return;
      }
      if (typeof global.requestAnimationFrame === 'function') {
        if (!dragRafId) {
          dragRafId = global.requestAnimationFrame(flushDragFrame);
        }
      } else {
        flushDragFrame();
      }
    }

    function dismissAnimated(releaseVelY) {
      if (closed) return;
      closed = true;
      cancelDragRaf();
      clearSettleListener();
      cleanup(true);
      sheet.style.animation = 'none';
      clearBackdropEntering();
      if (isReducedMotionPreferred(global)) {
        sheet.style.transition = 'none';
        if (scrimEl && scrimEl.style) {
          scrimEl.style.transition = 'none';
          scrimEl.style.opacity = '0';
        }
        clearVisualAttrs();
        try { onClose(); } catch (_) {}
        return;
      }
      setActiveWillChange(true);
      var h = getSheetHeight();
      var remaining = Math.max(60, h - Math.max(0, currentDy));
      var dur = computeExitMs(remaining, typeof releaseVelY === 'number' ? releaseVelY : 0.9);
      setSchedulerMotion(true, dur + 60);
      // Pin current offset and force a reflow ONLY if we haven't already painted a drag frame
      // (programmatic/early dismisses interpolate smoothly without stalling active swipe releases).
      if (!hasPaintedDrag) {
        sheet.style.transition = 'none';
        sheet.style.transform = 'translate3d(0, ' + Math.max(0, currentDy).toFixed(1) + 'px, 0)';
        try { void sheet.offsetHeight; } catch (_) {}
      }
      if (scrimEl && scrimEl.style) {
        scrimEl.style.transition = 'opacity ' + dur + 'ms ' + SHEET_EXIT_EASE;
        scrimEl.style.opacity = '0';
      }
      sheet.style.transition = 'transform ' + dur + 'ms ' + SHEET_EXIT_EASE;
      sheet.style.transform = 'translate3d(0, 100%, 0)';
      var done = false;
      function finishDismiss() {
        if (done) return;
        done = true;
        clearSettleListener();
        clearVisualAttrs();
        try { onClose(); } catch (_) {}
      }
      settleEndListener = function (ev) {
        if (ev && ev.target !== sheet) return;
        if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
        finishDismiss();
      };
      try { sheet.addEventListener('transitionend', settleEndListener); } catch (_) {}
      settleCleanupTimer = setTimeout(finishDismiss, dur + 40);
    }

    function springBack(releaseVelY) {
      clearSettleListener();
      sheet.style.animation = 'none';
      clearBackdropEntering();
      if (isReducedMotionPreferred(global)) {
        sheet.style.transition = 'none';
        if (scrimEl && scrimEl.style) {
          scrimEl.style.transition = 'none';
          scrimEl.style.opacity = '1';
        }
        sheet.style.transform = 'translate3d(0, 0px, 0)';
        setActiveWillChange(false);
        setSchedulerMotion(false);
        currentDy = 0;
        return;
      }
      var dur = computeSettleMs(Math.max(80, Math.abs(currentDy)), typeof releaseVelY === 'number' ? releaseVelY : 0.45);
      setActiveWillChange(true);
      setSchedulerMotion(true, dur + 40);
      sheet.style.transition = 'transform ' + dur + 'ms ' + SHEET_SPRING_EASE;
      if (scrimEl && scrimEl.style) {
        scrimEl.style.transition = 'opacity ' + dur + 'ms ' + SHEET_SPRING_EASE;
        scrimEl.style.opacity = '1';
      }
      sheet.style.transform = 'translate3d(0, 0px, 0)';
      currentDy = 0;
      var done = false;
      function finishSpring() {
        if (done) return;
        done = true;
        clearSettleListener();
        if (!activeDrag && !closed) {
          sheet.style.transition = 'none';
          sheet.style.transform = 'translate3d(0, 0px, 0)';
          setActiveWillChange(false);
          setSchedulerMotion(false);
        }
      }
      settleEndListener = function (ev) {
        if (ev && ev.target !== sheet) return;
        if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
        finishSpring();
      };
      try { sheet.addEventListener('transitionend', settleEndListener); } catch (_) {}
      settleCleanupTimer = setTimeout(finishSpring, dur + 40);
    }

    function beginTracking(clientX, clientY, target, isMouse) {
      if (destroyed || closed) return false;
      var handleEl = getHandleEl();
      var headerEl = getHeaderEl();
      var scrollEl = getScrollEl();

      var onHandle = Boolean(handleEl && (target === handleEl || handleEl.contains(target)));
      var onHeader = Boolean(headerEl && (target === headerEl || headerEl.contains(target)));

      if (onHandle) {
        fromHandle = true;
      } else if (onHeader) {
        if (isInteractiveTarget(target)) return false;
        fromHandle = true;
      } else {
        if (isMouse || isInteractiveTarget(target) || hasActiveTextSelection()) return false;
        if (scrollEl && scrollEl.scrollTop > 1) return false;
        if (hasScrolledAncestor(target)) return false;
        fromHandle = false;
      }

      // Defer offsetHeight read until drag actually locks (zero forced layout on taps/scrolls).
      cachedScrollEl = scrollEl;
      cancelDragRaf();
      pendingDy = null;
      pendingScrimOpacity = null;
      hasPaintedDrag = false;

      tracking = true;
      activeDrag = fromHandle;
      startX = clientX;
      startY = clientY;
      currentDy = 0;
      crossedThreshold = false;
      samples = [];
      pushVelSample(clientY, agyNowMs());
      if (activeDrag) {
        getSheetHeight();
        clearSettleListener();
        setActiveWillChange(true);
        setSchedulerMotion(true, 2000);
        sheet.style.animation = 'none';
        sheet.style.transition = 'none';
        clearBackdropEntering();
        if (scrimEl && scrimEl.style) {
          scrimEl.style.animation = 'none';
          scrimEl.style.transition = 'none';
        }
      }
      return true;
    }

    function updateTracking(clientX, clientY, ev, isPassiveEv) {
      if (!tracking || destroyed || closed) return;
      var dx = clientX - startX;
      var dy = clientY - startY;

      if (!activeDrag) {
        if (ev && ev.cancelable === false) {
          tracking = false;
          disarmSheetTouchMove();
          return;
        }
        if (hasActiveTextSelection()) {
          tracking = false;
          disarmSheetTouchMove();
          return;
        }
        if ((cachedScrollEl && cachedScrollEl.scrollTop > 1) || hasScrolledAncestor(ev && ev.target)) {
          tracking = false;
          disarmSheetTouchMove();
          return;
        }
        if (dy > 6 && dy > Math.abs(dx) * 1.25) {
          getSheetHeight();
          activeDrag = true;
          armSheetTouchMove(true);
          clearSettleListener();
          startY = clientY;
          dy = 0;
          setActiveWillChange(true);
          setSchedulerMotion(true, 2000);
          sheet.style.animation = 'none';
          sheet.style.transition = 'none';
          clearBackdropEntering();
          if (scrimEl && scrimEl.style) {
            scrimEl.style.animation = 'none';
            scrimEl.style.transition = 'none';
          }
          samples = [];
          pushVelSample(clientY, agyNowMs());
        } else if (dy < -8 || Math.abs(dx) > 10) {
          tracking = false;
          disarmSheetTouchMove();
          return;
        } else {
          return;
        }
      }

      if (!isPassiveEv && ev && ev.cancelable) {
        ev.preventDefault();
      }
      pushVelSample(clientY, agyNowMs());

      var effectiveDy;
      if (dy < 0) {
        // Smooth upward rubber-band damping
        effectiveDy = -32 * agyTanh(Math.abs(dy) / 110);
      } else if (canDismiss()) {
        effectiveDy = dy;
      } else {
        effectiveDy = 32 * agyTanh(dy / 110);
      }
      currentDy = effectiveDy;

      var h = getSheetHeight();
      var positiveDy = Math.max(0, effectiveDy);
      var progress = Math.min(1, positiveDy / h);
      // Scrub leaf scrim smoothly from 1.0 -> 0.25 (zero sheet subtree style invalidation)
      var scrimScale = 1 - progress * 0.75;
      scheduleDragFrame(effectiveDy, scrimScale);

      var threshold = Math.min(80, h * 0.24);
      if (!crossedThreshold && canDismiss() && positiveDy >= threshold) {
        crossedThreshold = true;
        if (typeof triggerTouchHaptic === 'function') {
          triggerTouchHaptic('clock_tick');
        }
      }
    }

    function finishTracking(isCancel) {
      if (!tracking) return;
      tracking = false;
      if (!activeDrag) return;
      activeDrag = false;
      cancelDragRaf();
      if (pendingDy !== null) {
        var needsReflow = !hasPaintedDrag;
        flushDragFrame();
        if (needsReflow) {
          try { void sheet.offsetHeight; } catch (_) {}
        }
      }

      var velY = readVelocityY(agyNowMs());
      var h = getSheetHeight();
      var canceledByUpFling = velY <= -0.36;
      var shouldDismiss = !isCancel && !canceledByUpFling && canDismiss() && (
        currentDy > 80 ||
        currentDy > h * 0.24 ||
        (velY > 0.36 && currentDy > 18)
      );
      if (shouldDismiss) {
        if (typeof triggerTouchHaptic === 'function') {
          triggerTouchHaptic('light');
        }
        dismissAnimated(velY);
      } else {
        springBack(velY);
      }
    }

    function onTouchStart(ev) {
      if (!ev.touches || ev.touches.length !== 1) {
        if (tracking) finishTracking(true);
        disarmSheetTouchMove();
        return;
      }
      if (beginTracking(ev.touches[0].clientX, ev.touches[0].clientY, ev.target, false)) {
        // Handle/header drag locks immediately; body touch probes passively so scrolling stays on GPU compositor.
        armSheetTouchMove(Boolean(fromHandle));
      } else {
        disarmSheetTouchMove();
      }
    }

    function onTouchMove(ev) {
      if (!tracking || !ev.touches || ev.touches.length !== 1) {
        if (!tracking) disarmSheetTouchMove();
        return;
      }
      var isPassiveEv = (sheetTouchMoveMode === 1);
      updateTracking(ev.touches[0].clientX, ev.touches[0].clientY, ev, isPassiveEv);
    }

    function onTouchEnd() {
      finishTracking(false);
      disarmSheetTouchMove();
    }

    function onTouchCancel() {
      finishTracking(true);
      disarmSheetTouchMove();
    }

    function onMouseDown(ev) {
      if (ev.button !== 0) return;
      if (beginTracking(ev.clientX, ev.clientY, ev.target, true)) {
        armMouseDrag();
        ev.preventDefault();
      }
    }

    function onMouseMove(ev) {
      if (!tracking) {
        disarmMouseDrag();
        return;
      }
      updateTracking(ev.clientX, ev.clientY, ev, false);
    }

    function onMouseUp() {
      finishTracking(false);
      disarmMouseDrag();
    }

    function onKeyDown(ev) {
      if (ev.key === 'Escape' && !destroyed && !closed) {
        if (!doc.body.contains(backdrop)) {
          cleanup();
          return;
        }
        while (activeSheetStack.length > 0 && !doc.body.contains(activeSheetStack[activeSheetStack.length - 1].backdrop)) {
          activeSheetStack.pop();
        }
        if (activeSheetStack.length > 0 && activeSheetStack[activeSheetStack.length - 1] !== stackEntry) {
          return;
        }
        if (canDismiss()) {
          ev.preventDefault();
          ev.stopPropagation();
          if (typeof ev.stopImmediatePropagation === 'function') {
            ev.stopImmediatePropagation();
          }
          dismissAnimated(0.9);
        }
      }
    }

    sheet.addEventListener('touchstart', onTouchStart, { passive: true });
    sheet.addEventListener('touchend', onTouchEnd, { passive: true });
    sheet.addEventListener('touchcancel', onTouchCancel, { passive: true });
    sheet.addEventListener('mousedown', onMouseDown);
    doc.addEventListener('keydown', onKeyDown);
    if (typeof global.addEventListener === 'function') {
      global.addEventListener('resize', onViewportResize, { passive: true });
      global.addEventListener('orientationchange', onViewportResize, { passive: true });
    }

    return {
      destroy: function () { cleanup(false); },
      dismissAnimated: dismissAnimated
    };
  };
}

function installAndroidBackHandler(global, doc) {
  global.__agHandleAndroidBack = function () {
    try {
      // 0. Close any open custom option picker bottom sheet first
      var pickerBackdrop = doc.querySelector('.agy-picker-backdrop');
      if (pickerBackdrop) {
        if (typeof global.__agCloseOptionPicker === 'function') {
          global.__agCloseOptionPicker();
          return true;
        }
        pickerBackdrop.remove();
        return true;
      }

      // 0b. Close open Catalogue filter bottom sheet before closing the Catalogue modal
      var catFilterBackdrop = doc.querySelector('.agy-cat-filter-backdrop');
      if (catFilterBackdrop) {
        if (global.__agCatalogue && typeof global.__agCatalogue.closeFilterSheet === 'function') {
          global.__agCatalogue.closeFilterSheet();
          return true;
        }
        catFilterBackdrop.remove();
        return true;
      }

      // 1. Close full-screen QR scanner overlay before closing Remote Desktop modal
      var scannerOverlay = doc.querySelector('.agy-remote-scanner-overlay');
      if (scannerOverlay) {
        if (global.__agRemoteDesktop && typeof global.__agRemoteDesktop.closeScanner === 'function') {
          global.__agRemoteDesktop.closeScanner();
          return true;
        }
        scannerOverlay.remove();
        return true;
      }

      // 1b. Close Remote Desktop, Google Accounts, Skills & Plugins Catalogue, or AI Models modal if open
      var remoteBackdrop = doc.querySelector('.agy-remote-backdrop');
      if (remoteBackdrop) {
        if (global.__agRemoteDesktop && typeof global.__agRemoteDesktop.closeModal === 'function') {
          global.__agRemoteDesktop.closeModal();
          return true;
        }
        remoteBackdrop.remove();
        return true;
      }

      var gaBackdrop = doc.querySelector('.agy-ga-backdrop');
      if (gaBackdrop) {
        if (global.__agGoogleAccounts && typeof global.__agGoogleAccounts.closeModal === 'function') {
          global.__agGoogleAccounts.closeModal();
          return true;
        }
        gaBackdrop.remove();
        return true;
      }

      var catBackdrop = doc.querySelector('.agy-cat-backdrop');
      if (catBackdrop) {
        if (global.__agCatalogue && typeof global.__agCatalogue.closeModal === 'function') {
          global.__agCatalogue.closeModal();
          return true;
        }
        catBackdrop.remove();
        return true;
      }

      var aiBackdrop = doc.querySelector('.agy-ai-backdrop');
      if (aiBackdrop) {
        var aiApi = global.__agAiModels || global.__agAiModelsMenu;
        if (aiApi && typeof aiApi.closeModal === 'function') {
          aiApi.closeModal();
          return true;
        }
        aiBackdrop.remove();
        return true;
      }

      // 2. Close open Settings navigation drawer, responsive sidebar drawer, or right side-panel popover if open
      if (global.__agGeminiSidebarHooks &&
          typeof global.__agGeminiSidebarHooks.triggerSettingsBackdropClose === 'function' &&
          global.__agGeminiSidebarHooks.triggerSettingsBackdropClose(doc)) {
        return true;
      }
      var settingsMenuBackdrop = doc.querySelector(
        '[data-testid="settings-menu-backdrop"], .agy-gem-settings-backdrop, .settings-modal-container div.inset-0.z-40, .agy-gem-settings-shell > div.inset-0.z-40'
      );
      if (settingsMenuBackdrop) {
        settingsMenuBackdrop.click();
        return true;
      }

      var sidebarBackdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
      if (sidebarBackdrop) {
        var sbPointerEvents = sidebarBackdrop.style ? sidebarBackdrop.style.pointerEvents : '';
        if (sbPointerEvents !== 'auto' && global.getComputedStyle) {
          try { sbPointerEvents = global.getComputedStyle(sidebarBackdrop).pointerEvents; } catch (_) {}
        }
        var sbDrawer = sidebarBackdrop.nextElementSibling;
        var sbAriaOpen = Boolean(sbDrawer && sbDrawer.getAttribute && sbDrawer.getAttribute('aria-hidden') === 'false');
        if (sbPointerEvents === 'auto' || sbAriaOpen) {
          sidebarBackdrop.click();
          return true;
        }
      }

      var sidePanelWrap = doc.querySelector('[data-testid="side-panel-popover"]');
      if (sidePanelWrap) {
        var sidePanelBackdrop = sidePanelWrap.querySelector('[data-testid="side-panel-popover-backdrop"]') ||
          (sidePanelWrap.children && sidePanelWrap.children[0]) || null;
        var sidePanelDrawer = (sidePanelBackdrop && sidePanelBackdrop.nextElementSibling) ||
          (sidePanelWrap.children && sidePanelWrap.children[1]) || null;
        var sidePanelMain = sidePanelWrap.previousElementSibling;
        var spOverlaid = Boolean(sidePanelMain && sidePanelMain.getAttribute && sidePanelMain.getAttribute('data-split-overlaid') === 'true');
        var spVisOpen = Boolean(sidePanelDrawer && sidePanelDrawer.style && sidePanelDrawer.style.visibility === 'visible');
        var spPointerEvents = sidePanelBackdrop && sidePanelBackdrop.style ? sidePanelBackdrop.style.pointerEvents : '';
        if (spPointerEvents !== 'auto' && sidePanelBackdrop && global.getComputedStyle) {
          try { spPointerEvents = global.getComputedStyle(sidePanelBackdrop).pointerEvents; } catch (_) {}
        }
        if (sidePanelBackdrop && (spOverlaid || spVisOpen || spPointerEvents === 'auto')) {
          if (global.__agGeminiSidebarHooks && typeof global.__agGeminiSidebarHooks.triggerRightCloseAnim === 'function') {
            try { global.__agGeminiSidebarHooks.triggerRightCloseAnim(doc); } catch (_) {}
          }
          sidePanelBackdrop.click();
          return true;
        }
      }

      // 3. Close any open Radix / Base UI / standard dialog or popover
      var openDialogs = doc.querySelectorAll(
        '[role="dialog"][data-state="open"], [role="dialog"][data-open], [role="alertdialog"][data-state="open"], [role="alertdialog"][data-open], [role="menu"][data-open], [data-radix-popper-content-wrapper]'
      );
      if (openDialogs && openDialogs.length > 0) {
        doc.dispatchEvent(new KeyboardEvent('keydown', {
          key: 'Escape',
          code: 'Escape',
          keyCode: 27,
          which: 27,
          bubbles: true,
          cancelable: true
        }));
        return true;
      }

      // 4. Blur active input if focused
      if (doc.activeElement && isEditableInputTarget(doc.activeElement)) {
        doc.activeElement.blur();
        return true;
      }
    } catch (_) {}
    return false;
  };
}

function installMobileLayoutStyles(doc) {
  if (doc.querySelector('style[data-agy="mobile-layout-fixes"]')) return;
  var style = doc.createElement('style');
  style.setAttribute('data-agy', 'mobile-layout-fixes');
  style.textContent = [
    '.entrance-auth-panel {',
    '  width: 100% !important;',
    '  max-width: 100vw !important;',
    '  padding-left: 20px !important;',
    '  padding-right: 20px !important;',
    '  box-sizing: border-box !important;',
    '}',
    '.entrance-auth-panel > div {',
    '  width: 100% !important;',
    '  max-width: min(440px, calc(100vw - 40px)) !important;',
    '  box-sizing: border-box !important;',
    '  margin-left: auto !important;',
    '  margin-right: auto !important;',
    '}',
    '.entrance-auth-panel button {',
    '  max-width: 100% !important;',
    '  box-sizing: border-box !important;',
    '}',
    '@media (max-width: 540px) {',
    '  [class*="w-[480px]"] {',
    '    width: min(100%, calc(100vw - 40px)) !important;',
    '    max-width: min(440px, calc(100vw - 40px)) !important;',
    '    box-sizing: border-box !important;',
    '    margin-left: auto !important;',
    '    margin-right: auto !important;',
    '  }',
    '  [role="radiogroup"].flex.gap-6 {',
    '    flex-wrap: wrap !important;',
    '    padding-left: 20px !important;',
    '    padding-right: 20px !important;',
    '    gap: 12px !important;',
    '    box-sizing: border-box !important;',
    '  }',
    '  [role="radiogroup"] > button.w-60 {',
    '    width: min(100%, 340px) !important;',
    '  }',
    '}',
    '@media (max-width: 640px) {',
    '  .agy-card > div.flex.justify-between,',
    '  .agy-card > div > div.flex.justify-between {',
    '    flex-wrap: wrap !important;',
    '    row-gap: 8px !important;',
    '    column-gap: 12px !important;',
    '  }',
    '  .agy-card > div.flex.justify-between > div.flex-1,',
    '  .agy-card > div > div.flex.justify-between > div.flex-1 {',
    '    flex: 1 1 136px !important;',
    '    min-width: 0 !important;',
    '  }',
    '  .agy-card > div.flex.justify-between > div.shrink-0,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 {',
    '    max-width: 100% !important;',
    '  }',
    '  .agy-card > div.flex.justify-between > div.shrink-0 .invisible,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 .invisible {',
    '    display: none !important;',
    '  }',
    '  .agy-card > div.flex.justify-between > div.shrink-0 button,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 button,',
    '  .agy-card > div.flex.justify-between > div.shrink-0 [role="combobox"],',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 [role="combobox"],',
    '  .agy-card > div.flex.justify-between > div.shrink-0 select,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 select,',
    '  .agy-card > div.flex.justify-between > div.shrink-0 input,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 input {',
    '    max-width: 100% !important;',
    '  }',
    '}',
    '@media (max-width: 520px) {',
    '  [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] {',
    '    width: 100vw !important;',
    '    min-width: 100vw !important;',
    '    max-width: 100vw !important;',
    '  }',
    '  [data-testid="settings-menu-drawer"],',
    '  .agy-gem-settings-drawer,',
    '  .settings-modal-container div.surface-opaque.z-50,',
    '  .agy-gem-settings-shell > div.surface-opaque.z-50,',
    '  [data-testid="side-panel-popover"] > div:nth-child(2) {',
    '    width: 100% !important;',
    '    min-width: 100% !important;',
    '    max-width: 100% !important;',
    '  }',
    '  [data-testid="side-panel-popover-content"] {',
    '    width: 100% !important;',
    '  }',
    '}',
    '@media (min-width: 521px) {',
    '  html[data-agy-desktop-mode="true"][data-agy-narrow="true"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] {',
    '    width: min(320px, 84vw) !important;',
    '    min-width: min(280px, 84vw) !important;',
    '    max-width: 84vw !important;',
    '  }',
    '}',
    'html[data-agy-desktop-mode="true"][data-agy-narrow="true"] .agy-shell {',
    '  overflow-x: clip !important;',
    '}',
    'html[data-agy-desktop-mode="true"][data-agy-narrow="true"] .agy-shell header,',
    'html[data-agy-desktop-mode="true"][data-agy-narrow="true"] .agy-shell main {',
    '  min-width: 0 !important;',
    '  max-width: 100% !important;',
    '}',
    '@supports not (color: color-mix(in srgb, red, red)) {',
    '  :root, :host {',
    '    --color-overlay-default: rgba(0, 0, 0, 0.5);',
    '  }',
    '}'
  ].join('\n');
  (doc.head || doc.documentElement).appendChild(style);
}

function installMobileUx(global, doc) {
  try {
    installMobileLayoutStyles(doc);
    installSwipeDismissHelper(global, doc);
    installAndroidBackHandler(global, doc);
  } catch (e) {}
}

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
    '[data-agy-swipe-backdrop="1"]::before {',
    '  content: "";',
    '  position: absolute;',
    '  top: 0; right: 0; bottom: 0; left: 0; inset: 0;',
    '  z-index: -1;',
    '  pointer-events: none;',
    '  background: var(--agy-swipe-scrim, var(--scrim, rgba(0, 0, 0, 0.21)));',
    '  opacity: var(--agy-swipe-scrim-opacity, 1);',
    '  transform: translate3d(0, 0, 0);',
    '}',
    '[data-agy-swipe-backdrop="1"][data-agy-swipe-entering="1"]::before {',
    '  animation: agyBackdropFadeIn 220ms cubic-bezier(0.2, 0, 0, 1) both;',
    '}',
    '[data-agy-swipe-backdrop="1"][data-agy-swipe-scrim-transition="1"]::before {',
    '  transition: opacity var(--agy-swipe-scrim-dur, 200ms) var(--agy-swipe-scrim-ease, cubic-bezier(0.2, 0, 0, 1));',
    '}',
    '[data-agy-swipe-managed="1"] {',
    '  transform: translate3d(0, 0, 0);',
    '  opacity: 1;',
    '  backface-visibility: hidden;',
    '  -webkit-backface-visibility: hidden;',
    '}',
    '.agy-sheet-handle {',
    '  display: flex; align-items: center; justify-content: center;',
    '  width: 100%; height: 28px; padding: 6px 0 4px 0;',
    '  flex-shrink: 0; cursor: grab; touch-action: none;',
    '  user-select: none; -webkit-user-select: none;',
    '}',
    '.agy-sheet-handle:active { cursor: grabbing; }',
    '.agy-sheet-handle-pill {',
    '  width: 40px; height: 4px; border-radius: 999px;',
    '  background: var(--border, rgba(128,128,128,0.45));',
    '  transition: background 150ms ease, width 150ms cubic-bezier(0.2, 0, 0, 1);',
    '}',
    '.agy-sheet-handle:active .agy-sheet-handle-pill {',
    '  width: 48px;',
    '  background: var(--muted-foreground, rgba(128,128,128,0.72));',
    '}',
    '@media (hover: hover) {',
    '  .agy-sheet-handle:hover .agy-sheet-handle-pill {',
    '    width: 48px;',
    '    background: var(--muted-foreground, rgba(128,128,128,0.72));',
    '  }',
    '}',
    '@media (pointer: coarse) {',
    '  .agy-sheet-handle { min-height: 32px; }',
    '}',
    '@media (prefers-reduced-motion: reduce) {',
    '  .agy-sheet-handle-pill { transition: none !important; }',
    '  [data-agy-swipe-backdrop="1"]::before { animation: none !important; transition: none !important; }',
    '}'
  ].join('\n');
  (doc.head || doc.documentElement).appendChild(style);
}

function installSwipeDismissHelper(global, doc) {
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
    var tracking = false;
    var activeDrag = false;
    var fromHandle = false;
    var startX = 0;
    var startY = 0;
    var currentDy = 0;
    var crossedThreshold = false;
    var samples = [];
    var SHEET_ENTER_MS = 330;
    var SHEET_ENTER_EASE = 'cubic-bezier(0.2, 0, 0, 1)';
    var SHEET_EXIT_MS = 200;
    var SHEET_EXIT_EASE = 'cubic-bezier(0.3, 0, 0.8, 0.15)';
    var SHEET_SPRING_EASE = 'cubic-bezier(0.2, 0, 0, 1)';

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

    function setBackdropVar(name, val) {
      try {
        if (backdrop && backdrop.style && typeof backdrop.style.setProperty === 'function') {
          backdrop.style.setProperty(name, String(val));
        }
      } catch (_) {}
    }

    function clearBackdropEntering() {
      try {
        if (backdrop && typeof backdrop.removeAttribute === 'function') {
          backdrop.removeAttribute('data-agy-swipe-entering');
        }
      } catch (_) {}
    }

    function clearVisualAttrs() {
      try { sheet.removeAttribute('data-agy-swipe-managed'); } catch (_) {}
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
    setBackdropVar('--agy-swipe-scrim', getScrimBackground());
    setBackdropVar('--agy-swipe-scrim-opacity', '1');
    if (isReducedMotionPreferred(global)) {
      clearBackdropEntering();
      if (backdrop && backdrop.style) backdrop.style.animation = 'none';
      sheet.style.animation = 'none';
      sheet.style.transform = 'translate3d(0, 0, 0)';
    } else {
      try { backdrop.setAttribute('data-agy-swipe-entering', '1'); } catch (_) {}
      sheet.style.animation = 'agySheetSlideUp ' + SHEET_ENTER_MS + 'ms ' + SHEET_ENTER_EASE + ' both';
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
      var speed = Math.max(0.75, Math.abs(vel) * 1.15);
      return Math.max(160, Math.min(350, Math.round(Math.abs(remainingPx) / speed)));
    }

    function computeExitMs(remainingPx, vel) {
      if (isReducedMotionPreferred(global)) return 0;
      if (currentDy <= 0) return SHEET_EXIT_MS;
      var speed = Math.max(1.1, Math.abs(vel) * 1.25);
      return Math.max(120, Math.min(SHEET_EXIT_MS, Math.round(Math.abs(remainingPx) / speed)));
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
      if (!keepVisualAttrs) {
        clearVisualAttrs();
      }
      if (destroyed) return;
      destroyed = true;
      sheet.removeEventListener('touchstart', onTouchStart);
      sheet.removeEventListener('touchmove', onTouchMove);
      sheet.removeEventListener('touchend', onTouchEnd);
      sheet.removeEventListener('touchcancel', onTouchCancel);
      sheet.removeEventListener('mousedown', onMouseDown);
      doc.removeEventListener('mousemove', onMouseMove);
      doc.removeEventListener('mouseup', onMouseUp);
      doc.removeEventListener('keydown', onKeyDown);
    }

    function dismissAnimated(releaseVelY) {
      if (closed) return;
      closed = true;
      cleanup(true);
      sheet.style.animation = 'none';
      clearBackdropEntering();
      if (isReducedMotionPreferred(global)) {
        sheet.style.transition = 'none';
        try { backdrop.removeAttribute('data-agy-swipe-scrim-transition'); } catch (_) {}
        setBackdropVar('--agy-swipe-scrim-opacity', '0');
        clearVisualAttrs();
        try { onClose(); } catch (_) {}
        return;
      }
      var h = Math.max(200, sheet.offsetHeight || 420);
      var remaining = Math.max(60, h - Math.max(0, currentDy));
      var dur = computeExitMs(remaining, typeof releaseVelY === 'number' ? releaseVelY : 0.9);
      setBackdropVar('--agy-swipe-scrim-dur', dur + 'ms');
      setBackdropVar('--agy-swipe-scrim-ease', SHEET_EXIT_EASE);
      try { backdrop.setAttribute('data-agy-swipe-scrim-transition', '1'); } catch (_) {}
      try { void backdrop.offsetWidth; } catch (_) {}
      setBackdropVar('--agy-swipe-scrim-opacity', '0');
      sheet.style.transition = 'transform ' + dur + 'ms ' + SHEET_EXIT_EASE;
      sheet.style.transform = 'translate3d(0, 100%, 0)';
      setTimeout(function () {
        clearVisualAttrs();
        try { onClose(); } catch (_) {}
      }, dur);
    }

    function springBack(releaseVelY) {
      sheet.style.animation = 'none';
      clearBackdropEntering();
      if (isReducedMotionPreferred(global)) {
        sheet.style.transition = 'none';
        try { backdrop.removeAttribute('data-agy-swipe-scrim-transition'); } catch (_) {}
      } else {
        var dur = computeSettleMs(Math.max(80, Math.abs(currentDy)), typeof releaseVelY === 'number' ? releaseVelY : 0.45);
        sheet.style.transition = 'transform ' + dur + 'ms ' + SHEET_SPRING_EASE;
        setBackdropVar('--agy-swipe-scrim-dur', dur + 'ms');
        setBackdropVar('--agy-swipe-scrim-ease', SHEET_SPRING_EASE);
        try { backdrop.setAttribute('data-agy-swipe-scrim-transition', '1'); } catch (_) {}
      }
      sheet.style.transform = 'translate3d(0, 0px, 0)';
      setBackdropVar('--agy-swipe-scrim-opacity', '1');
      currentDy = 0;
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
        if (hasScrolledAncestor(target)) return false;
        if (scrollEl && scrollEl.scrollTop > 1) return false;
        fromHandle = false;
      }

      tracking = true;
      activeDrag = fromHandle;
      startX = clientX;
      startY = clientY;
      currentDy = 0;
      crossedThreshold = false;
      samples = [];
      pushVelSample(clientY, agyNowMs());
      if (activeDrag) {
        sheet.style.animation = 'none';
        sheet.style.transition = 'none';
        clearBackdropEntering();
        try { backdrop.removeAttribute('data-agy-swipe-scrim-transition'); } catch (_) {}
      }
      return true;
    }

    function updateTracking(clientX, clientY, ev) {
      if (!tracking || destroyed || closed) return;
      var dx = clientX - startX;
      var dy = clientY - startY;

      if (!activeDrag) {
        if (hasActiveTextSelection()) {
          tracking = false;
          return;
        }
        var scrollEl = getScrollEl();
        if (hasScrolledAncestor(ev && ev.target) || (scrollEl && scrollEl.scrollTop > 1)) {
          tracking = false;
          return;
        }
        if (dy > 8 && dy > Math.abs(dx) * 1.25) {
          activeDrag = true;
          startY = clientY;
          dy = 0;
          sheet.style.animation = 'none';
          sheet.style.transition = 'none';
          clearBackdropEntering();
          try { backdrop.removeAttribute('data-agy-swipe-scrim-transition'); } catch (_) {}
          samples = [];
          pushVelSample(clientY, agyNowMs());
        } else if (dy < -8 || Math.abs(dx) > 10) {
          tracking = false;
          return;
        } else {
          return;
        }
      }

      if (ev && ev.cancelable) {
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
      sheet.style.transform = 'translate3d(0, ' + effectiveDy.toFixed(1) + 'px, 0)';

      var h = Math.max(200, sheet.offsetHeight || 420);
      var positiveDy = Math.max(0, effectiveDy);
      var progress = Math.min(1, positiveDy / h);
      // Scrub backdrop scrim smoothly from 1.0 -> 0.25 (scrim pseudo-element ONLY; sheet stays 100% opaque)
      var scrimScale = 1 - progress * 0.75;
      setBackdropVar('--agy-swipe-scrim-opacity', scrimScale.toFixed(3));

      var threshold = Math.min(96, h * 0.28);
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

      var velY = readVelocityY(agyNowMs());
      var h = Math.max(200, sheet.offsetHeight || 420);
      var shouldDismiss = !isCancel && canDismiss() && (
        currentDy > 96 ||
        currentDy > h * 0.28 ||
        (velY > 0.45 && currentDy > 20)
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
      if (!ev.touches || ev.touches.length !== 1) return;
      beginTracking(ev.touches[0].clientX, ev.touches[0].clientY, ev.target, false);
    }

    function onTouchMove(ev) {
      if (!tracking || !ev.touches || ev.touches.length !== 1) return;
      updateTracking(ev.touches[0].clientX, ev.touches[0].clientY, ev);
    }

    function onTouchEnd() {
      finishTracking(false);
    }

    function onTouchCancel() {
      finishTracking(true);
    }

    function onMouseDown(ev) {
      if (ev.button !== 0) return;
      if (beginTracking(ev.clientX, ev.clientY, ev.target, true)) {
        ev.preventDefault();
      }
    }

    function onMouseMove(ev) {
      if (!tracking) return;
      updateTracking(ev.clientX, ev.clientY, ev);
    }

    function onMouseUp() {
      finishTracking(false);
    }

    function onKeyDown(ev) {
      if (ev.key === 'Escape' && !destroyed && !closed) {
        if (!doc.body.contains(backdrop)) {
          cleanup();
          return;
        }
        if (canDismiss()) {
          ev.stopPropagation();
          dismissAnimated(0.9);
        }
      }
    }

    sheet.addEventListener('touchstart', onTouchStart, { passive: true });
    sheet.addEventListener('touchmove', onTouchMove, { passive: false });
    sheet.addEventListener('touchend', onTouchEnd, { passive: true });
    sheet.addEventListener('touchcancel', onTouchCancel, { passive: true });
    sheet.addEventListener('mousedown', onMouseDown);
    doc.addEventListener('mousemove', onMouseMove);
    doc.addEventListener('mouseup', onMouseUp);
    doc.addEventListener('keydown', onKeyDown);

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

      // 1. Close Remote Desktop, Google Accounts, Skills & Plugins Catalogue, or AI Models modal if open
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

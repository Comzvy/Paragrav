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
    '  from { opacity: 0; transform: translate3d(0, 24px, 0); }',
    '  to { opacity: 1; transform: translate3d(0, 0, 0); }',
    '}',
    '@keyframes agyBackdropFadeIn {',
    '  from { opacity: 0; }',
    '  to { opacity: 1; }',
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
    '  transition: background 150ms ease, width 150ms cubic-bezier(0.22, 1, 0.36, 1);',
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
    var BASE_SCRIM_ALPHA = 0.56;

    try {
      sheet.setAttribute('data-agy-swipe-managed', '1');
    } catch (_) {}

    if (isReducedMotionPreferred(global)) {
      backdrop.style.animation = 'none';
      sheet.style.animation = 'none';
    } else {
      backdrop.style.animation = 'agyBackdropFadeIn 160ms ease-out';
      sheet.style.animation = 'agySheetSlideUp 220ms cubic-bezier(0.22, 1, 0.36, 1)';
    }
    sheet.style.willChange = 'transform';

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
      var speed = Math.max(0.45, Math.abs(vel) * 1.15);
      return Math.max(140, Math.min(300, Math.round(Math.abs(remainingPx) / speed)));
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

    function cleanup() {
      if (destroyed) return;
      destroyed = true;
      try { sheet.removeAttribute('data-agy-swipe-managed'); } catch (_) {}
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
      cleanup();
      sheet.style.animation = 'none';
      if (isReducedMotionPreferred(global)) {
        sheet.style.transition = 'none';
        backdrop.style.transition = 'none';
        try { onClose(); } catch (_) {}
        return;
      }
      var h = Math.max(200, sheet.offsetHeight || 420);
      var remaining = Math.max(60, h - Math.max(0, currentDy));
      var dur = computeSettleMs(remaining, typeof releaseVelY === 'number' ? releaseVelY : 0.9);
      sheet.style.transition = 'transform ' + dur + 'ms cubic-bezier(0.22, 1, 0.36, 1), opacity ' + dur + 'ms ease';
      sheet.style.transform = 'translate3d(0, 100%, 0)';
      sheet.style.opacity = '0.65';
      backdrop.style.transition = 'background ' + dur + 'ms ease, opacity ' + dur + 'ms ease';
      backdrop.style.background = 'rgba(0, 0, 0, 0)';
      setTimeout(function () {
        try { onClose(); } catch (_) {}
      }, dur);
    }

    function springBack(releaseVelY) {
      sheet.style.animation = 'none';
      if (isReducedMotionPreferred(global)) {
        sheet.style.transition = 'none';
        backdrop.style.transition = 'none';
      } else {
        var dur = computeSettleMs(Math.max(80, Math.abs(currentDy)), typeof releaseVelY === 'number' ? releaseVelY : 0.45);
        sheet.style.transition = 'transform ' + dur + 'ms cubic-bezier(0.22, 1, 0.36, 1)';
        backdrop.style.transition = 'background ' + dur + 'ms ease';
      }
      sheet.style.transform = 'translate3d(0, 0px, 0)';
      backdrop.style.background = '';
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
      // Scrub backdrop scrim smoothly from 1.0 -> 0.25 of its base opacity
      var scrimScale = 1 - progress * 0.75;
      var alpha = Math.max(0, BASE_SCRIM_ALPHA * scrimScale);
      backdrop.style.transition = 'none';
      backdrop.style.background = 'rgba(0, 0, 0, ' + alpha.toFixed(3) + ')';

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
      destroy: cleanup,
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
      var settingsMenuBackdrop = doc.querySelector('[data-testid="settings-menu-backdrop"]');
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
        if (sbPointerEvents === 'auto') {
          sidebarBackdrop.click();
          return true;
        }
      }

      var sidePanelBackdrop = doc.querySelector('[data-testid="side-panel-popover-backdrop"]');
      if (sidePanelBackdrop) {
        var spPointerEvents = sidePanelBackdrop.style ? sidePanelBackdrop.style.pointerEvents : '';
        if (spPointerEvents !== 'auto' && global.getComputedStyle) {
          try { spPointerEvents = global.getComputedStyle(sidePanelBackdrop).pointerEvents; } catch (_) {}
        }
        if (spPointerEvents === 'auto') {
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
    '    flex: 1 1 200px !important;',
    '    min-width: 0 !important;',
    '  }',
    '  .agy-card > div.flex.justify-between > div.shrink-0,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 {',
    '    max-width: 100% !important;',
    '  }',
    '  .agy-card > div.flex.justify-between > div.shrink-0 button,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 button,',
    '  .agy-card > div.flex.justify-between > div.shrink-0 [role="combobox"],',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 [role="combobox"],',
    '  .agy-card > div.flex.justify-between > div.shrink-0 select,',
    '  .agy-card > div > div.flex.justify-between > div.shrink-0 select {',
    '    max-width: 100% !important;',
    '  }',
    '}',
    'html[data-agy-desktop-mode="true"][data-agy-narrow="true"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] {',
    '  width: min(296px, 84vw) !important;',
    '  min-width: min(260px, 84vw) !important;',
    '  max-width: 86vw !important;',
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

/**
 * patches/touch_model_menu/register.js - touch-only submenu handlers for desktop
 * `[role="menuitem"]` rows (never intercepts mobile bottom-sheet buttons or mouse/pen).
 */
function isMouseOrPen(event) {
  return event && (event.pointerType === 'mouse' || event.pointerType === 'pen');
}

function registerBaseUiSubmenuRow(row) {
  var rowState = {
    touchActive: false,
    wasOpenAtStart: false,
    startX: 0,
    startY: 0,
    lastTouchAt: 0,
    fallbackTimer: 0
  };

  function cancelFallback() {
    if (rowState.fallbackTimer) {
      clearTimeout(rowState.fallbackTimer);
      var idx = state.openRetryTimers.indexOf(rowState.fallbackTimer);
      if (idx !== -1) state.openRetryTimers.splice(idx, 1);
      rowState.fallbackTimer = 0;
    }
  }

  function scheduleFallback() {
    rowState.touchActive = false;
    if (rowState.wasOpenAtStart) {
      rowState.wasOpenAtStart = false;
      rowState.lastTouchAt = 0;
      cancelFallback();
      return;
    }
    if (rowState.fallbackTimer && state.openRetryTimers.indexOf(rowState.fallbackTimer) !== -1) return;
    rowState.fallbackTimer = scheduleManagedFallback(CONFIG.fallbackDelayMs, function () {
      rowState.fallbackTimer = 0;
      if (!row || row.isConnected === false || isRowDisabled(row) || isRowSubmenuOpen(row)) return;
      openSubmenu(row);
    });
  }

  // Non-blocking listeners: Base UI `<Menu.SubmenuTrigger>` (`arb` + `JF` + `XK`)
  // natively opens on touch `pointerdown(touch)` + `mousedown` and skips `onDesktopClick`.
  // Only recover if WebView dropped compatibility `mousedown` and left the submenu closed.
  row.addEventListener('pointerdown', function (event) {
    if (event.__agTouchSynthetic) return;
    cancelFallback();
    if (typeof cancelPendingOpenRetries === 'function') cancelPendingOpenRetries();
    if (event.pointerType === 'touch') {
      var now = Date.now();
      var sameGesture = rowState.touchActive && (now - rowState.lastTouchAt) < 100;
      rowState.wasOpenAtStart = sameGesture
        ? (rowState.wasOpenAtStart || isRowSubmenuOpen(row))
        : isRowSubmenuOpen(row);
      rowState.touchActive = true;
      rowState.lastTouchAt = now;
      rowState.startX = typeof event.clientX === 'number' ? event.clientX : 0;
      rowState.startY = typeof event.clientY === 'number' ? event.clientY : 0;
    } else {
      rowState.touchActive = false;
      rowState.wasOpenAtStart = false;
      rowState.lastTouchAt = 0;
    }
  }, { capture: true, passive: true });

  row.addEventListener('touchstart', function (event) {
    if (event.__agTouchSynthetic) return;
    cancelFallback();
    if (typeof cancelPendingOpenRetries === 'function') cancelPendingOpenRetries();
    var t = event.touches && event.touches.length === 1 ? event.touches[0] : null;
    if (!t) {
      rowState.touchActive = false;
      rowState.wasOpenAtStart = false;
      return;
    }
    var now = Date.now();
    var sameGesture = rowState.touchActive && (now - rowState.lastTouchAt) < 100;
    rowState.wasOpenAtStart = sameGesture
      ? (rowState.wasOpenAtStart || isRowSubmenuOpen(row))
      : isRowSubmenuOpen(row);
    rowState.touchActive = true;
    rowState.lastTouchAt = now;
    rowState.startX = typeof t.clientX === 'number' ? t.clientX : 0;
    rowState.startY = typeof t.clientY === 'number' ? t.clientY : 0;
  }, { capture: true, passive: true });

  row.addEventListener('touchmove', function (event) {
    if (event.__agTouchSynthetic || !rowState.touchActive) return;
    var t = event.touches && event.touches.length === 1 ? event.touches[0] : null;
    if (!t) {
      rowState.touchActive = false;
      rowState.wasOpenAtStart = false;
      rowState.lastTouchAt = 0;
      cancelFallback();
      return;
    }
    var dx = typeof t.clientX === 'number' ? Math.abs(t.clientX - rowState.startX) : 0;
    var dy = typeof t.clientY === 'number' ? Math.abs(t.clientY - rowState.startY) : 0;
    if (dx > CONFIG.tapMoveSlopPx || dy > CONFIG.tapMoveSlopPx) {
      rowState.touchActive = false;
      rowState.wasOpenAtStart = false;
      rowState.lastTouchAt = 0;
      cancelFallback();
    }
  }, { capture: true, passive: true });

  row.addEventListener('pointercancel', function () {
    rowState.touchActive = false;
    rowState.wasOpenAtStart = false;
    rowState.lastTouchAt = 0;
    cancelFallback();
  }, { capture: true, passive: true });

  row.addEventListener('touchcancel', function () {
    rowState.touchActive = false;
    rowState.wasOpenAtStart = false;
    rowState.lastTouchAt = 0;
    cancelFallback();
  }, { capture: true, passive: true });

  row.addEventListener('pointerup', function (event) {
    if (event.__agTouchSynthetic || event.pointerType !== 'touch' || !rowState.touchActive) return;
    var dx = typeof event.clientX === 'number' ? Math.abs(event.clientX - rowState.startX) : 0;
    var dy = typeof event.clientY === 'number' ? Math.abs(event.clientY - rowState.startY) : 0;
    if (dx > CONFIG.tapMoveSlopPx || dy > CONFIG.tapMoveSlopPx) {
      rowState.touchActive = false;
      rowState.wasOpenAtStart = false;
      rowState.lastTouchAt = 0;
      return;
    }
    scheduleFallback();
  }, { capture: true, passive: true });

  row.addEventListener('touchend', function (event) {
    if (event.__agTouchSynthetic || !rowState.touchActive) return;
    var t = event.changedTouches && event.changedTouches.length > 0 ? event.changedTouches[0] : null;
    if (t) {
      var dx = typeof t.clientX === 'number' ? Math.abs(t.clientX - rowState.startX) : 0;
      var dy = typeof t.clientY === 'number' ? Math.abs(t.clientY - rowState.startY) : 0;
      if (dx > CONFIG.tapMoveSlopPx || dy > CONFIG.tapMoveSlopPx) {
        rowState.touchActive = false;
        rowState.wasOpenAtStart = false;
        rowState.lastTouchAt = 0;
        return;
      }
    }
    scheduleFallback();
  }, { capture: true, passive: true });

  row.addEventListener('click', function (event) {
    if (event.__agTouchSynthetic || isMouseOrPen(event)) return;
    var recentTouch = rowState.touchActive ||
      (rowState.lastTouchAt > 0 && (Date.now() - rowState.lastTouchAt) < CONFIG.touchWindowMs);
    if (recentTouch) {
      scheduleFallback();
    }
  }, true);
}

function registerLegacyMenuRow(row) {
  var rowState = {
    lastPointerType: '',
    lastTouchAt: 0
  };

  function intercept(event) {
    if (isRowDisabled(row)) return;
    event.preventDefault();
    event.stopPropagation();
    event.stopImmediatePropagation();
    openSubmenu(row);
  }

  row.addEventListener('touchstart', function (event) {
    if (event.__agTouchSynthetic) return;
    if (typeof cancelPendingOpenRetries === 'function') cancelPendingOpenRetries();
    rowState.lastPointerType = 'touch';
    rowState.lastTouchAt = Date.now();
  }, { capture: true, passive: true });

  row.addEventListener('pointercancel', function () {
    rowState.lastTouchAt = 0;
  }, { capture: true, passive: true });

  row.addEventListener('touchcancel', function () {
    rowState.lastTouchAt = 0;
  }, { capture: true, passive: true });

  row.addEventListener('pointerdown', function (event) {
    if (event.__agTouchSynthetic) return;
    if (typeof event.button === 'number' && event.button !== 0) return;
    rowState.lastPointerType = event.pointerType || '';
    if (isMouseOrPen(event)) {
      rowState.lastTouchAt = 0;
      return;
    }
    if (event.pointerType === 'touch') {
      rowState.lastTouchAt = Date.now();
      intercept(event);
    }
  }, true);

  function onMouseOrClick(event) {
    if (event.__agTouchSynthetic) return;
    if (typeof event.button === 'number' && event.button !== 0) return;
    if (isMouseOrPen(event) || rowState.lastPointerType === 'mouse' || rowState.lastPointerType === 'pen') {
      return;
    }
    var recentTouch = event.pointerType === 'touch' ||
      (rowState.lastTouchAt > 0 && (Date.now() - rowState.lastTouchAt) < CONFIG.touchWindowMs);
    if (!recentTouch) return;
    intercept(event);
  }

  row.addEventListener('mousedown', onMouseOrClick, true);
  row.addEventListener('click', onMouseOrClick, true);
}

function registerRow(row) {
  if (!row || row.__agTouchManaged || isNativeMobileTrigger(row)) return false;
  row.__agTouchManaged = true;
  if (isBaseUiSubmenuTrigger(row)) {
    row.__agTouchMode = 'baseui-fallback';
    registerBaseUiSubmenuRow(row);
  } else {
    row.__agTouchMode = 'legacy-touch';
    registerLegacyMenuRow(row);
  }
  state.rows++;
  return true;
}

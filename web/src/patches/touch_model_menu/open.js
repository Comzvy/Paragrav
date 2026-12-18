/**
 * patches/touch_model_menu/open.js - open a desktop `[role="menuitem"]` submenu on touch.
 */
function cancelPendingOpenRetries() {
  while (state.openRetryTimers.length > 0) {
    var tid = state.openRetryTimers.pop();
    try { clearTimeout(tid); } catch (_) {}
  }
  if (state.openRetryObserver) {
    try { state.openRetryObserver.disconnect(); } catch (_) {}
    state.openRetryObserver = null;
  }
}

function ensureOpenRetryCancelListeners() {
  if (state.openRetryListenersInstalled || typeof document === 'undefined' || !document.addEventListener) return;
  state.openRetryListenersInstalled = true;
  var onUserInteraction = function (ev) {
    if (ev && ev.__agTouchSynthetic) return;
    cancelPendingOpenRetries();
  };
  document.addEventListener('pointerdown', onUserInteraction, { capture: true, passive: true });
  document.addEventListener('touchstart', onUserInteraction, { capture: true, passive: true });
  document.addEventListener('keydown', onUserInteraction, { capture: true, passive: true });
}

function scheduleManagedFallback(delayMs, fn) {
  ensureOpenRetryCancelListeners();
  var tid = setTimeout(function () {
    var idx = state.openRetryTimers.indexOf(tid);
    if (idx !== -1) state.openRetryTimers.splice(idx, 1);
    fn();
  }, delayMs);
  state.openRetryTimers.push(tid);
  return tid;
}

function openSubmenu(row) {
  if (!row || row.isConnected === false || isRowDisabled(row) || isRowSubmenuOpen(row)) return;

  var now = Date.now();
  if (now - state.lastOpenAt < CONFIG.reopenGuardMs) return;
  state.lastOpenAt = now;
  state.opens++;

  ensureOpenRetryCancelListeners();
  cancelPendingOpenRetries();

  var baseUi = isBaseUiSubmenuTrigger(row);
  if (baseUi) {
    dispatchTouchPressSequence(row);
  } else {
    focusQuietly(row);
    dispatchPointerSequence(row);
  }

  if (isRowSubmenuOpen(row)) return;

  if (typeof MutationObserver === 'function') {
    try {
      var obs = new MutationObserver(function () {
        cancelPendingOpenRetries();
      });
      obs.observe(row, {
        attributes: true,
        attributeFilter: ['aria-expanded', 'data-popup-open', 'data-open']
      });
      state.openRetryObserver = obs;
    } catch (_) {}
  }

  var t1 = setTimeout(function () {
    var idx = state.openRetryTimers.indexOf(t1);
    if (idx !== -1) state.openRetryTimers.splice(idx, 1);
    if (!row || row.isConnected === false || isRowDisabled(row) || isRowSubmenuOpen(row)) {
      cancelPendingOpenRetries();
      return;
    }
    focusQuietly(row);
    if (baseUi) {
      dispatchPointerSequence(row);
    }
    arrowRight(row);
  }, CONFIG.fallbackDelayMs);
  state.openRetryTimers.push(t1);

  var t2 = setTimeout(function () {
    var idx = state.openRetryTimers.indexOf(t2);
    if (idx !== -1) state.openRetryTimers.splice(idx, 1);
    var shouldRetry = !!(row && row.isConnected !== false && !isRowDisabled(row) && !isRowSubmenuOpen(row));
    cancelPendingOpenRetries();
    if (!shouldRetry) return;
    focusQuietly(row);
    arrowRight(row);
  }, CONFIG.retryDelayMs);
  state.openRetryTimers.push(t2);
}

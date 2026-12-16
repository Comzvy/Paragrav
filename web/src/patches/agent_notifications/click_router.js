/**
 * patches/agent_notifications/click_router.js - Handles Android notification
 * tap navigation (both live Notification onclick callbacks and cold-start /
 * post-reload router fallback) and conversation-level notification cleanup.
 */

function clearForConversation(cascadeId) {
  if (typeof cascadeId !== 'string') {
    return;
  }
  var cleanId = cascadeId.trim();
  if (!cleanId) {
    return;
  }
  var tags = state.tagsByCascadeId.get(cleanId);
  if (tags) {
    var snapshot = Array.from(tags);
    for (var i = 0; i < snapshot.length; i++) {
      var notif = state.activeByTag.get(snapshot[i]);
      if (notif) {
        try {
          notif.close();
        } catch (_) {}
      }
    }
    state.tagsByCascadeId.delete(cleanId);
  }
  var bridge = getNativeBridge();
  if (bridge && typeof bridge.cancelAgentNotificationsForConversation === 'function') {
    try {
      bridge.cancelAgentNotificationsForConversation(getBridgeToken(), cleanId);
    } catch (_) {}
  }
}

function drainPendingClicks() {
  if (typeof state.navigatorFn !== 'function' || state.pendingClicks.length === 0) {
    return;
  }
  var queued = state.pendingClicks.splice(0, state.pendingClicks.length);
  var last = queued[queued.length - 1];
  if (last && last.cascadeId) {
    try {
      state.navigatorFn(last.cascadeId);
    } catch (_) {}
    clearForConversation(last.cascadeId);
  }
}

function registerNavigator(fn) {
  if (typeof fn !== 'function') {
    return;
  }
  state.navigatorFn = fn;
  if (state.pendingClicks.length > 0) {
    if (typeof setTimeout === 'function') {
      setTimeout(drainPendingClicks, 0);
    } else {
      drainPendingClicks();
    }
  }
}

function handleNativeClick(tag, cascadeId) {
  var safeTag = typeof tag === 'string' ? tag.trim() : '';
  var safeCascadeId = typeof cascadeId === 'string' ? cascadeId.trim() : '';
  var notif = safeTag ? state.activeByTag.get(safeTag) : null;

  if (notif && (typeof notif.onclick === 'function' || notif._hasListeners('click'))) {
    try {
      notif._triggerClick();
    } catch (_) {}
    var clickedCascadeId = safeCascadeId || (notif && notif._cascadeId) || '';
    if (clickedCascadeId) {
      clearForConversation(clickedCascadeId);
    }
    return true;
  }

  var targetCascadeId = safeCascadeId || (notif && notif._cascadeId) || extractCascadeId(safeTag, null);
  if (targetCascadeId) {
    if (typeof state.navigatorFn === 'function') {
      try {
        state.navigatorFn(targetCascadeId);
      } catch (_) {}
      clearForConversation(targetCascadeId);
      return true;
    }
    state.pendingClicks.push({ tag: safeTag, cascadeId: targetCascadeId });
    if (state.pendingClicks.length > MAX_PENDING_CLICKS) {
      state.pendingClicks.splice(0, state.pendingClicks.length - MAX_PENDING_CLICKS);
    }
    return true;
  }

  if (notif) {
    try {
      notif.close();
    } catch (_) {}
  }
  return true;
}

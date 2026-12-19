/**
 * patches/agent_notifications/host_state.js - Real Android Activity foreground
 * tracking so backgrounded or screen-locked WebViews never falsely suppress
 * agent notifications when document.hasFocus() remains true.
 */

function extractCurrentCascadeId() {
  try {
    if (typeof window === 'undefined' || !window.location) {
      return '';
    }
    var pathname = String(window.location.pathname || '');
    var search = String(window.location.search || '');
    var focusedParam = '';
    var cascadeParam = '';
    if (search && typeof URLSearchParams === 'function') {
      var params = new URLSearchParams(search);
      focusedParam = (params.get('focused') || '').trim();
      cascadeParam = (params.get('cascadeId') || '').trim();
    }
    var m = /^\/c\/([^\/?#]+)/.exec(pathname);
    if (m && m[1]) {
      var decoded = m[1];
      try {
        decoded = decodeURIComponent(decoded);
      } catch (_) {}
      var ids = decoded.split('+').filter(Boolean);
      if (focusedParam && ids.indexOf(focusedParam) !== -1 && focusedParam !== '_new') {
        return focusedParam;
      }
      var first = ids[0] || '';
      if (first && first !== '_new') {
        return first;
      }
    }
    var fallback = (focusedParam || cascadeParam).split('+')[0];
    if (fallback && fallback !== '_new') {
      return fallback;
    }
  } catch (_) {}
  return '';
}

function isHostForeground() {
  var bridge = getNativeBridge();
  if (bridge) {
    if (typeof bridge.isAppInForeground === 'function') {
      try {
        var nativeFg = !!bridge.isAppInForeground(getBridgeToken());
        if (!nativeFg) {
          state.hostForeground = false;
          return false;
        }
        state.hostForeground = true;
        return typeof document === 'undefined' || document.visibilityState !== 'hidden';
      } catch (_) {}
    }
    return !!state.hostForeground
      && (typeof document === 'undefined' || document.visibilityState !== 'hidden');
  }
  if (typeof document === 'undefined') {
    return false;
  }
  return document.visibilityState === 'visible'
    && (typeof document.hasFocus !== 'function' || document.hasFocus());
}

function shouldShowNotification(notif) {
  var tag = '';
  var body = '';
  if (notif && typeof notif === 'object') {
    tag = notif.id || notif.tag || '';
    body = notif.body || '';
  } else if (typeof notif === 'string') {
    tag = notif;
  }
  var fg = isHostForeground();
  if (isAgentFinishedNotification(tag, body)) {
    // "Agent finished" notifications must ONLY appear when the host app is in
    // the background — suppress them whenever the app is open and active on
    // screen (even if document.hasFocus() momentarily flickers false).
    return !fg;
  }
  if (!fg) {
    return true;
  }
  if (hasNativeBridge()) {
    return true;
  }
  return typeof document === 'undefined' || !document.hasFocus();
}

function shouldAllowForegroundNotification(notif) {
  if (!hasNativeBridge()) {
    return false;
  }
  if (notif && typeof notif === 'object') {
    if (isAgentFinishedNotification(notif.id || notif.tag, notif.body)) {
      return !isHostForeground();
    }
    return true;
  }
  if (typeof notif === 'string' && isAgentFinishedNotification(notif, '')) {
    return !isHostForeground();
  }
  // Unscoped/legacy call: only bypass !document.hasFocus() when the host app is
  // genuinely in the background (e.g. Android WebView where document.hasFocus()
  // remains stuck true after pause or screen lock).
  return !isHostForeground();
}

function setHostForeground(fg) {
  var prev = !!state.hostForeground;
  var next = !!fg;
  state.hostForeground = next;
  try {
    window.__AG_HOST_FOREGROUND__ = next;
  } catch (_) {}
  if (!prev && next) {
    var currentId = extractCurrentCascadeId();
    if (currentId) {
      clearForConversation(currentId);
    }
  }
}

function refreshHostForegroundFromEnvironment() {
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
    setHostForeground(false);
    return;
  }
  var bridge = getNativeBridge();
  if (bridge && typeof bridge.isAppInForeground === 'function') {
    try {
      setHostForeground(!!bridge.isAppInForeground(getBridgeToken()));
      return;
    } catch (_) {}
  }
  if (typeof document !== 'undefined' && typeof document.hasFocus === 'function') {
    setHostForeground(document.visibilityState === 'visible' && document.hasFocus());
    return;
  }
  setHostForeground(true);
}

function installHostStateListeners() {
  try {
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('agy:host-pause', function () {
        setHostForeground(false);
      });
      window.addEventListener('agy:host-resume', function () {
        refreshHostForegroundFromEnvironment();
      });
      window.addEventListener('focus', function () {
        refreshHostForegroundFromEnvironment();
      });
      window.addEventListener('blur', function () {
        refreshHostForegroundFromEnvironment();
      });
    }
    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('visibilitychange', function () {
        refreshHostForegroundFromEnvironment();
      });
    }
  } catch (_) {}
}

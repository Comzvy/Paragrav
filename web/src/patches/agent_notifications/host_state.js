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

function shouldAllowForegroundNotification() {
  return hasNativeBridge();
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

function installHostStateListeners() {
  try {
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('agy:host-pause', function () {
        setHostForeground(false);
      });
      window.addEventListener('agy:host-resume', function () {
        setHostForeground(true);
      });
    }
    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('visibilitychange', function () {
        if (document.visibilityState === 'hidden') {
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
        setHostForeground(true);
      });
    }
  } catch (_) {}
}

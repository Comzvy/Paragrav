/**
 * patches/startup_ready/arm.js - watch for the first real UI paint.
 */
function arm() {
  if (!global.document) {
    signal('no-document');
    return;
  }

  if (isUiRendered()) return;

  var observer = null;
  var poller = null;
  var fallbackTimer = null;
  var checkScheduled = false;

  function cleanupWatchers() {
    if (observer) {
      try { observer.disconnect(); } catch (e) {}
      observer = null;
    }
    if (poller !== null) {
      try { global.clearInterval(poller); } catch (e) {}
      poller = null;
    }
    if (fallbackTimer !== null) {
      try { global.clearTimeout(fallbackTimer); } catch (e) {}
      fallbackTimer = null;
    }
  }

  function checkNow() {
    checkScheduled = false;
    if (state.signalled || isUiRendered()) {
      cleanupWatchers();
    }
  }

  try {
    if (global.MutationObserver) {
      observer = new global.MutationObserver(function () {
        if (state.signalled) {
          cleanupWatchers();
          return;
        }
        if (checkScheduled) return;
        checkScheduled = true;
        if (typeof global.requestAnimationFrame === 'function') {
          global.requestAnimationFrame(checkNow);
        } else if (typeof global.setTimeout === 'function') {
          global.setTimeout(checkNow, 16);
        } else {
          checkNow();
        }
      });
      var target = global.document.getElementById('root') || global.document.body || global.document.documentElement;
      if (target) {
        observer.observe(target, { childList: true, subtree: true });
      }
    }
  } catch (e) {}

  poller = global.setInterval(function () {
    if (isUiRendered() || state.signalled) {
      cleanupWatchers();
    }
  }, 120);

  // Fallback: 5.5 seconds maximum waiting time
  fallbackTimer = global.setTimeout(function () {
    fallbackTimer = null;
    cleanupWatchers();
    if (isUiRendered()) {
      return;
    }
    signal('fallback-timeout');
  }, 5500);
}

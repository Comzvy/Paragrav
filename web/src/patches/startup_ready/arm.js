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
  var checkScheduled = false;

  function disconnectObserver() {
    if (observer) {
      try { observer.disconnect(); } catch (e) {}
      observer = null;
    }
  }

  function checkNow() {
    checkScheduled = false;
    if (state.signalled || isUiRendered()) {
      disconnectObserver();
    }
  }

  try {
    if (global.MutationObserver) {
      observer = new global.MutationObserver(function () {
        if (state.signalled) {
          disconnectObserver();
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

  var poller = global.setInterval(function () {
    if (isUiRendered() || state.signalled) {
      global.clearInterval(poller);
      disconnectObserver();
    }
  }, 40);

  // Fallback: 5.5 seconds maximum waiting time
  global.setTimeout(function () {
    global.clearInterval(poller);
    disconnectObserver();
    if (isUiRendered()) {
      return;
    }
    signal('fallback-timeout');
  }, 5500);
}

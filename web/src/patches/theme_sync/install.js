/**
 * patches/theme_sync/install.js - observe class/storage changes.
 */
function install() {
  if (state.installed) return;
  state.installed = true;

  var SYSTEM_SETTLE_DELAY_MS = 160;
  var SYSTEM_SETTLE_GUARD_MS = 220;

  var clearSystemSettle = function () {
    state.systemSettleUntil = 0;
    if (state.systemSettleTimer && typeof clearTimeout === 'function') {
      clearTimeout(state.systemSettleTimer);
    }
    state.systemSettleTimer = 0;
  };

  var scheduleSystemSettle = function () {
    if (typeof setTimeout !== 'function') {
      clearSystemSettle();
      notify(true);
      return;
    }
    var now = typeof Date.now === 'function' ? Date.now() : 0;
    state.systemSettleUntil = now ? (now + SYSTEM_SETTLE_GUARD_MS) : 0;
    if (state.systemSettleTimer && typeof clearTimeout === 'function') {
      clearTimeout(state.systemSettleTimer);
    }
    state.systemSettleTimer = setTimeout(function () {
      state.systemSettleTimer = 0;
      state.systemSettleUntil = 0;
      notify(true);
    }, SYSTEM_SETTLE_DELAY_MS);
  };

  if (window.MutationObserver && doc.documentElement) {
    try {
      var NOTIFY_DEBOUNCE_MS = 80;
      var notifyTimer = 0;
      var scheduleNativeNotify = function () {
        if (typeof setTimeout !== 'function') {
          notify(true);
          return;
        }
        if (notifyTimer) clearTimeout(notifyTimer);
        notifyTimer = setTimeout(function () {
          notifyTimer = 0;
          notify(true);
        }, NOTIFY_DEBOUNCE_MS);
      };
      var onClassMutation = function () {
        if (state.applyingDomTheme) return;
        var resolved = resolveTheme();
        // If React has not updated the theme class yet during an OS
        // prefers-color-scheme transition, let the settle timer reconcile once
        // React flushes rather than cancelling it on unrelated class toggles.
        if (isSettlingSystemChange() && resolved === state.last) {
          return;
        }
        if (resolved !== state.last) {
          clearSystemSettle();
        }
        // Apply <html> class and color-scheme synchronously in the same frame
        // as <body> theme changes to prevent an 80ms split-theme flash; only
        // debounce the native bridge callback.
        applyDomTheme(resolved);
        scheduleNativeNotify();
      };
      state.observer = new MutationObserver(onClassMutation);
      state.observer.observe(doc.documentElement, {
        attributes: true, attributeFilter: ['class', 'data-agy-ambient', 'data-agy-ambient-mode']
      });
      if (doc.body) {
        state.observer.observe(doc.body, {
          attributes: true, attributeFilter: ['class']
        });
      } else if (doc.addEventListener) {
        doc.addEventListener('DOMContentLoaded', function () {
          if (doc.body && state.observer) {
            try {
              state.observer.observe(doc.body, {
                attributes: true, attributeFilter: ['class']
              });
            } catch (e) { /* ignore */ }
            notify(false);
          }
        });
      }
    } catch (e) { /* ignore */ }
  }

  try {
    if (!state.storageBound) {
      window.addEventListener('storage', function () { notify(true); }, false);
      state.storageBound = true;
    }
    if (window.matchMedia) {
      var mql = window.matchMedia('(prefers-color-scheme: dark)');
      if (mql.addEventListener) {
        // Defer native reconciliation slightly so React's async matchMedia
        // listener flushes body.theme-light/theme-dark first; if body stayed on
        // a pinned theme, the settle pass detects native disagreement and
        // reconciles native back to the pinned mode + launcher icon.
        mql.addEventListener('change', function () { scheduleSystemSettle(); });
      }
    }
  } catch (e) { /* ignore */ }

  notify(false);
}

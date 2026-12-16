/**
 * patches/theme_sync/install.js - observe class/storage changes.
 */
function install() {
  if (state.installed) return;
  state.installed = true;

  if (window.MutationObserver && doc.documentElement) {
    try {
      var NOTIFY_DEBOUNCE_MS = 80;
      var notifyTimer = 0;
      var scheduleNotify = function () {
        if (typeof setTimeout !== 'function') {
          notify();
          return;
        }
        if (notifyTimer) clearTimeout(notifyTimer);
        notifyTimer = setTimeout(function () {
          notifyTimer = 0;
          notify();
        }, NOTIFY_DEBOUNCE_MS);
      };
      state.observer = new MutationObserver(scheduleNotify);
      state.observer.observe(doc.documentElement, {
        attributes: true, attributeFilter: ['class']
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
            notify();
          }
        });
      }
    } catch (e) { /* ignore */ }
  }

  try {
    if (!state.storageBound) {
      window.addEventListener('storage', function () { notify(); }, false);
      state.storageBound = true;
    }
    if (window.matchMedia) {
      var mql = window.matchMedia('(prefers-color-scheme: dark)');
      if (mql.addEventListener) {
        mql.addEventListener('change', function () { notify(); });
      }
    }
  } catch (e) { /* ignore */ }

  notify();
}

/**
 * patches/touch_model_menu/install.js - subscribe to shared DOM scheduler on touch devices.
 */
function install() {
  if (state.installed) return;
  state.hasTouch = detectTouch();
  state.installed = true;

  if (!state.hasTouch) {
    console.log('[agTouchModelMenu] no touch input detected; patch is a no-op.');
    return;
  }

  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.subscribe === 'function') {
    state.unsubscribe = scheduler.subscribe('touch_model_menu', scan, {
      debounceMs: SCAN_DEBOUNCE_MS,
      maxWaitMs: 0,
      contexts: ['model-picker'],
      predicate: function () { return !!state.hasTouch; },
      runOnStart: true
    });
  } else {
    scan();
    var root = document.body || document.querySelector(CONFIG.root) || document.documentElement;
    if (window.MutationObserver && root) {
      state.observer = new MutationObserver(scheduleScan);
      state.observer.observe(root, { childList: true, subtree: true });
    }
  }
  console.log('[agTouchModelMenu] active (rows=' + state.rows + ').');
}

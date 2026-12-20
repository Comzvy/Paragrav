// Polyfill Node process global for third-party libraries (e.g. TanStack Virtual, vscode-uri).
window.process = window.process || {};
window.process.env = window.process.env || {};
if (!window.process.env.NODE_ENV) {
  window.process.env.NODE_ENV = (window.__APP_CONFIG__ && window.__APP_CONFIG__.devMode)
    ? 'development' : 'production';
}
if (!window.process.platform) {
  var _ua = navigator.userAgent || '';
  window.process.platform = _ua.indexOf('Windows') >= 0 ? 'win32'
    : (_ua.indexOf('Macintosh') >= 0 || _ua.indexOf('Mac OS') >= 0) ? 'darwin' : 'linux';
}

// Workaround for custom elements in overlay bundle.
// Re-defining an already-registered custom element throws; swallow the second
// define so both the host and the overlay bundle can register safely.
if (window.customElements) {
  var originalDefine = window.customElements.define;
  window.customElements.define = function (name, constructor, options) {
    if (!window.customElements.get(name)) {
      originalDefine.call(window.customElements, name, constructor, options);
    }
  };
}

// Runtime patch isolation, Safe Mode, and MutationObserver circuit breaker.
// Ensures an upstream Antigravity DOM/JS change breaking one Paragrav patch
// never crashes subsequent patches, freezes WebView, or blocks main.js boot.
(function () {
  var statusMap = window.__AG_PATCH_STATUS__;
  if (!statusMap || typeof statusMap !== 'object') {
    statusMap = Object.create(null);
    window.__AG_PATCH_STATUS__ = statusMap;
  }

  function resolveSafeMode() {
    if (window.__AG_SAFE_MODE__ === true) return true;
    if (window.__AG_SAFE_MODE__ === false) return false;
    var enabled = false;
    try {
      var search = (window.location && typeof window.location.search === 'string') ? window.location.search : '';
      if (search) {
        var params = new URLSearchParams(search);
        var flag = params.get('safeMode') || params.get('safe_mode');
        if (flag === '0' || flag === 'false') {
          try { window.sessionStorage && window.sessionStorage.removeItem('ag_safe_mode'); } catch (_) {}
          return false;
        }
        if (flag === '1' || flag === 'true') {
          enabled = true;
        }
      }
    } catch (_) {}
    if (!enabled) {
      try {
        if (window.sessionStorage && window.sessionStorage.getItem('ag_safe_mode') === '1') {
          enabled = true;
        }
      } catch (_) {}
    }
    return enabled;
  }

  window.__AG_SAFE_MODE__ = resolveSafeMode();

  function nowMs() {
    try {
      if (window.performance && typeof window.performance.now === 'function') {
        return window.performance.now();
      }
    } catch (_) {}
    return Date.now();
  }

  function ensureEntry(name, isCosmetic) {
    var prev = statusMap[name];
    if (prev && typeof prev === 'object') {
      return prev;
    }
    var entry = {
      name: name,
      ok: true,
      cosmetic: !!isCosmetic,
      skippedSafeMode: false,
      durationMs: 0,
      error: null,
      observerTrips: 0,
      lastObserverTrip: null
    };
    statusMap[name] = entry;
    return entry;
  }

  window.__AG_RUN_PATCH__ = function (name, fn, isCosmetic) {
    var entry = ensureEntry(name, isCosmetic);
    entry.cosmetic = !!isCosmetic;
    if (isCosmetic && window.__AG_SAFE_MODE__) {
      entry.ok = true;
      entry.skippedSafeMode = true;
      entry.durationMs = 0;
      entry.error = null;
      return true;
    }
    var t0 = nowMs();
    try {
      fn();
      entry.ok = true;
      entry.skippedSafeMode = false;
      entry.error = null;
      entry.durationMs = Math.max(0, Math.round((nowMs() - t0) * 100) / 100);
      return true;
    } catch (err) {
      var msg = (err && (err.stack || err.message)) ? String(err.stack || err.message) : String(err);
      entry.ok = false;
      entry.skippedSafeMode = false;
      entry.error = msg;
      entry.durationMs = Math.max(0, Math.round((nowMs() - t0) * 100) / 100);
      try {
        console.error('[Paragrav:patch] Isolated failure in ' + name + ':', err);
      } catch (_) {}
      try {
        if (window.Android && typeof window.Android.onUiError === 'function') {
          window.Android.onUiError(window.__AG_NATIVE_BRIDGE_TOKEN__ || '', '[Patch Error ' + name + '] ' + msg);
        }
      } catch (_) {}
      return false;
    }
  };

  window.__AG_CREATE_GUARDED_OBSERVER__ = function (patchName, callback, opts) {
    var NativeMO = window.MutationObserver;
    if (typeof NativeMO !== 'function') return null;
    var cfg = (opts && typeof opts === 'object') ? opts : {};
    var maxBurst = typeof cfg.maxBurst === 'number' && cfg.maxBurst > 0 ? cfg.maxBurst : 250;
    var windowMs = typeof cfg.windowMs === 'number' && cfg.windowMs > 0 ? cfg.windowMs : 1000;
    var maxErrors = typeof cfg.maxErrors === 'number' && cfg.maxErrors > 0 ? cfg.maxErrors : 10;
    var label = String(patchName || 'unknown');
    var winStart = nowMs();
    var burstCount = 0;
    var errorStreak = 0;
    var tripped = false;
    var obs = null;

    function trip(reason) {
      if (tripped) return;
      tripped = true;
      try { if (obs) obs.disconnect(); } catch (_) {}
      var entry = ensureEntry(label, false);
      entry.observerTrips = (entry.observerTrips || 0) + 1;
      entry.lastObserverTrip = reason;
      try {
        console.warn('[Paragrav:observer] Circuit breaker tripped for ' + label + ': ' + reason);
      } catch (_) {}
    }

    obs = new NativeMO(function (mutations, observer) {
      if (tripped) return;
      var t = nowMs();
      if (t - winStart > windowMs) {
        winStart = t;
        burstCount = 0;
      }
      burstCount += 1;
      if (burstCount > maxBurst) {
        trip('burst_limit_exceeded(' + burstCount + '/' + windowMs + 'ms)');
        return;
      }
      try {
        callback(mutations, observer);
        errorStreak = 0;
      } catch (err) {
        errorStreak += 1;
        var msg = (err && err.message) ? String(err.message) : String(err);
        if (errorStreak >= maxErrors) {
          trip('consecutive_errors(' + errorStreak + '): ' + msg);
        }
      }
    });
    return obs;
  };

  window.__AG_GET_PATCH_HEALTH__ = function () {
    var names = Object.keys(statusMap);
    var okCount = 0;
    var failCount = 0;
    var skipCount = 0;
    var failedNames = [];
    for (var i = 0; i < names.length; i++) {
      var st = statusMap[names[i]];
      if (!st) continue;
      if (st.skippedSafeMode) {
        skipCount += 1;
      } else if (st.ok) {
        okCount += 1;
      } else {
        failCount += 1;
        failedNames.push(names[i]);
      }
    }
    return {
      safeMode: !!window.__AG_SAFE_MODE__,
      total: names.length,
      ok: okCount,
      failed: failCount,
      skippedSafeMode: skipCount,
      failedNames: failedNames,
      patches: statusMap
    };
  };
})();

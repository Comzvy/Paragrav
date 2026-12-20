/**
 * patches/startup_ready/signal.js - shared scope, guard and ready signal.
 *
 * First fragment: if the patch already installed, exit the whole IIFE.
 */
'use strict';

if (window.__agStartupReady && window.__agStartupReady.__installed) {
  return;
}

var global = window;
var state = { signalled: false, inputSeenAt: 0 };

function signal(reason) {
  if (state.signalled) return;
  state.signalled = true;
  try {
    if (global.sessionStorage) {
      if (reason && reason !== 'fallback-timeout') {
        global.sessionStorage.removeItem('ag_boot_failures');
      } else if (reason === 'fallback-timeout') {
        var health = typeof global.__AG_GET_PATCH_HEALTH__ === 'function' ? global.__AG_GET_PATCH_HEALTH__() : null;
        if ((health && health.failed > 0) || (typeof startupErrors !== 'undefined' && startupErrors.length > 0)) {
          var prevFails = parseInt(global.sessionStorage.getItem('ag_boot_failures') || '0', 10) || 0;
          var nextFails = prevFails + 1;
          global.sessionStorage.setItem('ag_boot_failures', String(nextFails));
          if (nextFails >= 2) {
            global.sessionStorage.setItem('ag_safe_mode', '1');
            console.warn('[AGY Startup] Repeated boot failures detected (' + nextFails + '); arming Safe Mode for next reload.');
          }
        }
      }
    }
  } catch (_) {}
  try {
    console.log('[AGY Startup] UI Ready triggered via: ' + (reason || 'unknown'));
    if (global.Android && typeof global.Android.onUiReady === 'function') {
      global.Android.onUiReady(global.__AG_NATIVE_BRIDGE_TOKEN__ || '');
    }
  } catch (e) {
    console.warn('[AGY Startup] Android.onUiReady error:', e);
  }
}

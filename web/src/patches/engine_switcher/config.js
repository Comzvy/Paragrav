/**
 * patches/engine_switcher/config.js - Canonical dual-engine switcher constants
 * and bridge/API helpers shared across Android and Windows 11 Desktop.
 */
'use strict';

var ENGINE_SWITCHER_SECTION_ID = 'agy-engine-switcher-section';
var ENGINE_SWITCHER_STYLE_ID = 'agy-engine-switcher-styles';
var ENGINE_SWITCHER_MODAL_ID = 'agy-engine-switcher-modal-backdrop';
var ENGINE_SWITCHER_PANE_ID = 'agy-engine-settings-pane';
var ENGINE_SWITCHER_NAV_TESTID = 'settings-nav-item-Engine';

function isEngineSwitcherWindowsDesktop() {
  try {
    if (typeof window !== 'undefined' && window.__AG_DESKTOP_PLATFORM__ === 'windows') return true;
    if (typeof document !== 'undefined' && document.documentElement &&
        document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows') {
      return true;
    }
  } catch (_) {}
  return false;
}

function getEngineSwitcherBridgeToken() {
  try {
    if (typeof window !== 'undefined' && window.__agBridge && typeof window.__agBridge.getToken === 'function') {
      return window.__agBridge.getToken();
    }
    return (typeof window !== 'undefined' && typeof window.__AG_NATIVE_BRIDGE_TOKEN__ === 'string')
      ? window.__AG_NATIVE_BRIDGE_TOKEN__
      : '';
  } catch (_) {
    return '';
  }
}

function getEngineSwitcherAndroidBridge() {
  try {
    if (typeof window === 'undefined' || isEngineSwitcherWindowsDesktop()) return null;
    var b = window.Android || window.AndroidBridge;
    if (b && typeof b.getEngineStatus === 'function' && typeof b.switchEngine === 'function') {
      return b;
    }
  } catch (_) {}
  return null;
}

function isNativeEngineSheetSupported() {
  try {
    if (typeof window === 'undefined' || isEngineSwitcherWindowsDesktop()) return false;
    var b = window.Android || window.AndroidBridge;
    if (b && typeof b.isNativeSheetsSupported === 'function' && b.isNativeSheetsSupported()) {
      return true;
    }
  } catch (_) {}
  return false;
}

function openEngineNativeSheet() {
  try {
    if (!isNativeEngineSheetSupported()) return false;
    var b = window.Android || window.AndroidBridge;
    var tok = getEngineSwitcherBridgeToken();
    if (!b || !tok || typeof b.openNativeSheet !== 'function') return false;
    return Boolean(b.openNativeSheet(tok, 'engine'));
  } catch (_) {
    return false;
  }
}

function callEngineDesktopApi(action, method, bodyObj) {
  if (typeof fetch !== 'function') {
    return Promise.resolve({ ok: false, error: 'Fetch API unavailable' });
  }
  var headers = { 'Content-Type': 'application/json' };
  var tok = getEngineSwitcherBridgeToken();
  if (tok) headers['X-Paragrav-Bridge-Token'] = tok;
  var opts = { method: method || 'GET', headers: headers, credentials: 'same-origin' };
  if (bodyObj !== undefined) opts.body = JSON.stringify(bodyObj);
  return fetch('/__paragrav_engine/' + action, opts).then(function (resp) {
    return resp.text().then(function (txt) {
      try {
        var parsed = JSON.parse(txt);
        if (parsed && typeof parsed === 'object') return parsed;
      } catch (_) {}
      return { ok: resp.ok, error: resp.ok ? '' : ('HTTP ' + resp.status) };
    });
  }).catch(function (err) {
    return { ok: false, error: (err && err.message) ? err.message : 'Engine request failed' };
  });
}

function formatEngineBytes(bytes) {
  var n = Number(bytes);
  if (!isFinite(n) || n <= 0) return '';
  if (n < 1024) return n + ' B';
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
  return (n / (1024 * 1024)).toFixed(1) + ' MB';
}

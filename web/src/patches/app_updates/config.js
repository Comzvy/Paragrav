/**
 * patches/app_updates/config.js - Canonical Paragrav GitHub Releases update
 * configuration and platform/version helpers shared across Android and
 * Windows 11 Desktop workbenches.
 */
'use strict';

var APP_UPDATES_REPO_OWNER = 'Comzvy';
var APP_UPDATES_REPO_NAME = 'Paragrav';
var APP_UPDATES_REPO_URL = 'https://github.com/Comzvy/Paragrav';
var APP_UPDATES_RELEASES_URL = 'https://github.com/Comzvy/Paragrav/releases';
var APP_UPDATES_SECTION_ID = 'agy-app-updates-section';
var APP_UPDATES_STYLE_ID = 'agy-app-updates-styles';
var APP_UPDATES_MODAL_BACKDROP_ID = 'agy-app-updates-modal-backdrop';
var APP_UPDATES_DEFAULT_VERSION = '1.0.0';

function isWindowsDesktopHost() {
  try {
    if (typeof window !== 'undefined' && window.__AG_DESKTOP_PLATFORM__ === 'windows') {
      return true;
    }
    if (typeof document !== 'undefined' && document.documentElement &&
        document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows') {
      return true;
    }
  } catch (_) {}
  return false;
}

function getAppUpdatesBridgeToken() {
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

function getCurrentAppVersion() {
  try {
    if (typeof window !== 'undefined' && window.__APP_CONFIG__) {
      var cfg = window.__APP_CONFIG__;
      var v = cfg.appVersion || cfg.version || cfg.appVersionName || '';
      if (typeof v === 'string' && v.trim()) {
        return v.trim().replace(/^v/i, '');
      }
    }
  } catch (_) {}
  return APP_UPDATES_DEFAULT_VERSION;
}

function openExternalSafely(url) {
  if (!url || typeof url !== 'string') return false;
  try {
    if (typeof window !== 'undefined' && typeof window.open === 'function') {
      window.open(url, '_blank', 'noopener,noreferrer');
      return true;
    }
  } catch (_) {}
  return false;
}

function isRemoteControlWebHost() {
  try {
    return Boolean(typeof window !== 'undefined' && window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl);
  } catch (_) {
    return false;
  }
}

function getAndroidUpdaterBridge() {
  try {
    if (typeof window === 'undefined' || isWindowsDesktopHost() || isRemoteControlWebHost()) return null;
    var b = window.Android || window.AndroidBridge;
    if (b && typeof b.getAppUpdateState === 'function' && typeof b.checkForAppUpdates === 'function') {
      return b;
    }
  } catch (_) {}
  return null;
}

function isAndroidNativeUpdaterAvailable() {
  return Boolean(getAndroidUpdaterBridge() && getAppUpdatesBridgeToken());
}

function formatUpdateBytes(bytes) {
  var n = Number(bytes);
  if (!isFinite(n) || n <= 0) return '';
  if (n < 1024) return n + ' B';
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
  return (n / (1024 * 1024)).toFixed(1) + ' MB';
}

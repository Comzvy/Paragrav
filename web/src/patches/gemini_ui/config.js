/**
 * patches/gemini_ui/config.js - Shared Paragrav visual design system
 * identifiers, attributes, decorator classes, and style injection helper.
 *
 * First fragment of patches/gemini_ui.js (concatenated into one IIFE with
 * tokens.js, surfaces.js, composer.js, drawer.js, sheets.js, dom-hooks.js,
 * and public-api.js).
 *
 * Note: Intentionally avoids bare top-level `return` so standalone fragment
 * syntax validation (`node --check`) passes cleanly; `public-api.js` enforces
 * single-run installation via `window.__agGeminiUiInstalled`.
 */
'use strict';

var GEMINI_ALREADY_INSTALLED = !!(
  typeof window !== 'undefined' && window.__agGeminiUiInstalled
);

var GEMINI_IDS = {
  STYLE_TOKENS: 'agy-gemini-tokens',
  STYLE_SURFACES: 'agy-gemini-surfaces',
  STYLE_COMPOSER: 'agy-gemini-composer',
  STYLE_DRAWER: 'agy-gemini-drawer',
  STYLE_SHEETS: 'agy-gemini-sheets',
  AURA_LAYER: 'agy-gemini-aura',
  WAVE_LAYER: 'agy-gemini-halftone-wave'
};

var GEMINI_ATTRS = {
  MARKER: 'data-agy-gemini',
  AURA_MODE: 'data-agy-aura',
  CUSTOM_THEME: 'data-agy-custom-theme',
  PERF_MODE: 'data-agy-perf'
};

var LITE_MOTION_STORAGE_KEY = 'paragrav.liteMotion';
var LITE_MOTION_PERF_VALUE = 'lite';
var LITE_MOTION_EVENT_NAME = 'ag-lite-motion-changed';
var _gemLiteMotionEnabled = false;
var _gemLiteMotionInitialized = false;
var _gemLiteMotionStorageBound = false;

var BAR_POS_STORAGE_KEY = 'paragrav.barPosition';
var BAR_POS_ATTR = 'data-agy-bar-pos';
var BAR_POS_EVENT_NAME = 'ag-bar-position-changed';
var _gemBarPosition = 'top';
var _gemBarPositionInitialized = false;
var _gemBarPositionStorageBound = false;

function parseGeminiLiteMotionBool(val) {
  if (val === true || val === 'true' || val === '1' || val === 1) return true;
  if (val === false || val === 'false' || val === '0' || val === 0) return false;
  return null;
}

function readInitialGeminiLiteMotion(doc) {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      var stored = window.localStorage.getItem(LITE_MOTION_STORAGE_KEY);
      var parsedStored = parseGeminiLiteMotionBool(stored);
      if (parsedStored !== null) return parsedStored;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_LITE_MOTION__ === 'boolean') {
      var seeded = window.__AG_LITE_MOTION__;
      try {
        if (window.localStorage) {
          window.localStorage.setItem(LITE_MOTION_STORAGE_KEY, seeded ? 'true' : 'false');
        }
      } catch (_) {}
      return seeded;
    }
  } catch (_) {}
  try {
    var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
    if (targetDoc && targetDoc.documentElement && typeof targetDoc.documentElement.getAttribute === 'function') {
      if (targetDoc.documentElement.getAttribute(GEMINI_ATTRS.PERF_MODE) === LITE_MOTION_PERF_VALUE) {
        return true;
      }
    }
  } catch (_) {}
  return false;
}

function applyGeminiLiteMotionAttr(doc, enabled) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return;
  var root = targetDoc.documentElement;
  try {
    if (enabled) {
      if (root.getAttribute(GEMINI_ATTRS.PERF_MODE) !== LITE_MOTION_PERF_VALUE) {
        root.setAttribute(GEMINI_ATTRS.PERF_MODE, LITE_MOTION_PERF_VALUE);
      }
    } else if (root.getAttribute(GEMINI_ATTRS.PERF_MODE) !== null) {
      root.removeAttribute(GEMINI_ATTRS.PERF_MODE);
    }
  } catch (_) {}
}

function isGeminiLiteMotionEnabled() {
  try {
    if (typeof document !== 'undefined' && document.documentElement &&
        typeof document.documentElement.getAttribute === 'function') {
      var attr = document.documentElement.getAttribute(GEMINI_ATTRS.PERF_MODE);
      if (attr === LITE_MOTION_PERF_VALUE) return true;
      if (_gemLiteMotionInitialized) return false;
    }
  } catch (_) {}
  return _gemLiteMotionEnabled === true;
}

function dispatchGeminiLiteMotionChanged(next, prev) {
  try {
    if (typeof window !== 'undefined') {
      if (typeof window.dispatchEvent === 'function') {
        var ev = typeof CustomEvent === 'function'
          ? new CustomEvent(LITE_MOTION_EVENT_NAME, { detail: { enabled: next, previous: prev } })
          : { type: LITE_MOTION_EVENT_NAME, detail: { enabled: next, previous: prev } };
        window.dispatchEvent(ev);
      }
      if (window.__agAmbientTheme && typeof window.__agAmbientTheme._onLiteMotionChanged === 'function') {
        window.__agAmbientTheme._onLiteMotionChanged(next, prev);
      }
    }
  } catch (_) {}
}

function setGeminiLiteMotionEnabled(enabled, opts) {
  var next = Boolean(enabled);
  var prev = isGeminiLiteMotionEnabled();
  _gemLiteMotionEnabled = next;
  _gemLiteMotionInitialized = true;
  try {
    if (typeof window !== 'undefined') {
      window.__AG_LITE_MOTION__ = next;
      if ((!opts || opts.persist !== false) && window.localStorage) {
        window.localStorage.setItem(LITE_MOTION_STORAGE_KEY, next ? 'true' : 'false');
      }
    }
  } catch (_) {}

  applyGeminiLiteMotionAttr(typeof document !== 'undefined' ? document : null, next);
  dispatchGeminiLiteMotionChanged(next, prev);
  return next;
}

function initGeminiLiteMotion(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!_gemLiteMotionInitialized) {
    _gemLiteMotionEnabled = readInitialGeminiLiteMotion(targetDoc);
    _gemLiteMotionInitialized = true;
  }
  applyGeminiLiteMotionAttr(targetDoc, _gemLiteMotionEnabled);

  try {
    if (typeof window !== 'undefined') {
      window.__AG_LITE_MOTION__ = _gemLiteMotionEnabled;
      window.__agLiteMotionEnabled = isGeminiLiteMotionEnabled;
      window.__agSetLiteMotionEnabled = setGeminiLiteMotionEnabled;
      if (!_gemLiteMotionStorageBound && typeof window.addEventListener === 'function') {
        _gemLiteMotionStorageBound = true;
        window.addEventListener('storage', function (ev) {
          if (!ev || ev.key !== LITE_MOTION_STORAGE_KEY) return;
          var parsed = parseGeminiLiteMotionBool(ev.newValue);
          setGeminiLiteMotionEnabled(parsed === true, { persist: false });
        }, false);
      }
    }
  } catch (_) {}
  return _gemLiteMotionEnabled;
}

function normalizeGeminiBarPosition(val) {
  if (val === null || val === undefined) return 'top';
  return String(val).trim().toLowerCase() === 'bottom' ? 'bottom' : 'top';
}

function readInitialGeminiBarPosition(doc) {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      var stored = window.localStorage.getItem(BAR_POS_STORAGE_KEY);
      if (stored !== null && stored !== undefined && String(stored).trim() !== '') {
        return normalizeGeminiBarPosition(stored);
      }
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_BAR_POSITION__ === 'string') {
      var seeded = normalizeGeminiBarPosition(window.__AG_BAR_POSITION__);
      try {
        if (window.localStorage) {
          window.localStorage.setItem(BAR_POS_STORAGE_KEY, seeded);
        }
      } catch (_) {}
      return seeded;
    }
  } catch (_) {}
  try {
    var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
    if (targetDoc && targetDoc.documentElement && typeof targetDoc.documentElement.getAttribute === 'function') {
      var attr = targetDoc.documentElement.getAttribute(BAR_POS_ATTR);
      if (attr !== null && attr !== undefined) {
        return normalizeGeminiBarPosition(attr);
      }
    }
  } catch (_) {}
  return 'top';
}

function applyGeminiBarPositionAttr(doc, position) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return;
  var root = targetDoc.documentElement;
  var normalized = normalizeGeminiBarPosition(position);
  try {
    if (normalized === 'bottom') {
      if (root.getAttribute(BAR_POS_ATTR) !== 'bottom') {
        root.setAttribute(BAR_POS_ATTR, 'bottom');
      }
    } else if (root.getAttribute(BAR_POS_ATTR) !== null) {
      root.removeAttribute(BAR_POS_ATTR);
    }
  } catch (_) {}
}

function getGeminiBarPosition() {
  return _gemBarPosition === 'bottom' ? 'bottom' : 'top';
}

function dispatchGeminiBarPositionChanged(next, prev) {
  try {
    if (typeof window !== 'undefined') {
      if (typeof window.dispatchEvent === 'function') {
        var ev = typeof CustomEvent === 'function'
          ? new CustomEvent(BAR_POS_EVENT_NAME, { detail: { position: next, previous: prev } })
          : { type: BAR_POS_EVENT_NAME, detail: { position: next, previous: prev } };
        window.dispatchEvent(ev);
      }
    }
  } catch (_) {}
}

function setGeminiBarPosition(position, opts) {
  var next = normalizeGeminiBarPosition(position);
  var prev = getGeminiBarPosition();
  _gemBarPosition = next;
  _gemBarPositionInitialized = true;
  try {
    if (typeof window !== 'undefined') {
      window.__AG_BAR_POSITION__ = next;
      if ((!opts || opts.persist !== false) && window.localStorage) {
        window.localStorage.setItem(BAR_POS_STORAGE_KEY, next);
      }
    }
  } catch (_) {}

  applyGeminiBarPositionAttr(typeof document !== 'undefined' ? document : null, next);
  dispatchGeminiBarPositionChanged(next, prev);
  return next;
}

function initGeminiBarPosition(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!_gemBarPositionInitialized) {
    _gemBarPosition = readInitialGeminiBarPosition(targetDoc);
    _gemBarPositionInitialized = true;
  }
  applyGeminiBarPositionAttr(targetDoc, _gemBarPosition);

  try {
    if (typeof window !== 'undefined') {
      window.__AG_BAR_POSITION__ = _gemBarPosition;
      window.__agGetBarPosition = getGeminiBarPosition;
      window.__agSetBarPosition = setGeminiBarPosition;
      if (!_gemBarPositionStorageBound && typeof window.addEventListener === 'function') {
        _gemBarPositionStorageBound = true;
        window.addEventListener('storage', function (ev) {
          if (!ev || ev.key !== BAR_POS_STORAGE_KEY) return;
          setGeminiBarPosition(ev.newValue, { persist: false });
        }, false);
      }
    }
  } catch (_) {}
  return _gemBarPosition;
}

var GEMINI_CLASSES = {
  HOME_ACTIVE: 'agy-gem-home-active',
  COMPOSER_FOCUSED: 'agy-gem-composer-focused',
  COMPOSER_MULTILINE: 'agy-gem-composer-multiline',
  COMPOSER_HAS_TEXT: 'agy-gem-composer-has-text',
  COMPOSER_GENERATING: 'agy-gem-composer-generating',
  COMPOSER_CAN_SEND: 'agy-gem-composer-can-send',
  DRAWER_OPEN: 'agy-gem-drawer-open',
  DRAWER_PUSHING: 'agy-gem-drawer-pushing',
  DRAWER_ANIMATING: 'agy-gem-drawer-animating',
  SETTINGS_OPEN: 'agy-gem-settings-open',
  SETTINGS_CARD: 'agy-gem-settings-card',
  POPOVER_CARD: 'agy-gem-popover-card',
  TASK_AURA: 'agy-gem-task-aura',
  WAVE_ACTIVE: 'agy-gem-wave-active',
  HDR_PILL_LEFT: 'agy-gem-hdr-pill-left',
  HDR_PILL_RIGHT: 'agy-gem-hdr-pill-right',
  HDR_TOOLBAR_JOINED: 'agy-gem-hdr-toolbar-joined'
};

/**
 * Idempotently inserts or updates a `<style id="..." data-agy-gemini="1">`
 * element inside `document.head` (falling back safely to `documentElement`
 * when called before `<head>` is available).
 */
function injectGeminiStyle(id, css) {
  if (typeof document === 'undefined' || !id) return null;
  var doc = document;
  var host = doc.head || doc.documentElement;
  if (!host || typeof doc.createElement !== 'function') return null;

  var existing = typeof doc.getElementById === 'function' ? doc.getElementById(id) : null;
  if (existing) {
    if (existing.getAttribute(GEMINI_ATTRS.MARKER) !== '1') {
      existing.setAttribute(GEMINI_ATTRS.MARKER, '1');
    }
    if (existing.textContent !== css) {
      existing.textContent = css;
    }
    if (doc.head && existing.parentNode !== doc.head) {
      doc.head.appendChild(existing);
    }
    return existing;
  }

  var style = doc.createElement('style');
  style.id = id;
  style.setAttribute(GEMINI_ATTRS.MARKER, '1');
  style.textContent = css;
  host.appendChild(style);
  return style;
}

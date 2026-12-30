/**
 * patches/web_optimizations/taps.js - eliminate 300ms double-tap delay, refine
 * touch targets/scrollbars, add immediate drag-cancellable tactile press feedback,
 * smooth focus scroll for mobile keyboards, wire native Android haptics &
 * Keep Screen On preferences with persisted Settings -> General toggles and global JS APIs.
 */
'use strict';

var TOUCH_HAPTICS_STORAGE_KEY = 'paragrav.touchVibrationEnabled';
var NATIVE_HAPTIC_PREF_ON = '__pref:touch_haptics=1';
var NATIVE_HAPTIC_PREF_OFF = '__pref:touch_haptics=0';
var HAPTICS_SECTION_ATTR = 'data-agy-haptics-setting';

var KEEP_SCREEN_ON_STORAGE_KEY = 'paragrav.keepScreenOn';
var NATIVE_KEEP_SCREEN_ON_PREF_ON = '__pref:keep_screen_on=1';
var NATIVE_KEEP_SCREEN_ON_PREF_OFF = '__pref:keep_screen_on=0';

var rawPerformTouchHaptic = null;
var rawPerformTouchHapticHost = null;
var rawPerformHapticFeedback = null;
var rawPerformHapticFeedbackHost = null;
var rawNavigatorVibrate = null;
var hapticsWrappersInstalled = false;
var touchHapticsEnabled = readInitialTouchHapticsEnabled();
var keepScreenOnEnabled = readInitialKeepScreenOnEnabled();

function parseTouchHapticsBool(val) {
  if (val === false || val === 'false' || val === '0' || val === 0) return false;
  if (val === true || val === 'true' || val === '1' || val === 1) return true;
  return null;
}

function readInitialTouchHapticsEnabled() {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      var stored = window.localStorage.getItem(TOUCH_HAPTICS_STORAGE_KEY);
      var parsedStored = parseTouchHapticsBool(stored);
      if (parsedStored !== null) return parsedStored;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_TOUCH_HAPTICS_ENABLED__ === 'boolean') {
      var nativeInitial = window.__AG_TOUCH_HAPTICS_ENABLED__;
      try {
        if (window.localStorage) {
          window.localStorage.setItem(TOUCH_HAPTICS_STORAGE_KEY, nativeInitial ? 'true' : 'false');
        }
      } catch (_) {}
      return nativeInitial;
    }
  } catch (_) {}
  return true;
}

function isTouchHapticsEnabled() {
  return touchHapticsEnabled !== false;
}

function readInitialKeepScreenOnEnabled() {
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_KEEP_SCREEN_ON__ === 'boolean') {
      var nativeInitial = window.__AG_KEEP_SCREEN_ON__;
      try {
        if (window.localStorage) {
          window.localStorage.setItem(KEEP_SCREEN_ON_STORAGE_KEY, nativeInitial ? 'true' : 'false');
        }
      } catch (_) {}
      return nativeInitial;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      var stored = window.localStorage.getItem(KEEP_SCREEN_ON_STORAGE_KEY);
      var parsedStored = parseTouchHapticsBool(stored);
      if (parsedStored !== null) return parsedStored;
    }
  } catch (_) {}
  return false;
}

function isKeepScreenOnEnabled() {
  return keepScreenOnEnabled === true;
}

function isNativeHapticPrefDirective(type) {
  if (typeof type !== 'string') return false;
  var s = type.trim().toLowerCase();
  return s === NATIVE_HAPTIC_PREF_ON ||
    s === NATIVE_HAPTIC_PREF_OFF ||
    s === '__pref:touch_haptics=true' ||
    s === '__pref:touch_haptics=false' ||
    s === NATIVE_KEEP_SCREEN_ON_PREF_ON ||
    s === NATIVE_KEEP_SCREEN_ON_PREF_OFF ||
    s === '__pref:keep_screen_on=true' ||
    s === '__pref:keep_screen_on=false';
}

function getNativeBridgeTokenSafe() {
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

function captureRawHapticMethods() {
  try {
    var hosts = [];
    if (typeof window !== 'undefined') {
      if (window.AndroidBridge) hosts.push(window.AndroidBridge);
      if (window.Android && hosts.indexOf(window.Android) === -1) hosts.push(window.Android);
    }
    for (var i = 0; i < hosts.length; i++) {
      var h = hosts[i];
      if (!rawPerformTouchHaptic && typeof h.performTouchHaptic === 'function' && !h.performTouchHaptic.__agHapticWrapped) {
        rawPerformTouchHaptic = h.performTouchHaptic;
        rawPerformTouchHapticHost = h;
      }
      if (!rawPerformHapticFeedback && typeof h.performHapticFeedback === 'function' && !h.performHapticFeedback.__agHapticWrapped) {
        rawPerformHapticFeedback = h.performHapticFeedback;
        rawPerformHapticFeedbackHost = h;
      }
    }
  } catch (_) {}
  try {
    if (!rawNavigatorVibrate && typeof navigator !== 'undefined' && navigator &&
        typeof navigator.vibrate === 'function' && !navigator.vibrate.__agHapticWrapped) {
      rawNavigatorVibrate = navigator.vibrate;
    }
  } catch (_) {}
}

function syncNativeTouchHapticsPref(enabled) {
  try {
    captureRawHapticMethods();
    var token = getNativeBridgeTokenSafe();
    if (!token) return false;
    var directive = enabled ? NATIVE_HAPTIC_PREF_ON : NATIVE_HAPTIC_PREF_OFF;
    if (rawPerformHapticFeedback && rawPerformHapticFeedbackHost) {
      rawPerformHapticFeedback.call(rawPerformHapticFeedbackHost, token, directive);
      return true;
    }
    var bridge = (typeof window !== 'undefined') ? (window.Android || window.AndroidBridge) : null;
    if (bridge && typeof bridge.performHapticFeedback === 'function') {
      bridge.performHapticFeedback(token, directive);
      return true;
    }
  } catch (_) {}
  return false;
}

function syncNativeKeepScreenOnPref(enabled) {
  try {
    captureRawHapticMethods();
    var token = getNativeBridgeTokenSafe();
    if (!token) return false;
    var directive = enabled ? NATIVE_KEEP_SCREEN_ON_PREF_ON : NATIVE_KEEP_SCREEN_ON_PREF_OFF;
    if (rawPerformHapticFeedback && rawPerformHapticFeedbackHost) {
      rawPerformHapticFeedback.call(rawPerformHapticFeedbackHost, token, directive);
      return true;
    }
    var bridge = (typeof window !== 'undefined') ? (window.Android || window.AndroidBridge) : null;
    if (bridge && typeof bridge.performHapticFeedback === 'function') {
      bridge.performHapticFeedback(token, directive);
      return true;
    }
  } catch (_) {}
  return false;
}

function installHapticGuards() {
  captureRawHapticMethods();
  if (hapticsWrappersInstalled) return;
  hapticsWrappersInstalled = true;

  // Guard navigator.vibrate when touch vibration is disabled
  try {
    if (typeof navigator !== 'undefined' && navigator && typeof navigator.vibrate === 'function' && !navigator.vibrate.__agHapticWrapped) {
      var origVibrate = rawNavigatorVibrate || navigator.vibrate;
      var guardedVibrate = function () {
        if (!isTouchHapticsEnabled()) return false;
        return origVibrate.apply(navigator, arguments);
      };
      guardedVibrate.__agHapticWrapped = true;
      try {
        navigator.vibrate = guardedVibrate;
      } catch (_) {
        try {
          Object.defineProperty(navigator, 'vibrate', {
            value: guardedVibrate,
            configurable: true,
            writable: true
          });
        } catch (__) {}
      }
    }
  } catch (_) {}

  // Best-effort JS guard wrappers on window.AndroidBridge / window.Android
  // (Chromium Gin JavaBridgeObject may keep native properties non-writable, in which
  // case AndroidBridge.kt natively enforces the exact same synced preference).
  try {
    var hosts = [];
    if (typeof window !== 'undefined') {
      if (window.AndroidBridge) hosts.push(window.AndroidBridge);
      if (window.Android && hosts.indexOf(window.Android) === -1) hosts.push(window.Android);
    }
    for (var i = 0; i < hosts.length; i++) {
      (function (host) {
        try {
          if (typeof host.performTouchHaptic === 'function' && !host.performTouchHaptic.__agHapticWrapped) {
            var origTouch = host.performTouchHaptic;
            var guardedTouch = function (kind) {
              if (!isTouchHapticsEnabled()) return;
              return origTouch.call(host, kind);
            };
            guardedTouch.__agHapticWrapped = true;
            try { host.performTouchHaptic = guardedTouch; } catch (_) {}
          }
        } catch (_) {}
        try {
          if (typeof host.performHapticFeedback === 'function' && !host.performHapticFeedback.__agHapticWrapped) {
            var origFeedback = host.performHapticFeedback;
            var guardedFeedback = function (token, type) {
              if (!isTouchHapticsEnabled() && !isNativeHapticPrefDirective(type)) return;
              return origFeedback.call(host, token, type);
            };
            guardedFeedback.__agHapticWrapped = true;
            try { host.performHapticFeedback = guardedFeedback; } catch (_) {}
          }
        } catch (_) {}
      })(hosts[i]);
    }
  } catch (_) {}
}

function isWindowsDesktopHost() {
  try {
    if (typeof window !== 'undefined' && window.__AG_DESKTOP_PLATFORM__ === 'windows') return true;
    if (typeof document !== 'undefined' && document.documentElement &&
        document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows') {
      return true;
    }
  } catch (_) {}
  return false;
}

function triggerNativeHaptic(type) {
  if (!isTouchHapticsEnabled() || isWindowsDesktopHost()) return;
  try {
    captureRawHapticMethods();
    var token = getNativeBridgeTokenSafe();
    if (rawPerformHapticFeedback && rawPerformHapticFeedbackHost) {
      rawPerformHapticFeedback.call(rawPerformHapticFeedbackHost, token, type || 'tap');
      return;
    }
    var a = window.Android || window.AndroidBridge;
    if (a && typeof a.performHapticFeedback === 'function') {
      a.performHapticFeedback(token, type || 'tap');
    }
  } catch (e) {}
}

function triggerTouchHapticRaw(kind) {
  try {
    captureRawHapticMethods();
    var k = String(kind || 'light');
    if (rawPerformTouchHaptic && rawPerformTouchHapticHost) {
      rawPerformTouchHaptic.call(rawPerformTouchHapticHost, k);
      return;
    }
    if (window.AndroidBridge && typeof window.AndroidBridge.performTouchHaptic === 'function') {
      window.AndroidBridge.performTouchHaptic(k);
      return;
    }
    if (window.Android && typeof window.Android.performTouchHaptic === 'function') {
      window.Android.performTouchHaptic(k);
      return;
    }
    var token = getNativeBridgeTokenSafe();
    var mapped = k === 'clock_tick' ? 'tick' : 'tap';
    if (rawPerformHapticFeedback && rawPerformHapticFeedbackHost) {
      rawPerformHapticFeedback.call(rawPerformHapticFeedbackHost, token, mapped);
      return;
    }
    var a = window.Android || window.AndroidBridge;
    if (a && typeof a.performHapticFeedback === 'function') {
      a.performHapticFeedback(token, mapped);
    }
  } catch (e) {}
}

function triggerTouchHaptic(kind) {
  if (!isTouchHapticsEnabled() || isWindowsDesktopHost()) return;
  triggerTouchHapticRaw(kind);
}

function dispatchTouchHapticsChanged(next, prev) {
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof CustomEvent === 'function') {
      window.dispatchEvent(new CustomEvent('ag-touch-haptics-changed', {
        detail: { enabled: next, previous: prev }
      }));
    }
  } catch (_) {}
}

function setTouchHapticsEnabled(enabled, opts) {
  var next = Boolean(enabled);
  var prev = isTouchHapticsEnabled();
  touchHapticsEnabled = next;
  try {
    if (typeof window !== 'undefined') {
      window.__AG_TOUCH_HAPTICS_ENABLED__ = next;
      if (window.localStorage) {
        window.localStorage.setItem(TOUCH_HAPTICS_STORAGE_KEY, next ? 'true' : 'false');
      }
    }
  } catch (_) {}

  syncNativeTouchHapticsPref(next);
  dispatchTouchHapticsChanged(next, prev);

  var shouldPulse = next && (!opts || opts.pulse !== false);
  if (shouldPulse) {
    triggerTouchHapticRaw('confirm');
  }
  return next;
}

function dispatchKeepScreenOnChanged(next, prev) {
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof CustomEvent === 'function') {
      window.dispatchEvent(new CustomEvent('ag-keep-screen-on-changed', {
        detail: { enabled: next, previous: prev }
      }));
    }
  } catch (_) {}
}

function setKeepScreenOnEnabled(enabled) {
  var next = Boolean(enabled);
  var prev = isKeepScreenOnEnabled();
  keepScreenOnEnabled = next;
  try {
    if (typeof window !== 'undefined') {
      window.__AG_KEEP_SCREEN_ON__ = next;
      if (window.localStorage) {
        window.localStorage.setItem(KEEP_SCREEN_ON_STORAGE_KEY, next ? 'true' : 'false');
      }
    }
  } catch (_) {}

  syncNativeKeepScreenOnPref(next);
  dispatchKeepScreenOnChanged(next, prev);
  return next;
}

function exposeTouchHapticsApi() {
  try {
    if (typeof window === 'undefined') return;
    window.__agTouchHapticsEnabled = isTouchHapticsEnabled;
    window.__agSetTouchHapticsEnabled = setTouchHapticsEnabled;
    window.__agTriggerTouchHaptic = triggerTouchHaptic;
    window.__agKeepScreenOnEnabled = isKeepScreenOnEnabled;
    window.__agSetKeepScreenOnEnabled = setKeepScreenOnEnabled;
  } catch (_) {}
}

function installTaps(doc) {
  try {
    installHapticGuards();
    exposeTouchHapticsApi();
    var initialSynced = syncNativeTouchHapticsPref(isTouchHapticsEnabled());
    var initialKeepScreenOnSynced = syncNativeKeepScreenOnPref(isKeepScreenOnEnabled());

    var style = doc.createElement('style');
    style.setAttribute('data-agy', 'web-optimizations');
    style.textContent = [
      'button,a,[role="button"],[role="tab"],[role="menuitem"],[role="option"],input,select,textarea,summary{',
      '  touch-action:manipulation;',
      '  -webkit-tap-highlight-color:transparent;',
      '}',
      'button,[role="button"],[role="tab"],[role="menuitem"]{',
      '  user-select:none;',
      '  -webkit-user-select:none;',
      '}',
      ':where(button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary){',
      '  transition:scale 120ms cubic-bezier(0.22, 1, 0.36, 1),transform 120ms cubic-bezier(0.22, 1, 0.36, 1),opacity 120ms ease-out,background-color 120ms ease,border-color 120ms ease,color 120ms ease;',
      '}',
      '@supports (scale: 1) {',
      '  button.agy-touch-pressed:not(:disabled),',
      '  [role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      '  [role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      '  [role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      '  a[href].agy-touch-pressed,',
      '  summary.agy-touch-pressed {',
      '    transition:scale 65ms ease-out,opacity 65ms ease-out;',
      '    scale:0.97;',
      '    opacity:0.78;',
      '  }',
      '  @media (hover: hover) {',
      '    html:not([data-agy-desktop-platform="windows"]) button:active:not(:disabled):not(.agy-touch-drag-canceled),',
      '    html:not([data-agy-desktop-platform="windows"]) [role="button"]:active:not([aria-disabled="true"]):not(.agy-touch-drag-canceled){',
      '      transition:scale 65ms ease-out,opacity 65ms ease-out;',
      '      scale:0.97;',
      '    }',
      '  }',
      '  .agy-touch-drag-canceled {',
      '    scale:1 !important;',
      '  }',
      '}',
      '@supports not (scale: 1) {',
      '  button.agy-touch-pressed:not(:disabled),',
      '  [role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      '  [role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      '  [role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      '  a[href].agy-touch-pressed,',
      '  summary.agy-touch-pressed {',
      '    transition:transform 65ms ease-out,opacity 65ms ease-out;',
      '    transform:scale3d(0.97, 0.97, 1);',
      '    opacity:0.78;',
      '  }',
      '  @media (hover: hover) {',
      '    html:not([data-agy-desktop-platform="windows"]) button:active:not(:disabled):not(.agy-touch-drag-canceled),',
      '    html:not([data-agy-desktop-platform="windows"]) [role="button"]:active:not([aria-disabled="true"]):not(.agy-touch-drag-canceled){',
      '      transition:transform 65ms ease-out,opacity 65ms ease-out;',
      '      transform:scale3d(0.97, 0.97, 1);',
      '    }',
      '  }',
      '  .agy-touch-drag-canceled {',
      '    transform:none !important;',
      '  }',
      '}',
      '@media (hover: hover) {',
      '  ::-webkit-scrollbar-thumb:hover{background:transparent;}',
      '}',
      '#agy-win-controls button,#agy-desktop-statusbar button,#agy-app-menu button,[data-agy-desktop-native] button {',
      '  scale:none !important;',
      '}',
      '[data-agy-swipe-managed="1"] button,',
      '[data-agy-swipe-managed="1"] [role="button"],',
      '[data-agy-swipe-managed="1"] [role="tab"],',
      '[data-agy-swipe-managed="1"] [role="menuitem"],',
      '[data-agy-swipe-managed="1"] a[href],',
      '[data-agy-swipe-managed="1"] summary,',
      '[data-agy-swipe-backdrop="1"] button,',
      '[data-agy-swipe-backdrop="1"] [role="button"],',
      '[data-agy-swipe-backdrop="1"] [role="tab"],',
      '[data-agy-swipe-backdrop="1"] [role="menuitem"],',
      '[data-agy-swipe-backdrop="1"] a[href],',
      '[data-agy-swipe-backdrop="1"] summary,',
      '[data-bottom-sheet-popup] button,',
      '[data-bottom-sheet-popup] [role="button"],',
      '[data-bottom-sheet-popup] [role="tab"],',
      '[data-bottom-sheet-popup] [role="menuitem"],',
      '[data-bottom-sheet-popup] a[href],',
      '[data-bottom-sheet-popup] summary,',
      '[data-popover-popup] button,',
      '[data-popover-popup] [role="button"],',
      '[data-popover-popup] [role="tab"],',
      '[data-popover-popup] [role="menuitem"],',
      '[data-popover-popup] a[href],',
      '[data-popover-popup] summary {',
      '  transition:background-color 120ms ease,border-color 120ms ease,color 120ms ease;',
      '}',
      '[data-agy-swipe-managed="1"] .agy-touch-pressed,',
      '[data-agy-swipe-managed="1"] button:active,',
      '[data-agy-swipe-managed="1"] [role="button"]:active,',
      '[data-agy-swipe-managed="1"] [role="tab"]:active,',
      '[data-agy-swipe-managed="1"] [role="menuitem"]:active,',
      '[data-agy-swipe-managed="1"] a[href]:active,',
      '[data-agy-swipe-managed="1"] summary:active,',
      '[data-agy-swipe-backdrop="1"] .agy-touch-pressed,',
      '[data-agy-swipe-backdrop="1"] button:active,',
      '[data-agy-swipe-backdrop="1"] [role="button"]:active,',
      '[data-agy-swipe-backdrop="1"] [role="tab"]:active,',
      '[data-agy-swipe-backdrop="1"] [role="menuitem"]:active,',
      '[data-agy-swipe-backdrop="1"] a[href]:active,',
      '[data-agy-swipe-backdrop="1"] summary:active,',
      '[data-bottom-sheet-popup] .agy-touch-pressed,',
      '[data-bottom-sheet-popup] button:active,',
      '[data-bottom-sheet-popup] [role="button"]:active,',
      '[data-bottom-sheet-popup] [role="tab"]:active,',
      '[data-bottom-sheet-popup] [role="menuitem"]:active,',
      '[data-bottom-sheet-popup] a[href]:active,',
      '[data-bottom-sheet-popup] summary:active,',
      '[data-popover-popup] .agy-touch-pressed,',
      '[data-popover-popup] button:active,',
      '[data-popover-popup] [role="button"]:active,',
      '[data-popover-popup] [role="tab"]:active,',
      '[data-popover-popup] [role="menuitem"]:active,',
      '[data-popover-popup] a[href]:active,',
      '[data-popover-popup] summary:active {',
      '  transition:background-color 120ms ease,border-color 120ms ease,color 120ms ease;',
      '  scale:none !important;',
      '  transform:none !important;',
      '  opacity:1 !important;',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary{ transition:none; }',
      '  .agy-touch-pressed { scale:none !important; transform:none !important; }',
      '}',
      'html[data-agy-perf="lite"] :where(button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary){',
      '  transition:scale 75ms cubic-bezier(0.22, 1, 0.36, 1),transform 75ms cubic-bezier(0.22, 1, 0.36, 1),opacity 75ms ease-out;',
      '}',
      'html[data-agy-perf="lite"] button.agy-touch-pressed:not(:disabled),',
      'html[data-agy-perf="lite"] [role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      'html[data-agy-perf="lite"] [role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      'html[data-agy-perf="lite"] [role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      'html[data-agy-perf="lite"] a[href].agy-touch-pressed,',
      'html[data-agy-perf="lite"] summary.agy-touch-pressed {',
      '  transition:scale 45ms ease-out,transform 45ms ease-out,opacity 45ms ease-out;',
      '}',
      'pre,code,.xterm,.monaco-editor,[data-testid="chat-container"],.prose{',
      '  user-select:text;',
      '  -webkit-user-select:text;',
      '}',
      '::-webkit-scrollbar,',
      '[data-native-scrollbar]::-webkit-scrollbar,',
      '.md-table-scroll::-webkit-scrollbar {',
      '  display:none !important;',
      '  width:0 !important;',
      '  height:0 !important;',
      '}',
      '::-webkit-scrollbar-track,',
      '::-webkit-scrollbar-thumb,',
      '::-webkit-scrollbar-corner,',
      '[data-native-scrollbar]::-webkit-scrollbar-thumb,',
      '.md-table-scroll::-webkit-scrollbar-thumb {',
      '  display:none !important;',
      '  background:transparent !important;',
      '}',
      'html, body, [data-native-scrollbar], .md-table-scroll {',
      '  scrollbar-width:none !important;',
      '  -ms-overflow-style:none !important;',
      '}',
      '[data-overlay-scrollbar-track] {',
      '  display:none !important;',
      '  opacity:0 !important;',
      '  visibility:hidden !important;',
      '  pointer-events:none !important;',
      '}',
      'body.agy-gem-drawer-pushing > [data-overlay-scrollbar-track],',
      'body.agy-gem-right-pushing > [data-overlay-scrollbar-track],',
      'body.agy-gem-settings-drawer-pushing > [data-overlay-scrollbar-track],',
      'html.agy-drawer-dragging > body > [data-overlay-scrollbar-track],',
      'html.agy-sheet-dragging > body > [data-overlay-scrollbar-track],',
      'html.agy-swipe-active > body > [data-overlay-scrollbar-track] {',
      '  visibility:hidden !important;',
      '  pointer-events:none !important;',
      '}',
      '@media (pointer: coarse) {',
      '  [data-testid="media-modal-close"] {',
      '    min-width:44px;',
      '    min-height:44px;',
      '  }',
      '  [data-testid="mobile-title-bar"] [data-testid="sidebar-toggle"],',
      '  [data-testid="app-icon-new-conversation-button"] {',
      '    position:relative;',
      '    min-width:36px;',
      '    min-height:36px;',
      '  }',
      '  .settings-modal-container > button[aria-label="Close"],',
      '  .settings-modal-container > button[aria-label="Close (Esc)"] {',
      '    min-width:36px;',
      '    min-height:36px;',
      '  }',
      '  [data-testid="mobile-title-bar"] [data-testid="sidebar-toggle"]::after,',
      '  [data-testid="app-icon-new-conversation-button"]::after,',
      '  .settings-modal-container > button[aria-label="Close"]::after,',
      '  .settings-modal-container > button[aria-label="Close (Esc)"]::after {',
      '    content:"";',
      '    position:absolute;',
      '    inset:-4px;',
      '  }',
      '  [role="tab"]:not([data-testid="featured-carousel-member-tile"]):not(.h-7):not(.absolute):not(.fixed) {',
      '    position:relative;',
      '    min-height:32px;',
      '  }',
      '  [role="tab"]:not([data-testid="featured-carousel-member-tile"]):not(.h-7)::after {',
      '    content:"";',
      '    position:absolute;',
      '    inset:-6px 0;',
      '  }',
      '}'
    ].join('\n');
    (doc.head || doc.documentElement).appendChild(style);

    var lastHapticMs = 0;
    var menuTouch = null;
    var lastMenuSyntheticClickMs = 0;
    var pressedState = null;
    var pressMoveArmed = false;
    var PRESS_CANCEL_SLOP_SQ = 64; // 8px drag slop cancels press scale immediately
    var PRESS_DEFER_MS = 36;       // defer press class past initial scroll-slop window
    var QUICK_TAP_FLASH_MS = 55;
    var canHoverDevice = false;
    var coarsePointerMql = null;
    var reducedMotionMql = null;
    try {
      if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
        canHoverDevice = Boolean(window.matchMedia('(hover: hover)').matches);
        coarsePointerMql = window.matchMedia('(pointer: coarse)');
        reducedMotionMql = window.matchMedia('(prefers-reduced-motion: reduce)');
      }
    } catch (_) {}

    function isLitePerfMode() {
      try {
        if (doc && doc.documentElement && doc.documentElement.getAttribute('data-agy-perf') === 'lite') return true;
        if (typeof window !== 'undefined' && typeof window.__agLiteMotionEnabled === 'function' && window.__agLiteMotionEnabled()) {
          return true;
        }
      } catch (_) {}
      return false;
    }

    function isGestureDraggingNow() {
      var rootCls = doc.documentElement && doc.documentElement.classList;
      return Boolean(rootCls && (rootCls.contains('agy-drawer-dragging') || rootCls.contains('agy-sheet-dragging')));
    }

    function isEditableEl(el) {
      if (!el) return false;
      if (el.isContentEditable) return true;
      var tag = (el.tagName || '').toLowerCase();
      return tag === 'textarea' || tag === 'input' || tag === 'select';
    }

    function onPressTouchMove(ev) {
      try {
        if (!pressedState) {
          disarmPressMove();
          return;
        }
        if (!ev.touches || ev.touches.length !== 1) {
          clearPressedFeedback(true);
          return;
        }
        var touch = ev.touches[0];
        var dx = touch.clientX - pressedState.x;
        var dy = touch.clientY - pressedState.y;
        if ((dx * dx + dy * dy) > PRESS_CANCEL_SLOP_SQ) {
          clearPressedFeedback(true);
        }
      } catch (_) {}
    }

    function armPressMove() {
      if (pressMoveArmed) return;
      pressMoveArmed = true;
      doc.addEventListener('touchmove', onPressTouchMove, { passive: true, capture: true });
    }

    function disarmPressMove() {
      if (!pressMoveArmed) return;
      if (typeof doc.removeEventListener === 'function') {
        doc.removeEventListener('touchmove', onPressTouchMove, true);
        pressMoveArmed = false;
      }
    }

    function clearPressedFeedback(keepDragCanceled) {
      disarmPressMove();
      if (!pressedState) return;
      var state = pressedState;
      pressedState = null;
      if (state.timer) {
        clearTimeout(state.timer);
        state.timer = 0;
      }
      var el = state.el;
      if (!el || !el.classList) return;
      try {
        if (state.applied) {
          el.classList.remove('agy-touch-pressed');
        }
        if (keepDragCanceled && canHoverDevice && !isWindowsDesktopHost()) {
          el.classList.add('agy-touch-drag-canceled');
          setTimeout(function () {
            try { if (el.classList) el.classList.remove('agy-touch-drag-canceled'); } catch (_) {}
          }, 180);
        } else if (canHoverDevice) {
          el.classList.remove('agy-touch-drag-canceled');
        }
      } catch (_) {}
    }

    function releasePressedFeedback() {
      disarmPressMove();
      if (!pressedState) return;
      var state = pressedState;
      pressedState = null;
      if (state.timer) {
        clearTimeout(state.timer);
        state.timer = 0;
      }
      var el = state.el;
      if (!el || !el.classList) return;
      try {
        if (state.applied) {
          el.classList.remove('agy-touch-pressed');
          if (canHoverDevice) el.classList.remove('agy-touch-drag-canceled');
        } else if (!isLitePerfMode() && !isGestureDraggingNow() && el.isConnected !== false) {
          // Crisp brief tactile feedback on fast taps (< PRESS_DEFER_MS) that did not scroll
          el.classList.add('agy-touch-pressed');
          setTimeout(function () {
            try {
              if (el.classList && (!pressedState || pressedState.el !== el)) {
                el.classList.remove('agy-touch-pressed');
              }
            } catch (_) {}
          }, QUICK_TAP_FLASH_MS);
        }
      } catch (_) {}
    }

    function getComposerMenuTrigger(target) {
      if (!target || typeof target.closest !== 'function') return null;
      return target.closest(
        'button[data-testid="chat-composer-attach"],' +
        'button[data-testid$="-composer-attach"],' +
        'button[aria-label="Add context"],' +
        'button[data-testid="model-selector-trigger"],' +
        'button[data-testid="permissions-selector-trigger"]'
      );
    }

    function isComposerTriggerDisabled(btn) {
      return !btn || Boolean(btn.disabled) || btn.getAttribute('aria-disabled') === 'true';
    }

    function isComposerMenuOpen(btn) {
      try {
        if (btn && (btn.getAttribute('aria-expanded') === 'true' || btn.hasAttribute('data-popup-open'))) {
          return true;
        }
        return Boolean(
          doc.querySelector(
            '[data-testid="model-selector-panel"],[data-testid="permissions-menu"],[role="menu"][data-open],[role="dialog"][data-open]'
          )
        );
      } catch (_) {
        return false;
      }
    }

    doc.addEventListener('pointerdown', function (ev) {
      try {
        if (!isTouchHapticsEnabled() || isWindowsDesktopHost()) return;
        if (ev && ev.pointerType === 'mouse') return;
        var now = Date.now();
        if (now - lastHapticMs < 45) return;
        var t = ev.target;
        if (!t || typeof t.closest !== 'function') return;
        if (t.closest('[' + HAPTICS_SECTION_ATTR + '="1"]')) return;
        var interactive = t.closest('button,[role="button"],[role="tab"],[role="menuitem"],[role="option"],[role="switch"],a[href],summary');
        if (interactive && !interactive.disabled && interactive.getAttribute('aria-disabled') !== 'true') {
          lastHapticMs = now;
          var role = interactive.getAttribute ? interactive.getAttribute('role') : '';
          var kind = (role === 'tab' || role === 'menuitem' || role === 'option' || role === 'switch') ? 'clock_tick' : 'light';
          triggerTouchHaptic(kind);
        }
      } catch (_) {}
    }, { passive: true, capture: true });

    // Deferred tactile press feedback (.agy-touch-pressed) that avoids class churn on taps
    // that turn into scrolls (> 8px slop), plus composer menu IME guard.
    doc.addEventListener('touchstart', function (ev) {
      try {
        if (!ev.touches || ev.touches.length !== 1) {
          menuTouch = null;
          clearPressedFeedback(false);
          return;
        }
        var touch = ev.touches[0];
        var rawTarget = ev.target && ev.target.nodeType === 1 ? ev.target : (ev.target && ev.target.parentElement);

        clearPressedFeedback(false);
        if (!isGestureDraggingNow() && rawTarget && typeof rawTarget.closest === 'function') {
          var skipDesktopChrome = isWindowsDesktopHost() &&
            Boolean(rawTarget.closest('#agy-win-controls,#agy-desktop-statusbar,#agy-app-menu,[data-agy-desktop-native]'));
          if (!skipDesktopChrome) {
            var pressable = rawTarget.closest('button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary');
            if (pressable && !pressable.disabled && pressable.getAttribute('aria-disabled') !== 'true' && pressable.classList &&
                !pressable.closest('[data-agy-swipe-managed="1"],[data-agy-swipe-backdrop="1"],[data-bottom-sheet-popup],[data-popover-popup]')) {
              var nextState = {
                el: pressable,
                x: touch.clientX,
                y: touch.clientY,
                applied: false,
                timer: 0
              };
              pressedState = nextState;
              armPressMove();
              nextState.timer = setTimeout(function () {
                nextState.timer = 0;
                if (pressedState !== nextState) return;
                if (nextState.el.isConnected === false || isGestureDraggingNow()) {
                  clearPressedFeedback(false);
                  return;
                }
                try {
                  if (canHoverDevice) nextState.el.classList.remove('agy-touch-drag-canceled');
                  nextState.el.classList.add('agy-touch-pressed');
                  nextState.applied = true;
                } catch (_) {}
              }, PRESS_DEFER_MS);
            }
          }
        }

        var btn = getComposerMenuTrigger(rawTarget);
        if (isComposerTriggerDisabled(btn)) { menuTouch = null; return; }
        var kbOpenAttr = doc.documentElement && doc.documentElement.getAttribute('data-agy-kb-open') === 'true';
        menuTouch = {
          btn: btn,
          x: touch.clientX,
          y: touch.clientY,
          time: Date.now(),
          wasEditable: isEditableEl(doc.activeElement) || kbOpenAttr,
          clicked: false
        };
      } catch (_) {}
    }, { passive: true, capture: true });

    doc.addEventListener('mousedown', function (ev) {
      try {
        var btn = getComposerMenuTrigger(ev.target);
        if (btn && !isComposerTriggerDisabled(btn) && isEditableEl(doc.activeElement)) {
          ev.preventDefault();
        }
      } catch (_) {}
    }, { passive: false, capture: true });

    doc.addEventListener('click', function (ev) {
      try {
        var btn = getComposerMenuTrigger(ev.target);
        if (!btn) return;
        var now = Date.now();
        if (ev.isTrusted && (now - lastMenuSyntheticClickMs < 140)) {
          ev.preventDefault();
          ev.stopPropagation();
          return;
        }
        if (menuTouch && menuTouch.btn === btn && ev.isTrusted) {
          menuTouch.clicked = true;
        }
        if (isEditableEl(doc.activeElement)) {
          doc.activeElement.blur();
        }
      } catch (_) {}
    }, true);

    doc.addEventListener('touchend', function (ev) {
      try {
        releasePressedFeedback();
        var state = menuTouch;
        if (!state || !ev.changedTouches || ev.changedTouches.length === 0) return;
        var touch = ev.changedTouches[0];
        var dt = Date.now() - state.time;
        var dx = touch.clientX - state.x;
        var dy = touch.clientY - state.y;
        if (dt > 600 || (dx * dx + dy * dy) > 196) {
          menuTouch = null;
          return;
        }
        setTimeout(function () {
          try {
            if (state.wasEditable && state.btn && state.btn.isConnected &&
                !isComposerTriggerDisabled(state.btn) &&
                (!state.clicked || !isComposerMenuOpen(state.btn))) {
              if (isEditableEl(doc.activeElement)) {
                doc.activeElement.blur();
              }
              lastMenuSyntheticClickMs = Date.now();
              state.btn.click();
              setTimeout(function () {
                try {
                  if (state.btn && state.btn.isConnected &&
                      !isComposerTriggerDisabled(state.btn) &&
                      !isComposerMenuOpen(state.btn)) {
                    lastMenuSyntheticClickMs = Date.now();
                    state.btn.click();
                  }
                } catch (_) {}
              }, 40);
            }
          } catch (_) {}
          if (menuTouch === state) menuTouch = null;
        }, 80);
      } catch (_) {}
    }, { passive: true, capture: true });

    doc.addEventListener('touchcancel', function () {
      menuTouch = null;
      clearPressedFeedback(false);
    }, { passive: true, capture: true });

    // Smooth gentle focus scroll when inputs focus on mobile keyboards
    var focusScrollTimer = 0;
    doc.addEventListener('focusin', function (ev) {
      try {
        var el = ev && ev.target;
        if (!el || !isEditableEl(el) || typeof el.scrollIntoView !== 'function') return;
        if (el.closest && el.closest('.xterm')) return;
        var isCoarse = false;
        if (isWindowsDesktopHost()) return;
        try {
          isCoarse = Boolean(
            (coarsePointerMql && coarsePointerMql.matches) ||
            (doc.documentElement && doc.documentElement.getAttribute('data-agy-narrow') === 'true') ||
            ('ontouchstart' in window)
          );
        } catch (_) {}
        if (!isCoarse) return;
        if (focusScrollTimer) clearTimeout(focusScrollTimer);
        focusScrollTimer = setTimeout(function () {
          focusScrollTimer = 0;
          try {
            if (doc.activeElement === el && el.isConnected !== false) {
              if (typeof window !== 'undefined' &&
                  typeof window.__agIsElementVisibleInViewport === 'function' &&
                  window.__agIsElementVisibleInViewport(el)) {
                return;
              }
              var useInstant = isLitePerfMode() || Boolean(reducedMotionMql && reducedMotionMql.matches);
              el.scrollIntoView({ block: 'nearest', behavior: useInstant ? 'auto' : 'smooth' });
            }
          } catch (_) {}
        }, 120);
      } catch (_) {}
    }, { passive: true, capture: true });

    // Keep Touch Vibration & Keep Screen On preferences synced across storage events
    try {
      if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
        window.addEventListener('storage', function (ev) {
          if (!ev) return;
          if (ev.key === TOUCH_HAPTICS_STORAGE_KEY) {
            var prev = isTouchHapticsEnabled();
            var parsed = parseTouchHapticsBool(ev.newValue);
            if (parsed === null) parsed = true;
            touchHapticsEnabled = parsed;
            try { window.__AG_TOUCH_HAPTICS_ENABLED__ = parsed; } catch (_) {}
            syncNativeTouchHapticsPref(parsed);
            dispatchTouchHapticsChanged(parsed, prev);
          } else if (ev.key === KEEP_SCREEN_ON_STORAGE_KEY) {
            var prevKeep = isKeepScreenOnEnabled();
            var parsedKeep = parseTouchHapticsBool(ev.newValue);
            if (parsedKeep === null) parsedKeep = false;
            keepScreenOnEnabled = parsedKeep;
            try { window.__AG_KEEP_SCREEN_ON__ = parsedKeep; } catch (_) {}
            syncNativeKeepScreenOnPref(parsedKeep);
            dispatchKeepScreenOnChanged(parsedKeep, prevKeep);
          }
        });
      }
    } catch (_) {}

    // Ensure native Kotlin haptics & keep-screen-on preferences stay synced once the bridge
    // token is ready (Settings -> General toggles themselves are rendered natively by React).
    function ensureInitialNativeHapticsSync() {
      if (!initialSynced) {
        initialSynced = syncNativeTouchHapticsPref(isTouchHapticsEnabled());
      }
      if (!initialKeepScreenOnSynced) {
        initialKeepScreenOnSynced = syncNativeKeepScreenOnPref(isKeepScreenOnEnabled());
      }
    }

    if (doc.readyState === 'loading' && typeof doc.addEventListener === 'function') {
      doc.addEventListener('DOMContentLoaded', ensureInitialNativeHapticsSync, { once: true });
    } else {
      setTimeout(ensureInitialNativeHapticsSync, 0);
    }
  } catch (e) {}
}

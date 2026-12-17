/**
 * patches/web_optimizations/taps.js - eliminate 300ms double-tap delay, refine
 * touch targets/scrollbars, add immediate drag-cancellable tactile press feedback,
 * smooth focus scroll for mobile keyboards, wire native Android haptics with a
 * persisted Settings -> General "Touch Vibration" toggle and global JS API.
 */
'use strict';

var TOUCH_HAPTICS_STORAGE_KEY = 'paragrav.touchVibrationEnabled';
var NATIVE_HAPTIC_PREF_ON = '__pref:touch_haptics=1';
var NATIVE_HAPTIC_PREF_OFF = '__pref:touch_haptics=0';
var HAPTICS_SECTION_ATTR = 'data-agy-haptics-setting';

var rawPerformTouchHaptic = null;
var rawPerformTouchHapticHost = null;
var rawPerformHapticFeedback = null;
var rawPerformHapticFeedbackHost = null;
var rawNavigatorVibrate = null;
var hapticsWrappersInstalled = false;
var touchHapticsEnabled = readInitialTouchHapticsEnabled();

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

function isNativeHapticPrefDirective(type) {
  if (typeof type !== 'string') return false;
  var s = type.trim().toLowerCase();
  return s === NATIVE_HAPTIC_PREF_ON ||
    s === NATIVE_HAPTIC_PREF_OFF ||
    s === '__pref:touch_haptics=true' ||
    s === '__pref:touch_haptics=false';
}

function getNativeBridgeTokenSafe() {
  try {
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

function triggerNativeHaptic(type) {
  if (!isTouchHapticsEnabled()) return;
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
  if (!isTouchHapticsEnabled()) return;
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

function exposeTouchHapticsApi() {
  try {
    if (typeof window === 'undefined') return;
    window.__agTouchHapticsEnabled = isTouchHapticsEnabled;
    window.__agSetTouchHapticsEnabled = setTouchHapticsEnabled;
    window.__agTriggerTouchHaptic = triggerTouchHaptic;
  } catch (_) {}
}

function installTaps(doc) {
  try {
    installHapticGuards();
    exposeTouchHapticsApi();
    var initialSynced = syncNativeTouchHapticsPref(isTouchHapticsEnabled());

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
      '  transition:transform 140ms ease-out,opacity 140ms ease-out,box-shadow 140ms ease-out;',
      '}',
      'a[href],summary{',
      '  transition:transform 140ms ease-out,opacity 140ms ease-out,box-shadow 140ms ease-out;',
      '}',
      'button.agy-touch-pressed:not(:disabled),',
      '[role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      '[role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      '[role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      'a[href].agy-touch-pressed,',
      'summary.agy-touch-pressed {',
      '  transition:transform 75ms ease-out,opacity 75ms ease-out,box-shadow 75ms ease-out;',
      '  transform:scale(0.97);',
      '  box-shadow:inset 0 0 0 999px var(--gem-press-ripple, rgba(0, 0, 0, 0.10));',
      '}',
      'html.dark button.agy-touch-pressed:not(:disabled),',
      'html.dark [role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      'html.dark [role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      'html.dark [role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      'html.dark a[href].agy-touch-pressed,',
      'html.dark summary.agy-touch-pressed,',
      'body.dark button.agy-touch-pressed:not(:disabled),',
      'body.dark [role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      'body.dark [role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      'body.dark [role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      'body.dark a[href].agy-touch-pressed,',
      'body.dark summary.agy-touch-pressed,',
      'body.theme-dark button.agy-touch-pressed:not(:disabled),',
      'body.theme-dark [role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      'body.theme-dark [role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      'body.theme-dark [role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      'body.theme-dark a[href].agy-touch-pressed,',
      'body.theme-dark summary.agy-touch-pressed {',
      '  box-shadow:inset 0 0 0 999px var(--gem-press-ripple, rgba(255, 255, 255, 0.10));',
      '}',
      '@media (hover: hover) {',
      '  button:active:not(:disabled):not(.agy-touch-drag-canceled),',
      '  [role="button"]:active:not([aria-disabled="true"]):not(.agy-touch-drag-canceled){',
      '    transition:transform 75ms ease-out,opacity 75ms ease-out,box-shadow 75ms ease-out;',
      '    transform:scale(0.97);',
      '  }',
      '  ::-webkit-scrollbar-thumb:hover{background:rgba(148,163,184,0.45);}',
      '}',
      '.agy-touch-drag-canceled {',
      '  transform:none !important;',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary{ transition:none; }',
      '  .agy-touch-pressed { transform:none !important; }',
      '}',
      'pre,code,.xterm,.monaco-editor,[data-testid="chat-container"],.prose{',
      '  user-select:text;',
      '  -webkit-user-select:text;',
      '}',
      '::-webkit-scrollbar{width:4px;height:4px;}',
      '::-webkit-scrollbar-track{background:transparent;}',
      '::-webkit-scrollbar-thumb{background:rgba(148,163,184,0.28);border-radius:999px;}',
      '@media (pointer: coarse) {',
      '  [data-testid="media-modal-close"] {',
      '    min-width:44px;',
      '    min-height:44px;',
      '  }',
      '  [data-testid="mobile-title-bar"] [data-testid="sidebar-toggle"],',
      '  [data-testid="app-icon-new-conversation-button"],',
      '  .settings-modal-container > button[aria-label="Close"],',
      '  .settings-modal-container > button[aria-label="Close (Esc)"] {',
      '    min-width:36px;',
      '    min-height:36px;',
      '  }',
      '  [role="tab"]:not([data-testid="featured-carousel-member-tile"]):not(.h-7) {',
      '    min-height:32px;',
      '  }',
      '}'
    ].join('\n');
    (doc.head || doc.documentElement).appendChild(style);

    var lastHapticMs = 0;
    var menuTouch = null;
    var lastMenuSyntheticClickMs = 0;
    var pressedState = null;
    var PRESS_CANCEL_SLOP_SQ = 64; // 8px drag slop cancels press scale immediately

    function isEditableEl(el) {
      if (!el) return false;
      if (el.isContentEditable) return true;
      var tag = (el.tagName || '').toLowerCase();
      return tag === 'textarea' || tag === 'input' || tag === 'select';
    }

    function clearPressedFeedback(keepDragCanceled) {
      if (!pressedState) return;
      var el = pressedState.el;
      pressedState = null;
      if (!el || !el.classList) return;
      try {
        el.classList.remove('agy-touch-pressed');
        if (keepDragCanceled) {
          el.classList.add('agy-touch-drag-canceled');
          setTimeout(function () {
            try { if (el.classList) el.classList.remove('agy-touch-drag-canceled'); } catch (_) {}
          }, 180);
        } else {
          el.classList.remove('agy-touch-drag-canceled');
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
        if (!isTouchHapticsEnabled()) return;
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

    // Immediate tactile press feedback (.agy-touch-pressed) that cancels if finger drags > 8px,
    // plus composer menu IME guard.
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
        if (rawTarget && typeof rawTarget.closest === 'function') {
          var pressable = rawTarget.closest('button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary');
          if (pressable && !pressable.disabled && pressable.getAttribute('aria-disabled') !== 'true' && pressable.classList) {
            pressable.classList.remove('agy-touch-drag-canceled');
            pressable.classList.add('agy-touch-pressed');
            pressedState = {
              el: pressable,
              x: touch.clientX,
              y: touch.clientY
            };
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

    doc.addEventListener('touchmove', function (ev) {
      try {
        if (!pressedState) return;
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
        clearPressedFeedback(false);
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
        try {
          isCoarse = Boolean(
            (window.matchMedia && window.matchMedia('(pointer: coarse)').matches) ||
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
              el.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
            }
          } catch (_) {}
        }, 120);
      } catch (_) {}
    }, { passive: true, capture: true });

    // Keep Touch Vibration preference synced across storage events
    try {
      if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
        window.addEventListener('storage', function (ev) {
          if (!ev || ev.key !== TOUCH_HAPTICS_STORAGE_KEY) return;
          var prev = isTouchHapticsEnabled();
          var parsed = parseTouchHapticsBool(ev.newValue);
          if (parsed === null) parsed = true;
          touchHapticsEnabled = parsed;
          try { window.__AG_TOUCH_HAPTICS_ENABLED__ = parsed; } catch (_) {}
          syncNativeTouchHapticsPref(parsed);
          dispatchTouchHapticsChanged(parsed, prev);
        });
      }
    } catch (_) {}

    // Ensure native Kotlin haptics preference stays synced once the bridge token is ready
    // (the Settings -> General "Touch Vibration" toggle itself is rendered natively by React).
    function ensureInitialNativeHapticsSync() {
      if (!initialSynced) {
        initialSynced = syncNativeTouchHapticsPref(isTouchHapticsEnabled());
      }
    }

    if (doc.readyState === 'loading' && typeof doc.addEventListener === 'function') {
      doc.addEventListener('DOMContentLoaded', ensureInitialNativeHapticsSync, { once: true });
    } else {
      setTimeout(ensureInitialNativeHapticsSync, 0);
    }
  } catch (e) {}
}

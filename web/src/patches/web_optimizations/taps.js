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
var HAPTICS_SECTION_ID = 'agy-haptics-setting-section';
var HAPTICS_SECTION_ATTR = 'data-agy-haptics-setting';
var HAPTICS_TOGGLE_ATTR = 'data-agy-haptics-toggle';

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

function syncHapticsSwitchDom(doc) {
  try {
    if (!doc) return;
    var enabled = isTouchHapticsEnabled();
    var switches = doc.querySelectorAll('[' + HAPTICS_TOGGLE_ATTR + '="1"]');
    for (var i = 0; i < switches.length; i++) {
      var sw = switches[i];
      sw.setAttribute('aria-checked', enabled ? 'true' : 'false');
      if (sw.classList) {
        sw.classList.toggle('bg-primary', enabled);
        sw.classList.toggle('bg-secondary', !enabled);
      }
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
  if (typeof document !== 'undefined') {
    syncHapticsSwitchDom(document);
  }

  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof CustomEvent === 'function') {
      window.dispatchEvent(new CustomEvent('ag-touch-haptics-changed', {
        detail: { enabled: next, previous: prev }
      }));
    }
  } catch (_) {}

  var shouldPulse = next && (!opts || opts.pulse !== false);
  if (shouldPulse) {
    triggerTouchHapticRaw('confirm');
  }
  return next;
}

function createHapticsSettingSection(doc) {
  var enabled = isTouchHapticsEnabled();

  var section = doc.createElement('div');
  section.id = HAPTICS_SECTION_ID;
  section.setAttribute('data-agy', 'haptics-setting');
  section.setAttribute(HAPTICS_SECTION_ATTR, '1');
  section.className = 'space-y-2 agy-haptics-setting-section';

  var headerWrap = doc.createElement('div');
  headerWrap.className = 'flex flex-col gap-1';

  var headerRow = doc.createElement('div');
  headerRow.className = 'flex items-center justify-between';

  var heading = doc.createElement('h3');
  heading.className = 'm-0 font-medium agy-haptics-setting-heading';
  heading.textContent = 'Touch & Haptics';

  headerRow.appendChild(heading);
  headerWrap.appendChild(headerRow);
  section.appendChild(headerWrap);

  var card = doc.createElement('div');
  card.className = 'agy-card bg-transparent rounded-xl border border-border overflow-hidden divide-y divide-border agy-haptics-setting-card';

  var row = doc.createElement('div');
  row.id = 'agy-touch-vibration-row';
  row.setAttribute('data-testid', 'touch-vibration-setting-row');
  row.className = 'py-2 px-3 w-full bg-transparent flex justify-between gap-4 items-center agy-haptics-setting-row';

  var textCol = doc.createElement('div');
  textCol.className = 'min-w-0 flex-1 flex flex-col gap-0.5';

  var labelWrap = doc.createElement('div');
  labelWrap.className = 'flex min-w-0 items-center gap-1.5';

  var labelEl = doc.createElement('span');
  labelEl.id = 'agy-touch-vibration-label';
  labelEl.className = 'min-w-0 agy-haptics-setting-label';
  labelEl.textContent = 'Touch Vibration';
  labelWrap.appendChild(labelEl);

  var descEl = doc.createElement('span');
  descEl.id = 'agy-touch-vibration-desc';
  descEl.className = 'text-sm text-muted-foreground whitespace-pre-wrap agy-haptics-setting-desc';
  descEl.textContent = 'Vibrate lightly when tapping buttons, menus, and gestures';

  textCol.appendChild(labelWrap);
  textCol.appendChild(descEl);

  var controlWrap = doc.createElement('div');
  controlWrap.className = 'shrink-0';

  var inlineWrap = doc.createElement('span');
  inlineWrap.className = 'inline-flex';

  var switchBtn = doc.createElement('button');
  switchBtn.type = 'button';
  switchBtn.id = 'agy-touch-vibration-switch';
  switchBtn.setAttribute('role', 'switch');
  switchBtn.setAttribute('data-testid', 'touch-vibration-switch');
  switchBtn.setAttribute(HAPTICS_TOGGLE_ATTR, '1');
  switchBtn.setAttribute('aria-checked', enabled ? 'true' : 'false');
  switchBtn.setAttribute('aria-labelledby', 'agy-touch-vibration-label');
  switchBtn.setAttribute('aria-describedby', 'agy-touch-vibration-desc');
  switchBtn.className = 'agy-haptics-switch relative inline-flex items-center rounded-full transition-colors duration-200 ease-in-out shrink-0 h-6 w-11 cursor-pointer ' +
    (enabled ? 'bg-primary' : 'bg-secondary');

  var knob = doc.createElement('span');
  knob.className = 'agy-haptics-switch-knob inline-block rounded-full bg-white transition-transform duration-200 ease-in-out shadow-sm h-4 w-4';
  switchBtn.appendChild(knob);

  function onToggle() {
    setTouchHapticsEnabled(!isTouchHapticsEnabled(), { pulse: true });
  }

  switchBtn.addEventListener('click', function (ev) {
    ev.preventDefault();
    ev.stopPropagation();
    onToggle();
  });

  row.addEventListener('click', function (ev) {
    var t = ev && ev.target;
    if (t && typeof t.closest === 'function' && t.closest('button')) return;
    onToggle();
  });

  inlineWrap.appendChild(switchBtn);
  controlWrap.appendChild(inlineWrap);
  row.appendChild(textCol);
  row.appendChild(controlWrap);
  card.appendChild(row);
  section.appendChild(card);

  return section;
}

function findGeneralSettingsStack(doc) {
  try {
    var scroller = doc.querySelector('[data-testid="settings-main-scroller"]');
    if (!scroller) return null;
    var anchor = scroller.querySelector('#agent-permissions');
    if (!anchor) return null;
    var cur = anchor.parentElement;
    while (cur && cur !== scroller && cur !== doc.body) {
      var cls = typeof cur.className === 'string' ? cur.className : '';
      if (cls.indexOf('flex-col') !== -1 && cls.indexOf('gap-8') !== -1) {
        return cur;
      }
      cur = cur.parentElement;
    }
    return anchor.parentElement || null;
  } catch (_) {
    return null;
  }
}

function injectTouchHapticsSetting(doc) {
  try {
    if (!doc) return false;
    var stack = findGeneralSettingsStack(doc);
    if (!stack) return false;

    var existing = stack.querySelector('[' + HAPTICS_SECTION_ATTR + '="1"]');
    if (existing) {
      syncHapticsSwitchDom(doc);
      return true;
    }

    var stray = doc.getElementById(HAPTICS_SECTION_ID);
    if (stray && stray.parentNode && stray.parentNode !== stack) {
      stray.parentNode.removeChild(stray);
    }

    var section = createHapticsSettingSection(doc);
    if (stack.firstChild) {
      stack.insertBefore(section, stack.firstChild);
    } else {
      stack.appendChild(section);
    }
    return true;
  } catch (_) {
    return false;
  }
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
      '}',
      '/* === Settings -> General: Touch Vibration Card & Switch (Light, Dark & Custom theme aware) === */',
      '[data-agy-haptics-setting="1"] .agy-haptics-setting-heading {',
      '  font-size: 14px;',
      '  font-weight: 500;',
      '  color: var(--muted-foreground);',
      '  padding-left: 20px;',
      '  margin: 0 0 6px 0;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-setting-card {',
      '  background-color: var(--card);',
      '  border: 1px solid var(--border);',
      '  border-radius: 24px;',
      '  overflow: hidden;',
      '  box-shadow: none;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-setting-row {',
      '  display: flex;',
      '  align-items: center;',
      '  justify-content: space-between;',
      '  gap: 16px;',
      '  min-height: 56px;',
      '  padding: 14px 20px;',
      '  width: 100%;',
      '  box-sizing: border-box;',
      '  cursor: pointer;',
      '  background: transparent;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-setting-label {',
      '  color: var(--foreground);',
      '  line-height: 1.4;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-setting-desc {',
      '  color: var(--muted-foreground);',
      '  line-height: 1.4;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-switch {',
      '  position: relative;',
      '  display: inline-flex;',
      '  align-items: center;',
      '  width: 44px;',
      '  height: 24px;',
      '  padding: 0;',
      '  margin: 0;',
      '  border: 0;',
      '  border-radius: 9999px;',
      '  background-color: var(--secondary, rgba(128, 128, 128, 0.28));',
      '  cursor: pointer;',
      '  flex-shrink: 0;',
      '  transition: background-color 200ms ease-in-out;',
      '  box-sizing: border-box;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-switch[aria-checked="true"] {',
      '  background-color: var(--primary, #3185FF);',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-switch-knob {',
      '  display: inline-block;',
      '  width: 16px;',
      '  height: 16px;',
      '  border-radius: 9999px;',
      '  background-color: #ffffff;',
      '  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.22);',
      '  transform: translateX(4px);',
      '  transition: transform 200ms ease-in-out;',
      '  pointer-events: none;',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-switch[aria-checked="true"] .agy-haptics-switch-knob {',
      '  transform: translateX(24px);',
      '}',
      '[data-agy-haptics-setting="1"] .agy-haptics-switch:focus-visible {',
      '  outline: 2px solid var(--focus-ring-color, var(--primary, #3185FF));',
      '  outline-offset: 2px;',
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
          var parsed = parseTouchHapticsBool(ev.newValue);
          if (parsed === null) parsed = true;
          touchHapticsEnabled = parsed;
          syncNativeTouchHapticsPref(parsed);
          syncHapticsSwitchDom(doc);
        });
      }
    } catch (_) {}

    // Subscribe to the shared DOM scheduler (installed right after installTaps in public-api.js)
    // to inject the Settings -> General "Touch Vibration" toggle with zero chat-stream overhead.
    var settingsObserverWired = false;
    function wireSettingsHapticsObserver() {
      if (settingsObserverWired) return;
      settingsObserverWired = true;
      if (!initialSynced) {
        initialSynced = syncNativeTouchHapticsPref(isTouchHapticsEnabled());
      }
      var scheduler = (typeof window !== 'undefined') ? window.__agDomScheduler : null;
      if (scheduler && typeof scheduler.subscribe === 'function') {
        scheduler.subscribe('touch_haptics_setting', function () {
          injectTouchHapticsSetting(doc);
        }, {
          debounceMs: 50,
          maxWaitMs: 250,
          contexts: ['settings', 'gemini-ui'],
          runOnStart: true
        });
        return;
      }
      // Standalone fallback when taps.js runs without dom-scheduler.js
      injectTouchHapticsSetting(doc);
      var MO = (typeof window !== 'undefined' && window.MutationObserver) ||
        (typeof MutationObserver === 'function' ? MutationObserver : null);
      if (typeof MO === 'function' && doc.body) {
        var fallbackTimer = 0;
        var mo = new MO(function () {
          if (fallbackTimer) return;
          fallbackTimer = setTimeout(function () {
            fallbackTimer = 0;
            injectTouchHapticsSetting(doc);
          }, 80);
        });
        mo.observe(doc.body, { childList: true, subtree: true });
      }
    }

    if (doc.readyState === 'loading' && typeof doc.addEventListener === 'function') {
      doc.addEventListener('DOMContentLoaded', wireSettingsHapticsObserver, { once: true });
    } else {
      setTimeout(wireSettingsHapticsObserver, 0);
    }
  } catch (e) {}
}

/**
 * patches/web_optimizations/taps.js - eliminate 300ms double-tap delay, refine
 * touch targets/scrollbars, add immediate drag-cancellable tactile press feedback,
 * smooth focus scroll for mobile keyboards, and wire native Android haptics.
 */
'use strict';

function triggerNativeHaptic(type) {
  try {
    var a = window.Android || window.AndroidBridge;
    if (a && typeof a.performHapticFeedback === 'function') {
      a.performHapticFeedback(window.__AG_NATIVE_BRIDGE_TOKEN__ || '', type || 'tap');
    }
  } catch (e) {}
}

function triggerTouchHaptic(kind) {
  try {
    var k = String(kind || 'light');
    if (window.AndroidBridge && typeof window.AndroidBridge.performTouchHaptic === 'function') {
      window.AndroidBridge.performTouchHaptic(k);
      return;
    }
    if (window.Android && typeof window.Android.performTouchHaptic === 'function') {
      window.Android.performTouchHaptic(k);
      return;
    }
    triggerNativeHaptic(k === 'clock_tick' ? 'tick' : 'tap');
  } catch (e) {}
}

function installTaps(doc) {
  try {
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
      '  transition:transform 80ms cubic-bezier(0.22, 1, 0.36, 1),opacity 110ms ease;',
      '}',
      'button.agy-touch-pressed:not(:disabled),',
      '[role="button"].agy-touch-pressed:not([aria-disabled="true"]),',
      '[role="tab"].agy-touch-pressed:not([aria-disabled="true"]),',
      '[role="menuitem"].agy-touch-pressed:not([aria-disabled="true"]),',
      'a[href].agy-touch-pressed,',
      'summary.agy-touch-pressed {',
      '  transform:scale(0.97);',
      '}',
      '@media (hover: hover) {',
      '  button:active:not(:disabled):not(.agy-touch-drag-canceled),',
      '  [role="button"]:active:not([aria-disabled="true"]):not(.agy-touch-drag-canceled){',
      '    transform:scale(0.97);',
      '  }',
      '  ::-webkit-scrollbar-thumb:hover{background:rgba(148,163,184,0.45);}',
      '}',
      '.agy-touch-drag-canceled {',
      '  transform:none !important;',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  button,[role="button"],[role="tab"],[role="menuitem"]{ transition:none; }',
      '  .agy-touch-pressed { transform:none !important; }',
      '}',
      'pre,code,.xterm,.monaco-editor,[data-testid="chat-container"],.prose{',
      '  user-select:text;',
      '  -webkit-user-select:text;',
      '}',
      '::-webkit-scrollbar{width:4px;height:4px;}',
      '::-webkit-scrollbar-track{background:transparent;}',
      '::-webkit-scrollbar-thumb{background:rgba(148,163,184,0.28);border-radius:999px;}',
      '@media (max-width: 768px){',
      '  input:not([type="checkbox"]):not([type="radio"]),select,textarea{',
      '    font-size:15px;',
      '  }',
      '}',
      '@media (pointer: coarse) {',
      '  [data-testid="sidebar-toggle"],',
      '  [data-testid="media-modal-close"],',
      '  [data-testid="app-icon-new-conversation-button"],',
      '  button[aria-label="Close"],',
      '  button[aria-label="Close (Esc)"],',
      '  button[aria-label="Dismiss"] {',
      '    min-width:44px;',
      '    min-height:44px;',
      '  }',
      '  [role="tab"] {',
      '    min-height:38px;',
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
        var now = Date.now();
        if (now - lastHapticMs < 45) return;
        var t = ev.target;
        if (!t || typeof t.closest !== 'function') return;
        var interactive = t.closest('button,[role="button"],[role="tab"],[role="menuitem"],a[href],summary');
        if (interactive && !interactive.disabled && interactive.getAttribute('aria-disabled') !== 'true') {
          lastHapticMs = now;
          triggerNativeHaptic('tap');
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
  } catch (e) {}
}

/**
 * patches/context_indicator/touch.js - Android WebView IME-safe touch tap stabilization
 * and hardware Back dismissal for the Context & Quota Indicator button and popover.
 */

function isEditableElement(el) {
  if (!el) return false;
  if (el.isContentEditable) return true;
  var tag = (el.tagName || '').toLowerCase();
  return tag === 'textarea' || tag === 'input' || tag === 'select';
}

function getContextIndicatorButton(target) {
  if (!target || typeof target.closest !== 'function') return null;
  return target.closest('button[data-testid="context-usage-indicator"]');
}

function isContextTriggerDisabled(btn) {
  return !btn || Boolean(btn.disabled) || btn.getAttribute('aria-disabled') === 'true';
}

function isContextPopoverOpen(doc, btn) {
  try {
    if (btn && (btn.getAttribute('aria-expanded') === 'true' || btn.hasAttribute('data-popup-open'))) {
      return true;
    }
    return Boolean(doc && doc.querySelector('[data-testid="context-usage-popover"]:not([data-closed]), [data-testid="context-usage-panel"]'));
  } catch (_) {
    return false;
  }
}

function installContextIndicatorTouch(global, doc) {
  if (!doc) return;

  var ctxTouch = null;
  var lastSyntheticClickMs = 0;

  // Prevent mousedown on the context indicator from blurring the Lexical editor
  // mid-tap (which collapses the Android soft keyboard and shifts the button down
  // ~300px before click fires, swallowing the first tap).
  doc.addEventListener('touchstart', function (ev) {
    try {
      if (!ev.touches || ev.touches.length !== 1) {
        ctxTouch = null;
        return;
      }
      var btn = getContextIndicatorButton(ev.target);
      if (isContextTriggerDisabled(btn)) {
        ctxTouch = null;
        return;
      }
      var touch = ev.touches[0];
      lastSyntheticClickMs = 0;
      var kbOpenAttr = doc.documentElement && doc.documentElement.getAttribute('data-agy-kb-open') === 'true';
      ctxTouch = {
        btn: btn,
        x: touch.clientX,
        y: touch.clientY,
        time: Date.now(),
        wasEditable: isEditableElement(doc.activeElement) || kbOpenAttr,
        wasOpen: isContextPopoverOpen(doc, btn),
        clicked: false
      };
    } catch (_) {}
  }, { passive: true, capture: true });

  doc.addEventListener('mousedown', function (ev) {
    try {
      var btn = getContextIndicatorButton(ev.target);
      if (btn && !isContextTriggerDisabled(btn) && isEditableElement(doc.activeElement)) {
        ev.preventDefault();
      }
    } catch (_) {}
  }, { passive: false, capture: true });

  doc.addEventListener('click', function (ev) {
    try {
      var btn = getContextIndicatorButton(ev.target);
      if (!btn) return;
      var now = Date.now();
      if (ev.isTrusted && (now - lastSyntheticClickMs < 140)) {
        ev.preventDefault();
        ev.stopPropagation();
        return;
      }
      if (ctxTouch && ctxTouch.btn === btn && ev.isTrusted) {
        ctxTouch.clicked = true;
      }
      if (isEditableElement(doc.activeElement)) {
        doc.activeElement.blur();
      }
    } catch (_) {}
  }, true);

  doc.addEventListener('touchend', function (ev) {
    try {
      var state = ctxTouch;
      if (!state || !ev.changedTouches || ev.changedTouches.length === 0) return;
      var touch = ev.changedTouches[0];
      var dt = Date.now() - state.time;
      var dx = touch.clientX - state.x;
      var dy = touch.clientY - state.y;
      if (dt > 600 || (dx * dx + dy * dy) > 196) {
        ctxTouch = null;
        return;
      }
      setTimeout(function () {
        try {
          if (state.wasEditable && !state.wasOpen && state.btn && state.btn.isConnected &&
              !isContextTriggerDisabled(state.btn) &&
              !state.clicked && !isContextPopoverOpen(doc, state.btn)) {
            if (isEditableElement(doc.activeElement)) {
              doc.activeElement.blur();
            }
            lastSyntheticClickMs = Date.now();
            state.btn.click();
          }
        } catch (_) {}
        if (ctxTouch === state) ctxTouch = null;
      }, 80);
    } catch (_) {}
  }, { passive: true, capture: true });

  doc.addEventListener('touchcancel', function () {
    ctxTouch = null;
  }, { passive: true, capture: true });

  // Chain Android hardware Back handler so open Base UI popovers (e.g. Desktop Mode
  // context-usage popover, which carries [data-popover-popup] without role="dialog")
  // close cleanly on Back press, regardless of patch load order.
  function installCtxBackHook() {
    var prevBack = global.__agHandleAndroidBack;
    if (typeof prevBack === 'function' && prevBack.__agyCtxWrapped) return;
    var wrappedBack = function () {
      try {
        var openPopover = doc.querySelector('[data-popover-popup][data-open]');
        if (!openPopover && doc.querySelector('[data-testid="context-usage-popover"]:not([data-closed]), [data-testid="context-usage-panel"]')) {
          openPopover = doc.querySelector('[data-popover-popup]:not([data-closed])');
        }
        if (openPopover) {
          doc.dispatchEvent(new KeyboardEvent('keydown', {
            key: 'Escape',
            code: 'Escape',
            keyCode: 27,
            which: 27,
            bubbles: true,
            cancelable: true
          }));
          return true;
        }
      } catch (_) {}
      return typeof prevBack === 'function' ? !!prevBack() : false;
    };
    wrappedBack.__agyCtxWrapped = true;
    global.__agHandleAndroidBack = wrappedBack;
  }
  installCtxBackHook();
  if (doc && doc.readyState === 'loading' && typeof doc.addEventListener === 'function') {
    doc.addEventListener('DOMContentLoaded', installCtxBackHook, { once: true });
  }
}

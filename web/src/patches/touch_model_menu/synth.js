/**
 * patches/touch_model_menu/synth.js - synthetic press/hover/key sequences for
 * desktop Base UI (`arb`) and legacy `[role="menuitem"]` submenu triggers.
 */
function getElementCenter(el) {
  var rect;
  try { rect = el.getBoundingClientRect(); } catch (_) { rect = null; }
  return {
    cx: rect ? rect.left + rect.width / 2 : 0,
    cy: rect ? rect.top + rect.height / 2 : 0
  };
}

function fireSynthetic(el, make) {
  try {
    var ev = make();
    ev.__agTouchSynthetic = true;
    el.dispatchEvent(ev);
  } catch (_) { /* Event constructor may be unavailable */ }
}

/**
 * Triggers Base UI `<Menu.SubmenuTrigger>` (`arb`) via `JF` (`useClick`,
 * `event: "mousedown"`, `ignoreMouse: true`): `pointerdown(touch)` + `mousedown`
 * opens the submenu with `reason: "trigger-press"` (suppressing hover-leave auto-close).
 */
function dispatchTouchPressSequence(el) {
  var pt = getElementCenter(el);
  fireSynthetic(el, function () {
    return new PointerEvent('pointerdown', {
      bubbles: true, cancelable: true, composed: true,
      clientX: pt.cx, clientY: pt.cy, pointerId: 1, pointerType: 'touch',
      isPrimary: true, button: 0, buttons: 1
    });
  });
  fireSynthetic(el, function () {
    return new MouseEvent('mousedown', {
      bubbles: true, cancelable: true, composed: true,
      clientX: pt.cx, clientY: pt.cy, button: 0, buttons: 1
    });
  });
}

/**
 * Dispatches mouse-typed hover events (`pointerType: 'mouse'`), because Base UI
 * `useHover` (`cob`) sets `mouseOnly: true` and explicitly ignores `pointerType: 'touch'`.
 */
function dispatchPointerSequence(el) {
  var pt = getElementCenter(el);

  var pointerInit = {
    bubbles: true, cancelable: true, composed: true,
    clientX: pt.cx, clientY: pt.cy, pointerId: 1, pointerType: 'mouse',
    isPrimary: true, button: 0, buttons: 0
  };
  var mouseInit = {
    bubbles: true, cancelable: true, composed: true,
    clientX: pt.cx, clientY: pt.cy, button: 0, buttons: 0
  };

  fireSynthetic(el, function () { return new PointerEvent('pointerover', pointerInit); });
  fireSynthetic(el, function () { return new PointerEvent('pointerenter', pointerInit); });
  fireSynthetic(el, function () {
    return new PointerEvent('pointermove', {
      bubbles: true, cancelable: true, composed: true,
      clientX: pt.cx + 2, clientY: pt.cy, movementX: 4, movementY: 0,
      pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, buttons: 0
    });
  });
  fireSynthetic(el, function () { return new MouseEvent('mouseover', mouseInit); });
  fireSynthetic(el, function () { return new MouseEvent('mouseenter', mouseInit); });
  fireSynthetic(el, function () {
    return new MouseEvent('mousemove', {
      bubbles: true, cancelable: true, composed: true,
      clientX: pt.cx + 2, clientY: pt.cy, movementX: 4, movementY: 0,
      button: 0, buttons: 0
    });
  });
}

function arrowRight(el) {
  fireSynthetic(el, function () {
    return new KeyboardEvent('keydown', {
      key: 'ArrowRight', code: 'ArrowRight', keyCode: 39, which: 39,
      bubbles: true, cancelable: true, composed: true
    });
  });
}

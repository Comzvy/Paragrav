/**
 * core/modal-a11y.js - Shared dialog accessibility helper (ARIA role/modal,
 * Escape close, Tab focus trap, and opener focus restoration).
 *
 * Exposed on window.__agModalA11y via core/public-api.js.
 */

var AG_MODAL_STACK = [];
var AG_MODAL_TITLE_SEQ = 0;

function agIsFocusableVisible(el) {
  if (!el || el.disabled) return false;
  try {
    if (typeof el.getAttribute === 'function' && el.getAttribute('aria-hidden') === 'true') {
      return false;
    }
    if (el.hidden) return false;
    if (typeof global.getComputedStyle === 'function') {
      var cs = global.getComputedStyle(el);
      if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return false;
    }
    if (typeof el.getClientRects === 'function' && el.getClientRects().length === 0) {
      return false;
    }
  } catch (e) {}
  return true;
}

function agGetFocusableElements(root) {
  if (!root || typeof root.querySelectorAll !== 'function') return [];
  var nodes = root.querySelectorAll(
    'a[href], area[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), ' +
    'select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
  );
  var out = [];
  for (var i = 0; i < nodes.length; i++) {
    if (agIsFocusableVisible(nodes[i])) {
      out.push(nodes[i]);
    }
  }
  return out;
}

function attachModalA11y(rootEl, dialogEl, onClose, opts) {
  opts = opts || {};
  var doc = (dialogEl && dialogEl.ownerDocument) || (global && global.document) || null;
  var target = dialogEl || rootEl;
  var detached = false;
  var prevFocus = null;

  if (!target || !doc) {
    return { detach: function () {} };
  }

  try {
    prevFocus = doc.activeElement || null;
  } catch (e) {
    prevFocus = null;
  }

  try {
    target.setAttribute('role', 'dialog');
    target.setAttribute('aria-modal', 'true');
    if (opts.label && !target.getAttribute('aria-label') && !target.getAttribute('aria-labelledby')) {
      target.setAttribute('aria-label', String(opts.label));
    } else if (!target.getAttribute('aria-label') && !target.getAttribute('aria-labelledby')) {
      var heading = target.querySelector ? target.querySelector('h1, h2, h3, [class*="title"]') : null;
      if (heading) {
        if (!heading.id) {
          heading.id = 'agy-dialog-title-' + (++AG_MODAL_TITLE_SEQ);
        }
        target.setAttribute('aria-labelledby', heading.id);
      }
    }
    if (!target.hasAttribute('tabindex')) {
      target.setAttribute('tabindex', '-1');
    }
  } catch (e) {}

  var entry = { target: target, root: rootEl || target };
  AG_MODAL_STACK.push(entry);

  function focusInitial() {
    if (detached) return;
    try {
      if (typeof target.contains === 'function' && doc.activeElement && target.contains(doc.activeElement)) {
        return;
      }
      var list = agGetFocusableElements(target);
      var first = opts.initialFocus && agIsFocusableVisible(opts.initialFocus)
        ? opts.initialFocus
        : (list.length > 0 ? list[0] : target);
      if (first && typeof first.focus === 'function') {
        first.focus({ preventScroll: true });
      }
    } catch (e) {}
  }

  if (typeof global.requestAnimationFrame === 'function') {
    global.requestAnimationFrame(focusInitial);
  } else if (typeof global.setTimeout === 'function') {
    global.setTimeout(focusInitial, 0);
  } else {
    focusInitial();
  }

  function onKeyDown(ev) {
    if (detached || !ev) return;
    var top = AG_MODAL_STACK.length > 0 ? AG_MODAL_STACK[AG_MODAL_STACK.length - 1] : null;
    if (top !== entry) return;
    if (ev.isComposing) return;

    if (ev.key === 'Escape' || ev.key === 'Esc' || ev.keyCode === 27) {
      if (typeof opts.canClose === 'function' && !opts.canClose()) return;
      if (typeof onClose === 'function') {
        ev.preventDefault();
        ev.stopPropagation();
        onClose();
      }
      return;
    }

    if (ev.key === 'Tab' || ev.keyCode === 9) {
      var focusable = agGetFocusableElements(target);
      if (focusable.length === 0) {
        ev.preventDefault();
        if (typeof target.focus === 'function') {
          try { target.focus({ preventScroll: true }); } catch (e) {}
        }
        return;
      }
      var first = focusable[0];
      var last = focusable[focusable.length - 1];
      var active = doc.activeElement;
      if (ev.shiftKey) {
        if (!active || active === first || active === target || (typeof target.contains === 'function' && !target.contains(active))) {
          ev.preventDefault();
          try { last.focus({ preventScroll: true }); } catch (e) {}
        }
      } else {
        if (!active || active === last || (typeof target.contains === 'function' && !target.contains(active))) {
          ev.preventDefault();
          try { first.focus({ preventScroll: true }); } catch (e) {}
        }
      }
    }
  }

  try {
    doc.addEventListener('keydown', onKeyDown, true);
  } catch (e) {}

  function detach() {
    if (detached) return;
    detached = true;
    try {
      doc.removeEventListener('keydown', onKeyDown, true);
    } catch (e) {}
    var idx = AG_MODAL_STACK.lastIndexOf(entry);
    if (idx !== -1) {
      AG_MODAL_STACK.splice(idx, 1);
    }
    if (opts.restoreFocus !== false && prevFocus && prevFocus.isConnected && typeof prevFocus.focus === 'function') {
      try { prevFocus.focus({ preventScroll: true }); } catch (e) {}
    }
  }

  return { detach: detach };
}

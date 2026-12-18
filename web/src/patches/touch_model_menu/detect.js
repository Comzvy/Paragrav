/**
 * patches/touch_model_menu/detect.js - input, native mobile sheet, and submenu detection.
 */
function detectTouch() {
  try {
    if (navigator.maxTouchPoints > 0) return true;
    if ('ontouchstart' in window) return true;
    if (window.matchMedia && window.matchMedia('(pointer: coarse)').matches) return true;
    if (window.matchMedia && window.matchMedia('(any-pointer: coarse)').matches) return true;
  } catch (_) { /* ignore */ }
  return false;
}

function getAttr(el, name) {
  if (!el) return null;
  try {
    if (typeof el.getAttribute === 'function') return el.getAttribute(name);
  } catch (_) {}
  return null;
}

function hasAttr(el, name) {
  if (!el) return false;
  try {
    if (typeof el.hasAttribute === 'function') return el.hasAttribute(name);
  } catch (_) {}
  return getAttr(el, name) !== null;
}

function isMenuItem(el) {
  if (!el) return false;
  if (getAttr(el, 'role') === 'menuitem') return true;
  try {
    if (typeof el.matches === 'function') return el.matches(CONFIG.menuItemRole);
  } catch (_) {}
  return false;
}

function findMenuItem(el) {
  if (!el) return null;
  if (isMenuItem(el)) return el;
  try {
    if (typeof el.closest === 'function') {
      var found = el.closest(CONFIG.menuItemRole);
      if (found) return found;
    }
  } catch (_) {}
  var cur = el.parentElement;
  while (cur && cur.nodeType === 1) {
    if (isMenuItem(cur)) return cur;
    cur = cur.parentElement;
  }
  return null;
}

function isInsideMobileSheet(el) {
  if (!el) return false;
  try {
    if (typeof el.closest === 'function' && el.closest(CONFIG.mobileSheet)) return true;
  } catch (_) {}
  var cur = el;
  while (cur) {
    if (hasAttr(cur, 'data-bottom-sheet-popup') || getAttr(cur, 'data-testid') === 'bottom-sheet') {
      return true;
    }
    cur = cur.parentElement || cur.parentNode;
  }
  return false;
}

/**
 * Paragrav v2.39+ renders mobile bottom-sheet submenu triggers (`XK` when
 * `KK.isMobile === true`) as native `<button type="button" onClick={() => h.push(n.id)}>`
 * elements without `role="menuitem"` inside `[data-bottom-sheet-popup]`.
 * Intercepting those buttons breaks native bottom-sheet drill-down navigation.
 */
function isNativeMobileTrigger(el) {
  if (!el) return false;
  if (isInsideMobileSheet(el)) return true;
  var cur = el;
  while (cur && cur.nodeType === 1) {
    if (isMenuItem(cur)) return false;
    var tag = (cur.tagName || '').toUpperCase();
    if (tag === 'BUTTON') return true;
    cur = cur.parentElement;
  }
  return false;
}

function isBaseUiSubmenuTrigger(row) {
  return !!row && getAttr(row, 'aria-haspopup') === 'menu';
}

function isRowDisabled(row) {
  if (!row) return true;
  if (row.disabled === true) return true;
  if (hasAttr(row, 'disabled') || hasAttr(row, 'data-disabled')) return true;
  return getAttr(row, 'aria-disabled') === 'true';
}

function optionsOpen() {
  try {
    if (document.querySelectorAll(CONFIG.effortOption).length > 0) return true;
    if (document.querySelectorAll(CONFIG.orchestratorEffortOption).length > 0) return true;
  } catch (_) {}
  return false;
}

function isRowSubmenuOpen(row) {
  if (row) {
    var expanded = getAttr(row, 'aria-expanded');
    if (expanded === 'true') return true;
    if (hasAttr(row, 'data-popup-open') || hasAttr(row, 'data-open')) return true;
    if (expanded === 'false') {
      // Base UI explicitly manages aria-expanded on this trigger; do not mistake
      // a sibling submenu's mounted options for this trigger being open.
      return false;
    }
    if (getAttr(row, 'data-testid') === 'model-selector-orchestrator') {
      try {
        return document.querySelectorAll(CONFIG.orchestratorOption).length > 0;
      } catch (_) {
        return false;
      }
    }
    if (getAttr(row, 'data-testid') === 'model-selector-view-usage') {
      try {
        return Boolean(document.querySelector('[data-testid="model-quota-panel"]'));
      } catch (_) {
        return false;
      }
    }
  }
  return optionsOpen();
}

function focusQuietly(el) {
  try { el.focus({ preventScroll: true }); } catch (_) {}
}

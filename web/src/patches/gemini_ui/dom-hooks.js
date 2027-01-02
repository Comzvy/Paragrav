/**
 * patches/gemini_ui/dom-hooks.js - Zero-overhead Paragrav DOM state
 * decorator, Aura & Halftone Wave layer manager, and O(1) composer/drawer hooks.
 *
 * Subscribes exclusively to window.__agDomScheduler (never attaches a raw
 * unthrottled MutationObserver to the chat stream) and uses delegated capture
 * listeners for composer focus/multiline/has-text and New-Chat halftone wave.
 */

var _gemDomHooksInstalled = false;
var _gemAuraMode = 'chat';
var _gemManualAuraMode = null;
var _gemWaveTimer = 0;
var _gemWaveRaf = 0;
var _gemBlurTimer = 0;
var _gemInputRaf = 0;
var _gemHdrResizeRaf = 0;
var _gemPendingEditor = null;
var _gemClickSyncTimerA = 0;
var _gemClickSyncTimerB = 0;
var _gemSettingsGhostTimer = 0;
var _gemSettingsGhostEl = null;
var _gemPendingSettingsGhost = null;
var _gemSuppressSettingsGhostUntil = 0;
var _gemSettingsScrollBound = false;
var _gemSettingsScrollRaf = 0;
var _gemRightAnimTimer = 0;
var _gemRightAnimCleanup = null;
var _gemLeftAnimTimer = 0;
var _gemLeftAnimCleanup = null;
var _gemSettingsAnimTimer = 0;
var _gemSettingsAnimCleanup = null;
var _gemLastLeftOpen = false;
var _gemLastRightOpen = false;
var _gemLastSettingsDrawerOpen = false;
var _gemTableActionTimers = (typeof WeakMap === 'function') ? new WeakMap() : null;
var _gemTableActionIdleMs = 2000;
var _gemTableScrollBound = false;

function gemScheduleHideTableActions(host) {
  if (!host || !_gemTableActionTimers) return;
  try {
    var prev = _gemTableActionTimers.get(host);
    if (prev !== undefined && prev !== null) {
      clearTimeout(prev);
    }
    var timer = setTimeout(function () {
      try {
        var menuOpen = false;
        if (typeof host.querySelector === 'function') {
          menuOpen = Boolean(host.querySelector('[data-testid="markdown-table-menu"][aria-expanded="true"]'));
        }
        if (menuOpen) {
          gemScheduleHideTableActions(host);
          return;
        }
        _gemTableActionTimers.delete(host);
        if (typeof host.removeAttribute === 'function') {
          host.removeAttribute('data-agy-table-active');
        }
      } catch (_) {}
    }, _gemTableActionIdleMs);
    _gemTableActionTimers.set(host, timer);
  } catch (_) {}
}

function gemRevealTableActions(host) {
  if (!host) return;
  try {
    if (typeof host.getAttribute === 'function' && typeof host.setAttribute === 'function' &&
        host.getAttribute('data-agy-table-active') !== '1') {
      host.setAttribute('data-agy-table-active', '1');
    }
  } catch (_) {}
  gemScheduleHideTableActions(host);
}

var SIDEBAR_CLASSES = {
  SETTINGS_SHELL: 'agy-gem-settings-shell',
  SETTINGS_PANE: 'agy-gem-settings-pane',
  SETTINGS_HEADER: 'agy-gem-settings-header',
  SETTINGS_MENU_BTN: 'agy-gem-settings-menu-btn',
  SETTINGS_MODAL_CLOSE: 'agy-gem-settings-modal-close',
  SETTINGS_BACKDROP: 'agy-gem-settings-backdrop',
  SETTINGS_DRAWER: 'agy-gem-settings-drawer',
  SETTINGS_DRAWER_OPEN: 'agy-gem-settings-drawer-open',
  SETTINGS_DRAWER_PUSHING: 'agy-gem-settings-drawer-pushing',
  SETTINGS_DRAWER_ANIMATING: 'agy-gem-settings-drawer-animating',
  SETTINGS_DRAWER_CLOSING: 'agy-gem-settings-drawer-closing',
  SETTINGS_GHOST: 'agy-gem-settings-ghost',
  RIGHT_HOST: 'agy-gem-right-host',
  RIGHT_MAIN: 'agy-gem-right-main',
  RIGHT_BACKDROP: 'agy-gem-right-backdrop',
  RIGHT_DRAWER: 'agy-gem-right-drawer',
  RIGHT_OPEN: 'agy-gem-right-open',
  RIGHT_PUSHING: 'agy-gem-right-pushing',
  RIGHT_ANIMATING: 'agy-gem-right-animating',
  STRIP_EMPTY: 'agy-gem-strip-empty',
  DRAWER_HDR_ROW: 'agy-gem-drawer-header-row',
  DRAWER_HDR_TITLE: 'agy-gem-drawer-title',
  DRAWER_HDR_ACTIONS: 'agy-gem-drawer-actions',
  DRAWER_HDR_BTN: 'agy-gem-drawer-action-btn'
};

var _GEM_DRAWER_SEARCH_SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7.2"/><path d="M20 20l-4-4"/></svg>';
var _GEM_DRAWER_REMOTE_SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2.5" y="4" width="19" height="12.5" rx="2"/><path d="M8 20.5h8M12 16.5v4"/></svg>';
var _GEM_DRAWER_MOON_SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg>';
var _GEM_DRAWER_SUN_SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2.5M12 19.5V22M4.93 4.93l1.77 1.77M17.3 17.3l1.77 1.77M2 12h2.5M19.5 12H22M4.93 19.07l1.77-1.77M17.3 6.7l1.77-1.77"/></svg>';

function getGeminiIdsSafe() {
  if (typeof GEMINI_IDS !== 'undefined' && GEMINI_IDS) return GEMINI_IDS;
  return {
    STYLE_TOKENS: 'agy-gemini-tokens',
    STYLE_SURFACES: 'agy-gemini-surfaces',
    STYLE_COMPOSER: 'agy-gemini-composer',
    STYLE_DRAWER: 'agy-gemini-drawer',
    STYLE_SHEETS: 'agy-gemini-sheets',
    AURA_LAYER: 'agy-gemini-aura',
    WAVE_LAYER: 'agy-gemini-halftone-wave'
  };
}

function getGeminiAttrsSafe() {
  if (typeof GEMINI_ATTRS !== 'undefined' && GEMINI_ATTRS) return GEMINI_ATTRS;
  return {
    MARKER: 'data-agy-gemini',
    AURA_MODE: 'data-agy-aura'
  };
}

function getGeminiClassesSafe() {
  if (typeof GEMINI_CLASSES !== 'undefined' && GEMINI_CLASSES) return GEMINI_CLASSES;
  return {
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
}

function gemToggleClass(el, cls, active) {
  if (!el || !el.classList || !cls) return;
  try {
    var has = el.classList.contains(cls);
    if (active && !has) {
      el.classList.add(cls);
    } else if (!active && has) {
      el.classList.remove(cls);
    }
  } catch (_) {}
}

function gemSafeClosest(target, selector) {
  if (!target) return null;
  var el = target.nodeType === 1 ? target : target.parentElement;
  if (!el || typeof el.closest !== 'function') return null;
  try {
    return el.closest(selector);
  } catch (_) {
    return null;
  }
}

function gemPrefersReducedMotion() {
  try {
    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      var mql = window.matchMedia('(prefers-reduced-motion: reduce)');
      if (mql && mql.matches) return true;
    }
  } catch (_) {}
  return false;
}

function gemIsLiteMotion() {
  try {
    if (typeof isGeminiLiteMotionEnabled === 'function') {
      return Boolean(isGeminiLiteMotionEnabled());
    }
    if (typeof window !== 'undefined' && typeof window.__agLiteMotionEnabled === 'function') {
      return Boolean(window.__agLiteMotionEnabled());
    }
    if (typeof document !== 'undefined' && document.documentElement &&
        typeof document.documentElement.getAttribute === 'function') {
      return document.documentElement.getAttribute('data-agy-perf') === 'lite';
    }
  } catch (_) {}
  return false;
}

function gemMotionTimeoutMs(standardMs, liteMs) {
  return gemIsLiteMotion() ? liteMs : standardMs;
}

function gemFireHaptic(kind) {
  try {
    var k = String(kind || 'light');
    if (typeof window !== 'undefined') {
      if (typeof window.__agTouchHapticsEnabled === 'function' && !window.__agTouchHapticsEnabled()) {
        return;
      }
      if (typeof window.__agTriggerTouchHaptic === 'function') {
        window.__agTriggerTouchHaptic(k);
        return;
      }
      if (window.AndroidBridge && typeof window.AndroidBridge.performTouchHaptic === 'function') {
        window.AndroidBridge.performTouchHaptic(k);
        return;
      }
      if (window.Android && typeof window.Android.performTouchHaptic === 'function') {
        window.Android.performTouchHaptic(k);
      }
    }
  } catch (_) {}
}

function getAuraHost(doc) {
  if (!doc) return null;
  var sheet = null;
  try {
    sheet = doc.querySelector('.agy-sheet');
  } catch (_) {}
  if (sheet) return sheet;
  try {
    var root = doc.getElementById('root');
    if (root && root.children && root.children.length > 0) return root;
  } catch (_) {}
  return null;
}

function ensureGeminiOverlayNode(doc, host, id, attrs) {
  if (!doc || !host || !id) return null;
  var el = null;
  try {
    el = doc.getElementById(id);
  } catch (_) {}
  if (!el) {
    try {
      el = doc.createElement('div');
      el.id = id;
      el.setAttribute(attrs.MARKER, '1');
      el.setAttribute('aria-hidden', 'true');
      el.style.pointerEvents = 'none';
    } catch (_) {
      return null;
    }
  }
  if (el.parentElement !== host) {
    try {
      if (host.firstChild) {
        host.insertBefore(el, host.firstChild);
      } else {
        host.appendChild(el);
      }
    } catch (_) {}
  }
  return el;
}

function ensureGeminiAuraLayers(doc) {
  var host = getAuraHost(doc);
  if (!host) return { aura: null, wave: null };
  var ids = getGeminiIdsSafe();
  var attrs = getGeminiAttrsSafe();
  var aura = ensureGeminiOverlayNode(doc, host, ids.AURA_LAYER, attrs);
  var wave = ensureGeminiOverlayNode(doc, host, ids.WAVE_LAYER, attrs);
  if (aura && !aura.getAttribute(attrs.AURA_MODE)) {
    try {
      aura.setAttribute(attrs.AURA_MODE, _gemAuraMode);
    } catch (_) {}
  }
  return { aura: aura, wave: wave };
}

function applyGeminiAuraMode(doc, mode) {
  var resolved = mode === 'task' ? 'task' : 'chat';
  _gemAuraMode = resolved;
  if (!doc) return resolved;

  var classes = getGeminiClassesSafe();
  var attrs = getGeminiAttrsSafe();
  var ids = getGeminiIdsSafe();
  var isTask = resolved === 'task';

  if (doc.body) {
    gemToggleClass(doc.body, classes.TASK_AURA, isTask);
    try {
      if (doc.body.getAttribute(attrs.AURA_MODE) !== resolved) {
        doc.body.setAttribute(attrs.AURA_MODE, resolved);
      }
    } catch (_) {}
  }

  try {
    var sheet = doc.querySelector('.agy-sheet');
    if (sheet) gemToggleClass(sheet, classes.TASK_AURA, isTask);
  } catch (_) {}

  try {
    var auraEl = doc.getElementById(ids.AURA_LAYER);
    if (auraEl) {
      gemToggleClass(auraEl, classes.TASK_AURA, isTask);
      if (auraEl.getAttribute(attrs.AURA_MODE) !== resolved) {
        auraEl.setAttribute(attrs.AURA_MODE, resolved);
      }
    }
  } catch (_) {}

  return resolved;
}

function setGeminiAuraMode(mode) {
  var doc = typeof document !== 'undefined' ? document : null;
  if (mode === null || mode === undefined || mode === 'auto') {
    _gemManualAuraMode = null;
    syncGeminiDomState(doc);
    return _gemAuraMode;
  }
  var normalized = String(mode).toLowerCase() === 'task' ? 'task' : 'chat';
  _gemManualAuraMode = normalized;
  return applyGeminiAuraMode(doc, normalized);
}

function getGeminiAuraMode() {
  return _gemAuraMode;
}

function detectAutoAuraMode(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return 'chat';
  try {
    var explicit = doc.querySelector('[data-gemini-mode="task"], [data-agy-mode="task"]');
    if (explicit) return 'task';

    var homeTabs = doc.querySelectorAll('.agy-home [role="tab"][aria-selected="true"], .agy-home button[aria-pressed="true"]');
    for (var i = 0; i < homeTabs.length; i++) {
      var txt = (homeTabs[i].textContent || '').trim();
      if (/^(task|planning|agent)\b/i.test(txt)) {
        return 'task';
      }
    }
  } catch (_) {}
  return 'chat';
}

function isSidebarDrawerOpen(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return false;
  try {
    var backdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
    if (!backdrop) return false;
    var drawer = backdrop.nextElementSibling;
    if (drawer && drawer.nodeType === 1 && typeof drawer.getAttribute === 'function') {
      var ariaHidden = drawer.getAttribute('aria-hidden');
      if (ariaHidden === 'false') return true;
      if (ariaHidden === 'true') return false;
    }
    var pe = backdrop.style ? backdrop.style.pointerEvents : '';
    if (pe === 'auto') return true;
    if (pe === 'none') return false;
    if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
      return window.getComputedStyle(backdrop).pointerEvents === 'auto';
    }
  } catch (_) {}
  return false;
}

function isPortraitSidebarViewport() {
  try {
    if (typeof window === 'undefined') return false;
    var vw = window.innerWidth || (document && document.documentElement && document.documentElement.clientWidth) || 0;
    return vw > 0 && vw <= 520;
  } catch (_) {
    return false;
  }
}

function hasClassSubstring(el, sub) {
  if (!el || typeof el.className !== 'string') return false;
  return el.className.indexOf(sub) !== -1;
}

function findSettingsLayoutParts(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return null;
  var scroller = null;
  try {
    scroller = doc.querySelector('[data-testid="settings-main-scroller"]');
  } catch (_) {}
  if (!scroller) return null;

  var modalContainer = gemSafeClosest(scroller, '.settings-modal-container');
  var shell = null;
  var cur = scroller.parentElement;
  var steps = 0;
  while (cur && cur !== modalContainer && cur !== doc.body && cur !== doc.documentElement && steps < 10) {
    steps++;
    if (cur.classList && cur.classList.contains('flex-col') && cur.children && cur.children.length >= 2) {
      var hasMenuOrHeader = false;
      for (var i = 0; i < cur.children.length; i++) {
        var ch = cur.children[i];
        if (!ch || ch.nodeType !== 1) continue;
        if (ch.classList && ch.classList.contains(SIDEBAR_CLASSES.SETTINGS_GHOST)) continue;
        var tag = (ch.tagName || '').toUpperCase();
        if (tag === 'BUTTON' ||
            (ch.classList && ch.classList.contains('h-12')) ||
            (ch.getAttribute && ch.getAttribute('data-testid') === 'settings-menu-drawer') ||
            (ch.classList && ch.classList.contains('surface-opaque') && ch.querySelector && ch.querySelector('[data-testid="settings-sidebar"]'))) {
          hasMenuOrHeader = true;
          break;
        }
      }
      if (hasMenuOrHeader) {
        shell = cur;
        break;
      }
    }
    cur = cur.parentElement;
  }

  var modalCloseBtn = null;
  if (modalContainer && modalContainer.children) {
    for (var m = 0; m < modalContainer.children.length; m++) {
      var mc = modalContainer.children[m];
      if (mc && mc.nodeType === 1 && (mc.tagName || '').toUpperCase() === 'BUTTON') {
        modalCloseBtn = mc;
        break;
      }
    }
  }

  if (!shell) {
    return {
      modalContainer: modalContainer,
      shell: null,
      pane: null,
      header: null,
      menuBtn: null,
      modalCloseBtn: modalCloseBtn,
      backdrop: null,
      drawer: null,
      isOpen: false
    };
  }

  var pane = null;
  var header = null;
  var menuBtn = null;
  var drawer = null;
  var backdrop = null;
  var kids = shell.children || [];
  for (var k = 0; k < kids.length; k++) {
    var kid = kids[k];
    if (!kid || kid.nodeType !== 1) continue;
    if (kid.classList && kid.classList.contains(SIDEBAR_CLASSES.SETTINGS_GHOST)) continue;
    if (kid === scroller || (typeof kid.contains === 'function' && kid.contains(scroller))) {
      pane = kid;
      continue;
    }
    var kTag = (kid.tagName || '').toUpperCase();
    if (kTag === 'BUTTON' && !menuBtn) {
      menuBtn = kid;
      continue;
    }
    if (kTag === 'DIV') {
      var hasSidebar = false;
      try {
        hasSidebar = Boolean(
          (kid.getAttribute && kid.getAttribute('data-testid') === 'settings-menu-drawer') ||
          (kid.querySelector && kid.querySelector('[data-testid="settings-sidebar"]'))
        );
      } catch (_) {}
      if (hasSidebar) {
        drawer = kid;
        continue;
      }
      if (!header && ((kid.classList && kid.classList.contains('h-12')) ||
          (!hasClassSubstring(kid, 'inset-0') && !hasClassSubstring(kid, 'bg-black')))) {
        header = kid;
        continue;
      }
      if (hasClassSubstring(kid, 'inset-0') || hasClassSubstring(kid, 'bg-black')) {
        backdrop = kid;
      }
    }
  }

  if (drawer && !backdrop) {
    var prev = drawer.previousElementSibling;
    if (prev && prev.nodeType === 1 && (prev.tagName || '').toUpperCase() === 'DIV' &&
        prev !== header && prev !== pane &&
        !(prev.classList && prev.classList.contains(SIDEBAR_CLASSES.SETTINGS_GHOST))) {
      backdrop = prev;
    }
  }
  if (!backdrop) {
    try {
      backdrop = doc.querySelector('[data-testid="settings-menu-backdrop"]');
    } catch (_) {}
  }

  return {
    modalContainer: modalContainer,
    shell: shell,
    pane: pane,
    header: header,
    menuBtn: menuBtn,
    modalCloseBtn: modalCloseBtn,
    backdrop: backdrop,
    drawer: drawer,
    isOpen: Boolean(drawer)
  };
}

function clearSettingsCloseGhost(doc) {
  if (_gemSettingsGhostTimer) {
    clearTimeout(_gemSettingsGhostTimer);
    _gemSettingsGhostTimer = 0;
  }
  if (_gemSettingsGhostEl) {
    try {
      if (_gemSettingsGhostEl.parentNode) {
        _gemSettingsGhostEl.parentNode.removeChild(_gemSettingsGhostEl);
      }
    } catch (_) {}
    _gemSettingsGhostEl = null;
  }
  try {
    if (doc && doc.body) {
      gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING, false);
    }
    var shells = doc ? doc.querySelectorAll('.' + SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING) : [];
    for (var i = 0; i < shells.length; i++) {
      gemToggleClass(shells[i], SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING, false);
    }
  } catch (_) {}
  setSchedulerMotion(false, 'settings-drawer-close');
}

function prepareSettingsDrawerGhost(drawerEl) {
  if (!drawerEl || !isPortraitSidebarViewport() || gemPrefersReducedMotion()) return null;
  if (Date.now() < _gemSuppressSettingsGhostUntil) return null;
  try {
    var scrollTop = 0;
    var scrollBody = drawerEl.querySelector('[data-testid="settings-sidebar"] > div');
    if (scrollBody) scrollTop = scrollBody.scrollTop || 0;
    var clone = drawerEl.cloneNode(true);
    var attrs = getGeminiAttrsSafe();
    clone.setAttribute(attrs.MARKER, '1');
    clone.setAttribute('aria-hidden', 'true');
    clone.removeAttribute('id');
    clone.removeAttribute('data-testid');
    clone.removeAttribute('data-agy-drawer-reveal');
    clone.removeAttribute('data-agy-drawer-settled');
    clone.className = SIDEBAR_CLASSES.SETTINGS_GHOST;
    clone.style.transition = '';
    clone.style.transform = '';
    clone.style.opacity = '';
    clone.style.animation = '';
    clone.style.pointerEvents = 'none';
    var idNodes = clone.querySelectorAll('[id]');
    for (var i = 0; i < idNodes.length; i++) {
      idNodes[i].removeAttribute('id');
    }
    return { node: clone, scrollTop: scrollTop };
  } catch (_) {
    return null;
  }
}

function mountSettingsCloseGhost(doc, shell, modalContainer, ghostInfo) {
  if (!doc || !shell || !ghostInfo || !ghostInfo.node) return;
  if (Date.now() < _gemSuppressSettingsGhostUntil) return;
  if (doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING)) return;
  clearSettingsCloseGhost(doc);
  try {
    shell.appendChild(ghostInfo.node);
    _gemSettingsGhostEl = ghostInfo.node;
    if (ghostInfo.scrollTop > 0) {
      var clonedScroll = ghostInfo.node.querySelector('[data-testid="settings-sidebar"] > div');
      if (clonedScroll) clonedScroll.scrollTop = ghostInfo.scrollTop;
    }
    gemToggleClass(shell, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, false);
    gemToggleClass(shell, SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING, true);
    if (modalContainer) {
      gemToggleClass(modalContainer, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, false);
    }
    if (doc.body) {
      gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, false);
      gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING, true);
    }
    var ghostSchedMs = gemMotionTimeoutMs(220, 100);
    var ghostCleanMs = gemMotionTimeoutMs(210, 95);
    setSchedulerMotion(true, 'settings-drawer-close', ghostSchedMs);
    _gemSettingsGhostTimer = setTimeout(function () {
      _gemSettingsGhostTimer = 0;
      clearSettingsCloseGhost(doc);
    }, ghostCleanMs);
  } catch (_) {
    clearSettingsCloseGhost(doc);
  }
}

function findRightSidebarParts(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return null;
  var popover = null;
  try {
    popover = doc.querySelector('[data-testid="side-panel-popover"]');
  } catch (_) {}
  if (!popover) return null;

  var host = popover.parentElement || null;
  var main = popover.previousElementSibling || null;
  if (main && main.nodeType !== 1) main = null;

  var backdrop = null;
  try {
    backdrop = popover.querySelector('[data-testid="side-panel-popover-backdrop"]');
  } catch (_) {}
  var kids = popover.children || [];
  if (!backdrop && kids.length >= 1) backdrop = kids[0];
  var drawer = (backdrop && backdrop.nextElementSibling) || (kids.length >= 2 ? kids[1] : null);
  if (drawer === backdrop) drawer = null;

  var isOpen = false;
  if (main && typeof main.getAttribute === 'function' && main.getAttribute('data-split-overlaid') === 'true') {
    isOpen = true;
  } else if (drawer && drawer.style && drawer.style.visibility === 'visible') {
    isOpen = true;
  } else if (drawer && drawer.style && drawer.style.visibility === 'hidden') {
    isOpen = false;
  } else if (backdrop && backdrop.style && backdrop.style.pointerEvents === 'auto') {
    isOpen = true;
  } else if (drawer && drawer.querySelector) {
    try {
      isOpen = Boolean(drawer.querySelector('[data-side-panel-open="true"]'));
    } catch (_) {}
  }

  return {
    popover: popover,
    host: host,
    main: main,
    backdrop: backdrop,
    drawer: drawer,
    isOpen: isOpen
  };
}

function tagRightSidebarParts(parts) {
  if (!parts) return;
  if (parts.host) gemToggleClass(parts.host, SIDEBAR_CLASSES.RIGHT_HOST, true);
  if (parts.main) gemToggleClass(parts.main, SIDEBAR_CLASSES.RIGHT_MAIN, true);
  if (parts.backdrop) gemToggleClass(parts.backdrop, SIDEBAR_CLASSES.RIGHT_BACKDROP, true);
  if (parts.drawer) gemToggleClass(parts.drawer, SIDEBAR_CLASSES.RIGHT_DRAWER, true);
}

function setSchedulerMotion(active, key, maxMs) {
  try {
    if (typeof window !== 'undefined' &&
        window.__agDomScheduler &&
        typeof window.__agDomScheduler.setMotionActive === 'function') {
      window.__agDomScheduler.setMotionActive(active, key, maxMs);
    }
  } catch (_) {}
}

function clearLeftDrawerAnimating(doc) {
  if (_gemLeftAnimTimer) {
    clearTimeout(_gemLeftAnimTimer);
    _gemLeftAnimTimer = 0;
  }
  if (_gemLeftAnimCleanup) {
    var clean = _gemLeftAnimCleanup;
    _gemLeftAnimCleanup = null;
    try { clean(); } catch (_) {}
  }
  var animCls = getGeminiClassesSafe().DRAWER_ANIMATING || 'agy-gem-drawer-animating';
  try {
    if (doc && doc.body) gemToggleClass(doc.body, animCls, false);
    var shell = doc ? doc.querySelector('.agy-shell') : null;
    if (shell) gemToggleClass(shell, animCls, false);
  } catch (_) {}
  setSchedulerMotion(false, 'left-drawer');
}

function armLeftDrawerAnimating(doc, fallbackMs, pauseScheduler, onSettled) {
  if (!doc) return;
  if (_gemLeftAnimTimer) {
    clearTimeout(_gemLeftAnimTimer);
    _gemLeftAnimTimer = 0;
  }
  if (_gemLeftAnimCleanup) {
    var prevClean = _gemLeftAnimCleanup;
    _gemLeftAnimCleanup = null;
    try { prevClean(); } catch (_) {}
  }
  var animCls = getGeminiClassesSafe().DRAWER_ANIMATING || 'agy-gem-drawer-animating';
  var shell = null;
  var sheet = null;
  try {
    shell = doc.querySelector('.agy-shell');
    sheet = (shell && shell.querySelector('.agy-sheet')) || doc.querySelector('.agy-sheet');
  } catch (_) {}
  if (shell) gemToggleClass(shell, animCls, true);
  if (doc.body) gemToggleClass(doc.body, animCls, true);

  var ms = typeof fallbackMs === 'number' && fallbackMs > 0 ? fallbackMs : 260;
  if (pauseScheduler) {
    setSchedulerMotion(true, 'left-drawer', ms);
  }

  var finished = false;
  function finish() {
    if (finished) return;
    finished = true;
    clearLeftDrawerAnimating(doc);
    if (typeof onSettled === 'function') {
      try { onSettled(); } catch (_) {}
    }
  }

  if (sheet && typeof sheet.addEventListener === 'function' && pauseScheduler) {
    var onEnd = function (ev) {
      if (ev && ev.target !== sheet) return;
      if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
      finish();
    };
    sheet.addEventListener('transitionend', onEnd);
    _gemLeftAnimCleanup = function () {
      try { sheet.removeEventListener('transitionend', onEnd); } catch (_) {}
    };
  }
  _gemLeftAnimTimer = setTimeout(finish, ms);
}

function clearSettingsDrawerAnimating(doc) {
  if (_gemSettingsAnimTimer) {
    clearTimeout(_gemSettingsAnimTimer);
    _gemSettingsAnimTimer = 0;
  }
  if (_gemSettingsAnimCleanup) {
    var clean = _gemSettingsAnimCleanup;
    _gemSettingsAnimCleanup = null;
    try { clean(); } catch (_) {}
  }
  try {
    if (doc && doc.body) gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING, false);
    var shells = doc ? doc.querySelectorAll('.' + SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING) : [];
    for (var i = 0; i < shells.length; i++) {
      gemToggleClass(shells[i], SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING, false);
    }
  } catch (_) {}
  setSchedulerMotion(false, 'settings-drawer');
}

function armSettingsDrawerAnimating(doc, shell, pane, fallbackMs, pauseScheduler, onSettled) {
  if (!doc) return;
  if (_gemSettingsAnimTimer) {
    clearTimeout(_gemSettingsAnimTimer);
    _gemSettingsAnimTimer = 0;
  }
  if (_gemSettingsAnimCleanup) {
    var prevClean = _gemSettingsAnimCleanup;
    _gemSettingsAnimCleanup = null;
    try { prevClean(); } catch (_) {}
  }
  if (shell) gemToggleClass(shell, SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING, true);
  if (doc.body) gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING, true);
  var ms = typeof fallbackMs === 'number' && fallbackMs > 0 ? fallbackMs : 260;
  if (pauseScheduler) {
    setSchedulerMotion(true, 'settings-drawer', ms);
  }
  var finished = false;
  function finish() {
    if (finished) return;
    finished = true;
    clearSettingsDrawerAnimating(doc);
    if (typeof onSettled === 'function') {
      try { onSettled(); } catch (_) {}
    }
  }
  if (pane && typeof pane.addEventListener === 'function' && pauseScheduler) {
    var onEnd = function (ev) {
      if (ev && ev.target !== pane) return;
      if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
      finish();
    };
    pane.addEventListener('transitionend', onEnd);
    _gemSettingsAnimCleanup = function () {
      try { pane.removeEventListener('transitionend', onEnd); } catch (_) {}
    };
  }
  _gemSettingsAnimTimer = setTimeout(finish, ms);
}

function clearRightCloseAnimation(doc, host) {
  if (_gemRightAnimTimer) {
    clearTimeout(_gemRightAnimTimer);
    _gemRightAnimTimer = 0;
  }
  if (_gemRightAnimCleanup) {
    var clean = _gemRightAnimCleanup;
    _gemRightAnimCleanup = null;
    try { clean(); } catch (_) {}
  }
  try {
    if (host) gemToggleClass(host, SIDEBAR_CLASSES.RIGHT_ANIMATING, false);
    if (doc && doc.body) gemToggleClass(doc.body, SIDEBAR_CLASSES.RIGHT_ANIMATING, false);
    var leftovers = doc ? doc.querySelectorAll('.' + SIDEBAR_CLASSES.RIGHT_ANIMATING) : [];
    for (var i = 0; i < leftovers.length; i++) {
      gemToggleClass(leftovers[i], SIDEBAR_CLASSES.RIGHT_ANIMATING, false);
    }
  } catch (_) {}
  setSchedulerMotion(false, 'right-drawer');
}

function armRightCloseAnimation(doc, host, fallbackMs, pauseScheduler, onSettled, listenTransitionEnd) {
  if (!doc) return;
  if (_gemRightAnimTimer) {
    clearTimeout(_gemRightAnimTimer);
    _gemRightAnimTimer = 0;
  }
  if (_gemRightAnimCleanup) {
    var prevClean = _gemRightAnimCleanup;
    _gemRightAnimCleanup = null;
    try { prevClean(); } catch (_) {}
  }
  if (host) gemToggleClass(host, SIDEBAR_CLASSES.RIGHT_ANIMATING, true);
  if (doc.body) gemToggleClass(doc.body, SIDEBAR_CLASSES.RIGHT_ANIMATING, true);
  var ms = typeof fallbackMs === 'number' && fallbackMs > 0 ? fallbackMs : 280;
  if (pauseScheduler) {
    setSchedulerMotion(true, 'right-drawer', ms);
  }
  var finished = false;
  function finish() {
    if (finished) return;
    finished = true;
    clearRightCloseAnimation(doc, host);
    if (typeof onSettled === 'function') {
      try { onSettled(); } catch (_) {}
    }
  }
  var mainEl = null;
  try {
    mainEl = host && host.querySelector ? host.querySelector('.' + SIDEBAR_CLASSES.RIGHT_MAIN) : null;
  } catch (_) {}
  var shouldListenEnd = typeof listenTransitionEnd === 'boolean' ? listenTransitionEnd : Boolean(pauseScheduler);
  if (mainEl && typeof mainEl.addEventListener === 'function' && shouldListenEnd) {
    var onEnd = function (ev) {
      if (ev && ev.target !== mainEl) return;
      if (ev && ev.propertyName && ev.propertyName !== 'transform') return;
      finish();
    };
    mainEl.addEventListener('transitionend', onEnd);
    _gemRightAnimCleanup = function () {
      try { mainEl.removeEventListener('transitionend', onEnd); } catch (_) {}
    };
  }
  _gemRightAnimTimer = setTimeout(finish, ms);
}

function syncLeftDrawerFast(doc) {
  if (!doc || !doc.body) return false;
  var classes = getGeminiClassesSafe();
  if (doc.body.classList && doc.body.classList.contains(classes.DRAWER_PUSHING)) {
    return false;
  }
  var drawerOpen = isSidebarDrawerOpen(doc);
  var shell = null;
  try {
    shell = doc.querySelector('.agy-shell');
  } catch (_) {}
  var prevOpen = Boolean(
    (shell && shell.classList && shell.classList.contains(classes.DRAWER_OPEN)) ||
    (doc.body.classList && doc.body.classList.contains(classes.DRAWER_OPEN))
  );
  if (drawerOpen === prevOpen && drawerOpen === _gemLastLeftOpen) {
    if (drawerOpen) {
      try { syncDrawerHeader(doc); } catch (_) {}
    }
    return false;
  }
  _gemLastLeftOpen = drawerOpen;
  if (drawerOpen) {
    try { syncDrawerHeader(doc); } catch (_) {}
  }
  if (!gemPrefersReducedMotion()) {
    armLeftDrawerAnimating(doc, gemMotionTimeoutMs(drawerOpen ? 260 : 230, drawerOpen ? 115 : 105), true, function () {
      syncGeminiDomState(doc);
    });
  }
  gemToggleClass(doc.body, classes.DRAWER_OPEN, drawerOpen);
  if (shell) {
    gemToggleClass(shell, classes.DRAWER_OPEN, drawerOpen);
  }
  if (!drawerOpen) {
    try {
      var sbBackdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
      var sbDrawer = sbBackdrop && sbBackdrop.nextElementSibling;
      if (sbDrawer && typeof sbDrawer.removeAttribute === 'function') {
        sbDrawer.removeAttribute('data-agy-drawer-settled');
        sbDrawer.removeAttribute('data-agy-drawer-reveal');
      }
    } catch (_) {}
  }
  return true;
}

function isCurrentThemeDark(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return false;
  var root = targetDoc.documentElement;
  var body = targetDoc.body;
  try {
    if (root.getAttribute && root.getAttribute('data-agy-ambient') === 'true') {
      var ambientMode = root.getAttribute('data-agy-ambient-mode') || (body && body.getAttribute && body.getAttribute('data-agy-ambient-mode')) || '';
      return ambientMode !== 'light';
    }
  } catch (_) {}
  try {
    if (root.classList && root.classList.contains('dark')) return true;
    if (body && body.classList && (body.classList.contains('theme-dark') || body.classList.contains('dark'))) return true;
    if (root.style && String(root.style.colorScheme || '').trim().toLowerCase() === 'dark') return true;
  } catch (_) {}
  return false;
}

function updateDrawerThemeButton(themeBtn, isDark) {
  if (!themeBtn) return;
  var nextState = isDark ? 'dark' : 'light';
  if (themeBtn.getAttribute('data-agy-theme-state') === nextState) return;
  themeBtn.setAttribute('data-agy-theme-state', nextState);
  themeBtn.setAttribute('aria-label', isDark ? 'Switch to light mode' : 'Switch to dark mode');
  try {
    themeBtn.title = isDark ? 'Switch to light mode' : 'Switch to dark mode';
  } catch (_) {}
  themeBtn.innerHTML = isDark ? _GEM_DRAWER_SUN_SVG : _GEM_DRAWER_MOON_SVG;
}

function findNativeDrawerCloseButton(row) {
  if (!row || typeof row.querySelectorAll !== 'function') return null;
  var btns = row.querySelectorAll('button');
  for (var i = 0; i < btns.length; i++) {
    var b = btns[i];
    if (b && b.parentElement === row && b.getAttribute && b.getAttribute('data-agy-drawer-action') === null) {
      return b;
    }
  }
  return null;
}

function triggerDrawerSearch(doc, headerRow) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc) return;
  gemFireHaptic('light');
  try {
    var closeBtn = findNativeDrawerCloseButton(headerRow);
    var backdrop = targetDoc.querySelector('[data-testid="sidebar-popover-backdrop"]');
    var drawer = backdrop && backdrop.nextElementSibling;
    var ariaOpen = Boolean(drawer && drawer.getAttribute && drawer.getAttribute('aria-hidden') === 'false');
    var pe = backdrop && backdrop.style ? backdrop.style.pointerEvents : '';
    if (closeBtn && (ariaOpen || pe === 'auto' || (targetDoc.body && targetDoc.body.classList && targetDoc.body.classList.contains('agy-gem-drawer-open')))) {
      try { closeBtn.click(); } catch (_) {}
    }
  } catch (_) {}
  var openPicker = function () {
    try {
      var targetBtn = targetDoc.querySelector('[data-testid="mobile-search-conversations"], [data-testid="sidebar-search-button"]');
      if (targetBtn && typeof targetBtn.click === 'function') {
        targetBtn.click();
        return;
      }
      var nav = (typeof navigator !== 'undefined' && navigator.platform) ? String(navigator.platform).toLowerCase() : '';
      var isMac = nav.indexOf('mac') !== -1 || nav.indexOf('iphone') !== -1 || nav.indexOf('ipad') !== -1;
      var EventCtor = (typeof window !== 'undefined' && window.KeyboardEvent) || (typeof KeyboardEvent !== 'undefined' ? KeyboardEvent : null);
      if (EventCtor && targetDoc.body && typeof targetDoc.body.dispatchEvent === 'function') {
        var ev = new EventCtor('keydown', {
          key: 'k',
          code: 'KeyK',
          ctrlKey: !isMac,
          metaKey: isMac,
          bubbles: true,
          cancelable: true
        });
        targetDoc.body.dispatchEvent(ev);
      }
    } catch (_) {}
  };
  if (typeof setTimeout === 'function') {
    setTimeout(openPicker, 60);
  } else {
    openPicker();
  }
}

function toggleDrawerTheme(doc, themeBtn) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc) return;
  gemFireHaptic('light');
  var currentlyDark = isCurrentThemeDark(targetDoc);
  var nextTheme = currentlyDark ? 'light' : 'dark';
  var handled = false;
  try {
    if (typeof window !== 'undefined' &&
        window.__agAmbientTheme &&
        typeof window.__agAmbientTheme.getState === 'function' &&
        typeof window.__agAmbientTheme.setMode === 'function') {
      var ambientState = window.__agAmbientTheme.getState();
      if (ambientState && ambientState.enabled) {
        window.__agAmbientTheme.setMode(nextTheme);
        handled = true;
      }
    }
  } catch (_) {}
  if (!handled) {
    try {
      if (typeof window !== 'undefined' &&
          window.__agUpstreamThemeMode &&
          typeof window.__agUpstreamThemeMode.set === 'function') {
        window.__agUpstreamThemeMode.set(nextTheme === 'dark' ? 3 : 2);
        handled = true;
      }
    } catch (_) {}
  }
  if (!handled) {
    var isDark = (nextTheme === 'dark');
    try {
      var root = targetDoc.documentElement;
      var body = targetDoc.body;
      if (root && root.classList) {
        root.classList.toggle('dark', isDark);
        root.classList.toggle('light', !isDark);
      }
      if (root && root.style) {
        root.style.colorScheme = nextTheme;
      }
      if (body && body.classList) {
        body.classList.toggle('dark', isDark);
        body.classList.toggle('dark-theme', isDark);
        body.classList.toggle('theme-dark', isDark);
        body.classList.toggle('theme-light', !isDark);
      }
      if (typeof window !== 'undefined' && window.Android && typeof window.Android.setThemeByUser === 'function') {
        window.Android.setThemeByUser(window.__AG_NATIVE_BRIDGE_TOKEN__ || '', nextTheme);
      }
    } catch (_) {}
  }
  updateDrawerThemeButton(themeBtn, nextTheme === 'dark');
  if (typeof setTimeout === 'function') {
    setTimeout(function () {
      try { syncDrawerHeader(targetDoc); } catch (_) {}
    }, 100);
  }
}

function getDrawerRemoteInfo(nav) {
  var trigger = nav && typeof nav.querySelector === 'function'
    ? nav.querySelector('[data-testid="instance-selector-trigger"]')
    : null;
  var hasSwitcher = Boolean(trigger);
  var isDirect = false;
  var isCloud = false;
  var label = '';
  try {
    if (typeof window !== 'undefined') {
      isDirect = Boolean(
        window.__AG_DIRECT_REMOTE__ === true ||
        (window.__AG_REMOTE_TARGET__ && window.__AG_REMOTE_TARGET__.mode === 'direct')
      );
      isCloud = Boolean(window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl);
    }
  } catch (_) {}
  var isRemote = Boolean(hasSwitcher || isDirect || isCloud);
  if (isRemote) {
    try {
      if (typeof window !== 'undefined' &&
          window.__agRemoteDesktop &&
          typeof window.__agRemoteDesktop.getWorkspaceState === 'function') {
        var st = window.__agRemoteDesktop.getWorkspaceState();
        if (st && st.name) label = String(st.name).trim();
      }
    } catch (_) {}
    if (!label && trigger && typeof trigger.getAttribute === 'function') {
      label = String(trigger.getAttribute('data-agy-instance-name') || trigger.textContent || '')
        .replace(/\s*▾\s*$/, '')
        .trim();
    }
    if (!label) {
      try {
        if (typeof window !== 'undefined' && window.__AG_REMOTE_TARGET__ && window.__AG_REMOTE_TARGET__.name) {
          label = String(window.__AG_REMOTE_TARGET__.name).trim();
        }
      } catch (_) {}
    }
  }
  return {
    hasSwitcher: hasSwitcher,
    isRemote: isRemote,
    label: label || 'Desktop'
  };
}

function openDrawerRemoteModal(nav) {
  gemFireHaptic('light');
  try {
    if (typeof window !== 'undefined' &&
        window.__agRemoteDesktop &&
        typeof window.__agRemoteDesktop.openModal === 'function') {
      window.__agRemoteDesktop.openModal();
      return true;
    }
  } catch (_) {}
  try {
    var trigger = nav && typeof nav.querySelector === 'function'
      ? nav.querySelector('[data-testid="instance-selector-trigger"]')
      : null;
    if (trigger && typeof trigger.click === 'function') {
      trigger.click();
      return true;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__agSettingsNavigateScreen === 'function') {
      window.__agSettingsNavigateScreen('Remote', null);
      return true;
    }
  } catch (_) {}
  return false;
}

function syncDrawerHeader(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || typeof targetDoc.querySelector !== 'function') return false;
  var row = targetDoc.querySelector('[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [role="navigation"] > div:first-child > div');
  if (!row) return false;
  var nativeCloseBtn = findNativeDrawerCloseButton(row);
  if (!nativeCloseBtn) return false;

  if (!row.classList.contains(SIDEBAR_CLASSES.DRAWER_HDR_ROW)) {
    row.classList.add(SIDEBAR_CLASSES.DRAWER_HDR_ROW);
  }

  var titleEl = row.querySelector('.' + SIDEBAR_CLASSES.DRAWER_HDR_TITLE);
  if (!titleEl) {
    titleEl = targetDoc.createElement('span');
    titleEl.className = SIDEBAR_CLASSES.DRAWER_HDR_TITLE;
    titleEl.textContent = 'Chats';
    row.insertBefore(titleEl, row.firstChild);
  } else if (titleEl.textContent !== 'Chats') {
    titleEl.textContent = 'Chats';
  }

  var actionsEl = row.querySelector('.' + SIDEBAR_CLASSES.DRAWER_HDR_ACTIONS);
  if (!actionsEl) {
    actionsEl = targetDoc.createElement('div');
    actionsEl.className = SIDEBAR_CLASSES.DRAWER_HDR_ACTIONS;
    var searchBtn = targetDoc.createElement('button');
    searchBtn.type = 'button';
    searchBtn.className = SIDEBAR_CLASSES.DRAWER_HDR_BTN;
    searchBtn.setAttribute('data-agy-drawer-action', 'search');
    searchBtn.setAttribute('aria-label', 'Search conversations');
    try { searchBtn.title = 'Search conversations'; } catch (_) {}
    searchBtn.innerHTML = _GEM_DRAWER_SEARCH_SVG;
    searchBtn.addEventListener('click', function (ev) {
      try { if (ev && ev.stopPropagation) ev.stopPropagation(); } catch (_) {}
      triggerDrawerSearch(targetDoc, row);
    });

    var themeBtn = targetDoc.createElement('button');
    themeBtn.type = 'button';
    themeBtn.className = SIDEBAR_CLASSES.DRAWER_HDR_BTN;
    themeBtn.setAttribute('data-agy-drawer-action', 'theme');
    themeBtn.addEventListener('click', function (ev) {
      try { if (ev && ev.stopPropagation) ev.stopPropagation(); } catch (_) {}
      toggleDrawerTheme(targetDoc, themeBtn);
    });

    actionsEl.appendChild(searchBtn);
    actionsEl.appendChild(themeBtn);
    row.insertBefore(actionsEl, nativeCloseBtn);
  }

  var nav = null;
  try {
    nav = row.closest ? row.closest('[role="navigation"]') : null;
  } catch (_) {}

  var remoteInfo = getDrawerRemoteInfo(nav);
  var remoteBtnEl = actionsEl.querySelector('[data-agy-drawer-action="remote"]');
  var searchBtnEl = actionsEl.querySelector('[data-agy-drawer-action="search"]');
  if (remoteInfo.isRemote) {
    if (!remoteBtnEl) {
      remoteBtnEl = targetDoc.createElement('button');
      remoteBtnEl.type = 'button';
      remoteBtnEl.className = SIDEBAR_CLASSES.DRAWER_HDR_BTN;
      remoteBtnEl.setAttribute('data-agy-drawer-action', 'remote');
      remoteBtnEl.setAttribute('data-testid', 'agy-drawer-remote-button');
      remoteBtnEl.innerHTML = _GEM_DRAWER_REMOTE_SVG;
      remoteBtnEl.addEventListener('click', function (ev) {
        try {
          if (ev && ev.preventDefault) ev.preventDefault();
          if (ev && ev.stopPropagation) ev.stopPropagation();
        } catch (_) {}
        var currentNav = null;
        try { currentNav = row.closest ? row.closest('[role="navigation"]') : nav; } catch (_) {}
        openDrawerRemoteModal(currentNav);
      });
    }
    var remoteLabel = 'Remote Desktop: ' + remoteInfo.label;
    if (remoteBtnEl.getAttribute('aria-label') !== remoteLabel) {
      remoteBtnEl.setAttribute('aria-label', remoteLabel);
      try { remoteBtnEl.title = remoteLabel; } catch (_) {}
    }
    if (remoteBtnEl.getAttribute('data-agy-instance-name') !== remoteInfo.label) {
      remoteBtnEl.setAttribute('data-agy-instance-name', remoteInfo.label);
    }
    if (remoteBtnEl.parentElement !== actionsEl || (searchBtnEl && remoteBtnEl.nextElementSibling !== searchBtnEl)) {
      actionsEl.insertBefore(remoteBtnEl, searchBtnEl || actionsEl.firstChild);
    }
  } else if (remoteBtnEl && remoteBtnEl.parentElement && typeof remoteBtnEl.parentElement.removeChild === 'function') {
    remoteBtnEl.parentElement.removeChild(remoteBtnEl);
  }

  var themeBtnEl = actionsEl.querySelector('[data-agy-drawer-action="theme"]');
  updateDrawerThemeButton(themeBtnEl, isCurrentThemeDark(targetDoc));

  try {
    if (nav) {
      if (remoteInfo.isRemote) {
        if (row.getAttribute('data-agy-drawer-remote') !== '1') {
          row.setAttribute('data-agy-drawer-remote', '1');
        }
      } else if (row.getAttribute('data-agy-drawer-remote') !== null) {
        row.removeAttribute('data-agy-drawer-remote');
      }
      if (remoteInfo.hasSwitcher) {
        nav.setAttribute('data-agy-has-instance-switcher', '1');
      } else if (nav.getAttribute('data-agy-has-instance-switcher') !== null) {
        nav.removeAttribute('data-agy-has-instance-switcher');
      }
    }
  } catch (_) {}

  return true;
}

function syncRightDrawerFast(doc) {
  if (!doc || !doc.body) return false;
  if (doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_PUSHING)) {
    return false;
  }
  var rightParts = findRightSidebarParts(doc);
  var rightOpen = Boolean(rightParts && rightParts.isOpen);
  var host = rightParts && rightParts.host;
  var prevOpen = Boolean(
    (host && host.classList && host.classList.contains(SIDEBAR_CLASSES.RIGHT_OPEN)) ||
    (doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_OPEN))
  );
  if (rightOpen === prevOpen && rightOpen === _gemLastRightOpen) {
    return false;
  }
  if (rightParts) {
    tagRightSidebarParts(rightParts);
    if (rightParts.drawer && !rightOpen && typeof rightParts.drawer.removeAttribute === 'function') {
      try {
        rightParts.drawer.removeAttribute('data-agy-drawer-settled');
        rightParts.drawer.removeAttribute('data-agy-drawer-reveal');
      } catch (_) {}
    }
  }
  _gemLastRightOpen = rightOpen;
  if (host && !gemPrefersReducedMotion()) {
    armRightCloseAnimation(doc, host, gemMotionTimeoutMs(rightOpen ? 280 : 240, rightOpen ? 120 : 110), true, function () {
      syncGeminiDomState(doc);
    });
  }
  if (host) gemToggleClass(host, SIDEBAR_CLASSES.RIGHT_OPEN, rightOpen);
  gemToggleClass(doc.body, SIDEBAR_CLASSES.RIGHT_OPEN, rightOpen);
  try {
    if (typeof syncHeaderPillJoinState === 'function') {
      syncHeaderPillJoinState(doc);
    }
  } catch (_) {}
  return true;
}

function syncRightTabStripState(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  try {
    var strips = doc.querySelectorAll('[data-side-panel-strip]');
    for (var i = 0; i < strips.length; i++) {
      var strip = strips[i];
      if (!strip) continue;
      var activeTab = strip.getAttribute ? (strip.getAttribute('data-active-tab-id') || '') : '';
      var scroller = strip.querySelector('[data-testid="side-panel-tab-strip-scroller"]');
      var hasTabChild = Boolean(scroller && scroller.children && scroller.children.length > 0);
      var hasNewTabBtn = Boolean(strip.querySelector('[data-testid="side-panel-new-tab-button"]'));
      var hasExtra = Boolean(strip.querySelector('[data-testid="side-panel-custom-extra-header"], [data-testid="side-panel-custom-trailing-tabs"]'));
      var isEmpty = activeTab === 'newTab__empty' && !hasTabChild && !hasNewTabBtn && !hasExtra;
      gemToggleClass(strip, SIDEBAR_CLASSES.STRIP_EMPTY, isEmpty);
    }
  } catch (_) {}
}

function applySettingsDrawerRevealState(doc, shell, drawerEl) {
  if (!doc || !drawerEl) return;
  try {
    var isPushingSettings = Boolean(
      (doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING)) ||
      (shell && shell.classList && shell.classList.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING))
    );
    if (isPushingSettings) {
      drawerEl.removeAttribute('data-agy-drawer-reveal');
      drawerEl.setAttribute('data-agy-drawer-settled', '1');
    } else if (drawerEl.getAttribute('data-agy-drawer-settled') !== '1' &&
               drawerEl.getAttribute('data-agy-drawer-reveal') !== '1') {
      drawerEl.setAttribute('data-agy-drawer-reveal', '1');
      var revealSettled = false;
      var revealTimer = 0;
      var finishReveal = function (ev) {
        if (ev && ev.target && ev.target !== drawerEl) return;
        if (revealSettled) return;
        revealSettled = true;
        if (revealTimer) {
          clearTimeout(revealTimer);
          revealTimer = 0;
        }
        try { drawerEl.removeEventListener('animationend', finishReveal); } catch (_) {}
        try { drawerEl.removeEventListener('animationcancel', finishReveal); } catch (_) {}
        try {
          if (drawerEl.getAttribute('data-agy-drawer-reveal') === '1') {
            drawerEl.removeAttribute('data-agy-drawer-reveal');
            drawerEl.setAttribute('data-agy-drawer-settled', '1');
          }
        } catch (_) {}
      };
      try {
        drawerEl.addEventListener('animationend', finishReveal);
        drawerEl.addEventListener('animationcancel', finishReveal);
      } catch (_) {}
      revealTimer = setTimeout(finishReveal, gemMotionTimeoutMs(360, 120));
    }
  } catch (_) {}
}

function flushPendingSettingsCloseGhost(doc) {
  if (!_gemPendingSettingsGhost) return false;
  var pending = _gemPendingSettingsGhost;
  if (pending.drawer && pending.drawer.isConnected !== false) return false;
  if (pending.ttlTimer) {
    try { clearTimeout(pending.ttlTimer); } catch (_) {}
    pending.ttlTimer = 0;
  }
  _gemPendingSettingsGhost = null;
  if (pending.ghost && pending.shell && pending.shell.isConnected !== false) {
    mountSettingsCloseGhost(doc, pending.shell, pending.modal, pending.ghost);
    return true;
  }
  return false;
}

function findActiveSettingsScrollTop(scroller) {
  if (!scroller) return 0;
  var maxTop = 0;
  try {
    var direct = scroller.scrollTop || 0;
    if (direct > maxTop) maxTop = direct;
    var inner = scroller.querySelectorAll ? scroller.querySelectorAll('.overflow-y-auto, .overflow-auto') : [];
    for (var i = 0; i < inner.length; i++) {
      var el = inner[i];
      if (!el || el === scroller) continue;
      if (el.offsetParent === null) continue;
      var top = el.scrollTop || 0;
      if (top > maxTop) maxTop = top;
    }
  } catch (_) {}
  return maxTop;
}

function syncSettingsHeaderCollapseState(doc, headerEl, scroller, skipDomTagging) {
  if (!doc || !headerEl || !scroller) return;
  try {
    if (!skipDomTagging && scroller.querySelectorAll) {
      var h2s = scroller.querySelectorAll('h2');
      var prevActive = scroller.querySelectorAll('.agy-gem-settings-large-title, .agy-gem-settings-large-desc, .agy-gem-settings-large-hdr');
      for (var p = 0; p < prevActive.length; p++) {
        prevActive[p].classList.remove('agy-gem-settings-large-title');
        prevActive[p].classList.remove('agy-gem-settings-large-desc');
        prevActive[p].classList.remove('agy-gem-settings-large-hdr');
      }
      for (var i = 0; i < h2s.length; i++) {
        var h2 = h2s[i];
        if (!h2 || h2.offsetParent === null) continue;
        if (h2.closest && h2.closest('.agy-card, [data-agy-remote-embedded], [data-agy-ai-models-card], [data-agy-google-accounts-card], [data-agy-catalogue-card], .agy-remote-modal')) {
          continue;
        }
        h2.classList.add('agy-gem-settings-large-title');
        var wrap = h2.parentElement;
        if (wrap) {
          var hdrBox = wrap.closest ? wrap.closest('.mb-2') : null;
          if (hdrBox && !hdrBox.querySelector('button')) {
            hdrBox.classList.add('agy-gem-settings-large-hdr');
          }
          var desc = wrap.querySelector(':scope > div.text-muted-foreground, :scope > div.mt-1');
          if (desc && !desc.querySelector('button')) {
            desc.classList.add('agy-gem-settings-large-desc');
          }
        }
        break;
      }
    }
    var crumbs = headerEl.querySelector ? headerEl.querySelector('[data-testid="settings-fullscreen-breadcrumbs"]') : null;
    if (!skipDomTagging && crumbs && crumbs.children) {
      var crumbKids = crumbs.children;
      for (var ck = 0; ck < crumbKids.length; ck++) {
        if (crumbKids[ck] && crumbKids[ck].classList) {
          crumbKids[ck].classList.remove('agy-gem-settings-crumb-tail');
          crumbKids[ck].classList.remove('agy-gem-settings-crumb-sep');
        }
      }
      var labelEls = [];
      for (var cl = 0; cl < crumbKids.length; cl++) {
        var child = crumbKids[cl];
        if (!child || !child.classList) continue;
        var tag = (child.tagName || '').toUpperCase();
        if (tag === 'SPAN' && !child.classList.contains('google-symbols')) {
          labelEls.push(child);
        }
      }
      if (labelEls.length >= 2) {
        var tail = labelEls[labelEls.length - 1];
        tail.classList.add('agy-gem-settings-crumb-tail');
        if (tail.previousElementSibling && tail.previousElementSibling.classList) {
          tail.previousElementSibling.classList.add('agy-gem-settings-crumb-sep');
        }
      }
    }
    var hasVisibleLargeTitle = Boolean(scroller.querySelector && scroller.querySelector('.agy-gem-settings-large-title'));
    if (crumbs && crumbs.querySelector && crumbs.querySelector('.agy-gem-settings-crumb-tail') && hasVisibleLargeTitle) {
      headerEl.setAttribute('data-agy-hdr-collapse', '1');
    } else {
      headerEl.removeAttribute('data-agy-hdr-collapse');
    }
    if (findActiveSettingsScrollTop(scroller) >= 32) {
      headerEl.setAttribute('data-agy-hdr-scrolled', '1');
    } else {
      headerEl.removeAttribute('data-agy-hdr-scrolled');
    }
  } catch (_) {}
}

function tagSettingsShellParts(parts) {
  if (!parts || !parts.shell) return;
  gemToggleClass(parts.shell, SIDEBAR_CLASSES.SETTINGS_SHELL, true);
  if (parts.pane) gemToggleClass(parts.pane, SIDEBAR_CLASSES.SETTINGS_PANE, true);
  if (parts.header) gemToggleClass(parts.header, SIDEBAR_CLASSES.SETTINGS_HEADER, true);
  if (parts.menuBtn) gemToggleClass(parts.menuBtn, SIDEBAR_CLASSES.SETTINGS_MENU_BTN, true);
  if (parts.modalCloseBtn) gemToggleClass(parts.modalCloseBtn, SIDEBAR_CLASSES.SETTINGS_MODAL_CLOSE, true);
  if (parts.backdrop) gemToggleClass(parts.backdrop, SIDEBAR_CLASSES.SETTINGS_BACKDROP, true);
}

function tagSettingsSearchWrapper(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  try {
    var sidebars = doc.querySelectorAll('[data-testid="settings-sidebar"]');
    if (!sidebars || !sidebars.length) return;
    for (var i = 0; i < sidebars.length; i++) {
      var sb = sidebars[i];
      if (!sb || gemSafeClosest(sb, '.' + SIDEBAR_CLASSES.SETTINGS_GHOST)) continue;
      var searchInput = sb.querySelector ? sb.querySelector('[data-testid="settings-search-input"]') : null;
      if (!searchInput) continue;
      var stickyEl = gemSafeClosest(searchInput, '.sticky');
      if (!stickyEl) continue;
      gemToggleClass(stickyEl, 'agy-gem-settings-search-sticky', true);
      var wrapEl = stickyEl.parentElement;
      if (wrapEl && wrapEl !== sb) {
        var insideSidebar = typeof sb.contains === 'function' ? sb.contains(wrapEl) : true;
        if (insideSidebar) {
          gemToggleClass(wrapEl, 'agy-gem-settings-search-wrap', true);
        }
      }
    }
  } catch (_) {}
}

function isSettingsDrawerMotionActive(doc, shell) {
  try {
    var bCls = doc && doc.body && doc.body.classList;
    if (bCls && (
      bCls.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING) ||
      bCls.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING) ||
      bCls.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING)
    )) {
      return true;
    }
    var sCls = shell && shell.classList;
    if (sCls && (
      sCls.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_ANIMATING) ||
      sCls.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING) ||
      sCls.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_CLOSING)
    )) {
      return true;
    }
  } catch (_) {}
  return false;
}

function syncSettingsLayoutState(docArg, opts) {
  var doc = docArg || (typeof document !== 'undefined' ? document : null);
  if (!doc || !doc.body) return false;

  var classes = getGeminiClassesSafe();
  var settingsScroller = null;
  var settingsModalEl = null;
  try {
    settingsScroller = doc.querySelector('[data-testid="settings-main-scroller"]');
    settingsModalEl = doc.querySelector('.settings-modal-container');
  } catch (_) {}
  var settingsOpen = Boolean(settingsScroller);
  gemToggleClass(doc.body, classes.SETTINGS_OPEN, settingsOpen);
  gemToggleClass(doc.body, 'agy-gem-settings-modal-open', Boolean(settingsOpen && settingsModalEl));

  var settingsParts = (opts && opts.parts && opts.parts.shell && opts.parts.shell.isConnected !== false)
    ? opts.parts
    : (settingsOpen ? findSettingsLayoutParts(doc) : null);
  var standaloneDrawer = null;
  if (!settingsParts || !settingsParts.drawer) {
    try {
      standaloneDrawer = doc.querySelector('[data-testid="settings-menu-drawer"]:not(.' + SIDEBAR_CLASSES.SETTINGS_GHOST + ')');
      if (standaloneDrawer === _gemSettingsGhostEl) {
        standaloneDrawer = null;
      }
      if (!standaloneDrawer) {
        var sidebars = doc.querySelectorAll('[data-testid="settings-sidebar"]');
        for (var si = 0; si < sidebars.length; si++) {
          var sb = sidebars[si];
          if (!sb || gemSafeClosest(sb, '.' + SIDEBAR_CLASSES.SETTINGS_GHOST)) continue;
          if (sb.parentElement && sb.parentElement.classList &&
              sb.parentElement.classList.contains('surface-opaque') &&
              !sb.parentElement.classList.contains(SIDEBAR_CLASSES.SETTINGS_GHOST)) {
            standaloneDrawer = sb.parentElement;
            break;
          }
        }
      }
    } catch (_) {}
  }

  var settingsDrawerOpen = Boolean((settingsParts && settingsParts.isOpen) || standaloneDrawer);
  var drawerStateChanged = settingsDrawerOpen !== _gemLastSettingsDrawerOpen;

  if (!settingsDrawerOpen) {
    flushPendingSettingsCloseGhost(doc);
  }

  if (settingsParts && settingsParts.shell) {
    tagSettingsShellParts(settingsParts);
    if (settingsParts.drawer) {
      gemToggleClass(settingsParts.drawer, SIDEBAR_CLASSES.SETTINGS_DRAWER, true);
      applySettingsDrawerRevealState(doc, settingsParts.shell, settingsParts.drawer);
    }

    if (drawerStateChanged && !gemPrefersReducedMotion() &&
        !(settingsParts.shell.classList && settingsParts.shell.classList.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING)) &&
        !(doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.SETTINGS_DRAWER_PUSHING))) {
      armSettingsDrawerAnimating(doc, settingsParts.shell, settingsParts.pane, gemMotionTimeoutMs(settingsDrawerOpen ? 260 : 230, settingsDrawerOpen ? 115 : 105), true);
    }

    if (settingsDrawerOpen) {
      _gemPendingSettingsGhost = null;
      clearSettingsCloseGhost(doc);
    }
    gemToggleClass(settingsParts.shell, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, settingsDrawerOpen);
    if (settingsParts.modalContainer) {
      gemToggleClass(settingsParts.modalContainer, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, settingsDrawerOpen);
    }
    gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, settingsDrawerOpen);
  } else {
    if (standaloneDrawer) {
      gemToggleClass(standaloneDrawer, SIDEBAR_CLASSES.SETTINGS_DRAWER, true);
      applySettingsDrawerRevealState(doc, standaloneDrawer.parentElement, standaloneDrawer);
      _gemPendingSettingsGhost = null;
      clearSettingsCloseGhost(doc);
    } else if (!settingsOpen) {
      _gemPendingSettingsGhost = null;
      clearSettingsCloseGhost(doc);
    }
    gemToggleClass(doc.body, SIDEBAR_CLASSES.SETTINGS_DRAWER_OPEN, settingsDrawerOpen);
  }
  _gemLastSettingsDrawerOpen = settingsDrawerOpen;

  var skipHeavyInjectors = Boolean(
    (opts && opts.fastTransition) ||
    isSettingsDrawerMotionActive(doc, settingsParts && settingsParts.shell)
  );

  tagSettingsSearchWrapper(doc);

  if (settingsScroller) {
    gemToggleClass(settingsScroller, classes.SETTINGS_OPEN, true);
    if (!skipHeavyInjectors) {
      try {
        var cards = settingsScroller.querySelectorAll(
          '.agy-card, [data-agy-ai-models-card], [data-agy-google-accounts-card], [data-agy-catalogue-card], [data-agy-remote-card]'
        );
        for (var c = 0; c < cards.length; c++) {
          gemToggleClass(cards[c], classes.SETTINGS_CARD, true);
        }
      } catch (_) {}
    }
  }

  if (settingsParts && settingsParts.header && settingsScroller) {
    syncSettingsHeaderCollapseState(doc, settingsParts.header, settingsScroller, skipHeavyInjectors);
  }

  // Zero-delay synchronous Settings card injection on initial Settings open,
  // deferred cleanly during active push-drawer slide transitions so frame 1 stays 60/120fps.
  if (!skipHeavyInjectors && (settingsOpen || settingsDrawerOpen)) {
    try {
      if (typeof window !== 'undefined' && typeof window.__agInjectSettingsNavNow === 'function') {
        window.__agInjectSettingsNavNow();
      }
    } catch (_) {}
  }

  return settingsDrawerOpen;
}

var MODEL_TRIGGER_ICON_SVGS = {
  hybrid: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M10.5 3.5L12.2 8.3L17 10L12.2 11.7L10.5 16.5L8.8 11.7L4 10L8.8 8.3L10.5 3.5Z"/><path d="M17.5 12.8L18.6 15.9L21.7 17L18.6 18.1L17.5 21.2L16.4 18.1L13.3 17L16.4 15.9L17.5 12.8Z" opacity="0.85"/><circle cx="6.5" cy="18" r="1.8"/></svg>',
  orchestrator: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3L3 7.5L12 12L21 7.5L12 3Z"/><path d="M3 12.5L12 17L21 12.5"/><path d="M3 17L12 21.5L21 17"/></svg>',
  gemini: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 2.5C12.6 7.4 16.6 11.4 21.5 12C16.6 12.6 12.6 16.6 12 21.5C11.4 16.6 7.4 12.6 2.5 12C7.4 11.4 11.4 7.4 12 2.5Z"/></svg>',
  claude: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M12 3V21M3 12H21M5.6 5.6L18.4 18.4M18.4 5.6L5.6 18.4"/><circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none"/></svg>',
  openai: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3.5L19.4 7.75V16.25L12 20.5L4.6 16.25V7.75L12 3.5Z"/><circle cx="12" cy="12" r="3"/><path d="M12 3.5V9M19.4 7.75L14.6 10.5M19.4 16.25L14.6 13.5M12 20.5V15M4.6 16.25L9.4 13.5M4.6 7.75L9.4 10.5"/></svg>',
  deepseek: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 13C5.5 7.5 10 7 12.5 11.5C15 16 19 15.5 21 11"/><path d="M4 17C7.5 19.5 15.5 19.5 20 16.5"/><circle cx="8.5" cy="12.2" r="1.2" fill="currentColor" stroke="none"/></svg>',
  groq: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M13.5 2.5L5 13.2H11.2L9.6 21.5L19 10.5H12.7L13.5 2.5Z"/></svg>',
  xai: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M5 5L19 19M13 7L18 12M11 12L6 17"/><path d="M19 5L13 11M11 13L5 19"/></svg>',
  openrouter: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7H9L14 17H20"/><path d="M17.5 14.5L20 17L17.5 19.5"/><path d="M4 17H9L14 7H20"/><path d="M17.5 4.5L20 7L17.5 9.5"/></svg>',
  mistral: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><rect x="3.5" y="6" width="4" height="11" rx="1"/><rect x="7.5" y="9" width="4" height="8" rx="1"/><rect x="12.5" y="9" width="4" height="8" rx="1"/><rect x="16.5" y="6" width="4" height="11" rx="1"/><rect x="7.5" y="16" width="9" height="3.5" rx="1"/></svg>',
  opencode: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8.5 7L3.5 12L8.5 17"/><path d="M15.5 7L20.5 12L15.5 17"/><path d="M13.5 5.5L10.5 18.5"/></svg>',
  qwen: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3L19.8 7.5V16.5L12 21L4.2 16.5V7.5L12 3Z"/><path d="M14.5 15.5L19 20"/><circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none"/></svg>',
  llama: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7.5 12C7.5 9.2 9.8 7 12.5 7C15.2 7 17 9.2 17 12C17 14.8 15.2 17 12.5 17C9.8 17 7.5 14.8 7.5 12Z"/><path d="M12 12C12 9.5 14 7 16.5 7C19 7 20.5 9 20.5 11.2C20.5 13.8 18.8 16 16.5 16"/><path d="M7.5 12C5.2 12 3.5 13.8 3.5 15.5C3.5 17.2 5 18.5 6.8 18.5"/></svg>',
  glm: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 3L17.5 8.5L12 14L6.5 8.5L12 3Z"/><path d="M12 10.5L17.5 16L12 21.5L6.5 16L12 10.5Z" opacity="0.7"/></svg>',
  kimi: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M15.5 3.5C10.5 4.2 6.8 8.2 6.8 13C6.8 17.8 10.4 21 15 21C17.8 21 20.2 19.6 21.2 17.6C19.8 18.3 18.1 18.6 16.4 18.3C12.7 17.7 10 14.4 10 10.5C10 7.6 12 5.1 15.5 3.5Z"/></svg>',
  perplexity: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 4V20M6 8L12 12L18 8M6 16L12 12L18 16"/><path d="M4 6L6 8V16L4 18V6ZM20 6L18 8V16L20 18V6Z"/></svg>',
  cohere: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><rect x="4" y="6" width="11" height="4.5" rx="2.25"/><rect x="9" y="13.5" width="11" height="4.5" rx="2.25"/><circle cx="18" cy="8.25" r="1.4" fill="currentColor" stroke="none"/><circle cx="6" cy="15.75" r="1.4" fill="currentColor" stroke="none"/></svg>',
  nvidia: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 12C4.5 8.5 8 7 12 7C16 7 19.5 8.5 21.5 12C19.5 15.5 16 17 12 17C8 17 4.5 15.5 2.5 12Z"/><circle cx="12" cy="12" r="2.8"/></svg>',
  minimax: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M4 12H7M9 8V16M12 5V19M15 9V15M17 12H20"/></svg>',
  muse: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 2.8c1.1 3.4 5.1 5.4 5.1 9.5a5.1 5.1 0 0 1-10.2 0c0-2.8 1.6-4.8 3-6.4-.3 1.5 0 2.7.9 3.9C10.6 7.2 11.1 4.8 12 2.8Z"/></svg>',
  tencent: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="M12 2.8c2.9 0 4.7 2.1 4.7 5 0 .9-.2 1.8-.6 2.5 1.9 1.7 3.2 4.2 3.2 6.9 0 2.3-3.2 4.2-7.3 4.2s-7.3-1.9-7.3-4.2c0-2.7 1.3-5.2 3.2-6.9-.4-.7-.6-1.6-.6-2.5 0-2.9 1.8-5 4.7-5ZM12 13.1c-1.4 0-2.4 1.4-2.4 3.1s1 3.1 2.4 3.1 2.4-1.4 2.4-3.1-1-3.1-2.4-3.1ZM10.7 8.4l1.3 1.7 1.3-1.7h-2.6Z"/></svg>',
  mimo: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 16.5V8L7.5 13.5 12 8l4.5 5.5L21 8v8.5"/><circle cx="12" cy="18.6" r="1.3" fill="currentColor" stroke="none"/></svg>',
  commandcode: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4.5" width="18" height="15" rx="2.5"/><path d="M7 9.5l3.5 2.5L7 14.5M12.5 15h4.5"/></svg>',
  bigpickle: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="M12 2.8c2.4 0 3.7 1.9 3.7 4.4v9.6c0 2.5-1.3 4.4-3.7 4.4s-3.7-1.9-3.7-4.4V7.2c0-2.5 1.3-4.4 3.7-4.4ZM12 7a1 1 0 1 0 0 2 1 1 0 0 0 0-2ZM12 11a1 1 0 1 0 0 2 1 1 0 0 0 0-2ZM12 15a1 1 0 1 0 0 2 1 1 0 0 0 0-2Z"/></svg>',
  flint: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3l4.2 6.2L12 21l-4.2-11.8L12 3Z"/><path d="M7.8 9.2h8.4M12 3v6.2M12 9.2V21"/></svg>',
  iceman: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3v18M4.2 7.5l15.6 9M19.8 7.5l-15.6 9"/><circle cx="12" cy="12" r="2.4" fill="currentColor" stroke="none"/></svg>',
  amazon: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 14.8c4.2 3.2 9.8 3.2 14 0"/><path d="M17.2 13.7l2.3 1-1 2.2"/><path d="M12 3.5l1.3 3.2 3.2 1.3-3.2 1.3L12 12.5l-1.3-3.2-3.2-1.3 3.2-1.3L12 3.5Z" fill="currentColor" stroke="none"/></svg>',
  microsoft: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><rect x="3.5" y="3.5" width="7.5" height="7.5" rx="1"/><rect x="13" y="3.5" width="7.5" height="7.5" rx="1"/><rect x="3.5" y="13" width="7.5" height="7.5" rx="1"/><rect x="13" y="13" width="7.5" height="7.5" rx="1"/></svg>',
  bytedance: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><rect x="3.5" y="4.5" width="3.2" height="15" rx="1"/><rect x="8.3" y="10.5" width="3.2" height="9" rx="1"/><rect x="13.1" y="7" width="3.2" height="12.5" rx="1" opacity="0.72"/><rect x="17.9" y="3.5" width="3.2" height="16" rx="1"/></svg>',
  baidu: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><ellipse cx="6.2" cy="9.2" rx="1.9" ry="2.5"/><ellipse cx="10.2" cy="5.8" rx="1.8" ry="2.4"/><ellipse cx="14.2" cy="5.8" rx="1.8" ry="2.4"/><ellipse cx="18" cy="9.4" rx="1.9" ry="2.5"/><path d="M12 10.6c-3.1 0-5.4 2.4-5.4 5.2 0 2 1.5 3.6 3.5 3.6.7 0 1.4-.2 1.9-.5.5.3 1.2.5 1.9.5 2 0 3.5-1.6 3.5-3.6 0-2.8-2.3-5.2-5.4-5.2Z"/></svg>',
  zeroone: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><ellipse cx="8.2" cy="12" rx="3.7" ry="5.5"/><path d="M16 6.5v11M13.8 8.6L16 6.5"/></svg>',
  stepfun: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 18h4.5v-4.5H13V9h4.5V4.5H20"/></svg>',
  baichuan: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" aria-hidden="true"><path d="M5.5 6.5v11M10 4.5v15M14.5 7.5v10M19 5.5v13"/></svg>',
  internlm: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="8"/><path d="M12 4v16M4.8 9.2h14.4M4.8 14.8h14.4"/></svg>',
  ibm: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><rect x="3.5" y="5.5" width="17" height="2" rx="0.8"/><rect x="5" y="9" width="14" height="2" rx="0.8"/><rect x="6.5" y="12.5" width="11" height="2" rx="0.8"/><rect x="3.5" y="16" width="17" height="2" rx="0.8"/></svg>',
  ai21: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.5 17.5L9 6.5l4.5 11M6.2 14h5.6"/><path d="M16.5 7.5h3v4l-3 2v4h3.2"/></svg>',
  nous: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3v18"/><path d="M5 7.5c2.2 0 3.8 1.4 7 3.2 3.2-1.8 4.8-3.2 7-3.2"/><path d="M6.5 12c1.8 0 3.3 1 5.5 2.4 2.2-1.4 3.7-2.4 5.5-2.4"/><circle cx="12" cy="5.2" r="2" fill="currentColor" stroke="none"/></svg>',
  allenai: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="7.5"/><circle cx="12" cy="12" r="3" fill="currentColor" stroke="none"/><path d="M12 2.5v2.2M12 19.3v2.2"/></svg>',
  reka: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6.5 19V5h6.5a4 4 0 0 1 0 8H6.5"/><path d="M12 13l5.5 6"/></svg>',
  falcon: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M21 5.2c-4.5.4-8.2 2.3-11.1 5.6L3 13.5l5.4 1.3-1.9 4.5 4.9-3c3.5-1.1 6.7-4.4 9.6-11.1Z"/></svg>',
  upstage: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4.2" fill="currentColor" stroke="none"/><path d="M12 2.8v2.7M12 18.5v2.7M2.8 12h2.7M18.5 12h2.7M5.5 5.5l2 2M16.5 16.5l2 2M18.5 5.5l-2 2M7.5 16.5l-2 2"/></svg>',
  snowflake: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 2.8v18.4M4 7.4l16 9.2M20 7.4l-16 9.2"/><path d="M9.6 4.8L12 7.2l2.4-2.4M9.6 19.2L12 16.8l2.4 2.4"/></svg>',
  databricks: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3.2L20 7.6 12 12 4 7.6 12 3.2Z"/><path d="M4 12l8 4.4L20 12"/><path d="M4 16.4l8 4.4 8-4.4"/></svg>',
  liquid: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 3c3.5 4.3 6.2 7.9 6.2 11.4a6.2 6.2 0 1 1-12.4 0C5.8 10.9 8.5 7.3 12 3Z"/></svg>',
  inflection: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 7.5h14"/><path d="M9 7.5v10.5M15 7.5v7.5c0 1.8.9 2.8 2.2 2.8"/></svg>',
  apple: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M15.4 12.7c0-2.1 1.7-3.1 1.8-3.2-1-1.5-2.6-1.7-3.1-1.7-1.3-.1-2.6.8-3.2.8-.7 0-1.7-.8-2.8-.8-1.4 0-2.8.8-3.5 2.1-1.5 2.6-.4 6.5 1.1 8.6.7 1 1.6 2.2 2.7 2.1 1.1 0 1.5-.7 2.8-.7 1.3 0 1.6.7 2.8.7 1.2 0 1.9-1 2.6-2.1.8-1.2 1.2-2.4 1.2-2.4-.1 0-2.4-.9-2.4-3.3ZM13.5 6.4c.6-.7 1-1.7.9-2.7-.9 0-1.9.6-2.5 1.3-.5.6-1 1.6-.9 2.6 1 .1 1.9-.5 2.5-1.2Z"/></svg>',
  sarvam: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="8"/><path d="M12 6.5c2 2.2 2 8.8 0 11M6.5 12h11"/></svg>',
  sakana: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 12c2.5-4 6.5-5.5 10.5-3.5 2.2 1.1 4 3 6.5 3.5-2.5.5-4.3 2.4-6.5 3.5-4 2-8 .5-10.5-3.5Z"/><circle cx="7.5" cy="11.5" r="1" fill="currentColor" stroke="none"/></svg>',
  dolphin: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 16.5c1.5-5.5 5.2-9 10.5-9.5 2.2-.2 4.3.5 5.5 2-2.2.2-3.7 1.2-4.5 2.8-1.8 3.6-5.2 4.8-9 4.7"/><path d="M11 7.6L12.5 4.2l2.2 3.1"/></svg>',
  longcat: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5.5 18.5V7l3.5 3h6l3.5-3v11.5a2 2 0 0 1-2 2h-9a2 2 0 0 1-2-2Z"/><circle cx="9.5" cy="14" r="1" fill="currentColor" stroke="none"/><circle cx="14.5" cy="14" r="1" fill="currentColor" stroke="none"/></svg>',
  kwai: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3.5" y="6.5" width="12.5" height="11" rx="2.5"/><path d="M16 10l4.5-2.5v9L16 14"/></svg>',
  sensenova: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M17.5 6.8C16.2 5.2 13.7 4.7 11.4 5c-2.6.3-4.6 1.8-4.4 3.8.2 2.2 3.3 2.5 5.8 3 2.7.5 4.7 1.3 4.5 3.6-.2 2.1-2.4 3.5-5.3 3.6-2.5.1-4.8-.6-6-2"/></svg>',
  arcee: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.5 18.5L12 4.5l7.5 14"/><path d="M8.5 13.5c2.2 2 4.8 2 7 0"/></svg>',
  inception: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="8"/><circle cx="12" cy="12" r="3.5"/><circle cx="12" cy="12" r="1" fill="currentColor" stroke="none"/></svg>',
  writer: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 20l4.5-1 10-10a2.1 2.1 0 0 0-3-3l-10 10L4 20Z"/><path d="M13.5 7.5l3 3"/></svg>',
  spark: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 2.5l1.9 6.2L20 10.6l-6.1 1.9L12 18.7l-1.9-6.2L4 10.6l6.1-1.9L12 2.5Z"/><circle cx="18.2" cy="18" r="1.6"/></svg>',
  cogito: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M17.5 7.2a7 7 0 1 0 0 9.6"/><circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none"/></svg>',
  prime: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7.5 19.5V5h6.5a4 4 0 0 1 0 8H7.5"/><circle cx="17.5" cy="6.5" r="1.4" fill="currentColor" stroke="none"/></svg>',
  cerebras: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4" y="4" width="16" height="16" rx="2.5"/><path d="M4 9.3h16M4 14.7h16M9.3 4v16M14.7 4v16"/></svg>',
  together: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="9.2" cy="12" r="4.8"/><circle cx="14.8" cy="12" r="4.8"/></svg>',
  fireworks: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M12 3v4M12 17v4M3 12h4M17 12h4M5.6 5.6l2.8 2.8M15.6 15.6l2.8 2.8M18.4 5.6l-2.8 2.8M8.4 15.6l-2.8 2.8"/><circle cx="12" cy="12" r="1.5" fill="currentColor" stroke="none"/></svg>',
  sambanova: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 15.5l4-7 4 7 4-7 4 7"/></svg>',
  deepinfra: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4" y="4.5" width="16" height="4.5" rx="1.2"/><rect x="4" y="10.2" width="16" height="4.5" rx="1.2"/><rect x="4" y="15.9" width="16" height="3.6" rx="1.2"/></svg>',
  siliconflow: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 9c3-3 5.5 3 8.5 0s5.5-3 7.5 0"/><path d="M4 15c3-3 5.5 3 8.5 0s5.5-3 7.5 0"/></svg>',
  cloudflare: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6.8 17.5h10.8a3.2 3.2 0 0 0 .4-6.4 4.8 4.8 0 0 0-9.2-1.4A3.8 3.8 0 0 0 6.8 17.5Z"/></svg>',
  litellm: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="6.5" cy="12" r="2.2"/><circle cx="17.5" cy="6.5" r="2.2"/><circle cx="17.5" cy="17.5" r="2.2"/><path d="M8.5 11L15.5 7.5M8.5 13l7 3.5"/></svg>',
  vllm: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 6.5L12 18.5 19 6.5"/><path d="M9.5 6.5L12 11l2.5-4.5"/></svg>',
  lmstudio: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><path d="M7.5 15V9.5M11.5 15V9.5M11.5 9.5l2.5 3.5 2.5-3.5V15"/></svg>',
  huggingface: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="8.2"/><circle cx="9.2" cy="10.2" r="1" fill="currentColor" stroke="none"/><circle cx="14.8" cy="10.2" r="1" fill="currentColor" stroke="none"/><path d="M8.6 13.8c.9 1.6 2.1 2.2 3.4 2.2s2.5-.6 3.4-2.2"/></svg>',
  ollama: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7.8 9.2V4.8l2.5 2.4h3.4l2.5-2.4v4.4a5.2 5.2 0 0 1 1 3.1v4.2a3.5 3.5 0 0 1-3.5 3.5h-3.4a3.5 3.5 0 0 1-3.5-3.5v-4.2a5.2 5.2 0 0 1 1-3.1Z"/><circle cx="10.2" cy="12.5" r="0.9" fill="currentColor" stroke="none"/><circle cx="13.8" cy="12.5" r="0.9" fill="currentColor" stroke="none"/></svg>',
  strata: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3L3 8l9 5 9-5-9-5Z"/><path d="M3 13l9 5 9-5"/><path d="M3 17.5l9 4.5 9-4.5"/></svg>',
  novita: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6.5 18.5v-13l11 13v-13"/></svg>',
  nebius: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5.5 15.5A6.5 6.5 0 1 1 18.5 15.5"/><path d="M8.5 17h7M12 7.5v5.5"/></svg>',
  chutes: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.5 11.5a7.5 7.5 0 0 1 15 0Z"/><path d="M6.5 11.5L12 19l5.5-7.5M12 11.5V19"/></svg>',
  hyperbolic: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 4.5c1.5 6 4.5 7.5 7 7.5s5.5 1.5 7 7.5"/><path d="M19 4.5c-1.5 6-4.5 7.5-7 7.5s-5.5 1.5-7 7.5"/></svg>',
  local: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="6" y="6" width="12" height="12" rx="2"/><path d="M9 2.5V6M15 2.5V6M9 18V21.5M15 18V21.5M2.5 9H6M2.5 15H6M18 9H21.5M18 15H21.5"/><rect x="9.5" y="9.5" width="5" height="5" rx="1" fill="currentColor" stroke="none"/></svg>',
  api_key: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8.2" cy="11.8" r="3.2"/><path d="M11.4 11.8H20.2M17 11.8V14.6M14 11.8V14"/></svg>',
  default: '<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 3.5L13.8 9.2L19.5 11L13.8 12.8L12 18.5L10.2 12.8L4.5 11L10.2 9.2L12 3.5Z"/></svg>'
};

function classifyModelTriggerIcon(rawLabel, btn) {
  var s = String(rawLabel || '').toLowerCase();
  if (!s) return 'default';
  if (s.indexOf('hybrid') !== -1 || s.indexOf('\u2192') !== -1 || s.indexOf('->') !== -1) return 'hybrid';
  if (s.indexOf('orchestrator') !== -1) return 'orchestrator';
  // Specific model families first (so e.g. "DeepSeek R1 Distill Llama" -> deepseek,
  // "Qwen3 4B (Local)" -> qwen, "Gemma 3 4B (Ollama)" -> gemini, "Claude 4 (Bedrock)" -> claude).
  var noLlamaCpp = s.replace(/llama\.cpp/g, ' ').replace(/ollama/g, ' ');
  if (s.indexOf('deepseek') !== -1) return 'deepseek';
  if (s.indexOf('muse') !== -1) return 'muse';
  if (s.indexOf('tencent') !== -1 || s.indexOf('hunyuan') !== -1 || /(?:^|[^a-z0-9])hy[\s-]*[0-9]/.test(s)) return 'tencent';
  if (s.indexOf('mimo') !== -1 || s.indexOf('xiaomi') !== -1) return 'mimo';
  if (s.indexOf('big-pickle') !== -1 || s.indexOf('big pickle') !== -1) return 'bigpickle';
  if (s.indexOf('flint') !== -1) return 'flint';
  if (s.indexOf('iceman') !== -1 || s.indexOf('ice man') !== -1) return 'iceman';
  if (s.indexOf('commandcode') !== -1 || s.indexOf('command-code') !== -1 || s.indexOf('command code') !== -1) return 'commandcode';
  if (s.indexOf('claude') !== -1 || s.indexOf('anthropic') !== -1 || s.indexOf('sonnet') !== -1 || s.indexOf('opus') !== -1 || s.indexOf('haiku') !== -1) return 'claude';
  if (s.indexOf('gpt') !== -1 || s.indexOf('chatgpt') !== -1 || s.indexOf('codex') !== -1 || s.indexOf('dall-e') !== -1 || s.indexOf('whisper') !== -1 || /(?:^|[^a-z0-9])o[1345](?:[^a-z0-9]|$)/.test(s)) return 'openai';
  if (s.indexOf('gemini') !== -1 || s.indexOf('gemma') !== -1 || s.indexOf('helium') !== -1 || s.indexOf('neon') !== -1 || s.indexOf('carbon') !== -1 || s.indexOf('hydrogen') !== -1 || s.indexOf('learnlm') !== -1 || s.indexOf('imagen') !== -1 || /(?:^|[^a-z0-9])(?:palm|veo)(?:[-_\s0-9]|$)/.test(s)) return 'gemini';
  if (s.indexOf('grok') !== -1 || s.indexOf('xai') !== -1 || s.indexOf('x-ai') !== -1 || s.indexOf('x.ai') !== -1) return 'xai';
  if (s.indexOf('mistral') !== -1 || s.indexOf('mixtral') !== -1 || s.indexOf('codestral') !== -1 || s.indexOf('pixtral') !== -1 || s.indexOf('devstral') !== -1 || s.indexOf('magistral') !== -1 || s.indexOf('ministral') !== -1 || s.indexOf('voxtral') !== -1) return 'mistral';
  if (s.indexOf('qwen') !== -1 || s.indexOf('qwq') !== -1 || s.indexOf('tongyi') !== -1 || s.indexOf('dashscope') !== -1 || s.indexOf('alibaba') !== -1) return 'qwen';
  if (noLlamaCpp.indexOf('llama') !== -1 || s.indexOf('maverick') !== -1 || s.indexOf('codellama') !== -1 || /(?:^|[^a-z0-9])meta(?:[^a-z0-9]|$)/.test(s)) return 'llama';
  if (s.indexOf('glm') !== -1 || s.indexOf('zhipu') !== -1 || s.indexOf('chatglm') !== -1 || s.indexOf('autoglm') !== -1 || s.indexOf('cogview') !== -1 || s.indexOf('cogvideo') !== -1 || /(?:^|[^a-z0-9])z[-.]ai(?:[^a-z0-9]|$)/.test(s)) return 'glm';
  if (s.indexOf('kimi') !== -1 || s.indexOf('moonshot') !== -1) return 'kimi';
  if (s.indexOf('perplexity') !== -1 || s.indexOf('sonar') !== -1) return 'perplexity';
  if (s.indexOf('cohere') !== -1 || s.indexOf('command') !== -1 || /(?:^|[^a-z0-9])aya[-_\s]?(?:expanse|vision|23|8b|32b|[0-9])/.test(s)) return 'cohere';
  if (s.indexOf('nvidia') !== -1 || s.indexOf('nemotron') !== -1 || /(?:^|[^a-z0-9])nemo(?:[-_\s0-9]|$)/.test(s)) return 'nvidia';
  if (s.indexOf('minimax') !== -1 || s.indexOf('hailuo') !== -1 || /(?:^|[^a-z0-9])abab[-_\s]?[0-9]/.test(s)) return 'minimax';
  if (s.indexOf('bytedance') !== -1 || s.indexOf('doubao') !== -1 || s.indexOf('volcengine') !== -1 || s.indexOf('skylark') !== -1 || /(?:^|[^a-z0-9])seed[-_\s]?(?:1|2|oss|coder|thinking|vision)/.test(s)) return 'bytedance';
  if (s.indexOf('baidu') !== -1 || s.indexOf('ernie') !== -1 || s.indexOf('qianfan') !== -1 || s.indexOf('wenxin') !== -1) return 'baidu';
  if (s.indexOf('01-ai') !== -1 || s.indexOf('01.ai') !== -1 || s.indexOf('01ai') !== -1 || /(?:^|[^a-z0-9])yi[-_\s]?(?:1\.5|2|3|lightning|large|coder|vision|chat|vl|spark|medium|mini|pro|34b|9b|6b)(?:[^a-z0-9]|$)/.test(s)) return 'zeroone';
  if (s.indexOf('stepfun') !== -1 || s.indexOf('step-fun') !== -1 || /(?:^|[^a-z0-9])step[-_\s]?[123](?:[^a-z0-9]|$)/.test(s)) return 'stepfun';
  if (s.indexOf('baichuan') !== -1) return 'baichuan';
  if (s.indexOf('internlm') !== -1 || s.indexOf('internvl') !== -1 || s.indexOf('opengvlab') !== -1) return 'internlm';
  if (s.indexOf('sensenova') !== -1 || s.indexOf('sensetime') !== -1) return 'sensenova';
  if (s.indexOf('iflytek') !== -1 || s.indexOf('sparkdesk') !== -1 || s.indexOf('spark-desk') !== -1) return 'spark';
  if (s.indexOf('longcat') !== -1 || s.indexOf('meituan') !== -1) return 'longcat';
  if (s.indexOf('kuaishou') !== -1 || s.indexOf('kling') !== -1 || s.indexOf('kat-coder') !== -1 || /(?:^|[^a-z0-9])kwai(?:[^a-z0-9]|$)/.test(s)) return 'kwai';
  if (s.indexOf('granite') !== -1 || /(?:^|[^a-z0-9])ibm(?:[^a-z0-9]|$)/.test(s)) return 'ibm';
  if (s.indexOf('ai21') !== -1 || s.indexOf('jamba') !== -1 || s.indexOf('jurassic') !== -1) return 'ai21';
  if (s.indexOf('nousresearch') !== -1 || s.indexOf('hermes') !== -1 || /(?:^|[^a-z0-9])nous(?:[^a-z0-9]|$)/.test(s)) return 'nous';
  if (s.indexOf('dolphin') !== -1) return 'dolphin';
  if (s.indexOf('allenai') !== -1 || s.indexOf('olmo') !== -1 || s.indexOf('molmo') !== -1 || /(?:^|[^a-z0-9])tulu(?:[-_\s0-9]|$)/.test(s)) return 'allenai';
  if (s.indexOf('rekaai') !== -1 || /(?:^|[^a-z0-9])reka(?:[-_\s/]|$)/.test(s)) return 'reka';
  if (/(?:^|[^a-z0-9])falcon(?:[-_\s]?(?:[0-9]|instruct|chat|mamba|h1)|$)/.test(s)) return 'falcon';
  if (s.indexOf('upstage') !== -1 || /(?:^|[^a-z0-9])solar[-_\s]?(?:pro|mini|instruct|[0-9])/.test(s)) return 'upstage';
  if (s.indexOf('snowflake') !== -1 || /(?:^|[^a-z0-9])arctic(?:[-_\s]|$)/.test(s)) return 'snowflake';
  if (s.indexOf('databricks') !== -1 || s.indexOf('dbrx') !== -1) return 'databricks';
  if (s.indexOf('liquidai') !== -1 || s.indexOf('liquid-ai') !== -1 || /(?:^|[^a-z0-9])lfm[-_\s]?[0-9]/.test(s) || /(?:^|[^a-z0-9])liquid[-_\s]?(?:lfm|model|ai)/.test(s)) return 'liquid';
  if (s.indexOf('inflection') !== -1 || /(?:^|[^a-z0-9])pi[-_\s]?[23](?:[^a-z0-9]|$)/.test(s)) return 'inflection';
  if (s.indexOf('openelm') !== -1 || /(?:^|[^a-z0-9])apple(?:\/|\s+intelligence\b|[^a-z0-9]|$)/.test(s)) return 'apple';
  if (s.indexOf('sarvam') !== -1) return 'sarvam';
  if (s.indexOf('sakana') !== -1) return 'sakana';
  if (s.indexOf('arcee') !== -1) return 'arcee';
  if (s.indexOf('inception') !== -1 || /(?:^|[^a-z0-9])mercury(?:[-_\s]?(?:coder|mini|small|edit|[0-9])|$)/.test(s)) return 'inception';
  if (s.indexOf('palmyra') !== -1 || /(?:^|[^a-z0-9])writer(?:\/|\s+ai\b|[^a-z0-9]|$)/.test(s)) return 'writer';
  if (s.indexOf('cogito') !== -1) return 'cogito';
  if (s.indexOf('prime-intellect') !== -1 || /(?:^|[^a-z0-9])intellect[-_\s]?[0-9]/.test(s)) return 'prime';
  if (s.indexOf('amazon') !== -1 || s.indexOf('bedrock') !== -1 || /(?:^|[^a-z0-9])aws(?:[^a-z0-9]|$)/.test(s) || /(?:^|[^a-z0-9])nova[-_\s.]?(?:pro|lite|micro|premier|sonic|canvas|reel|[0-9])/.test(s) || /(?:^|[^a-z0-9])titan[-_\s]?(?:text|embed|image|[0-9]|$)/.test(s)) return 'amazon';
  if (s.indexOf('microsoft') !== -1 || s.indexOf('azure') !== -1 || s.indexOf('copilot') !== -1 || s.indexOf('wizardlm') !== -1 || /(?:^|[^a-z0-9])phi[-_\s]?[0-9]/.test(s) || /(?:^|[^a-z0-9])phi-(?:mini|medium|small|vision|reasoning|multimodal)/.test(s)) return 'microsoft';
  if (s.indexOf('openai') !== -1) return 'openai';
  // Inference platforms, gateways & local runtimes (checked after model families)
  if (s.indexOf('cerebras') !== -1) return 'cerebras';
  if (s.indexOf('togetherai') !== -1 || s.indexOf('together.ai') !== -1 || s.indexOf('together-ai') !== -1 || /(?:^|[^a-z0-9])together(?:\/|\s+ai\b)/.test(s)) return 'together';
  if (s.indexOf('fireworks') !== -1) return 'fireworks';
  if (s.indexOf('sambanova') !== -1) return 'sambanova';
  if (s.indexOf('deepinfra') !== -1) return 'deepinfra';
  if (s.indexOf('siliconflow') !== -1) return 'siliconflow';
  if (s.indexOf('cloudflare') !== -1 || s.indexOf('workers-ai') !== -1) return 'cloudflare';
  if (s.indexOf('litellm') !== -1) return 'litellm';
  if (s.indexOf('vllm') !== -1) return 'vllm';
  if (s.indexOf('lmstudio') !== -1 || s.indexOf('lm-studio') !== -1 || s.indexOf('lm studio') !== -1) return 'lmstudio';
  if (s.indexOf('huggingface') !== -1 || s.indexOf('hugging face') !== -1 || s.indexOf('hf-inference') !== -1 || s.indexOf('hf.co') !== -1) return 'huggingface';
  if (s.indexOf('ollama') !== -1) return 'ollama';
  if (s.indexOf('strata') !== -1) return 'strata';
  if (s.indexOf('novita') !== -1) return 'novita';
  if (s.indexOf('nebius') !== -1) return 'nebius';
  if (s.indexOf('chutes') !== -1) return 'chutes';
  if (s.indexOf('hyperbolic') !== -1) return 'hyperbolic';
  if (s.indexOf('gguf') !== -1 || s.indexOf('llama.cpp') !== -1 || s.indexOf('litert') !== -1 || s.indexOf('local') !== -1) return 'local';
  if (s.indexOf('groq') !== -1) return 'groq';
  if (s.indexOf('openrouter') !== -1) return 'openrouter';
  if (s.indexOf('opencode') !== -1) return 'opencode';
  if (s.indexOf('google') !== -1) return 'gemini';
  if (s.indexOf('agy-byok::') !== -1 || s.indexOf('prof_') !== -1 || s.indexOf('byok') !== -1 || s.indexOf('custom') !== -1 || s.indexOf('api key') !== -1 || s.indexOf('api-key') !== -1) return 'api_key';
  try {
    if (typeof window !== 'undefined' && typeof window.__agIsByokOnlyMode === 'function' && window.__agIsByokOnlyMode() === true) {
      return 'api_key';
    }
  } catch (_) {}
  return 'default';
}

function syncModelTriggerIcons(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  try {
    var triggers = doc.querySelectorAll('[data-testid="model-selector-trigger"]');
    for (var i = 0; i < triggers.length; i++) {
      var btn = triggers[i];
      if (!btn || btn.nodeType !== 1) continue;
      if (btn.getAttribute('data-agy-model-icon-only') !== '1') {
        btn.setAttribute('data-agy-model-icon-only', '1');
      }
      var rawLabel = (btn.getAttribute('data-model-label') || '').trim();
      if (!rawLabel) {
        var lbl = btn.querySelector('[data-testid="model-selector-trigger-label"]');
        if (lbl) rawLabel = (lbl.textContent || '').trim();
      }
      if (rawLabel && btn.getAttribute('title') !== rawLabel) {
        btn.setAttribute('title', rawLabel);
      }
      var labelEl = btn.querySelector('[data-testid="model-selector-trigger-label"]');
      var children = btn.children || [];
      for (var c = 0; c < children.length; c++) {
        var ch = children[c];
        if (!ch || ch === labelEl) break;
        var chCls = (typeof ch.className === 'string') ? ch.className : '';
        if (chCls.indexOf('agy-model-trigger-icon') !== -1) continue;
        if (ch.tagName && (ch.tagName || '').toUpperCase() === 'SVG') continue;
        if (ch.getAttribute('data-agy-upstream-icon') !== '1') {
          ch.setAttribute('data-agy-upstream-icon', '1');
        }
      }
      var kind = classifyModelTriggerIcon(rawLabel, btn);
      var iconEl = btn.querySelector('.agy-model-trigger-icon');
      if (!iconEl) {
        iconEl = doc.createElement('span');
        iconEl.className = 'agy-model-trigger-icon';
        iconEl.setAttribute('aria-hidden', 'true');
        if (labelEl && labelEl.parentNode === btn) {
          btn.insertBefore(iconEl, labelEl);
        } else {
          btn.appendChild(iconEl);
        }
      }
      if (iconEl.getAttribute('data-agy-model-icon-kind') !== kind) {
        iconEl.setAttribute('data-agy-model-icon-kind', kind);
        iconEl.innerHTML = MODEL_TRIGGER_ICON_SVGS[kind] || MODEL_TRIGGER_ICON_SVGS.default;
      }
      var shortEl = btn.querySelector('.agy-model-trigger-short');
      if (!shortEl) {
        shortEl = doc.createElement('span');
        shortEl.className = 'agy-model-trigger-short';
        shortEl.setAttribute('aria-hidden', 'true');
        if (iconEl.nextSibling) {
          btn.insertBefore(shortEl, iconEl.nextSibling);
        } else if (labelEl && labelEl.parentNode === btn) {
          btn.insertBefore(shortEl, labelEl);
        } else {
          btn.appendChild(shortEl);
        }
      }
      var shortLabel = getShortModelTriggerLabel(kind, rawLabel);
      if (shortEl.textContent !== shortLabel) {
        shortEl.textContent = shortLabel;
      }
      var winW = (typeof window !== 'undefined' && typeof window.innerWidth === 'number') ? window.innerWidth : 0;
      var truncKey = kind + '|' + shortLabel + '|' + winW;
      if (btn.getAttribute('data-agy-model-trunc-key') !== truncKey) {
        btn.removeAttribute('data-agy-model-trunc');
        if (shortEl.clientWidth > 0) {
          var isTrunc = shortEl.scrollWidth > shortEl.clientWidth + 1;
          if (isTrunc) {
            btn.setAttribute('data-agy-model-trunc', '1');
          } else {
            btn.removeAttribute('data-agy-model-trunc');
          }
          btn.setAttribute('data-agy-model-trunc-key', truncKey);
        }
      }
    }
  } catch (_) {}
}

function syncModelMenuRowIcons(doc) {
  if (!doc || typeof doc.querySelector !== 'function' || typeof doc.querySelectorAll !== 'function') return;
  try {
    var rows = doc.querySelectorAll(
      '[data-testid="model-selector-panel"] [data-testid="model-selector-item"], ' +
      '[data-testid="model-selector-panel"] [data-testid="model-selector-effort-group-row"], ' +
      '[data-testid="orchestrator-picker-row"]'
    );
    if (!rows || !rows.length) return;
    for (var i = 0; i < rows.length; i++) {
      var row = rows[i];
      if (!row || row.nodeType !== 1) continue;
      if (row.querySelector('img[src]')) {
        var stale = row.querySelectorAll('.agy-model-menu-icon');
        for (var s = 0; s < stale.length; s++) {
          if (stale[s].parentNode) stale[s].parentNode.removeChild(stale[s]);
        }
        row.removeAttribute('data-agy-empty-icon-slot');
        var staleSlots = row.querySelectorAll('[data-agy-empty-icon-slot]');
        for (var ss = 0; ss < staleSlots.length; ss++) {
          staleSlots[ss].removeAttribute('data-agy-empty-icon-slot');
        }
        continue;
      }
      var emptySlot = row.querySelector('[data-icon]');
      if (emptySlot) {
        var slotTag = (emptySlot.tagName || '').toUpperCase();
        if (slotTag === 'IMG' || (typeof emptySlot.querySelector === 'function' && emptySlot.querySelector('img[src], svg'))) {
          emptySlot = null;
        } else if (emptySlot.getAttribute('data-agy-empty-icon-slot') !== '1') {
          emptySlot.setAttribute('data-agy-empty-icon-slot', '1');
        }
      }
      var rowLabel = (row.getAttribute('data-model-label') || row.getAttribute('data-model-base') || '').trim();
      var rowModelId = (row.getAttribute('data-model-id') || row.getAttribute('title') || '').trim();
      if (!rowLabel) rowLabel = (row.textContent || '').trim();
      var kind = classifyModelTriggerIcon((rowLabel + ' ' + rowModelId).trim(), row);
      var container = row;
      if (emptySlot && emptySlot.parentNode) {
        container = emptySlot.parentNode;
      } else {
        var first = row.firstElementChild;
        if (first && (first.tagName || '').toUpperCase() === 'SPAN' && typeof first.className === 'string' && first.className.indexOf('items-center') !== -1) {
          container = first;
        }
      }
      var iconEl = row.querySelector('.agy-model-menu-icon');
      if (!iconEl) {
        iconEl = doc.createElement('span');
        iconEl.className = 'agy-model-menu-icon';
        iconEl.setAttribute('aria-hidden', 'true');
        iconEl.setAttribute('data-agy-model-icon-kind', kind);
        iconEl.innerHTML = MODEL_TRIGGER_ICON_SVGS[kind] || MODEL_TRIGGER_ICON_SVGS.default;
        if (emptySlot && emptySlot.parentNode === container) {
          container.insertBefore(iconEl, emptySlot);
        } else if (container.firstChild) {
          container.insertBefore(iconEl, container.firstChild);
        } else {
          container.appendChild(iconEl);
        }
      } else if (iconEl.getAttribute('data-agy-model-icon-kind') !== kind) {
        iconEl.setAttribute('data-agy-model-icon-kind', kind);
        iconEl.innerHTML = MODEL_TRIGGER_ICON_SVGS[kind] || MODEL_TRIGGER_ICON_SVGS.default;
      }
    }
  } catch (_) {}
}

var MODEL_TRIGGER_SHORT_LABELS = {
  hybrid: 'Hybrid',
  orchestrator: 'Orch',
  gemini: 'Gemini',
  claude: 'Claude',
  openai: 'GPT',
  deepseek: 'DeepSeek',
  glm: 'GLM',
  kimi: 'Kimi',
  qwen: 'Qwen',
  llama: 'Llama',
  mistral: 'Mistral',
  xai: 'Grok',
  groq: 'Groq',
  perplexity: 'Sonar',
  cohere: 'Cohere',
  nvidia: 'Nemotron',
  minimax: 'MiniMax',
  opencode: 'OpenCode',
  openrouter: 'Router',
  local: 'Local',
  api_key: 'BYOK',
  muse: 'Muse',
  tencent: 'Hunyuan',
  mimo: 'MiMo',
  commandcode: 'CmdCode'
};

function getShortModelTriggerLabel(kind, rawLabel) {
  if (kind && MODEL_TRIGGER_SHORT_LABELS[kind]) {
    return MODEL_TRIGGER_SHORT_LABELS[kind];
  }
  var cleaned = String(rawLabel || '').replace(/[()[\]{}]/g, ' ').trim();
  if (!cleaned) return 'Model';
  var first = cleaned.split(/\s+/)[0] || '';
  if (!first) return 'Model';
  if (first.length > 9) {
    return first.slice(0, 9);
  }
  return first;
}

function syncComposerActionState(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  var classes = getGeminiClassesSafe();
  try {
    var boxes = doc.querySelectorAll('.surface-composer, .agy-takeover-card');
    if (!boxes || !boxes.length) return;
    for (var i = 0; i < boxes.length; i++) {
      var box = boxes[i];
      if (!box || typeof box.querySelector !== 'function') continue;
      var isGenerating = Boolean(
        box.querySelector(
          '[data-testid="input-cancel-button"], [data-testid="chat-composer-stop"], .agy-stop-button, [data-testid="send-button-loading"], [data-testid="send-button-pending"]'
        )
      );
      var canSendOnly = Boolean(
        !isGenerating &&
        box.querySelector('button[data-testid="send-button"]:not(:disabled), .agy-send-button:not(:disabled)')
      );
      gemToggleClass(box, classes.COMPOSER_GENERATING, isGenerating);
      gemToggleClass(box, classes.COMPOSER_CAN_SEND, canSendOnly);
    }
  } catch (_) {}
}

function headerGroupHasVisibleButton(grp, doc) {
  if (!grp || typeof grp.querySelectorAll !== 'function') return false;
  try {
    var btns = grp.querySelectorAll('button');
    if (!btns || !btns.length) return false;
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      if (!b) continue;
      if (b.hidden) continue;
      if (b.style && b.style.display === 'none') continue;
      var tid = typeof b.getAttribute === 'function' ? b.getAttribute('data-testid') : '';
      if (tid === 'toggle-overview-panel' && doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_OPEN)) {
        continue;
      }
      if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
        try {
          var cs = window.getComputedStyle(b);
          if (cs && cs.display === 'none') continue;
        } catch (_) {}
      }
      return true;
    }
  } catch (_) {}
  return false;
}

function findHeaderButtonGroup(container, doc) {
  if (!container) return null;
  var candidates = [];
  try {
    if (container.children && container.children.length > 0) {
      for (var i = 0; i < container.children.length; i++) {
        candidates.push(container.children[i]);
      }
    } else if (typeof container.querySelectorAll === 'function') {
      var found = container.querySelectorAll('div');
      if (found && found.length) {
        for (var j = 0; j < found.length; j++) {
          candidates.push(found[j]);
        }
      }
    }
  } catch (_) {}
  for (var k = 0; k < candidates.length; k++) {
    var ch = candidates[k];
    if (!ch || ch.nodeType !== 1) continue;
    if ((ch.tagName || '').toUpperCase() !== 'DIV') continue;
    if (typeof ch.getAttribute === 'function' && ch.getAttribute('aria-hidden') === 'true') continue;
    if (headerGroupHasVisibleButton(ch, doc)) {
      return ch;
    }
  }
  return null;
}

function clearHeaderPillClasses(container, cls) {
  if (!container || !cls) return;
  try {
    if (typeof container.querySelectorAll === 'function') {
      var els = container.querySelectorAll('.' + cls);
      if (els && els.length) {
        for (var i = 0; i < els.length; i++) {
          gemToggleClass(els[i], cls, false);
        }
      }
    }
  } catch (_) {}
}

function isHeaderDrawerTransforming(doc, auxOuter) {
  if (!doc) return false;
  var classes = getGeminiClassesSafe();
  var tokens = [
    classes.DRAWER_OPEN,
    classes.DRAWER_PUSHING,
    classes.DRAWER_ANIMATING,
    SIDEBAR_CLASSES.RIGHT_OPEN,
    SIDEBAR_CLASSES.RIGHT_PUSHING,
    SIDEBAR_CLASSES.RIGHT_ANIMATING
  ];
  var targets = [];
  try {
    if (doc.body) targets.push(doc.body);
    var shell = null;
    if (auxOuter && typeof auxOuter.closest === 'function') {
      shell = auxOuter.closest('.agy-shell');
    }
    if (!shell && typeof doc.querySelector === 'function') {
      shell = doc.querySelector('.agy-shell');
    }
    if (shell) targets.push(shell);
    if (typeof doc.querySelector === 'function') {
      var rightHost = doc.querySelector('.agy-gem-right-host');
      if (rightHost) targets.push(rightHost);
    }
  } catch (_) {}
  for (var i = 0; i < targets.length; i++) {
    var el = targets[i];
    if (!el || !el.classList || typeof el.classList.contains !== 'function') continue;
    for (var j = 0; j < tokens.length; j++) {
      if (!tokens[j]) continue;
      try {
        if (el.classList.contains(tokens[j])) return true;
      } catch (_) {}
    }
  }
  return false;
}

function syncHeaderPillJoinState(doc) {
  if (!doc || !doc.body) return false;
  var classes = getGeminiClassesSafe();
  var bar = null;
  var toolbar = null;
  var auxOuter = null;
  var leftGrp = null;
  var rightGrp = null;
  try {
    if (typeof doc.querySelector === 'function') {
      bar = doc.querySelector('[data-main-content-header]') || doc.querySelector('[data-testid="pane-title-bar"]');
      toolbar = bar && typeof bar.querySelector === 'function'
        ? bar.querySelector('[data-testid="pane-titlebar-toolbar"]')
        : null;
      if (!toolbar) {
        var fallbackToolbar = doc.querySelector('[data-testid="pane-titlebar-toolbar"]');
        if (fallbackToolbar) {
          toolbar = fallbackToolbar;
          if (!bar && typeof fallbackToolbar.closest === 'function') {
            bar = fallbackToolbar.closest('[data-main-content-header], [data-testid="pane-title-bar"]') || fallbackToolbar.parentElement;
          }
        }
      }
      auxOuter = doc.querySelector('.agy-shell div.absolute.right-0.z-50');
    }
    leftGrp = findHeaderButtonGroup(toolbar, doc);
    rightGrp = findHeaderButtonGroup(auxOuter, doc);
  } catch (_) {}

  var shouldJoin = Boolean(
    headerGroupHasVisibleButton(leftGrp, doc) &&
    headerGroupHasVisibleButton(rightGrp, doc)
  );

  if (!shouldJoin) {
    clearHeaderPillClasses(toolbar, classes.HDR_PILL_LEFT);
    clearHeaderPillClasses(auxOuter, classes.HDR_PILL_RIGHT);
  }
  gemToggleClass(leftGrp, classes.HDR_PILL_LEFT, shouldJoin);
  gemToggleClass(toolbar, classes.HDR_TOOLBAR_JOINED, shouldJoin);
  gemToggleClass(rightGrp, classes.HDR_PILL_RIGHT, shouldJoin);

  var winW = (typeof window !== 'undefined' && typeof window.innerWidth === 'number') ? window.innerWidth : 0;
  var nextTransform = '';

  if (toolbar && toolbar.style && typeof toolbar.style.setProperty === 'function') {
    if (!shouldJoin || winW > 600) {
      try { toolbar.style.removeProperty('--agy-hdr-aux-join-pad'); } catch (_) {}
    } else if (
      leftGrp &&
      rightGrp &&
      typeof leftGrp.getBoundingClientRect === 'function' &&
      typeof rightGrp.getBoundingClientRect === 'function'
    ) {
      try {
        var drawerTransforming = isHeaderDrawerTransforming(doc, auxOuter);
        var prevTransform = (rightGrp.style && rightGrp.style.transform) ? String(rightGrp.style.transform) : '';
        var prevDyMatch = prevTransform.match(/translateY\(\s*([+-]?\d+(?:\.\d+)?)px\s*\)/i);
        var prevDy = prevDyMatch ? parseFloat(prevDyMatch[1]) : 0;
        var barRect = (bar && typeof bar.getBoundingClientRect === 'function') ? bar.getBoundingClientRect() : null;
        var auxRect = (auxOuter && typeof auxOuter.getBoundingClientRect === 'function') ? auxOuter.getBoundingClientRect() : null;
        var lRect = leftGrp.getBoundingClientRect();
        var rRect = rightGrp.getBoundingClientRect();
        if (rRect && rRect.width > 0) {
          var pad = null;
          if (auxRect && auxRect.width > 0 && auxRect.right >= rRect.right - 1) {
            pad = Math.max(0, Math.floor(auxRect.right - rRect.left));
          } else if (!drawerTransforming && barRect && barRect.width > 0) {
            pad = Math.max(0, Math.floor(barRect.right - rRect.left));
          }
          if (pad !== null) {
            toolbar.style.setProperty('--agy-hdr-aux-join-pad', pad + 'px');
          }
        }
        if (drawerTransforming) {
          nextTransform = prevTransform;
        } else if (lRect && rRect && lRect.height > 0 && rRect.height > 0) {
          var naturalRightCenter = (rRect.top - prevDy) + (rRect.height / 2);
          var dy = (lRect.top + lRect.height / 2) - naturalRightCenter;
          if (Math.abs(dy) >= 0.5 && Math.abs(dy) <= 16) {
            nextTransform = 'translateY(' + (Math.round(dy * 2) / 2) + 'px)';
          }
        }
      } catch (_) {}
    }
  }
  if (rightGrp && rightGrp.style && rightGrp.style.transform !== nextTransform) {
    rightGrp.style.transform = nextTransform;
  }
  ensureHybridTopTitle(doc);
  syncConversationTitleScroll(doc);
  return shouldJoin;
}

function ensureHybridTopTitle(doc) {
  if (!doc || !doc.body) return false;
  try {
    var sheet = typeof doc.querySelector === 'function' ? doc.querySelector('.agy-sheet') : null;
    if (!sheet) return false;
    var existingMirror = typeof doc.getElementById === 'function'
      ? doc.getElementById('agy-gem-hybrid-top-title')
      : (typeof sheet.querySelector === 'function' ? sheet.querySelector('#agy-gem-hybrid-top-title') : null);
    var hideMirror = function () {
      try { sheet.removeAttribute('data-agy-hybrid-title'); } catch (_) {}
      if (existingMirror && existingMirror.style) {
        existingMirror.style.display = 'none';
      }
    };
    var pos = (typeof getGeminiBarPosition === 'function')
      ? getGeminiBarPosition()
      : ((doc.documentElement && typeof doc.documentElement.getAttribute === 'function')
        ? doc.documentElement.getAttribute('data-agy-bar-pos')
        : 'top');
    var winW = (typeof window !== 'undefined' && typeof window.innerWidth === 'number') ? window.innerWidth : 0;
    var classes = getGeminiClassesSafe();
    var homeActive = Boolean(
      (doc.body.classList && doc.body.classList.contains(classes.HOME_ACTIVE)) ||
      (sheet.classList && sheet.classList.contains(classes.HOME_ACTIVE))
    );
    if (pos !== 'bottom' || winW > 600 || homeActive) {
      hideMirror();
      return false;
    }

    var bar = null;
    if (typeof doc.querySelector === 'function') {
      bar = doc.querySelector('[data-main-content-header]') || doc.querySelector('[data-testid="pane-title-bar"]') || doc.querySelector('[data-testid="mobile-title-bar"]');
    }
    if (!bar) {
      hideMirror();
      return false;
    }
    var hasInteractiveSwitcher = typeof bar.querySelector === 'function' &&
      Boolean(bar.querySelector('[data-testid="instance-selector-trigger"]'));
    if (hasInteractiveSwitcher) {
      hideMirror();
      return false;
    }

    var crumbs = [];
    if (typeof bar.querySelectorAll === 'function') {
      var segs = bar.querySelectorAll('nav ol > li > [data-testid="breadcrumb-segment"]');
      if (segs && segs.length) {
        for (var i = 0; i < segs.length; i++) {
          var txt = String((segs[i] && segs[i].textContent) || '').trim();
          if (txt) crumbs.push(txt);
        }
      }
      if (!crumbs.length) {
        segs = bar.querySelectorAll('nav ol > li [data-testid="breadcrumb-segment"]');
        if (segs && segs.length) {
          for (var j = 0; j < segs.length; j++) {
            var txt2 = String((segs[j] && segs[j].textContent) || '').trim();
            if (txt2) crumbs.push(txt2);
          }
        }
      }
    }
    if (!crumbs.length) {
      hideMirror();
      return false;
    }

    var projectText = crumbs.length >= 2 ? crumbs[crumbs.length - 2] : '';
    var titleText = crumbs[crumbs.length - 1];

    var mirror = existingMirror;
    if (!mirror) {
      if (typeof doc.createElement !== 'function') return false;
      mirror = doc.createElement('div');
      mirror.id = 'agy-gem-hybrid-top-title';
      try { mirror.setAttribute('data-agy-gemini', '1'); } catch (_) {}
      try { mirror.setAttribute('aria-hidden', 'true'); } catch (_) {}

      var projSpan = doc.createElement('span');
      projSpan.className = 'agy-gem-ht-project';
      var sepSpan = doc.createElement('span');
      sepSpan.className = 'agy-gem-ht-sep';
      sepSpan.textContent = '·';
      var titleSpan = doc.createElement('span');
      titleSpan.className = 'agy-gem-ht-title';

      mirror.appendChild(projSpan);
      mirror.appendChild(sepSpan);
      mirror.appendChild(titleSpan);
      if (typeof sheet.appendChild === 'function') {
        sheet.appendChild(mirror);
      } else {
        return false;
      }
    }

    var projEl = mirror.querySelector ? mirror.querySelector('.agy-gem-ht-project') : null;
    var sepEl = mirror.querySelector ? mirror.querySelector('.agy-gem-ht-sep') : null;
    var titleEl = mirror.querySelector ? mirror.querySelector('.agy-gem-ht-title') : null;
    if (projEl) {
      if (projEl.textContent !== projectText) projEl.textContent = projectText;
      if (projEl.style) projEl.style.display = projectText ? '' : 'none';
    }
    if (sepEl) {
      if (sepEl.style) sepEl.style.display = projectText ? '' : 'none';
    }
    if (titleEl && titleEl.textContent !== titleText) {
      titleEl.textContent = titleText;
    }

    try { sheet.setAttribute('data-agy-hybrid-title', '1'); } catch (_) {}
    if (mirror.style) mirror.style.display = '';
    return true;
  } catch (_) {
    return false;
  }
}

function updateConversationTitleScrollAttr(el) {
  if (!el || el.nodeType !== 1 || typeof el.setAttribute !== 'function' || typeof el.removeAttribute !== 'function') {
    return;
  }
  try {
    var cw = el.clientWidth || 0;
    if (cw <= 0) return;
    var sw = el.scrollWidth || 0;
    if (sw <= cw + 1) {
      el.removeAttribute('data-agy-title-scroll');
    } else if ((el.scrollLeft || 0) + cw >= sw - 2) {
      el.setAttribute('data-agy-title-scroll', 'end');
    } else {
      el.setAttribute('data-agy-title-scroll', '1');
    }
  } catch (_) {}
}

function syncConversationTitleScroll(doc) {
  if (!doc || !doc.body) return;
  try {
    if (typeof doc.querySelectorAll !== 'function') return;
    var els = doc.querySelectorAll(
      '[data-main-content-header] nav ol > li:last-child [data-testid="breadcrumb-segment"], ' +
      '[data-testid="pane-title-bar"] nav ol > li:last-child [data-testid="breadcrumb-segment"], ' +
      '[data-testid="mobile-title-bar"] nav ol > li:last-child [data-testid="breadcrumb-segment"]'
    );
    var winW = (typeof window !== 'undefined' && typeof window.innerWidth === 'number') ? window.innerWidth : 0;
    if (winW > 600) {
      for (var i = 0; i < els.length; i++) {
        if (els[i] && typeof els[i].removeAttribute === 'function') {
          els[i].removeAttribute('data-agy-title-scroll');
        }
      }
      return;
    }
    for (var j = 0; j < els.length; j++) {
      updateConversationTitleScrollAttr(els[j]);
    }
  } catch (_) {}
}

function syncGeminiDomState(docArg) {
  var doc = docArg || (typeof document !== 'undefined' ? document : null);
  if (!doc || !doc.body) return false;

  var classes = getGeminiClassesSafe();
  ensureGeminiAuraLayers(doc);

  // 1. Home active state (.agy-gem-home-active)
  var homeActive = false;
  try {
    var homeEl = doc.querySelector('.agy-home, [data-testid="home-greeting"]');
    if (homeEl && (!homeEl.style || homeEl.style.display !== 'none')) {
      homeActive = true;
    }
  } catch (_) {}

  var sheet = null;
  try {
    sheet = doc.querySelector('.agy-sheet');
  } catch (_) {}

  gemToggleClass(doc.body, classes.HOME_ACTIVE, homeActive);
  if (sheet) {
    gemToggleClass(sheet, classes.HOME_ACTIVE, homeActive);
  }

  // 2. Push-drawer open state (.agy-gem-drawer-open)
  // Never fight touch-gestures while user is actively dragging the drawer.
  var isLeftPushing = Boolean(doc.body.classList && doc.body.classList.contains(classes.DRAWER_PUSHING));
  if (!isLeftPushing) {
    var drawerOpen = isSidebarDrawerOpen(doc);
    var shell = null;
    try {
      shell = doc.querySelector('.agy-shell');
    } catch (_) {}

    if (drawerOpen !== _gemLastLeftOpen && !gemPrefersReducedMotion()) {
      armLeftDrawerAnimating(doc, gemMotionTimeoutMs(drawerOpen ? 260 : 230, drawerOpen ? 115 : 105), false, function () { syncHeaderPillJoinState(doc); });
    }
    _gemLastLeftOpen = drawerOpen;
    gemToggleClass(doc.body, classes.DRAWER_OPEN, drawerOpen);
    if (shell) {
      gemToggleClass(shell, classes.DRAWER_OPEN, drawerOpen);
    }
    if (!drawerOpen) {
      try {
        var sbBackdrop = doc.querySelector('[data-testid="sidebar-popover-backdrop"]');
        var sbDrawer = sbBackdrop && sbBackdrop.nextElementSibling;
        if (sbDrawer && typeof sbDrawer.removeAttribute === 'function') {
          sbDrawer.removeAttribute('data-agy-drawer-settled');
          sbDrawer.removeAttribute('data-agy-drawer-reveal');
        }
      } catch (_) {}
    }
  }

  // Ensure circular Settings FAB and New Conversation FAB preserve accessible names for TalkBack/uiautomator
  try {
    var settingsBtn = doc.querySelector('[data-testid="settings-button"]');
    if (settingsBtn && typeof settingsBtn.getAttribute === 'function') {
      var existingLabel = (settingsBtn.getAttribute('aria-label') || '').trim();
      if (!existingLabel) {
        var btnText = (settingsBtn.textContent || '').trim() || 'Settings';
        settingsBtn.setAttribute('aria-label', btnText);
      }
    }
    var newConvBtn = doc.querySelector('[data-testid="new-conversation-button"]');
    if (newConvBtn && typeof newConvBtn.getAttribute === 'function') {
      var existingNcLabel = (newConvBtn.getAttribute('aria-label') || '').trim();
      if (!existingNcLabel) {
        var ncText = (newConvBtn.textContent || '').trim() || 'New Conversation';
        newConvBtn.setAttribute('aria-label', ncText);
      }
    }
  } catch (_) {}

  // Tag Remote Desktop switcher wrapper inside sidebar navigation so portrait drawer CSS
  // promotes the trigger cleanly into the top header row without overlapping bottom FABs.
  try {
    var instanceTriggers = doc.querySelectorAll('[role="navigation"] [data-testid="instance-selector-trigger"]');
    for (var it = 0; it < instanceTriggers.length; it++) {
      var trigWrap = instanceTriggers[it] && instanceTriggers[it].parentElement;
      if (trigWrap && (trigWrap.tagName || '').toUpperCase() === 'DIV' &&
          trigWrap.children && trigWrap.children.length === 1 &&
          trigWrap.getAttribute('data-agy-instance-switcher-wrap') !== '1') {
        trigWrap.setAttribute('data-agy-instance-switcher-wrap', '1');
      }
    }
  } catch (_) {}

  // 2b. Left Drawer Header Redesign (Chats title + Search/Theme actions + right close)
  try {
    syncDrawerHeader(doc);
  } catch (_) {}

  // 3. Settings open, Settings Push-Drawer tagging, Frame-0 nav injection & grouped white cards
  syncSettingsLayoutState(doc);

  // 3b. Right Sidebar Push-Drawer tagging & empty tab-strip collapse
  var rightParts = findRightSidebarParts(doc);
  var rightOpen = Boolean(rightParts && rightParts.isOpen);
  var isRightPushing = Boolean(doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_PUSHING));
  var prevRightOpen = Boolean(doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_OPEN));
  if (rightParts) {
    tagRightSidebarParts(rightParts);
    if (rightParts.drawer && !isRightPushing && !rightOpen && typeof rightParts.drawer.removeAttribute === 'function') {
      try {
        rightParts.drawer.removeAttribute('data-agy-drawer-settled');
        rightParts.drawer.removeAttribute('data-agy-drawer-reveal');
      } catch (_) {}
    }
    if (!isRightPushing) {
      if (prevRightOpen !== rightOpen && !gemPrefersReducedMotion()) {
        armRightCloseAnimation(doc, rightParts.host, gemMotionTimeoutMs(rightOpen ? 280 : 240, rightOpen ? 120 : 110), false, function () { syncHeaderPillJoinState(doc); }, true);
      }
      if (rightParts.host) gemToggleClass(rightParts.host, SIDEBAR_CLASSES.RIGHT_OPEN, rightOpen);
    }
  }
  if (!isRightPushing) {
    gemToggleClass(doc.body, SIDEBAR_CLASSES.RIGHT_OPEN, rightOpen);
    _gemLastRightOpen = rightOpen;
  }
  syncRightTabStripState(doc);

  // 4. Floating Model Picker / Permissions Popover card tagging (.agy-gem-popover-card)
  try {
    var popups = doc.querySelectorAll('[data-popover-popup]');
    for (var p = 0; p < popups.length; p++) {
      var pop = popups[p];
      var isModelOrPerm = Boolean(
        pop &&
        typeof pop.querySelector === 'function' &&
        pop.querySelector('[data-testid="model-selector-panel"], [data-testid="permissions-menu"]')
      );
      gemToggleClass(pop, classes.POPOVER_CARD, isModelOrPerm);
    }
  } catch (_) {}

  // 4b. Active AI model trigger icon sync (icon-only on narrow screens) & menu row icons
  syncModelTriggerIcons(doc);
  syncModelMenuRowIcons(doc);

  // 4c. Single right-side primary action state & mobile header pill join state
  syncComposerActionState(doc);
  syncHeaderPillJoinState(doc);

  // 5. Chat / Task Aura Mode sync
  var targetAura = _gemManualAuraMode || detectAutoAuraMode(doc);
  applyGeminiAuraMode(doc, targetAura);

  return true;
}

function triggerGeminiNewChatWave(docArg) {
  var doc = docArg || (typeof document !== 'undefined' ? document : null);
  if (!doc || !doc.body) return false;

  gemFireHaptic('light');

  if (gemPrefersReducedMotion() || gemIsLiteMotion()) {
    return false;
  }

  var layers = ensureGeminiAuraLayers(doc);
  var wave = layers.wave;
  if (!wave || !wave.classList) return false;

  var classes = getGeminiClassesSafe();
  if (_gemWaveTimer) {
    clearTimeout(_gemWaveTimer);
    _gemWaveTimer = 0;
  }
  if (_gemWaveRaf && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(_gemWaveRaf);
    _gemWaveRaf = 0;
  }

  wave.classList.remove(classes.WAVE_ACTIVE);

  var activate = function () {
    _gemWaveRaf = 0;
    try {
      if (!wave.isConnected) {
        var latest = ensureGeminiAuraLayers(doc);
        wave = latest.wave;
      }
      if (wave && wave.classList) {
        wave.classList.add(classes.WAVE_ACTIVE);
      }
    } catch (_) {}
    _gemWaveTimer = setTimeout(function () {
      _gemWaveTimer = 0;
      try {
        if (wave && wave.classList) {
          wave.classList.remove(classes.WAVE_ACTIVE);
        }
      } catch (_) {}
    }, 500);
  };

  if (typeof requestAnimationFrame === 'function') {
    _gemWaveRaf = requestAnimationFrame(activate);
  } else {
    activate();
  }
  return true;
}

function findComposerContainer(el) {
  return gemSafeClosest(el, '.surface-composer, .agy-takeover-card, .agy-floating-composer-host');
}

function isComposerEditorElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var isEditable = Boolean(
    el.isContentEditable ||
    (typeof el.getAttribute === 'function' && el.getAttribute('contenteditable') === 'true') ||
    (el.tagName || '').toUpperCase() === 'TEXTAREA'
  );
  if (!isEditable) return false;
  return Boolean(findComposerContainer(el));
}

function updateComposerContentState(doc, editor) {
  if (!doc || !doc.body || !editor) return;
  var classes = getGeminiClassesSafe();
  var container = findComposerContainer(editor);
  var rawText = '';
  try {
    rawText = ((editor.tagName || '').toUpperCase() === 'TEXTAREA' ? editor.value : editor.textContent) || '';
  } catch (_) {}

  var trimmed = rawText.replace(/\u200B/g, '').trim();
  var hasText = trimmed.length > 0;
  var isMultiline = rawText.indexOf('\n') !== -1;

  if (!isMultiline && hasText) {
    try {
      if (typeof editor.childElementCount === 'number' && editor.childElementCount > 1) {
        isMultiline = true;
      } else if (trimmed.length >= 16) {
        var h = editor.scrollHeight || 0;
        if (!h && typeof editor.getBoundingClientRect === 'function') {
          h = editor.getBoundingClientRect().height || 0;
        }
        if (h > 46) isMultiline = true;
      }
    } catch (_) {}
  }

  gemToggleClass(doc.body, classes.COMPOSER_HAS_TEXT, hasText);
  gemToggleClass(doc.body, classes.COMPOSER_MULTILINE, isMultiline);
  if (container) {
    gemToggleClass(container, classes.COMPOSER_HAS_TEXT, hasText);
    gemToggleClass(container, classes.COMPOSER_MULTILINE, isMultiline);
  }
}

function clearComposerFocusState(doc, container) {
  if (!doc || !doc.body) return;
  var classes = getGeminiClassesSafe();
  gemToggleClass(doc.body, classes.COMPOSER_FOCUSED, false);
  if (container) {
    gemToggleClass(container, classes.COMPOSER_FOCUSED, false);
  }
  try {
    var focusedContainers = doc.querySelectorAll('.' + classes.COMPOSER_FOCUSED);
    for (var i = 0; i < focusedContainers.length; i++) {
      gemToggleClass(focusedContainers[i], classes.COMPOSER_FOCUSED, false);
    }
  } catch (_) {}
}

function scheduleQuickDomSync(doc) {
  if (_gemClickSyncTimerA) clearTimeout(_gemClickSyncTimerA);
  if (_gemClickSyncTimerB) clearTimeout(_gemClickSyncTimerB);
  _gemClickSyncTimerA = setTimeout(function () {
    _gemClickSyncTimerA = 0;
    syncGeminiDomState(doc);
  }, 16);
  _gemClickSyncTimerB = setTimeout(function () {
    _gemClickSyncTimerB = 0;
    syncGeminiDomState(doc);
  }, 90);
}

function installGeminiDomHooks(docArg) {
  var doc = docArg || (typeof document !== 'undefined' ? document : null);
  if (!doc || _gemDomHooksInstalled) return false;
  _gemDomHooksInstalled = true;

  if (typeof initGeminiLiteMotion === 'function') {
    try { initGeminiLiteMotion(doc); } catch (_) {}
  }
  if (typeof initGeminiBarPosition === 'function') {
    try { initGeminiBarPosition(doc); } catch (_) {}
  }

  var classes = getGeminiClassesSafe();

  // Delegated O(1) composer focus / multiline / text listeners (zero observer churn)
  doc.addEventListener('focusin', function (ev) {
    try {
      var target = ev && ev.target;
      if (!isComposerEditorElement(target)) return;
      if (_gemBlurTimer) {
        clearTimeout(_gemBlurTimer);
        _gemBlurTimer = 0;
      }
      var container = findComposerContainer(target);
      gemToggleClass(doc.body, classes.COMPOSER_FOCUSED, true);
      if (container) {
        gemToggleClass(container, classes.COMPOSER_FOCUSED, true);
      }
      updateComposerContentState(doc, target);
    } catch (_) {}
  }, { capture: true, passive: true });

  doc.addEventListener('focusout', function (ev) {
    try {
      var target = ev && ev.target;
      if (!isComposerEditorElement(target)) return;
      var container = findComposerContainer(target);
      if (_gemBlurTimer) clearTimeout(_gemBlurTimer);
      _gemBlurTimer = setTimeout(function () {
        _gemBlurTimer = 0;
        var active = doc.activeElement;
        if (active && container && typeof container.contains === 'function' && container.contains(active) && isComposerEditorElement(active)) {
          return;
        }
        clearComposerFocusState(doc, container);
      }, 48);
    } catch (_) {}
  }, { capture: true, passive: true });

  function scheduleEditorInputSync(target) {
    if (!isComposerEditorElement(target)) return;
    _gemPendingEditor = target;
    if (_gemInputRaf) return;
    var flush = function () {
      _gemInputRaf = 0;
      var ed = _gemPendingEditor;
      _gemPendingEditor = null;
      if (ed && ed.isConnected !== false) {
        updateComposerContentState(doc, ed);
        syncComposerActionState(doc);
      }
    };
    if (typeof requestAnimationFrame === 'function') {
      _gemInputRaf = requestAnimationFrame(flush);
    } else {
      flush();
    }
  }

  doc.addEventListener('input', function (ev) {
    try { scheduleEditorInputSync(ev && ev.target); } catch (_) {}
  }, { capture: true, passive: true });

  doc.addEventListener('keyup', function (ev) {
    try { scheduleEditorInputSync(ev && ev.target); } catch (_) {}
  }, { capture: true, passive: true });

  doc.addEventListener('compositionend', function (ev) {
    try { scheduleEditorInputSync(ev && ev.target); } catch (_) {}
  }, { capture: true, passive: true });

  // Pre-warm GPU compositor layers on pointerdown (~60-100ms BEFORE click fires)
  // so frame 0 of sidebar/drawer transitions glides immediately without raster stalls.
  doc.addEventListener('pointerdown', function (ev) {
    try {
      if (gemPrefersReducedMotion()) return;
      var t = ev && ev.target;
      if (!t) return;
      if (gemSafeClosest(t, '[data-agy-swipe-backdrop="1"], [data-agy-swipe-managed="1"]')) return;
      if (!gemSafeClosest(t, 'input, .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"], [data-testid="instance-selector-trigger"], [data-agy-drawer-action="theme"], [data-agy-drawer-action="remote"]') && gemSafeClosest(
        t,
        '[data-testid="sidebar-toggle"], [data-testid="sidebar-popover-backdrop"], ' +
        '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] button, ' +
        '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] a, ' +
        '[data-testid="conversation-row-history"], .agy-sidebar-row'
      )) {
        armLeftDrawerAnimating(doc, gemMotionTimeoutMs(320, 160), false, null);
        return;
      }
      if (gemSafeClosest(
        t,
        '[data-testid="toggle-aux-sidebar"], [data-testid="mobile-toggle-aux-sidebar"], [data-testid="side-panel-popover-backdrop"], .' + SIDEBAR_CLASSES.RIGHT_BACKDROP + ', ' +
        '[data-testid="side-panel-popover"] button[aria-label*="Close"], [data-testid="side-panel-popover"] [data-testid*="close"]'
      )) {
        var rPartsDown = findRightSidebarParts(doc);
        if (rPartsDown && rPartsDown.host) {
          tagRightSidebarParts(rPartsDown);
          armRightCloseAnimation(doc, rPartsDown.host, gemMotionTimeoutMs(320, 160), false, null, false);
        }
        return;
      }
      var spDown = findSettingsLayoutParts(doc);
      if (spDown && spDown.shell && (
        (spDown.menuBtn && (t === spDown.menuBtn || spDown.menuBtn.contains(t))) ||
        gemSafeClosest(t, '[data-testid="open-settings-menu-btn"], .' + SIDEBAR_CLASSES.SETTINGS_MENU_BTN)
      )) {
        tagSettingsShellParts(spDown);
        armSettingsDrawerAnimating(doc, spDown.shell, spDown.pane, gemMotionTimeoutMs(320, 160), false);
      }
    } catch (_) {}
  }, { capture: true, passive: true });

  // Delegated click listener for New-Chat Halftone Wave & instant drawer/settings sync
  doc.addEventListener('click', function (ev) {
    try {
      var t = ev && ev.target;
      if (!t) return;
      if (gemSafeClosest(t, '[data-agy-swipe-backdrop="1"], [data-agy-swipe-managed="1"]')) return;
      var newChatBtn = gemSafeClosest(
        t,
        '[data-testid="new-conversation-button"], [data-testid="app-icon-new-conversation-button"]'
      );
      if (newChatBtn && newChatBtn.getAttribute('data-agy-app-menu-trigger') !== '1') {
        gemToggleClass(doc.body, classes.COMPOSER_HAS_TEXT, false);
        gemToggleClass(doc.body, classes.COMPOSER_MULTILINE, false);
        triggerGeminiNewChatWave(doc);
        scheduleQuickDomSync(doc);
        return;
      }

      // Settings Push-Drawer capture-phase close snapshot (open sync runs post-React in bubble phase + dom-scheduler fast-path)
      var settingsPartsClick = findSettingsLayoutParts(doc);
      if (settingsPartsClick && settingsPartsClick.shell) {
        if (settingsPartsClick.drawer) {
          var clickedSettingsBackdrop = Boolean(
            settingsPartsClick.backdrop &&
            (t === settingsPartsClick.backdrop || settingsPartsClick.backdrop.contains(t))
          );
          var clickedInsideSettingsDrawer = Boolean(
            t === settingsPartsClick.drawer || settingsPartsClick.drawer.contains(t)
          );
          var isSettingsCloseTrigger = clickedSettingsBackdrop || (
            clickedInsideSettingsDrawer && Boolean(
              gemSafeClosest(
                t,
                '[data-testid^="settings-nav-item-"], [data-testid="settings-search-results"] [role="option"], button'
              )
            ) && !gemSafeClosest(t, '[data-testid="settings-search-input"], .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"]')
          );

          if (isSettingsCloseTrigger) {
            var closingDrawerRef = settingsPartsClick.drawer;
            var closingShellRef = settingsPartsClick.shell;
            var closingPaneRef = settingsPartsClick.pane;
            var closingModalRef = settingsPartsClick.modalContainer;
            if (!gemPrefersReducedMotion()) {
              armSettingsDrawerAnimating(doc, closingShellRef, closingPaneRef, gemMotionTimeoutMs(230, 105), true);
            }
            var ghostSnapshot = prepareSettingsDrawerGhost(closingDrawerRef);
            if (ghostSnapshot) {
              if (_gemPendingSettingsGhost && _gemPendingSettingsGhost.ttlTimer) {
                try { clearTimeout(_gemPendingSettingsGhost.ttlTimer); } catch (_) {}
              }
              var pendingGhostRecord = {
                drawer: closingDrawerRef,
                shell: closingShellRef,
                modal: closingModalRef,
                ghost: ghostSnapshot,
                ttlTimer: 0
              };
              pendingGhostRecord.ttlTimer = setTimeout(function () {
                if (_gemPendingSettingsGhost === pendingGhostRecord) {
                  _gemPendingSettingsGhost = null;
                }
              }, 350);
              _gemPendingSettingsGhost = pendingGhostRecord;
            }
            var closedSynced = false;
            var verifySettingsClose = function () {
              if (closedSynced) return;
              if (!closingDrawerRef.isConnected) {
                closedSynced = true;
                if (_gemLastSettingsDrawerOpen || _gemPendingSettingsGhost) {
                  syncSettingsLayoutState(doc, { fastTransition: true });
                }
              }
            };
            if (typeof Promise === 'function') {
              Promise.resolve().then(verifySettingsClose);
            }
            setTimeout(verifySettingsClose, 16);
            return;
          }
        }
      }

      // Right Sidebar toggle, backdrop & in-drawer close triggers instant sync
      var auxToggleOrBackdrop = gemSafeClosest(
        t,
        '[data-testid="toggle-aux-sidebar"], [data-testid="mobile-toggle-aux-sidebar"], [data-testid="side-panel-popover-backdrop"], .' + SIDEBAR_CLASSES.RIGHT_BACKDROP + ', ' +
        '[data-testid="side-panel-popover"] button[aria-label*="Close"], [data-testid="side-panel-popover"] [data-testid*="close"]'
      );
      if (auxToggleOrBackdrop) {
        if (!(doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_PUSHING))) {
          var rPartsClick = findRightSidebarParts(doc);
          if (rPartsClick && rPartsClick.host && !gemPrefersReducedMotion()) {
            tagRightSidebarParts(rPartsClick);
            armRightCloseAnimation(doc, rPartsClick.host, gemMotionTimeoutMs(rPartsClick.isOpen ? 240 : 280, rPartsClick.isOpen ? 110 : 120), true, function () {
              syncGeminiDomState(doc);
            });
          }
        }
        return;
      }

      var sidebarTrigger = !gemSafeClosest(t, 'input, .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"], [data-testid="instance-selector-trigger"], [data-agy-drawer-action="theme"], [data-agy-drawer-action="remote"]') && gemSafeClosest(
        t,
        '[data-testid="sidebar-toggle"], [data-testid="sidebar-popover-backdrop"], ' +
        '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] button, ' +
        '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] a, ' +
        '[data-testid="conversation-row-history"], .agy-sidebar-row'
      );
      if (sidebarTrigger) {
        return;
      }

      var chromeTrigger = gemSafeClosest(
        t,
        '[data-testid="settings-button"], [data-testid="model-selector-trigger"], ' +
        '[data-testid="permissions-selector-trigger"], [role="dialog"] button[aria-label*="Close"]'
      );
      if (chromeTrigger) {
        scheduleQuickDomSync(doc);
      }
    } catch (_) {}
  }, { capture: true, passive: true });

  // Bubble-phase post-React click sync for left/right sidebar toggle/close & Settings menu/FAB open
  // Uses O(1) fast-path toggle (avoiding 6x redundant full DOM scans mid-animation).
  doc.addEventListener('click', function (ev) {
    try {
      var t = ev && ev.target;
      if (!t) return;
      if (gemSafeClosest(t, '[data-agy-swipe-backdrop="1"], [data-agy-swipe-managed="1"]')) return;
      var clickedSidebarToggleOrClose = !gemSafeClosest(t, 'input, .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"], [data-testid="instance-selector-trigger"], [data-agy-drawer-action="theme"], [data-agy-drawer-action="remote"]') && Boolean(
        gemSafeClosest(
          t,
          '[data-testid="sidebar-toggle"], [data-testid="sidebar-popover-backdrop"], ' +
          '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] button, ' +
          '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] a, ' +
          '[data-testid="conversation-row-history"], .agy-sidebar-row'
        )
      );
      if (clickedSidebarToggleOrClose) {
        if (doc.body && doc.body.classList && doc.body.classList.contains(classes.DRAWER_PUSHING)) {
          return;
        }
        if (!syncLeftDrawerFast(doc)) {
          if (typeof Promise === 'function') {
            Promise.resolve().then(function () {
              if (doc.body && doc.body.classList && doc.body.classList.contains(classes.DRAWER_PUSHING)) return;
              if (!syncLeftDrawerFast(doc) && typeof requestAnimationFrame === 'function') {
                requestAnimationFrame(function () {
                  if (doc.body && doc.body.classList && doc.body.classList.contains(classes.DRAWER_PUSHING)) return;
                  if (!syncLeftDrawerFast(doc)) {
                    syncGeminiDomState(doc);
                  }
                });
              }
            });
          } else {
            scheduleQuickDomSync(doc);
          }
        }
        if (!gemSafeClosest(t, '[data-testid="settings-button"]')) {
          return;
        }
      }
      var clickedAuxToggle = Boolean(
        gemSafeClosest(
          t,
          '[data-testid="toggle-aux-sidebar"], [data-testid="mobile-toggle-aux-sidebar"], [data-testid="side-panel-popover-backdrop"], .' + SIDEBAR_CLASSES.RIGHT_BACKDROP + ', ' +
          '[data-testid="side-panel-popover"] button[aria-label*="Close"], [data-testid="side-panel-popover"] [data-testid*="close"]'
        )
      );
      if (clickedAuxToggle) {
        if (doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_PUSHING)) {
          return;
        }
        if (!syncRightDrawerFast(doc)) {
          if (typeof Promise === 'function') {
            Promise.resolve().then(function () {
              if (doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_PUSHING)) return;
              if (!syncRightDrawerFast(doc) && typeof requestAnimationFrame === 'function') {
                requestAnimationFrame(function () {
                  if (doc.body && doc.body.classList && doc.body.classList.contains(SIDEBAR_CLASSES.RIGHT_PUSHING)) return;
                  if (!syncRightDrawerFast(doc)) {
                    syncGeminiDomState(doc);
                  }
                });
              }
            });
          } else {
            scheduleQuickDomSync(doc);
          }
        }
        return;
      }
      var sp = findSettingsLayoutParts(doc);
      var clickedSettingsMenu = Boolean(
        (sp && sp.menuBtn && (t === sp.menuBtn || sp.menuBtn.contains(t))) ||
        gemSafeClosest(t, '[data-testid="open-settings-menu-btn"], .' + SIDEBAR_CLASSES.SETTINGS_MENU_BTN)
      );
      if (clickedSettingsMenu) {
        if (sp && sp.shell && !gemPrefersReducedMotion()) {
          armSettingsDrawerAnimating(doc, sp.shell, sp.pane, gemMotionTimeoutMs(260, 115), true);
        }
        var openedNow = syncSettingsLayoutState(doc, { fastTransition: true, parts: sp });
        if (!openedNow && typeof Promise === 'function') {
          Promise.resolve().then(function () {
            syncSettingsLayoutState(doc, { fastTransition: true });
          });
        }
      } else if (gemSafeClosest(t, '[data-testid="settings-button"]')) {
        syncSettingsLayoutState(doc);
        if (typeof Promise === 'function') {
          Promise.resolve().then(function () { syncSettingsLayoutState(doc); });
        }
      }
    } catch (_) {}
  }, { capture: false, passive: true });

  // Subscribe cleanly to shared window.__agDomScheduler (never a raw stream observer)
  var subscribed = false;
  try {
    if (typeof window !== 'undefined' &&
        window.__agDomScheduler &&
        typeof window.__agDomScheduler.subscribe === 'function') {
      window.__agDomScheduler.subscribe('gemini_ui', function () {
        syncGeminiDomState(doc);
      }, {
        contexts: ['gemini-ui', 'settings', 'model-picker', 'remote', 'customizations'],
        debounceMs: 20,
        maxWaitMs: 120,
        runOnStart: true
      });
      subscribed = true;
    }
  } catch (_) {}

  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('hashchange', function () { scheduleQuickDomSync(doc); }, { passive: true });
    window.addEventListener('popstate', function () { scheduleQuickDomSync(doc); }, { passive: true });
    window.addEventListener('agy:hybrid-orch-changed', function () { scheduleQuickDomSync(doc); });
    window.addEventListener('ag-bar-position-changed', function () {
      var runBarPosSync = function () {
        try { syncHeaderPillJoinState(doc); } catch (_) {}
        try { syncSettingsLayoutState(doc); } catch (_) {}
      };
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(runBarPosSync);
      } else {
        runBarPosSync();
      }
    });
    window.addEventListener('resize', function () {
      if (_gemHdrResizeRaf) return;
      var runResize = function () {
        _gemHdrResizeRaf = 0;
        try {
          if (typeof doc.querySelectorAll === 'function') {
            var triggers = doc.querySelectorAll('[data-testid="model-selector-trigger"]');
            for (var i = 0; i < triggers.length; i++) {
              if (triggers[i] && typeof triggers[i].removeAttribute === 'function') {
                triggers[i].removeAttribute('data-agy-model-trunc-key');
              }
            }
            syncModelTriggerIcons(doc);
          }
          syncHeaderPillJoinState(doc);
          syncConversationTitleScroll(doc);
        } catch (_) {}
      };
      if (typeof requestAnimationFrame === 'function') {
        _gemHdrResizeRaf = requestAnimationFrame(runResize);
      } else {
        runResize();
      }
    }, { passive: true });
  }

  if (!_gemSettingsScrollBound && typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
    _gemSettingsScrollBound = true;
    document.addEventListener('scroll', function (ev) {
      try {
        var target = ev && ev.target;
        if (!target || target.nodeType !== 1 || !target.closest) return;
        var settingsScroller = target.closest('[data-testid="settings-main-scroller"]');
        if (!settingsScroller) return;
        if (_gemSettingsScrollRaf) return;
        var runScroll = function () {
          _gemSettingsScrollRaf = 0;
          try {
            var hdr = document.querySelector('.agy-gem-settings-header');
            if (!hdr) return;
            var top = typeof target === 'object' && target !== settingsScroller && typeof target.scrollTop === 'number'
              ? target.scrollTop
              : findActiveSettingsScrollTop(settingsScroller);
            if (top >= 32) {
              hdr.setAttribute('data-agy-hdr-scrolled', '1');
            } else {
              hdr.removeAttribute('data-agy-hdr-scrolled');
            }
          } catch (_) {}
        };
        if (typeof requestAnimationFrame === 'function') {
          _gemSettingsScrollRaf = requestAnimationFrame(runScroll);
        } else {
          runScroll();
        }
      } catch (_) {}
    }, true);
  }

  if (!_gemTableScrollBound && typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
    _gemTableScrollBound = true;
    doc.addEventListener('scroll', function (ev) {
      try {
        var target = ev && ev.target;
        if (!target || target.nodeType !== 1 || !target.classList || !target.classList.contains('md-table-scroll')) return;
        var host = gemSafeClosest(target, '.md-table-host');
        if (host) gemRevealTableActions(host);
      } catch (_) {}
    }, true);
    doc.addEventListener('touchmove', function (ev) {
      try {
        var host = gemSafeClosest(ev && ev.target, '.md-table-host');
        if (host) gemRevealTableActions(host);
      } catch (_) {}
    }, { capture: true, passive: true });
    doc.addEventListener('click', function (ev) {
      try {
        if (!gemSafeClosest(ev && ev.target, '.md-table-host > .sticky')) return;
        var host = gemSafeClosest(ev && ev.target, '.md-table-host');
        if (host) gemRevealTableActions(host);
      } catch (_) {}
    }, true);
  }

  var _gemTitleScrollRaf = 0;
  var _gemTitleScrollTarget = null;
  doc.addEventListener('scroll', function (ev) {
    try {
      var target = ev && ev.target;
      if (!target || target.nodeType !== 1 || typeof target.getAttribute !== 'function') return;
      if (target.getAttribute('data-testid') !== 'breadcrumb-segment') return;
      _gemTitleScrollTarget = target;
      if (_gemTitleScrollRaf) return;
      var runTitleScroll = function () {
        _gemTitleScrollRaf = 0;
        var el = _gemTitleScrollTarget;
        _gemTitleScrollTarget = null;
        if (!el) return;
        try {
          var winW = (typeof window !== 'undefined' && typeof window.innerWidth === 'number') ? window.innerWidth : 0;
          if (winW > 600) {
            if (typeof el.removeAttribute === 'function') {
              el.removeAttribute('data-agy-title-scroll');
            }
            return;
          }
          updateConversationTitleScrollAttr(el);
        } catch (_) {}
      };
      if (typeof requestAnimationFrame === 'function') {
        _gemTitleScrollRaf = requestAnimationFrame(runTitleScroll);
      } else {
        runTitleScroll();
      }
    } catch (_) {}
  }, { capture: true, passive: true });

  if (!subscribed || doc.body) {
    syncGeminiDomState(doc);
  }

  // One-shot post-boot sync if React mounts .agy-sheet shortly after script evaluation
  if (!doc.querySelector('.agy-sheet')) {
    setTimeout(function () {
      try {
        if (!doc.getElementById(getGeminiIdsSafe().AURA_LAYER)) {
          syncGeminiDomState(doc);
        }
      } catch (_) {}
    }, 300);
    setTimeout(function () {
      try {
        if (!doc.getElementById(getGeminiIdsSafe().AURA_LAYER)) {
          syncGeminiDomState(doc);
        }
      } catch (_) {}
    }, 1200);
  }

  if (typeof window !== 'undefined') {
    window.__agGeminiSidebarHooks = {
      findSettingsLayoutParts: function (d) { return findSettingsLayoutParts(d || doc); },
      findRightSidebarParts: function (d) { return findRightSidebarParts(d || doc); },
      syncSettingsImmediate: function (d, opts) { return syncSettingsLayoutState(d || doc, opts); },
      suppressSettingsGhost: function (ms) {
        _gemSuppressSettingsGhostUntil = Date.now() + (typeof ms === 'number' ? ms : 400);
        _gemPendingSettingsGhost = null;
        clearSettingsCloseGhost(doc);
      },
      triggerSettingsBackdropClose: function (d) {
        var targetDoc = d || doc;
        var sp = findSettingsLayoutParts(targetDoc);
        if (!sp || !sp.drawer) return false;
        if (!gemPrefersReducedMotion()) {
          armSettingsDrawerAnimating(targetDoc, sp.shell, sp.pane, gemMotionTimeoutMs(270, 115), true);
        }
        var ghostInfo = prepareSettingsDrawerGhost(sp.drawer);
        var closeEl = sp.backdrop || sp.drawer.querySelector('button');
        if (!closeEl || typeof closeEl.click !== 'function') return false;
        var drawerRef = sp.drawer;
        var shellRef = sp.shell;
        var modalRef = sp.modalContainer;
        if (ghostInfo) {
          _gemPendingSettingsGhost = {
            drawer: drawerRef,
            shell: shellRef,
            modal: modalRef,
            ghost: ghostInfo
          };
        }
        closeEl.click();
        var finalized = false;
        var finalize = function () {
          if (finalized) return;
          if (!drawerRef.isConnected) {
            finalized = true;
            if (_gemLastSettingsDrawerOpen || _gemPendingSettingsGhost) {
              syncSettingsLayoutState(targetDoc, { fastTransition: true });
            }
          }
        };
        if (typeof Promise === 'function') {
          Promise.resolve().then(finalize);
        }
        setTimeout(finalize, 16);
        return true;
      },
      triggerRightCloseAnim: function (d) {
        var targetDoc = d || doc;
        var rp = findRightSidebarParts(targetDoc);
        if (rp && rp.host) {
          tagRightSidebarParts(rp);
          armRightCloseAnimation(targetDoc, rp.host, gemMotionTimeoutMs(380, 130), true);
        }
      },
      syncNow: function (d) { return syncGeminiDomState(d || doc); }
    };
  }

  return true;
}

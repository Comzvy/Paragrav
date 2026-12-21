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
var _gemPendingEditor = null;
var _gemClickSyncTimerA = 0;
var _gemClickSyncTimerB = 0;
var _gemSettingsGhostTimer = 0;
var _gemSettingsGhostEl = null;
var _gemPendingSettingsGhost = null;
var _gemSuppressSettingsGhostUntil = 0;
var _gemRightAnimTimer = 0;
var _gemRightAnimCleanup = null;
var _gemLeftAnimTimer = 0;
var _gemLeftAnimCleanup = null;
var _gemSettingsAnimTimer = 0;
var _gemSettingsAnimCleanup = null;
var _gemLastLeftOpen = false;
var _gemLastRightOpen = false;
var _gemLastSettingsDrawerOpen = false;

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
  STRIP_EMPTY: 'agy-gem-strip-empty'
};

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
    DRAWER_OPEN: 'agy-gem-drawer-open',
    DRAWER_PUSHING: 'agy-gem-drawer-pushing',
    DRAWER_ANIMATING: 'agy-gem-drawer-animating',
    SETTINGS_OPEN: 'agy-gem-settings-open',
    SETTINGS_CARD: 'agy-gem-settings-card',
    POPOVER_CARD: 'agy-gem-popover-card',
    TASK_AURA: 'agy-gem-task-aura',
    WAVE_ACTIVE: 'agy-gem-wave-active'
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
    return false;
  }
  _gemLastLeftOpen = drawerOpen;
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

function tagSettingsShellParts(parts) {
  if (!parts || !parts.shell) return;
  gemToggleClass(parts.shell, SIDEBAR_CLASSES.SETTINGS_SHELL, true);
  if (parts.pane) gemToggleClass(parts.pane, SIDEBAR_CLASSES.SETTINGS_PANE, true);
  if (parts.header) gemToggleClass(parts.header, SIDEBAR_CLASSES.SETTINGS_HEADER, true);
  if (parts.menuBtn) gemToggleClass(parts.menuBtn, SIDEBAR_CLASSES.SETTINGS_MENU_BTN, true);
  if (parts.modalCloseBtn) gemToggleClass(parts.modalCloseBtn, SIDEBAR_CLASSES.SETTINGS_MODAL_CLOSE, true);
  if (parts.backdrop) gemToggleClass(parts.backdrop, SIDEBAR_CLASSES.SETTINGS_BACKDROP, true);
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
      armLeftDrawerAnimating(doc, gemMotionTimeoutMs(drawerOpen ? 260 : 230, drawerOpen ? 115 : 105), false, null);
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

  // Ensure circular Settings FAB always preserves accessible name for TalkBack/uiautomator
  try {
    var settingsBtn = doc.querySelector('[data-testid="settings-button"]');
    if (settingsBtn && typeof settingsBtn.getAttribute === 'function') {
      var existingLabel = (settingsBtn.getAttribute('aria-label') || '').trim();
      if (!existingLabel) {
        var btnText = (settingsBtn.textContent || '').trim() || 'Settings';
        settingsBtn.setAttribute('aria-label', btnText);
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
        armRightCloseAnimation(doc, rightParts.host, gemMotionTimeoutMs(rightOpen ? 280 : 240, rightOpen ? 120 : 110), false, null, true);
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
      if (!gemSafeClosest(t, 'input, .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"], [data-testid="instance-selector-trigger"]') && gemSafeClosest(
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

      var sidebarTrigger = !gemSafeClosest(t, 'input, .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"], [data-testid="instance-selector-trigger"]') && gemSafeClosest(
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
      var clickedSidebarToggleOrClose = !gemSafeClosest(t, 'input, .agy-field, .agy-sc-btn, [data-agy="search-clear-btn"], [data-testid="instance-selector-trigger"]') && Boolean(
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
  }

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

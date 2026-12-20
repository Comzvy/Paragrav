/**
 * patches/ambient_theme/store.js - State persistence, native Desktop/Android
 * bridge sync, DOM attribute/CSS-token application, ambient backdrop layer
 * management, and bidirectional sync with upstream Dark Theme presets.
 */
'use strict';

var _ambientState = ambientNormalizeState(null);
var _ambientListeners = [];
var _ambientApplying = false;
var _ambientLastUpstreamPreset = null;
var _ambientUpstreamPolarity = null;
var _ambientPrevPolarity = null;
var _ambientObserver = null;
var _ambientSidecarLoadBound = false;
var _ambientScrollTrackerBound = false;
var _ambientVisibilityBound = false;
var _ambientVisibilityHandler = null;
var _ambientVisibilityDoc = null;
var _ambientRemoteTimer = null;
var _ambientRemoteInFlight = false;
var _ambientRemotePending = null;
var _ambientRemoteReqSeq = 0;
var _ambientRemotePendingReqIds = {};
var _ambientRemoteHookInstalled = false;

function ambientIsRemoteControlHost() {
  try {
    return Boolean(
      typeof window !== 'undefined' &&
      window.__APP_CONFIG__ &&
      window.__APP_CONFIG__.isRemoteControl &&
      window.AgyRemoteBridge &&
      typeof window.AgyRemoteBridge.invokeRemoteDesktopLocalAiAsync === 'function'
    );
  } catch (_) {
    return false;
  }
}

function ambientGetRemoteBridgeToken() {
  try {
    if (typeof window !== 'undefined' && window.__AG_REMOTE_BRIDGE_TOKEN__ !== undefined && window.__AG_REMOTE_BRIDGE_TOKEN__ !== null) {
      return String(window.__AG_REMOTE_BRIDGE_TOKEN__);
    }
  } catch (_) {}
  return '';
}

function ambientInstallRemoteResultHook() {
  if (_ambientRemoteHookInstalled || typeof window === 'undefined') return;
  _ambientRemoteHookInstalled = true;
  var prev = window.__onAgRemoteDesktopLocalAiResult;
  window.__onAgRemoteDesktopLocalAiResult = function (reqId, res) {
    var key = String(reqId || '');
    if (_ambientRemotePendingReqIds[key]) {
      var entry = _ambientRemotePendingReqIds[key];
      delete _ambientRemotePendingReqIds[key];
      if (entry && entry.timer) {
        try { clearTimeout(entry.timer); } catch (_) {}
      }
      _ambientRemoteInFlight = false;
      if (_ambientRemotePending) {
        var nextState = _ambientRemotePending;
        _ambientRemotePending = null;
        ambientSendRemoteDesktopSave(nextState);
      }
    }
    if (typeof prev === 'function' && prev !== window.__onAgRemoteDesktopLocalAiResult) {
      try { prev.apply(this, arguments); } catch (_) {}
    }
  };
}

function ambientSendRemoteDesktopSave(normState) {
  if (!ambientIsRemoteControlHost()) return;
  ambientInstallRemoteResultHook();
  if (_ambientRemoteInFlight) {
    _ambientRemotePending = ambientNormalizeState(normState);
    return;
  }
  _ambientRemoteInFlight = true;
  var reqId = 'amb_' + (++_ambientRemoteReqSeq) + '_' + Date.now();
  var safetyTimer = setTimeout(function () {
    if (_ambientRemotePendingReqIds[reqId]) {
      delete _ambientRemotePendingReqIds[reqId];
      _ambientRemoteInFlight = false;
      if (_ambientRemotePending) {
        var queued = _ambientRemotePending;
        _ambientRemotePending = null;
        ambientSendRemoteDesktopSave(queued);
      }
    }
  }, 15000);
  _ambientRemotePendingReqIds[reqId] = { timer: safetyTimer };
  try {
    var payload = JSON.stringify({
      action: 'setAmbientTheme',
      params: {
        enabled: Boolean(normState.enabled),
        color: String(normState.color || AMBIENT_DEFAULT_STATE.color),
        glass: String(normState.glass || AMBIENT_DEFAULT_STATE.glass),
        glow: String(normState.glow || AMBIENT_DEFAULT_STATE.glow),
        mode: String(normState.mode || AMBIENT_DEFAULT_STATE.mode),
        breathe: Boolean(normState.breathe)
      }
    });
    window.AgyRemoteBridge.invokeRemoteDesktopLocalAiAsync(
      ambientGetRemoteBridgeToken(),
      reqId,
      payload
    );
  } catch (_) {
    delete _ambientRemotePendingReqIds[reqId];
    try { clearTimeout(safetyTimer); } catch (_t) {}
    _ambientRemoteInFlight = false;
  }
}

function ambientHasQueuedRemoteSave() {
  return Boolean(_ambientRemotePending || _ambientRemoteTimer);
}

function ambientPersistToRemoteDesktop(normState, immediate) {
  if (_ambientRemoteTimer) {
    try { clearTimeout(_ambientRemoteTimer); } catch (_) {}
    _ambientRemoteTimer = null;
  }
  if (immediate) {
    ambientSendRemoteDesktopSave(normState);
    return;
  }
  _ambientRemoteTimer = setTimeout(function () {
    _ambientRemoteTimer = null;
    ambientSendRemoteDesktopSave(_ambientState);
  }, 180);
}

function ambientReadStoredState() {
  var fromNative = null;
  try {
    if (typeof window !== 'undefined' && window.__AG_AMBIENT_THEME__) {
      var rawNative = window.__AG_AMBIENT_THEME__;
      if (typeof rawNative === 'string') {
        fromNative = ambientParseDirective(rawNative) || JSON.parse(rawNative);
      } else if (typeof rawNative === 'object') {
        fromNative = rawNative;
      }
    }
  } catch (_) {
    fromNative = null;
  }

  var fromStorage = null;
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      var rawLs = window.localStorage.getItem(AMBIENT_STORAGE_KEY);
      if (rawLs) {
        fromStorage = JSON.parse(rawLs);
      }
    }
  } catch (_) {
    fromStorage = null;
  }

  // Native host state (`window.__AG_AMBIENT_THEME__`) is strictly authoritative
  // for enabled/color/glass/glow whenever present (prevents stale localStorage
  // on local or Remote origins from resurrecting Ambient Glass after it was
  // disabled natively), while preserving web-stored `mode` / `breathe` when
  // legacy native host payloads omit those optional fields.
  if (fromNative && typeof fromNative === 'object') {
    var hasNativeMode = Object.prototype.hasOwnProperty.call(fromNative, 'mode');
    var hasNativeBreathe = Object.prototype.hasOwnProperty.call(fromNative, 'breathe');
    var mergedNative = {
      enabled: fromNative.enabled,
      color: fromNative.color,
      glass: fromNative.glass,
      glow: fromNative.glow,
      mode: hasNativeMode
        ? fromNative.mode
        : (fromStorage && typeof fromStorage === 'object' ? fromStorage.mode : AMBIENT_DEFAULT_STATE.mode),
      breathe: hasNativeBreathe
        ? fromNative.breathe
        : Boolean(fromStorage && typeof fromStorage === 'object' && fromStorage.breathe)
    };
    return ambientNormalizeState(mergedNative);
  }
  if (fromStorage && typeof fromStorage === 'object') {
    return ambientNormalizeState(fromStorage);
  }
  return ambientNormalizeState(null);
}

function ambientSyncLocalStorage(state) {
  var norm = ambientNormalizeState(state);
  try {
    if (typeof window !== 'undefined') {
      window.__AG_AMBIENT_THEME__ = norm;
      if (window.localStorage) {
        window.localStorage.setItem(AMBIENT_STORAGE_KEY, JSON.stringify(norm));
      }
    }
  } catch (_) {}
  return norm;
}

function ambientPersistState(state, persistOpts) {
  var norm = ambientSyncLocalStorage(state);

  // When controlling Paragrav Desktop via Android Remote, persist directly to
  // Desktop's desktop-prefs.json (never to Android's local workspace prefs).
  if (ambientIsRemoteControlHost()) {
    var immediate = !persistOpts || persistOpts.immediate !== false;
    ambientPersistToRemoteDesktop(norm, immediate);
    return;
  }

  try {
    if (typeof window !== 'undefined' && window.Android) {
      var tok = window.__AG_NATIVE_BRIDGE_TOKEN__ || '';
      var sentDesktop = false;
      if (typeof window.Android.desktopSetPref === 'function') {
        try {
          window.Android.desktopSetPref(tok, 'ambientTheme', JSON.stringify(norm));
          sentDesktop = true;
        } catch (_) {}
      }
      if (!sentDesktop && typeof window.Android.performHapticFeedback === 'function') {
        try {
          window.Android.performHapticFeedback(tok, ambientSerializeDirective(norm));
        } catch (_) {}
      }
    }
  } catch (_) {}
}

function ensureAmbientBackdropLayer(doc, active) {
  if (!doc) return null;
  var existing = null;
  try {
    existing = doc.getElementById(AMBIENT_BG_ID);
  } catch (_) {}
  if (!active) {
    if (existing && existing.parentNode) {
      try { existing.parentNode.removeChild(existing); } catch (_) {}
    }
    return null;
  }
  if (!existing && doc.body && typeof doc.createElement === 'function') {
    try {
      existing = doc.createElement('div');
      existing.id = AMBIENT_BG_ID;
      existing.setAttribute('aria-hidden', 'true');
      existing.setAttribute('data-agy-ambient-layer', '1');
      if (doc.body.firstChild) {
        doc.body.insertBefore(existing, doc.body.firstChild);
      } else {
        doc.body.appendChild(existing);
      }
    } catch (_) {
      return null;
    }
  }
  return existing;
}

function ambientApplyCssVariables(root, state, isFast) {
  if (!root || !root.style) return;
  var s = ambientNormalizeState(state);
  var pal = ambientDerivePalette(s.color);
  var glass = AMBIENT_GLASS_LEVELS[s.glass] || AMBIENT_GLASS_LEVELS.balanced;
  var glow = AMBIENT_GLOW_LEVELS[s.glow] || AMBIENT_GLOW_LEVELS.rich;
  var fast = Boolean(isFast);

  var isLight = s.mode === 'light';
  var props = {
    '--agy-amb-color': pal.baseHex,
    '--agy-amb-rgb': pal.baseRgb,
    '--agy-amb-accent': pal.accentHex,
    '--agy-amb-accent-rgb': pal.accentRgb,
    '--agy-amb-light-accent': pal.lightAccentHex,
    '--agy-amb-light-accent-rgb': pal.lightAccentRgb,
    '--agy-amb-light-on-primary': pal.lightOnPrimary,
    '--agy-amb-deep': pal.deepHex,
    '--agy-amb-deep-rgb': pal.deepRgb,
    '--agy-amb-sticky': isLight ? pal.lightStickyHex : pal.stickyHex,
    '--agy-amb-sticky-rgb': isLight ? pal.lightStickyRgb : pal.stickyRgb,
    '--agy-amb-bloom': pal.bloomHex,
    '--agy-amb-bloom-rgb': pal.bloomRgb,
    '--agy-amb-pill-rgb': pal.pillRgb,
    '--agy-amb-on-primary': pal.onPrimary,
    '--agy-amb-card-a': String(fast ? glass.fastCardAlpha : glass.cardAlpha),
    '--agy-amb-popover-a': String(isLight ? glass.lightPopoverAlpha : (fast ? glass.fastPopoverAlpha : glass.popoverAlpha)),
    '--agy-amb-modal-a': String(isLight ? glass.lightModalAlpha : (fast ? glass.fastModalAlpha : glass.modalAlpha)),
    '--agy-amb-sidebar-a': String(fast ? glass.fastSidebarAlpha : glass.sidebarAlpha),
    '--agy-amb-composer-a': String(fast ? glass.fastComposerAlpha : glass.composerAlpha),
    '--agy-amb-pill-a': String(glass.pillAlpha),
    '--agy-amb-sheen-a': String(glass.sheenTopAlpha),
    '--agy-amb-sheen-pop-a': String(glass.sheenPopAlpha),
    '--agy-amb-blur': fast ? '0px' : (glass.blurPx + 'px'),
    '--agy-amb-popover-blur': glass.popoverBlurPx + 'px',
    '--agy-amb-overlay-blur': glass.overlayBlurPx + 'px',
    '--agy-amb-border-a': String(glass.borderAlpha),
    '--agy-amb-glow-1': String(glow.primaryAlpha),
    '--agy-amb-glow-2': String(glow.secondaryAlpha),
    '--agy-amb-glow-3': String(glow.tertiaryAlpha),
    '--agy-amb-tint-pct': glow.tintMixPct + '%'
  };

  var keys = Object.keys(props);
  for (var i = 0; i < keys.length; i++) {
    try {
      root.style.setProperty(keys[i], props[keys[i]]);
    } catch (_) {}
  }
}

function ambientClearCssVariables(root) {
  if (!root || !root.style) return;
  var keys = [
    '--agy-amb-color', '--agy-amb-rgb', '--agy-amb-accent', '--agy-amb-accent-rgb',
    '--agy-amb-light-accent', '--agy-amb-light-accent-rgb', '--agy-amb-light-on-primary',
    '--agy-amb-deep', '--agy-amb-deep-rgb', '--agy-amb-sticky', '--agy-amb-sticky-rgb',
    '--agy-amb-bloom', '--agy-amb-bloom-rgb',
    '--agy-amb-pill-rgb', '--agy-amb-on-primary',
    '--agy-amb-card-a', '--agy-amb-popover-a', '--agy-amb-modal-a',
    '--agy-amb-sidebar-a', '--agy-amb-composer-a', '--agy-amb-pill-a',
    '--agy-amb-sheen-a', '--agy-amb-sheen-pop-a',
    '--agy-amb-blur', '--agy-amb-popover-blur', '--agy-amb-overlay-blur', '--agy-amb-border-a',
    '--agy-amb-glow-1', '--agy-amb-glow-2', '--agy-amb-glow-3', '--agy-amb-tint-pct'
  ];
  for (var i = 0; i < keys.length; i++) {
    try { root.style.removeProperty(keys[i]); } catch (_) {}
  }
}

function ambientDetectDomPolarity(doc) {
  if (!doc) return 'dark';
  var body = doc.body;
  if (body && body.classList) {
    if (body.classList.contains('theme-light') || body.classList.contains('light')) return 'light';
    if (body.classList.contains('theme-dark') || body.classList.contains('dark')) return 'dark';
  }
  var root = doc.documentElement;
  if (root) {
    if (root.classList) {
      if (root.classList.contains('light')) return 'light';
      if (root.classList.contains('dark')) return 'dark';
    }
    if (root.style && root.style.colorScheme === 'light') return 'light';
  }
  return 'dark';
}

function ambientResolveFallbackPolarity() {
  if (_ambientUpstreamPolarity === 'light' || _ambientUpstreamPolarity === 'dark') {
    return _ambientUpstreamPolarity;
  }
  if (_ambientPrevPolarity === 'light' || _ambientPrevPolarity === 'dark') {
    return _ambientPrevPolarity;
  }
  try {
    if (typeof window !== 'undefined') {
      if (window.__AG_HOST_THEME__ === 'light') return 'light';
      if (window.__AG_HOST_THEME__ === 'dark') return 'dark';
      if (window.__AG_SYSTEM_THEME__ === 'light') return 'light';
      if (window.__AG_SYSTEM_THEME__ === 'dark') return 'dark';
      if (window.__AG_RESOLVED_THEME__ === 'light') return 'light';
      if (window.__AG_RESOLVED_THEME__ === 'dark') return 'dark';
    }
  } catch (_) {}
  return 'dark';
}

function ambientGetSidecarThemePayload(basePayload) {
  if (!_ambientState.enabled) {
    return basePayload || null;
  }
  var ambVars = ambientBuildSidecarCssVariables(_ambientState) || {};
  var merged = {};
  if (basePayload && basePayload.cssVariables && typeof basePayload.cssVariables === 'object') {
    var baseKeys = Object.keys(basePayload.cssVariables);
    for (var i = 0; i < baseKeys.length; i++) {
      merged[baseKeys[i]] = basePayload.cssVariables[baseKeys[i]];
    }
  }
  var ambKeys = Object.keys(ambVars);
  for (var j = 0; j < ambKeys.length; j++) {
    merged[ambKeys[j]] = ambVars[ambKeys[j]];
  }
  return {
    theme: AMBIENT_UPSTREAM_PRESET_NAME,
    themeType: _ambientState.mode === 'light' ? 'light' : 'dark',
    cssVariables: merged
  };
}

function ambientReadComputedSidecarVars(doc) {
  var out = {};
  try {
    if (!doc || !doc.documentElement || typeof getComputedStyle !== 'function') return out;
    var cs = getComputedStyle(doc.documentElement);
    var tokens = [
      '--background', '--foreground', '--primary', '--primary-foreground',
      '--secondary', '--secondary-foreground', '--muted', '--muted-foreground',
      '--placeholder', '--sidebar', '--sidebar-secondary', '--sidebar-muted',
      '--content', '--card', '--card-border', '--border', '--accent',
      '--code-foreground', '--error', '--editor-font-family'
    ];
    for (var i = 0; i < tokens.length; i++) {
      var val = cs.getPropertyValue(tokens[i]);
      if (val && val.trim()) out[tokens[i]] = val.trim();
    }
    if (!out['--accent'] && out['--primary']) out['--accent'] = out['--primary'];
    if (out['--foreground']) {
      out['--vscode-foreground'] = out['--foreground'];
      out['--vscode-icon-foreground'] = out['--foreground'];
      out['--vscode-input-foreground'] = out['--foreground'];
    }
    if (out['--background']) out['--vscode-editor-background'] = out['--background'];
    if (out['--muted-foreground']) {
      out['--vscode-descriptionForeground'] = out['--muted-foreground'];
      out['--vscode-disabledForeground'] = out['--muted-foreground'];
    }
    if (out['--border']) {
      out['--vscode-widget-border'] = out['--border'];
      out['--vscode-input-border'] = out['--border'];
    }
    if (out['--primary']) {
      out['--vscode-focusBorder'] = out['--primary'];
      out['--vscode-textLink-foreground'] = out['--primary'];
      out['--vscode-button-background'] = out['--primary'];
    }
    if (out['--primary-foreground']) out['--vscode-button-foreground'] = out['--primary-foreground'];
    if (out['--secondary']) {
      out['--vscode-button-secondaryBackground'] = out['--secondary'];
      out['--vscode-input-background'] = out['--secondary'];
    }
    if (out['--card']) {
      out['--vscode-editorWidget-background'] = out['--card'];
      out['--vscode-textCodeBlock-background'] = out['--card'];
    }
    if (out['--sidebar']) out['--vscode-editorGroupHeader-tabsBackground'] = out['--sidebar'];
  } catch (_) {}
  return out;
}

function ambientBroadcastSidecarTheme(doc, state, shouldRestore) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  var s = ambientNormalizeState(state);
  if (!s.enabled && !shouldRestore) return;
  var frames = null;
  try {
    frames = doc.querySelectorAll('iframe[data-testid="sidecar-iframe"]');
  } catch (_) {}
  if (!frames || !frames.length) return;

  var payload = null;
  if (s.enabled) {
    payload = ambientGetSidecarThemePayload({
      cssVariables: ambientReadComputedSidecarVars(doc)
    });
  } else {
    var polarity = ambientDetectDomPolarity(doc);
    payload = {
      theme: polarity === 'light' ? 'Default Light' : (_ambientLastUpstreamPreset && _ambientLastUpstreamPreset !== AMBIENT_UPSTREAM_PRESET_NAME ? _ambientLastUpstreamPreset : 'Default Dark'),
      themeType: polarity,
      cssVariables: ambientReadComputedSidecarVars(doc)
    };
  }
  if (!payload) return;

  for (var i = 0; i < frames.length; i++) {
    try {
      var cw = frames[i] && frames[i].contentWindow;
      if (cw && typeof cw.postMessage === 'function') {
        cw.postMessage({ type: 'theme-change', payload: payload }, '*');
      }
    } catch (_) {}
  }
}

function installAmbientSidecarBridge(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || _ambientSidecarLoadBound || typeof targetDoc.addEventListener !== 'function') return;
  _ambientSidecarLoadBound = true;
  try {
    targetDoc.addEventListener('load', function (ev) {
      if (!_ambientState.enabled || !ev || !ev.target) return;
      var el = ev.target;
      if (el.tagName === 'IFRAME' &&
          typeof el.getAttribute === 'function' &&
          el.getAttribute('data-testid') === 'sidecar-iframe') {
        ambientBroadcastSidecarTheme(targetDoc, _ambientState, false);
      }
    }, true);
  } catch (_) {}
}

function ambientIsSidebarStickyPinned(el, top) {
  if (!el || top <= 1) return false;
  var tid = '';
  try { tid = el.getAttribute('data-testid') || ''; } catch (_) {}
  if (tid === 'conversation-list-sidebar') return true;
  var isScrollHost = false;
  try { isScrollHost = el.getAttribute('data-sidebar-scroll-container') === 'true'; } catch (_) {}
  if (!isScrollHost) return false;
  var listEl = null;
  try {
    if (typeof el.querySelector === 'function') {
      listEl = el.querySelector('[data-testid="conversation-list-sidebar"]');
    }
  } catch (_) {}
  if (!listEl) return false;
  try {
    if (typeof el.getBoundingClientRect === 'function' && typeof listEl.getBoundingClientRect === 'function') {
      var elRect = el.getBoundingClientRect();
      var listRect = listEl.getBoundingClientRect();
      if (elRect && listRect && (elRect.height > 0 || listRect.height > 0)) {
        return listRect.top < elRect.top - 1;
      }
    }
  } catch (_) {}
  return true;
}

function ambientSyncElementScrolled(el) {
  if (!el || (typeof el.nodeType === 'number' && el.nodeType !== 1) || typeof el.getAttribute !== 'function') return;
  var tag = el.tagName;
  if (tag === 'HTML' || tag === 'BODY') return;
  var top = Number(el.scrollTop) || 0;
  var isScrolled = top > 1;
  var wasScrolled = el.getAttribute('data-agy-scrolled') === 'true';
  if (isScrolled !== wasScrolled) {
    try {
      if (isScrolled) {
        el.setAttribute('data-agy-scrolled', 'true');
      } else {
        el.removeAttribute('data-agy-scrolled');
      }
    } catch (_) {}
  }
  var isStickyPinned = ambientIsSidebarStickyPinned(el, top);
  var wasStickyPinned = el.getAttribute('data-agy-sticky-pinned') === 'true';
  if (isStickyPinned !== wasStickyPinned) {
    try {
      if (isStickyPinned) {
        el.setAttribute('data-agy-sticky-pinned', 'true');
      } else {
        el.removeAttribute('data-agy-sticky-pinned');
      }
    } catch (_) {}
  }
  var left = Number(el.scrollLeft) || 0;
  var isScrolledX = left > 1;
  var wasScrolledX = el.getAttribute('data-agy-scrolled-x') === 'true';
  if (isScrolledX !== wasScrolledX) {
    try {
      if (isScrolledX) {
        el.setAttribute('data-agy-scrolled-x', 'true');
      } else {
        el.removeAttribute('data-agy-scrolled-x');
      }
    } catch (_) {}
  }
}

function ambientSyncScrolledContainers(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  try {
    var nodes = doc.querySelectorAll(
      '[data-agy-scrolled="true"], [data-agy-scrolled-x="true"], [data-agy-sticky-pinned="true"], ' +
      '[data-sidebar-scroll-container="true"], [data-testid="conversation-list-sidebar"], ' +
      '[data-testid="settings-sidebar"] > div, ' +
      '[data-bottom-sheet-popup] .overflow-y-auto, ' +
      '.aux-drawer-popup .overflow-y-auto, .overflow-y-auto, .overflow-auto, .overflow-x-auto'
    );
    for (var i = 0; i < nodes.length; i++) {
      ambientSyncElementScrolled(nodes[i]);
    }
  } catch (_) {}
}

function ambientClearScrolledContainers(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return;
  try {
    var nodes = doc.querySelectorAll('[data-agy-scrolled], [data-agy-scrolled-x], [data-agy-sticky-pinned]');
    for (var i = 0; i < nodes.length; i++) {
      try {
        nodes[i].removeAttribute('data-agy-scrolled');
        nodes[i].removeAttribute('data-agy-scrolled-x');
        nodes[i].removeAttribute('data-agy-sticky-pinned');
      } catch (_) {}
    }
  } catch (_) {}
}

function installAmbientScrollTracker(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || _ambientScrollTrackerBound || typeof targetDoc.addEventListener !== 'function') return;
  _ambientScrollTrackerBound = true;
  var onScroll = function (ev) {
    if (!_ambientState.enabled || !ev || !ev.target) return;
    ambientSyncElementScrolled(ev.target);
  };
  try {
    targetDoc.addEventListener('scroll', onScroll, { capture: true, passive: true });
  } catch (_) {
    try {
      targetDoc.addEventListener('scroll', onScroll, true);
    } catch (_e) {}
  }
}

function ambientSyncVisibilityPaused(doc, fromVisibilityEvent) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return;
  var root = targetDoc.documentElement;
  try {
    var paused = Boolean(_ambientState.enabled && _ambientState.breathe && targetDoc.hidden);
    if (paused) {
      root.setAttribute('data-agy-ambient-paused', 'true');
    } else {
      if (fromVisibilityEvent && _ambientState.enabled && _ambientState.breathe && typeof ambientEvaluateAiWorking === 'function') {
        ambientEvaluateAiWorking(targetDoc, true);
      }
      root.removeAttribute('data-agy-ambient-paused');
    }
  } catch (_) {}
}

function ambientSyncVisibilityPauseListener(doc) {
  var targetDoc = doc || _ambientVisibilityDoc || (typeof document !== 'undefined' ? document : null);
  var shouldListen = Boolean(_ambientState.enabled && _ambientState.breathe);
  if (!shouldListen) {
    if (_ambientVisibilityBound && _ambientVisibilityHandler && _ambientVisibilityDoc &&
        typeof _ambientVisibilityDoc.removeEventListener === 'function') {
      try {
        _ambientVisibilityDoc.removeEventListener('visibilitychange', _ambientVisibilityHandler, false);
        _ambientVisibilityBound = false;
        _ambientVisibilityHandler = null;
        _ambientVisibilityDoc = null;
      } catch (_) {}
    }
    return;
  }
  if (!targetDoc || _ambientVisibilityBound || typeof targetDoc.addEventListener !== 'function') return;
  _ambientVisibilityHandler = function () {
    if (!_ambientState.enabled || !_ambientState.breathe) return;
    ambientSyncVisibilityPaused(targetDoc, true);
  };
  _ambientVisibilityDoc = targetDoc;
  _ambientVisibilityBound = true;
  try {
    targetDoc.addEventListener('visibilitychange', _ambientVisibilityHandler, false);
  } catch (_) {
    _ambientVisibilityBound = false;
    _ambientVisibilityHandler = null;
    _ambientVisibilityDoc = null;
  }
}

function installAmbientVisibilityPause(doc) {
  ambientSyncVisibilityPauseListener(doc);
}

function ambientApplyToDom(doc, state, wasEnabled) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return;

  var s = ambientNormalizeState(state);
  var root = targetDoc.documentElement;
  var body = targetDoc.body;
  var isFast = ambientIsFastGlassEnv(typeof window !== 'undefined' ? window : null, targetDoc);
  var shouldRestoreSidecars = false;

  _ambientApplying = true;
  try {
    if (s.enabled) {
      if (!wasEnabled && root.getAttribute('data-agy-ambient') !== 'true') {
        _ambientPrevPolarity = ambientDetectDomPolarity(targetDoc);
      }
      ambientApplyCssVariables(root, s, isFast);
      var isLightMode = s.mode === 'light';
      if (root.getAttribute('data-agy-ambient') !== 'true') {
        root.setAttribute('data-agy-ambient', 'true');
      }
      root.setAttribute('data-agy-ambient-mode', s.mode);
      root.setAttribute('data-agy-ambient-glass', s.glass);
      root.setAttribute('data-agy-ambient-glow', s.glow);
      if (s.breathe) {
        root.setAttribute('data-agy-ambient-breathe', 'true');
      } else {
        root.removeAttribute('data-agy-ambient-breathe');
      }
      if (isFast) {
        root.setAttribute('data-agy-ambient-fast', 'true');
      } else {
        root.removeAttribute('data-agy-ambient-fast');
      }
      root.setAttribute('data-agy-custom-theme', 'true');
      if (isLightMode) {
        root.style.colorScheme = 'light';
        root.classList.remove('dark');
        root.classList.add('light');
      } else {
        root.style.colorScheme = 'dark';
        root.classList.add('dark');
        root.classList.remove('light');
      }

      if (body) {
        if (body.getAttribute('data-agy-ambient') !== 'true') {
          body.setAttribute('data-agy-ambient', 'true');
        }
        body.setAttribute('data-agy-ambient-mode', s.mode);
        body.setAttribute('data-agy-ambient-glass', s.glass);
        body.setAttribute('data-agy-ambient-glow', s.glow);
        if (s.breathe) {
          body.setAttribute('data-agy-ambient-breathe', 'true');
        } else {
          body.removeAttribute('data-agy-ambient-breathe');
        }
        if (isFast) {
          body.setAttribute('data-agy-ambient-fast', 'true');
        } else {
          body.removeAttribute('data-agy-ambient-fast');
        }
        body.setAttribute('data-agy-custom-theme', 'true');
        if (isLightMode) {
          body.classList.remove('dark', 'theme-dark');
          body.classList.add('light', 'theme-light');
        } else {
          body.classList.add('dark', 'theme-dark');
          body.classList.remove('light', 'theme-light');
        }
      }
      ensureAmbientBackdropLayer(targetDoc, true);
      ambientSyncVisibilityPauseListener(targetDoc);
      ambientSyncVisibilityPaused(targetDoc, false);
      if (typeof ambientSyncAiActivityTracker === 'function') {
        ambientSyncAiActivityTracker(targetDoc);
      }
      ambientSyncScrolledContainers(targetDoc);
    } else {
      var hadAmbientAttr = root.getAttribute('data-agy-ambient') === 'true';
      shouldRestoreSidecars = Boolean(wasEnabled || hadAmbientAttr);
      root.removeAttribute('data-agy-ambient');
      root.removeAttribute('data-agy-ambient-mode');
      root.removeAttribute('data-agy-ambient-glass');
      root.removeAttribute('data-agy-ambient-glow');
      root.removeAttribute('data-agy-ambient-breathe');
      root.removeAttribute('data-agy-ambient-paused');
      root.removeAttribute('data-agy-ai-working');
      root.removeAttribute('data-agy-ambient-fast');
      ambientClearCssVariables(root);

      if (body) {
        body.removeAttribute('data-agy-ambient');
        body.removeAttribute('data-agy-ambient-mode');
        body.removeAttribute('data-agy-ambient-glass');
        body.removeAttribute('data-agy-ambient-glow');
        body.removeAttribute('data-agy-ambient-breathe');
        body.removeAttribute('data-agy-ambient-fast');
      }
      ensureAmbientBackdropLayer(targetDoc, false);
      ambientSyncVisibilityPauseListener(targetDoc);
      if (typeof ambientStopAiActivityTracker === 'function') {
        ambientStopAiActivityTracker(targetDoc);
      }
      ambientClearScrolledContainers(targetDoc);

      if (wasEnabled || hadAmbientAttr) {
        var restorePolarity = ambientResolveFallbackPolarity();
        if (restorePolarity === 'light') {
          root.style.colorScheme = 'light';
          root.classList.remove('dark');
          root.classList.add('light');
          if (body) {
            body.classList.remove('dark', 'theme-dark');
            body.classList.add('theme-light');
          }
        } else {
          root.style.colorScheme = 'dark';
          root.classList.remove('light');
          root.classList.add('dark');
          if (body) {
            body.classList.remove('light', 'theme-light');
            body.classList.add('dark', 'theme-dark');
          }
        }
      }

      // Re-sync gemini custom theme detector & host theme cleanly after disabling.
      try {
        if (typeof window !== 'undefined' && window.__agGeminiUi && typeof window.__agGeminiUi.syncCustomTheme === 'function') {
          window.__agGeminiUi.syncCustomTheme(targetDoc);
        }
      } catch (_) {}
    }
  } finally {
    _ambientApplying = false;
  }

  // Push live theme tokens into Swarm Board & MCP App sidecar iframes.
  ambientBroadcastSidecarTheme(targetDoc, s, shouldRestoreSidecars);

  // Keep native status/nav bars & DWM titlebar synced with visual dark polarity.
  try {
    if (typeof window !== 'undefined' && window.__agThemeSync && typeof window.__agThemeSync.sync === 'function') {
      window.__agThemeSync.sync();
    }
  } catch (_) {}
}

function ambientNotifyListeners(state) {
  var snap = ambientNormalizeState(state);
  var list = _ambientListeners.slice();
  for (var i = 0; i < list.length; i++) {
    try { list[i](snap); } catch (_) {}
  }
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof window.CustomEvent === 'function') {
      window.dispatchEvent(new window.CustomEvent('paragrav:ambient-theme-changed', {
        detail: snap
      }));
    }
  } catch (_) {}
}

function ambientSetState(patch, opts) {
  var prev = _ambientState;
  var merged = ambientNormalizeState({
    enabled: patch && Object.prototype.hasOwnProperty.call(patch, 'enabled') ? patch.enabled : prev.enabled,
    color: patch && Object.prototype.hasOwnProperty.call(patch, 'color') ? patch.color : prev.color,
    glass: patch && Object.prototype.hasOwnProperty.call(patch, 'glass') ? patch.glass : prev.glass,
    glow: patch && Object.prototype.hasOwnProperty.call(patch, 'glow') ? patch.glow : prev.glow,
    mode: patch && Object.prototype.hasOwnProperty.call(patch, 'mode') ? patch.mode : prev.mode,
    breathe: patch && Object.prototype.hasOwnProperty.call(patch, 'breathe') ? patch.breathe : prev.breathe
  });

  var enabledChanged = merged.enabled !== prev.enabled;
  var colorChanged = merged.color !== prev.color;
  var glassChanged = merged.glass !== prev.glass;
  var glowChanged = merged.glow !== prev.glow;
  var modeChanged = merged.mode !== prev.mode;
  var breatheChanged = merged.breathe !== prev.breathe;
  var changed = enabledChanged || colorChanged || glassChanged || glowChanged || modeChanged || breatheChanged;
  var colorOnlyDrag = colorChanged && !enabledChanged && !glassChanged && !glowChanged && !modeChanged && !breatheChanged && !(opts && opts.immediate === true);

  _ambientState = merged;
  if (!opts || opts.persist !== false) {
    ambientPersistState(merged, { immediate: !colorOnlyDrag });
  }
  ambientApplyToDom(typeof document !== 'undefined' ? document : null, merged, prev.enabled);

  if (changed || (opts && opts.forceNotify)) {
    ambientNotifyListeners(merged);
  }
  return ambientNormalizeState(merged);
}

function ambientGetState() {
  return ambientNormalizeState(_ambientState);
}

function ambientSubscribe(fn) {
  if (typeof fn !== 'function') return function () {};
  if (_ambientListeners.indexOf(fn) === -1) {
    _ambientListeners.push(fn);
  }
  return function () {
    var idx = _ambientListeners.indexOf(fn);
    if (idx !== -1) _ambientListeners.splice(idx, 1);
  };
}

/**
 * Called by patched upstream `n0c(...)` whenever main.js applies a theme mode
 * and preset. Keeps Dark Theme -> Preset: "Ambient Glass" tightly coupled with
 * our Ambient Glass state without fighting user toggles from the Appearance card.
 */
function ambientOnUpstreamThemeApplied(modeKey, presetName, seeds) {
  var name = typeof presetName === 'string' ? presetName.trim() : '';
  var prevPreset = _ambientLastUpstreamPreset;
  _ambientLastUpstreamPreset = name;
  if (modeKey === 'light' || modeKey === 'dark') {
    _ambientUpstreamPolarity = modeKey;
  }

  if (modeKey === 'dark') {
    if (name === AMBIENT_UPSTREAM_PRESET_NAME) {
      var nextPatch = { enabled: true };
      if (seeds && typeof seeds.primary === 'string' && seeds.primary.trim()) {
        // Only sync custom accent from Dark Theme Accent picker when user modified
        // it away from the stock preset accent (#4F7CFF).
        var normPrimary = ambientNormalizeHex(seeds.primary, '');
        if (normPrimary && normPrimary !== '#4F7CFF' && prevPreset === AMBIENT_UPSTREAM_PRESET_NAME) {
          nextPatch.color = normPrimary;
        }
      }
      ambientSetState(nextPatch);
      return;
    }
    // User explicitly switched away from "Ambient Glass" to another Dark preset
    // (Default Dark, Dracula, Tokyo Night, Nord, etc.) -> disable Ambient Glass.
    if (prevPreset === AMBIENT_UPSTREAM_PRESET_NAME && _ambientState.enabled) {
      ambientSetState({ enabled: false });
      return;
    }
  }

  // If Ambient Glass is currently enabled, re-assert dark obsidian + attributes
  // after main.js finishes mutating body classes/styles.
  if (_ambientState.enabled) {
    ambientApplyToDom(typeof document !== 'undefined' ? document : null, _ambientState);
  }
}

/**
 * Called when the user explicitly clicks Light (2), Dark (3), or System (1) in
 * Settings -> Appearance -> Theme. Clicking Light cleanly turns off Ambient
 * Glass so the user can return to Light mode with one tap.
 */
function ambientOnUpstreamThemeModeSelected(themeModeEnum) {
  if (themeModeEnum === 2 && _ambientState.enabled) {
    ambientSetState({ enabled: false });
  }
}

function installAmbientDomGuard(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement || typeof MutationObserver !== 'function') return;
  if (_ambientObserver) return;

  _ambientObserver = new MutationObserver(function () {
    if (_ambientApplying || !_ambientState.enabled) return;
    var root = targetDoc.documentElement;
    var body = targetDoc.body;
    var wantLight = _ambientState.mode === 'light';
    var polarityMismatch = wantLight
      ? (!root.classList.contains('light') || root.classList.contains('dark') ||
         (body && (!body.classList.contains('theme-light') || body.classList.contains('dark') || body.classList.contains('theme-dark'))))
      : (!root.classList.contains('dark') || root.classList.contains('light') ||
         (body && (!body.classList.contains('dark') || body.classList.contains('theme-light'))));
    var needsReassert =
      root.getAttribute('data-agy-ambient') !== 'true' ||
      root.getAttribute('data-agy-ambient-mode') !== _ambientState.mode ||
      polarityMismatch ||
      (body && body.getAttribute('data-agy-ambient') !== 'true') ||
      (body && body.getAttribute('data-agy-ambient-mode') !== _ambientState.mode) ||
      (body && !targetDoc.getElementById(AMBIENT_BG_ID));
    if (needsReassert) {
      ambientApplyToDom(targetDoc, _ambientState);
    }
  });

  try {
    _ambientObserver.observe(targetDoc.documentElement, {
      attributes: true,
      attributeFilter: ['class', 'data-agy-ambient', 'data-agy-ambient-mode', 'data-agy-custom-theme', 'style']
    });
    if (targetDoc.body) {
      _ambientObserver.observe(targetDoc.body, {
        attributes: true,
        attributeFilter: ['class', 'data-agy-ambient', 'data-agy-ambient-mode']
      });
    }
  } catch (_) {}
}

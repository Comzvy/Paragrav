/**
 * patches/ambient_theme/public-api.js - Entrypoint and public API for the
 * Ambient Glass Custom Theme bundle (`patches/ambient_theme.js`).
 */
'use strict';

function initAmbientTheme() {
  var global = typeof window !== 'undefined' ? window : null;
  var doc = typeof document !== 'undefined' ? document : null;
  if (!global) return null;

  if ((typeof AMBIENT_ALREADY_INSTALLED !== 'undefined' && AMBIENT_ALREADY_INSTALLED) ||
      (global.__agAmbientTheme && global.__agAmbientTheme.__installed)) {
    return global.__agAmbientTheme || null;
  }

  var hadNativeSeed = Boolean(global.__AG_AMBIENT_THEME__);
  _ambientState = ambientReadStoredState();
  if (hadNativeSeed) {
    ambientSyncLocalStorage(_ambientState);
  }

  // Hydrate persisted Lite Motion / Performance Mode when ambient_theme.js runs
  // standalone (e.g. Windows Desktop or tests where gemini_ui.js is not mounted).
  if (typeof global.__agLiteMotionEnabled !== 'function' ||
      typeof global.__agSetLiteMotionEnabled !== 'function') {
    var initialLite = ambientReadLiteMotion(doc);
    global.__AG_LITE_MOTION__ = initialLite;
    if (doc && doc.documentElement) {
      try {
        if (initialLite) {
          doc.documentElement.setAttribute(AMBIENT_LITE_PERF_ATTR, AMBIENT_LITE_PERF_VALUE);
        } else if (doc.documentElement.getAttribute(AMBIENT_LITE_PERF_ATTR) !== null) {
          doc.documentElement.removeAttribute(AMBIENT_LITE_PERF_ATTR);
        }
      } catch (_) {}
    }
    if (typeof global.__agLiteMotionEnabled !== 'function') {
      var fallbackGetter = function () {
        return ambientReadLiteMotion(doc);
      };
      fallbackGetter.__ambientFallback = true;
      global.__agLiteMotionEnabled = fallbackGetter;
    }
    if (typeof global.__agSetLiteMotionEnabled !== 'function') {
      var fallbackSetter = function (enabled, opts) {
        return ambientWriteLiteMotion(enabled, doc, opts);
      };
      fallbackSetter.__ambientFallback = true;
      global.__agSetLiteMotionEnabled = fallbackSetter;
    }
  }

  if (doc && (doc.head || doc.documentElement)) {
    installAmbientThemeStyles(doc);
    installAmbientScrollTracker(doc);
    installAmbientVisibilityPause(doc);
    if (_ambientState.enabled) {
      ambientApplyToDom(doc, _ambientState);
    }
  }

  function onBodyReady() {
    installAmbientThemeStyles(doc);
    ambientApplyToDom(doc, _ambientState);
    installAmbientDomGuard(doc);
    installAmbientSidecarBridge(doc);
    installAmbientScrollTracker(doc);
    installAmbientVisibilityPause(doc);
    installAmbientSettingsObserver(doc);
  }

  if (doc) {
    if (doc.body) {
      onBodyReady();
    } else if (typeof doc.addEventListener === 'function') {
      doc.addEventListener('DOMContentLoaded', onBodyReady, { once: true });
    }
  }

  // Sync changes across same-origin tabs / frames (e.g. sidecar windows).
  if (typeof global.addEventListener === 'function') {
    global.addEventListener('storage', function (ev) {
      if (!ev) return;
      if (ev.key === AMBIENT_STORAGE_KEY) {
        try {
          var parsed = ev.newValue ? JSON.parse(ev.newValue) : null;
          ambientSetState(ambientNormalizeState(parsed), { persist: false });
        } catch (_) {}
      } else if (ev.key === AMBIENT_LITE_STORAGE_KEY &&
                 global.__agSetLiteMotionEnabled &&
                 global.__agSetLiteMotionEnabled.__ambientFallback) {
        var parsedLite = ambientParseLiteBool(ev.newValue);
        ambientWriteLiteMotion(parsedLite === true, doc, { persist: false });
      }
    }, false);
    global.addEventListener(AMBIENT_LITE_EVENT_NAME, function () {
      if (typeof ambientSyncAiActivityTracker === 'function') {
        ambientSyncAiActivityTracker(doc);
      }
    }, false);
  }

  var api = {
    __installed: true,
    version: '1.0.0',
    UPSTREAM_PRESET_NAME: AMBIENT_UPSTREAM_PRESET_NAME,
    STORAGE_KEY: AMBIENT_STORAGE_KEY,
    DEFAULT_STATE: ambientNormalizeState(AMBIENT_DEFAULT_STATE),
    PRESETS: AMBIENT_PRESETS.slice(),
    GLASS_LEVELS: Object.keys(AMBIENT_GLASS_LEVELS),
    GLOW_LEVELS: Object.keys(AMBIENT_GLOW_LEVELS),
    MODES: AMBIENT_MODES.slice(),
    getState: ambientGetState,
    setState: ambientSetState,
    setEnabled: function (enabled) {
      return ambientSetState({ enabled: Boolean(enabled) });
    },
    setColor: function (hex) {
      return ambientSetState({ color: hex });
    },
    setGlass: function (glass) {
      return ambientSetState({ glass: glass });
    },
    setGlow: function (glow) {
      return ambientSetState({ glow: glow });
    },
    setMode: function (mode) {
      return ambientSetState({ mode: mode });
    },
    setBreathe: function (breathe) {
      return ambientSetState({ breathe: Boolean(breathe) });
    },
    reset: function () {
      return ambientSetState({
        color: AMBIENT_DEFAULT_STATE.color,
        glass: AMBIENT_DEFAULT_STATE.glass,
        glow: AMBIENT_DEFAULT_STATE.glow,
        mode: AMBIENT_DEFAULT_STATE.mode,
        breathe: AMBIENT_DEFAULT_STATE.breathe
      });
    },
    subscribe: ambientSubscribe,
    normalizeConfig: ambientNormalizeState,
    normalizeHex: ambientNormalizeHex,
    derivePalette: ambientDerivePalette,
    serializeDirective: ambientSerializeDirective,
    parseDirective: ambientParseDirective,
    isFastGlass: function () {
      return ambientIsFastGlassEnv(global, doc);
    },
    getTerminalTheme: function () {
      return ambientBuildTerminalTheme(_ambientState);
    },
    getSidecarThemePayload: ambientGetSidecarThemePayload,
    onUpstreamThemeApplied: ambientOnUpstreamThemeApplied,
    onUpstreamThemeModeSelected: ambientOnUpstreamThemeModeSelected,
    applyHostUpdate: function (raw) {
      if (ambientIsRemoteControlHost() && ambientHasQueuedRemoteSave()) {
        return ambientGetState();
      }
      var parsed = typeof raw === 'string'
        ? (ambientParseDirective(raw) || (function () { try { return JSON.parse(raw); } catch (_) { return null; } })())
        : raw;
      if (!parsed || typeof parsed !== 'object') return ambientGetState();
      var patch = {
        enabled: parsed.enabled,
        color: parsed.color,
        glass: parsed.glass,
        glow: parsed.glow
      };
      if (Object.prototype.hasOwnProperty.call(parsed, 'mode')) {
        patch.mode = parsed.mode;
      }
      if (Object.prototype.hasOwnProperty.call(parsed, 'breathe')) {
        patch.breathe = parsed.breathe;
      }
      var next = ambientSetState(patch, { persist: false });
      ambientSyncLocalStorage(next);
      return next;
    },
    mountSettingsCard: ambientMountSettingsCard,
    isLiteMotion: function () {
      return ambientReadLiteMotion(doc);
    },
    setLiteMotion: function (enabled, opts) {
      return ambientWriteLiteMotion(enabled, doc, opts);
    },
    _onLiteMotionChanged: function () {
      if (typeof ambientSyncAiActivityTracker === 'function') {
        ambientSyncAiActivityTracker(doc);
      }
      if (doc) {
        var perfEl = doc.getElementById(AMBIENT_PERF_CARD_ID);
        if (perfEl) ambientUpdatePerfCardUi(perfEl, doc);
      }
    },
    isAiWorking: function () {
      return typeof ambientIsAiWorking === 'function' ? ambientIsAiWorking() : false;
    },
    refreshAiActivity: function (immediateIdle) {
      return typeof ambientEvaluateAiWorking === 'function' ? ambientEvaluateAiWorking(doc, immediateIdle === true) : false;
    },
    probe: function () {
      var s = ambientGetState();
      var root = doc && doc.documentElement;
      var breatheAttr = Boolean(root && root.getAttribute('data-agy-ambient-breathe') === 'true');
      var aiWorkingAttr = Boolean(root && root.getAttribute(AMBIENT_AI_WORKING_ATTR) === 'true');
      var pausedAttr = Boolean(root && root.getAttribute('data-agy-ambient-paused') === 'true');
      var litePerfAttr = Boolean(root && root.getAttribute(AMBIENT_LITE_PERF_ATTR) === AMBIENT_LITE_PERF_VALUE);
      return {
        installed: true,
        enabled: s.enabled,
        color: s.color,
        glass: s.glass,
        glow: s.glow,
        mode: s.mode,
        breathe: s.breathe,
        liteMotion: litePerfAttr,
        fastGlass: Boolean(root && root.getAttribute('data-agy-ambient-fast') === 'true'),
        domActive: Boolean(root && root.getAttribute('data-agy-ambient') === 'true'),
        domMode: (root && root.getAttribute('data-agy-ambient-mode')) || null,
        breathingActive: breatheAttr,
        aiWorking: aiWorkingAttr,
        breathingAnimating: Boolean(s.enabled && breatheAttr && aiWorkingAttr && !pausedAttr && !litePerfAttr),
        aiObserverAttached: Boolean(_ambientAiObserver),
        backdropMounted: Boolean(doc && doc.getElementById(AMBIENT_BG_ID)),
        styleMounted: Boolean(doc && doc.getElementById(AMBIENT_STYLE_ID))
      };
    }
  };

  global.__agAmbientTheme = api;
  global.__agAmbientThemeInstalled = true;

  // Listen for live host-pushed Ambient Theme updates (e.g. Desktop WebView2 or
  // LAN Remote SSE receiving a remote Ambient Theme save from Android).
  var prevAmbientCb = global.__onAgAmbientThemeChanged;
  global.__onAgAmbientThemeChanged = function (raw) {
    try { api.applyHostUpdate(raw); } catch (_) {}
    if (typeof prevAmbientCb === 'function' && prevAmbientCb !== global.__onAgAmbientThemeChanged) {
      try { prevAmbientCb.apply(this, arguments); } catch (_) {}
    }
  };

  return api;
}

initAmbientTheme();

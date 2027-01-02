// Fast theme bootstrap. Runs before the app bundle so the first paint already
// uses the host-selected color scheme, and shims matchMedia('(prefers-color-scheme: ...)')
// to query the native Android system theme directly (Android WebView's built-in
// prefers-color-scheme media query does not track OS dark mode on targetSdk 28).
(function () {
  'use strict';

  function getSystemDark() {
    if (typeof window !== 'undefined') {
      if (window.Android && typeof window.Android.getSystemTheme === 'function') {
        try {
          var st = window.Android.getSystemTheme();
          if (st === 'dark' || st === 'light') return st === 'dark';
        } catch (e) {}
      }
      if (window.__AG_SYSTEM_THEME__ === 'dark' || window.__AG_SYSTEM_THEME__ === 'light') {
        return window.__AG_SYSTEM_THEME__ === 'dark';
      }
      if (window.Android && typeof window.Android.getTheme === 'function') {
        try {
          var t = window.Android.getTheme();
          if (t === 'dark' || t === 'light') return t === 'dark';
        } catch (e) {}
      }
      if (window.__AG_RESOLVED_THEME__ === 'dark' || window.__AG_RESOLVED_THEME__ === 'light') {
        return window.__AG_RESOLVED_THEME__ === 'dark';
      }
    }
    return false;
  }

  // Shim prefers-color-scheme media queries so main.js (TY / eAc) and
  // theme_sync observe real Android OS night-mode state and live transitions.
  var systemListeners = [];
  var origMatchMedia = window.matchMedia ? window.matchMedia.bind(window) : null;

  function removeListenerEntry(entry) {
    var idx = systemListeners.indexOf(entry);
    if (idx !== -1) systemListeners.splice(idx, 1);
  }

  function findListenerEntry(mql, cb) {
    for (var i = 0; i < systemListeners.length; i++) {
      var entry = systemListeners[i];
      if (!entry.isOnchange && entry.mql === mql && entry.cb === cb) {
        return i;
      }
    }
    return -1;
  }

  function makeSchemeMql(query, wantsDark) {
    var mediaStr = String(query || '');
    var onchangeHandler = null;
    var onchangeEntry = null;
    var mql = {
      media: mediaStr,
      get matches() {
        var dark = getSystemDark();
        return wantsDark ? dark : !dark;
      },
      get onchange() {
        return onchangeHandler;
      },
      set onchange(fn) {
        if (onchangeEntry) {
          removeListenerEntry(onchangeEntry);
          onchangeEntry = null;
        }
        onchangeHandler = typeof fn === 'function' ? fn : null;
        if (onchangeHandler) {
          onchangeEntry = {
            mql: mql,
            wantsDark: wantsDark,
            cb: onchangeHandler,
            isOnchange: true
          };
          systemListeners.push(onchangeEntry);
        }
      },
      addListener: function (cb) {
        if (typeof cb === 'function' && findListenerEntry(mql, cb) === -1) {
          systemListeners.push({
            mql: mql,
            wantsDark: wantsDark,
            cb: cb,
            isOnchange: false
          });
        }
      },
      removeListener: function (cb) {
        var idx = findListenerEntry(mql, cb);
        if (idx !== -1) systemListeners.splice(idx, 1);
      },
      addEventListener: function (type, cb) {
        if (type === 'change') mql.addListener(cb);
      },
      removeEventListener: function (type, cb) {
        if (type === 'change') mql.removeListener(cb);
      },
      dispatchEvent: function () { return true; }
    };
    return mql;
  }

  window.matchMedia = function (query) {
    var q = String(query || '').toLowerCase();
    if (q.indexOf('prefers-color-scheme') !== -1) {
      if (q.indexOf('dark') !== -1) {
        return makeSchemeMql(query, true);
      }
      if (q.indexOf('light') !== -1) {
        return makeSchemeMql(query, false);
      }
    }
    if (origMatchMedia) {
      return origMatchMedia(query);
    }
    return {
      media: String(query || ''),
      matches: false,
      onchange: null,
      addListener: function () {},
      removeListener: function () {},
      addEventListener: function () {},
      removeEventListener: function () {},
      dispatchEvent: function () { return true; }
    };
  };

  window.__agOnSystemThemeChanged = function () {
    var dark = getSystemDark();
    var snapshot = systemListeners.slice();
    for (var i = 0; i < snapshot.length; i++) {
      var entry = snapshot[i];
      if (systemListeners.indexOf(entry) === -1) continue;
      var matches = entry.wantsDark ? dark : !dark;
      var ev = {
        type: 'change',
        matches: matches,
        media: entry.mql.media,
        target: entry.mql,
        currentTarget: entry.mql
      };
      try {
        entry.cb.call(entry.mql, ev);
      } catch (e) {}
    }
    if (window.__agThemeSync && typeof window.__agThemeSync.sync === 'function') {
      try {
        window.__agThemeSync.sync();
      } catch (e) {}
    }
  };

  var theme = 'system';
  try {
    var params = new URLSearchParams(window.location.search);
    theme = params.get('hostTheme') || window.__AG_HOST_THEME__ || 'system';
  } catch (e) {
    theme = window.__AG_HOST_THEME__ || 'system';
  }
  if (theme === 'system') {
    theme = getSystemDark() ? 'dark' : 'light';
  } else {
    theme = theme === 'light' ? 'light' : 'dark';
  }

  // Pre-paint Ambient Glass custom theme detection so cold start renders the
  // deep obsidian canvas + radial ambient glow immediately with zero flash.
  var ambientState = null;
  try {
    var parseHex = function (raw) {
      if (typeof raw !== 'string') return '#264AD9';
      var s = raw.trim();
      if (s.charAt(0) === '#') s = s.slice(1);
      if (/^[0-9a-fA-F]{3}$/.test(s)) {
        s = s.charAt(0) + s.charAt(0) + s.charAt(1) + s.charAt(1) + s.charAt(2) + s.charAt(2);
      }
      return /^[0-9a-fA-F]{6}$/.test(s) ? ('#' + s.toUpperCase()) : '#264AD9';
    };
    var parseAmbient = function (raw) {
      if (!raw) return null;
      if (typeof raw === 'string') {
        var t = raw.trim();
        if (t.indexOf('__pref:ambient_theme=') === 0) {
          var p = t.slice('__pref:ambient_theme='.length).split('|');
          var f = (p[0] || '').trim().toLowerCase();
          if (f !== '0' && f !== '1' && f !== 'true' && f !== 'false') return null;
          var m = (p[4] || '').trim().toLowerCase();
          var br = (p[5] || '').trim().toLowerCase();
          return {
            enabled: f === '1' || f === 'true',
            color: parseHex(p[1]),
            glass: (p[2] === 'subtle' || p[2] === 'crystal') ? p[2] : 'balanced',
            glow: (p[3] === 'soft' || p[3] === 'vivid') ? p[3] : 'rich',
            mode: m === 'light' ? 'light' : 'dark',
            breathe: br === '1' || br === 'true'
          };
        }
        return JSON.parse(t);
      }
      if (typeof raw === 'object') return raw;
      return null;
    };
    var nativeAmb = parseAmbient(window.__AG_AMBIENT_THEME__);
    var storedAmb = null;
    try {
      if (window.localStorage) {
        storedAmb = parseAmbient(window.localStorage.getItem('paragrav.ambientTheme.v1'));
      }
    } catch (e) {}
    if (nativeAmb && typeof nativeAmb === 'object') {
      // Native host state is strictly authoritative for enabled/color/glass/glow
      // (prevents stale localStorage from resurrecting disabled Ambient Glass),
      // while preserving web-stored `mode` / `breathe` if omitted by legacy payload.
      ambientState = {
        enabled: nativeAmb.enabled,
        color: nativeAmb.color,
        glass: nativeAmb.glass,
        glow: nativeAmb.glow,
        mode: Object.prototype.hasOwnProperty.call(nativeAmb, 'mode')
          ? (String(nativeAmb.mode || '').toLowerCase() === 'light' ? 'light' : 'dark')
          : (storedAmb && typeof storedAmb === 'object' && String(storedAmb.mode || '').toLowerCase() === 'light' ? 'light' : 'dark'),
        breathe: Object.prototype.hasOwnProperty.call(nativeAmb, 'breathe')
          ? Boolean(nativeAmb.breathe)
          : Boolean(storedAmb && typeof storedAmb === 'object' && storedAmb.breathe)
      };
    } else if (storedAmb && typeof storedAmb === 'object') {
      ambientState = storedAmb;
    }
    if (ambientState && ambientState.enabled) {
      var hex = parseHex(ambientState.color);
      var r = parseInt(hex.slice(1, 3), 16);
      var g = parseInt(hex.slice(3, 5), 16);
      var b = parseInt(hex.slice(5, 7), 16);
      var glass = (ambientState.glass === 'subtle' || ambientState.glass === 'crystal') ? ambientState.glass : 'balanced';
      var glow = (ambientState.glow === 'soft' || ambientState.glow === 'vivid') ? ambientState.glow : 'rich';
      var ambMode = String(ambientState.mode || '').toLowerCase() === 'light' ? 'light' : 'dark';
      var root = document.documentElement;
      var isDesktopHost = root.getAttribute('data-agy-desktop-platform') === 'windows' ||
        Boolean(window.Android && typeof window.Android.desktopSetPref === 'function');
      var isFastGlass = !isDesktopHost && (
        Boolean(window.Android) ||
        Boolean(origMatchMedia && (origMatchMedia('(hover: none)').matches || origMatchMedia('(pointer: coarse)').matches)) ||
        (typeof window.innerWidth === 'number' && window.innerWidth > 0 && window.innerWidth <= 768)
      );
      root.setAttribute('data-agy-ambient', 'true');
      root.setAttribute('data-agy-ambient-mode', ambMode);
      root.setAttribute('data-agy-ambient-glass', glass);
      root.setAttribute('data-agy-ambient-glow', glow);
      if (ambientState.breathe) {
        root.setAttribute('data-agy-ambient-breathe', 'true');
      }
      if (isFastGlass) {
        root.setAttribute('data-agy-ambient-fast', 'true');
      }
      root.setAttribute('data-agy-custom-theme', 'true');
      root.style.setProperty('--agy-amb-color', hex);
      root.style.setProperty('--agy-amb-rgb', r + ', ' + g + ', ' + b);
      root.style.setProperty('--agy-amb-deep-rgb', Math.round(6 * 0.8 + r * 0.2) + ', ' + Math.round(9 * 0.8 + g * 0.2) + ', ' + Math.round(18 * 0.8 + b * 0.2));
      root.style.setProperty('--agy-amb-bloom-rgb', Math.round(r * 0.72 + 12 * 0.28) + ', ' + Math.round(g * 0.72 + 18 * 0.28) + ', ' + Math.round(b * 0.72 + 40 * 0.28));
      theme = ambMode;
    }
  } catch (e) {}

  document.documentElement.style.colorScheme = theme;
  document.documentElement.classList.remove('dark', 'light');
  document.documentElement.classList.add(theme);

  // Pre-paint Bar Position hydration (top / bottom) so cold start has zero layout flash.
  try {
    var barPos = window.localStorage ? window.localStorage.getItem('paragrav.barPosition') : null;
    if (typeof barPos === 'string' && barPos.trim().toLowerCase() === 'bottom') {
      document.documentElement.setAttribute('data-agy-bar-pos', 'bottom');
    } else if (document.documentElement.getAttribute) {
      var existingBarPos = document.documentElement.getAttribute('data-agy-bar-pos');
      if (existingBarPos === 'bottom' && barPos !== null) {
        document.documentElement.removeAttribute('data-agy-bar-pos');
      }
    }
  } catch (e) {}
})();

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

  document.documentElement.style.colorScheme = theme;
  document.documentElement.classList.remove('dark', 'light');
  document.documentElement.classList.add(theme);
})();

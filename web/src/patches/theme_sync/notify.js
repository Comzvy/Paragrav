/**
 * patches/theme_sync/notify.js - apply DOM theme immediately & push to native host.
 */
function applyDomTheme(theme) {
  if (theme !== 'dark' && theme !== 'light') return;
  try {
    var root = doc && doc.documentElement;
    if (!root) return;
    var isDark = (theme === 'dark');
    var needsClass = root.classList.contains('dark') !== isDark
      || root.classList.contains('light') === isDark;
    var needsScheme = root.style.colorScheme !== theme;
    if (!needsClass && !needsScheme && state.lastDom === theme) return;
    state.applyingDomTheme = true;
    try {
      if (needsClass) {
        root.classList.toggle('dark', isDark);
        root.classList.toggle('light', !isDark);
      }
      if (needsScheme) {
        root.style.colorScheme = theme;
      }
      state.lastDom = theme;
    } finally {
      state.applyingDomTheme = false;
    }
  } catch (e) {
    state.applyingDomTheme = false;
  }
}

function getNativeTheme() {
  try {
    if (window.Android && typeof window.Android.getTheme === 'function') {
      var t = window.Android.getTheme();
      if (t === 'dark' || t === 'light') return t;
    }
  } catch (e) { /* ignore */ }
  return null;
}

function isSettlingSystemChange() {
  if (!state.systemSettleUntil) return false;
  var now = typeof Date.now === 'function' ? Date.now() : 0;
  return now > 0 && now < state.systemSettleUntil;
}

function pushNativeTheme(theme, allowMismatchResync) {
  // Do not push speculative fallback themes to native before the Web UI has
  // painted an explicit DOM theme class (body.theme-light/theme-dark) or
  // Ambient Glass attribute.
  if (!hasExplicitDomTheme()) return theme;

  var nativeDisagrees = false;
  if (allowMismatchResync && !isAmbientActive() && !isSettlingSystemChange()) {
    var nativeTheme = getNativeTheme();
    if (nativeTheme && nativeTheme !== theme) {
      nativeDisagrees = true;
    }
  }

  if (theme === state.last && !nativeDisagrees) return theme;
  state.last = theme;
  state.notifications++;
  try {
    if (window.Android) {
      state.hasAndroid = true;
      var bridgeToken = window.__AG_NATIVE_BRIDGE_TOKEN__ || '';
      if (typeof window.Android.onVisualThemeChanged === 'function') {
        window.Android.onVisualThemeChanged(bridgeToken, theme);
      } else if (typeof window.Android.setTheme === 'function') {
        window.Android.setTheme(bridgeToken, theme);
      }
    }
  } catch (e) { /* never throw into JS */ }
  return theme;
}

function notify(allowMismatchResync) {
  var theme = resolveTheme();
  applyDomTheme(theme);
  return pushNativeTheme(theme, Boolean(allowMismatchResync));
}

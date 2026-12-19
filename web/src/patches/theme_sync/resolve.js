/**
 * patches/theme_sync/resolve.js - theme resolution (classList > storage > host).
 */
function resolveAmbientMode() {
  try {
    if (!doc || !doc.documentElement) return null;
    if (doc.documentElement.getAttribute('data-agy-ambient') !== 'true') return null;
    var mode = doc.documentElement.getAttribute('data-agy-ambient-mode');
    return mode === 'light' ? 'light' : 'dark';
  } catch (e) {
    return null;
  }
}

function isAmbientActive() {
  return resolveAmbientMode() !== null;
}

function fromClassList() {
  try {
    var body = doc && doc.body;
    if (body && body.classList) {
      if (body.classList.contains('theme-light')) return 'light';
      if (body.classList.contains('theme-dark')) return 'dark';
    }
  } catch (e) { /* ignore */ }
  return null;
}

function hasExplicitDomTheme() {
  return isAmbientActive() || fromClassList() !== null;
}

function resolveTheme() {
  var amb = resolveAmbientMode();
  if (amb) return amb;
  var cl = fromClassList();
  if (cl) return cl;
  var ht = getHostTheme();
  if (ht === 'light') return 'light';
  if (ht === 'dark') return 'dark';
  if (typeof window !== 'undefined' && window.Android && typeof window.Android.getSystemTheme === 'function') {
    try {
      var st = window.Android.getSystemTheme();
      if (st === 'dark' || st === 'light') return st;
    } catch (e) {}
  }
  if (typeof window !== 'undefined' && window.__AG_SYSTEM_THEME__) {
    return window.__AG_SYSTEM_THEME__;
  }
  if (typeof window !== 'undefined' && window.Android && typeof window.Android.getTheme === 'function') {
    try {
      var t = window.Android.getTheme();
      if (t === 'dark' || t === 'light') return t;
    } catch (e) {}
  }
  if (typeof window !== 'undefined' && window.__AG_RESOLVED_THEME__) {
    return window.__AG_RESOLVED_THEME__;
  }
  if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
    return 'dark';
  }
  return 'light';
}

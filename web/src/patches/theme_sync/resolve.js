/**
 * patches/theme_sync/resolve.js - theme resolution (classList > storage > host).
 */
function isAmbientActive() {
  try {
    return Boolean(
      doc && doc.documentElement &&
      doc.documentElement.getAttribute('data-agy-ambient') === 'true'
    );
  } catch (e) {
    return false;
  }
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
  if (isAmbientActive()) return 'dark';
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

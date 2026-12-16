/**
 * core/csrf.js - CSRF token resolution and cookie sync.
 *
 * Sources (first hit wins): explicit global, meta tag, generated fallback.
 * Publishes `csrfToken`/`csrf_token` cookies that main.js and native read.
 */
var strippedQueryCsrf = '';

function stripCsrfFromUrl() {
  try {
    if (!global.location || !global.location.search) return '';
    var qp = new URLSearchParams(global.location.search);
    var hadParam = qp.has('csrf_token') || qp.has('csrfToken');
    var found = qp.get('csrf_token') || qp.get('csrfToken') || '';
    if (hadParam) {
      qp.delete('csrf_token');
      qp.delete('csrfToken');
      if (global.history && typeof global.history.replaceState === 'function') {
        var nextSearch = qp.toString();
        var nextUrl = (global.location.pathname || '/')
          + (nextSearch ? '?' + nextSearch : '')
          + (global.location.hash || '');
        global.history.replaceState(global.history.state || null, '', nextUrl);
      }
    }
    if (found) strippedQueryCsrf = String(found);
    return found;
  } catch (e) {
    return '';
  }
}

function readCsrf() {
  var fromQuery = stripCsrfFromUrl();
  try {
    if (window.__AG_CSRF__) return String(window.__AG_CSRF__);
    var m = document.querySelector('meta[name="csrf-token"], meta[name="csrfToken"]');
    if (m && m.getAttribute('content')) return m.getAttribute('content');
  } catch (e) {}
  return fromQuery || strippedQueryCsrf || CONFIG.csrfToken || 'agy-standalone-token';
}

function syncCsrf() {
  var token = readCsrf();
  CONFIG.csrfToken = token;
  CONFIG.csrf_token = token;
  try {
    if (document && document.cookie !== undefined) {
      var encoded = encodeURIComponent(token);
      document.cookie = 'csrfToken=' + encoded + '; path=/; SameSite=Lax';
      document.cookie = 'csrf_token=' + encoded + '; path=/; SameSite=Lax';
    }
  } catch (e) {}
  return token;
}

syncCsrf();

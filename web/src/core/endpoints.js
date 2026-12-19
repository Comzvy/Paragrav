/**
 * core/endpoints.js - endpoint discovery + core origin resolution.
 *
 * Endpoints come from window.__AG_ENDPOINTS__ or the ?endpoints= query param.
 * `baseOrigin()` prefers a full injected URL, then a bare port mapped to
 * https. Also owns the CSRF header/query helpers shared with fetch-rewrite.
 */
function isForbiddenEndpointKey(key) {
  return key === '__proto__' || key === 'constructor' || key === 'prototype';
}

function parseValidPort(raw) {
  if (raw === undefined || raw === null) return null;
  var s = String(raw).trim();
  if (!/^[1-9][0-9]{0,4}$/.test(s)) return null;
  var n = Number(s);
  if (!Number.isInteger(n) || n < 1 || n > 65535) return null;
  return String(n);
}

function isLoopbackHost(hostname) {
  if (!hostname) return false;
  var h = String(hostname).toLowerCase();
  return h === '127.0.0.1' || h === 'localhost' || h === '[::1]' || h === '::1';
}

function isLoopbackHttpUrl(raw) {
  if (!raw) return false;
  var s = String(raw).trim();
  if (!s || /[\u0000-\u001f\u007f]/.test(s)) return false;
  try {
    var u = new URL(s);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;
    if (u.username || u.password) return false;
    if (!isLoopbackHost(u.hostname)) return false;
    if (u.port && !parseValidPort(u.port)) return false;
    return true;
  } catch (e) {
    return false;
  }
}

function isTrustedCoreHttpUrl(raw, allowSamePageOrigin) {
  if (isLoopbackHttpUrl(raw)) return true;
  if (!allowSamePageOrigin || !raw) return false;
  var s = String(raw).trim();
  if (!s || /[\u0000-\u001f\u007f]/.test(s)) return false;
  try {
    if (!global.location || (global.location.protocol !== 'http:' && global.location.protocol !== 'https:')) {
      return false;
    }
    var pageOrigin = String(global.location.origin || '');
    if (!pageOrigin || pageOrigin === 'null') return false;
    var u = new URL(s);
    if (u.username || u.password) return false;
    if (u.port && !parseValidPort(u.port)) return false;
    return u.origin === pageOrigin;
  } catch (e) {
    return false;
  }
}

function sanitizeEndpointEntry(key, value, allowSamePageOrigin) {
  if (!key || isForbiddenEndpointKey(key)) return null;
  if (value === undefined || value === null) return null;
  if (key === 'enginePort' || key === 'port') {
    return parseValidPort(value);
  }
  var s = String(value).trim();
  return isTrustedCoreHttpUrl(s, Boolean(allowSamePageOrigin)) ? s : null;
}

function parseEndpointSpec(raw) {
  var out = {};
  if (!raw) return out;
  if (typeof raw === 'object') {
    for (var k in raw) {
      if (Object.prototype.hasOwnProperty.call(raw, k) && !isForbiddenEndpointKey(k)) {
        out[k] = String(raw[k]);
      }
    }
    return out;
  }
  var s = String(raw).trim();
  if (!s) return out;
  // base64(JSON) or raw JSON
  if (s.charAt(0) === '{') {
    try { return parseEndpointSpec(JSON.parse(s)); } catch (e) {}
  }
  if (/^[A-Za-z0-9+/=]+$/.test(s) && s.length % 4 === 0) {
    try {
      var decoded = global.atob ? global.atob(s) : '';
      if (decoded && decoded.charAt(0) === '{') return parseEndpointSpec(JSON.parse(decoded));
    } catch (e) {}
  }
  // k=v,k2=v2  or k=v&k2=v2
  s.split(/[&,]/).forEach(function (pair) {
    var i = pair.indexOf('=');
    if (i > 0) {
      try {
        var k = decodeURIComponent(pair.slice(0, i).trim());
        var v = decodeURIComponent(pair.slice(i + 1).trim());
        if (k && !isForbiddenEndpointKey(k)) out[k] = v;
      } catch (e) {}
    }
  });
  return out;
}

var ENDPOINTS = {};
try {
  var initialEndpoints = parseEndpointSpec(global.__AG_ENDPOINTS__);
  for (var ik in initialEndpoints) {
    if (Object.prototype.hasOwnProperty.call(initialEndpoints, ik)) {
      var validInit = sanitizeEndpointEntry(ik, initialEndpoints[ik], true);
      if (validInit !== null) ENDPOINTS[ik] = validInit;
    }
  }
  if (global.location && global.location.search) {
    var qp = new URLSearchParams(global.location.search);
    var q = qp.get('endpoints') || qp.get('ag_endpoints');
    if (q) {
      var fromQuery = parseEndpointSpec(q);
      for (var qk in fromQuery) {
        if (Object.prototype.hasOwnProperty.call(fromQuery, qk)) {
          var validQueryVal = sanitizeEndpointEntry(qk, fromQuery[qk]);
          if (validQueryVal !== null) {
            ENDPOINTS[qk] = validQueryVal;
          } else {
            warn('rejected non-loopback endpoint query param', qk);
          }
        }
      }
    }
    var rawPort = qp.get('port') || qp.get('enginePort');
    if (rawPort) {
      var validPort = parseValidPort(rawPort);
      if (validPort) {
        ENDPOINTS.core_http = 'http://127.0.0.1:' + validPort;
        ENDPOINTS.enginePort = validPort;
      } else {
        warn('rejected invalid port query param', rawPort);
      }
    }
  }
} catch (e) { warn('endpoint parse', e); }
global.__AG_ENDPOINTS__ = ENDPOINTS;

function endpoint(name) {
  if (!name) return null;
  if (ENDPOINTS[name]) return ENDPOINTS[name];
  if (name === 'core' || name === 'core_http' || name === 'engine') return baseOrigin();
  return null;
}

function setEndpoint(name, value) {
  var valid = sanitizeEndpointEntry(name, value, true);
  if (valid === null) return null;
  ENDPOINTS[name] = valid;
  global.__AG_ENDPOINTS__ = ENDPOINTS;
  return ENDPOINTS[name];
}

function sameOriginForConfiguredPort(portStr) {
  if (!portStr || !global.location) return '';
  try {
    var proto = global.location.protocol;
    if (proto !== 'http:' && proto !== 'https:') return '';
    var pageOrigin = String(global.location.origin || '');
    if (!pageOrigin || pageOrigin === 'null') return '';
    var locPort = global.location.port
      ? parseValidPort(global.location.port)
      : (proto === 'https:' ? '443' : '80');
    if (locPort === portStr && !isLoopbackHost(global.location.hostname)) {
      return pageOrigin.replace(/\/$/, '');
    }
  } catch (e) {}
  return '';
}

// The base origin of the core server. Prefer full injected URLs over a bare
// port, which maps to loopback http (or same-origin HTTP(S) on paired LAN Remote Host).
function baseOrigin() {
  if (CONFIG.engineBaseUrl && isTrustedCoreHttpUrl(CONFIG.engineBaseUrl, true)) return String(CONFIG.engineBaseUrl).replace(/\/$/, '');
  if (ENDPOINTS.core && isTrustedCoreHttpUrl(ENDPOINTS.core, true)) return String(ENDPOINTS.core).replace(/\/$/, '');
  if (ENDPOINTS.core_http && isTrustedCoreHttpUrl(ENDPOINTS.core_http, true)) return String(ENDPOINTS.core_http).replace(/\/$/, '');
  if (CONFIG.apiPrefix && isTrustedCoreHttpUrl(CONFIG.apiPrefix, true)) return String(CONFIG.apiPrefix).replace(/\/$/, '');
  if (ENDPOINTS.core_https && isTrustedCoreHttpUrl(ENDPOINTS.core_https, true)) return String(ENDPOINTS.core_https).replace(/\/$/, '');
  var cfgPort = parseValidPort(CONFIG.enginePort);
  if (cfgPort) return sameOriginForConfiguredPort(cfgPort) || ('http://127.0.0.1:' + cfgPort);
  var epPort = parseValidPort(ENDPOINTS.enginePort);
  if (epPort) return sameOriginForConfiguredPort(epPort) || ('http://127.0.0.1:' + epPort);
  return '';
}

function coreBase() {
  var p = parseValidPort(CONFIG.enginePort)
    || parseValidPort(ENDPOINTS.enginePort)
    || parseValidPort(global.__APP_CONFIG__ && global.__APP_CONFIG__.enginePort)
    || parseValidPort(global.__AG_ENDPOINTS__ && global.__AG_ENDPOINTS__.enginePort)
    || '45257';
  return (baseOrigin() || ('http://127.0.0.1:' + p)).replace(/\/$/, '');
}

function ensureCsrf(headers) {
  try {
    if (headers && typeof headers.set === 'function'
        && typeof headers.has === 'function'
        && !headers.has('x-codeium-csrf-token')) {
      headers.set('x-codeium-csrf-token', syncCsrf());
    }
  } catch (e) {}
  return headers;
}

function appendCsrfQuery(url) {
  try {
    var str = String(url);
    var hashIdx = str.indexOf('#');
    var base = hashIdx >= 0 ? str.slice(0, hashIdx) : str;
    var hash = hashIdx >= 0 ? str.slice(hashIdx) : '';
    var qIdx = base.indexOf('?');
    var query = qIdx >= 0 ? base.slice(qIdx + 1) : '';
    if (!/(?:^|&)csrf_token=/.test(query)) {
      base += (qIdx === -1 ? '?' : '&')
          + 'csrf_token=' + encodeURIComponent(syncCsrf());
    }
    return base + hash;
  } catch (e) {}
  return url;
}

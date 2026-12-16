/**
 * patches/remote_desktop/config.js - Unified native bridge wrappers & QR/UUID
 * parsing for both Android (window.Android) and Desktop (window.AgyRemoteBridge)
 * workspaces.
 */

var REMOTE_LOCAL_KEY = 'ag_remote_desktop_config';
var remoteInstancePending = {};
var remoteInstanceReqSeq = 0;

function isRemoteWorkspace() {
  return !!(window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl);
}

function getActiveBridge() {
  if (isRemoteWorkspace() && window.AgyRemoteBridge) {
    return {
      kind: 'remote',
      api: window.AgyRemoteBridge,
      token: window.__AG_REMOTE_BRIDGE_TOKEN__ || window.__AGY_REMOTE_BRIDGE_TOKEN__ || ''
    };
  }
  if (window.Android) {
    return {
      kind: 'local',
      api: window.Android,
      token: window.__AG_NATIVE_BRIDGE_TOKEN__ || ''
    };
  }
  if (window.AgyRemoteBridge) {
    return {
      kind: 'remote',
      api: window.AgyRemoteBridge,
      token: window.__AG_REMOTE_BRIDGE_TOKEN__ || window.__AGY_REMOTE_BRIDGE_TOKEN__ || ''
    };
  }
  return { kind: 'none', api: null, token: '' };
}

function getWorkspaceState() {
  var b = getActiveBridge();
  try {
    if (b.api) {
      var raw = null;
      if (b.kind === 'remote' && typeof b.api.getWorkspaceState === 'function') {
        raw = b.api.getWorkspaceState(b.token);
      } else if (typeof b.api.getRemoteWorkspaceState === 'function') {
        raw = b.api.getRemoteWorkspaceState(b.token);
      }
      if (raw) {
        var parsed = JSON.parse(raw);
        if (parsed && parsed.ok !== false) {
          return {
            activeWorkspace: parsed.activeWorkspace || (isRemoteWorkspace() ? 'desktop' : 'local'),
            connected: !!parsed.connected,
            uuid: parsed.uuid || '',
            name: parsed.name || ''
          };
        }
      }
    }
  } catch (_) {}
  var target = window.__AG_REMOTE_TARGET__;
  if (isRemoteWorkspace() && target) {
    return {
      activeWorkspace: 'desktop',
      connected: true,
      uuid: target.uuid || '',
      name: target.name || 'Desktop'
    };
  }
  return {
    activeWorkspace: 'local',
    connected: false,
    uuid: '',
    name: ''
  };
}

function loadRemoteConfig() {
  var b = getActiveBridge();
  try {
    if (b.api && typeof b.api.getRemoteConfig === 'function') {
      var raw = b.api.getRemoteConfig(b.token);
      var parsed = JSON.parse(raw || '{}');
      if (parsed && Array.isArray(parsed.desktops)) {
        return {
          openInApp: true,
          lastUuid: parsed.lastUuid || '',
          desktops: parsed.desktops
        };
      }
    }
  } catch (_) {}
  try {
    var cached = JSON.parse(localStorage.getItem(REMOTE_LOCAL_KEY) || '{}');
    return {
      openInApp: true,
      lastUuid: cached.lastUuid || '',
      desktops: Array.isArray(cached.desktops) ? cached.desktops : []
    };
  } catch (_) {
    return { openInApp: true, lastUuid: '', desktops: [] };
  }
}

function saveRemoteDesktop(entry) {
  var payload = JSON.stringify(entry || {});
  var b = getActiveBridge();
  try {
    if (b.api && typeof b.api.saveRemoteDesktop === 'function') {
      var res = JSON.parse(b.api.saveRemoteDesktop(b.token, payload) || '{}');
      if (res && res.ok) return res;
    }
  } catch (_) {}
  var cfg = loadRemoteConfig();
  cfg.desktops.unshift(entry);
  try { localStorage.setItem(REMOTE_LOCAL_KEY, JSON.stringify(cfg)); } catch (_) {}
  return cfg;
}

function deleteRemoteDesktop(id) {
  var b = getActiveBridge();
  try {
    if (b.api && typeof b.api.deleteRemoteDesktop === 'function') {
      var res = JSON.parse(b.api.deleteRemoteDesktop(b.token, String(id || '')) || '{}');
      if (res && res.ok) return res;
    }
  } catch (_) {}
  var cfg = loadRemoteConfig();
  cfg.desktops = cfg.desktops.filter(function (d) { return d && d.id !== id; });
  try { localStorage.setItem(REMOTE_LOCAL_KEY, JSON.stringify(cfg)); } catch (_) {}
  return cfg;
}

function connectRemoteDesktop(uuidOrUrl, name) {
  var b = getActiveBridge();
  try {
    if (b.kind === 'remote' && b.api && typeof b.api.connectDesktop === 'function') {
      return !!b.api.connectDesktop(b.token, String(uuidOrUrl || ''), String(name || 'Desktop'));
    }
    if (b.api && typeof b.api.connectRemoteDesktop === 'function') {
      return !!b.api.connectRemoteDesktop(b.token, String(uuidOrUrl || ''), String(name || 'Desktop'));
    }
  } catch (_) {}
  return false;
}

function switchToLocalWorkspace() {
  var b = getActiveBridge();
  try {
    if (b.kind === 'remote' && b.api && typeof b.api.switchToLocal === 'function') {
      b.api.switchToLocal(b.token);
      return true;
    }
    if (b.api && typeof b.api.switchToLocalWorkspace === 'function') {
      b.api.switchToLocalWorkspace(b.token);
      return true;
    }
  } catch (_) {}
  return false;
}

function disconnectRemoteDesktop() {
  var b = getActiveBridge();
  try {
    if (b.kind === 'remote' && b.api && typeof b.api.disconnectDesktop === 'function') {
      b.api.disconnectDesktop(b.token);
      return true;
    }
    if (b.api && typeof b.api.disconnectRemoteDesktop === 'function') {
      b.api.disconnectRemoteDesktop(b.token);
      return true;
    }
  } catch (_) {}
  return false;
}

window.__onAgRemoteInstancesResult = function (requestId, data) {
  var cb = remoteInstancePending[requestId];
  if (cb) {
    delete remoteInstancePending[requestId];
    cb(data || { ok: false, instances: [] });
  }
};

function fetchOnlineDesktopInstances() {
  return new Promise(function (resolve) {
    var b = getActiveBridge();
    if (!b.api || typeof b.api.fetchRemoteInstancesAsync !== 'function') {
      resolve({ ok: false, error: 'Native remote discovery unavailable', instances: [] });
      return;
    }
    var reqId = 'rc-inst-' + (++remoteInstanceReqSeq) + '-' + Date.now();
    var timer = setTimeout(function () {
      if (remoteInstancePending[reqId]) {
        delete remoteInstancePending[reqId];
        resolve({ ok: false, error: 'Discovery timed out', instances: [] });
      }
    }, 15000);
    remoteInstancePending[reqId] = function (data) {
      clearTimeout(timer);
      resolve(data);
    };
    try {
      b.api.fetchRemoteInstancesAsync(b.token, reqId);
    } catch (e) {
      clearTimeout(timer);
      delete remoteInstancePending[reqId];
      resolve({ ok: false, error: (e && e.message) || 'Failed to query instances', instances: [] });
    }
  });
}

function hasControlChars(s) {
  return /[\u0000-\u001f\u007f]/.test(s);
}

function isValidRemoteHost(hostname) {
  if (!hostname) return false;
  var h = String(hostname).toLowerCase();
  if (h.length > 253 || h.indexOf('..') !== -1 || hasControlChars(h) || /\s/.test(h)) return false;
  return /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/.test(h);
}

function isValidRemotePort(port) {
  if (!port) return true;
  if (!/^[1-9][0-9]{0,4}$/.test(port)) return false;
  var n = Number(port);
  return Number.isInteger(n) && n >= 1 && n <= 65535;
}

function hasUnsafeUrlPath(rawUrl) {
  var m = String(rawUrl || '').match(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^/?#]*([^?#]*)/);
  if (!m) return true;
  var rawPath = m[1] || '';
  if (rawPath.indexOf('\\') !== -1 || hasControlChars(rawPath)) return true;
  if (rawPath.indexOf('..') !== -1 || /%2e%2e|\.%2e|%2e\./i.test(rawPath)) return true;
  return false;
}

function parseRemoteQrPayload(rawText) {
  if (typeof rawText !== 'string' && typeof rawText !== 'number') return null;
  var text = String(rawText).trim();
  if (!text || text.length > 4096 || hasControlChars(text)) return null;

  // Handle JSON QR payloads if any
  if (text.charAt(0) === '{') {
    try {
      var obj = JSON.parse(text);
      if (obj && typeof obj.url === 'string') {
        text = obj.url.trim();
      } else if (obj && typeof obj.uuid === 'string') {
        text = obj.uuid.trim();
      }
    } catch (_) {}
    if (!text || text.length > 4096 || hasControlChars(text)) return null;
  }

  // Recursively unwrap paragrav://?url=..., antigravity://?url=..., and accounts.google.com/AccountChooser?Email=...&continue=...
  for (var hop = 0; hop < 4; hop++) {
    if (text.indexOf('paragrav://') === 0 || text.indexOf('antigravity://') === 0) {
      try {
        var deep = new URL(text);
        var inner = deep.searchParams.get('url');
        if (inner && inner.trim()) {
          var candInner = inner.trim();
          if (hasControlChars(candInner)) return null;
          if (/^https:\/\//i.test(candInner) || /^[a-zA-Z0-9_-]{8,128}$/.test(candInner)) {
            text = candInner;
            continue;
          }
          return null;
        }
      } catch (_) {}
      break;
    }
    if (/^https:\/\//i.test(text)) {
      try {
        if (hasUnsafeUrlPath(text)) return null;
        var wrapper = new URL(text);
        if (wrapper.protocol !== 'https:' || wrapper.username || wrapper.password
            || !isValidRemoteHost(wrapper.hostname) || !isValidRemotePort(wrapper.port)) {
          return null;
        }
        var nextUrl = wrapper.searchParams.get('continue') || wrapper.searchParams.get('url');
        if (nextUrl && nextUrl.trim()) {
          var candNext = nextUrl.trim();
          if (hasControlChars(candNext)) return null;
          if (/^https:\/\//i.test(candNext)) {
            text = candNext;
            continue;
          }
          return null;
        }
      } catch (_) {
        return null;
      }
    }
    break;
  }

  if (!text || text.length > 4096 || hasControlChars(text)) return null;

  // Accept bare instance UUID directly
  if (/^[a-zA-Z0-9_-]{8,128}$/.test(text)) {
    return {
      url: 'https://antigravity.google/remote/r/' + encodeURIComponent(text),
      instanceId: text,
      uuid: text,
      name: 'Desktop (' + text.slice(0, 8) + ')'
    };
  }

  try {
    if (hasUnsafeUrlPath(text)) return null;
    var u = new URL(text);
    if (u.protocol !== 'https:') return null;
    if (u.username || u.password) return null;
    if (!isValidRemoteHost(u.hostname)) return null;
    if (!isValidRemotePort(u.port)) return null;
    if (u.pathname.indexOf('..') !== -1 || u.pathname.indexOf('\\') !== -1) return null;

    var instanceId = '';
    var m = u.pathname.match(/\/r\/([^/?#]+)/);
    if (m && m[1]) {
      instanceId = decodeURIComponent(m[1]);
    }
    if (!instanceId || hasControlChars(instanceId) || instanceId.indexOf('..') !== -1) return null;
    if (!/^[a-zA-Z0-9_-]{8,128}$/.test(instanceId)) return null;

    var shortId = instanceId.slice(0, 8);
    return {
      url: u.toString(),
      instanceId: instanceId,
      uuid: instanceId,
      name: 'Desktop (' + shortId + ')'
    };
  } catch (_) {
    return null;
  }
}

(function (global) {
  'use strict';

  var directoryContext = '';
  var apiVersionDetected = false;
  var isV2Server = false;

  function getBoot() {
    return (global.__PARAGRAV_OPENCODE_BOOT__ && typeof global.__PARAGRAV_OPENCODE_BOOT__ === 'object')
      ? global.__PARAGRAV_OPENCODE_BOOT__
      : {};
  }

  function getToken() {
    var b = getBoot();
    if (b.ocToken) return String(b.ocToken);
    try {
      var m = document.cookie.match(/(?:^|;\s*)paragrav_oc_token=([^;]+)/);
      if (m) return decodeURIComponent(m[1]);
    } catch (_) {}
    return '';
  }

  function setDirectory(dir) {
    directoryContext = typeof dir === 'string' ? dir.trim() : '';
  }

  function getDirectory() {
    return directoryContext;
  }

  function withDirectoryQuery(path) {
    if (!directoryContext) return path;
    var sep = path.indexOf('?') >= 0 ? '&' : '?';
    var key = path.indexOf('/api/') === 0 ? 'location%5Bdirectory%5D=' : 'directory=';
    return path + sep + key + encodeURIComponent(directoryContext);
  }

  function apiFetch(path, opts) {
    var o = opts || {};
    var headers = Object.assign({}, o.headers || {});
    var tok = getToken();
    if (tok) headers['X-Paragrav-OC-Token'] = tok;
    if (directoryContext && !headers['x-opencode-directory']) {
      headers['x-opencode-directory'] = directoryContext;
    }
    if (o.body !== undefined && o.body !== null && !headers['Content-Type'] && typeof o.body === 'string') {
      headers['Content-Type'] = 'application/json';
    }
    return fetch('/__oc_api' + withDirectoryQuery(path), {
      method: o.method || 'GET',
      headers: headers,
      body: o.body,
      credentials: 'same-origin',
      cache: 'no-store',
    });
  }

  function apiJson(path, opts) {
    return apiFetch(path, opts).then(function (resp) {
      var ct = (resp.headers && resp.headers.get('content-type') || '').toLowerCase();
      return resp.text().then(function (txt) {
        var parsed = null;
        if (txt) {
          try { parsed = JSON.parse(txt); } catch (_) {}
        }
        if (!resp.ok) {
          var msg = (parsed && (parsed.error || parsed.message || parsed.detail)) || ('HTTP ' + resp.status);
          if (typeof msg === 'object') msg = JSON.stringify(msg);
          var err = new Error(String(msg));
          err.status = resp.status;
          err.body = parsed;
          throw err;
        }
        // OpenCode v2 returns its HTML SPA shell (200 text/html) for unknown/v1 paths.
        // Treat HTML responses as 404 so tryPaths falls through to the real JSON endpoint.
        if (ct.indexOf('text/html') !== -1 || (parsed === null && /^\s*<!doctype\s+html/i.test(txt))) {
          var htmlErr = new Error('Endpoint returned HTML instead of JSON: ' + path);
          htmlErr.status = 404;
          throw htmlErr;
        }
        return parsed !== null ? parsed : txt;
      });
    });
  }

  function tryPaths(paths, opts) {
    var idx = 0;
    function next() {
      if (idx >= paths.length) return Promise.reject(new Error('No compatible endpoint found'));
      var p = paths[idx++];
      return apiJson(p, typeof opts === 'function' ? opts(p) : opts).catch(function (err) {
        if (err && (err.status === 404 || err.status === 405)) return next();
        throw err;
      });
    }
    return next();
  }

  function unwrapList(d) {
    return Array.isArray(d) ? d : (d && d.data) || [];
  }

  function detectApiVersion() {
    if (apiVersionDetected) return Promise.resolve(isV2Server);
    return apiJson('/api/info').then(function () {
      apiVersionDetected = true;
      isV2Server = true;
      return true;
    }).catch(function () {
      apiVersionDetected = true;
      isV2Server = false;
      return false;
    });
  }

  var OCClient = {
    setDirectory: setDirectory,
    getDirectory: getDirectory,
    health: function () {
      return apiJson('/api/info').then(function (info) {
        apiVersionDetected = true;
        isV2Server = true;
        return info;
      }).catch(function () {
        return tryPaths(['/global/health', '/health']);
      });
    },
    getProject: function () { return tryPaths(['/api/location', '/project/current', '/path']).catch(function () { return {}; }); },
    getPath: function () { return tryPaths(['/api/location', '/path', '/project/current']).catch(function () { return {}; }); },
    listProjects: function () {
      return tryPaths(['/api/project', '/project']).then(unwrapList).catch(function () { return []; });
    },
    listSessions: function () { return tryPaths(['/api/session', '/session']).then(unwrapList); },
    createSession: function (payload) {
      return tryPaths(['/api/session', '/session'], { method: 'POST', body: JSON.stringify(payload || {}) }).then(function (d) {
        return (d && d.data && typeof d.data === 'object' && !Array.isArray(d.data)) ? d.data : d;
      });
    },
    getSession: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc, '/session/' + enc]).then(function (d) {
        return (d && d.data && typeof d.data === 'object' && !Array.isArray(d.data)) ? d.data : d;
      });
    },
    updateSession: function (id, payload) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc, '/session/' + enc], { method: 'PATCH', body: JSON.stringify(payload || {}) });
    },
    deleteSession: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc, '/session/' + enc], { method: 'DELETE' });
    },
    getMessages: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc + '/message', '/session/' + enc + '/message']).then(unwrapList);
    },
    promptAsync: function (id, payload) {
      var enc = encodeURIComponent(id);
      return tryPaths([
        '/api/session/' + enc + '/prompt',
        '/session/' + enc + '/prompt_async',
        '/session/' + enc + '/message',
        '/session/' + enc + '/prompt',
      ], { method: 'POST', body: JSON.stringify(payload || {}) });
    },
    abortSession: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc + '/interrupt', '/session/' + enc + '/abort'], { method: 'POST', body: '{}' }).catch(function () { return {}; });
    },
    compactSession: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths([
        '/api/session/' + enc + '/compact',
        '/session/' + enc + '/summarize',
        '/session/' + enc + '/compact',
      ], { method: 'POST', body: '{}' });
    },
    getSessionDiff: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc + '/diff', '/session/' + enc + '/diff']).then(unwrapList).catch(function () { return []; });
    },
    getSessionTodos: function (id) {
      return apiJson('/session/' + encodeURIComponent(id) + '/todo').then(unwrapList).catch(function () { return []; });
    },
    getSessionStatuses: function () {
      return tryPaths(['/api/session/active', '/session/status']).catch(function () { return {}; });
    },
    getSessionChildren: function (id) {
      return apiJson('/session/' + encodeURIComponent(id) + '/children').then(unwrapList).catch(function () { return []; });
    },
    revertSession: function (id, messageID, partID) {
      var body = {};
      if (messageID) body.messageID = messageID;
      if (partID) body.partID = partID;
      return apiJson('/session/' + encodeURIComponent(id) + '/revert', {
        method: 'POST',
        body: JSON.stringify(body),
      });
    },
    unrevertSession: function (id) {
      return apiJson('/session/' + encodeURIComponent(id) + '/unrevert', { method: 'POST', body: '{}' });
    },
    forkSession: function (id, messageID) {
      var body = {};
      if (messageID) body.messageID = messageID;
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/session/' + enc + '/fork', '/session/' + enc + '/fork'], {
        method: 'POST',
        body: JSON.stringify(body),
      });
    },
    shareSession: function (id) {
      return apiJson('/session/' + encodeURIComponent(id) + '/share', { method: 'POST', body: '{}' });
    },
    unshareSession: function (id) {
      return apiJson('/session/' + encodeURIComponent(id) + '/share', { method: 'DELETE' });
    },
    listQuestions: function () {
      return tryPaths(['/question']).then(unwrapList).catch(function () { return []; });
    },
    replyQuestion: function (id, answers) {
      return apiJson('/question/' + encodeURIComponent(id) + '/reply', {
        method: 'POST',
        body: JSON.stringify({ answers: answers || [] }),
      });
    },
    rejectQuestion: function (id) {
      return apiJson('/question/' + encodeURIComponent(id) + '/reject', {
        method: 'POST',
        body: '{}',
      });
    },
    replyPermission: function (req) {
      var body = JSON.stringify({ response: req.response, remember: !!req.remember });
      var paths = [];
      if (req.sessionId && req.permissionId) {
        paths.push('/session/' + encodeURIComponent(req.sessionId) + '/permissions/' + encodeURIComponent(req.permissionId));
      }
      if (req.requestId) {
        paths.push('/permission/' + encodeURIComponent(req.requestId) + '/reply');
        paths.push('/permission/' + encodeURIComponent(req.requestId));
      }
      if (req.sessionId && req.permissionId) {
        paths.push('/permission/' + encodeURIComponent(req.permissionId) + '/reply');
      }
      return tryPaths(paths, { method: 'POST', body: body });
    },
    getProviders: function () {
      return tryPaths(['/api/provider', '/provider', '/config/providers']).catch(function () { return { providers: [], default: {} }; });
    },
    getAgents: function () {
      return tryPaths(['/api/agent', '/agent', '/agents']).then(unwrapList).catch(function () { return []; });
    },
    getCommands: function () {
      return tryPaths(['/api/command', '/command', '/commands']).then(unwrapList).catch(function () { return []; });
    },
    getProviderAuthMethods: function () {
      return tryPaths(['/provider/auth']).catch(function () { return {}; });
    },
    setAuth: function (providerId, body) {
      return apiJson('/auth/' + encodeURIComponent(providerId), {
        method: 'PUT',
        body: JSON.stringify(body || {}),
      });
    },
    deleteAuth: function (providerId) {
      return apiJson('/auth/' + encodeURIComponent(providerId), { method: 'DELETE' });
    },
    oauthAuthorize: function (providerId, method) {
      return apiJson('/provider/' + encodeURIComponent(providerId) + '/oauth/authorize', {
        method: 'POST',
        body: JSON.stringify({ method: method }),
      });
    },
    oauthCallback: function (providerId, method, code) {
      return apiJson('/provider/' + encodeURIComponent(providerId) + '/oauth/callback', {
        method: 'POST',
        body: JSON.stringify({ method: method, code: code }),
      });
    },
    getConfig: function () {
      return tryPaths(['/api/config', '/config', '/config/get']).catch(function () { return {}; });
    },
    patchConfig: function (cfg) {
      return tryPaths(['/api/experimental/config', '/config', '/config/patch'], { method: 'PATCH', body: JSON.stringify(cfg || {}) });
    },
    reloadLocation: function () {
      return tryPaths(['/api/location/reload', '/instance/dispose'], { method: 'POST', body: '{}' }).catch(function () { return {}; });
    },
    getLspStatus: function () {
      return tryPaths(['/lsp']).then(unwrapList).catch(function () { return []; });
    },
    getFormatterStatus: function () {
      return tryPaths(['/formatter']).then(unwrapList).catch(function () { return []; });
    },
    getVcsInfo: function () {
      return tryPaths(['/api/vcs', '/vcs']).catch(function () { return null; });
    },
    listFiles: function (dirPath) {
      var q = dirPath ? ('?path=' + encodeURIComponent(dirPath)) : '';
      return tryPaths(['/api/fs/list' + q, '/file' + q, '/find/file' + q]).then(unwrapList).catch(function () { return []; });
    },
    readFile: function (filePath) {
      var q = '?path=' + encodeURIComponent(filePath);
      return tryPaths(['/api/fs/read/' + encodeURIComponent(filePath), '/file/content' + q, '/file' + q]).catch(function () {
        return apiFetch('/__file_raw' + q).then(function (r) { return r.text(); });
      });
    },
    findFiles: function (query) {
      var q = '?query=' + encodeURIComponent(query || '');
      return tryPaths(['/api/fs/find' + q, '/find/file' + q, '/find' + q]).then(unwrapList).catch(function () { return []; });
    },
    findText: function (pattern) {
      var q = '?pattern=' + encodeURIComponent(pattern || '');
      return tryPaths(['/find/text' + q, '/find?pattern=' + encodeURIComponent(pattern || '')]).then(unwrapList).catch(function () { return []; });
    },
    fileStatus: function () {
      return tryPaths(['/api/vcs/status', '/file/status']).then(unwrapList).catch(function () { return []; });
    },
    listMcp: function () {
      return tryPaths(['/api/mcp', '/mcp', '/mcp/status']).catch(function () { return {}; });
    },
    addMcp: function (payload) {
      return tryPaths(['/mcp', '/config/mcp'], { method: 'POST', body: JSON.stringify(payload || {}) });
    },
    connectMcp: function (name) {
      return apiJson('/mcp/' + encodeURIComponent(name) + '/connect', { method: 'POST', body: '{}' });
    },
    disconnectMcp: function (name) {
      return apiJson('/mcp/' + encodeURIComponent(name) + '/disconnect', { method: 'POST', body: '{}' });
    },
    removeMcp: function (name) {
      return apiJson('/mcp/' + encodeURIComponent(name), { method: 'DELETE' });
    },
    listPty: function () {
      return tryPaths(['/api/pty', '/pty']).then(unwrapList);
    },
    createPty: function (payload) {
      return tryPaths(['/api/pty', '/pty'], { method: 'POST', body: JSON.stringify(payload || {}) });
    },
    updatePty: function (id, payload) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/pty/' + enc, '/pty/' + enc], { method: 'PUT', body: JSON.stringify(payload) });
    },
    deletePty: function (id) {
      var enc = encodeURIComponent(id);
      return tryPaths(['/api/pty/' + enc, '/pty/' + enc], { method: 'DELETE' }).catch(function () {});
    },
    buildPtyWsUrl: function (id) {
      var proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
      var tok = encodeURIComponent(getToken() || '');
      var prefix = isV2Server ? '/__oc_api/api/pty/' : '/__oc_api/pty/';
      var base = proto + '//' + location.host + prefix + encodeURIComponent(id) + '/connect?oc_token=' + tok;
      if (directoryContext) {
        base += '&' + (isV2Server ? 'location%5Bdirectory%5D=' : 'directory=') + encodeURIComponent(directoryContext);
      }
      return base;
    },
    subscribeEvents: function (onEvent, onStatus) {
      var es = null;
      var closedByUser = false;
      var backoffMs = 1000;
      var reconnectTimer = null;

      function clearTimer() {
        if (reconnectTimer) {
          clearTimeout(reconnectTimer);
          reconnectTimer = null;
        }
      }

      function closeSocket() {
        if (es) {
          var cur = es;
          es = null;
          try { cur.close(); } catch (_) {}
        }
      }

      function scheduleReconnect() {
        if (closedByUser) return;
        clearTimer();
        reconnectTimer = setTimeout(function () {
          if (!closedByUser) openSocket();
        }, backoffMs);
        backoffMs = Math.min(backoffMs * 2, 15000);
      }

      function openSocket() {
        closeSocket();
        if (closedByUser) return;
        detectApiVersion().then(function (v2) {
          if (closedByUser) return;
          var url = v2 ? '/__oc_api/api/event' : '/__oc_api/event';
          if (directoryContext) {
            url += '?' + (v2 ? 'location%5Bdirectory%5D=' : 'directory=') + encodeURIComponent(directoryContext);
          }
          try {
            es = new EventSource(url, { withCredentials: true });
          } catch (_) {
            scheduleReconnect();
            return;
          }
          es.onopen = function () {
            backoffMs = 1000;
            if (onStatus) onStatus(true);
          };
          es.onerror = function () {
            if (onStatus) onStatus(false);
            if (es && es.readyState === 2) {
              scheduleReconnect();
            }
          };
          es.onmessage = function (ev) {
            if (!ev || !ev.data) return;
            backoffMs = 1000;
            try { onEvent(JSON.parse(ev.data)); } catch (_) { onEvent({ type: 'raw', data: ev.data }); }
          };
        });
      }

      openSocket();

      return {
        close: function () {
          closedByUser = true;
          clearTimer();
          closeSocket();
        },
        reconnect: function () {
          closedByUser = false;
          backoffMs = 1000;
          openSocket();
        },
      };
    },
    getEngineStatus: function () {
      var headers = {};
      var tok = getToken();
      if (tok) headers['X-Paragrav-OC-Token'] = tok;
      return fetch('/__paragrav_engine/status', { credentials: 'same-origin', headers: headers })
        .then(function (r) { return r.json(); })
        .catch(function () { return { ok: false }; });
    },
    engineAction: function (action, payload) {
      var headers = {
        'Content-Type': 'application/json',
        'X-Paragrav-Bridge-Token': (getBoot().bridgeToken || ''),
      };
      var tok = getToken();
      if (tok) headers['X-Paragrav-OC-Token'] = tok;
      return fetch('/__paragrav_engine/' + encodeURIComponent(action), {
        method: 'POST',
        credentials: 'same-origin',
        headers: headers,
        body: JSON.stringify(payload || {}),
      }).then(function (r) { return r.json(); });
    },
  };

  global.OCClient = OCClient;
})(window);

/**
 * patches/remote_desktop/transport.js - Native MessagePort <-> Loopback WebSocket bridge.
 *
 * Activates ONLY in the isolated Desktop Remote WebView (where
 * window.__APP_CONFIG__.isRemoteControl === true and window.__AG_REMOTE_TARGET__
 * is injected by RemoteRelayServer).
 *
 * Hooks window.addEventListener BEFORE main.js runs so the exact instant main.js's
 * XChannelTransport (c0d) registers its INITIAL_CONFIG listener, we hand it a
 * MessageChannel port2 and multiplex all unary/stream/cancel RPCs over a single
 * loopback RFC 6455 WebSocket to RemoteRelayServer.
 */

function isLoopbackWsUrl(raw) {
  if (!raw || typeof raw !== 'string') return false;
  var s = raw.trim();
  if (!s || /[\u0000-\u001f\u007f]/.test(s)) return false;
  try {
    var u = new URL(s);
    if (u.protocol !== 'ws:' && u.protocol !== 'wss:') return false;
    if (u.username || u.password) return false;
    var h = String(u.hostname || '').toLowerCase();
    if (h !== '127.0.0.1' && h !== 'localhost' && h !== '[::1]' && h !== '::1') {
      return false;
    }
    if (u.port) {
      if (!/^[1-9][0-9]{0,4}$/.test(u.port)) return false;
      var p = Number(u.port);
      if (!Number.isInteger(p) || p < 1 || p > 65535) return false;
    }
    return true;
  } catch (_) {
    return false;
  }
}

function installNativeRemoteTransport() {
  if (typeof window === 'undefined') return;
  if (!window.__APP_CONFIG__ || !window.__APP_CONFIG__.isRemoteControl) return;
  var target = window.__AG_REMOTE_TARGET__;
  if (!target || !target.wsUrl || !target.uuid) return;
  if (!isLoopbackWsUrl(target.wsUrl)) {
    console.error('[AgyRemoteTransport] Refusing non-loopback relay WebSocket URL');
    return;
  }
  if (window.__AG_REMOTE_TRANSPORT_INSTALLED__) return;
  window.__AG_REMOTE_TRANSPORT_INSTALLED__ = true;
  var validatedWsUrl = String(target.wsUrl).trim();

  var sessionId = String(target.sessionId || ('agy-rc-' + Date.now()));
  var portRefreshSeq = 0;
  var channel = new MessageChannel();
  var hostPort = channel.port1;
  var clientPort = channel.port2;
  var handshakeSent = false;

  var MAX_PENDING_QUEUE = 256;
  var RECONNECT_BASE_MS = 1000;
  var RECONNECT_MAX_MS = 30000;

  var ws = null;
  var wsConnecting = false;
  var tornDown = false;
  var reconnectAttempt = 0;
  var reconnectTimer = null;
  var pendingQueue = [];
  var inflightIds = {};
  var hasReceivedData = false;
  var consecutiveNetErrors = 0;
  var consecutiveWsDrops = 0;

  function uint8ToBase64(bytes) {
    if (!bytes || !bytes.length) return '';
    var u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
    var CHUNK = 0x8000;
    var parts = [];
    for (var i = 0; i < u8.length; i += CHUNK) {
      parts.push(String.fromCharCode.apply(null, u8.subarray(i, i + CHUNK)));
    }
    return btoa(parts.join(''));
  }

  function base64ToUint8(b64) {
    if (!b64) return new Uint8Array(0);
    var bin = atob(b64);
    var len = bin.length;
    var out = new Uint8Array(len);
    for (var i = 0; i < len; i++) {
      out[i] = bin.charCodeAt(i);
    }
    return out;
  }

  function postToMainJs(payload, transferables) {
    try {
      if (transferables && transferables.length) {
        hostPort.postMessage(payload, transferables);
      } else {
        hostPort.postMessage(payload);
      }
    } catch (e) {
      try {
        hostPort.postMessage(payload);
      } catch (_) {}
    }
  }

  function failAllInflight(reason) {
    var ids = Object.keys(inflightIds);
    inflightIds = {};
    for (var i = 0; i < ids.length; i++) {
      var callId = Number(ids[i]);
      postToMainJs({
        sessionId: sessionId,
        id: callId,
        kind: 'error',
        status: 503,
        canonicalCode: 14,
        errorText: reason || 'Remote relay connection closed'
      });
    }
  }

  function flushPendingQueue() {
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    while (pendingQueue.length > 0 && ws.readyState === WebSocket.OPEN) {
      var item = pendingQueue.shift();
      try {
        ws.send(item.serialized);
      } catch (_) {
        pendingQueue.unshift(item);
        break;
      }
    }
  }

  function scheduleReconnect() {
    if (tornDown || reconnectTimer) return;
    var exp = Math.min(RECONNECT_BASE_MS * Math.pow(2, Math.min(reconnectAttempt, 10)), RECONNECT_MAX_MS);
    reconnectAttempt++;
    var delay = Math.min(RECONNECT_MAX_MS, Math.max(1, Math.round(exp * (0.8 + Math.random() * 0.4))));
    reconnectTimer = setTimeout(function () {
      reconnectTimer = null;
      ensureWebSocket();
    }, delay);
  }

  function ensureWebSocket() {
    if (tornDown) return;
    if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
      return;
    }
    if (wsConnecting || reconnectTimer) return;
    if (!isLoopbackWsUrl(validatedWsUrl)) {
      console.error('[AgyRemoteTransport] Blocked non-loopback relay WebSocket URL');
      failAllInflight('Blocked non-loopback relay WebSocket URL');
      return;
    }
    wsConnecting = true;
    try {
      var socket = new WebSocket(validatedWsUrl);
      ws = socket;

      socket.onopen = function () {
        wsConnecting = false;
        reconnectAttempt = 0;
        if (reconnectTimer) {
          clearTimeout(reconnectTimer);
          reconnectTimer = null;
        }
        consecutiveWsDrops = 0;
        flushPendingQueue();
      };

      socket.onmessage = function (ev) {
        if (!ev || typeof ev.data !== 'string') return;
        var msg;
        try {
          msg = JSON.parse(ev.data);
        } catch (_) {
          return;
        }
        if (!msg || typeof msg.id !== 'number') return;
        var id = msg.id;

        if (msg.type === 'data') {
          if (!hasReceivedData) {
            hasReceivedData = true;
            if (typeof window.__agRemoteOnTransportReady === 'function') {
              try { window.__agRemoteOnTransportReady(); } catch (_) {}
            }
          }
          consecutiveNetErrors = 0;
          var chunk;
          try {
            chunk = base64ToUint8(msg.chunkB64 || '');
          } catch (decodeErr) {
            delete inflightIds[id];
            postToMainJs({
              sessionId: sessionId,
              id: id,
              kind: 'error',
              status: 502,
              canonicalCode: 13,
              errorText: 'Malformed base64 payload from remote relay'
            });
            return;
          }
          var resp = {
            sessionId: sessionId,
            id: id,
            kind: 'data',
            chunk: chunk
          };
          if (msg.headers && typeof msg.headers === 'object') {
            resp.headers = msg.headers;
          }
          // Unary calls settle on first data frame; streams keep id until done/error
          if (inflightIds[id] === 'unary') {
            delete inflightIds[id];
          }
          if (chunk.buffer && chunk.byteOffset === 0 && chunk.byteLength === chunk.buffer.byteLength && chunk.byteLength > 0) {
            postToMainJs(resp, [chunk.buffer]);
          } else {
            postToMainJs(resp);
          }
        } else if (msg.type === 'done') {
          delete inflightIds[id];
          postToMainJs({
            sessionId: sessionId,
            id: id,
            kind: 'done'
          });
        } else if (msg.type === 'error') {
          delete inflightIds[id];
          var st = typeof msg.status === 'number' ? msg.status : 500;
          var errMsg = {
            sessionId: sessionId,
            id: id,
            kind: 'error',
            status: st,
            errorText: msg.errorText || 'Remote relay error'
          };
          if (typeof msg.canonicalCode === 'number' && msg.canonicalCode >= 1 && msg.canonicalCode <= 16) {
            errMsg.canonicalCode = msg.canonicalCode;
          }
          if (st === 404 || st === 503 || st === 504 || errMsg.canonicalCode === 5 || errMsg.canonicalCode === 14) {
            consecutiveNetErrors++;
            if ((!hasReceivedData && consecutiveNetErrors >= 2) || consecutiveNetErrors >= 4) {
              if (typeof window.__agRemoteOnTransportError === 'function') {
                try { window.__agRemoteOnTransportError(errMsg.errorText); } catch (_) {}
              }
            }
          }
          postToMainJs(errMsg);
        }
      };

      socket.onerror = function () {
        wsConnecting = false;
      };

      socket.onclose = function () {
        wsConnecting = false;
        if (ws === socket) {
          ws = null;
        }
        consecutiveWsDrops++;
        if (consecutiveWsDrops >= 2 && typeof window.__agRemoteOnTransportError === 'function') {
          try {
            window.__agRemoteOnTransportError('Relay connection to Desktop lost or Desktop is offline.');
          } catch (_) {}
        }
        failAllInflight('Remote Desktop relay connection interrupted; reconnecting...');
        scheduleReconnect();
      };
    } catch (_) {
      wsConnecting = false;
      scheduleReconnect();
    }
  }

  function sendOverWs(payloadObj) {
    var serialized = JSON.stringify(payloadObj);
    if (ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(serialized);
        return;
      } catch (_) {}
    }
    while (pendingQueue.length >= MAX_PENDING_QUEUE) {
      var dropped = pendingQueue.shift();
      if (dropped && typeof dropped.id === 'number') {
        delete inflightIds[dropped.id];
        if (dropped.type !== 'cancel') {
          postToMainJs({
            sessionId: sessionId,
            id: dropped.id,
            kind: 'error',
            status: 503,
            canonicalCode: 14,
            errorText: 'Remote relay send queue full; oldest request dropped'
          });
        }
      }
    }
    pendingQueue.push({
      id: payloadObj && payloadObj.id,
      type: payloadObj && payloadObj.type,
      serialized: serialized
    });
    ensureWebSocket();
  }

  function bindHostPort(port) {
    port.onmessage = function (ev) {
      var msg = ev && ev.data;
      if (!msg || typeof msg !== 'object') return;
      if (msg.sessionId && msg.sessionId !== sessionId) return;
      var id = msg.id;
      if (typeof id !== 'number') return;

      if (msg.kind === 'ping') {
        postToMainJs({
          sessionId: sessionId,
          id: id,
          kind: 'pong'
        });
        return;
      }

      if (msg.kind === 'cancel') {
        delete inflightIds[id];
        sendOverWs({ type: 'cancel', id: id });
        return;
      }

      if (msg.kind === 'unary' || msg.kind === 'stream') {
        inflightIds[id] = msg.kind;
        sendOverWs({
          type: msg.kind,
          id: id,
          targetUuid: target.uuid,
          path: msg.path || '',
          headers: msg.headers || {},
          bodyB64: uint8ToBase64(msg.body)
        });
      }
    };
  }

  bindHostPort(hostPort);

  function resolvePostTargetOrigin() {
    var origin = window.location && window.location.origin;
    return (origin && origin !== 'null') ? origin : '/';
  }

  function dispatchInitialConfig() {
    if (handshakeSent) return;
    handshakeSent = true;
    ensureWebSocket();
    try {
      var origin = window.location && window.location.origin;
      var targetOrigin = resolvePostTargetOrigin();
      window.postMessage({
        type: 'INITIAL_CONFIG',
        parentOrigin: origin || '',
        initialPath: '/',
        isByoa: false,
        remoteControlVersion: 'v2',
        messagePortEnabled: true,
        proxyPortRefreshEnabled: true,
        binaryUnaryEnabled: false,
        voiceTransportEnabled: false,
        portSessionId: sessionId
      }, targetOrigin, [clientPort]);
    } catch (e) {
      console.error('[AgyRemoteTransport] Failed to dispatch INITIAL_CONFIG:', e);
    }
  }

  // Intercept window.addEventListener before main.js executes so we hand over
  // clientPort at the exact moment XChannelTransport (c0d) registers its listener.
  var origAddEventListener = window.addEventListener.bind(window);
  window.addEventListener = function (type, listener, options) {
    var res = origAddEventListener(type, listener, options);
    if (!handshakeSent && type === 'message' && typeof listener === 'function') {
      try {
        var src = Function.prototype.toString.call(listener);
        if (src.indexOf('INITIAL_CONFIG') !== -1) {
          Promise.resolve().then(dispatchInitialConfig);
        }
      } catch (_) {}
    }
    return res;
  };

  // Cleanly tear down reconnect timers and socket on page unload/navigation,
  // and handle MessagePort refresh requests from main.js XChannelTransport.
  if (typeof origAddEventListener === 'function') {
    origAddEventListener('message', function (ev) {
      if (tornDown || !ev || ev.source !== window) return;
      var data = ev.data;
      if (!data || data.type !== 'PROXY_PORT_REFRESH_REQUEST') return;
      try {
        portRefreshSeq++;
        var nextSessionId = String(target.sessionId || 'agy-rc') + '-r' + portRefreshSeq;
        var nextChannel = new MessageChannel();
        var prevPort = hostPort;
        sessionId = nextSessionId;
        hostPort = nextChannel.port1;
        bindHostPort(hostPort);
        try { if (prevPort && typeof prevPort.close === 'function') prevPort.close(); } catch (_) {}
        window.postMessage({
          type: 'PROXY_PORT_REFRESH',
          portSessionId: nextSessionId
        }, resolvePostTargetOrigin(), [nextChannel.port2]);
      } catch (_) {}
    });

    origAddEventListener('pagehide', function () {
      tornDown = true;
      if (reconnectTimer) {
        try { clearTimeout(reconnectTimer); } catch (_) {}
        reconnectTimer = null;
      }
      if (ws) {
        try { ws.close(1000, 'pagehide'); } catch (_) {}
        ws = null;
      }
    });
  }

  // Start loopback WebSocket immediately so it is warm by the time main.js sends its first RPC.
  ensureWebSocket();

  // Safety fallback in case c0d listener was wrapped/bound indirectly
  setTimeout(function () {
    if (!handshakeSent) {
      dispatchInitialConfig();
    }
  }, 1500);
}

installNativeRemoteTransport();

/* -------------------------------------------------------------------------
 * Remote Desktop Android API Keys (BYOK) Native Bridge Helpers
 *
 * Strictly uses window.AgyRemoteBridge (token-gated via
 * window.__AG_REMOTE_BRIDGE_TOKEN__ / window.__AGY_REMOTE_BRIDGE_TOKEN__),
 * guarding cleanly on older APKs where Remote BYOK methods are absent.
 * ------------------------------------------------------------------------- */

var remoteByokPending = {};
var remoteByokReqSeq = 0;
var remoteByokListeners = [];
var remoteByokCachedState = null;
var remoteByokLastActive = false;
var remoteByokLastActiveUrl = '';
var remoteByokLastModelCount = 0;
var remoteByokLastRefreshAt = 0;

function getRemoteByokBridge() {
  if (typeof window === 'undefined') return { api: null, token: '' };
  if (window.AgyRemoteBridge) {
    return {
      api: window.AgyRemoteBridge,
      token: window.__AG_REMOTE_BRIDGE_TOKEN__ || window.__AGY_REMOTE_BRIDGE_TOKEN__ || ''
    };
  }
  if (window.Android && typeof window.Android.getRemoteByokState === 'function') {
    return {
      api: window.Android,
      token: window.__AG_NATIVE_BRIDGE_TOKEN__ || ''
    };
  }
  return { api: null, token: '' };
}

function isRemoteByokSupported() {
  var b = getRemoteByokBridge();
  return !!(b.api
    && typeof b.api.getRemoteByokState === 'function'
    && typeof b.api.enableRemoteByokAsync === 'function'
    && typeof b.api.disableRemoteByokAsync === 'function');
}

function parseRemoteByokPayload(raw) {
  if (raw && typeof raw === 'object') return raw;
  if (typeof raw === 'string' && raw.trim()) {
    try {
      var parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object') return parsed;
    } catch (_) {}
  }
  return null;
}

function normalizeRemoteByokState(raw) {
  var src = parseRemoteByokPayload(raw) || {};
  var ips = [];
  if (Array.isArray(src.detectedLanIps)) {
    var seen = {};
    for (var i = 0; i < src.detectedLanIps.length && ips.length < 16; i++) {
      var item = typeof src.detectedLanIps[i] === 'string' ? src.detectedLanIps[i].trim() : '';
      if (item && !seen[item]) {
        seen[item] = true;
        ips.push(item);
      }
    }
  }
  var modelCount = 0;
  if (typeof src.modelCount === 'number' && isFinite(src.modelCount) && src.modelCount > 0) {
    modelCount = Math.floor(src.modelCount);
  }
  var mode = src.mode === 'lan' ? 'lan' : 'loopback';
  var msg = typeof src.message === 'string'
    ? src.message
    : (typeof src.error === 'string' ? src.error : '');
  return {
    ok: typeof src.ok === 'boolean' ? src.ok : true,
    enabled: !!src.enabled,
    active: !!src.active,
    busy: !!src.busy,
    mode: mode,
    autoSync: !!src.autoSync,
    lanHostOverride: typeof src.lanHostOverride === 'string' ? src.lanHostOverride : '',
    detectedLanIps: ips,
    activeUrl: typeof src.activeUrl === 'string' ? src.activeUrl : '',
    modelCount: modelCount,
    hasAndroidProfiles: !!src.hasAndroidProfiles,
    status: (typeof src.status === 'string' && src.status) ? src.status : 'idle',
    message: msg,
    boqBlocked: !!src.boqBlocked
  };
}

function applyRemoteByokStateUpdate(rawState, opts) {
  var next = normalizeRemoteByokState(rawState);
  var prevActive = remoteByokLastActive;
  var prevActiveUrl = remoteByokLastActiveUrl;
  var prevModelCount = remoteByokLastModelCount;
  var hadCache = remoteByokCachedState !== null;

  remoteByokCachedState = next;
  if (next.ok !== false || next.active === false) {
    remoteByokLastActive = !!next.active;
    remoteByokLastActiveUrl = next.activeUrl;
    remoteByokLastModelCount = next.modelCount;
  }

  if (opts && opts.allowRefresh) {
    var activeChanged = (prevActive !== next.active);
    var syncedWhileActive = (!activeChanged && next.active && !next.busy && next.ok !== false && (
      opts.fromExplicitResult
      || (hadCache && (next.activeUrl !== prevActiveUrl || next.modelCount !== prevModelCount))
    ));
    if (activeChanged) {
      remoteByokLastRefreshAt = Date.now();
      if (typeof window.__agUserStatusRefresh === 'function') {
        try { window.__agUserStatusRefresh(); } catch (_) {}
      }
    } else if (syncedWhileActive && (Date.now() - remoteByokLastRefreshAt >= 350)) {
      remoteByokLastRefreshAt = Date.now();
      if (typeof window.__agUserStatusRefresh === 'function') {
        try { window.__agUserStatusRefresh(); } catch (_) {}
      }
    }
  }

  if (!opts || opts.notify !== false) {
    var listeners = remoteByokListeners.slice();
    for (var i = 0; i < listeners.length; i++) {
      try { listeners[i](next); } catch (_) {}
    }
  }
  return next;
}

function getRemoteByokState() {
  var b = getRemoteByokBridge();
  if (!b.api || typeof b.api.getRemoteByokState !== 'function') {
    return normalizeRemoteByokState({ ok: false, status: 'unavailable', message: '' });
  }
  try {
    var raw = b.api.getRemoteByokState(b.token);
    var parsed = parseRemoteByokPayload(raw);
    if (!parsed) {
      return normalizeRemoteByokState({ ok: false, status: 'error', message: 'Invalid Remote BYOK state response' });
    }
    return applyRemoteByokStateUpdate(parsed, { allowRefresh: false, notify: false });
  } catch (e) {
    return normalizeRemoteByokState({
      ok: false,
      status: 'error',
      message: (e && e.message) || 'Failed to read Remote BYOK state'
    });
  }
}

function sanitizeRemoteByokPrefsInput(prefs) {
  var src = (prefs && typeof prefs === 'object') ? prefs : {};
  var out = {};
  if (src.mode === 'lan' || src.mode === 'loopback') {
    out.mode = src.mode;
  }
  if (typeof src.autoSync === 'boolean') {
    out.autoSync = src.autoSync;
  }
  if (typeof src.lanHostOverride === 'string') {
    out.lanHostOverride = src.lanHostOverride.trim();
  }
  return out;
}

function saveRemoteByokPrefs(prefs) {
  var b = getRemoteByokBridge();
  var payload = sanitizeRemoteByokPrefsInput(prefs);
  if (!b.api || typeof b.api.saveRemoteByokPrefs !== 'function') {
    return normalizeRemoteByokState({
      ok: false,
      mode: payload.mode || 'loopback',
      autoSync: !!payload.autoSync,
      lanHostOverride: payload.lanHostOverride || '',
      status: 'unavailable',
      message: 'Remote BYOK preferences unavailable on this Android app version.'
    });
  }
  try {
    var raw = b.api.saveRemoteByokPrefs(b.token, JSON.stringify(payload));
    var parsed = parseRemoteByokPayload(raw);
    if (!parsed) {
      return normalizeRemoteByokState({ ok: false, status: 'error', message: 'Failed to save Remote BYOK preferences' });
    }
    return applyRemoteByokStateUpdate(parsed, { allowRefresh: false, notify: true });
  } catch (e) {
    return normalizeRemoteByokState({
      ok: false,
      status: 'error',
      message: (e && e.message) || 'Failed to save Remote BYOK preferences'
    });
  }
}

function buildRemoteByokFallbackError(message) {
  var base = remoteByokCachedState ? Object.assign({}, remoteByokCachedState) : {};
  base.ok = false;
  base.busy = false;
  base.status = 'error';
  base.message = message;
  return normalizeRemoteByokState(base);
}

function enableRemoteByok(options) {
  return new Promise(function (resolve) {
    var b = getRemoteByokBridge();
    if (!b.api || typeof b.api.enableRemoteByokAsync !== 'function') {
      resolve(buildRemoteByokFallbackError('Remote BYOK bridge unavailable on this Android app version.'));
      return;
    }
    var reqId = 'rc-byok-en-' + (++remoteByokReqSeq) + '-' + Date.now();
    var payload = sanitizeRemoteByokPrefsInput(options);
    var timer = setTimeout(function () {
      if (remoteByokPending[reqId]) {
        delete remoteByokPending[reqId];
        var errState = applyRemoteByokStateUpdate(
          buildRemoteByokFallbackError('Timed out enabling Android API Keys on Desktop.'),
          { allowRefresh: false, notify: true }
        );
        resolve(errState);
      }
    }, 45000);
    remoteByokPending[reqId] = function (stateObj) {
      clearTimeout(timer);
      resolve(stateObj);
    };
    try {
      b.api.enableRemoteByokAsync(b.token, JSON.stringify(payload), reqId);
    } catch (e) {
      clearTimeout(timer);
      delete remoteByokPending[reqId];
      var errState = applyRemoteByokStateUpdate(
        buildRemoteByokFallbackError((e && e.message) || 'Failed to start Android API Key sync.'),
        { allowRefresh: false, notify: true }
      );
      resolve(errState);
    }
  });
}

function disableRemoteByok() {
  return new Promise(function (resolve) {
    var b = getRemoteByokBridge();
    if (!b.api || typeof b.api.disableRemoteByokAsync !== 'function') {
      resolve(buildRemoteByokFallbackError('Remote BYOK bridge unavailable on this Android app version.'));
      return;
    }
    var reqId = 'rc-byok-dis-' + (++remoteByokReqSeq) + '-' + Date.now();
    var timer = setTimeout(function () {
      if (remoteByokPending[reqId]) {
        delete remoteByokPending[reqId];
        var errState = applyRemoteByokStateUpdate(
          buildRemoteByokFallbackError('Timed out disabling Android API Keys on Desktop.'),
          { allowRefresh: false, notify: true }
        );
        resolve(errState);
      }
    }, 20000);
    remoteByokPending[reqId] = function (stateObj) {
      clearTimeout(timer);
      resolve(stateObj);
    };
    try {
      b.api.disableRemoteByokAsync(b.token, reqId);
    } catch (e) {
      clearTimeout(timer);
      delete remoteByokPending[reqId];
      var errState = applyRemoteByokStateUpdate(
        buildRemoteByokFallbackError((e && e.message) || 'Failed to disable Android API Keys on Desktop.'),
        { allowRefresh: false, notify: true }
      );
      resolve(errState);
    }
  });
}

function onRemoteByokStateChange(listener) {
  if (typeof listener !== 'function') {
    return function () {};
  }
  if (remoteByokListeners.indexOf(listener) === -1) {
    remoteByokListeners.push(listener);
  }
  return function unsubscribe() {
    var idx = remoteByokListeners.indexOf(listener);
    if (idx !== -1) {
      remoteByokListeners.splice(idx, 1);
    }
  };
}

if (typeof window !== 'undefined') {
  window.__onAgRemoteByokResult = function (requestId, stateObj) {
    var normalized = applyRemoteByokStateUpdate(stateObj, {
      allowRefresh: true,
      fromExplicitResult: true,
      notify: true
    });
    var cb = remoteByokPending[requestId];
    if (cb) {
      delete remoteByokPending[requestId];
      cb(normalized);
    }
  };

  window.__onAgRemoteByokStateChanged = function (stateObj, forceRefresh) {
    applyRemoteByokStateUpdate(stateObj, {
      allowRefresh: true,
      fromExplicitResult: !!forceRefresh,
      notify: true
    });
  };
}

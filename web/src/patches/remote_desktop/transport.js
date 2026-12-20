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
  var listenerMatched = false;
  var portTransferred = false;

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
    if (tornDown || window.__initialConfigReceived) return;
    if (portTransferred) {
      // An earlier fallback fired before main.js registered its INITIAL_CONFIG listener;
      // mint a fresh transferable MessageChannel so main.js receives a live port.
      var freshChannel = new MessageChannel();
      var prevHost = hostPort;
      hostPort = freshChannel.port1;
      clientPort = freshChannel.port2;
      bindHostPort(hostPort);
      try { if (prevHost && typeof prevHost.close === 'function') prevHost.close(); } catch (_) {}
    }
    handshakeSent = true;
    portTransferred = true;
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
    if (!listenerMatched && !window.__initialConfigReceived && type === 'message' && typeof listener === 'function') {
      try {
        var src = Function.prototype.toString.call(listener);
        if (src.indexOf('INITIAL_CONFIG') !== -1) {
          listenerMatched = true;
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

  // Safety fallback in case c0d listener was wrapped/bound indirectly.
  // Wait until DOMContentLoaded when still parsing so <script defer src="./generated/main.js">
  // has executed before firing a blind fallback.
  function scheduleFallbackHandshake() {
    setTimeout(function () {
      if (!listenerMatched && !handshakeSent && !window.__initialConfigReceived) {
        dispatchInitialConfig();
      }
    }, 1500);
  }
  if (typeof document !== 'undefined' && document.readyState === 'loading' && typeof document.addEventListener === 'function') {
    document.addEventListener('DOMContentLoaded', scheduleFallbackHandshake, { once: true });
  } else {
    scheduleFallbackHandshake();
  }
}

installNativeRemoteTransport();

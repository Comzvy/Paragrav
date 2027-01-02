/**
 * Paragrav Desktop synchronous bridge shim (`window.Android`, `window.AndroidBridge`,
 * `window.Paragrav`, `window.dialog`) and SSE native-to-JS event receiver.
 *
 * Injected in <head> BEFORE `theme-bootstrap.js` so all 145 bridge
 * methods work synchronously with exact Android return types over same-origin
 * loopback HTTP (`POST /__paragrav_bridge/<method>`).
 */
(function (global) {
  'use strict';

  if (global.__agDesktopBridge && global.__agDesktopBridge.__installed) {
    return;
  }

  var BRIDGE_PREFIX = '/__paragrav_bridge/';
  var EVENTS_PATH = '/__paragrav_events';
  var UNAUTHORIZED_JSON = '{"ok":false,"error":"Unauthorized bridge call"}';
  var UNAUTHORIZED_SWITCH_JSON = '{"ok":false,"switched":false,"error":"Unauthorized bridge call"}';

  // Exact 145-method Paragrav Desktop bridge contract:
  //   kind: 'void' | 'bool' | 'string' | 'json'
  //   noToken: true for the 5 no-token getters/helpers
  //   fallback: default value returned if transport/network fails
  //   unauth: fallback value when unauthorized (401) with empty payload
  var METHOD_SPECS = {
    // --- No-token getters / helpers (5) ---
    getTheme: {
      kind: 'string',
      noToken: true,
      fallback: function () { return global.__AG_RESOLVED_THEME__ || 'dark'; }
    },
    getSystemTheme: {
      kind: 'string',
      noToken: true,
      fallback: function () { return global.__AG_SYSTEM_THEME__ || 'dark'; }
    },
    isDesktopMode: {
      kind: 'bool',
      noToken: true,
      fallback: function () { return true; }
    },
    isVoiceRecognitionAvailable: {
      kind: 'bool',
      noToken: true,
      fallback: function () { return false; }
    },
    performTouchHaptic: {
      kind: 'void',
      noToken: true
    },

    // --- UI, Navigation, Files & Feedback ---
    onUiReady: { kind: 'void' },
    onUiError: { kind: 'void' },
    openDirectoryPicker: { kind: 'void' },
    openAgentBrowser: { kind: 'bool', fallback: false },
    openLocalFile: { kind: 'bool', fallback: false },
    setDesktopMode: { kind: 'void' },

    // --- Theme ---
    setTheme: { kind: 'bool', fallback: false },
    setThemeByUser: { kind: 'bool', fallback: false },
    onVisualThemeChanged: { kind: 'void' },

    // --- AI / BYOK ---
    isHybridAiMode: { kind: 'bool', fallback: false },
    enterLocalByokMode: { kind: 'bool', fallback: false },
    getAiConfig: { kind: 'json', fallback: '{}', unauth: '{}' },
    saveAiConfig: { kind: 'bool', fallback: false },
    getAiSlotMap: { kind: 'json', fallback: '{}', unauth: '{}' },
    saveAiSlotMap: { kind: 'bool', fallback: false },
    fetchAiModels: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    testAiProfile: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    testAiProfileAsync: { kind: 'void' },
    fetchAiProfileUsageAsync: { kind: 'void' },
    getAiProfileHealth: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    resetAiProfileHealth: { kind: 'bool', fallback: false },
    getAiTelemetry: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    resetAiTelemetry: { kind: 'bool', fallback: false },

    // --- Local LLM / Hugging Face / LiteRT-LM ---
    getLocalLlmState: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    installLocalLlmRuntime: { kind: 'void' },
    installLiteRtRuntime: { kind: 'void' },
    searchHuggingFaceModels: { kind: 'void' },
    searchHuggingFaceModelsWithFormat: { kind: 'void' },
    openLocalModelFilePicker: { kind: 'bool', fallback: false },
    scanExternalLocalModels: { kind: 'void' },
    importLocalModelPath: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    listHuggingFaceRepoFiles: { kind: 'void' },
    downloadLocalLlmModel: { kind: 'void' },
    cancelLocalLlmDownload: { kind: 'bool', fallback: false },
    deleteLocalLlmModel: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    startLocalLlmServer: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    startLocalLlmServerWithOptions: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    stopLocalLlmServer: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    saveLocalLlmSettings: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },

    // --- Google Accounts OAuth ---
    getGoogleAccounts: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    beginAddGoogleAccount: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    resumeOrAddGoogleAccount: { kind: 'json', fallback: UNAUTHORIZED_SWITCH_JSON, unauth: UNAUTHORIZED_SWITCH_JSON },
    cancelAddGoogleAccount: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    switchGoogleAccount: { kind: 'json', fallback: UNAUTHORIZED_SWITCH_JSON, unauth: UNAUTHORIZED_SWITCH_JSON },
    removeGoogleAccount: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    setGoogleAccountEnabled: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    moveGoogleAccountPriority: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    resetGoogleAccountCooldown: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    saveGoogleAccountSettings: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    reportGoogleQuotaExhausted: { kind: 'json', fallback: UNAUTHORIZED_SWITCH_JSON, unauth: UNAUTHORIZED_SWITCH_JSON },
    syncGoogleAccountMetadata: { kind: 'void' },
    syncGoogleAccountQuotaDetails: { kind: 'void' },
    openFullScreenAccount: { kind: 'bool', fallback: false },

    // --- CommandCode Multi-Account ---
    getCommandCodeAccounts: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    beginCommandCodeLogin: { kind: 'bool', fallback: false },
    switchCommandCodeAccount: { kind: 'bool', fallback: false },
    removeCommandCodeAccount: { kind: 'bool', fallback: false },
    syncCommandCodeQuota: { kind: 'bool', fallback: false },

    // --- OpenCode Multi-Account ---
    getOpenCodeAccounts: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    beginOpenCodeLogin: { kind: 'bool', fallback: false },
    addOpenCodeApiKey: { kind: 'bool', fallback: false },
    importOpenCodeAuthFile: { kind: 'bool', fallback: false },
    switchOpenCodeAccount: { kind: 'bool', fallback: false },
    removeOpenCodeAccount: { kind: 'bool', fallback: false },

    // --- xAI / Grok Build Multi-Account ---
    getXaiAccounts: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    beginXaiOAuthLogin: { kind: 'bool', fallback: false },
    openXaiConsole: { kind: 'bool', fallback: false },
    addXaiApiKey: { kind: 'bool', fallback: false },
    switchXaiAccount: { kind: 'bool', fallback: false },
    removeXaiAccount: { kind: 'bool', fallback: false },
    saveXaiBillingConfig: { kind: 'bool', fallback: false },
    syncXaiQuota: { kind: 'bool', fallback: false },

    // --- ChatGPT Account ---
    getChatGptAccounts: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    beginChatGptOAuthLogin: { kind: 'bool', fallback: false },
    addChatGptApiKey: { kind: 'bool', fallback: false },
    openChatGptConsole: { kind: 'bool', fallback: false },
    switchChatGptAccount: { kind: 'bool', fallback: false },
    removeChatGptAccount: { kind: 'bool', fallback: false },

    // --- Claude Console Account ---
    getClaudeAccounts: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    addClaudeApiKey: { kind: 'bool', fallback: false },
    openClaudeConsole: { kind: 'bool', fallback: false },
    switchClaudeAccount: { kind: 'bool', fallback: false },
    removeClaudeAccount: { kind: 'bool', fallback: false },

    // --- Engine & Voice ---
    checkEngineReady: { kind: 'bool', fallback: false },
    startVoiceRecognition: { kind: 'bool', fallback: false },
    stopVoiceRecognition: { kind: 'void' },
    cancelVoiceRecognition: { kind: 'void' },
    transcribeAudio: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    speakText: { kind: 'void' },
    stopSpeaking: { kind: 'void' },

    // --- Catalogue & Local Plugins ---
    listInstalledCatalogue: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    installCatalogueItem: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    uninstallCatalogueItem: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    restartCoreForCatalogue: { kind: 'bool', fallback: false },
    installLocalPlugin: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    removeLocalPlugin: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },

    // --- Remote Desktop ---
    getRemoteConfig: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    saveRemoteDesktop: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    deleteRemoteDesktop: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    setRemotePreferences: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    connectRemoteDesktop: { kind: 'bool', fallback: false },
    getRemoteWorkspaceState: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    fetchRemoteInstancesAsync: { kind: 'void' },
    switchToLocalWorkspace: { kind: 'void' },
    disconnectRemoteDesktop: { kind: 'void' },

    // --- Haptics, Toast, Clipboard, Terminal Context, Notifications & Download ---
    performHapticFeedback: { kind: 'void' },
    showToast: { kind: 'void' },
    copyToClipboard: { kind: 'bool', fallback: false },
    readClipboard: { kind: 'string', fallback: '', unauth: '' },
    setTerminalContextActive: { kind: 'void' },
    hasNotificationPermission: { kind: 'bool', fallback: false },
    requestNotificationPermission: { kind: 'bool', fallback: false },
    showAgentNotification: { kind: 'bool', fallback: false },
    cancelAgentNotification: { kind: 'void' },
    cancelAgentNotificationsForConversation: { kind: 'void' },
    isAppInForeground: { kind: 'bool', fallback: true },
    saveBlob: { kind: 'void' },
    getClientStorageItems: { kind: 'json', fallback: '{}', unauth: '{}' },
    updateClientStorageItems: { kind: 'bool', fallback: false },

    // --- Windows 11 Desktop Chrome, Zoom, Fullscreen, DevTools & Prefs (11) ---
    desktopStartDrag: { kind: 'void' },
    desktopMinimize: { kind: 'void' },
    desktopToggleMaximize: { kind: 'bool', fallback: false },
    desktopClose: { kind: 'void' },
    desktopToggleFullscreen: { kind: 'bool', fallback: false },
    desktopSetZoom: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    desktopGetWindowState: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    desktopOpenDevTools: { kind: 'bool', fallback: false },
    desktopRestartCore: { kind: 'bool', fallback: false },
    desktopSetPref: { kind: 'bool', fallback: false },
    desktopGetPrefs: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },

    // --- Windows Desktop Remote Control Host & QR Pairing Server (3) ---
    desktopGetRemoteHostState: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    desktopSetRemoteHostEnabled: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    desktopRotateRemoteHostToken: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },

    // --- Windows Desktop Native Notification RPC (1) ---
    desktopShowNotification: { kind: 'bool', fallback: false },

    // --- Dual-Engine OpenCode Switcher (6) ---
    getEngineStatus: { kind: 'json', fallback: UNAUTHORIZED_JSON, unauth: UNAUTHORIZED_JSON },
    switchEngine: { kind: 'bool', fallback: false },
    installOpenCodeBinary: { kind: 'bool', fallback: false },
    cancelOpenCodeInstall: { kind: 'bool', fallback: false },
    importOpenCodeBinary: { kind: 'bool', fallback: false },
    syncOpenCodeConfig: { kind: 'bool', fallback: false }
  };

  // Canonical allowlist of 24 native->JS callbacks expected by web/src/** + Windows desktop chrome.
  var ALLOWED_CALLBACKS = {
    __onDirectoryPicked: true,
    __agOnSystemThemeChanged: true,
    __onAgAiProfileTestResult: true,
    __onAgAiProfileUsageResult: true,
    __onAgAiProfileSwitched: true,
    __onAgCommandCodeLoginResult: true,
    __onAgCommandCodeQuotaResult: true,
    __onAgOpenCodeLoginResult: true,
    __onAgXaiLoginResult: true,
    __onAgXaiQuotaResult: true,
    __onAgChatGptLoginResult: true,
    __onAgClaudeLoginResult: true,
    __onAgLocalLlmEvent: true,
    __onAgLocalLlmSearchResult: true,
    __onAgLocalLlmFilesResult: true,
    __onAgLocalLlmScanResult: true,
    __onAgCatalogueEvent: true,
    __onAgRemoteInstancesResult: true,
    __onAgRemoteConnectResult: true,
    __onAgWorkspaceState: true,
    __onAgVoiceEvent: true,
    __onAgNotificationClick: true,
    __onAgNotificationPermissionResult: true,
    __onAgWindowStateChanged: true,
    __agDesktopShortcut: true,
    __onAgAmbientThemeChanged: true
  };

  function resolveFallback(spec, isUnauth) {
    if (!spec || spec.kind === 'void') return undefined;
    if (isUnauth && spec.unauth !== undefined) {
      return typeof spec.unauth === 'function' ? spec.unauth() : spec.unauth;
    }
    if (spec.fallback !== undefined) {
      return typeof spec.fallback === 'function' ? spec.fallback() : spec.fallback;
    }
    if (spec.kind === 'bool') return false;
    if (spec.kind === 'string') return '';
    if (spec.kind === 'json') return '{}';
    return undefined;
  }

  function unwrapValue(spec, payload, httpStatus) {
    var isUnauth = httpStatus === 401 || httpStatus === 403;
    if (!spec || spec.kind === 'void') {
      return undefined;
    }
    if (payload && Object.prototype.hasOwnProperty.call(payload, 'value') && payload.value !== undefined && payload.value !== null) {
      var v = payload.value;
      if (spec.kind === 'bool') {
        return Boolean(v);
      }
      if (spec.kind === 'string') {
        return String(v);
      }
      if (spec.kind === 'json') {
        return typeof v === 'string' ? v : JSON.stringify(v);
      }
      return v;
    }
    return resolveFallback(spec, isUnauth);
  }

  function emitAgentNotificationToastEvent(method, args) {
    if (typeof global.dispatchEvent !== 'function' || typeof global.CustomEvent !== 'function') return;
    try {
      var detail = null;
      if (method === 'showAgentNotification') {
        detail = {
          tag: typeof args[1] === 'string' ? args[1] : '',
          title: typeof args[2] === 'string' ? args[2] : 'Paragrav',
          body: typeof args[3] === 'string' ? args[3] : '',
          silent: Boolean(args[4]),
          cascadeId: typeof args[5] === 'string' ? args[5] : ''
        };
      } else if (method === 'desktopShowNotification') {
        var raw = args[1];
        var obj = typeof raw === 'string' ? JSON.parse(raw) : (raw && typeof raw === 'object' ? raw : null);
        if (obj) {
          detail = {
            tag: typeof obj.tag === 'string' ? obj.tag : '',
            title: typeof obj.title === 'string' ? obj.title : 'Paragrav',
            body: typeof obj.body === 'string' ? obj.body : '',
            silent: Boolean(obj.silent),
            cascadeId: typeof obj.cascadeId === 'string' ? obj.cascadeId : ''
          };
        }
      }
      if (detail && (detail.title || detail.body)) {
        global.dispatchEvent(new global.CustomEvent('paragrav:agent-notification', { detail: detail }));
      }
    } catch (_) {}
  }

  function invokeSync(method, spec, rawArgs) {
    var args = Array.prototype.slice.call(rawArgs);
    var headerToken = '';
    if (spec.noToken) {
      headerToken = typeof global.__AG_NATIVE_BRIDGE_TOKEN__ === 'string'
        ? global.__AG_NATIVE_BRIDGE_TOKEN__
        : '';
    } else if (args.length > 0 && typeof args[0] === 'string') {
      headerToken = args[0];
    }

    try {
      var xhr = new global.XMLHttpRequest();
      xhr.open('POST', BRIDGE_PREFIX + encodeURIComponent(method), false);
      xhr.setRequestHeader('Content-Type', 'application/json');
      if (headerToken) {
        xhr.setRequestHeader('X-Paragrav-Bridge-Token', headerToken);
      }
      xhr.send(JSON.stringify({ args: args }));

      var parsed = null;
      if (xhr.responseText) {
        try {
          parsed = JSON.parse(xhr.responseText);
        } catch (_parseErr) {
          parsed = null;
        }
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        var result = unwrapValue(spec, parsed, xhr.status);
        if (result === true && (method === 'showAgentNotification' || method === 'desktopShowNotification')) {
          emitAgentNotificationToastEvent(method, args);
        }
        return result;
      }
      if (xhr.status === 401 || xhr.status === 403) {
        return unwrapValue(spec, parsed, xhr.status);
      }
      return resolveFallback(spec, false);
    } catch (_xhrErr) {
      return resolveFallback(spec, false);
    }
  }

  var bridge = {};
  var methodNames = Object.keys(METHOD_SPECS);
  for (var i = 0; i < methodNames.length; i++) {
    (function (name, spec) {
      bridge[name] = function () {
        return invokeSync(name, spec, arguments);
      };
    })(methodNames[i], METHOD_SPECS[methodNames[i]]);
  }

  // Expose all three aliases expected by Paragrav web/src/** and Desktop code.
  global.Android = bridge;
  global.AndroidBridge = bridge;
  global.Paragrav = bridge;

  // Route loopback sidecar iframe URLs (e.g. Swarm board on http://localhost:<port>/...)
  // through same-origin /__paragrav_sidecar/<port>/... so SameSite=Strict auth cookies
  // and static assets (styles.css, app.js, WebSockets) load cleanly inside WebView2.
  var sidecarSecrets = {};
  function sidecarTokenFromUrl(parsed) {
    try {
      return parsed.searchParams.get('token') || '';
    } catch (_) {
      return '';
    }
  }
  function registerSidecarPort(port, token) {
    if (sidecarSecrets[port]) return sidecarSecrets[port];
    try {
      var xhr = new global.XMLHttpRequest();
      xhr.open('POST', '/__paragrav_sidecar/register', false);
      xhr.setRequestHeader('Content-Type', 'application/json');
      var headerToken = typeof global.__AG_NATIVE_BRIDGE_TOKEN__ === 'string'
        ? global.__AG_NATIVE_BRIDGE_TOKEN__
        : '';
      if (headerToken) {
        xhr.setRequestHeader('X-Paragrav-Bridge-Token', headerToken);
      }
      xhr.send(JSON.stringify({ port: port, token: token || '' }));
      if (xhr.status >= 200 && xhr.status < 300 && xhr.responseText) {
        var parsed = JSON.parse(xhr.responseText);
        if (parsed && parsed.secret) {
          sidecarSecrets[port] = String(parsed.secret);
          return sidecarSecrets[port];
        }
      }
    } catch (_) {}
    return '';
  }
  function withSidecarSecret(url, secret) {
    if (!secret || typeof url !== 'string' || !url) return url;
    if (url.indexOf('ag_wb=') >= 0) return url;
    var hash = '';
    var hashIdx = url.indexOf('#');
    if (hashIdx >= 0) {
      hash = url.slice(hashIdx);
      url = url.slice(0, hashIdx);
    }
    return url + (url.indexOf('?') >= 0 ? '&' : '?') + 'ag_wb=' + encodeURIComponent(secret) + hash;
  }
  function rewriteSidecarUrl(rawUrl) {
    if (typeof rawUrl !== 'string' || !rawUrl) return rawUrl;
    var trimmed = rawUrl.trim();
    if (!trimmed) return rawUrl;
    try {
      var loc = global.location;
      if (!loc || !loc.origin) return rawUrl;
      var parsed = new global.URL(trimmed, loc.href);
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return rawUrl;
      var host = String(parsed.hostname || '').toLowerCase();
      if (host !== '127.0.0.1' && host !== 'localhost' && host !== '::1' && host !== '[::1]') {
        return rawUrl;
      }
      var port = parseInt(parsed.port || '', 10);
      if (!port || port < 1024 || port > 65535) return rawUrl;
      var selfPort = parseInt(loc.port || '', 10);
      if (selfPort && port === selfPort) return rawUrl;
      if ((port >= 45157 && port <= 45172) || (port >= 45257 && port <= 45274)) {
        return rawUrl;
      }
      var path = parsed.pathname || '/';
      if (path.indexOf('/__paragrav_sidecar/') === 0) return rawUrl;
      if (path.charAt(0) !== '/') path = '/' + path;
      var secret = registerSidecarPort(port, sidecarTokenFromUrl(parsed));
      if (!secret) return rawUrl;
      return withSidecarSecret(
        loc.origin + '/__paragrav_sidecar/' + port + path + (parsed.search || '') + (parsed.hash || ''),
        secret
      );
    } catch (_) {
      return rawUrl;
    }
  }
  global.__agRewriteSidecarUrl = rewriteSidecarUrl;

  // Zero-latency Windows 11 integrated titlebar drag helper:
  // posts directly to WebView2 UI thread for instant Aero Snap (no sync XHR lag),
  // falling back cleanly to window.Android.desktopStartDrag(token).
  global.__agStartWindowDrag = function () {
    try {
      if (global.chrome && global.chrome.webview && typeof global.chrome.webview.postMessage === 'function') {
        global.chrome.webview.postMessage('{"paragrav":"drag"}');
        return true;
      }
    } catch (_) {}
    try {
      if (typeof bridge.desktopStartDrag === 'function') {
        bridge.desktopStartDrag(global.__AG_NATIVE_BRIDGE_TOKEN__ || '');
        return true;
      }
    } catch (_) {}
    return false;
  };

  // Native Windows File Explorer directory picker helper (returns Promise<string|null>).
  // Supports both legacy Paragrav `window.dialog.showOpenDialog()` (-> string|null)
  // and Electron-style `window.dialog.showOpenDialog({ properties: ['openDirectory'] })`
  // (-> { canceled: boolean, filePaths: string[] }).
  function pickNativeFolder() {
    return new Promise(function (resolve) {
      var settled = false;
      var prev = global.__onDirectoryPicked;
      var cleanup = function () {
        if (global.__onDirectoryPicked === handler) {
          if (typeof prev === 'function' && prev !== handler) {
            global.__onDirectoryPicked = prev;
          } else {
            delete global.__onDirectoryPicked;
          }
        }
      };
      var handler = function (path) {
        if (settled) return;
        settled = true;
        cleanup();
        var clean = (typeof path === 'string' && path.trim()) ? path.trim() : null;
        resolve(clean);
      };
      global.__onDirectoryPicked = handler;
      if (global.Android && typeof global.Android.openDirectoryPicker === 'function') {
        try {
          global.Android.openDirectoryPicker(global.__AG_NATIVE_BRIDGE_TOKEN__ || '');
        } catch (_e) {
          if (!settled) {
            settled = true;
            cleanup();
            resolve(null);
          }
        }
      } else {
        settled = true;
        cleanup();
        resolve(null);
      }
    });
  }
  global.__agPickNativeFolder = pickNativeFolder;

  global.dialog = {
    showOpenDialog: function (opts) {
      return pickNativeFolder().then(function (path) {
        if (opts && typeof opts === 'object') {
          return path ? { canceled: false, filePaths: [path] } : { canceled: true, filePaths: [] };
        }
        return path;
      });
    }
  };

  var seenEventIds = Object.create(null);
  var seenEventRing = [];
  var MAX_SEEN_EVENTS = 256;

  function markEventSeen(eventId) {
    if (typeof eventId !== 'number' || !isFinite(eventId) || eventId <= 0) return false;
    var key = String(eventId);
    if (seenEventIds[key]) return true;
    seenEventIds[key] = true;
    seenEventRing.push(key);
    if (seenEventRing.length > MAX_SEEN_EVENTS) {
      var oldest = seenEventRing.shift();
      if (oldest) delete seenEventIds[oldest];
    }
    return false;
  }

  function dispatchBridgeEvent(ev) {
    if (!ev || typeof ev !== 'object') return false;
    if (markEventSeen(ev.eventId)) return false;
    var cbName = typeof ev.callback === 'string' ? ev.callback : '';
    if (!cbName || !ALLOWED_CALLBACKS[cbName]) return false;
    var args = Array.isArray(ev.args) ? ev.args : [];

    // Keep cached system theme synchronized before notifying theme-bootstrap/theme_sync.
    if (cbName === '__agOnSystemThemeChanged' && args.length > 0) {
      var nextSys = String(args[0] || '').toLowerCase();
      if (nextSys === 'dark' || nextSys === 'light') {
        global.__AG_SYSTEM_THEME__ = nextSys;
      }
    }
    if (cbName === '__onAgWindowStateChanged' && args.length > 0 && args[0] && typeof args[0] === 'object') {
      global.__AG_LAST_WINDOW_STATE__ = args[0];
    }
    if (cbName === '__onAgAmbientThemeChanged' && args.length > 0 && args[0] && typeof args[0] === 'object') {
      global.__AG_AMBIENT_THEME__ = args[0];
      try {
        if (global.__agAmbientTheme && typeof global.__agAmbientTheme.applyHostUpdate === 'function') {
          global.__agAmbientTheme.applyHostUpdate(args[0]);
        }
      } catch (_) {}
    }

    var fn = global[cbName];
    var dispatched = false;
    if (typeof fn === 'function') {
      try {
        fn.apply(global, args);
        dispatched = true;
      } catch (err) {
        try {
          console.warn('[Paragrav Desktop] callback error in ' + cbName + ':', err);
        } catch (_) {}
      }
    }
    if (cbName === '__onAgWindowStateChanged' || cbName === '__agDesktopShortcut') {
      try {
        if (typeof global.dispatchEvent === 'function' && typeof global.CustomEvent === 'function') {
          var evName = cbName === '__onAgWindowStateChanged' ? 'paragrav:window-state' : 'paragrav:shortcut';
          global.dispatchEvent(new global.CustomEvent(evName, { detail: args[0] }));
          dispatched = true;
        }
      } catch (_) {}
    }
    return dispatched;
  }

  // Persistent auto-reconnecting EventSource for native->JS callbacks.
  var eventSource = null;
  var reconnectTimer = 0;
  var reconnectDelayMs = 500;
  var unloading = false;

  function closeEvents() {
    if (reconnectTimer) {
      clearTimeout(reconnectTimer);
      reconnectTimer = 0;
    }
    if (eventSource) {
      try { eventSource.close(); } catch (_) {}
      eventSource = null;
    }
  }

  function scheduleReconnect() {
    if (unloading || reconnectTimer) return;
    var delay = reconnectDelayMs;
    reconnectDelayMs = Math.min(5000, Math.round(reconnectDelayMs * 1.6));
    reconnectTimer = setTimeout(function () {
      reconnectTimer = 0;
      connectEvents();
    }, delay);
  }

  function connectEvents() {
    if (unloading || typeof global.EventSource !== 'function') return;
    var token = typeof global.__AG_NATIVE_BRIDGE_TOKEN__ === 'string'
      ? global.__AG_NATIVE_BRIDGE_TOKEN__
      : '';
    if (!token) return;

    closeEvents();
    var url = EVENTS_PATH + '?token=' + encodeURIComponent(token);
    try {
      var es = new global.EventSource(url);
      eventSource = es;
      es.onopen = function () {
        reconnectDelayMs = 500;
      };
      es.onmessage = function (msg) {
        if (!msg || !msg.data) return;
        try {
          var payload = JSON.parse(msg.data);
          dispatchBridgeEvent(payload);
        } catch (_) {}
      };
      es.onerror = function () {
        if (eventSource === es) {
          closeEvents();
          scheduleReconnect();
        }
      };
    } catch (_) {
      scheduleReconnect();
    }
  }

  if (typeof global.addEventListener === 'function') {
    global.addEventListener('beforeunload', function () {
      unloading = true;
      closeEvents();
    });
    global.addEventListener('pagehide', function () {
      unloading = true;
      closeEvents();
    });
  }

  connectEvents();

  global.__agDesktopBridge = {
    __installed: true,
    version: '1.1.3',
    methodCount: methodNames.length,
    methods: methodNames.slice(),
    callbacks: Object.keys(ALLOWED_CALLBACKS),
    dispatchEvent: dispatchBridgeEvent,
    rewriteSidecarUrl: rewriteSidecarUrl,
    pickNativeFolder: pickNativeFolder,
    reconnectEvents: connectEvents,
    closeEvents: closeEvents
  };
})(typeof window !== 'undefined' ? window : this);

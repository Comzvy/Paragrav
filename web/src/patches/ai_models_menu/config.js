/**
 * patches/ai_models_menu/config.js - State, default provider catalog, and bridge I/O.
 *
 * First fragment of patches/ai_models_menu.js: owns the guard and shared scope.
 */
'use strict';

if (window.__agAiModels && window.__agAiModels.__installed) {
  return;
}

var STORAGE_KEY = 'agy_ai_models_config_v1';
var devSessionConfig = null;

function isRemoteControlMode() {
  return Boolean(typeof window !== 'undefined' && window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl);
}

function getRemoteBridgeToken() {
  if (typeof window !== 'undefined' && window.__AG_REMOTE_BRIDGE_TOKEN__ !== undefined && window.__AG_REMOTE_BRIDGE_TOKEN__ !== null) {
    return String(window.__AG_REMOTE_BRIDGE_TOKEN__);
  }
  return '';
}

function getRemoteTargetName() {
  if (remoteDesktopAiState && remoteDesktopAiState.desktopName) {
    return String(remoteDesktopAiState.desktopName);
  }
  if (typeof window !== 'undefined' && window.__AG_REMOTE_TARGET__ && window.__AG_REMOTE_TARGET__.name) {
    return String(window.__AG_REMOTE_TARGET__.name);
  }
  return 'Desktop';
}

function hasRemoteDesktopAiBridge() {
  return Boolean(
    isRemoteControlMode() &&
    typeof window !== 'undefined' &&
    window.AgyRemoteBridge &&
    typeof window.AgyRemoteBridge.loadRemoteDesktopAiConfigAsync === 'function'
  );
}

function hasRemoteDesktopLocalAiBridge() {
  return Boolean(
    isRemoteControlMode() &&
    typeof window !== 'undefined' &&
    window.AgyRemoteBridge &&
    typeof window.AgyRemoteBridge.invokeRemoteDesktopLocalAiAsync === 'function'
  );
}

var remoteDesktopAiState = {
  loaded: false,
  loading: false,
  supported: true,
  localAiCapable: null,
  source: '',
  desktopProduct: '',
  desktopName: '',
  gatewayPort: 0,
  error: '',
  config: null,
  slotMap: {}
};

var pendingRemoteDesktopAiReqs = {};
var remoteDesktopAiReqSeq = 0;
var pendingRemoteLocalAiReqs = {};
var remoteLocalAiReqSeq = 0;
var activeModalRemoteStateListener = null;
var activeLocalAiRemoteStateListener = null;
var remoteDesktopAutoLoadTriggered = false;

function refreshInlineAiSummaries() {
  try {
    if (typeof document === 'undefined' || !document.querySelectorAll) return;
    var summaryEls = document.querySelectorAll('[data-agy-ai-summary="1"]');
    for (var i = 0; i < summaryEls.length; i++) {
      if (typeof getActiveSummaryText === 'function') {
        summaryEls[i].textContent = getActiveSummaryText();
      }
    }
  } catch (_) {}
}

function triggerLiveAiCatalogRefresh() {
  invalidateModelDisplayCache();
  refreshInlineAiSummaries();
  var invoked = false;
  try {
    if (typeof window !== 'undefined' &&
        window.__agGoogleAccounts &&
        typeof window.__agGoogleAccounts.refreshCatalog === 'function') {
      var r = window.__agGoogleAccounts.refreshCatalog();
      if (r && typeof r.catch === 'function') r.catch(function () {});
      invoked = true;
    }
  } catch (_) {}
  try {
    if (!invoked && typeof window !== 'undefined' && typeof window.__agUserStatusRefresh === 'function') {
      var r2 = window.__agUserStatusRefresh();
      if (r2 && typeof r2.catch === 'function') r2.catch(function () {});
      invoked = true;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof CustomEvent === 'function') {
      window.dispatchEvent(new CustomEvent('agy:hybrid-orch-changed'));
    }
  } catch (_) {}
  return invoked;
}

function triggerRemoteDesktopUserStatusRefresh(delayedRetry) {
  try {
    if (typeof window !== 'undefined' && typeof window.__agUserStatusRefresh === 'function') {
      window.__agUserStatusRefresh();
      if (delayedRetry) {
        setTimeout(function () {
          try {
            if (typeof window.__agUserStatusRefresh === 'function') {
              window.__agUserStatusRefresh();
            }
          } catch (_) {}
        }, 2600);
      }
    }
  } catch (_) {}
}

function applyRemoteDesktopAiSnapshot(rawSnapshot, triggerRefresh) {
  if (!rawSnapshot) return null;
  var parsed = null;
  try {
    parsed = typeof rawSnapshot === 'string' ? JSON.parse(rawSnapshot) : rawSnapshot;
  } catch (_) {
    return null;
  }
  if (!parsed || typeof parsed !== 'object') return null;

  var isLoaded = parsed.loaded === true || parsed.saved === true || (parsed.ok === true && (parsed.config || parsed.supported === false));
  if (isLoaded) {
    remoteDesktopAiState.loaded = true;
    remoteDesktopAiState.loading = false;
    remoteDesktopAiState.supported = parsed.supported !== false;
    if (typeof parsed.localAiCapable === 'boolean') {
      remoteDesktopAiState.localAiCapable = parsed.localAiCapable;
    }
    remoteDesktopAiState.source = parsed.source ? String(parsed.source) : remoteDesktopAiState.source;
    remoteDesktopAiState.desktopProduct = parsed.desktopProduct ? String(parsed.desktopProduct) : remoteDesktopAiState.desktopProduct;
    if (parsed.desktopName) {
      remoteDesktopAiState.desktopName = String(parsed.desktopName);
    }
    if (typeof parsed.gatewayPort === 'number' && parsed.gatewayPort > 0) {
      remoteDesktopAiState.gatewayPort = parsed.gatewayPort;
    }
    remoteDesktopAiState.error = parsed.error ? String(parsed.error) : '';
    if (parsed.config && typeof parsed.config === 'object') {
      remoteDesktopAiState.config = parsed.config;
    }
    if (parsed.slotMap && typeof parsed.slotMap === 'object') {
      var smRes = validateSlotMap(parsed.slotMap);
      if (smRes.ok) {
        remoteDesktopAiState.slotMap = smRes.slotMap;
      }
    }
    invalidateModelDisplayCache();
    refreshInlineAiSummaries();
    if (typeof activeModalRemoteStateListener === 'function') {
      try { activeModalRemoteStateListener(parsed); } catch (_) {}
    }
  } else if (parsed.ok === false && parsed.error) {
    remoteDesktopAiState.loading = false;
    remoteDesktopAiState.error = String(parsed.error);
  }

  if (triggerRefresh) {
    triggerRemoteDesktopUserStatusRefresh(parsed.cloudCodeSynced === false);
  }
  return parsed;
}

function hydrateRemoteDesktopAiCacheSync() {
  if (!isRemoteControlMode() || remoteDesktopAiState.loaded) return;
  try {
    if (typeof window !== 'undefined' && window.AgyRemoteBridge &&
        typeof window.AgyRemoteBridge.getCachedRemoteDesktopAiConfig === 'function') {
      var raw = window.AgyRemoteBridge.getCachedRemoteDesktopAiConfig(getRemoteBridgeToken());
      if (raw) {
        applyRemoteDesktopAiSnapshot(raw, false);
      }
    }
  } catch (_) {}
}

window.__onAgRemoteDesktopAiConfigChanged = function (snapshot, triggerRefresh) {
  applyRemoteDesktopAiSnapshot(snapshot, Boolean(triggerRefresh));
};

window.__onAgRemoteDesktopAiConfigResult = function (requestId, res, triggerRefresh) {
  var key = String(requestId || '');
  var parsed = applyRemoteDesktopAiSnapshot(res, Boolean(triggerRefresh));
  if (!parsed) {
    try {
      parsed = typeof res === 'string' ? JSON.parse(res) : (res || { ok: false, error: 'Empty response' });
    } catch (e) {
      parsed = { ok: false, error: String(e && e.message ? e.message : e) };
    }
  }
  var entry = pendingRemoteDesktopAiReqs[key];
  if (!entry) return;
  delete pendingRemoteDesktopAiReqs[key];
  if (entry.timer) clearTimeout(entry.timer);
  entry.resolve(parsed);
};

var prevOnRemoteLocalAiStateChanged = window.__onAgRemoteDesktopLocalAiStateChanged;
window.__onAgRemoteDesktopLocalAiStateChanged = function (snapshot) {
  if (typeof prevOnRemoteLocalAiStateChanged === 'function' && prevOnRemoteLocalAiStateChanged !== window.__onAgRemoteDesktopLocalAiStateChanged) {
    try { prevOnRemoteLocalAiStateChanged.apply(this, arguments); } catch (_) {}
  }
  var parsed = null;
  try {
    parsed = typeof snapshot === 'string' ? JSON.parse(snapshot) : snapshot;
  } catch (_) {
    parsed = null;
  }
  if (parsed && typeof parsed === 'object') {
    if (typeof parsed.capable === 'boolean') {
      remoteDesktopAiState.localAiCapable = parsed.capable;
    }
    if (typeof activeLocalAiRemoteStateListener === 'function') {
      try { activeLocalAiRemoteStateListener(parsed); } catch (_) {}
    }
  }
};

var prevOnRemoteLocalAiResult = window.__onAgRemoteDesktopLocalAiResult;
window.__onAgRemoteDesktopLocalAiResult = function (requestId, res) {
  var key = String(requestId || '');
  var entry = pendingRemoteLocalAiReqs[key];
  if (entry) {
    delete pendingRemoteLocalAiReqs[key];
    if (entry.timer) clearTimeout(entry.timer);
    var parsed = null;
    try {
      parsed = typeof res === 'string' ? JSON.parse(res) : (res || { ok: false, error: 'Empty response' });
    } catch (e) {
      parsed = { ok: false, error: String(e && e.message ? e.message : e) };
    }
    if (parsed && typeof parsed === 'object' && typeof parsed.capable === 'boolean') {
      remoteDesktopAiState.localAiCapable = parsed.capable;
    }
    entry.resolve(parsed);
  }
  if (typeof prevOnRemoteLocalAiResult === 'function' && prevOnRemoteLocalAiResult !== window.__onAgRemoteDesktopLocalAiResult) {
    try { prevOnRemoteLocalAiResult.apply(this, arguments); } catch (_) {}
  }
};

function getCachedRemoteDesktopLocalAiStateSync() {
  if (!hasRemoteDesktopLocalAiBridge()) return null;
  try {
    if (typeof window.AgyRemoteBridge.getRemoteDesktopLocalAiState === 'function') {
      var raw = window.AgyRemoteBridge.getRemoteDesktopLocalAiState(getRemoteBridgeToken());
      if (raw) {
        return typeof raw === 'string' ? JSON.parse(raw) : raw;
      }
    }
  } catch (_) {}
  return null;
}

function invokeRemoteDesktopLocalAi(action, params, timeoutMs) {
  if (!hasRemoteDesktopLocalAiBridge()) {
    return Promise.resolve({
      ok: false,
      capable: false,
      error: 'Remote Desktop Local AI bridge requires a newer Paragrav Android build.'
    });
  }
  var ms = (typeof timeoutMs === 'number' && timeoutMs > 0) ? timeoutMs : 25000;
  return new Promise(function (resolve) {
    var reqId = 'rlai_ui_' + (++remoteLocalAiReqSeq) + '_' + Date.now();
    var timer = setTimeout(function () {
      if (pendingRemoteLocalAiReqs[reqId]) {
        delete pendingRemoteLocalAiReqs[reqId];
        resolve({
          ok: false,
          capable: true,
          timedOut: true,
          action: action,
          error: 'Timed out waiting for Paragrav Desktop (' + action + ').'
        });
      }
    }, ms);
    pendingRemoteLocalAiReqs[reqId] = { resolve: resolve, timer: timer };
    try {
      var reqStr = JSON.stringify({
        action: String(action || ''),
        params: (params && typeof params === 'object') ? params : {}
      });
      window.AgyRemoteBridge.invokeRemoteDesktopLocalAiAsync(getRemoteBridgeToken(), reqId, reqStr);
    } catch (e) {
      delete pendingRemoteLocalAiReqs[reqId];
      clearTimeout(timer);
      resolve({
        ok: false,
        capable: true,
        action: action,
        error: String(e && e.message ? e.message : e)
      });
    }
  });
}

function loadRemoteDesktopAiConfigAsync() {
  if (!hasRemoteDesktopAiBridge()) {
    return Promise.resolve({
      ok: false,
      loaded: false,
      supported: false,
      error: 'Remote Desktop BYOK bridge requires a newer Paragrav Android build.'
    });
  }
  remoteDesktopAiState.loading = true;
  return new Promise(function (resolve) {
    var reqId = 'rd_load_' + (++remoteDesktopAiReqSeq) + '_' + Date.now();
    var timer = setTimeout(function () {
      if (pendingRemoteDesktopAiReqs[reqId]) {
        delete pendingRemoteDesktopAiReqs[reqId];
        remoteDesktopAiState.loading = false;
        resolve({ ok: false, error: 'Timed out loading API Key configuration from Desktop.' });
      }
    }, 20000);
    pendingRemoteDesktopAiReqs[reqId] = { resolve: resolve, timer: timer };
    try {
      window.AgyRemoteBridge.loadRemoteDesktopAiConfigAsync(getRemoteBridgeToken(), reqId);
    } catch (e) {
      delete pendingRemoteDesktopAiReqs[reqId];
      clearTimeout(timer);
      remoteDesktopAiState.loading = false;
      resolve({ ok: false, error: String(e && e.message ? e.message : e) });
    }
  });
}

function saveRemoteDesktopAiConfigAsync(cfg, slotMap) {
  invalidateModelDisplayCache();
  purgeLegacyLocalStorage();
  if (!hasRemoteDesktopAiBridge() || typeof window.AgyRemoteBridge.saveRemoteDesktopAiConfigAsync !== 'function') {
    return Promise.resolve({
      ok: false,
      error: 'Remote Desktop BYOK save bridge is unavailable.'
    });
  }
  return new Promise(function (resolve) {
    var reqId = 'rd_save_' + (++remoteDesktopAiReqSeq) + '_' + Date.now();
    var timer = setTimeout(function () {
      if (pendingRemoteDesktopAiReqs[reqId]) {
        delete pendingRemoteDesktopAiReqs[reqId];
        resolve({ ok: false, error: 'Timed out saving API Key configuration to Desktop.' });
      }
    }, 25000);
    pendingRemoteDesktopAiReqs[reqId] = { resolve: resolve, timer: timer };
    try {
      var cfgStr = JSON.stringify(cfg);
      var slotsStr = JSON.stringify(slotMap || remoteDesktopAiState.slotMap || {});
      window.AgyRemoteBridge.saveRemoteDesktopAiConfigAsync(getRemoteBridgeToken(), reqId, cfgStr, slotsStr);
    } catch (e) {
      delete pendingRemoteDesktopAiReqs[reqId];
      clearTimeout(timer);
      resolve({ ok: false, error: String(e && e.message ? e.message : e) });
    }
  });
}

function hasNativeAiConfigReader() {
  return !!(window.Android && typeof window.Android.getAiConfig === 'function') || hasRemoteDesktopAiBridge();
}

function hasNativeAiConfigWriter() {
  return !!(window.Android && typeof window.Android.saveAiConfig === 'function') || hasRemoteDesktopAiBridge();
}

function purgeLegacyLocalStorage() {
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.removeItem === 'function') {
      localStorage.removeItem(STORAGE_KEY);
    }
  } catch (_) {}
}

function stripSecretsFromConfig(cfg) {
  if (!cfg || typeof cfg !== 'object') return getDefaultConfig();
  var copy = JSON.parse(JSON.stringify(cfg));
  if (typeof copy.apiKey === 'string') copy.apiKey = '';
  if (copy.customHeaders && typeof copy.customHeaders === 'object') copy.customHeaders = {};
  if (Array.isArray(copy.profiles)) {
    copy.profiles.forEach(function (p) {
      if (!p || typeof p !== 'object') return;
      p.apiKey = '';
      p.customHeaders = {};
    });
  }
  if (copy.providers && typeof copy.providers === 'object') {
    Object.keys(copy.providers).forEach(function (pid) {
      var prov = copy.providers[pid];
      if (!prov || typeof prov !== 'object') return;
      prov.apiKey = '';
      prov.customHeaders = {};
    });
  }
  return copy;
}

function hasPlaintextSecrets(cfg) {
  if (!cfg || typeof cfg !== 'object') return false;
  if (typeof cfg.apiKey === 'string' && cfg.apiKey.trim()) return true;
  if (cfg.customHeaders && typeof cfg.customHeaders === 'object' && Object.keys(cfg.customHeaders).length > 0) return true;
  if (Array.isArray(cfg.profiles)) {
    for (var i = 0; i < cfg.profiles.length; i++) {
      var p = cfg.profiles[i];
      if (!p || typeof p !== 'object') continue;
      if (typeof p.apiKey === 'string' && p.apiKey.trim()) return true;
      if (p.customHeaders && typeof p.customHeaders === 'object' && Object.keys(p.customHeaders).length > 0) return true;
    }
  }
  if (cfg.providers && typeof cfg.providers === 'object') {
    var keys = Object.keys(cfg.providers);
    for (var j = 0; j < keys.length; j++) {
      var prov = cfg.providers[keys[j]];
      if (!prov || typeof prov !== 'object') continue;
      if (typeof prov.apiKey === 'string' && prov.apiKey.trim()) return true;
      if (prov.customHeaders && typeof prov.customHeaders === 'object' && Object.keys(prov.customHeaders).length > 0) return true;
    }
  }
  return false;
}

function saveSanitizedLocalCache(cfg) {
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.setItem === 'function') {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(stripSecretsFromConfig(cfg)));
    }
  } catch (_) {}
}

function scrubLegacyLocalStorageOnInit() {
  if (hasNativeAiConfigReader() || hasNativeAiConfigWriter()) {
    // AndroidBridge SharedPreferences is the single source of truth for BYOK secrets.
    purgeLegacyLocalStorage();
    return;
  }
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.getItem === 'function') {
      var raw = localStorage.getItem(STORAGE_KEY);
      if (raw) {
        var parsed = JSON.parse(raw);
        if (hasPlaintextSecrets(parsed)) {
          saveSanitizedLocalCache(parsed);
        }
      }
    }
  } catch (_) {
    purgeLegacyLocalStorage();
  }
}

var PROVIDER_ORDER = [
  'gemini',
  'openrouter',
  'openai',
  'anthropic',
  'custom_anthropic',
  'deepseek',
  'groq',
  'xai',
  'mistral',
  'commandcode',
  'opencode',
  'custom'
];

var PROVIDER_META = {
  gemini: {
    id: 'gemini',
    shortName: 'Gemini API',
    badge: 'Google AI Studio',
    placeholderKey: 'AIzaSy...',
    helpText: 'Get a free or paid API key from aistudio.google.com/apikey'
  },
  openrouter: {
    id: 'openrouter',
    shortName: 'OpenRouter',
    badge: 'Multi-Model',
    placeholderKey: 'sk-or-v1-...',
    helpText: 'Use a single API key from openrouter.ai/keys for Claude, Gemini, GPT, DeepSeek, Llama, and Qwen'
  },
  openai: {
    id: 'openai',
    shortName: 'OpenAI',
    badge: 'GPT / o-series',
    placeholderKey: 'sk-proj-...',
    helpText: 'Get your API key from platform.openai.com/api-keys'
  },
  anthropic: {
    id: 'anthropic',
    shortName: 'Anthropic Claude',
    badge: 'Claude 4.5 / 4',
    placeholderKey: 'sk-ant-api03-...',
    helpText: 'Official Anthropic Claude API or custom Anthropic base URL using native /v1/messages protocol'
  },
  custom_anthropic: {
    id: 'custom_anthropic',
    shortName: 'Custom Anthropic',
    badge: 'Anthropic /v1/messages',
    placeholderKey: 'sk-ant-... or proxy token (optional)',
    helpText: 'Connect any Anthropic Messages API (/v1/messages) compatible endpoint, proxy, or relay (Claude Proxy, LiteLLM, Bedrock Gateway, Zhipu GLM, MiniMax, etc.)'
  },
  deepseek: {
    id: 'deepseek',
    shortName: 'DeepSeek',
    badge: 'V3 & R1',
    placeholderKey: 'sk-...',
    helpText: 'Get your API key from platform.deepseek.com/api_keys'
  },
  groq: {
    id: 'groq',
    shortName: 'Groq Cloud',
    badge: 'Fast LPU',
    placeholderKey: 'gsk_...',
    helpText: 'Get your API key from console.groq.com/keys'
  },
  xai: {
    id: 'xai',
    shortName: 'xAI (Grok)',
    badge: 'Grok 3',
    placeholderKey: 'xai-...',
    helpText: 'Get your API key from console.x.ai'
  },
  mistral: {
    id: 'mistral',
    shortName: 'Mistral / Codestral',
    badge: 'Coding',
    placeholderKey: '...',
    helpText: 'Get your API key from console.mistral.ai'
  },
  commandcode: {
    id: 'commandcode',
    shortName: 'CommandCode',
    badge: 'Account Sign-In',
    placeholderKey: 'cc-...',
    helpText: 'Sign in with your CommandCode account (commandcode.ai) to use included AI models'
  },
  opencode: {
    id: 'opencode',
    shortName: 'OpenCode',
    badge: 'Console API',
    placeholderKey: 'sk-...',
    helpText: 'Paste an OpenCode Console API key from opencode.ai/console to use OpenCode models.'
  },
  multi: {
    id: 'multi',
    shortName: 'Multi-Provider',
    badge: 'Combine All Keys',
    placeholderKey: '',
    helpText: 'Combines active models from all providers that have a configured API key into a single unified model selector.'
  },
  custom: {
    id: 'custom',
    shortName: 'Custom / Local',
    badge: 'OpenAI / Anthropic / GenAI',
    placeholderKey: 'sk-... (optional for local Ollama / Strata)',
    helpText: 'Connect any OpenAI-, Anthropic-, or Gemini-compatible server (Ollama, Strata, vLLM, LiteLLM, Together, Fireworks, etc.).'
  }
};

var ENDPOINT_PRESETS = {
  anthropic: [
    { label: 'Official Anthropic', baseUrl: 'https://api.anthropic.com/v1', wireProtocol: 'anthropic' },
    { label: 'Anthropic (OpenAI Compat)', baseUrl: 'https://api.anthropic.com/v1', wireProtocol: 'openai' }
  ],
  custom_anthropic: [
    { label: 'Anthropic Official', baseUrl: 'https://api.anthropic.com/v1', wireProtocol: 'anthropic' },
    { label: 'Strata Local (Anthropic)', baseUrl: 'http://127.0.0.1:8080', wireProtocol: 'anthropic' },
    { label: 'LiteLLM / Local Proxy', baseUrl: 'http://127.0.0.1:4000/v1', wireProtocol: 'anthropic' },
    { label: 'Zhipu GLM (Anthropic)', baseUrl: 'https://open.bigmodel.cn/api/anthropic/v1', wireProtocol: 'anthropic' },
    { label: 'MiniMax (Anthropic)', baseUrl: 'https://api.minimax.io/anthropic/v1', wireProtocol: 'anthropic' }
  ],
  custom: [
    { label: 'Ollama Local', baseUrl: 'http://127.0.0.1:11434/v1', wireProtocol: 'openai' },
    { label: 'Strata Local (OpenAI)', baseUrl: 'http://127.0.0.1:8080/v1', wireProtocol: 'openai' },
    { label: 'Strata Local (Anthropic)', baseUrl: 'http://127.0.0.1:8080', wireProtocol: 'anthropic' },
    { label: 'LiteLLM Proxy', baseUrl: 'http://127.0.0.1:4000/v1', wireProtocol: 'openai' },
    { label: 'Custom Anthropic (/v1/messages)', baseUrl: 'https://api.anthropic.com/v1', wireProtocol: 'anthropic' },
    { label: 'Custom Gemini (/v1beta)', baseUrl: 'https://generativelanguage.googleapis.com', wireProtocol: 'genai' }
  ]
};

function resolveEndpointPreviewUrl(providerId, rawBaseUrl, wireProtocol) {
  var url = String(rawBaseUrl || '').trim().replace(/\/+$/, '');
  if (!url) return '(enter a Base URL above)';
  var proto = String(wireProtocol || 'openai').toLowerCase();
  if (proto === 'anthropic') {
    if (url.endsWith('/messages')) return 'POST ' + url;
    if (url.endsWith('/chat/completions')) url = url.slice(0, -'/chat/completions'.length);
    if (url.endsWith('/v1') || url.endsWith('/v1beta') || url.endsWith('/anthropic')) {
      return 'POST ' + url + '/messages';
    }
    return 'POST ' + url + '/v1/messages';
  }
  if (proto === 'genai') {
    var base = url.endsWith('/v1beta') ? url : url + '/v1beta';
    return 'POST ' + base + '/models/{model}:streamGenerateContent';
  }
  if (url.endsWith('/chat/completions')) return 'POST ' + url;
  if (url.endsWith('/messages')) url = url.slice(0, -'/messages'.length);
  if (url.endsWith('/v1') || url.endsWith('/openai') || url.endsWith('/v1beta')) {
    return 'POST ' + url + '/chat/completions';
  }
  return 'POST ' + url + '/v1/chat/completions';
}

function getDefaultConfig() {
  return {
    schemaVersion: 2,
    enabled: false,
    activeProvider: 'gemini',
    activeProfileId: '',
    autoFailover: true,
    failoverCooldownSeconds: 300,
    multiProviderMode: false,
    profiles: [],
    providers: {
      gemini: {
        name: 'Google Gemini API',
        description: 'Use an API key from Google AI Studio (aistudio.google.com)',
        apiKey: '',
        baseUrl: 'https://generativelanguage.googleapis.com',
        wireProtocol: 'genai',
        customHeaders: {},
        models: [
          { modelId: 'gemini-2.5-pro', displayName: 'Gemini 2.5 Pro', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 65536, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'gemini-2.5-flash', displayName: 'Gemini 2.5 Flash', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 65536, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'gemini-2.5-flash-lite-preview-06-17', displayName: 'Gemini 2.5 Flash-Lite', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 65536, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'gemini-2.0-flash', displayName: 'Gemini 2.0 Flash', supportsThinking: false, enabled: true, maxTokens: 1048576, maxOutputTokens: 8192 }
        ]
      },
      openrouter: {
        name: 'OpenRouter (All AI Models)',
        description: 'Access hundreds of AI models (Claude, Gemini, GPT, DeepSeek, Llama, Qwen) with a single API key',
        apiKey: '',
        baseUrl: 'https://openrouter.ai/api/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'anthropic/claude-sonnet-4', displayName: 'Claude 4 Sonnet (OpenRouter)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'anthropic/claude-3.7-sonnet', displayName: 'Claude 3.7 Sonnet (OpenRouter)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'google/gemini-2.5-pro-preview', displayName: 'Gemini 2.5 Pro (OpenRouter)', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 65536, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'google/gemini-2.5-flash-preview', displayName: 'Gemini 2.5 Flash (OpenRouter)', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 65536, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'openai/gpt-4.1', displayName: 'GPT-4.1 (OpenRouter)', supportsThinking: false, enabled: true, maxTokens: 1047576, maxOutputTokens: 32768 },
          { modelId: 'deepseek/deepseek-r1', displayName: 'DeepSeek R1 (OpenRouter)', supportsThinking: true, enabled: true, maxTokens: 128000, maxOutputTokens: 32768, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'deepseek/deepseek-chat-v3-0324', displayName: 'DeepSeek V3 (OpenRouter)', supportsThinking: false, enabled: true, maxTokens: 128000, maxOutputTokens: 16384 },
          { modelId: 'qwen/qwq-32b', displayName: 'Qwen QwQ 32B (OpenRouter)', supportsThinking: true, enabled: true, maxTokens: 128000, maxOutputTokens: 16384, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' }
        ]
      },
      openai: {
        name: 'OpenAI',
        description: 'GPT-4.1, GPT-4o, o3, and o4-mini via OpenAI API Key',
        apiKey: '',
        baseUrl: 'https://api.openai.com/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'gpt-4.1', displayName: 'GPT-4.1', supportsThinking: false, enabled: true, maxTokens: 1047576, maxOutputTokens: 32768 },
          { modelId: 'gpt-4.1-mini', displayName: 'GPT-4.1 Mini', supportsThinking: false, enabled: true, maxTokens: 1047576, maxOutputTokens: 32768 },
          { modelId: 'gpt-4o', displayName: 'GPT-4o', supportsThinking: false, enabled: true, maxTokens: 128000, maxOutputTokens: 16384 },
          { modelId: 'o4-mini', displayName: 'OpenAI o4-mini (Reasoning)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 100000, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'o3', displayName: 'OpenAI o3 (Reasoning)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 100000, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' }
        ]
      },
      anthropic: {
        name: 'Anthropic Claude',
        description: 'Claude 4.5 / 4 Sonnet, Opus 4 & Claude 3.7 via Anthropic Messages API (/v1/messages)',
        apiKey: '',
        baseUrl: 'https://api.anthropic.com/v1',
        wireProtocol: 'anthropic',
        customHeaders: {},
        models: [
          { modelId: 'claude-sonnet-4-5-20250929', displayName: 'Claude 4.5 Sonnet', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-sonnet-4-20250514', displayName: 'Claude 4 Sonnet', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-opus-4-20250514', displayName: 'Claude 4 Opus', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 32000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-3-7-sonnet-latest', displayName: 'Claude 3.7 Sonnet', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-3-5-haiku-latest', displayName: 'Claude 3.5 Haiku', supportsThinking: false, enabled: true, maxTokens: 200000, maxOutputTokens: 8192 }
        ]
      },
      custom_anthropic: {
        name: 'Custom Anthropic Endpoint',
        description: 'Any Anthropic Messages API (/v1/messages) compatible endpoint, proxy, or relay',
        apiKey: '',
        baseUrl: 'https://api.anthropic.com/v1',
        wireProtocol: 'anthropic',
        customHeaders: {},
        models: [
          { modelId: 'claude-sonnet-4-5-20250929', displayName: 'Claude 4.5 Sonnet (Custom)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-sonnet-4-20250514', displayName: 'Claude 4 Sonnet (Custom)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-opus-4-20250514', displayName: 'Claude 4 Opus (Custom)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 32000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'claude-3-7-sonnet-latest', displayName: 'Claude 3.7 Sonnet (Custom)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['none', 'low', 'medium', 'high'], defaultEffort: 'medium' }
        ]
      },
      deepseek: {
        name: 'DeepSeek',
        description: 'Official DeepSeek V3 (Chat) & DeepSeek R1 (Reasoner)',
        apiKey: '',
        baseUrl: 'https://api.deepseek.com/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'deepseek-chat', displayName: 'DeepSeek V3 (Chat)', supportsThinking: false, enabled: true, maxTokens: 64000, maxOutputTokens: 8192 },
          { modelId: 'deepseek-reasoner', displayName: 'DeepSeek R1 (Reasoner)', supportsThinking: true, enabled: true, maxTokens: 64000, maxOutputTokens: 8192, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' }
        ]
      },
      groq: {
        name: 'Groq Cloud',
        description: 'Ultra-fast LPU inference for Llama 3.3, DeepSeek R1 Distill, and Qwen QwQ',
        apiKey: '',
        baseUrl: 'https://api.groq.com/openai/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'llama-3.3-70b-versatile', displayName: 'Llama 3.3 70B Versatile', supportsThinking: false, enabled: true, maxTokens: 128000, maxOutputTokens: 32768 },
          { modelId: 'deepseek-r1-distill-llama-70b', displayName: 'DeepSeek R1 Distill Llama 70B', supportsThinking: true, enabled: true, maxTokens: 128000, maxOutputTokens: 16384, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'qwen-qwq-32b', displayName: 'Qwen QwQ 32B', supportsThinking: true, enabled: true, maxTokens: 128000, maxOutputTokens: 16384, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'llama-3.1-8b-instant', displayName: 'Llama 3.1 8B Instant', supportsThinking: false, enabled: true, maxTokens: 128000, maxOutputTokens: 8192 }
        ]
      },
      xai: {
        name: 'xAI (Grok)',
        description: 'Grok 3 & Grok 3 Mini via xAI API Key',
        apiKey: '',
        baseUrl: 'https://api.x.ai/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'grok-3-beta', displayName: 'Grok 3', supportsThinking: false, enabled: true, maxTokens: 131072, maxOutputTokens: 16384 },
          { modelId: 'grok-3-mini-beta', displayName: 'Grok 3 Mini (Reasoning)', supportsThinking: true, enabled: true, maxTokens: 131072, maxOutputTokens: 16384, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' }
        ]
      },
      mistral: {
        name: 'Mistral AI / Codestral',
        description: 'Codestral & Mistral Large via Mistral API Key',
        apiKey: '',
        baseUrl: 'https://api.mistral.ai/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'codestral-latest', displayName: 'Codestral (Coding)', supportsThinking: false, enabled: true, maxTokens: 256000, maxOutputTokens: 16384 },
          { modelId: 'mistral-large-latest', displayName: 'Mistral Large', supportsThinking: false, enabled: true, maxTokens: 128000, maxOutputTokens: 16384 }
        ]
      },
      commandcode: {
        name: 'CommandCode Account',
        description: 'Sign in with your CommandCode account (commandcode.ai) to use included AI models',
        apiKey: '',
        baseUrl: 'https://api.commandcode.ai',
        wireProtocol: 'commandcode',
        customHeaders: {},
        models: [
          { modelId: 'deepseek/deepseek-v4.1-flash', displayName: 'DeepSeek V4.1 Flash', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 32768, supportedEfforts: ['none', 'low', 'high', 'max'], defaultEffort: 'high' },
          { modelId: 'deepseek/deepseek-v4-pro', displayName: 'DeepSeek V4 Pro', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 32768, supportedEfforts: ['none', 'high', 'max'], defaultEffort: 'high' },
          { modelId: 'moonshotai/Kimi-K3.1-Pro', displayName: 'Kimi K3.1 Pro', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 32768, supportedEfforts: ['low', 'high', 'max'], defaultEffort: 'high' },
          { modelId: 'z-ai/glm-5.3-flash', displayName: 'GLM-5.3 Flash', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 32768, supportedEfforts: ['low', 'high', 'max'], defaultEffort: 'high' },
          { modelId: 'claude-sonnet-5-5', displayName: 'Claude Sonnet 5.5', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 32768, supportedEfforts: ['low', 'medium', 'high', 'xhigh', 'max'], defaultEffort: 'medium' },
          { modelId: 'gpt-6.2-sol', displayName: 'GPT-6.2 Sol', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 32768, supportedEfforts: ['low', 'medium', 'high', 'xhigh', 'max'], defaultEffort: 'medium' }
        ]
      },
      opencode: {
        name: 'OpenCode Account',
        description: 'Sign in with an OpenCode Console API key (opencode.ai/console)',
        apiKey: '',
        baseUrl: 'https://opencode.ai/inference/openai/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'claude-sonnet-4-6', displayName: 'Claude Sonnet 4.6 (OpenCode)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 64000, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'gpt-5.2', displayName: 'GPT-5.2 (OpenCode)', supportsThinking: true, enabled: true, maxTokens: 400000, maxOutputTokens: 32768, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'gemini-3.5-flash', displayName: 'Gemini 3.5 Flash (OpenCode)', supportsThinking: true, enabled: true, maxTokens: 1048576, maxOutputTokens: 65536, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' },
          { modelId: 'glm-5.3', displayName: 'GLM-5.3 (OpenCode)', supportsThinking: true, enabled: true, maxTokens: 200000, maxOutputTokens: 32768, supportedEfforts: ['low', 'medium', 'high'], defaultEffort: 'medium' }
        ]
      },
      custom: {
        name: 'Custom Endpoint / Local LLM',
        description: 'OpenAI-, Anthropic-, or Gemini-compatible custom endpoint (Ollama, vLLM, LiteLLM, Together, etc.)',
        apiKey: '',
        baseUrl: 'http://127.0.0.1:11434/v1',
        wireProtocol: 'openai',
        customHeaders: {},
        models: [
          { modelId: 'qwen2.5-coder:7b', displayName: 'Qwen 2.5 Coder 7B (Local)', supportsThinking: false, enabled: true, maxTokens: 128000, maxOutputTokens: 8192 }
        ]
      }
    }
  };
}

function getBridgeToken() {
  if (typeof window !== 'undefined' && window.__agBridge && typeof window.__agBridge.getToken === 'function') {
    return window.__agBridge.getToken();
  }
  return (typeof window !== 'undefined' && window.__AG_NATIVE_BRIDGE_TOKEN__) || '';
}

function isKeylessProviderId(pid) {
  return pid === 'custom' || pid === 'custom_anthropic';
}

function generateProfileId() {
  return 'prof_' + Date.now().toString(36) + '_' + Math.random().toString(36).slice(2, 7);
}

function createProfileFromProvider(providerId, existingProfiles, defaultsObj) {
  var defs = defaultsObj || getDefaultConfig();
  var pid = (providerId && defs.providers[providerId]) ? providerId : 'gemini';
  var tmpl = defs.providers[pid];
  var list = Array.isArray(existingProfiles) ? existingProfiles : [];
  var sameCount = 0;
  list.forEach(function (p) {
    if (p && p.providerId === pid) sameCount++;
  });
  var meta = PROVIDER_META[pid] || { shortName: pid };
  var label = meta.shortName + ' #' + (sameCount + 1);
  return {
    id: generateProfileId(),
    name: label,
    providerId: pid,
    apiKey: '',
    baseUrl: tmpl.baseUrl || '',
    wireProtocol: tmpl.wireProtocol || 'openai',
    customHeaders: {},
    models: JSON.parse(JSON.stringify(tmpl.models || [])),
    enabled: true,
    priority: list.length
  };
}

function isManagedLocalProfile(p) {
  return Boolean(p && (p.managedLocalLlm === true || p.id === 'local-huggingface'));
}

function cloneProfile(srcProfile, existingProfiles) {
  var list = Array.isArray(existingProfiles) ? existingProfiles : [];
  var copy = JSON.parse(JSON.stringify(srcProfile));
  copy.id = generateProfileId();
  copy.name = (srcProfile.name || 'Profile') + ' (Copy)';
  copy.priority = list.length;
  if (copy.managedLocalLlm) delete copy.managedLocalLlm;
  return copy;
}

function maskApiKey(key) {
  var k = String(key || '').trim();
  if (!k) return 'No API Key';
  if (k.length <= 8) return '••••' + k.slice(-2);
  return k.slice(0, 6) + '••••' + k.slice(-4);
}

function syncLegacyProvidersFromProfiles(cfg) {
  if (!cfg || typeof cfg !== 'object') return;
  var profiles = Array.isArray(cfg.profiles) ? cfg.profiles : [];
  var activeProf = null;
  for (var i = 0; i < profiles.length; i++) {
    if (profiles[i] && profiles[i].id === cfg.activeProfileId) {
      activeProf = profiles[i];
      break;
    }
  }
  if (!activeProf && profiles.length > 0) activeProf = profiles[0];
  if (cfg.multiProviderMode) {
    cfg.activeProvider = 'multi';
  } else if (activeProf && activeProf.providerId) {
    cfg.activeProvider = activeProf.providerId;
  }
  profiles.forEach(function (p) {
    if (!p || !p.providerId) return;
    if (isManagedLocalProfile(p)) return;
    var dst = cfg.providers[p.providerId];
    if (!dst) return;
    var isActive = (p === activeProf);
    if (isActive || !dst.apiKey) {
      dst.apiKey = p.apiKey || '';
      if (p.baseUrl) dst.baseUrl = p.baseUrl;
      if (p.wireProtocol) dst.wireProtocol = p.wireProtocol;
      dst.customHeaders = p.customHeaders || {};
      if (Array.isArray(p.models) && p.models.length > 0) {
        dst.models = JSON.parse(JSON.stringify(p.models));
      }
    }
  });
}

function mergeConfigs(defaults, loaded) {
  if (!loaded || typeof loaded !== 'object') return defaults;
  var out = JSON.parse(JSON.stringify(defaults));
  if (typeof loaded.enabled === 'boolean') out.enabled = loaded.enabled;
  if (typeof loaded.activeProvider === 'string' && loaded.activeProvider) {
    out.activeProvider = loaded.activeProvider;
  }
  out.multiProviderMode = typeof loaded.multiProviderMode === 'boolean'
    ? loaded.multiProviderMode
    : (out.activeProvider === 'multi');
  out.autoFailover = typeof loaded.autoFailover === 'boolean' ? loaded.autoFailover : true;
  var cd = Number(loaded.failoverCooldownSeconds || 300);
  if (!cd || isNaN(cd) || cd < 30) cd = 300;
  if (cd > 86400) cd = 86400;
  out.failoverCooldownSeconds = Math.round(cd);

  if (loaded.providers && typeof loaded.providers === 'object') {
    Object.keys(loaded.providers).forEach(function (pid) {
      var src = loaded.providers[pid];
      if (!src || typeof src !== 'object') return;
      if (!out.providers[pid]) {
        out.providers[pid] = src;
        return;
      }
      var dst = out.providers[pid];
      if (typeof src.apiKey === 'string') dst.apiKey = src.apiKey;
      if (typeof src.baseUrl === 'string' && src.baseUrl.trim()) dst.baseUrl = src.baseUrl.trim();
      if (typeof src.wireProtocol === 'string' && src.wireProtocol.trim()) {
        var proto = normalizeWireProtocolAlias(src.wireProtocol) || src.wireProtocol.trim();
        if (pid === 'anthropic' && proto === 'openai' && dst.baseUrl.indexOf('api.anthropic.com') !== -1) {
          proto = 'anthropic';
        }
        dst.wireProtocol = proto;
      }
      if (src.customHeaders && typeof src.customHeaders === 'object' && !Array.isArray(src.customHeaders)) {
        dst.customHeaders = src.customHeaders;
      }
      if (Array.isArray(src.models) && src.models.length > 0) {
        dst.models = src.models;
      }
    });
  }

  if (Array.isArray(loaded.profiles) && loaded.profiles.length > 0) {
    out.profiles = loaded.profiles.map(function (sp, idx) {
      var pid = (sp && sp.providerId && out.providers[sp.providerId]) ? sp.providerId : 'custom';
      var tmpl = out.providers[pid] || out.providers.custom;
      var profId = (sp && sp.id) ? String(sp.id) : ('prof_' + idx + '_' + pid);
      var prof = {
        id: profId,
        name: (sp && sp.name && String(sp.name).trim()) ? String(sp.name).trim() : (tmpl.name || pid),
        providerId: pid,
        apiKey: (sp && typeof sp.apiKey === 'string') ? sp.apiKey : '',
        baseUrl: (sp && sp.baseUrl && String(sp.baseUrl).trim()) ? String(sp.baseUrl).trim() : (tmpl.baseUrl || ''),
        wireProtocol: (sp && sp.wireProtocol && String(sp.wireProtocol).trim()) ? (normalizeWireProtocolAlias(String(sp.wireProtocol)) || String(sp.wireProtocol).trim()) : (tmpl.wireProtocol || 'openai'),
        customHeaders: (sp && sp.customHeaders && typeof sp.customHeaders === 'object' && !Array.isArray(sp.customHeaders)) ? sp.customHeaders : {},
        models: (sp && Array.isArray(sp.models) && sp.models.length > 0) ? sp.models : JSON.parse(JSON.stringify(tmpl.models || [])),
        enabled: (sp && typeof sp.enabled === 'boolean') ? sp.enabled : true,
        priority: idx
      };
      var isLocalHf = (profId === 'local-huggingface') || Boolean(sp && sp.managedLocalLlm === true);
      if (sp && typeof sp.managedLocalLlm === 'boolean') {
        prof.managedLocalLlm = sp.managedLocalLlm;
      } else if (isLocalHf) {
        prof.managedLocalLlm = true;
      }
      if (sp && typeof sp.compactLocalPrompt === 'boolean') {
        prof.compactLocalPrompt = sp.compactLocalPrompt;
      } else if (isLocalHf) {
        prof.compactLocalPrompt = true;
      }
      if (sp && sp.maxLocalTools !== undefined && sp.maxLocalTools !== null) {
        var mlt = Number(sp.maxLocalTools);
        if (isFinite(mlt) && mlt >= 0) {
          prof.maxLocalTools = Math.round(mlt);
        }
      }
      return prof;
    });
  } else {
    // Auto-migrate v1 providers into v2 profiles
    var migrated = [];
    var order = [];
    if (out.activeProvider && out.activeProvider !== 'multi' && out.providers[out.activeProvider]) {
      order.push(out.activeProvider);
    }
    PROVIDER_ORDER.forEach(function (pid) {
      if (order.indexOf(pid) === -1) order.push(pid);
    });
    order.forEach(function (pid) {
      var prov = out.providers[pid];
      if (!prov) return;
      var key = (prov.apiKey || '').trim();
      var hasCh = prov.customHeaders && Object.keys(prov.customHeaders).length > 0;
      var activeCustom = out.enabled && pid === out.activeProvider && isKeylessProviderId(pid) && (prov.baseUrl || '').trim();
      if (!key && !hasCh && !activeCustom) return;
      migrated.push({
        id: 'migrated_' + pid,
        name: prov.name || pid,
        providerId: pid,
        apiKey: key,
        baseUrl: prov.baseUrl || '',
        wireProtocol: normalizeWireProtocolAlias(prov.wireProtocol) || prov.wireProtocol || 'openai',
        customHeaders: prov.customHeaders ? JSON.parse(JSON.stringify(prov.customHeaders)) : {},
        models: JSON.parse(JSON.stringify(prov.models || [])),
        enabled: true,
        priority: migrated.length
      });
    });
    out.profiles = migrated;
  }

  var activeId = typeof loaded.activeProfileId === 'string' ? loaded.activeProfileId : '';
  var foundActive = out.profiles.some(function (p) { return p && p.id === activeId; });
  if (!foundActive && out.profiles.length > 0) {
    var firstEnabled = out.profiles.find(function (p) { return p && p.enabled !== false; });
    activeId = firstEnabled ? firstEnabled.id : out.profiles[0].id;
  }
  out.activeProfileId = activeId;
  out.schemaVersion = 2;

  syncLegacyProvidersFromProfiles(out);
  return out;
}

function loadAiConfig() {
  var defaults = getDefaultConfig();
  if (isRemoteControlMode()) {
    purgeLegacyLocalStorage();
    hydrateRemoteDesktopAiCacheSync();
    if (remoteDesktopAiState.config && typeof remoteDesktopAiState.config === 'object') {
      return mergeConfigs(defaults, remoteDesktopAiState.config);
    }
    return defaults;
  }
  if (hasNativeAiConfigReader()) {
    purgeLegacyLocalStorage();
    try {
      var raw = window.Android.getAiConfig(getBridgeToken());
      if (raw && raw !== '{}') {
        var parsed = JSON.parse(raw);
        return mergeConfigs(defaults, parsed);
      }
    } catch (e) {
      console.warn('[AGY AI Models] Failed to read from AndroidBridge:', e);
    }
    return defaults;
  }
  if (devSessionConfig) {
    return mergeConfigs(defaults, JSON.parse(JSON.stringify(devSessionConfig)));
  }
  try {
    var local = localStorage.getItem(STORAGE_KEY);
    if (local) {
      var parsedLocal = JSON.parse(local);
      if (hasPlaintextSecrets(parsedLocal)) {
        saveSanitizedLocalCache(parsedLocal);
      }
      return mergeConfigs(defaults, stripSecretsFromConfig(parsedLocal));
    }
  } catch (_) {}
  return defaults;
}

function notifyAiConfigChanged() {
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof Event === 'function') {
      window.dispatchEvent(new Event('agy:ai-config-changed'));
    }
  } catch (_) {}
}

function saveAiConfigToBridge(cfg) {
  invalidateModelDisplayCache();
  if (isRemoteControlMode()) {
    purgeLegacyLocalStorage();
    try {
      remoteDesktopAiState.config = JSON.parse(JSON.stringify(cfg));
    } catch (_) {}
    var remoteOk = hasRemoteDesktopAiBridge();
    if (remoteOk) notifyAiConfigChanged();
    return remoteOk;
  }
  if (hasNativeAiConfigWriter()) {
    purgeLegacyLocalStorage();
    try {
      var jsonStr = JSON.stringify(cfg);
      var ok = Boolean(window.Android.saveAiConfig(getBridgeToken(), jsonStr));
      invalidateModelDisplayCache();
      if (window.__agGoogleAccounts && typeof window.__agGoogleAccounts.invalidateCache === 'function') {
        window.__agGoogleAccounts.invalidateCache();
      }
      if (ok) notifyAiConfigChanged();
      return ok;
    } catch (e) {
      console.error('[AGY AI Models] saveAiConfig error:', e);
      return false;
    }
  }
  // Standalone browser dev fallback: keep full config only in closure memory;
  // never persist plaintext apiKey or customHeaders into localStorage.
  try {
    devSessionConfig = JSON.parse(JSON.stringify(cfg));
  } catch (_) {}
  saveSanitizedLocalCache(cfg);
  notifyAiConfigChanged();
  return true;
}

function fetchProviderModelsFromBridge(providerId, baseUrl, apiKey, wireProtocol) {
  if (isRemoteControlMode() && window.AgyRemoteBridge &&
      typeof window.AgyRemoteBridge.fetchRemoteDesktopAiModelsAsync === 'function') {
    return new Promise(function (resolve) {
      try {
        var reqId = 'pt_' + (++profileTestSeq) + '_' + Date.now();
        var timer = setTimeout(function () {
          if (pendingProfileTests[reqId]) {
            delete pendingProfileTests[reqId];
            resolve({ ok: false, error: 'Model fetch timed out after 30s.' });
          }
        }, 30000);
        pendingProfileTests[reqId] = { resolve: resolve, timer: timer };
        window.AgyRemoteBridge.fetchRemoteDesktopAiModelsAsync(
          getRemoteBridgeToken(),
          reqId,
          String(providerId || ''),
          String(baseUrl || ''),
          String(apiKey || ''),
          String(wireProtocol || 'openai')
        );
      } catch (e) {
        resolve({ ok: false, error: String(e && e.message ? e.message : e) });
      }
    });
  }
  return new Promise(function (resolve) {
    setTimeout(function () {
      try {
        if (window.Android && typeof window.Android.fetchAiModels === 'function') {
          var resStr = window.Android.fetchAiModels(
            getBridgeToken(),
            String(providerId || ''),
            String(baseUrl || ''),
            String(apiKey || ''),
            String(wireProtocol || 'openai')
          );
          resolve(JSON.parse(resStr || '{"ok":false,"error":"Empty response"}'));
          return;
        }
      } catch (e) {
        resolve({ ok: false, error: String(e && e.message ? e.message : e) });
        return;
      }
      resolve({ ok: false, error: 'AI model discovery bridge is not available in this environment.' });
    }, 30);
  });
}

function formatDurationHuman(ms) {
  var totalSec = Math.max(1, Math.ceil(Number(ms || 0) / 1000));
  if (totalSec >= 3600) {
    var hours = Math.floor(totalSec / 3600);
    var mins = Math.floor((totalSec % 3600) / 60);
    return mins > 0 ? (hours + 'h ' + mins + 'm') : (hours + 'h');
  }
  if (totalSec >= 60) {
    var m = Math.floor(totalSec / 60);
    var s = totalSec % 60;
    return s > 0 ? (m + 'm ' + s + 's') : (m + 'm');
  }
  return totalSec + 's';
}

var pendingProfileTests = {};
var profileTestSeq = 0;

window.__onAgAiProfileTestResult = function (requestId, res) {
  var key = String(requestId || '');
  var entry = pendingProfileTests[key];
  if (!entry) return;
  delete pendingProfileTests[key];
  if (entry.timer) clearTimeout(entry.timer);
  try {
    var parsed = (typeof res === 'string') ? JSON.parse(res) : (res || { ok: false, error: 'Empty response' });
    entry.resolve(parsed);
  } catch (e) {
    entry.resolve({ ok: false, error: String(e && e.message ? e.message : e) });
  }
};

function testAiProfileAsyncViaBridge(profileId, providerId, baseUrl, apiKey, wireProtocol) {
  return new Promise(function (resolve) {
    try {
      if (isRemoteControlMode() && window.AgyRemoteBridge &&
          typeof window.AgyRemoteBridge.testRemoteDesktopAiProfileAsync === 'function') {
        var rReqId = 'pt_' + (++profileTestSeq) + '_' + Date.now();
        var rTimer = setTimeout(function () {
          if (pendingProfileTests[rReqId]) {
            delete pendingProfileTests[rReqId];
            resolve({ ok: false, error: 'Profile test timed out after 30s.' });
          }
        }, 30000);
        pendingProfileTests[rReqId] = { resolve: resolve, timer: rTimer };
        window.AgyRemoteBridge.testRemoteDesktopAiProfileAsync(
          getRemoteBridgeToken(),
          rReqId,
          String(profileId || ''),
          String(providerId || ''),
          String(baseUrl || ''),
          String(apiKey || ''),
          String(wireProtocol || 'openai')
        );
        return;
      }
      if (window.Android && typeof window.Android.testAiProfileAsync === 'function') {
        var reqId = 'pt_' + (++profileTestSeq) + '_' + Date.now();
        var timer = setTimeout(function () {
          if (pendingProfileTests[reqId]) {
            delete pendingProfileTests[reqId];
            resolve({ ok: false, error: 'Profile test timed out after 30s.' });
          }
        }, 30000);
        pendingProfileTests[reqId] = { resolve: resolve, timer: timer };
        window.Android.testAiProfileAsync(
          getBridgeToken(),
          reqId,
          String(profileId || ''),
          String(providerId || ''),
          String(baseUrl || ''),
          String(apiKey || ''),
          String(wireProtocol || 'openai')
        );
        return;
      }
      if (window.Android && typeof window.Android.testAiProfile === 'function') {
        setTimeout(function () {
          try {
            var syncRes = window.Android.testAiProfile(
              getBridgeToken(),
              String(profileId || ''),
              String(providerId || ''),
              String(baseUrl || ''),
              String(apiKey || ''),
              String(wireProtocol || 'openai')
            );
            resolve(JSON.parse(syncRes || '{"ok":false,"error":"Empty response"}'));
          } catch (e) {
            resolve({ ok: false, error: String(e && e.message ? e.message : e) });
          }
        }, 20);
        return;
      }
    } catch (e) {
      resolve({ ok: false, error: String(e && e.message ? e.message : e) });
      return;
    }
    fetchProviderModelsFromBridge(providerId, baseUrl, apiKey, wireProtocol).then(resolve);
  });
}

var pendingProfileUsages = {};
var profileUsageSeq = 0;

window.__onAgAiProfileUsageResult = function (requestId, res) {
  var key = String(requestId || '');
  var entry = pendingProfileUsages[key];
  if (!entry) return;
  delete pendingProfileUsages[key];
  if (entry.timer) clearTimeout(entry.timer);
  try {
    var parsed = (typeof res === 'string') ? JSON.parse(res) : (res || { ok: false, error: 'Empty response' });
    entry.resolve(parsed);
  } catch (e) {
    entry.resolve({ ok: false, error: String(e && e.message ? e.message : e) });
  }
};

function hasAiProfileUsageBridge() {
  return Boolean(
    !isRemoteControlMode() &&
    typeof window !== 'undefined' &&
    window.Android &&
    typeof window.Android.fetchAiProfileUsageAsync === 'function'
  );
}

function isUsageSupportedProviderId(providerId) {
  var pid = String(providerId || '').trim().toLowerCase();
  return pid === 'commandcode' || pid === 'xai' || pid === 'openrouter' || pid === 'deepseek';
}

function fetchAiProfileUsageAsyncViaBridge(profileId) {
  return new Promise(function (resolve) {
    try {
      if (!hasAiProfileUsageBridge()) {
        resolve({ ok: false, supported: false, error: 'Usage lookup is not available in this session.' });
        return;
      }
      var reqId = 'pu_' + (++profileUsageSeq) + '_' + Date.now();
      var timer = setTimeout(function () {
        if (pendingProfileUsages[reqId]) {
          delete pendingProfileUsages[reqId];
          resolve({ ok: false, supported: true, error: 'Usage check timed out after 20s.' });
        }
      }, 20000);
      pendingProfileUsages[reqId] = { resolve: resolve, timer: timer };
      window.Android.fetchAiProfileUsageAsync(getBridgeToken(), reqId, String(profileId || ''));
    } catch (e) {
      resolve({ ok: false, supported: true, error: String(e && e.message ? e.message : e) });
    }
  });
}

function getAiProfileHealthFromBridge() {
  try {
    if (window.Android && typeof window.Android.getAiProfileHealth === 'function') {
      var raw = window.Android.getAiProfileHealth(getBridgeToken());
      if (raw) return JSON.parse(raw);
    }
  } catch (e) {
    console.warn('[AGY AI Models] getAiProfileHealth error:', e);
  }
  return { ok: true, profiles: {}, recentSwitches: [], activeProfileId: '' };
}

function resetAiProfileHealthViaBridge(profileId) {
  try {
    if (window.Android && typeof window.Android.resetAiProfileHealth === 'function') {
      return Boolean(window.Android.resetAiProfileHealth(getBridgeToken(), String(profileId || '')));
    }
  } catch (e) {
    console.warn('[AGY AI Models] resetAiProfileHealth error:', e);
  }
  return false;
}

var activeModalSwitchListener = null;

window.__onAgAiProfileSwitched = function (ev) {
  try {
    invalidateModelDisplayCache();
    if (hasNativeAiConfigReader() || hasNativeAiConfigWriter()) {
      purgeLegacyLocalStorage();
    } else if (ev && ev.toId) {
      var cfg = loadAiConfig();
      cfg.activeProfileId = ev.toId;
      devSessionConfig = JSON.parse(JSON.stringify(cfg));
      saveSanitizedLocalCache(cfg);
    }
    var summaryEls = document.querySelectorAll('[data-agy-ai-summary="1"]');
    for (var i = 0; i < summaryEls.length; i++) {
      if (typeof getActiveSummaryText === 'function') {
        summaryEls[i].textContent = getActiveSummaryText();
      }
    }
    if (typeof activeModalSwitchListener === 'function') {
      activeModalSwitchListener(ev);
    }
  } catch (_) {}
};

scrubLegacyLocalStorageOnInit();

function isHybridModeViaBridge() {
  if (isRemoteControlMode()) {
    return true;
  }
  try {
    if (window.Android && typeof window.Android.isHybridAiMode === 'function') {
      return Boolean(window.Android.isHybridAiMode(getBridgeToken()));
    }
  } catch (_) {}
  return false;
}

function isPendingAddAccountViaBridge() {
  if (isRemoteControlMode()) {
    return false;
  }
  try {
    if (window.Android && typeof window.Android.getGoogleAccounts === 'function') {
      var raw = window.Android.getGoogleAccounts(getBridgeToken());
      if (raw) {
        var parsed = JSON.parse(raw);
        if (parsed && parsed.ok !== false && parsed.pendingAddAccount === true) {
          return true;
        }
      }
    }
  } catch (_) {}
  return false;
}

function beginGoogleSignInViaBridge() {
  try {
    if (window.Android && typeof window.Android.resumeOrAddGoogleAccount === 'function') {
      if (window.__agGoogleAccounts && typeof window.__agGoogleAccounts.invalidateCache === 'function') {
        window.__agGoogleAccounts.invalidateCache();
      }
      var raw = window.Android.resumeOrAddGoogleAccount(getBridgeToken());
      if (window.__agGoogleAccounts && typeof window.__agGoogleAccounts.invalidateCache === 'function') {
        window.__agGoogleAccounts.invalidateCache();
      }
      return raw || true;
    }
    if (window.Android && typeof window.Android.beginAddGoogleAccount === 'function') {
      if (window.__agGoogleAccounts && typeof window.__agGoogleAccounts.invalidateCache === 'function') {
        window.__agGoogleAccounts.invalidateCache();
      }
      window.Android.beginAddGoogleAccount(getBridgeToken());
      return true;
    }
  } catch (_) {}
  return false;
}

function enterLocalByokModeViaBridge() {
  try {
    if (window.Android && typeof window.Android.enterLocalByokMode === 'function') {
      if (window.__agGoogleAccounts && typeof window.__agGoogleAccounts.invalidateCache === 'function') {
        window.__agGoogleAccounts.invalidateCache();
      }
      return Boolean(window.Android.enterLocalByokMode(getBridgeToken()));
    }
  } catch (_) {}
  return false;
}

function waitForCoreRestart(maxWaitMs) {
  var start = Date.now();
  var limit = maxWaitMs || 12000;
  return new Promise(function (resolve) {
    // Wait 900ms first so supervisor begins stopping old process
    setTimeout(function poll() {
      if (Date.now() - start >= limit) {
        resolve(true);
        return;
      }
      try {
        if (window.Android && typeof window.Android.checkEngineReady === 'function') {
          if (window.Android.checkEngineReady(getBridgeToken())) {
            resolve(true);
            return;
          }
        } else {
          resolve(true);
          return;
        }
      } catch (_) {}
      setTimeout(poll, 350);
    }, 900);
  });
}

function reloadHostApp() {
  try {
    var a = window.Android;
    var tok = getBridgeToken();
    if (a && typeof a.reloadApp === 'function' && tok) {
      if (a.reloadApp(tok)) {
        return;
      }
    }
  } catch (_) {}
  window.location.reload();
}

// ---------------------------------------------------------------------------
// Portable & Encrypted BYOK Profile Bundle (agy-byok-bundle-v1)
// Interoperates byte-for-byte with tools/desktop-byok-proxy/ (PBKDF2-SHA256
// 200k iters + AES-256-GCM 12B IV, no AAD, WebCrypto ciphertext || 16B tag).
// ---------------------------------------------------------------------------

var BYOK_BUNDLE_FORMAT = 'agy-byok-bundle-v1';
var BYOK_BUNDLE_VERSION = 1;
var BYOK_BUNDLE_KDF = 'PBKDF2-SHA256';
var BYOK_BUNDLE_ITERATIONS = 200000;
var BYOK_BUNDLE_MIN_ITERATIONS = 100000;
var BYOK_BUNDLE_MAX_ITERATIONS = 2000000;
var BYOK_BUNDLE_CIPHER = 'AES-256-GCM';
var BYOK_BUNDLE_MAX_BYTES = 2 * 1024 * 1024;
var RFC7230_HEADER_NAME_RE = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;
var FORBIDDEN_CUSTOM_HEADER_NAMES = {
  'host': 1,
  'content-length': 1,
  'transfer-encoding': 1,
  'connection': 1,
  'keep-alive': 1,
  'te': 1,
  'trailer': 1,
  'upgrade': 1,
  'proxy-connection': 1
};

function normalizeWireProtocolAlias(rawProto) {
  if (typeof rawProto !== 'string') return '';
  var wp = rawProto.trim().toLowerCase();
  if (!wp) return '';
  if (wp === 'genai' || wp === 'gemini' || wp === 'google-genai') return 'genai';
  if (wp === 'anthropic' || wp === 'messages') return 'anthropic';
  if (wp === 'openai') return 'openai';
  return '';
}

function isValidCustomHeaderEntry(key, value) {
  if (typeof key !== 'string' || !key || key.length > 128) return false;
  if (isDangerousPropKey(key)) return false;
  if (!RFC7230_HEADER_NAME_RE.test(key)) return false;
  if (FORBIDDEN_CUSTOM_HEADER_NAMES[key.toLowerCase()]) return false;
  if (typeof value !== 'string' || value.length > 4096) return false;
  if (/[\r\n\x00]/.test(value)) return false;
  return true;
}

function loadAiSlotMapFromBridge() {
  if (isRemoteControlMode()) {
    hydrateRemoteDesktopAiCacheSync();
    return remoteDesktopAiState.slotMap || {};
  }
  try {
    if (window.Android && typeof window.Android.getAiSlotMap === 'function') {
      var raw = window.Android.getAiSlotMap(getBridgeToken());
      if (raw) {
        var parsed = typeof raw === 'string' ? JSON.parse(raw) : raw;
        var res = validateSlotMap(parsed);
        if (res.ok) return res.slotMap;
      }
    }
  } catch (_) {}
  return {};
}

function saveAiSlotMapToBridge(slotMap) {
  try {
    var res = validateSlotMap(slotMap);
    if (!res.ok) return false;
    if (Object.keys(res.slotMap).length === 0) return true;
    if (isRemoteControlMode()) {
      var nextSlots = Object.assign({}, remoteDesktopAiState.slotMap || {}, res.slotMap);
      remoteDesktopAiState.slotMap = nextSlots;
      return true;
    }
    if (window.Android && typeof window.Android.saveAiSlotMap === 'function') {
      return Boolean(window.Android.saveAiSlotMap(getBridgeToken(), JSON.stringify(res.slotMap)));
    }
  } catch (_) {}
  return false;
}

function utf8ToBytes(str) {
  if (typeof TextEncoder !== 'undefined') {
    return new TextEncoder().encode(String(str || ''));
  }
  var encoded = unescape(encodeURIComponent(String(str || '')));
  var out = new Uint8Array(encoded.length);
  for (var i = 0; i < encoded.length; i++) out[i] = encoded.charCodeAt(i);
  return out;
}

function bytesToUtf8(bytes) {
  var arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  if (typeof TextDecoder !== 'undefined') {
    return new TextDecoder('utf-8', { fatal: true }).decode(arr);
  }
  var bin = '';
  for (var i = 0; i < arr.length; i++) bin += String.fromCharCode(arr[i]);
  return decodeURIComponent(escape(bin));
}

function bytesToBase64(bytes) {
  var arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  if (typeof Buffer !== 'undefined' && typeof btoa !== 'function') {
    return Buffer.from(arr).toString('base64');
  }
  var chunks = [];
  var step = 0x8000;
  for (var i = 0; i < arr.length; i += step) {
    chunks.push(String.fromCharCode.apply(null, arr.subarray(i, Math.min(i + step, arr.length))));
  }
  return btoa(chunks.join(''));
}

function base64ToBytes(b64) {
  if (typeof b64 !== 'string' || !b64.trim()) {
    throw new Error('Invalid base64 string');
  }
  var clean = b64.replace(/\s+/g, '');
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(clean) || (clean.length % 4) !== 0) {
    throw new Error('Malformed base64 encoding');
  }
  if (typeof Buffer !== 'undefined' && typeof atob !== 'function') {
    return new Uint8Array(Buffer.from(clean, 'base64'));
  }
  var bin = atob(clean);
  var out = new Uint8Array(bin.length);
  for (var i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function getWebCrypto() {
  if (typeof crypto !== 'undefined' && crypto && crypto.subtle && typeof crypto.getRandomValues === 'function') {
    return crypto;
  }
  if (typeof globalThis !== 'undefined' && globalThis.crypto && globalThis.crypto.subtle) {
    return globalThis.crypto;
  }
  return null;
}

function isPlainObject(val) {
  return Boolean(val && typeof val === 'object' && !Array.isArray(val));
}

function isDangerousPropKey(key) {
  return key === '__proto__' || key === 'constructor' || key === 'prototype';
}

function sanitizeJsonTree(val, depth) {
  if (depth > 16) throw new Error('Bundle nesting depth exceeded');
  if (val === null || typeof val !== 'object') return val;
  if (Array.isArray(val)) {
    return val.map(function (item) { return sanitizeJsonTree(item, depth + 1); });
  }
  var out = Object.create(null);
  var keys = Object.keys(val);
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    if (isDangerousPropKey(k)) continue;
    out[k] = sanitizeJsonTree(val[k], depth + 1);
  }
  return Object.assign({}, out);
}

function validateSlotMap(rawSlotMap) {
  if (rawSlotMap === undefined || rawSlotMap === null) {
    return { ok: true, slotMap: {} };
  }
  if (!isPlainObject(rawSlotMap)) {
    return { ok: false, error: 'Invalid slotMap: expected an object.' };
  }
  var clean = {};
  var keys = Object.keys(rawSlotMap);
  if (keys.length > 512) {
    return { ok: false, error: 'Invalid slotMap: too many entries.' };
  }
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    if (isDangerousPropKey(k) || !k || k.length > 512) {
      return { ok: false, error: 'Invalid slotMap key.' };
    }
    var v = rawSlotMap[k];
    if (typeof v !== 'number' || !isFinite(v) || Math.floor(v) !== v || v < 1500 || v > 1650) {
      return { ok: false, error: 'Invalid slotMap value for "' + k + '": expected integer 1500..1650.' };
    }
    clean[k] = v;
  }
  return { ok: true, slotMap: clean };
}

function isValidHttpOrEmptyUrl(raw) {
  if (raw === undefined || raw === null) return true;
  if (typeof raw !== 'string') return false;
  var s = raw.trim();
  if (!s) return true;
  if (s.length > 1024) return false;
  return /^https?:\/\/[^\s]+$/i.test(s);
}

function validateModelsArray(models, ctxLabel) {
  if (models === undefined || models === null) return { ok: true };
  if (!Array.isArray(models)) {
    return { ok: false, error: ctxLabel + ': models must be an array.' };
  }
  if (models.length > 500) {
    return { ok: false, error: ctxLabel + ': too many models (max 500).' };
  }
  for (var i = 0; i < models.length; i++) {
    var m = models[i];
    if (!isPlainObject(m)) {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' must be an object.' };
    }
    if (typeof m.modelId !== 'string' || !m.modelId.trim() || m.modelId.length > 256) {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' has invalid modelId.' };
    }
    if (m.displayName !== undefined && (typeof m.displayName !== 'string' || m.displayName.length > 256)) {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' has invalid displayName.' };
    }
    if (m.enabled !== undefined && typeof m.enabled !== 'boolean') {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' enabled must be boolean.' };
    }
    if (m.supportsThinking !== undefined && typeof m.supportsThinking !== 'boolean') {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' supportsThinking must be boolean.' };
    }
    if (m.maxTokens !== undefined && (typeof m.maxTokens !== 'number' || !isFinite(m.maxTokens) || m.maxTokens < 0)) {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' has invalid maxTokens.' };
    }
    if (m.maxOutputTokens !== undefined && (typeof m.maxOutputTokens !== 'number' || !isFinite(m.maxOutputTokens) || m.maxOutputTokens < 0)) {
      return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' has invalid maxOutputTokens.' };
    }
    if (m.supportedEfforts !== undefined) {
      if (!Array.isArray(m.supportedEfforts) || m.supportedEfforts.length > 16) {
        return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' has invalid supportedEfforts.' };
      }
      for (var ei = 0; ei < m.supportedEfforts.length; ei++) {
        if (typeof m.supportedEfforts[ei] !== 'string' || m.supportedEfforts[ei].length > 32) {
          return { ok: false, error: ctxLabel + ': model #' + (i + 1) + ' has invalid effort value.' };
        }
      }
    }
  }
  return { ok: true };
}

function validateCustomHeadersObj(ch, ctxLabel) {
  if (ch === undefined || ch === null) return { ok: true };
  if (!isPlainObject(ch)) {
    return { ok: false, error: ctxLabel + ': customHeaders must be an object.' };
  }
  var keys = Object.keys(ch);
  if (keys.length > 32) {
    return { ok: false, error: ctxLabel + ': too many customHeaders (max 32).' };
  }
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    if (isDangerousPropKey(k) || !k || k.length > 128 || !RFC7230_HEADER_NAME_RE.test(k)) {
      return { ok: false, error: ctxLabel + ': invalid customHeader key "' + k + '".' };
    }
    if (FORBIDDEN_CUSTOM_HEADER_NAMES[k.toLowerCase()]) {
      return { ok: false, error: ctxLabel + ': forbidden hop-by-hop/framing customHeader "' + k + '".' };
    }
    if (typeof ch[k] !== 'string' || ch[k].length > 4096 || /[\r\n\x00]/.test(ch[k])) {
      return { ok: false, error: ctxLabel + ': customHeader "' + k + '" value is invalid.' };
    }
  }
  return { ok: true };
}

function validateEndpointRecord(rec, ctxLabel, requireProviderId) {
  if (!isPlainObject(rec)) {
    return { ok: false, error: ctxLabel + ': must be an object.' };
  }
  if (requireProviderId) {
    if (rec.providerId !== undefined && (typeof rec.providerId !== 'string' || !rec.providerId.trim() || rec.providerId.length > 64)) {
      return { ok: false, error: ctxLabel + ': invalid providerId.' };
    }
  }
  if (rec.id !== undefined && (typeof rec.id !== 'string' || rec.id.length > 128)) {
    return { ok: false, error: ctxLabel + ': invalid id.' };
  }
  if (rec.name !== undefined && (typeof rec.name !== 'string' || rec.name.length > 128)) {
    return { ok: false, error: ctxLabel + ': invalid name.' };
  }
  if (rec.apiKey !== undefined && (typeof rec.apiKey !== 'string' || rec.apiKey.length > 4096)) {
    return { ok: false, error: ctxLabel + ': invalid apiKey.' };
  }
  if (!isValidHttpOrEmptyUrl(rec.baseUrl)) {
    return { ok: false, error: ctxLabel + ': baseUrl must be a valid http(s) URL.' };
  }
  if (rec.wireProtocol !== undefined && rec.wireProtocol !== '') {
    var wp = normalizeWireProtocolAlias(rec.wireProtocol);
    if (!wp) {
      return { ok: false, error: ctxLabel + ': unsupported wireProtocol "' + rec.wireProtocol + '".' };
    }
  }
  if (rec.enabled !== undefined && typeof rec.enabled !== 'boolean') {
    return { ok: false, error: ctxLabel + ': enabled must be boolean.' };
  }
  var chRes = validateCustomHeadersObj(rec.customHeaders, ctxLabel);
  if (!chRes.ok) return chRes;
  var mRes = validateModelsArray(rec.models, ctxLabel);
  if (!mRes.ok) return mRes;
  return { ok: true };
}

function validateImportedAiConfig(rawCfg) {
  if (!isPlainObject(rawCfg)) {
    return { ok: false, error: 'Invalid config: expected a JSON object.' };
  }
  var cleanRaw;
  try {
    cleanRaw = sanitizeJsonTree(rawCfg, 0);
  } catch (e) {
    return { ok: false, error: String(e && e.message ? e.message : 'Invalid config structure.') };
  }
  var hasProfiles = Array.isArray(cleanRaw.profiles);
  var hasProviders = isPlainObject(cleanRaw.providers);
  if (!hasProfiles && !hasProviders) {
    return { ok: false, error: 'Config must contain a "profiles" array or "providers" object.' };
  }
  if (cleanRaw.enabled !== undefined && typeof cleanRaw.enabled !== 'boolean') {
    return { ok: false, error: 'Config "enabled" must be boolean.' };
  }
  if (cleanRaw.autoFailover !== undefined && typeof cleanRaw.autoFailover !== 'boolean') {
    return { ok: false, error: 'Config "autoFailover" must be boolean.' };
  }
  if (cleanRaw.multiProviderMode !== undefined && typeof cleanRaw.multiProviderMode !== 'boolean') {
    return { ok: false, error: 'Config "multiProviderMode" must be boolean.' };
  }
  if (cleanRaw.failoverCooldownSeconds !== undefined && (typeof cleanRaw.failoverCooldownSeconds !== 'number' || !isFinite(cleanRaw.failoverCooldownSeconds))) {
    return { ok: false, error: 'Config "failoverCooldownSeconds" must be a number.' };
  }
  if (hasProfiles) {
    if (cleanRaw.profiles.length > 100) {
      return { ok: false, error: 'Too many profiles in bundle (max 100).' };
    }
    for (var i = 0; i < cleanRaw.profiles.length; i++) {
      var pRes = validateEndpointRecord(cleanRaw.profiles[i], 'Profile #' + (i + 1), true);
      if (!pRes.ok) return pRes;
    }
  }
  if (hasProviders) {
    var pKeys = Object.keys(cleanRaw.providers);
    if (pKeys.length > 64) {
      return { ok: false, error: 'Too many providers in config.' };
    }
    for (var j = 0; j < pKeys.length; j++) {
      var pk = pKeys[j];
      var pvRes = validateEndpointRecord(cleanRaw.providers[pk], 'Provider "' + pk + '"', false);
      if (!pvRes.ok) return pvRes;
    }
  }

  var normalized = mergeConfigs(getDefaultConfig(), cleanRaw);
  if (!Array.isArray(normalized.profiles) || normalized.profiles.length === 0) {
    return { ok: false, error: 'No valid BYOK profiles found in imported config.' };
  }
  return {
    ok: true,
    config: normalized,
    profileCount: normalized.profiles.length
  };
}

function exportByokBundle(cfg, options) {
  var opts = options || {};
  var passphrase = typeof opts.passphrase === 'string' ? opts.passphrase : '';
  var normalized = mergeConfigs(getDefaultConfig(), cfg || {});
  syncLegacyProvidersFromProfiles(normalized);
  var exportedAt = new Date().toISOString();
  var slotCheck = validateSlotMap(opts.slotMap);
  var slotMap = slotCheck.ok ? slotCheck.slotMap : {};

  if (!passphrase) {
    return Promise.resolve({
      format: BYOK_BUNDLE_FORMAT,
      version: BYOK_BUNDLE_VERSION,
      encrypted: false,
      exportedAt: exportedAt,
      config: normalized,
      slotMap: slotMap
    });
  }

  var wc = getWebCrypto();
  if (!wc) {
    return Promise.reject(new Error('WebCrypto (crypto.subtle) is not available for AES-256-GCM encryption.'));
  }

  var salt = wc.getRandomValues(new Uint8Array(16));
  var iv = wc.getRandomValues(new Uint8Array(12));
  var innerPayload = JSON.stringify({
    config: normalized,
    slotMap: slotMap
  });

  return wc.subtle.importKey(
    'raw',
    utf8ToBytes(passphrase),
    'PBKDF2',
    false,
    ['deriveKey']
  ).then(function (keyMaterial) {
    return wc.subtle.deriveKey(
      {
        name: 'PBKDF2',
        salt: salt,
        iterations: BYOK_BUNDLE_ITERATIONS,
        hash: 'SHA-256'
      },
      keyMaterial,
      { name: 'AES-GCM', length: 256 },
      false,
      ['encrypt']
    );
  }).then(function (aesKey) {
    return wc.subtle.encrypt(
      { name: 'AES-GCM', iv: iv },
      aesKey,
      utf8ToBytes(innerPayload)
    );
  }).then(function (cipherBuf) {
    return {
      format: BYOK_BUNDLE_FORMAT,
      version: BYOK_BUNDLE_VERSION,
      encrypted: true,
      exportedAt: exportedAt,
      kdf: BYOK_BUNDLE_KDF,
      iterations: BYOK_BUNDLE_ITERATIONS,
      salt: bytesToBase64(salt),
      cipher: BYOK_BUNDLE_CIPHER,
      iv: bytesToBase64(iv),
      ciphertext: bytesToBase64(new Uint8Array(cipherBuf))
    };
  });
}

function inspectByokBundleText(rawText) {
  var txt = typeof rawText === 'string' ? rawText.trim() : '';
  if (!txt) {
    return { ok: false, empty: true, encrypted: false, error: '' };
  }
  if (txt.length > BYOK_BUNDLE_MAX_BYTES) {
    return { ok: false, encrypted: false, error: 'Bundle exceeds 2 MB limit.' };
  }
  var parsed;
  try {
    parsed = JSON.parse(txt);
  } catch (_) {
    return { ok: false, encrypted: false, error: 'Invalid JSON syntax.' };
  }
  if (!isPlainObject(parsed)) {
    return { ok: false, encrypted: false, error: 'Expected a JSON object.' };
  }
  if (parsed.format !== undefined) {
    if (parsed.format !== BYOK_BUNDLE_FORMAT || parsed.version !== BYOK_BUNDLE_VERSION) {
      return { ok: false, encrypted: false, error: 'Unsupported bundle format/version (expected agy-byok-bundle-v1).' };
    }
    if (parsed.encrypted === true) {
      return { ok: true, encrypted: true, format: parsed.format, version: parsed.version, exportedAt: parsed.exportedAt || '' };
    }
    if (parsed.encrypted === false) {
      var count = (parsed.config && Array.isArray(parsed.config.profiles)) ? parsed.config.profiles.length : 0;
      return { ok: true, encrypted: false, format: parsed.format, version: parsed.version, profileCount: count, exportedAt: parsed.exportedAt || '' };
    }
    return { ok: false, encrypted: false, error: 'Bundle "encrypted" flag must be boolean.' };
  }
  if (Array.isArray(parsed.profiles) || isPlainObject(parsed.providers)) {
    var rawCount = Array.isArray(parsed.profiles) ? parsed.profiles.length : 0;
    return { ok: true, encrypted: false, format: 'raw-config', version: 1, profileCount: rawCount };
  }
  return { ok: false, encrypted: false, error: 'Unrecognized JSON: expected agy-byok-bundle-v1 or BYOK config.' };
}

function importByokBundle(rawInput, passphrase) {
  var parsed;
  if (typeof rawInput === 'string') {
    var trimmed = rawInput.trim();
    if (!trimmed) {
      return Promise.resolve({ ok: false, error: 'Paste or select a BYOK bundle JSON file first.' });
    }
    if (trimmed.length > BYOK_BUNDLE_MAX_BYTES) {
      return Promise.resolve({ ok: false, error: 'Bundle exceeds maximum allowed size (2 MB).' });
    }
    try {
      parsed = JSON.parse(trimmed);
    } catch (_) {
      return Promise.resolve({ ok: false, error: 'Invalid JSON: could not parse bundle.' });
    }
  } else if (isPlainObject(rawInput)) {
    parsed = rawInput;
  } else {
    return Promise.resolve({ ok: false, error: 'Invalid bundle input.' });
  }

  if (!isPlainObject(parsed)) {
    return Promise.resolve({ ok: false, error: 'Invalid bundle: root value must be a JSON object.' });
  }

  if (parsed.format !== undefined) {
    if (parsed.format !== BYOK_BUNDLE_FORMAT) {
      return Promise.resolve({ ok: false, error: 'Unsupported bundle format "' + String(parsed.format) + '" (expected agy-byok-bundle-v1).' });
    }
    if (parsed.version !== BYOK_BUNDLE_VERSION) {
      return Promise.resolve({ ok: false, error: 'Unsupported bundle version "' + String(parsed.version) + '" (expected 1).' });
    }
    if (parsed.encrypted === true) {
      if (parsed.kdf !== BYOK_BUNDLE_KDF) {
        return Promise.resolve({ ok: false, error: 'Unsupported KDF (expected PBKDF2-SHA256).' });
      }
      if (parsed.cipher !== BYOK_BUNDLE_CIPHER) {
        return Promise.resolve({ ok: false, error: 'Unsupported cipher (expected AES-256-GCM).' });
      }
      var iters = parsed.iterations;
      if (typeof iters !== 'number' || !isFinite(iters) || Math.floor(iters) !== iters ||
          iters < BYOK_BUNDLE_MIN_ITERATIONS || iters > BYOK_BUNDLE_MAX_ITERATIONS) {
        return Promise.resolve({ ok: false, error: 'Invalid PBKDF2 iteration count (expected 100000..2000000).' });
      }
      var saltBytes, ivBytes, ctBytes;
      try {
        saltBytes = base64ToBytes(parsed.salt);
        ivBytes = base64ToBytes(parsed.iv);
        ctBytes = base64ToBytes(parsed.ciphertext);
      } catch (e) {
        return Promise.resolve({ ok: false, error: 'Corrupted encrypted bundle: ' + e.message });
      }
      if (saltBytes.length !== 16) {
        return Promise.resolve({ ok: false, error: 'Invalid salt length (expected 16 bytes).' });
      }
      if (ivBytes.length !== 12) {
        return Promise.resolve({ ok: false, error: 'Invalid IV length (expected 12 bytes).' });
      }
      if (ctBytes.length < 16) {
        return Promise.resolve({ ok: false, error: 'Invalid ciphertext (too short for AES-GCM tag).' });
      }
      if (typeof passphrase !== 'string' || !passphrase) {
        return Promise.resolve({ ok: false, needsPassphrase: true, error: 'Passphrase is required to decrypt this bundle.' });
      }
      var wc = getWebCrypto();
      if (!wc) {
        return Promise.resolve({ ok: false, error: 'WebCrypto (crypto.subtle) is not available for decryption.' });
      }
      return wc.subtle.importKey(
        'raw',
        utf8ToBytes(passphrase),
        'PBKDF2',
        false,
        ['deriveKey']
      ).then(function (keyMaterial) {
        return wc.subtle.deriveKey(
          {
            name: 'PBKDF2',
            salt: saltBytes,
            iterations: iters,
            hash: 'SHA-256'
          },
          keyMaterial,
          { name: 'AES-GCM', length: 256 },
          false,
          ['decrypt']
        );
      }).then(function (aesKey) {
        return wc.subtle.decrypt(
          { name: 'AES-GCM', iv: ivBytes },
          aesKey,
          ctBytes
        );
      }).then(function (plainBuf) {
        var inner;
        try {
          inner = JSON.parse(bytesToUtf8(new Uint8Array(plainBuf)));
        } catch (_) {
          return { ok: false, error: 'Decrypted payload is not valid UTF-8 JSON.' };
        }
        if (!isPlainObject(inner)) {
          return { ok: false, error: 'Decrypted payload must be a JSON object.' };
        }
        var rawCfg = inner.config !== undefined ? inner.config : inner;
        if (rawCfg && rawCfg.format === BYOK_BUNDLE_FORMAT && rawCfg.encrypted === false && rawCfg.config) {
          rawCfg = rawCfg.config;
        }
        var smRes = validateSlotMap(inner.slotMap);
        if (!smRes.ok) return { ok: false, error: smRes.error };
        var cfgRes = validateImportedAiConfig(rawCfg);
        if (!cfgRes.ok) return { ok: false, error: cfgRes.error };
        return {
          ok: true,
          encrypted: true,
          config: cfgRes.config,
          slotMap: smRes.slotMap,
          profileCount: cfgRes.profileCount
        };
      }, function () {
        return { ok: false, error: 'Wrong passphrase or corrupted encrypted bundle.' };
      });
    }

    if (parsed.encrypted !== false) {
      return Promise.resolve({ ok: false, error: 'Invalid bundle: "encrypted" must be true or false.' });
    }
    var plainSmRes = validateSlotMap(parsed.slotMap);
    if (!plainSmRes.ok) {
      return Promise.resolve({ ok: false, error: plainSmRes.error });
    }
    var plainCfgRes = validateImportedAiConfig(parsed.config);
    if (!plainCfgRes.ok) {
      return Promise.resolve({ ok: false, error: plainCfgRes.error });
    }
    return Promise.resolve({
      ok: true,
      encrypted: false,
      config: plainCfgRes.config,
      slotMap: plainSmRes.slotMap,
      profileCount: plainCfgRes.profileCount
    });
  }

  // Raw config_json_v1 fallback (for manual backup JSON)
  var rawRes = validateImportedAiConfig(parsed);
  if (!rawRes.ok) {
    return Promise.resolve({ ok: false, error: rawRes.error });
  }
  return Promise.resolve({
    ok: true,
    encrypted: false,
    config: rawRes.config,
    slotMap: {},
    profileCount: rawRes.profileCount
  });
}

function mergeImportedProfilesIntoConfig(currentCfg, importedCfg, mode) {
  var base = mergeConfigs(getDefaultConfig(), currentCfg || {});
  var imp = mergeConfigs(getDefaultConfig(), importedCfg || {});
  if (mode === 'merge') {
    var existing = Array.isArray(base.profiles) ? base.profiles.slice() : [];
    (imp.profiles || []).forEach(function (ip) {
      if (!ip) return;
      var matchIdx = -1;
      for (var i = 0; i < existing.length; i++) {
        var ep = existing[i];
        if (!ep) continue;
        if (ep.id === ip.id || (ep.providerId === ip.providerId && ep.name === ip.name && ep.baseUrl === ip.baseUrl)) {
          matchIdx = i;
          break;
        }
      }
      var cloned = JSON.parse(JSON.stringify(ip));
      if (matchIdx >= 0) {
        existing[matchIdx] = cloned;
      } else {
        existing.push(cloned);
      }
    });
    existing.forEach(function (p, idx) {
      if (p) p.priority = idx;
    });
    base.profiles = existing;
    base.enabled = true;
    if (!base.activeProfileId || !existing.some(function (p) { return p && p.id === base.activeProfileId; })) {
      var firstEn = existing.find(function (p) { return p && p.enabled !== false; }) || existing[0];
      base.activeProfileId = firstEn ? firstEn.id : '';
    }
    syncLegacyProvidersFromProfiles(base);
    return base;
  }

  imp.enabled = true;
  (imp.profiles || []).forEach(function (p, idx) {
    if (p) p.priority = idx;
  });
  syncLegacyProvidersFromProfiles(imp);
  return imp;
}

function downloadJsonBundleFile(jsonText, filename) {
  var safeName = String(filename || 'agy-byok-profiles.json');
  try {
    if (window.Android && typeof window.Android.saveBlob === 'function') {
      var dataUrl = 'data:application/json;base64,' + bytesToBase64(utf8ToBytes(jsonText));
      window.Android.saveBlob(getBridgeToken(), dataUrl, safeName, 'application/json');
      return { ok: true, method: 'android-saveBlob' };
    }
  } catch (e) {
    console.warn('[AGY AI Models] Android.saveBlob failed, falling back to Blob download:', e);
  }
  try {
    var blob = new Blob([jsonText], { type: 'application/json;charset=utf-8' });
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = safeName;
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    setTimeout(function () {
      try { URL.revokeObjectURL(url); } catch (_) {}
      try { if (a.parentNode) a.parentNode.removeChild(a); } catch (_) {}
    }, 500);
    return { ok: true, method: 'blob-anchor' };
  } catch (e2) {
    return { ok: false, error: String(e2 && e2.message ? e2.message : e2) };
  }
}

function fallbackCopyTextExecCommand(str) {
  if (typeof document === 'undefined' || !document.body) return false;
  var ta = null;
  try {
    ta = document.createElement('textarea');
    ta.value = str;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    ta.style.top = '0';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    try { ta.setSelectionRange(0, str.length); } catch (_) {}
    return Boolean(document.execCommand && document.execCommand('copy'));
  } catch (_) {
    return false;
  } finally {
    try {
      if (ta && ta.parentNode) ta.parentNode.removeChild(ta);
    } catch (_) {}
  }
}

function copyBundleTextToClipboard(text) {
  var str = String(text || '');
  if (typeof window !== 'undefined' && typeof window.__agCopyText === 'function') {
    return window.__agCopyText(str);
  }
  try {
    if (window.Android && typeof window.Android.copyToClipboard === 'function') {
      var ok = Boolean(window.Android.copyToClipboard(getBridgeToken(), str));
      if (ok) return Promise.resolve(true);
    }
  } catch (_) {}
  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    return navigator.clipboard.writeText(str).then(
      function () { return true; },
      function () { return fallbackCopyTextExecCommand(str); }
    );
  }
  return Promise.resolve(fallbackCopyTextExecCommand(str));
}

function readBundleTextFromClipboard() {
  try {
    if (window.Android && typeof window.Android.readClipboard === 'function') {
      var val = window.Android.readClipboard(getBridgeToken());
      if (typeof val === 'string' && val.length > 0) {
        return Promise.resolve(val);
      }
    }
  } catch (_) {}
  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.readText === 'function') {
    return navigator.clipboard.readText().then(function (t) { return String(t || ''); }, function () { return ''; });
  }
  return Promise.resolve('');
}

// ---------------------------------------------------------------------------
// Secret-free BYOK Model Display-Label Resolver (cached short-TTL index)
// ---------------------------------------------------------------------------
var MODEL_DISPLAY_CACHE_TTL_MS = 3000;
var modelDisplayCache = { expiresAt: 0, data: null };

function invalidateModelDisplayCache() {
  modelDisplayCache.expiresAt = 0;
  modelDisplayCache.data = null;
}

function isConfigProfileUsableForDisplay(p) {
  if (!p) return false;
  if (isManagedLocalProfile(p)) {
    return Boolean(p.baseUrl && String(p.baseUrl).trim());
  }
  if (p.apiKey && String(p.apiKey).trim()) return true;
  if (p.customHeaders && typeof p.customHeaders === 'object' && Object.keys(p.customHeaders).length > 0) {
    return true;
  }
  return isKeylessProviderId(p.providerId) && Boolean(p.baseUrl && String(p.baseUrl).trim());
}

function formatEffortTierDisplay(ef) {
  var s = String(ef || '').trim().toLowerCase();
  if (s === 'none' || s === 'off') return 'Off';
  if (s === 'minimal') return 'Minimal';
  if (s === 'low') return 'Low';
  if (s === 'medium') return 'Medium';
  if (s === 'high') return 'High';
  if (s === 'xhigh' || s === 'extra high' || s === 'extra') return 'Extra High';
  if (s === 'max') return 'Max';
  return ef ? String(ef) : '';
}

function getModelDisplayIndex() {
  var now = Date.now();
  if (modelDisplayCache.data && now < modelDisplayCache.expiresAt) {
    return modelDisplayCache.data;
  }
  var isRemote = Boolean(typeof window !== 'undefined' && window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl);
  var hybrid = isHybridModeViaBridge();
  var hasBridgeIndicator = hasNativeAiConfigReader() ||
    Boolean(typeof window !== 'undefined' && window.Android && typeof window.Android.isHybridAiMode === 'function') ||
    devSessionConfig !== null;
  var cfg = loadAiConfig();
  var profiles = Array.isArray(cfg && cfg.profiles) ? cfg.profiles : [];
  var profilesById = {};
  var enabledUsableProfiles = [];
  var enabledProfiles = [];

  for (var i = 0; i < profiles.length; i++) {
    var p = profiles[i];
    if (!p || !p.id) continue;
    var modelsById = {};
    var modelsByLowerId = {};
    var enabledModelCount = 0;
    var modelsArr = Array.isArray(p.models) ? p.models : [];
    for (var j = 0; j < modelsArr.length; j++) {
      var m = modelsArr[j];
      if (!m || !m.modelId) continue;
      var rawId = String(m.modelId).trim();
      if (!rawId) continue;
      if (m.enabled !== false) enabledModelCount++;
      var disp = (m.displayName && String(m.displayName).trim()) ? String(m.displayName).trim() : rawId;
      var entry = { modelId: rawId, displayName: disp };
      var normId = rawId.indexOf('models/') === 0 ? rawId.slice('models/'.length) : rawId;
      if (!modelsById[rawId]) modelsById[rawId] = entry;
      if (normId && !modelsById[normId]) modelsById[normId] = entry;
      if (!modelsByLowerId[rawId.toLowerCase()]) modelsByLowerId[rawId.toLowerCase()] = entry;
      if (normId && !modelsByLowerId[normId.toLowerCase()]) modelsByLowerId[normId.toLowerCase()] = entry;
    }
    var info = {
      id: String(p.id),
      name: String(p.name || p.providerId || ''),
      enabled: p.enabled !== false,
      usable: isConfigProfileUsableForDisplay(p) || enabledModelCount > 0,
      isLocalHf: isManagedLocalProfile(p),
      modelsById: modelsById,
      modelsByLowerId: modelsByLowerId
    };
    profilesById[info.id] = info;
    if (info.enabled) {
      enabledProfiles.push(info);
      if (info.usable && enabledModelCount > 0) {
        enabledUsableProfiles.push(info);
      }
    }
  }

  var activeProfileId = String((cfg && cfg.activeProfileId) || '');
  var resolvedActiveProfile = null;
  if (activeProfileId && profilesById[activeProfileId] && profilesById[activeProfileId].enabled) {
    resolvedActiveProfile = profilesById[activeProfileId];
  }
  if (!resolvedActiveProfile && enabledUsableProfiles.length > 0) {
    resolvedActiveProfile = enabledUsableProfiles[0];
  }
  if (!resolvedActiveProfile && enabledProfiles.length > 0) {
    resolvedActiveProfile = enabledProfiles[0];
  }

  var data = {
    hybrid: Boolean(hybrid),
    byokOnly: Boolean(!isRemote && !hybrid && hasBridgeIndicator),
    multiMode: Boolean(cfg && cfg.multiProviderMode),
    activeProfileId: activeProfileId,
    profilesById: profilesById,
    enabledUsableProfiles: enabledUsableProfiles,
    resolvedActiveProfile: resolvedActiveProfile
  };
  modelDisplayCache.data = data;
  modelDisplayCache.expiresAt = now + MODEL_DISPLAY_CACHE_TTL_MS;
  return data;
}

function lookupProfileModelEntry(prof, rawId) {
  if (!prof || !rawId) return null;
  var clean = String(rawId).trim();
  if (!clean) return null;
  var norm = clean.indexOf('models/') === 0 ? clean.slice('models/'.length) : clean;
  return prof.modelsById[clean] ||
    prof.modelsById[norm] ||
    prof.modelsByLowerId[clean.toLowerCase()] ||
    prof.modelsByLowerId[norm.toLowerCase()] ||
    null;
}

function formatAiModelDisplayLabel(rawText, rawModelId) {
  var s = rawText == null ? '' : String(rawText);
  if (!s) return '';
  var mid = rawModelId == null ? '' : String(rawModelId);

  function appendEffortLabel(labelText, effortTier) {
    if (!effortTier) return labelText;
    var efLabel = formatEffortTierDisplay(effortTier);
    if (efLabel && !new RegExp('\\(' + efLabel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\)\\s*$', 'i').test(labelText)) {
      return labelText + ' (' + efLabel + ')';
    }
    return labelText;
  }

  if (s === 'byok-setup-required' || (mid === 'byok-setup-required' && s === mid)) {
    return 'Configure API Key (BYOK)';
  }
  if (s === 'gemini-pro-orchestrator-hybrid') {
    return 'Hybrid Orchestrator';
  }

  var idx = getModelDisplayIndex();
  var candidate = s;
  if (candidate.indexOf('::') === -1 && mid && mid.indexOf('::') !== -1 && candidate === mid) {
    candidate = mid;
  }

  var prefMatch = /^(?:models\/)?(?:agy-byok::)?([A-Za-z0-9_.-]+)::(.+)$/.exec(candidate);
  if (prefMatch) {
    var profId = prefMatch[1];
    var rest = prefMatch[2];
    var prof = idx.profilesById[profId] || null;
    var isKnownPrefix = Boolean(prof) ||
      /^(?:prof_[A-Za-z0-9_-]+|local-huggingface)$/.test(profId) ||
      candidate.indexOf('agy-byok::') === 0;
    if (isKnownPrefix) {
      var effortTier = '';
      var baseId = rest;
      var efMatch = /^(.*?)::effort=(none|minimal|low|medium|high|xhigh|max)$/i.exec(rest);
      if (efMatch) {
        baseId = efMatch[1];
        effortTier = efMatch[2];
      }
      var m = lookupProfileModelEntry(prof, baseId);
      var disp = (m && m.displayName) ? m.displayName : baseId.replace(/^models\//, '');
      if (prof && prof.name && idx.multiMode && idx.enabledUsableProfiles.length > 1 && disp.indexOf(prof.name) === -1) {
        disp = disp + ' [' + prof.name + ']';
      }
      if (effortTier) {
        disp = appendEffortLabel(disp, effortTier);
      }
      return disp || s;
    }
  }

  if (idx.hybrid) {
    return s;
  }

  var unprefEf = '';
  var unprefBase = s;
  var unprefEfMatch = /^(.*?)::effort=(none|minimal|low|medium|high|xhigh|max)$/i.exec(s);
  if (unprefEfMatch) {
    unprefBase = unprefEfMatch[1];
    unprefEf = unprefEfMatch[2];
  }
  var lookupBase = unprefBase.replace(/^models\//, '');
  var matched = lookupProfileModelEntry(idx.resolvedActiveProfile, lookupBase);
  if (!matched) {
    for (var k = 0; k < idx.enabledUsableProfiles.length; k++) {
      matched = lookupProfileModelEntry(idx.enabledUsableProfiles[k], lookupBase);
      if (matched) break;
    }
  }
  if (matched && matched.displayName) {
    var matchedNormModelId = matched.modelId.replace(/^models\//, '');
    if (matched.displayName !== matched.modelId && matched.displayName !== matchedNormModelId) {
      var outDisp = matched.displayName;
      if (unprefEf) {
        outDisp = appendEffortLabel(outDisp, unprefEf);
      }
      return outDisp;
    }
    if (s.indexOf('models/') === 0) {
      return appendEffortLabel(lookupBase, unprefEf);
    }
    if (unprefEf) {
      return appendEffortLabel(unprefBase, unprefEf);
    }
    return s;
  }
  if (s.indexOf('models/') === 0) {
    return appendEffortLabel(lookupBase, unprefEf);
  }
  return unprefEf ? appendEffortLabel(unprefBase, unprefEf) : s;
}

function isByokOnlyMode() {
  return Boolean(getModelDisplayIndex().byokOnly);
}

function isLocalHfGatewayModel(rawText, rawModelId) {
  var s = rawText == null ? '' : String(rawText);
  var mid = rawModelId == null ? '' : String(rawModelId);
  var testStr = mid || s;
  if (/^(?:models\/)?(?:agy-byok::)?local-huggingface::/.test(s) ||
      /^(?:models\/)?(?:agy-byok::)?local-huggingface::/.test(mid)) {
    return true;
  }
  if (!testStr || testStr === 'byok-setup-required' || testStr === 'gemini-pro-orchestrator-hybrid') {
    return false;
  }
  var idx = getModelDisplayIndex();
  if (idx.byokOnly && !idx.multiMode && idx.resolvedActiveProfile && idx.resolvedActiveProfile.isLocalHf) {
    return Boolean(lookupProfileModelEntry(idx.resolvedActiveProfile, testStr));
  }
  return false;
}

/**
 * patches/ai_models_menu/local_hf.js - Local Hugging Face GGUF Gallery & llama.cpp Engine UI.
 *
 * Security invariants:
 * - Zero raw HTML DOM assignment: all nodes are built via document.createElement + textContent.
 * - All native bridge calls pass window.__AG_NATIVE_BRIDGE_TOKEN__ as the first argument.
 * - Window callbacks chain safely with any pre-existing handler and check modal-open state.
 */

var localHfState = {
  data: null,
  loaded: false,
  bridgeMissing: false,
  selectedBackend: 'cpu',
  runtimeInstalling: false,
  runtimeLog: '',
  runtimeStatusMsg: '',
  runtimeStatusErr: false,
  serverLogOpen: false,
  serverStarting: false,
  serverStopping: false,
  restartRequired: false,
  startingModelId: '',
  serverStartTimer: null,
  installRenderTimer: null,
  lastInstallRenderMs: 0,
  dlFallbackRenderTimer: null,
  lastDlFallbackRenderMs: 0,
  deletingModels: {},
  searchQuery: '',
  searchLoading: false,
  searchError: '',
  searchResults: null,
  searchRequestId: '',
  expandedRepoId: '',
  repoFilesById: {},
  repoFilesLoading: {},
  repoFilesError: {},
  repoFilesReqIds: {},
  activeDownloads: {},
  settingsOpen: false,
  settingsDraft: null,
  settingsTokenClear: false,
  settingsSaving: false,
  acceleratorSaving: false,
  localStatusMsg: '',
  localStatusType: '',
  reqCounter: 0,
  hooksInstalled: false,
  activeCtx: null,
  activeBodyEl: null
};

function clearNode(el) {
  if (!el) return;
  while (el.firstChild) {
    el.removeChild(el.firstChild);
  }
}

function getLocalHfToken() {
  return (window.__AG_NATIVE_BRIDGE_TOKEN__ !== undefined && window.__AG_NATIVE_BRIDGE_TOKEN__ !== null)
    ? String(window.__AG_NATIVE_BRIDGE_TOKEN__)
    : '';
}

function getAndroidBridge() {
  return (window.Android && typeof window.Android === 'object') ? window.Android : null;
}

function callLocalBridge(methodName) {
  var android = getAndroidBridge();
  if (!android || typeof android[methodName] !== 'function') {
    return { available: false, value: undefined };
  }
  var args = [getLocalHfToken()];
  for (var i = 1; i < arguments.length; i++) {
    args.push(arguments[i]);
  }
  try {
    return { available: true, value: android[methodName].apply(android, args) };
  } catch (err) {
    return { available: true, error: String((err && err.message) || err || 'Bridge error') };
  }
}

function parseJsonSafe(raw) {
  if (!raw) return null;
  if (typeof raw === 'object') return raw;
  try {
    return JSON.parse(String(raw));
  } catch (_) {
    return null;
  }
}

function formatGb(mb) {
  var n = Number(mb || 0);
  if (!isFinite(n) || n <= 0) return '0.0 GB';
  return (n / 1024).toFixed(1) + ' GB';
}

function formatMb(bytesOrMb, isBytes) {
  var n = Number(bytesOrMb || 0);
  if (!isFinite(n) || n <= 0) return '0 MB';
  var mb = isBytes ? (n / (1024 * 1024)) : n;
  if (mb >= 1024) {
    return (mb / 1024).toFixed(2) + ' GB';
  }
  return Math.round(mb) + ' MB';
}

function formatCount(n) {
  var num = Number(n || 0);
  if (!isFinite(num) || num <= 0) return '0';
  if (num >= 1000000) return (num / 1000000).toFixed(1) + 'M';
  if (num >= 1000) return (num / 1000).toFixed(1) + 'k';
  return String(Math.round(num));
}

function normalizeCompatibility(rawCompat, fileMb, totalRamMb, availRamMb) {
  var level = '';
  var estimatedRamMb = 0;
  var warning = '';
  if (rawCompat && typeof rawCompat === 'object') {
    level = String(rawCompat.level || '').toLowerCase();
    estimatedRamMb = Number(rawCompat.estimatedRamMb || 0);
    warning = rawCompat.warning ? String(rawCompat.warning) : '';
  } else if (typeof rawCompat === 'string') {
    level = rawCompat.toLowerCase();
  }
  if (!level) {
    var mb = Number(fileMb || 0);
    var est = estimatedRamMb > 0 ? estimatedRamMb : (mb > 0 ? Math.round(mb * 1.25) + 512 : 0);
    var total = Number(totalRamMb || 0);
    var avail = Number(availRamMb || 0);
    if (total > 0 && est > total * 0.78) {
      level = 'too_large';
    } else if ((total > 0 && est > total * 0.58) || (avail > 0 && est > avail)) {
      level = 'tight';
    } else {
      level = 'compatible';
    }
  }
  if (level === 'too_large' || level === 'too-large' || level === 'incompatible') {
    return { cls: 'too-large', label: 'Too Large', warning: warning };
  }
  if (level === 'tight' || level === 'marginal') {
    return { cls: 'tight', label: 'Tight RAM', warning: warning };
  }
  return { cls: 'fit', label: 'Fits RAM', warning: warning };
}

function getDeviceInfo(data) {
  var d = (data && data.device && typeof data.device === 'object') ? data.device : {};
  var rtNpu = (data && data.runtime && data.runtime.npu && typeof data.runtime.npu === 'object')
    ? data.runtime.npu
    : {};
  return {
    totalRamMb: Number(data && data.totalRamMb !== undefined ? data.totalRamMb : (d.totalRamMb || 0)),
    availRamMb: Number(data && data.availRamMb !== undefined ? data.availRamMb : (d.availRamMb || 0)),
    freeStorageMb: Number(data && data.freeStorageMb !== undefined ? data.freeStorageMb : (d.freeStorageMb || 0)),
    cpuCores: Number(d.cpuCores || 0),
    npuDetected: Boolean(d.npuDetected !== undefined ? d.npuDetected : rtNpu.hardwareDetected),
    npuName: String(d.npuName || rtNpu.name || ''),
    npuVendor: String(d.npuVendor || rtNpu.vendor || ''),
    npuKind: String(d.npuKind || rtNpu.kind || ''),
    socModel: String(d.socModel || rtNpu.socModel || '')
  };
}

function getNpuInfo(data) {
  var dev = getDeviceInfo(data);
  var rt = (data && data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
  var rtNpu = (rt.npu && typeof rt.npu === 'object') ? rt.npu : {};
  var backends = (rt.backends && typeof rt.backends === 'object') ? rt.backends : {};
  var hardwareDetected = Boolean(
    rtNpu.hardwareDetected !== undefined ? rtNpu.hardwareDetected : dev.npuDetected
  );
  var name = String(rtNpu.name || dev.npuName || 'NPU');
  var vendor = String(rtNpu.vendor || dev.npuVendor || 'unknown');
  var kind = String(rtNpu.kind || dev.npuKind || 'none');
  var socModel = String(rtNpu.socModel || dev.socModel || '');
  var deviceId = String(rtNpu.deviceId || '');
  var deviceDescription = String(rtNpu.deviceDescription || '');
  var nativeSupported = Boolean(
    rtNpu.nativeSupported !== undefined ? rtNpu.nativeSupported : (backends.npu || deviceId)
  );
  var fallbackBackend = String(
    rtNpu.fallbackBackend || (backends.vulkan ? 'vulkan' : (backends.opencl ? 'opencl' : 'cpu'))
  ).toLowerCase();
  var statusMessage = String(rtNpu.statusMessage || '');
  if (!statusMessage) {
    if (nativeSupported && deviceId) {
      statusMessage = name + ' native NPU backend ready (' + deviceId + ').';
    } else if (hardwareDetected) {
      statusMessage = name + ' detected; current llama.cpp runtime has no native ' + name + ' backend and will fall back to ' + fallbackBackend.toUpperCase() + '.';
    } else {
      statusMessage = 'No dedicated NPU detected; selecting NPU will fall back cleanly to ' + fallbackBackend.toUpperCase() + '.';
    }
  }
  return {
    hardwareDetected: hardwareDetected,
    name: name,
    vendor: vendor,
    kind: kind,
    socModel: socModel,
    nativeSupported: nativeSupported,
    deviceId: deviceId,
    deviceDescription: deviceDescription,
    fallbackBackend: fallbackBackend,
    statusMessage: statusMessage
  };
}

function formatBackendLabel(backend, npuInfo) {
  var b = String(backend || 'cpu').trim().toLowerCase();
  if (b === 'vulkan') return 'Vulkan';
  if (b === 'opencl') return 'OpenCL';
  if (b === 'npu') {
    if (npuInfo && npuInfo.hardwareDetected && npuInfo.name && npuInfo.name !== 'NPU') {
      return 'NPU (' + npuInfo.name + ')';
    }
    return 'NPU';
  }
  return 'CPU';
}

function getNpuOptionSubtitle(npuInfo) {
  if (!npuInfo) {
    return 'Neural accelerator offload (falls back safely if unsupported by runtime)';
  }
  if (npuInfo.nativeSupported) {
    return npuInfo.name + ' native offload ready' + (npuInfo.deviceId ? (' (' + npuInfo.deviceId + ')') : '');
  }
  if (npuInfo.hardwareDetected) {
    return npuInfo.name + ' detected · falls back to ' + npuInfo.fallbackBackend.toUpperCase() + ' if native backend unavailable';
  }
  return 'No NPU detected · falls back cleanly to ' + npuInfo.fallbackBackend.toUpperCase();
}

function getSettingsFromState(data) {
  var s = (data && data.settings && typeof data.settings === 'object') ? data.settings : (data || {});
  var rawRb = (s.reasoningBudget !== undefined ? s.reasoningBudget : (data && data.reasoningBudget !== undefined ? data.reasoningBudget : 0));
  var rbNum = Number(rawRb);
  if (!isFinite(rbNum)) rbNum = 0;
  var rawMlt = (s.maxLocalTools !== undefined ? s.maxLocalTools : (data && data.maxLocalTools !== undefined ? data.maxLocalTools : 24));
  var mltNum = Number(rawMlt);
  if (!isFinite(mltNum) || mltNum <= 0) mltNum = 24;
  return {
    contextSize: Number(s.contextSize || s.nCtx || (data && data.contextSize) || 8192),
    kvCacheQuant: String(s.kvCacheQuant || (data && data.kvCacheQuant) || 'q8_0'),
    backend: String(s.backend || (data && data.backend) || 'cpu'),
    idleTimeoutSec: (s.idleTimeoutSec !== undefined ? Number(s.idleTimeoutSec) : (data && data.idleTimeoutSec !== undefined ? Number(data.idleTimeoutSec) : 300)),
    compactLocalPrompt: (s.compactLocalPrompt !== undefined ? Boolean(s.compactLocalPrompt) : (data && data.compactLocalPrompt !== undefined ? Boolean(data.compactLocalPrompt) : true)),
    reasoningBudget: Math.round(rbNum),
    maxLocalTools: Math.round(mltNum),
    hasHfToken: Boolean(s.hasHfToken || (data && data.hasHfToken))
  };
}

function estimateLocalRamUsageMb(data, contextSize, kvCacheQuant) {
  var ctx = Number(contextSize || 8192);
  if (!isFinite(ctx) || ctx <= 0) ctx = 8192;
  var kv = String(kvCacheQuant || 'q8_0').toLowerCase();
  var kvBytesPerElem = kv === 'f16' ? 2.0 : (kv === 'q4_0' ? 0.5625 : 1.0625);
  var downloaded = getDownloadedModels(data);
  var srv = getServerInfo(data);
  var refModelMb = 0;
  var refModelName = '';
  for (var i = 0; i < downloaded.length; i++) {
    var m = downloaded[i];
    if (!m) continue;
    var mb = m.sizeMb !== undefined ? Number(m.sizeMb) : (Number(m.sizeBytes || 0) / (1024 * 1024));
    if (!isFinite(mb) || mb <= 0) continue;
    var mid = String(m.id || m.modelId || '');
    if (srv.activeModelId && mid === srv.activeModelId) {
      refModelMb = mb;
      refModelName = String(m.displayName || m.name || m.filename || mid);
      break;
    }
    if (mb > refModelMb) {
      refModelMb = mb;
      refModelName = String(m.displayName || m.name || m.filename || mid);
    }
  }
  var baseModelMb = refModelMb > 0 ? refModelMb : 2048;
  var elemsPerTok = baseModelMb <= 1400 ? 57344 : (baseModelMb <= 3000 ? 73728 : 81920);
  var kvMb = Math.round((ctx * elemsPerTok * kvBytesPerElem) / (1024 * 1024));
  var totalEstMb = Math.round(baseModelMb * 1.15 + kvMb + 350);
  return {
    modelMb: Math.round(baseModelMb),
    modelName: refModelName,
    kvMb: kvMb,
    totalEstMb: totalEstMb
  };
}

function getRuntimeInfo(data) {
  var rt = (data && data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
  var installed = (data && data.runtimeInstalled !== undefined)
    ? Boolean(data.runtimeInstalled)
    : Boolean(rt.installed);
  var installing = (data && data.runtimeInstalling !== undefined)
    ? Boolean(data.runtimeInstalling)
    : Boolean(rt.installing);
  var availableBackends = ['cpu', 'vulkan', 'opencl', 'npu'];
  if (data && Array.isArray(data.availableBackends) && data.availableBackends.length > 0) {
    availableBackends = data.availableBackends;
  } else if (rt.backends && typeof rt.backends === 'object') {
    var list = [];
    ['cpu', 'vulkan', 'opencl', 'npu'].forEach(function (b) {
      if (rt.backends[b]) list.push(b);
    });
    availableBackends = list.length > 0 ? list : ['cpu'];
  }
  return {
    installed: installed,
    installing: installing,
    availableBackends: availableBackends,
    npu: getNpuInfo(data),
    needsRepair: Boolean(rt.needsRepair),
    linkerError: String(rt.linkerError || '')
  };
}

function triggerRuntimeInstall(chosenBackend, isRepair) {
  var chosen = String(chosenBackend || localHfState.selectedBackend || 'cpu').trim().toLowerCase() || 'cpu';
  localHfState.selectedBackend = chosen;
  localHfState.runtimeInstalling = true;
  localHfState.runtimeStatusMsg = (isRepair ? 'Repairing / updating llama.cpp (' : 'Starting llama.cpp (') + chosen + ')...';
  localHfState.runtimeStatusErr = false;
  var call = callLocalBridge('installLocalLlmRuntime', chosen);
  if (!call.available) {
    localHfState.runtimeInstalling = false;
    setLocalStatus('err', 'Native Android bridge unavailable.');
  } else if (call.error) {
    localHfState.runtimeInstalling = false;
    setLocalStatus('err', 'Install failed: ' + call.error);
  }
  rerenderLocalHf();
}

function getDownloadedModels(data) {
  if (data && Array.isArray(data.downloadedModels)) return data.downloadedModels;
  if (data && Array.isArray(data.models)) return data.models;
  return [];
}

function getCuratedModels(data) {
  if (data && Array.isArray(data.curatedModels)) return data.curatedModels;
  if (data && Array.isArray(data.catalog)) return data.catalog;
  if (data && Array.isArray(data.curated)) return data.curated;
  return [];
}

function resolveModelDisplayName(data, modelId) {
  var id = String(modelId || '');
  if (!id) return '';
  var downloaded = getDownloadedModels(data);
  for (var i = 0; i < downloaded.length; i++) {
    var m = downloaded[i];
    if (!m) continue;
    if (String(m.id || m.modelId || '') === id) {
      return String(m.displayName || m.name || m.filename || id);
    }
  }
  return id;
}

function getServerInfo(data) {
  var srv = (data && data.server && typeof data.server === 'object') ? data.server : {};
  var rawState = '';
  if (data && (data.serverStatus || data.status)) {
    rawState = String(data.serverStatus || data.status).toLowerCase();
  } else if (srv.state) {
    rawState = String(srv.state).toLowerCase();
  } else if (srv.running) {
    rawState = 'running';
  } else {
    rawState = 'stopped';
  }
  var running = rawState === 'running' || Boolean(srv.running);
  var activeModelId = String(
    (data && data.activeModelId)
    || srv.loadedModelId
    || (data && data.settings && data.settings.activeModelId)
    || ''
  );
  var activeModelName = String((data && data.activeModelName) || '');
  if (!activeModelName && activeModelId) {
    activeModelName = resolveModelDisplayName(data, activeModelId);
  }
  var activeContextSize = Number(
    (data && (data.activeContextSize || data.activeNCtx))
    || srv.effectiveContextSize
    || (data && data.settings && data.settings.contextSize)
    || (data && data.contextSize)
    || 0
  );
  return {
    state: rawState,
    running: running,
    activeModelId: activeModelId,
    activeModelName: activeModelName,
    activeContextSize: activeContextSize,
    loadedBackend: String(srv.loadedBackend || (data && data.loadedBackend) || ''),
    requestedBackend: String(srv.requestedBackend || (data && data.requestedBackend) || ''),
    activeDevice: String(srv.activeDevice || ''),
    npuActive: Boolean(srv.npuActive),
    npuName: String(srv.npuName || ''),
    fallbackReason: String(srv.fallbackReason || ''),
    lastError: String(srv.lastError || (data && data.lastError) || '')
  };
}

function applyServerStatusSnapshot(statusObj, modelIdHint) {
  if (!statusObj || typeof statusObj !== 'object') return;
  if (!localHfState.data || typeof localHfState.data !== 'object') {
    localHfState.data = {};
  }
  var data = localHfState.data;
  var prevSrv = (data.server && typeof data.server === 'object') ? data.server : {};
  var nextSrv = {};
  var pk;
  for (pk in prevSrv) {
    if (Object.prototype.hasOwnProperty.call(prevSrv, pk)) nextSrv[pk] = prevSrv[pk];
  }
  for (pk in statusObj) {
    if (Object.prototype.hasOwnProperty.call(statusObj, pk)) nextSrv[pk] = statusObj[pk];
  }
  if (!nextSrv.loadedModelId && modelIdHint) {
    nextSrv.loadedModelId = String(modelIdHint);
  }
  data.server = nextSrv;
  if (nextSrv.state !== undefined) {
    data.serverStatus = String(nextSrv.state);
  } else if (nextSrv.running !== undefined) {
    data.serverStatus = nextSrv.running ? 'running' : 'stopped';
  }
  if (nextSrv.loadedModelId !== undefined) {
    data.activeModelId = String(nextSrv.loadedModelId || '');
  }
  if (nextSrv.effectiveContextSize !== undefined) {
    data.activeContextSize = Number(nextSrv.effectiveContextSize || 0);
  }
}

function clearServerStartTimer() {
  if (localHfState.serverStartTimer !== null) {
    try { clearTimeout(localHfState.serverStartTimer); } catch (_) {}
    localHfState.serverStartTimer = null;
  }
}

function clearThrottleTimers() {
  if (localHfState.installRenderTimer !== null) {
    try { clearTimeout(localHfState.installRenderTimer); } catch (_) {}
    localHfState.installRenderTimer = null;
  }
  if (localHfState.dlFallbackRenderTimer !== null) {
    try { clearTimeout(localHfState.dlFallbackRenderTimer); } catch (_) {}
    localHfState.dlFallbackRenderTimer = null;
  }
}

function updateInstallLogInDom() {
  var bodyEl = localHfState.activeBodyEl;
  if (!bodyEl || !isLocalModalOpen() || typeof bodyEl.querySelector !== 'function') return false;
  var logPre = bodyEl.querySelector('[data-agy-hf-install-log="1"]');
  var statusEl = bodyEl.querySelector('[data-agy-hf-install-status="1"]');
  if (!logPre) return false;
  logPre.textContent = localHfState.runtimeLog;
  if (typeof logPre.scrollHeight === 'number') {
    logPre.scrollTop = logPre.scrollHeight;
  }
  if (statusEl) {
    statusEl.textContent = localHfState.runtimeStatusMsg;
  }
  return true;
}

function scheduleInstallLogRender() {
  var now = Date.now();
  if (now - localHfState.lastInstallRenderMs >= 150) {
    localHfState.lastInstallRenderMs = now;
    if (localHfState.installRenderTimer !== null) {
      try { clearTimeout(localHfState.installRenderTimer); } catch (_) {}
      localHfState.installRenderTimer = null;
    }
    rerenderLocalHf();
    return;
  }
  if (localHfState.installRenderTimer !== null) return;
  try {
    localHfState.installRenderTimer = setTimeout(function () {
      localHfState.installRenderTimer = null;
      localHfState.lastInstallRenderMs = Date.now();
      if (!updateInstallLogInDom()) {
        rerenderLocalHf();
      }
    }, 150);
  } catch (_) {
    localHfState.installRenderTimer = null;
  }
}

function scheduleDlFallbackRender() {
  var now = Date.now();
  if (now - localHfState.lastDlFallbackRenderMs >= 250) {
    localHfState.lastDlFallbackRenderMs = now;
    if (localHfState.dlFallbackRenderTimer !== null) {
      try { clearTimeout(localHfState.dlFallbackRenderTimer); } catch (_) {}
      localHfState.dlFallbackRenderTimer = null;
    }
    rerenderLocalHf();
    return;
  }
  if (localHfState.dlFallbackRenderTimer !== null) return;
  try {
    localHfState.dlFallbackRenderTimer = setTimeout(function () {
      localHfState.dlFallbackRenderTimer = null;
      localHfState.lastDlFallbackRenderMs = Date.now();
      rerenderLocalHf();
    }, 250);
  } catch (_) {
    localHfState.dlFallbackRenderTimer = null;
  }
}

function scheduleServerStartWatchdog(modelId) {
  clearServerStartTimer();
  var watchedModelId = String(modelId || '');
  try {
    localHfState.serverStartTimer = setTimeout(function () {
      localHfState.serverStartTimer = null;
      if (!localHfState.serverStarting) return;
      if (watchedModelId && localHfState.startingModelId && localHfState.startingModelId !== watchedModelId) {
        return;
      }
      if (isLocalModalOpen()) {
        fetchLocalLlmState(false);
      } else {
        localHfState.serverStarting = false;
        localHfState.startingModelId = '';
      }
    }, 95000);
  } catch (_) {
    localHfState.serverStartTimer = null;
  }
}

function notifyLocalModelCatalogChanged() {
  // Single deduplicated refresh path: refreshCatalog() already resets caches and invokes getUserStatus().
  if (window.__agGoogleAccounts && typeof window.__agGoogleAccounts.refreshCatalog === 'function') {
    try {
      var r2 = window.__agGoogleAccounts.refreshCatalog();
      if (r2 && typeof r2.catch === 'function') r2.catch(function () {});
    } catch (_) {}
    return;
  }
  if (typeof window.__agUserStatusRefresh === 'function') {
    try {
      var r1 = window.__agUserStatusRefresh();
      if (r1 && typeof r1.catch === 'function') r1.catch(function () {});
    } catch (_) {}
  }
}

function deriveLocalModelId(repoId, filename) {
  var r = String(repoId || '').trim();
  var f = String(filename || '').trim();
  if (!r || !f) return '';
  var base = f.replace(/\.gguf$/i, '');
  var slug = (r + '--' + base).toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/\.{2,}/g, '.')
    .replace(/-{2,}/g, '-')
    .replace(/^[._-]+|[._-]+$/g, '');
  return slug.length > 140 ? slug.slice(0, 140) : slug;
}

function reconcileActiveDownloadKey(modelId, ev) {
  var id = String(modelId || '');
  if (!id) return null;
  var existing = localHfState.activeDownloads[id] || null;
  var evRepo = String((ev && (ev.repoId || (ev.model && ev.model.repoId))) || '');
  var evFile = String((ev && (ev.filename || (ev.model && ev.model.filename))) || '');
  var keys = Object.keys(localHfState.activeDownloads);
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    if (k === id) continue;
    var dl = localHfState.activeDownloads[k];
    if (!dl) continue;
    var matchesDerived = dl._derivedModelId && dl._derivedModelId === id;
    var matchesPair = evRepo && evFile && dl.repoId === evRepo && dl.filename === evFile;
    if (matchesDerived || matchesPair) {
      if (!existing) existing = dl;
      delete localHfState.activeDownloads[k];
    }
  }
  return existing;
}

function isModelDownloading(repoId, filename) {
  var r = String(repoId || '');
  var f = String(filename || '');
  var derived = deriveLocalModelId(r, f);
  var slashKey = (r && f) ? (r + '/' + f) : '';
  var keys = Object.keys(localHfState.activeDownloads);
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    var dl = localHfState.activeDownloads[k];
    if (!dl) continue;
    if ((slashKey && k === slashKey) || (derived && (k === derived || dl._derivedModelId === derived))) {
      return true;
    }
    if (r && f && dl.repoId === r && dl.filename === f) {
      return true;
    }
  }
  return false;
}

function nextLocalReqId(prefix) {
  localHfState.reqCounter += 1;
  return String(prefix || 'hf') + '_' + Date.now() + '_' + localHfState.reqCounter;
}

function isLocalModalOpen() {
  if (localHfState.activeCtx && typeof localHfState.activeCtx.isOpen === 'function') {
    return Boolean(localHfState.activeCtx.isOpen());
  }
  return Boolean(activeModalEl && document.body && document.body.contains(activeModalEl));
}

function setLocalStatus(type, msg) {
  localHfState.localStatusType = type || '';
  localHfState.localStatusMsg = msg || '';
}

function fetchLocalLlmState(skipRender) {
  var res = callLocalBridge('getLocalLlmState');
  if (!res.available) {
    localHfState.bridgeMissing = true;
    localHfState.loaded = true;
    localHfState.data = null;
    if (!skipRender) rerenderLocalHf();
    return null;
  }
  localHfState.bridgeMissing = false;
  var parsed = parseJsonSafe(res.value);
  if (res.error) {
    setLocalStatus('err', 'Failed to read local engine state: ' + res.error);
  }
  if (parsed && typeof parsed === 'object') {
    if (parsed.ok === false) {
      localHfState.loaded = true;
      setLocalStatus('err', String(parsed.error || 'Failed to read local engine state.'));
      if (!skipRender) rerenderLocalHf();
      return parsed;
    }
    localHfState.data = parsed;
    localHfState.loaded = true;
    var rt = getRuntimeInfo(parsed);
    localHfState.runtimeInstalling = rt.installing;
    var srv = getServerInfo(parsed);
    if (srv.state === 'starting') {
      localHfState.serverStarting = true;
      if (srv.activeModelId) {
        localHfState.startingModelId = srv.activeModelId;
      }
      if (localHfState.serverStartTimer === null) {
        scheduleServerStartWatchdog(localHfState.startingModelId);
      }
    } else {
      localHfState.serverStarting = false;
      localHfState.startingModelId = '';
      clearServerStartTimer();
    }
    var settings = getSettingsFromState(parsed);
    if (!localHfState.settingsDraft) {
      localHfState.selectedBackend = settings.backend || 'cpu';
      localHfState.settingsDraft = {
        contextSize: settings.contextSize,
        kvCacheQuant: settings.kvCacheQuant,
        backend: settings.backend,
        idleTimeoutSec: settings.idleTimeoutSec,
        compactLocalPrompt: settings.compactLocalPrompt,
        reasoningBudget: settings.reasoningBudget,
        maxLocalTools: settings.maxLocalTools,
        hfToken: ''
      };
      localHfState.settingsTokenClear = false;
    }
    if (Array.isArray(parsed.activeDownloads)) {
      var nextMap = {};
      parsed.activeDownloads.forEach(function (dl) {
        if (dl && dl.modelId) {
          nextMap[String(dl.modelId)] = dl;
        }
      });
      localHfState.activeDownloads = nextMap;
    }
  } else {
    localHfState.loaded = true;
  }
  if (!skipRender) rerenderLocalHf();
  return parsed;
}

function rerenderLocalHf() {
  if (!isLocalModalOpen()) return;
  if (localHfState.activeCtx && typeof localHfState.activeCtx.isActiveTab === 'function') {
    if (!localHfState.activeCtx.isActiveTab()) return;
  }
  if (localHfState.activeCtx && typeof localHfState.activeCtx.render === 'function') {
    localHfState.activeCtx.render();
  }
}

function updateActiveDownloadProgressInDom(modelId, dl) {
  var bodyEl = localHfState.activeBodyEl;
  if (!bodyEl || !isLocalModalOpen()) return false;
  var targetId = String(modelId || '');
  var card = null;
  if (typeof bodyEl.querySelectorAll === 'function') {
    var cards = bodyEl.querySelectorAll('[data-agy-hf-dl-card]');
    for (var i = 0; i < cards.length; i++) {
      if (cards[i] && typeof cards[i].getAttribute === 'function'
          && cards[i].getAttribute('data-agy-hf-dl-card') === targetId) {
        card = cards[i];
        break;
      }
    }
  }
  if (!card) return false;

  var pct = computeDownloadPercent(dl);
  var fill = typeof card.querySelector === 'function' ? card.querySelector('.agy-hf-progress-fill') : null;
  if (fill && fill.style) {
    fill.style.width = pct + '%';
  }
  var label = typeof card.querySelector === 'function' ? card.querySelector('.agy-hf-dl-meta') : null;
  if (label) {
    label.textContent = formatDownloadMeta(dl, pct);
  }
  return true;
}

function computeDownloadPercent(dl) {
  if (!dl) return 0;
  var p = (dl.percent !== undefined ? Number(dl.percent) : (dl.progress !== undefined ? Number(dl.progress) : NaN));
  if (isFinite(p)) {
    if (p > 0 && p <= 1 && Number(dl.totalBytes || 0) > 100 && dl.percent === undefined) {
      p = p * 100;
    }
    return Math.max(0, Math.min(100, Math.round(p)));
  }
  var got = Number(dl.downloadedBytes || dl.bytesDownloaded || 0);
  var tot = Number(dl.totalBytes || 0);
  if (tot > 0 && got >= 0) {
    return Math.max(0, Math.min(100, Math.round((got / tot) * 100)));
  }
  return 0;
}

function formatSpeed(bytesPerSec) {
  var bps = Number(bytesPerSec || 0);
  if (!isFinite(bps) || bps <= 0) return '';
  if (bps >= 1024 * 1024) return (bps / (1024 * 1024)).toFixed(1) + ' MB/s';
  if (bps >= 1024) return Math.round(bps / 1024) + ' KB/s';
  return Math.round(bps) + ' B/s';
}

function formatDownloadMeta(dl, pct) {
  var got = Number(dl.downloadedBytes || dl.bytesDownloaded || 0);
  var tot = Number(dl.totalBytes || 0);
  var gotStr = formatMb(got, true);
  var speedStr = formatSpeed(dl.bytesPerSec);
  var suffix = speedStr ? (' · ' + speedStr) : '';
  if (tot > 0) {
    return gotStr + ' / ' + formatMb(tot, true) + ' (' + pct + '%)' + suffix;
  }
  return gotStr + ' downloaded (' + pct + '%)' + suffix;
}

function handleLocalLlmEvent(rawEvent) {
  var ev = parseJsonSafe(rawEvent);
  if (!ev || typeof ev !== 'object') return;
  var kind = String(ev.type || ev.event || ev.kind || '');
  var modalOpen = isLocalModalOpen();

  if (kind === 'download_progress' || kind === 'downloadProgress') {
    var modelId = String(ev.modelId || ev.id || '');
    if (modelId) {
      var prev = reconcileActiveDownloadKey(modelId, ev) || {};
      var hadExisting = Boolean(localHfState.activeDownloads[modelId]);
      var merged = {
        modelId: modelId,
        repoId: ev.repoId || prev.repoId || '',
        displayName: ev.displayName || prev.displayName || ev.filename || prev.filename || modelId,
        filename: ev.filename || prev.filename || '',
        downloadedBytes: ev.downloadedBytes !== undefined ? ev.downloadedBytes : (ev.bytesDownloaded !== undefined ? ev.bytesDownloaded : prev.downloadedBytes),
        totalBytes: ev.totalBytes !== undefined ? ev.totalBytes : prev.totalBytes,
        bytesPerSec: ev.bytesPerSec !== undefined ? Number(ev.bytesPerSec) : prev.bytesPerSec,
        percent: ev.percent,
        progress: ev.progress,
        status: ev.status || 'downloading'
      };
      localHfState.activeDownloads[modelId] = merged;
      if (!modalOpen) return;
      if (hadExisting && updateActiveDownloadProgressInDom(modelId, merged)) {
        return;
      }
      if (!hadExisting) {
        localHfState.lastDlFallbackRenderMs = Date.now();
        rerenderLocalHf();
      } else {
        scheduleDlFallbackRender();
      }
    }
    return;
  }

  if (kind === 'download_complete' || kind === 'downloadComplete') {
    if (localHfState.dlFallbackRenderTimer !== null) {
      try { clearTimeout(localHfState.dlFallbackRenderTimer); } catch (_) {}
      localHfState.dlFallbackRenderTimer = null;
    }
    if (ev.modelId) {
      reconcileActiveDownloadKey(ev.modelId, ev);
      delete localHfState.activeDownloads[String(ev.modelId)];
    }
    var doneLabel = (ev.model && (ev.model.displayName || ev.model.filename))
      || ev.displayName || ev.filename || ev.modelId || 'model';
    setLocalStatus('ok', 'Download complete: ' + doneLabel);
    notifyLocalModelCatalogChanged();
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'download_cancelled' || kind === 'downloadCancelled') {
    if (localHfState.dlFallbackRenderTimer !== null) {
      try { clearTimeout(localHfState.dlFallbackRenderTimer); } catch (_) {}
      localHfState.dlFallbackRenderTimer = null;
    }
    if (ev.modelId) {
      reconcileActiveDownloadKey(ev.modelId, ev);
      delete localHfState.activeDownloads[String(ev.modelId)];
    }
    setLocalStatus('ok', 'Download cancelled.');
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'download_error' || kind === 'downloadError') {
    if (localHfState.dlFallbackRenderTimer !== null) {
      try { clearTimeout(localHfState.dlFallbackRenderTimer); } catch (_) {}
      localHfState.dlFallbackRenderTimer = null;
    }
    if (ev.modelId) {
      reconcileActiveDownloadKey(ev.modelId, ev);
      delete localHfState.activeDownloads[String(ev.modelId)];
    }
    setLocalStatus('err', String(ev.error || ev.message || 'Download failed.'));
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'install_start' || kind === 'install_log'
      || kind === 'runtime_install_progress' || kind === 'runtimeProgress') {
    var wasInstalling = localHfState.runtimeInstalling;
    localHfState.runtimeInstalling = true;
    var chunk = String(ev.line || ev.message || ev.output || '');
    if (chunk) {
      localHfState.runtimeLog = (localHfState.runtimeLog ? (localHfState.runtimeLog + '\n') : '') + chunk;
      if (localHfState.runtimeLog.length > 4000) {
        localHfState.runtimeLog = localHfState.runtimeLog.slice(-4000);
      }
    }
    localHfState.runtimeStatusMsg = chunk || 'Installing llama.cpp...';
    localHfState.runtimeStatusErr = false;
    if (modalOpen) {
      if (kind === 'install_start' || !wasInstalling) {
        localHfState.lastInstallRenderMs = Date.now();
        rerenderLocalHf();
      } else if (!updateInstallLogInDom()) {
        scheduleInstallLogRender();
      }
    }
    return;
  }

  if (kind === 'install_done' || kind === 'runtime_install_complete' || kind === 'runtimeInstalled') {
    if (localHfState.installRenderTimer !== null) {
      try { clearTimeout(localHfState.installRenderTimer); } catch (_) {}
      localHfState.installRenderTimer = null;
    }
    localHfState.runtimeInstalling = false;
    if (ev.backend) {
      localHfState.selectedBackend = String(ev.backend).trim().toLowerCase() || localHfState.selectedBackend;
    }
    localHfState.settingsDraft = null;
    localHfState.runtimeStatusMsg = 'llama.cpp installed successfully.';
    localHfState.runtimeStatusErr = false;
    setLocalStatus('ok', 'llama.cpp runtime is ready.');
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'install_error' || kind === 'runtime_install_error' || kind === 'runtimeError') {
    if (localHfState.installRenderTimer !== null) {
      try { clearTimeout(localHfState.installRenderTimer); } catch (_) {}
      localHfState.installRenderTimer = null;
    }
    localHfState.runtimeInstalling = false;
    var rErr = String(ev.error || ev.message || 'Runtime installation failed.');
    localHfState.runtimeStatusMsg = rErr;
    localHfState.runtimeStatusErr = true;
    setLocalStatus('err', rErr);
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'server_starting') {
    var startModelId = String(ev.modelId || localHfState.startingModelId || '');
    var rtMode = String(ev.runtimeMode || '');
    localHfState.serverStarting = true;
    if (startModelId) {
      localHfState.startingModelId = startModelId;
    }
    applyServerStatusSnapshot({
      state: 'starting',
      running: false,
      loadedModelId: startModelId,
      loadedBackend: rtMode,
      requestedBackend: rtMode,
      npuActive: false,
      fallbackReason: ''
    }, startModelId);
    var startName = resolveModelDisplayName(localHfState.data, startModelId) || 'local model';
    var startModeLabel = rtMode ? formatBackendLabel(rtMode, getNpuInfo(localHfState.data)) : '';
    setLocalStatus('ok', 'Starting ' + startName + (startModeLabel ? (' (' + startModeLabel + ')') : '') + '...');
    scheduleServerStartWatchdog(startModelId);
    if (modalOpen) rerenderLocalHf();
    return;
  }

  if (kind === 'server_started') {
    var startedModelId = String(
      ev.modelId
      || (ev.status && ev.status.loadedModelId)
      || localHfState.startingModelId
      || ''
    );
    localHfState.serverStarting = false;
    localHfState.serverStopping = false;
    localHfState.restartRequired = false;
    localHfState.startingModelId = '';
    clearServerStartTimer();
    if (ev.status && typeof ev.status === 'object') {
      applyServerStatusSnapshot(ev.status, startedModelId);
    } else {
      applyServerStatusSnapshot({
        state: 'running',
        running: true,
        loadedModelId: startedModelId,
        lastError: ''
      }, startedModelId);
    }
    if (ev.status && ev.status.npuActive) {
      var npuTag = String(ev.status.npuName || ev.status.activeDevice || 'NPU');
      setLocalStatus('ok', 'Local model server running on NPU (' + npuTag + ').');
    } else if (ev.status && ev.status.fallbackReason) {
      setLocalStatus('ok', 'Local model server running (' + String(ev.status.fallbackReason) + ').');
    } else {
      setLocalStatus('ok', 'Local model server is running.');
    }
    notifyLocalModelCatalogChanged();
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'server_error') {
    var errMsg = String(ev.error || ev.message || 'Server error.');
    var evModelId = String(ev.modelId || '');
    if (evModelId && localHfState.serverStarting && localHfState.startingModelId
        && evModelId !== localHfState.startingModelId) {
      // Stale error from a previous model start attempt: still reconcile state cleanly.
      setLocalStatus('err', errMsg);
      if (modalOpen) fetchLocalLlmState(false);
      return;
    }
    localHfState.serverStarting = false;
    localHfState.serverStopping = false;
    localHfState.startingModelId = '';
    clearServerStartTimer();
    applyServerStatusSnapshot({
      state: 'error',
      running: false,
      lastError: errMsg
    }, evModelId);
    setLocalStatus('err', errMsg);
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'server_stopped') {
    localHfState.serverStarting = false;
    localHfState.serverStopping = false;
    localHfState.restartRequired = false;
    localHfState.startingModelId = '';
    clearServerStartTimer();
    applyServerStatusSnapshot({
      state: 'stopped',
      running: false,
      loadedModelId: ''
    }, '');
    setLocalStatus('ok', 'Local model server stopped.');
    notifyLocalModelCatalogChanged();
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'model_deleted' || kind === 'modelDeleted') {
    var delId = String(ev.modelId || ev.id || '');
    if (delId) {
      delete localHfState.deletingModels[delId];
      if (localHfState.startingModelId === delId) {
        localHfState.serverStarting = false;
        localHfState.startingModelId = '';
        clearServerStartTimer();
      }
    } else {
      localHfState.deletingModels = {};
    }
    if (ev.ok === false || ev.error) {
      setLocalStatus('err', String(ev.error || ev.message || 'Failed to delete model.'));
    } else {
      var delLabel = resolveModelDisplayName(localHfState.data, delId) || delId || 'model';
      setLocalStatus('ok', 'Deleted ' + delLabel + '.');
      notifyLocalModelCatalogChanged();
    }
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'state_changed') {
    if (modalOpen) fetchLocalLlmState(false);
  }
}

function handleLocalLlmSearchResult(arg1, arg2) {
  var reqId = '';
  var res = null;
  if (arg2 !== undefined) {
    reqId = String(arg1 || '');
    res = parseJsonSafe(arg2);
  } else {
    res = parseJsonSafe(arg1);
    reqId = (res && res.requestId) ? String(res.requestId) : '';
  }
  if (!res || typeof res !== 'object') return;
  if (localHfState.searchRequestId && reqId && reqId !== localHfState.searchRequestId) {
    return;
  }
  localHfState.searchLoading = false;
  if (res.ok === false || res.error) {
    localHfState.searchError = String(res.error || 'Search failed.');
    localHfState.searchResults = [];
  } else {
    localHfState.searchError = '';
    var list = Array.isArray(res.results) ? res.results : (Array.isArray(res.models) ? res.models : []);
    localHfState.searchResults = list;
  }
  if (isLocalModalOpen()) rerenderLocalHf();
}

function handleLocalLlmFilesResult(arg1, arg2) {
  var reqId = '';
  var res = null;
  if (arg2 !== undefined) {
    reqId = String(arg1 || '');
    res = parseJsonSafe(arg2);
  } else {
    res = parseJsonSafe(arg1);
    reqId = (res && res.requestId) ? String(res.requestId) : '';
  }
  if (!res || typeof res !== 'object') return;
  var repoId = String(res.repoId || '');
  if (!repoId && reqId) {
    var knownRepos = Object.keys(localHfState.repoFilesReqIds);
    for (var i = 0; i < knownRepos.length; i++) {
      if (localHfState.repoFilesReqIds[knownRepos[i]] === reqId) {
        repoId = knownRepos[i];
        break;
      }
    }
  }
  if (!repoId) return;
  var expectedReq = localHfState.repoFilesReqIds[repoId];
  if (expectedReq && reqId && reqId !== expectedReq) {
    return;
  }
  localHfState.repoFilesLoading[repoId] = false;
  if (res.ok === false || res.error) {
    localHfState.repoFilesError[repoId] = String(res.error || 'Failed to list repository files.');
    localHfState.repoFilesById[repoId] = [];
  } else {
    localHfState.repoFilesError[repoId] = '';
    localHfState.repoFilesById[repoId] = Array.isArray(res.files) ? res.files : [];
  }
  if (isLocalModalOpen()) rerenderLocalHf();
}

function installLocalHfWindowHooks() {
  if (localHfState.hooksInstalled) return;
  localHfState.hooksInstalled = true;

  var prevEvent = window.__onAgLocalLlmEvent;
  window.__onAgLocalLlmEvent = function (payload) {
    if (typeof prevEvent === 'function') {
      try { prevEvent.apply(this, arguments); } catch (_) {}
    }
    handleLocalLlmEvent(payload);
  };

  var prevSearch = window.__onAgLocalLlmSearchResult;
  window.__onAgLocalLlmSearchResult = function (arg1, arg2) {
    if (typeof prevSearch === 'function') {
      try { prevSearch.apply(this, arguments); } catch (_) {}
    }
    handleLocalLlmSearchResult(arg1, arg2);
  };

  var prevFiles = window.__onAgLocalLlmFilesResult;
  window.__onAgLocalLlmFilesResult = function (arg1, arg2) {
    if (typeof prevFiles === 'function') {
      try { prevFiles.apply(this, arguments); } catch (_) {}
    }
    handleLocalLlmFilesResult(arg1, arg2);
  };
}

function refreshLocalHfTab() {
  localHfState.settingsDraft = null;
  localHfState.settingsTokenClear = false;
  setLocalStatus('', '');
  fetchLocalLlmState(false);
}

function createHfBadge(text, variant) {
  var span = document.createElement('span');
  span.className = 'agy-hf-badge' + (variant ? (' ' + variant) : '');
  span.textContent = text;
  return span;
}

function buildBackendPickerItems(availBackends, npuInfo) {
  var avail = Array.isArray(availBackends) ? availBackends : ['cpu'];
  return ['cpu', 'vulkan', 'opencl', 'npu'].map(function (b) {
    var isOpt = avail.indexOf(b) === -1 && b !== 'cpu';
    if (b === 'npu') {
      var npuBadge = (npuInfo && npuInfo.nativeSupported)
        ? 'Native'
        : ((npuInfo && npuInfo.hardwareDetected) ? 'Fallback' : 'Optional');
      return {
        value: 'npu',
        label: formatBackendLabel('npu', npuInfo),
        badge: npuBadge,
        sub: getNpuOptionSubtitle(npuInfo)
      };
    }
    var sub = b === 'cpu'
      ? 'Compatible with all ARM64 devices (recommended default)'
      : (b === 'vulkan'
        ? (isOpt ? 'Optional GPU acceleration via Vulkan (device support varies)' : 'GPU acceleration via Vulkan')
        : (isOpt ? 'Optional GPU acceleration via OpenCL (Adreno / Mali devices)' : 'GPU acceleration via OpenCL'));
    return {
      value: b,
      label: formatBackendLabel(b, npuInfo) + (isOpt ? ' (optional)' : ''),
      sub: sub
    };
  });
}

function createBackendPickerButton(availBackends, ariaLabel, subtitleText, npuInfo) {
  var items = buildBackendPickerItems(availBackends, npuInfo);
  var curVal = String(localHfState.selectedBackend || 'cpu').toLowerCase();
  var curObj = items.find(function (o) { return o.value === curVal; }) || items[0];
  var btn = createPickerButton({
    label: curObj.label,
    title: ariaLabel || 'Inference Backend',
    compact: true,
    onClick: function () {
      openOptionSheet({
        title: ariaLabel || 'Inference Backend',
        subtitle: subtitleText || 'Select the compute backend for local llama.cpp inference',
        value: localHfState.selectedBackend || 'cpu',
        groups: [{ items: items }],
        onSelect: function (val) {
          localHfState.selectedBackend = String(val || 'cpu');
          rerenderLocalHf();
        }
      });
    }
  });
  btn.className += ' agy-hf-backend-select';
  btn.setAttribute('aria-label', ariaLabel || 'Inference Backend');
  btn.setAttribute('data-picker-title', ariaLabel || 'Inference Backend');
  return btn;
}

function selectLocalAccelerator(mode) {
  var nextMode = String(mode || 'cpu').trim().toLowerCase();
  if (localHfState.acceleratorSaving || localHfState.serverStarting) return;
  var curSettings = getSettingsFromState(localHfState.data);
  if (curSettings.backend === nextMode && localHfState.selectedBackend === nextMode) {
    return;
  }
  var prevSelected = localHfState.selectedBackend;
  var prevDraftBackend = localHfState.settingsDraft ? localHfState.settingsDraft.backend : null;
  var srvNow = getServerInfo(localHfState.data);
  var npuInfo = getNpuInfo(localHfState.data);
  localHfState.selectedBackend = nextMode;
  if (localHfState.settingsDraft) {
    localHfState.settingsDraft.backend = nextMode;
  }
  localHfState.acceleratorSaving = true;
  var payload = {
    backend: nextMode,
    autoRestart: Boolean(srvNow.running && srvNow.activeModelId)
  };
  var res = callLocalBridge('saveLocalLlmSettings', JSON.stringify(payload));
  localHfState.acceleratorSaving = false;
  var parsedRes = parseJsonSafe(res.value);
  if (!res.available) {
    localHfState.selectedBackend = prevSelected;
    if (localHfState.settingsDraft && prevDraftBackend !== null) localHfState.settingsDraft.backend = prevDraftBackend;
    setLocalStatus('err', 'Native Android bridge unavailable.');
  } else if (res.error) {
    localHfState.selectedBackend = prevSelected;
    if (localHfState.settingsDraft && prevDraftBackend !== null) localHfState.settingsDraft.backend = prevDraftBackend;
    setLocalStatus('err', 'Failed to switch accelerator: ' + res.error);
  } else if (parsedRes && parsedRes.ok === false) {
    localHfState.selectedBackend = prevSelected;
    if (localHfState.settingsDraft && prevDraftBackend !== null) localHfState.settingsDraft.backend = prevDraftBackend;
    setLocalStatus('err', 'Failed to switch accelerator: ' + String(parsedRes.error || 'Unknown error'));
  } else {
    if (localHfState.data && localHfState.data.settings && typeof localHfState.data.settings === 'object') {
      localHfState.data.settings.backend = nextMode;
    }
    if (parsedRes && (parsedRes.restarting === true || parsedRes.starting === true)) {
      var rModelId = String(parsedRes.modelId || srvNow.activeModelId || '');
      localHfState.serverStarting = true;
      localHfState.restartRequired = false;
      localHfState.startingModelId = rModelId;
      applyServerStatusSnapshot({
        state: 'starting',
        running: false,
        loadedModelId: rModelId,
        requestedBackend: nextMode,
        npuActive: false,
        fallbackReason: ''
      }, rModelId);
      setLocalStatus('ok', 'Switching to ' + formatBackendLabel(nextMode, npuInfo) + ' and restarting local server...');
      scheduleServerStartWatchdog(rModelId);
      notifyLocalModelCatalogChanged();
      rerenderLocalHf();
      return;
    }
    if (parsedRes && parsedRes.alreadyRunning === true) {
      localHfState.restartRequired = false;
      if (parsedRes.server && typeof parsedRes.server === 'object') {
        applyServerStatusSnapshot(parsedRes.server, srvNow.activeModelId);
      }
      setLocalStatus('ok', 'Accelerator set to ' + formatBackendLabel(nextMode, npuInfo) + '.');
      fetchLocalLlmState(false);
      return;
    }
    if (parsedRes && parsedRes.restartRequired === true) {
      localHfState.restartRequired = true;
      setLocalStatus('ok', 'Accelerator set to ' + formatBackendLabel(nextMode, npuInfo) + '. Tap Reload on the active model to apply.');
    } else {
      localHfState.restartRequired = false;
      setLocalStatus('ok', 'Accelerator set to ' + formatBackendLabel(nextMode, npuInfo) + '.');
    }
    fetchLocalLlmState(false);
    return;
  }
  rerenderLocalHf();
}

function buildNpuBannerDescriptor(selectedBackend, srv, npuInfo) {
  var reqIsNpu = selectedBackend === 'npu' || srv.requestedBackend === 'npu';
  if (srv.running && srv.npuActive) {
    var devLabel = srv.activeDevice ? (' · device ' + srv.activeDevice) : '';
    var name = srv.npuName || npuInfo.name || 'NPU';
    return {
      cls: 'native',
      text: 'NPU Active: ' + name + devLabel + ' — offloading model layers to NPU.'
    };
  }
  if (srv.running && srv.fallbackReason) {
    return {
      cls: 'fallback',
      text: srv.fallbackReason
    };
  }
  if (!reqIsNpu) {
    return null;
  }
  if (npuInfo.nativeSupported) {
    return {
      cls: 'ready',
      text: npuInfo.statusMessage
    };
  }
  return {
    cls: 'fallback',
    text: npuInfo.statusMessage
  };
}

function renderEngineSection(body, data) {
  var card = document.createElement('div');
  card.className = 'agy-ai-section agy-hf-card';

  var head = document.createElement('div');
  head.className = 'agy-hf-card-head';
  var title = document.createElement('div');
  title.className = 'agy-ai-label';
  title.textContent = 'Device & Runtime Engine';
  head.appendChild(title);

  var dev = getDeviceInfo(data);
  var rt = getRuntimeInfo(data);
  var srv = getServerInfo(data);
  var runtimeInstalled = rt.installed;
  var isStarting = localHfState.serverStarting || srv.state === 'starting';
  var serverStatus = isStarting ? 'starting' : srv.state;

  if (runtimeInstalled) {
    var statusLabel = 'Stopped';
    var statusCls = 'muted';
    if (serverStatus === 'running') {
      statusLabel = 'Running';
      statusCls = 'fit';
    } else if (serverStatus === 'starting') {
      statusLabel = 'Starting...';
      statusCls = 'tight';
    } else if (serverStatus === 'error') {
      statusLabel = 'Error';
      statusCls = 'too-large';
    }
    head.appendChild(createHfBadge(statusLabel, statusCls));
  } else {
    head.appendChild(createHfBadge('Not Installed', 'tight'));
  }
  card.appendChild(head);

  // RAM & Storage metrics
  var metrics = document.createElement('div');
  metrics.className = 'agy-hf-metrics';

  var ramRow = document.createElement('div');
  ramRow.className = 'agy-hf-metric-row';
  var ramLabel = document.createElement('span');
  ramLabel.className = 'agy-ai-hint';
  ramLabel.textContent = 'RAM (Available / Total): ' + formatGb(dev.availRamMb) + ' / ' + formatGb(dev.totalRamMb);
  ramRow.appendChild(ramLabel);
  metrics.appendChild(ramRow);

  var barTrack = document.createElement('div');
  barTrack.className = 'agy-hf-progress-track';
  var ramFill = document.createElement('div');
  ramFill.className = 'agy-hf-ram-fill';
  var usedPct = 0;
  if (dev.totalRamMb > 0) {
    usedPct = Math.max(0, Math.min(100, Math.round(((dev.totalRamMb - dev.availRamMb) / dev.totalRamMb) * 100)));
  }
  ramFill.style.width = usedPct + '%';
  barTrack.appendChild(ramFill);
  metrics.appendChild(barTrack);

  var storageHint = document.createElement('div');
  storageHint.className = 'agy-ai-hint';
  storageHint.textContent = 'Free Storage: ' + formatGb(dev.freeStorageMb);
  metrics.appendChild(storageHint);

  var npuInfo = rt.npu || getNpuInfo(data);
  var curSettings = getSettingsFromState(data);
  var activePrefBackend = String(curSettings.backend || localHfState.selectedBackend || 'cpu').toLowerCase();

  var npuRow = document.createElement('div');
  npuRow.className = 'agy-hf-hw-row';
  npuRow.setAttribute('data-agy-hf-npu-info', '1');
  var npuLabel = document.createElement('span');
  npuLabel.className = 'agy-ai-hint';
  if (npuInfo.hardwareDetected) {
    var socSuffix = (npuInfo.socModel && npuInfo.name.toLowerCase().indexOf(npuInfo.socModel.toLowerCase()) === -1)
      ? (' (' + npuInfo.socModel + ')')
      : '';
    npuLabel.textContent = 'NPU: ' + npuInfo.name + socSuffix;
  } else {
    npuLabel.textContent = 'NPU: Not detected';
  }
  npuRow.appendChild(npuLabel);
  if (npuInfo.nativeSupported) {
    npuRow.appendChild(createHfBadge(npuInfo.deviceId ? ('Native · ' + npuInfo.deviceId) : 'Native Ready', 'fit'));
  } else if (npuInfo.hardwareDetected) {
    npuRow.appendChild(createHfBadge('Detected', activePrefBackend === 'npu' ? 'accent' : 'muted'));
  } else {
    npuRow.appendChild(createHfBadge('Unavailable', 'muted'));
  }
  metrics.appendChild(npuRow);
  card.appendChild(metrics);

  if (!runtimeInstalled) {
    var installHint = document.createElement('div');
    installHint.className = 'agy-ai-hint';
    installHint.textContent = 'Install the local llama.cpp runtime engine to run GGUF models offline on-device.';
    card.appendChild(installHint);

    var installRow = document.createElement('div');
    installRow.className = 'agy-ai-row';

    var backendBtn = createBackendPickerButton(
      rt.availableBackends,
      'Inference Backend',
      'Choose the compute backend for installing llama.cpp',
      npuInfo
    );
    installRow.appendChild(backendBtn);

    var installBtn = document.createElement('button');
    installBtn.type = 'button';
    installBtn.className = 'agy-ai-btn agy-ai-btn-primary';
    installBtn.setAttribute('data-agy-hf-install-runtime', '1');
    installBtn.disabled = localHfState.runtimeInstalling;
    installBtn.textContent = localHfState.runtimeInstalling ? 'Installing...' : 'Install llama.cpp';
    installBtn.addEventListener('click', function () {
      triggerRuntimeInstall(localHfState.selectedBackend || 'cpu', false);
    });
    installRow.appendChild(installBtn);
    card.appendChild(installRow);

    if (String(localHfState.selectedBackend || '').toLowerCase() === 'npu') {
      var preInstallNpuNote = document.createElement('div');
      preInstallNpuNote.className = 'agy-hf-npu-banner ' + (npuInfo.nativeSupported ? 'ready' : 'fallback');
      preInstallNpuNote.setAttribute('data-agy-hf-npu-status', '1');
      preInstallNpuNote.textContent = npuInfo.statusMessage;
      card.appendChild(preInstallNpuNote);
    }

    if (localHfState.runtimeStatusMsg) {
      var rMsg = document.createElement('div');
      rMsg.className = 'agy-ai-status ' + (localHfState.runtimeStatusErr ? 'err' : 'ok');
      rMsg.setAttribute('data-agy-hf-install-status', '1');
      rMsg.textContent = localHfState.runtimeStatusMsg;
      card.appendChild(rMsg);
    }
    if (localHfState.runtimeLog) {
      var installLogPre = document.createElement('pre');
      installLogPre.className = 'agy-hf-log';
      installLogPre.setAttribute('data-agy-hf-install-log', '1');
      installLogPre.textContent = localHfState.runtimeLog;
      card.appendChild(installLogPre);
    }
  } else {
    var activeModelId = isStarting
      ? String(localHfState.startingModelId || srv.activeModelId || '')
      : srv.activeModelId;
    var activeModelLabel = isStarting
      ? (resolveModelDisplayName(data, activeModelId) || activeModelId)
      : (srv.activeModelName || activeModelId);
    var activeCtx = srv.activeContextSize;
    var srvInfo = document.createElement('div');
    srvInfo.className = 'agy-hf-server-meta';
    var mText = document.createElement('span');
    mText.className = 'agy-ai-hint';
    if (isStarting) {
      mText.textContent = 'Starting: ' + (activeModelLabel || 'local model') + '...';
    } else if (srv.running && activeModelId) {
      var activeBackendTag = '';
      if (srv.npuActive) {
        activeBackendTag = ' · NPU (' + (srv.activeDevice || srv.npuName || npuInfo.name || 'NPU') + ')';
      } else if (srv.loadedBackend) {
        activeBackendTag = ' · ' + srv.loadedBackend.toUpperCase();
      }
      mText.textContent = 'Active Model: ' + activeModelLabel
        + (activeCtx > 0 ? (' · n_ctx ' + activeCtx) : '')
        + activeBackendTag;
    } else if (serverStatus === 'error' && srv.lastError) {
      mText.textContent = 'Last Error: ' + srv.lastError;
    } else if (activeModelId) {
      mText.textContent = 'Active Model: ' + activeModelLabel + (activeCtx > 0 ? (' · n_ctx ' + activeCtx) : '');
    } else {
      mText.textContent = 'No model loaded in memory.';
    }
    srvInfo.appendChild(mText);

    if (serverStatus === 'running' || serverStatus === 'starting') {
      var stopBtn = document.createElement('button');
      stopBtn.type = 'button';
      stopBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      stopBtn.setAttribute('data-agy-hf-stop-server', '1');
      stopBtn.disabled = localHfState.serverStopping;
      stopBtn.textContent = localHfState.serverStopping ? 'Stopping...' : 'Stop Server';
      stopBtn.addEventListener('click', function () {
        if (localHfState.serverStopping) return;
        var stopRes = callLocalBridge('stopLocalLlmServer');
        var stopParsed = parseJsonSafe(stopRes.value);
        if (!stopRes.available) {
          setLocalStatus('err', 'Native Android bridge unavailable.');
          rerenderLocalHf();
        } else if (stopRes.error) {
          setLocalStatus('err', 'Stop server failed: ' + stopRes.error);
          rerenderLocalHf();
        } else if (stopRes.value === false || (stopParsed && stopParsed.ok === false)) {
          setLocalStatus('err', String((stopParsed && stopParsed.error) || 'Failed to stop local server.'));
          rerenderLocalHf();
        } else if (stopParsed && stopParsed.stopping === true) {
          localHfState.serverStopping = true;
          localHfState.serverStarting = false;
          localHfState.startingModelId = '';
          clearServerStartTimer();
          setLocalStatus('ok', 'Stopping local server...');
          rerenderLocalHf();
        } else {
          localHfState.serverStopping = false;
          localHfState.serverStarting = false;
          localHfState.restartRequired = false;
          localHfState.startingModelId = '';
          clearServerStartTimer();
          applyServerStatusSnapshot({ state: 'stopped', running: false, loadedModelId: '' }, '');
          setLocalStatus('ok', 'Stopping local server...');
          notifyLocalModelCatalogChanged();
          fetchLocalLlmState(false);
        }
      });
      srvInfo.appendChild(stopBtn);
    }
    card.appendChild(srvInfo);

    // Quick Compute Accelerator selector (CPU / Vulkan / OpenCL / NPU)
    var accelBlock = document.createElement('div');
    accelBlock.className = 'agy-hf-accel-block';
    accelBlock.setAttribute('data-agy-hf-accel-selector', '1');

    var accelHead = document.createElement('div');
    accelHead.className = 'agy-hf-accel-head';
    var accelLabel = document.createElement('span');
    accelLabel.className = 'agy-ai-hint';
    accelLabel.textContent = 'Compute Accelerator';
    accelHead.appendChild(accelLabel);

    if (srv.running) {
      if (srv.npuActive) {
        accelHead.appendChild(createHfBadge('Active: NPU' + (srv.activeDevice ? (' · ' + srv.activeDevice) : ''), 'fit'));
      } else if (srv.requestedBackend && srv.loadedBackend && srv.requestedBackend !== srv.loadedBackend) {
        accelHead.appendChild(createHfBadge(
          srv.requestedBackend.toUpperCase() + ' -> ' + srv.loadedBackend.toUpperCase() + ' Fallback',
          'tight'
        ));
      } else if (srv.loadedBackend) {
        accelHead.appendChild(createHfBadge('Active: ' + srv.loadedBackend.toUpperCase(), 'accent'));
      }
    }
    accelBlock.appendChild(accelHead);

    var accelGrid = document.createElement('div');
    accelGrid.className = 'agy-hf-accel-grid';
    var npuShortSub = npuInfo.hardwareDetected ? npuInfo.name : 'Fallback';
    var accelChoices = [
      { value: 'cpu', name: 'CPU', sub: 'ARM64' },
      { value: 'vulkan', name: 'Vulkan', sub: rt.availableBackends.indexOf('vulkan') !== -1 ? 'GPU Ready' : 'GPU' },
      { value: 'opencl', name: 'OpenCL', sub: rt.availableBackends.indexOf('opencl') !== -1 ? 'GPU Ready' : 'GPU' },
      { value: 'npu', name: 'NPU', sub: npuShortSub }
    ];
    accelChoices.forEach(function (opt) {
      var isSel = activePrefBackend === opt.value;
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'agy-hf-accel-btn' + (isSel ? ' active' : '');
      btn.setAttribute('data-agy-hf-accel', opt.value);
      btn.setAttribute('aria-pressed', isSel ? 'true' : 'false');
      btn.disabled = localHfState.acceleratorSaving || isStarting;
      if (opt.value === 'npu') {
        btn.title = getNpuOptionSubtitle(npuInfo);
      }

      var nEl = document.createElement('span');
      nEl.className = 'agy-hf-accel-name';
      nEl.textContent = opt.name;
      btn.appendChild(nEl);

      var sEl = document.createElement('span');
      sEl.className = 'agy-hf-accel-sub';
      sEl.textContent = opt.sub;
      btn.appendChild(sEl);

      btn.addEventListener('click', function () {
        selectLocalAccelerator(opt.value);
      });
      accelGrid.appendChild(btn);
    });
    accelBlock.appendChild(accelGrid);

    var npuBanner = buildNpuBannerDescriptor(activePrefBackend, srv, npuInfo);
    if (npuBanner) {
      var bannerEl = document.createElement('div');
      bannerEl.className = 'agy-hf-npu-banner ' + npuBanner.cls;
      bannerEl.setAttribute('data-agy-hf-npu-status', '1');
      bannerEl.textContent = npuBanner.text;
      accelBlock.appendChild(bannerEl);
    }
    card.appendChild(accelBlock);

    var recentLog = (data && data.recentLog)
      ? String(data.recentLog)
      : (data && data.server && data.server.recentLog ? String(data.server.recentLog) : '');
    var needsRepair = Boolean(rt.needsRepair)
      || (serverStatus === 'error'
        && /CANNOT LINK EXECUTABLE|dlopen failed:/i.test(String(srv.lastError || '') + '\n' + String(recentLog || '')));

    if (needsRepair || localHfState.runtimeInstalling || localHfState.runtimeStatusMsg) {
      if (needsRepair) {
        var repairHint = document.createElement('div');
        repairHint.className = 'agy-ai-hint';
        repairHint.textContent = 'Missing shared library detected for llama-server. Repair / update runtime dependencies (openssl, libcurl, llama-cpp) below.';
        card.appendChild(repairHint);
      }

      var repairRow = document.createElement('div');
      repairRow.className = 'agy-ai-row';

      var repairBackendBtn = createBackendPickerButton(
        rt.availableBackends,
        'Repair Backend',
        'Choose the compute backend to install or repair',
        npuInfo
      );
      repairRow.appendChild(repairBackendBtn);

      var repairBtn = document.createElement('button');
      repairBtn.type = 'button';
      repairBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      repairBtn.setAttribute('data-agy-hf-repair-runtime', '1');
      repairBtn.disabled = localHfState.runtimeInstalling;
      repairBtn.textContent = localHfState.runtimeInstalling ? 'Repairing...' : 'Repair / Update Runtime';
      repairBtn.addEventListener('click', function () {
        triggerRuntimeInstall(localHfState.selectedBackend || 'cpu', true);
      });
      repairRow.appendChild(repairBtn);
      card.appendChild(repairRow);

      if (localHfState.runtimeStatusMsg) {
        var repMsg = document.createElement('div');
        repMsg.className = 'agy-ai-status ' + (localHfState.runtimeStatusErr ? 'err' : 'ok');
        repMsg.setAttribute('data-agy-hf-install-status', '1');
        repMsg.textContent = localHfState.runtimeStatusMsg;
        card.appendChild(repMsg);
      }
      if (localHfState.runtimeLog) {
        var repLogPre = document.createElement('pre');
        repLogPre.className = 'agy-hf-log';
        repLogPre.setAttribute('data-agy-hf-install-log', '1');
        repLogPre.textContent = localHfState.runtimeLog;
        card.appendChild(repLogPre);
      }
    }

    if (recentLog.trim()) {
      var logToggle = document.createElement('button');
      logToggle.type = 'button';
      logToggle.className = 'agy-ai-btn agy-ai-btn-sm agy-hf-collapse-btn';
      logToggle.textContent = localHfState.serverLogOpen ? 'Hide Server Log' : 'Show Server Log';
      logToggle.addEventListener('click', function () {
        localHfState.serverLogOpen = !localHfState.serverLogOpen;
        rerenderLocalHf();
      });
      card.appendChild(logToggle);

      if (localHfState.serverLogOpen) {
        var logPre = document.createElement('pre');
        logPre.className = 'agy-hf-log';
        logPre.textContent = recentLog;
        card.appendChild(logPre);
      }
    }
  }

  body.appendChild(card);
}

function renderDownloadedSection(body, data) {
  var card = document.createElement('div');
  card.className = 'agy-ai-section agy-hf-card';

  var head = document.createElement('div');
  head.className = 'agy-hf-card-head';
  var title = document.createElement('div');
  title.className = 'agy-ai-label';
  title.textContent = 'Downloaded Models & Active Downloads';
  head.appendChild(title);
  card.appendChild(head);

  var dev = getDeviceInfo(data);
  var dlKeys = Object.keys(localHfState.activeDownloads);
  if (dlKeys.length > 0) {
    dlKeys.forEach(function (modelId) {
      var dl = localHfState.activeDownloads[modelId];
      if (!dl) return;
      var dlCard = document.createElement('div');
      dlCard.className = 'agy-hf-item-card';
      dlCard.setAttribute('data-agy-hf-dl-card', modelId);

      var dlHead = document.createElement('div');
      dlHead.className = 'agy-hf-item-head';
      var dlName = document.createElement('div');
      dlName.className = 'agy-hf-item-title';
      dlName.textContent = String(dl.displayName || dl.filename || modelId);
      dlHead.appendChild(dlName);

      var cancelBtn = document.createElement('button');
      cancelBtn.type = 'button';
      cancelBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      cancelBtn.setAttribute('data-agy-hf-cancel-dl', modelId);
      cancelBtn.textContent = 'Cancel';
      cancelBtn.addEventListener('click', function () {
        var cRes = callLocalBridge('cancelLocalLlmDownload', modelId);
        if (cRes.available && !cRes.error && cRes.value === false && dl._derivedModelId && dl._derivedModelId !== modelId) {
          cRes = callLocalBridge('cancelLocalLlmDownload', dl._derivedModelId);
        }
        if (!cRes.available) {
          setLocalStatus('err', 'Native Android bridge unavailable.');
        } else if (cRes.error) {
          setLocalStatus('err', 'Cancel download failed: ' + cRes.error);
        } else {
          delete localHfState.activeDownloads[modelId];
          setLocalStatus('ok', 'Cancelling download...');
        }
        rerenderLocalHf();
      });
      dlHead.appendChild(cancelBtn);
      dlCard.appendChild(dlHead);

      var pct = computeDownloadPercent(dl);
      var track = document.createElement('div');
      track.className = 'agy-hf-progress-track';
      var fill = document.createElement('div');
      fill.className = 'agy-hf-progress-fill';
      fill.style.width = pct + '%';
      track.appendChild(fill);
      dlCard.appendChild(track);

      var meta = document.createElement('div');
      meta.className = 'agy-ai-hint agy-hf-dl-meta';
      meta.textContent = formatDownloadMeta(dl, pct);
      dlCard.appendChild(meta);

      card.appendChild(dlCard);
    });
  }

  var downloaded = getDownloadedModels(data);
  var srv = getServerInfo(data);
  var activeModelId = srv.activeModelId;
  var isStarting = localHfState.serverStarting || srv.state === 'starting';
  var effectiveStartingId = String(localHfState.startingModelId || (isStarting ? activeModelId : ''));
  var serverRunning = srv.running && !isStarting;

  if (downloaded.length === 0 && dlKeys.length === 0) {
    var empty = document.createElement('div');
    empty.className = 'agy-ai-hint';
    empty.textContent = 'No models downloaded yet. Pick a curated model or search Hugging Face below.';
    card.appendChild(empty);
  } else {
    downloaded.forEach(function (m) {
      if (!m) return;
      var id = String(m.id || m.modelId || '');
      if (!id) return;
      var item = document.createElement('div');
      item.className = 'agy-hf-item-card';
      item.setAttribute('data-agy-hf-local-model', id);

      var top = document.createElement('div');
      top.className = 'agy-hf-item-head';
      var nameEl = document.createElement('div');
      nameEl.className = 'agy-hf-item-title';
      nameEl.textContent = String(m.displayName || m.name || m.filename || id);
      top.appendChild(nameEl);

      var isLoaded = serverRunning && activeModelId === id;
      var isStartingThis = isStarting && effectiveStartingId === id;
      var actions = document.createElement('div');
      actions.className = 'agy-hf-item-actions';

      function triggerStartModel(opts) {
        if (localHfState.serverStarting) return;
        var android = getAndroidBridge();
        var useOpts = opts && (opts.runtimeMode || opts.ctxOverride > 0)
          && android && typeof android.startLocalLlmServerWithOptions === 'function';
        var r = useOpts
          ? callLocalBridge('startLocalLlmServerWithOptions', id, String(opts.runtimeMode || ''), Number(opts.ctxOverride || 0))
          : callLocalBridge('startLocalLlmServer', id);
        if (!r.available) {
          setLocalStatus('err', 'Native Android bridge unavailable.');
          rerenderLocalHf();
          return;
        }
        if (r.error) {
          setLocalStatus('err', 'Failed to load model: ' + r.error);
          rerenderLocalHf();
          return;
        }
        var parsed = parseJsonSafe(r.value);
        if (parsed && typeof parsed === 'object') {
          if (parsed.ok === false) {
            localHfState.serverStarting = false;
            localHfState.startingModelId = '';
            clearServerStartTimer();
            setLocalStatus('err', String(parsed.error || 'Failed to start local model server.'));
            rerenderLocalHf();
            return;
          }
          if (parsed.starting === true) {
            var targetId = String(parsed.modelId || id);
            localHfState.serverStarting = true;
            localHfState.serverStopping = false;
            localHfState.restartRequired = false;
            localHfState.startingModelId = targetId;
            applyServerStatusSnapshot({
              state: 'starting',
              running: false,
              loadedModelId: targetId
            }, targetId);
            setLocalStatus('ok', (opts && opts.isReload ? 'Reloading ' : 'Starting ') + (m.displayName || targetId) + '...');
            scheduleServerStartWatchdog(targetId);
            rerenderLocalHf();
            return;
          }
          if (parsed.alreadyRunning === true) {
            localHfState.serverStarting = false;
            localHfState.restartRequired = false;
            localHfState.startingModelId = '';
            clearServerStartTimer();
            if (parsed.status && typeof parsed.status === 'object') {
              applyServerStatusSnapshot(parsed.status, id);
            }
            setLocalStatus('ok', (m.displayName || id) + ' is already running.');
            notifyLocalModelCatalogChanged();
            fetchLocalLlmState(false);
            return;
          }
          // Backwards-compatible synchronous { ok: true, status: {...} } response
          localHfState.serverStarting = false;
          localHfState.restartRequired = false;
          localHfState.startingModelId = '';
          clearServerStartTimer();
          if (parsed.status && typeof parsed.status === 'object') {
            applyServerStatusSnapshot(parsed.status, id);
          } else {
            applyServerStatusSnapshot({ state: 'running', running: true, loadedModelId: id }, id);
          }
          setLocalStatus('ok', 'Local model server is running.');
          notifyLocalModelCatalogChanged();
          fetchLocalLlmState(false);
          return;
        }
        // Backwards-compatible non-JSON/void bridge mock
        setLocalStatus('ok', 'Loading ' + (m.displayName || id) + '...');
        fetchLocalLlmState(false);
      }

      var startBtn = document.createElement('button');
      startBtn.type = 'button';
      startBtn.className = 'agy-ai-btn agy-ai-btn-sm' + ((isLoaded || isStarting) ? '' : ' agy-ai-btn-primary');
      startBtn.setAttribute('data-agy-hf-start-model', id);
      startBtn.disabled = isLoaded || isStarting;
      startBtn.textContent = isStartingThis ? 'Starting...' : (isLoaded ? 'Loaded' : 'Load');
      startBtn.addEventListener('click', function () {
        triggerStartModel(null);
      });
      actions.appendChild(startBtn);

      if (isLoaded && !isStarting) {
        var reloadBtn = document.createElement('button');
        reloadBtn.type = 'button';
        reloadBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (localHfState.restartRequired ? ' agy-ai-btn-primary' : '');
        reloadBtn.setAttribute('data-agy-hf-reload-model', id);
        reloadBtn.disabled = localHfState.serverStopping;
        reloadBtn.textContent = 'Reload';
        reloadBtn.title = 'Restart llama-server with current Local Engine Settings';
        reloadBtn.addEventListener('click', function () {
          var curSet = getSettingsFromState(localHfState.data);
          triggerStartModel({
            isReload: true,
            runtimeMode: curSet.backend,
            ctxOverride: curSet.contextSize
          });
        });
        actions.appendChild(reloadBtn);
      }

      var delBtn = document.createElement('button');
      delBtn.type = 'button';
      delBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      delBtn.setAttribute('data-agy-hf-delete-model', id);
      delBtn.disabled = Boolean(localHfState.deletingModels[id]);
      delBtn.textContent = localHfState.deletingModels[id] ? 'Deleting...' : 'Delete';
      delBtn.addEventListener('click', function () {
        if (localHfState.deletingModels[id]) return;
        localHfState.deletingModels[id] = true;
        var r = callLocalBridge('deleteLocalLlmModel', id);
        var delParsed = parseJsonSafe(r.value);
        if (!r.available) {
          delete localHfState.deletingModels[id];
          setLocalStatus('err', 'Native Android bridge unavailable.');
          rerenderLocalHf();
        } else if (r.error) {
          delete localHfState.deletingModels[id];
          setLocalStatus('err', 'Failed to delete model: ' + r.error);
          rerenderLocalHf();
        } else if (r.value === false || (delParsed && delParsed.ok === false)) {
          delete localHfState.deletingModels[id];
          setLocalStatus('err', String((delParsed && delParsed.error) || ('Failed to delete ' + (m.displayName || id) + '.')));
          rerenderLocalHf();
        } else if (delParsed && delParsed.deleting === true) {
          setLocalStatus('ok', 'Deleting ' + (m.displayName || id) + '...');
          rerenderLocalHf();
        } else {
          delete localHfState.deletingModels[id];
          if (localHfState.startingModelId === id) {
            localHfState.serverStarting = false;
            localHfState.startingModelId = '';
            clearServerStartTimer();
          }
          setLocalStatus('ok', 'Deleted ' + (m.displayName || id) + '.');
          notifyLocalModelCatalogChanged();
          fetchLocalLlmState(false);
        }
      });
      actions.appendChild(delBtn);

      top.appendChild(actions);
      item.appendChild(top);

      var pills = document.createElement('div');
      pills.className = 'agy-hf-pills';
      var quant = m.quant || m.quantization || '';
      if (quant) pills.appendChild(createHfBadge(String(quant), 'accent'));
      var szMb = m.sizeMb !== undefined ? Number(m.sizeMb) : (Number(m.sizeBytes || 0) / (1024 * 1024));
      if (szMb > 0) pills.appendChild(createHfBadge(formatMb(szMb, false), 'muted'));
      var compat = normalizeCompatibility(m.compatibility, szMb, dev.totalRamMb, dev.availRamMb);
      pills.appendChild(createHfBadge(compat.label, compat.cls));
      item.appendChild(pills);

      card.appendChild(item);
    });
  }

  var note = document.createElement('div');
  note.className = 'agy-ai-hint';
  note.textContent = 'Downloaded models auto-sync to the chat Model Picker under Local.';
  card.appendChild(note);

  body.appendChild(card);
}

function isModelDownloaded(data, repoId, filename) {
  var downloaded = getDownloadedModels(data);
  return downloaded.some(function (m) {
    if (!m) return false;
    if (filename && m.repoId === repoId && m.filename === filename) return true;
    if (!filename && m.repoId === repoId) return true;
    return false;
  });
}

function triggerDownload(spec) {
  if (!spec || typeof spec !== 'object') return;
  if (isModelDownloading(spec.repoId, spec.filename)) {
    setLocalStatus('ok', 'Download already in progress: ' + (spec.displayName || spec.filename || spec.repoId));
    rerenderLocalHf();
    return;
  }
  var res = callLocalBridge('downloadLocalLlmModel', JSON.stringify(spec));
  if (!res.available) {
    setLocalStatus('err', 'Native Android bridge unavailable.');
  } else if (res.error) {
    setLocalStatus('err', 'Download failed: ' + res.error);
  } else {
    setLocalStatus('ok', 'Started download: ' + (spec.displayName || spec.filename || spec.repoId));
    var id = String(spec.modelId || (spec.repoId + '/' + spec.filename));
    var derivedId = deriveLocalModelId(spec.repoId, spec.filename);
    if (!localHfState.activeDownloads[id] && (!derivedId || !localHfState.activeDownloads[derivedId])) {
      localHfState.activeDownloads[id] = {
        modelId: id,
        repoId: spec.repoId || '',
        displayName: spec.displayName || spec.filename || spec.repoId,
        filename: spec.filename || '',
        downloadedBytes: 0,
        totalBytes: Number(spec.sizeBytes || 0) || (Number(spec.sizeMb || 0) * 1024 * 1024),
        percent: 0,
        _optimistic: true,
        _derivedModelId: derivedId
      };
    }
  }
  rerenderLocalHf();
}

function renderGallerySection(body, data) {
  var card = document.createElement('div');
  card.className = 'agy-ai-section agy-hf-card';

  var title = document.createElement('div');
  title.className = 'agy-ai-label';
  title.textContent = 'Hugging Face Model Gallery';
  card.appendChild(title);

  var searchRow = document.createElement('div');
  searchRow.className = 'agy-ai-row';
  searchRow.style.flexWrap = 'nowrap';
  var searchInput = document.createElement('input');
  searchInput.type = 'text';
  searchInput.className = 'agy-ai-input';
  searchInput.setAttribute('data-agy-hf-search', '1');
  searchInput.placeholder = 'Search Hugging Face GGUF...';
  searchInput.value = localHfState.searchQuery;
  searchInput.addEventListener('input', function (ev) {
    localHfState.searchQuery = String(ev.target.value || '');
    if (!localHfState.searchQuery.trim() && localHfState.searchResults !== null) {
      localHfState.searchResults = null;
      localHfState.searchError = '';
      localHfState.expandedRepoId = '';
      rerenderLocalHf();
    }
  });

  function runSearch() {
    var q = localHfState.searchQuery.trim();
    if (!q) {
      localHfState.searchResults = null;
      localHfState.searchError = '';
      localHfState.expandedRepoId = '';
      rerenderLocalHf();
      return;
    }
    var reqId = nextLocalReqId('search');
    localHfState.searchRequestId = reqId;
    localHfState.searchLoading = true;
    localHfState.searchError = '';
    var call = callLocalBridge('searchHuggingFaceModels', reqId, q);
    if (!call.available) {
      localHfState.searchLoading = false;
      localHfState.searchError = 'Native Android bridge unavailable.';
    } else if (call.error) {
      localHfState.searchLoading = false;
      localHfState.searchError = 'Search error: ' + call.error;
    }
    rerenderLocalHf();
  }

  searchInput.addEventListener('keydown', function (ev) {
    if (ev.key === 'Enter') {
      ev.preventDefault();
      runSearch();
    }
  });
  searchRow.appendChild(searchInput);

  var searchBtn = document.createElement('button');
  searchBtn.type = 'button';
  searchBtn.className = 'agy-ai-btn agy-ai-btn-primary';
  searchBtn.setAttribute('data-agy-hf-search-btn', '1');
  searchBtn.disabled = localHfState.searchLoading;
  searchBtn.textContent = localHfState.searchLoading ? 'Searching...' : 'Search';
  searchBtn.addEventListener('click', runSearch);
  searchRow.appendChild(searchBtn);
  card.appendChild(searchRow);

  if (localHfState.searchError) {
    var sErr = document.createElement('div');
    sErr.className = 'agy-ai-status err';
    sErr.textContent = localHfState.searchError;
    card.appendChild(sErr);
  }

  var dev = getDeviceInfo(data);
  var list = document.createElement('div');
  list.className = 'agy-hf-list';

  if (localHfState.searchResults !== null) {
    if (localHfState.searchResults.length === 0 && !localHfState.searchLoading) {
      var noRes = document.createElement('div');
      noRes.className = 'agy-ai-hint';
      noRes.textContent = 'No matching GGUF repositories found.';
      list.appendChild(noRes);
    } else {
      localHfState.searchResults.forEach(function (repo) {
        if (!repo) return;
        var repoId = String(repo.repoId || repo.id || '');
        if (!repoId) return;
        var repoCard = document.createElement('div');
        repoCard.className = 'agy-hf-item-card';
        repoCard.setAttribute('data-agy-hf-repo', repoId);

        var rHead = document.createElement('div');
        rHead.className = 'agy-hf-item-head';
        var rName = document.createElement('div');
        rName.className = 'agy-hf-item-title';
        rName.textContent = repoId;
        rHead.appendChild(rName);

        var isExpanded = localHfState.expandedRepoId === repoId;
        var inspectBtn = document.createElement('button');
        inspectBtn.type = 'button';
        inspectBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        inspectBtn.setAttribute('data-agy-hf-inspect-repo', repoId);
        inspectBtn.textContent = isExpanded ? 'Hide Files' : 'Choose Quantization';
        inspectBtn.addEventListener('click', function () {
          if (localHfState.expandedRepoId === repoId) {
            localHfState.expandedRepoId = '';
            rerenderLocalHf();
            return;
          }
          localHfState.expandedRepoId = repoId;
          localHfState.repoFilesLoading[repoId] = true;
          localHfState.repoFilesError[repoId] = '';
          var fReqId = nextLocalReqId('files');
          localHfState.repoFilesReqIds[repoId] = fReqId;
          var call = callLocalBridge('listHuggingFaceRepoFiles', fReqId, repoId);
          if (!call.available) {
            localHfState.repoFilesLoading[repoId] = false;
            localHfState.repoFilesError[repoId] = 'Native Android bridge unavailable.';
          } else if (call.error) {
            localHfState.repoFilesLoading[repoId] = false;
            localHfState.repoFilesError[repoId] = 'Error: ' + call.error;
          }
          rerenderLocalHf();
        });
        rHead.appendChild(inspectBtn);
        repoCard.appendChild(rHead);

        var rPills = document.createElement('div');
        rPills.className = 'agy-hf-pills';
        rPills.appendChild(createHfBadge(formatCount(repo.downloads) + ' downloads', 'muted'));
        rPills.appendChild(createHfBadge(formatCount(repo.likes) + ' likes', 'muted'));
        if (repo.gated) {
          rPills.appendChild(createHfBadge('Gated', 'tight'));
        }
        repoCard.appendChild(rPills);

        if (isExpanded) {
          var filesWrap = document.createElement('div');
          filesWrap.className = 'agy-hf-files-wrap';
          if (localHfState.repoFilesLoading[repoId]) {
            var loadingEl = document.createElement('div');
            loadingEl.className = 'agy-ai-hint';
            loadingEl.textContent = 'Loading GGUF files...';
            filesWrap.appendChild(loadingEl);
          } else if (localHfState.repoFilesError[repoId]) {
            var fErrEl = document.createElement('div');
            fErrEl.className = 'agy-ai-status err';
            fErrEl.textContent = localHfState.repoFilesError[repoId];
            filesWrap.appendChild(fErrEl);
          } else {
            var files = localHfState.repoFilesById[repoId] || [];
            if (files.length === 0) {
              var emptyFiles = document.createElement('div');
              emptyFiles.className = 'agy-ai-hint';
              emptyFiles.textContent = 'No .gguf files found in this repository.';
              filesWrap.appendChild(emptyFiles);
            } else {
              files.forEach(function (f) {
                if (!f) return;
                var fname = String(f.filename || f.name || '');
                if (!fname) return;
                var fRow = document.createElement('div');
                fRow.className = 'agy-hf-file-row';

                var fInfo = document.createElement('div');
                fInfo.className = 'agy-hf-file-info';
                var fNameEl = document.createElement('div');
                fNameEl.className = 'agy-hf-file-name';
                fNameEl.textContent = fname;
                fInfo.appendChild(fNameEl);

                var fPills = document.createElement('div');
                fPills.className = 'agy-hf-pills';
                var fQuant = f.quant || f.quantization || '';
                if (fQuant) fPills.appendChild(createHfBadge(String(fQuant), 'accent'));
                var fMb = f.sizeMb !== undefined ? Number(f.sizeMb) : (Number(f.sizeBytes || 0) / (1024 * 1024));
                if (fMb > 0) fPills.appendChild(createHfBadge(formatMb(fMb, false), 'muted'));
                var fCompat = normalizeCompatibility(f.compatibility, fMb, dev.totalRamMb, dev.availRamMb);
                fPills.appendChild(createHfBadge(fCompat.label, fCompat.cls));
                fInfo.appendChild(fPills);
                fRow.appendChild(fInfo);

                var dlDone = isModelDownloaded(data, repoId, fname);
                var dlActive = !dlDone && isModelDownloading(repoId, fname);
                var fBtn = document.createElement('button');
                fBtn.type = 'button';
                fBtn.className = 'agy-ai-btn agy-ai-btn-sm' + ((dlDone || dlActive) ? '' : ' agy-ai-btn-primary');
                fBtn.setAttribute('data-agy-hf-download-file', repoId + '/' + fname);
                fBtn.disabled = dlDone || dlActive;
                fBtn.textContent = dlDone ? 'Downloaded' : (dlActive ? 'Downloading...' : 'Download');
                fBtn.addEventListener('click', function () {
                  triggerDownload({
                    repoId: repoId,
                    filename: fname,
                    displayName: repoId.split('/').pop() + (fQuant ? (' ' + fQuant) : ''),
                    sizeBytes: Number(f.sizeBytes || 0),
                    sizeMb: fMb,
                    quantization: fQuant,
                    thinking: Boolean(f.thinking),
                    vision: Boolean(f.vision)
                  });
                });
                fRow.appendChild(fBtn);
                filesWrap.appendChild(fRow);
              });
            }
          }
          repoCard.appendChild(filesWrap);
        }

        list.appendChild(repoCard);
      });
    }
  } else {
    var curated = getCuratedModels(data);
    if (curated.length === 0) {
      var noCur = document.createElement('div');
      noCur.className = 'agy-ai-hint';
      noCur.textContent = 'No curated models available.';
      list.appendChild(noCur);
    } else {
      curated.forEach(function (c) {
        if (!c) return;
        var repoId = String(c.repoId || '');
        var filename = String(c.filename || '');
        var cCard = document.createElement('div');
        cCard.className = 'agy-hf-item-card';
        cCard.setAttribute('data-agy-hf-curated', repoId);

        var cHead = document.createElement('div');
        cHead.className = 'agy-hf-item-head';
        var cTitle = document.createElement('div');
        cTitle.className = 'agy-hf-item-title';
        cTitle.textContent = String(c.displayName || c.name || repoId);
        cHead.appendChild(cTitle);

        var downloaded = Boolean(c.downloaded) || isModelDownloaded(data, repoId, filename);
        var downloading = !downloaded && isModelDownloading(repoId, filename);
        var cBtn = document.createElement('button');
        cBtn.type = 'button';
        cBtn.className = 'agy-ai-btn agy-ai-btn-sm' + ((downloaded || downloading) ? '' : ' agy-ai-btn-primary');
        cBtn.setAttribute('data-agy-hf-download-curated', repoId);
        cBtn.disabled = downloaded || downloading;
        cBtn.textContent = downloaded ? 'Downloaded' : (downloading ? 'Downloading...' : 'Download');
        cBtn.addEventListener('click', function () {
          triggerDownload({
            repoId: repoId,
            filename: filename,
            displayName: c.displayName || c.name || repoId,
            sizeBytes: Number(c.sizeBytes || 0),
            sizeMb: Number(c.sizeMb || 0),
            quantization: c.quant || c.quantization || 'Q4_K_M',
            thinking: Boolean(c.thinking),
            vision: Boolean(c.vision)
          });
        });
        cHead.appendChild(cBtn);
        cCard.appendChild(cHead);

        var cPills = document.createElement('div');
        cPills.className = 'agy-hf-pills';
        if (c.recommended) cPills.appendChild(createHfBadge('Recommended', 'accent'));
        var cQuant = c.quant || c.quantization || '';
        if (cQuant) cPills.appendChild(createHfBadge(String(cQuant), 'muted'));
        var cMb = c.sizeMb !== undefined ? Number(c.sizeMb) : (Number(c.sizeBytes || 0) / (1024 * 1024));
        if (cMb > 0) cPills.appendChild(createHfBadge(formatMb(cMb, false), 'muted'));
        var cCompat = normalizeCompatibility(c.compatibility, cMb, dev.totalRamMb, dev.availRamMb);
        cPills.appendChild(createHfBadge(cCompat.label, cCompat.cls));
        cCard.appendChild(cPills);

        list.appendChild(cCard);
      });
    }
  }

  card.appendChild(list);
  body.appendChild(card);
}

function renderSettingsSection(body, data) {
  var card = document.createElement('div');
  card.className = 'agy-ai-section agy-hf-card';

  var headBtn = document.createElement('button');
  headBtn.type = 'button';
  headBtn.className = 'agy-hf-settings-toggle';
  headBtn.setAttribute('aria-expanded', localHfState.settingsOpen ? 'true' : 'false');
  var hTitle = document.createElement('span');
  hTitle.className = 'agy-ai-label';
  hTitle.textContent = 'Local Engine Settings';
  headBtn.appendChild(hTitle);
  var hChev = document.createElement('span');
  hChev.className = 'agy-ai-hint';
  hChev.textContent = localHfState.settingsOpen ? 'Hide' : 'Show';
  headBtn.appendChild(hChev);
  headBtn.addEventListener('click', function () {
    localHfState.settingsOpen = !localHfState.settingsOpen;
    rerenderLocalHf();
  });
  card.appendChild(headBtn);

  if (!localHfState.settingsOpen) {
    body.appendChild(card);
    return;
  }

  var base = getSettingsFromState(data);
  if (!localHfState.settingsDraft) {
    localHfState.settingsDraft = {
      contextSize: base.contextSize,
      kvCacheQuant: base.kvCacheQuant,
      backend: base.backend,
      idleTimeoutSec: base.idleTimeoutSec,
      compactLocalPrompt: base.compactLocalPrompt,
      reasoningBudget: base.reasoningBudget,
      maxLocalTools: base.maxLocalTools,
      hfToken: ''
    };
  }
  var draft = localHfState.settingsDraft;
  var dev = getDeviceInfo(data);

  if (dev.totalRamMb > 0) {
    var liveRamNote = document.createElement('div');
    liveRamNote.className = 'agy-ai-hint';
    liveRamNote.setAttribute('data-agy-hf-live-ram', '1');
    liveRamNote.textContent = 'Available RAM: ' + formatGb(dev.availRamMb) + ' / ' + formatGb(dev.totalRamMb);
    card.appendChild(liveRamNote);
  }

  function addSelectField(labelText, attrName, options, currentVal, onChange, subtitleText) {
    var wrap = document.createElement('div');
    wrap.className = 'agy-hf-field';
    var lbl = document.createElement('label');
    lbl.className = 'agy-ai-hint';
    lbl.textContent = labelText;
    wrap.appendChild(lbl);

    var selectedStr = String(currentVal);
    var curOpt = options.find(function (o) { return String(o.value) === selectedStr; }) || options[0] || { value: selectedStr, label: selectedStr };
    var pickerBtn = createPickerButton({
      label: curOpt.label,
      title: labelText,
      fullWidth: true,
      onClick: function () {
        openOptionSheet({
          title: labelText,
          subtitle: subtitleText || '',
          value: selectedStr,
          groups: [{
            items: options.map(function (o) {
              return { value: String(o.value), label: String(o.label), sub: o.sub || '' };
            })
          }],
          onSelect: function (val, item) {
            selectedStr = String(val);
            var valEl = pickerBtn.querySelector('.agy-ai-picker-val');
            if (valEl && item && item.label) {
              valEl.textContent = item.label;
              valEl.title = item.label;
            }
            onChange(selectedStr);
          }
        });
      }
    });
    pickerBtn.setAttribute(attrName, '1');
    pickerBtn.setAttribute('aria-label', labelText);
    pickerBtn.setAttribute('data-picker-title', labelText);
    wrap.appendChild(pickerBtn);
    card.appendChild(wrap);
  }

  var ctxOptions = [
    { value: 4096, label: '4096 tokens' },
    { value: 8192, label: '8192 tokens' },
    { value: 16384, label: '16384 tokens' },
    { value: 32768, label: '32768 tokens' }
  ];
  var draftCtxNum = Number(draft.contextSize || 8192);
  if (isFinite(draftCtxNum) && draftCtxNum > 0
      && !ctxOptions.some(function (o) { return o.value === draftCtxNum; })) {
    ctxOptions.unshift({ value: draftCtxNum, label: draftCtxNum + ' tokens' });
  }
  addSelectField('Context Window', 'data-agy-hf-ctx', ctxOptions, draftCtxNum, function (v) {
    draft.contextSize = Number(v);
    rerenderLocalHf();
  }, 'Maximum token context allocated by local llama-server');

  addSelectField('KV Cache Quant', 'data-agy-hf-kv', [
    { value: 'q8_0', label: 'q8_0 (Balanced)' },
    { value: 'q4_0', label: 'q4_0 (Low RAM)' },
    { value: 'f16', label: 'f16 (Full Precision)' }
  ], draft.kvCacheQuant, function (v) {
    draft.kvCacheQuant = v;
    rerenderLocalHf();
  }, 'Quantization precision for KV cache memory usage');

  var ramEst = estimateLocalRamUsageMb(data, draftCtxNum, draft.kvCacheQuant);
  var exceedsAvail = dev.availRamMb > 0 && ramEst.totalEstMb > dev.availRamMb * 0.9;
  var exceedsTotal = dev.totalRamMb > 0 && ramEst.totalEstMb > dev.totalRamMb * 0.65;
  if (exceedsAvail || exceedsTotal || (draftCtxNum >= 16384 && ramEst.modelMb >= 1800)) {
    var ramWarn = document.createElement('div');
    ramWarn.className = 'agy-hf-ram-warn' + ((dev.availRamMb > 0 && ramEst.totalEstMb > dev.availRamMb * 1.15) ? ' danger' : '');
    ramWarn.setAttribute('data-agy-hf-ram-warning', '1');
    var modelLabel = ramEst.modelName ? (' for ' + ramEst.modelName) : '';
    var availPart = dev.availRamMb > 0 ? (' vs ' + formatGb(dev.availRamMb) + ' available RAM') : '';
    ramWarn.textContent = 'High RAM estimate (~' + formatGb(ramEst.totalEstMb) + modelLabel
      + ', KV ~' + formatMb(ramEst.kvMb, false) + availPart
      + '). Large context windows may trigger Android LMK crash or auto-clamp — prefer 4096–8192 or q4_0 KV cache.';
    card.appendChild(ramWarn);
  }

  var rbOptions = [
    { value: 0, label: 'Off / Fast CPU (0 tokens)' },
    { value: 512, label: 'Short (512 tokens)' },
    { value: 1024, label: 'Balanced (1024 tokens)' },
    { value: -1, label: 'Unlimited (-1)' }
  ];
  var draftRbNum = Number(draft.reasoningBudget !== undefined ? draft.reasoningBudget : 0);
  if (isFinite(draftRbNum) && !rbOptions.some(function (o) { return o.value === draftRbNum; })) {
    rbOptions.push({ value: draftRbNum, label: draftRbNum + ' tokens' });
  }
  addSelectField('Thinking / Reasoning Budget', 'data-agy-hf-reasoning-budget', rbOptions, draftRbNum, function (v) {
    draft.reasoningBudget = Number(v);
  }, 'Token cap for chain-of-thought reasoning on local models');

  var toolsOptions = [
    { value: 8, label: '8 tools (Fastest CPU)' },
    { value: 16, label: '16 tools (Low Context)' },
    { value: 24, label: '24 tools (Balanced)' },
    { value: 32, label: '32 tools (Full Agent)' }
  ];
  var draftToolsNum = Number(draft.maxLocalTools || 24);
  if (isFinite(draftToolsNum) && draftToolsNum > 0
      && !toolsOptions.some(function (o) { return o.value === draftToolsNum; })) {
    toolsOptions.push({ value: draftToolsNum, label: draftToolsNum + ' tools' });
  }
  addSelectField('Max Local Tools', 'data-agy-hf-max-tools', toolsOptions, draftToolsNum, function (v) {
    draft.maxLocalTools = Number(v);
  }, 'Limit tool definitions sent to keep prompt processing fast');

  var rtInfo = getRuntimeInfo(data);
  var npuInfo = rtInfo.npu || getNpuInfo(data);
  var availBackends = rtInfo.availableBackends || ['cpu'];
  addSelectField('Backend', 'data-agy-hf-backend', [
    { value: 'cpu', label: 'CPU', sub: 'Compatible with all ARM64 devices (default)' },
    {
      value: 'vulkan',
      label: 'Vulkan',
      sub: availBackends.indexOf('vulkan') !== -1 ? 'GPU acceleration via Vulkan' : 'GPU acceleration via Vulkan (optional backend)'
    },
    {
      value: 'opencl',
      label: 'OpenCL',
      sub: availBackends.indexOf('opencl') !== -1 ? 'GPU acceleration via OpenCL' : 'GPU acceleration via OpenCL (optional backend)'
    },
    {
      value: 'npu',
      label: formatBackendLabel('npu', npuInfo),
      sub: getNpuOptionSubtitle(npuInfo)
    }
  ], draft.backend, function (v) {
    draft.backend = v;
    localHfState.selectedBackend = String(v || 'cpu');
    rerenderLocalHf();
  }, 'Compute backend used when starting local llama-server');

  if (String(draft.backend || '').toLowerCase() === 'npu') {
    var npuHint = document.createElement('div');
    npuHint.className = 'agy-hf-npu-banner ' + (npuInfo.nativeSupported ? 'ready' : 'fallback');
    npuHint.setAttribute('data-agy-hf-npu-settings-hint', '1');
    npuHint.textContent = npuInfo.statusMessage;
    card.appendChild(npuHint);
  }

  if (rtInfo.installed) {
    var rtPkgWrap = document.createElement('div');
    rtPkgWrap.className = 'agy-hf-field';
    var rtPkgLbl = document.createElement('label');
    rtPkgLbl.className = 'agy-ai-hint';
    rtPkgLbl.textContent = 'Runtime Package & Backends';
    rtPkgWrap.appendChild(rtPkgLbl);

    var rtPkgRow = document.createElement('div');
    rtPkgRow.className = 'agy-ai-row';
    var reinstallBtn = document.createElement('button');
    reinstallBtn.type = 'button';
    reinstallBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    reinstallBtn.setAttribute('data-agy-hf-reinstall-runtime', '1');
    reinstallBtn.disabled = localHfState.runtimeInstalling;
    var targetBackendLabel = String(draft.backend || 'cpu').toLowerCase() === 'npu'
      ? 'NPU'
      : String(draft.backend || 'cpu').toUpperCase();
    reinstallBtn.textContent = localHfState.runtimeInstalling
      ? 'Updating Runtime...'
      : ('Update / Install ' + targetBackendLabel + ' Runtime');
    reinstallBtn.addEventListener('click', function () {
      triggerRuntimeInstall(draft.backend || 'cpu', true);
    });
    rtPkgRow.appendChild(reinstallBtn);
    rtPkgWrap.appendChild(rtPkgRow);
    card.appendChild(rtPkgWrap);
  }

  addSelectField('Auto-Unload Idle', 'data-agy-hf-idle', [
    { value: 120, label: '2 minutes (120s)' },
    { value: 300, label: '5 minutes (300s)' },
    { value: 600, label: '10 minutes (600s)' },
    { value: 0, label: 'Never' }
  ], draft.idleTimeoutSec, function (v) { draft.idleTimeoutSec = Number(v); }, 'Automatically free RAM when the local model stays idle');

  var compactLabel = document.createElement('label');
  compactLabel.className = 'agy-hf-checkbox-row';
  var compactCb = document.createElement('input');
  compactCb.type = 'checkbox';
  compactCb.setAttribute('data-agy-hf-compact', '1');
  compactCb.checked = Boolean(draft.compactLocalPrompt);
  compactCb.addEventListener('change', function (ev) {
    draft.compactLocalPrompt = Boolean(ev.target.checked);
  });
  var compactTxt = document.createElement('span');
  compactTxt.className = 'agy-ai-hint';
  compactTxt.textContent = 'Compact Local Prompt (trims tool descriptions for small context windows)';
  compactLabel.appendChild(compactCb);
  compactLabel.appendChild(compactTxt);
  card.appendChild(compactLabel);

  var tokWrap = document.createElement('div');
  tokWrap.className = 'agy-hf-field';
  var tokLabel = document.createElement('label');
  tokLabel.className = 'agy-ai-hint';
  tokLabel.textContent = 'Hugging Face Token';
  tokWrap.appendChild(tokLabel);

  var tokRow = document.createElement('div');
  tokRow.className = 'agy-ai-row';
  var tokInput = document.createElement('input');
  tokInput.type = 'password';
  tokInput.className = 'agy-ai-input';
  tokInput.setAttribute('data-agy-hf-token', '1');
  tokInput.autocomplete = 'off';
  tokInput.spellcheck = false;
  tokInput.setAttribute('autocapitalize', 'off');
  tokInput.setAttribute('autocorrect', 'off');
  tokInput.placeholder = base.hasHfToken && !localHfState.settingsTokenClear
    ? 'Token saved — leave blank to keep'
    : 'hf_... (optional, for gated models)';
  tokInput.value = draft.hfToken || '';
  tokInput.addEventListener('input', function (ev) {
    draft.hfToken = String(ev.target.value || '');
    if (draft.hfToken) localHfState.settingsTokenClear = false;
  });
  tokRow.appendChild(tokInput);

  if (base.hasHfToken) {
    var clearBtn = document.createElement('button');
    clearBtn.type = 'button';
    clearBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    clearBtn.setAttribute('data-agy-hf-clear-token', '1');
    clearBtn.textContent = localHfState.settingsTokenClear ? 'Token Will Clear' : 'Clear Token';
    clearBtn.addEventListener('click', function () {
      localHfState.settingsTokenClear = !localHfState.settingsTokenClear;
      if (localHfState.settingsTokenClear) {
        draft.hfToken = '';
      }
      rerenderLocalHf();
    });
    tokRow.appendChild(clearBtn);
  }
  tokWrap.appendChild(tokRow);
  card.appendChild(tokWrap);

  var saveRow = document.createElement('div');
  saveRow.className = 'agy-ai-row';
  saveRow.style.justifyContent = 'flex-end';
  var saveBtn = document.createElement('button');
  saveBtn.type = 'button';
  saveBtn.className = 'agy-ai-btn agy-ai-btn-primary';
  saveBtn.setAttribute('data-agy-hf-save-settings', '1');
  saveBtn.disabled = localHfState.settingsSaving;
  saveBtn.textContent = localHfState.settingsSaving ? 'Saving...' : 'Save Local Settings';
  saveBtn.addEventListener('click', function () {
    var srvNow = getServerInfo(localHfState.data);
    var payload = {
      contextSize: Number(draft.contextSize || 8192),
      kvCacheQuant: String(draft.kvCacheQuant || 'q8_0'),
      backend: String(draft.backend || 'cpu'),
      idleTimeoutSec: Number(draft.idleTimeoutSec || 0),
      compactLocalPrompt: Boolean(draft.compactLocalPrompt),
      reasoningBudget: Number(draft.reasoningBudget !== undefined ? draft.reasoningBudget : 0),
      maxLocalTools: Number(draft.maxLocalTools || 24),
      autoRestart: Boolean(srvNow.running && srvNow.activeModelId)
    };
    if (localHfState.settingsTokenClear) {
      payload.clearHfToken = true;
    } else if (draft.hfToken && draft.hfToken.trim()) {
      payload.hfToken = draft.hfToken.trim();
    }
    localHfState.settingsSaving = true;
    var res = callLocalBridge('saveLocalLlmSettings', JSON.stringify(payload));
    localHfState.settingsSaving = false;
    var parsedRes = parseJsonSafe(res.value);
    if (!res.available) {
      setLocalStatus('err', 'Native Android bridge unavailable.');
    } else if (res.error) {
      setLocalStatus('err', 'Failed to save settings: ' + res.error);
    } else if (parsedRes && parsedRes.ok === false) {
      setLocalStatus('err', 'Failed to save settings: ' + String(parsedRes.error || 'Unknown error'));
    } else {
      draft.hfToken = '';
      localHfState.selectedBackend = payload.backend;
      if (localHfState.data && localHfState.data.settings && typeof localHfState.data.settings === 'object') {
        localHfState.data.settings.backend = payload.backend;
      }
      localHfState.settingsTokenClear = false;
      localHfState.settingsDraft = null;
      if (parsedRes && (parsedRes.restarting === true || parsedRes.starting === true)) {
        var rModelId = String(parsedRes.modelId || srvNow.activeModelId || '');
        localHfState.serverStarting = true;
        localHfState.restartRequired = false;
        localHfState.startingModelId = rModelId;
        applyServerStatusSnapshot({ state: 'starting', running: false, loadedModelId: rModelId }, rModelId);
        setLocalStatus('ok', 'Local engine settings saved. Restarting server to apply changes...');
        scheduleServerStartWatchdog(rModelId);
        notifyLocalModelCatalogChanged();
        rerenderLocalHf();
        return;
      }
      if (parsedRes && parsedRes.alreadyRunning === true) {
        localHfState.restartRequired = false;
        if (parsedRes.server && typeof parsedRes.server === 'object') {
          applyServerStatusSnapshot(parsedRes.server, srvNow.activeModelId);
        }
        setLocalStatus('ok', 'Local engine settings saved.');
        notifyLocalModelCatalogChanged();
        fetchLocalLlmState(false);
        return;
      }
      if (parsedRes && parsedRes.restartRequired === true) {
        localHfState.restartRequired = true;
        setLocalStatus('ok', 'Local engine settings saved. Tap Reload on the active model to apply changes.');
        notifyLocalModelCatalogChanged();
        fetchLocalLlmState(false);
        return;
      }
      localHfState.restartRequired = false;
      setLocalStatus('ok', 'Local engine settings saved.');
      notifyLocalModelCatalogChanged();
      fetchLocalLlmState(false);
      return;
    }
    rerenderLocalHf();
  });
  saveRow.appendChild(saveBtn);
  card.appendChild(saveRow);

  body.appendChild(card);
}

function renderLocalHfTab(body, ctx) {
  localHfState.activeCtx = ctx || null;
  localHfState.activeBodyEl = body;
  installLocalHfWindowHooks();

  if (!localHfState.loaded) {
    fetchLocalLlmState(true);
  }

  if (localHfState.bridgeMissing) {
    var notice = document.createElement('div');
    notice.className = 'agy-ai-section';
    var nTitle = document.createElement('div');
    nTitle.className = 'agy-ai-label';
    nTitle.textContent = 'Local Models';
    var nMsg = document.createElement('div');
    nMsg.className = 'agy-ai-hint';
    nMsg.textContent = 'The native Android local LLM bridge is unavailable in this environment. Open Paragrav on Android to install llama.cpp and download GGUF models.';
    notice.appendChild(nTitle);
    notice.appendChild(nMsg);
    body.appendChild(notice);
    return;
  }

  var data = localHfState.data || {};
  renderEngineSection(body, data);
  renderDownloadedSection(body, data);
  renderGallerySection(body, data);
  renderSettingsSection(body, data);

  if (localHfState.localStatusMsg) {
    var st = document.createElement('div');
    st.className = 'agy-ai-status ' + (localHfState.localStatusType === 'err' ? 'err' : 'ok');
    st.textContent = localHfState.localStatusMsg;
    body.appendChild(st);
  }
}

function cleanupLocalHfTab() {
  clearServerStartTimer();
  clearThrottleTimers();
  if (localHfState.settingsDraft && typeof localHfState.settingsDraft === 'object') {
    localHfState.settingsDraft.hfToken = '';
  }
  localHfState.activeCtx = null;
  localHfState.activeBodyEl = null;
  localHfState.loaded = false;
  localHfState.settingsDraft = null;
  localHfState.settingsTokenClear = false;
  localHfState.serverStarting = false;
  localHfState.serverStopping = false;
  localHfState.acceleratorSaving = false;
  localHfState.restartRequired = false;
  localHfState.startingModelId = '';
  localHfState.deletingModels = {};
}

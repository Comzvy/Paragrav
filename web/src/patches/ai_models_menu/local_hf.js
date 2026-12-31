/**
 * patches/ai_models_menu/local_hf.js - Local AI (LiteRT-LM NPU + llama.cpp GGUF) Gallery,
 * Storage Picker & Dual-Engine Control UI.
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
  liteRtInstalling: false,
  liteRtLog: '',
  liteRtStatusMsg: '',
  liteRtStatusErr: false,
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
  galleryFormatFilter: 'all', // all | litert | gguf
  activeSubTab: 'models', // models | gallery | engines
  gallerySort: 'fit', // fit | size
  scrollToSettingsPending: false,
  advancedSettingsOpen: false,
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
  localImporting: false,
  localImportMsg: '',
  storageScanOpen: false,
  storageScanLoading: false,
  storageScanError: '',
  storageScanFiles: null,
  storageScanReqId: '',
  importingPaths: {},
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
  activeBodyEl: null,
  remoteCapable: null,
  remoteLoading: false,
  remotePollTimer: null,
  remotePollInFlight: false,
  togglingModels: {},
  lastSeenDownloadResultAt: 0,
  lastSeenInstallAt: 0,
  installPercent: -1,
  installMeta: '',
  ollamaRefreshing: false,
  strataRefreshing: false,
  strataInstalling: false,
  strataSelectedShape: 'q4_lite'
};

function isRemoteLocalAiMode() {
  return Boolean(
    typeof hasRemoteDesktopLocalAiBridge === 'function' &&
    hasRemoteDesktopLocalAiBridge()
  );
}

function isDesktopTargetMode() {
  return isWindowsDesktopPlatform() || isRemoteLocalAiMode();
}

function getDesktopGpuInfo(data) {
  var rt = (data && data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
  var gpu = (rt.gpu && typeof rt.gpu === 'object') ? rt.gpu : {};
  var dev = (data && data.device && typeof data.device === 'object') ? data.device : {};
  var backends = (rt.backends && typeof rt.backends === 'object') ? rt.backends : {};
  var hasCuda = Boolean(gpu.cuda || dev.cudaReady || backends.cuda);
  var hasVulkan = Boolean(gpu.vulkan || dev.vulkanReady || backends.vulkan);
  var detected = Boolean(gpu.detected || dev.gpuDetected);
  var totalVramMb = Number(gpu.vramTotalMb || dev.vramTotalMb || gpu.vramMb || dev.gpuVramMb || 0);
  var freeVramMb = Number(gpu.vramFreeMb || dev.vramFreeMb || 0);
  var usedVramMb = Number(gpu.vramUsedMb || dev.vramUsedMb || 0);
  if (usedVramMb <= 0 && totalVramMb > 0 && freeVramMb > 0 && freeVramMb <= totalVramMb) {
    usedVramMb = totalVramMb - freeVramMb;
  }
  return {
    detected: detected,
    name: String(gpu.name || dev.gpuName || (detected ? 'Dedicated GPU' : 'Desktop CPU')),
    vendor: String(gpu.vendor || dev.gpuVendor || ''),
    cuda: hasCuda,
    vulkan: hasVulkan,
    driverVersion: String(gpu.cudaDriverVersion || dev.cudaDriverVersion || ''),
    vramTotalMb: totalVramMb,
    vramFreeMb: freeVramMb,
    vramUsedMb: usedVramMb,
    recommendedBackend: String(rt.recommendedBackend || dev.recommendedBackend || (hasCuda ? 'cuda' : (hasVulkan && detected ? 'vulkan' : 'cpu'))),
    llamaBackend: String(rt.llamaBackend || ''),
    llamaVersion: String(rt.llamaVersion || ''),
    installStatus: (rt.installStatus && typeof rt.installStatus === 'object') ? rt.installStatus : null,
    ollamaInstalled: Boolean(rt.ollamaInstalled),
    ollamaRunning: Boolean(rt.ollamaRunning),
    ollamaBaseUrl: String(rt.ollamaBaseUrl || 'http://127.0.0.1:11434'),
    ollamaModels: Array.isArray(rt.ollamaModels) ? rt.ollamaModels : [],
    strataInstalled: Boolean(rt.strataInstalled),
    strataVersion: String(rt.strataVersion || ''),
    strataRunning: Boolean(rt.strataRunning),
    strataAuthRequired: Boolean(rt.strataAuthRequired),
    strataBaseUrl: String(rt.strataBaseUrl || 'http://127.0.0.1:8080'),
    strataModels: Array.isArray(rt.strataModels) ? rt.strataModels : [],
    strataShapes: Array.isArray(rt.strataShapes) ? rt.strataShapes : [],
    strataInstalling: Boolean(rt.strataInstalling),
    strataInstallStatus: (rt.strataInstallStatus && typeof rt.strataInstallStatus === 'object') ? rt.strataInstallStatus : null,
    strataServerState: String(rt.strataServerState || 'stopped'),
    strataLoadedShape: String(rt.strataLoadedShape || ''),
    strataLastError: String(rt.strataLastError || '')
  };
}

function stopRemoteLocalAiPolling() {
  if (localHfState.remotePollTimer !== null) {
    try { clearInterval(localHfState.remotePollTimer); } catch (_) {}
    localHfState.remotePollTimer = null;
  }
  localHfState.remotePollInFlight = false;
}

function shouldPollRemoteLocalAi() {
  if (!isRemoteLocalAiMode() || !isLocalModalOpen()) return false;
  if (localHfState.activeCtx && typeof localHfState.activeCtx.isActiveTab === 'function' && !localHfState.activeCtx.isActiveTab()) {
    return false;
  }
  var dlKeys = Object.keys(localHfState.activeDownloads || {});
  return Boolean(
    localHfState.runtimeInstalling ||
    localHfState.strataInstalling ||
    localHfState.serverStarting ||
    localHfState.serverStopping ||
    dlKeys.length > 0
  );
}

function syncRemoteLocalAiPolling() {
  if (!shouldPollRemoteLocalAi()) {
    stopRemoteLocalAiPolling();
    return;
  }
  if (localHfState.remotePollTimer !== null) return;
  localHfState.remotePollTimer = setInterval(function () {
    if (!shouldPollRemoteLocalAi()) {
      stopRemoteLocalAiPolling();
      return;
    }
    if (localHfState.remotePollInFlight) return;
    localHfState.remotePollInFlight = true;
    invokeRemoteDesktopLocalAi('loadState', {}, 15000).then(function (env) {
      localHfState.remotePollInFlight = false;
      if (env && typeof env === 'object') {
        applyRemoteLocalAiEnvelope(env, false);
      }
    }, function () {
      localHfState.remotePollInFlight = false;
    });
  }, 1200);
}

function notifyRemoteLocalCatalogRefresh() {
  notifyLocalModelCatalogChanged();
  if (localHfState.activeCtx && typeof localHfState.activeCtx.refreshRemoteConfig === 'function') {
    try { localHfState.activeCtx.refreshRemoteConfig(); } catch (_) {}
  } else if (typeof loadRemoteDesktopAiConfigAsync === 'function') {
    try { loadRemoteDesktopAiConfigAsync(); } catch (_) {}
  }
}

function applyRemoteLocalAiEnvelope(env, skipRender) {
  if (!env || typeof env !== 'object') return null;
  if (env.capable === false) {
    localHfState.remoteCapable = false;
    localHfState.remoteLoading = false;
    localHfState.loaded = true;
    stopRemoteLocalAiPolling();
    if (!skipRender) rerenderLocalHf();
    return env;
  }
  var st = (env.state && typeof env.state === 'object') ? env.state : null;
  if (!st) {
    localHfState.remoteLoading = false;
    if (env.loaded === true) localHfState.loaded = true;
    if (env.ok === false && env.error) {
      setLocalStatus('err', String(env.error));
    }
    if (!skipRender) rerenderLocalHf();
    return env;
  }

  localHfState.remoteCapable = true;
  localHfState.bridgeMissing = false;
  localHfState.remoteLoading = false;
  localHfState.loaded = true;
  localHfState.data = st;

  var rt = getRuntimeInfo(st);
  var gpuInfo = getDesktopGpuInfo(st);
  var instSt = gpuInfo.installStatus;
  var wasInstalling = localHfState.runtimeInstalling;
  localHfState.runtimeInstalling = Boolean(rt.installing || (instSt && instSt.installing));
  localHfState.strataInstalling = Boolean(rt.strataInstalling || (gpuInfo.strataInstallStatus && gpuInfo.strataInstallStatus.installing));
  if (instSt) {
    if (instSt.installing) {
      localHfState.runtimeStatusMsg = String(instSt.message || 'Installing llama.cpp on Desktop...');
      localHfState.runtimeStatusErr = false;
      localHfState.installPercent = typeof instSt.percent === 'number' ? instSt.percent : -1;
      if (typeof instSt.downloadedBytes === 'number' && typeof instSt.totalBytes === 'number' && instSt.totalBytes > 0) {
        var spd = formatSpeed(instSt.bytesPerSec);
        localHfState.installMeta = formatMb(instSt.downloadedBytes, true) + ' / ' + formatMb(instSt.totalBytes, true) + (spd ? (' · ' + spd) : '');
      }
    } else if (instSt.updatedAtMs && instSt.updatedAtMs > localHfState.lastSeenInstallAt && (wasInstalling || instSt.phase === 'done' || instSt.phase === 'error')) {
      localHfState.lastSeenInstallAt = instSt.updatedAtMs;
      localHfState.installPercent = -1;
      localHfState.installMeta = '';
      if (instSt.phase === 'error' || instSt.error) {
        localHfState.runtimeStatusErr = true;
        localHfState.runtimeStatusMsg = String(instSt.error || instSt.message || 'Desktop runtime install failed.');
        setLocalStatus('err', localHfState.runtimeStatusMsg);
      } else if (instSt.phase === 'done') {
        localHfState.runtimeStatusErr = false;
        localHfState.runtimeStatusMsg = String(instSt.message || 'Desktop llama.cpp runtime installed and ready.');
        if (wasInstalling) {
          setLocalStatus('ok', localHfState.runtimeStatusMsg);
        }
      }
    }
  }

  var srv = getServerInfo(st);
  if (srv.state === 'starting') {
    localHfState.serverStarting = true;
    localHfState.serverStopping = false;
    if (srv.activeModelId) localHfState.startingModelId = srv.activeModelId;
  } else {
    if (localHfState.serverStarting && srv.running) {
      setLocalStatus('ok', 'Desktop llama.cpp server is running.');
      notifyRemoteLocalCatalogRefresh();
    } else if (localHfState.serverStarting && srv.state === 'error' && srv.lastError) {
      setLocalStatus('err', srv.lastError);
    } else if (localHfState.serverStopping && !srv.running) {
      setLocalStatus('ok', 'Desktop llama.cpp server stopped.');
    }
    localHfState.serverStarting = false;
    localHfState.serverStopping = false;
    localHfState.startingModelId = '';
    clearServerStartTimer();
  }

  var settings = getSettingsFromState(st);
  if (!localHfState.settingsDraft) {
    localHfState.selectedBackend = settings.backend || gpuInfo.recommendedBackend || 'cpu';
    localHfState.settingsDraft = {
      perfPreset: settings.perfPreset,
      contextSize: settings.contextSize,
      kvCacheQuant: settings.kvCacheQuant,
      backend: settings.backend,
      gpuLayers: settings.gpuLayers,
      threads: settings.threads,
      threadsBatch: settings.threadsBatch,
      batchSize: settings.batchSize,
      ubatchSize: settings.ubatchSize,
      flashAttn: settings.flashAttn,
      flashAttnMode: settings.flashAttnMode,
      cacheReuse: settings.cacheReuse,
      mmapMode: settings.mmapMode,
      mlock: settings.mlock,
      liteRtBackend: settings.liteRtBackend,
      idleTimeoutSec: settings.idleTimeoutSec,
      compactLocalPrompt: settings.compactLocalPrompt,
      reasoningBudget: settings.reasoningBudget,
      maxLocalTools: settings.maxLocalTools,
      hfToken: ''
    };
    localHfState.settingsTokenClear = false;
  }

  var nextDlMap = {};
  if (Array.isArray(st.activeDownloads)) {
    st.activeDownloads.forEach(function (dl) {
      if (dl && dl.modelId) {
        nextDlMap[String(dl.modelId)] = dl;
      }
    });
  }
  localHfState.activeDownloads = nextDlMap;

  var lastDl = (st.lastDownloadResult && typeof st.lastDownloadResult === 'object') ? st.lastDownloadResult : null;
  if (lastDl && lastDl.atMs && lastDl.atMs > localHfState.lastSeenDownloadResultAt) {
    var hadPrior = localHfState.lastSeenDownloadResultAt > 0;
    localHfState.lastSeenDownloadResultAt = lastDl.atMs;
    if (hadPrior) {
      if (lastDl.status === 'complete') {
        setLocalStatus('ok', 'Download complete on Desktop: ' + String(lastDl.displayName || lastDl.modelId || 'model'));
        notifyRemoteLocalCatalogRefresh();
      } else if (lastDl.status === 'error') {
        setLocalStatus('err', String(lastDl.error || 'Desktop download failed.'));
      } else if (lastDl.status === 'cancelled') {
        setLocalStatus('ok', 'Desktop download cancelled.');
      }
    }
  }

  syncRemoteLocalAiPolling();
  if (!skipRender) rerenderLocalHf();
  return st;
}

function fetchRemoteDesktopLocalAiState(forceRefresh, skipRender) {
  if (!isRemoteLocalAiMode()) return null;
  if (!localHfState.loaded && typeof getCachedRemoteDesktopLocalAiStateSync === 'function') {
    var cached = getCachedRemoteDesktopLocalAiStateSync();
    if (cached && cached.loaded && (cached.state || cached.capable === false)) {
      applyRemoteLocalAiEnvelope(cached, true);
    }
  }
  localHfState.remoteLoading = true;
  if (!skipRender) rerenderLocalHf();
  var action = forceRefresh ? 'refresh' : 'loadState';
  var params = forceRefresh ? { force: true } : {};
  invokeRemoteDesktopLocalAi(action, params, 20000).then(function (env) {
    applyRemoteLocalAiEnvelope(env, false);
  }, function (err) {
    localHfState.remoteLoading = false;
    localHfState.loaded = true;
    setLocalStatus('err', 'Failed to reach Desktop Local AI: ' + String(err && err.message ? err.message : err));
    rerenderLocalHf();
  });
  return localHfState.data;
}

function applyDesktopQuickSetting(patchObj, okLabel) {
  if (!patchObj) return;
  if (localHfState.acceleratorSaving || localHfState.serverStarting) return;
  var srvNow = getServerInfo(localHfState.data);
  var payload = Object.assign({}, patchObj, {
    autoRestart: Boolean(srvNow.running && srvNow.activeModelId)
  });
  localHfState.acceleratorSaving = true;
  if (!isRemoteLocalAiMode()) {
    var res = callLocalBridge('saveLocalLlmSettings', JSON.stringify(payload));
    localHfState.acceleratorSaving = false;
    var parsedRes = parseJsonSafe(res.value);
    if (!res.available) {
      setLocalStatus('err', 'Native Android bridge unavailable.');
    } else if (res.error) {
      setLocalStatus('err', String(res.error));
    } else if (parsedRes && parsedRes.ok === false) {
      setLocalStatus('err', String(parsedRes.error || 'Failed to update local setting.'));
    } else {
      localHfState.settingsDraft = null;
      if (payload.backend) localHfState.selectedBackend = String(payload.backend);
      var rrLocal = Boolean(parsedRes && parsedRes.restartRequired);
      localHfState.restartRequired = rrLocal;
      setLocalStatus('ok', okLabel + (rrLocal ? ' (tap Reload on the active model to apply)' : '.'));
      fetchLocalLlmState(false);
    }
    rerenderLocalHf();
    return;
  }
  rerenderLocalHf();
  invokeRemoteDesktopLocalAi('updateSettings', payload, 20000).then(function (res) {
    localHfState.acceleratorSaving = false;
    if (!res || res.ok === false) {
      setLocalStatus('err', String((res && res.error) || 'Failed to update Desktop setting.'));
      rerenderLocalHf();
      return;
    }
    localHfState.settingsDraft = null;
    if (payload.backend) localHfState.selectedBackend = String(payload.backend);
    var rr = Boolean(res.data && res.data.restartRequired);
    setLocalStatus('ok', okLabel + (rr ? ' (tap Reload on the active model to apply)' : '.'));
    if (res.byokSynced) notifyRemoteLocalCatalogRefresh();
    applyRemoteLocalAiEnvelope(res, false);
  }, function (err) {
    localHfState.acceleratorSaving = false;
    setLocalStatus('err', String(err && err.message ? err.message : err));
    rerenderLocalHf();
  });
}

function toggleRemoteLocalModelEnabled(modelId, nextEnabled, displayName) {
  if (!isRemoteLocalAiMode() || !modelId || localHfState.togglingModels[modelId]) return;
  localHfState.togglingModels[modelId] = true;
  rerenderLocalHf();
  invokeRemoteDesktopLocalAi('toggleModel', { modelId: modelId, enabled: Boolean(nextEnabled) }, 18000).then(function (res) {
    delete localHfState.togglingModels[modelId];
    if (!res || res.ok === false) {
      setLocalStatus('err', String((res && res.error) || 'Failed to update model state.'));
      rerenderLocalHf();
      return;
    }
    setLocalStatus('ok', (nextEnabled ? 'Enabled ' : 'Disabled ') + (displayName || modelId) + ' in Desktop Model Picker.');
    notifyRemoteLocalCatalogRefresh();
    applyRemoteLocalAiEnvelope(res, false);
  }, function (err) {
    delete localHfState.togglingModels[modelId];
    setLocalStatus('err', String(err && err.message ? err.message : err));
    rerenderLocalHf();
  });
}

function triggerRefreshDesktopOllama() {
  if (!isRemoteLocalAiMode() || localHfState.ollamaRefreshing) return;
  localHfState.ollamaRefreshing = true;
  rerenderLocalHf();
  invokeRemoteDesktopLocalAi('discoverOllama', {}, 22000).then(function (res) {
    localHfState.ollamaRefreshing = false;
    if (!res || res.ok === false) {
      setLocalStatus('err', String((res && res.error) || 'Ollama discovery failed on Desktop.'));
      rerenderLocalHf();
      return;
    }
    var cnt = (res.data && Array.isArray(res.data.ollamaModels)) ? res.data.ollamaModels.length : 0;
    var running = Boolean(res.data && res.data.ollamaRunning);
    setLocalStatus('ok', running ? ('Ollama running on Desktop (' + cnt + ' model' + (cnt === 1 ? '' : 's') + ').') : 'Ollama not currently running on Desktop.');
    applyRemoteLocalAiEnvelope(res, false);
  }, function (err) {
    localHfState.ollamaRefreshing = false;
    setLocalStatus('err', String(err && err.message ? err.message : err));
    rerenderLocalHf();
  });
}

function triggerRefreshDesktopStrata() {
  if (!isRemoteLocalAiMode() || localHfState.strataRefreshing) return;
  localHfState.strataRefreshing = true;
  rerenderLocalHf();
  invokeRemoteDesktopLocalAi('discoverStrata', {}, 22000).then(function (res) {
    localHfState.strataRefreshing = false;
    if (!res || res.ok === false) {
      setLocalStatus('err', String((res && res.error) || 'Strata discovery failed on Desktop.'));
      rerenderLocalHf();
      return;
    }
    var d = res.data || {};
    var cnt = Array.isArray(d.strataModels) ? d.strataModels.length : 0;
    var running = Boolean(d.strataRunning);
    var authReq = Boolean(d.strataAuthRequired);
    var msg = running
      ? (authReq ? 'Strata running on Desktop (API key required).' : ('Strata running on Desktop (' + cnt + ' model' + (cnt === 1 ? '' : 's') + ').'))
      : 'Strata not currently running on Desktop.';
    setLocalStatus('ok', msg);
    applyRemoteLocalAiEnvelope(res, false);
  }, function (err) {
    localHfState.strataRefreshing = false;
    setLocalStatus('err', String(err && err.message ? err.message : err));
    rerenderLocalHf();
  });
}

function triggerInstallDesktopStrata(shape, backend) {
  var chosenShape = String(shape || localHfState.strataSelectedShape || 'q4_lite').trim() || 'q4_lite';
  var chosenBackend = String(backend || '').trim();
  if (localHfState.strataInstalling) return;
  localHfState.strataInstalling = true;
  localHfState.strataSelectedShape = chosenShape;
  rerenderLocalHf();
  if (isRemoteLocalAiMode()) {
    invokeRemoteDesktopLocalAi('installStrataRuntime', { shape: chosenShape, backend: chosenBackend }, 25000).then(function (res) {
      if (!res || res.ok === false) {
        localHfState.strataInstalling = false;
        setLocalStatus('err', String((res && res.error) || 'Strata engine install failed to start.'));
        rerenderLocalHf();
        return;
      }
      setLocalStatus('ok', 'Started headless Strata engine install (' + chosenShape + ').');
      syncRemoteLocalAiPolling();
      rerenderLocalHf();
    }, function (err) {
      localHfState.strataInstalling = false;
      setLocalStatus('err', String(err && err.message ? err.message : err));
      rerenderLocalHf();
    });
    return;
  }
  var arg = chosenBackend ? ('strata:' + chosenShape + ':' + chosenBackend) : ('strata:' + chosenShape);
  callLocalBridge('installLocalLlmRuntime', arg);
  setLocalStatus('ok', 'Started headless Strata engine install (' + chosenShape + ').');
}

function appendDesktopStrataPanel(container, gpuInfoS, isSubpanel) {
  if (!container || !gpuInfoS) return;
  var sWrap = document.createElement('div');
  sWrap.className = isSubpanel ? 'agy-hf-subpanel' : 'agy-ai-section agy-hf-card';
  sWrap.setAttribute('data-testid', 'agy-remote-strata-panel');

  var sHead = document.createElement('div');
  sHead.className = 'agy-hf-card-head';
  var sLbl = document.createElement('span');
  sLbl.className = 'agy-ai-label';
  sLbl.textContent = 'Desktop Strata Engine (Headless)';
  sHead.appendChild(sLbl);

  var statusText = 'Not detected';
  var statusTone = 'muted';
  if (gpuInfoS.strataRunning && gpuInfoS.strataAuthRequired) {
    statusText = 'Running \u00b7 Auth required';
    statusTone = 'warn';
  } else if (gpuInfoS.strataRunning) {
    statusText = 'Running \u00b7 ' + gpuInfoS.strataModels.length + ' model' + (gpuInfoS.strataModels.length === 1 ? '' : 's');
    statusTone = 'fit';
  } else if (gpuInfoS.strataInstalled) {
    statusText = gpuInfoS.strataVersion ? ('Installed ' + gpuInfoS.strataVersion + ' (Stopped)') : 'Installed (Stopped)';
  }
  sHead.appendChild(createHfBadge(statusText, statusTone));

  var sRefBtn = document.createElement('button');
  sRefBtn.type = 'button';
  sRefBtn.className = 'agy-ai-btn agy-ai-btn-sm';
  sRefBtn.setAttribute('data-agy-hf-refresh-strata', '1');
  sRefBtn.disabled = localHfState.strataRefreshing;
  sRefBtn.textContent = localHfState.strataRefreshing ? 'Checking...' : 'Refresh Strata';
  sRefBtn.addEventListener('click', function () {
    if (isRemoteLocalAiMode()) {
      triggerRefreshDesktopStrata();
      return;
    }
    if (localHfState.strataRefreshing) return;
    localHfState.strataRefreshing = true;
    rerenderLocalHf();
    fetchLocalLlmState(true);
    localHfState.strataRefreshing = false;
  });
  sHead.appendChild(sRefBtn);
  sWrap.appendChild(sHead);

  if (gpuInfoS.strataShapes && gpuInfoS.strataShapes.length > 0) {
    var shapeRow = document.createElement('div');
    shapeRow.className = 'agy-hf-pills';
    gpuInfoS.strataShapes.forEach(function (sh) {
      shapeRow.appendChild(createHfBadge('Engine: ' + String(sh), 'accent'));
    });
    sWrap.appendChild(shapeRow);
  }

  var ctrlRow = document.createElement('div');
  ctrlRow.className = 'agy-hf-pills';
  var shapeSel = document.createElement('select');
  shapeSel.className = 'agy-ai-select';
  shapeSel.setAttribute('data-agy-strata-shape-select', '1');
  [
    { id: 'q4_lite', label: 'q4_lite (Qwen4-35B-A3B)' },
    { id: 'nemochonk', label: 'nemochonk (NemoChonk-Nano-95B)' },
    { id: 'hy4', label: 'hy4 (Tencent Hy4.1-Flash)' }
  ].forEach(function (opt) {
    var o = document.createElement('option');
    o.value = opt.id;
    o.textContent = opt.label;
    if (localHfState.strataSelectedShape === opt.id) o.selected = true;
    shapeSel.appendChild(o);
  });
  shapeSel.addEventListener('change', function () {
    localHfState.strataSelectedShape = String(shapeSel.value || 'q4_lite');
  });
  ctrlRow.appendChild(shapeSel);

  var instBtn = document.createElement('button');
  instBtn.type = 'button';
  instBtn.className = 'agy-ai-btn agy-ai-btn-sm';
  instBtn.setAttribute('data-agy-hf-install-strata', '1');
  var isInstalling = Boolean(localHfState.strataInstalling || gpuInfoS.strataInstalling);
  instBtn.disabled = isInstalling;
  instBtn.textContent = isInstalling ? 'Installing Engine...' : 'Install Headless Engine';
  instBtn.addEventListener('click', function () {
    triggerInstallDesktopStrata(localHfState.strataSelectedShape || 'q4_lite', '');
  });
  ctrlRow.appendChild(instBtn);
  sWrap.appendChild(ctrlRow);

  if (gpuInfoS.strataInstallStatus && (gpuInfoS.strataInstallStatus.installing || gpuInfoS.strataInstallStatus.phase === 'error')) {
    var stMsg = document.createElement('div');
    stMsg.className = 'agy-ai-hint';
    var pct = Number(gpuInfoS.strataInstallStatus.percent || 0);
    stMsg.textContent = String(gpuInfoS.strataInstallStatus.message || '') + (gpuInfoS.strataInstallStatus.installing && pct > 0 ? (' (' + pct + '%)') : '');
    sWrap.appendChild(stMsg);
  }

  if (gpuInfoS.strataModels.length === 0) {
    var sEmpty = document.createElement('div');
    sEmpty.className = 'agy-ai-hint';
    if (gpuInfoS.strataRunning && gpuInfoS.strataAuthRequired) {
      sEmpty.textContent = 'Strata is running on Desktop (' + gpuInfoS.strataBaseUrl + ') and requires an API key (STRATA_API_KEY).';
    } else if (gpuInfoS.strataRunning) {
      sEmpty.textContent = 'Strata is running on Desktop (' + gpuInfoS.strataBaseUrl + ') with no models loaded yet.';
    } else {
      sEmpty.textContent = 'Headless Strata engine (no GUI). Install a shape engine (q4_lite / nemochonk / hy4) or start Strata on Desktop (' + gpuInfoS.strataBaseUrl + ').';
    }
    sWrap.appendChild(sEmpty);
  } else {
    gpuInfoS.strataModels.forEach(function (sm) {
      if (!sm || !sm.id) return;
      var sRow = document.createElement('div');
      sRow.className = 'agy-hf-file-row';
      var sInfo = document.createElement('div');
      sInfo.className = 'agy-hf-file-info';
      var sName = document.createElement('div');
      sName.className = 'agy-hf-file-name';
      sName.textContent = String(sm.id);
      sInfo.appendChild(sName);
      var sPills = document.createElement('div');
      sPills.className = 'agy-hf-pills';
      sPills.appendChild(createHfBadge('Strata', 'accent'));
      if (sm.ownedBy) sPills.appendChild(createHfBadge(String(sm.ownedBy), 'muted'));
      sInfo.appendChild(sPills);
      sRow.appendChild(sInfo);
      sWrap.appendChild(sRow);
    });
  }
  container.appendChild(sWrap);
}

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
  var rt = (data && data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
  var rtNpu = (rt.npu && typeof rt.npu === 'object') ? rt.npu : {};
  var cpuFeatures = Array.isArray(d.cpuFeatures)
    ? d.cpuFeatures.map(function (f) { return String(f || '').trim(); }).filter(Boolean)
    : [];
  return {
    totalRamMb: Number(data && data.totalRamMb !== undefined ? data.totalRamMb : (d.totalRamMb || 0)),
    availRamMb: Number(data && data.availRamMb !== undefined ? data.availRamMb : (d.availRamMb || 0)),
    freeStorageMb: Number(data && data.freeStorageMb !== undefined ? data.freeStorageMb : (d.freeStorageMb || 0)),
    cpuCores: Number(d.cpuCores || d.logicalCores || 0),
    logicalCores: Number(d.logicalCores || d.cpuCores || 0),
    physicalCores: Number(d.physicalCores || 0),
    perfCores: Number(d.perfCores || 0),
    primeCores: Number(d.primeCores || 0),
    maxCpuFreqMhz: Number(d.maxCpuFreqMhz || 0),
    cpuFeatures: cpuFeatures,
    cpuName: String(d.cpuName || ''),
    swapFreeMb: Number(d.swapFreeMb || 0),
    npuDetected: Boolean(d.npuDetected !== undefined ? d.npuDetected : rtNpu.hardwareDetected),
    npuName: String(d.npuName || rtNpu.name || ''),
    npuVendor: String(d.npuVendor || rtNpu.vendor || ''),
    npuKind: String(d.npuKind || rtNpu.kind || ''),
    socModel: String(d.socModel || rtNpu.socModel || ''),
    recommendedThreads: Number(d.recommendedThreads || rt.recommendedThreads || 0),
    recommendedCtxSize: Number(d.recommendedCtxSize || rt.recommendedCtxSize || 0),
    recommendedBatchSize: Number(d.recommendedBatchSize || rt.recommendedBatchSize || 0),
    recommendedUbatchSize: Number(d.recommendedUbatchSize || rt.recommendedUbatchSize || 0),
    rocmReady: Boolean(d.rocmReady || (rt.gpu && rt.gpu.rocm)),
    syclReady: Boolean(d.syclReady || (rt.gpu && rt.gpu.sycl))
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
    liteRtInstalled: Boolean(rtNpu.liteRtInstalled),
    liteRtNpuReady: Boolean(rtNpu.liteRtNpuReady),
    deviceId: deviceId,
    deviceDescription: deviceDescription,
    fallbackBackend: fallbackBackend,
    statusMessage: statusMessage
  };
}

function getLiteRtInfo(data) {
  var rt = (data && data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
  var lr = (rt.litert && typeof rt.litert === 'object') ? rt.litert : {};
  return {
    installed: Boolean(lr.installed),
    installing: Boolean(lr.installing || localHfState.liteRtInstalling),
    version: String(lr.version || '0.20.1'),
    litertVersion: String(lr.litertVersion || '2.4.1'),
    gpuReady: Boolean(lr.gpuReady),
    npuReady: Boolean(lr.npuReady),
    npuVendors: Array.isArray(lr.npuVendors) ? lr.npuVendors : [],
    statusMessage: String(lr.statusMessage || 'Install LiteRT-LM runtime (~16 MB) to run .litertlm / .litert models on NPU, GPU, or CPU.')
  };
}

function formatBackendLabel(backend, npuInfo) {
  var b = String(backend || 'cpu').trim().toLowerCase();
  if (b === 'cuda') return 'CUDA';
  if (b === 'vulkan') return 'Vulkan';
  if (b === 'opencl') return 'OpenCL';
  if (b === 'gpu') return 'GPU';
  if (b === 'npu') {
    if (npuInfo && npuInfo.hardwareDetected && npuInfo.name && npuInfo.name !== 'NPU') {
      return 'NPU (' + npuInfo.name + ')';
    }
    return 'NPU';
  }
  return 'CPU';
}

function resolveModelFormatId(modelObj) {
  if (!modelObj || typeof modelObj !== 'object') return 'gguf';
  var fmt = String(modelObj.format || '').trim().toLowerCase();
  if (fmt === 'litertlm' || fmt === 'litert' || fmt === 'gguf') return fmt;
  var fname = String(modelObj.filename || modelObj.filePath || '').trim().toLowerCase();
  if (fname.endsWith('.litertlm')) return 'litertlm';
  if (fname.endsWith('.litert')) return 'litert';
  return 'gguf';
}

function isLiteRtModelFormat(fmt) {
  return fmt === 'litertlm' || fmt === 'litert';
}

function isExternalLinkedModel(modelObj) {
  if (!modelObj || typeof modelObj !== 'object') return false;
  var src = String(modelObj.source || '').trim().toLowerCase();
  if (src === 'local_storage') return true;
  if (modelObj.managedFile === false) return true;
  return false;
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
  var rawGpuLayers = (s.gpuLayers !== undefined ? Number(s.gpuLayers) : -1);
  if (!isFinite(rawGpuLayers)) rawGpuLayers = -1;
  var rawThreads = Number(s.threads || 0);
  if (!isFinite(rawThreads) || rawThreads < 0) rawThreads = 0;
  var rawThreadsBatch = Number(s.threadsBatch !== undefined ? s.threadsBatch : 0);
  if (!isFinite(rawThreadsBatch) || rawThreadsBatch < 0) rawThreadsBatch = 0;
  var rawBatch = Number(s.batchSize !== undefined ? s.batchSize : 512);
  if (!isFinite(rawBatch) || rawBatch < 64) rawBatch = 512;
  var rawUBatch = Number(s.ubatchSize !== undefined ? s.ubatchSize : 256);
  if (!isFinite(rawUBatch) || rawUBatch < 32) rawUBatch = 256;
  var rawCacheReuse = Number(s.cacheReuse !== undefined ? s.cacheReuse : 256);
  if (!isFinite(rawCacheReuse) || rawCacheReuse < 0) rawCacheReuse = 256;
  var isDeskDefault = typeof isDesktopTargetMode === 'function' && isDesktopTargetMode();
  var rawFaMode = String(s.flashAttnMode || '').trim().toLowerCase();
  if (rawFaMode !== 'auto' && rawFaMode !== 'on' && rawFaMode !== 'off') {
    var rawFaVal = s.flashAttn;
    if (rawFaVal === 'auto' || rawFaVal === 'on' || rawFaVal === 'off') {
      rawFaMode = rawFaVal;
    } else if (s.flashAttn !== undefined) {
      rawFaMode = Boolean(s.flashAttn) ? 'on' : 'off';
    } else {
      rawFaMode = isDeskDefault ? 'on' : 'auto';
    }
  }
  var rawMmap = String(s.mmapMode || 'auto').trim().toLowerCase();
  if (rawMmap !== 'auto' && rawMmap !== 'mmap' && rawMmap !== 'no_mmap') rawMmap = 'auto';
  var rawPreset = String(s.perfPreset || 'auto').trim().toLowerCase();
  if (rawPreset !== 'auto' && rawPreset !== 'fast' && rawPreset !== 'balanced' && rawPreset !== 'low_ram' && rawPreset !== 'quality' && rawPreset !== 'custom') {
    rawPreset = 'auto';
  }
  return {
    perfPreset: rawPreset,
    contextSize: Number(s.contextSize || s.nCtx || (data && data.contextSize) || 8192),
    kvCacheQuant: String(s.kvCacheQuant || (data && data.kvCacheQuant) || 'q8_0'),
    backend: String(s.backend || (data && data.backend) || 'cpu'),
    gpuLayers: Math.round(rawGpuLayers),
    threads: Math.round(rawThreads),
    threadsBatch: Math.round(rawThreadsBatch),
    batchSize: Math.max(64, Math.min(4096, Math.round(rawBatch))),
    ubatchSize: Math.max(32, Math.min(Math.max(64, Math.min(4096, Math.round(rawBatch))), Math.min(2048, Math.round(rawUBatch)))),
    flashAttn: rawFaMode !== 'off',
    flashAttnMode: rawFaMode,
    cacheReuse: Math.max(0, Math.min(4096, Math.round(rawCacheReuse))),
    mmapMode: rawMmap,
    mlock: Boolean(s.mlock),
    liteRtBackend: String(s.liteRtBackend || (data && data.liteRtBackend) || 'npu'),
    idleTimeoutSec: (s.idleTimeoutSec !== undefined ? Number(s.idleTimeoutSec) : (data && data.idleTimeoutSec !== undefined ? Number(data.idleTimeoutSec) : 300)),
    compactLocalPrompt: (s.compactLocalPrompt !== undefined ? Boolean(s.compactLocalPrompt) : (data && data.compactLocalPrompt !== undefined ? Boolean(data.compactLocalPrompt) : true)),
    reasoningBudget: Math.round(rbNum),
    maxLocalTools: Math.round(mltNum),
    hasHfToken: Boolean(s.hasHfToken || (data && data.hasHfToken))
  };
}

function computePerfPresetValues(presetId, data) {
  var id = String(presetId || 'auto').trim().toLowerCase();
  var dev = getDeviceInfo(data);
  var gpu = getDesktopGpuInfo(data);
  var rt = getRuntimeInfo(data);
  var isDesk = isDesktopTargetMode();
  var totalRam = dev.totalRamMb > 0 ? dev.totalRamMb : 4096;
  var availRam = dev.availRamMb > 0 ? dev.availRamMb : totalRam;
  var vramTotal = gpu.vramTotalMb > 0 ? gpu.vramTotalMb : 0;
  var vramFree = gpu.vramFreeMb > 0 ? gpu.vramFreeMb : vramTotal;

  var recThreads = dev.recommendedThreads > 0
    ? dev.recommendedThreads
    : (dev.physicalCores > 0 ? dev.physicalCores : (dev.perfCores > 0 ? dev.perfCores : Math.max(2, Math.min(6, Math.max(1, dev.cpuCores) - 2))));
  if (isDesk) {
    recThreads = Math.max(2, Math.min(24, recThreads || 4));
  } else {
    recThreads = Math.max(1, Math.min(16, recThreads || 4));
  }

  var baseBackend = 'cpu';
  if (isDesk) {
    if (gpu.cuda) baseBackend = 'cuda';
    else if (gpu.vulkan && gpu.detected) baseBackend = 'vulkan';
    else baseBackend = 'cpu';
  } else {
    baseBackend = 'cpu';
  }

  var recCtx = dev.recommendedCtxSize > 0
    ? dev.recommendedCtxSize
    : (isDesk
        ? (vramFree >= 10000 ? 16384 : (vramFree >= 4000 ? 8192 : (totalRam > 12000 ? 8192 : 4096)))
        : ((totalRam > 9000 && totalRam <= 12000) ? 8192 : 8192));
  var recBatch = dev.recommendedBatchSize > 0
    ? dev.recommendedBatchSize
    : (isDesk ? (vramTotal >= 8000 ? 1024 : 512) : (totalRam >= 8192 ? 512 : 256));
  var recUBatch = dev.recommendedUbatchSize > 0
    ? dev.recommendedUbatchSize
    : (isDesk ? (vramTotal >= 8000 ? 512 : (totalRam >= 16000 ? 512 : 256)) : (totalRam >= 8192 ? 256 : 128));

  var base = {
    perfPreset: id,
    contextSize: recCtx,
    kvCacheQuant: 'q8_0',
    backend: baseBackend,
    gpuLayers: isDesk ? -1 : -1,
    threads: recThreads,
    threadsBatch: 0,
    batchSize: recBatch,
    ubatchSize: recUBatch,
    flashAttn: true,
    flashAttnMode: isDesk ? 'on' : 'auto',
    cacheReuse: 256,
    mmapMode: 'auto',
    mlock: false,
    idleTimeoutSec: 300,
    compactLocalPrompt: true,
    reasoningBudget: 0,
    maxLocalTools: 24
  };

  if (id === 'fast' || id === 'fastest') {
    var fastBackend = baseBackend;
    if (isDesk && !gpu.cuda && gpu.vulkan && gpu.detected) fastBackend = 'vulkan';
    return Object.assign(base, {
      perfPreset: 'fast',
      backend: fastBackend,
      contextSize: isDesk ? Math.min(8192, recCtx || 4096) : Math.min(4096, recCtx || 4096),
      kvCacheQuant: 'q8_0',
      gpuLayers: isDesk ? 99 : -1,
      threads: Math.min(isDesk ? 24 : 16, Math.max(recThreads, isDesk ? Math.min(dev.logicalCores || recThreads, 16) : recThreads)),
      threadsBatch: isDesk ? Math.min(dev.logicalCores || recThreads, 16) : 0,
      batchSize: isDesk ? 512 : (totalRam >= 4096 ? 512 : 256),
      ubatchSize: isDesk ? 512 : (totalRam >= 4096 ? 256 : 128),
      flashAttn: true,
      flashAttnMode: isDesk ? 'on' : 'auto',
      cacheReuse: 256,
      mmapMode: 'auto',
      mlock: false,
      reasoningBudget: 0,
      compactLocalPrompt: true,
      maxLocalTools: 16,
      idleTimeoutSec: 120
    });
  }

  if (id === 'balanced') {
    return Object.assign(base, {
      perfPreset: 'balanced',
      contextSize: recCtx,
      kvCacheQuant: 'q8_0',
      gpuLayers: isDesk ? (vramFree >= 6000 ? -1 : 20) : -1,
      threads: recThreads,
      threadsBatch: 0,
      batchSize: recBatch,
      ubatchSize: recUBatch,
      flashAttn: true,
      flashAttnMode: isDesk ? 'on' : 'auto',
      cacheReuse: 256,
      mmapMode: 'auto',
      mlock: false,
      reasoningBudget: 0,
      compactLocalPrompt: true,
      maxLocalTools: 24,
      idleTimeoutSec: 300
    });
  }

  if (id === 'low_ram') {
    return Object.assign(base, {
      perfPreset: 'low_ram',
      contextSize: Math.min(isDesk ? 8192 : 4096, recCtx || 4096),
      kvCacheQuant: 'q4_0',
      backend: 'cpu',
      gpuLayers: isDesk ? (gpu.detected && (gpu.cuda || gpu.vulkan) ? -1 : 0) : 0,
      threads: Math.max(2, Math.min(recThreads, 4)),
      threadsBatch: 0,
      batchSize: 256,
      ubatchSize: 128,
      flashAttn: true,
      flashAttnMode: 'auto',
      cacheReuse: 0,
      mmapMode: 'auto',
      mlock: false,
      reasoningBudget: 0,
      compactLocalPrompt: true,
      maxLocalTools: 8,
      idleTimeoutSec: 120
    });
  }

  if (id === 'quality') {
    var qCtx = isDesk
      ? (vramFree >= 12000 ? 32768 : (totalRam >= 16000 ? 16384 : 8192))
      : (totalRam >= 10000 ? 16384 : (totalRam >= 6000 ? 8192 : 4096));
    var qKv = isDesk && vramFree >= 8000 ? 'f16' : 'q8_0';
    return Object.assign(base, {
      perfPreset: 'quality',
      contextSize: qCtx,
      kvCacheQuant: qKv,
      gpuLayers: isDesk ? 99 : -1,
      threads: recThreads,
      threadsBatch: 0,
      batchSize: isDesk ? Math.max(1024, recBatch) : recBatch,
      ubatchSize: isDesk ? Math.max(512, recUBatch) : recUBatch,
      flashAttn: true,
      flashAttnMode: isDesk ? 'on' : 'auto',
      cacheReuse: 512,
      mmapMode: 'auto',
      mlock: false,
      reasoningBudget: 512,
      compactLocalPrompt: false,
      maxLocalTools: 32,
      idleTimeoutSec: 600
    });
  }

  // 'auto' or fallback
  return Object.assign(base, {
    perfPreset: 'auto',
    contextSize: recCtx,
    kvCacheQuant: (availRam < 2500 || totalRam <= 4096) ? 'q4_0' : 'q8_0',
    backend: baseBackend,
    gpuLayers: -1,
    threads: recThreads,
    threadsBatch: 0,
    batchSize: recBatch,
    ubatchSize: recUBatch,
    flashAttn: true,
    flashAttnMode: isDesk ? 'on' : 'auto',
    cacheReuse: 256,
    mmapMode: 'auto',
    mlock: false,
    reasoningBudget: 0,
    compactLocalPrompt: true,
    maxLocalTools: 24,
    idleTimeoutSec: (availRam < 2500) ? 120 : 300
  });
}

function estimateLocalRamUsageMb(data, contextSize, kvCacheQuant, batchSize) {
  var ctx = Number(contextSize || 8192);
  if (!isFinite(ctx) || ctx <= 0) ctx = 8192;
  var kv = String(kvCacheQuant || 'q8_0').toLowerCase();
  var kvBytesPerElem = kv === 'f16' ? 2.0 : (kv === 'q4_0' ? 0.5625 : 1.0625);
  var batch = Number(batchSize || 512);
  if (!isFinite(batch) || batch <= 0) batch = 512;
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
  var computeOverheadMb = Math.round(350 + Math.max(0, batch - 256) * 0.6);
  var totalEstMb = Math.round(baseModelMb * 1.15 + kvMb + computeOverheadMb);
  var gpu = getDesktopGpuInfo(data);
  var vramFreeMb = gpu.vramFreeMb > 0 ? gpu.vramFreeMb : gpu.vramTotalMb;
  var vramTotalMb = gpu.vramTotalMb;
  var vramFit = vramTotalMb > 0 ? (totalEstMb <= vramFreeMb * 0.85 ? 'fits_vram' : (totalEstMb <= vramTotalMb * 0.95 ? 'tight_vram' : 'spills_to_ram')) : 'none';
  return {
    modelMb: Math.round(baseModelMb),
    modelName: refModelName,
    kvMb: kvMb,
    computeOverheadMb: computeOverheadMb,
    totalEstMb: totalEstMb,
    vramFreeMb: vramFreeMb,
    vramTotalMb: vramTotalMb,
    vramFit: vramFit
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
    ['cuda', 'vulkan', 'cpu', 'opencl', 'npu'].forEach(function (b) {
      if (rt.backends[b]) list.push(b);
    });
    availableBackends = list.length > 0 ? list : ['cpu'];
  }
  return {
    installed: installed,
    installing: installing,
    availableBackends: availableBackends,
    npu: getNpuInfo(data),
    litert: getLiteRtInfo(data),
    needsRepair: Boolean(rt.needsRepair),
    linkerError: String(rt.linkerError || '')
  };
}

function triggerLiteRtInstall() {
  if (localHfState.liteRtInstalling) return;
  localHfState.liteRtInstalling = true;
  localHfState.liteRtLog = '';
  localHfState.liteRtStatusMsg = 'Starting LiteRT-LM runtime download...';
  localHfState.liteRtStatusErr = false;
  var call = callLocalBridge('installLiteRtRuntime');
  if (!call.available) {
    localHfState.liteRtInstalling = false;
    setLocalStatus('err', 'Native Android bridge unavailable.');
  } else if (call.error) {
    localHfState.liteRtInstalling = false;
    setLocalStatus('err', 'LiteRT-LM install failed: ' + call.error);
  }
  rerenderLocalHf();
}

function triggerOpenLocalModelPicker() {
  var call = callLocalBridge('openLocalModelFilePicker');
  if (!call.available) {
    setLocalStatus('err', 'Native Android file picker unavailable.');
    rerenderLocalHf();
  } else if (call.error || call.value === false) {
    setLocalStatus('err', 'Unable to open Android file picker' + (call.error ? (': ' + call.error) : '.'));
    rerenderLocalHf();
  }
}

function triggerScanExternalStorage() {
  var reqId = nextLocalReqId('scan');
  localHfState.storageScanOpen = true;
  localHfState.storageScanReqId = reqId;
  localHfState.storageScanLoading = true;
  localHfState.storageScanError = '';
  if (isRemoteLocalAiMode()) {
    rerenderLocalHf();
    invokeRemoteDesktopLocalAi('scanModels', {}, 24000).then(function (res) {
      localHfState.storageScanLoading = false;
      if (!res || res.ok === false) {
        localHfState.storageScanError = String((res && res.error) || 'Desktop disk scan failed.');
        localHfState.storageScanFiles = [];
        rerenderLocalHf();
        return;
      }
      localHfState.storageScanError = '';
      localHfState.storageScanFiles = (res.data && Array.isArray(res.data.files)) ? res.data.files : [];
      applyRemoteLocalAiEnvelope(res, false);
    }, function (err) {
      localHfState.storageScanLoading = false;
      localHfState.storageScanError = String(err && err.message ? err.message : err);
      localHfState.storageScanFiles = [];
      rerenderLocalHf();
    });
    return;
  }
  var call = callLocalBridge('scanExternalLocalModels', reqId);
  if (!call.available) {
    localHfState.storageScanLoading = false;
    localHfState.storageScanError = 'Native Android bridge unavailable.';
  } else if (call.error) {
    localHfState.storageScanLoading = false;
    localHfState.storageScanError = 'Storage scan failed: ' + call.error;
  }
  rerenderLocalHf();
}

function triggerImportExternalPath(filePath, displayName) {
  var p = String(filePath || '').trim();
  if (!p || localHfState.importingPaths[p]) return;
  localHfState.importingPaths[p] = true;
  rerenderLocalHf();
  if (isRemoteLocalAiMode()) {
    invokeRemoteDesktopLocalAi('importScannedModel', { path: p }, 20000).then(function (res) {
      delete localHfState.importingPaths[p];
      if (!res || res.ok === false) {
        setLocalStatus('err', String((res && res.error) || 'Failed to add model on Desktop.'));
        rerenderLocalHf();
        return;
      }
      var addedLabel = (res.data && res.data.model && res.data.model.displayName) || displayName || 'model';
      setLocalStatus('ok', 'Added ' + addedLabel + ' on Desktop (zero-copy link).');
      if (Array.isArray(localHfState.storageScanFiles)) {
        localHfState.storageScanFiles.forEach(function (sf) {
          if (sf && sf.path === p) sf.alreadyAdded = true;
        });
      }
      notifyRemoteLocalCatalogRefresh();
      applyRemoteLocalAiEnvelope(res, false);
    }, function (err) {
      delete localHfState.importingPaths[p];
      setLocalStatus('err', 'Failed to add model: ' + String(err && err.message ? err.message : err));
      rerenderLocalHf();
    });
    return;
  }
  var call = callLocalBridge('importLocalModelPath', p);
  delete localHfState.importingPaths[p];
  var parsed = parseJsonSafe(call.value);
  if (!call.available) {
    setLocalStatus('err', 'Native Android bridge unavailable.');
  } else if (call.error) {
    setLocalStatus('err', 'Failed to add model: ' + call.error);
  } else if (parsed && parsed.ok === false) {
    setLocalStatus('err', String(parsed.error || 'Failed to add local model.'));
  } else {
    var addedLabel = (parsed && parsed.model && parsed.model.displayName) || displayName || 'model';
    setLocalStatus('ok', 'Added ' + addedLabel + ' from internal storage (zero-copy link).');
    notifyLocalModelCatalogChanged();
    if (Array.isArray(localHfState.storageScanFiles)) {
      localHfState.storageScanFiles.forEach(function (sf) {
        if (sf && sf.path === p) sf.alreadyAdded = true;
      });
    }
    fetchLocalLlmState(false);
    return;
  }
  rerenderLocalHf();
}

function triggerRuntimeInstall(chosenBackend, isRepair) {
  var chosen = String(chosenBackend || localHfState.selectedBackend || 'cpu').trim().toLowerCase() || 'cpu';
  localHfState.selectedBackend = chosen;
  localHfState.runtimeInstalling = true;
  localHfState.runtimeStatusMsg = (isRepair ? 'Updating Desktop llama.cpp (' : 'Installing llama.cpp (') + chosen.toUpperCase() + ')...';
  localHfState.runtimeStatusErr = false;
  if (isRemoteLocalAiMode()) {
    rerenderLocalHf();
    invokeRemoteDesktopLocalAi('installRuntime', { backend: chosen }, 20000).then(function (res) {
      if (!res || res.ok === false) {
        localHfState.runtimeInstalling = false;
        localHfState.runtimeStatusErr = true;
        localHfState.runtimeStatusMsg = String((res && res.error) || 'Desktop runtime install failed.');
        setLocalStatus('err', localHfState.runtimeStatusMsg);
        rerenderLocalHf();
        return;
      }
      localHfState.runtimeInstalling = true;
      setLocalStatus('ok', 'Started llama.cpp (' + chosen.toUpperCase() + ') install on Desktop...');
      applyRemoteLocalAiEnvelope(res, false);
      syncRemoteLocalAiPolling();
    }, function (err) {
      localHfState.runtimeInstalling = false;
      localHfState.runtimeStatusErr = true;
      localHfState.runtimeStatusMsg = String(err && err.message ? err.message : err);
      setLocalStatus('err', localHfState.runtimeStatusMsg);
      rerenderLocalHf();
    });
    return;
  }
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
    engine: String(srv.engine || ''),
    loadedFormat: String(srv.loadedFormat || ''),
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
  if (localHfState.liteRtRenderTimer !== null && localHfState.liteRtRenderTimer !== undefined) {
    try { clearTimeout(localHfState.liteRtRenderTimer); } catch (_) {}
    localHfState.liteRtRenderTimer = null;
  }
  if (localHfState.dlFallbackRenderTimer !== null) {
    try { clearTimeout(localHfState.dlFallbackRenderTimer); } catch (_) {}
    localHfState.dlFallbackRenderTimer = null;
  }
}

function updateInstallLogInDom() {
  var bodyEl = localHfState.activeBodyEl;
  if (!bodyEl || !isLocalModalOpen() || typeof bodyEl.querySelector !== 'function') return false;
  if (!isRemoteLocalAiMode() && localHfState.activeSubTab !== 'engines') return true;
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

function updateLiteRtLogInDom() {
  var bodyEl = localHfState.activeBodyEl;
  if (!bodyEl || !isLocalModalOpen() || typeof bodyEl.querySelector !== 'function') return false;
  if (!isRemoteLocalAiMode() && localHfState.activeSubTab !== 'engines') return true;
  var logPre = bodyEl.querySelector('[data-agy-hf-litert-log="1"]');
  var statusEl = bodyEl.querySelector('[data-agy-hf-litert-status="1"]');
  if (!logPre) return false;
  logPre.textContent = localHfState.liteRtLog;
  if (typeof logPre.scrollHeight === 'number') {
    logPre.scrollTop = logPre.scrollHeight;
  }
  if (statusEl) {
    statusEl.textContent = localHfState.liteRtStatusMsg;
  }
  return true;
}

function scheduleLiteRtLogRender() {
  var now = Date.now();
  var lastMs = localHfState.lastLiteRtRenderMs || 0;
  if (now - lastMs >= 150) {
    localHfState.lastLiteRtRenderMs = now;
    if (localHfState.liteRtRenderTimer) {
      try { clearTimeout(localHfState.liteRtRenderTimer); } catch (_) {}
      localHfState.liteRtRenderTimer = null;
    }
    rerenderLocalHf();
    return;
  }
  if (localHfState.liteRtRenderTimer) return;
  try {
    localHfState.liteRtRenderTimer = setTimeout(function () {
      localHfState.liteRtRenderTimer = null;
      localHfState.lastLiteRtRenderMs = Date.now();
      if (!updateLiteRtLogInDom()) {
        rerenderLocalHf();
      }
    }, 150);
  } catch (_) {
    localHfState.liteRtRenderTimer = null;
  }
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
  var lower = f.toLowerCase();
  var fmtSuffix = '';
  var base = f.replace(/\//g, '-');
  if (lower.endsWith('.litertlm')) {
    base = base.slice(0, -9);
    fmtSuffix = '-litertlm';
  } else if (lower.endsWith('.litert')) {
    base = base.slice(0, -7);
    fmtSuffix = '-litert';
  } else if (lower.endsWith('.gguf')) {
    base = base.slice(0, -5);
  }
  var slug = (r + '--' + base + fmtSuffix).toLowerCase()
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

function findActiveDownload(repoId, filename) {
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
      return dl;
    }
    if (r && f && dl.repoId === r && dl.filename === f) {
      return dl;
    }
  }
  return null;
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
  if (isRemoteLocalAiMode()) {
    return fetchRemoteDesktopLocalAiState(false, skipRender);
  }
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
    if (rt.litert && rt.litert.installing !== undefined) {
      localHfState.liteRtInstalling = Boolean(parsed.runtime && parsed.runtime.litert && parsed.runtime.litert.installing);
    }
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
        liteRtBackend: settings.liteRtBackend,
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

  if (kind === 'strata_install_start' || kind === 'strata_install_log') {
    localHfState.strataInstalling = true;
    setLocalStatus('ok', String(ev.message || 'Installing headless Strata engine...'));
    if (modalOpen) rerenderLocalHf();
    return;
  }
  if (kind === 'strata_install_done') {
    localHfState.strataInstalling = false;
    setLocalStatus('ok', String(ev.message || 'Headless Strata engine installed.'));
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }
  if (kind === 'strata_install_error') {
    localHfState.strataInstalling = false;
    setLocalStatus('err', String(ev.error || ev.message || 'Headless Strata engine installation failed.'));
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'litert_install_start' || kind === 'litert_install_log') {
    var wasLiteRtInstalling = localHfState.liteRtInstalling;
    localHfState.liteRtInstalling = true;
    var lrChunk = String(ev.line || ev.message || '');
    if (lrChunk) {
      localHfState.liteRtLog = (localHfState.liteRtLog ? (localHfState.liteRtLog + '\n') : '') + lrChunk;
      if (localHfState.liteRtLog.length > 4000) {
        localHfState.liteRtLog = localHfState.liteRtLog.slice(-4000);
      }
    }
    localHfState.liteRtStatusMsg = lrChunk || 'Installing LiteRT-LM runtime...';
    localHfState.liteRtStatusErr = false;
    if (modalOpen) {
      if (kind === 'litert_install_start' || !wasLiteRtInstalling) {
        localHfState.lastLiteRtRenderMs = Date.now();
        rerenderLocalHf();
      } else if (!updateLiteRtLogInDom()) {
        scheduleLiteRtLogRender();
      }
    }
    return;
  }

  if (kind === 'litert_install_done') {
    if (localHfState.liteRtRenderTimer) {
      try { clearTimeout(localHfState.liteRtRenderTimer); } catch (_) {}
      localHfState.liteRtRenderTimer = null;
    }
    localHfState.liteRtInstalling = false;
    localHfState.liteRtStatusMsg = String(ev.message || 'LiteRT-LM runtime installed successfully.');
    localHfState.liteRtStatusErr = false;
    setLocalStatus('ok', 'LiteRT-LM NPU runtime is ready.');
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'litert_install_error') {
    if (localHfState.liteRtRenderTimer) {
      try { clearTimeout(localHfState.liteRtRenderTimer); } catch (_) {}
      localHfState.liteRtRenderTimer = null;
    }
    localHfState.liteRtInstalling = false;
    var lrErr = String(ev.error || ev.message || 'LiteRT-LM installation failed.');
    localHfState.liteRtStatusMsg = lrErr;
    localHfState.liteRtStatusErr = true;
    setLocalStatus('err', lrErr);
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'local_model_importing') {
    localHfState.localImporting = true;
    localHfState.localImportMsg = 'Opening ' + String(ev.name || 'local model') + '...';
    if (modalOpen) rerenderLocalHf();
    return;
  }

  if (kind === 'local_model_import_progress') {
    localHfState.localImporting = true;
    var copiedStr = formatMb(ev.copiedBytes || 0, true);
    var spdStr = formatSpeed(ev.bytesPerSec);
    localHfState.localImportMsg = 'Importing ' + String(ev.name || 'model') + ': ' + copiedStr + (spdStr ? (' · ' + spdStr) : '');
    if (modalOpen) scheduleDlFallbackRender();
    return;
  }

  if (kind === 'local_model_imported') {
    localHfState.localImporting = false;
    localHfState.localImportMsg = '';
    var impName = (ev.model && (ev.model.displayName || ev.model.filename)) || ev.modelId || 'local model';
    var modeNote = ev.linkedZeroCopy ? ' (linked zero-copy from internal storage)' : ' (imported)';
    setLocalStatus('ok', 'Opened ' + impName + modeNote + '.');
    notifyLocalModelCatalogChanged();
    if (modalOpen) fetchLocalLlmState(false);
    return;
  }

  if (kind === 'local_model_import_cancelled') {
    localHfState.localImporting = false;
    localHfState.localImportMsg = '';
    if (modalOpen) rerenderLocalHf();
    return;
  }

  if (kind === 'local_model_import_error') {
    localHfState.localImporting = false;
    localHfState.localImportMsg = '';
    setLocalStatus('err', String(ev.error || ev.message || 'Failed to open local model file.'));
    if (modalOpen) rerenderLocalHf();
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
      if (ev.preservedExternalFile) {
        setLocalStatus('ok', 'Removed ' + delLabel + ' from Paragrav (original file in storage preserved).');
      } else {
        setLocalStatus('ok', 'Deleted ' + delLabel + '.');
      }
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

function handleLocalLlmScanResult(arg1, arg2) {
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
  if (localHfState.storageScanReqId && reqId && reqId !== localHfState.storageScanReqId) {
    return;
  }
  localHfState.storageScanLoading = false;
  if (res.ok === false || res.error) {
    localHfState.storageScanError = String(res.error || 'Storage scan failed.');
    localHfState.storageScanFiles = [];
  } else {
    localHfState.storageScanError = '';
    localHfState.storageScanFiles = Array.isArray(res.files) ? res.files : [];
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

  var prevScan = window.__onAgLocalLlmScanResult;
  window.__onAgLocalLlmScanResult = function (arg1, arg2) {
    if (typeof prevScan === 'function') {
      try { prevScan.apply(this, arguments); } catch (_) {}
    }
    handleLocalLlmScanResult(arg1, arg2);
  };

  if (typeof activeLocalAiRemoteStateListener !== 'undefined') {
    activeLocalAiRemoteStateListener = function (env) {
      if (isRemoteLocalAiMode()) {
        applyRemoteLocalAiEnvelope(env, !isLocalModalOpen());
      }
    };
  }
}

function refreshLocalHfTab() {
  localHfState.settingsDraft = null;
  localHfState.settingsTokenClear = false;
  setLocalStatus('', '');
  if (isRemoteLocalAiMode()) {
    fetchRemoteDesktopLocalAiState(true, false);
    return;
  }
  fetchLocalLlmState(false);
}

function createHfBadge(text, variant) {
  var span = document.createElement('span');
  span.className = 'agy-hf-badge' + (variant ? (' ' + variant) : '');
  span.textContent = text;
  return span;
}

function isWindowsDesktopPlatform() {
  return Boolean(
    typeof document !== 'undefined' &&
    document.documentElement &&
    typeof document.documentElement.getAttribute === 'function' &&
    document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows'
  );
}

function switchLocalSubTab(tabId, opts) {
  var valid = { models: true, gallery: true, engines: true };
  var next = valid[tabId] ? tabId : 'models';
  localHfState.activeSubTab = next;
  if (opts && opts.openSettings) {
    localHfState.settingsOpen = true;
    localHfState.scrollToSettingsPending = true;
  }
  rerenderLocalHf();
  var bodyEl = localHfState.activeBodyEl;
  if (!bodyEl) return;
  if (opts && opts.openSettings && typeof bodyEl.querySelector === 'function') {
    localHfState.scrollToSettingsPending = false;
    var sCard = bodyEl.querySelector('[data-agy-hf-settings-card="1"]');
    if (sCard && typeof sCard.scrollIntoView === 'function') {
      try { sCard.scrollIntoView({ block: 'start', behavior: 'smooth' }); } catch (_) {}
      return;
    }
  }
  localHfState.scrollToSettingsPending = false;
  try { bodyEl.scrollTop = 0; } catch (_) {}
}

function createLocalSvgIcon(kind) {
  var ns = 'http://www.w3.org/2000/svg';
  if (typeof document.createElementNS === 'function') {
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('width', '15');
    svg.setAttribute('height', '15');
    svg.setAttribute('viewBox', '0 0 16 16');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '1.7');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    function addPath(d) {
      var p = document.createElementNS(ns, 'path');
      p.setAttribute('d', d);
      svg.appendChild(p);
    }
    function addCircle(cx, cy, r) {
      var c = document.createElementNS(ns, 'circle');
      c.setAttribute('cx', cx);
      c.setAttribute('cy', cy);
      c.setAttribute('r', r);
      svg.appendChild(c);
    }
    if (kind === 'search') {
      addCircle('7', '7', '4.5');
      addPath('M10.5 10.5L14 14');
    } else if (kind === 'scan') {
      addPath('M2.5 5.5V3.5H5.5M10.5 3.5H13.5V5.5M13.5 10.5V13.5H10.5M5.5 13.5H2.5V10.5M2.5 8H13.5');
    } else if (kind === 'plus') {
      addPath('M8 3.2V12.8M3.2 8H12.8');
    } else if (kind === 'more-v') {
      addCircle('8', '3.5', '1');
      addCircle('8', '8', '1');
      addCircle('8', '12.5', '1');
    } else if (kind === 'more-h') {
      addCircle('3.5', '8', '1');
      addCircle('8', '8', '1');
      addCircle('12.5', '8', '1');
    } else if (kind === 'chevron-right') {
      addPath('M6 3.5L10.5 8L6 12.5');
    } else if (kind === 'warning') {
      addPath('M8 2.2L14.2 13.2H1.8L8 2.2ZM8 6.2V9.3M8 11.2V11.4');
    } else if (kind === 'close') {
      addPath('M4 4L12 12M12 4L4 12');
    } else if (kind === 'cpu') {
      addPath('M5 5H11V11H5V5ZM3 5V11M13 5V11M5 3H11M5 13H11');
    } else if (kind === 'disk') {
      addPath('M2.2 10.8L4 4H12L13.8 10.8V12.8H2.2V10.8ZM2.2 10.8H13.8M11 11.8H12');
    } else {
      addPath('M3 8H13M8 3V13');
    }
    return svg;
  }
  var fallback = document.createElement('span');
  fallback.className = 'agy-hf-icon-fallback';
  fallback.textContent = kind === 'close' ? '\u00d7' : (kind === 'more-v' ? '\u22ee' : (kind === 'more-h' ? '\u22ef' : (kind === 'chevron-right' ? '\u203a' : '+')));
  fallback.setAttribute('aria-hidden', 'true');
  return fallback;
}

function createFormatTile(fmt) {
  var tile = document.createElement('div');
  var kind = fmt === 'litertlm' || fmt === 'litert' ? 'litert' : (fmt === 'llama' || fmt === 'gguf' ? 'gguf' : 'litert');
  tile.className = 'agy-hf-fmt-tile ' + kind;
  tile.setAttribute('aria-hidden', 'true');
  tile.textContent = kind === 'litert' ? 'LR' : (fmt === 'llama' ? 'LC' : 'GG');
  return tile;
}

function stripRedundantFormatSuffix(name) {
  var s = String(name || '').trim();
  if (!s) return '';
  return s.replace(/\s*\((?:LiteRT(?:\s+NPU)?)\)\s*$/i, '').trim() || s;
}

function shortCompatLabel(compatCls) {
  if (compatCls === 'fit') return 'Fits';
  if (compatCls === 'tight') return 'Tight';
  if (compatCls === 'too-large') return 'Too Large';
  return 'Fits';
}

function sortCuratedModels(list, dev, sortMode) {
  var arr = Array.isArray(list) ? list.slice() : [];
  function rankCompat(item) {
    var mb = item.sizeMb !== undefined ? Number(item.sizeMb) : (Number(item.sizeBytes || 0) / (1024 * 1024));
    var c = normalizeCompatibility(item.compatibility, mb, dev && dev.totalRamMb, dev && dev.availRamMb);
    if (c.cls === 'fit') return 0;
    if (c.cls === 'tight') return 1;
    return 2;
  }
  function getMb(item) {
    var mb = item.sizeMb !== undefined ? Number(item.sizeMb) : (Number(item.sizeBytes || 0) / (1024 * 1024));
    return isFinite(mb) && mb > 0 ? mb : Number.MAX_SAFE_INTEGER;
  }
  arr.sort(function (a, b) {
    if (sortMode === 'size') {
      var mbA = getMb(a);
      var mbB = getMb(b);
      if (mbA !== mbB) return mbA - mbB;
      return rankCompat(a) - rankCompat(b);
    }
    var rA = rankCompat(a);
    var rB = rankCompat(b);
    if (rA !== rB) return rA - rB;
    var recA = a.recommended ? 0 : 1;
    var recB = b.recommended ? 0 : 1;
    if (recA !== recB) return recA - recB;
    return getMb(a) - getMb(b);
  });
  return arr;
}

function buildBackendPickerItems(availBackends, npuInfo, opts) {
  var avail = Array.isArray(availBackends) ? availBackends : ['cpu'];
  var isDesk = Boolean((opts && opts.isDesktop) || isDesktopTargetMode());
  if (isDesk) {
    var hasCuda = Boolean((opts && opts.hasCuda) || avail.indexOf('cuda') !== -1);
    var hasVulkan = Boolean((opts && opts.hasVulkan) || avail.indexOf('vulkan') !== -1);
    var hasOpenCl = avail.indexOf('opencl') !== -1;
    var deskItems = [];
    if (hasCuda) {
      deskItems.push({
        value: 'cuda',
        label: 'CUDA (NVIDIA GPU)',
        sub: 'Hardware CUDA offload via llama-server.exe'
      });
    }
    if (hasVulkan) {
      deskItems.push({
        value: 'vulkan',
        label: 'Vulkan GPU',
        sub: 'Hardware Vulkan GPU offload (NVIDIA / AMD / Intel)'
      });
    }
    if (hasOpenCl) {
      deskItems.push({
        value: 'opencl',
        label: 'OpenCL GPU',
        sub: 'Optional GPU acceleration via OpenCL'
      });
    }
    deskItems.push({
      value: 'cpu',
      label: 'CPU (x64)',
      sub: 'Desktop CPU inference (maximum compatibility)'
    });
    return deskItems;
  }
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

function createBackendPickerButton(availBackends, ariaLabel, subtitleText, npuInfo, opts) {
  var items = buildBackendPickerItems(availBackends, npuInfo, opts);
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
  if (isRemoteLocalAiMode()) {
    applyDesktopQuickSetting({ backend: nextMode }, 'Desktop accelerator set to ' + nextMode.toUpperCase());
    return;
  }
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

function selectLiteRtAccelerator(mode) {
  var nextMode = String(mode || 'npu').trim().toLowerCase();
  if (localHfState.acceleratorSaving || localHfState.serverStarting) return;
  var curSettings = getSettingsFromState(localHfState.data);
  if (curSettings.liteRtBackend === nextMode) return;
  var srvNow = getServerInfo(localHfState.data);
  var npuInfo = getNpuInfo(localHfState.data);
  if (localHfState.settingsDraft) {
    localHfState.settingsDraft.liteRtBackend = nextMode;
  }
  localHfState.acceleratorSaving = true;
  var payload = {
    liteRtBackend: nextMode,
    autoRestart: Boolean(srvNow.running && srvNow.engine === 'litert-lm' && srvNow.activeModelId)
  };
  var res = callLocalBridge('saveLocalLlmSettings', JSON.stringify(payload));
  localHfState.acceleratorSaving = false;
  var parsedRes = parseJsonSafe(res.value);
  if (!res.available) {
    setLocalStatus('err', 'Native Android bridge unavailable.');
  } else if (res.error) {
    setLocalStatus('err', 'Failed to switch LiteRT accelerator: ' + res.error);
  } else if (parsedRes && parsedRes.ok === false) {
    setLocalStatus('err', 'Failed to switch LiteRT accelerator: ' + String(parsedRes.error || 'Unknown error'));
  } else {
    if (localHfState.data && localHfState.data.settings && typeof localHfState.data.settings === 'object') {
      localHfState.data.settings.liteRtBackend = nextMode;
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
      setLocalStatus('ok', 'Switching LiteRT-LM to ' + formatBackendLabel(nextMode, npuInfo) + '...');
      scheduleServerStartWatchdog(rModelId);
      notifyLocalModelCatalogChanged();
      rerenderLocalHf();
      return;
    }
    setLocalStatus('ok', 'LiteRT-LM accelerator set to ' + formatBackendLabel(nextMode, npuInfo) + '.');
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

function renderDesktopRemoteEngineSection(body, data) {
  var card = document.createElement('div');
  card.className = 'agy-ai-section agy-hf-card';
  card.setAttribute('data-testid', 'agy-remote-localai-engine');

  var dev = getDeviceInfo(data);
  var rt = getRuntimeInfo(data);
  var gpu = getDesktopGpuInfo(data);
  var srv = getServerInfo(data);
  var curSettings = getSettingsFromState(data);
  var runtimeInstalled = rt.installed;
  var rtInstalling = Boolean(rt.installing || localHfState.runtimeInstalling);
  var isStarting = localHfState.serverStarting || srv.state === 'starting';
  var serverStatus = isStarting ? 'starting' : srv.state;
  var srvRunning = serverStatus === 'running';

  var head = document.createElement('div');
  head.className = 'agy-hf-card-head';
  var title = document.createElement('div');
  title.className = 'agy-ai-label';
  var hostLabel = typeof getRemoteTargetName === 'function' ? getRemoteTargetName() : 'Desktop';
  title.textContent = 'Desktop Local AI (' + hostLabel + ')';
  head.appendChild(title);

  if (rtInstalling) {
    head.appendChild(createHfBadge('Installing...', 'tight'));
  } else if (runtimeInstalled) {
    var sLbl = 'Stopped';
    var sCls = 'muted';
    if (srvRunning) { sLbl = 'Running'; sCls = 'fit'; }
    else if (serverStatus === 'starting') { sLbl = 'Starting...'; sCls = 'tight'; }
    else if (serverStatus === 'error') { sLbl = 'Error'; sCls = 'too-large'; }
    head.appendChild(createHfBadge(sLbl, sCls));
  } else {
    head.appendChild(createHfBadge('Not Installed', 'tight'));
  }
  card.appendChild(head);

  // GPU & Runtime Badges
  var gpuRow = document.createElement('div');
  gpuRow.className = 'agy-hf-desktop-gpu-row';
  gpuRow.setAttribute('data-testid', 'agy-remote-localai-gpu');
  var gpuNameEl = document.createElement('span');
  gpuNameEl.className = 'agy-hf-desktop-gpu-name';
  gpuNameEl.textContent = gpu.name;
  gpuRow.appendChild(gpuNameEl);

  var gpuPills = document.createElement('div');
  gpuPills.className = 'agy-hf-pills';
  if (gpu.cuda) {
    gpuPills.appendChild(createHfBadge(gpu.driverVersion ? ('CUDA · Driver ' + gpu.driverVersion) : 'CUDA Ready', 'fit'));
  } else if (gpu.vulkan && gpu.detected) {
    gpuPills.appendChild(createHfBadge('Vulkan GPU', 'accent'));
  } else {
    gpuPills.appendChild(createHfBadge('CPU Mode', 'muted'));
  }
  if (runtimeInstalled) {
    var verTag = 'llama.cpp';
    if (gpu.llamaBackend) verTag += ' ' + gpu.llamaBackend.toUpperCase();
    if (gpu.llamaVersion) verTag += ' · ' + gpu.llamaVersion;
    gpuPills.appendChild(createHfBadge(verTag, 'accent'));
  }
  if (srvRunning && srv.activeDevice) {
    gpuPills.appendChild(createHfBadge('Offloaded: ' + srv.activeDevice, 'fit'));
  }
  gpuRow.appendChild(gpuPills);
  card.appendChild(gpuRow);

  // Live VRAM & RAM/Storage telemetry
  var metrics = document.createElement('div');
  metrics.className = 'agy-hf-metrics';

  if (gpu.vramTotalMb > 0) {
    var vramPct = Math.max(0, Math.min(100, Math.round((gpu.vramUsedMb / gpu.vramTotalMb) * 100)));
    var vRow = document.createElement('div');
    vRow.className = 'agy-hf-metric-row';
    var vLeft = document.createElement('span');
    vLeft.className = 'agy-ai-hint';
    vLeft.textContent = gpu.vramFreeMb > 0
      ? ('GPU VRAM (Free / Total): ' + formatGb(gpu.vramFreeMb) + ' / ' + formatGb(gpu.vramTotalMb))
      : ('GPU VRAM Total: ' + formatGb(gpu.vramTotalMb));
    var vRight = document.createElement('span');
    vRight.className = 'agy-ai-hint';
    vRight.textContent = gpu.vramUsedMb > 0 ? (formatGb(gpu.vramUsedMb) + ' used (' + vramPct + '%)') : '';
    vRow.appendChild(vLeft);
    vRow.appendChild(vRight);
    metrics.appendChild(vRow);

    var vTrack = document.createElement('div');
    vTrack.className = 'agy-hf-progress-track';
    var vFill = document.createElement('div');
    vFill.className = 'agy-hf-vram-fill' + (vramPct >= 90 ? ' high' : (vramPct >= 75 ? ' warn' : ''));
    vFill.style.width = vramPct + '%';
    vTrack.appendChild(vFill);
    metrics.appendChild(vTrack);
  }

  if (dev.totalRamMb > 0) {
    var ramRow = document.createElement('div');
    ramRow.className = 'agy-hf-metric-row';
    var ramLbl = document.createElement('span');
    ramLbl.className = 'agy-ai-hint';
    ramLbl.textContent = 'Desktop RAM (Avail / Total): ' + formatGb(dev.availRamMb) + ' / ' + formatGb(dev.totalRamMb);
    ramRow.appendChild(ramLbl);
    metrics.appendChild(ramRow);
  }
  if (dev.freeStorageMb > 0) {
    var stHint = document.createElement('div');
    stHint.className = 'agy-ai-hint';
    stHint.textContent = 'Desktop Free Storage: ' + formatGb(dev.freeStorageMb);
    metrics.appendChild(stHint);
  }
  card.appendChild(metrics);

  // Active model / server status bar + Stop Server
  if (runtimeInstalled && (srvRunning || isStarting || serverStatus === 'error' || srv.activeModelId)) {
    var topId = isStarting ? String(localHfState.startingModelId || srv.activeModelId || '') : srv.activeModelId;
    var topLbl = isStarting ? (resolveModelDisplayName(data, topId) || topId) : (srv.activeModelName || topId);
    var activeBar = document.createElement('div');
    activeBar.className = 'agy-hf-server-meta';
    var topTxt = document.createElement('span');
    topTxt.className = 'agy-ai-hint';
    if (isStarting) {
      topTxt.textContent = 'Starting on Desktop: ' + (topLbl || 'local model') + '...';
    } else if (srvRunning && topId) {
      var beTag = srv.loadedBackend ? (' · ' + srv.loadedBackend.toUpperCase()) : '';
      topTxt.textContent = 'Active: ' + topLbl + (srv.activeContextSize > 0 ? (' · ctx ' + srv.activeContextSize) : '') + beTag;
    } else if (serverStatus === 'error' && srv.lastError) {
      topTxt.textContent = 'Last Error: ' + srv.lastError;
    } else if (topId) {
      topTxt.textContent = 'Selected: ' + topLbl + (srv.activeContextSize > 0 ? (' · ctx ' + srv.activeContextSize) : '');
    } else {
      topTxt.textContent = 'No model currently loaded on Desktop.';
    }
    activeBar.appendChild(topTxt);

    if (srvRunning || isStarting) {
      var stopBtn = document.createElement('button');
      stopBtn.type = 'button';
      stopBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      stopBtn.setAttribute('data-agy-hf-stop-server', '1');
      stopBtn.disabled = localHfState.serverStopping;
      stopBtn.textContent = localHfState.serverStopping ? 'Stopping...' : 'Stop Server';
      stopBtn.addEventListener('click', function () {
        if (localHfState.serverStopping) return;
        localHfState.serverStopping = true;
        rerenderLocalHf();
        invokeRemoteDesktopLocalAi('stopRuntime', {}, 15000).then(function (res) {
          if (!res || res.ok === false) {
            localHfState.serverStopping = false;
            setLocalStatus('err', String((res && res.error) || 'Failed to stop Desktop server.'));
            rerenderLocalHf();
            return;
          }
          setLocalStatus('ok', 'Stopping Desktop llama.cpp server...');
          applyRemoteLocalAiEnvelope(res, false);
          syncRemoteLocalAiPolling();
        }, function (err) {
          localHfState.serverStopping = false;
          setLocalStatus('err', String(err && err.message ? err.message : err));
          rerenderLocalHf();
        });
      });
      activeBar.appendChild(stopBtn);
    }
    card.appendChild(activeBar);
  }

  // Desktop Accelerator selector (CUDA / Vulkan / CPU)
  var accelBlock = document.createElement('div');
  accelBlock.className = 'agy-hf-accel-block';
  accelBlock.setAttribute('data-agy-hf-accel-selector', '1');
  var accelLbl = document.createElement('div');
  accelLbl.className = 'agy-ai-hint';
  accelLbl.textContent = 'Desktop Compute Accelerator';
  accelBlock.appendChild(accelLbl);

  var accelChoices = [];
  if (gpu.cuda) accelChoices.push({ value: 'cuda', name: 'CUDA', sub: 'NVIDIA GPU' });
  if (gpu.vulkan && gpu.detected) accelChoices.push({ value: 'vulkan', name: 'Vulkan', sub: 'GPU' });
  accelChoices.push({ value: 'cpu', name: 'CPU', sub: 'Desktop x64' });

  var curBackend = String(curSettings.backend || gpu.recommendedBackend || 'cpu').toLowerCase();
  var accelGrid = document.createElement('div');
  accelGrid.className = accelChoices.length === 3 ? 'agy-hf-accel-grid-3' : 'agy-hf-accel-grid';
  if (accelChoices.length < 3) {
    accelGrid.style.gridTemplateColumns = 'repeat(' + accelChoices.length + ', minmax(0, 1fr))';
  }
  accelChoices.forEach(function (opt) {
    var isSel = curBackend === opt.value;
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-hf-accel-btn' + (isSel ? ' active' : '');
    btn.setAttribute('data-agy-hf-accel', opt.value);
    btn.setAttribute('aria-pressed', isSel ? 'true' : 'false');
    btn.disabled = localHfState.acceleratorSaving || isStarting;
    var nEl = document.createElement('span');
    nEl.className = 'agy-hf-accel-name';
    nEl.textContent = opt.name;
    btn.appendChild(nEl);
    var sEl = document.createElement('span');
    sEl.className = 'agy-hf-accel-sub';
    sEl.textContent = opt.sub;
    btn.appendChild(sEl);
    btn.addEventListener('click', function () {
      applyDesktopQuickSetting({ backend: opt.value }, 'Desktop accelerator set to ' + opt.name);
    });
    accelGrid.appendChild(btn);
  });
  accelBlock.appendChild(accelGrid);
  card.appendChild(accelBlock);

  // GPU Offload Layers quick selector when Desktop has CUDA or Vulkan GPU
  if (gpu.cuda || (gpu.vulkan && gpu.detected)) {
    var nglBlock = document.createElement('div');
    nglBlock.className = 'agy-hf-accel-block';
    var nglLbl = document.createElement('div');
    nglLbl.className = 'agy-ai-hint';
    nglLbl.textContent = 'GPU Offload Layers (-ngl)';
    nglBlock.appendChild(nglLbl);

    var nglGrid = document.createElement('div');
    nglGrid.className = 'agy-hf-accel-grid';
    var curNgl = Number(curSettings.gpuLayers !== undefined ? curSettings.gpuLayers : -1);
    [
      { val: -1, name: 'Auto', sub: 'Smart VRAM' },
      { val: 99, name: 'Full GPU', sub: 'All layers' },
      { val: 20, name: 'Partial', sub: '20 layers' },
      { val: 0, name: 'CPU Only', sub: '0 layers' }
    ].forEach(function (opt) {
      var isAct = curNgl === opt.val || (opt.val === 99 && curNgl >= 64);
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'agy-hf-accel-btn' + (isAct ? ' active' : '');
      b.setAttribute('data-agy-hf-ngl', String(opt.val));
      b.disabled = localHfState.acceleratorSaving || isStarting;
      var nEl = document.createElement('span');
      nEl.className = 'agy-hf-accel-name';
      nEl.textContent = opt.name;
      b.appendChild(nEl);
      var sEl = document.createElement('span');
      sEl.className = 'agy-hf-accel-sub';
      sEl.textContent = opt.sub;
      b.appendChild(sEl);
      b.addEventListener('click', function () {
        applyDesktopQuickSetting({ gpuLayers: opt.val }, 'Desktop GPU offload set to ' + opt.name);
      });
      nglGrid.appendChild(b);
    });
    nglBlock.appendChild(nglGrid);
    card.appendChild(nglBlock);
  }

  // Runtime Install / Update + Flash Attention row
  var rtActions = document.createElement('div');
  rtActions.className = 'agy-ai-row';
  var targetInstallBe = gpu.cuda ? 'cuda' : ((gpu.vulkan && gpu.detected) ? 'vulkan' : 'cpu');
  var instBtn = document.createElement('button');
  instBtn.type = 'button';
  instBtn.className = 'agy-ai-btn' + (runtimeInstalled ? ' agy-ai-btn-sm' : ' agy-ai-btn-primary');
  instBtn.setAttribute('data-agy-hf-install-runtime', '1');
  instBtn.disabled = rtInstalling;
  instBtn.textContent = rtInstalling
    ? ('Installing llama.cpp (' + targetInstallBe.toUpperCase() + ')...')
    : ((runtimeInstalled ? 'Update / Reinstall llama.cpp (' : 'Install llama.cpp (') + targetInstallBe.toUpperCase() + ')');
  instBtn.addEventListener('click', function () {
    triggerRuntimeInstall(targetInstallBe, runtimeInstalled);
  });
  rtActions.appendChild(instBtn);

  if (gpu.cuda || (gpu.vulkan && gpu.detected)) {
    var faBtn = document.createElement('button');
    faBtn.type = 'button';
    faBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (curSettings.flashAttn ? ' agy-ai-btn-primary' : '');
    faBtn.setAttribute('data-agy-hf-flash-attn', '1');
    faBtn.disabled = localHfState.acceleratorSaving || isStarting;
    faBtn.textContent = 'Flash Attn: ' + (curSettings.flashAttn ? 'On' : 'Off');
    faBtn.addEventListener('click', function () {
      applyDesktopQuickSetting({ flashAttn: !curSettings.flashAttn }, 'Flash Attention ' + (!curSettings.flashAttn ? 'enabled' : 'disabled'));
    });
    rtActions.appendChild(faBtn);
  }
  card.appendChild(rtActions);

  // Live Runtime Install Progress Bar
  if (rtInstalling && localHfState.installPercent >= 0) {
    var pct = Math.max(0, Math.min(100, Math.round(localHfState.installPercent)));
    var pRow = document.createElement('div');
    pRow.className = 'agy-hf-metric-row';
    var pL = document.createElement('span');
    pL.className = 'agy-ai-hint';
    pL.textContent = localHfState.installMeta || localHfState.runtimeStatusMsg || 'Downloading llama.cpp...';
    var pR = document.createElement('span');
    pR.className = 'agy-ai-hint';
    pR.textContent = pct + '%';
    pRow.appendChild(pL);
    pRow.appendChild(pR);
    card.appendChild(pRow);

    var pTrack = document.createElement('div');
    pTrack.className = 'agy-hf-progress-track';
    var pFill = document.createElement('div');
    pFill.className = 'agy-hf-progress-fill';
    pFill.style.width = pct + '%';
    pTrack.appendChild(pFill);
    card.appendChild(pTrack);
  }
  if (localHfState.runtimeStatusMsg) {
    var rSt = document.createElement('div');
    rSt.className = 'agy-ai-status ' + (localHfState.runtimeStatusErr ? 'err' : 'ok');
    rSt.setAttribute('data-agy-hf-install-status', '1');
    rSt.textContent = localHfState.runtimeStatusMsg;
    card.appendChild(rSt);
  }

  var recentLog = (data && data.recentLog)
    ? String(data.recentLog)
    : (data && data.server && data.server.recentLog ? String(data.server.recentLog) : '');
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

  body.appendChild(card);
}

function triggerStopServerAction() {
  if (localHfState.serverStopping) return;
  if (isRemoteLocalAiMode()) {
    localHfState.serverStopping = true;
    localHfState.serverStarting = false;
    localHfState.startingModelId = '';
    clearServerStartTimer();
    setLocalStatus('ok', 'Stopping Desktop llama.cpp server...');
    rerenderLocalHf();
    invokeRemoteDesktopLocalAi('stopRuntime', {}, 15000).then(function (res) {
      localHfState.serverStopping = false;
      if (!res || res.ok === false) {
        setLocalStatus('err', String((res && res.error) || 'Failed to stop Desktop llama.cpp server.'));
        rerenderLocalHf();
        return;
      }
      setLocalStatus('ok', 'Desktop llama.cpp server stopped.');
      notifyRemoteLocalCatalogRefresh();
      applyRemoteLocalAiEnvelope(res, false);
    }, function (err) {
      localHfState.serverStopping = false;
      setLocalStatus('err', String(err && err.message ? err.message : err));
      rerenderLocalHf();
    });
    return;
  }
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
}

function triggerStartLocalModel(m, opts) {
  if (!m) return;
  var id = String(m.id || m.modelId || '');
  if (!id || localHfState.serverStarting) return;
  var displayName = String(m.displayName || m.name || m.filename || id);
  if (isRemoteLocalAiMode()) {
    localHfState.serverStarting = true;
    localHfState.serverStopping = false;
    localHfState.restartRequired = false;
    localHfState.startingModelId = id;
    applyServerStatusSnapshot({ state: 'starting', running: false, loadedModelId: id }, id);
    setLocalStatus('ok', (opts && opts.isReload ? 'Reloading ' : 'Starting ') + displayName + ' on Desktop...');
    rerenderLocalHf();
    var startParams = { modelId: id };
    if (opts && opts.runtimeMode) startParams.runtimeMode = String(opts.runtimeMode);
    if (opts && opts.ctxOverride > 0) startParams.ctxOverride = Number(opts.ctxOverride);
    invokeRemoteDesktopLocalAi('startModel', startParams, 20000).then(function (res) {
      if (!res || res.ok === false) {
        localHfState.serverStarting = false;
        localHfState.startingModelId = '';
        setLocalStatus('err', String((res && res.error) || 'Failed to start Desktop model server.'));
        rerenderLocalHf();
        return;
      }
      if (res.data && res.data.alreadyRunning) {
        localHfState.serverStarting = false;
        localHfState.startingModelId = '';
        setLocalStatus('ok', displayName + ' is already running on Desktop.');
      }
      applyRemoteLocalAiEnvelope(res, false);
      syncRemoteLocalAiPolling();
    }, function (err) {
      localHfState.serverStarting = false;
      localHfState.startingModelId = '';
      setLocalStatus('err', String(err && err.message ? err.message : err));
      rerenderLocalHf();
    });
    return;
  }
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
      applyServerStatusSnapshot({ state: 'starting', running: false, loadedModelId: targetId }, targetId);
      setLocalStatus('ok', (opts && opts.isReload ? 'Reloading ' : 'Starting ') + displayName + '...');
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
      setLocalStatus('ok', displayName + ' is already running.');
      notifyLocalModelCatalogChanged();
      fetchLocalLlmState(false);
      return;
    }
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
  setLocalStatus('ok', 'Loading ' + displayName + '...');
  fetchLocalLlmState(false);
}

function triggerDeleteLocalModel(m) {
  if (!m) return;
  var id = String(m.id || m.modelId || '');
  if (!id || localHfState.deletingModels[id]) return;
  var displayName = String(m.displayName || m.name || m.filename || id);
  var modelIsExternal = isExternalLinkedModel(m);
  localHfState.deletingModels[id] = true;
  if (isRemoteLocalAiMode()) {
    rerenderLocalHf();
    invokeRemoteDesktopLocalAi('deleteModel', { modelId: id }, 20000).then(function (res) {
      delete localHfState.deletingModels[id];
      if (!res || res.ok === false) {
        setLocalStatus('err', String((res && res.error) || 'Failed to delete model on Desktop.'));
        rerenderLocalHf();
        return;
      }
      var preserved = Boolean(res.data && res.data.preservedExternalFile);
      setLocalStatus(
        'ok',
        preserved
          ? ('Removed ' + displayName + ' from Desktop Paragrav (original file preserved).')
          : ('Deleted ' + displayName + ' on Desktop.')
      );
      notifyRemoteLocalCatalogRefresh();
      applyRemoteLocalAiEnvelope(res, false);
    }, function (err) {
      delete localHfState.deletingModels[id];
      setLocalStatus('err', String(err && err.message ? err.message : err));
      rerenderLocalHf();
    });
    return;
  }
  var r = callLocalBridge('deleteLocalLlmModel', id);
  var delParsed = parseJsonSafe(r.value);
  if (!r.available) {
    delete localHfState.deletingModels[id];
    setLocalStatus('err', 'Native Android bridge unavailable.');
    rerenderLocalHf();
  } else if (r.error) {
    delete localHfState.deletingModels[id];
    setLocalStatus('err', 'Failed to remove model: ' + r.error);
    rerenderLocalHf();
  } else if (r.value === false || (delParsed && delParsed.ok === false)) {
    delete localHfState.deletingModels[id];
    setLocalStatus('err', String((delParsed && delParsed.error) || ('Failed to remove ' + displayName + '.')));
    rerenderLocalHf();
  } else if (delParsed && delParsed.deleting === true) {
    setLocalStatus('ok', (modelIsExternal ? 'Removing ' : 'Deleting ') + displayName + '...');
    rerenderLocalHf();
  } else {
    delete localHfState.deletingModels[id];
    if (localHfState.startingModelId === id) {
      localHfState.serverStarting = false;
      localHfState.startingModelId = '';
      clearServerStartTimer();
    }
    setLocalStatus(
      'ok',
      modelIsExternal
        ? ('Removed ' + displayName + ' from Paragrav (original file preserved).')
        : ('Deleted ' + displayName + '.')
    );
    notifyLocalModelCatalogChanged();
    fetchLocalLlmState(false);
  }
}

function openQuickContextSheet(data) {
  var base = getSettingsFromState(data);
  var curCtx = Number(base.contextSize || 8192);
  var srvNow = getServerInfo(data);
  var options = [
    { value: '4096', label: '4096 tokens', sub: 'Saves RAM · Best for <= 1 GB models' },
    { value: '8192', label: '8192 tokens', sub: 'Balanced default for most devices' },
    { value: '16384', label: '16384 tokens', sub: 'Larger context · Higher RAM usage' },
    { value: '32768', label: '32768 tokens', sub: 'High RAM usage · Use with q4_0 KV cache' }
  ];
  if (!options.some(function (o) { return Number(o.value) === curCtx; })) {
    options.unshift({ value: String(curCtx), label: String(curCtx) + ' tokens', sub: 'Current setting' });
  }
  openOptionSheet({
    title: 'Context Length',
    subtitle: 'Maximum token context allocated by local server',
    value: String(curCtx),
    groups: [{ items: options }],
    onSelect: function (val) {
      var nextCtx = Number(val);
      if (!isFinite(nextCtx) || nextCtx <= 0 || nextCtx === curCtx) return;
      var payload = {
        contextSize: nextCtx,
        kvCacheQuant: String(base.kvCacheQuant || 'q8_0'),
        backend: String(base.backend || 'cpu'),
        liteRtBackend: String(base.liteRtBackend || 'npu'),
        idleTimeoutSec: Number(base.idleTimeoutSec || 0),
        compactLocalPrompt: Boolean(base.compactLocalPrompt),
        reasoningBudget: Number(base.reasoningBudget !== undefined ? base.reasoningBudget : 0),
        maxLocalTools: Number(base.maxLocalTools || 24),
        autoRestart: Boolean(srvNow.running && srvNow.activeModelId)
      };
      var res = callLocalBridge('saveLocalLlmSettings', JSON.stringify(payload));
      var parsedRes = parseJsonSafe(res.value);
      if (!res.available) {
        setLocalStatus('err', 'Native Android bridge unavailable.');
        rerenderLocalHf();
      } else if (res.error) {
        setLocalStatus('err', 'Failed to save context length: ' + res.error);
        rerenderLocalHf();
      } else if (parsedRes && parsedRes.ok === false) {
        setLocalStatus('err', 'Failed to save context length: ' + String(parsedRes.error || 'Unknown error'));
        rerenderLocalHf();
      } else {
        if (localHfState.data && localHfState.data.settings && typeof localHfState.data.settings === 'object') {
          localHfState.data.settings.contextSize = nextCtx;
        }
        if (localHfState.settingsDraft) {
          localHfState.settingsDraft.contextSize = nextCtx;
        }
        if (parsedRes && (parsedRes.restarting === true || parsedRes.starting === true)) {
          var rModelId = String(parsedRes.modelId || srvNow.activeModelId || '');
          localHfState.serverStarting = true;
          localHfState.restartRequired = false;
          localHfState.startingModelId = rModelId;
          applyServerStatusSnapshot({ state: 'starting', running: false, loadedModelId: rModelId }, rModelId);
          setLocalStatus('ok', 'Context set to ' + nextCtx + ' tokens. Restarting server...');
          scheduleServerStartWatchdog(rModelId);
        } else if (parsedRes && parsedRes.restartRequired === true) {
          localHfState.restartRequired = true;
          setLocalStatus('ok', 'Context set to ' + nextCtx + ' tokens. Tap Reload on the active model to apply.');
        } else {
          localHfState.restartRequired = false;
          setLocalStatus('ok', 'Context length set to ' + nextCtx + ' tokens.');
        }
        notifyLocalModelCatalogChanged();
        fetchLocalLlmState(false);
      }
    }
  });
}

function openQuickBackendSheet(data) {
  var rt = getRuntimeInfo(data);
  var liteRt = rt.litert || getLiteRtInfo(data);
  var npuInfo = rt.npu || getNpuInfo(data);
  var curSettings = getSettingsFromState(data);
  var baseVal = String(curSettings.backend || localHfState.selectedBackend || 'cpu').toLowerCase();
  if (!rt.installed && !liteRt.installed && !isDesktopTargetMode()) {
    switchLocalSubTab('engines');
    return;
  }
  var groups = [];
  var curVal = baseVal;
  if (isDesktopTargetMode()) {
    var gpu = getDesktopGpuInfo(data);
    var deskItems = buildBackendPickerItems(rt.availableBackends, npuInfo, {
      isDesktop: true,
      hasCuda: gpu.cuda,
      hasVulkan: gpu.vulkan && gpu.detected
    }).map(function (it) {
      return { value: 'llama:' + it.value, label: it.label, sub: it.sub };
    });
    curVal = 'llama:' + baseVal;
    openOptionSheet({
      title: 'Active Backend',
      subtitle: 'Desktop llama.cpp compute accelerator',
      value: curVal,
      groups: [{ label: 'llama.cpp (.gguf)', items: deskItems }],
      onSelect: function (val) {
        var s = String(val || '');
        if (s.indexOf('llama:') === 0) {
          selectLocalAccelerator(s.slice(6));
        }
      }
    });
    return;
  }
  if (liteRt.installed) {
    var lrVal = String(curSettings.liteRtBackend || 'npu').toLowerCase();
    if (!rt.installed) curVal = 'litert:' + lrVal;
    groups.push({
      label: 'LiteRT-LM (.litertlm / .litert)',
      items: [
        { value: 'litert:npu', label: formatBackendLabel('npu', npuInfo) + ' (Auto Fallback)', sub: liteRt.npuReady ? (npuInfo.name + ' NPU ready') : 'Tries device NPU first, then GPU/CPU' },
        { value: 'litert:gpu', label: 'GPU (LiteRT)', sub: 'Mobile GPU acceleration with CPU fallback' },
        { value: 'litert:cpu', label: 'CPU (ARM64)', sub: 'Maximum compatibility' }
      ]
    });
  }
  if (rt.installed) {
    var llamaItems = buildBackendPickerItems(rt.availableBackends, npuInfo).map(function (it) {
      return { value: 'llama:' + it.value, label: it.label, sub: it.sub };
    });
    groups.push({
      label: 'llama.cpp (.gguf)',
      items: llamaItems
    });
  }
  if (groups.length === 2) {
    curVal = 'litert:' + String(curSettings.liteRtBackend || 'npu').toLowerCase();
  } else if (rt.installed && !liteRt.installed) {
    curVal = 'llama:' + baseVal;
  }
  openOptionSheet({
    title: 'Active Backend',
    subtitle: 'Quick compute accelerator selection',
    value: curVal,
    groups: groups,
    onSelect: function (val) {
      var s = String(val || '');
      if (s.indexOf('litert:') === 0) {
        selectLiteRtAccelerator(s.slice(7));
      } else if (s.indexOf('llama:') === 0) {
        selectLocalAccelerator(s.slice(6));
      }
    }
  });
}

function openLocalModelActionsSheet(m, opts) {
  if (!m) return;
  var id = String(m.id || m.modelId || '');
  if (!id) return;
  var isLoaded = Boolean(opts && opts.isLoaded);
  var isStarting = Boolean(opts && opts.isStarting);
  var modelIsExternal = isExternalLinkedModel(m);
  var items = [];
  if (isLoaded && !isStarting) {
    items.push({
      value: 'reload',
      label: 'Reload with Current Settings',
      sub: 'Restart server using active backend and context'
    });
  }
  if (modelIsExternal && (m.externalPath || m.filePath)) {
    items.push({
      value: 'noop-path',
      label: 'Linked File Path',
      sub: String(m.externalPath || m.filePath),
      disabled: true
    });
  }
  items.push({
    value: 'delete',
    label: localHfState.deletingModels[id]
      ? (modelIsExternal ? 'Removing...' : 'Deleting...')
      : (modelIsExternal ? 'Remove From List' : 'Delete Model'),
    sub: modelIsExternal ? 'Keeps original file in internal storage' : 'Deletes downloaded model file',
    disabled: Boolean(localHfState.deletingModels[id])
  });
  openOptionSheet({
    title: resolveModelDisplayName(localHfState.data, id) || id,
    subtitle: 'Model actions',
    value: '',
    groups: [{ items: items }],
    onSelect: function (val) {
      if (val === 'reload') {
        var curSet = getSettingsFromState(localHfState.data);
        var modelFormat = resolveModelFormatId(m);
        var modelIsLiteRt = isLiteRtModelFormat(modelFormat);
        triggerStartLocalModel(m, {
          isReload: true,
          runtimeMode: modelIsLiteRt ? curSet.liteRtBackend : curSet.backend,
          ctxOverride: curSet.contextSize
        });
      } else if (val === 'delete') {
        triggerDeleteLocalModel(m);
      }
    }
  });
}

function confirmAndDownloadModel(spec, compat) {
  if (!spec) return;
  if (compat && compat.cls === 'too-large') {
    var title = String(spec.displayName || spec.filename || spec.repoId || 'model');
    openOptionSheet({
      title: 'Download Anyway?',
      subtitle: title + ' may exceed available device RAM and could run slowly or fail to load.',
      value: '',
      groups: [{
        items: [
          {
            value: 'download',
            label: 'Download Anyway',
            sub: (Number(spec.sizeMb) > 0 ? (formatMb(Number(spec.sizeMb), false) + ' · ') : '') + 'Not recommended for this device'
          },
          {
            value: 'cancel',
            label: 'Cancel',
            sub: 'Choose a smaller model instead'
          }
        ]
      }],
      onSelect: function (val) {
        if (val === 'download') {
          triggerDownload(spec);
        }
      }
    });
    return;
  }
  triggerDownload(spec);
}

function renderEngineSection(body, data) {
  if (isRemoteLocalAiMode()) {
    renderDesktopRemoteEngineSection(body, data);
    return;
  }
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
  var liteRt = rt.litert || getLiteRtInfo(data);
  var srv = getServerInfo(data);
  var runtimeInstalled = rt.installed;
  var anyRuntimeInstalled = runtimeInstalled || liteRt.installed;
  var isStarting = localHfState.serverStarting || srv.state === 'starting';
  var serverStatus = isStarting ? 'starting' : srv.state;

  if (anyRuntimeInstalled) {
    var statusLabel = 'Stopped';
    var statusCls = 'muted';
    if (serverStatus === 'running') {
      statusLabel = srv.engine === 'litert-lm' ? 'Running · LiteRT' : 'Running';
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
  if (liteRt.npuReady) {
    npuRow.appendChild(createHfBadge('LiteRT NPU Ready', 'fit'));
  } else if (npuInfo.nativeSupported) {
    npuRow.appendChild(createHfBadge(npuInfo.deviceId ? ('Native · ' + npuInfo.deviceId) : 'Native Ready', 'fit'));
  } else if (npuInfo.hardwareDetected) {
    npuRow.appendChild(createHfBadge('Detected', (activePrefBackend === 'npu' || curSettings.liteRtBackend === 'npu') ? 'accent' : 'muted'));
  } else {
    npuRow.appendChild(createHfBadge('Unavailable', 'muted'));
  }
  metrics.appendChild(npuRow);
  card.appendChild(metrics);

  // Active running/starting model bar (works for BOTH LiteRT-LM and llama.cpp even if only one runtime is installed)
  if (anyRuntimeInstalled && (serverStatus === 'running' || serverStatus === 'starting' || serverStatus === 'error' || srv.activeModelId)) {
    var topModelId = isStarting
      ? String(localHfState.startingModelId || srv.activeModelId || '')
      : srv.activeModelId;
    var topModelLabel = isStarting
      ? (resolveModelDisplayName(data, topModelId) || topModelId)
      : (srv.activeModelName || topModelId);
    var topCtx = srv.activeContextSize;
    var activeBar = document.createElement('div');
    activeBar.className = 'agy-hf-server-meta';
    var topTxt = document.createElement('span');
    topTxt.className = 'agy-ai-hint';
    if (isStarting) {
      topTxt.textContent = 'Starting: ' + (topModelLabel || 'local model') + '...';
    } else if (srv.running && topModelId) {
      var engTag = srv.engine === 'litert-lm' ? ' · LiteRT-LM' : (srv.engine === 'llama.cpp' ? ' · llama.cpp' : '');
      var topBackendTag = '';
      if (srv.npuActive) {
        topBackendTag = ' · NPU (' + (srv.activeDevice || srv.npuName || npuInfo.name || 'NPU') + ')';
      } else if (srv.loadedBackend) {
        topBackendTag = ' · ' + srv.loadedBackend.toUpperCase();
      }
      topTxt.textContent = 'Active Model: ' + topModelLabel
        + engTag
        + (topCtx > 0 ? (' · ctx ' + topCtx) : '')
        + topBackendTag;
    } else if (serverStatus === 'error' && srv.lastError) {
      topTxt.textContent = 'Last Error: ' + srv.lastError;
    } else if (topModelId) {
      topTxt.textContent = 'Selected Model: ' + topModelLabel + (topCtx > 0 ? (' · ctx ' + topCtx) : '');
    } else {
      topTxt.textContent = 'No model loaded in memory.';
    }
    activeBar.appendChild(topTxt);

    if (serverStatus === 'running' || serverStatus === 'starting') {
      var topStopBtn = document.createElement('button');
      topStopBtn.type = 'button';
      topStopBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      topStopBtn.setAttribute('data-agy-hf-stop-server', '1');
      topStopBtn.disabled = localHfState.serverStopping;
      topStopBtn.textContent = localHfState.serverStopping ? 'Stopping...' : 'Stop Server';
      topStopBtn.addEventListener('click', function () {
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
      activeBar.appendChild(topStopBtn);
    }
    card.appendChild(activeBar);
  }

  // LiteRT-LM NPU Engine Sub-panel (.litertlm / .litert)
  var lrPanel = document.createElement('div');
  lrPanel.className = 'agy-hf-subpanel';
  lrPanel.setAttribute('data-agy-hf-litert-panel', '1');

  var lrHead = document.createElement('div');
  lrHead.className = 'agy-hf-card-head';
  var lrTitle = document.createElement('span');
  lrTitle.className = 'agy-ai-label';
  lrTitle.textContent = 'LiteRT-LM Engine (.litertlm / .litert)';
  lrHead.appendChild(lrTitle);
  if (liteRt.installed) {
    lrHead.appendChild(createHfBadge(liteRt.npuReady ? 'NPU Ready' : ('Ready v' + liteRt.version), 'fit'));
  } else {
    lrHead.appendChild(createHfBadge('Not Installed', 'tight'));
  }
  lrPanel.appendChild(lrHead);

  var lrHint = document.createElement('div');
  lrHint.className = 'agy-ai-hint';
  lrHint.textContent = liteRt.statusMessage;
  lrPanel.appendChild(lrHint);

  if (liteRt.installed) {
    var lrAccelRow = document.createElement('div');
    lrAccelRow.className = 'agy-hf-accel-grid-3';
    lrAccelRow.setAttribute('data-agy-hf-litert-accel', '1');
    var curLrBackend = String(curSettings.liteRtBackend || 'npu').toLowerCase();
    var lrChoices = [
      { value: 'npu', name: 'NPU', sub: liteRt.npuReady ? npuInfo.name : 'Auto Fallback' },
      { value: 'gpu', name: 'GPU', sub: liteRt.gpuReady ? 'LiteRT GPU' : 'Fallback' },
      { value: 'cpu', name: 'CPU', sub: 'ARM64' }
    ];
    lrChoices.forEach(function (opt) {
      var isSel = curLrBackend === opt.value;
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'agy-hf-accel-btn' + (isSel ? ' active' : '');
      b.setAttribute('data-agy-hf-litert-mode', opt.value);
      b.setAttribute('aria-pressed', isSel ? 'true' : 'false');
      b.disabled = localHfState.acceleratorSaving || isStarting;
      var nSpan = document.createElement('span');
      nSpan.className = 'agy-hf-accel-name';
      nSpan.textContent = opt.name;
      b.appendChild(nSpan);
      var sSpan = document.createElement('span');
      sSpan.className = 'agy-hf-accel-sub';
      sSpan.textContent = opt.sub;
      b.appendChild(sSpan);
      b.addEventListener('click', function () {
        selectLiteRtAccelerator(opt.value);
      });
      lrAccelRow.appendChild(b);
    });
    lrPanel.appendChild(lrAccelRow);
  }

  var lrBtnRow = document.createElement('div');
  lrBtnRow.className = 'agy-ai-row';
  var lrInstallBtn = document.createElement('button');
  lrInstallBtn.type = 'button';
  lrInstallBtn.className = 'agy-ai-btn' + (liteRt.installed ? ' agy-ai-btn-sm' : ' agy-ai-btn-primary');
  lrInstallBtn.setAttribute('data-agy-hf-install-litert', '1');
  lrInstallBtn.disabled = liteRt.installing;
  lrInstallBtn.textContent = liteRt.installing
    ? 'Installing LiteRT-LM...'
    : (liteRt.installed ? 'Update / Verify LiteRT-LM' : 'Install LiteRT-LM (NPU)');
  lrInstallBtn.addEventListener('click', function () {
    triggerLiteRtInstall();
  });
  lrBtnRow.appendChild(lrInstallBtn);
  lrPanel.appendChild(lrBtnRow);

  if (localHfState.liteRtStatusMsg) {
    var lrMsg = document.createElement('div');
    lrMsg.className = 'agy-ai-status ' + (localHfState.liteRtStatusErr ? 'err' : 'ok');
    lrMsg.setAttribute('data-agy-hf-litert-status', '1');
    lrMsg.textContent = localHfState.liteRtStatusMsg;
    lrPanel.appendChild(lrMsg);
  }
  if (localHfState.liteRtLog) {
    var lrPre = document.createElement('pre');
    lrPre.className = 'agy-hf-log';
    lrPre.setAttribute('data-agy-hf-litert-log', '1');
    lrPre.textContent = localHfState.liteRtLog;
    lrPanel.appendChild(lrPre);
  }
  card.appendChild(lrPanel);

  if (!runtimeInstalled) {
    var installHint = document.createElement('div');
    installHint.className = 'agy-ai-hint';
    installHint.textContent = 'Install the local llama.cpp runtime engine to run .gguf models offline on-device.';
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
    // Quick Compute Accelerator selector for llama.cpp (CPU / Vulkan / OpenCL / NPU)
    var accelBlock = document.createElement('div');
    accelBlock.className = 'agy-hf-accel-block';
    accelBlock.setAttribute('data-agy-hf-accel-selector', '1');

    var accelHead = document.createElement('div');
    accelHead.className = 'agy-hf-accel-head';
    var accelLabel = document.createElement('span');
    accelLabel.className = 'agy-ai-hint';
    accelLabel.textContent = 'llama.cpp Accelerator (.gguf)';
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

  if (!runtimeInstalled && liteRt.installed) {
    var lrRecentLog = (data && data.recentLog)
      ? String(data.recentLog)
      : (data && data.server && data.server.recentLog ? String(data.server.recentLog) : '');
    if (lrRecentLog.trim()) {
      var lrLogToggle = document.createElement('button');
      lrLogToggle.type = 'button';
      lrLogToggle.className = 'agy-ai-btn agy-ai-btn-sm agy-hf-collapse-btn';
      lrLogToggle.textContent = localHfState.serverLogOpen ? 'Hide Server Log' : 'Show Server Log';
      lrLogToggle.addEventListener('click', function () {
        localHfState.serverLogOpen = !localHfState.serverLogOpen;
        rerenderLocalHf();
      });
      card.appendChild(lrLogToggle);
      if (localHfState.serverLogOpen) {
        var lrLogPre = document.createElement('pre');
        lrLogPre.className = 'agy-hf-log';
        lrLogPre.textContent = lrRecentLog;
        card.appendChild(lrLogPre);
      }
    }
  }

  body.appendChild(card);
}

function renderRecommendedStorageSection(parentCard, data) {
  var dev = getDeviceInfo(data);
  var isRemoteLocal = isRemoteLocalAiMode();
  var storageActions = document.createElement('div');
  storageActions.className = 'agy-hf-storage-actions';

  if (!isRemoteLocal) {
    var openFileBtn = document.createElement('button');
    openFileBtn.type = 'button';
    openFileBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
    openFileBtn.setAttribute('data-agy-hf-open-storage', '1');
    openFileBtn.disabled = localHfState.localImporting;
    openFileBtn.textContent = localHfState.localImporting ? 'Opening...' : 'Open From Storage';
    openFileBtn.title = 'Open an existing .litertlm, .litert, or .gguf file from internal storage (zero-copy when readable)';
    openFileBtn.addEventListener('click', triggerOpenLocalModelPicker);
    storageActions.appendChild(openFileBtn);
  }

  var scanBtn = document.createElement('button');
  scanBtn.type = 'button';
  scanBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (isRemoteLocal ? ' agy-ai-btn-primary' : '');
  scanBtn.setAttribute('data-agy-hf-scan-storage', '1');
  scanBtn.disabled = localHfState.storageScanLoading;
  scanBtn.textContent = localHfState.storageScanLoading
    ? 'Scanning...'
    : (isRemoteLocal
        ? (localHfState.storageScanOpen ? 'Rescan Desktop Disk' : 'Scan Desktop Disk')
        : (localHfState.storageScanOpen ? 'Rescan Storage' : 'Scan Storage'));
  scanBtn.title = isRemoteLocal
    ? 'Scan Desktop folders (Paragrav models, Downloads, Documents, Models, LM Studio) for .gguf files'
    : 'Scan /storage/emulated/0 (Download, Documents, Models, LLM, AI) for local model files';
  scanBtn.addEventListener('click', triggerScanExternalStorage);
  storageActions.appendChild(scanBtn);

  if (isRemoteLocal) {
    var ollamaBtn = document.createElement('button');
    ollamaBtn.type = 'button';
    ollamaBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    ollamaBtn.setAttribute('data-agy-hf-refresh-ollama', '1');
    ollamaBtn.disabled = localHfState.ollamaRefreshing;
    ollamaBtn.textContent = localHfState.ollamaRefreshing ? 'Checking Ollama...' : 'Refresh Ollama';
    ollamaBtn.addEventListener('click', triggerRefreshDesktopOllama);
    storageActions.appendChild(ollamaBtn);
  }

  if (localHfState.storageScanOpen) {
    var hideScanBtn = document.createElement('button');
    hideScanBtn.type = 'button';
    hideScanBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    hideScanBtn.textContent = 'Hide Scan';
    hideScanBtn.addEventListener('click', function () {
      localHfState.storageScanOpen = false;
      rerenderLocalHf();
    });
    storageActions.appendChild(hideScanBtn);
  }
  parentCard.appendChild(storageActions);

  if (localHfState.localImportMsg) {
    var impBanner = document.createElement('div');
    impBanner.className = 'agy-ai-status ok';
    impBanner.textContent = localHfState.localImportMsg;
    parentCard.appendChild(impBanner);
  }

  if (localHfState.storageScanOpen) {
    var scanWrap = document.createElement('div');
    scanWrap.className = 'agy-hf-subpanel';
    scanWrap.setAttribute('data-agy-hf-scan-results', '1');
    if (localHfState.storageScanLoading) {
      var scanLoad = document.createElement('div');
      scanLoad.className = 'agy-ai-hint';
      scanLoad.textContent = 'Scanning internal storage for .litertlm, .litert, and .gguf files...';
      scanWrap.appendChild(scanLoad);
    } else if (localHfState.storageScanError) {
      var scanErr = document.createElement('div');
      scanErr.className = 'agy-ai-status err';
      scanErr.textContent = localHfState.storageScanError;
      scanWrap.appendChild(scanErr);
    } else {
      var scanFiles = Array.isArray(localHfState.storageScanFiles) ? localHfState.storageScanFiles : [];
      if (scanFiles.length === 0) {
        var scanEmpty = document.createElement('div');
        scanEmpty.className = 'agy-ai-hint';
        scanEmpty.textContent = 'No .litertlm, .litert, or .gguf files found in common storage folders. Use Open From Storage to pick any folder.';
        scanWrap.appendChild(scanEmpty);
      } else {
        var scanSummary = document.createElement('div');
        scanSummary.className = 'agy-ai-hint';
        scanSummary.textContent = 'Found ' + scanFiles.length + ' model file' + (scanFiles.length === 1 ? '' : 's') + ' in internal storage (zero-copy link, originals untouched):';
        scanWrap.appendChild(scanSummary);

        scanFiles.forEach(function (sf) {
          if (!sf || !sf.path) return;
          var sRow = document.createElement('div');
          sRow.className = 'agy-hf-file-row';

          var sInfo = document.createElement('div');
          sInfo.className = 'agy-hf-file-info';
          var sName = document.createElement('div');
          sName.className = 'agy-hf-file-name';
          sName.textContent = String(sf.filename || sf.displayName || sf.path);
          sInfo.appendChild(sName);

          var sPathHint = document.createElement('div');
          sPathHint.className = 'agy-hf-path-hint';
          sPathHint.textContent = String(sf.path);
          sInfo.appendChild(sPathHint);

          var sPills = document.createElement('div');
          sPills.className = 'agy-hf-pills';
          var sFmt = resolveModelFormatId(sf);
          sPills.appendChild(createHfBadge(
            sFmt === 'litertlm' ? 'LiteRT-LM' : (sFmt === 'litert' ? 'LiteRT' : 'GGUF'),
            isLiteRtModelFormat(sFmt) ? 'accent' : 'muted'
          ));
          if (sf.targetLabel && sf.targetLabel !== 'CPU / GPU') {
            sPills.appendChild(createHfBadge(String(sf.targetLabel), 'fit'));
          }
          if (sf.sizeMb > 0) {
            sPills.appendChild(createHfBadge(formatMb(sf.sizeMb, false), 'muted'));
          }
          var sCompat = normalizeCompatibility(sf.compatibility, sf.sizeMb, dev.totalRamMb, dev.availRamMb);
          sPills.appendChild(createHfBadge(sCompat.label, sCompat.cls));
          sInfo.appendChild(sPills);
          sRow.appendChild(sInfo);

          var addBtn = document.createElement('button');
          addBtn.type = 'button';
          addBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (sf.alreadyAdded ? '' : ' agy-ai-btn-primary');
          addBtn.setAttribute('data-agy-hf-import-path', String(sf.path));
          addBtn.disabled = Boolean(sf.alreadyAdded || localHfState.importingPaths[sf.path]);
          addBtn.textContent = sf.alreadyAdded ? 'Added' : (localHfState.importingPaths[sf.path] ? 'Adding...' : 'Add');
          addBtn.addEventListener('click', function () {
            triggerImportExternalPath(sf.path, sf.displayName || sf.filename);
          });
          sRow.appendChild(addBtn);
          scanWrap.appendChild(sRow);
        });
      }
    }
    parentCard.appendChild(scanWrap);
  }
}

function renderRecommendedActiveDownloadCards(parentContainer) {
  var dlKeys = Object.keys(localHfState.activeDownloads);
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
      if (isRemoteLocalAiMode()) {
        var targetCancelId = dl._derivedModelId || modelId;
        delete localHfState.activeDownloads[modelId];
        setLocalStatus('ok', 'Cancelling Desktop download...');
        rerenderLocalHf();
        invokeRemoteDesktopLocalAi('cancelDownload', { modelId: targetCancelId }, 15000).then(function (res) {
          applyRemoteLocalAiEnvelope(res, false);
        });
        return;
      }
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

    parentContainer.appendChild(dlCard);
  });
}

function renderDownloadedSection(body, data) {
  var card = document.createElement('div');
  card.className = 'agy-ai-section agy-hf-card';

  var head = document.createElement('div');
  head.className = 'agy-hf-card-head';
  var isRemoteLocal = isRemoteLocalAiMode();
  var title = document.createElement('div');
  title.className = 'agy-ai-label';
  title.textContent = isRemoteLocal ? 'Desktop Models & Ollama' : 'Local Models & Storage';
  head.appendChild(title);
  card.appendChild(head);

  // Open existing .litertlm / .litert / .gguf models directly from internal storage
  var storageActions = document.createElement('div');
  storageActions.className = 'agy-hf-storage-actions';

  if (!isRemoteLocal) {
    var openFileBtn = document.createElement('button');
    openFileBtn.type = 'button';
    openFileBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
    openFileBtn.setAttribute('data-agy-hf-open-storage', '1');
    openFileBtn.disabled = localHfState.localImporting;
    openFileBtn.textContent = localHfState.localImporting ? 'Opening...' : 'Open From Storage';
    openFileBtn.title = 'Open an existing .litertlm, .litert, or .gguf file from internal storage (zero-copy when readable)';
    openFileBtn.addEventListener('click', triggerOpenLocalModelPicker);
    storageActions.appendChild(openFileBtn);
  }

  var scanBtn = document.createElement('button');
  scanBtn.type = 'button';
  scanBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (isRemoteLocal ? ' agy-ai-btn-primary' : '');
  scanBtn.setAttribute('data-agy-hf-scan-storage', '1');
  scanBtn.disabled = localHfState.storageScanLoading;
  scanBtn.textContent = localHfState.storageScanLoading
    ? 'Scanning...'
    : (isRemoteLocal
        ? (localHfState.storageScanOpen ? 'Rescan Desktop Disk' : 'Scan Desktop Disk')
        : (localHfState.storageScanOpen ? 'Rescan Storage' : 'Scan Storage'));
  scanBtn.title = isRemoteLocal
    ? 'Scan Desktop folders (Paragrav models, Downloads, Documents, Models, LM Studio) for .gguf files'
    : 'Scan /storage/emulated/0 (Download, Documents, Models, LLM, AI) for local model files';
  scanBtn.addEventListener('click', triggerScanExternalStorage);
  storageActions.appendChild(scanBtn);

  if (isRemoteLocal) {
    var ollamaBtn = document.createElement('button');
    ollamaBtn.type = 'button';
    ollamaBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    ollamaBtn.setAttribute('data-agy-hf-refresh-ollama', '1');
    ollamaBtn.disabled = localHfState.ollamaRefreshing;
    ollamaBtn.textContent = localHfState.ollamaRefreshing ? 'Checking Ollama...' : 'Refresh Ollama';
    ollamaBtn.addEventListener('click', triggerRefreshDesktopOllama);
    storageActions.appendChild(ollamaBtn);
  }

  if (localHfState.storageScanOpen) {
    var hideScanBtn = document.createElement('button');
    hideScanBtn.type = 'button';
    hideScanBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    hideScanBtn.textContent = 'Hide Scan';
    hideScanBtn.addEventListener('click', function () {
      localHfState.storageScanOpen = false;
      rerenderLocalHf();
    });
    storageActions.appendChild(hideScanBtn);
  }
  card.appendChild(storageActions);

  if (localHfState.localImportMsg) {
    var impBanner = document.createElement('div');
    impBanner.className = 'agy-ai-status ok';
    impBanner.textContent = localHfState.localImportMsg;
    card.appendChild(impBanner);
  }

  var dev = getDeviceInfo(data);
  if (localHfState.storageScanOpen) {
    var scanWrap = document.createElement('div');
    scanWrap.className = 'agy-hf-subpanel';
    scanWrap.setAttribute('data-agy-hf-scan-results', '1');
    if (localHfState.storageScanLoading) {
      var scanLoad = document.createElement('div');
      scanLoad.className = 'agy-ai-hint';
      scanLoad.textContent = 'Scanning internal storage for .litertlm, .litert, and .gguf files...';
      scanWrap.appendChild(scanLoad);
    } else if (localHfState.storageScanError) {
      var scanErr = document.createElement('div');
      scanErr.className = 'agy-ai-status err';
      scanErr.textContent = localHfState.storageScanError;
      scanWrap.appendChild(scanErr);
    } else {
      var scanFiles = Array.isArray(localHfState.storageScanFiles) ? localHfState.storageScanFiles : [];
      if (scanFiles.length === 0) {
        var scanEmpty = document.createElement('div');
        scanEmpty.className = 'agy-ai-hint';
        scanEmpty.textContent = 'No .litertlm, .litert, or .gguf files found in common storage folders. Use Open From Storage to pick any folder.';
        scanWrap.appendChild(scanEmpty);
      } else {
        var scanSummary = document.createElement('div');
        scanSummary.className = 'agy-ai-hint';
        scanSummary.textContent = 'Found ' + scanFiles.length + ' model file' + (scanFiles.length === 1 ? '' : 's') + ' in internal storage (zero-copy link, originals untouched):';
        scanWrap.appendChild(scanSummary);

        scanFiles.forEach(function (sf) {
          if (!sf || !sf.path) return;
          var sRow = document.createElement('div');
          sRow.className = 'agy-hf-file-row';

          var sInfo = document.createElement('div');
          sInfo.className = 'agy-hf-file-info';
          var sName = document.createElement('div');
          sName.className = 'agy-hf-file-name';
          sName.textContent = String(sf.filename || sf.displayName || sf.path);
          sInfo.appendChild(sName);

          var sPathHint = document.createElement('div');
          sPathHint.className = 'agy-hf-path-hint';
          sPathHint.textContent = String(sf.path);
          sInfo.appendChild(sPathHint);

          var sPills = document.createElement('div');
          sPills.className = 'agy-hf-pills';
          var sFmt = resolveModelFormatId(sf);
          sPills.appendChild(createHfBadge(
            sFmt === 'litertlm' ? 'LiteRT-LM' : (sFmt === 'litert' ? 'LiteRT' : 'GGUF'),
            isLiteRtModelFormat(sFmt) ? 'accent' : 'muted'
          ));
          if (sf.targetLabel && sf.targetLabel !== 'CPU / GPU') {
            sPills.appendChild(createHfBadge(String(sf.targetLabel), 'fit'));
          }
          if (sf.sizeMb > 0) {
            sPills.appendChild(createHfBadge(formatMb(sf.sizeMb, false), 'muted'));
          }
          var sCompat = normalizeCompatibility(sf.compatibility, sf.sizeMb, dev.totalRamMb, dev.availRamMb);
          sPills.appendChild(createHfBadge(sCompat.label, sCompat.cls));
          sInfo.appendChild(sPills);
          sRow.appendChild(sInfo);

          var addBtn = document.createElement('button');
          addBtn.type = 'button';
          addBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (sf.alreadyAdded ? '' : ' agy-ai-btn-primary');
          addBtn.setAttribute('data-agy-hf-import-path', String(sf.path));
          addBtn.disabled = Boolean(sf.alreadyAdded || localHfState.importingPaths[sf.path]);
          addBtn.textContent = sf.alreadyAdded ? 'Added' : (localHfState.importingPaths[sf.path] ? 'Adding...' : 'Add');
          addBtn.addEventListener('click', function () {
            triggerImportExternalPath(sf.path, sf.displayName || sf.filename);
          });
          sRow.appendChild(addBtn);
          scanWrap.appendChild(sRow);
        });
      }
    }
    card.appendChild(scanWrap);
  }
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
        if (isRemoteLocalAiMode()) {
          var targetCancelId = dl._derivedModelId || modelId;
          delete localHfState.activeDownloads[modelId];
          setLocalStatus('ok', 'Cancelling Desktop download...');
          rerenderLocalHf();
          invokeRemoteDesktopLocalAi('cancelDownload', { modelId: targetCancelId }, 15000).then(function (res) {
            applyRemoteLocalAiEnvelope(res, false);
          });
          return;
        }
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
    empty.textContent = 'No models added yet. Open a .litertlm / .litert / .gguf file from storage, or download from Hugging Face below.';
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
        if (isRemoteLocalAiMode()) {
          localHfState.serverStarting = true;
          localHfState.serverStopping = false;
          localHfState.restartRequired = false;
          localHfState.startingModelId = id;
          applyServerStatusSnapshot({ state: 'starting', running: false, loadedModelId: id }, id);
          setLocalStatus('ok', (opts && opts.isReload ? 'Reloading ' : 'Starting ') + (m.displayName || id) + ' on Desktop...');
          rerenderLocalHf();
          var startParams = { modelId: id };
          if (opts && opts.runtimeMode) startParams.runtimeMode = String(opts.runtimeMode);
          if (opts && opts.ctxOverride > 0) startParams.ctxOverride = Number(opts.ctxOverride);
          invokeRemoteDesktopLocalAi('startModel', startParams, 20000).then(function (res) {
            if (!res || res.ok === false) {
              localHfState.serverStarting = false;
              localHfState.startingModelId = '';
              setLocalStatus('err', String((res && res.error) || 'Failed to start Desktop model server.'));
              rerenderLocalHf();
              return;
            }
            if (res.data && res.data.alreadyRunning) {
              localHfState.serverStarting = false;
              localHfState.startingModelId = '';
              setLocalStatus('ok', (m.displayName || id) + ' is already running on Desktop.');
            }
            applyRemoteLocalAiEnvelope(res, false);
            syncRemoteLocalAiPolling();
          }, function (err) {
            localHfState.serverStarting = false;
            localHfState.startingModelId = '';
            setLocalStatus('err', String(err && err.message ? err.message : err));
            rerenderLocalHf();
          });
          return;
        }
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

      if (isRemoteLocal) {
        var modelEnabled = (m.enabled !== undefined) ? Boolean(m.enabled) : !Boolean(m.disabled);
        var togBtn = document.createElement('button');
        togBtn.type = 'button';
        togBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-hf-toggle-btn ' + (modelEnabled ? 'enabled' : 'disabled');
        togBtn.setAttribute('data-agy-hf-toggle-model', id);
        togBtn.setAttribute('aria-pressed', modelEnabled ? 'true' : 'false');
        togBtn.disabled = Boolean(localHfState.togglingModels[id]);
        togBtn.textContent = localHfState.togglingModels[id]
          ? 'Saving...'
          : (modelEnabled ? 'Enabled' : 'Disabled');
        togBtn.title = modelEnabled
          ? 'Disable this local model in Desktop Model Picker'
          : 'Enable this local model in Desktop Model Picker';
        togBtn.addEventListener('click', function () {
          toggleRemoteLocalModelEnabled(id, !modelEnabled, m.displayName || m.filename || id);
        });
        actions.appendChild(togBtn);
      }

      var startBtn = document.createElement('button');
      startBtn.type = 'button';
      startBtn.className = 'agy-ai-btn agy-ai-btn-sm' + ((isLoaded || isStarting) ? '' : ' agy-ai-btn-primary');
      startBtn.setAttribute('data-agy-hf-start-model', id);
      startBtn.disabled = isStarting || (!isRemoteLocal && isLoaded);
      startBtn.textContent = isStartingThis ? 'Starting...' : (isLoaded ? (isRemoteLocal ? 'Unload' : 'Loaded') : 'Load');
      startBtn.addEventListener('click', function () {
        if (isRemoteLocal && isLoaded) {
          if (localHfState.serverStopping) return;
          localHfState.serverStopping = true;
          rerenderLocalHf();
          invokeRemoteDesktopLocalAi('unloadModel', {}, 15000).then(function (res) {
            if (!res || res.ok === false) {
              localHfState.serverStopping = false;
              setLocalStatus('err', String((res && res.error) || 'Failed to unload model on Desktop.'));
              rerenderLocalHf();
              return;
            }
            setLocalStatus('ok', 'Unloading ' + (m.displayName || id) + ' on Desktop...');
            applyRemoteLocalAiEnvelope(res, false);
            syncRemoteLocalAiPolling();
          }, function (err) {
            localHfState.serverStopping = false;
            setLocalStatus('err', String(err && err.message ? err.message : err));
            rerenderLocalHf();
          });
          return;
        }
        triggerStartModel(null);
      });
      actions.appendChild(startBtn);

      var modelFormat = resolveModelFormatId(m);
      var modelIsLiteRt = isLiteRtModelFormat(modelFormat);
      var modelIsExternal = isExternalLinkedModel(m);

      if (isLoaded && !isStarting) {
        var reloadBtn = document.createElement('button');
        reloadBtn.type = 'button';
        reloadBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (localHfState.restartRequired ? ' agy-ai-btn-primary' : '');
        reloadBtn.setAttribute('data-agy-hf-reload-model', id);
        reloadBtn.disabled = localHfState.serverStopping;
        reloadBtn.textContent = 'Reload';
        reloadBtn.title = modelIsLiteRt
          ? 'Reload LiteRT-LM model with current accelerator and context settings'
          : 'Restart llama-server with current Local Engine Settings';
        reloadBtn.addEventListener('click', function () {
          var curSet = getSettingsFromState(localHfState.data);
          triggerStartModel({
            isReload: true,
            runtimeMode: modelIsLiteRt ? curSet.liteRtBackend : curSet.backend,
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
      if (modelIsExternal) {
        delBtn.textContent = localHfState.deletingModels[id] ? 'Removing...' : 'Remove';
        delBtn.title = 'Remove from Paragrav list (keeps original file in internal storage)';
      } else {
        delBtn.textContent = localHfState.deletingModels[id] ? 'Deleting...' : 'Delete';
      }
      delBtn.addEventListener('click', function () {
        if (localHfState.deletingModels[id]) return;
        localHfState.deletingModels[id] = true;
        if (isRemoteLocalAiMode()) {
          rerenderLocalHf();
          invokeRemoteDesktopLocalAi('deleteModel', { modelId: id }, 20000).then(function (res) {
            delete localHfState.deletingModels[id];
            if (!res || res.ok === false) {
              setLocalStatus('err', String((res && res.error) || 'Failed to delete model on Desktop.'));
              rerenderLocalHf();
              return;
            }
            var preserved = Boolean(res.data && res.data.preservedExternalFile);
            setLocalStatus(
              'ok',
              preserved
                ? ('Removed ' + (m.displayName || id) + ' from Desktop Paragrav (original file preserved).')
                : ('Deleted ' + (m.displayName || id) + ' on Desktop.')
            );
            notifyRemoteLocalCatalogRefresh();
            applyRemoteLocalAiEnvelope(res, false);
          }, function (err) {
            delete localHfState.deletingModels[id];
            setLocalStatus('err', String(err && err.message ? err.message : err));
            rerenderLocalHf();
          });
          return;
        }
        var r = callLocalBridge('deleteLocalLlmModel', id);
        var delParsed = parseJsonSafe(r.value);
        if (!r.available) {
          delete localHfState.deletingModels[id];
          setLocalStatus('err', 'Native Android bridge unavailable.');
          rerenderLocalHf();
        } else if (r.error) {
          delete localHfState.deletingModels[id];
          setLocalStatus('err', 'Failed to remove model: ' + r.error);
          rerenderLocalHf();
        } else if (r.value === false || (delParsed && delParsed.ok === false)) {
          delete localHfState.deletingModels[id];
          setLocalStatus('err', String((delParsed && delParsed.error) || ('Failed to remove ' + (m.displayName || id) + '.')));
          rerenderLocalHf();
        } else if (delParsed && delParsed.deleting === true) {
          setLocalStatus('ok', (modelIsExternal ? 'Removing ' : 'Deleting ') + (m.displayName || id) + '...');
          rerenderLocalHf();
        } else {
          delete localHfState.deletingModels[id];
          if (localHfState.startingModelId === id) {
            localHfState.serverStarting = false;
            localHfState.startingModelId = '';
            clearServerStartTimer();
          }
          setLocalStatus(
            'ok',
            modelIsExternal
              ? ('Removed ' + (m.displayName || id) + ' from Paragrav (original file preserved).')
              : ('Deleted ' + (m.displayName || id) + '.')
          );
          notifyLocalModelCatalogChanged();
          fetchLocalLlmState(false);
        }
      });
      actions.appendChild(delBtn);

      top.appendChild(actions);
      item.appendChild(top);

      var pills = document.createElement('div');
      pills.className = 'agy-hf-pills';
      pills.appendChild(createHfBadge(
        modelFormat === 'litertlm' ? 'LiteRT-LM' : (modelFormat === 'litert' ? 'LiteRT' : 'GGUF'),
        modelIsLiteRt ? 'accent' : 'muted'
      ));
      if (modelIsExternal) {
        pills.appendChild(createHfBadge('Internal Storage', 'fit'));
      } else if (String(m.source || '') === 'imported_copy') {
        pills.appendChild(createHfBadge('Imported', 'muted'));
      }
      if (m.targetLabel && m.targetLabel !== 'CPU / GPU') {
        pills.appendChild(createHfBadge(String(m.targetLabel), 'accent'));
      }
      var quant = m.quant || m.quantization || '';
      if (quant) pills.appendChild(createHfBadge(String(quant), 'muted'));
      var szMb = m.sizeMb !== undefined ? Number(m.sizeMb) : (Number(m.sizeBytes || 0) / (1024 * 1024));
      if (szMb > 0) pills.appendChild(createHfBadge(formatMb(szMb, false), 'muted'));
      var compat = normalizeCompatibility(m.compatibility, szMb, dev.totalRamMb, dev.availRamMb);
      pills.appendChild(createHfBadge(compat.label, compat.cls));
      item.appendChild(pills);

      if (modelIsExternal && (m.externalPath || m.filePath)) {
        var pathEl = document.createElement('div');
        pathEl.className = 'agy-hf-path-hint';
        pathEl.textContent = String(m.externalPath || m.filePath);
        item.appendChild(pathEl);
      }

      card.appendChild(item);
    });
  }

  if (isRemoteLocal) {
    var gpuInfoO = getDesktopGpuInfo(data);
    if (gpuInfoO.ollamaInstalled || gpuInfoO.ollamaRunning || gpuInfoO.ollamaModels.length > 0) {
      var oWrap = document.createElement('div');
      oWrap.className = 'agy-hf-subpanel';
      oWrap.setAttribute('data-testid', 'agy-remote-ollama-panel');
      var oHead = document.createElement('div');
      oHead.className = 'agy-hf-card-head';
      var oLbl = document.createElement('span');
      oLbl.className = 'agy-ai-label';
      oLbl.textContent = 'Desktop Ollama';
      oHead.appendChild(oLbl);
      oHead.appendChild(createHfBadge(
        gpuInfoO.ollamaRunning ? ('Running · ' + gpuInfoO.ollamaModels.length + ' model' + (gpuInfoO.ollamaModels.length === 1 ? '' : 's')) : 'Installed (Stopped)',
        gpuInfoO.ollamaRunning ? 'fit' : 'muted'
      ));
      oWrap.appendChild(oHead);

      if (gpuInfoO.ollamaModels.length === 0) {
        var oEmpty = document.createElement('div');
        oEmpty.className = 'agy-ai-hint';
        oEmpty.textContent = gpuInfoO.ollamaRunning
          ? 'Ollama is running on Desktop (' + gpuInfoO.ollamaBaseUrl + ') with no models pulled yet.'
          : 'Ollama is installed on Desktop. Start Ollama on Desktop and tap Refresh Ollama to list its models.';
        oWrap.appendChild(oEmpty);
      } else {
        gpuInfoO.ollamaModels.forEach(function (om) {
          if (!om || !om.name) return;
          var oRow = document.createElement('div');
          oRow.className = 'agy-hf-file-row';
          var oInfo = document.createElement('div');
          oInfo.className = 'agy-hf-file-info';
          var oName = document.createElement('div');
          oName.className = 'agy-hf-file-name';
          oName.textContent = String(om.name);
          oInfo.appendChild(oName);
          var oPills = document.createElement('div');
          oPills.className = 'agy-hf-pills';
          oPills.appendChild(createHfBadge('Ollama', 'accent'));
          if (om.parameterSize) oPills.appendChild(createHfBadge(String(om.parameterSize), 'muted'));
          if (om.quantizationLevel) oPills.appendChild(createHfBadge(String(om.quantizationLevel), 'muted'));
          if (om.sizeMb > 0) oPills.appendChild(createHfBadge(formatMb(om.sizeMb, false), 'muted'));
          oInfo.appendChild(oPills);
          oRow.appendChild(oInfo);
          oWrap.appendChild(oRow);
        });
      }
      card.appendChild(oWrap);
    }
    if (gpuInfoO.strataInstalled || gpuInfoO.strataRunning || gpuInfoO.strataModels.length > 0 || gpuInfoO.strataInstalling) {
      appendDesktopStrataPanel(card, gpuInfoO, true);
    }
  }

  var note = document.createElement('div');
  note.className = 'agy-ai-hint';
  note.textContent = isRemoteLocal
    ? 'Enabled Desktop GGUF models sync automatically to the chat Model Picker.'
    : 'Downloaded models auto-sync to the chat Model Picker under Local.';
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
  if (isRemoteLocalAiMode()) {
    var rDerivedId = deriveLocalModelId(spec.repoId, spec.filename);
    var optId = rDerivedId || String(spec.modelId || (spec.repoId + '/' + spec.filename));
    localHfState.activeDownloads[optId] = {
      modelId: optId,
      repoId: spec.repoId || '',
      displayName: spec.displayName || spec.filename || spec.repoId,
      filename: spec.filename || '',
      downloadedBytes: 0,
      totalBytes: Number(spec.sizeBytes || 0) || (Number(spec.sizeMb || 0) * 1024 * 1024),
      percent: 0,
      _optimistic: true,
      _derivedModelId: rDerivedId
    };
    setLocalStatus('ok', 'Starting download on Desktop: ' + (spec.displayName || spec.filename || spec.repoId));
    rerenderLocalHf();
    invokeRemoteDesktopLocalAi('downloadModel', {
      repoId: String(spec.repoId || ''),
      filename: String(spec.filename || ''),
      displayName: String(spec.displayName || ''),
      thinking: Boolean(spec.thinking),
      vision: Boolean(spec.vision)
    }, 20000).then(function (res) {
      if (!res || res.ok === false) {
        delete localHfState.activeDownloads[optId];
        setLocalStatus('err', String((res && res.error) || 'Failed to start download on Desktop.'));
        rerenderLocalHf();
        return;
      }
      applyRemoteLocalAiEnvelope(res, false);
      syncRemoteLocalAiPolling();
    }, function (err) {
      delete localHfState.activeDownloads[optId];
      setLocalStatus('err', String(err && err.message ? err.message : err));
      rerenderLocalHf();
    });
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

function createGallerySearchRunner() {
  return function runSearch() {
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
    if (isRemoteLocalAiMode()) {
      rerenderLocalHf();
      invokeRemoteDesktopLocalAi('searchHuggingFace', { query: q, format: 'gguf' }, 24000).then(function (res) {
        if (localHfState.searchRequestId !== reqId) return;
        localHfState.searchLoading = false;
        if (!res || res.ok === false) {
          localHfState.searchError = String((res && res.error) || 'Hugging Face search failed on Desktop.');
          localHfState.searchResults = [];
        } else {
          localHfState.searchError = '';
          var d = res.data || {};
          localHfState.searchResults = Array.isArray(d.models) ? d.models : (Array.isArray(d.results) ? d.results : []);
        }
        rerenderLocalHf();
      }, function (err) {
        if (localHfState.searchRequestId !== reqId) return;
        localHfState.searchLoading = false;
        localHfState.searchError = String(err && err.message ? err.message : err);
        localHfState.searchResults = [];
        rerenderLocalHf();
      });
      return;
    }
    var android = getAndroidBridge();
    var call = (android && typeof android.searchHuggingFaceModelsWithFormat === 'function')
      ? callLocalBridge('searchHuggingFaceModelsWithFormat', reqId, q, localHfState.galleryFormatFilter || 'all')
      : callLocalBridge('searchHuggingFaceModels', reqId, q);
    if (!call.available) {
      localHfState.searchLoading = false;
      localHfState.searchError = 'Native Android bridge unavailable.';
    } else if (call.error) {
      localHfState.searchLoading = false;
      localHfState.searchError = 'Search error: ' + call.error;
    }
    rerenderLocalHf();
  };
}

function createGalleryRepoFilesRenderer(data, dev) {
  return function renderExpandedRepoFiles(parentCard, repoId) {
    var filesWrap = document.createElement('div');
    filesWrap.className = 'agy-hf-files-wrap';
    if (localHfState.repoFilesLoading[repoId]) {
      var loadingEl = document.createElement('div');
      loadingEl.className = 'agy-ai-hint';
      loadingEl.textContent = 'Loading model files (.litertlm, .litert, .gguf)...';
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
        emptyFiles.textContent = 'No .litertlm, .litert, or .gguf files found in this repository.';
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
          var fFmt = resolveModelFormatId(f);
          fPills.appendChild(createHfBadge(
            fFmt === 'litertlm' ? 'LiteRT-LM' : (fFmt === 'litert' ? 'LiteRT' : 'GGUF'),
            isLiteRtModelFormat(fFmt) ? 'accent' : 'muted'
          ));
          if (f.androidCompatible === false) {
            fPills.appendChild(createHfBadge('Non-Android', 'too-large'));
          } else if (f.targetLabel && f.targetLabel !== 'CPU / GPU') {
            fPills.appendChild(createHfBadge(String(f.targetLabel), 'fit'));
          }
          var fQuant = f.quant || f.quantization || '';
          if (fQuant) fPills.appendChild(createHfBadge(String(fQuant), 'muted'));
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
              format: fFmt,
              displayName: (repoId.split('/').pop() || repoId) + (fQuant ? (' ' + fQuant) : ''),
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
    parentCard.appendChild(filesWrap);
  };
}

function createGalleryRepoInspector() {
  return function toggleInspectRepoFiles(repoId) {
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
    if (isRemoteLocalAiMode()) {
      rerenderLocalHf();
      invokeRemoteDesktopLocalAi('listRepoFiles', { repoId: repoId }, 24000).then(function (res) {
        if (localHfState.repoFilesReqIds[repoId] !== fReqId) return;
        localHfState.repoFilesLoading[repoId] = false;
        if (!res || res.ok === false) {
          localHfState.repoFilesError[repoId] = String((res && res.error) || 'Failed to list repository files.');
          localHfState.repoFilesById[repoId] = [];
        } else {
          localHfState.repoFilesError[repoId] = '';
          localHfState.repoFilesById[repoId] = (res.data && Array.isArray(res.data.files)) ? res.data.files : [];
        }
        rerenderLocalHf();
      }, function (err) {
        if (localHfState.repoFilesReqIds[repoId] !== fReqId) return;
        localHfState.repoFilesLoading[repoId] = false;
        localHfState.repoFilesError[repoId] = String(err && err.message ? err.message : err);
        localHfState.repoFilesById[repoId] = [];
        rerenderLocalHf();
      });
      return;
    }
    var call = callLocalBridge('listHuggingFaceRepoFiles', fReqId, repoId);
    if (!call.available) {
      localHfState.repoFilesLoading[repoId] = false;
      localHfState.repoFilesError[repoId] = 'Native Android bridge unavailable.';
    } else if (call.error) {
      localHfState.repoFilesLoading[repoId] = false;
      localHfState.repoFilesError[repoId] = 'Error: ' + call.error;
    }
    rerenderLocalHf();
  };
}

function buildCuratedDownloadSpec(c, repoId, filename) {
  var cFmt = resolveModelFormatId(c);
  var cIsLiteRt = isLiteRtModelFormat(cFmt);
  return {
    repoId: repoId,
    filename: filename,
    format: cFmt,
    displayName: c.displayName || c.name || repoId,
    sizeBytes: Number(c.sizeBytes || 0),
    sizeMb: Number(c.sizeMb || 0),
    quantization: c.quant || c.quantization || (cIsLiteRt ? 'INT4' : 'Q4_K_M'),
    thinking: Boolean(c.thinking),
    vision: Boolean(c.vision)
  };
}

function renderGallerySection(body, data) {
  var isRemoteLocalGallery = isRemoteLocalAiMode();
  var dev = getDeviceInfo(data);
  var renderExpandedRepoFiles = createGalleryRepoFilesRenderer(data, dev);
  var toggleInspectRepoFiles = createGalleryRepoInspector();
  var runSearch = createGallerySearchRunner();

  if (!isRemoteLocalGallery) {
    renderLocalGallerySubTab(body, data);
    return;
  }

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
  searchInput.placeholder = 'Search Hugging Face (.gguf) for Desktop...';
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

  var list = document.createElement('div');
  list.className = 'agy-hf-list';

  if (localHfState.searchResults !== null) {
    if (localHfState.searchResults.length === 0 && !localHfState.searchLoading) {
      var noRes = document.createElement('div');
      noRes.className = 'agy-ai-hint';
      noRes.textContent = 'No matching repositories found (.litertlm, .litert, .gguf).';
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
        inspectBtn.textContent = isExpanded ? 'Hide Files' : 'Choose Files';
        inspectBtn.addEventListener('click', function () {
          toggleInspectRepoFiles(repoId);
        });
        rHead.appendChild(inspectBtn);
        repoCard.appendChild(rHead);

        var rPills = document.createElement('div');
        rPills.className = 'agy-hf-pills';
        if (repo.npuReady || (Array.isArray(repo.formats) && repo.formats.indexOf('litertlm') !== -1)) {
          rPills.appendChild(createHfBadge('LiteRT NPU', 'accent'));
        }
        if (Array.isArray(repo.formats) && repo.formats.indexOf('gguf') !== -1) {
          rPills.appendChild(createHfBadge('GGUF', 'muted'));
        }
        rPills.appendChild(createHfBadge(formatCount(repo.downloads) + ' downloads', 'muted'));
        rPills.appendChild(createHfBadge(formatCount(repo.likes) + ' likes', 'muted'));
        if (repo.gated) {
          rPills.appendChild(createHfBadge('Gated', 'tight'));
        }
        repoCard.appendChild(rPills);

        if (isExpanded) {
          renderExpandedRepoFiles(repoCard, repoId);
        }

        list.appendChild(repoCard);
      });
    }
  } else {
    var curated = sortCuratedModels(getCuratedModels(data), dev, localHfState.gallerySort || 'fit');
    if (curated.length === 0) {
      var noCur = document.createElement('div');
      noCur.className = 'agy-ai-hint';
      noCur.textContent = 'No curated models match this filter.';
      list.appendChild(noCur);
    } else {
      curated.forEach(function (c) {
        if (!c) return;
        var repoId = String(c.repoId || '');
        var filename = String(c.filename || '');
        var cFmt = resolveModelFormatId(c);
        var cIsLiteRt = isLiteRtModelFormat(cFmt);
        var cCard = document.createElement('div');
        cCard.className = 'agy-hf-item-card';
        cCard.setAttribute('data-agy-hf-curated', repoId);

        var cHead = document.createElement('div');
        cHead.className = 'agy-hf-item-head';
        var cTitle = document.createElement('div');
        cTitle.className = 'agy-hf-item-title';
        cTitle.textContent = String(c.displayName || c.name || repoId);
        cHead.appendChild(cTitle);

        var cActions = document.createElement('div');
        cActions.className = 'agy-hf-item-actions';

        var isCurExpanded = localHfState.expandedRepoId === repoId;
        var filesBtn = document.createElement('button');
        filesBtn.type = 'button';
        filesBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        filesBtn.setAttribute('data-agy-hf-inspect-repo', repoId);
        filesBtn.textContent = isCurExpanded ? 'Hide' : 'Files';
        filesBtn.title = 'Browse all variants (NPU SoC builds / quantizations) in ' + repoId;
        filesBtn.addEventListener('click', function () {
          toggleInspectRepoFiles(repoId);
        });
        cActions.appendChild(filesBtn);

        var downloaded = Boolean(c.downloaded) || isModelDownloaded(data, repoId, filename);
        var downloading = !downloaded && isModelDownloading(repoId, filename);
        var cBtn = document.createElement('button');
        cBtn.type = 'button';
        cBtn.className = 'agy-ai-btn agy-ai-btn-sm' + ((downloaded || downloading) ? '' : ' agy-ai-btn-primary');
        cBtn.setAttribute('data-agy-hf-download-curated', repoId);
        cBtn.disabled = downloaded || downloading;
        cBtn.textContent = downloaded ? 'Downloaded' : (downloading ? 'Downloading...' : 'Download');
        cBtn.addEventListener('click', function () {
          triggerDownload(buildCuratedDownloadSpec(c, repoId, filename));
        });
        cActions.appendChild(cBtn);
        cHead.appendChild(cActions);
        cCard.appendChild(cHead);

        var cPills = document.createElement('div');
        cPills.className = 'agy-hf-pills';
        cPills.appendChild(createHfBadge(
          cFmt === 'litertlm' ? 'LiteRT-LM' : (cFmt === 'litert' ? 'LiteRT' : 'GGUF'),
          cIsLiteRt ? 'accent' : 'muted'
        ));
        if (c.npuReady) cPills.appendChild(createHfBadge('NPU Ready', 'fit'));
        if (c.recommended) cPills.appendChild(createHfBadge('Recommended', 'accent'));
        var cQuant = c.quant || c.quantization || '';
        if (cQuant) cPills.appendChild(createHfBadge(String(cQuant), 'muted'));
        var cMb = c.sizeMb !== undefined ? Number(c.sizeMb) : (Number(c.sizeBytes || 0) / (1024 * 1024));
        if (cMb > 0) cPills.appendChild(createHfBadge(formatMb(cMb, false), 'muted'));
        var cCompat = normalizeCompatibility(c.compatibility, cMb, dev.totalRamMb, dev.availRamMb);
        cPills.appendChild(createHfBadge(cCompat.label, cCompat.cls));
        cCard.appendChild(cPills);

        if (isCurExpanded) {
          renderExpandedRepoFiles(cCard, repoId);
        }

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
  card.setAttribute('data-agy-hf-settings-card', '1');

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

  var isRemoteLocalSet = isRemoteLocalAiMode();
  var isDeskSet = isDesktopTargetMode();
  var base = getSettingsFromState(data);
  if (!localHfState.settingsDraft) {
    localHfState.settingsDraft = {
      perfPreset: base.perfPreset,
      contextSize: base.contextSize,
      kvCacheQuant: base.kvCacheQuant,
      backend: base.backend,
      gpuLayers: base.gpuLayers,
      threads: base.threads,
      threadsBatch: base.threadsBatch,
      batchSize: base.batchSize,
      ubatchSize: base.ubatchSize,
      flashAttn: base.flashAttn,
      flashAttnMode: base.flashAttnMode,
      cacheReuse: base.cacheReuse,
      mmapMode: base.mmapMode,
      mlock: base.mlock,
      liteRtBackend: base.liteRtBackend,
      idleTimeoutSec: base.idleTimeoutSec,
      compactLocalPrompt: base.compactLocalPrompt,
      reasoningBudget: base.reasoningBudget,
      maxLocalTools: base.maxLocalTools,
      hfToken: ''
    };
  }
  var draft = localHfState.settingsDraft;
  // Ensure newly added fields exist if draft was initialized before upgrade
  if (draft.perfPreset === undefined) draft.perfPreset = base.perfPreset;
  if (draft.threadsBatch === undefined) draft.threadsBatch = base.threadsBatch;
  if (draft.batchSize === undefined) draft.batchSize = base.batchSize;
  if (draft.ubatchSize === undefined) draft.ubatchSize = base.ubatchSize;
  if (draft.flashAttnMode === undefined) draft.flashAttnMode = base.flashAttnMode;
  if (draft.cacheReuse === undefined) draft.cacheReuse = base.cacheReuse;
  if (draft.mmapMode === undefined) draft.mmapMode = base.mmapMode;
  if (draft.mlock === undefined) draft.mlock = base.mlock;
  var dev = getDeviceInfo(data);
  var rtInfo = getRuntimeInfo(data);
  var gpuInfo = getDesktopGpuInfo(data);
  var npuInfo = rtInfo.npu || getNpuInfo(data);
  var liteRtInfo = rtInfo.litert || getLiteRtInfo(data);
  var availBackends = rtInfo.availableBackends || ['cpu'];

  // 1. Performance Presets segmented bar
  var presetWrap = document.createElement('div');
  presetWrap.className = 'agy-hf-field';
  var presetHead = document.createElement('div');
  presetHead.className = 'agy-hf-card-head';
  var presetLbl = document.createElement('label');
  presetLbl.className = 'agy-ai-hint';
  presetLbl.textContent = 'Performance Presets';
  presetHead.appendChild(presetLbl);
  var curPreset = String(draft.perfPreset || 'auto').toLowerCase();
  if (curPreset === 'custom') {
    presetHead.appendChild(createHfBadge('Custom', 'accent'));
  }
  presetWrap.appendChild(presetHead);

  var presetBar = document.createElement('div');
  presetBar.className = 'agy-hf-preset-bar';
  presetBar.setAttribute('role', 'group');
  presetBar.setAttribute('aria-label', 'Performance Presets');
  [
    { id: 'auto', label: 'Auto' },
    { id: 'fast', label: 'Fastest' },
    { id: 'balanced', label: 'Balanced' },
    { id: 'low_ram', label: 'Low RAM' },
    { id: 'quality', label: 'Max Quality' }
  ].forEach(function (pr) {
    var isAct = curPreset === pr.id;
    var pBtn = document.createElement('button');
    pBtn.type = 'button';
    pBtn.className = 'agy-hf-preset-btn' + (isAct ? ' active' : '');
    pBtn.setAttribute('data-agy-hf-preset', pr.id);
    pBtn.setAttribute('aria-pressed', isAct ? 'true' : 'false');
    pBtn.textContent = pr.label;
    pBtn.addEventListener('click', function () {
      var computed = computePerfPresetValues(pr.id, data);
      // Preserve token and liteRtBackend
      computed.liteRtBackend = draft.liteRtBackend || base.liteRtBackend;
      computed.hfToken = draft.hfToken || '';
      Object.keys(computed).forEach(function (k) {
        draft[k] = computed[k];
      });
      localHfState.selectedBackend = String(draft.backend || 'cpu');
      rerenderLocalHf();
    });
    presetBar.appendChild(pBtn);
  });
  presetWrap.appendChild(presetBar);
  card.appendChild(presetWrap);

  if (dev.totalRamMb > 0) {
    var liveRamNote = document.createElement('div');
    liveRamNote.className = 'agy-ai-hint';
    liveRamNote.setAttribute('data-agy-hf-live-ram', '1');
    liveRamNote.textContent = 'Available RAM: ' + formatGb(dev.availRamMb) + ' / ' + formatGb(dev.totalRamMb)
      + (isDeskSet && gpuInfo.vramTotalMb > 0 ? (' \u00b7 VRAM ' + formatGb(gpuInfo.vramFreeMb > 0 ? gpuInfo.vramFreeMb : gpuInfo.vramTotalMb) + ' / ' + formatGb(gpuInfo.vramTotalMb)) : '');
    card.appendChild(liveRamNote);
  }

  function addSelectField(labelText, attrName, options, currentVal, onChange, subtitleText, onChangeSetsCustom) {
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
            if (onChangeSetsCustom !== false) {
              draft.perfPreset = 'custom';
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
    { value: 2048, label: '2048 tokens (Ultra Low RAM)' },
    { value: 4096, label: '4096 tokens' },
    { value: 8192, label: '8192 tokens' },
    { value: 16384, label: '16384 tokens' },
    { value: 32768, label: '32768 tokens' }
  ];
  if (isDeskSet) {
    ctxOptions.push({ value: 65536, label: '65536 tokens' });
  }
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

  // Live RAM / VRAM Estimator
  var ramEst = estimateLocalRamUsageMb(data, draftCtxNum, draft.kvCacheQuant, draft.batchSize);
  var exceedsAvail = dev.availRamMb > 0 && ramEst.totalEstMb > dev.availRamMb * 0.9;
  var exceedsTotal = dev.totalRamMb > 0 && ramEst.totalEstMb > dev.totalRamMb * 0.65;
  var exceedsVram = isDeskSet && gpuInfo.vramTotalMb > 0 && ramEst.vramFit === 'spills_to_ram';
  var estBox = document.createElement('div');
  estBox.className = 'agy-ai-hint';
  estBox.setAttribute('data-agy-hf-ram-estimator', '1');
  var modelLabel = ramEst.modelName ? (' (' + ramEst.modelName + ')') : '';
  var estLine = 'Estimated RAM: ~' + formatGb(ramEst.totalEstMb) + modelLabel + ' \u00b7 KV ' + formatMb(ramEst.kvMb, false);
  if (isDeskSet && gpuInfo.vramTotalMb > 0) {
    var vramNote = ramEst.vramFit === 'fits_vram'
      ? ' \u00b7 Fits VRAM'
      : (ramEst.vramFit === 'tight_vram' ? ' \u00b7 Tight VRAM' : ' \u00b7 Spills to RAM (partial GPU offload)');
    estLine += vramNote;
  }
  estBox.textContent = estLine;
  card.appendChild(estBox);

  if (exceedsAvail || exceedsTotal || exceedsVram || (!isDeskSet && draftCtxNum >= 16384 && ramEst.modelMb >= 1800)) {
    var ramWarn = document.createElement('div');
    ramWarn.className = 'agy-hf-ram-warn' + ((dev.availRamMb > 0 && ramEst.totalEstMb > dev.availRamMb * 1.15) ? ' danger' : '');
    ramWarn.setAttribute('data-agy-hf-ram-warning', '1');
    var availPart = dev.availRamMb > 0 ? (' vs ' + formatGb(dev.availRamMb) + ' available RAM') : '';
    if (isDeskSet) {
      ramWarn.textContent = 'High memory estimate (~' + formatGb(ramEst.totalEstMb) + modelLabel
        + ', KV ~' + formatMb(ramEst.kvMb, false) + availPart
        + '). VRAM/RAM pressure — may slow down (partial offload) or fail to load. Lower context, use q4_0 KV cache, or switch to Balanced/Low RAM preset.';
    } else {
      ramWarn.textContent = 'High RAM estimate (~' + formatGb(ramEst.totalEstMb) + modelLabel
        + ', KV ~' + formatMb(ramEst.kvMb, false) + availPart
        + '). Large context windows may trigger Android LMK crash or auto-clamp — prefer 4096–8192 or q4_0 KV cache.';
    }
    card.appendChild(ramWarn);
  }

  if (isDeskSet) {
    var deskBackendItems = buildBackendPickerItems(availBackends, npuInfo, {
      isDesktop: true,
      hasCuda: gpuInfo.cuda,
      hasVulkan: gpuInfo.vulkan && gpuInfo.detected
    }).map(function (it) {
      return { value: it.value, label: it.label, sub: it.sub };
    });
    addSelectField('llama.cpp Backend (.gguf)', 'data-agy-hf-backend', deskBackendItems, draft.backend || gpuInfo.recommendedBackend, function (v) {
      draft.backend = v;
      localHfState.selectedBackend = String(v || 'cpu');
      rerenderLocalHf();
    }, 'Compute backend used on Desktop llama-server');

    if (gpuInfo.detected) {
      var deskNglOpts = [
        { value: -1, label: 'Auto (Smart VRAM)' },
        { value: 99, label: 'Full GPU (99 layers)' },
        { value: 32, label: '32 layers' },
        { value: 20, label: '20 layers' },
        { value: 0, label: 'CPU Only (0 layers)' }
      ];
      var curDeskNgl = Number(draft.gpuLayers !== undefined ? draft.gpuLayers : -1);
      if (!isFinite(curDeskNgl) || !deskNglOpts.some(function (o) { return o.value === curDeskNgl; })) {
        deskNglOpts.unshift({ value: curDeskNgl, label: curDeskNgl + ' layers' });
      }
      addSelectField('GPU Offload Layers (-ngl)', 'data-agy-hf-gpu-layers', deskNglOpts, curDeskNgl, function (v) {
        draft.gpuLayers = Number(v);
      }, 'Number of transformer layers offloaded to Desktop GPU VRAM');
    }
  } else {
    addSelectField('LiteRT-LM Accelerator (.litertlm / .litert)', 'data-agy-hf-litert-backend', [
      {
        value: 'npu',
        label: formatBackendLabel('npu', npuInfo) + ' (Auto Fallback)',
        sub: liteRtInfo.npuReady
          ? (npuInfo.name + ' NPU ready \u00b7 auto-falls back to GPU/CPU if unsupported by model')
          : 'Tries device NPU first, then gracefully falls back to GPU or CPU'
      },
      { value: 'gpu', label: 'GPU (LiteRT OpenCL/GL)', sub: 'Runs LiteRT-LM on mobile GPU with CPU fallback' },
      { value: 'cpu', label: 'CPU (ARM64)', sub: 'Maximum compatibility across all LiteRT-LM models' }
    ], draft.liteRtBackend || 'npu', function (v) {
      draft.liteRtBackend = v;
      rerenderLocalHf();
    }, 'Preferred compute accelerator for LiteRT-LM (.litertlm / .litert) models');

    addSelectField('llama.cpp Backend (.gguf)', 'data-agy-hf-backend', [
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

    var androidBackendLower = String(draft.backend || 'cpu').toLowerCase();
    if (androidBackendLower === 'vulkan' || androidBackendLower === 'opencl' || androidBackendLower === 'npu') {
      var androidNglOpts = [
        { value: -1, label: 'Auto (All Layers)' },
        { value: 99, label: 'Full Offload (99 layers)' },
        { value: 20, label: 'Partial (20 layers)' },
        { value: 0, label: 'CPU Only (0 layers)' }
      ];
      var curAndroidNgl = Number(draft.gpuLayers !== undefined ? draft.gpuLayers : -1);
      if (!isFinite(curAndroidNgl) || !androidNglOpts.some(function (o) { return o.value === curAndroidNgl; })) {
        androidNglOpts.unshift({ value: curAndroidNgl, label: curAndroidNgl + ' layers' });
      }
      addSelectField('GPU Offload Layers (-ngl)', 'data-agy-hf-gpu-layers', androidNglOpts, curAndroidNgl, function (v) {
        draft.gpuLayers = Number(v);
      }, 'Number of model layers offloaded to GPU/NPU accelerator');
    }
  }

  // CPU Threads (-t) with hardware recommendation
  var fallbackCpus = Number(dev.cpuCores || 0);
  var fallbackThreads = fallbackCpus > 0 ? Math.max(2, Math.min(6, fallbackCpus - 2)) : 4;
  var recThreadsHint = dev.recommendedThreads > 0
    ? dev.recommendedThreads
    : (isDeskSet
        ? Math.max(2, Math.min(24, dev.physicalCores || (Math.floor((dev.logicalCores || dev.cpuCores || 4) / 2) || 2)))
        : (dev.perfCores > 0 ? dev.perfCores : (dev.physicalCores > 0 ? dev.physicalCores : fallbackThreads)));
  var maxThreadOpt = isDeskSet ? 32 : 16;
  var thOpts = [];
  [1, 2, 4, 6, 8, 12, 16].forEach(function (tv) {
    if (tv <= maxThreadOpt) {
      thOpts.push({ value: tv, label: tv + ' threads' + (tv === recThreadsHint ? ' (Recommended)' : '') });
    }
  });
  if (isDeskSet) {
    [24, 32].forEach(function (tv) {
      if ((dev.logicalCores || dev.cpuCores || 0) >= tv - 4 || tv === 24) {
        thOpts.push({ value: tv, label: tv + ' threads' + (tv === recThreadsHint ? ' (Recommended)' : '') });
      }
    });
  }
  var curTh = Number(draft.threads || recThreadsHint || 4);
  if (isFinite(curTh) && curTh > 0 && !thOpts.some(function (o) { return o.value === curTh; })) {
    thOpts.unshift({ value: curTh, label: curTh + ' threads' + (curTh === recThreadsHint ? ' (Recommended)' : '') });
  }
  addSelectField(
    'CPU Threads (-t)',
    'data-agy-hf-threads',
    thOpts,
    curTh,
    function (v) {
      draft.threads = Number(v);
    },
    'CPU worker threads used by llama-server (recommended: ' + recThreadsHint + ')'
  );

  if (rtInfo.installed && !isDeskSet) {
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

  // 2. Collapsible Advanced Performance Tuning
  var advToggle = document.createElement('button');
  advToggle.type = 'button';
  advToggle.className = 'agy-ai-btn agy-ai-btn-sm agy-hf-collapse-btn';
  advToggle.setAttribute('data-agy-hf-advanced-toggle', '1');
  advToggle.setAttribute('aria-expanded', localHfState.advancedSettingsOpen ? 'true' : 'false');
  advToggle.textContent = localHfState.advancedSettingsOpen
    ? 'Hide Advanced Performance Tuning'
    : 'Advanced Performance Tuning';
  advToggle.addEventListener('click', function () {
    localHfState.advancedSettingsOpen = !localHfState.advancedSettingsOpen;
    rerenderLocalHf();
  });
  card.appendChild(advToggle);

  if (localHfState.advancedSettingsOpen) {
    var advBox = document.createElement('div');
    advBox.className = 'agy-hf-advanced-box';
    advBox.setAttribute('data-agy-hf-advanced-box', '1');

    var tbOpts = [
      { value: 0, label: 'Auto (same as -t)' },
      { value: 2, label: '2 batch threads' },
      { value: 4, label: '4 batch threads' },
      { value: 6, label: '6 batch threads' },
      { value: 8, label: '8 batch threads' },
      { value: 12, label: '12 batch threads' },
      { value: 16, label: '16 batch threads' }
    ];
    if (isDeskSet && (dev.logicalCores || dev.cpuCores || 0) >= 20) {
      tbOpts.push({ value: 24, label: '24 batch threads' });
    }
    var curTb = Number(draft.threadsBatch !== undefined ? draft.threadsBatch : 0);
    if (isFinite(curTb) && curTb >= 0 && !tbOpts.some(function (o) { return o.value === curTb; })) {
      tbOpts.push({ value: curTb, label: curTb + ' batch threads' });
    }
    addSelectField('Batch Threads (-tb)', 'data-agy-hf-threads-batch', tbOpts, curTb, function (v) {
      draft.threadsBatch = Number(v);
    }, 'Prompt-evaluation thread count; Auto uses the same value as CPU Threads');

    var batchOpts = [
      { value: 256, label: '256 (Low RAM)' },
      { value: 512, label: '512 (Standard)' },
      { value: 1024, label: '1024 (Fast Prompting)' },
      { value: 2048, label: '2048 (High Throughput)' }
    ];
    var curBatch = Number(draft.batchSize || 512);
    if (isFinite(curBatch) && curBatch >= 64 && !batchOpts.some(function (o) { return o.value === curBatch; })) {
      batchOpts.unshift({ value: curBatch, label: curBatch + ' tokens' });
    }
    addSelectField('Prompt Batch Size (-b)', 'data-agy-hf-batch-size', batchOpts, curBatch, function (v) {
      draft.batchSize = Number(v);
      if (Number(draft.ubatchSize || 0) > draft.batchSize) {
        draft.ubatchSize = draft.batchSize;
      }
      rerenderLocalHf();
    }, 'Maximum logical batch size during prompt evaluation');

    var ubatchOpts = [
      { value: 128, label: '128 (Low RAM)' },
      { value: 256, label: '256 (Mobile default)' },
      { value: 512, label: '512 (Desktop / GPU)' },
      { value: 1024, label: '1024 (High VRAM)' }
    ];
    var curUBatch = Number(draft.ubatchSize || 256);
    if (isFinite(curUBatch) && curUBatch >= 32 && !ubatchOpts.some(function (o) { return o.value === curUBatch; })) {
      ubatchOpts.unshift({ value: curUBatch, label: curUBatch + ' tokens' });
    }
    addSelectField('Micro-batch Size (-ub)', 'data-agy-hf-ubatch-size', ubatchOpts, curUBatch, function (v) {
      var chosen = Number(v);
      if (chosen > Number(draft.batchSize || 512)) {
        draft.batchSize = chosen;
      }
      draft.ubatchSize = chosen;
      rerenderLocalHf();
    }, 'Physical micro-batch size; must not exceed Prompt Batch Size (-b)');

    addSelectField('Flash Attention (--flash-attn)', 'data-agy-hf-flash-attn-mode', [
      { value: 'auto', label: 'Auto (Runtime decides)', sub: 'Lets llama-server pick the best compatible mode' },
      { value: 'on', label: 'On (Faster & less VRAM)', sub: 'Enables Flash Attention for faster prompt ingest' },
      { value: 'off', label: 'Off (Compatibility)', sub: 'Disables Flash Attention if encountering artifacts' }
    ], draft.flashAttnMode || 'on', function (v) {
      draft.flashAttnMode = String(v || 'auto');
      draft.flashAttn = draft.flashAttnMode !== 'off';
    }, 'Flash Attention mode for faster prompt processing');

    addSelectField('Prompt Cache Reuse (--cache-reuse)', 'data-agy-hf-cache-reuse', [
      { value: 0, label: 'Off (0)' },
      { value: 128, label: '128 tokens' },
      { value: 256, label: '256 tokens (Recommended)' },
      { value: 512, label: '512 tokens' },
      { value: 1024, label: '1024 tokens' }
    ], Number(draft.cacheReuse !== undefined ? draft.cacheReuse : 256), function (v) {
      draft.cacheReuse = Number(v);
    }, 'Reuses KV chunks across turns for faster follow-up prompts');

    addSelectField('Memory Mapping (mmap)', 'data-agy-hf-mmap-mode', [
      { value: 'auto', label: 'Auto (Recommended)', sub: 'OS-managed mmap; lowest startup RAM footprint' },
      { value: 'no_mmap', label: 'Disabled (--no-mmap)', sub: 'Loads weights directly into RAM; faster on some filesystems, higher peak RAM' }
    ], draft.mmapMode || 'auto', function (v) {
      draft.mmapMode = String(v || 'auto');
    }, 'How model weights are mapped into memory');

    var mlockLabel = document.createElement('label');
    mlockLabel.className = 'agy-hf-checkbox-row';
    var mlockCb = document.createElement('input');
    mlockCb.type = 'checkbox';
    mlockCb.setAttribute('data-agy-hf-mlock-cb', '1');
    mlockCb.checked = Boolean(draft.mlock);
    mlockCb.addEventListener('change', function (ev) {
      draft.mlock = Boolean(ev.target.checked);
      draft.perfPreset = 'custom';
    });
    var mlockTxt = document.createElement('span');
    mlockTxt.className = 'agy-ai-hint';
    mlockTxt.textContent = 'Lock Model in RAM (--mlock) — prevents swapping; may trigger OOM / LMK on low RAM devices';
    mlockLabel.appendChild(mlockCb);
    mlockLabel.appendChild(mlockTxt);
    advBox.appendChild(mlockLabel);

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

    card.appendChild(advBox);
  }

  addSelectField('Auto-Unload Idle', 'data-agy-hf-idle', [
    { value: 120, label: '2 minutes (120s)' },
    { value: 300, label: '5 minutes (300s)' },
    { value: 600, label: '10 minutes (600s)' },
    { value: 0, label: 'Never' }
  ], draft.idleTimeoutSec, function (v) { draft.idleTimeoutSec = Number(v); }, 'Automatically free RAM when the local model stays idle', false);

  var compactLabel = document.createElement('label');
  compactLabel.className = 'agy-hf-checkbox-row';
  var compactCb = document.createElement('input');
  compactCb.type = 'checkbox';
  compactCb.setAttribute('data-agy-hf-compact', '1');
  compactCb.checked = Boolean(draft.compactLocalPrompt);
  compactCb.addEventListener('change', function (ev) {
    draft.compactLocalPrompt = Boolean(ev.target.checked);
    draft.perfPreset = 'custom';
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
    var faMode = String(draft.flashAttnMode || (draft.flashAttn !== false ? 'on' : 'off')).trim().toLowerCase();
    if (faMode !== 'auto' && faMode !== 'on' && faMode !== 'off') faMode = isDeskSet ? 'on' : 'auto';
    var payload = {
      perfPreset: String(draft.perfPreset || 'auto'),
      contextSize: Number(draft.contextSize || 8192),
      kvCacheQuant: String(draft.kvCacheQuant || 'q8_0'),
      backend: String(draft.backend || 'cpu'),
      gpuLayers: Number(draft.gpuLayers !== undefined ? draft.gpuLayers : -1),
      threads: Number(draft.threads || 4),
      threadsBatch: Number(draft.threadsBatch || 0),
      batchSize: Number(draft.batchSize || 512),
      ubatchSize: Math.min(Number(draft.batchSize || 512), Number(draft.ubatchSize || 256)),
      cacheReuse: Number(draft.cacheReuse !== undefined ? draft.cacheReuse : 256),
      mmapMode: String(draft.mmapMode || 'auto'),
      mlock: Boolean(draft.mlock),
      idleTimeoutSec: Number(draft.idleTimeoutSec || 0),
      compactLocalPrompt: Boolean(draft.compactLocalPrompt),
      reasoningBudget: Number(draft.reasoningBudget !== undefined ? draft.reasoningBudget : 0),
      maxLocalTools: Number(draft.maxLocalTools || 24),
      autoRestart: Boolean(srvNow.running && srvNow.activeModelId)
    };
    if (isDeskSet) {
      payload.flashAttn = faMode !== 'off';
      payload.flashAttnMode = faMode;
    } else {
      payload.flashAttn = faMode;
      payload.liteRtBackend = String(draft.liteRtBackend || 'npu');
    }
    if (localHfState.settingsTokenClear) {
      payload.clearHfToken = true;
    } else if (draft.hfToken && draft.hfToken.trim()) {
      payload.hfToken = draft.hfToken.trim();
    }
    if (isRemoteLocalAiMode()) {
      delete payload.liteRtBackend;
      localHfState.settingsSaving = true;
      rerenderLocalHf();
      invokeRemoteDesktopLocalAi('updateSettings', payload, 20000).then(function (res) {
        localHfState.settingsSaving = false;
        if (!res || res.ok === false) {
          setLocalStatus('err', 'Failed to save Desktop settings: ' + String((res && res.error) || 'Unknown error'));
          rerenderLocalHf();
          return;
        }
        draft.hfToken = '';
        localHfState.selectedBackend = payload.backend;
        localHfState.settingsTokenClear = false;
        localHfState.settingsDraft = null;
        var rr = Boolean(res.data && res.data.restartRequired);
        localHfState.restartRequired = rr;
        setLocalStatus('ok', rr ? 'Desktop Local AI settings saved. Tap Reload on the active model to apply.' : 'Desktop Local AI settings saved.');
        notifyRemoteLocalCatalogRefresh();
        applyRemoteLocalAiEnvelope(res, false);
      }, function (err) {
        localHfState.settingsSaving = false;
        setLocalStatus('err', 'Failed to save Desktop settings: ' + String(err && err.message ? err.message : err));
        rerenderLocalHf();
      });
      return;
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
        if (payload.liteRtBackend) {
          localHfState.data.settings.liteRtBackend = payload.liteRtBackend;
        }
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

function getLocalEngineSummary(data) {
  var rt = getRuntimeInfo(data);
  var liteRt = rt.litert || getLiteRtInfo(data);
  var isDesk = isDesktopTargetMode();
  var isWin = isWindowsDesktopPlatform() || isDesk;
  var anyRuntimeInstalled = isDesk ? Boolean(rt.installed) : Boolean(rt.installed || liteRt.installed);
  var isInstallingAny = Boolean(rt.installing || (!isDesk && liteRt.installing) || localHfState.runtimeInstalling || (!isDesk && localHfState.liteRtInstalling));
  return {
    rt: rt,
    liteRt: liteRt,
    isWin: isWin,
    isDesk: isDesk,
    anyRuntimeInstalled: anyRuntimeInstalled,
    isInstallingAny: isInstallingAny
  };
}

function renderLocalSubTabs(body, data, opts) {
  var info = getLocalEngineSummary(data);
  var active = localHfState.activeSubTab || 'models';
  var subTabSectionToggle = (opts && opts.sectionToggle) || '';
  var bar = document.createElement('div');
  bar.className = 'agy-hf-subtabs';
  bar.setAttribute('role', 'tablist');
  bar.setAttribute('data-agy-hf-subtabs', '1');

  function addTab(id, label, showDot, dotKind) {
    var isAct = active === id;
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-hf-subtab' + (isAct ? ' active' : '');
    btn.setAttribute('role', 'tab');
    btn.setAttribute('aria-selected', isAct ? 'true' : 'false');
    btn.setAttribute('data-agy-hf-subtab', id);
    var txt = document.createElement('span');
    txt.textContent = label;
    btn.appendChild(txt);
    if (showDot) {
      var dot = document.createElement('span');
      dot.className = 'agy-hf-subtab-dot ' + dotKind;
      dot.setAttribute('aria-hidden', 'true');
      btn.appendChild(dot);
    }
    var toggleSubDest = localHfState.activeSubTab === 'engines' ? 'gallery' : 'engines';
    btn.addEventListener('click', function () {
      if (active === id) {
        if (subTabSectionToggle === 'engines') {
          switchLocalSubTab(toggleSubDest);
        }
        return;
      }
      switchLocalSubTab(id);
    });
    bar.appendChild(btn);
  }

  addTab('models', 'My Models', false, '');
  addTab('gallery', 'Gallery', false, '');
  var engShowDot = false;
  var engDotKind = '';
  if (info.isInstallingAny) {
    engShowDot = true;
    engDotKind = 'accent';
  } else if (!info.anyRuntimeInstalled || info.rt.needsRepair) {
    engShowDot = true;
    engDotKind = 'warn';
  }
  addTab('engines', 'Engines', engShowDot, engDotKind);
  body.appendChild(bar);
}

function renderLocalModelsSubTab(body, data) {
  var dev = getDeviceInfo(data);
  var info = getLocalEngineSummary(data);
  var rt = info.rt;
  var liteRt = info.liteRt;
  var npuInfo = rt.npu || getNpuInfo(data);
  var srv = getServerInfo(data);
  var isStarting = localHfState.serverStarting || srv.state === 'starting';
  var serverStatus = isStarting ? 'starting' : srv.state;
  var activeId = isStarting
    ? String(localHfState.startingModelId || srv.activeModelId || '')
    : srv.activeModelId;

  // 1. Compact System Status Ribbon
  var ribbon = document.createElement('div');
  ribbon.className = 'agy-hf-ribbon';

  var ribbonTop = document.createElement('div');
  ribbonTop.className = 'agy-hf-ribbon-top';

  var summary = document.createElement('div');
  summary.className = 'agy-hf-ribbon-summary';
  var summaryParts = [];
  if (info.isDesk) {
    var deskGpu = getDesktopGpuInfo(data);
    if (deskGpu.detected && deskGpu.name) {
      summaryParts.push(deskGpu.vramTotalMb > 0 ? (deskGpu.name + ' ' + formatGb(deskGpu.vramTotalMb) + ' VRAM') : deskGpu.name);
    } else if (dev.totalRamMb > 0) {
      summaryParts.push(formatGb(dev.availRamMb) + ' RAM free');
    }
  } else {
    if (dev.totalRamMb > 0) {
      summaryParts.push(formatGb(dev.availRamMb) + ' RAM free');
    }
    if (dev.freeStorageMb > 0) {
      summaryParts.push(formatGb(dev.freeStorageMb) + ' disk');
    }
  }
  summary.textContent = summaryParts.join('  \u00b7  ');
  ribbonTop.appendChild(summary);

  if (info.isDesk) {
    var deskGpuChip = getDesktopGpuInfo(data);
    if (deskGpuChip.detected && deskGpuChip.name) {
      var gpuChip = document.createElement('span');
      gpuChip.className = 'agy-hf-ribbon-npu';
      gpuChip.setAttribute('data-agy-hf-gpu-info', '1');
      gpuChip.textContent = deskGpuChip.cuda ? 'CUDA GPU' : (deskGpuChip.vulkan ? 'Vulkan GPU' : 'GPU');
      ribbonTop.appendChild(gpuChip);
    }
  } else if (!info.isWin && npuInfo.hardwareDetected) {
    var npuChip = document.createElement('span');
    npuChip.className = 'agy-hf-ribbon-npu';
    npuChip.setAttribute('data-agy-hf-npu-info', '1');
    npuChip.textContent = npuInfo.name || 'NPU';
    ribbonTop.appendChild(npuChip);
  }

  var engLink = document.createElement('button');
  engLink.type = 'button';
  engLink.className = 'agy-hf-link-btn';
  engLink.setAttribute('data-agy-hf-open-engines', '1');
  engLink.textContent = 'Engines \u203a';
  engLink.addEventListener('click', function () {
    switchLocalSubTab('engines');
  });
  ribbonTop.appendChild(engLink);
  ribbon.appendChild(ribbonTop);

  // Setup / Active / Error status strip
  var strip = null;
  if (!info.anyRuntimeInstalled) {
    strip = document.createElement('div');
    strip.className = 'agy-hf-setup-strip warn';
    strip.setAttribute('data-agy-hf-setup-strip', '1');
    var stripTxt = document.createElement('span');
    stripTxt.className = 'agy-hf-setup-text';
    stripTxt.textContent = info.isWin ? 'llama.cpp not installed yet' : 'LiteRT-LM & llama.cpp not installed yet';
    strip.appendChild(stripTxt);
    var setupBtn = document.createElement('button');
    setupBtn.type = 'button';
    setupBtn.className = 'agy-hf-strip-btn';
    setupBtn.setAttribute('data-agy-hf-setup-btn', '1');
    setupBtn.textContent = 'Setup';
    setupBtn.addEventListener('click', function () {
      switchLocalSubTab('engines');
    });
    strip.appendChild(setupBtn);
  } else if (rt.needsRepair) {
    strip = document.createElement('div');
    strip.className = 'agy-hf-setup-strip warn';
    strip.setAttribute('data-agy-hf-setup-strip', '1');
    var stripTxt = document.createElement('span');
    stripTxt.className = 'agy-hf-setup-text';
    stripTxt.textContent = 'llama.cpp needs repair';
    strip.appendChild(stripTxt);
    var repairLink = document.createElement('button');
    repairLink.type = 'button';
    repairLink.className = 'agy-hf-strip-btn';
    repairLink.textContent = 'Repair';
    repairLink.addEventListener('click', function () {
      switchLocalSubTab('engines');
    });
    strip.appendChild(repairLink);
  } else if (isStarting && activeId) {
    strip = document.createElement('div');
    strip.className = 'agy-hf-setup-strip accent';
    strip.setAttribute('data-agy-hf-active-strip', '1');
    var stripTxt = document.createElement('span');
    stripTxt.className = 'agy-hf-setup-text';
    stripTxt.textContent = 'Starting: ' + (resolveModelDisplayName(data, activeId) || activeId) + '...';
    strip.appendChild(stripTxt);
    var stopBtn = document.createElement('button');
    stopBtn.type = 'button';
    stopBtn.className = 'agy-hf-strip-btn';
    stopBtn.disabled = localHfState.serverStopping;
    stopBtn.textContent = localHfState.serverStopping ? 'Stopping...' : 'Stop';
    stopBtn.addEventListener('click', triggerStopServerAction);
    strip.appendChild(stopBtn);
  } else if (srv.running && srv.activeModelId) {
    strip = document.createElement('div');
    strip.className = 'agy-hf-setup-strip fit';
    strip.setAttribute('data-agy-hf-active-strip', '1');
    var stripTxt = document.createElement('span');
    stripTxt.className = 'agy-hf-setup-text';
    var engPart = srv.engine === 'litert-lm'
      ? 'LiteRT-LM'
      : (srv.engine === 'llama.cpp' ? 'llama.cpp' : '');
    var bePart = srv.npuActive ? 'NPU' : (srv.loadedBackend ? String(srv.loadedBackend).toUpperCase() : '');
    var activeMeta = [engPart, bePart].filter(Boolean).join(' \u00b7 ');
    stripTxt.textContent = 'Active: ' + (srv.activeModelName || srv.activeModelId) + (activeMeta ? (' \u00b7 ' + activeMeta) : '');
    strip.appendChild(stripTxt);
    var stopBtn2 = document.createElement('button');
    stopBtn2.type = 'button';
    stopBtn2.className = 'agy-hf-strip-btn';
    stopBtn2.disabled = localHfState.serverStopping;
    stopBtn2.textContent = localHfState.serverStopping ? 'Stopping...' : 'Stop';
    stopBtn2.addEventListener('click', triggerStopServerAction);
    strip.appendChild(stopBtn2);
  } else if (serverStatus === 'error' && srv.lastError) {
    strip = document.createElement('div');
    strip.className = 'agy-hf-setup-strip err';
    var stripTxt = document.createElement('span');
    stripTxt.className = 'agy-hf-setup-text';
    var errShort = String(srv.lastError);
    if (errShort.length > 68) errShort = errShort.slice(0, 65) + '...';
    stripTxt.textContent = errShort;
    strip.appendChild(stripTxt);
    var logBtn = document.createElement('button');
    logBtn.type = 'button';
    logBtn.className = 'agy-hf-strip-btn';
    logBtn.textContent = 'Logs';
    logBtn.addEventListener('click', function () {
      localHfState.serverLogOpen = true;
      switchLocalSubTab('engines');
    });
    strip.appendChild(logBtn);
  }
  if (strip) ribbon.appendChild(strip);
  body.appendChild(ribbon);

  // 2. Installed Models Header Row
  var downloaded = getDownloadedModels(data);
  var dlKeys = Object.keys(localHfState.activeDownloads);
  var secHead = document.createElement('div');
  secHead.className = 'agy-hf-section-head';

  var secTitleWrap = document.createElement('div');
  secTitleWrap.className = 'agy-hf-section-title-wrap';
  var secTitle = document.createElement('span');
  secTitle.className = 'agy-hf-section-title';
  secTitle.textContent = 'Installed Models';
  secTitleWrap.appendChild(secTitle);
  if (downloaded.length > 0) {
    var secCount = document.createElement('span');
    secCount.className = 'agy-hf-section-count';
    secCount.textContent = '(' + downloaded.length + ')';
    secTitleWrap.appendChild(secCount);
  }
  secHead.appendChild(secTitleWrap);

  var secActions = document.createElement('div');
  secActions.className = 'agy-hf-section-actions';

  if (!info.isDesk) {
    var importBtn = document.createElement('button');
    importBtn.type = 'button';
    importBtn.className = 'agy-hf-pill-action-primary';
    importBtn.setAttribute('data-agy-hf-open-storage', '1');
    importBtn.disabled = localHfState.localImporting;
    importBtn.appendChild(createLocalSvgIcon('plus'));
    var importTxt = document.createElement('span');
    importTxt.textContent = localHfState.localImporting ? 'Opening...' : 'Import';
    importBtn.appendChild(importTxt);
    importBtn.addEventListener('click', triggerOpenLocalModelPicker);
    secActions.appendChild(importBtn);
  }

  var scanIconBtn = document.createElement('button');
  scanIconBtn.type = 'button';
  scanIconBtn.className = 'agy-hf-icon-btn';
  scanIconBtn.setAttribute('data-agy-hf-scan-storage', '1');
  scanIconBtn.setAttribute('aria-label', info.isDesk ? 'Scan Local Folders' : 'Scan Storage');
  scanIconBtn.title = isRemoteLocalAiMode()
    ? 'Scan Desktop folders (Paragrav models, Downloads, Documents, Models, LM Studio) for .gguf files'
    : (info.isWin
        ? 'Scan Windows folders for .gguf files'
        : 'Scan storage for .litertlm, .litert, or .gguf files');
  scanIconBtn.disabled = localHfState.storageScanLoading;
  scanIconBtn.appendChild(createLocalSvgIcon('scan'));
  scanIconBtn.addEventListener('click', triggerScanExternalStorage);
  secActions.appendChild(scanIconBtn);

  secHead.appendChild(secActions);
  body.appendChild(secHead);

  if (localHfState.localImportMsg) {
    var impMsg = document.createElement('div');
    impMsg.className = 'agy-ai-status ok';
    impMsg.textContent = localHfState.localImportMsg;
    body.appendChild(impMsg);
  }

  if (localHfState.storageScanOpen) {
    renderRecommendedStorageSection(body, data);
  }

  if (dlKeys.length > 0) {
    renderRecommendedActiveDownloadCards(body);
  }

  // Installed model cards
  downloaded.forEach(function (m) {
    if (!m) return;
    var id = String(m.id || m.modelId || '');
    if (!id) return;
    var modelFormat = resolveModelFormatId(m);
    var modelIsLiteRt = isLiteRtModelFormat(modelFormat);
    var modelIsExternal = isExternalLinkedModel(m);
    var isLoaded = srv.running && !isStarting && srv.activeModelId === id;
    var isStartingThis = isStarting && activeId === id;

    var card = document.createElement('div');
    card.className = 'agy-hf-model-card';
    card.setAttribute('data-agy-hf-local-model', id);

    card.appendChild(createFormatTile(modelFormat));

    var modelBody = document.createElement('div');
    modelBody.className = 'agy-hf-model-body';

    var titleRow = document.createElement('div');
    titleRow.className = 'agy-hf-model-title-row';
    var nameEl = document.createElement('div');
    nameEl.className = 'agy-hf-model-title';
    nameEl.textContent = stripRedundantFormatSuffix(m.displayName || m.name || m.filename || id);
    titleRow.appendChild(nameEl);

    var statusInline = document.createElement('span');
    statusInline.className = 'agy-hf-status-inline';
    var statusDot = document.createElement('span');
    var statusLbl = document.createElement('span');
    if (isStartingThis) {
      statusDot.className = 'agy-hf-status-dot accent';
      statusLbl.textContent = 'Starting';
    } else if (isLoaded) {
      statusDot.className = 'agy-hf-status-dot fit';
      statusLbl.textContent = localHfState.restartRequired ? 'Active \u00b7 Reload' : 'Active';
    } else {
      statusDot.className = 'agy-hf-status-dot muted';
      statusLbl.textContent = 'Ready';
    }
    statusInline.appendChild(statusDot);
    statusInline.appendChild(statusLbl);
    titleRow.appendChild(statusInline);
    modelBody.appendChild(titleRow);

    var metaParts = [];
    metaParts.push(modelFormat === 'litertlm' ? 'LiteRT-LM' : (modelFormat === 'litert' ? 'LiteRT' : 'GGUF'));
    var quant = m.quant || m.quantization || '';
    if (quant) metaParts.push(String(quant));
    var szMb = m.sizeMb !== undefined ? Number(m.sizeMb) : (Number(m.sizeBytes || 0) / (1024 * 1024));
    if (szMb > 0) metaParts.push(formatMb(szMb, false));
    if (m.targetLabel && m.targetLabel !== 'CPU / GPU') metaParts.push(String(m.targetLabel));
    else metaParts.push(modelIsLiteRt ? 'NPU' : 'CPU');
    if (modelIsExternal) metaParts.push('Storage');
    var compat = normalizeCompatibility(m.compatibility, szMb, dev.totalRamMb, dev.availRamMb);
    if (compat.cls === 'tight' || compat.cls === 'too-large') {
      metaParts.push(shortCompatLabel(compat.cls));
    }
    var metaEl = document.createElement('div');
    metaEl.className = 'agy-hf-model-meta';
    metaEl.textContent = metaParts.join(' \u00b7 ');
    modelBody.appendChild(metaEl);
    card.appendChild(modelBody);

    var cardActions = document.createElement('div');
    cardActions.className = 'agy-hf-model-actions';

    if (isRemoteLocalAiMode()) {
      var modelEnabledCard = (m.enabled !== undefined) ? Boolean(m.enabled) : !Boolean(m.disabled);
      var togCardBtn = document.createElement('button');
      togCardBtn.type = 'button';
      togCardBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-hf-toggle-btn ' + (modelEnabledCard ? 'enabled' : 'disabled');
      togCardBtn.setAttribute('data-agy-hf-toggle-model', id);
      togCardBtn.setAttribute('aria-pressed', modelEnabledCard ? 'true' : 'false');
      togCardBtn.disabled = Boolean(localHfState.togglingModels[id]);
      togCardBtn.textContent = localHfState.togglingModels[id]
        ? 'Saving...'
        : (modelEnabledCard ? 'Enabled' : 'Disabled');
      togCardBtn.title = modelEnabledCard
        ? 'Disable this local model in Desktop Model Picker'
        : 'Enable this local model in Desktop Model Picker';
      togCardBtn.addEventListener('click', function () {
        toggleRemoteLocalModelEnabled(id, !modelEnabledCard, m.displayName || m.filename || id);
      });
      cardActions.appendChild(togCardBtn);
    }

    var startBtn = document.createElement('button');
    startBtn.type = 'button';
    startBtn.className = 'agy-ai-btn agy-ai-btn-sm' + ((isLoaded || isStartingThis) ? '' : ' agy-ai-btn-primary');
    startBtn.setAttribute('data-agy-hf-start-model', id);
    startBtn.disabled = isStartingThis || isLoaded;
    startBtn.textContent = isStartingThis ? 'Starting...' : (isLoaded ? 'Loaded' : 'Load');
    startBtn.addEventListener('click', function () {
      triggerStartLocalModel(m, null);
    });
    cardActions.appendChild(startBtn);

    var moreBtn = document.createElement('button');
    moreBtn.type = 'button';
    moreBtn.className = 'agy-hf-more-btn';
    moreBtn.setAttribute('data-agy-hf-model-menu', id);
    moreBtn.setAttribute('aria-label', 'More actions');
    moreBtn.appendChild(createLocalSvgIcon('more-v'));
    moreBtn.addEventListener('click', function () {
      openLocalModelActionsSheet(m, { isLoaded: isLoaded, isStarting: isStartingThis });
    });
    cardActions.appendChild(moreBtn);
    card.appendChild(cardActions);

    body.appendChild(card);
  });

  // Desktop Ollama panel (Windows Desktop & Remote Desktop Control)
  if (info.isDesk) {
    var gpuInfoO = getDesktopGpuInfo(data);
    if (gpuInfoO.ollamaInstalled || gpuInfoO.ollamaRunning || gpuInfoO.ollamaModels.length > 0 || isRemoteLocalAiMode()) {
      var oWrap = document.createElement('div');
      oWrap.className = 'agy-ai-section agy-hf-card';
      oWrap.setAttribute('data-testid', 'agy-remote-ollama-panel');
      var oHead = document.createElement('div');
      oHead.className = 'agy-hf-card-head';
      var oLbl = document.createElement('span');
      oLbl.className = 'agy-ai-label';
      oLbl.textContent = 'Desktop Ollama';
      oHead.appendChild(oLbl);
      if (!isRemoteLocalAiMode() || gpuInfoO.ollamaRunning || gpuInfoO.ollamaInstalled) {
        oHead.appendChild(createHfBadge(
          gpuInfoO.ollamaRunning
            ? ('Running \u00b7 ' + gpuInfoO.ollamaModels.length + ' model' + (gpuInfoO.ollamaModels.length === 1 ? '' : 's'))
            : (gpuInfoO.ollamaInstalled ? 'Installed (Stopped)' : 'Not detected'),
          gpuInfoO.ollamaRunning ? 'fit' : 'muted'
        ));
      }
      var oRefBtn = document.createElement('button');
      oRefBtn.type = 'button';
      oRefBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      oRefBtn.setAttribute('data-agy-hf-refresh-ollama', '1');
      oRefBtn.disabled = localHfState.ollamaRefreshing;
      oRefBtn.textContent = localHfState.ollamaRefreshing ? 'Checking...' : 'Refresh Ollama';
      oRefBtn.addEventListener('click', function () {
        if (isRemoteLocalAiMode()) {
          triggerRefreshDesktopOllama();
          return;
        }
        if (localHfState.ollamaRefreshing) return;
        localHfState.ollamaRefreshing = true;
        rerenderLocalHf();
        fetchLocalLlmState(true);
        localHfState.ollamaRefreshing = false;
      });
      oHead.appendChild(oRefBtn);
      oWrap.appendChild(oHead);

      if (gpuInfoO.ollamaModels.length === 0) {
        var oEmpty = document.createElement('div');
        oEmpty.className = 'agy-ai-hint';
        oEmpty.textContent = gpuInfoO.ollamaRunning
          ? 'Ollama is running on Desktop (' + gpuInfoO.ollamaBaseUrl + ') with no models pulled yet.'
          : 'Ollama is not running on Desktop. Start Ollama on Desktop and tap Refresh Ollama to list its models.';
        oWrap.appendChild(oEmpty);
      } else {
        gpuInfoO.ollamaModels.forEach(function (om) {
          if (!om || !om.name) return;
          var oRow = document.createElement('div');
          oRow.className = 'agy-hf-file-row';
          var oInfo = document.createElement('div');
          oInfo.className = 'agy-hf-file-info';
          var oName = document.createElement('div');
          oName.className = 'agy-hf-file-name';
          oName.textContent = String(om.name);
          oInfo.appendChild(oName);
          var oPills = document.createElement('div');
          oPills.className = 'agy-hf-pills';
          oPills.appendChild(createHfBadge('Ollama', 'accent'));
          if (om.parameterSize) oPills.appendChild(createHfBadge(String(om.parameterSize), 'muted'));
          if (om.quantizationLevel) oPills.appendChild(createHfBadge(String(om.quantizationLevel), 'muted'));
          if (om.sizeMb > 0) oPills.appendChild(createHfBadge(formatMb(om.sizeMb, false), 'muted'));
          oInfo.appendChild(oPills);
          oRow.appendChild(oInfo);
          oWrap.appendChild(oRow);
        });
      }
      body.appendChild(oWrap);
    }
    appendDesktopStrataPanel(body, gpuInfoO, false);
  }

  // Dashed Add Zone
  var dropZone = document.createElement('div');
  dropZone.className = 'agy-hf-drop-zone';
  var dropBtn = document.createElement('button');
  dropBtn.type = 'button';
  dropBtn.className = 'agy-hf-drop-btn';
  dropBtn.setAttribute('data-agy-hf-drop-add', '1');
  dropBtn.disabled = localHfState.localImporting;
  var dropIcon = document.createElement('span');
  dropIcon.className = 'agy-hf-drop-icon';
  dropIcon.appendChild(createLocalSvgIcon(info.isDesk ? 'scan' : 'plus'));
  dropBtn.appendChild(dropIcon);
  var dropTxt = document.createElement('span');
  dropTxt.textContent = info.isDesk
    ? (isRemoteLocalAiMode() ? 'Scan Desktop Disk for .gguf models' : 'Scan Local Folders for .gguf models')
    : (localHfState.localImporting ? 'Opening storage...' : 'Add .litertlm, .litert, or .gguf from storage');
  dropBtn.appendChild(dropTxt);
  dropBtn.addEventListener('click', info.isDesk ? triggerScanExternalStorage : triggerOpenLocalModelPicker);
  dropZone.appendChild(dropBtn);

  var dropLink = document.createElement('button');
  dropLink.type = 'button';
  dropLink.className = 'agy-hf-drop-link';
  dropLink.setAttribute('data-agy-hf-goto-gallery', '1');
  dropLink.textContent = 'or Browse Hugging Face Gallery \u2192';
  dropLink.addEventListener('click', function () {
    switchLocalSubTab('gallery');
  });
  dropZone.appendChild(dropLink);
  body.appendChild(dropZone);

  // 3. Quick Settings Grouped Card
  var curSettings = getSettingsFromState(data);
  var qsTitle = document.createElement('div');
  qsTitle.className = 'agy-hf-section-title';
  qsTitle.style.marginTop = '4px';
  qsTitle.textContent = 'Quick Settings';
  body.appendChild(qsTitle);

  var groupCard = document.createElement('div');
  groupCard.className = 'agy-hf-group-card';

  function addGroupRow(rowTitle, valText, attrName, onClick) {
    var rowBtn = document.createElement('button');
    rowBtn.type = 'button';
    rowBtn.className = 'agy-hf-group-row';
    if (attrName) rowBtn.setAttribute(attrName, '1');
    var lbl = document.createElement('span');
    lbl.className = 'agy-hf-group-lbl';
    lbl.textContent = rowTitle;
    rowBtn.appendChild(lbl);
    var right = document.createElement('span');
    right.className = 'agy-hf-group-right';
    if (valText) {
      var val = document.createElement('span');
      val.className = 'agy-hf-group-val';
      val.textContent = valText;
      right.appendChild(val);
    }
    right.appendChild(createLocalSvgIcon('chevron-right'));
    rowBtn.appendChild(right);
    rowBtn.addEventListener('click', onClick);
    groupCard.appendChild(rowBtn);
  }

  var backendSummary = '';
  var curLrBe = String(curSettings.liteRtBackend || 'npu').toLowerCase();
  var llamaBe = String(curSettings.backend || localHfState.selectedBackend || 'cpu').toLowerCase();
  if (info.isDesk) {
    var dGpuSum = getDesktopGpuInfo(data);
    var effDeskBe = (llamaBe === 'cpu' && !info.rt.installed) ? dGpuSum.recommendedBackend : llamaBe;
    backendSummary = formatBackendLabel(effDeskBe, npuInfo);
  } else if (!info.anyRuntimeInstalled) {
    backendSummary = 'Not set';
  } else if (liteRt.installed && !rt.installed) {
    backendSummary = curLrBe === 'npu' ? 'NPU (Auto)' : formatBackendLabel(curLrBe, npuInfo);
  } else if (rt.installed && !liteRt.installed) {
    backendSummary = formatBackendLabel(llamaBe, npuInfo);
  } else {
    var lrShort = curLrBe === 'npu' ? 'NPU' : curLrBe.toUpperCase();
    backendSummary = 'NPU / ' + formatBackendLabel(llamaBe, npuInfo) + ' (' + lrShort + ')';
  }
  addGroupRow('Active Backend', backendSummary, 'data-agy-hf-quick-backend', function () {
    openQuickBackendSheet(data);
  });
  addGroupRow('Context Length', String(Number(curSettings.contextSize || 8192)) + ' tokens', 'data-agy-hf-quick-context', function () {
    openQuickContextSheet(data);
  });
  addGroupRow('More Engine Settings', '', 'data-agy-hf-quick-more-settings', function () {
    switchLocalSubTab('engines', { openSettings: true });
  });
  body.appendChild(groupCard);
}

function renderLocalGallerySubTab(body, data) {
  var dev = getDeviceInfo(data);
  var dlKeys = Object.keys(localHfState.activeDownloads);
  var renderExpandedRepoFiles = createGalleryRepoFilesRenderer(data, dev);
  var toggleInspectRepoFiles = createGalleryRepoInspector();
  var runSearch = createGallerySearchRunner();

  if (dlKeys.length > 0) {
    var firstId = dlKeys[0];
    var firstDl = localHfState.activeDownloads[firstId];
    var dlBanner = document.createElement('button');
    dlBanner.type = 'button';
    dlBanner.className = 'agy-hf-dl-ribbon';
    dlBanner.setAttribute('data-agy-hf-dl-ribbon', '1');
    var dlBannerTxt = document.createElement('span');
    dlBannerTxt.className = 'agy-hf-dl-ribbon-txt';
    var dlPct = computeDownloadPercent(firstDl);
    dlBannerTxt.textContent = 'Downloading ' + String(firstDl && (firstDl.displayName || firstDl.filename) || 'model') + ' \u00b7 ' + dlPct + '%';
    dlBanner.appendChild(dlBannerTxt);
    var dlBannerLink = document.createElement('span');
    dlBannerLink.className = 'agy-hf-dl-ribbon-link';
    dlBannerLink.textContent = 'View \u203a';
    dlBanner.appendChild(dlBannerLink);
    dlBanner.addEventListener('click', function () {
      switchLocalSubTab('models');
    });
    body.appendChild(dlBanner);
  }

  // Search row with icon and full readable placeholder
  var searchRow = document.createElement('div');
  searchRow.className = 'agy-hf-flat-search-row';
  var searchWrap = document.createElement('div');
  searchWrap.className = 'agy-hf-flat-search-wrap';
  var searchIcon = document.createElement('span');
  searchIcon.className = 'agy-hf-flat-search-icon';
  searchIcon.appendChild(createLocalSvgIcon('search'));
  searchWrap.appendChild(searchIcon);

  var searchInput = document.createElement('input');
  searchInput.type = 'text';
  searchInput.className = 'agy-hf-flat-search-input';
  searchInput.setAttribute('data-agy-hf-search', '1');
  searchInput.placeholder = 'Search Hugging Face models...';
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
  searchInput.addEventListener('keydown', function (ev) {
    if (ev.key === 'Enter') {
      ev.preventDefault();
      runSearch();
    }
  });
  searchWrap.appendChild(searchInput);

  if (localHfState.searchQuery) {
    var clearBtn = document.createElement('button');
    clearBtn.type = 'button';
    clearBtn.className = 'agy-hf-flat-search-clear';
    clearBtn.setAttribute('aria-label', 'Clear search');
    clearBtn.appendChild(createLocalSvgIcon('close'));
    clearBtn.addEventListener('click', function () {
      localHfState.searchQuery = '';
      localHfState.searchResults = null;
      localHfState.searchError = '';
      localHfState.expandedRepoId = '';
      rerenderLocalHf();
    });
    searchWrap.appendChild(clearBtn);
  }
  searchRow.appendChild(searchWrap);

  var searchBtn = document.createElement('button');
  searchBtn.type = 'button';
  searchBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary agy-hf-flat-search-btn';
  searchBtn.setAttribute('data-agy-hf-search-btn', '1');
  searchBtn.disabled = localHfState.searchLoading;
  searchBtn.textContent = localHfState.searchLoading ? '...' : 'Search';
  searchBtn.addEventListener('click', runSearch);
  searchRow.appendChild(searchBtn);
  body.appendChild(searchRow);

  // Filter & Sort row
  var filterBar = document.createElement('div');
  filterBar.className = 'agy-hf-flat-filter-bar';
  var filterRow = document.createElement('div');
  filterRow.className = 'agy-hf-flat-chips';
  filterRow.setAttribute('data-agy-hf-format-filters', '1');
  var isDeskGallery = isDesktopTargetMode();
  var filterChips = isDeskGallery
    ? [
        { id: 'all', label: 'All' },
        { id: 'gguf', label: 'GGUF' }
      ]
    : [
        { id: 'all', label: 'All' },
        { id: 'litert', label: 'LiteRT / NPU' },
        { id: 'gguf', label: 'GGUF' }
      ];
  if (isDeskGallery && localHfState.galleryFormatFilter === 'litert') {
    localHfState.galleryFormatFilter = 'all';
  }
  filterChips.forEach(function (flt) {
    var chip = document.createElement('button');
    chip.type = 'button';
    chip.className = 'agy-hf-flat-chip' + (localHfState.galleryFormatFilter === flt.id ? ' active' : '');
    chip.setAttribute('data-agy-hf-format-filter', flt.id);
    chip.textContent = flt.label;
    chip.addEventListener('click', function () {
      if (localHfState.galleryFormatFilter === flt.id) return;
      localHfState.galleryFormatFilter = flt.id;
      if (localHfState.searchQuery.trim() && localHfState.searchResults !== null) {
        runSearch();
      } else {
        rerenderLocalHf();
      }
    });
    filterRow.appendChild(chip);
  });
  filterBar.appendChild(filterRow);

  if (localHfState.searchResults === null) {
    var sortBtn = document.createElement('button');
    sortBtn.type = 'button';
    sortBtn.className = 'agy-hf-sort-btn';
    sortBtn.setAttribute('data-agy-hf-gallery-sort', '1');
    sortBtn.textContent = localHfState.gallerySort === 'size' ? 'Size \u2191' : 'Fit \u2193';
    sortBtn.title = localHfState.gallerySort === 'size' ? 'Sorted by smallest size' : 'Sorted by RAM fit';
    sortBtn.addEventListener('click', function () {
      localHfState.gallerySort = localHfState.gallerySort === 'size' ? 'fit' : 'size';
      rerenderLocalHf();
    });
    filterBar.appendChild(sortBtn);
  }
  body.appendChild(filterBar);

  if (localHfState.searchError) {
    var sErr = document.createElement('div');
    sErr.className = 'agy-ai-status err';
    sErr.textContent = localHfState.searchError;
    body.appendChild(sErr);
  }

  var list = document.createElement('div');
  list.className = 'agy-hf-flat-list';

  if (localHfState.searchResults !== null) {
    if (localHfState.searchResults.length === 0 && !localHfState.searchLoading) {
      var noRes = document.createElement('div');
      noRes.className = 'agy-ai-hint agy-hf-flat-empty';
      noRes.textContent = 'No matching repositories found (.litertlm, .litert, .gguf).';
      list.appendChild(noRes);
    } else {
      localHfState.searchResults.forEach(function (repo) {
        if (!repo) return;
        var repoId = String(repo.repoId || repo.id || '');
        if (!repoId) return;
        var wrap = document.createElement('div');
        wrap.className = 'agy-hf-flat-row-wrap';
        wrap.setAttribute('data-agy-hf-repo', repoId);

        var row = document.createElement('div');
        row.className = 'agy-hf-flat-row';

        var hasLiteRt = Boolean(repo.npuReady || (Array.isArray(repo.formats) && repo.formats.indexOf('litertlm') !== -1));
        var hasGguf = Boolean(Array.isArray(repo.formats) && repo.formats.indexOf('gguf') !== -1);
        var repoFmt = hasLiteRt ? 'litertlm' : 'gguf';
        row.appendChild(createFormatTile(repoFmt));

        var infoWrap = document.createElement('div');
        infoWrap.className = 'agy-hf-flat-info';
        var titleLine = document.createElement('div');
        titleLine.className = 'agy-hf-flat-title-line';
        var titleEl = document.createElement('span');
        titleEl.className = 'agy-hf-flat-title';
        titleEl.textContent = repoId;
        titleLine.appendChild(titleEl);
        if (repo.gated) {
          var gatedLbl = document.createElement('span');
          gatedLbl.className = 'agy-hf-status-inline tight';
          gatedLbl.textContent = 'Gated';
          titleLine.appendChild(gatedLbl);
        }
        infoWrap.appendChild(titleLine);

        var subParts = [];
        if (hasLiteRt) subParts.push('LiteRT NPU');
        if (hasGguf) subParts.push('GGUF');
        subParts.push(formatCount(repo.downloads) + ' downloads');
        subParts.push(formatCount(repo.likes) + ' likes');
        var subEl = document.createElement('div');
        subEl.className = 'agy-hf-flat-sub';
        subEl.textContent = subParts.join(' \u00b7 ');
        infoWrap.appendChild(subEl);
        row.appendChild(infoWrap);

        var flatActions = document.createElement('div');
        flatActions.className = 'agy-hf-flat-actions';
        var isExpanded = localHfState.expandedRepoId === repoId;
        var inspectBtn = document.createElement('button');
        inspectBtn.type = 'button';
        inspectBtn.className = 'agy-hf-inspect-pill';
        inspectBtn.setAttribute('data-agy-hf-inspect-repo', repoId);
        inspectBtn.textContent = isExpanded ? 'Hide' : 'Files';
        inspectBtn.addEventListener('click', function () {
          toggleInspectRepoFiles(repoId);
        });
        flatActions.appendChild(inspectBtn);
        row.appendChild(flatActions);

        wrap.appendChild(row);
        if (isExpanded) {
          renderExpandedRepoFiles(wrap, repoId);
        }
        list.appendChild(wrap);
      });
    }
  } else {
    var curatedAll = getCuratedModels(data);
    var activeFilter = localHfState.galleryFormatFilter || 'all';
    var filtered = curatedAll.filter(function (c) {
      if (!c) return false;
      var cFmt = resolveModelFormatId(c);
      if (activeFilter === 'litert') return isLiteRtModelFormat(cFmt);
      if (activeFilter === 'gguf') return cFmt === 'gguf';
      return true;
    });
    var curated = sortCuratedModels(filtered, dev, localHfState.gallerySort || 'fit');
    if (curated.length === 0) {
      var noCur = document.createElement('div');
      noCur.className = 'agy-ai-hint agy-hf-flat-empty';
      noCur.textContent = 'No curated models match this filter.';
      list.appendChild(noCur);
    } else {
      curated.forEach(function (c) {
        if (!c) return;
        var repoId = String(c.repoId || '');
        var filename = String(c.filename || '');
        var cFmt = resolveModelFormatId(c);
        var cIsLiteRt = isLiteRtModelFormat(cFmt);
        var cMb = c.sizeMb !== undefined ? Number(c.sizeMb) : (Number(c.sizeBytes || 0) / (1024 * 1024));
        var cCompat = normalizeCompatibility(c.compatibility, cMb, dev.totalRamMb, dev.availRamMb);
        var downloaded = Boolean(c.downloaded) || isModelDownloaded(data, repoId, filename);
        var downloading = !downloaded && isModelDownloading(repoId, filename);

        var wrap = document.createElement('div');
        wrap.className = 'agy-hf-flat-row-wrap';
        wrap.setAttribute('data-agy-hf-curated', repoId);

        var row = document.createElement('div');
        row.className = 'agy-hf-flat-row';
        row.appendChild(createFormatTile(cFmt));

        var infoWrap = document.createElement('div');
        infoWrap.className = 'agy-hf-flat-info';
        var titleLine = document.createElement('div');
        titleLine.className = 'agy-hf-flat-title-line';
        var titleEl = document.createElement('span');
        titleEl.className = 'agy-hf-flat-title';
        titleEl.textContent = stripRedundantFormatSuffix(c.displayName || c.name || repoId);
        titleLine.appendChild(titleEl);

        var compatInline = document.createElement('span');
        compatInline.className = 'agy-hf-status-inline ' + cCompat.cls;
        var cDot = document.createElement('span');
        cDot.className = 'agy-hf-status-dot ' + cCompat.cls;
        compatInline.appendChild(cDot);
        var cLbl = document.createElement('span');
        cLbl.textContent = shortCompatLabel(cCompat.cls);
        compatInline.appendChild(cLbl);
        titleLine.appendChild(compatInline);
        infoWrap.appendChild(titleLine);

        var subParts = [];
        var cQuant = c.quant || c.quantization || '';
        if (cQuant) subParts.push(String(cQuant));
        if (cMb > 0) subParts.push(formatMb(cMb, false));
        if (c.npuReady) subParts.push('NPU');
        if (c.recommended) subParts.push('Best fit');
        var subEl = document.createElement('div');
        subEl.className = 'agy-hf-flat-sub';
        subEl.textContent = subParts.join(' \u00b7 ');
        infoWrap.appendChild(subEl);
        row.appendChild(infoWrap);

        var flatActions = document.createElement('div');
        flatActions.className = 'agy-hf-flat-actions';

        var getBtn = document.createElement('button');
        getBtn.type = 'button';
        if (downloaded) {
          getBtn.className = 'agy-hf-get-btn saved';
          getBtn.setAttribute('data-agy-hf-download-curated', repoId);
          getBtn.textContent = 'Saved';
          getBtn.title = 'View in My Models';
          getBtn.addEventListener('click', function () {
            switchLocalSubTab('models');
          });
        } else if (downloading) {
          var activeDlObj = findActiveDownload(repoId, filename);
          var activeDlPct = computeDownloadPercent(activeDlObj);
          getBtn.className = 'agy-hf-get-btn downloading';
          getBtn.setAttribute('data-agy-hf-download-curated', repoId);
          getBtn.textContent = activeDlPct + '%';
          getBtn.title = 'Download in progress — tap to view';
          getBtn.addEventListener('click', function () {
            switchLocalSubTab('models');
          });
        } else {
          getBtn.className = 'agy-hf-get-btn' + (cCompat.cls === 'too-large' ? ' muted' : '');
          getBtn.setAttribute('data-agy-hf-download-curated', repoId);
          getBtn.textContent = 'Get';
          getBtn.addEventListener('click', function () {
            confirmAndDownloadModel(buildCuratedDownloadSpec(c, repoId, filename), cCompat);
          });
        }
        flatActions.appendChild(getBtn);

        var isExpanded = localHfState.expandedRepoId === repoId;
        var moreBtn = document.createElement('button');
        moreBtn.type = 'button';
        moreBtn.className = 'agy-hf-more-btn';
        moreBtn.setAttribute('data-agy-hf-inspect-repo', repoId);
        moreBtn.setAttribute('aria-label', 'Browse files');
        moreBtn.title = isExpanded ? 'Hide files' : 'Browse all variants in ' + repoId;
        moreBtn.appendChild(createLocalSvgIcon('more-h'));
        moreBtn.addEventListener('click', function () {
          toggleInspectRepoFiles(repoId);
        });
        flatActions.appendChild(moreBtn);
        row.appendChild(flatActions);

        wrap.appendChild(row);
        if (isExpanded) {
          renderExpandedRepoFiles(wrap, repoId);
        }
        list.appendChild(wrap);
      });
    }
  }

  body.appendChild(list);
}

function renderLocalEnginesSubTab(body, data) {
  var dev = getDeviceInfo(data);
  var info = getLocalEngineSummary(data);
  var rt = info.rt;
  var liteRt = info.liteRt;
  var srv = getServerInfo(data);
  var npuInfo = rt.npu || getNpuInfo(data);
  var gpuInfo = getDesktopGpuInfo(data);
  var curSettings = getSettingsFromState(data);
  var defaultDeskBackend = gpuInfo.recommendedBackend || 'cpu';
  var activePrefBackend = String(curSettings.backend || localHfState.selectedBackend || (info.isDesk ? defaultDeskBackend : 'cpu')).toLowerCase();
  if (info.isDesk && activePrefBackend === 'cpu' && !localHfState.selectedBackend && (gpuInfo.cuda || (gpuInfo.vulkan && gpuInfo.detected))) {
    activePrefBackend = defaultDeskBackend;
  }
  var isStarting = localHfState.serverStarting || srv.state === 'starting';
  var serverStatus = isStarting ? 'starting' : srv.state;
  var recentLog = (data && data.recentLog)
    ? String(data.recentLog)
    : (data && data.server && data.server.recentLog ? String(data.server.recentLog) : '');

  // 1. Device Overview Card
  var devCard = document.createElement('div');
  devCard.className = 'agy-ai-section agy-hf-card';
  var devHead = document.createElement('div');
  devHead.className = 'agy-hf-card-head';
  var devTitle = document.createElement('div');
  devTitle.className = 'agy-ai-label';
  devTitle.textContent = 'Device Overview';
  devHead.appendChild(devTitle);
  devCard.appendChild(devHead);

  var metrics = document.createElement('div');
  metrics.className = 'agy-hf-metrics';
  var statGrid = document.createElement('div');
  statGrid.className = 'agy-hf-stat-grid';

  // Tile 1: FREE RAM
  var ramTile = document.createElement('div');
  ramTile.className = 'agy-hf-stat-tile';
  var ramLbl = document.createElement('div');
  ramLbl.className = 'agy-hf-stat-label';
  ramLbl.textContent = 'FREE RAM';
  ramTile.appendChild(ramLbl);
  var ramVal = document.createElement('div');
  ramVal.className = 'agy-hf-stat-val';
  ramVal.textContent = formatGb(dev.availRamMb);
  ramTile.appendChild(ramVal);
  var ramSub = document.createElement('div');
  ramSub.className = 'agy-hf-stat-sub';
  ramSub.textContent = 'of ' + formatGb(dev.totalRamMb);
  ramTile.appendChild(ramSub);
  var usedPct = 0;
  if (dev.totalRamMb > 0) {
    usedPct = Math.max(0, Math.min(100, Math.round(((dev.totalRamMb - dev.availRamMb) / dev.totalRamMb) * 100)));
  }
  var barTrack = document.createElement('div');
  barTrack.className = 'agy-hf-progress-track';
  var ramFill = document.createElement('div');
  ramFill.className = 'agy-hf-ram-fill' + (usedPct >= 90 ? ' high' : (usedPct >= 75 ? ' warn' : ''));
  ramFill.style.width = usedPct + '%';
  barTrack.appendChild(ramFill);
  ramTile.appendChild(barTrack);
  var ramPctCap = document.createElement('div');
  ramPctCap.className = 'agy-hf-stat-cap';
  ramPctCap.textContent = (!info.isDesk && dev.swapFreeMb > 0)
    ? (usedPct + '% used \u00b7 swap ' + formatGb(dev.swapFreeMb))
    : (usedPct + '% used');
  ramTile.appendChild(ramPctCap);
  statGrid.appendChild(ramTile);

  // Tile 2: STORAGE
  var stTile = document.createElement('div');
  stTile.className = 'agy-hf-stat-tile';
  var stLbl = document.createElement('div');
  stLbl.className = 'agy-hf-stat-label';
  stLbl.textContent = 'STORAGE';
  stTile.appendChild(stLbl);
  var stVal = document.createElement('div');
  stVal.className = 'agy-hf-stat-val';
  stVal.textContent = formatGb(dev.freeStorageMb);
  stTile.appendChild(stVal);
  var stSub = document.createElement('div');
  stSub.className = 'agy-hf-stat-sub';
  stSub.textContent = 'free space';
  stTile.appendChild(stSub);
  statGrid.appendChild(stTile);

  // Tile 3: GPU / VRAM on Desktop/Remote, NPU on Android
  if (info.isDesk) {
    var gpuTile = document.createElement('div');
    gpuTile.className = 'agy-hf-stat-tile';
    gpuTile.setAttribute('data-testid', 'agy-remote-localai-gpu');
    gpuTile.setAttribute('data-agy-hf-gpu-info', '1');
    var gpuLbl = document.createElement('div');
    gpuLbl.className = 'agy-hf-stat-label';
    gpuLbl.textContent = 'GPU / VRAM';
    gpuTile.appendChild(gpuLbl);
    var gpuVal = document.createElement('div');
    gpuVal.className = 'agy-hf-stat-val';
    gpuVal.textContent = gpuInfo.detected && gpuInfo.name ? gpuInfo.name : 'CPU Only';
    gpuTile.appendChild(gpuVal);
    if (gpuInfo.vramTotalMb > 0) {
      var gpuSub = document.createElement('div');
      gpuSub.className = 'agy-hf-stat-sub';
      gpuSub.textContent = gpuInfo.vramFreeMb > 0
        ? (formatGb(gpuInfo.vramFreeMb) + ' / ' + formatGb(gpuInfo.vramTotalMb))
        : formatGb(gpuInfo.vramTotalMb);
      gpuTile.appendChild(gpuSub);
      var vramUsedPct = 0;
      if (gpuInfo.vramUsedMb > 0 && gpuInfo.vramTotalMb > 0) {
        vramUsedPct = Math.max(0, Math.min(100, Math.round((gpuInfo.vramUsedMb / gpuInfo.vramTotalMb) * 100)));
      } else if (gpuInfo.vramFreeMb > 0 && gpuInfo.vramTotalMb > 0) {
        vramUsedPct = Math.max(0, Math.min(100, Math.round(((gpuInfo.vramTotalMb - gpuInfo.vramFreeMb) / gpuInfo.vramTotalMb) * 100)));
      }
      var vramTrack = document.createElement('div');
      vramTrack.className = 'agy-hf-progress-track';
      var vramFill = document.createElement('div');
      vramFill.className = 'agy-hf-vram-fill' + (vramUsedPct >= 90 ? ' high' : (vramUsedPct >= 75 ? ' warn' : ''));
      vramFill.style.width = vramUsedPct + '%';
      vramTrack.appendChild(vramFill);
      gpuTile.appendChild(vramTrack);
      var vramCap = document.createElement('div');
      vramCap.className = 'agy-hf-stat-cap';
      var apis = [];
      if (gpuInfo.cuda) apis.push('CUDA');
      if (gpuInfo.vulkan) apis.push('Vulkan');
      if (dev.rocmReady) apis.push('ROCm');
      if (dev.syclReady) apis.push('SYCL');
      vramCap.textContent = vramUsedPct + '% used' + (apis.length > 0 ? (' \u00b7 ' + apis.join('/')) : '');
      gpuTile.appendChild(vramCap);
    } else {
      var gpuApiParts = [];
      if (gpuInfo.cuda) gpuApiParts.push('CUDA' + (gpuInfo.driverVersion ? (' ' + gpuInfo.driverVersion) : ''));
      if (gpuInfo.vulkan) gpuApiParts.push('Vulkan');
      if (dev.rocmReady) gpuApiParts.push('ROCm');
      if (dev.syclReady) gpuApiParts.push('SYCL');
      var gpuSubNoVram = document.createElement('div');
      gpuSubNoVram.className = 'agy-hf-stat-sub agy-hf-status-inline';
      var gpuDot = document.createElement('span');
      gpuDot.className = 'agy-hf-status-dot ' + (gpuInfo.detected ? 'fit' : 'muted');
      var gpuSubTxt = document.createElement('span');
      gpuSubTxt.textContent = gpuInfo.detected ? (gpuApiParts.join(' / ') || 'Detected') : 'CPU Inference';
      gpuSubNoVram.appendChild(gpuDot);
      gpuSubNoVram.appendChild(gpuSubTxt);
      gpuTile.appendChild(gpuSubNoVram);
    }
    statGrid.appendChild(gpuTile);
  } else {
    var npuTile = document.createElement('div');
    npuTile.className = 'agy-hf-stat-tile';
    npuTile.setAttribute('data-agy-hf-npu-info', '1');
    var npuLbl = document.createElement('div');
    npuLbl.className = 'agy-hf-stat-label';
    npuLbl.textContent = 'NPU';
    npuTile.appendChild(npuLbl);
    var npuVal = document.createElement('div');
    npuVal.className = 'agy-hf-stat-val';
    npuVal.textContent = npuInfo.hardwareDetected ? (npuInfo.name || 'NPU') : 'None';
    npuTile.appendChild(npuVal);
    var npuSubRow = document.createElement('div');
    npuSubRow.className = 'agy-hf-stat-sub agy-hf-status-inline';
    var npuDot = document.createElement('span');
    var npuSubLbl = document.createElement('span');
    if (liteRt.npuReady) {
      npuDot.className = 'agy-hf-status-dot fit';
      npuSubLbl.textContent = 'LiteRT Ready';
    } else if (npuInfo.nativeSupported) {
      npuDot.className = 'agy-hf-status-dot fit';
      npuSubLbl.textContent = 'Native Ready';
    } else if (npuInfo.hardwareDetected) {
      npuDot.className = 'agy-hf-status-dot accent';
      npuSubLbl.textContent = 'Detected';
    } else {
      npuDot.className = 'agy-hf-status-dot muted';
      npuSubLbl.textContent = 'Unavailable';
    }
    npuSubRow.appendChild(npuDot);
    npuSubRow.appendChild(npuSubLbl);
    npuTile.appendChild(npuSubRow);
    statGrid.appendChild(npuTile);
  }

  metrics.appendChild(statGrid);

  // Compact Hardware / ISA Capability Strip
  var hwParts = [];
  if (info.isDesk) {
    if (dev.cpuName) hwParts.push(dev.cpuName);
    if (dev.physicalCores > 0 && dev.logicalCores > 0) {
      hwParts.push(dev.physicalCores + 'P / ' + dev.logicalCores + 'T');
    } else if (dev.cpuCores > 0) {
      hwParts.push(dev.cpuCores + ' cores');
    } else {
      hwParts.push('x64');
    }
    dev.cpuFeatures.slice(0, 4).forEach(function (f) { hwParts.push(String(f).toUpperCase()); });
  } else {
    if (dev.socModel) hwParts.push(dev.socModel);
    if (dev.perfCores > 0 && dev.cpuCores > 0) {
      hwParts.push(dev.perfCores + 'P / ' + dev.cpuCores + 'C' + (dev.maxCpuFreqMhz > 0 ? (' \u00b7 ' + (dev.maxCpuFreqMhz / 1000).toFixed(1) + ' GHz') : ''));
    } else if (dev.cpuCores > 0) {
      hwParts.push(dev.cpuCores + ' cores' + (dev.maxCpuFreqMhz > 0 ? (' \u00b7 ' + (dev.maxCpuFreqMhz / 1000).toFixed(1) + ' GHz') : ''));
    }
    dev.cpuFeatures.slice(0, 4).forEach(function (f) { hwParts.push(String(f)); });
  }
  if (hwParts.length > 0) {
    var hwStrip = document.createElement('div');
    hwStrip.className = 'agy-hf-hw-strip';
    hwStrip.setAttribute('data-agy-hf-hw-strip', '1');
    hwParts.forEach(function (part, idx) {
      if (idx === 0) {
        var mainChip = document.createElement('span');
        mainChip.className = 'agy-hf-hw-chip primary';
        mainChip.textContent = part;
        hwStrip.appendChild(mainChip);
      } else {
        var chip = document.createElement('span');
        chip.className = 'agy-hf-hw-chip';
        chip.textContent = part;
        hwStrip.appendChild(chip);
      }
    });
    metrics.appendChild(hwStrip);
  }

  devCard.appendChild(metrics);
  body.appendChild(devCard);

  // 2. Runtime Engines Card
  var engCard = document.createElement('div');
  engCard.className = 'agy-ai-section agy-hf-card';
  if (isRemoteLocalAiMode()) {
    engCard.setAttribute('data-testid', 'agy-remote-localai-engine');
  }
  if (isWindowsDesktopPlatform() && !isRemoteLocalAiMode()) {
    engCard.setAttribute('data-agy-hf-native-desktop-gpu', '1');
  }
  var engHead = document.createElement('div');
  engHead.className = 'agy-hf-card-head';
  var engTitle = document.createElement('div');
  engTitle.className = 'agy-ai-label';
  engTitle.textContent = 'Runtime Engines';
  engHead.appendChild(engTitle);

  if (info.isDesk) {
    engHead.appendChild(createHfBadge(rt.installed ? 'Ready' : 'Not Installed', rt.installed ? 'fit' : 'tight'));
  } else {
    var readyCount = (rt.installed ? 1 : 0) + (liteRt.installed ? 1 : 0);
    engHead.appendChild(createHfBadge(readyCount + ' / 2 Ready', readyCount === 2 ? 'fit' : (readyCount === 1 ? 'accent' : 'tight')));
  }
  engCard.appendChild(engHead);

  if (info.anyRuntimeInstalled && (serverStatus === 'running' || serverStatus === 'starting' || serverStatus === 'error' || srv.activeModelId)) {
    var topModelId = isStarting
      ? String(localHfState.startingModelId || srv.activeModelId || '')
      : srv.activeModelId;
    var topModelLabel = isStarting
      ? (resolveModelDisplayName(data, topModelId) || topModelId)
      : (srv.activeModelName || topModelId);
    var topCtx = srv.activeContextSize;
    var activeBar = document.createElement('div');
    activeBar.className = 'agy-hf-server-meta';
    var topTxt = document.createElement('span');
    topTxt.className = 'agy-ai-hint';
    if (isStarting) {
      topTxt.textContent = 'Starting: ' + (topModelLabel || 'local model') + '...';
    } else if (srv.running && topModelId) {
      var engTag = srv.engine === 'litert-lm' ? ' \u00b7 LiteRT-LM' : (srv.engine === 'llama.cpp' ? ' \u00b7 llama.cpp' : '');
      var topBackendTag = '';
      if (srv.npuActive) {
        topBackendTag = ' \u00b7 NPU (' + (srv.activeDevice || srv.npuName || npuInfo.name || 'NPU') + ')';
      } else if (srv.loadedBackend) {
        topBackendTag = ' \u00b7 ' + srv.loadedBackend.toUpperCase();
      }
      topTxt.textContent = 'Active Model: ' + topModelLabel
        + engTag
        + (topCtx > 0 ? (' \u00b7 ctx ' + topCtx) : '')
        + topBackendTag;
    } else if (serverStatus === 'error' && srv.lastError) {
      topTxt.textContent = 'Last Error: ' + srv.lastError;
    } else if (topModelId) {
      topTxt.textContent = 'Selected Model: ' + topModelLabel + (topCtx > 0 ? (' \u00b7 ctx ' + topCtx) : '');
    } else {
      topTxt.textContent = 'No model loaded in memory.';
    }
    activeBar.appendChild(topTxt);

    if (serverStatus === 'running' || serverStatus === 'starting') {
      var topStopBtn = document.createElement('button');
      topStopBtn.type = 'button';
      topStopBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      topStopBtn.setAttribute('data-agy-hf-stop-server', '1');
      topStopBtn.disabled = localHfState.serverStopping;
      topStopBtn.textContent = localHfState.serverStopping ? 'Stopping...' : 'Stop Server';
      topStopBtn.addEventListener('click', triggerStopServerAction);
      activeBar.appendChild(topStopBtn);
    }
    engCard.appendChild(activeBar);
  }

  // Symmetrical Row 1 — LiteRT-LM (Android only; completely omitted on Desktop/Remote to avoid orphan divider)
  if (!info.isDesk) {
    var lrPanel = document.createElement('div');
    lrPanel.className = 'agy-hf-engine-block';
    lrPanel.setAttribute('data-agy-hf-litert-panel', '1');

    var lrRow = document.createElement('div');
    lrRow.className = 'agy-hf-engine-row';
    lrRow.appendChild(createFormatTile('litert'));

    var lrBody = document.createElement('div');
    lrBody.className = 'agy-hf-engine-body';
    var lrTitleRow = document.createElement('div');
    lrTitleRow.className = 'agy-hf-engine-title-row';
    var lrTitle = document.createElement('span');
    lrTitle.className = 'agy-hf-engine-name';
    lrTitle.textContent = 'LiteRT-LM';
    lrTitleRow.appendChild(lrTitle);
    var lrStatInline = document.createElement('span');
    lrStatInline.className = 'agy-hf-status-inline';
    var lrDot = document.createElement('span');
    var lrStatTxt = document.createElement('span');
    if (liteRt.installing) {
      lrDot.className = 'agy-hf-status-dot accent';
      lrStatTxt.textContent = 'Installing';
    } else if (liteRt.installed) {
      lrDot.className = 'agy-hf-status-dot fit';
      lrStatTxt.textContent = liteRt.npuReady ? 'NPU Ready' : ('Ready v' + liteRt.version);
    } else {
      lrDot.className = 'agy-hf-status-dot warn';
      lrStatTxt.textContent = 'Not installed';
    }
    lrStatInline.appendChild(lrDot);
    lrStatInline.appendChild(lrStatTxt);
    lrTitleRow.appendChild(lrStatInline);
    lrBody.appendChild(lrTitleRow);

    var lrMeta = document.createElement('div');
    lrMeta.className = 'agy-hf-engine-meta';
    lrMeta.textContent = '.litertlm \u00b7 NPU / GPU / CPU \u00b7 ~16 MB';
    lrBody.appendChild(lrMeta);
    lrRow.appendChild(lrBody);

    var lrInstallBtn = document.createElement('button');
    lrInstallBtn.type = 'button';
    lrInstallBtn.className = 'agy-ai-btn agy-ai-btn-sm' + (liteRt.installed ? '' : ' agy-ai-btn-primary');
    lrInstallBtn.setAttribute('data-agy-hf-install-litert', '1');
    lrInstallBtn.disabled = liteRt.installing;
    lrInstallBtn.textContent = liteRt.installing
      ? 'Installing...'
      : (liteRt.installed ? 'Update' : 'Install');
    lrInstallBtn.addEventListener('click', triggerLiteRtInstall);
    lrRow.appendChild(lrInstallBtn);
    lrPanel.appendChild(lrRow);

    var lrHint = document.createElement('div');
    lrHint.className = 'agy-ai-hint';
    lrHint.style.paddingLeft = '48px';
    lrHint.textContent = liteRt.statusMessage;
    lrPanel.appendChild(lrHint);

    if (liteRt.installed) {
      var lrAccelRow = document.createElement('div');
      lrAccelRow.className = 'agy-hf-accel-grid-3';
      lrAccelRow.setAttribute('data-agy-hf-litert-accel', '1');
      var curLrBackend = String(curSettings.liteRtBackend || 'npu').toLowerCase();
      var lrChoices = [
        { value: 'npu', name: 'NPU', sub: liteRt.npuReady ? npuInfo.name : 'Auto Fallback' },
        { value: 'gpu', name: 'GPU', sub: liteRt.gpuReady ? 'LiteRT GPU' : 'Fallback' },
        { value: 'cpu', name: 'CPU', sub: 'ARM64' }
      ];
      lrChoices.forEach(function (opt) {
        var isSel = curLrBackend === opt.value;
        var b = document.createElement('button');
        b.type = 'button';
        b.className = 'agy-hf-accel-btn' + (isSel ? ' active' : '');
        b.setAttribute('data-agy-hf-litert-mode', opt.value);
        b.setAttribute('aria-pressed', isSel ? 'true' : 'false');
        b.disabled = localHfState.acceleratorSaving || isStarting;
        var nSpan = document.createElement('span');
        nSpan.className = 'agy-hf-accel-name';
        nSpan.textContent = opt.name;
        b.appendChild(nSpan);
        var sSpan = document.createElement('span');
        sSpan.className = 'agy-hf-accel-sub';
        sSpan.textContent = opt.sub;
        b.appendChild(sSpan);
        b.addEventListener('click', function () {
          selectLiteRtAccelerator(opt.value);
        });
        lrAccelRow.appendChild(b);
      });
      lrPanel.appendChild(lrAccelRow);
    }

    if (localHfState.liteRtStatusMsg) {
      var lrMsg = document.createElement('div');
      lrMsg.className = 'agy-ai-status ' + (localHfState.liteRtStatusErr ? 'err' : 'ok');
      lrMsg.setAttribute('data-agy-hf-litert-status', '1');
      lrMsg.textContent = localHfState.liteRtStatusMsg;
      lrPanel.appendChild(lrMsg);
    }
    if (localHfState.liteRtLog) {
      var lrPre = document.createElement('pre');
      lrPre.className = 'agy-hf-log';
      lrPre.setAttribute('data-agy-hf-litert-log', '1');
      lrPre.textContent = localHfState.liteRtLog;
      lrPanel.appendChild(lrPre);
    }
    engCard.appendChild(lrPanel);

    var engDivider = document.createElement('div');
    engDivider.className = 'agy-hf-engine-divider';
    engCard.appendChild(engDivider);
  }

  // Symmetrical Row 2 — llama.cpp
  var needsRepair = Boolean(rt.needsRepair)
    || (serverStatus === 'error'
      && /CANNOT LINK EXECUTABLE|dlopen failed:/i.test(String(srv.lastError || '') + '\n' + String(recentLog || '')));

  var llamaBlock = document.createElement('div');
  llamaBlock.className = 'agy-hf-engine-block';
  var llamaRow = document.createElement('div');
  llamaRow.className = 'agy-hf-engine-row';
  llamaRow.appendChild(createFormatTile('llama'));

  var llamaBody = document.createElement('div');
  llamaBody.className = 'agy-hf-engine-body';
  var llamaTitleRow = document.createElement('div');
  llamaTitleRow.className = 'agy-hf-engine-title-row';
  var llamaTitle = document.createElement('span');
  llamaTitle.className = 'agy-hf-engine-name';
  llamaTitle.textContent = 'llama.cpp';
  llamaTitleRow.appendChild(llamaTitle);
  var llamaStatInline = document.createElement('span');
  llamaStatInline.className = 'agy-hf-status-inline';
  var llamaDot = document.createElement('span');
  var llamaStatTxt = document.createElement('span');
  if (localHfState.runtimeInstalling || rt.installing) {
    llamaDot.className = 'agy-hf-status-dot accent';
    llamaStatTxt.textContent = 'Installing';
  } else if (rt.installed && !needsRepair) {
    llamaDot.className = 'agy-hf-status-dot fit';
    llamaStatTxt.textContent = 'Ready';
  } else if (rt.installed && needsRepair) {
    llamaDot.className = 'agy-hf-status-dot warn';
    llamaStatTxt.textContent = 'Repair needed';
  } else {
    llamaDot.className = 'agy-hf-status-dot warn';
    llamaStatTxt.textContent = 'Not installed';
  }
  llamaStatInline.appendChild(llamaDot);
  llamaStatInline.appendChild(llamaStatTxt);
  llamaTitleRow.appendChild(llamaStatInline);
  llamaBody.appendChild(llamaTitleRow);

  var llamaMeta = document.createElement('div');
  llamaMeta.className = 'agy-hf-engine-meta';
  llamaMeta.textContent = info.isDesk
    ? '.gguf \u00b7 CUDA / Vulkan / CPU \u00b7 llama-server.exe'
    : '.gguf \u00b7 Offline CPU / GPU engine';
  llamaBody.appendChild(llamaMeta);
  llamaRow.appendChild(llamaBody);

  var llamaControlsRow = null;
  var deskBackendForInstall = activePrefBackend;
  if (info.isDesk && deskBackendForInstall === 'cpu' && !localHfState.selectedBackend && (gpuInfo.cuda || (gpuInfo.vulkan && gpuInfo.detected))) {
    deskBackendForInstall = defaultDeskBackend;
  }
  if (!rt.installed) {
    llamaControlsRow = document.createElement('div');
    llamaControlsRow.className = 'agy-hf-engine-controls';
    var backendBtn = createBackendPickerButton(
      rt.availableBackends,
      'Inference Backend',
      'Choose the compute backend for installing llama.cpp',
      npuInfo,
      {
        isDesktop: info.isDesk,
        hasCuda: gpuInfo.cuda,
        hasVulkan: gpuInfo.vulkan && gpuInfo.detected
      }
    );
    llamaControlsRow.appendChild(backendBtn);

    var installBtn = document.createElement('button');
    installBtn.type = 'button';
    installBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
    installBtn.setAttribute('data-agy-hf-install-runtime', '1');
    installBtn.disabled = localHfState.runtimeInstalling;
    installBtn.textContent = localHfState.runtimeInstalling ? 'Installing...' : 'Install';
    installBtn.addEventListener('click', function () {
      triggerRuntimeInstall(info.isDesk ? deskBackendForInstall : (localHfState.selectedBackend || 'cpu'), false);
    });
    llamaRow.appendChild(installBtn);
  } else if (needsRepair) {
    llamaControlsRow = document.createElement('div');
    llamaControlsRow.className = 'agy-hf-engine-controls';
    var repairBackendBtn = createBackendPickerButton(
      rt.availableBackends,
      'Repair Backend',
      'Choose the compute backend to install or repair',
      npuInfo,
      {
        isDesktop: info.isDesk,
        hasCuda: gpuInfo.cuda,
        hasVulkan: gpuInfo.vulkan && gpuInfo.detected
      }
    );
    llamaControlsRow.appendChild(repairBackendBtn);

    var repairBtn = document.createElement('button');
    repairBtn.type = 'button';
    repairBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
    repairBtn.setAttribute('data-agy-hf-repair-runtime', '1');
    repairBtn.disabled = localHfState.runtimeInstalling;
    repairBtn.textContent = localHfState.runtimeInstalling ? 'Repairing...' : 'Repair';
    repairBtn.addEventListener('click', function () {
      triggerRuntimeInstall(localHfState.selectedBackend || 'cpu', true);
    });
    llamaRow.appendChild(repairBtn);
  } else if (info.isDesk) {
    var updateBtn = document.createElement('button');
    updateBtn.type = 'button';
    updateBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    updateBtn.setAttribute('data-agy-hf-install-runtime', '1');
    updateBtn.disabled = localHfState.runtimeInstalling;
    updateBtn.textContent = localHfState.runtimeInstalling
      ? 'Updating...'
      : ('Update ' + deskBackendForInstall.toUpperCase());
    updateBtn.addEventListener('click', function () {
      triggerRuntimeInstall(deskBackendForInstall, true);
    });
    llamaRow.appendChild(updateBtn);
  }
  llamaBlock.appendChild(llamaRow);
  if (llamaControlsRow) {
    llamaBlock.appendChild(llamaControlsRow);
  }

  if (info.isDesk) {
    var accelBlock = document.createElement('div');
    accelBlock.className = 'agy-hf-accel-block';
    accelBlock.setAttribute('data-agy-hf-accel-selector', '1');

    var accelHead = document.createElement('div');
    accelHead.className = 'agy-hf-accel-head';
    var accelLabel = document.createElement('span');
    accelLabel.className = 'agy-ai-hint';
    accelLabel.textContent = 'llama.cpp Accelerator (.gguf)';
    accelHead.appendChild(accelLabel);

    if (srv.running && srv.loadedBackend) {
      if (srv.requestedBackend && srv.loadedBackend && srv.requestedBackend !== srv.loadedBackend) {
        accelHead.appendChild(createHfBadge(srv.requestedBackend.toUpperCase() + ' -> ' + srv.loadedBackend.toUpperCase() + ' Fallback', 'tight'));
      } else {
        accelHead.appendChild(createHfBadge('Active: ' + srv.loadedBackend.toUpperCase(), 'accent'));
      }
    }
    accelBlock.appendChild(accelHead);

    var deskChoices = [];
    if (gpuInfo.cuda) {
      deskChoices.push({ value: 'cuda', name: 'CUDA', sub: gpuInfo.name && gpuInfo.name.length <= 18 ? gpuInfo.name : 'NVIDIA GPU' });
    }
    if (gpuInfo.vulkan && gpuInfo.detected) {
      deskChoices.push({ value: 'vulkan', name: 'Vulkan', sub: 'GPU Offload' });
    }
    deskChoices.push({
      value: 'cpu',
      name: 'CPU (x64)',
      sub: dev.physicalCores > 0 ? (dev.physicalCores + 'P / ' + dev.logicalCores + 'T') : 'x64'
    });

    var accelGrid = document.createElement('div');
    accelGrid.className = 'agy-hf-accel-grid cols-' + Math.min(4, Math.max(2, deskChoices.length));
    deskChoices.forEach(function (opt) {
      var isSel = activePrefBackend === opt.value;
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'agy-hf-accel-btn' + (isSel ? ' active' : '');
      btn.setAttribute('data-agy-hf-accel', opt.value);
      btn.setAttribute('aria-pressed', isSel ? 'true' : 'false');
      btn.disabled = localHfState.acceleratorSaving || isStarting;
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

    if (gpuInfo.detected) {
      var nglRow = document.createElement('div');
      nglRow.className = 'agy-hf-ngl-row';
      var nglLbl = document.createElement('span');
      nglLbl.className = 'agy-ai-hint';
      nglLbl.textContent = 'GPU Offload (-ngl):';
      nglRow.appendChild(nglLbl);
      var curNgl = Number(curSettings.gpuLayers !== undefined ? curSettings.gpuLayers : -1);
      [
        { val: -1, label: 'Auto' },
        { val: 99, label: 'Full GPU' },
        { val: 20, label: 'Partial' },
        { val: 0, label: 'CPU Only' }
      ].forEach(function (nglOpt) {
        var isNglSel = (curNgl === nglOpt.val) || (nglOpt.val === 99 && curNgl >= 64);
        var nb = document.createElement('button');
        nb.type = 'button';
        nb.className = 'agy-hf-accel-btn agy-hf-ngl-btn' + (isNglSel ? ' active' : '');
        nb.setAttribute('data-agy-hf-ngl', String(nglOpt.val));
        nb.setAttribute('aria-pressed', isNglSel ? 'true' : 'false');
        nb.disabled = localHfState.acceleratorSaving || isStarting;
        nb.textContent = nglOpt.label;
        nb.addEventListener('click', function () {
          applyDesktopQuickSetting({ gpuLayers: nglOpt.val }, 'GPU offload layers set to ' + nglOpt.label);
        });
        nglRow.appendChild(nb);
      });
      accelBlock.appendChild(nglRow);
    }
    llamaBlock.appendChild(accelBlock);
  } else if (!rt.installed) {
    if (String(localHfState.selectedBackend || '').toLowerCase() === 'npu') {
      var preInstallNpuNote = document.createElement('div');
      preInstallNpuNote.className = 'agy-hf-npu-banner ' + (npuInfo.nativeSupported ? 'ready' : 'fallback');
      preInstallNpuNote.setAttribute('data-agy-hf-npu-status', '1');
      preInstallNpuNote.textContent = npuInfo.statusMessage;
      llamaBlock.appendChild(preInstallNpuNote);
    }
  } else {
    var accelBlock = document.createElement('div');
    accelBlock.className = 'agy-hf-accel-block';
    accelBlock.setAttribute('data-agy-hf-accel-selector', '1');

    var accelHead = document.createElement('div');
    accelHead.className = 'agy-hf-accel-head';
    var accelLabel = document.createElement('span');
    accelLabel.className = 'agy-ai-hint';
    accelLabel.textContent = 'llama.cpp Accelerator (.gguf)';
    accelHead.appendChild(accelLabel);

    if (srv.running) {
      if (srv.npuActive) {
        accelHead.appendChild(createHfBadge('Active: NPU' + (srv.activeDevice ? (' \u00b7 ' + srv.activeDevice) : ''), 'fit'));
      } else if (srv.requestedBackend && srv.loadedBackend && srv.requestedBackend !== srv.loadedBackend) {
        accelHead.appendChild(createHfBadge(srv.requestedBackend.toUpperCase() + ' -> ' + srv.loadedBackend.toUpperCase() + ' Fallback', 'tight'));
      } else if (srv.loadedBackend) {
        accelHead.appendChild(createHfBadge('Active: ' + srv.loadedBackend.toUpperCase(), 'accent'));
      }
    }
    accelBlock.appendChild(accelHead);

    var accelGrid = document.createElement('div');
    accelGrid.className = 'agy-hf-accel-grid';
    var npuShortSub = npuInfo.hardwareDetected ? npuInfo.name : 'Fallback';
    var accelChoices = [
      { value: 'cpu', name: isWindowsDesktopPlatform() ? 'CPU (x64)' : 'CPU', sub: isWindowsDesktopPlatform() ? 'x64' : 'ARM64' },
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
    llamaBlock.appendChild(accelBlock);
  }

  if (needsRepair) {
    var repairHint = document.createElement('div');
    repairHint.className = 'agy-ai-hint';
    repairHint.textContent = 'Missing shared library detected for llama-server. Repair / update runtime dependencies (openssl, libcurl, llama-cpp).';
    llamaBlock.appendChild(repairHint);
  }

  if (localHfState.runtimeInstalling && localHfState.installPercent >= 0 && !localHfState.runtimeLog) {
    var instProgress = document.createElement('div');
    instProgress.className = 'agy-hf-dl-progress';
    instProgress.setAttribute('data-agy-hf-install-progress', '1');
    var instMeta = document.createElement('div');
    instMeta.className = 'agy-hf-dl-meta';
    instMeta.textContent = (localHfState.installMeta || 'Installing runtime...') + ' \u00b7 ' + Math.round(localHfState.installPercent) + '%';
    instProgress.appendChild(instMeta);
    var instTrack = document.createElement('div');
    instTrack.className = 'agy-hf-progress-track';
    var instFill = document.createElement('div');
    instFill.className = 'agy-hf-progress-fill';
    instFill.style.width = Math.max(0, Math.min(100, Math.round(localHfState.installPercent))) + '%';
    instTrack.appendChild(instFill);
    instProgress.appendChild(instTrack);
    llamaBlock.appendChild(instProgress);
  }

  if (localHfState.runtimeStatusMsg) {
    var rMsg = document.createElement('div');
    rMsg.className = 'agy-ai-status ' + (localHfState.runtimeStatusErr ? 'err' : 'ok');
    rMsg.setAttribute('data-agy-hf-install-status', '1');
    rMsg.textContent = localHfState.runtimeStatusMsg;
    llamaBlock.appendChild(rMsg);
  }
  if (localHfState.runtimeLog) {
    var installLogPre = document.createElement('pre');
    installLogPre.className = 'agy-hf-log';
    installLogPre.setAttribute('data-agy-hf-install-log', '1');
    installLogPre.textContent = localHfState.runtimeLog;
    llamaBlock.appendChild(installLogPre);
  }
  engCard.appendChild(llamaBlock);

  if (recentLog.trim()) {
    var logToggle = document.createElement('button');
    logToggle.type = 'button';
    logToggle.className = 'agy-ai-btn agy-ai-btn-sm agy-hf-collapse-btn';
    logToggle.textContent = localHfState.serverLogOpen ? 'Hide Server Log' : 'Show Server Log';
    logToggle.addEventListener('click', function () {
      localHfState.serverLogOpen = !localHfState.serverLogOpen;
      rerenderLocalHf();
    });
    engCard.appendChild(logToggle);
    if (localHfState.serverLogOpen) {
      var logPre = document.createElement('pre');
      logPre.className = 'agy-hf-log';
      logPre.textContent = recentLog;
      engCard.appendChild(logPre);
    }
  }
  body.appendChild(engCard);

  // 3. Engine Settings Card
  renderSettingsSection(body, data);
}

function renderLocalHfTab(body, ctx) {
  localHfState.activeCtx = ctx || null;
  localHfState.activeBodyEl = body;
  installLocalHfWindowHooks();

  if (!localHfState.loaded) {
    fetchLocalLlmState(true);
  }

  if (isRemoteLocalAiMode() && localHfState.remoteCapable === false) {
    if (localHfState.activeCtx && typeof localHfState.activeCtx.renderFallback === 'function') {
      localHfState.activeCtx.renderFallback(body);
      return;
    }
  }

  if (isRemoteLocalAiMode() && localHfState.remoteLoading && !localHfState.data) {
    var loadCard = document.createElement('div');
    loadCard.className = 'agy-ai-section agy-hf-card';
    loadCard.setAttribute('data-testid', 'agy-remote-localai-loading');
    var lTitle = document.createElement('div');
    lTitle.className = 'agy-ai-label';
    lTitle.textContent = 'Desktop Local AI (llama.cpp)';
    var lHint = document.createElement('div');
    lHint.className = 'agy-ai-hint';
    lHint.textContent = 'Loading Desktop GPU, llama.cpp runtime, and local GGUF models...';
    loadCard.appendChild(lTitle);
    loadCard.appendChild(lHint);
    body.appendChild(loadCard);
    return;
  }

  if (localHfState.bridgeMissing && !isRemoteLocalAiMode()) {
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
  var sub = localHfState.activeSubTab || 'models';
  renderLocalSubTabs(body, data, { sectionToggle: sub });
  if (sub === 'gallery') {
    renderLocalGallerySubTab(body, data);
  } else if (sub === 'engines') {
    renderLocalEnginesSubTab(body, data);
  } else {
    renderLocalModelsSubTab(body, data);
  }

  if (localHfState.localStatusMsg) {
    var st = document.createElement('div');
    st.className = 'agy-ai-status ' + (localHfState.localStatusType === 'err' ? 'err' : 'ok');
    st.textContent = localHfState.localStatusMsg;
    body.appendChild(st);
  }
}

function cleanupLocalHfTab() {
  stopRemoteLocalAiPolling();
  clearServerStartTimer();
  clearThrottleTimers();
  if (typeof activeLocalAiRemoteStateListener !== 'undefined') {
    activeLocalAiRemoteStateListener = null;
  }
  if (localHfState.settingsDraft && typeof localHfState.settingsDraft === 'object') {
    localHfState.settingsDraft.hfToken = '';
  }
  localHfState.activeCtx = null;
  localHfState.activeBodyEl = null;
  localHfState.loaded = false;
  localHfState.remoteLoading = false;
  localHfState.remoteCapable = null;
  localHfState.togglingModels = {};
  localHfState.ollamaRefreshing = false;
  localHfState.strataRefreshing = false;
  localHfState.strataInstalling = false;
  localHfState.settingsDraft = null;
  localHfState.settingsTokenClear = false;
  localHfState.serverStarting = false;
  localHfState.serverStopping = false;
  localHfState.acceleratorSaving = false;
  localHfState.restartRequired = false;
  localHfState.startingModelId = '';
  localHfState.deletingModels = {};
  localHfState.localImporting = false;
  localHfState.localImportMsg = '';
  localHfState.storageScanLoading = false;
  localHfState.importingPaths = {};
  localHfState.activeSubTab = 'models';
  localHfState.scrollToSettingsPending = false;
  localHfState.advancedSettingsOpen = false;
}

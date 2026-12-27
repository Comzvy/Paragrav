/**
 * patches/engine_switcher/modal.js - Lazy modal UI for switching between
 * Antigravity (language_server) and OpenCode engines, installing/importing
 * OpenCode binary, and syncing BYOK + Local AI configuration.
 */
'use strict';

var engineSwitcherState = {
  activeEngine: 'antigravity',
  installed: false,
  incompatible: false,
  version: '',
  elfKind: '',
  installState: 'idle',
  message: '',
  lastError: '',
  statusTone: '',
  downloading: false,
  percent: 0
};

var enginePollTimer = 0;

function stopEngineDownloadPolling() {
  if (enginePollTimer) {
    clearInterval(enginePollTimer);
    enginePollTimer = 0;
  }
}

function startEngineDownloadPolling() {
  if (enginePollTimer) return;
  enginePollTimer = setInterval(function () {
    var modalOpen = Boolean(document.getElementById(ENGINE_SWITCHER_MODAL_ID));
    var pane = document.getElementById(ENGINE_SWITCHER_PANE_ID);
    var paneOpen = Boolean(pane && pane.isConnected);
    if (!engineSwitcherState.downloading && !modalOpen && !paneOpen) {
      stopEngineDownloadPolling();
      return;
    }
    var wasDownloading = engineSwitcherState.downloading;
    refreshEngineSwitcherCard().then(function () {
      var st = engineSwitcherState;
      if (st.installState === 'error') {
        st.statusTone = 'err';
      } else if (st.installState === 'installed') {
        st.statusTone = 'ok';
      } else if (st.downloading) {
        st.statusTone = '';
      }
      if (!st.downloading) {
        stopEngineDownloadPolling();
      }
      if (wasDownloading || st.downloading || modalOpen || paneOpen) {
        rerenderActiveEngineViews();
      }
    });
  }, 500);
}

function hydrateEngineStateFromAndroidSync() {
  if (isEngineSwitcherWindowsDesktop()) return false;
  var b = getEngineSwitcherAndroidBridge();
  if (!b || typeof b.getEngineStatus !== 'function') return false;
  try {
    var st = JSON.parse(b.getEngineStatus(getEngineSwitcherBridgeToken()));
    if (st && typeof st === 'object') {
      engineSwitcherState = Object.assign(engineSwitcherState, st);
      engineSwitcherState.downloading = (st.installState === 'downloading' || st.installState === 'checking' || st.installState === 'verifying');
      if (st.installState === 'error' || st.incompatible) {
        engineSwitcherState.statusTone = 'err';
      } else if (st.installState === 'installed') {
        engineSwitcherState.statusTone = 'ok';
      }
      if (engineSwitcherState.downloading) {
        startEngineDownloadPolling();
      }
      return true;
    }
  } catch (_) {}
  return false;
}

function closeEngineSwitcherModal() {
  var el = document.getElementById(ENGINE_SWITCHER_MODAL_ID);
  if (el && el.parentNode) el.parentNode.removeChild(el);
  if (!engineSwitcherState.downloading) {
    stopEngineDownloadPolling();
  }
}

function rerenderActiveEngineViews() {
  if (document.getElementById(ENGINE_SWITCHER_MODAL_ID)) {
    renderEngineSwitcherModal();
  }
  var pane = document.getElementById(ENGINE_SWITCHER_PANE_ID);
  if (pane && pane.isConnected) {
    if (pane.classList.contains('agy-eng-pane-embedded') && typeof renderEngineEmbeddedBody === 'function') {
      renderEngineEmbeddedBody(pane);
    } else {
      renderEnginePaneBody(pane);
    }
  }
  if (typeof refreshEngineSwitcherSectionUI === 'function') {
    refreshEngineSwitcherSectionUI();
  }
  if (typeof syncEngineNavBadges === 'function') {
    syncEngineNavBadges();
  }
}

function makeEngineEl(tag, cls, text) {
  var el = document.createElement(tag);
  if (cls) el.className = cls;
  if (text !== undefined) el.textContent = text;
  return el;
}

function buildEngineControlsContent(container, options) {
  var opts = options || {};
  var active = engineSwitcherState.activeEngine || 'antigravity';
  var isOcActive = active === 'opencode';
  var installed = Boolean(engineSwitcherState.installed);
  var isBusy = Boolean(engineSwitcherState.downloading);
  var isWin = isEngineSwitcherWindowsDesktop();

  container.appendChild(makeEngineEl('div', 'agy-eng-section-label', 'Active Runtime'));

  var list = makeEngineEl('div', 'agy-eng-runtime-list');

  // Antigravity card
  var antBox = makeEngineEl('div', 'agy-eng-engine-box' + (!isOcActive ? ' is-active' : ''));
  var antHead = makeEngineEl('div', 'agy-eng-head');
  var antMain = makeEngineEl('div', 'agy-eng-head-main');
  antMain.appendChild(makeEngineEl('div', 'agy-eng-title', 'Antigravity'));
  antMain.appendChild(makeEngineEl('div', 'agy-eng-desc', 'Google patched language_server core with ConnectRPC and Cloud relay.'));
  antHead.appendChild(antMain);
  antHead.appendChild(makeEngineEl('span', 'agy-eng-pill' + (!isOcActive ? '' : ' agy-eng-pill-muted'), !isOcActive ? 'Active' : 'Ready'));
  antBox.appendChild(antHead);
  if (isOcActive) {
    var antActions = makeEngineEl('div', 'agy-eng-card-footer');
    var antBtn = makeEngineEl('button', 'agy-eng-btn agy-eng-btn-primary', 'Switch to Antigravity');
    antBtn.type = 'button';
    antBtn.addEventListener('click', function () { performEngineSwitch('antigravity'); });
    antActions.appendChild(antBtn);
    antBox.appendChild(antActions);
  }
  list.appendChild(antBox);

  // OpenCode card
  var ocBox = makeEngineEl('div', 'agy-eng-engine-box' + (isOcActive ? ' is-active' : ''));
  var ocHead = makeEngineEl('div', 'agy-eng-head');
  var ocMain = makeEngineEl('div', 'agy-eng-head-main');
  ocMain.appendChild(makeEngineEl('div', 'agy-eng-title', 'OpenCode'));
  ocMain.appendChild(makeEngineEl('div', 'agy-eng-desc', 'Open-source coding agent runtime with native web UI, LSP, MCP, and PTY.'));
  ocHead.appendChild(ocMain);
  var ocPillText = (isOcActive && installed)
    ? 'Active'
    : (engineSwitcherState.incompatible ? 'MUSL · Reinstall' : (installed ? 'Installed' : 'Not Installed'));
  var ocPillCls = 'agy-eng-pill' + (
    engineSwitcherState.incompatible
      ? ' agy-eng-pill-err'
      : ((isOcActive && installed) ? '' : (installed ? ' agy-eng-pill-ok' : ' agy-eng-pill-warn'))
  );
  ocHead.appendChild(makeEngineEl('span', ocPillCls, ocPillText));
  ocBox.appendChild(ocHead);

  if (engineSwitcherState.version || engineSwitcherState.elfKind) {
    var meta = makeEngineEl('div', 'agy-eng-meta');
    if (engineSwitcherState.version) {
      meta.appendChild(makeEngineEl('span', 'agy-eng-pill agy-eng-pill-muted', 'v' + engineSwitcherState.version));
    }
    if (engineSwitcherState.elfKind) {
      meta.appendChild(makeEngineEl('span', 'agy-eng-pill agy-eng-pill-muted', engineSwitcherState.elfKind));
    }
    ocBox.appendChild(meta);
  }

  if (installed && !isBusy) {
    var ocSwitchActions = makeEngineEl('div', 'agy-eng-card-footer');
    var switchBtn = makeEngineEl(
      'button',
      'agy-eng-btn ' + (isOcActive ? '' : 'agy-eng-btn-primary'),
      isOcActive ? 'Reload OpenCode' : 'Switch to OpenCode'
    );
    switchBtn.type = 'button';
    switchBtn.addEventListener('click', function () { performEngineSwitch('opencode'); });
    ocSwitchActions.appendChild(switchBtn);
    ocBox.appendChild(ocSwitchActions);
  }
  list.appendChild(ocBox);
  container.appendChild(list);

  // Management card
  container.appendChild(makeEngineEl('div', 'agy-eng-section-label', 'OpenCode Runtime'));
  var manageCard = makeEngineEl('div', 'agy-eng-card');

  if (isBusy) {
    var pct = Math.max(0, Math.min(100, Number(engineSwitcherState.percent) || 0));
    var busyText = engineSwitcherState.message || ('Installing OpenCode… ' + (pct > 0 ? (pct + '%') : ''));
    manageCard.appendChild(makeEngineEl('div', 'agy-eng-status', busyText));
    var track = makeEngineEl('div', 'agy-eng-progress-track');
    var fill = makeEngineEl('div', 'agy-eng-progress-fill' + (pct <= 0 ? ' is-indeterminate' : ''));
    if (pct > 0) fill.style.width = pct + '%';
    track.appendChild(fill);
    manageCard.appendChild(track);
    if (!isWin) {
      var cancelActions = makeEngineEl('div', 'agy-eng-actions');
      var cancelBtn = makeEngineEl('button', 'agy-eng-btn agy-eng-btn-danger', 'Cancel Download');
      cancelBtn.type = 'button';
      cancelBtn.addEventListener('click', function () {
        var b = getEngineSwitcherAndroidBridge();
        if (b && typeof b.cancelOpenCodeInstall === 'function') {
          b.cancelOpenCodeInstall(getEngineSwitcherBridgeToken());
        }
        stopEngineDownloadPolling();
        engineSwitcherState.downloading = false;
        engineSwitcherState.installState = 'idle';
        engineSwitcherState.percent = 0;
        engineSwitcherState.message = '';
        engineSwitcherState.lastError = 'Download cancelled.';
        engineSwitcherState.statusTone = '';
        rerenderActiveEngineViews();
      });
      cancelActions.appendChild(cancelBtn);
      manageCard.appendChild(cancelActions);
    }
  } else {
    var dlBtn = makeEngineEl(
      'button',
      'agy-eng-btn ' + (installed ? '' : 'agy-eng-btn-primary'),
      installed ? 'Reinstall ARM64' : 'Download OpenCode'
    );
    dlBtn.type = 'button';

    var importBtn = makeEngineEl('button', 'agy-eng-btn', 'Import Local Binary');
    importBtn.type = 'button';
    importBtn.addEventListener('click', function () {
      if (isWin) {
        engineSwitcherState.lastError = 'Copy opencode.exe into engines\\opencode\\ or use Settings.';
        engineSwitcherState.statusTone = '';
        rerenderActiveEngineViews();
        return;
      }
      var b = getEngineSwitcherAndroidBridge();
      if (b && typeof b.importOpenCodeBinary === 'function') {
        b.importOpenCodeBinary(getEngineSwitcherBridgeToken());
      }
    });

    var syncBtn = makeEngineEl('button', 'agy-eng-btn', 'Sync BYOK & Local AI');
    syncBtn.type = 'button';
    syncBtn.addEventListener('click', function () {
      if (!isWin) {
        var b = getEngineSwitcherAndroidBridge();
        if (b && typeof b.syncOpenCodeConfig === 'function') {
          var ok = b.syncOpenCodeConfig(getEngineSwitcherBridgeToken());
          engineSwitcherState.lastError = ok ? 'BYOK & Local AI synced to opencode.json.' : 'Sync failed.';
          engineSwitcherState.statusTone = ok ? 'ok' : 'err';
          rerenderActiveEngineViews();
        }
      } else {
        callEngineDesktopApi('syncConfig', 'POST', {}).then(function (res) {
          var ok = Boolean(res && res.ok);
          engineSwitcherState.lastError = ok ? 'BYOK & Local AI synced to opencode.json.' : ((res && res.error) || 'Sync failed.');
          engineSwitcherState.statusTone = ok ? 'ok' : 'err';
          rerenderActiveEngineViews();
        });
      }
    });

    var handoffBtn = makeEngineEl('button', 'agy-eng-btn', 'Send Context');
    handoffBtn.type = 'button';
    handoffBtn.addEventListener('click', function () {
      var MAX = 24576;
      var raw = '';
      try {
        var mainEl = document.querySelector('main') || document.body;
        raw = (mainEl && mainEl.innerText ? mainEl.innerText : '').trim();
      } catch (_) {}
      if (raw.length > MAX) raw = raw.slice(-MAX);
      var md = raw || ('# Context Handoff\n- Source: Antigravity\n- Title: ' + (document.title || 'Antigravity Session'));
      var payload = {
        source: 'antigravity',
        title: document.title || 'Antigravity Session',
        workspace: engineSwitcherState.workspace || '',
        markdown: md
      };
      var copyFallback = function (msg) {
        try {
          if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
            navigator.clipboard.writeText(md);
          }
        } catch (_) {}
        engineSwitcherState.lastError = msg;
        engineSwitcherState.statusTone = 'ok';
        rerenderActiveEngineViews();
      };
      if (isWin) {
        callEngineDesktopApi('saveHandoff', 'POST', payload).then(function (res) {
          if (res && res.ok) {
            engineSwitcherState.lastError = 'Context saved for OpenCode.';
            engineSwitcherState.statusTone = 'ok';
            rerenderActiveEngineViews();
          } else {
            copyFallback('Copied context to clipboard.');
          }
        }).catch(function () {
          copyFallback('Copied context to clipboard.');
        });
      } else {
        copyFallback('Copied Antigravity context to clipboard for OpenCode.');
      }
    });

    var actionGroup = makeEngineEl('div', 'agy-eng-action-group');
    var primaryRow = makeEngineEl('div', 'agy-eng-action-row');
    primaryRow.appendChild(dlBtn);
    primaryRow.appendChild(importBtn);
    actionGroup.appendChild(primaryRow);

    actionGroup.appendChild(makeEngineEl('div', 'agy-eng-divider'));

    var utilRow = makeEngineEl('div', 'agy-eng-action-row agy-eng-action-row-utils');
    utilRow.appendChild(syncBtn);
    utilRow.appendChild(handoffBtn);
    if (opts.showNativeSheetButton && isNativeEngineSheetSupported()) {
      var nativeBtn = makeEngineEl('button', 'agy-eng-btn', 'Quick Sheet');
      nativeBtn.type = 'button';
      nativeBtn.addEventListener('click', function () {
        openEngineNativeSheet();
      });
      utilRow.appendChild(nativeBtn);
    }
    actionGroup.appendChild(utilRow);
    manageCard.appendChild(actionGroup);

    // Collapsible advanced install options
    var adv = makeEngineEl('details', 'agy-eng-adv');
    adv.appendChild(makeEngineEl('summary', '', 'Advanced install options ▾'));
    var advFields = makeEngineEl('div', 'agy-eng-adv-fields');
    var urlInput = makeEngineEl('input', 'agy-eng-input');
    urlInput.type = 'url';
    urlInput.placeholder = 'Optional custom HTTPS .tar.gz URL (blank = GitHub Releases)';
    var shaInput = makeEngineEl('input', 'agy-eng-input');
    shaInput.type = 'text';
    shaInput.placeholder = 'SHA-256 hex digest (required for custom URL)';
    advFields.appendChild(urlInput);
    advFields.appendChild(shaInput);
    adv.appendChild(advFields);
    manageCard.appendChild(adv);

    dlBtn.addEventListener('click', function () {
      startEngineDownload(urlInput.value.trim(), shaInput.value.trim());
    });
  }

  container.appendChild(manageCard);

  var statusBanner = engineSwitcherState.lastError ||
    (!isBusy && engineSwitcherState.installState === 'installed' ? engineSwitcherState.message : '');
  if (statusBanner) {
    var stCls = 'agy-eng-status';
    if (engineSwitcherState.statusTone === 'ok') stCls += ' agy-eng-status-ok';
    else if (engineSwitcherState.statusTone === 'err') stCls += ' agy-eng-status-err';
    container.appendChild(makeEngineEl('div', stCls, statusBanner));
  }
}

function renderEnginePaneBody(pane) {
  ensureEngineSwitcherStyles();
  pane.innerHTML = '';
  var head = makeEngineEl('div', 'agy-eng-pane-head');
  var titleWrap = makeEngineEl('div');
  titleWrap.appendChild(makeEngineEl('h2', 'agy-eng-pane-title', 'Engine'));
  titleWrap.appendChild(makeEngineEl('div', 'agy-eng-pane-sub', 'Switch between Antigravity and OpenCode, manage binaries, and sync BYOK / Local AI.'));
  head.appendChild(titleWrap);
  var active = engineSwitcherState.activeEngine || 'antigravity';
  head.appendChild(makeEngineEl('span', 'agy-eng-pill', active === 'opencode' ? 'OpenCode' : 'Antigravity'));
  pane.appendChild(head);
  buildEngineControlsContent(pane, { showNativeSheetButton: true });
}

function renderEngineSwitcherModal() {
  var existing = document.getElementById(ENGINE_SWITCHER_MODAL_ID);
  if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
  ensureEngineSwitcherStyles();

  var backdrop = makeEngineEl('div', 'agy-eng-backdrop');
  backdrop.id = ENGINE_SWITCHER_MODAL_ID;
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) closeEngineSwitcherModal();
  });

  var modal = makeEngineEl('div', 'agy-eng-modal');
  var head = makeEngineEl('div', 'agy-eng-modal-head');
  head.appendChild(makeEngineEl('h3', 'agy-eng-modal-title', 'Engine'));
  var closeBtn = makeEngineEl('button', 'agy-eng-modal-close', '✕');
  closeBtn.type = 'button';
  closeBtn.addEventListener('click', closeEngineSwitcherModal);
  head.appendChild(closeBtn);
  modal.appendChild(head);

  buildEngineControlsContent(modal, { showNativeSheetButton: false });
  backdrop.appendChild(modal);
  (document.body || document.documentElement).appendChild(backdrop);
}

function performEngineSwitch(engineId) {
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.switchEngine === 'function') {
      var ok = b.switchEngine(getEngineSwitcherBridgeToken(), engineId);
      engineSwitcherState.lastError = ok
        ? ('Switching to ' + (engineId === 'opencode' ? 'OpenCode' : 'Antigravity') + '…')
        : 'Switch rejected. Verify OpenCode binary is installed.';
      engineSwitcherState.statusTone = ok ? 'ok' : 'err';
      rerenderActiveEngineViews();
      return;
    }
  }
  callEngineDesktopApi('switch', 'POST', { engine: engineId }).then(function (res) {
    if (res && res.ok) {
      closeEngineSwitcherModal();
      if (engineId === 'opencode') {
        window.location.href = '/__paragrav_opencode/';
      } else {
        window.location.href = '/';
      }
    } else {
      engineSwitcherState.lastError = (res && res.error) || 'Switch failed.';
      engineSwitcherState.statusTone = 'err';
      rerenderActiveEngineViews();
    }
  });
}

function startEngineDownload(customUrl, sha) {
  engineSwitcherState.downloading = true;
  engineSwitcherState.installState = 'checking';
  engineSwitcherState.percent = 0;
  engineSwitcherState.message = 'Starting download…';
  engineSwitcherState.lastError = '';
  engineSwitcherState.statusTone = '';
  rerenderActiveEngineViews();
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.installOpenCodeBinary === 'function') {
      var ok = b.installOpenCodeBinary(getEngineSwitcherBridgeToken(), customUrl || '', sha || '');
      if (!ok) {
        stopEngineDownloadPolling();
        engineSwitcherState.downloading = false;
        engineSwitcherState.installState = 'error';
        engineSwitcherState.message = '';
        engineSwitcherState.lastError = 'Download request failed.';
        engineSwitcherState.statusTone = 'err';
      } else {
        engineSwitcherState.message = 'Checking GitHub Releases…';
        startEngineDownloadPolling();
      }
      rerenderActiveEngineViews();
    } else {
      engineSwitcherState.downloading = false;
      engineSwitcherState.installState = 'error';
      engineSwitcherState.lastError = 'Installer bridge unavailable.';
      engineSwitcherState.statusTone = 'err';
      rerenderActiveEngineViews();
    }
    return;
  }
  callEngineDesktopApi('install', 'POST', { url: customUrl || '', sha256: sha || '' }).then(function (res) {
    var ok = Boolean(res && res.ok);
    if (!ok) {
      engineSwitcherState.downloading = false;
      engineSwitcherState.installState = 'error';
      engineSwitcherState.message = '';
      engineSwitcherState.lastError = (res && res.error) || 'Download failed.';
      engineSwitcherState.statusTone = 'err';
      rerenderActiveEngineViews();
      return;
    }
    engineSwitcherState.downloading = true;
    engineSwitcherState.installState = 'checking';
    engineSwitcherState.message = 'Download started…';
    engineSwitcherState.lastError = '';
    engineSwitcherState.statusTone = '';
    startEngineDownloadPolling();
    rerenderActiveEngineViews();
  });
}

function applyDesktopEngineStatus(st) {
  if (!st || typeof st !== 'object') return engineSwitcherState;
  var data = (st.status && typeof st.status === 'object') ? st.status : st;
  var dl = (data.downloader && typeof data.downloader === 'object') ? data.downloader : null;
  if (dl) {
    if (typeof dl.state === 'string' && dl.state) data.installState = dl.state;
    if (typeof dl.percent === 'number') data.percent = dl.percent;
    if (typeof dl.message === 'string') data.message = dl.message;
    if (typeof dl.lastError === 'string') data.lastError = dl.lastError;
    if (typeof dl.installed === 'boolean') data.installed = dl.installed;
    if (typeof dl.version === 'string' && dl.version) data.version = dl.version;
  }
  engineSwitcherState = Object.assign(engineSwitcherState, data);
  var state = engineSwitcherState.installState;
  engineSwitcherState.downloading = (state === 'downloading' || state === 'checking' || state === 'verifying');
  return engineSwitcherState;
}

function refreshEngineSwitcherCard() {
  if (!isEngineSwitcherWindowsDesktop()) {
    hydrateEngineStateFromAndroidSync();
    return Promise.resolve(engineSwitcherState);
  }
  return callEngineDesktopApi('status', 'GET').then(function (st) {
    return applyDesktopEngineStatus(st);
  });
}

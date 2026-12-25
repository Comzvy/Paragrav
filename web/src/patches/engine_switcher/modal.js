/**
 * patches/engine_switcher/modal.js - Lazy modal UI for switching between
 * Antigravity (language_server) and OpenCode engines, installing/importing
 * OpenCode binary, and syncing BYOK + Local AI configuration.
 */
'use strict';

var engineSwitcherState = { activeEngine: 'antigravity', installed: false, version: '', lastError: '', downloading: false, percent: 0 };

function closeEngineSwitcherModal() {
  var el = document.getElementById(ENGINE_SWITCHER_MODAL_ID);
  if (el && el.parentNode) el.parentNode.removeChild(el);
}

function renderEngineSwitcherModal() {
  var existing = document.getElementById(ENGINE_SWITCHER_MODAL_ID);
  if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
  ensureEngineSwitcherStyles();

  var backdrop = document.createElement('div');
  backdrop.id = ENGINE_SWITCHER_MODAL_ID;
  backdrop.className = 'agy-eng-backdrop';
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) closeEngineSwitcherModal();
  });

  var modal = document.createElement('div');
  modal.className = 'agy-eng-modal';

  var head = document.createElement('div');
  head.className = 'agy-eng-modal-head';
  var title = document.createElement('h3');
  title.className = 'agy-eng-modal-title';
  title.textContent = 'Engine Switcher';
  var closeBtn = document.createElement('button');
  closeBtn.className = 'agy-eng-modal-close';
  closeBtn.textContent = '✕';
  closeBtn.addEventListener('click', closeEngineSwitcherModal);
  head.appendChild(title);
  head.appendChild(closeBtn);
  modal.appendChild(head);

  var active = engineSwitcherState.activeEngine || 'antigravity';
  var isWin = isEngineSwitcherWindowsDesktop();

  // Antigravity box
  var antBox = document.createElement('div');
  antBox.className = 'agy-eng-engine-box' + (active !== 'opencode' ? ' is-active' : '');
  antBox.innerHTML = '<div class="agy-eng-head"><span class="agy-eng-title">Antigravity Engine</span><span class="agy-eng-pill">'
    + (active !== 'opencode' ? 'Active' : 'Available') + '</span></div>'
    + '<div class="agy-eng-desc">Google Antigravity patched language_server core.</div>';
  var antBtn = document.createElement('button');
  antBtn.className = 'agy-eng-btn';
  antBtn.textContent = 'Switch to Antigravity';
  antBtn.addEventListener('click', function () { performEngineSwitch('antigravity'); });
  antBox.appendChild(antBtn);
  modal.appendChild(antBox);

  // OpenCode box
  var ocBox = document.createElement('div');
  ocBox.className = 'agy-eng-engine-box' + (active === 'opencode' ? ' is-active' : '');
  ocBox.innerHTML = '<div class="agy-eng-head"><span class="agy-eng-title">OpenCode Engine</span><span class="agy-eng-pill">'
    + (active === 'opencode' ? 'Active' : (engineSwitcherState.installed ? 'Installed' : 'Not installed')) + '</span></div>';

  var ocDesc = document.createElement('div');
  ocDesc.className = 'agy-eng-desc';
  ocDesc.textContent = 'Open-source coding agent runtime with LSP, MCP, PTY, and BYOK / Local AI auto-sync.'
    + (engineSwitcherState.version ? (' Installed: v' + engineSwitcherState.version + '.') : '');
  ocBox.appendChild(ocDesc);

  var urlInput = document.createElement('input');
  urlInput.className = 'agy-eng-input';
  urlInput.placeholder = 'Optional custom HTTPS archive URL (blank = official GitHub Releases)';
  var shaInput = document.createElement('input');
  shaInput.className = 'agy-eng-input';
  shaInput.placeholder = 'Optional expected SHA-256 hex digest';

  var progressWrap = document.createElement('div');
  progressWrap.style.display = engineSwitcherState.downloading ? 'block' : 'none';
  var track = document.createElement('div');
  track.className = 'agy-eng-progress-track';
  var fill = document.createElement('div');
  fill.className = 'agy-eng-progress-fill';
  fill.style.width = (engineSwitcherState.percent || 0) + '%';
  track.appendChild(fill);
  progressWrap.appendChild(track);

  var actions = document.createElement('div');
  actions.className = 'agy-eng-actions';

  var dlBtn = document.createElement('button');
  dlBtn.className = 'agy-eng-btn agy-eng-btn-primary';
  dlBtn.textContent = engineSwitcherState.downloading ? 'Downloading…' : 'Download OpenCode';
  dlBtn.disabled = Boolean(engineSwitcherState.downloading);
  dlBtn.addEventListener('click', function () {
    startEngineDownload(urlInput.value.trim(), shaInput.value.trim());
  });

  var importBtn = document.createElement('button');
  importBtn.className = 'agy-eng-btn';
  importBtn.textContent = 'Import Local Binary';
  importBtn.addEventListener('click', function () {
    if (isWin) {
      engineSwitcherState.lastError = 'Copy opencode.exe into engines\\opencode\\ or use Settings.';
      renderEngineSwitcherModal();
      return;
    }
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.importOpenCodeBinary === 'function') {
      b.importOpenCodeBinary(getEngineSwitcherBridgeToken());
    }
  });

  var syncBtn = document.createElement('button');
  syncBtn.className = 'agy-eng-btn';
  syncBtn.textContent = 'Sync BYOK & Local AI';
  syncBtn.addEventListener('click', function () {
    if (!isWin) {
      var b = getEngineSwitcherAndroidBridge();
      if (b && typeof b.syncOpenCodeConfig === 'function') {
        var ok = b.syncOpenCodeConfig(getEngineSwitcherBridgeToken());
        engineSwitcherState.lastError = ok ? 'BYOK & Local AI synced.' : 'Sync failed.';
        renderEngineSwitcherModal();
      }
    } else {
      callEngineDesktopApi('syncConfig', 'POST', {}).then(function (res) {
        engineSwitcherState.lastError = (res && res.ok) ? 'BYOK & Local AI synced.' : ((res && res.error) || 'Sync failed.');
        renderEngineSwitcherModal();
      });
    }
  });

  var handoffBtn = document.createElement('button');
  handoffBtn.className = 'agy-eng-btn';
  handoffBtn.textContent = 'Send context to OpenCode';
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
      markdown: md,
    };
    var copyFallback = function (msg) {
      try {
        if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
          navigator.clipboard.writeText(md);
        }
      } catch (_) {}
      engineSwitcherState.lastError = msg;
      renderEngineSwitcherModal();
    };
    if (isWin) {
      callEngineDesktopApi('saveHandoff', 'POST', payload).then(function (res) {
        if (res && res.ok) {
          engineSwitcherState.lastError = 'Context saved for OpenCode.';
          renderEngineSwitcherModal();
        } else {
          copyFallback('Copied context to clipboard (dispatcher unavailable).');
        }
      }).catch(function () {
        copyFallback('Copied context to clipboard.');
      });
    } else {
      copyFallback('Copied Antigravity context to clipboard for OpenCode handoff.');
    }
  });

  var switchBtn = document.createElement('button');
  switchBtn.className = 'agy-eng-btn agy-eng-btn-primary';
  switchBtn.textContent = active === 'opencode' ? 'Reload OpenCode' : 'Switch to OpenCode';
  switchBtn.addEventListener('click', function () { performEngineSwitch('opencode'); });

  actions.appendChild(dlBtn);
  actions.appendChild(importBtn);
  actions.appendChild(syncBtn);
  actions.appendChild(handoffBtn);
  actions.appendChild(switchBtn);
  ocBox.appendChild(urlInput);
  ocBox.appendChild(shaInput);
  ocBox.appendChild(progressWrap);
  ocBox.appendChild(actions);
  modal.appendChild(ocBox);

  var status = document.createElement('div');
  status.className = 'agy-eng-status';
  status.textContent = engineSwitcherState.lastError || ('Active engine: ' + active);
  modal.appendChild(status);

  backdrop.appendChild(modal);
  (document.body || document.documentElement).appendChild(backdrop);
}

function performEngineSwitch(engineId) {
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.switchEngine === 'function') {
      var ok = b.switchEngine(getEngineSwitcherBridgeToken(), engineId);
      engineSwitcherState.lastError = ok ? ('Switching to ' + engineId + '…') : 'Switch rejected.';
      renderEngineSwitcherModal();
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
      renderEngineSwitcherModal();
    }
  });
}

function startEngineDownload(customUrl, sha) {
  engineSwitcherState.downloading = true;
  engineSwitcherState.lastError = 'Starting download…';
  renderEngineSwitcherModal();
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.installOpenCodeBinary === 'function') {
      var ok = b.installOpenCodeBinary(getEngineSwitcherBridgeToken(), customUrl || '', sha || '');
      engineSwitcherState.lastError = ok ? 'Downloading OpenCode binary…' : 'Download request failed.';
      renderEngineSwitcherModal();
    }
    return;
  }
  callEngineDesktopApi('install', 'POST', { url: customUrl || '', sha256: sha || '' }).then(function (res) {
    engineSwitcherState.downloading = false;
    engineSwitcherState.lastError = (res && res.ok) ? 'Download completed.' : ((res && res.error) || 'Download failed.');
    renderEngineSwitcherModal();
  });
}

function refreshEngineSwitcherCard() {
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.getEngineStatus === 'function') {
      try {
        var st = JSON.parse(b.getEngineStatus(getEngineSwitcherBridgeToken()));
        if (st && typeof st === 'object') {
          engineSwitcherState = Object.assign(engineSwitcherState, st);
        }
      } catch (_) {}
    }
    return Promise.resolve(engineSwitcherState);
  }
  return callEngineDesktopApi('status', 'GET').then(function (st) {
    if (st && typeof st === 'object') {
      engineSwitcherState = Object.assign(engineSwitcherState, st);
    }
    return engineSwitcherState;
  });
}

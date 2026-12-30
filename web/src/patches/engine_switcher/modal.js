/**
 * patches/engine_switcher/modal.js - Lazy Clean Grouped List (Concept A) UI for
 * Settings > Engine: switch between Antigravity and OpenCode runtimes, manage
 * BYOK / Local AI config sync, manage OpenCode binary, inspect diagnostics/logs,
 * and access advanced options.
 */
'use strict';

var engineSwitcherState = {
  activeEngine: 'antigravity',
  installed: false,
  incompatible: false,
  version: '',
  elfKind: '',
  sha256: '',
  installState: 'idle',
  message: '',
  lastError: '',
  statusTone: '',
  downloading: false,
  percent: 0,
  autoSyncByok: true,
  lastSyncAt: 0,
  binarySizeBytes: 0,
  activeWorkspace: '',
  isRunning: false,
  proxyPort: 0,
  openCodePort: 0,
  latestVersion: '',
  updateAvailable: false
};

var engineUiState = {
  advOpen: false,
  diagOpen: false,
  diagData: null,
  confirmUninstall: false,
  customUrl: '',
  sha256: ''
};

var enginePollTimer = 0;
var engineModalA11y = null;
var engineModalEscHandler = null;

function stopEngineDownloadPolling() {
  if (enginePollTimer) {
    clearInterval(enginePollTimer);
    enginePollTimer = 0;
  }
}

function isEngineInstallBusyState(st) {
  var s = st && st.installState ? st.installState : '';
  return s === 'downloading' || s === 'checking' || s === 'verifying';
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
    refreshEngineSwitcherCard().then(function () {
      var st = engineSwitcherState;
      var busy = isEngineInstallBusyState(st);
      st.downloading = busy;
      if (st.installState === 'error') {
        st.statusTone = 'err';
      } else if (st.installState === 'installed') {
        st.statusTone = 'ok';
      } else if (st.installState === 'update_available') {
        st.statusTone = 'ok';
      } else if (st.installState === 'up_to_date') {
        st.statusTone = 'ok';
      } else if (!busy) {
        st.statusTone = '';
      }
      if (!busy) {
        stopEngineDownloadPolling();
      }
      if (busy || modalOpen || paneOpen) {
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
      var busy = isEngineInstallBusyState(engineSwitcherState);
      engineSwitcherState.downloading = busy;
      if (st.installState === 'error' || st.incompatible) {
        engineSwitcherState.statusTone = 'err';
      } else if (st.installState === 'installed' || st.installState === 'update_available' || st.installState === 'up_to_date') {
        engineSwitcherState.statusTone = 'ok';
      }
      if (busy) {
        startEngineDownloadPolling();
      }
      return true;
    }
  } catch (_) {}
  return false;
}

function closeEngineSwitcherModal() {
  if (engineModalA11y) {
    try { engineModalA11y.detach(); } catch (_) {}
    engineModalA11y = null;
  }
  if (engineModalEscHandler && typeof document !== 'undefined') {
    try { document.removeEventListener('keydown', engineModalEscHandler, true); } catch (_) {}
    engineModalEscHandler = null;
  }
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

function formatRelativeTime(epochMs) {
  var n = Number(epochMs);
  if (!isFinite(n) || n <= 0) return 'Not synced yet';
  var diff = Math.max(0, Date.now() - n);
  var sec = Math.floor(diff / 1000);
  if (sec < 45) return 'Synced just now';
  var min = Math.floor(sec / 60);
  if (min < 60) return 'Synced ' + Math.max(1, min) + 'm ago';
  var hr = Math.floor(min / 60);
  if (hr < 24) return 'Synced ' + hr + 'h ago';
  var day = Math.floor(hr / 24);
  return 'Synced ' + day + 'd ago';
}

function makeEngineSvg(kind) {
  var ns = 'http://www.w3.org/2000/svg';
  var svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('width', '18');
  svg.setAttribute('height', '18');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');

  function add(tag, attrs) {
    var node = document.createElementNS(ns, tag);
    for (var k in attrs) {
      if (Object.prototype.hasOwnProperty.call(attrs, k)) node.setAttribute(k, attrs[k]);
    }
    svg.appendChild(node);
  }

  if (kind === 'spark') {
    add('path', { d: 'M12 2L14.8 9.2L22 12L14.8 14.8L12 22L9.2 14.8L2 12L9.2 9.2Z' });
  } else if (kind === 'terminal') {
    add('polyline', { points: '4 17 10 11 4 5' });
    add('line', { x1: '12', y1: '19', x2: '20', y2: '19' });
  } else if (kind === 'refresh') {
    add('polyline', { points: '23 4 23 10 17 10' });
    add('path', { d: 'M20.49 15a9 9 0 1 1-2.12-9.36L23 10' });
  } else if (kind === 'chevronRight') {
    add('polyline', { points: '9 18 15 12 9 6' });
  } else if (kind === 'chevronDown') {
    add('polyline', { points: '6 9 12 15 18 9' });
  } else if (kind === 'import') {
    add('path', { d: 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4' });
    add('polyline', { points: '17 8 12 3 7 8' });
    add('line', { x1: '12', y1: '3', x2: '12', y2: '15' });
  } else if (kind === 'pulse') {
    add('polyline', { points: '22 12 18 12 15 21 9 3 6 12 2 12' });
  } else if (kind === 'models') {
    add('rect', { x: '3', y: '3', width: '7', height: '7', rx: '1' });
    add('rect', { x: '14', y: '3', width: '7', height: '7', rx: '1' });
    add('rect', { x: '14', y: '14', width: '7', height: '7', rx: '1' });
    add('rect', { x: '3', y: '14', width: '7', height: '7', rx: '1' });
  } else if (kind === 'send') {
    add('line', { x1: '22', y1: '2', x2: '11', y2: '13' });
    add('polygon', { points: '22 2 15 22 11 13 2 9 22 2' });
  } else if (kind === 'trash') {
    add('polyline', { points: '3 6 5 6 21 6' });
    add('path', { d: 'M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6' });
    add('path', { d: 'M10 11v6M14 11v6' });
    add('path', { d: 'M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2' });
  }
  return svg;
}

function openEngineAiModelsModal() {
  if (!isEngineSwitcherWindowsDesktop() && typeof isNativeEngineSheetSupported === 'function' && isNativeEngineSheetSupported()) {
    try {
      var b = window.Android || window.AndroidBridge;
      var tok = getEngineSwitcherBridgeToken();
      if (b && tok && typeof b.openNativeSheet === 'function' && b.openNativeSheet(tok, 'ai_models')) {
        return true;
      }
    } catch (_) {}
  }
  if (typeof window.__agAiModels === 'object' && window.__agAiModels && typeof window.__agAiModels.openModal === 'function') {
    window.__agAiModels.openModal();
    return true;
  }
  if (typeof window.__agOpenAiModelsModal === 'function') {
    window.__agOpenAiModelsModal();
    return true;
  }
  if (typeof openAiModelsModal === 'function') {
    openAiModelsModal();
    return true;
  }
  engineSwitcherState.lastError = 'AI Models & API Keys menu is unavailable.';
  engineSwitcherState.statusTone = 'err';
  rerenderActiveEngineViews();
  return false;
}

function refreshEngineDiagnostics() {
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.getOpenCodeDiagnostics === 'function') {
      try {
        var raw = b.getOpenCodeDiagnostics(getEngineSwitcherBridgeToken());
        var parsed = JSON.parse(raw);
        if (parsed && typeof parsed === 'object') {
          engineUiState.diagData = parsed;
          return parsed;
        }
      } catch (_) {}
    }
  }
  engineUiState.diagData = {
    activeEngine: engineSwitcherState.activeEngine,
    isRunning: Boolean(engineSwitcherState.isRunning),
    proxyPort: engineSwitcherState.proxyPort || 0,
    openCodePort: engineSwitcherState.openCodePort || 0,
    installed: engineSwitcherState.installed,
    incompatible: engineSwitcherState.incompatible,
    version: engineSwitcherState.version || '',
    elfKind: engineSwitcherState.elfKind || '',
    sha256: engineSwitcherState.sha256 || '',
    binarySizeBytes: engineSwitcherState.binarySizeBytes || 0,
    binaryPath: engineSwitcherState.binaryPath || '',
    activeWorkspace: engineSwitcherState.activeWorkspace || '',
    lastSyncAt: engineSwitcherState.lastSyncAt || 0,
    logPath: '',
    logTail: ''
  };
  return engineUiState.diagData;
}

function fetchEngineDiagnosticsAsync(onDone) {
  if (!isEngineSwitcherWindowsDesktop()) {
    var data = refreshEngineDiagnostics();
    if (typeof onDone === 'function') onDone(data);
    return;
  }
  callEngineDesktopApi('diagnostics', 'GET').then(function (res) {
    if (res && typeof res === 'object') {
      engineUiState.diagData = res;
    } else {
      refreshEngineDiagnostics();
    }
    if (typeof onDone === 'function') onDone(engineUiState.diagData);
    rerenderActiveEngineViews();
  });
}

function triggerOpenCodeUpdateCheck() {
  engineSwitcherState.lastError = '';
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.checkOpenCodeUpdate === 'function') {
      var ok = b.checkOpenCodeUpdate(getEngineSwitcherBridgeToken());
      if (ok) {
        engineSwitcherState.downloading = true;
        engineSwitcherState.installState = 'checking';
        engineSwitcherState.message = 'Checking GitHub Releases…';
        engineSwitcherState.statusTone = '';
        startEngineDownloadPolling();
        rerenderActiveEngineViews();
      } else {
        engineSwitcherState.lastError = 'Could not start update check.';
        engineSwitcherState.statusTone = 'err';
        rerenderActiveEngineViews();
      }
      return;
    }
  }
  callEngineDesktopApi('checkUpdate', 'POST', {}).then(function (res) {
    if (res && res.ok) {
      engineSwitcherState.downloading = true;
      engineSwitcherState.installState = 'checking';
      engineSwitcherState.message = 'Checking GitHub Releases…';
      engineSwitcherState.statusTone = '';
      startEngineDownloadPolling();
      rerenderActiveEngineViews();
    } else {
      engineSwitcherState.downloading = false;
      engineSwitcherState.installState = 'error';
      engineSwitcherState.message = '';
      engineSwitcherState.lastError = (res && res.error) || 'Could not start update check.';
      engineSwitcherState.statusTone = 'err';
      rerenderActiveEngineViews();
    }
  });
}

function triggerImportOpenCodeBinary() {
  var isWin = isEngineSwitcherWindowsDesktop();
  if (isWin) {
    engineSwitcherState.lastError = 'Copy opencode.exe into engines\\opencode\\ or use Settings.';
    engineSwitcherState.statusTone = '';
    rerenderActiveEngineViews();
    return;
  }
  var b = getEngineSwitcherAndroidBridge();
  if (b && typeof b.importOpenCodeBinary === 'function') {
    var ok = b.importOpenCodeBinary(getEngineSwitcherBridgeToken());
    if (!ok) {
      engineSwitcherState.lastError = 'Could not open file picker.';
      engineSwitcherState.statusTone = 'err';
      rerenderActiveEngineViews();
    }
  }
}

function syncOpenCodeConfigNow() {
  if (!isEngineSwitcherWindowsDesktop()) {
    var b = getEngineSwitcherAndroidBridge();
    if (b && typeof b.syncOpenCodeConfig === 'function') {
      var ok = b.syncOpenCodeConfig(getEngineSwitcherBridgeToken());
      engineSwitcherState.lastError = ok ? 'BYOK & Local AI synced to opencode.json.' : 'Sync failed.';
      engineSwitcherState.statusTone = ok ? 'ok' : 'err';
      if (ok) {
        engineSwitcherState.lastSyncAt = Date.now();
        refreshEngineSwitcherCard().then(function () {
          rerenderActiveEngineViews();
        });
        return;
      }
      rerenderActiveEngineViews();
      return;
    }
  }
  callEngineDesktopApi('syncConfig', 'POST', {}).then(function (res) {
    var ok = Boolean(res && res.ok);
    engineSwitcherState.lastError = ok ? 'BYOK & Local AI synced to opencode.json.' : ((res && res.error) || 'Sync failed.');
    engineSwitcherState.statusTone = ok ? 'ok' : 'err';
    if (ok) {
      engineSwitcherState.lastSyncAt = (res && typeof res.lastSyncAt === 'number' && res.lastSyncAt > 0)
        ? res.lastSyncAt
        : Date.now();
      refreshEngineSwitcherCard().then(function () {
        rerenderActiveEngineViews();
      });
      return;
    }
    rerenderActiveEngineViews();
  });
}

function sendEngineSessionContext() {
  var isWin = isEngineSwitcherWindowsDesktop();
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
    workspace: engineSwitcherState.workspace || engineSwitcherState.activeWorkspace || '',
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
}

function triggerUninstallOpenCode() {
  if (!engineUiState.confirmUninstall) {
    engineUiState.confirmUninstall = true;
    rerenderActiveEngineViews();
    return;
  }
  engineUiState.confirmUninstall = false;
  if (isEngineSwitcherWindowsDesktop()) {
    callEngineDesktopApi('uninstall', 'POST', {}).then(function (res) {
      if (res && res.ok) {
        engineSwitcherState.lastError = 'OpenCode binary removed.';
        engineSwitcherState.statusTone = 'ok';
        refreshEngineSwitcherCard().then(function () {
          rerenderActiveEngineViews();
        });
      } else {
        engineSwitcherState.lastError = (res && res.error) || 'Could not uninstall OpenCode binary.';
        engineSwitcherState.statusTone = 'err';
        rerenderActiveEngineViews();
      }
    });
    return;
  }
  var b = getEngineSwitcherAndroidBridge();
  if (!b || typeof b.uninstallOpenCodeBinary !== 'function') {
    engineSwitcherState.lastError = 'Uninstall is not available on this build.';
    engineSwitcherState.statusTone = 'err';
    rerenderActiveEngineViews();
    return;
  }
  try {
    var res = JSON.parse(b.uninstallOpenCodeBinary(getEngineSwitcherBridgeToken()));
    if (res && res.ok) {
      engineSwitcherState.lastError = 'OpenCode binary removed.';
      engineSwitcherState.statusTone = 'ok';
      refreshEngineSwitcherCard().then(function () {
        rerenderActiveEngineViews();
      });
    } else {
      engineSwitcherState.lastError = (res && res.error) || 'Could not uninstall OpenCode binary.';
      engineSwitcherState.statusTone = 'err';
      rerenderActiveEngineViews();
    }
  } catch (_) {
    engineSwitcherState.lastError = 'Uninstall request failed.';
    engineSwitcherState.statusTone = 'err';
    rerenderActiveEngineViews();
  }
}

function makeEngineRow(opts) {
  var tag = opts.onClick ? 'button' : 'div';
  var cls = 'agy-eng-row' + (opts.onClick ? ' agy-eng-row-btn' : '') + (opts.selected ? ' agy-eng-row-selected' : '');
  var row = makeEngineEl(tag, cls);
  if (opts.onClick) {
    row.type = 'button';
    row.addEventListener('click', opts.onClick);
  }
  if (opts.radioSelected !== undefined) {
    var ring = makeEngineEl('span', 'agy-eng-ring' + (opts.radioSelected ? ' is-selected' : ''));
    row.appendChild(ring);
  } else if (opts.icon) {
    var iconWrap = makeEngineEl('span', 'agy-eng-row-icon' + (opts.iconAccent ? ' agy-eng-row-icon-accent' : ''));
    iconWrap.appendChild(makeEngineSvg(opts.icon));
    row.appendChild(iconWrap);
  }
  var main = makeEngineEl('div', 'agy-eng-row-main');
  main.appendChild(makeEngineEl('div', 'agy-eng-row-title', opts.title || ''));
  if (opts.subtitle) {
    main.appendChild(makeEngineEl('div', 'agy-eng-row-sub', opts.subtitle));
  }
  row.appendChild(main);
  if (opts.trail) {
    row.appendChild(opts.trail);
  }
  return row;
}

function appendChevron(trail, direction) {
  var chev = makeEngineEl('span', 'agy-eng-chevron');
  chev.appendChild(makeEngineSvg(direction === 'down' ? 'chevronDown' : 'chevronRight'));
  trail.appendChild(chev);
}

function buildEngineControlsContent(container, options) {
  var opts = options || {};
  var active = engineSwitcherState.activeEngine || 'antigravity';
  var isOcActive = active === 'opencode';
  var installed = Boolean(engineSwitcherState.installed);
  var isBusy = Boolean(engineSwitcherState.downloading);
  var isWin = isEngineSwitcherWindowsDesktop();
  var bridge = isWin ? null : getEngineSwitcherAndroidBridge();
  var tok = getEngineSwitcherBridgeToken();

  // 1. ACTIVE ENGINE — unified compact radio card
  container.appendChild(makeEngineEl('div', 'agy-eng-section-label', 'Active Engine'));
  var engineGroup = makeEngineEl('div', 'agy-eng-group');

  var antTrail = makeEngineEl('div', 'agy-eng-row-trail');
  antTrail.appendChild(makeEngineEl('span', 'agy-eng-pill' + (!isOcActive ? '' : ' agy-eng-pill-muted'), !isOcActive ? 'Active' : 'Ready'));
  engineGroup.appendChild(makeEngineRow({
    radioSelected: !isOcActive,
    selected: !isOcActive,
    icon: 'spark',
    iconAccent: !isOcActive,
    title: 'Antigravity',
    subtitle: 'Built-in cloud agent runtime',
    trail: antTrail,
    onClick: isOcActive ? function () { performEngineSwitch('antigravity'); } : null
  }));

  var ocSubtitle = 'Local open-source runtime';
  if (engineSwitcherState.incompatible) {
    ocSubtitle = 'Incompatible musl binary · reinstall required';
  } else if (installed && engineSwitcherState.version) {
    ocSubtitle = 'Local open-source runtime · v' + engineSwitcherState.version;
  } else if (installed) {
    ocSubtitle = 'Local open-source runtime · Installed';
  } else {
    ocSubtitle = 'Local open-source runtime · Not installed';
  }
  var ocPillText = (isOcActive && installed)
    ? 'Active'
    : (engineSwitcherState.incompatible ? 'MUSL' : (installed ? 'Ready' : 'Install'));
  var ocPillCls = 'agy-eng-pill' + (
    engineSwitcherState.incompatible
      ? ' agy-eng-pill-err'
      : ((isOcActive && installed) ? '' : (installed ? ' agy-eng-pill-ok' : ' agy-eng-pill-warn'))
  );
  var ocTrail = makeEngineEl('div', 'agy-eng-row-trail');
  ocTrail.appendChild(makeEngineEl('span', ocPillCls, ocPillText));
  if (!isOcActive && installed && !isBusy) {
    appendChevron(ocTrail, 'right');
  }
  engineGroup.appendChild(makeEngineRow({
    radioSelected: isOcActive && installed,
    selected: isOcActive && installed,
    icon: 'terminal',
    iconAccent: isOcActive && installed,
    title: 'OpenCode',
    subtitle: ocSubtitle,
    trail: ocTrail,
    onClick: function () {
      if (isBusy) return;
      if (installed && !engineSwitcherState.incompatible) {
        if (!isOcActive) performEngineSwitch('opencode');
        return;
      }
      startEngineDownload(engineUiState.customUrl.trim(), engineUiState.sha256.trim());
    }
  }));
  container.appendChild(engineGroup);

  // 2. CONFIGURATION — 3 uniform rows
  container.appendChild(makeEngineEl('div', 'agy-eng-section-label', 'Configuration'));
  var configGroup = makeEngineEl('div', 'agy-eng-group');

  var autoTrail = makeEngineEl('div', 'agy-eng-row-trail');
  var canToggleAutoSync = isWin || Boolean(bridge && typeof bridge.setOpenCodeAutoSync === 'function');
  if (canToggleAutoSync) {
    var sw = makeEngineEl('button', 'agy-eng-switch');
    sw.type = 'button';
    sw.setAttribute('role', 'switch');
    sw.setAttribute('aria-checked', engineSwitcherState.autoSyncByok ? 'true' : 'false');
    sw.setAttribute('aria-label', 'Auto-sync BYOK & Local AI');
    sw.appendChild(makeEngineEl('span', 'agy-eng-switch-thumb'));
    sw.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var next = !engineSwitcherState.autoSyncByok;
      if (isWin) {
        callEngineDesktopApi('setAutoSync', 'POST', { enabled: next }).then(function (res) {
          if (res && res.ok) {
            engineSwitcherState.autoSyncByok = next;
            engineSwitcherState.lastError = next
              ? 'Auto-sync BYOK & Local AI enabled.'
              : 'Auto-sync BYOK & Local AI disabled.';
            engineSwitcherState.statusTone = 'ok';
          } else {
            engineSwitcherState.lastError = (res && res.error) || 'Could not update auto-sync preference.';
            engineSwitcherState.statusTone = 'err';
          }
          rerenderActiveEngineViews();
        });
        return;
      }
      try {
        var ok = bridge.setOpenCodeAutoSync(tok, next);
        if (ok) {
          engineSwitcherState.autoSyncByok = next;
          engineSwitcherState.lastError = next
            ? 'Auto-sync BYOK & Local AI enabled.'
            : 'Auto-sync BYOK & Local AI disabled.';
          engineSwitcherState.statusTone = 'ok';
          rerenderActiveEngineViews();
        }
      } catch (_) {}
    });
    autoTrail.appendChild(sw);
  } else {
    autoTrail.appendChild(makeEngineEl('span', 'agy-eng-trail-text', engineSwitcherState.autoSyncByok ? 'On' : 'Off'));
  }
  configGroup.appendChild(makeEngineRow({
    icon: 'refresh',
    title: 'Auto-sync BYOK & Local AI',
    subtitle: 'Update opencode.json on launch',
    trail: autoTrail
  }));

  var modelsTrail = makeEngineEl('div', 'agy-eng-row-trail');
  modelsTrail.appendChild(makeEngineEl('span', 'agy-eng-trail-text', 'Manage providers'));
  appendChevron(modelsTrail, 'right');
  configGroup.appendChild(makeEngineRow({
    icon: 'models',
    title: 'AI Models & API Keys',
    subtitle: 'Configure BYOK providers and Local AI',
    trail: modelsTrail,
    onClick: function () { openEngineAiModelsModal(); }
  }));

  var syncTrail = makeEngineEl('div', 'agy-eng-row-trail');
  syncTrail.appendChild(makeEngineEl('span', 'agy-eng-trail-text', formatRelativeTime(engineSwitcherState.lastSyncAt)));
  appendChevron(syncTrail, 'right');
  configGroup.appendChild(makeEngineRow({
    icon: 'refresh',
    title: 'Sync Config Now',
    subtitle: 'Write providers & MCP into opencode.json',
    trail: syncTrail,
    onClick: function () { syncOpenCodeConfigNow(); }
  }));
  container.appendChild(configGroup);

  // 3. OPENCODE BINARY
  container.appendChild(makeEngineEl('div', 'agy-eng-section-label', 'OpenCode Binary'));
  var binaryGroup = makeEngineEl('div', 'agy-eng-group');

  if (isBusy) {
    var busyPct = Math.max(0, Math.min(100, Number(engineSwitcherState.percent) || 0));
    var busyRow = makeEngineEl('div', 'agy-eng-row');
    var busyMain = makeEngineEl('div', 'agy-eng-row-main');
    busyMain.appendChild(makeEngineEl('div', 'agy-eng-row-title', engineSwitcherState.message || ('Installing OpenCode… ' + (busyPct > 0 ? (busyPct + '%') : ''))));
    var pWrap = makeEngineEl('div', 'agy-eng-progress-wrap');
    var track = makeEngineEl('div', 'agy-eng-progress-track');
    var fill = makeEngineEl('div', 'agy-eng-progress-fill' + (busyPct <= 0 ? ' is-indeterminate' : ''));
    if (busyPct > 0) fill.style.width = busyPct + '%';
    track.appendChild(fill);
    pWrap.appendChild(track);
    busyMain.appendChild(pWrap);
    busyRow.appendChild(busyMain);
    var cancelBtn = makeEngineEl('button', 'agy-eng-text-btn agy-eng-text-btn-danger', 'Cancel');
    cancelBtn.type = 'button';
    cancelBtn.addEventListener('click', function () {
      if (isWin) {
        callEngineDesktopApi('cancel', 'POST', {}).then(function () {
          stopEngineDownloadPolling();
          engineSwitcherState.downloading = false;
          engineSwitcherState.installState = 'idle';
          engineSwitcherState.percent = 0;
          engineSwitcherState.message = '';
          engineSwitcherState.lastError = 'Download cancelled.';
          engineSwitcherState.statusTone = '';
          rerenderActiveEngineViews();
        });
        return;
      }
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
    busyRow.appendChild(cancelBtn);
    binaryGroup.appendChild(busyRow);
  } else {
    // Row 1: Update Check / Install
    var updateSub = 'Not installed yet';
    if (installed) {
      var metaBits = [];
      if (engineSwitcherState.version) metaBits.push('v' + engineSwitcherState.version);
      if (engineSwitcherState.elfKind) metaBits.push('ARM64 · ' + engineSwitcherState.elfKind.toLowerCase());
      var sizeStr = typeof formatEngineBytes === 'function' ? formatEngineBytes(engineSwitcherState.binarySizeBytes) : '';
      if (sizeStr) metaBits.push(sizeStr);
      updateSub = metaBits.join(' · ') || 'Installed';
      if (engineSwitcherState.updateAvailable && engineSwitcherState.latestVersion) {
        updateSub = 'Update available: v' + engineSwitcherState.latestVersion + ' (installed v' + engineSwitcherState.version + ')';
      }
    } else if (engineSwitcherState.latestVersion) {
      updateSub = 'Latest release: v' + engineSwitcherState.latestVersion;
    }

    var updateLabel;
    var canCheckUpdate = isWin || Boolean(!isWin && bridge && typeof bridge.checkOpenCodeUpdate === 'function');
    if (!installed) {
      updateLabel = 'Install';
    } else if (engineSwitcherState.updateAvailable) {
      updateLabel = 'Update';
    } else if (canCheckUpdate) {
      updateLabel = 'Check';
    } else {
      updateLabel = 'Reinstall';
    }
    var updateTrail = makeEngineEl('div', 'agy-eng-row-trail');
    var updateBtn = makeEngineEl('button', 'agy-eng-text-btn', updateLabel);
    updateBtn.type = 'button';
    updateBtn.addEventListener('click', function () {
      if (!installed || engineSwitcherState.updateAvailable) {
        startEngineDownload(engineUiState.customUrl.trim(), engineUiState.sha256.trim());
      } else if (canCheckUpdate) {
        triggerOpenCodeUpdateCheck();
      } else {
        startEngineDownload(engineUiState.customUrl.trim(), engineUiState.sha256.trim());
      }
    });
    updateTrail.appendChild(updateBtn);
    binaryGroup.appendChild(makeEngineRow({
      icon: 'import',
      title: 'Update Check',
      subtitle: updateSub,
      trail: updateTrail
    }));

    // Row 2: Import Local Binary
    var importTrail = makeEngineEl('div', 'agy-eng-row-trail');
    appendChevron(importTrail, 'right');
    binaryGroup.appendChild(makeEngineRow({
      icon: 'import',
      title: 'Import Local Binary',
      subtitle: 'Install from .tar.gz or local ARM64 file',
      trail: importTrail,
      onClick: triggerImportOpenCodeBinary
    }));

    // Row 3: Diagnostics & Logs
    var diagTrail = makeEngineEl('div', 'agy-eng-row-trail');
    appendChevron(diagTrail, engineUiState.diagOpen ? 'down' : 'right');
    binaryGroup.appendChild(makeEngineRow({
      icon: 'pulse',
      title: 'Diagnostics & Logs',
      subtitle: 'View runtime status, ports & logs',
      trail: diagTrail,
      onClick: function () {
        engineUiState.diagOpen = !engineUiState.diagOpen;
        if (engineUiState.diagOpen) {
          if (isWin) {
            fetchEngineDiagnosticsAsync();
          } else {
            refreshEngineDiagnostics();
          }
        }
        rerenderActiveEngineViews();
      }
    }));

    if (engineUiState.diagOpen) {
      var diag = engineUiState.diagData || refreshEngineDiagnostics();
      var diagBox = makeEngineEl('div', 'agy-eng-diag-box');
      var grid = makeEngineEl('div', 'agy-eng-diag-grid');
      var diagItems = [
        ['Runtime', diag.isRunning ? 'Running' : (isOcActive ? 'Starting' : 'Standby')],
        ['Proxy Port', diag.proxyPort ? String(diag.proxyPort) : '—'],
        ['OpenCode Port', diag.openCodePort ? String(diag.openCodePort) : '—'],
        ['Binary Size', (typeof formatEngineBytes === 'function' && formatEngineBytes(diag.binarySizeBytes)) || '—'],
        ['ELF Kind', diag.elfKind || '—'],
        ['SHA-256', diag.sha256 ? (String(diag.sha256).slice(0, 12) + '…') : '—'],
        ['Workspace', diag.activeWorkspace || 'Default'],
        ['Last Sync', formatRelativeTime(diag.lastSyncAt)]
      ];
      for (var i = 0; i < diagItems.length; i++) {
        var dItem = makeEngineEl('div', 'agy-eng-diag-item');
        dItem.appendChild(makeEngineEl('div', 'agy-eng-diag-key', diagItems[i][0]));
        var valEl = makeEngineEl('div', 'agy-eng-diag-val', diagItems[i][1]);
        if (diagItems[i][0] === 'SHA-256' && diag.sha256) valEl.title = String(diag.sha256);
        dItem.appendChild(valEl);
        grid.appendChild(dItem);
      }
      diagBox.appendChild(grid);

      var diagActions = makeEngineEl('div', 'agy-eng-diag-actions');
      var refreshDiagBtn = makeEngineEl('button', 'agy-eng-btn', 'Refresh');
      refreshDiagBtn.type = 'button';
      refreshDiagBtn.addEventListener('click', function () {
        refreshEngineSwitcherCard().then(function () {
          if (isWin) {
            fetchEngineDiagnosticsAsync();
          } else {
            refreshEngineDiagnostics();
            rerenderActiveEngineViews();
          }
        });
      });
      diagActions.appendChild(refreshDiagBtn);

      if (isOcActive && installed) {
        var reloadBtn = makeEngineEl('button', 'agy-eng-btn', 'Reload OpenCode');
        reloadBtn.type = 'button';
        reloadBtn.addEventListener('click', function () { performEngineSwitch('opencode'); });
        diagActions.appendChild(reloadBtn);
      }
      if (diag.logTail) {
        var copyLogsBtn = makeEngineEl('button', 'agy-eng-btn', 'Copy Logs');
        copyLogsBtn.type = 'button';
        copyLogsBtn.addEventListener('click', function () {
          try {
            if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
              navigator.clipboard.writeText(diag.logTail);
            }
          } catch (_) {}
          engineSwitcherState.lastError = 'Runtime logs copied to clipboard.';
          engineSwitcherState.statusTone = 'ok';
          rerenderActiveEngineViews();
        });
        diagActions.appendChild(copyLogsBtn);
      }
      if (diagActions.childNodes.length > 0) {
        diagBox.appendChild(diagActions);
      }
      var logPre = makeEngineEl('pre', 'agy-eng-log-pre', diag.logTail
        ? diag.logTail
        : 'No runtime logs recorded yet.');
      diagBox.appendChild(logPre);
      binaryGroup.appendChild(diagBox);
    }
  }
  container.appendChild(binaryGroup);

  // 4. Collapsible Advanced options footer
  var advToggle = makeEngineEl('button', 'agy-eng-adv-toggle');
  advToggle.type = 'button';
  var advTextWrap = makeEngineEl('div');
  advTextWrap.appendChild(makeEngineEl('div', '', 'Advanced options'));
  advTextWrap.appendChild(makeEngineEl('div', 'agy-eng-adv-caption', 'Custom URL, SHA-256, context handoff, uninstall'));
  advToggle.appendChild(advTextWrap);
  var advChev = makeEngineEl('span', 'agy-eng-chevron');
  advChev.appendChild(makeEngineSvg(engineUiState.advOpen ? 'chevronDown' : 'chevronRight'));
  advToggle.appendChild(advChev);
  advToggle.addEventListener('click', function () {
    engineUiState.advOpen = !engineUiState.advOpen;
    rerenderActiveEngineViews();
  });
  container.appendChild(advToggle);

  if (engineUiState.advOpen) {
    var advPanel = makeEngineEl('div', 'agy-eng-adv-panel');
    if (!isBusy) {
      var advFields = makeEngineEl('div', 'agy-eng-adv-fields');
      var urlInput = makeEngineEl('input', 'agy-eng-input');
      urlInput.type = 'url';
      urlInput.placeholder = 'Custom HTTPS .tar.gz URL (blank = GitHub Releases)';
      urlInput.value = engineUiState.customUrl;
      urlInput.addEventListener('input', function () { engineUiState.customUrl = urlInput.value; });
      var shaInput = makeEngineEl('input', 'agy-eng-input');
      shaInput.type = 'text';
      shaInput.placeholder = 'SHA-256 hex digest (required for custom URL)';
      shaInput.value = engineUiState.sha256;
      shaInput.addEventListener('input', function () { engineUiState.sha256 = shaInput.value; });
      advFields.appendChild(urlInput);
      advFields.appendChild(shaInput);
      var reinstallBtn = makeEngineEl('button', 'agy-eng-btn agy-eng-btn-primary', installed ? 'Download / Reinstall ARM64' : 'Download ARM64');
      reinstallBtn.type = 'button';
      reinstallBtn.addEventListener('click', function () {
        startEngineDownload(urlInput.value.trim(), shaInput.value.trim());
      });
      advFields.appendChild(reinstallBtn);
      advPanel.appendChild(advFields);
    }

    advPanel.appendChild(makeEngineEl('div', 'agy-eng-divider'));

    var handoffTrail = makeEngineEl('div', 'agy-eng-row-trail');
    appendChevron(handoffTrail, 'right');
    advPanel.appendChild(makeEngineRow({
      icon: 'send',
      title: 'Send Session Context',
      subtitle: 'Hand off current conversation to OpenCode',
      trail: handoffTrail,
      onClick: sendEngineSessionContext
    }));

    var canUninstall = isWin || Boolean(!isWin && bridge && typeof bridge.uninstallOpenCodeBinary === 'function');
    if (installed && canUninstall) {
      advPanel.appendChild(makeEngineEl('div', 'agy-eng-divider'));
      var uninstallTrail = makeEngineEl('div', 'agy-eng-row-trail');
      var uninstallLabel = engineUiState.confirmUninstall
        ? 'Tap again to remove'
        : ('Remove' + (typeof formatEngineBytes === 'function' && formatEngineBytes(engineSwitcherState.binarySizeBytes) ? ' · ' + formatEngineBytes(engineSwitcherState.binarySizeBytes) : ''));
      var uninstallBtn = makeEngineEl('button', 'agy-eng-text-btn agy-eng-text-btn-danger', uninstallLabel);
      uninstallBtn.type = 'button';
      if (isOcActive) {
        uninstallBtn.disabled = true;
        uninstallBtn.title = 'Switch to Antigravity first';
      }
      uninstallBtn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        triggerUninstallOpenCode();
      });
      uninstallTrail.appendChild(uninstallBtn);
      advPanel.appendChild(makeEngineRow({
        icon: 'trash',
        title: 'Uninstall OpenCode Binary',
        subtitle: isOcActive ? 'Switch to Antigravity before uninstalling' : 'Free binary storage on this device',
        trail: uninstallTrail
      }));
    }
    container.appendChild(advPanel);
  }

  // 5. Inline status banner
  var statusBanner = engineSwitcherState.lastError ||
    (!isBusy && (engineSwitcherState.installState === 'installed' ||
      engineSwitcherState.installState === 'update_available' ||
      engineSwitcherState.installState === 'up_to_date') ? engineSwitcherState.message : '') ||
    (!isBusy && engineSwitcherState.incompatible
      ? 'Installed OpenCode binary is a musl build (incompatible with Paragrav\'s glibc runtime). Tap Install or Update to fetch the glibc ARM64 build.'
      : '');
  if (statusBanner) {
    var stCls = 'agy-eng-status';
    if (engineSwitcherState.statusTone === 'ok') stCls += ' agy-eng-status-ok';
    else if (engineSwitcherState.statusTone === 'err' || (!engineSwitcherState.lastError && engineSwitcherState.incompatible)) stCls += ' agy-eng-status-err';
    container.appendChild(makeEngineEl('div', stCls, statusBanner));
  }
}

function renderEnginePaneBody(pane) {
  ensureEngineSwitcherStyles();
  pane.innerHTML = '';
  var head = makeEngineEl('div', 'agy-eng-pane-head');
  var titleWrap = makeEngineEl('div');
  titleWrap.appendChild(makeEngineEl('h2', 'agy-eng-pane-title', 'Engine'));
  titleWrap.appendChild(makeEngineEl('div', 'agy-eng-pane-sub', 'Choose your coding runtime and manage sync.'));
  head.appendChild(titleWrap);
  var active = engineSwitcherState.activeEngine || 'antigravity';
  head.appendChild(makeEngineEl('span', 'agy-eng-pill', active === 'opencode' ? 'OpenCode' : 'Antigravity'));
  pane.appendChild(head);
  buildEngineControlsContent(pane, {});
}

function renderEngineSwitcherModal() {
  if (engineModalA11y) {
    try { engineModalA11y.detach(); } catch (_) {}
    engineModalA11y = null;
  }
  if (engineModalEscHandler && typeof document !== 'undefined') {
    try { document.removeEventListener('keydown', engineModalEscHandler, true); } catch (_) {}
    engineModalEscHandler = null;
  }
  var existing = document.getElementById(ENGINE_SWITCHER_MODAL_ID);
  if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
  ensureEngineSwitcherStyles();

  var backdrop = makeEngineEl('div', 'agy-eng-backdrop');
  backdrop.id = ENGINE_SWITCHER_MODAL_ID;
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) closeEngineSwitcherModal();
  });

  var modal = makeEngineEl('div', 'agy-eng-modal');
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'Engine');
  var head = makeEngineEl('div', 'agy-eng-modal-head');
  head.appendChild(makeEngineEl('h3', 'agy-eng-modal-title', 'Engine'));
  var closeBtn = makeEngineEl('button', 'agy-eng-modal-close', '✕');
  closeBtn.type = 'button';
  closeBtn.setAttribute('aria-label', 'Close');
  closeBtn.addEventListener('click', closeEngineSwitcherModal);
  head.appendChild(closeBtn);
  modal.appendChild(head);

  buildEngineControlsContent(modal, {});
  backdrop.appendChild(modal);
  (document.body || document.documentElement).appendChild(backdrop);

  if (typeof window !== 'undefined' && window.__agModalA11y && typeof window.__agModalA11y.attach === 'function') {
    engineModalA11y = window.__agModalA11y.attach(backdrop, modal, closeEngineSwitcherModal, { label: 'Engine' });
  } else {
    engineModalEscHandler = function (ev) {
      if (ev && (ev.key === 'Escape' || ev.keyCode === 27)) {
        closeEngineSwitcherModal();
      }
    };
    document.addEventListener('keydown', engineModalEscHandler, true);
  }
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
  if (data.openCode && typeof data.openCode === 'object') {
    if (typeof data.isRunning !== 'boolean' && typeof data.openCode.running === 'boolean') {
      data.isRunning = data.openCode.running;
    }
    if (!data.openCodePort && typeof data.openCode.port === 'number' && data.openCode.port > 0) {
      data.openCodePort = data.openCode.port;
    }
    if (!data.binaryPath && typeof data.openCode.binaryPath === 'string' && data.openCode.binaryPath) {
      data.binaryPath = data.openCode.binaryPath;
    }
  }
  if (dl) {
    var dlKeys = [
      'state', 'percent', 'message', 'lastError', 'installed', 'version',
      'latestVersion', 'updateAvailable', 'binarySizeBytes', 'elfKind',
      'sha256', 'binaryPath', 'lastSyncAt'
    ];
    for (var i = 0; i < dlKeys.length; i++) {
      var k = dlKeys[i];
      if (dl[k] !== undefined && dl[k] !== null && dl[k] !== '') {
        if (k === 'state') data.installState = dl.state;
        else data[k] = dl[k];
      }
    }
  }
  engineSwitcherState = Object.assign(engineSwitcherState, data);
  engineSwitcherState.downloading = isEngineInstallBusyState(engineSwitcherState);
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

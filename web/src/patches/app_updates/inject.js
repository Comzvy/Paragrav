/**
 * patches/app_updates/inject.js - Injects Settings -> General -> Updates card
 * for both Android (built-in GitHub Releases in-app updater) and Windows 11
 * Desktop (built-in GitHub Releases auto-updater backed by /__paragrav_updates/*),
 * plus once-per-launch native state hydration.
 */
'use strict';

var desktopUpdaterState = null;
var desktopUpdaterBusy = false;
var androidUpdaterInitialized = false;
var lastKnownCoreState = null;
var APP_UPDATES_INLINE_STYLE_ID = 'agy-app-updates-inline-styles';

function ensureAppUpdatesCardStyles() {
  if (typeof document === 'undefined') return;
  if (document.getElementById(APP_UPDATES_STYLE_ID)) return;
  if (typeof isNativeAppUpdatesSheetSupported !== 'function' || !isNativeAppUpdatesSheetSupported()) {
    ensureAppUpdatesStyles();
    return;
  }
  if (document.getElementById(APP_UPDATES_INLINE_STYLE_ID)) return;
  var style = document.createElement('style');
  style.id = APP_UPDATES_INLINE_STYLE_ID;
  style.setAttribute('data-agy', 'app-updates-inline-styles');
  style.textContent = [
    '.agy-upd-card {',
    '  background: var(--card, rgba(128, 128, 128, 0.08));',
    '  border: 1px solid var(--border, rgba(128, 128, 128, 0.24));',
    '  border-radius: 12px; padding: 14px 16px;',
    '  display: flex; flex-direction: column; gap: 12px;',
    '  color: var(--foreground, inherit);',
    '}',
    '.agy-upd-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 10px; flex-wrap: wrap; }',
    '.agy-upd-title-wrap { min-width: 0; flex: 1 1 200px; }',
    '.agy-upd-title { font-size: var(--text-sm, 13px); font-weight: 600; line-height: 1.35; }',
    '.agy-upd-desc { font-size: var(--text-xs, 12px); color: var(--muted-foreground, #8e9299); line-height: 1.45; margin-top: 3px; }',
    '.agy-upd-pill {',
    '  display: inline-flex; align-items: center; gap: 5px;',
    '  font-size: 11px; font-weight: 600; padding: 3px 9px; border-radius: 999px;',
    '  background: var(--secondary, rgba(128, 128, 128, 0.16));',
    '  border: 1px solid var(--border, rgba(128, 128, 128, 0.24));',
    '  color: var(--foreground, inherit); white-space: nowrap; flex-shrink: 0;',
    '}',
    '.agy-upd-pill-new { background: rgba(49, 133, 255, 0.16); border-color: rgba(49, 133, 255, 0.45); color: var(--primary, #3185FF); }',
    '.agy-upd-status {',
    '  font-size: 12px; line-height: 1.45; padding: 8px 10px; border-radius: 8px;',
    '  background: var(--secondary, rgba(128, 128, 128, 0.10));',
    '  border: 1px solid var(--border, rgba(128, 128, 128, 0.18)); word-break: break-word;',
    '}',
    '.agy-upd-status-err { border-color: rgba(239, 68, 68, 0.45); background: rgba(239, 68, 68, 0.10); }',
    '.agy-upd-status-ok { border-color: rgba(34, 197, 94, 0.42); background: rgba(34, 197, 94, 0.10); }',
    '.agy-upd-status-warn { border-color: rgba(245, 158, 11, 0.45); background: rgba(245, 158, 11, 0.12); }',
    '.agy-upd-progress-wrap { display: flex; flex-direction: column; gap: 5px; }',
    '.agy-upd-progress-track { width: 100%; height: 5px; border-radius: 999px; background: rgba(128, 128, 128, 0.22); overflow: hidden; position: relative; }',
    '.agy-upd-progress-fill { height: 100%; border-radius: 999px; background: var(--primary, #3185FF); transition: width 140ms ease; }',
    '.agy-upd-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }',
    '.agy-upd-btn {',
    '  appearance: none; display: inline-flex; align-items: center; justify-content: center; gap: 6px;',
    '  padding: 7px 12px; border-radius: 8px; font-size: 12px; font-weight: 500; line-height: 1.2;',
    '  cursor: pointer; border: 1px solid var(--border, rgba(128, 128, 128, 0.28));',
    '  background: var(--secondary, rgba(128, 128, 128, 0.14)); color: var(--foreground, inherit); font-family: inherit;',
    '}',
    '.agy-upd-btn:disabled { opacity: 0.55; cursor: default; }',
    '.agy-upd-btn-primary { background: var(--primary, #3185FF); border-color: transparent; color: var(--primary-foreground, #FFFFFF); }',
    '.agy-upd-btn-danger { background: rgba(239, 68, 68, 0.14); border-color: rgba(239, 68, 68, 0.36); color: #ef4444; }',
    '.agy-upd-toggles { display: flex; flex-direction: column; gap: 8px; padding-top: 8px; border-top: 1px solid var(--border, rgba(128, 128, 128, 0.18)); }',
    '.agy-upd-toggle-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; font-size: 12px; cursor: pointer; }',
    '.agy-upd-toggle-text { min-width: 0; flex: 1; }',
    '.agy-upd-toggle-label { font-weight: 500; }',
    '.agy-upd-toggle-sub { font-size: 11px; color: var(--muted-foreground, #8e9299); }',
    '.agy-upd-checkbox { width: 16px; height: 16px; flex-shrink: 0; cursor: pointer; accent-color: var(--primary, #3185FF); }',
    '.agy-upd-nav-dot { width: 7px; height: 7px; border-radius: 999px; background: var(--primary, #3185FF); flex-shrink: 0; margin-left: auto; }',
    '.agy-upd-summary-btn {',
    '  appearance: none; width: 100%; text-align: left; font-family: inherit; color: inherit;',
    '  background: transparent; border: none; padding: 2px 0; cursor: pointer;',
    '  display: flex; align-items: center; justify-content: space-between; gap: 12px;',
    '}',
    '.agy-upd-summary-btn:active { opacity: 0.72; }',
    '.agy-upd-summary-main { min-width: 0; flex: 1; display: flex; flex-direction: column; gap: 3px; }',
    '.agy-upd-summary-title { font-size: var(--text-sm, 13px); font-weight: 600; line-height: 1.35; color: var(--foreground, inherit); }',
    '.agy-upd-summary-sub { font-size: var(--text-xs, 12px); color: var(--muted-foreground, #8e9299); line-height: 1.4; }',
    '.agy-upd-summary-chev { width: 16px; height: 16px; flex-shrink: 0; color: var(--muted-foreground, #8e9299); }',
    '.agy-upd-seg-row { display: flex; flex-direction: column; gap: 6px; }',
    '.agy-upd-seg {',
    '  display: grid; grid-template-columns: 1fr 1fr; gap: 2px; padding: 3px;',
    '  border-radius: 999px; background: var(--secondary, rgba(128, 128, 128, 0.14));',
    '  border: 1px solid var(--border, rgba(128, 128, 128, 0.22));',
    '}',
    '.agy-upd-seg-btn {',
    '  appearance: none; border: none; border-radius: 999px; padding: 6px 10px;',
    '  font-family: inherit; font-size: 12px; font-weight: 600; line-height: 1.2;',
    '  background: transparent; color: var(--muted-foreground, #8e9299); cursor: pointer;',
    '}',
    '.agy-upd-seg-btn.agy-upd-seg-active {',
    '  background: var(--card, rgba(255, 255, 255, 0.9)); color: var(--foreground, inherit);',
    '  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.12);',
    '}'
  ].join('\n');
  (document.head || document.documentElement).appendChild(style);
}

function updaterApiHeaders() {
  var h = { 'Content-Type': 'application/json' };
  var tok = getAppUpdatesBridgeToken();
  if (tok) h['X-Paragrav-Bridge-Token'] = tok;
  return h;
}

function callDesktopUpdaterApi(path, method, bodyObj) {
  if (typeof fetch !== 'function') {
    return Promise.resolve({ ok: false, lastError: 'Fetch API unavailable' });
  }
  var opts = {
    method: method || 'GET',
    headers: updaterApiHeaders(),
    credentials: 'same-origin'
  };
  if (bodyObj !== undefined) {
    opts.body = JSON.stringify(bodyObj);
  }
  return fetch('/__paragrav_updates/' + path, opts)
    .then(function (resp) {
      return resp.text().then(function (txt) {
        try {
          var parsed = JSON.parse(txt);
          if (parsed && typeof parsed === 'object') return parsed;
        } catch (_) {}
        return { ok: resp.ok, lastError: resp.ok ? '' : ('HTTP ' + resp.status) };
      });
    })
    .catch(function (err) {
      return { ok: false, lastError: (err && err.message) ? err.message : 'Updater request failed' };
    });
}

function callAndroidUpdaterBridge(action, arg) {
  var bridge = getAndroidUpdaterBridge();
  var tok = getAppUpdatesBridgeToken();
  if (!bridge || !tok) {
    return null;
  }
  try {
    var raw = '';
    if (action === 'status' && typeof bridge.getAppUpdateState === 'function') {
      raw = bridge.getAppUpdateState(tok);
    } else if (action === 'check' && typeof bridge.checkForAppUpdates === 'function') {
      raw = bridge.checkForAppUpdates(tok, Boolean(arg));
    } else if (action === 'download' && typeof bridge.downloadAppUpdate === 'function') {
      raw = bridge.downloadAppUpdate(tok);
    } else if (action === 'cancel' && typeof bridge.cancelAppUpdateDownload === 'function') {
      raw = bridge.cancelAppUpdateDownload(tok);
    } else if (action === 'install' && typeof bridge.installAppUpdate === 'function') {
      raw = bridge.installAppUpdate(tok);
    } else if (action === 'prefs' && typeof bridge.setAppUpdatePrefs === 'function') {
      raw = bridge.setAppUpdatePrefs(tok, JSON.stringify(arg || {}));
    }
    if (raw) {
      var parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object') {
        return parsed;
      }
    }
  } catch (_) {}
  return null;
}

function formatCheckTime(iso) {
  if (!iso || typeof iso !== 'string') return '';
  try {
    var d = new Date(iso);
    if (isNaN(d.getTime())) return '';
    return d.toLocaleString();
  } catch (_) {
    return '';
  }
}

function formatRelativeCheckTime(iso) {
  if (!iso || typeof iso !== 'string') return '';
  try {
    var d = new Date(iso);
    var ms = d.getTime();
    if (isNaN(ms)) return formatCheckTime(iso);
    var diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
    if (diffSec < 45) return 'Just now';
    if (diffSec < 60 * 60) {
      var mins = Math.max(1, Math.floor(diffSec / 60));
      return mins === 1 ? '1 minute ago' : (mins + ' minutes ago');
    }
    if (diffSec < 36 * 60 * 60) {
      var hours = Math.max(1, Math.floor(diffSec / 3600));
      return hours === 1 ? '1 hour ago' : (hours + ' hours ago');
    }
    return formatCheckTime(iso);
  } catch (_) {
    return formatCheckTime(iso);
  }
}

function resolveSummaryStatusLabel(st) {
  var phase = (st && st.state) ? String(st.state).toLowerCase() : 'idle';
  if (st && st.lastError && phase === 'error') return 'Update error';
  if (phase === 'downloading') {
    var pct = Math.max(0, Math.min(100, Number((st && st.progressPercent) || 0)));
    return 'Downloading ' + pct + '%';
  }
  if (phase === 'verifying') return 'Verifying\u2026';
  if (phase === 'ready') return 'Ready to install';
  if ((st && st.checking) || phase === 'checking') return 'Checking\u2026';
  if (st && st.updateAvailable && st.latestRelease) return 'Update available';
  if (phase === 'error') return 'Update error';
  return 'Up to date';
}

function renderAndroidSummaryUpdatesCard(card, st) {
  if (st && st.core && typeof st.core === 'object') {
    lastKnownCoreState = st.core;
  }
  var coreObj = (st && st.core && typeof st.core === 'object') ? st.core : lastKnownCoreState;
  var curVer = (st && st.currentVersion) ? st.currentVersion : getCurrentAppVersion();
  var phase = (st && st.state) ? String(st.state).toLowerCase() : 'idle';
  var pct = Math.max(0, Math.min(100, Number((st && st.progressPercent) || 0)));

  var summaryBtn = document.createElement('button');
  summaryBtn.type = 'button';
  summaryBtn.className = 'agy-upd-summary-btn';
  summaryBtn.setAttribute('data-testid', 'android-updates-summary');
  summaryBtn.addEventListener('click', function () {
    if (typeof tryOpenNativeAppUpdatesSheet === 'function') {
      tryOpenNativeAppUpdatesSheet();
    }
  });

  var mainWrap = document.createElement('div');
  mainWrap.className = 'agy-upd-summary-main';

  var titleEl = document.createElement('div');
  titleEl.className = 'agy-upd-summary-title';
  titleEl.textContent = 'v' + curVer + ' \u00b7 ' + resolveSummaryStatusLabel(st);

  var subParts = [];
  if (coreObj && coreObj.installedCoreVersion) {
    subParts.push('Core v' + coreObj.installedCoreVersion);
  }
  var relTime = st ? formatRelativeCheckTime(st.lastCheckAt) : '';
  if (relTime) {
    subParts.push(relTime);
  } else if (subParts.length === 0) {
    subParts.push('Not checked yet');
  }
  var subEl = document.createElement('div');
  subEl.className = 'agy-upd-summary-sub';
  subEl.textContent = subParts.join(' \u00b7 ');

  mainWrap.appendChild(titleEl);
  mainWrap.appendChild(subEl);

  var chevSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  chevSvg.setAttribute('viewBox', '0 0 16 16');
  chevSvg.setAttribute('fill', 'none');
  chevSvg.setAttribute('aria-hidden', 'true');
  chevSvg.setAttribute('class', 'agy-upd-summary-chev');
  var chevPath = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  chevPath.setAttribute('d', 'M6 4l4 4-4 4');
  chevPath.setAttribute('stroke', 'currentColor');
  chevPath.setAttribute('stroke-width', '1.8');
  chevPath.setAttribute('stroke-linecap', 'round');
  chevPath.setAttribute('stroke-linejoin', 'round');
  chevSvg.appendChild(chevPath);

  summaryBtn.appendChild(mainWrap);
  summaryBtn.appendChild(chevSvg);
  card.appendChild(summaryBtn);

  if (phase === 'downloading' || phase === 'verifying') {
    var progWrap = document.createElement('div');
    progWrap.className = 'agy-upd-progress-wrap';
    var track = document.createElement('div');
    track.className = 'agy-upd-progress-track';
    var fill = document.createElement('div');
    fill.className = 'agy-upd-progress-fill' + (phase === 'verifying' ? ' agy-upd-progress-indeterminate' : '');
    fill.style.width = (phase === 'verifying' ? 45 : pct) + '%';
    track.appendChild(fill);
    progWrap.appendChild(track);
    card.appendChild(progWrap);
  }

  var toggles = document.createElement('div');
  toggles.className = 'agy-upd-toggles';
  toggles.appendChild(makeUpdaterToggleRow(
    'Automatic update checks',
    'Check GitHub Releases once when Paragrav opens',
    st ? st.autoCheck !== false : true,
    'android-updater-autocheck-toggle',
    function (val) {
      var next = callAndroidUpdaterBridge('prefs', { autoCheck: val });
      if (next) {
        if (!next.core && lastKnownCoreState) next.core = lastKnownCoreState;
        applyLiveUpdateState(next, { allowAutoPopup: false });
      }
    }
  ));

  var segRow = document.createElement('div');
  segRow.className = 'agy-upd-seg-row';
  var segLabel = document.createElement('div');
  segLabel.className = 'agy-upd-toggle-label';
  segLabel.textContent = 'Release channel';
  segLabel.style.fontSize = '12px';

  var seg = document.createElement('div');
  seg.className = 'agy-upd-seg';
  seg.setAttribute('role', 'group');
  seg.setAttribute('aria-label', 'Release channel');

  var includePre = st ? Boolean(st.includePrereleases) : false;

  var stableBtn = document.createElement('button');
  stableBtn.type = 'button';
  stableBtn.className = 'agy-upd-seg-btn' + (!includePre ? ' agy-upd-seg-active' : '');
  stableBtn.textContent = 'Stable';
  stableBtn.setAttribute('aria-pressed', !includePre ? 'true' : 'false');
  stableBtn.addEventListener('click', function () {
    var next = callAndroidUpdaterBridge('prefs', { includePrereleases: false });
    if (next) {
      if (!next.core && lastKnownCoreState) next.core = lastKnownCoreState;
      applyLiveUpdateState(next, { allowAutoPopup: false });
    }
  });

  var preBtn = document.createElement('button');
  preBtn.type = 'button';
  preBtn.className = 'agy-upd-seg-btn' + (includePre ? ' agy-upd-seg-active' : '');
  preBtn.textContent = 'Pre-release';
  preBtn.setAttribute('aria-pressed', includePre ? 'true' : 'false');
  preBtn.setAttribute('data-testid', 'android-updater-prerelease-toggle');
  preBtn.addEventListener('click', function () {
    var next = callAndroidUpdaterBridge('prefs', { includePrereleases: true });
    if (next) {
      if (!next.core && lastKnownCoreState) next.core = lastKnownCoreState;
      applyLiveUpdateState(next, { allowAutoPopup: false });
    }
  });

  seg.appendChild(stableBtn);
  seg.appendChild(preBtn);
  segRow.appendChild(segLabel);
  segRow.appendChild(seg);
  toggles.appendChild(segRow);

  card.appendChild(toggles);
}

function makeUpdaterToggleRow(label, sub, checked, testId, onChange) {
  var row = document.createElement('label');
  row.className = 'agy-upd-toggle-row';
  var txt = document.createElement('div');
  txt.className = 'agy-upd-toggle-text';
  var l = document.createElement('div');
  l.className = 'agy-upd-toggle-label';
  l.textContent = label;
  var s = document.createElement('div');
  s.className = 'agy-upd-toggle-sub';
  s.textContent = sub;
  txt.appendChild(l);
  txt.appendChild(s);
  var cb = document.createElement('input');
  cb.type = 'checkbox';
  cb.className = 'agy-upd-checkbox';
  cb.checked = Boolean(checked);
  cb.setAttribute('data-testid', testId);
  cb.addEventListener('change', function () {
    onChange(Boolean(cb.checked));
  });
  row.appendChild(txt);
  row.appendChild(cb);
  return row;
}

function renderAndroidUpdatesCard(card, stateOverride) {
  card.innerHTML = '';
  var st = stateOverride || getEffectiveUpdateState();
  var hasNativeUpdater = isAndroidNativeUpdaterAvailable();

  if (!hasNativeUpdater) {
    renderGitHubReleasesFallbackCard(card);
    return;
  }

  if (typeof isNativeAppUpdatesSheetSupported === 'function' && isNativeAppUpdatesSheetSupported()) {
    renderAndroidSummaryUpdatesCard(card, st);
    return;
  }

  var curVer = (st && st.currentVersion) ? st.currentVersion : getCurrentAppVersion();
  var latest = (st && st.latestRelease) ? st.latestRelease : null;
  var hasUpdate = Boolean(st && st.updateAvailable && latest);
  var phase = (st && st.state) ? String(st.state) : 'idle';

  var head = document.createElement('div');
  head.className = 'agy-upd-head';

  var titleWrap = document.createElement('div');
  titleWrap.className = 'agy-upd-title-wrap';

  var title = document.createElement('div');
  title.className = 'agy-upd-title';
  title.textContent = 'In-App Updates (GitHub Releases)';

  var desc = document.createElement('div');
  desc.className = 'agy-upd-desc';
  desc.textContent = 'Check, download, verify SHA-256, and install signed Android ARM64 updates directly from Comzvy/Paragrav.';

  titleWrap.appendChild(title);
  titleWrap.appendChild(desc);

  var pill = document.createElement('span');
  pill.className = 'agy-upd-pill' + (hasUpdate ? ' agy-upd-pill-new' : '');
  pill.textContent = hasUpdate
    ? ('v' + curVer + ' -> v' + latest.version)
    : ('v' + curVer + ' · Android ARM64');

  head.appendChild(titleWrap);
  head.appendChild(pill);

  var statusBox = document.createElement('div');
  statusBox.className = 'agy-upd-status';
  statusBox.setAttribute('data-testid', 'android-updater-status');
  if (st && st.lastError) {
    statusBox.className += ' agy-upd-status-err';
    statusBox.textContent = st.lastError;
  } else if (st && st.needsInstallPermission) {
    statusBox.className += ' agy-upd-status-warn';
    statusBox.textContent = st.message || 'Enable "Install unknown apps" for Paragrav, then tap Install Update again.';
  } else if (st && st.message) {
    if (phase === 'up-to-date' || phase === 'ready' || st.checksumVerified) {
      statusBox.className += ' agy-upd-status-ok';
    }
    var checkedLabel = formatCheckTime(st.lastCheckAt);
    statusBox.textContent = (checkedLabel && phase !== 'downloading' && phase !== 'verifying')
      ? (st.message + ' · Checked ' + checkedLabel)
      : st.message;
  } else {
    var lastChk = st ? formatCheckTime(st.lastCheckAt) : '';
    statusBox.textContent = lastChk
      ? ('Ready · Last checked ' + lastChk)
      : 'Tap Check for Updates to query official Paragrav GitHub Releases.';
  }

  var actions = document.createElement('div');
  actions.className = 'agy-upd-actions';

  var checkBtn = document.createElement('button');
  checkBtn.type = 'button';
  checkBtn.className = 'agy-upd-btn' + (!hasUpdate ? ' agy-upd-btn-primary' : '');
  checkBtn.setAttribute('data-testid', 'android-check-updates-btn');
  checkBtn.disabled = Boolean(st && (st.checking || phase === 'downloading' || phase === 'verifying'));
  checkBtn.textContent = (st && st.checking) ? 'Checking...' : 'Check for Updates';
  checkBtn.addEventListener('click', function () {
    var next = callAndroidUpdaterBridge('check', true);
    if (next) applyLiveUpdateState(next, { allowAutoPopup: false });
  });
  actions.appendChild(checkBtn);

  if (hasUpdate && phase !== 'ready') {
    if (phase === 'downloading') {
      var cancelBtn = document.createElement('button');
      cancelBtn.type = 'button';
      cancelBtn.className = 'agy-upd-btn agy-upd-btn-danger';
      cancelBtn.setAttribute('data-testid', 'android-cancel-update-btn');
      cancelBtn.textContent = 'Cancel (' + Math.max(0, Math.min(100, Number(st.progressPercent || 0))) + '%)';
      cancelBtn.addEventListener('click', function () {
        var next = callAndroidUpdaterBridge('cancel');
        if (next) applyLiveUpdateState(next, { allowAutoPopup: false });
      });
      actions.appendChild(cancelBtn);
    } else if (latest.assetUrl) {
      var dlBtn = document.createElement('button');
      dlBtn.type = 'button';
      dlBtn.className = 'agy-upd-btn agy-upd-btn-primary';
      dlBtn.setAttribute('data-testid', 'android-download-update-btn');
      dlBtn.disabled = phase === 'verifying';
      dlBtn.textContent = phase === 'verifying' ? 'Verifying...' : ('Download v' + latest.version);
      dlBtn.addEventListener('click', function () {
        var next = callAndroidUpdaterBridge('download');
        if (next) applyLiveUpdateState(next, { allowAutoPopup: false });
      });
      actions.appendChild(dlBtn);
    }
  }

  if (phase === 'ready' && st && st.downloadedPath) {
    var installBtn = document.createElement('button');
    installBtn.type = 'button';
    installBtn.className = 'agy-upd-btn agy-upd-btn-primary';
    installBtn.setAttribute('data-testid', 'android-install-update-btn');
    installBtn.textContent = 'Install Update';
    installBtn.addEventListener('click', function () {
      var next = callAndroidUpdaterBridge('install');
      if (next) applyLiveUpdateState(next, { allowAutoPopup: false });
    });
    actions.appendChild(installBtn);
  }

  if (hasUpdate) {
    var notesBtn = document.createElement('button');
    notesBtn.type = 'button';
    notesBtn.className = 'agy-upd-btn';
    notesBtn.setAttribute('data-testid', 'android-view-update-btn');
    notesBtn.textContent = "What's New";
    notesBtn.addEventListener('click', function () {
      openAppUpdateModal(getEffectiveUpdateState());
    });
    actions.appendChild(notesBtn);
  }

  var coreBtn = document.createElement('button');
  coreBtn.type = 'button';
  coreBtn.className = 'agy-upd-btn';
  coreBtn.setAttribute('data-testid', 'android-core-bundle-btn');
  coreBtn.textContent = 'Core & Web Bundle';
  coreBtn.addEventListener('click', function () {
    if (typeof tryOpenNativeAppUpdatesSheet === 'function' && tryOpenNativeAppUpdatesSheet()) {
      return;
    }
    openAppUpdateModal(getEffectiveUpdateState());
  });
  actions.appendChild(coreBtn);

  var relBtn = document.createElement('button');
  relBtn.type = 'button';
  relBtn.className = 'agy-upd-btn';
  relBtn.setAttribute('data-testid', 'app-updates-releases-btn');
  relBtn.textContent = 'GitHub Releases';
  relBtn.addEventListener('click', function () {
    openExternalSafely((latest && latest.releaseUrl) || APP_UPDATES_RELEASES_URL);
  });
  actions.appendChild(relBtn);

  var toggles = document.createElement('div');
  toggles.className = 'agy-upd-toggles';
  toggles.appendChild(makeUpdaterToggleRow(
    'Automatic update checks',
    'Check GitHub Releases once when Paragrav opens',
    st ? st.autoCheck !== false : true,
    'android-updater-autocheck-toggle',
    function (val) {
      var next = callAndroidUpdaterBridge('prefs', { autoCheck: val });
      if (next) applyLiveUpdateState(next, { allowAutoPopup: false });
    }
  ));
  toggles.appendChild(makeUpdaterToggleRow(
    'Include pre-releases',
    'Also offer beta / release-candidate builds when available',
    st ? Boolean(st.includePrereleases) : false,
    'android-updater-prerelease-toggle',
    function (val) {
      var next = callAndroidUpdaterBridge('prefs', { includePrereleases: val });
      if (next) applyLiveUpdateState(next, { allowAutoPopup: false });
    }
  ));

  card.appendChild(head);
  card.appendChild(statusBox);

  if (phase === 'downloading' || phase === 'verifying') {
    var progWrap = document.createElement('div');
    progWrap.className = 'agy-upd-progress-wrap';
    var track = document.createElement('div');
    track.className = 'agy-upd-progress-track';
    var fill = document.createElement('div');
    fill.className = 'agy-upd-progress-fill' + (phase === 'verifying' ? ' agy-upd-progress-indeterminate' : '');
    var pct = Math.max(0, Math.min(100, Number(st.progressPercent || 0)));
    fill.style.width = (phase === 'verifying' ? 45 : pct) + '%';
    track.appendChild(fill);
    progWrap.appendChild(track);
    card.appendChild(progWrap);
  }

  card.appendChild(actions);
  card.appendChild(toggles);
}

function renderGitHubReleasesFallbackCard(card) {
  card.innerHTML = '';

  var head = document.createElement('div');
  head.className = 'agy-upd-head';

  var titleWrap = document.createElement('div');
  titleWrap.className = 'agy-upd-title-wrap';

  var title = document.createElement('div');
  title.className = 'agy-upd-title';
  title.textContent = 'In-App Updates (GitHub Releases)';

  var desc = document.createElement('div');
  desc.className = 'agy-upd-desc';
  desc.textContent = isRemoteControlWebHost()
    ? 'Manage in-app updates directly on the host device or browse official Paragrav GitHub Releases.'
    : 'Download signed official Paragrav releases directly from Comzvy/Paragrav GitHub Releases.';

  titleWrap.appendChild(title);
  titleWrap.appendChild(desc);

  var pill = document.createElement('span');
  pill.className = 'agy-upd-pill';
  pill.textContent = 'v' + getCurrentAppVersion() + ' · GitHub Releases';

  head.appendChild(titleWrap);
  head.appendChild(pill);

  var actions = document.createElement('div');
  actions.className = 'agy-upd-actions';

  var relBtn = document.createElement('button');
  relBtn.type = 'button';
  relBtn.className = 'agy-upd-btn agy-upd-btn-primary';
  relBtn.setAttribute('data-testid', 'app-updates-releases-btn');
  relBtn.textContent = 'GitHub Releases';
  relBtn.addEventListener('click', function () {
    openExternalSafely(APP_UPDATES_RELEASES_URL);
  });

  actions.appendChild(relBtn);

  card.appendChild(head);
  card.appendChild(actions);
}

function renderDesktopUpdatesCard(card, st) {
  card.innerHTML = '';
  var curVer = (st && st.currentVersion) ? st.currentVersion : getCurrentAppVersion();
  var latest = (st && st.latestRelease) ? st.latestRelease : null;
  var hasUpdate = Boolean(st && st.updateAvailable && latest);

  var head = document.createElement('div');
  head.className = 'agy-upd-head';

  var titleWrap = document.createElement('div');
  titleWrap.className = 'agy-upd-title-wrap';

  var title = document.createElement('div');
  title.className = 'agy-upd-title';
  title.textContent = 'Auto-Updates (GitHub Releases)';

  var desc = document.createElement('div');
  desc.className = 'agy-upd-desc';
  desc.textContent = 'Direct in-app updates from Comzvy/Paragrav GitHub Releases with SHA-256 checksum verification against SHA256SUMS.txt.';

  titleWrap.appendChild(title);
  titleWrap.appendChild(desc);

  var pill = document.createElement('span');
  pill.className = 'agy-upd-pill' + (hasUpdate ? ' agy-upd-pill-new' : '');
  pill.textContent = hasUpdate
    ? ('v' + curVer + ' -> v' + latest.version)
    : ('v' + curVer + ' · Windows x64');

  head.appendChild(titleWrap);
  head.appendChild(pill);

  var statusBox = document.createElement('div');
  statusBox.className = 'agy-upd-status';
  statusBox.setAttribute('data-testid', 'desktop-updater-status');
  if (st && st.lastError) {
    statusBox.className += ' agy-upd-status-err';
    statusBox.textContent = st.lastError;
  } else if (st && st.restartRequired) {
    statusBox.className += ' agy-upd-status-ok';
    statusBox.textContent = st.message || 'Update installed — restart Paragrav Desktop to launch the new version.';
  } else if (st && st.message) {
    if (st.state === 'up-to-date' || st.checksumVerified) {
      statusBox.className += ' agy-upd-status-ok';
    }
    var checkedLabel = formatCheckTime(st.lastCheckAt);
    statusBox.textContent = checkedLabel ? (st.message + ' · Checked ' + checkedLabel) : st.message;
  } else {
    var lastChk = st ? formatCheckTime(st.lastCheckAt) : '';
    statusBox.textContent = lastChk
      ? ('Ready · Last checked ' + lastChk)
      : 'Click Check for Updates to query official Paragrav GitHub Releases.';
  }

  var actions = document.createElement('div');
  actions.className = 'agy-upd-actions';

  var checkBtn = document.createElement('button');
  checkBtn.type = 'button';
  checkBtn.className = 'agy-upd-btn' + (!hasUpdate ? ' agy-upd-btn-primary' : '');
  checkBtn.setAttribute('data-testid', 'desktop-check-updates-btn');
  checkBtn.disabled = desktopUpdaterBusy || Boolean(st && st.checking);
  checkBtn.textContent = (desktopUpdaterBusy || (st && st.checking)) ? 'Checking...' : 'Check for Updates';
  checkBtn.addEventListener('click', function () {
    runDesktopUpdaterAction(card, 'check', 'POST');
  });
  actions.appendChild(checkBtn);

  if (hasUpdate && (!st.downloadedPath || st.state === 'available')) {
    var dlBtn = document.createElement('button');
    dlBtn.type = 'button';
    dlBtn.className = 'agy-upd-btn agy-upd-btn-primary';
    dlBtn.setAttribute('data-testid', 'desktop-download-update-btn');
    dlBtn.disabled = desktopUpdaterBusy || st.state === 'downloading';
    dlBtn.textContent = st.state === 'downloading'
      ? ('Downloading ' + (st.progressPercent || 0) + '%...')
      : ('Download v' + latest.version);
    dlBtn.addEventListener('click', function () {
      runDesktopUpdaterAction(card, 'download', 'POST');
    });
    actions.appendChild(dlBtn);
  }

  if (st && st.restartRequired) {
    var restartBtn = document.createElement('button');
    restartBtn.type = 'button';
    restartBtn.className = 'agy-upd-btn agy-upd-btn-primary';
    restartBtn.setAttribute('data-testid', 'desktop-restart-update-btn');
    restartBtn.disabled = desktopUpdaterBusy;
    restartBtn.textContent = desktopUpdaterBusy ? 'Restarting...' : 'Restart Now';
    restartBtn.addEventListener('click', function () {
      runDesktopUpdaterAction(card, 'restart', 'POST', {});
    });
    actions.appendChild(restartBtn);
  }

  if (st && st.downloadedPath && !st.restartRequired) {
    var applyBtn = document.createElement('button');
    applyBtn.type = 'button';
    applyBtn.className = 'agy-upd-btn agy-upd-btn-primary';
    applyBtn.setAttribute('data-testid', 'desktop-apply-update-btn');
    applyBtn.disabled = desktopUpdaterBusy || st.state === 'applying';
    if (st.state === 'applying') {
      applyBtn.textContent = 'Applying...';
    } else if (st.manualInstallRequired) {
      applyBtn.textContent = 'Retry Install (Admin)';
    } else {
      applyBtn.textContent = 'Install Update';
    }
    applyBtn.addEventListener('click', function () {
      runDesktopUpdaterAction(card, 'apply', 'POST');
    });
    actions.appendChild(applyBtn);
  }

  if (st && (st.downloadedPath || st.stagedDir)) {
    var folderBtn = document.createElement('button');
    folderBtn.type = 'button';
    folderBtn.className = 'agy-upd-btn';
    folderBtn.textContent = 'Open Update Folder';
    folderBtn.addEventListener('click', function () {
      callDesktopUpdaterApi('open-folder', 'POST', {});
    });
    actions.appendChild(folderBtn);
  }

  var relBtn = document.createElement('button');
  relBtn.type = 'button';
  relBtn.className = 'agy-upd-btn';
  relBtn.textContent = 'GitHub Releases';
  relBtn.addEventListener('click', function () {
    callDesktopUpdaterApi('open-release', 'POST', { kind: 'release' });
  });
  actions.appendChild(relBtn);

  var toggles = document.createElement('div');
  toggles.className = 'agy-upd-toggles';
  toggles.appendChild(makeUpdaterToggleRow(
    'Automatic update checks',
    'Check GitHub Releases periodically in the background',
    st ? st.autoCheck !== false : true,
    'desktop-updater-autocheck-toggle',
    function (val) {
      runDesktopUpdaterAction(card, 'prefs', 'POST', { autoCheck: val });
    }
  ));
  toggles.appendChild(makeUpdaterToggleRow(
    'Include pre-releases',
    'Also offer beta / release-candidate builds when available',
    st ? Boolean(st.includePrereleases) : false,
    'desktop-updater-prerelease-toggle',
    function (val) {
      runDesktopUpdaterAction(card, 'prefs', 'POST', { includePrereleases: val });
    }
  ));

  card.appendChild(head);
  card.appendChild(statusBox);
  card.appendChild(actions);
  card.appendChild(toggles);
}

function runDesktopUpdaterAction(card, action, method, bodyObj) {
  if (desktopUpdaterBusy) return Promise.resolve(desktopUpdaterState);
  desktopUpdaterBusy = true;
  if (card && card.isConnected) {
    renderDesktopUpdatesCard(card, desktopUpdaterState);
  }
  return callDesktopUpdaterApi(action, method, bodyObj).then(function (res) {
    desktopUpdaterBusy = false;
    if (res && typeof res === 'object') {
      desktopUpdaterState = res;
    }
    if (card && card.isConnected) {
      renderDesktopUpdatesCard(card, desktopUpdaterState);
    }
    return desktopUpdaterState;
  });
}

function findGeneralSettingsAnchorSection() {
  if (typeof document === 'undefined') return null;
  var anchorIds = ['screen-keep-awake', 'touch-haptics', 'general-interface-layout'];
  for (var i = 0; i < anchorIds.length; i++) {
    var inner = document.getElementById(anchorIds[i]);
    if (!inner) continue;
    var cur = inner;
    while (cur && cur !== document.body) {
      var parent = cur.parentElement;
      if (parent && typeof parent.className === 'string' && parent.className.indexOf('space-y-6') !== -1) {
        return { host: parent, afterNode: cur };
      }
      cur = parent;
    }
  }
  return null;
}

function injectAppUpdatesSection() {
  if (typeof document === 'undefined' || !document.body) return false;
  syncUpdateNavDots(getEffectiveUpdateState());

  var existing = document.getElementById(APP_UPDATES_SECTION_ID);
  if (existing && existing.isConnected) return true;

  var anchor = findGeneralSettingsAnchorSection();
  if (!anchor || !anchor.host || !anchor.afterNode) return false;

  ensureAppUpdatesCardStyles();

  var section = document.createElement('div');
  section.id = APP_UPDATES_SECTION_ID;
  section.className = 'space-y-2';
  section.setAttribute('data-agy', 'app-updates-section');
  section.setAttribute('data-testid', 'app-updates-section');

  var headerWrap = document.createElement('div');
  headerWrap.className = 'flex flex-col gap-1';
  var headerRow = document.createElement('div');
  headerRow.className = 'flex items-center justify-between';
  var h3 = document.createElement('h3');
  h3.className = 'm-0 font-medium';
  h3.textContent = 'Updates';
  headerRow.appendChild(h3);
  headerWrap.appendChild(headerRow);

  var card = document.createElement('div');
  card.className = 'agy-upd-card';
  card.setAttribute('data-agy', 'app-updates-card');

  section.appendChild(headerWrap);
  section.appendChild(card);

  anchor.host.insertBefore(section, anchor.afterNode.nextSibling);

  if (isWindowsDesktopHost()) {
    renderDesktopUpdatesCard(card, desktopUpdaterState);
    callDesktopUpdaterApi('status', 'GET').then(function (st) {
      if (st && typeof st === 'object') {
        desktopUpdaterState = st;
        if (card.isConnected) {
          renderDesktopUpdatesCard(card, desktopUpdaterState);
        }
      }
    });
  } else {
    var curSt = getEffectiveUpdateState() || callAndroidUpdaterBridge('status');
    if (curSt) {
      applyLiveUpdateState(curSt, { allowAutoPopup: false });
    }
    renderAndroidUpdatesCard(card, curSt);
  }
  return true;
}

function refreshAppUpdatesCard() {
  var existing = document.getElementById(APP_UPDATES_SECTION_ID);
  if (!existing) return injectAppUpdatesSection();
  var card = existing.querySelector('[data-agy="app-updates-card"]');
  if (!card) return false;
  if (isWindowsDesktopHost()) {
    return callDesktopUpdaterApi('status', 'GET').then(function (st) {
      if (st && typeof st === 'object') {
        desktopUpdaterState = st;
        if (card.isConnected) renderDesktopUpdatesCard(card, desktopUpdaterState);
      }
      return st;
    });
  }
  var st = callAndroidUpdaterBridge('status') || getEffectiveUpdateState();
  if (st) applyLiveUpdateState(st, { allowAutoPopup: false });
  renderAndroidUpdatesCard(card, st);
  return true;
}

function initAndroidInAppUpdater() {
  if (androidUpdaterInitialized) return;
  androidUpdaterInitialized = true;
  if (!isAndroidNativeUpdaterAvailable()) return;
  // Hydrate any update state already discovered by native startup check before this script loaded.
  var initial = callAndroidUpdaterBridge('status');
  if (initial) {
    applyLiveUpdateState(initial, { allowAutoPopup: true });
  }
}

function installAppUpdatesInjector() {
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('agy:native-sheet-closed', function (ev) {
      if (ev && ev.detail && ev.detail.sheetId === 'app_updates') {
        refreshAppUpdatesCard();
      }
    });
  }

  function start() {
    if (!document.body) return;
    initAndroidInAppUpdater();
    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('app_updates', injectAppUpdatesSection, {
        debounceMs: 100,
        maxWaitMs: 500,
        contexts: ['settings'],
        runOnStart: true
      });
      return;
    }

    var timer = 0;
    var observer = new MutationObserver(function () {
      if (timer) return;
      timer = setTimeout(function () {
        timer = 0;
        injectAppUpdatesSection();
      }, 120);
    });
    injectAppUpdatesSection();
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

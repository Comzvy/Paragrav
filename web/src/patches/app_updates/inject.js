/**
 * patches/app_updates/inject.js - Injects Settings -> General -> Updates card
 * for both Android (Obtainium one-click import + obtainium.json copy) and
 * Windows 11 Desktop (built-in Obtainium-style GitHub Releases auto-updater
 * backed by /__paragrav_updates/*).
 */
'use strict';

var desktopUpdaterState = null;
var desktopUpdaterBusy = false;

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

function flashButtonLabel(btn, tempText, restoreText) {
  if (!btn) return;
  btn.textContent = tempText;
  setTimeout(function () {
    try {
      if (btn.isConnected) btn.textContent = restoreText;
    } catch (_) {}
  }, 1800);
}

function renderAndroidUpdatesCard(card) {
  card.innerHTML = '';

  var head = document.createElement('div');
  head.className = 'agy-upd-head';

  var titleWrap = document.createElement('div');
  titleWrap.className = 'agy-upd-title-wrap';

  var title = document.createElement('div');
  title.className = 'agy-upd-title';
  title.textContent = 'Auto-Updates via Obtainium';

  var desc = document.createElement('div');
  desc.className = 'agy-upd-desc';
  desc.textContent = 'Receive automatic signed Android APK updates directly from official Paragrav GitHub Releases using Obtainium.';

  titleWrap.appendChild(title);
  titleWrap.appendChild(desc);

  var pill = document.createElement('span');
  pill.className = 'agy-upd-pill';
  pill.textContent = 'v' + getCurrentAppVersion() + ' · Android ARM64';

  head.appendChild(titleWrap);
  head.appendChild(pill);

  var actions = document.createElement('div');
  actions.className = 'agy-upd-actions';

  var addBtn = document.createElement('button');
  addBtn.type = 'button';
  addBtn.className = 'agy-upd-btn agy-upd-btn-primary';
  addBtn.setAttribute('data-testid', 'obtainium-add-btn');
  addBtn.textContent = 'Add to Obtainium';
  addBtn.addEventListener('click', function () {
    openExternalSafely(getObtainiumRedirectUrl());
  });

  var copyBtn = document.createElement('button');
  copyBtn.type = 'button';
  copyBtn.className = 'agy-upd-btn';
  copyBtn.setAttribute('data-testid', 'obtainium-copy-config-btn');
  copyBtn.textContent = 'Copy obtainium.json';
  copyBtn.addEventListener('click', function () {
    copyTextSafely(getObtainiumExportJson()).then(function (ok) {
      flashButtonLabel(copyBtn, ok ? 'Copied!' : 'Copy failed', 'Copy obtainium.json');
    });
  });

  var relBtn = document.createElement('button');
  relBtn.type = 'button';
  relBtn.className = 'agy-upd-btn';
  relBtn.setAttribute('data-testid', 'obtainium-releases-btn');
  relBtn.textContent = 'GitHub Releases';
  relBtn.addEventListener('click', function () {
    openExternalSafely(APP_UPDATES_RELEASES_URL);
  });

  actions.appendChild(addBtn);
  actions.appendChild(copyBtn);
  actions.appendChild(relBtn);

  var foot = document.createElement('div');
  foot.className = 'agy-upd-foot';
  foot.textContent = 'Tracks Comzvy/Paragrav (paragrav-v*-arm64.apk). If Obtainium is not installed yet, tapping Add to Obtainium opens the download page.';

  card.appendChild(head);
  card.appendChild(actions);
  card.appendChild(foot);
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
  desc.textContent = 'Obtainium-style direct updates from Comzvy/Paragrav with SHA-256 checksum verification against SHA256SUMS.txt.';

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

  if (st && st.downloadedPath && !st.restartRequired) {
    var applyBtn = document.createElement('button');
    applyBtn.type = 'button';
    applyBtn.className = 'agy-upd-btn agy-upd-btn-primary';
    applyBtn.setAttribute('data-testid', 'desktop-apply-update-btn');
    applyBtn.disabled = desktopUpdaterBusy || st.state === 'applying';
    applyBtn.textContent = st.state === 'applying' ? 'Applying...' : 'Install Update';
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

  function makeToggle(label, sub, checked, testId, onChange) {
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

  toggles.appendChild(makeToggle(
    'Automatic update checks',
    'Check GitHub Releases periodically in the background',
    st ? st.autoCheck !== false : true,
    'desktop-updater-autocheck-toggle',
    function (val) {
      runDesktopUpdaterAction(card, 'prefs', 'POST', { autoCheck: val });
    }
  ));
  toggles.appendChild(makeToggle(
    'Include pre-releases',
    'Also offer beta / release-candidate builds when available',
    st ? Boolean(st.includePrereleases) : false,
    'desktop-updater-prerelease-toggle',
    function (val) {
      runDesktopUpdaterAction(card, 'prefs', 'POST', { includePrereleases: val });
    }
  ));

  var foot = document.createElement('div');
  foot.className = 'agy-upd-foot';
  var footText = document.createElement('span');
  footText.textContent = 'Using Paragrav on Android too?';
  var footLinks = document.createElement('span');
  footLinks.style.display = 'inline-flex';
  footLinks.style.gap = '10px';

  var obtLink = document.createElement('button');
  obtLink.type = 'button';
  obtLink.className = 'agy-upd-link-btn';
  obtLink.textContent = 'Open Obtainium Link';
  obtLink.addEventListener('click', function () {
    callDesktopUpdaterApi('open-release', 'POST', { kind: 'obtainium' });
  });

  var copyObt = document.createElement('button');
  copyObt.type = 'button';
  copyObt.className = 'agy-upd-link-btn';
  copyObt.textContent = 'Copy obtainium.json';
  copyObt.addEventListener('click', function () {
    var payload = (st && st.obtainiumJson) ? st.obtainiumJson : getObtainiumExportJson();
    copyTextSafely(payload).then(function (ok) {
      flashButtonLabel(copyObt, ok ? 'Copied!' : 'Copy failed', 'Copy obtainium.json');
    });
  });

  footLinks.appendChild(obtLink);
  footLinks.appendChild(copyObt);
  foot.appendChild(footText);
  foot.appendChild(footLinks);

  card.appendChild(head);
  card.appendChild(statusBox);
  card.appendChild(actions);
  card.appendChild(toggles);
  card.appendChild(foot);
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
  var existing = document.getElementById(APP_UPDATES_SECTION_ID);
  if (existing && existing.isConnected) return true;

  var anchor = findGeneralSettingsAnchorSection();
  if (!anchor || !anchor.host || !anchor.afterNode) return false;

  ensureAppUpdatesStyles();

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
    renderAndroidUpdatesCard(card);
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
  renderAndroidUpdatesCard(card);
  return true;
}

function installAppUpdatesInjector() {
  function start() {
    if (!document.body) return;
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

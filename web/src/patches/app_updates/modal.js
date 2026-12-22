/**
 * patches/app_updates/modal.js - Once-per-launch in-app Software Update dialog,
 * XSS-safe Markdown release notes renderer, and quiet persistent update pill.
 */
'use strict';

var appUpdateLiveState = null;
var appUpdateModalOpen = false;
var appUpdateAutoShownVersion = '';
var appUpdatePillDismissedVersion = '';
var appUpdateModalKeyHandler = null;
var appUpdateLastRenderedNotesKey = '';

function createUpdateIconSvg() {
  var ns = 'http://www.w3.org/2000/svg';
  var createEl = function (tag) {
    return document.createElementNS ? document.createElementNS(ns, tag) : document.createElement(tag);
  };
  var svg = createEl('svg');
  svg.setAttribute('width', '22');
  svg.setAttribute('height', '22');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');

  var p1 = createEl('path');
  p1.setAttribute('d', 'M12 19V5');
  var p2 = createEl('path');
  p2.setAttribute('d', 'M5 12l7-7 7 7');
  var p3 = createEl('path');
  p3.setAttribute('d', 'M5 21h14');
  svg.appendChild(p1);
  svg.appendChild(p2);
  svg.appendChild(p3);
  return svg;
}

function isSafeHttpsReleaseLink(rawUrl) {
  if (typeof rawUrl !== 'string') return false;
  var trimmed = rawUrl.trim();
  if (!/^https:\/\//i.test(trimmed)) return false;
  if (/[\u0000-\u001f\u007f\s]/.test(trimmed)) return false;
  return true;
}

/**
 * Safely renders inline Markdown (`code`, **bold**, *italic*, [text](https://...))
 * using strictly DOM text nodes (zero innerHTML).
 */
function appendInlineMarkdown(parent, rawText) {
  var text = String(rawText || '');
  var tokenRe = /(`[^`]+`|\*\*[^*]+\*\*|\[[^\]]+\]\([^)]+\)|\*[^*]+\*)/g;
  var lastIdx = 0;
  var match;
  while ((match = tokenRe.exec(text)) !== null) {
    if (match.index > lastIdx) {
      parent.appendChild(document.createTextNode(text.slice(lastIdx, match.index)));
    }
    var tok = match[0];
    if (tok.charAt(0) === '`' && tok.charAt(tok.length - 1) === '`') {
      var codeEl = document.createElement('code');
      codeEl.textContent = tok.slice(1, -1);
      parent.appendChild(codeEl);
    } else if (tok.slice(0, 2) === '**' && tok.slice(-2) === '**') {
      var strongEl = document.createElement('strong');
      strongEl.textContent = tok.slice(2, -2);
      parent.appendChild(strongEl);
    } else if (tok.charAt(0) === '[' && tok.charAt(tok.length - 1) === ')') {
      var splitIdx = tok.indexOf('](');
      if (splitIdx > 1) {
        var label = tok.slice(1, splitIdx);
        var href = tok.slice(splitIdx + 2, -1).trim();
        if (isSafeHttpsReleaseLink(href)) {
          var a = document.createElement('a');
          a.href = href;
          a.target = '_blank';
          a.rel = 'noopener noreferrer';
          a.textContent = label;
          (function (targetHref) {
            a.addEventListener('click', function (ev) {
              ev.preventDefault();
              openExternalSafely(targetHref);
            });
          })(href);
          parent.appendChild(a);
        } else {
          parent.appendChild(document.createTextNode(label));
        }
      } else {
        parent.appendChild(document.createTextNode(tok));
      }
    } else if (tok.charAt(0) === '*' && tok.charAt(tok.length - 1) === '*') {
      var emEl = document.createElement('em');
      emEl.textContent = tok.slice(1, -1);
      parent.appendChild(emEl);
    } else {
      parent.appendChild(document.createTextNode(tok));
    }
    lastIdx = match.index + tok.length;
  }
  if (lastIdx < text.length) {
    parent.appendChild(document.createTextNode(text.slice(lastIdx)));
  }
}

/**
 * Safely renders GitHub Release Markdown notes into `container` without innerHTML.
 */
function renderUpdateMarkdownNotes(container, mdText) {
  if (!container) return;
  while (container.firstChild) {
    container.removeChild(container.firstChild);
  }
  var raw = String(mdText || '').replace(/\r\n?/g, '\n').trim();
  if (!raw) return;

  var lines = raw.split('\n');
  var activeList = null;
  var activeListTag = '';

  function closeList() {
    activeList = null;
    activeListTag = '';
  }

  for (var i = 0; i < lines.length; i++) {
    var line = lines[i].trim();
    if (!line || /^(-{3,}|\*{3,}|_{3,})$/.test(line)) {
      closeList();
      continue;
    }
    var headingMatch = line.match(/^#{1,4}\s+(.+)$/);
    if (headingMatch) {
      closeList();
      var h4 = document.createElement('h4');
      appendInlineMarkdown(h4, headingMatch[1].trim());
      container.appendChild(h4);
      continue;
    }
    var ulMatch = line.match(/^[-*+]\s+(.+)$/);
    if (ulMatch) {
      if (activeListTag !== 'ul') {
        activeList = document.createElement('ul');
        activeListTag = 'ul';
        container.appendChild(activeList);
      }
      var uli = document.createElement('li');
      appendInlineMarkdown(uli, ulMatch[1].trim());
      activeList.appendChild(uli);
      continue;
    }
    var olMatch = line.match(/^\d+\.\s+(.+)$/);
    if (olMatch) {
      if (activeListTag !== 'ol') {
        activeList = document.createElement('ol');
        activeListTag = 'ol';
        container.appendChild(activeList);
      }
      var oli = document.createElement('li');
      appendInlineMarkdown(oli, olMatch[1].trim());
      activeList.appendChild(oli);
      continue;
    }
    closeList();
    var p = document.createElement('p');
    appendInlineMarkdown(p, line);
    container.appendChild(p);
  }
}

function getEffectiveUpdateState() {
  return appUpdateLiveState;
}

function invokeUpdateAction(actionName) {
  if (isWindowsDesktopHost()) {
    if (actionName === 'download') return callDesktopUpdaterApi('download', 'POST');
    if (actionName === 'install') return callDesktopUpdaterApi('apply', 'POST');
    if (actionName === 'open-release') return callDesktopUpdaterApi('open-release', 'POST', { kind: 'release' });
    return Promise.resolve(appUpdateLiveState);
  }
  var bridge = getAndroidUpdaterBridge();
  var tok = getAppUpdatesBridgeToken();
  if (!bridge || !tok) {
    if (actionName === 'open-release') {
      var rel = appUpdateLiveState && appUpdateLiveState.latestRelease;
      openExternalSafely((rel && rel.releaseUrl) || APP_UPDATES_RELEASES_URL);
    }
    return Promise.resolve(appUpdateLiveState);
  }
  try {
    var raw = '';
    if (actionName === 'download' && typeof bridge.downloadAppUpdate === 'function') {
      raw = bridge.downloadAppUpdate(tok);
    } else if (actionName === 'cancel' && typeof bridge.cancelAppUpdateDownload === 'function') {
      raw = bridge.cancelAppUpdateDownload(tok);
    } else if (actionName === 'install' && typeof bridge.installAppUpdate === 'function') {
      raw = bridge.installAppUpdate(tok);
    } else if (actionName === 'open-release') {
      var relInfo = appUpdateLiveState && appUpdateLiveState.latestRelease;
      openExternalSafely((relInfo && relInfo.releaseUrl) || APP_UPDATES_RELEASES_URL);
      return Promise.resolve(appUpdateLiveState);
    }
    if (raw) {
      var parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object') {
        applyLiveUpdateState(parsed, { allowAutoPopup: false });
        return Promise.resolve(parsed);
      }
    }
  } catch (_) {}
  return Promise.resolve(appUpdateLiveState);
}

function closeAppUpdateModal() {
  appUpdateModalOpen = false;
  appUpdateLastRenderedNotesKey = '';
  if (appUpdateModalKeyHandler && typeof document !== 'undefined') {
    try {
      document.removeEventListener('keydown', appUpdateModalKeyHandler);
    } catch (_) {}
    appUpdateModalKeyHandler = null;
  }
  if (typeof document !== 'undefined') {
    var existing = document.getElementById(APP_UPDATES_MODAL_BACKDROP_ID);
    if (existing && existing.parentNode) {
      existing.parentNode.removeChild(existing);
    }
  }
  syncFloatingUpdatePill(appUpdateLiveState);
}

function isNativeAppUpdatesSheetSupported() {
  try {
    if (typeof window === 'undefined' || isWindowsDesktopHost() || isRemoteControlWebHost()) {
      return false;
    }
    var a = window.Android;
    if (!a || typeof a.openNativeSheet !== 'function') return false;
    if (typeof a.isNativeSheetsSupported === 'function' && !a.isNativeSheetsSupported()) {
      return false;
    }
    return Boolean(getAppUpdatesBridgeToken());
  } catch (_) {
    return false;
  }
}

function tryOpenNativeAppUpdatesSheet() {
  if (!isNativeAppUpdatesSheetSupported()) return false;
  try {
    var a = window.Android;
    var tok = getAppUpdatesBridgeToken();
    return Boolean(a && tok && a.openNativeSheet(tok, 'app_updates'));
  } catch (_) {
    return false;
  }
}

function openAppUpdateModal(stateOverride) {
  if (typeof document === 'undefined' || !document.body) return false;
  var st = stateOverride || appUpdateLiveState;
  if (!st || !st.latestRelease) return false;
  if (tryOpenNativeAppUpdatesSheet()) {
    removeFloatingUpdatePill();
    return true;
  }
  ensureAppUpdatesStyles();
  appUpdateModalOpen = true;
  removeFloatingUpdatePill();
  renderAppUpdateModal(st);
  if (!appUpdateModalKeyHandler) {
    appUpdateModalKeyHandler = function (ev) {
      if (ev && ev.key === 'Escape') {
        closeAppUpdateModal();
      }
    };
    document.addEventListener('keydown', appUpdateModalKeyHandler);
  }
  return true;
}

function renderAppUpdateModal(st) {
  if (!appUpdateModalOpen || typeof document === 'undefined' || !document.body) return;
  var latest = st && st.latestRelease;
  if (!latest) {
    closeAppUpdateModal();
    return;
  }

  ensureAppUpdatesStyles();

  var backdrop = document.getElementById(APP_UPDATES_MODAL_BACKDROP_ID);
  var prevScrollTop = 0;
  if (backdrop) {
    var prevNotes = backdrop.querySelector('.agy-upd-notes-scroll');
    if (prevNotes) prevScrollTop = prevNotes.scrollTop || 0;
  } else {
    backdrop = document.createElement('div');
    backdrop.id = APP_UPDATES_MODAL_BACKDROP_ID;
    backdrop.className = 'agy-upd-modal-backdrop';
    backdrop.setAttribute('role', 'dialog');
    backdrop.setAttribute('aria-modal', 'true');
    backdrop.setAttribute('data-testid', 'app-update-modal-backdrop');
    backdrop.addEventListener('click', function (ev) {
      if (ev.target === backdrop) {
        closeAppUpdateModal();
      }
    });
    document.body.appendChild(backdrop);
  }

  var modal = backdrop.querySelector('.agy-upd-modal');
  if (!modal) {
    modal = document.createElement('div');
    modal.className = 'agy-upd-modal';
    modal.setAttribute('data-testid', 'app-update-modal');
    modal.addEventListener('click', function (ev) {
      ev.stopPropagation();
    });
    backdrop.appendChild(modal);
  }

  var curVer = (st && st.currentVersion) ? st.currentVersion : getCurrentAppVersion();
  var newVer = latest.version || String(latest.tagName || '').replace(/^v/i, '');
  var phase = String(st.state || 'available');
  var hasApk = Boolean(latest.assetUrl) || isWindowsDesktopHost();

  // Preserve notes container if same notes text so live progress ticks don't reset scroll.
  var notesKey = newVer + '::' + String(latest.notes || '');
  var existingNotesWrap = (appUpdateLastRenderedNotesKey === notesKey)
    ? modal.querySelector('.agy-upd-notes-wrap')
    : null;

  while (modal.firstChild) {
    modal.removeChild(modal.firstChild);
  }

  var body = document.createElement('div');
  body.className = 'agy-upd-modal-body';

  var hero = document.createElement('div');
  hero.className = 'agy-upd-modal-hero';

  var iconBox = document.createElement('div');
  iconBox.className = 'agy-upd-modal-icon';
  iconBox.appendChild(createUpdateIconSvg());
  hero.appendChild(iconBox);

  var title = document.createElement('h3');
  title.className = 'agy-upd-modal-title';
  title.textContent = 'Software Update';
  hero.appendChild(title);

  var sub = document.createElement('div');
  sub.className = 'agy-upd-modal-sub';
  if (phase === 'downloading') {
    sub.textContent = 'Downloading Paragrav v' + newVer + '...';
  } else if (phase === 'verifying') {
    sub.textContent = 'Verifying Paragrav v' + newVer + '...';
  } else if (phase === 'ready') {
    sub.textContent = st.needsInstallPermission
      ? 'Allow "Install unknown apps" for Paragrav, then tap Install Now again.'
      : 'Paragrav v' + newVer + ' is verified and ready to install.';
  } else if (phase === 'error') {
    sub.textContent = 'Could not finish updating to Paragrav v' + newVer + '.';
  } else {
    sub.textContent = 'Paragrav v' + newVer + ' is now available.';
  }
  hero.appendChild(sub);

  var badges = document.createElement('div');
  badges.className = 'agy-upd-modal-badges';

  var verPill = document.createElement('span');
  verPill.className = 'agy-upd-pill agy-upd-pill-new';
  verPill.textContent = 'v' + curVer + ' -> v' + newVer;
  badges.appendChild(verPill);

  var sizeStr = formatUpdateBytes(latest.assetSize);
  if (sizeStr) {
    var sizePill = document.createElement('span');
    sizePill.className = 'agy-upd-pill';
    sizePill.textContent = sizeStr;
    badges.appendChild(sizePill);
  }
  if (latest.prerelease) {
    var prePill = document.createElement('span');
    prePill.className = 'agy-upd-pill';
    prePill.textContent = 'Pre-release';
    badges.appendChild(prePill);
  }
  if (phase === 'ready' && st.checksumVerified) {
    var shaPill = document.createElement('span');
    shaPill.className = 'agy-upd-pill';
    shaPill.textContent = 'SHA-256 Verified';
    badges.appendChild(shaPill);
  }
  hero.appendChild(badges);
  body.appendChild(hero);

  // Progress / Status feedback row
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

    var meta = document.createElement('div');
    meta.className = 'agy-upd-progress-meta';
    var leftMeta = document.createElement('span');
    var rightMeta = document.createElement('span');
    if (phase === 'verifying') {
      leftMeta.textContent = 'Verifying SHA-256 & APK package...';
      rightMeta.textContent = '100%';
    } else {
      var dlStr = formatUpdateBytes(st.downloadedBytes);
      var totStr = formatUpdateBytes(st.totalBytes || latest.assetSize);
      leftMeta.textContent = (dlStr && totStr) ? (dlStr + ' / ' + totStr) : (dlStr || 'Downloading...');
      rightMeta.textContent = pct + '%';
    }
    meta.appendChild(leftMeta);
    meta.appendChild(rightMeta);
    progWrap.appendChild(meta);
    body.appendChild(progWrap);
  } else if (phase === 'ready' && st.needsInstallPermission) {
    var permBox = document.createElement('div');
    permBox.className = 'agy-upd-status agy-upd-status-warn';
    permBox.textContent = st.message || 'Enable "Install unknown apps" for Paragrav, then tap Install Now again.';
    body.appendChild(permBox);
  } else if (phase === 'error' && (st.lastError || st.message)) {
    var errBox = document.createElement('div');
    errBox.className = 'agy-upd-status agy-upd-status-err';
    errBox.textContent = st.lastError || st.message;
    body.appendChild(errBox);
  }

  // What's New Markdown notes
  if (latest.notes && String(latest.notes).trim()) {
    if (existingNotesWrap) {
      body.appendChild(existingNotesWrap);
      var existingScroller = existingNotesWrap.querySelector('.agy-upd-notes-scroll');
      if (existingScroller) existingScroller.scrollTop = prevScrollTop;
    } else {
      var notesWrap = document.createElement('div');
      notesWrap.className = 'agy-upd-notes-wrap';

      var notesLabel = document.createElement('div');
      notesLabel.className = 'agy-upd-notes-label';
      notesLabel.textContent = "What's New";
      notesWrap.appendChild(notesLabel);

      var notesScroll = document.createElement('div');
      notesScroll.className = 'agy-upd-notes-scroll';
      notesScroll.setAttribute('data-testid', 'app-update-modal-notes');
      renderUpdateMarkdownNotes(notesScroll, latest.notes);
      notesWrap.appendChild(notesScroll);

      appUpdateLastRenderedNotesKey = notesKey;
      body.appendChild(notesWrap);
    }
  }

  modal.appendChild(body);

  // Stacked clean modal action rows (BitChord / iOS alert ergonomics)
  var actions = document.createElement('div');
  actions.className = 'agy-upd-modal-actions';

  function addAction(label, cls, testId, onClick, disabled) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-upd-modal-action' + (cls ? (' ' + cls) : '');
    btn.textContent = label;
    if (testId) btn.setAttribute('data-testid', testId);
    if (disabled) btn.disabled = true;
    btn.addEventListener('click', onClick);
    actions.appendChild(btn);
  }

  if (phase === 'downloading') {
    addAction('Continue in Background', 'agy-upd-modal-action-primary', 'app-update-modal-hide-btn', function () {
      closeAppUpdateModal();
    });
    addAction('Cancel Download', 'agy-upd-modal-action-danger', 'app-update-modal-cancel-btn', function () {
      invokeUpdateAction('cancel');
    });
  } else if (phase === 'verifying') {
    addAction('Verifying...', 'agy-upd-modal-action-primary', 'app-update-modal-verifying-btn', function () {}, true);
    addAction('Hide', 'agy-upd-modal-action-muted', 'app-update-modal-hide-btn', function () {
      closeAppUpdateModal();
    });
  } else if (phase === 'ready') {
    addAction('Install Now', 'agy-upd-modal-action-primary', 'app-update-modal-install-btn', function () {
      invokeUpdateAction('install');
    });
    addAction('Later', 'agy-upd-modal-action-muted', 'app-update-modal-later-btn', function () {
      closeAppUpdateModal();
    });
  } else if (phase === 'error') {
    if (hasApk) {
      addAction('Try Again', 'agy-upd-modal-action-primary', 'app-update-modal-retry-btn', function () {
        invokeUpdateAction('download');
      });
    }
    addAction('Open GitHub Releases', '', 'app-update-modal-releases-btn', function () {
      invokeUpdateAction('open-release');
      closeAppUpdateModal();
    });
    addAction('Close', 'agy-upd-modal-action-muted', 'app-update-modal-close-btn', function () {
      closeAppUpdateModal();
    });
  } else {
    if (hasApk) {
      addAction('Download Now', 'agy-upd-modal-action-primary', 'app-update-modal-download-btn', function () {
        invokeUpdateAction('download');
      });
    } else {
      addAction('Open GitHub Releases', 'agy-upd-modal-action-primary', 'app-update-modal-releases-btn', function () {
        invokeUpdateAction('open-release');
        closeAppUpdateModal();
      });
    }
    addAction('Remind Me Later', 'agy-upd-modal-action-muted', 'app-update-modal-later-btn', function () {
      closeAppUpdateModal();
    });
  }

  modal.appendChild(actions);
}

function removeFloatingUpdatePill() {
  if (typeof document === 'undefined') return;
  var existing = document.getElementById(APP_UPDATES_PILL_ID);
  if (existing && existing.parentNode) {
    existing.parentNode.removeChild(existing);
  }
}

function syncFloatingUpdatePill(st) {
  if (typeof document === 'undefined' || !document.body) return;
  if (isRemoteControlWebHost()) {
    removeFloatingUpdatePill();
    return;
  }
  if (appUpdateModalOpen || !st || !st.updateAvailable || !st.latestRelease) {
    removeFloatingUpdatePill();
    return;
  }
  var phase = String(st.state || '');
  var ver = st.latestRelease.version || '';
  // Never display the floating pill during background download/verify; progress stays in the sheet/notification.
  if (phase === 'downloading' || phase === 'verifying') {
    removeFloatingUpdatePill();
    return;
  }
  var activeProgress = (phase === 'ready');
  if (!activeProgress && appUpdatePillDismissedVersion === ver) {
    removeFloatingUpdatePill();
    return;
  }

  ensureAppUpdatesStyles();
  var pill = document.getElementById(APP_UPDATES_PILL_ID);
  if (!pill) {
    pill = document.createElement('div');
    pill.id = APP_UPDATES_PILL_ID;
    pill.className = 'agy-upd-floating-pill';
    pill.setAttribute('role', 'button');
    pill.setAttribute('tabindex', '0');
    pill.setAttribute('data-testid', 'app-update-floating-pill');
    pill.addEventListener('click', function () {
      openAppUpdateModal(appUpdateLiveState);
    });
    document.body.appendChild(pill);
  }

  while (pill.firstChild) {
    pill.removeChild(pill.firstChild);
  }

  var dot = document.createElement('span');
  dot.className = 'agy-upd-floating-pill-dot' + (phase === 'ready' ? ' agy-upd-floating-pill-dot-ready' : '');
  pill.appendChild(dot);

  var label = document.createElement('span');
  label.className = 'agy-upd-floating-pill-label';
  if (phase === 'downloading') {
    label.textContent = 'Downloading v' + ver + ' · ' + Math.max(0, Math.min(100, Number(st.progressPercent || 0))) + '%';
  } else if (phase === 'verifying') {
    label.textContent = 'Verifying v' + ver + '...';
  } else if (phase === 'ready') {
    label.textContent = 'Paragrav v' + ver + ' ready · Install';
  } else {
    label.textContent = 'Update v' + ver + ' available';
  }
  pill.appendChild(label);

  if (!activeProgress) {
    var closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'agy-upd-floating-pill-close';
    closeBtn.setAttribute('aria-label', 'Dismiss update banner');
    closeBtn.textContent = '×';
    closeBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      appUpdatePillDismissedVersion = ver;
      removeFloatingUpdatePill();
    });
    pill.appendChild(closeBtn);
  }
}

function syncUpdateNavDots(st) {
  if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') return;
  var hasUpd = Boolean(st && st.updateAvailable && st.latestRelease && !isRemoteControlWebHost());
  var targets = document.querySelectorAll('[data-testid="settings-nav-item-General"]');
  for (var i = 0; i < targets.length; i++) {
    var el = targets[i];
    if (!el) continue;
    var existing = el.querySelector('.agy-upd-nav-dot');
    if (hasUpd && !existing) {
      if (typeof ensureAppUpdatesCardStyles === 'function') {
        ensureAppUpdatesCardStyles();
      } else {
        ensureAppUpdatesStyles();
      }
      var dot = document.createElement('span');
      dot.className = 'agy-upd-nav-dot';
      dot.setAttribute('data-agy', 'update-nav-dot');
      el.appendChild(dot);
    } else if (!hasUpd && existing && existing.parentNode) {
      existing.parentNode.removeChild(existing);
    }
  }
}

function applyLiveUpdateState(st, opts) {
  if (!st || typeof st !== 'object') return;
  appUpdateLiveState = st;
  var allowAutoPopup = !opts || opts.allowAutoPopup !== false;

  // Refresh Settings -> General -> Updates card if currently mounted.
  if (typeof document !== 'undefined') {
    var sec = document.getElementById(APP_UPDATES_SECTION_ID);
    var card = sec ? sec.querySelector('[data-agy="app-updates-card"]') : null;
    if (card && card.isConnected) {
      if (isWindowsDesktopHost()) {
        if (typeof renderDesktopUpdatesCard === 'function') {
          renderDesktopUpdatesCard(card, st);
        }
      } else if (typeof renderAndroidUpdatesCard === 'function') {
        renderAndroidUpdatesCard(card, st);
      }
    }
  }

  syncUpdateNavDots(st);

  if (appUpdateModalOpen) {
    renderAppUpdateModal(st);
  } else if (
    allowAutoPopup &&
    st.updateAvailable &&
    st.latestRelease &&
    st.latestRelease.version &&
    !isRemoteControlWebHost() &&
    appUpdateAutoShownVersion !== st.latestRelease.version
  ) {
    if (openAppUpdateModal(st)) {
      appUpdateAutoShownVersion = st.latestRelease.version;
    }
  } else {
    syncFloatingUpdatePill(st);
  }
}

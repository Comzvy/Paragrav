/**
 * patches/remote_desktop/modal.js - Settings -> Remote Workspace Switcher,
 * Online Desktops discovery (with strict offline guards), Saved Desktops, and QR pairing.
 */

var activeStream = null;
var scanTimer = null;
var activeRemoteSwipeCtrl = null;
var activeRemoteByokUnsub = null;
var activeByokCopyTimer = null;
var activeRemoteSessionId = 0;
var activeRemoteEmbeddedCleanup = null;
var REMOTE_BYOK_BOQ_CMD = 'CLOUD_CODE_URL=http://127.0.0.1:45269/cloudcode paragrav';

function maskByokUrlForDisplay(rawUrl) {
  if (!rawUrl || typeof rawUrl !== 'string') return '';
  var s = rawUrl.trim();
  if (!s) return '';
  try {
    var u = new URL(s);
    var p = u.pathname || '';
    if (p.indexOf('/cloudcode/') === 0 && p.length > '/cloudcode/'.length) {
      return u.origin + '/cloudcode/\u2022\u2022\u2022';
    }
    return u.origin + p;
  } catch (_) {
    var idx = s.indexOf('/cloudcode/');
    if (idx !== -1 && s.length > idx + '/cloudcode/'.length) {
      return s.slice(0, idx + '/cloudcode/'.length) + '\u2022\u2022\u2022';
    }
    return s;
  }
}

function copyRemoteByokText(text) {
  var value = String(text || '');
  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    return navigator.clipboard.writeText(value).then(function () {
      return true;
    }).catch(function () {
      return copyRemoteByokTextFallback(value);
    });
  }
  return Promise.resolve(copyRemoteByokTextFallback(value));
}

function copyRemoteByokTextFallback(value) {
  try {
    if (!document || !document.body || typeof document.createElement !== 'function') return false;
    var ta = document.createElement('textarea');
    ta.value = value;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    ta.style.left = '-9999px';
    document.body.appendChild(ta);
    if (typeof ta.select === 'function') ta.select();
    var ok = typeof document.execCommand === 'function' ? !!document.execCommand('copy') : false;
    if (ta.parentNode) ta.parentNode.removeChild(ta);
    return ok;
  } catch (_) {
    return false;
  }
}

function stopQrScanner() {
  if (scanTimer) {
    clearTimeout(scanTimer);
    scanTimer = null;
  }
  if (activeStream) {
    try {
      var tracks = activeStream.getTracks ? activeStream.getTracks() : [];
      for (var i = 0; i < tracks.length; i++) {
        tracks[i].stop();
      }
    } catch (_) {}
    activeStream = null;
  }
}

function closeRemoteModal() {
  var el = document.querySelector('.agy-remote-backdrop');
  if (!el && !activeRemoteSwipeCtrl) {
    return false;
  }
  activeRemoteSessionId++;
  stopQrScanner();
  if (activeRemoteByokUnsub) {
    try { activeRemoteByokUnsub(); } catch (_) {}
    activeRemoteByokUnsub = null;
  }
  if (activeByokCopyTimer) {
    clearTimeout(activeByokCopyTimer);
    activeByokCopyTimer = null;
  }
  if (activeRemoteSwipeCtrl) {
    try { activeRemoteSwipeCtrl.destroy(); } catch (_) {}
    activeRemoteSwipeCtrl = null;
  }
  window.__onAgRemoteConnectResult = null;
  window.__agOnRemoteModalWorkspaceRefresh = null;
  if (el && el.parentNode) {
    el.parentNode.removeChild(el);
    return true;
  }
  return false;
}

function mountRemoteEmbedded(container, opts) {
  if (!container) return function () {};
  var merged = {};
  if (opts && typeof opts === 'object') {
    for (var k in opts) {
      if (Object.prototype.hasOwnProperty.call(opts, k)) merged[k] = opts[k];
    }
  }
  merged.embedded = true;
  merged.container = container;
  return mountRemoteUi(Boolean(merged.autoStartScanner), merged);
}

function openRemoteModal(autoStartScanner, opts) {
  return mountRemoteUi(Boolean(autoStartScanner), opts);
}

function sortInstancesByStatus(list) {
  var rank = { online: 0, idle: 1, offline: 2, unknown: 3 };
  return (list || []).slice().sort(function (a, b) {
    var ra = rank[a && a.status] !== undefined ? rank[a.status] : 3;
    var rb = rank[b && b.status] !== undefined ? rank[b.status] : 3;
    if (ra !== rb) return ra - rb;
    return String((a && a.name) || '').localeCompare(String((b && b.name) || ''));
  });
}

function mountRemoteUi(autoStartScanner, opts) {
  ensureRemoteStyles();
  var isEmbedded = Boolean(opts && opts.embedded && opts.container);
  var embeddedContainer = isEmbedded ? opts.container : null;

  if (isEmbedded) {
    if (typeof activeRemoteEmbeddedCleanup === 'function') {
      try { activeRemoteEmbeddedCleanup(); } catch (_) {}
    }
    while (embeddedContainer.firstChild) {
      embeddedContainer.removeChild(embeddedContainer.firstChild);
    }
  } else {
    closeRemoteModal();
    try {
      var ae = document.activeElement;
      if (ae && (ae.tagName === 'INPUT' || ae.tagName === 'TEXTAREA' || ae.tagName === 'SELECT') && typeof ae.blur === 'function') {
        ae.blur();
      }
    } catch (_) {}
  }

  var sessionId = ++activeRemoteSessionId;
  var disposed = false;

  var cfg = loadRemoteConfig();
  var wsState = getWorkspaceState();
  var scannerOpen = !!autoStartScanner;
  var focusByok = !!(opts && opts.focusByok);
  var connectingUuid = '';
  var connectError = '';
  var manualUrlDraft = '';
  var discoveryState = {
    loading: true,
    authRequired: false,
    error: '',
    instances: []
  };

  var byokSupported = typeof isRemoteByokSupported === 'function' && isRemoteByokSupported();
  var byokState = byokSupported
    ? getRemoteByokState()
    : normalizeRemoteByokState({ ok: false, status: 'unavailable', message: '' });
  var draftMode = byokState.mode === 'lan' ? 'lan' : 'loopback';
  var draftAutoSync = !!byokState.autoSync;
  var draftLanHost = byokState.lanHostOverride || '';
  var localByokBusy = false;
  var copiedBoqCmd = false;
  var byokDidScrollFocus = false;
  var suppressByokSelfRender = false;
  var byokSectionHost = null;

  var backdrop = null;
  var modal = null;
  var rootEl = null;
  var body = document.createElement('div');

  if (isEmbedded) {
    rootEl = document.createElement('div');
    rootEl.className = 'agy-remote-embedded';
    rootEl.setAttribute('data-agy-remote-embedded', '1');
    body.className = 'agy-remote-body agy-remote-body-embedded';
    rootEl.appendChild(body);
    embeddedContainer.appendChild(rootEl);
  } else {
    backdrop = document.createElement('div');
    backdrop.className = 'agy-remote-backdrop';
    backdrop.addEventListener('click', function (ev) {
      if (ev.target === backdrop) {
        if (activeRemoteSwipeCtrl) activeRemoteSwipeCtrl.dismissAnimated();
        else closeRemoteModal();
      }
    });

    modal = document.createElement('div');
    modal.className = 'agy-remote-modal';

    var handle = document.createElement('div');
    handle.className = 'agy-sheet-handle';
    handle.title = 'Swipe down to dismiss';
    var handlePill = document.createElement('div');
    handlePill.className = 'agy-sheet-handle-pill';
    handle.appendChild(handlePill);
    modal.appendChild(handle);

    var header = document.createElement('div');
    header.className = 'agy-remote-header';
    var title = document.createElement('h2');
    title.className = 'agy-remote-title';
    title.textContent = 'Remote Desktop';
    header.appendChild(title);
    modal.appendChild(header);

    body.className = 'agy-remote-body';
    modal.appendChild(body);
    backdrop.appendChild(modal);
    document.body.appendChild(backdrop);

    if (typeof window.__agAttachSwipeDismiss === 'function') {
      activeRemoteSwipeCtrl = window.__agAttachSwipeDismiss(backdrop, modal, closeRemoteModal, {
        scrollSelector: '.agy-remote-body',
        headerEl: header,
        handleEl: handle
      });
    }
  }

  var mountNode = isEmbedded ? rootEl : backdrop;
  function isSessionAlive() {
    return !disposed &&
      sessionId === activeRemoteSessionId &&
      Boolean(mountNode && document.body && document.body.contains(mountNode));
  }

  function getScrollContainer() {
    if (!isEmbedded) return body;
    try {
      if (rootEl && typeof rootEl.closest === 'function') {
        return rootEl.closest('[data-testid="settings-main-scroller"]') ||
          rootEl.closest('.overflow-y-auto') ||
          body;
      }
    } catch (_) {}
    return body;
  }

  function dismissIfModal() {
    if (!isEmbedded) {
      closeRemoteModal();
    } else {
      stopQrScanner();
    }
  }

  function buildStatusPill(status) {
    var pill = document.createElement('span');
    var cls = status === 'online'
      ? 'agy-remote-pill-online'
      : (status === 'idle' ? 'agy-remote-pill-idle' : 'agy-remote-pill-offline');
    pill.className = 'agy-remote-pill ' + cls;
    var dot = document.createElement('span');
    dot.className = 'agy-remote-dot ' + (status === 'online'
      ? 'agy-remote-dot-online'
      : (status === 'idle' ? 'agy-remote-dot-idle' : 'agy-remote-dot-offline'));
    var txt = document.createElement('span');
    txt.textContent = status === 'online' ? 'Online' : (status === 'idle' ? 'Idle' : 'Offline');
    pill.appendChild(dot);
    pill.appendChild(txt);
    return pill;
  }

  function refreshOnlineInstances() {
    discoveryState.loading = true;
    discoveryState.error = '';
    discoveryState.authRequired = false;
    render();
    fetchOnlineDesktopInstances().then(function (res) {
      if (!isSessionAlive()) return;
      discoveryState.loading = false;
      discoveryState.authRequired = !!(res && res.authRequired);
      discoveryState.error = (res && !res.ok && !res.authRequired) ? (res.error || 'Failed to load Desktops') : '';
      discoveryState.instances = sortInstancesByStatus((res && Array.isArray(res.instances)) ? res.instances : []);
      render();
    });
  }

  function startConnect(uuidOrUrl, name, parsedUuid) {
    var targetId = parsedUuid || uuidOrUrl || '';
    connectingUuid = targetId;
    connectError = '';
    render();
    if (!connectRemoteDesktop(uuidOrUrl, name)) {
      connectingUuid = '';
      connectError = 'Invalid Desktop Remote Control ID or URL.';
      render();
    }
  }

  function buildByokStatusPill(st, busyFlag) {
    var pill = document.createElement('span');
    pill.setAttribute('data-testid', 'agy-remote-byok-status-pill');
    var isSyncing = !!(busyFlag || st.busy || st.status === 'syncing' || st.status === 'enabling' || st.status === 'disabling');
    var isErr = !isSyncing && !st.active && (st.boqBlocked || st.status === 'error' || (st.ok === false && st.status !== 'unavailable'));
    var pillCls = isSyncing
      ? 'agy-remote-pill-syncing'
      : (st.active ? 'agy-remote-pill-online' : (isErr ? 'agy-remote-pill-error' : 'agy-remote-pill-offline'));
    var dotCls = isSyncing
      ? 'agy-remote-dot-syncing'
      : (st.active ? 'agy-remote-dot-online' : (isErr ? 'agy-remote-dot-error' : 'agy-remote-dot-offline'));
    pill.className = 'agy-remote-pill ' + pillCls;

    var dot = document.createElement('span');
    dot.className = 'agy-remote-dot ' + dotCls;
    var txt = document.createElement('span');
    if (isSyncing) {
      txt.textContent = 'Syncing...';
    } else if (st.active) {
      txt.textContent = st.modelCount > 0
        ? ('Active \u00b7 ' + st.modelCount + (st.modelCount === 1 ? ' model' : ' models'))
        : 'Active';
    } else if (isErr) {
      txt.textContent = 'Error';
    } else {
      txt.textContent = 'Off';
    }
    pill.appendChild(dot);
    pill.appendChild(txt);
    return pill;
  }

  function renderByokSectionIntoHost() {
    if (!byokSectionHost) return;
    var inDesktop = isRemoteWorkspace();
    var isBusy = !!(localByokBusy || byokState.busy || byokState.status === 'syncing' || byokState.status === 'enabling' || byokState.status === 'disabling');

    byokSectionHost.textContent = '';

    if (inDesktop && typeof window !== 'undefined' && typeof window.__agOpenAiModelsModal === 'function') {
      var deskHdr = document.createElement('div');
      deskHdr.className = 'agy-remote-section-hdr';
      var deskTitle = document.createElement('span');
      deskTitle.textContent = 'Desktop API Keys (BYOK)';
      deskHdr.appendChild(deskTitle);
      byokSectionHost.appendChild(deskHdr);

      var deskCard = document.createElement('div');
      deskCard.className = 'agy-remote-byok-card';
      deskCard.setAttribute('data-testid', 'agy-remote-desktop-byok-card');
      var deskRow = document.createElement('div');
      deskRow.className = 'agy-remote-row';
      deskRow.style.justifyContent = 'space-between';
      deskRow.style.gap = '10px';
      var deskDesc = document.createElement('div');
      deskDesc.className = 'agy-remote-hint';
      deskDesc.style.flex = '1 1 180px';
      deskDesc.textContent = 'View, add, edit, or test Custom API Keys configured directly on Paragrav Desktop.';
      var deskBtn = document.createElement('button');
      deskBtn.type = 'button';
      deskBtn.className = 'agy-remote-btn agy-remote-btn-primary';
      deskBtn.setAttribute('data-testid', 'agy-remote-desktop-byok-open-btn');
      deskBtn.textContent = 'Manage Desktop Keys';
      deskBtn.addEventListener('click', function () {
        if (typeof window.__agOpenAiModelsModal === 'function') {
          window.__agOpenAiModelsModal();
        }
      });
      deskRow.appendChild(deskDesc);
      deskRow.appendChild(deskBtn);
      deskCard.appendChild(deskRow);
      byokSectionHost.appendChild(deskCard);
    }

    var hdr = document.createElement('div');
    hdr.className = 'agy-remote-section-hdr';
    var hdrTitle = document.createElement('span');
    hdrTitle.textContent = 'Android API Keys (BYOK)';
    hdr.appendChild(hdrTitle);
    if (inDesktop && byokSupported) {
      hdr.appendChild(buildByokStatusPill(byokState, localByokBusy));
    }
    byokSectionHost.appendChild(hdr);

    var card = document.createElement('div');
    card.className = 'agy-remote-byok-card' + (focusByok ? ' agy-remote-byok-card-focus' : '');
    byokSectionHost.appendChild(card);

    if (!inDesktop) {
      var needDesk = document.createElement('div');
      needDesk.className = 'agy-remote-hint';
      needDesk.textContent = 'Connect to a Desktop workspace first to share your Android Custom API Keys with Desktop.';
      card.appendChild(needDesk);
      return;
    }

    if (!byokSupported) {
      var oldApk = document.createElement('div');
      oldApk.className = 'agy-remote-hint';
      oldApk.textContent = 'Android API Keys on Remote Desktop requires a newer Paragrav Android build.';
      card.appendChild(oldApk);
      return;
    }

    var hasProfiles = !!(byokState.hasAndroidProfiles || byokState.modelCount > 0);
    if (!hasProfiles) {
      var noProf = document.createElement('div');
      noProf.className = 'agy-remote-auth-notice';
      noProf.setAttribute('data-testid', 'agy-remote-byok-no-profiles');
      noProf.textContent = 'No enabled Custom API Key models configured on Android. Add and enable a key in Local Android -> Settings -> AI Models & API Keys first.';
      card.appendChild(noProf);
    } else {
      var meta = document.createElement('div');
      meta.className = 'agy-remote-byok-meta';
      meta.setAttribute('data-testid', 'agy-remote-byok-profiles-info');
      var countLine = document.createElement('div');
      countLine.textContent = byokState.modelCount > 0
        ? (byokState.modelCount + (byokState.modelCount === 1 ? ' enabled BYOK model' : ' enabled BYOK models') + ' configured on Android')
        : 'Android Custom API Key profiles ready';
      meta.appendChild(countLine);
      if (byokState.active && byokState.activeUrl) {
        var urlLine = document.createElement('div');
        urlLine.className = 'agy-remote-byok-url';
        urlLine.setAttribute('data-testid', 'agy-remote-byok-active-url');
        urlLine.textContent = 'Endpoint: ' + maskByokUrlForDisplay(byokState.activeUrl);
        urlLine.title = urlLine.textContent;
        meta.appendChild(urlLine);
      }
      card.appendChild(meta);
    }

    var modeBar = document.createElement('div');
    modeBar.className = 'agy-remote-byok-modes';
    modeBar.setAttribute('role', 'radiogroup');
    modeBar.setAttribute('aria-label', 'Remote API Key bridge mode');

    var loopBtn = document.createElement('button');
    loopBtn.type = 'button';
    loopBtn.setAttribute('role', 'radio');
    loopBtn.setAttribute('data-byok-mode', 'loopback');
    loopBtn.setAttribute('data-testid', 'agy-remote-byok-mode-loopback');
    loopBtn.setAttribute('aria-checked', draftMode === 'loopback' ? 'true' : 'false');
    loopBtn.className = 'agy-remote-byok-mode-btn' + (draftMode === 'loopback' ? ' agy-remote-byok-mode-btn-active' : '');
    loopBtn.disabled = isBusy;
    loopBtn.textContent = 'Desktop Loopback (5G / Any)';
    loopBtn.addEventListener('click', function () {
      if (isBusy || draftMode === 'loopback') return;
      draftMode = 'loopback';
      suppressByokSelfRender = true;
      byokState = saveRemoteByokPrefs({
        mode: draftMode,
        autoSync: draftAutoSync,
        lanHostOverride: draftLanHost
      });
      suppressByokSelfRender = false;
      renderByokSectionIntoHost();
    });

    var lanBtn = document.createElement('button');
    lanBtn.type = 'button';
    lanBtn.setAttribute('role', 'radio');
    lanBtn.setAttribute('data-byok-mode', 'lan');
    lanBtn.setAttribute('data-testid', 'agy-remote-byok-mode-lan');
    lanBtn.setAttribute('aria-checked', draftMode === 'lan' ? 'true' : 'false');
    lanBtn.className = 'agy-remote-byok-mode-btn' + (draftMode === 'lan' ? ' agy-remote-byok-mode-btn-active' : '');
    lanBtn.disabled = isBusy;
    lanBtn.textContent = 'Direct LAN / Tailscale';
    lanBtn.addEventListener('click', function () {
      if (isBusy || draftMode === 'lan') return;
      draftMode = 'lan';
      suppressByokSelfRender = true;
      byokState = saveRemoteByokPrefs({
        mode: draftMode,
        autoSync: draftAutoSync,
        lanHostOverride: draftLanHost
      });
      suppressByokSelfRender = false;
      renderByokSectionIntoHost();
    });

    modeBar.appendChild(loopBtn);
    modeBar.appendChild(lanBtn);
    card.appendChild(modeBar);

    var desc = document.createElement('div');
    desc.className = 'agy-remote-byok-desc';
    desc.setAttribute('data-testid', 'agy-remote-byok-mode-desc');
    desc.textContent = draftMode === 'lan'
      ? 'Zero files on Desktop. Uses Android proxy on same Wi-Fi / Hotspot / Tailscale. Avoid public Wi-Fi.'
      : '1-tap automatic setup on Desktop 127.0.0.1:45269. Works on 5G & public Wi-Fi (requires Node.js >= 18 on Desktop).';
    card.appendChild(desc);

    if (draftMode === 'lan') {
      var lanBox = document.createElement('div');
      lanBox.className = 'agy-remote-byok-lan-box';
      lanBox.setAttribute('data-testid', 'agy-remote-byok-lan-box');

      if (byokState.detectedLanIps && byokState.detectedLanIps.length > 0) {
        var chipLbl = document.createElement('div');
        chipLbl.className = 'agy-remote-byok-sublabel';
        chipLbl.textContent = 'Detected Android IPs (tap to fill)';
        lanBox.appendChild(chipLbl);

        var chipWrap = document.createElement('div');
        chipWrap.className = 'agy-remote-byok-chips';
        byokState.detectedLanIps.forEach(function (ip) {
          var chip = document.createElement('button');
          chip.type = 'button';
          chip.setAttribute('data-testid', 'agy-remote-byok-ip-chip');
          chip.setAttribute('data-ip', ip);
          chip.className = 'agy-remote-byok-chip' + (draftLanHost.trim() === ip ? ' agy-remote-byok-chip-active' : '');
          chip.disabled = isBusy;
          chip.textContent = ip;
          chip.addEventListener('click', function () {
            if (isBusy) return;
            draftLanHost = ip;
            suppressByokSelfRender = true;
            byokState = saveRemoteByokPrefs({
              mode: draftMode,
              autoSync: draftAutoSync,
              lanHostOverride: draftLanHost
            });
            suppressByokSelfRender = false;
            renderByokSectionIntoHost();
          });
          chipWrap.appendChild(chip);
        });
        lanBox.appendChild(chipWrap);
      }

      var hostLbl = document.createElement('div');
      hostLbl.className = 'agy-remote-byok-sublabel';
      hostLbl.textContent = 'Host / IP override (optional)';
      lanBox.appendChild(hostLbl);

      var lanInput = document.createElement('input');
      lanInput.type = 'text';
      lanInput.className = 'agy-remote-input';
      lanInput.setAttribute('data-testid', 'agy-remote-byok-lan-input');
      lanInput.placeholder = 'LAN / Tailscale IP or 127.0.0.1';
      lanInput.value = draftLanHost;
      lanInput.disabled = isBusy;
      lanInput.addEventListener('input', function () {
        draftLanHost = lanInput.value;
      });
      lanInput.addEventListener('change', function () {
        draftLanHost = String(lanInput.value || '').trim();
        suppressByokSelfRender = true;
        byokState = saveRemoteByokPrefs({
          mode: draftMode,
          autoSync: draftAutoSync,
          lanHostOverride: draftLanHost
        });
        suppressByokSelfRender = false;
        if (byokState && byokState.ok === false) {
          if (isSessionAlive()) renderByokSectionIntoHost();
          return;
        }
        if (byokSectionHost && typeof byokSectionHost.querySelectorAll === 'function') {
          var chips = byokSectionHost.querySelectorAll('[data-testid="agy-remote-byok-ip-chip"]');
          for (var ci = 0; ci < chips.length; ci++) {
            var cIp = chips[ci].getAttribute ? chips[ci].getAttribute('data-ip') : '';
            if (chips[ci].classList) {
              if (cIp === draftLanHost) chips[ci].classList.add('agy-remote-byok-chip-active');
              else chips[ci].classList.remove('agy-remote-byok-chip-active');
            }
          }
        }
        if (byokSectionHost && typeof byokSectionHost.querySelector === 'function') {
          var prevErr = byokSectionHost.querySelector('[data-testid="agy-remote-byok-error"]');
          if (prevErr && prevErr.parentNode) {
            prevErr.parentNode.removeChild(prevErr);
          }
        }
      });
      lanBox.appendChild(lanInput);
      card.appendChild(lanBox);
    }

    var toggleRow = document.createElement('label');
    toggleRow.className = 'agy-remote-byok-toggle-row';
    var autoCb = document.createElement('input');
    autoCb.type = 'checkbox';
    autoCb.className = 'agy-remote-byok-checkbox';
    autoCb.setAttribute('data-testid', 'agy-remote-byok-autosync');
    autoCb.checked = !!draftAutoSync;
    autoCb.disabled = isBusy;
    autoCb.addEventListener('change', function () {
      if (isBusy) return;
      draftAutoSync = !!autoCb.checked;
      suppressByokSelfRender = true;
      byokState = saveRemoteByokPrefs({
        mode: draftMode,
        autoSync: draftAutoSync,
        lanHostOverride: draftLanHost
      });
      suppressByokSelfRender = false;
      if (byokState && byokState.ok === false && isSessionAlive()) {
        renderByokSectionIntoHost();
      }
    });
    var autoTxt = document.createElement('span');
    autoTxt.textContent = 'Auto-enable when connecting to Desktop';
    toggleRow.appendChild(autoCb);
    toggleRow.appendChild(autoTxt);
    card.appendChild(toggleRow);

    var actBar = document.createElement('div');
    actBar.className = 'agy-remote-byok-actions';

    var enableBtn = document.createElement('button');
    enableBtn.type = 'button';
    enableBtn.className = 'agy-remote-btn agy-remote-btn-primary';
    enableBtn.setAttribute('data-testid', 'agy-remote-byok-enable-btn');
    enableBtn.textContent = isBusy
      ? 'Syncing...'
      : (byokState.active ? 'Re-sync Keys' : 'Enable on Desktop');
    enableBtn.disabled = isBusy || !hasProfiles;
    enableBtn.addEventListener('click', function () {
      if (isBusy || !hasProfiles) return;
      localByokBusy = true;
      copiedBoqCmd = false;
      renderByokSectionIntoHost();
      enableRemoteByok({
        mode: draftMode,
        autoSync: draftAutoSync,
        lanHostOverride: draftLanHost.trim()
      }).then(function (res) {
        localByokBusy = false;
        byokState = res;
        if (isSessionAlive()) {
          renderByokSectionIntoHost();
        }
      });
    });

    var disableBtn = document.createElement('button');
    disableBtn.type = 'button';
    disableBtn.className = 'agy-remote-btn agy-remote-btn-danger';
    disableBtn.setAttribute('data-testid', 'agy-remote-byok-disable-btn');
    disableBtn.title = 'Reset Desktop to default Google CloudCode URL';
    disableBtn.textContent = 'Disable';
    disableBtn.disabled = isBusy || (!byokState.active && !byokState.enabled);
    disableBtn.addEventListener('click', function () {
      if (isBusy || (!byokState.active && !byokState.enabled)) return;
      localByokBusy = true;
      copiedBoqCmd = false;
      renderByokSectionIntoHost();
      disableRemoteByok().then(function (res) {
        localByokBusy = false;
        byokState = res;
        if (isSessionAlive()) {
          renderByokSectionIntoHost();
        }
      });
    });

    actBar.appendChild(enableBtn);
    actBar.appendChild(disableBtn);
    card.appendChild(actBar);

    if (byokState.boqBlocked) {
      var boqBox = document.createElement('div');
      boqBox.className = 'agy-remote-byok-boq-box';
      boqBox.setAttribute('data-testid', 'agy-remote-byok-boq-fallback');

      var boqText = document.createElement('div');
      boqText.textContent = 'Google Remote Relay blocked runtime SetCloudCodeURL. Start Desktop Paragrav with the loopback bridge command below:';
      boqBox.appendChild(boqText);

      var cmdRow = document.createElement('div');
      cmdRow.className = 'agy-remote-byok-cmd-row';
      var cmdCode = document.createElement('code');
      cmdCode.className = 'agy-remote-byok-cmd';
      cmdCode.setAttribute('data-testid', 'agy-remote-byok-boq-cmd');
      cmdCode.textContent = REMOTE_BYOK_BOQ_CMD;

      var copyBtn = document.createElement('button');
      copyBtn.type = 'button';
      copyBtn.className = 'agy-remote-btn';
      copyBtn.setAttribute('data-testid', 'agy-remote-byok-copy-cmd');
      copyBtn.textContent = copiedBoqCmd ? 'Copied!' : 'Copy';
      copyBtn.addEventListener('click', function () {
        copyRemoteByokText(REMOTE_BYOK_BOQ_CMD).then(function () {
          copiedBoqCmd = true;
          if (activeByokCopyTimer) clearTimeout(activeByokCopyTimer);
          if (isSessionAlive()) renderByokSectionIntoHost();
          activeByokCopyTimer = setTimeout(function () {
            activeByokCopyTimer = null;
            copiedBoqCmd = false;
            if (isSessionAlive()) renderByokSectionIntoHost();
          }, 1800);
        });
      });

      cmdRow.appendChild(cmdCode);
      cmdRow.appendChild(copyBtn);
      boqBox.appendChild(cmdRow);

      if (byokState.message) {
        var boqDetail = document.createElement('div');
        boqDetail.className = 'agy-remote-hint';
        boqDetail.textContent = byokState.message;
        boqBox.appendChild(boqDetail);
      }
      card.appendChild(boqBox);
    } else if (byokState.status === 'error' || (byokState.ok === false && byokState.status !== 'unavailable')) {
      var errBox = document.createElement('div');
      errBox.className = 'agy-remote-error-box';
      errBox.setAttribute('data-testid', 'agy-remote-byok-error');
      errBox.textContent = byokState.message || 'Failed to sync Android API Keys to Desktop.';
      card.appendChild(errBox);
    } else if (byokState.message) {
      var infoBox = document.createElement('div');
      infoBox.className = 'agy-remote-byok-status-msg' + (byokState.active && !isBusy ? ' agy-remote-byok-status-msg-ok' : '');
      infoBox.setAttribute('data-testid', 'agy-remote-byok-status-msg');
      infoBox.textContent = byokState.message;
      card.appendChild(infoBox);
    }
  }

  var sessionByokUnsub = null;
  if (typeof onRemoteByokStateChange === 'function') {
    sessionByokUnsub = onRemoteByokStateChange(function (nextState) {
      if (!isSessionAlive()) return;
      byokState = nextState;
      if (suppressByokSelfRender) return;
      if (!localByokBusy) {
        draftMode = nextState.mode === 'lan' ? 'lan' : 'loopback';
        draftAutoSync = !!nextState.autoSync;
        var activeEl = document.activeElement;
        var isEditingLan = !!(activeEl && activeEl.getAttribute && activeEl.getAttribute('data-testid') === 'agy-remote-byok-lan-input');
        if (!isEditingLan) {
          draftLanHost = nextState.lanHostOverride || '';
        }
      }
      renderByokSectionIntoHost();
    });
    if (!isEmbedded) {
      activeRemoteByokUnsub = sessionByokUnsub;
    }
  }

  var onConnectResultHandler = function (res) {
    if (!isSessionAlive()) return;
    connectingUuid = '';
    if (res && res.ok) {
      dismissIfModal();
      return;
    }
    connectError = (res && res.error) ? res.error : 'Desktop is offline or unreachable.';
    refreshOnlineInstances();
  };
  window.__onAgRemoteConnectResult = onConnectResultHandler;

  var onWorkspaceRefreshHandler = function () {
    if (isSessionAlive()) render();
  };
  window.__agOnRemoteModalWorkspaceRefresh = onWorkspaceRefreshHandler;

  function render() {
    stopQrScanner();
    wsState = getWorkspaceState();
    var inDesktop = isRemoteWorkspace();
    var hasConnectedDesktop = !!(wsState.connected && wsState.uuid);
    var desktopTabLabel = hasConnectedDesktop && wsState.name ? wsState.name : 'Desktop';

    // Map discovered instances by UUID so Saved Desktops know live online/offline status
    var liveByUuid = {};
    for (var idx = 0; idx < discoveryState.instances.length; idx++) {
      var instItem = discoveryState.instances[idx];
      if (instItem && instItem.uuid) {
        liveByUuid[instItem.uuid] = instItem;
      }
    }

    var scrollHost = getScrollContainer();
    var prevScrollTop = (scrollHost && scrollHost.scrollTop) || 0;
    var activeElBefore = document.activeElement;
    var restoreLanFocus = !!(activeElBefore && activeElBefore.getAttribute
      && activeElBefore.getAttribute('data-testid') === 'agy-remote-byok-lan-input');
    var lanSelStart = restoreLanFocus && typeof activeElBefore.selectionStart === 'number'
      ? activeElBefore.selectionStart : null;
    var lanSelEnd = restoreLanFocus && typeof activeElBefore.selectionEnd === 'number'
      ? activeElBefore.selectionEnd : null;

    body.innerHTML = '';

    // 1. Workspace Switcher inside Remote Settings
    var swHdr = document.createElement('div');
    swHdr.className = 'agy-remote-section-hdr';
    var swTitle = document.createElement('span');
    swTitle.textContent = 'Workspace';
    swHdr.appendChild(swTitle);
    if (hasConnectedDesktop) {
      var discBtn = document.createElement('button');
      discBtn.type = 'button';
      discBtn.className = 'agy-remote-btn agy-remote-btn-danger';
      discBtn.textContent = 'Disconnect';
      discBtn.addEventListener('click', function () {
        dismissIfModal();
        disconnectRemoteDesktop();
      });
      swHdr.appendChild(discBtn);
    }
    body.appendChild(swHdr);

    var swBar = document.createElement('div');
    swBar.className = 'agy-remote-ws-switch';

    var androidTab = document.createElement('button');
    androidTab.type = 'button';
    androidTab.className = 'agy-remote-ws-tab' + (!inDesktop ? ' agy-remote-ws-tab-active' : '');
    androidTab.textContent = 'Android';
    androidTab.addEventListener('click', function () {
      if (inDesktop) {
        dismissIfModal();
        switchToLocalWorkspace();
      }
    });

    var connectedLive = hasConnectedDesktop ? liveByUuid[wsState.uuid] : null;
    var connectedIsOffline = !!(connectedLive && connectedLive.status === 'offline');
    var desktopTab = document.createElement('button');
    desktopTab.type = 'button';
    desktopTab.className = 'agy-remote-ws-tab' + (inDesktop ? ' agy-remote-ws-tab-desktop-active' : '');
    desktopTab.disabled = !hasConnectedDesktop || connectedIsOffline || (connectingUuid === wsState.uuid && hasConnectedDesktop);
    var dDot = document.createElement('span');
    dDot.className = 'agy-remote-dot ' + ((hasConnectedDesktop && !connectedIsOffline) ? 'agy-remote-dot-online' : 'agy-remote-dot-offline');
    var dTxt = document.createElement('span');
    dTxt.style.overflow = 'hidden';
    dTxt.style.textOverflow = 'ellipsis';
    dTxt.textContent = (connectingUuid && connectingUuid === wsState.uuid)
      ? 'Connecting...'
      : (connectedIsOffline ? ((wsState.name || 'Desktop') + ' (Offline)') : desktopTabLabel);
    dTxt.title = dTxt.textContent;
    desktopTab.appendChild(dDot);
    desktopTab.appendChild(dTxt);
    desktopTab.addEventListener('click', function () {
      if (!inDesktop && hasConnectedDesktop && !connectedIsOffline) {
        startConnect(wsState.uuid, wsState.name || 'Desktop', wsState.uuid);
      }
    });

    swBar.appendChild(androidTab);
    swBar.appendChild(desktopTab);
    body.appendChild(swBar);

    if (connectError) {
      var errBanner = document.createElement('div');
      errBanner.className = 'agy-remote-error-box';
      errBanner.textContent = connectError;
      body.appendChild(errBanner);
    }

    // 1b. Android API Keys (BYOK) on Remote Desktop
    if (inDesktop || focusByok) {
      byokSectionHost = document.createElement('div');
      byokSectionHost.className = 'agy-remote-byok-wrap';
      byokSectionHost.setAttribute('data-testid', 'agy-remote-byok-section');
      body.appendChild(byokSectionHost);
      renderByokSectionIntoHost();
      if (focusByok && !byokDidScrollFocus) {
        byokDidScrollFocus = true;
        var scrollTarget = byokSectionHost;
        setTimeout(function () {
          if (!document.body.contains(scrollTarget)) return;
          try {
            if (typeof scrollTarget.scrollIntoView === 'function') {
              scrollTarget.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
            }
          } catch (_) {}
        }, 0);
      }
    } else {
      byokSectionHost = null;
    }

    // 2. Online Desktops (Auto-Discovered)
    var onlineHdr = document.createElement('div');
    onlineHdr.className = 'agy-remote-section-hdr';
    var onlineCount = 0;
    for (var c = 0; c < discoveryState.instances.length; c++) {
      if (discoveryState.instances[c].status !== 'offline') onlineCount++;
    }
    var onlineTitle = document.createElement('span');
    onlineTitle.textContent = 'Desktops (' + onlineCount + ' online)';
    var refreshBtn = document.createElement('button');
    refreshBtn.type = 'button';
    refreshBtn.className = 'agy-remote-btn';
    refreshBtn.textContent = discoveryState.loading ? 'Refreshing...' : 'Refresh';
    refreshBtn.disabled = discoveryState.loading;
    refreshBtn.addEventListener('click', refreshOnlineInstances);
    onlineHdr.appendChild(onlineTitle);
    onlineHdr.appendChild(refreshBtn);
    body.appendChild(onlineHdr);

    if (discoveryState.loading) {
      var loadHint = document.createElement('div');
      loadHint.className = 'agy-remote-hint';
      loadHint.textContent = 'Checking Desktop Paragrav instances on your Google account...';
      body.appendChild(loadHint);
    } else if (discoveryState.authRequired) {
      var authBox = document.createElement('div');
      authBox.className = 'agy-remote-auth-notice';
      authBox.textContent = 'Sign in with your Google account in Paragrav Android first to auto-discover and connect to your Desktop Paragrav instances.';
      body.appendChild(authBox);
    } else if (discoveryState.error) {
      var errEl = document.createElement('div');
      errEl.className = 'agy-remote-error-box';
      errEl.textContent = discoveryState.error;
      body.appendChild(errEl);
    } else if (discoveryState.instances.length === 0) {
      var emptyOnline = document.createElement('div');
      emptyOnline.className = 'agy-remote-hint';
      emptyOnline.textContent = 'No Desktop instances online. Enable Settings -> Application -> Enable Remote Control on Desktop Paragrav, then tap Refresh.';
      body.appendChild(emptyOnline);
    } else {
      discoveryState.instances.forEach(function (inst) {
        var isOffline = inst.status === 'offline';
        var isActive = hasConnectedDesktop && wsState.uuid === inst.uuid;
        var isConnecting = connectingUuid === inst.uuid;

        var card = document.createElement('div');
        card.className = 'agy-remote-card'
          + (isActive ? ' agy-remote-card-active' : '')
          + (isOffline ? ' agy-remote-card-offline' : '');

        var topLine = document.createElement('div');
        topLine.className = 'agy-remote-card-top';
        var nm = document.createElement('span');
        nm.className = 'agy-remote-card-name';
        nm.textContent = inst.name || 'Desktop';
        topLine.appendChild(nm);
        topLine.appendChild(buildStatusPill(inst.status));

        var bottomLine = document.createElement('div');
        bottomLine.className = 'agy-remote-card-bottom';
        var sub = document.createElement('span');
        sub.className = 'agy-remote-card-id';
        sub.textContent = inst.version ? ('Paragrav v' + inst.version) : inst.uuid.slice(0, 12);
        sub.title = sub.textContent;

        var goBtn = document.createElement('button');
        goBtn.type = 'button';
        goBtn.className = 'agy-remote-btn' + (isOffline || isActive ? '' : ' agy-remote-btn-primary');
        if (isConnecting) {
          goBtn.textContent = 'Connecting...';
          goBtn.disabled = true;
        } else if (isOffline) {
          goBtn.textContent = 'Offline';
          goBtn.disabled = true;
        } else if (isActive) {
          goBtn.textContent = inDesktop ? 'Active' : 'Switch';
          goBtn.disabled = inDesktop;
        } else {
          goBtn.textContent = 'Connect';
          goBtn.disabled = !!connectingUuid;
        }
        goBtn.addEventListener('click', function () {
          if (isOffline || goBtn.disabled) return;
          startConnect(inst.uuid, inst.name || 'Desktop', inst.uuid);
        });

        bottomLine.appendChild(sub);
        bottomLine.appendChild(goBtn);
        card.appendChild(topLine);
        card.appendChild(bottomLine);
        body.appendChild(card);
      });
    }

    // 3. Pair via QR / Link
    var pairHdr = document.createElement('div');
    pairHdr.className = 'agy-remote-section-hdr';
    pairHdr.textContent = 'Pair via QR Code or Link';
    body.appendChild(pairHdr);

    var statusEl = document.createElement('div');
    statusEl.className = 'agy-remote-hint';
    statusEl.style.color = 'var(--primary, #007acc)';
    statusEl.style.display = 'none';

    function showStatus(msg, isErr) {
      statusEl.textContent = msg;
      statusEl.style.color = isErr ? 'var(--error, #ef4444)' : 'var(--primary, #007acc)';
      statusEl.style.display = msg ? 'block' : 'none';
    }

    function handleScannedText(raw) {
      var parsed = parseRemoteQrPayload(raw);
      if (!parsed || !parsed.instanceId) {
        showStatus('QR / input does not contain a valid Desktop Remote Control link or ID: ' + String(raw).slice(0, 80), true);
        return false;
      }
      scannerOpen = false;
      cfg = saveRemoteDesktop(parsed);
      startConnect(parsed.instanceId, parsed.name, parsed.instanceId);
      return true;
    }

    var actRow = document.createElement('div');
    actRow.className = 'agy-remote-pair-grid';

    var scanBtn = document.createElement('button');
    scanBtn.type = 'button';
    scanBtn.className = 'agy-remote-btn agy-remote-btn-primary';
    scanBtn.textContent = scannerOpen ? 'Stop Camera' : 'Scan QR';
    scanBtn.addEventListener('click', function () {
      scannerOpen = !scannerOpen;
      render();
    });
    actRow.appendChild(scanBtn);

    var fileInput = document.createElement('input');
    fileInput.type = 'file';
    fileInput.accept = 'image/*';
    fileInput.style.display = 'none';
    fileInput.addEventListener('change', function () {
      var f = fileInput.files && fileInput.files[0];
      if (!f) return;
      showStatus('Decoding QR from image...', false);
      scanQrFromImageFile(f).then(function (val) {
        if (!isSessionAlive()) return;
        if (!val) {
          showStatus('No QR code detected in selected image.', true);
        } else {
          handleScannedText(val);
        }
      }).catch(function (err) {
        if (!isSessionAlive()) return;
        showStatus(err && err.message ? err.message : 'Failed to decode QR image.', true);
      });
    });

    var imgBtn = document.createElement('button');
    imgBtn.type = 'button';
    imgBtn.className = 'agy-remote-btn';
    imgBtn.textContent = 'QR Image';
    imgBtn.addEventListener('click', function () {
      fileInput.click();
    });
    actRow.appendChild(imgBtn);
    body.appendChild(actRow);
    body.appendChild(fileInput);

    if (scannerOpen) {
      var box = document.createElement('div');
      box.className = 'agy-remote-scanner-box';
      var video = document.createElement('video');
      video.className = 'agy-remote-scanner-video';
      video.setAttribute('playsinline', '');
      video.muted = true;
      var reticle = document.createElement('div');
      reticle.className = 'agy-remote-reticle';
      box.appendChild(video);
      box.appendChild(reticle);
      body.appendChild(box);

      if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
        showStatus('Camera API unavailable. Paste the Remote Control link or ID below.', true);
      } else {
        showStatus('Point camera at the Desktop Paragrav QR code...', false);
        navigator.mediaDevices.getUserMedia({
          video: { facingMode: { ideal: 'environment' } },
          audio: false
        }).then(function (stream) {
          if (!isSessionAlive() || !scannerOpen || !document.body.contains(video)) {
            stream.getTracks().forEach(function (t) { t.stop(); });
            return;
          }
          activeStream = stream;
          video.srcObject = stream;
          video.play().catch(function () {});

          var detector = createQrDetector();
          if (!detector) {
            showStatus('Camera active, but BarcodeDetector is unavailable on this WebView. Paste link below or update Android System WebView.', true);
            return;
          }
          var tick = function () {
            if (!activeStream || !isSessionAlive() || !document.body.contains(video)) return;
            if (video.readyState >= 2) {
              detectQrFromSource(detector, video).then(function (val) {
                if (!activeStream || !isSessionAlive() || !document.body.contains(video)) return;
                if (val && handleScannedText(val)) return;
                scanTimer = setTimeout(tick, 140);
              }).catch(function () {
                if (!activeStream || !isSessionAlive() || !document.body.contains(video)) return;
                scanTimer = setTimeout(tick, 140);
              });
            } else {
              scanTimer = setTimeout(tick, 140);
            }
          };
          scanTimer = setTimeout(tick, 200);
        }).catch(function (err) {
          if (!isSessionAlive()) return;
          showStatus('Camera permission denied or unavailable: ' + (err && err.message ? err.message : 'error'), true);
        });
      }
    }

    body.appendChild(statusEl);

    var manualRow = document.createElement('div');
    manualRow.className = 'agy-remote-manual-row';
    var urlInput = document.createElement('input');
    urlInput.type = 'text';
    urlInput.className = 'agy-remote-input';
    urlInput.placeholder = 'Remote URL or Desktop ID';
    urlInput.value = manualUrlDraft;
    urlInput.addEventListener('input', function () {
      manualUrlDraft = urlInput.value || '';
    });
    var connectManualBtn = document.createElement('button');
    connectManualBtn.type = 'button';
    connectManualBtn.className = 'agy-remote-btn agy-remote-btn-primary';
    connectManualBtn.textContent = 'Connect';
    connectManualBtn.addEventListener('click', function () {
      manualUrlDraft = urlInput.value || '';
      if (handleScannedText(manualUrlDraft)) {
        manualUrlDraft = '';
      }
    });
    manualRow.appendChild(urlInput);
    manualRow.appendChild(connectManualBtn);
    body.appendChild(manualRow);

    // 4. Saved Desktops (cross-referenced with live status to block offline connections)
    var listTitle = document.createElement('div');
    listTitle.className = 'agy-remote-section-hdr';
    listTitle.textContent = 'Saved Desktops (' + cfg.desktops.length + ')';
    body.appendChild(listTitle);

    if (cfg.desktops.length === 0) {
      var empty = document.createElement('div');
      empty.className = 'agy-remote-hint';
      empty.textContent = 'No saved desktop connections yet.';
      body.appendChild(empty);
    } else {
      cfg.desktops.forEach(function (item) {
        var itemUuid = item.instanceId || item.uuid || '';
        var live = itemUuid ? liveByUuid[itemUuid] : null;
        var discoveryDone = !discoveryState.loading && !discoveryState.authRequired && !discoveryState.error;
        var resolvedStatus = live ? live.status : (discoveryDone ? 'offline' : 'unknown');
        var isOffline = resolvedStatus === 'offline';
        var isActive = hasConnectedDesktop && itemUuid && wsState.uuid === itemUuid;
        var isConnecting = connectingUuid && connectingUuid === itemUuid;

        var card = document.createElement('div');
        card.className = 'agy-remote-card'
          + (isActive ? ' agy-remote-card-active' : '')
          + (isOffline ? ' agy-remote-card-offline' : '');

        var topLine = document.createElement('div');
        topLine.className = 'agy-remote-card-top';
        var nm = document.createElement('span');
        nm.className = 'agy-remote-card-name';
        nm.textContent = (live && live.name) ? live.name : (item.name || 'Desktop');
        topLine.appendChild(nm);
        if (resolvedStatus !== 'unknown') {
          topLine.appendChild(buildStatusPill(resolvedStatus));
        }

        var bottomLine = document.createElement('div');
        bottomLine.className = 'agy-remote-card-bottom';
        var uTxt = document.createElement('span');
        uTxt.className = 'agy-remote-card-id';
        uTxt.textContent = itemUuid || item.url || '';
        uTxt.title = uTxt.textContent;

        var btns = document.createElement('div');
        btns.className = 'agy-remote-row';
        btns.style.flexWrap = 'nowrap';
        btns.style.flexShrink = '0';
        var goBtn = document.createElement('button');
        goBtn.type = 'button';
        goBtn.className = 'agy-remote-btn' + (isOffline || isActive ? '' : ' agy-remote-btn-primary');
        if (isConnecting) {
          goBtn.textContent = 'Connecting...';
          goBtn.disabled = true;
        } else if (isOffline) {
          goBtn.textContent = 'Offline';
          goBtn.disabled = true;
        } else if (isActive) {
          goBtn.textContent = inDesktop ? 'Active' : 'Switch';
          goBtn.disabled = inDesktop;
        } else {
          goBtn.textContent = 'Connect';
          goBtn.disabled = !!connectingUuid;
        }
        goBtn.addEventListener('click', function () {
          if (isOffline || goBtn.disabled) return;
          startConnect(itemUuid || item.url, (live && live.name) || item.name, itemUuid);
        });
        var delBtn = document.createElement('button');
        delBtn.type = 'button';
        delBtn.className = 'agy-remote-btn agy-remote-btn-danger';
        delBtn.textContent = 'Delete';
        delBtn.addEventListener('click', function () {
          cfg = deleteRemoteDesktop(item.id || itemUuid);
          render();
        });
        btns.appendChild(goBtn);
        btns.appendChild(delBtn);

        bottomLine.appendChild(uTxt);
        bottomLine.appendChild(btns);
        card.appendChild(topLine);
        card.appendChild(bottomLine);
        body.appendChild(card);
      });
    }

    if (prevScrollTop > 0 && !focusByok && scrollHost) {
      scrollHost.scrollTop = prevScrollTop;
    }
    if (restoreLanFocus && byokSectionHost && typeof byokSectionHost.querySelector === 'function') {
      var restoredLan = byokSectionHost.querySelector('[data-testid="agy-remote-byok-lan-input"]');
      if (restoredLan && typeof restoredLan.focus === 'function') {
        try {
          restoredLan.focus();
          if (lanSelStart !== null && lanSelEnd !== null && typeof restoredLan.setSelectionRange === 'function') {
            restoredLan.setSelectionRange(lanSelStart, lanSelEnd);
          }
        } catch (_) {}
      }
    }
  }

  function disposeEmbedded() {
    if (disposed) return;
    disposed = true;
    stopQrScanner();
    if (sessionByokUnsub) {
      try { sessionByokUnsub(); } catch (_) {}
      sessionByokUnsub = null;
    }
    if (activeByokCopyTimer) {
      clearTimeout(activeByokCopyTimer);
      activeByokCopyTimer = null;
    }
    if (window.__onAgRemoteConnectResult === onConnectResultHandler) {
      window.__onAgRemoteConnectResult = null;
    }
    if (window.__agOnRemoteModalWorkspaceRefresh === onWorkspaceRefreshHandler) {
      window.__agOnRemoteModalWorkspaceRefresh = null;
    }
    if (rootEl && rootEl.parentNode) {
      rootEl.parentNode.removeChild(rootEl);
    }
    if (sessionId === activeRemoteSessionId) {
      activeRemoteSessionId++;
    }
    if (activeRemoteEmbeddedCleanup === disposeEmbedded) {
      activeRemoteEmbeddedCleanup = null;
    }
  }

  if (isEmbedded) {
    activeRemoteEmbeddedCleanup = disposeEmbedded;
  }

  refreshOnlineInstances();
  if (isEmbedded) {
    return disposeEmbedded;
  }
}

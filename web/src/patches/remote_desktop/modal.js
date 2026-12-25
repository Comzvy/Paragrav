/**
 * patches/remote_desktop/modal.js - Settings -> Remote Workspace Switcher,
 * Online Desktops discovery (with strict offline guards), Saved Desktops, and QR pairing.
 */

var activeStream = null;
var scanTimer = null;
var activeRemoteSwipeCtrl = null;
var activeRemoteSessionId = 0;
var activeRemoteEmbeddedCleanup = null;
var activeScannerOverlay = null;
var activeScannerKeyHandler = null;
var activeScannerSessionId = 0;
var activeScannerTorchOn = false;
var activeScannerStatusTimer = null;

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

function closeFullscreenQrScanner() {
  var hadOverlay = Boolean(activeScannerOverlay) ||
    (typeof document !== 'undefined' && Boolean(document.querySelector('.agy-remote-scanner-overlay')));
  activeScannerSessionId++;
  if (activeScannerStatusTimer) {
    clearTimeout(activeScannerStatusTimer);
    activeScannerStatusTimer = null;
  }
  if (activeScannerTorchOn && activeStream) {
    try {
      var vtracks = activeStream.getVideoTracks ? activeStream.getVideoTracks() : [];
      if (vtracks && vtracks[0] && typeof vtracks[0].applyConstraints === 'function') {
        vtracks[0].applyConstraints({ advanced: [{ torch: false }] }).catch(function () {});
      }
    } catch (_) {}
  }
  activeScannerTorchOn = false;
  stopQrScanner();
  if (activeScannerKeyHandler && typeof window !== 'undefined') {
    try { window.removeEventListener('keydown', activeScannerKeyHandler); } catch (_) {}
  }
  activeScannerKeyHandler = null;
  if (activeScannerOverlay && activeScannerOverlay.parentNode) {
    activeScannerOverlay.parentNode.removeChild(activeScannerOverlay);
  }
  activeScannerOverlay = null;
  if (typeof document !== 'undefined') {
    try {
      var strays = document.querySelectorAll ? document.querySelectorAll('.agy-remote-scanner-overlay') : [];
      for (var s = 0; s < strays.length; s++) {
        if (strays[s] && strays[s].parentNode) strays[s].parentNode.removeChild(strays[s]);
      }
    } catch (_) {}
  }
  return hadOverlay;
}

function buildScannerSvgIcon(kind) {
  var ns = 'http://www.w3.org/2000/svg';
  var svg = document.createElementNS ? document.createElementNS(ns, 'svg') : document.createElement('svg');
  if (svg.setAttribute) {
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', '24');
    svg.setAttribute('height', '24');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
  }
  function addPath(d) {
    var p = document.createElementNS ? document.createElementNS(ns, 'path') : document.createElement('path');
    if (p.setAttribute) p.setAttribute('d', d);
    svg.appendChild(p);
  }
  function addCircle(cx, cy, r) {
    var c = document.createElementNS ? document.createElementNS(ns, 'circle') : document.createElement('circle');
    if (c.setAttribute) {
      c.setAttribute('cx', String(cx));
      c.setAttribute('cy', String(cy));
      c.setAttribute('r', String(r));
    }
    svg.appendChild(c);
  }
  if (kind === 'torch-off') {
    addPath('M12.41 6.75L13 2l-2.43 2.92');
    addPath('M18.57 12.91L21 10h-5.34');
    addPath('M8 8l-5 6h9l-1 8 5-6');
    addPath('M2 2l20 20');
  } else if (kind === 'torch-on') {
    addPath('M13 2L3 14h9l-1 8 10-12h-9l1-8z');
  } else if (kind === 'gallery') {
    addPath('M8 4h11a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z');
    addPath('M4 8v10a3 3 0 0 0 3 3h10');
    addPath('M6.5 15l3.5-3.5 3 3 2.5-2.5L20.5 16');
  } else if (kind === 'close') {
    addPath('M6 6l12 12');
    addPath('M18 6L6 18');
  }
  return svg;
}

function openFullscreenQrScanner(callbacks) {
  ensureRemoteStyles();
  closeFullscreenQrScanner();
  var cb = callbacks && typeof callbacks === 'object' ? callbacks : {};
  var mySession = ++activeScannerSessionId;

  var overlay = document.createElement('div');
  overlay.className = 'agy-remote-scanner-overlay';
  overlay.setAttribute('data-testid', 'agy-remote-scanner-overlay');

  var video = document.createElement('video');
  video.className = 'agy-remote-scanner-video';
  video.setAttribute('playsinline', '');
  video.setAttribute('autoplay', '');
  video.setAttribute('muted', '');
  video.muted = true;
  overlay.appendChild(video);

  var fileInput = document.createElement('input');
  fileInput.type = 'file';
  fileInput.accept = 'image/*';
  fileInput.setAttribute('data-testid', 'agy-remote-scanner-file-input');
  fileInput.style.display = 'none';
  overlay.appendChild(fileInput);

  var topWrap = document.createElement('div');
  topWrap.className = 'agy-remote-scanner-top';
  var pill = document.createElement('div');
  pill.className = 'agy-remote-scanner-pill';
  pill.textContent = 'Scan QR code';
  topWrap.appendChild(pill);
  overlay.appendChild(topWrap);

  var centerWrap = document.createElement('div');
  centerWrap.className = 'agy-remote-scanner-center';
  var frame = document.createElement('div');
  frame.className = 'agy-remote-scanner-frame';
  var scrim = document.createElement('div');
  scrim.className = 'agy-remote-scanner-frame-scrim';
  frame.appendChild(scrim);
  var ns = 'http://www.w3.org/2000/svg';
  var brackets = document.createElementNS ? document.createElementNS(ns, 'svg') : document.createElement('svg');
  if (brackets.setAttribute) {
    brackets.setAttribute('class', 'agy-remote-scanner-brackets');
    brackets.setAttribute('viewBox', '0 0 240 240');
    brackets.setAttribute('fill', 'none');
  }
  ['M 12 68 L 12 40 Q 12 12 40 12 L 68 12',
   'M 172 12 L 200 12 Q 228 12 228 40 L 228 68',
   'M 12 172 L 12 200 Q 12 228 40 228 L 68 228',
   'M 172 228 L 200 228 Q 228 228 228 200 L 228 172'].forEach(function (d) {
    var p = document.createElementNS ? document.createElementNS(ns, 'path') : document.createElement('path');
    if (p.setAttribute) {
      p.setAttribute('d', d);
      p.setAttribute('stroke', '#ffffff');
      p.setAttribute('stroke-width', '4.5');
      p.setAttribute('stroke-linecap', 'round');
      p.setAttribute('stroke-linejoin', 'round');
    }
    brackets.appendChild(p);
  });
  frame.appendChild(brackets);
  centerWrap.appendChild(frame);
  overlay.appendChild(centerWrap);

  var statusWrap = document.createElement('div');
  statusWrap.className = 'agy-remote-scanner-status';
  var statusPill = document.createElement('div');
  statusPill.className = 'agy-remote-scanner-status-pill';
  statusWrap.appendChild(statusPill);
  overlay.appendChild(statusWrap);

  function showScannerStatus(msg, isErr, autoClearMs) {
    if (activeScannerStatusTimer) {
      clearTimeout(activeScannerStatusTimer);
      activeScannerStatusTimer = null;
    }
    statusPill.textContent = msg || '';
    statusPill.className = 'agy-remote-scanner-status-pill' + (isErr ? ' agy-remote-scanner-status-err' : '');
    statusWrap.style.display = msg ? 'flex' : 'none';
    if (msg && autoClearMs > 0) {
      activeScannerStatusTimer = setTimeout(function () {
        activeScannerStatusTimer = null;
        if (mySession === activeScannerSessionId) {
          statusWrap.style.display = 'none';
        }
      }, autoClearMs);
    }
  }

  var toolbar = document.createElement('div');
  toolbar.className = 'agy-remote-scanner-toolbar';

  var torchBtn = document.createElement('button');
  torchBtn.type = 'button';
  torchBtn.className = 'agy-remote-scanner-icon-btn';
  torchBtn.disabled = true;
  torchBtn.setAttribute('data-testid', 'agy-remote-scanner-torch-btn');
  torchBtn.setAttribute('aria-label', 'Toggle flashlight');
  torchBtn.title = 'Flashlight';
  var torchIconOff = buildScannerSvgIcon('torch-off');
  var torchIconOn = buildScannerSvgIcon('torch-on');
  torchBtn.appendChild(torchIconOff);
  toolbar.appendChild(torchBtn);

  var videoTrack = null;
  var torchSupported = false;
  function updateTorchButton() {
    torchBtn.disabled = !torchSupported;
    while (torchBtn.firstChild) torchBtn.removeChild(torchBtn.firstChild);
    torchBtn.appendChild(activeScannerTorchOn ? torchIconOn : torchIconOff);
    torchBtn.className = 'agy-remote-scanner-icon-btn' + (activeScannerTorchOn ? ' agy-remote-scanner-icon-btn-active' : '');
  }
  torchBtn.addEventListener('click', function () {
    if (!torchSupported || !videoTrack || typeof videoTrack.applyConstraints !== 'function') return;
    var next = !activeScannerTorchOn;
    activeScannerTorchOn = next;
    updateTorchButton();
    try {
      videoTrack.applyConstraints({ advanced: [{ torch: next }] }).catch(function () {
        activeScannerTorchOn = !next;
        updateTorchButton();
        showScannerStatus('Flashlight unavailable on this camera.', true, 2200);
      });
    } catch (_) {
      activeScannerTorchOn = false;
      updateTorchButton();
    }
  });

  var galleryBtn = document.createElement('button');
  galleryBtn.type = 'button';
  galleryBtn.className = 'agy-remote-scanner-icon-btn';
  galleryBtn.setAttribute('data-testid', 'agy-remote-scanner-gallery-btn');
  galleryBtn.setAttribute('aria-label', 'Scan QR from image');
  galleryBtn.title = 'QR Image';
  galleryBtn.appendChild(buildScannerSvgIcon('gallery'));
  toolbar.appendChild(galleryBtn);

  var closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-remote-scanner-icon-btn';
  closeBtn.setAttribute('data-testid', 'agy-remote-scanner-close-btn');
  closeBtn.setAttribute('aria-label', 'Close scanner');
  closeBtn.title = 'Close scanner';
  closeBtn.appendChild(buildScannerSvgIcon('close'));
  toolbar.appendChild(closeBtn);

  overlay.appendChild(toolbar);

  galleryBtn.addEventListener('click', function () {
    fileInput.value = '';
    fileInput.click();
  });
  closeBtn.addEventListener('click', function () {
    closeFullscreenQrScanner();
  });
  fileInput.addEventListener('change', function () {
    var f = fileInput.files && fileInput.files[0];
    if (!f) return;
    showScannerStatus('Decoding QR from image...', false, 0);
    scanQrFromImageFile(f).then(function (val) {
      if (mySession !== activeScannerSessionId) return;
      if (!val) {
        showScannerStatus('No QR code detected in selected image.', true, 3500);
        return;
      }
      var handled = typeof cb.onQrDecoded === 'function' ? cb.onQrDecoded(val, showScannerStatus) : false;
      if (!handled) {
        showScannerStatus('QR image does not contain a valid Desktop pairing link.', true, 3500);
      }
    }).catch(function (err) {
      if (mySession !== activeScannerSessionId) return;
      showScannerStatus(err && err.message ? err.message : 'Failed to decode QR image.', true, 3500);
    });
  });

  activeScannerKeyHandler = function (ev) {
    if (ev && (ev.key === 'Escape' || ev.key === 'Esc')) {
      if (ev.preventDefault) ev.preventDefault();
      closeFullscreenQrScanner();
    }
  };
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('keydown', activeScannerKeyHandler);
  }

  activeScannerOverlay = overlay;
  document.body.appendChild(overlay);

  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    showScannerStatus('Camera API unavailable. Tap the gallery icon to pick a QR image or paste a link.', true, 0);
    return;
  }

  navigator.mediaDevices.getUserMedia({
    video: { facingMode: { ideal: 'environment' } },
    audio: false
  }).then(function (stream) {
    if (mySession !== activeScannerSessionId || !document.body || !document.body.contains(overlay)) {
      try { stream.getTracks().forEach(function (t) { t.stop(); }); } catch (_) {}
      return;
    }
    activeStream = stream;
    video.srcObject = stream;
    try { video.play().catch(function () {}); } catch (_) {}

    try {
      var tracks = stream.getVideoTracks ? stream.getVideoTracks() : [];
      videoTrack = tracks && tracks.length ? tracks[0] : null;
      if (videoTrack && typeof videoTrack.getCapabilities === 'function' && typeof videoTrack.applyConstraints === 'function') {
        var caps = videoTrack.getCapabilities() || {};
        torchSupported = Boolean(caps.torch);
      }
    } catch (_) {
      torchSupported = false;
    }
    updateTorchButton();

    var detector = createQrDetector();
    if (!detector) {
      showScannerStatus('Camera active, but BarcodeDetector is unavailable on this WebView. Tap the gallery icon to pick an image or update Android System WebView.', true, 0);
      return;
    }

    var lastInvalidQr = '';
    var lastInvalidAt = 0;
    var tick = function () {
      if (mySession !== activeScannerSessionId || !activeStream || !document.body || !document.body.contains(overlay)) return;
      if (video.readyState >= 2) {
        detectQrFromSource(detector, video).then(function (val) {
          if (mySession !== activeScannerSessionId || !activeStream || !document.body || !document.body.contains(overlay)) return;
          if (val) {
            var handled = typeof cb.onQrDecoded === 'function' ? cb.onQrDecoded(val, showScannerStatus) : false;
            if (handled) return;
            var now = Date.now();
            if (val !== lastInvalidQr || (now - lastInvalidAt) > 1500) {
              lastInvalidQr = val;
              lastInvalidAt = now;
              showScannerStatus('Scanned QR is not a valid Desktop pairing link.', true, 1800);
            }
          }
          scanTimer = setTimeout(tick, 140);
        }).catch(function () {
          if (mySession !== activeScannerSessionId || !activeStream || !document.body || !document.body.contains(overlay)) return;
          scanTimer = setTimeout(tick, 140);
        });
      } else {
        scanTimer = setTimeout(tick, 140);
      }
    };
    scanTimer = setTimeout(tick, 200);
  }).catch(function (err) {
    if (mySession !== activeScannerSessionId) return;
    var msg = err && err.message ? err.message : 'error';
    showScannerStatus('Camera permission denied or unavailable: ' + msg + '. Tap the gallery icon to pick a QR image.', true, 0);
  });
}

function closeRemoteModal() {
  var el = document.querySelector('.agy-remote-backdrop');
  var hadScanner = closeFullscreenQrScanner();
  if (!el && !activeRemoteSwipeCtrl && !hadScanner) {
    return false;
  }
  activeRemoteSessionId++;
  stopQrScanner();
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

function isNativeRemoteSheetSupported() {
  try {
    if (typeof window === 'undefined') return false;
    if (window.__AG_DESKTOP_PLATFORM__ === 'windows') return false;
    if (typeof document !== 'undefined' && document.documentElement &&
        document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows') {
      return false;
    }
    if (isRemoteWorkspace()) return false;
    var a = window.Android;
    if (!a || typeof a.openNativeSheet !== 'function') return false;
    if (typeof a.isNativeSheetsSupported === 'function' && !a.isNativeSheetsSupported()) {
      return false;
    }
    return Boolean(window.__AG_NATIVE_BRIDGE_TOKEN__);
  } catch (_) {
    return false;
  }
}

function tryOpenNativeRemoteSheet() {
  if (!isNativeRemoteSheetSupported()) return false;
  try {
    var a = window.Android;
    var tok = window.__AG_NATIVE_BRIDGE_TOKEN__ || '';
    return Boolean(a && tok && a.openNativeSheet(tok, 'remote_desktop'));
  } catch (_) {
    return false;
  }
}

function openRemoteModal(autoStartScanner, opts) {
  if (!autoStartScanner && !(opts && opts.embedded) && !(opts && opts.forceJs)) {
    if (tryOpenNativeRemoteSheet()) {
      return true;
    }
  }
  return mountRemoteUi(Boolean(autoStartScanner), opts);
}

// Direct JS-sheet entry point used by NativeRemoteSheet for WebView BarcodeDetector
// QR image picking without auto-starting the live camera.
if (typeof window !== 'undefined') {
  window.__agOpenRemoteJsModal = function (autoStartScanner, opts) {
    var nextOpts = {};
    if (opts && typeof opts === 'object') {
      for (var k in opts) {
        if (Object.prototype.hasOwnProperty.call(opts, k)) nextOpts[k] = opts[k];
      }
    }
    nextOpts.forceJs = true;
    return mountRemoteUi(Boolean(autoStartScanner), nextOpts);
  };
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
  var pendingAutoStartScanner = !!autoStartScanner;
  var connectingUuid = '';
  var connectError = '';
  var manualUrlDraft = '';
  var discoveryState = {
    loading: true,
    authRequired: false,
    byokOnly: false,
    cloudAuthRequired: false,
    error: '',
    instances: []
  };

  var pendingScrollToPair = Boolean(opts && opts.scrollToPair);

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
    discoveryState.byokOnly = false;
    discoveryState.cloudAuthRequired = false;
    render();
    fetchOnlineDesktopInstances().then(function (res) {
      if (!isSessionAlive()) return;
      discoveryState.loading = false;
      discoveryState.byokOnly = !!(res && res.byokOnly);
      discoveryState.cloudAuthRequired = !!(res && (res.cloudAuthRequired || res.authRequired));
      discoveryState.authRequired = !!(res && res.authRequired && !res.byokOnly);
      discoveryState.error = (res && !res.ok && !res.authRequired && !res.byokOnly) ? (res.error || 'Failed to load Desktops') : '';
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

  function renderDesktopByokSection(parentEl) {
    if (!parentEl) return;
    if (!isRemoteWorkspace() || typeof window === 'undefined' || typeof window.__agOpenAiModelsModal !== 'function') {
      return;
    }

    var wrap = document.createElement('div');
    wrap.className = 'agy-remote-byok-wrap';
    wrap.setAttribute('data-testid', 'agy-remote-desktop-byok-section');

    var deskHdr = document.createElement('div');
    deskHdr.className = 'agy-remote-section-hdr';
    var deskTitle = document.createElement('span');
    deskTitle.textContent = 'Desktop API Keys (BYOK)';
    deskHdr.appendChild(deskTitle);
    wrap.appendChild(deskHdr);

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
    wrap.appendChild(deskCard);
    parentEl.appendChild(wrap);
  }

  var onConnectResultHandler = function (res) {
    if (!isSessionAlive()) return;
    connectingUuid = '';
    if (res && res.ok) {
      cfg = loadRemoteConfig();
      dismissIfModal();
      if (isEmbedded && isSessionAlive()) render();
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

    // 1b. Desktop API Keys (BYOK) configured directly on Paragrav Desktop
    renderDesktopByokSection(body);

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
      loadHint.textContent = 'Checking available Desktop Paragrav hosts...';
      body.appendChild(loadHint);
    } else {
      if (discoveryState.byokOnly || discoveryState.cloudAuthRequired) {
        var byokBox = document.createElement('div');
        byokBox.className = 'agy-remote-info-notice';
        byokBox.textContent = 'BYOK-Only / Without Account mode: Pair any Desktop without a Google account by scanning or pasting its Direct / LAN Pairing Link below (Desktop -> Settings -> Remote -> Direct / LAN Remote Control).';
        body.appendChild(byokBox);
      } else if (discoveryState.authRequired) {
        var authBox = document.createElement('div');
        authBox.className = 'agy-remote-auth-notice';
        authBox.textContent = 'Sign in with a Google account for Cloud Relay auto-discovery, or pair directly without an account using a Direct / LAN Pairing Link below.';
        body.appendChild(authBox);
      }
      if (discoveryState.error) {
        var errEl = document.createElement('div');
        errEl.className = 'agy-remote-error-box';
        errEl.textContent = discoveryState.error;
        body.appendChild(errEl);
      }
      if (discoveryState.instances.length === 0 && !discoveryState.error) {
        var emptyOnline = document.createElement('div');
        emptyOnline.className = 'agy-remote-hint';
        emptyOnline.textContent = (discoveryState.byokOnly || discoveryState.cloudAuthRequired)
          ? 'No saved Direct Desktops online yet. Enable Direct / LAN Remote Control on Desktop Paragrav and scan its QR code or paste the link below.'
          : 'No Desktop instances online. Enable Remote Control (Cloud WebRTC or Direct / LAN) on Desktop Paragrav, then tap Refresh.';
        body.appendChild(emptyOnline);
      } else if (discoveryState.instances.length > 0) {
        discoveryState.instances.forEach(function (inst) {
          var isOffline = inst.status === 'offline';
          var isDirectInst = inst.mode === 'direct' || /^direct-[0-9a-f]{12}$/.test(inst.uuid || '');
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

          var pills = document.createElement('div');
          pills.className = 'agy-remote-row';
          pills.style.flexWrap = 'nowrap';
          pills.style.flexShrink = '0';
          if (isDirectInst) {
            var modePill = document.createElement('span');
            modePill.className = 'agy-remote-pill agy-remote-pill-syncing';
            modePill.textContent = 'Direct';
            pills.appendChild(modePill);
          }
          pills.appendChild(buildStatusPill(inst.status));
          topLine.appendChild(pills);

          var bottomLine = document.createElement('div');
          bottomLine.className = 'agy-remote-card-bottom';
          var sub = document.createElement('span');
          sub.className = 'agy-remote-card-id';
          if (isDirectInst) {
            var directSub = inst.url || inst.uuid.slice(0, 14);
            if (inst.tokenExpired) directSub += ' · Token rotated (re-scan QR)';
            else if (inst.authMode === 'byok_only') directSub += ' · BYOK-Only';
            sub.textContent = directSub;
          } else {
            sub.textContent = inst.version ? ('Paragrav v' + inst.version) : inst.uuid.slice(0, 12);
          }
          sub.title = sub.textContent;

          var goBtn = document.createElement('button');
          goBtn.type = 'button';
          goBtn.className = 'agy-remote-btn' + (isOffline || isActive ? '' : ' agy-remote-btn-primary');
          if (isConnecting) {
            goBtn.textContent = 'Connecting...';
            goBtn.disabled = true;
          } else if (isOffline) {
            goBtn.textContent = inst.tokenExpired ? 'Re-pair' : 'Offline';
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

    function triggerScannerOpen() {
      openFullscreenQrScanner({
        onQrDecoded: function (val) {
          return handleScannedText(val, function (msg) { showStatus(msg, true); });
        }
      });
    }

    function handleScannedText(raw, onError) {
      var parsed = parseRemoteQrPayload(raw);
      if (!parsed || (!parsed.instanceId && !(parsed.mode === 'direct' && parsed.url))) {
        var invalidMsg = 'QR / input does not contain a valid Direct Pairing Link, Remote Control URL, or Desktop ID: ' + String(raw).slice(0, 80);
        if (typeof onError === 'function') {
          onError(invalidMsg);
        } else {
          showStatus(invalidMsg, true);
        }
        return false;
      }
      closeFullscreenQrScanner();
      cfg = saveRemoteDesktop(parsed);
      if (parsed.mode === 'direct' && parsed.url) {
        var savedDirectId = '';
        if (cfg && Array.isArray(cfg.desktops) && cfg.desktops.length > 0) {
          savedDirectId = cfg.desktops[0].instanceId || cfg.desktops[0].uuid || '';
        }
        startConnect(parsed.url, parsed.name, savedDirectId || parsed.url);
      } else {
        startConnect(parsed.instanceId, parsed.name, parsed.instanceId);
      }
      return true;
    }

    var showLegacyQrImageFallback = !isEmbedded && Boolean(opts && opts.forceJs && opts.scrollToPair && !autoStartScanner);

    var actRow = document.createElement('div');
    actRow.className = showLegacyQrImageFallback ? 'agy-remote-pair-grid' : 'agy-remote-pair-single';

    var scanBtn = document.createElement('button');
    scanBtn.type = 'button';
    scanBtn.className = 'agy-remote-btn agy-remote-btn-primary';
    scanBtn.textContent = 'Scan QR';
    scanBtn.addEventListener('click', function () {
      triggerScannerOpen();
    });
    actRow.appendChild(scanBtn);

    if (showLegacyQrImageFallback) {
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
      body.appendChild(fileInput);
    }
    body.appendChild(actRow);

    body.appendChild(statusEl);

    var manualRow = document.createElement('div');
    manualRow.className = 'agy-remote-manual-row';
    var urlInput = document.createElement('input');
    urlInput.type = 'text';
    urlInput.className = 'agy-remote-input';
    urlInput.placeholder = 'Direct Pairing Link, Remote URL, or Desktop ID';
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

    var pairHint = document.createElement('div');
    pairHint.className = 'agy-remote-hint';
    pairHint.textContent = 'Works without a Google account using Direct / LAN / Tunnel links (?remote_token=...) or with a Google account via Cloud Relay links.';
    body.appendChild(pairHint);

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
        var isDirectSaved = item.mode === 'direct' || /^direct-[0-9a-f]{12}$/.test(itemUuid);
        var live = itemUuid ? liveByUuid[itemUuid] : null;
        var discoveryDone = isDirectSaved
          ? (!discoveryState.loading && !discoveryState.error)
          : (!discoveryState.loading && !discoveryState.authRequired && !discoveryState.cloudAuthRequired && !discoveryState.error);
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

        var savedPills = document.createElement('div');
        savedPills.className = 'agy-remote-row';
        savedPills.style.flexWrap = 'nowrap';
        savedPills.style.flexShrink = '0';
        if (isDirectSaved) {
          var directPill = document.createElement('span');
          directPill.className = 'agy-remote-pill agy-remote-pill-syncing';
          directPill.textContent = 'Direct';
          savedPills.appendChild(directPill);
        }
        if (resolvedStatus !== 'unknown') {
          savedPills.appendChild(buildStatusPill(resolvedStatus));
        }
        if (savedPills.childNodes.length > 0) {
          topLine.appendChild(savedPills);
        }

        var bottomLine = document.createElement('div');
        bottomLine.className = 'agy-remote-card-bottom';
        var uTxt = document.createElement('span');
        uTxt.className = 'agy-remote-card-id';
        if (isDirectSaved) {
          var displayUrl = item.url || itemUuid || '';
          if (live && live.tokenExpired) displayUrl += ' · Re-scan QR';
          else if (item.hasToken === false) displayUrl += ' · Token missing';
          uTxt.textContent = displayUrl;
        } else {
          uTxt.textContent = itemUuid || item.url || '';
        }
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

    if (pendingScrollToPair) {
      pendingScrollToPair = false;
      try {
        if (typeof pairHdr.scrollIntoView === 'function') {
          pairHdr.scrollIntoView({ block: 'start' });
        }
      } catch (_) {}
    } else if (prevScrollTop > 0 && scrollHost) {
      scrollHost.scrollTop = prevScrollTop;
    }
    if (pendingAutoStartScanner) {
      pendingAutoStartScanner = false;
      triggerScannerOpen();
    }
  }

  function disposeEmbedded() {
    if (disposed) return;
    disposed = true;
    closeFullscreenQrScanner();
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

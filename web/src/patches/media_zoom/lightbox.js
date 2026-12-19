/**
 * patches/media_zoom/lightbox.js - Standalone theme-aware lightbox for inline
 * images & inline SVG diagrams that don't already open upstream media-modal.
 */

var activeInlineLightbox = null;

function createInlineIconSvg(doc, kind) {
  var svgNS = 'http://www.w3.org/2000/svg';
  var svg = typeof doc.createElementNS === 'function'
    ? doc.createElementNS(svgNS, 'svg')
    : doc.createElement('svg');
  svg.setAttribute('width', '18');
  svg.setAttribute('height', '18');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');

  var path = typeof doc.createElementNS === 'function'
    ? doc.createElementNS(svgNS, 'path')
    : doc.createElement('path');

  if (kind === 'close') {
    path.setAttribute('d', 'M18 6 6 18M6 6l12 12');
  } else if (kind === 'download') {
    path.setAttribute('d', 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3');
  } else if (kind === 'copy') {
    path.setAttribute('d', 'M8 4H6a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2v-2M10 4h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-8a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z');
  } else if (kind === 'check') {
    path.setAttribute('d', 'M20 6 9 17l-5-5');
  }
  svg.appendChild(path);
  return svg;
}

function downloadInlineMedia(doc, src, filename) {
  if (!doc || !isSafeMediaSrc(src)) return false;
  var safeSrc = String(src).trim();
  try {
    var a = doc.createElement('a');
    a.href = safeSrc;
    a.download = filename || 'image';
    a.rel = 'noopener noreferrer';
    a.style.display = 'none';
    (doc.body || doc.documentElement).appendChild(a);
    a.click();
    setTimeout(function () {
      try { if (a.parentNode) a.parentNode.removeChild(a); } catch (_) {}
    }, 100);
    return true;
  } catch (_) {
    return false;
  }
}

function copyInlineMediaToClipboard(src, onDone) {
  if (!isSafeMediaSrc(src)) {
    if (onDone) onDone(false);
    return;
  }
  var safeSrc = String(src).trim();
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.write === 'function' && typeof ClipboardItem === 'function') {
      fetch(safeSrc).then(function (r) { return r.blob(); }).then(function (blob) {
        var mime = blob.type && blob.type.indexOf('image/png') === 0 ? 'image/png' : null;
        if (mime) {
          return navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]).then(function () {
            if (onDone) onDone(true);
          });
        }
        if (typeof navigator.clipboard.writeText === 'function') {
          return navigator.clipboard.writeText(safeSrc).then(function () {
            if (onDone) onDone(true);
          });
        }
        if (onDone) onDone(false);
      }).catch(function () {
        if (onDone) onDone(false);
      });
      return;
    }
    if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(safeSrc).then(function () {
        if (onDone) onDone(true);
      }).catch(function () {
        if (onDone) onDone(false);
      });
      return;
    }
  } catch (_) {}
  if (onDone) onDone(false);
}

function closeInlineLightbox() {
  if (!activeInlineLightbox) return false;
  var instance = activeInlineLightbox;
  activeInlineLightbox = null;
  try { instance.destroy(); } catch (_) {}
  return true;
}

function isInlineLightboxOpen() {
  if (!activeInlineLightbox) return false;
  if (activeInlineLightbox.overlay && activeInlineLightbox.overlay.isConnected === false) {
    closeInlineLightbox();
    return false;
  }
  return true;
}

function getInlineLightboxState() {
  if (!isInlineLightboxOpen() || !activeInlineLightbox) return null;
  return typeof activeInlineLightbox.getGalleryState === 'function'
    ? activeInlineLightbox.getGalleryState()
    : null;
}

function openInlineLightbox(mediaInfo, docOverride, galleryOpts) {
  var doc = docOverride || (typeof document !== 'undefined' ? document : null);
  if (!doc || !mediaInfo) return false;

  var normalized = normalizeGalleryInput(mediaInfo, galleryOpts);
  if (!normalized.items.length) return false;

  var galleryItems = normalized.items;
  var galleryIndex = normalized.index;
  function getActiveItem() {
    return galleryItems[galleryIndex] || galleryItems[0];
  }
  var initialItem = getActiveItem();

  ensureMediaZoomStyles(doc);
  closeInlineLightbox();

  var overlay = doc.createElement('div');
  overlay.id = MZ_OVERLAY_ID;
  overlay.className = 'agy-mz-overlay';
  overlay.setAttribute('role', 'dialog');
  overlay.setAttribute('aria-modal', 'true');
  overlay.setAttribute('aria-label', initialItem.alt || 'Image preview');
  overlay.setAttribute('data-testid', 'agy-media-zoom-lightbox');
  overlay.setAttribute('data-state', 'open');
  overlay.setAttribute('data-open', '');
  overlay.tabIndex = -1;

  // Header with optional gallery counter (left) + Copy, Download, Close buttons (right)
  var header = doc.createElement('div');
  header.className = 'agy-mz-header';
  header.setAttribute('data-testid', 'agy-mz-lightbox-header');

  var copyBtn = doc.createElement('button');
  copyBtn.type = 'button';
  copyBtn.className = 'agy-mz-icon-btn';
  copyBtn.setAttribute('aria-label', 'Copy image');
  copyBtn.setAttribute('data-testid', 'agy-mz-lightbox-copy');
  copyBtn.title = 'Copy';
  copyBtn.appendChild(createInlineIconSvg(doc, 'copy'));

  var downloadBtn = doc.createElement('button');
  downloadBtn.type = 'button';
  downloadBtn.className = 'agy-mz-icon-btn';
  downloadBtn.setAttribute('aria-label', 'Download image');
  downloadBtn.setAttribute('data-testid', 'agy-mz-lightbox-download');
  downloadBtn.title = 'Download';
  downloadBtn.appendChild(createInlineIconSvg(doc, 'download'));

  var closeBtn = doc.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-mz-icon-btn';
  closeBtn.setAttribute('aria-label', 'Close (Esc)');
  closeBtn.setAttribute('data-testid', 'agy-mz-lightbox-close');
  closeBtn.title = 'Close (Esc)';
  closeBtn.appendChild(createInlineIconSvg(doc, 'close'));

  header.appendChild(copyBtn);
  header.appendChild(downloadBtn);
  header.appendChild(closeBtn);

  // Stage + transform layer + image
  var stage = doc.createElement('div');
  stage.className = 'agy-mz-stage';
  stage.setAttribute('data-testid', 'agy-mz-lightbox-stage');

  var transformLayer = doc.createElement('div');
  transformLayer.className = 'agy-mz-transform-layer';

  var img = doc.createElement('img');
  img.src = initialItem.src;
  img.alt = initialItem.alt || 'Image preview';
  img.draggable = false;
  img.className = initialItem.isSvg ? 'agy-mz-media-img agy-mz-svg-surface' : 'agy-mz-media-img';
  img.setAttribute('data-testid', 'agy-mz-lightbox-image');
  if (initialItem.bg) {
    img.style.backgroundColor = initialItem.bg;
  }

  transformLayer.appendChild(img);
  stage.appendChild(transformLayer);

  var backdrop = doc.createElement('div');
  backdrop.className = 'agy-mz-backdrop';
  backdrop.setAttribute('aria-hidden', 'true');

  var footer = doc.createElement('div');
  footer.className = 'agy-mz-footer';
  footer.setAttribute('data-testid', 'agy-mz-lightbox-footer');

  overlay.appendChild(backdrop);
  overlay.appendChild(header);
  overlay.appendChild(stage);
  overlay.appendChild(footer);

  var host = doc.body || doc.documentElement;
  if (!host) return false;
  host.appendChild(overlay);

  var toolbar = null;
  var galleryControls = null;
  var controller = null;

  var chromeEls = [header, footer];
  if (galleryItems.length > 1) {
    galleryControls = buildGalleryControls({
      doc: doc,
      stageHost: stage,
      counterHost: header,
      counterInStage: false,
      onNavigate: function (dir) {
        if (controller) controller.slideNavigate(dir, 0, 0);
      }
    });
    galleryControls.sync(galleryIndex, galleryItems.length);
    for (var ci = 0; ci < galleryControls.chromeEls.length; ci++) {
      chromeEls.push(galleryControls.chromeEls[ci]);
    }
  }

  function applyGalleryItem(nextIdx) {
    if (nextIdx < 0 || nextIdx >= galleryItems.length) return false;
    galleryIndex = nextIdx;
    var item = getActiveItem();
    img.src = item.src;
    img.alt = item.alt || 'Image preview';
    img.className = item.isSvg ? 'agy-mz-media-img agy-mz-svg-surface' : 'agy-mz-media-img';
    img.style.backgroundColor = item.bg || '';
    overlay.setAttribute('aria-label', item.alt || 'Image preview');
    if (galleryControls) {
      galleryControls.sync(galleryIndex, galleryItems.length);
    }
    return true;
  }

  controller = createZoomController({
    stage: stage,
    transformEl: transformLayer,
    contentEl: img,
    keyScopeEl: overlay,
    keyTargetCheck: function () {
      return isInlineLightboxOpen() && activeInlineLightbox && activeInlineLightbox.overlay === overlay;
    },
    contextMenuScopeEl: overlay,
    backdropEl: backdrop,
    chromeEls: chromeEls,
    wheelZoomWithoutCtrl: true,
    hasGallery: function () {
      return galleryItems.length > 1;
    },
    canSlidePrev: function () {
      return galleryIndex > 0;
    },
    canSlideNext: function () {
      return galleryIndex < galleryItems.length - 1;
    },
    onSlideNavigate: function (dir) {
      return applyGalleryItem(galleryIndex + dir);
    },
    onBackdropTap: function () {
      closeInlineLightbox();
    },
    onDragDismiss: function () {
      closeInlineLightbox();
    },
    onStateChange: function (st) {
      if (toolbar) toolbar.sync(st);
    }
  });

  toolbar = buildZoomToolbar(controller, { doc: doc, variant: 'pill' });
  footer.appendChild(toolbar.el);

  var copyFeedbackTimer = 0;
  var onCopyClick = function (ev) {
    ev.stopPropagation();
    triggerMzHaptic('tap');
    var cur = getActiveItem();
    copyInlineMediaToClipboard(cur.src, function (ok) {
      if (!ok || !copyBtn.isConnected) return;
      copyBtn.textContent = '';
      copyBtn.appendChild(createInlineIconSvg(doc, 'check'));
      if (copyFeedbackTimer) clearTimeout(copyFeedbackTimer);
      copyFeedbackTimer = setTimeout(function () {
        copyFeedbackTimer = 0;
        if (!copyBtn.isConnected) return;
        copyBtn.textContent = '';
        copyBtn.appendChild(createInlineIconSvg(doc, 'copy'));
      }, 1500);
    });
  };
  var onDownloadClick = function (ev) {
    ev.stopPropagation();
    triggerMzHaptic('tap');
    var cur = getActiveItem();
    downloadInlineMedia(doc, cur.src, cur.filename || 'image');
  };
  var onCloseClick = function (ev) {
    ev.stopPropagation();
    triggerMzHaptic('tap');
    closeInlineLightbox();
  };
  var onHeaderClick = function (ev) {
    if (ev.target === header) closeInlineLightbox();
  };
  var onFooterClick = function (ev) {
    if (ev.target === footer && mzIsAtFit(controller.getState())) {
      closeInlineLightbox();
    }
  };
  var onOverlayTouchBubble = function (ev) {
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
  };
  var onKeyDown = function (ev) {
    if (ev && ev.__agyMzInternalDismiss) return;
    if (ev.key === 'Escape') {
      ev.preventDefault();
      ev.stopPropagation();
      closeInlineLightbox();
    }
  };

  copyBtn.addEventListener('click', onCopyClick);
  downloadBtn.addEventListener('click', onDownloadClick);
  closeBtn.addEventListener('click', onCloseClick);
  header.addEventListener('click', onHeaderClick);
  footer.addEventListener('click', onFooterClick);
  overlay.addEventListener('touchstart', onOverlayTouchBubble, { passive: true });
  overlay.addEventListener('touchmove', onOverlayTouchBubble, { passive: true });
  overlay.addEventListener('touchend', onOverlayTouchBubble, { passive: true });
  doc.addEventListener('keydown', onKeyDown, true);

  try {
    if (typeof overlay.focus === 'function') overlay.focus({ preventScroll: true });
  } catch (_) {}

  activeInlineLightbox = {
    overlay: overlay,
    controller: controller,
    toolbar: toolbar,
    galleryControls: galleryControls,
    getGalleryState: function () {
      var cur = getActiveItem();
      return {
        index: galleryIndex,
        count: galleryItems.length,
        src: cur ? cur.src : '',
        alt: cur ? cur.alt : ''
      };
    },
    destroy: function () {
      if (copyFeedbackTimer) {
        clearTimeout(copyFeedbackTimer);
        copyFeedbackTimer = 0;
      }
      try {
        copyBtn.removeEventListener('click', onCopyClick);
        downloadBtn.removeEventListener('click', onDownloadClick);
        closeBtn.removeEventListener('click', onCloseClick);
        header.removeEventListener('click', onHeaderClick);
        footer.removeEventListener('click', onFooterClick);
        overlay.removeEventListener('touchstart', onOverlayTouchBubble);
        overlay.removeEventListener('touchmove', onOverlayTouchBubble);
        overlay.removeEventListener('touchend', onOverlayTouchBubble);
        doc.removeEventListener('keydown', onKeyDown, true);
      } catch (_) {}
      try { if (galleryControls) galleryControls.destroy(); } catch (_) {}
      try { toolbar.destroy(); } catch (_) {}
      try { controller.destroy(); } catch (_) {}
      try {
        if (overlay.parentNode) overlay.parentNode.removeChild(overlay);
      } catch (_) {}
    }
  };

  return true;
}

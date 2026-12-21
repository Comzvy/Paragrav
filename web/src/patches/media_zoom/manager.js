/**
 * patches/media_zoom/manager.js - Lifecycle coordinator for:
 *   1. Enhancing upstream [data-testid="media-modal"] image & Mermaid lightboxes
 *   2. Enhancing upstream [data-testid="zoomable-media-viewport"] image file tabs
 *   3. Tap-to-inspect inline images & inline SVG diagrams (with strict UI filter)
 *   4. Android hardware Back dismissal hook (__agHandleAndroidBack)
 */

var mzInstalled = false;
var mzStageEntries = [];
var mzViewportEntries = [];
var mzObserver = null;
var mzSchedulerUnsub = null;
var mzScanTimer = 0;
var mzScanBurstStart = 0;
var MZ_SCAN_DEBOUNCE_MS = 32;
var MZ_SCAN_MAX_WAIT_MS = 150;
var mzBackHookInstalled = false;
var mzInlineTouchStart = null;
var mzLastModalTrigger = null;
var mzSyntheticTriggerDepth = 0;
var mzInlineCleanups = [];

var MZ_OBSERVER_MEDIA_SELECTOR = MZ_MODAL_SELECTOR + ', ' + MZ_VIEWPORT_SELECTOR + ', ' + MZ_VIEWPORT_CONTENT_SELECTOR;
var MZ_STREAMING_TARGET_SELECTOR = [
  '[data-testid="agent-response"]',
  '[data-testid="agent-message-bubble"]',
  '[data-testid="chat-container"]',
  '[data-testid="chat-messages"]',
  '[data-testid="message-list"]',
  '[data-testid="chat-message"]',
  '[data-testid="assistant-message"]',
  '[data-testid="conversation-list-sidebar"]',
  '[data-testid="bottom-terminal-panel"]',
  '[data-streaming="true"]',
  '.prose',
  '.xterm',
  '.monaco-editor'
].join(', ');

function findStageEntry(stage) {
  for (var i = 0; i < mzStageEntries.length; i++) {
    if (mzStageEntries[i].stage === stage) return mzStageEntries[i];
  }
  return null;
}

function findViewportEntry(viewport) {
  for (var i = 0; i < mzViewportEntries.length; i++) {
    if (mzViewportEntries[i].viewport === viewport) return mzViewportEntries[i];
  }
  return null;
}

function pruneDisconnectedEntries() {
  for (var i = mzStageEntries.length - 1; i >= 0; i--) {
    var e = mzStageEntries[i];
    if (!e.stage || e.stage.isConnected === false || (e.modal && e.modal.hasAttribute && e.modal.hasAttribute('data-closed'))) {
      mzStageEntries.splice(i, 1);
      try { e.destroy(); } catch (_) {}
    }
  }
  for (var j = mzViewportEntries.length - 1; j >= 0; j--) {
    var v = mzViewportEntries[j];
    if (!v.viewport || v.viewport.isConnected === false ||
        !v.stage || v.stage.isConnected === false ||
        !v.contentEl || v.contentEl.isConnected === false) {
      mzViewportEntries.splice(j, 1);
      try { v.destroy(); } catch (_) {}
    }
  }
}

function enhanceMediaModal(modalEl) {
  if (!modalEl || typeof modalEl.querySelector !== 'function') return null;
  if (modalEl.hasAttribute && modalEl.hasAttribute('data-closed')) return null;

  var stage = modalEl.querySelector(MZ_STAGE_SELECTOR);
  var img = stage ? stage.querySelector(MZ_MODAL_IMAGE_SELECTOR) : null;
  if (!stage || !img) return null;

  var existing = findStageEntry(stage);
  if (existing) return existing;

  var transformEl = stage.firstElementChild;
  if (!transformEl) return null;

  var doc = modalEl.ownerDocument || document;
  ensureMediaZoomStyles(doc);

  if (modalEl.classList) modalEl.classList.add('agy-mz-enhanced');

  var upstreamControls = modalEl.querySelector('[data-testid="media-modal-zoom-controls"]');
  var footerSlot = upstreamControls && upstreamControls.parentElement ? upstreamControls.parentElement : null;
  if (footerSlot && footerSlot.classList) {
    footerSlot.classList.add('agy-mz-footer-slot');
  }

  var modalHeader = modalEl.querySelector('[data-testid="media-modal-header"]');
  var modalChrome = [];
  if (modalHeader) modalChrome.push(modalHeader);
  if (footerSlot) modalChrome.push(footerSlot);
  var upstreamPrevBtn = modalEl.querySelector(MZ_MODAL_PREV_SELECTOR);
  var upstreamNextBtn = modalEl.querySelector(MZ_MODAL_NEXT_SELECTOR);
  if (upstreamPrevBtn) modalChrome.push(upstreamPrevBtn);
  if (upstreamNextBtn) modalChrome.push(upstreamNextBtn);
  var modalBackdrop = modalEl.previousElementSibling &&
    modalEl.previousElementSibling.nodeType === 1 &&
    (modalEl.previousElementSibling.hasAttribute('data-backdrop') ||
      (typeof modalEl.previousElementSibling.className === 'string' &&
       modalEl.previousElementSibling.className.indexOf('inset-0') !== -1))
    ? modalEl.previousElementSibling
    : null;

  function getUpstreamNavBtn(sel) {
    try {
      var btn = modalEl.querySelector(sel);
      if (!btn || btn.disabled || btn.hidden) return null;
      if (btn.getAttribute && btn.getAttribute('aria-disabled') === 'true') return null;
      return btn;
    } catch (_) {
      return null;
    }
  }

  var hasUpstreamNav = Boolean(upstreamPrevBtn || upstreamNextBtn);
  var initialSrc = String((img.getAttribute ? img.getAttribute('src') : img.src) || img.currentSrc || '').trim();
  var injectedGallery = null;
  if (!hasUpstreamNav) {
    var candidateGallery = null;
    var isThumbnailBacked = false;
    if (mzLastModalTrigger &&
        (nowMs() - mzLastModalTrigger.time) <= MZ_GALLERY_TRIGGER_MAX_AGE_MS &&
        mzLastModalTrigger.gallery &&
        mzLastModalTrigger.gallery.items.length > 1) {
      var g = mzLastModalTrigger.gallery;
      var clickedItem = g.items[g.index];
      var clickedThumb = clickedItem ? (clickedItem.thumbSrc || clickedItem.src) : '';
      if (clickedItem && (clickedItem.src === initialSrc || (clickedItem.resolvedSrc && clickedItem.resolvedSrc === initialSrc))) {
        candidateGallery = g;
        if (clickedThumb && initialSrc && clickedThumb !== initialSrc) {
          isThumbnailBacked = true;
        }
      } else {
        for (var gi = 0; gi < g.items.length; gi++) {
          if (g.items[gi] && (g.items[gi].src === initialSrc || g.items[gi].thumbSrc === initialSrc)) {
            candidateGallery = { items: g.items, index: gi, container: g.container, kind: g.kind };
            var matchedThumb = g.items[gi].thumbSrc || g.items[gi].src;
            if (matchedThumb && initialSrc && matchedThumb !== initialSrc) {
              isThumbnailBacked = true;
            }
            break;
          }
        }
        // When a thumbnail in a strict/input-attachment strip opens a higher-res modal URL,
        // mark the gallery thumbnail-backed and preserve the full-res initialSrc for the active slot.
        if (!candidateGallery && (g.kind === 'strict' || g.kind === 'input-attachment') && initialSrc && isSafeMediaSrc(initialSrc)) {
          isThumbnailBacked = true;
          candidateGallery = { items: g.items, index: g.index, container: g.container, kind: g.kind };
        }
      }
    }
    // Consume the recorded trigger so it cannot leak to an unrelated later modal.
    mzLastModalTrigger = null;
    if (!candidateGallery && initialSrc) {
      var matchedGallery = findGalleryBySrcInDocument(doc, initialSrc);
      if (matchedGallery && matchedGallery.items.length > 1) {
        candidateGallery = matchedGallery;
        var mItem = matchedGallery.items[matchedGallery.index];
        if (mItem && mItem.thumbSrc && mItem.thumbSrc !== initialSrc) {
          isThumbnailBacked = true;
        }
      }
    }
    if (candidateGallery && candidateGallery.items.length > 1) {
      var clonedGalleryItems = candidateGallery.items.map(function (it, idx) {
        var thumbSrc = it.thumbSrc || it.src || '';
        var resolvedSrc = it.resolvedSrc || '';
        var src = it.src || '';
        if (idx === candidateGallery.index && initialSrc && isSafeMediaSrc(initialSrc)) {
          src = initialSrc;
          if (!isThumbnailBacked || !thumbSrc || initialSrc !== thumbSrc) {
            resolvedSrc = initialSrc;
          }
        } else if (!isThumbnailBacked && src && !resolvedSrc) {
          // Non-thumbnail-backed strip where inline/strip img src already matches full-res modal src.
          resolvedSrc = src;
        }
        return {
          src: src,
          thumbSrc: thumbSrc,
          resolvedSrc: resolvedSrc,
          alt: it.alt,
          filename: it.filename || mzFilenameFromSrc(src, it.isSvg),
          isSvg: Boolean(it.isSvg),
          bg: it.bg || '',
          element: it.element || null,
          triggerEl: it.triggerEl || null
        };
      });
      // Detect thumbnail-backed galleries even if any sibling had a distinct resolvedSrc
      // (e.g., first slot loaded async via readFile, or DH resolved full-res).
      if (!isThumbnailBacked) {
        for (var ti = 0; ti < clonedGalleryItems.length; ti++) {
          if (clonedGalleryItems[ti].resolvedSrc &&
              clonedGalleryItems[ti].thumbSrc &&
              clonedGalleryItems[ti].resolvedSrc !== clonedGalleryItems[ti].thumbSrc) {
            isThumbnailBacked = true;
            break;
          }
        }
      }
      // For input-attachment strips, sibling clicks update the shared upstream EI modal in place.
      var canDelegateSiblingTrigger = candidateGallery.kind === 'input-attachment';
      injectedGallery = {
        items: clonedGalleryItems,
        index: candidateGallery.index,
        initialIndex: candidateGallery.index,
        initialSrc: initialSrc,
        kind: candidateGallery.kind || 'none',
        isThumbnailBacked: isThumbnailBacked,
        canDelegateSiblingTrigger: canDelegateSiblingTrigger,
        reactManagedIndex: candidateGallery.index,
        reactManagedSrc: initialSrc,
        pendingTriggerIndex: -1,
        pendingTriggerTimer: 0,
        applyingSrc: false
      };
      // If upstream EI initially rendered a low-res thumbnail while a full-res src is
      // already resolvable synchronously (e.g. from DH fiber props), upgrade immediately.
      var initialSlot = injectedGallery.items[injectedGallery.index];
      if (initialSlot && initialSlot.thumbSrc && initialSrc === initialSlot.thumbSrc) {
        var immediateFull = mzResolveReactFullSrc(initialSlot.triggerEl || initialSlot.element);
        if (immediateFull && immediateFull !== initialSrc) {
          initialSlot.resolvedSrc = immediateFull;
          initialSlot.src = immediateFull;
          initialSlot.filename = mzFilenameFromSrc(immediateFull, initialSlot.isSvg);
          injectedGallery.isThumbnailBacked = true;
          injectedGallery.applyingSrc = true;
          try {
            img.src = immediateFull;
            if (typeof img.setAttribute === 'function') {
              img.setAttribute('src', immediateFull);
            }
          } finally {
            injectedGallery.applyingSrc = false;
          }
          initialSrc = immediateFull;
        }
      }
    }
  }

  var toolbar = null;
  var controller = null;
  var galleryControls = null;
  var lastSrc = initialSrc;

  if (injectedGallery) {
    galleryControls = buildGalleryControls({
      doc: doc,
      stageHost: stage,
      counterHost: stage,
      counterInStage: true,
      onNavigate: function (dir) {
        if (controller) controller.slideNavigate(dir, 0, 0);
      }
    });
    galleryControls.sync(injectedGallery.index, injectedGallery.items.length);
    for (var gc = 0; gc < galleryControls.chromeEls.length; gc++) {
      modalChrome.push(galleryControls.chromeEls[gc]);
    }
  }

  function clearPendingTriggerTimer() {
    if (injectedGallery && injectedGallery.pendingTriggerTimer) {
      clearTimeout(injectedGallery.pendingTriggerTimer);
      injectedGallery.pendingTriggerTimer = 0;
    }
  }

  function setModalImageFromItem(item, srcToUse) {
    if (!injectedGallery || !item || !srcToUse) return;
    injectedGallery.applyingSrc = true;
    try {
      img.src = srcToUse;
      if (typeof img.setAttribute === 'function') {
        img.setAttribute('src', srcToUse);
        img.setAttribute('alt', item.alt || 'Image preview');
      } else {
        img.alt = item.alt || 'Image preview';
      }
      lastSrc = srcToUse;
      if (typeof modalEl.setAttribute === 'function') {
        modalEl.setAttribute('aria-label', item.alt || 'Image preview');
      }
    } finally {
      injectedGallery.applyingSrc = false;
    }
  }

  function tryResolveItemFullSrcNow(item) {
    if (!item) return '';
    if (item.resolvedSrc && (!item.thumbSrc || item.resolvedSrc !== item.thumbSrc)) {
      return item.resolvedSrc;
    }
    var reactFull = mzResolveReactFullSrc(item.triggerEl || item.element);
    if (reactFull && (!item.thumbSrc || reactFull !== item.thumbSrc)) {
      item.resolvedSrc = reactFull;
      item.src = reactFull;
      item.filename = mzFilenameFromSrc(reactFull, item.isSvg);
      return reactFull;
    }
    return item.resolvedSrc || '';
  }

  function triggerUpstreamSiblingLoad(item, targetIdx) {
    if (!injectedGallery || !item || !item.triggerEl || typeof item.triggerEl.click !== 'function') {
      return false;
    }
    if (item.triggerEl.isConnected === false) return false;
    clearPendingTriggerTimer();
    var beforeSrc = String((img.getAttribute ? img.getAttribute('src') : img.src) || '').trim();
    injectedGallery.pendingTriggerIndex = targetIdx;
    mzSyntheticTriggerDepth++;
    try {
      item.triggerEl.click();
    } catch (_) {
      injectedGallery.pendingTriggerIndex = -1;
      return false;
    } finally {
      mzSyntheticTriggerDepth = Math.max(0, mzSyntheticTriggerDepth - 1);
    }
    // Check if click updated img.src synchronously (e.g., synchronous React / test handler)
    var afterSrc = String((img.getAttribute ? img.getAttribute('src') : img.src) || '').trim();
    if (afterSrc && afterSrc !== beforeSrc && isSafeMediaSrc(afterSrc)) {
      item.resolvedSrc = afterSrc;
      item.src = afterSrc;
      item.filename = mzFilenameFromSrc(afterSrc, item.isSvg);
      injectedGallery.reactManagedIndex = targetIdx;
      injectedGallery.reactManagedSrc = afterSrc;
      injectedGallery.pendingTriggerIndex = -1;
      lastSrc = afterSrc;
      if (typeof modalEl.setAttribute === 'function') {
        modalEl.setAttribute('aria-label', item.alt || 'Image preview');
      }
      return true;
    }
    // Asynchronous React commit (React 18/19 batching): wait briefly for imgObserver
    // to receive the upstream full-res src; only fall back to item.src if upstream
    // never responds (e.g., static DOM without a React click handler).
    injectedGallery.pendingTriggerTimer = setTimeout(function () {
      if (!injectedGallery) return;
      injectedGallery.pendingTriggerTimer = 0;
      if (injectedGallery.pendingTriggerIndex !== targetIdx || injectedGallery.index !== targetIdx) return;
      injectedGallery.pendingTriggerIndex = -1;
      var curSrc = String((img.getAttribute ? img.getAttribute('src') : img.src) || '').trim();
      var fallbackSrc = tryResolveItemFullSrcNow(item) || item.src;
      if (fallbackSrc && curSrc !== fallbackSrc) {
        setModalImageFromItem(item, fallbackSrc);
        if (controller && !controller.isSlideAnimating()) {
          controller.resetToFit(false);
          controller.refreshMetrics();
        }
      }
    }, 180);
    return true;
  }

  function applyInjectedGalleryIndex(nextIdx) {
    if (!injectedGallery) return false;
    if (nextIdx < 0 || nextIdx >= injectedGallery.items.length) return false;
    clearPendingTriggerTimer();
    injectedGallery.pendingTriggerIndex = -1;
    injectedGallery.index = nextIdx;
    var item = injectedGallery.items[nextIdx];

    var resolved = tryResolveItemFullSrcNow(item);
    var needsUpstreamTrigger = Boolean(
      injectedGallery.isThumbnailBacked &&
      injectedGallery.canDelegateSiblingTrigger &&
      (!resolved || (item.thumbSrc && resolved === item.thumbSrc)) &&
      item.triggerEl &&
      typeof item.triggerEl.click === 'function' &&
      item.triggerEl.isConnected !== false
    );

    if (needsUpstreamTrigger) {
      triggerUpstreamSiblingLoad(item, nextIdx);
    } else {
      var targetSrc = resolved || item.src;
      if (targetSrc) {
        setModalImageFromItem(item, targetSrc);
      }
    }

    if (galleryControls) {
      galleryControls.sync(injectedGallery.index, injectedGallery.items.length);
    }
    return true;
  }

  var stageParent = stage.parentElement || null;
  controller = createZoomController({
    stage: stage,
    transformEl: transformEl,
    contentEl: img,
    keyScopeEl: modalEl,
    keyTargetCheck: function (ev) {
      if (isInlineLightboxOpen()) return false;
      if (!modalEl || modalEl.isConnected === false) return false;
      if (modalEl.hasAttribute && modalEl.hasAttribute('data-closed')) return false;
      var t = ev && ev.target ? (ev.target.nodeType === 1 ? ev.target : ev.target.parentElement) : null;
      if (t && mzSafeClosest(t, '[data-testid="media-modal-side-panel"]')) return false;
      return true;
    },
    contextMenuScopeEl: modalEl,
    touchGuardScopeEl: modalEl,
    touchGuardTargetEl: stageParent,
    backdropEl: modalBackdrop,
    chromeEls: modalChrome,
    wheelZoomWithoutCtrl: true,
    hasGallery: function () {
      if (injectedGallery) return injectedGallery.items.length > 1;
      return Boolean(
        modalEl.querySelector(MZ_MODAL_PREV_SELECTOR) ||
        modalEl.querySelector(MZ_MODAL_NEXT_SELECTOR)
      );
    },
    canSlidePrev: function () {
      if (injectedGallery) return injectedGallery.index > 0;
      return Boolean(getUpstreamNavBtn(MZ_MODAL_PREV_SELECTOR));
    },
    canSlideNext: function () {
      if (injectedGallery) return injectedGallery.index < injectedGallery.items.length - 1;
      return Boolean(getUpstreamNavBtn(MZ_MODAL_NEXT_SELECTOR));
    },
    onSlideNavigate: function (dir) {
      if (injectedGallery) {
        return applyInjectedGalleryIndex(injectedGallery.index + dir);
      }
      var btn = getUpstreamNavBtn(dir < 0 ? MZ_MODAL_PREV_SELECTOR : MZ_MODAL_NEXT_SELECTOR);
      if (!btn || typeof btn.click !== 'function') return false;
      btn.click();
      return true;
    },
    canDragDismiss: function () {
      return !(modalEl && modalEl.getAttribute && modalEl.getAttribute('data-media-side-panel-open') === 'true');
    },
    onDragDismiss: function () {
      dismissUpstreamMediaModal(doc);
    },
    onStateChange: function (st) {
      if (toolbar) toolbar.sync(st);
    }
  });

  if (footerSlot) {
    toolbar = buildZoomToolbar(controller, { doc: doc, variant: 'pill' });
    footerSlot.appendChild(toolbar.el);
  }

  var onModalActionClickCapture = function (ev) {
    if (!injectedGallery) return;
    var cur = injectedGallery.items[injectedGallery.index];
    var activeSrc = cur ? (cur.resolvedSrc || cur.src) : '';
    if (!cur || !activeSrc) return;
    var reactOutOfSync = injectedGallery.index !== injectedGallery.reactManagedIndex ||
      (injectedGallery.reactManagedSrc && activeSrc !== injectedGallery.reactManagedSrc);
    if (!reactOutOfSync) return;
    var targetEl = ev && ev.target ? (ev.target.nodeType === 1 ? ev.target : ev.target.parentElement) : null;
    if (!targetEl) return;
    if (mzSafeClosest(targetEl, MZ_MODAL_COPY_SELECTOR)) {
      ev.preventDefault();
      if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
      ev.stopPropagation();
      triggerMzHaptic('tap');
      copyInlineMediaToClipboard(activeSrc);
      return;
    }
    if (mzSafeClosest(targetEl, MZ_MODAL_DOWNLOAD_SELECTOR)) {
      ev.preventDefault();
      if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
      ev.stopPropagation();
      triggerMzHaptic('tap');
      downloadInlineMedia(doc, activeSrc, cur.filename || 'image.png');
    }
  };
  var onModalTouchBubble = function (ev) {
    if (modalEl && modalEl.getAttribute && modalEl.getAttribute('data-media-side-panel-open') === 'true') {
      var t = ev && ev.target ? (ev.target.nodeType === 1 ? ev.target : ev.target.parentElement) : null;
      if (t && mzSafeClosest(t, '[data-testid="media-modal-side-panel"]')) return;
    }
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
  };
  if (typeof modalEl.addEventListener === 'function') {
    modalEl.addEventListener('click', onModalActionClickCapture, true);
    modalEl.addEventListener('touchstart', onModalTouchBubble, { passive: true });
    modalEl.addEventListener('touchmove', onModalTouchBubble, { passive: true });
    modalEl.addEventListener('touchend', onModalTouchBubble, { passive: true });
  }

  // Reset zoom/pan if img src changes in place, preserve active injected gallery
  // item against React re-renders, refresh metrics if side panel toggles, and
  // detach promptly if modal closes.
  var lastSidePanelOpen = modalEl && modalEl.getAttribute ? modalEl.getAttribute('data-media-side-panel-open') : null;
  var imgObserver = null;
  try {
    if (typeof MutationObserver === 'function') {
      imgObserver = new MutationObserver(function () {
        if (modalEl && modalEl.hasAttribute && modalEl.hasAttribute('data-closed')) {
          pruneDisconnectedEntries();
          return;
        }
        var nextSrc = String((img.getAttribute ? img.getAttribute('src') : img.src) || '').trim();
        if (injectedGallery && !injectedGallery.applyingSrc) {
          var activeItem = injectedGallery.items[injectedGallery.index];
          // 1. Upstream React finished loading the sibling full-res src triggered by us.
          if (injectedGallery.pendingTriggerIndex === injectedGallery.index &&
              activeItem && nextSrc && isSafeMediaSrc(nextSrc) &&
              (!activeItem.thumbSrc || nextSrc !== activeItem.thumbSrc)) {
            clearPendingTriggerTimer();
            injectedGallery.pendingTriggerIndex = -1;
            activeItem.resolvedSrc = nextSrc;
            activeItem.src = nextSrc;
            activeItem.filename = mzFilenameFromSrc(nextSrc, activeItem.isSvg);
            injectedGallery.reactManagedIndex = injectedGallery.index;
            injectedGallery.reactManagedSrc = nextSrc;
            lastSrc = nextSrc;
            if (typeof modalEl.setAttribute === 'function') {
              modalEl.setAttribute('aria-label', activeItem.alt || 'Image preview');
            }
            if (!controller.isSlideAnimating()) {
              controller.resetToFit(false);
              controller.refreshMetrics();
            }
            return;
          }
          // 2. React async upgrade on its currently managed slot (e.g., readFile resolved
          //    full-res after briefly painting thumbnail wa): capture & cache full-res src.
          if (injectedGallery.index === injectedGallery.reactManagedIndex &&
              activeItem && nextSrc && nextSrc !== lastSrc && isSafeMediaSrc(nextSrc)) {
            var upgradedFromThumb = !activeItem.thumbSrc || nextSrc !== activeItem.thumbSrc;
            if (upgradedFromThumb) {
              activeItem.resolvedSrc = nextSrc;
              activeItem.src = nextSrc;
              activeItem.filename = mzFilenameFromSrc(nextSrc, activeItem.isSvg);
              injectedGallery.reactManagedSrc = nextSrc;
              if (injectedGallery.index === injectedGallery.initialIndex) {
                injectedGallery.initialSrc = nextSrc;
              }
            }
          }
          // 3. React re-render reconciliation guard: if React resets img.src back to its
          //    last managed slot (or a thumbnail) while user is viewing another slot, restore active slot.
          if (injectedGallery.pendingTriggerIndex < 0 &&
              injectedGallery.index !== injectedGallery.reactManagedIndex &&
              (nextSrc === injectedGallery.reactManagedSrc || nextSrc === injectedGallery.initialSrc)) {
            var expectedSrc = activeItem ? (activeItem.resolvedSrc || activeItem.src) : '';
            if (expectedSrc && nextSrc !== expectedSrc) {
              setModalImageFromItem(activeItem, expectedSrc);
              return;
            }
          }
        }
        if (nextSrc !== lastSrc) {
          lastSrc = nextSrc;
          if (!controller.isSlideAnimating()) {
            controller.resetToFit(false);
            controller.refreshMetrics();
          }
          return;
        }
        var nextSidePanelOpen = modalEl && modalEl.getAttribute ? modalEl.getAttribute('data-media-side-panel-open') : null;
        if (nextSidePanelOpen !== lastSidePanelOpen) {
          lastSidePanelOpen = nextSidePanelOpen;
          controller.refreshMetrics();
        }
      });
      imgObserver.observe(img, { attributes: true, attributeFilter: ['src'] });
      imgObserver.observe(modalEl, { attributes: true, attributeFilter: ['data-closed', 'data-media-side-panel-open'] });
    }
  } catch (_) {}

  var entry = {
    modal: modalEl,
    stage: stage,
    img: img,
    controller: controller,
    toolbar: toolbar,
    galleryControls: galleryControls,
    destroy: function () {
      clearPendingTriggerTimer();
      try { if (imgObserver) imgObserver.disconnect(); } catch (_) {}
      try {
        if (typeof modalEl.removeEventListener === 'function') {
          modalEl.removeEventListener('click', onModalActionClickCapture, true);
          modalEl.removeEventListener('touchstart', onModalTouchBubble);
          modalEl.removeEventListener('touchmove', onModalTouchBubble);
          modalEl.removeEventListener('touchend', onModalTouchBubble);
        }
      } catch (_) {}
      try { if (galleryControls) galleryControls.destroy(); } catch (_) {}
      try { if (toolbar) toolbar.destroy(); } catch (_) {}
      try { controller.destroy(); } catch (_) {}
      try {
        if (footerSlot && footerSlot.classList) footerSlot.classList.remove('agy-mz-footer-slot');
        if (modalEl && modalEl.classList) modalEl.classList.remove('agy-mz-enhanced');
      } catch (_) {}
    }
  };

  mzStageEntries.push(entry);
  return entry;
}

function enhanceMediaViewport(viewportEl) {
  if (!viewportEl || typeof viewportEl.querySelector !== 'function') return null;

  var stage = viewportEl.querySelector(MZ_VIEWPORT_STAGE_SELECTOR);
  // Prefer [data-testid="image-file-viewer"] (file viewer), or fall back to the
  // non-style-owned child inside [data-testid="media-transform-layer"] when an
  // <img> is rendered (v2.42.0 inline artifact image previews). Never write
  // transforms directly onto React-owned [data-testid="media-transform-layer"].
  var contentEl = viewportEl.querySelector(MZ_VIEWPORT_CONTENT_SELECTOR);
  if (!contentEl && stage && typeof stage.querySelector === 'function') {
    var txLayer = stage.querySelector('[data-testid="media-transform-layer"]');
    var firstChild = txLayer ? txLayer.firstElementChild : null;
    if (firstChild && typeof firstChild.querySelector === 'function' && firstChild.querySelector('img')) {
      contentEl = firstChild;
    }
  }
  if (!stage || !contentEl) return null;

  var existing = findViewportEntry(viewportEl);
  if (existing) {
    if (existing.stage === stage && existing.contentEl === contentEl) {
      return existing;
    }
    var oldIdx = mzViewportEntries.indexOf(existing);
    if (oldIdx >= 0) mzViewportEntries.splice(oldIdx, 1);
    try { existing.destroy(); } catch (_) {}
  }

  var doc = viewportEl.ownerDocument || document;
  ensureMediaZoomStyles(doc);

  var toolbarHost = viewportEl.querySelector(MZ_VIEWPORT_TOOLBAR_SELECTOR);
  var isInlineVariant = !toolbarHost;

  if (viewportEl.classList) viewportEl.classList.add('agy-mz-viewport-enhanced');
  if (typeof viewportEl.setAttribute === 'function') {
    viewportEl.setAttribute('data-agy-mz-variant', isInlineVariant ? 'inline' : 'stage');
  }

  var hiddenUpstreamZoomGroup = null;
  var floatingFooter = null;
  var toolbar = null;

  function syncFloatingVisibility(st) {
    if (!floatingFooter || !floatingFooter.classList) return;
    var atFit = st ? Boolean(st.atFit) : true;
    if (atFit) floatingFooter.classList.add('agy-mz-floating-hidden');
    else floatingFooter.classList.remove('agy-mz-floating-hidden');
  }

  var controller = createZoomController({
    stage: stage,
    transformEl: contentEl,
    contentEl: contentEl,
    keyScopeEl: viewportEl,
    keyTargetCheck: function (ev) {
      if (!viewportEl || viewportEl.isConnected === false) return false;
      if (isInlineLightboxOpen()) return false;
      if (doc && typeof doc.querySelector === 'function' && doc.querySelector(MZ_MODAL_SELECTOR + ':not([data-closed])')) {
        return false;
      }
      var rect = mzGetElementRect(stage);
      if (rect.width <= 0 || rect.height <= 0) return false;
      var target = ev && ev.target ? (ev.target.nodeType === 1 ? ev.target : ev.target.parentElement) : null;
      if (!target) return false;
      if (target === viewportEl || (typeof viewportEl.contains === 'function' && viewportEl.contains(target))) {
        return true;
      }
      // Match upstream pWd's window keydown scope (ancestor scroll/tabindex container)
      // so upstream pWd cannot zoom media-transform-layer behind our back.
      if (typeof target.contains === 'function' && target.contains(viewportEl)) {
        var tag = (target.tagName || '').toLowerCase();
        if (tag === 'body' || tag === 'html') return false;
        if (target.getAttribute && target.getAttribute('tabindex') === '0') return true;
        var scrollAncestor = mzSafeClosest(viewportEl, '[tabindex="0"]');
        if (scrollAncestor && scrollAncestor === target) return true;
      }
      return false;
    },
    minZoom: isInlineVariant ? 1 : MZ_MIN_ZOOM,
    allowScrollAtFit: isInlineVariant,
    wheelZoomWithoutCtrl: false,
    allowMousePan: function (ev, st, spaceHeld) {
      if (ev.button === 1) return true;
      if (ev.button !== 0) return false;
      if (spaceHeld) return true;
      if (isInlineVariant) {
        // In inline mode without annotation overlay (read-only artifact preview),
        // primary drag pans when zoomed; with annotation overlay (.cursor-crosshair),
        // preserve primary drag for bounding-box comments.
        var hasAnnotator = typeof viewportEl.querySelector === 'function' && Boolean(viewportEl.querySelector('.cursor-crosshair'));
        return !hasAnnotator && st && st.scale > 1.01;
      }
      var panBtn = viewportEl.querySelector('[data-testid="media-mode-pan"]');
      return Boolean(panBtn && panBtn.getAttribute('aria-pressed') === 'true');
    },
    onStateChange: function (st) {
      if (toolbar) toolbar.sync(st);
      syncFloatingVisibility(st);
    }
  });

  if (toolbarHost) {
    var upstreamZoomPct = typeof toolbarHost.querySelector === 'function'
      ? toolbarHost.querySelector('[data-testid="media-zoom-percent"]')
      : null;
    if (upstreamZoomPct) {
      var zoomGroup = upstreamZoomPct;
      while (zoomGroup && zoomGroup.parentNode && zoomGroup.parentNode !== toolbarHost) {
        zoomGroup = zoomGroup.parentNode;
      }
      if (zoomGroup && zoomGroup.parentNode === toolbarHost && zoomGroup.classList) {
        zoomGroup.classList.add('agy-mz-upstream-zoom-hidden');
        hiddenUpstreamZoomGroup = zoomGroup;
      }
    }
    toolbar = buildZoomToolbar(controller, { doc: doc, variant: 'inline' });
    var dimsHud = toolbarHost.querySelector('[data-testid="media-dimensions-hud"]');
    if (dimsHud && dimsHud.parentNode === toolbarHost) {
      toolbarHost.insertBefore(toolbar.el, dimsHud);
    } else {
      toolbarHost.appendChild(toolbar.el);
    }
  } else {
    floatingFooter = doc.createElement('div');
    floatingFooter.className = 'agy-mz-floating-footer agy-mz-floating-hidden';
    floatingFooter.setAttribute('data-testid', 'agy-mz-inline-footer');
    toolbar = buildZoomToolbar(controller, { doc: doc, variant: 'pill' });
    floatingFooter.appendChild(toolbar.el);
    viewportEl.appendChild(floatingFooter);
    syncFloatingVisibility(controller.getState());
  }

  var innerImg = typeof contentEl.querySelector === 'function' ? contentEl.querySelector('img') : null;
  var lastViewportSrc = innerImg ? (innerImg.getAttribute ? innerImg.getAttribute('src') : innerImg.src) : '';
  var vpImgObserver = null;
  try {
    if (innerImg && typeof MutationObserver === 'function') {
      vpImgObserver = new MutationObserver(function () {
        var nextSrc = innerImg.getAttribute ? innerImg.getAttribute('src') : innerImg.src;
        if (nextSrc !== lastViewportSrc) {
          lastViewportSrc = nextSrc;
          controller.resetToFit(false);
          controller.refreshMetrics();
        }
      });
      vpImgObserver.observe(innerImg, { attributes: true, attributeFilter: ['src'] });
    }
  } catch (_) {}

  var entry = {
    viewport: viewportEl,
    stage: stage,
    contentEl: contentEl,
    controller: controller,
    toolbar: toolbar,
    destroy: function () {
      try { if (vpImgObserver) vpImgObserver.disconnect(); } catch (_) {}
      try { if (toolbar) toolbar.destroy(); } catch (_) {}
      try {
        if (floatingFooter && floatingFooter.parentNode) {
          floatingFooter.parentNode.removeChild(floatingFooter);
        }
      } catch (_) {}
      try { controller.destroy(); } catch (_) {}
      try {
        if (hiddenUpstreamZoomGroup && hiddenUpstreamZoomGroup.classList) {
          hiddenUpstreamZoomGroup.classList.remove('agy-mz-upstream-zoom-hidden');
        }
        if (viewportEl && viewportEl.classList) viewportEl.classList.remove('agy-mz-viewport-enhanced');
        if (viewportEl && typeof viewportEl.removeAttribute === 'function') viewportEl.removeAttribute('data-agy-mz-variant');
      } catch (_) {}
    }
  };

  mzViewportEntries.push(entry);
  return entry;
}

function scanAndEnhanceAll(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || typeof targetDoc.querySelectorAll !== 'function') return;

  pruneDisconnectedEntries();

  var modals = targetDoc.querySelectorAll(MZ_MODAL_SELECTOR);
  for (var i = 0; i < modals.length; i++) {
    enhanceMediaModal(modals[i]);
  }

  var viewports = targetDoc.querySelectorAll(MZ_VIEWPORT_SELECTOR);
  for (var j = 0; j < viewports.length; j++) {
    enhanceMediaViewport(viewports[j]);
  }
}

function mzIsOwnInjectedNode(node) {
  if (!node || node.nodeType !== 1) return false;
  var cls = mzGetClassString(node);
  if (!cls) return false;
  return /\bagy-mz-(?:overlay|backdrop|toolbar|inline-bar|btn|inline-btn|icon-btn|nav-btn|nav-prev|nav-next|counter|counter-stage|slide-ghost|hidden|header|stage|footer|floating-footer|transform-layer|media-img|sep)\b/.test(cls);
}

function mzNodeMatchesMediaViewer(node) {
  if (!node || node.nodeType !== 1) return false;
  if (mzIsOwnInjectedNode(node)) return false;
  var tid = typeof node.getAttribute === 'function' ? (node.getAttribute('data-testid') || '') : '';
  if (tid === 'media-modal' || tid === 'zoomable-media-viewport' || tid === 'image-file-viewer' ||
      tid === 'media-modal-stage' || tid === 'media-viewport-stage') {
    return true;
  }
  var hasKids = typeof node.childElementCount === 'number'
    ? node.childElementCount > 0
    : Boolean(node.children && node.children.length > 0);
  if (hasKids && typeof node.querySelector === 'function') {
    try {
      return Boolean(node.querySelector(MZ_OBSERVER_MEDIA_SELECTOR));
    } catch (_) {}
  }
  return false;
}

function mzMutationRecordsNeedScan(records) {
  if (!records || !records.length) return true;
  for (var i = 0; i < records.length; i++) {
    var rec = records[i];
    if (!rec) continue;
    var target = rec.target;
    var targetEl = target && target.nodeType === 1 ? target : (target && target.parentElement);

    if (targetEl && mzSafeClosest(targetEl, '.agy-mz-overlay, .agy-mz-toolbar, .agy-mz-inline-bar, .agy-mz-floating-footer, .agy-mz-nav-btn, .agy-mz-counter, .agy-mz-slide-ghost')) {
      continue;
    }

    // Mutations inside an already-mounted media modal or viewport (excluding our own toolbar)
    if (targetEl && mzSafeClosest(targetEl, MZ_MODAL_SELECTOR + ', ' + MZ_VIEWPORT_SELECTOR)) {
      var aNodes = rec.addedNodes || [];
      var rNodes = rec.removedNodes || [];
      var foreign = false;
      for (var k = 0; k < aNodes.length; k++) {
        if (aNodes[k] && (aNodes[k].nodeType !== 1 || !mzIsOwnInjectedNode(aNodes[k]))) {
          foreign = true;
          break;
        }
      }
      if (!foreign) {
        for (var m = 0; m < rNodes.length; m++) {
          if (rNodes[m] && (rNodes[m].nodeType !== 1 || !mzIsOwnInjectedNode(rNodes[m]))) {
            foreign = true;
            break;
          }
        }
      }
      if (foreign) return true;
      continue;
    }

    // Fast-ignore chat streaming mutations in fallback observer mode
    if (targetEl && mzSafeClosest(targetEl, MZ_STREAMING_TARGET_SELECTOR)) {
      continue;
    }

    var added = rec.addedNodes;
    if (added && added.length) {
      for (var a = 0; a < added.length; a++) {
        if (mzNodeMatchesMediaViewer(added[a])) return true;
      }
    }
    var removed = rec.removedNodes;
    if (removed && removed.length) {
      for (var r = 0; r < removed.length; r++) {
        if (mzNodeMatchesMediaViewer(removed[r])) return true;
      }
    }
  }
  return false;
}

function scheduleScan(doc) {
  var now = nowMs();
  if (!mzScanBurstStart) mzScanBurstStart = now;
  if (mzScanTimer) clearTimeout(mzScanTimer);

  var elapsed = now - mzScanBurstStart;
  if (elapsed < 0) {
    mzScanBurstStart = now;
    elapsed = 0;
  }
  var delay = elapsed >= MZ_SCAN_MAX_WAIT_MS
    ? 0
    : Math.min(MZ_SCAN_DEBOUNCE_MS, MZ_SCAN_MAX_WAIT_MS - elapsed);

  mzScanTimer = setTimeout(function () {
    mzScanTimer = 0;
    mzScanBurstStart = 0;
    try { scanAndEnhanceAll(doc); } catch (_) {}
  }, delay);
}

function installInlineTapInspector(doc) {
  if (!doc || typeof doc.addEventListener !== 'function') return;

  var lastTouchDragMs = 0;

  var onTouchStart = function (ev) {
    // Synchronously enhance a freshly mounted upstream media-modal before
    // touchstart reaches stage/React so upstream ContextMenu.Trigger cannot
    // arm its 500ms touch long-press timer during the scan debounce window.
    try {
      var tEl = ev && ev.target ? (ev.target.nodeType === 1 ? ev.target : ev.target.parentElement) : null;
      var pendingModal = tEl ? mzSafeClosest(tEl, MZ_MODAL_SELECTOR + ':not([data-closed])') : null;
      if (pendingModal && pendingModal.classList && !pendingModal.classList.contains('agy-mz-enhanced')) {
        enhanceMediaModal(pendingModal);
      }
      var pendingViewport = tEl ? mzSafeClosest(tEl, MZ_VIEWPORT_SELECTOR) : null;
      if (pendingViewport && pendingViewport.classList && !pendingViewport.classList.contains('agy-mz-viewport-enhanced')) {
        enhanceMediaViewport(pendingViewport);
      }
    } catch (_) {}
    if (!ev.touches || ev.touches.length !== 1) {
      mzInlineTouchStart = null;
      return;
    }
    var t = ev.touches[0];
    mzInlineTouchStart = { x: t.clientX, y: t.clientY, time: nowMs(), moved: false };
  };

  var onTouchMove = function (ev) {
    if (!mzInlineTouchStart) return;
    if (!ev.touches || ev.touches.length !== 1) {
      mzInlineTouchStart.moved = true;
      lastTouchDragMs = nowMs();
      return;
    }
    var t = ev.touches[0];
    if (Math.hypot(t.clientX - mzInlineTouchStart.x, t.clientY - mzInlineTouchStart.y) > 10) {
      mzInlineTouchStart.moved = true;
      lastTouchDragMs = nowMs();
    }
  };

  var onTouchCancel = function () {
    mzInlineTouchStart = null;
  };

  var onClickCaptureRecordTrigger = function (ev) {
    try {
      if (mzSyntheticTriggerDepth > 0) return;
      var tEl = ev && ev.target ? (ev.target.nodeType === 1 ? ev.target : ev.target.parentElement) : null;
      if (!tEl) return;
      if (mzSafeClosest(tEl, '.agy-mz-overlay, ' + MZ_MODAL_SELECTOR + ':not([data-closed])')) return;
      var mediaEl = mzResolveTriggerMediaElement(tEl);
      if (!mediaEl || !mediaEl.tagName || mediaEl.tagName.toLowerCase() !== 'img') return;
      var collected = collectGalleryForElement(mediaEl, 'modal');
      if (collected && collected.items && collected.items.length > 0) {
        mzLastModalTrigger = {
          time: nowMs(),
          el: mediaEl,
          gallery: collected
        };
      }
    } catch (_) {}
  };

  var onClick = function (ev) {
    try {
      if (ev.defaultPrevented) return;
      if (ev.button !== undefined && ev.button !== 0) return;
      if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
      if (isInlineLightboxOpen()) return;
      // Bail if upstream media-modal is open (or was just opened during bubble phase).
      if (typeof doc.querySelector === 'function' && doc.querySelector(MZ_MODAL_SELECTOR + ':not([data-closed])')) {
        return;
      }

      // Ignore clicks while user has an active text selection.
      var win = doc.defaultView || window;
      if (win && typeof win.getSelection === 'function') {
        var sel = win.getSelection();
        if (sel && String(sel).trim().length > 0) return;
      }

      // If this click followed a touch drag/scroll, ignore it.
      var now = nowMs();
      if ((now - lastTouchDragMs) < 350) {
        mzInlineTouchStart = null;
        return;
      }
      if (mzInlineTouchStart) {
        var moved = mzInlineTouchStart.moved;
        var age = now - mzInlineTouchStart.time;
        mzInlineTouchStart = null;
        if (moved || age > 700) return;
      }

      var mediaEl = findInspectableInlineTarget(ev.target);
      if (!mediaEl) return;

      var info = extractInlineMediaInfo(mediaEl);
      if (!info || !info.src) return;

      var gallery = collectGalleryForElement(mediaEl, 'inline');
      ev.preventDefault();
      ev.stopPropagation();
      triggerMzHaptic('tap');
      openInlineLightbox(info, doc, gallery && gallery.items && gallery.items.length > 1 ? gallery : undefined);
    } catch (_) {}
  };

  doc.addEventListener('touchstart', onTouchStart, { passive: true, capture: true });
  doc.addEventListener('touchmove', onTouchMove, { passive: true, capture: true });
  doc.addEventListener('touchcancel', onTouchCancel, { passive: true, capture: true });
  doc.addEventListener('click', onClickCaptureRecordTrigger, true);
  doc.addEventListener('click', onClick, false);

  mzInlineCleanups.push(function () {
    doc.removeEventListener('touchstart', onTouchStart, true);
    doc.removeEventListener('touchmove', onTouchMove, true);
    doc.removeEventListener('touchcancel', onTouchCancel, true);
    doc.removeEventListener('click', onClickCaptureRecordTrigger, true);
    doc.removeEventListener('click', onClick, false);
  });
}

function dismissUpstreamMediaModal(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || typeof targetDoc.querySelector !== 'function') return false;

  var modal = targetDoc.querySelector(MZ_MODAL_SELECTOR + ':not([data-closed])');
  if (!modal) return false;

  var closeBtn = typeof modal.querySelector === 'function' ? modal.querySelector(MZ_MODAL_CLOSE_SELECTOR) : null;
  if (closeBtn && typeof closeBtn.click === 'function') {
    closeBtn.click();
    return true;
  }

  try {
    if (typeof KeyboardEvent === 'function' && typeof targetDoc.dispatchEvent === 'function') {
      targetDoc.dispatchEvent(new KeyboardEvent('keydown', {
        key: 'Escape',
        code: 'Escape',
        keyCode: 27,
        which: 27,
        bubbles: true,
        cancelable: true
      }));
      return true;
    }
  } catch (_) {}

  return false;
}

function installMediaZoomBackHook(global, doc) {
  if (mzBackHookInstalled) return;
  mzBackHookInstalled = true;

  var targetGlobal = global || window;
  var targetDoc = doc || document;

  function wrap() {
    var prev = targetGlobal.__agHandleAndroidBack;
    if (prev && prev.__agyMediaZoomWrapped) return;
    var wrapped = function () {
      try {
        if (isInlineLightboxOpen()) {
          closeInlineLightbox();
          return true;
        }
        if (dismissUpstreamMediaModal(targetDoc)) {
          return true;
        }
      } catch (_) {}
      if (typeof prev === 'function') {
        return prev.apply(this, arguments);
      }
      return false;
    };
    wrapped.__agyMediaZoomWrapped = true;
    targetGlobal.__agHandleAndroidBack = wrapped;
  }

  wrap();
  if (targetDoc && targetDoc.readyState === 'loading' && typeof targetDoc.addEventListener === 'function') {
    targetDoc.addEventListener('DOMContentLoaded', wrap, { once: true });
  }
  setTimeout(wrap, 200);
}

function installMediaZoom(global, doc) {
  var targetGlobal = global || (typeof window !== 'undefined' ? window : null);
  var targetDoc = doc || (targetGlobal && targetGlobal.document) || (typeof document !== 'undefined' ? document : null);
  if (!targetGlobal || !targetDoc) return false;

  if (mzInstalled) {
    ensureMediaZoomStyles(targetDoc);
    scanAndEnhanceAll(targetDoc);
    return false;
  }
  mzInstalled = true;

  ensureMediaZoomStyles(targetDoc);
  installMediaZoomBackHook(targetGlobal, targetDoc);
  installInlineTapInspector(targetDoc);

  var scheduler = targetGlobal.__agDomScheduler;
  var canUseScheduler = Boolean(
    scheduler &&
    typeof scheduler.subscribe === 'function' &&
    (!targetGlobal.document || targetGlobal.document === targetDoc)
  );

  if (canUseScheduler) {
    if (!mzSchedulerUnsub) {
      mzSchedulerUnsub = scheduler.subscribe('media_zoom', function () {
        try { scanAndEnhanceAll(targetDoc); } catch (_) {}
      }, {
        contexts: ['media-viewer'],
        debounceMs: MZ_SCAN_DEBOUNCE_MS,
        maxWaitMs: MZ_SCAN_MAX_WAIT_MS,
        runOnStart: true
      });
    }
    return true;
  }

  function startObserving() {
    scanAndEnhanceAll(targetDoc);
    try {
      var obsRoot = targetDoc.body || targetDoc.documentElement;
      if (obsRoot && typeof MutationObserver === 'function' && !mzObserver) {
        mzObserver = new MutationObserver(function (records) {
          if (mzMutationRecordsNeedScan(records)) {
            scheduleScan(targetDoc);
          }
        });
        mzObserver.observe(obsRoot, { childList: true, subtree: true });
      }
    } catch (_) {}
  }

  if (targetDoc.readyState === 'loading' && typeof targetDoc.addEventListener === 'function') {
    targetDoc.addEventListener('DOMContentLoaded', startObserving, { once: true });
  } else {
    startObserving();
  }

  return true;
}

function teardownMediaZoom() {
  if (mzScanTimer) {
    clearTimeout(mzScanTimer);
    mzScanTimer = 0;
  }
  mzScanBurstStart = 0;
  if (typeof mzSchedulerUnsub === 'function') {
    try { mzSchedulerUnsub(); } catch (_) {}
    mzSchedulerUnsub = null;
  }
  if (mzObserver) {
    try { mzObserver.disconnect(); } catch (_) {}
    mzObserver = null;
  }
  closeInlineLightbox();
  for (var i = mzStageEntries.length - 1; i >= 0; i--) {
    try { mzStageEntries[i].destroy(); } catch (_) {}
  }
  mzStageEntries = [];
  for (var j = mzViewportEntries.length - 1; j >= 0; j--) {
    try { mzViewportEntries[j].destroy(); } catch (_) {}
  }
  mzViewportEntries = [];
  for (var k = 0; k < mzInlineCleanups.length; k++) {
    try { mzInlineCleanups[k](); } catch (_) {}
  }
  mzInlineCleanups = [];
  mzLastModalTrigger = null;
  mzInstalled = false;
}

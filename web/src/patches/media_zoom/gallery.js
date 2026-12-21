/**
 * patches/media_zoom/gallery.js - Gallery collection & prev/next arrow + index
 * counter controls for both Paragrav's inline lightbox and upstream media-modal.
 */

var MZ_STRICT_GALLERY_CONTAINERS = [
  '[data-testid="user-message-media-scroll"]',
  '[data-testid="image-diff-view"]',
  '[data-agy-gallery]',
  '[data-gallery]'
];

var MZ_BROAD_GALLERY_CONTAINERS = [
  '[data-testid="user-input-step"]',
  '[data-testid="agent-message-bubble"]',
  '[data-testid="agent-response"]',
  '[data-testid="chat-message"]',
  '[data-testid="assistant-message"]',
  '.prose',
  '[data-markdown-scope]',
  '[data-testid="notebook-viewer"]',
  'article'
];

function mzFilenameFromSrc(src, isSvg) {
  if (isSvg) return 'diagram.svg';
  try {
    var clean = String(src || '').split('?')[0].split('#')[0];
    var parts = clean.split('/');
    var tail = parts[parts.length - 1] || '';
    if (tail && /\.[a-z0-9]{2,5}$/i.test(tail)) {
      return decodeURIComponent(tail);
    }
  } catch (_) {}
  return 'image.png';
}

function mzResolveReactFullSrc(el) {
  var cur = el;
  var hops = 0;
  while (cur && cur.nodeType === 1 && hops < 5) {
    try {
      var keys = Object.keys(cur);
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        if (k.indexOf('__reactFiber$') !== 0 && k.indexOf('__reactInternalInstance$') !== 0) continue;
        var fiber = cur[k];
        var depth = 0;
        while (fiber && depth < 14) {
          var props = fiber.memoizedProps;
          if (props && typeof props === 'object' && typeof props.src === 'function' &&
              (props.mediaType === 'image' || Object.prototype.hasOwnProperty.call(props, 'originalFilePath'))) {
            try {
              var resolved = props.src();
              if (typeof resolved === 'string') {
                var clean = resolved.trim();
                if (clean && isSafeMediaSrc(clean)) return clean;
              }
            } catch (_) {}
          }
          fiber = fiber.return;
          depth++;
        }
      }
    } catch (_) {}
    cur = cur.parentElement;
    hops++;
  }
  return '';
}

function mzResolveGalleryTriggerEl(el) {
  if (!el || el.nodeType !== 1) return null;
  var openBtn = mzSafeClosest(el, '[data-testid="input-attachment-open"]');
  if (openBtn) return openBtn;
  var btn = mzSafeClosest(el, 'button, [role="button"]');
  if (btn) {
    var tid = typeof btn.getAttribute === 'function' ? (btn.getAttribute('data-testid') || '') : '';
    if (tid !== 'input-attachment-remove' && tid !== 'chat-composer-attachment-remove') {
      return btn;
    }
  }
  return null;
}

function mzExtractGalleryItem(el, mode) {
  if (!el || !el.tagName) return null;
  var tag = el.tagName.toLowerCase();
  if (tag === 'img') {
    var rawSrc = el.currentSrc || el.src || (typeof el.getAttribute === 'function' ? el.getAttribute('src') : '') || '';
    var src = typeof rawSrc === 'string' ? rawSrc.trim() : '';
    if (!src || !isSafeMediaSrc(src) || MZ_ICON_SRC_RE.test(src)) return null;
    if (typeof el.getAttribute === 'function' && el.getAttribute('data-testid') === 'user-message-video-preview') {
      return null;
    }
    if (el.complete === true && typeof el.naturalWidth === 'number' && el.naturalWidth === 0) {
      return null;
    }
    var alt = (typeof el.getAttribute === 'function' ? el.getAttribute('alt') : el.alt) || '';
    if (!alt || /^image\s*\d*$/i.test(String(alt).trim())) {
      var btnWrap = mzSafeClosest(el, 'button[aria-label], [role="button"][aria-label]');
      if (btnWrap && typeof btnWrap.getAttribute === 'function') {
        var lbl = btnWrap.getAttribute('aria-label') || '';
        if (lbl) alt = lbl;
      }
    }
    var triggerEl = mode === 'modal' ? mzResolveGalleryTriggerEl(el) : null;
    var resolvedFullSrc = '';
    if (mode === 'modal') {
      resolvedFullSrc = mzResolveReactFullSrc(triggerEl || el);
      if (resolvedFullSrc && resolvedFullSrc === src) {
        resolvedFullSrc = '';
      }
    }
    var effectiveSrc = resolvedFullSrc || src;
    var isSvg = /^data:image\/svg\+xml[;,]/i.test(effectiveSrc) || /\.svg(?:$|[?#])/i.test(effectiveSrc);
    var bg = '';
    try {
      if (el.style && el.style.backgroundColor) bg = el.style.backgroundColor;
    } catch (_) {}
    return {
      src: effectiveSrc,
      thumbSrc: src,
      resolvedSrc: resolvedFullSrc || '',
      alt: alt || (isSvg ? 'Diagram preview' : 'Image preview'),
      filename: mzFilenameFromSrc(effectiveSrc, isSvg),
      isSvg: isSvg,
      bg: bg,
      element: el,
      triggerEl: triggerEl
    };
  }
  if (tag === 'svg' && mode === 'inline') {
    var info = extractInlineMediaInfo(el);
    if (!info) return null;
    info.element = el;
    return info;
  }
  return null;
}

function mzResolveTriggerMediaElement(el) {
  if (!el || el.nodeType !== 1) return null;
  var tag = (el.tagName || '').toLowerCase();
  if (tag === 'img' || tag === 'svg') return el;
  if (typeof el.querySelector === 'function') {
    var innerImg = el.querySelector('img');
    if (innerImg) return innerImg;
  }
  var wrap = mzSafeClosest(el, 'button, [data-testid="input-attachment"], [data-testid="media-card-frame"], .mermaid-wrapper');
  if (wrap && typeof wrap.querySelector === 'function') {
    var wrapImg = wrap.querySelector('img');
    if (wrapImg) return wrapImg;
  }
  return el;
}

function findGalleryContainer(triggerEl, mode) {
  var el = mzResolveTriggerMediaElement(triggerEl);
  if (!el) return { container: null, kind: 'none' };

  // 1. Tight attachment / diff / explicit gallery containers
  for (var i = 0; i < MZ_STRICT_GALLERY_CONTAINERS.length; i++) {
    var strictMatch = mzSafeClosest(el, MZ_STRICT_GALLERY_CONTAINERS[i]);
    if (strictMatch) return { container: strictMatch, kind: 'strict' };
  }

  // 2. Composer pending input attachments strip
  var inputAtt = mzSafeClosest(el, '[data-testid="input-attachment"]');
  if (inputAtt && inputAtt.parentElement) {
    return { container: inputAtt.parentElement, kind: 'input-attachment' };
  }

  // 3. Message / turn / markdown / artifact containers
  for (var j = 0; j < MZ_BROAD_GALLERY_CONTAINERS.length; j++) {
    var broadMatch = mzSafeClosest(el, MZ_BROAD_GALLERY_CONTAINERS[j]);
    if (broadMatch) return { container: broadMatch, kind: 'broad' };
  }

  // 4. Direct parent fallback if sibling images live in an unlabelled gallery wrapper
  if (el.parentElement) {
    var parentTag = (el.parentElement.tagName || '').toLowerCase();
    if (parentTag !== 'body' && parentTag !== 'html') {
      return { container: el.parentElement, kind: 'parent' };
    }
  }

  return { container: null, kind: 'none' };
}

function mzIsModalGalleryCandidate(imgEl, clickedEl, containerKind) {
  if (!imgEl || !imgEl.tagName || imgEl.tagName.toLowerCase() !== 'img') return false;
  if (imgEl === clickedEl) return true;
  if (typeof imgEl.getAttribute === 'function' && imgEl.getAttribute('data-testid') === 'user-message-video-preview') {
    return false;
  }
  if (mzSafeClosest(imgEl, '[data-testid="media-modal"], .agy-mz-overlay, [data-testid="media-modal-video-player"], [data-testid="sidebar"], [data-testid="media-overflow-menu"]')) {
    return false;
  }
  var rect = mzGetElementRect(imgEl);
  if (mzIsDecorativeElement(imgEl, rect)) return false;

  if (containerKind === 'strict' || containerKind === 'input-attachment') {
    if (containerKind === 'input-attachment' && !mzSafeClosest(imgEl, '[data-testid="input-attachment"]')) {
      return false;
    }
    return true;
  }

  // Inside broad message/markdown containers, include modal-capable images
  // (attachment strips, media cards, mermaid wrappers, clickable images) or
  // substantial content images, while excluding tiny decorative UI icons.
  if (rect.width > 0 && rect.height > 0 && (rect.width <= 32 || rect.height <= 32)) {
    return false;
  }
  if (mzSafeClosest(imgEl, '[data-testid="user-message-media-scroll"], [data-testid="media-card-frame"], .mermaid-wrapper, [data-testid="image-diff-view"]')) {
    return true;
  }
  if (isInspectableInlineMedia(imgEl)) return true;
  if (mzHasInlineClickHandler(imgEl)) {
    return rect.width === 0 || (rect.width > MZ_MIN_INLINE_IMG_PX && rect.height > MZ_MIN_INLINE_IMG_PX);
  }
  return false;
}

function collectGalleryForElement(triggerEl, mode) {
  var resolvedMode = mode === 'modal' ? 'modal' : 'inline';
  var mediaEl = mzResolveTriggerMediaElement(triggerEl);
  if (!mediaEl) return { items: [], index: 0, container: null };

  var fallbackItem = mzExtractGalleryItem(mediaEl, resolvedMode);
  var found = findGalleryContainer(mediaEl, resolvedMode);
  var container = found.container;
  var kind = found.kind;

  if (!container || typeof container.querySelectorAll !== 'function') {
    return {
      items: fallbackItem ? [fallbackItem] : [],
      index: 0,
      container: null,
      kind: kind
    };
  }

  var selector = resolvedMode === 'inline' ? 'img, svg' : 'img';
  var nodes = [];
  try {
    nodes = container.querySelectorAll(selector) || [];
  } catch (_) {
    nodes = [];
  }

  var items = [];
  var seenEls = [];
  var activeIndex = -1;

  for (var i = 0; i < nodes.length; i++) {
    var node = nodes[i];
    if (!node || seenEls.indexOf(node) !== -1) continue;

    var accepted = false;
    if (resolvedMode === 'inline') {
      accepted = (node === mediaEl) || isInspectableInlineMedia(node);
    } else {
      accepted = mzIsModalGalleryCandidate(node, mediaEl, kind);
    }
    if (!accepted) continue;

    var item = mzExtractGalleryItem(node, resolvedMode);
    if (!item || !item.src) continue;

    seenEls.push(node);
    if (node === mediaEl) {
      activeIndex = items.length;
    }
    items.push(item);
  }

  if (activeIndex < 0 && fallbackItem) {
    // Match by src or thumbSrc if mediaEl was detached/replaced, otherwise prepend cleanly
    for (var k = 0; k < items.length; k++) {
      if (items[k].src === fallbackItem.src ||
          (fallbackItem.thumbSrc && items[k].thumbSrc === fallbackItem.thumbSrc)) {
        activeIndex = k;
        break;
      }
    }
    if (activeIndex < 0) {
      items = [fallbackItem];
      activeIndex = 0;
    }
  }

  if (items.length === 0 && fallbackItem) {
    items = [fallbackItem];
    activeIndex = 0;
  }

  return {
    items: items,
    index: Math.max(0, Math.min(activeIndex, Math.max(0, items.length - 1))),
    container: container,
    kind: kind
  };
}

function findGalleryBySrcInDocument(doc, targetSrc) {
  if (!doc || !targetSrc || typeof doc.querySelectorAll !== 'function') {
    return { items: [], index: 0, container: null };
  }
  var cleanTarget = String(targetSrc).trim();
  if (!cleanTarget) return { items: [], index: 0, container: null };

  var scopeSelectors = [
    '[data-testid="user-message-media-scroll"] img',
    '[data-testid="input-attachment"] img',
    '[data-testid="image-diff-view"] img',
    '[data-testid="media-card-frame"] img',
    '[data-agy-gallery] img',
    '[data-gallery] img'
  ];

  for (var s = 0; s < scopeSelectors.length; s++) {
    var imgs = [];
    try {
      imgs = doc.querySelectorAll(scopeSelectors[s]) || [];
    } catch (_) {
      imgs = [];
    }
    for (var i = 0; i < imgs.length; i++) {
      var img = imgs[i];
      if (!img) continue;
      if (mzSafeClosest(img, '[data-testid="media-modal"], .agy-mz-overlay')) continue;
      var candidateSrc = String(img.currentSrc || img.src || (typeof img.getAttribute === 'function' ? img.getAttribute('src') : '') || '').trim();
      var candidateFull = mzResolveReactFullSrc(mzResolveGalleryTriggerEl(img) || img);
      if ((candidateSrc && candidateSrc === cleanTarget) || (candidateFull && candidateFull === cleanTarget)) {
        var collected = collectGalleryForElement(img, 'modal');
        if (collected.items.length > 1) return collected;
      }
    }
  }

  return { items: [], index: 0, container: null };
}

function normalizeGalleryInput(mediaInfo, galleryOpts) {
  var rawItems = null;
  var rawIndex = 0;

  if (galleryOpts && Array.isArray(galleryOpts.items) && galleryOpts.items.length > 0) {
    rawItems = galleryOpts.items;
    rawIndex = Number(galleryOpts.index) || 0;
  } else if (mediaInfo && Array.isArray(mediaInfo.items) && mediaInfo.items.length > 0) {
    rawItems = mediaInfo.items;
    rawIndex = Number(mediaInfo.index) || 0;
  } else if (mediaInfo && Array.isArray(mediaInfo.gallery) && mediaInfo.gallery.length > 0) {
    rawItems = mediaInfo.gallery;
    rawIndex = Number(mediaInfo.index) || 0;
  }

  var items = [];
  var mappedIndex = 0;
  if (rawItems) {
    for (var i = 0; i < rawItems.length; i++) {
      var it = rawItems[i];
      if (!it || !isSafeMediaSrc(it.src)) continue;
      if (i === rawIndex) mappedIndex = items.length;
      var safe = String(it.src).trim();
      var isSvg = Boolean(it.isSvg) || /^data:image\/svg\+xml[;,]/i.test(safe) || /\.svg(?:$|[?#])/i.test(safe);
      items.push({
        src: safe,
        alt: it.alt || (isSvg ? 'Diagram preview' : 'Image preview'),
        filename: it.filename || mzFilenameFromSrc(safe, isSvg),
        isSvg: isSvg,
        bg: it.bg || ''
      });
    }
  }

  if (items.length === 0 && mediaInfo && isSafeMediaSrc(mediaInfo.src)) {
    var singleSrc = String(mediaInfo.src).trim();
    var singleSvg = Boolean(mediaInfo.isSvg) || /^data:image\/svg\+xml[;,]/i.test(singleSrc) || /\.svg(?:$|[?#])/i.test(singleSrc);
    items.push({
      src: singleSrc,
      alt: mediaInfo.alt || (singleSvg ? 'Diagram preview' : 'Image preview'),
      filename: mediaInfo.filename || mzFilenameFromSrc(singleSrc, singleSvg),
      isSvg: singleSvg,
      bg: mediaInfo.bg || ''
    });
    mappedIndex = 0;
  }

  return {
    items: items,
    index: Math.max(0, Math.min(mappedIndex, Math.max(0, items.length - 1)))
  };
}

function createGalleryNavIconSvg(doc, dir) {
  var svgNS = 'http://www.w3.org/2000/svg';
  var svg = typeof doc.createElementNS === 'function'
    ? doc.createElementNS(svgNS, 'svg')
    : doc.createElement('svg');
  svg.setAttribute('width', '22');
  svg.setAttribute('height', '22');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2.25');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');

  var path = typeof doc.createElementNS === 'function'
    ? doc.createElementNS(svgNS, 'path')
    : doc.createElement('path');
  path.setAttribute('d', dir < 0 ? 'M15 18l-6-6 6-6' : 'M9 18l6-6-6-6');
  svg.appendChild(path);
  return svg;
}

function buildGalleryControls(opts) {
  var doc = (opts && opts.doc) || document;
  var stageHost = opts && opts.stageHost;
  var counterHost = (opts && opts.counterHost) || stageHost;
  var counterInStage = Boolean(opts && opts.counterInStage);
  var onNavigate = typeof (opts && opts.onNavigate) === 'function' ? opts.onNavigate : null;

  var prevBtn = doc.createElement('button');
  prevBtn.type = 'button';
  prevBtn.className = 'agy-mz-nav-btn agy-mz-nav-prev';
  prevBtn.setAttribute('data-testid', 'agy-mz-gallery-prev');
  prevBtn.setAttribute('aria-label', 'Previous image');
  prevBtn.title = 'Previous image (\u2190)';
  prevBtn.appendChild(createGalleryNavIconSvg(doc, -1));

  var nextBtn = doc.createElement('button');
  nextBtn.type = 'button';
  nextBtn.className = 'agy-mz-nav-btn agy-mz-nav-next';
  nextBtn.setAttribute('data-testid', 'agy-mz-gallery-next');
  nextBtn.setAttribute('aria-label', 'Next image');
  nextBtn.title = 'Next image (\u2192)';
  nextBtn.appendChild(createGalleryNavIconSvg(doc, 1));

  var counterEl = doc.createElement('div');
  counterEl.className = counterInStage ? 'agy-mz-counter agy-mz-counter-stage' : 'agy-mz-counter';
  counterEl.setAttribute('data-testid', 'agy-mz-gallery-counter');
  counterEl.setAttribute('aria-live', 'polite');
  counterEl.textContent = '1 / 1';

  var stopTouch = function (ev) {
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
  };
  var preventFocus = function (ev) {
    if (ev && ev.cancelable) ev.preventDefault();
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
  };
  var onPrevClick = function (ev) {
    if (ev) {
      ev.preventDefault();
      ev.stopPropagation();
    }
    if (prevBtn.disabled) return;
    triggerMzHaptic('tap');
    if (onNavigate) onNavigate(-1);
  };
  var onNextClick = function (ev) {
    if (ev) {
      ev.preventDefault();
      ev.stopPropagation();
    }
    if (nextBtn.disabled) return;
    triggerMzHaptic('tap');
    if (onNavigate) onNavigate(1);
  };

  prevBtn.addEventListener('touchstart', stopTouch, { passive: true });
  prevBtn.addEventListener('mousedown', preventFocus);
  prevBtn.addEventListener('click', onPrevClick);
  nextBtn.addEventListener('touchstart', stopTouch, { passive: true });
  nextBtn.addEventListener('mousedown', preventFocus);
  nextBtn.addEventListener('click', onNextClick);

  if (stageHost) {
    stageHost.appendChild(prevBtn);
    stageHost.appendChild(nextBtn);
  }
  if (counterHost) {
    if (!counterInStage && counterHost.firstChild) {
      counterHost.insertBefore(counterEl, counterHost.firstChild);
    } else {
      counterHost.appendChild(counterEl);
    }
  }

  function sync(index, total) {
    var count = Math.max(0, Number(total) || 0);
    var idx = Math.max(0, Math.min(Number(index) || 0, Math.max(0, count - 1)));
    var visible = count > 1;

    prevBtn.hidden = !visible;
    nextBtn.hidden = !visible;
    counterEl.hidden = !visible;

    if (prevBtn.classList) {
      if (visible) prevBtn.classList.remove('agy-mz-hidden');
      else prevBtn.classList.add('agy-mz-hidden');
    }
    if (nextBtn.classList) {
      if (visible) nextBtn.classList.remove('agy-mz-hidden');
      else nextBtn.classList.add('agy-mz-hidden');
    }
    if (counterEl.classList) {
      if (visible) counterEl.classList.remove('agy-mz-hidden');
      else counterEl.classList.add('agy-mz-hidden');
    }

    var atStart = idx <= 0;
    var atEnd = idx >= count - 1;
    prevBtn.disabled = !visible || atStart;
    nextBtn.disabled = !visible || atEnd;
    prevBtn.setAttribute('aria-disabled', prevBtn.disabled ? 'true' : 'false');
    nextBtn.setAttribute('aria-disabled', nextBtn.disabled ? 'true' : 'false');

    counterEl.textContent = (idx + 1) + ' / ' + Math.max(1, count);
    counterEl.setAttribute('aria-label', 'Image ' + (idx + 1) + ' of ' + Math.max(1, count));
  }

  function destroy() {
    try {
      prevBtn.removeEventListener('touchstart', stopTouch);
      prevBtn.removeEventListener('mousedown', preventFocus);
      prevBtn.removeEventListener('click', onPrevClick);
      nextBtn.removeEventListener('touchstart', stopTouch);
      nextBtn.removeEventListener('mousedown', preventFocus);
      nextBtn.removeEventListener('click', onNextClick);
      if (prevBtn.parentNode) prevBtn.parentNode.removeChild(prevBtn);
      if (nextBtn.parentNode) nextBtn.parentNode.removeChild(nextBtn);
      if (counterEl.parentNode) counterEl.parentNode.removeChild(counterEl);
    } catch (_) {}
  }

  return {
    prevBtn: prevBtn,
    nextBtn: nextBtn,
    counterEl: counterEl,
    chromeEls: [prevBtn, nextBtn, counterEl],
    sync: sync,
    destroy: destroy
  };
}

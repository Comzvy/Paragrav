/**
 * patches/media_zoom/controller.js - Unified GPU-accelerated zoom & pan
 * gesture engine supporting:
 *   - Two-finger pinch-to-zoom + simultaneous two-finger pan anchored at midpoint
 *   - One-finger touch pan & mouse drag with smooth inertia & smart bounds clamping
 *   - Double-tap (touch) & double-click (mouse) smart zoom anchored at tap point
 *   - Cursor-anchored mouse wheel / trackpad zoom
 *   - Keyboard shortcuts (+, -, 0, 1, arrow pan when zoomed)
 *   - Crisp SVG re-rasterization settle lifecycle & zero-leak teardown
 */

function createZoomController(opts) {
  var stage = opts && opts.stage;
  var transformEl = opts && opts.transformEl;
  var contentEl = (opts && opts.contentEl) || transformEl;
  var keyScopeEl = (opts && opts.keyScopeEl) || stage;
  var contextMenuScopeEl = (opts && opts.contextMenuScopeEl) || stage;
  var wheelZoomWithoutCtrl = opts && opts.wheelZoomWithoutCtrl !== undefined ? Boolean(opts.wheelZoomWithoutCtrl) : true;
  var allowMousePanFn = typeof (opts && opts.allowMousePan) === 'function' ? opts.allowMousePan : null;
  var onBackdropTap = typeof (opts && opts.onBackdropTap) === 'function' ? opts.onBackdropTap : null;
  var onStateChange = typeof (opts && opts.onStateChange) === 'function' ? opts.onStateChange : null;
  var backdropEl = (opts && opts.backdropEl) || null;
  var chromeEls = Array.isArray(opts && opts.chromeEls) ? opts.chromeEls : [];
  var onDragDismiss = typeof (opts && opts.onDragDismiss) === 'function' ? opts.onDragDismiss : null;
  var canDragDismissFn = typeof (opts && opts.canDragDismiss) === 'function' ? opts.canDragDismiss : null;
  var minZoom = (opts && typeof opts.minZoom === 'number' && Number.isFinite(opts.minZoom)) ? opts.minZoom : MZ_MIN_ZOOM;
  var allowScrollAtFit = Boolean(opts && opts.allowScrollAtFit);
  var touchGuardScopeEl = (opts && opts.touchGuardScopeEl) || null;
  var touchGuardTargetEl = (opts && opts.touchGuardTargetEl) || null;
  var keyTargetCheckFn = typeof (opts && opts.keyTargetCheck) === 'function' ? opts.keyTargetCheck : null;
  var hasGalleryFn = typeof (opts && opts.hasGallery) === 'function' ? opts.hasGallery : null;
  var canSlidePrevFn = typeof (opts && opts.canSlidePrev) === 'function' ? opts.canSlidePrev : null;
  var canSlideNextFn = typeof (opts && opts.canSlideNext) === 'function' ? opts.canSlideNext : null;
  var onSlideNavigate = typeof (opts && opts.onSlideNavigate) === 'function' ? opts.onSlideNavigate : null;

  var doc = (stage && stage.ownerDocument) || document;
  var win = (doc && doc.defaultView) || window;

  var state = { scale: 1, tx: 0, ty: 0 };
  var destroyed = false;

  // RAF / animation / settle timers
  var renderRafId = 0;
  var inertiaRafId = 0;
  var animTimerId = 0;
  var settleTimerId = 0;
  var isAnimating = false;
  var isInteracting = false;

  // Touch / gesture tracking
  var gestureMode = 'none'; // 'none' | 'pan' | 'pinch' | 'dismiss' | 'slide'
  var dragStartX = 0;
  var dragStartY = 0;
  var dragOriginTx = 0;
  var dragOriginTy = 0;
  var dragMoved = false;
  var dragTouchId = null;
  var dismissDx = 0;
  var dismissDy = 0;
  var dismissScale = 1;
  var dismissHapticFired = false;
  var dismissTimerId = 0;
  var dismissClosing = false;

  // Horizontal 1:1 gallery slide tracking
  var slideDx = 0;
  var slideHapticFired = false;
  var slideTimerId = 0;
  var slideEnterRafId = 0;
  var slideGhostEl = null;
  var slideAnimating = false;

  var pinchStartState = null;
  var pinchStartMid = null;
  var pinchStartDist = 1;

  // Rolling ~80ms velocity tracking for smooth 60/120Hz inertia & fling dismiss
  var velX = 0;
  var velY = 0;
  var velSamples = [];
  var lastMoveTime = 0;

  // Tap & double-tap tracking
  var tapStart = null;
  var lastTap = null;
  var lastTouchEndMs = 0;
  var suppressClickUntil = 0;

  // Mouse drag tracking
  var mouseDragging = false;
  var spaceHeld = false;

  // Cached natural/base dimensions fallback
  var cachedBaseW = 0;
  var cachedBaseH = 0;

  function measureMetrics() {
    var sr = stage && typeof stage.getBoundingClientRect === 'function'
      ? stage.getBoundingClientRect()
      : { left: 0, top: 0, width: (stage && stage.clientWidth) || 360, height: (stage && stage.clientHeight) || 640 };
    var stageW = Math.max(1, Number(sr.width) || (stage && stage.clientWidth) || 360);
    var stageH = Math.max(1, Number(sr.height) || (stage && stage.clientHeight) || 640);
    var centerX = (Number(sr.left) || 0) + stageW / 2;
    var centerY = (Number(sr.top) || 0) + stageH / 2;

    var el = contentEl;
    if (el && el.tagName && el.tagName.toLowerCase() !== 'img' && typeof el.querySelector === 'function') {
      var innerImg = el.querySelector('img');
      if (innerImg) el = innerImg;
    }

    var baseW = 0;
    var baseH = 0;
    if (el) {
      if (Number(el.offsetWidth) > 0 && Number(el.offsetHeight) > 0) {
        baseW = Number(el.offsetWidth);
        baseH = Number(el.offsetHeight);
      } else if (typeof el.getBoundingClientRect === 'function') {
        var cr = el.getBoundingClientRect();
        if (cr && cr.width > 0 && cr.height > 0) {
          if (Math.abs(state.scale - 1) <= 0.01) {
            baseW = cr.width;
            baseH = cr.height;
          } else if (cachedBaseW > 0 && cachedBaseH > 0) {
            baseW = cachedBaseW;
            baseH = cachedBaseH;
          } else {
            baseW = cr.width / (state.scale || 1);
            baseH = cr.height / (state.scale || 1);
          }
        }
      }
    }

    if (baseW > 0 && baseH > 0) {
      cachedBaseW = baseW;
      cachedBaseH = baseH;
    } else {
      baseW = cachedBaseW || stageW;
      baseH = cachedBaseH || stageH;
    }

    var naturalW = el ? (Number(el.naturalWidth) || 0) : 0;
    var naturalH = el ? (Number(el.naturalHeight) || 0) : 0;

    return {
      stageW: stageW,
      stageH: stageH,
      centerX: centerX,
      centerY: centerY,
      baseW: baseW,
      baseH: baseH,
      naturalW: naturalW,
      naturalH: naturalH
    };
  }

  function updateStageClasses() {
    if (!stage || !stage.classList) return;
    if (isInteracting) stage.classList.add('agy-mz-interacting');
    else stage.classList.remove('agy-mz-interacting');

    if (isAnimating) stage.classList.add('agy-mz-animating');
    else stage.classList.remove('agy-mz-animating');

    if (state.scale > 1.01) stage.classList.add('agy-mz-can-pan');
    else stage.classList.remove('agy-mz-can-pan');

    if (gestureMode === 'pan' || mouseDragging) stage.classList.add('agy-mz-dragging');
    else stage.classList.remove('agy-mz-dragging');
  }

  function applyTransformNow() {
    renderRafId = 0;
    if (destroyed || !transformEl || !transformEl.style) return;
    var txStr = (Math.round(state.tx * 100) / 100) + 'px';
    var tyStr = (Math.round(state.ty * 100) / 100) + 'px';
    var scStr = String(Math.round(state.scale * 10000) / 10000);
    transformEl.style.transform = 'translate3d(' + txStr + ', ' + tyStr + ', 0) scale(' + scStr + ')';
    updateStageClasses();
    if (onStateChange) {
      try {
        onStateChange({ scale: state.scale, tx: state.tx, ty: state.ty, atFit: mzIsAtFit(state), minZoom: minZoom });
      } catch (_) {}
    }
  }

  function scheduleRender(immediate) {
    if (destroyed) return;
    if (immediate) {
      if (renderRafId) {
        cancelRaf(renderRafId);
        renderRafId = 0;
      }
      applyTransformNow();
      return;
    }
    if (!renderRafId) {
      renderRafId = scheduleRaf(applyTransformNow);
    }
  }

  function stopInertia() {
    if (inertiaRafId) {
      cancelRaf(inertiaRafId);
      inertiaRafId = 0;
    }
  }

  function clearAnimation() {
    if (animTimerId) {
      clearTimeout(animTimerId);
      animTimerId = 0;
    }
    isAnimating = false;
  }

  function dismissOpenContextMenus() {
    if (!doc || typeof doc.querySelector !== 'function') return false;
    var popup = null;
    try {
      popup = doc.querySelector(MZ_CONTEXT_MENU_POPUP_SELECTOR);
    } catch (_) {
      popup = null;
    }
    if (!popup) return false;
    try {
      if (typeof KeyboardEvent === 'function') {
        var esc = new KeyboardEvent('keydown', {
          key: 'Escape',
          code: 'Escape',
          keyCode: 27,
          which: 27,
          bubbles: true,
          cancelable: true
        });
        try { esc.__agyMzInternalDismiss = true; } catch (_) {}
        if (typeof popup.dispatchEvent === 'function') {
          popup.dispatchEvent(esc);
          return true;
        }
        if (typeof doc.dispatchEvent === 'function') {
          doc.dispatchEvent(esc);
          return true;
        }
      }
    } catch (_) {}
    return false;
  }

  function beginInteraction() {
    if (destroyed || dismissClosing) return;
    dismissOpenContextMenus();
    stopInertia();
    clearAnimation();
    clearSlideVisuals(true);
    if (settleTimerId) {
      clearTimeout(settleTimerId);
      settleTimerId = 0;
    }
    if (dismissTimerId) {
      clearTimeout(dismissTimerId);
      dismissTimerId = 0;
    }
    if (!dismissClosing) {
      applyBackdropAndChromeOpacity('', '', '');
    }
    isInteracting = true;
    updateStageClasses();
  }

  function scheduleSettle() {
    if (settleTimerId) clearTimeout(settleTimerId);
    settleTimerId = setTimeout(function () {
      settleTimerId = 0;
      if (destroyed || gestureMode !== 'none' || mouseDragging || inertiaRafId) return;
      isInteracting = false;
      updateStageClasses();
    }, 140);
  }

  function setState(nextScale, nextTx, nextTy, animate) {
    if (destroyed) return;
    dismissOpenContextMenus();
    var m = measureMetrics();
    var s = mzClampZoom(nextScale, minZoom, MZ_MAX_ZOOM);
    var clamped = mzClampPan(nextTx, nextTy, m.stageW, m.stageH, m.baseW, m.baseH, s);
    state.scale = s;
    state.tx = clamped.x;
    state.ty = clamped.y;

    if (animate) {
      stopInertia();
      if (settleTimerId) {
        clearTimeout(settleTimerId);
        settleTimerId = 0;
      }
      isInteracting = false;
      isAnimating = true;
      updateStageClasses();
      scheduleRender(true);
      if (animTimerId) clearTimeout(animTimerId);
      animTimerId = setTimeout(function () {
        animTimerId = 0;
        isAnimating = false;
        updateStageClasses();
      }, MZ_ANIM_DURATION_MS + 30);
    } else {
      clearAnimation();
      scheduleRender(false);
    }
  }

  function zoomTo(targetScale, anchorClientX, anchorClientY, animate) {
    var m = measureMetrics();
    var ax = typeof anchorClientX === 'number' && Number.isFinite(anchorClientX) ? (anchorClientX - m.centerX) : 0;
    var ay = typeof anchorClientY === 'number' && Number.isFinite(anchorClientY) ? (anchorClientY - m.centerY) : 0;
    var next = mzZoomAtPoint(state, targetScale, ax, ay, m, minZoom, MZ_MAX_ZOOM);
    setState(next.scale, next.tx, next.ty, Boolean(animate));
  }

  function zoomByStep(direction, animate) {
    var nextScale = mzGetNextZoomStep(state.scale, direction, MZ_ZOOM_STEPS, minZoom, MZ_MAX_ZOOM);
    zoomTo(nextScale, undefined, undefined, animate !== false);
  }

  function resetToFit(animate) {
    setState(1, 0, 0, animate !== false);
  }

  function toggleActualOrFit(animate) {
    if (!mzIsAtFit(state)) {
      resetToFit(animate !== false);
      return;
    }
    var m = measureMetrics();
    var actual = mzComputeActualSizeScale(m);
    zoomTo(actual, undefined, undefined, animate !== false);
  }

  function handleSmartDoubleTap(clientX, clientY) {
    var m = measureMetrics();
    var decision = mzComputeSmartDoubleTapScale(state, m);
    triggerMzHaptic('tap');
    if (decision.isReset) {
      resetToFit(true);
    } else {
      zoomTo(decision.targetScale, clientX, clientY, true);
    }
  }

  function startInertiaLoop() {
    stopInertia();
    var m = measureMetrics();
    var bounds = mzComputePanBounds(m.stageW, m.stageH, m.baseW, m.baseH, state.scale);
    if (bounds.maxX <= 0 && bounds.maxY <= 0) {
      velX = 0;
      velY = 0;
      scheduleSettle();
      return;
    }
    if (Math.hypot(velX, velY) < MZ_INERTIA_MIN_VELOCITY) {
      velX = 0;
      velY = 0;
      scheduleSettle();
      return;
    }

    var prevTime = nowMs();
    function tick(ts) {
      inertiaRafId = 0;
      if (destroyed || gestureMode !== 'none' || mouseDragging) return;
      var now = typeof ts === 'number' && ts > 0 ? ts : nowMs();
      var dt = Math.max(1, now - prevTime);
      prevTime = now;

      var metrics = measureMetrics();
      var step = mzStepInertia(state, velX, velY, dt, metrics);
      state.tx = step.tx;
      state.ty = step.ty;
      velX = step.vx;
      velY = step.vy;
      applyTransformNow();

      if (!step.done) {
        inertiaRafId = scheduleRaf(tick);
      } else {
        scheduleSettle();
      }
    }
    inertiaRafId = scheduleRaf(tick);
  }

  function resetVelocity() {
    velX = 0;
    velY = 0;
    velSamples.length = 0;
    lastMoveTime = nowMs();
  }

  function recordVelocitySample(x, y) {
    var now = nowMs();
    velSamples.push({ x: x, y: y, t: now });
    var cutoff = now - 85;
    while (velSamples.length > 2 && velSamples[0].t < cutoff) {
      velSamples.shift();
    }
    if (velSamples.length > 14) {
      velSamples.splice(0, velSamples.length - 14);
    }
    if (velSamples.length >= 2) {
      var first = velSamples[0];
      var last = velSamples[velSamples.length - 1];
      var dt = last.t - first.t;
      if (dt >= 1) {
        velX = (last.x - first.x) / dt;
        velY = (last.y - first.y) / dt;
      }
    }
    lastMoveTime = now;
  }

  function applyBackdropAndChromeOpacity(bgAlpha, chromeAlpha, transitionCss) {
    try {
      if (backdropEl && backdropEl.style) {
        backdropEl.style.willChange = bgAlpha === '' ? '' : 'opacity';
        backdropEl.style.transition = transitionCss || 'none';
        backdropEl.style.opacity = bgAlpha === '' ? '' : String(bgAlpha);
      }
      for (var i = 0; i < chromeEls.length; i++) {
        var el = chromeEls[i];
        if (el && el.style) {
          el.style.transition = transitionCss || 'none';
          el.style.opacity = chromeAlpha === '' ? '' : String(chromeAlpha);
        }
      }
    } catch (_) {}
  }

  function restoreDismissVisuals(animate) {
    if (dismissTimerId) {
      clearTimeout(dismissTimerId);
      dismissTimerId = 0;
    }
    dismissDx = 0;
    dismissDy = 0;
    dismissScale = 1;
    dismissHapticFired = false;
    var tr = animate ? ('opacity ' + MZ_ANIM_DURATION_MS + 'ms cubic-bezier(0.22, 1, 0.36, 1)') : 'none';
    applyBackdropAndChromeOpacity(animate ? '1' : '', animate ? '1' : '', tr);
    if (animate) {
      dismissTimerId = setTimeout(function () {
        dismissTimerId = 0;
        applyBackdropAndChromeOpacity('', '', '');
      }, MZ_ANIM_DURATION_MS + 20);
    }
  }

  function finishDismissGesture(isCancel) {
    var m = measureMetrics();
    var now = nowMs();
    if ((now - lastMoveTime) > MZ_VELOCITY_STALE_MS) {
      velX = 0;
      velY = 0;
    }
    var absDy = Math.abs(dismissDy);
    var shouldDismiss = !isCancel && Boolean(onDragDismiss) && (
      absDy > 96 ||
      absDy > m.stageH * 0.22 ||
      (Math.abs(velY) > 0.45 && absDy > 24 && (velY * dismissDy > 0))
    );

    if (shouldDismiss) {
      dismissClosing = true;
      triggerMzHaptic('light');
      var dir = dismissDy >= 0 ? 1 : -1;
      var targetY = dir * Math.max(220, Math.round(m.stageH * 0.6));
      var remaining = Math.max(80, Math.abs(targetY - dismissDy));
      var dur = Math.max(140, Math.min(240, Math.round(remaining / Math.max(0.65, Math.abs(velY) * 1.2))));
      isInteracting = false;
      isAnimating = false;
      updateStageClasses();
      if (transformEl && transformEl.style) {
        transformEl.style.transition = 'transform ' + dur + 'ms cubic-bezier(0.22, 1, 0.36, 1), opacity ' + dur + 'ms ease';
        transformEl.style.transform = 'translate3d(' + (dismissDx * 1.2).toFixed(1) + 'px, ' + targetY.toFixed(1) + 'px, 0) scale(0.82)';
        transformEl.style.opacity = '0';
      }
      applyBackdropAndChromeOpacity('0', '0', 'opacity ' + dur + 'ms ease');
      dismissTimerId = setTimeout(function () {
        dismissTimerId = 0;
        try {
          if (onDragDismiss) onDragDismiss();
        } catch (_) {}
      }, dur);
      return;
    }

    // Spring back smoothly to fit
    restoreDismissVisuals(true);
    setState(1, 0, 0, true);
  }

  function prefersReducedMotion() {
    try {
      if (win && typeof win.matchMedia === 'function') {
        var mql = win.matchMedia('(prefers-reduced-motion: reduce)');
        if (mql && mql.matches) return true;
      }
    } catch (_) {}
    return false;
  }

  function clearSlideVisuals(restoreTransform) {
    if (slideTimerId) {
      clearTimeout(slideTimerId);
      slideTimerId = 0;
    }
    if (slideEnterRafId) {
      cancelRaf(slideEnterRafId);
      slideEnterRafId = 0;
    }
    if (slideGhostEl) {
      try {
        if (slideGhostEl.parentNode) slideGhostEl.parentNode.removeChild(slideGhostEl);
      } catch (_) {}
      slideGhostEl = null;
    }
    slideAnimating = false;
    slideDx = 0;
    slideHapticFired = false;
    if (restoreTransform && transformEl && transformEl.style) {
      transformEl.style.transition = '';
      transformEl.style.opacity = '';
    }
  }

  function createOutgoingSlideGhost(startDx) {
    if (!stage || !doc || typeof doc.createElement !== 'function') return null;
    var srcImg = contentEl;
    if (srcImg && srcImg.tagName && srcImg.tagName.toLowerCase() !== 'img' && typeof srcImg.querySelector === 'function') {
      srcImg = srcImg.querySelector('img');
    }
    if (!srcImg) return null;
    var rawSrc = srcImg.currentSrc || srcImg.src || (typeof srcImg.getAttribute === 'function' ? srcImg.getAttribute('src') : '') || '';
    if (!isSafeMediaSrc(rawSrc)) return null;
    try {
      var ghost = doc.createElement('div');
      ghost.className = 'agy-mz-slide-ghost';
      ghost.setAttribute('aria-hidden', 'true');
      var ghostImg = doc.createElement('img');
      ghostImg.src = String(rawSrc).trim();
      ghostImg.alt = '';
      ghostImg.draggable = false;
      if (srcImg.classList && srcImg.classList.contains('agy-mz-svg-surface')) {
        ghostImg.className = 'agy-mz-media-img agy-mz-svg-surface';
      }
      if (srcImg.style && srcImg.style.backgroundColor) {
        ghostImg.style.backgroundColor = srcImg.style.backgroundColor;
      }
      ghost.appendChild(ghostImg);
      ghost.style.transform = 'translate3d(' + (Number(startDx) || 0).toFixed(1) + 'px, 0px, 0) scale(1)';
      ghost.style.opacity = '1';
      stage.appendChild(ghost);
      return ghost;
    } catch (_) {
      return null;
    }
  }

  function slideNavigate(dir, fromDx, fromVelX) {
    if (destroyed || dismissClosing || !onSlideNavigate) return false;
    if (dir !== -1 && dir !== 1) return false;
    var allowed = dir === -1
      ? (canSlidePrevFn ? Boolean(canSlidePrevFn()) : true)
      : (canSlideNextFn ? Boolean(canSlideNextFn()) : true);
    if (!allowed) return false;

    clearSlideVisuals(true);
    stopInertia();
    clearAnimation();

    var m = measureMetrics();
    var startDx = typeof fromDx === 'number' && Number.isFinite(fromDx) ? fromDx : 0;
    var reduced = prefersReducedMotion();
    var ghost = !reduced ? createOutgoingSlideGhost(startDx) : null;
    slideGhostEl = ghost;

    // Reset zoom/pan state cleanly to Fit before displaying adjacent image.
    state.scale = 1;
    state.tx = 0;
    state.ty = 0;
    cachedBaseW = 0;
    cachedBaseH = 0;

    var navigated = false;
    try {
      navigated = onSlideNavigate(dir) !== false;
    } catch (_) {
      navigated = false;
    }
    if (!navigated) {
      clearSlideVisuals(true);
      setState(1, 0, 0, true);
      return false;
    }

    if (onStateChange) {
      try {
        onStateChange({ scale: 1, tx: 0, ty: 0, atFit: true, minZoom: minZoom });
      } catch (_) {}
    }

    if (reduced || !transformEl || !transformEl.style) {
      clearSlideVisuals(true);
      applyTransformNow();
      return true;
    }

    slideAnimating = true;
    isInteracting = false;
    isAnimating = false;
    updateStageClasses();

    var speedBoost = Math.min(60, Math.round(Math.abs(Number(fromVelX) || 0) * 45));
    var dur = Math.max(150, (typeof MZ_SLIDE_ANIM_MS === 'number' ? MZ_SLIDE_ANIM_MS : 220) - speedBoost);
    var exitX = -dir * Math.max(Math.abs(startDx) + 64, Math.min(m.stageW * 0.5, 280));
    var enterX = dir * Math.min(m.stageW * 0.34, 160);

    transformEl.style.transition = 'none';
    transformEl.style.transform = 'translate3d(' + enterX.toFixed(1) + 'px, 0px, 0) scale(1)';
    transformEl.style.opacity = '0.2';

    slideEnterRafId = scheduleRaf(function () {
      slideEnterRafId = 0;
      if (destroyed || !slideAnimating) return;
      var ease = 'cubic-bezier(0.22, 1, 0.36, 1)';
      if (slideGhostEl && slideGhostEl.style) {
        slideGhostEl.style.transition = 'transform ' + dur + 'ms ' + ease + ', opacity ' + dur + 'ms ease';
        slideGhostEl.style.transform = 'translate3d(' + exitX.toFixed(1) + 'px, 0px, 0) scale(1)';
        slideGhostEl.style.opacity = '0';
      }
      if (transformEl && transformEl.style) {
        transformEl.style.transition = 'transform ' + dur + 'ms ' + ease + ', opacity ' + dur + 'ms ease-out';
        transformEl.style.transform = 'translate3d(0px, 0px, 0) scale(1)';
        transformEl.style.opacity = '1';
      }
    });

    slideTimerId = setTimeout(function () {
      slideTimerId = 0;
      clearSlideVisuals(true);
      applyTransformNow();
    }, dur + 50);

    return true;
  }

  function applySlideFrame(rawDx, clientX, clientY) {
    var sm = measureMetrics();
    var canPrev = canSlidePrevFn ? Boolean(canSlidePrevFn()) : false;
    var canNext = canSlideNextFn ? Boolean(canSlideNextFn()) : false;
    slideDx = mzComputeSlideOffset(rawDx, sm.stageW, canPrev, canNext);
    if (transformEl && transformEl.style) {
      transformEl.style.transition = 'none';
      transformEl.style.transform = 'translate3d(' + slideDx.toFixed(1) + 'px, 0px, 0) scale(1)';
      var fade = Math.max(0.76, 1 - Math.abs(slideDx) / Math.max(360, sm.stageW * 2.2));
      transformEl.style.opacity = fade.toFixed(3);
    }
    recordVelocitySample(clientX, clientY);
    var distThreshold = Math.min(96, Math.max(56, sm.stageW * 0.22));
    var movingAllowed = (slideDx > 0 && canPrev) || (slideDx < 0 && canNext);
    if (!slideHapticFired && movingAllowed && Math.abs(slideDx) >= distThreshold) {
      slideHapticFired = true;
      triggerMzHaptic('clock_tick');
    }
  }

  function finishSlideGesture(isCancel) {
    var m = measureMetrics();
    var now = nowMs();
    if ((now - lastMoveTime) > MZ_VELOCITY_STALE_MS) {
      velX = 0;
      velY = 0;
    }
    var canPrev = canSlidePrevFn ? Boolean(canSlidePrevFn()) : false;
    var canNext = canSlideNextFn ? Boolean(canSlideNextFn()) : false;
    var curDx = slideDx;
    var curVx = velX;
    var decision = isCancel
      ? { commit: false, dir: 0 }
      : mzEvaluateSlideGesture(curDx, curVx, m.stageW, canPrev, canNext);

    if (decision.commit && decision.dir !== 0) {
      triggerMzHaptic('light');
      if (slideNavigate(decision.dir, curDx, curVx)) {
        return;
      }
    }

    // Spring smoothly back to center (0, 0)
    slideDx = 0;
    slideHapticFired = false;
    if (transformEl && transformEl.style) {
      transformEl.style.transition = '';
      transformEl.style.opacity = '';
    }
    setState(1, 0, 0, true);
  }

  function findTouchById(touchList, id) {
    if (!touchList) return null;
    for (var i = 0; i < touchList.length; i++) {
      if (touchList[i].identifier === id) return touchList[i];
    }
    return null;
  }

  function initPinch(t0, t1) {
    var m = measureMetrics();
    var prevMode = gestureMode;
    gestureMode = 'pinch';
    tapStart = null;
    lastTap = null;
    dragMoved = true;
    resetVelocity();
    if (prevMode === 'dismiss') {
      restoreDismissVisuals(false);
    } else if (prevMode === 'slide') {
      clearSlideVisuals(true);
    }
    pinchStartState = { scale: state.scale, tx: state.tx, ty: state.ty };
    pinchStartMid = {
      x: (t0.clientX + t1.clientX) / 2 - m.centerX,
      y: (t0.clientY + t1.clientY) / 2 - m.centerY
    };
    pinchStartDist = Math.max(1, Math.hypot(t1.clientX - t0.clientX, t1.clientY - t0.clientY));
    suppressClickUntil = nowMs() + 450;
    beginInteraction();
  }

  function initTouchPan(t, isFreshStart) {
    gestureMode = 'pan';
    dragTouchId = t.identifier;
    dragStartX = t.clientX;
    dragStartY = t.clientY;
    dragOriginTx = state.tx;
    dragOriginTy = state.ty;
    dragMoved = !isFreshStart;
    resetVelocity();
    recordVelocitySample(t.clientX, t.clientY);
    dismissDx = 0;
    dismissDy = 0;
    dismissScale = 1;
    dismissHapticFired = false;
    if (isFreshStart) {
      tapStart = { x: t.clientX, y: t.clientY, time: nowMs(), target: t.target };
    } else {
      tapStart = null;
    }
    beginInteraction();
  }

  var MZ_STAGE_INTERACTIVE_SELECTOR = [
    'button',
    'a[href]',
    '[role="button"]',
    '[role="menuitem"]',
    '[role="option"]',
    '[role="checkbox"]',
    '[role="radio"]',
    '[role="switch"]',
    '[role="combobox"]',
    'input',
    'textarea',
    'select',
    '[contenteditable="true"]',
    '[data-agy-no-zoom]'
  ].join(',');

  function getEventElement(target) {
    if (!target) return null;
    if (target.nodeType === 1) return target;
    return target.parentElement || null;
  }

  function isEventInsideEl(ev, el) {
    if (!ev || !el) return false;
    var t = getEventElement(ev.target);
    if (!t) return false;
    if (t === el) return true;
    return typeof el.contains === 'function' ? el.contains(t) : false;
  }

  function isEventInsideStage(ev) {
    return isEventInsideEl(ev, stage);
  }

  function isEventInsideContextMenuScope(ev) {
    if (contextMenuScopeEl && contextMenuScopeEl.hasAttribute && contextMenuScopeEl.hasAttribute('data-closed')) {
      return false;
    }
    return isEventInsideEl(ev, contextMenuScopeEl) ||
      isEventInsideEl(ev, stage) ||
      isEventInsideEl(ev, contentEl);
  }

  function isInteractiveInsideStage(target) {
    var el = getEventElement(target);
    if (!el || el === stage || el === contentEl) return false;
    var match = null;
    try {
      match = typeof el.closest === 'function' ? el.closest(MZ_STAGE_INTERACTIVE_SELECTOR) : null;
    } catch (_) {
      match = null;
    }
    if (!match || match === stage || match === contentEl) return false;
    return typeof stage.contains === 'function' ? stage.contains(match) : true;
  }

  function stopEventCompletely(ev) {
    if (!ev) return;
    if (ev.cancelable !== false && typeof ev.preventDefault === 'function') ev.preventDefault();
    if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
  }

  function onContextMenuCapture(ev) {
    if (destroyed) return;
    if (!isEventInsideContextMenuScope(ev)) return;
    var targetEl = getEventElement(ev.target);
    if (isEditableTarget(targetEl)) return;
    if (targetEl && typeof targetEl.closest === 'function') {
      try {
        if (targetEl.closest('[data-testid="media-modal-side-panel"]')) return;
      } catch (_) {}
    }
    stopEventCompletely(ev);
  }

  function onTouchStart(ev) {
    if (destroyed || dismissClosing || !ev.touches || ev.touches.length === 0) return;
    if (ev.touches.length >= 2) {
      if (ev.cancelable) ev.preventDefault();
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      initPinch(ev.touches[0], ev.touches[1]);
      return;
    }
    if (ev.touches.length === 1) {
      if (isInteractiveInsideStage(ev.target)) return;
      // In inline side-panel mode at 100% Fit, allow single-finger touchstart
      // to propagate so native vertical scroll and panel swipe gestures work;
      // otherwise stop propagation to prevent upstream Base UI ContextMenu.Trigger
      // from arming its 500ms touch long-press timer while viewing/panning.
      if (!(allowScrollAtFit && state.scale <= 1.01)) {
        if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      }
      initTouchPan(ev.touches[0], true);
    }
  }

  function onTouchMove(ev) {
    if (destroyed || dismissClosing || !ev.touches || ev.touches.length === 0) return;

    if (ev.touches.length >= 2) {
      if (ev.cancelable) ev.preventDefault();
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      if (gestureMode !== 'pinch' || !pinchStartState) {
        initPinch(ev.touches[0], ev.touches[1]);
        return;
      }
      var t0 = ev.touches[0];
      var t1 = ev.touches[1];
      var m = measureMetrics();
      var currMid = {
        x: (t0.clientX + t1.clientX) / 2 - m.centerX,
        y: (t0.clientY + t1.clientY) / 2 - m.centerY
      };
      var currDist = Math.max(1, Math.hypot(t1.clientX - t0.clientX, t1.clientY - t0.clientY));
      var rawPinchScale = (pinchStartState.scale || 1) * (currDist / Math.max(1, pinchStartDist));
      var nextScale = typeof mzRubberBandZoom === 'function' ? mzRubberBandZoom(rawPinchScale, minZoom, MZ_MAX_ZOOM) : mzClampZoom(rawPinchScale, minZoom, MZ_MAX_ZOOM);
      var ratio = nextScale / (pinchStartState.scale || 1);
      var rawTx = currMid.x - ratio * (pinchStartMid.x - (pinchStartState.tx || 0));
      var rawTy = currMid.y - ratio * (pinchStartMid.y - (pinchStartState.ty || 0));
      if (typeof mzApplyRubberBandPan === 'function') {
        var rbPinch = mzApplyRubberBandPan(rawTx, rawTy, m.stageW, m.stageH, m.baseW, m.baseH, nextScale, 56);
        state.scale = nextScale;
        state.tx = rbPinch.x;
        state.ty = rbPinch.y;
      } else {
        var next = mzComputePinchTransform(pinchStartState, pinchStartMid, pinchStartDist, currMid, currDist, m, minZoom, MZ_MAX_ZOOM);
        state.scale = next.scale;
        state.tx = next.tx;
        state.ty = next.ty;
      }
      suppressClickUntil = nowMs() + 450;
      scheduleRender(false);
      return;
    }

    if (gestureMode === 'dismiss' && ev.touches.length === 1) {
      if (ev.cancelable) ev.preventDefault();
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      var dtouch = findTouchById(ev.touches, dragTouchId) || ev.touches[0];
      var ddx = dtouch.clientX - dragStartX;
      var ddy = dtouch.clientY - dragStartY;
      var dm = measureMetrics();
      dismissDx = ddx * 0.35;
      dismissDy = ddy;
      var progress = Math.min(1, Math.abs(dismissDy) / Math.max(240, dm.stageH * 0.55));
      dismissScale = 1 - 0.14 * progress;
      if (transformEl && transformEl.style) {
        transformEl.style.transform =
          'translate3d(' + dismissDx.toFixed(1) + 'px, ' + dismissDy.toFixed(1) + 'px, 0) scale(' + dismissScale.toFixed(4) + ')';
      }
      var bgAlpha = Math.max(0.15, 1 - 0.85 * progress);
      var chromeAlpha = Math.max(0, 1 - progress * 1.8);
      applyBackdropAndChromeOpacity(bgAlpha.toFixed(3), chromeAlpha.toFixed(3), 'none');
      recordVelocitySample(dtouch.clientX, dtouch.clientY);
      if (!dismissHapticFired && (Math.abs(dismissDy) > 96 || progress > 0.36)) {
        dismissHapticFired = true;
        triggerMzHaptic('clock_tick');
      }
      return;
    }

    if (gestureMode === 'slide' && ev.touches.length === 1) {
      if (ev.cancelable) ev.preventDefault();
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      var stouch = findTouchById(ev.touches, dragTouchId) || ev.touches[0];
      applySlideFrame(stouch.clientX - dragStartX, stouch.clientX, stouch.clientY);
      return;
    }

    if (gestureMode === 'pan' && ev.touches.length === 1) {
      if (!(allowScrollAtFit && state.scale <= 1.01)) {
        if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
      }
      var t = findTouchById(ev.touches, dragTouchId) || ev.touches[0];
      var dx = t.clientX - dragStartX;
      var dy = t.clientY - dragStartY;
      if (!dragMoved && Math.hypot(dx, dy) > 8) {
        var allowDismissNow = Boolean(onDragDismiss) && (!canDragDismissFn || canDragDismissFn());
        if (allowDismissNow && state.scale <= 1.05 && Math.abs(dy) > Math.abs(dx) * 1.15) {
          gestureMode = 'dismiss';
          dragMoved = true;
          tapStart = null;
          dragStartX = t.clientX;
          dragStartY = t.clientY;
          dismissDx = 0;
          dismissDy = 0;
          dismissScale = 1;
          dismissHapticFired = false;
          resetVelocity();
          recordVelocitySample(t.clientX, t.clientY);
          suppressClickUntil = nowMs() + 450;
          if (ev.cancelable) ev.preventDefault();
          return;
        }
        var allowSlideNow = Boolean(onSlideNavigate) && (!hasGalleryFn || hasGalleryFn()) && state.scale <= 1.01;
        if (allowSlideNow && Math.abs(dx) > Math.abs(dy)) {
          gestureMode = 'slide';
          dragMoved = true;
          tapStart = null;
          slideDx = 0;
          slideHapticFired = false;
          suppressClickUntil = nowMs() + 450;
          if (ev.cancelable) ev.preventDefault();
          if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
          applySlideFrame(dx, t.clientX, t.clientY);
          return;
        }
        if (Math.hypot(dx, dy) > MZ_TAP_MAX_MOVE_PX) {
          dragMoved = true;
          tapStart = null;
          suppressClickUntil = nowMs() + 400;
        }
      }

      if (state.scale > 1.01) {
        if (ev.cancelable) ev.preventDefault();
        var metrics = measureMetrics();
        if (typeof mzApplyRubberBandPan === 'function') {
          var rb = mzApplyRubberBandPan(dragOriginTx + dx, dragOriginTy + dy, metrics.stageW, metrics.stageH, metrics.baseW, metrics.baseH, state.scale, 56);
          state.tx = rb.x;
          state.ty = rb.y;
        } else {
          var clamped = mzClampPan(dragOriginTx + dx, dragOriginTy + dy, metrics.stageW, metrics.stageH, metrics.baseW, metrics.baseH, state.scale);
          state.tx = clamped.x;
          state.ty = clamped.y;
        }
        recordVelocitySample(t.clientX, t.clientY);
        scheduleRender(false);
      } else if (!allowScrollAtFit && dragMoved && ev.cancelable) {
        // Prevent background WebView scroll / overscroll while touching inside fixed viewers
        ev.preventDefault();
      }
    }
  }

  function onTouchEnd(ev) {
    if (destroyed || dismissClosing) return;
    var remaining = ev.touches ? ev.touches.length : 0;

    // Seamless 2 -> 1 finger handoff without jumping
    if (gestureMode === 'pinch' && remaining === 1) {
      pinchStartState = null;
      initTouchPan(ev.touches[0], false);
      return;
    }

    if (remaining >= 2) {
      initPinch(ev.touches[0], ev.touches[1]);
      return;
    }

    var prevMode = gestureMode;
    gestureMode = 'none';
    pinchStartState = null;
    dragTouchId = null;

    if (prevMode === 'slide' || prevMode === 'dismiss' || prevMode === 'pinch' || !(allowScrollAtFit && state.scale <= 1.01)) {
      if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
    }

    var now = nowMs();
    lastTouchEndMs = now;

    if (prevMode === 'dismiss') {
      tapStart = null;
      suppressClickUntil = now + 450;
      finishDismissGesture(false);
      return;
    }

    if (prevMode === 'slide') {
      tapStart = null;
      suppressClickUntil = now + 450;
      finishSlideGesture(false);
      return;
    }

    if (prevMode === 'pan' && !dragMoved && tapStart) {
      var dt = now - tapStart.time;
      var changed = ev.changedTouches && ev.changedTouches[0];
      var endX = changed ? changed.clientX : tapStart.x;
      var endY = changed ? changed.clientY : tapStart.y;
      var moveDist = Math.hypot(endX - tapStart.x, endY - tapStart.y);
      var tappedTarget = tapStart.target;
      tapStart = null;

      if (dt <= MZ_TAP_MAX_DURATION_MS && moveDist <= MZ_TAP_MAX_MOVE_PX) {
        // Check double-tap!
        if (lastTap && (now - lastTap.time) <= MZ_DOUBLE_TAP_DELAY_MS &&
            Math.hypot(endX - lastTap.x, endY - lastTap.y) <= MZ_DOUBLE_TAP_MAX_DIST) {
          lastTap = null;
          suppressClickUntil = now + 500;
          if (ev.cancelable) ev.preventDefault();
          handleSmartDoubleTap(endX, endY);
          return;
        }
        // Only arm double-tap when tapping media or when not at Fit (tapping empty backdrop at 1x should dismiss immediately)
        if (tappedTarget !== stage || !mzIsAtFit(state)) {
          lastTap = { time: now, x: endX, y: endY };
        } else {
          lastTap = null;
        }
      }
      scheduleSettle();
      return;
    }

    tapStart = null;
    // Snap smoothly back if pinch or rubber-band pan overshot zoom or edge bounds
    var endMetrics = measureMetrics();
    var targetScale = mzClampZoom(state.scale, minZoom, MZ_MAX_ZOOM);
    if (prevMode === 'pinch' && targetScale > 0.85 && targetScale < 1.03 && (onDragDismiss || allowScrollAtFit)) {
      targetScale = 1;
    }
    var endClamped = mzClampPan(state.tx, state.ty, endMetrics.stageW, endMetrics.stageH, endMetrics.baseW, endMetrics.baseH, targetScale);
    var outOfBounds = Math.abs(state.scale - targetScale) > 0.005 ||
      Math.abs(state.tx - endClamped.x) > 0.5 ||
      Math.abs(state.ty - endClamped.y) > 0.5;

    if (outOfBounds) {
      suppressClickUntil = now + 350;
      setState(targetScale, endClamped.x, endClamped.y, true);
    } else if (prevMode === 'pan' && dragMoved && state.scale > 1.01) {
      if ((now - lastMoveTime) > MZ_VELOCITY_STALE_MS) {
        velX = 0;
        velY = 0;
      }
      suppressClickUntil = now + 350;
      startInertiaLoop();
    } else {
      scheduleSettle();
    }
  }

  function onTouchCancel() {
    if (destroyed || dismissClosing) return;
    var prevMode = gestureMode;
    gestureMode = 'none';
    pinchStartState = null;
    tapStart = null;
    dragTouchId = null;
    resetVelocity();
    if (prevMode === 'dismiss') {
      finishDismissGesture(true);
      return;
    }
    if (prevMode === 'slide') {
      finishSlideGesture(true);
      return;
    }
    var cancelMetrics = measureMetrics();
    var clampedScale = mzClampZoom(state.scale, minZoom, MZ_MAX_ZOOM);
    var clampedPos = mzClampPan(state.tx, state.ty, cancelMetrics.stageW, cancelMetrics.stageH, cancelMetrics.baseW, cancelMetrics.baseH, clampedScale);
    if (Math.abs(state.scale - clampedScale) > 0.005 || Math.abs(state.tx - clampedPos.x) > 0.5 || Math.abs(state.ty - clampedPos.y) > 0.5) {
      setState(clampedScale, clampedPos.x, clampedPos.y, true);
    } else {
      scheduleSettle();
    }
  }

  function canStartMousePan(ev) {
    if (allowMousePanFn) return Boolean(allowMousePanFn(ev, state, spaceHeld));
    if (ev.button === 1) return true;
    return ev.button === 0 && state.scale > 1.01;
  }

  function onMouseDown(ev) {
    if (destroyed || dismissClosing) return;
    if (!isEventInsideStage(ev)) return;
    if (isInteractiveInsideStage(ev.target)) return;
    if (!canStartMousePan(ev)) return;
    stopEventCompletely(ev);
    mouseDragging = true;
    dragStartX = ev.clientX;
    dragStartY = ev.clientY;
    dragOriginTx = state.tx;
    dragOriginTy = state.ty;
    dragMoved = false;
    resetVelocity();
    recordVelocitySample(ev.clientX, ev.clientY);
    beginInteraction();
  }

  function onMouseMove(ev) {
    if (destroyed || !mouseDragging) return;
    var dx = ev.clientX - dragStartX;
    var dy = ev.clientY - dragStartY;
    if (!dragMoved && Math.hypot(dx, dy) > 4) {
      dragMoved = true;
      suppressClickUntil = nowMs() + 400;
    }
    var m = measureMetrics();
    var clamped = mzClampPan(dragOriginTx + dx, dragOriginTy + dy, m.stageW, m.stageH, m.baseW, m.baseH, state.scale);
    state.tx = clamped.x;
    state.ty = clamped.y;
    recordVelocitySample(ev.clientX, ev.clientY);
    scheduleRender(false);
  }

  function onMouseUp() {
    if (destroyed || !mouseDragging) return;
    mouseDragging = false;
    var now = nowMs();
    if (dragMoved) {
      suppressClickUntil = now + 350;
      if ((now - lastMoveTime) > MZ_VELOCITY_STALE_MS) {
        velX = 0;
        velY = 0;
      }
      startInertiaLoop();
    } else {
      scheduleSettle();
    }
  }

  function onDblClick(ev) {
    if (destroyed || dismissClosing) return;
    if (!isEventInsideStage(ev)) return;
    if (isInteractiveInsideStage(ev.target)) return;
    stopEventCompletely(ev);
    if ((nowMs() - lastTouchEndMs) < MZ_SYNTH_DBLCLICK_SUPPRESS_MS) {
      return;
    }
    suppressClickUntil = nowMs() + 300;
    handleSmartDoubleTap(ev.clientX, ev.clientY);
  }

  function onWheel(ev) {
    if (destroyed || dismissClosing) return;
    if (!isEventInsideStage(ev)) return;
    if (isInteractiveInsideStage(ev.target)) return;
    var isPinchCtrl = Boolean(ev.ctrlKey || ev.metaKey);
    if (wheelZoomWithoutCtrl || isPinchCtrl) {
      stopEventCompletely(ev);
      beginInteraction();
      var rawNextScale = mzComputeWheelScale(state.scale, ev.deltaY, ev.deltaMode, isPinchCtrl);
      var nextScale = mzClampZoom(rawNextScale, minZoom, MZ_MAX_ZOOM);
      if (allowScrollAtFit && isPinchCtrl && nextScale < state.scale && nextScale <= 1.01) {
        state.scale = 1;
        state.tx = 0;
        state.ty = 0;
      } else {
        var m = measureMetrics();
        var next = mzZoomAtPoint(state, nextScale, ev.clientX - m.centerX, ev.clientY - m.centerY, m, minZoom, MZ_MAX_ZOOM);
        state.scale = next.scale;
        state.tx = next.tx;
        state.ty = next.ty;
      }
      scheduleRender(false);
      scheduleSettle();
      return;
    }
    // In inline side-panel mode at Fit (100%), let non-ctrl wheel scroll the pane natively.
    if (allowScrollAtFit && state.scale <= 1.01) return;
    // Non-ctrl wheel in standalone file viewer tab (or zoomed inline viewer): smooth clamped pan
    stopEventCompletely(ev);
    if (state.scale <= 1.01) return;
    beginInteraction();
    var metrics = measureMetrics();
    var clamped = mzClampPan(state.tx - (ev.deltaX || 0), state.ty - (ev.deltaY || 0), metrics.stageW, metrics.stageH, metrics.baseW, metrics.baseH, state.scale);
    state.tx = clamped.x;
    state.ty = clamped.y;
    scheduleRender(false);
    scheduleSettle();
  }

  function onStageClickCapture(ev) {
    if (destroyed || dismissClosing) return;
    if (isInteractiveInsideStage(ev.target)) return;
    var now = nowMs();
    if (now < suppressClickUntil || !mzIsAtFit(state)) {
      // Prevent zoomed/panned/dragged interactions from accidentally dismissing the modal.
      if (ev.target === stage || (contentEl && (ev.target === contentEl || (typeof contentEl.contains === 'function' && contentEl.contains(ev.target))))) {
        ev.preventDefault();
        ev.stopPropagation();
      }
      return;
    }
    if (onBackdropTap && ev.target === stage) {
      ev.preventDefault();
      ev.stopPropagation();
      onBackdropTap();
    }
  }

  function isEditableTarget(el) {
    if (!el || !el.tagName) return false;
    var tag = el.tagName.toLowerCase();
    return tag === 'input' || tag === 'textarea' || tag === 'select' || Boolean(el.isContentEditable);
  }

  function onKeyDown(ev) {
    if (destroyed || dismissClosing) return;
    if (keyTargetCheckFn && !keyTargetCheckFn(ev)) return;
    if (isEditableTarget(ev.target)) return;
    if (ev.code === 'Space') {
      spaceHeld = true;
      return;
    }
    if (ev.metaKey || ev.ctrlKey || ev.altKey) return;

    var key = ev.key;
    if (key === '+' || key === '=') {
      ev.preventDefault();
      ev.stopPropagation();
      zoomByStep(1, true);
      return;
    }
    if (key === '-' || key === '_') {
      ev.preventDefault();
      ev.stopPropagation();
      zoomByStep(-1, true);
      return;
    }
    if (key === '0') {
      ev.preventDefault();
      ev.stopPropagation();
      resetToFit(true);
      return;
    }
    if (key === '1') {
      ev.preventDefault();
      ev.stopPropagation();
      toggleActualOrFit(true);
      return;
    }
    // Arrow keys pan when zoomed in; when at Fit (1x), navigate gallery prev/next.
    if (state.scale > 1.02 && (key === 'ArrowLeft' || key === 'ArrowRight' || key === 'ArrowUp' || key === 'ArrowDown')) {
      ev.preventDefault();
      ev.stopPropagation();
      var panStep = 72;
      var dX = key === 'ArrowLeft' ? panStep : (key === 'ArrowRight' ? -panStep : 0);
      var dY = key === 'ArrowUp' ? panStep : (key === 'ArrowDown' ? -panStep : 0);
      setState(state.scale, state.tx + dX, state.ty + dY, true);
      return;
    }
    if (!ev.shiftKey && state.scale <= 1.02 && (key === 'ArrowLeft' || key === 'ArrowRight')) {
      if (onSlideNavigate && (!hasGalleryFn || hasGalleryFn())) {
        var targetMenu = getEventElement(ev.target);
        if (targetMenu && typeof targetMenu.closest === 'function') {
          try { if (targetMenu.closest('[role="menu"]')) return; } catch (_) {}
        }
        ev.preventDefault();
        ev.stopPropagation();
        slideNavigate(key === 'ArrowLeft' ? -1 : 1, 0, 0);
      }
    }
  }

  function onKeyUp(ev) {
    if (ev.code === 'Space') spaceHeld = false;
  }

  function onWindowBlur() {
    spaceHeld = false;
    if (mouseDragging) onMouseUp();
  }

  function onResize() {
    if (destroyed) return;
    cachedBaseW = 0;
    cachedBaseH = 0;
    if (slideAnimating) return;
    var m = measureMetrics();
    var clamped = mzClampPan(state.tx, state.ty, m.stageW, m.stageH, m.baseW, m.baseH, state.scale);
    state.tx = clamped.x;
    state.ty = clamped.y;
    scheduleRender(true);
  }

  function onMediaLoad() {
    if (destroyed) return;
    cachedBaseW = 0;
    cachedBaseH = 0;
    onResize();
  }

  function onTouchGuardStart(ev) {
    if (destroyed || !touchGuardTargetEl || !ev.touches || ev.touches.length < 2) return;
    if (!isEventInsideEl(ev, touchGuardTargetEl)) return;
    if (isEventInsideStage(ev)) return;
    if (ev.cancelable) ev.preventDefault();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
    if (gestureMode === 'pinch' || !isInteractiveInsideStage(ev.target)) {
      initPinch(ev.touches[0], ev.touches[1]);
    }
  }

  function onTouchGuardMove(ev) {
    if (destroyed || !touchGuardTargetEl || !ev.touches || ev.touches.length < 2) return;
    if (!isEventInsideEl(ev, touchGuardTargetEl)) return;
    if (isEventInsideStage(ev)) return;
    onTouchMove(ev);
  }

  function onTouchGuardEnd(ev) {
    if (destroyed || !touchGuardTargetEl || gestureMode !== 'pinch') return;
    if (!isEventInsideEl(ev, touchGuardTargetEl)) return;
    if (isEventInsideStage(ev)) return;
    onTouchEnd(ev);
  }

  function onGestureBlock(ev) {
    if (destroyed) return;
    if (touchGuardTargetEl && !isEventInsideEl(ev, touchGuardTargetEl)) return;
    if (ev.cancelable) ev.preventDefault();
    if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
  }

  // Attach listeners:
  // Capture-phase contextmenu / mousedown / wheel / dblclick live on `doc`
  // (strictly above React #root, body portals, and stage) so upstream context
  // menus, AT_TARGET wheel listeners, and React #root capture handlers never
  // fire before we intercept. Capture-phase touchstart/touchmove on `stage`
  // blocks upstream Base UI ContextMenu.Trigger's 500ms touch long-press timer
  // without forcing non-passive touch listeners across the whole document.
  var captureRoot = (doc && typeof doc.addEventListener === 'function') ? doc : stage;
  var keyListenEl = keyTargetCheckFn ? captureRoot : keyScopeEl;
  stage.addEventListener('touchstart', onTouchStart, { passive: false, capture: true });
  stage.addEventListener('touchmove', onTouchMove, { passive: false, capture: true });
  stage.addEventListener('touchend', onTouchEnd, { passive: false });
  stage.addEventListener('touchcancel', onTouchCancel, { passive: true });
  stage.addEventListener('click', onStageClickCapture, true);
  captureRoot.addEventListener('contextmenu', onContextMenuCapture, true);
  captureRoot.addEventListener('mousedown', onMouseDown, true);
  captureRoot.addEventListener('dblclick', onDblClick, true);
  captureRoot.addEventListener('wheel', onWheel, { passive: false, capture: true });
  if (touchGuardScopeEl && touchGuardTargetEl && typeof touchGuardScopeEl.addEventListener === 'function') {
    touchGuardScopeEl.addEventListener('touchstart', onTouchGuardStart, { passive: false, capture: true });
    touchGuardScopeEl.addEventListener('touchmove', onTouchGuardMove, { passive: false, capture: true });
    touchGuardScopeEl.addEventListener('touchend', onTouchGuardEnd, { passive: false, capture: true });
    touchGuardScopeEl.addEventListener('gesturestart', onGestureBlock, { passive: false, capture: true });
    touchGuardScopeEl.addEventListener('gesturechange', onGestureBlock, { passive: false, capture: true });
    touchGuardScopeEl.addEventListener('gestureend', onGestureBlock, { passive: false, capture: true });
  }

  if (win && typeof win.addEventListener === 'function') {
    win.addEventListener('mousemove', onMouseMove);
    win.addEventListener('mouseup', onMouseUp);
    win.addEventListener('keyup', onKeyUp);
    win.addEventListener('blur', onWindowBlur);
    win.addEventListener('resize', onResize, { passive: true });
  }
  if (keyListenEl && typeof keyListenEl.addEventListener === 'function') {
    keyListenEl.addEventListener('keydown', onKeyDown, true);
  }
  if (contentEl && typeof contentEl.addEventListener === 'function') {
    contentEl.addEventListener('load', onMediaLoad, true);
  }

  var resizeObserver = null;
  try {
    if (typeof ResizeObserver === 'function') {
      resizeObserver = new ResizeObserver(function () { onResize(); });
      resizeObserver.observe(stage);
    }
  } catch (_) {}

  // Reset any stale inline opacity/transition on reused modal elements before identity transform
  try {
    if (transformEl && transformEl.style) {
      transformEl.style.transition = '';
      transformEl.style.opacity = '';
    }
    applyBackdropAndChromeOpacity('', '', '');
  } catch (_) {}
  applyTransformNow();

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    stopInertia();
    clearAnimation();
    clearSlideVisuals(true);
    if (renderRafId) {
      cancelRaf(renderRafId);
      renderRafId = 0;
    }
    if (settleTimerId) {
      clearTimeout(settleTimerId);
      settleTimerId = 0;
    }
    if (dismissTimerId) {
      clearTimeout(dismissTimerId);
      dismissTimerId = 0;
    }
    if (!dismissClosing) {
      applyBackdropAndChromeOpacity('', '', '');
    }
    try {
      stage.removeEventListener('touchstart', onTouchStart, true);
      stage.removeEventListener('touchmove', onTouchMove, true);
      stage.removeEventListener('touchend', onTouchEnd);
      stage.removeEventListener('touchcancel', onTouchCancel);
      stage.removeEventListener('click', onStageClickCapture, true);
      captureRoot.removeEventListener('contextmenu', onContextMenuCapture, true);
      captureRoot.removeEventListener('mousedown', onMouseDown, true);
      captureRoot.removeEventListener('dblclick', onDblClick, true);
      captureRoot.removeEventListener('wheel', onWheel, true);
      if (touchGuardScopeEl && touchGuardTargetEl && typeof touchGuardScopeEl.removeEventListener === 'function') {
        touchGuardScopeEl.removeEventListener('touchstart', onTouchGuardStart, true);
        touchGuardScopeEl.removeEventListener('touchmove', onTouchGuardMove, true);
        touchGuardScopeEl.removeEventListener('touchend', onTouchGuardEnd, true);
        touchGuardScopeEl.removeEventListener('gesturestart', onGestureBlock, true);
        touchGuardScopeEl.removeEventListener('gesturechange', onGestureBlock, true);
        touchGuardScopeEl.removeEventListener('gestureend', onGestureBlock, true);
      }
      if (stage.classList) {
        stage.classList.remove('agy-mz-interacting', 'agy-mz-animating', 'agy-mz-can-pan', 'agy-mz-dragging');
      }
    } catch (_) {}
    try {
      if (win && typeof win.removeEventListener === 'function') {
        win.removeEventListener('mousemove', onMouseMove);
        win.removeEventListener('mouseup', onMouseUp);
        win.removeEventListener('keyup', onKeyUp);
        win.removeEventListener('blur', onWindowBlur);
        win.removeEventListener('resize', onResize);
      }
    } catch (_) {}
    try {
      if (keyListenEl && typeof keyListenEl.removeEventListener === 'function') {
        keyListenEl.removeEventListener('keydown', onKeyDown, true);
      }
      if (contentEl && typeof contentEl.removeEventListener === 'function') {
        contentEl.removeEventListener('load', onMediaLoad, true);
      }
    } catch (_) {}
    try {
      if (resizeObserver) resizeObserver.disconnect();
    } catch (_) {}
    try {
      if (transformEl && transformEl.style) {
        transformEl.style.transform = '';
      }
    } catch (_) {}
  }

  return {
    getState: function () { return { scale: state.scale, tx: state.tx, ty: state.ty, atFit: mzIsAtFit(state), minZoom: minZoom }; },
    setState: setState,
    zoomTo: zoomTo,
    zoomByStep: zoomByStep,
    resetToFit: resetToFit,
    toggleActualOrFit: toggleActualOrFit,
    handleSmartDoubleTap: handleSmartDoubleTap,
    slideNavigate: slideNavigate,
    isSlideAnimating: function () { return slideAnimating; },
    refreshMetrics: onResize,
    measureMetrics: measureMetrics,
    destroy: destroy
  };
}

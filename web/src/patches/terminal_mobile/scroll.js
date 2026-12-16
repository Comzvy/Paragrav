/**
 * patches/terminal_mobile/scroll.js - Smooth vertical touch scrolling with
 * 60/120Hz RAF inertial momentum deceleration, rolling velocity estimation,
 * alternate-screen scroll translation, and jump-to-bottom tracking for xterm.js
 * on Android WebView (yielding hold-still gestures to native long-press selection).
 */

function getTermCellHeight(term) {
  try {
    var h = term && term._core && term._core._renderService &&
      term._core._renderService.dimensions &&
      term._core._renderService.dimensions.css &&
      term._core._renderService.dimensions.css.cell &&
      term._core._renderService.dimensions.css.cell.height;
    if (typeof h === 'number' && isFinite(h) && h >= 8) {
      return h;
    }
  } catch (_) {}
  return 17;
}

function getScrollBuffer(term) {
  if (typeof resolveActiveBuffer === 'function') {
    var resolved = resolveActiveBuffer(term);
    if (resolved) return resolved;
  }
  try {
    return (term && term.buffer && term.buffer.active) || null;
  } catch (_) {
    return null;
  }
}

function isTermAlternateBuffer(term) {
  try {
    var buf = getScrollBuffer(term);
    return Boolean(buf && buf.type === 'alternate');
  } catch (_) {
    return false;
  }
}

function isTermScrolledUp(term) {
  try {
    var buf = getScrollBuffer(term);
    if (!buf || buf.type === 'alternate') return false;
    return buf.baseY > 0 && buf.viewportY < buf.baseY;
  } catch (_) {
    return false;
  }
}

function scrollTerminalByLines(term, lines) {
  if (!term || !lines) return false;
  var count = Math.trunc(lines);
  if (count === 0) return false;

  if (isTermAlternateBuffer(term)) {
    var steps = Math.min(Math.abs(count), 6);
    var appCursor = Boolean(term.modes && term.modes.applicationCursorKeysMode);
    var seq = count > 0
      ? getKeySequence('down', { appCursorKeys: appCursor })
      : getKeySequence('up', { appCursorKeys: appCursor });
    if (seq && typeof term.input === 'function') {
      var payload = '';
      for (var i = 0; i < steps; i++) payload += seq;
      term.input(payload, true);
      return true;
    }
    return false;
  }

  if (typeof term.scrollLines === 'function') {
    term.scrollLines(count);
    return true;
  }
  return false;
}

function termNowMs() {
  if (typeof performance !== 'undefined' && typeof performance.now === 'function') {
    return performance.now();
  }
  return Date.now();
}

function termPrefersReducedMotion() {
  try {
    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      var mql = window.matchMedia('(prefers-reduced-motion: reduce)');
      if (mql && mql.matches) return true;
    }
  } catch (_) {}
  return false;
}

function attachTerminalTouchScroll(entry) {
  var term = entry.term;
  var targetEl = entry.containerEl;
  if (!term || !targetEl) return function () {};

  var tracking = false;
  var scrolling = false;
  var startX = 0;
  var startY = 0;
  var lastY = 0;
  var lastTime = 0;
  var accumPx = 0;
  var velSamples = [];
  var inertiaRaf = 0;
  var lastScrollEndMs = 0;

  // Frame-rate-independent natural scroll deceleration constant (ms).
  // Matches ~0.952 per 16.67ms frame so long terminal output glides smoothly.
  var DECEL_TIME_CONSTANT_MS = 325;
  var MIN_LAUNCH_VEL = 0.14; // px/ms
  var STOP_VEL = 0.035; // px/ms
  var MAX_LAUNCH_VEL = 4.2; // px/ms

  function cancelInertia() {
    if (inertiaRaf) {
      try {
        if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(inertiaRaf);
      } catch (_) {}
      inertiaRaf = 0;
    }
  }

  function pushVelSample(y, now) {
    velSamples.push({ y: y, t: now });
    var cutoff = now - 85;
    while (velSamples.length > 2 && velSamples[0].t < cutoff) {
      velSamples.shift();
    }
    if (velSamples.length > 14) {
      velSamples.splice(0, velSamples.length - 14);
    }
  }

  function readScrollVelocity(now) {
    if (velSamples.length < 2) return 0;
    var last = velSamples[velSamples.length - 1];
    if ((now - last.t) > 105) return 0;
    var first = velSamples[0];
    var dt = last.t - first.t;
    if (dt < 1) return 0;
    // Positive velocity when finger moved UP (scrolling DOWN toward latest output)
    return (first.y - last.y) / dt;
  }

  function notifyScrollState() {
    if (typeof entry.updateScrollBottomPill === 'function') {
      entry.updateScrollBottomPill();
    }
    if (entry.selectionController && typeof entry.selectionController.scheduleSync === 'function') {
      entry.selectionController.scheduleSync();
    }
  }

  function isSelectionBlockingScroll() {
    return Boolean(
      entry.selectionFrozen ||
      entry.selectionChangedDuringTouch ||
      (typeof isOverlaySelectionActive === 'function' && isOverlaySelectionActive(entry))
    );
  }

  function startInertia(initialVel) {
    if (isTermAlternateBuffer(term)) return;
    if (termPrefersReducedMotion()) return;
    if (Math.abs(initialVel) < MIN_LAUNCH_VEL) return;
    if (isSelectionBlockingScroll()) {
      tracking = false;
      scrolling = false;
      return;
    }
    cancelInertia();
    var vel = Math.max(-MAX_LAUNCH_VEL, Math.min(MAX_LAUNCH_VEL, initialVel));
    var carryPx = 0;
    var prevTs = termNowMs();
    var stalledFrames = 0;

    function step(rafTs) {
      inertiaRaf = 0;
      if (tracking || isSelectionBlockingScroll()) return;
      var now = (typeof rafTs === 'number' && rafTs > 0 && Math.abs(rafTs - prevTs) < 5000)
        ? rafTs
        : termNowMs();
      var dt = Math.min(34, Math.max(4, now - prevTs));
      prevTs = now;

      // Exact integral of exponential velocity decay over dt for silky 60/120Hz cadence
      var decay = Math.exp(-dt / DECEL_TIME_CONSTANT_MS);
      var avgVel = vel * (1 + decay) * 0.5;
      vel *= decay;

      carryPx += avgVel * dt;
      var cellH = getTermCellHeight(term);
      var lines = Math.trunc(carryPx / cellH);
      if (lines !== 0) {
        carryPx -= lines * cellH;
        var bufBefore = getScrollBuffer(term);
        var beforeY = bufBefore ? bufBefore.viewportY : -1;
        scrollTerminalByLines(term, lines);
        notifyScrollState();
        var bufAfter = getScrollBuffer(term);
        var afterY = bufAfter ? bufAfter.viewportY : -1;
        if (beforeY !== -1 && afterY === beforeY) {
          stalledFrames++;
          if (stalledFrames >= 1) return;
        } else {
          stalledFrames = 0;
        }
      }

      if (Math.abs(vel) >= STOP_VEL && typeof requestAnimationFrame === 'function') {
        inertiaRaf = requestAnimationFrame(step);
      }
    }

    if (typeof requestAnimationFrame === 'function') {
      inertiaRaf = requestAnimationFrame(step);
    }
  }

  function onTouchStart(ev) {
    // Always stop in-flight inertia immediately on any new touch
    cancelInertia();
    if (!ev.touches || ev.touches.length !== 1) {
      tracking = false;
      scrolling = false;
      return;
    }
    var touchEl = ev.target && ev.target.nodeType === 1 ? ev.target : (ev.target && ev.target.parentElement);
    if (touchEl && typeof touchEl.closest === 'function' && touchEl.closest(
      '.agy-term-toolbar, .agy-term-scroll-bottom-btn, .agy-term-selection-pill, ' +
      '[data-testid="terminal-password-prompt-blocked"], .selection-popup'
    )) {
      return;
    }
    if (isSelectionBlockingScroll()) {
      tracking = false;
      scrolling = false;
      return;
    }
    var t = ev.touches[0];
    var now = termNowMs();
    tracking = true;
    scrolling = false;
    startX = t.clientX;
    startY = t.clientY;
    lastY = t.clientY;
    lastTime = now;
    accumPx = 0;
    velSamples.length = 0;
    pushVelSample(t.clientY, now);

    if (typeof entry.onActive === 'function') {
      entry.onActive();
    }
  }

  function onTouchMove(ev) {
    if (!tracking || !ev.touches || ev.touches.length !== 1) return;
    if (isSelectionBlockingScroll()) {
      tracking = false;
      scrolling = false;
      return;
    }
    var t = ev.touches[0];
    var dx = t.clientX - startX;
    var dy = t.clientY - startY;

    if (!scrolling) {
      if (Math.abs(dx) > 12 && Math.abs(dx) > Math.abs(dy) * 1.15) {
        tracking = false;
        return;
      }
      if (Math.abs(dy) > 8 && Math.abs(dy) > Math.abs(dx) * 1.1) {
        scrolling = true;
        accumPx = 0;
        lastY = t.clientY;
        var lockNow = termNowMs();
        lastTime = lockNow;
        velSamples.length = 0;
        pushVelSample(t.clientY, lockNow);
        if (entry.selectionController && typeof entry.selectionController.onScrollStart === 'function') {
          entry.selectionController.onScrollStart();
        }
      } else {
        return;
      }
    }

    if (ev.cancelable) {
      ev.preventDefault();
    }
    ev.stopPropagation();

    var now = termNowMs();
    // Finger moving UP => positive deltaY => scroll DOWN toward latest output.
    // Finger moving DOWN => negative deltaY => scroll UP into scrollback history.
    var deltaY = lastY - t.clientY;
    lastY = t.clientY;
    lastTime = now;

    pushVelSample(t.clientY, now);
    accumPx += deltaY;

    var cellH = getTermCellHeight(term);
    var lines = Math.trunc(accumPx / cellH);
    if (lines !== 0) {
      accumPx -= lines * cellH;
      scrollTerminalByLines(term, lines);
      notifyScrollState();
    }
  }

  function onTouchEnd(ev) {
    if (!tracking) return;
    var now = termNowMs();
    var wasScrolling = scrolling;
    var vel = readScrollVelocity(now);
    var dtSinceLast = now - lastTime;

    tracking = false;
    scrolling = false;
    velSamples.length = 0;

    if (wasScrolling) {
      lastScrollEndMs = now;
      if (ev && ev.cancelable) ev.preventDefault();
      if (dtSinceLast < 120) {
        startInertia(vel);
      }
      notifyScrollState();
    }
  }

  function onTouchCancel() {
    tracking = false;
    scrolling = false;
    velSamples.length = 0;
    cancelInertia();
  }

  function onWheelStopInertia() {
    cancelInertia();
  }

  function onClickCapture(ev) {
    if (termNowMs() - lastScrollEndMs < 240) {
      ev.preventDefault();
      ev.stopPropagation();
    }
  }

  var scrollDisposable = null;
  try {
    if (typeof term.onScroll === 'function') {
      scrollDisposable = term.onScroll(notifyScrollState);
    }
  } catch (_) {}

  targetEl.addEventListener('touchstart', onTouchStart, { passive: true, capture: true });
  targetEl.addEventListener('touchmove', onTouchMove, { passive: false, capture: true });
  targetEl.addEventListener('touchend', onTouchEnd, { passive: false, capture: true });
  targetEl.addEventListener('touchcancel', onTouchCancel, { passive: true, capture: true });
  targetEl.addEventListener('wheel', onWheelStopInertia, { passive: true, capture: true });
  targetEl.addEventListener('click', onClickCapture, true);

  return function cleanup() {
    tracking = false;
    scrolling = false;
    velSamples.length = 0;
    cancelInertia();
    targetEl.removeEventListener('touchstart', onTouchStart, { capture: true });
    targetEl.removeEventListener('touchmove', onTouchMove, { capture: true });
    targetEl.removeEventListener('touchend', onTouchEnd, { capture: true });
    targetEl.removeEventListener('touchcancel', onTouchCancel, { capture: true });
    targetEl.removeEventListener('wheel', onWheelStopInertia, { capture: true });
    targetEl.removeEventListener('click', onClickCapture, true);
    if (scrollDisposable && typeof scrollDisposable.dispose === 'function') {
      try { scrollDisposable.dispose(); } catch (_) {}
    }
  };
}

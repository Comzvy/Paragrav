/**
 * patches/media_zoom/toolbar.js - Compact, theme-aware zoom controls supporting
 * 25%–1000%, hold-to-repeat +/- buttons, tap-% reset to Fit, and Fit / 1:1 toggle.
 */

function attachHoldRepeat(btn, onStep) {
  var delayTimer = 0;
  var repeatTimer = 0;
  var resetRepeatTimer = 0;
  var active = false;
  var didRepeat = false;
  var lastTouchStartMs = 0;

  function stop() {
    active = false;
    if (delayTimer) { clearTimeout(delayTimer); delayTimer = 0; }
    if (repeatTimer) { clearInterval(repeatTimer); repeatTimer = 0; }
    if (didRepeat) {
      if (resetRepeatTimer) clearTimeout(resetRepeatTimer);
      resetRepeatTimer = setTimeout(function () {
        resetRepeatTimer = 0;
        didRepeat = false;
      }, 120);
    }
  }

  function start(ev) {
    if (btn.disabled) return;
    var isTouch = ev && ev.type === 'touchstart';
    if (isTouch) {
      lastTouchStartMs = nowMs();
    } else if (ev && ev.type === 'mousedown') {
      if (ev.button !== 0) return;
      if ((nowMs() - lastTouchStartMs) < 500) return;
      if (ev.cancelable) ev.preventDefault();
    }
    if (ev) ev.stopPropagation();
    stop();
    if (resetRepeatTimer) { clearTimeout(resetRepeatTimer); resetRepeatTimer = 0; }
    active = true;
    didRepeat = false;
    delayTimer = setTimeout(function () {
      delayTimer = 0;
      if (!active || btn.disabled) return;
      didRepeat = true;
      onStep();
      repeatTimer = setInterval(function () {
        if (!active || btn.disabled) {
          stop();
          return;
        }
        onStep();
      }, MZ_HOLD_REPEAT_INTERVAL_MS);
    }, MZ_HOLD_REPEAT_DELAY_MS);
  }

  function onContextMenu(ev) {
    if (active && ev && ev.cancelable) ev.preventDefault();
  }

  function onClick(ev) {
    ev.stopPropagation();
    if (didRepeat) {
      didRepeat = false;
      if (resetRepeatTimer) { clearTimeout(resetRepeatTimer); resetRepeatTimer = 0; }
      return;
    }
    if (!btn.disabled) {
      triggerMzHaptic('tap');
      onStep();
    }
  }

  btn.addEventListener('mousedown', start);
  btn.addEventListener('touchstart', start, { passive: true });
  btn.addEventListener('mouseup', stop);
  btn.addEventListener('mouseleave', stop);
  btn.addEventListener('touchend', stop, { passive: true });
  btn.addEventListener('touchcancel', stop, { passive: true });
  btn.addEventListener('contextmenu', onContextMenu);
  btn.addEventListener('click', onClick);

  return function cleanup() {
    stop();
    if (resetRepeatTimer) { clearTimeout(resetRepeatTimer); resetRepeatTimer = 0; }
    btn.removeEventListener('mousedown', start);
    btn.removeEventListener('touchstart', start);
    btn.removeEventListener('mouseup', stop);
    btn.removeEventListener('mouseleave', stop);
    btn.removeEventListener('touchend', stop);
    btn.removeEventListener('touchcancel', stop);
    btn.removeEventListener('contextmenu', onContextMenu);
    btn.removeEventListener('click', onClick);
  };
}

function buildZoomToolbar(controller, opts) {
  var doc = (opts && opts.doc) || document;
  var variant = (opts && opts.variant) || 'pill'; // 'pill' | 'inline'
  var cleanups = [];

  var bar = doc.createElement('div');
  bar.setAttribute('role', 'toolbar');
  bar.setAttribute('aria-label', 'Zoom controls');
  bar.setAttribute('data-testid', variant === 'inline' ? 'agy-mz-viewport-controls' : 'agy-mz-zoom-controls');
  bar.className = variant === 'inline' ? 'agy-mz-inline-bar' : 'agy-mz-toolbar';

  var stopBubble = function (ev) { ev.stopPropagation(); };
  bar.addEventListener('click', stopBubble);
  bar.addEventListener('dblclick', stopBubble);

  var outBtn = doc.createElement('button');
  outBtn.type = 'button';
  outBtn.className = variant === 'inline' ? 'agy-mz-inline-btn' : 'agy-mz-btn agy-mz-btn-step';
  outBtn.setAttribute('data-testid', 'agy-mz-zoom-out');
  outBtn.setAttribute('aria-label', 'Zoom out (-)');
  outBtn.title = 'Zoom out (-)';
  outBtn.textContent = '\u2212';

  var resetBtn = doc.createElement('button');
  resetBtn.type = 'button';
  resetBtn.className = variant === 'inline' ? 'agy-mz-inline-btn agy-mz-inline-readout' : 'agy-mz-btn agy-mz-btn-readout';
  resetBtn.setAttribute('data-testid', 'agy-mz-zoom-reset');
  resetBtn.title = 'Reset to fit (0)';
  resetBtn.textContent = '100%';

  var inBtn = doc.createElement('button');
  inBtn.type = 'button';
  inBtn.className = variant === 'inline' ? 'agy-mz-inline-btn' : 'agy-mz-btn agy-mz-btn-step';
  inBtn.setAttribute('data-testid', 'agy-mz-zoom-in');
  inBtn.setAttribute('aria-label', 'Zoom in (+)');
  inBtn.title = 'Zoom in (+)';
  inBtn.textContent = '+';

  bar.appendChild(outBtn);
  bar.appendChild(resetBtn);
  bar.appendChild(inBtn);

  var fitBtn = null;
  var actualBtn = null;

  if (variant === 'inline') {
    fitBtn = doc.createElement('button');
    fitBtn.type = 'button';
    fitBtn.className = 'agy-mz-inline-btn';
    fitBtn.setAttribute('data-testid', 'agy-mz-zoom-fit');
    fitBtn.setAttribute('aria-label', 'Fit to screen (0)');
    fitBtn.textContent = 'Fit';

    actualBtn = doc.createElement('button');
    actualBtn.type = 'button';
    actualBtn.className = 'agy-mz-inline-btn';
    actualBtn.setAttribute('data-testid', 'agy-mz-zoom-actual');
    actualBtn.setAttribute('aria-label', 'Actual size 1:1 (1)');
    actualBtn.textContent = '1:1';

    bar.appendChild(fitBtn);
    bar.appendChild(actualBtn);
  } else {
    var sep = doc.createElement('span');
    sep.className = 'agy-mz-sep';
    sep.setAttribute('aria-hidden', 'true');

    fitBtn = doc.createElement('button');
    fitBtn.type = 'button';
    fitBtn.className = 'agy-mz-btn agy-mz-btn-mode';
    fitBtn.setAttribute('data-testid', 'agy-mz-zoom-fit');
    fitBtn.setAttribute('aria-label', 'Toggle 1:1 / Fit');
    fitBtn.title = 'Toggle 1:1 / Fit (1)';
    fitBtn.textContent = '1:1';

    bar.appendChild(sep);
    bar.appendChild(fitBtn);
  }

  cleanups.push(attachHoldRepeat(outBtn, function () {
    controller.zoomByStep(-1, true);
  }));
  cleanups.push(attachHoldRepeat(inBtn, function () {
    controller.zoomByStep(1, true);
  }));

  var onResetClick = function (ev) {
    ev.stopPropagation();
    triggerMzHaptic('tap');
    controller.resetToFit(true);
  };
  var preventFocusSteal = function (ev) { ev.preventDefault(); };
  resetBtn.addEventListener('mousedown', preventFocusSteal);
  resetBtn.addEventListener('click', onResetClick);

  var onFitClick = function (ev) {
    ev.stopPropagation();
    triggerMzHaptic('tap');
    if (variant === 'inline') {
      controller.resetToFit(true);
    } else {
      controller.toggleActualOrFit(true);
    }
  };
  fitBtn.addEventListener('mousedown', preventFocusSteal);
  fitBtn.addEventListener('click', onFitClick);

  var onActualClick = null;
  if (actualBtn) {
    onActualClick = function (ev) {
      ev.stopPropagation();
      triggerMzHaptic('tap');
      var m = controller.measureMetrics();
      var target = mzComputeActualSizeScale(m);
      controller.zoomTo(target, undefined, undefined, true);
    };
    actualBtn.addEventListener('mousedown', preventFocusSteal);
    actualBtn.addEventListener('click', onActualClick);
  }

  function sync(st) {
    var s = st && Number.isFinite(st.scale) ? st.scale : 1;
    var minZ = (st && typeof st.minZoom === 'number' && Number.isFinite(st.minZoom)) ? st.minZoom : MZ_MIN_ZOOM;
    var pct = Math.round(s * 100);
    var atFit = st ? Boolean(st.atFit) : mzIsAtFit({ scale: s, tx: 0, ty: 0 });

    resetBtn.textContent = pct + '%';
    resetBtn.setAttribute('aria-label', 'Zoom ' + pct + '%, tap to reset to fit');
    outBtn.disabled = s <= minZ + 0.005;
    inBtn.disabled = s >= MZ_MAX_ZOOM - 0.005;

    if (resetBtn.classList) {
      if (!atFit) resetBtn.classList.add('agy-mz-active');
      else resetBtn.classList.remove('agy-mz-active');
    }

    if (variant === 'pill' && fitBtn) {
      fitBtn.textContent = atFit ? '1:1' : 'Fit';
      fitBtn.setAttribute('aria-label', atFit ? 'Zoom to 1:1 actual size' : 'Reset zoom to fit');
      if (fitBtn.classList) {
        if (!atFit) fitBtn.classList.add('agy-mz-active');
        else fitBtn.classList.remove('agy-mz-active');
      }
    }
  }

  sync(controller.getState());

  function destroy() {
    for (var i = 0; i < cleanups.length; i++) {
      try { cleanups[i](); } catch (_) {}
    }
    cleanups = [];
    try {
      bar.removeEventListener('click', stopBubble);
      bar.removeEventListener('dblclick', stopBubble);
      resetBtn.removeEventListener('mousedown', preventFocusSteal);
      resetBtn.removeEventListener('click', onResetClick);
      fitBtn.removeEventListener('mousedown', preventFocusSteal);
      fitBtn.removeEventListener('click', onFitClick);
      if (actualBtn && onActualClick) {
        actualBtn.removeEventListener('mousedown', preventFocusSteal);
        actualBtn.removeEventListener('click', onActualClick);
      }
      if (bar.parentNode) bar.parentNode.removeChild(bar);
    } catch (_) {}
  }

  return {
    el: bar,
    sync: sync,
    destroy: destroy
  };
}

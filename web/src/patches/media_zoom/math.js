/**
 * patches/media_zoom/math.js - Pure coordinate, pinch-anchor, pan-bounds,
 * double-tap, wheel, and inertia physics math for media zoom/pan.
 *
 * Coordinate convention:
 *   transform-origin: center center
 *   transform: translate3d(tx, ty, 0) scale(scale)
 *
 * A content point `p` (relative to stage center at scale=1) maps to screen
 * offset `q` (relative to stage center) via:
 *   q = scale * p + (tx, ty)
 */

function mzClamp(val, min, max) {
  if (!Number.isFinite(val)) return min;
  if (val < min) return min;
  if (val > max) return max;
  return val;
}

function mzClampZoom(scale, minZoom, maxZoom) {
  var lo = typeof minZoom === 'number' && Number.isFinite(minZoom) ? minZoom : MZ_MIN_ZOOM;
  var hi = typeof maxZoom === 'number' && Number.isFinite(maxZoom) ? maxZoom : MZ_MAX_ZOOM;
  return mzClamp(scale, lo, hi);
}

function mzGetNextZoomStep(currentScale, direction, steps, minZoom, maxZoom) {
  var list = Array.isArray(steps) && steps.length > 0 ? steps : MZ_ZOOM_STEPS;
  var lo = typeof minZoom === 'number' && Number.isFinite(minZoom) ? minZoom : list[0];
  var hi = typeof maxZoom === 'number' && Number.isFinite(maxZoom) ? maxZoom : list[list.length - 1];
  var eps = 0.015;
  var cur = Number.isFinite(currentScale) ? currentScale : 1;
  if (direction > 0) {
    for (var i = 0; i < list.length; i++) {
      if (list[i] > cur + eps && list[i] >= lo - 0.001 && list[i] <= hi + 0.001) {
        return mzClampZoom(list[i], lo, hi);
      }
    }
    return mzClampZoom(list[list.length - 1], lo, hi);
  }
  for (var j = list.length - 1; j >= 0; j--) {
    if (list[j] < cur - eps && list[j] >= lo - 0.001 && list[j] <= hi + 0.001) {
      return mzClampZoom(list[j], lo, hi);
    }
  }
  return mzClampZoom(list[0], lo, hi);
}

function mzComputePanBounds(stageW, stageH, baseW, baseH, scale) {
  var sw = Math.max(0, Number(stageW) || 0);
  var sh = Math.max(0, Number(stageH) || 0);
  var bw = Math.max(0, Number(baseW) || 0);
  var bh = Math.max(0, Number(baseH) || 0);
  var s = Number.isFinite(scale) && scale > 0 ? scale : 1;

  if (s <= 1.001 || sw <= 0 || sh <= 0 || bw <= 0 || bh <= 0) {
    return { maxX: 0, maxY: 0 };
  }

  var scaledW = bw * s;
  var scaledH = bh * s;

  var overflowX = scaledW - sw;
  var overflowY = scaledH - sh;

  var maxX = 0;
  var maxY = 0;

  if (overflowX > 1) {
    var padX = Math.min(16, Math.max(0, overflowX * 0.25));
    maxX = overflowX / 2 + padX;
  }
  if (overflowY > 1) {
    var padY = Math.min(16, Math.max(0, overflowY * 0.25));
    maxY = overflowY / 2 + padY;
  }

  return { maxX: maxX, maxY: maxY };
}

function mzClampPan(tx, ty, stageW, stageH, baseW, baseH, scale) {
  var bounds = mzComputePanBounds(stageW, stageH, baseW, baseH, scale);
  return {
    x: bounds.maxX > 0 ? mzClamp(tx, -bounds.maxX, bounds.maxX) : 0,
    y: bounds.maxY > 0 ? mzClamp(ty, -bounds.maxY, bounds.maxY) : 0,
    maxX: bounds.maxX,
    maxY: bounds.maxY
  };
}

function mzZoomAtPoint(state, targetScale, anchorX, anchorY, metrics, minZoom, maxZoom) {
  var s0 = Number.isFinite(state && state.scale) && state.scale > 0 ? state.scale : 1;
  var tx0 = Number.isFinite(state && state.tx) ? state.tx : 0;
  var ty0 = Number.isFinite(state && state.ty) ? state.ty : 0;
  var s1 = mzClampZoom(targetScale, minZoom, maxZoom);

  var ax = Number.isFinite(anchorX) ? anchorX : 0;
  var ay = Number.isFinite(anchorY) ? anchorY : 0;

  var ratio = s1 / s0;
  var rawTx = ax - ratio * (ax - tx0);
  var rawTy = ay - ratio * (ay - ty0);

  if (!metrics) {
    return { scale: s1, tx: s1 <= 1.001 ? 0 : rawTx, ty: s1 <= 1.001 ? 0 : rawTy };
  }

  var clamped = mzClampPan(rawTx, rawTy, metrics.stageW, metrics.stageH, metrics.baseW, metrics.baseH, s1);
  return {
    scale: s1,
    tx: clamped.x,
    ty: clamped.y
  };
}

function mzComputePinchTransform(startState, startMid, startDist, currMid, currDist, metrics, minZoom, maxZoom) {
  var s0 = Number.isFinite(startState && startState.scale) && startState.scale > 0 ? startState.scale : 1;
  var tx0 = Number.isFinite(startState && startState.tx) ? startState.tx : 0;
  var ty0 = Number.isFinite(startState && startState.ty) ? startState.ty : 0;

  var d0 = Math.max(1, Number(startDist) || 1);
  var d1 = Math.max(1, Number(currDist) || d0);
  var s1 = mzClampZoom(s0 * (d1 / d0), minZoom, maxZoom);

  var m0x = Number.isFinite(startMid && startMid.x) ? startMid.x : 0;
  var m0y = Number.isFinite(startMid && startMid.y) ? startMid.y : 0;
  var m1x = Number.isFinite(currMid && currMid.x) ? currMid.x : m0x;
  var m1y = Number.isFinite(currMid && currMid.y) ? currMid.y : m0y;

  // Keep the content point under startMid glued to currMid at scale s1.
  var ratio = s1 / s0;
  var rawTx = m1x - ratio * (m0x - tx0);
  var rawTy = m1y - ratio * (m0y - ty0);

  if (!metrics) {
    return { scale: s1, tx: s1 <= 1.001 ? 0 : rawTx, ty: s1 <= 1.001 ? 0 : rawTy };
  }

  var clamped = mzClampPan(rawTx, rawTy, metrics.stageW, metrics.stageH, metrics.baseW, metrics.baseH, s1);
  return {
    scale: s1,
    tx: clamped.x,
    ty: clamped.y
  };
}

function mzComputeActualSizeScale(metrics) {
  if (!metrics) return 2.5;
  var natW = Number(metrics.naturalW) || 0;
  var natH = Number(metrics.naturalH) || 0;
  var baseW = Number(metrics.baseW) || 0;
  var baseH = Number(metrics.baseH) || 0;

  var ratioW = natW > 0 && baseW > 0 ? natW / baseW : 0;
  var ratioH = natH > 0 && baseH > 0 ? natH / baseH : 0;
  var nativeRatio = Math.max(ratioW, ratioH);

  if (nativeRatio > 1.15) {
    return mzClampZoom(Math.round(nativeRatio * 100) / 100, 1.5, MZ_MAX_ZOOM);
  }
  return 2.5;
}

function mzComputeSmartDoubleTapScale(currentState, metrics) {
  var curScale = Number.isFinite(currentState && currentState.scale) ? currentState.scale : 1;
  var curTx = Number.isFinite(currentState && currentState.tx) ? currentState.tx : 0;
  var curTy = Number.isFinite(currentState && currentState.ty) ? currentState.ty : 0;

  // If zoomed in, zoomed out, or significantly panned, reset cleanly to Fit.
  if (curScale > 1.05 || curScale < 0.95 || Math.abs(curTx) > 4 || Math.abs(curTy) > 4) {
    return { targetScale: 1, isReset: true };
  }

  var target = 2.5;
  if (metrics) {
    var baseW = Number(metrics.baseW) || 0;
    var baseH = Number(metrics.baseH) || 0;
    var natW = Number(metrics.naturalW) || 0;
    var natH = Number(metrics.naturalH) || 0;
    var nativeRatio = (natW > 0 && baseW > 0) ? Math.max(natW / baseW, (natH > 0 && baseH > 0) ? natH / baseH : 0) : 0;
    var aspect = (baseW > 0 && baseH > 0) ? Math.max(baseW / baseH, baseH / baseW) : 1;

    if (nativeRatio >= 2.8) {
      target = mzClamp(Math.round(nativeRatio * 85) / 100, 2.5, 4.5);
    } else if (aspect >= 2.8) {
      // Wide Mermaid flowcharts or panoramas on narrow portrait screens.
      target = 3.5;
    }
  }

  return { targetScale: mzClampZoom(target), isReset: false };
}

function mzNormalizeWheelDelta(deltaY, deltaMode) {
  var dy = Number(deltaY) || 0;
  if (deltaMode === 1) dy *= 16;       // DOM_DELTA_LINE
  else if (deltaMode === 2) dy *= 240; // DOM_DELTA_PAGE
  return mzClamp(dy, -240, 240);
}

function mzComputeWheelScale(currentScale, deltaY, deltaMode, isPinchCtrl) {
  var dy = mzNormalizeWheelDelta(deltaY, deltaMode);
  var sensitivity = isPinchCtrl ? 0.008 : 0.0028;
  var factor = Math.exp(-dy * sensitivity);
  return mzClampZoom(currentScale * factor);
}

function mzStepInertia(state, vx, vy, dtMs, metrics) {
  var dt = mzClamp(Number(dtMs) || 16.67, 1, 64);
  var decay = Math.pow(MZ_INERTIA_FRICTION, dt / 16.67);

  var nextVx = (Number(vx) || 0) * decay;
  var nextVy = (Number(vy) || 0) * decay;

  var rawTx = (Number(state && state.tx) || 0) + nextVx * dt;
  var rawTy = (Number(state && state.ty) || 0) + nextVy * dt;

  var clamped = metrics
    ? mzClampPan(rawTx, rawTy, metrics.stageW, metrics.stageH, metrics.baseW, metrics.baseH, state.scale)
    : { x: rawTx, y: rawTy, maxX: Infinity, maxY: Infinity };

  if (Math.abs(clamped.x - rawTx) > 0.01) nextVx = 0;
  if (Math.abs(clamped.y - rawTy) > 0.01) nextVy = 0;

  var speed = Math.hypot(nextVx, nextVy);
  var done = speed < MZ_INERTIA_STOP_VELOCITY;

  return {
    tx: clamped.x,
    ty: clamped.y,
    vx: done ? 0 : nextVx,
    vy: done ? 0 : nextVy,
    done: done
  };
}

function mzTanh(x) {
  if (typeof Math.tanh === 'function') return Math.tanh(x);
  if (x > 19) return 1;
  if (x < -19) return -1;
  var e2 = Math.exp(2 * x);
  return (e2 - 1) / (e2 + 1);
}

function mzRubberBandAxis(val, limit, maxOvershoot) {
  var lim = Math.max(0, Number(limit) || 0);
  var maxO = Math.max(8, Number(maxOvershoot) || 56);
  if (val >= -lim && val <= lim) {
    return { val: val, clamped: val, overshot: false };
  }
  var sign = val > 0 ? 1 : -1;
  var excess = Math.abs(val) - lim;
  var damped = lim + maxO * mzTanh(excess / (maxO * 2.6));
  return { val: sign * damped, clamped: sign * lim, overshot: true };
}

function mzApplyRubberBandPan(tx, ty, stageW, stageH, baseW, baseH, scale, maxOvershoot) {
  var bounds = mzComputePanBounds(stageW, stageH, baseW, baseH, scale);
  var rx = mzRubberBandAxis(tx, bounds.maxX, maxOvershoot);
  var ry = mzRubberBandAxis(ty, bounds.maxY, maxOvershoot);
  return {
    x: rx.val,
    y: ry.val,
    clampedX: rx.clamped,
    clampedY: ry.clamped,
    overshot: rx.overshot || ry.overshot,
    maxX: bounds.maxX,
    maxY: bounds.maxY
  };
}

function mzRubberBandZoom(scale, minZoom, maxZoom) {
  var lo = typeof minZoom === 'number' && Number.isFinite(minZoom) ? minZoom : MZ_MIN_ZOOM;
  var hi = typeof maxZoom === 'number' && Number.isFinite(maxZoom) ? maxZoom : MZ_MAX_ZOOM;
  if (!Number.isFinite(scale)) return lo;
  if (scale < lo) {
    return lo - (lo * 0.25) * mzTanh((lo - scale) / Math.max(0.15, lo));
  }
  if (scale > hi) {
    return hi + (hi * 0.18) * mzTanh((scale - hi) / Math.max(1, hi * 0.5));
  }
  return scale;
}

function mzIsAtFit(state) {
  if (!state) return true;
  return Math.abs((state.scale || 1) - 1) <= 0.02 &&
    Math.abs(state.tx || 0) <= 2 &&
    Math.abs(state.ty || 0) <= 2;
}

function mzComputeSlideOffset(rawDx, stageW, canPrev, canNext) {
  var dx = Number(rawDx) || 0;
  var sw = Math.max(1, Number(stageW) || 360);
  if (dx > 0 && !canPrev) {
    return mzRubberBandAxis(dx, 0, Math.min(96, Math.max(48, sw * 0.22))).val;
  }
  if (dx < 0 && !canNext) {
    return mzRubberBandAxis(dx, 0, Math.min(96, Math.max(48, sw * 0.22))).val;
  }
  return dx;
}

function mzEvaluateSlideGesture(dx, velocityX, stageW, canPrev, canNext) {
  var d = Number(dx) || 0;
  var vx = Number(velocityX) || 0;
  var sw = Math.max(1, Number(stageW) || 360);
  if (Math.abs(d) < 1) return { commit: false, dir: 0 };
  // Swiping right (dx > 0) reveals previous (-1); swiping left (dx < 0) reveals next (+1).
  var dir = d > 0 ? -1 : 1;
  var allowed = dir === -1 ? Boolean(canPrev) : Boolean(canNext);
  if (!allowed) return { commit: false, dir: 0 };
  var distThreshold = Math.min(96, Math.max(56, sw * 0.22));
  var flickVel = typeof MZ_SLIDE_FLICK_VELOCITY === 'number' ? MZ_SLIDE_FLICK_VELOCITY : 0.38;
  var flickMinPx = typeof MZ_SLIDE_FLICK_MIN_PX === 'number' ? MZ_SLIDE_FLICK_MIN_PX : 24;
  var isDistPass = Math.abs(d) >= distThreshold;
  var isFlickPass = Math.abs(vx) >= flickVel && Math.abs(d) >= flickMinPx && (vx * d > 0);
  if (isDistPass || isFlickPass) {
    return { commit: true, dir: dir };
  }
  return { commit: false, dir: 0 };
}

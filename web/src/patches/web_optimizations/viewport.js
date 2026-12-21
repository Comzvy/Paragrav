/**
 * patches/web_optimizations/viewport.js - keep --agy-vvh and --agy-kb-inset
 * accurate while the Android soft keyboard opens/closes, and smoothly scroll
 * focused inputs into view above the keyboard.
 */
function installViewport(global, doc) {
  try {
    var rootEl = doc.documentElement;
    if (!rootEl) return;

    var maxSeenHeight = global.innerHeight || 0;
    var lastVvh = -1;
    var lastKbInset = -1;
    var lastKbOpen = null;
    var lastDesktop = null;
    var cachedDesktopMode = null;
    var lastOrientation = '';
    var lastNarrow = null;
    var lastSafeBottom = -1;
    var viewportRaf = 0;
    var metricsGeneration = 0;

    function isWindowsDesktopHost() {
      try {
        if (global.__AG_DESKTOP_PLATFORM__ === 'windows') return true;
        if (rootEl && rootEl.getAttribute('data-agy-desktop-platform') === 'windows') return true;
      } catch (_) {}
      return false;
    }

    function isInstantScrollPreferred() {
      try {
        if (rootEl && rootEl.getAttribute('data-agy-perf') === 'lite') return true;
        if (typeof global.__agLiteMotionEnabled === 'function' && global.__agLiteMotionEnabled()) return true;
        if (typeof global.matchMedia === 'function') {
          var mql = global.matchMedia('(prefers-reduced-motion: reduce)');
          if (mql && mql.matches) return true;
        }
      } catch (_) {}
      return false;
    }

    function applySafeInsets(insets) {
      if (isWindowsDesktopHost() || !rootEl || !rootEl.style) return;
      var rawBottom = insets && typeof insets.bottom === 'number'
        ? insets.bottom
        : (insets ? Number(insets.bottom) : 0);
      var bottom = isFinite(rawBottom) && rawBottom > 0 ? Math.round(rawBottom) : 0;
      if (bottom === lastSafeBottom) return;
      lastSafeBottom = bottom;
      rootEl.style.setProperty('--agy-safe-bottom', bottom + 'px');
      if (bottom > 0) {
        rootEl.setAttribute('data-agy-edge-bottom', 'true');
      } else {
        rootEl.removeAttribute('data-agy-edge-bottom');
      }
      global.__AG_SAFE_INSETS__ = { bottom: bottom };
    }

    global.__agSetSafeInsets = applySafeInsets;
    if (global.__AG_SAFE_INSETS__) {
      applySafeInsets(global.__AG_SAFE_INSETS__);
    }

    function readDesktopMode(forceRefresh) {
      if (isWindowsDesktopHost()) {
        cachedDesktopMode = true;
        return true;
      }
      if (!forceRefresh && cachedDesktopMode !== null) {
        return cachedDesktopMode;
      }
      var isDesktop = true;
      try {
        if (global.Android && typeof global.Android.isDesktopMode === 'function') {
          isDesktop = Boolean(global.Android.isDesktopMode());
        } else if (global.localStorage) {
          var savedDesktop = global.localStorage.getItem('ag_desktop_mode');
          isDesktop = savedDesktop === null ? true : savedDesktop === 'true';
        }
      } catch (_) {}
      cachedDesktopMode = isDesktop;
      return isDesktop;
    }

    function isElementVisibleInViewport(el, vvhHint) {
      if (!el || typeof el.getBoundingClientRect !== 'function') return false;
      try {
        var r = el.getBoundingClientRect();
        if (!r || r.height <= 0 || r.width <= 0) return false;
        var vv = global.visualViewport;
        var limitH = (typeof vvhHint === 'number' && vvhHint > 0)
          ? vvhHint
          : (lastVvh > 0 ? lastVvh : (vv && vv.height ? Math.round(vv.height) : (global.innerHeight || 0)));
        if (limitH <= 0) return false;
        if (r.top < 8 || r.bottom > limitH - 8) return false;
        var cur = el.parentElement;
        while (cur && cur !== doc.body && cur !== doc.documentElement) {
          if (cur.scrollHeight > cur.clientHeight + 2 && typeof cur.getBoundingClientRect === 'function') {
            var pr = cur.getBoundingClientRect();
            if (pr && pr.height > 0 && (r.top < pr.top + 4 || r.bottom > pr.bottom - 4)) {
              return false;
            }
            break;
          }
          cur = cur.parentElement;
        }
        return true;
      } catch (_) {
        return false;
      }
    }

    global.__agIsElementVisibleInViewport = isElementVisibleInViewport;

    function updateViewportMetrics() {
      viewportRaf = 0;
      var vv = global.visualViewport;
      var vvh = vv && vv.height ? Math.round(vv.height) : (global.innerHeight || 0);
      var vw = vv && vv.width ? Math.round(vv.width) : (global.innerWidth || 0);
      var winDesktop = isWindowsDesktopHost();
      var winW = global.innerWidth || vw;
      var winH = Math.max(global.innerHeight || 0, vvh);
      metricsGeneration++;
      global.__agViewportMetrics = {
        width: vw,
        height: vvh,
        winWidth: winW,
        winHeight: winH,
        generation: metricsGeneration
      };
      if (winDesktop) {
        maxSeenHeight = winH;
      } else if (winH > maxSeenHeight) {
        maxSeenHeight = winH;
      }
      var kbInset = winDesktop ? 0 : Math.max(0, (maxSeenHeight || winH) - vvh);
      var kbOpen = !winDesktop && kbInset > 110;

      if (vvh !== lastVvh) {
        lastVvh = vvh;
        rootEl.style.setProperty('--agy-vvh', vvh + 'px');
      }
      if (kbInset !== lastKbInset) {
        lastKbInset = kbInset;
        rootEl.style.setProperty('--agy-kb-inset', kbInset + 'px');
      }
      var kbChanged = kbOpen !== lastKbOpen;
      if (kbChanged) {
        lastKbOpen = kbOpen;
        if (kbOpen) {
          rootEl.setAttribute('data-agy-kb-open', 'true');
        } else {
          rootEl.removeAttribute('data-agy-kb-open');
        }
      }

      var isDesktop = readDesktopMode(false);
      if (isDesktop !== lastDesktop) {
        lastDesktop = isDesktop;
        if (isDesktop) {
          rootEl.setAttribute('data-agy-desktop-mode', 'true');
        } else {
          rootEl.removeAttribute('data-agy-desktop-mode');
        }
      }

      var orientation = vvh >= vw ? 'portrait' : 'landscape';
      if (orientation !== lastOrientation) {
        lastOrientation = orientation;
        rootEl.setAttribute('data-agy-orientation', orientation);
      }
      var isNarrow = vw > 0 && vw < 768;
      if (isNarrow !== lastNarrow) {
        lastNarrow = isNarrow;
        if (isNarrow) {
          rootEl.setAttribute('data-agy-narrow', 'true');
        } else {
          rootEl.removeAttribute('data-agy-narrow');
        }
      }

      if (kbOpen && kbChanged && doc.activeElement) {
        var activeTarget = doc.activeElement;
        var tag = (activeTarget.tagName || '').toLowerCase();
        var isEditable = tag === 'textarea' || tag === 'input' || activeTarget.isContentEditable;
        if (isEditable && typeof activeTarget.scrollIntoView === 'function') {
          var scrollIfObscured = function () {
            try {
              if (doc.activeElement === activeTarget &&
                  activeTarget.isConnected !== false &&
                  !isElementVisibleInViewport(activeTarget, lastVvh)) {
                activeTarget.scrollIntoView({ block: 'nearest', behavior: isInstantScrollPreferred() ? 'auto' : 'smooth' });
              }
            } catch (_) {}
          };
          if (typeof global.requestAnimationFrame === 'function') {
            global.requestAnimationFrame(scrollIfObscured);
          } else {
            setTimeout(scrollIfObscured, 16);
          }
        }
      }
    }

    function updateViewportImmediate() {
      if (viewportRaf && typeof global.cancelAnimationFrame === 'function') {
        try { global.cancelAnimationFrame(viewportRaf); } catch (_) {}
        viewportRaf = 0;
      }
      updateViewportMetrics();
    }

    function scheduleViewportUpdate() {
      if (viewportRaf) return;
      if (typeof global.requestAnimationFrame === 'function') {
        viewportRaf = global.requestAnimationFrame(updateViewportMetrics);
      } else {
        updateViewportMetrics();
      }
    }

    updateViewportMetrics();

    if (global.visualViewport) {
      global.visualViewport.addEventListener('resize', updateViewportImmediate, { passive: true });
      global.visualViewport.addEventListener('scroll', scheduleViewportUpdate, { passive: true });
    }
    global.addEventListener('resize', updateViewportImmediate, { passive: true });
    global.addEventListener('orientationchange', function () {
      maxSeenHeight = 0;
      setTimeout(updateViewportMetrics, 150);
    }, { passive: true });
    if (doc && typeof doc.addEventListener === 'function') {
      doc.addEventListener('visibilitychange', function () {
        if (doc.visibilityState === 'visible') {
          readDesktopMode(true);
          scheduleViewportUpdate();
        }
      }, { passive: true });
    }
    global.addEventListener('storage', function (ev) {
      if (ev && ev.key === 'ag_desktop_mode') {
        readDesktopMode(true);
        scheduleViewportUpdate();
      }
    }, { passive: true });
  } catch (e) {}
}


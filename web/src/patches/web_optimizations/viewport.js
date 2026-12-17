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
    var lastOrientation = '';
    var lastNarrow = null;
    var viewportRaf = 0;

    function updateViewportMetrics() {
      viewportRaf = 0;
      var vv = global.visualViewport;
      var vvh = vv && vv.height ? Math.round(vv.height) : (global.innerHeight || 0);
      var vw = vv && vv.width ? Math.round(vv.width) : (global.innerWidth || 0);
      var winH = Math.max(global.innerHeight || 0, vvh);
      if (winH > maxSeenHeight) {
        maxSeenHeight = winH;
      }
      var kbInset = Math.max(0, (maxSeenHeight || winH) - vvh);
      var kbOpen = kbInset > 110;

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

      var isDesktop = true;
      try {
        if (global.Android && typeof global.Android.isDesktopMode === 'function') {
          isDesktop = Boolean(global.Android.isDesktopMode());
        } else if (global.localStorage) {
          var savedDesktop = global.localStorage.getItem('ag_desktop_mode');
          isDesktop = savedDesktop === null ? true : savedDesktop === 'true';
        }
      } catch (_) {}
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
        var tag = (doc.activeElement.tagName || '').toLowerCase();
        var isEditable = tag === 'textarea' || tag === 'input' || doc.activeElement.isContentEditable;
        if (isEditable && typeof doc.activeElement.scrollIntoView === 'function') {
          setTimeout(function () {
            try {
              doc.activeElement.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
            } catch (_) {}
          }, 60);
        }
      }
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
      global.visualViewport.addEventListener('resize', scheduleViewportUpdate, { passive: true });
      global.visualViewport.addEventListener('scroll', scheduleViewportUpdate, { passive: true });
    }
    global.addEventListener('resize', scheduleViewportUpdate, { passive: true });
    global.addEventListener('orientationchange', function () {
      maxSeenHeight = 0;
      setTimeout(updateViewportMetrics, 150);
    }, { passive: true });
  } catch (e) {}
}


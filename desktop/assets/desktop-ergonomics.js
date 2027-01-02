/**
 * Paragrav Desktop (Windows 11) Ergonomics & Native Workbench Runtime
 *
 * Transforms Paragrav's web workbench into a native Windows 11 desktop app
 * without modifying upstream web/ files:
 *   - Unified 38px integrated Win11 titlebar controls + Aero Snap drag
 *   - 24px bottom desktop status bar (Workspace, Core/Gateway health, Model,
 *     Zoom, Theme quick-toggle, Shortcuts ?)
 *   - Global keyboard shortcuts (__agDesktopShortcut + DOM fallback) & Ctrl+/ modal
 *   - Neutralizes mobile swipe-dismiss & sheet handles; adds desktop 'x' close
 *     buttons and capture-phase Escape dismissal to every Paragrav modal
 *   - Scoped Android/mobile terminology & LiteRT/NPU/QR scrubber (never touches chat)
 *   - Resizable left sidebar & right panel persistence via desktopSetPref
 *   - Prevents false soft-keyboard state & disables mobile terminal keybar
 */
(function (global, doc) {
  'use strict';

  if (global.__agDesktopErgonomics && global.__agDesktopErgonomics.__installed) {
    return;
  }

  var rootEl = doc && doc.documentElement;
  var isDirectRemoteClient = Boolean(global.__AG_DIRECT_REMOTE__ === true);
  var isLanRemoteClient = Boolean(global.__AG_LAN_REMOTE_CLIENT__ === true || isDirectRemoteClient);
  var isLanMobileTouch = Boolean((isLanRemoteClient && !global.__AG_DESKTOP_PLATFORM__) || isDirectRemoteClient);
  function isNativeTitlebar() {
    return Boolean(global.__AG_NATIVE_TITLEBAR__ === true);
  }
  function bridge() {
    return global.Android || global.AndroidBridge || global.Paragrav || null;
  }
  function tok() {
    return typeof global.__AG_NATIVE_BRIDGE_TOKEN__ === 'string'
      ? global.__AG_NATIVE_BRIDGE_TOKEN__
      : '';
  }
  function isStandalonePage() {
    return Boolean(doc && doc.body && doc.body.getAttribute('data-paragrav-standalone') === '1');
  }

  if (rootEl) {
    if (!isLanMobileTouch) {
      rootEl.setAttribute('data-agy-desktop-platform', 'windows');
      rootEl.setAttribute('data-agy-desktop-mode', 'true');
      rootEl.setAttribute('data-agy-native-titlebar', isNativeTitlebar() ? 'true' : 'false');
    } else {
      rootEl.removeAttribute('data-agy-desktop-platform');
      rootEl.removeAttribute('data-agy-desktop-mode');
      rootEl.removeAttribute('data-agy-native-titlebar');
      rootEl.setAttribute('data-agy-lan-remote-mobile', 'true');
      if (isDirectRemoteClient) {
        rootEl.setAttribute('data-agy-direct-remote', 'true');
      }
    }
    try {
      var b0 = bridge();
      var hasVoice = !!(b0 && typeof b0.isVoiceRecognitionAvailable === 'function' && b0.isVoiceRecognitionAvailable());
      if (!hasVoice) {
        rootEl.setAttribute('data-agy-voice-unavailable', '1');
      }
    } catch (_) {
      rootEl.setAttribute('data-agy-voice-unavailable', '1');
    }
  }

  // --------------------------------------------------------------------------
  // 1. Neutralize mobile swipe-dismiss & sheet handle attachment
  //    (preserves destroy() + dismissAnimated() contract expected by all 4 modals)
  // --------------------------------------------------------------------------
  function desktopSwipeNoop(_backdrop, _sheet, onClose, opts) {
    var dismissed = false;
    var canDismissFn = opts && typeof opts.canDismiss === 'function' ? opts.canDismiss : null;
    return {
      destroy: function () {
        dismissed = true;
      },
      dismissAnimated: function () {
        if (dismissed) return;
        if (canDismissFn) {
          try {
            if (!canDismissFn()) return;
          } catch (_) {}
        }
        dismissed = true;
        if (typeof onClose === 'function') {
          try { onClose(); } catch (_) {}
        }
      }
    };
  }
  if (!isLanMobileTouch) {
    try {
      Object.defineProperty(global, '__agAttachSwipeDismiss', {
        configurable: true,
        enumerable: true,
        get: function () { return desktopSwipeNoop; },
        set: function () { /* Intentionally blocked on Windows desktop */ }
      });
    } catch (_) {
      global.__agAttachSwipeDismiss = desktopSwipeNoop;
    }
  }

  // --------------------------------------------------------------------------
  // 2. Soft-keyboard suppression & mobile terminal toolbar disabling
  // --------------------------------------------------------------------------
  var clearingKb = false;
  function clearKeyboardState() {
    if (!rootEl || clearingKb || isLanMobileTouch) return;
    clearingKb = true;
    try {
      if (rootEl.hasAttribute('data-agy-kb-open')) {
        rootEl.removeAttribute('data-agy-kb-open');
      }
      if (rootEl.style) {
        if (rootEl.style.getPropertyValue('--agy-kb-inset') !== '0px') {
          rootEl.style.setProperty('--agy-kb-inset', '0px');
        }
        var h = global.innerHeight || 0;
        if (h > 0) {
          rootEl.style.setProperty('--agy-vvh', h + 'px');
        }
      }
      if (rootEl.getAttribute('data-agy-desktop-mode') !== 'true') {
        rootEl.setAttribute('data-agy-desktop-mode', 'true');
      }
    } catch (_) {
    } finally {
      clearingKb = false;
    }
  }
  clearKeyboardState();

  if (rootEl && !isLanMobileTouch && typeof global.MutationObserver === 'function') {
    try {
      var attrObserver = new global.MutationObserver(function () {
        if (clearingKb) return;
        var kbInset = rootEl.style && rootEl.style.getPropertyValue('--agy-kb-inset');
        if (
          rootEl.hasAttribute('data-agy-kb-open') ||
          rootEl.getAttribute('data-agy-desktop-mode') !== 'true' ||
          (kbInset && kbInset !== '0px')
        ) {
          clearKeyboardState();
        }
      });
      attrObserver.observe(rootEl, {
        attributes: true,
        attributeFilter: ['data-agy-kb-open', 'style', 'data-agy-desktop-mode']
      });
    } catch (_) {}
  }

  var resizeRaf = 0;
  function onResize() {
    clearKeyboardState();
    if (resizeRaf) return;
    if (typeof global.requestAnimationFrame === 'function') {
      resizeRaf = global.requestAnimationFrame(function () {
        resizeRaf = 0;
        clearKeyboardState();
        try {
          enforceTopbarClearance();
          clampUsageFlyoutIntoViewport();
        } catch (_) {}
      });
    } else {
      try {
        enforceTopbarClearance();
        clampUsageFlyoutIntoViewport();
      } catch (_) {}
    }
  }
  if (typeof global.addEventListener === 'function') {
    global.addEventListener('resize', onResize, { passive: true });
    if (global.visualViewport && typeof global.visualViewport.addEventListener === 'function') {
      global.visualViewport.addEventListener('resize', onResize, { passive: true });
    }
  }

  var terminalToolbarDisabled = false;
  function disableMobileTerminalToolbar() {
    if (isLanMobileTouch) return false;
    if (global.__agTerminalMobile && typeof global.__agTerminalMobile.setToolbarEnabled === 'function') {
      try {
        global.__agTerminalMobile.setToolbarEnabled(false);
        terminalToolbarDisabled = true;
        return true;
      } catch (_) {}
    }
    return false;
  }

  // --------------------------------------------------------------------------
  // 3. Integrated 38px Windows 11 Window Controls & Titlebar Drag Region
  // --------------------------------------------------------------------------
  var windowState = {
    maximized: false,
    fullscreen: false,
    zoomFactor: 1.0,
    nativeTitlebar: isNativeTitlebar(),
    minimizeToTray: false
  };

  function svgGlyph(kind) {
    if (kind === 'min') {
      return '<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M1 5.5h8" stroke="currentColor" stroke-width="1.1" stroke-linecap="square"/></svg>';
    }
    if (kind === 'restore') {
      return '<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M3 1.5h5.5V7M1.5 3h5.5v5.5H1.5z" fill="none" stroke="currentColor" stroke-width="1.1"/></svg>';
    }
    if (kind === 'max') {
      return '<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><rect x="1.5" y="1.5" width="7" height="7" fill="none" stroke="currentColor" stroke-width="1.1"/></svg>';
    }
    return '<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M1.5 1.5l7 7M8.5 1.5l-7 7" stroke="currentColor" stroke-width="1.15" stroke-linecap="square"/></svg>';
  }

  function updateWindowControlsUI() {
    if (!doc) return;
    if (rootEl) {
      rootEl.setAttribute('data-agy-native-titlebar', windowState.nativeTitlebar ? 'true' : 'false');
    }
    var maxBtn = doc.getElementById('agy-win-max');
    if (maxBtn) {
      var isMax = Boolean(windowState.maximized || windowState.fullscreen);
      maxBtn.innerHTML = svgGlyph(isMax ? 'restore' : 'max');
      maxBtn.title = isMax ? 'Restore' : 'Maximize';
      maxBtn.setAttribute('aria-label', isMax ? 'Restore window' : 'Maximize window');
    }
    updateStatusBarZoom();
  }

  function applyWindowState(next) {
    if (!next || typeof next !== 'object') return;
    if (typeof next.maximized === 'boolean') windowState.maximized = next.maximized;
    if (typeof next.fullscreen === 'boolean') windowState.fullscreen = next.fullscreen;
    if (typeof next.zoomFactor === 'number' && next.zoomFactor > 0) windowState.zoomFactor = next.zoomFactor;
    if (typeof next.nativeTitlebar === 'boolean') windowState.nativeTitlebar = next.nativeTitlebar;
    if (typeof next.minimizeToTray === 'boolean') windowState.minimizeToTray = next.minimizeToTray;
    updateWindowControlsUI();
    updateAppMenuZoomLabels();
  }

  function clampZoomFactor(z) {
    var n = Number(z);
    if (!isFinite(n) || n <= 0) return 1.0;
    return Math.round(Math.max(0.5, Math.min(2.0, n)) * 100) / 100;
  }

  function setDesktopZoom(targetFactor) {
    var next = clampZoomFactor(targetFactor);
    var b = bridge();
    if (b && typeof b.desktopSetZoom === 'function') {
      try {
        var raw = b.desktopSetZoom(tok(), next);
        if (raw) {
          var parsed = JSON.parse(raw);
          if (parsed && typeof parsed.zoomFactor === 'number' && parsed.zoomFactor > 0) {
            next = clampZoomFactor(parsed.zoomFactor);
          }
        }
      } catch (_) {}
    }
    windowState.zoomFactor = next;
    updateWindowControlsUI();
    updateAppMenuZoomLabels();
    try {
      if (typeof global.dispatchEvent === 'function' && typeof global.CustomEvent === 'function') {
        global.dispatchEvent(new global.CustomEvent('paragrav:window-state', {
          detail: {
            maximized: windowState.maximized,
            fullscreen: windowState.fullscreen,
            zoomFactor: windowState.zoomFactor,
            nativeTitlebar: windowState.nativeTitlebar
          }
        }));
      }
    } catch (_) {}
    return next;
  }

  function adjustDesktopZoom(delta) {
    var base = windowState.zoomFactor || 1.0;
    return setDesktopZoom(base + Number(delta || 0));
  }

  // --------------------------------------------------------------------------
  // 3a. Top-Left Paragrav App Menu & Flyout Submenus (Item #10)
  // --------------------------------------------------------------------------
  var appMenuState = {
    open: false,
    triggerEl: null,
    menuEl: null,
    submenuEl: null,
    activeSubmenu: '',
    closeTimer: 0
  };

  function currentZoomPercentText() {
    return Math.round((windowState.zoomFactor || 1.0) * 100) + '%';
  }

  function updateAppMenuZoomLabels() {
    if (!doc) return;
    var pct = currentZoomPercentText();
    var mainBadge = doc.getElementById('agy-app-menu-zoom-badge');
    if (mainBadge) mainBadge.textContent = pct;
    var resetBadge = doc.getElementById('agy-app-submenu-reset-badge');
    if (resetBadge) resetBadge.textContent = pct;
  }

  function closeAppSubmenu() {
    if (appMenuState.submenuEl && appMenuState.submenuEl.parentNode) {
      appMenuState.submenuEl.parentNode.removeChild(appMenuState.submenuEl);
    }
    appMenuState.submenuEl = null;
    appMenuState.activeSubmenu = '';
    if (appMenuState.menuEl) {
      var actItems = appMenuState.menuEl.querySelectorAll('.agy-app-menu-item.active');
      for (var i = 0; i < actItems.length; i++) {
        actItems[i].classList.remove('active');
      }
    }
  }

  function closeAppMenu() {
    if (appMenuState.closeTimer) {
      global.clearTimeout(appMenuState.closeTimer);
      appMenuState.closeTimer = 0;
    }
    closeAppSubmenu();
    var wasOpen = appMenuState.open;
    if (appMenuState.menuEl && appMenuState.menuEl.parentNode) {
      appMenuState.menuEl.parentNode.removeChild(appMenuState.menuEl);
    }
    if (appMenuState.triggerEl) {
      appMenuState.triggerEl.setAttribute('aria-expanded', 'false');
    }
    appMenuState.menuEl = null;
    appMenuState.triggerEl = null;
    appMenuState.open = false;
    return wasOpen;
  }

  function cancelAppSubmenuClose() {
    if (appMenuState.closeTimer) {
      global.clearTimeout(appMenuState.closeTimer);
      appMenuState.closeTimer = 0;
    }
  }

  function scheduleAppSubmenuClose() {
    cancelAppSubmenuClose();
    appMenuState.closeTimer = global.setTimeout(function () {
      appMenuState.closeTimer = 0;
      closeAppSubmenu();
    }, 180);
  }

  function buildAppMenuItem(opts) {
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-app-menu-item';
    btn.setAttribute('role', 'menuitem');
    if (opts.testId) btn.setAttribute('data-testid', opts.testId);

    var lbl = doc.createElement('span');
    lbl.textContent = opts.label;
    btn.appendChild(lbl);

    if (opts.rightText || opts.badgeText || opts.chevron) {
      var r = doc.createElement('span');
      r.className = 'agy-app-menu-item-right';
      if (opts.badgeText) {
        var bdg = doc.createElement('span');
        bdg.className = 'agy-app-menu-badge';
        if (opts.badgeId) bdg.id = opts.badgeId;
        bdg.textContent = opts.badgeText;
        r.appendChild(bdg);
      }
      if (opts.rightText) {
        var rt = doc.createElement('span');
        rt.textContent = opts.rightText;
        r.appendChild(rt);
      }
      if (opts.chevron) {
        var chev = doc.createElement('span');
        chev.setAttribute('aria-hidden', 'true');
        chev.textContent = '\u203a';
        chev.style.fontSize = '15px';
        chev.style.lineHeight = '1';
        r.appendChild(chev);
      }
      btn.appendChild(r);
    }

    if (typeof opts.onClick === 'function') {
      btn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        opts.onClick();
      });
    }
    return btn;
  }

  function openAppSubmenu(kind, parentRow) {
    if (!doc || !doc.body || !appMenuState.menuEl || !parentRow) return;
    cancelAppSubmenuClose();
    if (appMenuState.activeSubmenu === kind && appMenuState.submenuEl) return;
    closeAppSubmenu();

    parentRow.classList.add('active');
    var sub = doc.createElement('div');
    sub.className = 'agy-app-submenu';
    sub.id = 'agy-app-submenu-' + kind;
    sub.setAttribute('role', 'menu');
    sub.setAttribute('data-testid', 'agy-app-submenu-' + kind);
    sub.addEventListener('mouseenter', cancelAppSubmenuClose);
    sub.addEventListener('mouseleave', scheduleAppSubmenuClose);

    if (kind === 'file') {
      sub.appendChild(buildAppMenuItem({
        label: 'New Conversation',
        rightText: 'Ctrl+N',
        testId: 'agy-menu-new-conversation',
        onClick: function () {
          closeAppMenu();
          if (isStandalonePage()) {
            clickFirst(['#btn-new-thread', '#btn-new-chat', '.nav-btn[data-tab="chat"]']);
          } else {
            handleDesktopShortcut('new-conversation');
          }
        }
      }));
      sub.appendChild(buildAppMenuItem({
        label: 'Open Workspace Folder...',
        testId: 'agy-menu-open-workspace',
        onClick: function () {
          closeAppMenu();
          if (global.dialog && typeof global.dialog.showOpenDialog === 'function') {
            global.dialog.showOpenDialog().then(function (picked) {
              if (picked) {
                var span = doc.getElementById('agy-sb-workspace-text');
                if (span) span.textContent = shortenWorkspace(picked);
                var wsBtn = doc.getElementById('agy-sb-workspace');
                if (wsBtn) wsBtn.title = 'Workspace: ' + picked + ' (click to change)';
              }
            });
          }
        }
      }));
      sub.appendChild(buildAppMenuItem({
        label: 'Settings',
        rightText: 'Ctrl+,',
        testId: 'agy-menu-settings',
        onClick: function () {
          closeAppMenu();
          if (isStandalonePage()) {
            clickFirst(['.nav-btn[data-tab="settings"]']);
          } else {
            handleDesktopShortcut('settings');
          }
        }
      }));
      sub.appendChild(buildAppMenuItem({
        label: 'Toggle Fullscreen',
        rightText: 'F11',
        testId: 'agy-menu-fullscreen',
        onClick: function () {
          closeAppMenu();
          var b = bridge();
          if (b && typeof b.desktopToggleFullscreen === 'function') {
            var fs = b.desktopToggleFullscreen(tok());
            if (typeof fs === 'boolean') {
              windowState.fullscreen = fs;
              updateWindowControlsUI();
            }
          }
        }
      }));
      sub.appendChild(buildAppMenuItem({
        label: 'Developer Tools',
        rightText: 'F12',
        testId: 'agy-menu-devtools',
        onClick: function () {
          closeAppMenu();
          var b = bridge();
          if (b && typeof b.desktopOpenDevTools === 'function') {
            b.desktopOpenDevTools(tok());
          }
        }
      }));
      var sep = doc.createElement('div');
      sep.className = 'agy-app-menu-sep';
      sub.appendChild(sep);
      sub.appendChild(buildAppMenuItem({
        label: 'Quit',
        testId: 'agy-menu-quit',
        onClick: function () {
          closeAppMenu();
          var b = bridge();
          if (b && typeof b.desktopClose === 'function') {
            b.desktopClose(tok());
          }
        }
      }));
    } else if (kind === 'zoom') {
      sub.appendChild(buildAppMenuItem({
        label: 'Zoom In',
        rightText: 'Ctrl++',
        testId: 'agy-menu-zoom-in',
        onClick: function () {
          adjustDesktopZoom(0.10);
        }
      }));
      sub.appendChild(buildAppMenuItem({
        label: 'Zoom Out',
        rightText: 'Ctrl+-',
        testId: 'agy-menu-zoom-out',
        onClick: function () {
          adjustDesktopZoom(-0.10);
        }
      }));
      sub.appendChild(buildAppMenuItem({
        label: 'Reset Zoom',
        badgeText: currentZoomPercentText(),
        badgeId: 'agy-app-submenu-reset-badge',
        rightText: 'Ctrl+0',
        testId: 'agy-menu-zoom-reset',
        onClick: function () {
          setDesktopZoom(1.0);
        }
      }));
    }

    doc.body.appendChild(sub);
    var menuRect = appMenuState.menuEl.getBoundingClientRect ? appMenuState.menuEl.getBoundingClientRect() : { right: 244, left: 8 };
    var rowRect = parentRow.getBoundingClientRect ? parentRow.getBoundingClientRect() : { top: 44 };
    var subW = sub.offsetWidth || 224;
    var subH = sub.offsetHeight || 160;
    var vw = global.innerWidth || 1280;
    var vh = global.innerHeight || 800;

    var left = menuRect.right + 4;
    if (left + subW > vw - 8) {
      left = Math.max(8, menuRect.left - subW - 4);
    }
    var top = Math.max(42, Math.min(rowRect.top - 5, vh - subH - 32));
    sub.style.left = Math.round(left) + 'px';
    sub.style.top = Math.round(top) + 'px';

    appMenuState.submenuEl = sub;
    appMenuState.activeSubmenu = kind;
  }

  function openAppMenu(triggerEl) {
    if (!doc || !doc.body || !triggerEl) return;
    closeAppMenu();

    // Sync latest window zoom state on open
    try {
      var b0 = bridge();
      if (b0 && typeof b0.desktopGetWindowState === 'function') {
        var raw = b0.desktopGetWindowState(tok());
        if (raw) {
          var parsed = JSON.parse(raw);
          if (parsed && typeof parsed === 'object' && parsed.ok !== false) {
            if (typeof parsed.zoomFactor === 'number' && parsed.zoomFactor > 0) {
              windowState.zoomFactor = clampZoomFactor(parsed.zoomFactor);
            }
          }
        }
      }
    } catch (_) {}

    var menu = doc.createElement('div');
    menu.id = 'agy-app-menu';
    menu.className = 'agy-app-menu';
    menu.setAttribute('role', 'menu');
    menu.setAttribute('aria-label', 'Paragrav application menu');
    menu.setAttribute('data-testid', 'agy-app-menu');
    menu.setAttribute('data-agy-desktop-native', '1');

    var fileRow = buildAppMenuItem({
      label: 'File',
      chevron: true,
      testId: 'agy-menu-file',
      onClick: function () { openAppSubmenu('file', fileRow); }
    });
    fileRow.addEventListener('mouseenter', function () { openAppSubmenu('file', fileRow); });
    fileRow.addEventListener('mouseleave', scheduleAppSubmenuClose);

    var zoomRow = buildAppMenuItem({
      label: 'Zoom',
      badgeText: currentZoomPercentText(),
      badgeId: 'agy-app-menu-zoom-badge',
      chevron: true,
      testId: 'agy-menu-zoom',
      onClick: function () { openAppSubmenu('zoom', zoomRow); }
    });
    zoomRow.addEventListener('mouseenter', function () { openAppSubmenu('zoom', zoomRow); });
    zoomRow.addEventListener('mouseleave', scheduleAppSubmenuClose);

    var sep = doc.createElement('div');
    sep.className = 'agy-app-menu-sep';

    var verRow = doc.createElement('div');
    verRow.className = 'agy-app-menu-version';
    verRow.setAttribute('role', 'presentation');
    verRow.setAttribute('data-testid', 'agy-menu-version');
    var cfgVer = (global.__APP_CONFIG__ && global.__APP_CONFIG__.appVersion) ? String(global.__APP_CONFIG__.appVersion).replace(/^v/i, '') : '';
    var cfgCore = (global.__APP_CONFIG__ && global.__APP_CONFIG__.coreVersion) ? String(global.__APP_CONFIG__.coreVersion).replace(/^v/i, '') : '';
    verRow.textContent = (cfgVer && cfgCore)
      ? ('Version ' + cfgVer + ' (Core ' + cfgCore + ')')
      : 'Version 1.1.6-rc.17 (Core 2.43.1)';

    var updateRow = buildAppMenuItem({
      label: 'Check for Updates',
      testId: 'agy-menu-check-updates',
      onClick: function () {
        closeAppMenu();
        var hdrs = { 'Content-Type': 'application/json' };
        var t = tok();
        if (t) hdrs['X-Paragrav-Bridge-Token'] = t;
        if (typeof global.fetch === 'function') {
          global.fetch('/__paragrav_updates/check', {
            method: 'POST',
            headers: hdrs,
            credentials: 'same-origin'
          }).then(function (r) { return r.json(); }).then(function (st) {
            var msg = (st && st.lastError)
              ? ('Update check failed: ' + st.lastError)
              : ((st && st.message) ? st.message : 'Checked GitHub Releases for updates.');
            try {
              showAgentNotificationToast({ title: 'Paragrav Updates', body: msg, tag: 'paragrav-update-check' });
            } catch (_) {}
            if (global.__agAppUpdates && typeof global.__agAppUpdates.refreshCard === 'function') {
              try { global.__agAppUpdates.refreshCard(); } catch (_) {}
            }
          }).catch(function () {});
        }
      }
    });
    updateRow.addEventListener('mouseenter', closeAppSubmenu);

    var restartRow = buildAppMenuItem({
      label: 'Restart Core Engine',
      testId: 'agy-menu-restart-core',
      onClick: function () {
        closeAppMenu();
        var b = bridge();
        if (b && typeof b.desktopRestartCore === 'function') {
          try { b.desktopRestartCore(tok()); } catch (_) {}
        }
        if (!isStandalonePage()) {
          global.setTimeout(refreshHealthForStatusBar, 900);
        }
      }
    });
    restartRow.addEventListener('mouseenter', closeAppSubmenu);

    menu.appendChild(fileRow);
    menu.appendChild(zoomRow);
    menu.appendChild(sep);
    menu.appendChild(verRow);
    menu.appendChild(updateRow);
    menu.appendChild(restartRow);

    doc.body.appendChild(menu);

    var tr = triggerEl.getBoundingClientRect ? triggerEl.getBoundingClientRect() : { left: 8, bottom: 38 };
    var vw = global.innerWidth || 1280;
    var menuW = menu.offsetWidth || 236;
    var left = Math.max(8, Math.min(tr.left, vw - menuW - 8));
    var top = Math.max(38, (tr.bottom || 36) + 4);
    menu.style.left = Math.round(left) + 'px';
    menu.style.top = Math.round(top) + 'px';

    triggerEl.setAttribute('aria-expanded', 'true');
    appMenuState.open = true;
    appMenuState.triggerEl = triggerEl;
    appMenuState.menuEl = menu;
  }

  function toggleAppMenu(triggerEl) {
    if (appMenuState.open && appMenuState.triggerEl === triggerEl) {
      closeAppMenu();
      return false;
    }
    openAppMenu(triggerEl);
    return true;
  }

  function enhanceAppMenuTrigger(el) {
    if (!el || !doc) return;
    el.setAttribute('data-no-drag', '1');
    el.setAttribute('data-agy-app-menu-trigger', '1');
    if (!el.classList.contains('agy-app-menu-trigger')) {
      el.classList.add('agy-app-menu-trigger');
    }
    if (el.tagName !== 'BUTTON') {
      el.setAttribute('role', 'button');
      if (!el.hasAttribute('tabindex')) el.setAttribute('tabindex', '0');
    }
    el.setAttribute('aria-haspopup', 'menu');
    if (!el.hasAttribute('aria-expanded')) {
      el.setAttribute('aria-expanded', 'false');
    }
    if (!el.querySelector('.agy-brand-chevron')) {
      var chev = doc.createElementNS('http://www.w3.org/2000/svg', 'svg');
      chev.setAttribute('class', 'agy-brand-chevron');
      chev.setAttribute('viewBox', '0 0 12 12');
      chev.setAttribute('fill', 'none');
      chev.setAttribute('aria-hidden', 'true');
      var path = doc.createElementNS('http://www.w3.org/2000/svg', 'path');
      path.setAttribute('d', 'M3 4.5l3 3 3-3');
      path.setAttribute('stroke', 'currentColor');
      path.setAttribute('stroke-width', '1.4');
      path.setAttribute('stroke-linecap', 'round');
      path.setAttribute('stroke-linejoin', 'round');
      chev.appendChild(path);
      el.appendChild(chev);
    }
    if (el.getAttribute('data-agy-app-menu-wired') !== '1') {
      el.setAttribute('data-agy-app-menu-wired', '1');
      el.addEventListener('mousedown', function (ev) {
        if (ev.button === 0) {
          ev.stopPropagation();
        }
      }, true);
      el.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        ev.stopImmediatePropagation();
        toggleAppMenu(el);
      }, true);
      el.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter' || ev.key === ' ') {
          ev.preventDefault();
          ev.stopPropagation();
          toggleAppMenu(el);
        }
      });
    }
  }

  function wireAppMenuTriggers() {
    if (!doc || !doc.body || isLanMobileTouch) return;
    if (isStandalonePage()) {
      var stBtn = doc.getElementById('btn-app-menu');
      if (stBtn) enhanceAppMenuTrigger(stBtn);
      return;
    }
    var wordmark = doc.querySelector('[data-testid="sidebar-header-wordmark"]');
    if (wordmark && wordmark.parentElement) {
      enhanceAppMenuTrigger(wordmark.parentElement);
    }
    var collapsedIconBtn = doc.querySelector('[data-testid="app-icon-new-conversation-button"]');
    if (collapsedIconBtn) {
      enhanceAppMenuTrigger(collapsedIconBtn);
    }
  }

  function mountWindowControls() {
    if (!doc || !doc.body || isNativeTitlebar() || isLanRemoteClient) return;
    if (doc.getElementById('agy-win-controls')) return;

    var bar = doc.createElement('div');
    bar.id = 'agy-win-controls';
    bar.setAttribute('role', 'group');
    bar.setAttribute('aria-label', 'Window controls');

    var btnMin = doc.createElement('button');
    btnMin.type = 'button';
    btnMin.id = 'agy-win-min';
    btnMin.className = 'agy-win-btn agy-win-btn-min';
    btnMin.title = 'Minimize';
    btnMin.setAttribute('aria-label', 'Minimize window');
    btnMin.innerHTML = svgGlyph('min');
    btnMin.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var b = bridge();
      if (b && typeof b.desktopMinimize === 'function') b.desktopMinimize(tok());
    });

    var btnMax = doc.createElement('button');
    btnMax.type = 'button';
    btnMax.id = 'agy-win-max';
    btnMax.className = 'agy-win-btn agy-win-btn-max';
    btnMax.title = 'Maximize';
    btnMax.setAttribute('aria-label', 'Maximize window');
    btnMax.innerHTML = svgGlyph('max');
    btnMax.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var b = bridge();
      if (b && typeof b.desktopToggleMaximize === 'function') {
        var nextMax = b.desktopToggleMaximize(tok());
        if (typeof nextMax === 'boolean') {
          windowState.maximized = nextMax;
          updateWindowControlsUI();
        }
      }
    });

    var btnClose = doc.createElement('button');
    btnClose.type = 'button';
    btnClose.id = 'agy-win-close';
    btnClose.className = 'agy-win-btn agy-win-btn-close';
    btnClose.title = 'Close';
    btnClose.setAttribute('aria-label', 'Close window');
    btnClose.innerHTML = svgGlyph('close');
    btnClose.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var b = bridge();
      if (b && typeof b.desktopClose === 'function') b.desktopClose(tok());
    });

    bar.appendChild(btnMin);
    bar.appendChild(btnMax);
    bar.appendChild(btnClose);
    doc.body.appendChild(bar);

    if (global.__AG_LAST_WINDOW_STATE__) {
      applyWindowState(global.__AG_LAST_WINDOW_STATE__);
    } else {
      try {
        var b = bridge();
        if (b && typeof b.desktopGetWindowState === 'function') {
          var raw = b.desktopGetWindowState(tok());
          if (raw) {
            var parsed = JSON.parse(raw);
            if (parsed && typeof parsed === 'object' && parsed.ok !== false) {
              applyWindowState(parsed);
            }
          }
        }
      } catch (_) {}
    }
  }

  function isInteractiveTarget(target) {
    if (!target || typeof target.closest !== 'function') return false;
    return Boolean(target.closest(
      'button, a, input, textarea, select, option, label, [role="button"], [role="menuitem"], [role="tab"], [role="combobox"], [contenteditable="true"], #agy-win-controls, [data-no-drag="1"]'
    ));
  }

  function isInTitlebarDragArea(target, clientY) {
    if (!target || typeof target.closest !== 'function') return false;
    if (isInteractiveTarget(target)) return false;
    if (target.closest('[data-agy-drag-region="1"]')) return true;
    if (target.closest('[data-testid="pane-title-bar"], [data-main-content-header]')) {
      return true;
    }
    if (target.closest('[data-side-panel-strip]')) {
      return typeof clientY !== 'number' || (clientY >= 0 && clientY <= 38);
    }
    // Top 38px of the left sidebar header bar (next to Paragrav wordmark/toggle/search)
    if (typeof clientY === 'number' && clientY >= 0 && clientY <= 38) {
      if (target.closest('[data-testid="conversation-list-sidebar"], [role="navigation"], .agy-shell')) {
        return true;
      }
    }
    return false;
  }

  function bindTitlebarDrag() {
    if (!doc || isLanMobileTouch) return;
    doc.addEventListener('mousedown', function (ev) {
      if (appMenuState.open) {
        var t = ev.target;
        var insideMenu = Boolean(t && typeof t.closest === 'function' && (
          t.closest('#agy-app-menu') ||
          t.closest('.agy-app-submenu') ||
          t.closest('[data-agy-app-menu-trigger="1"]')
        ));
        if (!insideMenu) {
          closeAppMenu();
        }
      }
      if (isNativeTitlebar() || ev.button !== 0 || ev.detail >= 2) return;
      if (!isInTitlebarDragArea(ev.target, ev.clientY)) return;
      if (typeof global.__agStartWindowDrag === 'function') {
        global.__agStartWindowDrag();
      }
    });
    doc.addEventListener('dblclick', function (ev) {
      if (isNativeTitlebar() || ev.button !== 0) return;
      if (!isInTitlebarDragArea(ev.target, ev.clientY)) return;
      var b = bridge();
      if (b && typeof b.desktopToggleMaximize === 'function') {
        var nextMax = b.desktopToggleMaximize(tok());
        if (typeof nextMax === 'boolean') {
          windowState.maximized = nextMax;
          updateWindowControlsUI();
        }
      }
    });
  }

  // --------------------------------------------------------------------------
  // 3b. Dynamic Topbar Clearance Guard & FastPick / Quick Search Polish
  // --------------------------------------------------------------------------
  var topbarClearanceRaf = 0;

  function scheduleTopbarClearance() {
    if (topbarClearanceRaf) return;
    if (typeof global.requestAnimationFrame === 'function') {
      topbarClearanceRaf = global.requestAnimationFrame(function () {
        topbarClearanceRaf = 0;
        try { enforceTopbarClearance(); } catch (_) {}
      });
    } else {
      try { enforceTopbarClearance(); } catch (_) {}
    }
  }

  function enforceTopbarClearance() {
    if (!doc || !doc.body || isNativeTitlebar() || isStandalonePage() || isLanMobileTouch) return;
    var vw = global.innerWidth || (rootEl && rootEl.clientWidth) || 0;
    if (vw <= 0) return;

    // Measure ONLY actual visible top-right buttons (never invisible spacers or wide wrappers)
    var minObstacleLeft = vw;
    var obstacles = [
      doc.getElementById('agy-win-controls'),
      doc.querySelector('[data-testid="toggle-aux-sidebar"]'),
      doc.querySelector('[data-testid="toggle-maximize-pane"]')
    ];
    for (var oi = 0; oi < obstacles.length; oi++) {
      var obs = obstacles[oi];
      if (!obs || typeof obs.getBoundingClientRect !== 'function') continue;
      var or = obs.getBoundingClientRect();
      if (or.width > 0 && or.height > 0 && or.top <= 48 && or.left < minObstacleLeft) {
        minObstacleLeft = or.left;
      }
    }

    if (minObstacleLeft >= vw) return;

    // Hard upper bound prevents any animation/layout glitch from ever inflating padding-right
    var maxClearance = Math.max(0, Math.min(260, Math.ceil(vw - minObstacleLeft + 8)));

    var bars = doc.querySelectorAll('[data-testid="pane-titlebar-toolbar"], [data-side-panel-strip]');
    for (var i = 0; i < bars.length; i++) {
      var bar = bars[i];
      if (!bar || typeof bar.getBoundingClientRect !== 'function') continue;
      var br = bar.getBoundingClientRect();
      if (br.width <= 0 || br.height <= 0 || br.top > 48) continue;

      var isSideStrip = bar.hasAttribute && bar.hasAttribute('data-side-panel-strip');
      // Measure parent container clamped to viewport so bar's own padding-right can NEVER feed back!
      var host = bar.parentElement || bar;
      var hr = (host && typeof host.getBoundingClientRect === 'function') ? host.getBoundingClientRect() : br;
      var effectiveRight = Math.min(vw, hr.width > 0 ? Math.min(br.right, hr.right) : br.right);
      var effectiveWidth = Math.min(vw, hr.width > 0 ? Math.min(br.width, hr.width) : br.width);

      if (isSideStrip) {
        // Observe the PARENT panel (never bar itself!) so mutating bar's padding/class cannot self-trigger!
        if (typeof global.ResizeObserver === 'function' && host && host !== bar && host.getAttribute && host.getAttribute('data-agy-strip-host-ro') !== '1') {
          host.setAttribute('data-agy-strip-host-ro', '1');
          (function (observedHost) {
            var lastW = Math.round(observedHost.clientWidth || 0);
            try {
              var ro = new global.ResizeObserver(function () {
                var curW = Math.round(observedHost.clientWidth || 0);
                if (Math.abs(curW - lastW) >= 2) {
                  lastW = curW;
                  scheduleTopbarClearance();
                }
              });
              ro.observe(observedHost);
            } catch (_) {}
          })(host);
        }

        // Ignore closed/offscreen/collapsing side panel cleanly (prevents runaway layout during close transition)
        if (effectiveWidth < 80 || hr.left >= vw - 10) {
          if (bar.classList.contains('agy-strip-below-controls')) {
            bar.classList.remove('agy-strip-below-controls');
          }
          if (bar.getAttribute('data-agy-pad-guard') === '1') {
            bar.style.removeProperty('padding-right');
            bar.removeAttribute('data-agy-pad-guard');
          }
          continue;
        }

        var neededSide = Math.max(0, Math.min(maxClearance, Math.ceil(effectiveRight - (minObstacleLeft - 8))));
        var scroller = bar.querySelector ? bar.querySelector('[data-testid="side-panel-tab-strip-scroller"]') : null;
        var hasTabs = Boolean(
          (scroller && scroller.children && scroller.children.length > 0) ||
          (bar.querySelector && bar.querySelector('.agy-aux-tab, [role="tab"], [data-tab-id], [data-testid="side-panel-pending-terminal-tab"]'))
        );
        var availForTabs = effectiveWidth - neededSide - 42;
        if (hasTabs && neededSide > 12 && availForTabs < 180) {
          // Narrow right panel with >= 1 open tab: drop tab pills + '+' into full-width row below 38px controls!
          if (!bar.classList.contains('agy-strip-below-controls')) {
            bar.classList.add('agy-strip-below-controls');
          }
          if (bar.getAttribute('data-agy-pad-guard') === '1') {
            bar.style.removeProperty('padding-right');
            bar.removeAttribute('data-agy-pad-guard');
          }
          continue;
        }
        if (bar.classList.contains('agy-strip-below-controls')) {
          bar.classList.remove('agy-strip-below-controls');
        }
        if (neededSide > 12) {
          var nextSidePad = neededSide + 'px';
          if (bar.style.getPropertyValue('padding-right') !== nextSidePad) {
            bar.style.setProperty('padding-right', nextSidePad, 'important');
          }
          bar.setAttribute('data-agy-pad-guard', '1');
        } else if (bar.getAttribute('data-agy-pad-guard') === '1') {
          bar.style.removeProperty('padding-right');
          bar.removeAttribute('data-agy-pad-guard');
        }
        continue;
      }

      var needed = Math.max(0, Math.min(maxClearance, Math.ceil(effectiveRight - (minObstacleLeft - 8))));
      if (needed > 12) {
        var nextPad = needed + 'px';
        if (bar.style.getPropertyValue('padding-right') !== nextPad) {
          bar.style.setProperty('padding-right', nextPad, 'important');
        }
        bar.setAttribute('data-agy-pad-guard', '1');
      } else if (bar.getAttribute('data-agy-pad-guard') === '1') {
        bar.style.removeProperty('padding-right');
        bar.removeAttribute('data-agy-pad-guard');
      }
    }
  }

  function dispatchEscapeKey(target) {
    var tgt = target || (doc && doc.activeElement) || doc;
    if (!tgt || typeof tgt.dispatchEvent !== 'function') return;
    try {
      var ev = new global.KeyboardEvent('keydown', {
        key: 'Escape',
        code: 'Escape',
        keyCode: 27,
        which: 27,
        bubbles: true,
        cancelable: true
      });
      tgt.dispatchEvent(ev);
    } catch (_) {}
  }

  function setNativeInputValue(input, nextVal) {
    if (!input) return;
    try {
      var proto = global.HTMLInputElement && global.HTMLInputElement.prototype;
      var desc = proto ? Object.getOwnPropertyDescriptor(proto, 'value') : null;
      if (desc && typeof desc.set === 'function') {
        desc.set.call(input, nextVal);
      } else {
        input.value = nextVal;
      }
      input.dispatchEvent(new global.Event('input', { bubbles: true }));
    } catch (_) {
      input.value = nextVal;
    }
  }

  function polishFastPickModal() {
    if (!doc || isStandalonePage()) return;
    var vp = doc.querySelector('[data-testid="fast-pick-viewport"]');
    if (vp && vp.getAttribute('data-agy-fp-backdrop') !== '1') {
      vp.setAttribute('data-agy-fp-backdrop', '1');
      vp.addEventListener('mousedown', function (ev) {
        if (ev.target === vp) {
          ev.preventDefault();
          dispatchEscapeKey(vp.querySelector('input') || doc);
        }
      });
    }

    var fp = doc.querySelector('[data-testid="fastpick"]');
    if (!fp) return;
    var headerRow = fp.firstElementChild;
    if (headerRow && !headerRow.querySelector('.agy-fastpick-close')) {
      var closeBtn = doc.createElement('button');
      closeBtn.type = 'button';
      closeBtn.className = 'agy-fastpick-close';
      closeBtn.title = 'Close (Esc)';
      closeBtn.setAttribute('aria-label', 'Close dialog');
      closeBtn.innerHTML = '<svg width="13" height="13" viewBox="0 0 14 14" aria-hidden="true"><path d="M3 3l8 8M11 3l-8 8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>';
      closeBtn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        dispatchEscapeKey(fp.querySelector('input') || doc);
      });
      headerRow.appendChild(closeBtn);
    }
  }

  // --------------------------------------------------------------------------
  // 4. Desktop Keyboard Shortcuts Cheat Sheet (Ctrl+/) & Action Dispatcher
  // --------------------------------------------------------------------------
  function closeShortcutsModal() {
    if (!doc) return false;
    var el = doc.getElementById('agy-shortcuts-backdrop');
    if (el && el.parentNode) {
      el.parentNode.removeChild(el);
      return true;
    }
    return false;
  }

  function openShortcutsModal() {
    if (!doc || !doc.body) return;
    if (doc.getElementById('agy-shortcuts-backdrop')) return;

    var backdrop = doc.createElement('div');
    backdrop.id = 'agy-shortcuts-backdrop';
    backdrop.addEventListener('click', function (ev) {
      if (ev.target === backdrop) closeShortcutsModal();
    });

    var modal = doc.createElement('div');
    modal.id = 'agy-shortcuts-modal';
    modal.setAttribute('role', 'dialog');
    modal.setAttribute('aria-modal', 'true');
    modal.setAttribute('aria-label', 'Keyboard Shortcuts');

    var closeBtn = createDesktopCloseButton(closeShortcutsModal, 'Close keyboard shortcuts');
    modal.appendChild(closeBtn);

    var h2 = doc.createElement('h2');
    h2.textContent = 'Keyboard Shortcuts';
    modal.appendChild(h2);

    var sub = doc.createElement('p');
    sub.className = 'agy-sc-sub';
    sub.textContent = 'Paragrav Windows Desktop shortcuts';
    modal.appendChild(sub);

    var groups = [
      {
        title: 'Navigation & Panels',
        items: [
          ['New Conversation', 'Ctrl + N'],
          ['Quick Search', 'Ctrl + K'],
          ['Toggle Left Sidebar', 'Ctrl + B'],
          ['Toggle Right Panel', 'Ctrl + \\'],
          ['Open Settings', 'Ctrl + ,'],
          ['Switch Engine (Antigravity / OpenCode)', 'Settings ➔ Engine'],
          ['Shortcuts Cheat Sheet', 'Ctrl + /']
        ]
      },
      {
        title: 'Window, View & Chat',
        items: [
          ['Send Message', 'Enter'],
          ['New Line in Composer', 'Shift + Enter'],
          ['Close Dialog / Popover', 'Esc'],
          ['Zoom In / Out / Reset', 'Ctrl + + / - / 0'],
          ['Toggle Fullscreen', 'F11'],
          ['Developer Tools', 'F12']
        ]
      }
    ];

    var grid = doc.createElement('div');
    grid.className = 'agy-sc-grid';

    for (var g = 0; g < groups.length; g++) {
      var col = doc.createElement('div');
      var gt = doc.createElement('div');
      gt.className = 'agy-sc-group-title';
      gt.textContent = groups[g].title;
      col.appendChild(gt);

      for (var j = 0; j < groups[g].items.length; j++) {
        var row = doc.createElement('div');
        row.className = 'agy-sc-row';
        var label = doc.createElement('span');
        label.textContent = groups[g].items[j][0];
        var kbd = doc.createElement('kbd');
        kbd.textContent = groups[g].items[j][1];
        row.appendChild(label);
        row.appendChild(kbd);
        col.appendChild(row);
      }
      grid.appendChild(col);
    }

    modal.appendChild(grid);
    backdrop.appendChild(modal);
    doc.body.appendChild(backdrop);
  }

  function toggleShortcutsModal() {
    if (!closeShortcutsModal()) openShortcutsModal();
  }

  function clickFirst(selectors) {
    if (!doc) return false;
    for (var i = 0; i < selectors.length; i++) {
      var el = doc.querySelector(selectors[i]);
      if (el && typeof el.click === 'function') {
        el.click();
        return true;
      }
    }
    return false;
  }

  function handleDesktopShortcut(action) {
    var act = String(action || '').toLowerCase().trim();
    if (!act) return false;
    if (act === 'shortcuts-help' || act === 'shortcuts') {
      toggleShortcutsModal();
      return true;
    }
    if (isStandalonePage()) {
      // Standalone handles its own tab/sidebar shortcuts via CustomEvent listener
      return false;
    }
    switch (act) {
      case 'new-conversation':
        return clickFirst([
          '[data-testid="app-icon-new-conversation-button"]',
          '[data-testid="sidebar-navigation-items"] > button:first-child',
          '[data-testid="sidebar-navigation-items"] > a:first-child'
        ]);
      case 'search':
        if (clickFirst(['[data-testid="sidebar-search-button"]'])) return true;
        var inp = doc && doc.querySelector('[data-testid="new-tab-search-input"]');
        if (inp) { inp.focus(); return true; }
        return false;
      case 'settings':
        return clickFirst(['[data-testid="settings-button"]']);
      case 'toggle-sidebar': {
        var active = doc && doc.activeElement;
        if (active && typeof active.closest === 'function' && active.closest('.xterm')) {
          return false;
        }
        return clickFirst(['[data-testid="sidebar-toggle"]']);
      }
      case 'toggle-right-panel':
        return clickFirst(['[data-testid="toggle-aux-sidebar"]']);
      default:
        return false;
    }
  }

  // Subscribe to native accelerator callbacks (both direct callback and CustomEvent)
  var prevWinStateCb = global.__onAgWindowStateChanged;
  global.__onAgWindowStateChanged = function (st) {
    applyWindowState(st);
    if (typeof prevWinStateCb === 'function' && prevWinStateCb !== global.__onAgWindowStateChanged) {
      try { prevWinStateCb(st); } catch (_) {}
    }
  };

  var prevShortcutCb = global.__agDesktopShortcut;
  global.__agDesktopShortcut = function (action) {
    var handled = handleDesktopShortcut(action);
    if (!handled && typeof prevShortcutCb === 'function' && prevShortcutCb !== global.__agDesktopShortcut) {
      try { prevShortcutCb(action); } catch (_) {}
    }
  };

  // --------------------------------------------------------------------------
  // 5. Capture-Phase Escape Dismissal & Desktop Modal Close ('x') Buttons
  // --------------------------------------------------------------------------
  function createDesktopCloseButton(onClick, ariaLabel) {
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-desktop-modal-close';
    btn.title = 'Close (Esc)';
    btn.setAttribute('aria-label', ariaLabel || 'Close dialog');
    btn.innerHTML = '<svg width="14" height="14" viewBox="0 0 14 14" aria-hidden="true"><path d="M3 3l8 8M11 3l-8 8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>';
    btn.addEventListener('click', function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      onClick();
    });
    return btn;
  }

  function dismissBackdropElement(backdrop) {
    if (!backdrop) return false;
    // Try clicking an explicit Close / Cancel / Done button inside the modal first
    // so internal modalState flags stay cleanly synchronized!
    var btns = backdrop.querySelectorAll('button');
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      if (!b || b.classList.contains('agy-desktop-modal-close')) continue;
      var txt = (b.textContent || '').trim().toLowerCase();
      var aria = (b.getAttribute('aria-label') || '').trim().toLowerCase();
      if (txt === 'close' || txt === 'cancel' || aria === 'close' || aria === 'close modal') {
        b.click();
        if (!backdrop.isConnected) return true;
      }
    }
    // Try backdrop click (most Paragrav modals listen on backdrop click to close)
    try {
      backdrop.dispatchEvent(new global.MouseEvent('click', { bubbles: true, cancelable: true }));
    } catch (_) {}
    if (!backdrop.isConnected) return true;

    // Fallback: remove cleanly
    if (backdrop.parentNode) {
      backdrop.parentNode.removeChild(backdrop);
      return true;
    }
    return false;
  }

  function dismissTopmostParagravModal() {
    if (!doc) return false;
    if (closeAppMenu()) return true;
    if (closeShortcutsModal()) return true;

    // 1. Nested option pickers & filter sheets ALWAYS close first (above parent modals!)
    var pickerBackdrop = doc.querySelector('.agy-picker-backdrop');
    if (pickerBackdrop && pickerBackdrop.isConnected) {
      if (typeof global.__agCloseOptionPicker === 'function') {
        try { global.__agCloseOptionPicker({ force: true }); } catch (_) {}
        if (!pickerBackdrop.isConnected) return true;
      }
      return dismissBackdropElement(pickerBackdrop);
    }

    var catFilterBackdrop = doc.querySelector('.agy-cat-filter-backdrop');
    if (catFilterBackdrop && catFilterBackdrop.isConnected) {
      return dismissBackdropElement(catFilterBackdrop);
    }

    // 2. Google Accounts modal (note: #agy-google-accounts-modal IS the backdrop!)
    var gaBackdrop = doc.querySelector('.agy-ga-backdrop') || doc.getElementById('agy-google-accounts-modal');
    if (gaBackdrop && gaBackdrop.isConnected) {
      if (global.__agGoogleAccounts && typeof global.__agGoogleAccounts.closeModal === 'function') {
        try { global.__agGoogleAccounts.closeModal(); } catch (_) {}
        if (!gaBackdrop.isConnected) return true;
      }
      return dismissBackdropElement(gaBackdrop);
    }

    var selectors = [
      '.agy-remote-backdrop',
      '.agy-cat-backdrop',
      '.agy-ai-backdrop'
    ];
    for (var i = 0; i < selectors.length; i++) {
      var el = doc.querySelector(selectors[i]);
      if (el && el.isConnected) {
        return dismissBackdropElement(el);
      }
    }
    return false;
  }

  function bindDesktopKeyboardHandlers() {
    if (!doc || isLanMobileTouch) return;
    doc.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape' && !ev.ctrlKey && !ev.altKey && !ev.metaKey) {
        if (dismissTopmostParagravModal()) {
          ev.preventDefault();
          ev.stopPropagation();
        }
        return;
      }

      if (!(ev.ctrlKey || ev.metaKey) || ev.altKey) return;
      var k = String(ev.key || '').toLowerCase();
      if (k === '=' || k === '+') {
        ev.preventDefault();
        ev.stopPropagation();
        adjustDesktopZoom(0.10);
        return;
      }
      if (k === '-' || k === '_') {
        ev.preventDefault();
        ev.stopPropagation();
        adjustDesktopZoom(-0.10);
        return;
      }
      if (k === '0') {
        ev.preventDefault();
        ev.stopPropagation();
        setDesktopZoom(1.0);
        return;
      }
      var act = '';
      if (k === 'n' && !ev.shiftKey) act = 'new-conversation';
      else if (k === 'k' && !ev.shiftKey) act = 'search';
      else if (k === ',' && !ev.shiftKey) act = 'settings';
      else if (k === 'b' && !ev.shiftKey) act = 'toggle-sidebar';
      else if (k === '\\' && !ev.shiftKey) act = 'toggle-right-panel';
      else if (k === '/' && !ev.shiftKey) act = 'shortcuts-help';

      if (!act) return;
      if (act === 'toggle-sidebar') {
        var active = doc.activeElement;
        if (active && typeof active.closest === 'function' && active.closest('.xterm')) return;
      }
      if (handleDesktopShortcut(act)) {
        ev.preventDefault();
        ev.stopPropagation();
      }
    }, true);
  }

  // --------------------------------------------------------------------------
  // 6. 24px Bottom Windows Desktop Status Bar (Core Workbench)
  // --------------------------------------------------------------------------
  var statusPollTimer = 0;

  function shortenWorkspace(p) {
    if (!p) return 'No Workspace';
    var cleaned = String(p).replace(/[\\/]+$/, '');
    var parts = cleaned.split(/[\\/]/);
    return parts[parts.length - 1] || cleaned;
  }

  function currentThemeLabel() {
    var mode = String(global.__AG_HOST_THEME__ || 'system').toLowerCase();
    if (mode === 'light') return 'Light';
    if (mode === 'dark') return 'Dark';
    return 'System';
  }

  function updateStatusBarZoom() {
    if (!doc) return;
    var el = doc.getElementById('agy-sb-zoom');
    if (!el) return;
    var pct = Math.round((windowState.zoomFactor || 1.0) * 100);
    if (pct === 100) {
      el.style.display = 'none';
    } else {
      el.style.display = 'inline-flex';
      el.textContent = pct + '%';
    }
  }

  var MODEL_FAMILY_CASE = {
    qwen: 'Qwen',
    qwen2: 'Qwen2',
    'qwen2.5': 'Qwen2.5',
    qwen3: 'Qwen3',
    llama: 'Llama',
    gemma: 'Gemma',
    gemma2: 'Gemma 2',
    gemma3: 'Gemma 3',
    deepseek: 'DeepSeek',
    mistral: 'Mistral',
    mixtral: 'Mixtral',
    phi: 'Phi',
    phi3: 'Phi-3',
    phi4: 'Phi-4',
    claude: 'Claude',
    gemini: 'Gemini',
    gpt: 'GPT',
    codestral: 'Codestral',
    smollm: 'SmolLM',
    smollm2: 'SmolLM2',
    yi: 'Yi',
    command: 'Command',
    coder: 'Coder',
    instruct: 'Instruct',
    mini: 'Mini',
    flash: 'Flash',
    pro: 'Pro',
    sonnet: 'Sonnet',
    opus: 'Opus',
    haiku: 'Haiku',
    thinking: 'Thinking',
    neon: 'Neon',
    carbon: 'Carbon',
    hydrogen: 'Hydrogen',
    medium: 'Medium',
    low: 'Low',
    high: 'High',
    fast: 'Fast',
    lite: 'Lite',
    ultra: 'Ultra',
    preview: 'Preview',
    latest: 'Latest',
    r1: 'R1',
    v3: 'V3',
    o1: 'o1',
    o3: 'o3',
    o4: 'o4'
  };

  var PUBLISHER_PREFIXES = {
    unsloth: true,
    bartowski: true,
    'lmstudio-community': true,
    'mlx-community': true,
    'ggml-org': true,
    'hugging-quants': true,
    mradermacher: true,
    'second-state': true,
    quantfactory: true,
    thebloke: true,
    qwen: false
  };

  function formatDesktopModelLabel(raw) {
    if (!raw) return 'AI Models';
    var s = String(raw).trim();
    if (!s || s === 'byok-setup-required') return 'AI Models';

    // Strip internal routing namespaces
    var stripped = s
      .replace(/^agy-byok::/i, '')
      .replace(/^prof_[A-Za-z0-9_-]+::/i, '')
      .replace(/^local-huggingface::/i, '')
      .replace(/^local::/i, '');

    // Check upstream formatter first if it yields a clean, non-GGUF-slug display name
    try {
      var fmtFn = typeof global.__agFormatModelLabel === 'function'
        ? global.__agFormatModelLabel
        : (global.__agAiModels && typeof global.__agAiModels.formatModelLabel === 'function'
            ? global.__agAiModels.formatModelLabel
            : null);
      if (fmtFn) {
        var up = String(fmtFn(s) || '').trim();
        var isRawSlug = /^[a-z0-9]+(?:[-_][a-z0-9.]+)+$/.test(up);
        if (up && up.length <= 36 && !isRawSlug && !/-gguf|-q[0-9]|_k_m|_k_s|unsloth-|bartowski-/i.test(up)) {
          return up;
        }
      }
    } catch (_) {}

    // If slug contains a slash like "owner/model", keep the right-most meaningful part
    if (stripped.indexOf('/') !== -1) {
      var slashParts = stripped.split('/').filter(Boolean);
      stripped = slashParts[slashParts.length - 1] || stripped;
    }

    // Remove .gguf extension and quantization suffixes
    stripped = stripped
      .replace(/\.gguf$/i, '')
      .replace(/[-_](?:i?q[0-9](?:_[0-9a-z]+)*|f16|bf16|fp16|f32)(?:[-_][0-9a-z]+)?$/i, '')
      .replace(/[-_]gguf$/i, '');

    // Tokenize, drop leading known quantizer publisher slug & 'gguf' markers
    var rawTokens = stripped.split(/[-_]+/).filter(Boolean);
    if (rawTokens.length > 1 && PUBLISHER_PREFIXES[rawTokens[0].toLowerCase()] === true) {
      rawTokens.shift();
    }
    var filtered = [];
    for (var i = 0; i < rawTokens.length; i++) {
      var lo = rawTokens[i].toLowerCase();
      if (lo === 'gguf' || lo === 'ud' || /^i?q[0-9]$/.test(lo) || /^[ksm]$/.test(lo) || /^[0-9]+bit$/.test(lo)) {
        continue;
      }
      filtered.push(rawTokens[i]);
    }
    if (filtered.length === 0) filtered = rawTokens;

    // Deduplicate repeated repo+filename stem (e.g. ["qwen3","1.7b","qwen3","1.7b"])
    if (filtered.length >= 2) {
      var dedup = [];
      for (var d = 0; d < filtered.length; d++) {
        var tokLo = filtered[d].toLowerCase();
        var dupFound = false;
        for (var p = 0; p < dedup.length; p++) {
          if (dedup[p].toLowerCase() === tokLo) {
            dupFound = true;
            break;
          }
        }
        if (!dupFound) dedup.push(filtered[d]);
      }
      if (dedup.length > 0) filtered = dedup;
    }

    // Pretty-case model families and parameter sizes (1.7b -> 1.7B, gemini-4-neon-medium -> Gemini 4 Neon Medium)
    var pretty = [];
    for (var j = 0; j < filtered.length && pretty.length < 5; j++) {
      var tk = filtered[j];
      var tkLo = tk.toLowerCase();
      if (Object.prototype.hasOwnProperty.call(MODEL_FAMILY_CASE, tkLo)) {
        pretty.push(MODEL_FAMILY_CASE[tkLo]);
      } else if (/^[0-9]+(?:\.[0-9]+)?[bm]$/i.test(tk)) {
        pretty.push(tk.toUpperCase());
      } else if (/^[0-9]+(?:\.[0-9]+)*$/.test(tk)) {
        // Combine adjacent minor version tokens like ["4", "6"] -> "4.6"
        if (pretty.length > 0 && /^[0-9]+$/.test(pretty[pretty.length - 1]) && tk.length <= 2) {
          pretty[pretty.length - 1] = pretty[pretty.length - 1] + '.' + tk;
        } else {
          pretty.push(tk);
        }
      } else {
        pretty.push(tk.charAt(0).toUpperCase() + tk.slice(1));
      }
    }
    var out = pretty.join(' ').trim();
    if (!out) return stripped || 'AI Models';
    return out.length > 34 ? (out.slice(0, 33) + '\u2026') : out;
  }

  var STATUS_MODEL_CACHE_TTL_MS = 15000;
  var localModelNameMap = null;
  var localModelNameMapAt = 0;
  var aiConfigSummaryCache = null;
  var aiConfigSummaryAt = 0;

  function invalidateStatusModelCache() {
    localModelNameMapAt = 0;
    aiConfigSummaryAt = 0;
  }

  function resolveKnownModelDisplayName(rawId, allowSyncFetch) {
    if (!rawId) return '';
    try {
      var now = Date.now();
      if (allowSyncFetch && (!localModelNameMap || (now - localModelNameMapAt) >= STATUS_MODEL_CACHE_TTL_MS)) {
        var b = bridge();
        if (b && typeof b.getLocalLlmState === 'function') {
          var rawLocal = b.getLocalLlmState(tok());
          var parsedLocal = rawLocal ? JSON.parse(rawLocal) : null;
          var nextMap = Object.create(null);
          if (parsedLocal && Array.isArray(parsedLocal.models)) {
            for (var i = 0; i < parsedLocal.models.length; i++) {
              var m = parsedLocal.models[i];
              if (m && m.id && m.displayName) {
                nextMap[String(m.id)] = formatDesktopModelLabel(m.displayName);
              }
            }
          }
          localModelNameMap = nextMap;
          localModelNameMapAt = now;
        }
      }
      if (localModelNameMap) {
        if (localModelNameMap[rawId]) return localModelNameMap[rawId];
        var cleanId = String(rawId).replace(/^local-huggingface::/i, '');
        if (localModelNameMap[cleanId]) return localModelNameMap[cleanId];
      }
    } catch (_) {}
    return '';
  }

  function readCachedAiConfigSummary(allowSyncFetch) {
    var now = Date.now();
    if (aiConfigSummaryCache !== null && (!allowSyncFetch || (now - aiConfigSummaryAt) < STATUS_MODEL_CACHE_TTL_MS)) {
      return aiConfigSummaryCache;
    }
    if (!allowSyncFetch) return aiConfigSummaryCache;
    try {
      var b = bridge();
      if (b && typeof b.getAiConfig === 'function') {
        var raw = b.getAiConfig(tok());
        var cfg = raw ? JSON.parse(raw) : null;
        var summary = { label: '', title: '' };
        if (cfg && cfg.enabled && Array.isArray(cfg.profiles)) {
          for (var i = 0; i < cfg.profiles.length; i++) {
            var p = cfg.profiles[i];
            if (p && p.enabled !== false && (p.id === cfg.activeProfileId || !cfg.activeProfileId)) {
              summary.label = p.defaultModel ? formatDesktopModelLabel(p.defaultModel) : (p.name || p.providerId || 'BYOK Active');
              summary.title = 'Active profile: ' + (p.name || p.providerId || 'BYOK') + ' — Click to configure AI Models & API Keys';
              break;
            }
          }
        }
        aiConfigSummaryCache = summary;
        aiConfigSummaryAt = now;
        return summary;
      }
    } catch (_) {}
    return aiConfigSummaryCache;
  }

  function updateStatusBarModel(allowSyncFetch) {
    if (!doc) return;
    var el = doc.getElementById('agy-sb-model-text');
    var btn = doc.getElementById('agy-sb-model');
    if (!el) return;

    var active = typeof global.__agActiveModelId === 'string' ? global.__agActiveModelId.trim() : '';
    if (active && active !== 'byok-setup-required') {
      var known = resolveKnownModelDisplayName(active, allowSyncFetch === true);
      el.textContent = known || formatDesktopModelLabel(active);
      if (btn) btn.title = 'Active model: ' + active + ' — Click to configure AI Models & API Keys';
      return;
    }

    // Fallback: inspect live composer model trigger text if visible
    var trigger = doc.querySelector('[data-testid="model-selector-trigger"], [data-testid="agent-model-selector"]');
    if (trigger) {
      var tTxt = (trigger.textContent || '').trim();
      if (tTxt && tTxt.length <= 60) {
        el.textContent = formatDesktopModelLabel(tTxt);
        if (btn) btn.title = 'Active model: ' + tTxt + ' — Click to configure AI Models & API Keys';
        return;
      }
    }

    var summary = readCachedAiConfigSummary(allowSyncFetch === true);
    if (summary && summary.label) {
      el.textContent = summary.label;
      if (btn) btn.title = summary.title;
      return;
    }
    el.textContent = 'AI Models';
    if (btn) btn.title = 'Configure AI Models & API Keys';
  }

  function openAiModelsModalDesktop() {
    try {
      if (typeof global.__agOpenAiModelsModal === 'function') {
        global.__agOpenAiModelsModal();
        return true;
      }
      if (global.__agAiModels && typeof global.__agAiModels.openModal === 'function') {
        global.__agAiModels.openModal();
        return true;
      }
      if (typeof global.openAiModelsModal === 'function') {
        global.openAiModelsModal();
        return true;
      }
    } catch (_) {}
    if (clickFirst(['[data-agy-ai-models-open]', '[data-testid="settings-nav-item-AIModels"]'])) {
      return true;
    }
    return handleDesktopShortcut('settings');
  }

  function resolveThemeForMode(mode) {
    var m = String(mode || 'system').toLowerCase();
    if (m === 'dark' || m === 'light') return m;
    var sys = String(global.__AG_SYSTEM_THEME__ || '').toLowerCase();
    if (sys === 'dark' || sys === 'light') return sys;
    try {
      if (global.matchMedia && global.matchMedia('(prefers-color-scheme: dark)').matches) {
        return 'dark';
      }
    } catch (_) {}
    return 'light';
  }

  function applyDesktopThemeMode(nextMode) {
    var mode = String(nextMode || 'system').toLowerCase();
    if (mode !== 'dark' && mode !== 'light' && mode !== 'system') mode = 'system';
    var resolved = resolveThemeForMode(mode);
    var ambientOn = Boolean(global.__AG_AMBIENT_THEME__ && global.__AG_AMBIENT_THEME__.enabled);
    var isDark = ambientOn ? true : (resolved === 'dark');
    var effectiveTheme = isDark ? 'dark' : 'light';

    global.__AG_HOST_THEME__ = mode;
    global.__AG_RESOLVED_THEME__ = resolved;

    if (rootEl) {
      rootEl.classList.toggle('dark', isDark);
      rootEl.classList.toggle('light', !isDark);
      rootEl.style.colorScheme = effectiveTheme;
      rootEl.setAttribute('data-theme', effectiveTheme);
    }
    if (doc && doc.body) {
      doc.body.classList.toggle('theme-dark', isDark);
      doc.body.classList.toggle('theme-light', !isDark);
      doc.body.classList.toggle('dark', isDark);
      doc.body.classList.toggle('light', !isDark);
      doc.body.setAttribute('data-agy-theme', effectiveTheme);
    }

    var span = doc && doc.getElementById('agy-sb-theme-text');
    if (span) span.textContent = currentThemeLabel();

    var b = bridge();
    if (b && typeof b.setThemeByUser === 'function') {
      try { b.setThemeByUser(tok(), mode); } catch (_) {}
    } else if (b && typeof b.onVisualThemeChanged === 'function') {
      try { b.onVisualThemeChanged(tok(), resolved); } catch (_) {}
    }
    try {
      if (global.__agThemeSync && typeof global.__agThemeSync.sync === 'function') {
        global.__agThemeSync.sync();
      }
    } catch (_) {}
    if (typeof global.__agOnSystemThemeChanged === 'function') {
      try {
        global.__agOnSystemThemeChanged(mode === 'system' ? (global.__AG_SYSTEM_THEME__ || resolved) : resolved);
      } catch (_) {}
    }
    try {
      if (typeof global.dispatchEvent === 'function' && typeof global.CustomEvent === 'function') {
        global.dispatchEvent(new global.CustomEvent('paragrav:theme-changed', {
          detail: { mode: mode, resolved: resolved }
        }));
      }
    } catch (_) {}
    return resolved;
  }

  var coreWasUnavailable = false;
  var coreReloadIssued = false;
  var coreHealthPollMs = 15000;

  function desktopUiLang() {
    var langs = [];
    try {
      if (global.navigator) {
        if (global.navigator.languages && global.navigator.languages.length) {
          langs = langs.concat(Array.prototype.slice.call(global.navigator.languages));
        }
        if (global.navigator.language) langs.push(global.navigator.language);
      }
    } catch (_) {}
    try {
      if (doc && doc.documentElement && doc.documentElement.lang) langs.push(doc.documentElement.lang);
    } catch (_) {}
    try {
      if (global.chrome && global.chrome.i18n && typeof global.chrome.i18n.getUILanguage === 'function') {
        langs.push(global.chrome.i18n.getUILanguage());
      }
    } catch (_) {}
    try {
      if (global.localStorage) {
        langs.push(global.localStorage.getItem('locale') || '');
        langs.push(global.localStorage.getItem('language') || '');
      }
    } catch (_) {}
    for (var i = 0; i < langs.length; i++) {
      if (String(langs[i] || '').toLowerCase().indexOf('id') === 0) return 'id';
    }
    return 'en';
  }

  function coreRecoveryText(key) {
    var id = desktopUiLang() === 'id';
    var table = {
      ready: id ? 'Inti siap' : 'Core Ready',
      starting: id ? 'Memulai inti' : 'Core Starting',
      restarting: id ? 'Menyalakan ulang inti' : 'Core Restarting',
      stopped: id ? 'Inti berhenti' : 'Core Stopped',
      standalone: id ? 'Mandiri' : 'Standalone',
      connecting: id ? 'Menghubungkan...' : 'Connecting...',
      overlayTitle: id ? 'Paragrav berhenti bekerja' : 'Paragrav stopped working',
      overlayBody: id
        ? 'Proses inti berhenti dan tidak bisa dinyalakan ulang secara otomatis. Mulai ulang untuk melanjutkan.'
        : 'The core process stopped and could not be restarted automatically. Restart it to continue.',
      restartingTitle: id ? 'Menyalakan ulang inti Paragrav' : 'Restarting the Paragrav core',
      restartingBody: id
        ? 'Paragrav sedang mencoba menyalakan ulang proses inti. Tunggu sebentar.'
        : 'Paragrav is trying to start the core process again. Please wait.',
      restart: id ? 'Mulai ulang' : 'Restart',
      copyLogs: id ? 'Salin log' : 'Copy logs',
      copied: id ? 'Log disalin' : 'Logs copied'
    };
    return table[key] || key;
  }

  function coreHealthPhase(h) {
    var st = (h && h.coreStatus) || {};
    if (h && h.mode === 'standalone') return 'standalone';
    if (st.ready) return 'ready';
    if (st.recoveryExhausted) return 'stopped';
    if (st.restarting) return 'restarting';
    if (h && h.mode === 'real' && st.running && !st.ready) return 'starting';
    if (h && h.mode === 'real' && !st.running && !st.ready) return 'stopped';
    return 'starting';
  }

  function setCoreHealthPollInterval(ms) {
    if (coreHealthPollMs === ms && statusPollTimer) return;
    coreHealthPollMs = ms;
    if (statusPollTimer) {
      global.clearInterval(statusPollTimer);
      statusPollTimer = null;
    }
    statusPollTimer = global.setInterval(function () {
      if (!doc.hidden) refreshHealthForStatusBar();
    }, coreHealthPollMs);
  }

  function hideCoreRecoveryOverlay() {
    var el = doc && doc.getElementById('agy-core-recovery');
    if (el && el.parentNode) el.parentNode.removeChild(el);
  }

  function requestCoreRestart() {
    var b = bridge();
    if (b && typeof b.desktopRestartCore === 'function') {
      try { b.desktopRestartCore(tok()); } catch (_) {}
    }
    coreReloadIssued = false;
    refreshHealthForStatusBar();
  }

  function copyCoreRecoveryLogs(btn) {
    if (typeof global.fetch !== 'function') return;
    global.fetch('/__paragrav_core_recovery', { cache: 'no-store' }).then(function (r) {
      return r.ok ? r.json() : null;
    }).then(function (payload) {
      var lines = [];
      if (payload && payload.lastError) lines.push(String(payload.lastError));
      var logs = (payload && payload.logs) || [];
      for (var i = 0; i < logs.length; i++) {
        var entry = logs[i] || {};
        lines.push('[' + (entry.level || 'INFO') + '] ' + (entry.message || ''));
      }
      var text = lines.join('\n') || coreRecoveryText('stopped');
      copyDesktopText(text);
      if (btn) btn.textContent = coreRecoveryText('copied');
    }).catch(function () {});
  }

  function renderCoreRecoveryOverlay(phase) {
    if (!doc || !doc.body || isStandalonePage() || isLanMobileTouch) return;
    if (phase !== 'stopped' && phase !== 'restarting') {
      hideCoreRecoveryOverlay();
      return;
    }
    var overlay = doc.getElementById('agy-core-recovery');
    if (!overlay) {
      overlay = doc.createElement('div');
      overlay.id = 'agy-core-recovery';
      overlay.setAttribute('role', 'alertdialog');
      overlay.setAttribute('aria-modal', 'true');
      overlay.setAttribute('aria-labelledby', 'agy-core-recovery-title');
      overlay.innerHTML =
        '<div class="agy-core-recovery-card">' +
          '<h1 id="agy-core-recovery-title"></h1>' +
          '<p id="agy-core-recovery-body"></p>' +
          '<div class="agy-core-recovery-actions">' +
            '<button type="button" id="agy-core-recovery-restart"></button>' +
            '<button type="button" id="agy-core-recovery-logs"></button>' +
          '</div>' +
        '</div>';
      doc.body.appendChild(overlay);
      var restartBtn = overlay.querySelector('#agy-core-recovery-restart');
      var logsBtn = overlay.querySelector('#agy-core-recovery-logs');
      if (restartBtn) restartBtn.addEventListener('click', requestCoreRestart);
      if (logsBtn) logsBtn.addEventListener('click', function () { copyCoreRecoveryLogs(logsBtn); });
    }
    var title = overlay.querySelector('#agy-core-recovery-title');
    var body = overlay.querySelector('#agy-core-recovery-body');
    var restartBtn2 = overlay.querySelector('#agy-core-recovery-restart');
    var logsBtn2 = overlay.querySelector('#agy-core-recovery-logs');
    if (phase === 'restarting') {
      if (title) title.textContent = coreRecoveryText('restartingTitle');
      if (body) body.textContent = coreRecoveryText('restartingBody');
      if (restartBtn2) restartBtn2.style.display = 'none';
    } else {
      if (title) title.textContent = coreRecoveryText('overlayTitle');
      if (body) body.textContent = coreRecoveryText('overlayBody');
      if (restartBtn2) {
        restartBtn2.style.display = '';
        restartBtn2.textContent = coreRecoveryText('restart');
      }
    }
    if (logsBtn2) logsBtn2.textContent = coreRecoveryText('copyLogs');
  }

  function applyCoreHealthUi(h) {
    var phase = coreHealthPhase(h);
    var dot = doc.getElementById('agy-sb-health-dot');
    var txt = doc.getElementById('agy-sb-health-text');
    if (dot && txt) {
      if (phase === 'ready' || phase === 'standalone') {
        dot.className = 'agy-sb-dot ok';
      } else if (phase === 'stopped') {
        dot.className = 'agy-sb-dot err';
      } else {
        dot.className = 'agy-sb-dot';
      }
      txt.textContent = coreRecoveryText(phase);
    }
    renderCoreRecoveryOverlay(phase);
    if (phase === 'ready' || phase === 'standalone') {
      if (coreWasUnavailable && !coreReloadIssued && phase === 'ready') {
        coreReloadIssued = true;
        try { global.location.reload(); } catch (_) {}
        return;
      }
      coreWasUnavailable = false;
      setCoreHealthPollInterval(15000);
    } else {
      if (phase === 'stopped' || phase === 'restarting') {
        coreWasUnavailable = true;
      }
      setCoreHealthPollInterval(1500);
    }
  }

  function refreshHealthForStatusBar() {
    if (!doc || isStandalonePage() || typeof global.fetch !== 'function') return;
    global.fetch('/__paragrav_health', { cache: 'no-store' }).then(function (r) {
      return r.ok ? r.json() : null;
    }).then(function (h) {
      if (!h) return;
      applyCoreHealthUi(h);
      var btn = doc.getElementById('agy-sb-health');
      if (btn) {
        btn.title = 'Mode: ' + (h.mode || 'unknown') +
          ' | Gateway :' + (h.gatewayPort || '-') +
          ' | Local AI :' + (h.localAiPort || '-') +
          (h.coreStatus && h.coreStatus.httpsPort ? (' | Core :' + h.coreStatus.httpsPort) : '');
      }
      if (h.themeMode) {
        global.__AG_HOST_THEME__ = h.themeMode;
        var themeEl = doc.getElementById('agy-sb-theme-text');
        if (themeEl) themeEl.textContent = currentThemeLabel();
      }
      invalidateStatusModelCache();
      updateStatusBarModel(true);
    }).catch(function () {
      applyCoreHealthUi({ mode: 'real', coreStatus: { ready: false, running: false, recoveryExhausted: true } });
    });
  }

  function mountStatusBar() {
    if (!doc || !doc.body || isStandalonePage() || isLanMobileTouch) return;
    if (doc.getElementById('agy-desktop-statusbar')) return;

    var bar = doc.createElement('footer');
    bar.id = 'agy-desktop-statusbar';
    bar.setAttribute('role', 'contentinfo');
    bar.setAttribute('aria-label', 'Desktop status bar');

    // Left group: Workspace + Core Health
    var left = doc.createElement('div');
    left.className = 'agy-sb-group';

    var wsRoot = (global.__APP_CONFIG__ && global.__APP_CONFIG__.workspaceRoot) || '';
    var wsBtn = doc.createElement('button');
    wsBtn.type = 'button';
    wsBtn.id = 'agy-sb-workspace';
    wsBtn.className = 'agy-sb-item';
    wsBtn.title = wsRoot ? ('Workspace: ' + wsRoot + ' (click to change)') : 'Open Workspace Folder';
    wsBtn.innerHTML = '<svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M1.5 3.5h4.5l1.5 1.5h7v7.5h-13z" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/></svg><span class="agy-sb-text" id="agy-sb-workspace-text"></span>';
    wsBtn.querySelector('#agy-sb-workspace-text').textContent = shortenWorkspace(wsRoot);
    wsBtn.addEventListener('click', function () {
      if (global.dialog && typeof global.dialog.showOpenDialog === 'function') {
        global.dialog.showOpenDialog().then(function (picked) {
          if (picked) {
            var span = doc.getElementById('agy-sb-workspace-text');
            if (span) span.textContent = shortenWorkspace(picked);
            wsBtn.title = 'Workspace: ' + picked + ' (click to change)';
          }
        });
      }
    });

    var sep1 = doc.createElement('span');
    sep1.className = 'agy-sb-sep';

    var healthBtn = doc.createElement('button');
    healthBtn.type = 'button';
    healthBtn.id = 'agy-sb-health';
    healthBtn.className = 'agy-sb-item';
    healthBtn.title = 'Click to refresh service diagnostics';
    healthBtn.innerHTML = '<span class="agy-sb-dot" id="agy-sb-health-dot"></span><span class="agy-sb-text" id="agy-sb-health-text"></span>';
    healthBtn.querySelector('#agy-sb-health-text').textContent = coreRecoveryText('connecting');
    healthBtn.addEventListener('click', refreshHealthForStatusBar);

    left.appendChild(wsBtn);
    left.appendChild(sep1);
    left.appendChild(healthBtn);

    // Right group: Active AI Model + Zoom + Theme + Shortcuts ?
    var right = doc.createElement('div');
    right.className = 'agy-sb-group';

    var modelBtn = doc.createElement('button');
    modelBtn.type = 'button';
    modelBtn.id = 'agy-sb-model';
    modelBtn.className = 'agy-sb-item';
    modelBtn.title = 'Configure AI Models & API Keys';
    modelBtn.innerHTML = '<svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M8 1.5l1.6 4.9L14.5 8l-4.9 1.6L8 14.5l-1.6-4.9L1.5 8l4.9-1.6z" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/></svg><span class="agy-sb-text" id="agy-sb-model-text">AI Models</span>';
    modelBtn.addEventListener('click', function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      openAiModelsModalDesktop();
    });

    var zoomBtn = doc.createElement('button');
    zoomBtn.type = 'button';
    zoomBtn.id = 'agy-sb-zoom';
    zoomBtn.className = 'agy-sb-item';
    zoomBtn.style.display = 'none';
    zoomBtn.title = 'Click to reset zoom to 100% (Ctrl+0)';
    zoomBtn.textContent = '100%';
    zoomBtn.addEventListener('click', function () {
      setDesktopZoom(1.0);
    });

    var sep2 = doc.createElement('span');
    sep2.className = 'agy-sb-sep';

    var themeBtn = doc.createElement('button');
    themeBtn.type = 'button';
    themeBtn.id = 'agy-sb-theme';
    themeBtn.className = 'agy-sb-item';
    themeBtn.title = 'Cycle theme (System / Light / Dark)';
    themeBtn.innerHTML = '<svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true"><circle cx="8" cy="8" r="5.5" stroke="currentColor" stroke-width="1.2"/><path d="M8 2.5a5.5 5.5 0 0 1 0 11z" fill="currentColor"/></svg><span class="agy-sb-text" id="agy-sb-theme-text"></span>';
    themeBtn.querySelector('#agy-sb-theme-text').textContent = currentThemeLabel();
    themeBtn.addEventListener('click', function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      var order = ['system', 'light', 'dark'];
      var cur = String(global.__AG_HOST_THEME__ || 'system').toLowerCase();
      var next = order[(order.indexOf(cur) + 1) % order.length];
      applyDesktopThemeMode(next);
    });

    var helpBtn = doc.createElement('button');
    helpBtn.type = 'button';
    helpBtn.id = 'agy-sb-shortcuts';
    helpBtn.className = 'agy-sb-item';
    helpBtn.title = 'Keyboard Shortcuts (Ctrl+/)';
    helpBtn.textContent = '?';
    helpBtn.addEventListener('click', function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      toggleShortcutsModal();
    });

    right.appendChild(modelBtn);
    right.appendChild(zoomBtn);
    right.appendChild(sep2);
    right.appendChild(themeBtn);
    right.appendChild(helpBtn);

    bar.appendChild(left);
    bar.appendChild(right);
    doc.body.appendChild(bar);

    updateStatusBarZoom();
    updateStatusBarModel(true);
    refreshHealthForStatusBar();
    if (!statusPollTimer) {
      setCoreHealthPollInterval(15000);
    }
  }

  // --------------------------------------------------------------------------
  // 7. Scoped Desktop UI Polish & Android-isms Scrubber (Never Touches Chat!)
  // --------------------------------------------------------------------------
  function isInsideChatStream(el) {
    if (!el || typeof el.closest !== 'function') return false;
    return Boolean(el.closest(
      '[data-testid="conversation-view"], [data-testid="agent-response"], [data-testid="agent-message-bubble"], [data-testid="user-message"], [data-testid="chat-container"]'
    ));
  }

  var LOCAL_AI_REPLACEMENTS = [
    [/\.litertlm\s*\/\s*\.litert\s*\/\s*\.gguf/gi, '.gguf'],
    [/\(\.litertlm,\s*\.litert,\s*\.gguf\)/gi, '(.gguf)'],
    [/from storage,/gi, 'from your PC,'],
    [/CPU\s*\/\s*ARM64/gi, 'CPU (x64)'],
    [/CPU\s*\(ARM64\)/gi, 'CPU (x64)'],
    [/\bARM64\b/g, 'x64'],
    [/Open From Storage/gi, 'Open .gguf File'],
    [/Scan Storage/gi, 'Scan Local Folders'],
    [/Scan\s+\/storage\/emulated\/0[^)]*\)/gi, 'Scan Windows folders (Downloads, Documents, Models, .paragrav)'],
    [/\/storage\/emulated\/0\/Documents/gi, '%USERPROFILE%\\Documents'],
    [/\/storage\/emulated\/0/gi, 'Local Windows folders'],
    [/internal storage/gi, 'local folders'],
    [/On-device GGUF via llama\.cpp/gi, 'Local GGUF via llama.cpp (Windows)'],
    [/\btap Save & Apply\b/gi, 'click Save & Apply'],
    [/\bTap Manage Keys\b/g, 'Click Manage Keys'],
    [/\btap Manage Keys\b/g, 'click Manage Keys']
  ];

  var REMOTE_REPLACEMENTS = [
    [/Switch between Android and Desktop workspaces or pair a Desktop PC\./gi, 'Enable Remote Control to pair a phone via QR code, or connect to another Paragrav host.'],
    [/Enable Settings\s*(?:->|→)\s*Application\s*(?:->|→)\s*Enable Remote Control on Desktop Paragrav,\s*then tap Refresh\./gi, 'Enable Remote Control on the target Paragrav host, then click Refresh.'],
    [/isolated from Android/gi, 'isolated from This PC'],
    [/Back to Android/gi, 'Back to This PC'],
    [/Paragrav Android/gi, 'Paragrav Desktop'],
    [/\bthen tap Refresh\b/gi, 'then click Refresh']
  ];

  var GENERAL_UI_REPLACEMENTS = [
    [/\bTap Manage Keys\b/g, 'Click Manage Keys'],
    [/\bTap Manage Account\b/g, 'Click Manage Account'],
    [/\btap "\+ Add Account"/gi, 'click "+ Add Account"'],
    [/\btap '\+ Add Account'/gi, "click '+ Add Account'"],
    [/\btap Save & Apply\b/gi, 'click Save & Apply'],
    [/\bthen tap Refresh\b/gi, 'then click Refresh'],
    [/\bTap to /g, 'Click to ']
  ];

  function scrubTextNodes(root, replacements, exactMap) {
    if (!root || !doc || typeof doc.createTreeWalker !== 'function') return;
    if (isInsideChatStream(root)) return;
    var walker = doc.createTreeWalker(root, 4 /* NodeFilter.SHOW_TEXT */, null, false);
    var node;
    while ((node = walker.nextNode())) {
      var val = node.nodeValue;
      if (!val || !val.trim()) continue;
      var parent = node.parentElement;
      if (parent && (parent.tagName === 'SCRIPT' || parent.tagName === 'STYLE' || parent.tagName === 'TEXTAREA' || parent.tagName === 'INPUT')) {
        continue;
      }
      if (parent && typeof parent.closest === 'function' && parent.closest('[data-agy-desktop-native="1"]')) {
        continue;
      }
      var next = val;
      var trimmed = val.trim();
      if (exactMap && Object.prototype.hasOwnProperty.call(exactMap, trimmed)) {
        next = val.replace(trimmed, exactMap[trimmed]);
      } else {
        for (var i = 0; i < replacements.length; i++) {
          next = next.replace(replacements[i][0], replacements[i][1]);
        }
      }
      if (next !== val) {
        node.nodeValue = next;
      }
    }
  }

  function ensureModalCloseButton(modal, backdrop) {
    if (!modal || modal.querySelector('.agy-desktop-modal-close')) return;
    var btn = createDesktopCloseButton(function () {
      dismissBackdropElement(backdrop || modal.parentElement || modal);
    }, 'Close modal');
    modal.appendChild(btn);
  }

  function scrubLocalAiModal(modal) {
    // 1. Hide ONLY Android-only LiteRT-LM / NPU sub-panels, buttons & filter chips
    // (never hide the parent Device & Runtime Engine card containing RAM/Storage/llama.cpp!).
    var explicitHide = modal.querySelectorAll('[data-agy-hf-litert-panel="1"], [data-agy-hf-npu-info="1"], [data-agy-hf-npu-status="1"], [data-agy-hf-accel="npu"]');
    for (var h = 0; h < explicitHide.length; h++) {
      explicitHide[h].setAttribute('data-agy-desktop-hidden', '1');
    }
    var buttons = modal.querySelectorAll('button');
    for (var i = 0; i < buttons.length; i++) {
      var btn = buttons[i];
      var txt = (btn.textContent || '').trim();
      if (/Install LiteRT-LM|LiteRT\s*\/\s*NPU|GPU\s*\(LiteRT/i.test(txt)) {
        btn.setAttribute('data-agy-desktop-hidden', '1');
      } else if (/^NPU\b/i.test(txt) && /Fallback|Not detected|Unavailable/i.test(txt)) {
        btn.setAttribute('data-agy-desktop-hidden', '1');
      }
    }
    var options = modal.querySelectorAll('option');
    for (var j = 0; j < options.length; j++) {
      var opt = options[j];
      var t = (opt.textContent || '').trim();
      if (/LiteRT|ARM64|NPU/i.test(t)) {
        opt.setAttribute('data-agy-desktop-hidden', '1');
        opt.disabled = true;
      }
    }

    // 2. Clean input placeholders with Android paths or LiteRT extensions
    var inputs = modal.querySelectorAll('input[placeholder]');
    for (var k = 0; k < inputs.length; k++) {
      var ph = inputs[k].getAttribute('placeholder') || '';
      var nextPh = ph
        .replace(/\/storage\/emulated\/0\/Documents/gi, '%USERPROFILE%\\Documents')
        .replace(/\/storage\/emulated\/0/gi, '%USERPROFILE%\\Downloads')
        .replace(/\(\.litertlm,\s*\.litert,\s*\.gguf\)/gi, '(.gguf)')
        .replace(/\.litertlm\s*\/\s*\.litert\s*\/\s*\.gguf/gi, '.gguf');
      if (nextPh !== ph) {
        inputs[k].setAttribute('placeholder', nextPh);
      }
    }

    scrubTextNodes(modal, LOCAL_AI_REPLACEMENTS, null);
  }

  function scrubRemoteModal(modal) {
    // Hide mobile Scan QR camera buttons & scanner box
    var btns = modal.querySelectorAll('button');
    for (var i = 0; i < btns.length; i++) {
      if (btns[i].closest && btns[i].closest('[data-agy-desktop-native="1"]')) continue;
      var txt = (btns[i].textContent || '').trim();
      if (/^Scan QR$/i.test(txt) || /^QR Image$/i.test(txt)) {
        btns[i].setAttribute('data-agy-desktop-hidden', '1');
      }
    }
    scrubTextNodes(modal, REMOTE_REPLACEMENTS, {
      'Android': 'This PC'
    });
  }

  // --------------------------------------------------------------------------
  // 7b. Pure-JS ISO/IEC 18004 QR Code Generator (Byte Mode, V1-V10, EC-L)
  // --------------------------------------------------------------------------
  var QR_GF_EXP = new Array(512);
  var QR_GF_LOG = new Array(256);
  (function initQrGalois() {
    var x = 1;
    for (var i = 0; i < 255; i++) {
      QR_GF_EXP[i] = x;
      QR_GF_LOG[x] = i;
      x <<= 1;
      if (x & 0x100) x ^= 0x11D;
    }
    for (var j = 255; j < 512; j++) {
      QR_GF_EXP[j] = QR_GF_EXP[j - 255];
    }
    QR_GF_LOG[0] = 0;
  })();

  function qrGfMul(a, b) {
    if (a === 0 || b === 0) return 0;
    return QR_GF_EXP[QR_GF_LOG[a] + QR_GF_LOG[b]];
  }

  function qrRsGenerator(ecCount) {
    var poly = [1];
    for (var i = 0; i < ecCount; i++) {
      var next = new Array(poly.length + 1);
      for (var k = 0; k < next.length; k++) next[k] = 0;
      for (var j = 0; j < poly.length; j++) {
        next[j] ^= poly[j];
        next[j + 1] ^= qrGfMul(poly[j], QR_GF_EXP[i]);
      }
      poly = next;
    }
    return poly;
  }

  function qrRsRemainder(data, ecCount) {
    var gen = qrRsGenerator(ecCount);
    var rem = new Array(ecCount);
    for (var z = 0; z < ecCount; z++) rem[z] = 0;
    for (var i = 0; i < data.length; i++) {
      var factor = data[i] ^ rem[0];
      rem.shift();
      rem.push(0);
      if (factor !== 0) {
        for (var j = 0; j < ecCount; j++) {
          rem[j] ^= qrGfMul(gen[j + 1], factor);
        }
      }
    }
    return rem;
  }

  var QR_VERSIONS_L = [
    { v: 1, size: 21, ec: 7, blocks: [[1, 19]], align: [], cap: 17 },
    { v: 2, size: 25, ec: 10, blocks: [[1, 34]], align: [6, 18], cap: 32 },
    { v: 3, size: 29, ec: 15, blocks: [[1, 55]], align: [6, 22], cap: 53 },
    { v: 4, size: 33, ec: 20, blocks: [[1, 80]], align: [6, 26], cap: 78 },
    { v: 5, size: 37, ec: 26, blocks: [[1, 108]], align: [6, 30], cap: 106 },
    { v: 6, size: 41, ec: 18, blocks: [[2, 68]], align: [6, 34], cap: 134 },
    { v: 7, size: 45, ec: 20, blocks: [[2, 78]], align: [6, 22, 38], cap: 154 },
    { v: 8, size: 49, ec: 24, blocks: [[2, 97]], align: [6, 24, 42], cap: 192 },
    { v: 9, size: 53, ec: 30, blocks: [[2, 116]], align: [6, 26, 46], cap: 230 },
    { v: 10, size: 57, ec: 18, blocks: [[2, 68], [2, 69]], align: [6, 28, 50], cap: 271 }
  ];

  function utf8Bytes(str) {
    var out = [];
    var s = String(str || '');
    for (var i = 0; i < s.length; i++) {
      var cp = s.charCodeAt(i);
      if (cp >= 0xD800 && cp <= 0xDBFF && i + 1 < s.length) {
        var lo = s.charCodeAt(i + 1);
        if (lo >= 0xDC00 && lo <= 0xDFFF) {
          cp = 0x10000 + ((cp - 0xD800) << 10) + (lo - 0xDC00);
          i++;
        }
      }
      if (cp < 0x80) {
        out.push(cp);
      } else if (cp < 0x800) {
        out.push(0xC0 | (cp >> 6), 0x80 | (cp & 0x3F));
      } else if (cp < 0x10000) {
        out.push(0xE0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3F), 0x80 | (cp & 0x3F));
      } else {
        out.push(0xF0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3F), 0x80 | ((cp >> 6) & 0x3F), 0x80 | (cp & 0x3F));
      }
    }
    return out;
  }

  function qrFormatBitsL(mask) {
    var data = (1 << 3) | (mask & 7); // EC level L = 01
    var d = data << 10;
    for (var i = 4; i >= 0; i--) {
      if ((d >> (i + 10)) & 1) {
        d ^= (0x537 << i);
      }
    }
    return ((data << 10) | d) ^ 0x5412;
  }

  function qrVersionBits(ver) {
    var d = ver << 12;
    for (var i = 5; i >= 0; i--) {
      if ((d >> (i + 12)) & 1) {
        d ^= (0x1F25 << i);
      }
    }
    return (ver << 12) | d;
  }

  function qrMaskBit(mask, r, c) {
    switch (mask) {
      case 0: return ((r + c) % 2) === 0;
      case 1: return (r % 2) === 0;
      case 2: return (c % 3) === 0;
      case 3: return ((r + c) % 3) === 0;
      case 4: return ((Math.floor(r / 2) + Math.floor(c / 3)) % 2) === 0;
      case 5: return (((r * c) % 2) + ((r * c) % 3)) === 0;
      case 6: return ((((r * c) % 2) + ((r * c) % 3)) % 2) === 0;
      default: return ((((r + c) % 2) + ((r * c) % 3)) % 2) === 0;
    }
  }

  function qrPenaltyScore(mat) {
    var n = mat.length;
    var pen = 0;
    var darkCount = 0;
    // Rule 1: adjacent modules in row/col of same color
    for (var r = 0; r < n; r++) {
      var runR = 1;
      var runC = 1;
      if (mat[r][0]) darkCount++;
      for (var c = 1; c < n; c++) {
        if (mat[r][c]) darkCount++;
        if (mat[r][c] === mat[r][c - 1]) {
          runR++;
          if (runR === 5) pen += 3;
          else if (runR > 5) pen += 1;
        } else {
          runR = 1;
        }
        if (mat[c][r] === mat[c - 1][r]) {
          runC++;
          if (runC === 5) pen += 3;
          else if (runC > 5) pen += 1;
        } else {
          runC = 1;
        }
      }
    }
    // Rule 2: 2x2 blocks of same color
    for (var r2 = 0; r2 < n - 1; r2++) {
      for (var c2 = 0; c2 < n - 1; c2++) {
        var v = mat[r2][c2];
        if (v === mat[r2][c2 + 1] && v === mat[r2 + 1][c2] && v === mat[r2 + 1][c2 + 1]) {
          pen += 3;
        }
      }
    }
    // Rule 4: balance of dark vs light
    var pct = (darkCount * 100) / (n * n);
    pen += Math.floor(Math.abs(pct - 50) / 5) * 10;
    return pen;
  }

  function encodeQrMatrix(text) {
    var bytes = utf8Bytes(text);
    var spec = null;
    for (var vi = 0; vi < QR_VERSIONS_L.length; vi++) {
      if (bytes.length <= QR_VERSIONS_L[vi].cap) {
        spec = QR_VERSIONS_L[vi];
        break;
      }
    }
    if (!spec) return null;

    var totalDataCw = 0;
    for (var bi = 0; bi < spec.blocks.length; bi++) {
      totalDataCw += spec.blocks[bi][0] * spec.blocks[bi][1];
    }

    // Build bit stream: Byte mode (0100) + char count + payload + terminator + pad
    var bits = [];
    function pushBits(val, count) {
      for (var b = count - 1; b >= 0; b--) {
        bits.push((val >> b) & 1);
      }
    }
    pushBits(4, 4);
    pushBits(bytes.length, spec.v <= 9 ? 8 : 16);
    for (var i = 0; i < bytes.length; i++) {
      pushBits(bytes[i], 8);
    }
    var maxBits = totalDataCw * 8;
    var termLen = Math.min(4, maxBits - bits.length);
    for (var t = 0; t < termLen; t++) bits.push(0);
    while (bits.length % 8 !== 0) bits.push(0);

    var dataCw = [];
    for (var p = 0; p < bits.length; p += 8) {
      var byteVal = 0;
      for (var k = 0; k < 8; k++) byteVal = (byteVal << 1) | bits[p + k];
      dataCw.push(byteVal);
    }
    var padToggle = 0;
    while (dataCw.length < totalDataCw) {
      dataCw.push(padToggle === 0 ? 0xEC : 0x11);
      padToggle ^= 1;
    }

    // Split into RS blocks & interleave data + EC codewords
    var dataBlocks = [];
    var ecBlocks = [];
    var offset = 0;
    var maxDataLen = 0;
    for (var g = 0; g < spec.blocks.length; g++) {
      var cnt = spec.blocks[g][0];
      var len = spec.blocks[g][1];
      if (len > maxDataLen) maxDataLen = len;
      for (var bn = 0; bn < cnt; bn++) {
        var blk = dataCw.slice(offset, offset + len);
        offset += len;
        dataBlocks.push(blk);
        ecBlocks.push(qrRsRemainder(blk, spec.ec));
      }
    }
    var finalCw = [];
    for (var idx = 0; idx < maxDataLen; idx++) {
      for (var dbi = 0; dbi < dataBlocks.length; dbi++) {
        if (idx < dataBlocks[dbi].length) finalCw.push(dataBlocks[dbi][idx]);
      }
    }
    for (var ei = 0; ei < spec.ec; ei++) {
      for (var ebi = 0; ebi < ecBlocks.length; ebi++) {
        finalCw.push(ecBlocks[ebi][ei]);
      }
    }

    var size = spec.size;
    var base = [];
    var isFunc = [];
    for (var r = 0; r < size; r++) {
      base.push(new Array(size));
      isFunc.push(new Array(size));
      for (var c = 0; c < size; c++) {
        base[r][c] = 0;
        isFunc[r][c] = false;
      }
    }

    function setFunc(rr, cc, dark) {
      if (rr >= 0 && rr < size && cc >= 0 && cc < size) {
        base[rr][cc] = dark ? 1 : 0;
        isFunc[rr][cc] = true;
      }
    }

    // Finder patterns + 1-module white separators
    function drawFinder(top, left) {
      for (var dr = -1; dr <= 7; dr++) {
        for (var dc = -1; dc <= 7; dc++) {
          var rr = top + dr;
          var cc = left + dc;
          if (rr < 0 || rr >= size || cc < 0 || cc >= size) continue;
          var dark = false;
          if (dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6) {
            if (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4)) {
              dark = true;
            }
          }
          setFunc(rr, cc, dark);
        }
      }
    }
    drawFinder(0, 0);
    drawFinder(0, size - 7);
    drawFinder(size - 7, 0);

    // Alignment patterns
    for (var a1 = 0; a1 < spec.align.length; a1++) {
      for (var a2 = 0; a2 < spec.align.length; a2++) {
        var ar = spec.align[a1];
        var ac = spec.align[a2];
        if (isFunc[ar][ac]) continue;
        for (var dr2 = -2; dr2 <= 2; dr2++) {
          for (var dc2 = -2; dc2 <= 2; dc2++) {
            var d2 = Math.max(Math.abs(dr2), Math.abs(dc2));
            setFunc(ar + dr2, ac + dc2, d2 === 0 || d2 === 2);
          }
        }
      }
    }

    // Timing patterns
    for (var tp = 8; tp < size - 8; tp++) {
      if (!isFunc[6][tp]) setFunc(6, tp, (tp % 2) === 0);
      if (!isFunc[tp][6]) setFunc(tp, 6, (tp % 2) === 0);
    }

    // Reserve format info + dark module
    for (var fi = 0; fi <= 8; fi++) {
      if (!isFunc[8][fi]) setFunc(8, fi, false);
      if (!isFunc[fi][8]) setFunc(fi, 8, false);
    }
    for (var fj = 0; fj < 8; fj++) {
      setFunc(8, size - 1 - fj, false);
      if (fj < 7) setFunc(size - 1 - fj, 8, false);
    }
    setFunc(size - 8, 8, true);

    // Version info for V7+
    if (spec.v >= 7) {
      var vb = qrVersionBits(spec.v);
      for (var vi2 = 0; vi2 < 18; vi2++) {
        var vbit = Boolean((vb >> vi2) & 1);
        var va = Math.floor(vi2 / 3);
        var vc = size - 11 + (vi2 % 3);
        setFunc(va, vc, vbit);
        setFunc(vc, va, vbit);
      }
    }

    // Place data bits right-to-left in 2-column zigzag
    var streamBits = [];
    for (var ci = 0; ci < finalCw.length; ci++) {
      for (var cb = 7; cb >= 0; cb--) {
        streamBits.push((finalCw[ci] >> cb) & 1);
      }
    }
    var bitIdx = 0;
    var upward = true;
    for (var col = size - 1; col >= 1; col -= 2) {
      if (col === 6) col--;
      for (var step = 0; step < size; step++) {
        var row = upward ? (size - 1 - step) : step;
        for (var dx = 0; dx < 2; dx++) {
          var cc2 = col - dx;
          if (!isFunc[row][cc2]) {
            base[row][cc2] = bitIdx < streamBits.length ? streamBits[bitIdx++] : 0;
          }
        }
      }
      upward = !upward;
    }

    // Evaluate all 8 masks and pick the lowest penalty
    var bestMat = null;
    var bestScore = Infinity;
    for (var m = 0; m < 8; m++) {
      var cand = [];
      for (var mr = 0; mr < size; mr++) {
        var crow = new Array(size);
        for (var mc = 0; mc < size; mc++) {
          var val = base[mr][mc];
          if (!isFunc[mr][mc] && qrMaskBit(m, mr, mc)) {
            val ^= 1;
          }
          crow[mc] = val;
        }
        cand.push(crow);
      }
      // Write 15-bit format string into both copies
      var fb = qrFormatBitsL(m);
      var fCoords1 = [
        [8, 0], [8, 1], [8, 2], [8, 3], [8, 4], [8, 5], [8, 7], [8, 8],
        [7, 8], [5, 8], [4, 8], [3, 8], [2, 8], [1, 8], [0, 8]
      ];
      var fCoords2 = [
        [size - 1, 8], [size - 2, 8], [size - 3, 8], [size - 4, 8], [size - 5, 8], [size - 6, 8], [size - 7, 8],
        [8, size - 8], [8, size - 7], [8, size - 6], [8, size - 5], [8, size - 4], [8, size - 3], [8, size - 2], [8, size - 1]
      ];
      for (var fk = 0; fk < 15; fk++) {
        var fbit = (fb >> (14 - fk)) & 1;
        cand[fCoords1[fk][0]][fCoords1[fk][1]] = fbit;
        cand[fCoords2[fk][0]][fCoords2[fk][1]] = fbit;
      }
      var score = qrPenaltyScore(cand);
      if (score < bestScore) {
        bestScore = score;
        bestMat = cand;
      }
    }
    return bestMat;
  }

  function generateQrSvg(text, sizePx) {
    var mat = encodeQrMatrix(text);
    if (!mat) return '';
    var n = mat.length;
    var quiet = 4;
    var total = n + quiet * 2;
    var px = Number(sizePx) > 0 ? Math.round(Number(sizePx)) : 156;
    var parts = [];
    for (var r = 0; r < n; r++) {
      var c = 0;
      while (c < n) {
        if (!mat[r][c]) { c++; continue; }
        var start = c;
        while (c < n && mat[r][c]) c++;
        parts.push('M' + (start + quiet) + ' ' + (r + quiet) + 'h' + (c - start) + 'v1h-' + (c - start) + 'z');
      }
    }
    return '<svg class="agy-rh-qr-svg" xmlns="http://www.w3.org/2000/svg" width="' + px + '" height="' + px + '" viewBox="0 0 ' + total + ' ' + total + '" shape-rendering="crispEdges" role="img" aria-label="Remote Control Pairing QR Code">' +
      '<rect width="' + total + '" height="' + total + '" fill="#FFFFFF"/>' +
      '<path d="' + parts.join('') + '" fill="#111111"/>' +
      '</svg>';
  }

  // --------------------------------------------------------------------------
  // 7c. Desktop Remote Control Host Panel — Cloud WebRTC + Direct/LAN Remote (BYOK-Only Ready)
  // --------------------------------------------------------------------------
  var DIRECT_REMOTE_CUSTOM_URL_KEY = 'paragrav.directRemote.customBaseUrl';

  function loadSavedCustomBaseUrl() {
    try {
      var raw = global.localStorage && global.localStorage.getItem(DIRECT_REMOTE_CUSTOM_URL_KEY);
      return raw ? String(raw).trim() : '';
    } catch (_) {
      return '';
    }
  }

  function saveCustomBaseUrl(val) {
    try {
      if (global.localStorage) {
        if (val) global.localStorage.setItem(DIRECT_REMOTE_CUSTOM_URL_KEY, val);
        else global.localStorage.removeItem(DIRECT_REMOTE_CUSTOM_URL_KEY);
      }
    } catch (_) {}
  }

  function normalizeCustomBaseUrl(raw) {
    var trimmed = String(raw || '').trim();
    if (!trimmed) return { ok: true, value: '' };
    if (!/^https?:\/\//i.test(trimmed)) {
      return { ok: false, error: 'Custom URL must start with http:// or https:// (e.g. https://my-pc.ts.net).' };
    }
    try {
      var u = new global.URL(trimmed);
      if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname) {
        return { ok: false, error: 'Enter a valid http:// or https:// host URL.' };
      }
      if (u.username || u.password) {
        return { ok: false, error: 'Credentials inside the URL are not allowed.' };
      }
      return { ok: true, value: u.origin };
    } catch (_) {
      return { ok: false, error: 'Invalid URL format. Example: https://my-pc.ts.net or http://100.64.0.5:45263' };
    }
  }

  function isDesktopByokOnlyMode() {
    try {
      var b = bridge();
      if (b && typeof b.isHybridAiMode === 'function') {
        return !Boolean(b.isHybridAiMode(tok()));
      }
    } catch (_) {}
    if (remoteHostState.data && remoteHostState.data.authMode) {
      return String(remoteHostState.data.authMode).toLowerCase() !== 'hybrid';
    }
    return false;
  }

  var initialCustomBaseUrl = loadSavedCustomBaseUrl();
  var remoteHostState = {
    data: null,
    selectedIp: '',
    customBaseUrl: initialCustomBaseUrl,
    customBaseDraft: initialCustomBaseUrl,
    customUrlError: '',
    busy: false,
    copied: false,
    copyTimer: 0,
    lastError: '',
    lanExpanded: false,
    tunnel: {
      loaded: false,
      loading: false,
      busy: false,
      state: 'idle',
      installed: false,
      tunnelUrl: '',
      percent: 0,
      message: '',
      lastError: '',
      tailscaleInstalled: false,
      tailscaleServeUrl: '',
      tailscaleDnsName: '',
      tailscaleIp: '',
      pollTimer: 0,
      autoAppliedUrl: '',
      tailscaleDismissed: false
    }
  };

  function clearRemoteTunnelPollTimer() {
    if (remoteHostState.tunnel.pollTimer) {
      global.clearTimeout(remoteHostState.tunnel.pollTimer);
      remoteHostState.tunnel.pollTimer = 0;
    }
  }

  function remoteTunnelFetch(action, method) {
    if (typeof global.fetch !== 'function') {
      return Promise.reject(new Error('Fetch unavailable'));
    }
    var headers = { 'X-Paragrav-Bridge-Token': tok() };
    return global.fetch('/__paragrav_remote_tunnel/' + action, {
      method: method || 'GET',
      cache: 'no-store',
      headers: headers
    }).then(function (resp) {
      return resp.json().then(function (data) {
        if (!resp.ok && (!data || !data.lastError && !data.error)) {
          throw new Error('HTTP ' + resp.status);
        }
        return data;
      });
    });
  }

  function applyRemoteTunnelPayload(data, shouldRerender) {
    if (!data || typeof data !== 'object') return;
    var ts = remoteHostState.tunnel;
    var prevKey = [
      ts.state, ts.installed, ts.tunnelUrl, ts.percent,
      ts.message, ts.lastError, ts.tailscaleServeUrl, ts.tailscaleIp
    ].join('|');

    var prevAutoUrl = ts.autoAppliedUrl;
    ts.loaded = true;
    ts.loading = false;
    ts.state = String(data.state || 'idle');
    ts.installed = Boolean(data.installed);
    ts.tunnelUrl = String(data.tunnelUrl || '').trim();
    ts.percent = typeof data.percent === 'number' ? data.percent : 0;
    ts.message = String(data.message || '').trim();
    ts.lastError = String(data.lastError || data.error || '').trim();
    ts.tailscaleInstalled = Boolean(data.tailscaleInstalled);
    ts.tailscaleServeUrl = String(data.tailscaleServeUrl || '').trim();
    ts.tailscaleDnsName = String(data.tailscaleDnsName || '').trim();
    ts.tailscaleIp = String(data.tailscaleIp || '').trim();

    if (ts.state === 'active' && ts.tunnelUrl) {
      if (remoteHostState.customBaseUrl !== ts.tunnelUrl) {
        remoteHostState.customBaseUrl = ts.tunnelUrl;
        remoteHostState.customBaseDraft = ts.tunnelUrl;
        remoteHostState.customUrlError = '';
        ts.autoAppliedUrl = ts.tunnelUrl;
      }
    } else if (ts.state === 'idle' || ts.state === 'error') {
      if (prevAutoUrl && remoteHostState.customBaseUrl === prevAutoUrl) {
        var savedManual = loadSavedCustomBaseUrl();
        remoteHostState.customBaseUrl = savedManual;
        remoteHostState.customBaseDraft = savedManual;
        ts.autoAppliedUrl = '';
      }
      if (!remoteHostState.customBaseUrl && ts.tailscaleServeUrl && !ts.tailscaleDismissed) {
        remoteHostState.customBaseUrl = ts.tailscaleServeUrl;
        remoteHostState.customBaseDraft = ts.tailscaleServeUrl;
        remoteHostState.customUrlError = '';
        ts.autoAppliedUrl = ts.tailscaleServeUrl;
      }
    }

    clearRemoteTunnelPollTimer();
    if (ts.state === 'downloading' || ts.state === 'starting') {
      ts.pollTimer = global.setTimeout(function () {
        if (!getActiveRemoteHostPanel()) {
          clearRemoteTunnelPollTimer();
          return;
        }
        refreshRemoteTunnelStatus(false);
      }, 1000);
    } else if (ts.state === 'idle' && !ts.tailscaleServeUrl && ts.tailscaleInstalled && !ts.loaded) {
      ts.pollTimer = global.setTimeout(function () {
        if (getActiveRemoteHostPanel()) refreshRemoteTunnelStatus(false);
      }, 1200);
    }

    var nextKey = [
      ts.state, ts.installed, ts.tunnelUrl, ts.percent,
      ts.message, ts.lastError, ts.tailscaleServeUrl, ts.tailscaleIp
    ].join('|');
    if (shouldRerender && nextKey !== prevKey) {
      rerenderActiveRemoteHostPanel();
    }
  }

  function refreshRemoteTunnelStatus(forceDetect) {
    var ts = remoteHostState.tunnel;
    if (ts.loading) return;
    ts.loading = true;
    var req = forceDetect ? remoteTunnelFetch('detect', 'POST') : remoteTunnelFetch('status', 'GET');
    req.then(function (data) {
      applyRemoteTunnelPayload(data, true);
      if (forceDetect) {
        rerenderActiveRemoteHostPanel();
      }
    }).catch(function () {
      ts.loading = false;
      ts.loaded = true;
    });
  }

  function startRemoteQuickTunnel(panel) {
    var ts = remoteHostState.tunnel;
    if (ts.busy) return;
    ts.busy = true;
    ts.lastError = '';
    ts.tailscaleDismissed = false;
    rerenderActiveRemoteHostPanel();
    remoteTunnelFetch('start', 'POST').then(function (data) {
      ts.busy = false;
      applyRemoteTunnelPayload(data, false);
      if (panel && panel.isConnected) renderRemoteHostPanel(panel);
      else rerenderActiveRemoteHostPanel();
    }).catch(function (err) {
      ts.busy = false;
      ts.state = 'error';
      ts.lastError = String((err && err.message) || err || 'Failed to start Quick Tunnel');
      if (panel && panel.isConnected) renderRemoteHostPanel(panel);
      else rerenderActiveRemoteHostPanel();
    });
  }

  function stopRemoteQuickTunnel(panel) {
    var ts = remoteHostState.tunnel;
    if (ts.busy) return;
    ts.busy = true;
    rerenderActiveRemoteHostPanel();
    remoteTunnelFetch('stop', 'POST').then(function (data) {
      ts.busy = false;
      applyRemoteTunnelPayload(data, false);
      if (panel && panel.isConnected) renderRemoteHostPanel(panel);
      else rerenderActiveRemoteHostPanel();
    }).catch(function () {
      ts.busy = false;
      if (panel && panel.isConnected) renderRemoteHostPanel(panel);
      else rerenderActiveRemoteHostPanel();
    });
  }

  var nativeRemoteState = {
    prefEnabled: false,
    hostname: '',
    draftHostname: '',
    hostnameDirty: false,
    savingHostname: false,
    toggling: false,
    loading: false,
    polling: false,
    pollAttempts: 0,
    pollTimer: 0,
    enabled: false,
    instanceId: '',
    companionOrigin: 'https://antigravity.google.com',
    enterpriseMode: false,
    hostPairingEnabled: false,
    pairingData: null,
    pairingLoading: false,
    error: '',
    copiedField: '',
    copyTimer: 0,
    subscribed: false,
    initialized: false
  };

  function clearNativeRemotePollTimer() {
    if (nativeRemoteState.pollTimer) {
      global.clearTimeout(nativeRemoteState.pollTimer);
      nativeRemoteState.pollTimer = 0;
    }
    nativeRemoteState.polling = false;
  }

  function readNativeRemotePrefs() {
    var prefs = global.__agNativeRemotePrefs;
    if (!prefs) return false;
    try {
      nativeRemoteState.prefEnabled = Boolean(prefs.getEnabled && prefs.getEnabled());
      var host = String((prefs.getHostname && prefs.getHostname()) || '');
      nativeRemoteState.hostname = host;
      if (!nativeRemoteState.hostnameDirty) {
        nativeRemoteState.draftHostname = host;
      }
      return true;
    } catch (_) {
      return false;
    }
  }

  function buildNativeRemotePairingUrl(info, pairing) {
    var instId = String((pairing && pairing.instanceId) || (info && info.instanceId) || '').trim();
    if (!instId) return '';
    var origin = String((pairing && pairing.companionOrigin) || (info && info.companionOrigin) || 'https://antigravity.google.com').trim();
    if (!origin) origin = 'https://antigravity.google.com';
    origin = origin.replace(/\/+$/, '');
    var base = origin + '/r/' + encodeURIComponent(instId);
    if (pairing && pairing.pairingRequired && pairing.qrSecret) {
      return base + '?enableBusinessSignIn=true#pair=' + encodeURIComponent(String(pairing.qrSecret));
    }
    if (info && info.enterpriseMode) {
      return base + '?enableBusinessSignIn=true';
    }
    return base;
  }

  function formatPairingCodeDisplay(rawCode) {
    var digits = String(rawCode || '').replace(/\s+/g, '');
    if (digits.length === 10) {
      return digits.slice(0, 5) + ' ' + digits.slice(5);
    }
    return digits;
  }

  function fetchNativeRemoteControlInfo() {
    var rpc = global.__agNativeRemoteRpc;
    if (rpc && typeof rpc.getRemoteControlInfo === 'function') {
      try {
        return Promise.resolve(rpc.getRemoteControlInfo());
      } catch (e) {
        return Promise.reject(e);
      }
    }
    if (typeof global.fetch !== 'function') {
      return Promise.reject(new Error('Remote Control RPC unavailable'));
    }
    var headers = {
      'Content-Type': 'application/json',
      'Connect-Protocol-Version': '1'
    };
    if (global.__AG_CSRF__) {
      headers['x-codeium-csrf-token'] = String(global.__AG_CSRF__);
    }
    return global.fetch('/exa.language_server_pb.LanguageServerService/GetRemoteControlInfo', {
      method: 'POST',
      credentials: 'same-origin',
      headers: headers,
      body: '{}'
    }).then(function (resp) {
      if (!resp.ok) {
        throw new Error('HTTP ' + resp.status);
      }
      return resp.json();
    });
  }

  function mintNativePairingSecret() {
    var rpc = global.__agNativeRemoteRpc;
    if (rpc && typeof rpc.mintRemoteControlPairingSecret === 'function') {
      try {
        return Promise.resolve(rpc.mintRemoteControlPairingSecret({}));
      } catch (e) {
        return Promise.reject(e);
      }
    }
    if (typeof global.fetch !== 'function') {
      return Promise.reject(new Error('Pairing RPC unavailable'));
    }
    var headers = {
      'Content-Type': 'application/json',
      'Connect-Protocol-Version': '1'
    };
    if (global.__AG_CSRF__) {
      headers['x-codeium-csrf-token'] = String(global.__AG_CSRF__);
    }
    return global.fetch('/exa.language_server_pb.LanguageServerService/MintRemoteControlPairingSecret', {
      method: 'POST',
      credentials: 'same-origin',
      headers: headers,
      body: '{}'
    }).then(function (resp) {
      if (!resp.ok) {
        throw new Error('HTTP ' + resp.status);
      }
      return resp.json();
    });
  }

  function getActiveRemoteHostPanel() {
    return doc ? doc.getElementById('agy-desktop-remote-host-panel') : null;
  }

  function rerenderActiveRemoteHostPanel() {
    var p = getActiveRemoteHostPanel();
    if (p && p.isConnected) {
      renderRemoteHostPanel(p);
    }
  }

  function refreshNativeRemoteInfo(allowPoll) {
    readNativeRemotePrefs();
    clearNativeRemotePollTimer();
    nativeRemoteState.loading = true;
    nativeRemoteState.error = '';
    if (allowPoll) {
      nativeRemoteState.pollAttempts = 0;
    }
    rerenderActiveRemoteHostPanel();

    function attempt() {
      fetchNativeRemoteControlInfo().then(function (info) {
        info = info || {};
        nativeRemoteState.loading = false;
        nativeRemoteState.enabled = Boolean(info.enabled);
        nativeRemoteState.instanceId = String(info.instanceId || '').trim();
        nativeRemoteState.companionOrigin = String(info.companionOrigin || 'https://antigravity.google.com').trim() || 'https://antigravity.google.com';
        nativeRemoteState.enterpriseMode = Boolean(info.enterpriseMode);
        nativeRemoteState.hostPairingEnabled = Boolean(info.hostPairingEnabled);
        if (nativeRemoteState.enabled && !nativeRemoteState.prefEnabled && !global.__agNativeRemotePrefs) {
          nativeRemoteState.prefEnabled = true;
        }
        var ready = Boolean(nativeRemoteState.enabled && nativeRemoteState.instanceId);
        if (ready) {
          clearNativeRemotePollTimer();
          nativeRemoteState.error = '';
        } else if (allowPoll && (nativeRemoteState.prefEnabled || nativeRemoteState.enabled) && nativeRemoteState.pollAttempts < 15) {
          nativeRemoteState.pollAttempts++;
          nativeRemoteState.polling = true;
          nativeRemoteState.pollTimer = global.setTimeout(function () {
            if (!getActiveRemoteHostPanel()) {
              clearNativeRemotePollTimer();
              return;
            }
            attempt();
          }, 1200);
        } else {
          clearNativeRemotePollTimer();
        }
        rerenderActiveRemoteHostPanel();
      }).catch(function (err) {
        nativeRemoteState.loading = false;
        var msg = String((err && err.message) || err || 'Unable to query Cloud WebRTC Remote Control');
        if (allowPoll && nativeRemoteState.prefEnabled && nativeRemoteState.pollAttempts < 6) {
          nativeRemoteState.pollAttempts++;
          nativeRemoteState.polling = true;
          nativeRemoteState.pollTimer = global.setTimeout(function () {
            if (!getActiveRemoteHostPanel()) {
              clearNativeRemotePollTimer();
              return;
            }
            attempt();
          }, 1400);
        } else {
          clearNativeRemotePollTimer();
          nativeRemoteState.error = msg;
        }
        rerenderActiveRemoteHostPanel();
      });
    }

    attempt();
  }

  function ensureNativeRemotePrefSubscription() {
    if (nativeRemoteState.subscribed) return;
    var prefs = global.__agNativeRemotePrefs;
    if (!prefs || typeof prefs.onDidChange !== 'function') return;
    nativeRemoteState.subscribed = true;
    try {
      prefs.onDidChange(function () {
        var prevEn = nativeRemoteState.prefEnabled;
        var prevHost = nativeRemoteState.hostname;
        readNativeRemotePrefs();
        if (nativeRemoteState.prefEnabled !== prevEn || nativeRemoteState.hostname !== prevHost) {
          if (nativeRemoteState.prefEnabled) {
            refreshNativeRemoteInfo(true);
          } else {
            clearNativeRemotePollTimer();
            nativeRemoteState.enabled = false;
            nativeRemoteState.instanceId = '';
            nativeRemoteState.pairingData = null;
            rerenderActiveRemoteHostPanel();
          }
        }
      });
    } catch (_) {}
  }

  function setNativeRemoteEnabled(nextEnabled) {
    if (nativeRemoteState.toggling) return;
    var prefs = global.__agNativeRemotePrefs;
    if (!prefs || typeof prefs.setEnabled !== 'function') {
      nativeRemoteState.error = 'Cloud WebRTC Remote Control settings store is still loading. Open Settings -> Environments or retry in a moment.';
      rerenderActiveRemoteHostPanel();
      return;
    }
    nativeRemoteState.toggling = true;
    nativeRemoteState.error = '';
    nativeRemoteState.pairingData = null;
    if (!nextEnabled) {
      clearNativeRemotePollTimer();
    }
    rerenderActiveRemoteHostPanel();

    Promise.resolve(prefs.setEnabled(Boolean(nextEnabled))).then(function () {
      nativeRemoteState.toggling = false;
      nativeRemoteState.prefEnabled = Boolean(nextEnabled);
      if (nextEnabled) {
        refreshNativeRemoteInfo(true);
      } else {
        clearNativeRemotePollTimer();
        nativeRemoteState.enabled = false;
        nativeRemoteState.instanceId = '';
        nativeRemoteState.pairingData = null;
        rerenderActiveRemoteHostPanel();
      }
    }).catch(function (err) {
      nativeRemoteState.toggling = false;
      nativeRemoteState.error = 'Failed to update Remote Control setting: ' + String((err && err.message) || err || 'unknown error');
      rerenderActiveRemoteHostPanel();
    });
  }

  function saveNativeRemoteHostname(rawName) {
    if (nativeRemoteState.savingHostname) return;
    var prefs = global.__agNativeRemotePrefs;
    if (!prefs || typeof prefs.setHostname !== 'function') return;
    var nextName = String(rawName || '').trim();
    nativeRemoteState.savingHostname = true;
    nativeRemoteState.error = '';
    rerenderActiveRemoteHostPanel();
    Promise.resolve(prefs.setHostname(nextName)).then(function () {
      nativeRemoteState.savingHostname = false;
      nativeRemoteState.hostname = nextName;
      nativeRemoteState.draftHostname = nextName;
      nativeRemoteState.hostnameDirty = false;
      if (nativeRemoteState.prefEnabled || nativeRemoteState.enabled) {
        refreshNativeRemoteInfo(true);
      } else {
        rerenderActiveRemoteHostPanel();
      }
    }).catch(function (err) {
      nativeRemoteState.savingHostname = false;
      nativeRemoteState.error = 'Failed to save device name: ' + String((err && err.message) || err || 'unknown error');
      rerenderActiveRemoteHostPanel();
    });
  }

  function requestNativeHostPairing() {
    if (nativeRemoteState.pairingLoading) return;
    nativeRemoteState.pairingLoading = true;
    nativeRemoteState.error = '';
    rerenderActiveRemoteHostPanel();
    mintNativePairingSecret().then(function (res) {
      nativeRemoteState.pairingLoading = false;
      res = res || {};
      var expSec = Number(res.expiresAtUnix || 0);
      nativeRemoteState.pairingData = {
        pairingRequired: Boolean(res.pairingRequired),
        qrSecret: String(res.qrSecret || ''),
        pairingCode: String(res.pairingCode || ''),
        expiresAtMs: expSec > 0 ? expSec * 1000 : 0,
        instanceId: String(res.instanceId || nativeRemoteState.instanceId || ''),
        companionOrigin: String(res.companionOrigin || nativeRemoteState.companionOrigin || 'https://antigravity.google.com')
      };
      if (res.instanceId) nativeRemoteState.instanceId = String(res.instanceId);
      if (res.companionOrigin) nativeRemoteState.companionOrigin = String(res.companionOrigin);
      rerenderActiveRemoteHostPanel();
    }).catch(function (err) {
      nativeRemoteState.pairingLoading = false;
      nativeRemoteState.error = 'Failed to generate pairing code: ' + String((err && err.message) || err || 'unknown error');
      rerenderActiveRemoteHostPanel();
    });
  }

  function openNativeEnvironmentsSettings() {
    if (!doc) return;
    var backdrop = doc.querySelector('.agy-remote-backdrop');
    if (backdrop) {
      dismissTopmostParagravModal();
    }
    var envBtn = doc.querySelector('[data-testid="settings-nav-item-Credentials"]');
    if (envBtn && typeof envBtn.click === 'function') {
      envBtn.click();
    }
  }

  function flashNativeCopied(field) {
    nativeRemoteState.copiedField = field;
    if (nativeRemoteState.copyTimer) global.clearTimeout(nativeRemoteState.copyTimer);
    rerenderActiveRemoteHostPanel();
    nativeRemoteState.copyTimer = global.setTimeout(function () {
      nativeRemoteState.copyTimer = 0;
      nativeRemoteState.copiedField = '';
      rerenderActiveRemoteHostPanel();
    }, 1800);
  }

  function fetchRemoteHostStateSync() {
    try {
      var b = bridge();
      if (!b || typeof b.desktopGetRemoteHostState !== 'function') return null;
      var raw = b.desktopGetRemoteHostState(tok());
      if (!raw) return null;
      var parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object') {
        remoteHostState.data = parsed;
        remoteHostState.lastError = parsed.error ? String(parsed.error) : '';
        return parsed;
      }
    } catch (_) {}
    return null;
  }

  function buildPairingUrlForIp(st, ip) {
    if (!st) return '';
    if (remoteHostState.customBaseUrl && st.token) {
      return remoteHostState.customBaseUrl + '/?remote_token=' + encodeURIComponent(st.token);
    }
    if (ip && st.port && st.token) {
      return 'http://' + ip + ':' + st.port + '/?remote_token=' + encodeURIComponent(st.token);
    }
    return String(st.primaryUrl || '');
  }

  function copyDesktopText(val) {
    var text = String(val || '');
    try {
      var b = bridge();
      if (b && typeof b.copyToClipboard === 'function' && b.copyToClipboard(tok(), text)) {
        return true;
      }
    } catch (_) {}
    try {
      if (global.navigator && global.navigator.clipboard && typeof global.navigator.clipboard.writeText === 'function') {
        global.navigator.clipboard.writeText(text);
        return true;
      }
    } catch (_) {}
    return false;
  }

  function toggleDirectRemoteHost(panel, nextEnabled) {
    if (remoteHostState.busy) return;
    var b = bridge();
    if (!b || typeof b.desktopSetRemoteHostEnabled !== 'function') return;
    remoteHostState.busy = true;
    remoteHostState.lanExpanded = true;
    try {
      var raw = b.desktopSetRemoteHostEnabled(tok(), Boolean(nextEnabled));
      var next = raw ? JSON.parse(raw) : null;
      if (next && typeof next === 'object') {
        remoteHostState.data = next;
        remoteHostState.lastError = next.error ? String(next.error) : '';
      }
      if (!nextEnabled) {
        clearRemoteTunnelPollTimer();
        var prevAuto = remoteHostState.tunnel.autoAppliedUrl;
        remoteHostState.tunnel.state = 'idle';
        remoteHostState.tunnel.tunnelUrl = '';
        remoteHostState.tunnel.message = '';
        remoteHostState.tunnel.lastError = '';
        remoteHostState.tunnel.autoAppliedUrl = '';
        if (prevAuto && remoteHostState.customBaseUrl === prevAuto) {
          var saved = loadSavedCustomBaseUrl();
          remoteHostState.customBaseUrl = saved;
          remoteHostState.customBaseDraft = saved;
        }
      } else {
        remoteHostState.tunnel.loaded = false;
        refreshRemoteTunnelStatus(false);
      }
    } catch (e) {
      remoteHostState.lastError = String((e && e.message) || e || 'Failed to toggle Direct Remote Control');
    } finally {
      remoteHostState.busy = false;
    }
    renderRemoteHostPanel(panel);
  }

  function buildLanBrowserSection(panel, isByokOnly) {
    var st = remoteHostState.data || fetchRemoteHostStateSync();
    var enabled = Boolean(st && st.enabled);
    var port = st && st.port ? Number(st.port) : 45263;
    var clients = st && typeof st.connectedClients === 'number' ? st.connectedClients : 0;
    var lanIps = (st && Array.isArray(st.lanIps)) ? st.lanIps.filter(Boolean) : [];
    if (lanIps.length > 0 && lanIps.indexOf(remoteHostState.selectedIp) === -1) {
      remoteHostState.selectedIp = lanIps[0];
    }
    var pairingUrl = buildPairingUrlForIp(st, remoteHostState.selectedIp);
    if (enabled && !remoteHostState.tunnel.loaded && !remoteHostState.tunnel.loading) {
      refreshRemoteTunnelStatus(false);
    }

    var details = doc.createElement('details');
    details.className = 'agy-rh-lan-details' + (isByokOnly ? ' agy-rh-lan-primary' : '');
    details.setAttribute('data-testid', 'desktop-remote-lan-panel');
    if (isByokOnly || remoteHostState.lanExpanded || enabled) {
      details.open = true;
    }
    details.addEventListener('toggle', function () {
      remoteHostState.lanExpanded = Boolean(details.open);
    });

    var summary = doc.createElement('summary');
    summary.className = 'agy-rh-lan-summary';
    var sumLeft = doc.createElement('span');
    sumLeft.className = isByokOnly ? 'agy-rh-title' : '';
    sumLeft.textContent = 'Direct / LAN Remote Control (No Account Required)';
    var sumBadges = doc.createElement('span');
    sumBadges.className = 'agy-rh-title-wrap';
    if (isByokOnly) {
      var byokBadge = doc.createElement('span');
      byokBadge.className = 'agy-rh-badge clients';
      byokBadge.textContent = 'BYOK-Only Ready';
      sumBadges.appendChild(byokBadge);
    }
    var sumBadge = doc.createElement('span');
    sumBadge.className = 'agy-rh-badge' + (enabled ? ' active' : '');
    sumBadge.textContent = enabled ? ('Active \u00b7 :' + port) : 'Off';
    sumBadges.appendChild(sumBadge);
    summary.appendChild(sumLeft);
    summary.appendChild(sumBadges);
    details.appendChild(summary);

    var wrap = doc.createElement('div');
    wrap.className = 'agy-rh-lan-body';

    var infoNote = doc.createElement('div');
    infoNote.className = 'agy-rh-info-note';
    infoNote.textContent = 'Works without a Google account (BYOK-only & Local AI). Scan the QR code or paste the link in Paragrav Android (Settings -> Remote) on the same Wi-Fi/Tailscale, or set a custom HTTPS tunnel URL below for 5G/Internet access. Also works in any phone/tablet browser.';
    wrap.appendChild(infoNote);

    var lanHead = doc.createElement('div');
    lanHead.className = 'agy-rh-head';

    var lanMeta = doc.createElement('div');
    lanMeta.className = 'agy-rh-title-wrap';
    if (enabled) {
      var cBadge = doc.createElement('span');
      cBadge.className = 'agy-rh-badge clients';
      cBadge.setAttribute('data-testid', 'agy-rh-connected-count');
      cBadge.textContent = clients + (clients === 1 ? ' client connected' : ' clients connected');
      lanMeta.appendChild(cBadge);
    } else {
      var offLbl = doc.createElement('span');
      offLbl.className = 'agy-rh-hint';
      offLbl.textContent = 'Serves this Desktop workspace directly with a private pairing token (port ' + port + ').';
      lanMeta.appendChild(offLbl);
    }
    lanHead.appendChild(lanMeta);

    var lanToggle = doc.createElement('button');
    lanToggle.type = 'button';
    lanToggle.className = 'agy-rh-switch';
    lanToggle.style.border = 'none';
    lanToggle.style.background = 'transparent';
    lanToggle.style.padding = '0';
    lanToggle.setAttribute('role', 'switch');
    lanToggle.setAttribute('aria-checked', enabled ? 'true' : 'false');
    lanToggle.setAttribute('data-testid', 'agy-rh-lan-toggle');
    lanToggle.disabled = remoteHostState.busy;

    var trk = doc.createElement('span');
    trk.className = 'agy-rh-switch-track' + (enabled ? ' on' : '');
    var knb = doc.createElement('span');
    knb.className = 'agy-rh-switch-knob';
    trk.appendChild(knb);
    var lbl = doc.createElement('span');
    lbl.textContent = enabled ? 'Enabled' : 'Off';
    lanToggle.appendChild(trk);
    lanToggle.appendChild(lbl);
    lanToggle.addEventListener('click', function () {
      toggleDirectRemoteHost(panel, !enabled);
    });
    lanHead.appendChild(lanToggle);
    wrap.appendChild(lanHead);

    if (remoteHostState.lastError) {
      var errEl = doc.createElement('div');
      errEl.className = 'agy-rh-err';
      errEl.textContent = remoteHostState.lastError;
      wrap.appendChild(errEl);
    }

    if (!enabled) {
      var enableAct = doc.createElement('div');
      enableAct.className = 'agy-rh-actions';
      var quickEnableBtn = doc.createElement('button');
      quickEnableBtn.type = 'button';
      quickEnableBtn.className = 'agy-remote-btn' + (isByokOnly ? ' agy-remote-btn-primary' : '');
      quickEnableBtn.setAttribute('data-testid', 'agy-rh-lan-enable-btn');
      quickEnableBtn.disabled = remoteHostState.busy;
      quickEnableBtn.textContent = 'Enable Direct Remote & Show QR';
      quickEnableBtn.addEventListener('click', function () {
        toggleDirectRemoteHost(panel, true);
      });
      enableAct.appendChild(quickEnableBtn);
      wrap.appendChild(enableAct);
    } else if (pairingUrl) {
      var body = doc.createElement('div');
      body.className = 'agy-rh-body';

      var qrBox = doc.createElement('div');
      qrBox.className = 'agy-rh-qr-box';
      var qrSvg = generateQrSvg(pairingUrl, 148);
      if (qrSvg) {
        var qrSlot = doc.createElement('div');
        qrSlot.innerHTML = qrSvg;
        qrBox.appendChild(qrSlot);
      }
      var qrCap = doc.createElement('span');
      qrCap.className = 'agy-rh-qr-cap';
      qrCap.textContent = 'Scan with Paragrav Android';
      qrBox.appendChild(qrCap);
      body.appendChild(qrBox);

      var info = doc.createElement('div');
      info.className = 'agy-rh-info';

      var linkLabel = doc.createElement('div');
      linkLabel.className = 'agy-rh-field-label';
      linkLabel.textContent = remoteHostState.customBaseUrl ? 'Direct Tunnel Pairing Link' : 'Direct / LAN Pairing Link';
      info.appendChild(linkLabel);

      var urlBox = doc.createElement('div');
      urlBox.className = 'agy-rh-url-box';
      var urlCode = doc.createElement('code');
      urlCode.className = 'agy-rh-url-code';
      urlCode.setAttribute('data-testid', 'agy-rh-lan-url');
      urlCode.textContent = pairingUrl;
      urlCode.title = pairingUrl;
      urlBox.appendChild(urlCode);

      var copyBtn = doc.createElement('button');
      copyBtn.type = 'button';
      copyBtn.className = 'agy-remote-btn agy-remote-btn-primary';
      copyBtn.textContent = remoteHostState.copied ? 'Copied!' : 'Copy Pairing Link';
      copyBtn.addEventListener('click', function () {
        copyDesktopText(pairingUrl);
        remoteHostState.copied = true;
        if (remoteHostState.copyTimer) global.clearTimeout(remoteHostState.copyTimer);
        renderRemoteHostPanel(panel);
        remoteHostState.copyTimer = global.setTimeout(function () {
          remoteHostState.copyTimer = 0;
          remoteHostState.copied = false;
          if (panel.isConnected) renderRemoteHostPanel(panel);
        }, 1800);
      });
      urlBox.appendChild(copyBtn);
      info.appendChild(urlBox);

      if (lanIps.length > 0) {
        var chips = doc.createElement('div');
        chips.className = 'agy-rh-chips';
        for (var i = 0; i < lanIps.length; i++) {
          (function (ip) {
            var isChipActive = !remoteHostState.customBaseUrl && ip === remoteHostState.selectedIp;
            var chip = doc.createElement('button');
            chip.type = 'button';
            chip.className = 'agy-rh-chip' + (isChipActive ? ' active' : '');
            chip.textContent = ip;
            chip.addEventListener('click', function () {
              remoteHostState.selectedIp = ip;
              remoteHostState.customBaseUrl = '';
              remoteHostState.customBaseDraft = '';
              remoteHostState.customUrlError = '';
              remoteHostState.tunnel.autoAppliedUrl = '';
              remoteHostState.tunnel.tailscaleDismissed = true;
              saveCustomBaseUrl('');
              renderRemoteHostPanel(panel);
            });
            chips.appendChild(chip);
          })(lanIps[i]);
        }
        info.appendChild(chips);
      }

      // Auto HTTPS Tunnel (Cloudflare Quick Tunnel + Tailscale Serve auto-detect)
      var ts = remoteHostState.tunnel;
      var tunnelLblRow = doc.createElement('div');
      tunnelLblRow.className = 'agy-rh-tunnel-head';
      var tunnelLbl = doc.createElement('div');
      tunnelLbl.className = 'agy-rh-field-label';
      tunnelLbl.textContent = 'Auto HTTPS Tunnel (Internet / 5G, No Account)';
      tunnelLblRow.appendChild(tunnelLbl);

      var tunnelBadge = doc.createElement('span');
      tunnelBadge.setAttribute('data-testid', 'agy-rh-tunnel-status');
      if (ts.state === 'active' && ts.tunnelUrl) {
        tunnelBadge.className = 'agy-rh-badge active';
        tunnelBadge.textContent = 'Quick Tunnel Active';
      } else if (ts.state === 'downloading') {
        tunnelBadge.className = 'agy-rh-badge starting';
        tunnelBadge.textContent = ts.percent > 0 ? ('Downloading ' + ts.percent + '%') : 'Downloading...';
      } else if (ts.state === 'starting') {
        tunnelBadge.className = 'agy-rh-badge starting';
        tunnelBadge.textContent = 'Starting...';
      } else if (ts.state === 'error') {
        tunnelBadge.className = 'agy-rh-badge warn';
        tunnelBadge.textContent = 'Tunnel Error';
      } else if (ts.tailscaleServeUrl) {
        tunnelBadge.className = 'agy-rh-badge active';
        tunnelBadge.textContent = 'Tailscale Serve Detected';
      } else {
        tunnelBadge.className = 'agy-rh-badge';
        tunnelBadge.textContent = 'Off';
      }
      tunnelLblRow.appendChild(tunnelBadge);
      info.appendChild(tunnelLblRow);

      var tunnelRow = doc.createElement('div');
      tunnelRow.className = 'agy-rh-actions agy-rh-tunnel-row';

      if (ts.state === 'active' || ts.state === 'downloading' || ts.state === 'starting') {
        var stopTunBtn = doc.createElement('button');
        stopTunBtn.type = 'button';
        stopTunBtn.className = 'agy-remote-btn';
        stopTunBtn.setAttribute('data-testid', 'agy-rh-tunnel-stop-btn');
        stopTunBtn.disabled = ts.busy;
        stopTunBtn.textContent = ts.state === 'active' ? 'Stop Quick Tunnel' : 'Cancel Tunnel';
        stopTunBtn.addEventListener('click', function () {
          stopRemoteQuickTunnel(panel);
        });
        tunnelRow.appendChild(stopTunBtn);
      } else {
        var startTunBtn = doc.createElement('button');
        startTunBtn.type = 'button';
        startTunBtn.className = 'agy-remote-btn agy-remote-btn-primary';
        startTunBtn.setAttribute('data-testid', 'agy-rh-tunnel-start-btn');
        startTunBtn.disabled = ts.busy;
        startTunBtn.textContent = ts.installed ? 'Start Quick Tunnel (HTTPS)' : 'Auto-Start Quick Tunnel (HTTPS)';
        startTunBtn.addEventListener('click', function () {
          startRemoteQuickTunnel(panel);
        });
        tunnelRow.appendChild(startTunBtn);
      }

      if (ts.state === 'active' && ts.tunnelUrl) {
        var tunChip = doc.createElement('button');
        tunChip.type = 'button';
        tunChip.className = 'agy-rh-chip' + (remoteHostState.customBaseUrl === ts.tunnelUrl ? ' active' : '');
        tunChip.textContent = ts.tunnelUrl.replace(/^https?:\/\//i, '');
        tunChip.addEventListener('click', function () {
          remoteHostState.customBaseUrl = ts.tunnelUrl;
          remoteHostState.customBaseDraft = ts.tunnelUrl;
          remoteHostState.customUrlError = '';
          ts.autoAppliedUrl = ts.tunnelUrl;
          renderRemoteHostPanel(panel);
        });
        tunnelRow.appendChild(tunChip);
      }

      if (ts.tailscaleServeUrl) {
        var tsChip = doc.createElement('button');
        tsChip.type = 'button';
        tsChip.className = 'agy-rh-chip' + (remoteHostState.customBaseUrl === ts.tailscaleServeUrl ? ' active' : '');
        tsChip.setAttribute('data-testid', 'agy-rh-tailscale-chip');
        tsChip.textContent = 'Tailscale: ' + ts.tailscaleServeUrl.replace(/^https?:\/\//i, '');
        tsChip.addEventListener('click', function () {
          remoteHostState.customBaseUrl = ts.tailscaleServeUrl;
          remoteHostState.customBaseDraft = ts.tailscaleServeUrl;
          remoteHostState.customUrlError = '';
          ts.tailscaleDismissed = false;
          ts.autoAppliedUrl = ts.tailscaleServeUrl;
          renderRemoteHostPanel(panel);
        });
        tunnelRow.appendChild(tsChip);
      }

      var detectBtn = doc.createElement('button');
      detectBtn.type = 'button';
      detectBtn.className = 'agy-remote-btn';
      detectBtn.setAttribute('data-testid', 'agy-rh-tunnel-detect-btn');
      detectBtn.disabled = ts.loading;
      detectBtn.textContent = 'Detect';
      detectBtn.addEventListener('click', function () {
        refreshRemoteTunnelStatus(true);
      });
      tunnelRow.appendChild(detectBtn);
      info.appendChild(tunnelRow);

      if (ts.message && (ts.state === 'downloading' || ts.state === 'starting')) {
        var tMsg = doc.createElement('div');
        tMsg.className = 'agy-rh-hint';
        tMsg.textContent = ts.message;
        info.appendChild(tMsg);
      } else if (ts.state === 'idle' && !ts.tailscaleServeUrl) {
        var tHint = doc.createElement('div');
        tHint.className = 'agy-rh-hint';
        tHint.textContent = ts.installed
          ? 'Cloudflare Quick Tunnel fills the HTTPS URL & QR automatically (no account needed).'
          : 'First click auto-downloads official cloudflared and creates a free HTTPS tunnel URL (no account needed).';
        info.appendChild(tHint);
      }
      if (ts.lastError) {
        var tErr = doc.createElement('div');
        tErr.className = 'agy-rh-err';
        tErr.textContent = ts.lastError;
        info.appendChild(tErr);
      }

      // Optional Custom / Tunnel URL (Tailscale / Cloudflare Tunnel / Reverse Proxy)
      var customLbl = doc.createElement('div');
      customLbl.className = 'agy-rh-field-label';
      customLbl.textContent = 'Custom / Tunnel Base URL (Optional)';
      info.appendChild(customLbl);

      var customRow = doc.createElement('div');
      customRow.className = 'agy-rh-device-row agy-rh-custom-url-row';

      var customInput = doc.createElement('input');
      customInput.type = 'text';
      customInput.className = 'agy-rh-device-input';
      customInput.setAttribute('data-testid', 'agy-rh-custom-url-input');
      customInput.placeholder = 'https://my-pc.ts.net or Cloudflare Tunnel URL';
      customInput.value = remoteHostState.customBaseDraft;
      customInput.addEventListener('input', function () {
        remoteHostState.customBaseDraft = customInput.value;
      });
      function applyCustomUrl() {
        var res = normalizeCustomBaseUrl(customInput.value);
        if (!res.ok) {
          remoteHostState.customUrlError = res.error;
          renderRemoteHostPanel(panel);
          return;
        }
        remoteHostState.customUrlError = '';
        remoteHostState.customBaseUrl = res.value;
        remoteHostState.customBaseDraft = res.value;
        remoteHostState.tunnel.autoAppliedUrl = '';
        saveCustomBaseUrl(res.value);
        renderRemoteHostPanel(panel);
      }
      customInput.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter') {
          ev.preventDefault();
          applyCustomUrl();
        }
      });

      var applyUrlBtn = doc.createElement('button');
      applyUrlBtn.type = 'button';
      applyUrlBtn.className = 'agy-remote-btn';
      applyUrlBtn.textContent = 'Apply';
      applyUrlBtn.addEventListener('click', applyCustomUrl);

      customRow.appendChild(customInput);
      customRow.appendChild(applyUrlBtn);

      if (remoteHostState.customBaseUrl) {
        var clearUrlBtn = doc.createElement('button');
        clearUrlBtn.type = 'button';
        clearUrlBtn.className = 'agy-remote-btn';
        clearUrlBtn.textContent = 'Use LAN IP';
        clearUrlBtn.addEventListener('click', function () {
          remoteHostState.customBaseUrl = '';
          remoteHostState.customBaseDraft = '';
          remoteHostState.customUrlError = '';
          remoteHostState.tunnel.autoAppliedUrl = '';
          remoteHostState.tunnel.tailscaleDismissed = true;
          saveCustomBaseUrl('');
          renderRemoteHostPanel(panel);
        });
        customRow.appendChild(clearUrlBtn);
      }
      info.appendChild(customRow);

      if (remoteHostState.customUrlError) {
        var cErr = doc.createElement('div');
        cErr.className = 'agy-rh-err';
        cErr.textContent = remoteHostState.customUrlError;
        info.appendChild(cErr);
      }

      var actRow = doc.createElement('div');
      actRow.className = 'agy-rh-actions';
      var rotBtn = doc.createElement('button');
      rotBtn.type = 'button';
      rotBtn.className = 'agy-remote-btn';
      rotBtn.setAttribute('data-testid', 'agy-rh-rotate-btn');
      rotBtn.textContent = 'Rotate Pairing Token';
      rotBtn.addEventListener('click', function () {
        var b = bridge();
        if (!b || typeof b.desktopRotateRemoteHostToken !== 'function') return;
        try {
          var raw = b.desktopRotateRemoteHostToken(tok());
          var next = raw ? JSON.parse(raw) : null;
          if (next && typeof next === 'object') {
            remoteHostState.data = next;
            remoteHostState.lastError = next.error ? String(next.error) : '';
          }
        } catch (_) {}
        renderRemoteHostPanel(panel);
      });
      actRow.appendChild(rotBtn);

      var refreshLanBtn = doc.createElement('button');
      refreshLanBtn.type = 'button';
      refreshLanBtn.className = 'agy-remote-btn';
      refreshLanBtn.textContent = 'Refresh Status';
      refreshLanBtn.addEventListener('click', function () {
        fetchRemoteHostStateSync();
        renderRemoteHostPanel(panel);
      });
      actRow.appendChild(refreshLanBtn);

      info.appendChild(actRow);
      body.appendChild(info);
      wrap.appendChild(body);
    }

    details.appendChild(wrap);
    return details;
  }

  function renderRemoteHostPanel(panel) {
    if (!panel || !doc) return;
    readNativeRemotePrefs();
    ensureNativeRemotePrefSubscription();
    while (panel.firstChild) panel.removeChild(panel.firstChild);

    var byokOnly = isDesktopByokOnlyMode();
    var nst = nativeRemoteState;
    var isOn = Boolean(nst.prefEnabled || nst.enabled);
    var isOnline = Boolean(nst.enabled && nst.instanceId);
    var isConnecting = Boolean(isOn && !isOnline && (nst.loading || nst.polling || nst.toggling));
    var pairing = nst.pairingData;
    var canonicalUrl = isOnline ? buildNativeRemotePairingUrl(nst, pairing) : '';

    var directSection = buildLanBrowserSection(panel, byokOnly);
    var cloudSection = doc.createElement('div');
    cloudSection.className = 'agy-rh-cloud-section' + (byokOnly ? ' agy-rh-cloud-secondary' : '');

    // 1. Header Row: Cloud WebRTC Remote Control (This PC)
    var head = doc.createElement('div');
    head.className = 'agy-rh-head';

    var titleWrap = doc.createElement('div');
    titleWrap.className = 'agy-rh-title-wrap';
    var ttl = doc.createElement('span');
    ttl.className = 'agy-rh-title';
    ttl.textContent = 'Cloud WebRTC Remote Control (This PC)';
    titleWrap.appendChild(ttl);

    var statusBadge = doc.createElement('span');
    statusBadge.setAttribute('data-testid', 'agy-rh-native-status');
    if (isOnline) {
      statusBadge.className = 'agy-rh-badge active';
      statusBadge.textContent = 'Online \u00b7 Native WebRTC';
    } else if (isConnecting) {
      statusBadge.className = 'agy-rh-badge starting';
      statusBadge.textContent = 'Starting Desktop RTC...';
    } else if (byokOnly && !isOn) {
      statusBadge.className = 'agy-rh-badge';
      statusBadge.textContent = 'Requires Google Account';
    } else if (isOn) {
      statusBadge.className = 'agy-rh-badge warn';
      statusBadge.textContent = 'Waiting for Relay';
    } else {
      statusBadge.className = 'agy-rh-badge';
      statusBadge.textContent = 'Off';
    }
    titleWrap.appendChild(statusBadge);
    head.appendChild(titleWrap);

    // Master Enable Remote Control switch (synced with upstream mj.REMOTE_CONTROL_ENABLED)
    var toggleBtn = doc.createElement('button');
    toggleBtn.type = 'button';
    toggleBtn.className = 'agy-rh-switch';
    toggleBtn.style.border = 'none';
    toggleBtn.style.background = 'transparent';
    toggleBtn.style.padding = '0';
    toggleBtn.setAttribute('role', 'switch');
    toggleBtn.setAttribute('aria-checked', isOn ? 'true' : 'false');
    toggleBtn.setAttribute('data-testid', 'agy-rh-toggle');
    toggleBtn.disabled = nst.toggling;

    var swTrack = doc.createElement('span');
    swTrack.className = 'agy-rh-switch-track' + (isOn ? ' on' : '');
    var swKnob = doc.createElement('span');
    swKnob.className = 'agy-rh-switch-knob';
    swTrack.appendChild(swKnob);
    var swLbl = doc.createElement('span');
    swLbl.textContent = isOn ? 'Enabled' : 'Off';
    toggleBtn.appendChild(swTrack);
    toggleBtn.appendChild(swLbl);
    toggleBtn.addEventListener('click', function () {
      setNativeRemoteEnabled(!isOn);
    });
    head.appendChild(toggleBtn);
    cloudSection.appendChild(head);

    if (nst.error && !(byokOnly && !isOn)) {
      var errEl = doc.createElement('div');
      errEl.className = 'agy-rh-err';
      errEl.textContent = nst.error;
      cloudSection.appendChild(errEl);
    }

    // 2. Device Name row when Remote Control is turned on
    if (isOn && global.__agNativeRemotePrefs) {
      var devRow = doc.createElement('div');
      devRow.className = 'agy-rh-device-row';

      var devLbl = doc.createElement('label');
      devLbl.className = 'agy-rh-device-label';
      devLbl.textContent = 'Device name';
      devLbl.setAttribute('for', 'agy-rh-hostname-input');

      var devInput = doc.createElement('input');
      devInput.type = 'text';
      devInput.id = 'agy-rh-hostname-input';
      devInput.className = 'agy-rh-device-input';
      devInput.setAttribute('data-testid', 'agy-rh-hostname-input');
      devInput.placeholder = 'Optional nickname shown on Paragrav Mobile';
      devInput.value = nst.draftHostname;
      devInput.addEventListener('input', function () {
        nst.draftHostname = devInput.value;
        nst.hostnameDirty = true;
      });
      devInput.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter') {
          ev.preventDefault();
          saveNativeRemoteHostname(devInput.value);
        }
      });

      var saveHostBtn = doc.createElement('button');
      saveHostBtn.type = 'button';
      saveHostBtn.className = 'agy-remote-btn';
      saveHostBtn.disabled = nst.savingHostname;
      saveHostBtn.textContent = nst.savingHostname ? 'Saving...' : 'Save Name';
      saveHostBtn.addEventListener('click', function () {
        saveNativeRemoteHostname(devInput.value);
      });

      devRow.appendChild(devLbl);
      devRow.appendChild(devInput);
      devRow.appendChild(saveHostBtn);
      cloudSection.appendChild(devRow);
    }

    // 3. Body: Cloud WebRTC QR & Desktop ID when online, or status/CTA
    if (isOnline && canonicalUrl) {
      var body = doc.createElement('div');
      body.className = 'agy-rh-body';

      var qrBox = doc.createElement('div');
      qrBox.className = 'agy-rh-qr-box';
      qrBox.setAttribute('data-testid', 'agy-rh-qr-box');
      var qrSvg = generateQrSvg(canonicalUrl, 164);
      if (qrSvg) {
        var qrSlot = doc.createElement('div');
        qrSlot.innerHTML = qrSvg;
        qrBox.appendChild(qrSlot);
      }
      var qrCap = doc.createElement('span');
      qrCap.className = 'agy-rh-qr-cap';
      qrCap.textContent = 'Scan with Paragrav Mobile';
      qrBox.appendChild(qrCap);
      body.appendChild(qrBox);

      var info = doc.createElement('div');
      info.className = 'agy-rh-info';

      var hint1 = doc.createElement('div');
      hint1.className = 'agy-rh-hint';
      hint1.textContent = 'Scan this Cloud WebRTC Remote Control QR code from Paragrav Mobile, or tap this PC under Online Desktops when signed into the same Google account.';
      info.appendChild(hint1);

      // Host pairing 10-digit code if enterprise/hostPairingEnabled
      if (nst.hostPairingEnabled && pairing && pairing.pairingRequired && pairing.pairingCode) {
        var codeLbl = doc.createElement('div');
        codeLbl.className = 'agy-rh-field-label';
        codeLbl.textContent = 'One-Time Pairing Code';
        info.appendChild(codeLbl);

        var codeRow = doc.createElement('div');
        codeRow.className = 'agy-rh-actions';
        var codeBadge = doc.createElement('span');
        codeBadge.className = 'agy-rh-pairing-code';
        codeBadge.setAttribute('data-testid', 'agy-rh-pairing-code');
        codeBadge.textContent = formatPairingCodeDisplay(pairing.pairingCode);
        var copyCodeBtn = doc.createElement('button');
        copyCodeBtn.type = 'button';
        copyCodeBtn.className = 'agy-remote-btn';
        copyCodeBtn.textContent = nst.copiedField === 'code' ? 'Copied!' : 'Copy Code';
        copyCodeBtn.addEventListener('click', function () {
          copyDesktopText(pairing.pairingCode);
          flashNativeCopied('code');
        });
        codeRow.appendChild(codeBadge);
        codeRow.appendChild(copyCodeBtn);
        info.appendChild(codeRow);
      }

      // Desktop ID row
      var idLbl = doc.createElement('div');
      idLbl.className = 'agy-rh-field-label';
      idLbl.textContent = 'Desktop ID';
      info.appendChild(idLbl);

      var idBox = doc.createElement('div');
      idBox.className = 'agy-rh-url-box';
      var idCode = doc.createElement('code');
      idCode.className = 'agy-rh-url-code';
      idCode.setAttribute('data-testid', 'agy-rh-instance-id');
      idCode.textContent = nst.instanceId;
      idCode.title = nst.instanceId;
      var copyIdBtn = doc.createElement('button');
      copyIdBtn.type = 'button';
      copyIdBtn.className = 'agy-remote-btn';
      copyIdBtn.setAttribute('data-testid', 'agy-rh-copy-id-btn');
      copyIdBtn.textContent = nst.copiedField === 'id' ? 'Copied!' : 'Copy ID';
      copyIdBtn.addEventListener('click', function () {
        copyDesktopText(nst.instanceId);
        flashNativeCopied('id');
      });
      idBox.appendChild(idCode);
      idBox.appendChild(copyIdBtn);
      info.appendChild(idBox);

      // Canonical Cloud WebRTC Remote Control Link row
      var linkLbl = doc.createElement('div');
      linkLbl.className = 'agy-rh-field-label';
      linkLbl.textContent = 'Remote Control Link';
      info.appendChild(linkLbl);

      var urlBox = doc.createElement('div');
      urlBox.className = 'agy-rh-url-box';
      var urlCode = doc.createElement('code');
      urlCode.className = 'agy-rh-url-code';
      urlCode.setAttribute('data-testid', 'agy-rh-pairing-url');
      urlCode.textContent = canonicalUrl;
      urlCode.title = canonicalUrl;
      var copyBtn = doc.createElement('button');
      copyBtn.type = 'button';
      copyBtn.className = 'agy-remote-btn agy-remote-btn-primary';
      copyBtn.setAttribute('data-testid', 'agy-rh-copy-btn');
      copyBtn.textContent = nst.copiedField === 'url' ? 'Copied!' : 'Copy Link';
      copyBtn.addEventListener('click', function () {
        copyDesktopText(canonicalUrl);
        flashNativeCopied('url');
      });
      urlBox.appendChild(urlCode);
      urlBox.appendChild(copyBtn);
      info.appendChild(urlBox);

      var actRow = doc.createElement('div');
      actRow.className = 'agy-rh-actions';

      if (nst.hostPairingEnabled) {
        var pairBtn = doc.createElement('button');
        pairBtn.type = 'button';
        pairBtn.className = 'agy-remote-btn agy-remote-btn-primary';
        pairBtn.disabled = nst.pairingLoading;
        pairBtn.textContent = nst.pairingLoading ? 'Generating...' : (pairing ? 'New Pairing Code' : 'Generate Pairing Code');
        pairBtn.addEventListener('click', requestNativeHostPairing);
        actRow.appendChild(pairBtn);
      }

      var refBtn = doc.createElement('button');
      refBtn.type = 'button';
      refBtn.className = 'agy-remote-btn';
      refBtn.textContent = 'Refresh';
      refBtn.addEventListener('click', function () {
        refreshNativeRemoteInfo(true);
      });
      actRow.appendChild(refBtn);

      if (doc.querySelector('[data-testid="settings-nav-item-Credentials"]')) {
        var envBtn = doc.createElement('button');
        envBtn.type = 'button';
        envBtn.className = 'agy-remote-btn';
        envBtn.textContent = 'Open Native Environments';
        envBtn.addEventListener('click', openNativeEnvironmentsSettings);
        actRow.appendChild(envBtn);
      }

      info.appendChild(actRow);
      body.appendChild(info);
      cloudSection.appendChild(body);
    } else if (isConnecting) {
      var connHint = doc.createElement('div');
      connHint.className = 'agy-rh-hint';
      connHint.textContent = 'Starting Desktop RTC sidecar and registering this PC with the WebRTC relay... Your QR code and Desktop ID will appear automatically.';
      cloudSection.appendChild(connHint);
    } else if (isOn) {
      var waitHint = doc.createElement('div');
      waitHint.className = 'agy-rh-hint';
      waitHint.textContent = 'Cloud WebRTC Remote Control is enabled, but this PC has not received an online Desktop ID yet. Sign into a Google account (Settings -> Account) to use Cloud WebRTC Relay, or use Direct / LAN Remote Control without an account.';
      cloudSection.appendChild(waitHint);

      var waitAct = doc.createElement('div');
      waitAct.className = 'agy-rh-actions';
      var retryBtn = doc.createElement('button');
      retryBtn.type = 'button';
      retryBtn.className = 'agy-remote-btn agy-remote-btn-primary';
      retryBtn.textContent = 'Retry Connection';
      retryBtn.addEventListener('click', function () {
        refreshNativeRemoteInfo(true);
      });
      waitAct.appendChild(retryBtn);

      if (doc.querySelector('[data-testid="settings-nav-item-Credentials"]')) {
        var envBtn2 = doc.createElement('button');
        envBtn2.type = 'button';
        envBtn2.className = 'agy-remote-btn';
        envBtn2.textContent = 'Open Environments Settings';
        envBtn2.addEventListener('click', openNativeEnvironmentsSettings);
        waitAct.appendChild(envBtn2);
      }
      cloudSection.appendChild(waitAct);
    } else {
      var offHint = doc.createElement('div');
      offHint.className = 'agy-rh-hint';
      offHint.textContent = byokOnly
        ? 'Cloud WebRTC Relay requires signing into a Google account. Use Direct / LAN Remote Control above for account-free BYOK & Local AI remote access, or sign in under Settings -> Account to enable Cloud WebRTC.'
        : 'Enable Cloud WebRTC Remote Control to control this Windows PC from Paragrav Mobile via WebRTC relay. Once enabled, this PC displays a scannable QR code and appears automatically under Online Desktops on your phone.';
      cloudSection.appendChild(offHint);

      var offAct = doc.createElement('div');
      offAct.className = 'agy-rh-actions';
      var enableBtn = doc.createElement('button');
      enableBtn.type = 'button';
      enableBtn.className = 'agy-remote-btn' + (byokOnly ? '' : ' agy-remote-btn-primary');
      enableBtn.setAttribute('data-testid', 'agy-rh-enable-btn');
      enableBtn.textContent = 'Enable Remote Control & Show QR';
      enableBtn.addEventListener('click', function () {
        setNativeRemoteEnabled(true);
      });
      offAct.appendChild(enableBtn);
      cloudSection.appendChild(offAct);
    }

    if (byokOnly) {
      panel.appendChild(directSection);
      panel.appendChild(cloudSection);
    } else {
      panel.appendChild(cloudSection);
      panel.appendChild(directSection);
    }
  }

  function mountRemoteHostPanel(remoteModal) {
    if (!remoteModal || !doc || isLanMobileTouch) return;
    // Item #2 (#123): Mount directly inside .agy-remote-modal (sibling of hidden legacy
    // .agy-remote-body) so async Android client re-renders (body.innerHTML='') can never
    // wipe or flicker the host panel, and zero legacy Android client sections are shown.
    var existing = remoteModal.querySelector('#agy-desktop-remote-host-panel');
    if (existing) {
      if (existing.parentElement !== remoteModal) {
        var hdrMove = remoteModal.querySelector('.agy-remote-header');
        if (hdrMove && hdrMove.nextSibling) {
          remoteModal.insertBefore(existing, hdrMove.nextSibling);
        } else {
          remoteModal.appendChild(existing);
        }
      }
      return;
    }

    var panel = doc.createElement('div');
    panel.id = 'agy-desktop-remote-host-panel';
    panel.setAttribute('data-agy-desktop-native', '1');
    panel.setAttribute('data-testid', 'desktop-remote-host-panel');
    var header = remoteModal.querySelector('.agy-remote-header');
    if (header && header.nextSibling) {
      remoteModal.insertBefore(panel, header.nextSibling);
    } else if (remoteModal.firstChild) {
      remoteModal.insertBefore(panel, remoteModal.firstChild);
    } else {
      remoteModal.appendChild(panel);
    }
    fetchRemoteHostStateSync();
    readNativeRemotePrefs();
    ensureNativeRemotePrefSubscription();
    renderRemoteHostPanel(panel);
    if (!isDesktopByokOnlyMode() || nativeRemoteState.prefEnabled) {
      refreshNativeRemoteInfo(Boolean(nativeRemoteState.prefEnabled));
    }
  }

  // --------------------------------------------------------------------------
  // 7d. Desktop Local AI CUDA & Live VRAM Panel (Item #2)
  // --------------------------------------------------------------------------
  var localAiDesktopState = {
    data: null,
    statusMsg: '',
    statusErr: false,
    installing: false,
    installPercent: -1,
    installMeta: '',
    lastFetchedAt: 0
  };

  function fetchLocalAiStateSync(force) {
    var now = Date.now();
    if (!force && localAiDesktopState.data && (now - localAiDesktopState.lastFetchedAt) < 1500) {
      return localAiDesktopState.data;
    }
    try {
      var b = bridge();
      if (!b || typeof b.getLocalLlmState !== 'function') return localAiDesktopState.data;
      var raw = b.getLocalLlmState(tok());
      if (!raw) return localAiDesktopState.data;
      var parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object' && parsed.ok !== false) {
        localAiDesktopState.data = parsed;
        localAiDesktopState.lastFetchedAt = now;
        if (parsed.runtime && typeof parsed.runtime.installing === 'boolean') {
          localAiDesktopState.installing = parsed.runtime.installing;
        }
      }
    } catch (_) {}
    return localAiDesktopState.data;
  }

  function formatGbShort(mb) {
    var n = Number(mb || 0);
    if (!isFinite(n) || n <= 0) return '0.0 GB';
    return (n / 1024).toFixed(1) + ' GB';
  }

  function renderLocalAiCudaPanel(panel, data) {
    if (!panel || !doc || !data) return;
    while (panel.firstChild) panel.removeChild(panel.firstChild);

    var rt = (data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
    var gpu = (rt.gpu && typeof rt.gpu === 'object') ? rt.gpu : {};
    var dev = (data.device && typeof data.device === 'object') ? data.device : {};
    var srv = (data.server && typeof data.server === 'object') ? data.server : {};
    var settings = (data.settings && typeof data.settings === 'object') ? data.settings : {};
    var backends = (rt.backends && typeof rt.backends === 'object') ? rt.backends : {};

    var hasCuda = Boolean(gpu.cuda || dev.cudaReady || backends.cuda);
    var hasVulkan = Boolean(gpu.vulkan || dev.vulkanReady || backends.vulkan);
    var gpuDetected = Boolean(gpu.detected || dev.gpuDetected);
    var gpuName = String(gpu.name || dev.gpuName || (gpuDetected ? 'Dedicated GPU' : 'Windows x64 CPU'));
    var driverVer = String(gpu.cudaDriverVersion || dev.cudaDriverVersion || '');
    var totalVram = Number(gpu.vramTotalMb || dev.vramTotalMb || gpu.vramMb || dev.gpuVramMb || 0);
    var freeVram = Number(gpu.vramFreeMb || dev.vramFreeMb || 0);
    var usedVram = Number(gpu.vramUsedMb || dev.vramUsedMb || 0);
    if (usedVram <= 0 && totalVram > 0 && freeVram > 0 && freeVram <= totalVram) {
      usedVram = totalVram - freeVram;
    }
    var curBackend = String(settings.backend || (hasCuda ? 'cuda' : 'cpu')).toLowerCase();
    var curGpuLayers = settings.gpuLayers !== undefined ? Number(settings.gpuLayers) : -1;
    var curCtxSize = Number(settings.contextSize || dev.recommendedCtxSize || 8192);
    var curFlashAttn = settings.flashAttn !== undefined ? Boolean(settings.flashAttn) : true;
    var rtInstalled = Boolean(rt.installed);
    var rtInstalling = Boolean(rt.installing || localAiDesktopState.installing);
    var srvRunning = Boolean(srv.running || srv.state === 'running');

    // Header: GPU Name + CUDA/Driver Badges
    var head = doc.createElement('div');
    head.className = 'agy-cuda-head';

    var nameEl = doc.createElement('span');
    nameEl.className = 'agy-cuda-gpu-name';
    nameEl.setAttribute('data-testid', 'agy-cuda-gpu-name');
    nameEl.textContent = gpuName;
    head.appendChild(nameEl);

    var badges = doc.createElement('div');
    badges.className = 'agy-cuda-badges';
    if (hasCuda) {
      var cudaPill = doc.createElement('span');
      cudaPill.className = 'agy-cuda-pill cuda';
      cudaPill.textContent = driverVer ? ('CUDA Ready \u00b7 Driver ' + driverVer) : 'CUDA Ready';
      badges.appendChild(cudaPill);
    } else if (hasVulkan && gpuDetected) {
      var vkPill = doc.createElement('span');
      vkPill.className = 'agy-cuda-pill';
      vkPill.textContent = 'Vulkan GPU';
      badges.appendChild(vkPill);
    } else {
      var cpuPill = doc.createElement('span');
      cpuPill.className = 'agy-cuda-pill';
      cpuPill.textContent = 'CPU Mode (x64)';
      badges.appendChild(cpuPill);
    }

    var rtPill = doc.createElement('span');
    rtPill.className = 'agy-cuda-pill' + (rtInstalled ? ' cuda' : '');
    var installedVer = String(rt.llamaVersion || '').trim();
    var installedBe = String(rt.llamaBackend || '').trim().toUpperCase();
    var rtReadyText = 'llama.cpp Ready';
    if (installedBe && installedVer) rtReadyText = 'llama.cpp ' + installedBe + ' \u00b7 ' + installedVer;
    else if (installedBe) rtReadyText = 'llama.cpp ' + installedBe;
    else if (installedVer) rtReadyText = 'llama.cpp ' + installedVer;
    rtPill.textContent = rtInstalling ? 'Installing Runtime...' : (rtInstalled ? rtReadyText : 'Runtime Needed');
    badges.appendChild(rtPill);
    if (srvRunning && srv.activeDevice) {
      var devPill = doc.createElement('span');
      devPill.className = 'agy-cuda-pill cuda';
      devPill.textContent = 'Offloaded: ' + String(srv.activeDevice);
      badges.appendChild(devPill);
    }
    head.appendChild(badges);
    panel.appendChild(head);

    // Live VRAM Telemetry Bar
    if (totalVram > 0) {
      var vramPct = Math.max(0, Math.min(100, Math.round((usedVram / totalVram) * 100)));
      var vramRow = doc.createElement('div');
      vramRow.className = 'agy-cuda-vram-row';
      var leftV = doc.createElement('span');
      leftV.textContent = freeVram > 0
        ? ('GPU VRAM (Free / Total): ' + formatGbShort(freeVram) + ' / ' + formatGbShort(totalVram))
        : ('GPU VRAM Total: ' + formatGbShort(totalVram));
      var rightV = doc.createElement('span');
      rightV.textContent = usedVram > 0 ? (formatGbShort(usedVram) + ' used (' + vramPct + '%)') : '';
      vramRow.appendChild(leftV);
      vramRow.appendChild(rightV);
      panel.appendChild(vramRow);

      var track = doc.createElement('div');
      track.className = 'agy-cuda-vram-track';
      var fill = doc.createElement('div');
      fill.className = 'agy-cuda-vram-fill' + (vramPct >= 90 ? ' high' : (vramPct >= 75 ? ' warn' : ''));
      fill.style.width = vramPct + '%';
      track.appendChild(fill);
      panel.appendChild(track);
    }

    function applyLocalSetting(patchObj, okLabel) {
      var b = bridge();
      if (!b || typeof b.saveLocalLlmSettings !== 'function') return;
      patchObj.autoRestart = srvRunning;
      try {
        var raw = b.saveLocalLlmSettings(tok(), JSON.stringify(patchObj));
        var parsed = raw ? JSON.parse(raw) : null;
        if (parsed && parsed.ok !== false) {
          localAiDesktopState.data = parsed;
          localAiDesktopState.lastFetchedAt = Date.now();
          localAiDesktopState.statusErr = false;
          localAiDesktopState.statusMsg = okLabel + (parsed.restartRequired ? ' (reload active model to apply)' : '');
        } else {
          localAiDesktopState.statusErr = true;
          localAiDesktopState.statusMsg = (parsed && parsed.error) || 'Failed to update Local AI setting.';
        }
      } catch (e) {
        localAiDesktopState.statusErr = true;
        localAiDesktopState.statusMsg = String((e && e.message) || e || 'Failed to update Local AI setting.');
      }
      renderLocalAiCudaPanel(panel, localAiDesktopState.data || data);
    }

    // Desktop Accelerator, GPU Layers & Context Controls
    var grid = doc.createElement('div');
    grid.className = 'agy-cuda-controls-grid';

    // 1. Compute Accelerator (CUDA / Vulkan / CPU)
    var accelGroup = doc.createElement('div');
    accelGroup.className = 'agy-cuda-ctrl-group';
    var accelLbl = doc.createElement('div');
    accelLbl.className = 'agy-cuda-ctrl-label';
    accelLbl.textContent = 'Desktop Accelerator';
    accelGroup.appendChild(accelLbl);

    var accelSeg = doc.createElement('div');
    accelSeg.className = 'agy-cuda-seg';
    var accelChoices = [];
    if (hasCuda) accelChoices.push({ id: 'cuda', label: 'CUDA (NVIDIA)' });
    if (hasVulkan) accelChoices.push({ id: 'vulkan', label: 'Vulkan GPU' });
    accelChoices.push({ id: 'cpu', label: 'CPU (x64)' });
    for (var ai = 0; ai < accelChoices.length; ai++) {
      (function (ch) {
        var btn = doc.createElement('button');
        btn.type = 'button';
        btn.className = 'agy-cuda-seg-btn' + (curBackend === ch.id ? ' active' : '');
        btn.setAttribute('data-agy-desktop-accel', ch.id);
        btn.textContent = ch.label;
        btn.addEventListener('click', function () {
          applyLocalSetting({ backend: ch.id }, 'Accelerator set to ' + ch.label);
        });
        accelSeg.appendChild(btn);
      })(accelChoices[ai]);
    }
    accelGroup.appendChild(accelSeg);
    grid.appendChild(accelGroup);

    // 2. GPU Offload Layers (-ngl) when GPU detected
    if (hasCuda || (hasVulkan && gpuDetected)) {
      var nglGroup = doc.createElement('div');
      nglGroup.className = 'agy-cuda-ctrl-group';
      var nglLbl = doc.createElement('div');
      nglLbl.className = 'agy-cuda-ctrl-label';
      nglLbl.textContent = 'GPU Offload Layers';
      nglGroup.appendChild(nglLbl);

      var nglSeg = doc.createElement('div');
      nglSeg.className = 'agy-cuda-seg';
      var nglOpts = [
        { val: -1, label: 'Auto' },
        { val: 99, label: 'Full GPU' },
        { val: 20, label: 'Partial' },
        { val: 0, label: 'CPU Only' }
      ];
      for (var ni = 0; ni < nglOpts.length; ni++) {
        (function (opt) {
          var isAct = curGpuLayers === opt.val || (opt.val === 99 && curGpuLayers >= 64);
          var btn = doc.createElement('button');
          btn.type = 'button';
          btn.className = 'agy-cuda-seg-btn' + (isAct ? ' active' : '');
          btn.textContent = opt.label;
          btn.addEventListener('click', function () {
            applyLocalSetting({ gpuLayers: opt.val }, 'GPU offload set to ' + opt.label);
          });
          nglSeg.appendChild(btn);
        })(nglOpts[ni]);
      }
      nglGroup.appendChild(nglSeg);
      grid.appendChild(nglGroup);
    }

    // 3. Context Size (4K / 8K / 16K / 32K)
    var ctxGroup = doc.createElement('div');
    ctxGroup.className = 'agy-cuda-ctrl-group';
    var ctxLbl = doc.createElement('div');
    ctxLbl.className = 'agy-cuda-ctrl-label';
    ctxLbl.textContent = 'Context Window';
    ctxGroup.appendChild(ctxLbl);

    var ctxSeg = doc.createElement('div');
    ctxSeg.className = 'agy-cuda-seg';
    var ctxOpts = [
      { val: 4096, label: '4K' },
      { val: 8192, label: '8K' },
      { val: 16384, label: '16K' },
      { val: 32768, label: '32K' }
    ];
    for (var ci = 0; ci < ctxOpts.length; ci++) {
      (function (opt) {
        var btn = doc.createElement('button');
        btn.type = 'button';
        btn.className = 'agy-cuda-seg-btn' + (curCtxSize === opt.val ? ' active' : '');
        btn.textContent = opt.label;
        btn.addEventListener('click', function () {
          applyLocalSetting({ contextSize: opt.val }, 'Context size set to ' + opt.label);
        });
        ctxSeg.appendChild(btn);
      })(ctxOpts[ci]);
    }
    ctxGroup.appendChild(ctxSeg);
    grid.appendChild(ctxGroup);

    panel.appendChild(grid);

    // Action Row: Install llama.cpp (CUDA) + Flash Attention toggle
    var actions = doc.createElement('div');
    actions.className = 'agy-cuda-actions';

    var targetBackend = hasCuda ? 'cuda' : (hasVulkan && gpuDetected ? 'vulkan' : 'cpu');
    var installLabel = targetBackend === 'cuda'
      ? (rtInstalled ? 'Reinstall / Update llama.cpp (CUDA)' : 'Install llama.cpp (CUDA)')
      : (targetBackend === 'vulkan'
          ? (rtInstalled ? 'Update llama.cpp (Vulkan)' : 'Install llama.cpp (Vulkan)')
          : (rtInstalled ? 'Update llama.cpp (CPU)' : 'Install llama.cpp (CPU)'));

    var instBtn = doc.createElement('button');
    instBtn.type = 'button';
    instBtn.className = 'agy-ai-btn' + (rtInstalled ? ' agy-ai-btn-sm' : ' agy-ai-btn-primary');
    instBtn.setAttribute('data-testid', 'agy-desktop-install-cuda');
    instBtn.disabled = rtInstalling;
    instBtn.textContent = rtInstalling ? ('Installing llama.cpp (' + targetBackend.toUpperCase() + ')...') : installLabel;
    instBtn.addEventListener('click', function () {
      if (localAiDesktopState.installing) return;
      var b = bridge();
      if (!b || typeof b.installLocalLlmRuntime !== 'function') return;
      localAiDesktopState.installing = true;
      localAiDesktopState.statusErr = false;
      localAiDesktopState.statusMsg = 'Downloading & installing llama.cpp (' + targetBackend.toUpperCase() + ')...';
      renderLocalAiCudaPanel(panel, localAiDesktopState.data || data);
      try {
        b.installLocalLlmRuntime(tok(), targetBackend);
      } catch (e) {
        localAiDesktopState.installing = false;
        localAiDesktopState.statusErr = true;
        localAiDesktopState.statusMsg = String((e && e.message) || e || 'Install failed');
        renderLocalAiCudaPanel(panel, localAiDesktopState.data || data);
      }
    });
    actions.appendChild(instBtn);

    if (hasCuda || (hasVulkan && gpuDetected)) {
      var faBtn = doc.createElement('button');
      faBtn.type = 'button';
      faBtn.className = 'agy-cuda-seg-btn' + (curFlashAttn ? ' active' : '');
      faBtn.textContent = 'Flash Attention: ' + (curFlashAttn ? 'On' : 'Off');
      faBtn.addEventListener('click', function () {
        applyLocalSetting({ flashAttn: !curFlashAttn }, 'Flash Attention ' + (!curFlashAttn ? 'enabled' : 'disabled'));
      });
      actions.appendChild(faBtn);
    }

    var refBtn = doc.createElement('button');
    refBtn.type = 'button';
    refBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    refBtn.textContent = 'Refresh GPU';
    refBtn.addEventListener('click', function () {
      var fresh = fetchLocalAiStateSync(true);
      if (fresh) renderLocalAiCudaPanel(panel, fresh);
    });
    actions.appendChild(refBtn);
    panel.appendChild(actions);

    if (rtInstalling && localAiDesktopState.installPercent >= 0) {
      var dlWrap = doc.createElement('div');
      dlWrap.className = 'agy-cuda-dl-wrap';
      var dlMeta = doc.createElement('div');
      dlMeta.className = 'agy-cuda-dl-meta';
      var dlLeft = doc.createElement('span');
      dlLeft.textContent = localAiDesktopState.installMeta || 'Downloading runtime...';
      var dlRight = doc.createElement('span');
      dlRight.textContent = Math.max(0, Math.min(100, Math.round(localAiDesktopState.installPercent))) + '%';
      dlMeta.appendChild(dlLeft);
      dlMeta.appendChild(dlRight);
      dlWrap.appendChild(dlMeta);
      var dlTrack = doc.createElement('div');
      dlTrack.className = 'agy-cuda-vram-track';
      var dlFill = doc.createElement('div');
      dlFill.className = 'agy-cuda-dl-fill';
      dlFill.style.width = Math.max(0, Math.min(100, Math.round(localAiDesktopState.installPercent))) + '%';
      dlTrack.appendChild(dlFill);
      dlWrap.appendChild(dlTrack);
      panel.appendChild(dlWrap);
    }

    if (localAiDesktopState.statusMsg) {
      var stEl = doc.createElement('div');
      stEl.className = 'agy-cuda-status ' + (localAiDesktopState.statusErr ? 'err' : 'ok');
      stEl.textContent = localAiDesktopState.statusMsg;
      panel.appendChild(stEl);
    }
  }

  function enhanceLocalAiModal(aiModal) {
    if (!aiModal || !doc) return;
    var metrics = aiModal.querySelector('.agy-hf-metrics');
    if (!metrics || !metrics.parentElement) return;

    // Native Engines sub-tab GPU/VRAM + llama.cpp controls already cover CUDA/Vulkan/CPU
    // on Windows Desktop; remove any legacy injected panel to avoid duplication.
    if (aiModal.querySelector('[data-agy-hf-native-desktop-gpu="1"]')) {
      var legacyPanel = aiModal.querySelector('#agy-desktop-cuda-panel');
      if (legacyPanel && legacyPanel.parentNode) {
        legacyPanel.parentNode.removeChild(legacyPanel);
      }
      return;
    }

    var data = fetchLocalAiStateSync(false);
    if (!data) return;

    var rt = (data.runtime && typeof data.runtime === 'object') ? data.runtime : {};
    var gpu = (rt.gpu && typeof rt.gpu === 'object') ? rt.gpu : {};
    var dev = (data.device && typeof data.device === 'object') ? data.device : {};
    var hasCuda = Boolean(gpu.cuda || dev.cudaReady || (rt.backends && rt.backends.cuda));

    // Upgrade upstream Install button to install CUDA when NVIDIA CUDA is available
    var upInstall = aiModal.querySelector('[data-agy-hf-install-runtime="1"]');
    if (upInstall && hasCuda && upInstall.getAttribute('data-agy-cuda-wired') !== '1') {
      upInstall.setAttribute('data-agy-cuda-wired', '1');
      if (!localAiDesktopState.installing) {
        upInstall.textContent = 'Install llama.cpp (CUDA)';
      }
      upInstall.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopImmediatePropagation();
        var b = bridge();
        if (b && typeof b.installLocalLlmRuntime === 'function') {
          localAiDesktopState.installing = true;
          localAiDesktopState.statusErr = false;
          localAiDesktopState.statusMsg = 'Downloading & installing llama.cpp (CUDA)...';
          b.installLocalLlmRuntime(tok(), 'cuda');
          var p = doc.getElementById('agy-desktop-cuda-panel');
          if (p) renderLocalAiCudaPanel(p, data);
        }
      }, true);
    }

    var panel = aiModal.querySelector('#agy-desktop-cuda-panel');
    if (!panel) {
      panel = doc.createElement('div');
      panel.id = 'agy-desktop-cuda-panel';
      panel.setAttribute('data-agy-desktop-native', '1');
      panel.setAttribute('data-testid', 'desktop-local-ai-cuda-panel');
      metrics.parentElement.insertBefore(panel, metrics.nextSibling);
      renderLocalAiCudaPanel(panel, data);
    }
  }

  // Chain __onAgLocalLlmEvent so CUDA install progress & completion update our panel live
  var prevLocalEventCb = global.__onAgLocalLlmEvent;
  global.__onAgLocalLlmEvent = function (rawPayload) {
    if (typeof prevLocalEventCb === 'function' && prevLocalEventCb !== global.__onAgLocalLlmEvent) {
      try { prevLocalEventCb.apply(global, arguments); } catch (_) {}
    }
    try {
      var ev = typeof rawPayload === 'string' ? JSON.parse(rawPayload) : rawPayload;
      if (!ev || typeof ev !== 'object') return;
      var kind = String(ev.type || ev.event || ev.kind || '');
      if (kind === 'install_start' || kind === 'install_log' || kind === 'runtime_install_progress') {
        localAiDesktopState.installing = true;
        localAiDesktopState.statusErr = false;
        localAiDesktopState.statusMsg = String(ev.message || ev.line || 'Installing llama.cpp...');
        if (typeof ev.percent === 'number' && isFinite(ev.percent)) {
          localAiDesktopState.installPercent = ev.percent;
        }
        if (typeof ev.downloadedBytes === 'number' && typeof ev.totalBytes === 'number' && ev.totalBytes > 0) {
          var dlMb = (ev.downloadedBytes / (1024 * 1024)).toFixed(1);
          var totMb = (ev.totalBytes / (1024 * 1024)).toFixed(1);
          var spd = (typeof ev.bytesPerSec === 'number' && ev.bytesPerSec > 0)
            ? (' \u00b7 ' + (ev.bytesPerSec / (1024 * 1024)).toFixed(1) + ' MB/s')
            : '';
          localAiDesktopState.installMeta = dlMb + ' / ' + totMb + ' MB' + spd;
        }
      } else if (kind === 'install_done' || kind === 'runtime_install_complete' || kind === 'runtimeInstalled') {
        localAiDesktopState.installing = false;
        localAiDesktopState.installPercent = -1;
        localAiDesktopState.installMeta = '';
        localAiDesktopState.statusErr = false;
        localAiDesktopState.statusMsg = String(ev.message || 'llama.cpp runtime installed and ready.');
        fetchLocalAiStateSync(true);
      } else if (kind === 'install_error' || kind === 'runtime_install_error') {
        localAiDesktopState.installing = false;
        localAiDesktopState.installPercent = -1;
        localAiDesktopState.installMeta = '';
        localAiDesktopState.statusErr = true;
        localAiDesktopState.statusMsg = String(ev.error || ev.message || 'Runtime installation failed.');
        fetchLocalAiStateSync(true);
      } else if (kind === 'server_started' || kind === 'server_stopped' || kind === 'server_error') {
        fetchLocalAiStateSync(true);
        updateStatusBarModel();
      }
      var p = doc && doc.getElementById('agy-desktop-cuda-panel');
      if (p && p.isConnected && localAiDesktopState.data) {
        renderLocalAiCudaPanel(p, localAiDesktopState.data);
      }
    } catch (_) {}
  };

  // --------------------------------------------------------------------------
  // 7e. Settings Sidebar 1:1 Paragrav Android Parity (Item #4) & Seasonal Sync (Item #5)
  // --------------------------------------------------------------------------
  var NAV_ICON_PATHS = {
    apps: 'M4 8h4V4H4v4zm6 12h4v-4h-4v4zm-6 0h4v-4H4v4zm0-6h4v-4H4v4zm6 0h4v-4h-4v4zm6-10v4h4V4h-4zm-6 4h4V4h-4v4zm6 6h4v-4h-4v4zm0 6h4v-4h-4v4z',
    computer: 'M20 18c1.1 0 1.99-.9 1.99-2L22 6c0-1.1-.9-2-2-2H4c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2H0v2h24v-2h-4zM4 6h16v10H4V6z'
  };

  function replaceSettingsNavIcon(btn, iconKey) {
    if (!btn || !doc || btn.getAttribute('data-agy-icon-fixed') === iconKey) return;
    var pathD = NAV_ICON_PATHS[iconKey];
    if (!pathD) return;
    var svg = doc.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('class', 'agy-nav-svg-icon shrink-0');
    svg.setAttribute('width', '18');
    svg.setAttribute('height', '18');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('fill', 'currentColor');
    svg.setAttribute('aria-hidden', 'true');
    var p = doc.createElementNS('http://www.w3.org/2000/svg', 'path');
    p.setAttribute('d', pathD);
    svg.appendChild(p);

    var oldIcon = btn.querySelector('.google-symbols, svg');
    if (oldIcon && oldIcon.parentNode) {
      oldIcon.parentNode.replaceChild(svg, oldIcon);
    } else if (btn.firstChild) {
      btn.insertBefore(svg, btn.firstChild);
    } else {
      btn.appendChild(svg);
    }
    btn.setAttribute('data-agy-icon-fixed', iconKey);
  }

  function normalizeSettingsSidebar() {
    if (!doc || isStandalonePage()) return;
    var sidebar = doc.querySelector('[data-testid="settings-sidebar"]');
    if (!sidebar || !sidebar.firstElementChild) return;
    var scrollEl = sidebar.firstElementChild;

    // Locate AGENT section list (contains Models / Permissions / Browser)
    var agentAnchor = sidebar.querySelector(
      '[data-testid="settings-nav-item-Browser"], [data-testid="settings-nav-item-Permissions"], [data-testid="settings-nav-item-Models"]'
    );
    var agentList = null;
    if (agentAnchor) {
      var cur = agentAnchor.parentElement;
      while (cur && cur.parentElement && cur.parentElement !== scrollEl) {
        cur = cur.parentElement;
      }
      if (cur && cur.parentElement === scrollEl) {
        agentList = cur;
      }
    }

    // Locate native SYSTEM section list FIRST (e.g. when React renders Environments/Credentials),
    // falling back to our synthetic SYSTEM wrapper only if no native SYSTEM section exists.
    var nativeSystemList = null;
    var headings = scrollEl.querySelectorAll('h2');
    for (var i = 0; i < headings.length; i++) {
      var hWrap = headings[i].parentElement;
      if (hWrap && hWrap.getAttribute('data-agy-system-heading') === '1') continue;
      if (/^system$/i.test((headings[i].textContent || '').trim())) {
        if (hWrap && hWrap.parentElement === scrollEl && hWrap.nextElementSibling) {
          nativeSystemList = hWrap.nextElementSibling;
          break;
        }
      }
    }
    var syntheticSystemHead = scrollEl.querySelector('[data-agy-system-heading="1"]');
    var syntheticSystemList = scrollEl.querySelector('[data-agy-system-section="1"]');
    var systemList = nativeSystemList || syntheticSystemList;

    // 1. Place Catalogue 4th under AGENT (after Browser) with 3x3 9-dot 'apps' icon
    var catBtn = sidebar.querySelector('[data-testid="settings-nav-item-Catalogue"], [data-agy-catalogue-nav] button');
    if (catBtn) {
      var catRow = catBtn.closest('[data-agy-catalogue-nav]') || catBtn.parentElement;
      if (catRow && agentList && catRow !== agentList) {
        if (catRow.parentElement !== agentList || agentList.lastElementChild !== catRow) {
          agentList.appendChild(catRow);
        }
      }
      replaceSettingsNavIcon(catBtn, 'apps');
    }

    // 2. Place Remote under SYSTEM (never under PREFERENCES!) with laptop 'computer' icon
    var remBtn = sidebar.querySelector('[data-testid="settings-nav-item-Remote"], [data-agy-remote-nav] button');
    if (remBtn) {
      var remRow = remBtn.closest('[data-agy-remote-nav]') || remBtn.parentElement;
      if (remRow) {
        if (!systemList && agentList && agentList.parentElement === scrollEl) {
          var sysHead = doc.createElement('div');
          sysHead.className = 'px-4 pt-4 pb-0.5';
          sysHead.setAttribute('data-agy-desktop-native', '1');
          sysHead.setAttribute('data-agy-system-heading', '1');
          var sysH2 = doc.createElement('h2');
          sysH2.className = 'm-0 text-xs font-semibold uppercase tracking-wider text-muted-foreground select-none';
          sysH2.textContent = 'SYSTEM';
          sysHead.appendChild(sysH2);

          systemList = doc.createElement('div');
          systemList.className = 'flex flex-col gap-0.5';
          systemList.setAttribute('data-agy-desktop-native', '1');
          systemList.setAttribute('data-agy-system-section', '1');

          var afterAgent = agentList.nextSibling;
          scrollEl.insertBefore(sysHead, afterAgent);
          scrollEl.insertBefore(systemList, afterAgent);
        }
        if (systemList && remRow.parentElement !== systemList) {
          systemList.appendChild(remRow);
        }
      }
      replaceSettingsNavIcon(remBtn, 'computer');
    }

    // Clean up any duplicate synthetic SYSTEM heading/section once React mounted a native SYSTEM section
    if (nativeSystemList) {
      if (syntheticSystemList && syntheticSystemList !== nativeSystemList) {
        while (syntheticSystemList.firstChild) {
          nativeSystemList.appendChild(syntheticSystemList.firstChild);
        }
        if (syntheticSystemList.parentNode) syntheticSystemList.parentNode.removeChild(syntheticSystemList);
      }
      if (syntheticSystemHead && syntheticSystemHead.parentNode) {
        syntheticSystemHead.parentNode.removeChild(syntheticSystemHead);
      }
    }
  }

  function isSeasonalTouchesEnabled() {
    try {
      var raw = global.localStorage && global.localStorage.getItem('jetski.seasonalTouches.enabled');
      if (raw === 'false') return false;
      if (raw === 'true') return true;
    } catch (_) {}
    return true;
  }

  function setSeasonalTouchesEnabled(enabled) {
    var on = Boolean(enabled);
    try {
      if (global.localStorage) {
        global.localStorage.setItem('jetski.seasonalTouches.enabled', on ? 'true' : 'false');
      }
    } catch (_) {}
    if (doc && doc.body) {
      doc.body.classList.toggle('agy-seasonal-off', !on);
    }
    try {
      var b = bridge();
      if (b && typeof b.desktopSetPref === 'function') {
        b.desktopSetPref(tok(), 'seasonalTouches', on ? 'true' : 'false');
      }
    } catch (_) {}
    // Also sync React's native switch if currently mounted in Settings -> Appearance
    var nativeSwitch = doc && doc.querySelector('#appearance-seasonal-touches [role="switch"], [data-testid="seasonal-touches-setting-row"] [role="switch"]');
    if (nativeSwitch) {
      var isChecked = nativeSwitch.getAttribute('aria-checked') === 'true' || nativeSwitch.getAttribute('data-checked') !== null;
      if (isChecked !== on) {
        try { nativeSwitch.click(); } catch (_) {}
      }
    }
  }

  function syncSeasonalTouchesUi() {
    if (!doc || !doc.body || isStandalonePage()) return;

    // Tag negative-top snowdrift canvases above the composer so CSS toggle hides/shows cleanly
    var canvases = doc.querySelectorAll('canvas[style*="top: -"]');
    for (var i = 0; i < canvases.length; i++) {
      var cv = canvases[i];
      if (!cv || isInsideChatStream(cv)) continue;
      if (cv.getAttribute('data-agy-seasonal-canvas') !== '1') {
        cv.setAttribute('data-agy-seasonal-canvas', '1');
      }
    }

    // Mirror native React switch state when present in Settings -> Appearance
    var nativeRow = doc.querySelector('#appearance-seasonal-touches, [data-testid="seasonal-touches-setting-row"]');
    if (nativeRow) {
      var sw = nativeRow.querySelector('[role="switch"], input[type="checkbox"]');
      if (sw) {
        var checked = sw.tagName === 'INPUT'
          ? Boolean(sw.checked)
          : (sw.getAttribute('aria-checked') === 'true' || sw.hasAttribute('data-checked'));
        doc.body.classList.toggle('agy-seasonal-off', !checked);
        if (sw.getAttribute('data-agy-seasonal-wired') !== '1') {
          sw.setAttribute('data-agy-seasonal-wired', '1');
          sw.addEventListener('click', function () {
            global.setTimeout(function () {
              var nextOn = sw.tagName === 'INPUT'
                ? Boolean(sw.checked)
                : (sw.getAttribute('aria-checked') === 'true' || sw.hasAttribute('data-checked'));
              doc.body.classList.toggle('agy-seasonal-off', !nextOn);
              try {
                if (global.localStorage) {
                  global.localStorage.setItem('jetski.seasonalTouches.enabled', nextOn ? 'true' : 'false');
                }
              } catch (_) {}
            }, 30);
          });
        }
      }
      // Remove any fallback row if React rendered the native one
      var fallback = doc.getElementById('agy-desktop-seasonal-row');
      if (fallback && fallback.parentNode) fallback.parentNode.removeChild(fallback);
      return;
    }

    // Apply stored preference on body
    doc.body.classList.toggle('agy-seasonal-off', !isSeasonalTouchesEnabled());

    // Fallback toggle in Settings -> Appearance if React hid native row
    var scroller = doc.querySelector('[data-testid="settings-main-scroller"]');
    if (!scroller || doc.getElementById('agy-desktop-seasonal-row')) return;
    var themeAnchor = scroller.querySelector('#theme-light-preset, #appearance-theme, [data-testid="appearance-theme-row"]');
    if (!themeAnchor) {
      var h1 = scroller.querySelector('h1');
      if (!h1 || !/^appearance$/i.test((h1.textContent || '').trim())) return;
    }
    var card = scroller.querySelector('.agy-card, .bg-card');
    if (!card) return;
    var row = doc.createElement('div');
    row.id = 'agy-desktop-seasonal-row';
    row.setAttribute('data-agy-desktop-native', '1');
    row.setAttribute('data-testid', 'desktop-seasonal-touches-row');
    row.style.cssText = 'display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 16px;border-top:1px solid var(--border,rgba(128,128,128,0.14));';

    var info = doc.createElement('div');
    var lbl = doc.createElement('div');
    lbl.style.cssText = 'font-size:14.5px;font-weight:500;';
    lbl.textContent = 'Seasonal touches';
    var desc = doc.createElement('div');
    desc.style.cssText = 'font-size:13px;color:var(--muted-foreground,#706E6C);margin-top:2px;';
    desc.textContent = 'Show subtle seasonal frost and snow accents around the chat composer.';
    info.appendChild(lbl);
    info.appendChild(desc);

    var onNow = isSeasonalTouchesEnabled();
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-rh-switch';
    btn.style.cssText = 'border:none;background:transparent;padding:0;';
    btn.setAttribute('role', 'switch');
    btn.setAttribute('aria-checked', onNow ? 'true' : 'false');
    btn.setAttribute('aria-label', 'Seasonal touches');
    var track = doc.createElement('span');
    track.className = 'agy-rh-switch-track' + (onNow ? ' on' : '');
    var knob = doc.createElement('span');
    knob.className = 'agy-rh-switch-knob';
    track.appendChild(knob);
    btn.appendChild(track);
    btn.addEventListener('click', function () {
      var next = !isSeasonalTouchesEnabled();
      setSeasonalTouchesEnabled(next);
      btn.setAttribute('aria-checked', next ? 'true' : 'false');
      track.classList.toggle('on', next);
    });

    row.appendChild(info);
    row.appendChild(btn);
    card.appendChild(row);
  }

  function decorateTooltipsAndShortcutHints() {
    if (!doc || isStandalonePage()) return;
    var tipMap = [
      ['[data-testid="app-icon-new-conversation-button"]', 'New Conversation (Ctrl+N)'],
      ['[data-testid="sidebar-toggle"]', 'Toggle Sidebar (Ctrl+B)'],
      ['[data-testid="sidebar-search-button"]', 'Quick Search (Ctrl+K)'],
      ['[data-testid="settings-button"]', 'Settings (Ctrl+,)'],
      ['[data-testid="toggle-aux-sidebar"]', 'Toggle Right Panel (Ctrl+\\)']
    ];
    for (var i = 0; i < tipMap.length; i++) {
      var el = doc.querySelector(tipMap[i][0]);
      if (el && !el.getAttribute('title')) {
        el.setAttribute('title', tipMap[i][1]);
      }
    }

    // Subtle shortcut badge on New Conversation & Settings sidebar buttons
    var navNew = doc.querySelector('[data-testid="sidebar-navigation-items"] > button:first-child, [data-testid="sidebar-navigation-items"] > a:first-child');
    if (navNew && !navNew.querySelector('.agy-kbd-hint')) {
      var k1 = doc.createElement('span');
      k1.className = 'agy-kbd-hint';
      k1.textContent = 'Ctrl+N';
      navNew.appendChild(k1);
    }
    var setBtn = doc.querySelector('[data-testid="settings-button"]');
    if (setBtn && !setBtn.querySelector('.agy-kbd-hint')) {
      var k2 = doc.createElement('span');
      k2.className = 'agy-kbd-hint';
      k2.textContent = 'Ctrl+,';
      setBtn.appendChild(k2);
    }
  }

  function enhanceDarkModePluginIcons() {
    if (!doc || !rootEl || !rootEl.classList.contains('dark')) return;
    // Target circular icon avatars in Plugins / Marketplace views (never chat messages)
    var imgs = doc.querySelectorAll('img[src*="plugin"], img[src*="marketplace"], img[src*="firebase"], img[src*="google"], img[alt*="Firebase"], img[alt*="Google"]');
    for (var i = 0; i < imgs.length; i++) {
      var img = imgs[i];
      if (!img || isInsideChatStream(img)) continue;
      var wrap = img.parentElement;
      if (wrap && wrap.getAttribute('data-agy-plugin-icon-fix') !== '1') {
        var r = wrap.getBoundingClientRect ? wrap.getBoundingClientRect() : null;
        if (r && r.width >= 20 && r.width <= 72 && r.height >= 20 && r.height <= 72) {
          wrap.setAttribute('data-agy-plugin-icon-fix', '1');
        }
      }
    }
  }

  // --------------------------------------------------------------------------
  // 8. Resizable Left Sidebar & Right Panel Persistence
  // --------------------------------------------------------------------------
  function clampInt(val, min, max, fallback) {
    var n = parseInt(val, 10);
    if (isNaN(n) || n <= 0) return fallback;
    return Math.max(min, Math.min(max, n));
  }

  function persistPanelWidth(key, width) {
    try {
      var b = bridge();
      if (b && typeof b.desktopSetPref === 'function') {
        b.desktopSetPref(tok(), key, String(width));
      }
    } catch (_) {}
  }

  function attachPanelResizers() {
    if (!doc || isStandalonePage() || isLanMobileTouch) return;

    // 1. If upstream sidebar-sash exists, add double-click reset + persist on pointerup
    var upSash = doc.querySelector('[data-testid="sidebar-sash"]');
    if (upSash && upSash.getAttribute('data-agy-sash-wired') !== '1') {
      upSash.setAttribute('data-agy-sash-wired', '1');
      upSash.title = 'Drag to resize sidebar (double-click to reset)';
      upSash.addEventListener('pointerup', function () {
        var sb = doc.querySelector('[data-testid="conversation-list-sidebar"]');
        if (sb) {
          var w = clampInt(Math.round(sb.getBoundingClientRect().width), 180, 480, 260);
          persistPanelWidth('sidebarWidth', w);
        }
      });
    }

    // 2. Fallback interactive left sidebar sash if upstream did not render one
    var sidebar = doc.querySelector('[data-testid="conversation-list-sidebar"]');
    if (sidebar && !upSash) {
      var host = sidebar.parentElement || sidebar;
      if (host && !host.querySelector('#agy-desktop-left-sash')) {
        if (global.getComputedStyle && global.getComputedStyle(host).position === 'static') {
          host.style.position = 'relative';
        }
        var initW = clampInt(global.__AG_INITIAL_SIDEBAR_WIDTH__, 180, 480, 260);
        if (initW !== 260) {
          host.style.width = initW + 'px';
          host.style.minWidth = initW + 'px';
          host.style.flexBasis = initW + 'px';
        }
        var sash = doc.createElement('div');
        sash.id = 'agy-desktop-left-sash';
        sash.className = 'agy-desktop-sash agy-desktop-sash-left';
        sash.setAttribute('data-testid', 'desktop-sidebar-sash');
        sash.title = 'Drag to resize sidebar (double-click to reset)';
        sash.addEventListener('dblclick', function (ev) {
          ev.preventDefault();
          host.style.width = '260px';
          host.style.minWidth = '260px';
          host.style.flexBasis = '260px';
          persistPanelWidth('sidebarWidth', 260);
        });
        sash.addEventListener('mousedown', function (ev) {
          if (ev.button !== 0) return;
          ev.preventDefault();
          sash.classList.add('dragging');
          var startX = ev.clientX;
          var startW = host.getBoundingClientRect().width || 260;
          function onMove(mv) {
            var nextW = clampInt(Math.round(startW + (mv.clientX - startX)), 180, 480, 260);
            host.style.width = nextW + 'px';
            host.style.minWidth = nextW + 'px';
            host.style.flexBasis = nextW + 'px';
          }
          function onUp() {
            sash.classList.remove('dragging');
            global.removeEventListener('mousemove', onMove);
            global.removeEventListener('mouseup', onUp);
            var finalW = clampInt(Math.round(host.getBoundingClientRect().width), 180, 480, 260);
            persistPanelWidth('sidebarWidth', finalW);
          }
          global.addEventListener('mousemove', onMove);
          global.addEventListener('mouseup', onUp);
        });
        host.appendChild(sash);
      }
    }

    // 3. Right aux panel resize handle when right panel is open
    var rightPane = doc.querySelector('[data-side-panel-focus-scope="true"]');
    if (rightPane && !rightPane.querySelector('#agy-desktop-right-sash')) {
      if (global.getComputedStyle && global.getComputedStyle(rightPane).position === 'static') {
        rightPane.style.position = 'relative';
      }
      var rsash = doc.createElement('div');
      rsash.id = 'agy-desktop-right-sash';
      rsash.className = 'agy-desktop-sash agy-desktop-sash-right';
      rsash.setAttribute('data-testid', 'desktop-right-panel-sash');
      rsash.title = 'Drag to resize right panel (double-click to reset)';
      rsash.addEventListener('dblclick', function (ev) {
        ev.preventDefault();
        rightPane.style.width = '380px';
        rightPane.style.minWidth = '380px';
        persistPanelWidth('rightPanelWidth', 380);
      });
      rsash.addEventListener('mousedown', function (ev) {
        if (ev.button !== 0) return;
        ev.preventDefault();
        rsash.classList.add('dragging');
        var startX = ev.clientX;
        var startW = rightPane.getBoundingClientRect().width || 380;
        function onMove(mv) {
          var nextW = clampInt(Math.round(startW - (mv.clientX - startX)), 260, 720, 380);
          rightPane.style.width = nextW + 'px';
          rightPane.style.minWidth = nextW + 'px';
        }
        function onUp() {
          rsash.classList.remove('dragging');
          global.removeEventListener('mousemove', onMove);
          global.removeEventListener('mouseup', onUp);
          var finalW = clampInt(Math.round(rightPane.getBoundingClientRect().width), 260, 720, 380);
          persistPanelWidth('rightPanelWidth', finalW);
        }
        global.addEventListener('mousemove', onMove);
        global.addEventListener('mouseup', onUp);
      });
      rightPane.appendChild(rsash);
    }
  }

  // Strip redundant native browser title="..." tooltips inside the AI Model Picker
  // and all its flyout submenus (Orchestrator, effort, Usage) so Chromium never pops up
  // sharp black-bordered OS tooltips over the menu (Item #1 #123).
  function stripModelPickerNativeTitles() {
    if (!doc || isStandalonePage()) return 0;
    var roots = doc.querySelectorAll(
      '[data-testid="model-selector-panel"], ' +
      '.agy-overlay:has([data-testid="orchestrator-picker-row"]), ' +
      '.agy-overlay:has([data-testid="orchestrator-picker-effort"]), ' +
      '.agy-overlay:has([data-testid="model-quota-panel"]), ' +
      '[role="menu"]:has([data-testid="orchestrator-picker-row"]), ' +
      '[role="menu"]:has([data-testid="orchestrator-picker-effort"])'
    );
    var stripped = 0;
    for (var i = 0; i < roots.length; i++) {
      var r = roots[i];
      if (!r) continue;
      if (r.hasAttribute && r.hasAttribute('title')) {
        r.setAttribute('data-agy-orig-title', r.getAttribute('title') || '');
        r.removeAttribute('title');
        stripped++;
      }
      if (typeof r.querySelectorAll === 'function') {
        var titled = r.querySelectorAll('[title]');
        for (var j = 0; j < titled.length; j++) {
          var el = titled[j];
          if (!el || !el.hasAttribute || !el.hasAttribute('title')) continue;
          el.setAttribute('data-agy-orig-title', el.getAttribute('title') || '');
          el.removeAttribute('title');
          stripped++;
        }
      }
    }
    return stripped;
  }

  // Track already-observed flyout positioners / quota panels to re-clamp on the exact frame
  // Floating UI finishes computing coordinates OR async quota buckets change height (#138).
  var flyoutClampRaf = 0;
  function scheduleFlyoutClamp() {
    if (flyoutClampRaf) return;
    if (typeof global.requestAnimationFrame === 'function') {
      flyoutClampRaf = global.requestAnimationFrame(function () {
        flyoutClampRaf = 0;
        try { clampModelFlyoutsIntoViewport(); } catch (_) {}
      });
    } else {
      try { clampModelFlyoutsIntoViewport(); } catch (_) {}
    }
  }

  function findOverlayForNode(node) {
    if (!node) return null;
    var ov = (typeof node.closest === 'function' && (
      node.closest('.agy-overlay') ||
      node.closest('[data-popover-popup]') ||
      node.closest('[role="menu"]')
    )) || node.parentElement;
    return (ov && typeof ov.getBoundingClientRect === 'function') ? ov : null;
  }

  function attachFlyoutObservers(overlay, contentEl) {
    if (!overlay) return;
    var posEl = overlay.parentElement;
    if (posEl && typeof global.MutationObserver === 'function' && posEl.getAttribute && posEl.getAttribute('data-agy-pos-obs') !== '1') {
      posEl.setAttribute('data-agy-pos-obs', '1');
      try {
        var posObs = new global.MutationObserver(function () {
          scheduleFlyoutClamp();
        });
        posObs.observe(posEl, { attributes: true, attributeFilter: ['style', 'data-side', 'data-starting-style'] });
      } catch (_) {}
    }
    if (contentEl && typeof global.ResizeObserver === 'function' && contentEl.getAttribute && contentEl.getAttribute('data-agy-ro-obs') !== '1') {
      contentEl.setAttribute('data-agy-ro-obs', '1');
      try {
        var ro = new global.ResizeObserver(function () {
          scheduleFlyoutClamp();
        });
        ro.observe(contentEl);
      } catch (_) {}
    }
  }

  function clearOverlayClamp(overlay) {
    if (!overlay || !overlay.style) return;
    if (overlay.getAttribute && (overlay.getAttribute('data-agy-clamp-x') || overlay.getAttribute('data-agy-clamp-y'))) {
      overlay.style.removeProperty('translate');
      overlay.removeAttribute('data-agy-clamp-x');
      overlay.removeAttribute('data-agy-clamp-y');
    }
    if (overlay.getAttribute && overlay.getAttribute('data-agy-clamp-mw') === '1') {
      overlay.style.removeProperty('max-width');
      overlay.style.removeProperty('min-width');
      overlay.removeAttribute('data-agy-clamp-mw');
    }
  }

  // Place a LEAF flyout (Usage card, Effort submenu, or Orchestrator submenu with no open child)
  // cleanly beside its anchor card (0px overlap, 8px gap, right-preferred / left-fallback)
  // AND strictly inside the viewport safe area (top >= 42px titlebar, bottom <= vh - 36px statusbar).
  function positionLeafFlyout(overlay, anchorRect, triggerRect, vw, vh, safeTop, safeLeft, safeRight, safeBottom) {
    if (!overlay || typeof overlay.getBoundingClientRect !== 'function') return false;
    var r = overlay.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;

    var prevX = Number((overlay.getAttribute && overlay.getAttribute('data-agy-clamp-x')) || 0);
    var prevY = Number((overlay.getAttribute && overlay.getAttribute('data-agy-clamp-y')) || 0);
    if (!isFinite(prevX)) prevX = 0;
    if (!isFinite(prevY)) prevY = 0;

    var natLeft = r.left - prevX;
    var natRight = r.right - prevX;
    var natTop = r.top - prevY;
    var w = r.width;
    var h = r.height;
    var effW = w;

    var targetLeft = natLeft;
    var targetTop = natTop;
    var gap = 8;

    if (anchorRect && anchorRect.width > 0 && anchorRect.height > 0) {
      var overlapsX = (natLeft < anchorRect.right + 4) && (natRight > anchorRect.left - 4);
      var outOfViewX = (natLeft < safeLeft) || (natRight > safeRight);
      var rightX = anchorRect.right + gap;
      var leftX = anchorRect.left - gap - w;
      var rightFits = (rightX + w <= safeRight);
      var leftFits = (leftX >= safeLeft);

      if (overlapsX || outOfViewX) {
        if (rightFits) {
          if (overlay.getAttribute && overlay.getAttribute('data-agy-clamp-mw') === '1') {
            overlay.style.removeProperty('max-width');
            overlay.style.removeProperty('min-width');
            overlay.removeAttribute('data-agy-clamp-mw');
          }
          targetLeft = rightX;
        } else if (leftFits) {
          if (overlay.getAttribute && overlay.getAttribute('data-agy-clamp-mw') === '1') {
            overlay.style.removeProperty('max-width');
            overlay.style.removeProperty('min-width');
            overlay.removeAttribute('data-agy-clamp-mw');
          }
          targetLeft = leftX;
        } else {
          var spaceRight = Math.max(0, safeRight - (anchorRect.right + gap));
          var spaceLeft = Math.max(0, (anchorRect.left - gap) - safeLeft);
          var bestSpace = Math.floor(Math.max(spaceRight, spaceLeft));
          if (bestSpace >= 220) {
            overlay.style.setProperty('max-width', bestSpace + 'px', 'important');
            overlay.style.setProperty('min-width', '0px', 'important');
            overlay.setAttribute('data-agy-clamp-mw', '1');
            effW = Math.min(w, bestSpace);
            targetLeft = spaceRight >= spaceLeft ? (anchorRect.right + gap) : (anchorRect.left - gap - effW);
          } else {
            targetLeft = Math.min(Math.max(natLeft, safeLeft), Math.max(safeLeft, safeRight - effW));
          }
        }
      } else if (overlay.getAttribute && overlay.getAttribute('data-agy-clamp-mw') === '1') {
        overlay.style.removeProperty('max-width');
        overlay.style.removeProperty('min-width');
        overlay.removeAttribute('data-agy-clamp-mw');
      }

      // If Floating UI had flipped the submenu onto the anchor (e.g. side="top" covering
      // the Model Picker), re-anchor vertically near its trigger row (bottom-aligned with
      // the Model Picker when near the bottom, like View Usage).
      if (overlapsX) {
        if (triggerRect && triggerRect.height > 0) {
          var alignedTop = triggerRect.top - 4;
          if (alignedTop + h > safeBottom) {
            alignedTop = Math.min(anchorRect.bottom, safeBottom) - h;
          }
          targetTop = alignedTop;
        } else {
          targetTop = Math.min(anchorRect.bottom, safeBottom) - h;
        }
      }
    }

    // Final 4-edge viewport containment guarantee
    if (targetTop + h > safeBottom) {
      targetTop = safeBottom - h;
    }
    if (targetTop < safeTop) {
      targetTop = safeTop;
    }
    if (targetLeft + effW > safeRight) {
      targetLeft = safeRight - effW;
    }
    if (targetLeft < safeLeft) {
      targetLeft = safeLeft;
    }

    var rx = Math.round(targetLeft - natLeft);
    var ry = Math.round(targetTop - natTop);
    if (rx !== 0 || ry !== 0) {
      overlay.style.setProperty('translate', rx + 'px ' + ry + 'px', 'important');
      overlay.setAttribute('data-agy-clamp-x', String(rx));
      overlay.setAttribute('data-agy-clamp-y', String(ry));
      return true;
    }
    if (prevX !== 0 || prevY !== 0) {
      overlay.style.removeProperty('translate');
      overlay.removeAttribute('data-agy-clamp-x');
      overlay.removeAttribute('data-agy-clamp-y');
    }
    return false;
  }

  // Clamp LEAF Model Picker flyout submenus (View Usage, Orchestrator, Effort) cleanly
  // BESIDE their parent menu with 0px overlap and 0px clipping on all 4 viewport edges.
  // CRITICAL (#138): NEVER apply CSS translate/transform to the parent Model Picker
  // .agy-overlay ([data-testid="model-selector-panel"])! Because Base UI renders nested
  // submenus inline with position:fixed inside [data-testid="model-selector-panel"],
  // applying translate on the parent .agy-overlay turns it into a fixed containing block
  // that traps and clips View Usage inside the 296px Model Picker in Active Conversations!
  function clampModelFlyoutsIntoViewport() {
    if (!doc || isStandalonePage() || isLanMobileTouch) return 0;
    var vw = global.innerWidth || (rootEl && rootEl.clientWidth) || 0;
    var vh = global.innerHeight || (rootEl && rootEl.clientHeight) || 0;
    if (vw <= 0 || vh <= 0) return 0;

    var safeTop = isNativeTitlebar() ? 12 : 42; // clear 38px integrated titlebar
    var safeLeft = 10;
    var safeRight = vw - 10;
    var safeBottom = Math.max(120, vh - 36); // 24px status bar + 12px breathing room
    var clampedCount = 0;

    var mainPanel = doc.querySelector('[data-testid="model-selector-panel"]');
    var mainOverlay = findOverlayForNode(mainPanel);
    if (mainOverlay) {
      // Explicitly guarantee the parent Model Picker overlay NEVER carries a translate trap
      clearOverlayClamp(mainOverlay);
    }
    var mainRect = mainOverlay ? mainOverlay.getBoundingClientRect() : (mainPanel && typeof mainPanel.getBoundingClientRect === 'function' ? mainPanel.getBoundingClientRect() : null);

    // 1. View Usage flyout ([data-testid="model-quota-panel"]) — pure leaf popup
    var quotaPanel = doc.querySelector('[data-testid="model-quota-panel"]');
    if (quotaPanel) {
      var quotaOverlay = findOverlayForNode(quotaPanel);
      if (quotaOverlay && quotaOverlay !== mainOverlay) {
        attachFlyoutObservers(quotaOverlay, quotaPanel);
        var usageTrigger = doc.querySelector('[data-testid="model-selector-view-usage"]');
        var usageTriggerRect = (usageTrigger && typeof usageTrigger.getBoundingClientRect === 'function') ? usageTrigger.getBoundingClientRect() : null;
        if (positionLeafFlyout(quotaOverlay, mainRect, usageTriggerRect, vw, vh, safeTop, safeLeft, safeRight, safeBottom)) {
          clampedCount++;
        }
      }
    }

    // 2. Orchestrator submenu ([data-testid="orchestrator-picker-row"]) & nested Effort submenu
    var orchRow = doc.querySelector('[data-testid="orchestrator-picker-row"]');
    var orchOverlay = findOverlayForNode(orchRow);
    var effortItem = doc.querySelector('[data-testid="orchestrator-picker-effort"]');
    var effortOverlay = findOverlayForNode(effortItem);

    if (orchOverlay && orchOverlay !== mainOverlay) {
      attachFlyoutObservers(orchOverlay, orchOverlay);
      // Only shift Orchestrator when no child Effort submenu is nested inside it;
      // if an Effort submenu is open inside Orchestrator, keep Orchestrator free of translate
      // so Effort's position:fixed is never trapped inside Orchestrator!
      var effortNestedInsideOrch = !!(effortOverlay && effortOverlay !== orchOverlay && typeof orchOverlay.contains === 'function' && orchOverlay.contains(effortOverlay));
      if (effortNestedInsideOrch) {
        clearOverlayClamp(orchOverlay);
      } else {
        var orchTrigger = doc.querySelector('[data-testid="model-selector-orchestrator"]');
        var orchTriggerRect = (orchTrigger && typeof orchTrigger.getBoundingClientRect === 'function') ? orchTrigger.getBoundingClientRect() : null;
        if (positionLeafFlyout(orchOverlay, mainRect, orchTriggerRect, vw, vh, safeTop, safeLeft, safeRight, safeBottom)) {
          clampedCount++;
        }
      }
    }

    // 3. Effort submenu ([data-testid="orchestrator-picker-effort"]) — pure leaf popup
    if (effortOverlay && effortOverlay !== mainOverlay && effortOverlay !== orchOverlay) {
      attachFlyoutObservers(effortOverlay, effortOverlay);
      var effortAnchorRect = (orchOverlay && typeof orchOverlay.getBoundingClientRect === 'function') ? orchOverlay.getBoundingClientRect() : mainRect;
      if (positionLeafFlyout(effortOverlay, effortAnchorRect, null, vw, vh, safeTop, safeLeft, safeRight, safeBottom)) {
        clampedCount++;
      }
    }

    return clampedCount;
  }

  // Backwards-compatible alias for clampModelFlyoutsIntoViewport
  function clampUsageFlyoutIntoViewport() {
    return clampModelFlyoutsIntoViewport();
  }

  function toggleClassIfChanged(el, cls, on) {
    if (!el || !el.classList) return;
    if (on) {
      if (!el.classList.contains(cls)) el.classList.add(cls);
    } else if (el.classList.contains(cls)) {
      el.classList.remove(cls);
    }
  }

  // Stamp semantic parent marker classes so desktop-ergonomics.css requires zero :has() selectors.
  function syncDesktopParentMarkers() {
    if (!doc || !doc.body) return;

    toggleClassIfChanged(doc.body, 'agy-has-maximize-pane', Boolean(doc.querySelector('[data-testid="toggle-maximize-pane"]')));

    var rightClusters = doc.querySelectorAll('div.absolute.right-0');
    for (var rc = 0; rc < rightClusters.length; rc++) {
      toggleClassIfChanged(rightClusters[rc], 'agy-has-aux-sidebar', Boolean(rightClusters[rc].querySelector('[data-testid="toggle-aux-sidebar"]')));
    }

    var splitRoots = doc.querySelectorAll('.settings-modal-container [data-split-root="true"]');
    for (var sr = 0; sr < splitRoots.length; sr++) {
      var first = splitRoots[sr].firstElementChild;
      var last = splitRoots[sr].lastElementChild;
      if (first) toggleClassIfChanged(first, 'agy-has-settings-sidebar', Boolean(first.querySelector('[data-testid="settings-sidebar"]')));
      if (last) toggleClassIfChanged(last, 'agy-has-settings-scroller', Boolean(last.querySelector('[data-testid="settings-main-scroller"]')));
    }

    var sidebars = doc.querySelectorAll('[data-testid="settings-sidebar"] > div');
    for (var sb = 0; sb < sidebars.length; sb++) {
      toggleClassIfChanged(sidebars[sb], 'agy-has-account-nav', Boolean(sidebars[sb].querySelector('[data-testid="settings-nav-item-Account"]')));
    }

    var overlays = doc.querySelectorAll('.agy-overlay, [role="menu"]');
    for (var ov = 0; ov < overlays.length; ov++) {
      var el = overlays[ov];
      toggleClassIfChanged(el, 'agy-has-model-selector', Boolean(el.querySelector('[data-testid="model-selector-panel"]')));
      toggleClassIfChanged(el, 'agy-has-orch-row', Boolean(el.querySelector('[data-testid="orchestrator-picker-row"]')));
      toggleClassIfChanged(el, 'agy-has-orch-effort', Boolean(el.querySelector('[data-testid="orchestrator-picker-effort"]')));
      toggleClassIfChanged(el, 'agy-has-effort-option', Boolean(el.querySelector('[data-testid="model-selector-effort-option"]')));
      toggleClassIfChanged(el, 'agy-has-menuitemradio', Boolean(el.querySelector('[role="menuitemradio"]')));
      toggleClassIfChanged(el, 'agy-has-quota-panel', Boolean(el.querySelector('[data-testid="model-quota-panel"]')));
    }

    var hapticsContainers = doc.querySelectorAll('div.space-y-2, section');
    for (var hc = 0; hc < hapticsContainers.length; hc++) {
      var hEl = hapticsContainers[hc];
      if (hEl.tagName === 'SECTION') {
        toggleClassIfChanged(hEl, 'agy-has-haptics-row', Boolean(hEl.querySelector('#agy-touch-vibration-row')));
      } else {
        toggleClassIfChanged(hEl, 'agy-has-haptics-row', Boolean(hEl.querySelector('#agy-touch-vibration-row, #touch-haptics, [data-agy-haptics-setting="1"]')));
      }
    }

    var fastPicks = doc.querySelectorAll('[data-testid="fast-pick-viewport"]');
    for (var fp = 0; fp < fastPicks.length; fp++) {
      toggleClassIfChanged(fastPicks[fp], 'agy-has-fastpick', Boolean(fastPicks[fp].querySelector('[data-testid="fastpick"]')));
    }
  }

  var polishTimer = 0;
  function runDesktopDomPolish() {
    if (!doc || !doc.body) return;
    if (isLanMobileTouch) {
      var aiModalMobile = doc.querySelector('.agy-ai-modal');
      if (aiModalMobile) {
        scrubLocalAiModal(aiModalMobile);
        enhanceLocalAiModal(aiModalMobile);
      }
      return;
    }
    syncDesktopParentMarkers();
    mountWindowControls();
    wireAppMenuTriggers();
    if (!isStandalonePage()) {
      mountStatusBar();
      enforceTopbarClearance();
      stripModelPickerNativeTitles();
      clampModelFlyoutsIntoViewport();
      polishFastPickModal();
      normalizeSettingsSidebar();
      syncSeasonalTouchesUi();
      decorateTooltipsAndShortcutHints();
      attachPanelResizers();
      enhanceDarkModePluginIcons();
      updateStatusBarModel(false);
    }

    // Desktop modal close buttons, native desktop enhancements & scoped Android scrubbing
    var aiModal = doc.querySelector('.agy-ai-modal');
    if (aiModal) {
      ensureModalCloseButton(aiModal, doc.querySelector('.agy-ai-backdrop'));
      scrubLocalAiModal(aiModal);
      enhanceLocalAiModal(aiModal);
    }
    var pickerBackdrop = doc.querySelector('.agy-picker-backdrop');
    if (pickerBackdrop) {
      var pickerSheet = pickerBackdrop.querySelector('.agy-picker-sheet');
      if (pickerSheet) ensureModalCloseButton(pickerSheet, pickerBackdrop);
    }
    var remoteModal = doc.querySelector('.agy-remote-modal, .agy-remote-embedded');
    if (remoteModal) {
      if (remoteModal.classList.contains('agy-remote-modal')) {
        ensureModalCloseButton(remoteModal, doc.querySelector('.agy-remote-backdrop'));
      }
      scrubRemoteModal(remoteModal);
      mountRemoteHostPanel(remoteModal);
    }
    var catModal = doc.querySelector('.agy-cat-modal');
    if (catModal) {
      ensureModalCloseButton(catModal, doc.querySelector('.agy-cat-backdrop'));
      scrubTextNodes(catModal, GENERAL_UI_REPLACEMENTS, null);
    }
    var gaBackdrop = doc.querySelector('.agy-ga-backdrop') || doc.getElementById('agy-google-accounts-modal');
    if (gaBackdrop) {
      var gaModal = gaBackdrop.querySelector('.agy-ga-modal') || gaBackdrop;
      ensureModalCloseButton(gaModal, gaBackdrop);
      scrubTextNodes(gaModal, GENERAL_UI_REPLACEMENTS, null);
    }
    var remoteOverlay = doc.getElementById('agy-remote-status-overlay');
    if (remoteOverlay) {
      scrubTextNodes(remoteOverlay, REMOTE_REPLACEMENTS, null);
    }

    // Inline Settings cards & Settings main scroller
    var settingsScroller = doc.querySelector('[data-testid="settings-main-scroller"]');
    if (settingsScroller) {
      var remoteCard = settingsScroller.querySelector('[data-agy-remote-card]');
      if (remoteCard) scrubTextNodes(remoteCard, REMOTE_REPLACEMENTS, null);
      scrubTextNodes(settingsScroller, GENERAL_UI_REPLACEMENTS, null);
    }
  }

  function scheduleDesktopDomPolish() {
    if (polishTimer) return;
    polishTimer = global.setTimeout(function () {
      polishTimer = 0;
      try { runDesktopDomPolish(); } catch (_) {}
    }, 80);
  }

  function initDesktopDom() {
    disableMobileTerminalToolbar();
    clearKeyboardState();
    bindTitlebarDrag();
    bindDesktopKeyboardHandlers();
    runDesktopDomPolish();

    if (doc && doc.body && typeof global.MutationObserver === 'function') {
      try {
        var domObs = new global.MutationObserver(function (mutations) {
          var sawFlyoutChange = false;
          var sawUiChange = false;
          for (var i = 0; i < mutations.length; i++) {
            var target = mutations[i].target;
            if (target && isInsideChatStream(target)) continue;
            sawUiChange = true;
            if (doc.querySelector('[data-testid="model-quota-panel"], [data-testid="orchestrator-picker-row"], [data-testid="orchestrator-picker-effort"], [data-testid="model-selector-panel"]')) {
              sawFlyoutChange = true;
            }
            break;
          }
          if (sawFlyoutChange) {
            try { syncDesktopParentMarkers(); } catch (_) {}
            try { stripModelPickerNativeTitles(); } catch (_) {}
            if (typeof global.requestAnimationFrame === 'function') {
              global.requestAnimationFrame(function () {
                try {
                  syncDesktopParentMarkers();
                  stripModelPickerNativeTitles();
                  clampModelFlyoutsIntoViewport();
                } catch (_) {}
                global.requestAnimationFrame(function () {
                  try {
                    syncDesktopParentMarkers();
                    clampModelFlyoutsIntoViewport();
                  } catch (_) {}
                });
              });
            } else {
              try { clampModelFlyoutsIntoViewport(); } catch (_) {}
            }
          }
          if (sawUiChange) {
            try { syncDesktopParentMarkers(); } catch (_) {}
            if (doc.querySelector('[data-side-panel-strip]')) {
              scheduleTopbarClearance();
            }
            scheduleDesktopDomPolish();
          }
        });
        domObs.observe(doc.body, { childList: true, subtree: true });
      } catch (_) {}
    }
  }

  // Paragrav in-app floating Agent Finished toast stack (#139).
  // Renders cleanly in the bottom-right corner above the 24px status bar whenever
  // an agent notification fires (in addition to the native Windows 11 OS toast).
  var agentToastSeq = 0;
  function ensureAgentToastStack() {
    if (!doc || !doc.body) return null;
    var stack = doc.getElementById('agy-agent-toast-stack');
    if (stack) return stack;
    stack = doc.createElement('div');
    stack.id = 'agy-agent-toast-stack';
    stack.setAttribute('role', 'status');
    stack.setAttribute('aria-live', 'polite');
    doc.body.appendChild(stack);
    return stack;
  }

  function showAgentNotificationToast(detail) {
    if (!doc || !doc.body || !detail) return null;
    var title = typeof detail.title === 'string' && detail.title.trim() ? detail.title.trim() : 'Paragrav';
    var body = typeof detail.body === 'string' && detail.body.trim() ? detail.body.trim() : 'Agent finished';
    var tag = typeof detail.tag === 'string' && detail.tag.trim() ? detail.tag.trim() : ('agy-toast-' + (++agentToastSeq));
    var cascadeId = typeof detail.cascadeId === 'string' ? detail.cascadeId.trim() : '';

    var stack = ensureAgentToastStack();
    if (!stack) return null;

    // Deduplicate identical tag in place
    var existing = stack.querySelector ? stack.querySelector('[data-agy-toast-tag="' + tag.replace(/"/g, '\\"') + '"]') : null;
    if (existing && existing.parentNode) {
      try { existing.parentNode.removeChild(existing); } catch (_) {}
    }

    // Keep at most 3 stacked toasts
    while (stack.children && stack.children.length >= 3) {
      try { stack.removeChild(stack.children[0]); } catch (_) { break; }
    }

    var card = doc.createElement('div');
    card.className = 'agy-agent-toast';
    card.setAttribute('data-testid', 'agy-agent-notification-toast');
    card.setAttribute('data-agy-toast-tag', tag);

    var iconWrap = doc.createElement('div');
    iconWrap.className = 'agy-agent-toast-icon';
    iconWrap.setAttribute('aria-hidden', 'true');
    iconWrap.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><polyline points="20 6 9 17 4 12"></polyline></svg>';

    var textWrap = doc.createElement('div');
    textWrap.className = 'agy-agent-toast-body';
    var titleEl = doc.createElement('div');
    titleEl.className = 'agy-agent-toast-title';
    titleEl.textContent = title;
    var msgEl = doc.createElement('div');
    msgEl.className = 'agy-agent-toast-msg';
    msgEl.textContent = body;
    textWrap.appendChild(titleEl);
    textWrap.appendChild(msgEl);

    var closeBtn = doc.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'agy-agent-toast-close';
    closeBtn.setAttribute('aria-label', 'Dismiss notification');
    closeBtn.innerHTML = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><line x1="18" y1="6" x2="6" y2="18"></line><line x1="6" y1="6" x2="18" y2="18"></line></svg>';

    card.appendChild(iconWrap);
    card.appendChild(textWrap);
    card.appendChild(closeBtn);

    var dismissed = false;
    var dismissTimer = 0;
    function dismiss() {
      if (dismissed) return;
      dismissed = true;
      if (dismissTimer) {
        try { global.clearTimeout(dismissTimer); } catch (_) {}
        dismissTimer = 0;
      }
      if (card.classList) card.classList.add('leaving');
      global.setTimeout(function () {
        if (card.parentNode) {
          try { card.parentNode.removeChild(card); } catch (_) {}
        }
      }, 160);
    }

    function armTimer() {
      if (dismissed) return;
      if (dismissTimer) {
        try { global.clearTimeout(dismissTimer); } catch (_) {}
      }
      dismissTimer = global.setTimeout(dismiss, 5500);
    }

    closeBtn.addEventListener('click', function (ev) {
      if (ev && ev.stopPropagation) ev.stopPropagation();
      dismiss();
    });
    card.addEventListener('click', function () {
      try {
        if (typeof global.__onAgNotificationClick === 'function') {
          global.__onAgNotificationClick(tag, cascadeId);
        }
      } catch (_) {}
      dismiss();
    });
    card.addEventListener('mouseenter', function () {
      if (dismissTimer) {
        try { global.clearTimeout(dismissTimer); } catch (_) {}
        dismissTimer = 0;
      }
    });
    card.addEventListener('mouseleave', armTimer);

    stack.appendChild(card);
    armTimer();
    return card;
  }

  // Fallback W3C Notification shim ONLY when web/generated/patches/agent_notifications.js
  // is not loaded (e.g. Standalone UI). Never clobbers agent_notifications.js on the main workbench!
  function installFallbackDesktopNotificationPolyfill() {
    if (global.__agAgentNotifications && global.__agAgentNotifications.__installed) {
      return false;
    }
    var bridge = global.Android || global.Paragrav;
    if (!bridge || typeof bridge.desktopShowNotification !== 'function') {
      return false;
    }
    var active = Object.create(null);
    var seq = 0;
    function isAgentFinishedNotif(tag, body) {
      var t = typeof tag === 'string' ? tag.trim().toLowerCase() : '';
      if (t === 'agent-finished' || t.indexOf('agent-finished-') === 0 || t.indexOf('agy_agent:agent-finished-') === 0) {
        return true;
      }
      var b = typeof body === 'string' ? body.trim().toLowerCase() : '';
      return b === 'agent finished' || b.indexOf('agent finished:') === 0;
    }
    function DesktopNotification(title, options) {
      var opts = (options && typeof options === 'object') ? options : {};
      this.title = title == null ? 'Paragrav' : String(title);
      this.body = opts.body == null ? '' : String(opts.body);
      this.tag = (typeof opts.tag === 'string' && opts.tag.trim()) ? opts.tag.trim() : ('agy-desktop-notif-' + (++seq));
      this.silent = !!opts.silent;
      this.data = opts.data !== undefined ? opts.data : null;
      this.onclick = null;
      this.onclose = null;
      var cascadeId = (opts.data && typeof opts.data.cascadeId === 'string') ? opts.data.cascadeId : (typeof opts.cascadeId === 'string' ? opts.cascadeId : '');
      var tok = typeof global.__AG_NATIVE_BRIDGE_TOKEN__ === 'string' ? global.__AG_NATIVE_BRIDGE_TOKEN__ : '';
      if (isAgentFinishedNotif(this.tag, this.body)) {
        var inFg = false;
        try {
          if (typeof bridge.isAppInForeground === 'function') {
            inFg = !!bridge.isAppInForeground(tok);
          } else if (doc) {
            inFg = doc.visibilityState === 'visible' && (typeof doc.hasFocus !== 'function' || doc.hasFocus());
          }
        } catch (_) {}
        if (inFg) {
          return;
        }
      }
      active[this.tag] = this;
      try {
        bridge.desktopShowNotification(tok, JSON.stringify({
          title: this.title,
          body: this.body,
          tag: this.tag,
          cascadeId: cascadeId,
          silent: this.silent
        }));
      } catch (_) {}
    }
    DesktopNotification.prototype.close = function () {
      delete active[this.tag];
      if (typeof this.onclose === 'function') {
        try { this.onclose(); } catch (_) {}
      }
    };
    Object.defineProperty(DesktopNotification, 'permission', {
      get: function () { return 'granted'; },
      enumerable: true,
      configurable: true
    });
    DesktopNotification.requestPermission = function (cb) {
      if (typeof cb === 'function') {
        try { cb('granted'); } catch (_) {}
      }
      return Promise.resolve('granted');
    };
    try {
      Object.defineProperty(global, 'Notification', {
        value: DesktopNotification,
        writable: true,
        configurable: true
      });
    } catch (_) {
      global.Notification = DesktopNotification;
    }
    if (typeof global.__onAgNotificationClick !== 'function') {
      global.__onAgNotificationClick = function (tag) {
        var n = active[tag];
        if (n && typeof n.onclick === 'function') {
          try { n.onclick({ type: 'click', target: n }); } catch (_) {}
        }
      };
    }
    return true;
  }

  installFallbackDesktopNotificationPolyfill();
  if (typeof global.addEventListener === 'function') {
    global.addEventListener('paragrav:agent-notification', function (ev) {
      try {
        if (ev && ev.detail) {
          showAgentNotificationToast(ev.detail);
        }
      } catch (_) {}
    });
  }

  if (doc) {
    if (doc.readyState === 'loading') {
      doc.addEventListener('DOMContentLoaded', initDesktopDom, { once: true });
    } else {
      initDesktopDom();
    }
  }

  if (typeof global.addEventListener === 'function') {
    global.addEventListener('load', function () {
      disableMobileTerminalToolbar();
      clearKeyboardState();
      runDesktopDomPolish();
    }, { once: true });
  }

  if (!disableMobileTerminalToolbar()) {
    var attempts = 0;
    var poll = global.setInterval(function () {
      attempts++;
      if (disableMobileTerminalToolbar() || attempts >= 50) {
        global.clearInterval(poll);
      }
    }, 100);
  }

  global.__agDesktopErgonomics = {
    __installed: true,
    platform: 'windows',
    clearKeyboardState: clearKeyboardState,
    disableMobileTerminalToolbar: disableMobileTerminalToolbar,
    isTerminalToolbarDisabled: function () { return terminalToolbarDisabled; },
    handleShortcut: handleDesktopShortcut,
    toggleShortcutsModal: toggleShortcutsModal,
    dismissTopmostModal: dismissTopmostParagravModal,
    applyWindowState: applyWindowState,
    setDesktopZoom: setDesktopZoom,
    adjustDesktopZoom: adjustDesktopZoom,
    openAppMenu: openAppMenu,
    closeAppMenu: closeAppMenu,
    applyDesktopThemeMode: applyDesktopThemeMode,
    formatDesktopModelLabel: formatDesktopModelLabel,
    enforceTopbarClearance: enforceTopbarClearance,
    clampModelFlyoutsIntoViewport: clampModelFlyoutsIntoViewport,
    clampUsageFlyoutIntoViewport: clampUsageFlyoutIntoViewport,
    stripModelPickerNativeTitles: stripModelPickerNativeTitles,
    encodeQrMatrix: encodeQrMatrix,
    generateQrSvg: generateQrSvg,
    buildNativeRemotePairingUrl: buildNativeRemotePairingUrl,
    refreshNativeRemoteInfo: refreshNativeRemoteInfo,
    normalizeSettingsSidebar: normalizeSettingsSidebar,
    setSeasonalTouchesEnabled: setSeasonalTouchesEnabled,
    showAgentNotificationToast: showAgentNotificationToast,
    runDesktopDomPolish: runDesktopDomPolish,
    openEngineSwitcher: function () {
      try {
        if (global.__agEngineSwitcher && typeof global.__agEngineSwitcher.openModal === 'function') {
          return global.__agEngineSwitcher.openModal();
        }
      } catch (_) {}
      global.location.href = '/';
      return true;
    }
  };
})(typeof window !== 'undefined' ? window : this, typeof document !== 'undefined' ? document : null);

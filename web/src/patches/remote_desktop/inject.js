/**
 * patches/remote_desktop/inject.js - Injects Settings -> Remote nav item,
 * Settings -> Application Remote Desktop card, and remote boot overlay check.
 */

var REMOTE_NAV_MARKER = 'data-agy-remote-nav';
var REMOTE_CARD_MARKER = 'data-agy-remote-card';

function findRemoteNavLabelSpan(btn) {
  if (!btn || typeof btn.querySelectorAll !== 'function') return null;
  var spans = btn.querySelectorAll('span');
  for (var i = 0; i < spans.length; i++) {
    var sp = spans[i];
    if (!sp) continue;
    var cls = typeof sp.className === 'string' ? sp.className : '';
    if (cls.indexOf('google-symbols') !== -1) continue;
    return sp;
  }
  return null;
}

function updateRemoteNavIcon(btn) {
  if (!btn || typeof btn.querySelector !== 'function') return;
  var iconEl = btn.querySelector('.google-symbols');
  if (iconEl) {
    iconEl.textContent = 'computer';
    if (iconEl.classList) {
      iconEl.classList.remove('text-foreground');
      iconEl.classList.add('text-muted-foreground');
      iconEl.classList.add('group-hover/nav-item:text-foreground');
    }
  }
}

function pickRemoteSettingsAnchor(root, fallback) {
  if (!root || typeof root.querySelector !== 'function') return fallback;
  return (
    root.querySelector('[data-testid="settings-nav-item-Credentials"]') ||
    root.querySelector('[data-testid="settings-nav-item-Environments"]') ||
    root.querySelector('[data-testid="settings-nav-item-App"]') ||
    root.querySelector('[data-testid="settings-nav-item-Appearance"]') ||
    root.querySelector('[data-testid="settings-nav-item-General"]') ||
    fallback
  );
}

function injectRemoteSettingsNav() {
  var anchors = document.querySelectorAll(
    '[data-testid="settings-nav-item-Credentials"], [data-testid="settings-nav-item-Environments"], [data-testid="settings-nav-item-App"], [data-testid="settings-nav-item-Appearance"], [data-testid="settings-nav-item-General"]'
  );
  var processed = [];

  for (var i = 0; i < anchors.length; i++) {
    var anchor = anchors[i];
    var sidebar = typeof anchor.closest === 'function' ? anchor.closest('[data-testid="settings-sidebar"]') : null;

    if (sidebar) {
      if (processed.indexOf(sidebar) !== -1) continue;
      processed.push(sidebar);
      if (sidebar.querySelector('[' + REMOTE_NAV_MARKER + ']')) continue;

      var sideTarget = pickRemoteSettingsAnchor(sidebar, anchor);
      var anchorRow = sideTarget.parentElement;
      if (!anchorRow || !anchorRow.parentElement) continue;

      var clonedRow = anchorRow.cloneNode(true);
      clonedRow.setAttribute(REMOTE_NAV_MARKER, '1');
      var sideBtn = clonedRow.querySelector('button');
      if (!sideBtn) continue;

      var kids = Array.prototype.slice.call(clonedRow.children || []);
      for (var k = 0; k < kids.length; k++) {
        if (kids[k] !== sideBtn && kids[k].parentNode === clonedRow) {
          clonedRow.removeChild(kids[k]);
        }
      }

      sideBtn.setAttribute('data-testid', 'settings-nav-item-Remote');
      if (sideBtn.classList) {
        sideBtn.classList.remove('bg-sidebar-secondary');
        sideBtn.classList.add('hover:bg-sidebar-muted');
      }
      updateRemoteNavIcon(sideBtn);
      var sideSpan = findRemoteNavLabelSpan(sideBtn);
      if (sideSpan) {
        sideSpan.textContent = 'Remote';
        if (sideSpan.classList) {
          sideSpan.classList.remove('text-foreground');
          sideSpan.classList.add('text-secondary-foreground');
        }
      } else {
        sideBtn.textContent = 'Remote';
      }
      sideBtn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        openRemoteModal(false);
      });
      anchorRow.parentElement.insertBefore(clonedRow, anchorRow.nextSibling);
    } else {
      var container = anchor.parentElement;
      if (!container) continue;
      if (processed.indexOf(container) !== -1) continue;
      processed.push(container);
      if (container.querySelector('[' + REMOTE_NAV_MARKER + ']')) continue;

      var mobTarget = pickRemoteSettingsAnchor(container, anchor);
      var clonedBtn = mobTarget.cloneNode(true);
      clonedBtn.setAttribute(REMOTE_NAV_MARKER, '1');
      clonedBtn.setAttribute('data-testid', 'settings-nav-item-Remote');

      var mobSpan = findRemoteNavLabelSpan(clonedBtn);
      if (mobSpan) {
        mobSpan.textContent = 'Remote';
      } else {
        clonedBtn.textContent = 'Remote';
      }
      clonedBtn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        openRemoteModal(false);
      });
      container.insertBefore(clonedBtn, mobTarget.nextSibling);
    }
  }
}

function injectRemoteAppCard() {
  var rcSection = document.getElementById('remote-control');
  if (rcSection && rcSection.parentElement && !rcSection.parentElement.querySelector('[' + REMOTE_CARD_MARKER + ']')) {
    ensureRemoteStyles();
    var st = currentWorkspaceState || getWorkspaceState();
    var card = document.createElement('div');
    card.className = 'agy-remote-inline-card';
    card.setAttribute(REMOTE_CARD_MARKER, '1');

    var row = document.createElement('div');
    row.className = 'agy-remote-row';
    row.style.justifyContent = 'space-between';
    row.style.gap = '10px';

    var info = document.createElement('div');
    info.style.flex = '1 1 220px';
    info.style.minWidth = '0';
    var t = document.createElement('div');
    t.style.fontSize = 'var(--text-sm, 12px)';
    t.style.fontWeight = '600';
    t.textContent = isRemoteWorkspace()
      ? ('Workspace: Desktop (' + (st.name || 'Connected') + ')')
      : 'Remote Desktop Workspace';
    var d = document.createElement('div');
    d.className = 'agy-remote-hint';
    d.style.marginTop = '2px';
    d.textContent = 'Switch between Android and Desktop workspaces or pair a Desktop PC.';
    info.appendChild(t);
    info.appendChild(d);

    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-remote-btn agy-remote-btn-primary';
    btn.textContent = 'Open Remote';
    btn.addEventListener('click', function () {
      openRemoteModal(false);
    });

    row.appendChild(info);
    row.appendChild(btn);
    card.appendChild(row);
    rcSection.parentElement.insertBefore(card, rcSection.nextSibling);
  }
}

function scanAndInjectRemote() {
  try {
    injectRemoteSettingsNav();
    injectRemoteAppCard();
    updateRemoteNavIndicators();
    patchDesktopInstanceTrigger();
    if (isRemoteWorkspace() && !remoteBootResolved && document.querySelector('[data-testid="conversation-list-sidebar"]')) {
      hideRemoteStatusOverlay();
    }
  } catch (_) {}
}

function installBackDismissHook() {
  var prevBack = window.__agHandleAndroidBack;
  window.__agHandleAndroidBack = function () {
    if (closeRemoteModal()) return true;
    return typeof prevBack === 'function' ? !!prevBack() : false;
  };
}

function injectRemoteSettingsNavSync() {
  if (typeof document === 'undefined' || !document.body) return;
  try {
    injectRemoteSettingsNav();
    updateRemoteNavIndicators();
    injectRemoteAppCard();
  } catch (_) {}
}

function registerRemoteSettingsNavInjector(fn) {
  if (typeof window === 'undefined' || typeof fn !== 'function') return;
  if (!Array.isArray(window.__agSettingsNavInjectors)) {
    window.__agSettingsNavInjectors = [];
  }
  if (window.__agSettingsNavInjectors.indexOf(fn) === -1) {
    window.__agSettingsNavInjectors.push(fn);
  }
  if (typeof window.__agInjectSettingsNavNow !== 'function') {
    window.__agInjectSettingsNavNow = function () {
      var list = window.__agSettingsNavInjectors;
      if (!Array.isArray(list)) return 0;
      var ran = 0;
      for (var i = 0; i < list.length; i++) {
        if (typeof list[i] === 'function') {
          try {
            list[i]();
            ran++;
          } catch (_) {}
        }
      }
      return ran;
    };
  }
}

function installRemoteDesktopInjector() {
  registerRemoteSettingsNavInjector(injectRemoteSettingsNavSync);

  function start() {
    if (!document.body) return;
    installBackDismissHook();
    currentWorkspaceState = getWorkspaceState();
    initRemoteBootOverlay();

    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('remote_desktop', scanAndInjectRemote, {
        debounceMs: 100,
        maxWaitMs: 500,
        contexts: ['settings', 'remote'],
        runOnStart: true
      });
      return;
    }

    // Standalone fallback when loaded without web_optimizations/dom-scheduler.js
    var DEBOUNCE_MS = 100;
    var MAX_WAIT_MS = 500;
    var debounceTimer = 0;
    var burstStartedAt = 0;
    var observer = new MutationObserver(function () {
      var now = Date.now();
      if (!burstStartedAt) burstStartedAt = now;
      if (debounceTimer) {
        clearTimeout(debounceTimer);
        debounceTimer = 0;
      }
      var elapsed = now - burstStartedAt;
      var delay = elapsed >= MAX_WAIT_MS ? 0 : Math.min(DEBOUNCE_MS, MAX_WAIT_MS - elapsed);
      debounceTimer = setTimeout(function () {
        debounceTimer = 0;
        burstStartedAt = 0;
        scanAndInjectRemote();
      }, delay);
    });
    scanAndInjectRemote();
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

installRemoteDesktopInjector();

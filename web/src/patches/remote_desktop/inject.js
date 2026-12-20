/**
 * patches/remote_desktop/inject.js - Injects Settings -> Remote Desktop inline card
 * (navigating inline to Settings -> Remote), maintains Remote nav indicators,
 * patches Desktop instance switcher, and handles remote boot overlay.
 *
 * Settings -> Remote itself is registered natively as an embedded Settings screen
 * via PatchEmbeddedSettingsScreens in webpatch.
 */

var REMOTE_CARD_MARKER = 'data-agy-remote-card';

function openRemoteFromSettings(opts) {
  if (typeof window !== 'undefined' && typeof window.__agSettingsNavigateScreen === 'function') {
    window.__agSettingsNavigateScreen('Remote', opts || null);
    return;
  }
  openRemoteModal(false, opts);
}

function injectRemoteAppCard() {
  var rcSection = document.getElementById('remote-control');
  if (!rcSection || !rcSection.parentElement) return;
  var st = currentWorkspaceState || getWorkspaceState();
  var expectedTitle = isRemoteWorkspace()
    ? ('Workspace: Desktop (' + (st.name || 'Connected') + ')')
    : 'Remote Desktop Workspace';
  var existing = rcSection.parentElement.querySelector('[' + REMOTE_CARD_MARKER + ']');
  if (existing) {
    var existingTitle = existing.querySelector('[data-agy-remote-card-title="1"]');
    if (existingTitle && existingTitle.textContent !== expectedTitle) {
      existingTitle.textContent = expectedTitle;
    }
    return;
  }
  ensureRemoteStyles();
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
  t.setAttribute('data-agy-remote-card-title', '1');
  t.style.fontSize = 'var(--text-sm, 12px)';
  t.style.fontWeight = '600';
  t.textContent = expectedTitle;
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
    openRemoteFromSettings();
  });

  row.appendChild(info);
  row.appendChild(btn);
  card.appendChild(row);
  rcSection.parentElement.insertBefore(card, rcSection.nextSibling);
}

function scanAndInjectRemote() {
  try {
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
        contexts: isDirectRemoteWorkspace() ? ['settings', 'remote', 'gemini-ui'] : ['settings', 'remote'],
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

/**
 * patches/remote_desktop/switcher.js - Workspace state tracking, subtle Remote
 * nav status dot, and in-Desktop loading & offline-recovery overlay.
 *
 * Workspace switching itself lives inside Settings -> Remote (modal.js); no
 * floating badge or sidebar switcher bar is injected.
 */

var REMOTE_OVERLAY_ID = 'agy-remote-status-overlay';
var currentWorkspaceState = getWorkspaceState();
var remoteBootResolved = false;
var remoteBootTimer = null;
var remoteRootMountObserver = null;
var remoteRootMountPoll = null;

function removeLegacyFloatingBadge() {
  var old = document.getElementById('agy-ws-floating-badge');
  if (old && old.parentNode) {
    old.parentNode.removeChild(old);
  }
}

function patchDesktopInstanceTrigger() {
  removeLegacyFloatingBadge();
  if (!isRemoteWorkspace()) return;

  var st = currentWorkspaceState || getWorkspaceState();
  var target = window.__AG_REMOTE_TARGET__;
  var label = (st && st.name) || (target && target.name) || 'Desktop';

  var triggers = document.querySelectorAll('[data-testid="instance-selector-trigger"]');
  if (!triggers || triggers.length === 0) {
    // In Direct Remote mode, Desktop's native workbench has no Cloud instance-selector-trigger.
    // Mount a subtle inline workspace switcher pill inside the mobile title bar so users can
    // switch back to Android or disconnect with one tap.
    if (isDirectRemoteWorkspace()) {
      var titleBar = document.querySelector('[data-testid="mobile-title-bar"]') ||
        document.querySelector('[data-main-content-header]');
      if (titleBar) {
        var pill = document.getElementById('agy-direct-ws-pill');
        if (!pill) {
          ensureRemoteStyles();
          pill = document.createElement('button');
          pill.type = 'button';
          pill.id = 'agy-direct-ws-pill';
          pill.className = 'agy-direct-ws-pill';
          pill.setAttribute('data-agy-remote-nav', '1');
          pill.setAttribute('data-testid', 'agy-direct-workspace-pill');
          pill.addEventListener('click', function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            openRemoteModal(false);
          });
        }
        if (pill.getAttribute('data-agy-instance-name') !== label || !pill.querySelector('.agy-remote-topbar-name')) {
          pill.setAttribute('data-agy-instance-name', label);
          pill.setAttribute('title', 'Direct Remote Desktop: ' + label + ' (tap to switch workspace)');
          pill.textContent = '';
          var dDot = document.createElement('span');
          dDot.className = 'agy-remote-dot agy-remote-dot-online';
          var dTxt = document.createElement('span');
          dTxt.className = 'agy-remote-topbar-name';
          dTxt.textContent = label;
          var dChev = document.createElement('span');
          dChev.className = 'agy-remote-topbar-chev';
          dChev.textContent = '▾';
          pill.appendChild(dDot);
          pill.appendChild(dTxt);
          pill.appendChild(dChev);
        }
        if (pill.parentElement !== titleBar) {
          titleBar.appendChild(pill);
        }
      }
    }
    return;
  }

  for (var i = 0; i < triggers.length; i++) {
    var trigger = triggers[i];
    if (!trigger) continue;

    var wrap = trigger.parentElement;
    if (wrap && (wrap.tagName || '').toUpperCase() === 'DIV'
        && wrap.children && wrap.children.length === 1
        && typeof wrap.closest === 'function' && wrap.closest('[role="navigation"]')
        && wrap.getAttribute('data-agy-instance-switcher-wrap') !== '1') {
      wrap.setAttribute('data-agy-instance-switcher-wrap', '1');
    }

    var hasPatchedLabel = typeof trigger.querySelector === 'function'
      && !!trigger.querySelector('.agy-remote-topbar-name');

    if (trigger.getAttribute('data-agy-instance-trigger-patched') !== '1'
        || trigger.getAttribute('data-agy-instance-name') !== label
        || !hasPatchedLabel) {
      ensureRemoteStyles();
      trigger.setAttribute('data-agy-instance-trigger-patched', '1');
      trigger.setAttribute('data-agy-instance-name', label);
      trigger.setAttribute('title', 'Connected Desktop: ' + label);
      trigger.textContent = '';

      var dot = document.createElement('span');
      dot.className = 'agy-remote-dot agy-remote-dot-online';
      var txt = document.createElement('span');
      txt.className = 'agy-remote-topbar-name';
      txt.textContent = label;
      var chev = document.createElement('span');
      chev.className = 'agy-remote-topbar-chev';
      chev.textContent = '▾';

      trigger.appendChild(dot);
      trigger.appendChild(txt);
      trigger.appendChild(chev);
    }

    if (trigger.getAttribute('data-agy-instance-click-bound') !== '1') {
      trigger.setAttribute('data-agy-instance-click-bound', '1');
      trigger.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        if (typeof ev.stopImmediatePropagation === 'function') {
          ev.stopImmediatePropagation();
        }
        openRemoteModal(false);
      }, true);
    }
  }
}

function updateRemoteNavIndicators() {
  var st = currentWorkspaceState || getWorkspaceState();
  var connected = !!st.connected && !!st.uuid;
  var navItems = document.querySelectorAll('[data-testid="settings-nav-item-Remote"]');
  for (var i = 0; i < navItems.length; i++) {
    var btn = navItems[i];
    var trailingChevron = null;
    var lastEl = btn.lastElementChild;
    if (lastEl && typeof lastEl.className === 'string' &&
        lastEl.className.indexOf('google-symbols') !== -1 &&
        (lastEl.textContent || '').trim() === 'chevron_right') {
      trailingChevron = lastEl;
    }
    var byokTag = btn.querySelector('[data-agy-remote-nav-byok]');
    if (byokTag && byokTag.parentNode) {
      byokTag.parentNode.removeChild(byokTag);
    }
    var dot = btn.querySelector('[data-agy-remote-nav-dot]');
    if (connected) {
      if (!dot) {
        ensureRemoteStyles();
        dot = document.createElement('span');
        dot.setAttribute('data-agy-remote-nav-dot', '1');
        dot.className = 'agy-remote-dot agy-remote-dot-online';
        if (trailingChevron) btn.insertBefore(dot, trailingChevron);
        else btn.appendChild(dot);
      }
      dot.style.marginLeft = 'auto';
    } else if (dot && dot.parentNode) {
      dot.parentNode.removeChild(dot);
    }
  }
}

function stopRemoteRootMountWatch() {
  if (remoteRootMountObserver) {
    try { remoteRootMountObserver.disconnect(); } catch (_) {}
    remoteRootMountObserver = null;
  }
  if (remoteRootMountPoll) {
    clearInterval(remoteRootMountPoll);
    remoteRootMountPoll = null;
  }
}

function hasRemoteUiMounted() {
  if (document.querySelector('[data-testid="conversation-list-sidebar"]')) {
    return true;
  }
  var root = document.getElementById('root');
  return Boolean(root && root.childElementCount > 0);
}

function watchRemoteRootUntilMounted() {
  if (remoteBootResolved) return;
  if (hasRemoteUiMounted()) {
    hideRemoteStatusOverlay();
    return;
  }
  if (!remoteRootMountObserver && typeof MutationObserver === 'function') {
    var targetNode = document.getElementById('root') || document.body;
    if (targetNode) {
      try {
        remoteRootMountObserver = new MutationObserver(function () {
          if (hasRemoteUiMounted()) {
            hideRemoteStatusOverlay();
          }
        });
        remoteRootMountObserver.observe(targetNode, { childList: true, subtree: true });
      } catch (_) {
        remoteRootMountObserver = null;
      }
    }
  }
  if (!remoteRootMountPoll) {
    remoteRootMountPoll = setInterval(function () {
      if (remoteBootResolved) {
        stopRemoteRootMountWatch();
        return;
      }
      if (hasRemoteUiMounted()) {
        hideRemoteStatusOverlay();
      }
    }, 200);
  }
}

function hideRemoteStatusOverlay() {
  remoteBootResolved = true;
  stopRemoteRootMountWatch();
  if (remoteBootTimer) {
    clearTimeout(remoteBootTimer);
    remoteBootTimer = null;
  }
  var el = document.getElementById(REMOTE_OVERLAY_ID);
  if (el && el.parentNode) {
    el.parentNode.removeChild(el);
  }
}

function renderRemoteStatusOverlay(mode, detailText) {
  if (!isRemoteWorkspace() || !document.body) return;
  ensureRemoteStyles();

  var st = currentWorkspaceState || getWorkspaceState();
  var targetName = (st && st.name) ? st.name : 'Desktop';

  var overlay = document.getElementById(REMOTE_OVERLAY_ID);
  if (!overlay) {
    overlay = document.createElement('div');
    overlay.id = REMOTE_OVERLAY_ID;
    overlay.className = 'agy-remote-status-overlay';
    document.body.appendChild(overlay);
  }
  overlay.innerHTML = '';

  var card = document.createElement('div');
  card.className = 'agy-remote-status-card';

  if (mode === 'loading') {
    var spinner = document.createElement('div');
    spinner.className = 'agy-remote-spinner';
    card.appendChild(spinner);

    var title = document.createElement('div');
    title.style.fontSize = 'var(--text-base, 14px)';
    title.style.fontWeight = '600';
    title.textContent = 'Connecting to ' + targetName + '...';
    card.appendChild(title);

    var hint = document.createElement('div');
    hint.className = 'agy-remote-hint';
    hint.textContent = 'Loading projects and conversations from Desktop, isolated from Android.';
    card.appendChild(hint);

    var actions = document.createElement('div');
    actions.className = 'agy-remote-row';
    actions.style.justifyContent = 'center';
    actions.style.marginTop = '4px';
    var backBtn = document.createElement('button');
    backBtn.type = 'button';
    backBtn.className = 'agy-remote-btn';
    backBtn.textContent = 'Back to Android';
    backBtn.addEventListener('click', function () {
      switchToLocalWorkspace();
    });
    actions.appendChild(backBtn);
    card.appendChild(actions);
  } else {
    var errTitle = document.createElement('div');
    errTitle.style.fontSize = 'var(--text-base, 14px)';
    errTitle.style.fontWeight = '600';
    errTitle.textContent = 'Disconnected from ' + targetName;
    card.appendChild(errTitle);

    var errMsg = document.createElement('div');
    errMsg.className = 'agy-remote-hint';
    errMsg.textContent = detailText || 'Desktop is offline or Remote Control is disabled.';
    card.appendChild(errMsg);

    var errActions = document.createElement('div');
    errActions.className = 'agy-remote-row';
    errActions.style.justifyContent = 'center';
    errActions.style.marginTop = '6px';

    var retryBtn = document.createElement('button');
    retryBtn.type = 'button';
    retryBtn.className = 'agy-remote-btn agy-remote-btn-primary';
    retryBtn.textContent = 'Retry';
    retryBtn.addEventListener('click', function () {
      remoteBootResolved = false;
      renderRemoteStatusOverlay('loading', '');
      watchRemoteRootUntilMounted();
      try {
        var a = window.Android;
        var tok = window.__AG_NATIVE_BRIDGE_TOKEN__ || '';
        if (a && typeof a.reloadApp === 'function' && tok && a.reloadApp(tok)) {
          return;
        }
      } catch (_) {}
      window.location.reload();
    });

    var androidBtn = document.createElement('button');
    androidBtn.type = 'button';
    androidBtn.className = 'agy-remote-btn';
    androidBtn.textContent = 'Back to Android';
    androidBtn.addEventListener('click', function () {
      switchToLocalWorkspace();
    });

    errActions.appendChild(retryBtn);
    errActions.appendChild(androidBtn);
    card.appendChild(errActions);
  }

  overlay.appendChild(card);
}

function initRemoteBootOverlay() {
  if (!isRemoteWorkspace() || isDirectRemoteWorkspace()) return;
  if (remoteBootResolved) return;
  if (hasRemoteUiMounted()) {
    hideRemoteStatusOverlay();
    return;
  }
  renderRemoteStatusOverlay('loading', '');
  watchRemoteRootUntilMounted();
  if (!remoteBootTimer) {
    remoteBootTimer = setTimeout(function () {
      remoteBootTimer = null;
      if (!remoteBootResolved && !hasRemoteUiMounted()) {
        stopRemoteRootMountWatch();
        renderRemoteStatusOverlay('error',
          'Desktop did not respond (it may be offline or disconnected).');
      }
    }, 15000);
  }
}

window.__agRemoteOnTransportReady = function () {
  if (hasRemoteUiMounted()) {
    hideRemoteStatusOverlay();
  } else {
    watchRemoteRootUntilMounted();
  }
};

window.__agRemoteOnTransportError = function (msg) {
  if (!isRemoteWorkspace()) return;
  stopRemoteRootMountWatch();
  if (remoteBootTimer) {
    clearTimeout(remoteBootTimer);
    remoteBootTimer = null;
  }
  renderRemoteStatusOverlay('error', msg);
};

window.__onAgWorkspaceState = function (state) {
  if (state && typeof state === 'object') {
    currentWorkspaceState = {
      activeWorkspace: state.activeWorkspace || (isRemoteWorkspace() ? 'desktop' : 'local'),
      connected: !!state.connected,
      uuid: state.uuid || '',
      name: state.name || '',
      mode: state.mode || (isDirectRemoteWorkspace() ? 'direct' : (isRemoteWorkspace() ? 'cloud' : ''))
    };
  } else {
    currentWorkspaceState = getWorkspaceState();
  }
  updateRemoteNavIndicators();
  patchDesktopInstanceTrigger();
  if (typeof window.__agOnRemoteModalWorkspaceRefresh === 'function') {
    try { window.__agOnRemoteModalWorkspaceRefresh(); } catch (_) {}
  }
};

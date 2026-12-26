/**
 * patches/engine_switcher/inject.js - Mounts the embedded Engine Settings screen
 * inside Paragrav's native React Settings shell (_AgEngineSettingsScreen) and
 * keeps the active engine badge synced on the native sidebar button.
 */
'use strict';

function mountEngineEmbedded(container) {
  if (!container || typeof document === 'undefined') return function () {};
  ensureEngineSwitcherStyles();
  hydrateEngineStateFromAndroidSync();

  var active = true;
  var shell = document.createElement('div');
  shell.id = ENGINE_SWITCHER_PANE_ID;
  shell.className = 'agy-eng-pane agy-eng-pane-embedded';
  shell.setAttribute('data-agy', 'engine-settings-pane');
  shell.setAttribute('data-testid', 'engine-settings-pane');
  container.innerHTML = '';
  container.appendChild(shell);

  renderEngineEmbeddedBody(shell);
  syncEngineNavBadges();

  refreshEngineSwitcherCard().then(function () {
    if (!active || !shell.isConnected) return;
    renderEngineEmbeddedBody(shell);
    syncEngineNavBadges();
  });

  return function () {
    active = false;
  };
}

function renderEngineEmbeddedBody(shell) {
  if (!shell) return;
  ensureEngineSwitcherStyles();
  shell.innerHTML = '';
  buildEngineControlsContent(shell, { showNativeSheetButton: true });
}

function hideEngineSettingsPane() {
  if (typeof document === 'undefined') return;
  var pane = document.getElementById(ENGINE_SWITCHER_PANE_ID);
  if (pane && pane.parentNode && !pane.classList.contains('agy-eng-pane-embedded')) {
    pane.parentNode.removeChild(pane);
  }
  var hidden = document.querySelectorAll('[data-agy-engine-hidden="1"]');
  for (var i = 0; i < hidden.length; i++) {
    hidden[i].removeAttribute('data-agy-engine-hidden');
  }
}

function showEngineSettingsPane() {
  if (typeof document === 'undefined') return false;
  ensureEngineSwitcherStyles();
  hydrateEngineStateFromAndroidSync();

  // Prefer React's native Settings screen navigation (works on both desktop and mobile).
  if (typeof window !== 'undefined' && typeof window.__agSettingsNavigateScreen === 'function') {
    try {
      if (window.__agSettingsNavigateScreen('Engine')) return true;
    } catch (_) {}
  }

  // Fallback: trigger React's native sidebar button if already rendered.
  var nativeBtn = document.querySelector('[data-testid="' + ENGINE_SWITCHER_NAV_TESTID + '"]');
  if (nativeBtn && typeof nativeBtn.click === 'function') {
    nativeBtn.click();
    return true;
  }

  if (openEngineNativeSheet()) return true;
  refreshEngineSwitcherCard().then(renderEngineSwitcherModal);
  return true;
}

function syncEngineNavBadges() {
  if (typeof document === 'undefined') return;
  var active = engineSwitcherState.activeEngine === 'opencode' ? 'OpenCode' : 'AG';
  var navBtns = document.querySelectorAll('[data-testid="' + ENGINE_SWITCHER_NAV_TESTID + '"]');
  for (var i = 0; i < navBtns.length; i++) {
    var btn = navBtns[i];
    var tag = btn.querySelector('.agy-eng-nav-tag');
    if (!tag) {
      ensureEngineSwitcherStyles();
      tag = document.createElement('span');
      tag.className = 'agy-eng-nav-tag';
      btn.appendChild(tag);
    }
    if (tag.textContent !== active) {
      tag.textContent = active;
    }
  }
}

function injectEngineSidebarNavItem() {
  if (typeof document === 'undefined') return false;
  // Clean up any legacy General-tab Engine section if still mounted.
  var stale = document.getElementById(ENGINE_SWITCHER_SECTION_ID);
  if (stale && stale.parentNode) {
    stale.parentNode.removeChild(stale);
  }
  var navBtns = document.querySelectorAll('[data-testid="' + ENGINE_SWITCHER_NAV_TESTID + '"]');
  if (!navBtns.length) return false;
  hydrateEngineStateFromAndroidSync();
  syncEngineNavBadges();
  return true;
}

function registerEngineSettingsNavInjector(fn) {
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

function installEngineSwitcherInjector() {
  registerEngineSettingsNavInjector(injectEngineSidebarNavItem);

  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('agy:native-sheet-closed', function (ev) {
      if (ev && ev.detail && ev.detail.sheetId === 'engine') {
        hydrateEngineStateFromAndroidSync();
        rerenderActiveEngineViews();
      }
    });
  }

  function start() {
    if (!document.body) return;
    injectEngineSidebarNavItem();
    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('engine_switcher', injectEngineSidebarNavItem, {
        debounceMs: 50,
        maxWaitMs: 250,
        contexts: ['settings'],
        runOnStart: true
      });
      return;
    }
    var timer = 0;
    var observer = new MutationObserver(function () {
      if (timer) return;
      timer = setTimeout(function () {
        timer = 0;
        injectEngineSidebarNavItem();
      }, 60);
    });
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

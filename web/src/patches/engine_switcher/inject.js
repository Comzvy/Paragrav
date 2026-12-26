/**
 * patches/engine_switcher/inject.js - Injects the Engine item into the Settings
 * sidebar and mounts the dedicated Engine settings pane (zero-delay via
 * window.__agSettingsNavInjectors).
 */
'use strict';

function findEngineMainScroller() {
  if (typeof document === 'undefined') return null;
  return document.querySelector('[data-testid="settings-main-scroller"]');
}

function hideEngineSettingsPane() {
  if (typeof document === 'undefined') return;
  var pane = document.getElementById(ENGINE_SWITCHER_PANE_ID);
  if (pane && pane.parentNode) {
    pane.parentNode.removeChild(pane);
  }
  var hidden = document.querySelectorAll('[data-agy-engine-hidden="1"]');
  for (var i = 0; i < hidden.length; i++) {
    hidden[i].removeAttribute('data-agy-engine-hidden');
  }
  var navBtns = document.querySelectorAll('[data-testid="' + ENGINE_SWITCHER_NAV_TESTID + '"]');
  for (var j = 0; j < navBtns.length; j++) {
    navBtns[j].classList.remove('bg-sidebar-secondary');
    navBtns[j].removeAttribute('aria-current');
  }
}

function showEngineSettingsPane() {
  if (typeof document === 'undefined') return false;
  ensureEngineSwitcherStyles();
  hydrateEngineStateFromAndroidSync();

  var scroller = findEngineMainScroller();
  if (!scroller) {
    if (openEngineNativeSheet()) return true;
    refreshEngineSwitcherCard().then(renderEngineSwitcherModal);
    return true;
  }

  // Hide React's current settings content without unmounting it.
  var host = scroller.firstElementChild;
  if (!host || host.id === ENGINE_SWITCHER_PANE_ID) {
    host = scroller;
  }
  var children = host.children;
  for (var i = 0; i < children.length; i++) {
    var ch = children[i];
    if (ch && ch.id !== ENGINE_SWITCHER_PANE_ID) {
      ch.setAttribute('data-agy-engine-hidden', '1');
    }
  }

  var pane = document.getElementById(ENGINE_SWITCHER_PANE_ID);
  if (!pane) {
    pane = document.createElement('div');
    pane.id = ENGINE_SWITCHER_PANE_ID;
    pane.className = 'agy-eng-pane';
    pane.setAttribute('data-agy', 'engine-settings-pane');
    pane.setAttribute('data-testid', 'engine-settings-pane');
    host.appendChild(pane);
  }
  renderEnginePaneBody(pane);

  // Highlight Engine nav item across sidebar and mobile drawer.
  var allNav = document.querySelectorAll('[data-testid^="settings-nav-item-"]');
  for (var k = 0; k < allNav.length; k++) {
    var btn = allNav[k];
    if (btn.getAttribute('data-testid') === ENGINE_SWITCHER_NAV_TESTID) {
      btn.classList.add('bg-sidebar-secondary');
      btn.setAttribute('aria-current', 'page');
    } else {
      btn.classList.remove('bg-sidebar-secondary');
    }
  }

  try { scroller.scrollTop = 0; } catch (_) {}

  refreshEngineSwitcherCard().then(function () {
    var livePane = document.getElementById(ENGINE_SWITCHER_PANE_ID);
    if (livePane && livePane.isConnected) {
      renderEnginePaneBody(livePane);
    }
    syncEngineNavBadges();
  });
  return true;
}

function buildEngineNavIconSvg() {
  var ns = 'http://www.w3.org/2000/svg';
  var svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('width', '18');
  svg.setAttribute('height', '18');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '1.8');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  var rect = document.createElementNS(ns, 'rect');
  rect.setAttribute('x', '6');
  rect.setAttribute('y', '6');
  rect.setAttribute('width', '12');
  rect.setAttribute('height', '12');
  rect.setAttribute('rx', '2');
  svg.appendChild(rect);
  var inner = document.createElementNS(ns, 'rect');
  inner.setAttribute('x', '9.5');
  inner.setAttribute('y', '9.5');
  inner.setAttribute('width', '5');
  inner.setAttribute('height', '5');
  inner.setAttribute('rx', '0.75');
  svg.appendChild(inner);
  var pins = [
    [9, 2, 9, 6], [15, 2, 15, 6],
    [9, 18, 9, 22], [15, 18, 15, 22],
    [2, 9, 6, 9], [2, 15, 6, 15],
    [18, 9, 22, 9], [18, 15, 22, 15]
  ];
  for (var i = 0; i < pins.length; i++) {
    var line = document.createElementNS(ns, 'line');
    line.setAttribute('x1', String(pins[i][0]));
    line.setAttribute('y1', String(pins[i][1]));
    line.setAttribute('x2', String(pins[i][2]));
    line.setAttribute('y2', String(pins[i][3]));
    svg.appendChild(line);
  }
  return svg;
}

function syncEngineNavBadges() {
  if (typeof document === 'undefined') return;
  var active = engineSwitcherState.activeEngine === 'opencode' ? 'OpenCode' : 'AG';
  var navBtns = document.querySelectorAll('[data-testid="' + ENGINE_SWITCHER_NAV_TESTID + '"]');
  for (var i = 0; i < navBtns.length; i++) {
    var tag = navBtns[i].querySelector('.agy-eng-nav-tag');
    if (tag) tag.textContent = active;
  }
}

function injectEngineSidebarNavItem() {
  if (typeof document === 'undefined') return false;
  var refSelectors = [
    '[data-testid="settings-nav-item-General"]',
    '[data-testid="settings-nav-item-Models"]',
    '[data-testid="settings-nav-item-Appearance"]'
  ];
  var refs = [];
  for (var s = 0; s < refSelectors.length; s++) {
    var found = document.querySelectorAll(refSelectors[s]);
    if (found && found.length > 0) {
      refs = found;
      break;
    }
  }
  if (!refs.length) return false;

  ensureEngineSwitcherStyles();
  hydrateEngineStateFromAndroidSync();

  var injectedAny = false;
  for (var i = 0; i < refs.length; i++) {
    var refBtn = refs[i];
    var refItem = refBtn.closest('.group\\/nav-item') || refBtn;
    var listContainer = refItem.parentElement;
    if (!listContainer) continue;
    if (listContainer.querySelector('[data-testid="' + ENGINE_SWITCHER_NAV_TESTID + '"]')) {
      syncEngineNavBadges();
      injectedAny = true;
      continue;
    }

    var wrap = document.createElement('div');
    wrap.className = (typeof refItem.className === 'string' && refItem !== refBtn)
      ? refItem.className
      : 'group/nav-item';

    var btn = document.createElement('button');
    btn.type = 'button';
    btn.setAttribute('data-testid', ENGINE_SWITCHER_NAV_TESTID);
    btn.setAttribute('data-agy', 'settings-nav-engine');
    btn.className = (typeof refBtn.className === 'string' ? refBtn.className : '')
      .replace(/\bbg-sidebar-secondary\b/g, '')
      .trim();
    btn.style.display = 'flex';
    btn.style.alignItems = 'center';
    btn.style.width = '100%';
    btn.style.textAlign = 'left';

    btn.appendChild(buildEngineNavIconSvg());
    var label = document.createElement('span');
    label.textContent = 'Engine';
    btn.appendChild(label);

    var tag = document.createElement('span');
    tag.className = 'agy-eng-nav-tag';
    tag.textContent = engineSwitcherState.activeEngine === 'opencode' ? 'OpenCode' : 'AG';
    btn.appendChild(tag);

    btn.addEventListener('click', function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      showEngineSettingsPane();
    });

    if (refItem !== refBtn) {
      wrap.appendChild(btn);
      listContainer.insertBefore(wrap, refItem.nextSibling);
    } else {
      listContainer.insertBefore(btn, refItem.nextSibling);
    }
    injectedAny = true;
  }
  return injectedAny;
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

function injectEngineSwitcherSection() {
  if (typeof document === 'undefined' || !document.body) return false;
  // Engine controls live exclusively under the left Settings sidebar "Engine" tab;
  // clean up any legacy General-tab card if still mounted.
  var stale = document.getElementById(ENGINE_SWITCHER_SECTION_ID);
  if (stale && stale.parentNode) {
    stale.parentNode.removeChild(stale);
  }
  return injectEngineSidebarNavItem();
}

function installEngineSwitcherInjector() {
  registerEngineSettingsNavInjector(injectEngineSidebarNavItem);

  if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
    // Restore React settings pane whenever any other settings nav item is clicked.
    document.addEventListener('click', function (ev) {
      var target = ev && ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var navItem = target.closest('[data-testid^="settings-nav-item-"]');
      if (!navItem) return;
      if (navItem.getAttribute('data-testid') !== ENGINE_SWITCHER_NAV_TESTID) {
        hideEngineSettingsPane();
      }
    }, true);
  }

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
    injectEngineSwitcherSection();
    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('engine_switcher', injectEngineSwitcherSection, {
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
        injectEngineSwitcherSection();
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

/**
 * patches/engine_switcher/inject.js - Injects the Engine Switcher card into
 * Settings -> General and routes to the native Android sheet or Desktop modal.
 */
'use strict';

function findEngineSettingsAnchorSection() {
  if (typeof document === 'undefined') return null;
  var anchorIds = ['agy-app-updates-section', 'screen-keep-awake', 'touch-haptics', 'general-interface-layout'];
  for (var i = 0; i < anchorIds.length; i++) {
    var inner = document.getElementById(anchorIds[i]);
    if (!inner) continue;
    var cur = inner;
    while (cur && cur !== document.body) {
      var parent = cur.parentElement;
      if (parent && typeof parent.className === 'string' && parent.className.indexOf('space-y-6') !== -1) {
        return { host: parent, afterNode: cur };
      }
      cur = parent;
    }
  }
  return null;
}

function injectEngineSwitcherSection() {
  if (typeof document === 'undefined' || !document.body) return false;
  var existing = document.getElementById(ENGINE_SWITCHER_SECTION_ID);
  if (existing && existing.isConnected) return true;

  var anchor = findEngineSettingsAnchorSection();
  if (!anchor || !anchor.host || !anchor.afterNode) return false;

  var section = document.createElement('div');
  section.id = ENGINE_SWITCHER_SECTION_ID;
  section.className = 'space-y-2';
  section.setAttribute('data-agy', 'engine-switcher-section');

  var headerWrap = document.createElement('div');
  headerWrap.className = 'flex flex-col gap-1';
  var h3 = document.createElement('h3');
  h3.className = 'm-0 font-medium';
  h3.textContent = 'Engine';
  headerWrap.appendChild(h3);

  var card = document.createElement('div');
  card.className = 'agy-eng-card';
  var active = engineSwitcherState.activeEngine || 'antigravity';
  card.innerHTML = ''
    + '<div class="agy-eng-head">'
    + '  <div>'
    + '    <div class="agy-eng-title">Active Engine: ' + (active === 'opencode' ? 'OpenCode' : 'Antigravity') + '</div>'
    + '    <div class="agy-eng-desc">Switch between Antigravity (Google) and OpenCode engine. '
    + 'BYOK and Local AI Paragrav sync automatically to OpenCode.</div>'
    + '  </div>'
    + '  <span class="agy-eng-pill">' + (active === 'opencode' ? 'OpenCode' : 'Antigravity') + '</span>'
    + '</div>';

  var actions = document.createElement('div');
  actions.className = 'agy-eng-actions';
  var btn = document.createElement('button');
  btn.className = 'agy-eng-btn agy-eng-btn-primary';
  btn.textContent = 'Manage Engine';
  btn.addEventListener('click', function () {
    if (openEngineNativeSheet()) return;
    refreshEngineSwitcherCard().then(function () {
      renderEngineSwitcherModal();
    });
  });
  actions.appendChild(btn);
  card.appendChild(actions);

  section.appendChild(headerWrap);
  section.appendChild(card);
  anchor.host.insertBefore(section, anchor.afterNode.nextSibling);
  return true;
}

function installEngineSwitcherInjector() {
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('agy:native-sheet-closed', function (ev) {
      if (ev && ev.detail && ev.detail.sheetId === 'engine') {
        var sec = document.getElementById(ENGINE_SWITCHER_SECTION_ID);
        if (sec && sec.parentNode) sec.parentNode.removeChild(sec);
        injectEngineSwitcherSection();
      }
    });
  }

  function start() {
    if (!document.body) return;
    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('engine_switcher', injectEngineSwitcherSection, {
        debounceMs: 100,
        maxWaitMs: 500,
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
      }, 120);
    });
    injectEngineSwitcherSection();
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

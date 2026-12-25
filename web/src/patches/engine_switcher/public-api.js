/**
 * patches/engine_switcher/public-api.js - Register Engine Switcher lifecycle
 * hooks and expose window.__agEngineSwitcher for diagnostics & tests.
 */
'use strict';

if (typeof window !== 'undefined' && !window.__AG_ENGINE_SWITCHER_INSTALLED__) {
  window.__AG_ENGINE_SWITCHER_INSTALLED__ = true;
  window.__onAgOpenCodeEngineEvent = function (ev) {
    if (!ev || typeof ev !== 'object') return;
    if (typeof ev.activeEngine === 'string') engineSwitcherState.activeEngine = ev.activeEngine;
    if (typeof ev.installed === 'boolean') engineSwitcherState.installed = ev.installed;
    if (typeof ev.version === 'string') engineSwitcherState.version = ev.version;
    if (typeof ev.percent === 'number') engineSwitcherState.percent = ev.percent;
    if (typeof ev.state === 'string') engineSwitcherState.downloading = (ev.state === 'downloading' || ev.state === 'checking');
    if (typeof ev.message === 'string') engineSwitcherState.lastError = ev.message;
    var badge = document.getElementById(ENGINE_SWITCHER_SECTION_ID);
    if (badge && badge.parentNode) {
      badge.parentNode.removeChild(badge);
      injectEngineSwitcherSection();
    }
  };
  installEngineSwitcherInjector();
  window.__agEngineSwitcher = {
    installed: true,
    openModal: function () {
      if (openEngineNativeSheet()) return true;
      refreshEngineSwitcherCard().then(function () {
        renderEngineSwitcherModal();
      });
      return true;
    },
    closeModal: closeEngineSwitcherModal,
    refresh: refreshEngineSwitcherCard,
    switchEngine: performEngineSwitch,
    getState: function () { return engineSwitcherState; },
  };
}

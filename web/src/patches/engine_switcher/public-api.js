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
    if (typeof ev.incompatible === 'boolean') engineSwitcherState.incompatible = ev.incompatible;
    if (typeof ev.version === 'string') engineSwitcherState.version = ev.version;
    if (typeof ev.elfKind === 'string') engineSwitcherState.elfKind = ev.elfKind;
    if (typeof ev.percent === 'number') engineSwitcherState.percent = ev.percent;
    if (typeof ev.message === 'string') engineSwitcherState.message = ev.message;
    if (typeof ev.lastError === 'string') engineSwitcherState.lastError = ev.lastError;
    if (typeof ev.state === 'string') {
      engineSwitcherState.installState = ev.state;
      engineSwitcherState.downloading = (ev.state === 'downloading' || ev.state === 'checking' || ev.state === 'verifying');
      engineSwitcherState.statusTone = ev.state === 'error' ? 'err' : (ev.state === 'installed' ? 'ok' : '');
      if (engineSwitcherState.downloading) {
        if (typeof startEngineDownloadPolling === 'function') startEngineDownloadPolling();
      } else {
        if (typeof stopEngineDownloadPolling === 'function') stopEngineDownloadPolling();
      }
      if (ev.state === 'error' && !engineSwitcherState.lastError && typeof ev.message === 'string') {
        engineSwitcherState.lastError = ev.message;
      }
    }
    rerenderActiveEngineViews();
  };
  installEngineSwitcherInjector();
  window.__agEngineSwitcher = {
    installed: true,
    mountEmbedded: mountEngineEmbedded,
    openPane: showEngineSettingsPane,
    hidePane: hideEngineSettingsPane,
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

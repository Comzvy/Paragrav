/**
 * patches/app_updates/public-api.js - Install Auto-Updates UI patch, register
 * native Android push handler `window.__onAgAppUpdateState`, and expose
 * `window.__agAppUpdates` for diagnostics, Desktop App Menu integration, and tests.
 */
'use strict';

if (typeof window !== 'undefined' && !window.__AG_APP_UPDATES_INSTALLED__) {
  window.__AG_APP_UPDATES_INSTALLED__ = true;
  window.__onAgAppUpdateState = function (st) {
    applyLiveUpdateState(st, { allowAutoPopup: true });
  };
  installAppUpdatesInjector();
  window.__agAppUpdates = {
    installed: true,
    repoUrl: APP_UPDATES_REPO_URL,
    releasesUrl: APP_UPDATES_RELEASES_URL,
    isWindowsDesktopHost: isWindowsDesktopHost,
    isAndroidNativeUpdaterAvailable: isAndroidNativeUpdaterAvailable,
    getObtainiumConfig: getObtainiumAppConfig,
    getObtainiumExportJson: getObtainiumExportJson,
    getObtainiumDeepLink: getObtainiumDeepLink,
    getObtainiumRedirectUrl: getObtainiumRedirectUrl,
    openObtainium: function () {
      return openExternalSafely(getObtainiumRedirectUrl());
    },
    getState: function () {
      if (isWindowsDesktopHost()) return desktopUpdaterState;
      return getEffectiveUpdateState() || callAndroidUpdaterBridge('status');
    },
    checkUpdates: function (force) {
      if (isWindowsDesktopHost()) {
        return window.__agAppUpdates.checkDesktopUpdates();
      }
      var res = callAndroidUpdaterBridge('check', force !== false);
      if (res) applyLiveUpdateState(res, { allowAutoPopup: true });
      return Promise.resolve(res);
    },
    downloadUpdate: function () {
      return invokeUpdateAction('download');
    },
    cancelDownload: function () {
      return invokeUpdateAction('cancel');
    },
    installUpdate: function () {
      return invokeUpdateAction('install');
    },
    openModal: function (stateOverride) {
      return openAppUpdateModal(stateOverride);
    },
    closeModal: function () {
      closeAppUpdateModal();
    },
    renderMarkdownNotes: renderUpdateMarkdownNotes,
    checkDesktopUpdates: function () {
      if (!isWindowsDesktopHost()) {
        return Promise.resolve({ ok: false, lastError: 'Desktop updater only runs on Windows Desktop' });
      }
      var sec = document.getElementById(APP_UPDATES_SECTION_ID);
      var card = sec ? sec.querySelector('[data-agy="app-updates-card"]') : null;
      return runDesktopUpdaterAction(card, 'check', 'POST');
    },
    refreshCard: refreshAppUpdatesCard
  };
}

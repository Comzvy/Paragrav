/**
 * patches/app_updates/public-api.js - Install Auto-Updates UI patch and expose
 * `window.__agAppUpdates` for diagnostics, Desktop App Menu integration, and tests.
 */
'use strict';

if (typeof window !== 'undefined' && !window.__AG_APP_UPDATES_INSTALLED__) {
  window.__AG_APP_UPDATES_INSTALLED__ = true;
  installAppUpdatesInjector();
  window.__agAppUpdates = {
    installed: true,
    repoUrl: APP_UPDATES_REPO_URL,
    releasesUrl: APP_UPDATES_RELEASES_URL,
    isWindowsDesktopHost: isWindowsDesktopHost,
    getObtainiumConfig: getObtainiumAppConfig,
    getObtainiumExportJson: getObtainiumExportJson,
    getObtainiumDeepLink: getObtainiumDeepLink,
    getObtainiumRedirectUrl: getObtainiumRedirectUrl,
    openObtainium: function () {
      return openExternalSafely(getObtainiumRedirectUrl());
    },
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

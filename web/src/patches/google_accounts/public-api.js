/**
 * patches/google_accounts/public-api.js - Public window.__agGoogleAccounts facade.
 */
window.__agGoogleAccounts = {
  __installed: true,
  openModal: openGoogleAccountsModal,
  openFullScreen: function () {
    if (openFullScreenAccountMenu && openFullScreenAccountMenu()) return true;
    return openGoogleAccountsModal();
  },
  mountEmbedded: mountEmbeddedAccount,
  registerProvider: registerAccountProvider,
  listProviders: listAccountProviders,
  openCommandCodeModal: function () { return typeof openCommandCodeModal === 'function' ? openCommandCodeModal() : false; },
  openOpenCodeModal: function () { return typeof openOpenCodeModal === 'function' ? openOpenCodeModal() : false; },
  openXaiModal: function () { return typeof openXaiModal === 'function' ? openXaiModal() : false; },
  closeModal: closeGoogleAccountsModal,
  refresh: function (forceRefresh) { return refreshGoogleAccountsUi(forceRefresh !== false); },
  invalidateCache: invalidateAccountsCache,
  refreshLiveQuota: refreshLiveQuota,
  refreshAfterSwitch: refreshAfterSwitch,
  refreshCatalog: refreshCatalog,
  patchUserStatus: patchUserStatus,
  onUserStatus: onUserStatus,
  setQuotaFetcher: setQuotaFetcher,
  onQuotaSummary: onQuotaSummary
};

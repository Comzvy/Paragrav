/**
 * patches/google_accounts/public-api.js - Public window.__agGoogleAccounts facade.
 */
window.__agGoogleAccounts = {
  __installed: true,
  openModal: openGoogleAccountsModal,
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

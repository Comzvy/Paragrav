/**
 * patches/remote_desktop/public-api.js - Public API for Native Remote Desktop Workspace.
 */

window.__agRemoteDesktop = {
  openModal: function () { openRemoteModal(false); },
  openScanner: function () { openRemoteModal(true); },
  openByokSettings: function () { openRemoteModal(false, { focusByok: true }); },
  mountEmbedded: mountRemoteEmbedded,
  closeModal: closeRemoteModal,
  switchToLocal: switchToLocalWorkspace,
  connectDesktop: connectRemoteDesktop,
  disconnectDesktop: disconnectRemoteDesktop,
  getWorkspaceState: getWorkspaceState,
  getByokState: getRemoteByokState,
  fetchOnlineInstances: fetchOnlineDesktopInstances,
  parseQrPayload: parseRemoteQrPayload
};

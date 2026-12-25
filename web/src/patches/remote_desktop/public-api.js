/**
 * patches/remote_desktop/public-api.js - Public API for Native Remote Desktop Workspace.
 */

window.__agRemoteDesktop = {
  openModal: function () { openRemoteModal(false); },
  openScanner: function () { openRemoteModal(true); },
  closeScanner: closeFullscreenQrScanner,
  mountEmbedded: mountRemoteEmbedded,
  closeModal: closeRemoteModal,
  switchToLocal: switchToLocalWorkspace,
  connectDesktop: connectRemoteDesktop,
  disconnectDesktop: disconnectRemoteDesktop,
  getWorkspaceState: getWorkspaceState,
  fetchOnlineInstances: fetchOnlineDesktopInstances,
  parseQrPayload: parseRemoteQrPayload
};

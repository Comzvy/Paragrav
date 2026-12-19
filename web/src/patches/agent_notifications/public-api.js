/**
 * patches/agent_notifications/public-api.js - Entrypoint, global callbacks
 * invoked by MainActivity, and public probe API.
 */

installHostStateListeners();
installNotificationPolyfill();

window.__onAgNotificationClick = handleNativeClick;
window.__onAgNotificationPermissionResult = handleNativePermissionResult;

window.__agAgentNotifications = Object.freeze({
  __installed: true,
  hasNativeBridge: hasNativeBridge,
  isHostForeground: isHostForeground,
  setHostForeground: setHostForeground,
  isAgentFinishedNotification: isAgentFinishedNotification,
  shouldShowNotification: shouldShowNotification,
  shouldAllowForegroundNotification: shouldAllowForegroundNotification,
  registerNavigator: registerNavigator,
  clearForConversation: clearForConversation,
  handleNativeClick: handleNativeClick,
  handleNativePermissionResult: handleNativePermissionResult,
  probe: function () {
    return {
      installed: true,
      hasNativeBridge: hasNativeBridge(),
      polyfilled: state.installedNotificationPolyfill,
      hostForeground: state.hostForeground,
      activeCount: state.activeByTag.size,
      pendingClickCount: state.pendingClicks.length,
      hasNavigator: typeof state.navigatorFn === 'function',
      permission: hasNativeBridge() ? resolveNativePermission() : (typeof window.Notification !== 'undefined' ? window.Notification.permission : 'unsupported')
    };
  }
});

/**
 * core/public-api.js - expose window.__agBridgeCore.
 */
var api = {
  version: VERSION,
  config: CONFIG,
  endpoints: ENDPOINTS,
  endpoint: endpoint,
  setEndpoint: setEndpoint,
  baseOrigin: baseOrigin,
  syncCsrf: syncCsrf,
  parseEndpointSpec: parseEndpointSpec
};

window.__agBridgeCore = api;
window.__agBridge = {
  getToken: agCoreGetBridgeToken,
  getAndroid: agCoreGetAndroid
};
window.__agCopyText = agCoreCopyText;
window.__agModalA11y = {
  attach: attachModalA11y
};

try { console.log('[AGY bridge.core] ready (endpoints: ' + Object.keys(ENDPOINTS).length + ')'); } catch (e) {}

/**
 * patches/agent_notifications/config.js - Shared state, token access, and
 * native Android notification bridge detection.
 *
 * First fragment of patches/agent_notifications.js: owns the guard and scope.
 */
'use strict';

if (window.__agAgentNotifications && window.__agAgentNotifications.__installed) {
  return;
}

var MAX_PENDING_CLICKS = 8;
var PERMISSION_TIMEOUT_MS = 60000;

function getBridgeToken() {
  try {
    if (window.__agBridge && typeof window.__agBridge.getToken === 'function') {
      return window.__agBridge.getToken();
    }
    return typeof window.__AG_NATIVE_BRIDGE_TOKEN__ === 'string'
      ? window.__AG_NATIVE_BRIDGE_TOKEN__
      : '';
  } catch (_) {
    return '';
  }
}

function getNativeBridge() {
  try {
    var bridge = window.Android;
    if (bridge && typeof bridge.showAgentNotification === 'function') {
      return bridge;
    }
  } catch (_) {}
  return null;
}

function hasNativeBridge() {
  return !!getNativeBridge();
}

function isAgentFinishedNotification(tag, body) {
  try {
    if (typeof tag === 'string') {
      var cleanTag = tag.trim().toLowerCase();
      if (cleanTag === 'agent-finished'
          || cleanTag.indexOf('agent-finished-') === 0
          || cleanTag.indexOf('agy_agent:agent-finished-') === 0) {
        return true;
      }
    }
    if (typeof body === 'string') {
      var cleanBody = body.trim().toLowerCase();
      if (cleanBody === 'agent finished'
          || cleanBody.indexOf('agent finished:') === 0) {
        return true;
      }
    }
  } catch (_) {}
  return false;
}

function extractCascadeId(tag, options) {
  try {
    if (options && typeof options === 'object') {
      if (options.data && typeof options.data === 'object'
          && typeof options.data.cascadeId === 'string'
          && options.data.cascadeId.trim()) {
        return options.data.cascadeId.trim();
      }
      if (typeof options.cascadeId === 'string' && options.cascadeId.trim()) {
        return options.cascadeId.trim();
      }
    }
    if (typeof tag === 'string') {
      var m = /^agent-finished-(.+)-(\d+)$/.exec(tag.trim());
      if (m && m[1]) {
        return m[1].trim();
      }
    }
  } catch (_) {}
  return '';
}

var state = {
  hostForeground: typeof window.__AG_HOST_FOREGROUND__ === 'boolean'
    ? window.__AG_HOST_FOREGROUND__
    : (typeof document === 'undefined' ? true : document.visibilityState !== 'hidden'),
  activeByTag: new Map(),
  tagsByCascadeId: new Map(),
  navigatorFn: null,
  pendingClicks: [],
  permissionResolvers: [],
  permissionDeniedThisSession: false,
  tagSeq: 0,
  installedNotificationPolyfill: false
};

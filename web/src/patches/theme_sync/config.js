/**
 * patches/theme_sync/config.js - host theme, state and guard.
 *
 * First fragment: if the patch already installed, exit the whole IIFE.
 */
'use strict';

if (window.__agThemeSync && window.__agThemeSync.__installed) {
  return;
}

var doc = window.document;

function getHostTheme() {
  var t = 'system';
  try {
    var params = new URLSearchParams(window.location.search);
    t = params.get('hostTheme') || window.__AG_HOST_THEME__ || 'system';
  } catch (e) {
    t = window.__AG_HOST_THEME__ || 'system';
  }
  return (t === 'light' || t === 'dark') ? t : 'system';
}

var hostTheme = getHostTheme();

var state = {
  installed: false,
  last: null,
  lastDom: null,
  applyingDomTheme: false,
  notifications: 0,
  observer: null,
  storageBound: false,
  hasAndroid: false,
  systemSettleUntil: 0,
  systemSettleTimer: 0
};

/**
 * core/helpers.js - Shared bridge token lookup and clipboard copy helpers.
 *
 * Exposed on window.__agBridge and window.__agCopyText via core/public-api.js.
 * Patch bundles keep lightweight standalone fallbacks so isolated unit tests
 * that do not load bridge.core.js continue to pass.
 */

function agCoreGetBridgeToken() {
  try {
    return (typeof global !== 'undefined' && typeof global.__AG_NATIVE_BRIDGE_TOKEN__ === 'string')
      ? global.__AG_NATIVE_BRIDGE_TOKEN__
      : '';
  } catch (e) {
    return '';
  }
}

function agCoreGetAndroid() {
  try {
    if (typeof global === 'undefined') return null;
    return global.Android || global.AndroidBridge || null;
  } catch (e) {
    return null;
  }
}

function agCoreFallbackExecCopy(str) {
  var ta = null;
  try {
    var doc = global && global.document;
    if (!doc || !doc.body || typeof doc.createElement !== 'function') return false;
    ta = doc.createElement('textarea');
    ta.value = str;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    ta.style.top = '0';
    ta.style.opacity = '0';
    doc.body.appendChild(ta);
    if (typeof ta.focus === 'function') ta.focus();
    if (typeof ta.select === 'function') ta.select();
    if (typeof ta.setSelectionRange === 'function') {
      ta.setSelectionRange(0, str.length);
    }
    return Boolean(typeof doc.execCommand === 'function' && doc.execCommand('copy'));
  } catch (e) {
    return false;
  } finally {
    try {
      if (ta && ta.parentNode) ta.parentNode.removeChild(ta);
    } catch (e) {}
  }
}

function agCoreCopyText(text) {
  var str = text == null ? '' : String(text);
  if (!str) return Promise.resolve(false);
  try {
    var a = agCoreGetAndroid();
    var tok = agCoreGetBridgeToken();
    if (a && typeof a.copyToClipboard === 'function') {
      var nativeOk = Boolean(a.copyToClipboard(tok, str));
      if (nativeOk) return Promise.resolve(true);
    }
  } catch (e) {}
  try {
    var nav = global && global.navigator;
    if (nav && nav.clipboard && typeof nav.clipboard.writeText === 'function') {
      return nav.clipboard.writeText(str).then(
        function () { return true; },
        function () { return agCoreFallbackExecCopy(str); }
      );
    }
  } catch (e) {}
  return Promise.resolve(agCoreFallbackExecCopy(str));
}

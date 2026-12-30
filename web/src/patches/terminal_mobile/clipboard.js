/**
 * patches/terminal_mobile/clipboard.js - Reliable clipboard read/write with
 * token-gated AndroidBridge priority and Web Clipboard / execCommand fallback.
 */

function fallbackExecCommandCopy(text) {
  try {
    if (!document || !document.body) return false;
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    ta.style.top = '0';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    if (typeof ta.setSelectionRange === 'function') {
      ta.setSelectionRange(0, text.length);
    }
    var ok = false;
    try {
      ok = Boolean(document.execCommand && document.execCommand('copy'));
    } catch (_) {
      ok = false;
    }
    ta.remove();
    return ok;
  } catch (_) {
    return false;
  }
}

function copyText(text, opts) {
  var o = opts || {};
  var str = typeof text === 'string' ? text : '';
  if (!str) {
    return Promise.resolve(false);
  }

  function finish(ok) {
    if (ok && !o.silent) {
      triggerTermHaptic('tap');
      showTermToast(o.message || 'Copied to clipboard');
    }
    return ok;
  }

  if (typeof window !== 'undefined' && typeof window.__agCopyText === 'function') {
    return window.__agCopyText(str).then(finish);
  }

  try {
    var a = getAndroid();
    if (a && typeof a.copyToClipboard === 'function') {
      var nativeOk = Boolean(a.copyToClipboard(getBridgeToken(), str));
      if (nativeOk) {
        return Promise.resolve(finish(true));
      }
    }
  } catch (_) {}

  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    return navigator.clipboard.writeText(str).then(function () {
      return finish(true);
    }).catch(function () {
      return finish(fallbackExecCommandCopy(str));
    });
  }

  return Promise.resolve(finish(fallbackExecCommandCopy(str)));
}

function readClipboardText() {
  try {
    var a = getAndroid();
    if (a && typeof a.readClipboard === 'function') {
      var val = a.readClipboard(getBridgeToken());
      if (typeof val === 'string') {
        return Promise.resolve(val);
      }
    }
  } catch (_) {}

  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.readText === 'function') {
    return navigator.clipboard.readText().catch(function () {
      return '';
    });
  }

  return Promise.resolve('');
}

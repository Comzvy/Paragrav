/**
 * patches/terminal_mobile/config.js - Constants, VT100/ANSI key sequence
 * mapping, container validation, and mobile/touch environment helpers.
 */
if (window.__AG_TERMINAL_MOBILE_INSTALLED__) return;
window.__AG_TERMINAL_MOBILE_INSTALLED__ = true;

var TERM_STYLE_ID = 'agy-terminal-mobile-styles';
var COLLAPSE_STORAGE_KEY = 'agy_terminal_toolbar_collapsed_v1';
var MIN_CONTAINER_WIDTH_PX = 80;
var MIN_CONTAINER_HEIGHT_PX = 32;
var MIN_TERMINAL_COLS = 10;
var MIN_TERMINAL_ROWS = 2;

var toolbarEnabledOverride = null;

function getAndroid() {
  return window.Android || window.AndroidBridge || null;
}

function getBridgeToken() {
  if (typeof window !== 'undefined' && window.__agBridge && typeof window.__agBridge.getToken === 'function') {
    return window.__agBridge.getToken();
  }
  return (typeof window !== 'undefined' && window.__AG_NATIVE_BRIDGE_TOKEN__) || '';
}

function isWindowsDesktopHost() {
  try {
    if (window.__AG_DESKTOP_PLATFORM__ === 'windows') return true;
    if (document.documentElement && document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows') {
      return true;
    }
  } catch (_) {}
  return false;
}

function triggerTermHaptic(type) {
  if (isWindowsDesktopHost()) return;
  try {
    var a = getAndroid();
    if (a && typeof a.performHapticFeedback === 'function') {
      a.performHapticFeedback(getBridgeToken(), type || 'tap');
    }
  } catch (_) {}
}

var toastTimer = null;
function showTermToast(message) {
  var msg = String(message || '').trim();
  if (!msg) return;
  try {
    var a = getAndroid();
    if (a && typeof a.showToast === 'function') {
      a.showToast(getBridgeToken(), msg);
      return;
    }
  } catch (_) {}
  try {
    if (!document || !document.body) return;
    var el = document.querySelector('.agy-term-toast');
    if (!el) {
      el = document.createElement('div');
      el.className = 'agy-term-toast';
      el.setAttribute('role', 'status');
      el.setAttribute('aria-live', 'polite');
      document.body.appendChild(el);
    }
    el.textContent = msg;
    el.classList.add('visible');
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      try { el.classList.remove('visible'); } catch (_) {}
    }, 1800);
  } catch (_) {}
}

function shouldShowMobileToolbar() {
  if (toolbarEnabledOverride !== null) {
    return Boolean(toolbarEnabledOverride);
  }
  if (isWindowsDesktopHost()) return false;
  if (getAndroid()) return true;
  try {
    if (typeof navigator !== 'undefined' && navigator.maxTouchPoints > 0) return true;
  } catch (_) {}
  try {
    if ('ontouchstart' in window) return true;
  } catch (_) {}
  try {
    if (window.innerWidth > 0 && window.innerWidth <= 900) return true;
  } catch (_) {}
  return false;
}

function isValidResizeContainer(el) {
  if (!el || !el.isConnected) return false;
  try {
    var rect = typeof el.getBoundingClientRect === 'function' ? el.getBoundingClientRect() : null;
    if (!rect || rect.width < MIN_CONTAINER_WIDTH_PX || rect.height < MIN_CONTAINER_HEIGHT_PX) {
      return false;
    }
    if (typeof window.getComputedStyle === 'function') {
      var cs = window.getComputedStyle(el);
      if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) {
        return false;
      }
    }
    return true;
  } catch (_) {
    return false;
  }
}

function readToolbarCollapsedPref() {
  try {
    return Boolean(window.localStorage && window.localStorage.getItem(COLLAPSE_STORAGE_KEY) === 'true');
  } catch (_) {
    return false;
  }
}

function writeToolbarCollapsedPref(collapsed) {
  try {
    if (window.localStorage) {
      window.localStorage.setItem(COLLAPSE_STORAGE_KEY, collapsed ? 'true' : 'false');
    }
  } catch (_) {}
}

/**
 * Maps a printable character (e.g. 'c', 'C', '[', '/') to its ASCII control byte
 * when sticky Ctrl is active. Returns null for non-mappable characters.
 */
function mapCtrlChar(ch) {
  if (typeof ch !== 'string' || ch.length === 0) return null;
  var c = ch.charAt(0);
  var code = c.charCodeAt(0);
  if (code >= 65 && code <= 90) {
    return String.fromCharCode(code - 64);
  }
  if (code >= 97 && code <= 122) {
    return String.fromCharCode(code - 96);
  }
  switch (c) {
    case '@':
    case ' ':
    case '2':
      return '\x00';
    case '[':
    case '3':
      return '\x1b';
    case '\\':
    case '4':
      return '\x1c';
    case ']':
    case '5':
      return '\x1d';
    case '^':
    case '6':
      return '\x1e';
    case '_':
    case '7':
    case '/':
      return '\x1f';
    case '?':
    case '8':
      return '\x7f';
    default:
      return null;
  }
}

/**
 * Returns the VT100/ANSI escape sequence for a toolbar key id.
 * Respects DECCKM applicationCursorKeysMode (e.g. vim, less, htop, gh) and Ctrl modifier.
 */
function getKeySequence(keyId, opts) {
  var o = opts || {};
  var app = Boolean(o.appCursorKeys);
  var ctrl = Boolean(o.ctrlActive);

  switch (keyId) {
    case 'esc': return '\x1b';
    case 'tab': return '\t';
    case 'ctrl_c': return '\x03';
    case 'ctrl_d': return '\x04';
    case 'ctrl_l': return '\x0c';
    case 'ctrl_z': return '\x1a';
    case 'up': return ctrl ? '\x1b[1;5A' : (app ? '\x1bOA' : '\x1b[A');
    case 'down': return ctrl ? '\x1b[1;5B' : (app ? '\x1bOB' : '\x1b[B');
    case 'right': return ctrl ? '\x1b[1;5C' : (app ? '\x1bOC' : '\x1b[C');
    case 'left': return ctrl ? '\x1b[1;5D' : (app ? '\x1bOD' : '\x1b[D');
    case 'home': return ctrl ? '\x1b[1;5H' : (app ? '\x1bOH' : '\x1b[H');
    case 'end': return ctrl ? '\x1b[1;5F' : (app ? '\x1bOF' : '\x1b[F');
    case 'pgup': return '\x1b[5~';
    case 'pgdn': return '\x1b[6~';
    case 'enter': return '\r';
    case 'slash': return ctrl ? '\x1f' : '/';
    case 'dash': return '-';
    case 'pipe': return '|';
    case 'tilde': return '~';
    case 'bs': return '\x7f';
    default: return null;
  }
}

var TOOLBAR_ROW_PRIMARY = [
  { id: 'esc', label: 'Esc', title: 'Escape' },
  { id: 'tab', label: 'Tab', title: 'Tab completion' },
  { id: 'ctrl', label: 'Ctrl', title: 'Sticky Ctrl modifier (tap once for next key)', modifier: true },
  { id: 'ctrl_c', label: '^C', title: 'Ctrl+C (Interrupt)', kind: 'danger' },
  { id: 'up', label: '\u25B2', title: 'Up Arrow', kind: 'arrow', repeat: true },
  { id: 'down', label: '\u25BC', title: 'Down Arrow', kind: 'arrow', repeat: true },
  { id: 'left', label: '\u25C0', title: 'Left Arrow', kind: 'arrow', repeat: true },
  { id: 'right', label: '\u25B6', title: 'Right Arrow', kind: 'arrow', repeat: true },
  { id: 'ctrl_d', label: '^D', title: 'Ctrl+D (EOF / Exit)' },
  { id: 'ctrl_l', label: '^L', title: 'Ctrl+L (Clear screen)' },
  { id: 'ctrl_z', label: '^Z', title: 'Ctrl+Z (Suspend)' },
  { id: 'home', label: 'Home', title: 'Home (Line start)' },
  { id: 'end', label: 'End', title: 'End (Line end)' },
  { id: 'pgup', label: 'PgUp', title: 'Page Up', repeat: true },
  { id: 'pgdn', label: 'PgDn', title: 'Page Down', repeat: true }
];

var TOOLBAR_ROW_SYMBOLS = [
  { id: 'slash', label: '/', title: 'Forward slash /', kind: 'sym' },
  { id: 'dash', label: '-', title: 'Hyphen / flag -', kind: 'sym' },
  { id: 'pipe', label: '|', title: 'Pipe |', kind: 'sym' },
  { id: 'tilde', label: '~', title: 'Home tilde ~', kind: 'sym' },
  { id: 'enter', label: '\u21B5', title: 'Enter / Return', kind: 'sym' }
];

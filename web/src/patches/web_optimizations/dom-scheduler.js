/**
 * patches/web_optimizations/dom-scheduler.js - Single shared, context-aware
 * MutationObserver scheduler (`window.__agDomScheduler`) for all UI injector patches.
 *
 * Replaces per-patch document.body MutationObservers so active chat token streaming
 * triggers ZERO Settings/Welcome/Customizations/Remote/Model-Picker DOM scans, while
 * non-chat UI transitions wake only the matching subscribers with trailing debounce.
 */

var CHAT_STREAM_TESTIDS = {
  'agent-response': 1,
  'agent-message-bubble': 1,
  'user-message': 1,
  'voice-user-message': 1,
  'voice-agent-message': 1,
  'voice-chat-marker': 1,
  'ephemeral-tool-status': 1,
  'browser-subagent-steps': 1,
  'browser-subagent-step': 1,
  'browser-subagent-step-media': 1,
  'browser-subagent-thinking': 1,
  'chat-container': 1,
  'chat-messages': 1,
  'message-list': 1,
  'chat-message': 1,
  'assistant-message': 1,
  'conversation-list-sidebar': 1,
  'conversation-navigator': 1,
  'bottom-terminal-panel': 1,
  'feed-card-body': 1,
  'chat-composer-attachments': 1
};

var OWN_INJECTED_IDS = {
  'agy-google-accounts-banner': 1,
  'agy-remote-status-overlay': 1,
  'agy-ai-models-modal': 1,
  'agy-google-accounts-modal': 1,
  'agy-catalogue-modal': 1,
  'agy-remote-modal': 1,
  'agy-plugin-layout-styles': 1,
  'agy-media-zoom-styles': 1,
  'agy-media-zoom-overlay': 1,
  'agy-terminal-mobile-styles': 1,
  'agy-context-indicator-styles': 1,
  'agy-gemini-tokens': 1,
  'agy-gemini-surfaces': 1,
  'agy-gemini-composer': 1,
  'agy-gemini-drawer': 1,
  'agy-gemini-sheets': 1,
  'agy-gemini-aura': 1,
  'agy-gemini-halftone-wave': 1,
  'agy-haptics-setting-section': 1,
  'agy-win-controls': 1,
  'agy-desktop-statusbar': 1,
  'agy-app-menu': 1,
  'agy-shortcuts-backdrop': 1,
  'agy-desktop-ergonomics-styles': 1,
  'agy-desktop-toast': 1,
  'agy-engine-switcher-styles': 1,
  'agy-engine-settings-pane': 1,
  'agy-engine-switcher-modal-backdrop': 1,
  'agy-app-updates-section': 1,
  'agy-app-updates-styles': 1,
  'agy-app-updates-inline-styles': 1,
  'agy-app-updates-modal-backdrop': 1,
  'agy-ambient-glass-styles': 1,
  'agy-ambient-glass-bg': 1,
  'agy-ambient-settings-card': 1,
  'agy-perf-settings-section': 1,
  'agy-hm-style': 1,
  'agy-voice-hud': 1,
  'agy-voice-hud-styles': 1,
  'agy-first-run-styles': 1,
  'agy-first-run-key-card': 1,
  'agy-first-run-turbo-card': 1
};

var UPSTREAM_DECORATOR_CLASSES = {
  'agy-mz-enhanced': 1,
  'agy-mz-viewport-enhanced': 1,
  'agy-mz-footer-slot': 1,
  'agy-mz-upstream-zoom-hidden': 1,
  'agy-mz-can-pan': 1,
  'agy-mz-dragging': 1,
  'agy-mz-interacting': 1,
  'agy-mz-animating': 1,
  'agy-term-host': 1,
  'agy-term-viewport-wrap': 1,
  'agy-touch-pressed': 1,
  'agy-touch-drag-canceled': 1,
  'agy-drawer-dragging': 1,
  'agy-sheet-dragging': 1,
  'agy-gem-home-active': 1,
  'agy-gem-composer-focused': 1,
  'agy-gem-composer-multiline': 1,
  'agy-gem-composer-has-text': 1,
  'agy-gem-composer-generating': 1,
  'agy-gem-composer-can-send': 1,
  'agy-gem-drawer-open': 1,
  'agy-gem-drawer-pushing': 1,
  'agy-gem-drawer-animating': 1,
  'agy-gem-settings-open': 1,
  'agy-gem-settings-card': 1,
  'agy-gem-settings-shell': 1,
  'agy-gem-settings-pane': 1,
  'agy-gem-settings-header': 1,
  'agy-gem-settings-menu-btn': 1,
  'agy-gem-settings-modal-close': 1,
  'agy-gem-settings-backdrop': 1,
  'agy-gem-settings-drawer': 1,
  'agy-gem-settings-drawer-open': 1,
  'agy-gem-settings-drawer-pushing': 1,
  'agy-gem-settings-drawer-animating': 1,
  'agy-gem-settings-drawer-closing': 1,
  'agy-gem-right-host': 1,
  'agy-gem-right-main': 1,
  'agy-gem-right-backdrop': 1,
  'agy-gem-right-drawer': 1,
  'agy-gem-right-open': 1,
  'agy-gem-right-pushing': 1,
  'agy-gem-right-animating': 1,
  'agy-gem-strip-empty': 1,
  'agy-gem-popover-card': 1,
  'agy-gem-task-aura': 1,
  'agy-gem-wave-active': 1,
  'agy-gem-hdr-pill-left': 1,
  'agy-gem-hdr-pill-right': 1,
  'agy-gem-hdr-toolbar-joined': 1
};

var OWN_INJECTED_ATTRS = [
  'data-agy-catalogue-card',
  'data-agy-catalogue-nav',
  'data-agy-ai-models-card',
  'data-agy-ai-login-btn',
  'data-agy-google-accounts-card',
  'data-agy-google-accounts-login-btn',
  'data-agy-remote-nav',
  'data-agy-remote-card',
  'data-agy-remote-nav-dot',
  'data-agy-remote-nav-byok',
  'data-agy-haptics-setting',
  'data-agy',
  'data-agy-gemini',
  'data-agy-aura',
  'data-agy-desktop-native',
  'data-agy-model-icon-kind'
];

var UPSTREAM_DECORATOR_ATTRS = {
  'data-agy-drawer-settled': 1,
  'data-agy-drawer-reveal': 1,
  'data-agy-swipe-managed': 1,
  'data-agy-swipe-backdrop': 1,
  'data-agy-swipe-entering': 1,
  'data-agy-swipe-scrim-transition': 1,
  'data-agy-swipe-active': 1,
  'data-agy-sheet-dragging': 1,
  'data-agy-empty-icon-slot': 1
};

var IGNORED_TAGS = {
  STYLE: 1,
  SCRIPT: 1,
  LINK: 1,
  META: 1,
  SVG: 1,
  PATH: 1,
  CANVAS: 1,
  IFRAME: 1,
  BR: 1,
  HR: 1,
  IMG: 1
};

var STREAMING_CHUNK_TAGS = {
  SPAN: 1,
  P: 1,
  CODE: 1,
  PRE: 1,
  EM: 1,
  STRONG: 1,
  B: 1,
  I: 1,
  U: 1,
  S: 1,
  DEL: 1,
  LI: 1,
  UL: 1,
  OL: 1,
  BLOCKQUOTE: 1,
  H3: 1,
  H4: 1,
  H5: 1,
  H6: 1,
  TABLE: 1,
  THEAD: 1,
  TBODY: 1,
  TR: 1,
  TD: 1,
  TH: 1,
  BR: 1,
  HR: 1,
  SVG: 1,
  PATH: 1
};

var SEL_MODEL_PICKER = '[data-testid="model-selector-panel"], [data-testid="model-selector-effort-group"], [data-testid="model-selector-effort-group-row"], [data-testid="model-selector-orchestrator"], [data-testid="orchestrator-picker-row"]';
var SEL_MEDIA_VIEWER = '[data-testid="media-modal"], [data-testid="zoomable-media-viewport"], [data-testid="image-file-viewer"]';
var SEL_SETTINGS_EXPLICIT = '[data-testid="settings-sidebar"], [data-testid="settings-menu-drawer"], [data-testid="settings-nav-item-Models"], [data-testid="settings-nav-item-Appearance"], [data-testid="settings-nav-item-General"], [data-testid="settings-nav-item-Engine"], [data-testid="settings-nav-item-App"], [data-testid="settings-nav-item-Credentials"], [data-testid="settings-nav-item-Environments"], [data-testid="settings-nav-item-Customizations"], [data-testid="settings-nav-item-Catalogue"], [data-testid="settings-nav-item-Voice"], [data-testid="settings-nav-item-Permissions"], [data-testid="settings-nav-item-Remote"], #remote-control, #includeJetskiDefaultCustomizations';
var SEL_SETTINGS_FASTPATH = '.settings-modal-container, [data-testid="settings-menu-drawer"], [data-testid="settings-sidebar"], [data-testid="settings-main-scroller"]';
var SEL_SETTINGS_COLS = '[class*="flex-col"][class*="max-w-2xl"], [class*="flex-col"][class*="gap-8"]';
var SEL_CUSTOMIZATIONS_EXPLICIT = '[data-testid="plugins-tabs"], [data-testid="customizations-installed"], [data-testid="customizations-marketplace"], [data-testid="workspace-customizations-view"], [data-testid="customization-card"], [data-testid="plugin-updates-popover"], [data-testid="plugin-source-caution-modal"], #includeJetskiDefaultCustomizations, #plugin-detail-tabpanel, section[aria-label="Accounts"], section[aria-label="Connections"], [data-testid="plugin-connection-cloud"]';
var SEL_CUSTOMIZATIONS_COLS = '[class*="space-y-6"], [class*="max-w-4xl"], h1';
var SEL_AUTH_EXPLICIT = '.entrance-auth-panel, [data-testid="feature-banner"], [data-testid="composer-connector-sign-in"]';
var SEL_REMOTE_EXPLICIT = '[data-testid="instance-selector-trigger"], [data-testid="conversation-list-sidebar"], #remote-control, [data-testid="settings-nav-item-Credentials"], [data-testid="settings-nav-item-Environments"], [data-testid="settings-nav-item-App"], [data-testid="settings-nav-item-Appearance"], [data-testid="settings-nav-item-General"], [data-testid="settings-nav-item-Remote"]';
var SEL_GEMINI_UI = '.agy-home, [data-testid="home-greeting"], .agy-shell, .agy-sheet, [data-testid="sidebar-popover-backdrop"], [data-testid="side-panel-popover"], [data-testid="side-panel-popover-backdrop"], [data-testid="side-panel-popover-content"], [data-side-panel-strip], [data-testid="side-panel-new-tab-view"], .settings-modal-container, [data-testid="settings-main-scroller"], [data-testid="settings-sidebar"], [data-testid="settings-menu-drawer"], [data-testid="settings-menu-backdrop"], [data-testid="open-settings-menu-btn"], [data-bottom-sheet-popup], [data-popover-popup], [data-testid="model-selector-panel"], [data-testid="orchestrator-picker-row"], [data-testid="permissions-menu"], .agy-composer-footer, .agy-takeover-card, [data-testid="pane-titlebar-toolbar"], [data-testid="input-cancel-button"], [data-testid="send-button"], [data-testid="voice-live-pill"]';

function getElemAttr(el, name) {
  if (!el) return null;
  if (typeof el.getAttribute === 'function') {
    try { return el.getAttribute(name); } catch (_) { return null; }
  }
  return el.attributes && el.attributes[name] != null ? String(el.attributes[name]) : null;
}

function hasElemAttr(el, name) {
  if (!el) return false;
  if (typeof el.hasAttribute === 'function') {
    try { return el.hasAttribute(name); } catch (_) { return false; }
  }
  return getElemAttr(el, name) !== null;
}

function getElemClassStr(el) {
  if (!el) return '';
  return typeof el.className === 'string' ? el.className : '';
}

function hasClassToken(cls, token) {
  if (!cls) return false;
  var idx = cls.indexOf(token);
  if (idx === -1) return false;
  var beforeOk = idx === 0 || cls.charCodeAt(idx - 1) <= 32;
  var end = idx + token.length;
  var afterOk = end === cls.length || cls.charCodeAt(end) <= 32;
  return beforeOk && afterOk;
}

function getParentElem(node) {
  if (!node) return null;
  if (node.parentElement) return node.parentElement;
  var p = node.parentNode;
  return (p && p.nodeType === 1) ? p : null;
}

function hasElementChildren(el) {
  if (!el) return false;
  if (typeof el.childElementCount === 'number') return el.childElementCount > 0;
  return Boolean(el.children && el.children.length > 0);
}

function isModelPickerElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var tid = getElemAttr(el, 'data-testid');
  if (tid === 'model-selector-panel' ||
      tid === 'model-selector-effort-group' ||
      tid === 'model-selector-effort-group-row' ||
      tid === 'model-selector-orchestrator') {
    return true;
  }
  return tid === 'orchestrator-picker-row' && hasElemAttr(el, 'data-model-base');
}

function isMediaViewerElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var tid = getElemAttr(el, 'data-testid');
  return tid === 'media-modal' ||
         tid === 'zoomable-media-viewport' ||
         tid === 'image-file-viewer' ||
         tid === 'media-modal-stage' ||
         tid === 'media-viewport-stage';
}

function isGeminiUiElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var tid = getElemAttr(el, 'data-testid');
  if (tid === 'home-greeting' ||
      tid === 'sidebar-popover-backdrop' ||
      tid === 'side-panel-popover' ||
      tid === 'side-panel-popover-backdrop' ||
      tid === 'side-panel-popover-content' ||
      tid === 'side-panel-new-tab-view' ||
      tid === 'side-panel-tab-strip-scroller' ||
      tid === 'settings-main-scroller' ||
      tid === 'settings-sidebar' ||
      tid === 'settings-menu-drawer' ||
      tid === 'settings-menu-backdrop' ||
      tid === 'open-settings-menu-btn' ||
      tid === 'model-selector-panel' ||
      tid === 'permissions-menu' ||
      tid === 'pane-titlebar-toolbar' ||
      tid === 'input-cancel-button' ||
      tid === 'send-button' ||
      tid === 'send-button-loading' ||
      tid === 'send-button-pending' ||
      tid === 'voice-live-pill' ||
      tid === 'toggle-overview-panel' ||
      tid === 'more-actions-overflow') {
    return true;
  }
  if (hasElemAttr(el, 'data-bottom-sheet-popup') ||
      hasElemAttr(el, 'data-popover-popup') ||
      hasElemAttr(el, 'data-side-panel-strip') ||
      hasElemAttr(el, 'data-split-overlaid') ||
      hasElemAttr(el, 'data-side-panel-open')) {
    return true;
  }
  var cls = getElemClassStr(el);
  if (cls && (
    hasClassToken(cls, 'agy-home') ||
    hasClassToken(cls, 'agy-shell') ||
    hasClassToken(cls, 'agy-sheet') ||
    hasClassToken(cls, 'agy-composer-footer') ||
    hasClassToken(cls, 'agy-takeover-card') ||
    hasClassToken(cls, 'settings-modal-container')
  )) {
    return true;
  }
  var prev = el.previousElementSibling;
  if (prev && getElemAttr(prev, 'data-testid') === 'sidebar-popover-backdrop') {
    return true;
  }
  return false;
}

function isOwnSingleElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var tagUpper = (el.tagName || '').toUpperCase();
  if (tagUpper === 'BODY' || tagUpper === 'HTML' || el.id === 'root') return false;
  if (el.id && OWN_INJECTED_IDS[el.id]) return true;
  var cls = getElemClassStr(el);
  if (cls && (hasClassToken(cls, 'agy-shell') || hasClassToken(cls, 'agy-sheet'))) {
    return false;
  }
  for (var i = 0; i < OWN_INJECTED_ATTRS.length; i++) {
    if (hasElemAttr(el, OWN_INJECTED_ATTRS[i])) return true;
  }
  if (isMediaViewerElement(el)) return false;
  if (cls && cls.indexOf('agy-') !== -1) {
    var tokens = cls.split(/\s+/);
    for (var t = 0; t < tokens.length; t++) {
      var tok = tokens[t];
      if (!tok || UPSTREAM_DECORATOR_CLASSES[tok]) continue;
      if (
        tok.indexOf('agy-ai-') === 0 ||
        tok.indexOf('agy-ga-') === 0 ||
        tok.indexOf('agy-cat-') === 0 ||
        tok.indexOf('agy-remote-') === 0 ||
        tok.indexOf('agy-picker-') === 0 ||
        tok.indexOf('agy-mz-') === 0 ||
        tok.indexOf('agy-term-') === 0 ||
        tok.indexOf('agy-ctx-') === 0 ||
        tok.indexOf('agy-gem-') === 0 ||
        tok.indexOf('agy-eng-') === 0 ||
        tok.indexOf('agy-upd-') === 0 ||
        tok.indexOf('agy-amb-') === 0 ||
        tok.indexOf('agy-ambient-') === 0 ||
        tok.indexOf('agy-hm-') === 0 ||
        tok.indexOf('agy-voice-') === 0
      ) {
        return true;
      }
    }
  }
  return false;
}

function isOrContainsMediaViewer(el) {
  if (!el || el.nodeType !== 1) return false;
  if (isOwnSingleElement(el)) return false;
  if (isMediaViewerElement(el)) return true;
  return hasElementChildren(el) && Boolean(safeQuerySelector(el, SEL_MEDIA_VIEWER));
}

function isSettingsFastPathElement(el) {
  if (!el || el.nodeType !== 1) return false;
  if (isOwnSingleElement(el)) return false;
  var tid = getElemAttr(el, 'data-testid') || '';
  if (tid === 'settings-sidebar' ||
      tid === 'settings-menu-drawer' ||
      tid === 'settings-menu-backdrop' ||
      tid === 'settings-main-scroller') {
    return true;
  }
  var cls = getElemClassStr(el);
  if (cls && (
    hasClassToken(cls, 'settings-modal-container') ||
    hasClassToken(cls, 'agy-gem-settings-drawer') ||
    (hasClassToken(cls, 'surface-opaque') && hasClassToken(cls, 'z-50') && hasClassToken(cls, 'bg-sidebar'))
  )) {
    return true;
  }
  return false;
}

function isOrContainsSettingsFastPath(el) {
  if (!el || el.nodeType !== 1) return false;
  if (isOwnSingleElement(el)) return false;
  if (isSettingsFastPathElement(el)) return true;
  return hasElementChildren(el) && Boolean(safeQuerySelector(el, SEL_SETTINGS_FASTPATH));
}

function isOrContainsGeminiUi(el) {
  if (!el || el.nodeType !== 1) return false;
  if (isOwnSingleElement(el)) return false;
  if (isGeminiUiElement(el)) return true;
  return hasElementChildren(el) && Boolean(safeQuerySelector(el, SEL_GEMINI_UI));
}

function isOwnInjectedNode(node) {
  var cur = (node && node.nodeType === 1) ? node : getParentElem(node);
  while (cur) {
    if (isOwnSingleElement(cur)) return true;
    cur = getParentElem(cur);
  }
  return false;
}

function isStrictStreamingElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var tid = getElemAttr(el, 'data-testid');
  if (tid && CHAT_STREAM_TESTIDS[tid]) return true;
  if (hasElemAttr(el, 'data-step-rows') || hasElemAttr(el, 'data-turn-content')) return true;
  if (getElemAttr(el, 'data-streaming') === 'true') return true;
  if (el.isContentEditable === true || getElemAttr(el, 'contenteditable') === 'true') return true;
  var role = getElemAttr(el, 'role');
  if (role === 'log') return true;
  var cls = getElemClassStr(el);
  if (cls && (
    hasClassToken(cls, 'xterm') ||
    hasClassToken(cls, 'monaco-editor') ||
    hasClassToken(cls, 'prose') ||
    hasClassToken(cls, 'chat-stream') ||
    hasClassToken(cls, 'streaming-message') ||
    hasClassToken(cls, 'message-content')
  )) {
    return true;
  }
  return false;
}

function isAuthExplicitElement(el) {
  if (!el || el.nodeType !== 1) return false;
  var tid = getElemAttr(el, 'data-testid');
  if (tid === 'feature-banner' || tid === 'composer-connector-sign-in') return true;
  var cls = getElemClassStr(el);
  return cls.indexOf('entrance-auth-panel') !== -1;
}

function isChatStreamNode(node) {
  var cur = (node && node.nodeType === 1) ? node : getParentElem(node);
  while (cur) {
    // Explicit auth banners, instance selector trigger, and media viewers are NOT chat streams.
    if (isAuthExplicitElement(cur)) return false;
    if (getElemAttr(cur, 'data-testid') === 'instance-selector-trigger') return false;
    if (isMediaViewerElement(cur)) return false;
    if (isStrictStreamingElement(cur)) return true;
    cur = getParentElem(cur);
  }
  return false;
}

function isInsideConversationView(node) {
  var cur = (node && node.nodeType === 1) ? node : getParentElem(node);
  while (cur) {
    if (getElemAttr(cur, 'data-testid') === 'conversation-view') return true;
    cur = getParentElem(cur);
  }
  return false;
}

function getDirectText(el) {
  if (!el) return '';
  if (!hasElementChildren(el)) {
    return (el.textContent || '').trim();
  }
  // Never read .textContent on a non-leaf container (avoids O(subtree) flattening).
  var childNodes = el.childNodes;
  if (!childNodes || !childNodes.length) return '';
  var out = '';
  for (var i = 0; i < childNodes.length; i++) {
    var n = childNodes[i];
    if (n && n.nodeType === 3 && n.nodeValue) {
      out += n.nodeValue;
    }
  }
  return out.trim();
}

function safeQuerySelector(el, sel) {
  if (!el || typeof el.querySelector !== 'function') return null;
  try { return el.querySelector(sel); } catch (_) { return null; }
}

function deduplicateRoots(nodes, skipPredicate) {
  var filtered = [];
  for (var i = 0; i < nodes.length; i++) {
    var n = nodes[i];
    if (!n || n.nodeType !== 1) continue;
    if (typeof skipPredicate === 'function' && skipPredicate(n)) continue;
    filtered.push(n);
  }
  var topRoots = [];
  for (var j = 0; j < filtered.length; j++) {
    var cand = filtered[j];
    var covered = false;
    for (var k = 0; k < topRoots.length; k++) {
      var prev = topRoots[k];
      if (prev === cand || (typeof prev.contains === 'function' && prev.contains(cand))) {
        covered = true;
        break;
      }
    }
    if (!covered) topRoots.push(cand);
  }
  return topRoots;
}

function findMatchingTextElements(doc, rootSelector, matcher, opts) {
  var matches = [];
  if (!doc || typeof doc.querySelectorAll !== 'function' || typeof matcher !== 'function') {
    return matches;
  }
  var options = opts || {};
  var minLength = typeof options.minLength === 'number' ? options.minLength : 1;
  var allowedTags = options.tags || { DIV: 1, P: 1, SPAN: 1 };
  var skipChat = options.skipChat !== false;
  var rawRoots;
  try {
    rawRoots = doc.querySelectorAll(rootSelector);
  } catch (_) {
    return matches;
  }
  if (!rawRoots || !rawRoots.length) return matches;

  var roots = deduplicateRoots(rawRoots, function (r) {
    if (isOwnInjectedNode(r)) return true;
    if (skipChat && (isChatStreamNode(r) || isInsideConversationView(r))) return true;
    return false;
  });

  var useTreeWalker = typeof doc.createTreeWalker === 'function';
  var seenEls = [];

  for (var i = 0; i < roots.length; i++) {
    var root = roots[i];
    if (useTreeWalker) {
      var walker = null;
      try {
        walker = doc.createTreeWalker(root, 4 /* NodeFilter.SHOW_TEXT */, null, false);
      } catch (_) {
        walker = null;
      }
      if (walker) {
        var textNode;
        while ((textNode = walker.nextNode())) {
          var raw = textNode.nodeValue;
          if (!raw || raw.length < minLength) continue;
          var trimmed = raw.trim();
          if (trimmed.length < minLength || !matcher(trimmed)) continue;
          var parentEl = getParentElem(textNode);
          if (!parentEl) continue;
          var pTag = (parentEl.tagName || '').toUpperCase();
          if (!allowedTags[pTag]) continue;
          if (skipChat && isChatStreamNode(parentEl)) continue;
          if (seenEls.indexOf(parentEl) === -1) {
            seenEls.push(parentEl);
            matches.push(parentEl);
          }
        }
        continue;
      }
    }

    // Fallback for lightweight DOM environments without createTreeWalker:
    // inspects leaf elements and direct Text childNodes only — NEVER reads .textContent on non-leaf containers.
    var subEls = [root];
    if (typeof root.querySelectorAll === 'function') {
      try {
        var desc = root.querySelectorAll('p, span, div');
        for (var d = 0; d < desc.length; d++) subEls.push(desc[d]);
      } catch (_) {}
    }
    for (var j = 0; j < subEls.length; j++) {
      var el = subEls[j];
      var eTag = (el.tagName || '').toUpperCase();
      if (!allowedTags[eTag]) continue;
      if (skipChat && isChatStreamNode(el)) continue;
      var txt = getDirectText(el);
      if (!txt || txt.length < minLength) continue;
      if (matcher(txt) && seenEls.indexOf(el) === -1) {
        seenEls.push(el);
        matches.push(el);
      }
    }
  }
  return matches;
}

function classifyAncestorContext(target, doc) {
  var result = {
    kind: 'neutral', // 'own' | 'streaming' | 'conversation-view' | 'context' | 'neutral'
    contexts: null
  };
  var cur = (target && target.nodeType === 1) ? target : getParentElem(target);
  var body = doc && doc.body;
  var softSettings = false;
  var softCustomizations = false;
  var explicitContexts = null;

  function mark(name) {
    if (!explicitContexts) explicitContexts = {};
    explicitContexts[name] = true;
  }

  while (cur && cur !== body) {
    if (isOwnSingleElement(cur)) {
      result.kind = 'own';
      return result;
    }
    var tid = getElemAttr(cur, 'data-testid');
    if (isMediaViewerElement(cur)) {
      mark('media-viewer');
      if (tid === 'media-modal' || tid === 'zoomable-media-viewport' || tid === 'image-file-viewer') {
        result.kind = 'context';
        result.contexts = explicitContexts;
        return result;
      }
    }
    if (isAuthExplicitElement(cur)) {
      mark('auth');
    } else if (isStrictStreamingElement(cur)) {
      if (explicitContexts) {
        result.kind = 'context';
        result.contexts = explicitContexts;
        return result;
      }
      result.kind = (tid === 'conversation-list-sidebar') ? 'sidebar' : 'streaming';
      return result;
    }
    if (tid === 'conversation-view') {
      // If an auth banner inside conversation-view was mutated, keep 'auth';
      // otherwise mutations in conversation-view require explicit overlay checks on addedNodes.
      if (explicitContexts) {
        result.kind = 'context';
        result.contexts = explicitContexts;
        return result;
      }
      result.kind = 'conversation-view';
      return result;
    }
    if (isModelPickerElement(cur)) {
      result.kind = 'context';
      result.contexts = { 'model-picker': true };
      return result;
    }
    if (tid === 'settings-sidebar' || tid === 'settings-menu-drawer' ||
        (tid && tid.indexOf('settings-nav-item-') === 0) ||
        cur.id === 'remote-control') {
      mark('settings');
      mark('remote');
    }
    if (cur.id === 'includeJetskiDefaultCustomizations') {
      mark('settings');
      mark('customizations');
    }
    if (tid === 'plugins-tabs' || tid === 'customizations-installed' ||
        tid === 'customizations-marketplace' || tid === 'workspace-customizations-view' ||
        tid === 'plugin-connection-cloud' || cur.id === 'plugin-detail-tabpanel' ||
        ((cur.tagName || '').toUpperCase() === 'SECTION' &&
          (getElemAttr(cur, 'aria-label') === 'Accounts' || getElemAttr(cur, 'aria-label') === 'Connections'))) {
      mark('customizations');
    }
    var cls = getElemClassStr(cur);
    if (cls) {
      if (cls.indexOf('space-y-6') !== -1) {
        softSettings = true;
        softCustomizations = true;
      } else if (cls.indexOf('max-w-4xl') !== -1) {
        softCustomizations = true;
      } else if (cls.indexOf('flex-col') !== -1 &&
          (cls.indexOf('gap-8') !== -1 || cls.indexOf('max-w-2xl') !== -1)) {
        softSettings = true;
        softCustomizations = true;
      } else if (cls.indexOf('flex-col') !== -1 && cls.indexOf('max-w-') !== -1) {
        softCustomizations = true;
      }
    }
    cur = getParentElem(cur);
  }

  if (explicitContexts || softSettings || softCustomizations) {
    var out = explicitContexts || {};
    if (softSettings) out.settings = true;
    if (softCustomizations) out.customizations = true;
    result.kind = 'context';
    result.contexts = out;
    return result;
  }
  return result;
}

function classifyAddedElement(el, insideConvView, outContexts) {
  if (!el || el.nodeType !== 1) return false;
  if (isOwnSingleElement(el)) return false;

  var tag = (el.tagName || '').toUpperCase();
  if (IGNORED_TAGS[tag]) return false;

  var role = getElemAttr(el, 'role');
  if (role === 'tooltip') return false;

  var tid = getElemAttr(el, 'data-testid') || '';

  // conversation-list-sidebar mounting itself must wake remote_desktop (e.g. to dismiss
  // agy-remote-status-overlay on mobile portrait without instance-selector-trigger), while
  // mutations *inside* an already-mounted sidebar still classify as streaming noise.
  if (tid === 'conversation-list-sidebar') {
    outContexts.remote = true;
    return true;
  }

  if (isStrictStreamingElement(el)) return false;

  var id = el.id || '';
  var cls = getElemClassStr(el);
  var foundAny = false;

  // 1. Model picker (exclusive when it is a model-selector popover or orchestrator submenu)
  if (isModelPickerElement(el)) {
    outContexts['model-picker'] = true;
    outContexts['gemini-ui'] = true;
    return true;
  }
  var hasChildren = hasElementChildren(el);
  if (hasChildren && safeQuerySelector(el, SEL_MODEL_PICKER)) {
    outContexts['model-picker'] = true;
    outContexts['gemini-ui'] = true;
    foundAny = true;
    // If this is purely a model-picker popover wrapper, don't wake Settings/Auth injectors.
    if (!safeQuerySelector(el, SEL_SETTINGS_EXPLICIT) && !safeQuerySelector(el, SEL_AUTH_EXPLICIT)) {
      return true;
    }
  }

  // 1b. Media viewer modal / standalone image viewport (exclusive when standalone overlay/tab)
  if (isMediaViewerElement(el)) {
    outContexts['media-viewer'] = true;
    return true;
  }
  if (hasChildren && safeQuerySelector(el, SEL_MEDIA_VIEWER)) {
    outContexts['media-viewer'] = true;
    foundAny = true;
    if (!safeQuerySelector(el, SEL_SETTINGS_EXPLICIT) &&
        !safeQuerySelector(el, SEL_AUTH_EXPLICIT) &&
        !safeQuerySelector(el, SEL_CUSTOMIZATIONS_EXPLICIT) &&
        !safeQuerySelector(el, SEL_REMOTE_EXPLICIT) &&
        !safeQuerySelector(el, SEL_MODEL_PICKER)) {
      return true;
    }
  }

  // 2. Inside conversation-view (or adding conversation-view itself):
  //    ignore plain chat turns / text chunks; only wake for explicit overlays/banners.
  if (insideConvView || tid === 'conversation-view') {
    if (STREAMING_CHUNK_TAGS[tag] && !tid) return foundAny;
    if (tid === 'conversation-view' || isGeminiUiElement(el)) {
      outContexts['gemini-ui'] = true;
      foundAny = true;
    }
    if (isAuthExplicitElement(el) || (hasChildren && safeQuerySelector(el, SEL_AUTH_EXPLICIT))) {
      outContexts.auth = true;
      foundAny = true;
    }
    if (tid === 'instance-selector-trigger' || (hasChildren && safeQuerySelector(el, '[data-testid="instance-selector-trigger"]'))) {
      outContexts.remote = true;
      foundAny = true;
    }
    if (tid === 'settings-sidebar' || tid === 'settings-menu-drawer' ||
        tid === 'settings-main-scroller' ||
        tid.indexOf('settings-nav-item-') === 0 || id === 'remote-control' ||
        id === 'includeJetskiDefaultCustomizations' ||
        isSettingsFastPathElement(el) ||
        (hasChildren && (safeQuerySelector(el, SEL_SETTINGS_EXPLICIT) || safeQuerySelector(el, SEL_SETTINGS_FASTPATH)))) {
      outContexts.settings = true;
      outContexts.remote = true;
      outContexts['gemini-ui'] = true;
      if (isSettingsFastPathElement(el) || (hasChildren && safeQuerySelector(el, SEL_SETTINGS_FASTPATH))) {
        outContexts.__settingsImmediate = true;
      }
      if (id === 'includeJetskiDefaultCustomizations' || (hasChildren && safeQuerySelector(el, '#includeJetskiDefaultCustomizations'))) {
        outContexts.customizations = true;
      }
      foundAny = true;
    }
    return foundAny;
  }

  // 3. Explicit Settings / Customizations / Auth / Remote / Gemini UI landmarks outside chat
  if (isGeminiUiElement(el)) {
    outContexts['gemini-ui'] = true;
    foundAny = true;
  }
  if (isSettingsFastPathElement(el)) {
    outContexts.__settingsImmediate = true;
    outContexts.settings = true;
    outContexts.remote = true;
    outContexts['gemini-ui'] = true;
    foundAny = true;
  }
  if (tid === 'settings-sidebar' || tid === 'settings-menu-drawer' ||
      tid.indexOf('settings-nav-item-') === 0 || id === 'remote-control') {
    outContexts.settings = true;
    outContexts.remote = true;
    outContexts['gemini-ui'] = true;
    foundAny = true;
  }
  if (id === 'includeJetskiDefaultCustomizations') {
    outContexts.settings = true;
    outContexts.customizations = true;
    foundAny = true;
  }
  if (tid === 'plugins-tabs' || tid === 'customizations-installed' ||
      tid === 'customizations-marketplace' || tid === 'workspace-customizations-view' ||
      tid === 'plugin-connection-cloud' || id === 'plugin-detail-tabpanel' ||
      (tag === 'SECTION' && (getElemAttr(el, 'aria-label') === 'Accounts' || getElemAttr(el, 'aria-label') === 'Connections')) ||
      tag === 'H1') {
    outContexts.customizations = true;
    foundAny = true;
  }
  if (tid === 'instance-selector-trigger') {
    outContexts.remote = true;
    foundAny = true;
  }
  if (isAuthExplicitElement(el)) {
    outContexts.auth = true;
    foundAny = true;
  }
  if (cls) {
    if (cls.indexOf('space-y-6') !== -1) {
      outContexts.settings = true;
      outContexts.customizations = true;
      foundAny = true;
    } else if (cls.indexOf('max-w-4xl') !== -1) {
      outContexts.customizations = true;
      foundAny = true;
    } else if (cls.indexOf('flex-col') !== -1 && (cls.indexOf('gap-8') !== -1 || cls.indexOf('max-w-2xl') !== -1)) {
      outContexts.settings = true;
      outContexts.customizations = true;
      foundAny = true;
    } else if (cls.indexOf('flex-col') !== -1 && cls.indexOf('max-w-') !== -1) {
      outContexts.customizations = true;
      foundAny = true;
    }
  }
  if ((tag === 'BUTTON' || tag === 'A') && role !== 'menuitem' && role !== 'option') {
    outContexts.auth = true;
    foundAny = true;
  }

  // 4. Container subtree checks (fast short-circuiting querySelector — never reads .textContent!)
  if (hasChildren) {
    if (!outContexts['gemini-ui'] && safeQuerySelector(el, SEL_GEMINI_UI)) {
      outContexts['gemini-ui'] = true;
      foundAny = true;
    }
    if (!outContexts.__settingsImmediate && safeQuerySelector(el, SEL_SETTINGS_FASTPATH)) {
      outContexts.__settingsImmediate = true;
      outContexts.settings = true;
      outContexts.remote = true;
      outContexts['gemini-ui'] = true;
      foundAny = true;
    }
    if (!outContexts.settings && safeQuerySelector(el, SEL_SETTINGS_EXPLICIT)) {
      outContexts.settings = true;
      outContexts.remote = true;
      outContexts['gemini-ui'] = true;
      foundAny = true;
    }
    if (!outContexts.customizations && safeQuerySelector(el, SEL_CUSTOMIZATIONS_EXPLICIT)) {
      outContexts.customizations = true;
      foundAny = true;
    }
    if (!outContexts.remote && safeQuerySelector(el, SEL_REMOTE_EXPLICIT)) {
      outContexts.remote = true;
      foundAny = true;
    }
    if (!outContexts.auth && safeQuerySelector(el, SEL_AUTH_EXPLICIT)) {
      outContexts.auth = true;
      foundAny = true;
    }
    if (!outContexts.settings) {
      var sCol = safeQuerySelector(el, SEL_SETTINGS_COLS);
      if (sCol && !isChatStreamNode(sCol) && !isInsideConversationView(sCol)) {
        outContexts.settings = true;
        outContexts.customizations = true;
        foundAny = true;
      }
    }
    if (!outContexts.customizations) {
      var cCol = safeQuerySelector(el, SEL_CUSTOMIZATIONS_COLS);
      if (cCol && !isChatStreamNode(cCol) && !isInsideConversationView(cCol)) {
        outContexts.customizations = true;
        foundAny = true;
      }
    }
    if (!outContexts.auth && role !== 'menu' && role !== 'listbox') {
      var authBtn = safeQuerySelector(el, 'button, a');
      if (authBtn &&
          getElemAttr(authBtn, 'role') !== 'menuitem' &&
          getElemAttr(authBtn, 'role') !== 'option' &&
          !isOwnInjectedNode(authBtn) &&
          !isChatStreamNode(authBtn) &&
          !isInsideConversationView(authBtn)) {
        outContexts.auth = true;
        foundAny = true;
      }
    }
  }

  return foundAny;
}

function detectActiveContexts(doc) {
  var contexts = {};
  if (!doc || typeof doc.querySelector !== 'function') return contexts;
  if (safeQuerySelector(doc, SEL_GEMINI_UI)) contexts['gemini-ui'] = true;
  if (safeQuerySelector(doc, SEL_MODEL_PICKER)) {
    contexts['model-picker'] = true;
    contexts['gemini-ui'] = true;
  }
  if (safeQuerySelector(doc, SEL_MEDIA_VIEWER)) contexts['media-viewer'] = true;
  if (safeQuerySelector(doc, SEL_SETTINGS_EXPLICIT)) {
    contexts.settings = true;
    contexts.remote = true;
    contexts['gemini-ui'] = true;
  }
  if (safeQuerySelector(doc, SEL_CUSTOMIZATIONS_EXPLICIT)) contexts.customizations = true;
  if (safeQuerySelector(doc, SEL_AUTH_EXPLICIT)) contexts.auth = true;
  if (safeQuerySelector(doc, SEL_REMOTE_EXPLICIT)) contexts.remote = true;

  var sCol = safeQuerySelector(doc, SEL_SETTINGS_COLS);
  if (sCol && !isChatStreamNode(sCol) && !isInsideConversationView(sCol)) {
    contexts.settings = true;
    contexts.customizations = true;
  }
  var cCol = safeQuerySelector(doc, SEL_CUSTOMIZATIONS_COLS);
  if (cCol && !isChatStreamNode(cCol) && !isInsideConversationView(cCol)) {
    contexts.customizations = true;
  }
  return contexts;
}

function hasAnyKey(obj) {
  for (var k in obj) {
    if (Object.prototype.hasOwnProperty.call(obj, k)) return true;
  }
  return false;
}

function mergeContextFlags(dest, src) {
  for (var k in src) {
    if (Object.prototype.hasOwnProperty.call(src, k) && src[k]) {
      dest[k] = true;
    }
  }
}

function installDomScheduler(global, doc) {
  if (!global || !doc) return null;
  if (global.__agDomScheduler && global.__agDomScheduler.__installed) {
    return global.__agDomScheduler;
  }

  var subscribers = {};
  var subscriberOrder = [];
  var observer = null;
  var domContentLoadedFired = doc.readyState !== 'loading';
  var domReadyListenerArmed = false;
  var visibilityListenerArmed = false;

  if (!domContentLoadedFired && typeof doc.addEventListener === 'function') {
    domReadyListenerArmed = true;
    doc.addEventListener('DOMContentLoaded', function () {
      domContentLoadedFired = true;
      domReadyListenerArmed = false;
      armObserver();
      flushPendingStarts();
    }, { once: true });
  }

  var stats = {
    observerCount: 0,
    batchesSeen: 0,
    batchesIgnoredAsStreaming: 0,
    dispatches: 0,
    fastPathRuns: 0,
    deferredDuringMotion: 0
  };
  var inSettingsFastPath = false;
  var motionTokens = {};
  var motionResumeTimer = 0;

  function runSettingsFastPath() {
    if (inSettingsFastPath) return;
    inSettingsFastPath = true;
    stats.fastPathRuns++;
    var motionPaused = isMotionPaused();
    var hooksSynced = false;
    try {
      if (global.__agGeminiSidebarHooks &&
          typeof global.__agGeminiSidebarHooks.syncSettingsImmediate === 'function') {
        global.__agGeminiSidebarHooks.syncSettingsImmediate(doc, { fastTransition: motionPaused });
        hooksSynced = true;
      } else if (!motionPaused && global.__agGeminiUi && typeof global.__agGeminiUi.syncState === 'function') {
        global.__agGeminiUi.syncState(doc);
        hooksSynced = true;
      }
    } catch (_) {}
    // Never run heavy card/JNI injectors synchronously mid-drawer-animation (and never double-run
    // when syncSettingsImmediate already ran them on initial Settings open).
    if (!motionPaused && !hooksSynced) {
      try {
        if (typeof global.__agInjectSettingsNavNow === 'function') {
          global.__agInjectSettingsNavNow();
        }
      } catch (_) {}
    }
    inSettingsFastPath = false;
  }

  function getNow() {
    return typeof Date.now === 'function' ? Date.now() : (+new Date());
  }

  function clearSubTimer(sub) {
    if (sub && sub.timer) {
      if (typeof global.clearTimeout === 'function') {
        global.clearTimeout(sub.timer);
      } else if (typeof clearTimeout === 'function') {
        clearTimeout(sub.timer);
      }
      sub.timer = 0;
    }
  }

  function setTimer(fn, ms) {
    if (typeof global.setTimeout === 'function') return global.setTimeout(fn, ms);
    if (typeof setTimeout === 'function') return setTimeout(fn, ms);
    fn();
    return 0;
  }

  function isHidden() {
    return doc && doc.visibilityState === 'hidden';
  }

  function clearMotionResumeTimer() {
    if (motionResumeTimer) {
      if (typeof global.clearTimeout === 'function') {
        global.clearTimeout(motionResumeTimer);
      } else if (typeof clearTimeout === 'function') {
        clearTimeout(motionResumeTimer);
      }
      motionResumeTimer = 0;
    }
  }

  function hasActiveMotionToken() {
    var now = getNow();
    var active = false;
    for (var k in motionTokens) {
      if (!Object.prototype.hasOwnProperty.call(motionTokens, k)) continue;
      if (motionTokens[k] > now) {
        active = true;
      } else {
        delete motionTokens[k];
      }
    }
    return active;
  }

  function hasActiveDrawerMotionClass() {
    try {
      var rootCls = doc && doc.documentElement && doc.documentElement.classList;
      if (rootCls && (rootCls.contains('agy-drawer-dragging') || rootCls.contains('agy-sheet-dragging'))) {
        return true;
      }
      var bodyCls = doc && doc.body && doc.body.classList;
      if (bodyCls && (
        bodyCls.contains('agy-gem-settings-drawer-animating') ||
        bodyCls.contains('agy-gem-settings-drawer-pushing') ||
        bodyCls.contains('agy-gem-settings-drawer-closing') ||
        bodyCls.contains('agy-gem-drawer-animating') ||
        bodyCls.contains('agy-gem-drawer-pushing') ||
        bodyCls.contains('agy-gem-right-animating') ||
        bodyCls.contains('agy-gem-right-pushing')
      )) {
        return true;
      }
    } catch (_) {}
    return false;
  }

  function isMotionPaused() {
    if (hasActiveMotionToken()) return true;
    return hasActiveDrawerMotionClass();
  }

  function armClassMotionPoll() {
    if (motionResumeTimer) return;
    motionResumeTimer = setTimer(function () {
      motionResumeTimer = 0;
      if (isMotionPaused()) {
        armClassMotionPoll();
      } else {
        flushDeferredAfterMotion();
      }
    }, 60);
  }

  function flushDeferredAfterMotion() {
    clearMotionResumeTimer();
    if (isMotionPaused()) {
      armClassMotionPoll();
      return;
    }
    for (var i = 0; i < subscriberOrder.length; i++) {
      var sub = subscribers[subscriberOrder[i]];
      if (sub && !sub.removed && sub.dirtyDuringMotion) {
        sub.dirtyDuringMotion = false;
        var pending = sub.pendingContexts;
        sub.pendingContexts = {};
        if (!hasAnyKey(pending)) pending = detectActiveContexts(doc);
        scheduleSubscriber(sub, pending);
      }
    }
  }

  function armMotionExpiryTimer() {
    clearMotionResumeTimer();
    var now = getNow();
    var maxExpiry = 0;
    for (var k in motionTokens) {
      if (!Object.prototype.hasOwnProperty.call(motionTokens, k)) continue;
      if (motionTokens[k] > maxExpiry) maxExpiry = motionTokens[k];
    }
    if (maxExpiry <= now) {
      flushDeferredAfterMotion();
      return;
    }
    var waitMs = Math.max(16, maxExpiry - now + 12);
    motionResumeTimer = setTimer(function () {
      motionResumeTimer = 0;
      flushDeferredAfterMotion();
    }, waitMs);
  }

  function setMotionActive(active, key, maxMs) {
    var tokenKey = key ? String(key) : 'default';
    if (active) {
      var ttl = typeof maxMs === 'number' && maxMs > 0 ? Math.min(2000, Math.max(60, maxMs)) : 380;
      motionTokens[tokenKey] = getNow() + ttl;
      armMotionExpiryTimer();
    } else {
      delete motionTokens[tokenKey];
      if (!isMotionPaused()) {
        flushDeferredAfterMotion();
      } else {
        armMotionExpiryTimer();
      }
    }
  }

  function matchesContexts(sub, contexts) {
    if (!sub.contexts || sub.contexts.length === 0) return true;
    for (var i = 0; i < sub.contexts.length; i++) {
      if (contexts[sub.contexts[i]]) return true;
    }
    return false;
  }

  function invokeSubscriber(sub, contexts, reason) {
    if (!sub || sub.removed) return;
    if (isHidden() && !sub.runWhileHidden) {
      sub.dirtyWhileHidden = true;
      mergeContextFlags(sub.pendingContexts, contexts);
      return;
    }
    if (reason !== 'start' && isMotionPaused()) {
      stats.deferredDuringMotion++;
      sub.dirtyDuringMotion = true;
      mergeContextFlags(sub.pendingContexts, contexts);
      armClassMotionPoll();
      return;
    }
    var meta = {
      reason: reason || 'mutation',
      contexts: contexts
    };
    if (typeof sub.predicate === 'function') {
      var allowed = false;
      try { allowed = !!sub.predicate(meta, doc); } catch (_) { allowed = false; }
      if (!allowed) return;
    }
    stats.dispatches++;
    try {
      sub.callback(meta);
    } catch (_) {}
  }

  function scheduleSubscriber(sub, contexts) {
    if (!sub || sub.removed) return;
    if (!matchesContexts(sub, contexts)) return;
    if (isHidden() && !sub.runWhileHidden) {
      sub.dirtyWhileHidden = true;
      mergeContextFlags(sub.pendingContexts, contexts);
      return;
    }
    if (isMotionPaused()) {
      stats.deferredDuringMotion++;
      sub.dirtyDuringMotion = true;
      mergeContextFlags(sub.pendingContexts, contexts);
      clearSubTimer(sub);
      sub.burstStartedAt = 0;
      armClassMotionPoll();
      return;
    }
    if (typeof sub.predicate === 'function') {
      var preMeta = { reason: 'mutation', contexts: contexts };
      var allowed = false;
      try { allowed = !!sub.predicate(preMeta, doc); } catch (_) { allowed = false; }
      if (!allowed) return;
    }

    mergeContextFlags(sub.pendingContexts, contexts);

    var now = getNow();
    if (!sub.burstStartedAt) sub.burstStartedAt = now;
    clearSubTimer(sub);

    var delay = sub.debounceMs;
    if (sub.maxWaitMs > 0) {
      var elapsed = now - sub.burstStartedAt;
      if (elapsed < 0) {
        sub.burstStartedAt = now;
        elapsed = 0;
      }
      delay = elapsed >= sub.maxWaitMs ? 0 : Math.min(sub.debounceMs, sub.maxWaitMs - elapsed);
    }

    sub.timer = setTimer(function () {
      sub.timer = 0;
      sub.burstStartedAt = 0;
      var ctxSnapshot = sub.pendingContexts;
      sub.pendingContexts = {};
      invokeSubscriber(sub, ctxSnapshot, 'mutation');
    }, delay);
  }

  function classifyBatch(records) {
    var contexts = {};
    if (!records || !records.length) {
      return detectActiveContexts(doc);
    }

    var lastIgnoredTarget = null;
    for (var i = 0; i < records.length; i++) {
      var rec = records[i];
      if (!rec) continue;
      var target = rec.target;

      // Fast path for repeated streaming chunks hitting the same target element.
      if (target && target === lastIgnoredTarget) continue;

      // Targeted structural attribute transitions (drawer open/close, popover/sheet open/close)
      // without ever waking on active chat streaming nodes.
      if (rec.type === 'attributes') {
        if (!target || target.nodeType !== 1) continue;
        if (isOwnSingleElement(target)) {
          lastIgnoredTarget = target;
          continue;
        }
        var attrTid = getElemAttr(target, 'data-testid') || '';
        var attrPrev = target.previousElementSibling;
        var attrName = rec.attributeName || '';
        if (UPSTREAM_DECORATOR_ATTRS[attrName]) {
          continue;
        }
        if (attrTid === 'sidebar-popover-backdrop' ||
            attrTid === 'side-panel-popover' ||
            attrTid === 'model-selector-trigger' ||
            attrName === 'data-model-label' ||
            attrName === 'data-split-overlaid' ||
            attrName === 'data-side-panel-open' ||
            attrName === 'data-active-tab-id' ||
            (attrPrev && getElemAttr(attrPrev, 'data-testid') === 'sidebar-popover-backdrop')) {
          contexts['gemini-ui'] = true;
          continue;
        }
        if ((attrTid === 'model-selector-panel' ||
             attrTid === 'permissions-menu' ||
             hasElemAttr(target, 'data-popover-popup') ||
             hasElemAttr(target, 'data-bottom-sheet-popup') ||
             getElemAttr(target, 'role') === 'dialog') &&
            !isChatStreamNode(target)) {
          contexts['gemini-ui'] = true;
          if (isModelPickerElement(target)) {
            contexts['model-picker'] = true;
          }
        } else {
          lastIgnoredTarget = target;
        }
        continue;
      }

      var anc = classifyAncestorContext(target, doc);
      if (anc.kind === 'own' || anc.kind === 'streaming') {
        lastIgnoredTarget = target;
        continue;
      }

      var added = rec.addedNodes;
      var addedLen = added ? added.length : 0;
      var removed = rec.removedNodes;
      var remLen = removed ? removed.length : 0;

      if (anc.kind === 'sidebar') {
        // Stay dormant for ordinary conversation-list-sidebar row/spinner churn,
        // but wake remote_desktop if instance-selector-trigger mounts late inside the sidebar.
        for (var sa = 0; sa < addedLen; sa++) {
          var san = added[sa];
          if (!san || san.nodeType !== 1 || isOwnSingleElement(san)) continue;
          var sTid = getElemAttr(san, 'data-testid') || '';
          if (sTid === 'instance-selector-trigger' ||
              (hasElementChildren(san) && safeQuerySelector(san, '[data-testid="instance-selector-trigger"]'))) {
            contexts.remote = true;
          }
          if (!contexts['media-viewer'] && isOrContainsMediaViewer(san)) {
            contexts['media-viewer'] = true;
          }
        }
        if (remLen > 0 && !contexts['media-viewer']) {
          for (var sr = 0; sr < remLen; sr++) {
            if (isOrContainsMediaViewer(removed[sr])) {
              contexts['media-viewer'] = true;
              break;
            }
          }
        }
        continue;
      }

      if (anc.kind === 'context') {
        // Ignore mutations inside a Settings/Customizations/Media container that ONLY added/removed our own nodes.
        var hasForeignNode = false;
        if (addedLen > 0) {
          for (var a = 0; a < addedLen; a++) {
            var an = added[a];
            if (an && (an.nodeType !== 1 || !isOwnSingleElement(an))) {
              hasForeignNode = true;
              break;
            }
          }
        }
        if (!hasForeignNode && remLen > 0) {
          for (var r = 0; r < remLen; r++) {
            var rn = removed[r];
            if (rn && (rn.nodeType !== 1 || !isOwnSingleElement(rn))) {
              hasForeignNode = true;
              break;
            }
          }
        }
        if (hasForeignNode) {
          mergeContextFlags(contexts, anc.contexts);
          if (contexts.settings || contexts['model-picker']) {
            contexts['gemini-ui'] = true;
          }
          // Also inspect addedNodes & removedNodes for cross-context children and Frame-0 Settings mount/unmount.
          for (var a2 = 0; a2 < addedLen; a2++) {
            classifyAddedElement(added[a2], false, contexts);
          }
          if (remLen > 0 && !contexts.__settingsImmediate) {
            for (var r3 = 0; r3 < remLen; r3++) {
              if (isOrContainsSettingsFastPath(removed[r3])) {
                contexts.__settingsImmediate = true;
                contexts.settings = true;
                contexts['gemini-ui'] = true;
                break;
              }
            }
          }
        }
        continue;
      }

      var insideConv = anc.kind === 'conversation-view';

      // Track media-modal / zoomable-media-viewport / image-file-viewer removals so media_zoom
      // prunes detached controllers immediately without needing its own body MutationObserver,
      // and track structural Gemini UI / Settings drawer unmounts synchronously before paint.
      if (remLen > 0 && (!contexts['media-viewer'] || !contexts['gemini-ui'] || !contexts.__settingsImmediate)) {
        for (var r2 = 0; r2 < remLen; r2++) {
          var rn2 = removed[r2];
          if (!rn2 || rn2.nodeType !== 1) continue;
          var rTag = (rn2.tagName || '').toUpperCase();
          if (IGNORED_TAGS[rTag]) continue;
          var rTid = getElemAttr(rn2, 'data-testid') || '';
          if (insideConv && STREAMING_CHUNK_TAGS[rTag] && !rTid) continue;
          if (!contexts['media-viewer'] && isOrContainsMediaViewer(rn2)) {
            contexts['media-viewer'] = true;
          }
          if (!contexts.__settingsImmediate && !insideConv && isOrContainsSettingsFastPath(rn2)) {
            contexts.__settingsImmediate = true;
            contexts.settings = true;
            contexts['gemini-ui'] = true;
          }
          if (!contexts['gemini-ui']) {
            if (insideConv) {
              if (rTid === 'conversation-view' || isGeminiUiElement(rn2)) {
                contexts['gemini-ui'] = true;
              }
            } else if (rTid === 'conversation-view' || isOrContainsGeminiUi(rn2)) {
              contexts['gemini-ui'] = true;
            }
          }
          if (contexts['media-viewer'] && contexts['gemini-ui'] && (insideConv || contexts.__settingsImmediate)) break;
        }
      }

      if (addedLen === 0) continue;

      for (var j = 0; j < addedLen; j++) {
        classifyAddedElement(added[j], insideConv, contexts);
      }
    }

    return contexts;
  }

  function onMutations(records) {
    stats.batchesSeen++;
    if (subscriberOrder.length === 0) return;

    var contexts = classifyBatch(records);
    var needsSettingsFastPath = !!contexts.__settingsImmediate;
    if (needsSettingsFastPath) {
      delete contexts.__settingsImmediate;
    }
    if (needsSettingsFastPath && !inSettingsFastPath) {
      runSettingsFastPath();
    }
    if (!hasAnyKey(contexts)) {
      stats.batchesIgnoredAsStreaming++;
      return;
    }

    for (var i = 0; i < subscriberOrder.length; i++) {
      var sub = subscribers[subscriberOrder[i]];
      if (sub && !sub.removed) {
        scheduleSubscriber(sub, contexts);
      }
    }
  }

  function onVisibilityChange() {
    if (isHidden()) return;
    for (var i = 0; i < subscriberOrder.length; i++) {
      var sub = subscribers[subscriberOrder[i]];
      if (sub && !sub.removed && sub.dirtyWhileHidden) {
        sub.dirtyWhileHidden = false;
        var pending = sub.pendingContexts;
        sub.pendingContexts = {};
        if (!hasAnyKey(pending)) pending = detectActiveContexts(doc);
        scheduleSubscriber(sub, pending);
      }
    }
  }

  function ensureVisibilityListener() {
    if (visibilityListenerArmed) return;
    if (typeof doc.addEventListener === 'function') {
      visibilityListenerArmed = true;
      doc.addEventListener('visibilitychange', onVisibilityChange);
    }
  }

  function flushPendingStarts() {
    var active = detectActiveContexts(doc);
    for (var i = 0; i < subscriberOrder.length; i++) {
      var sub = subscribers[subscriberOrder[i]];
      if (sub && !sub.removed && sub.needsStartRun) {
        sub.needsStartRun = false;
        invokeSubscriber(sub, active, 'start');
      }
    }
  }

  function armObserver() {
    if (observer || subscriberOrder.length === 0) return;
    var root = doc.body || doc.documentElement;
    if (!root) {
      if (!domReadyListenerArmed && typeof doc.addEventListener === 'function') {
        domReadyListenerArmed = true;
        doc.addEventListener('DOMContentLoaded', function () {
          domReadyListenerArmed = false;
          armObserver();
          flushPendingStarts();
        }, { once: true });
      }
      return;
    }
    var MO = global.MutationObserver || (typeof MutationObserver === 'function' ? MutationObserver : null);
    if (typeof MO !== 'function') return;
    observer = new MO(onMutations);
    observer.observe(root, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['aria-hidden', 'data-open', 'data-state', 'data-closed', 'data-browser-occluder', 'data-split-overlaid', 'data-side-panel-open', 'data-active-tab-id', 'data-model-label']
    });
    stats.observerCount++;
    ensureVisibilityListener();
  }

  function disconnectObserver() {
    if (observer) {
      try { observer.disconnect(); } catch (_) {}
      observer = null;
    }
  }

  function unsubscribe(id) {
    if (!id || !Object.prototype.hasOwnProperty.call(subscribers, id)) return false;
    var sub = subscribers[id];
    sub.removed = true;
    clearSubTimer(sub);
    delete subscribers[id];
    var idx = subscriberOrder.indexOf(id);
    if (idx !== -1) subscriberOrder.splice(idx, 1);
    if (subscriberOrder.length === 0) {
      disconnectObserver();
    }
    return true;
  }

  function subscribe(id, callback, opts) {
    if (!id || typeof callback !== 'function') {
      return function () {};
    }
    if (Object.prototype.hasOwnProperty.call(subscribers, id)) {
      var prevSub = subscribers[id];
      prevSub.removed = true;
      clearSubTimer(prevSub);
      delete subscribers[id];
      var prevIdx = subscriberOrder.indexOf(id);
      if (prevIdx !== -1) subscriberOrder.splice(prevIdx, 1);
    }
    var options = opts || {};
    var sub = {
      id: String(id),
      callback: callback,
      debounceMs: typeof options.debounceMs === 'number' ? Math.max(0, options.debounceMs) : 100,
      maxWaitMs: typeof options.maxWaitMs === 'number' ? Math.max(0, options.maxWaitMs) : 500,
      contexts: Array.isArray(options.contexts) ? options.contexts.slice() : null,
      predicate: typeof options.predicate === 'function' ? options.predicate : null,
      runWhileHidden: !!options.runWhileHidden,
      timer: 0,
      burstStartedAt: 0,
      pendingContexts: {},
      dirtyWhileHidden: false,
      dirtyDuringMotion: false,
      needsStartRun: false,
      removed: false
    };

    subscribers[sub.id] = sub;
    subscriberOrder.push(sub.id);

    var shouldRunOnStart = options.runOnStart !== false;
    var rootReady = Boolean(doc.body || doc.documentElement) && (domContentLoadedFired || doc.readyState !== 'loading');

    if (rootReady) {
      armObserver();
      if (shouldRunOnStart) {
        invokeSubscriber(sub, detectActiveContexts(doc), 'start');
      }
    } else {
      sub.needsStartRun = shouldRunOnStart;
      if (!domReadyListenerArmed) {
        if (typeof doc.addEventListener === 'function') {
          domReadyListenerArmed = true;
          doc.addEventListener('DOMContentLoaded', function () {
            domContentLoadedFired = true;
            domReadyListenerArmed = false;
            armObserver();
            flushPendingStarts();
          }, { once: true });
        } else if (doc.body || doc.documentElement) {
          armObserver();
        }
      }
    }

    return function () {
      unsubscribe(sub.id);
    };
  }

  function notify(contextsInput) {
    var contexts = {};
    if (Array.isArray(contextsInput)) {
      for (var i = 0; i < contextsInput.length; i++) {
        contexts[contextsInput[i]] = true;
      }
    } else if (contextsInput && typeof contextsInput === 'object') {
      mergeContextFlags(contexts, contextsInput);
    } else {
      contexts = detectActiveContexts(doc);
    }
    if (!hasAnyKey(contexts)) return;
    for (var j = 0; j < subscriberOrder.length; j++) {
      var sub = subscribers[subscriberOrder[j]];
      if (sub && !sub.removed) {
        scheduleSubscriber(sub, contexts);
      }
    }
  }

  function destroy() {
    clearMotionResumeTimer();
    motionTokens = {};
    var ids = subscriberOrder.slice();
    for (var i = 0; i < ids.length; i++) {
      unsubscribe(ids[i]);
    }
    disconnectObserver();
    if (visibilityListenerArmed && typeof doc.removeEventListener === 'function') {
      doc.removeEventListener('visibilitychange', onVisibilityChange);
      visibilityListenerArmed = false;
    }
  }

  function getStats() {
    return {
      observerActive: observer !== null,
      observerCount: stats.observerCount,
      subscriberCount: subscriberOrder.length,
      subscriberIds: subscriberOrder.slice(),
      batchesSeen: stats.batchesSeen,
      batchesIgnoredAsStreaming: stats.batchesIgnoredAsStreaming,
      dispatches: stats.dispatches,
      fastPathRuns: stats.fastPathRuns,
      deferredDuringMotion: stats.deferredDuringMotion
    };
  }

  var api = {
    __installed: true,
    subscribe: subscribe,
    unsubscribe: unsubscribe,
    notify: notify,
    destroy: destroy,
    getStats: getStats,
    setMotionActive: setMotionActive,
    isMotionPaused: isMotionPaused,
    isChatStreamNode: isChatStreamNode,
    isOwnInjectedNode: isOwnInjectedNode,
    getDirectText: getDirectText,
    findMatchingTextElements: function (rootSelector, matcher, opts) {
      return findMatchingTextElements(doc, rootSelector, matcher, opts);
    }
  };

  global.__agDomScheduler = api;
  return api;
}

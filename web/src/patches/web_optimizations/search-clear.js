/**
 * patches/web_optimizations/search-clear.js - Universal, non-invasive clear (`×`)
 * button for every search & filter input across upstream React UI and custom
 * Paragrav modals (FastPick, menu search, conversation list search, connectors,
 * past workspaces, dictation languages, provider filter, flags, find bar, Local
 * Hugging Face search, AI Models filter/picker, Catalogue search, Gemini sheets).
 *
 * Engineering invariants:
 * 1. NEVER reparents or wraps any `<input>` (prevents React `NotFoundError` on unmount).
 * 2. Inserts an out-of-flow `<button data-agy="search-clear-btn">` inside the input's
 *    host container (ignored by `dom-scheduler` via `data-agy`) and positions it
 *    cleanly over the input's trailing edge (pure CSS for tight single-input boxes;
 *    offset-anchored coordinates for shared rows and multi-child column containers).
 * 3. Suppresses duplicates: hides `-webkit-search-cancel-button` and detects existing
 *    upstream React clear buttons (locale-agnostically) without confusing modal-close
 *    buttons or dropdown toggles.
 * 4. Clears React controlled inputs (including BaseUI `zAc` / FastPick) via native
 *    `HTMLInputElement.prototype.value` setter + `_valueTracker.setValue(prevValue)`
 *    + `InputEvent('input')` + `Event('change')`, and refocuses even when vanilla
 *    modals synchronously rerender on `input`.
 * 5. Zero CSS parent-has pseudo-class selectors, zero chat-streaming work, and defers observer
 *    scans during active motion (`__agDomScheduler.isMotionPaused()`).
 */
'use strict';

function installSearchClear(global, doc) {
  if (!global || !doc) return null;
  if (global.__agSearchClear && global.__agSearchClear.installed) {
    return global.__agSearchClear;
  }

  var STYLE_ATTR = 'data-agy';
  var STYLE_VAL = 'search-clear-styles';
  var BTN_VAL = 'search-clear-btn';
  var ENHANCED_ATTR = 'data-agy-sc-enhanced';
  var HOST_ATTR = 'data-agy-sc-host';
  var ACTIVE_ATTR = 'data-agy-sc-active';
  var PAD_ATTR = 'data-agy-sc-pad';
  var COMPACT_ATTR = 'data-agy-sc-compact';
  var SPINNER_ATTR = 'data-agy-sc-spinner';
  var DIR_ATTR = 'data-agy-sc-dir';
  var OVERRIDE_ATTR = 'data-agy-search-clear';
  var PAD_NORMAL = 34;
  var PAD_COMPACT = 28;
  var PAD_SPINNER = 56;

  var ALLOWED_TYPES = {
    '': 1,
    'text': 1,
    'search': 1
  };

  var REJECTED_INPUT_MODES = {
    numeric: 1,
    decimal: 1,
    tel: 1,
    email: 1,
    url: 1
  };

  var STREAMING_SKIP_TAGS = {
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
    TR: 1,
    TD: 1,
    TH: 1,
    BR: 1,
    HR: 1,
    SVG: 1,
    PATH: 1,
    STYLE: 1,
    SCRIPT: 1,
    LINK: 1,
    META: 1,
    CANVAS: 1,
    IMG: 1
  };

  var PURE_MESSAGE_STREAM_TESTIDS = {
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
    'chat-messages': 1,
    'message-list': 1,
    'chat-message': 1,
    'assistant-message': 1,
    'feed-card-body': 1,
    'chat-composer-attachments': 1
  };

  var EXPLICIT_EXCLUDE_RE = /(?:api[-_\s]?key|passphrase|password|secret|token|auth[-_\s]?code|ssh[-_\s]?connect[-_\s]?host|endpoint|base[-_\s]?url|repo[-_\s]?url|address\s*bar|browser-url|https?:\/\/|rename-conversation|group-name|reply-input|prompt-input|zoom-level|freeform-input|inline-edit|coordinator-name|coordinator-settings-name|new-sidecar-name|sso-email|sso-endpoint|onboarding-sso|user-mcp-server|custom-mcp-server|rc-pairing|configure-branches)/i;
  var URL_ONLY_PLACEHOLDER_RE = /^\s*(?:enter\s+a\s+url|remote\s+url|github\s+repo\s+url|base\s+url|lan\s*\/\s*tailscale)/i;

  var SEARCH_ID_RE = /(?:^|[-_\s])(?:search|filter|find|query)(?:[-_\s]|$)|search|filter/i;
  var SEARCH_CLASS_RE = /(?:^|\s)(?:agy-picker-search|agy-cat-search-input|agy-ai-filter-input|[\w-]*(?:search|filter)[-_]?(?:input|box|field))(?:\s|$)/i;
  var SEARCH_TEXT_RE = /\b(?:search|filter|find|cari|telusuri|saring|temukan|suche|suchen|filtern|buscar|filtrar|rechercher|filtrer|cerca|cercare|filtra|pesquisar|ara|filtrele|tìm|lọc)\b/i;
  var SEARCH_SCRIPT_RE = /(?:搜索|搜尋|筛选|篩選|查找|検索|絞り込み|フィルタ|검색|필터|поиск|фильтр|ค้นหา|กรอง)/;

  var CLEAR_ATTR_RE = /(?:^|[-_\s])clear(?:[-_\s]|$)|clear-search|clear-filter/i;
  var CLEAR_LABEL_RE = /\b(?:clear|reset|hapus|bersihkan|löschen|leeren|zurücksetzen|effacer|réinitialiser|borrar|limpiar|limpar|cancella|temizle|xóa)\b/i;
  var CLEAR_SCRIPT_RE = /(?:清除|清空|クリア|지우기|очистить|ล้าง)/;
  var MODAL_CLOSE_RE = /^close(?:\s+(?:modal|dialog|panel|pane|bar|window|drawer|menu|find|search|overlay|sheet|browser|tab|popover))?(?:\s*\([^)]*\))?$/i;

  var SEARCH_SVG_PREFIX_1 = 'M781.69-136.92';
  var SEARCH_SVG_PREFIX_2 = 'M380.77-335.39';
  var CLOSE_SVG_PREFIX_1 = 'M480-437.85';
  var CLOSE_SVG_PREFIX_2 = 'M256-200';

  var entriesMap = typeof WeakMap === 'function' ? new WeakMap() : null;
  var trackedList = [];
  var hostRefCounts = typeof WeakMap === 'function' ? new WeakMap() : null;
  var observer = null;
  var resizeObserver = null;
  var destroyed = false;
  var pendingRepositionRaf = 0;
  var pendingClickSyncRaf = 0;
  var pendingMotionPollTimer = 0;
  var scanDirtyDuringMotion = false;
  var repositionDirtyDuringMotion = false;
  var clearsPerformed = 0;

  var domListeners = [];

  function getAttr(el, name) {
    if (!el) return '';
    if (typeof el.getAttribute === 'function') {
      try {
        var v = el.getAttribute(name);
        return v == null ? '' : String(v);
      } catch (_) {
        return '';
      }
    }
    return '';
  }

  function hasAttr(el, name) {
    if (!el) return false;
    if (typeof el.hasAttribute === 'function') {
      try { return el.hasAttribute(name); } catch (_) { return false; }
    }
    return getAttr(el, name) !== '';
  }

  function getClassStr(el) {
    if (!el) return '';
    if (typeof el.className === 'string') return el.className;
    if (el.className && typeof el.className.baseVal === 'string') return el.className.baseVal;
    return getAttr(el, 'class');
  }

  function hasClass(el, token) {
    if (!el || !token) return false;
    if (el.classList && typeof el.classList.contains === 'function') {
      try { return el.classList.contains(token); } catch (_) {}
    }
    var cls = getClassStr(el);
    if (!cls) return false;
    return (' ' + cls + ' ').indexOf(' ' + token + ' ') !== -1;
  }

  function safeClosest(el, selector) {
    if (!el || typeof el.closest !== 'function') return null;
    try { return el.closest(selector); } catch (_) { return null; }
  }

  function safeQuerySelector(root, selector) {
    if (!root || typeof root.querySelector !== 'function') return null;
    try { return root.querySelector(selector); } catch (_) { return null; }
  }

  function safeQuerySelectorAll(root, selector) {
    if (!root || typeof root.querySelectorAll !== 'function') return [];
    try { return root.querySelectorAll(selector) || []; } catch (_) { return []; }
  }

  function getComputed(el) {
    if (!el) return null;
    try {
      if (typeof global.getComputedStyle === 'function') {
        return global.getComputedStyle(el);
      }
    } catch (_) {}
    return null;
  }

  function isElementConnected(el) {
    if (!el) return false;
    if (typeof el.isConnected === 'boolean') return el.isConnected;
    var cur = el;
    while (cur) {
      if (cur === doc || cur === doc.documentElement || cur === doc.body) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  function isMotionPaused() {
    try {
      if (global.__agDomScheduler && typeof global.__agDomScheduler.isMotionPaused === 'function') {
        if (global.__agDomScheduler.isMotionPaused()) return true;
      }
    } catch (_) {}
    try {
      var rootCls = doc.documentElement && doc.documentElement.classList;
      if (rootCls && (rootCls.contains('agy-drawer-dragging') || rootCls.contains('agy-sheet-dragging'))) {
        return true;
      }
    } catch (_) {}
    return false;
  }

  function isChatStreamNode(node) {
    try {
      if (global.__agDomScheduler && typeof global.__agDomScheduler.isChatStreamNode === 'function') {
        return Boolean(global.__agDomScheduler.isChatStreamNode(node));
      }
    } catch (_) {}
    return false;
  }

  function isPureMessageStreamNode(node) {
    var cur = node;
    var depth = 0;
    while (cur && cur.nodeType === 1 && depth < 14) {
      var tid = getAttr(cur, 'data-testid');
      if (tid) {
        if (PURE_MESSAGE_STREAM_TESTIDS[tid]) return true;
        if (tid === 'conversation-list-sidebar' || tid === 'bottom-terminal-panel' || tid === 'conversation-navigator') {
          return false;
        }
      }
      cur = cur.parentElement;
      depth++;
    }
    return false;
  }

  function scheduleMicrotask(fn) {
    if (typeof global.queueMicrotask === 'function') {
      global.queueMicrotask(fn);
      return;
    }
    if (typeof Promise === 'function' && typeof Promise.resolve === 'function') {
      Promise.resolve().then(fn);
      return;
    }
    if (typeof global.setTimeout === 'function') {
      global.setTimeout(fn, 0);
    } else {
      fn();
    }
  }

  function requestFrame(fn) {
    if (typeof global.requestAnimationFrame === 'function') {
      return global.requestAnimationFrame(fn);
    }
    if (typeof global.setTimeout === 'function') {
      return global.setTimeout(fn, 16);
    }
    fn();
    return 0;
  }

  function cancelFrame(id) {
    if (!id) return;
    if (typeof global.cancelAnimationFrame === 'function') {
      try { global.cancelAnimationFrame(id); } catch (_) {}
      return;
    }
    if (typeof global.clearTimeout === 'function') {
      try { global.clearTimeout(id); } catch (_) {}
    }
  }

  function installStyles() {
    if (safeQuerySelector(doc, 'style[' + STYLE_ATTR + '="' + STYLE_VAL + '"]')) return;
    var head = doc.head || doc.documentElement;
    if (!head || typeof doc.createElement !== 'function') return;
    var style = doc.createElement('style');
    style.setAttribute(STYLE_ATTR, STYLE_VAL);
    style.textContent = [
      'input[' + ENHANCED_ATTR + '="1"]::-webkit-search-cancel-button,',
      'input[' + ENHANCED_ATTR + '="1"]::-webkit-search-decoration,',
      'input[' + ENHANCED_ATTR + '="1"]::-webkit-search-results-button,',
      'input[' + ENHANCED_ATTR + '="1"]::-webkit-search-results-decoration,',
      'input[type="search"].agy-picker-search::-webkit-search-cancel-button {',
      '  -webkit-appearance: none;',
      '  appearance: none;',
      '  display: none;',
      '}',
      '[' + HOST_ATTR + '="1"] {',
      '  position: relative !important;',
      '}',
      'input[' + ENHANCED_ATTR + '="1"][' + PAD_ATTR + '="1"]:not([' + DIR_ATTR + '="rtl"]) {',
      '  padding-right: ' + PAD_NORMAL + 'px !important;',
      '}',
      'input[' + ENHANCED_ATTR + '="1"][' + PAD_ATTR + '="1"][' + COMPACT_ATTR + '="1"]:not([' + DIR_ATTR + '="rtl"]) {',
      '  padding-right: ' + PAD_COMPACT + 'px !important;',
      '}',
      'input[' + ENHANCED_ATTR + '="1"][' + PAD_ATTR + '="1"][' + SPINNER_ATTR + '="1"]:not([' + DIR_ATTR + '="rtl"]) {',
      '  padding-right: ' + PAD_SPINNER + 'px !important;',
      '}',
      'input[' + ENHANCED_ATTR + '="1"][' + PAD_ATTR + '="1"][' + DIR_ATTR + '="rtl"] {',
      '  padding-left: ' + PAD_NORMAL + 'px !important;',
      '}',
      'input[' + ENHANCED_ATTR + '="1"][' + PAD_ATTR + '="1"][' + DIR_ATTR + '="rtl"][' + COMPACT_ATTR + '="1"] {',
      '  padding-left: ' + PAD_COMPACT + 'px !important;',
      '}',
      'input[' + ENHANCED_ATTR + '="1"][' + PAD_ATTR + '="1"][' + DIR_ATTR + '="rtl"][' + SPINNER_ATTR + '="1"] {',
      '  padding-left: ' + PAD_SPINNER + 'px !important;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"] {',
      '  position: absolute;',
      '  top: 0;',
      '  bottom: 0;',
      '  right: 4px;',
      '  margin-top: auto;',
      '  margin-bottom: auto;',
      '  width: 28px !important;',
      '  height: 28px !important;',
      '  min-width: 28px !important;',
      '  min-height: 28px !important;',
      '  padding: 0 !important;',
      '  border: none;',
      '  border-radius: 9999px !important;',
      '  background: transparent;',
      '  color: var(--muted-foreground, #706e6c);',
      '  display: inline-flex;',
      '  align-items: center;',
      '  justify-content: center;',
      '  cursor: pointer;',
      '  z-index: 3;',
      '  box-sizing: border-box;',
      '  line-height: 1;',
      '  touch-action: manipulation;',
      '  user-select: none;',
      '  -webkit-user-select: none;',
      '  -webkit-tap-highlight-color: transparent;',
      '  transition: background-color 120ms ease, color 120ms ease, opacity 120ms ease, transform 110ms ease;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-hidden="1"] {',
      '  display: none !important;',
      '  visibility: hidden !important;',
      '  pointer-events: none !important;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-compact="1"] {',
      '  width: 24px !important;',
      '  height: 24px !important;',
      '  min-width: 24px !important;',
      '  min-height: 24px !important;',
      '  right: 2px;',
      '}',
      '@media (pointer: coarse) {',
      '  button.agy-sc-btn[data-agy="' + BTN_VAL + '"]::after {',
      '    content: "";',
      '    position: absolute;',
      '    inset: -8px;',
      '  }',
      '  button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-compact="1"]::after {',
      '    inset: -10px;',
      '  }',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-spinner="1"] {',
      '  right: 28px;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-dir="rtl"] {',
      '  right: auto;',
      '  left: 4px;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-dir="rtl"][data-agy-sc-spinner="1"] {',
      '  left: 28px;',
      '}',
      'html.dark .agy-sc-btn,',
      'body.theme-dark .agy-sc-btn,',
      'body.dark .agy-sc-btn {',
      '  color: var(--muted-foreground, #9aa0a6);',
      '}',
      '@media (hover: hover) {',
      '  .agy-sc-btn:hover {',
      '    color: var(--foreground, #1f1f1f);',
      '    background: var(--secondary, rgba(128, 128, 128, 0.14));',
      '  }',
      '  html.dark .agy-sc-btn:hover,',
      '  body.theme-dark .agy-sc-btn:hover,',
      '  body.dark .agy-sc-btn:hover {',
      '    color: var(--foreground, #e3e3e3);',
      '    background: var(--secondary, rgba(255, 255, 255, 0.12));',
      '  }',
      '}',
      '.agy-sc-btn:active,',
      '.agy-sc-btn.agy-touch-pressed {',
      '  transform: scale(0.92);',
      '  color: var(--foreground, #1f1f1f);',
      '  background: var(--secondary, rgba(128, 128, 128, 0.2));',
      '}',
      'html.dark .agy-sc-btn:active,',
      'html.dark .agy-sc-btn.agy-touch-pressed,',
      'body.theme-dark .agy-sc-btn:active,',
      'body.theme-dark .agy-sc-btn.agy-touch-pressed,',
      'body.dark .agy-sc-btn:active,',
      'body.dark .agy-sc-btn.agy-touch-pressed {',
      '  color: var(--foreground, #e3e3e3);',
      '  background: var(--secondary, rgba(255, 255, 255, 0.18));',
      '}',
      '.agy-sc-btn:focus-visible {',
      '  outline: 2px solid var(--primary, #3185ff);',
      '  outline-offset: -2px;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"] .agy-sc-icon {',
      '  position: static !important;',
      '  left: auto !important;',
      '  right: auto !important;',
      '  width: 14px !important;',
      '  height: 14px !important;',
      '  display: block !important;',
      '  pointer-events: none !important;',
      '  flex-shrink: 0 !important;',
      '}',
      'button.agy-sc-btn[data-agy="' + BTN_VAL + '"][data-agy-sc-compact="1"] .agy-sc-icon {',
      '  width: 13px !important;',
      '  height: 13px !important;',
      '}',
      '@media (prefers-reduced-motion: reduce) {',
      '  .agy-sc-btn { transition: none !important; }',
      '  .agy-sc-btn:active, .agy-sc-btn.agy-touch-pressed { transform: none !important; }',
      '}'
    ].join('\n');
    head.appendChild(style);
  }

  function isSearchIconElement(el) {
    if (!el || el.nodeType !== 1) return false;
    var cls = getClassStr(el);
    if (cls && (cls.indexOf('search-icon') !== -1 || cls.indexOf('agy-cat-search-icon') !== -1)) {
      return true;
    }
    var tag = (el.tagName || '').toUpperCase();
    if (tag === 'SPAN' && cls && cls.indexOf('google-symbols') !== -1) {
      var txt = (el.textContent || '').trim().toLowerCase();
      if (txt === 'search') return true;
    }
    if (tag === 'SVG' || (tag !== 'INPUT' && tag !== 'BUTTON' && safeQuerySelector(el, 'svg'))) {
      var pathEl = tag === 'SVG' ? safeQuerySelector(el, 'path') : safeQuerySelector(el, 'svg path');
      if (pathEl) {
        var d = getAttr(pathEl, 'd');
        if (d && (d.indexOf(SEARCH_SVG_PREFIX_1) === 0 || d.indexOf(SEARCH_SVG_PREFIX_2) === 0)) {
          return true;
        }
      }
    }
    return false;
  }

  function isCloseIconOnlyButton(btn) {
    if (!btn || btn.nodeType !== 1) return false;
    var txt = (btn.textContent || '').trim().toLowerCase();
    if (txt && txt !== 'close' && txt !== '×' && txt !== '✕' && txt !== 'x') {
      return false;
    }
    if (txt === 'close') {
      var span = safeQuerySelector(btn, '.google-symbols');
      if (span && (span.textContent || '').trim().toLowerCase() === 'close') return true;
    }
    if (txt === '×' || txt === '✕') return true;
    var paths = safeQuerySelectorAll(btn, 'svg path');
    for (var i = 0; i < paths.length; i++) {
      var d = getAttr(paths[i], 'd');
      if (d && (d.indexOf(CLOSE_SVG_PREFIX_1) !== -1 || d.indexOf(CLOSE_SVG_PREFIX_2) !== -1)) {
        return true;
      }
    }
    return false;
  }

  function isFindBarContainer(parent) {
    if (!parent || parent.nodeType !== 1) return false;
    var grand = parent.parentElement;
    if (grand && safeQuerySelector(grand, '[data-testid="find-bar-match-count"]')) {
      return true;
    }
    var btns = safeQuerySelectorAll(parent, 'button[aria-pressed]');
    if (btns && btns.length >= 2) {
      for (var i = 0; i < btns.length; i++) {
        var lbl = (getAttr(btns[i], 'aria-label') || '').toLowerCase();
        if (lbl.indexOf('case') !== -1 || lbl.indexOf('word') !== -1 || lbl.indexOf('regex') !== -1) {
          return true;
        }
      }
    }
    return false;
  }

  function isSearchInput(el) {
    if (!el || el.nodeType !== 1) return false;
    var tag = (el.tagName || '').toUpperCase();
    if (tag !== 'INPUT') return false;

    var override = getAttr(el, OVERRIDE_ATTR).toLowerCase();
    if (override === 'ignore' || override === 'off' || override === 'false') return false;
    if (override === 'force' || override === 'on' || override === 'true') return true;

    var typeAttr = (getAttr(el, 'type') || el.type || 'text').toLowerCase();
    if (!ALLOWED_TYPES[typeAttr]) return false;

    if (el.hidden || hasAttr(el, 'hidden')) return false;
    var cls = getClassStr(el);
    if (cls && (hasClass(el, 'sr-only') || hasClass(el, 'hidden'))) return false;

    var inputMode = (getAttr(el, 'inputmode') || el.inputMode || '').toLowerCase();
    if (REJECTED_INPUT_MODES[inputMode]) return false;

    try {
      if (el.style && el.style.webkitTextSecurity && el.style.webkitTextSecurity !== 'none') {
        return false;
      }
    } catch (_) {}

    if (safeClosest(el, '[data-lexical-editor]')) return false;

    var testId = getAttr(el, 'data-testid');
    var id = el.id || getAttr(el, 'id');
    var name = el.name || getAttr(el, 'name');
    var placeholder = el.placeholder || getAttr(el, 'placeholder');
    var ariaLabel = getAttr(el, 'aria-label');

    // Hard semantic exclusions (API keys, passwords toggled to text, URLs, renames, etc.)
    var idMeta = (testId + ' ' + id + ' ' + name).trim();
    var textMeta = (placeholder + ' ' + ariaLabel).trim();
    if (idMeta && EXPLICIT_EXCLUDE_RE.test(idMeta)) return false;
    if (textMeta && (EXPLICIT_EXCLUDE_RE.test(textMeta) || URL_ONLY_PLACEHOLDER_RE.test(textMeta))) {
      // Allow multilingual search-or-URL inputs (e.g. "Search or enter a URL") when search/filter intent is present
      if (!(SEARCH_TEXT_RE.test(textMeta) || SEARCH_SCRIPT_RE.test(textMeta))) return false;
    }

    // Rule P1: Native search semantics
    if (typeAttr === 'search') return true;
    if (getAttr(el, 'role').toLowerCase() === 'searchbox') return true;
    if (inputMode === 'search') return true;
    if (safeClosest(el, '[role="search"], .search-box, .agy-cat-search-box')) return true;

    // Rule P2: Explicit Paragrav & upstream search/filter attributes & classes
    if (hasAttr(el, 'data-agy-hf-search') ||
        hasAttr(el, 'data-agy-cat-search') ||
        hasAttr(el, 'data-agy-model-filter') ||
        hasAttr(el, 'data-settings-search')) {
      return true;
    }
    if (testId === 'fastpick-input' || safeClosest(el, '[data-testid="fastpick"]')) {
      return true;
    }
    if (testId && SEARCH_ID_RE.test(testId)) return true;
    if (id && SEARCH_ID_RE.test(id)) return true;
    if (name && SEARCH_ID_RE.test(name)) return true;
    if (cls && SEARCH_CLASS_RE.test(cls)) return true;

    var parent = el.parentElement;
    if (parent) {
      var parentTestId = getAttr(parent, 'data-testid');
      if (parentTestId && SEARCH_ID_RE.test(parentTestId)) return true;

      // Rule P3: Locale-independent sibling magnifying-glass search icon or Find bar
      var siblings = parent.children || [];
      if (siblings.length <= 6) {
        for (var i = 0; i < siblings.length; i++) {
          var sib = siblings[i];
          if (!sib || sib === el || getAttr(sib, STYLE_ATTR) === BTN_VAL) continue;
          if (isSearchIconElement(sib)) return true;
        }
      }
      if (isFindBarContainer(parent)) return true;
    }

    // Rule P4: Multilingual placeholder / aria-label search & filter terms
    if (textMeta && (SEARCH_TEXT_RE.test(textMeta) || SEARCH_SCRIPT_RE.test(textMeta))) {
      return true;
    }

    return false;
  }

  function isElementHidden(el) {
    if (!el || el.nodeType !== 1) return true;
    if (el.hidden || hasAttr(el, 'hidden')) return true;
    if (hasClass(el, 'hidden')) return true;
    if (el.style && (el.style.display === 'none' || el.style.visibility === 'hidden')) return true;
    var cs = getComputed(el);
    if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return true;
    return false;
  }

  function isClearButtonElement(btn, input, parent) {
    if (!btn || btn.nodeType !== 1) return false;
    if (getAttr(btn, STYLE_ATTR) === BTN_VAL) return false;
    if (isElementHidden(btn)) return false;

    var testId = getAttr(btn, 'data-testid');
    var cls = getClassStr(btn);
    var ariaLabel = getAttr(btn, 'aria-label');
    var title = getAttr(btn, 'title');
    var rawText = (btn.textContent || '').trim();
    var shortText = rawText.length <= 28 ? rawText : '';

    // Never confuse a modal/bar close button with an input clear button
    if (ariaLabel && MODAL_CLOSE_RE.test(ariaLabel.trim())) return false;
    if (title && MODAL_CLOSE_RE.test(title.trim())) return false;

    if ((testId && CLEAR_ATTR_RE.test(testId)) || (cls && CLEAR_ATTR_RE.test(cls))) {
      return true;
    }

    var labelBlob = (ariaLabel + ' ' + title + ' ' + shortText).trim();
    if (labelBlob && (CLEAR_LABEL_RE.test(labelBlob) || CLEAR_SCRIPT_RE.test(labelBlob))) {
      return true;
    }

    // Locale-independent fallback: a direct sibling close-icon button after `input`
    // inside the same tight wrapper (e.g. localized "Clear search" in any language).
    if (btn.parentElement === parent && isCloseIconOnlyButton(btn)) {
      var afterInput = true;
      if (typeof input.compareDocumentPosition === 'function') {
        afterInput = Boolean(input.compareDocumentPosition(btn) & 4);
      }
      if (afterInput) {
        return true;
      }
    }

    return false;
  }

  function hasUpstreamClearButton(input) {
    if (!input || !input.parentElement) return false;
    var parent = input.parentElement;
    var children = parent.children || [];
    for (var i = 0; i < children.length; i++) {
      var child = children[i];
      if (!child || child === input) continue;
      if (getAttr(child, STYLE_ATTR) === BTN_VAL) continue;

      var tag = (child.tagName || '').toUpperCase();
      if (tag === 'BUTTON' || getAttr(child, 'role') === 'button') {
        if (isClearButtonElement(child, input, parent)) return true;
      } else if ((tag === 'SPAN' || tag === 'DIV') && (child.children && child.children.length === 1)) {
        var nested = child.children[0];
        if (nested && ((nested.tagName || '').toUpperCase() === 'BUTTON' || getAttr(nested, 'role') === 'button')) {
          // Skip chip containers placed before the input (e.g. category chips in customizations search)
          var afterInput = true;
          if (typeof input.compareDocumentPosition === 'function') {
            afterInput = Boolean(input.compareDocumentPosition(child) & 4);
          }
          if (afterInput && isClearButtonElement(nested, input, parent)) return true;
        }
      }
    }
    return false;
  }

  function hasRightAbsoluteSpinner(input, host) {
    if (!host || !host.children) return false;
    var children = host.children;
    for (var i = 0; i < children.length; i++) {
      var ch = children[i];
      if (!ch || ch === input) continue;
      if (getAttr(ch, STYLE_ATTR) === BTN_VAL) continue;
      var tag = (ch.tagName || '').toUpperCase();
      if (tag === 'BUTTON') continue;
      if (isElementHidden(ch)) continue;
      var cls = getClassStr(ch);
      if (cls && cls.indexOf('absolute') !== -1 && (cls.indexOf('right-') !== -1 || cls.indexOf('end-') !== -1)) {
        if (!isSearchIconElement(ch)) {
          return true;
        }
      }
    }
    return false;
  }

  function resolveHostElement(input) {
    var cur = input ? input.parentElement : null;
    while (cur && cur !== doc.body && cur !== doc.documentElement) {
      var cs = getComputed(cur);
      if (cs && cs.display === 'contents') {
        cur = cur.parentElement;
        continue;
      }
      return cur;
    }
    return null;
  }

  function needsCoordinateAnchoring(input, host) {
    if (!input || !host) return false;
    if (input.parentElement !== host) return true;
    var children = host.children || [];
    for (var i = 0; i < children.length; i++) {
      var ch = children[i];
      if (!ch || ch === input) continue;
      if (getAttr(ch, STYLE_ATTR) === BTN_VAL) continue;
      if (isElementHidden(ch)) continue;

      // Left-side decorative search icon or absolute overlay does not shift input's right edge
      var cls = getClassStr(ch);
      var cs = getComputed(ch);
      if ((cs && (cs.position === 'absolute' || cs.position === 'fixed')) ||
          (cls && cls.indexOf('absolute') !== -1)) {
        continue;
      }

      // Check if this flow sibling sits after `input` (e.g. HF Search button, dictation chevron,
      // Find-bar Kee toggles) OR if host is a vertical stack (flex-col / block children above/below)
      if (typeof input.compareDocumentPosition === 'function' && (input.compareDocumentPosition(ch) & 4)) {
        return true;
      }
      if (isSearchIconElement(ch)) {
        continue;
      }
      // Any non-icon flow sibling before input (e.g. header in modSec / pHead / flags_search)
      // means input may be vertically offset inside host.
      return true;
    }
    return false;
  }

  function ensureHostPositioned(host) {
    if (!host) return;
    if (getAttr(host, HOST_ATTR) === '1') return;
    var cs = getComputed(host);
    var pos = cs ? cs.position : (host.style ? host.style.position : '');
    if (!pos || pos === 'static') {
      host.setAttribute(HOST_ATTR, '1');
    }
  }

  function retainHostPositioning(host) {
    if (!host) return;
    var count = hostRefCounts ? (hostRefCounts.get(host) || 0) : 0;
    if (count === 0) {
      ensureHostPositioned(host);
    }
    if (hostRefCounts) hostRefCounts.set(host, count + 1);
  }

  function releaseHostPositioning(host) {
    if (!host || !hostRefCounts) return;
    var count = hostRefCounts.get(host) || 0;
    if (count <= 1) {
      hostRefCounts.delete(host);
      try { host.removeAttribute(HOST_ATTR); } catch (_) {}
    } else {
      hostRefCounts.set(host, count - 1);
    }
  }

  function getNativeValueSetter(input) {
    try {
      var proto = (global.HTMLInputElement && global.HTMLInputElement.prototype) ||
        (Object.getPrototypeOf ? Object.getPrototypeOf(input) : null);
      if (proto) {
        var desc = Object.getOwnPropertyDescriptor(proto, 'value');
        if (desc && typeof desc.set === 'function') {
          return desc.set;
        }
      }
    } catch (_) {}
    return null;
  }

  function captureRefocusSelector(input) {
    if (!input) return '';
    if (hasAttr(input, 'data-agy-hf-search')) return '[data-agy-hf-search="1"]';
    if (hasAttr(input, 'data-agy-cat-search')) return '[data-agy-cat-search="1"]';
    if (hasAttr(input, 'data-agy-model-filter')) return '[data-agy-model-filter="1"]';
    var tid = getAttr(input, 'data-testid');
    if (tid) return '[data-testid="' + tid.replace(/"/g, '\\"') + '"]';
    var focusId = getAttr(input, 'data-agy-focus-id');
    if (focusId) return '[data-agy-focus-id="' + focusId.replace(/"/g, '\\"') + '"]';
    if (input.id) return '#' + String(input.id).replace(/([^\w-])/g, '\\$1');
    return '';
  }

  function focusInputSafe(el) {
    if (!el || !isElementConnected(el)) return;
    try {
      if (doc.activeElement !== el && typeof el.focus === 'function') {
        el.focus({ preventScroll: true });
      }
    } catch (_) {
      try { if (typeof el.focus === 'function') el.focus(); } catch (__) {}
    }
    try {
      if (typeof el.setSelectionRange === 'function') {
        el.setSelectionRange(0, 0);
      }
    } catch (_) {}
  }

  function clearSearchInput(input) {
    if (!input || input.disabled || input.readOnly) return false;
    var prevValue = String(input.value || '');
    var refocusSel = captureRefocusSelector(input);

    var nativeSetter = getNativeValueSetter(input);
    if (nativeSetter) {
      try {
        nativeSetter.call(input, '');
      } catch (_) {
        input.value = '';
      }
    } else {
      input.value = '';
    }

    // Reset selection to (0, 0) immediately so Android IME cleanly drops any
    // active composing span before input/change listeners observe the empty value.
    try {
      if (typeof input.setSelectionRange === 'function') {
        input.setSelectionRange(0, 0);
      }
    } catch (_) {}

    // Ensure React 16/17/18 _valueTracker always observes the transition prevValue -> ''
    try {
      var tracker = input._valueTracker;
      if (tracker && typeof tracker.setValue === 'function') {
        tracker.setValue(prevValue);
      }
    } catch (_) {}

    // Dispatch bubbling InputEvent('input') and Event('change')
    var inputEv = null;
    try {
      if (typeof global.InputEvent === 'function') {
        inputEv = new global.InputEvent('input', {
          bubbles: true,
          cancelable: false,
          composed: true,
          inputType: 'deleteContentBackward',
          data: null
        });
      }
    } catch (_) {
      inputEv = null;
    }
    if (!inputEv && typeof global.Event === 'function') {
      inputEv = new global.Event('input', { bubbles: true, cancelable: false, composed: true });
    }
    if (inputEv && typeof input.dispatchEvent === 'function') {
      try { input.dispatchEvent(inputEv); } catch (_) {}
    }

    if (isElementConnected(input) && typeof global.Event === 'function' && typeof input.dispatchEvent === 'function') {
      try {
        input.dispatchEvent(new global.Event('change', { bubbles: true, cancelable: false, composed: true }));
      } catch (_) {}
    }

    clearsPerformed++;

    // Keep focus on the input (or its freshly rerendered replacement in vanilla modals)
    if (isElementConnected(input)) {
      focusInputSafe(input);
      syncInput(input);
    } else if (refocusSel) {
      var replacement = safeQuerySelector(doc, refocusSel);
      if (replacement) {
        focusInputSafe(replacement);
        syncInput(replacement);
      }
    }

    scheduleMicrotask(function () {
      if (destroyed) return;
      if (isElementConnected(input)) {
        syncInput(input);
      } else if (refocusSel) {
        var repl = safeQuerySelector(doc, refocusSel);
        if (repl) {
          focusInputSafe(repl);
          syncInput(repl);
        }
      }
      pruneDetached();
    });

    return true;
  }

  function createClearButton(input) {
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-sc-btn';
    btn.setAttribute(STYLE_ATTR, BTN_VAL);
    btn.setAttribute('aria-label', 'Clear search');
    btn.setAttribute('title', 'Clear search');
    btn.setAttribute('tabindex', '-1');
    btn.setAttribute('data-agy-sc-hidden', '1');
    btn.setAttribute('data-agy-no-swipe-dismiss', '1');
    btn.setAttribute('data-agy-no-drawer-swipe', '1');

    var svgNS = 'http://www.w3.org/2000/svg';
    if (typeof doc.createElementNS === 'function') {
      var svg = doc.createElementNS(svgNS, 'svg');
      svg.setAttribute('class', 'agy-sc-icon');
      svg.setAttribute('viewBox', '0 0 16 16');
      svg.setAttribute('fill', 'none');
      svg.setAttribute('aria-hidden', 'true');
      var path = doc.createElementNS(svgNS, 'path');
      path.setAttribute('d', 'M4.25 4.25L11.75 11.75M11.75 4.25L4.25 11.75');
      path.setAttribute('stroke', 'currentColor');
      path.setAttribute('stroke-width', '1.9');
      path.setAttribute('stroke-linecap', 'round');
      svg.appendChild(path);
      btn.appendChild(svg);
    } else {
      btn.textContent = '\u00d7';
    }

    function preventBlur(ev) {
      if (!ev) return;
      if (typeof ev.preventDefault === 'function') ev.preventDefault();
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
    }

    if (typeof btn.addEventListener === 'function') {
      btn.addEventListener('pointerdown', preventBlur, false);
      btn.addEventListener('mousedown', preventBlur, false);
      btn.addEventListener('click', function (ev) {
        if (ev) {
          if (typeof ev.preventDefault === 'function') ev.preventDefault();
          if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
        }
        clearSearchInput(input);
      }, false);
    }

    return btn;
  }

  function positionEntry(entry) {
    if (!entry || !entry.active) return;
    var input = entry.input;
    var btn = entry.btn;
    var host = entry.host;
    if (!input || !btn || !host || !isElementConnected(input) || !isElementConnected(btn)) return;

    // Defensively keep attributes intact even if host/input underwent dynamic React updates
    if (getAttr(input, ENHANCED_ATTR) !== '1') {
      input.setAttribute(ENHANCED_ATTR, '1');
    }
    ensureHostPositioned(host);

    var cs = getComputed(input);
    var isRtl = Boolean((cs && cs.direction === 'rtl') || getAttr(input, 'dir').toLowerCase() === 'rtl');
    var spinnerPresent = hasRightAbsoluteSpinner(input, host);

    var inHeight = typeof input.offsetHeight === 'number' ? input.offsetHeight : 0;
    var inWidth = typeof input.offsetWidth === 'number' ? input.offsetWidth : 0;
    if (!inHeight && typeof input.getBoundingClientRect === 'function') {
      try {
        var r0 = input.getBoundingClientRect();
        if (r0) {
          inHeight = r0.height || 0;
          inWidth = r0.width || 0;
        }
      } catch (_) {}
    }

    var compact = inHeight > 0 && inHeight <= 30;
    var btnSize = compact ? 24 : 28;
    var inset = compact ? 2 : 4;
    if (spinnerPresent) inset += 24;

    if (compact) {
      btn.setAttribute('data-agy-sc-compact', '1');
      input.setAttribute(COMPACT_ATTR, '1');
    } else {
      btn.removeAttribute('data-agy-sc-compact');
      input.removeAttribute(COMPACT_ATTR);
    }

    if (spinnerPresent) {
      btn.setAttribute('data-agy-sc-spinner', '1');
      input.setAttribute(SPINNER_ATTR, '1');
    } else {
      btn.removeAttribute('data-agy-sc-spinner');
      input.removeAttribute(SPINNER_ATTR);
    }

    if (isRtl) {
      btn.setAttribute('data-agy-sc-dir', 'rtl');
      input.setAttribute(DIR_ATTR, 'rtl');
    } else {
      btn.removeAttribute('data-agy-sc-dir');
      input.removeAttribute(DIR_ATTR);
    }

    // Only apply our padding override if the input's natural trailing padding is
    // smaller than required (or unmeasured in headless DOM), so wider custom
    // padding is never shrunk.
    var requiredPad = spinnerPresent ? PAD_SPINNER : (compact ? PAD_COMPACT : PAD_NORMAL);
    var alreadyPadded = getAttr(input, PAD_ATTR) === '1';
    var existingPadPx = NaN;
    if (!alreadyPadded && cs) {
      var rawPad = isRtl ? cs.paddingLeft : cs.paddingRight;
      if (rawPad) existingPadPx = parseFloat(rawPad);
    }
    if (alreadyPadded || isNaN(existingPadPx) || existingPadPx < requiredPad) {
      input.setAttribute(PAD_ATTR, '1');
    } else {
      input.removeAttribute(PAD_ATTR);
    }

    var useCoords = needsCoordinateAnchoring(input, host);
    entry.coordAnchored = useCoords;

    if (!useCoords) {
      // Pure CSS-anchored inside tight wrapper (zero transform, zero JS geometry drift)
      entry.zeroSizeRetries = 0;
      btn.style.left = '';
      btn.style.top = '';
      btn.style.bottom = '';
      btn.style.right = '';
      btn.style.marginTop = '';
      btn.style.marginBottom = '';
      return;
    }

    // Coordinate-anchored inside multi-child row or vertical stack:
    // prefer offsetLeft/offsetTop when offsetParent === host (immune to ancestor transforms/scale).
    var leftPx = null;
    var topPx = null;
    if (inWidth > 0 && inHeight > 0) {
      if (input.offsetParent === host) {
        var offLeft = typeof input.offsetLeft === 'number' ? input.offsetLeft : 0;
        var offTop = typeof input.offsetTop === 'number' ? input.offsetTop : 0;
        leftPx = isRtl
          ? Math.round(offLeft + inset)
          : Math.round(offLeft + inWidth - btnSize - inset);
        topPx = Math.round(offTop + (inHeight - btnSize) / 2);
      } else if (typeof input.getBoundingClientRect === 'function' && typeof host.getBoundingClientRect === 'function') {
        try {
          var inRect = input.getBoundingClientRect();
          var hostRect = host.getBoundingClientRect();
          if (inRect && hostRect && inRect.width > 0 && inRect.height > 0 && hostRect.width > 0) {
            var borderLeft = host.clientLeft || 0;
            var borderTop = host.clientTop || 0;
            var scrollLeft = host.scrollLeft || 0;
            var scrollTop = host.scrollTop || 0;
            var scaleX = (host.offsetWidth > 0 && hostRect.width > 0) ? (hostRect.width / host.offsetWidth) : 1;
            var scaleY = (host.offsetHeight > 0 && hostRect.height > 0) ? (hostRect.height / host.offsetHeight) : 1;
            if (!isFinite(scaleX) || scaleX <= 0.1) scaleX = 1;
            if (!isFinite(scaleY) || scaleY <= 0.1) scaleY = 1;
            var relLeft = ((inRect.left - hostRect.left) / scaleX) - borderLeft + scrollLeft;
            var relRight = ((inRect.right - hostRect.left) / scaleX) - borderLeft + scrollLeft;
            var relTop = ((inRect.top - hostRect.top) / scaleY) - borderTop + scrollTop;
            var scaledInH = inRect.height / scaleY;
            leftPx = isRtl
              ? Math.round(relLeft + inset)
              : Math.round(relRight - btnSize - inset);
            topPx = Math.round(relTop + (scaledInH - btnSize) / 2);
          }
        } catch (_) {}
      }
    }

    if (leftPx !== null && topPx !== null) {
      entry.zeroSizeRetries = 0;
      if (leftPx < 0) leftPx = 0;
      btn.style.right = 'auto';
      btn.style.bottom = 'auto';
      btn.style.marginTop = '0';
      btn.style.marginBottom = '0';
      btn.style.left = leftPx + 'px';
      btn.style.top = topPx + 'px';
    } else {
      // Fallback when layout metrics aren't computed yet (e.g. headless DOM or pre-layout)
      btn.style.left = '';
      btn.style.top = '';
      btn.style.bottom = '';
      btn.style.right = '';
      btn.style.marginTop = '';
      btn.style.marginBottom = '';
      if (inWidth <= 0 || inHeight <= 0) {
        entry.zeroSizeRetries = (entry.zeroSizeRetries || 0) + 1;
        if (entry.zeroSizeRetries <= 3) {
          scheduleReposition();
        }
      }
    }
  }

  function observeEntryResize(entry) {
    if (!resizeObserver || !entry || entry.observingResize) return;
    try {
      if (entry.input) resizeObserver.observe(entry.input);
      if (entry.host) resizeObserver.observe(entry.host);
      entry.observingResize = true;
    } catch (_) {}
  }

  function unobserveEntryResize(entry) {
    if (!resizeObserver || !entry || !entry.observingResize) return;
    try {
      if (entry.input) resizeObserver.unobserve(entry.input);
      if (entry.host) resizeObserver.unobserve(entry.host);
    } catch (_) {}
    entry.observingResize = false;
  }

  function getEntry(input) {
    if (!input) return null;
    if (entriesMap) return entriesMap.get(input) || null;
    for (var i = 0; i < trackedList.length; i++) {
      if (trackedList[i].input === input) return trackedList[i];
    }
    return null;
  }

  function removeEntry(entry) {
    if (!entry) return;
    unobserveEntryResize(entry);
    if (entry.btn && entry.btn.parentNode) {
      try { entry.btn.parentNode.removeChild(entry.btn); } catch (_) {}
    }
    if (entry.input) {
      try {
        entry.input.removeAttribute(ENHANCED_ATTR);
        entry.input.removeAttribute(ACTIVE_ATTR);
        entry.input.removeAttribute(PAD_ATTR);
        entry.input.removeAttribute(COMPACT_ATTR);
        entry.input.removeAttribute(SPINNER_ATTR);
        entry.input.removeAttribute(DIR_ATTR);
      } catch (_) {}
      if (entriesMap) entriesMap.delete(entry.input);
    }
    if (entry.host) {
      releaseHostPositioning(entry.host);
    }
    var idx = trackedList.indexOf(entry);
    if (idx !== -1) trackedList.splice(idx, 1);
    entry.active = false;
  }

  function pruneDetached() {
    for (var i = trackedList.length - 1; i >= 0; i--) {
      var entry = trackedList[i];
      if (!entry || !entry.input || !isElementConnected(entry.input) || !isElementConnected(entry.host)) {
        removeEntry(entry);
      }
    }
  }

  function ensureEntry(input) {
    var existing = getEntry(input);
    var host = resolveHostElement(input);
    if (!host) {
      if (existing) removeEntry(existing);
      return null;
    }

    if (existing) {
      if (existing.host !== host) {
        releaseHostPositioning(existing.host);
        unobserveEntryResize(existing);
        existing.host = host;
        retainHostPositioning(host);
        if (existing.btn && existing.btn.parentNode !== host) {
          host.appendChild(existing.btn);
        }
      } else if (existing.btn && existing.btn.parentNode !== host) {
        host.appendChild(existing.btn);
      }
      return existing;
    }

    installStyles();
    input.setAttribute(ENHANCED_ATTR, '1');
    retainHostPositioning(host);

    var btn = createClearButton(input);
    host.appendChild(btn);

    var entry = {
      input: input,
      host: host,
      btn: btn,
      active: false,
      coordAnchored: false,
      observingResize: false,
      zeroSizeRetries: 0
    };
    if (entriesMap) entriesMap.set(input, entry);
    trackedList.push(entry);
    return entry;
  }

  function setEntryVisible(entry, visible) {
    if (!entry || !entry.input || !entry.btn) return;
    if (visible) {
      entry.active = true;
      entry.zeroSizeRetries = 0;
      entry.btn.removeAttribute('data-agy-sc-hidden');
      entry.input.setAttribute(ACTIVE_ATTR, '1');
      positionEntry(entry);
      if (entry.coordAnchored) {
        observeEntryResize(entry);
      } else {
        unobserveEntryResize(entry);
      }
    } else {
      entry.active = false;
      entry.zeroSizeRetries = 0;
      entry.btn.setAttribute('data-agy-sc-hidden', '1');
      if (entry.btn.classList) {
        try {
          entry.btn.classList.remove('agy-touch-pressed');
          entry.btn.classList.remove('agy-touch-drag-canceled');
        } catch (_) {}
      }
      entry.input.removeAttribute(ACTIVE_ATTR);
      entry.input.removeAttribute(PAD_ATTR);
      entry.input.removeAttribute(COMPACT_ATTR);
      entry.input.removeAttribute(SPINNER_ATTR);
      entry.input.removeAttribute(DIR_ATTR);
      unobserveEntryResize(entry);
    }
  }

  function syncInput(input) {
    if (destroyed || !input || input.nodeType !== 1) return false;
    if (!isElementConnected(input)) {
      var detached = getEntry(input);
      if (detached) removeEntry(detached);
      return false;
    }

    if (!isSearchInput(input)) {
      var prev = getEntry(input);
      if (prev) removeEntry(prev);
      return false;
    }

    var val = String(input.value || '');
    var canShow = val.length > 0 && !input.disabled && !input.readOnly && !isElementHidden(input);
    if (canShow && hasUpstreamClearButton(input)) {
      canShow = false;
    }

    var entry = getEntry(input);
    if (!canShow) {
      if (entry) {
        setEntryVisible(entry, false);
      } else {
        // Still mark enhanced so native WebView -webkit-search-cancel-button stays hidden
        installStyles();
        input.setAttribute(ENHANCED_ATTR, '1');
      }
      return false;
    }

    entry = ensureEntry(input);
    if (!entry) return false;
    setEntryVisible(entry, true);
    return true;
  }

  function syncTrackedEntries() {
    if (destroyed) return;
    pruneDetached();
    var snapshot = trackedList.slice();
    for (var i = 0; i < snapshot.length; i++) {
      if (snapshot[i] && snapshot[i].input) {
        syncInput(snapshot[i].input);
      }
    }
  }

  function repositionAll() {
    if (destroyed || trackedList.length === 0) return;
    if (isMotionPaused()) {
      repositionDirtyDuringMotion = true;
      scheduleDeferredMotionResume();
      return;
    }
    pruneDetached();
    var snapshot = trackedList.slice();
    for (var i = 0; i < snapshot.length; i++) {
      var entry = snapshot[i];
      if (entry && entry.active) {
        if (hasUpstreamClearButton(entry.input) || !String(entry.input.value || '').length || entry.input.disabled || entry.input.readOnly || isElementHidden(entry.input)) {
          setEntryVisible(entry, false);
        } else {
          positionEntry(entry);
        }
      }
    }
  }

  function hasActiveEntry() {
    for (var i = 0; i < trackedList.length; i++) {
      if (trackedList[i].active) return true;
    }
    return false;
  }

  function scheduleReposition() {
    if (destroyed || pendingRepositionRaf || !hasActiveEntry()) return;
    pendingRepositionRaf = requestFrame(function () {
      pendingRepositionRaf = 0;
      repositionAll();
    });
  }

  function scanRoot(root) {
    if (destroyed) return 0;
    var target = root || doc;
    var found = 0;
    if (target.nodeType === 1 && (target.tagName || '').toUpperCase() === 'INPUT') {
      if (isSearchInput(target)) {
        found++;
        syncInput(target);
      }
      return found;
    }
    var inputs = safeQuerySelectorAll(target, 'input');
    for (var i = 0; i < inputs.length; i++) {
      var inp = inputs[i];
      if (isSearchInput(inp)) {
        found++;
        syncInput(inp);
      }
    }
    pruneDetached();
    return found;
  }

  function scheduleDeferredMotionResume() {
    if (pendingMotionPollTimer || destroyed) return;
    if (typeof global.setTimeout !== 'function') return;
    pendingMotionPollTimer = global.setTimeout(function () {
      pendingMotionPollTimer = 0;
      if (destroyed) return;
      if (isMotionPaused()) {
        scheduleDeferredMotionResume();
        return;
      }
      if (scanDirtyDuringMotion) {
        scanDirtyDuringMotion = false;
        scanRoot(doc);
      }
      if (repositionDirtyDuringMotion) {
        repositionDirtyDuringMotion = false;
        repositionAll();
      }
    }, 120);
  }

  function nodeContainsInput(node) {
    if (!node || node.nodeType !== 1) return false;
    if ((node.tagName || '').toUpperCase() === 'INPUT') return true;
    if (node.childElementCount === 0) return false;
    return Boolean(safeQuerySelector(node, 'input'));
  }

  function onMutations(records) {
    if (destroyed || !records || !records.length) return;
    if (isMotionPaused()) {
      scanDirtyDuringMotion = true;
      scheduleDeferredMotionResume();
      return;
    }

    var inputsToSync = [];
    var needsTrackedRefresh = false;
    var lastIgnoredTarget = null;
    var hasTracked = trackedList.length > 0;

    for (var i = 0; i < records.length; i++) {
      var rec = records[i];
      if (!rec) continue;

      var added = rec.addedNodes;
      var addedLen = added ? added.length : 0;
      var removed = rec.removedNodes;
      var remLen = removed ? removed.length : 0;

      // Fast-path: skip text-node-only mutations before any ancestor checks
      var hasAddedElem = false;
      for (var ae = 0; ae < addedLen; ae++) {
        if (added[ae] && added[ae].nodeType === 1) { hasAddedElem = true; break; }
      }
      var hasRemovedElem = false;
      if (hasTracked && remLen > 0) {
        for (var re = 0; re < remLen; re++) {
          if (removed[re] && removed[re].nodeType === 1) { hasRemovedElem = true; break; }
        }
      }
      if (!hasAddedElem && !hasRemovedElem) continue;

      var target = rec.target;
      if (target && target === lastIgnoredTarget) continue;

      var inPureMessageStream = false;
      if (target && target.nodeType === 1) {
        var targetAgy = getAttr(target, STYLE_ATTR);
        if (targetAgy === BTN_VAL || targetAgy === STYLE_VAL) {
          lastIgnoredTarget = target;
          continue;
        }
        if (isChatStreamNode(target) && isPureMessageStreamNode(target)) {
          inPureMessageStream = true;
        }
      }

      if (hasAddedElem) {
        var sawRelevantAdded = false;
        for (var a = 0; a < addedLen; a++) {
          var an = added[a];
          if (!an || an.nodeType !== 1) continue;
          var anAgy = getAttr(an, STYLE_ATTR);
          if (anAgy === BTN_VAL || anAgy === STYLE_VAL) continue;

          var tagA = (an.tagName || '').toUpperCase();
          if (tagA === 'INPUT') {
            sawRelevantAdded = true;
            inputsToSync.push(an);
            continue;
          }
          if (STREAMING_SKIP_TAGS[tagA]) {
            // Inline prose/icon tags never contain search inputs; only refresh tracked
            // entries if a span wrapper (e.g. upstream clear button) changed inside a non-stream parent.
            if (!inPureMessageStream && hasTracked && tagA === 'SPAN') {
              needsTrackedRefresh = true;
              sawRelevantAdded = true;
            }
            continue;
          }
          if (inPureMessageStream) {
            continue;
          }
          if (isChatStreamNode(an) && isPureMessageStreamNode(an)) {
            continue;
          }

          if (nodeContainsInput(an)) {
            sawRelevantAdded = true;
            var nested = safeQuerySelectorAll(an, 'input');
            for (var n = 0; n < nested.length; n++) {
              inputsToSync.push(nested[n]);
            }
          } else if (hasTracked && (tagA === 'BUTTON' || tagA === 'DIV' || tagA === 'SPAN')) {
            sawRelevantAdded = true;
            needsTrackedRefresh = true;
          }
        }
        if (inPureMessageStream && !sawRelevantAdded && !hasRemovedElem) {
          lastIgnoredTarget = target;
          continue;
        }
      }

      if (hasRemovedElem && !inPureMessageStream) {
        for (var r = 0; r < remLen; r++) {
          var rn = removed[r];
          if (!rn || rn.nodeType !== 1) continue;
          if (getAttr(rn, STYLE_ATTR) === BTN_VAL) continue;
          needsTrackedRefresh = true;
          break;
        }
      }
    }

    if (inputsToSync.length > 0) {
      for (var k = 0; k < inputsToSync.length; k++) {
        syncInput(inputsToSync[k]);
      }
      scheduleMicrotask(function () {
        if (destroyed) return;
        for (var m = 0; m < inputsToSync.length; m++) {
          if (isElementConnected(inputsToSync[m])) {
            syncInput(inputsToSync[m]);
          }
        }
      });
    }

    if (needsTrackedRefresh) {
      syncTrackedEntries();
    }
  }

  function addDocListener(target, type, handler, opts) {
    if (!target || typeof target.addEventListener !== 'function') return;
    target.addEventListener(type, handler, opts);
    domListeners.push({ target: target, type: type, handler: handler, opts: opts });
  }

  function handleTargetInputEvent(ev) {
    var target = ev && ev.target;
    if (!target || target.nodeType !== 1 || (target.tagName || '').toUpperCase() !== 'INPUT') return;
    if (!isSearchInput(target)) {
      var prev = getEntry(target);
      if (prev) removeEntry(prev);
      return;
    }
    syncInput(target);
    // Re-check in microtask in case React commits an upstream sibling clear button
    // or modifies the input value asynchronously right after the event.
    scheduleMicrotask(function () {
      if (!destroyed && isElementConnected(target)) {
        syncInput(target);
      }
    });
  }

  function handleKeySync(ev) {
    var target = ev && ev.target;
    if (!target || target.nodeType !== 1 || (target.tagName || '').toUpperCase() !== 'INPUT') return;
    if (!getEntry(target) && !isSearchInput(target)) return;
    scheduleMicrotask(function () {
      if (!destroyed && isElementConnected(target)) {
        syncInput(target);
      }
    });
  }

  function handleGlobalClickSync() {
    if (destroyed || !hasActiveEntry()) return;
    if (isMotionPaused()) {
      scanDirtyDuringMotion = true;
      scheduleDeferredMotionResume();
      return;
    }
    if (pendingClickSyncRaf) return;
    pendingClickSyncRaf = requestFrame(function () {
      pendingClickSyncRaf = 0;
      if (destroyed) return;
      if (isMotionPaused()) {
        scanDirtyDuringMotion = true;
        scheduleDeferredMotionResume();
        return;
      }
      syncTrackedEntries();
    });
  }

  function armObservers() {
    var root = doc.body || doc.documentElement;
    if (!root) {
      addDocListener(doc, 'DOMContentLoaded', function () {
        if (destroyed) return;
        installStyles();
        armObservers();
        scanRoot(doc);
      }, { once: true });
      return;
    }

    if (typeof global.ResizeObserver === 'function' && !resizeObserver) {
      try {
        resizeObserver = new global.ResizeObserver(function () {
          scheduleReposition();
        });
      } catch (_) {
        resizeObserver = null;
      }
    }

    var MO = global.MutationObserver || (typeof MutationObserver === 'function' ? MutationObserver : null);
    if (typeof MO === 'function' && !observer) {
      observer = new MO(onMutations);
      observer.observe(root, { childList: true, subtree: true });
    }
  }

  installStyles();

  // Bubble-phase delegated listeners run AFTER React #root listeners, so any
  // synchronous upstream clear button rendered by React is already in the DOM!
  addDocListener(doc, 'input', handleTargetInputEvent, false);
  addDocListener(doc, 'change', handleTargetInputEvent, false);
  addDocListener(doc, 'focusin', handleTargetInputEvent, false);
  addDocListener(doc, 'focusout', handleKeySync, false);
  addDocListener(doc, 'compositionend', handleTargetInputEvent, false);
  addDocListener(doc, 'paste', handleKeySync, false);
  addDocListener(doc, 'cut', handleKeySync, false);
  addDocListener(doc, 'keydown', handleKeySync, false);
  addDocListener(doc, 'click', handleGlobalClickSync, false);
  addDocListener(global, 'resize', scheduleReposition, { passive: true });
  if (global.visualViewport && typeof global.visualViewport.addEventListener === 'function') {
    addDocListener(global.visualViewport, 'resize', scheduleReposition, { passive: true });
  }

  armObservers();
  if (doc.body || doc.documentElement) {
    scanRoot(doc);
  }

  function destroy() {
    destroyed = true;
    if (pendingMotionPollTimer && typeof global.clearTimeout === 'function') {
      global.clearTimeout(pendingMotionPollTimer);
      pendingMotionPollTimer = 0;
    }
    if (pendingRepositionRaf) {
      cancelFrame(pendingRepositionRaf);
      pendingRepositionRaf = 0;
    }
    if (pendingClickSyncRaf) {
      cancelFrame(pendingClickSyncRaf);
      pendingClickSyncRaf = 0;
    }
    if (observer) {
      try { observer.disconnect(); } catch (_) {}
      observer = null;
    }
    if (resizeObserver) {
      try { resizeObserver.disconnect(); } catch (_) {}
      resizeObserver = null;
    }
    for (var i = 0; i < domListeners.length; i++) {
      var rec = domListeners[i];
      if (rec && rec.target && typeof rec.target.removeEventListener === 'function') {
        try { rec.target.removeEventListener(rec.type, rec.handler, rec.opts); } catch (_) {}
      }
    }
    domListeners = [];
    for (var j = trackedList.length - 1; j >= 0; j--) {
      removeEntry(trackedList[j]);
    }
    var styleEl = safeQuerySelector(doc, 'style[' + STYLE_ATTR + '="' + STYLE_VAL + '"]');
    if (styleEl && styleEl.parentNode) {
      try { styleEl.parentNode.removeChild(styleEl); } catch (_) {}
    }
    try { delete global.__agSearchClear; } catch (_) { global.__agSearchClear = null; }
  }

  function getStats() {
    pruneDetached();
    var active = 0;
    for (var i = 0; i < trackedList.length; i++) {
      if (trackedList[i].active) active++;
    }
    return {
      trackedCount: trackedList.length,
      activeCount: active,
      clearsPerformed: clearsPerformed
    };
  }

  var api = {
    installed: true,
    isSearchInput: isSearchInput,
    hasUpstreamClearButton: hasUpstreamClearButton,
    clearInput: clearSearchInput,
    syncInput: syncInput,
    scan: scanRoot,
    repositionAll: repositionAll,
    getStats: getStats,
    destroy: destroy
  };

  global.__agSearchClear = api;
  return api;
}

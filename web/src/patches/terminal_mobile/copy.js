/**
 * patches/terminal_mobile/copy.js - Clean terminal buffer text extraction
 * (Closure-minified xterm.js safe, joining soft-wrapped rows), smart quick-copy
 * chip detection (device codes, URLs), keyboard dismissal, and an optional
 * full-output Select & Copy bottom sheet.
 */

var activeCopyModal = null;

/**
 * Dismisses terminal focus and Android soft keyboard (IME) reliably so selection
 * handles or the Select & Copy sheet are never obscured by Gboard.
 */
function blurTerminalAndKeyboard(term) {
  try {
    if (term && typeof term.blur === 'function') {
      term.blur();
    }
  } catch (_) {}
  try {
    if (term && term.textarea && typeof term.textarea.blur === 'function') {
      term.textarea.blur();
    }
  } catch (_) {}
  try {
    var ae = document && document.activeElement;
    if (ae && ae !== document.body && ae !== document.documentElement && typeof ae.blur === 'function') {
      ae.blur();
    }
  } catch (_) {}
}

/**
 * Resolves the active xterm.js buffer across both standard unminified xterm
 * (`term.buffer.active.getLine`) and Closure-minified `web/main.js` builds
 * (where `YPc.prototype.getLine` is devirtualized into a module-local function,
 * while `term._core.buffer.lines.get` / `term._core.buffers.active.lines.get`
 * and `YPc`'s internal buffer property remain directly accessible).
 */
function resolveActiveBuffer(term) {
  if (!term) return null;

  var pubBuf = null;
  try {
    pubBuf = term.buffer && term.buffer.active ? term.buffer.active : null;
  } catch (_) {
    pubBuf = null;
  }

  // 1. Standard public xterm.js API (unminified / standard BufferApiView)
  if (pubBuf && typeof pubBuf.getLine === 'function') {
    return {
      type: typeof pubBuf.type === 'string' ? pubBuf.type : 'normal',
      length: typeof pubBuf.length === 'number' ? pubBuf.length : 0,
      viewportY: typeof pubBuf.viewportY === 'number' ? pubBuf.viewportY : 0,
      baseY: typeof pubBuf.baseY === 'number' ? pubBuf.baseY : 0,
      cursorX: typeof pubBuf.cursorX === 'number' ? pubBuf.cursorX : 0,
      cursorY: typeof pubBuf.cursorY === 'number' ? pubBuf.cursorY : 0,
      getLine: function (idx) {
        return pubBuf.getLine(idx);
      }
    };
  }

  // 2. Real Closure-minified web/main.js core Buffer (`term._core.buffer` / `buffers.active`)
  var coreBuf = null;
  try {
    var core = term._core;
    if (core) {
      if (core.buffer && core.buffer.lines && typeof core.buffer.lines.get === 'function') {
        coreBuf = core.buffer;
      } else if (core.buffers && core.buffers.active && core.buffers.active.lines && typeof core.buffers.active.lines.get === 'function') {
        coreBuf = core.buffers.active;
      } else if (core._bufferService && core._bufferService.buffer && core._bufferService.buffer.lines && typeof core._bufferService.buffer.lines.get === 'function') {
        coreBuf = core._bufferService.buffer;
      }
    }
  } catch (_) {
    coreBuf = null;
  }

  if (coreBuf && coreBuf.lines && typeof coreBuf.lines.get === 'function') {
    var bufType = 'normal';
    try {
      if (pubBuf && typeof pubBuf.type === 'string') {
        bufType = pubBuf.type;
      } else if (term._core && term._core.buffers && coreBuf === term._core.buffers.alt) {
        bufType = 'alternate';
      }
    } catch (_) {}
    return {
      type: bufType,
      length: typeof coreBuf.lines.length === 'number' ? coreBuf.lines.length : 0,
      viewportY: typeof coreBuf.ydisp === 'number' ? coreBuf.ydisp : (pubBuf && typeof pubBuf.viewportY === 'number' ? pubBuf.viewportY : 0),
      baseY: typeof coreBuf.ybase === 'number' ? coreBuf.ybase : (pubBuf && typeof pubBuf.baseY === 'number' ? pubBuf.baseY : 0),
      cursorX: typeof coreBuf.x === 'number' ? coreBuf.x : (pubBuf && typeof pubBuf.cursorX === 'number' ? pubBuf.cursorX : 0),
      cursorY: typeof coreBuf.y === 'number' ? coreBuf.y : (pubBuf && typeof pubBuf.cursorY === 'number' ? pubBuf.cursorY : 0),
      getLine: function (idx) {
        return coreBuf.lines.get(idx);
      }
    };
  }

  // 3. Closure-mangled BufferApiView (`YPc` with `JSC$*__buffer.lines.get`) without `_core`
  if (pubBuf && typeof pubBuf === 'object') {
    try {
      var keys = Object.keys(pubBuf);
      for (var k = 0; k < keys.length; k++) {
        var inner = pubBuf[keys[k]];
        if (inner && typeof inner === 'object' && inner.lines && typeof inner.lines.get === 'function') {
          return {
            type: typeof pubBuf.type === 'string' ? pubBuf.type : 'normal',
            length: typeof pubBuf.length === 'number' ? pubBuf.length : (typeof inner.lines.length === 'number' ? inner.lines.length : 0),
            viewportY: typeof pubBuf.viewportY === 'number' ? pubBuf.viewportY : (typeof inner.ydisp === 'number' ? inner.ydisp : 0),
            baseY: typeof pubBuf.baseY === 'number' ? pubBuf.baseY : (typeof inner.ybase === 'number' ? inner.ybase : 0),
            cursorX: typeof pubBuf.cursorX === 'number' ? pubBuf.cursorX : (typeof inner.x === 'number' ? inner.x : 0),
            cursorY: typeof pubBuf.cursorY === 'number' ? pubBuf.cursorY : (typeof inner.y === 'number' ? inner.y : 0),
            getLine: (function (list) {
              return function (idx) {
                return list.get(idx);
              };
            })(inner.lines)
          };
        }
      }
    } catch (_) {}
  }

  return null;
}

function readBufferLineString(line, trimRight) {
  if (!line || typeof line.translateToString !== 'function') return '';
  try {
    return line.translateToString(Boolean(trimRight)) || '';
  } catch (_) {
    return '';
  }
}

/**
 * Fallback DOM row reader for `.xterm-rows > div` or `.xterm-accessibility-tree > div`
 * in case buffer line objects are unavailable.
 */
function extractDomRows(term) {
  var rows = [];
  if (!term || !term.element || typeof term.element.querySelectorAll !== 'function') {
    return rows;
  }
  try {
    var nodes = term.element.querySelectorAll('.xterm-rows > div');
    var fromA11y = false;
    if (!nodes || nodes.length === 0) {
      nodes = term.element.querySelectorAll('.xterm-accessibility-tree > div');
      fromA11y = true;
    }
    if (!nodes || nodes.length === 0) return rows;
    for (var i = 0; i < nodes.length; i++) {
      var raw = typeof nodes[i].textContent === 'string' ? nodes[i].textContent : '';
      if (fromA11y && raw === '\u00a0') {
        raw = '';
      }
      var trimmed = raw.replace(/[ \t\r\n]+$/, '');
      rows.push({
        rowIndex: i,
        bufferIndex: i,
        text: trimmed,
        isWrapped: false,
        nextWrapped: false
      });
    }
  } catch (_) {}
  return rows;
}

function hasAnyNonEmptyRow(rows) {
  for (var i = 0; i < rows.length; i++) {
    if (rows[i] && rows[i].text && rows[i].text.trim() !== '') return true;
  }
  return false;
}

/**
 * Returns the currently visible terminal viewport rows with wrap metadata
 * for the pixel-aligned native selection overlay.
 */
function extractVisibleRows(term) {
  if (!term) return [];
  var buf = resolveActiveBuffer(term);
  var rowCount = typeof term.rows === 'number' && term.rows > 0 ? term.rows : 24;
  var out = [];

  if (buf && buf.length > 0) {
    var vp = Math.max(0, typeof buf.viewportY === 'number' ? buf.viewportY : 0);
    for (var r = 0; r < rowCount; r++) {
      var idx = vp + r;
      var line = idx < buf.length ? buf.getLine(idx) : null;
      var nextLine = idx + 1 < buf.length ? buf.getLine(idx + 1) : null;
      var isWrapped = Boolean(line && line.isWrapped);
      var nextWrapped = Boolean(nextLine && nextLine.isWrapped);
      var text = readBufferLineString(line, !nextWrapped);
      out.push({
        rowIndex: r,
        bufferIndex: idx,
        text: text,
        isWrapped: isWrapped,
        nextWrapped: nextWrapped
      });
    }
    if (hasAnyNonEmptyRow(out)) {
      return out;
    }
  }

  var domRows = extractDomRows(term);
  if (hasAnyNonEmptyRow(domRows)) {
    return domRows;
  }
  return out;
}

/**
 * Extracts clean plain text from an xterm.js terminal buffer, properly joining
 * soft-wrapped lines (`line.isWrapped`) so URLs and codes are never split across newlines.
 */
function extractBufferText(term, opts) {
  var o = opts || {};
  if (!term) return '';

  var buf = resolveActiveBuffer(term);
  var logicalLines = [];

  if (buf && buf.length > 0) {
    var totalLines = buf.length;
    var start = 0;
    var end = totalLines;
    if (o.visibleOnly) {
      var vp = typeof buf.viewportY === 'number' ? buf.viewportY : 0;
      var rows = typeof term.rows === 'number' && term.rows > 0 ? term.rows : 24;
      start = Math.max(0, vp);
      end = Math.min(totalLines, start + rows);
    } else if (typeof o.maxLines === 'number' && o.maxLines > 0 && totalLines > o.maxLines) {
      start = totalLines - o.maxLines;
    }

    for (var i = start; i < end; i++) {
      var line = buf.getLine(i);
      if (!line || typeof line.translateToString !== 'function') continue;
      var nextLine = i + 1 < end ? buf.getLine(i + 1) : null;
      var nextWrapped = Boolean(nextLine && nextLine.isWrapped);
      // Keep trailing spaces on wrapped segments (when next row continues this line), trim on logical ends.
      var chunk = readBufferLineString(line, !nextWrapped);
      if (line.isWrapped && logicalLines.length > 0) {
        logicalLines[logicalLines.length - 1] += chunk;
      } else {
        logicalLines.push(chunk);
      }
    }
  }

  while (logicalLines.length > 0 && logicalLines[logicalLines.length - 1].trim() === '') {
    logicalLines.pop();
  }
  while (logicalLines.length > 0 && logicalLines[0].trim() === '') {
    logicalLines.shift();
  }

  if (logicalLines.length > 0) {
    return logicalLines.join('\n');
  }

  // Fallback to rendered DOM rows if buffer lines were empty or inaccessible.
  var domRows = extractDomRows(term);
  if (domRows.length > 0) {
    var domLines = [];
    for (var d = 0; d < domRows.length; d++) {
      domLines.push(domRows[d].text);
    }
    while (domLines.length > 0 && domLines[domLines.length - 1].trim() === '') {
      domLines.pop();
    }
    while (domLines.length > 0 && domLines[0].trim() === '') {
      domLines.shift();
    }
    if (domLines.length > 0) {
      return domLines.join('\n');
    }
  }

  return '';
}

/**
 * Detects high-value copyable tokens from recent terminal output (e.g. GitHub/OAuth
 * one-time device codes like 3E78-1CD1 and HTTP/HTTPS URLs) for one-tap copying.
 */
function extractQuickChips(text) {
  var str = typeof text === 'string' ? text : '';
  if (!str) return [];
  var found = [];
  var seen = Object.create(null);

  function addChip(kind, value, label) {
    var v = String(value || '').trim();
    if (!v || seen[v]) return;
    seen[v] = true;
    found.push({ kind: kind, value: v, label: label || v });
  }

  // Explicit device/verification code context (e.g. "one-time code: 3E78-1CD1" or "code: WDJB-MJHT")
  var ctxCodeRe = /(?:one-time\s+code|device\s+code|user\s+code|code)\s*[:=]\s*([A-Z0-9]{3,6}-[A-Z0-9]{3,6})/gi;
  var codeMatches = [];
  var m;
  while ((m = ctxCodeRe.exec(str)) !== null) {
    codeMatches.push(m[1].toUpperCase());
  }
  // Standalone 4-4 alphanumeric codes containing at least one digit (e.g. 3E78-1CD1)
  var codeRe = /\b([A-Z0-9]{4}-[A-Z0-9]{4})\b/g;
  while ((m = codeRe.exec(str)) !== null) {
    if (/[0-9]/.test(m[1])) {
      codeMatches.push(m[1]);
    }
  }
  for (var c = codeMatches.length - 1; c >= 0 && found.length < 3; c--) {
    addChip('code', codeMatches[c], 'Code: ' + codeMatches[c]);
  }

  // HTTP(S) URLs
  var urlRe = /https?:\/\/[^\s"'<>)\]]+/g;
  var urlMatches = [];
  while ((m = urlRe.exec(str)) !== null) {
    var cleaned = m[0].replace(/[.,;:!?]+$/, '');
    if (cleaned.length > 8) urlMatches.push(cleaned);
  }
  for (var u = urlMatches.length - 1; u >= 0 && found.length < 5; u--) {
    var shortUrl = urlMatches[u].replace(/^https?:\/\//, '');
    if (shortUrl.length > 28) shortUrl = shortUrl.slice(0, 26) + '\u2026';
    addChip('url', urlMatches[u], shortUrl);
  }

  return found;
}

function getSelectedTextInside(el) {
  try {
    if (!window.getSelection) return '';
    var sel = window.getSelection();
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) return '';
    var text = sel.toString();
    if (!text) return '';
    if (el) {
      var anchor = sel.anchorNode;
      var focus = sel.focusNode;
      if ((anchor && !el.contains(anchor)) && (focus && !el.contains(focus))) {
        return '';
      }
    }
    return text;
  } catch (_) {
    return '';
  }
}

function closeSelectCopyModal(opts) {
  if (!activeCopyModal) return false;
  var o = opts || {};
  var modal = activeCopyModal;
  activeCopyModal = null;
  try {
    if (modal.swipe && typeof modal.swipe.destroy === 'function') {
      modal.swipe.destroy();
    }
  } catch (_) {}
  try {
    if (modal.backdrop && modal.backdrop.parentNode) {
      modal.backdrop.parentNode.removeChild(modal.backdrop);
    }
  } catch (_) {}
  if (o.refocus !== false) {
    try {
      if (modal.term && typeof modal.term.focus === 'function') {
        modal.term.focus();
      }
    } catch (_) {}
  }
  return true;
}

function openSelectCopyModal(term) {
  if (!document || !document.body) return false;
  var targetTerm = term || (typeof getActiveTerminal === 'function' ? getActiveTerminal() : null);
  if (!targetTerm) return false;

  ensureTerminalMobileStyles();
  closeSelectCopyModal({ refocus: false });

  // Clear active native terminal selection / floating pill & dismiss Android soft keyboard
  // before mounting the sheet so Gboard never covers half of the Select & Copy view.
  if (typeof clearActiveTerminalSelection === 'function') {
    try { clearActiveTerminalSelection(); } catch (_) {}
  }
  if (typeof setNativeTerminalContext === 'function') {
    try { setNativeTerminalContext(false); } catch (_) {}
  }
  blurTerminalAndKeyboard(targetTerm);

  var fullText = extractBufferText(targetTerm, { maxLines: 600 });
  var visibleText = extractBufferText(targetTerm, { visibleOnly: true });
  var displayText = fullText || visibleText || '(Terminal output is empty)';
  var chips = extractQuickChips(visibleText || fullText);

  var backdrop = document.createElement('div');
  backdrop.className = 'agy-term-copy-backdrop';
  backdrop.setAttribute('data-testid', 'terminal-select-copy-backdrop');

  var sheet = document.createElement('div');
  sheet.className = 'agy-term-copy-sheet';
  sheet.setAttribute('role', 'dialog');
  sheet.setAttribute('aria-modal', 'true');
  sheet.setAttribute('aria-label', 'Select and Copy Terminal Output');
  sheet.setAttribute('data-testid', 'terminal-select-copy-sheet');

  var handle = document.createElement('div');
  handle.className = 'agy-sheet-handle';
  var handlePill = document.createElement('div');
  handlePill.className = 'agy-sheet-handle-pill';
  handle.appendChild(handlePill);
  sheet.appendChild(handle);

  var header = document.createElement('div');
  header.className = 'agy-term-copy-header';
  var titleWrap = document.createElement('div');
  var title = document.createElement('div');
  title.className = 'agy-term-copy-title';
  title.textContent = 'Select & Copy Terminal Text';
  var sub = document.createElement('div');
  sub.className = 'agy-term-copy-sub';
  sub.textContent = 'Long-press any text below to select, or tap a quick action';
  titleWrap.appendChild(title);
  titleWrap.appendChild(sub);

  var closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-term-copy-btn';
  closeBtn.textContent = 'Done';
  closeBtn.setAttribute('data-testid', 'terminal-select-copy-close');
  closeBtn.addEventListener('click', function () {
    closeSelectCopyModal();
  });

  header.appendChild(titleWrap);
  header.appendChild(closeBtn);
  sheet.appendChild(header);

  if (chips.length > 0) {
    var chipsBar = document.createElement('div');
    chipsBar.className = 'agy-term-copy-chips';
    chipsBar.setAttribute('data-testid', 'terminal-quick-copy-chips');
    function appendChipButton(chip) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'agy-term-copy-chip';
      btn.textContent = chip.label;
      btn.title = 'Tap to copy: ' + chip.value;
      btn.addEventListener('click', function () {
        copyText(chip.value, { message: 'Copied: ' + chip.value });
      });
      chipsBar.appendChild(btn);
    }
    for (var i = 0; i < chips.length; i++) {
      appendChipButton(chips[i]);
    }
    sheet.appendChild(chipsBar);
  }

  var textWrap = document.createElement('div');
  textWrap.className = 'agy-term-copy-text-wrap';
  textWrap.setAttribute('data-agy-no-swipe-dismiss', '1');
  var pre = document.createElement('pre');
  pre.className = 'agy-term-copy-pre';
  pre.setAttribute('data-testid', 'terminal-select-copy-text');
  pre.setAttribute('data-agy-no-swipe-dismiss', '1');
  pre.textContent = displayText;
  textWrap.appendChild(pre);
  sheet.appendChild(textWrap);

  var footer = document.createElement('div');
  footer.className = 'agy-term-copy-footer';
  var leftBtns = document.createElement('div');
  leftBtns.className = 'agy-term-copy-btn-row';

  var copySelBtn = document.createElement('button');
  copySelBtn.type = 'button';
  copySelBtn.className = 'agy-term-copy-btn primary';
  copySelBtn.textContent = 'Copy Selection';
  copySelBtn.setAttribute('data-testid', 'terminal-copy-selection-btn');
  copySelBtn.addEventListener('click', function () {
    var sel = getSelectedTextInside(pre);
    if (sel) {
      copyText(sel, { message: 'Copied selection' });
      closeSelectCopyModal();
    } else if (visibleText) {
      copyText(visibleText, { message: 'Copied visible output' });
      closeSelectCopyModal();
    } else {
      showTermToast('Select text first or tap Copy All');
    }
  });

  var copyVisBtn = document.createElement('button');
  copyVisBtn.type = 'button';
  copyVisBtn.className = 'agy-term-copy-btn';
  copyVisBtn.textContent = 'Copy Visible';
  copyVisBtn.setAttribute('data-testid', 'terminal-copy-visible-btn');
  copyVisBtn.addEventListener('click', function () {
    if (!visibleText) {
      showTermToast('Nothing to copy');
      return;
    }
    copyText(visibleText, { message: 'Copied visible screen' });
    closeSelectCopyModal();
  });

  var copyAllBtn = document.createElement('button');
  copyAllBtn.type = 'button';
  copyAllBtn.className = 'agy-term-copy-btn';
  copyAllBtn.textContent = 'Copy All';
  copyAllBtn.setAttribute('data-testid', 'terminal-copy-all-btn');
  copyAllBtn.addEventListener('click', function () {
    if (!fullText && !visibleText) {
      showTermToast('Nothing to copy');
      return;
    }
    copyText(fullText || visibleText, { message: 'Copied terminal history' });
    closeSelectCopyModal();
  });

  var pasteBtn = document.createElement('button');
  pasteBtn.type = 'button';
  pasteBtn.className = 'agy-term-copy-btn';
  pasteBtn.textContent = 'Paste';
  pasteBtn.setAttribute('data-testid', 'terminal-sheet-paste-btn');
  pasteBtn.addEventListener('click', function () {
    closeSelectCopyModal({ refocus: false });
    if (typeof pasteClipboardToTerminal === 'function') {
      pasteClipboardToTerminal(targetTerm);
    }
  });

  leftBtns.appendChild(copySelBtn);
  leftBtns.appendChild(copyVisBtn);
  leftBtns.appendChild(copyAllBtn);
  leftBtns.appendChild(pasteBtn);
  footer.appendChild(leftBtns);
  sheet.appendChild(footer);

  backdrop.appendChild(sheet);
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) {
      closeSelectCopyModal();
    }
  });

  document.body.appendChild(backdrop);

  // Scroll to bottom so the latest output (codes, prompts, errors) is immediately visible.
  try {
    textWrap.scrollTop = textWrap.scrollHeight;
  } catch (_) {}

  var swipe = null;
  try {
    if (typeof window.__agAttachSwipeDismiss === 'function') {
      swipe = window.__agAttachSwipeDismiss(backdrop, sheet, function () {
        closeSelectCopyModal();
      }, {
        handleEl: handle,
        headerEl: header,
        scrollEl: textWrap
      });
    }
  } catch (_) {}

  activeCopyModal = {
    backdrop: backdrop,
    sheet: sheet,
    pre: pre,
    term: targetTerm,
    swipe: swipe
  };
  return true;
}

function copySelectionOrVisible(term) {
  var targetTerm = term || (typeof getActiveTerminal === 'function' ? getActiveTerminal() : null);
  if (!targetTerm) return Promise.resolve(false);

  // 1. Prefer active in-place native selection inside the terminal overlay
  var overlaySel = '';
  if (typeof getActiveOverlaySelectionText === 'function') {
    try {
      overlaySel = getActiveOverlaySelectionText(targetTerm) || '';
    } catch (_) {}
  }
  if (overlaySel) {
    if (typeof clearActiveTerminalSelection === 'function') {
      try { clearActiveTerminalSelection(); } catch (_) {}
    }
    return copyText(overlaySel, { message: 'Copied selection' });
  }

  // 2. Next check xterm's own desktop selection
  var selected = '';
  try {
    if (typeof targetTerm.hasSelection === 'function' && targetTerm.hasSelection() && typeof targetTerm.getSelection === 'function') {
      selected = targetTerm.getSelection() || '';
    }
  } catch (_) {}

  if (selected) {
    try {
      if (typeof targetTerm.clearSelection === 'function') targetTerm.clearSelection();
    } catch (_) {}
    return copyText(selected, { message: 'Copied selection' });
  }

  // 3. Fallback to visible viewport text (or full output if scrolled onto blank lines)
  var visible = extractBufferText(targetTerm, { visibleOnly: true }) || extractBufferText(targetTerm, { maxLines: 600 });
  if (!visible) {
    showTermToast('Terminal is empty');
    return Promise.resolve(false);
  }
  return copyText(visible, { message: 'Copied visible output' });
}

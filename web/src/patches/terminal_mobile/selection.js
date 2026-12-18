/**
 * patches/terminal_mobile/selection.js - Pixel/cell-aligned transparent native
 * text selection overlay for xterm.js on Android WebView, soft-wrap-aware copy
 * interception, native Android ActionMode context sync, and a compact floating
 * Copy/Paste/Select All/Full Output pill modeled on Conversation's selection pill.
 */

var nativeTerminalContextActive = false;
var globalSelectionListenersInstalled = false;
var activeSelectionPill = null;
var selectionPillRepositionRaf = 0;
var pillTouchInProgress = false;
var pillTouchResetTimer = null;

function beginPillTouch(entry) {
  pillTouchInProgress = true;
  if (entry && entry.selectLayer) {
    var snap = extractOverlaySelectionText(entry.selectLayer);
    if (snap) entry.lastSelectedText = snap;
  }
  if (pillTouchResetTimer) {
    clearTimeout(pillTouchResetTimer);
  }
  pillTouchResetTimer = setTimeout(function () {
    pillTouchResetTimer = null;
    endPillTouch(entry);
  }, 600);
}

function endPillTouch(reconcileEntry) {
  pillTouchInProgress = false;
  if (pillTouchResetTimer) {
    clearTimeout(pillTouchResetTimer);
    pillTouchResetTimer = null;
  }
  if (reconcileEntry && !isOverlaySelectionActive(reconcileEntry)) {
    if (reconcileEntry.selectionFrozen) {
      reconcileEntry.selectionFrozen = false;
      reconcileEntry.lastSelectedText = '';
      flushDeferredRefitForEntry(reconcileEntry);
      if (reconcileEntry.overlayDirty && reconcileEntry.selectionController && typeof reconcileEntry.selectionController.scheduleSync === 'function') {
        reconcileEntry.selectionController.scheduleSync();
      }
    }
    if (activeSelectionPill && activeSelectionPill.mode === 'selection' && activeSelectionPill.entry === reconcileEntry) {
      hideSelectionPill();
    }
  }
}

function flushDeferredRefitForEntry(entry) {
  if (!entry || !entry.pendingRefitAfterSelection || entry.selectionFrozen) return;
  entry.pendingRefitAfterSelection = false;
  if (typeof entry.fitFn === 'function' && entry.containerEl &&
      typeof isValidResizeContainer === 'function' && isValidResizeContainer(entry.containerEl)) {
    try { entry.fitFn(); } catch (_) {}
  }
}

function repositionActiveSelectionPill(entry) {
  if (!activeSelectionPill || !activeSelectionPill.el || !activeSelectionPill.el.isConnected) return;
  if (entry && activeSelectionPill.entry !== entry) return;
  positionFloatingPill(
    activeSelectionPill.el,
    activeSelectionPill.entry,
    activeSelectionPill.mode,
    activeSelectionPill.x,
    activeSelectionPill.y
  );
}

/**
 * Syncs terminal context state to the Android WebView host (`AndroidBridge.setTerminalContextActive`)
 * so Android's native floating ActionMode injects a localized `Paste` action only inside the terminal.
 * Deduped so bridge crossings happen strictly on state transitions.
 */
function setNativeTerminalContext(active) {
  if (isWindowsDesktopHost()) return;
  var next = Boolean(active);
  if (next === nativeTerminalContextActive) return;
  nativeTerminalContextActive = next;
  try {
    var a = getAndroid();
    if (a && typeof a.setTerminalContextActive === 'function') {
      a.setTerminalContextActive(getBridgeToken(), next);
    }
  } catch (_) {}
}

function getTargetElement(target) {
  if (!target) return null;
  if (target.nodeType === 1) return target;
  return target.parentElement || null;
}

function isIgnoredTerminalUiTarget(target) {
  var el = getTargetElement(target);
  if (!el || typeof el.closest !== 'function') return false;
  return Boolean(el.closest(
    '.agy-term-toolbar, .agy-term-scroll-bottom-btn, .agy-term-selection-pill, ' +
    '[data-testid="terminal-password-prompt-blocked"], .selection-popup'
  ));
}

function isNodeInsideLayer(layerEl, node) {
  if (!layerEl || !node) return false;
  try {
    if (typeof layerEl.contains === 'function') {
      return layerEl.contains(node);
    }
  } catch (_) {}
  var cur = node;
  while (cur) {
    if (cur === layerEl) return true;
    cur = cur.parentNode || cur.parentElement || null;
  }
  return false;
}

function getWindowSelectionSafe() {
  try {
    if (typeof window !== 'undefined' && typeof window.getSelection === 'function') {
      return window.getSelection();
    }
  } catch (_) {}
  return null;
}

function isOverlaySelectionActive(entry) {
  if (!entry || !entry.selectLayer) return false;
  var sel = getWindowSelectionSafe();
  if (!sel || sel.isCollapsed) return false;
  if (typeof sel.rangeCount === 'number' && sel.rangeCount === 0) return false;
  var inAnchor = isNodeInsideLayer(entry.selectLayer, sel.anchorNode);
  var inFocus = isNodeInsideLayer(entry.selectLayer, sel.focusNode);
  if (!inAnchor && !inFocus) return false;
  try {
    var str = typeof sel.toString === 'function' ? sel.toString() : '';
    if (str && str.length > 0) return true;
  } catch (_) {}
  return inAnchor || inFocus;
}

function getRowChildren(layerEl) {
  if (!layerEl) return [];
  if (layerEl.children && typeof layerEl.children.length === 'number') {
    return layerEl.children;
  }
  if (layerEl.childNodes && typeof layerEl.childNodes.length === 'number') {
    return layerEl.childNodes;
  }
  return [];
}

function findRowIndexForNode(layerEl, rows, node, offset, isEnd) {
  if (!node || !rows || rows.length === 0) return null;
  if (node === layerEl) {
    if (isEnd) {
      if (offset <= 0) return { rowIdx: 0, charOffset: 0 };
      var endIdx = Math.min(offset - 1, rows.length - 1);
      var endText = rows[endIdx] && typeof rows[endIdx].textContent === 'string' ? rows[endIdx].textContent : '';
      return { rowIdx: endIdx, charOffset: endText.length };
    }
    var startIdx = Math.min(Math.max(0, offset), rows.length - 1);
    return { rowIdx: startIdx, charOffset: 0 };
  }

  var cur = node;
  var rowEl = null;
  while (cur && cur !== layerEl) {
    if (cur.parentNode === layerEl || cur.parentElement === layerEl) {
      rowEl = cur;
      break;
    }
    cur = cur.parentNode || cur.parentElement || null;
  }
  if (!rowEl) return null;

  var idx = -1;
  for (var i = 0; i < rows.length; i++) {
    if (rows[i] === rowEl) {
      idx = i;
      break;
    }
  }
  if (idx === -1) return null;

  var rowText = typeof rowEl.textContent === 'string' ? rowEl.textContent : '';
  var charOff;
  if (node.nodeType === 3) {
    charOff = Math.max(0, Math.min(rowText.length, typeof offset === 'number' ? offset : 0));
  } else {
    charOff = offset > 0 ? rowText.length : 0;
  }
  return { rowIdx: idx, charOffset: charOff };
}

/**
 * Extracts selected text from `.agy-term-select-layer`, seamlessly joining
 * soft-wrapped terminal rows (`data-wrapped="1"`) without injecting bogus newlines.
 */
function extractOverlaySelectionText(layerEl, selOverride) {
  if (!layerEl) return '';
  var sel = selOverride || getWindowSelectionSafe();
  if (!sel || sel.isCollapsed) return '';
  if (typeof sel.rangeCount === 'number' && sel.rangeCount === 0) return '';
  if (!isNodeInsideLayer(layerEl, sel.anchorNode) && !isNodeInsideLayer(layerEl, sel.focusNode)) {
    return '';
  }

  try {
    var range = typeof sel.getRangeAt === 'function' ? sel.getRangeAt(0) : null;
    if (range && range.startContainer && range.endContainer) {
      var rows = getRowChildren(layerEl);
      var startPos = findRowIndexForNode(layerEl, rows, range.startContainer, range.startOffset, false);
      var endPos = findRowIndexForNode(layerEl, rows, range.endContainer, range.endOffset, true);
      if (startPos && endPos) {
        if (startPos.rowIdx > endPos.rowIdx || (startPos.rowIdx === endPos.rowIdx && startPos.charOffset > endPos.charOffset)) {
          var tmp = startPos;
          startPos = endPos;
          endPos = tmp;
        }
        var out = '';
        for (var r = startPos.rowIdx; r <= endPos.rowIdx; r++) {
          var rowEl = rows[r];
          var txt = rowEl && typeof rowEl.textContent === 'string' ? rowEl.textContent : '';
          var piece;
          if (r === startPos.rowIdx && r === endPos.rowIdx) {
            piece = txt.slice(startPos.charOffset, endPos.charOffset);
          } else if (r === startPos.rowIdx) {
            piece = txt.slice(startPos.charOffset);
          } else if (r === endPos.rowIdx) {
            piece = txt.slice(0, endPos.charOffset);
          } else {
            piece = txt;
          }
          if (r === startPos.rowIdx) {
            out = piece;
          } else {
            var isWrapped = Boolean(rowEl && typeof rowEl.getAttribute === 'function' && rowEl.getAttribute('data-wrapped') === '1');
            out += isWrapped ? piece : ('\n' + piece);
          }
        }
        if (out.length > 0) {
          return out;
        }
      }
    }
  } catch (_) {}

  try {
    return typeof sel.toString === 'function' ? (sel.toString() || '') : '';
  } catch (_) {
    return '';
  }
}

function getActiveOverlaySelectionText(term) {
  var entries = typeof terminalEntries !== 'undefined' ? terminalEntries : [];
  for (var i = 0; i < entries.length; i++) {
    var e = entries[i];
    if (term && e.term !== term) continue;
    var live = extractOverlaySelectionText(e.selectLayer);
    if (live) return live;
    if (e.selectionFrozen && e.lastSelectedText) return e.lastSelectedText;
  }
  return '';
}

function isAnyTerminalSelectionActive() {
  var entries = typeof terminalEntries !== 'undefined' ? terminalEntries : [];
  for (var i = 0; i < entries.length; i++) {
    var e = entries[i];
    if (isOverlaySelectionActive(e)) return true;
    try {
      if (e.term && typeof e.term.hasSelection === 'function' && e.term.hasSelection()) {
        return true;
      }
    } catch (_) {}
  }
  return false;
}

function hideSelectionPill() {
  endPillTouch();
  if (selectionPillRepositionRaf) {
    try {
      if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(selectionPillRepositionRaf);
    } catch (_) {}
    selectionPillRepositionRaf = 0;
  }
  if (!activeSelectionPill) return false;
  var pill = activeSelectionPill;
  activeSelectionPill = null;
  try {
    if (pill.el && pill.el.parentNode) {
      pill.el.parentNode.removeChild(pill.el);
    }
  } catch (_) {}
  return true;
}

function clearOverlaySelectionForEntry(entry) {
  var cleared = false;
  if (entry && isOverlaySelectionActive(entry)) {
    try {
      var sel = getWindowSelectionSafe();
      if (sel && typeof sel.removeAllRanges === 'function') {
        sel.removeAllRanges();
        cleared = true;
      }
    } catch (_) {}
  }
  if (entry) {
    var wasFrozen = entry.selectionFrozen;
    entry.selectionFrozen = false;
    entry.lastSelectedText = '';
    if (wasFrozen) {
      flushDeferredRefitForEntry(entry);
    }
    if (wasFrozen && entry.overlayDirty && entry.selectionController && typeof entry.selectionController.scheduleSync === 'function') {
      entry.selectionController.scheduleSync();
    }
  }
  return cleared;
}

function clearActiveTerminalSelection() {
  var dismissed = hideSelectionPill();
  var entries = typeof terminalEntries !== 'undefined' ? terminalEntries : [];
  for (var i = 0; i < entries.length; i++) {
    var e = entries[i];
    if (clearOverlaySelectionForEntry(e)) {
      dismissed = true;
    }
    try {
      if (e.term && typeof e.term.hasSelection === 'function' && e.term.hasSelection() && typeof e.term.clearSelection === 'function') {
        e.term.clearSelection();
        dismissed = true;
      }
    } catch (_) {}
  }
  return dismissed;
}

function dismissActiveTerminalSelectionOrPill() {
  return clearActiveTerminalSelection();
}

function selectAllInOverlay(entry) {
  if (!entry || !entry.selectLayer) return false;
  if (entry.selectionController && typeof entry.selectionController.syncNow === 'function') {
    var prevFrozen = entry.selectionFrozen;
    entry.selectionFrozen = false;
    entry.selectionController.syncNow();
    entry.selectionFrozen = prevFrozen;
  }
  var rows = getRowChildren(entry.selectLayer);
  var firstIdx = -1;
  var lastIdx = -1;
  for (var i = 0; i < rows.length; i++) {
    var txt = rows[i] && typeof rows[i].textContent === 'string' ? rows[i].textContent : '';
    if (txt.trim() !== '') {
      if (firstIdx === -1) firstIdx = i;
      lastIdx = i;
    }
  }
  if (firstIdx === -1 || lastIdx === -1) {
    showTermToast('Terminal is empty');
    hideSelectionPill();
    return false;
  }
  try {
    var sel = getWindowSelectionSafe();
    if (!sel || typeof document.createRange !== 'function') return false;
    var range = document.createRange();
    var startRow = rows[firstIdx];
    var endRow = rows[lastIdx];
    var startNode = startRow.firstChild || startRow;
    var endNode = endRow.firstChild || endRow;
    var endLen = endNode.nodeType === 3 ? (endNode.nodeValue || '').length : (endRow.childNodes ? endRow.childNodes.length : 0);
    range.setStart(startNode, 0);
    range.setEnd(endNode, endLen);
    if (typeof sel.removeAllRanges === 'function') sel.removeAllRanges();
    if (typeof sel.addRange === 'function') sel.addRange(range);
    entry.selectionFrozen = true;
    entry.lastSelectedText = extractOverlaySelectionText(entry.selectLayer, sel);
    blurTerminalAndKeyboard(entry.term);
    setNativeTerminalContext(true);
    showFloatingSelectionPill(entry, 'selection');
    return true;
  } catch (_) {
    return false;
  }
}

function getSelectionBoundingRect(entry) {
  try {
    var sel = getWindowSelectionSafe();
    if (sel && typeof sel.getRangeAt === 'function' && sel.rangeCount > 0) {
      var range = sel.getRangeAt(0);
      if (range && typeof range.getBoundingClientRect === 'function') {
        var r = range.getBoundingClientRect();
        if (r && (r.width > 0 || r.height > 0 || r.top > 0 || r.left > 0)) {
          return r;
        }
      }
    }
  } catch (_) {}
  try {
    if (entry && entry.containerEl && typeof entry.containerEl.getBoundingClientRect === 'function') {
      var cr = entry.containerEl.getBoundingClientRect();
      return { left: cr.left + 16, right: cr.right - 16, top: cr.top + 32, bottom: cr.top + 52, width: Math.max(40, cr.width - 32), height: 20 };
    }
  } catch (_) {}
  return { left: 24, right: 200, top: 120, bottom: 140, width: 176, height: 20 };
}

function positionFloatingPill(pillEl, entry, mode, anchorX, anchorY) {
  if (!pillEl) return;
  var vw = (typeof window !== 'undefined' && window.innerWidth > 0) ? window.innerWidth : 390;
  var vh = (typeof window !== 'undefined' && window.visualViewport && window.visualViewport.height > 0)
    ? window.visualViewport.height
    : ((typeof window !== 'undefined' && window.innerHeight > 0) ? window.innerHeight : 760);

  var pillRect = typeof pillEl.getBoundingClientRect === 'function' ? pillEl.getBoundingClientRect() : null;
  var pillW = (pillRect && pillRect.width > 40) ? pillRect.width : (mode === 'selection' ? 278 : 216);
  var pillH = (pillRect && pillRect.height > 16) ? pillRect.height : 36;

  var termRect = null;
  try {
    if (entry && entry.containerEl && typeof entry.containerEl.getBoundingClientRect === 'function') {
      termRect = entry.containerEl.getBoundingClientRect();
    }
  } catch (_) {}

  var maxBottom = vh - 12;
  if (termRect && termRect.bottom > 40) {
    maxBottom = Math.min(maxBottom, termRect.bottom - 6);
  }
  var minTop = 8;

  var left;
  var top;
  if (mode === 'empty' && typeof anchorX === 'number' && typeof anchorY === 'number') {
    // Empty-space long-press: no native ActionMode is shown, so sit right above the finger.
    left = anchorX - (pillW / 2);
    top = anchorY - pillH - 20;
    if (top < minTop) {
      top = Math.min(maxBottom - pillH, anchorY + 22);
    }
  } else {
    // Active text selection: Android WebView puts native floating ActionMode ABOVE selRect
    // (when selRect.top >= 110) and blue teardrop handles (~36px) directly BELOW selRect.
    // Position our pill clear of both!
    var selRect = getSelectionBoundingRect(entry);
    left = selRect.left + (selRect.width / 2) - (pillW / 2);
    if (selRect.top >= 110) {
      // Native ActionMode is above selRect -> place our pill below teardrop handles
      top = selRect.bottom + 44;
      if (top + pillH > maxBottom) {
        // Near bottom of terminal: place cleanly at top of terminal container (above ActionMode)
        var topOfTerm = termRect ? Math.max(minTop, termRect.top + 8) : minTop;
        if (topOfTerm + pillH + 12 < selRect.top - 58) {
          top = topOfTerm;
        } else {
          top = Math.max(minTop, maxBottom - pillH);
        }
      }
    } else {
      // Selection is near the very top: Android flips native ActionMode below handles (~100px)
      top = selRect.bottom + 108;
      if (top + pillH > maxBottom) {
        top = Math.max(minTop, maxBottom - pillH);
      }
    }
  }

  left = Math.max(8, Math.min(vw - pillW - 8, left));
  top = Math.max(minTop, Math.min(Math.max(minTop, vh - pillH - 8), top));
  pillEl.style.left = Math.round(left) + 'px';
  pillEl.style.top = Math.round(top) + 'px';
}

function showFloatingSelectionPill(entry, mode, anchorX, anchorY) {
  if (!document || !document.body || !entry) return false;
  ensureTerminalMobileStyles();

  // Reuse existing pill if same entry & mode to avoid flicker during handle drags
  if (activeSelectionPill && activeSelectionPill.entry === entry && activeSelectionPill.mode === mode && activeSelectionPill.el && activeSelectionPill.el.isConnected) {
    positionFloatingPill(activeSelectionPill.el, entry, mode, anchorX, anchorY);
    return true;
  }

  hideSelectionPill();

  var pill = document.createElement('div');
  pill.className = 'agy-term-selection-pill agy-selection-pill surface-glass';
  pill.setAttribute('role', 'toolbar');
  pill.setAttribute('aria-label', 'Terminal copy and paste actions');
  pill.setAttribute('data-testid', 'terminal-selection-pill');
  pill.setAttribute('data-pill-mode', mode);

  // Prevent tapping pill buttons from blurring or collapsing the active DOM text selection
  // before the action fires (matching Conversation's `.agy-selection-pill` pointerdown + mousedown).
  function keepSelectionOnDown(ev) {
    beginPillTouch(entry);
    if (ev && ev.cancelable) ev.preventDefault();
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
  }
  pill.addEventListener('mousedown', keepSelectionOnDown);
  pill.addEventListener('pointerdown', keepSelectionOnDown);
  pill.addEventListener('touchstart', function (ev) {
    beginPillTouch(entry);
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
  }, { passive: true });

  function addActionBtn(id, label, testId, onClick, isPrimary) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-term-sel-btn' + (isPrimary ? ' primary' : '');
    btn.textContent = label;
    btn.setAttribute('data-testid', testId);
    btn.setAttribute('data-sel-action', id);

    var btnTouchMoved = false;
    var btnStartX = 0;
    var btnStartY = 0;
    var lastBtnTouchFireMs = 0;

    btn.addEventListener('mousedown', keepSelectionOnDown);
    btn.addEventListener('pointerdown', keepSelectionOnDown);

    btn.addEventListener('touchstart', function (ev) {
      beginPillTouch(entry);
      if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
      if (!ev || !ev.touches || ev.touches.length !== 1) return;
      btnTouchMoved = false;
      btnStartX = ev.touches[0].clientX;
      btnStartY = ev.touches[0].clientY;
    }, { passive: true });

    btn.addEventListener('touchmove', function (ev) {
      if (!ev || !ev.touches || ev.touches.length !== 1) return;
      if (Math.abs(ev.touches[0].clientX - btnStartX) > 10 || Math.abs(ev.touches[0].clientY - btnStartY) > 10) {
        btnTouchMoved = true;
        endPillTouch(entry);
      }
    }, { passive: true });

    btn.addEventListener('touchend', function (ev) {
      if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
      if (btnTouchMoved) {
        endPillTouch(entry);
        return;
      }
      lastBtnTouchFireMs = Date.now();
      if (ev && ev.cancelable) ev.preventDefault();
      endPillTouch();
      onClick();
    }, { passive: false });

    btn.addEventListener('touchcancel', function () {
      btnTouchMoved = true;
      endPillTouch(entry);
    }, { passive: true });

    btn.addEventListener('click', function (ev) {
      if (Date.now() - lastBtnTouchFireMs < 400) {
        if (ev && ev.cancelable) ev.preventDefault();
        if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
        return;
      }
      if (ev && ev.cancelable) ev.preventDefault();
      if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
      endPillTouch();
      onClick();
    });
    pill.appendChild(btn);
    return btn;
  }

  if (mode === 'selection') {
    addActionBtn('copy', 'Copy', 'terminal-pill-copy-btn', function () {
      var selected = extractOverlaySelectionText(entry.selectLayer) || entry.lastSelectedText || '';
      clearActiveTerminalSelection();
      if (selected) {
        copyText(selected, { message: 'Copied selection' });
      } else {
        showTermToast('Nothing selected');
      }
    }, true);
  }

  addActionBtn('paste', 'Paste', 'terminal-pill-paste-btn', function () {
    clearActiveTerminalSelection();
    if (typeof pasteClipboardToTerminal === 'function') {
      pasteClipboardToTerminal(entry.term);
    }
  }, mode === 'empty');

  addActionBtn('select_all', 'Select All', 'terminal-pill-select-all-btn', function () {
    triggerTermHaptic('tap');
    selectAllInOverlay(entry);
  }, false);

  addActionBtn('full_output', 'Full Output', 'terminal-pill-full-output-btn', function () {
    triggerTermHaptic('tap');
    if (typeof openSelectCopyModal === 'function') {
      openSelectCopyModal(entry.term);
    }
  }, false);

  document.body.appendChild(pill);
  activeSelectionPill = {
    el: pill,
    entry: entry,
    mode: mode,
    x: anchorX,
    y: anchorY
  };
  positionFloatingPill(pill, entry, mode, anchorX, anchorY);
  return true;
}

function getTermRenderMetrics(term, screenEl, rowsEl) {
  var cellW = 8;
  var cellH = 17;
  var canvasW = 0;
  var canvasH = 0;
  var cols = typeof term.cols === 'number' && term.cols > 0 ? term.cols : 80;
  var rows = typeof term.rows === 'number' && term.rows > 0 ? term.rows : 24;

  try {
    var css = term && term._core && term._core._renderService &&
      term._core._renderService.dimensions &&
      term._core._renderService.dimensions.css;
    if (css) {
      if (css.cell && typeof css.cell.height === 'number' && isFinite(css.cell.height) && css.cell.height >= 6) {
        cellH = css.cell.height;
      }
      if (css.cell && typeof css.cell.width === 'number' && isFinite(css.cell.width) && css.cell.width >= 3) {
        cellW = css.cell.width;
      }
      if (css.canvas && typeof css.canvas.width === 'number' && isFinite(css.canvas.width) && css.canvas.width > 0) {
        canvasW = css.canvas.width;
      }
      if (css.canvas && typeof css.canvas.height === 'number' && isFinite(css.canvas.height) && css.canvas.height > 0) {
        canvasH = css.canvas.height;
      }
    }
  } catch (_) {}

  if (!canvasW) {
    canvasW = (screenEl && screenEl.clientWidth > 0) ? screenEl.clientWidth : Math.round(cols * cellW);
  }
  if (!canvasH) {
    canvasH = (screenEl && screenEl.clientHeight > 0) ? screenEl.clientHeight : Math.round(rows * cellH);
  }

  var fontFamily = '';
  var fontSize = '';
  var fontWeight = '';
  var letterSpacing = '';

  try {
    var opts = term.options || (term._core && term._core.optionsService && term._core.optionsService.rawOptions) || null;
    if (opts) {
      if (opts.fontFamily) fontFamily = String(opts.fontFamily);
      if (typeof opts.fontSize === 'number' && opts.fontSize > 0) fontSize = opts.fontSize + 'px';
      if (opts.fontWeight !== undefined && opts.fontWeight !== null) fontWeight = String(opts.fontWeight);
      if (typeof opts.letterSpacing === 'number' && opts.letterSpacing !== 0) letterSpacing = opts.letterSpacing + 'px';
    }
  } catch (_) {}

  // Match xterm DomRenderer's exact computed subpixel letterSpacing (`_setDefaultSpacing`)!
  try {
    if (rowsEl && rowsEl.style && rowsEl.style.letterSpacing) {
      letterSpacing = rowsEl.style.letterSpacing;
    }
    if ((!fontFamily || !fontSize) && rowsEl && typeof window.getComputedStyle === 'function') {
      var cs = window.getComputedStyle(rowsEl);
      if (cs) {
        if (!fontFamily && cs.fontFamily) fontFamily = cs.fontFamily;
        if (!fontSize && cs.fontSize) fontSize = cs.fontSize;
        if (!fontWeight && cs.fontWeight) fontWeight = cs.fontWeight;
        if (!letterSpacing && cs.letterSpacing && cs.letterSpacing !== 'normal') letterSpacing = cs.letterSpacing;
      }
    }
  } catch (_) {}

  return {
    cellW: cellW,
    cellH: cellH,
    canvasW: canvasW,
    canvasH: canvasH,
    fontFamily: fontFamily,
    fontSize: fontSize,
    fontWeight: fontWeight,
    letterSpacing: letterSpacing
  };
}

function findEntryContainingTarget(target) {
  var el = getTargetElement(target);
  if (!el) return null;
  var entries = typeof terminalEntries !== 'undefined' ? terminalEntries : [];
  for (var i = 0; i < entries.length; i++) {
    var e = entries[i];
    if (e.containerEl && isNodeInsideLayer(e.containerEl, el)) {
      return e;
    }
  }
  return null;
}

function installGlobalSelectionListeners() {
  if (globalSelectionListenersInstalled || !document) return;
  globalSelectionListenersInstalled = true;

  function onDocPointerOrTouchDown(ev) {
    var el = getTargetElement(ev.target);
    if (!el) return;
    if (activeSelectionPill && activeSelectionPill.el && isNodeInsideLayer(activeSelectionPill.el, el)) {
      // Interacting with our terminal selection pill: snapshot selection & keep pill mounted mid-tap
      beginPillTouch(activeSelectionPill.entry);
      return;
    }
    var entry = findEntryContainingTarget(el);
    if (entry) {
      setNativeTerminalContext(true);
      return;
    }
    // Touch/pointer outside any terminal viewport (e.g. Conversation or composer):
    // immediately clear terminal context so Conversation's ActionMode is 100% untouched.
    setNativeTerminalContext(false);
    if (activeSelectionPill) {
      hideSelectionPill();
    }
  }

  document.addEventListener('touchstart', onDocPointerOrTouchDown, { passive: true, capture: true });
  document.addEventListener('pointerdown', onDocPointerOrTouchDown, { passive: true, capture: true });

  document.addEventListener('selectionchange', function () {
    var entries = typeof terminalEntries !== 'undefined' ? terminalEntries : [];
    var sel = getWindowSelectionSafe();
    var matchedEntry = null;

    for (var i = 0; i < entries.length; i++) {
      var e = entries[i];
      if (!e.selectLayer || !e.overlayActive) continue;
      if (isOverlaySelectionActive(e)) {
        matchedEntry = e;
        break;
      }
    }

    // Unfreeze any entries whose selection ended (unless a pill button tap is mid-flight,
    // which could otherwise wipe `lastSelectedText` and unmount the pill before touchend/click!)
    for (var j = 0; j < entries.length; j++) {
      var other = entries[j];
      if (other === matchedEntry) continue;
      if (pillTouchInProgress && activeSelectionPill && activeSelectionPill.entry === other) {
        continue;
      }
      if (other.selectionFrozen) {
        other.selectionFrozen = false;
        other.lastSelectedText = '';
        flushDeferredRefitForEntry(other);
        if (other.overlayDirty && other.selectionController && typeof other.selectionController.scheduleSync === 'function') {
          other.selectionController.scheduleSync();
        }
      }
      if (activeSelectionPill && activeSelectionPill.mode === 'selection' && activeSelectionPill.entry === other) {
        hideSelectionPill();
      }
    }

    if (matchedEntry) {
      matchedEntry.selectionFrozen = true;
      matchedEntry.selectionChangedDuringTouch = true;
      matchedEntry.lastSelectedText = extractOverlaySelectionText(matchedEntry.selectLayer, sel);
      if (matchedEntry.selectionController && typeof matchedEntry.selectionController.cancelEmptyLongPress === 'function') {
        matchedEntry.selectionController.cancelEmptyLongPress();
      }
      // Dismiss soft keyboard while adjusting native blue selection handles
      blurTerminalAndKeyboard(matchedEntry.term);
      setNativeTerminalContext(true);

      // Update floating pill cleanly (rAF-throttled so handle dragging stays 60/120fps)
      if (!selectionPillRepositionRaf) {
        var targetForRaf = matchedEntry;
        var runPos = function () {
          selectionPillRepositionRaf = 0;
          if (isOverlaySelectionActive(targetForRaf)) {
            showFloatingSelectionPill(targetForRaf, 'selection');
          }
        };
        if (typeof requestAnimationFrame === 'function') {
          selectionPillRepositionRaf = requestAnimationFrame(runPos);
        } else {
          runPos();
        }
      }
    }
  });

  // Intercept native Copy (from Android ActionMode `Copy`, Ctrl+C, etc.) when selection
  // lives inside `.agy-term-select-layer`, joining soft-wrapped rows cleanly AND syncing
  // through `copyText()` so `AndroidBridge.copyToClipboard` guarantees clipboard writes.
  document.addEventListener('copy', function (ev) {
    var entries = typeof terminalEntries !== 'undefined' ? terminalEntries : [];
    var sel = getWindowSelectionSafe();
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i];
      if (!e.selectLayer) continue;
      if (!isOverlaySelectionActive(e)) continue;
      var cleaned = extractOverlaySelectionText(e.selectLayer, sel);
      if (!cleaned) continue;
      if (ev && ev.clipboardData && typeof ev.clipboardData.setData === 'function') {
        try {
          ev.clipboardData.setData('text/plain', cleaned);
          if (ev.cancelable) ev.preventDefault();
        } catch (_) {}
      }
      if (ev && typeof ev.stopPropagation === 'function') {
        ev.stopPropagation();
      }
      copyText(cleaned, { silent: true });
      return;
    }
  }, true);
}

function attachTerminalNativeSelection(entry) {
  var term = entry.term;
  var containerEl = entry.containerEl;
  if (!term || !containerEl) {
    return {
      syncNow: function () {},
      scheduleSync: function () {},
      updateActiveState: function () {},
      onScrollStart: function () {},
      cancelEmptyLongPress: function () {},
      destroy: function () {}
    };
  }

  installGlobalSelectionListeners();

  var selectLayer = null;
  var rowPool = [];
  var syncRaf = 0;
  var destroyed = false;
  var disposables = [];
  var appliedStyleSig = '';

  var emptyLongPressTimer = null;
  var emptyContextTimer = null;
  var touchTracking = false;
  var touchMoved = false;
  var touchStartX = 0;
  var touchStartY = 0;
  var lastTouchStartMs = 0;
  var emptyLongPressFired = false;
  var hadSelectionAtTouchStart = false;
  var pendingTapFocusUntil = 0;
  var suppressNextClickFocusUntil = 0;

  entry.selectLayer = null;
  entry.overlayActive = false;
  entry.selectionFrozen = false;
  entry.selectionChangedDuringTouch = false;
  entry.overlayDirty = false;
  entry.lastSelectedText = '';

  function cancelEmptyLongPress() {
    if (emptyLongPressTimer) {
      clearTimeout(emptyLongPressTimer);
      emptyLongPressTimer = null;
    }
    if (emptyContextTimer) {
      clearTimeout(emptyContextTimer);
      emptyContextTimer = null;
    }
  }

  function findScreenEl() {
    try {
      if (term.element && typeof term.element.querySelector === 'function') {
        var s = term.element.querySelector('.xterm-screen');
        if (s) return s;
      }
    } catch (_) {}
    try {
      if (containerEl && typeof containerEl.querySelector === 'function') {
        var s2 = containerEl.querySelector('.xterm-screen');
        if (s2) return s2;
      }
    } catch (_) {}
    return containerEl;
  }

  function findRowsEl() {
    try {
      if (term.element && typeof term.element.querySelector === 'function') {
        return term.element.querySelector('.xterm-rows');
      }
    } catch (_) {}
    try {
      if (containerEl && typeof containerEl.querySelector === 'function') {
        return containerEl.querySelector('.xterm-rows');
      }
    } catch (_) {}
    return null;
  }

  function ensureLayerMounted() {
    var host = findScreenEl();
    if (!host) return null;
    if (selectLayer && selectLayer.parentNode === host) {
      return selectLayer;
    }
    if (selectLayer && selectLayer.parentNode) {
      try { selectLayer.parentNode.removeChild(selectLayer); } catch (_) {}
    }
    if (!selectLayer) {
      selectLayer = document.createElement('div');
      selectLayer.className = 'agy-term-select-layer';
      selectLayer.setAttribute('data-testid', 'terminal-select-layer');
      selectLayer.setAttribute('aria-hidden', 'true');
      rowPool = [];
      appliedStyleSig = '';
    }
    host.appendChild(selectLayer);
    entry.selectLayer = selectLayer;
    return selectLayer;
  }

  function updateActiveState() {
    if (destroyed) return;
    var active = shouldShowMobileToolbar();
    entry.overlayActive = active;
    var layer = ensureLayerMounted();
    if (layer) {
      if (active) layer.classList.add('active');
      else layer.classList.remove('active');
    }
    try {
      if (term.element && term.element.classList) {
        if (active) term.element.classList.add('agy-term-native-select');
        else term.element.classList.remove('agy-term-native-select');
      }
    } catch (_) {}
    if (active) {
      scheduleSync();
    } else {
      clearOverlaySelectionForEntry(entry);
      if (activeSelectionPill && activeSelectionPill.entry === entry) {
        hideSelectionPill();
      }
    }
  }

  function syncNow() {
    if (destroyed) return;
    if (!entry.overlayActive) return;
    var layer = ensureLayerMounted();
    if (!layer) return;

    if (entry.selectionFrozen) {
      entry.overlayDirty = true;
      return;
    }
    entry.overlayDirty = false;

    var screenEl = findScreenEl();
    var rowsEl = findRowsEl();
    var m = getTermRenderMetrics(term, screenEl, rowsEl);
    var styleSig = m.canvasW + '|' + m.canvasH + '|' + m.fontFamily + '|' + m.fontSize + '|' + m.fontWeight + '|' + m.letterSpacing;
    if (styleSig !== appliedStyleSig) {
      appliedStyleSig = styleSig;
      layer.style.width = m.canvasW + 'px';
      layer.style.height = m.canvasH + 'px';
      if (m.fontFamily) layer.style.fontFamily = m.fontFamily;
      if (m.fontSize) layer.style.fontSize = m.fontSize;
      if (m.fontWeight) layer.style.fontWeight = m.fontWeight;
      layer.style.letterSpacing = m.letterSpacing || '';
    }

    var rows = extractVisibleRows(term);
    var count = rows.length;
    var cellHStr = m.cellH + 'px';
    var widthStr = m.canvasW + 'px';

    while (rowPool.length > count) {
      var removed = rowPool.pop();
      if (removed && removed.el && removed.el.parentNode === layer) {
        layer.removeChild(removed.el);
      }
    }

    for (var i = 0; i < count; i++) {
      var r = rows[i];
      var item = rowPool[i];
      if (!item) {
        var div = document.createElement('div');
        div.className = 'agy-term-select-row';
        div.setAttribute('data-row', String(i));
        layer.appendChild(div);
        item = { el: div, text: null, wrapped: null, h: '', w: '' };
        rowPool.push(item);
      }
      if (item.h !== cellHStr) {
        item.h = cellHStr;
        item.el.style.height = cellHStr;
        item.el.style.lineHeight = cellHStr;
      }
      if (item.w !== widthStr) {
        item.w = widthStr;
        item.el.style.width = widthStr;
      }
      var wrappedVal = r.isWrapped ? '1' : '0';
      if (item.wrapped !== wrappedVal) {
        item.wrapped = wrappedVal;
        item.el.setAttribute('data-wrapped', wrappedVal);
      }
      var nextText = r.text || '';
      if (item.text !== nextText) {
        item.text = nextText;
        item.el.textContent = nextText;
      }
    }
  }

  function scheduleSync() {
    if (destroyed || !entry.overlayActive) return;
    if (entry.selectionFrozen) {
      entry.overlayDirty = true;
      return;
    }
    if (syncRaf) return;
    if (typeof requestAnimationFrame === 'function') {
      syncRaf = requestAnimationFrame(function () {
        syncRaf = 0;
        syncNow();
      });
    } else {
      syncNow();
    }
  }

  function onTouchStart(ev) {
    if (!entry.overlayActive) return;
    if (!ev.touches || ev.touches.length !== 1) {
      touchTracking = false;
      cancelEmptyLongPress();
      return;
    }
    if (isIgnoredTerminalUiTarget(ev.target)) return;

    setNativeTerminalContext(true);
    cancelEmptyLongPress();

    var t = ev.touches[0];
    touchTracking = true;
    touchMoved = false;
    emptyLongPressFired = false;
    entry.selectionChangedDuringTouch = false;
    suppressNextClickFocusUntil = 0;
    pendingTapFocusUntil = 0;
    touchStartX = t.clientX;
    touchStartY = t.clientY;
    lastTouchStartMs = Date.now();
    hadSelectionAtTouchStart = isOverlaySelectionActive(entry) ||
      Boolean(activeSelectionPill && activeSelectionPill.entry === entry);

    // Ensure overlay text is fresh before GestureLongPress (~400ms) hits!
    if (!entry.selectionFrozen) {
      syncNow();
    }

    // Fallback for long-pressing EMPTY space / prompt end where Chromium has no
    // word to select: fires strictly after native GestureLongPress (~400ms) ONLY
    // if no native selection became active.
    emptyLongPressTimer = setTimeout(function () {
      emptyLongPressTimer = null;
      if (destroyed || !touchTracking || touchMoved) return;
      if (isOverlaySelectionActive(entry)) return;
      emptyLongPressFired = true;
      touchTracking = false;
      suppressNextClickFocusUntil = Date.now() + 500;
      triggerTermHaptic('long_press');
      showFloatingSelectionPill(entry, 'empty', touchStartX, touchStartY);
    }, 520);
  }

  function onTouchMove(ev) {
    if (!touchTracking || !ev.touches || ev.touches.length !== 1) return;
    var t = ev.touches[0];
    if (Math.abs(t.clientX - touchStartX) > 8 || Math.abs(t.clientY - touchStartY) > 8) {
      touchMoved = true;
      cancelEmptyLongPress();
    }
  }

  function onTouchEnd(ev) {
    cancelEmptyLongPress();
    var wasTracking = touchTracking;
    var wasMoved = touchMoved;
    var wasEmptyLP = emptyLongPressFired;
    var hadSel = hadSelectionAtTouchStart;
    var dt = Date.now() - lastTouchStartMs;

    touchTracking = false;
    touchMoved = false;

    if (!entry.overlayActive || !wasTracking || wasMoved || wasEmptyLP) return;
    if (ev && ev.type === 'touchcancel') return;

    if (dt < 300 && !entry.selectionChangedDuringTouch) {
      if (hadSel) {
        // Short tap while selection or floating pill was active -> dismiss cleanly
        // without popping up the soft keyboard on the dismissal tap.
        suppressNextClickFocusUntil = Date.now() + 400;
        clearOverlaySelectionForEntry(entry);
        if (activeSelectionPill && activeSelectionPill.entry === entry) {
          hideSelectionPill();
        }
      } else if (!isOverlaySelectionActive(entry)) {
        pendingTapFocusUntil = Date.now() + 400;
      }
    }
  }

  function onContextMenuCapture(ev) {
    if (!entry.overlayActive) return;
    if (isIgnoredTerminalUiTarget(ev.target)) return;

    // CRITICAL: Stop contextmenu BEFORE it reaches xterm's `this.element` handler,
    // which otherwise moves & focuses `this.textarea` (opening Gboard!) and calls
    // `this.textarea.select()` (destroying Chromium's native text selection & ActionMode!).
    // Do NOT call ev.preventDefault() when selecting text so Android WebView's native
    // GestureLongPress handles + floating ActionMode proceed uninterrupted.
    if (typeof ev.stopPropagation === 'function') {
      ev.stopPropagation();
    }
    if (typeof ev.stopImmediatePropagation === 'function') {
      ev.stopImmediatePropagation();
    }

    var cx = typeof ev.clientX === 'number' ? ev.clientX : touchStartX;
    var cy = typeof ev.clientY === 'number' ? ev.clientY : touchStartY;

    if (isOverlaySelectionActive(entry)) {
      cancelEmptyLongPress();
      blurTerminalAndKeyboard(term);
      showFloatingSelectionPill(entry, 'selection');
      return;
    }

    // Blink dispatches `contextmenu` before word selection / `selectionchange`. Wait ~90ms
    // (multiple 60Hz frames) so `selectionchange` settles without flashing the empty pill.
    cancelEmptyLongPress();
    emptyContextTimer = setTimeout(function () {
      emptyContextTimer = null;
      if (destroyed) return;
      if (isOverlaySelectionActive(entry)) {
        blurTerminalAndKeyboard(term);
        showFloatingSelectionPill(entry, 'selection');
      } else {
        emptyLongPressFired = true;
        suppressNextClickFocusUntil = Date.now() + 500;
        showFloatingSelectionPill(entry, 'empty', cx, cy);
      }
    }, 90);
  }

  function onMouseDownCapture(ev) {
    if (!entry.overlayActive) return;
    if (isIgnoredTerminalUiTarget(ev.target)) return;
    // Only intercept touch-compatibility mousedown or active selection taps so
    // xterm's SelectionService/UPc never calls preventDefault() or steals focus.
    // Pure desktop/mouse interactions keep full xterm mouse selection behavior.
    var fromRecentTouch = (Date.now() - lastTouchStartMs) < 850;
    if (fromRecentTouch || hadSelectionAtTouchStart || isOverlaySelectionActive(entry)) {
      if (typeof ev.stopPropagation === 'function') {
        ev.stopPropagation();
      }
      // If tapping cleanly while keyboard/textarea is already focused (no selection),
      // prevent mousedown from momentarily blurring the textarea before click runs.
      if (!hadSelectionAtTouchStart && !isOverlaySelectionActive(entry) &&
          term.textarea && document.activeElement === term.textarea && ev.cancelable) {
        ev.preventDefault();
      }
    }
  }

  function onClick(ev) {
    if (!entry.overlayActive) return;
    if (isIgnoredTerminalUiTarget(ev.target)) return;
    var now = Date.now();
    if (emptyLongPressFired || now < suppressNextClickFocusUntil) {
      emptyLongPressFired = false;
      return;
    }
    if (isOverlaySelectionActive(entry)) {
      return;
    }
    if (now < pendingTapFocusUntil) {
      pendingTapFocusUntil = 0;
      try {
        if (typeof term.focus === 'function') {
          term.focus();
        }
      } catch (_) {}
    }
  }

  function onScrollStart() {
    cancelEmptyLongPress();
    touchMoved = true;
    touchTracking = false;
    pendingTapFocusUntil = 0;
    if (entry.selectionChangedDuringTouch || entry.selectionFrozen) {
      return;
    }
    if (isOverlaySelectionActive(entry)) {
      clearOverlaySelectionForEntry(entry);
    }
    if (activeSelectionPill && activeSelectionPill.entry === entry) {
      hideSelectionPill();
    }
  }

  // Subscribe cleanly to xterm's own event emitters (zero broad MutationObservers, zero polling!)
  function addDisposable(d) {
    if (d && typeof d.dispose === 'function') disposables.push(d);
  }
  try { if (typeof term.onRender === 'function') addDisposable(term.onRender(scheduleSync)); } catch (_) {}
  try { if (typeof term.onScroll === 'function') addDisposable(term.onScroll(scheduleSync)); } catch (_) {}
  try { if (typeof term.onResize === 'function') addDisposable(term.onResize(scheduleSync)); } catch (_) {}
  try {
    if (term.buffer && typeof term.buffer.onBufferChange === 'function') {
      addDisposable(term.buffer.onBufferChange(scheduleSync));
    }
  } catch (_) {}

  containerEl.addEventListener('touchstart', onTouchStart, { passive: true, capture: true });
  containerEl.addEventListener('touchmove', onTouchMove, { passive: true, capture: true });
  containerEl.addEventListener('touchend', onTouchEnd, { passive: true, capture: true });
  containerEl.addEventListener('touchcancel', onTouchEnd, { passive: true, capture: true });
  containerEl.addEventListener('contextmenu', onContextMenuCapture, true);
  containerEl.addEventListener('mousedown', onMouseDownCapture, true);
  containerEl.addEventListener('click', onClick, false);

  updateActiveState();
  if (entry.overlayActive) {
    syncNow();
  }

  return {
    syncNow: syncNow,
    scheduleSync: scheduleSync,
    updateActiveState: updateActiveState,
    onScrollStart: onScrollStart,
    cancelEmptyLongPress: cancelEmptyLongPress,
    destroy: function () {
      destroyed = true;
      cancelEmptyLongPress();
      if (syncRaf) {
        try {
          if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(syncRaf);
        } catch (_) {}
        syncRaf = 0;
      }
      containerEl.removeEventListener('touchstart', onTouchStart, { capture: true });
      containerEl.removeEventListener('touchmove', onTouchMove, { capture: true });
      containerEl.removeEventListener('touchend', onTouchEnd, { capture: true });
      containerEl.removeEventListener('touchcancel', onTouchEnd, { capture: true });
      containerEl.removeEventListener('contextmenu', onContextMenuCapture, true);
      containerEl.removeEventListener('mousedown', onMouseDownCapture, true);
      containerEl.removeEventListener('click', onClick, false);
      while (disposables.length > 0) {
        var d = disposables.pop();
        try { d.dispose(); } catch (_) {}
      }
      clearOverlaySelectionForEntry(entry);
      if (activeSelectionPill && activeSelectionPill.entry === entry) {
        hideSelectionPill();
      }
      if (selectLayer && selectLayer.parentNode) {
        try { selectLayer.parentNode.removeChild(selectLayer); } catch (_) {}
      }
      try {
        if (term.element && term.element.classList) {
          term.element.classList.remove('agy-term-native-select');
        }
      } catch (_) {}
      entry.selectLayer = null;
      entry.overlayActive = false;
      rowPool = [];
    }
  };
}

/**
 * patches/terminal_mobile/manager.js - Terminal registry, active-terminal
 * tracking, docked toolbar + scroll-to-bottom pill lifecycle, visibility/viewport
 * safe re-fit, and Android hardware Back hook for the Select & Copy sheet.
 */

var terminalEntries = [];
var activeTerminalEntry = null;
var backHookInstalled = false;
var viewportRefitInstalled = false;

function findEntryByTerm(term) {
  for (var i = 0; i < terminalEntries.length; i++) {
    if (terminalEntries[i].term === term) return terminalEntries[i];
  }
  return null;
}

function findTerminalByTextarea(target) {
  for (var i = 0; i < terminalEntries.length; i++) {
    var e = terminalEntries[i];
    if (e.term && e.term.textarea === target) return e;
  }
  return null;
}

function getActiveTerminal() {
  if (activeTerminalEntry && activeTerminalEntry.containerEl && activeTerminalEntry.containerEl.isConnected) {
    return activeTerminalEntry.term;
  }
  for (var i = terminalEntries.length - 1; i >= 0; i--) {
    var e = terminalEntries[i];
    if (e.containerEl && e.containerEl.isConnected) {
      activeTerminalEntry = e;
      return e.term;
    }
  }
  return null;
}

function refitAllVisibleTerminals() {
  for (var i = 0; i < terminalEntries.length; i++) {
    var e = terminalEntries[i];
    if (e.selectionController && typeof e.selectionController.updateActiveState === 'function') {
      try { e.selectionController.updateActiveState(); } catch (_) {}
    }
    if (e.selectionFrozen) {
      e.pendingRefitAfterSelection = true;
      continue;
    }
    e.pendingRefitAfterSelection = false;
    if (e.containerEl && isValidResizeContainer(e.containerEl) && typeof e.fitFn === 'function') {
      try { e.fitFn(); } catch (_) {}
    }
    if (e.selectionController && typeof e.selectionController.scheduleSync === 'function') {
      try { e.selectionController.scheduleSync(); } catch (_) {}
    }
  }
  if (typeof repositionActiveSelectionPill === 'function') {
    try { repositionActiveSelectionPill(); } catch (_) {}
  }
}

function setToolbarCollapsed(collapsed) {
  var next = Boolean(collapsed);
  writeToolbarCollapsedPref(next);
  for (var i = 0; i < terminalEntries.length; i++) {
    var e = terminalEntries[i];
    if (e.toolbar && e.toolbar.el) {
      if (next) e.toolbar.el.classList.add('collapsed');
      else e.toolbar.el.classList.remove('collapsed');
    }
  }
  setTimeout(refitAllVisibleTerminals, 30);
}

function installBackButtonHook() {
  if (backHookInstalled) return;
  backHookInstalled = true;

  function wrap() {
    var prev = window.__agHandleAndroidBack;
    if (prev && prev.__agyTermWrapped) return;
    var wrapped = function () {
      try {
        if (activeCopyModal) {
          closeSelectCopyModal();
          return true;
        }
        if (typeof dismissActiveTerminalSelectionOrPill === 'function' && dismissActiveTerminalSelectionOrPill()) {
          return true;
        }
      } catch (_) {}
      if (typeof prev === 'function') {
        return prev.apply(this, arguments);
      }
      return false;
    };
    wrapped.__agyTermWrapped = true;
    window.__agHandleAndroidBack = wrapped;
  }

  wrap();
  if (document && document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', wrap, { once: true });
  }
  setTimeout(wrap, 200);
}

function installViewportRefitListeners() {
  if (viewportRefitInstalled) return;
  viewportRefitInstalled = true;

  var timer = null;
  function scheduleRefit() {
    if (timer) clearTimeout(timer);
    timer = setTimeout(function () {
      timer = null;
      refitAllVisibleTerminals();
    }, 60);
  }

  try {
    if (window.visualViewport && typeof window.visualViewport.addEventListener === 'function') {
      window.visualViewport.addEventListener('resize', scheduleRefit, { passive: true });
    }
    if (typeof window.addEventListener === 'function') {
      window.addEventListener('resize', scheduleRefit, { passive: true });
      window.addEventListener('orientationchange', function () {
        setTimeout(scheduleRefit, 150);
      }, { passive: true });
    }
  } catch (_) {}
}

function findHostEl(containerEl) {
  if (!containerEl) return null;
  try {
    if (typeof containerEl.closest === 'function') {
      var activeHost = containerEl.closest('[data-testid="terminal-active"]');
      if (activeHost) return activeHost;
    }
  } catch (_) {}
  return containerEl.parentElement || null;
}

function registerTerminal(term, containerEl, onResize, fitFn) {
  if (!term || !containerEl) return;
  ensureTerminalMobileStyles();
  installBackButtonHook();
  installViewportRefitListeners();

  var existing = findEntryByTerm(term);
  if (existing) {
    if (existing.containerEl !== containerEl) {
      unregisterTerminal(term);
    } else {
      existing.onResize = onResize;
      existing.fitFn = fitFn;
      activeTerminalEntry = existing;
      return;
    }
  }

  var hostEl = findHostEl(containerEl);
  var entry = {
    term: term,
    containerEl: containerEl,
    hostEl: hostEl,
    onResize: onResize,
    fitFn: fitFn,
    toolbar: null,
    scrollBottomBtn: null,
    selectionController: null,
    cleanupScroll: null,
    cleanupFocus: null,
    popoverObserver: null,
    onActive: function () {
      activeTerminalEntry = entry;
    },
    updateScrollBottomPill: function () {
      if (!entry.scrollBottomBtn) return;
      if (isTermScrolledUp(term)) {
        entry.scrollBottomBtn.classList.add('visible');
      } else {
        entry.scrollBottomBtn.classList.remove('visible');
      }
    }
  };

  if (hostEl) {
    hostEl.classList.add('agy-term-host');
    containerEl.classList.add('agy-term-viewport-wrap');

    // Floating jump-to-bottom button inside the viewport wrap (above toolbar)
    var bottomBtn = document.createElement('button');
    bottomBtn.type = 'button';
    bottomBtn.className = 'agy-term-scroll-bottom-btn';
    bottomBtn.setAttribute('data-testid', 'terminal-scroll-bottom-btn');
    bottomBtn.setAttribute('aria-label', 'Scroll to bottom');
    bottomBtn.textContent = '\u2193 Bottom';
    bottomBtn.addEventListener('mousedown', function (ev) {
      if (ev.cancelable) ev.preventDefault();
    });
    bottomBtn.addEventListener('click', function (ev) {
      ev.preventDefault();
      triggerTermHaptic('tap');
      try {
        if (typeof term.scrollToBottom === 'function') term.scrollToBottom();
      } catch (_) {}
      entry.updateScrollBottomPill();
      if (entry.selectionController && typeof entry.selectionController.scheduleSync === 'function') {
        entry.selectionController.scheduleSync();
      }
      keepTerminalFocus(term);
    });
    containerEl.appendChild(bottomBtn);
    entry.scrollBottomBtn = bottomBtn;

    if (shouldShowMobileToolbar()) {
      entry.toolbar = buildTerminalToolbar(entry);
      hostEl.appendChild(entry.toolbar.el);
    }
  }

  entry.selectionController = typeof attachTerminalNativeSelection === 'function'
    ? attachTerminalNativeSelection(entry)
    : null;
  entry.cleanupScroll = attachTerminalTouchScroll(entry);

  var onFocusIn = function () {
    activeTerminalEntry = entry;
    if (entry.selectionFrozen) return;
    if (typeof entry.fitFn === 'function' && isValidResizeContainer(containerEl)) {
      try { entry.fitFn(); } catch (_) {}
    }
  };
  containerEl.addEventListener('focusin', onFocusIn, true);
  containerEl.addEventListener('pointerdown', onFocusIn, { passive: true, capture: true });
  entry.cleanupFocus = function () {
    containerEl.removeEventListener('focusin', onFocusIn, true);
    containerEl.removeEventListener('pointerdown', onFocusIn, { capture: true });
  };

  // Observe side-panel popover visibility/style changes so reopening triggers a clean fit.
  try {
    if (typeof MutationObserver === 'function' && typeof containerEl.closest === 'function') {
      var popover = containerEl.closest('[data-testid="side-panel-popover-content"]');
      if (popover && popover.parentElement) {
        var obsTimer = null;
        var mo = new MutationObserver(function () {
          if (obsTimer) clearTimeout(obsTimer);
          obsTimer = setTimeout(function () {
            obsTimer = null;
            if (entry.selectionFrozen) {
              entry.pendingRefitAfterSelection = true;
              return;
            }
            entry.pendingRefitAfterSelection = false;
            if (isValidResizeContainer(containerEl) && typeof entry.fitFn === 'function') {
              try { entry.fitFn(); } catch (_) {}
            }
          }, 40);
        });
        mo.observe(popover, { attributes: true, attributeFilter: ['style', 'class'] });
        mo.observe(popover.parentElement, { attributes: true, attributeFilter: ['style', 'class'] });
        entry.popoverObserver = function () {
          if (obsTimer) clearTimeout(obsTimer);
          mo.disconnect();
        };
      }
    }
  } catch (_) {}

  terminalEntries.push(entry);
  activeTerminalEntry = entry;

  // Trigger a clean re-fit once the docked toolbar reserves its bottom height.
  if (typeof fitFn === 'function') {
    setTimeout(function () {
      if (entry.selectionFrozen) {
        entry.pendingRefitAfterSelection = true;
        return;
      }
      if (isValidResizeContainer(containerEl)) {
        try { fitFn(); } catch (_) {}
      }
    }, 20);
  }
}

function unregisterTerminal(term) {
  var idx = -1;
  for (var i = 0; i < terminalEntries.length; i++) {
    if (terminalEntries[i].term === term) {
      idx = i;
      break;
    }
  }
  if (idx === -1) return;
  var entry = terminalEntries[idx];
  terminalEntries.splice(idx, 1);

  if (activeCopyModal && activeCopyModal.term === term) {
    closeSelectCopyModal({ refocus: false });
  }
  if (entry.selectionController && typeof entry.selectionController.destroy === 'function') {
    try { entry.selectionController.destroy(); } catch (_) {}
  }
  if (typeof entry.cleanupScroll === 'function') {
    try { entry.cleanupScroll(); } catch (_) {}
  }
  if (typeof entry.cleanupFocus === 'function') {
    try { entry.cleanupFocus(); } catch (_) {}
  }
  if (typeof entry.popoverObserver === 'function') {
    try { entry.popoverObserver(); } catch (_) {}
  }
  if (entry.toolbar && typeof entry.toolbar.destroy === 'function') {
    try { entry.toolbar.destroy(); } catch (_) {}
  }
  if (entry.scrollBottomBtn && entry.scrollBottomBtn.parentNode) {
    try { entry.scrollBottomBtn.parentNode.removeChild(entry.scrollBottomBtn); } catch (_) {}
  }
  if (entry.hostEl) {
    try { entry.hostEl.classList.remove('agy-term-host'); } catch (_) {}
  }
  if (entry.containerEl) {
    try { entry.containerEl.classList.remove('agy-term-viewport-wrap'); } catch (_) {}
  }

  if (activeTerminalEntry === entry) {
    activeTerminalEntry = terminalEntries.length > 0 ? terminalEntries[terminalEntries.length - 1] : null;
  }
  if (terminalEntries.length === 0 && typeof setNativeTerminalContext === 'function') {
    setNativeTerminalContext(false);
  }
}

function setToolbarEnabled(enabled) {
  toolbarEnabledOverride = enabled === null || enabled === undefined ? null : Boolean(enabled);
  var show = shouldShowMobileToolbar();
  for (var i = 0; i < terminalEntries.length; i++) {
    var e = terminalEntries[i];
    if (show && !e.toolbar && e.hostEl) {
      e.toolbar = buildTerminalToolbar(e);
      e.hostEl.appendChild(e.toolbar.el);
    } else if (!show && e.toolbar) {
      e.toolbar.destroy();
      e.toolbar = null;
    }
    if (e.selectionController && typeof e.selectionController.updateActiveState === 'function') {
      try { e.selectionController.updateActiveState(); } catch (_) {}
    }
  }
  setTimeout(refitAllVisibleTerminals, 30);
}

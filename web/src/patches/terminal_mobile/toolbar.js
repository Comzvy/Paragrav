/**
 * patches/terminal_mobile/toolbar.js - Compact theme-aware mobile extra-keys
 * toolbar with arrow keys, VT100 control keys, sticky Ctrl (Android IME +
 * hardware keyboard safe), press-and-hold repeat, Select/Copy/Paste, and collapse toggle.
 */

var stickyCtrlArmed = false;
var lastCtrlInterceptMs = 0;
var ctrlButtonRefs = [];
var ctrlInterceptorInstalled = false;

function syncCtrlButtonStyles() {
  for (var i = ctrlButtonRefs.length - 1; i >= 0; i--) {
    var btn = ctrlButtonRefs[i];
    if (!btn || !btn.isConnected) {
      ctrlButtonRefs.splice(i, 1);
      continue;
    }
    if (stickyCtrlArmed) {
      btn.classList.add('active');
      btn.setAttribute('aria-pressed', 'true');
    } else {
      btn.classList.remove('active');
      btn.setAttribute('aria-pressed', 'false');
    }
  }
}

function setStickyCtrl(armed) {
  stickyCtrlArmed = Boolean(armed);
  syncCtrlButtonStyles();
}

function sendSequenceToTerminal(term, seq) {
  if (!term || !seq) return false;
  try {
    if (typeof term.input === 'function') {
      term.input(seq, true);
      return true;
    }
  } catch (_) {}
  return false;
}

function sendKeyToTerminal(keyId, term) {
  var target = term || (typeof getActiveTerminal === 'function' ? getActiveTerminal() : null);
  if (!target) return false;

  if (keyId === 'ctrl') {
    setStickyCtrl(!stickyCtrlArmed);
    triggerTermHaptic('tap');
    keepTerminalFocus(target);
    return true;
  }

  var appCursor = Boolean(target.modes && target.modes.applicationCursorKeysMode);
  var seq = getKeySequence(keyId, {
    appCursorKeys: appCursor,
    ctrlActive: stickyCtrlArmed
  });
  if (!seq) return false;

  if (stickyCtrlArmed) {
    setStickyCtrl(false);
  }
  var ok = sendSequenceToTerminal(target, seq);
  keepTerminalFocus(target);
  return ok;
}

function keepTerminalFocus(term) {
  try {
    if (term && typeof term.focus === 'function' && (!term.textarea || document.activeElement !== term.textarea)) {
      term.focus();
    }
  } catch (_) {}
}

function pasteClipboardToTerminal(term) {
  var target = term || (typeof getActiveTerminal === 'function' ? getActiveTerminal() : null);
  if (!target) return Promise.resolve(false);
  if (typeof clearActiveTerminalSelection === 'function') {
    try { clearActiveTerminalSelection(); } catch (_) {}
  }
  return readClipboardText().then(function (text) {
    if (!text) {
      showTermToast('Clipboard is empty');
      return false;
    }
    try {
      if (typeof target.paste === 'function') {
        target.paste(text);
      } else if (typeof target.input === 'function') {
        target.input(text, true);
      }
      triggerTermHaptic('tap');
      keepTerminalFocus(target);
      return true;
    } catch (_) {
      return false;
    }
  });
}

function installStickyCtrlInterceptor() {
  if (ctrlInterceptorInstalled || !document) return;
  ctrlInterceptorInstalled = true;

  function findEntryForTextarea(target) {
    if (!target || typeof findTerminalByTextarea !== 'function') return null;
    return findTerminalByTextarea(target);
  }

  function consumeStickyCtrlChar(term, ch, ev) {
    var ctrlSeq = mapCtrlChar(ch);
    if (!ctrlSeq) return false;
    var now = Date.now();
    if (now - lastCtrlInterceptMs < 35) return false;
    lastCtrlInterceptMs = now;
    setStickyCtrl(false);
    if (ev) {
      if (typeof ev.preventDefault === 'function' && ev.cancelable) ev.preventDefault();
      if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
      if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
    }
    try {
      if (term.textarea) term.textarea.value = '';
    } catch (_) {}
    sendSequenceToTerminal(term, ctrlSeq);
    return true;
  }

  // 1. Hardware keyboards & soft keyboards emitting real key names on keydown
  document.addEventListener('keydown', function (ev) {
    if (!stickyCtrlArmed) return;
    var entry = findEntryForTextarea(ev.target);
    if (!entry) return;
    var k = ev.key;
    if (!k || k === 'Unidentified' || k === 'Process' || k === 'Dead' || k === 'Control' || k === 'Shift' || k === 'Alt' || k === 'Meta') {
      return;
    }
    if (k.length === 1) {
      consumeStickyCtrlChar(entry.term, k, ev);
      return;
    }
    var arrowMap = { ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right', Home: 'home', End: 'end' };
    if (arrowMap[k]) {
      var seq = getKeySequence(arrowMap[k], {
        appCursorKeys: Boolean(entry.term.modes && entry.term.modes.applicationCursorKeysMode),
        ctrlActive: true
      });
      setStickyCtrl(false);
      if (ev.cancelable) ev.preventDefault();
      if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
      sendSequenceToTerminal(entry.term, seq);
    }
  }, true);

  // 2. Android Gboard / IME input path (keydown fires keyCode 229, real char arrives on beforeinput/input/compositionend)
  document.addEventListener('beforeinput', function (ev) {
    if (!stickyCtrlArmed) return;
    if (!ev.cancelable || ev.inputType === 'insertCompositionText') return;
    var entry = findEntryForTextarea(ev.target);
    if (!entry) return;
    var data = typeof ev.data === 'string' ? ev.data : '';
    if (data.length >= 1) {
      consumeStickyCtrlChar(entry.term, data.charAt(data.length - 1), ev);
    }
  }, true);

  document.addEventListener('input', function (ev) {
    if (!stickyCtrlArmed) return;
    if (ev.isComposing || ev.inputType === 'insertCompositionText') return;
    if (typeof ev.inputType === 'string' && ev.inputType.indexOf('delete') === 0) return;
    var entry = findEntryForTextarea(ev.target);
    if (!entry) return;
    var data = typeof ev.data === 'string' ? ev.data : (ev.target && ev.target.value ? ev.target.value : '');
    if (data.length >= 1) {
      consumeStickyCtrlChar(entry.term, data.charAt(data.length - 1), ev);
    }
  }, true);

  document.addEventListener('compositionend', function (ev) {
    if (!stickyCtrlArmed) return;
    var entry = findEntryForTextarea(ev.target);
    if (!entry) return;
    var data = typeof ev.data === 'string' ? ev.data : '';
    if (data.length >= 1) {
      consumeStickyCtrlChar(entry.term, data.charAt(data.length - 1), ev);
    }
  }, true);
}

function buildTerminalToolbar(entry) {
  installStickyCtrlInterceptor();

  var toolbar = document.createElement('div');
  toolbar.className = 'agy-term-toolbar';
  toolbar.setAttribute('data-testid', 'terminal-mobile-toolbar');
  toolbar.setAttribute('role', 'toolbar');
  toolbar.setAttribute('aria-label', 'Terminal navigation and shortcut keys');

  var collapsed = readToolbarCollapsedPref();
  if (collapsed) {
    toolbar.classList.add('collapsed');
  }

  var repeatTimers = [];
  function clearRepeat() {
    while (repeatTimers.length > 0) {
      var item = repeatTimers.pop();
      if (item.kind === 'timeout') clearTimeout(item.id);
      else clearInterval(item.id);
    }
  }

  function preventFocusLoss(ev) {
    if (ev && ev.cancelable) ev.preventDefault();
  }

  function makeKeyButton(spec, onFire) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-term-key' + (spec.kind ? ' ' + spec.kind : '');
    btn.textContent = spec.label;
    btn.title = spec.title || spec.label;
    btn.setAttribute('aria-label', spec.title || spec.label);
    btn.setAttribute('data-term-key', spec.id);

    if (spec.modifier) {
      ctrlButtonRefs.push(btn);
      if (stickyCtrlArmed) {
        btn.classList.add('active');
        btn.setAttribute('aria-pressed', 'true');
      } else {
        btn.setAttribute('aria-pressed', 'false');
      }
    }

    // Prevent mouse/pointer focus theft so tapping keys never dismisses the Android soft keyboard.
    btn.addEventListener('mousedown', preventFocusLoss);

    var touchMoved = false;
    var touchStartX = 0;
    var touchStartY = 0;
    var repeatedByTouch = false;
    var lastTouchFireMs = 0;

    btn.addEventListener('touchstart', function (ev) {
      if (!ev.touches || ev.touches.length !== 1) return;
      touchMoved = false;
      repeatedByTouch = false;
      touchStartX = ev.touches[0].clientX;
      touchStartY = ev.touches[0].clientY;

      if (spec.repeat) {
        clearRepeat();
        var tid = setTimeout(function () {
          if (touchMoved) return;
          repeatedByTouch = true;
          lastTouchFireMs = Date.now();
          onFire();
          var iid = setInterval(function () {
            if (touchMoved) {
              clearRepeat();
              return;
            }
            lastTouchFireMs = Date.now();
            onFire();
          }, 75);
          repeatTimers.push({ kind: 'interval', id: iid });
        }, 360);
        repeatTimers.push({ kind: 'timeout', id: tid });
      }
    }, { passive: true });

    btn.addEventListener('touchmove', function (ev) {
      if (!ev.touches || ev.touches.length !== 1) return;
      var dx = Math.abs(ev.touches[0].clientX - touchStartX);
      var dy = Math.abs(ev.touches[0].clientY - touchStartY);
      if (dx > 10 || dy > 10) {
        touchMoved = true;
        clearRepeat();
      }
    }, { passive: true });

    btn.addEventListener('touchend', function (ev) {
      clearRepeat();
      if (touchMoved) return;
      if (repeatedByTouch) {
        lastTouchFireMs = Date.now();
        if (ev.cancelable) ev.preventDefault();
        return;
      }
      lastTouchFireMs = Date.now();
      if (ev.cancelable) ev.preventDefault();
      triggerTermHaptic('tap');
      onFire();
    }, { passive: false });

    btn.addEventListener('touchcancel', function () {
      touchMoved = true;
      clearRepeat();
    }, { passive: true });

    btn.addEventListener('click', function (ev) {
      if (Date.now() - lastTouchFireMs < 400) {
        return;
      }
      ev.preventDefault();
      triggerTermHaptic('tap');
      onFire();
    });

    return btn;
  }

  function appendKeyButton(parentEl, spec) {
    var btn = makeKeyButton(spec, function () {
      sendKeyToTerminal(spec.id, entry.term);
    });
    parentEl.appendChild(btn);
  }

  // Row 1: Primary navigation & control keys (Esc, Tab, Ctrl, ^C, arrows, ^D, ^L, ^Z, Home, End, PgUp, PgDn)
  var row1 = document.createElement('div');
  row1.className = 'agy-term-row';
  var row1Scroll = document.createElement('div');
  row1Scroll.className = 'agy-term-scroll-keys';

  for (var i = 0; i < TOOLBAR_ROW_PRIMARY.length; i++) {
    appendKeyButton(row1Scroll, TOOLBAR_ROW_PRIMARY[i]);
  }
  row1.appendChild(row1Scroll);
  toolbar.appendChild(row1);

  // Row 2: Common symbols (/, -, |, ~, Enter) + pinned Select / Copy / Paste / Collapse actions
  var row2 = document.createElement('div');
  row2.className = 'agy-term-row';
  var row2Scroll = document.createElement('div');
  row2Scroll.className = 'agy-term-scroll-keys';

  for (var j = 0; j < TOOLBAR_ROW_SYMBOLS.length; j++) {
    appendKeyButton(row2Scroll, TOOLBAR_ROW_SYMBOLS[j]);
  }

  var actionsGroup = document.createElement('div');
  actionsGroup.className = 'agy-term-actions-group';

  var selectBtn = makeKeyButton({ id: 'select', label: 'Select', title: 'Open selectable text view to copy', kind: 'action' }, function () {
    openSelectCopyModal(entry.term);
  });
  var copyBtn = makeKeyButton({ id: 'copy', label: 'Copy', title: 'Copy selected or visible terminal output', kind: 'action' }, function () {
    copySelectionOrVisible(entry.term);
  });
  var pasteBtn = makeKeyButton({ id: 'paste', label: 'Paste', title: 'Paste clipboard into terminal', kind: 'action' }, function () {
    pasteClipboardToTerminal(entry.term);
  });
  var collapseBtn = makeKeyButton({ id: 'collapse', label: '\u2304', title: 'Hide terminal key bar', kind: 'collapse-btn' }, function () {
    setToolbarCollapsed(true);
  });

  actionsGroup.appendChild(selectBtn);
  actionsGroup.appendChild(copyBtn);
  actionsGroup.appendChild(pasteBtn);
  actionsGroup.appendChild(collapseBtn);

  row2.appendChild(row2Scroll);
  row2.appendChild(actionsGroup);
  toolbar.appendChild(row2);

  // Compact pill shown when collapsed
  var expandPill = document.createElement('button');
  expandPill.type = 'button';
  expandPill.className = 'agy-term-expand-pill';
  expandPill.setAttribute('data-testid', 'terminal-mobile-toolbar-expand');
  expandPill.setAttribute('aria-label', 'Show terminal shortcut keys');
  expandPill.textContent = '\u2328 Keys';
  expandPill.addEventListener('mousedown', preventFocusLoss);
  expandPill.addEventListener('click', function (ev) {
    ev.preventDefault();
    triggerTermHaptic('tap');
    setToolbarCollapsed(false);
    keepTerminalFocus(entry.term);
  });
  toolbar.appendChild(expandPill);

  return {
    el: toolbar,
    destroy: function () {
      clearRepeat();
      try {
        if (toolbar.parentNode) toolbar.parentNode.removeChild(toolbar);
      } catch (_) {}
      syncCtrlButtonStyles();
    }
  };
}

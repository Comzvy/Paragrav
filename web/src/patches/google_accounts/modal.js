/**
 * patches/google_accounts/modal.js - Google Accounts & Auto-Switch management modal
 * with clean View-Usage-style per-model remaining quota breakdown.
 */

var MODAL_ID = 'agy-google-accounts-modal';
var activeGaSwipeCtrl = null;
var activeGaPickerCleanup = null;
var lastRenderedModalSig = '';
var lastRenderedCcSig = '';
var lastRenderedOcSig = '';
var lastRenderedXaiSig = '';
var lastRenderedChatGptSig = '';
var lastRenderedClaudeSig = '';

function closeGaAccountPicker(opts) {
  if (typeof activeGaPickerCleanup === 'function') {
    var fn = activeGaPickerCleanup;
    activeGaPickerCleanup = null;
    try { fn(opts); } catch (_) {}
  }
}

function createGaCheckSvg() {
  var ns = 'http://www.w3.org/2000/svg';
  if (typeof document.createElementNS === 'function') {
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('width', '14');
    svg.setAttribute('height', '14');
    svg.setAttribute('viewBox', '0 0 16 16');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2.3');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    var path = document.createElementNS(ns, 'path');
    path.setAttribute('d', 'M3.25 8.5L6.5 11.75L12.75 4.75');
    svg.appendChild(path);
    return svg;
  }
  var fallback = document.createElement('span');
  fallback.textContent = '\u2713';
  return fallback;
}

function openGaAccountPicker(config) {
  ensureGaStyles();
  closeGaAccountPicker({ force: true });
  try {
    if (typeof window !== 'undefined' && typeof window.__agCloseOptionPicker === 'function') {
      window.__agCloseOptionPicker({ force: true });
    }
  } catch (_) {}

  var backdrop = document.createElement('div');
  backdrop.className = 'agy-ga-picker-backdrop';
  var pSheet = document.createElement('div');
  pSheet.className = 'agy-ga-picker-sheet';

  var pHandle = document.createElement('div');
  pHandle.className = 'agy-sheet-handle';
  pHandle.setAttribute('aria-label', 'Swipe down to dismiss');
  var pPill = document.createElement('div');
  pPill.className = 'agy-sheet-handle-pill';
  pHandle.appendChild(pPill);
  pSheet.appendChild(pHandle);

  var pHead = document.createElement('div');
  pHead.className = 'agy-ga-picker-head';
  var pTitle = document.createElement('div');
  pTitle.className = 'agy-ga-picker-title';
  pTitle.textContent = config.title || 'Select account';
  pHead.appendChild(pTitle);
  if (config.subtitle) {
    var pSub = document.createElement('div');
    pSub.className = 'agy-ga-picker-sub';
    pSub.textContent = config.subtitle;
    pHead.appendChild(pSub);
  }

  var groups = Array.isArray(config.groups) ? config.groups : [];
  var totalItems = 0;
  groups.forEach(function (g) {
    if (g && Array.isArray(g.items)) totalItems += g.items.length;
  });

  var query = '';
  var sInput = null;
  if (config.searchable || totalItems >= 6) {
    sInput = document.createElement('input');
    sInput.type = 'text';
    sInput.className = 'agy-ga-picker-search';
    sInput.placeholder = config.searchPlaceholder || 'Filter accounts...';
    sInput.autocomplete = 'off';
    sInput.spellcheck = false;
    sInput.addEventListener('input', function (e) {
      query = String((e.target && e.target.value) || '').trim().toLowerCase();
      renderList();
    });
    sInput.addEventListener('keydown', function (e) {
      if (e && (e.key === 'Escape' || e.keyCode === 27) && !e.isComposing && sInput.value) {
        e.preventDefault();
        e.stopPropagation();
        if (typeof e.stopImmediatePropagation === 'function') e.stopImmediatePropagation();
        sInput.value = '';
        query = '';
        renderList();
      }
    });
    pHead.appendChild(sInput);
  }
  pSheet.appendChild(pHead);

  var pList = document.createElement('div');
  pList.className = 'agy-ga-picker-list';
  pSheet.appendChild(pList);

  backdrop.appendChild(pSheet);
  document.body.appendChild(backdrop);

  var closed = false;
  var dismissing = false;
  var gaSwipe = null;

  function finishClose() {
    if (closed) return;
    closed = true;
    try {
      if (typeof document.removeEventListener === 'function') {
        document.removeEventListener('keydown', onPickerKeyDown, true);
      }
    } catch (_) {}
    if (gaSwipe && typeof gaSwipe.destroy === 'function') {
      try { gaSwipe.destroy(); } catch (_) {}
    }
    if (backdrop.parentNode) backdrop.parentNode.removeChild(backdrop);
    if (activeGaPickerCleanup === handlePickerClose) {
      activeGaPickerCleanup = null;
    }
  }

  function dismissPicker() {
    if (closed || dismissing) return;
    dismissing = true;
    if (gaSwipe && typeof gaSwipe.dismissAnimated === 'function') {
      gaSwipe.dismissAnimated();
    } else {
      finishClose();
    }
  }

  function handlePickerClose(opts) {
    if (opts && opts.force) {
      finishClose();
      return;
    }
    dismissPicker();
  }

  function onPickerKeyDown(ev) {
    if (!ev || closed) return;
    if (ev.key === 'Escape' || ev.keyCode === 27) {
      if (sInput && sInput.value) return;
      ev.preventDefault();
      ev.stopPropagation();
      if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
      dismissPicker();
    }
  }
  if (typeof document.addEventListener === 'function') {
    document.addEventListener('keydown', onPickerKeyDown, true);
  }

  activeGaPickerCleanup = handlePickerClose;
  if (typeof window !== 'undefined' && typeof window.__agAttachSwipeDismiss === 'function') {
    gaSwipe = window.__agAttachSwipeDismiss(backdrop, pSheet, finishClose, {
      scrollSelector: '.agy-ga-picker-list',
      headerSelector: '.agy-ga-picker-head',
      handleEl: pHandle
    });
  }

  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) dismissPicker();
  });

  function renderList() {
    pList.innerHTML = '';
    var renderedGroups = 0;
    for (var i = 0; i < groups.length; i++) {
      var g = groups[i];
      if (!g || !Array.isArray(g.items)) continue;
      var gLabelLow = String(g.label || '').toLowerCase();
      var filtered = !query ? g.items : g.items.filter(function (it) {
        if (!it) return false;
        var hay = (String(it.label || '') + ' ' + String(it.sub || '') + ' ' + gLabelLow).toLowerCase();
        return hay.indexOf(query) !== -1;
      });
      if (filtered.length === 0) continue;
      if (renderedGroups > 0) {
        var sep = document.createElement('div');
        sep.className = 'agy-ga-picker-sep';
        pList.appendChild(sep);
      }
      renderedGroups++;
      if (g.label) {
        var gHdr = document.createElement('div');
        gHdr.className = 'agy-ga-picker-group';
        gHdr.textContent = g.label;
        pList.appendChild(gHdr);
      }
      for (var j = 0; j < filtered.length; j++) {
        (function (it) {
          var isSel = String(it.value) === String(config.value);
          var rowBtn = document.createElement('button');
          rowBtn.type = 'button';
          rowBtn.className = 'agy-ga-picker-item' + (isSel ? ' selected' : '');
          rowBtn.setAttribute('role', 'option');
          rowBtn.setAttribute('aria-selected', isSel ? 'true' : 'false');

          var main = document.createElement('div');
          main.className = 'agy-ga-picker-item-main';
          var lbl = document.createElement('div');
          lbl.className = 'agy-ga-picker-item-label';
          lbl.textContent = it.label || '';
          if (it.label) lbl.title = it.label;
          main.appendChild(lbl);
          if (it.sub) {
            var subEl = document.createElement('div');
            subEl.className = 'agy-ga-picker-item-sub';
            subEl.textContent = it.sub;
            subEl.title = it.sub;
            main.appendChild(subEl);
          }
          rowBtn.appendChild(main);

          if (it.badge || isSel) {
            var rWrap = document.createElement('div');
            rWrap.className = 'agy-ga-picker-item-right';
            if (it.badge) {
              var bdg = document.createElement('span');
              bdg.className = it.badgeCls || 'agy-ga-pill ok';
              bdg.textContent = it.badge;
              rWrap.appendChild(bdg);
            }
            if (isSel) {
              var chk = document.createElement('span');
              chk.className = 'agy-ga-picker-check';
              chk.appendChild(createGaCheckSvg());
              rWrap.appendChild(chk);
            }
            rowBtn.appendChild(rWrap);
          }

          rowBtn.addEventListener('click', function () {
            dismissPicker();
            if (typeof config.onSelect === 'function') config.onSelect(it.value, it);
          });
          pList.appendChild(rowBtn);
        })(filtered[j]);
      }
    }
  }

  renderList();
}

function createGaAccountPickerSlot(opts) {
  var card = document.createElement('div');
  card.className = 'agy-ga-slot';

  var head = document.createElement('div');
  head.className = 'agy-ga-slot-head';
  var label = document.createElement('span');
  label.className = 'agy-ga-slot-label';
  label.textContent = opts.title || 'Account';
  var badge = document.createElement('span');
  badge.className = 'agy-ga-src-badge ' + (opts.badgeCls || 'google');
  badge.textContent = opts.badgeText || 'Google Account';
  head.appendChild(label);
  head.appendChild(badge);
  card.appendChild(head);

  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'agy-ga-picker-btn';
  if (typeof opts.title === 'string') btn.title = opts.title;

  var valSpan = document.createElement('span');
  valSpan.className = 'agy-ga-picker-val';
  valSpan.textContent = opts.selectedLabel || '';
  valSpan.title = opts.selectedLabel || '';
  btn.appendChild(valSpan);

  var chev = document.createElement('span');
  chev.className = 'agy-ga-picker-chev';
  chev.innerHTML = '<svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4.5L6 7.5L9 4.5"/></svg>';
  btn.appendChild(chev);

  if (typeof opts.onClick === 'function') {
    btn.addEventListener('click', opts.onClick);
  }
  card.appendChild(btn);
  return card;
}

function createGaPlusSvg() {
  return '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" aria-hidden="true"><path d="M8 3.25v9.5M3.25 8h9.5"/></svg>';
}

function createGaMoreSvg() {
  return '<svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><circle cx="3.2" cy="8" r="1.35"/><circle cx="8" cy="8" r="1.35"/><circle cx="12.8" cy="8" r="1.35"/></svg>';
}

function createGaCheckCircleSvg() {
  return '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8" cy="8" r="6.25"/><path d="M5.2 8.2L7.1 10.1L10.9 6.1"/></svg>';
}

function createGaKeySvg() {
  return '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="5.5" cy="8" r="2.75"/><path d="M8.25 8h5.25M11.5 8v2.25M13.25 8v1.75"/></svg>';
}

function createGaChevronRightSvg() {
  return '<svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5.2 3.2L9 7L5.2 10.8"/></svg>';
}

function createGaProviderToolbar(opts) {
  var options = opts || {};
  var bar = document.createElement('div');
  bar.className = 'agy-ga-toolbar';

  var meta = document.createElement('div');
  meta.className = 'agy-ga-toolbar-meta';
  meta.textContent = options.metaText || '';
  bar.appendChild(meta);

  var right = document.createElement('div');
  right.className = 'agy-ga-toolbar-right';

  var pill = document.createElement('button');
  pill.type = 'button';
  pill.className = 'agy-ga-provider-pill';
  pill.setAttribute('aria-label', (options.providerLabel || 'Provider') + ' — switch provider');

  var dot = document.createElement('span');
  dot.className = 'agy-ga-provider-dot ' + (options.providerDotCls || 'google');
  pill.appendChild(dot);

  var lbl = document.createElement('span');
  lbl.className = 'agy-ga-provider-label';
  lbl.textContent = options.providerLabel || '';
  pill.appendChild(lbl);

  var chev = document.createElement('span');
  chev.className = 'agy-ga-picker-chev';
  chev.innerHTML = '<svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 4.5L6 7.5L9 4.5"/></svg>';
  pill.appendChild(chev);

  if (typeof options.onSelectProvider === 'function') {
    pill.addEventListener('click', options.onSelectProvider);
  }
  right.appendChild(pill);

  if (typeof options.onAdd === 'function') {
    var addFab = document.createElement('button');
    addFab.type = 'button';
    addFab.className = 'agy-ga-fab-add';
    addFab.setAttribute('aria-label', options.addLabel || 'Add account');
    addFab.title = options.addLabel || 'Add account';
    addFab.disabled = !!options.addDisabled;
    addFab.innerHTML = createGaPlusSvg();
    addFab.addEventListener('click', options.onAdd);
    right.appendChild(addFab);
  }

  bar.appendChild(right);
  return bar;
}

var activeGaModalA11y = null;
var activeGaEscFallback = null;

function closeGoogleAccountsModal() {
  modalState.isOpen = false;
  modalState.isUnifiedModal = false;
  modalState.isActionPending = false;
  modalState.pendingRemoveId = '';
  modalState.pendingRemoveProvider = '';
  lastRenderedModalSig = '';
  if (typeof unifiedModalState === 'object' && unifiedModalState) {
    unifiedModalState = { root: null, tab: 'google', body: null, footer: null, providerSlotHost: null };
  }
  closeGaAccountPicker({ force: true });
  if (activeGaModalA11y) {
    try { activeGaModalA11y.detach(); } catch (_) {}
    activeGaModalA11y = null;
  }
  if (activeGaEscFallback && typeof document !== 'undefined') {
    try { document.removeEventListener('keydown', activeGaEscFallback, true); } catch (_) {}
    activeGaEscFallback = null;
  }
  if (activeGaSwipeCtrl) {
    try { activeGaSwipeCtrl.destroy(); } catch (_) {}
    activeGaSwipeCtrl = null;
  }
  var existing = document.getElementById(MODAL_ID);
  if (existing && existing.parentNode) {
    existing.parentNode.removeChild(existing);
  }
}

function isNativeGoogleAccountsSheetSupported() {
  try {
    if (typeof window === 'undefined') return false;
    if (window.__AG_DESKTOP_PLATFORM__ === 'windows') return false;
    if (typeof document !== 'undefined' && document.documentElement &&
        document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows') {
      return false;
    }
    if (window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl) return false;
    var a = window.Android;
    if (!a || typeof a.openNativeSheet !== 'function') return false;
    if (typeof a.isNativeSheetsSupported === 'function' && !a.isNativeSheetsSupported()) {
      return false;
    }
    return Boolean(getBridgeToken());
  } catch (_) {
    return false;
  }
}

function tryOpenNativeGoogleAccountsSheet() {
  if (!isNativeGoogleAccountsSheetSupported()) return false;
  try {
    var a = window.Android;
    var tok = getBridgeToken();
    return Boolean(a && tok && a.openNativeSheet(tok, 'google_accounts'));
  } catch (_) {
    return false;
  }
}

function openGoogleAccountsModal(opts) {
  var options = (opts && typeof opts === 'object') ? opts : {};
  var preferWeb = !!options.preferWeb;
  if (!preferWeb && tryOpenNativeGoogleAccountsSheet()) {
    return true;
  }
  ensureGaStyles();
  if (typeof ensureAccountCallbacksInstalled === 'function') ensureAccountCallbacksInstalled();
  closeGoogleAccountsModal();
  try {
    var ae = document.activeElement;
    if (ae && (ae.tagName === 'INPUT' || ae.tagName === 'TEXTAREA' || ae.tagName === 'SELECT') && typeof ae.blur === 'function') {
      ae.blur();
    }
  } catch (_) {}
  modalState.isOpen = true;
  modalState.isUnifiedModal = true;
  modalState.statusMsg = '';
  modalState.statusKind = '';
  modalState.ccStatusMsg = '';
  modalState.ccStatusKind = '';
  modalState.ocStatusMsg = '';
  modalState.ocStatusKind = '';
  modalState.xaiStatusMsg = '';
  modalState.xaiStatusKind = '';
  modalState.xaiStatusTarget = '';
  modalState.showOcAddForm = false;
  modalState.showXaiAddForm = false;

  var backdrop = document.createElement('div');
  backdrop.id = MODAL_ID;
  backdrop.className = 'agy-ga-backdrop';
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) {
      if (activeGaSwipeCtrl) activeGaSwipeCtrl.dismissAnimated();
      else closeGoogleAccountsModal();
    }
  });

  var modal = document.createElement('div');
  modal.className = 'agy-ga-modal unified';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'Account');
  modal.setAttribute('data-agy-ga-unified', '1');

  var handle = document.createElement('div');
  handle.className = 'agy-sheet-handle';
  handle.title = 'Swipe down to dismiss';
  var handlePill = document.createElement('div');
  handlePill.className = 'agy-sheet-handle-pill';
  handle.appendChild(handlePill);
  modal.appendChild(handle);

  var header = document.createElement('div');
  header.className = 'agy-ga-header-unified';

  var titleWrap = document.createElement('div');
  var title = document.createElement('div');
  title.className = 'agy-ga-title-lg';
  title.textContent = 'Account';
  var sub = document.createElement('div');
  sub.className = 'agy-ga-subtitle';
  sub.textContent = 'Manage your plan, credentials, and account connections.';
  titleWrap.appendChild(title);
  titleWrap.appendChild(sub);

  var closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-ga-close-btn';
  closeBtn.setAttribute('aria-label', 'Close Account');
  closeBtn.title = 'Close';
  closeBtn.innerHTML = typeof createGaCloseSvg === 'function' ? createGaCloseSvg() : '\u00d7';
  closeBtn.addEventListener('click', function () {
    if (activeGaSwipeCtrl) activeGaSwipeCtrl.dismissAnimated();
    else closeGoogleAccountsModal();
  });

  header.appendChild(titleWrap);
  header.appendChild(closeBtn);
  modal.appendChild(header);

  var body = document.createElement('div');
  body.className = 'agy-ga-body';

  var shell = document.createElement('div');
  shell.className = 'agy-ga-embedded';
  shell.setAttribute('data-agy-account-embedded', '1');
  shell.style.display = 'flex';
  shell.style.flexDirection = 'column';
  shell.style.gap = '12px';
  shell.style.width = '100%';

  var providerSlotHost = document.createElement('div');
  providerSlotHost.className = 'agy-ga-provider-slot-host';

  var innerBody = document.createElement('div');
  innerBody.className = 'agy-ga-embedded-body';
  var innerFooter = document.createElement('div');
  innerFooter.className = 'agy-ga-embedded-footer';

  shell.appendChild(providerSlotHost);
  shell.appendChild(innerBody);
  shell.appendChild(innerFooter);
  body.appendChild(shell);
  modal.appendChild(body);

  var footer = document.createElement('div');
  footer.className = 'agy-ga-footer';
  modal.appendChild(footer);

  backdrop.appendChild(modal);
  document.body.appendChild(backdrop);

  if (typeof window !== 'undefined' && window.__agModalA11y && typeof window.__agModalA11y.attach === 'function') {
    activeGaModalA11y = window.__agModalA11y.attach(backdrop, modal, function () {
      if (activeGaSwipeCtrl) activeGaSwipeCtrl.dismissAnimated();
      else closeGoogleAccountsModal();
    }, { label: 'Account' });
  } else {
    activeGaEscFallback = function (ev) {
      if (ev && (ev.key === 'Escape' || ev.keyCode === 27) && !ev.isComposing) {
        if (activeGaSwipeCtrl) activeGaSwipeCtrl.dismissAnimated();
        else closeGoogleAccountsModal();
      }
    };
    document.addEventListener('keydown', activeGaEscFallback, true);
  }

  if (typeof window.__agAttachSwipeDismiss === 'function') {
    activeGaSwipeCtrl = window.__agAttachSwipeDismiss(backdrop, modal, closeGoogleAccountsModal, {
      scrollSelector: '.agy-ga-body',
      headerEl: header,
      handleEl: handle
    });
  }

  var initialTab = (typeof options.initialTab === 'string' && options.initialTab)
    ? options.initialTab
    : ((typeof embeddedAccountState === 'object' && embeddedAccountState && embeddedAccountState.tab) || 'google');

  unifiedModalState = {
    root: shell,
    tab: initialTab,
    body: innerBody,
    footer: innerFooter,
    providerSlotHost: providerSlotHost
  };

  invalidateAccountsCache();
  if (typeof renderProviderStateActive === 'function') {
    renderProviderStateActive(unifiedModalState, true);
  } else {
    renderModalContent(innerBody, innerFooter, true);
    refreshLiveQuota(true);
  }
  return true;
}

function buildModalRenderSignature(data) {
  try {
    return JSON.stringify({
      ok: !(data && data.ok === false),
      error: (data && data.error) || '',
      statusKind: modalState.statusKind || '',
      statusMsg: modalState.statusMsg || '',
      pending: !!(data && data.pendingAddAccount),
      hasDiskToken: !!(data && data.hasDiskToken),
      selectedGoogleId: modalState.selectedGoogleId || '',
      pendingRemoveId: modalState.pendingRemoveId || '',
      accounts: Array.isArray(data && data.accounts) ? data.accounts : []
    });
  } catch (_) {
    return '';
  }
}

function removeGoogleAccountById(acct, body, footer, onDone) {
  if (!acct) return;
  callBridge('removeGoogleAccount', acct.id);
  invalidateAccountsCache();
  if (modalState.selectedGoogleId === acct.id) {
    modalState.selectedGoogleId = '';
  }
  if (modalState.pendingRemoveId === acct.id) {
    modalState.pendingRemoveId = '';
    modalState.pendingRemoveProvider = '';
  }
  modalState.statusMsg = 'Removed account ' + (acct.email || acct.id);
  modalState.statusKind = 'ok';
  if (typeof onDone === 'function') {
    onDone();
  } else {
    renderModalContent(body, footer, true);
  }
  if (typeof updateProviderToolbarForState === 'function') {
    if (typeof embeddedAccountState === 'object' && embeddedAccountState && embeddedAccountState.body === body) {
      updateProviderToolbarForState(embeddedAccountState);
    }
    if (typeof unifiedModalState === 'object' && unifiedModalState && unifiedModalState.body === body) {
      updateProviderToolbarForState(unifiedModalState);
    }
  }
}

function switchGoogleAccountNow(acct, body, footer, isEmbedded, onDone) {
  if (!acct) return;
  modalState.isActionPending = true;
  setTimeout(function () {
    var raw = callBridge('switchGoogleAccount', acct.id);
    var res = parseJsonSafe(raw, {});
    modalState.isActionPending = false;
    if (!modalState.isOpen && !isEmbedded) {
      if (res && res.switched && res.seamless) {
        refreshAfterSwitch(res.activeEmail || acct.email || '', res.activeDisplayName || acct.displayName || '');
      }
      return;
    }
    if (res && res.switched && res.seamless) {
      modalState.statusMsg = 'Switched seamlessly to ' + (res.activeEmail || acct.email || acct.id);
      modalState.statusKind = 'ok';
      refreshAfterSwitch(res.activeEmail || acct.email || '', res.activeDisplayName || acct.displayName || '');
      if (typeof onDone === 'function') onDone();
      else renderModalContent(body, footer, true);
    } else if (res && res.switched) {
      if (!isEmbedded) {
        closeGoogleAccountsModal();
      } else {
        invalidateAccountsCache();
        if (typeof onDone === 'function') onDone();
        else renderModalContent(body, footer, true);
      }
    } else {
      modalState.statusMsg = (res && res.error) ? res.error : 'Failed to switch Google account';
      modalState.statusKind = 'err';
      if (typeof onDone === 'function') onDone();
      else renderModalContent(body, footer, true);
    }
  }, 20);
}

function openHeroMoreActionPicker(acct, allAccounts, body, footer, isFocusedView, onRerender) {
  var items = [];
  items.push({
    value: '__refresh_quota__',
    label: 'Refresh Quota',
    sub: 'Sync latest model quota from Google'
  });
  if (!acct.active) {
    items.push({
      value: '__use_now__',
      label: 'Use This Account Now',
      sub: 'Switch active OAuth session to ' + (acct.email || acct.id)
    });
  }
  if (isFocusedView && Array.isArray(allAccounts) && allAccounts.length > 1) {
    items.push({
      value: ALL_ACCOUNTS_OPTION,
      label: 'View All Accounts (' + allAccounts.length + ')',
      sub: 'Show every saved Google account card'
    });
  }
  items.push({
    value: '__remove_account__',
    label: 'Remove Account',
    sub: 'Disconnect and delete saved token for ' + (acct.email || acct.id),
    badge: 'Danger',
    badgeCls: 'agy-ga-pill err'
  });
  openGaAccountPicker({
    title: acct.email || acct.displayName || acct.id,
    subtitle: 'Account actions',
    value: '',
    searchable: false,
    groups: [{ label: 'Actions', items: items }],
    onSelect: function (val) {
      if (val === '__refresh_quota__') {
        if (typeof refreshLiveQuota === 'function') refreshLiveQuota(true);
        modalState.statusMsg = 'Refreshing quota...';
        modalState.statusKind = 'ok';
        if (typeof onRerender === 'function') onRerender();
      } else if (val === '__use_now__') {
        var isEmbedded = !!(body && body.closest && body.closest('[data-agy-account-embedded]'));
        switchGoogleAccountNow(acct, body, footer, isEmbedded, onRerender);
      } else if (val === ALL_ACCOUNTS_OPTION) {
        modalState.selectedGoogleId = ALL_ACCOUNTS_OPTION;
        modalState.pendingRemoveId = '';
        if (typeof onRerender === 'function') onRerender();
      } else if (val === '__remove_account__') {
        modalState.pendingRemoveProvider = 'google';
        modalState.pendingRemoveId = acct.id;
        if (typeof onRerender === 'function') onRerender();
      }
    }
  });
}

function buildQuotaBentoGrid(acct) {
  var rawModels = Array.isArray(acct.quotaModels) ? acct.quotaModels : [];
  var models = collapseModelsForDisplay(rawModels);
  if (models.length === 0) {
    var hintText = '';
    if (acct.active) {
      var planLow = String(acct.planName || '').toLowerCase();
      if (/enterprise|gateway|cloud|business|workspace|team/.test(planLow)) {
        hintText = 'Managed by your organization / Enterprise plan.';
      } else {
        hintText = 'Active account — quota details will appear once synced.';
      }
    } else {
      hintText = 'Switch to this account once to sync model quota details.';
    }
    var wrapEmpty = document.createElement('div');
    wrapEmpty.className = 'agy-ga-quota-grid';
    var emptyTile = document.createElement('div');
    emptyTile.className = 'agy-ga-quota-tile full-span';
    var emptyGroup = document.createElement('div');
    emptyGroup.className = 'agy-ga-quota-group';
    emptyGroup.textContent = 'QUOTA';
    var emptyHint = document.createElement('div');
    emptyHint.className = 'agy-ga-hint';
    emptyHint.textContent = hintText;
    emptyTile.appendChild(emptyGroup);
    emptyTile.appendChild(emptyHint);
    wrapEmpty.appendChild(emptyTile);
    return wrapEmpty;
  }

  var now = Date.now();
  var grid = document.createElement('div');
  grid.className = 'agy-ga-quota-grid';
  var single = models.length === 1;
  for (var i = 0; i < models.length; i++) {
    var m = models[i];
    if (!m || !m.label) continue;
    var halves = splitQuotaLabel(m.label);
    var tile = document.createElement('div');
    tile.className = 'agy-ga-quota-tile' + (single ? ' full-span' : '');

    var groupEl = document.createElement('div');
    groupEl.className = 'agy-ga-quota-group';
    groupEl.textContent = halves.group;
    groupEl.title = halves.group;
    tile.appendChild(groupEl);

    var row = document.createElement('div');
    row.className = 'agy-ga-quota-tile-row';

    var winEl = document.createElement('span');
    winEl.className = 'agy-ga-quota-window';
    winEl.textContent = halves.windowLabel;
    winEl.title = formatQuotaLabel(m.label);

    var pct = typeof m.remainingPercent === 'number' ? m.remainingPercent : -1;
    var pctEl = document.createElement('span');
    pctEl.className = 'agy-ga-quota-pct';
    if (m.disabled) {
      pctEl.textContent = 'Off';
    } else if (pct >= 0) {
      pctEl.textContent = pct + '%';
    } else {
      pctEl.textContent = '—';
    }

    row.appendChild(winEl);
    row.appendChild(pctEl);
    tile.appendChild(row);

    var bar = document.createElement('div');
    bar.className = 'agy-ga-quota-bar-full';
    var fill = document.createElement('div');
    fill.className = 'agy-ga-quota-fill ' + (m.disabled ? 'low' : (pct >= 50 ? 'high' : (pct > 0 ? 'mid' : 'low')));
    fill.style.width = (m.disabled ? 0 : (pct >= 0 ? pct : 0)) + '%';
    bar.appendChild(fill);
    tile.appendChild(bar);

    var remMs = (m.resetTimeMs && m.resetTimeMs > now) ? (m.resetTimeMs - now) : 0;
    var resetEl = document.createElement('div');
    resetEl.className = 'agy-ga-quota-reset';
    if (m.disabled) {
      resetEl.textContent = 'Unavailable';
    } else if (pct === 0 && remMs > 0) {
      resetEl.textContent = 'Resets in ' + formatDurationMs(remMs);
    } else if (pct === 100) {
      resetEl.textContent = remMs > 0 ? ('Full • ' + formatDurationMs(remMs)) : 'Full quota';
    } else if (pct >= 0) {
      resetEl.textContent = remMs > 0 ? ('Resets in ' + formatDurationMs(remMs)) : 'Available';
    } else {
      resetEl.textContent = 'Ready';
    }
    tile.appendChild(resetEl);

    grid.appendChild(tile);
  }
  return grid;
}

function buildHeroAccountCard(acct, allAccounts, body, footer, isFocusedView, onRerender) {
  var card = document.createElement('div');
  card.className = 'agy-ga-bento-hero';

  var top = document.createElement('div');
  top.className = 'agy-ga-hero-top';

  var avatar = document.createElement('div');
  avatar.className = 'agy-ga-avatar hero';
  avatar.textContent = getAccountInitial(acct);

  var info = document.createElement('div');
  info.className = 'agy-ga-hero-info';

  var emailEl = document.createElement('div');
  emailEl.className = 'agy-ga-hero-email';
  emailEl.textContent = acct.email || acct.displayName || acct.id;

  var subParts = [];
  if (acct.planName) subParts.push(acct.planName);
  if (acct.inCooldown) subParts.push('Cooldown');
  var subEl = document.createElement('div');
  subEl.className = 'agy-ga-hero-sub';
  subEl.textContent = subParts.join(' • ') || 'Google OAuth account';
  info.appendChild(emailEl);
  info.appendChild(subEl);

  var right = document.createElement('div');
  right.className = 'agy-ga-hero-right';

  var statusPill = document.createElement('span');
  if (acct.active && acct.inCooldown) {
    statusPill.className = 'agy-ga-hero-status warn';
  } else if (acct.active) {
    statusPill.className = 'agy-ga-hero-status';
  } else {
    statusPill.className = 'agy-ga-hero-status saved';
  }
  var statusDot = document.createElement('span');
  statusDot.className = 'agy-ga-hero-status-dot';
  statusPill.appendChild(statusDot);
  statusPill.appendChild(document.createTextNode(
    acct.active && acct.inCooldown ? 'Cooldown' : (acct.active ? 'Active' : 'Saved')
  ));
  right.appendChild(statusPill);

  var moreBtn = document.createElement('button');
  moreBtn.type = 'button';
  moreBtn.className = 'agy-ga-hero-more';
  moreBtn.setAttribute('aria-label', 'Account actions');
  moreBtn.title = 'Account actions';
  moreBtn.innerHTML = createGaMoreSvg();
  moreBtn.addEventListener('click', function (ev) {
    if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
    openHeroMoreActionPicker(acct, allAccounts, body, footer, isFocusedView, onRerender);
  });
  right.appendChild(moreBtn);

  top.appendChild(avatar);
  top.appendChild(info);
  top.appendChild(right);
  card.appendChild(top);

  var div = document.createElement('div');
  div.className = 'agy-ga-hero-div';
  card.appendChild(div);

  var foot = document.createElement('div');
  foot.className = 'agy-ga-hero-foot';

  var avail = document.createElement('div');
  avail.className = 'agy-ga-hero-avail';
  var chkWrap = document.createElement('span');
  chkWrap.style.display = 'inline-flex';
  chkWrap.style.alignItems = 'center';
  chkWrap.innerHTML = createGaCheckCircleSvg();
  var availTxt = document.createElement('span');
  availTxt.className = 'agy-ga-hero-avail-text';
  availTxt.textContent = acct.quotaSummary || (acct.active ? 'OAuth session active' : 'OAuth token saved');
  avail.appendChild(chkWrap);
  avail.appendChild(availTxt);

  var syncBtn = document.createElement('button');
  syncBtn.type = 'button';
  syncBtn.className = 'agy-ga-sync-pill';
  syncBtn.textContent = (Array.isArray(acct.quotaModels) && acct.quotaModels.length > 0) ? 'Quota synced' : 'Sync quota';
  syncBtn.title = 'Refresh quota now';
  syncBtn.addEventListener('click', function () {
    if (typeof refreshLiveQuota === 'function') refreshLiveQuota(true);
    modalState.statusMsg = 'Refreshing quota...';
    modalState.statusKind = 'ok';
    if (typeof onRerender === 'function') onRerender();
  });

  foot.appendChild(avail);
  foot.appendChild(syncBtn);
  card.appendChild(foot);

  return card;
}

function buildAddAnotherAccountTile(onClick, disabled, rowMode) {
  var tile = document.createElement('button');
  tile.type = 'button';
  tile.className = 'agy-ga-add-tile' + (rowMode ? ' row' : '');
  tile.disabled = !!disabled;
  var icon = document.createElement('span');
  icon.style.display = 'inline-flex';
  icon.style.alignItems = 'center';
  icon.innerHTML = createGaPlusSvg();
  var lbl = document.createElement('span');
  lbl.textContent = rowMode ? 'Add another account' : 'Add';
  tile.appendChild(icon);
  tile.appendChild(lbl);
  if (typeof onClick === 'function') {
    tile.addEventListener('click', onClick);
  }
  return tile;
}

function buildSwitchAccountSection(accounts, focusedId, data, body, footer, isEmbedded, onRerender) {
  var section = document.createElement('div');
  section.style.display = 'flex';
  section.style.flexDirection = 'column';
  section.style.gap = '8px';
  section.style.width = '100%';

  var head = document.createElement('div');
  head.className = 'agy-ga-section-head';
  var kicker = document.createElement('div');
  kicker.className = 'agy-ga-section-kicker';
  kicker.textContent = 'SWITCH ACCOUNT';
  head.appendChild(kicker);

  if (isEmbedded && accounts.length > 1) {
    var allLink = document.createElement('button');
    allLink.type = 'button';
    allLink.className = 'agy-ga-section-link';
    allLink.textContent = 'All (' + accounts.length + ') ›';
    allLink.addEventListener('click', function () {
      modalState.selectedGoogleId = ALL_ACCOUNTS_OPTION;
      modalState.pendingRemoveId = '';
      if (typeof onRerender === 'function') onRerender();
      else renderModalContent(body, footer, true);
    });
    head.appendChild(allLink);
  }
  section.appendChild(head);

  var otherAccounts = [];
  for (var i = 0; i < accounts.length; i++) {
    if (accounts[i] && accounts[i].id !== focusedId) {
      otherAccounts.push(accounts[i]);
    }
  }

  var canAdd = !(data && (data.pendingAddAccount || data.ok === false));
  var handleAddClick = function () {
    if (!canAdd) return;
    modalState.isActionPending = true;
    callBridge('beginAddGoogleAccount');
    if (!isEmbedded) {
      closeGoogleAccountsModal();
    }
  };

  if (otherAccounts.length === 0) {
    section.appendChild(buildAddAnotherAccountTile(handleAddClick, !canAdd, true));
    return section;
  }

  var addTile = buildAddAnotherAccountTile(handleAddClick, !canAdd, otherAccounts.length >= 2);
  if (otherAccounts.length === 1) {
    var rowWrap = document.createElement('div');
    rowWrap.className = 'agy-ga-switch-row';
    rowWrap.appendChild(buildSwitchAccountCard(otherAccounts[0], data, body, footer, isEmbedded, onRerender));
    rowWrap.appendChild(addTile);
    section.appendChild(rowWrap);
    return section;
  }

  var stack = document.createElement('div');
  stack.className = 'agy-ga-switch-stack';
  for (var j = 0; j < otherAccounts.length; j++) {
    stack.appendChild(buildSwitchAccountCard(otherAccounts[j], data, body, footer, isEmbedded, onRerender));
  }
  stack.appendChild(addTile);
  section.appendChild(stack);
  return section;
}

function buildSwitchAccountCard(acct, data, body, footer, isEmbedded, onRerender) {
  var card = document.createElement('div');
  card.className = 'agy-ga-switch-card';
  card.setAttribute('role', 'button');
  card.tabIndex = 0;

  var avatar = document.createElement('div');
  avatar.className = 'agy-ga-avatar sm ' + getAvatarToneClass(acct);
  avatar.textContent = getAccountInitial(acct);

  var info = document.createElement('div');
  info.className = 'agy-ga-switch-info';
  var emailEl = document.createElement('div');
  emailEl.className = 'agy-ga-switch-email';
  emailEl.textContent = acct.email || acct.displayName || acct.id;
  var subEl = document.createElement('div');
  subEl.className = 'agy-ga-switch-sub';
  var subParts = [acct.active ? 'Active' : 'Saved'];
  if (acct.planName) subParts.push(acct.planName);
  subEl.textContent = subParts.join(' • ');
  info.appendChild(emailEl);
  info.appendChild(subEl);

  card.appendChild(avatar);
  card.appendChild(info);

  var previewAction = function () {
    modalState.selectedGoogleId = acct.id;
    modalState.pendingRemoveId = '';
    if (typeof onRerender === 'function') onRerender();
    else renderModalContent(body, footer, true);
  };

  if (!acct.active) {
    var useBtn = document.createElement('button');
    useBtn.type = 'button';
    useBtn.className = 'agy-ga-switch-use';
    useBtn.textContent = 'Use Now';
    useBtn.addEventListener('click', function (ev) {
      if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
      useBtn.disabled = true;
      useBtn.textContent = '...';
      switchGoogleAccountNow(acct, body, footer, isEmbedded, onRerender);
    });
    card.appendChild(useBtn);
  } else {
    var activePill = document.createElement('span');
    activePill.className = 'agy-ga-pill active';
    activePill.textContent = 'Active';
    card.appendChild(activePill);
  }

  card.addEventListener('click', previewAction);
  card.addEventListener('keydown', function (ev) {
    if (ev && (ev.key === 'Enter' || ev.key === ' ')) {
      if (ev.preventDefault) ev.preventDefault();
      previewAction();
    }
  });
  return card;
}

function buildByokBannerCard(body, footer, isEmbedded, onRerender) {
  var banner = document.createElement('button');
  banner.type = 'button';
  banner.className = 'agy-ga-byok-banner';
  banner.title = 'Disconnect Google login (account stays saved) and use your own API keys';

  var left = document.createElement('div');
  left.className = 'agy-ga-byok-left';

  var icon = document.createElement('div');
  icon.className = 'agy-ga-byok-icon';
  icon.innerHTML = createGaKeySvg();

  var text = document.createElement('div');
  text.className = 'agy-ga-byok-text';
  var title = document.createElement('div');
  title.className = 'agy-ga-byok-title';
  title.textContent = 'Use BYOK Only';
  var sub = document.createElement('div');
  sub.className = 'agy-ga-byok-sub';
  sub.textContent = 'Route requests via your API keys';
  text.appendChild(title);
  text.appendChild(sub);

  left.appendChild(icon);
  left.appendChild(text);

  var chev = document.createElement('span');
  chev.className = 'agy-ga-byok-chev';
  chev.innerHTML = createGaChevronRightSvg();

  banner.appendChild(left);
  banner.appendChild(chev);
  banner.addEventListener('click', function () {
    modalState.isActionPending = true;
    banner.disabled = true;
    callBridge('enterLocalByokMode');
    if (!isEmbedded) {
      closeGoogleAccountsModal();
    } else {
      invalidateAccountsCache();
      modalState.statusMsg = 'Switched to BYOK Only mode';
      modalState.statusKind = 'ok';
      if (typeof onRerender === 'function') onRerender();
      else renderModalContent(body, footer, true);
      if (typeof updateProviderToolbarForState === 'function') {
        if (typeof embeddedAccountState === 'object' && embeddedAccountState && embeddedAccountState.body === body) {
          updateProviderToolbarForState(embeddedAccountState);
        }
        if (typeof unifiedModalState === 'object' && unifiedModalState && unifiedModalState.body === body) {
          updateProviderToolbarForState(unifiedModalState);
        }
      }
    }
  });
  return banner;
}

function appendRemoveConfirmBar(parent, acct, body, footer, rerender) {
  var bar = document.createElement('div');
  bar.className = 'agy-ga-confirm-bar';
  var cText = document.createElement('span');
  cText.className = 'agy-ga-confirm-text';
  cText.textContent = 'Remove ' + (acct.email || acct.id) + '?';
  var cActions = document.createElement('div');
  cActions.className = 'agy-ga-confirm-actions';
  var cancelRm = document.createElement('button');
  cancelRm.type = 'button';
  cancelRm.className = 'agy-ga-confirm-btn';
  cancelRm.textContent = 'Cancel';
  cancelRm.addEventListener('click', function () {
    modalState.pendingRemoveId = '';
    modalState.pendingRemoveProvider = '';
    rerender();
  });
  var doRm = document.createElement('button');
  doRm.type = 'button';
  doRm.className = 'agy-ga-confirm-btn danger';
  doRm.textContent = 'Remove';
  doRm.addEventListener('click', function () {
    doRm.disabled = true;
    removeGoogleAccountById(acct, body, footer, rerender);
  });
  cActions.appendChild(cancelRm);
  cActions.appendChild(doRm);
  bar.appendChild(cText);
  bar.appendChild(cActions);
  parent.appendChild(bar);
}

function renderModalContent(body, footer, force) {
  if (!body || !footer) return;
  if (!force && modalState.isActionPending) return;
  var data = fetchAccountsState();
  var sig = buildModalRenderSignature(data);
  if (!force && sig && sig === lastRenderedModalSig) return;
  lastRenderedModalSig = sig;
  var prevScrollTop = body.scrollTop || 0;
  var accounts = Array.isArray(data.accounts) ? data.accounts : [];
  var isEmbedded = !!(body.closest && body.closest('[data-agy-account-embedded]'));
  var rerender = function () {
    lastRenderedModalSig = '';
    renderModalContent(body, footer, true);
  };

  body.innerHTML = '';
  footer.innerHTML = '';

  if (modalState.statusMsg) {
    var st = document.createElement('div');
    st.className = 'agy-ga-status ' + (modalState.statusKind || 'ok');
    st.textContent = modalState.statusMsg;
    body.appendChild(st);
  }

  if (data.pendingAddAccount) {
    var pend = document.createElement('div');
    pend.className = 'agy-ga-notice';
    var pendRow = document.createElement('div');
    pendRow.className = 'agy-ga-row';
    pendRow.style.flexWrap = 'nowrap';
    var pendTxt = document.createElement('span');
    pendTxt.textContent = 'Adding new Google account...';
    var cancelBtn = document.createElement('button');
    cancelBtn.type = 'button';
    cancelBtn.className = 'agy-ga-btn agy-ga-btn-sm';
    cancelBtn.textContent = 'Cancel & Restore';
    cancelBtn.addEventListener('click', function () {
      modalState.isActionPending = true;
      cancelBtn.disabled = true;
      cancelBtn.textContent = 'Restoring...';
      callBridge('cancelAddGoogleAccount');
      closeGoogleAccountsModal();
    });
    pendRow.appendChild(pendTxt);
    pendRow.appendChild(cancelBtn);
    pend.appendChild(pendRow);
    body.appendChild(pend);
  }

  if (data && data.ok === false) {
    var errCard = document.createElement('div');
    errCard.className = 'agy-ga-status err';
    errCard.textContent = (data.error ? (data.error + ' — ') : '') +
      'Unable to read saved accounts. Force-close and reopen Paragrav to reconnect the native bridge.';
    body.appendChild(errCard);
  } else if (accounts.length === 0) {
    modalState.selectedGoogleId = '';
    modalState.pendingRemoveId = '';
    var emptyCard = document.createElement('div');
    emptyCard.className = 'agy-ga-section agy-ga-empty-bento agy-ga-hint';
    var emptyTitle = document.createElement('div');
    emptyTitle.style.fontSize = 'var(--text-sm, 13px)';
    emptyTitle.style.fontWeight = '700';
    emptyTitle.style.color = 'var(--foreground, inherit)';
    emptyTitle.textContent = 'No Google accounts signed in';
    var emptyDesc = document.createElement('div');
    emptyDesc.textContent = 'Paragrav works without Google login using BYOK (Settings -> AI Models & API Keys), or tap "+ Add Account" to sign in.';
    emptyCard.appendChild(emptyTitle);
    emptyCard.appendChild(emptyDesc);
    body.appendChild(emptyCard);
    if (isEmbedded) {
      body.appendChild(buildByokBannerCard(body, footer, isEmbedded, rerender));
    }
  } else {
    var selectedGoogleId = resolveDisplayedAccountId(modalState.selectedGoogleId, accounts, data.activeAccountId);
    modalState.selectedGoogleId = selectedGoogleId;
    var isAllView = selectedGoogleId === ALL_ACCOUNTS_OPTION;
    var selectedAcct = null;
    for (var si = 0; si < accounts.length; si++) {
      if (accounts[si] && accounts[si].id === selectedGoogleId) {
        selectedAcct = accounts[si];
        break;
      }
    }
    if (!isAllView && !selectedAcct && accounts.length > 0) {
      selectedAcct = accounts[0];
      modalState.selectedGoogleId = selectedAcct.id || '';
      selectedGoogleId = modalState.selectedGoogleId;
      isAllView = false;
    }

    if (!isAllView && selectedAcct) {
      body.appendChild(buildHeroAccountCard(selectedAcct, accounts, body, footer, true, rerender));
      body.appendChild(buildQuotaBentoGrid(selectedAcct));

      if (modalState.pendingRemoveId === selectedAcct.id && (!modalState.pendingRemoveProvider || modalState.pendingRemoveProvider === 'google')) {
        appendRemoveConfirmBar(body, selectedAcct, body, footer, rerender);
      }

      body.appendChild(buildSwitchAccountSection(accounts, selectedAcct.id, data, body, footer, isEmbedded, rerender));
    } else if (isAllView) {
      var headRow = document.createElement('div');
      headRow.className = 'agy-ga-section-head';
      var kicker = document.createElement('div');
      kicker.className = 'agy-ga-section-kicker';
      kicker.textContent = 'ALL ACCOUNTS (' + accounts.length + ')';
      var focusLink = document.createElement('button');
      focusLink.type = 'button';
      focusLink.className = 'agy-ga-section-link';
      focusLink.textContent = 'Focused view ›';
      focusLink.addEventListener('click', function () {
        var activeId = data.activeAccountId || (accounts[0] && accounts[0].id) || '';
        modalState.selectedGoogleId = activeId;
        modalState.pendingRemoveId = '';
        rerender();
      });
      headRow.appendChild(kicker);
      headRow.appendChild(focusLink);
      body.appendChild(headRow);

      for (var ai = 0; ai < accounts.length; ai++) {
        (function (acctItem) {
          if (!acctItem) return;
          var acctBlock = document.createElement('div');
          acctBlock.style.display = 'flex';
          acctBlock.style.flexDirection = 'column';
          acctBlock.style.gap = '10px';
          acctBlock.style.width = '100%';
          acctBlock.appendChild(buildHeroAccountCard(acctItem, accounts, body, footer, false, rerender));
          acctBlock.appendChild(buildQuotaBentoGrid(acctItem));
          if (modalState.pendingRemoveId === acctItem.id && (!modalState.pendingRemoveProvider || modalState.pendingRemoveProvider === 'google')) {
            appendRemoveConfirmBar(acctBlock, acctItem, body, footer, rerender);
          }
          body.appendChild(acctBlock);
        })(accounts[ai]);
      }

      var canAddAll = !(data && (data.pendingAddAccount || data.ok === false));
      body.appendChild(buildAddAnotherAccountTile(function () {
        if (!canAddAll) return;
        modalState.isActionPending = true;
        callBridge('beginAddGoogleAccount');
        if (!isEmbedded) closeGoogleAccountsModal();
      }, !canAddAll, true));
    }

    if (data.hasDiskToken) {
      body.appendChild(buildByokBannerCard(body, footer, isEmbedded, rerender));
    }
  }

  if (!isEmbedded) {
    if (accounts.length === 0) {
      var addBtn = document.createElement('button');
      addBtn.type = 'button';
      addBtn.className = 'agy-ga-btn agy-ga-btn-primary';
      addBtn.textContent = '+ Add Account';
      addBtn.disabled = !!(data.pendingAddAccount || data.ok === false);
      addBtn.addEventListener('click', function () {
        modalState.isActionPending = true;
        addBtn.disabled = true;
        addBtn.textContent = 'Starting...';
        callBridge('beginAddGoogleAccount');
        closeGoogleAccountsModal();
      });
      footer.appendChild(addBtn);
    }
    var footerRight = document.createElement('div');
    footerRight.className = 'agy-ga-hint';
    footerRight.textContent = (data && data.ok === false)
      ? 'Bridge unavailable'
      : (accounts.length === 1 ? '1 Google account saved' : (accounts.length + ' Google accounts saved'));
    footer.appendChild(footerRight);
  }

  if (prevScrollTop > 0) {
    body.scrollTop = prevScrollTop;
  }
}

function buildQuotaBreakdown(acct) {
  var rawModels = Array.isArray(acct.quotaModels) ? acct.quotaModels : [];
  var models = collapseModelsForDisplay(rawModels);
  if (models.length === 0) {
    var hint = document.createElement('div');
    hint.className = 'agy-ga-hint';
    if (acct.active) {
      var planLow = String(acct.planName || '').toLowerCase();
      if (/enterprise|gateway|cloud|business|workspace|team/.test(planLow)) {
        hint.textContent = 'Managed by your organization / Enterprise plan.';
      } else {
        hint.textContent = 'Active account — quota details will appear once synced.';
      }
    } else {
      hint.textContent = 'Switch to this account once to sync model quota details.';
    }
    return hint;
  }

  var now = Date.now();
  var box = document.createElement('div');
  box.className = 'agy-ga-quota-box';
  for (var i = 0; i < models.length; i++) {
    var m = models[i];
    if (!m || !m.label) continue;
    var row = document.createElement('div');
    row.className = 'agy-ga-quota-row';

    var name = document.createElement('span');
    name.className = 'agy-ga-quota-name';
    name.textContent = formatQuotaLabel(m.label);
    name.title = name.textContent;

    var pct = typeof m.remainingPercent === 'number' ? m.remainingPercent : -1;
    var bar = document.createElement('div');
    bar.className = 'agy-ga-quota-bar';
    var fill = document.createElement('div');
    fill.className = 'agy-ga-quota-fill ' + (m.disabled ? 'low' : (pct >= 50 ? 'high' : (pct > 0 ? 'mid' : 'low')));
    fill.style.width = (m.disabled ? 0 : (pct >= 0 ? pct : 0)) + '%';
    bar.appendChild(fill);

    var remMs = (m.resetTimeMs && m.resetTimeMs > now) ? (m.resetTimeMs - now) : 0;
    var val = document.createElement('span');
    val.className = 'agy-ga-quota-val';
    if (m.disabled) {
      val.textContent = 'Unavailable';
    } else if (pct === 0 && remMs > 0) {
      val.textContent = '0% • ' + formatDurationMs(remMs);
    } else if (pct >= 0) {
      val.textContent = pct + '%';
    } else {
      val.textContent = 'Ready';
    }

    row.appendChild(name);
    row.appendChild(bar);
    row.appendChild(val);
    box.appendChild(row);
  }
  return box;
}

function buildAccountCard(acct, idx, total, body, footer) {
  var card = document.createElement('div');
  card.className = 'agy-ga-card' + (acct.active ? ' active-acct' : '');

  var top = document.createElement('div');
  top.className = 'agy-ga-row';

  var left = document.createElement('div');
  left.style.display = 'flex';
  left.style.alignItems = 'center';
  left.style.gap = '7px';
  left.style.minWidth = '0';
  left.style.flex = '1 1 200px';

  var info = document.createElement('div');
  info.style.minWidth = '0';
  var emailEl = document.createElement('div');
  emailEl.className = 'agy-ga-email';
  emailEl.textContent = acct.email || acct.displayName || acct.id;
  var metaEl = document.createElement('div');
  metaEl.className = 'agy-ga-meta';
  var parts = [];
  if (acct.planName) parts.push(acct.planName);
  if (acct.quotaSummary) parts.push(acct.quotaSummary);
  metaEl.textContent = parts.join(' • ') || 'OAuth token saved';

  info.appendChild(emailEl);
  info.appendChild(metaEl);
  left.appendChild(info);

  var pills = document.createElement('div');
  pills.className = 'agy-ga-pills';

  var pill = document.createElement('span');
  if (acct.active) {
    pill.className = 'agy-ga-pill active';
    pill.textContent = 'Active';
  } else {
    pill.className = 'agy-ga-pill ok';
    pill.textContent = 'Saved';
  }
  pills.appendChild(pill);

  top.appendChild(left);
  top.appendChild(pills);
  card.appendChild(top);

  card.appendChild(buildQuotaBreakdown(acct));

  var actions = document.createElement('div');
  actions.className = 'agy-ga-actions';

  var isEmbedded = !!(body && body.closest && body.closest('[data-agy-account-embedded]'));

  if (!acct.active) {
    var useBtn = document.createElement('button');
    useBtn.type = 'button';
    useBtn.className = 'agy-ga-btn agy-ga-btn-sm agy-ga-btn-primary';
    useBtn.textContent = 'Use Now';
    useBtn.addEventListener('click', function () {
      modalState.isActionPending = true;
      useBtn.disabled = true;
      useBtn.textContent = 'Switching...';
      setTimeout(function () {
        var raw = callBridge('switchGoogleAccount', acct.id);
        var res = parseJsonSafe(raw, {});
        modalState.isActionPending = false;
        if (!modalState.isOpen && !isEmbedded) {
          if (res && res.switched && res.seamless) {
            refreshAfterSwitch(res.activeEmail || acct.email || '', res.activeDisplayName || acct.displayName || '');
          }
          return;
        }
        if (res && res.switched && res.seamless) {
          modalState.statusMsg = 'Switched seamlessly to ' + (res.activeEmail || acct.email || acct.id);
          modalState.statusKind = 'ok';
          refreshAfterSwitch(res.activeEmail || acct.email || '', res.activeDisplayName || acct.displayName || '');
          renderModalContent(body, footer, true);
        } else if (res && res.switched) {
          if (!isEmbedded) {
            closeGoogleAccountsModal();
          } else {
            invalidateAccountsCache();
            renderModalContent(body, footer, true);
          }
        } else {
          modalState.statusMsg = (res && res.error) ? res.error : 'Failed to switch Google account';
          modalState.statusKind = 'err';
          renderModalContent(body, footer, true);
        }
      }, 20);
    });
    actions.appendChild(useBtn);
  }

  var rmBtn = document.createElement('button');
  rmBtn.type = 'button';
  rmBtn.className = 'agy-ga-btn agy-ga-btn-sm agy-ga-btn-danger';
  rmBtn.textContent = 'Remove';
  rmBtn.addEventListener('click', function () {
    callBridge('removeGoogleAccount', acct.id);
    invalidateAccountsCache();
    if (modalState.selectedGoogleId === acct.id) {
      modalState.selectedGoogleId = '';
    }
    modalState.statusMsg = 'Removed account ' + (acct.email || acct.id);
    modalState.statusKind = 'ok';
    renderModalContent(body, footer, true);
  });
  actions.appendChild(rmBtn);

  card.appendChild(actions);
  return card;
}

var activeCommandCodeModal = null;
window.__agCommandCodeAccountsCache = window.__agCommandCodeAccountsCache || null;

function closeCommandCodeModal() {
  closeGaAccountPicker({ force: true });
  if (activeCommandCodeModal && activeCommandCodeModal.parentNode) {
    activeCommandCodeModal.parentNode.removeChild(activeCommandCodeModal);
  }
  activeCommandCodeModal = null;
}

function formatUsdValue(amount) {
  var n = typeof amount === 'number' && isFinite(amount) ? amount : 0;
  if (n < 0) return '-$' + Math.abs(n).toFixed(2);
  return '$' + n.toFixed(2);
}

function formatCommandCodePlanLabel(raw) {
  var s = String(raw || '').trim();
  if (!s) return '';
  var parts = s.split(/[-_]+/).filter(function (p) { return p.length > 0; });
  if (!parts.length) return s;
  return parts.map(function (p) { return p.charAt(0).toUpperCase() + p.slice(1); }).join(' ');
}

function getCommandCodeUsedPercent(w) {
  if (!w) return -1;
  if (w.exceeded) return 100;
  if (typeof w.usedPercent === 'number' && w.usedPercent >= 0) {
    return Math.max(0, Math.min(100, Math.round(w.usedPercent)));
  }
  if (typeof w.cap === 'number' && w.cap > 0) {
    var used = typeof w.used === 'number' ? w.used : 0;
    return Math.max(0, Math.min(100, Math.round((used / w.cap) * 100)));
  }
  if (typeof w.remainingPercent === 'number' && w.remainingPercent >= 0) {
    return Math.max(0, Math.min(100, 100 - Math.round(w.remainingPercent)));
  }
  return -1;
}

function formatCommandCodeRenewalDate(ms) {
  if (!ms || ms <= 0) return '';
  try {
    return new Date(ms).toLocaleString('en-US', {
      month: 'short',
      day: 'numeric',
      hour: 'numeric',
      minute: '2-digit'
    });
  } catch (_) {
    return '';
  }
}

function formatCommandCodeWindowFoot(isMonthly, w, periodEnd) {
  if (!w) return '';
  if (isMonthly) {
    var dateStr = formatCommandCodeRenewalDate(w.resetAtMs);
    var durStr = (w.resetRemainingMs && w.resetRemainingMs > 0) ? formatDurationMs(w.resetRemainingMs) : '';
    if (dateStr && durStr) return 'Renews ' + dateStr + ' · in ' + durStr;
    if (durStr) return 'Renews in ' + durStr;
    if (dateStr) return 'Renews ' + dateStr;
    if (periodEnd) return 'Renews ' + String(periodEnd).trim();
    if (w.exceeded) return 'Limit reached';
    return 'Current billing month';
  }
  var rem = w.resetRemainingMs || 0;
  if (rem > 0) return 'Resets in ' + formatDurationMs(rem);
  if (w.exceeded) return 'Limit reached';
  return 'Available';
}

function commandCodeUsedBarTone(w, usedPct) {
  if ((w && w.exceeded) || usedPct >= 100) return 'low';
  if (usedPct >= 80) return 'mid';
  return 'high';
}

function buildCommandCodeRenderSignature(st) {
  try {
    return JSON.stringify({
      ok: !(st && st.ok === false),
      error: (st && st.error) || '',
      connected: !!(st && st.connected),
      hasLocalAuthFile: !!(st && st.hasLocalAuthFile),
      loginInProgress: !!(st && st.loginInProgress),
      selectedCcId: modalState.selectedCcId || '',
      pendingRemoveId: modalState.pendingRemoveProvider === 'commandcode' ? (modalState.pendingRemoveId || '') : '',
      statusMsg: modalState.ccStatusMsg || '',
      statusKind: modalState.ccStatusKind || '',
      accounts: normalizeCommandCodeAccounts(st)
    });
  } catch (_) {
    return '';
  }
}

function buildCommandCodeQuotaTiles(acct) {
  var q = acct && acct.quota;
  if (!q) return [];
  if (!q.ok) {
    return [{
      group: 'QUOTA',
      message: q.error || 'Unable to load CommandCode quota.',
      fullSpan: true
    }];
  }
  var tiles = [];
  var windowDefs = [
    { key: 'fiveHour', label: '5-Hour Limit', isMonthly: false },
    { key: 'weekly', label: 'Weekly Limit', isMonthly: false },
    { key: 'monthly', label: 'Monthly Limit', isMonthly: true }
  ];
  windowDefs.forEach(function (cfg) {
    var w = q[cfg.key];
    if (!w) return;
    var usedPct = getCommandCodeUsedPercent(w);
    tiles.push({
      group: 'USAGE LIMITS',
      windowLabel: cfg.label,
      valueText: usedPct >= 0 ? (usedPct + '%') : 'Ready',
      percent: usedPct >= 0 ? usedPct : 0,
      barTone: commandCodeUsedBarTone(w, usedPct),
      footText: formatCommandCodeWindowFoot(cfg.isMonthly, w, q.periodEnd),
      fullSpan: cfg.isMonthly
    });
  });
  if (typeof q.monthlyCredits === 'number') {
    tiles.push({
      group: 'CREDITS',
      windowLabel: 'Monthly',
      valueText: formatUsdValue(q.monthlyCredits),
      valueTone: q.monthlyCredits > 0 ? 'ok' : 'err',
      footText: 'Included plan credits'
    });
  }
  if (q.purchasedCredits) {
    tiles.push({
      group: 'CREDITS',
      windowLabel: 'Purchased',
      valueText: formatUsdValue(q.purchasedCredits),
      valueTone: q.purchasedCredits > 0 ? 'ok' : '',
      footText: 'Top-up balance'
    });
  }
  if (q.freeCredits) {
    tiles.push({
      group: 'CREDITS',
      windowLabel: 'Free',
      valueText: formatUsdValue(q.freeCredits),
      valueTone: q.freeCredits > 0 ? 'ok' : '',
      footText: 'Bonus credits'
    });
  }
  return tiles;
}

function getCommandCodeHeroSummary(acct) {
  var q = acct && acct.quota;
  if (q && q.ok) {
    var avail = 0;
    var total = 0;
    ['fiveHour', 'weekly', 'monthly'].forEach(function (key) {
      var w = q[key];
      if (!w) return;
      total++;
      var usedPct = getCommandCodeUsedPercent(w);
      if (!w.exceeded && (usedPct < 0 || usedPct < 100)) avail++;
    });
    if (total > 0) return avail + '/' + total + ' available';
    return 'Monthly ' + formatUsdValue(q.monthlyCredits || 0);
  }
  return acct.active ? 'CommandCode session active' : 'CommandCode account saved';
}

function syncCommandCodeQuotaNow(acct, rerender) {
  modalState.ccStatusMsg = 'Syncing CommandCode quota...';
  modalState.ccStatusKind = 'ok';
  try {
    if (window.Android && typeof window.Android.syncCommandCodeQuota === 'function') {
      window.Android.syncCommandCodeQuota(getBridgeToken(), acct.id);
    }
  } catch (_) {}
  lastRenderedCcSig = '';
  if (typeof rerender === 'function') rerender();
}

function renderCommandCodeContent(body, footer, onAfterChange, force) {
  if (!body || !footer) return;
  var st = fetchCommandCodeState(true);
  if (!force) {
    var sig = buildCommandCodeRenderSignature(st);
    if (sig && sig === lastRenderedCcSig) return;
    lastRenderedCcSig = sig;
  } else {
    lastRenderedCcSig = buildCommandCodeRenderSignature(st);
  }
  var list = normalizeCommandCodeAccounts(st);
  var isEmbedded = !!(body.closest && body.closest('[data-agy-account-embedded]'));
  var rerender = function () {
    lastRenderedCcSig = '';
    if (typeof onAfterChange === 'function') onAfterChange();
    else renderCommandCodeContent(body, footer, onAfterChange, true);
  };
  var startCcLogin = function () {
    if (st && st.loginInProgress) return;
    try {
      if (window.Android && typeof window.Android.beginCommandCodeLogin === 'function') {
        window.Android.beginCommandCodeLogin(getBridgeToken());
        if (activeCommandCodeModal) closeCommandCodeModal();
        rerender();
      }
    } catch (_) {}
  };

  renderBentoProviderDashboard({
    providerId: 'commandcode',
    providerLabel: 'CommandCode',
    body: body,
    footer: footer,
    accounts: list,
    selectedId: modalState.selectedCcId || '',
    onSyncSelectedId: function (val) { modalState.selectedCcId = val; },
    onSelectId: function (val) { modalState.selectedCcId = String(val || ''); rerender(); },
    statusMsg: modalState.ccStatusMsg || '',
    statusKind: modalState.ccStatusKind || 'ok',
    noticeText: (st && st.loginInProgress) ? 'Signing in to CommandCode in browser...' : '',
    errorText: (st && st.ok === false)
      ? ((st.error ? (st.error + ' — ') : '') + 'Unable to read CommandCode accounts. Force-close and reopen Paragrav to reconnect the native bridge.')
      : '',
    emptyTitle: 'No CommandCode accounts signed in',
    emptySubtitle: 'Sign in with your CommandCode browser account to view credits, 5-Hour, Weekly & Monthly quotas, and switch accounts seamlessly.',
    emptyActionLabel: (st && st.loginInProgress) ? 'Signing in...' : '+ Sign in with Browser',
    emptyActionDisabled: !!(st && (st.loginInProgress || st.ok === false)),
    onEmptyAction: startCcLogin,
    switchAvatarCls: 'provider-cc',
    getTitle: function (a) { return a.name || a.email || a.id; },
    getSwitchSub: function (a) {
      var parts = [a.active ? 'Active' : 'Saved'];
      var ccPlan = (a.planId || (a.quota && a.quota.planId) || '').trim();
      if (ccPlan) parts.push(formatCommandCodePlanLabel(ccPlan));
      else if (a.email && a.name) parts.push(a.email);
      return parts.join(' • ');
    },
    buildHeroProps: function (acct, allAccounts, isFocused) {
      var ccPlan = (acct.planId || (acct.quota && acct.quota.planId) || '').trim();
      var subParts = [];
      if (ccPlan) subParts.push(formatCommandCodePlanLabel(ccPlan));
      else subParts.push('CommandCode');
      if (acct.email && acct.name && acct.email !== acct.name) subParts.push(acct.email);
      else if (acct.userId && !acct.email) subParts.push('ID: ' + acct.userId);

      var actions = [
        {
          id: '__sync__',
          label: 'Refresh Quota',
          sub: 'Sync latest credits, 5-Hour, Weekly & Monthly quota',
          onSelect: function () { syncCommandCodeQuotaNow(acct, rerender); }
        }
      ];
      if (!acct.active) {
        actions.push({
          id: '__use__',
          label: 'Use This Account Now',
          sub: 'Switch active CommandCode account',
          onSelect: function () {
            try {
              if (window.Android && typeof window.Android.switchCommandCodeAccount === 'function') {
                window.Android.switchCommandCodeAccount(getBridgeToken(), acct.id);
              }
            } catch (_) {}
            modalState.ccStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id);
            modalState.ccStatusKind = 'ok';
            rerender();
          }
        });
      }
      if (isFocused && allAccounts.length > 1) {
        actions.push({
          id: ALL_ACCOUNTS_OPTION,
          label: 'View All Accounts (' + allAccounts.length + ')',
          sub: 'Show every saved CommandCode account card',
          onSelect: function () {
            modalState.selectedCcId = ALL_ACCOUNTS_OPTION;
            modalState.pendingRemoveId = '';
            modalState.pendingRemoveProvider = '';
            rerender();
          }
        });
      }
      actions.push({
        id: '__remove__',
        label: 'Remove Account',
        sub: 'Disconnect and delete saved token for ' + (acct.name || acct.email || acct.id),
        badge: 'Danger',
        badgeCls: 'agy-ga-pill err',
        onSelect: function () {
          modalState.pendingRemoveProvider = 'commandcode';
          modalState.pendingRemoveId = acct.id;
          rerender();
        }
      });

      return {
        account: acct,
        avatarCls: 'provider-cc',
        title: acct.name || acct.email || acct.id,
        subtitle: subParts.join(' • '),
        footText: getCommandCodeHeroSummary(acct),
        syncLabel: (acct.quota && acct.quota.ok) ? 'Quota synced' : 'Sync quota',
        syncTitle: 'Refresh CommandCode quota now',
        onSync: function () { syncCommandCodeQuotaNow(acct, rerender); },
        actions: actions
      };
    },
    getQuotaTiles: buildCommandCodeQuotaTiles,
    getEmptyQuotaConfig: function (acct) {
      return {
        group: 'QUOTA',
        text: acct.active
          ? 'Tap "Sync quota" above to check monthly credits and rolling limits.'
          : 'Switch or tap "Sync quota" to load credit & rolling limit details.',
        onClick: function () { syncCommandCodeQuotaNow(acct, rerender); }
      };
    },
    onUseNow: function (acct) {
      try {
        if (window.Android && typeof window.Android.switchCommandCodeAccount === 'function') {
          window.Android.switchCommandCodeAccount(getBridgeToken(), acct.id);
        }
      } catch (_) {}
      modalState.ccStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id);
      modalState.ccStatusKind = 'ok';
      rerender();
    },
    onConfirmRemove: function (acct) {
      try {
        if (window.Android && typeof window.Android.removeCommandCodeAccount === 'function') {
          window.Android.removeCommandCodeAccount(getBridgeToken(), acct.id);
        }
      } catch (_) {}
      if (modalState.selectedCcId === acct.id) modalState.selectedCcId = '';
      modalState.pendingRemoveId = '';
      modalState.pendingRemoveProvider = '';
      modalState.ccStatusMsg = 'Removed account ' + (acct.name || acct.email || acct.id);
      modalState.ccStatusKind = 'ok';
      rerender();
    },
    addDisabled: !!(st && (st.loginInProgress || st.ok === false)),
    onAdd: startCcLogin,
    banners: list.length > 0 ? [{
      iconSvg: createGaGlobeSvg(),
      title: (st && st.loginInProgress) ? 'Browser Sign-In Active' : 'Sign In via Browser',
      subtitle: 'Add another CommandCode account using OAuth',
      disabled: !!(st && (st.loginInProgress || st.ok === false)),
      onClick: startCcLogin
    }] : [],
    hideFooterCount: isEmbedded,
    footerText: (st && st.ok === false)
      ? 'Bridge unavailable'
      : (list.length === 1 ? '1 CommandCode account' : (list.length + ' CommandCode accounts')),
    onRerender: rerender
  });
}

function openCommandCodeModal() {
  closeCommandCodeModal();
  ensureGaStyles();
  var backdrop = document.createElement('div');
  backdrop.className = 'agy-ga-backdrop';
  backdrop.id = 'agy-commandcode-accounts-modal';
  var modal = document.createElement('div');
  modal.className = 'agy-ga-modal';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'CommandCode Accounts');
  var header = document.createElement('div');
  header.className = 'agy-ga-header';
  var tw = document.createElement('div');
  var title = document.createElement('div');
  title.className = 'agy-ga-title';
  title.textContent = 'CommandCode Accounts';
  var sub = document.createElement('div');
  sub.className = 'agy-ga-subtitle';
  sub.textContent = 'Sign in or switch between multiple CommandCode accounts.';
  tw.appendChild(title);
  tw.appendChild(sub);
  header.appendChild(tw);
  var closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-ga-close-btn';
  closeBtn.setAttribute('aria-label', 'Close CommandCode Accounts');
  closeBtn.innerHTML = typeof createGaCloseSvg === 'function' ? createGaCloseSvg() : '\u00d7';
  closeBtn.addEventListener('click', closeCommandCodeModal);
  header.appendChild(closeBtn);
  modal.appendChild(header);
  var body = document.createElement('div');
  body.className = 'agy-ga-body';
  var footer = document.createElement('div');
  footer.className = 'agy-ga-footer';
  modal.appendChild(body);
  modal.appendChild(footer);
  backdrop.appendChild(modal);
  backdrop.addEventListener('click', function (ev) { if (ev.target === backdrop) closeCommandCodeModal(); });
  document.body.appendChild(backdrop);
  activeCommandCodeModal = backdrop;

  function render() {
    lastRenderedCcSig = '';
    renderCommandCodeContent(body, footer, render, true);
  }
  render();
}

var activeOpenCodeModal = null;
var lastRenderedOcSig = '';
window.__agOpenCodeAccountsCache = window.__agOpenCodeAccountsCache || null;

function closeOpenCodeModal() {
  closeGaAccountPicker({ force: true });
  if (activeOpenCodeModal && activeOpenCodeModal.parentNode) {
    activeOpenCodeModal.parentNode.removeChild(activeOpenCodeModal);
  }
  activeOpenCodeModal = null;
}

function buildOpenCodeRenderSignature(st) {
  try {
    return JSON.stringify({
      ok: !(st && st.ok === false),
      error: (st && st.error) || '',
      connected: !!(st && st.connected),
      hasLocalAuthFile: !!(st && st.hasLocalAuthFile),
      loginInProgress: !!(st && st.loginInProgress),
      selectedOcId: modalState.selectedOcId || '',
      showOcAddForm: !!modalState.showOcAddForm,
      pendingRemoveId: modalState.pendingRemoveProvider === 'opencode' ? (modalState.pendingRemoveId || '') : '',
      statusMsg: modalState.ocStatusMsg || '',
      statusKind: modalState.ocStatusKind || '',
      accounts: normalizeOpenCodeAccounts(st)
    });
  } catch (_) {
    return '';
  }
}

function buildOpenCodeAddFormCard(st, isEmpty, rerender) {
  var formCard = document.createElement('div');
  formCard.className = 'agy-ga-form-card';

  var head = document.createElement('div');
  head.className = 'agy-ga-form-head';
  var title = document.createElement('div');
  title.className = 'agy-ga-form-title';
  title.textContent = isEmpty ? 'Connect OpenCode Account' : 'Add OpenCode Account';
  head.appendChild(title);
  if (!isEmpty) {
    var hideBtn = document.createElement('button');
    hideBtn.type = 'button';
    hideBtn.className = 'agy-ga-section-link';
    hideBtn.textContent = 'Hide';
    hideBtn.addEventListener('click', function () {
      modalState.showOcAddForm = false;
      rerender();
    });
    head.appendChild(hideBtn);
  }
  formCard.appendChild(head);

  var keyInput = document.createElement('input');
  keyInput.type = 'password';
  keyInput.className = 'agy-ga-input';
  keyInput.setAttribute('data-agy-oc-input', 'key');
  keyInput.placeholder = 'OPENCODE_API_KEY (sk-...)';
  keyInput.autocomplete = 'off';
  var labelInput = document.createElement('input');
  labelInput.type = 'text';
  labelInput.className = 'agy-ga-input';
  labelInput.placeholder = 'Optional label (e.g. Work / Personal)';
  labelInput.autocomplete = 'off';
  var formStatus = document.createElement('div');
  formStatus.className = 'agy-ga-status err';
  formStatus.style.display = 'none';
  var formActions = document.createElement('div');
  formActions.className = 'agy-ga-form-actions';
  var saveBtn = document.createElement('button');
  saveBtn.type = 'button';
  saveBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
  saveBtn.textContent = 'Validate & Save';
  saveBtn.addEventListener('click', function () {
    var key = keyInput.value.trim();
    if (!key) {
      formStatus.textContent = 'Enter an OpenCode Console API key first.';
      formStatus.style.display = 'block';
      keyInput.focus();
      return;
    }
    formStatus.style.display = 'none';
    saveBtn.disabled = true;
    saveBtn.textContent = 'Validating...';
    try {
      if (window.Android && typeof window.Android.addOpenCodeApiKey === 'function') {
        window.Android.addOpenCodeApiKey(getBridgeToken(), key, labelInput.value.trim());
      }
    } catch (_) {}
  });
  var consoleBtn = document.createElement('button');
  consoleBtn.type = 'button';
  consoleBtn.className = 'agy-ga-btn agy-ga-btn-sm';
  consoleBtn.textContent = 'Open Console';
  consoleBtn.addEventListener('click', function () {
    try {
      if (window.Android && typeof window.Android.beginOpenCodeLogin === 'function') {
        window.Android.beginOpenCodeLogin(getBridgeToken());
      }
    } catch (_) {}
  });
  formActions.appendChild(saveBtn);
  formActions.appendChild(consoleBtn);
  formCard.appendChild(keyInput);
  formCard.appendChild(labelInput);
  formCard.appendChild(formStatus);
  formCard.appendChild(formActions);
  return formCard;
}

function renderOpenCodeContent(body, footer, onAfterChange, force) {
  if (!body || !footer) return;
  var st = fetchOpenCodeState(true);
  if (!force) {
    var sig = buildOpenCodeRenderSignature(st);
    if (sig && sig === lastRenderedOcSig) return;
    lastRenderedOcSig = sig;
  } else {
    lastRenderedOcSig = buildOpenCodeRenderSignature(st);
  }
  var list = normalizeOpenCodeAccounts(st);
  var isEmbedded = !!(body.closest && body.closest('[data-agy-account-embedded]'));
  var rerender = function () {
    lastRenderedOcSig = '';
    if (typeof onAfterChange === 'function') onAfterChange();
    else renderOpenCodeContent(body, footer, onAfterChange, true);
  };
  var showAddForm = list.length === 0 || !!modalState.showOcAddForm;
  var openAddForm = function () {
    modalState.showOcAddForm = true;
    modalState.ocStatusMsg = '';
    modalState.ocStatusKind = '';
    rerender();
    setTimeout(function () {
      var input = body.querySelector('[data-agy-oc-input="key"]') || body.querySelector('.agy-ga-input');
      if (input && typeof input.focus === 'function') {
        try { input.scrollIntoView({ behavior: 'smooth', block: 'center' }); } catch (_) {}
        input.focus();
      }
    }, 20);
  };

  var banners = [];
  if (st && st.hasLocalAuthFile && window.Android && typeof window.Android.importOpenCodeAuthFile === 'function') {
    banners.push({
      iconSvg: createGaUploadSvg(),
      title: 'Import auth.json',
      subtitle: 'Load saved credentials from ~/.local/share/opencode/auth.json',
      onClick: function (btn) {
        btn.disabled = true;
        try { window.Android.importOpenCodeAuthFile(getBridgeToken()); } catch (_) {}
      }
    });
  }
  banners.push({
    iconSvg: createGaExternalSvg(),
    title: 'Open OpenCode Console',
    subtitle: 'Create or manage API keys at opencode.ai/console',
    onClick: function () {
      try {
        if (window.Android && typeof window.Android.beginOpenCodeLogin === 'function') {
          window.Android.beginOpenCodeLogin(getBridgeToken());
        }
      } catch (_) {}
    }
  });

  renderBentoProviderDashboard({
    providerId: 'opencode',
    providerLabel: 'OpenCode',
    body: body,
    footer: footer,
    accounts: list,
    selectedId: modalState.selectedOcId || '',
    onSyncSelectedId: function (val) { modalState.selectedOcId = val; },
    onSelectId: function (val) { modalState.selectedOcId = String(val || ''); rerender(); },
    statusMsg: modalState.ocStatusMsg || '',
    statusKind: modalState.ocStatusKind || 'ok',
    noticeText: (st && st.loginInProgress) ? 'Opening OpenCode Console...' : '',
    errorText: (st && st.ok === false)
      ? ((st.error ? (st.error + ' — ') : '') + 'Unable to read OpenCode accounts. Force-close and reopen Paragrav to reconnect the native bridge.')
      : '',
    emptyTitle: 'No OpenCode accounts saved',
    emptySubtitle: 'Paste an OpenCode Console API key below or import auth.json to connect.',
    switchAvatarCls: 'provider-oc',
    getTitle: function (a) { return a.name || a.email || a.id; },
    getSwitchSub: function (a) {
      var parts = [a.active ? 'Active' : 'Saved', 'API Key'];
      if (a.email && a.name) parts.push(a.email);
      return parts.join(' • ');
    },
    buildHeroProps: function (acct, allAccounts, isFocused) {
      var subParts = ['OpenCode Console'];
      if (acct.email && acct.name && acct.email !== acct.name) subParts.push(acct.email);
      else if (acct.userId && !acct.email) subParts.push('ID: ' + acct.userId);
      var actions = [
        {
          id: '__add__',
          label: 'Add Another Account',
          sub: 'Save another OpenCode Console API key',
          onSelect: openAddForm
        }
      ];
      if (!acct.active) {
        actions.push({
          id: '__use__',
          label: 'Use This Account Now',
          sub: 'Switch active OpenCode API key',
          onSelect: function () {
            try {
              if (window.Android && typeof window.Android.switchOpenCodeAccount === 'function') {
                window.Android.switchOpenCodeAccount(getBridgeToken(), acct.id);
              }
            } catch (_) {}
            modalState.ocStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id);
            modalState.ocStatusKind = 'ok';
            rerender();
          }
        });
      }
      if (isFocused && allAccounts.length > 1) {
        actions.push({
          id: ALL_ACCOUNTS_OPTION,
          label: 'View All Accounts (' + allAccounts.length + ')',
          sub: 'Show every saved OpenCode account card',
          onSelect: function () {
            modalState.selectedOcId = ALL_ACCOUNTS_OPTION;
            modalState.pendingRemoveId = '';
            modalState.pendingRemoveProvider = '';
            rerender();
          }
        });
      }
      actions.push({
        id: '__remove__',
        label: 'Remove Account',
        sub: 'Delete saved API key for ' + (acct.name || acct.email || acct.id),
        badge: 'Danger',
        badgeCls: 'agy-ga-pill err',
        onSelect: function () {
          modalState.pendingRemoveProvider = 'opencode';
          modalState.pendingRemoveId = acct.id;
          rerender();
        }
      });
      return {
        account: acct,
        avatarCls: 'provider-oc',
        title: acct.name || acct.email || acct.id,
        subtitle: subParts.join(' • '),
        footText: acct.active ? 'Console API key active' : 'Console API key saved',
        syncLabel: 'API Key',
        syncTitle: 'OpenCode Console',
        onSync: function () {
          try {
            if (window.Android && typeof window.Android.beginOpenCodeLogin === 'function') {
              window.Android.beginOpenCodeLogin(getBridgeToken());
            }
          } catch (_) {}
        },
        actions: actions
      };
    },
    getQuotaTiles: function (acct) {
      if (Array.isArray(acct.quotaModels) && acct.quotaModels.length > 0 && typeof buildQuotaTilesFromModels === 'function') {
        return buildQuotaTilesFromModels(acct.quotaModels);
      }
      return [
        {
          group: 'CONNECTION',
          windowLabel: 'Auth',
          valueText: 'API Key',
          valueTone: 'ok',
          footText: 'opencode.ai/console'
        },
        {
          group: 'STATUS',
          windowLabel: 'Access',
          valueText: acct.active ? 'Active' : 'Saved',
          valueTone: acct.active ? 'ok' : '',
          footText: acct.active ? 'Ready for requests' : 'Tap Use Now to activate'
        }
      ];
    },
    onUseNow: function (acct) {
      try {
        if (window.Android && typeof window.Android.switchOpenCodeAccount === 'function') {
          window.Android.switchOpenCodeAccount(getBridgeToken(), acct.id);
        }
      } catch (_) {}
      modalState.ocStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id);
      modalState.ocStatusKind = 'ok';
      rerender();
    },
    onConfirmRemove: function (acct) {
      try {
        if (window.Android && typeof window.Android.removeOpenCodeAccount === 'function') {
          window.Android.removeOpenCodeAccount(getBridgeToken(), acct.id);
        }
      } catch (_) {}
      if (modalState.selectedOcId === acct.id) modalState.selectedOcId = '';
      modalState.pendingRemoveId = '';
      modalState.pendingRemoveProvider = '';
      modalState.ocStatusMsg = 'Removed account ' + (acct.name || acct.email || acct.id);
      modalState.ocStatusKind = 'ok';
      rerender();
    },
    addDisabled: !!(st && (st.loginInProgress || st.ok === false)),
    onAdd: openAddForm,
    addFormEl: showAddForm ? buildOpenCodeAddFormCard(st, list.length === 0, rerender) : null,
    banners: banners,
    hideFooterCount: isEmbedded,
    footerText: (st && st.ok === false)
      ? 'Bridge unavailable'
      : (list.length === 1 ? '1 OpenCode account' : (list.length + ' OpenCode accounts')),
    onRerender: rerender
  });
}

function openOpenCodeModal() {
  closeOpenCodeModal();
  ensureGaStyles();
  var backdrop = document.createElement('div');
  backdrop.className = 'agy-ga-backdrop';
  backdrop.id = 'agy-opencode-accounts-modal';
  var modal = document.createElement('div');
  modal.className = 'agy-ga-modal';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'OpenCode Accounts');
  var header = document.createElement('div');
  header.className = 'agy-ga-header';
  var tw = document.createElement('div');
  var title = document.createElement('div');
  title.className = 'agy-ga-title';
  title.textContent = 'OpenCode Accounts';
  var sub = document.createElement('div');
  sub.className = 'agy-ga-subtitle';
  sub.textContent = 'Add your OpenCode Console API key and switch between multiple OpenCode accounts.';
  tw.appendChild(title);
  tw.appendChild(sub);
  header.appendChild(tw);
  var closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-ga-close-btn';
  closeBtn.setAttribute('aria-label', 'Close OpenCode Accounts');
  closeBtn.innerHTML = typeof createGaCloseSvg === 'function' ? createGaCloseSvg() : '\u00d7';
  closeBtn.addEventListener('click', closeOpenCodeModal);
  header.appendChild(closeBtn);
  modal.appendChild(header);
  var body = document.createElement('div');
  body.className = 'agy-ga-body';
  var footer = document.createElement('div');
  footer.className = 'agy-ga-footer';
  modal.appendChild(body);
  modal.appendChild(footer);
  backdrop.appendChild(modal);
  backdrop.addEventListener('click', function (ev) { if (ev.target === backdrop) closeOpenCodeModal(); });
  document.body.appendChild(backdrop);
  activeOpenCodeModal = backdrop;

  function render() {
    lastRenderedOcSig = '';
    renderOpenCodeContent(body, footer, render, true);
  }
  render();
}

var activeXaiModal = null;
var activeXaiModalRender = null;
var xaiLoginCallbackInstalled = false;
window.__agXaiAccountsCache = window.__agXaiAccountsCache || null;

function closeXaiModal() {
  closeGaAccountPicker({ force: true });
  if (activeXaiModal && activeXaiModal.parentNode) {
    activeXaiModal.parentNode.removeChild(activeXaiModal);
  }
  activeXaiModal = null;
  activeXaiModalRender = null;
  modalState.xaiStatusMsg = '';
  modalState.xaiStatusKind = '';
  modalState.xaiStatusTarget = '';
}

function updateXaiFormStatusInPlace(root, target, kind, message) {
  if (!root || !root.isConnected || typeof root.querySelector !== 'function') return false;
  var statusEl = root.querySelector('[data-agy-xai-status="' + target + '"]');
  var btnEl = root.querySelector('[data-agy-xai-btn="' + target + '"]');
  if (!statusEl) return false;
  statusEl.className = 'agy-ga-status ' + (kind === 'ok' ? 'ok' : 'err');
  statusEl.textContent = message;
  statusEl.style.display = 'block';
  if (btnEl) {
    btnEl.disabled = false;
    btnEl.textContent = target === 'oauth' ? 'Sign in with xAI OAuth' : 'Validate & Save';
  }
  return true;
}

function handleXaiLoginResult(result) {
  if (!result || typeof result !== 'object') return;
  if (result.ok && result.consoleUrl) return;
  var target = (result.authMode === 'oauth') ? 'oauth' : 'api_key';
  if (!result.ok) {
    var msg = String(result.error || 'xAI sign-in failed. Check your API key or network connection.');
    modalState.xaiStatusMsg = msg;
    modalState.xaiStatusKind = 'err';
    modalState.xaiStatusTarget = target;
    modalState.xaiAddMode = target;
    modalState.showXaiAddForm = true;
    var modalRoot = activeXaiModal ? (activeXaiModal.querySelector('.agy-ga-modal') || activeXaiModal) : null;
    var updated = false;
    if (updateXaiFormStatusInPlace(modalRoot, target, 'err', msg)) {
      updated = true;
    }
    if (typeof embeddedAccountState === 'object' && embeddedAccountState &&
        embeddedAccountState.tab === 'xai' &&
        updateXaiFormStatusInPlace(embeddedAccountState.root, target, 'err', msg)) {
      updated = true;
    }
    if (typeof unifiedModalState === 'object' && unifiedModalState &&
        unifiedModalState.tab === 'xai' &&
        updateXaiFormStatusInPlace(unifiedModalState.root, target, 'err', msg)) {
      updated = true;
    }
    if (!updated) {
      if (typeof lastRenderedXaiSig !== 'undefined') lastRenderedXaiSig = '';
      if (typeof embeddedAccountState === 'object' && embeddedAccountState &&
          embeddedAccountState.root && embeddedAccountState.root.isConnected &&
          embeddedAccountState.tab === 'xai') {
        renderEmbeddedAccountActive(false);
      }
      if (typeof unifiedModalState === 'object' && unifiedModalState &&
          unifiedModalState.root && unifiedModalState.root.isConnected &&
          unifiedModalState.tab === 'xai' &&
          typeof renderProviderStateActive === 'function') {
        renderProviderStateActive(unifiedModalState, false);
      }
      if (typeof activeXaiModalRender === 'function') activeXaiModalRender();
    }
    return;
  }
  modalState.xaiStatusMsg = (target === 'oauth') ? 'xAI OAuth account connected.' : 'xAI account validated and saved.';
  modalState.xaiStatusKind = 'ok';
  modalState.xaiStatusTarget = target;
  modalState.showXaiAddForm = false;
  invalidateAccountsCache();
  if (typeof lastRenderedXaiSig !== 'undefined') lastRenderedXaiSig = '';
  if (typeof embeddedAccountState === 'object' && embeddedAccountState &&
      embeddedAccountState.root && embeddedAccountState.root.isConnected) {
    renderEmbeddedAccountActive(false);
  }
  if (typeof unifiedModalState === 'object' && unifiedModalState &&
      unifiedModalState.root && unifiedModalState.root.isConnected &&
      typeof renderProviderStateActive === 'function') {
    renderProviderStateActive(unifiedModalState, false);
  }
  if (typeof activeXaiModalRender === 'function') activeXaiModalRender();
  refreshGoogleAccountsUi(true);
}

function ensureXaiLoginCallbackInstalled() {
  if (xaiLoginCallbackInstalled || typeof window === 'undefined') return;
  xaiLoginCallbackInstalled = true;
  var prevXaiLoginCb = (typeof window.__onAgXaiLoginResult === 'function')
    ? window.__onAgXaiLoginResult
    : null;
  window.__onAgXaiLoginResult = function (result) {
    try { if (typeof prevXaiLoginCb === 'function') prevXaiLoginCb(result); } catch (_) {}
    handleXaiLoginResult(result);
  };
}

function buildXaiRenderSignature(st) {
  try {
    return JSON.stringify({
      ok: !(st && st.ok === false),
      error: (st && st.error) || '',
      connected: !!(st && st.connected),
      loginInProgress: !!(st && st.loginInProgress),
      selectedXaiId: modalState.selectedXaiId || '',
      xaiBillingEditId: modalState.xaiBillingEditId || '',
      showXaiAddForm: !!modalState.showXaiAddForm,
      xaiAddMode: modalState.xaiAddMode || 'api_key',
      pendingRemoveId: modalState.pendingRemoveProvider === 'xai' ? (modalState.pendingRemoveId || '') : '',
      xaiStatusMsg: modalState.xaiStatusMsg || '',
      xaiStatusKind: modalState.xaiStatusKind || '',
      xaiStatusTarget: modalState.xaiStatusTarget || '',
      accounts: normalizeXaiAccounts(st)
    });
  } catch (_) {
    return '';
  }
}

function buildXaiQuotaTiles(acct, openBilling) {
  var xq = acct && acct.quota;
  if (!xq) {
    if (!acct.teamId || !acct.hasManagementKey) {
      return [];
    }
    return [];
  }
  if (!xq.ok) {
    return [{
      group: 'BILLING & QUOTA',
      message: xq.error || 'Unable to load xAI balance.',
      fullSpan: true
    }];
  }
  var balUsd = typeof xq.prepaidBalanceUsd === 'number' ? xq.prepaidBalanceUsd : 0;
  var tiles = [{
    group: 'XAI BILLING',
    windowLabel: 'Prepaid',
    valueText: formatUsdValue(balUsd),
    valueTone: balUsd <= 0 ? 'err' : (balUsd < 5 ? 'warn' : 'ok'),
    footText: balUsd <= 0 ? 'Empty balance' : (balUsd < 5 ? 'Low balance' : 'Available credit'),
    onClick: openBilling
  }];
  if (xq.hasMonthSpend) {
    tiles.push({
      group: 'USAGE',
      windowLabel: 'Spend',
      valueText: formatUsdValue(xq.monthSpendUsd),
      footText: xq.periodLabel || 'This Month'
    });
  }
  if (xq.usageError) {
    tiles.push({
      group: 'USAGE',
      message: xq.usageError,
      fullSpan: true
    });
  }
  return tiles;
}

function buildXaiBillingEditorCard(acct, rerender) {
  var xEd = document.createElement('div');
  xEd.className = 'agy-ga-form-card';

  var head = document.createElement('div');
  head.className = 'agy-ga-form-head';
  var title = document.createElement('div');
  title.className = 'agy-ga-form-title';
  title.textContent = 'Billing & Balance Settings';
  var closeEd = document.createElement('button');
  closeEd.type = 'button';
  closeEd.className = 'agy-ga-section-link';
  closeEd.textContent = 'Close';
  closeEd.addEventListener('click', function () {
    modalState.xaiBillingEditId = '';
    rerender();
  });
  head.appendChild(title);
  head.appendChild(closeEd);
  xEd.appendChild(head);

  var xTeamIn = document.createElement('input');
  xTeamIn.type = 'text';
  xTeamIn.className = 'agy-ga-input';
  xTeamIn.placeholder = 'xAI Team ID (from console.x.ai)';
  xTeamIn.value = acct.teamId || '';
  xTeamIn.autocomplete = 'off';

  var xKeyIn = document.createElement('input');
  xKeyIn.type = 'password';
  xKeyIn.className = 'agy-ga-input';
  xKeyIn.placeholder = acct.hasManagementKey ? 'Management API Key (leave blank to keep saved)' : 'Management API Key';
  xKeyIn.autocomplete = 'off';

  var xEdHint = document.createElement('div');
  xEdHint.className = 'agy-ga-hint';
  xEdHint.textContent = 'Uses the official xAI Management API (management-api.x.ai) only. Tap Clear to remove saved billing settings.';

  var xEdActions = document.createElement('div');
  xEdActions.className = 'agy-ga-form-actions';

  var xSaveBill = document.createElement('button');
  xSaveBill.type = 'button';
  xSaveBill.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
  xSaveBill.textContent = 'Save Billing';
  xSaveBill.addEventListener('click', function () {
    var tv = xTeamIn.value.trim();
    var kv = xKeyIn.value.trim();
    xKeyIn.value = '';
    if (!tv || (!kv && !acct.hasManagementKey)) {
      xEdHint.textContent = 'Enter both Team ID and Management API Key first.';
      return;
    }
    try {
      if (window.Android && typeof window.Android.saveXaiBillingConfig === 'function') {
        var ok = window.Android.saveXaiBillingConfig(getBridgeToken(), acct.id, kv, tv);
        if (ok && (kv || acct.hasManagementKey) && window.Android && typeof window.Android.syncXaiQuota === 'function') {
          window.Android.syncXaiQuota(getBridgeToken(), acct.id);
        }
      }
    } catch (_) {}
    modalState.xaiBillingEditId = '';
    rerender();
  });

  var xClearBill = document.createElement('button');
  xClearBill.type = 'button';
  xClearBill.className = 'agy-ga-btn agy-ga-btn-danger agy-ga-btn-sm';
  xClearBill.textContent = 'Clear';
  xClearBill.addEventListener('click', function () {
    xKeyIn.value = '';
    try {
      if (window.Android && typeof window.Android.saveXaiBillingConfig === 'function') {
        window.Android.saveXaiBillingConfig(getBridgeToken(), acct.id, '', '');
      }
    } catch (_) {}
    modalState.xaiBillingEditId = '';
    rerender();
  });

  xEdActions.appendChild(xSaveBill);
  xEdActions.appendChild(xClearBill);
  xEd.appendChild(xTeamIn);
  xEd.appendChild(xKeyIn);
  xEd.appendChild(xEdHint);
  xEd.appendChild(xEdActions);
  return xEd;
}

function buildXaiAddFormCard(isEmpty, rerender) {
  var mode = modalState.xaiAddMode === 'oauth' ? 'oauth' : 'api_key';
  var card = document.createElement('div');
  card.className = 'agy-ga-form-card';

  var head = document.createElement('div');
  head.className = 'agy-ga-form-head';
  var title = document.createElement('div');
  title.className = 'agy-ga-form-title';
  title.textContent = isEmpty ? 'Connect xAI / Grok Account' : 'Add xAI / Grok Account';
  head.appendChild(title);
  if (!isEmpty) {
    var hideBtn = document.createElement('button');
    hideBtn.type = 'button';
    hideBtn.className = 'agy-ga-section-link';
    hideBtn.textContent = 'Hide';
    hideBtn.addEventListener('click', function () {
      modalState.showXaiAddForm = false;
      modalState.xaiStatusMsg = '';
      modalState.xaiStatusKind = '';
      rerender();
    });
    head.appendChild(hideBtn);
  }
  card.appendChild(head);

  var seg = document.createElement('div');
  seg.className = 'agy-ga-seg-tabs';
  var apiTab = document.createElement('button');
  apiTab.type = 'button';
  apiTab.className = 'agy-ga-seg-tab' + (mode === 'api_key' ? ' active' : '');
  apiTab.textContent = 'API Key';
  apiTab.addEventListener('click', function () {
    modalState.xaiAddMode = 'api_key';
    rerender();
  });
  var oauthTab = document.createElement('button');
  oauthTab.type = 'button';
  oauthTab.className = 'agy-ga-seg-tab' + (mode === 'oauth' ? ' active' : '');
  oauthTab.textContent = 'OAuth 2.0 PKCE';
  oauthTab.addEventListener('click', function () {
    modalState.xaiAddMode = 'oauth';
    rerender();
  });
  seg.appendChild(apiTab);
  seg.appendChild(oauthTab);
  card.appendChild(seg);

  if (mode === 'api_key') {
    var keyInput = document.createElement('input');
    keyInput.type = 'password';
    keyInput.className = 'agy-ga-input';
    keyInput.setAttribute('data-agy-xai-input', 'primary');
    keyInput.placeholder = 'xAI API key (xai-...)';
    keyInput.autocomplete = 'off';
    var labelInput = document.createElement('input');
    labelInput.type = 'text';
    labelInput.className = 'agy-ga-input';
    labelInput.placeholder = 'Optional label (e.g. Work / Personal)';
    labelInput.autocomplete = 'off';
    var formStatus = document.createElement('div');
    formStatus.className = 'agy-ga-status err';
    formStatus.setAttribute('data-agy-xai-status', 'api_key');
    formStatus.style.display = 'none';
    var formActions = document.createElement('div');
    formActions.className = 'agy-ga-form-actions';
    var saveBtn = document.createElement('button');
    saveBtn.type = 'button';
    saveBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
    saveBtn.setAttribute('data-agy-xai-btn', 'api_key');
    saveBtn.textContent = 'Validate & Save';
    saveBtn.addEventListener('click', function () {
      var key = keyInput.value.trim();
      if (!key) {
        formStatus.className = 'agy-ga-status err';
        formStatus.textContent = 'Enter an xAI API key first.';
        formStatus.style.display = 'block';
        keyInput.focus();
        return;
      }
      ensureXaiLoginCallbackInstalled();
      modalState.xaiStatusMsg = '';
      modalState.xaiStatusKind = '';
      modalState.xaiStatusTarget = '';
      formStatus.className = 'agy-ga-status err';
      formStatus.textContent = '';
      formStatus.style.display = 'none';
      var bridge = (window && window.Android) ? window.Android : null;
      if (!bridge || typeof bridge.addXaiApiKey !== 'function') {
        formStatus.className = 'agy-ga-status err';
        formStatus.textContent = 'xAI bridge unavailable. Reopen Paragrav and try again.';
        formStatus.style.display = 'block';
        return;
      }
      saveBtn.disabled = true;
      saveBtn.textContent = 'Validating...';
      var started = false;
      try {
        started = bridge.addXaiApiKey(getBridgeToken(), key, labelInput.value.trim());
      } catch (_) {
        started = false;
      }
      if (started === false) {
        saveBtn.disabled = false;
        saveBtn.textContent = 'Validate & Save';
        formStatus.className = 'agy-ga-status err';
        formStatus.textContent = 'Could not start xAI API key validation (invalid session or bridge error).';
        formStatus.style.display = 'block';
      }
    });
    var consoleBtn = document.createElement('button');
    consoleBtn.type = 'button';
    consoleBtn.className = 'agy-ga-btn agy-ga-btn-sm';
    consoleBtn.textContent = 'Open console.x.ai';
    consoleBtn.addEventListener('click', function () {
      try {
        if (window.Android && typeof window.Android.openXaiConsole === 'function') {
          window.Android.openXaiConsole(getBridgeToken());
        }
      } catch (_) {}
    });
    formActions.appendChild(saveBtn);
    formActions.appendChild(consoleBtn);
    if (modalState.xaiStatusMsg && modalState.xaiStatusTarget !== 'oauth') {
      formStatus.className = 'agy-ga-status ' + (modalState.xaiStatusKind === 'ok' ? 'ok' : 'err');
      formStatus.textContent = String(modalState.xaiStatusMsg);
      formStatus.style.display = 'block';
    }
    card.appendChild(keyInput);
    card.appendChild(labelInput);
    card.appendChild(formStatus);
    card.appendChild(formActions);
  } else {
    var optTitle = document.createElement('div');
    optTitle.className = 'agy-ga-hint';
    optTitle.textContent = 'Official OAuth 2.0 + PKCE using your registered xAI OAuth App.';
    var cidInput = document.createElement('input');
    cidInput.type = 'text';
    cidInput.className = 'agy-ga-input';
    cidInput.setAttribute('data-agy-xai-input', 'primary');
    cidInput.placeholder = 'OAuth Client ID (oauth_client_...)';
    cidInput.autocomplete = 'off';
    var csecInput = document.createElement('input');
    csecInput.type = 'password';
    csecInput.className = 'agy-ga-input';
    csecInput.placeholder = 'Optional Client Secret (public PKCE leave blank)';
    csecInput.autocomplete = 'off';
    var scopesInput = document.createElement('input');
    scopesInput.type = 'text';
    scopesInput.className = 'agy-ga-input';
    scopesInput.placeholder = 'Scopes (default: openid profile email offline_access)';
    scopesInput.value = 'openid profile email offline_access';
    scopesInput.autocomplete = 'off';
    var portInput = document.createElement('input');
    portInput.type = 'text';
    portInput.className = 'agy-ga-input';
    portInput.placeholder = 'Optional callback port (blank/0 = ephemeral; avoid 45257-45272)';
    portInput.autocomplete = 'off';
    var oauthStatus = document.createElement('div');
    oauthStatus.className = 'agy-ga-status err';
    oauthStatus.setAttribute('data-agy-xai-status', 'oauth');
    oauthStatus.style.display = 'none';
    var oauthBtn = document.createElement('button');
    oauthBtn.type = 'button';
    oauthBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
    oauthBtn.setAttribute('data-agy-xai-btn', 'oauth');
    oauthBtn.style.width = '100%';
    oauthBtn.textContent = 'Sign in with xAI OAuth';
    oauthBtn.addEventListener('click', function () {
      var cid = cidInput.value.trim();
      if (!cid) {
        oauthStatus.className = 'agy-ga-status err';
        oauthStatus.textContent = 'Enter your registered xAI OAuth Client ID first.';
        oauthStatus.style.display = 'block';
        cidInput.focus();
        return;
      }
      ensureXaiLoginCallbackInstalled();
      modalState.xaiStatusMsg = '';
      modalState.xaiStatusKind = '';
      modalState.xaiStatusTarget = '';
      oauthStatus.className = 'agy-ga-status err';
      oauthStatus.textContent = '';
      oauthStatus.style.display = 'none';
      var bridge = (window && window.Android) ? window.Android : null;
      if (!bridge || typeof bridge.beginXaiOAuthLogin !== 'function') {
        oauthStatus.className = 'agy-ga-status err';
        oauthStatus.textContent = 'xAI bridge unavailable. Reopen Paragrav and try again.';
        oauthStatus.style.display = 'block';
        return;
      }
      oauthBtn.disabled = true;
      oauthBtn.textContent = 'Opening browser...';
      var started = false;
      try {
        started = bridge.beginXaiOAuthLogin(
          getBridgeToken(),
          cid,
          csecInput.value.trim(),
          scopesInput.value.trim(),
          portInput.value.trim()
        );
      } catch (_) {
        started = false;
      }
      if (started === false) {
        oauthBtn.disabled = false;
        oauthBtn.textContent = 'Sign in with xAI OAuth';
        oauthStatus.className = 'agy-ga-status err';
        oauthStatus.textContent = 'Could not start xAI OAuth sign-in (invalid session or bridge error).';
        oauthStatus.style.display = 'block';
      }
    });
    if (modalState.xaiStatusMsg && modalState.xaiStatusTarget === 'oauth') {
      oauthStatus.className = 'agy-ga-status ' + (modalState.xaiStatusKind === 'ok' ? 'ok' : 'err');
      oauthStatus.textContent = String(modalState.xaiStatusMsg);
      oauthStatus.style.display = 'block';
    }
    card.appendChild(optTitle);
    card.appendChild(cidInput);
    card.appendChild(csecInput);
    card.appendChild(scopesInput);
    card.appendChild(portInput);
    card.appendChild(oauthStatus);
    card.appendChild(oauthBtn);
  }
  return card;
}

function renderXaiContent(body, footer, onAfterChange, force) {
  if (!body || !footer) return;
  var st = fetchXaiState(true);
  if (!force) {
    var sig = buildXaiRenderSignature(st);
    if (sig && sig === lastRenderedXaiSig) return;
    lastRenderedXaiSig = sig;
  } else {
    lastRenderedXaiSig = buildXaiRenderSignature(st);
  }
  var list = normalizeXaiAccounts(st);
  var isEmbedded = !!(body.closest && body.closest('[data-agy-account-embedded]'));
  var rerender = function () {
    lastRenderedXaiSig = '';
    if (typeof onAfterChange === 'function') onAfterChange();
    else renderXaiContent(body, footer, onAfterChange, true);
  };
  var showAddForm = list.length === 0 || !!modalState.showXaiAddForm;
  var openAddForm = function () {
    modalState.showXaiAddForm = true;
    modalState.xaiStatusMsg = '';
    modalState.xaiStatusKind = '';
    rerender();
    setTimeout(function () {
      var input = body.querySelector('[data-agy-xai-input="primary"]') || body.querySelector('.agy-ga-input');
      if (input && typeof input.focus === 'function') {
        try { input.scrollIntoView({ behavior: 'smooth', block: 'center' }); } catch (_) {}
        input.focus();
      }
    }, 20);
  };
  var syncXaiNow = function (acct) {
    modalState.xaiStatusMsg = 'Syncing xAI balance...';
    modalState.xaiStatusKind = 'ok';
    modalState.xaiStatusTarget = '';
    try {
      if (window.Android && typeof window.Android.syncXaiQuota === 'function') {
        window.Android.syncXaiQuota(getBridgeToken(), acct.id);
      }
    } catch (_) {}
    rerender();
  };

  renderBentoProviderDashboard({
    providerId: 'xai',
    providerLabel: 'xAI / Grok',
    body: body,
    footer: footer,
    accounts: list,
    selectedId: modalState.selectedXaiId || '',
    onSyncSelectedId: function (val) { modalState.selectedXaiId = val; },
    onSelectId: function (val) { modalState.selectedXaiId = String(val || ''); rerender(); },
    statusMsg: (!showAddForm && modalState.xaiStatusMsg && modalState.xaiStatusKind === 'ok') ? modalState.xaiStatusMsg : '',
    statusKind: modalState.xaiStatusKind || 'ok',
    noticeText: (st && st.loginInProgress) ? 'Signing in to xAI...' : '',
    errorText: (st && st.ok === false)
      ? ((st.error ? (st.error + ' — ') : '') + 'Unable to read xAI accounts. Force-close and reopen Paragrav to reconnect the native bridge.')
      : '',
    emptyTitle: 'No xAI / Grok accounts saved',
    emptySubtitle: 'Add an official xAI API key (xai-...) or sign in with your registered OAuth 2.0 + PKCE app.',
    switchAvatarCls: 'provider-xai',
    getTitle: function (a) { return a.name || a.email || a.id; },
    getSwitchSub: function (a) {
      var parts = [a.active ? 'Active' : 'Saved', a.authMode === 'oauth' ? 'OAuth 2.0' : 'API Key'];
      if (a.email && a.name) parts.push(a.email);
      return parts.join(' • ');
    },
    buildHeroProps: function (acct, allAccounts, isFocused) {
      var metaBits = [acct.authMode === 'oauth' ? 'OAuth 2.0' : 'API Key'];
      if (acct.email && acct.name && acct.email !== acct.name) metaBits.push(acct.email);
      if (acct.authMode === 'oauth' && acct.tokenExpiresAt) {
        metaBits.push('Expires ' + String(acct.tokenExpiresAt).slice(0, 16).replace('T', ' '));
      }
      var hasBilling = !!(acct.teamId || acct.hasManagementKey);
      var actions = [];
      if (hasBilling) {
        actions.push({
          id: '__sync__',
          label: 'Sync Balance',
          sub: 'Refresh prepaid balance & monthly spend',
          onSelect: function () { syncXaiNow(acct); }
        });
      }
      actions.push({
        id: '__billing__',
        label: modalState.xaiBillingEditId === acct.id ? 'Close Billing Settings' : 'Billing & Quota',
        sub: 'Configure Team ID & Management API Key',
        onSelect: function () {
          modalState.xaiBillingEditId = modalState.xaiBillingEditId === acct.id ? '' : acct.id;
          rerender();
        }
      });
      if (!acct.active) {
        actions.push({
          id: '__use__',
          label: 'Use This Account Now',
          sub: 'Switch active xAI / Grok account',
          onSelect: function () {
            try {
              if (window.Android && typeof window.Android.switchXaiAccount === 'function') {
                window.Android.switchXaiAccount(getBridgeToken(), acct.id);
              }
            } catch (_) {}
            modalState.xaiStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id);
            modalState.xaiStatusKind = 'ok';
            rerender();
          }
        });
      }
      if (isFocused && allAccounts.length > 1) {
        actions.push({
          id: ALL_ACCOUNTS_OPTION,
          label: 'View All Accounts (' + allAccounts.length + ')',
          sub: 'Show every saved xAI / Grok account card',
          onSelect: function () {
            modalState.selectedXaiId = ALL_ACCOUNTS_OPTION;
            modalState.pendingRemoveId = '';
            modalState.pendingRemoveProvider = '';
            rerender();
          }
        });
      }
      actions.push({
        id: '__remove__',
        label: 'Remove Account',
        sub: 'Disconnect and delete saved credentials for ' + (acct.name || acct.email || acct.id),
        badge: 'Danger',
        badgeCls: 'agy-ga-pill err',
        onSelect: function () {
          modalState.pendingRemoveProvider = 'xai';
          modalState.pendingRemoveId = acct.id;
          rerender();
        }
      });

      var footText = acct.active ? (acct.authMode === 'oauth' ? 'OAuth 2.0 session active' : 'API key active') : 'Credentials saved';
      if (acct.quota && acct.quota.ok && typeof acct.quota.prepaidBalanceUsd === 'number') {
        footText = 'Balance ' + formatUsdValue(acct.quota.prepaidBalanceUsd);
      }

      return {
        account: acct,
        avatarCls: 'provider-xai',
        title: acct.name || acct.email || acct.id,
        subtitle: metaBits.join(' • '),
        footText: footText,
        syncLabel: hasBilling ? ((acct.quota && acct.quota.ok) ? 'Balance synced' : 'Sync balance') : 'Setup billing',
        syncTitle: hasBilling ? 'Refresh xAI balance now' : 'Configure xAI Management API billing',
        onSync: function () {
          if (hasBilling) {
            syncXaiNow(acct);
          } else {
            modalState.xaiBillingEditId = acct.id;
            rerender();
          }
        },
        actions: actions
      };
    },
    getQuotaTiles: function (acct) {
      return buildXaiQuotaTiles(acct, function () {
        modalState.xaiBillingEditId = modalState.xaiBillingEditId === acct.id ? '' : acct.id;
        rerender();
      });
    },
    getEmptyQuotaConfig: function (acct) {
      var hasBilling = !!(acct.teamId || acct.hasManagementKey);
      return {
        group: 'BILLING & QUOTA',
        text: hasBilling
          ? 'Tap "Sync balance" above to fetch prepaid balance & monthly spend.'
          : 'Optional: tap to add Team ID & Management API Key (management-api.x.ai) to display prepaid balance.',
        onClick: function () {
          if (hasBilling) {
            syncXaiNow(acct);
          } else {
            modalState.xaiBillingEditId = modalState.xaiBillingEditId === acct.id ? '' : acct.id;
            rerender();
          }
        }
      };
    },
    renderAccountExtra: function (acct) {
      if (modalState.xaiBillingEditId !== acct.id) return null;
      return buildXaiBillingEditorCard(acct, rerender);
    },
    onUseNow: function (acct) {
      try {
        if (window.Android && typeof window.Android.switchXaiAccount === 'function') {
          window.Android.switchXaiAccount(getBridgeToken(), acct.id);
        }
      } catch (_) {}
      modalState.xaiStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id);
      modalState.xaiStatusKind = 'ok';
      rerender();
    },
    onConfirmRemove: function (acct) {
      try {
        if (window.Android && typeof window.Android.removeXaiAccount === 'function') {
          window.Android.removeXaiAccount(getBridgeToken(), acct.id);
        }
      } catch (_) {}
      if (modalState.selectedXaiId === acct.id) modalState.selectedXaiId = '';
      if (modalState.xaiBillingEditId === acct.id) modalState.xaiBillingEditId = '';
      modalState.pendingRemoveId = '';
      modalState.pendingRemoveProvider = '';
      modalState.xaiStatusMsg = 'Removed account ' + (acct.name || acct.email || acct.id);
      modalState.xaiStatusKind = 'ok';
      rerender();
    },
    addDisabled: !!(st && (st.loginInProgress || st.ok === false)),
    onAdd: openAddForm,
    addFormEl: showAddForm ? buildXaiAddFormCard(list.length === 0, rerender) : null,
    banners: [{
      iconSvg: createGaExternalSvg(),
      title: 'Open console.x.ai',
      subtitle: 'Manage xAI API keys, Team ID & prepaid credits',
      onClick: function () {
        try {
          if (window.Android && typeof window.Android.openXaiConsole === 'function') {
            window.Android.openXaiConsole(getBridgeToken());
          }
        } catch (_) {}
      }
    }],
    hideFooterCount: isEmbedded,
    footerText: (st && st.ok === false)
      ? 'Bridge unavailable'
      : (list.length === 1 ? '1 xAI account' : (list.length + ' xAI accounts')),
    onRerender: rerender
  });
}

function openXaiModal() {
  closeXaiModal();
  ensureXaiLoginCallbackInstalled();
  ensureGaStyles();
  var backdrop = document.createElement('div');
  backdrop.className = 'agy-ga-backdrop';
  backdrop.id = 'agy-xai-accounts-modal';
  var modal = document.createElement('div');
  modal.className = 'agy-ga-modal';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'xAI / Grok Accounts');
  var header = document.createElement('div');
  header.className = 'agy-ga-header';
  var tw = document.createElement('div');
  var title = document.createElement('div');
  title.className = 'agy-ga-title';
  title.textContent = 'xAI / Grok Accounts';
  var sub = document.createElement('div');
  sub.className = 'agy-ga-subtitle';
  sub.textContent = 'Match official xAI API keys or OAuth 2.0 + PKCE applications and switch between saved xAI accounts.';
  tw.appendChild(title);
  tw.appendChild(sub);
  header.appendChild(tw);
  var closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-ga-close-btn';
  closeBtn.setAttribute('aria-label', 'Close xAI / Grok Accounts');
  closeBtn.innerHTML = typeof createGaCloseSvg === 'function' ? createGaCloseSvg() : '\u00d7';
  closeBtn.addEventListener('click', closeXaiModal);
  header.appendChild(closeBtn);
  modal.appendChild(header);
  var body = document.createElement('div');
  body.className = 'agy-ga-body';
  var footer = document.createElement('div');
  footer.className = 'agy-ga-footer';
  modal.appendChild(body);
  modal.appendChild(footer);
  backdrop.appendChild(modal);
  backdrop.addEventListener('click', function (ev) { if (ev.target === backdrop) closeXaiModal(); });
  document.body.appendChild(backdrop);
  activeXaiModal = backdrop;

  function render() {
    lastRenderedXaiSig = '';
    renderXaiContent(body, footer, render, true);
  }
  activeXaiModalRender = render;
  render();
}

var activeChatGptModal = null;
var activeChatGptModalRender = null;
var chatGptLoginCallbackInstalled = false;
window.__agChatGptAccountsCache = window.__agChatGptAccountsCache || null;

function closeChatGptModal() {
  closeGaAccountPicker({ force: true });
  if (activeChatGptModal && activeChatGptModal.parentNode) {
    activeChatGptModal.parentNode.removeChild(activeChatGptModal);
  }
  activeChatGptModal = null;
  modalState.chatgptStatusMsg = '';
  modalState.chatgptStatusKind = '';
  modalState.chatgptStatusTarget = '';
}

function handleChatGptLoginResult(result) {
  invalidateAccountsCache();
  if (result && result.ok === false) {
    if (!result.loginUrl) {
      modalState.chatgptStatusMsg = result.error || 'ChatGPT sign-in failed.';
      modalState.chatgptStatusKind = 'err';
      modalState.chatgptStatusTarget = modalState.chatgptAddMode || 'api_key';
      modalState.showChatGptAddForm = true;
    }
  } else if (result && result.ok) {
    modalState.chatgptStatusMsg = 'ChatGPT account connected.';
    modalState.chatgptStatusKind = 'ok';
    modalState.chatgptStatusTarget = '';
    modalState.showChatGptAddForm = false;
  }
  lastRenderedChatGptSig = '';
  refreshAllAccountViews(true);
  if (typeof activeChatGptModalRender === 'function') activeChatGptModalRender();
}

function ensureChatGptLoginCallbackInstalled() {
  if (chatGptLoginCallbackInstalled || typeof window === 'undefined') return;
  chatGptLoginCallbackInstalled = true;
  var prev = typeof window.__onAgChatGptLoginResult === 'function' ? window.__onAgChatGptLoginResult : null;
  window.__onAgChatGptLoginResult = function (result) {
    try { if (typeof prev === 'function') prev(result); } catch (_) {}
    handleChatGptLoginResult(result);
  };
}

function buildChatGptAddFormCard(isEmpty, rerender) {
  var card = document.createElement('div');
  card.className = 'agy-ga-form-card';
  var head = document.createElement('div');
  head.className = 'agy-ga-form-head';
  var title = document.createElement('div');
  title.className = 'agy-ga-form-title';
  title.textContent = isEmpty ? 'Connect ChatGPT Account' : 'Add ChatGPT Account';
  head.appendChild(title);
  if (!isEmpty) {
    var hideBtn = document.createElement('button');
    hideBtn.type = 'button';
    hideBtn.className = 'agy-ga-section-link';
    hideBtn.textContent = 'Hide';
    hideBtn.addEventListener('click', function () { modalState.showChatGptAddForm = false; rerender(); });
    head.appendChild(hideBtn);
  }
  card.appendChild(head);

  var mode = modalState.chatgptAddMode === 'api_key' ? 'api_key' : 'oauth';
  var seg = document.createElement('div');
  seg.className = 'agy-ga-seg-tabs';
  var oauthTab = document.createElement('button');
  oauthTab.type = 'button';
  oauthTab.className = 'agy-ga-seg-tab' + (mode === 'oauth' ? ' active' : '');
  oauthTab.textContent = 'Sign in with ChatGPT';
  oauthTab.addEventListener('click', function () { modalState.chatgptAddMode = 'oauth'; rerender(); });
  var apiTab = document.createElement('button');
  apiTab.type = 'button';
  apiTab.className = 'agy-ga-seg-tab' + (mode === 'api_key' ? ' active' : '');
  apiTab.textContent = 'API Key';
  apiTab.addEventListener('click', function () { modalState.chatgptAddMode = 'api_key'; rerender(); });
  seg.appendChild(oauthTab);
  seg.appendChild(apiTab);
  card.appendChild(seg);

  if (mode === 'api_key') {
    var keyInput = document.createElement('input');
    keyInput.type = 'password';
    keyInput.className = 'agy-ga-input';
    keyInput.setAttribute('data-agy-chatgpt-input', 'primary');
    keyInput.placeholder = 'OpenAI API key (sk-...)';
    keyInput.autocomplete = 'off';
    var labelInput = document.createElement('input');
    labelInput.type = 'text';
    labelInput.className = 'agy-ga-input';
    labelInput.placeholder = 'Optional label (e.g. Work / Personal)';
    labelInput.autocomplete = 'off';
    var formStatus = document.createElement('div');
    formStatus.className = 'agy-ga-status err';
    formStatus.setAttribute('data-agy-chatgpt-status', 'api_key');
    if (modalState.chatgptStatusMsg && modalState.chatgptStatusKind === 'err' && (!modalState.chatgptStatusTarget || modalState.chatgptStatusTarget === 'api_key')) {
      formStatus.textContent = modalState.chatgptStatusMsg;
      formStatus.style.display = 'block';
    } else {
      formStatus.style.display = 'none';
    }
    var actions = document.createElement('div');
    actions.className = 'agy-ga-form-actions';
    var saveBtn = document.createElement('button');
    saveBtn.type = 'button';
    saveBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
    saveBtn.setAttribute('data-agy-chatgpt-btn', 'api_key');
    saveBtn.textContent = 'Validate & Save';
    saveBtn.addEventListener('click', function () {
      var k = keyInput.value.trim();
      if (!k) { formStatus.className = 'agy-ga-status err'; formStatus.textContent = 'Enter an OpenAI API key first.'; formStatus.style.display = 'block'; return; }
      ensureChatGptLoginCallbackInstalled();
      modalState.chatgptStatusMsg = '';
      modalState.chatgptStatusKind = '';
      modalState.chatgptStatusTarget = '';
      saveBtn.disabled = true;
      saveBtn.textContent = 'Validating...';
      try { if (window.Android && window.Android.addChatGptApiKey) window.Android.addChatGptApiKey(getBridgeToken(), k, labelInput.value.trim()); } catch (_) {}
    });
    var consoleBtn = document.createElement('button');
    consoleBtn.type = 'button';
    consoleBtn.className = 'agy-ga-btn agy-ga-btn-sm';
    consoleBtn.textContent = 'Open platform.openai.com';
    consoleBtn.addEventListener('click', function () {
      try { if (window.Android && window.Android.openChatGptConsole) window.Android.openChatGptConsole(getBridgeToken()); } catch (_) {}
    });
    actions.appendChild(saveBtn);
    actions.appendChild(consoleBtn);
    card.appendChild(keyInput);
    card.appendChild(labelInput);
    card.appendChild(formStatus);
    card.appendChild(actions);
  } else {
    var hint = document.createElement('div');
    hint.className = 'agy-ga-hint';
    hint.textContent = 'Official "Sign in with ChatGPT" OAuth 2.0 + PKCE (dynamic client). Uses your ChatGPT Plus/Pro plan usage via /v1/responses.';
    var cidInput = document.createElement('input');
    cidInput.type = 'text';
    cidInput.className = 'agy-ga-input';
    cidInput.placeholder = 'Optional existing Client ID (oaiapp_... leaves blank for dynamic registration)';
    cidInput.autocomplete = 'off';
    var portInput = document.createElement('input');
    portInput.type = 'text';
    portInput.className = 'agy-ga-input';
    portInput.placeholder = 'Optional callback port (0 = ephemeral, e.g. 49152)';
    portInput.autocomplete = 'off';
    var formStatusO = document.createElement('div');
    formStatusO.className = 'agy-ga-status err';
    if (modalState.chatgptStatusMsg && modalState.chatgptStatusKind === 'err' && modalState.chatgptStatusTarget === 'oauth') {
      formStatusO.textContent = modalState.chatgptStatusMsg;
      formStatusO.style.display = 'block';
    } else {
      formStatusO.style.display = 'none';
    }
    var actionsO = document.createElement('div');
    actionsO.className = 'agy-ga-form-actions';
    var signBtn = document.createElement('button');
    signBtn.type = 'button';
    signBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
    signBtn.textContent = 'Sign in with ChatGPT';
    signBtn.addEventListener('click', function () {
      ensureChatGptLoginCallbackInstalled();
      modalState.chatgptStatusMsg = '';
      modalState.chatgptStatusKind = '';
      modalState.chatgptStatusTarget = '';
      signBtn.disabled = true;
      signBtn.textContent = 'Opening browser...';
      try {
        if (window.Android && window.Android.beginChatGptOAuthLogin) {
          window.Android.beginChatGptOAuthLogin(getBridgeToken(), JSON.stringify({ clientId: cidInput.value.trim(), callbackPort: portInput.value.trim() }));
        }
      } catch (_) {}
    });
    actionsO.appendChild(signBtn);
    card.appendChild(hint);
    card.appendChild(cidInput);
    card.appendChild(portInput);
    card.appendChild(formStatusO);
    card.appendChild(actionsO);
  }
  return card;
}

function renderChatGptContent(body, footer, onAfterChange, force) {
  var st = typeof fetchChatGptState === 'function' ? fetchChatGptState(true) : { ok: true, accounts: [] };
  var list = typeof normalizeChatGptAccounts === 'function' ? normalizeChatGptAccounts(st) : [];
  var rerender = function () { if (typeof onAfterChange === 'function') onAfterChange(); else renderChatGptContent(body, footer, onAfterChange, true); };
  var showAddForm = list.length === 0 || !!modalState.showChatGptAddForm;
  var syncChatGpt = function (acct) { try { if (window.Android && window.Android.switchChatGptAccount) window.Android.switchChatGptAccount(getBridgeToken(), acct.id); } catch (_) {} };
  renderBentoProviderDashboard({
    providerId: 'chatgpt',
    providerLabel: 'ChatGPT',
    body: body,
    footer: footer,
    accounts: list,
    selectedId: modalState.selectedChatGptId || '',
    onSyncSelectedId: function (val) { modalState.selectedChatGptId = val; },
    onSelectId: function (val) { modalState.selectedChatGptId = String(val || ''); rerender(); },
    statusMsg: (!showAddForm && modalState.chatgptStatusMsg && modalState.chatgptStatusKind === 'ok') ? modalState.chatgptStatusMsg : '',
    statusKind: modalState.chatgptStatusKind || 'ok',
    noticeText: (st && st.loginInProgress) ? 'Signing in to ChatGPT...' : '',
    errorText: (st && st.ok === false) ? ((st.error || '') + 'Unable to read ChatGPT accounts.') : '',
    emptyTitle: 'No ChatGPT accounts saved',
    emptySubtitle: 'Tap "Sign in with ChatGPT" to use your ChatGPT Plus/Pro plan via OAuth 2.0, or add an OpenAI API key.',
    switchAvatarCls: 'provider-chatgpt',
    getTitle: function (a) { return a.name || a.email || a.id; },
    getSwitchSub: function (a) { return [a.active ? 'Active' : 'Saved', a.authMode === 'api_key' ? 'API Key' : 'ChatGPT OAuth'].join(' • '); },
    getQuotaTiles: function () { return []; },
    getEmptyQuotaConfig: function (acct) { return { group: 'PLAN', text: acct.authMode === 'api_key' ? 'OpenAI Platform API key (OpenAI-compatible /v1/chat/completions)' : 'Official "Sign in with ChatGPT" OAuth 2.0 (/v1/responses)' }; },
    onUseNow: function (acct) { syncChatGpt(acct); modalState.chatgptStatusMsg = 'Switched to ' + (acct.name || acct.email || acct.id); modalState.chatgptStatusKind = 'ok'; rerender(); },
    onConfirmRemove: function (acct) {
      try { if (window.Android && window.Android.removeChatGptAccount) window.Android.removeChatGptAccount(getBridgeToken(), acct.id); } catch (_) {}
      if (modalState.selectedChatGptId === acct.id) modalState.selectedChatGptId = '';
      modalState.chatgptStatusMsg = 'Removed ChatGPT account.';
      modalState.chatgptStatusKind = 'ok';
      rerender();
    },
    addDisabled: !!(st && (st.loginInProgress || st.ok === false)),
    onAdd: function () { modalState.showChatGptAddForm = true; modalState.chatgptStatusMsg = ''; rerender(); },
    addFormEl: showAddForm ? buildChatGptAddFormCard(list.length === 0, rerender) : null,
    banners: [{
      iconSvg: createGaExternalSvg(),
      title: 'Open platform.openai.com',
      subtitle: 'Manage OpenAI API keys & ChatGPT usage limits',
      onClick: function () { try { if (window.Android && window.Android.openChatGptConsole) window.Android.openChatGptConsole(getBridgeToken()); } catch (_) {} }
    }],
    hideFooterCount: true,
    footerText: list.length === 1 ? '1 ChatGPT account' : (list.length + ' ChatGPT accounts'),
    onRerender: rerender
  });
}

var activeClaudeModal = null;
var activeClaudeModalRender = null;
var claudeLoginCallbackInstalled = false;
window.__agClaudeAccountsCache = window.__agClaudeAccountsCache || null;

function closeClaudeModal() {
  closeGaAccountPicker({ force: true });
  if (activeClaudeModal && activeClaudeModal.parentNode) {
    activeClaudeModal.parentNode.removeChild(activeClaudeModal);
  }
  activeClaudeModal = null;
  modalState.claudeStatusMsg = '';
  modalState.claudeStatusKind = '';
}

function handleClaudeLoginResult(result) {
  invalidateAccountsCache();
  if (result && result.ok === false) {
    modalState.claudeStatusMsg = result.error || 'Claude API key validation failed.';
    modalState.claudeStatusKind = 'err';
    modalState.showClaudeAddForm = true;
  } else if (result && result.ok) {
    modalState.claudeStatusMsg = 'Claude account saved.';
    modalState.claudeStatusKind = 'ok';
    modalState.showClaudeAddForm = false;
  }
  lastRenderedClaudeSig = '';
  refreshAllAccountViews(true);
  if (typeof activeClaudeModalRender === 'function') activeClaudeModalRender();
}

function ensureClaudeLoginCallbackInstalled() {
  if (claudeLoginCallbackInstalled || typeof window === 'undefined') return;
  claudeLoginCallbackInstalled = true;
  var prev = typeof window.__onAgClaudeLoginResult === 'function' ? window.__onAgClaudeLoginResult : null;
  window.__onAgClaudeLoginResult = function (result) {
    try { if (typeof prev === 'function') prev(result); } catch (_) {}
    handleClaudeLoginResult(result);
  };
}

function buildClaudeAddFormCard(isEmpty, rerender) {
  var card = document.createElement('div');
  card.className = 'agy-ga-form-card';
  var head = document.createElement('div');
  head.className = 'agy-ga-form-head';
  var title = document.createElement('div');
  title.className = 'agy-ga-form-title';
  title.textContent = isEmpty ? 'Connect Claude Account' : 'Add Claude Account';
  head.appendChild(title);
  if (!isEmpty) {
    var hideBtn = document.createElement('button');
    hideBtn.type = 'button';
    hideBtn.className = 'agy-ga-section-link';
    hideBtn.textContent = 'Hide';
    hideBtn.addEventListener('click', function () { modalState.showClaudeAddForm = false; rerender(); });
    head.appendChild(hideBtn);
  }
  card.appendChild(head);

  var notice = document.createElement('div');
  notice.className = 'agy-ga-notice';
  notice.textContent = 'Use an official Claude Console API key (sk-ant-...). Anthropic prohibits consumer claude.ai / Claude Code subscription OAuth tokens in third-party apps.';
  card.appendChild(notice);

  var keyInput = document.createElement('input');
  keyInput.type = 'password';
  keyInput.className = 'agy-ga-input';
  keyInput.setAttribute('data-agy-claude-input', 'key');
  keyInput.placeholder = 'Claude Console API key (sk-ant-...)';
  keyInput.autocomplete = 'off';
  var labelInput = document.createElement('input');
  labelInput.type = 'text';
  labelInput.className = 'agy-ga-input';
  labelInput.placeholder = 'Optional label (e.g. Work / Personal)';
  labelInput.autocomplete = 'off';
  var formStatus = document.createElement('div');
  formStatus.className = 'agy-ga-status err';
  if (modalState.claudeStatusMsg && modalState.claudeStatusKind === 'err') {
    formStatus.textContent = modalState.claudeStatusMsg;
    formStatus.style.display = 'block';
  } else {
    formStatus.style.display = 'none';
  }
  var actions = document.createElement('div');
  actions.className = 'agy-ga-form-actions';
  var saveBtn = document.createElement('button');
  saveBtn.type = 'button';
  saveBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
  saveBtn.textContent = 'Validate & Save';
  saveBtn.addEventListener('click', function () {
    var k = keyInput.value.trim();
    if (!k) { formStatus.className = 'agy-ga-status err'; formStatus.textContent = 'Enter a Claude Console API key first.'; formStatus.style.display = 'block'; keyInput.focus(); return; }
    ensureClaudeLoginCallbackInstalled();
    modalState.claudeStatusMsg = '';
    modalState.claudeStatusKind = '';
    saveBtn.disabled = true;
    saveBtn.textContent = 'Validating...';
    try { if (window.Android && window.Android.addClaudeApiKey) window.Android.addClaudeApiKey(getBridgeToken(), k, labelInput.value.trim()); } catch (_) {}
  });
  var consoleBtn = document.createElement('button');
  consoleBtn.type = 'button';
  consoleBtn.className = 'agy-ga-btn agy-ga-btn-sm';
  consoleBtn.textContent = 'Open console.anthropic.com';
  consoleBtn.addEventListener('click', function () {
    try { if (window.Android && window.Android.openClaudeConsole) window.Android.openClaudeConsole(getBridgeToken()); } catch (_) {}
  });
  actions.appendChild(saveBtn);
  actions.appendChild(consoleBtn);
  card.appendChild(keyInput);
  card.appendChild(labelInput);
  card.appendChild(formStatus);
  card.appendChild(actions);
  return card;
}

function renderClaudeContent(body, footer, onAfterChange, force) {
  var st = typeof fetchClaudeState === 'function' ? fetchClaudeState(true) : { ok: true, accounts: [] };
  var list = typeof normalizeClaudeAccounts === 'function' ? normalizeClaudeAccounts(st) : [];
  var rerender = function () { if (typeof onAfterChange === 'function') onAfterChange(); else renderClaudeContent(body, footer, onAfterChange, true); };
  var showAddForm = list.length === 0 || !!modalState.showClaudeAddForm;
  var syncClaude = function (acct) { try { if (window.Android && window.Android.switchClaudeAccount) window.Android.switchClaudeAccount(getBridgeToken(), acct.id); } catch (_) {} };
  renderBentoProviderDashboard({
    providerId: 'claude',
    providerLabel: 'Claude',
    body: body,
    footer: footer,
    accounts: list,
    selectedId: modalState.selectedClaudeId || '',
    onSyncSelectedId: function (val) { modalState.selectedClaudeId = val; },
    onSelectId: function (val) { modalState.selectedClaudeId = String(val || ''); rerender(); },
    statusMsg: (!showAddForm && modalState.claudeStatusMsg && modalState.claudeStatusKind === 'ok') ? modalState.claudeStatusMsg : '',
    statusKind: modalState.claudeStatusKind || 'ok',
    errorText: (st && st.ok === false) ? ((st.error || '') + 'Unable to read Claude accounts.') : '',
    emptyTitle: 'No Claude Console accounts saved',
    emptySubtitle: 'Paste an official Claude Console API key (sk-ant-...) to validate and switch between multiple Claude accounts.',
    switchAvatarCls: 'provider-claude',
    getTitle: function (a) { return a.name || a.email || a.id; },
    getSwitchSub: function (a) { return [a.active ? 'Active' : 'Saved', a.keyName || 'Claude Console API Key'].join(' • '); },
    getQuotaTiles: function () { return []; },
    getEmptyQuotaConfig: function (acct) { return { group: 'CLAUDE CONSOLE', text: acct.orgId ? ('Organization: ' + acct.orgId + ' • Anthropic Messages API (/v1/messages)') : 'Official Anthropic Messages API (/v1/messages)' }; },
    onUseNow: function (acct) { syncClaude(acct); modalState.claudeStatusMsg = 'Switched to ' + (acct.name || acct.id); modalState.claudeStatusKind = 'ok'; rerender(); },
    onConfirmRemove: function (acct) {
      try { if (window.Android && window.Android.removeClaudeAccount) window.Android.removeClaudeAccount(getBridgeToken(), acct.id); } catch (_) {}
      if (modalState.selectedClaudeId === acct.id) modalState.selectedClaudeId = '';
      modalState.claudeStatusMsg = 'Removed Claude account.';
      modalState.claudeStatusKind = 'ok';
      rerender();
    },
    addDisabled: !!(st && (st.loginInProgress || st.ok === false)),
    onAdd: function () { modalState.showClaudeAddForm = true; modalState.claudeStatusMsg = ''; rerender(); },
    addFormEl: showAddForm ? buildClaudeAddFormCard(list.length === 0, rerender) : null,
    banners: [{
      iconSvg: createGaExternalSvg(),
      title: 'Open console.anthropic.com',
      subtitle: 'Create or manage official Claude Console API keys',
      onClick: function () { try { if (window.Android && window.Android.openClaudeConsole) window.Android.openClaudeConsole(getBridgeToken()); } catch (_) {} }
    }],
    hideFooterCount: true,
    footerText: list.length === 1 ? '1 Claude account' : (list.length + ' Claude accounts'),
    onRerender: rerender
  });
}


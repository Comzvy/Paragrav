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
  modalState.isActionPending = false;
  modalState.pendingRemoveId = '';
  lastRenderedModalSig = '';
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

function openGoogleAccountsModal() {
  if (tryOpenNativeGoogleAccountsSheet()) {
    return true;
  }
  ensureGaStyles();
  closeGoogleAccountsModal();
  try {
    var ae = document.activeElement;
    if (ae && (ae.tagName === 'INPUT' || ae.tagName === 'TEXTAREA' || ae.tagName === 'SELECT') && typeof ae.blur === 'function') {
      ae.blur();
    }
  } catch (_) {}
  modalState.isOpen = true;
  modalState.statusMsg = '';
  modalState.statusKind = '';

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
  modal.className = 'agy-ga-modal';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'Account');

  var handle = document.createElement('div');
  handle.className = 'agy-sheet-handle';
  handle.title = 'Swipe down to dismiss';
  var handlePill = document.createElement('div');
  handlePill.className = 'agy-sheet-handle-pill';
  handle.appendChild(handlePill);
  modal.appendChild(handle);

  var header = document.createElement('div');
  header.className = 'agy-ga-header';

  var titleWrap = document.createElement('div');
  var title = document.createElement('div');
  title.className = 'agy-ga-title';
  title.textContent = 'Account';
  var sub = document.createElement('div');
  sub.className = 'agy-ga-subtitle';
  sub.textContent = 'Manage Google, CommandCode & OpenCode accounts, credentials, and quota.';
  titleWrap.appendChild(title);
  titleWrap.appendChild(sub);

  header.appendChild(titleWrap);
  modal.appendChild(header);

  var body = document.createElement('div');
  body.className = 'agy-ga-body';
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

  invalidateAccountsCache();
  renderModalContent(body, footer, true);
  refreshLiveQuota(true);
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
  }
  modalState.statusMsg = 'Removed account ' + (acct.email || acct.id);
  modalState.statusKind = 'ok';
  if (typeof onDone === 'function') {
    onDone();
  } else {
    renderModalContent(body, footer, true);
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

      if (modalState.pendingRemoveId === selectedAcct.id) {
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
          if (modalState.pendingRemoveId === acctItem.id) {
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

function buildCommandCodeRenderSignature(st) {
  try {
    return JSON.stringify({
      ok: !(st && st.ok === false),
      error: (st && st.error) || '',
      connected: !!(st && st.connected),
      hasLocalAuthFile: !!(st && st.hasLocalAuthFile),
      loginInProgress: !!(st && st.loginInProgress),
      selectedCcId: modalState.selectedCcId || '',
      accounts: normalizeCommandCodeAccounts(st)
    });
  } catch (_) {
    return '';
  }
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
  body.innerHTML = '';
  footer.innerHTML = '';

  if (st && st.ok === false) {
    var errCard = document.createElement('div');
    errCard.className = 'agy-ga-status err';
    errCard.textContent = (st.error ? (st.error + ' — ') : '') +
      'Unable to read CommandCode accounts. Force-close and reopen Paragrav to reconnect the native bridge.';
    body.appendChild(errCard);
  } else if (list.length === 0) {
    modalState.selectedCcId = '';
    var empty = document.createElement('div');
    empty.className = 'agy-ga-section agy-ga-hint';
    empty.textContent = 'No CommandCode accounts saved. Tap "+ Add CommandCode" below to sign in with browser.';
    body.appendChild(empty);
  } else {
    var activeCcId = '';
    for (var ai = 0; ai < list.length; ai++) {
      if (list[ai] && list[ai].active) { activeCcId = list[ai].id || ''; break; }
    }
    var selectedCcId = resolveDisplayedAccountId(modalState.selectedCcId, list, activeCcId);
    modalState.selectedCcId = selectedCcId;
    var selectedCcAcct = null;
    var ccPickerItems = [];
    for (var ci = 0; ci < list.length; ci++) {
      var ccItem = list[ci];
      if (!ccItem) continue;
      if (ccItem.id === selectedCcId) selectedCcAcct = ccItem;
      var ccSubParts = [ccItem.active ? 'Active' : 'Saved'];
      var ccMeta = ccItem.email || (ccItem.userId ? ('ID: ' + ccItem.userId) : '');
      if (ccMeta) ccSubParts.push(ccMeta);
      ccPickerItems.push({
        value: ccItem.id,
        label: ccItem.name || ccItem.email || ccItem.id,
        sub: ccSubParts.join(' • '),
        badge: ccItem.active ? 'Active' : 'Saved',
        badgeCls: ccItem.active ? 'agy-ga-pill active' : 'agy-ga-pill ok'
      });
    }
    var ccSelectedLabel = selectedCcId === ALL_ACCOUNTS_OPTION
      ? ('All Accounts (' + list.length + ')')
      : (selectedCcAcct ? (selectedCcAcct.name || selectedCcAcct.email || selectedCcAcct.id) : 'Select account');
    var ccGroups = [
      {
        label: 'View',
        items: [{
          value: ALL_ACCOUNTS_OPTION,
          label: 'Show All Accounts (' + list.length + ')',
          sub: 'Display all saved accounts below'
        }]
      },
      {
        label: 'CommandCode',
        items: ccPickerItems
      }
    ];
    body.appendChild(createGaAccountPickerSlot({
      title: 'Account — View & Switch',
      badgeText: 'CommandCode',
      badgeCls: 'cc',
      selectedLabel: ccSelectedLabel,
      onClick: function () {
        openGaAccountPicker({
          title: 'Select CommandCode Account',
          subtitle: 'View or switch which saved CommandCode account is displayed',
          value: selectedCcId,
          groups: ccGroups,
          searchPlaceholder: 'Search CommandCode accounts...',
          onSelect: function (val) {
            modalState.selectedCcId = String(val || '');
            renderCommandCodeContent(body, footer, onAfterChange, true);
          }
        });
      }
    }));

    var listEl = document.createElement('div');
    listEl.className = 'agy-ga-list';
    var renderList = selectedCcId === ALL_ACCOUNTS_OPTION
      ? list
      : list.filter(function (item) { return item && item.id === selectedCcId; });
    if (renderList.length === 0) renderList = list;
    renderList.forEach(function (a) {
      var card = document.createElement('div');
      card.className = 'agy-ga-card' + (a.active ? ' active-bento' : '');

      var top = document.createElement('div');
      top.className = 'agy-ga-row';

      var left = document.createElement('div');
      left.style.display = 'flex';
      left.style.alignItems = 'center';
      left.style.gap = '10px';
      left.style.minWidth = '0';
      left.style.flex = '1 1 200px';

      var avatar = document.createElement('div');
      avatar.className = 'agy-ga-avatar sm ' + getAvatarToneClass(a);
      avatar.textContent = getAccountInitial(a);

      var info = document.createElement('div');
      info.style.minWidth = '0';
      info.style.flex = '1 1 auto';
      var nameEl = document.createElement('div');
      nameEl.className = 'agy-ga-email';
      nameEl.textContent = a.name || a.email || a.id;
      var metaEl = document.createElement('div');
      metaEl.className = 'agy-ga-meta';
      var ccMetaParts = [];
      if (a.email) ccMetaParts.push(a.email);
      else if (a.userId) ccMetaParts.push('ID: ' + a.userId);
      var ccPlan = (a.planId || (a.quota && a.quota.planId) || '').trim();
      if (ccPlan) ccMetaParts.push('Plan ' + formatCommandCodePlanLabel(ccPlan));
      metaEl.textContent = ccMetaParts.length ? ccMetaParts.join(' • ') : 'CommandCode account';
      info.appendChild(nameEl);
      info.appendChild(metaEl);
      left.appendChild(avatar);
      left.appendChild(info);
      top.appendChild(left);

      var pills = document.createElement('div');
      pills.className = 'agy-ga-pills';
      if (ccPlan) {
        var planPill = document.createElement('span');
        planPill.className = 'agy-ga-pill ok';
        planPill.textContent = formatCommandCodePlanLabel(ccPlan);
        pills.appendChild(planPill);
      }
      var pill = document.createElement('span');
      if (a.active) {
        pill.className = 'agy-ga-pill active';
        pill.textContent = 'Active';
      } else {
        pill.className = 'agy-ga-pill ok';
        pill.textContent = 'Saved';
      }
      pills.appendChild(pill);
      top.appendChild(pills);
      card.appendChild(top);

      if (a.quota) {
        var q = a.quota;
        var qBox = document.createElement('div');
        qBox.className = 'agy-ga-quota-box';
        if (q.ok) {
          var credLine = document.createElement('div');
          credLine.className = 'agy-ga-credits-line';
          var cParts = ['Monthly ' + formatUsdValue(q.monthlyCredits)];
          if (q.purchasedCredits) cParts.push('Purchased ' + formatUsdValue(q.purchasedCredits));
          if (q.freeCredits) cParts.push('Free ' + formatUsdValue(q.freeCredits));
          credLine.textContent = cParts.join(' • ');
          qBox.appendChild(credLine);

          var ccWindows = [];
          if (q.fiveHour) ccWindows.push({ label: '5-Hour', win: q.fiveHour });
          if (q.weekly) ccWindows.push({ label: 'Weekly', win: q.weekly });
          ccWindows.forEach(function (entry) {
            var w = entry.win;
            var qRow = document.createElement('div');
            qRow.className = 'agy-ga-quota-row';
            var nm = document.createElement('div');
            nm.className = 'agy-ga-quota-name';
            nm.textContent = entry.label;
            var bar = document.createElement('div');
            bar.className = 'agy-ga-quota-bar';
            var pct = w.exceeded ? 0 : (typeof w.remainingPercent === 'number' ? Math.max(0, Math.min(100, w.remainingPercent)) : 0);
            var fill = document.createElement('div');
            fill.className = 'agy-ga-quota-fill ' + (w.exceeded || pct <= 0 ? 'low' : (pct < 50 ? 'mid' : 'high'));
            fill.style.width = pct + '%';
            bar.appendChild(fill);
            var val = document.createElement('div');
            val.className = 'agy-ga-quota-val';
            var remMs = w.resetRemainingMs || 0;
            if (w.exceeded) {
              val.textContent = remMs > 0 ? ('0% • ' + formatDurationMs(remMs)) : '0%';
            } else if (w.remainingPercent >= 0) {
              val.textContent = pct + '%';
            } else {
              val.textContent = 'Ready';
            }
            qRow.appendChild(nm);
            qRow.appendChild(bar);
            qRow.appendChild(val);
            qBox.appendChild(qRow);
          });
        } else {
          var qErr = document.createElement('div');
          qErr.className = 'agy-ga-hint';
          qErr.textContent = q.error || 'Unable to load CommandCode quota.';
          qBox.appendChild(qErr);
        }
        card.appendChild(qBox);
      }

      var actions = document.createElement('div');
      actions.className = 'agy-ga-actions';
      var syncCCBtn = document.createElement('button');
      syncCCBtn.type = 'button';
      syncCCBtn.className = 'agy-ga-btn agy-ga-btn-sm';
      syncCCBtn.textContent = 'Sync Quota';
      syncCCBtn.addEventListener('click', function () {
        syncCCBtn.disabled = true;
        syncCCBtn.textContent = 'Syncing...';
        try {
          if (window.Android && typeof window.Android.syncCommandCodeQuota === 'function') {
            window.Android.syncCommandCodeQuota(getBridgeToken(), a.id);
          }
        } catch (_) {}
        setTimeout(function () { syncCCBtn.disabled = false; syncCCBtn.textContent = 'Sync Quota'; }, 3000);
      });
      actions.appendChild(syncCCBtn);
      if (!a.active) {
        var useBtn = document.createElement('button');
        useBtn.type = 'button';
        useBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
        useBtn.textContent = 'Use Now';
        useBtn.addEventListener('click', function () {
          useBtn.disabled = true;
          useBtn.textContent = 'Switching...';
          try {
            if (window.Android && typeof window.Android.switchCommandCodeAccount === 'function') {
              window.Android.switchCommandCodeAccount(getBridgeToken(), a.id);
            }
          } catch (_) {}
          lastRenderedCcSig = '';
          if (typeof onAfterChange === 'function') onAfterChange();
        });
        actions.appendChild(useBtn);
      }
      var rmBtn = document.createElement('button');
      rmBtn.type = 'button';
      rmBtn.className = 'agy-ga-btn agy-ga-btn-danger agy-ga-btn-sm';
      rmBtn.textContent = 'Remove';
      rmBtn.addEventListener('click', function () {
        rmBtn.disabled = true;
        try {
          if (window.Android && typeof window.Android.removeCommandCodeAccount === 'function') {
            window.Android.removeCommandCodeAccount(getBridgeToken(), a.id);
          }
        } catch (_) {}
        if (modalState.selectedCcId === a.id) {
          modalState.selectedCcId = '';
        }
        lastRenderedCcSig = '';
        if (typeof onAfterChange === 'function') onAfterChange();
      });
      actions.appendChild(rmBtn);
      card.appendChild(actions);
      listEl.appendChild(card);
    });
    body.appendChild(listEl);
  }

  var footerLeft = document.createElement('div');
  footerLeft.className = 'agy-ga-actions';

  var addBtn = document.createElement('button');
  addBtn.type = 'button';
  addBtn.className = 'agy-ga-btn agy-ga-btn-primary';
  addBtn.textContent = st && st.loginInProgress ? 'Signing in...' : '+ Add CommandCode';
  addBtn.disabled = !!(st && st.loginInProgress);
  addBtn.addEventListener('click', function () {
    addBtn.disabled = true;
    addBtn.textContent = 'Starting...';
    try {
      if (window.Android && typeof window.Android.beginCommandCodeLogin === 'function') {
        window.Android.beginCommandCodeLogin(getBridgeToken());
        if (activeCommandCodeModal) closeCommandCodeModal();
        if (typeof onAfterChange === 'function') onAfterChange();
      }
    } catch (_) {}
  });
  if (st && st.loginInProgress) {
      footerLeft.appendChild(addBtn);
    }

    var footerRight = document.createElement('div');
    footerRight.className = 'agy-ga-hint';
    footerRight.textContent = (st && st.ok === false)
      ? 'Bridge unavailable'
      : (list.length === 1 ? '1 CommandCode account' : (list.length + ' CommandCode accounts'));

    footer.appendChild(footerLeft);
    footer.appendChild(footerRight);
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
  closeBtn.className = 'agy-ga-btn agy-ga-btn-sm';
  closeBtn.textContent = 'Close';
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
      accounts: normalizeOpenCodeAccounts(st)
    });
  } catch (_) {
    return '';
  }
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
  body.innerHTML = '';
  footer.innerHTML = '';

  if (st && st.ok === false) {
    var errCard = document.createElement('div');
    errCard.className = 'agy-ga-status err';
    errCard.textContent = (st.error ? (st.error + ' — ') : '') +
      'Unable to read OpenCode accounts. Force-close and reopen Paragrav to reconnect the native bridge.';
    body.appendChild(errCard);
  } else if (list.length === 0) {
    modalState.selectedOcId = '';
    var empty = document.createElement('div');
    empty.className = 'agy-ga-section agy-ga-hint';
    empty.textContent = 'No OpenCode accounts saved. Enter an OpenCode Console API key below, open Console to create one, or import ~/.local/share/opencode/auth.json.';
    body.appendChild(empty);
  } else {
    var activeOcId = '';
    for (var oi = 0; oi < list.length; oi++) {
      if (list[oi] && list[oi].active) { activeOcId = list[oi].id || ''; break; }
    }
    var selectedOcId = resolveDisplayedAccountId(modalState.selectedOcId, list, activeOcId);
    modalState.selectedOcId = selectedOcId;
    var selectedOcAcct = null;
    var ocPickerItems = [];
    for (var oci = 0; oci < list.length; oci++) {
      var ocItem = list[oci];
      if (!ocItem) continue;
      if (ocItem.id === selectedOcId) selectedOcAcct = ocItem;
      var ocSubParts = [ocItem.active ? 'Active' : 'Saved'];
      var ocMeta = ocItem.email || (ocItem.userId ? ('ID: ' + ocItem.userId) : '');
      if (ocMeta) ocSubParts.push(ocMeta);
      ocPickerItems.push({
        value: ocItem.id,
        label: ocItem.name || ocItem.email || ocItem.id,
        sub: ocSubParts.join(' • '),
        badge: ocItem.active ? 'Active' : 'Saved',
        badgeCls: ocItem.active ? 'agy-ga-pill active' : 'agy-ga-pill ok'
      });
    }
    var ocSelectedLabel = selectedOcId === ALL_ACCOUNTS_OPTION
      ? ('All Accounts (' + list.length + ')')
      : (selectedOcAcct ? (selectedOcAcct.name || selectedOcAcct.email || selectedOcAcct.id) : 'Select account');
    var ocGroups = [
      {
        label: 'View',
        items: [{
          value: ALL_ACCOUNTS_OPTION,
          label: 'Show All Accounts (' + list.length + ')',
          sub: 'Display all saved accounts below'
        }]
      },
      {
        label: 'OpenCode',
        items: ocPickerItems
      }
    ];
    body.appendChild(createGaAccountPickerSlot({
      title: 'Account — View & Switch',
      badgeText: 'OpenCode',
      badgeCls: 'oc',
      selectedLabel: ocSelectedLabel,
      onClick: function () {
        openGaAccountPicker({
          title: 'Select OpenCode Account',
          subtitle: 'View or switch which saved OpenCode account is displayed',
          value: selectedOcId,
          groups: ocGroups,
          searchPlaceholder: 'Search OpenCode accounts...',
          onSelect: function (val) {
            modalState.selectedOcId = String(val || '');
            renderOpenCodeContent(body, footer, onAfterChange, true);
          }
        });
      }
    }));

    var listEl = document.createElement('div');
    listEl.className = 'agy-ga-list';
    var renderOcList = selectedOcId === ALL_ACCOUNTS_OPTION
      ? list
      : list.filter(function (item) { return item && item.id === selectedOcId; });
    if (renderOcList.length === 0) renderOcList = list;
    renderOcList.forEach(function (a) {
      var card = document.createElement('div');
      card.className = 'agy-ga-card' + (a.active ? ' active-bento' : '');

      var top = document.createElement('div');
      top.className = 'agy-ga-card-top';

      var left = document.createElement('div');
      left.style.display = 'flex';
      left.style.alignItems = 'center';
      left.style.gap = '10px';
      left.style.minWidth = '0';
      left.style.flex = '1 1 auto';

      var avatar = document.createElement('div');
      avatar.className = 'agy-ga-avatar sm ' + getAvatarToneClass(a);
      avatar.textContent = getAccountInitial(a);

      var info = document.createElement('div');
      info.style.minWidth = '0';
      info.style.flex = '1 1 auto';
      var nameEl = document.createElement('div');
      nameEl.className = 'agy-ga-email';
      nameEl.textContent = a.name || a.email || a.id;
      var metaEl = document.createElement('div');
      metaEl.className = 'agy-ga-meta';
      metaEl.textContent = a.email || (a.userId ? ('ID: ' + a.userId) : 'OpenCode account');
      info.appendChild(nameEl);
      info.appendChild(metaEl);
      left.appendChild(avatar);
      left.appendChild(info);
      top.appendChild(left);

      var pills = document.createElement('div');
      pills.className = 'agy-ga-pills';
      pills.style.flexShrink = '0';
      var pill = document.createElement('span');
      if (a.active) {
        pill.className = 'agy-ga-pill active';
        pill.textContent = 'Active';
      } else {
        pill.className = 'agy-ga-pill ok';
        pill.textContent = 'Saved';
      }
      pills.appendChild(pill);
      top.appendChild(pills);
      card.appendChild(top);

      var actions = document.createElement('div');
      actions.className = 'agy-ga-actions';
      if (!a.active) {
        var useBtn = document.createElement('button');
        useBtn.type = 'button';
        useBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
        useBtn.textContent = 'Use Now';
        useBtn.addEventListener('click', function () {
          useBtn.disabled = true;
          useBtn.textContent = 'Switching...';
          try {
            if (window.Android && typeof window.Android.switchOpenCodeAccount === 'function') {
              window.Android.switchOpenCodeAccount(getBridgeToken(), a.id);
            }
          } catch (_) {}
          lastRenderedOcSig = '';
          if (typeof onAfterChange === 'function') onAfterChange();
        });
        actions.appendChild(useBtn);
      }
      var rmBtn = document.createElement('button');
      rmBtn.type = 'button';
      rmBtn.className = 'agy-ga-btn agy-ga-btn-danger agy-ga-btn-sm';
      rmBtn.textContent = 'Remove';
      rmBtn.addEventListener('click', function () {
        rmBtn.disabled = true;
        try {
          if (window.Android && typeof window.Android.removeOpenCodeAccount === 'function') {
            window.Android.removeOpenCodeAccount(getBridgeToken(), a.id);
          }
        } catch (_) {}
        if (modalState.selectedOcId === a.id) {
          modalState.selectedOcId = '';
        }
        lastRenderedOcSig = '';
        if (typeof onAfterChange === 'function') onAfterChange();
      });
      actions.appendChild(rmBtn);
      card.appendChild(actions);
      listEl.appendChild(card);
    });
    body.appendChild(listEl);
  }

  var formCard = document.createElement('div');
  formCard.className = 'agy-ga-card';
  var keyInput = document.createElement('input');
  keyInput.type = 'password';
  keyInput.className = 'agy-ga-input';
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
  if (st && st.hasLocalAuthFile && window.Android && typeof window.Android.importOpenCodeAuthFile === 'function') {
    var importBtn = document.createElement('button');
    importBtn.type = 'button';
    importBtn.className = 'agy-ga-btn agy-ga-btn-sm';
    importBtn.style.width = '100%';
    importBtn.textContent = 'Import auth.json';
    importBtn.addEventListener('click', function () {
      importBtn.disabled = true;
      importBtn.textContent = 'Importing...';
      try {
        window.Android.importOpenCodeAuthFile(getBridgeToken());
      } catch (_) {}
    });
    formCard.appendChild(importBtn);
  }
  body.appendChild(formCard);

  var footerRight = document.createElement('div');
  footerRight.className = 'agy-ga-hint';
  footerRight.textContent = (st && st.ok === false)
    ? 'Bridge unavailable'
    : (list.length === 1 ? '1 account' : (list.length + ' accounts'));
  footer.appendChild(footerRight);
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
  closeBtn.className = 'agy-ga-btn agy-ga-btn-sm';
  closeBtn.textContent = 'Close';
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
    if (!updated) {
      if (typeof lastRenderedXaiSig !== 'undefined') lastRenderedXaiSig = '';
      if (typeof embeddedAccountState === 'object' && embeddedAccountState &&
          embeddedAccountState.root && embeddedAccountState.root.isConnected &&
          embeddedAccountState.tab === 'xai') {
        renderEmbeddedAccountActive(false);
      }
      if (typeof activeXaiModalRender === 'function') activeXaiModalRender();
    }
    return;
  }
  modalState.xaiStatusMsg = (target === 'oauth') ? 'xAI OAuth account connected.' : 'xAI account validated and saved.';
  modalState.xaiStatusKind = 'ok';
  modalState.xaiStatusTarget = target;
  invalidateAccountsCache();
  if (typeof lastRenderedXaiSig !== 'undefined') lastRenderedXaiSig = '';
  if (typeof embeddedAccountState === 'object' && embeddedAccountState &&
      embeddedAccountState.root && embeddedAccountState.root.isConnected) {
    renderEmbeddedAccountActive(false);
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
      accounts: normalizeXaiAccounts(st)
    });
  } catch (_) {
    return '';
  }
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
  body.innerHTML = '';
  footer.innerHTML = '';

  if (st && st.ok === false) {
    var errCard = document.createElement('div');
    errCard.className = 'agy-ga-status err';
    errCard.textContent = (st.error ? (st.error + ' — ') : '') +
      'Unable to read xAI accounts. Force-close and reopen Paragrav to reconnect the native bridge.';
    body.appendChild(errCard);
  } else if (list.length === 0) {
    modalState.selectedXaiId = '';
    var empty = document.createElement('div');
    empty.className = 'agy-ga-section agy-ga-hint';
    empty.textContent = 'No xAI accounts saved. Add your official xAI API key (xai-...) below, open console.x.ai, or sign in with a registered OAuth 2.0 + PKCE application.';
    body.appendChild(empty);
  } else {
    var activeXaiId = '';
    for (var xi = 0; xi < list.length; xi++) {
      if (list[xi] && list[xi].active) { activeXaiId = list[xi].id || ''; break; }
    }
    var selectedXaiId = resolveDisplayedAccountId(modalState.selectedXaiId, list, activeXaiId);
    modalState.selectedXaiId = selectedXaiId;
    var selectedXaiAcct = null;
    var xaiPickerItems = [];
    for (var xj = 0; xj < list.length; xj++) {
      var xItem = list[xj];
      if (!xItem) continue;
      if (xItem.id === selectedXaiId) selectedXaiAcct = xItem;
      var xSubParts = [xItem.active ? 'Active' : 'Saved', xItem.authMode === 'oauth' ? 'OAuth' : 'API Key'];
      var xMeta = xItem.email || (xItem.userId ? ('ID: ' + xItem.userId) : '');
      if (xMeta) xSubParts.push(xMeta);
      xaiPickerItems.push({
        value: xItem.id,
        label: xItem.name || xItem.email || xItem.id,
        sub: xSubParts.join(' • '),
        badge: xItem.active ? 'Active' : 'Saved',
        badgeCls: xItem.active ? 'agy-ga-pill active' : 'agy-ga-pill ok'
      });
    }
    var xaiSelectedLabel = selectedXaiId === ALL_ACCOUNTS_OPTION
      ? ('All Accounts (' + list.length + ')')
      : (selectedXaiAcct ? (selectedXaiAcct.name || selectedXaiAcct.email || selectedXaiAcct.id) : 'Select account');
    var xaiGroups = [
      { label: 'View', items: [{ value: ALL_ACCOUNTS_OPTION, label: 'Show All Accounts (' + list.length + ')', sub: 'Display all saved accounts below' }] },
      { label: 'xAI', items: xaiPickerItems }
    ];
    body.appendChild(createGaAccountPickerSlot({
      title: 'Account — View & Switch',
      badgeText: 'xAI',
      badgeCls: 'xai',
      selectedLabel: xaiSelectedLabel,
      onClick: function () {
        openGaAccountPicker({
          title: 'Select xAI Account',
          subtitle: 'View or switch which saved xAI account is displayed',
          value: selectedXaiId,
          groups: xaiGroups,
          searchPlaceholder: 'Search xAI accounts...',
          onSelect: function (val) {
            modalState.selectedXaiId = String(val || '');
            renderXaiContent(body, footer, onAfterChange, true);
          }
        });
      }
    }));

    var listEl = document.createElement('div');
    listEl.className = 'agy-ga-list';
    var renderXaiList = selectedXaiId === ALL_ACCOUNTS_OPTION
      ? list
      : list.filter(function (item) { return item && item.id === selectedXaiId; });
    if (renderXaiList.length === 0) renderXaiList = list;
    renderXaiList.forEach(function (a) {
      var card = document.createElement('div');
      card.className = 'agy-ga-card' + (a.active ? ' active-bento' : '');
      var top = document.createElement('div');
      top.className = 'agy-ga-card-top';
      var left = document.createElement('div');
      left.style.display = 'flex';
      left.style.alignItems = 'center';
      left.style.gap = '10px';
      left.style.minWidth = '0';
      left.style.flex = '1 1 auto';
      var avatar = document.createElement('div');
      avatar.className = 'agy-ga-avatar sm ' + getAvatarToneClass(a);
      avatar.textContent = getAccountInitial(a);
      var info = document.createElement('div');
      info.style.minWidth = '0';
      info.style.flex = '1 1 auto';
      var nameEl = document.createElement('div');
      nameEl.className = 'agy-ga-email';
      nameEl.textContent = a.name || a.email || a.id;
      var metaEl = document.createElement('div');
      metaEl.className = 'agy-ga-meta';
      var metaBits = [a.authMode === 'oauth' ? 'OAuth 2.0' : 'API Key'];
      if (a.email) metaBits.push(a.email);
      if (a.authMode === 'oauth' && a.tokenExpiresAt) metaBits.push('Expires ' + String(a.tokenExpiresAt).slice(0, 16).replace('T', ' '));
      metaEl.textContent = metaBits.join(' • ');
      info.appendChild(nameEl);
      info.appendChild(metaEl);
      left.appendChild(avatar);
      left.appendChild(info);
      top.appendChild(left);

      var pills = document.createElement('div');
      pills.className = 'agy-ga-pills';
      pills.style.flexShrink = '0';
      var pill = document.createElement('span');
      pill.className = a.active ? 'agy-ga-pill active' : 'agy-ga-pill ok';
      pill.textContent = a.active ? 'Active' : 'Saved';
      pills.appendChild(pill);
      top.appendChild(pills);
      card.appendChild(top);

      var xq = a.quota;
      if (xq) {
        var xqBox = document.createElement('div');
        xqBox.className = 'agy-ga-quota-box';
        if (xq.ok) {
          var xqRow = document.createElement('div');
          xqRow.className = 'agy-ga-row';
          var xqLbl = document.createElement('span');
          xqLbl.className = 'agy-ga-hint';
          xqLbl.textContent = 'Prepaid Balance';
          var xqBal = document.createElement('span');
          var balUsd = typeof xq.prepaidBalanceUsd === 'number' ? xq.prepaidBalanceUsd : 0;
          xqBal.className = 'agy-ga-balance-val ' + (balUsd <= 0 ? 'err' : (balUsd < 5 ? 'warn' : 'ok'));
          xqBal.textContent = formatUsdValue(balUsd);
          xqRow.appendChild(xqLbl);
          xqRow.appendChild(xqBal);
          xqBox.appendChild(xqRow);
          if (xq.hasMonthSpend) {
            var xqSpend = document.createElement('div');
            xqSpend.className = 'agy-ga-hint';
            xqSpend.textContent = (xq.periodLabel || 'This Month') + ': ' + formatUsdValue(xq.monthSpendUsd);
            xqBox.appendChild(xqSpend);
          }
          if (xq.usageError) {
            var xqUErr = document.createElement('div');
            xqUErr.className = 'agy-ga-hint';
            xqUErr.textContent = xq.usageError;
            xqBox.appendChild(xqUErr);
          }
        } else {
          var xqErr = document.createElement('div');
          xqErr.className = 'agy-ga-hint';
          xqErr.textContent = xq.error || 'Unable to load xAI balance.';
          xqBox.appendChild(xqErr);
        }
        card.appendChild(xqBox);
      } else if (!a.teamId || !a.hasManagementKey) {
        var xqHint = document.createElement('div');
        xqHint.className = 'agy-ga-hint';
        xqHint.textContent = 'Optional: add Team ID & Management API Key (management-api.x.ai) to display prepaid balance.';
        card.appendChild(xqHint);
      }

      if (modalState.xaiBillingEditId === a.id) {
        var xEd = document.createElement('div');
        xEd.className = 'agy-ga-quota-box';
        var xTeamIn = document.createElement('input');
        xTeamIn.type = 'text';
        xTeamIn.className = 'agy-ga-input';
        xTeamIn.placeholder = 'xAI Team ID (from console.x.ai)';
        xTeamIn.value = a.teamId || '';
        xTeamIn.autocomplete = 'off';
        var xKeyIn = document.createElement('input');
        xKeyIn.type = 'password';
        xKeyIn.className = 'agy-ga-input';
        xKeyIn.placeholder = a.hasManagementKey ? 'Management API Key (leave blank to keep saved)' : 'Management API Key';
        xKeyIn.autocomplete = 'off';
        var xEdHint = document.createElement('div');
        xEdHint.className = 'agy-ga-hint';
        xEdHint.textContent = 'Uses the official xAI Management API (management-api.x.ai) only. Tap Clear to remove saved billing settings.';
        var xEdActions = document.createElement('div');
        xEdActions.className = 'agy-ga-actions';
        var xSaveBill = document.createElement('button');
        xSaveBill.type = 'button';
        xSaveBill.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
        xSaveBill.textContent = 'Save Billing';
        xSaveBill.addEventListener('click', function () {
          var tv = xTeamIn.value.trim();
          var kv = xKeyIn.value.trim();
          xKeyIn.value = '';
          if (!tv || (!kv && !a.hasManagementKey)) {
            xEdHint.textContent = 'Enter both Team ID and Management API Key first.';
            return;
          }
          try {
            if (window.Android && typeof window.Android.saveXaiBillingConfig === 'function') {
              var ok = window.Android.saveXaiBillingConfig(getBridgeToken(), a.id, kv, tv);
              if (ok && (kv || a.hasManagementKey) && window.Android && typeof window.Android.syncXaiQuota === 'function') {
                window.Android.syncXaiQuota(getBridgeToken(), a.id);
              }
            }
          } catch (_) {}
          modalState.xaiBillingEditId = '';
          lastRenderedXaiSig = '';
          if (typeof onAfterChange === 'function') onAfterChange();
        });
        var xClearBill = document.createElement('button');
        xClearBill.type = 'button';
        xClearBill.className = 'agy-ga-btn agy-ga-btn-danger agy-ga-btn-sm';
        xClearBill.textContent = 'Clear';
        xClearBill.addEventListener('click', function () {
          xKeyIn.value = '';
          try {
            if (window.Android && typeof window.Android.saveXaiBillingConfig === 'function') {
              window.Android.saveXaiBillingConfig(getBridgeToken(), a.id, '', '');
            }
          } catch (_) {}
          modalState.xaiBillingEditId = '';
          lastRenderedXaiSig = '';
          if (typeof onAfterChange === 'function') onAfterChange();
        });
        xEdActions.appendChild(xSaveBill);
        xEdActions.appendChild(xClearBill);
        xEd.appendChild(xTeamIn);
        xEd.appendChild(xKeyIn);
        xEd.appendChild(xEdHint);
        xEd.appendChild(xEdActions);
        card.appendChild(xEd);
      }

      var actions = document.createElement('div');
      actions.className = 'agy-ga-actions';
      if (a.teamId || a.hasManagementKey) {
        var syncXaiBtn = document.createElement('button');
        syncXaiBtn.type = 'button';
        syncXaiBtn.className = 'agy-ga-btn agy-ga-btn-sm';
        syncXaiBtn.textContent = 'Sync Balance';
        syncXaiBtn.addEventListener('click', function () {
          syncXaiBtn.disabled = true;
          syncXaiBtn.textContent = 'Syncing...';
          try {
            if (window.Android && typeof window.Android.syncXaiQuota === 'function') {
              window.Android.syncXaiQuota(getBridgeToken(), a.id);
            }
          } catch (_) {}
          setTimeout(function () { syncXaiBtn.disabled = false; syncXaiBtn.textContent = 'Sync Balance'; }, 3000);
        });
        actions.appendChild(syncXaiBtn);
      }
      var billToggleBtn = document.createElement('button');
      billToggleBtn.type = 'button';
      billToggleBtn.className = 'agy-ga-btn agy-ga-btn-sm';
      billToggleBtn.textContent = modalState.xaiBillingEditId === a.id ? 'Close Billing' : 'Billing & Quota';
      billToggleBtn.addEventListener('click', function () {
        modalState.xaiBillingEditId = modalState.xaiBillingEditId === a.id ? '' : a.id;
        lastRenderedXaiSig = '';
        if (typeof onAfterChange === 'function') onAfterChange();
      });
      actions.appendChild(billToggleBtn);
      if (!a.active) {
        var useBtn = document.createElement('button');
        useBtn.type = 'button';
        useBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
        useBtn.textContent = 'Use Now';
        useBtn.addEventListener('click', function () {
          useBtn.disabled = true;
          useBtn.textContent = 'Switching...';
          try {
            if (window.Android && typeof window.Android.switchXaiAccount === 'function') {
              window.Android.switchXaiAccount(getBridgeToken(), a.id);
            }
          } catch (_) {}
          lastRenderedXaiSig = '';
          if (typeof onAfterChange === 'function') onAfterChange();
        });
        actions.appendChild(useBtn);
      }
      var rmBtn = document.createElement('button');
      rmBtn.type = 'button';
      rmBtn.className = 'agy-ga-btn agy-ga-btn-danger agy-ga-btn-sm';
      rmBtn.textContent = 'Remove';
      rmBtn.addEventListener('click', function () {
        rmBtn.disabled = true;
        try {
          if (window.Android && typeof window.Android.removeXaiAccount === 'function') {
            window.Android.removeXaiAccount(getBridgeToken(), a.id);
          }
        } catch (_) {}
        if (modalState.selectedXaiId === a.id) modalState.selectedXaiId = '';
        lastRenderedXaiSig = '';
        if (typeof onAfterChange === 'function') onAfterChange();
      });
      actions.appendChild(rmBtn);
      card.appendChild(actions);
      listEl.appendChild(card);
    });
    body.appendChild(listEl);
  }

  // API Key form
  var formCard = document.createElement('div');
  formCard.className = 'agy-ga-card';
  var keyInput = document.createElement('input');
  keyInput.type = 'password';
  keyInput.className = 'agy-ga-input';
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
  formCard.appendChild(keyInput);
  formCard.appendChild(labelInput);
  formCard.appendChild(formStatus);
  formCard.appendChild(formActions);

  // Official OAuth 2.0 + PKCE form
  var oauthCard = document.createElement('div');
  oauthCard.className = 'agy-ga-card';
  var optTitle = document.createElement('div');
  optTitle.className = 'agy-ga-meta';
  optTitle.style.marginBottom = '6px';
  optTitle.textContent = 'Official OAuth 2.0 + PKCE (User-Registered xAI OAuth App)';
  var cidInput = document.createElement('input');
  cidInput.type = 'text';
  cidInput.className = 'agy-ga-input';
  cidInput.placeholder = 'OAuth Client ID (oauth_client_...)';
  cidInput.autocomplete = 'off';
  var csecInput = document.createElement('input');
  csecInput.type = 'password';
  csecInput.className = 'agy-ga-input';
  csecInput.placeholder = 'Optional Client Secret (public PKCE clients leave blank)';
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
  oauthCard.appendChild(optTitle);
  oauthCard.appendChild(cidInput);
  oauthCard.appendChild(csecInput);
  oauthCard.appendChild(scopesInput);
  oauthCard.appendChild(portInput);
  oauthCard.appendChild(oauthStatus);
  oauthCard.appendChild(oauthBtn);

  if (modalState.xaiStatusMsg) {
    var stMsg = String(modalState.xaiStatusMsg);
    var stCls = 'agy-ga-status ' + (modalState.xaiStatusKind === 'ok' ? 'ok' : 'err');
    if (modalState.xaiStatusTarget === 'oauth') {
      oauthStatus.className = stCls;
      oauthStatus.textContent = stMsg;
      oauthStatus.style.display = 'block';
    } else {
      formStatus.className = stCls;
      formStatus.textContent = stMsg;
      formStatus.style.display = 'block';
    }
  }

  body.appendChild(formCard);
  body.appendChild(oauthCard);

  var footerRight = document.createElement('div');
  footerRight.className = 'agy-ga-hint';
  footerRight.textContent = (st && st.ok === false)
    ? 'Bridge unavailable'
    : (list.length === 1 ? '1 account' : (list.length + ' accounts'));
  footer.appendChild(footerRight);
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
  closeBtn.className = 'agy-ga-btn agy-ga-btn-sm';
  closeBtn.textContent = 'Close';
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

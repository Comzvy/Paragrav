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

function closeGoogleAccountsModal() {
  modalState.isOpen = false;
  modalState.isActionPending = false;
  lastRenderedModalSig = '';
  closeGaAccountPicker({ force: true });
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
      accounts: Array.isArray(data && data.accounts) ? data.accounts : []
    });
  } catch (_) {
    return '';
  }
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

  // Picker Slot + Accounts list
  if (data && data.ok !== false && accounts.length > 0) {
    var selectedGoogleId = resolveDisplayedAccountId(modalState.selectedGoogleId, accounts, data.activeAccountId);
    modalState.selectedGoogleId = selectedGoogleId;
    var selectedGoogleAcct = null;
    var googlePickerItems = [];
    for (var gi = 0; gi < accounts.length; gi++) {
      var gaItem = accounts[gi];
      if (!gaItem) continue;
      if (gaItem.id === selectedGoogleId) selectedGoogleAcct = gaItem;
      var gaSubParts = [gaItem.active ? 'Active' : 'Saved'];
      if (gaItem.planName) gaSubParts.push(gaItem.planName);
      if (gaItem.quotaSummary) gaSubParts.push(gaItem.quotaSummary);
      googlePickerItems.push({
        value: gaItem.id,
        label: gaItem.email || gaItem.displayName || gaItem.id,
        sub: gaSubParts.join(' • ') || 'OAuth token saved',
        badge: gaItem.active ? 'Active' : 'Saved',
        badgeCls: gaItem.active ? 'agy-ga-pill active' : 'agy-ga-pill ok'
      });
    }
    var googleSelectedLabel = selectedGoogleId === ALL_ACCOUNTS_OPTION
      ? ('All Accounts (' + accounts.length + ')')
      : (selectedGoogleAcct ? (selectedGoogleAcct.email || selectedGoogleAcct.displayName || selectedGoogleAcct.id) : 'Select account');
    var googleGroups = [
      {
        label: 'View',
        items: [{
          value: ALL_ACCOUNTS_OPTION,
          label: 'Show All Accounts (' + accounts.length + ')',
          sub: 'Display all saved accounts below'
        }]
      },
      {
        label: 'Google Account',
        items: googlePickerItems
      }
    ];
    body.appendChild(createGaAccountPickerSlot({
      title: 'Account — View & Switch',
      badgeText: 'Google Account',
      badgeCls: 'google',
      selectedLabel: googleSelectedLabel,
      onClick: function () {
        openGaAccountPicker({
          title: 'Select Google Account',
          subtitle: 'View or switch which saved Google account is displayed',
          value: selectedGoogleId,
          groups: googleGroups,
          searchPlaceholder: 'Search Google accounts...',
          onSelect: function (val) {
            modalState.selectedGoogleId = String(val || '');
            renderModalContent(body, footer, true);
          }
        });
      }
    }));
  } else if (accounts.length === 0) {
    modalState.selectedGoogleId = '';
  }

  var list = document.createElement('div');
  list.className = 'agy-ga-list';

  if (data && data.ok === false) {
    var errCard = document.createElement('div');
    errCard.className = 'agy-ga-status err';
    errCard.textContent = (data.error ? (data.error + ' — ') : '') +
      'Unable to read saved accounts. Force-close and reopen Paragrav to reconnect the native bridge.';
    list.appendChild(errCard);
  } else if (accounts.length === 0) {
    var empty = document.createElement('div');
    empty.className = 'agy-ga-section agy-ga-hint';
    empty.textContent = 'No accounts signed in. Paragrav works without Google login using BYOK (Settings -> AI Models & API Keys), or tap "+ Add Account" below to sign in.';
    list.appendChild(empty);
  } else if (modalState.selectedGoogleId === ALL_ACCOUNTS_OPTION) {
    for (var i = 0; i < accounts.length; i++) {
      list.appendChild(buildAccountCard(accounts[i], i, accounts.length, body, footer));
    }
  } else {
    for (var sIdx = 0; sIdx < accounts.length; sIdx++) {
      if (accounts[sIdx] && accounts[sIdx].id === modalState.selectedGoogleId) {
        list.appendChild(buildAccountCard(accounts[sIdx], 0, 1, body, footer));
        break;
      }
    }
  }
  body.appendChild(list);

  // Footer
  var footerLeft = document.createElement('div');
  footerLeft.className = 'agy-ga-actions';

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
    if (!isEmbedded) {
      closeGoogleAccountsModal();
    }
  });

  footerLeft.appendChild(addBtn);

  if (data.hasDiskToken) {
    var byokBtn = document.createElement('button');
    byokBtn.type = 'button';
    byokBtn.className = 'agy-ga-btn';
    byokBtn.textContent = 'Use BYOK Only';
    byokBtn.title = 'Disconnect Google login (account stays saved) and use your own API keys';
    byokBtn.addEventListener('click', function () {
      modalState.isActionPending = true;
      byokBtn.disabled = true;
      byokBtn.textContent = 'Switching...';
      callBridge('enterLocalByokMode');
      if (!isEmbedded) {
        closeGoogleAccountsModal();
      } else {
        invalidateAccountsCache();
        renderModalContent(body, footer, true);
      }
    });
    footerLeft.appendChild(byokBtn);
  }

  var footerRight = document.createElement('div');
  footerRight.className = 'agy-ga-hint';
  footerRight.textContent = (data && data.ok === false)
    ? 'Bridge unavailable'
    : (accounts.length === 1 ? '1 account' : (accounts.length + ' accounts'));

  footer.appendChild(footerLeft);
  footer.appendChild(footerRight);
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
      card.className = 'agy-ga-card' + (a.active ? ' active-acct' : '');

      var top = document.createElement('div');
      top.className = 'agy-ga-row';

      var info = document.createElement('div');
      info.style.minWidth = '0';
      info.style.flex = '1 1 200px';
      var nameEl = document.createElement('div');
      nameEl.className = 'agy-ga-email';
      nameEl.textContent = a.name || a.email || a.id;
      var metaEl = document.createElement('div');
      metaEl.className = 'agy-ga-meta';
      metaEl.textContent = a.email || (a.userId ? ('ID: ' + a.userId) : 'CommandCode account');
      info.appendChild(nameEl);
      info.appendChild(metaEl);
      top.appendChild(info);

      var pills = document.createElement('div');
      pills.className = 'agy-ga-pills';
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
  footerLeft.appendChild(addBtn);

  var footerRight = document.createElement('div');
  footerRight.className = 'agy-ga-hint';
  footerRight.textContent = (st && st.ok === false)
    ? 'Bridge unavailable'
    : (list.length === 1 ? '1 account' : (list.length + ' accounts'));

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
      card.className = 'agy-ga-card' + (a.active ? ' active-acct' : '');

      var top = document.createElement('div');
      top.className = 'agy-ga-card-top';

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
      top.appendChild(info);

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

/**
 * patches/google_accounts/modal.js - Google Accounts & Auto-Switch management modal
 * with clean View-Usage-style per-model remaining quota breakdown.
 */

var MODAL_ID = 'agy-google-accounts-modal';
var activeGaSwipeCtrl = null;
var lastRenderedModalSig = '';
var lastRenderedCcSig = '';

function closeGoogleAccountsModal() {
  modalState.isOpen = false;
  modalState.isActionPending = false;
  lastRenderedModalSig = '';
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

  // Accounts list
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
  } else {
    for (var i = 0; i < accounts.length; i++) {
      list.appendChild(buildAccountCard(accounts[i], i, accounts.length, body, footer));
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
    var empty = document.createElement('div');
    empty.className = 'agy-ga-section agy-ga-hint';
    empty.textContent = 'No CommandCode accounts saved. Tap "+ Add CommandCode" below to sign in with browser.';
    body.appendChild(empty);
  } else {
    var listEl = document.createElement('div');
    listEl.className = 'agy-ga-list';
    list.forEach(function (a) {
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
    var empty = document.createElement('div');
    empty.className = 'agy-ga-section agy-ga-hint';
    empty.textContent = 'No OpenCode accounts saved. Enter an OpenCode Console API key below, open Console to create one, or import ~/.local/share/opencode/auth.json.';
    body.appendChild(empty);
  } else {
    var listEl = document.createElement('div');
    listEl.className = 'agy-ga-list';
    list.forEach(function (a) {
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
      metaEl.textContent = a.email || (a.userId ? ('ID: ' + a.userId) : 'OpenCode account');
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
  keyInput.placeholder = 'OPENCODE_API_KEY (sk-...) — optional for free models';
  keyInput.autocomplete = 'off';
  keyInput.style.width = '100%';
  keyInput.style.marginBottom = '8px';
  var labelInput = document.createElement('input');
  labelInput.type = 'text';
  labelInput.placeholder = 'Optional label (e.g. Work / Personal)';
  labelInput.autocomplete = 'off';
  labelInput.style.width = '100%';
  labelInput.style.marginBottom = '8px';
  var formActions = document.createElement('div');
  formActions.className = 'agy-ga-actions';
  var saveBtn = document.createElement('button');
  saveBtn.type = 'button';
  saveBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
  saveBtn.textContent = 'Validate & Save';
  saveBtn.addEventListener('click', function () {
    var key = keyInput.value.trim();
    if (!key) return;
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
  var freeBtn = document.createElement('button');
  freeBtn.type = 'button';
  freeBtn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
  freeBtn.textContent = 'Use Free Models (No Key)';
  freeBtn.addEventListener('click', function () {
    freeBtn.disabled = true;
    freeBtn.textContent = 'Enabling...';
    try {
      if (window.Android && typeof window.Android.addOpenCodeApiKey === 'function') {
        window.Android.addOpenCodeApiKey(getBridgeToken(), 'public', 'OpenCode Free Models');
      }
    } catch (_) {}
    lastRenderedOcSig = '';
    if (typeof onAfterChange === 'function') onAfterChange();
  });
  formActions.appendChild(freeBtn);
  formActions.appendChild(saveBtn);
  formActions.appendChild(consoleBtn);
  if (st && st.hasLocalAuthFile && window.Android && typeof window.Android.importOpenCodeAuthFile === 'function') {
    var importBtn = document.createElement('button');
    importBtn.type = 'button';
    importBtn.className = 'agy-ga-btn agy-ga-btn-sm';
    importBtn.textContent = 'Import auth.json';
    importBtn.addEventListener('click', function () {
      importBtn.disabled = true;
      importBtn.textContent = 'Importing...';
      try {
        window.Android.importOpenCodeAuthFile(getBridgeToken());
      } catch (_) {}
    });
    formActions.appendChild(importBtn);
  }
  formCard.appendChild(keyInput);
  formCard.appendChild(labelInput);
  formCard.appendChild(formActions);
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
  sub.textContent = 'Use OpenCode free-tier models with no API key, or add your OpenCode Console API key and switch between multiple OpenCode accounts.';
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

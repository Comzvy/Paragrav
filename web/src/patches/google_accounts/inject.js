/**
 * patches/google_accounts/inject.js - Injects Google Accounts card into Settings -> Account,
 * Saved Accounts button on Login/Welcome screen, and compact floating Add/Switching banner.
 */

var GA_CARD_MARKER = 'data-agy-google-accounts-card';
var GA_LOGIN_BTN_MARKER = 'data-agy-google-accounts-login-btn';
var GA_BANNER_ID = 'agy-google-accounts-banner';
var GA_INLINE_STYLE_ID = 'agy-google-accounts-inline-styles';
var pendingBannerPollTimer = 0;
var embeddedAccountState = { root: null, tab: 'google', body: null, footer: null, providerSlotHost: null };

function ensureGaInlineStyles() {
  if (typeof document === 'undefined') return;
  if (document.getElementById(GA_STYLE_ID)) return;
  if (typeof isNativeGoogleAccountsSheetSupported !== 'function' || !isNativeGoogleAccountsSheetSupported()) {
    ensureGaStyles();
    return;
  }
  if (document.getElementById(GA_INLINE_STYLE_ID)) return;
  var style = document.createElement('style');
  style.id = GA_INLINE_STYLE_ID;
  style.textContent = [
    '.agy-ga-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; }',
    '.agy-ga-inline-card {',
    '  width: 100%; box-sizing: border-box;',
    '  border: 1px solid var(--card-border, var(--border, rgba(128,128,128,0.22)));',
    '  border-radius: 24px; padding: 14px 16px;',
    '  background: var(--card, #1e1f20);',
    '  display: flex; flex-direction: column; gap: 8px;',
    '}',
    '.agy-ga-hint { font-size: var(--text-xs, 11px); color: var(--muted-foreground, #8e8e93); line-height: 1.4; }',
    '.agy-ga-actions { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }',
    '.agy-ga-btn {',
    '  height: 34px; padding: 0 14px; border-radius: 9999px;',
    '  font-size: var(--text-sm, 12px); font-weight: 600; line-height: 1.25;',
    '  font-family: inherit; cursor: pointer; box-sizing: border-box; flex-shrink: 0;',
    '  border: 1px solid var(--card-border, var(--border, rgba(128,128,128,0.26)));',
    '  background: var(--secondary, rgba(128,128,128,0.14)); color: var(--foreground, inherit);',
    '  display: inline-flex; align-items: center; justify-content: center; gap: 5px;',
    '  white-space: nowrap;',
    '}',
    '.agy-ga-btn:disabled { opacity: 0.48; cursor: not-allowed; }',
    '.agy-ga-btn-primary { background: var(--primary, #007acc); color: var(--primary-foreground, #ffffff); border-color: var(--primary, #007acc); }',
    '.agy-ga-btn-sm { height: 30px; padding: 0 12px; font-size: var(--text-xs, 11.5px); border-radius: 9999px; }',
    '.agy-ga-login-btn-full { width: 100%; height: 42px; padding: 0 16px; border-radius: 9999px; font-size: var(--text-sm, 13px); margin-top: 2px; }',
    '.agy-ga-banner {',
    '  position: fixed; top: calc(env(safe-area-inset-top, 0px) + 10px);',
    '  left: 12px; right: 12px; margin: 0 auto; max-width: 400px; z-index: 99997; box-sizing: border-box;',
    '  background: var(--card, #1e1f20); color: var(--foreground, #f4f4f5);',
    '  border: 1px solid var(--card-border, var(--primary, #007acc));',
    '  border-radius: 9999px; padding: 6px 8px 6px 14px; box-shadow: 0 6px 20px rgba(0, 0, 0, 0.28);',
    '  display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: nowrap;',
    '}',
    '.agy-ga-banner-left { display: flex; align-items: center; gap: 7px; min-width: 0; flex: 1; }',
    '.agy-ga-banner-dot { width: 7px; height: 7px; border-radius: 50%; flex-shrink: 0; background: var(--primary, #007acc); }',
    '.agy-ga-banner-text { font-size: 12px; font-weight: 500; line-height: 1.25; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }',
    '@media (pointer: coarse) { .agy-ga-btn:not(.agy-ga-btn-sm) { min-height: 36px; } .agy-ga-btn-sm { min-height: 32px; } .agy-ga-login-btn-full { min-height: 44px; } }'
  ].join('\n');
  (document.head || document.documentElement).appendChild(style);
}

function getCommandCodeCount() {
  try {
    if (typeof normalizeCommandCodeAccounts === 'function' && typeof fetchCommandCodeState === 'function') {
      return normalizeCommandCodeAccounts(fetchCommandCodeState()).length;
    }
  } catch (_) {}
  return 0;
}

function getOpenCodeCount() {
  try {
    if (typeof normalizeOpenCodeAccounts === 'function' && typeof fetchOpenCodeState === 'function') {
      return normalizeOpenCodeAccounts(fetchOpenCodeState()).length;
    }
  } catch (_) {}
  return 0;
}

function getXaiCount() {
  try {
    if (typeof normalizeXaiAccounts === 'function' && typeof fetchXaiState === 'function') {
      return normalizeXaiAccounts(fetchXaiState()).length;
    }
  } catch (_) {}
  return 0;
}

function getSummaryText(data) {
  if (data && data.ok === false) {
    return 'Unable to read Account (bridge unavailable). Reopen the app to reconnect.';
  }
  var accounts = Array.isArray(data.accounts) ? data.accounts : [];
  var ccCount = getCommandCodeCount();
  var ccSuffix = ccCount > 0 ? (' • CommandCode: ' + ccCount) : '';
  if (accounts.length === 0) {
    return 'Optional — App works without Google login via BYOK. Tap Manage Account to sign in.' + ccSuffix;
  }
  var active = null;
  for (var i = 0; i < accounts.length; i++) {
    if (accounts[i].active) active = accounts[i];
  }
  if (!active) {
    return 'No account active (BYOK mode) — ' + accounts.length + ' saved' + ccSuffix;
  }
  var activeLabel = active.email || active.id;
  return 'Active: ' + activeLabel + ' (' + accounts.length + (accounts.length === 1 ? ' account)' : ' accounts)') + ccSuffix;
}

function createInlineGoogleAccountsCard() {
  ensureGaInlineStyles();
  var data = fetchAccountsState();
  var card = document.createElement('div');
  card.className = 'agy-ga-inline-card';
  card.setAttribute(GA_CARD_MARKER, '1');

  var top = document.createElement('div');
  top.className = 'agy-ga-row';
  top.style.gap = '10px';

  var info = document.createElement('div');
  info.style.flex = '1 1 220px';
  info.style.minWidth = '0';

  var title = document.createElement('div');
  title.style.fontSize = 'var(--text-sm, 12px)';
  title.style.fontWeight = '600';
  title.textContent = 'Account';

  var desc = document.createElement('div');
  desc.className = 'agy-ga-hint';
  desc.style.marginTop = '2px';
  desc.setAttribute('data-agy-ga-summary', '1');
  desc.textContent = getSummaryText(data);

  info.appendChild(title);
  info.appendChild(desc);

  var btnWrap = document.createElement('div');
  btnWrap.className = 'agy-ga-actions';

  var manageBtn = document.createElement('button');
  manageBtn.type = 'button';
  manageBtn.className = 'agy-ga-btn agy-ga-btn-primary';
  manageBtn.textContent = 'Manage Account';
  manageBtn.addEventListener('click', function () {
    if (typeof openFullScreenAccountMenu === 'function' && openFullScreenAccountMenu()) return;
    openGoogleAccountsModal();
  });

  btnWrap.appendChild(manageBtn);

  top.appendChild(info);
  top.appendChild(btnWrap);
  card.appendChild(top);
  return card;
}

function findSettingsStack(el) {
  var cur = el;
  while (cur && cur !== document.body) {
    var cls = typeof cur.className === 'string' ? cur.className : '';
    if (cls.indexOf('flex-col') !== -1 && (cls.indexOf('gap-8') !== -1 || cls.indexOf('max-w-2xl') !== -1)) {
      return cur;
    }
    cur = cur.parentElement;
  }
  return null;
}

function stopPendingBannerPoll() {
  if (pendingBannerPollTimer) {
    clearInterval(pendingBannerPollTimer);
    pendingBannerPollTimer = 0;
  }
}

function startPendingBannerPoll() {
  if (pendingBannerPollTimer) return;
  pendingBannerPollTimer = setInterval(function () {
    if (typeof document === 'undefined' || !document.getElementById(GA_BANNER_ID)) {
      stopPendingBannerPoll();
      return;
    }
    if (document.visibilityState !== 'hidden') {
      refreshGoogleAccountsUi(true);
    }
  }, 2000);
}

function updateFloatingBanner(data) {
  var existing = document.getElementById(GA_BANNER_ID);
  var showPending = !!(data && data.pendingAddAccount);

  if (!showPending) {
    stopPendingBannerPoll();
    if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
    return;
  }
  startPendingBannerPoll();

  ensureGaInlineStyles();
  if (!existing) {
    existing = document.createElement('div');
    existing.id = GA_BANNER_ID;
    existing.className = 'agy-ga-banner';
    document.body.appendChild(existing);
  } else if (existing.getAttribute('data-agy-ga-banner-rendered') === '1') {
    return;
  }
  existing.setAttribute('data-agy-ga-banner-rendered', '1');
  existing.innerHTML = '';

  var left = document.createElement('div');
  left.className = 'agy-ga-banner-left';

  var dot = document.createElement('span');
  dot.className = 'agy-ga-banner-dot';

  var txt = document.createElement('span');
  txt.className = 'agy-ga-banner-text';
  txt.textContent = 'Adding account';

  left.appendChild(dot);
  left.appendChild(txt);
  existing.appendChild(left);

  var cancelBtn = document.createElement('button');
  cancelBtn.type = 'button';
  cancelBtn.className = 'agy-ga-btn agy-ga-btn-sm';
  cancelBtn.textContent = 'Cancel & Restore';
  cancelBtn.addEventListener('click', function () {
    cancelBtn.disabled = true;
    cancelBtn.textContent = 'Restoring...';
    callBridge('cancelAddGoogleAccount');
  });
  existing.appendChild(cancelBtn);
}

function syncLoginAccountButtons(data) {
  var savedCount = Array.isArray(data && data.accounts) ? data.accounts.length : 0;
  var shouldShow = savedCount > 0 && !(data && data.pendingAddAccount);
  var existingBtns = document.querySelectorAll('[' + GA_LOGIN_BTN_MARKER + ']');
  if (!shouldShow) {
    for (var k = 0; k < existingBtns.length; k++) {
      if (existingBtns[k] && existingBtns[k].parentNode) {
        existingBtns[k].parentNode.removeChild(existingBtns[k]);
      }
    }
    return;
  }
  var label = 'Saved Accounts (' + savedCount + ')';
  for (var m = 0; m < existingBtns.length; m++) {
    if (existingBtns[m] && existingBtns[m].textContent !== label) {
      existingBtns[m].textContent = label;
    }
  }
}

function updateEmbeddedAccountTabs() {
  if (!embeddedAccountState.root || !embeddedAccountState.root.isConnected || !embeddedAccountState.providerSlotHost) return;
  var data = fetchAccountsState();
  var gCount = Array.isArray(data && data.accounts) ? data.accounts.length : 0;
  var cCount = getCommandCodeCount();
  var ocCount = getOpenCodeCount();
  var xaiCount = getXaiCount();
  var tab = embeddedAccountState.tab || 'google';
  var ccState = (tab === 'commandcode' && typeof fetchCommandCodeState === 'function') ? fetchCommandCodeState() : null;
  var ocState = (tab === 'opencode' && typeof fetchOpenCodeState === 'function') ? fetchOpenCodeState() : null;
  var xaiState = (tab === 'xai' && typeof fetchXaiState === 'function') ? fetchXaiState() : null;
  var activeLabel = tab === 'xai'
    ? ('xAI / Grok (' + xaiCount + ')')
    : (tab === 'opencode'
      ? ('OpenCode (' + ocCount + ')')
      : (tab === 'commandcode' ? ('CommandCode (' + cCount + ')') : ('Google (' + gCount + ')')));
  var activeDotCls = tab === 'xai' ? 'xai' : (tab === 'opencode' ? 'oc' : (tab === 'commandcode' ? 'cc' : 'google'));
  var metaText = '';
  var addDisabled = false;
  if (tab === 'google') {
    if (data && data.pendingAddAccount) {
      metaText = 'Adding account...';
      addDisabled = true;
    } else if (data && data.ok === false) {
      metaText = 'Bridge unavailable';
      addDisabled = true;
    } else if (!data.hasDiskToken && gCount > 0) {
      metaText = 'BYOK Only • ' + gCount + ' saved';
    } else {
      metaText = gCount > 0 ? (gCount + ' saved') : 'Not connected';
    }
  } else if (tab === 'commandcode') {
    if (ccState && ccState.loginInProgress) {
      metaText = 'Signing in...';
      addDisabled = true;
    } else if (ccState && ccState.ok === false) {
      metaText = 'Bridge unavailable';
      addDisabled = true;
    } else {
      metaText = cCount > 0 ? (cCount + ' saved') : 'Not connected';
    }
  } else if (tab === 'xai') {
    if (xaiState && xaiState.loginInProgress) {
      metaText = 'Signing in...';
      addDisabled = true;
    } else if (xaiState && xaiState.ok === false) {
      metaText = 'Bridge unavailable';
      addDisabled = true;
    } else {
      metaText = xaiCount > 0 ? (xaiCount + ' saved') : 'Not connected';
    }
  } else {
    if (ocState && ocState.loginInProgress) {
      metaText = 'Signing in...';
      addDisabled = true;
    } else if (ocState && ocState.ok === false) {
      metaText = 'Bridge unavailable';
      addDisabled = true;
    } else {
      metaText = ocCount > 0 ? (ocCount + ' saved') : 'Not connected';
    }
  }
  var providerItems = [
    {
      value: 'google',
      label: 'Google (' + gCount + ')',
      sub: 'Google OAuth accounts & model quotas',
      badge: gCount > 0 ? (gCount + ' saved') : 'Empty',
      badgeCls: gCount > 0 ? 'agy-ga-pill ok' : 'agy-ga-pill off'
    },
    {
      value: 'commandcode',
      label: 'CommandCode (' + cCount + ')',
      sub: 'Multi-account CommandCode browser sign-in',
      badge: cCount > 0 ? (cCount + ' saved') : 'Empty',
      badgeCls: cCount > 0 ? 'agy-ga-pill ok' : 'agy-ga-pill off'
    },
    {
      value: 'opencode',
      label: 'OpenCode (' + ocCount + ')',
      sub: 'OpenCode Console API keys & accounts',
      badge: ocCount > 0 ? (ocCount + ' saved') : 'Empty',
      badgeCls: ocCount > 0 ? 'agy-ga-pill ok' : 'agy-ga-pill off'
    },
    {
      value: 'xai',
      label: 'xAI / Grok (' + xaiCount + ')',
      sub: 'Official xAI API keys & OAuth 2.0 PKCE accounts',
      badge: xaiCount > 0 ? (xaiCount + ' saved') : 'Empty',
      badgeCls: xaiCount > 0 ? 'agy-ga-pill ok' : 'agy-ga-pill off'
    }
  ];
  embeddedAccountState.providerSlotHost.innerHTML = '';
  embeddedAccountState.providerSlotHost.appendChild(createGaProviderToolbar({
    metaText: metaText,
    providerLabel: activeLabel,
    providerDotCls: activeDotCls,
    onSelectProvider: function () {
      openGaAccountPicker({
        title: 'Select Account Provider',
        subtitle: 'Choose which account provider to manage',
        value: tab,
        searchable: false,
        groups: [{ label: 'Providers', items: providerItems }],
        onSelect: function (val) {
          embeddedAccountState.tab = String(val || 'google');
          if (typeof modalState === 'object' && modalState) modalState.pendingRemoveId = '';
          if (typeof modalState === 'object' && modalState) modalState.statusMsg = '';
          if (typeof modalState === 'object' && modalState) modalState.statusKind = '';
          renderEmbeddedAccountActive(embeddedAccountState.tab === 'google');
        }
      });
    },
    addDisabled: addDisabled,
    onAdd: function () {
      if (tab === 'google') {
        if (data && (data.pendingAddAccount || data.ok === false)) return;
        if (typeof modalState === 'object' && modalState) modalState.isActionPending = true;
        callBridge('beginAddGoogleAccount');
      } else if (tab === 'commandcode') {
        if (ccState && ccState.loginInProgress) return;
        try {
          if (window.Android && typeof window.Android.beginCommandCodeLogin === 'function') {
            window.Android.beginCommandCodeLogin(getBridgeToken());
          }
        } catch (_) {}
      } else {
        var body = embeddedAccountState.body;
        if (!body) return;
        var input = body.querySelector('input[type="password"]') || body.querySelector('.agy-ga-input');
        if (input && typeof input.focus === 'function') {
          try {
            input.scrollIntoView({ behavior: 'smooth', block: 'center' });
          } catch (_) {}
          input.focus();
        }
      }
    }
  }));
}

function renderEmbeddedAccountActive(forceQuota) {
  if (!embeddedAccountState.root || !embeddedAccountState.root.isConnected) return;
  updateEmbeddedAccountTabs();
  var body = embeddedAccountState.body;
  var footer = embeddedAccountState.footer;
  if (!body || !footer) return;
  if (embeddedAccountState.tab === 'xai') {
    renderXaiContent(body, footer, function () {
      invalidateAccountsCache();
      renderEmbeddedAccountActive(false);
    }, true);
  } else if (embeddedAccountState.tab === 'opencode') {
    renderOpenCodeContent(body, footer, function () {
      invalidateAccountsCache();
      renderEmbeddedAccountActive(false);
    }, true);
  } else if (embeddedAccountState.tab === 'commandcode') {
    renderCommandCodeContent(body, footer, function () {
      invalidateAccountsCache();
      renderEmbeddedAccountActive(false);
    }, true);
  } else {
    renderModalContent(body, footer, true);
    if (forceQuota && typeof refreshLiveQuota === 'function') {
      refreshLiveQuota(true);
    }
  }
}

function refreshGoogleAccountsUi(forceRefresh) {
  try {
    var data = fetchAccountsState(!!forceRefresh);
    var summaryEls = document.querySelectorAll('[data-agy-ga-summary]');
    var text = getSummaryText(data);
    for (var i = 0; i < summaryEls.length; i++) {
      if (summaryEls[i].textContent !== text) {
        summaryEls[i].textContent = text;
      }
    }
    syncLoginAccountButtons(data);
    updateFloatingBanner(data);
    if (modalState.isOpen && !modalState.isActionPending) {
      var modalEl = document.getElementById(MODAL_ID);
      if (modalEl) {
        var b = modalEl.querySelector('.agy-ga-body');
        var f = modalEl.querySelector('.agy-ga-footer');
        if (b && f) renderModalContent(b, f, false);
      }
    }
    if (embeddedAccountState.root && embeddedAccountState.root.isConnected && !modalState.isActionPending) {
      updateEmbeddedAccountTabs();
      var eb = embeddedAccountState.body;
      var ef = embeddedAccountState.footer;
      if (eb && ef) {
        if (embeddedAccountState.tab === 'xai') {
          renderXaiContent(eb, ef, function () {
            invalidateAccountsCache();
            renderEmbeddedAccountActive(false);
          }, false);
        } else if (embeddedAccountState.tab === 'opencode') {
          renderOpenCodeContent(eb, ef, function () {
            invalidateAccountsCache();
            renderEmbeddedAccountActive(false);
          }, false);
        } else if (embeddedAccountState.tab === 'commandcode') {
          renderCommandCodeContent(eb, ef, function () {
            invalidateAccountsCache();
            renderEmbeddedAccountActive(false);
          }, false);
        } else {
          renderModalContent(eb, ef, false);
        }
      }
    }
  } catch (_) {}
}

var GA_SETTINGS_HOST_SELECTOR = '[class*="flex-col"][class*="max-w-2xl"], [class*="flex-col"][class*="gap-8"]';

function getGaDirectText(el) {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.getDirectText === 'function') {
    return scheduler.getDirectText(el);
  }
  if (!el) return '';
  var hasChildEls = (typeof el.childElementCount === 'number' && el.childElementCount > 0) ||
    (el.children && el.children.length > 0);
  if (!hasChildEls) return (el.textContent || '').trim();
  var childNodes = el.childNodes;
  if (!childNodes || !childNodes.length) return '';
  var out = '';
  for (var i = 0; i < childNodes.length; i++) {
    var n = childNodes[i];
    if (n && n.nodeType === 3 && n.nodeValue) out += n.nodeValue;
  }
  return out.trim();
}

function getGaButtonText(btn) {
  if (!btn) return '';
  var childCount = typeof btn.childElementCount === 'number'
    ? btn.childElementCount
    : (btn.children ? btn.children.length : 0);
  if (childCount <= 2) return (btn.textContent || '').trim();
  return getGaDirectText(btn);
}

function isGaChatNode(el) {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.isChatStreamNode === 'function') {
    return scheduler.isChatStreamNode(el);
  }
  var cur = el;
  while (cur && cur !== document.body) {
    var tid = typeof cur.getAttribute === 'function' ? cur.getAttribute('data-testid') : null;
    if (tid === 'feature-banner' || tid === 'composer-connector-sign-in') return false;
    if (tid === 'agent-response' || tid === 'agent-message-bubble' || tid === 'chat-container' || tid === 'user-message') {
      return true;
    }
    cur = cur.parentElement;
  }
  return false;
}

function getGaI18nMessage(id) {
  try {
    if (typeof window !== 'undefined' && window.chrome && window.chrome.i18n &&
        typeof window.chrome.i18n.getMessage === 'function') {
      return String(window.chrome.i18n.getMessage(id) || '').trim();
    }
  } catch (_) {}
  return '';
}

function matchesGaI18nText(text, ids) {
  if (!text) return false;
  for (var i = 0; i < ids.length; i++) {
    var msg = getGaI18nMessage(ids[i]);
    if (msg && text === msg) return true;
  }
  return false;
}

function isGaAccountDescriptionText(text) {
  return text === 'Manage your plan, credentials, and general preferences.' ||
    matchesGaI18nText(text, ['2342578607648927638']);
}

function findGaAccountDescriptions() {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.findMatchingTextElements === 'function') {
    return scheduler.findMatchingTextElements(
      GA_SETTINGS_HOST_SELECTOR,
      isGaAccountDescriptionText,
      { minLength: 6 }
    );
  }
  var matches = [];
  var hosts = document.querySelectorAll(GA_SETTINGS_HOST_SELECTOR);
  var useWalker = typeof document.createTreeWalker === 'function';
  for (var i = 0; i < hosts.length; i++) {
    var host = hosts[i];
    if (isGaChatNode(host)) continue;
    if (useWalker) {
      var walker = null;
      try { walker = document.createTreeWalker(host, 4, null, false); } catch (_) { walker = null; }
      if (walker) {
        var tn;
        while ((tn = walker.nextNode())) {
          var raw = tn.nodeValue;
          if (!raw || raw.length < 6) continue;
          if (!isGaAccountDescriptionText(raw.trim())) continue;
          var pe = tn.parentElement;
          if (pe && (pe.tagName === 'DIV' || pe.tagName === 'P' || pe.tagName === 'SPAN')) {
            if (matches.indexOf(pe) === -1) matches.push(pe);
          }
        }
        continue;
      }
    }
    var nodes = typeof host.querySelectorAll === 'function' ? host.querySelectorAll('p, span, div') : [];
    for (var j = 0; j < nodes.length; j++) {
      var el = nodes[j];
      var text = getGaDirectText(el);
      if (text.length >= 6 && isGaAccountDescriptionText(text) && matches.indexOf(el) === -1) {
        matches.push(el);
      }
    }
  }
  return matches;
}

function ensureGaSettingsCardInColumn(pageCol, data) {
  if (!pageCol) return;
  if (pageCol.querySelector('[data-testid="settings-account-screen"]') ||
      pageCol.querySelector('[data-agy-account-embedded]')) {
    return;
  }
  var sectionsStack = pageCol.querySelector('.gap-8') || pageCol;
  var existing = pageCol.querySelector('[' + GA_CARD_MARKER + ']');
  if (existing) {
    var summary = existing.querySelector('[data-agy-ga-summary]');
    var nextText = getSummaryText(data || fetchAccountsState());
    if (summary && summary.textContent !== nextText) {
      summary.textContent = nextText;
    }
    // Canonical order in Settings -> Account: Account card ALWAYS first.
    if (existing.parentNode === sectionsStack && sectionsStack.firstChild !== existing) {
      sectionsStack.insertBefore(existing, sectionsStack.firstChild);
    }
    return;
  }
  var card = createInlineGoogleAccountsCard();
  if (sectionsStack.firstChild) {
    sectionsStack.insertBefore(card, sectionsStack.firstChild);
  } else {
    sectionsStack.appendChild(card);
  }
}

function injectGoogleAccountsSettingsCard() {
  if (typeof document === 'undefined' || !document.body) return;
  if (!document.querySelector('[data-testid="settings-main-scroller"]')) return;
  var data = fetchAccountsState();
  var descriptions = findGaAccountDescriptions();
  for (var i = 0; i < descriptions.length; i++) {
    var col = findSettingsStack(descriptions[i]);
    ensureGaSettingsCardInColumn(col, data);
  }
}


function normalizeCommandCodeAccounts(cc) {
  if (!cc || typeof cc !== 'object') return [];
  var list = Array.isArray(cc.accounts) ? cc.accounts : [];
  return list.filter(function (a) { return a && (a.name || a.email || a.id); });
}

function fetchCommandCodeState(forceRefresh) {
  try {
    if (window.Android && typeof window.Android.getCommandCodeAccounts === 'function') {
      var raw = window.Android.getCommandCodeAccounts(getBridgeToken());
      var obj = parseJsonSafe(raw, null);
      if (obj && typeof obj === 'object') {
        if (forceRefresh) window.__agCommandCodeAccountsCache = obj;
        return obj;
      }
    }
  } catch (_) {}
  return window.__agCommandCodeAccountsCache || { ok: true, accounts: [], connected: false };
}

function normalizeOpenCodeAccounts(oc) {
  if (!oc || typeof oc !== 'object') return [];
  var list = Array.isArray(oc.accounts) ? oc.accounts : [];
  return list.filter(function (a) { return a && (a.name || a.email || a.id); });
}

function fetchOpenCodeState(forceRefresh) {
  try {
    if (window.Android && typeof window.Android.getOpenCodeAccounts === 'function') {
      var raw = window.Android.getOpenCodeAccounts(getBridgeToken());
      var obj = parseJsonSafe(raw, null);
      if (obj && typeof obj === 'object') {
        if (forceRefresh) window.__agOpenCodeAccountsCache = obj;
        return obj;
      }
    }
  } catch (_) {}
  return window.__agOpenCodeAccountsCache || { ok: true, accounts: [], connected: false };
}

function normalizeXaiAccounts(xai) {
  if (!xai || typeof xai !== 'object') return [];
  var list = Array.isArray(xai.accounts) ? xai.accounts : [];
  return list.filter(function (a) { return a && (a.name || a.email || a.id); });
}

function fetchXaiState(forceRefresh) {
  try {
    if (window.Android && typeof window.Android.getXaiAccounts === 'function') {
      var raw = window.Android.getXaiAccounts(getBridgeToken());
      var obj = parseJsonSafe(raw, null);
      if (obj && typeof obj === 'object') {
        if (forceRefresh) window.__agXaiAccountsCache = obj;
        return obj;
      }
    }
  } catch (_) {}
  return window.__agXaiAccountsCache || { ok: true, accounts: [], connected: false };
}

function scanAndInjectGoogleAccounts() {
  try {
    var data = fetchAccountsState();
    updateFloatingBanner(data);
    syncLoginAccountButtons(data);

    // 1. Inject inline card into Settings -> General/Settings
    var descriptions = findGaAccountDescriptions();
    for (var i = 0; i < descriptions.length; i++) {
      var pageCol = findSettingsStack(descriptions[i]);
      ensureGaSettingsCardInColumn(pageCol, data);
    }

    // 2. Inject "Saved Accounts (N)" button on Login / Welcome screen (hidden while pendingAddAccount)
    var savedCount = Array.isArray(data.accounts) ? data.accounts.length : 0;
    if (savedCount > 0 && !data.pendingAddAccount) {
      var buttons = document.querySelectorAll('button, a');
      for (var j = 0; j < buttons.length; j++) {
        var btn = buttons[j];
        if (!btn || !btn.parentElement) continue;
        if (typeof btn.getAttribute === 'function' && (
          btn.getAttribute(GA_LOGIN_BTN_MARKER) ||
          btn.getAttribute('data-agy-ai-login-btn')
        )) continue;
        if (isGaChatNode(btn)) continue;

        var txt = getGaButtonText(btn);
        var isWelcomeGoogle = txt === 'Continue with Google' ||
          matchesGaI18nText(txt, ['4045493859610305799', '4610821313044294940', '5206008503195308193']) ||
          Boolean(typeof btn.querySelector === 'function' && btn.querySelector('img[src*="google_signin"]'));
        var isInlineSignIn = txt === 'Sign In' || txt === 'Sign in with Google' ||
          matchesGaI18nText(txt, ['139795762522346525', '6425575505542409783']);
        if (isWelcomeGoogle || isInlineSignIn) {
          var parent = btn.parentElement;
          var existingBtn = parent.querySelector('[' + GA_LOGIN_BTN_MARKER + ']');
          var aiBtnRaw = parent.querySelector('[data-agy-ai-login-btn]');
          var directAiBtn = (aiBtnRaw && aiBtnRaw.parentElement === parent) ? aiBtnRaw : null;
          var desiredAnchor = directAiBtn || btn;
          if (existingBtn) {
            // Ensure deterministic order: Sign-In -> Without Account -> Saved Accounts
            if (existingBtn.parentElement === parent &&
                desiredAnchor && desiredAnchor.parentElement === parent &&
                desiredAnchor.nextSibling !== existingBtn) {
              parent.insertBefore(existingBtn, desiredAnchor.nextSibling);
            }
            continue;
          }
          ensureGaInlineStyles();
          var acctBtn = document.createElement('button');
          acctBtn.type = 'button';
          acctBtn.setAttribute(GA_LOGIN_BTN_MARKER, '1');
          if (isWelcomeGoogle) {
            acctBtn.className = 'agy-ga-btn agy-ga-login-btn-full';
          } else {
            acctBtn.className = 'agy-ga-btn agy-ga-btn-sm';
            acctBtn.style.marginLeft = '8px';
          }
          acctBtn.textContent = 'Saved Accounts (' + savedCount + ')';
          acctBtn.addEventListener('click', function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            openGoogleAccountsModal();
          });
          parent.insertBefore(acctBtn, desiredAnchor.nextSibling);
        }
      }
    }
  } catch (_) {}
}

function registerGaSettingsNavInjector(fn) {
  if (typeof window === 'undefined' || typeof fn !== 'function') return;
  if (!Array.isArray(window.__agSettingsNavInjectors)) {
    window.__agSettingsNavInjectors = [];
  }
  if (window.__agSettingsNavInjectors.indexOf(fn) === -1) {
    window.__agSettingsNavInjectors.push(fn);
  }
  if (typeof window.__agInjectSettingsNavNow !== 'function') {
    window.__agInjectSettingsNavNow = function () {
      var list = window.__agSettingsNavInjectors;
      if (!Array.isArray(list)) return 0;
      var ran = 0;
      for (var i = 0; i < list.length; i++) {
        if (typeof list[i] === 'function') {
          try {
            list[i]();
            ran++;
          } catch (_) {}
        }
      }
      return ran;
    };
  }
}


function isNativeAccountFullScreenSupported() {
  try {
    var a = window.Android;
    return Boolean(a && typeof a.openFullScreenAccount === 'function' && typeof window.__agSettingsNavigateScreen === 'function');
  } catch (_) { return false; }
}

function openFullScreenAccountMenu() {
  if (typeof window.__agSettingsNavigateScreen === 'function') {
    try {
      window.__agSettingsNavigateScreen('ManageAccount');
      return true;
    } catch (_) {}
  }
  return false;
}

function mountEmbeddedAccount(container) {
  if (!container) return function () {};
  ensureGaStyles();
  container.innerHTML = '';

  var shell = document.createElement('div');
  shell.className = 'agy-ga-embedded';
  shell.setAttribute('data-agy-account-embedded', '1');
  shell.style.display = 'flex';
  shell.style.flexDirection = 'column';
  shell.style.gap = '12px';
  shell.style.width = '100%';

  var providerSlotHost = document.createElement('div');
  providerSlotHost.className = 'agy-ga-provider-slot-host';

  var body = document.createElement('div');
  body.className = 'agy-ga-embedded-body';
  var footer = document.createElement('div');
  footer.className = 'agy-ga-embedded-footer';

  shell.appendChild(providerSlotHost);
  shell.appendChild(body);
  shell.appendChild(footer);
  container.appendChild(shell);

  embeddedAccountState = {
    root: shell,
    tab: 'google',
    body: body,
    footer: footer,
    providerSlotHost: providerSlotHost
  };

  invalidateAccountsCache();
  updateEmbeddedAccountTabs();
  renderEmbeddedAccountActive(true);

  function onSheetClosed(ev) {
    if (ev && ev.detail && (ev.detail.sheetId === 'google_accounts' || ev.detail.sheetId === 'commandcode_accounts')) {
      invalidateAccountsCache();
      refreshGoogleAccountsUi(true);
    }
  }
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('agy:native-sheet-closed', onSheetClosed);
  }

  var prevCcLoginCb = (typeof window !== 'undefined' && typeof window.__onAgCommandCodeLoginResult === 'function')
    ? window.__onAgCommandCodeLoginResult
    : null;
  if (typeof window !== 'undefined') {
    window.__onAgCommandCodeLoginResult = function (result) {
      try { if (typeof prevCcLoginCb === 'function') prevCcLoginCb(result); } catch (_) {}
      invalidateAccountsCache();
      lastRenderedCcSig = '';
      if (embeddedAccountState.root && embeddedAccountState.root.isConnected) {
        renderEmbeddedAccountActive(false);
      }
      refreshGoogleAccountsUi(true);
    };
  }

  var prevCcQuotaCb = (typeof window !== 'undefined' && typeof window.__onAgCommandCodeQuotaResult === 'function')
    ? window.__onAgCommandCodeQuotaResult
    : null;
  if (typeof window !== 'undefined') {
    window.__onAgCommandCodeQuotaResult = function (result) {
      try { if (typeof prevCcQuotaCb === 'function') prevCcQuotaCb(result); } catch (_) {}
      try {
        var cache = window.__agCommandCodeAccountsCache;
        if (cache && Array.isArray(cache.accounts) && result && result.accountId) {
          var patched = false;
          for (var i = 0; i < cache.accounts.length; i++) {
            var acct = cache.accounts[i];
            if (acct && acct.id === result.accountId) {
              if (result.quota) {
                acct.quota = result.quota;
                if (result.quota.planId) acct.planId = result.quota.planId;
              } else if (result.configured === false) {
                acct.quota = null;
              }
              patched = true;
            }
          }
          if (!patched && result.quota) {
            cache.accounts.push({ id: result.accountId, name: result.accountId, quota: result.quota, planId: result.quota.planId || '' });
          }
        }
      } catch (_) {}
      lastRenderedCcSig = '';
      if (embeddedAccountState.root && embeddedAccountState.root.isConnected) {
        renderEmbeddedAccountActive(false);
      }
    };
  }

  var prevOcLoginCb = (typeof window !== 'undefined' && typeof window.__onAgOpenCodeLoginResult === 'function')
    ? window.__onAgOpenCodeLoginResult
    : null;
  if (typeof window !== 'undefined') {
    window.__onAgOpenCodeLoginResult = function (result) {
      try { if (typeof prevOcLoginCb === 'function') prevOcLoginCb(result); } catch (_) {}
      invalidateAccountsCache();
      lastRenderedOcSig = '';
      if (embeddedAccountState.root && embeddedAccountState.root.isConnected) {
        renderEmbeddedAccountActive(false);
      }
      refreshGoogleAccountsUi(true);
    };
  }

  var prevXaiLoginCb = (typeof window !== 'undefined' && typeof window.__onAgXaiLoginResult === 'function')
    ? window.__onAgXaiLoginResult
    : null;
  if (typeof window !== 'undefined') {
    window.__onAgXaiLoginResult = function (result) {
      try { if (typeof prevXaiLoginCb === 'function') prevXaiLoginCb(result); } catch (_) {}
      invalidateAccountsCache();
      if (typeof lastRenderedXaiSig !== 'undefined') lastRenderedXaiSig = '';
      if (embeddedAccountState.root && embeddedAccountState.root.isConnected) {
        renderEmbeddedAccountActive(false);
      }
      refreshGoogleAccountsUi(true);
    };
  }

  var prevXaiQuotaCb = (typeof window !== 'undefined' && typeof window.__onAgXaiQuotaResult === 'function')
    ? window.__onAgXaiQuotaResult
    : null;
  if (typeof window !== 'undefined') {
    window.__onAgXaiQuotaResult = function (result) {
      try { if (typeof prevXaiQuotaCb === 'function') prevXaiQuotaCb(result); } catch (_) {}
      try {
        var cache = window.__agXaiAccountsCache;
        if (cache && Array.isArray(cache.accounts) && result && result.accountId) {
          for (var i = 0; i < cache.accounts.length; i++) {
            var acct = cache.accounts[i];
            if (acct && acct.id === result.accountId) {
              if (result.quota) {
                acct.quota = result.quota;
              } else if (result.configured === false || result.configured === true) {
                acct.quota = null;
              }
              if (typeof result.configured === 'boolean') {
                acct.hasManagementKey = result.configured;
                if (!result.configured) acct.teamId = '';
              }
            }
          }
        }
      } catch (_) {}
      if (typeof lastRenderedXaiSig !== 'undefined') lastRenderedXaiSig = '';
      if (embeddedAccountState.root && embeddedAccountState.root.isConnected) {
        renderEmbeddedAccountActive(false);
      }
    };
  }

  return function () {
    try { if (typeof closeGaAccountPicker === 'function') closeGaAccountPicker({ force: true }); } catch (_) {}
    try { if (shell.parentNode) shell.parentNode.removeChild(shell); } catch (_) {}
    if (typeof window !== 'undefined' && typeof window.removeEventListener === 'function') {
      window.removeEventListener('agy:native-sheet-closed', onSheetClosed);
    }
    if (embeddedAccountState.root === shell) {
      embeddedAccountState = { root: null, tab: 'google', body: null, footer: null, providerSlotHost: null };
    }
  };
}

function installGoogleAccountsMenu() {
  registerGaSettingsNavInjector(injectGoogleAccountsSettingsCard);
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('agy:native-sheet-closed', function (ev) {
      if (ev && ev.detail && ev.detail.sheetId === 'google_accounts') {
        refreshGoogleAccountsUi(true);
      }
    });
  }

  function start() {
    if (!document.body) return;

    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('google_accounts', scanAndInjectGoogleAccounts, {
        debounceMs: 100,
        maxWaitMs: 500,
        contexts: ['settings', 'auth'],
        runOnStart: true
      });
      return;
    }

    // Standalone fallback when loaded without web_optimizations/dom-scheduler.js
    var DEBOUNCE_MS = 100;
    var MAX_WAIT_MS = 500;
    var debounceTimer = 0;
    var burstStartedAt = 0;
    var observer = new MutationObserver(function () {
      var now = Date.now();
      if (!burstStartedAt) burstStartedAt = now;
      if (debounceTimer) {
        clearTimeout(debounceTimer);
        debounceTimer = 0;
      }
      var elapsed = now - burstStartedAt;
      var delay = elapsed >= MAX_WAIT_MS ? 0 : Math.min(DEBOUNCE_MS, MAX_WAIT_MS - elapsed);
      debounceTimer = setTimeout(function () {
        debounceTimer = 0;
        burstStartedAt = 0;
        scanAndInjectGoogleAccounts();
      }, delay);
    });
    scanAndInjectGoogleAccounts();
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

installGoogleAccountsMenu();

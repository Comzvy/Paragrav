/**
 * patches/google_accounts/providers.js - Shared Bento account dashboard components
 * and extensible provider registry for Google, CommandCode, OpenCode, xAI/Grok,
 * and future account login providers (e.g., ChatGPT, Claude).
 *
 * Adding a new provider is as simple as calling registerAccountProvider({
 *   id: 'chatgpt',
 *   label: 'ChatGPT',
 *   pickerSub: 'ChatGPT OAuth accounts & usage limits',
 *   dotCls: 'chatgpt',
 *   avatarCls: 'provider-chatgpt',
 *   order: 50,
 *   getState: function () { ... },
 *   getAccounts: function (st) { ... },
 *   getQuotaTiles: function (acct, st) { ... },
 *   onAdd: function (ctx) { ... },
 *   onSwitch: function (acct, ctx) { ... },
 *   onRemove: function (acct, ctx) { ... },
 *   onSync: function (acct, ctx) { ... }
 * });
 * It automatically inherits the exact same Bento Manage Account layout as Google.
 */

var ACCOUNT_PROVIDER_REGISTRY = [];

function registerAccountProvider(desc) {
  if (!desc || !desc.id) return false;
  var id = String(desc.id).trim().toLowerCase();
  if (!id) return false;
  var entry = Object.assign({}, desc, {
    id: id,
    label: String(desc.label || id),
    pickerSub: String(desc.pickerSub || ''),
    dotCls: String(desc.dotCls || id),
    avatarCls: String(desc.avatarCls || ''),
    order: typeof desc.order === 'number' ? desc.order : 100
  });
  var replaced = false;
  for (var i = 0; i < ACCOUNT_PROVIDER_REGISTRY.length; i++) {
    if (ACCOUNT_PROVIDER_REGISTRY[i] && ACCOUNT_PROVIDER_REGISTRY[i].id === id) {
      ACCOUNT_PROVIDER_REGISTRY[i] = entry;
      replaced = true;
      break;
    }
  }
  if (!replaced) ACCOUNT_PROVIDER_REGISTRY.push(entry);
  ACCOUNT_PROVIDER_REGISTRY.sort(function (a, b) {
    return (a.order || 100) - (b.order || 100);
  });
  try {
    if (typeof updateProviderToolbarForState === 'function') {
      if (typeof embeddedAccountState === 'object' && embeddedAccountState && embeddedAccountState.root) {
        updateProviderToolbarForState(embeddedAccountState);
      }
      if (typeof unifiedModalState === 'object' && unifiedModalState && unifiedModalState.root) {
        updateProviderToolbarForState(unifiedModalState);
      }
    }
  } catch (_) {}
  return true;
}

function getAccountProvider(id) {
  var target = String(id || '').trim().toLowerCase();
  for (var i = 0; i < ACCOUNT_PROVIDER_REGISTRY.length; i++) {
    if (ACCOUNT_PROVIDER_REGISTRY[i] && ACCOUNT_PROVIDER_REGISTRY[i].id === target) {
      return ACCOUNT_PROVIDER_REGISTRY[i];
    }
  }
  return null;
}

function listAccountProviders() {
  return ACCOUNT_PROVIDER_REGISTRY.slice();
}

function createGaCloseSvg() {
  return '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" aria-hidden="true"><path d="M4.25 4.25L11.75 11.75M11.75 4.25L4.25 11.75"/></svg>';
}

function createGaExternalSvg() {
  return '<svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9.5 2.75h3.75V6.5"/><path d="M13.25 2.75L7.5 8.5"/><path d="M7.25 3.75H4.25a1.5 1.5 0 0 0-1.5 1.5v6.5a1.5 1.5 0 0 0 1.5 1.5h6.5a1.5 1.5 0 0 0 1.5-1.5V8.75"/></svg>';
}

function createGaGlobeSvg() {
  return '<svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8" cy="8" r="5.75"/><path d="M2.5 8h11"/><path d="M8 2.25c1.6 1.6 2.35 3.65 2.35 5.75S9.6 12.15 8 13.75C6.4 12.15 5.65 10.1 5.65 8S6.4 3.85 8 2.25z"/></svg>';
}

function createGaUploadSvg() {
  return '<svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 10.25V2.75"/><path d="M5 5.5L8 2.5l3 3"/><path d="M2.75 10.75v1.5a1.5 1.5 0 0 0 1.5 1.5h7.5a1.5 1.5 0 0 0 1.5-1.5v-1.5"/></svg>';
}

function buildBentoBannerCard(opts) {
  var o = opts || {};
  var banner = document.createElement('button');
  banner.type = 'button';
  banner.className = 'agy-ga-byok-banner';
  if (o.tooltip) banner.title = o.tooltip;
  banner.disabled = !!o.disabled;

  var left = document.createElement('div');
  left.className = 'agy-ga-byok-left';

  var icon = document.createElement('div');
  icon.className = 'agy-ga-byok-icon';
  icon.innerHTML = o.iconSvg || createGaKeySvg();

  var text = document.createElement('div');
  text.className = 'agy-ga-byok-text';
  var title = document.createElement('div');
  title.className = 'agy-ga-byok-title';
  title.textContent = o.title || '';
  text.appendChild(title);
  if (o.subtitle) {
    var sub = document.createElement('div');
    sub.className = 'agy-ga-byok-sub';
    sub.textContent = o.subtitle;
    text.appendChild(sub);
  }

  left.appendChild(icon);
  left.appendChild(text);

  var chev = document.createElement('span');
  chev.className = 'agy-ga-byok-chev';
  chev.innerHTML = createGaChevronRightSvg();

  banner.appendChild(left);
  banner.appendChild(chev);
  if (typeof o.onClick === 'function') {
    banner.addEventListener('click', function () {
      if (!banner.disabled) o.onClick(banner);
    });
  }
  return banner;
}

function buildBentoEmptyCard(opts) {
  var o = opts || {};
  var card = document.createElement('div');
  card.className = 'agy-ga-section agy-ga-empty-bento agy-ga-hint';

  var title = document.createElement('div');
  title.style.fontSize = 'var(--text-sm, 13px)';
  title.style.fontWeight = '700';
  title.style.color = 'var(--foreground, inherit)';
  title.textContent = o.title || 'No accounts saved';
  card.appendChild(title);

  if (o.subtitle) {
    var desc = document.createElement('div');
    desc.textContent = o.subtitle;
    card.appendChild(desc);
  }

  if (o.actionLabel && typeof o.onAction === 'function') {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-ga-btn agy-ga-btn-primary agy-ga-btn-sm';
    btn.style.marginTop = '4px';
    btn.textContent = o.actionLabel;
    btn.disabled = !!o.actionDisabled;
    btn.addEventListener('click', function () {
      if (!btn.disabled) o.onAction(btn);
    });
    card.appendChild(btn);
  }
  return card;
}

function buildBentoConfirmBar(opts) {
  var o = opts || {};
  var bar = document.createElement('div');
  bar.className = 'agy-ga-confirm-bar';

  var cText = document.createElement('span');
  cText.className = 'agy-ga-confirm-text';
  cText.textContent = o.text || 'Remove this account?';

  var cActions = document.createElement('div');
  cActions.className = 'agy-ga-confirm-actions';

  var cancelBtn = document.createElement('button');
  cancelBtn.type = 'button';
  cancelBtn.className = 'agy-ga-confirm-btn';
  cancelBtn.textContent = 'Cancel';
  cancelBtn.addEventListener('click', function () {
    if (typeof o.onCancel === 'function') o.onCancel();
  });

  var confirmBtn = document.createElement('button');
  confirmBtn.type = 'button';
  confirmBtn.className = 'agy-ga-confirm-btn danger';
  confirmBtn.textContent = o.confirmLabel || 'Remove';
  confirmBtn.addEventListener('click', function () {
    confirmBtn.disabled = true;
    if (typeof o.onConfirm === 'function') o.onConfirm(confirmBtn);
  });

  cActions.appendChild(cancelBtn);
  cActions.appendChild(confirmBtn);
  bar.appendChild(cText);
  bar.appendChild(cActions);
  return bar;
}

function buildBentoHeroCard(opts) {
  var o = opts || {};
  var acct = o.account || {};
  var card = document.createElement('div');
  card.className = 'agy-ga-bento-hero';

  var top = document.createElement('div');
  top.className = 'agy-ga-hero-top';

  var avatar = document.createElement('div');
  var avCls = 'agy-ga-avatar hero' + (o.avatarCls ? (' ' + o.avatarCls) : '');
  avatar.className = avCls;
  avatar.textContent = o.initial || getAccountInitial(acct);

  var info = document.createElement('div');
  info.className = 'agy-ga-hero-info';

  var titleEl = document.createElement('div');
  titleEl.className = 'agy-ga-hero-email';
  titleEl.textContent = o.title || acct.email || acct.displayName || acct.name || acct.id || '';

  var subEl = document.createElement('div');
  subEl.className = 'agy-ga-hero-sub';
  subEl.textContent = o.subtitle || '';

  info.appendChild(titleEl);
  if (o.subtitle) info.appendChild(subEl);

  var right = document.createElement('div');
  right.className = 'agy-ga-hero-right';

  var statusPill = document.createElement('span');
  var statusTone = o.statusTone || (acct.active && acct.inCooldown ? 'warn' : (acct.active ? 'active' : 'saved'));
  if (statusTone === 'warn') statusPill.className = 'agy-ga-hero-status warn';
  else if (statusTone === 'active') statusPill.className = 'agy-ga-hero-status';
  else statusPill.className = 'agy-ga-hero-status saved';
  var statusDot = document.createElement('span');
  statusDot.className = 'agy-ga-hero-status-dot';
  statusPill.appendChild(statusDot);
  statusPill.appendChild(document.createTextNode(
    o.statusText || (acct.active && acct.inCooldown ? 'Cooldown' : (acct.active ? 'Active' : 'Saved'))
  ));
  right.appendChild(statusPill);

  if (Array.isArray(o.actions) && o.actions.length > 0) {
    var moreBtn = document.createElement('button');
    moreBtn.type = 'button';
    moreBtn.className = 'agy-ga-hero-more';
    moreBtn.setAttribute('aria-label', 'Account actions');
    moreBtn.title = 'Account actions';
    moreBtn.innerHTML = createGaMoreSvg();
    moreBtn.addEventListener('click', function (ev) {
      if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
      var actionItems = [];
      var handlers = Object.create(null);
      for (var i = 0; i < o.actions.length; i++) {
        var act = o.actions[i];
        if (!act || !act.id) continue;
        handlers[act.id] = act.onSelect;
        actionItems.push({
          value: act.id,
          label: act.label || act.id,
          sub: act.sub || '',
          badge: act.badge || '',
          badgeCls: act.badgeCls || ''
        });
      }
      openGaAccountPicker({
        title: o.pickerTitle || o.title || acct.email || acct.name || acct.id || 'Account',
        subtitle: 'Account actions',
        value: '',
        searchable: false,
        groups: [{ label: 'Actions', items: actionItems }],
        onSelect: function (val) {
          var fn = handlers[val];
          if (typeof fn === 'function') fn();
        }
      });
    });
    right.appendChild(moreBtn);
  }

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
  availTxt.textContent = o.footText || (acct.active ? 'Session active' : 'Account saved');
  avail.appendChild(chkWrap);
  avail.appendChild(availTxt);
  foot.appendChild(avail);

  if (o.syncLabel) {
    var syncBtn = document.createElement('button');
    syncBtn.type = 'button';
    syncBtn.className = 'agy-ga-sync-pill';
    syncBtn.textContent = o.syncLabel;
    syncBtn.title = o.syncTitle || o.syncLabel;
    syncBtn.disabled = !!o.syncDisabled;
    if (typeof o.onSync === 'function') {
      syncBtn.addEventListener('click', function (ev) {
        if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
        if (!syncBtn.disabled) o.onSync(syncBtn);
      });
    }
    foot.appendChild(syncBtn);
  }

  card.appendChild(foot);
  return card;
}

function buildBentoMetricGrid(tiles, emptyCfg) {
  var list = Array.isArray(tiles) ? tiles.filter(function (t) { return !!t; }) : [];
  var grid = document.createElement('div');
  grid.className = 'agy-ga-quota-grid';

  if (list.length === 0) {
    var ec = emptyCfg || {};
    var emptyTile = document.createElement('div');
    emptyTile.className = 'agy-ga-quota-tile full-span';
    var eGroup = document.createElement('div');
    eGroup.className = 'agy-ga-quota-group';
    eGroup.textContent = ec.group || 'QUOTA';
    var eHint = document.createElement('div');
    eHint.className = 'agy-ga-hint';
    eHint.textContent = ec.text || 'Quota details will appear once synced.';
    emptyTile.appendChild(eGroup);
    emptyTile.appendChild(eHint);
    if (typeof ec.onClick === 'function') {
      emptyTile.className += ' clickable';
      emptyTile.setAttribute('role', 'button');
      emptyTile.tabIndex = 0;
      emptyTile.addEventListener('click', ec.onClick);
    }
    grid.appendChild(emptyTile);
    return grid;
  }

  var single = list.length === 1;
  for (var i = 0; i < list.length; i++) {
    var t = list[i];
    var isFull = !!t.fullSpan || single;
    var tile = document.createElement(typeof t.onClick === 'function' ? 'button' : 'div');
    if (typeof t.onClick === 'function') tile.type = 'button';
    tile.className = 'agy-ga-quota-tile' + (isFull ? ' full-span' : '') + (typeof t.onClick === 'function' ? ' clickable' : '');

    if (t.group) {
      var groupEl = document.createElement('div');
      groupEl.className = 'agy-ga-quota-group';
      groupEl.textContent = t.group;
      groupEl.title = t.group;
      tile.appendChild(groupEl);
    }

    if (t.message && !t.windowLabel && !t.valueText) {
      var msgEl = document.createElement('div');
      msgEl.className = 'agy-ga-hint';
      msgEl.textContent = t.message;
      tile.appendChild(msgEl);
    } else {
      var row = document.createElement('div');
      row.className = 'agy-ga-quota-tile-row';

      var winEl = document.createElement('span');
      winEl.className = 'agy-ga-quota-window';
      winEl.textContent = t.windowLabel || '';
      if (t.title) winEl.title = t.title;
      row.appendChild(winEl);

      if (t.valueText !== undefined && t.valueText !== '') {
        var isPct = typeof t.percent === 'number';
        var valEl = document.createElement('span');
        valEl.className = isPct
          ? 'agy-ga-quota-pct'
          : ('agy-ga-quota-value-lg' + (t.valueTone ? (' ' + t.valueTone) : ''));
        valEl.textContent = String(t.valueText);
        row.appendChild(valEl);
      }
      tile.appendChild(row);

      if (typeof t.percent === 'number') {
        var pct = Math.max(0, Math.min(100, t.percent));
        var bar = document.createElement('div');
        bar.className = 'agy-ga-quota-bar-full';
        var fill = document.createElement('div');
        var tone = t.barTone || (t.disabled ? 'low' : (pct >= 50 ? 'high' : (pct > 0 ? 'mid' : 'low')));
        fill.className = 'agy-ga-quota-fill ' + tone;
        fill.style.width = (t.disabled ? 0 : pct) + '%';
        bar.appendChild(fill);
        tile.appendChild(bar);
      }

      if (t.footText) {
        var footEl = document.createElement('div');
        footEl.className = 'agy-ga-quota-reset';
        footEl.textContent = t.footText;
        tile.appendChild(footEl);
      }
    }

    if (typeof t.onClick === 'function') {
      tile.addEventListener('click', t.onClick);
    }
    grid.appendChild(tile);
  }
  return grid;
}

function buildBentoSwitchSection(opts) {
  var o = opts || {};
  var accounts = Array.isArray(o.accounts) ? o.accounts : [];
  var focusedId = o.focusedId || '';
  var section = document.createElement('div');
  section.style.display = 'flex';
  section.style.flexDirection = 'column';
  section.style.gap = '8px';
  section.style.width = '100%';

  var head = document.createElement('div');
  head.className = 'agy-ga-section-head';
  var kicker = document.createElement('div');
  kicker.className = 'agy-ga-section-kicker';
  kicker.textContent = o.kicker || 'SWITCH ACCOUNT';
  head.appendChild(kicker);

  if (accounts.length > 1 && typeof o.onViewAll === 'function') {
    var allLink = document.createElement('button');
    allLink.type = 'button';
    allLink.className = 'agy-ga-section-link';
    allLink.textContent = 'All (' + accounts.length + ') ›';
    allLink.addEventListener('click', o.onViewAll);
    head.appendChild(allLink);
  }
  section.appendChild(head);

  var otherAccounts = [];
  for (var i = 0; i < accounts.length; i++) {
    if (accounts[i] && accounts[i].id !== focusedId) {
      otherAccounts.push(accounts[i]);
    }
  }

  var addLabel = otherAccounts.length === 1 ? (o.addShortLabel || 'Add') : (o.addLongLabel || 'Add another account');
  var addTile = document.createElement('button');
  addTile.type = 'button';
  addTile.className = 'agy-ga-add-tile' + (otherAccounts.length === 1 ? '' : ' row');
  addTile.disabled = !!o.addDisabled;
  var addIco = document.createElement('span');
  addIco.style.display = 'inline-flex';
  addIco.style.alignItems = 'center';
  addIco.innerHTML = createGaPlusSvg();
  var addTxt = document.createElement('span');
  addTxt.textContent = addLabel;
  addTile.appendChild(addIco);
  addTile.appendChild(addTxt);
  if (typeof o.onAdd === 'function') {
    addTile.addEventListener('click', function () {
      if (!addTile.disabled) o.onAdd();
    });
  }

  function makeSwitchCard(acct) {
    var card = document.createElement('div');
    card.className = 'agy-ga-switch-card';
    card.setAttribute('role', 'button');
    card.tabIndex = 0;

    var avatar = document.createElement('div');
    avatar.className = 'agy-ga-avatar sm ' + (o.avatarCls || getAvatarToneClass(acct));
    avatar.textContent = getAccountInitial(acct);

    var info = document.createElement('div');
    info.className = 'agy-ga-switch-info';
    var nameEl = document.createElement('div');
    nameEl.className = 'agy-ga-switch-email';
    nameEl.textContent = (typeof o.getTitle === 'function' ? o.getTitle(acct) : (acct.name || acct.email || acct.id));
    var subEl = document.createElement('div');
    subEl.className = 'agy-ga-switch-sub';
    subEl.textContent = (typeof o.getSwitchSub === 'function' ? o.getSwitchSub(acct) : (acct.active ? 'Active' : 'Saved'));
    info.appendChild(nameEl);
    info.appendChild(subEl);

    card.appendChild(avatar);
    card.appendChild(info);

    var previewAction = function () {
      if (typeof o.onFocus === 'function') o.onFocus(acct);
    };

    if (!acct.active && typeof o.onUseNow === 'function') {
      var useBtn = document.createElement('button');
      useBtn.type = 'button';
      useBtn.className = 'agy-ga-switch-use';
      useBtn.textContent = 'Use Now';
      useBtn.addEventListener('click', function (ev) {
        if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
        useBtn.disabled = true;
        useBtn.textContent = '...';
        o.onUseNow(acct, useBtn);
      });
      card.appendChild(useBtn);
    } else if (acct.active) {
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

  if (otherAccounts.length === 0) {
    section.appendChild(addTile);
    return section;
  }
  if (otherAccounts.length === 1) {
    var rowWrap = document.createElement('div');
    rowWrap.className = 'agy-ga-switch-row';
    rowWrap.appendChild(makeSwitchCard(otherAccounts[0]));
    rowWrap.appendChild(addTile);
    section.appendChild(rowWrap);
    return section;
  }
  var stack = document.createElement('div');
  stack.className = 'agy-ga-switch-stack';
  for (var j = 0; j < otherAccounts.length; j++) {
    stack.appendChild(makeSwitchCard(otherAccounts[j]));
  }
  stack.appendChild(addTile);
  section.appendChild(stack);
  return section;
}

function renderBentoProviderDashboard(opts) {
  var o = opts || {};
  var body = o.body;
  var footer = o.footer;
  if (!body || !footer) return;
  var prevScrollTop = body.scrollTop || 0;
  body.innerHTML = '';
  footer.innerHTML = '';

  var providerId = String(o.providerId || 'custom');
  var accounts = Array.isArray(o.accounts) ? o.accounts : [];
  var isRemovePending = function (acct) {
    return !!(acct && modalState.pendingRemoveProvider === providerId && modalState.pendingRemoveId === acct.id);
  };

  if (o.statusMsg) {
    var st = document.createElement('div');
    st.className = 'agy-ga-status ' + (o.statusKind || 'ok');
    st.textContent = o.statusMsg;
    body.appendChild(st);
  }

  if (o.noticeText) {
    var notice = document.createElement('div');
    notice.className = 'agy-ga-notice';
    var nRow = document.createElement('div');
    nRow.className = 'agy-ga-row';
    nRow.style.flexWrap = 'nowrap';
    var nTxt = document.createElement('span');
    nTxt.textContent = o.noticeText;
    nRow.appendChild(nTxt);
    if (o.noticeActionLabel && typeof o.onNoticeAction === 'function') {
      var nBtn = document.createElement('button');
      nBtn.type = 'button';
      nBtn.className = 'agy-ga-btn agy-ga-btn-sm';
      nBtn.textContent = o.noticeActionLabel;
      nBtn.addEventListener('click', o.onNoticeAction);
      nRow.appendChild(nBtn);
    }
    notice.appendChild(nRow);
    body.appendChild(notice);
  }

  if (o.errorText) {
    var errCard = document.createElement('div');
    errCard.className = 'agy-ga-status err';
    errCard.textContent = o.errorText;
    body.appendChild(errCard);
  } else if (accounts.length === 0) {
    body.appendChild(buildBentoEmptyCard({
      title: o.emptyTitle || ('No ' + (o.providerLabel || 'provider') + ' accounts saved'),
      subtitle: o.emptySubtitle || '',
      actionLabel: o.emptyActionLabel || '',
      actionDisabled: !!o.emptyActionDisabled,
      onAction: o.onEmptyAction
    }));
  } else {
    var activeId = '';
    for (var ai = 0; ai < accounts.length; ai++) {
      if (accounts[ai] && accounts[ai].active) { activeId = accounts[ai].id || ''; break; }
    }
    var selectedId = resolveDisplayedAccountId(o.selectedId || '', accounts, activeId);
    if (typeof o.onSyncSelectedId === 'function') o.onSyncSelectedId(selectedId);

    var isAllView = selectedId === ALL_ACCOUNTS_OPTION;
    var selectedAcct = null;
    for (var si = 0; si < accounts.length; si++) {
      if (accounts[si] && accounts[si].id === selectedId) {
        selectedAcct = accounts[si];
        break;
      }
    }
    if (!isAllView && !selectedAcct) {
      selectedAcct = accounts[0];
      selectedId = (selectedAcct && selectedAcct.id) || '';
      if (typeof o.onSyncSelectedId === 'function') o.onSyncSelectedId(selectedId);
    }

    function renderAccountBlock(acct, isFocused) {
      var wrap = document.createElement('div');
      wrap.className = 'agy-ga-provider-stack';

      var heroCfg = typeof o.buildHeroProps === 'function'
        ? o.buildHeroProps(acct, accounts, isFocused)
        : { account: acct };
      wrap.appendChild(buildBentoHeroCard(heroCfg));

      var tiles = typeof o.getQuotaTiles === 'function' ? o.getQuotaTiles(acct) : [];
      var emptyCfg = typeof o.getEmptyQuotaConfig === 'function' ? o.getEmptyQuotaConfig(acct) : null;
      wrap.appendChild(buildBentoMetricGrid(tiles, emptyCfg));

      if (isRemovePending(acct)) {
        wrap.appendChild(buildBentoConfirmBar({
          text: 'Remove ' + (typeof o.getTitle === 'function' ? o.getTitle(acct) : (acct.name || acct.email || acct.id)) + '?',
          onCancel: function () {
            modalState.pendingRemoveId = '';
            modalState.pendingRemoveProvider = '';
            if (typeof o.onRerender === 'function') o.onRerender();
          },
          onConfirm: function () {
            if (typeof o.onConfirmRemove === 'function') o.onConfirmRemove(acct);
          }
        }));
      }

      if (typeof o.renderAccountExtra === 'function') {
        var extra = o.renderAccountExtra(acct);
        if (extra) wrap.appendChild(extra);
      }
      return wrap;
    }

    if (!isAllView && selectedAcct) {
      body.appendChild(renderAccountBlock(selectedAcct, true));
      body.appendChild(buildBentoSwitchSection({
        accounts: accounts,
        focusedId: selectedAcct.id,
        avatarCls: o.switchAvatarCls || '',
        getTitle: o.getTitle,
        getSwitchSub: o.getSwitchSub,
        addDisabled: !!o.addDisabled,
        addShortLabel: o.addShortLabel || 'Add',
        addLongLabel: o.addLongLabel || 'Add another account',
        onViewAll: function () {
          modalState.pendingRemoveId = '';
          modalState.pendingRemoveProvider = '';
          if (typeof o.onSelectId === 'function') o.onSelectId(ALL_ACCOUNTS_OPTION);
        },
        onFocus: function (acct) {
          modalState.pendingRemoveId = '';
          modalState.pendingRemoveProvider = '';
          if (typeof o.onSelectId === 'function') o.onSelectId(acct.id);
        },
        onUseNow: o.onUseNow,
        onAdd: o.onAdd
      }));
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
        modalState.pendingRemoveId = '';
        modalState.pendingRemoveProvider = '';
        if (typeof o.onSelectId === 'function') o.onSelectId(activeId || (accounts[0] && accounts[0].id) || '');
      });
      headRow.appendChild(kicker);
      headRow.appendChild(focusLink);
      body.appendChild(headRow);

      for (var bi = 0; bi < accounts.length; bi++) {
        if (accounts[bi]) body.appendChild(renderAccountBlock(accounts[bi], false));
      }

      var addTile = document.createElement('button');
      addTile.type = 'button';
      addTile.className = 'agy-ga-add-tile row';
      addTile.disabled = !!o.addDisabled;
      var ico = document.createElement('span');
      ico.style.display = 'inline-flex';
      ico.style.alignItems = 'center';
      ico.innerHTML = createGaPlusSvg();
      var lbl = document.createElement('span');
      lbl.textContent = o.addLongLabel || 'Add another account';
      addTile.appendChild(ico);
      addTile.appendChild(lbl);
      if (typeof o.onAdd === 'function') {
        addTile.addEventListener('click', function () {
          if (!addTile.disabled) o.onAdd();
        });
      }
      body.appendChild(addTile);
    }
  }

  if (o.addFormEl) {
    body.appendChild(o.addFormEl);
  }

  if (Array.isArray(o.banners)) {
    for (var bn = 0; bn < o.banners.length; bn++) {
      if (o.banners[bn]) body.appendChild(buildBentoBannerCard(o.banners[bn]));
    }
  }

  if (!o.hideFooterCount) {
    var footerRight = document.createElement('div');
    footerRight.className = 'agy-ga-hint';
    footerRight.textContent = o.footerText || (
      o.errorText
        ? 'Bridge unavailable'
        : (accounts.length === 1 ? ('1 ' + (o.providerLabel || '') + ' account saved') : (accounts.length + ' ' + (o.providerLabel || '') + ' accounts saved'))
    );
    footer.appendChild(footerRight);
  }

  if (prevScrollTop > 0) {
    body.scrollTop = prevScrollTop;
  }
}

function renderGenericRegisteredProvider(desc, body, footer, onAfterChange) {
  var st = (typeof desc.getState === 'function' ? desc.getState(true) : { ok: true, accounts: [] }) || { ok: true, accounts: [] };
  var list = typeof desc.getAccounts === 'function' ? desc.getAccounts(st) : (Array.isArray(st.accounts) ? st.accounts : []);
  var pid = desc.id;
  var pStatus = (modalState.providerStatus && modalState.providerStatus[pid]) || {};
  var selectedId = (modalState.selectedProviderAcctId && modalState.selectedProviderAcctId[pid]) || '';
  var showAdd = list.length === 0 || !!(modalState.showProviderAddForm && modalState.showProviderAddForm[pid]);

  var rerender = function () {
    if (typeof onAfterChange === 'function') onAfterChange();
  };

  renderBentoProviderDashboard({
    providerId: pid,
    providerLabel: desc.label,
    body: body,
    footer: footer,
    accounts: list,
    selectedId: selectedId,
    onSyncSelectedId: function (val) {
      if (!modalState.selectedProviderAcctId) modalState.selectedProviderAcctId = {};
      modalState.selectedProviderAcctId[pid] = val;
    },
    onSelectId: function (val) {
      if (!modalState.selectedProviderAcctId) modalState.selectedProviderAcctId = {};
      modalState.selectedProviderAcctId[pid] = String(val || '');
      rerender();
    },
    errorText: st.ok === false ? ((st.error ? (st.error + ' — ') : '') + 'Unable to read ' + desc.label + ' accounts.') : '',
    statusMsg: pStatus.msg || '',
    statusKind: pStatus.kind || 'ok',
    noticeText: st.loginInProgress ? ('Signing in to ' + desc.label + '...') : '',
    emptyTitle: 'No ' + desc.label + ' accounts signed in',
    emptySubtitle: desc.emptySubtitle || ('Tap "+ Add" to connect your ' + desc.label + ' account.'),
    emptyActionLabel: (typeof desc.onEmptyAction === 'function') ? (desc.emptyActionLabel || ('+ Add ' + desc.label)) : '',
    emptyActionDisabled: !!(st.loginInProgress || st.ok === false),
    onEmptyAction: desc.onEmptyAction ? function () { desc.onEmptyAction({ state: st, rerender: rerender }); } : null,
    switchAvatarCls: desc.avatarCls || '',
    getTitle: desc.getTitle || function (a) { return a.name || a.email || a.displayName || a.id; },
    getSwitchSub: desc.getSwitchSub || function (a) {
      var parts = [a.active ? 'Active' : 'Saved'];
      if (a.planName) parts.push(a.planName);
      else if (a.email && a.name) parts.push(a.email);
      return parts.join(' • ');
    },
    buildHeroProps: function (acct, allAccounts, isFocused) {
      var actions = [];
      if (typeof desc.onSync === 'function') {
        actions.push({
          id: '__sync__',
          label: desc.syncActionLabel || 'Refresh Quota',
          sub: 'Sync latest usage & limits for ' + desc.label,
          onSelect: function () { desc.onSync(acct, { state: st, rerender: rerender }); }
        });
      }
      if (!acct.active && typeof desc.onUseNow === 'function') {
        actions.push({
          id: '__use__',
          label: 'Use This Account Now',
          sub: 'Switch active ' + desc.label + ' session',
          onSelect: function () { desc.onUseNow(acct, { state: st, rerender: rerender }); }
        });
      }
      if (isFocused && allAccounts.length > 1) {
        actions.push({
          id: ALL_ACCOUNTS_OPTION,
          label: 'View All Accounts (' + allAccounts.length + ')',
          sub: 'Show every saved ' + desc.label + ' account',
          onSelect: function () {
            if (!modalState.selectedProviderAcctId) modalState.selectedProviderAcctId = {};
            modalState.selectedProviderAcctId[pid] = ALL_ACCOUNTS_OPTION;
            rerender();
          }
        });
      }
      if (typeof desc.onRemove === 'function') {
        actions.push({
          id: '__remove__',
          label: 'Remove Account',
          sub: 'Disconnect and delete saved credentials',
          badge: 'Danger',
          badgeCls: 'agy-ga-pill err',
          onSelect: function () {
            modalState.pendingRemoveProvider = pid;
            modalState.pendingRemoveId = acct.id;
            rerender();
          }
        });
      }
      return {
        account: acct,
        avatarCls: desc.avatarCls || '',
        title: (typeof desc.getTitle === 'function' ? desc.getTitle(acct) : (acct.name || acct.email || acct.id)),
        subtitle: (typeof desc.getSubtitle === 'function' ? desc.getSubtitle(acct) : (acct.planName || acct.email || (desc.label + ' account'))),
        footText: (typeof desc.getFootText === 'function' ? desc.getFootText(acct) : (acct.quotaSummary || (acct.active ? (desc.label + ' session active') : 'Credentials saved'))),
        syncLabel: (typeof desc.onSync === 'function') ? (desc.syncLabel || 'Sync quota') : '',
        onSync: (typeof desc.onSync === 'function') ? function () { desc.onSync(acct, { state: st, rerender: rerender }); } : null,
        actions: actions
      };
    },
    getQuotaTiles: function (acct) {
      if (typeof desc.getQuotaTiles === 'function') return desc.getQuotaTiles(acct, st);
      if (Array.isArray(acct.quotaModels) && acct.quotaModels.length > 0) {
        return buildQuotaTilesFromModels(acct.quotaModels);
      }
      return [];
    },
    getEmptyQuotaConfig: function (acct) {
      return {
        group: 'QUOTA',
        text: acct.active ? ('Active ' + desc.label + ' account — quota details will appear once synced.') : 'Switch to this account to sync quota details.'
      };
    },
    onUseNow: desc.onUseNow ? function (acct) { desc.onUseNow(acct, { state: st, rerender: rerender }); } : null,
    onConfirmRemove: desc.onRemove ? function (acct) {
      desc.onRemove(acct, { state: st, rerender: rerender });
      modalState.pendingRemoveId = '';
      modalState.pendingRemoveProvider = '';
      if (modalState.selectedProviderAcctId && modalState.selectedProviderAcctId[pid] === acct.id) {
        modalState.selectedProviderAcctId[pid] = '';
      }
      rerender();
    } : null,
    addDisabled: !!(st.loginInProgress || st.ok === false),
    onAdd: function () {
      if (typeof desc.onAdd === 'function') {
        desc.onAdd({ state: st, rerender: rerender });
      }
    },
    addFormEl: (showAdd && typeof desc.renderAddForm === 'function')
      ? desc.renderAddForm({ state: st, rerender: rerender, isEmpty: list.length === 0 })
      : null,
    banners: typeof desc.getBanners === 'function' ? desc.getBanners({ state: st, rerender: rerender }) : [],
    hideFooterCount: true,
    onRerender: rerender
  });
}

function buildQuotaTilesFromModels(rawModels) {
  var models = typeof collapseModelsForDisplay === 'function'
    ? collapseModelsForDisplay(rawModels)
    : (Array.isArray(rawModels) ? rawModels : []);
  var now = Date.now();
  var tiles = [];
  for (var i = 0; i < models.length; i++) {
    var m = models[i];
    if (!m || !m.label) continue;
    var halves = splitQuotaLabel(m.label);
    var pct = typeof m.remainingPercent === 'number' ? m.remainingPercent : -1;
    var remMs = (m.resetTimeMs && m.resetTimeMs > now) ? (m.resetTimeMs - now) : 0;
    var foot = '';
    if (m.disabled) foot = 'Unavailable';
    else if (pct === 0 && remMs > 0) foot = 'Resets in ' + formatDurationMs(remMs);
    else if (pct === 100) foot = remMs > 0 ? ('Full • ' + formatDurationMs(remMs)) : 'Full quota';
    else if (pct >= 0) foot = remMs > 0 ? ('Resets in ' + formatDurationMs(remMs)) : 'Available';
    else foot = 'Ready';
    tiles.push({
      group: halves.group,
      windowLabel: halves.windowLabel,
      title: formatQuotaLabel(m.label),
      valueText: m.disabled ? 'Off' : (pct >= 0 ? (pct + '%') : '—'),
      percent: pct >= 0 ? pct : (m.disabled ? 0 : undefined),
      disabled: !!m.disabled,
      barTone: m.disabled ? 'low' : (pct >= 50 ? 'high' : (pct > 0 ? 'mid' : 'low')),
      footText: foot
    });
  }
  return tiles;
}

function registerBuiltInAccountProviders() {
  registerAccountProvider({
    id: 'google',
    label: 'Google',
    pickerSub: 'Google OAuth accounts & model quotas',
    dotCls: 'google',
    avatarCls: '',
    order: 10,
    getState: function (force) { return fetchAccountsState(!!force); },
    getAccounts: function (st) { return Array.isArray(st && st.accounts) ? st.accounts : []; },
    getMetaText: function (st, count) {
      if (st && st.pendingAddAccount) return 'Adding account...';
      if (st && st.ok === false) return 'Bridge unavailable';
      if (st && !st.hasDiskToken && count > 0) return 'BYOK Only • ' + count + ' saved';
      return count > 0 ? (count + ' saved') : 'Not connected';
    },
    isAddDisabled: function (st) { return !!(st && (st.pendingAddAccount || st.ok === false)); },
    onAdd: function (ctx) {
      var st = (ctx && ctx.state) || fetchAccountsState();
      if (st && (st.pendingAddAccount || st.ok === false)) return;
      if (typeof modalState === 'object' && modalState) modalState.isActionPending = true;
      callBridge('beginAddGoogleAccount');
    }
  });

  registerAccountProvider({
    id: 'commandcode',
    label: 'CommandCode',
    pickerSub: 'Multi-account CommandCode browser sign-in',
    dotCls: 'cc',
    avatarCls: 'provider-cc',
    order: 20,
    getState: function (force) {
      return typeof fetchCommandCodeState === 'function' ? fetchCommandCodeState(!!force) : { ok: true, accounts: [] };
    },
    getAccounts: function (st) {
      return typeof normalizeCommandCodeAccounts === 'function' ? normalizeCommandCodeAccounts(st) : [];
    },
    getMetaText: function (st, count) {
      if (st && st.loginInProgress) return 'Signing in...';
      if (st && st.ok === false) return 'Bridge unavailable';
      return count > 0 ? (count + ' saved') : 'Not connected';
    },
    isAddDisabled: function (st) { return !!(st && (st.loginInProgress || st.ok === false)); },
    onAdd: function (ctx) {
      var st = (ctx && ctx.state) || (typeof fetchCommandCodeState === 'function' ? fetchCommandCodeState() : null);
      if (st && st.loginInProgress) return;
      try {
        if (window.Android && typeof window.Android.beginCommandCodeLogin === 'function') {
          window.Android.beginCommandCodeLogin(getBridgeToken());
        }
      } catch (_) {}
    }
  });

  registerAccountProvider({
    id: 'opencode',
    label: 'OpenCode',
    pickerSub: 'OpenCode Console API keys & accounts',
    dotCls: 'oc',
    avatarCls: 'provider-oc',
    order: 30,
    getState: function (force) {
      return typeof fetchOpenCodeState === 'function' ? fetchOpenCodeState(!!force) : { ok: true, accounts: [] };
    },
    getAccounts: function (st) {
      return typeof normalizeOpenCodeAccounts === 'function' ? normalizeOpenCodeAccounts(st) : [];
    },
    getMetaText: function (st, count) {
      if (st && st.loginInProgress) return 'Signing in...';
      if (st && st.ok === false) return 'Bridge unavailable';
      return count > 0 ? (count + ' saved') : 'Not connected';
    },
    isAddDisabled: function (st) { return !!(st && (st.loginInProgress || st.ok === false)); },
    onAdd: function (ctx) {
      modalState.showOcAddForm = true;
      modalState.ocStatusMsg = '';
      modalState.ocStatusKind = '';
      if (ctx && typeof ctx.rerender === 'function') ctx.rerender();
      if (ctx && ctx.body) {
        setTimeout(function () {
          var input = ctx.body.querySelector('[data-agy-oc-input="key"]') || ctx.body.querySelector('.agy-ga-input');
          if (input && typeof input.focus === 'function') {
            try { input.scrollIntoView({ behavior: 'smooth', block: 'center' }); } catch (_) {}
            input.focus();
          }
        }, 20);
      }
    }
  });

  registerAccountProvider({
    id: 'xai',
    label: 'xAI / Grok',
    pickerSub: 'Official xAI API keys & OAuth 2.0 PKCE accounts',
    dotCls: 'xai',
    avatarCls: 'provider-xai',
    order: 40,
    getState: function (force) {
      return typeof fetchXaiState === 'function' ? fetchXaiState(!!force) : { ok: true, accounts: [] };
    },
    getAccounts: function (st) {
      return typeof normalizeXaiAccounts === 'function' ? normalizeXaiAccounts(st) : [];
    },
    getMetaText: function (st, count) {
      if (st && st.loginInProgress) return 'Signing in...';
      if (st && st.ok === false) return 'Bridge unavailable';
      return count > 0 ? (count + ' saved') : 'Not connected';
    },
    isAddDisabled: function (st) { return !!(st && (st.loginInProgress || st.ok === false)); },
    onAdd: function (ctx) {
      modalState.showXaiAddForm = true;
      modalState.xaiStatusMsg = '';
      modalState.xaiStatusKind = '';
      if (ctx && typeof ctx.rerender === 'function') ctx.rerender();
      if (ctx && ctx.body) {
        setTimeout(function () {
          var input = ctx.body.querySelector('[data-agy-xai-input="primary"]') || ctx.body.querySelector('.agy-ga-input');
          if (input && typeof input.focus === 'function') {
            try { input.scrollIntoView({ behavior: 'smooth', block: 'center' }); } catch (_) {}
            input.focus();
          }
        }, 20);
      }
    }
  });

  registerAccountProvider({
    id: 'chatgpt',
    label: 'ChatGPT',
    pickerSub: 'Sign in with ChatGPT OAuth 2.0 & API key accounts',
    dotCls: 'chatgpt',
    avatarCls: 'provider-chatgpt',
    order: 50,
    getState: function (force) {
      return typeof fetchChatGptState === 'function' ? fetchChatGptState(!!force) : { ok: true, accounts: [] };
    },
    getAccounts: function (st) {
      return typeof normalizeChatGptAccounts === 'function' ? normalizeChatGptAccounts(st) : [];
    },
    getMetaText: function (st, count) {
      if (st && st.loginInProgress) return 'Signing in...';
      if (st && st.ok === false) return 'Bridge unavailable';
      return count > 0 ? (count + ' saved') : 'Not connected';
    },
    isAddDisabled: function (st) { return !!(st && (st.loginInProgress || st.ok === false)); },
    onAdd: function (ctx) {
      modalState.showChatGptAddForm = true;
      modalState.chatgptStatusMsg = '';
      modalState.chatgptStatusKind = '';
      if (ctx && typeof ctx.rerender === 'function') ctx.rerender();
      if (ctx && ctx.body) {
        setTimeout(function () {
          var input = ctx.body.querySelector('[data-agy-chatgpt-input="primary"]') || ctx.body.querySelector('.agy-ga-input');
          if (input && typeof input.focus === 'function') {
            try { input.scrollIntoView({ behavior: 'smooth', block: 'center' }); } catch (_) {}
            input.focus();
          }
        }, 20);
      }
    }
  });

  registerAccountProvider({
    id: 'claude',
    label: 'Claude',
    pickerSub: 'Official Claude Console API keys & multi-account switcher',
    dotCls: 'claude',
    avatarCls: 'provider-claude',
    order: 60,
    getState: function (force) {
      return typeof fetchClaudeState === 'function' ? fetchClaudeState(!!force) : { ok: true, accounts: [] };
    },
    getAccounts: function (st) {
      return typeof normalizeClaudeAccounts === 'function' ? normalizeClaudeAccounts(st) : [];
    },
    getMetaText: function (st, count) {
      if (st && st.loginInProgress) return 'Signing in...';
      if (st && st.ok === false) return 'Bridge unavailable';
      return count > 0 ? (count + ' saved') : 'Not connected';
    },
    isAddDisabled: function (st) { return !!(st && (st.loginInProgress || st.ok === false)); },
    onAdd: function (ctx) {
      modalState.showClaudeAddForm = true;
      modalState.claudeStatusMsg = '';
      modalState.claudeStatusKind = '';
      if (ctx && typeof ctx.rerender === 'function') ctx.rerender();
      if (ctx && ctx.body) {
        setTimeout(function () {
          var input = ctx.body.querySelector('[data-agy-claude-input="key"]') || ctx.body.querySelector('.agy-ga-input');
          if (input && typeof input.focus === 'function') {
            try { input.scrollIntoView({ behavior: 'smooth', block: 'center' }); } catch (_) {}
            input.focus();
          }
        }, 20);
      }
    }
  });
}

registerBuiltInAccountProviders();

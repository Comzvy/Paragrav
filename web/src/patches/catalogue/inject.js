/**
 * patches/catalogue/inject.js - Injects Catalogue entry into Settings & Customizations UI.
 */

var CATALOGUE_CARD_MARKER = 'data-agy-catalogue-card';
var CATALOGUE_NAV_MARKER = 'data-agy-catalogue-nav';

function findCatalogueHostColumn(el) {
  var cur = el;
  while (cur && cur !== document.body) {
    var cls = typeof cur.className === 'string' ? cur.className : '';
    if (cls.indexOf('space-y-6') !== -1 || (cls.indexOf('flex-col') !== -1 && (cls.indexOf('gap-8') !== -1 || cls.indexOf('max-w-') !== -1))) {
      return cur;
    }
    cur = cur.parentElement;
  }
  return null;
}

function createCatalogueInlineCard() {
  ensureCatalogueStyles();
  var card = document.createElement('div');
  card.className = 'agy-cat-inline-card';
  card.setAttribute(CATALOGUE_CARD_MARKER, '1');

  var info = document.createElement('div');
  info.style.minWidth = '0';

  var title = document.createElement('div');
  title.style.fontSize = 'var(--text-sm, 12px)';
  title.style.fontWeight = '600';
  title.textContent = 'Catalogue';

  var desc = document.createElement('div');
  desc.className = 'agy-cat-desc';
  desc.style.marginTop = '2px';

  info.appendChild(title);
  info.appendChild(desc);

  var btns = document.createElement('div');
  btns.className = 'agy-cat-inline-actions';

  var instBtn = document.createElement('button');
  instBtn.type = 'button';
  instBtn.className = 'agy-cat-btn agy-cat-btn-primary';
  instBtn.textContent = 'Installed';
  instBtn.addEventListener('click', function () {
    openCatalogueModal('installed');
  });

  var plugBtn = document.createElement('button');
  plugBtn.type = 'button';
  plugBtn.className = 'agy-cat-btn';
  plugBtn.textContent = 'Plugins';
  plugBtn.addEventListener('click', function () {
    openCatalogueModal('plugins');
  });

  var skillBtn = document.createElement('button');
  skillBtn.type = 'button';
  skillBtn.className = 'agy-cat-btn';
  skillBtn.textContent = 'Skills';
  skillBtn.addEventListener('click', function () {
    openCatalogueModal('skills');
  });

  var mcpBtn = document.createElement('button');
  mcpBtn.type = 'button';
  mcpBtn.className = 'agy-cat-btn';
  mcpBtn.textContent = 'MCP';
  mcpBtn.addEventListener('click', function () {
    openCatalogueModal('mcp');
  });

  btns.appendChild(instBtn);
  btns.appendChild(plugBtn);
  btns.appendChild(skillBtn);
  btns.appendChild(mcpBtn);

  function updateCounts(force) {
    if (!force && !card.isConnected && card.parentNode === null) return;
    try {
      var s = buildSyncedCatalogueState();
      desc.textContent = s.counts.installedPlugins + ' plugins · ' + s.counts.installedSkills + ' skills · ' + s.counts.installedMcps + ' MCP installed — synced with Installed tab.';
      instBtn.textContent = 'Installed (' + s.counts.totalInstalled + ')';
    } catch (_) {
      desc.textContent = CATALOGUE_PLUGINS.length + ' plugins · ' + CATALOGUE_SKILLS.length + ' skills · ' + CATALOGUE_MCPS.length + ' MCP servers — RTK, Anti-Slop, Impeccable, Context7, and more.';
      instBtn.textContent = 'Installed';
    }
  }
  updateCounts(true);
  card.__agyUpdateCounts = updateCounts;

  card.appendChild(info);
  card.appendChild(btns);
  return card;
}

var catalogueCardsRefreshHooked = false;
var catalogueCardsStoreUnsub = null;
function refreshAllCatalogueInlineCards() {
  var cards = document.querySelectorAll('[' + CATALOGUE_CARD_MARKER + ']');
  for (var i = 0; i < cards.length; i++) {
    if (typeof cards[i].__agyUpdateCounts === 'function') {
      cards[i].__agyUpdateCounts();
    }
  }
}
function ensureCatalogueInlineCardSync() {
  if (catalogueCardsRefreshHooked) return;
  catalogueCardsRefreshHooked = true;
  window.addEventListener('agy:catalogue-updated', refreshAllCatalogueInlineCards);
  function bindStore() {
    if (typeof catalogueCardsStoreUnsub === 'function') {
      try { catalogueCardsStoreUnsub(); } catch (_) {}
      catalogueCardsStoreUnsub = null;
    }
    var st = getCustomizationsStore();
    if (st && typeof st.subscribe === 'function') {
      var unsub = st.subscribe(refreshAllCatalogueInlineCards);
      if (typeof unsub === 'function') {
        catalogueCardsStoreUnsub = unsub;
      }
    }
    refreshAllCatalogueInlineCards();
  }
  window.addEventListener('agy:customizations-store-ready', bindStore);
  bindStore();
}

function findCatalogueNavLabelSpan(btn) {
  if (!btn || typeof btn.querySelectorAll !== 'function') return null;
  var spans = btn.querySelectorAll('span');
  for (var i = 0; i < spans.length; i++) {
    var sp = spans[i];
    if (!sp) continue;
    var cls = typeof sp.className === 'string' ? sp.className : '';
    if (cls.indexOf('google-symbols') !== -1) continue;
    return sp;
  }
  return null;
}

function updateCatalogueNavIcon(btn) {
  if (!btn || typeof btn.querySelector !== 'function') return;
  var iconEl = btn.querySelector('.google-symbols');
  if (iconEl) {
    iconEl.textContent = 'apps';
    if (iconEl.classList) {
      iconEl.classList.remove('text-foreground');
      iconEl.classList.add('text-muted-foreground');
      iconEl.classList.add('group-hover/nav-item:text-foreground');
    }
  }
}

function pickCatalogueSettingsAnchor(root, fallback) {
  if (!root || typeof root.querySelector !== 'function') return fallback;
  return (
    root.querySelector('[data-testid="settings-nav-item-Customizations"]') ||
    root.querySelector('[data-testid="settings-nav-item-Models"]') ||
    root.querySelector('[data-testid="settings-nav-item-Appearance"]') ||
    root.querySelector('[data-testid="settings-nav-item-General"]') ||
    fallback
  );
}

function injectSettingsNavItems() {
  var anchors = document.querySelectorAll(
    '[data-testid="settings-nav-item-Customizations"], [data-testid="settings-nav-item-Models"], [data-testid="settings-nav-item-Appearance"], [data-testid="settings-nav-item-General"]'
  );
  var processedHosts = [];

  for (var i = 0; i < anchors.length; i++) {
    var anchor = anchors[i];
    var sidebar = typeof anchor.closest === 'function' ? anchor.closest('[data-testid="settings-sidebar"]') : null;

    if (sidebar) {
      if (processedHosts.indexOf(sidebar) !== -1) continue;
      processedHosts.push(sidebar);
      if (sidebar.querySelector('[' + CATALOGUE_NAV_MARKER + ']')) continue;

      var sideTarget = pickCatalogueSettingsAnchor(sidebar, anchor);
      var anchorRow = sideTarget.parentElement;
      if (!anchorRow || !anchorRow.parentElement) continue;

      var clonedRow = anchorRow.cloneNode(true);
      clonedRow.setAttribute(CATALOGUE_NAV_MARKER, '1');

      var sideBtn = clonedRow.querySelector('button');
      if (!sideBtn) continue;

      var kids = Array.prototype.slice.call(clonedRow.children || []);
      for (var k = 0; k < kids.length; k++) {
        if (kids[k] !== sideBtn && kids[k].parentNode === clonedRow) {
          clonedRow.removeChild(kids[k]);
        }
      }

      sideBtn.setAttribute('data-testid', 'settings-nav-item-SkillsPlugins');
      if (sideBtn.classList) {
        sideBtn.classList.remove('bg-sidebar-secondary');
        sideBtn.classList.add('hover:bg-sidebar-muted');
      }

      updateCatalogueNavIcon(sideBtn);
      var sideSpan = findCatalogueNavLabelSpan(sideBtn);
      if (sideSpan) {
        sideSpan.textContent = 'Catalogue';
        if (sideSpan.classList) {
          sideSpan.classList.remove('text-foreground');
          sideSpan.classList.add('text-secondary-foreground');
        }
      } else {
        sideBtn.textContent = 'Catalogue';
      }

      sideBtn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        openCatalogueModal('plugins');
      });

      anchorRow.parentElement.insertBefore(clonedRow, anchorRow.nextSibling);
    } else {
      var container = anchor.parentElement;
      if (!container) continue;
      if (processedHosts.indexOf(container) !== -1) continue;
      processedHosts.push(container);
      if (container.querySelector('[' + CATALOGUE_NAV_MARKER + ']')) continue;

      var mobTarget = pickCatalogueSettingsAnchor(container, anchor);

      var clonedBtn = mobTarget.cloneNode(true);
      clonedBtn.setAttribute(CATALOGUE_NAV_MARKER, '1');
      clonedBtn.setAttribute('data-testid', 'settings-nav-item-SkillsPlugins');

      var mobSpan = findCatalogueNavLabelSpan(clonedBtn);
      if (mobSpan) {
        mobSpan.textContent = 'Catalogue';
      } else {
        clonedBtn.textContent = 'Catalogue';
      }

      clonedBtn.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        openCatalogueModal('plugins');
      });

      container.insertBefore(clonedBtn, mobTarget.nextSibling);
    }
  }
}

function findMaxW4xlAncestor(el) {
  var cur = el;
  while (cur && cur !== document.body) {
    var cls = typeof cur.className === 'string' ? cur.className : '';
    if (cls.indexOf('max-w-4xl') !== -1) {
      return cur;
    }
    cur = cur.parentElement;
  }
  return null;
}

var CATALOGUE_HOST_SELECTOR = '[class*="space-y-6"], [class*="flex-col"][class*="gap-8"], [class*="flex-col"][class*="max-w-"]';

function getCatalogueDirectText(el) {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.getDirectText === 'function') {
    return scheduler.getDirectText(el);
  }
  if (!el) return '';
  var hasChildEls = (typeof el.childElementCount === 'number' && el.childElementCount > 0) ||
    (el.children && el.children.length > 0);
  if (!hasChildEls) {
    return (el.textContent || '').trim();
  }
  var childNodes = el.childNodes;
  if (!childNodes || !childNodes.length) return '';
  var out = '';
  for (var i = 0; i < childNodes.length; i++) {
    var n = childNodes[i];
    if (n && n.nodeType === 3 && n.nodeValue) out += n.nodeValue;
  }
  return out.trim();
}

function isCatalogueChatNode(el) {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.isChatStreamNode === 'function') {
    return scheduler.isChatStreamNode(el);
  }
  var cur = el;
  while (cur && cur !== document.body) {
    var tid = typeof cur.getAttribute === 'function' ? cur.getAttribute('data-testid') : null;
    if (tid === 'agent-response' || tid === 'agent-message-bubble' || tid === 'conversation-view' ||
        tid === 'chat-container' || tid === 'user-message') {
      return true;
    }
    cur = cur.parentElement;
  }
  return false;
}

function getCatI18nMessage(id) {
  try {
    if (typeof window !== 'undefined' && window.chrome && window.chrome.i18n &&
        typeof window.chrome.i18n.getMessage === 'function') {
      return String(window.chrome.i18n.getMessage(id) || '').trim();
    }
  } catch (_) {}
  return '';
}

function matchesCatI18nExactOrPrefix(text, exactIds, prefixIds) {
  if (!text) return false;
  for (var i = 0; i < exactIds.length; i++) {
    var msg = getCatI18nMessage(exactIds[i]);
    if (msg && text === msg) return true;
  }
  for (var j = 0; j < prefixIds.length; j++) {
    var pmsg = getCatI18nMessage(prefixIds[j]);
    if (!pmsg) continue;
    var cut = pmsg.indexOf('$');
    var pref = (cut > 6 ? pmsg.slice(0, cut) : pmsg).trim();
    if (pref.length >= 6 && text.indexOf(pref) === 0) return true;
  }
  return false;
}

function isCatalogueDescriptionText(text) {
  return text === 'Browse and enable plugins from the Build With Google catalog.' ||
    text === 'When enabled, the agent will include default customizations, including default skills.' ||
    text.indexOf('Plugins are packaged collections of skills and MCPs') === 0 ||
    text.indexOf('Configure default behaviors, skills, and MCP servers.') === 0 ||
    matchesCatI18nExactOrPrefix(
      text,
      ['250988847003766180', '3373756209692544891', '3273122441657054606', '3556924875677985515'],
      ['6710446750762943811', '8339392505642998091']
    );
}

function findCatalogueDescriptionElements() {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.findMatchingTextElements === 'function') {
    return scheduler.findMatchingTextElements(
      CATALOGUE_HOST_SELECTOR,
      isCatalogueDescriptionText,
      { minLength: 8 }
    );
  }

  // Standalone fallback (no shared scheduler): still scoped to host columns and leaf/direct-text only,
  // never flattening non-leaf chat containers via .textContent.
  var matches = [];
  var hosts = document.querySelectorAll(CATALOGUE_HOST_SELECTOR);
  var useWalker = typeof document.createTreeWalker === 'function';
  for (var i = 0; i < hosts.length; i++) {
    var host = hosts[i];
    if (isCatalogueChatNode(host)) continue;
    if (useWalker) {
      var walker = null;
      try { walker = document.createTreeWalker(host, 4, null, false); } catch (_) { walker = null; }
      if (walker) {
        var tn;
        while ((tn = walker.nextNode())) {
          var raw = tn.nodeValue;
          if (!raw || raw.length < 8) continue;
          if (!isCatalogueDescriptionText(raw.trim())) continue;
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
      var text = getCatalogueDirectText(el);
      if (text.length >= 8 && isCatalogueDescriptionText(text) && matches.indexOf(el) === -1) {
        matches.push(el);
      }
    }
  }
  return matches;
}

function injectPluginsPageCard() {
  var triggers = [];
  var tabs = document.querySelectorAll('[data-testid="plugins-tabs"]');
  for (var t = 0; t < tabs.length; t++) {
    triggers.push(tabs[t]);
  }
  var custLabel = getCatI18nMessage('2892827040344319988');
  var pluginsLabelA = getCatI18nMessage('559517386420690998');
  var pluginsLabelB = getCatI18nMessage('5629213265963296877');
  var headings = document.querySelectorAll('h1');
  for (var h = 0; h < headings.length; h++) {
    if (isCatalogueChatNode(headings[h])) continue;
    var hTxt = getCatalogueDirectText(headings[h]);
    if (hTxt === 'Customizations' || hTxt === 'Plugins' ||
        (custLabel && hTxt === custLabel) ||
        (pluginsLabelA && hTxt === pluginsLabelA) ||
        (pluginsLabelB && hTxt === pluginsLabelB)) {
      if (typeof headings[h].closest === 'function' && headings[h].closest('#plugin-detail-tabpanel')) continue;
      triggers.push(headings[h]);
    }
  }

  for (var i = 0; i < triggers.length; i++) {
    var headerBox = findMaxW4xlAncestor(triggers[i]);
    if (!headerBox) continue;
    var stickyHeader = headerBox.parentElement;
    var targetBox = (stickyHeader && stickyHeader.nextElementSibling) ? stickyHeader.nextElementSibling : headerBox;
    if (!targetBox || targetBox.querySelector('[' + CATALOGUE_CARD_MARKER + ']')) continue;

    var card = createCatalogueInlineCard();
    card.style.marginBottom = '16px';
    if (targetBox.firstChild) {
      targetBox.insertBefore(card, targetBox.firstChild);
    } else {
      targetBox.appendChild(card);
    }
  }
}

function scanAndInjectCatalogueCard() {
  try {
    injectSettingsNavItems();
    injectPluginsPageCard();

    var matched = findCatalogueDescriptionElements();
    for (var i = 0; i < matched.length; i++) {
      var hostCol = findCatalogueHostColumn(matched[i]);
      if (hostCol && !hostCol.querySelector('[' + CATALOGUE_CARD_MARKER + ']')) {
        var card = createCatalogueInlineCard();
        if (hostCol.firstChild) {
          hostCol.insertBefore(card, hostCol.firstChild);
        } else {
          hostCol.appendChild(card);
        }
      }
    }
  } catch (_) {}
}

function injectCatalogueSettingsNavSync() {
  if (typeof document === 'undefined' || !document.body) return;
  try {
    injectSettingsNavItems();
    injectPluginsPageCard();
  } catch (_) {}
}

function registerCatalogueSettingsNavInjector(fn) {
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

function installCatalogueInjector() {
  registerCatalogueSettingsNavInjector(injectCatalogueSettingsNavSync);

  function start() {
    if (!document.body) return;
    ensureCatalogueInlineCardSync();

    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('catalogue', scanAndInjectCatalogueCard, {
        debounceMs: 100,
        maxWaitMs: 500,
        contexts: ['settings', 'customizations'],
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
        scanAndInjectCatalogueCard();
      }, delay);
    });
    scanAndInjectCatalogueCard();
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

installCatalogueInjector();

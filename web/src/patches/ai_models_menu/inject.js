/**
 * patches/ai_models_menu/inject.js - Injects inline cards & quick access buttons into Settings and Login prompts.
 */

var CARD_MARKER = 'data-agy-ai-models-card';
var LOGIN_BTN_MARKER = 'data-agy-ai-login-btn';
var AI_INLINE_STYLE_ID = 'agy-ai-models-inline-styles';

function ensureAiInlineStyles() {
  if (typeof document === 'undefined') return;
  if (document.getElementById(STYLE_ID)) return;
  if (document.getElementById(AI_INLINE_STYLE_ID)) return;
  var style = document.createElement('style');
  style.id = AI_INLINE_STYLE_ID;
  style.textContent = [
    '.agy-ai-hint { font-size: var(--text-xs, 11.5px); color: var(--muted-foreground, #8e8e93); line-height: 1.4; }',
    '.agy-ai-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; width: 100%; min-width: 0; }',
    '.agy-ai-btn {',
    '  height: 34px; padding: 0 14px; border-radius: 9999px;',
    '  font-size: var(--text-sm, 12.5px); font-weight: 600; line-height: 1.25;',
    '  font-family: inherit; cursor: pointer; box-sizing: border-box; flex-shrink: 0;',
    '  border: 1px solid var(--card-border, var(--border, rgba(128,128,128,0.22)));',
    '  background: var(--secondary, rgba(128,128,128,0.14)); color: var(--foreground, inherit);',
    '  display: inline-flex; align-items: center; justify-content: center; gap: 5px;',
    '  transition: background-color 0.14s ease, border-color 0.14s ease, opacity 0.14s ease; white-space: nowrap;',
    '}',
    '.agy-ai-btn:disabled { opacity: 0.48; cursor: not-allowed; }',
    '.agy-ai-btn-primary { background: var(--primary, #3185ff); color: var(--primary-foreground, #ffffff); border-color: var(--primary, #3185ff); }',
    '.agy-ai-btn-sm { height: 30px; padding: 0 12px; font-size: var(--text-xs, 11.5px); border-radius: 9999px; }',
    '.agy-ai-inline-card {',
    '  width: 100%; box-sizing: border-box;',
    '  border: 1px solid var(--card-border, var(--border, rgba(128,128,128,0.22)));',
    '  border-radius: 24px; padding: 14px 16px;',
    '  background: var(--card, rgba(128,128,128,0.06));',
    '  display: flex; flex-direction: column; gap: 8px;',
    '}',
    '@media (pointer: coarse) { .agy-ai-btn:not(.agy-ai-btn-sm) { min-height: 36px; } .agy-ai-btn-sm { min-height: 32px; } }'
  ].join('\n');
  (document.head || document.documentElement).appendChild(style);
}

function refreshAiModelsInlineCards() {
  if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') return;
  try {
    var summaries = document.querySelectorAll('[data-agy-ai-summary]');
    if (!summaries || !summaries.length) return;
    var nextText = getActiveSummaryText();
    for (var i = 0; i < summaries.length; i++) {
      if (summaries[i] && summaries[i].textContent !== nextText) {
        summaries[i].textContent = nextText;
      }
    }
  } catch (_) {}
}

function getActiveSummaryText() {
  if (typeof isRemoteControlMode === 'function' && isRemoteControlMode()) {
    if (typeof hydrateRemoteDesktopAiCacheSync === 'function') {
      hydrateRemoteDesktopAiCacheSync();
    }
    if (!remoteDesktopAiState.loaded) {
      if (!remoteDesktopAutoLoadTriggered && typeof hasRemoteDesktopAiBridge === 'function' && hasRemoteDesktopAiBridge()) {
        remoteDesktopAutoLoadTriggered = true;
        loadRemoteDesktopAiConfigAsync();
      }
      return 'Desktop (' + getRemoteTargetName() + ') — Manage API Keys & BYOK models on Desktop';
    }
    if (!remoteDesktopAiState.supported) {
      return 'Desktop (' + getRemoteTargetName() + ') — Built-in Desktop BYOK config not detected';
    }
  }
  var cfg = loadAiConfig();
  var hybrid = typeof isHybridModeViaBridge === 'function' && isHybridModeViaBridge();
  var remotePrefix = (typeof isRemoteControlMode === 'function' && isRemoteControlMode()) ? 'Desktop ' : '';
  if (!cfg.enabled) {
    if (hybrid) {
      return remotePrefix + 'Google Account active — Enable Custom API Key models to use both side-by-side';
    }
    return 'No-Login BYOK Mode — Tap Manage Keys to add your API key (no Google login required)';
  }
  var profiles = Array.isArray(cfg.profiles) ? cfg.profiles : [];
  var enabledCount = profiles.filter(function (p) { return p && p.enabled !== false; }).length;
  var activeProf = null;
  for (var i = 0; i < profiles.length; i++) {
    if (profiles[i] && profiles[i].id === cfg.activeProfileId) {
      activeProf = profiles[i];
      break;
    }
  }
  if (!activeProf && profiles.length > 0) activeProf = profiles[0];
  var activeName = activeProf ? activeProf.name : (cfg.activeProvider || 'BYOK');
  var prefix = remotePrefix
    ? 'Desktop (Google + API Key): '
    : (hybrid ? 'Hybrid (Google + API Key): ' : 'Active: ');
  return prefix + activeName + ' (' + enabledCount + ' profile(s))';
}

function createInlineSettingsCard() {
  ensureAiInlineStyles();
  var card = document.createElement('div');
  card.className = 'agy-ai-inline-card';
  card.setAttribute(CARD_MARKER, '1');

  var top = document.createElement('div');
  top.className = 'agy-ai-row';
  top.style.justifyContent = 'space-between';
  top.style.gap = '10px';

  var info = document.createElement('div');
  info.style.flex = '1 1 220px';
  info.style.minWidth = '0';

  var title = document.createElement('div');
  title.style.fontSize = 'var(--text-sm, 12px)';
  title.style.fontWeight = '600';
  title.textContent = 'AI Models & API Keys';

  var desc = document.createElement('div');
  desc.className = 'agy-ai-hint';
  desc.style.marginTop = '2px';
  desc.setAttribute('data-agy-ai-summary', '1');
  desc.textContent = getActiveSummaryText();

  info.appendChild(title);
  info.appendChild(desc);

  var openBtn = document.createElement('button');
  openBtn.type = 'button';
  openBtn.className = 'agy-ai-btn agy-ai-btn-primary';
  openBtn.textContent = 'Manage Keys';
  openBtn.addEventListener('click', function () {
    openAiModelsModal();
  });

  top.appendChild(info);
  top.appendChild(openBtn);
  card.appendChild(top);
  return card;
}

function findSettingsContentColumn(el) {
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

var AI_SETTINGS_HOST_SELECTOR = '[class*="flex-col"][class*="max-w-2xl"], [class*="flex-col"][class*="gap-8"]';

function getAiDirectText(el) {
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

function getAiButtonText(btn) {
  if (!btn) return '';
  var childCount = typeof btn.childElementCount === 'number'
    ? btn.childElementCount
    : (btn.children ? btn.children.length : 0);
  if (childCount <= 2) return (btn.textContent || '').trim();
  return getAiDirectText(btn);
}

function isAiChatNode(el) {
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

function getAiI18nMessage(id) {
  try {
    if (typeof window !== 'undefined' && window.chrome && window.chrome.i18n &&
        typeof window.chrome.i18n.getMessage === 'function') {
      return String(window.chrome.i18n.getMessage(id) || '').trim();
    }
  } catch (_) {}
  return '';
}

function matchesAiI18nText(text, ids) {
  if (!text) return false;
  for (var i = 0; i < ids.length; i++) {
    var msg = getAiI18nMessage(ids[i]);
    if (msg && text === msg) return true;
  }
  return false;
}

function isAiSettingsDescriptionText(text) {
  return text === 'Manage your model quota and credits.' ||
    text === 'Manage your plan, credentials, and general preferences.' ||
    matchesAiI18nText(text, ['589244118619405065', '2342578607648927638']);
}

function findAiSettingsDescriptions() {
  var scheduler = window.__agDomScheduler;
  if (scheduler && typeof scheduler.findMatchingTextElements === 'function') {
    return scheduler.findMatchingTextElements(
      AI_SETTINGS_HOST_SELECTOR,
      isAiSettingsDescriptionText,
      { minLength: 6 }
    );
  }
  var matches = [];
  var hosts = document.querySelectorAll(AI_SETTINGS_HOST_SELECTOR);
  var useWalker = typeof document.createTreeWalker === 'function';
  for (var i = 0; i < hosts.length; i++) {
    var host = hosts[i];
    if (isAiChatNode(host)) continue;
    if (useWalker) {
      var walker = null;
      try { walker = document.createTreeWalker(host, 4, null, false); } catch (_) { walker = null; }
      if (walker) {
        var tn;
        while ((tn = walker.nextNode())) {
          var raw = tn.nodeValue;
          if (!raw || raw.length < 6) continue;
          if (!isAiSettingsDescriptionText(raw.trim())) continue;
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
      var text = getAiDirectText(el);
      if (text.length >= 6 && isAiSettingsDescriptionText(text) && matches.indexOf(el) === -1) {
        matches.push(el);
      }
    }
  }
  return matches;
}

function isAuthHereContext(el) {
  if (!el) return false;
  try {
    if (typeof el.closest === 'function') {
      if (el.closest('[data-testid="settings-main-scroller"], #plugin-detail-tabpanel')) return false;
      if (el.closest('[data-testid="feature-banner"], [data-testid="composer-connector-sign-in"]')) return true;
    }
    var cur = el.parentElement;
    for (var depth = 0; cur && depth < 3 && cur !== document.body; depth++) {
      var txt = (cur.textContent || '').trim();
      if (txt.length > 0 && txt.length <= 280 && /\b(sign\s*in|log\s*in|google\s*account|authenticate)\b/i.test(txt)) {
        return true;
      }
      cur = cur.parentElement;
    }
  } catch (_) {}
  return false;
}

function ensureAiSettingsCardInColumn(pageCol) {
  if (!pageCol) return;
  var sectionsStack = pageCol.querySelector('.gap-8') || pageCol;
  var existing = pageCol.querySelector('[' + CARD_MARKER + ']');
  var gaCardRaw = sectionsStack.querySelector('[data-agy-google-accounts-card]');
  var gaCard = (gaCardRaw && gaCardRaw.parentNode === sectionsStack) ? gaCardRaw : null;
  var anchor = gaCard ? gaCard.nextSibling : sectionsStack.firstChild;
  if (existing) {
    var summary = existing.querySelector('[data-agy-ai-summary]');
    var nextText = getActiveSummaryText();
    if (summary && summary.textContent !== nextText) {
      summary.textContent = nextText;
    }
    // Canonical order in Settings -> Account: Google Accounts card first, AI Models card right after it.
    if (gaCard && existing.parentNode === sectionsStack && gaCard.nextSibling !== existing) {
      sectionsStack.insertBefore(existing, gaCard.nextSibling);
    }
    return;
  }
  var card = createInlineSettingsCard();
  if (anchor && anchor.parentNode === sectionsStack) {
    sectionsStack.insertBefore(card, anchor);
  } else {
    sectionsStack.appendChild(card);
  }
}

function injectAiModelsSettingsCard() {
  if (typeof document === 'undefined' || !document.body) return;
  if (!document.querySelector('[data-testid="settings-main-scroller"]')) return;
  var descriptions = findAiSettingsDescriptions();
  for (var i = 0; i < descriptions.length; i++) {
    ensureAiSettingsCardInColumn(findSettingsContentColumn(descriptions[i]));
  }
}

function scanAndInjectAiMenu() {
  try {
    // 1. Inject inline card cleanly into the Settings page vertical stack ("Models & Usage" or "Account")
    var descriptions = findAiSettingsDescriptions();
    for (var i = 0; i < descriptions.length; i++) {
      ensureAiSettingsCardInColumn(findSettingsContentColumn(descriptions[i]));
    }

    // 2. Inject "Without Account" next to the Welcome "Continue with Google" button and "Use API Key" next to inline "Sign In" links
    //    Skip in Remote Control mode (remote sessions always authenticate via Google Relay and cannot enter local No-Login mode).
    if (typeof isRemoteControlMode === 'function' && isRemoteControlMode()) {
      return;
    }
    var buttons = document.querySelectorAll('button, a');
    for (var j = 0; j < buttons.length; j++) {
      var btn = buttons[j];
      if (!btn || !btn.parentElement) continue;
      if (typeof btn.getAttribute === 'function' && (
        btn.getAttribute(LOGIN_BTN_MARKER) ||
        btn.getAttribute('data-agy-google-accounts-login-btn')
      )) continue;
      if (btn.parentElement.querySelector('[' + LOGIN_BTN_MARKER + ']')) continue;
      if (isAiChatNode(btn)) continue;

      var txt = getAiButtonText(btn);
      var isWelcomeGoogle = txt === 'Continue with Google' ||
        matchesAiI18nText(txt, ['4045493859610305799', '4610821313044294940', '5206008503195308193']) ||
        Boolean(typeof btn.querySelector === 'function' && btn.querySelector('img[src*="google_signin"]'));
      var isInlineSignIn = txt === 'Sign In' ||
        (txt === 'here' && isAuthHereContext(btn)) ||
        txt === 'Sign in with Google' ||
        matchesAiI18nText(txt, ['139795762522346525', '6425575505542409783']);
      if (isWelcomeGoogle || isInlineSignIn) {
        ensureAiInlineStyles();
        var apiBtn = document.createElement('button');
        apiBtn.type = 'button';
        apiBtn.setAttribute(LOGIN_BTN_MARKER, '1');
        if (isWelcomeGoogle) {
          apiBtn.className = 'agy-ai-btn';
          apiBtn.style.width = '100%';
          apiBtn.style.height = '42px';
          apiBtn.style.marginTop = '8px';
          apiBtn.style.padding = '0 16px';
          apiBtn.style.justifyContent = 'center';
          apiBtn.textContent = 'Without Account';
          apiBtn.addEventListener('click', function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            var b = ev.currentTarget;
            b.disabled = true;
            b.textContent = 'Starting without account...';
            var started = enterLocalByokModeViaBridge();
            if (!started) {
              b.disabled = false;
              b.textContent = 'Without Account';
              return;
            }
            waitForCoreRestart(12000).then(function () {
              reloadHostApp();
            });
          });
        } else {
          apiBtn.className = 'agy-ai-btn agy-ai-btn-sm';
          apiBtn.style.marginLeft = '8px';
          apiBtn.textContent = 'Use API Key';
          apiBtn.addEventListener('click', function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            openAiModelsModal();
          });
        }
        // Deterministic placement: always immediately after the anchor Google Sign-in button
        // (and before Saved Accounts button if already mounted).
        btn.parentElement.insertBefore(apiBtn, btn.nextSibling);
      }
    }
  } catch (_) {}
}

function registerAiSettingsNavInjector(fn) {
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

function installAiModelsMenu() {
  registerAiSettingsNavInjector(injectAiModelsSettingsCard);
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('agy:ai-config-changed', refreshAiModelsInlineCards);
    window.addEventListener('agy:native-sheet-closed', function (ev) {
      if (ev && ev.detail && ev.detail.sheetId === 'ai_models') {
        refreshAiModelsInlineCards();
      }
    });
  }

  function start() {
    if (!document.body) return;

    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('ai_models_menu', scanAndInjectAiMenu, {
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
        scanAndInjectAiMenu();
      }, delay);
    });
    scanAndInjectAiMenu();
    observer.observe(document.body, { childList: true, subtree: true });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

installAiModelsMenu();

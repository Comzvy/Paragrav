/**
 * patches/ai_models_menu/first_run.js - First-send API key gate and Turbo notice.
 *
 * Without a usable key, intercept send, keep the typed message, and open the
 * key form. Turbo stays the default; explain it once before the first command
 * and remember that the notice was shown.
 */

var FIRST_RUN_STYLE_ID = 'agy-first-run-styles';
var FIRST_RUN_KEY_CARD_ID = 'agy-first-run-key-card';
var FIRST_RUN_TURBO_CARD_ID = 'agy-first-run-turbo-card';
var TURBO_NOTICE_STORAGE_KEY = 'paragrav.turboNotice.v1';
var firstRunInstalled = false;
var firstRunKeyWatchTimer = 0;
var firstRunKeyWatchAttempts = 0;
var firstRunKeyWatchStartedAt = 0;
var firstRunPendingSend = false;
var FIRST_RUN_KEY_WATCH_MAX_ATTEMPTS = 20;
var FIRST_RUN_KEY_WATCH_MAX_MS = 60000;

function firstRunIsIndonesian() {
  try {
    var lang = '';
    if (typeof document !== 'undefined' && document.documentElement && document.documentElement.lang) {
      lang = String(document.documentElement.lang);
    }
    if (!lang && typeof navigator !== 'undefined' && navigator.language) {
      lang = String(navigator.language);
    }
    if (typeof chrome !== 'undefined' && chrome.i18n && typeof chrome.i18n.getMessage === 'function') {
      var appLbl = chrome.i18n.getMessage('8886642965462916654');
      if (appLbl && /tampilan/i.test(appLbl)) return true;
      if (appLbl && /appearance/i.test(appLbl)) return false;
      var sendLbl = chrome.i18n.getMessage('5518663260932931515');
      if (sendLbl && /turbo/i.test(sendLbl) && /tanpa|perintah/i.test(sendLbl)) return true;
    }
    return /^id\b/i.test(String(lang || '').trim());
  } catch (_) {
    return false;
  }
}

function firstRunText(en, id) {
  return firstRunIsIndonesian() ? id : en;
}

function firstRunHasTurboNoticeBeenShown() {
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.getItem === 'function') {
      return localStorage.getItem(TURBO_NOTICE_STORAGE_KEY) === '1';
    }
  } catch (_) {}
  return false;
}

function firstRunRememberTurboNotice() {
  try {
    if (typeof localStorage !== 'undefined' && localStorage && typeof localStorage.setItem === 'function') {
      localStorage.setItem(TURBO_NOTICE_STORAGE_KEY, '1');
    }
  } catch (_) {}
}

function firstRunModelSelectorNeedsKey() {
  try {
    if (typeof document === 'undefined' || typeof document.querySelector !== 'function') return false;
    var label = document.querySelector('[data-testid="model-selector-trigger-label"], [data-testid="model-selector-trigger"]');
    var text = label ? String(label.textContent || '') : '';
    return /byok-setup-required|configure api key|tambahkan api key|atur kunci api/i.test(text);
  } catch (_) {
    return false;
  }
}

function firstRunHasUsableCredential() {
  try {
    if (typeof isHybridModeViaBridge === 'function' && isHybridModeViaBridge()) {
      return true;
    }
  } catch (_) {}
  try {
    if (typeof loadAiConfig !== 'function') {
      return !firstRunModelSelectorNeedsKey();
    }
    var cfg = loadAiConfig();
    var profiles = cfg && Array.isArray(cfg.profiles) ? cfg.profiles : [];
    for (var i = 0; i < profiles.length; i++) {
      var p = profiles[i];
      if (!p || p.enabled === false) continue;
      if (typeof isConfigProfileUsableForDisplay === 'function' && isConfigProfileUsableForDisplay(p)) {
        return true;
      }
    }
    if (cfg && typeof cfg.apiKey === 'string' && cfg.apiKey.trim()) return true;
  } catch (_) {}
  return false;
}

function firstRunChatNeedsApiKey() {
  if (firstRunHasUsableCredential()) return false;
  if (firstRunModelSelectorNeedsKey()) return true;
  try {
    if (typeof isHybridModeViaBridge === 'function' && isHybridModeViaBridge()) return false;
  } catch (_) {}
  return true;
}

function firstRunIsTurboActive() {
  try {
    if (typeof document === 'undefined' || typeof document.querySelector !== 'function') return true;
    var btn = document.querySelector('[data-testid="permissions-selector-trigger"]');
    if (!btn) return true;
    var label = String(btn.getAttribute('aria-label') || '') + ' ' + String(btn.textContent || '');
    if (/request review|ask first|tanya dulu|minta tinjauan/i.test(label) && !/turbo/i.test(label)) {
      return false;
    }
    if (/\bauto\b|otomatis/i.test(label) && !/turbo/i.test(label)) return false;
    return true;
  } catch (_) {
    return true;
  }
}

function firstRunEnsureStyles() {
  if (typeof document === 'undefined') return;
  if (document.getElementById(FIRST_RUN_STYLE_ID)) return;
  var style = document.createElement('style');
  style.id = FIRST_RUN_STYLE_ID;
  style.textContent = [
    '#' + FIRST_RUN_KEY_CARD_ID + ',#' + FIRST_RUN_TURBO_CARD_ID + '{',
    '  position:fixed;left:50%;bottom:calc(88px + var(--agy-safe-bottom, env(safe-area-inset-bottom, 0px)));',
    '  transform:translateX(-50%);z-index:var(--agy-z-critical, 100050);width:min(420px, calc(100vw - 24px));',
    '  box-sizing:border-box;padding:16px;border-radius:20px;',
    '  background:var(--popover, var(--card, #ffffff));color:var(--foreground, #111111);',
    '  border:1px solid var(--border, rgba(15,23,42,0.12));',
    '  box-shadow:0 12px 32px rgba(15,23,42,0.16);',
    '  display:flex;flex-direction:column;gap:10px;',
    '}',
    'html.dark #' + FIRST_RUN_KEY_CARD_ID + ',html.dark #' + FIRST_RUN_TURBO_CARD_ID + ',',
    'body.theme-dark #' + FIRST_RUN_KEY_CARD_ID + ',body.theme-dark #' + FIRST_RUN_TURBO_CARD_ID + ',',
    'body.dark #' + FIRST_RUN_KEY_CARD_ID + ',body.dark #' + FIRST_RUN_TURBO_CARD_ID + '{',
    '  background:var(--popover, var(--card, #1e1f20));color:var(--foreground, #e3e3e3);',
    '  border-color:var(--border, rgba(255,255,255,0.12));',
    '  box-shadow:0 12px 32px rgba(0,0,0,0.45);',
    '}',
    '#' + FIRST_RUN_KEY_CARD_ID + ' h2,#' + FIRST_RUN_TURBO_CARD_ID + ' h2{',
    '  margin:0;font-size:16px;line-height:1.35;font-weight:650;',
    '}',
    '#' + FIRST_RUN_KEY_CARD_ID + ' p,#' + FIRST_RUN_TURBO_CARD_ID + ' p{',
    '  margin:0;font-size:14px;line-height:1.45;color:var(--muted-foreground, #5f6368);',
    '}',
    'html.dark #' + FIRST_RUN_KEY_CARD_ID + ' p,html.dark #' + FIRST_RUN_TURBO_CARD_ID + ' p,',
    'body.theme-dark #' + FIRST_RUN_KEY_CARD_ID + ' p,body.theme-dark #' + FIRST_RUN_TURBO_CARD_ID + ' p,',
    'body.dark #' + FIRST_RUN_KEY_CARD_ID + ' p,body.dark #' + FIRST_RUN_TURBO_CARD_ID + ' p{',
    '  color:var(--muted-foreground, #9aa0a6);',
    '}',
    '.agy-first-run-actions{display:flex;flex-wrap:wrap;gap:8px;}',
    '.agy-first-run-btn{',
    '  min-height:48px;padding:0 16px;border-radius:9999px;border:1px solid var(--border, rgba(15,23,42,0.14));',
    '  background:var(--secondary, rgba(15,23,42,0.06));color:inherit;font:inherit;font-weight:600;',
    '  cursor:pointer;display:inline-flex;align-items:center;justify-content:center;',
    '}',
    '.agy-first-run-btn-primary{',
    '  background:var(--primary, #1a73e8);color:var(--primary-foreground, #ffffff);',
    '  border-color:var(--primary, #1a73e8);',
    '}',
    '@media (max-width: 360px){',
    '  #' + FIRST_RUN_KEY_CARD_ID + ',#' + FIRST_RUN_TURBO_CARD_ID + '{width:calc(100vw - 16px);padding:14px;}',
    '  .agy-first-run-btn{flex:1 1 100%;}',
    '}'
  ].join('');
  (document.head || document.documentElement).appendChild(style);
}

function firstRunRemoveCard(id) {
  if (typeof document === 'undefined') return;
  var el = document.getElementById(id);
  if (el && el.parentNode) el.parentNode.removeChild(el);
}

function firstRunComposerText() {
  try {
    var editor = document.querySelector('.surface-composer [contenteditable="true"], [data-testid="conversation-view"] [contenteditable="true"], .agy-home [contenteditable="true"]');
    return editor ? String(editor.textContent || '') : '';
  } catch (_) {
    return '';
  }
}

function firstRunOpenKeyForm() {
  try {
    if (typeof openAiModelsModal === 'function') {
      openAiModelsModal(undefined, 'edit');
      return;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__agOpenAiModelsModal === 'function') {
      window.__agOpenAiModelsModal(undefined, 'edit');
    }
  } catch (_) {}
}

function firstRunShowKeyCard() {
  if (typeof document === 'undefined' || !document.body) return;
  firstRunEnsureStyles();
  firstRunRemoveCard(FIRST_RUN_TURBO_CARD_ID);
  var existing = document.getElementById(FIRST_RUN_KEY_CARD_ID);
  if (existing) return;

  var card = document.createElement('div');
  card.id = FIRST_RUN_KEY_CARD_ID;
  card.setAttribute('role', 'dialog');
  card.setAttribute('aria-live', 'polite');
  card.setAttribute('aria-labelledby', FIRST_RUN_KEY_CARD_ID + '-title');

  var title = document.createElement('h2');
  title.id = FIRST_RUN_KEY_CARD_ID + '-title';
  title.textContent = firstRunText('Add an API key', 'Tambahkan API key');

  var body = document.createElement('p');
  body.textContent = firstRunText(
    'Paragrav needs an API key before it can send this message. Your text stays in the box.',
    'Paragrav membutuhkan API key sebelum pesan ini bisa dikirim. Teks Anda tetap di kolom.'
  );

  var actions = document.createElement('div');
  actions.className = 'agy-first-run-actions';
  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'agy-first-run-btn agy-first-run-btn-primary';
  btn.textContent = firstRunText('Add API key', 'Tambahkan API key');
  btn.addEventListener('click', function () {
    firstRunOpenKeyForm();
    firstRunWatchForKey();
  });
  actions.appendChild(btn);

  card.appendChild(title);
  card.appendChild(body);
  card.appendChild(actions);
  document.body.appendChild(card);
  firstRunWatchForKey();
}

function firstRunStopKeyWatch() {
  if (firstRunKeyWatchTimer) {
    clearTimeout(firstRunKeyWatchTimer);
    firstRunKeyWatchTimer = 0;
  }
  firstRunKeyWatchAttempts = 0;
  firstRunKeyWatchStartedAt = 0;
}

function firstRunHideKeyCardIfReady() {
  if (firstRunChatNeedsApiKey()) return false;
  firstRunRemoveCard(FIRST_RUN_KEY_CARD_ID);
  firstRunStopKeyWatch();
  return true;
}

function firstRunWatchForKey() {
  if (firstRunKeyWatchTimer) return;
  firstRunKeyWatchAttempts = 0;
  firstRunKeyWatchStartedAt = Date.now();

  function scheduleNext() {
    if (firstRunKeyWatchAttempts >= FIRST_RUN_KEY_WATCH_MAX_ATTEMPTS ||
        (Date.now() - firstRunKeyWatchStartedAt) >= FIRST_RUN_KEY_WATCH_MAX_MS) {
      firstRunStopKeyWatch();
      return;
    }
    var delayMs = Math.min(5000, 400 * Math.pow(1.6, firstRunKeyWatchAttempts));
    firstRunKeyWatchAttempts++;
    firstRunKeyWatchTimer = setTimeout(function () {
      firstRunKeyWatchTimer = 0;
      if (typeof document !== 'undefined' && document.hidden) {
        scheduleNext();
        return;
      }
      if (!document.getElementById(FIRST_RUN_KEY_CARD_ID)) {
        firstRunStopKeyWatch();
        return;
      }
      if (!firstRunHideKeyCardIfReady()) {
        scheduleNext();
      }
    }, delayMs);
  }

  scheduleNext();
}

function firstRunOpenPermissions() {
  try {
    var btn = document.querySelector('[data-testid="permissions-selector-trigger"]');
    if (btn && typeof btn.click === 'function') btn.click();
  } catch (_) {}
}

function firstRunResumePendingSend() {
  if (!firstRunPendingSend) return;
  firstRunPendingSend = false;
  try {
    var btn = document.querySelector('button[data-testid="send-button"], button.agy-send-button, .agy-send-button');
    if (btn && typeof btn.click === 'function') btn.click();
  } catch (_) {}
}

function firstRunShowTurboCard() {
  if (typeof document === 'undefined' || !document.body) return;
  if (firstRunHasTurboNoticeBeenShown()) return;
  if (!firstRunIsTurboActive()) {
    firstRunRememberTurboNotice();
    return;
  }
  firstRunEnsureStyles();
  if (document.getElementById(FIRST_RUN_TURBO_CARD_ID)) return;

  var card = document.createElement('div');
  card.id = FIRST_RUN_TURBO_CARD_ID;
  card.setAttribute('role', 'dialog');
  card.setAttribute('aria-live', 'polite');
  card.setAttribute('aria-labelledby', FIRST_RUN_TURBO_CARD_ID + '-title');

  var title = document.createElement('h2');
  title.id = FIRST_RUN_TURBO_CARD_ID + '-title';
  title.textContent = firstRunText('Turbo is on', 'Turbo aktif');

  var body = document.createElement('p');
  body.textContent = firstRunText(
    'The agent can run commands on this device without asking you first. You can change this at any time.',
    'Agen dapat menjalankan perintah di perangkat ini tanpa bertanya dulu. Anda bisa mengubahnya kapan saja.'
  );

  var actions = document.createElement('div');
  actions.className = 'agy-first-run-actions';

  var keep = document.createElement('button');
  keep.type = 'button';
  keep.className = 'agy-first-run-btn agy-first-run-btn-primary';
  keep.textContent = firstRunText('Keep Turbo', 'Tetap pakai Turbo');
  keep.addEventListener('click', function () {
    firstRunRememberTurboNotice();
    firstRunRemoveCard(FIRST_RUN_TURBO_CARD_ID);
    firstRunResumePendingSend();
  });

  var change = document.createElement('button');
  change.type = 'button';
  change.className = 'agy-first-run-btn';
  change.textContent = firstRunText('Change permission', 'Ubah izin');
  change.addEventListener('click', function () {
    firstRunRememberTurboNotice();
    firstRunRemoveCard(FIRST_RUN_TURBO_CARD_ID);
    firstRunPendingSend = false;
    firstRunOpenPermissions();
  });

  actions.appendChild(keep);
  actions.appendChild(change);
  card.appendChild(title);
  card.appendChild(body);
  card.appendChild(actions);
  document.body.appendChild(card);
}

function firstRunIsSendButton(el) {
  if (!el || typeof el.closest !== 'function') return null;
  return el.closest('button[data-testid="send-button"], button.agy-send-button, .agy-send-button');
}

function firstRunIsComposerEditor(el) {
  if (!el) return false;
  if (el.isContentEditable) {
    return Boolean(el.closest && el.closest('.surface-composer, .agy-home, [data-testid="conversation-view"], [data-testid="input-box-bottom-toolbar"]'));
  }
  return false;
}

function firstRunShouldBlockSend() {
  if (firstRunChatNeedsApiKey()) {
    firstRunShowKeyCard();
    return true;
  }
  if (!firstRunHasTurboNoticeBeenShown() && firstRunIsTurboActive()) {
    firstRunPendingSend = true;
    firstRunShowTurboCard();
    return true;
  }
  return false;
}

function firstRunRewriteMissingKeyError() {
  if (typeof document === 'undefined' || typeof document.querySelectorAll !== 'function') return;
  if (!firstRunChatNeedsApiKey() && !firstRunModelSelectorNeedsKey()) return;
  var nodes = document.querySelectorAll('[data-testid="agent-error"], [data-testid="conversation-view"]');
  var found = false;
  for (var i = 0; i < nodes.length; i++) {
    var text = String(nodes[i].textContent || '');
    if (/no api key configured/i.test(text)) {
      found = true;
      break;
    }
  }
  if (found) firstRunShowKeyCard();
}

function installFirstRunUx() {
  if (firstRunInstalled) return;
  if (typeof document === 'undefined' || typeof window === 'undefined') return;
  firstRunInstalled = true;

  function start() {
    if (!document.body) return;
    firstRunEnsureStyles();

    document.addEventListener('click', function (ev) {
      try {
        var sendBtn = firstRunIsSendButton(ev.target);
        if (!sendBtn) return;
        if (firstRunShouldBlockSend()) {
          ev.preventDefault();
          ev.stopPropagation();
          if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
        }
      } catch (_) {}
    }, true);

    document.addEventListener('keydown', function (ev) {
      try {
        if (!ev || ev.key !== 'Enter' || ev.shiftKey || ev.isComposing) return;
        if (!firstRunIsComposerEditor(ev.target) && !firstRunIsComposerEditor(document.activeElement)) return;
        if (firstRunShouldBlockSend()) {
          ev.preventDefault();
          ev.stopPropagation();
          if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
        }
      } catch (_) {}
    }, true);

    window.addEventListener('agy:ai-config-changed', function () {
      firstRunHideKeyCardIfReady();
    });
    document.addEventListener('visibilitychange', function () {
      if (!document.hidden && document.getElementById(FIRST_RUN_KEY_CARD_ID)) {
        if (!firstRunHideKeyCardIfReady()) {
          firstRunWatchForKey();
        }
      }
    });

    var scheduler = window.__agDomScheduler;
    if (scheduler && typeof scheduler.subscribe === 'function') {
      scheduler.subscribe('first_run_ux', firstRunRewriteMissingKeyError, {
        debounceMs: 120,
        maxWaitMs: 500,
        contexts: ['chat', 'home'],
        runOnStart: true
      });
    } else if (typeof MutationObserver === 'function') {
      var obs = new MutationObserver(function () {
        firstRunRewriteMissingKeyError();
      });
      obs.observe(document.body, { childList: true, subtree: true });
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
}

installFirstRunUx();

// Keep a tiny public surface for tests without exposing API keys.
if (typeof window !== 'undefined') {
  window.__agFirstRunUx = {
    needsApiKey: firstRunChatNeedsApiKey,
    isTurboActive: firstRunIsTurboActive,
    turboNoticeShown: firstRunHasTurboNoticeBeenShown,
    composerText: firstRunComposerText,
    showKeyCard: firstRunShowKeyCard,
    showTurboCard: firstRunShowTurboCard
  };
}

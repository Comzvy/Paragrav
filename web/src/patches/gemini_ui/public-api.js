/**
 * patches/gemini_ui/public-api.js - Entrypoint and public API for the
 * Paragrav UI & Motion patch bundle (`patches/gemini_ui.js`).
 */

function installAllGeminiStyles() {
  try {
    if (typeof installGeminiTokens === 'function') installGeminiTokens();
  } catch (_) {}
  try {
    if (typeof installGeminiSurfaces === 'function') installGeminiSurfaces();
  } catch (_) {}
  try {
    if (typeof installGeminiComposer === 'function') installGeminiComposer();
  } catch (_) {}
  try {
    if (typeof installGeminiDrawer === 'function') installGeminiDrawer();
  } catch (_) {}
  try {
    if (typeof installGeminiSheets === 'function') installGeminiSheets();
  } catch (_) {}
}

function initGeminiUi() {
  var global = typeof window !== 'undefined' ? window : null;
  var doc = typeof document !== 'undefined' ? document : null;
  if (!global) return null;

  if ((typeof GEMINI_ALREADY_INSTALLED !== 'undefined' && GEMINI_ALREADY_INSTALLED) ||
      (global.__agGeminiUi && global.__agGeminiUi.__initialized)) {
    return global.__agGeminiUi || null;
  }

  if (typeof initGeminiLiteMotion === 'function') {
    try { initGeminiLiteMotion(doc); } catch (_) {}
  }
  if (typeof initGeminiBarPosition === 'function') {
    try { initGeminiBarPosition(doc); } catch (_) {}
  }

  if (doc && (doc.head || doc.documentElement)) {
    installAllGeminiStyles();
  }

  function mountBodyHooks() {
    installAllGeminiStyles();
    try {
      if (typeof installGeminiCustomThemeObserver === 'function') {
        installGeminiCustomThemeObserver(doc);
      } else if (typeof syncGeminiCustomTheme === 'function') {
        syncGeminiCustomTheme(doc);
      }
    } catch (_) {}
    try {
      if (typeof installGeminiDomHooks === 'function') {
        installGeminiDomHooks(doc);
      }
    } catch (_) {}
    try {
      if (typeof installHybridModeSheet === 'function') {
        installHybridModeSheet(doc);
      }
    } catch (_) {}
  }

  if (doc) {
    if (doc.body) {
      mountBodyHooks();
    } else if (typeof doc.addEventListener === 'function') {
      doc.addEventListener('DOMContentLoaded', mountBodyHooks, { once: true });
    }
  }

  var api = {
    __initialized: true,
    version: '2026.1',
    setAuraMode: typeof setGeminiAuraMode === 'function' ? setGeminiAuraMode : function () { return 'chat'; },
    getAuraMode: typeof getGeminiAuraMode === 'function' ? getGeminiAuraMode : function () { return 'chat'; },
    isCustomTheme: typeof isGeminiCustomTheme === 'function' ? isGeminiCustomTheme : function () { return false; },
    syncCustomTheme: typeof syncGeminiCustomTheme === 'function' ? syncGeminiCustomTheme : function () { return false; },
    triggerNewChatWave: typeof triggerGeminiNewChatWave === 'function' ? triggerGeminiNewChatWave : function () { return false; },
    syncState: typeof syncGeminiDomState === 'function' ? syncGeminiDomState : function () { return false; },
    isLiteMotion: typeof isGeminiLiteMotionEnabled === 'function' ? isGeminiLiteMotionEnabled : function () { return false; },
    setLiteMotion: typeof setGeminiLiteMotionEnabled === 'function' ? setGeminiLiteMotionEnabled : function () { return false; },
    getBarPosition: typeof getGeminiBarPosition === 'function' ? getGeminiBarPosition : function () { return 'top'; },
    setBarPosition: typeof setGeminiBarPosition === 'function' ? setGeminiBarPosition : function (p) { return p === 'bottom' ? 'bottom' : 'top'; },
    shortenAutoTitle: typeof shortenAutoConversationTitle === 'function' ? shortenAutoConversationTitle : function (s) { return s; },
    IDS: typeof GEMINI_IDS !== 'undefined' ? GEMINI_IDS : getGeminiIdsSafe(),
    CLASSES: typeof GEMINI_CLASSES !== 'undefined' ? GEMINI_CLASSES : getGeminiClassesSafe()
  };

  if (typeof shortenAutoConversationTitle === 'function' && !global.__agShortenAutoTitle) {
    global.__agShortenAutoTitle = shortenAutoConversationTitle;
  }
  global.__agGeminiUi = api;
  global.__agGeminiUiInstalled = true;
  return api;
}

initGeminiUi();

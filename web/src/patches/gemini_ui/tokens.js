/**
 * patches/gemini_ui/tokens.js - Paragrav Light & Dark theme custom
 * properties, Tailwind v4 `--color-*` cascade re-bindings, custom theme
 * passthrough observer, system-UI typography defaults, motion curves,
 * and clean scrollbars.
 *
 * When upstream `main.js` is on untouched factory Default Light or Default
 * Dark, Paragrav applies its refined default palette on `body`
 * (`data-agy-custom-theme="false"`). Whenever the user picks ANY non-default
 * Appearance preset (Solarized, Dracula, Nord, Catppuccin, Legacy, plugin
 * themes, etc.), High Contrast, or customizes Background / Foreground / Accent,
 * `data-agy-custom-theme="true"` is set on both `<html>` and `<body>` so
 * upstream's inline `<html style="...">` variables inherit cleanly and all
 * `--gem-*` surface/accent/aura tokens derive dynamically via `color-mix()`.
 */
'use strict';

var GEMINI_UPSTREAM_FACTORY_DEFAULTS = {
  light: {
    background: '#ffffff',
    foreground: '#0a0a0c',
    primary: '#2f75c3',
    shell: '#fafafa',
    card: '#ffffff'
  },
  dark: {
    background: '#070708',
    foreground: '#ffffff',
    primary: '#2f71e3',
    shell: '#111114',
    card: '#131317'
  }
};

var geminiCustomThemeObserver = null;
var geminiCustomThemeHtmlObserved = false;
var geminiCustomThemeBodyObserved = false;
var geminiLastSentAccentDirective = '';

function pushGeminiAccentToNative(doc, isCustom) {
  if (!doc || !doc.documentElement) return;
  try {
    // When Ambient Glass is active, Ambient Glass already owns the launcher icon color.
    if (doc.documentElement.getAttribute('data-agy-ambient') === 'true') return;
    if (typeof window === 'undefined' || !window.Android ||
        typeof window.Android.performHapticFeedback !== 'function') {
      return;
    }
    var primary = '';
    if (isCustom && doc.documentElement.style) {
      var raw = normalizeGeminiThemeColor(doc.documentElement.style.getPropertyValue('--primary'));
      if (/^#[0-9a-f]{6}$/i.test(raw)) {
        primary = raw.toUpperCase();
      }
    }
    var token = window.__AG_NATIVE_BRIDGE_TOKEN__ || '';
    if (!token) return;
    var directive = '__pref:theme_accent=' + (primary || 'default');
    // Never echo 'default' to the native bridge on boot or host-driven Ambient Glass
    // teardown unless a custom upstream accent was previously pushed.
    if (!primary && !geminiLastSentAccentDirective) return;
    if (directive === geminiLastSentAccentDirective) return;
    geminiLastSentAccentDirective = directive;
    window.Android.performHapticFeedback(token, directive);
  } catch (_) {}
}

function normalizeGeminiThemeColor(value) {
  if (typeof value !== 'string') return '';
  var v = value.trim().toLowerCase();
  if (!v) return '';
  if (v.charAt(0) === '#') {
    var hex = v.slice(1);
    if (hex.length === 3 && /^[0-9a-f]{3}$/.test(hex)) {
      return '#' + hex.charAt(0) + hex.charAt(0) + hex.charAt(1) + hex.charAt(1) + hex.charAt(2) + hex.charAt(2);
    }
    return '#' + hex;
  }
  var rgbMatch = v.match(/^rgb\(\s*(\d{1,3})[\s,]+(\d{1,3})[\s,]+(\d{1,3})\s*\)$/);
  if (rgbMatch) {
    var r = Math.max(0, Math.min(255, parseInt(rgbMatch[1], 10)));
    var g = Math.max(0, Math.min(255, parseInt(rgbMatch[2], 10)));
    var b = Math.max(0, Math.min(255, parseInt(rgbMatch[3], 10)));
    var toHex = function (n) {
      var s = n.toString(16);
      return s.length === 1 ? '0' + s : s;
    };
    return '#' + toHex(r) + toHex(g) + toHex(b);
  }
  return v;
}

function resolveGeminiThemePolarity(doc) {
  if (!doc) return 'light';
  var body = doc.body;
  if (body && body.classList) {
    if (body.classList.contains('theme-dark') || body.classList.contains('dark')) return 'dark';
    if (body.classList.contains('theme-light')) return 'light';
  }
  var html = doc.documentElement;
  if (html) {
    if (html.style && html.style.colorScheme) {
      var cs = String(html.style.colorScheme).trim().toLowerCase();
      if (cs === 'dark') return 'dark';
      if (cs === 'light') return 'light';
    }
    if (html.classList) {
      if (html.classList.contains('dark')) return 'dark';
      if (html.classList.contains('light')) return 'light';
    }
  }
  return 'light';
}

function detectGeminiCustomTheme(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement || !targetDoc.documentElement.style) {
    return false;
  }
  if (targetDoc.documentElement.getAttribute('data-agy-ambient') === 'true') {
    return true;
  }
  var htmlStyle = targetDoc.documentElement.style;
  var bg = normalizeGeminiThemeColor(htmlStyle.getPropertyValue('--background'));
  var fg = normalizeGeminiThemeColor(htmlStyle.getPropertyValue('--foreground'));
  var primary = normalizeGeminiThemeColor(htmlStyle.getPropertyValue('--primary'));

  /* Pre-hydration (before main.js applies S_()): stay on default Gemini palette. */
  if (!bg && !fg && !primary) {
    return false;
  }

  var shell = normalizeGeminiThemeColor(htmlStyle.getPropertyValue('--shell'));
  var card = normalizeGeminiThemeColor(htmlStyle.getPropertyValue('--card'));
  var polarity = resolveGeminiThemePolarity(targetDoc);
  var defaults = polarity === 'dark'
    ? GEMINI_UPSTREAM_FACTORY_DEFAULTS.dark
    : GEMINI_UPSTREAM_FACTORY_DEFAULTS.light;

  var isFactoryDefault =
    bg === defaults.background &&
    fg === defaults.foreground &&
    primary === defaults.primary &&
    (!shell || shell === defaults.shell) &&
    (!card || card === defaults.card);

  return !isFactoryDefault;
}

function syncGeminiCustomTheme(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return false;
  var attr = (typeof GEMINI_ATTRS !== 'undefined' && GEMINI_ATTRS.CUSTOM_THEME)
    ? GEMINI_ATTRS.CUSTOM_THEME
    : 'data-agy-custom-theme';
  var isCustom = detectGeminiCustomTheme(targetDoc);
  var val = isCustom ? 'true' : 'false';

  try {
    if (targetDoc.documentElement.getAttribute(attr) !== val) {
      targetDoc.documentElement.setAttribute(attr, val);
    }
  } catch (_) {}

  try {
    if (targetDoc.body && targetDoc.body.getAttribute(attr) !== val) {
      targetDoc.body.setAttribute(attr, val);
    }
  } catch (_) {}

  pushGeminiAccentToNative(targetDoc, isCustom);

  return isCustom;
}

function isGeminiCustomTheme() {
  if (typeof document === 'undefined' || !document.documentElement) return false;
  var attr = (typeof GEMINI_ATTRS !== 'undefined' && GEMINI_ATTRS.CUSTOM_THEME)
    ? GEMINI_ATTRS.CUSTOM_THEME
    : 'data-agy-custom-theme';
  return document.documentElement.getAttribute(attr) === 'true';
}

function installGeminiCustomThemeObserver(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return false;

  syncGeminiCustomTheme(targetDoc);

  if (typeof MutationObserver !== 'function') return true;

  if (!geminiCustomThemeObserver) {
    geminiCustomThemeObserver = new MutationObserver(function () {
      syncGeminiCustomTheme(targetDoc);
    });
  }

  if (!geminiCustomThemeHtmlObserved) {
    try {
      geminiCustomThemeObserver.observe(targetDoc.documentElement, {
        attributes: true,
        attributeFilter: ['style', 'class', 'data-agy-ambient']
      });
      geminiCustomThemeHtmlObserved = true;
    } catch (_) {}
  }

  if (targetDoc.body && !geminiCustomThemeBodyObserved) {
    try {
      geminiCustomThemeObserver.observe(targetDoc.body, {
        attributes: true,
        attributeFilter: ['class']
      });
      geminiCustomThemeBodyObserved = true;
    } catch (_) {}
  }

  return true;
}

function getGeminiTokensCss() {
  return [
    '/* === Paragrav Document Canvas Fallbacks (Default Themes Only) === */',
    'html.light:not([data-agy-custom-theme="true"]) {',
    '  --bg-main: #FBF9F7;',
    '  --background: #FBF9F7;',
    '  --color-background: #FBF9F7;',
    '  --body-background: #FBF9F7;',
    '  background-color: #FBF9F7;',
    '}',
    'html.dark:not([data-agy-custom-theme="true"]) {',
    '  --bg-main: #131314;',
    '  --background: #131314;',
    '  --color-background: #131314;',
    '  --body-background: #131314;',
    '  background-color: #131314;',
    '}',
    '',
    '/* === Custom Theme Document Canvas Passthrough === */',
    'html[data-agy-custom-theme="true"],',
    'html.light[data-agy-custom-theme="true"],',
    'html.dark[data-agy-custom-theme="true"] {',
    '  --bg-main: var(--background);',
    '  --bg-card: var(--card);',
    '  --accent-glow: var(--primary);',
    '  --text-primary: var(--foreground);',
    '  --text-secondary: var(--muted-foreground);',
    '  --body-background: var(--background);',
    '  background-color: var(--background);',
    '}',
    '',
    '/* === Shared Typography, Radii & Motion Tokens === */',
    'body,',
    'body[data-agy-theme] {',
    '  --font-sans: "Inter", system-ui, -apple-system, BlinkMacSystemFont, Roboto, "Segoe UI", sans-serif;',
    '  --default-font-family: var(--font-sans);',
    '  --font-mono: "JetBrains Mono", "Roboto Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;',
    '  --default-mono-font-family: var(--font-mono);',
    '  --gem-chat-font-size: var(--text-base, 0.875rem);',
    '  --gem-chat-line-height: 1.55;',
    '  --gem-chat-letter-spacing: 0em;',
    '  --nux-radius-md: 16px;',
    '  --nux-radius-lg: 24px;',
    '  --nux-radius-xl: 28px;',
    '  --nux-radius-2xl: 28px;',
    '  --nux-radius-pill: 9999px;',
    '  --nux-composer-radius: 32px;',
    '  --nux-composer-frame-radius: 33px;',
    '  --radius-md: 14px;',
    '  --radius-lg: 24px;',
    '  --radius-xl: 28px;',
    '  --radius-2xl: 28px;',
    '  --radius-3xl: 32px;',
    '  --gem-avatar-teal: #01897A;',
    '  --gem-ease-emphasized: cubic-bezier(0.22, 1, 0.36, 1);',
    '  --gem-ease-enter: cubic-bezier(0.22, 1, 0.36, 1);',
    '  --gem-ease-exit: cubic-bezier(0.2, 0.9, 0.3, 1);',
    '  --gem-ease-wave: cubic-bezier(0.22, 1, 0.36, 1);',
    '  --gem-dur-drawer-open: 220ms;',
    '  --gem-dur-drawer-close: 190ms;',
    '  --gem-dur-sheet-open: 220ms;',
    '  --gem-dur-sheet-close: 170ms;',
    '  --gem-dur-popover-open: 140ms;',
    '  --gem-dur-popover-close: 100ms;',
    '  --ease-expo-out: cubic-bezier(0.22, 1, 0.36, 1);',
    '  --ease-cubic-out: cubic-bezier(0.22, 1, 0.36, 1);',
    '  --home-glow: transparent;',
    '  font-family: var(--font-sans);',
    '  background-color: var(--background);',
    '  color: var(--foreground);',
    '  -webkit-font-smoothing: antialiased;',
    '  text-rendering: auto;',
    '}',
    'body[data-agy-font="inter"] {',
    '  --font-sans: "Inter", system-ui, -apple-system, BlinkMacSystemFont, Roboto, "Segoe UI", sans-serif;',
    '  --default-font-family: var(--font-sans);',
    '}',
    '',
    '/* === Paragrav Default Light Theme Palette (untouched Default Light only) === */',
    'html.light:not([data-agy-custom-theme="true"]) body:not(.dark):not(.theme-dark):not([data-agy-custom-theme="true"]),',
    'html:not([data-agy-custom-theme="true"]) body.theme-light:not([data-agy-custom-theme="true"]),',
    'html:not([data-agy-custom-theme="true"]) body[data-agy-theme]:not(.dark):not(.theme-dark):not([data-agy-custom-theme="true"]) {',
    '  --bg-main: #FBF9F7;',
    '  --background: #FBF9F7;',
    '  --body-background: #FBF9F7;',
    '  --shell: #FBF9F7;',
    '  --shell-canvas: #FBF9F7;',
    '  --content: #FBF9F7;',
    '  --sidebar: #FBF9F7;',
    '  --sidebar-secondary: #EDEBE9;',
    '  --sidebar-muted: #F3F1EE;',
    '  --card: #FFFFFF;',
    '  --popover: #FFFFFF;',
    '  --popover-foreground: #000000;',
    '  --surface: #FFFFFF;',
    '  --glass: #FFFFFF;',
    '  --border: #EBEBEB;',
    '  --card-border: #EBEBEB;',
    '  --glass-border: #EBEBEB;',
    '  --glass-highlight: transparent;',
    '  --secondary: #F1F3F7;',
    '  --muted: #F3F1EE;',
    '  --foreground: #000000;',
    '  --secondary-foreground: #434545;',
    '  --muted-foreground: #706E6C;',
    '  --placeholder: #717574;',
    '  --primary: #3185FF;',
    '  --primary-foreground: #FFFFFF;',
    '  --cta: #3185FF;',
    '  --cta-foreground: #FFFFFF;',
    '  --link: #0B57D0;',
    '  --scrim: rgba(0, 0, 0, 0.21);',
    '  --focus-ring-color: rgba(49, 133, 255, 0.34);',
    '  --focus-ring-offset-color: #FBF9F7;',
    '  --glass-shadow: 0 4px 16px rgba(24, 72, 130, 0.10), 0 1px 4px rgba(0, 0, 0, 0.05);',
    '  --onyx-frame: #F3F1EE;',
    '  --onyx-well: #F1F3F7;',
    '  --onyx-raised: #FFFFFF;',
    '  --onyx-selected: #EDEBE9;',
    '  --onyx-key: #F1F3F7;',
    '  /* Re-bind Tailwind v4 --color-* aliases so utilities inherit body tokens */',
    '  --color-background: #FBF9F7;',
    '  --color-foreground: #000000;',
    '  --color-border: #EBEBEB;',
    '  --color-card: #FFFFFF;',
    '  --color-card-border: #EBEBEB;',
    '  --color-popover: #FFFFFF;',
    '  --color-glass: #FFFFFF;',
    '  --color-shell: #FBF9F7;',
    '  --color-muted: #F3F1EE;',
    '  --color-muted-foreground: #706E6C;',
    '  --color-placeholder: #717574;',
    '  --color-primary: #3185FF;',
    '  --color-primary-foreground: #FFFFFF;',
    '  --color-secondary: #F1F3F7;',
    '  --color-secondary-foreground: #434545;',
    '  --color-sidebar: #FBF9F7;',
    '  --color-sidebar-secondary: #EDEBE9;',
    '  --color-sidebar-muted: #F3F1EE;',
    '  --color-link: #0B57D0;',
    '  --color-overlay-default: rgba(0, 0, 0, 0.21);',
    '  /* Gemini helper tokens (Default Light) */',
    '  --gem-fab-blue: #3185FF;',
    '  --gem-fab-blue-ink: #FFFFFF;',
    '  --gem-canvas: #FBF9F7;',
    '  --gem-surface: #FFFFFF;',
    '  --gem-surface-tonal: #F1F3F7;',
    '  --gem-surface-pill: #EAEEF6;',
    '  --gem-ink: #000000;',
    '  --gem-ink-body: #1F1F1F;',
    '  --gem-ink-secondary: #434545;',
    '  --gem-ink-muted: #706E6C;',
    '  --gem-ink-subtle: #727272;',
    '  --gem-divider: #EBEBEB;',
    '  --gem-composer-border: rgba(15, 23, 42, 0.06);',
    '  --gem-composer-focus-border: rgba(49, 133, 255, 0.16);',
    '  --gem-composer-divider: rgba(0, 0, 0, 0.05);',
    '  --gem-caret: #0B57D0;',
    '  --gem-skeleton: #E0DFDD;',
    '  --gem-skeleton-hi: #ECEBE9;',
    '  --gem-voice-bg: #DDF0FE;',
    '  --gem-voice-bg-task: #E0E7FF;',
    '  --gem-voice-ink: #000000;',
    '  --gem-voice-ink-task: #1A237E;',
    '  --gem-send-disabled-bg: rgba(49, 133, 255, 0.12);',
    '  --gem-send-disabled-ink: rgba(11, 87, 208, 0.48);',
    '  --gem-stop-bg: #1F1F1F;',
    '  --gem-stop-ink: #FFFFFF;',
    '  --gem-user-bubble: #EFECE8;',
    '  --gem-user-bubble-border: rgba(0, 0, 0, 0.04);',
    '  --gem-code-bg: #F3F1EE;',
    '  --gem-code-header: #EAE7E3;',
    '  --gem-code-border: #E4E1DC;',
    '  --gem-thinking-bg: #F3F1EE;',
    '  --gem-ripple: rgba(0, 0, 0, 0.10);',
    '  --gem-hover: rgba(0, 0, 0, 0.06);',
    '  --gem-aura-chat: radial-gradient(120% 44% at 50% 100%, #B7DDFD 0%, #C9E2F8 28%, #DEEFFB 52%, #EFF5FB 76%, rgba(251, 249, 247, 0) 100%);',
    '  --gem-aura-task: radial-gradient(125% 48% at 50% 100%, #7399FC 0%, #98B6F9 26%, #B2CBFC 46%, #D0E0FC 68%, #F1F3FA 86%, rgba(251, 249, 247, 0) 100%);',
    '  --gem-drawer-fade: linear-gradient(to bottom, rgba(251, 249, 247, 0) 0%, rgba(251, 249, 247, 0.88) 65%, #FBF9F7 100%);',
    '  --gem-shadow-composer: 0 4px 16px rgba(24, 72, 130, 0.10), 0 1px 4px rgba(0, 0, 0, 0.05);',
    '  --gem-shadow-composer-focused: 0 6px 22px rgba(24, 72, 130, 0.14), 0 2px 6px rgba(0, 0, 0, 0.06);',
    '  --gem-shadow-popover: 0 12px 32px rgba(0, 0, 0, 0.10), 0 2px 8px rgba(0, 0, 0, 0.04);',
    '  --gem-shadow-pill: 0 1px 4px rgba(0, 0, 0, 0.08);',
    '  --gem-shadow-fab: 0 2px 10px rgba(0, 0, 0, 0.08), 0 1px 2px rgba(0, 0, 0, 0.04);',
    '  --gem-shadow-fab-blue: 0 4px 12px rgba(49, 133, 255, 0.30);',
    '  --gem-shadow-modal: 0 14px 36px rgba(0, 0, 0, 0.14), 0 2px 8px rgba(0, 0, 0, 0.06);',
    '  --gem-scrollbar-thumb: rgba(0, 0, 0, 0.18);',
    '  --gem-scrollbar-thumb-hover: rgba(0, 0, 0, 0.32);',
    '  --gem-header-fade: linear-gradient(to bottom, #FBF9F7 0%, rgba(251, 249, 247, 0.88) 45%, rgba(251, 249, 247, 0) 100%);',
    '  --gem-hdr-pill-bg: #F1F3F7;',
    '  --gem-hdr-pill-border: #EBEBEB;',
    '}',
    '',
    '/* === Paragrav Default Dark Theme Palette (untouched Default Dark only) === */',
    'html.dark:not([data-agy-custom-theme="true"]) body:not(.theme-light):not([data-agy-custom-theme="true"]),',
    'html:not([data-agy-custom-theme="true"]) body.theme-dark:not([data-agy-custom-theme="true"]),',
    'html:not([data-agy-custom-theme="true"]) body.dark:not([data-agy-custom-theme="true"]),',
    'html:not([data-agy-custom-theme="true"]) body[data-agy-theme].dark:not([data-agy-custom-theme="true"]),',
    'html:not([data-agy-custom-theme="true"]) body[data-agy-theme].theme-dark:not([data-agy-custom-theme="true"]) {',
    '  --bg-main: #131314;',
    '  --background: #131314;',
    '  --body-background: #131314;',
    '  --shell: #131314;',
    '  --shell-canvas: #131314;',
    '  --content: #131314;',
    '  --sidebar: #131314;',
    '  --sidebar-secondary: #282A2C;',
    '  --sidebar-muted: #1E1F20;',
    '  --card: #1E1F20;',
    '  --popover: #1E1F20;',
    '  --popover-foreground: #E3E3E3;',
    '  --surface: #1E1F20;',
    '  --glass: #1E1F20;',
    '  --border: rgba(255, 255, 255, 0.10);',
    '  --card-border: rgba(255, 255, 255, 0.10);',
    '  --glass-border: rgba(255, 255, 255, 0.10);',
    '  --glass-highlight: transparent;',
    '  --secondary: #282A2C;',
    '  --muted: #1E1F20;',
    '  --foreground: #E3E3E3;',
    '  --secondary-foreground: #C4C7C5;',
    '  --muted-foreground: #9AA0A6;',
    '  --placeholder: #8E918F;',
    '  --primary: #8AB4F8;',
    '  --primary-foreground: #062E6F;',
    '  --cta: #3185FF;',
    '  --cta-foreground: #FFFFFF;',
    '  --link: #8AB4F8;',
    '  --scrim: rgba(0, 0, 0, 0.52);',
    '  --focus-ring-color: rgba(138, 180, 248, 0.36);',
    '  --focus-ring-offset-color: #131314;',
    '  --glass-shadow: 0 6px 20px rgba(0, 0, 0, 0.45), 0 0 0 1px rgba(255, 255, 255, 0.08);',
    '  --onyx-frame: #1E1F20;',
    '  --onyx-well: #282A2C;',
    '  --onyx-raised: #1E1F20;',
    '  --onyx-selected: #282A2C;',
    '  --onyx-key: #282A2C;',
    '  /* Re-bind Tailwind v4 --color-* aliases so utilities inherit body tokens */',
    '  --color-background: #131314;',
    '  --color-foreground: #E3E3E3;',
    '  --color-border: rgba(255, 255, 255, 0.10);',
    '  --color-card: #1E1F20;',
    '  --color-card-border: rgba(255, 255, 255, 0.10);',
    '  --color-popover: #1E1F20;',
    '  --color-glass: #1E1F20;',
    '  --color-shell: #131314;',
    '  --color-muted: #1E1F20;',
    '  --color-muted-foreground: #9AA0A6;',
    '  --color-placeholder: #8E918F;',
    '  --color-primary: #8AB4F8;',
    '  --color-primary-foreground: #062E6F;',
    '  --color-secondary: #282A2C;',
    '  --color-secondary-foreground: #C4C7C5;',
    '  --color-sidebar: #131314;',
    '  --color-sidebar-secondary: #282A2C;',
    '  --color-sidebar-muted: #1E1F20;',
    '  --color-link: #8AB4F8;',
    '  --color-overlay-default: rgba(0, 0, 0, 0.52);',
    '  /* Gemini helper tokens (Default Dark) */',
    '  --gem-fab-blue: #3185FF;',
    '  --gem-fab-blue-ink: #FFFFFF;',
    '  --gem-canvas: #131314;',
    '  --gem-surface: #1E1F20;',
    '  --gem-surface-tonal: #282A2C;',
    '  --gem-surface-pill: #333537;',
    '  --gem-ink: #E3E3E3;',
    '  --gem-ink-body: #E3E3E3;',
    '  --gem-ink-secondary: #C4C7C5;',
    '  --gem-ink-muted: #9AA0A6;',
    '  --gem-ink-subtle: #9AA0A6;',
    '  --gem-divider: rgba(255, 255, 255, 0.10);',
    '  --gem-composer-border: rgba(255, 255, 255, 0.09);',
    '  --gem-composer-focus-border: rgba(138, 180, 248, 0.24);',
    '  --gem-composer-divider: rgba(255, 255, 255, 0.06);',
    '  --gem-caret: #8AB4F8;',
    '  --gem-skeleton: #2B2C2E;',
    '  --gem-skeleton-hi: #36383B;',
    '  --gem-voice-bg: #1F3447;',
    '  --gem-voice-bg-task: #262B4A;',
    '  --gem-voice-ink: #E3E3E3;',
    '  --gem-voice-ink-task: #E3E3E3;',
    '  --gem-send-disabled-bg: rgba(138, 180, 248, 0.14);',
    '  --gem-send-disabled-ink: rgba(138, 180, 248, 0.50);',
    '  --gem-stop-bg: #E3E3E3;',
    '  --gem-stop-ink: #131314;',
    '  --gem-user-bubble: #282A2C;',
    '  --gem-user-bubble-border: rgba(255, 255, 255, 0.06);',
    '  --gem-code-bg: #1E1F20;',
    '  --gem-code-header: #282A2C;',
    '  --gem-code-border: rgba(255, 255, 255, 0.08);',
    '  --gem-thinking-bg: #1E1F20;',
    '  --gem-ripple: rgba(255, 255, 255, 0.10);',
    '  --gem-hover: rgba(255, 255, 255, 0.07);',
    '  --gem-aura-chat: radial-gradient(120% 44% at 50% 100%, rgba(49, 133, 255, 0.22) 0%, rgba(56, 118, 224, 0.12) 38%, rgba(26, 46, 78, 0.06) 72%, rgba(19, 19, 20, 0) 100%);',
    '  --gem-aura-task: radial-gradient(125% 48% at 50% 100%, rgba(115, 153, 252, 0.28) 0%, rgba(124, 116, 245, 0.14) 40%, rgba(46, 42, 92, 0.06) 75%, rgba(19, 19, 20, 0) 100%);',
    '  --gem-drawer-fade: linear-gradient(to bottom, rgba(19, 19, 20, 0) 0%, rgba(19, 19, 20, 0.88) 65%, #131314 100%);',
    '  --gem-shadow-composer: 0 6px 20px rgba(0, 0, 0, 0.45), 0 0 0 1px rgba(255, 255, 255, 0.08);',
    '  --gem-shadow-composer-focused: 0 8px 26px rgba(0, 0, 0, 0.56), 0 0 0 1px rgba(138, 180, 248, 0.22);',
    '  --gem-shadow-popover: 0 14px 36px rgba(0, 0, 0, 0.58), 0 0 0 1px rgba(255, 255, 255, 0.09);',
    '  --gem-shadow-pill: 0 1px 4px rgba(0, 0, 0, 0.35), 0 0 0 1px rgba(255, 255, 255, 0.08);',
    '  --gem-shadow-fab: 0 4px 14px rgba(0, 0, 0, 0.45), 0 0 0 1px rgba(255, 255, 255, 0.08);',
    '  --gem-shadow-fab-blue: 0 4px 14px rgba(49, 133, 255, 0.38);',
    '  --gem-shadow-modal: 0 18px 44px rgba(0, 0, 0, 0.56), 0 0 0 1px rgba(255, 255, 255, 0.08);',
    '  --gem-scrollbar-thumb: rgba(255, 255, 255, 0.18);',
    '  --gem-scrollbar-thumb-hover: rgba(255, 255, 255, 0.30);',
    '  --gem-header-fade: linear-gradient(to bottom, #131314 0%, rgba(19, 19, 20, 0.88) 45%, rgba(19, 19, 20, 0) 100%);',
    '  --gem-hdr-pill-bg: #282A2C;',
    '  --gem-hdr-pill-border: rgba(255, 255, 255, 0.10);',
    '}',
    '',
    '/* === Custom Theme Dynamic Cascade (Presets + Custom Background/Foreground/Accent) === */',
    'html[data-agy-custom-theme="true"] body,',
    'body[data-agy-custom-theme="true"] {',
    '  --bg-main: var(--background);',
    '  --body-background: var(--background);',
    '  --shell-canvas: var(--shell, var(--background));',
    '  --popover: var(--card);',
    '  --popover-foreground: var(--foreground);',
    '  --surface: var(--card);',
    '  --cta: var(--primary);',
    '  --cta-foreground: var(--primary-foreground);',
    '  --link: var(--primary);',
    '  --color-link: var(--primary);',
    '  --color-popover: var(--card);',
    '  --color-glass: var(--glass, var(--card));',
    '  --color-shell: var(--shell, var(--background));',
    '  --color-overlay-default: var(--scrim, rgba(0, 0, 0, 0.36));',
    '  --focus-ring-color: var(--primary);',
    '  --focus-ring-offset-color: var(--background);',
    '  --glass-shadow: 0 4px 16px rgba(0, 0, 0, 0.14), 0 0 0 1px var(--border);',
    '  /* Dynamic Gemini helper tokens derived from upstream custom theme variables */',
    '  --gem-fab-blue: var(--primary);',
    '  --gem-fab-blue-ink: var(--primary-foreground);',
    '  --gem-canvas: var(--background);',
    '  --gem-surface: var(--card);',
    '  --gem-surface-tonal: var(--secondary);',
    '  --gem-surface-pill: var(--secondary);',
    '  --gem-ink: var(--foreground);',
    '  --gem-ink-body: var(--foreground);',
    '  --gem-ink-secondary: var(--secondary-foreground);',
    '  --gem-ink-muted: var(--muted-foreground);',
    '  --gem-ink-subtle: var(--muted-foreground);',
    '  --gem-divider: var(--border);',
    '  --gem-composer-border: var(--border);',
    '  --gem-composer-focus-border: var(--primary);',
    '  --gem-composer-divider: var(--border);',
    '  --gem-caret: var(--primary);',
    '  --gem-skeleton: var(--muted);',
    '  --gem-skeleton-hi: var(--secondary);',
    '  --gem-voice-bg: var(--secondary);',
    '  --gem-voice-bg-task: var(--secondary);',
    '  --gem-voice-ink: var(--foreground);',
    '  --gem-voice-ink-task: var(--foreground);',
    '  --gem-send-disabled-bg: var(--muted);',
    '  --gem-send-disabled-ink: var(--muted-foreground);',
    '  --gem-stop-bg: var(--foreground);',
    '  --gem-stop-ink: var(--background);',
    '  --gem-user-bubble: var(--secondary);',
    '  --gem-user-bubble-border: var(--border);',
    '  --gem-code-bg: var(--muted);',
    '  --gem-code-header: var(--secondary);',
    '  --gem-code-border: var(--border);',
    '  --gem-thinking-bg: var(--muted);',
    '  --gem-ripple: rgba(128, 128, 128, 0.16);',
    '  --gem-hover: rgba(128, 128, 128, 0.10);',
    '  --gem-aura-chat: none;',
    '  --gem-aura-task: none;',
    '  --gem-drawer-fade: linear-gradient(to bottom, transparent 0%, var(--sidebar, var(--background)) 100%);',
    '  --gem-shadow-composer: 0 4px 16px rgba(0, 0, 0, 0.14), 0 0 0 1px var(--border);',
    '  --gem-shadow-composer-focused: 0 6px 22px rgba(0, 0, 0, 0.18), 0 0 0 1px var(--primary);',
    '  --gem-shadow-popover: 0 12px 32px rgba(0, 0, 0, 0.20), 0 0 0 1px var(--border);',
    '  --gem-shadow-pill: 0 1px 4px rgba(0, 0, 0, 0.12), 0 0 0 1px var(--border);',
    '  --gem-shadow-fab: 0 3px 12px rgba(0, 0, 0, 0.18), 0 0 0 1px var(--border);',
    '  --gem-shadow-fab-blue: 0 4px 12px rgba(0, 0, 0, 0.22);',
    '  --gem-shadow-modal: 0 16px 40px rgba(0, 0, 0, 0.24), 0 0 0 1px var(--border);',
    '  --gem-scrollbar-thumb: var(--border);',
    '  --gem-scrollbar-thumb-hover: var(--muted-foreground);',
    '  --gem-header-fade: none;',
    '  --gem-hdr-pill-bg: var(--secondary);',
    '  --gem-hdr-pill-border: var(--border);',
    '}',
    'html.dark[data-agy-custom-theme="true"] body,',
    'body.dark[data-agy-custom-theme="true"],',
    'body.theme-dark[data-agy-custom-theme="true"] {',
    '  --glass-shadow: 0 6px 20px rgba(0, 0, 0, 0.45), 0 0 0 1px var(--border);',
    '  --gem-shadow-composer: 0 6px 20px rgba(0, 0, 0, 0.44), 0 0 0 1px var(--border);',
    '  --gem-shadow-popover: 0 14px 36px rgba(0, 0, 0, 0.56), 0 0 0 1px var(--border);',
    '  --gem-shadow-pill: 0 1px 4px rgba(0, 0, 0, 0.34), 0 0 0 1px var(--border);',
    '  --gem-shadow-fab: 0 4px 14px rgba(0, 0, 0, 0.44), 0 0 0 1px var(--border);',
    '  --gem-shadow-modal: 0 18px 44px rgba(0, 0, 0, 0.54), 0 0 0 1px var(--border);',
    '}',
    '@supports (color: color-mix(in srgb, red, transparent)) {',
    '  html[data-agy-custom-theme="true"] body,',
    '  body[data-agy-custom-theme="true"] {',
    '    --focus-ring-color: color-mix(in srgb, var(--primary) 36%, transparent);',
    '    --gem-surface-tonal: var(--secondary, color-mix(in srgb, var(--foreground) 7%, var(--background)));',
    '    --gem-surface-pill: color-mix(in srgb, var(--primary) 13%, var(--card));',
    '    --gem-composer-focus-border: color-mix(in srgb, var(--primary) 38%, transparent);',
    '    --gem-composer-divider: color-mix(in srgb, var(--foreground) 8%, transparent);',
    '    --gem-skeleton: color-mix(in srgb, var(--foreground) 12%, var(--background));',
    '    --gem-skeleton-hi: color-mix(in srgb, var(--foreground) 20%, var(--background));',
    '    --gem-voice-bg: color-mix(in srgb, var(--primary) 18%, var(--card));',
    '    --gem-voice-bg-task: color-mix(in srgb, var(--primary) 26%, var(--card));',
    '    --gem-send-disabled-bg: color-mix(in srgb, var(--primary) 14%, transparent);',
    '    --gem-send-disabled-ink: color-mix(in srgb, var(--primary) 54%, var(--muted-foreground));',
    '    --gem-user-bubble: color-mix(in srgb, var(--foreground) 8%, var(--background));',
    '    --gem-user-bubble-border: color-mix(in srgb, var(--foreground) 7%, transparent);',
    '    --gem-code-bg: color-mix(in srgb, var(--foreground) 5%, var(--background));',
    '    --gem-code-header: color-mix(in srgb, var(--foreground) 9%, var(--background));',
    '    --gem-ripple: color-mix(in srgb, var(--foreground) 11%, transparent);',
    '    --gem-hover: color-mix(in srgb, var(--foreground) 7%, transparent);',
    '    --gem-aura-chat: radial-gradient(120% 44% at 50% 100%, color-mix(in srgb, var(--primary) 24%, transparent) 0%, color-mix(in srgb, var(--primary) 13%, transparent) 38%, color-mix(in srgb, var(--primary) 5%, transparent) 72%, transparent 100%);',
    '    --gem-aura-task: radial-gradient(125% 48% at 50% 100%, color-mix(in srgb, var(--primary) 30%, transparent) 0%, color-mix(in srgb, var(--primary) 16%, transparent) 40%, color-mix(in srgb, var(--primary) 6%, transparent) 75%, transparent 100%);',
    '    --gem-drawer-fade: linear-gradient(to bottom, transparent 0%, color-mix(in srgb, var(--sidebar, var(--background)) 88%, transparent) 65%, var(--sidebar, var(--background)) 100%);',
    '    --gem-shadow-composer-focused: 0 6px 22px color-mix(in srgb, var(--primary) 18%, rgba(0, 0, 0, 0.16)), 0 0 0 1px color-mix(in srgb, var(--primary) 34%, transparent);',
    '    --gem-shadow-fab-blue: 0 4px 12px color-mix(in srgb, var(--primary) 34%, transparent);',
    '    --gem-scrollbar-thumb: color-mix(in srgb, var(--foreground) 20%, transparent);',
    '    --gem-scrollbar-thumb-hover: color-mix(in srgb, var(--foreground) 34%, transparent);',
    '    --gem-header-fade: linear-gradient(to bottom, var(--background) 0%, color-mix(in srgb, var(--background) 85%, transparent) 45%, transparent 100%);',
    '  }',
    '  html.dark[data-agy-custom-theme="true"] body,',
    '  body.dark[data-agy-custom-theme="true"],',
    '  body.theme-dark[data-agy-custom-theme="true"] {',
    '    --gem-shadow-composer-focused: 0 8px 26px rgba(0, 0, 0, 0.56), 0 0 0 1px color-mix(in srgb, var(--primary) 36%, transparent);',
    '    --gem-shadow-fab-blue: 0 4px 14px color-mix(in srgb, var(--primary) 38%, transparent);',
    '  }',
    '}',
    '',
    '/* === Clean Gemini Typography & Scrollbars === */',
    'body .font-sans {',
    '  font-family: var(--font-sans);',
    '}',
    'html:not([data-agy-custom-theme="true"]) body:not([data-agy-custom-theme="true"]) ::selection {',
    '  background-color: rgba(49, 133, 255, 0.22);',
    '}',
    'html:not([data-agy-custom-theme="true"]) body.dark:not([data-agy-custom-theme="true"]) ::selection,',
    'html:not([data-agy-custom-theme="true"]) body.theme-dark:not([data-agy-custom-theme="true"]) ::selection,',
    'html.dark:not([data-agy-custom-theme="true"]) body:not([data-agy-custom-theme="true"]) ::selection {',
    '  background-color: rgba(138, 180, 248, 0.28);',
    '}',
    'html[data-agy-custom-theme="true"] body ::selection,',
    'body[data-agy-custom-theme="true"] ::selection {',
    '  background-color: rgba(128, 128, 128, 0.28);',
    '}',
    '@supports (color: color-mix(in srgb, red, transparent)) {',
    '  html[data-agy-custom-theme="true"] body ::selection,',
    '  body[data-agy-custom-theme="true"] ::selection {',
    '    background-color: color-mix(in srgb, var(--primary) 28%, transparent);',
    '  }',
    '}',
    '[data-native-scrollbar]::-webkit-scrollbar {',
    '  width: 6px;',
    '  height: 0;',
    '}',
    '[data-native-scrollbar]::-webkit-scrollbar:horizontal {',
    '  display: none;',
    '  height: 0;',
    '}',
    '[data-native-scrollbar]::-webkit-scrollbar-track {',
    '  background: transparent;',
    '}',
    '[data-native-scrollbar]::-webkit-scrollbar-thumb {',
    '  background-color: var(--gem-scrollbar-thumb);',
    '  border: 1px solid transparent;',
    '  background-clip: content-box;',
    '  border-radius: 9999px;',
    '}',
    '[data-native-scrollbar]::-webkit-scrollbar-thumb:hover {',
    '  background-color: var(--gem-scrollbar-thumb-hover);',
    '}',
    '@supports not selector(::-webkit-scrollbar) {',
    '  [data-native-scrollbar] {',
    '    scrollbar-width: thin;',
    '    scrollbar-color: var(--gem-scrollbar-thumb) transparent;',
    '  }',
    '}',
    '',
    '/* === Lite Motion / Performance Mode (<= 100ms GPU-only durations, zero ambient aura) === */',
    'html[data-agy-perf="lite"],',
    'html[data-agy-perf="lite"] body,',
    'html[data-agy-perf="lite"] body[data-agy-theme],',
    'html[data-agy-perf="lite"] body[data-agy-custom-theme="true"] {',
    '  --gem-dur-drawer-open: 90ms !important;',
    '  --gem-dur-drawer-close: 80ms !important;',
    '  --gem-dur-sheet-open: 90ms !important;',
    '  --gem-dur-sheet-close: 80ms !important;',
    '  --gem-dur-popover-open: 75ms !important;',
    '  --gem-dur-popover-close: 65ms !important;',
    '  --gem-aura-chat: none !important;',
    '  --gem-aura-task: none !important;',
    '}'
  ].join('\n');
}

function installGeminiTokens() {
  var style = injectGeminiStyle(GEMINI_IDS.STYLE_TOKENS, getGeminiTokensCss());
  try {
    if (typeof document !== 'undefined') {
      installGeminiCustomThemeObserver(document);
    }
  } catch (_) {}
  return style;
}

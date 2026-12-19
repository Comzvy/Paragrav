/**
 * patches/ambient_theme/config.js - Constants, curated ambient color presets,
 * glass/glow strength levels, and color math utilities for Ambient Glass theme.
 *
 * First fragment of patches/ambient_theme.js (wrapped into one IIFE by
 * web/src.manifest). Avoids bare top-level `return` so standalone fragment
 * syntax checks (`node --check`) pass cleanly.
 */
'use strict';

var AMBIENT_ALREADY_INSTALLED = !!(
  typeof window !== 'undefined' && window.__agAmbientThemeInstalled
);

var AMBIENT_STORAGE_KEY = 'paragrav.ambientTheme.v1';
var AMBIENT_STYLE_ID = 'agy-ambient-glass-styles';
var AMBIENT_BG_ID = 'agy-ambient-glass-bg';
var AMBIENT_CARD_ID = 'agy-ambient-settings-card';
var AMBIENT_UPSTREAM_PRESET_NAME = 'Ambient Glass';
var AMBIENT_DIRECTIVE_PREFIX = '__pref:ambient_theme=';

var AMBIENT_DEFAULT_STATE = {
  enabled: false,
  color: '#264AD9',
  glass: 'balanced',
  glow: 'rich'
};

var AMBIENT_PRESETS = [
  { id: 'cobalt',  labelEn: 'Cobalt',  labelId: 'Kobalt',  color: '#264AD9' },
  { id: 'indigo',  labelEn: 'Indigo',  labelId: 'Indigo',  color: '#5B3CE6' },
  { id: 'ocean',   labelEn: 'Ocean',   labelId: 'Samudra', color: '#0D74B8' },
  { id: 'aurora',  labelEn: 'Aurora',  labelId: 'Aurora',  color: '#0F8A78' },
  { id: 'crimson', labelEn: 'Crimson', labelId: 'Krimson', color: '#B8254A' },
  { id: 'rose',    labelEn: 'Rose',    labelId: 'Mawar',   color: '#A62B7A' },
  { id: 'amber',   labelEn: 'Amber',   labelId: 'Amber',   color: '#C26A18' }
];

var AMBIENT_GLASS_LEVELS = {
  subtle: {
    id: 'subtle',
    labelEn: 'Subtle',
    labelId: 'Halus',
    cardAlpha: 0.76,
    popoverAlpha: 0.78,
    modalAlpha: 0.84,
    sidebarAlpha: 0.74,
    composerAlpha: 0.72,
    pillAlpha: 0.24,
    blurPx: 14,
    popoverBlurPx: 18,
    borderAlpha: 0.12
  },
  balanced: {
    id: 'balanced',
    labelEn: 'Balanced',
    labelId: 'Seimbang',
    cardAlpha: 0.56,
    popoverAlpha: 0.58,
    modalAlpha: 0.72,
    sidebarAlpha: 0.56,
    composerAlpha: 0.58,
    pillAlpha: 0.30,
    blurPx: 20,
    popoverBlurPx: 24,
    borderAlpha: 0.14
  },
  crystal: {
    id: 'crystal',
    labelEn: 'Crystal',
    labelId: 'Kristal',
    cardAlpha: 0.40,
    popoverAlpha: 0.44,
    modalAlpha: 0.62,
    sidebarAlpha: 0.42,
    composerAlpha: 0.44,
    pillAlpha: 0.36,
    blurPx: 26,
    popoverBlurPx: 30,
    borderAlpha: 0.18
  }
};

var AMBIENT_GLOW_LEVELS = {
  soft: {
    id: 'soft',
    labelEn: 'Soft',
    labelId: 'Lembut',
    primaryAlpha: 0.42,
    secondaryAlpha: 0.24,
    tertiaryAlpha: 0.14,
    tintMixPct: 10
  },
  rich: {
    id: 'rich',
    labelEn: 'Rich',
    labelId: 'Kaya',
    primaryAlpha: 0.62,
    secondaryAlpha: 0.36,
    tertiaryAlpha: 0.20,
    tintMixPct: 16
  },
  vivid: {
    id: 'vivid',
    labelEn: 'Vivid',
    labelId: 'Terang',
    primaryAlpha: 0.78,
    secondaryAlpha: 0.48,
    tertiaryAlpha: 0.28,
    tintMixPct: 22
  }
};

function ambientNormalizeHex(raw, fallback) {
  var fb = fallback || AMBIENT_DEFAULT_STATE.color;
  if (typeof raw !== 'string') return fb;
  var s = raw.trim();
  if (!s) return fb;
  if (s.charAt(0) === '#') s = s.slice(1);
  if (/^[0-9a-fA-F]{3}$/.test(s)) {
    s = s.charAt(0) + s.charAt(0) + s.charAt(1) + s.charAt(1) + s.charAt(2) + s.charAt(2);
  }
  if (!/^[0-9a-fA-F]{6}$/.test(s)) return fb;
  return '#' + s.toUpperCase();
}

function ambientHexToRgb(hex) {
  var norm = ambientNormalizeHex(hex, AMBIENT_DEFAULT_STATE.color);
  return {
    r: parseInt(norm.slice(1, 3), 16),
    g: parseInt(norm.slice(3, 5), 16),
    b: parseInt(norm.slice(5, 7), 16)
  };
}

function ambientRgbToHex(r, g, b) {
  var clamp = function (v) {
    var n = Math.round(Number(v) || 0);
    if (n < 0) return 0;
    if (n > 255) return 255;
    return n;
  };
  var to2 = function (n) {
    var s = clamp(n).toString(16).toUpperCase();
    return s.length === 1 ? '0' + s : s;
  };
  return '#' + to2(r) + to2(g) + to2(b);
}

function ambientMixRgb(c1, c2, weight2) {
  var w = Math.max(0, Math.min(1, Number(weight2) || 0));
  var inv = 1 - w;
  return {
    r: Math.round(c1.r * inv + c2.r * w),
    g: Math.round(c1.g * inv + c2.g * w),
    b: Math.round(c1.b * inv + c2.b * w)
  };
}

function ambientRelativeLuminance(rgb) {
  var lin = function (c) {
    var v = c / 255;
    return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * lin(rgb.r) + 0.7152 * lin(rgb.g) + 0.0722 * lin(rgb.b);
}

/**
 * Derives a luminous, high-contrast foreground accent, deep background bloom,
 * and tinted glass base from any chosen ambient hex color so text/icons/rims
 * stay crisp even if the user picks a very dark or very saturated color.
 */
function ambientDerivePalette(hex) {
  var baseHex = ambientNormalizeHex(hex, AMBIENT_DEFAULT_STATE.color);
  var baseRgb = ambientHexToRgb(baseHex);
  var lum = ambientRelativeLuminance(baseRgb);

  // Luminous accent for links, active indicators, focus rings & specular rims.
  var white = { r: 255, g: 255, b: 255 };
  var liftWeight = lum < 0.14 ? 0.44 : (lum < 0.28 ? 0.34 : 0.22);
  var accentRgb = ambientMixRgb(baseRgb, white, liftWeight);
  var accentHex = ambientRgbToHex(accentRgb.r, accentRgb.g, accentRgb.b);

  // Deep obsidian-tinted base for shadowed regions of glass panels.
  var obsidian = { r: 6, g: 9, b: 18 };
  var deepRgb = ambientMixRgb(obsidian, baseRgb, 0.20);
  var deepHex = ambientRgbToHex(deepRgb.r, deepRgb.g, deepRgb.b);

  // Mid-tone glowing bloom color for secondary radial gradient stops.
  var bloomRgb = ambientMixRgb(baseRgb, { r: 12, g: 18, b: 40 }, 0.28);
  var bloomHex = ambientRgbToHex(bloomRgb.r, bloomRgb.g, bloomRgb.b);

  // Pill/circular glass button fill (echoes reference image's luminous frosted circles).
  var pillRgb = ambientMixRgb(baseRgb, { r: 145, g: 175, b: 255 }, 0.18);

  // Foreground contrast on primary CTA button.
  var accentLum = ambientRelativeLuminance(accentRgb);
  var onPrimary = accentLum > 0.46 ? '#050814' : '#FFFFFF';

  return {
    baseHex: baseHex,
    baseRgb: baseRgb.r + ', ' + baseRgb.g + ', ' + baseRgb.b,
    accentHex: accentHex,
    accentRgb: accentRgb.r + ', ' + accentRgb.g + ', ' + accentRgb.b,
    deepHex: deepHex,
    deepRgb: deepRgb.r + ', ' + deepRgb.g + ', ' + deepRgb.b,
    bloomHex: bloomHex,
    bloomRgb: bloomRgb.r + ', ' + bloomRgb.g + ', ' + bloomRgb.b,
    pillRgb: pillRgb.r + ', ' + pillRgb.g + ', ' + pillRgb.b,
    onPrimary: onPrimary
  };
}

function ambientNormalizeGlass(raw) {
  var v = typeof raw === 'string' ? raw.trim().toLowerCase() : '';
  if (v === 'subtle' || v === 'balanced' || v === 'crystal') return v;
  return AMBIENT_DEFAULT_STATE.glass;
}

function ambientNormalizeGlow(raw) {
  var v = typeof raw === 'string' ? raw.trim().toLowerCase() : '';
  if (v === 'soft' || v === 'rich' || v === 'vivid') return v;
  return AMBIENT_DEFAULT_STATE.glow;
}

function ambientNormalizeState(raw) {
  if (!raw || typeof raw !== 'object') {
    return {
      enabled: AMBIENT_DEFAULT_STATE.enabled,
      color: AMBIENT_DEFAULT_STATE.color,
      glass: AMBIENT_DEFAULT_STATE.glass,
      glow: AMBIENT_DEFAULT_STATE.glow
    };
  }
  return {
    enabled: Boolean(raw.enabled),
    color: ambientNormalizeHex(raw.color, AMBIENT_DEFAULT_STATE.color),
    glass: ambientNormalizeGlass(raw.glass),
    glow: ambientNormalizeGlow(raw.glow)
  };
}

function ambientSerializeDirective(state) {
  var s = ambientNormalizeState(state);
  return AMBIENT_DIRECTIVE_PREFIX +
    (s.enabled ? '1' : '0') + '|' +
    s.color + '|' +
    s.glass + '|' +
    s.glow;
}

function ambientParseDirective(raw) {
  if (typeof raw !== 'string') return null;
  var trimmed = raw.trim();
  if (trimmed.indexOf(AMBIENT_DIRECTIVE_PREFIX) !== 0) return null;
  var body = trimmed.slice(AMBIENT_DIRECTIVE_PREFIX.length);
  var parts = body.split('|');
  if (parts.length < 1 || parts.length > 4) return null;
  var flag = parts[0].trim().toLowerCase();
  if (flag !== '0' && flag !== '1' && flag !== 'true' && flag !== 'false') return null;
  return ambientNormalizeState({
    enabled: flag === '1' || flag === 'true',
    color: parts[1] || AMBIENT_DEFAULT_STATE.color,
    glass: parts[2] || AMBIENT_DEFAULT_STATE.glass,
    glow: parts[3] || AMBIENT_DEFAULT_STATE.glow
  });
}

function ambientIsIndonesian() {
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
    }
    return /^id\b/i.test(lang.trim());
  } catch (_) {
    return false;
  }
}

function ambientText(en, id) {
  return ambientIsIndonesian() ? id : en;
}

/**
 * patches/gemini_ui/config.js - Shared Gemini 2026 visual design system
 * identifiers, attributes, decorator classes, and style injection helper.
 *
 * First fragment of patches/gemini_ui.js (concatenated into one IIFE with
 * tokens.js, surfaces.js, composer.js, drawer.js, sheets.js, dom-hooks.js,
 * and public-api.js).
 *
 * Note: Intentionally avoids bare top-level `return` so standalone fragment
 * syntax validation (`node --check`) passes cleanly; `public-api.js` enforces
 * single-run installation via `window.__agGeminiUiInstalled`.
 */
'use strict';

var GEMINI_ALREADY_INSTALLED = !!(
  typeof window !== 'undefined' && window.__agGeminiUiInstalled
);

var GEMINI_IDS = {
  STYLE_TOKENS: 'agy-gemini-tokens',
  STYLE_SURFACES: 'agy-gemini-surfaces',
  STYLE_COMPOSER: 'agy-gemini-composer',
  STYLE_DRAWER: 'agy-gemini-drawer',
  STYLE_SHEETS: 'agy-gemini-sheets',
  AURA_LAYER: 'agy-gemini-aura',
  WAVE_LAYER: 'agy-gemini-halftone-wave'
};

var GEMINI_ATTRS = {
  MARKER: 'data-agy-gemini',
  AURA_MODE: 'data-agy-aura',
  CUSTOM_THEME: 'data-agy-custom-theme'
};

var GEMINI_CLASSES = {
  HOME_ACTIVE: 'agy-gem-home-active',
  COMPOSER_FOCUSED: 'agy-gem-composer-focused',
  COMPOSER_MULTILINE: 'agy-gem-composer-multiline',
  COMPOSER_HAS_TEXT: 'agy-gem-composer-has-text',
  DRAWER_OPEN: 'agy-gem-drawer-open',
  DRAWER_PUSHING: 'agy-gem-drawer-pushing',
  DRAWER_ANIMATING: 'agy-gem-drawer-animating',
  SETTINGS_OPEN: 'agy-gem-settings-open',
  SETTINGS_CARD: 'agy-gem-settings-card',
  POPOVER_CARD: 'agy-gem-popover-card',
  TASK_AURA: 'agy-gem-task-aura',
  WAVE_ACTIVE: 'agy-gem-wave-active'
};

/**
 * Idempotently inserts or updates a `<style id="..." data-agy-gemini="1">`
 * element inside `document.head` (falling back safely to `documentElement`
 * when called before `<head>` is available).
 */
function injectGeminiStyle(id, css) {
  if (typeof document === 'undefined' || !id) return null;
  var doc = document;
  var host = doc.head || doc.documentElement;
  if (!host || typeof doc.createElement !== 'function') return null;

  var existing = typeof doc.getElementById === 'function' ? doc.getElementById(id) : null;
  if (existing) {
    if (existing.getAttribute(GEMINI_ATTRS.MARKER) !== '1') {
      existing.setAttribute(GEMINI_ATTRS.MARKER, '1');
    }
    if (existing.textContent !== css) {
      existing.textContent = css;
    }
    if (doc.head && existing.parentNode !== doc.head) {
      doc.head.appendChild(existing);
    }
    return existing;
  }

  var style = doc.createElement('style');
  style.id = id;
  style.setAttribute(GEMINI_ATTRS.MARKER, '1');
  style.textContent = css;
  host.appendChild(style);
  return style;
}

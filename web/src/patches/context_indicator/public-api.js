/**
 * patches/context_indicator/public-api.js - Entrypoint and public marker for
 * patches/context_indicator.js.
 */

try {
  ensureContextIndicatorStyles(document);
  installContextIndicatorTouch(window, document);
} catch (_) {}

window.__agContextIndicator = Object.freeze({
  __installed: true
});

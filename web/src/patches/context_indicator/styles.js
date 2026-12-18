/**
 * patches/context_indicator/styles.js - Mobile/Desktop-portrait responsive &
 * theme-neutral styling for the Context & Quota Indicator button and popover/sheet.
 *
 * First fragment of patches/context_indicator.js: owns the guard and shared scope.
 */
'use strict';

if (window.__agContextIndicator && window.__agContextIndicator.__installed) {
  return;
}

var CTX_STYLE_ID = 'agy-context-indicator-styles';

function ensureContextIndicatorStyles(doc) {
  if (!doc || doc.getElementById(CTX_STYLE_ID)) return;
  var style = doc.createElement('style');
  style.id = CTX_STYLE_ID;
  style.setAttribute('data-agy', 'context-indicator');
  style.textContent = [
    /* Keep the context ring button visible, crisp, and never squished next to the Send button */
    'button[data-testid="context-usage-indicator"] {',
    '  display: inline-flex !important;',
    '  align-items: center;',
    '  justify-content: center;',
    '  flex-shrink: 0 !important;',
    '  min-width: 28px;',
    '  min-height: 28px;',
    '  touch-action: manipulation;',
    '  -webkit-tap-highlight-color: transparent;',
    '}',
    /* Desktop / tablet floating popover clamping so it never clips offscreen on 360px-430px viewports */
    '[data-popover-popup].agy-ctx-popover,',
    '[data-popover-popup][data-testid="context-usage-popover"] {',
    '  width: min(320px, calc(100vw - 16px)) !important;',
    '  max-width: calc(100vw - 16px) !important;',
    '  max-height: min(75dvh, calc(var(--agy-vvh, 100dvh) - 64px)) !important;',
    '  border-radius: 20px;',
    '  overflow: hidden;',
    '  box-sizing: border-box;',
    '}',
    '[data-popover-popup].agy-ctx-popover > div,',
    '[data-popover-popup][data-testid="context-usage-popover"] > div {',
    '  max-height: min(72dvh, calc(var(--agy-vvh, 100dvh) - 76px)) !important;',
    '  overscroll-behavior: contain;',
    '}',
    /* Clean spacing & wrapping inside both Popover and Mobile Bottom Sheet across light & dark themes */
    '[data-testid="context-usage-panel"] {',
    '  width: 100%;',
    '  min-width: 0;',
    '  box-sizing: border-box;',
    '  color: var(--foreground, inherit);',
    '}',
    '[data-testid="context-usage-panel"] dl {',
    '  margin: 0;',
    '}',
    '[data-testid="context-usage-panel"] dt,',
    '[data-testid="context-usage-panel"] dd {',
    '  min-width: 0;',
    '  margin: 0;',
    '}',
    '[data-testid="context-usage-byok-note"] {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  margin-top: 2px;',
    '  padding: 7px 10px;',
    '  border-radius: 14px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.22));',
    '  background: var(--secondary, rgba(128,128,128,0.08));',
    '  color: var(--muted-foreground, inherit);',
    '  font-size: var(--text-xs, 11px);',
    '  line-height: 1.3;',
    '  min-width: 0;',
    '}',
    '[data-testid="context-usage-byok-note"] .agy-ctx-byok-model {',
    '  color: var(--foreground, inherit);',
    '  font-weight: 600;',
    '  display: -webkit-box;',
    '  -webkit-box-orient: vertical;',
    '  -webkit-line-clamp: 2;',
    '  overflow: hidden;',
    '  overflow-wrap: anywhere;',
    '  text-align: right;',
    '  min-width: 0;',
    '}',
    '[data-bottom-sheet-popup] [data-testid="context-usage-panel"] {',
    '  padding: 12px 14px;',
    '}',
    '[data-bottom-sheet-popup] [data-testid="context-usage-panel"]:last-child {',
    '  padding-bottom: max(14px, env(safe-area-inset-bottom, 0px));',
    '}',
    '[data-bottom-sheet-popup] [data-testid="model-quota-panel"] {',
    '  padding-bottom: max(8px, env(safe-area-inset-bottom, 0px));',
    '}',
    '@media (max-width: 430px) {',
    '  .agy-composer-footer {',
    '    gap: 2px;',
    '  }',
    '  button[data-testid="context-usage-indicator"] {',
    '    width: 28px;',
    '    height: 28px;',
    '  }',
    '}'
  ].join('\n');
  (doc.head || doc.documentElement).appendChild(style);
}

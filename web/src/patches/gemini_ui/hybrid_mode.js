/**
 * patches/gemini_ui/hybrid_mode.js - Unified Concept D model selector with
 * compact Concept A mode presets (Default or Custom), recent quick-switch
 * chips, real-time search, full provider/model brand logos (Google Account,
 * Custom API Key/BYOK & Local), inline Thinking effort selector, and clean
 * 2-slot Hybrid Orchestrator routing.
 *
 * Never mutates or reparents React-owned DOM nodes; upstream rows stay mounted
 * underneath CSS while the bridge is active and fall back cleanly when absent.
 */
'use strict';

var AGY_HM_STYLE_ID = 'agy-hm-style';
var AGY_HM_PANEL_SEL = '[data-testid="model-selector-panel"]';
var AGY_HM_ORCH_SEL = '[data-testid="model-selector-panel"] [data-testid="model-selector-orchestrator"]';
var AGY_HM_RECENT_KEY = 'agy_model_recent_v1';
var AGY_HM_MODES_KEY = 'agy_model_mode_presets_v1';
var AGY_HM_HYBRID_KEY = 'agy_hybrid_orchestrator_v1';
var AGY_HM_PERSIST_KEYS = [AGY_HM_MODES_KEY, AGY_HM_RECENT_KEY, AGY_HM_HYBRID_KEY];
var AGY_HM_MAX_RECENT = 4;

var AGY_HM_MODES = [
  { id: 'fast', label: 'Fast', hint: 'Quick edits' },
  { id: 'balanced', label: 'Balanced', hint: 'Daily tasks' },
  { id: 'deep', label: 'Deep', hint: 'Hard reasoning' },
  { id: 'hybrid', label: 'Hybrid', hint: 'Plan + run' }
];

var AGY_HM_EFFORT_ORDER = {
  none: 0,
  minimal: 1,
  low: 2,
  medium: 3,
  high: 4,
  xhigh: 5,
  max: 6
};

var agyHmState = {
  installed: false,
  doc: null,
  observer: null,
  rafId: 0,
  panelPresent: false,
  lastPanel: null,
  view: 'model', // 'model' | 'modes' | 'hybrid' | 'pick'
  pickRole: 'planner', // 'planner' | 'executor' | 'mode:fast' | 'mode:balanced' | 'mode:deep'
  pickReturnView: 'hybrid',
  searchQuery: '',
  pickSearchQuery: '',
  effortMenuOpen: false,
  draft: {
    initialized: false,
    dirty: false,
    plannerValue: 0,
    executorValue: 0
  },
  statusMsg: '',
  busy: false,
  suppressCloseTick: 0,
  lastRenderSig: '',
  shellEl: null,
  searchInputEl: null,
  pickSearchInputEl: null,
  listContainerEl: null,
  pickListContainerEl: null,
  bodyEl: null,
  headerEl: null,
  footerEl: null,
  modeBarEl: null,
  recentEl: null
};

function getAgyHmCss() {
  return [
    AGY_HM_ORCH_SEL + ' {',
    '  display: none !important;',
    '}',
    AGY_HM_PANEL_SEL + '[data-agy-hm-shell="1"] > :not([data-agy-hm-root="shell"]) {',
    '  display: none !important;',
    '}',
    '.agy-hm-shell {',
    '  display: flex;',
    '  flex-direction: column;',
    '  min-height: 0;',
    '  flex: 1 1 auto;',
    '  width: 100%;',
    '  max-height: calc(80dvh - 16px);',
    '  background: var(--background, var(--card, #ffffff));',
    '  color: var(--foreground, #111827);',
    '  box-sizing: border-box;',
    '  overflow: hidden;',
    '}',
    /* Header */
    '.agy-hm-header {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  padding: 6px 10px 6px 12px;',
    '  flex: 0 0 auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-header-left {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  min-width: 0;',
    '}',
    '.agy-hm-header-right {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 4px;',
    '  flex: 0 0 auto;',
    '}',
    '.agy-hm-title {',
    '  font-size: 16px;',
    '  font-weight: 600;',
    '  line-height: 1.25;',
    '  color: var(--foreground, #111827);',
    '  white-space: nowrap;',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '}',
    '.agy-hm-icon-btn {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  width: 36px;',
    '  height: 36px;',
    '  min-width: 36px;',
    '  min-height: 36px;',
    '  border: 0;',
    '  border-radius: 9999px;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  cursor: pointer;',
    '  padding: 0;',
    '  flex: 0 0 auto;',
    '  transition: background-color 120ms ease, color 120ms ease;',
    '}',
    '.agy-hm-icon-btn:active {',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 14%, transparent);',
    '  color: var(--foreground, #111827);',
    '}',
    '.agy-hm-text-link {',
    '  appearance: none;',
    '  border: 0;',
    '  background: transparent;',
    '  color: var(--link, var(--primary, #2563eb));',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  padding: 4px 6px;',
    '  min-height: 28px;',
    '  border-radius: 8px;',
    '  cursor: pointer;',
    '  white-space: nowrap;',
    '  flex: 0 0 auto;',
    '}',
    '.agy-hm-text-link:active {',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, transparent);',
    '}',
    '.agy-hm-text-link:disabled {',
    '  opacity: 0.45;',
    '  cursor: default;',
    '}',
    /* Horizontal Scroll Full-Label Mode Pills (Concept M2) */
    '.agy-hm-mode-sec {',
    '  flex: 0 0 auto;',
    '  padding: 0 10px 8px 10px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 5px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-mode-row {',
    '  display: flex;',
    '  align-items: center;',
    '  width: 100%;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-mode-pills {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 7px;',
    '  overflow-x: auto;',
    '  overflow-y: hidden;',
    '  flex-wrap: nowrap;',
    '  flex: 1 1 auto;',
    '  min-width: 0;',
    '  margin: 0 -10px;',
    '  padding: 0 10px 2px 10px;',
    '  scrollbar-width: none;',
    '  -ms-overflow-style: none;',
    '  -webkit-overflow-scrolling: touch;',
    '}',
    '.agy-hm-mode-pills::-webkit-scrollbar {',
    '  display: none;',
    '  width: 0;',
    '  height: 0;',
    '}',
    '.agy-hm-mode-pill {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  gap: 6px;',
    '  flex: 0 0 auto;',
    '  min-height: 36px;',
    '  padding: 6px 13px;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 13px;',
    '  font-weight: 500;',
    '  line-height: 1.15;',
    '  white-space: nowrap;',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '  transition: background-color 120ms ease, border-color 120ms ease, color 120ms ease;',
    '}',
    '.agy-hm-mode-pill:active {',
    '  opacity: 0.85;',
    '}',
    '.agy-hm-mode-pill.is-active {',
    '  border-color: var(--primary, #2563eb);',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 11%, var(--card, #ffffff));',
    '  color: var(--primary, #2563eb);',
    '  font-weight: 600;',
    '}',
    '.agy-hm-mode-pill.is-hybrid.is-active {',
    '  border-color: color-mix(in srgb, var(--success, #16a34a) 45%, var(--border, rgba(128,128,128,0.2)));',
    '  background: color-mix(in srgb, var(--success, #16a34a) 13%, var(--card, #ffffff));',
    '  color: var(--success, #16a34a);',
    '  font-weight: 600;',
    '}',
    '.agy-hm-mode-pill svg {',
    '  width: 14px;',
    '  height: 14px;',
    '  flex: 0 0 14px;',
    '}',
    '.agy-hm-mode-pill-lbl {',
    '  white-space: nowrap;',
    '}',
    '.agy-hm-custom-dot {',
    '  width: 5px;',
    '  height: 5px;',
    '  border-radius: 9999px;',
    '  background: var(--primary, #2563eb);',
    '  flex: 0 0 5px;',
    '  opacity: 0.85;',
    '}',
    '.agy-hm-mode-meta {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  padding: 0 2px;',
    '  font-size: 12px;',
    '  line-height: 1.25;',
    '  color: var(--muted-foreground, #6b7280);',
    '  min-height: 16px;',
    '}',
    '.agy-hm-mode-meta-txt {',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '  white-space: nowrap;',
    '  min-width: 0;',
    '}',
    /* Search bar */
    '.agy-hm-search-wrap {',
    '  flex: 0 0 auto;',
    '  padding: 0 10px 8px 10px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-search-box {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '  padding: 0 10px;',
    '  min-height: 38px;',
    '  border-radius: 9999px;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 10%, var(--card, #ffffff));',
    '  border: 1px solid color-mix(in srgb, var(--border, rgba(128,128,128,0.2)) 70%, transparent);',
    '  overflow: visible;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-search-box:focus-within {',
    '  border-color: var(--primary, #2563eb);',
    '  outline: 2px solid color-mix(in srgb, var(--primary, #2563eb) 72%, transparent);',
    '  outline-offset: 2px;',
    '  background: var(--card, #ffffff);',
    '}',
    '.agy-hm-search-ico {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  color: var(--muted-foreground, #6b7280);',
    '  flex: 0 0 auto;',
    '}',
    '.agy-hm-search-input {',
    '  flex: 1 1 auto;',
    '  min-width: 0;',
    '  width: 100%;',
    '  border: 0 !important;',
    '  outline: none !important;',
    '  outline-offset: 0 !important;',
    '  box-shadow: none !important;',
    '  -webkit-appearance: none;',
    '  appearance: none;',
    '  -webkit-tap-highlight-color: transparent;',
    '  background: transparent !important;',
    '  color: var(--foreground, #111827);',
    '  font-size: 13px;',
    '  line-height: 1.3;',
    '  padding: 7px 0;',
    '}',
    '[data-agy-hm-root="shell"] .agy-hm-search-input:focus,',
    '[data-agy-hm-root="shell"] .agy-hm-search-input:focus-visible,',
    '[data-agy-hm-root="shell"] .agy-hm-search-input:active {',
    '  border: 0 !important;',
    '  outline: none !important;',
    '  outline-offset: 0 !important;',
    '  box-shadow: none !important;',
    '  background: transparent !important;',
    '}',
    '.agy-hm-search-input::placeholder {',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-hm-search-clear {',
    '  appearance: none;',
    '  position: relative;',
    '  border: 0;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  width: 24px;',
    '  height: 24px;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  border-radius: 9999px;',
    '  cursor: pointer;',
    '  padding: 0;',
    '  flex: 0 0 24px;',
    '}',
    '@media (pointer: coarse) {',
    '  .agy-hm-search-clear::after {',
    '    content: "";',
    '    position: absolute;',
    '    inset: -10px;',
    '  }',
    '}',
    /* Recent chips */
    '.agy-hm-recent-sec {',
    '  flex: 0 0 auto;',
    '  padding: 0 10px 8px 10px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 5px;',
    '  border-bottom: 1px solid color-mix(in srgb, var(--border, rgba(128,128,128,0.2)) 65%, transparent);',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-sec-label {',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  letter-spacing: 0.04em;',
    '  text-transform: uppercase;',
    '  color: var(--muted-foreground, #6b7280);',
    '  line-height: 1.2;',
    '}',
    '.agy-hm-recent-strip {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  overflow-x: auto;',
    '  flex-wrap: nowrap;',
    '  padding-bottom: 2px;',
    '  scrollbar-width: none;',
    '  -ms-overflow-style: none;',
    '}',
    '.agy-hm-recent-strip::-webkit-scrollbar {',
    '  display: none;',
    '  width: 0;',
    '  height: 0;',
    '}',
    '.agy-hm-recent-chip {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 5px;',
    '  flex: 0 0 auto;',
    '  min-height: 32px;',
    '  padding: 4px 10px;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.26));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  white-space: nowrap;',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-recent-chip.is-hybrid {',
    '  border-color: color-mix(in srgb, var(--success, #16a34a) 38%, var(--border, rgba(128,128,128,0.2)));',
    '  background: color-mix(in srgb, var(--success, #16a34a) 11%, var(--card, #ffffff));',
    '}',
    '.agy-hm-recent-chip.is-active {',
    '  border-color: var(--primary, #2563eb);',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, var(--card, #ffffff));',
    '}',
    '.agy-hm-recent-chip.is-hybrid.is-active {',
    '  border-color: var(--success, #16a34a);',
    '  background: color-mix(in srgb, var(--success, #16a34a) 16%, var(--card, #ffffff));',
    '}',
    /* Scrollable body / model list */
    '.agy-hm-body {',
    '  flex: 1 1 auto;',
    '  min-height: 0;',
    '  overflow-y: auto;',
    '  -webkit-overflow-scrolling: touch;',
    '  padding: 6px 8px 8px 8px;',
    '  box-sizing: border-box;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 8px;',
    '}',
    '.agy-hm-group-head {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  padding: 4px 6px 2px 6px;',
    '}',
    '.agy-hm-group-list {',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 2px;',
    '}',
    '.agy-hm-row {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  min-height: 44px;',
    '  padding: 6px 10px;',
    '  border-radius: 12px;',
    '  border: 1px solid transparent;',
    '  background: transparent;',
    '  color: var(--foreground, #111827);',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '  width: 100%;',
    '  text-align: left;',
    '  transition: background-color 110ms ease;',
    '}',
    '.agy-hm-row:active {',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 12%, transparent);',
    '}',
    '.agy-hm-row.is-selected {',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 11%, var(--card, #ffffff));',
    '  border-color: color-mix(in srgb, var(--primary, #2563eb) 28%, transparent);',
    '}',
    '.agy-hm-row.is-disabled {',
    '  opacity: 0.45;',
    '  cursor: not-allowed;',
    '}',
    '.agy-hm-model-info {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 9px;',
    '  min-width: 0;',
    '  flex: 1 1 auto;',
    '}',
    '.agy-hm-model-text {',
    '  display: flex;',
    '  flex-direction: column;',
    '  min-width: 0;',
    '  flex: 1 1 auto;',
    '}',
    '.agy-hm-model-name {',
    '  font-size: 14px;',
    '  font-weight: 500;',
    '  color: var(--foreground, #111827);',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '  white-space: nowrap;',
    '  line-height: 1.25;',
    '}',
    '.agy-hm-row.is-selected .agy-hm-model-name {',
    '  font-weight: 600;',
    '}',
    '.agy-hm-model-sub {',
    '  font-size: 12px;',
    '  color: var(--muted-foreground, #6b7280);',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '  white-space: nowrap;',
    '  line-height: 1.2;',
    '}',
    '.agy-hm-row-right {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '  flex: 0 0 auto;',
    '}',
    '.agy-hm-check {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  color: var(--primary, #2563eb);',
    '  width: 18px;',
    '  height: 18px;',
    '  flex: 0 0 18px;',
    '}',
    /* Brand Icons — shared across Concept D rows, Recent chips, Hybrid cards & fallback upstream rows */
    '.agy-hm-src-icon {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  width: 19px;',
    '  height: 19px;',
    '  flex: 0 0 19px;',
    '  color: var(--foreground, #111827);',
    '}',
    '.agy-hm-src-icon.is-sm {',
    '  width: 14px;',
    '  height: 14px;',
    '  flex: 0 0 14px;',
    '}',
    '.agy-hm-src-icon svg {',
    '  width: 100%;',
    '  height: 100%;',
    '  display: block;',
    '}',
    '.agy-hm-src-icon[data-agy-model-icon-kind="gemini"], .agy-model-menu-icon[data-agy-model-icon-kind="gemini"] { color: #4285F4 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="claude"], .agy-model-menu-icon[data-agy-model-icon-kind="claude"] { color: #D97757 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="openai"], .agy-model-menu-icon[data-agy-model-icon-kind="openai"] { color: #10A37F !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="deepseek"], .agy-model-menu-icon[data-agy-model-icon-kind="deepseek"] { color: #4D6BFE !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="xai"], .agy-model-menu-icon[data-agy-model-icon-kind="xai"] { color: var(--foreground, #111827) !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="mistral"], .agy-model-menu-icon[data-agy-model-icon-kind="mistral"] { color: #F97316 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="qwen"], .agy-model-menu-icon[data-agy-model-icon-kind="qwen"] { color: #6D5EF5 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="llama"], .agy-model-menu-icon[data-agy-model-icon-kind="llama"] { color: #0866FF !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="glm"], .agy-model-menu-icon[data-agy-model-icon-kind="glm"] { color: #3B82F6 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="kimi"], .agy-model-menu-icon[data-agy-model-icon-kind="kimi"] { color: #475569 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="perplexity"], .agy-model-menu-icon[data-agy-model-icon-kind="perplexity"] { color: #20808D !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="cohere"], .agy-model-menu-icon[data-agy-model-icon-kind="cohere"] { color: #C084FC !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="nvidia"], .agy-model-menu-icon[data-agy-model-icon-kind="nvidia"] { color: #65A30D !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="groq"], .agy-model-menu-icon[data-agy-model-icon-kind="groq"] { color: #EA580C !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="minimax"], .agy-model-menu-icon[data-agy-model-icon-kind="minimax"] { color: #E11D48 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="openrouter"], .agy-model-menu-icon[data-agy-model-icon-kind="openrouter"] { color: #7C3AED !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="huggingface"], .agy-model-menu-icon[data-agy-model-icon-kind="huggingface"] { color: #D97706 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="amazon"], .agy-model-menu-icon[data-agy-model-icon-kind="amazon"] { color: #D97706 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="microsoft"], .agy-model-menu-icon[data-agy-model-icon-kind="microsoft"] { color: #0284C7 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="opencode"], .agy-model-menu-icon[data-agy-model-icon-kind="opencode"] { color: #0EA5E9 !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="local"], .agy-model-menu-icon[data-agy-model-icon-kind="local"] { color: #0F766E !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="ollama"], .agy-model-menu-icon[data-agy-model-icon-kind="ollama"] { color: var(--foreground, #111827) !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="api_key"], .agy-model-menu-icon[data-agy-model-icon-kind="api_key"] { color: var(--primary, #2563eb) !important; }',
    '.agy-hm-src-icon[data-agy-model-icon-kind="hybrid"], .agy-model-menu-icon[data-agy-model-icon-kind="hybrid"] { color: var(--success, #16a34a) !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="gemini"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="gemini"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="gemini"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="gemini"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="gemini"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="gemini"] { color: #8AB4F8 !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="claude"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="claude"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="claude"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="claude"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="claude"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="claude"] { color: #E89275 !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="openai"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="openai"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="openai"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="openai"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="openai"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="openai"] { color: #34D399 !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="deepseek"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="deepseek"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="deepseek"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="deepseek"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="deepseek"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="deepseek"] { color: #8196FF !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="llama"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="llama"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="llama"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="llama"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="llama"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="llama"] { color: #60A5FA !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="qwen"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="qwen"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="qwen"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="qwen"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="qwen"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="qwen"] { color: #A78BFA !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="kimi"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="kimi"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="kimi"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="kimi"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="kimi"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="kimi"] { color: #CBD5E1 !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="nvidia"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="nvidia"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="nvidia"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="nvidia"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="nvidia"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="nvidia"] { color: #A3E635 !important; }',
    'html.dark .agy-hm-src-icon[data-agy-model-icon-kind="local"], body.theme-dark .agy-hm-src-icon[data-agy-model-icon-kind="local"], body.dark .agy-hm-src-icon[data-agy-model-icon-kind="local"], html.dark .agy-model-menu-icon[data-agy-model-icon-kind="local"], body.theme-dark .agy-model-menu-icon[data-agy-model-icon-kind="local"], body.dark .agy-model-menu-icon[data-agy-model-icon-kind="local"] { color: #2DD4BF !important; }',
    /* Footer bar */
    '.agy-hm-footer-wrap {',
    '  flex: 0 0 auto;',
    '  border-top: 1px solid color-mix(in srgb, var(--border, rgba(128,128,128,0.2)) 75%, transparent);',
    '  padding: 6px 10px 6px 10px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 6px;',
    '  background: var(--background, var(--card, #ffffff));',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-effort-tray {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 5px;',
    '  padding: 4px;',
    '  border-radius: 12px;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 10%, var(--card, #ffffff));',
    '  border: 1px solid var(--border, rgba(128,128,128,0.2));',
    '  overflow-x: auto;',
    '  scrollbar-width: none;',
    '  -ms-overflow-style: none;',
    '}',
    '.agy-hm-effort-tray::-webkit-scrollbar {',
    '  display: none;',
    '  width: 0;',
    '  height: 0;',
    '}',
    '.agy-hm-effort-opt {',
    '  appearance: none;',
    '  flex: 1 1 auto;',
    '  min-height: 36px;',
    '  padding: 5px 10px;',
    '  border-radius: 9px;',
    '  border: 1px solid transparent;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  white-space: nowrap;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-effort-opt.is-active {',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  border-color: var(--border, rgba(128,128,128,0.28));',
    '  font-weight: 600;',
    '}',
    '.agy-hm-footer-row {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '}',
    '.agy-hm-thinking-wrap {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  min-width: 0;',
    '}',
    '.agy-hm-thinking-lbl {',
    '  font-size: 12px;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-weight: 500;',
    '}',
    '.agy-hm-pill-btn {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  gap: 5px;',
    '  min-height: 36px;',
    '  padding: 6px 12px;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.28));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  white-space: nowrap;',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-pill-btn:disabled {',
    '  opacity: 0.5;',
    '  cursor: default;',
    '}',
    '.agy-hm-pill-btn.is-hybrid {',
    '  border-color: color-mix(in srgb, var(--success, #16a34a) 45%, var(--border, rgba(128,128,128,0.2)));',
    '  background: color-mix(in srgb, var(--success, #16a34a) 12%, var(--card, #ffffff));',
    '  color: var(--success, #16a34a);',
    '}',
    /* Hybrid cards & Customize modes cards */
    '.agy-hm-card {',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  border-radius: 15px;',
    '  background: var(--card, #ffffff);',
    '  padding: 11px 12px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 7px;',
    '}',
    '.agy-hm-card.is-compact {',
    '  padding: 9px 11px;',
    '  gap: 4px;',
    '}',
    '.agy-hm-card-top {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  font-size: 12px;',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-hm-role-label {',
    '  font-size: 12px;',
    '  font-weight: 700;',
    '  letter-spacing: 0.04em;',
    '  text-transform: uppercase;',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-hm-badge {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  padding: 2px 8px;',
    '  border-radius: 9999px;',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  color: var(--muted-foreground, #6b7280);',
    '  background: var(--background, var(--card, #ffffff));',
    '}',
    '.agy-hm-badge.is-custom {',
    '  border-color: color-mix(in srgb, var(--primary, #2563eb) 40%, var(--border, rgba(128,128,128,0.2)));',
    '  color: var(--primary, #2563eb);',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, var(--card, #ffffff));',
    '}',
    '.agy-hm-card-mid {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  min-width: 0;',
    '}',
    '.agy-hm-effort-chip {',
    '  appearance: none;',
    '  flex: 0 0 auto;',
    '  padding: 4px 10px;',
    '  min-height: 28px;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.3));',
    '  background: var(--background, var(--card, #ffffff));',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  line-height: 1.2;',
    '  white-space: nowrap;',
    '}',
    'button.agy-hm-effort-chip {',
    '  min-height: 36px;',
    '  min-width: 54px;',
    '  cursor: pointer;',
    '}',
    'button.agy-hm-effort-chip:active {',
    '  border-color: var(--primary, #2563eb);',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, var(--card, #ffffff));',
    '}',
    '.agy-hm-card-actions {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 10px;',
    '}',
    '.agy-hm-swap-wrap {',
    '  display: flex;',
    '  justify-content: center;',
    '  margin: -3px 0;',
    '}',
    '.agy-hm-swap-btn {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  gap: 6px;',
    '  min-height: 36px;',
    '  padding: 6px 14px;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.28));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-recipe {',
    '  margin: 0;',
    '  padding: 0 2px;',
    '  font-size: 12px;',
    '  line-height: 1.35;',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-hm-presets {',
    '  display: grid;',
    '  grid-template-columns: 1fr 1fr;',
    '  gap: 6px;',
    '}',
    '.agy-hm-preset-btn {',
    '  appearance: none;',
    '  min-height: 40px;',
    '  padding: 7px 10px;',
    '  border-radius: 12px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.26));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  line-height: 1.2;',
    '  text-align: left;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-preset-btn.is-selected {',
    '  border-color: var(--primary, #2563eb);',
    '  color: var(--primary, #2563eb);',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, var(--card, #ffffff));',
    '  font-weight: 600;',
    '}',
    '.agy-hm-status {',
    '  margin: 0;',
    '  padding: 8px 10px;',
    '  border-radius: 10px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 10%, var(--card, #ffffff));',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  line-height: 1.35;',
    '}',
    '.agy-hm-primary-btn {',
    '  appearance: none;',
    '  width: 100%;',
    '  min-height: 44px;',
    '  padding: 9px 14px;',
    '  border: 0;',
    '  border-radius: 12px;',
    '  background: var(--primary, #2563eb);',
    '  color: var(--primary-foreground, #ffffff);',
    '  font-size: 14px;',
    '  font-weight: 600;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-primary-btn:disabled {',
    '  opacity: 0.5;',
    '  cursor: not-allowed;',
    '}',
    '.agy-hm-off-btn {',
    '  appearance: none;',
    '  width: 100%;',
    '  min-height: 36px;',
    '  padding: 6px 12px;',
    '  border: 0;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-empty {',
    '  padding: 18px 10px;',
    '  font-size: 13px;',
    '  line-height: 1.45;',
    '  color: var(--muted-foreground, #6b7280);',
    '  text-align: center;',
    '}'
  ].join('\n');
}

function ensureAgyHmStyle(doc) {
  if (!doc || !doc.head || typeof doc.createElement !== 'function') return;
  var existing = doc.getElementById(AGY_HM_STYLE_ID);
  if (existing) return;
  var style = doc.createElement('style');
  style.id = AGY_HM_STYLE_ID;
  style.textContent = getAgyHmCss();
  doc.head.appendChild(style);
}

function getHmBridge() {
  try {
    return (typeof window !== 'undefined' && window.__agOrchestratorBridge) ? window.__agOrchestratorBridge : null;
  } catch (_) {
    return null;
  }
}

function getHmBridgeState() {
  var br = getHmBridge();
  if (!br || typeof br.getState !== 'function') return null;
  try {
    return br.getState() || null;
  } catch (_) {
    return null;
  }
}

function getHmNativeStorageBridge() {
  try {
    if (typeof window === 'undefined' || !window.Android) return null;
    if (typeof window.Android.getClientStorageItems !== 'function' ||
        typeof window.Android.updateClientStorageItems !== 'function') {
      return null;
    }
    var token = window.__AG_NATIVE_BRIDGE_TOKEN__ ? String(window.__AG_NATIVE_BRIDGE_TOKEN__) : '';
    if (!token) return null;
    return { api: window.Android, token: token };
  } catch (_) {
    return null;
  }
}

function readHmNativeStorageMap() {
  var ns = getHmNativeStorageBridge();
  if (!ns) return null;
  try {
    var raw = ns.api.getClientStorageItems(ns.token);
    if (!raw) return {};
    var parsed = JSON.parse(raw);
    return (parsed && typeof parsed === 'object') ? parsed : {};
  } catch (_) {
    return null;
  }
}

function writeHmNativeStorageItems(delta) {
  var ns = getHmNativeStorageBridge();
  if (!ns || !delta || typeof delta !== 'object') return false;
  try {
    return Boolean(ns.api.updateClientStorageItems(ns.token, JSON.stringify(delta)));
  } catch (_) {
    return false;
  }
}

function hydrateHmPersistentStorage() {
  var nativeMap = readHmNativeStorageMap();
  if (!nativeMap) return false;
  var backfill = {};
  var hasBackfill = false;
  var restoredHybrid = false;
  for (var i = 0; i < AGY_HM_PERSIST_KEYS.length; i++) {
    var key = AGY_HM_PERSIST_KEYS[i];
    var lsRaw = null;
    try {
      if (typeof localStorage !== 'undefined') lsRaw = localStorage.getItem(key);
    } catch (_) {}
    var natRaw = (Object.prototype.hasOwnProperty.call(nativeMap, key) && typeof nativeMap[key] === 'string')
      ? nativeMap[key]
      : null;
    if (lsRaw === null && natRaw !== null) {
      try {
        if (typeof localStorage !== 'undefined') localStorage.setItem(key, natRaw);
      } catch (_) {}
      if (key === AGY_HM_HYBRID_KEY) restoredHybrid = true;
    } else if (lsRaw !== null && natRaw === null) {
      backfill[key] = lsRaw;
      hasBackfill = true;
    }
  }
  if (hasBackfill) {
    writeHmNativeStorageItems(backfill);
  }
  if (restoredHybrid && typeof window !== 'undefined' && typeof window.dispatchEvent === 'function' && typeof CustomEvent === 'function') {
    try { window.dispatchEvent(new CustomEvent('agy:hybrid-orch-changed')); } catch (_) {}
  }
  return restoredHybrid;
}

function readHmJsonStorage(key, fallback) {
  var raw = null;
  try {
    if (typeof localStorage !== 'undefined') {
      raw = localStorage.getItem(key);
    }
  } catch (_) {}
  if (raw === null) {
    var nativeMap = readHmNativeStorageMap();
    if (nativeMap && Object.prototype.hasOwnProperty.call(nativeMap, key) && typeof nativeMap[key] === 'string') {
      raw = nativeMap[key];
      try {
        if (typeof localStorage !== 'undefined') localStorage.setItem(key, raw);
      } catch (_) {}
    }
  }
  if (!raw) return fallback;
  try {
    var parsed = JSON.parse(raw);
    return parsed !== null && parsed !== undefined ? parsed : fallback;
  } catch (_) {
    return fallback;
  }
}

function writeHmJsonStorage(key, val) {
  var raw;
  try {
    raw = JSON.stringify(val);
  } catch (_) {
    return;
  }
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(key, raw);
    }
  } catch (_) {}
  var delta = {};
  delta[key] = raw;
  writeHmNativeStorageItems(delta);
}

function getHmAllModels(oState) {
  if (!oState) return [];
  if (Array.isArray(oState.models) && oState.models.length) return oState.models;
  var seen = Object.create(null);
  var out = [];
  function pushList(list) {
    if (!Array.isArray(list)) return;
    for (var i = 0; i < list.length; i++) {
      var o = list[i];
      if (!o || o.disabled) continue;
      if (o.modelId === 'gemini-pro-orchestrator-hybrid' || o.modelId === 'byok-setup-required' || o.tagTitle === 'Hybrid') continue;
      var k = String(o.modelId || '') + '|' + String(o.value || '');
      if (seen[k]) continue;
      seen[k] = true;
      out.push(o);
    }
  }
  pushList(oState.planners);
  pushList(oState.executors);
  return out;
}

function isHmOptLocal(opt) {
  if (!opt) return false;
  if (opt.isLocal === true) return true;
  var mid = String(opt.modelId || '');
  var lbl = String(opt.label || '');
  if (mid.indexOf('agy-byok::local-huggingface::') === 0 || /^(?:models\/)?local-huggingface::/.test(mid)) return true;
  if (/^(?:models\/)?local-huggingface::/.test(lbl)) return true;
  try {
    if (typeof window !== 'undefined' && typeof window.__agIsLocalHfModel === 'function') {
      return Boolean(window.__agIsLocalHfModel(lbl, mid));
    }
  } catch (_) {}
  return false;
}

function getHmPool(opt) {
  if (isHmOptLocal(opt)) return 'local';
  if (opt && opt.isByok) return 'api';
  return 'google';
}

function getHmPoolLabel(opt) {
  var p = getHmPool(opt);
  if (p === 'local') return 'Local';
  if (p === 'api') return 'API Key';
  return 'Google';
}

function getHmModelName(opt) {
  if (!opt) return 'Default';
  var raw = opt.baseName || opt.label || opt.modelId || String(opt.value || 'Default');
  return String(raw)
    .replace(/^prof_[A-Za-z0-9_-]+::/, '')
    .replace(/^(?:agy-byok::)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/, '')
    .replace(/::effort=(none|minimal|low|medium|high|xhigh|max)$/i, '')
    .trim() || 'Default';
}

function getHmShortName(opt) {
  var name = getHmModelName(opt);
  return name.replace(/^Gemini\s+/i, '').replace(/^Claude\s+/i, '');
}

function getHmEffortText(opt) {
  if (!opt) return 'Default';
  var raw = opt.effortLabel || opt.effort || opt.defaultEffort || '';
  if (!raw) return 'Default';
  var s = String(raw);
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function getHmEffortOrder(opt) {
  var e = String((opt && opt.effort) || '').toLowerCase();
  if (Object.prototype.hasOwnProperty.call(AGY_HM_EFFORT_ORDER, e)) {
    return AGY_HM_EFFORT_ORDER[e];
  }
  return 99;
}

function hmBaseKey(opt) {
  if (!opt) return '';
  return String(opt.groupKey || getHmModelName(opt) || opt.modelId || opt.value || '');
}

function classifyHmModelIcon(opt) {
  if (!opt) return 'default';
  if (opt.kind === 'hybrid') return 'hybrid';
  var labelPart = String(opt.baseName || opt.label || '');
  var idPart = String(opt.modelId || '');
  var combined = (labelPart + ' ' + idPart).replace(/\u2192|->/g, ' ').replace(/\bhybrid\b/ig, ' ').trim();
  var kind = 'default';
  if (typeof classifyModelTriggerIcon === 'function') {
    kind = classifyModelTriggerIcon(combined, null) || 'default';
  }
  if (kind === 'default' || kind === 'hybrid') {
    if (isHmOptLocal(opt)) return 'local';
    if (opt.isByok) return 'api_key';
    return 'gemini';
  }
  return kind;
}

function getHmIconSvg(kind) {
  if (typeof MODEL_TRIGGER_ICON_SVGS === 'object' && MODEL_TRIGGER_ICON_SVGS) {
    if (MODEL_TRIGGER_ICON_SVGS[kind]) return MODEL_TRIGGER_ICON_SVGS[kind];
    if (MODEL_TRIGGER_ICON_SVGS.default) return MODEL_TRIGGER_ICON_SVGS.default;
  }
  if (kind === 'api_key') {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="8.2" cy="11.8" r="3.2"/><path d="M11.4 11.8H20.2M17 11.8V14.6M14 11.8V14"/></svg>';
  }
  return '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M12 2.5L14.8 9.2L21.5 12L14.8 14.8L12 21.5L9.2 14.8L2.5 12L9.2 9.2L12 2.5Z"/></svg>';
}

function createHmModelIcon(doc, opt, isSmall) {
  var kind = classifyHmModelIcon(opt);
  var span = doc.createElement('span');
  span.className = 'agy-hm-src-icon' + (isSmall ? ' is-sm' : '');
  span.setAttribute('aria-hidden', 'true');
  span.setAttribute('data-agy-model-icon-kind', kind);
  span.innerHTML = getHmIconSvg(kind);
  return span;
}

function createHmModeIconSvg(modeId) {
  if (modeId === 'fast') {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M13 2.5L4.5 13h6.8L9.8 21.5 19.5 11h-6.8L13 2.5Z"/></svg>';
  }
  if (modeId === 'balanced') {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3l2.2 6.2L20.5 11.5l-6.3 2.3L12 20l-2.2-6.2L3.5 11.5l6.3-2.3L12 3Z"/></svg>';
  }
  if (modeId === 'deep') {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="8.5"/><path d="M15.8 8.2l-2.1 5.5-5.5 2.1 2.1-5.5 5.5-2.1Z"/></svg>';
  }
  return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7h11l-3-3M20 17H9l3 3"/></svg>';
}

function createHmSwapSvg() {
  return '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7 16V4m0 0L3 8m4-4l4 4M17 8v12m0 0l4-4m-4 4l-4-4"/></svg>';
}

function createHmBackSvg() {
  return '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 18l-6-6 6-6"/></svg>';
}

function createHmCheckSvg() {
  return '<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6L9 17l-5-5"/></svg>';
}

function createHmSearchSvg() {
  return '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="M20 20l-3.5-3.5"/></svg>';
}

function createHmRefreshSvg() {
  return '<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>';
}

function createHmSlidersSvg() {
  return '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0"/><circle cx="16" cy="6" r="2"/><circle cx="10" cy="12" r="2"/><circle cx="18" cy="18" r="2"/></svg>';
}

function createHmGaugeSvg() {
  return '<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 14l4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/></svg>';
}

function groupHmModelsByFamily(list, isCloudRemote) {
  var grouped = [];
  var byKey = Object.create(null);

  (list || []).forEach(function (o) {
    if (!o || o.disabled) return;
    if (isCloudRemote && o.isByok) return;
    var pool = getHmPool(o);
    var key = pool + ':' + hmBaseKey(o);
    if (!byKey[key]) {
      byKey[key] = {
        key: key,
        pool: pool,
        isByok: !!o.isByok,
        isLocal: pool === 'local',
        name: getHmModelName(o),
        shortName: getHmShortName(o),
        options: []
      };
      grouped.push(byKey[key]);
    }
    byKey[key].options.push(o);
  });

  grouped.forEach(function (g) {
    g.options.sort(function (a, b) {
      return getHmEffortOrder(a) - getHmEffortOrder(b);
    });
  });

  return grouped;
}

function isHmSameOpt(a, b) {
  if (!a || !b) return false;
  if (a.modelId && b.modelId && a.modelId === b.modelId) return true;
  if (a.value && b.value && a.value === b.value && !a.isByok && !b.isByok) return true;
  return a.value === b.value && a.label === b.label;
}

function findHmSelectedFamilyAndOpt(families, oState) {
  if (!oState || oState.isOrchestratorSelected) return { family: null, opt: null };
  var selVal = Number(oState.selectedModelValue || 0);
  var selId = String(oState.selectedModelId || '');
  var selLbl = String(oState.selectedModelLabel || '');

  for (var i = 0; i < families.length; i++) {
    var g = families[i];
    for (var j = 0; j < g.options.length; j++) {
      var o = g.options[j];
      if (selId && o.modelId && o.modelId === selId) {
        return { family: g, opt: o };
      }
      if (selVal && o.value === selVal && (!selId || !o.modelId)) {
        return { family: g, opt: o };
      }
    }
  }
  if (selLbl) {
    var cleanSel = selLbl.toLowerCase();
    for (var k = 0; k < families.length; k++) {
      var fk = families[k];
      for (var m = 0; m < fk.options.length; m++) {
        var om = fk.options[m];
        if (String(om.label || '').toLowerCase() === cleanSel || getHmModelName(om).toLowerCase() === cleanSel) {
          return { family: fk, opt: om };
        }
      }
    }
  }
  return { family: null, opt: null };
}

function pickFamilyPreferredOpt(family, preferEffort) {
  if (!family || !family.options || !family.options.length) return null;
  if (preferEffort) {
    var pe = String(preferEffort).toLowerCase();
    for (var i = 0; i < family.options.length; i++) {
      if (String(family.options[i].effort || '').toLowerCase() === pe) {
        return family.options[i];
      }
    }
  }
  var defEff = String((family.options[0] && family.options[0].defaultEffort) || '').toLowerCase();
  if (defEff) {
    for (var j = 0; j < family.options.length; j++) {
      if (String(family.options[j].effort || '').toLowerCase() === defEff) {
        return family.options[j];
      }
    }
  }
  for (var k = 0; k < family.options.length; k++) {
    if (String(family.options[k].effort || '').toLowerCase() === 'medium') {
      return family.options[k];
    }
  }
  return family.options[0];
}

function resolveDefaultModeOption(modeId, families) {
  if (!families || !families.length) return null;

  var keywords = [];
  var preferEfforts = [];
  if (modeId === 'fast') {
    keywords = ['flash', 'mini', 'haiku', 'nano', 'lite', 'helium', 'neon', 'fast', 'turbo'];
    preferEfforts = ['low', 'minimal', 'medium', 'high'];
  } else if (modeId === 'balanced') {
    keywords = ['sonnet', 'helium', 'carbon', 'grok', '4o', 'balanced', 'plus'];
    preferEfforts = ['medium', 'high', 'low'];
  } else {
    keywords = ['opus', 'hydrogen', 'carbon', 'pro', 'o3', 'o1', 'r1', 'reason', 'thinking', 'grok'];
    preferEfforts = ['high', 'xhigh', 'max', 'medium'];
  }

  var poolRank = function (g) {
    if (g.pool === 'google') return 0;
    if (g.pool === 'api') return 1;
    return 2;
  };

  var chosen = null;
  for (var k = 0; k < keywords.length && !chosen; k++) {
    var kw = keywords[k];
    var hits = families.filter(function (g) {
      return (g.name + ' ' + (pickFamilyPreferredOpt(g) ? pickFamilyPreferredOpt(g).modelId : '')).toLowerCase().indexOf(kw) !== -1;
    });
    if (hits.length) {
      hits.sort(function (a, b) { return poolRank(a) - poolRank(b); });
      chosen = hits[0];
    }
  }

  if (!chosen) {
    var sorted = families.slice().sort(function (a, b) { return poolRank(a) - poolRank(b); });
    if (modeId === 'fast') chosen = sorted[0];
    else if (modeId === 'balanced') chosen = sorted[Math.min(1, sorted.length - 1)];
    else chosen = sorted[sorted.length - 1];
  }

  for (var e = 0; e < preferEfforts.length; e++) {
    var eff = preferEfforts[e];
    for (var i = 0; i < chosen.options.length; i++) {
      if (String(chosen.options[i].effort || '').toLowerCase() === eff) {
        return chosen.options[i];
      }
    }
  }

  return pickFamilyPreferredOpt(chosen, '');
}

function getHmModeOverrides() {
  var raw = readHmJsonStorage(AGY_HM_MODES_KEY, {});
  return (raw && typeof raw === 'object') ? raw : {};
}

function setHmModeOverride(modeId, opt) {
  var map = getHmModeOverrides();
  if (!opt) {
    delete map[modeId];
  } else {
    map[modeId] = {
      modelId: opt.modelId || '',
      value: Number(opt.value || 0),
      baseName: getHmModelName(opt),
      effort: opt.effort || ''
    };
  }
  writeHmJsonStorage(AGY_HM_MODES_KEY, map);
}

function resetAllHmModeOverrides() {
  writeHmJsonStorage(AGY_HM_MODES_KEY, {});
}

function matchHmSavedOpt(saved, allModels, isCloudRemote) {
  if (!saved || !allModels || !allModels.length) return null;
  var candidates = allModels.filter(function (o) {
    return o && !o.disabled && !(isCloudRemote && o.isByok);
  });
  var i;
  if (saved.modelId) {
    for (i = 0; i < candidates.length; i++) {
      if (candidates[i].modelId === saved.modelId) return candidates[i];
    }
  }
  if (saved.baseName && saved.effort) {
    var targetBase = String(saved.baseName).toLowerCase();
    var targetEff = String(saved.effort).toLowerCase();
    for (i = 0; i < candidates.length; i++) {
      if (getHmModelName(candidates[i]).toLowerCase() === targetBase &&
          String(candidates[i].effort || '').toLowerCase() === targetEff) {
        return candidates[i];
      }
    }
  }
  if (saved.value) {
    for (i = 0; i < candidates.length; i++) {
      if (candidates[i].value === saved.value) return candidates[i];
    }
  }
  return null;
}

function resolveHmMode(modeId, families, oState) {
  if (modeId === 'hybrid') {
    var pair = getHmEffectivePair(oState);
    return {
      isCustom: !!(oState && oState.savedHybrid && (oState.savedHybrid.plannerValue || oState.savedHybrid.executorValue)),
      opt: null,
      pOpt: pair.pOpt,
      eOpt: pair.eOpt
    };
  }
  var overrides = getHmModeOverrides();
  var allModels = getHmAllModels(oState);
  var saved = overrides[modeId];
  if (saved) {
    var customHit = matchHmSavedOpt(saved, allModels, !!(oState && oState.isCloudRemote));
    if (customHit) {
      return { isCustom: true, opt: customHit, pOpt: null, eOpt: null };
    }
  }
  return {
    isCustom: false,
    opt: resolveDefaultModeOption(modeId, families),
    pOpt: null,
    eOpt: null
  };
}

function getHmActiveModeId(families, oState) {
  if (oState && oState.isOrchestratorSelected) return 'hybrid';
  var sel = findHmSelectedFamilyAndOpt(families, oState);
  if (!sel.opt) return '';
  var order = ['fast', 'balanced', 'deep'];
  for (var i = 0; i < order.length; i++) {
    var resolved = resolveHmMode(order[i], families, oState);
    if (resolved.opt && isHmSameOpt(resolved.opt, sel.opt)) {
      return order[i];
    }
  }
  return '';
}

function recordHmRecentSingle(opt) {
  if (!opt) return;
  var list = readHmJsonStorage(AGY_HM_RECENT_KEY, []);
  if (!Array.isArray(list)) list = [];
  var entry = {
    type: 'single',
    modelId: opt.modelId || '',
    value: Number(opt.value || 0),
    baseName: getHmModelName(opt),
    shortName: getHmShortName(opt),
    effort: opt.effort || '',
    isByok: !!opt.isByok,
    isLocal: isHmOptLocal(opt)
  };
  var filtered = list.filter(function (it) {
    if (!it || it.type !== 'single') return true;
    if (entry.modelId && it.modelId) return it.modelId !== entry.modelId;
    return it.baseName !== entry.baseName;
  });
  filtered.unshift(entry);
  writeHmJsonStorage(AGY_HM_RECENT_KEY, filtered.slice(0, AGY_HM_MAX_RECENT));
}

function recordHmRecentHybrid(pOpt, eOpt) {
  if (!pOpt || !eOpt) return;
  var list = readHmJsonStorage(AGY_HM_RECENT_KEY, []);
  if (!Array.isArray(list)) list = [];
  var entry = {
    type: 'hybrid',
    pv: Number(pOpt.value || 0),
    ev: Number(eOpt.value || 0),
    pId: pOpt.modelId || '',
    eId: eOpt.modelId || '',
    pName: getHmShortName(pOpt),
    eName: getHmShortName(eOpt)
  };
  var filtered = list.filter(function (it) {
    if (!it || it.type !== 'hybrid') return true;
    return !(it.pName === entry.pName && it.eName === entry.eName);
  });
  filtered.unshift(entry);
  writeHmJsonStorage(AGY_HM_RECENT_KEY, filtered.slice(0, AGY_HM_MAX_RECENT));
}

function getHmRecentEntries(oState, families) {
  var raw = readHmJsonStorage(AGY_HM_RECENT_KEY, []);
  var list = Array.isArray(raw) ? raw.slice() : [];
  var allModels = getHmAllModels(oState);
  var out = [];
  var seen = Object.create(null);

  function addEntry(ent) {
    if (!ent) return;
    var sig = ent.type === 'hybrid'
      ? ('h:' + (ent.pOpt ? hmBaseKey(ent.pOpt) : ent.pName) + '->' + (ent.eOpt ? hmBaseKey(ent.eOpt) : ent.eName))
      : ('s:' + (ent.opt ? hmBaseKey(ent.opt) : ent.baseName));
    if (seen[sig]) return;
    seen[sig] = true;
    out.push(ent);
  }

  for (var i = 0; i < list.length; i++) {
    var it = list[i];
    if (!it) continue;
    if (it.type === 'hybrid') {
      if (!oState || !oState.available) continue;
      var pOpt = findHmOpt(it.pv, oState.planners, oState.effectivePlanner);
      var eOpt = findHmOpt(it.ev, oState.executors, oState.effectiveExecutor);
      if (oState.isCloudRemote && ((pOpt && pOpt.isByok) || (eOpt && eOpt.isByok))) continue;
      if (pOpt && eOpt) {
        addEntry({ type: 'hybrid', pv: pOpt.value, ev: eOpt.value, pOpt: pOpt, eOpt: eOpt });
      }
    } else if (it.type === 'single') {
      var opt = matchHmSavedOpt(it, allModels, !!(oState && oState.isCloudRemote));
      if (opt) addEntry({ type: 'single', opt: opt });
    }
  }

  // Seed useful defaults on first run so the strip is immediately helpful.
  if (out.length < 3 && oState && oState.available) {
    var pair = getHmEffectivePair(oState);
    if (pair.pOpt && pair.eOpt && !(oState.isCloudRemote && (pair.pOpt.isByok || pair.eOpt.isByok))) {
      addEntry({ type: 'hybrid', pv: pair.pOpt.value, ev: pair.eOpt.value, pOpt: pair.pOpt, eOpt: pair.eOpt });
    }
  }
  var sel = findHmSelectedFamilyAndOpt(families, oState);
  if (out.length < 3 && sel.opt) {
    addEntry({ type: 'single', opt: sel.opt });
  }
  for (var f = 0; f < families.length && out.length < 3; f++) {
    var pref = pickFamilyPreferredOpt(families[f], '');
    if (pref) addEntry({ type: 'single', opt: pref });
  }

  return out.slice(0, AGY_HM_MAX_RECENT);
}

function isHmValidVal(val, list) {
  if (!val || val === 0) return true;
  if (!Array.isArray(list)) return false;
  return list.some(function (o) { return o && o.value === val && !o.disabled; });
}

function findHmOpt(val, list, fallback) {
  if (Array.isArray(list) && val) {
    for (var i = 0; i < list.length; i++) {
      if (list[i] && list[i].value === val) return list[i];
    }
  }
  return fallback || (Array.isArray(list) && list.length ? list[0] : null);
}

function syncHmDraftFromState(oState) {
  if (!oState) return;
  var saved = oState.savedHybrid || null;
  var rawP = Number(oState.plannerValue || 0);
  var rawE = Number(oState.executorValue || 0);
  if (!rawP && saved && saved.plannerValue) rawP = Number(saved.plannerValue);
  if (!rawE && saved && saved.executorValue) rawE = Number(saved.executorValue);

  if (!agyHmState.draft.initialized) {
    agyHmState.draft.plannerValue = isHmValidVal(rawP, oState.planners) ? rawP : 0;
    agyHmState.draft.executorValue = isHmValidVal(rawE, oState.executors) ? rawE : 0;
    agyHmState.draft.initialized = true;
    agyHmState.draft.dirty = false;
    return;
  }

  if (!agyHmState.draft.dirty && agyHmState.draft.plannerValue === 0 && rawP && isHmValidVal(rawP, oState.planners)) {
    agyHmState.draft.plannerValue = rawP;
  } else if (!isHmValidVal(agyHmState.draft.plannerValue, oState.planners)) {
    agyHmState.draft.plannerValue = isHmValidVal(rawP, oState.planners) ? rawP : 0;
  }
  if (!agyHmState.draft.dirty && agyHmState.draft.executorValue === 0 && rawE && isHmValidVal(rawE, oState.executors)) {
    agyHmState.draft.executorValue = rawE;
  } else if (!isHmValidVal(agyHmState.draft.executorValue, oState.executors)) {
    agyHmState.draft.executorValue = isHmValidVal(rawE, oState.executors) ? rawE : 0;
  }
}

function getHmEffectivePair(oState) {
  var pOpt = findHmOpt(agyHmState.draft.plannerValue, oState && oState.planners, oState && oState.effectivePlanner);
  var eOpt = findHmOpt(agyHmState.draft.executorValue, oState && oState.executors, oState && oState.effectiveExecutor);
  return { pOpt: pOpt, eOpt: eOpt };
}

function getHmRecipe(pOpt, eOpt) {
  var pByok = !!(pOpt && pOpt.isByok);
  var eByok = !!(eOpt && eOpt.isByok);
  if (pByok && !eByok) return 'API key plans the steps. Google runs them.';
  if (!pByok && eByok) return 'Google handles planning. API key runs the steps.';
  if (!pByok && !eByok) return 'Both planning and execution stay on Google Account.';
  return 'Both planning and execution use Custom API Key.';
}

function getHmActivePresetId(pOpt, eOpt) {
  var pByok = !!(pOpt && pOpt.isByok);
  var eByok = !!(eOpt && eOpt.isByok);
  if (pByok && !eByok) return 'api-google';
  if (!pByok && eByok) return 'google-api';
  if (!pByok && !eByok) return 'both-google';
  return 'both-api';
}

function pickHmBestOption(list, wantByok, excludeBase) {
  if (!Array.isArray(list)) return null;
  var candidates = list.filter(function (o) {
    if (!o || o.disabled) return false;
    if (Boolean(o.isByok) !== Boolean(wantByok)) return false;
    if (excludeBase && hmBaseKey(o) === excludeBase) return false;
    return true;
  });
  if (!candidates.length) return null;
  for (var i = 0; i < candidates.length; i++) {
    if (String(candidates[i].effort || '').toLowerCase() === 'high') return candidates[i];
  }
  return candidates[0];
}

function pickHmEffortOption(list, wantByok, targetEffort) {
  if (!Array.isArray(list)) return null;
  for (var i = 0; i < list.length; i++) {
    var o = list[i];
    if (!o || o.disabled) continue;
    if (Boolean(o.isByok) !== Boolean(wantByok)) continue;
    if (String(o.effort || '').toLowerCase() === targetEffort) return o;
  }
  return null;
}

function resolveHmPresetPair(presetId, oState) {
  var planners = (oState && Array.isArray(oState.planners)) ? oState.planners : [];
  var executors = (oState && Array.isArray(oState.executors)) ? oState.executors : [];
  var p = null;
  var e = null;

  if (presetId === 'api-google') {
    p = pickHmBestOption(planners, true, '');
    e = pickHmBestOption(executors, false, '');
  } else if (presetId === 'google-api') {
    p = pickHmBestOption(planners, false, '');
    e = pickHmBestOption(executors, true, '');
  } else if (presetId === 'both-google' || presetId === 'both-api') {
    var wantByok = presetId === 'both-api';
    p = pickHmBestOption(planners, wantByok, '');
    if (p) {
      e = pickHmBestOption(executors, wantByok, hmBaseKey(p));
      if (!e) {
        var medExec = pickHmEffortOption(executors, wantByok, 'medium');
        var highPlan = pickHmEffortOption(planners, wantByok, 'high');
        if (highPlan && medExec) {
          p = highPlan;
          e = medExec;
        } else {
          e = pickHmBestOption(executors, wantByok, '');
        }
      }
    }
  }

  if (!p || !e) return null;
  return { pv: p.value, ev: e.value };
}

function callHmSetModels(pv, ev) {
  try {
    if (typeof localStorage !== 'undefined' && pv && ev) {
      localStorage.setItem(AGY_HM_HYBRID_KEY, JSON.stringify({ plannerValue: pv, executorValue: ev, ts: Date.now() }));
    }
  } catch (_) {}
  var br = getHmBridge();
  if (!br || typeof br.setModels !== 'function') return;
  try {
    Promise.resolve(br.setModels(pv, ev)).catch(function () {});
  } catch (_) {}
}

function callHmSelectModel(doc, opt) {
  if (!opt) return false;
  recordHmRecentSingle(opt);
  var br = getHmBridge();
  if (br && typeof br.selectModel === 'function') {
    try {
      if (br.selectModel({ value: opt.value, modelId: opt.modelId || '' })) {
        return true;
      }
    } catch (_) {}
  }
  // Fallback for cached upstream bundles without bridge.selectModel: click matching row.
  var panel = doc && doc.querySelector(AGY_HM_PANEL_SEL);
  if (!panel) return false;
  var name = getHmModelName(opt);
  var rows = panel.querySelectorAll('[data-testid="model-selector-item"], [data-testid="model-selector-effort-group-row"]');
  for (var i = 0; i < rows.length; i++) {
    var r = rows[i];
    var rl = (r.getAttribute('data-model-label') || r.getAttribute('data-model-base') || '').trim();
    if (rl && (rl === opt.label || rl === name)) {
      try { r.click(); return true; } catch (_) {}
    }
  }
  return false;
}

function triggerHmRefresh(doc) {
  var panel = doc && doc.querySelector(AGY_HM_PANEL_SEL);
  if (!panel) return;
  var btn = panel.querySelector('[data-testid="model-selector-header"] button');
  if (btn && typeof btn.click === 'function') {
    try { btn.click(); } catch (_) {}
  }
}

function openHmUsage(doc) {
  try {
    if (typeof window !== 'undefined' && window.__agGoogleAccounts && typeof window.__agGoogleAccounts.openModal === 'function') {
      window.__agGoogleAccounts.openModal({ preferWeb: true });
      return;
    }
  } catch (_) {}
  var panel = doc && doc.querySelector(AGY_HM_PANEL_SEL);
  var usageBtn = panel && panel.querySelector('[data-testid="model-selector-view-usage"]');
  if (usageBtn && typeof usageBtn.click === 'function') {
    try { usageBtn.click(); } catch (_) {}
  }
}

function openHmManage(tab) {
  try {
    if (typeof window !== 'undefined' && typeof window.__agOpenAiModelsModal === 'function') {
      window.__agOpenAiModelsModal(null, tab || undefined);
    }
  } catch (_) {}
}

function closeUpstreamOrchSubmenu(doc) {
  if (!doc || !doc.querySelectorAll) return;
  var now = Date.now();
  if (now - agyHmState.suppressCloseTick < 250) return;

  var strayRows = doc.querySelectorAll('[data-testid="orchestrator-picker-row"]');
  var hasExternal = false;
  for (var i = 0; i < strayRows.length; i++) {
    var r = strayRows[i];
    if (!r || !r.closest) continue;
    if (!r.closest(AGY_HM_PANEL_SEL)) {
      hasExternal = true;
      break;
    }
  }
  if (!hasExternal) return;

  agyHmState.suppressCloseTick = now;
  var popup = strayRows[0].closest('[data-bottom-sheet-popup], [role="menu"], [data-popover-popup]');
  if (popup && popup.querySelector) {
    var back = popup.querySelector('[data-testid="bottom-sheet-backdrop"]');
    if (back && typeof back.click === 'function') {
      back.click();
      return;
    }
  }
  if (popup && popup.style) {
    popup.style.display = 'none';
  }
}

function matchesHmSearch(family, query) {
  var q = String(query || '').trim().toLowerCase();
  if (!q) return true;
  var opt0 = family.options && family.options[0];
  var poolWord = family.pool === 'local' ? 'local huggingface offline' : (family.pool === 'api' ? 'api key byok custom' : 'google account');
  var hay = (family.name + ' ' + (opt0 ? (opt0.label + ' ' + opt0.modelId) : '') + ' ' + poolWord).toLowerCase();
  return hay.indexOf(q) !== -1;
}

function findHmChild(parent, rootVal) {
  if (!parent || !parent.children) return null;
  for (var i = 0; i < parent.children.length; i++) {
    var ch = parent.children[i];
    if (ch && typeof ch.getAttribute === 'function' && ch.getAttribute('data-agy-hm-root') === rootVal) {
      return ch;
    }
  }
  return null;
}

function resetShellRefs() {
  agyHmState.shellEl = null;
  agyHmState.searchInputEl = null;
  agyHmState.pickSearchInputEl = null;
  agyHmState.listContainerEl = null;
  agyHmState.pickListContainerEl = null;
  agyHmState.bodyEl = null;
  agyHmState.headerEl = null;
  agyHmState.footerEl = null;
  agyHmState.modeBarEl = null;
  agyHmState.recentEl = null;
  agyHmState.lastRenderSig = '';
}

function renderHmModelListContent(doc, container, families, oState, query) {
  container.innerHTML = '';
  var filtered = families.filter(function (g) { return matchesHmSearch(g, query); });
  var googleList = filtered.filter(function (g) { return g.pool === 'google'; });
  var apiList = filtered.filter(function (g) { return g.pool === 'api'; });
  var localList = filtered.filter(function (g) { return g.pool === 'local'; });

  var sel = findHmSelectedFamilyAndOpt(families, oState);
  var selectedKey = sel.family ? sel.family.key : '';

  function appendSection(title, items, manageLabel, manageTab) {
    if (!items.length && !(manageLabel && !query)) return;
    var head = doc.createElement('div');
    head.className = 'agy-hm-group-head';
    var lbl = doc.createElement('span');
    lbl.className = 'agy-hm-sec-label';
    lbl.textContent = title;
    head.appendChild(lbl);
    if (manageLabel) {
      var mBtn = doc.createElement('button');
      mBtn.type = 'button';
      mBtn.className = 'agy-hm-text-link';
      mBtn.textContent = manageLabel;
      mBtn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        openHmManage(manageTab);
      });
      head.appendChild(mBtn);
    }
    container.appendChild(head);

    if (!items.length) return;
    var wrap = doc.createElement('div');
    wrap.className = 'agy-hm-group-list';

    items.forEach(function (g) {
      var isSelected = g.key === selectedKey;
      var shownOpt = isSelected && sel.opt ? sel.opt : pickFamilyPreferredOpt(g, '');
      var row = doc.createElement('button');
      row.type = 'button';
      row.className = 'agy-hm-row' + (isSelected ? ' is-selected' : '');
      row.setAttribute('data-agy-hm-model-key', g.key);

      var left = doc.createElement('div');
      left.className = 'agy-hm-model-info';
      left.appendChild(createHmModelIcon(doc, shownOpt || { isByok: g.isByok, isLocal: g.isLocal, label: g.name }, false));
      var nm = doc.createElement('span');
      nm.className = 'agy-hm-model-name';
      nm.textContent = g.name;
      left.appendChild(nm);
      row.appendChild(left);

      if (isSelected) {
        var right = doc.createElement('div');
        right.className = 'agy-hm-row-right';
        var chk = doc.createElement('span');
        chk.className = 'agy-hm-check';
        chk.innerHTML = createHmCheckSvg();
        right.appendChild(chk);
        row.appendChild(right);
      }

      row.addEventListener('click', function (ev) {
        ev.stopPropagation();
        var targetOpt = isSelected && sel.opt ? sel.opt : pickFamilyPreferredOpt(g, '');
        if (!targetOpt) return;
        agyHmState.effortMenuOpen = false;
        callHmSelectModel(doc, targetOpt);
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      });

      wrap.appendChild(row);
    });
    container.appendChild(wrap);
  }

  var hasApiModal = typeof window !== 'undefined' && typeof window.__agOpenAiModelsModal === 'function';
  appendSection('GOOGLE ACCOUNT', googleList, '', '');
  appendSection('CUSTOM API KEY', apiList, hasApiModal ? 'Manage' : '', '');
  if (localList.length) {
    appendSection('LOCAL', localList, hasApiModal ? 'Manage' : '', 'local');
  }

  if (!filtered.length) {
    var empty = doc.createElement('p');
    empty.className = 'agy-hm-empty';
    empty.textContent = query ? ('No models match "' + query + '".') : 'No models available.';
    container.appendChild(empty);
  }
}

function renderHmRecentBar(doc, recentSec, families, oState) {
  recentSec.innerHTML = '';
  if (agyHmState.searchQuery.trim()) {
    recentSec.style.display = 'none';
    return;
  }
  var entries = getHmRecentEntries(oState, families);
  if (!entries.length) {
    recentSec.style.display = 'none';
    return;
  }
  recentSec.style.display = '';

  var lbl = doc.createElement('span');
  lbl.className = 'agy-hm-sec-label';
  lbl.textContent = 'RECENT';
  recentSec.appendChild(lbl);

  var strip = doc.createElement('div');
  strip.className = 'agy-hm-recent-strip scrollbar-none';
  var sel = findHmSelectedFamilyAndOpt(families, oState);

  entries.forEach(function (ent) {
    var chip = doc.createElement('button');
    chip.type = 'button';
    if (ent.type === 'hybrid') {
      var isHybActive = !!(oState && oState.isOrchestratorSelected);
      chip.className = 'agy-hm-recent-chip is-hybrid' + (isHybActive ? ' is-active' : '');
      chip.appendChild(createHmModelIcon(doc, ent.pOpt, true));
      var txt = doc.createElement('span');
      txt.textContent = getHmShortName(ent.pOpt) + ' \u2192 ' + getHmShortName(ent.eOpt);
      chip.appendChild(txt);
      chip.appendChild(createHmModelIcon(doc, ent.eOpt, true));
      chip.addEventListener('click', function (ev) {
        ev.stopPropagation();
        var br = getHmBridge();
        if (!br || typeof br.setHybridEnabled !== 'function') return;
        agyHmState.draft.plannerValue = ent.pv;
        agyHmState.draft.executorValue = ent.ev;
        recordHmRecentHybrid(ent.pOpt, ent.eOpt);
        Promise.resolve(br.setHybridEnabled(true, ent.pv, ent.ev)).then(function () {
          agyHmState.lastRenderSig = '';
          syncHmPanel(doc);
        }, function () {});
      });
    } else {
      var isSingleActive = !!(sel.opt && hmBaseKey(sel.opt) === hmBaseKey(ent.opt));
      chip.className = 'agy-hm-recent-chip' + (isSingleActive ? ' is-active' : '');
      chip.appendChild(createHmModelIcon(doc, ent.opt, true));
      var stxt = doc.createElement('span');
      stxt.textContent = getHmShortName(ent.opt);
      chip.appendChild(stxt);
      chip.addEventListener('click', function (ev) {
        ev.stopPropagation();
        callHmSelectModel(doc, ent.opt);
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      });
    }
    strip.appendChild(chip);
  });

  recentSec.appendChild(strip);
}

function renderHmModeBar(doc, modeBar, families, oState) {
  var prevPills = modeBar.querySelector ? modeBar.querySelector('.agy-hm-mode-pills') : null;
  var prevScrollLeft = prevPills ? (prevPills.scrollLeft || 0) : 0;
  modeBar.innerHTML = '';
  var row = doc.createElement('div');
  row.className = 'agy-hm-mode-row';

  var pills = doc.createElement('div');
  pills.className = 'agy-hm-mode-pills scrollbar-none';
  var activeModeId = getHmActiveModeId(families, oState);

  AGY_HM_MODES.forEach(function (m) {
    var resolved = resolveHmMode(m.id, families, oState);
    var isHyb = m.id === 'hybrid';
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-hm-mode-pill' + (isHyb ? ' is-hybrid' : '') + (activeModeId === m.id ? ' is-active' : '');
    btn.setAttribute('data-agy-hm-mode', m.id);
    btn.setAttribute('title', m.label + ' — ' + m.hint + (resolved.isCustom ? ' (Custom)' : ' (Default)'));
    btn.innerHTML = createHmModeIconSvg(m.id);

    var lbl = doc.createElement('span');
    lbl.className = 'agy-hm-mode-pill-lbl';
    lbl.textContent = m.label;
    btn.appendChild(lbl);

    if (resolved.isCustom && !isHyb) {
      var dot = doc.createElement('span');
      dot.className = 'agy-hm-custom-dot';
      dot.setAttribute('aria-hidden', 'true');
      btn.appendChild(dot);
    }

    btn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (isHyb) {
        var br = getHmBridge();
        var pair = getHmEffectivePair(oState);
        var cloudBlk = !!(oState && oState.isCloudRemote && ((pair.pOpt && pair.pOpt.isByok) || (pair.eOpt && pair.eOpt.isByok)));
        if (!oState || !oState.available || cloudBlk || !pair.pOpt || !pair.eOpt || !br || typeof br.setHybridEnabled !== 'function') {
          agyHmState.view = 'hybrid';
          agyHmState.lastRenderSig = '';
          syncHmPanel(doc);
          return;
        }
        if (oState.isOrchestratorSelected) {
          agyHmState.view = 'hybrid';
          agyHmState.lastRenderSig = '';
          syncHmPanel(doc);
          return;
        }
        recordHmRecentHybrid(pair.pOpt, pair.eOpt);
        Promise.resolve(br.setHybridEnabled(true, agyHmState.draft.plannerValue, agyHmState.draft.executorValue)).then(function () {
          agyHmState.lastRenderSig = '';
          syncHmPanel(doc);
        }, function () {});
        return;
      }
      if (resolved.opt) {
        callHmSelectModel(doc, resolved.opt);
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      }
    });

    pills.appendChild(btn);
  });

  row.appendChild(pills);
  modeBar.appendChild(row);
  if (prevScrollLeft > 0) pills.scrollLeft = prevScrollLeft;

  // Ultra-compact single-line summary for the active mode (takes only ~16px).
  var meta = doc.createElement('div');
  meta.className = 'agy-hm-mode-meta';
  var metaTxt = doc.createElement('span');
  metaTxt.className = 'agy-hm-mode-meta-txt';
  if (activeModeId === 'hybrid') {
    var hp = getHmEffectivePair(oState);
    metaTxt.textContent = (hp.pOpt && hp.eOpt)
      ? ('Hybrid \u00b7 ' + getHmShortName(hp.pOpt) + ' \u2192 ' + getHmShortName(hp.eOpt))
      : 'Hybrid route';
  } else if (activeModeId) {
    var mr = resolveHmMode(activeModeId, families, oState);
    var mDef = AGY_HM_MODES.find(function (x) { return x.id === activeModeId; });
    metaTxt.textContent = (mDef ? mDef.label : activeModeId) + ' \u00b7 ' +
      (mr.opt ? (getHmShortName(mr.opt) + ' (' + getHmEffortText(mr.opt) + ')') : '') +
      ' \u00b7 ' + (mr.isCustom ? 'Custom' : 'Default');
  } else {
    var sel = findHmSelectedFamilyAndOpt(families, oState);
    metaTxt.textContent = sel.opt ? (getHmShortName(sel.opt) + ' \u00b7 ' + getHmEffortText(sel.opt)) : 'Pick a mode or model';
  }
  meta.appendChild(metaTxt);

  var editLink = doc.createElement('button');
  editLink.type = 'button';
  editLink.className = 'agy-hm-text-link';
  editLink.style.padding = '0 2px';
  editLink.style.minHeight = '20px';
  editLink.textContent = 'Edit';
  editLink.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.view = activeModeId === 'hybrid' ? 'hybrid' : 'modes';
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });
  meta.appendChild(editLink);
  modeBar.appendChild(meta);
}

function renderHmFooter(doc, footerEl, families, oState) {
  footerEl.innerHTML = '';
  var sel = findHmSelectedFamilyAndOpt(families, oState);
  var isHybActive = !!(oState && oState.isOrchestratorSelected);
  var hasMultiEffort = !isHybActive && sel.family && sel.family.options && sel.family.options.length > 1;

  if (agyHmState.effortMenuOpen && hasMultiEffort) {
    var tray = doc.createElement('div');
    tray.className = 'agy-hm-effort-tray scrollbar-none';
    sel.family.options.forEach(function (opt) {
      var btn = doc.createElement('button');
      btn.type = 'button';
      btn.className = 'agy-hm-effort-opt' + (isHmSameOpt(opt, sel.opt) ? ' is-active' : '');
      btn.textContent = getHmEffortText(opt);
      btn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        agyHmState.effortMenuOpen = false;
        callHmSelectModel(doc, opt);
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      });
      tray.appendChild(btn);
    });
    footerEl.appendChild(tray);
  } else {
    agyHmState.effortMenuOpen = false;
  }

  var row = doc.createElement('div');
  row.className = 'agy-hm-footer-row';

  var thinkWrap = doc.createElement('div');
  thinkWrap.className = 'agy-hm-thinking-wrap';
  var tLbl = doc.createElement('span');
  tLbl.className = 'agy-hm-thinking-lbl';
  tLbl.textContent = 'Thinking';
  thinkWrap.appendChild(tLbl);

  var tBtn = doc.createElement('button');
  tBtn.type = 'button';
  tBtn.className = 'agy-hm-pill-btn';
  if (isHybActive) {
    tBtn.disabled = true;
    tBtn.textContent = 'By role';
  } else if (hasMultiEffort) {
    tBtn.textContent = getHmEffortText(sel.opt) + ' \u25be';
    tBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyHmState.effortMenuOpen = !agyHmState.effortMenuOpen;
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
    });
  } else {
    tBtn.disabled = true;
    tBtn.textContent = sel.opt ? getHmEffortText(sel.opt) : 'Auto';
  }
  thinkWrap.appendChild(tBtn);

  var pairBtn = doc.createElement('button');
  pairBtn.type = 'button';
  pairBtn.className = 'agy-hm-pill-btn' + (isHybActive ? ' is-hybrid' : '');
  pairBtn.textContent = isHybActive ? 'Edit pair \u2192' : 'Pair two \u2192';
  pairBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.effortMenuOpen = false;
    agyHmState.view = 'hybrid';
    agyHmState.statusMsg = '';
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });

  row.appendChild(thinkWrap);
  row.appendChild(pairBtn);
  footerEl.appendChild(row);
}

function buildMainViewShell(doc, panel, families, oState) {
  var shell = doc.createElement('div');
  shell.className = 'agy-hm-shell';
  shell.setAttribute('data-agy-hm-root', 'shell');
  shell.setAttribute('data-agy-hm-view', 'model');

  // Header
  var header = doc.createElement('div');
  header.className = 'agy-hm-header';
  var hLeft = doc.createElement('div');
  hLeft.className = 'agy-hm-header-left';
  var title = doc.createElement('span');
  title.className = 'agy-hm-title';
  title.textContent = 'Model';
  hLeft.appendChild(title);

  var hRight = doc.createElement('div');
  hRight.className = 'agy-hm-header-right';
  if (typeof window !== 'undefined' && window.__agAiTelemetry && typeof window.__agAiTelemetry.createHeaderButton === 'function') {
    var telBtn = window.__agAiTelemetry.createHeaderButton(doc, function () {
      agyHmState.effortMenuOpen = false;
      agyHmState.view = 'telemetry';
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
    });
    hRight.appendChild(telBtn);
  }
  var usageBtn = doc.createElement('button');
  usageBtn.type = 'button';
  usageBtn.className = 'agy-hm-icon-btn';
  usageBtn.setAttribute('aria-label', 'View usage');
  usageBtn.setAttribute('title', 'View usage');
  usageBtn.innerHTML = createHmGaugeSvg();
  usageBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    openHmUsage(doc);
  });
  hRight.appendChild(usageBtn);

  var refBtn = doc.createElement('button');
  refBtn.type = 'button';
  refBtn.className = 'agy-hm-icon-btn';
  refBtn.setAttribute('aria-label', 'Refresh models');
  refBtn.setAttribute('title', 'Refresh models');
  refBtn.innerHTML = createHmRefreshSvg();
  refBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    triggerHmRefresh(doc);
  });
  hRight.appendChild(refBtn);

  header.appendChild(hLeft);
  header.appendChild(hRight);
  shell.appendChild(header);

  // Compact Choose Mode Bar
  var modeBar = doc.createElement('div');
  modeBar.className = 'agy-hm-mode-sec';
  shell.appendChild(modeBar);

  // Search box (kept mounted so Android keyboard focus never drops while typing)
  var searchWrap = doc.createElement('div');
  searchWrap.className = 'agy-hm-search-wrap';
  var searchBox = doc.createElement('div');
  searchBox.className = 'agy-hm-search-box';
  var sIco = doc.createElement('span');
  sIco.className = 'agy-hm-search-ico';
  sIco.innerHTML = createHmSearchSvg();
  var sInput = doc.createElement('input');
  sInput.type = 'search';
  sInput.className = 'agy-hm-search-input';
  sInput.placeholder = 'Search models...';
  sInput.value = agyHmState.searchQuery;
  sInput.setAttribute('autocomplete', 'off');
  sInput.setAttribute('spellcheck', 'false');

  var sClear = doc.createElement('button');
  sClear.type = 'button';
  sClear.className = 'agy-hm-search-clear';
  sClear.setAttribute('aria-label', 'Clear search');
  sClear.textContent = '\u00d7';
  sClear.style.display = agyHmState.searchQuery ? 'inline-flex' : 'none';

  sInput.addEventListener('input', function () {
    agyHmState.searchQuery = sInput.value || '';
    sClear.style.display = agyHmState.searchQuery ? 'inline-flex' : 'none';
    var curState = getHmBridgeState();
    var curFamilies = groupHmModelsByFamily(getHmAllModels(curState), !!(curState && curState.isCloudRemote));
    renderHmRecentBar(doc, recentSec, curFamilies, curState);
    renderHmModelListContent(doc, listBody, curFamilies, curState, agyHmState.searchQuery);
  });
  sClear.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.searchQuery = '';
    sInput.value = '';
    sClear.style.display = 'none';
    var curState = getHmBridgeState();
    var curFamilies = groupHmModelsByFamily(getHmAllModels(curState), !!(curState && curState.isCloudRemote));
    renderHmRecentBar(doc, recentSec, curFamilies, curState);
    renderHmModelListContent(doc, listBody, curFamilies, curState, '');
  });

  searchBox.appendChild(sIco);
  searchBox.appendChild(sInput);
  searchBox.appendChild(sClear);
  searchWrap.appendChild(searchBox);
  shell.appendChild(searchWrap);

  // Recent Chips
  var recentSec = doc.createElement('div');
  recentSec.className = 'agy-hm-recent-sec';
  shell.appendChild(recentSec);

  // Scrollable Clean Model List
  var listBody = doc.createElement('div');
  listBody.className = 'agy-hm-body';
  shell.appendChild(listBody);

  // Compact Footer
  var footer = doc.createElement('div');
  footer.className = 'agy-hm-footer-wrap';
  shell.appendChild(footer);

  panel.appendChild(shell);

  agyHmState.shellEl = shell;
  agyHmState.headerEl = header;
  agyHmState.modeBarEl = modeBar;
  agyHmState.searchInputEl = sInput;
  agyHmState.recentEl = recentSec;
  agyHmState.listContainerEl = listBody;
  agyHmState.footerEl = footer;

  renderHmModeBar(doc, modeBar, families, oState);
  renderHmRecentBar(doc, recentSec, families, oState);
  renderHmModelListContent(doc, listBody, families, oState, agyHmState.searchQuery);
  renderHmFooter(doc, footer, families, oState);
}

function buildModesCustomizeShell(doc, panel, families, oState) {
  var shell = doc.createElement('div');
  shell.className = 'agy-hm-shell';
  shell.setAttribute('data-agy-hm-root', 'shell');
  shell.setAttribute('data-agy-hm-view', 'modes');

  var overrides = getHmModeOverrides();
  var hasAnyCustom = !!(overrides.fast || overrides.balanced || overrides.deep);

  var header = doc.createElement('div');
  header.className = 'agy-hm-header';
  var hLeft = doc.createElement('div');
  hLeft.className = 'agy-hm-header-left';
  var backBtn = doc.createElement('button');
  backBtn.type = 'button';
  backBtn.className = 'agy-hm-icon-btn';
  backBtn.setAttribute('aria-label', 'Back');
  backBtn.innerHTML = createHmBackSvg();
  backBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.view = 'model';
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });
  var title = doc.createElement('span');
  title.className = 'agy-hm-title';
  title.textContent = 'Customize modes';
  hLeft.appendChild(backBtn);
  hLeft.appendChild(title);

  var resetAll = doc.createElement('button');
  resetAll.type = 'button';
  resetAll.className = 'agy-hm-text-link';
  resetAll.disabled = !hasAnyCustom;
  resetAll.textContent = 'Reset all';
  resetAll.addEventListener('click', function (ev) {
    ev.stopPropagation();
    resetAllHmModeOverrides();
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });

  header.appendChild(hLeft);
  header.appendChild(resetAll);
  shell.appendChild(header);

  var body = doc.createElement('div');
  body.className = 'agy-hm-body';

  AGY_HM_MODES.forEach(function (m) {
    var resolved = resolveHmMode(m.id, families, oState);
    var card = doc.createElement('div');
    card.className = 'agy-hm-card is-compact';

    var top = doc.createElement('div');
    top.className = 'agy-hm-card-top';
    var leftTag = doc.createElement('span');
    leftTag.style.display = 'inline-flex';
    leftTag.style.alignItems = 'center';
    leftTag.style.gap = '6px';
    leftTag.style.fontWeight = '600';
    leftTag.style.color = 'var(--foreground, #111827)';
    leftTag.innerHTML = createHmModeIconSvg(m.id);
    var mSvg = leftTag.querySelector('svg');
    if (mSvg) { mSvg.setAttribute('width', '14'); mSvg.setAttribute('height', '14'); }
    var mName = doc.createElement('span');
    mName.textContent = m.label;
    leftTag.appendChild(mName);

    var badge = doc.createElement('span');
    badge.className = 'agy-hm-badge' + (resolved.isCustom ? ' is-custom' : '');
    badge.textContent = resolved.isCustom ? 'Custom' : 'Default';
    top.appendChild(leftTag);
    top.appendChild(badge);
    card.appendChild(top);

    var mid = doc.createElement('div');
    mid.className = 'agy-hm-card-mid';
    var info = doc.createElement('div');
    info.className = 'agy-hm-model-info';
    if (m.id === 'hybrid') {
      if (resolved.pOpt && resolved.eOpt) {
        info.appendChild(createHmModelIcon(doc, resolved.pOpt, true));
        var hTxt = doc.createElement('span');
        hTxt.className = 'agy-hm-model-name';
        hTxt.style.fontSize = '13px';
        hTxt.textContent = getHmShortName(resolved.pOpt) + ' \u2192 ' + getHmShortName(resolved.eOpt);
        info.appendChild(hTxt);
        info.appendChild(createHmModelIcon(doc, resolved.eOpt, true));
      } else {
        var hEmpty = doc.createElement('span');
        hEmpty.className = 'agy-hm-model-sub';
        hEmpty.textContent = 'Not configured';
        info.appendChild(hEmpty);
      }
    } else if (resolved.opt) {
      info.appendChild(createHmModelIcon(doc, resolved.opt, false));
      var nm = doc.createElement('span');
      nm.className = 'agy-hm-model-name';
      nm.style.fontSize = '13px';
      nm.textContent = getHmModelName(resolved.opt) + ' \u00b7 ' + getHmEffortText(resolved.opt);
      info.appendChild(nm);
    }

    var actions = doc.createElement('div');
    actions.className = 'agy-hm-card-actions';
    if (m.id !== 'hybrid' && resolved.isCustom) {
      var rstBtn = doc.createElement('button');
      rstBtn.type = 'button';
      rstBtn.className = 'agy-hm-text-link';
      rstBtn.style.color = 'var(--muted-foreground, #6b7280)';
      rstBtn.textContent = 'Reset';
      rstBtn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        setHmModeOverride(m.id, null);
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      });
      actions.appendChild(rstBtn);
    }

    var chgBtn = doc.createElement('button');
    chgBtn.type = 'button';
    chgBtn.className = 'agy-hm-text-link';
    chgBtn.textContent = m.id === 'hybrid' ? 'Edit route' : 'Change';
    chgBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (m.id === 'hybrid') {
        agyHmState.view = 'hybrid';
      } else {
        agyHmState.pickRole = 'mode:' + m.id;
        agyHmState.pickReturnView = 'modes';
        agyHmState.pickSearchQuery = '';
        agyHmState.view = 'pick';
      }
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
    });
    actions.appendChild(chgBtn);

    mid.appendChild(info);
    mid.appendChild(actions);
    card.appendChild(mid);
    body.appendChild(card);
  });

  shell.appendChild(body);
  panel.appendChild(shell);
  agyHmState.shellEl = shell;
}

function buildHmSlotCard(doc, roleLabel, roleKey, opt, families) {
  var card = doc.createElement('div');
  card.className = 'agy-hm-card';

  var top = doc.createElement('div');
  top.className = 'agy-hm-card-top';
  var lbl = doc.createElement('span');
  lbl.className = 'agy-hm-role-label';
  lbl.textContent = roleLabel;
  var src = doc.createElement('span');
  src.textContent = getHmPoolLabel(opt);
  top.appendChild(lbl);
  top.appendChild(src);

  var mid = doc.createElement('div');
  mid.className = 'agy-hm-card-mid';
  var info = doc.createElement('div');
  info.className = 'agy-hm-model-info';
  info.appendChild(createHmModelIcon(doc, opt, false));
  var name = doc.createElement('span');
  name.className = 'agy-hm-model-name';
  name.textContent = getHmModelName(opt);
  info.appendChild(name);

  var familyKey = opt ? (getHmPool(opt) + ':' + hmBaseKey(opt)) : '';
  var matchedFam = families.find(function (g) { return g.key === familyKey; });
  if (matchedFam && matchedFam.options.length > 1) {
    var effBtn = doc.createElement('button');
    effBtn.type = 'button';
    effBtn.className = 'agy-hm-effort-chip';
    effBtn.textContent = getHmEffortText(opt);
    effBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var idx = matchedFam.options.findIndex(function (x) { return x.value === opt.value; });
      var nextOpt = matchedFam.options[(idx + 1) % matchedFam.options.length];
      agyHmState.draft.dirty = true;
      if (roleKey === 'planner') agyHmState.draft.plannerValue = nextOpt.value;
      else agyHmState.draft.executorValue = nextOpt.value;
      callHmSetModels(agyHmState.draft.plannerValue, agyHmState.draft.executorValue);
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
    });
    mid.appendChild(info);
    mid.appendChild(effBtn);
  } else {
    var effLbl = doc.createElement('span');
    effLbl.className = 'agy-hm-effort-chip';
    effLbl.textContent = getHmEffortText(opt);
    mid.appendChild(info);
    mid.appendChild(effLbl);
  }

  var chg = doc.createElement('button');
  chg.type = 'button';
  chg.className = 'agy-hm-text-link';
  chg.style.alignSelf = 'flex-start';
  chg.style.paddingLeft = '0';
  chg.textContent = 'Change';
  chg.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.pickRole = roleKey;
    agyHmState.pickReturnView = 'hybrid';
    agyHmState.pickSearchQuery = '';
    agyHmState.view = 'pick';
    agyHmState.statusMsg = '';
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });

  card.appendChild(top);
  card.appendChild(mid);
  card.appendChild(chg);
  return card;
}

function buildHybridShell(doc, panel, families, oState) {
  var shell = doc.createElement('div');
  shell.className = 'agy-hm-shell';
  shell.setAttribute('data-agy-hm-root', 'shell');
  shell.setAttribute('data-agy-hm-view', 'hybrid');

  var header = doc.createElement('div');
  header.className = 'agy-hm-header';
  var hLeft = doc.createElement('div');
  hLeft.className = 'agy-hm-header-left';
  var backBtn = doc.createElement('button');
  backBtn.type = 'button';
  backBtn.className = 'agy-hm-icon-btn';
  backBtn.setAttribute('aria-label', 'Back');
  backBtn.innerHTML = createHmBackSvg();
  backBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.view = 'model';
    agyHmState.statusMsg = '';
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });
  var title = doc.createElement('span');
  title.className = 'agy-hm-title';
  title.textContent = 'Hybrid route';
  hLeft.appendChild(backBtn);
  hLeft.appendChild(title);
  header.appendChild(hLeft);
  shell.appendChild(header);

  var body = doc.createElement('div');
  body.className = 'agy-hm-body';

  syncHmDraftFromState(oState);
  var pair = getHmEffectivePair(oState);
  var pOpt = pair.pOpt;
  var eOpt = pair.eOpt;
  var isCloudBlocked = !!(oState.isCloudRemote && ((pOpt && pOpt.isByok) || (eOpt && eOpt.isByok)));

  body.appendChild(buildHmSlotCard(doc, 'PLAN', 'planner', pOpt, families));

  var swapWrap = doc.createElement('div');
  swapWrap.className = 'agy-hm-swap-wrap';
  var swapBtn = doc.createElement('button');
  swapBtn.type = 'button';
  swapBtn.className = 'agy-hm-swap-btn';
  swapBtn.innerHTML = createHmSwapSvg() + '<span>Swap</span>';
  swapBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var prevP = Number(agyHmState.draft.plannerValue || 0);
    var prevE = Number(agyHmState.draft.executorValue || 0);
    var nextP = (prevE === 0 || isHmValidVal(prevE, oState.planners)) ? prevE : prevP;
    var nextE = (prevP === 0 || isHmValidVal(prevP, oState.executors)) ? prevP : prevE;
    agyHmState.draft.dirty = true;
    agyHmState.draft.plannerValue = nextP;
    agyHmState.draft.executorValue = nextE;
    agyHmState.statusMsg = '';
    callHmSetModels(nextP, nextE);
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });
  swapWrap.appendChild(swapBtn);
  body.appendChild(swapWrap);

  body.appendChild(buildHmSlotCard(doc, 'RUN', 'executor', eOpt, families));

  var recipe = doc.createElement('p');
  recipe.className = 'agy-hm-recipe';
  recipe.textContent = getHmRecipe(pOpt, eOpt);
  body.appendChild(recipe);

  var presetsWrap = doc.createElement('div');
  presetsWrap.className = 'agy-hm-presets';
  var activePreset = getHmActivePresetId(pOpt, eOpt);
  [
    { id: 'api-google', label: 'API plans, Google runs' },
    { id: 'google-api', label: 'Google plans, API runs' },
    { id: 'both-google', label: 'Both Google' },
    { id: 'both-api', label: 'Both API key' }
  ].forEach(function (pr) {
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-hm-preset-btn' + (activePreset === pr.id ? ' is-selected' : '');
    btn.textContent = pr.label;
    btn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var resolved = resolveHmPresetPair(pr.id, oState);
      if (!resolved) {
        agyHmState.statusMsg = 'That pairing needs available models in both pools.';
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
        return;
      }
      agyHmState.draft.dirty = true;
      agyHmState.draft.plannerValue = resolved.pv;
      agyHmState.draft.executorValue = resolved.ev;
      agyHmState.statusMsg = '';
      callHmSetModels(resolved.pv, resolved.ev);
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
    });
    presetsWrap.appendChild(btn);
  });
  body.appendChild(presetsWrap);

  if (isCloudBlocked) {
    var cloudNote = doc.createElement('p');
    cloudNote.className = 'agy-hm-status';
    cloudNote.textContent = 'Hybrid Orchestrator using Custom API Key models is unavailable on Cloud Remote.';
    body.appendChild(cloudNote);
  } else if (agyHmState.statusMsg) {
    var stNote = doc.createElement('p');
    stNote.className = 'agy-hm-status';
    stNote.textContent = agyHmState.statusMsg;
    body.appendChild(stNote);
  }

  var useBtn = doc.createElement('button');
  useBtn.type = 'button';
  useBtn.className = 'agy-hm-primary-btn';
  useBtn.disabled = agyHmState.busy || isCloudBlocked;
  useBtn.textContent = agyHmState.busy ? 'Applying...' : 'Use Hybrid';
  useBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var br = getHmBridge();
    if (!br || typeof br.setHybridEnabled !== 'function' || agyHmState.busy || isCloudBlocked) return;
    agyHmState.busy = true;
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
    if (pOpt && eOpt) recordHmRecentHybrid(pOpt, eOpt);
    Promise.resolve(br.setHybridEnabled(true, agyHmState.draft.plannerValue, agyHmState.draft.executorValue))
      .then(function () {
        agyHmState.busy = false;
        agyHmState.statusMsg = '';
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      }, function () {
        agyHmState.busy = false;
        agyHmState.statusMsg = 'Could not enable Hybrid right now.';
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      });
  });
  body.appendChild(useBtn);

  if (oState.hybridEnabled) {
    var offBtn = doc.createElement('button');
    offBtn.type = 'button';
    offBtn.className = 'agy-hm-off-btn';
    offBtn.disabled = agyHmState.busy;
    offBtn.textContent = 'Turn hybrid off';
    offBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var br = getHmBridge();
      if (!br || typeof br.setHybridEnabled !== 'function' || agyHmState.busy) return;
      agyHmState.busy = true;
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
      Promise.resolve(br.setHybridEnabled(false))
        .then(function () {
          agyHmState.busy = false;
          agyHmState.view = 'model';
          agyHmState.statusMsg = '';
          agyHmState.lastRenderSig = '';
          syncHmPanel(doc);
        }, function () {
          agyHmState.busy = false;
          agyHmState.statusMsg = 'Could not turn Hybrid off right now.';
          agyHmState.lastRenderSig = '';
          syncHmPanel(doc);
        });
    });
    body.appendChild(offBtn);
  }

  shell.appendChild(body);
  panel.appendChild(shell);
  agyHmState.shellEl = shell;
}

function renderHmPickListContent(doc, container, role, oState, query) {
  container.innerHTML = '';
  var isModePick = role.indexOf('mode:') === 0;
  var modeId = isModePick ? role.slice(5) : '';
  var isPlanner = role === 'planner';

  var sourceList = isModePick
    ? getHmAllModels(oState)
    : (isPlanner ? oState.planners : oState.executors);
  var groups = groupHmModelsByFamily(sourceList, !!oState.isCloudRemote)
    .filter(function (g) { return matchesHmSearch(g, query); });

  var activeOpt = null;
  if (isModePick) {
    var allFam = groupHmModelsByFamily(sourceList, !!oState.isCloudRemote);
    activeOpt = resolveHmMode(modeId, allFam, oState).opt;
  } else {
    var curVal = isPlanner ? agyHmState.draft.plannerValue : agyHmState.draft.executorValue;
    activeOpt = findHmOpt(curVal, sourceList, isPlanner ? oState.effectivePlanner : oState.effectiveExecutor);
  }

  function appendGroup(title, items) {
    if (!items.length) return;
    var head = doc.createElement('div');
    head.className = 'agy-hm-group-head';
    var lbl = doc.createElement('span');
    lbl.className = 'agy-hm-sec-label';
    lbl.textContent = title;
    head.appendChild(lbl);
    container.appendChild(head);

    var wrap = doc.createElement('div');
    wrap.className = 'agy-hm-group-list';
    items.forEach(function (g) {
      var selectedIdx = g.options.findIndex(function (o) { return isHmSameOpt(o, activeOpt); });
      var isSelected = selectedIdx !== -1;
      var shownOpt = isSelected ? g.options[selectedIdx] : pickFamilyPreferredOpt(g);

      var row = doc.createElement('div');
      row.className = 'agy-hm-row' + (isSelected ? ' is-selected' : '');
      row.setAttribute('role', 'button');
      row.setAttribute('tabindex', '0');

      var left = doc.createElement('div');
      left.className = 'agy-hm-model-info';
      left.appendChild(createHmModelIcon(doc, shownOpt, false));
      var nm = doc.createElement('span');
      nm.className = 'agy-hm-model-name';
      nm.textContent = g.name;
      left.appendChild(nm);

      var right = doc.createElement('div');
      right.className = 'agy-hm-row-right';

      if (g.options.length > 1) {
        var effBtn = doc.createElement('button');
        effBtn.type = 'button';
        effBtn.className = 'agy-hm-effort-chip';
        effBtn.textContent = getHmEffortText(shownOpt);
        effBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          var baseIdx = selectedIdx !== -1 ? selectedIdx : 0;
          var nextOpt = g.options[(baseIdx + 1) % g.options.length];
          if (isModePick) {
            setHmModeOverride(modeId, nextOpt);
          } else if (isPlanner) {
            agyHmState.draft.dirty = true;
            agyHmState.draft.plannerValue = nextOpt.value;
            callHmSetModels(agyHmState.draft.plannerValue, agyHmState.draft.executorValue);
          } else {
            agyHmState.draft.dirty = true;
            agyHmState.draft.executorValue = nextOpt.value;
            callHmSetModels(agyHmState.draft.plannerValue, agyHmState.draft.executorValue);
          }
          renderHmPickListContent(doc, container, role, oState, query);
        });
        right.appendChild(effBtn);
      } else {
        var effLbl = doc.createElement('span');
        effLbl.className = 'agy-hm-effort-chip';
        effLbl.textContent = getHmEffortText(shownOpt);
        right.appendChild(effLbl);
      }

      if (isSelected) {
        var chk = doc.createElement('span');
        chk.className = 'agy-hm-check';
        chk.innerHTML = createHmCheckSvg();
        right.appendChild(chk);
      }

      row.appendChild(left);
      row.appendChild(right);
      row.addEventListener('click', function (ev) {
        ev.stopPropagation();
        var chosen = isSelected ? g.options[selectedIdx] : pickFamilyPreferredOpt(g);
        if (isModePick) {
          setHmModeOverride(modeId, chosen);
          agyHmState.view = 'modes';
        } else {
          agyHmState.draft.dirty = true;
          if (isPlanner) agyHmState.draft.plannerValue = chosen.value;
          else agyHmState.draft.executorValue = chosen.value;
          callHmSetModels(agyHmState.draft.plannerValue, agyHmState.draft.executorValue);
          agyHmState.view = 'hybrid';
        }
        agyHmState.statusMsg = '';
        agyHmState.lastRenderSig = '';
        syncHmPanel(doc);
      });
      wrap.appendChild(row);
    });
    container.appendChild(wrap);
  }

  appendGroup('GOOGLE ACCOUNT', groups.filter(function (g) { return g.pool === 'google'; }));
  appendGroup('CUSTOM API KEY', groups.filter(function (g) { return g.pool === 'api'; }));
  appendGroup('LOCAL', groups.filter(function (g) { return g.pool === 'local'; }));

  if (!groups.length) {
    var empty = doc.createElement('p');
    empty.className = 'agy-hm-empty';
    empty.textContent = query ? ('No models match "' + query + '".') : 'No models are available for this role.';
    container.appendChild(empty);
  }
}

function buildPickShell(doc, panel, oState) {
  var shell = doc.createElement('div');
  shell.className = 'agy-hm-shell';
  shell.setAttribute('data-agy-hm-root', 'shell');
  shell.setAttribute('data-agy-hm-view', 'pick');

  var role = agyHmState.pickRole;
  var titleText = role === 'planner'
    ? 'Choose planner'
    : (role === 'executor'
      ? 'Choose executor'
      : ('Choose ' + role.slice(5).charAt(0).toUpperCase() + role.slice(6) + ' model'));

  var header = doc.createElement('div');
  header.className = 'agy-hm-header';
  var hLeft = doc.createElement('div');
  hLeft.className = 'agy-hm-header-left';
  var backBtn = doc.createElement('button');
  backBtn.type = 'button';
  backBtn.className = 'agy-hm-icon-btn';
  backBtn.setAttribute('aria-label', 'Back');
  backBtn.innerHTML = createHmBackSvg();
  backBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.view = agyHmState.pickReturnView || 'hybrid';
    agyHmState.lastRenderSig = '';
    syncHmPanel(doc);
  });
  var title = doc.createElement('span');
  title.className = 'agy-hm-title';
  title.textContent = titleText;
  hLeft.appendChild(backBtn);
  hLeft.appendChild(title);
  header.appendChild(hLeft);
  shell.appendChild(header);

  var searchWrap = doc.createElement('div');
  searchWrap.className = 'agy-hm-search-wrap';
  var searchBox = doc.createElement('div');
  searchBox.className = 'agy-hm-search-box';
  var sIco = doc.createElement('span');
  sIco.className = 'agy-hm-search-ico';
  sIco.innerHTML = createHmSearchSvg();
  var sInput = doc.createElement('input');
  sInput.type = 'search';
  sInput.className = 'agy-hm-search-input';
  sInput.placeholder = 'Search models...';
  sInput.value = agyHmState.pickSearchQuery;
  sInput.setAttribute('autocomplete', 'off');
  sInput.setAttribute('spellcheck', 'false');

  var sClear = doc.createElement('button');
  sClear.type = 'button';
  sClear.className = 'agy-hm-search-clear';
  sClear.setAttribute('aria-label', 'Clear search');
  sClear.textContent = '\u00d7';
  sClear.style.display = agyHmState.pickSearchQuery ? 'inline-flex' : 'none';

  sInput.addEventListener('input', function () {
    agyHmState.pickSearchQuery = sInput.value || '';
    sClear.style.display = agyHmState.pickSearchQuery ? 'inline-flex' : 'none';
    renderHmPickListContent(doc, listBody, role, getHmBridgeState() || oState, agyHmState.pickSearchQuery);
  });
  sClear.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.pickSearchQuery = '';
    sInput.value = '';
    sClear.style.display = 'none';
    renderHmPickListContent(doc, listBody, role, getHmBridgeState() || oState, '');
  });

  searchBox.appendChild(sIco);
  searchBox.appendChild(sInput);
  searchBox.appendChild(sClear);
  searchWrap.appendChild(searchBox);
  shell.appendChild(searchWrap);

  var listBody = doc.createElement('div');
  listBody.className = 'agy-hm-body';
  shell.appendChild(listBody);

  panel.appendChild(shell);
  agyHmState.shellEl = shell;
  agyHmState.pickSearchInputEl = sInput;
  agyHmState.pickListContainerEl = listBody;

  renderHmPickListContent(doc, listBody, role, oState, agyHmState.pickSearchQuery);
}

function buildRenderSig(oState, families) {
  var overrides = getHmModeOverrides();
  return [
    agyHmState.view,
    agyHmState.pickRole,
    agyHmState.busy ? '1' : '0',
    agyHmState.effortMenuOpen ? '1' : '0',
    agyHmState.statusMsg,
    oState && oState.isOrchestratorSelected ? 'H' : 'S',
    oState && oState.hybridEnabled ? '1' : '0',
    oState ? (oState.selectedModelId || oState.selectedModelValue || oState.selectedModelLabel || '') : '',
    agyHmState.draft.plannerValue,
    agyHmState.draft.executorValue,
    oState ? (oState.plannerValue || 0) : 0,
    oState ? (oState.executorValue || 0) : 0,
    families.map(function (g) { return g.key + ':' + g.options.length; }).join(','),
    JSON.stringify(overrides)
  ].join('|');
}

function syncHmPanel(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return;
  closeUpstreamOrchSubmenu(doc);

  var panel = doc.querySelector(AGY_HM_PANEL_SEL);
  if (!panel) {
    agyHmState.panelPresent = false;
    agyHmState.lastPanel = null;
    resetShellRefs();
    return;
  }

  var oState = getHmBridgeState();
  var allModels = getHmAllModels(oState);

  // Without a live bridge and model list, keep upstream DOM visible (with brand icons).
  if (!oState || !allModels.length) {
    panel.removeAttribute('data-agy-hm-shell');
    var staleShell = findHmChild(panel, 'shell');
    if (staleShell && staleShell.parentNode) staleShell.parentNode.removeChild(staleShell);
    resetShellRefs();
    return;
  }

  var isNewPanel = !agyHmState.panelPresent || agyHmState.lastPanel !== panel;
  if (isNewPanel) {
    agyHmState.panelPresent = true;
    agyHmState.lastPanel = panel;
    agyHmState.view = 'model';
    agyHmState.searchQuery = '';
    agyHmState.pickSearchQuery = '';
    agyHmState.effortMenuOpen = false;
    agyHmState.statusMsg = '';
    agyHmState.draft.initialized = false;
    agyHmState.draft.dirty = false;
    resetShellRefs();
  }

  syncHmDraftFromState(oState);
  var families = groupHmModelsByFamily(allModels, !!oState.isCloudRemote);
  panel.setAttribute('data-agy-hm-shell', '1');

  var existingShell = findHmChild(panel, 'shell');
  var sig = buildRenderSig(oState, families);
  if (existingShell && existingShell === agyHmState.shellEl && sig === agyHmState.lastRenderSig) {
    return;
  }

  // Avoid tearing down the search input while the user is typing in model/pick view.
  if (existingShell && existingShell === agyHmState.shellEl &&
      agyHmState.view === 'model' &&
      existingShell.getAttribute('data-agy-hm-view') === 'model' &&
      agyHmState.modeBarEl && agyHmState.recentEl && agyHmState.listContainerEl && agyHmState.footerEl) {
    agyHmState.lastRenderSig = sig;
    renderHmModeBar(doc, agyHmState.modeBarEl, families, oState);
    renderHmRecentBar(doc, agyHmState.recentEl, families, oState);
    renderHmModelListContent(doc, agyHmState.listContainerEl, families, oState, agyHmState.searchQuery);
    renderHmFooter(doc, agyHmState.footerEl, families, oState);
    return;
  }

  if (existingShell && existingShell === agyHmState.shellEl &&
      agyHmState.view === 'pick' &&
      existingShell.getAttribute('data-agy-hm-view') === 'pick' &&
      agyHmState.pickListContainerEl) {
    agyHmState.lastRenderSig = sig;
    renderHmPickListContent(doc, agyHmState.pickListContainerEl, agyHmState.pickRole, oState, agyHmState.pickSearchQuery);
    return;
  }

  if (existingShell && existingShell === agyHmState.shellEl &&
      agyHmState.view === 'telemetry' &&
      existingShell.getAttribute('data-agy-hm-view') === 'telemetry') {
    agyHmState.lastRenderSig = sig;
    return;
  }

  if (existingShell && existingShell.parentNode) {
    existingShell.parentNode.removeChild(existingShell);
  }
  resetShellRefs();
  agyHmState.lastRenderSig = sig;

  if (agyHmState.view !== 'telemetry' && typeof window !== 'undefined' && window.__agAiTelemetry && typeof window.__agAiTelemetry.closeSheet === 'function') {
    window.__agAiTelemetry.closeSheet();
  }
  if (agyHmState.view === 'telemetry' && typeof window !== 'undefined' && window.__agAiTelemetry && typeof window.__agAiTelemetry.renderSheet === 'function') {
    var telShell = doc.createElement('div');
    telShell.className = 'agy-hm-shell';
    telShell.setAttribute('data-agy-hm-root', 'shell');
    telShell.setAttribute('data-agy-hm-view', 'telemetry');
    panel.appendChild(telShell);
    agyHmState.shellEl = telShell;
    window.__agAiTelemetry.renderSheet(doc, telShell, function () {
      agyHmState.view = 'model';
      agyHmState.lastRenderSig = '';
      syncHmPanel(doc);
    });
  } else if (agyHmState.view === 'modes') {
    buildModesCustomizeShell(doc, panel, families, oState);
  } else if (agyHmState.view === 'hybrid') {
    buildHybridShell(doc, panel, families, oState);
  } else if (agyHmState.view === 'pick') {
    buildPickShell(doc, panel, oState);
  } else {
    buildMainViewShell(doc, panel, families, oState);
  }
}

function scheduleHmSync(doc) {
  if (agyHmState.rafId) return;
  var req = (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function')
    ? window.requestAnimationFrame
    : function (fn) { return setTimeout(fn, 16); };
  agyHmState.rafId = req(function () {
    agyHmState.rafId = 0;
    syncHmPanel(doc);
  });
}

function installHybridModeSheet(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc || !targetDoc.documentElement) return false;

  if (agyHmState.installed || targetDoc.documentElement.dataset.agyHmInstalled === '1') {
    syncHmPanel(targetDoc);
    return true;
  }

  agyHmState.installed = true;
  agyHmState.doc = targetDoc;
  targetDoc.documentElement.dataset.agyHmInstalled = '1';

  hydrateHmPersistentStorage();
  ensureAgyHmStyle(targetDoc);

  targetDoc.addEventListener('click', function (ev) {
    try {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var orchRow = target.closest(AGY_HM_ORCH_SEL);
      if (!orchRow) return;
      ev.preventDefault();
      ev.stopPropagation();
      agyHmState.view = 'hybrid';
      agyHmState.statusMsg = '';
      agyHmState.lastRenderSig = '';
      syncHmPanel(targetDoc);
    } catch (_) {}
  }, true);

  if (typeof window !== 'undefined') {
    window.addEventListener('agy:hybrid-orch-changed', function () {
      agyHmState.lastRenderSig = '';
      scheduleHmSync(targetDoc);
    });
    window.addEventListener('agy:orchestrator-bridge-ready', function () {
      agyHmState.lastRenderSig = '';
      scheduleHmSync(targetDoc);
    });
    window.__agHybridModeSheet = {
      sync: function () { agyHmState.lastRenderSig = ''; syncHmPanel(targetDoc); },
      getMode: function () { return agyHmState.view; },
      setMode: function (m) {
        if (m === 'model' || m === 'modes' || m === 'hybrid' || m === 'pick') {
          agyHmState.view = m;
          agyHmState.lastRenderSig = '';
          syncHmPanel(targetDoc);
        }
      },
      resetModes: function () {
        resetAllHmModeOverrides();
        agyHmState.lastRenderSig = '';
        syncHmPanel(targetDoc);
      }
    };
  }

  var scheduler = (typeof window !== 'undefined') ? window.__agDomScheduler : null;
  if (scheduler && typeof scheduler.subscribe === 'function') {
    scheduler.subscribe('hybrid_mode_sheet', function () {
      scheduleHmSync(targetDoc);
    }, {
      debounceMs: 60,
      maxWaitMs: 240,
      contexts: ['model-picker'],
      runOnStart: false
    });
  } else if (typeof MutationObserver === 'function') {
    agyHmState.observer = new MutationObserver(function (records) {
      var relevant = false;
      for (var i = 0; i < records.length; i++) {
        var rec = records[i];
        var lists = [rec.addedNodes, rec.removedNodes];
        for (var l = 0; l < lists.length && !relevant; l++) {
          var nodes = lists[l];
          if (!nodes) continue;
          for (var j = 0; j < nodes.length; j++) {
            var n = nodes[j];
            if (!n || n.nodeType !== 1) continue;
            if ((typeof n.matches === 'function' && n.matches(AGY_HM_PANEL_SEL)) ||
                (typeof n.querySelector === 'function' && n.querySelector(AGY_HM_PANEL_SEL))) {
              relevant = true;
              break;
            }
          }
        }
        if (relevant) break;
      }
      if (relevant) scheduleHmSync(targetDoc);
    });
    agyHmState.observer.observe(targetDoc.documentElement, {
      childList: true,
      subtree: true
    });
  }

  syncHmPanel(targetDoc);
  return true;
}

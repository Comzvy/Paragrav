/**
 * patches/gemini_ui/telemetry.js - Real-time & 30-day AI Telemetry monitor.
 *
 * Implements the approved hybrid phased design:
 *  - Header entry-point button placed to the left of the quota gauge icon in the
 *    Model sheet with a minimal colored status dot (green=ok, blue=streaming,
 *    amber=degraded/429, red=error).
 *  - Phase 1 (Live Pulse Sheet): Compact in-place view inside the Model sheet
 *    with Hour/Day/Month, Model, Account/API Key filters, status banner, 2x2 KPI
 *    cards, Live Throughput area chart, recent requests, Reset & Export CSV/JSON.
 *  - Phase 2 (Observatory Expanded View): Full-sheet tabbed dashboard combining
 *    Overview, Tokens, Traffic (expandable waterfall cards), Compare (multi-line
 *    model chart + 30-day activity heatmap + account/key matrix), and Status.
 *
 * Invariants:
 *  - Zero relational parent pseudo-selectors in CSS (older Chromium safe).
 *  - Full Light / Dark / System + data-agy-custom-theme parity via CSS variables.
 *  - Inline SVG charts (zero external dependencies).
 *  - Polls only while open, visible, and live (never wastes battery in background).
 */
'use strict';

var AGY_TEL_STYLE_ID = 'agy-tel-style';
var AGY_TEL_MODAL_ID = 'agy-tel-observatory-modal';
var AGY_TEL_POLL_MS = 2500;
var AGY_TEL_HEADER_POLL_MS = 5000;

var AGY_TEL_COLORS = {
  input: '#3185FF',
  output: '#0D9488',
  cache: '#7C3AED',
  amber: '#F59E0B',
  green: '#22C55E',
  red: '#EF4444',
  lines: ['#3185FF', '#7C3AED', '#D97706', '#0D9488', '#EC4899']
};

var agyTelState = {
  range: 'day', // 'hour' | 'day' | 'month'
  model: 'all',
  account: 'all',
  status: 'all',
  livePaused: false,
  obsTab: 'overview', // 'overview' | 'tokens' | 'traffic' | 'compare' | 'status'
  compareMode: 'models', // 'models' | 'accounts'
  expandedReqId: '',
  selectedBarIdx: -1,
  selectedHmDate: '',
  confirmReset: false,
  fetchError: false,
  prevFocusEl: null,
  headerMissCount: 0,
  lastSnap: null,
  lastStatus: 'ok',
  pollTimer: 0,
  headerPollTimer: 0,
  modalOpen: false,
  sheetOpen: false,
  pickerOpen: false,
  pickerBackdropEl: null,
  lastInteractMs: 0,
  lastSheetSig: '',
  lastModalSig: '',
  sheetRefs: null,
  modalRefs: null,
  sheetContainer: null,
  sheetDoc: null,
  onSheetBack: null,
  modalEl: null,
  modalBodyEl: null,
  modalStatusEl: null
};

function getAgyTelBridgeToken() {
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_NATIVE_BRIDGE_TOKEN__ === 'string') {
      return window.__AG_NATIVE_BRIDGE_TOKEN__;
    }
    if (typeof window !== 'undefined' && typeof window.__agNativeBridgeToken === 'string') {
      return window.__agNativeBridgeToken;
    }
  } catch (_) {}
  return '';
}

function emptyAgyTelSnapshot(rng) {
  return {
    ok: true,
    range: rng || 'day',
    generatedAtMs: Date.now(),
    live: { activeStreams: 0, liveTokPerSec: 0, status: 'ok' },
    summary: {
      tokPerSec: 0,
      inputTokens: 0,
      outputTokens: 0,
      cachedTokens: 0,
      totalTokens: 0,
      requestCount: 0,
      okCount: 0,
      errorCount: 0,
      rateLimitCount: 0,
      successRate: 100,
      cacheHitRate: 0,
      avgLatencyMs: 0,
      ttftMs: 0,
      p50Ms: 0,
      p95Ms: 0,
      serviceStatus: 'operational'
    },
    filters: { models: [], accounts: [] },
    series: [],
    heatmap: [],
    recent: [],
    models: [],
    accounts: []
  };
}

function fetchAgyTelSnapshot(overrideQuery, opts) {
  var q = {
    range: (overrideQuery && overrideQuery.range) || agyTelState.range,
    model: (overrideQuery && overrideQuery.model !== undefined) ? overrideQuery.model : agyTelState.model,
    account: (overrideQuery && overrideQuery.account !== undefined) ? overrideQuery.account : agyTelState.account,
    status: (overrideQuery && overrideQuery.status !== undefined) ? overrideQuery.status : agyTelState.status
  };
  if (overrideQuery && overrideQuery.limit !== undefined) {
    q.limit = overrideQuery.limit;
  }
  var silentGlobal = Boolean(opts && opts.silentGlobal);
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.getAiTelemetry === 'function') {
      var raw = window.Android.getAiTelemetry(getAgyTelBridgeToken(), JSON.stringify(q));
      if (raw && typeof raw === 'string') {
        var parsed = JSON.parse(raw);
        if (parsed && parsed.ok) {
          agyTelState.fetchError = false;
          agyTelState.lastStatus = (parsed.live && parsed.live.status) || 'ok';
          if (!silentGlobal) {
            agyTelState.lastSnap = parsed;
          }
          updateAgyTelHeaderDots(typeof document !== 'undefined' ? document : null);
          return parsed;
        }
      }
    }
  } catch (_) {}
  agyTelState.fetchError = true;
  var fallback = agyTelState.lastSnap || emptyAgyTelSnapshot(q.range);
  return fallback;
}

function resetAgyTelHistory() {
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.resetAiTelemetry === 'function') {
      var ok = Boolean(window.Android.resetAiTelemetry(getAgyTelBridgeToken()));
      if (ok) {
        agyTelState.lastSnap = emptyAgyTelSnapshot(agyTelState.range);
        agyTelState.lastStatus = 'ok';
      agyTelState.expandedReqId = '';
      agyTelState.selectedBarIdx = -1;
      agyTelState.selectedHmDate = '';
      agyTelState.fetchError = false;
      updateAgyTelHeaderDots(typeof document !== 'undefined' ? document : null);
        return true;
      }
    }
  } catch (_) {}
  return false;
}

function getAgyTelCss() {
  return [
    /* Entry-point button dot (minimal colored status dot only) */
    '.agy-tel-hdr-btn { position: relative; }',
    '.agy-tel-hdr-dot {',
    '  position: absolute;',
    '  top: 6px;',
    '  right: 5px;',
    '  width: 7px;',
    '  height: 7px;',
    '  border-radius: 9999px;',
    '  background: #22C55E;',
    '  border: 1.5px solid var(--background, var(--card, #ffffff));',
    '  box-sizing: content-box;',
    '  pointer-events: none;',
    '}',
    '.agy-tel-hdr-dot.is-streaming {',
    '  background: #3185FF;',
    '  animation: agyTelPulse 1.3s ease-in-out infinite;',
    '}',
    '.agy-tel-hdr-dot.is-degraded { background: #F59E0B; }',
    '.agy-tel-hdr-dot.is-error { background: #EF4444; }',
    '@keyframes agyTelPulse {',
    '  0%, 100% { transform: scale(1); opacity: 1; }',
    '  50% { transform: scale(1.32); opacity: 0.65; }',
    '}',
    /* Shared Telemetry Layout */
    '.agy-tel-root {',
    '  display: flex;',
    '  flex-direction: column;',
    '  min-height: 0;',
    '  flex: 1 1 auto;',
    '  overflow: hidden;',
    '  box-sizing: border-box;',
    '  color: var(--foreground, #111827);',
    '  font-family: inherit;',
    '}',
    '.agy-tel-scroll {',
    '  flex: 1 1 auto;',
    '  min-height: 0;',
    '  overflow-y: auto;',
    '  overscroll-behavior-y: contain;',
    '  touch-action: pan-y;',
    '  -webkit-overflow-scrolling: touch;',
    '  padding: 0 12px 12px 12px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 10px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-hdr {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 6px;',
    '  padding: 6px 10px 6px 8px;',
    '  flex: 0 0 auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-hdr-l, .agy-tel-hdr-r {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 4px;',
    '  min-width: 0;',
    '}',
    '.agy-tel-title {',
    '  font-size: 16px;',
    '  font-weight: 600;',
    '  color: var(--foreground, #111827);',
    '  white-space: nowrap;',
    '}',
    '.agy-tel-live-pill {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 5px;',
    '  padding: 4px 9px;',
    '  border-radius: 9999px;',
    '  border: 1px solid color-mix(in srgb, #22C55E 32%, transparent);',
    '  background: color-mix(in srgb, #22C55E 12%, transparent);',
    '  color: #16A34A;',
    '  font-size: 11px;',
    '  font-weight: 700;',
    '  letter-spacing: 0.03em;',
    '  cursor: pointer;',
    '  white-space: nowrap;',
    '}',
    '.agy-tel-live-pill.is-paused {',
    '  border-color: var(--border, rgba(128,128,128,0.28));',
    '  background: var(--secondary, rgba(128,128,128,0.12));',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-tel-live-dot {',
    '  width: 6px;',
    '  height: 6px;',
    '  border-radius: 9999px;',
    '  background: currentColor;',
    '}',
    '.agy-tel-live-pill:not(.is-paused) .agy-tel-live-dot {',
    '  animation: agyTelPulse 1.4s ease-in-out infinite;',
    '}',
    /* Filters */
    '.agy-tel-filters {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  flex-wrap: nowrap;',
    '  overflow-x: auto;',
    '  overscroll-behavior-x: contain;',
    '  touch-action: pan-x;',
    '  -webkit-overflow-scrolling: touch;',
    '  padding: 2px 12px 6px 12px;',
    '  flex: 0 0 auto;',
    '  scrollbar-width: none;',
    '}',
    '.agy-tel-filters::-webkit-scrollbar { display: none; }',
    '.agy-tel-seg {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  border-radius: 9999px;',
    '  padding: 2px;',
    '  background: var(--card, transparent);',
    '  flex: 0 0 auto;',
    '}',
    '.agy-tel-seg-btn {',
    '  appearance: none;',
    '  border: 0;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  padding: 4px 10px;',
    '  border-radius: 9999px;',
    '  cursor: pointer;',
    '  white-space: nowrap;',
    '}',
    '.agy-tel-seg-btn.is-active {',
    '  background: color-mix(in srgb, var(--primary, #3185FF) 14%, transparent);',
    '  color: var(--primary, #0B57D0);',
    '  font-weight: 600;',
    '}',
    '.agy-tel-filter-btn {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 5px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  border-radius: 9999px;',
    '  background: var(--card, transparent);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  padding: 5px 10px;',
    '  max-width: 170px;',
    '  flex: 0 0 auto;',
    '  outline: none;',
    '  cursor: pointer;',
    '  white-space: nowrap;',
    '  pointer-events: auto;',
    '}',
    '.agy-tel-filter-btn.is-active {',
    '  border-color: color-mix(in srgb, var(--primary, #3185FF) 42%, transparent);',
    '  background: color-mix(in srgb, var(--primary, #3185FF) 12%, transparent);',
    '  color: var(--primary, #0B57D0);',
    '  font-weight: 600;',
    '}',
    '.agy-tel-filter-btn-lbl {',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '  white-space: nowrap;',
    '  max-width: 132px;',
    '}',
    '.agy-tel-filter-chev { flex: 0 0 auto; opacity: 0.7; }',
    /* Custom In-DOM Filter Picker (safe in Android WebView & Radix modals) */
    '.agy-tel-picker-backdrop {',
    '  position: fixed;',
    '  inset: 0;',
    '  z-index: 2147482100;',
    '  background: rgba(0, 0, 0, 0.42);',
    '  display: flex;',
    '  flex-direction: column;',
    '  justify-content: flex-end;',
    '  pointer-events: auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-picker-sheet {',
    '  background: var(--card, #FFFFFF);',
    '  color: var(--foreground, #111827);',
    '  border-top: 1px solid var(--border, rgba(128,128,128,0.22));',
    '  border-radius: 20px 20px 0 0;',
    '  padding: 12px 12px calc(14px + env(safe-area-inset-bottom, 0px)) 12px;',
    '  max-height: 62vh;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 8px;',
    '  pointer-events: auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-picker-hdr {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  padding: 2px 4px 4px 4px;',
    '  flex: 0 0 auto;',
    '}',
    '.agy-tel-picker-title { font-size: 14px; font-weight: 700; color: var(--foreground, #111827); }',
    '.agy-tel-picker-list {',
    '  overflow-y: auto;',
    '  overscroll-behavior-y: contain;',
    '  -webkit-overflow-scrolling: touch;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 4px;',
    '  min-height: 0;',
    '}',
    '.agy-tel-picker-opt {',
    '  appearance: none;',
    '  width: 100%;',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  padding: 10px 12px;',
    '  border-radius: 12px;',
    '  border: 1px solid transparent;',
    '  background: transparent;',
    '  color: var(--foreground, #111827);',
    '  font-size: 13px;',
    '  font-weight: 500;',
    '  text-align: left;',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-picker-opt.is-selected {',
    '  background: color-mix(in srgb, var(--primary, #3185FF) 12%, transparent);',
    '  border-color: color-mix(in srgb, var(--primary, #3185FF) 30%, transparent);',
    '  color: var(--primary, #0B57D0);',
    '  font-weight: 600;',
    '}',
    '.agy-tel-picker-opt-main { display: flex; align-items: center; gap: 6px; min-width: 0; overflow: hidden; }',
    '.agy-tel-picker-opt-txt { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }',
    '.agy-tel-picker-sec {',
    '  font-size: 10px;',
    '  font-weight: 700;',
    '  letter-spacing: 0.05em;',
    '  text-transform: uppercase;',
    '  color: var(--muted-foreground, #6b7280);',
    '  padding: 8px 6px 2px 6px;',
    '}',
    /* Status Banner */
    '.agy-tel-banner {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '  padding: 8px 12px;',
    '  border-radius: 12px;',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  background: color-mix(in srgb, #22C55E 12%, transparent);',
    '  color: #15803D;',
    '  border: 1px solid color-mix(in srgb, #22C55E 24%, transparent);',
    '}',
    '.agy-tel-banner.is-degraded {',
    '  background: color-mix(in srgb, #F59E0B 14%, transparent);',
    '  color: #B45309;',
    '  border-color: color-mix(in srgb, #F59E0B 28%, transparent);',
    '}',
    '.agy-tel-banner.is-error {',
    '  background: color-mix(in srgb, #EF4444 13%, transparent);',
    '  color: #B91C1C;',
    '  border-color: color-mix(in srgb, #EF4444 26%, transparent);',
    '}',
    '.dark .agy-tel-banner, .theme-dark .agy-tel-banner { color: #86EFAC; }',
    '.dark .agy-tel-banner.is-degraded, .theme-dark .agy-tel-banner.is-degraded { color: #FCD34D; }',
    '.dark .agy-tel-banner.is-error, .theme-dark .agy-tel-banner.is-error { color: #FCA5A5; }',
    '.agy-tel-bdot { width: 8px; height: 8px; border-radius: 9999px; background: currentColor; flex: 0 0 8px; }',
    /* KPI Grid */
    '.agy-tel-kpi-grid {',
    '  display: grid;',
    '  grid-template-columns: repeat(2, minmax(0, 1fr));',
    '  gap: 8px;',
    '}',
    '.agy-tel-kpi-grid-3 {',
    '  display: grid;',
    '  grid-template-columns: repeat(3, minmax(0, 1fr));',
    '  gap: 8px;',
    '}',
    '.agy-tel-kpi {',
    '  background: var(--secondary, #F1F3F7);',
    '  border: 1px solid var(--border, rgba(128,128,128,0.12));',
    '  border-radius: 14px;',
    '  padding: 10px 11px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 3px;',
    '  min-width: 0;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-kpi-lbl {',
    '  font-size: 11px;',
    '  font-weight: 500;',
    '  color: var(--muted-foreground, #6b7280);',
    '  white-space: nowrap;',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '}',
    '.agy-tel-kpi-val {',
    '  font-size: 20px;',
    '  font-weight: 700;',
    '  line-height: 1.15;',
    '  color: var(--foreground, #111827);',
    '  font-variant-numeric: tabular-nums;',
    '}',
    '.agy-tel-kpi-unit { font-size: 11px; font-weight: 500; color: var(--muted-foreground, #6b7280); margin-left: 3px; }',
    '.agy-tel-kpi-sub {',
    '  font-size: 11px;',
    '  color: var(--muted-foreground, #6b7280);',
    '  white-space: nowrap;',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '}',
    '.agy-tel-tok-meta {',
    '  display: flex;',
    '  flex-wrap: wrap;',
    '  align-items: center;',
    '  gap: 2px 6px;',
    '  font-size: 11px;',
    '  line-height: 1.35;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-variant-numeric: tabular-nums;',
    '}',
    '.agy-tel-tok-item {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 3px;',
    '  white-space: nowrap;',
    '}',
    '.agy-tel-tok-dot {',
    '  width: 6px;',
    '  height: 6px;',
    '  border-radius: 9999px;',
    '  flex: 0 0 6px;',
    '}',
    /* Stacked token bar */
    '.agy-tel-stack-bar {',
    '  display: flex;',
    '  width: 100%;',
    '  height: 6px;',
    '  border-radius: 9999px;',
    '  overflow: hidden;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 16%, transparent);',
    '  margin-top: 3px;',
    '  gap: 1px;',
    '}',
    '.agy-tel-stack-in { background: #3185FF; height: 100%; }',
    '.agy-tel-stack-out { background: #0D9488; height: 100%; }',
    '.agy-tel-stack-ca { background: #7C3AED; height: 100%; }',
    /* Cards */
    '.agy-tel-card {',
    '  background: var(--card, #FFFFFF);',
    '  border: 1px solid var(--border, rgba(128,128,128,0.18));',
    '  border-radius: 16px;',
    '  padding: 11px 12px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 8px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-card-hdr {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '}',
    '.agy-tel-card-title { font-size: 13px; font-weight: 600; color: var(--foreground, #111827); }',
    '.agy-tel-legend {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '  flex-wrap: wrap;',
    '  font-size: 11px;',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-tel-leg-item { display: inline-flex; align-items: center; gap: 4px; }',
    '.agy-tel-leg-dot { width: 7px; height: 7px; border-radius: 9999px; display: inline-block; }',
    '.agy-tel-tooltip {',
    '  font-size: 11px;',
    '  font-weight: 600;',
    '  padding: 3px 8px;',
    '  border-radius: 8px;',
    '  background: color-mix(in srgb, var(--primary, #3185FF) 12%, transparent);',
    '  color: var(--primary, #0B57D0);',
    '  white-space: nowrap;',
    '}',
    '.agy-tel-svg { width: 100%; display: block; overflow: visible; }',
    /* Activity Rows */
    '.agy-tel-sec-lbl {',
    '  font-size: 11px;',
    '  font-weight: 700;',
    '  letter-spacing: 0.05em;',
    '  text-transform: uppercase;',
    '  color: var(--muted-foreground, #6b7280);',
    '  padding: 2px 2px 0 2px;',
    '}',
    '.agy-tel-row {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  padding: 8px 10px;',
    '  border-radius: 12px;',
    '  background: var(--secondary, #F1F3F7);',
    '  border: 1px solid var(--border, rgba(128,128,128,0.12));',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-row-l { min-width: 0; display: flex; flex-direction: column; gap: 2px; flex: 1 1 auto; }',
    '.agy-tel-row-name {',
    '  font-size: 13px;',
    '  font-weight: 600;',
    '  color: var(--foreground, #111827);',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  flex-wrap: wrap;',
    '}',
    '.agy-tel-row-r { text-align: right; flex: 0 0 auto; font-size: 11px; color: var(--muted-foreground, #6b7280); font-variant-numeric: tabular-nums; }',
    '.agy-tel-row-r strong { display: block; font-size: 12px; color: var(--foreground, #111827); }',
    '.agy-tel-badge {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 3px;',
    '  padding: 1px 6px;',
    '  border-radius: 9999px;',
    '  font-size: 10px;',
    '  font-weight: 700;',
    '  background: color-mix(in srgb, #22C55E 15%, transparent);',
    '  color: #15803D;',
    '}',
    '.agy-tel-badge.is-rl { background: color-mix(in srgb, #F59E0B 18%, transparent); color: #B45309; }',
    '.agy-tel-badge.is-err { background: color-mix(in srgb, #EF4444 16%, transparent); color: #B91C1C; }',
    '.agy-tel-badge.is-pool { background: color-mix(in srgb, var(--muted-foreground, #6b7280) 14%, transparent); color: var(--muted-foreground, #6b7280); font-weight: 600; }',
    '.dark .agy-tel-badge, .theme-dark .agy-tel-badge { color: #86EFAC; }',
    '.dark .agy-tel-badge.is-rl, .theme-dark .agy-tel-badge.is-rl { color: #FCD34D; }',
    '.dark .agy-tel-badge.is-err, .theme-dark .agy-tel-badge.is-err { color: #FCA5A5; }',
    /* Footer */
    '.agy-tel-footer {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 6px;',
    '  padding: 8px 12px;',
    '  border-top: 1px solid var(--border, rgba(128,128,128,0.16));',
    '  flex: 0 0 auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-btn-row { display: flex; align-items: center; gap: 6px; }',
    '.agy-tel-pill-btn {',
    '  appearance: none;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  background: var(--card, transparent);',
    '  color: var(--foreground, #111827);',
    '  border-radius: 9999px;',
    '  padding: 5px 11px;',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  cursor: pointer;',
    '  white-space: nowrap;',
    '}',
    '.agy-tel-pill-btn.is-primary {',
    '  border-color: color-mix(in srgb, var(--primary, #3185FF) 35%, transparent);',
    '  background: color-mix(in srgb, var(--primary, #3185FF) 12%, transparent);',
    '  color: var(--primary, #0B57D0);',
    '}',
    '.agy-tel-pill-btn.is-danger {',
    '  border-color: color-mix(in srgb, #EF4444 40%, transparent);',
    '  background: color-mix(in srgb, #EF4444 12%, transparent);',
    '  color: #DC2626;',
    '}',
    /* Observatory Full-Screen Modal */
    '.agy-tel-modal-backdrop {',
    '  position: fixed;',
    '  inset: 0;',
    '  z-index: 2147482000;',
    '  background: var(--background, #FBF9F7);',
    '  color: var(--foreground, #111827);',
    '  display: flex;',
    '  flex-direction: column;',
    '  padding-top: env(safe-area-inset-top, 0px);',
    '  padding-bottom: env(safe-area-inset-bottom, 0px);',
    '  pointer-events: auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-tabs {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 2px;',
    '  padding: 0 8px;',
    '  border-bottom: 1px solid var(--border, rgba(128,128,128,0.18));',
    '  overflow-x: auto;',
    '  flex: 0 0 auto;',
    '  scrollbar-width: none;',
    '}',
    '.agy-tel-tabs::-webkit-scrollbar { display: none; }',
    '.agy-tel-tab {',
    '  appearance: none;',
    '  border: 0;',
    '  border-bottom: 2px solid transparent;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 13px;',
    '  font-weight: 500;',
    '  padding: 9px 12px;',
    '  cursor: pointer;',
    '  white-space: nowrap;',
    '  flex: 0 0 auto;',
    '}',
    '.agy-tel-tab.is-active {',
    '  color: var(--primary, #3185FF);',
    '  border-bottom-color: var(--primary, #3185FF);',
    '  font-weight: 600;',
    '}',
    /* Latency percentile bars */
    '.agy-tel-pct-row {',
    '  display: grid;',
    '  grid-template-columns: 44px minmax(0, 1fr) 54px;',
    '  align-items: center;',
    '  gap: 8px;',
    '  font-size: 12px;',
    '  font-variant-numeric: tabular-nums;',
    '}',
    '.agy-tel-pct-track {',
    '  height: 7px;',
    '  border-radius: 9999px;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 16%, transparent);',
    '  overflow: hidden;',
    '}',
    '.agy-tel-pct-fill { height: 100%; border-radius: 9999px; }',
    /* Traffic expandable cards & waterfall */
    '.agy-tel-req-card {',
    '  background: var(--card, #FFFFFF);',
    '  border: 1px solid var(--border, rgba(128,128,128,0.18));',
    '  border-radius: 14px;',
    '  padding: 10px 12px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 6px;',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '}',
    '.agy-tel-req-card.is-expanded { border-left: 3px solid var(--primary, #3185FF); }',
    '.agy-tel-req-card.is-rl { border-color: color-mix(in srgb, #F59E0B 45%, transparent); }',
    '.agy-tel-req-card.is-err { border-color: color-mix(in srgb, #EF4444 45%, transparent); }',
    '.agy-tel-wf-bar {',
    '  display: flex;',
    '  height: 8px;',
    '  border-radius: 9999px;',
    '  overflow: hidden;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 14%, transparent);',
    '  gap: 1px;',
    '}',
    '.agy-tel-err-box {',
    '  font-size: 11px;',
    '  padding: 6px 8px;',
    '  border-radius: 8px;',
    '  background: color-mix(in srgb, #EF4444 9%, transparent);',
    '  color: #DC2626;',
    '  word-break: break-word;',
    '}',
    /* Heatmap */
    '.agy-tel-heatmap {',
    '  display: grid;',
    '  grid-template-columns: repeat(15, minmax(0, 1fr));',
    '  gap: 4px;',
    '}',
    '.agy-tel-hm-cell {',
    '  aspect-ratio: 1 / 1;',
    '  border-radius: 4px;',
    '  border: 1px solid transparent;',
    '  padding: 0;',
    '  appearance: none;',
    '  cursor: pointer;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 13%, transparent);',
    '}',
    '.agy-tel-hm-cell.is-selected {',
    '  border-color: var(--primary, #3185FF);',
    '  box-shadow: 0 0 0 1px var(--primary, #3185FF);',
    '}',
    '.dark .agy-tel-live-pill, .theme-dark .agy-tel-live-pill { color: #86EFAC; }',
    '.dark .agy-tel-err-box, .theme-dark .agy-tel-err-box { color: #FCA5A5; }',
    '.dark .agy-tel-pill-btn.is-danger, .theme-dark .agy-tel-pill-btn.is-danger { color: #FCA5A5; }',
    '.agy-tel-hm-cell.lvl-1 { background: color-mix(in srgb, #3185FF 25%, transparent); }',
    '.agy-tel-hm-cell.lvl-2 { background: color-mix(in srgb, #3185FF 50%, transparent); }',
    '.agy-tel-hm-cell.lvl-3 { background: color-mix(in srgb, #3185FF 76%, transparent); }',
    '.agy-tel-hm-cell.lvl-4 { background: #3185FF; }',
    /* Empty state */
    '.agy-tel-empty {',
    '  padding: 24px 16px;',
    '  text-align: center;',
    '  border-radius: 14px;',
    '  background: var(--secondary, #F1F3F7);',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 12px;',
    '  line-height: 1.45;',
    '}',
    '.agy-tel-empty strong { display: block; font-size: 14px; color: var(--foreground, #111827); margin-bottom: 4px; }'
  ].join('\n');
}

function ensureAgyTelStyles(doc) {
  if (!doc || !doc.head) return;
  if (doc.getElementById(AGY_TEL_STYLE_ID)) return;
  var style = doc.createElement('style');
  style.id = AGY_TEL_STYLE_ID;
  style.textContent = getAgyTelCss();
  doc.head.appendChild(style);
}

function fmtTelNum(n) {
  var v = Number(n || 0);
  if (v >= 1000000) return (v / 1000000).toFixed(2).replace(/\.00$/, '') + 'M';
  if (v >= 1000) return (v / 1000).toFixed(v >= 10000 ? 0 : 1).replace(/\.0$/, '') + 'K';
  return String(Math.round(v));
}

function fmtTelLat(ms) {
  var v = Number(ms || 0);
  if (v >= 1000) return (v / 1000).toFixed(2).replace(/0$/, '') + 's';
  return Math.round(v) + 'ms';
}

function fmtTelRelTime(tsMs) {
  var diff = Math.max(0, Date.now() - Number(tsMs || 0));
  var sec = Math.floor(diff / 1000);
  if (sec < 5) return 'just now';
  if (sec < 60) return sec + 's ago';
  var min = Math.floor(sec / 60);
  if (min < 60) return min + 'm ago';
  var hr = Math.floor(min / 60);
  if (hr < 24) return hr + 'h ago';
  return Math.floor(hr / 24) + 'd ago';
}

function telActivitySvg() {
  return '<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M22 12h-4l-3 7-4-14-3 7H2"/></svg>';
}

function telExpandSvg() {
  return '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7"/></svg>';
}

function telBackSvg() {
  return '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 18l-6-6 6-6"/></svg>';
}

function telRefreshSvg() {
  return '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>';
}

function telCloseSvg() {
  return '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M18 6L6 18M6 6l12 12"/></svg>';
}

function updateAgyTelHeaderDots(doc) {
  if (!doc) return;
  var dots = doc.querySelectorAll('.agy-tel-hdr-dot');
  var st = agyTelState.lastStatus || 'ok';
  for (var i = 0; i < dots.length; i++) {
    dots[i].className = 'agy-tel-hdr-dot' + (st === 'streaming' ? ' is-streaming' : (st === 'degraded' ? ' is-degraded' : (st === 'error' ? ' is-error' : '')));
  }
}

function createAgyTelHeaderButton(doc, onClick) {
  ensureAgyTelStyles(doc);
  var btn = doc.createElement('button');
  btn.type = 'button';
  btn.className = 'agy-hm-icon-btn agy-tel-hdr-btn';
  btn.setAttribute('aria-label', 'AI Telemetry');
  btn.setAttribute('title', 'AI Telemetry');
  btn.innerHTML = telActivitySvg();
  var dot = doc.createElement('span');
  var st = agyTelState.lastStatus || 'ok';
  dot.className = 'agy-tel-hdr-dot' + (st === 'streaming' ? ' is-streaming' : (st === 'degraded' ? ' is-degraded' : (st === 'error' ? ' is-error' : '')));
  btn.appendChild(dot);
  btn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    if (typeof onClick === 'function') onClick(ev);
  });
  startAgyTelHeaderPoll(doc);
  return btn;
}

function stopAgyTelHeaderPoll() {
  if (agyTelState.headerPollTimer) {
    clearInterval(agyTelState.headerPollTimer);
    agyTelState.headerPollTimer = 0;
  }
  agyTelState.headerMissCount = 0;
}

function startAgyTelHeaderPoll(doc) {
  if (agyTelState.headerPollTimer) return;
  agyTelState.headerMissCount = 0;
  agyTelState.headerPollTimer = setInterval(function () {
    try {
      if (!doc || doc.visibilityState === 'hidden') return;
      if (agyTelState.sheetOpen || agyTelState.modalOpen || agyTelState.pickerOpen) return;
      if (!doc.querySelector('.agy-tel-hdr-dot')) {
        agyTelState.headerMissCount += 1;
        if (agyTelState.headerMissCount >= 3) {
          stopAgyTelHeaderPoll();
        }
        return;
      }
      agyTelState.headerMissCount = 0;
      fetchAgyTelSnapshot({ range: 'day', model: 'all', account: 'all', status: 'all' }, { silentGlobal: true });
    } catch (_) {}
  }, AGY_TEL_HEADER_POLL_MS);
}

function markTelInteraction() {
  agyTelState.lastInteractMs = Date.now();
}

function isTelUserInteracting() {
  if (agyTelState.pickerOpen) return true;
  return (Date.now() - agyTelState.lastInteractMs) < 1400;
}

function bindTelScrollGuard(el) {
  if (!el || el.__agyTelBound) return;
  el.__agyTelBound = true;
  ['touchstart', 'touchmove', 'touchend', 'scroll', 'wheel', 'pointerdown'].forEach(function (evName) {
    try {
      el.addEventListener(evName, markTelInteraction, { passive: true });
    } catch (_) {
      el.addEventListener(evName, markTelInteraction, false);
    }
  });
}

function stopTelBubbleOutside(el) {
  if (!el || el.__agyTelStopBound) return;
  el.__agyTelStopBound = true;
  ['pointerdown', 'mousedown', 'touchstart', 'click'].forEach(function (evName) {
    el.addEventListener(evName, function (ev) {
      ev.stopPropagation();
    }, false);
  });
}

function buildTelSnapSig(snap, extra) {
  var sum = (snap && snap.summary) || {};
  var live = (snap && snap.live) || {};
  var rec = (snap && snap.recent) || [];
  var flt = (snap && snap.filters) || {};
  var firstId = rec.length ? (rec[0].id || rec[0].tsMs || '') : '';
  return [
    extra || '',
    agyTelState.range,
    agyTelState.model,
    agyTelState.account,
    agyTelState.status,
    agyTelState.livePaused ? 'P' : 'L',
    agyTelState.obsTab,
    agyTelState.compareMode,
    agyTelState.expandedReqId,
    agyTelState.selectedBarIdx,
    agyTelState.confirmReset ? 'R' : '-',
    live.status || '',
    live.activeStreams || 0,
    live.liveTokPerSec || 0,
    sum.requestCount || 0,
    sum.totalTokens || 0,
    sum.inputTokens || 0,
    sum.outputTokens || 0,
    sum.cachedTokens || 0,
    sum.tokPerSec || 0,
    sum.avgLatencyMs || 0,
    sum.ttftMs || 0,
    sum.p50Ms || 0,
    sum.p95Ms || 0,
    sum.cacheHitRate || 0,
    sum.successRate || 0,
    sum.errorCount || 0,
    sum.rateLimitCount || 0,
    sum.serviceStatus || '',
    (snap.models || []).length,
    (snap.accounts || []).length,
    rec.length,
    firstId,
    (flt.models || []).length,
    (flt.accounts || []).length,
    agyTelState.fetchError ? 'E' : 'N',
    agyTelState.selectedHmDate || ''
  ].join('|');
}

function fmtTelSlotLabel(pt, range) {
  if (pt && Number(pt.tsMs || 0) > 0) {
    var d = new Date(Number(pt.tsMs));
    if (!isNaN(d.getTime())) {
      var mm = String(d.getMinutes()).padStart(2, '0');
      var hh = String(d.getHours()).padStart(2, '0');
      var mo = String(d.getMonth() + 1).padStart(2, '0');
      var dd = String(d.getDate()).padStart(2, '0');
      if (range === 'hour') return hh + ':' + mm;
      if (range === 'month') return mo + '/' + dd;
      return hh + ':00';
    }
  }
  return (pt && pt.label) ? String(pt.label) : '';
}

function makeStackedBar(doc, inTok, outTok, caTok) {
  var bar = doc.createElement('div');
  bar.className = 'agy-tel-stack-bar';
  var tot = Math.max(1, Number(inTok || 0) + Number(outTok || 0) + Number(caTok || 0));
  if (inTok > 0) {
    var dIn = doc.createElement('div');
    dIn.className = 'agy-tel-stack-in';
    dIn.style.width = ((inTok / tot) * 100).toFixed(1) + '%';
    bar.appendChild(dIn);
  }
  if (outTok > 0) {
    var dOut = doc.createElement('div');
    dOut.className = 'agy-tel-stack-out';
    dOut.style.width = ((outTok / tot) * 100).toFixed(1) + '%';
    bar.appendChild(dOut);
  }
  if (caTok > 0) {
    var dCa = doc.createElement('div');
    dCa.className = 'agy-tel-stack-ca';
    dCa.style.width = ((caTok / tot) * 100).toFixed(1) + '%';
    bar.appendChild(dCa);
  }
  return bar;
}

function makeSparklineSvg(doc, series, height) {
  var h = height || 26;
  var w = 120;
  var vals = (series || []).map(function (p) { return Number(p.tokPerSec || 0); });
  var maxV = Math.max(10, Math.max.apply(null, vals.length ? vals : [0]));
  var pts = [];
  if (vals.length < 2) {
    pts = [[0, h - 4], [w, h - 4]];
  } else {
    for (var i = 0; i < vals.length; i++) {
      var x = (i / (vals.length - 1)) * w;
      var y = h - 3 - ((vals[i] / maxV) * (h - 6));
      pts.push([x, y]);
    }
  }
  var d = pts.map(function (p, idx) { return (idx === 0 ? 'M' : 'L') + p[0].toFixed(1) + ',' + p[1].toFixed(1); }).join(' ');
  var wrap = doc.createElement('div');
  wrap.innerHTML = '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" preserveAspectRatio="none" style="height:' + h + 'px"><path d="' + d + '" fill="none" stroke="#3185FF" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  return wrap.firstChild;
}

function makeAreaChartCard(doc, title, series, range) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  hdr.appendChild(t);
  var peak = 0;
  (series || []).forEach(function (p) { if (p.tokPerSec > peak) peak = p.tokPerSec; });
  var pkLbl = doc.createElement('span');
  pkLbl.className = 'agy-tel-kpi-sub';
  pkLbl.textContent = peak > 0 ? ('Peak ' + peak.toFixed(1) + ' tok/s') : 'Waiting for data';
  hdr.appendChild(pkLbl);
  card.appendChild(hdr);

  var w = 320;
  var h = 112;
  var padB = 18;
  var plotH = h - padB - 8;
  var vals = (series || []).map(function (p) { return Number(p.tokPerSec || 0); });
  var maxV = Math.max(10, Math.ceil(peak * 1.2));
  var pts = [];
  if (vals.length >= 2) {
    for (var i = 0; i < vals.length; i++) {
      var x = (i / (vals.length - 1)) * w;
      var y = 6 + plotH - ((vals[i] / maxV) * plotH);
      pts.push([x, y]);
    }
  } else {
    pts = [[0, plotH + 6], [w, plotH + 6]];
  }
  var lineD = pts.map(function (p, idx) { return (idx === 0 ? 'M' : 'L') + p[0].toFixed(1) + ',' + p[1].toFixed(1); }).join(' ');
  var areaD = lineD + ' L' + w + ',' + (plotH + 6) + ' L0,' + (plotH + 6) + ' Z';
  var tickHtml = '';
  if (series && series.length >= 2) {
    var picks = [0, Math.floor((series.length - 1) / 3), Math.floor(((series.length - 1) * 2) / 3), series.length - 1];
    picks.forEach(function (idx) {
      var px = (idx / (series.length - 1)) * w;
      var anchor = idx === 0 ? 'start' : (idx === series.length - 1 ? 'end' : 'middle');
      tickHtml += '<text x="' + px.toFixed(1) + '" y="' + (h - 3) + '" text-anchor="' + anchor + '" fill="currentColor" opacity="0.55" font-size="9">' + escapeTelHtml(fmtTelSlotLabel(series[idx], range || agyTelState.range)) + '</text>';
    });
  }
  var svgWrap = doc.createElement('div');
  svgWrap.innerHTML =
    '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" style="height:112px">' +
    '<defs><linearGradient id="agyTelGrad" x1="0" y1="0" x2="0" y2="1">' +
    '<stop offset="0%" stop-color="#3185FF" stop-opacity="0.30"/>' +
    '<stop offset="100%" stop-color="#3185FF" stop-opacity="0.01"/>' +
    '</linearGradient></defs>' +
    '<line x1="0" y1="6" x2="' + w + '" y2="6" stroke="currentColor" opacity="0.09" stroke-dasharray="3,3"/>' +
    '<line x1="0" y1="' + (6 + plotH / 2).toFixed(1) + '" x2="' + w + '" y2="' + (6 + plotH / 2).toFixed(1) + '" stroke="currentColor" opacity="0.09" stroke-dasharray="3,3"/>' +
    '<line x1="0" y1="' + (6 + plotH).toFixed(1) + '" x2="' + w + '" y2="' + (6 + plotH).toFixed(1) + '" stroke="currentColor" opacity="0.14"/>' +
    '<path d="' + areaD + '" fill="url(#agyTelGrad)"/>' +
    '<path d="' + lineD + '" fill="none" stroke="#3185FF" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>' +
    tickHtml +
    '</svg>';
  card.appendChild(svgWrap.firstChild);
  return card;
}

function makeStackedBarChartCard(doc, title, series, rerenderFn) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  hdr.appendChild(t);

  var selIdx = agyTelState.selectedBarIdx;
  if (selIdx >= 0 && series && series[selIdx]) {
    var sb = series[selIdx];
    var tip = doc.createElement('span');
    tip.className = 'agy-tel-tooltip';
    tip.textContent = fmtTelSlotLabel(sb, agyTelState.range) + ' · ' + fmtTelNum(Number(sb.inputTokens || 0) + Number(sb.outputTokens || 0) + Number(sb.cachedTokens || 0)) + ' tok';
    hdr.appendChild(tip);
  }
  card.appendChild(hdr);

  var leg = doc.createElement('div');
  leg.className = 'agy-tel-legend';
  leg.innerHTML =
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#3185FF"></span>Input</span>' +
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#0D9488"></span>Output</span>' +
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#7C3AED"></span>Cache</span>';
  card.appendChild(leg);

  var bars = series ? series.slice() : [];
  var offset = 0;
  var maxSum = 1;
  bars.forEach(function (b) {
    var s = Number(b.inputTokens || 0) + Number(b.outputTokens || 0) + Number(b.cachedTokens || 0);
    if (s > maxSum) maxSum = s;
  });

  var chart = doc.createElement('div');
  chart.style.cssText = 'display:flex;align-items:flex-end;gap:2px;height:112px;padding-top:6px;';
  var labelStep = Math.max(1, Math.ceil(bars.length / 6));
  bars.forEach(function (b, idx) {
    var realIdx = offset + idx;
    var inT = Number(b.inputTokens || 0);
    var outT = Number(b.outputTokens || 0);
    var caT = Number(b.cachedTokens || 0);
    var tot = inT + outT + caT;
    var col = doc.createElement('button');
    col.type = 'button';
    col.style.cssText = 'appearance:none;border:0;background:transparent;padding:0;flex:1 1 0;display:flex;flex-direction:column;justify-content:flex-end;align-items:center;height:100%;cursor:pointer;min-width:0;';
    var pct = Math.max(tot > 0 ? 6 : 2, (tot / maxSum) * 86);
    var barBox = doc.createElement('div');
    barBox.style.cssText = 'width:100%;max-width:14px;border-radius:4px 4px 2px 2px;overflow:hidden;display:flex;flex-direction:column-reverse;height:' + pct.toFixed(1) + '%;opacity:' + (selIdx === realIdx || selIdx < 0 ? '1' : '0.45') + ';';
    if (tot <= 0) {
      barBox.style.background = 'color-mix(in srgb, var(--muted-foreground, #6b7280) 18%, transparent)';
    } else {
      if (caT > 0) {
        var sCa = doc.createElement('div');
        sCa.style.cssText = 'background:#7C3AED;width:100%;height:' + ((caT / tot) * 100).toFixed(1) + '%;';
        barBox.appendChild(sCa);
      }
      if (outT > 0) {
        var sOut = doc.createElement('div');
        sOut.style.cssText = 'background:#0D9488;width:100%;height:' + ((outT / tot) * 100).toFixed(1) + '%;';
        barBox.appendChild(sOut);
      }
      if (inT > 0) {
        var sIn = doc.createElement('div');
        sIn.style.cssText = 'background:#3185FF;width:100%;height:' + ((inT / tot) * 100).toFixed(1) + '%;';
        barBox.appendChild(sIn);
      }
    }
    var lbl = doc.createElement('span');
    lbl.style.cssText = 'font-size:9px;color:var(--muted-foreground,#6b7280);margin-top:3px;height:11px;white-space:nowrap;overflow:hidden;';
    lbl.textContent = (idx % labelStep === 0 || idx === bars.length - 1) ? fmtTelSlotLabel(b, agyTelState.range) : '';
    col.appendChild(barBox);
    col.appendChild(lbl);
    col.addEventListener('click', function () {
      agyTelState.selectedBarIdx = (agyTelState.selectedBarIdx === realIdx) ? -1 : realIdx;
      if (typeof rerenderFn === 'function') rerenderFn();
    });
    chart.appendChild(col);
  });
  card.appendChild(chart);
  return card;
}

function makeMultiLineChartCard(doc, title, models, series, entityKind) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  card.appendChild(t);

  var topModels = (models || []).slice(0, 4);
  var kindLabel = entityKind === 'accounts' ? 'account' : 'model';
  if (!topModels.length) {
    var empty = doc.createElement('div');
    empty.className = 'agy-tel-kpi-sub';
    empty.textContent = 'No ' + kindLabel + ' throughput data in this range yet.';
    card.appendChild(empty);
    return card;
  }
  var leg = doc.createElement('div');
  leg.className = 'agy-tel-legend';
  topModels.forEach(function (m, idx) {
    var col = AGY_TEL_COLORS.lines[idx % AGY_TEL_COLORS.lines.length];
    var sp = doc.createElement('span');
    sp.className = 'agy-tel-leg-item';
    var disp = entityKind === 'accounts'
      ? (m.accountLabel || m.accountId || 'Unknown')
      : (m.modelLabel || m.modelId || 'Unknown');
    sp.innerHTML = '<span class="agy-tel-leg-dot" style="background:' + col + '"></span>' + escapeTelHtml(disp) + ' (' + Number(m.tokPerSec || 0).toFixed(0) + ')';
    leg.appendChild(sp);
  });
  card.appendChild(leg);

  var w = 320;
  var h = 112;
  var plotH = h - 22;
  var maxV = 10;
  topModels.forEach(function (m) {
    (m.seriesTps || []).forEach(function (v) { if (v > maxV) maxV = v; });
  });
  maxV = Math.ceil(maxV * 1.15);

  var paths = '';
  topModels.forEach(function (m, mIdx) {
    var vals = m.seriesTps || [];
    if (vals.length < 2) return;
    var d = vals.map(function (v, i) {
      var x = (i / (vals.length - 1)) * w;
      var y = 6 + plotH - ((Number(v || 0) / maxV) * plotH);
      return (i === 0 ? 'M' : 'L') + x.toFixed(1) + ',' + y.toFixed(1);
    }).join(' ');
    paths += '<path d="' + d + '" fill="none" stroke="' + AGY_TEL_COLORS.lines[mIdx % AGY_TEL_COLORS.lines.length] + '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>';
  });

  var ticks = '';
  if (series && series.length >= 2) {
    [0, Math.floor((series.length - 1) / 2), series.length - 1].forEach(function (idx) {
      var px = (idx / (series.length - 1)) * w;
      var anchor = idx === 0 ? 'start' : (idx === series.length - 1 ? 'end' : 'middle');
      ticks += '<text x="' + px.toFixed(1) + '" y="' + (h - 2) + '" text-anchor="' + anchor + '" fill="currentColor" opacity="0.55" font-size="9">' + escapeTelHtml(fmtTelSlotLabel(series[idx], agyTelState.range)) + '</text>';
    });
  }
  var wrap = doc.createElement('div');
  wrap.innerHTML =
    '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" style="height:112px">' +
    '<line x1="0" y1="' + (6 + plotH).toFixed(1) + '" x2="' + w + '" y2="' + (6 + plotH).toFixed(1) + '" stroke="currentColor" opacity="0.14"/>' +
    paths + ticks +
    '</svg>';
  card.appendChild(wrap.firstChild);
  return card;
}

function telChevSvg() {
  return '<svg class="agy-tel-filter-chev" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>';
}

function telCheckSvg() {
  return '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6L9 17l-5-5"/></svg>';
}

function closeAgyTelPicker() {
  agyTelState.pickerOpen = false;
  if (agyTelState.pickerBackdropEl && agyTelState.pickerBackdropEl.parentNode) {
    agyTelState.pickerBackdropEl.parentNode.removeChild(agyTelState.pickerBackdropEl);
  }
  agyTelState.pickerBackdropEl = null;
}

function openAgyTelPicker(doc, title, items, currentValue, onSelect) {
  closeAgyTelPicker();
  ensureAgyTelStyles(doc);
  var host = (agyTelState.modalOpen && agyTelState.modalEl) ? agyTelState.modalEl : doc.body;
  var backdrop = doc.createElement('div');
  backdrop.className = 'agy-tel-picker-backdrop';
  stopTelBubbleOutside(backdrop);
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) closeAgyTelPicker();
  });

  var sheet = doc.createElement('div');
  sheet.className = 'agy-tel-picker-sheet';
  sheet.setAttribute('role', 'listbox');
  sheet.setAttribute('aria-label', title);

  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-picker-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-picker-title';
  t.textContent = title;
  var xBtn = doc.createElement('button');
  xBtn.type = 'button';
  xBtn.className = 'agy-hm-icon-btn';
  xBtn.setAttribute('aria-label', 'Close');
  xBtn.innerHTML = telCloseSvg();
  xBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    closeAgyTelPicker();
  });
  hdr.appendChild(t);
  hdr.appendChild(xBtn);
  sheet.appendChild(hdr);

  var list = doc.createElement('div');
  list.className = 'agy-tel-picker-list';
  items.forEach(function (it) {
    if (it.section) {
      var sec = doc.createElement('div');
      sec.className = 'agy-tel-picker-sec';
      sec.textContent = it.section;
      list.appendChild(sec);
      return;
    }
    var selected = String(currentValue || 'all') === String(it.id);
    var row = doc.createElement('button');
    row.type = 'button';
    row.className = 'agy-tel-picker-opt' + (selected ? ' is-selected' : '');
    row.setAttribute('role', 'option');
    row.setAttribute('aria-selected', selected ? 'true' : 'false');
    var main = doc.createElement('span');
    main.className = 'agy-tel-picker-opt-main';
    var lbl = doc.createElement('span');
    lbl.className = 'agy-tel-picker-opt-txt';
    lbl.textContent = it.label || it.id;
    main.appendChild(lbl);
    if (it.badge) {
      var b = doc.createElement('span');
      b.className = 'agy-tel-badge is-pool';
      b.textContent = it.badge;
      main.appendChild(b);
    }
    row.appendChild(main);
    if (selected) {
      var ck = doc.createElement('span');
      ck.innerHTML = telCheckSvg();
      row.appendChild(ck);
    }
    // Prevent focus loss against parent modal focus traps while keeping tap reliable
    row.addEventListener('pointerdown', function (ev) { ev.stopPropagation(); }, false);
    row.addEventListener('mousedown', function (ev) { ev.preventDefault(); ev.stopPropagation(); }, false);
    row.addEventListener('click', function (ev) {
      ev.stopPropagation();
      closeAgyTelPicker();
      if (typeof onSelect === 'function') onSelect(it.id);
    });
    list.appendChild(row);
  });
  sheet.appendChild(list);
  backdrop.appendChild(sheet);

  agyTelState.pickerOpen = true;
  agyTelState.pickerBackdropEl = backdrop;
  host.appendChild(backdrop);
}

function resolveTelModelLabel(snap, id) {
  if (!id || id === 'all') return 'All Models';
  var list = (snap && snap.filters && snap.filters.models) || [];
  for (var i = 0; i < list.length; i++) {
    if (String(list[i].id) === String(id)) return list[i].label || list[i].id;
  }
  return id;
}

function resolveTelAccountLabel(snap, id) {
  if (!id || id === 'all') return 'All Accounts & Keys';
  if (id === 'google') return 'Google Accounts';
  if (id === 'byok') return 'Custom API Keys';
  if (id === 'local') return 'Local Models';
  var list = (snap && snap.filters && snap.filters.accounts) || [];
  for (var i = 0; i < list.length; i++) {
    if (String(list[i].id) === String(id)) return list[i].label || list[i].id;
  }
  return id;
}

function resolveTelStatusLabel(id) {
  if (id === 'ok') return '200 OK';
  if (id === 'rate_limit') return '429 Limit';
  if (id === 'error') return 'Errors';
  return 'Status: All';
}

function poolShortLabel(pool) {
  if (pool === 'google') return 'Google';
  if (pool === 'local') return 'Local';
  if (pool === 'byok') return 'Key';
  return '';
}

function createFilterBarController(doc, includeStatus, onChanged) {
  var bar = doc.createElement('div');
  bar.className = 'agy-tel-filters';
  bindTelScrollGuard(bar);

  var seg = doc.createElement('div');
  seg.className = 'agy-tel-seg';
  var rangeBtns = {};
  [
    { id: 'hour', label: 'Hour' },
    { id: 'day', label: 'Day' },
    { id: 'month', label: 'Month' }
  ].forEach(function (opt) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn';
    b.textContent = opt.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (agyTelState.range === opt.id) return;
      agyTelState.range = opt.id;
      agyTelState.selectedBarIdx = -1;
      onChanged(true);
    });
    rangeBtns[opt.id] = b;
    seg.appendChild(b);
  });
  bar.appendChild(seg);

  var lastSnapRef = null;

  var mBtn = doc.createElement('button');
  mBtn.type = 'button';
  mBtn.className = 'agy-tel-filter-btn';
  mBtn.innerHTML = '<span class="agy-tel-filter-btn-lbl">All Models</span>' + telChevSvg();
  var mLbl = mBtn.firstChild;
  mBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var snap = lastSnapRef || agyTelState.lastSnap || emptyAgyTelSnapshot();
    var items = [{ id: 'all', label: 'All Models' }];
    var models = (snap.filters && snap.filters.models) || [];
    if (models.length) {
      items.push({ section: 'Models' });
      models.forEach(function (m) {
        items.push({ id: m.id, label: m.label || m.id, badge: poolShortLabel(m.pool) });
      });
    }
    openAgyTelPicker(doc, 'Select Model', items, agyTelState.model, function (val) {
      agyTelState.model = val || 'all';
      agyTelState.selectedBarIdx = -1;
      onChanged(true);
    });
  });
  bar.appendChild(mBtn);

  var aBtn = doc.createElement('button');
  aBtn.type = 'button';
  aBtn.className = 'agy-tel-filter-btn';
  aBtn.innerHTML = '<span class="agy-tel-filter-btn-lbl">All Accounts & Keys</span>' + telChevSvg();
  var aLbl = aBtn.firstChild;
  aBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var snap = lastSnapRef || agyTelState.lastSnap || emptyAgyTelSnapshot();
    var items = [
      { id: 'all', label: 'All Accounts & Keys' },
      { section: 'Provider Pool' },
      { id: 'google', label: 'Google Accounts' },
      { id: 'byok', label: 'Custom API Keys' },
      { id: 'local', label: 'Local Models' }
    ];
    var accts = (snap.filters && snap.filters.accounts) || [];
    if (accts.length) {
      items.push({ section: 'Specific Account / Key' });
      accts.forEach(function (a) {
        items.push({ id: a.id, label: a.label || a.id, badge: poolShortLabel(a.pool) });
      });
    }
    openAgyTelPicker(doc, 'Account or API Key', items, agyTelState.account, function (val) {
      agyTelState.account = val || 'all';
      agyTelState.selectedBarIdx = -1;
      onChanged(true);
    });
  });
  bar.appendChild(aBtn);

  var sBtn = null;
  var sLbl = null;
  if (includeStatus) {
    sBtn = doc.createElement('button');
    sBtn.type = 'button';
    sBtn.className = 'agy-tel-filter-btn';
    sBtn.innerHTML = '<span class="agy-tel-filter-btn-lbl">Status: All</span>' + telChevSvg();
    sLbl = sBtn.firstChild;
    sBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var items = [
        { id: 'all', label: 'Status: All' },
        { id: 'ok', label: '200 OK' },
        { id: 'rate_limit', label: '429 Limit' },
        { id: 'error', label: 'Errors' }
      ];
      openAgyTelPicker(doc, 'Filter Status', items, agyTelState.status, function (val) {
        agyTelState.status = val || 'all';
        onChanged(true);
      });
    });
    bar.appendChild(sBtn);
  }

  return {
    el: bar,
    update: function (snap, showStatus) {
      lastSnapRef = snap;
      ['hour', 'day', 'month'].forEach(function (id) {
        rangeBtns[id].className = 'agy-tel-seg-btn' + (agyTelState.range === id ? ' is-active' : '');
      });
      var mText = resolveTelModelLabel(snap, agyTelState.model);
      mLbl.textContent = mText;
      mBtn.className = 'agy-tel-filter-btn' + (agyTelState.model !== 'all' ? ' is-active' : '');

      var aText = resolveTelAccountLabel(snap, agyTelState.account);
      aLbl.textContent = aText;
      aBtn.className = 'agy-tel-filter-btn' + (agyTelState.account !== 'all' ? ' is-active' : '');

      if (sBtn && sLbl) {
        sBtn.style.display = showStatus ? '' : 'none';
        sLbl.textContent = resolveTelStatusLabel(agyTelState.status);
        sBtn.className = 'agy-tel-filter-btn' + (agyTelState.status !== 'all' ? ' is-active' : '');
      }
    }
  };
}

function makeStatusBanner(doc, summary, live) {
  var st = (live && live.status === 'streaming') ? 'streaming' : (summary.serviceStatus || 'operational');
  var banner = doc.createElement('div');
  banner.className = 'agy-tel-banner' + (st === 'degraded' ? ' is-degraded' : (st === 'error' ? ' is-error' : ''));
  var dot = doc.createElement('span');
  dot.className = 'agy-tel-bdot';
  banner.appendChild(dot);
  var txt = doc.createElement('span');
  if (st === 'streaming') {
    txt.textContent = 'Streaming live · ' + (live.activeStreams || 1) + ' active · ' + Number(live.liveTokPerSec || 0).toFixed(1) + ' tok/s';
  } else if (st === 'error') {
    txt.textContent = 'Service errors detected · ' + Number(summary.successRate || 0).toFixed(1) + '% OK';
  } else if (st === 'degraded') {
    txt.textContent = 'Degraded / rate-limited · ' + Number(summary.successRate || 0).toFixed(1) + '% OK';
  } else {
    txt.textContent = 'All services operational · ' + Number(summary.successRate || 100).toFixed(1) + '% OK';
  }
  if (agyTelState.fetchError) {
    txt.textContent += ' · Sync delayed';
  }
  banner.appendChild(txt);
  return banner;
}

function utf8ToBase64(str) {
  if (typeof TextEncoder !== 'undefined' && typeof btoa === 'function') {
    var bytes = new TextEncoder().encode(String(str));
    var bin = '';
    for (var i = 0; i < bytes.length; i++) {
      bin += String.fromCharCode(bytes[i]);
    }
    return btoa(bin);
  }
  return btoa(String(str));
}

function exportAgyTel(format) {
  var snap = agyTelState.lastSnap || fetchAgyTelSnapshot();
  var content = '';
  var mime = 'application/json';
  var ext = 'json';
  if (format === 'csv') {
    var csvSnap = fetchAgyTelSnapshot({
      range: agyTelState.range,
      model: agyTelState.model,
      account: agyTelState.account,
      status: agyTelState.status,
      limit: 1000
    }, { silentGlobal: true });
    if (csvSnap && (csvSnap.ok || (csvSnap.recent && csvSnap.recent.length))) {
      snap = csvSnap;
    }
    mime = 'text/csv';
    ext = 'csv';
    var lines = ['timestamp,model,account,pool,status,tok_per_sec,input_tokens,output_tokens,cached_tokens,total_tokens,ttft_ms,total_latency_ms,retries'];
    (snap.recent || []).forEach(function (r) {
      lines.push([
        new Date(r.tsMs || 0).toISOString(),
        csvCell(r.modelLabel || r.modelId),
        csvCell(r.accountLabel || r.accountId),
        csvCell(r.pool),
        r.status || 0,
        r.tokPerSec || 0,
        r.inputTokens || 0,
        r.outputTokens || 0,
        r.cachedTokens || 0,
        r.totalTokens || 0,
        r.ttftMs || 0,
        r.totalLatencyMs || 0,
        r.retryCount || 0
      ].join(','));
    });
    content = lines.join('\n');
  } else {
    content = JSON.stringify(snap, null, 2);
  }
  var fileName = 'paragrav-telemetry-' + agyTelState.range + '-' + Date.now() + '.' + ext;
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.saveBlob === 'function') {
      var b64 = utf8ToBase64(content);
      window.Android.saveBlob(getAgyTelBridgeToken(), 'data:' + mime + ';base64,' + b64, fileName, mime);
      return;
    }
  } catch (_) {}
  try {
    var blob = new Blob([content], { type: mime });
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = fileName;
    document.body.appendChild(a);
    a.click();
    setTimeout(function () {
      try { document.body.removeChild(a); URL.revokeObjectURL(url); } catch (_) {}
    }, 200);
  } catch (_) {}
}

function csvCell(v) {
  var s = String(v === undefined || v === null ? '' : v);
  if (/^[=+\-@\t\r]/.test(s)) {
    s = "'" + s;
  }
  if (s.indexOf(',') >= 0 || s.indexOf('"') >= 0 || s.indexOf('\n') >= 0) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

function escapeTelHtml(s) {
  return String(s || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

function createFooterController(doc, onAction) {
  var footer = doc.createElement('div');
  footer.className = 'agy-tel-footer';

  var resetBtn = doc.createElement('button');
  resetBtn.type = 'button';
  resetBtn.className = 'agy-tel-pill-btn';
  resetBtn.textContent = 'Reset';
  resetBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    if (!agyTelState.confirmReset) {
      agyTelState.confirmReset = true;
      onAction(false);
      setTimeout(function () {
        if (agyTelState.confirmReset) {
          agyTelState.confirmReset = false;
          onAction(false);
        }
      }, 4000);
      return;
    }
    agyTelState.confirmReset = false;
    resetAgyTelHistory();
    onAction(true);
  });

  var exports = doc.createElement('div');
  exports.className = 'agy-tel-btn-row';
  var csvBtn = doc.createElement('button');
  csvBtn.type = 'button';
  csvBtn.className = 'agy-tel-pill-btn is-primary';
  csvBtn.textContent = 'Export CSV';
  csvBtn.addEventListener('click', function (ev) { ev.stopPropagation(); exportAgyTel('csv'); });

  var jsonBtn = doc.createElement('button');
  jsonBtn.type = 'button';
  jsonBtn.className = 'agy-tel-pill-btn';
  jsonBtn.textContent = 'JSON';
  jsonBtn.addEventListener('click', function (ev) { ev.stopPropagation(); exportAgyTel('json'); });

  exports.appendChild(jsonBtn);
  exports.appendChild(csvBtn);
  footer.appendChild(resetBtn);
  footer.appendChild(exports);

  return {
    el: footer,
    update: function () {
      resetBtn.className = 'agy-tel-pill-btn' + (agyTelState.confirmReset ? ' is-danger' : '');
      resetBtn.textContent = agyTelState.confirmReset ? 'Confirm Reset' : 'Reset';
    }
  };
}

function updateAgyTelLivePill(btn) {
  if (!btn) return;
  btn.className = 'agy-tel-live-pill' + (agyTelState.livePaused ? ' is-paused' : '');
  btn.innerHTML = '<span class="agy-tel-live-dot"></span>' + (agyTelState.livePaused ? 'PAUSED' : 'LIVE');
}

function renderAgyTelLivePulseInto(doc, container, onBack, isPoll) {
  ensureAgyTelStyles(doc);
  agyTelState.sheetOpen = true;
  agyTelState.sheetContainer = container;
  agyTelState.sheetDoc = doc;
  agyTelState.onSheetBack = onBack || null;
  ensureAgyTelPolling();

  var refs = agyTelState.sheetRefs;
  if (!refs || refs.container !== container || !container.contains(refs.root)) {
    container.innerHTML = '';
    var root = doc.createElement('div');
    root.className = 'agy-tel-root';

    var hdr = doc.createElement('div');
    hdr.className = 'agy-tel-hdr';
    var hl = doc.createElement('div');
    hl.className = 'agy-tel-hdr-l';
    var backBtn = doc.createElement('button');
    backBtn.type = 'button';
    backBtn.className = 'agy-hm-icon-btn';
    backBtn.setAttribute('aria-label', 'Back');
    backBtn.innerHTML = telBackSvg();
    backBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      closeAgyTelPicker();
      closeAgyTelSheet();
      if (typeof agyTelState.onSheetBack === 'function') agyTelState.onSheetBack();
    });
    var title = doc.createElement('span');
    title.className = 'agy-tel-title';
    title.textContent = 'AI Telemetry';
    hl.appendChild(backBtn);
    hl.appendChild(title);

    var hr = doc.createElement('div');
    hr.className = 'agy-tel-hdr-r';
    var liveBtn = doc.createElement('button');
    liveBtn.type = 'button';
    liveBtn.className = 'agy-tel-live-pill';
    liveBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyTelState.livePaused = !agyTelState.livePaused;
      updateAgyTelLivePill(liveBtn);
      agyTelState.lastSheetSig = '';
      if (!agyTelState.livePaused) updateAgyTelLivePulse(doc, false, false);
    });
    var expBtn = doc.createElement('button');
    expBtn.type = 'button';
    expBtn.className = 'agy-hm-icon-btn';
    expBtn.setAttribute('aria-label', 'Expand Observatory');
    expBtn.setAttribute('title', 'Expand Observatory');
    expBtn.innerHTML = telExpandSvg();
    expBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      closeAgyTelPicker();
      openAgyTelObservatory(doc, 'overview');
    });
    hr.appendChild(liveBtn);
    hr.appendChild(expBtn);
    hdr.appendChild(hl);
    hdr.appendChild(hr);
    root.appendChild(hdr);

    var filterCtrl = createFilterBarController(doc, false, function (resetScroll) {
      updateAgyTelLivePulse(doc, false, resetScroll);
    });
    root.appendChild(filterCtrl.el);

    var scroll = doc.createElement('div');
    scroll.className = 'agy-tel-scroll';
    bindTelScrollGuard(scroll);
    root.appendChild(scroll);

    var footerCtrl = createFooterController(doc, function (force) {
      updateAgyTelLivePulse(doc, false, force);
    });
    root.appendChild(footerCtrl.el);

    container.appendChild(root);
    refs = {
      container: container,
      root: root,
      liveBtn: liveBtn,
      filterCtrl: filterCtrl,
      scroll: scroll,
      footerCtrl: footerCtrl
    };
    agyTelState.sheetRefs = refs;
    agyTelState.lastSheetSig = '';
  }

  updateAgyTelLivePulse(doc, !!isPoll, false);
}

function updateAgyTelLivePulse(doc, isPoll, resetScroll) {
  var refs = agyTelState.sheetRefs;
  if (!refs || !refs.root) return;
  if (isPoll && isTelUserInteracting()) return;

  var snap = fetchAgyTelSnapshot();
  var sig = buildTelSnapSig(snap, 'sheet');
  updateAgyTelLivePill(refs.liveBtn);
  refs.filterCtrl.update(snap, false);
  refs.footerCtrl.update();

  if (isPoll && sig === agyTelState.lastSheetSig) return;
  agyTelState.lastSheetSig = sig;

  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var live = snap.live || { activeStreams: 0, liveTokPerSec: 0, status: 'ok' };
  var scroll = refs.scroll;
  var prevTop = resetScroll ? 0 : scroll.scrollTop;

  var frag = doc.createDocumentFragment();
  frag.appendChild(makeStatusBanner(doc, sum, live));

  var grid = doc.createElement('div');
  grid.className = 'agy-tel-kpi-grid';

  var kSpeed = doc.createElement('div');
  kSpeed.className = 'agy-tel-kpi';
  kSpeed.innerHTML = '<span class="agy-tel-kpi-lbl">Speed</span><div class="agy-tel-kpi-val">' + Number(sum.tokPerSec || 0).toFixed(1) + '<span class="agy-tel-kpi-unit">tok/s</span></div>';
  kSpeed.appendChild(makeSparklineSvg(doc, snap.series, 24));
  grid.appendChild(kSpeed);

  var kTok = doc.createElement('div');
  kTok.className = 'agy-tel-kpi';
  kTok.innerHTML =
    '<span class="agy-tel-kpi-lbl">Total Tokens</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelNum(sum.totalTokens) + '</div>' +
    '<div class="agy-tel-tok-meta">' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#3185FF"></span>In ' + fmtTelNum(sum.inputTokens) + '</span>' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#0D9488"></span>Out ' + fmtTelNum(sum.outputTokens) + '</span>' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#7C3AED"></span>Cache ' + fmtTelNum(sum.cachedTokens) + '</span>' +
    '</div>';
  kTok.appendChild(makeStackedBar(doc, sum.inputTokens, sum.outputTokens, sum.cachedTokens));
  grid.appendChild(kTok);

  var kReq = doc.createElement('div');
  kReq.className = 'agy-tel-kpi';
  var errPct = sum.requestCount > 0 ? ((sum.errorCount / sum.requestCount) * 100).toFixed(1) : '0.0';
  kReq.innerHTML =
    '<span class="agy-tel-kpi-lbl">Requests</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelNum(sum.requestCount) + '</div>' +
    '<span class="agy-tel-kpi-sub">' + (sum.errorCount || 0) + ' err · ' + errPct + '%</span>';
  grid.appendChild(kReq);

  var kLat = doc.createElement('div');
  kLat.className = 'agy-tel-kpi';
  kLat.innerHTML =
    '<span class="agy-tel-kpi-lbl">Latency</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelLat(sum.avgLatencyMs) + '</div>' +
    '<span class="agy-tel-kpi-sub">TTFT ' + fmtTelLat(sum.ttftMs) + '</span>';
  grid.appendChild(kLat);

  frag.appendChild(grid);
  frag.appendChild(makeAreaChartCard(doc, 'Live Throughput (tok/s)', snap.series));

  if (!sum.requestCount && !(snap.recent || []).length) {
    var empty = doc.createElement('div');
    empty.className = 'agy-tel-empty';
    empty.innerHTML = '<strong>No AI traffic recorded yet</strong>Send a message with any Google, Custom API Key, or Local model to start tracking real-time speed, tokens, latency, and service status.';
    frag.appendChild(empty);
  } else {
    var rLbl = doc.createElement('div');
    rLbl.className = 'agy-tel-sec-lbl';
    rLbl.textContent = 'Recent Activity';
    frag.appendChild(rLbl);
    (snap.recent || []).slice(0, 6).forEach(function (r) {
      var row = doc.createElement('div');
      row.className = 'agy-tel-row';
      var bCls = 'agy-tel-badge' + (r.statusCategory === 'rate_limit' ? ' is-rl' : (r.statusCategory === 'degraded' ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : '')));
      var badgeText = (r.status || 200) + (r.statusCategory === 'degraded' ? ' slow' : '');
      row.innerHTML =
        '<div class="agy-tel-row-l"><div class="agy-tel-row-name">' + escapeTelHtml(r.modelLabel || r.modelId) +
        ' <span class="' + bCls + '">' + badgeText + '</span></div>' +
        '<span class="agy-tel-kpi-sub">' + escapeTelHtml(r.accountLabel || r.pool) + ' · ' + fmtTelRelTime(r.tsMs) + '</span></div>' +
        '<div class="agy-tel-row-r"><strong>' + Number(r.tokPerSec || 0).toFixed(0) + ' tok/s · ' + fmtTelLat(r.totalLatencyMs) + '</strong>' +
        fmtTelNum(r.inputTokens) + ' in · ' + fmtTelNum(r.outputTokens) + ' out</div>';
      frag.appendChild(row);
    });
  }

  scroll.innerHTML = '';
  scroll.appendChild(frag);
  scroll.scrollTop = prevTop;
}

function closeAgyTelSheet() {
  closeAgyTelPicker();
  agyTelState.sheetOpen = false;
  agyTelState.sheetContainer = null;
  agyTelState.sheetRefs = null;
  agyTelState.lastSheetSig = '';
  if (!agyTelState.modalOpen && agyTelState.pollTimer) {
    clearInterval(agyTelState.pollTimer);
    agyTelState.pollTimer = 0;
  }
}

function handleAgyTelGlobalEscape(ev) {
  if (ev && ev.key === 'Escape') {
    if (agyTelState.pickerOpen) {
      ev.preventDefault();
      ev.stopPropagation();
      closeAgyTelPicker();
    } else if (agyTelState.modalOpen) {
      ev.preventDefault();
      ev.stopPropagation();
      closeAgyTelObservatory();
    }
  }
}

function openAgyTelObservatory(doc, initialTab) {
  ensureAgyTelStyles(doc);
  closeAgyTelPicker();
  if (initialTab) agyTelState.obsTab = initialTab;
  var existing = doc.getElementById(AGY_TEL_MODAL_ID);
  if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
  if (doc && doc.activeElement && typeof doc.activeElement.focus === 'function') {
    agyTelState.prevFocusEl = doc.activeElement;
  }

  var backdrop = doc.createElement('div');
  backdrop.id = AGY_TEL_MODAL_ID;
  backdrop.className = 'agy-tel-modal-backdrop';
  backdrop.setAttribute('role', 'dialog');
  backdrop.setAttribute('aria-modal', 'true');
  backdrop.setAttribute('aria-label', 'AI Observatory');
  stopTelBubbleOutside(backdrop);

  agyTelState.modalEl = backdrop;
  agyTelState.modalOpen = true;
  agyTelState.modalRefs = null;
  agyTelState.lastModalSig = '';
  agyTelState.sheetDoc = doc;
  doc.body.appendChild(backdrop);

  if (doc && typeof doc.addEventListener === 'function') {
    doc.addEventListener('keydown', handleAgyTelGlobalEscape, true);
  }
  renderAgyTelObservatory(doc, false, true);
  ensureAgyTelPolling();
}

function closeAgyTelObservatory() {
  closeAgyTelPicker();
  agyTelState.modalOpen = false;
  agyTelState.modalRefs = null;
  agyTelState.lastModalSig = '';
  var doc = agyTelState.sheetDoc || (typeof document !== 'undefined' ? document : null);
  if (doc && typeof doc.removeEventListener === 'function') {
    doc.removeEventListener('keydown', handleAgyTelGlobalEscape, true);
  }
  if (agyTelState.modalEl && agyTelState.modalEl.parentNode) {
    agyTelState.modalEl.parentNode.removeChild(agyTelState.modalEl);
  }
  agyTelState.modalEl = null;
  var prevFocus = agyTelState.prevFocusEl;
  agyTelState.prevFocusEl = null;
  if (prevFocus && typeof prevFocus.focus === 'function') {
    try { prevFocus.focus(); } catch (_) {}
  }
  if (!agyTelState.sheetOpen && agyTelState.pollTimer) {
    clearInterval(agyTelState.pollTimer);
    agyTelState.pollTimer = 0;
  }
}

function renderAgyTelObservatory(doc, isPoll, resetScroll) {
  var el = agyTelState.modalEl;
  if (!el) return;

  var refs = agyTelState.modalRefs;
  if (!refs || refs.el !== el) {
    el.innerHTML = '';

    var hdr = doc.createElement('div');
    hdr.className = 'agy-tel-hdr';
    var hl = doc.createElement('div');
    hl.className = 'agy-tel-hdr-l';
    var backBtn = doc.createElement('button');
    backBtn.type = 'button';
    backBtn.className = 'agy-hm-icon-btn';
    backBtn.setAttribute('aria-label', 'Close Observatory');
    backBtn.innerHTML = telBackSvg();
    backBtn.addEventListener('click', function (ev) { ev.stopPropagation(); closeAgyTelObservatory(); });
    var title = doc.createElement('span');
    title.className = 'agy-tel-title';
    title.textContent = 'Observatory';
    hl.appendChild(backBtn);
    hl.appendChild(title);

    var hr = doc.createElement('div');
    hr.className = 'agy-tel-hdr-r';
    var liveBtn = doc.createElement('button');
    liveBtn.type = 'button';
    liveBtn.className = 'agy-tel-live-pill';
    liveBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyTelState.livePaused = !agyTelState.livePaused;
      updateAgyTelLivePill(liveBtn);
      agyTelState.lastModalSig = '';
      if (!agyTelState.livePaused) renderAgyTelObservatory(doc, false, false);
    });
    var refBtn = doc.createElement('button');
    refBtn.type = 'button';
    refBtn.className = 'agy-hm-icon-btn';
    refBtn.setAttribute('aria-label', 'Refresh');
    refBtn.innerHTML = telRefreshSvg();
    refBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyTelState.lastModalSig = '';
      renderAgyTelObservatory(doc, false, false);
    });
    var closeBtn = doc.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'agy-hm-icon-btn';
    closeBtn.setAttribute('aria-label', 'Close');
    closeBtn.innerHTML = telCloseSvg();
    closeBtn.addEventListener('click', function (ev) { ev.stopPropagation(); closeAgyTelObservatory(); });
    hr.appendChild(liveBtn);
    hr.appendChild(refBtn);
    hr.appendChild(closeBtn);
    hdr.appendChild(hl);
    hdr.appendChild(hr);
    el.appendChild(hdr);

    var tabs = doc.createElement('div');
    tabs.className = 'agy-tel-tabs';
    var tabBtns = {};
    [
      { id: 'overview', label: 'Overview' },
      { id: 'tokens', label: 'Tokens' },
      { id: 'traffic', label: 'Traffic' },
      { id: 'compare', label: 'Compare' },
      { id: 'status', label: 'Status' }
    ].forEach(function (tb) {
      var b = doc.createElement('button');
      b.type = 'button';
      b.className = 'agy-tel-tab';
      b.textContent = tb.label;
      b.addEventListener('click', function (ev) {
        ev.stopPropagation();
        if (agyTelState.obsTab === tb.id) return;
        agyTelState.obsTab = tb.id;
        agyTelState.lastModalSig = '';
        renderAgyTelObservatory(doc, false, true);
      });
      tabBtns[tb.id] = b;
      tabs.appendChild(b);
    });
    el.appendChild(tabs);

    var filterCtrl = createFilterBarController(doc, true, function (shouldReset) {
      agyTelState.lastModalSig = '';
      renderAgyTelObservatory(doc, false, shouldReset);
    });
    el.appendChild(filterCtrl.el);

    var scroll = doc.createElement('div');
    scroll.className = 'agy-tel-scroll';
    bindTelScrollGuard(scroll);
    el.appendChild(scroll);

    var footerCtrl = createFooterController(doc, function (force) {
      agyTelState.lastModalSig = '';
      renderAgyTelObservatory(doc, false, force);
    });
    el.appendChild(footerCtrl.el);

    refs = {
      el: el,
      liveBtn: liveBtn,
      tabBtns: tabBtns,
      filterCtrl: filterCtrl,
      scroll: scroll,
      footerCtrl: footerCtrl
    };
    agyTelState.modalRefs = refs;
  }

  if (isPoll && isTelUserInteracting()) return;

  var snap = fetchAgyTelSnapshot();
  var sig = buildTelSnapSig(snap, 'modal');
  updateAgyTelLivePill(refs.liveBtn);
  Object.keys(refs.tabBtns).forEach(function (id) {
    refs.tabBtns[id].className = 'agy-tel-tab' + (agyTelState.obsTab === id ? ' is-active' : '');
  });
  refs.filterCtrl.update(snap, agyTelState.obsTab === 'traffic');
  refs.footerCtrl.update();

  if (isPoll && sig === agyTelState.lastModalSig) return;
  agyTelState.lastModalSig = sig;

  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var live = snap.live || { activeStreams: 0, liveTokPerSec: 0, status: 'ok' };
  var rerender = function () {
    agyTelState.lastModalSig = '';
    renderAgyTelObservatory(doc, false, false);
  };

  var scroll = refs.scroll;
  var prevTop = resetScroll ? 0 : scroll.scrollTop;
  var frag = doc.createDocumentFragment();

  if (agyTelState.obsTab === 'overview') {
    var k3 = doc.createElement('div');
    k3.className = 'agy-tel-kpi-grid-3';
    k3.innerHTML =
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + Number(sum.tokPerSec || 0).toFixed(1) + '</div><span class="agy-tel-kpi-lbl">tok/s</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + fmtTelNum(sum.totalTokens) + '</div><span class="agy-tel-kpi-lbl">Total tok</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + Number(sum.successRate || 100).toFixed(1) + '%</div><span class="agy-tel-kpi-lbl">Success</span></div>';
    frag.appendChild(k3);
    frag.appendChild(makeStatusBanner(doc, sum, live));
    frag.appendChild(makeStackedBarChartCard(doc, 'Token Breakdown', snap.series, rerender));

    var latCard = doc.createElement('div');
    latCard.className = 'agy-tel-card';
    latCard.innerHTML = '<span class="agy-tel-card-title">Latency Percentiles</span>';
    var maxL = Math.max(1000, Number(sum.p95Ms || 0), Number(sum.avgLatencyMs || 0));
    [
      { lbl: 'TTFT', val: sum.ttftMs, color: '#0D9488' },
      { lbl: 'P50', val: sum.p50Ms, color: '#3185FF' },
      { lbl: 'P95', val: sum.p95Ms, color: '#F59E0B', missing: sum.requestCount > 0 && !Number(sum.p95Ms || 0) }
    ].forEach(function (item) {
      var pr = doc.createElement('div');
      pr.className = 'agy-tel-pct-row';
      var pct = item.missing ? 0 : Math.min(100, Math.max(item.val > 0 ? 6 : 0, (Number(item.val || 0) / maxL) * 100));
      var valTxt = item.missing ? '—' : fmtTelLat(item.val);
      pr.innerHTML =
        '<span class="agy-tel-kpi-sub">' + item.lbl + '</span>' +
        '<div class="agy-tel-pct-track"><div class="agy-tel-pct-fill" style="width:' + pct.toFixed(1) + '%;background:' + item.color + '"></div></div>' +
        '<span style="text-align:right;font-weight:600">' + valTxt + '</span>';
      latCard.appendChild(pr);
    });
    frag.appendChild(latCard);
  } else if (agyTelState.obsTab === 'tokens') {
    var kg = doc.createElement('div');
    kg.className = 'agy-tel-kpi-grid';
    kg.innerHTML =
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Input Tokens</span><div class="agy-tel-kpi-val" style="color:#3185FF">' + fmtTelNum(sum.inputTokens) + '</div></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Output Tokens</span><div class="agy-tel-kpi-val" style="color:#0D9488">' + fmtTelNum(sum.outputTokens) + '</div></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Cache Tokens</span><div class="agy-tel-kpi-val" style="color:#7C3AED">' + fmtTelNum(sum.cachedTokens) + '</div></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Cache Hit Rate</span><div class="agy-tel-kpi-val">' + Number(sum.cacheHitRate || 0).toFixed(1) + '%</div></div>';
    frag.appendChild(kg);
    frag.appendChild(makeStackedBarChartCard(doc, 'Input / Output / Cache History', snap.series, rerender));
  } else if (agyTelState.obsTab === 'traffic') {
    var hud = doc.createElement('div');
    hud.className = 'agy-tel-kpi-grid-3';
    hud.innerHTML =
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + Number(sum.tokPerSec || 0).toFixed(0) + '</div><span class="agy-tel-kpi-lbl">tok/s</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + fmtTelNum(sum.requestCount) + '</div><span class="agy-tel-kpi-lbl">Requests</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + fmtTelLat(sum.avgLatencyMs) + '</div><span class="agy-tel-kpi-lbl">Avg lat</span></div>';
    frag.appendChild(hud);

    var reqs = snap.recent || [];
    if (!reqs.length) {
      var empT = doc.createElement('div');
      empT.className = 'agy-tel-empty';
      empT.innerHTML = '<strong>No matching requests</strong>Adjust filters or send a prompt to inspect real-time traffic and waterfall timing.';
      frag.appendChild(empT);
    } else {
      reqs.forEach(function (r) {
        var expanded = agyTelState.expandedReqId === r.id;
        var card = doc.createElement('div');
        var stCls = (r.statusCategory === 'rate_limit' || r.statusCategory === 'degraded') ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : '');
        card.className = 'agy-tel-req-card' + stCls + (expanded ? ' is-expanded' : '');

        var bCls = 'agy-tel-badge' + ((r.statusCategory === 'rate_limit' || r.statusCategory === 'degraded') ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : ''));
        var badgeTxt = (r.status || 200) + (r.statusCategory === 'degraded' ? ' slow' : '');
        var top = doc.createElement('div');
        top.className = 'agy-tel-card-hdr';
        top.innerHTML =
          '<div class="agy-tel-row-name">' + escapeTelHtml(r.modelLabel || r.modelId) +
          ' <span class="agy-tel-badge is-pool">' + escapeTelHtml(r.accountLabel || r.pool) + '</span>' +
          ' <span class="' + bCls + '">' + badgeTxt + '</span></div>' +
          '<span class="agy-tel-kpi-sub">' + fmtTelRelTime(r.tsMs) + '</span>';
        card.appendChild(top);

        var meta = doc.createElement('div');
        meta.className = 'agy-tel-kpi-sub';
        meta.textContent = Number(r.tokPerSec || 0).toFixed(1) + ' tok/s · TTFT ' + fmtTelLat(r.ttftMs) + ' · Total ' + fmtTelLat(r.totalLatencyMs) + (r.retryCount > 0 ? (' · Retry ' + r.retryCount) : '');
        card.appendChild(meta);

        if (expanded) {
          var cacheDenom = r.promptIncludesCache ? Number(r.inputTokens || 0) : (Number(r.inputTokens || 0) + Number(r.cachedTokens || 0));
          var cPct = cacheDenom > 0 ? Math.round((Number(r.cachedTokens || 0) / cacheDenom) * 100) : 0;
          var pills = doc.createElement('div');
          pills.className = 'agy-tel-legend';
          pills.innerHTML =
            '<span class="agy-tel-badge is-pool">In ' + fmtTelNum(r.inputTokens) + '</span>' +
            '<span class="agy-tel-badge is-pool">Out ' + fmtTelNum(r.outputTokens) + '</span>' +
            '<span class="agy-tel-badge is-pool">Cache ' + fmtTelNum(r.cachedTokens) + ' (' + cPct + '%)</span>';
          card.appendChild(pills);

          var totL = Math.max(1, Number(r.totalLatencyMs || 1));
          var dns = Math.min(totL, Number(r.dnsAuthMs || 0));
          var waitT = Math.max(0, Number(r.ttftMs || 0) - dns);
          var strm = Math.max(0, Number(r.streamMs || 0));
          var wf = doc.createElement('div');
          wf.className = 'agy-tel-wf-bar';
          wf.innerHTML =
            '<div style="width:' + ((dns / totL) * 100).toFixed(1) + '%;background:#94A3B8"></div>' +
            '<div style="width:' + ((waitT / totL) * 100).toFixed(1) + '%;background:#3185FF"></div>' +
            '<div style="width:' + ((strm / totL) * 100).toFixed(1) + '%;background:#0D9488"></div>';
          card.appendChild(wf);

          var wfLeg = doc.createElement('div');
          wfLeg.className = 'agy-tel-legend';
          wfLeg.innerHTML =
            '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#94A3B8"></span>Connect/Headers ' + fmtTelLat(dns) + '</span>' +
            '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#3185FF"></span>TTFT ' + fmtTelLat(waitT) + '</span>' +
            '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#0D9488"></span>Stream ' + fmtTelLat(strm) + '</span>';
          card.appendChild(wfLeg);

          if (r.errorSnippet) {
            var eb = doc.createElement('div');
            eb.className = 'agy-tel-err-box';
            eb.textContent = r.errorSnippet;
            card.appendChild(eb);
          }
        }
        card.addEventListener('click', function () {
          agyTelState.expandedReqId = expanded ? '' : r.id;
          rerender();
        });
        frag.appendChild(card);
      });
    }
  } else if (agyTelState.obsTab === 'compare') {
    var modeRow = doc.createElement('div');
    modeRow.className = 'agy-tel-seg';
    [
      { id: 'models', label: 'Models' },
      { id: 'accounts', label: 'Accounts / Keys' }
    ].forEach(function (opt) {
      var b = doc.createElement('button');
      b.type = 'button';
      b.className = 'agy-tel-seg-btn' + (agyTelState.compareMode === opt.id ? ' is-active' : '');
      b.textContent = opt.label;
      b.addEventListener('click', function () {
        agyTelState.compareMode = opt.id;
        rerender();
      });
      modeRow.appendChild(b);
    });
    frag.appendChild(modeRow);
    var compareList = agyTelState.compareMode === 'accounts' ? (snap.accounts || []) : (snap.models || []);
    var compareTitle = agyTelState.compareMode === 'accounts' ? 'Account Speed Comparison (tok/s)' : 'Model Speed Comparison (tok/s)';
    frag.appendChild(makeMultiLineChartCard(doc, compareTitle, compareList, snap.series, agyTelState.compareMode));

    var hmCard = doc.createElement('div');
    hmCard.className = 'agy-tel-card';
    var hmHdr = doc.createElement('div');
    hmHdr.className = 'agy-tel-card-hdr';
    var hmTitle = doc.createElement('span');
    hmTitle.className = 'agy-tel-card-title';
    hmTitle.textContent = 'Activity Heatmap (30 Days)';
    var hmSub = doc.createElement('span');
    hmSub.className = 'agy-tel-kpi-sub';
    hmSub.textContent = 'Less → More';
    var hmDays = snap.heatmap || [];
    if (agyTelState.selectedHmDate) {
      for (var hi = 0; hi < hmDays.length; hi++) {
        if (hmDays[hi].date === agyTelState.selectedHmDate) {
          hmSub.textContent = hmDays[hi].date + ' · ' + (hmDays[hi].requestCount || 0) + ' req · ' + fmtTelNum(hmDays[hi].totalTokens || 0) + ' tok';
          break;
        }
      }
    }
    hmHdr.appendChild(hmTitle);
    hmHdr.appendChild(hmSub);
    hmCard.appendChild(hmHdr);
    var hmGrid = doc.createElement('div');
    hmGrid.className = 'agy-tel-heatmap';
    hmDays.forEach(function (d) {
      var cell = doc.createElement('button');
      cell.type = 'button';
      var selDay = agyTelState.selectedHmDate === d.date;
      cell.className = 'agy-tel-hm-cell' + (d.level > 0 ? (' lvl-' + d.level) : '') + (selDay ? ' is-selected' : '');
      cell.setAttribute('aria-label', (d.date || '') + ': ' + (d.requestCount || 0) + ' req · ' + fmtTelNum(d.totalTokens || 0) + ' tok');
      cell.title = (d.date || '') + ': ' + (d.requestCount || 0) + ' req · ' + fmtTelNum(d.totalTokens || 0) + ' tok';
      cell.addEventListener('click', function () {
        agyTelState.selectedHmDate = (agyTelState.selectedHmDate === d.date) ? '' : d.date;
        rerender();
      });
      hmGrid.appendChild(cell);
    });
    hmCard.appendChild(hmGrid);
    frag.appendChild(hmCard);

    var list = agyTelState.compareMode === 'accounts' ? (snap.accounts || []) : (snap.models || []);
    list.forEach(function (item) {
      var c = doc.createElement('div');
      c.className = 'agy-tel-card';
      var name = item.accountLabel || item.modelLabel || item.modelId || item.accountId;
      var stCls = 'agy-tel-badge' + (item.status === 'degraded' ? ' is-rl' : (item.status === 'error' ? ' is-err' : ''));
      var stLbl = item.status === 'degraded' ? 'Slow/Limit' : (item.status === 'error' ? 'Error' : 'OK');
      c.innerHTML =
        '<div class="agy-tel-card-hdr"><span class="agy-tel-card-title">' + escapeTelHtml(name) + '</span><span class="' + stCls + '">' + stLbl + '</span></div>' +
        '<div class="agy-tel-card-hdr"><span class="agy-tel-kpi-sub">' + fmtTelNum(item.requestCount) + ' req · Cache ' + Number(item.cacheHitRate || 0).toFixed(0) + '% · ' + fmtTelLat(item.avgLatencyMs) + '</span>' +
        '<strong>' + fmtTelNum(item.totalTokens) + ' tok</strong></div>';
      c.appendChild(makeStackedBar(doc, item.inputTokens, item.outputTokens, item.cachedTokens));
      frag.appendChild(c);
    });
  } else if (agyTelState.obsTab === 'status') {
    frag.appendChild(makeStatusBanner(doc, sum, live));
    var accts = snap.accounts || [];
    if (!accts.length) {
      var empS = doc.createElement('div');
      empS.className = 'agy-tel-empty';
      empS.innerHTML = '<strong>No providers tracked yet</strong>Health status per Google Account, Custom API Key, and Local model will appear automatically after your first request.';
      frag.appendChild(empS);
    } else {
      accts.forEach(function (a) {
        var row = doc.createElement('div');
        row.className = 'agy-tel-row';
        var bCls = 'agy-tel-badge' + (a.status === 'degraded' ? ' is-rl' : (a.status === 'error' ? ' is-err' : ''));
        var lbl = a.status === 'degraded' ? 'Degraded' : (a.status === 'error' ? 'Error' : 'Operational');
        row.innerHTML =
          '<div class="agy-tel-row-l"><div class="agy-tel-row-name">' + escapeTelHtml(a.accountLabel || a.accountId) +
          ' <span class="' + bCls + '">' + lbl + '</span></div>' +
          '<span class="agy-tel-kpi-sub">' + fmtTelNum(a.requestCount) + ' req · ' + (a.rateLimitCount || 0) + ' rl · ' + (a.errorCount || 0) + ' err' + (a.lastError ? (' · ' + escapeTelHtml(a.lastError.slice(0, 60))) : '') + '</span></div>' +
          '<div class="agy-tel-row-r"><strong>' + fmtTelLat(a.avgLatencyMs) + '</strong>' + Number(a.tokPerSec || 0).toFixed(0) + ' tok/s</div>';
        frag.appendChild(row);
      });
    }
  }

  scroll.innerHTML = '';
  scroll.appendChild(frag);
  scroll.scrollTop = prevTop;
}

function ensureAgyTelPolling() {
  if (agyTelState.pollTimer) return;
  agyTelState.pollTimer = setInterval(function () {
    try {
      if (agyTelState.livePaused || agyTelState.pickerOpen) return;
      var doc = agyTelState.sheetDoc || (typeof document !== 'undefined' ? document : null);
      if (!doc || doc.visibilityState === 'hidden') return;
      if (agyTelState.modalOpen && agyTelState.modalEl) {
        renderAgyTelObservatory(doc, true, false);
      } else if (agyTelState.sheetOpen && agyTelState.sheetContainer && doc.body.contains(agyTelState.sheetContainer)) {
        updateAgyTelLivePulse(doc, true, false);
      } else {
        closeAgyTelSheet();
      }
    } catch (_) {}
  }, AGY_TEL_POLL_MS);
}

if (typeof window !== 'undefined') {
  window.__agAiTelemetry = {
    createHeaderButton: createAgyTelHeaderButton,
    renderSheet: renderAgyTelLivePulseInto,
    closeSheet: closeAgyTelSheet,
    openObservatory: openAgyTelObservatory,
    closeObservatory: closeAgyTelObservatory,
    refresh: fetchAgyTelSnapshot,
    reset: resetAgyTelHistory,
    updateHeaderDots: updateAgyTelHeaderDots,
    stopHeaderPoll: stopAgyTelHeaderPoll
  };
}

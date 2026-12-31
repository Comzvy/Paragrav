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
  confirmReset: false,
  lastSnap: null,
  lastStatus: 'ok',
  pollTimer: 0,
  headerPollTimer: 0,
  modalOpen: false,
  sheetOpen: false,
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

function fetchAgyTelSnapshot(overrideQuery) {
  var q = {
    range: (overrideQuery && overrideQuery.range) || agyTelState.range,
    model: (overrideQuery && overrideQuery.model !== undefined) ? overrideQuery.model : agyTelState.model,
    account: (overrideQuery && overrideQuery.account !== undefined) ? overrideQuery.account : agyTelState.account,
    status: (overrideQuery && overrideQuery.status !== undefined) ? overrideQuery.status : agyTelState.status
  };
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.getAiTelemetry === 'function') {
      var raw = window.Android.getAiTelemetry(getAgyTelBridgeToken(), JSON.stringify(q));
      if (raw && typeof raw === 'string') {
        var parsed = JSON.parse(raw);
        if (parsed && parsed.ok) {
          agyTelState.lastSnap = parsed;
          agyTelState.lastStatus = (parsed.live && parsed.live.status) || 'ok';
          updateAgyTelHeaderDots(typeof document !== 'undefined' ? document : null);
          return parsed;
        }
      }
    }
  } catch (_) {}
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
    '.agy-tel-select {',
    '  appearance: none;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  border-radius: 9999px;',
    '  background: var(--card, transparent);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  padding: 5px 10px;',
    '  max-width: 150px;',
    '  flex: 0 0 auto;',
    '  outline: none;',
    '  cursor: pointer;',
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
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 13%, transparent);',
    '}',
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

function startAgyTelHeaderPoll(doc) {
  if (agyTelState.headerPollTimer) return;
  agyTelState.headerPollTimer = setInterval(function () {
    try {
      if (!doc || doc.visibilityState === 'hidden') return;
      if (!doc.querySelector('.agy-tel-hdr-dot')) return;
      fetchAgyTelSnapshot();
    } catch (_) {}
  }, AGY_TEL_HEADER_POLL_MS);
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

function makeAreaChartCard(doc, title, series) {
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
      tickHtml += '<text x="' + px.toFixed(1) + '" y="' + (h - 3) + '" text-anchor="' + anchor + '" fill="currentColor" opacity="0.55" font-size="9">' + escapeTelHtml(series[idx].label || '') + '</text>';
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
    tip.textContent = sb.label + ' · ' + fmtTelNum(Number(sb.inputTokens || 0) + Number(sb.outputTokens || 0) + Number(sb.cachedTokens || 0)) + ' tok';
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

  var bars = (series || []).slice(-16);
  var offset = (series || []).length - bars.length;
  var maxSum = 1;
  bars.forEach(function (b) {
    var s = Number(b.inputTokens || 0) + Number(b.outputTokens || 0) + Number(b.cachedTokens || 0);
    if (s > maxSum) maxSum = s;
  });

  var chart = doc.createElement('div');
  chart.style.cssText = 'display:flex;align-items:flex-end;gap:4px;height:112px;padding-top:6px;';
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
    barBox.style.cssText = 'width:100%;max-width:16px;border-radius:4px 4px 2px 2px;overflow:hidden;display:flex;flex-direction:column-reverse;height:' + pct.toFixed(1) + '%;opacity:' + (selIdx === realIdx || selIdx < 0 ? '1' : '0.45') + ';';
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
    lbl.style.cssText = 'font-size:9px;color:var(--muted-foreground,#6b7280);margin-top:3px;height:11px;white-space:nowrap;';
    lbl.textContent = (idx % 4 === 0 || idx === bars.length - 1) ? (b.label || '') : '';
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

function makeMultiLineChartCard(doc, title, models, series) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  card.appendChild(t);

  var topModels = (models || []).slice(0, 4);
  if (!topModels.length) {
    var empty = doc.createElement('div');
    empty.className = 'agy-tel-kpi-sub';
    empty.textContent = 'No model throughput data in this range yet.';
    card.appendChild(empty);
    return card;
  }
  var leg = doc.createElement('div');
  leg.className = 'agy-tel-legend';
  topModels.forEach(function (m, idx) {
    var col = AGY_TEL_COLORS.lines[idx % AGY_TEL_COLORS.lines.length];
    var sp = doc.createElement('span');
    sp.className = 'agy-tel-leg-item';
    sp.innerHTML = '<span class="agy-tel-leg-dot" style="background:' + col + '"></span>' + escapeTelHtml(m.modelLabel || m.modelId) + ' (' + Number(m.tokPerSec || 0).toFixed(0) + ')';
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
      ticks += '<text x="' + px.toFixed(1) + '" y="' + (h - 2) + '" text-anchor="' + anchor + '" fill="currentColor" opacity="0.55" font-size="9">' + escapeTelHtml(series[idx].label || '') + '</text>';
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

function makeFilterBar(doc, snap, includeStatus, onChanged) {
  var bar = doc.createElement('div');
  bar.className = 'agy-tel-filters';

  var seg = doc.createElement('div');
  seg.className = 'agy-tel-seg';
  [
    { id: 'hour', label: 'Hour' },
    { id: 'day', label: 'Day' },
    { id: 'month', label: 'Month' }
  ].forEach(function (opt) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn' + (agyTelState.range === opt.id ? ' is-active' : '');
    b.textContent = opt.label;
    b.addEventListener('click', function () {
      agyTelState.range = opt.id;
      agyTelState.selectedBarIdx = -1;
      onChanged();
    });
    seg.appendChild(b);
  });
  bar.appendChild(seg);

  var mSel = doc.createElement('select');
  mSel.className = 'agy-tel-select';
  var mAll = doc.createElement('option');
  mAll.value = 'all';
  mAll.textContent = 'All Models';
  mSel.appendChild(mAll);
  ((snap.filters && snap.filters.models) || []).forEach(function (m) {
    var o = doc.createElement('option');
    o.value = m.id;
    o.textContent = m.label || m.id;
    mSel.appendChild(o);
  });
  mSel.value = agyTelState.model;
  mSel.addEventListener('change', function () {
    agyTelState.model = mSel.value || 'all';
    onChanged();
  });
  bar.appendChild(mSel);

  var aSel = doc.createElement('select');
  aSel.className = 'agy-tel-select';
  var aAll = doc.createElement('option');
  aAll.value = 'all';
  aAll.textContent = 'All Accounts & Keys';
  aSel.appendChild(aAll);
  [
    { id: 'google', label: 'Google Accounts' },
    { id: 'byok', label: 'Custom API Keys' },
    { id: 'local', label: 'Local Models' }
  ].forEach(function (grp) {
    var o = doc.createElement('option');
    o.value = grp.id;
    o.textContent = grp.label;
    aSel.appendChild(o);
  });
  ((snap.filters && snap.filters.accounts) || []).forEach(function (a) {
    var o = doc.createElement('option');
    o.value = a.id;
    o.textContent = a.label || a.id;
    aSel.appendChild(o);
  });
  aSel.value = agyTelState.account;
  aSel.addEventListener('change', function () {
    agyTelState.account = aSel.value || 'all';
    onChanged();
  });
  bar.appendChild(aSel);

  if (includeStatus) {
    var sSel = doc.createElement('select');
    sSel.className = 'agy-tel-select';
    [
      { id: 'all', label: 'Status: All' },
      { id: 'ok', label: '200 OK' },
      { id: 'rate_limit', label: '429 Limit' },
      { id: 'error', label: 'Errors' }
    ].forEach(function (st) {
      var o = doc.createElement('option');
      o.value = st.id;
      o.textContent = st.label;
      sSel.appendChild(o);
    });
    sSel.value = agyTelState.status;
    sSel.addEventListener('change', function () {
      agyTelState.status = sSel.value || 'all';
      onChanged();
    });
    bar.appendChild(sSel);
  }
  return bar;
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
  banner.appendChild(txt);
  return banner;
}

function exportAgyTel(format) {
  var snap = agyTelState.lastSnap || fetchAgyTelSnapshot();
  var content = '';
  var mime = 'application/json';
  var ext = 'json';
  if (format === 'csv') {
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
      var b64 = btoa(unescape(encodeURIComponent(content)));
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
  if (s.indexOf(',') >= 0 || s.indexOf('"') >= 0 || s.indexOf('\n') >= 0) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

function escapeTelHtml(s) {
  return String(s || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

function renderAgyTelFooter(doc, rerenderFn) {
  var footer = doc.createElement('div');
  footer.className = 'agy-tel-footer';

  var resetBtn = doc.createElement('button');
  resetBtn.type = 'button';
  resetBtn.className = 'agy-tel-pill-btn' + (agyTelState.confirmReset ? ' is-danger' : '');
  resetBtn.textContent = agyTelState.confirmReset ? 'Confirm Reset' : 'Reset';
  resetBtn.addEventListener('click', function () {
    if (!agyTelState.confirmReset) {
      agyTelState.confirmReset = true;
      rerenderFn();
      setTimeout(function () {
        if (agyTelState.confirmReset) {
          agyTelState.confirmReset = false;
          rerenderFn();
        }
      }, 4000);
      return;
    }
    agyTelState.confirmReset = false;
    resetAgyTelHistory();
    rerenderFn();
  });

  var exports = doc.createElement('div');
  exports.className = 'agy-tel-btn-row';
  var csvBtn = doc.createElement('button');
  csvBtn.type = 'button';
  csvBtn.className = 'agy-tel-pill-btn is-primary';
  csvBtn.textContent = 'Export CSV';
  csvBtn.addEventListener('click', function () { exportAgyTel('csv'); });

  var jsonBtn = doc.createElement('button');
  jsonBtn.type = 'button';
  jsonBtn.className = 'agy-tel-pill-btn';
  jsonBtn.textContent = 'JSON';
  jsonBtn.addEventListener('click', function () { exportAgyTel('json'); });

  exports.appendChild(jsonBtn);
  exports.appendChild(csvBtn);
  footer.appendChild(resetBtn);
  footer.appendChild(exports);
  return footer;
}

function renderAgyTelLivePulseInto(doc, container, onBack) {
  ensureAgyTelStyles(doc);
  agyTelState.sheetOpen = true;
  agyTelState.sheetContainer = container;
  agyTelState.sheetDoc = doc;
  agyTelState.onSheetBack = onBack || null;
  ensureAgyTelPolling();

  var snap = fetchAgyTelSnapshot();
  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var live = snap.live || { activeStreams: 0, liveTokPerSec: 0, status: 'ok' };

  container.innerHTML = '';
  var root = doc.createElement('div');
  root.className = 'agy-tel-root';

  // Header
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
    closeAgyTelSheet();
    if (typeof onBack === 'function') onBack();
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
  liveBtn.className = 'agy-tel-live-pill' + (agyTelState.livePaused ? ' is-paused' : '');
  liveBtn.innerHTML = '<span class="agy-tel-live-dot"></span>' + (agyTelState.livePaused ? 'PAUSED' : 'LIVE');
  liveBtn.addEventListener('click', function () {
    agyTelState.livePaused = !agyTelState.livePaused;
    renderAgyTelLivePulseInto(doc, container, onBack);
  });
  var expBtn = doc.createElement('button');
  expBtn.type = 'button';
  expBtn.className = 'agy-hm-icon-btn';
  expBtn.setAttribute('aria-label', 'Expand Observatory');
  expBtn.setAttribute('title', 'Expand Observatory');
  expBtn.innerHTML = telExpandSvg();
  expBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    openAgyTelObservatory(doc, 'overview');
  });
  hr.appendChild(liveBtn);
  hr.appendChild(expBtn);
  hdr.appendChild(hl);
  hdr.appendChild(hr);
  root.appendChild(hdr);

  // Filter Bar
  var rerender = function () { renderAgyTelLivePulseInto(doc, container, onBack); };
  root.appendChild(makeFilterBar(doc, snap, false, rerender));

  // Scrollable content
  var scroll = doc.createElement('div');
  scroll.className = 'agy-tel-scroll';
  scroll.appendChild(makeStatusBanner(doc, sum, live));

  // 2x2 KPI Cards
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
    '<span class="agy-tel-kpi-sub">In ' + fmtTelNum(sum.inputTokens) + ' · Out ' + fmtTelNum(sum.outputTokens) + ' · Cache ' + fmtTelNum(sum.cachedTokens) + '</span>';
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

  scroll.appendChild(grid);
  scroll.appendChild(makeAreaChartCard(doc, 'Live Throughput (tok/s)', snap.series));

  if (!sum.requestCount && !(snap.recent || []).length) {
    var empty = doc.createElement('div');
    empty.className = 'agy-tel-empty';
    empty.innerHTML = '<strong>No AI traffic recorded yet</strong>Send a message with any Google, Custom API Key, or Local model to start tracking real-time speed, tokens, latency, and service status.';
    scroll.appendChild(empty);
  } else {
    var rLbl = doc.createElement('div');
    rLbl.className = 'agy-tel-sec-lbl';
    rLbl.textContent = 'Recent Activity';
    scroll.appendChild(rLbl);
    (snap.recent || []).slice(0, 4).forEach(function (r) {
      var row = doc.createElement('div');
      row.className = 'agy-tel-row';
      var bCls = 'agy-tel-badge' + (r.statusCategory === 'rate_limit' ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : ''));
      row.innerHTML =
        '<div class="agy-tel-row-l"><div class="agy-tel-row-name">' + escapeTelHtml(r.modelLabel || r.modelId) +
        ' <span class="' + bCls + '">' + (r.status || 200) + '</span></div>' +
        '<span class="agy-tel-kpi-sub">' + escapeTelHtml(r.accountLabel || r.pool) + ' · ' + fmtTelRelTime(r.tsMs) + '</span></div>' +
        '<div class="agy-tel-row-r"><strong>' + Number(r.tokPerSec || 0).toFixed(0) + ' tok/s · ' + fmtTelLat(r.totalLatencyMs) + '</strong>' +
        fmtTelNum(r.inputTokens) + ' in · ' + fmtTelNum(r.outputTokens) + ' out</div>';
      scroll.appendChild(row);
    });
  }

  root.appendChild(scroll);
  root.appendChild(renderAgyTelFooter(doc, rerender));
  container.appendChild(root);
}

function closeAgyTelSheet() {
  agyTelState.sheetOpen = false;
  agyTelState.sheetContainer = null;
  if (!agyTelState.modalOpen && agyTelState.pollTimer) {
    clearInterval(agyTelState.pollTimer);
    agyTelState.pollTimer = 0;
  }
}

function openAgyTelObservatory(doc, initialTab) {
  ensureAgyTelStyles(doc);
  if (initialTab) agyTelState.obsTab = initialTab;
  var existing = doc.getElementById(AGY_TEL_MODAL_ID);
  if (existing && existing.parentNode) existing.parentNode.removeChild(existing);

  var backdrop = doc.createElement('div');
  backdrop.id = AGY_TEL_MODAL_ID;
  backdrop.className = 'agy-tel-modal-backdrop';
  backdrop.setAttribute('role', 'dialog');
  backdrop.setAttribute('aria-label', 'AI Observatory');

  agyTelState.modalEl = backdrop;
  agyTelState.modalOpen = true;
  agyTelState.sheetDoc = doc;
  doc.body.appendChild(backdrop);

  renderAgyTelObservatory(doc);
  ensureAgyTelPolling();
}

function closeAgyTelObservatory() {
  agyTelState.modalOpen = false;
  if (agyTelState.modalEl && agyTelState.modalEl.parentNode) {
    agyTelState.modalEl.parentNode.removeChild(agyTelState.modalEl);
  }
  agyTelState.modalEl = null;
  if (!agyTelState.sheetOpen && agyTelState.pollTimer) {
    clearInterval(agyTelState.pollTimer);
    agyTelState.pollTimer = 0;
  }
}

function renderAgyTelObservatory(doc) {
  var el = agyTelState.modalEl;
  if (!el) return;
  var snap = fetchAgyTelSnapshot();
  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var live = snap.live || { activeStreams: 0, liveTokPerSec: 0, status: 'ok' };
  var rerender = function () { renderAgyTelObservatory(doc); };

  el.innerHTML = '';
  // Header
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-hdr';
  var hl = doc.createElement('div');
  hl.className = 'agy-tel-hdr-l';
  var backBtn = doc.createElement('button');
  backBtn.type = 'button';
  backBtn.className = 'agy-hm-icon-btn';
  backBtn.setAttribute('aria-label', 'Close Observatory');
  backBtn.innerHTML = telBackSvg();
  backBtn.addEventListener('click', closeAgyTelObservatory);
  var title = doc.createElement('span');
  title.className = 'agy-tel-title';
  title.textContent = 'Observatory';
  hl.appendChild(backBtn);
  hl.appendChild(title);

  var hr = doc.createElement('div');
  hr.className = 'agy-tel-hdr-r';
  var liveBtn = doc.createElement('button');
  liveBtn.type = 'button';
  liveBtn.className = 'agy-tel-live-pill' + (agyTelState.livePaused ? ' is-paused' : '');
  liveBtn.innerHTML = '<span class="agy-tel-live-dot"></span>' + (agyTelState.livePaused ? 'PAUSED' : 'LIVE');
  liveBtn.addEventListener('click', function () {
    agyTelState.livePaused = !agyTelState.livePaused;
    rerender();
  });
  var refBtn = doc.createElement('button');
  refBtn.type = 'button';
  refBtn.className = 'agy-hm-icon-btn';
  refBtn.setAttribute('aria-label', 'Refresh');
  refBtn.innerHTML = telRefreshSvg();
  refBtn.addEventListener('click', rerender);
  var closeBtn = doc.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'agy-hm-icon-btn';
  closeBtn.setAttribute('aria-label', 'Close');
  closeBtn.innerHTML = telCloseSvg();
  closeBtn.addEventListener('click', closeAgyTelObservatory);
  hr.appendChild(liveBtn);
  hr.appendChild(refBtn);
  hr.appendChild(closeBtn);
  hdr.appendChild(hl);
  hdr.appendChild(hr);
  el.appendChild(hdr);

  // Segmented underline tabs
  var tabs = doc.createElement('div');
  tabs.className = 'agy-tel-tabs';
  [
    { id: 'overview', label: 'Overview' },
    { id: 'tokens', label: 'Tokens' },
    { id: 'traffic', label: 'Traffic' },
    { id: 'compare', label: 'Compare' },
    { id: 'status', label: 'Status' }
  ].forEach(function (tb) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-tab' + (agyTelState.obsTab === tb.id ? ' is-active' : '');
    b.textContent = tb.label;
    b.addEventListener('click', function () {
      agyTelState.obsTab = tb.id;
      rerender();
    });
    tabs.appendChild(b);
  });
  el.appendChild(tabs);

  // Sticky Filters
  el.appendChild(makeFilterBar(doc, snap, agyTelState.obsTab === 'traffic', rerender));

  // Tab Body
  var scroll = doc.createElement('div');
  scroll.className = 'agy-tel-scroll';

  if (agyTelState.obsTab === 'overview') {
    var k3 = doc.createElement('div');
    k3.className = 'agy-tel-kpi-grid-3';
    k3.innerHTML =
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + Number(sum.tokPerSec || 0).toFixed(1) + '</div><span class="agy-tel-kpi-lbl">tok/s</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + fmtTelNum(sum.totalTokens) + '</div><span class="agy-tel-kpi-lbl">Total tok</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + Number(sum.successRate || 100).toFixed(1) + '%</div><span class="agy-tel-kpi-lbl">Success</span></div>';
    scroll.appendChild(k3);
    scroll.appendChild(makeStatusBanner(doc, sum, live));
    scroll.appendChild(makeStackedBarChartCard(doc, 'Token Breakdown', snap.series, rerender));

    // Latency Percentiles Card
    var latCard = doc.createElement('div');
    latCard.className = 'agy-tel-card';
    latCard.innerHTML = '<span class="agy-tel-card-title">Latency Percentiles</span>';
    var maxL = Math.max(1000, Number(sum.p95Ms || 0), Number(sum.avgLatencyMs || 0));
    [
      { lbl: 'TTFT', val: sum.ttftMs, color: '#0D9488' },
      { lbl: 'P50', val: sum.p50Ms, color: '#3185FF' },
      { lbl: 'P95', val: sum.p95Ms, color: '#F59E0B' }
    ].forEach(function (item) {
      var pr = doc.createElement('div');
      pr.className = 'agy-tel-pct-row';
      var pct = Math.min(100, Math.max(item.val > 0 ? 6 : 0, (Number(item.val || 0) / maxL) * 100));
      pr.innerHTML =
        '<span class="agy-tel-kpi-sub">' + item.lbl + '</span>' +
        '<div class="agy-tel-pct-track"><div class="agy-tel-pct-fill" style="width:' + pct.toFixed(1) + '%;background:' + item.color + '"></div></div>' +
        '<span style="text-align:right;font-weight:600">' + fmtTelLat(item.val) + '</span>';
      latCard.appendChild(pr);
    });
    scroll.appendChild(latCard);
  } else if (agyTelState.obsTab === 'tokens') {
    var kg = doc.createElement('div');
    kg.className = 'agy-tel-kpi-grid';
    kg.innerHTML =
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Input Tokens</span><div class="agy-tel-kpi-val" style="color:#3185FF">' + fmtTelNum(sum.inputTokens) + '</div></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Output Tokens</span><div class="agy-tel-kpi-val" style="color:#0D9488">' + fmtTelNum(sum.outputTokens) + '</div></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Cache Tokens</span><div class="agy-tel-kpi-val" style="color:#7C3AED">' + fmtTelNum(sum.cachedTokens) + '</div></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Cache Hit Rate</span><div class="agy-tel-kpi-val">' + Number(sum.cacheHitRate || 0).toFixed(1) + '%</div></div>';
    scroll.appendChild(kg);
    scroll.appendChild(makeStackedBarChartCard(doc, 'Input / Output / Cache History', snap.series, rerender));
  } else if (agyTelState.obsTab === 'traffic') {
    // Concept 3: Live HUD strip + expandable waterfall cards
    var hud = doc.createElement('div');
    hud.className = 'agy-tel-kpi-grid-3';
    hud.innerHTML =
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + Number(sum.tokPerSec || 0).toFixed(0) + '</div><span class="agy-tel-kpi-lbl">tok/s</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + fmtTelNum(sum.requestCount) + '</div><span class="agy-tel-kpi-lbl">Requests</span></div>' +
      '<div class="agy-tel-kpi"><div class="agy-tel-kpi-val">' + fmtTelLat(sum.avgLatencyMs) + '</div><span class="agy-tel-kpi-lbl">Avg lat</span></div>';
    scroll.appendChild(hud);

    var reqs = snap.recent || [];
    if (!reqs.length) {
      var empT = doc.createElement('div');
      empT.className = 'agy-tel-empty';
      empT.innerHTML = '<strong>No matching requests</strong>Adjust filters or send a prompt to inspect real-time traffic and waterfall timing.';
      scroll.appendChild(empT);
    } else {
      reqs.forEach(function (r) {
        var expanded = agyTelState.expandedReqId === r.id;
        var card = doc.createElement('div');
        var stCls = r.statusCategory === 'rate_limit' ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : '');
        card.className = 'agy-tel-req-card' + stCls + (expanded ? ' is-expanded' : '');

        var bCls = 'agy-tel-badge' + (r.statusCategory === 'rate_limit' ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : ''));
        var top = doc.createElement('div');
        top.className = 'agy-tel-card-hdr';
        top.innerHTML =
          '<div class="agy-tel-row-name">' + escapeTelHtml(r.modelLabel || r.modelId) +
          ' <span class="agy-tel-badge is-pool">' + escapeTelHtml(r.accountLabel || r.pool) + '</span>' +
          ' <span class="' + bCls + '">' + (r.status || 200) + '</span></div>' +
          '<span class="agy-tel-kpi-sub">' + fmtTelRelTime(r.tsMs) + '</span>';
        card.appendChild(top);

        var meta = doc.createElement('div');
        meta.className = 'agy-tel-kpi-sub';
        meta.textContent = Number(r.tokPerSec || 0).toFixed(1) + ' tok/s · TTFT ' + fmtTelLat(r.ttftMs) + ' · Total ' + fmtTelLat(r.totalLatencyMs) + (r.retryCount > 0 ? (' · Retry ' + r.retryCount) : '');
        card.appendChild(meta);

        if (expanded) {
          var cacheDenom = Number(r.inputTokens || 0) + Number(r.cachedTokens || 0);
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
            '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#94A3B8"></span>DNS/Auth ' + fmtTelLat(dns) + '</span>' +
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
        scroll.appendChild(card);
      });
    }
  } else if (agyTelState.obsTab === 'compare') {
    // Concept 4: Multi-line comparison + 30-Day Activity Heatmap + Matrix Cards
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
    scroll.appendChild(modeRow);
    scroll.appendChild(makeMultiLineChartCard(doc, 'Speed Comparison (tok/s)', snap.models, snap.series));

    // 30-Day Activity Heatmap
    var hmCard = doc.createElement('div');
    hmCard.className = 'agy-tel-card';
    hmCard.innerHTML = '<div class="agy-tel-card-hdr"><span class="agy-tel-card-title">Activity Heatmap (30 Days)</span><span class="agy-tel-kpi-sub">Less → More</span></div>';
    var hmGrid = doc.createElement('div');
    hmGrid.className = 'agy-tel-heatmap';
    (snap.heatmap || []).forEach(function (d) {
      var c = doc.createElement('div');
      c.className = 'agy-tel-hm-cell' + (d.level > 0 ? (' lvl-' + d.level) : '');
      c.title = (d.date || '') + ': ' + (d.requestCount || 0) + ' req · ' + fmtTelNum(d.totalTokens || 0) + ' tok';
      hmGrid.appendChild(c);
    });
    hmCard.appendChild(hmGrid);
    scroll.appendChild(hmCard);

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
      scroll.appendChild(c);
    });
  } else if (agyTelState.obsTab === 'status') {
    scroll.appendChild(makeStatusBanner(doc, sum, live));
    var accts = snap.accounts || [];
    if (!accts.length) {
      var empS = doc.createElement('div');
      empS.className = 'agy-tel-empty';
      empS.innerHTML = '<strong>No providers tracked yet</strong>Health status per Google Account, Custom API Key, and Local model will appear automatically after your first request.';
      scroll.appendChild(empS);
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
        scroll.appendChild(row);
      });
    }
  }

  el.appendChild(scroll);
  el.appendChild(renderAgyTelFooter(doc, rerender));
}

function ensureAgyTelPolling() {
  if (agyTelState.pollTimer) return;
  agyTelState.pollTimer = setInterval(function () {
    try {
      if (agyTelState.livePaused) return;
      var doc = agyTelState.sheetDoc || (typeof document !== 'undefined' ? document : null);
      if (!doc || doc.visibilityState === 'hidden') return;
      if (agyTelState.modalOpen && agyTelState.modalEl) {
        renderAgyTelObservatory(doc);
      } else if (agyTelState.sheetOpen && agyTelState.sheetContainer && doc.body.contains(agyTelState.sheetContainer)) {
        renderAgyTelLivePulseInto(doc, agyTelState.sheetContainer, agyTelState.onSheetBack);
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
    updateHeaderDots: updateAgyTelHeaderDots
  };
}

/**
 * patches/gemini_ui/telemetry_charts.js - Styles, formatters, local FinOps prefs,
 * and zero-dependency interactive SVG charts for AI Telemetry & Observatory v2.
 *
 * Invariants:
 *  - ZERO relational parent pseudo-selectors (older Android WebView / CI CSS invariant safe).
 *  - Full Light / Dark / System + data-agy-custom-theme parity via CSS variables.
 *  - Responsive mobile-first layout expanding into Desktop Bento grids >= 960px.
 */
'use strict';

var AGY_TEL_STYLE_ID = 'agy-tel-style';
var AGY_TEL_LS_PRICES = 'agy_tel_prices_v2';
var AGY_TEL_LS_BUDGET = 'agy_tel_budget_v2';
var AGY_TEL_LS_SLO = 'agy_tel_slo_v2';
var agyTelSvgUid = 0;

var AGY_TEL_COLORS = {
  input: '#3185FF',
  cache: '#7C3AED',
  thinking: '#F59E0B',
  output: '#0D9488',
  amber: '#F59E0B',
  green: '#22C55E',
  red: '#EF4444',
  slate: '#94A3B8',
  indigo: '#4F46E5',
  lines: ['#3185FF', '#7C3AED', '#D97706', '#0D9488', '#EC4899', '#4F46E5']
};

var AGY_TEL_COST_CSS = [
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
  '  padding: 0 12px 14px 12px;',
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
  '  overflow: hidden;',
  '  text-overflow: ellipsis;',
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
  '.agy-tel-bdot { width: 8px; height: 8px; border-radius: 9999px; background: currentColor; flex: 0 0 8px; }',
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
  '.agy-tel-kpi-grid-4 {',
  '  display: grid;',
  '  grid-template-columns: repeat(2, minmax(0, 1fr));',
  '  gap: 8px;',
  '}',
  '.agy-tel-bento-2 {',
  '  display: grid;',
  '  grid-template-columns: minmax(0, 1fr);',
  '  gap: 10px;',
  '}',
  '.agy-tel-bento-3 {',
  '  display: grid;',
  '  grid-template-columns: minmax(0, 1fr);',
  '  gap: 10px;',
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
  '.agy-tel-tok-item { display: inline-flex; align-items: center; gap: 3px; white-space: nowrap; }',
  '.agy-tel-tok-dot { width: 6px; height: 6px; border-radius: 9999px; flex: 0 0 6px; }',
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
  '.agy-tel-stack-ca { background: #7C3AED; height: 100%; }',
  '.agy-tel-stack-th { background: #F59E0B; height: 100%; }',
  '.agy-tel-stack-out { background: #0D9488; height: 100%; }',
  '.agy-tel-card {',
  '  background: var(--card, #FFFFFF);',
  '  border: 1px solid var(--border, rgba(128,128,128,0.18));',
  '  border-radius: 16px;',
  '  padding: 11px 12px;',
  '  display: flex;',
  '  flex-direction: column;',
  '  gap: 8px;',
  '  box-sizing: border-box;',
  '  min-width: 0;',
  '}',
  '.agy-tel-card-hdr {',
  '  display: flex;',
  '  align-items: center;',
  '  justify-content: space-between;',
  '  gap: 8px;',
  '  flex-wrap: wrap;',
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
  '.agy-tel-leg-dot { width: 7px; height: 7px; border-radius: 9999px; display: inline-block; flex: 0 0 7px; }',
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
  '  min-width: 0;',
  '  overflow: hidden;',
  '}',
  '.agy-tel-ellipsis {',
  '  overflow: hidden;',
  '  text-overflow: ellipsis;',
  '  white-space: nowrap;',
  '  min-width: 0;',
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
  '  white-space: nowrap;',
  '  flex: 0 0 auto;',
  '}',
  '.agy-tel-badge.is-rl { background: color-mix(in srgb, #F59E0B 18%, transparent); color: #B45309; }',
  '.agy-tel-badge.is-err { background: color-mix(in srgb, #EF4444 16%, transparent); color: #B91C1C; }',
  '.agy-tel-badge.is-pool { background: color-mix(in srgb, var(--muted-foreground, #6b7280) 14%, transparent); color: var(--muted-foreground, #6b7280); font-weight: 600; }',
  '.agy-tel-badge.is-ok-soft { background: color-mix(in srgb, #22C55E 14%, transparent); color: #15803D; }',
  '.agy-tel-footer {',
  '  display: flex;',
  '  align-items: center;',
  '  justify-content: space-between;',
  '  gap: 6px;',
  '  padding: 8px 12px;',
  '  border-top: 1px solid var(--border, rgba(128,128,128,0.16));',
  '  flex: 0 0 auto;',
  '  box-sizing: border-box;',
  '  flex-wrap: wrap;',
  '}',
  '.agy-tel-btn-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }',
  '.agy-tel-pill-btn {',
  '  appearance: none;',
  '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
  '  background: var(--card, transparent);',
  '  color: var(--foreground, #111827);',
  '  border-radius: 9999px;',
  '  padding: 5px 10px;',
  '  font-size: 11px;',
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
  '.agy-tel-modal-backdrop {',
  '  position: fixed;',
  '  inset: 0;',
  '  z-index: var(--agy-z-modal, 99998);',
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
  '  padding: 9px 11px;',
  '  cursor: pointer;',
  '  white-space: nowrap;',
  '  flex: 0 0 auto;',
  '}',
  '.agy-tel-tab.is-active {',
  '  color: var(--primary, #3185FF);',
  '  border-bottom-color: var(--primary, #3185FF);',
  '  font-weight: 600;',
  '}',
  '.agy-tel-pct-row {',
  '  display: grid;',
  '  grid-template-columns: 44px minmax(0, 1fr) 58px;',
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
  '.agy-tel-err-box {',
  '  font-size: 11px;',
  '  padding: 6px 8px;',
  '  border-radius: 8px;',
  '  background: color-mix(in srgb, #EF4444 9%, transparent);',
  '  color: #DC2626;',
  '  word-break: break-word;',
  '  white-space: pre-wrap;',
  '}',
  '.agy-tel-heatmap {',
  '  display: grid;',
  '  grid-template-columns: repeat(10, minmax(0, 1fr));',
  '  gap: 5px;',
  '}',
  '.agy-tel-hm-cell {',
  '  aspect-ratio: 1 / 1;',
  '  border-radius: 5px;',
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
  '.agy-tel-hm-cell.lvl-1 { background: color-mix(in srgb, #3185FF 25%, transparent); }',
  '.agy-tel-hm-cell.lvl-2 { background: color-mix(in srgb, #3185FF 50%, transparent); }',
  '.agy-tel-hm-cell.lvl-3 { background: color-mix(in srgb, #3185FF 76%, transparent); }',
  '.agy-tel-hm-cell.lvl-4 { background: #3185FF; }',
  '.agy-tel-empty {',
  '  padding: 20px 16px;',
  '  text-align: center;',
  '  border-radius: 14px;',
  '  background: var(--secondary, #F1F3F7);',
  '  color: var(--muted-foreground, #6b7280);',
  '  font-size: 12px;',
  '  line-height: 1.45;',
  '}',
  '.agy-tel-empty strong { display: block; font-size: 14px; color: var(--foreground, #111827); margin-bottom: 4px; }',
  '.agy-tel-search {',
  '  width: 100%;',
  '  box-sizing: border-box;',
  '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
  '  border-radius: 10px;',
  '  background: var(--card, transparent);',
  '  color: var(--foreground, #111827);',
  '  font-size: 12px;',
  '  padding: 7px 10px;',
  '  outline: none;',
  '}',
  '.agy-tel-chips {',
  '  display: flex;',
  '  align-items: center;',
  '  gap: 5px;',
  '  flex-wrap: wrap;',
  '}',
  '.agy-tel-chip {',
  '  appearance: none;',
  '  border: 1px solid var(--border, rgba(128,128,128,0.22));',
  '  background: var(--card, transparent);',
  '  color: var(--muted-foreground, #6b7280);',
  '  border-radius: 9999px;',
  '  padding: 3px 9px;',
  '  font-size: 11px;',
  '  font-weight: 600;',
  '  cursor: pointer;',
  '}',
  '.agy-tel-chip.is-active {',
  '  border-color: color-mix(in srgb, var(--primary, #3185FF) 42%, transparent);',
  '  background: color-mix(in srgb, var(--primary, #3185FF) 14%, transparent);',
  '  color: var(--primary, #0B57D0);',
  '}',
  '.agy-tel-gantt-row {',
  '  display: grid;',
  '  grid-template-columns: 104px minmax(0, 1fr) 92px;',
  '  align-items: center;',
  '  gap: 8px;',
  '  font-size: 11px;',
  '}',
  '.agy-tel-gantt-track {',
  '  height: 8px;',
  '  border-radius: 9999px;',
  '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 14%, transparent);',
  '  overflow: hidden;',
  '}',
  '.agy-tel-gantt-fill { height: 100%; border-radius: 9999px; }',
  '.agy-tel-punch-wrap { overflow-x: auto; }',
  '.agy-tel-punch {',
  '  display: grid;',
  '  grid-template-columns: 28px repeat(24, minmax(11px, 1fr));',
  '  gap: 3px;',
  '  align-items: center;',
  '  min-width: 340px;',
  '}',
  '.agy-tel-punch-lbl { font-size: 9px; color: var(--muted-foreground, #6b7280); text-align: center; }',
  '.agy-tel-punch-cell {',
  '  aspect-ratio: 1 / 1;',
  '  border-radius: 3px;',
  '  border: 0;',
  '  padding: 0;',
  '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 12%, transparent);',
  '  cursor: pointer;',
  '}',
  '.agy-tel-punch-cell.lvl-1 { background: color-mix(in srgb, #3185FF 24%, transparent); }',
  '.agy-tel-punch-cell.lvl-2 { background: color-mix(in srgb, #3185FF 48%, transparent); }',
  '.agy-tel-punch-cell.lvl-3 { background: color-mix(in srgb, #3185FF 74%, transparent); }',
  '.agy-tel-punch-cell.lvl-4 { background: #3185FF; }',
  '.agy-tel-punch-cell.is-rl { background: #F59E0B; }',
  '.agy-tel-uptime {',
  '  display: flex;',
  '  align-items: center;',
  '  gap: 2px;',
  '  height: 14px;',
  '}',
  '.agy-tel-uptime-seg { flex: 1 1 0; height: 100%; border-radius: 3px; min-width: 2px; background: color-mix(in srgb, var(--muted-foreground, #6b7280) 16%, transparent); }',
  '.agy-tel-uptime-seg.is-ok { background: #22C55E; }',
  '.agy-tel-uptime-seg.is-deg { background: #F59E0B; }',
  '.agy-tel-uptime-seg.is-err { background: #EF4444; }',
  '.agy-tel-insight {',
  '  padding: 9px 10px;',
  '  border-radius: 10px;',
  '  border: 1px solid var(--border, rgba(128,128,128,0.16));',
  '  border-left: 3px solid var(--primary, #3185FF);',
  '  background: var(--secondary, #F1F3F7);',
  '  display: flex;',
  '  flex-direction: column;',
  '  gap: 2px;',
  '}',
  '.agy-tel-insight.is-warn { border-left-color: #F59E0B; }',
  '.agy-tel-insight.is-ok { border-left-color: #22C55E; }',
  '.agy-tel-insight.is-tip { border-left-color: #4F46E5; }',
  '.agy-tel-insight-title { font-size: 12px; font-weight: 700; color: var(--foreground, #111827); }',
  '.agy-tel-insight-detail { font-size: 11px; color: var(--muted-foreground, #6b7280); line-height: 1.4; }',
  '.agy-tel-matrix-wrap { overflow-x: auto; }',
  '.agy-tel-matrix { width: 100%; border-collapse: collapse; font-size: 12px; }',
  '.agy-tel-matrix th { text-align: left; font-size: 10px; text-transform: uppercase; color: var(--muted-foreground, #6b7280); padding: 6px 6px; border-bottom: 1px solid var(--border, rgba(128,128,128,0.18)); white-space: nowrap; }',
  '.agy-tel-matrix td { padding: 7px 6px; border-bottom: 1px solid var(--border, rgba(128,128,128,0.1)); font-variant-numeric: tabular-nums; vertical-align: middle; }',
  '.agy-tel-btn-row-sm { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-top: 4px; }',
  '.agy-tel-form-row { display: grid; grid-template-columns: 56px 1fr; align-items: center; gap: 8px; font-size: 12px; }',
  '.agy-tel-input { width: 100%; box-sizing: border-box; border: 1px solid var(--border, rgba(128,128,128,0.24)); border-radius: 8px; background: var(--card, transparent); color: var(--foreground, #111827); padding: 6px 8px; font-size: 12px; }',
  '.agy-tel-drawer-backdrop { position: fixed; inset: 0; z-index: calc(var(--agy-z-submodal, 100005) + 1); background: var(--scrim, rgba(0,0,0,0.45)); display: flex; flex-direction: column; justify-content: flex-end; align-items: center; pointer-events: auto; }',
  '.agy-tel-drawer { width: 100%; max-width: 560px; max-height: 80vh; overflow-y: auto; background: var(--popover, var(--background, #FFFFFF)); color: var(--foreground, #111827); border-top: 1px solid var(--border, rgba(128,128,128,0.22)); box-shadow: var(--gem-shadow-modal, 0 -10px 36px rgba(0, 0, 0, 0.28)); -webkit-backdrop-filter: var(--agy-amb-overlay-backdrop, none); backdrop-filter: var(--agy-amb-overlay-backdrop, none); border-radius: 18px 18px 0 0; padding: 14px; box-sizing: border-box; display: flex; flex-direction: column; gap: 10px; }',
  '@media (min-width: 960px) {',
  '  .agy-tel-scroll { padding: 0 18px 18px 18px; }',
  '  .agy-tel-obs-cols { max-width: 1320px; width: 100%; margin: 0 auto; display: flex; flex-direction: column; gap: 10px; }',
  '  .agy-tel-bento-2 { grid-template-columns: repeat(2, minmax(0, 1fr)); }',
  '  .agy-tel-bento-3 { grid-template-columns: repeat(3, minmax(0, 1fr)); }',
  '  .agy-tel-kpi-grid-4 { grid-template-columns: repeat(4, minmax(0, 1fr)); }',
  '  .agy-tel-heatmap { grid-template-columns: repeat(15, minmax(0, 1fr)); }',
  '  .agy-tel-drawer-backdrop { justify-content: center; align-items: center; }',
  '  .agy-tel-drawer { border-radius: 18px; }',
  '}'
].join('\n');

var AGY_TEL_HDR_CSS = [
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
  '.agy-tel-hdr-dot.is-streaming { background: #3185FF; animation: agyTelPulse 1.3s ease-in-out infinite; }',
  '.agy-tel-hdr-dot.is-degraded { background: #F59E0B; }',
  '.agy-tel-hdr-dot.is-error { background: #EF4444; }',
  '@keyframes agyTelPulse { 0%,100% { transform: scale(1); opacity: 1; } 50% { transform: scale(1.32); opacity: 0.65; } }',
  '.agy-tel-picker-backdrop { position: fixed; inset: 0; z-index: var(--agy-z-submodal, 100005); background: var(--scrim, rgba(0,0,0,0.42)); display: flex; flex-direction: column; justify-content: flex-end; pointer-events: auto; box-sizing: border-box; }',
  '.agy-tel-picker-sheet { background: var(--popover, var(--background, #FFFFFF)); color: var(--foreground, #111827); border-top: 1px solid var(--border, rgba(128,128,128,0.22)); box-shadow: var(--gem-shadow-modal, 0 -10px 36px rgba(0, 0, 0, 0.28)); -webkit-backdrop-filter: var(--agy-amb-overlay-backdrop, none); backdrop-filter: var(--agy-amb-overlay-backdrop, none); border-radius: 20px 20px 0 0; padding: 12px 12px calc(14px + env(safe-area-inset-bottom, 0px)) 12px; max-height: 70vh; display: flex; flex-direction: column; gap: 8px; pointer-events: auto; box-sizing: border-box; }',
  '.agy-tel-picker-hdr { display: flex; align-items: center; justify-content: space-between; padding: 2px 4px 4px 4px; flex: 0 0 auto; }',
  '.agy-tel-picker-title { font-size: 14px; font-weight: 700; color: var(--foreground, #111827); }',
  '.agy-tel-picker-list { overflow-y: auto; overscroll-behavior-y: contain; -webkit-overflow-scrolling: touch; display: flex; flex-direction: column; gap: 4px; min-height: 0; }',
  '.agy-tel-picker-opt { appearance: none; width: 100%; display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 10px 12px; border-radius: 12px; border: 1px solid transparent; background: transparent; color: var(--foreground, #111827); font-size: 13px; font-weight: 500; text-align: left; cursor: pointer; box-sizing: border-box; }',
  '.agy-tel-picker-opt.is-selected { background: color-mix(in srgb, var(--primary, #3185FF) 12%, transparent); border-color: color-mix(in srgb, var(--primary, #3185FF) 30%, transparent); color: var(--primary, #0B57D0); font-weight: 600; }',
  '.agy-tel-picker-opt-main { display: flex; align-items: center; gap: 6px; min-width: 0; overflow: hidden; }',
  '.agy-tel-picker-opt-txt { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }',
  '.agy-tel-picker-sec { font-size: 10px; font-weight: 700; letter-spacing: 0.05em; text-transform: uppercase; color: var(--muted-foreground, #6b7280); padding: 8px 6px 2px 6px; }',
  '.dark .agy-tel-live-pill, .theme-dark .agy-tel-live-pill { color: #86EFAC; }',
  '.dark .agy-tel-banner, .theme-dark .agy-tel-banner { color: #86EFAC; }',
  '.dark .agy-tel-banner.is-degraded, .theme-dark .agy-tel-banner.is-degraded { color: #FCD34D; }',
  '.dark .agy-tel-banner.is-error, .theme-dark .agy-tel-banner.is-error { color: #FCA5A5; }',
  '.dark .agy-tel-badge, .theme-dark .agy-tel-badge { color: #86EFAC; }',
  '.dark .agy-tel-badge.is-rl, .theme-dark .agy-tel-badge.is-rl { color: #FCD34D; }',
  '.dark .agy-tel-badge.is-err, .theme-dark .agy-tel-badge.is-err { color: #FCA5A5; }',
  '.dark .agy-tel-err-box, .theme-dark .agy-tel-err-box { color: #FCA5A5; }',
  '.dark .agy-tel-pill-btn.is-danger, .theme-dark .agy-tel-pill-btn.is-danger { color: #FCA5A5; }',
  '.dark .agy-tel-tooltip, .theme-dark .agy-tel-tooltip { color: #93C5FD; }'
].join('\n');

function getAgyTelCss() {
  return AGY_TEL_HDR_CSS + '\n' + AGY_TEL_COST_CSS;
}

function ensureAgyTelStyles(doc) {
  if (!doc || !doc.head) return;
  var existing = doc.getElementById(AGY_TEL_STYLE_ID);
  if (existing) {
    existing.textContent = getAgyTelCss();
    return;
  }
  var style = doc.createElement('style');
  style.id = AGY_TEL_STYLE_ID;
  style.textContent = getAgyTelCss();
  doc.head.appendChild(style);
}

function fmtTelNum(n) {
  var v = Number(n || 0);
  if (v >= 1000000000) return (v / 1000000000).toFixed(2).replace(/\.00$/, '') + 'B';
  if (v >= 1000000) return (v / 1000000).toFixed(2).replace(/\.00$/, '') + 'M';
  if (v >= 1000) return (v / 1000).toFixed(v >= 10000 ? 0 : 1).replace(/\.0$/, '') + 'K';
  return String(Math.round(v));
}

function fmtTelLat(ms) {
  var v = Number(ms || 0);
  if (v >= 1000) return (v / 1000).toFixed(2).replace(/0$/, '') + 's';
  return Math.round(v) + 'ms';
}

function fmtTelCost(usd) {
  var v = Math.max(0, Number(usd || 0));
  if (v === 0) return '$0.00';
  if (v < 0.01) return '$' + v.toFixed(4);
  return '$' + v.toFixed(2);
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

function fmtTelFullTime(tsMs) {
  var d = new Date(Number(tsMs || 0));
  if (isNaN(d.getTime())) return '--:--:--';
  var hh = String(d.getHours()).padStart(2, '0');
  var mm = String(d.getMinutes()).padStart(2, '0');
  var ss = String(d.getSeconds()).padStart(2, '0');
  return hh + ':' + mm + ':' + ss;
}

function fmtTelCountdown(ms) {
  var sec = Math.max(0, Math.ceil(Number(ms || 0) / 1000));
  if (sec >= 3600) return Math.floor(sec / 3600) + 'h ' + Math.floor((sec % 3600) / 60) + 'm';
  var m = Math.floor(sec / 60);
  var s = sec % 60;
  return (m < 10 ? '0' : '') + m + ':' + (s < 10 ? '0' : '') + s;
}

function fmtTelSlotLabel(pt, range) {
  if (pt && Number(pt.tsMs || 0) > 0) {
    var d = new Date(Number(pt.tsMs));
    if (!isNaN(d.getTime())) {
      var mm = String(d.getMinutes()).padStart(2, '0');
      var hh = String(d.getHours()).padStart(2, '0');
      var mo = String(d.getMonth() + 1).padStart(2, '0');
      var dd = String(d.getDate()).padStart(2, '0');
      if (range === '15m' || range === 'hour' || range === '6h') return hh + ':' + mm;
      if (range === 'week' || range === 'month') return mo + '/' + dd;
      return hh + ':00';
    }
  }
  return (pt && pt.label) ? String(pt.label) : '';
}

function escapeTelHtml(s) {
  return String(s || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

function loadTelCustomPrices() {
  try {
    if (typeof localStorage !== 'undefined') {
      var raw = localStorage.getItem(AGY_TEL_LS_PRICES);
      if (raw) {
        var parsed = JSON.parse(raw);
        if (parsed && typeof parsed === 'object') return parsed;
      }
    }
  } catch (_) {}
  return {};
}

function saveTelCustomPrices(obj) {
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(AGY_TEL_LS_PRICES, JSON.stringify(obj || {}));
    }
  } catch (_) {}
}

function loadTelDailyBudget() {
  try {
    if (typeof localStorage !== 'undefined') {
      var v = Number(localStorage.getItem(AGY_TEL_LS_BUDGET));
      if (isFinite(v) && v > 0) return v;
    }
  } catch (_) {}
  return 10;
}

function saveTelDailyBudget(usd) {
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(AGY_TEL_LS_BUDGET, String(Math.max(0.01, Number(usd || 10))));
    }
  } catch (_) {}
}

function loadTelSloMode() {
  try {
    if (typeof localStorage !== 'undefined') {
      var v = localStorage.getItem(AGY_TEL_LS_SLO);
      if (v === 'strict' || v === 'smart') return v;
    }
  } catch (_) {}
  return 'smart';
}

function saveTelSloMode(mode) {
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(AGY_TEL_LS_SLO, String(mode || 'smart'));
    }
  } catch (_) {}
}

function makeStackedBar4(doc, uncInTok, caTok, thinkTok, outTok) {
  var bar = doc.createElement('div');
  bar.className = 'agy-tel-stack-bar';
  var tot = Math.max(1, Number(uncInTok || 0) + Number(caTok || 0) + Number(thinkTok || 0) + Number(outTok || 0));
  var segs = [
    { cls: 'agy-tel-stack-in', v: Number(uncInTok || 0) },
    { cls: 'agy-tel-stack-ca', v: Number(caTok || 0) },
    { cls: 'agy-tel-stack-th', v: Number(thinkTok || 0) },
    { cls: 'agy-tel-stack-out', v: Number(outTok || 0) }
  ];
  segs.forEach(function (seg) {
    if (seg.v > 0) {
      var d = doc.createElement('div');
      d.className = seg.cls;
      d.style.width = Math.max(1.5, (seg.v / tot) * 100).toFixed(1) + '%';
      bar.appendChild(d);
    }
  });
  return bar;
}

function makeSparklineSvg(doc, series, height, color) {
  var h = height || 26;
  var w = 120;
  var stroke = color || '#3185FF';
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
  wrap.innerHTML = '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" preserveAspectRatio="none" style="height:' + h + 'px"><path d="' + d + '" fill="none" stroke="' + stroke + '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  return wrap.firstChild;
}

function makeScrubAreaChartCard(doc, title, series, range) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  hdr.appendChild(t);
  var data = series || [];
  var peak = 0;
  data.forEach(function (p) { if (Number(p.tokPerSec || 0) > peak) peak = Number(p.tokPerSec || 0); });
  var tip = doc.createElement('span');
  tip.className = 'agy-tel-tooltip';
  tip.textContent = peak > 0 ? ('Peak ' + peak.toFixed(1) + ' tok/s') : 'Waiting for data';
  hdr.appendChild(tip);
  card.appendChild(hdr);

  var w = 320, h = 120, padL = 30, padR = 4, padB = 18, plotTop = 8;
  var plotW = w - padL - padR;
  var plotH = h - padB - plotTop;
  var maxV = Math.max(10, Math.ceil(peak * 1.2));
  var maxTtft = 100;
  data.forEach(function (p) { if (Number(p.ttftMs || 0) > maxTtft) maxTtft = Number(p.ttftMs || 0); });
  var pts = [];
  var tpsPts = [];
  if (data.length >= 2) {
    for (var i = 0; i < data.length; i++) {
      var x = padL + (i / (data.length - 1)) * plotW;
      var y = plotTop + plotH - ((Number(data[i].tokPerSec || 0) / maxV) * plotH);
      pts.push([x, y]);
      var ty = plotTop + plotH - ((Number(data[i].ttftMs || 0) / maxTtft) * plotH);
      tpsPts.push([x, ty]);
    }
  } else {
    pts = [[padL, plotTop + plotH], [w - padR, plotTop + plotH]];
    tpsPts = [[padL, plotTop + plotH], [w - padR, plotTop + plotH]];
  }
  var lineD = pts.map(function (p, idx) { return (idx === 0 ? 'M' : 'L') + p[0].toFixed(1) + ',' + p[1].toFixed(1); }).join(' ');
  var areaD = lineD + ' L' + (w - padR) + ',' + (plotTop + plotH) + ' L' + padL + ',' + (plotTop + plotH) + ' Z';
  var ttftD = tpsPts.map(function (p, idx) { return (idx === 0 ? 'M' : 'L') + p[0].toFixed(1) + ',' + p[1].toFixed(1); }).join(' ');

  var yTicks = '<text x="' + (padL - 4) + '" y="' + (plotTop + 3) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">' + Math.round(maxV) + '</text>' +
    '<text x="' + (padL - 4) + '" y="' + (plotTop + plotH / 2 + 3).toFixed(1) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">' + Math.round(maxV / 2) + '</text>' +
    '<text x="' + (padL - 4) + '" y="' + (plotTop + plotH + 1).toFixed(1) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">0</text>';

  var xTicks = '';
  if (data.length >= 2) {
    var picks = [0, Math.floor((data.length - 1) / 3), Math.floor(((data.length - 1) * 2) / 3), data.length - 1];
    picks.forEach(function (idx) {
      var px = padL + (idx / (data.length - 1)) * plotW;
      var anchor = idx === 0 ? 'start' : (idx === data.length - 1 ? 'end' : 'middle');
      xTicks += '<text x="' + px.toFixed(1) + '" y="' + (h - 3) + '" text-anchor="' + anchor + '" fill="currentColor" opacity="0.55" font-size="8.5">' + escapeTelHtml(fmtTelSlotLabel(data[idx], range)) + '</text>';
    });
  }
  var gradId = 'agyTelGrad_' + (++agyTelSvgUid);
  var svgWrap = doc.createElement('div');
  svgWrap.innerHTML =
    '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" style="height:120px">' +
    '<defs><linearGradient id="' + gradId + '" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="#3185FF" stop-opacity="0.30"/><stop offset="100%" stop-color="#3185FF" stop-opacity="0.01"/></linearGradient></defs>' +
    '<line x1="' + padL + '" y1="' + plotTop + '" x2="' + (w - padR) + '" y2="' + plotTop + '" stroke="currentColor" opacity="0.09" stroke-dasharray="3,3"/>' +
    '<line x1="' + padL + '" y1="' + (plotTop + plotH / 2).toFixed(1) + '" x2="' + (w - padR) + '" y2="' + (plotTop + plotH / 2).toFixed(1) + '" stroke="currentColor" opacity="0.09" stroke-dasharray="3,3"/>' +
    '<line x1="' + padL + '" y1="' + (plotTop + plotH).toFixed(1) + '" x2="' + (w - padR) + '" y2="' + (plotTop + plotH).toFixed(1) + '" stroke="currentColor" opacity="0.14"/>' +
    '<path d="' + areaD + '" fill="url(#' + gradId + ')"/>' +
    '<path d="' + ttftD + '" fill="none" stroke="#F59E0B" stroke-width="1.4" stroke-dasharray="3,3" opacity="0.8"/>' +
    '<path d="' + lineD + '" fill="none" stroke="#3185FF" stroke-width="2.2" stroke-linejoin="round"/>' +
    '<line class="agy-tel-scrub-line" x1="' + padL + '" y1="' + plotTop + '" x2="' + padL + '" y2="' + (plotTop + plotH) + '" stroke="currentColor" stroke-width="1" stroke-dasharray="3,2" opacity="0"/>' +
    '<circle class="agy-tel-scrub-dot" cx="' + padL + '" cy="' + (plotTop + plotH) + '" r="3.5" fill="#3185FF" stroke="#fff" stroke-width="1.5" opacity="0"/>' +
    yTicks + xTicks +
    '</svg>';
  var svg = svgWrap.firstChild;
  if (data.length >= 2) {
    var scrubLine = svg.querySelector('.agy-tel-scrub-line');
    var scrubDot = svg.querySelector('.agy-tel-scrub-dot');
    var updateScrub = function (ev) {
      try {
        var rect = svg.getBoundingClientRect();
        if (!rect || rect.width <= 0) return;
        var clientX = ev.touches && ev.touches[0] ? ev.touches[0].clientX : ev.clientX;
        var svgX = ((clientX - rect.left) / rect.width) * w;
        var norm = Math.max(0, Math.min(1, (svgX - padL) / plotW));
        var idx = Math.round(norm * (data.length - 1));
        var pt = data[idx];
        var p = pts[idx];
        if (scrubLine && scrubDot && p) {
          scrubLine.setAttribute('x1', p[0].toFixed(1));
          scrubLine.setAttribute('x2', p[0].toFixed(1));
          scrubLine.setAttribute('opacity', '0.45');
          scrubDot.setAttribute('cx', p[0].toFixed(1));
          scrubDot.setAttribute('cy', p[1].toFixed(1));
          scrubDot.setAttribute('opacity', '1');
        }
        tip.textContent = fmtTelSlotLabel(pt, range) + ' · ' + Number(pt.tokPerSec || 0).toFixed(1) + ' tok/s · TTFT ' + fmtTelLat(pt.ttftMs);
      } catch (_) {}
    };
    svg.addEventListener('pointerdown', updateScrub);
    svg.addEventListener('pointermove', function (ev) { if (ev.buttons || ev.pointerType === 'touch') updateScrub(ev); });
    svg.addEventListener('touchmove', updateScrub, { passive: true });
  }
  card.appendChild(svg);
  return card;
}

function makeTokenBreakdownChartCard(doc, title, series, range, chartMode, trimIdle, onToggle) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  hdr.appendChild(t);

  var ctrls = doc.createElement('div');
  ctrls.className = 'agy-tel-seg';
  [
    { id: 'linear', label: 'Linear' },
    { id: 'log', label: 'Log' },
    { id: 'pct', label: '100%' }
  ].forEach(function (m) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn' + ((chartMode || 'log') === m.id ? ' is-active' : '');
    b.textContent = m.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (typeof onToggle === 'function') onToggle(m.id, trimIdle);
    });
    ctrls.appendChild(b);
  });
  hdr.appendChild(ctrls);
  card.appendChild(hdr);

  var legRow = doc.createElement('div');
  legRow.className = 'agy-tel-card-hdr';
  var leg = doc.createElement('div');
  leg.className = 'agy-tel-legend';
  leg.innerHTML =
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#3185FF"></span>Uncached In</span>' +
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#7C3AED"></span>Cache</span>' +
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#F59E0B"></span>Thinking</span>' +
    '<span class="agy-tel-leg-item"><span class="agy-tel-leg-dot" style="background:#0D9488"></span>Output</span>';
  legRow.appendChild(leg);
  var trimBtn = doc.createElement('button');
  trimBtn.type = 'button';
  trimBtn.className = 'agy-tel-chip' + (trimIdle ? ' is-active' : '');
  trimBtn.textContent = 'Trim Idle';
  trimBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    if (typeof onToggle === 'function') onToggle(chartMode || 'log', !trimIdle);
  });
  legRow.appendChild(trimBtn);
  card.appendChild(legRow);
  var slotTip = doc.createElement('span');
  slotTip.className = 'agy-tel-kpi-sub';
  card.appendChild(slotTip);

  var bars = (series || []).slice();
  if (trimIdle) {
    var nonZero = bars.filter(function (b) {
      return Number(b.totalTokens || 0) > 0 || Number(b.requestCount || 0) > 0;
    });
    if (nonZero.length >= 2) bars = nonZero;
  }
  var maxSum = 1;
  bars.forEach(function (b) {
    var uIn = Number(b.uncachedInputTokens != null ? b.uncachedInputTokens : b.inputTokens || 0);
    var ca = Number(b.cachedTokens || 0);
    var th = Number(b.reasoningTokens || 0);
    var out = Number(b.outputTokens || 0);
    var sum = chartMode === 'pct' ? 100 : (uIn + ca + th + out);
    if (sum > maxSum) maxSum = sum;
  });
  var mode = chartMode || 'log';
  var scaleVal = function (segSum) {
    if (segSum <= 0) return 0;
    if (mode === 'pct') return segSum;
    if (mode === 'log') return Math.log10(segSum + 1) / Math.log10(maxSum + 1) * 100;
    return (segSum / maxSum) * 100;
  };

  var chart = doc.createElement('div');
  chart.style.cssText = 'display:flex;gap:3px;height:118px;padding-top:6px;';
  var axis = doc.createElement('div');
  axis.style.cssText = 'width:28px;display:flex;flex-direction:column;justify-content:space-between;font-size:8.5px;color:var(--muted-foreground,#6b7280);padding-bottom:15px;text-align:right;';
  if (mode === 'pct') {
    axis.innerHTML = '<span>100%</span><span>50%</span><span>0%</span>';
  } else {
    axis.innerHTML = '<span>' + fmtTelNum(maxSum) + '</span><span>' + fmtTelNum(maxSum / 2) + '</span><span>0</span>';
  }
  chart.appendChild(axis);

  var cols = doc.createElement('div');
  cols.style.cssText = 'flex:1 1 auto;display:flex;align-items:flex-end;gap:2px;min-width:0;';
  var step = Math.max(1, Math.ceil(bars.length / 6));
  bars.forEach(function (b, idx) {
    var uIn = Number(b.uncachedInputTokens != null ? b.uncachedInputTokens : (b.inputTokens || 0));
    var ca = Number(b.cachedTokens || 0);
    var th = Number(b.reasoningTokens || 0);
    var out = Number(b.outputTokens || 0);
    var tot = uIn + ca + th + out;
    var col = doc.createElement('button');
    col.type = 'button';
    col.title = fmtTelSlotLabel(b, range) + ' · Uncached ' + fmtTelNum(uIn) + ' · Cache ' + fmtTelNum(ca) + ' · Think ' + fmtTelNum(th) + ' · Out ' + fmtTelNum(out) + ' · ' + fmtTelCost(b.estCostUsd);
    col.style.cssText = 'appearance:none;border:0;background:transparent;padding:0;flex:1 1 0;display:flex;flex-direction:column;justify-content:flex-end;align-items:center;height:100%;cursor:pointer;min-width:0;';
    var hPct = tot > 0 ? Math.max(8, scaleVal(tot)) : 2;
    var box = doc.createElement('div');
    box.style.cssText = 'width:100%;max-width:16px;border-radius:4px 4px 2px 2px;overflow:hidden;display:flex;flex-direction:column-reverse;height:' + Math.min(100, hPct).toFixed(1) + '%;';
    if (tot <= 0) {
      box.style.background = 'color-mix(in srgb, var(--muted-foreground, #6b7280) 18%, transparent)';
    } else {
      [['#3185FF', uIn], ['#7C3AED', ca], ['#F59E0B', th], ['#0D9488', out]].forEach(function (pair) {
        if (pair[1] > 0) {
          var d = doc.createElement('div');
          d.style.cssText = 'background:' + pair[0] + ';width:100%;height:' + Math.max(4, (pair[1] / tot) * 100).toFixed(1) + '%;';
          box.appendChild(d);
        }
      });
    }
    var lbl = doc.createElement('span');
    lbl.style.cssText = 'font-size:8.5px;color:var(--muted-foreground,#6b7280);margin-top:3px;height:11px;white-space:nowrap;overflow:hidden;';
    lbl.textContent = (idx % step === 0 || idx === bars.length - 1) ? fmtTelSlotLabel(b, range) : '';
    col.addEventListener('click', function (ev) {
      ev.stopPropagation();
      slotTip.textContent = fmtTelSlotLabel(b, range) + ' · In ' + fmtTelNum(uIn) + ' · Cache ' + fmtTelNum(ca) + ' · Think ' + fmtTelNum(th) + ' · Out ' + fmtTelNum(out) + ' · ' + fmtTelCost(b.estCostUsd);
    });
    col.appendChild(box);
    col.appendChild(lbl);
    cols.appendChild(col);
  });
  chart.appendChild(cols);
  card.appendChild(chart);
  return card;
}

function makeMultiLineChartCard(doc, title, entities, series, entityKind, range) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  card.appendChild(t);
  var topModels = (entities || []).slice(0, 4);
  if (!topModels.length) {
    var empty = doc.createElement('div');
    empty.className = 'agy-tel-kpi-sub';
    empty.textContent = 'No ' + (entityKind === 'accounts' ? 'account' : 'model') + ' throughput data in this range yet.';
    card.appendChild(empty);
    return card;
  }
  var leg = doc.createElement('div');
  leg.className = 'agy-tel-legend';
  topModels.forEach(function (m, idx) {
    var col = AGY_TEL_COLORS.lines[idx % AGY_TEL_COLORS.lines.length];
    var sp = doc.createElement('span');
    sp.className = 'agy-tel-leg-item';
    var disp = entityKind === 'accounts' ? (m.accountLabel || m.accountId || 'Unknown') : (m.modelLabel || m.modelId || 'Unknown');
    sp.innerHTML = '<span class="agy-tel-leg-dot" style="background:' + col + '"></span>' + escapeTelHtml(disp) + ' (' + Number(m.decodeTokPerSec || m.tokPerSec || 0).toFixed(0) + ')';
    leg.appendChild(sp);
  });
  card.appendChild(leg);

  var w = 320, h = 116, padL = 28, padR = 4, padB = 18, top = 6, plotW = w - padL - padR, plotH = h - padB - top;
  var maxV = 10;
  topModels.forEach(function (m) {
    (m.seriesTps || []).forEach(function (v) { if (Number(v || 0) > maxV) maxV = Number(v || 0); });
  });
  maxV = Math.ceil(maxV * 1.15);
  var paths = '';
  topModels.forEach(function (m, mIdx) {
    var vals = m.seriesTps || [];
    if (vals.length < 2) return;
    var d = vals.map(function (v, i) {
      var x = padL + (i / (vals.length - 1)) * plotW;
      var y = top + plotH - ((Number(v || 0) / maxV) * plotH);
      return (i === 0 ? 'M' : 'L') + x.toFixed(1) + ',' + y.toFixed(1);
    }).join(' ');
    paths += '<path d="' + d + '" fill="none" stroke="' + AGY_TEL_COLORS.lines[mIdx % AGY_TEL_COLORS.lines.length] + '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>';
  });
  var ticks = '<text x="' + (padL - 4) + '" y="' + (top + 3) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">' + Math.round(maxV) + '</text>' +
    '<text x="' + (padL - 4) + '" y="' + (top + plotH / 2 + 3).toFixed(1) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">' + Math.round(maxV / 2) + '</text>' +
    '<text x="' + (padL - 4) + '" y="' + (top + plotH + 1).toFixed(1) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">0</text>';
  if (series && series.length >= 2) {
    [0, Math.floor((series.length - 1) / 2), series.length - 1].forEach(function (idx) {
      var px = padL + (idx / (series.length - 1)) * plotW;
      var anchor = idx === 0 ? 'start' : (idx === series.length - 1 ? 'end' : 'middle');
      ticks += '<text x="' + px.toFixed(1) + '" y="' + (h - 2) + '" text-anchor="' + anchor + '" fill="currentColor" opacity="0.55" font-size="8.5">' + escapeTelHtml(fmtTelSlotLabel(series[idx], range)) + '</text>';
    });
  }
  var wrap = doc.createElement('div');
  wrap.innerHTML = '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" style="height:116px"><line x1="' + padL + '" y1="' + (top + plotH).toFixed(1) + '" x2="' + (w - padR) + '" y2="' + (top + plotH).toFixed(1) + '" stroke="currentColor" opacity="0.14"/>' + paths + ticks + '</svg>';
  card.appendChild(wrap.firstChild);
  return card;
}

function makeParetoScatterCard(doc, entities, mode, onModeChange) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = mode === 'cost_speed' ? 'Cost vs Speed Benchmark' : 'Speed vs Latency Pareto';
  hdr.appendChild(t);
  var seg = doc.createElement('div');
  seg.className = 'agy-tel-seg';
  [{ id: 'speed_lat', label: 'Speed/Lat' }, { id: 'cost_speed', label: 'Cost/Speed' }].forEach(function (opt) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn' + (mode === opt.id ? ' is-active' : '');
    b.textContent = opt.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (typeof onModeChange === 'function') onModeChange(opt.id);
    });
    seg.appendChild(b);
  });
  hdr.appendChild(seg);
  card.appendChild(hdr);
  var list = (entities || []).slice(0, 6);
  if (!list.length) {
    var emp = doc.createElement('div');
    emp.className = 'agy-tel-kpi-sub';
    emp.textContent = 'No benchmark data yet.';
    card.appendChild(emp);
    return card;
  }
  var w = 320, h = 120, padL = 34, padR = 10, padB = 20, top = 10, plotW = w - padL - padR, plotH = h - padB - top;
  var maxX = 1, maxY = 1;
  list.forEach(function (e) {
    var dec = Number(e.decodeTokPerSec || e.tokPerSec || 0);
    var lat = Number(e.avgLatencyMs || 1);
    var costPerM = e.totalTokens > 0 ? (Number(e.estCostUsd || 0) / Number(e.totalTokens)) * 1e6 : 0;
    if (mode === 'cost_speed') { if (costPerM > maxX) maxX = costPerM; if (dec > maxY) maxY = dec; }
    else { if (dec > maxX) maxX = dec; if (lat > maxY) maxY = lat; }
  });
  maxX = Math.max(1, Math.ceil(maxX * 1.15));
  maxY = Math.max(1, Math.ceil(maxY * 1.15));
  var dots = '';
  var xLbl = mode === 'cost_speed' ? '$/1M' : 'tok/s';
  var yLbl = mode === 'cost_speed' ? 'tok/s' : 'Lat';
  dots = '<rect x="' + (padL + plotW * 0.55).toFixed(1) + '" y="' + top + '" width="' + (plotW * 0.45).toFixed(1) + '" height="' + (plotH * 0.42).toFixed(1) + '" rx="4" fill="#22C55E" opacity="0.12"/>';
  list.forEach(function (e, idx) {
    var dec = Number(e.decodeTokPerSec || e.tokPerSec || 0);
    var lat = Number(e.avgLatencyMs || 0);
    var costPerM = e.totalTokens > 0 ? (Number(e.estCostUsd || 0) / Number(e.totalTokens)) * 1e6 : 0;
    var xVal = mode === 'cost_speed' ? costPerM : dec;
    var yVal = mode === 'cost_speed' ? dec : lat;
    var cx = padL + (xVal / maxX) * plotW;
    var cy = top + plotH - (yVal / maxY) * plotH;
    var col = AGY_TEL_COLORS.lines[idx % AGY_TEL_COLORS.lines.length];
    var lbl = (e.modelLabel || e.accountLabel || e.modelId || e.accountId || '').slice(0, 12);
    dots += '<circle cx="' + cx.toFixed(1) + '" cy="' + cy.toFixed(1) + '" r="4.5" fill="' + col + '" opacity="0.92"/>';
    dots += '<text x="' + (cx + 6).toFixed(1) + '" y="' + (cy + 3).toFixed(1) + '" fill="currentColor" opacity="0.72" font-size="8">' + escapeTelHtml(lbl) + '</text>';
  });
  var svgHtml = '<svg class="agy-tel-svg" viewBox="0 0 ' + w + ' ' + h + '" style="height:120px">' +
    '<line x1="' + padL + '" y1="' + (top + plotH) + '" x2="' + (w - padR) + '" y2="' + (top + plotH) + '" stroke="currentColor" opacity="0.16"/>' +
    '<line x1="' + padL + '" y1="' + top + '" x2="' + padL + '" y2="' + (top + plotH) + '" stroke="currentColor" opacity="0.16"/>' +
    dots +
    '<text x="' + (padL - 3) + '" y="' + (top + 8) + '" text-anchor="end" fill="currentColor" opacity="0.5" font-size="8">' + Math.round(maxY) + '</text>' +
    '<text x="' + padL + '" y="' + (h - 4) + '" fill="currentColor" opacity="0.55" font-size="8">' + xLbl + '</text>' +
    '<text x="' + (w - padR) + '" y="' + (h - 4) + '" text-anchor="end" fill="currentColor" opacity="0.55" font-size="8">Y: ' + yLbl + '</text>' +
    '</svg>';
  var wrap = doc.createElement('div');
  wrap.innerHTML = svgHtml;
  card.appendChild(wrap.firstChild);
  return card;
}

function makeGanttWaterfall(doc, rec) {
  var wrap = doc.createElement('div');
  wrap.style.cssText = 'display:flex;flex-direction:column;gap:5px;margin-top:4px;';
  var tot = Math.max(1, Number(rec.totalLatencyMs || 1));
  var dns = Math.max(0, Number(rec.dnsAuthMs || 0));
  var upload = Math.max(0, Number(rec.uploadQueueMs || 0));
  var ttft = Math.max(0, Number(rec.ttftMs || 0));
  var prefill = Math.max(0, ttft - dns - upload);
  var think = Math.max(0, Math.min(Number(rec.thinkingMs || 0), Number(rec.streamMs || 0)));
  var decode = Math.max(0, Number(rec.streamMs || 0) - think);
  var itps = Number(rec.prefillTokPerSec || 0);
  var otps = Number(rec.decodeTokPerSec || 0);
  var stages = [
    { name: 'DNS + TLS', ms: dns, color: '#94A3B8', note: dns > 0 ? '' : '0ms' },
    { name: 'Upload/Queue', ms: upload, color: '#60A5FA', note: upload > 0 ? '' : '0ms' },
    { name: 'Prefill (TTFT)', ms: prefill, color: '#3185FF', note: itps > 0 ? (fmtTelNum(itps) + '/s') : '' },
    { name: 'Thinking', ms: think, color: '#F59E0B', note: Number(rec.reasoningTokens || 0) > 0 ? (fmtTelNum(rec.reasoningTokens) + ' tok') : '' },
    { name: 'Decode Stream', ms: decode, color: '#0D9488', note: otps > 0 ? (Math.round(otps) + ' tok/s') : 'burst' }
  ];
  stages.forEach(function (st) {
    var row = doc.createElement('div');
    row.className = 'agy-tel-gantt-row';
    var pct = Math.min(100, (st.ms / tot) * 100);
    row.innerHTML =
      '<span class="agy-tel-ellipsis" style="color:var(--muted-foreground,#6b7280)">' + st.name + '</span>' +
      '<div class="agy-tel-gantt-track"><div class="agy-tel-gantt-fill" style="width:' + Math.max(st.ms > 0 ? 3 : 0, pct).toFixed(1) + '%;background:' + st.color + '"></div></div>' +
      '<span style="text-align:right;font-weight:600;font-variant-numeric:tabular-nums">' + fmtTelLat(st.ms) + (st.note ? (' · ' + st.note) : '') + '</span>';
    wrap.appendChild(row);
  });
  return wrap;
}

function makeContextHistogramCard(doc, hist) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = 'Context Size Distribution';
  card.appendChild(t);
  var buckets = hist || [];
  var maxC = 1;
  buckets.forEach(function (b) { if (Number(b.count || 0) > maxC) maxC = Number(b.count || 0); });
  var grid = doc.createElement('div');
  grid.style.cssText = 'display:flex;align-items:flex-end;gap:6px;height:88px;padding-top:4px;';
  buckets.forEach(function (b) {
    var cnt = Number(b.count || 0);
    var col = doc.createElement('div');
    col.style.cssText = 'flex:1 1 0;display:flex;flex-direction:column;justify-content:flex-end;align-items:center;height:100%;min-width:0;';
    var bar = doc.createElement('div');
    bar.style.cssText = 'width:100%;max-width:28px;border-radius:5px 5px 2px 2px;background:color-mix(in srgb, #3185FF 78%, transparent);height:' + (cnt > 0 ? Math.max(10, (cnt / maxC) * 76) : 3) + '%;';
    var num = doc.createElement('span');
    num.style.cssText = 'font-size:10px;font-weight:700;margin-bottom:2px;color:var(--foreground,#111827)';
    num.textContent = cnt > 0 ? String(cnt) : '';
    var lbl = doc.createElement('span');
    lbl.style.cssText = 'font-size:9px;color:var(--muted-foreground,#6b7280);margin-top:3px;white-space:nowrap;';
    lbl.textContent = b.label || '';
    bar.title = (b.label || '') + ': ' + cnt + ' req · Avg TTFT ' + fmtTelLat(b.avgTtftMs);
    col.appendChild(num);
    col.appendChild(bar);
    col.appendChild(lbl);
    grid.appendChild(col);
  });
  card.appendChild(grid);
  return card;
}

function makeActivityMatrixCard(doc, snap, state, cb) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var title = doc.createElement('span');
  title.className = 'agy-tel-card-title';
  title.textContent = state.matrixMode === 'punchcard' ? 'Activity Punchcard (7×24)' : 'Activity Heatmap (30 Days)';
  hdr.appendChild(title);

  var triggerChange = function () {
    if (typeof cb === 'function') cb();
    else if (cb && typeof cb.onChange === 'function') cb.onChange();
  };
  var modeSeg = doc.createElement('div');
  modeSeg.className = 'agy-tel-seg';
  [{ id: 'heatmap', label: '30d' }, { id: 'punchcard', label: '7×24' }].forEach(function (o) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn' + (state.matrixMode === o.id ? ' is-active' : '');
    b.textContent = o.label;
    b.addEventListener('click', function (ev) { ev.stopPropagation(); state.matrixMode = o.id; triggerChange(); });
    modeSeg.appendChild(b);
  });
  hdr.appendChild(modeSeg);
  card.appendChild(hdr);

  var metricSeg = doc.createElement('div');
  metricSeg.className = 'agy-tel-chips';
  [{ id: 'requests', label: 'Requests' }, { id: 'tokens', label: 'Tokens' }, { id: 'cost', label: 'Cost' }, { id: 'errors', label: 'Errors' }].forEach(function (m) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-chip' + ((state.matrixMetric || 'requests') === m.id ? ' is-active' : '');
    b.textContent = m.label;
    b.addEventListener('click', function (ev) { ev.stopPropagation(); state.matrixMetric = m.id; triggerChange(); });
    metricSeg.appendChild(b);
  });
  card.appendChild(metricSeg);

  var metric = state.matrixMetric || 'requests';
  if (state.matrixMode === 'punchcard') {
    var cells = snap.punchcard || [];
    var cellMap = {};
    var maxV = 1;
    cells.forEach(function (c) {
      var k = Number(c.dow) * 100 + Number(c.hour);
      cellMap[k] = c;
      var v = metric === 'tokens' ? Number(c.totalTokens || 0) : metric === 'errors' ? Number(c.errorCount || 0) : Number(c.requestCount || 0);
      if (v > maxV) maxV = v;
    });
    var wrap = doc.createElement('div');
    wrap.className = 'agy-tel-punch-wrap';
    var grid = doc.createElement('div');
    grid.className = 'agy-tel-punch';
    var dayNames = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
    // dow map 0=Sun..6=Sat -> display Mon..Sun
    var order = [1, 2, 3, 4, 5, 6, 0];
    var head = doc.createElement('span');
    head.className = 'agy-tel-punch-lbl';
    head.textContent = '';
    grid.appendChild(head);
    for (var hr = 0; hr < 24; hr++) {
      var hl = doc.createElement('span');
      hl.className = 'agy-tel-punch-lbl';
      hl.textContent = (hr % 3 === 0) ? String(hr) : '';
      grid.appendChild(hl);
    }
    order.forEach(function (dow, di) {
      var dl = doc.createElement('span');
      dl.className = 'agy-tel-punch-lbl';
      dl.textContent = dayNames[di];
      grid.appendChild(dl);
      for (var h = 0; h < 24; h++) {
        var c = cellMap[dow * 100 + h];
        var btn = doc.createElement('button');
        btn.type = 'button';
        var v = !c ? 0 : (metric === 'tokens' ? Number(c.totalTokens || 0) : metric === 'errors' ? Number(c.errorCount || 0) : Number(c.requestCount || 0));
        var lvl = v <= 0 ? 0 : Math.min(4, Math.max(1, Math.ceil((v / maxV) * 4)));
        btn.className = 'agy-tel-punch-cell' + (lvl > 0 ? (' lvl-' + lvl) : '') + (c && c.rateLimitCount > 0 ? ' is-rl' : '');
        btn.title = dayNames[di] + ' ' + (h < 10 ? '0' : '') + h + ':00 · ' + (c ? c.requestCount : 0) + ' req · ' + fmtTelNum(c ? c.totalTokens : 0) + ' tok' + (c && c.rateLimitCount > 0 ? (' · ' + c.rateLimitCount + ' 429') : '');
        (function (dayDow, hourVal) {
          btn.addEventListener('click', function (ev) {
            ev.stopPropagation();
            if (cb.onPunchClick) cb.onPunchClick(dayDow, hourVal);
          });
        })(dow, h);
        grid.appendChild(btn);
      }
    });
    wrap.appendChild(grid);
    card.appendChild(wrap);
  } else {
    var hmDays = snap.heatmap || [];
    var maxV2 = 1;
    hmDays.forEach(function (d) {
      var v = metric === 'tokens' ? Number(d.totalTokens || 0) : metric === 'cost' ? Number(d.estCostUsd || 0) : metric === 'errors' ? Number(d.errorCount || 0) : Number(d.requestCount || 0);
      if (v > maxV2) maxV2 = v;
    });
    var hmGrid = doc.createElement('div');
    hmGrid.className = 'agy-tel-heatmap';
    hmDays.forEach(function (d) {
      var v = metric === 'tokens' ? Number(d.totalTokens || 0) : metric === 'cost' ? Number(d.estCostUsd || 0) : metric === 'errors' ? Number(d.errorCount || 0) : Number(d.requestCount || 0);
      var lvl = metric === 'requests' ? Number(d.level || 0) : (v <= 0 ? 0 : Math.min(4, Math.max(1, Math.ceil((v / maxV2) * 4))));
      var cell = doc.createElement('button');
      cell.type = 'button';
      cell.className = 'agy-tel-hm-cell' + (lvl > 0 ? (' lvl-' + lvl) : '') + (state.selectedHmDate === d.date ? ' is-selected' : '');
      cell.title = d.date + ' · ' + (d.requestCount || 0) + ' req · ' + fmtTelNum(d.totalTokens || 0) + ' tok · ' + fmtTelCost(d.estCostUsd);
      cell.addEventListener('click', function (ev) {
        ev.stopPropagation();
        state.selectedHmDate = (state.selectedHmDate === d.date) ? '' : d.date;
        if (cb.onHmClick) cb.onHmClick(d.date);
      });
      hmGrid.appendChild(cell);
    });
    card.appendChild(hmGrid);
    if (state.selectedHmDate) {
      var selDay = null;
      for (var di = 0; di < hmDays.length; di++) {
        if (hmDays[di] && hmDays[di].date === state.selectedHmDate) { selDay = hmDays[di]; break; }
      }
      if (selDay) {
        var dayInfo = doc.createElement('div');
        dayInfo.className = 'agy-tel-kpi-sub';
        dayInfo.textContent = selDay.date + ' · ' + (selDay.requestCount || 0) + ' req · ' + fmtTelNum(selDay.totalTokens || 0) + ' tok · ' + fmtTelCost(selDay.estCostUsd) + ' · ' + (selDay.errorCount || 0) + ' err';
        card.appendChild(dayInfo);
      }
    }
  }
  return card;
}

function makeUptimeStrip(doc, slots) {
  var arr = slots || [];
  var strip = doc.createElement('div');
  strip.className = 'agy-tel-uptime';
  if (!arr.length) {
    for (var i = 0; i < 24; i++) {
      var s0 = doc.createElement('div');
      s0.className = 'agy-tel-uptime-seg';
      strip.appendChild(s0);
    }
    return strip;
  }
  arr.forEach(function (code) {
    var seg = doc.createElement('div');
    var c = Number(code || 0);
    seg.className = 'agy-tel-uptime-seg' + (c === 1 ? ' is-ok' : (c === 2 ? ' is-deg' : (c === 3 ? ' is-err' : '')));
    strip.appendChild(seg);
  });
  return strip;
}

function makeRingGaugeSvg(doc, pct, primaryText, subText, color) {
  var wrap = doc.createElement('div');
  wrap.style.cssText = 'display:flex;align-items:center;gap:12px;';
  var clamped = Math.max(0, Math.min(100, Number(pct || 0)));
  var r = 28, circ = 2 * Math.PI * r;
  var dash = (clamped / 100) * circ;
  var col = color || '#3185FF';
  wrap.innerHTML =
    '<svg width="72" height="72" viewBox="0 0 72 72" style="flex:0 0 72px">' +
    '<circle cx="36" cy="36" r="' + r + '" fill="none" stroke="currentColor" stroke-opacity="0.14" stroke-width="7"/>' +
    '<circle cx="36" cy="36" r="' + r + '" fill="none" stroke="' + col + '" stroke-width="7" stroke-linecap="round" stroke-dasharray="' + dash.toFixed(1) + ' ' + circ.toFixed(1) + '" transform="rotate(-90 36 36)"/>' +
    '<text x="36" y="40" text-anchor="middle" fill="currentColor" font-size="13" font-weight="700">' + Math.round(clamped) + '%</text>' +
    '</svg>' +
    '<div style="min-width:0"><div style="font-size:14px;font-weight:700;color:var(--foreground,#111827)">' + escapeTelHtml(primaryText || '') + '</div>' +
    '<div class="agy-tel-kpi-sub">' + escapeTelHtml(subText || '') + '</div></div>';
  return wrap;
}

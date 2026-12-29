/**
 * patches/gemini_ui/hybrid_mode.js - Concept 2 (Single model | Hybrid)
 * segmented mode switcher overlay for [data-testid="model-selector-panel"].
 *
 * Keeps upstream single-model rows untouched while hiding the colliding
 * [data-testid="model-selector-orchestrator"] row and upstream role-badge
 * submenu. Never mutates or reparents React-owned DOM nodes.
 */
'use strict';

var AGY_HM_STYLE_ID = 'agy-hm-style';
var AGY_HM_PANEL_SEL = '[data-testid="model-selector-panel"]';
var AGY_HM_ORCH_SEL = '[data-testid="model-selector-panel"] [data-testid="model-selector-orchestrator"]';

var agyHmState = {
  installed: false,
  doc: null,
  observer: null,
  rafId: 0,
  panelPresent: false,
  lastPanel: null,
  mode: 'single', // 'single' | 'hybrid' | 'pick'
  pickRole: 'planner', // 'planner' | 'executor'
  draft: {
    initialized: false,
    plannerValue: 0,
    executorValue: 0
  },
  statusMsg: '',
  statusKind: '', // '' | 'info' | 'err'
  busy: false,
  suppressCloseTick: 0
};

function getAgyHmCss() {
  return [
    AGY_HM_ORCH_SEL + ' {',
    '  display: none !important;',
    '}',
    AGY_HM_PANEL_SEL + '[data-agy-hm-active="1"] {',
    '  position: relative !important;',
    '}',
    '.agy-hm-seg-wrap {',
    '  flex: 0 0 auto;',
    '  padding: 6px 8px 8px 8px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-seg {',
    '  display: grid;',
    '  grid-template-columns: 1fr 1fr;',
    '  gap: 4px;',
    '  padding: 4px;',
    '  border-radius: 14px;',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 12%, var(--card, #ffffff));',
    '  border: 1px solid var(--border, rgba(128,128,128,0.22));',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-seg-btn {',
    '  appearance: none;',
    '  min-height: 44px;',
    '  padding: 8px 10px;',
    '  border-radius: 10px;',
    '  border: 1px solid transparent;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 13px;',
    '  font-weight: 500;',
    '  line-height: 1.2;',
    '  cursor: pointer;',
    '  transition: background-color 140ms ease, color 140ms ease, border-color 140ms ease;',
    '}',
    '.agy-hm-seg-btn.is-active {',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  border-color: var(--border, rgba(128,128,128,0.28));',
    '  font-weight: 600;',
    '}',
    '.agy-hm-footer {',
    '  flex: 0 0 auto;',
    '  border-top: 1px solid var(--border, rgba(128,128,128,0.18));',
    '  padding: 4px 8px 2px 8px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-footer-btn {',
    '  appearance: none;',
    '  width: 100%;',
    '  min-height: 44px;',
    '  padding: 8px 12px;',
    '  border: 0;',
    '  border-radius: 10px;',
    '  background: transparent;',
    '  color: var(--primary, #2563eb);',
    '  font-size: 13px;',
    '  font-weight: 600;',
    '  text-align: center;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-footer-btn:active {',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, transparent);',
    '}',
    '.agy-hm-stage {',
    '  position: absolute;',
    '  left: 0;',
    '  right: 0;',
    '  bottom: 0;',
    '  z-index: 2;',
    '  overflow-y: auto;',
    '  -webkit-overflow-scrolling: touch;',
    '  background: var(--background, var(--card, #ffffff));',
    '  padding: 6px 10px 14px 10px;',
    '  box-sizing: border-box;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 10px;',
    '}',
    '.agy-hm-card {',
    '  border: 1px solid var(--border, rgba(128,128,128,0.24));',
    '  border-radius: 16px;',
    '  background: var(--card, #ffffff);',
    '  padding: 12px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 8px;',
    '}',
    '.agy-hm-card.is-focused {',
    '  border-color: var(--primary, #2563eb);',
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
    '.agy-hm-card-mid {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 10px;',
    '  min-width: 0;',
    '}',
    '.agy-hm-model-info {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '  min-width: 0;',
    '  flex: 1 1 auto;',
    '}',
    '.agy-hm-model-name {',
    '  font-size: 14px;',
    '  font-weight: 600;',
    '  color: var(--foreground, #111827);',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '  white-space: nowrap;',
    '}',
    '.agy-hm-src-icon {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  width: 18px;',
    '  height: 18px;',
    '  flex: 0 0 18px;',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-hm-src-icon.is-google {',
    '  color: var(--primary, #2563eb);',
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
    '  min-height: 44px;',
    '  min-width: 60px;',
    '  cursor: pointer;',
    '}',
    'button.agy-hm-effort-chip:active {',
    '  border-color: var(--primary, #2563eb);',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, var(--card, #ffffff));',
    '}',
    '.agy-hm-change-btn {',
    '  appearance: none;',
    '  align-self: flex-start;',
    '  min-height: 44px;',
    '  padding: 4px 2px;',
    '  border: 0;',
    '  background: transparent;',
    '  color: var(--primary, #2563eb);',
    '  font-size: 13px;',
    '  font-weight: 600;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-swap-wrap {',
    '  display: flex;',
    '  justify-content: center;',
    '  margin: -2px 0;',
    '}',
    '.agy-hm-swap-btn {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  gap: 6px;',
    '  min-height: 44px;',
    '  padding: 6px 14px;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.28));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-swap-btn:active {',
    '  border-color: var(--primary, #2563eb);',
    '}',
    '.agy-hm-recipe {',
    '  margin: 0;',
    '  padding: 0 2px;',
    '  font-size: 12px;',
    '  line-height: 1.4;',
    '  color: var(--muted-foreground, #6b7280);',
    '}',
    '.agy-hm-presets {',
    '  display: grid;',
    '  grid-template-columns: 1fr 1fr;',
    '  gap: 8px;',
    '}',
    '.agy-hm-preset-btn {',
    '  appearance: none;',
    '  min-height: 44px;',
    '  padding: 8px 10px;',
    '  border-radius: 12px;',
    '  border: 1px solid var(--border, rgba(128,128,128,0.26));',
    '  background: var(--card, #ffffff);',
    '  color: var(--foreground, #111827);',
    '  font-size: 12px;',
    '  font-weight: 500;',
    '  line-height: 1.25;',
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
    '  min-height: 46px;',
    '  padding: 10px 14px;',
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
    '  min-height: 44px;',
    '  padding: 6px 12px;',
    '  border: 0;',
    '  background: transparent;',
    '  color: var(--muted-foreground, #6b7280);',
    '  font-size: 13px;',
    '  font-weight: 500;',
    '  cursor: pointer;',
    '}',
    '.agy-hm-pick-head {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '}',
    '.agy-hm-back-btn {',
    '  appearance: none;',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  width: 44px;',
    '  height: 44px;',
    '  flex: 0 0 44px;',
    '  border: 0;',
    '  border-radius: 12px;',
    '  background: transparent;',
    '  color: var(--foreground, #111827);',
    '  cursor: pointer;',
    '}',
    '.agy-hm-back-btn:active {',
    '  background: color-mix(in srgb, var(--muted-foreground, #6b7280) 14%, transparent);',
    '}',
    '.agy-hm-pick-titles {',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 2px;',
    '  min-width: 0;',
    '}',
    '.agy-hm-pick-title {',
    '  font-size: 15px;',
    '  font-weight: 600;',
    '  color: var(--foreground, #111827);',
    '  line-height: 1.25;',
    '}',
    '.agy-hm-pick-sub {',
    '  font-size: 12px;',
    '  color: var(--muted-foreground, #6b7280);',
    '  line-height: 1.25;',
    '}',
    '.agy-hm-group-title {',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  letter-spacing: 0.04em;',
    '  text-transform: uppercase;',
    '  color: var(--muted-foreground, #6b7280);',
    '  padding: 6px 4px 2px 4px;',
    '}',
    '.agy-hm-pick-list {',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 4px;',
    '}',
    '.agy-hm-pick-row {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 8px;',
    '  min-height: 48px;',
    '  padding: 6px 10px;',
    '  border-radius: 12px;',
    '  border: 1px solid transparent;',
    '  background: transparent;',
    '  cursor: pointer;',
    '  box-sizing: border-box;',
    '}',
    '.agy-hm-pick-row.is-selected {',
    '  background: color-mix(in srgb, var(--primary, #2563eb) 10%, var(--card, #ffffff));',
    '  border-color: color-mix(in srgb, var(--primary, #2563eb) 36%, var(--border, rgba(128,128,128,0.22)));',
    '}',
    '.agy-hm-pick-row-right {',
    '  display: flex;',
    '  align-items: center;',
    '  gap: 8px;',
    '  flex: 0 0 auto;',
    '}',
    '.agy-hm-check {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  color: var(--primary, #2563eb);',
    '  width: 18px;',
    '  height: 18px;',
    '}',
    '.agy-hm-empty {',
    '  padding: 16px 8px;',
    '  font-size: 13px;',
    '  line-height: 1.45;',
    '  color: var(--muted-foreground, #6b7280);',
    '  text-align: center;',
    '}'
  ].join('\n');
}

function ensureAgyHmStyle(doc) {
  if (!doc || !doc.head || typeof doc.createElement !== 'function') return;
  if (doc.getElementById(AGY_HM_STYLE_ID)) return;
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

function getHmModelName(opt) {
  if (!opt) return 'Default';
  return opt.baseName || opt.label || opt.modelId || String(opt.value || 'Default');
}

function getHmEffortText(opt) {
  if (!opt) return 'Medium';
  var txt = opt.effortLabel || opt.effort || opt.defaultEffort || '';
  if (!txt) return 'Medium';
  return String(txt).charAt(0).toUpperCase() + String(txt).slice(1);
}

function getHmEffortOrder(opt) {
  var e = String((opt && opt.effort) || '').toLowerCase();
  if (e === 'high') return 3;
  if (e === 'medium') return 2;
  if (e === 'low') return 1;
  return 0;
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
    return;
  }

  if (!isHmValidVal(agyHmState.draft.plannerValue, oState.planners)) {
    agyHmState.draft.plannerValue = isHmValidVal(rawP, oState.planners) ? rawP : 0;
  }
  if (!isHmValidVal(agyHmState.draft.executorValue, oState.executors)) {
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

function hmBaseKey(opt) {
  if (!opt) return '';
  return String(opt.groupKey || opt.baseName || opt.label || opt.modelId || opt.value || '');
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

function groupHmPickOptions(list, isCloudRemote) {
  var grouped = [];
  var byKey = Object.create(null);

  (list || []).forEach(function (o) {
    if (!o || o.disabled) return;
    if (isCloudRemote && o.isByok) return;
    var key = (o.isByok ? 'api:' : 'google:') + hmBaseKey(o);
    if (!byKey[key]) {
      byKey[key] = {
        key: key,
        isByok: !!o.isByok,
        name: getHmModelName(o),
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

function createHmIcon(doc, isByok) {
  var span = doc.createElement('span');
  span.className = 'agy-hm-src-icon' + (isByok ? '' : ' is-google');
  span.setAttribute('aria-hidden', 'true');
  if (isByok) {
    span.innerHTML = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="14" r="4"/><path d="M11 11l9-9M16 6l3 3M19 3l2 2"/></svg>';
  } else {
    span.innerHTML = '<svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor"><path d="M12 2.5L14.8 9.2L21.5 12L14.8 14.8L12 21.5L9.2 14.8L2.5 12L9.2 9.2L12 2.5Z"/></svg>';
  }
  return span;
}

function createHmSwapSvg() {
  return '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7 16V4m0 0L3 8m4-4l4 4M17 8v12m0 0l4-4m-4 4l-4-4"/></svg>';
}

function createHmBackSvg() {
  return '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 18l-6-6 6-6"/></svg>';
}

function createHmCheckSvg() {
  return '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6L9 17l-5-5"/></svg>';
}

function callHmSetModels(pv, ev) {
  var br = getHmBridge();
  if (!br || typeof br.setModels !== 'function') return;
  try {
    Promise.resolve(br.setModels(pv, ev)).catch(function () {});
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
  var backdrop = doc.querySelector('[data-testid="bottom-sheet-backdrop"]');
  if (backdrop && !backdrop.closest(AGY_HM_PANEL_SEL) && popup && popup.getAttribute('data-bottom-sheet-popup') !== null) {
    try { backdrop.click(); } catch (_) {}
    return;
  }
  if (popup && popup.style) {
    popup.style.display = 'none';
  }
}

function buildHmSegment(doc) {
  var wrap = doc.createElement('div');
  wrap.className = 'agy-hm-seg-wrap';
  wrap.setAttribute('data-agy-hm-root', 'segment');

  var seg = doc.createElement('div');
  seg.className = 'agy-hm-seg';
  seg.setAttribute('role', 'tablist');
  seg.setAttribute('aria-label', 'Model mode');

  var singleBtn = doc.createElement('button');
  singleBtn.type = 'button';
  singleBtn.className = 'agy-hm-seg-btn';
  singleBtn.setAttribute('role', 'tab');
  singleBtn.setAttribute('data-agy-hm-seg', 'single');
  singleBtn.textContent = 'Single model';
  singleBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.mode = 'single';
    agyHmState.statusMsg = '';
    syncHmPanel(doc);
  });

  var hybridBtn = doc.createElement('button');
  hybridBtn.type = 'button';
  hybridBtn.className = 'agy-hm-seg-btn';
  hybridBtn.setAttribute('role', 'tab');
  hybridBtn.setAttribute('data-agy-hm-seg', 'hybrid');
  hybridBtn.textContent = 'Hybrid';
  hybridBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.mode = 'hybrid';
    agyHmState.statusMsg = '';
    syncHmPanel(doc);
  });

  seg.appendChild(singleBtn);
  seg.appendChild(hybridBtn);
  wrap.appendChild(seg);
  return wrap;
}

function updateHmSegmentActive(segWrap) {
  if (!segWrap) return;
  var isHybrid = agyHmState.mode !== 'single';
  var sBtn = segWrap.querySelector('[data-agy-hm-seg="single"]');
  var hBtn = segWrap.querySelector('[data-agy-hm-seg="hybrid"]');
  if (sBtn) {
    sBtn.classList.toggle('is-active', !isHybrid);
    sBtn.setAttribute('aria-selected', !isHybrid ? 'true' : 'false');
  }
  if (hBtn) {
    hBtn.classList.toggle('is-active', isHybrid);
    hBtn.setAttribute('aria-selected', isHybrid ? 'true' : 'false');
  }
}

function buildHmFooter(doc) {
  var foot = doc.createElement('div');
  foot.className = 'agy-hm-footer';
  foot.setAttribute('data-agy-hm-root', 'footer');

  var btn = doc.createElement('button');
  btn.type = 'button';
  btn.className = 'agy-hm-footer-btn';
  btn.textContent = 'Use two models instead';
  btn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.mode = 'hybrid';
    agyHmState.statusMsg = '';
    syncHmPanel(doc);
  });

  foot.appendChild(btn);
  return foot;
}

function buildHmSlotCard(doc, roleLabel, roleKey, opt) {
  var card = doc.createElement('div');
  card.className = 'agy-hm-card' + (agyHmState.pickRole === roleKey ? ' is-focused' : '');

  var top = doc.createElement('div');
  top.className = 'agy-hm-card-top';
  var lbl = doc.createElement('span');
  lbl.className = 'agy-hm-role-label';
  lbl.textContent = roleLabel;
  var src = doc.createElement('span');
  src.textContent = (opt && opt.isByok) ? 'API Key' : 'Google';
  top.appendChild(lbl);
  top.appendChild(src);

  var mid = doc.createElement('div');
  mid.className = 'agy-hm-card-mid';
  var info = doc.createElement('div');
  info.className = 'agy-hm-model-info';
  info.appendChild(createHmIcon(doc, !!(opt && opt.isByok)));
  var name = doc.createElement('span');
  name.className = 'agy-hm-model-name';
  name.textContent = getHmModelName(opt);
  info.appendChild(name);

  var eff = doc.createElement('span');
  eff.className = 'agy-hm-effort-chip';
  eff.textContent = getHmEffortText(opt);

  mid.appendChild(info);
  mid.appendChild(eff);

  var chg = doc.createElement('button');
  chg.type = 'button';
  chg.className = 'agy-hm-change-btn';
  chg.textContent = 'Change';
  chg.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.pickRole = roleKey;
    agyHmState.mode = 'pick';
    agyHmState.statusMsg = '';
    syncHmPanel(doc);
  });

  card.appendChild(top);
  card.appendChild(mid);
  card.appendChild(chg);
  return card;
}

function renderHmHybridStage(doc, stage, oState) {
  stage.innerHTML = '';

  if (!oState) {
    var msg = doc.createElement('p');
    msg.className = 'agy-hm-empty';
    msg.textContent = 'Open a chat first to edit the route.';
    stage.appendChild(msg);

    var disBtn = doc.createElement('button');
    disBtn.type = 'button';
    disBtn.className = 'agy-hm-primary-btn';
    disBtn.disabled = true;
    disBtn.textContent = 'Use Hybrid';
    stage.appendChild(disBtn);
    return;
  }

  syncHmDraftFromState(oState);
  var pair = getHmEffectivePair(oState);
  var pOpt = pair.pOpt;
  var eOpt = pair.eOpt;
  var isCloudBlocked = !!(oState.isCloudRemote && ((pOpt && pOpt.isByok) || (eOpt && eOpt.isByok)));

  stage.appendChild(buildHmSlotCard(doc, 'PLAN', 'planner', pOpt));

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
    agyHmState.draft.plannerValue = nextP;
    agyHmState.draft.executorValue = nextE;
    agyHmState.statusMsg = '';
    callHmSetModels(nextP, nextE);
    syncHmPanel(doc);
  });
  swapWrap.appendChild(swapBtn);
  stage.appendChild(swapWrap);

  stage.appendChild(buildHmSlotCard(doc, 'RUN', 'executor', eOpt));

  var recipe = doc.createElement('p');
  recipe.className = 'agy-hm-recipe';
  recipe.textContent = getHmRecipe(pOpt, eOpt);
  stage.appendChild(recipe);

  var presetsWrap = doc.createElement('div');
  presetsWrap.className = 'agy-hm-presets';
  var activePreset = getHmActivePresetId(pOpt, eOpt);
  var presets = [
    { id: 'api-google', label: 'API plans, Google runs' },
    { id: 'google-api', label: 'Google plans, API runs' },
    { id: 'both-google', label: 'Both Google' },
    { id: 'both-api', label: 'Both API key' }
  ];
  presets.forEach(function (pr) {
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-hm-preset-btn' + (activePreset === pr.id ? ' is-selected' : '');
    btn.textContent = pr.label;
    btn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var resolved = resolveHmPresetPair(pr.id, oState);
      if (!resolved) {
        agyHmState.statusMsg = 'That pairing needs available models in both pools.';
        agyHmState.statusKind = 'err';
        syncHmPanel(doc);
        return;
      }
      agyHmState.draft.plannerValue = resolved.pv;
      agyHmState.draft.executorValue = resolved.ev;
      agyHmState.statusMsg = '';
      callHmSetModels(resolved.pv, resolved.ev);
      syncHmPanel(doc);
    });
    presetsWrap.appendChild(btn);
  });
  stage.appendChild(presetsWrap);

  if (isCloudBlocked) {
    var cloudNote = doc.createElement('p');
    cloudNote.className = 'agy-hm-status';
    cloudNote.textContent = 'Hybrid Orchestrator using Custom API Key models is unavailable on Cloud Remote.';
    stage.appendChild(cloudNote);
  } else if (agyHmState.statusMsg) {
    var stNote = doc.createElement('p');
    stNote.className = 'agy-hm-status';
    stNote.textContent = agyHmState.statusMsg;
    stage.appendChild(stNote);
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
    syncHmPanel(doc);
    Promise.resolve(br.setHybridEnabled(true, agyHmState.draft.plannerValue, agyHmState.draft.executorValue))
      .then(function () {
        agyHmState.busy = false;
        agyHmState.statusMsg = '';
        syncHmPanel(doc);
      }, function () {
        agyHmState.busy = false;
        agyHmState.statusMsg = 'Could not enable Hybrid right now.';
        agyHmState.statusKind = 'err';
        syncHmPanel(doc);
      });
  });
  stage.appendChild(useBtn);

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
      syncHmPanel(doc);
      Promise.resolve(br.setHybridEnabled(false))
        .then(function () {
          agyHmState.busy = false;
          agyHmState.mode = 'single';
          agyHmState.statusMsg = '';
          syncHmPanel(doc);
        }, function () {
          agyHmState.busy = false;
          agyHmState.statusMsg = 'Could not turn Hybrid off right now.';
          agyHmState.statusKind = 'err';
          syncHmPanel(doc);
        });
    });
    stage.appendChild(offBtn);
  }
}

function renderHmPickStage(doc, stage, oState) {
  stage.innerHTML = '';

  var head = doc.createElement('div');
  head.className = 'agy-hm-pick-head';

  var backBtn = doc.createElement('button');
  backBtn.type = 'button';
  backBtn.className = 'agy-hm-back-btn';
  backBtn.setAttribute('aria-label', 'Back to Hybrid');
  backBtn.innerHTML = createHmBackSvg();
  backBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyHmState.mode = 'hybrid';
    syncHmPanel(doc);
  });

  var titles = doc.createElement('div');
  titles.className = 'agy-hm-pick-titles';
  var tEl = doc.createElement('span');
  tEl.className = 'agy-hm-pick-title';
  tEl.textContent = agyHmState.pickRole === 'planner' ? 'Choose planner' : 'Choose executor';
  var subEl = doc.createElement('span');
  subEl.className = 'agy-hm-pick-sub';
  subEl.textContent = 'Back to Hybrid.';
  titles.appendChild(tEl);
  titles.appendChild(subEl);

  head.appendChild(backBtn);
  head.appendChild(titles);
  stage.appendChild(head);

  if (!oState) {
    var empty = doc.createElement('p');
    empty.className = 'agy-hm-empty';
    empty.textContent = 'Open a chat first to edit the route.';
    stage.appendChild(empty);
    return;
  }

  syncHmDraftFromState(oState);
  var isPlanner = agyHmState.pickRole === 'planner';
  var sourceList = isPlanner ? oState.planners : oState.executors;
  var currentVal = isPlanner ? agyHmState.draft.plannerValue : agyHmState.draft.executorValue;
  var currentOpt = findHmOpt(currentVal, sourceList, isPlanner ? oState.effectivePlanner : oState.effectiveExecutor);
  var activeValue = currentOpt ? currentOpt.value : 0;

  var groups = groupHmPickOptions(sourceList, !!oState.isCloudRemote);
  var googleGroups = groups.filter(function (g) { return !g.isByok; });
  var apiGroups = groups.filter(function (g) { return g.isByok; });

  function appendGroupSection(titleText, items) {
    if (!items.length) return;
    var gTitle = doc.createElement('div');
    gTitle.className = 'agy-hm-group-title';
    gTitle.textContent = titleText;
    stage.appendChild(gTitle);

    var listWrap = doc.createElement('div');
    listWrap.className = 'agy-hm-pick-list';

    items.forEach(function (g) {
      var selectedIdx = -1;
      for (var i = 0; i < g.options.length; i++) {
        if (g.options[i].value === activeValue) {
          selectedIdx = i;
          break;
        }
      }
      var isSelected = selectedIdx !== -1;
      var shownOpt = isSelected ? g.options[selectedIdx] : g.options[0];

      var row = doc.createElement('div');
      row.className = 'agy-hm-pick-row' + (isSelected ? ' is-selected' : '');
      row.setAttribute('role', 'button');
      row.setAttribute('tabindex', '0');

      var left = doc.createElement('div');
      left.className = 'agy-hm-model-info';
      left.appendChild(createHmIcon(doc, g.isByok));
      var name = doc.createElement('span');
      name.className = 'agy-hm-model-name';
      name.textContent = g.name;
      left.appendChild(name);

      var right = doc.createElement('div');
      right.className = 'agy-hm-pick-row-right';

      if (g.options.length > 1) {
        var effBtn = doc.createElement('button');
        effBtn.type = 'button';
        effBtn.className = 'agy-hm-effort-chip';
        effBtn.textContent = getHmEffortText(shownOpt);
        effBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          var baseIdx = selectedIdx !== -1 ? selectedIdx : 0;
          var nextOpt = g.options[(baseIdx + 1) % g.options.length];
          if (isPlanner) {
            agyHmState.draft.plannerValue = nextOpt.value;
          } else {
            agyHmState.draft.executorValue = nextOpt.value;
          }
          callHmSetModels(agyHmState.draft.plannerValue, agyHmState.draft.executorValue);
          syncHmPanel(doc);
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
        var chosen = isSelected ? g.options[selectedIdx] : g.options[0];
        if (isPlanner) {
          agyHmState.draft.plannerValue = chosen.value;
        } else {
          agyHmState.draft.executorValue = chosen.value;
        }
        agyHmState.statusMsg = '';
        callHmSetModels(agyHmState.draft.plannerValue, agyHmState.draft.executorValue);
        agyHmState.mode = 'hybrid';
        syncHmPanel(doc);
      });

      listWrap.appendChild(row);
    });

    stage.appendChild(listWrap);
  }

  appendGroupSection('GOOGLE ACCOUNT', googleGroups);
  appendGroupSection('CUSTOM API KEY', apiGroups);

  if (!groups.length) {
    var none = doc.createElement('p');
    none.className = 'agy-hm-empty';
    none.textContent = 'No models are available for this role.';
    stage.appendChild(none);
  }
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

function syncHmPanel(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return;
  closeUpstreamOrchSubmenu(doc);

  var panel = doc.querySelector(AGY_HM_PANEL_SEL);
  if (!panel) {
    agyHmState.panelPresent = false;
    agyHmState.lastPanel = null;
    return;
  }

  var oState = getHmBridgeState();
  var isNewPanel = !agyHmState.panelPresent || agyHmState.lastPanel !== panel;
  if (isNewPanel) {
    agyHmState.panelPresent = true;
    agyHmState.lastPanel = panel;
    agyHmState.draft.initialized = false;
    agyHmState.statusMsg = '';
    agyHmState.mode = (oState && oState.isOrchestratorSelected) ? 'hybrid' : 'single';
  }

  panel.setAttribute('data-agy-hm-active', '1');

  // Ensure segmented switcher stays as first child inside panel without moving React nodes.
  var segWrap = findHmChild(panel, 'segment');
  if (!segWrap) {
    segWrap = buildHmSegment(doc);
    panel.insertBefore(segWrap, panel.firstChild);
  }
  updateHmSegmentActive(segWrap);

  var footer = findHmChild(panel, 'footer');
  var stage = findHmChild(panel, 'stage');

  if (agyHmState.mode === 'single') {
    if (stage && stage.parentNode) stage.parentNode.removeChild(stage);
    if (!footer) {
      footer = buildHmFooter(doc);
      panel.appendChild(footer);
    }
    return;
  }

  // Hybrid or Pick mode: remove single-mode footer and cover list below segment.
  if (footer && footer.parentNode) footer.parentNode.removeChild(footer);

  if (!stage) {
    stage = doc.createElement('div');
    stage.className = 'agy-hm-stage';
    stage.setAttribute('data-agy-hm-root', 'stage');
    panel.appendChild(stage);
  }

  var topPx = (segWrap.offsetTop || 0) + (segWrap.offsetHeight || 58);
  stage.style.top = topPx + 'px';

  if (agyHmState.mode === 'pick') {
    renderHmPickStage(doc, stage, oState);
  } else {
    renderHmHybridStage(doc, stage, oState);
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

  ensureAgyHmStyle(targetDoc);

  // Intercept any click on the hidden legacy Hybrid row and steer straight to Hybrid mode.
  targetDoc.addEventListener('click', function (ev) {
    try {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var orchRow = target.closest(AGY_HM_ORCH_SEL);
      if (!orchRow) return;
      ev.preventDefault();
      ev.stopPropagation();
      agyHmState.mode = 'hybrid';
      agyHmState.statusMsg = '';
      syncHmPanel(targetDoc);
    } catch (_) {}
  }, true);

  if (typeof window !== 'undefined') {
    window.addEventListener('agy:hybrid-orch-changed', function () {
      scheduleHmSync(targetDoc);
    });
    window.addEventListener('agy:orchestrator-bridge-ready', function () {
      scheduleHmSync(targetDoc);
    });
    window.__agHybridModeSheet = {
      sync: function () { syncHmPanel(targetDoc); },
      getMode: function () { return agyHmState.mode; },
      setMode: function (m) {
        if (m === 'single' || m === 'hybrid' || m === 'pick') {
          agyHmState.mode = m;
          syncHmPanel(targetDoc);
        }
      }
    };
  }

  if (typeof MutationObserver === 'function') {
    agyHmState.observer = new MutationObserver(function () {
      scheduleHmSync(targetDoc);
    });
    agyHmState.observer.observe(targetDoc.documentElement, {
      childList: true,
      subtree: true
    });
  }

  syncHmPanel(targetDoc);
  return true;
}

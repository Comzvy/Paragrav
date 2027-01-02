/**
 * patches/gemini_ui/telemetry.js - Hybrid Unified v2 AI Telemetry & Observatory.
 *
 * Implements Hybrid Unified v2 across Android & Windows 11 Desktop:
 *  - Mobile Quick Pulse Sheet with non-clipping filter pills, Smart Context SLO,
 *    honest Decode/Prefill/ITL speeds, 4-segment Token+Thinking bar, Cost+Savings,
 *    interactive scrubber chart, and top-5 recent traces jumping to Traffic inspector.
 *  - Full Observatory with 6 tabs (Overview, Tokens & Cost, Traffic, Compare,
 *    Status & Failover, Local AI), adaptive Bento grid >= 960px, keyboard shortcuts,
 *    lazy-wrapped Ping Test / Provider Balance / Reset Health actions, and CSV/JSON/MD export.
 *
 * Invariants:
 *  - Zero relational parent pseudo-selectors; zero external chart libraries; CSS var theme parity.
 *  - Preserves window.__agAiTelemetry public API and existing bridge contracts.
 */
'use strict';

var AGY_TEL_MODAL_ID = 'agy-tel-observatory-modal';
var AGY_TEL_POLL_MS = 2500;
var AGY_TEL_HEADER_POLL_MS = 5000;

var agyTelState = {
  range: 'day',
  model: 'all',
  account: 'all',
  status: 'all',
  sloMode: loadTelSloMode(),
  livePaused: false,
  obsTab: 'overview', // overview | tokens | traffic | compare | status | local
  compareMode: 'models', // models | accounts
  paretoMode: 'speed_lat',
  chartMode: 'log', // linear | log | pct
  trimIdle: false,
  matrixMode: 'heatmap', // heatmap | punchcard
  matrixMetric: 'requests', // requests | tokens | cost | errors
  trafficSearch: '',
  trafficChip: 'all', // all | slow | rate_limit | error | cached | thinking | retried | hybrid
  trafficSort: 'newest', // newest | slowest | largest | cost | fastest
  expandedReqId: '',
  selectedHmDate: '',
  confirmReset: false,
  fetchError: false,
  prevFocusEl: null,
  headerMissCount: 0,
  lastSnap: null,
  lastStatus: 'ok',
  pollTimer: 0,
  headerPollTimer: 0,
  cooldownTimer: 0,
  modalOpen: false,
  sheetOpen: false,
  pickerOpen: false,
  drawerOpen: false,
  drawerBackdropEl: null,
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
  profileHealth: null,
  profileTestResults: {},
  providerBalances: {},
  localAiState: null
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
      tokPerSec: 0, decodeTokPerSec: 0, prefillTokPerSec: 0, itlMs: 0,
      inputTokens: 0, uncachedInputTokens: 0, outputTokens: 0, cachedTokens: 0, reasoningTokens: 0, totalTokens: 0,
      estCostUsd: 0, cacheSavingsUsd: 0, prefillSavedMs: 0,
      requestCount: 0, okCount: 0, errorCount: 0, rateLimitCount: 0,
      successRate: 100, cacheHitRate: 0, avgLatencyMs: 0, avgPromptTokens: 0,
      ttftMs: 0, p50Ms: 0, p95Ms: 0, p99Ms: 0, sloMode: 'smart', serviceStatus: 'operational'
    },
    filters: { models: [], accounts: [] },
    series: [], heatmap: [], contextHistogram: [], punchcard: [], uptimeSlots: [], insights: [],
    errorTaxonomy: { rateLimit: 0, server5xx: 0, auth: 0, network: 0, client4xx: 0, aborted: 0 },
    recent: [], models: [], accounts: []
  };
}

function fetchAgyTelSnapshot(overrideQuery, opts) {
  var q = {
    range: (overrideQuery && overrideQuery.range) || agyTelState.range,
    model: (overrideQuery && overrideQuery.model !== undefined) ? overrideQuery.model : agyTelState.model,
    account: (overrideQuery && overrideQuery.account !== undefined) ? overrideQuery.account : agyTelState.account,
    status: (overrideQuery && overrideQuery.status !== undefined) ? overrideQuery.status : agyTelState.status,
    sloMode: agyTelState.sloMode || 'smart'
  };
  var prices = loadTelCustomPrices();
  if (prices && Object.keys(prices).length > 0) q.prices = prices;
  if (overrideQuery && overrideQuery.limit !== undefined) q.limit = overrideQuery.limit;
  var silentGlobal = Boolean(opts && opts.silentGlobal);
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.getAiTelemetry === 'function') {
      var raw = window.Android.getAiTelemetry(getAgyTelBridgeToken(), JSON.stringify(q));
      if (raw && typeof raw === 'string') {
        var parsed = JSON.parse(raw);
        if (parsed && parsed.ok) {
          agyTelState.fetchError = false;
          agyTelState.lastStatus = (parsed.live && parsed.live.status) || 'ok';
          if (!silentGlobal) agyTelState.lastSnap = parsed;
          updateAgyTelHeaderDots(typeof document !== 'undefined' ? document : null);
          return parsed;
        }
      }
    }
  } catch (_) {}
  agyTelState.fetchError = true;
  return agyTelState.lastSnap || emptyAgyTelSnapshot(q.range);
}

function resetAgyTelHistory() {
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.resetAiTelemetry === 'function') {
      var ok = Boolean(window.Android.resetAiTelemetry(getAgyTelBridgeToken()));
      if (ok) {
        agyTelState.lastSnap = emptyAgyTelSnapshot(agyTelState.range);
        agyTelState.lastStatus = 'ok';
        agyTelState.expandedReqId = '';
        agyTelState.selectedHmDate = '';
        agyTelState.fetchError = false;
        updateAgyTelHeaderDots(typeof document !== 'undefined' ? document : null);
        return true;
      }
    }
  } catch (_) {}
  return false;
}

/* Safe lazy bridge wrappers (never overwrite ai_models_menu handlers at boot) */
function ensureTelProfileTestHook() {
  if (typeof window === 'undefined') return;
  var existing = window.__onAgAiProfileTestResult;
  if (existing && existing.__agyTelWrapped) return;
  var prev = typeof existing === 'function' ? existing : null;
  var wrapped = function (requestId, res) {
    var key = String(requestId || '');
    if (key.indexOf('tel_pt_') === 0 && agyTelState.pendingTests && agyTelState.pendingTests[key]) {
      var entry = agyTelState.pendingTests[key];
      delete agyTelState.pendingTests[key];
      agyTelState.profileTestResults[entry.profileId] = res;
      entry.resolve(res);
      return;
    }
    if (prev) prev(requestId, res);
  };
  wrapped.__agyTelWrapped = true;
  window.__onAgAiProfileTestResult = wrapped;
}

function ensureTelProfileUsageHook() {
  if (typeof window === 'undefined') return;
  var existing = window.__onAgAiProfileUsageResult;
  if (existing && existing.__agyTelWrapped) return;
  var prev = typeof existing === 'function' ? existing : null;
  var wrapped = function (requestId, res) {
    var key = String(requestId || '');
    if (key.indexOf('tel_pu_') === 0 && agyTelState.pendingBalances && agyTelState.pendingBalances[key]) {
      var entry = agyTelState.pendingBalances[key];
      delete agyTelState.pendingBalances[key];
      agyTelState.providerBalances[entry.profileId] = res;
      entry.resolve(res);
      return;
    }
    if (prev) prev(requestId, res);
  };
  wrapped.__agyTelWrapped = true;
  window.__onAgAiProfileUsageResult = wrapped;
}

function telProfileTest(profile) {
  return new Promise(function (resolve) {
    try {
      ensureTelProfileTestHook();
      if (typeof window === 'undefined' || !window.Android || typeof window.Android.testAiProfileAsync !== 'function' || !profile) {
        resolve({ ok: false, error: 'Bridge unavailable' });
        return;
      }
      agyTelState.pendingTests = agyTelState.pendingTests || {};
      var reqId = 'tel_pt_' + Date.now() + '_' + Math.floor(Math.random() * 10000);
      var timer = setTimeout(function () {
        if (agyTelState.pendingTests[reqId]) {
          delete agyTelState.pendingTests[reqId];
          resolve({ ok: false, error: 'Timed out' });
        }
      }, 25000);
      agyTelState.pendingTests[reqId] = { profileId: profile.id, resolve: function (r) { clearTimeout(timer); resolve(r); } };
      window.Android.testAiProfileAsync(
        getAgyTelBridgeToken(), reqId,
        String(profile.id || ''), String(profile.providerId || ''),
        String(profile.baseUrl || ''), String(profile.apiKey || ''),
        String(profile.wireProtocol || 'openai')
      );
    } catch (e) {
      resolve({ ok: false, error: String(e && e.message ? e.message : e) });
    }
  });
}

function telProfileUsage(profileId) {
  return new Promise(function (resolve) {
    try {
      ensureTelProfileUsageHook();
      if (typeof window === 'undefined' || !window.Android || typeof window.Android.fetchAiProfileUsageAsync !== 'function') {
        resolve({ ok: false, supported: false, error: 'Bridge unavailable' });
        return;
      }
      agyTelState.pendingBalances = agyTelState.pendingBalances || {};
      var reqId = 'tel_pu_' + Date.now() + '_' + Math.floor(Math.random() * 10000);
      var timer = setTimeout(function () {
        if (agyTelState.pendingBalances[reqId]) {
          delete agyTelState.pendingBalances[reqId];
          resolve({ ok: false, supported: true, error: 'Timed out' });
        }
      }, 15000);
      agyTelState.pendingBalances[reqId] = { profileId: profileId, resolve: function (r) { clearTimeout(timer); resolve(r); } };
      window.Android.fetchAiProfileUsageAsync(getAgyTelBridgeToken(), reqId, String(profileId || ''));
    } catch (e) {
      resolve({ ok: false, supported: true, error: String(e && e.message ? e.message : e) });
    }
  });
}

function refreshTelProfileHealth() {
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.getAiProfileHealth === 'function') {
      var raw = window.Android.getAiProfileHealth(getAgyTelBridgeToken());
      if (raw) {
        agyTelState.profileHealth = JSON.parse(raw);
        return agyTelState.profileHealth;
      }
    }
  } catch (_) {}
  return agyTelState.profileHealth || { ok: true, profiles: {}, recentSwitches: [], activeProfileId: '' };
}

function loadTelAiConfigSafe() {
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.getAiConfig === 'function') {
      var raw = window.Android.getAiConfig(getAgyTelBridgeToken());
      if (raw) return JSON.parse(raw);
    }
  } catch (_) {}
  return { profiles: [], activeProfileId: '' };
}

function refreshTelLocalAiState() {
  try {
    if (typeof window !== 'undefined' && window.Android && typeof window.Android.getLocalLlmState === 'function') {
      var raw = window.Android.getLocalLlmState(getAgyTelBridgeToken());
      if (raw) {
        agyTelState.localAiState = JSON.parse(raw);
        return agyTelState.localAiState;
      }
    }
  } catch (_) {}
  return agyTelState.localAiState;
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
function telChevSvg() {
  return '<svg class="agy-tel-filter-chev" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>';
}
function telCheckSvg() {
  return '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6L9 17l-5-5"/></svg>';
}

function updateAgyTelHeaderDots(doc) {
  if (!doc) return;
  var dots = doc.querySelectorAll('.agy-tel-hdr-dot');
  var st = agyTelState.lastStatus || 'ok';
  for (var i = 0; i < dots.length; i++) {
    dots[i].className = 'agy-tel-hdr-dot' + (st === 'streaming' ? ' is-streaming' : (st === 'degraded' ? ' is-degraded' : (st === 'error' ? ' is-error' : '')));
  }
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
      if (doc && doc.visibilityState === 'hidden') return;
      if (agyTelState.sheetOpen || agyTelState.modalOpen || agyTelState.pickerOpen) return;
      if (!doc.querySelector('.agy-tel-hdr-dot')) {
        agyTelState.headerMissCount += 1;
        if (agyTelState.headerMissCount >= 3) stopAgyTelHeaderPoll();
        return;
      }
      agyTelState.headerMissCount = 0;
      fetchAgyTelSnapshot({ range: 'day', model: 'all', account: 'all', status: 'all' }, { silentGlobal: true });
    } catch (_) {}
  }, AGY_TEL_HEADER_POLL_MS);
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

function markTelInteraction() { agyTelState.lastInteractMs = Date.now(); }
function isTelUserInteracting() {
  if (agyTelState.pickerOpen || agyTelState.drawerOpen) return true;
  if (typeof document !== 'undefined' && typeof document.querySelector === 'function' && document.querySelector('.agy-picker-backdrop')) return true;
  if (typeof document !== 'undefined' && document.activeElement && agyTelState.modalEl && agyTelState.modalEl.contains(document.activeElement)) {
    var activeTag = String(document.activeElement.tagName || '').toUpperCase();
    if (activeTag === 'INPUT' || activeTag === 'TEXTAREA' || activeTag === 'SELECT') return true;
  }
  return (Date.now() - agyTelState.lastInteractMs) < 1400;
}
function bindTelScrollGuard(el) {
  if (!el || el.__agyTelBound) return;
  el.__agyTelBound = true;
  ['touchstart', 'touchmove', 'touchend', 'scroll', 'wheel', 'pointerdown'].forEach(function (evName) {
    try { el.addEventListener(evName, markTelInteraction, { passive: true }); } catch (_) { el.addEventListener(evName, markTelInteraction, false); }
  });
}
function stopTelBubbleOutside(el) {
  if (!el || el.__agyTelStopBound) return;
  el.__agyTelStopBound = true;
  ['pointerdown', 'mousedown', 'touchstart', 'click'].forEach(function (evName) {
    el.addEventListener(evName, function (ev) { ev.stopPropagation(); }, false);
  });
}

function buildTelSnapSig(snap, extra) {
  var sum = (snap && snap.summary) || {};
  var live = (snap && snap.live) || {};
  var rec = (snap && snap.recent) || [];
  var firstId = rec.length ? (rec[0].id || rec[0].tsMs || '') : '';
  return [
    extra || '', agyTelState.range, agyTelState.model, agyTelState.account, agyTelState.status, agyTelState.sloMode,
    agyTelState.livePaused ? 'P' : 'L', agyTelState.obsTab, agyTelState.compareMode, agyTelState.paretoMode,
    agyTelState.chartMode, agyTelState.trimIdle ? 'T' : '-', agyTelState.matrixMode, agyTelState.matrixMetric,
    agyTelState.trafficChip, agyTelState.trafficSearch || '', agyTelState.trafficSort, agyTelState.expandedReqId, agyTelState.selectedHmDate,
    agyTelState.confirmReset ? 'R' : '-', live.status || '', live.activeStreams || 0, live.liveTokPerSec || 0,
    sum.requestCount || 0, sum.totalTokens || 0, sum.estCostUsd || 0, sum.reasoningTokens || 0,
    sum.decodeTokPerSec || 0, sum.tokPerSec || 0, sum.ttftMs || 0, sum.p50Ms || 0, sum.p95Ms || 0, sum.p99Ms || 0,
    sum.cacheHitRate || 0, sum.successRate || 0, sum.serviceStatus || '',
    (snap.models || []).length, (snap.accounts || []).length, rec.length, firstId, agyTelState.fetchError ? 'E' : 'N'
  ].join('|');
}

function resolveTelModelLabel(snap, id) {
  if (!id || id === 'all') return 'All Models';
  var list = (snap && snap.filters && snap.filters.models) || [];
  for (var i = 0; i < list.length; i++) if (String(list[i].id) === String(id)) return list[i].label || list[i].id;
  return id;
}
function resolveTelAccountLabel(snap, id) {
  if (!id || id === 'all') return 'All Accounts & Keys';
  if (id === 'google') return 'Google Accounts';
  if (id === 'byok') return 'Custom API Keys';
  if (id === 'local') return 'Local Models';
  var list = (snap && snap.filters && snap.filters.accounts) || [];
  for (var i = 0; i < list.length; i++) if (String(list[i].id) === String(id)) return list[i].label || list[i].id;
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
  backdrop.addEventListener('click', function (ev) { if (ev.target === backdrop) closeAgyTelPicker(); });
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
  xBtn.addEventListener('click', function (ev) { ev.stopPropagation(); closeAgyTelPicker(); });
  hdr.appendChild(t); hdr.appendChild(xBtn); sheet.appendChild(hdr);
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
    if (selected) { var ck = doc.createElement('span'); ck.innerHTML = telCheckSvg(); row.appendChild(ck); }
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

function openTelFilterSheet(doc, onChanged) {
  closeAgyTelPicker();
  ensureAgyTelStyles(doc);
  var snap = agyTelState.lastSnap || emptyAgyTelSnapshot();
  var host = (agyTelState.modalOpen && agyTelState.modalEl) ? agyTelState.modalEl : doc.body;
  var backdrop = doc.createElement('div');
  backdrop.className = 'agy-tel-picker-backdrop';
  stopTelBubbleOutside(backdrop);
  backdrop.addEventListener('click', function (ev) { if (ev.target === backdrop) closeAgyTelPicker(); });

  var sheet = doc.createElement('div');
  sheet.className = 'agy-tel-picker-sheet';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-picker-hdr';
  var title = doc.createElement('span');
  title.className = 'agy-tel-picker-title';
  title.textContent = 'Filter Telemetry';
  var closeB = doc.createElement('button');
  closeB.type = 'button';
  closeB.className = 'agy-hm-icon-btn';
  closeB.innerHTML = telCloseSvg();
  closeB.addEventListener('click', function (ev) { ev.stopPropagation(); closeAgyTelPicker(); });
  hdr.appendChild(title); hdr.appendChild(closeB);
  sheet.appendChild(hdr);

  var body = doc.createElement('div');
  body.style.cssText = 'overflow-y:auto;display:flex;flex-direction:column;gap:10px;padding-bottom:4px;';

  function addRow(labelText, valueText, onClick) {
    var btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-tel-filter-btn';
    btn.style.cssText = 'width:100%;max-width:none;justify-content:space-between;padding:9px 12px;border-radius:12px;';
    btn.innerHTML = '<span style="color:var(--muted-foreground,#6b7280);font-weight:500">' + escapeTelHtml(labelText) + '</span><span class="agy-tel-ellipsis" style="font-weight:600">' + escapeTelHtml(valueText) + '</span>';
    btn.addEventListener('click', function (ev) { ev.stopPropagation(); closeAgyTelPicker(); onClick(); });
    body.appendChild(btn);
  }

  addRow('Model', resolveTelModelLabel(snap, agyTelState.model), function () {
    var models = (snap.filters && snap.filters.models) || [];
    var items = [{ id: 'all', label: 'All Models' }];
    if (models.length) {
      items.push({ section: 'Models' });
      models.forEach(function (m) { items.push({ id: m.id, label: m.label || m.id, badge: poolShortLabel(m.pool) }); });
    }
    openAgyTelPicker(doc, 'Select Model', items, agyTelState.model, function (val) {
      agyTelState.model = val || 'all';
      if (typeof onChanged === 'function') onChanged(true);
    });
  });
  addRow('Account / Pool', resolveTelAccountLabel(snap, agyTelState.account), function () {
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
      accts.forEach(function (a) { items.push({ id: a.id, label: a.label || a.id, badge: poolShortLabel(a.pool) }); });
    }
    openAgyTelPicker(doc, 'Account or API Key', items, agyTelState.account, function (val) {
      agyTelState.account = val || 'all';
      if (typeof onChanged === 'function') onChanged(true);
    });
  });
  addRow('Status', resolveTelStatusLabel(agyTelState.status), function () {
    var items = [
      { id: 'all', label: 'Status: All' },
      { id: 'ok', label: '200 OK' },
      { id: 'rate_limit', label: '429 Limit' },
      { id: 'error', label: 'Errors' }
    ];
    openAgyTelPicker(doc, 'Filter Status', items, agyTelState.status, function (val) {
      agyTelState.status = val || 'all';
      if (typeof onChanged === 'function') onChanged(true);
    });
  });
  addRow('SLO Mode', agyTelState.sloMode === 'strict' ? 'Strict (5s/8s)' : 'Smart Context (Default)', function () {
    var items = [
      { id: 'smart', label: 'Smart Context (Scales with prompt size)' },
      { id: 'strict', label: 'Strict (Legacy 5s / 8s)' }
    ];
    openAgyTelPicker(doc, 'SLO Threshold Mode', items, agyTelState.sloMode, function (val) {
      agyTelState.sloMode = val === 'strict' ? 'strict' : 'smart';
      saveTelSloMode(agyTelState.sloMode);
      if (typeof onChanged === 'function') onChanged(true);
    });
  });

  sheet.appendChild(body);
  backdrop.appendChild(sheet);
  agyTelState.pickerOpen = true;
  agyTelState.pickerBackdropEl = backdrop;
  host.appendChild(backdrop);
}

function openTelDrawer(doc, title, contentNodes) {
  if (agyTelState.drawerBackdropEl && agyTelState.drawerBackdropEl.parentNode) {
    agyTelState.drawerBackdropEl.parentNode.removeChild(agyTelState.drawerBackdropEl);
  }
  var host = (agyTelState.modalOpen && agyTelState.modalEl) ? agyTelState.modalEl : doc.body;
  var backdrop = doc.createElement('div');
  backdrop.className = 'agy-tel-drawer-backdrop';
  stopTelBubbleOutside(backdrop);
  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) {
      agyTelState.drawerOpen = false;
      if (backdrop.parentNode) backdrop.parentNode.removeChild(backdrop);
      agyTelState.drawerBackdropEl = null;
    }
  });
  var drawer = doc.createElement('div');
  drawer.className = 'agy-tel-drawer';
  var hdr = doc.createElement('div');
  hdr.className = 'agy-tel-card-hdr';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = title;
  var xb = doc.createElement('button');
  xb.type = 'button';
  xb.className = 'agy-hm-icon-btn';
  xb.innerHTML = telCloseSvg();
  xb.addEventListener('click', function (ev) {
    ev.stopPropagation();
    agyTelState.drawerOpen = false;
    if (backdrop.parentNode) backdrop.parentNode.removeChild(backdrop);
    agyTelState.drawerBackdropEl = null;
  });
  hdr.appendChild(t); hdr.appendChild(xb);
  drawer.appendChild(hdr);
  (contentNodes || []).forEach(function (nd) { if (nd) drawer.appendChild(nd); });
  backdrop.appendChild(drawer);
  agyTelState.drawerOpen = true;
  agyTelState.drawerBackdropEl = backdrop;
  host.appendChild(backdrop);
}

function createFilterBarController(doc, includeStatus, compactMobile, onChanged) {
  var bar = doc.createElement('div');
  bar.className = 'agy-tel-filters';
  bindTelScrollGuard(bar);

  var seg = doc.createElement('div');
  seg.className = 'agy-tel-seg';
  var rangeBtns = {};
  var rangeOpts = compactMobile
    ? [{ id: 'hour', label: '1h' }, { id: 'day', label: '24h' }, { id: 'week', label: '7d' }, { id: 'month', label: '30d' }]
    : [{ id: '15m', label: '15m' }, { id: 'hour', label: '1h' }, { id: '6h', label: '6h' }, { id: 'day', label: '24h' }, { id: 'week', label: '7d' }, { id: 'month', label: '30d' }];
  rangeOpts.forEach(function (opt) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn';
    b.textContent = opt.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (agyTelState.range === opt.id) return;
      agyTelState.range = opt.id;
      onChanged(true);
    });
    rangeBtns[opt.id] = b;
    seg.appendChild(b);
  });
  bar.appendChild(seg);

  var lastSnapRef = null;
  var unifiedBtn = null;
  var mLbl = null, aLbl = null;

  if (compactMobile) {
    unifiedBtn = doc.createElement('button');
    unifiedBtn.type = 'button';
    unifiedBtn.className = 'agy-tel-filter-btn';
    unifiedBtn.innerHTML = '<span class="agy-tel-filter-btn-lbl">Filters</span>' + telChevSvg();
    unifiedBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      openTelFilterSheet(doc, onChanged);
    });
    bar.appendChild(unifiedBtn);
  } else {
    var mBtn = doc.createElement('button');
    mBtn.type = 'button';
    mBtn.className = 'agy-tel-filter-btn';
    mBtn.innerHTML = '<span class="agy-tel-filter-btn-lbl">All Models</span>' + telChevSvg();
    mLbl = mBtn.firstChild;
    mBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      var snap = lastSnapRef || agyTelState.lastSnap || emptyAgyTelSnapshot();
      var items = [{ id: 'all', label: 'All Models' }];
      var models = (snap.filters && snap.filters.models) || [];
      if (models.length) {
        items.push({ section: 'Models' });
        models.forEach(function (m) { items.push({ id: m.id, label: m.label || m.id, badge: poolShortLabel(m.pool) }); });
      }
      openAgyTelPicker(doc, 'Select Model', items, agyTelState.model, function (val) {
        agyTelState.model = val || 'all';
        onChanged(true);
      });
    });
    bar.appendChild(mBtn);

    var aBtn = doc.createElement('button');
    aBtn.type = 'button';
    aBtn.className = 'agy-tel-filter-btn';
    aBtn.innerHTML = '<span class="agy-tel-filter-btn-lbl">All Accounts</span>' + telChevSvg();
    aLbl = aBtn.firstChild;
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
        accts.forEach(function (a) { items.push({ id: a.id, label: a.label || a.id, badge: poolShortLabel(a.pool) }); });
      }
      openAgyTelPicker(doc, 'Account or API Key', items, agyTelState.account, function (val) {
        agyTelState.account = val || 'all';
        onChanged(true);
      });
    });
    bar.appendChild(aBtn);
  }

  var sBtn = null, sLbl = null;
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
      Object.keys(rangeBtns).forEach(function (id) {
        rangeBtns[id].className = 'agy-tel-seg-btn' + (agyTelState.range === id ? ' is-active' : '');
      });
      if (unifiedBtn) {
        var activeCnt = 0;
        if (agyTelState.model !== 'all') activeCnt++;
        if (agyTelState.account !== 'all') activeCnt++;
        if (agyTelState.status !== 'all') activeCnt++;
        if (agyTelState.sloMode === 'strict') activeCnt++;
        unifiedBtn.className = 'agy-tel-filter-btn' + (activeCnt > 0 ? ' is-active' : '');
        unifiedBtn.firstChild.textContent = activeCnt > 0 ? ('Filters (' + activeCnt + ')') : 'Filters';
      }
      if (mLbl) mLbl.textContent = resolveTelModelLabel(snap, agyTelState.model);
      if (aLbl) aLbl.textContent = resolveTelAccountLabel(snap, agyTelState.account);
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
  var txt = document.createElement('span');
  var sloTag = (summary.sloMode === 'strict') ? 'Strict SLO' : 'Smart SLO';
  if (st === 'streaming') {
    txt.textContent = 'Streaming live · ' + (live.activeStreams || 1) + ' active · ' + Number(live.liveTokPerSec || 0).toFixed(1) + ' tok/s';
  } else if (st === 'error') {
    txt.textContent = 'Service errors detected · ' + Number(summary.successRate || 0).toFixed(1) + '% OK';
  } else if (st === 'degraded') {
    txt.textContent = 'Degraded / rate-limited · ' + Number(summary.successRate || 0).toFixed(1) + '% OK · ' + sloTag;
  } else {
    txt.textContent = 'Healthy (' + sloTag + ') · ' + Number(summary.successRate || 100).toFixed(1) + '% OK';
  }
  if (agyTelState.fetchError) txt.textContent += ' · Sync delayed';
  banner.appendChild(txt);
  return banner;
}

function utf8ToBase64(str) {
  if (typeof TextEncoder !== 'undefined' && typeof btoa === 'function') {
    var bytes = new TextEncoder().encode(String(str));
    var bin = '';
    for (var i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin);
  }
  return btoa(String(str));
}

function csvCell(v) {
  var s = String(v === undefined || v === null ? '' : v);
  if (/^[=+\-@\t\r]/.test(s)) s = "'" + s;
  if (s.indexOf(',') >= 0 || s.indexOf('"') >= 0 || s.indexOf('\n') >= 0) return '"' + s.replace(/"/g, '""') + '"';
  return s;
}

function downloadTelPayload(content, mime, fileName) {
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
    setTimeout(function () { try { document.body.removeChild(a); URL.revokeObjectURL(url); } catch (_) {} }, 200);
  } catch (_) {}
}

function buildTelMarkdownReport(snap) {
  var sum = snap.summary || {};
  var lines = [
    '# Paragrav AI Telemetry Report (' + (snap.range || agyTelState.range) + ')',
    '',
    '- **Service Status:** ' + (sum.serviceStatus || 'operational') + ' (' + (sum.sloMode || 'smart') + ' SLO)',
    '- **Success Rate:** ' + Number(sum.successRate || 100).toFixed(1) + '% (' + (sum.requestCount || 0) + ' requests)',
    '- **Decode Speed:** ' + Number(sum.decodeTokPerSec || sum.tokPerSec || 0).toFixed(1) + ' tok/s | **Prefill:** ' + fmtTelNum(sum.prefillTokPerSec || 0) + ' tok/s | **ITL:** ' + Number(sum.itlMs || 0).toFixed(1) + 'ms',
    '- **Tokens:** Total ' + fmtTelNum(sum.totalTokens) + ' (Uncached In ' + fmtTelNum(sum.uncachedInputTokens != null ? sum.uncachedInputTokens : sum.inputTokens) + ', Cache ' + fmtTelNum(sum.cachedTokens) + ' [' + Number(sum.cacheHitRate || 0).toFixed(1) + '%], Thinking ' + fmtTelNum(sum.reasoningTokens) + ', Out ' + fmtTelNum(sum.outputTokens) + ')',
    '- **Estimated Cost:** ' + fmtTelCost(sum.estCostUsd) + ' (Cache Savings: ' + fmtTelCost(sum.cacheSavingsUsd) + ')',
    '- **Latency:** TTFT ' + fmtTelLat(sum.ttftMs) + ' · P50 ' + fmtTelLat(sum.p50Ms) + ' · P95 ' + fmtTelLat(sum.p95Ms) + ' · P99 ' + fmtTelLat(sum.p99Ms),
    '',
    '## Top Models',
    '| Model | Requests | Cache Hit | Decode | Est. Cost | Status |',
    '| :--- | ---: | ---: | ---: | ---: | :--- |'
  ];
  (snap.models || []).slice(0, 10).forEach(function (m) {
    lines.push('| ' + (m.modelLabel || m.modelId) + ' | ' + (m.requestCount || 0) + ' | ' + Number(m.cacheHitRate || 0).toFixed(1) + '% | ' + Number(m.decodeTokPerSec || m.tokPerSec || 0).toFixed(1) + ' tok/s | ' + fmtTelCost(m.estCostUsd) + ' | ' + (m.status || 'operational') + ' |');
  });
  if ((snap.insights || []).length) {
    lines.push('', '## Optimization Insights');
    snap.insights.forEach(function (it) {
      lines.push('- **[' + String(it.severity || 'tip').toUpperCase() + '] ' + it.title + '** — ' + it.detail);
    });
  }
  return lines.join('\n');
}

function exportAgyTel(format) {
  var snap = agyTelState.lastSnap || fetchAgyTelSnapshot();
  var ts = Date.now();
  if (format === 'csv') {
    var csvSnap = fetchAgyTelSnapshot({
      range: agyTelState.range, model: agyTelState.model, account: agyTelState.account,
      status: agyTelState.status, limit: 1000
    }, { silentGlobal: true });
    if (csvSnap && (csvSnap.ok || (csvSnap.recent && csvSnap.recent.length))) snap = csvSnap;
    var lines = ['timestamp,id,model,account,pool,status,status_category,decode_tok_per_sec,tok_per_sec,prefill_tok_per_sec,itl_ms,is_short_burst,input_tokens,uncached_input,output_tokens,cached_tokens,reasoning_tokens,total_tokens,ttft_ms,thinking_ms,total_latency_ms,est_cost_usd,cache_savings_usd,retries,finish_reason'];
    (snap.recent || []).forEach(function (r) {
      var unc = r.promptIncludesCache ? Math.max(0, Number(r.inputTokens || 0) - Number(r.cachedTokens || 0)) : Number(r.inputTokens || 0);
      lines.push([
        new Date(r.tsMs || 0).toISOString(), csvCell(r.id || ''), csvCell(r.modelLabel || r.modelId),
        csvCell(r.accountLabel || r.accountId), csvCell(r.pool), r.status || 0, csvCell(r.statusCategory || 'ok'),
        r.decodeTokPerSec || 0, r.tokPerSec || 0, r.prefillTokPerSec || 0, r.itlMs || 0, r.isShortBurst ? 1 : 0,
        r.inputTokens || 0, unc, r.outputTokens || 0, r.cachedTokens || 0, r.reasoningTokens || 0, r.totalTokens || 0,
        r.ttftMs || 0, r.thinkingMs || 0, r.totalLatencyMs || 0, r.estCostUsd || 0, r.cacheSavingsUsd || 0,
        r.retryCount || 0, csvCell(r.finishReason || '')
      ].join(','));
    });
    downloadTelPayload(lines.join('\n'), 'text/csv', 'paragrav-telemetry-' + agyTelState.range + '-' + ts + '.csv');
    return;
  }
  if (format === 'md') {
    downloadTelPayload(buildTelMarkdownReport(snap), 'text/markdown', 'paragrav-telemetry-report-' + agyTelState.range + '-' + ts + '.md');
    return;
  }
  downloadTelPayload(JSON.stringify(snap, null, 2), 'application/json', 'paragrav-telemetry-' + agyTelState.range + '-' + ts + '.json');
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
        if (agyTelState.confirmReset) { agyTelState.confirmReset = false; onAction(false); }
      }, 4000);
      return;
    }
    agyTelState.confirmReset = false;
    resetAgyTelHistory();
    onAction(true);
  });
  var exports = doc.createElement('div');
  exports.className = 'agy-tel-btn-row';
  var mdBtn = doc.createElement('button');
  mdBtn.type = 'button';
  mdBtn.className = 'agy-tel-pill-btn';
  mdBtn.textContent = 'Report MD';
  mdBtn.addEventListener('click', function (ev) { ev.stopPropagation(); exportAgyTel('md'); });
  var jsonBtn = doc.createElement('button');
  jsonBtn.type = 'button';
  jsonBtn.className = 'agy-tel-pill-btn';
  jsonBtn.textContent = 'JSON';
  jsonBtn.addEventListener('click', function (ev) { ev.stopPropagation(); exportAgyTel('json'); });
  var csvBtn = doc.createElement('button');
  csvBtn.type = 'button';
  csvBtn.className = 'agy-tel-pill-btn is-primary';
  csvBtn.textContent = 'Export CSV';
  csvBtn.addEventListener('click', function (ev) { ev.stopPropagation(); exportAgyTel('csv'); });
  exports.appendChild(mdBtn); exports.appendChild(jsonBtn); exports.appendChild(csvBtn);
  footer.appendChild(resetBtn); footer.appendChild(exports);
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

function renderAgyTelLivePulseInto(doc, container, onBack) {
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
    hl.appendChild(backBtn); hl.appendChild(title);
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
    expBtn.innerHTML = telExpandSvg();
    expBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      closeAgyTelPicker();
      openAgyTelObservatory(doc, 'overview');
    });
    hr.appendChild(liveBtn); hr.appendChild(expBtn);
    hdr.appendChild(hl); hdr.appendChild(hr);
    root.appendChild(hdr);

    var filterCtrl = createFilterBarController(doc, false, true, function (resetScroll) {
      updateAgyTelLivePulse(doc, false, resetScroll);
    });
    root.appendChild(filterCtrl.el);
    var scroll = doc.createElement('div');
    scroll.className = 'agy-tel-scroll';
    bindTelScrollGuard(scroll);
    root.appendChild(scroll);
    var footerCtrl = createFooterController(doc, function (force) { updateAgyTelLivePulse(doc, false, force); });
    root.appendChild(footerCtrl.el);
    container.appendChild(root);
    refs = { container: container, root: root, liveBtn: liveBtn, filterCtrl: filterCtrl, scroll: scroll, footerCtrl: footerCtrl };
    agyTelState.sheetRefs = refs;
    agyTelState.lastSheetSig = '';
  }
  updateAgyTelLivePulse(doc, false, false);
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

  var decSpd = Number(sum.decodeTokPerSec || sum.tokPerSec || 0);
  var kSpeed = doc.createElement('div');
  kSpeed.className = 'agy-tel-kpi';
  kSpeed.innerHTML = '<span class="agy-tel-kpi-lbl">Decode Speed</span><div class="agy-tel-kpi-val">' + decSpd.toFixed(1) + '<span class="agy-tel-kpi-unit">tok/s</span></div><span class="agy-tel-kpi-sub">Prefill ' + fmtTelNum(sum.prefillTokPerSec || 0) + '/s · ITL ' + Number(sum.itlMs || 0).toFixed(1) + 'ms</span>';
  kSpeed.appendChild(makeSparklineSvg(doc, snap.series, 22));
  grid.appendChild(kSpeed);

  var uncIn = Number(sum.uncachedInputTokens != null ? sum.uncachedInputTokens : sum.inputTokens || 0);
  var kTok = doc.createElement('div');
  kTok.className = 'agy-tel-kpi';
  kTok.innerHTML =
    '<span class="agy-tel-kpi-lbl">Tokens &amp; Thinking</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelNum(sum.totalTokens) + '</div>' +
    '<div class="agy-tel-tok-meta">' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#3185FF"></span>In ' + fmtTelNum(uncIn) + '</span>' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#7C3AED"></span>Cache ' + Number(sum.cacheHitRate || 0).toFixed(0) + '%</span>' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#F59E0B"></span>Think ' + fmtTelNum(sum.reasoningTokens || 0) + '</span>' +
      '<span class="agy-tel-tok-item"><span class="agy-tel-tok-dot" style="background:#0D9488"></span>Out ' + fmtTelNum(sum.outputTokens) + '</span>' +
    '</div>';
  kTok.appendChild(makeStackedBar4(doc, uncIn, sum.cachedTokens, sum.reasoningTokens, sum.outputTokens));
  grid.appendChild(kTok);

  var kReq = doc.createElement('div');
  kReq.className = 'agy-tel-kpi';
  var errPct = sum.requestCount > 0 ? ((sum.errorCount / sum.requestCount) * 100).toFixed(1) : '0.0';
  kReq.innerHTML =
    '<span class="agy-tel-kpi-lbl">Requests &amp; Health</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelNum(sum.requestCount) + '</div>' +
    '<span class="agy-tel-kpi-sub">' + (sum.errorCount || 0) + ' err (' + errPct + '%) · ' + (sum.rateLimitCount || 0) + ' rl</span>';
  grid.appendChild(kReq);

  var kCost = doc.createElement('div');
  kCost.className = 'agy-tel-kpi';
  var savText = Number(sum.cacheSavingsUsd || 0) > 0 ? ('Saved ' + fmtTelCost(sum.cacheSavingsUsd) + ' cache') : 'No cache savings yet';
  kCost.innerHTML =
    '<span class="agy-tel-kpi-lbl">Est. Cost</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelCost(sum.estCostUsd) + '</div>' +
    '<span class="agy-tel-kpi-sub" style="color:#15803D">' + escapeTelHtml(savText) + '</span>';
  grid.appendChild(kCost);

  frag.appendChild(grid);
  frag.appendChild(makeScrubAreaChartCard(doc, 'Throughput & TTFT', snap.series, agyTelState.range));

  if (!sum.requestCount && !(snap.recent || []).length) {
    var empty = doc.createElement('div');
    empty.className = 'agy-tel-empty';
    empty.innerHTML = '<strong>No AI traffic recorded yet</strong>Send a message with any Google, Custom API Key, or Local model to start tracking decode speed, tokens, reasoning, cost, and latency.';
    frag.appendChild(empty);
  } else {
    var rLbl = doc.createElement('div');
    rLbl.className = 'agy-tel-sec-lbl';
    rLbl.textContent = 'Recent Traces';
    frag.appendChild(rLbl);
    (snap.recent || []).slice(0, 5).forEach(function (r) {
      var row = doc.createElement('div');
      row.className = 'agy-tel-row';
      row.style.cursor = 'pointer';
      var bCls = 'agy-tel-badge' + (r.statusCategory === 'rate_limit' ? ' is-rl' : (r.statusCategory === 'degraded' ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : '')));
      var speedTxt = r.isShortBurst ? ('burst · ' + Number(r.tokPerSec || 0).toFixed(0) + ' tok/s') : (Number(r.decodeTokPerSec || r.tokPerSec || 0).toFixed(0) + ' tok/s');
      row.innerHTML =
        '<div class="agy-tel-row-l"><div class="agy-tel-row-name"><span class="agy-tel-ellipsis">' + escapeTelHtml(r.modelLabel || r.modelId) + '</span><span class="' + bCls + '">' + (r.status || 200) + '</span></div>' +
        '<span class="agy-tel-kpi-sub">' + escapeTelHtml(r.accountLabel || r.pool) + ' · ' + fmtTelRelTime(r.tsMs) + '</span></div>' +
        '<div class="agy-tel-row-r"><strong>' + speedTxt + ' · ' + fmtTelLat(r.totalLatencyMs) + '</strong>' + fmtTelNum(r.inputTokens) + ' in · ' + fmtTelNum(r.outputTokens) + ' out</div>';
      row.addEventListener('click', function (ev) {
        ev.stopPropagation();
        agyTelState.expandedReqId = r.id || '';
        closeAgyTelPicker();
        openAgyTelObservatory(doc, 'traffic');
      });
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
  if (!ev) return;
  var tag = (ev.target && ev.target.tagName) ? String(ev.target.tagName).toLowerCase() : '';
  var isTyping = tag === 'input' || tag === 'textarea' || tag === 'select';
  if (ev.key === 'Escape') {
    if (agyTelState.pickerOpen) { ev.preventDefault(); ev.stopPropagation(); closeAgyTelPicker(); }
    else if (agyTelState.drawerOpen && agyTelState.drawerBackdropEl) {
      ev.preventDefault(); ev.stopPropagation();
      if (agyTelState.drawerBackdropEl.parentNode) agyTelState.drawerBackdropEl.parentNode.removeChild(agyTelState.drawerBackdropEl);
      agyTelState.drawerBackdropEl = null; agyTelState.drawerOpen = false;
    } else if (agyTelState.modalOpen) {
      if (typeof window !== 'undefined' && typeof window.__agCloseSelectPicker === 'function' && window.__agCloseSelectPicker()) {
        ev.preventDefault(); ev.stopPropagation(); return;
      }
      ev.preventDefault(); ev.stopPropagation(); closeAgyTelObservatory();
    }
    return;
  }
  if (!agyTelState.modalOpen || agyTelState.pickerOpen || agyTelState.drawerOpen || isTyping) return;
  if (ev.key === ' ' || ev.code === 'Space') {
    ev.preventDefault();
    agyTelState.livePaused = !agyTelState.livePaused;
    agyTelState.lastModalSig = '';
    renderAgyTelObservatory(agyTelState.sheetDoc, false, false);
    return;
  }
  if (ev.key === '/') {
    ev.preventDefault();
    agyTelState.obsTab = 'traffic';
    agyTelState.lastModalSig = '';
    renderAgyTelObservatory(agyTelState.sheetDoc, false, true);
    setTimeout(function () {
      var inp = agyTelState.modalEl && agyTelState.modalEl.querySelector('.agy-tel-search');
      if (inp) { try { inp.focus(); } catch (_) {} }
    }, 40);
    return;
  }
  var tabMap = { '1': 'overview', '2': 'tokens', '3': 'traffic', '4': 'compare', '5': 'status', '6': 'local' };
  if (tabMap[ev.key] && agyTelState.obsTab !== tabMap[ev.key]) {
    ev.preventDefault();
    agyTelState.obsTab = tabMap[ev.key];
    agyTelState.lastModalSig = '';
    renderAgyTelObservatory(agyTelState.sheetDoc, false, true);
  }
}

function openAgyTelObservatory(doc, initialTab) {
  ensureAgyTelStyles(doc);
  closeAgyTelPicker();
  if (initialTab) agyTelState.obsTab = initialTab;
  var existing = doc.getElementById(AGY_TEL_MODAL_ID);
  if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
  if (doc && doc.activeElement && typeof doc.activeElement.focus === 'function') agyTelState.prevFocusEl = doc.activeElement;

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
  refreshTelProfileHealth();
  if (doc && typeof doc.addEventListener === 'function') doc.addEventListener('keydown', handleAgyTelGlobalEscape, true);
  renderAgyTelObservatory(doc, false, true);
  ensureAgyTelPolling();
}

function closeAgyTelObservatory() {
  closeAgyTelPicker();
  if (agyTelState.drawerBackdropEl && agyTelState.drawerBackdropEl.parentNode) {
    agyTelState.drawerBackdropEl.parentNode.removeChild(agyTelState.drawerBackdropEl);
  }
  agyTelState.drawerBackdropEl = null;
  agyTelState.drawerOpen = false;
  if (agyTelState.cooldownTimer) {
    clearInterval(agyTelState.cooldownTimer);
    agyTelState.cooldownTimer = 0;
  }
  agyTelState.modalOpen = false;
  agyTelState.modalRefs = null;
  agyTelState.lastModalSig = '';
  var doc = agyTelState.sheetDoc || (typeof document !== 'undefined' ? document : null);
  if (doc && typeof doc.removeEventListener === 'function') doc.removeEventListener('keydown', handleAgyTelGlobalEscape, true);
  if (agyTelState.modalEl && agyTelState.modalEl.parentNode) agyTelState.modalEl.parentNode.removeChild(agyTelState.modalEl);
  agyTelState.modalEl = null;
  var prevFocus = agyTelState.prevFocusEl;
  agyTelState.prevFocusEl = null;
  if (prevFocus && typeof prevFocus.focus === 'function') { try { prevFocus.focus(); } catch (_) {} }
  if (!agyTelState.sheetOpen && agyTelState.pollTimer) {
    clearInterval(agyTelState.pollTimer);
    agyTelState.pollTimer = 0;
  }
}

function renderTelInsightsInto(frag, doc, snap) {
  var card = doc.createElement('div');
  card.className = 'agy-tel-card';
  var t = doc.createElement('span');
  t.className = 'agy-tel-card-title';
  t.textContent = 'Optimization Advisor';
  card.appendChild(t);
  var list = snap.insights || [];
  if (!list.length) {
    var emp = doc.createElement('div');
    emp.className = 'agy-tel-kpi-sub';
    emp.textContent = 'Send requests to generate FinOps and latency insights.';
    card.appendChild(emp);
  } else {
    list.forEach(function (it) {
      var box = doc.createElement('div');
      var sev = it.severity || 'tip';
      box.className = 'agy-tel-insight' + (sev === 'warn' ? ' is-warn' : (sev === 'ok' ? ' is-ok' : ' is-tip'));
      box.innerHTML = '<div class="agy-tel-insight-title">' + escapeTelHtml(it.title || '') + '</div><div class="agy-tel-insight-detail">' + escapeTelHtml(it.detail || '') + '</div>';
      card.appendChild(box);
    });
  }
  frag.appendChild(card);
}

function renderTelTrafficTab(frag, doc, snap, rerender) {
  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var hud = doc.createElement('div');
  hud.className = 'agy-tel-kpi-grid-4';
  hud.innerHTML =
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Decode Speed</span><div class="agy-tel-kpi-val">' + Number(sum.decodeTokPerSec || sum.tokPerSec || 0).toFixed(0) + '<span class="agy-tel-kpi-unit">tok/s</span></div></div>' +
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Requests</span><div class="agy-tel-kpi-val">' + fmtTelNum(sum.requestCount) + '</div></div>' +
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Avg TTFT</span><div class="agy-tel-kpi-val">' + fmtTelLat(sum.ttftMs) + '</div></div>' +
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Est. Cost</span><div class="agy-tel-kpi-val">' + fmtTelCost(sum.estCostUsd) + '</div></div>';
  frag.appendChild(hud);

  var ctrlCard = doc.createElement('div');
  ctrlCard.className = 'agy-tel-card';
  var topRow = doc.createElement('div');
  topRow.style.cssText = 'display:flex;gap:6px;align-items:center;flex-wrap:wrap;';
  var search = doc.createElement('input');
  search.type = 'text';
  search.className = 'agy-tel-search';
  search.style.cssText = 'flex:1 1 160px;min-width:120px;';
  search.placeholder = 'Search model, account, status, error...';
  search.value = agyTelState.trafficSearch || '';
  search.addEventListener('input', function () {
    agyTelState.trafficSearch = search.value || '';
    var selStart = search.selectionStart;
    var selEnd = search.selectionEnd;
    agyTelState.lastModalSig = '';
    renderAgyTelObservatory(doc, false, false);
    var again = agyTelState.modalEl && agyTelState.modalEl.querySelector('.agy-tel-search');
    if (again) {
      try {
        again.focus();
        if (typeof selStart === 'number' && typeof selEnd === 'number') again.setSelectionRange(selStart, selEnd);
      } catch (_) {}
    }
  });
  topRow.appendChild(search);
  var sortSel = doc.createElement('select');
  sortSel.className = 'agy-tel-input';
  sortSel.setAttribute('data-picker-title', 'Sort Traffic');
  sortSel.setAttribute('aria-label', 'Sort Traffic');
  sortSel.style.cssText = 'width:auto;min-width:118px;';
  [
    { id: 'newest', label: 'Newest' }, { id: 'slowest', label: 'Slowest' },
    { id: 'largest', label: 'Largest Ctx' }, { id: 'cost', label: 'Highest Cost' }, { id: 'fastest', label: 'Fastest Decode' }
  ].forEach(function (s) {
    var o = doc.createElement('option');
    o.value = s.id; o.textContent = s.label;
    if ((agyTelState.trafficSort || 'newest') === s.id) o.selected = true;
    sortSel.appendChild(o);
  });
  sortSel.addEventListener('change', function () {
    agyTelState.trafficSort = sortSel.value || 'newest';
    rerender();
  });
  topRow.appendChild(sortSel);
  ctrlCard.appendChild(topRow);

  var chips = doc.createElement('div');
  chips.className = 'agy-tel-chips';
  [
    { id: 'all', label: 'All' }, { id: 'slow', label: 'Slow' }, { id: 'rate_limit', label: '429' },
    { id: 'error', label: 'Errors' }, { id: 'cached', label: 'Cached' }, { id: 'thinking', label: 'Thinking' },
    { id: 'retried', label: 'Retried' }, { id: 'hybrid', label: 'Hybrid' }
  ].forEach(function (ch) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-chip' + ((agyTelState.trafficChip || 'all') === ch.id ? ' is-active' : '');
    b.textContent = ch.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyTelState.trafficChip = ch.id;
      rerender();
    });
    chips.appendChild(b);
  });
  ctrlCard.appendChild(chips);
  frag.appendChild(ctrlCard);

  var q = String(agyTelState.trafficSearch || '').trim().toLowerCase();
  var chip = agyTelState.trafficChip || 'all';
  var reqs = (snap.recent || []).filter(function (r) {
    if (chip === 'slow' && r.statusCategory !== 'degraded') return false;
    if (chip === 'rate_limit' && r.statusCategory !== 'rate_limit' && r.status !== 429) return false;
    if (chip === 'error' && r.statusCategory !== 'error' && r.statusCategory !== 'rate_limit') return false;
    if (chip === 'cached' && Number(r.cachedTokens || 0) <= 0) return false;
    if (chip === 'thinking' && Number(r.reasoningTokens || 0) <= 0 && Number(r.thinkingMs || 0) <= 0) return false;
    if (chip === 'retried' && Number(r.retryCount || 0) <= 0) return false;
    if (chip === 'hybrid' && !r.isHybrid) return false;
    if (q) {
      var hay = [r.id, r.modelId, r.modelLabel, r.accountLabel, r.pool, r.status, r.errorSnippet, r.finishReason].join(' ').toLowerCase();
      if (hay.indexOf(q) < 0) return false;
    }
    return true;
  });
  var sortKey = agyTelState.trafficSort || 'newest';
  reqs.sort(function (a, b) {
    if (sortKey === 'slowest') return Number(b.totalLatencyMs || 0) - Number(a.totalLatencyMs || 0);
    if (sortKey === 'largest') return Number(b.inputTokens || 0) - Number(a.inputTokens || 0);
    if (sortKey === 'cost') return Number(b.estCostUsd || 0) - Number(a.estCostUsd || 0);
    if (sortKey === 'fastest') return Number(b.decodeTokPerSec || b.tokPerSec || 0) - Number(a.decodeTokPerSec || a.tokPerSec || 0);
    return Number(b.tsMs || 0) - Number(a.tsMs || 0);
  });

  if (!reqs.length) {
    var empT = doc.createElement('div');
    empT.className = 'agy-tel-empty';
    empT.innerHTML = '<strong>No matching traces</strong>Adjust search, status chips, or time filters to inspect requests.';
    frag.appendChild(empT);
    return;
  }

  reqs.forEach(function (r) {
    var expanded = agyTelState.expandedReqId === r.id;
    var card = doc.createElement('div');
    var stCls = (r.statusCategory === 'rate_limit' || r.statusCategory === 'degraded') ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : '');
    card.className = 'agy-tel-req-card' + stCls + (expanded ? ' is-expanded' : '');
    var bCls = 'agy-tel-badge' + ((r.statusCategory === 'rate_limit' || r.statusCategory === 'degraded') ? ' is-rl' : (r.statusCategory === 'error' ? ' is-err' : ''));
    var badgeTxt = String(r.status || 200) + (r.statusCategory === 'degraded' ? ' slow' : (r.statusCategory === 'rate_limit' ? ' 429' : ''));
    var speedBadge = r.isShortBurst ? '<span class="agy-tel-badge is-pool">burst · ' + Number(r.tokPerSec || 0).toFixed(0) + ' tok/s</span>' : '';
    var finBadge = r.finishReason ? '<span class="agy-tel-badge is-pool">' + escapeTelHtml(r.finishReason) + '</span>' : '';
    var top = doc.createElement('div');
    top.className = 'agy-tel-card-hdr';
    top.innerHTML =
      '<div class="agy-tel-row-name" style="flex:1 1 auto"><span class="agy-tel-ellipsis">' + escapeTelHtml(r.modelLabel || r.modelId) + '</span>' +
      '<span class="agy-tel-badge is-pool">' + escapeTelHtml(r.accountLabel || r.pool) + '</span>' +
      '<span class="' + bCls + '">' + badgeTxt + '</span>' + finBadge + speedBadge + '</div>' +
      '<span class="agy-tel-kpi-sub" style="font-variant-numeric:tabular-nums">' + fmtTelFullTime(r.tsMs) + ' · ' + fmtTelRelTime(r.tsMs) + '</span>';
    card.appendChild(top);

    var decStr = r.isShortBurst ? ('burst · E2E ' + Number(r.tokPerSec || 0).toFixed(1) + ' tok/s') : (Number(r.decodeTokPerSec || r.tokPerSec || 0).toFixed(1) + ' tok/s');
    var meta = doc.createElement('div');
    meta.className = 'agy-tel-kpi-sub';
    meta.textContent = decStr + ' · TTFT ' + fmtTelLat(r.ttftMs) + ' · Total ' + fmtTelLat(r.totalLatencyMs) + ' · ' + fmtTelCost(r.estCostUsd) + (r.retryCount > 0 ? (' · Retry ' + r.retryCount) : '');
    card.appendChild(meta);

    if (expanded) {
      var cacheDenom = r.promptIncludesCache ? Number(r.inputTokens || 0) : (Number(r.inputTokens || 0) + Number(r.cachedTokens || 0));
      var cPct = cacheDenom > 0 ? Math.round((Number(r.cachedTokens || 0) / cacheDenom) * 100) : 0;
      var uncIn = r.promptIncludesCache ? Math.max(0, Number(r.inputTokens || 0) - Number(r.cachedTokens || 0)) : Number(r.inputTokens || 0);
      var pills = doc.createElement('div');
      pills.className = 'agy-tel-legend';
      pills.innerHTML =
        '<span class="agy-tel-badge is-pool">Uncached In ' + fmtTelNum(uncIn) + '</span>' +
        '<span class="agy-tel-badge is-pool">Cache ' + fmtTelNum(r.cachedTokens) + ' (' + cPct + '%)</span>' +
        '<span class="agy-tel-badge is-pool">Think ' + fmtTelNum(r.reasoningTokens) + '</span>' +
        '<span class="agy-tel-badge is-pool">Out ' + fmtTelNum(r.outputTokens) + '</span>' +
        '<span class="agy-tel-badge is-ok-soft">Cost ' + fmtTelCost(r.estCostUsd) + '</span>';
      card.appendChild(pills);
      card.appendChild(makeGanttWaterfall(doc, r));
      if (r.errorSnippet) {
        var eb = doc.createElement('div');
        eb.className = 'agy-tel-err-box';
        eb.textContent = r.errorSnippet;
        card.appendChild(eb);
      }
      var actRow = doc.createElement('div');
      actRow.className = 'agy-tel-btn-row';
      var copyBtn = doc.createElement('button');
      copyBtn.type = 'button';
      copyBtn.className = 'agy-tel-pill-btn';
      copyBtn.textContent = 'Copy JSON';
      copyBtn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        try {
          var txt = JSON.stringify(r, null, 2);
          if (navigator && navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(txt);
          else if (window.Android && typeof window.Android.copyToClipboard === 'function') window.Android.copyToClipboard(getAgyTelBridgeToken(), txt);
        } catch (_) {}
        copyBtn.textContent = 'Copied!';
        setTimeout(function () { copyBtn.textContent = 'Copy JSON'; }, 1500);
      });
      actRow.appendChild(copyBtn);
      card.appendChild(actRow);
    }
    card.addEventListener('click', function () {
      agyTelState.expandedReqId = expanded ? '' : (r.id || '');
      rerender();
    });
    frag.appendChild(card);
  });
}

function renderTelTokensTab(frag, doc, snap, rerender) {
  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var budget = loadTelDailyBudget();
  var dailyProjected = Number(sum.estCostUsd || 0);
  var budgetPct = Math.min(100, Math.max(0, (dailyProjected / Math.max(0.01, budget)) * 100));
  var monthlyProj = dailyProjected * 30;

  var fin3 = doc.createElement('div');
  fin3.className = 'agy-tel-bento-3';

  // 1. Est Spend & Budget
  var cSpend = doc.createElement('div');
  cSpend.className = 'agy-tel-card';
  cSpend.innerHTML =
    '<span class="agy-tel-kpi-lbl">Est. Total Spend</span>' +
    '<div class="agy-tel-kpi-val">' + fmtTelCost(sum.estCostUsd) + '</div>' +
    '<span class="agy-tel-kpi-sub">30d projection: ' + fmtTelCost(monthlyProj) + ' · Budget ' + fmtTelCost(budget) + '</span>' +
    '<div class="agy-tel-pct-track" style="margin-top:4px"><div class="agy-tel-pct-fill" style="width:' + budgetPct.toFixed(1) + '%;background:' + (budgetPct >= 90 ? '#EF4444' : '#3185FF') + '"></div></div>';
  var editBtn = doc.createElement('button');
  editBtn.type = 'button';
  editBtn.className = 'agy-tel-pill-btn';
  editBtn.textContent = 'Edit Budget & Rates';
  editBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var bWrap = doc.createElement('div');
    bWrap.className = 'agy-tel-form-row';
    var bInp = doc.createElement('input');
    bInp.type = 'number'; bInp.step = '0.5'; bInp.className = 'agy-tel-input'; bInp.value = String(budget);
    bWrap.innerHTML = '<span>Daily $</span>';
    bWrap.appendChild(bInp);

    var mWrap = doc.createElement('div');
    mWrap.className = 'agy-tel-form-row';
    var mInp = doc.createElement('input');
    mInp.type = 'text'; mInp.className = 'agy-tel-input'; mInp.placeholder = 'e.g. deepseek-v4.1-flash:0.14,0.035,0.56';
    var curP = loadTelCustomPrices();
    mInp.value = Object.keys(curP).map(function (k) { var v = curP[k]; return k + ':' + [v.input, v.cachedInput, v.output].join(','); }).join('; ');
    mWrap.innerHTML = '<span>Rates</span>';
    mWrap.appendChild(mInp);

    var saveB = doc.createElement('button');
    saveB.type = 'button';
    saveB.className = 'agy-tel-pill-btn is-primary';
    saveB.textContent = 'Save FinOps Settings';
    saveB.addEventListener('click', function (ev2) {
      ev2.stopPropagation();
      saveTelDailyBudget(Number(bInp.value || 10));
      var parsed = {};
      String(mInp.value || '').split(';').forEach(function (entry) {
        var parts = entry.split(':');
        if (parts.length === 2 && parts[0].trim()) {
          var nums = parts[1].split(',').map(Number);
          if (nums.length >= 3 && nums.every(function (x) { return isFinite(x) && x >= 0; })) {
            parsed[parts[0].trim()] = { input: nums[0], cachedInput: nums[1], output: nums[2], reasoning: nums[3] != null ? nums[3] : nums[2] };
          }
        }
      });
      saveTelCustomPrices(parsed);
      if (agyTelState.drawerBackdropEl && agyTelState.drawerBackdropEl.parentNode) agyTelState.drawerBackdropEl.parentNode.removeChild(agyTelState.drawerBackdropEl);
      agyTelState.drawerBackdropEl = null; agyTelState.drawerOpen = false;
      rerender();
    });
    var note = doc.createElement('div');
    note.className = 'agy-tel-kpi-sub';
    note.textContent = 'Rates format (USD per 1M tokens): modelSubstring:input,cachedInput,output[,reasoning]';
    openTelDrawer(doc, 'FinOps Budget & Custom Rates', [bWrap, mWrap, note, saveB]);
  });
  cSpend.appendChild(editBtn);
  fin3.appendChild(cSpend);

  // 2. Prompt Cache ROI
  var cCache = doc.createElement('div');
  cCache.className = 'agy-tel-card';
  cCache.innerHTML =
    '<span class="agy-tel-kpi-lbl">Prompt Cache ROI</span>' +
    '<div class="agy-tel-kpi-val" style="color:#15803D">' + fmtTelCost(sum.cacheSavingsUsd) + ' saved</div>' +
    '<div class="agy-tel-kpi-sub">Cache Hit ' + Number(sum.cacheHitRate || 0).toFixed(1) + '% · ' + fmtTelNum(sum.cachedTokens) + ' cached</div>' +
    '<div class="agy-tel-kpi-sub">Est. prefill time saved: ' + fmtTelLat(sum.prefillSavedMs || 0) + '</div>';
  fin3.appendChild(cCache);

  // 3. Live Provider Balances
  var cBal = doc.createElement('div');
  cBal.className = 'agy-tel-card';
  var balHdr = doc.createElement('div');
  balHdr.className = 'agy-tel-card-hdr';
  balHdr.innerHTML = '<span class="agy-tel-kpi-lbl">Provider Balances</span>';
  var syncBalBtn = doc.createElement('button');
  syncBalBtn.type = 'button';
  syncBalBtn.className = 'agy-tel-chip';
  syncBalBtn.textContent = 'Sync';
  syncBalBtn.addEventListener('click', function (ev) {
    ev.stopPropagation();
    var cfg = loadTelAiConfigSafe();
    var profs = (cfg.profiles || []).filter(function (p) {
      var pid = String(p.providerId || '').toLowerCase();
      return pid === 'openrouter' || pid === 'deepseek' || pid === 'commandcode' || pid === 'xai';
    });
    if (!profs.length) {
      syncBalBtn.textContent = 'No Keys';
      return;
    }
    syncBalBtn.textContent = 'Syncing...';
    Promise.all(profs.map(function (p) { return telProfileUsage(p.id).then(function (res) { return { p: p, res: res }; }); })).then(function () {
      rerender();
    });
  });
  balHdr.appendChild(syncBalBtn);
  cBal.appendChild(balHdr);

  var cfg = loadTelAiConfigSafe();
  var supportedProfs = (cfg.profiles || []).filter(function (p) {
    var pid = String(p.providerId || '').toLowerCase();
    return pid === 'openrouter' || pid === 'deepseek' || pid === 'commandcode' || pid === 'xai';
  });
  if (!supportedProfs.length) {
    var nb = doc.createElement('div');
    nb.className = 'agy-tel-kpi-sub';
    nb.textContent = 'Add OpenRouter, DeepSeek, CommandCode, or xAI keys to sync live balances.';
    cBal.appendChild(nb);
  } else {
    supportedProfs.slice(0, 4).forEach(function (p) {
      var row = doc.createElement('div');
      row.className = 'agy-tel-kpi-sub';
      row.style.color = 'var(--foreground, #111827)';
      var cached = agyTelState.providerBalances[p.id];
      var balText = 'Tap Sync';
      if (cached && cached.quota) {
        var q = cached.quota;
        if (q.creditsRemaining != null) balText = fmtTelCost(q.creditsRemaining) + ' left';
        else if (q.remainingPercent != null && q.remainingPercent >= 0) balText = q.remainingPercent + '% quota left';
        else if (q.balances && q.balances.length) balText = q.balances[0].totalBalance + ' ' + (q.balances[0].currency || '');
        else balText = cached.ok ? 'Synced' : 'Unavailable';
      }
      row.innerHTML = '<span class="agy-tel-ellipsis">' + escapeTelHtml(p.name || p.providerId) + '</span> <strong style="float:right">' + escapeTelHtml(balText) + '</strong>';
      cBal.appendChild(row);
    });
  }
  fin3.appendChild(cBal);
  frag.appendChild(fin3);

  var row2 = doc.createElement('div');
  row2.className = 'agy-tel-bento-2';
  var leftCol = doc.createElement('div');
  leftCol.style.cssText = 'display:flex;flex-direction:column;gap:10px;min-width:0;';
  leftCol.appendChild(makeTokenBreakdownChartCard(doc, '4-Segment Token Composition', snap.series, agyTelState.range, agyTelState.chartMode, agyTelState.trimIdle, function (m, t) {
    agyTelState.chartMode = m; agyTelState.trimIdle = Boolean(t); agyTelState.lastModalSig = ''; renderAgyTelObservatory(doc, false, false);
  }));
  leftCol.appendChild(makeContextHistogramCard(doc, snap.contextHistogram));
  row2.appendChild(leftCol);

  var rightCol = doc.createElement('div');
  rightCol.style.cssText = 'display:flex;flex-direction:column;gap:10px;min-width:0;';
  var tmpFrag = doc.createDocumentFragment();
  renderTelInsightsInto(tmpFrag, doc, snap);
  while (tmpFrag.firstChild) rightCol.appendChild(tmpFrag.firstChild);

  // Top Models by Cost table
  var tblCard = doc.createElement('div');
  tblCard.className = 'agy-tel-card';
  tblCard.innerHTML = '<span class="agy-tel-card-title">Models by Token &amp; Cost</span>';
  var wrap = doc.createElement('div');
  wrap.className = 'agy-tel-matrix-wrap';
  var tbl = doc.createElement('table');
  tbl.className = 'agy-tel-matrix';
  tbl.innerHTML = '<thead><tr><th>Model</th><th>Calls</th><th>Avg Ctx</th><th>Cache</th><th>Think/Out</th><th>Cost</th></tr></thead><tbody></tbody>';
  var tb = tbl.querySelector('tbody');
  (snap.models || []).slice(0, 8).forEach(function (m) {
    var tr = doc.createElement('tr');
    var avgCtx = m.requestCount > 0 ? Math.round(Number(m.inputTokens || 0) / Number(m.requestCount)) : 0;
    tr.innerHTML =
      '<td><span class="agy-tel-ellipsis" style="max-width:140px;display:inline-block;font-weight:600">' + escapeTelHtml(m.modelLabel || m.modelId) + '</span></td>' +
      '<td>' + (m.requestCount || 0) + '</td><td>' + fmtTelNum(avgCtx) + '</td>' +
      '<td>' + Number(m.cacheHitRate || 0).toFixed(0) + '%</td>' +
      '<td>' + fmtTelNum(m.reasoningTokens || 0) + ' / ' + fmtTelNum(m.outputTokens || 0) + '</td>' +
      '<td><strong>' + fmtTelCost(m.estCostUsd) + '</strong></td>';
    tb.appendChild(tr);
  });
  wrap.appendChild(tbl);
  tblCard.appendChild(wrap);
  rightCol.appendChild(tblCard);
  row2.appendChild(rightCol);
  frag.appendChild(row2);
}

function renderTelCompareTab(frag, doc, snap, rerender) {
  var modeRow = doc.createElement('div');
  modeRow.className = 'agy-tel-seg';
  [{ id: 'models', label: 'Models' }, { id: 'accounts', label: 'Accounts / Keys' }].forEach(function (opt) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn' + (agyTelState.compareMode === opt.id ? ' is-active' : '');
    b.textContent = opt.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyTelState.compareMode = opt.id;
      rerender();
    });
    modeRow.appendChild(b);
  });
  frag.appendChild(modeRow);

  var compareList = agyTelState.compareMode === 'accounts' ? (snap.accounts || []) : (snap.models || []);
  var grid2 = doc.createElement('div');
  grid2.className = 'agy-tel-bento-2';
  grid2.appendChild(makeParetoScatterCard(doc, compareList, agyTelState.paretoMode, function (m) {
    agyTelState.paretoMode = m; rerender();
  }));
  grid2.appendChild(makeMultiLineChartCard(
    doc,
    agyTelState.compareMode === 'accounts' ? 'Account Speed Comparison (tok/s)' : 'Model Speed Comparison (tok/s)',
    compareList, snap.series, agyTelState.compareMode, agyTelState.range
  ));
  frag.appendChild(grid2);

  frag.appendChild(makeActivityMatrixCard(doc, snap, agyTelState, {
    onChange: rerender,
    onHmClick: function () { rerender(); },
    onPunchClick: function (dow, hr) {
      agyTelState.obsTab = 'traffic';
      agyTelState.trafficChip = 'all';
      agyTelState.trafficSearch = '';
      rerender();
    }
  }));

  var mList = (agyTelState.compareMode === 'accounts' ? (snap.accounts || []) : (snap.models || [])).slice();
  mList.forEach(function (item) {
    var c = doc.createElement('div');
    c.className = 'agy-tel-card';
    c.style.cursor = 'pointer';
    var name = item.accountLabel || item.modelLabel || item.modelId || item.accountId;
    var stCls = 'agy-tel-badge' + (item.status === 'degraded' ? ' is-rl' : (item.status === 'error' ? ' is-err' : ''));
    var stLbl = item.status === 'degraded' ? 'Slow/Limit' : (item.status === 'error' ? 'Error' : 'Operational');
    var idVal = agyTelState.compareMode === 'accounts' ? item.accountId : item.modelId;
    c.innerHTML =
      '<div class="agy-tel-card-hdr"><span class="agy-tel-card-title agy-tel-ellipsis">' + escapeTelHtml(name) + '</span>' +
      '<div class="agy-tel-btn-row"><span class="agy-tel-badge is-pool">Score ' + (item.efficiencyScore || 0) + '</span><span class="' + stCls + '">' + stLbl + '</span></div></div>' +
      '<div class="agy-tel-card-hdr"><span class="agy-tel-kpi-sub">' + fmtTelNum(item.requestCount) + ' req · Decode ' + Number(item.decodeTokPerSec || item.tokPerSec || 0).toFixed(0) + ' tok/s · TTFT ' + fmtTelLat(item.ttftMs || 0) + ' · P95 ' + fmtTelLat(item.p95Ms || 0) + ' · Cache ' + Number(item.cacheHitRate || 0).toFixed(0) + '% · ' + fmtTelCost(item.estCostUsd) + '</span>' +
      '<strong>' + fmtTelNum(item.totalTokens) + ' tok</strong></div>';
    c.appendChild(makeStackedBar4(doc, item.uncachedInputTokens != null ? item.uncachedInputTokens : item.inputTokens, item.cachedTokens, item.reasoningTokens, item.outputTokens));
    c.appendChild(makeUptimeStrip(doc, item.uptimeSlots));
    c.addEventListener('click', function () {
      if (agyTelState.compareMode === 'accounts') agyTelState.account = idVal;
      else agyTelState.model = idVal;
      agyTelState.obsTab = 'traffic';
      rerender();
    });
    frag.appendChild(c);
  });
}

function renderTelStatusTab(frag, doc, snap, rerender) {
  var sum = snap.summary || emptyAgyTelSnapshot().summary;
  var relCard = doc.createElement('div');
  relCard.className = 'agy-tel-card';
  var relHdr = doc.createElement('div');
  relHdr.className = 'agy-tel-card-hdr';
  relHdr.innerHTML = '<span class="agy-tel-card-title">Global Reliability · ' + Number(sum.successRate || 100).toFixed(1) + '% OK</span>';
  var sloSeg = doc.createElement('div');
  sloSeg.className = 'agy-tel-seg';
  [{ id: 'smart', label: 'Smart SLO' }, { id: 'strict', label: 'Strict' }].forEach(function (o) {
    var b = doc.createElement('button');
    b.type = 'button';
    b.className = 'agy-tel-seg-btn' + (agyTelState.sloMode === o.id ? ' is-active' : '');
    b.textContent = o.label;
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      agyTelState.sloMode = o.id;
      saveTelSloMode(o.id);
      rerender();
    });
    sloSeg.appendChild(b);
  });
  relHdr.appendChild(sloSeg);
  relCard.appendChild(relHdr);
  relCard.appendChild(makeUptimeStrip(doc, snap.uptimeSlots));
  var tax = snap.errorTaxonomy || {};
  var taxRow = doc.createElement('div');
  taxRow.className = 'agy-tel-chips';
  [
    { l: '429 Rate Limit', v: tax.rateLimit || 0 },
    { l: '5xx Server', v: tax.server5xx || 0 },
    { l: 'Network/TLS', v: tax.network || 0 },
    { l: '401/403 Auth', v: tax.auth || 0 },
    { l: 'Client 4xx', v: tax.client4xx || 0 },
    { l: 'Aborted', v: tax.aborted || 0 }
  ].forEach(function (t) {
    var sp = doc.createElement('span');
    sp.className = 'agy-tel-badge ' + (t.v > 0 ? 'is-rl' : 'is-pool');
    sp.textContent = t.l + ': ' + t.v;
    taxRow.appendChild(sp);
  });
  relCard.appendChild(taxRow);
  frag.appendChild(relCard);

  var health = refreshTelProfileHealth();
  var cfg = loadTelAiConfigSafe();
  var profByAcct = {};
  (cfg.profiles || []).forEach(function (p) {
    profByAcct['byok:' + p.id] = p;
    profByAcct['local:' + p.id] = p;
    profByAcct['google:' + p.id] = p;
  });

  var accts = snap.accounts || [];
  if (!accts.length) {
    var empS = doc.createElement('div');
    empS.className = 'agy-tel-empty';
    empS.innerHTML = '<strong>No providers tracked yet</strong>Health status, cooldown timers, and circuit-breaker actions appear after your first request.';
    frag.appendChild(empS);
  } else {
    accts.forEach(function (a) {
      var pid = String(a.accountId || '').replace(/^[^:]+:/, '');
      var pHealth = (health.profiles && health.profiles[pid]) || null;
      var prof = profByAcct[a.accountId] || null;
      var rawStatus = pHealth && pHealth.inCooldown ? 'cooldown' : (pHealth ? pHealth.status : a.status);
      var isErrSt = rawStatus === 'error' || rawStatus === 'auth_error' || rawStatus === 'server_error' || rawStatus === 'network_error';
      var isDegSt = rawStatus === 'degraded' || rawStatus === 'rate_limited' || rawStatus === 'exhausted' || rawStatus === 'cooldown';
      var row = doc.createElement('div');
      row.className = 'agy-tel-card';
      var bCls = 'agy-tel-badge' + (isErrSt ? ' is-err' : (isDegSt ? ' is-rl' : ''));
      var cooldownUntil = (rawStatus === 'cooldown' && pHealth) ? Number(pHealth.cooldownUntilMs || 0) : 0;
      var cooldownAttr = cooldownUntil > Date.now() ? (' data-cooldown-until="' + cooldownUntil + '"') : '';
      var lbl = rawStatus === 'cooldown'
        ? ('Cooldown ' + fmtTelCountdown(Math.max(0, cooldownUntil - Date.now())))
        : (isErrSt ? 'Error' : (isDegSt ? 'Rate Limited' : 'Healthy'));
      var hdr = doc.createElement('div');
      hdr.className = 'agy-tel-card-hdr';
      hdr.innerHTML =
        '<div class="agy-tel-row-name" style="flex:1 1 auto"><span class="agy-tel-ellipsis">' + escapeTelHtml(a.accountLabel || a.accountId) + '</span><span class="' + bCls + '"' + cooldownAttr + '>' + lbl + '</span></div>' +
        '<div style="text-align:right"><strong>' + fmtTelLat(a.avgLatencyMs) + '</strong> <span class="agy-tel-kpi-sub">' + Number(a.decodeTokPerSec || a.tokPerSec || 0).toFixed(0) + ' tok/s</span></div>';
      row.appendChild(hdr);

      var sub = doc.createElement('div');
      sub.className = 'agy-tel-kpi-sub';
      sub.textContent = fmtTelNum(a.requestCount) + ' req · ' + (a.rateLimitCount || 0) + ' rl · ' + (a.errorCount || 0) + ' err' + (pHealth && pHealth.lastError ? (' · ' + pHealth.lastError) : (a.lastError ? (' · ' + a.lastError) : ''));
      row.appendChild(sub);
      row.appendChild(makeUptimeStrip(doc, a.uptimeSlots));

      var actRow = doc.createElement('div');
      actRow.className = 'agy-tel-btn-row-sm';
      if (a.lastError || (pHealth && pHealth.lastError)) {
        var fullErr = (pHealth && pHealth.lastError) || a.lastError;
        var viewErrBtn = doc.createElement('button');
        viewErrBtn.type = 'button';
        viewErrBtn.className = 'agy-tel-pill-btn';
        viewErrBtn.textContent = 'View Full Error';
        viewErrBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          var box = doc.createElement('div');
          box.className = 'agy-tel-err-box';
          box.textContent = fullErr;
          openTelDrawer(doc, 'Full Error · ' + (a.accountLabel || a.accountId), [box]);
        });
        actRow.appendChild(viewErrBtn);
      }
      if (prof) {
        var testBtn = doc.createElement('button');
        testBtn.type = 'button';
        testBtn.className = 'agy-tel-pill-btn is-primary';
        var testRes = agyTelState.profileTestResults[prof.id];
        testBtn.textContent = testRes ? (testRes.ok ? ('Ping OK (' + fmtTelLat(testRes.latencyMs) + ')') : 'Ping Failed') : 'Ping Test';
        testBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          testBtn.textContent = 'Pinging...';
          telProfileTest(prof).then(function (r) {
            agyTelState.profileTestResults[prof.id] = r;
            rerender();
          });
        });
        actRow.appendChild(testBtn);

        var rstBtn = doc.createElement('button');
        rstBtn.type = 'button';
        rstBtn.className = 'agy-tel-pill-btn' + (isDegSt || isErrSt ? ' is-danger' : '');
        rstBtn.textContent = isDegSt || isErrSt ? 'Clear Cooldown' : 'Reset Health';
        rstBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          try {
            if (window.Android && typeof window.Android.resetAiProfileHealth === 'function') {
              window.Android.resetAiProfileHealth(getAgyTelBridgeToken(), String(prof.id || ''));
            }
          } catch (_) {}
          refreshTelProfileHealth();
          rerender();
        });
        actRow.appendChild(rstBtn);
      }
      row.appendChild(actRow);
      frag.appendChild(row);
    });
  }

  var switches = (health && health.recentSwitches) || [];
  var swCard = doc.createElement('div');
  swCard.className = 'agy-tel-card';
  swCard.innerHTML = '<span class="agy-tel-card-title">Recent Failover Switches</span>';
  if (!switches.length) {
    var nsw = doc.createElement('div');
    nsw.className = 'agy-tel-kpi-sub';
    nsw.textContent = 'No failover switches recorded.';
    swCard.appendChild(nsw);
  } else {
    switches.slice(0, 6).forEach(function (sw) {
      var row = doc.createElement('div');
      row.className = 'agy-tel-row';
      row.innerHTML =
        '<div class="agy-tel-row-l"><div class="agy-tel-row-name"><span>' + escapeTelHtml(sw.fromName || sw.fromId || 'prev') + ' → ' + escapeTelHtml(sw.toName || sw.toId || 'next') + '</span></div>' +
        '<span class="agy-tel-kpi-sub">' + escapeTelHtml(sw.reason || '') + ' · ' + escapeTelHtml(sw.modelUsed || '') + '</span></div>' +
        '<div class="agy-tel-row-r">' + fmtTelRelTime(sw.timestampMs) + '</div>';
      swCard.appendChild(row);
    });
  }
  frag.appendChild(swCard);
}

function renderTelLocalAiTab(frag, doc, snap) {
  var local = refreshTelLocalAiState() || {};
  var hw = local.resources || local.hardware || local.device || local;
  var vramUsed = Number(hw.vramUsedMb || hw.gpuVramMb || 0);
  var vramTotal = Number(hw.vramTotalMb || hw.gpuVramMb || 0);
  var vramPct = vramTotal > 0 ? Math.round((vramUsed / vramTotal) * 100) : 0;
  var gpuName = hw.gpuName || 'No GPU detected';
  var ramTotal = Number(hw.totalRamMb || 0);
  var ramAvail = Number(hw.availRamMb || 0);

  var grid2 = doc.createElement('div');
  grid2.className = 'agy-tel-bento-2';

  var gpuCard = doc.createElement('div');
  gpuCard.className = 'agy-tel-card';
  gpuCard.appendChild(makeRingGaugeSvg(doc, vramPct, gpuName, vramTotal > 0 ? (fmtTelNum(vramUsed) + ' / ' + fmtTelNum(vramTotal) + ' MB VRAM') : 'GPU VRAM telemetry unavailable', '#3185FF'));
  var caps = doc.createElement('div');
  caps.className = 'agy-tel-chips';
  [
    { l: 'CUDA', on: Boolean(hw.cudaReady) },
    { l: 'Vulkan', on: Boolean(hw.vulkanReady) },
    { l: 'OpenCL', on: Boolean(hw.openclReady) },
    { l: 'NPU', on: Boolean(hw.npuDetected) }
  ].forEach(function (c) {
    var sp = doc.createElement('span');
    sp.className = 'agy-tel-badge ' + (c.on ? 'is-ok-soft' : 'is-pool');
    sp.textContent = c.l + (c.on ? ' Ready' : ' Off');
    caps.appendChild(sp);
  });
  gpuCard.appendChild(caps);
  grid2.appendChild(gpuCard);

  var sysCard = doc.createElement('div');
  sysCard.className = 'agy-tel-card';
  sysCard.innerHTML =
    '<span class="agy-tel-card-title">Local Runtime &amp; Host</span>' +
    '<div class="agy-tel-kpi-sub">CPU: ' + escapeTelHtml(hw.cpuName || hw.socModel || hw.cpuArchLabel || 'Unknown') + ' (' + (hw.cpuCores || hw.logicalCores || 0) + ' cores)</div>' +
    '<div class="agy-tel-kpi-sub">RAM: ' + (ramTotal > 0 ? (fmtTelNum(ramAvail) + ' / ' + fmtTelNum(ramTotal) + ' MB available') : 'N/A') + '</div>' +
    '<div class="agy-tel-kpi-sub">Server: ' + (local.running ? 'Running' : 'Stopped') + (local.activeModelId ? (' · Model ' + escapeTelHtml(local.activeModelId)) : '') + '</div>' +
    '<div class="agy-tel-kpi-sub">Backend: ' + escapeTelHtml(local.backend || hw.recommendedBackend || 'auto') + (local.port ? (' · Port ' + local.port) : '') + '</div>';
  grid2.appendChild(sysCard);
  frag.appendChild(grid2);

  // Local Pool telemetry KPIs
  var localSnap = fetchAgyTelSnapshot({ account: 'local' }, { silentGlobal: true });
  var lsum = (localSnap && localSnap.summary) || {};
  var lhud = doc.createElement('div');
  lhud.className = 'agy-tel-kpi-grid-4';
  lhud.innerHTML =
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Local Decode</span><div class="agy-tel-kpi-val">' + Number(lsum.decodeTokPerSec || lsum.tokPerSec || 0).toFixed(1) + '<span class="agy-tel-kpi-unit">tok/s</span></div></div>' +
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Local Requests</span><div class="agy-tel-kpi-val">' + fmtTelNum(lsum.requestCount || 0) + '</div></div>' +
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Local Tokens</span><div class="agy-tel-kpi-val">' + fmtTelNum(lsum.totalTokens || 0) + '</div></div>' +
    '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Local Latency</span><div class="agy-tel-kpi-val">' + fmtTelLat(lsum.avgLatencyMs || 0) + '</div></div>';
  frag.appendChild(lhud);
}

function syncAgyTelCooldownTicker(doc) {
  if (agyTelState.cooldownTimer) {
    clearInterval(agyTelState.cooldownTimer);
    agyTelState.cooldownTimer = 0;
  }
  if (!agyTelState.modalOpen || agyTelState.obsTab !== 'status' || !agyTelState.modalEl) return;
  var nodes = agyTelState.modalEl.querySelectorAll('[data-cooldown-until]');
  if (!nodes || !nodes.length) return;
  agyTelState.cooldownTimer = setInterval(function () {
    try {
      if (!agyTelState.modalOpen || agyTelState.obsTab !== 'status' || !agyTelState.modalEl) {
        clearInterval(agyTelState.cooldownTimer);
        agyTelState.cooldownTimer = 0;
        return;
      }
      var current = agyTelState.modalEl.querySelectorAll('[data-cooldown-until]');
      var anyExpired = false;
      var now = Date.now();
      for (var i = 0; i < current.length; i++) {
        var until = Number(current[i].getAttribute('data-cooldown-until') || 0);
        var rem = until - now;
        if (rem <= 0) {
          anyExpired = true;
          current[i].textContent = 'Cooldown 00:00';
        } else {
          current[i].textContent = 'Cooldown ' + fmtTelCountdown(rem);
        }
      }
      if (anyExpired) {
        clearInterval(agyTelState.cooldownTimer);
        agyTelState.cooldownTimer = 0;
        refreshTelProfileHealth();
        agyTelState.lastModalSig = '';
        renderAgyTelObservatory(doc || agyTelState.sheetDoc, false, false);
      }
    } catch (_) {}
  }, 1000);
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
    hl.appendChild(backBtn); hl.appendChild(title);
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
    hr.appendChild(liveBtn); hr.appendChild(refBtn); hr.appendChild(closeBtn);
    hdr.appendChild(hl); hdr.appendChild(hr);
    el.appendChild(hdr);

    var tabs = doc.createElement('div');
    tabs.className = 'agy-tel-tabs';
    var tabBtns = {};
    [
      { id: 'overview', label: 'Overview' },
      { id: 'tokens', label: 'Tokens & Cost' },
      { id: 'traffic', label: 'Traffic' },
      { id: 'compare', label: 'Compare' },
      { id: 'status', label: 'Status & Failover' },
      { id: 'local', label: 'Local AI' }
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

    var filterCtrl = createFilterBarController(doc, true, false, function (shouldReset) {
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

    refs = { el: el, liveBtn: liveBtn, tabBtns: tabBtns, filterCtrl: filterCtrl, scroll: scroll, footerCtrl: footerCtrl };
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
  var outer = doc.createElement('div');
  outer.className = 'agy-tel-obs-cols';
  var frag = doc.createDocumentFragment();

  if (agyTelState.obsTab === 'overview') {
    var delta = sum.delta || {};
    var dSpeed = delta.hasPrev && delta.tokPerSecPct ? (' <span style="font-size:11px;color:' + (delta.tokPerSecPct >= 0 ? '#15803D' : '#DC2626') + '">' + (delta.tokPerSecPct >= 0 ? '+' : '') + Number(delta.tokPerSecPct).toFixed(1) + '%</span>') : '';
    var k4 = doc.createElement('div');
    k4.className = 'agy-tel-kpi-grid-4';
    k4.innerHTML =
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Decode Speed</span><div class="agy-tel-kpi-val">' + Number(sum.decodeTokPerSec || sum.tokPerSec || 0).toFixed(1) + '<span class="agy-tel-kpi-unit">tok/s</span>' + dSpeed + '</div><span class="agy-tel-kpi-sub">Prefill ' + fmtTelNum(sum.prefillTokPerSec || 0) + '/s · ITL ' + Number(sum.itlMs || 0).toFixed(1) + 'ms</span></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Total Tokens</span><div class="agy-tel-kpi-val">' + fmtTelNum(sum.totalTokens) + '</div><span class="agy-tel-kpi-sub">In ' + fmtTelNum(sum.uncachedInputTokens != null ? sum.uncachedInputTokens : sum.inputTokens) + ' · Cache ' + fmtTelNum(sum.cachedTokens) + ' · Think ' + fmtTelNum(sum.reasoningTokens || 0) + '</span></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">Est. Spend</span><div class="agy-tel-kpi-val">' + fmtTelCost(sum.estCostUsd) + '</div><span class="agy-tel-kpi-sub" style="color:#15803D">Saved ' + fmtTelCost(sum.cacheSavingsUsd) + ' cache</span></div>' +
      '<div class="agy-tel-kpi"><span class="agy-tel-kpi-lbl">SLO Health</span><div class="agy-tel-kpi-val">' + Number(sum.successRate || 100).toFixed(1) + '%</div><span class="agy-tel-kpi-sub">' + fmtTelNum(sum.requestCount) + ' req · ' + (sum.errorCount || 0) + ' err</span></div>';
    frag.appendChild(k4);
    frag.appendChild(makeStatusBanner(doc, sum, live));

    var b2 = doc.createElement('div');
    b2.className = 'agy-tel-bento-2';
    b2.appendChild(makeTokenBreakdownChartCard(doc, 'Token Breakdown', snap.series, agyTelState.range, agyTelState.chartMode, agyTelState.trimIdle, function (m, t) {
      agyTelState.chartMode = m; agyTelState.trimIdle = Boolean(t); rerender();
    }));
    b2.appendChild(makeScrubAreaChartCard(doc, 'Throughput & TTFT', snap.series, agyTelState.range));
    frag.appendChild(b2);

    var b2b = doc.createElement('div');
    b2b.className = 'agy-tel-bento-2';
    var latCard = doc.createElement('div');
    latCard.className = 'agy-tel-card';
    latCard.innerHTML = '<span class="agy-tel-card-title">Latency Distribution</span>' +
      '<div class="agy-tel-legend"><span class="agy-tel-badge is-pool">Avg Context: ' + fmtTelNum(sum.avgPromptTokens || 0) + ' tok</span><span class="agy-tel-badge is-pool">ITL: ' + Number(sum.itlMs || 0).toFixed(1) + 'ms</span><span class="agy-tel-badge is-pool">TTFT: ' + fmtTelLat(sum.ttftMs || 0) + '</span></div>';
    var maxL = Math.max(1000, Number(sum.p99Ms || 0), Number(sum.p95Ms || 0), Number(sum.avgLatencyMs || 0));
    [
      { lbl: 'TTFT', val: sum.ttftMs, color: '#0D9488' },
      { lbl: 'P50', val: sum.p50Ms, color: '#3185FF' },
      { lbl: 'P95', val: sum.p95Ms, color: '#F59E0B', missing: sum.requestCount > 0 && !Number(sum.p95Ms || 0) },
      { lbl: 'P99', val: sum.p99Ms, color: '#EF4444', missing: sum.requestCount > 0 && !Number(sum.p99Ms || 0) }
    ].forEach(function (item) {
      var pr = doc.createElement('div');
      pr.className = 'agy-tel-pct-row';
      var pct = item.missing ? 0 : Math.min(100, Math.max(item.val > 0 ? 6 : 0, (Number(item.val || 0) / maxL) * 100));
      var valTxt = item.missing ? '—' : fmtTelLat(item.val);
      pr.innerHTML = '<span class="agy-tel-kpi-sub">' + item.lbl + '</span><div class="agy-tel-pct-track"><div class="agy-tel-pct-fill" style="width:' + pct.toFixed(1) + '%;background:' + item.color + '"></div></div><span style="text-align:right;font-weight:600">' + valTxt + '</span>';
      latCard.appendChild(pr);
    });
    b2b.appendChild(latCard);
    renderTelInsightsInto(b2b, doc, snap);
    frag.appendChild(b2b);
  } else if (agyTelState.obsTab === 'tokens') {
    renderTelTokensTab(frag, doc, snap, rerender);
  } else if (agyTelState.obsTab === 'traffic') {
    renderTelTrafficTab(frag, doc, snap, rerender);
  } else if (agyTelState.obsTab === 'compare') {
    renderTelCompareTab(frag, doc, snap, rerender);
  } else if (agyTelState.obsTab === 'status') {
    renderTelStatusTab(frag, doc, snap, rerender);
  } else if (agyTelState.obsTab === 'local') {
    renderTelLocalAiTab(frag, doc, snap);
  }

  while (frag.firstChild) outer.appendChild(frag.firstChild);
  scroll.innerHTML = '';
  scroll.appendChild(outer);
  scroll.scrollTop = prevTop;
  syncAgyTelCooldownTicker(doc);
}

function ensureAgyTelPolling() {
  if (agyTelState.pollTimer) return;
  agyTelState.pollTimer = setInterval(function () {
    try {
      if (agyTelState.livePaused || agyTelState.pickerOpen || agyTelState.drawerOpen) return;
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

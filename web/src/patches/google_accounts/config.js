/**
 * patches/google_accounts/config.js - Bridge I/O and View-Usage-style quota sync.
 *
 * First fragment of patches/google_accounts.js: owns the guard and shared scope.
 */
'use strict';

if (window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl) {
  return;
}
if (window.__agGoogleAccounts && window.__agGoogleAccounts.__installed) {
  return;
}

var LIVE_QUOTA_THROTTLE_MS = 10000;
var LIVE_QUOTA_INTERVAL_MS = 60000;
var ACCOUNTS_CACHE_TTL_MS = 2500;
var ALL_ACCOUNTS_OPTION = '__all__';
var ACCOUNT_MUTATING_BRIDGE_METHODS = {
  beginAddGoogleAccount: true,
  resumeOrAddGoogleAccount: true,
  cancelAddGoogleAccount: true,
  switchGoogleAccount: true,
  removeGoogleAccount: true,
  enterLocalByokMode: true,
  setGoogleAccountEnabled: true,
  moveGoogleAccountPriority: true,
  resetGoogleAccountCooldown: true,
  saveGoogleAccountSettings: true,
  reportGoogleQuotaExhausted: true,
  syncGoogleAccountQuotaDetails: true,
  syncGoogleAccountMetadata: true
};

var cachedAccountsState = null;
var cachedAccountsAt = 0;

function invalidateAccountsCache() {
  cachedAccountsState = null;
  cachedAccountsAt = 0;
}

function schedulePendingBannerRefresh() {
  if (typeof document !== 'undefined' && typeof document.getElementById === 'function' &&
      typeof GA_BANNER_ID === 'string' && document.getElementById(GA_BANNER_ID) &&
      typeof refreshGoogleAccountsUi === 'function') {
    setTimeout(function () { refreshGoogleAccountsUi(true); }, 0);
  }
}

function installCacheInvalidationListeners() {
  try {
    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('visibilitychange', function () {
        if (document.visibilityState === 'visible') {
          invalidateAccountsCache();
          schedulePendingBannerRefresh();
        }
      });
    }
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('agy:host-resume', function () {
        invalidateAccountsCache();
        schedulePendingBannerRefresh();
      });
    }
  } catch (_) {}
}
installCacheInvalidationListeners();

var lastMetaKey = '';
var latestAgentService = null;
var latestQuotaFetcher = null;
var latestRefreshUserStatus = null;
var latestHelpers = null;
var quotaGeneration = 0;
var liveQuotaInFlight = false;
var liveQuotaInFlightGen = -1;
var lastLiveQuotaFetchAt = 0;
var suppressPassiveQuotaUntilMs = 0;
var liveQuotaListenersInstalled = false;
var latestClientModels = [];
var latestQuotaBuckets = [];
var latestUserMeta = { email: '', name: '', plan: '' };
var modalState = {
  isOpen: false,
  isUnifiedModal: false,
  isActionPending: false,
  statusMsg: '',
  statusKind: '',
  selectedGoogleId: '',
  selectedCcId: '',
  selectedOcId: '',
  selectedXaiId: '',
  selectedChatGptId: '',
  selectedClaudeId: '',
  selectedProviderAcctId: {},
  xaiBillingEditId: '',
  xaiStatusMsg: '',
  xaiStatusKind: '',
  xaiStatusTarget: '',
  xaiAddMode: 'api_key',
  chatgptStatusMsg: '',
  chatgptStatusKind: '',
  chatgptStatusTarget: '',
  chatgptAddMode: 'oauth',
  claudeStatusMsg: '',
  claudeStatusKind: '',
  showOcAddForm: false,
  showXaiAddForm: false,
  showChatGptAddForm: false,
  showClaudeAddForm: false,
  ccStatusMsg: '',
  ccStatusKind: '',
  ocStatusMsg: '',
  ocStatusKind: '',
  providerStatus: {},
  showProviderAddForm: {},
  pendingRemoveId: '',
  pendingRemoveProvider: ''
};

function getAccountInitial(acct) {
  var raw = '';
  if (acct) {
    raw = String(acct.email || acct.displayName || acct.name || acct.id || '').trim();
  }
  if (!raw) return '?';
  raw = raw.replace(/^[^a-zA-Z0-9]+/, '');
  return raw ? raw.charAt(0).toUpperCase() : '?';
}

function splitQuotaLabel(label) {
  var formatted = typeof formatQuotaLabel === 'function'
    ? formatQuotaLabel(label)
    : String(label || '').trim();
  if (!formatted) {
    return { group: 'MODEL', windowLabel: 'Quota' };
  }
  var parts = formatted.split(/\s*[•·]\s*/).filter(function (p) { return !!p; });
  if (parts.length >= 2) {
    return {
      group: parts[0],
      windowLabel: parts.slice(1).join(' • ')
    };
  }
  return {
    group: 'MODEL',
    windowLabel: parts[0]
  };
}

function getAvatarToneClass(acct) {
  var seed = '';
  if (acct) {
    seed = String(acct.email || acct.displayName || acct.name || acct.id || '').trim().toLowerCase();
  }
  if (!seed) return 'tone-slate';
  var hash = 0;
  for (var i = 0; i < seed.length; i++) {
    hash = ((hash << 5) - hash) + seed.charCodeAt(i);
    hash |= 0;
  }
  var idx = Math.abs(hash) % 4;
  if (idx === 0) return 'tone-blue';
  if (idx === 1) return 'tone-teal';
  if (idx === 2) return 'tone-indigo';
  return 'tone-slate';
}

function resolveDisplayedAccountId(requestedId, accounts, activeId) {
  var list = Array.isArray(accounts) ? accounts : [];
  if (list.length === 0) return '';
  if (requestedId === ALL_ACCOUNTS_OPTION) return ALL_ACCOUNTS_OPTION;
  var hasId = function (id) {
    if (!id) return false;
    for (var i = 0; i < list.length; i++) {
      if (list[i] && list[i].id === id) return true;
    }
    return false;
  };
  if (hasId(requestedId)) return requestedId;
  if (hasId(activeId)) return activeId;
  for (var j = 0; j < list.length; j++) {
    if (list[j] && list[j].active) return list[j].id;
  }
  return (list[0] && list[0].id) || '';
}

function getBridgeToken() {
  if (typeof window !== 'undefined' && window.__agBridge && typeof window.__agBridge.getToken === 'function') {
    return window.__agBridge.getToken();
  }
  return (typeof window !== 'undefined' && window.__AG_NATIVE_BRIDGE_TOKEN__) || '';
}

function callBridge(method) {
  var isMutating = !!ACCOUNT_MUTATING_BRIDGE_METHODS[method];
  if (isMutating) invalidateAccountsCache();
  try {
    var a = window.Android;
    if (!a || typeof a[method] !== 'function') return null;
    var args = [getBridgeToken()];
    for (var i = 1; i < arguments.length; i++) {
      args.push(arguments[i]);
    }
    return a[method].apply(a, args);
  } catch (_) {
    return null;
  } finally {
    if (isMutating) invalidateAccountsCache();
  }
}

function parseJsonSafe(raw, fallback) {
  if (!raw || typeof raw !== 'string') return fallback;
  try {
    return JSON.parse(raw);
  } catch (_) {
    return fallback;
  }
}

function fetchAccountsState(forceRefresh) {
  var now = Date.now();
  if (forceRefresh) {
    invalidateAccountsCache();
  } else if (cachedAccountsState && now >= cachedAccountsAt && (now - cachedAccountsAt) < ACCOUNTS_CACHE_TTL_MS) {
    return cachedAccountsState;
  }
  var raw = callBridge('getGoogleAccounts');
  var parsed = parseJsonSafe(raw, null);
  if (!parsed || typeof parsed !== 'object') {
    invalidateAccountsCache();
    return {
      ok: false,
      hasDiskToken: false,
      byokEnabled: false,
      autoSwitchEnabled: false,
      defaultCooldownSeconds: 1800,
      activeAccountId: '',
      pendingAddAccount: false,
      accounts: [],
      recentSwitches: []
    };
  }
  if (parsed.ok === false) {
    invalidateAccountsCache();
    return parsed;
  }
  cachedAccountsState = parsed;
  cachedAccountsAt = now;
  return parsed;
}

function formatDurationMs(ms) {
  if (!ms || ms <= 0) return 'now';
  var totalMin = Math.max(1, Math.ceil(ms / 60000));
  var d = Math.floor(totalMin / 1440);
  var h = Math.floor((totalMin % 1440) / 60);
  var m = totalMin % 60;
  if (d > 0) return h > 0 ? (d + 'd ' + h + 'h') : (d + 'd');
  if (h > 0) return m > 0 ? (h + 'h ' + m + 'm') : (h + 'h');
  return m + 'm';
}

function detectModelFamily(label) {
  var s = String(label || '').toLowerCase();
  if (s.indexOf('claude') !== -1) return 'claude';
  if (s.indexOf('gemini') !== -1) return 'gemini';
  return 'other';
}

function stripThinkingEffort(label) {
  var s = String(label || '').trim();
  if (!s) return '';
  if (/^orchestrator\s*\(/i.test(s)) return 'Orchestrator';
  return s.replace(/\s*\((?:xhigh|high|medium|low|thinking|minimal|fast|default)\)\s*$/i, '').trim();
}

function parseProtoTimestampMs(ts) {
  if (!ts) return 0;
  if (typeof ts === 'number') {
    return ts < 10000000000 ? Math.floor(ts * 1000) : Math.floor(ts);
  }
  if (typeof ts === 'string') {
    var trimmed = ts.trim();
    if (!trimmed) return 0;
    if (/^\d+$/.test(trimmed)) {
      var n = Number(trimmed);
      return n < 10000000000 ? n * 1000 : n;
    }
    var ms = Date.parse(trimmed);
    return isFinite(ms) ? ms : 0;
  }
  if (typeof ts === 'object' && typeof ts.seconds !== 'undefined') {
    var sec = Number(ts.seconds);
    if (isFinite(sec) && sec > 0) {
      return Math.floor(sec * 1000);
    }
  }
  return 0;
}

function extractClientModels(userStatus) {
  var out = [];
  try {
    var configs = userStatus && userStatus.cascadeModelConfigData && userStatus.cascadeModelConfigData.clientModelConfigs;
    if (!Array.isArray(configs)) return out;
    for (var i = 0; i < configs.length; i++) {
      var c = configs[i];
      if (!c || !c.label) continue;
      var choice = c.modelOrAlias && c.modelOrAlias.choice;
      var modelVal = (choice && choice.case === 'model') ? choice.value : undefined;
      if ((typeof modelVal === 'number' && modelVal >= 2500 && modelVal <= 2650) || c.tagTitle === 'API Key') {
        continue;
      }
      var q = c.quotaInfo || {};
      var frac = typeof q.remainingFraction === 'number' ? q.remainingFraction : -1;
      var pct = frac >= 0 ? Math.max(0, Math.min(100, Math.round(frac * 100))) : -1;
      var resetMs = parseProtoTimestampMs(q.resetTime);
      out.push({
        label: String(c.label).trim(),
        modelValue: modelVal,
        family: detectModelFamily(c.label),
        remainingFraction: frac,
        remainingPercent: pct,
        resetTimeMs: resetMs,
        disabled: !!c.disabled
      });
    }
  } catch (_) {}
  return out;
}

function formatQuotaLabel(label) {
  var s = String(label || '').trim();
  if (!s) return '';
  s = s.replace(/\bGemini\s+Models\b/gi, 'Gemini');
  s = s.replace(/\bClaude\s+and\s+GPT\s+models?\b/gi, 'Claude & GPT');
  s = s.replace(/\bWeekly\s+Limit(?:\s+Remaining)?\b/gi, 'Weekly');
  s = s.replace(/\b(?:Five|5)\s+Hour\s+Limit(?:\s+Remaining)?\b/gi, '5-Hour');
  s = s.replace(/\b5h\s+limit\b/gi, '5-Hour');
  s = s.replace(/\bDaily\s+Limit(?:\s+Remaining)?\b/gi, 'Daily');
  return s.replace(/\s+/g, ' ').trim();
}

function isClaudeOrGptModel(m) {
  if (!m) return false;
  if (m.family === 'claude') return true;
  var s = String(m.label || '').toLowerCase();
  return s.indexOf('claude') !== -1 || /\bgpt\b/.test(s);
}

function buildClaudeGptRow(models) {
  var minPct = -1;
  var earliestReset = 0;
  var allDisabled = true;
  var count = 0;
  for (var i = 0; i < models.length; i++) {
    var m = models[i];
    if (!isClaudeOrGptModel(m)) continue;
    count++;
    if (!m.disabled) allDisabled = false;
    if (m.remainingPercent >= 0 && (minPct < 0 || m.remainingPercent < minPct)) {
      minPct = m.remainingPercent;
    }
    if (m.resetTimeMs > 0 && (earliestReset <= 0 || m.resetTimeMs < earliestReset)) {
      earliestReset = m.resetTimeMs;
    }
  }
  if (count === 0) return null;
  return {
    label: 'Claude & GPT',
    family: 'claude',
    remainingPercent: minPct,
    resetTimeMs: earliestReset,
    disabled: allDisabled
  };
}

function collapseModelsForDisplay(models) {
  if (!Array.isArray(models) || models.length === 0) return [];
  var alreadyBucketed = false;
  for (var a = 0; a < models.length; a++) {
    var lbl = String((models[a] && models[a].label) || '').toLowerCase();
    if (lbl.indexOf('claude and gpt') !== -1 || lbl.indexOf('claude & gpt') !== -1 || lbl.indexOf(' • ') !== -1) {
      alreadyBucketed = true;
      break;
    }
  }
  if (alreadyBucketed) {
    return models.slice();
  }

  var byBase = {};
  var order = [];
  var claudeGptModels = [];
  for (var i = 0; i < models.length; i++) {
    var m = models[i];
    if (!m || !m.label) continue;
    if (isClaudeOrGptModel(m)) {
      claudeGptModels.push(m);
      continue;
    }
    var base = stripThinkingEffort(m.label) || m.label;
    var key = base.toLowerCase();
    if (!byBase[key]) {
      byBase[key] = {
        label: base,
        family: m.family || detectModelFamily(base),
        remainingPercent: m.remainingPercent,
        resetTimeMs: m.resetTimeMs || 0,
        disabled: !!m.disabled
      };
      order.push(key);
    } else {
      var cur = byBase[key];
      if (m.remainingPercent >= 0 && (cur.remainingPercent < 0 || m.remainingPercent < cur.remainingPercent)) {
        cur.remainingPercent = m.remainingPercent;
      }
      if (m.resetTimeMs > 0 && (cur.resetTimeMs <= 0 || m.resetTimeMs < cur.resetTimeMs)) {
        cur.resetTimeMs = m.resetTimeMs;
      }
      cur.disabled = cur.disabled && !!m.disabled;
    }
  }
  var out = order.map(function (k) { return byBase[k]; });
  var cgRow = buildClaudeGptRow(claudeGptModels);
  if (cgRow) out.push(cgRow);
  return out;
}

function extractQuotaBuckets(groups) {
  var out = [];
  if (!Array.isArray(groups)) return out;
  for (var i = 0; i < groups.length; i++) {
    var g = groups[i];
    if (!g) continue;
    var gName = String(g.displayName || '').trim();
    var buckets = g.buckets;
    if (Array.isArray(buckets) && buckets.length > 0) {
      for (var j = 0; j < buckets.length; j++) {
        var b = buckets[j];
        if (!b) continue;
        var bName = String(b.displayName || '').trim();
        if (!gName && !bName) continue;
        var label;
        if (gName && bName) {
          label = bName.toLowerCase().indexOf(gName.toLowerCase()) !== -1
            ? bName
            : (gName + ' • ' + bName);
        } else {
          label = gName || bName;
        }
        var frac = (b.remaining && b.remaining.case === 'remainingFraction' && typeof b.remaining.value === 'number')
          ? b.remaining.value : -1;
        var pct = frac >= 0 ? Math.max(0, Math.min(100, Math.round(frac * 100))) : -1;
        var resetMs = parseProtoTimestampMs(b.resetTime);
        out.push({
          label: formatQuotaLabel(label),
          family: detectModelFamily(gName + ' ' + bName),
          remainingPercent: pct,
          resetTimeMs: resetMs,
          disabled: !!b.disabled
        });
      }
    } else if (gName) {
      out.push({
        label: formatQuotaLabel(gName),
        family: detectModelFamily(gName),
        remainingPercent: -1,
        resetTimeMs: 0,
        disabled: false
      });
    }
  }
  return out;
}

function summarizeUserQuota(displayModels) {
  try {
    if (!Array.isArray(displayModels) || displayModels.length === 0) return '';
    var exhausted = 0;
    var ready = 0;
    for (var i = 0; i < displayModels.length; i++) {
      var m = displayModels[i];
      if (!m) continue;
      if (m.disabled || m.remainingPercent === 0) {
        exhausted++;
      } else if (m.remainingPercent > 0) {
        ready++;
      }
    }
    var total = ready + exhausted;
    if (total === 0) return '';
    if (ready === 0) return 'All models exhausted';
    return ready + '/' + total + ' available';
  } catch (_) {
    return '';
  }
}

function isBucketedQuotaList(models) {
  if (!Array.isArray(models) || models.length === 0) return false;
  for (var i = 0; i < models.length; i++) {
    var lbl = String((models[i] && models[i].label) || '');
    if (lbl.indexOf(' • ') !== -1 || /\b(?:weekly|5-hour|5h)\b/i.test(lbl)) {
      return true;
    }
  }
  return false;
}

function getActiveAccountFromBridge(forceRefresh) {
  try {
    var data = fetchAccountsState(!!forceRefresh);
    var accounts = Array.isArray(data.accounts) ? data.accounts : [];
    for (var i = 0; i < accounts.length; i++) {
      if (accounts[i] && accounts[i].active) {
        return accounts[i];
      }
    }
  } catch (_) {}
  return null;
}

function syncDetailsToBridge() {
  var active = getActiveAccountFromBridge();
  var activeEmail = (active && active.email) ? String(active.email).trim() : '';
  var metaEmail = (latestUserMeta.email || '').trim();
  if (activeEmail && metaEmail && activeEmail.toLowerCase() !== metaEmail.toLowerCase()) {
    return false;
  }
  var syncEmail = metaEmail || activeEmail;

  var displayModels = [];
  var sendModels = true;
  if (latestQuotaBuckets.length > 0) {
    displayModels = latestQuotaBuckets.slice();
    if (latestClientModels.length > 0 && !displayModels.some(isClaudeOrGptModel)) {
      var cgRow = buildClaudeGptRow(latestClientModels);
      if (cgRow) displayModels.push(cgRow);
    }
  } else {
    var keepExistingBuckets = Boolean(
      (active && isBucketedQuotaList(active.quotaModels))
      || liveQuotaInFlight
      || Date.now() < suppressPassiveQuotaUntilMs
    );
    if (keepExistingBuckets) {
      if (!syncEmail) return false;
      sendModels = false;
    } else {
      displayModels = collapseModelsForDisplay(latestClientModels);
    }
  }
  if (displayModels.length === 0 && !syncEmail) return false;

  var quotaSummary = sendModels ? summarizeUserQuota(displayModels) : '';
  var modelsJson = sendModels ? JSON.stringify(displayModels.map(function (m) {
    return {
      label: m.label,
      family: m.family,
      remainingPercent: m.remainingPercent,
      resetTimeMs: m.resetTimeMs || 0,
      disabled: !!m.disabled
    };
  })) : '';
  var key = [syncEmail, latestUserMeta.name, latestUserMeta.plan, quotaSummary, modelsJson].join('|');
  if (!key || key === lastMetaKey) return false;
  lastMetaKey = key;

  if (window.Android && typeof window.Android.syncGoogleAccountQuotaDetails === 'function') {
    callBridge('syncGoogleAccountQuotaDetails',
      syncEmail, latestUserMeta.name, latestUserMeta.plan, quotaSummary, modelsJson);
  } else {
    callBridge('syncGoogleAccountMetadata',
      syncEmail, latestUserMeta.name, latestUserMeta.plan, quotaSummary);
  }
  return true;
}

function applyQuotaSummary(resp, reqGen) {
  if (reqGen !== quotaGeneration) return;
  lastLiveQuotaFetchAt = Date.now();
  if (!resp || !Array.isArray(resp.groups)) return;
  var buckets = extractQuotaBuckets(resp.groups);
  if (buckets.length === 0) return;

  var active = getActiveAccountFromBridge();
  if (active && active.email) {
    latestUserMeta.email = String(active.email).trim();
  }
  latestQuotaBuckets = buckets;
  setTimeout(function () {
    try {
      if (reqGen !== quotaGeneration) return;
      var changed = syncDetailsToBridge();
      if (changed && typeof refreshGoogleAccountsUi === 'function') {
        refreshGoogleAccountsUi(true);
      }
    } catch (_) {}
  }, 0);
}

function setQuotaFetcher(fn) {
  if (typeof fn === 'function') {
    latestQuotaFetcher = fn;
    ensureLiveQuotaListeners();
    if (latestQuotaBuckets.length === 0) {
      setTimeout(function () {
        try {
          if (latestQuotaBuckets.length === 0) {
            refreshLiveQuota(false);
          }
        } catch (_) {}
      }, 0);
    }
  }
}

function onQuotaSummary(resp) {
  if (Date.now() < suppressPassiveQuotaUntilMs) return;
  applyQuotaSummary(resp, quotaGeneration);
}

function refreshLiveQuota(forceRefresh, expectedGen) {
  var reqGen = (typeof expectedGen === 'number') ? expectedGen : quotaGeneration;
  var hasQuotaFetcher = typeof latestQuotaFetcher === 'function';
  var hasLegacyAgentRpc = !!(latestAgentService && typeof latestAgentService.retrieveUserQuotaSummary === 'function');
  if (!hasQuotaFetcher && !hasLegacyAgentRpc) {
    return;
  }
  if (liveQuotaInFlight && liveQuotaInFlightGen === reqGen) {
    return;
  }
  var now = Date.now();
  if (typeof expectedGen !== 'number' && !forceRefresh && (now - lastLiveQuotaFetchAt) < LIVE_QUOTA_THROTTLE_MS) {
    return;
  }
  var activeAtStart = getActiveAccountFromBridge();
  var reqEmail = (activeAtStart && activeAtStart.email) ? String(activeAtStart.email).trim().toLowerCase() : '';
  liveQuotaInFlight = true;
  liveQuotaInFlightGen = reqGen;
  lastLiveQuotaFetchAt = now;
  try {
    var quotaPromise = hasQuotaFetcher
      ? latestQuotaFetcher(!!forceRefresh)
      : latestAgentService.retrieveUserQuotaSummary({ forceRefresh: !!forceRefresh });
    Promise.resolve(quotaPromise)
      .then(function (res) {
        if (liveQuotaInFlightGen === reqGen) {
          liveQuotaInFlight = false;
          liveQuotaInFlightGen = -1;
        }
        if (reqGen !== quotaGeneration) return;
        var activeNow = getActiveAccountFromBridge();
        var nowEmail = (activeNow && activeNow.email) ? String(activeNow.email).trim().toLowerCase() : '';
        if (reqEmail && nowEmail && reqEmail !== nowEmail) return;
        suppressPassiveQuotaUntilMs = 0;
        if (nowEmail) {
          latestUserMeta.email = String(activeNow.email).trim();
        }
        if (res && res.response) {
          applyQuotaSummary(res.response, reqGen);
        }
      })
      .catch(function () {
        if (liveQuotaInFlightGen === reqGen) {
          liveQuotaInFlight = false;
          liveQuotaInFlightGen = -1;
        }
      });
  } catch (_) {
    if (liveQuotaInFlightGen === reqGen) {
      liveQuotaInFlight = false;
      liveQuotaInFlightGen = -1;
    }
  }
}

function ensureLiveQuotaListeners() {
  if (liveQuotaListenersInstalled) return;
  liveQuotaListenersInstalled = true;
  try {
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', function () {
        if (document.visibilityState === 'visible') {
          refreshLiveQuota(false);
        }
      });
    }
    if (typeof window !== 'undefined') {
      window.addEventListener('agy:host-resume', function () {
        refreshLiveQuota(false);
      });
      setInterval(function () {
        if (typeof document === 'undefined' || !document.hidden) {
          refreshLiveQuota(false);
        }
      }, LIVE_QUOTA_INTERVAL_MS);
    }
  } catch (_) {}
}

function patchUserStatus(userStatus) {
  try {
    if (!userStatus || typeof userStatus !== 'object') return;
    var active = getActiveAccountFromBridge();
    if (active && active.email && userStatus.email && active.email.toLowerCase() !== userStatus.email.toLowerCase()) {
      userStatus.email = active.email;
      if (active.displayName) {
        userStatus.name = active.displayName;
      }
    }
  } catch (_) {}
}

function refreshCatalog() {
  try {
    invalidateAccountsCache();
    if (latestHelpers && typeof latestHelpers.resetCaches === 'function') {
      latestHelpers.resetCaches();
    }
    if (typeof latestRefreshUserStatus === 'function') {
      return Promise.resolve(latestRefreshUserStatus()).catch(function () {});
    }
    if (typeof window !== 'undefined' && typeof window.__agUserStatusRefresh === 'function') {
      return Promise.resolve(window.__agUserStatusRefresh()).catch(function () {});
    }
  } catch (_) {}
}

function refreshAfterSwitch(targetEmail, targetName) {
  try {
    invalidateAccountsCache();
    quotaGeneration += 1;
    var myGen = quotaGeneration;
    liveQuotaInFlight = false;
    liveQuotaInFlightGen = -1;
    lastMetaKey = '';
    latestQuotaBuckets = [];
    latestClientModels = [];
    suppressPassiveQuotaUntilMs = Date.now() + 8000;

    var active = getActiveAccountFromBridge();
    latestUserMeta = {
      email: String(targetEmail || (active && active.email) || '').trim(),
      name: String(targetName || (active && active.displayName) || '').trim(),
      plan: ''
    };
    if (latestHelpers && typeof latestHelpers.resetCaches === 'function') {
      latestHelpers.resetCaches();
    }
    if (typeof latestRefreshUserStatus === 'function') {
      Promise.resolve(latestRefreshUserStatus()).catch(function () {});
    }
    refreshLiveQuota(true, myGen);
    setTimeout(function () {
      if (myGen === quotaGeneration && latestQuotaBuckets.length === 0 && !liveQuotaInFlight) {
        refreshLiveQuota(true, myGen);
      }
    }, 1500);
    if (typeof refreshGoogleAccountsUi === 'function') {
      refreshGoogleAccountsUi();
    }
  } catch (_) {}
}

function onUserStatus(userStatus, _store, agentService, refreshFn, helpers) {
  if (helpers && typeof helpers === 'object') {
    latestHelpers = helpers;
  }
  if (agentService && typeof agentService.retrieveUserQuotaSummary === 'function') {
    latestAgentService = agentService;
    ensureLiveQuotaListeners();
  }
  if (typeof refreshFn === 'function') {
    latestRefreshUserStatus = refreshFn;
  }
  if (!userStatus || typeof userStatus !== 'object') return;
  var myGen = quotaGeneration;
  setTimeout(function () {
    try {
      if (myGen !== quotaGeneration) return;
      var wasPending = !!(cachedAccountsState && cachedAccountsState.pendingAddAccount);
      if (wasPending) {
        invalidateAccountsCache();
      }
      var active = getActiveAccountFromBridge();
      var incomingEmail = (userStatus.email || '').trim();
      if (active && active.email && incomingEmail && incomingEmail.toLowerCase() !== active.email.toLowerCase()) {
        return;
      }
      var models = extractClientModels(userStatus);
      if (models.length > 0) {
        latestClientModels = models;
      }
      latestUserMeta = {
        email: incomingEmail || (active && active.email ? String(active.email).trim() : ''),
        name: (userStatus.name || userStatus.displayName || '').trim(),
        plan: (userStatus.userTier && (userStatus.userTier.description || userStatus.userTier.name)) || ''
      };
      if (Date.now() < suppressPassiveQuotaUntilMs && latestQuotaBuckets.length === 0) {
        if (typeof refreshGoogleAccountsUi === 'function') {
          refreshGoogleAccountsUi(wasPending);
        }
        return;
      }
      var changed = syncDetailsToBridge();
      refreshLiveQuota(false);

      if ((changed || wasPending) && typeof refreshGoogleAccountsUi === 'function') {
        refreshGoogleAccountsUi(wasPending || changed);
      }
    } catch (_) {}
  }, 0);
}

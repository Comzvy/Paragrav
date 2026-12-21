/**
 * patches/ambient_theme/ai-activity.js - Zero-idle-overhead AI working state
 * detector for Ambient Breathing (`html[data-agy-ai-working="true"]`).
 *
 * Architectural guarantees:
 *  - Completely detached (ZERO MutationObservers, ZERO timers, ZERO DOM reads)
 *    whenever Ambient Glass is OFF OR Ambient Breathing is OFF.
 *  - Turns `data-agy-ai-working="true"` ON immediately (0ms) when visible AI
 *    work begins (composer Stop / Stop-and-Send buttons, thinking/loading/tool
 *    shimmer indicators, active subagent / side-question / coordinator work, or
 *    maximized-pane floating working status).
 *  - Holds breathing smoothly across brief tool-to-tool handoffs via a 500ms
 *    OFF debounce inside the same conversation, while clearing immediately when
 *    switching to an idle conversation or Home screen, or pausing on user
 *    approval / AskQuestion takeover cards.
 *  - Uses zero-reflow DOM checks (never calls getBoundingClientRect or
 *    getComputedStyle) and coalesces high-frequency streaming mutations to stay
 *    invisible to CPU/GPU profiles even at 120 token/sec streaming.
 */
'use strict';

var AMBIENT_AI_WORKING_ATTR = 'data-agy-ai-working';
var AMBIENT_AI_IDLE_DEBOUNCE_MS = 500;
var AMBIENT_AI_SCAN_THROTTLE_MS = 120;
var AMBIENT_AI_IDLE_COOLDOWN_MS = 50;

var AMBIENT_AI_STOP_SELECTOR = [
  '[data-testid="input-cancel-button"]',
  '[data-testid="chat-composer-stop"]',
  '[data-testid="chat-composer-stop-and-send"]',
  '[data-testid="side-question-stop-button"]',
  '[data-testid="coordinator-worker-stop"]',
  '.agy-stop-button',
  '.agy-stop-and-send-button'
].join(', ');

var AMBIENT_AI_DIRECT_INDICATOR_SELECTOR = [
  '[data-testid="agent-loading"]',
  '[data-testid="side-question-followup-thinking"]',
  '[data-testid="side-question-tool-status"]',
  '[data-testid="browser-subagent-thinking"]',
  '[data-testid="computer-subagent-thinking"]',
  '[data-testid="aux-pane-floating-composer-status"]'
].join(', ');

var AMBIENT_AI_RELEVANT_ATTRS = {
  'hidden': 1,
  'inert': 1,
  'aria-hidden': 1,
  'data-status-kind': 1,
  'data-side-panel-open': 1,
  'data-aux-pane-open': 1,
  'data-split-overlaid': 1,
  'data-cascade-id': 1
};

var AMBIENT_AI_SHIMMER_SCOPES = {
  'conversation-view': 1,
  'subagent-tab-conversation': 1,
  'side-question-tab-conversation': 1,
  'side-question-panel': 1,
  'ephemeral-tool-status': 1,
  'transcript-work-line': 1,
  'agent-loading': 1,
  'browser-subagent-thinking': 1,
  'computer-subagent-thinking': 1
};

var AMBIENT_AI_PRIMARY_TAKEOVER_SCOPES = {
  'side-question-panel': 1,
  'side-question-tab-content': 1,
  'subagent-tab-content': 1,
  'conversation-view': 1
};

var AMBIENT_AI_SECONDARY_TAKEOVER_SCOPES = {
  'subagent-tab-composer': 1,
  'side-question-tab-composer': 1,
  'subagent-tab-conversation': 1,
  'side-question-tab-conversation': 1
};

var _ambientAiWorking = false;
var _ambientAiObserver = null;
var _ambientAiObservedDoc = null;
var _ambientAiScanTimer = 0;
var _ambientAiIdleTimer = 0;
var _ambientAiLastConvKey = '';
var _ambientAiLastScanAt = 0;

function ambientIsLitePerfActive(doc) {
  var targetDoc = doc || _ambientAiObservedDoc || (typeof document !== 'undefined' ? document : null);
  var root = targetDoc && targetDoc.documentElement;
  if (root && typeof root.getAttribute === 'function') {
    try {
      if (root.getAttribute(AMBIENT_LITE_PERF_ATTR) === AMBIENT_LITE_PERF_VALUE) {
        return true;
      }
    } catch (_) {}
  }
  try {
    if (typeof window !== 'undefined' && typeof window.__agLiteMotionEnabled === 'function') {
      return Boolean(window.__agLiteMotionEnabled());
    }
  } catch (_) {}
  return false;
}

function ambientAiGetAttr(el, name) {
  if (!el || typeof el.getAttribute !== 'function') return null;
  try { return el.getAttribute(name); } catch (_) { return null; }
}

function ambientAiHasAttr(el, name) {
  if (!el) return false;
  if (typeof el.hasAttribute === 'function') {
    try { return Boolean(el.hasAttribute(name)); } catch (_) {}
  }
  return ambientAiGetAttr(el, name) !== null;
}

function ambientAiIsElement(n) {
  return Boolean(
    n &&
    (typeof n.nodeType !== 'number' || n.nodeType === 1) &&
    typeof n.getAttribute === 'function'
  );
}

function ambientAiClearTimer(id) {
  if (!id) return;
  try {
    if (typeof clearTimeout === 'function') clearTimeout(id);
  } catch (_) {}
}

function ambientAiNow() {
  try {
    return typeof Date.now === 'function' ? Date.now() : (+new Date());
  } catch (_) {
    return 0;
  }
}

/**
 * Zero-reflow visibility & non-excluded-scope check.
 * Rejects hidden/inert/aria-hidden containers, closed mobile/desktop side
 * panels, background sidebar conversation lists, MCP loading panes, and the
 * Settings preview card without ever forcing layout or style recalculation.
 */
function ambientIsAiElementVisible(el, doc) {
  if (!ambientAiIsElement(el)) return false;
  var root = doc && doc.documentElement;
  var cur = el;
  var hops = 0;
  while (cur && cur !== root && hops < 96) {
    hops++;
    if (cur.hidden === true || ambientAiHasAttr(cur, 'hidden')) return false;
    if (cur.inert === true || ambientAiHasAttr(cur, 'inert')) return false;
    if (ambientAiGetAttr(cur, 'aria-hidden') === 'true') return false;
    if (ambientAiGetAttr(cur, 'data-side-panel-open') === 'false') return false;
    if (ambientAiGetAttr(cur, 'data-aux-pane-open') === 'false') return false;
    var tid = ambientAiGetAttr(cur, 'data-testid');
    if (tid === 'conversation-list-sidebar' ||
        tid === 'settings-main-scroller' ||
        tid === 'mcp-app-pane-loading') {
      return false;
    }
    if (ambientAiGetAttr(cur, 'role') === 'navigation') return false;
    if (cur.id === AMBIENT_CARD_ID || cur.id === AMBIENT_PERF_CARD_ID || cur.id === AMBIENT_BG_ID) return false;
    var st = cur.style;
    if (st) {
      if (st.display === 'none' || st.visibility === 'hidden') return false;
      if (tid === 'side-panel-popover-content' && (st.width === '0px' || st.width === '0')) return false;
    }
    cur = cur.parentNode || cur.parentElement || null;
  }
  return true;
}

function ambientFindTakeoverScope(el, doc) {
  if (!ambientAiIsElement(el)) return null;
  var body = doc && doc.body;
  var root = doc && doc.documentElement;
  var secondaryScope = null;
  var fallbackScope = null;
  var cur = el;
  var hops = 0;
  while (cur && cur !== body && cur !== root && hops < 64) {
    var cTid = ambientAiGetAttr(cur, 'data-testid');
    if (cTid && AMBIENT_AI_PRIMARY_TAKEOVER_SCOPES[cTid]) {
      return { node: cur, tid: cTid };
    }
    if (!secondaryScope && cTid && AMBIENT_AI_SECONDARY_TAKEOVER_SCOPES[cTid]) {
      secondaryScope = { node: cur, tid: cTid };
    }
    if (hops > 0 && hops <= 6) {
      fallbackScope = cur;
    }
    hops++;
    cur = cur.parentNode || cur.parentElement || null;
  }
  if (secondaryScope) return secondaryScope;
  return fallbackScope ? { node: fallbackScope, tid: ambientAiGetAttr(fallbackScope, 'data-testid') || '' } : null;
}

/**
 * Returns true if an active-work marker belongs to a pane currently paused on
 * a visible permission approval or AskQuestion takeover card (waiting for user
 * input rather than actively executing). Scopes inline `side-question-panel`
 * independently from its enclosing `conversation-view`, and resolves sibling
 * composer takeover cards inside `side-question-tab-content` / `subagent-tab-content`.
 */
function ambientIsPanePausedByTakeover(el, doc) {
  if (!ambientAiIsElement(el)) return false;
  var tid = ambientAiGetAttr(el, 'data-testid');
  if (tid === 'coordinator-worker-stop' || tid === 'aux-pane-floating-composer-status') {
    return false;
  }

  var scopeInfo = ambientFindTakeoverScope(el, doc);
  if (!scopeInfo || !scopeInfo.node || typeof scopeInfo.node.querySelectorAll !== 'function') {
    return false;
  }

  var isInlineSideQuestion = scopeInfo.tid === 'side-question-panel';
  var isSideQuestionScoped = isInlineSideQuestion ||
    scopeInfo.tid === 'side-question-tab-content' ||
    scopeInfo.tid === 'side-question-tab-composer' ||
    scopeInfo.tid === 'side-question-tab-conversation' ||
    tid === 'side-question-stop-button' ||
    tid === 'side-question-followup-thinking' ||
    tid === 'side-question-tool-status';

  var takeoverSel = isInlineSideQuestion
    ? '[data-testid="side-question-waiting-status"]'
    : (isSideQuestionScoped
      ? '[data-testid="interaction-takeover-card"], [data-testid="side-question-waiting-status"]'
      : '[data-testid="interaction-takeover-card"]');

  try {
    var cards = scopeInfo.node.querySelectorAll(takeoverSel);
    for (var i = 0; i < cards.length; i++) {
      var card = cards[i];
      if (!ambientIsAiElementVisible(card, doc)) continue;
      // Ensure a takeover card nested inside a distinct inner scope (e.g. an inline
      // side-question-panel inside conversation-view) never pauses the enclosing pane.
      var cardScope = ambientFindTakeoverScope(card, doc);
      if (cardScope && cardScope.node !== scopeInfo.node) continue;
      return true;
    }
  } catch (_) {}
  return false;
}

/**
 * Single-pass upward walk verifying an `.animate-shimmer-text` node is both
 * visible AND belongs to an active conversation / subagent / tool / voice work
 * container (never idle-status-text background task/timer/blocked summaries,
 * running-items-card popovers, background sidebar rows, or MCP pane loading).
 */
function ambientIsAllowedActiveShimmer(el, doc) {
  if (!ambientAiIsElement(el)) return false;
  var root = doc && doc.documentElement;
  var cur = el;
  var hops = 0;
  var inScope = false;
  while (cur && cur !== root && hops < 96) {
    hops++;
    if (cur.hidden === true || ambientAiHasAttr(cur, 'hidden')) return false;
    if (cur.inert === true || ambientAiHasAttr(cur, 'inert')) return false;
    if (ambientAiGetAttr(cur, 'aria-hidden') === 'true') return false;
    if (ambientAiGetAttr(cur, 'data-side-panel-open') === 'false') return false;
    if (ambientAiGetAttr(cur, 'data-aux-pane-open') === 'false') return false;
    var tid = ambientAiGetAttr(cur, 'data-testid');
    if (tid === 'conversation-list-sidebar' ||
        tid === 'settings-main-scroller' ||
        tid === 'mcp-app-pane-loading' ||
        tid === 'idle-status-text' ||
        tid === 'running-items-card') {
      return false;
    }
    if (ambientAiGetAttr(cur, 'role') === 'navigation') return false;
    if (cur.id === AMBIENT_CARD_ID || cur.id === AMBIENT_PERF_CARD_ID || cur.id === AMBIENT_BG_ID) return false;
    var st = cur.style;
    if (st) {
      if (st.display === 'none' || st.visibility === 'hidden') return false;
      if (tid === 'side-panel-popover-content' && (st.width === '0px' || st.width === '0')) return false;
    }
    if (tid) {
      if (AMBIENT_AI_SHIMMER_SCOPES[tid]) {
        inScope = true;
      } else if (tid === 'aux-pane-floating-composer-status') {
        var kind = ambientAiGetAttr(cur, 'data-status-kind');
        if (kind === 'working' || kind === 'canceling') {
          inScope = true;
        }
      }
    }
    cur = cur.parentNode || cur.parentElement || null;
  }
  return inScope && !ambientIsPanePausedByTakeover(el, doc);
}

/**
 * Scans the currently visible DOM for authoritative active-AI-work signals.
 */
function ambientDetectAiWorkingInDom(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return false;

  // 1. Composer Stop / Stop-and-Send / Side-Question Stop / Coordinator Worker Stop
  try {
    var stops = doc.querySelectorAll(AMBIENT_AI_STOP_SELECTOR);
    for (var i = 0; i < stops.length; i++) {
      if (ambientIsAiElementVisible(stops[i], doc) && !ambientIsPanePausedByTakeover(stops[i], doc)) {
        return true;
      }
    }
  } catch (_) {}

  // 2. Direct active loading / thinking / subagent / maximized-pane floating status markers
  try {
    var indicators = doc.querySelectorAll(AMBIENT_AI_DIRECT_INDICATOR_SELECTOR);
    for (var j = 0; j < indicators.length; j++) {
      var ind = indicators[j];
      if (!ambientIsAiElementVisible(ind, doc)) continue;
      if (ambientAiGetAttr(ind, 'data-testid') === 'aux-pane-floating-composer-status') {
        var statusKind = ambientAiGetAttr(ind, 'data-status-kind');
        if (statusKind !== 'working' && statusKind !== 'canceling') continue;
        return true;
      }
      if (ambientIsPanePausedByTakeover(ind, doc)) continue;
      return true;
    }
  } catch (_) {}

  // 3. Active upstream shimmer indicators scoped strictly to visible conversation / subagent / tool panes
  try {
    var shimmers = doc.querySelectorAll('.animate-shimmer-text');
    for (var k = 0; k < shimmers.length; k++) {
      if (ambientIsAllowedActiveShimmer(shimmers[k], doc)) {
        return true;
      }
    }
  } catch (_) {}

  return false;
}

function ambientGetVisibleConversationKey(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return '';
  var parts = [];
  try {
    var views = doc.querySelectorAll(
      '[data-testid="conversation-view"], [data-testid="subagent-tab-conversation"], [data-testid="side-question-tab-conversation"]'
    );
    for (var i = 0; i < views.length; i++) {
      var v = views[i];
      if (!ambientIsAiElementVisible(v, doc)) continue;
      var cid = ambientAiGetAttr(v, 'data-cascade-id');
      var tid = ambientAiGetAttr(v, 'data-testid') || 'view';
      parts.push(tid + ':' + (cid || '__view__'));
    }
  } catch (_) {}
  return parts.join('|');
}

function ambientApplyAiWorkingAttr(doc, working) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  var next = Boolean(working && _ambientState.enabled && _ambientState.breathe && !ambientIsLitePerfActive(targetDoc));
  _ambientAiWorking = next;
  if (!targetDoc || !targetDoc.documentElement) return next;
  var root = targetDoc.documentElement;
  try {
    if (next) {
      if (root.getAttribute(AMBIENT_AI_WORKING_ATTR) !== 'true') {
        root.setAttribute(AMBIENT_AI_WORKING_ATTR, 'true');
      }
    } else {
      if (root.getAttribute(AMBIENT_AI_WORKING_ATTR) !== null) {
        root.removeAttribute(AMBIENT_AI_WORKING_ATTR);
      }
    }
  } catch (_) {}
  return next;
}

function ambientEvaluateAiWorking(doc, immediateIdle) {
  var targetDoc = doc || _ambientAiObservedDoc || (typeof document !== 'undefined' ? document : null);
  if (!_ambientState.enabled || !_ambientState.breathe || ambientIsLitePerfActive(targetDoc)) {
    ambientStopAiActivityTracker(targetDoc);
    return false;
  }

  _ambientAiLastScanAt = ambientAiNow();
  var detected = ambientDetectAiWorkingInDom(targetDoc);
  var convKey = ambientGetVisibleConversationKey(targetDoc);

  if (detected) {
    if (_ambientAiIdleTimer) {
      ambientAiClearTimer(_ambientAiIdleTimer);
      _ambientAiIdleTimer = 0;
    }
    _ambientAiLastConvKey = convKey;
    return ambientApplyAiWorkingAttr(targetDoc, true);
  }

  var convSwitched = convKey !== _ambientAiLastConvKey;
  _ambientAiLastConvKey = convKey;

  if (!_ambientAiWorking) {
    if (_ambientAiIdleTimer) {
      ambientAiClearTimer(_ambientAiIdleTimer);
      _ambientAiIdleTimer = 0;
    }
    return ambientApplyAiWorkingAttr(targetDoc, false);
  }

  // Switched to an idle conversation / Home screen, or resuming from background -> settle immediately (0ms).
  if (convSwitched || immediateIdle === true) {
    if (_ambientAiIdleTimer) {
      ambientAiClearTimer(_ambientAiIdleTimer);
      _ambientAiIdleTimer = 0;
    }
    return ambientApplyAiWorkingAttr(targetDoc, false);
  }

  // Same conversation -> debounce turning OFF (~500ms) so brief tool-to-tool handoffs don't flicker.
  if (!_ambientAiIdleTimer) {
    if (typeof setTimeout === 'function') {
      var firedSync = false;
      var idleTid = setTimeout(function () {
        firedSync = true;
        _ambientAiIdleTimer = 0;
        if (!_ambientState.enabled || !_ambientState.breathe || ambientIsLitePerfActive(targetDoc)) {
          ambientApplyAiWorkingAttr(targetDoc, false);
          return;
        }
        var stillWorking = ambientDetectAiWorkingInDom(targetDoc);
        _ambientAiLastConvKey = ambientGetVisibleConversationKey(targetDoc);
        ambientApplyAiWorkingAttr(targetDoc, stillWorking);
      }, AMBIENT_AI_IDLE_DEBOUNCE_MS);
      if (!firedSync) {
        _ambientAiIdleTimer = idleTid;
      }
    } else {
      return ambientApplyAiWorkingAttr(targetDoc, false);
    }
  }
  return _ambientAiWorking;
}

function ambientIsOwnAmbientTarget(node) {
  var cur = node;
  var hops = 0;
  while (cur && hops < 16) {
    hops++;
    if (cur.id === AMBIENT_BG_ID || cur.id === AMBIENT_CARD_ID || cur.id === AMBIENT_PERF_CARD_ID) return true;
    cur = cur.parentNode || cur.parentElement || null;
  }
  return false;
}

function ambientHasRelevantAiMutation(records, doc) {
  if (!records || !records.length) return true;
  var root = doc && doc.documentElement;
  var head = doc && doc.head;
  for (var i = 0; i < records.length; i++) {
    var rec = records[i];
    if (!rec) continue;
    var target = rec.target;
    if (target && (target === root || target === head || ambientIsOwnAmbientTarget(target))) {
      continue;
    }
    if (rec.type === 'childList') {
      var added = rec.addedNodes;
      if (added && added.length) {
        for (var a = 0; a < added.length; a++) {
          if (ambientAiIsElement(added[a])) return true;
        }
      }
      var removed = rec.removedNodes;
      if (removed && removed.length) {
        for (var r = 0; r < removed.length; r++) {
          if (ambientAiIsElement(removed[r])) return true;
        }
      }
      continue;
    }
    if (rec.type === 'attributes') {
      var attr = rec.attributeName;
      if (attr === 'class') {
        if (_ambientAiWorking) return true;
        var cls = target && typeof target.className === 'string' ? target.className : '';
        if (cls && (cls.indexOf('animate-shimmer-text') !== -1 || cls.indexOf('agy-stop-') !== -1)) {
          return true;
        }
        continue;
      }
      if (attr && AMBIENT_AI_RELEVANT_ATTRS[attr]) {
        return true;
      }
    }
  }
  return false;
}

function ambientScheduleAiScan(doc, delayMs) {
  if (_ambientAiScanTimer) return;
  if (typeof setTimeout !== 'function') {
    ambientEvaluateAiWorking(doc);
    return;
  }
  var firedSync = false;
  var scanTid = setTimeout(function () {
    firedSync = true;
    _ambientAiScanTimer = 0;
    if (!_ambientState.enabled || !_ambientState.breathe || ambientIsLitePerfActive(doc)) {
      ambientStopAiActivityTracker(doc);
      return;
    }
    if (doc && doc.hidden) return;
    ambientEvaluateAiWorking(doc);
  }, delayMs);
  if (!firedSync) {
    _ambientAiScanTimer = scanTid;
  }
}

function ambientNodeMatchesWorkHint(el) {
  if (!ambientAiIsElement(el)) return false;
  var tid = ambientAiGetAttr(el, 'data-testid');
  if (tid && (
    tid === 'input-cancel-button' ||
    tid === 'chat-composer-stop' ||
    tid === 'chat-composer-stop-and-send' ||
    tid === 'side-question-stop-button' ||
    tid === 'coordinator-worker-stop' ||
    tid === 'agent-loading' ||
    tid === 'ephemeral-tool-status' ||
    tid === 'side-question-followup-thinking' ||
    tid === 'side-question-tool-status' ||
    tid === 'browser-subagent-thinking' ||
    tid === 'computer-subagent-thinking' ||
    tid === 'aux-pane-floating-composer-status'
  )) {
    return true;
  }
  var cls = typeof el.className === 'string' ? el.className : '';
  if (cls && (cls.indexOf('agy-stop-') !== -1 || cls.indexOf('animate-shimmer-text') !== -1)) {
    return true;
  }
  if (typeof el.querySelector === 'function') {
    try {
      if (el.querySelector(AMBIENT_AI_STOP_SELECTOR) ||
          el.querySelector(AMBIENT_AI_DIRECT_INDICATOR_SELECTOR) ||
          el.querySelector('.animate-shimmer-text')) {
        return true;
      }
    } catch (_) {}
  }
  return false;
}

function ambientNodeIsTakeoverHint(el) {
  if (!ambientAiIsElement(el)) return false;
  var tid = ambientAiGetAttr(el, 'data-testid');
  if (tid === 'interaction-takeover-card' || tid === 'side-question-waiting-status') return true;
  if (typeof el.querySelector === 'function') {
    try {
      return Boolean(el.querySelector('[data-testid="interaction-takeover-card"], [data-testid="side-question-waiting-status"]'));
    } catch (_) {}
  }
  return false;
}

function ambientMutationMayStartWork(records) {
  if (!records || !records.length) return true;
  for (var i = 0; i < records.length; i++) {
    var rec = records[i];
    if (!rec) continue;
    if (rec.type === 'childList') {
      var added = rec.addedNodes;
      if (added && added.length) {
        for (var a = 0; a < added.length; a++) {
          if (ambientNodeMatchesWorkHint(added[a])) return true;
        }
      }
      var removed = rec.removedNodes;
      if (removed && removed.length) {
        for (var r = 0; r < removed.length; r++) {
          if (ambientNodeIsTakeoverHint(removed[r])) return true;
        }
      }
    } else if (rec.type === 'attributes') {
      var attr = rec.attributeName;
      if (attr === 'class' || attr === 'data-status-kind' || attr === 'data-side-panel-open' ||
          attr === 'data-aux-pane-open' || attr === 'hidden' || attr === 'inert' || attr === 'aria-hidden') {
        return true;
      }
    }
  }
  return false;
}

function ambientOnAiDomMutations(records, doc) {
  if (!_ambientState.enabled || !_ambientState.breathe || ambientIsLitePerfActive(doc)) {
    ambientStopAiActivityTracker(doc);
    return;
  }
  if (doc && doc.hidden) return;
  if (_ambientAiWorking) {
    // Already breathing -> skip in O(1) if a coalesced trailing scan is already scheduled.
    if (_ambientAiScanTimer) return;
    if (!ambientHasRelevantAiMutation(records, doc)) return;
    ambientScheduleAiScan(doc, AMBIENT_AI_SCAN_THROTTLE_MS);
    return;
  }

  if (!ambientHasRelevantAiMutation(records, doc)) return;

  // Currently idle -> turn ON immediately (0ms) on direct AI-work mount/resume,
  // while throttling repeated unrelated idle DOM bursts.
  var now = ambientAiNow();
  if (_ambientAiLastScanAt === 0 ||
      (now - _ambientAiLastScanAt) >= AMBIENT_AI_IDLE_COOLDOWN_MS ||
      ambientMutationMayStartWork(records)) {
    if (_ambientAiScanTimer) {
      ambientAiClearTimer(_ambientAiScanTimer);
      _ambientAiScanTimer = 0;
    }
    ambientEvaluateAiWorking(doc);
  } else {
    ambientScheduleAiScan(doc, AMBIENT_AI_IDLE_COOLDOWN_MS);
  }
}

function ambientStopAiActivityTracker(doc) {
  if (_ambientAiObserver) {
    try { _ambientAiObserver.disconnect(); } catch (_) {}
    _ambientAiObserver = null;
  }
  if (_ambientAiScanTimer) {
    ambientAiClearTimer(_ambientAiScanTimer);
    _ambientAiScanTimer = 0;
  }
  if (_ambientAiIdleTimer) {
    ambientAiClearTimer(_ambientAiIdleTimer);
    _ambientAiIdleTimer = 0;
  }
  var targetDoc = doc || _ambientAiObservedDoc || (typeof document !== 'undefined' ? document : null);
  _ambientAiObservedDoc = null;
  _ambientAiWorking = false;
  _ambientAiLastConvKey = '';
  _ambientAiLastScanAt = 0;
  if (targetDoc && targetDoc.documentElement) {
    try {
      targetDoc.documentElement.removeAttribute(AMBIENT_AI_WORKING_ATTR);
    } catch (_) {}
  }
}

function ambientSyncAiActivityTracker(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  var shouldTrack = Boolean(_ambientState.enabled && _ambientState.breathe && !ambientIsLitePerfActive(targetDoc));
  if (!shouldTrack) {
    ambientStopAiActivityTracker(targetDoc);
    return false;
  }
  if (!targetDoc || !targetDoc.body) {
    return false;
  }

  if (_ambientAiObserver && _ambientAiObservedDoc !== targetDoc) {
    ambientStopAiActivityTracker(_ambientAiObservedDoc);
  }

  if (!_ambientAiObserver) {
    var cb = function (records) {
      ambientOnAiDomMutations(records, targetDoc);
    };
    try {
      if (typeof window !== 'undefined' && typeof window.__AG_CREATE_GUARDED_OBSERVER__ === 'function') {
        _ambientAiObserver = window.__AG_CREATE_GUARDED_OBSERVER__(
          'patches/ambient_theme.js',
          cb,
          { maxBurst: 1000, windowMs: 1000, maxErrors: 10 }
        );
      } else if (typeof MutationObserver === 'function') {
        _ambientAiObserver = new MutationObserver(cb);
      }
      if (_ambientAiObserver) {
        _ambientAiObservedDoc = targetDoc;
        _ambientAiObserver.observe(targetDoc.body, {
          childList: true,
          subtree: true,
          attributes: true,
          attributeFilter: [
            'class',
            'hidden',
            'inert',
            'aria-hidden',
            'data-status-kind',
            'data-side-panel-open',
            'data-aux-pane-open',
            'data-split-overlaid',
            'data-cascade-id'
          ]
        });
      }
    } catch (_) {
      _ambientAiObserver = null;
      _ambientAiObservedDoc = null;
    }
  }

  return ambientEvaluateAiWorking(targetDoc);
}

function ambientIsAiWorking() {
  return Boolean(_ambientAiWorking && _ambientState.enabled && _ambientState.breathe && !ambientIsLitePerfActive());
}

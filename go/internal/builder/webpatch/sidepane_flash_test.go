package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRightSidePaneNoBleedCSSPartitionAndInvariants(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
'use strict';
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const drawerSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/drawer.js'), 'utf8');
const ambientConfigSrc = fs.readFileSync(path.join(root, 'web/src/patches/ambient_theme/config.js'), 'utf8');
const ambientSrc = fs.readFileSync(path.join(root, 'web/src/patches/ambient_theme/styles.js'), 'utf8');
const touchSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/touch-gestures.js'), 'utf8');

const drawerCtx = {};
vm.runInNewContext(drawerSrc, drawerCtx);
const drawerCss = drawerCtx.getGeminiDrawerCss();

const ambientCtx = {};
vm.runInNewContext(ambientConfigSrc + '\n' + ambientSrc, ambientCtx);
const ambientCss = ambientCtx.getAmbientThemeCss();

for (const [name, css] of [['drawer.js', drawerCss], ['ambient_theme/styles.js', ambientCss]]) {
  assert.strictEqual(css.indexOf(':has('), -1, name + ' must contain zero :has() selectors');
  let depth = 0;
  for (let i = 0; i < css.length; i++) {
    if (css[i] === '{') depth++;
    else if (css[i] === '}') depth--;
    assert.ok(depth >= 0, name + ' negative brace depth at ' + i);
  }
  assert.strictEqual(depth, 0, name + ' CSS braces must be balanced');
}
assert.strictEqual(touchSrc.indexOf(':has('), -1, 'touch-gestures.js must contain zero :has() selectors');

// Extract CSS rules active under a portrait 390px viewport (excluding min-width: 521px & prefers-reduced-motion)
function parseCssRulesForPortrait(css) {
  const clean = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const rules = [];
  let i = 0;
  function parseBlock(endChar, active) {
    while (i < clean.length) {
      while (i < clean.length && /\s/.test(clean[i])) i++;
      if (i >= clean.length) break;
      if (endChar && clean[i] === endChar) { i++; break; }
      if (clean[i] === '@') {
        const atStart = i;
        while (i < clean.length && clean[i] !== '{' && clean[i] !== ';') i++;
        const prelude = clean.slice(atStart, i).trim();
        if (clean[i] === ';') { i++; continue; }
        i++; // '{'
        const isMedia = prelude.startsWith('@media');
        const isLayer = prelude.startsWith('@layer');
        const keep = active && (
          isLayer ||
          (isMedia && !prelude.includes('min-width: 521px') && !prelude.includes('prefers-reduced-motion') && !prelude.includes('prefers-reduced-transparency'))
        );
        parseBlock('}', keep);
        continue;
      }
      const selStart = i;
      while (i < clean.length && clean[i] !== '{' && clean[i] !== '}') i++;
      if (i >= clean.length || clean[i] === '}') { if (clean[i] === '}') i++; break; }
      const selText = clean.slice(selStart, i).trim();
      i++; // '{'
      const bodyStart = i;
      let brace = 1;
      while (i < clean.length && brace > 0) {
        if (clean[i] === '{') brace++;
        else if (clean[i] === '}') brace--;
        i++;
      }
      const bodyText = clean.slice(bodyStart, i - 1);
      if (!active || !selText) continue;
      const decls = {};
      for (const part of bodyText.split(';')) {
        const colon = part.indexOf(':');
        if (colon === -1) continue;
        const prop = part.slice(0, colon).trim().toLowerCase();
        const rawVal = part.slice(colon + 1).trim();
        const important = /!important\s*$/i.test(rawVal);
        const value = rawVal.replace(/\s*!important\s*$/i, '').trim();
        if (prop) decls[prop] = { value, important };
      }
      for (const s of splitComma(selText)) {
        rules.push({ selector: s, decls, order: rules.length });
      }
    }
  }
  parseBlock(null, true);
  return rules;
}

function splitComma(sel) {
  const out = [];
  let cur = '', depth = 0;
  for (let i = 0; i < sel.length; i++) {
    const ch = sel[i];
    if (ch === '(' || ch === '[') depth++;
    else if (ch === ')' || ch === ']') depth--;
    if (ch === ',' && depth === 0) {
      if (cur.trim()) out.push(cur.trim());
      cur = '';
    } else cur += ch;
  }
  if (cur.trim()) out.push(cur.trim());
  return out;
}

function selectorSpecificity(sel) {
  let b = 0, c = 0;
  // Count :not(...) inner specificity
  let s = sel.replace(/:not\(([^)]+)\)/g, (_, inner) => {
    const sub = selectorSpecificity(inner);
    b += sub[1];
    c += sub[2];
    return '';
  });
  // Pseudo-elements
  s = s.replace(/::[a-zA-Z0-9_-]+/g, () => { c++; return ''; });
  // Attribute selectors
  s = s.replace(/\[[^\]]+\]/g, () => { b++; return ''; });
  // Pseudo-classes
  s = s.replace(/:[a-zA-Z0-9_-]+(?:\([^)]*\))?/g, () => { b++; return ''; });
  // Classes
  s = s.replace(/\.[a-zA-Z0-9_\\-]+/g, () => { b++; return ''; });
  // IDs
  let a = 0;
  s = s.replace(/#[a-zA-Z0-9_-]+/g, () => { a++; return ''; });
  // Elements
  for (const tok of s.split(/[\s>+~]+/)) {
    if (tok && tok !== '*') c++;
  }
  return [a, b, c];
}

function matchCompound(el, raw) {
  let s = raw.trim();
  if (!s) return false;
  if (s.includes('::')) return false;
  const notRe = /:not\(([^)]+)\)/g;
  let m;
  while ((m = notRe.exec(s)) !== null) {
    if (matchCompound(el, m[1])) return false;
  }
  s = s.replace(/:not\([^)]+\)/g, '');
  const nthRe = /:nth-child\((\d+)\)/g;
  while ((m = nthRe.exec(s)) !== null) {
    const n = parseInt(m[1], 10);
    if (!el.parent || el.parent.children.indexOf(el) + 1 !== n) return false;
  }
  s = s.replace(nthRe, '');
  if (s.includes(':first-child')) {
    if (!el.parent || el.parent.children[0] !== el) return false;
    s = s.replace(/:first-child/g, '');
  }
  if (s.includes(':last-child')) {
    if (!el.parent || el.parent.children[el.parent.children.length - 1] !== el) return false;
    s = s.replace(/:last-child/g, '');
  }
  if (/:[a-z]/i.test(s)) return false;
  const attrRe = /\[([^\]=^$*]+)(?:(\^?=|\*=)"([^"]*)")?\]/g;
  while ((m = attrRe.exec(s)) !== null) {
    const [, k, op, v] = m;
    const actual = el.attrs[k];
    if (!op) { if (actual === undefined) return false; }
    else if (op === '=') { if (actual !== v) return false; }
    else if (op === '^=') { if (typeof actual !== 'string' || !actual.startsWith(v)) return false; }
    else if (op === '*=') { if (typeof actual !== 'string' || !actual.includes(v)) return false; }
  }
  s = s.replace(attrRe, '');
  const idRe = /#([a-zA-Z0-9_-]+)/g;
  while ((m = idRe.exec(s)) !== null) {
    if (el.attrs.id !== m[1]) return false;
  }
  s = s.replace(idRe, '');
  const clsRe = /\.([a-zA-Z0-9_\\-]+)/g;
  while ((m = clsRe.exec(s)) !== null) {
    if (!el.classes.has(m[1].replace(/\\/g, ''))) return false;
  }
  s = s.replace(clsRe, '');
  if (s && s !== '*' && s.toLowerCase() !== el.tag) return false;
  return true;
}

function tokenizeSelector(sel) {
  const tokens = [];
  let cur = '', depth = 0;
  for (let i = 0; i < sel.length; i++) {
    const ch = sel[i];
    if (ch === '(' || ch === '[') { depth++; cur += ch; continue; }
    if (ch === ')' || ch === ']') { depth--; cur += ch; continue; }
    if (depth === 0 && (ch === '>' || ch === '+' || ch === '~')) {
      if (cur.trim()) tokens.push(cur.trim());
      tokens.push(ch);
      cur = '';
    } else if (depth === 0 && /\s/.test(ch)) {
      if (cur.trim()) { tokens.push(cur.trim()); cur = ''; }
    } else {
      cur += ch;
    }
  }
  if (cur.trim()) tokens.push(cur.trim());
  return tokens;
}

function matchesSelector(el, sel) {
  const toks = tokenizeSelector(sel);
  if (toks.length === 0) return false;
  function matchAt(node, idx) {
    if (!node || !matchCompound(node, toks[idx])) return false;
    if (idx === 0) return true;
    const prev = toks[idx - 1];
    if (prev === '>') return matchAt(node.parent, idx - 2);
    if (prev === '+') {
      if (!node.parent) return false;
      const pos = node.parent.children.indexOf(node);
      return pos > 0 && matchAt(node.parent.children[pos - 1], idx - 2);
    }
    if (prev === '~') {
      if (!node.parent) return false;
      const pos = node.parent.children.indexOf(node);
      for (let k = pos - 1; k >= 0; k--) {
        if (matchAt(node.parent.children[k], idx - 2)) return true;
      }
      return false;
    }
    let anc = node.parent;
    while (anc) {
      if (matchAt(anc, idx - 1)) return true;
      anc = anc.parent;
    }
    return false;
  }
  return matchAt(el, toks.length - 1);
}

function computeStyle(el, rules, inlineStyle = {}) {
  const best = {};
  for (const r of rules) {
    if (!matchesSelector(el, r.selector)) continue;
    const spec = selectorSpecificity(r.selector);
    for (const [prop, d] of Object.entries(r.decls)) {
      const rank = [d.important ? 1 : 0, spec[0], spec[1], spec[2], r.order];
      const cur = best[prop];
      if (!cur || compareRank(rank, cur.rank) >= 0) {
        best[prop] = { value: d.value, important: d.important, rank };
      }
    }
  }
  for (const [prop, value] of Object.entries(inlineStyle)) {
    const cur = best[prop];
    if (!cur || !cur.important) {
      best[prop] = { value, important: false, rank: [0, 999, 0, 0, 999999] };
    }
  }
  const out = {};
  for (const [k, v] of Object.entries(best)) out[k] = v.value;
  return out;
}

function compareRank(a, b) {
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return a[i] - b[i];
  }
  return 0;
}

function mkNode(tag, classes = [], attrs = {}) {
  return { tag, classes: new Set(classes), attrs: { ...attrs }, parent: null, children: [] };
}
function append(parent, child) { child.parent = parent; parent.children.push(child); return child; }

const drawerRules = parseCssRulesForPortrait(drawerCss);
const ambientRules = parseCssRulesForPortrait(ambientCss);
const combinedRules = [...drawerRules, ...ambientRules.map((r, idx) => ({ ...r, order: drawerRules.length + idx }))];

function buildTree({ dark, ambient, tagged, bodyOpen, bodyPush, bodyAnim, hostOpen, hostPush, hostAnim, overlaid }) {
  const html = mkNode('html', dark ? ['dark'] : ['light'], {
    'data-agy-custom-theme': ambient ? 'true' : 'false',
    ...(ambient ? { 'data-agy-ambient': 'true' } : {})
  });
  const body = append(html, mkNode('body', [
    ...(dark ? ['theme-dark', 'dark'] : ['theme-light']),
    ...(bodyOpen ? ['agy-gem-right-open'] : []),
    ...(bodyPush ? ['agy-gem-right-pushing'] : []),
    ...(bodyAnim ? ['agy-gem-right-animating'] : [])
  ], { 'data-agy-theme': dark ? 'dark' : 'light' }));
  const host = append(body, mkNode('div', [
    ...(tagged ? ['agy-gem-right-host'] : []),
    ...(hostOpen ? ['agy-gem-right-open'] : []),
    ...(hostPush ? ['agy-gem-right-pushing'] : []),
    ...(hostAnim ? ['agy-gem-right-animating'] : [])
  ]));
  const main = append(host, mkNode('div', tagged ? ['agy-gem-right-main'] : [],
    overlaid ? { 'data-split-overlaid': 'true' } : {}));
  const popover = append(host, mkNode('div', [], { 'data-testid': 'side-panel-popover' }));
  append(popover, mkNode('div', tagged ? ['agy-gem-right-backdrop'] : [], { 'data-testid': 'side-panel-popover-backdrop' }));
  const drawer = append(popover, mkNode('div', [
    'surface-opaque',
    ...(tagged ? ['agy-gem-right-drawer'] : [])
  ]));
  return { html, body, host, main, popover, drawer };
}

// 1. Exhaustive mathematical partition proof across all 128 state combinations (Light, Dark)
//    When host/main are tagged, EVERY non-Ambient state must satisfy:
//      (main has opaque background AND z-index >= 48) OR (drawer has visibility:hidden, opacity:0, transition:none)
for (const dark of [false, true]) {
  for (let mask = 0; mask < 128; mask++) {
    const state = {
      dark,
      ambient: false,
      tagged: true,
      bodyOpen: Boolean(mask & 1),
      bodyPush: Boolean(mask & 2),
      bodyAnim: Boolean(mask & 4),
      hostOpen: Boolean(mask & 8),
      hostPush: Boolean(mask & 16),
      hostAnim: Boolean(mask & 32),
      overlaid: Boolean(mask & 64)
    };
    const { main, drawer } = buildTree(state);
    const mainStyle = computeStyle(main, combinedRules);
    const drawerStyle = computeStyle(drawer, combinedRules, {
      transform: state.overlaid ? 'translateX(0%)' : 'translateX(100%)',
      visibility: state.overlaid ? 'visible' : 'hidden',
      'transition-property': 'transform, visibility'
    });
    const mainOpaque = Boolean(mainStyle['background-color'] && mainStyle['background-color'] !== 'transparent') &&
      Number(mainStyle['z-index'] || 0) >= 48;
    const drawerHiddenNoTail = drawerStyle.visibility === 'hidden' &&
      drawerStyle.opacity === '0' &&
      drawerStyle.transition === 'none';

    assert.ok(mainOpaque || drawerHiddenNoTail,
      'Bleed-through possible for dark=' + dark + ' mask=' + mask + ' state=' + JSON.stringify(state) +
      ' mainStyle=' + JSON.stringify(mainStyle) + ' drawerStyle=' + JSON.stringify(drawerStyle));

    if (mask === 0) {
      // Idle closed: drawer MUST be hidden with zero transition tail (and main transparent for aura)
      assert.strictEqual(drawerHiddenNoTail, true, 'idle closed drawer must be hidden with transition:none');
      assert.strictEqual(mainStyle['background-color'], undefined, 'idle closed main keeps transparent bg for aura');
    }
    if (state.overlaid && !state.bodyPush && !state.hostPush) {
      assert.strictEqual(drawerStyle.visibility, 'visible', 'open drawer must be visible');
      assert.strictEqual(drawerStyle.opacity, '1', 'open drawer must have opacity 1');
      assert.strictEqual(mainOpaque, true, 'open main pane must be opaque above z-45 drawer');
    }
  }
}

// 2. Untagged initial mount safety (before dom-hooks tags .agy-gem-right-host/.agy-gem-right-main)
{
  const closedUntagged = buildTree({ dark: true, ambient: false, tagged: false, bodyOpen: false, bodyPush: false, bodyAnim: false, hostOpen: false, hostPush: false, hostAnim: false, overlaid: false });
  const dClosed = computeStyle(closedUntagged.drawer, combinedRules, { visibility: 'hidden', 'transition-property': 'transform, visibility' });
  assert.strictEqual(dClosed.visibility, 'hidden', 'untagged idle-closed drawer hidden');
  assert.strictEqual(dClosed.opacity, '0', 'untagged idle-closed drawer opacity 0');
  assert.strictEqual(dClosed.transition, 'none', 'untagged idle-closed drawer transition none');

  const openUntagged = buildTree({ dark: true, ambient: false, tagged: false, bodyOpen: false, bodyPush: false, bodyAnim: false, hostOpen: false, hostPush: false, hostAnim: false, overlaid: true });
  const mOpen = computeStyle(openUntagged.main, combinedRules);
  assert.strictEqual(Number(mOpen['z-index']), 48, 'untagged overlaid main still gets z-index 48');
  assert.ok(mOpen['background-color'] && mOpen['background-color'] !== 'transparent', 'untagged overlaid main still gets opaque dark background');
}

// 3. Ambient Glass invariant: main ALWAYS transparent, idle-closed drawer offscreen (+100%) + hidden + transition:none
{
  const ambClosed = buildTree({ dark: true, ambient: true, tagged: true, bodyOpen: false, bodyPush: false, bodyAnim: false, hostOpen: false, hostPush: false, hostAnim: false, overlaid: false });
  const dAmbClosed = computeStyle(ambClosed.drawer, combinedRules, { visibility: 'hidden', 'transition-property': 'transform, visibility' });
  assert.strictEqual(dAmbClosed.visibility, 'hidden', 'Ambient idle-closed drawer hidden');
  assert.strictEqual(dAmbClosed.opacity, '0', 'Ambient idle-closed drawer opacity 0');
  assert.strictEqual(dAmbClosed.transition, 'none', 'Ambient idle-closed drawer transition none');
  assert.strictEqual(dAmbClosed.transform, 'translate3d(100%, 0, 0)', 'Ambient idle-closed drawer sits offscreen at +100%');

  const ambOpen = buildTree({ dark: true, ambient: true, tagged: true, bodyOpen: true, bodyPush: false, bodyAnim: false, hostOpen: true, hostPush: false, hostAnim: false, overlaid: true });
  const mAmbOpen = computeStyle(ambOpen.main, combinedRules);
  assert.strictEqual(mAmbOpen['background-color'], 'transparent', 'Ambient main stays transparent when open');
}

console.log('RIGHT_SIDEPANE_CSS_PARTITION_OK');
`

	scriptPath := filepath.Join(t.TempDir(), "sidepane_css_partition.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sidepane CSS partition test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "RIGHT_SIDEPANE_CSS_PARTITION_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

func TestRightSidePaneCloseAndSwipeSettleNoFlashInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
'use strict';
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const gemDir = path.join(root, 'web/src/patches/gemini_ui');
const gemBundle = '(function(){\n' +
  ['config.js', 'tokens.js', 'surfaces.js', 'composer.js', 'drawer.js', 'sheets.js', 'dom-hooks.js', 'public-api.js']
    .map(f => fs.readFileSync(path.join(gemDir, f), 'utf8')).join('\n') +
  '\n})();\n';
const touchSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/touch-gestures.js'), 'utf8');

function makeClassList(onMutate) {
  const set = new Set();
  return {
    add(...cls) { for (const c of cls) if (c) { set.add(c); if (onMutate) onMutate('add', c); } },
    remove(...cls) { for (const c of cls) if (c) { set.delete(c); if (onMutate) onMutate('remove', c); } },
    contains(c) { return set.has(c); }
  };
}

function makeEl(tag, attrs = {}, onClassMutate) {
  const attrMap = new Map(Object.entries(attrs));
  const listeners = Object.create(null);
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    get id() { return attrMap.has('id') ? String(attrMap.get('id')) : ''; },
    set id(v) { attrMap.set('id', String(v)); },
    style: {},
    children: [],
    parentElement: null,
    isConnected: true,
    classList: makeClassList(onClassMutate),
    getAttribute(k) { return attrMap.has(k) ? String(attrMap.get(k)) : null; },
    setAttribute(k, v) { attrMap.set(k, String(v)); },
    removeAttribute(k) { attrMap.delete(k); },
    hasAttribute(k) { return attrMap.has(k); },
    appendChild(child) { child.parentElement = el; el.children.push(child); return child; },
    removeChild(child) {
      const idx = el.children.indexOf(child);
      if (idx !== -1) el.children.splice(idx, 1);
      child.parentElement = null;
      return child;
    },
    contains(node) {
      let cur = node;
      while (cur) { if (cur === el) return true; cur = cur.parentElement; }
      return false;
    },
    get previousElementSibling() {
      if (!el.parentElement) return null;
      const idx = el.parentElement.children.indexOf(el);
      return idx > 0 ? el.parentElement.children[idx - 1] : null;
    },
    get nextElementSibling() {
      if (!el.parentElement) return null;
      const idx = el.parentElement.children.indexOf(el);
      return idx >= 0 && idx + 1 < el.parentElement.children.length ? el.parentElement.children[idx + 1] : null;
    },
    getBoundingClientRect() { return { left: 0, top: 0, width: 390, height: 844, right: 390, bottom: 844 }; },
    addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
    removeEventListener(type, fn) { if (listeners[type]) listeners[type] = listeners[type].filter(f => f !== fn); },
    dispatch(type, ev) { for (const fn of [...(listeners[type] || [])]) fn(ev); },
    _matchesSingle(sel) {
      sel = sel.trim();
      if (!sel) return false;
      if (sel.startsWith('.')) return el.classList.contains(sel.slice(1));
      const attrMatch = sel.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
      if (attrMatch) {
        const [, k, v] = attrMatch;
        return v === undefined ? el.hasAttribute(k) : el.getAttribute(k) === v;
      }
      return sel.toUpperCase() === el.tagName;
    },
    matches(selector) { return selector.split(',').some(s => el._matchesSingle(s)); },
    closest(selector) {
      let cur = el;
      while (cur) { if (cur.matches && cur.matches(selector)) return cur; cur = cur.parentElement; }
      return null;
    },
    querySelector(selector) {
      for (const ch of el.children) {
        if (ch.matches && ch.matches(selector)) return ch;
        const found = ch.querySelector(selector);
        if (found) return found;
      }
      return null;
    },
    querySelectorAll(selector) {
      const out = [];
      for (const ch of el.children) {
        if (ch.matches && ch.matches(selector)) out.push(ch);
        out.push(...ch.querySelectorAll(selector));
      }
      return out;
    }
  };
  return el;
}

async function run() {
  const docListeners = { capture: Object.create(null), bubble: Object.create(null) };
  const rafQueue = [];
  const timers = [];
  let nextTimerId = 1;

  function fakeSetTimeout(fn, ms) {
    const id = nextTimerId++;
    timers.push({ id, fn, ms, cleared: false });
    return id;
  }
  function fakeClearTimeout(id) {
    for (const t of timers) if (t.id === id) t.cleared = true;
  }
  function flushTimers() {
    while (timers.some(t => !t.cleared)) {
      const next = timers.find(t => !t.cleared);
      next.cleared = true;
      next.fn();
    }
  }

  let pushingRemovalDrawerVisibility = null;
  let pushingRemovalDrawerTransition = null;

  const html = makeEl('html');
  const head = makeEl('head');
  const body = makeEl('body');
  html.appendChild(head);
  html.appendChild(body);

  const shell = makeEl('div'); shell.classList.add('agy-shell');
  const sheet = makeEl('div'); sheet.classList.add('agy-sheet');
  let drawer;
  const host = makeEl('div', {}, (op, cls) => {
    if (op === 'remove' && cls === 'agy-gem-right-pushing' && drawer) {
      pushingRemovalDrawerVisibility = drawer.style.visibility;
      pushingRemovalDrawerTransition = drawer.style.transition;
    }
  });
  const main = makeEl('div');
  const popover = makeEl('div', { 'data-testid': 'side-panel-popover' });
  const backdrop = makeEl('div', { 'data-testid': 'side-panel-popover-backdrop' });
  drawer = makeEl('div');
  const content = makeEl('div', { 'data-testid': 'side-panel-popover-content' });
  const sideQuestion = makeEl('div', { 'data-testid': 'side-question-tab-content' });
  drawer.style.visibility = 'hidden';
  drawer.style.transform = 'translateX(100%)';
  backdrop.style.pointerEvents = 'none';

  content.appendChild(sideQuestion);
  drawer.appendChild(content);
  popover.appendChild(backdrop);
  popover.appendChild(drawer);
  host.appendChild(main);
  host.appendChild(popover);

  const auxBtn = makeEl('button', { 'data-testid': 'toggle-aux-sidebar' });
  sheet.appendChild(host);
  shell.appendChild(sheet);
  shell.appendChild(auxBtn);
  body.appendChild(shell);

  let sideOpen = false;
  function setReactOpen(open) {
    sideOpen = open;
    if (open) {
      main.setAttribute('data-split-overlaid', 'true');
      drawer.style.transform = 'translateX(0%)';
      drawer.style.visibility = 'visible';
      drawer.style.pointerEvents = 'auto';
      backdrop.style.opacity = '1';
      backdrop.style.pointerEvents = 'auto';
    } else {
      main.removeAttribute('data-split-overlaid');
      drawer.style.transform = 'translateX(100%)';
      drawer.style.visibility = 'hidden';
      drawer.style.pointerEvents = 'none';
      backdrop.style.opacity = '0';
      backdrop.style.pointerEvents = 'none';
    }
  }
  auxBtn.click = () => {
    for (const fn of (docListeners.capture.click || [])) fn({ target: auxBtn });
    setReactOpen(!sideOpen);
    for (const fn of (docListeners.bubble.click || [])) fn({ target: auxBtn });
  };
  backdrop.click = () => {
    for (const fn of (docListeners.capture.click || [])) fn({ target: backdrop });
    setReactOpen(false);
    for (const fn of (docListeners.bubble.click || [])) fn({ target: backdrop });
  };

  const doc = {
    documentElement: html,
    head,
    body,
    activeElement: body,
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return html.querySelector('[id="' + id + '"]'); },
    querySelector(sel) { return html.querySelector(sel); },
    querySelectorAll(sel) { return html.querySelectorAll(sel); },
    addEventListener(type, fn, opts) {
      const cap = typeof opts === 'boolean' ? opts : Boolean(opts && opts.capture);
      const bucket = cap ? docListeners.capture : docListeners.bubble;
      (bucket[type] = bucket[type] || []).push(fn);
    }
  };

  let perfNow = 1000;
  const win = {
    innerWidth: 390,
    innerHeight: 844,
    document: doc,
    matchMedia: () => ({ matches: false }),
    getComputedStyle: (el) => ({ pointerEvents: el.style.pointerEvents || 'auto', overflowX: 'visible' }),
    addEventListener() {},
    requestAnimationFrame(cb) { rafQueue.push(cb); return rafQueue.length; },
    cancelAnimationFrame() {},
    performance: { now: () => perfNow },
    __agDomScheduler: { subscribe() { return () => {}; }, setMotionActive() {} }
  };

  const sandbox = {
    window: win,
    document: doc,
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    Promise,
    performance: win.performance,
    requestAnimationFrame: win.requestAnimationFrame,
    cancelAnimationFrame: win.cancelAnimationFrame,
    console
  };
  vm.createContext(sandbox);
  vm.runInContext(gemBundle, sandbox);
  vm.runInContext(touchSrc + '\ninstallTouchGestures(window, document);', sandbox);

  // Test 1: Tap-open then tap-close -> transitionend on main clears animating cleanly into idle-closed
  auxBtn.click();
  assert.strictEqual(body.classList.contains('agy-gem-right-open'), true, 'open after tap');
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), true, 'animating during open');
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), false, 'animating cleared on open end');

  auxBtn.click();
  assert.strictEqual(body.classList.contains('agy-gem-right-open'), false, 'open false on close click');
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), true, 'animating keeps main opaque during close slide');
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), false, 'animating cleared on close end');
  assert.strictEqual(host.classList.contains('agy-gem-right-animating'), false, 'host animating cleared on close end');
  assert.strictEqual(main.hasAttribute('data-split-overlaid'), false, 'idle-closed state reached for instant CSS hide');

  // Test 2: Programmatic close (e.g. Side Question tab X close) arms animating + listens for transitionend
  setReactOpen(true);
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains('agy-gem-right-open'), true);
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), false);

  setReactOpen(false);
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains('agy-gem-right-open'), false);
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), true, 'programmatic close arms animating so main stays opaque');
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  assert.strictEqual(body.classList.contains('agy-gem-right-animating'), false, 'programmatic close cleans up cleanly on transitionend');

  // Test 3: Swipe-right to close hides drawer BEFORE dropping agy-gem-right-pushing (zero 230ms flash)
  setReactOpen(true);
  win.__agGeminiUi.syncState();
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  pushingRemovalDrawerVisibility = null;
  pushingRemovalDrawerTransition = null;

  function fireTouch(type, clientX, clientY, target) {
    const ev = {
      touches: type === 'touchend' ? [] : [{ clientX, clientY }],
      changedTouches: [{ clientX, clientY }],
      target,
      cancelable: true,
      preventDefault() {},
      stopPropagation() {}
    };
    for (const fn of (docListeners.capture[type] || [])) fn(ev);
    for (const fn of (docListeners.bubble[type] || [])) fn(ev);
  }

  perfNow = 2000;
  fireTouch('touchstart', 100, 300, sideQuestion);
  perfNow = 2020;
  fireTouch('touchmove', 130, 300, sideQuestion);
  perfNow = 2050;
  fireTouch('touchmove', 320, 300, sideQuestion);
  while (rafQueue.length) rafQueue.shift()();
  assert.strictEqual(host.classList.contains('agy-gem-right-pushing'), true, 'pushing active during swipe-close');
  perfNow = 2060;
  fireTouch('touchend', 320, 300, sideQuestion);
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  flushTimers();

  assert.strictEqual(pushingRemovalDrawerVisibility, 'hidden', 'drawer visibility MUST be hidden BEFORE agy-gem-right-pushing is removed');
  assert.strictEqual(pushingRemovalDrawerTransition, 'none', 'drawer transition MUST be none BEFORE agy-gem-right-pushing is removed');
  assert.strictEqual(host.classList.contains('agy-gem-right-pushing'), false, 'pushing cleared after swipe-close');
  assert.strictEqual(host.classList.contains('agy-gem-right-open'), false, 'open cleared after swipe-close');
  assert.strictEqual(host.classList.contains('agy-gem-right-animating'), false, 'animating cleared after swipe-close');

  // Test 4: Ambient Glass swipe-left pre-mount keeps drawer at +100% synchronously (zero 1-frame 0% flash)
  html.setAttribute('data-agy-ambient', 'true');
  perfNow = 3000;
  fireTouch('touchstart', 300, 300, main);
  perfNow = 3020;
  fireTouch('touchmove', 260, 300, main);
  // Synchronously right after lock (BEFORE rAF runs!), drawer.style.transform must NOT be React's translateX(0%)!
  assert.strictEqual(drawer.style.transform, 'translate3d(390.0px, 0, 0)',
    'Ambient swipe-open pre-mount must immediately restore +100% offset synchronously (got: ' + drawer.style.transform + ')');
  // Cancel swipe and confirm clean idle-closed settle
  perfNow = 3040;
  fireTouch('touchend', 260, 300, main);
  main.dispatch('transitionend', { target: main, propertyName: 'transform' });
  flushTimers();
  assert.strictEqual(host.classList.contains('agy-gem-right-pushing'), false);
  assert.strictEqual(host.classList.contains('agy-gem-right-open'), false);
  assert.strictEqual(drawer.style.visibility, 'hidden');

  // Test 5: pointerdown on untagged host/main still tags .agy-gem-right-host & .agy-gem-right-main before arming
  host.classList.remove('agy-gem-right-host');
  main.classList.remove('agy-gem-right-main');
  for (const fn of (docListeners.capture.pointerdown || [])) fn({ target: auxBtn });
  assert.strictEqual(host.classList.contains('agy-gem-right-host'), true, 'pointerdown tags agy-gem-right-host');
  assert.strictEqual(main.classList.contains('agy-gem-right-main'), true, 'pointerdown tags agy-gem-right-main');

  console.log('RIGHT_SIDEPANE_NO_FLASH_NODE_OK');
}

run().catch(err => { console.error(err); process.exit(1); });
`

	scriptPath := filepath.Join(t.TempDir(), "sidepane_no_flash_node.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sidepane no-flash node test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "RIGHT_SIDEPANE_NO_FLASH_NODE_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

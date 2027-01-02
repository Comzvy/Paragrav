package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBarPositionStaticCSSInvariants(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not available in PATH: %v", err)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const gemDir = path.join(root, 'web/src/patches/gemini_ui');

const files = [
  ['surfaces.js', 'getGeminiSurfacesCss'],
  ['composer.js', 'getGeminiComposerCss'],
  ['drawer.js', 'getGeminiDrawerCss'],
];

function checkBracesAndNoHas(name, css) {
  assert.strictEqual(css.indexOf(':has('), -1, name + ' must not contain :has(');
  let depth = 0;
  for (let i = 0; i < css.length; i++) {
    if (css[i] === '{') depth++;
    else if (css[i] === '}') depth--;
    assert.ok(depth >= 0, name + ' negative CSS brace depth at ' + i);
  }
  assert.strictEqual(depth, 0, name + ' CSS braces must be balanced');
}

function checkSafeBottomWrapped(name, txt) {
  const matches = txt.match(/env\(safe-area-inset-bottom[^)]*\)/g) || [];
  for (const m of matches) {
    const wrapped = 'var(--agy-safe-bottom, ' + m + ')';
    assert.ok(txt.includes(wrapped), name + ' has unwrapped ' + m);
  }
}

const rendered = {};
for (const [file, fn] of files) {
  const src = fs.readFileSync(path.join(gemDir, file), 'utf8');
  assert.strictEqual(src.indexOf(':has('), -1, file + ' source must not contain :has(');
  checkSafeBottomWrapped(file, src);
  const ctx = {};
  vm.runInNewContext(src, ctx);
  const css = ctx[fn]();
  checkBracesAndNoHas(file, css);
  rendered[file] = { src, css };
}

// surfaces.js must never reference data-agy-ambient="true"
assert.strictEqual(rendered['surfaces.js'].src.indexOf('data-agy-ambient="true"'), -1,
  'surfaces.js must not exclude Ambient Glass');

const surfacesCss = rendered['surfaces.js'].css;
for (const needle of [
  'html[data-agy-bar-pos="bottom"] [data-main-content-header]',
  'html[data-agy-bar-pos="bottom"] [data-main-content-header]::after',
  'html[data-agy-bar-pos="bottom"] [data-main-content-body]',
  'html[data-agy-bar-pos="bottom"] [data-testid="pane-title-bar"]',
  'html[data-agy-bar-pos="bottom"] [data-testid="mobile-title-bar"]',
  'html[data-agy-bar-pos="bottom"] [data-testid="mobile-title-bar"]::after',
  'html[data-agy-bar-pos="bottom"] body:not(.agy-gem-settings-open) .agy-shell div.absolute.right-0.z-50',
  'html[data-agy-bar-pos="bottom"] body:not(.agy-gem-settings-open) .agy-shell div.absolute.left-0.top-0.z-50:not(.bottom-0):not(.surface-opaque)',
  'bottom: 100% !important;',
  'transform: scaleY(-1);',
  '#agy-gem-hybrid-top-title {',
  'html[data-agy-bar-pos="bottom"] .agy-sheet[data-agy-hybrid-title="1"] [data-main-content-body]',
  'html[data-agy-bar-pos="bottom"] .agy-sheet[data-agy-hybrid-title="1"] [data-main-content-header] nav',
  'html[data-agy-bar-pos="bottom"] .agy-sheet[data-agy-hybrid-title="1"]:not(.agy-gem-home-active) #agy-gem-hybrid-top-title',
  'var(--gem-header-fade, none)',
]) {
  assert.ok(surfacesCss.includes(needle), 'surfaces.js bottom CSS missing: ' + needle);
}
assert.strictEqual(rendered['surfaces.js'].src.indexOf('clip-path:'), -1, 'surfaces.js must not introduce clip-path visual restyling');
assert.strictEqual(surfacesCss.includes('background-color: var(--card, #FFFFFF) !important;'), false,
  'surfaces.js bottom mode must keep existing pill/transparent styling unchanged');

const composerCss = rendered['composer.js'].css;
for (const needle of [
  'html[data-agy-bar-pos="bottom"] .agy-home > div > .shrink-0',
  'html[data-agy-bar-pos="bottom"] [data-testid="conversation-view"] .flex-shrink-0.px-4',
  'padding-bottom: 6px !important;',
]) {
  assert.ok(composerCss.includes(needle), 'composer.js bottom CSS missing: ' + needle);
}

const drawerCss = rendered['drawer.js'].css;
for (const needle of [
  'html[data-agy-bar-pos="bottom"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [role="navigation"] > div:first-child',
  'order: 0 !important;',
  'position: static !important;',
  'data-agy-drawer-remote="1"',
  'html[data-agy-bar-pos="bottom"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [role="navigation"] > div:first-child > div.agy-gem-drawer-header-row > .agy-gem-drawer-actions',
  'html[data-agy-bar-pos="bottom"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [data-testid="new-conversation-button"]',
  'width: 48px !important;',
  'border-radius: 24px !important;',
  'html[data-agy-bar-pos="bottom"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"]::after',
  'html[data-agy-bar-pos="bottom"] [data-testid="settings-menu-drawer"] > div:first-child',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-ghost > div:first-child',
  'height: 0 !important;',
  'html[data-agy-bar-pos="bottom"] [data-testid="settings-menu-drawer"] > div:nth-child(2)',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-ghost > div:nth-child(2)',
  'html[data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"] .agy-gem-settings-search-wrap',
  'padding: 6px 58px calc(8px + var(--agy-safe-bottom, env(safe-area-inset-bottom, 0px))) 16px !important;',
  'html[data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"] .agy-gem-settings-search-wrap > .agy-gem-settings-search-sticky',
  'html[data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"] .agy-gem-settings-search-wrap > [data-testid="settings-search-results"]',
  'html[data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"] .agy-gem-settings-search-wrap > [data-testid="settings-search-empty"]',
  'order: 1 !important;',
  'order: 2 !important;',
  'max-height: 45vh !important;',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-shell .agy-gem-settings-pane',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-shell .agy-gem-settings-header',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-shell .agy-gem-settings-header::after',
  'border-bottom: 1px solid var(--border, rgba(128, 128, 128, 0.14)) !important;',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-shell [data-testid="open-settings-menu-btn"]',
  'html[data-agy-bar-pos="bottom"] .agy-gem-settings-modal-close',
]) {
  assert.ok(drawerCss.includes(needle), 'drawer.js bottom CSS missing: ' + needle);
}
assert.strictEqual(drawerCss.includes('#agy-gem-settings-search-pill'), false,
  'drawer.js must not introduce invented search pill visual element');

// Ambient Glass parity rules
const ambientCss = fs.readFileSync(path.join(root, 'web/src/patches/ambient_theme/styles.js'), 'utf8');
assert.strictEqual(ambientCss.indexOf(':has('), -1, 'ambient_theme/styles.js must not contain :has(');
checkSafeBottomWrapped('ambient_theme/styles.js', ambientCss);
for (const needle of [
  'html[data-agy-ambient="true"][data-agy-bar-pos="bottom"] [data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [role="navigation"] > div:first-child',
  'html[data-agy-ambient="true"][data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"] .agy-gem-settings-search-wrap',
  'html[data-agy-ambient="true"][data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"] [data-agy-scrolled="true"] .agy-gem-settings-search-wrap',
  'html[data-agy-ambient="true"][data-agy-bar-pos="bottom"] [data-testid="settings-sidebar"][data-agy-scrolled="true"] .agy-gem-settings-search-wrap',
  'html[data-agy-ambient="true"][data-agy-bar-pos="bottom"] .agy-gem-settings-shell .agy-gem-settings-header[data-agy-hdr-scrolled="1"]',
  'border-top: none !important;',
  'border-bottom: 1px solid var(--agy-amb-border-subtle) !important;',
  '--agy-amb-sticky-scrim',
  '--agy-amb-sticky-backdrop',
  '--agy-amb-border-subtle',
]) {
  assert.ok(ambientCss.includes(needle), 'ambient_theme/styles.js bottom parity missing: ' + needle);
}

console.log('BAR_POSITION_STATIC_CSS_OK');
`
	scriptPath := filepath.Join(t.TempDir(), "bar_position_css_check.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bar position static CSS check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "BAR_POSITION_STATIC_CSS_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

func TestBarPositionRuntimeInNode(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;

// ============================================================================
// 1. theme-bootstrap.js pre-paint hydration
// ============================================================================
const bootstrapSrc = fs.readFileSync(path.join(root, 'web/src/boot/theme-bootstrap.js'), 'utf8');

function runBootstrap(storedPos, initialAttr) {
  const attrs = new Map();
  if (initialAttr !== undefined) attrs.set('data-agy-bar-pos', initialAttr);
  const rootEl = {
    classList: { remove() {}, add() {} },
    style: {},
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); }
  };
  const win = {
    location: { search: '' },
    innerWidth: 390,
    localStorage: {
      getItem(k) { return k === 'paragrav.barPosition' ? storedPos : null; }
    },
    matchMedia: () => ({ matches: false })
  };
  const doc = { documentElement: rootEl };
  const ctx = vm.createContext({ window: win, document: doc, URLSearchParams, Boolean, String });
  vm.runInContext(bootstrapSrc, ctx);
  return { attrs, rootEl };
}

{
  const r1 = runBootstrap('bottom');
  assert.strictEqual(r1.attrs.get('data-agy-bar-pos'), 'bottom', 'bootstrap sets bottom attr');
}
{
  const r2 = runBootstrap('  BOTTOM  ');
  assert.strictEqual(r2.attrs.get('data-agy-bar-pos'), 'bottom', 'bootstrap normalizes case/whitespace');
}
{
  const r3 = runBootstrap('top');
  assert.strictEqual(r3.attrs.has('data-agy-bar-pos'), false, 'bootstrap leaves attr unset for top');
}
{
  const r4 = runBootstrap('invalid');
  assert.strictEqual(r4.attrs.has('data-agy-bar-pos'), false, 'bootstrap leaves attr unset for invalid');
}
{
  const r5 = runBootstrap(null);
  assert.strictEqual(r5.attrs.has('data-agy-bar-pos'), false, 'bootstrap leaves attr unset when absent');
}

// ============================================================================
// 2. gemini_ui bar position state manager + dom-hooks tagging
// ============================================================================
const gemDir = path.join(root, 'web/src/patches/gemini_ui');
function loadGeminiFragments(names) {
  return names.map(n => fs.readFileSync(path.join(gemDir, n), 'utf8')).join('\n');
}

function makeClassList() {
  const set = new Set();
  return {
    add(...cls) { for (const c of cls) if (c) set.add(c); },
    remove(...cls) { for (const c of cls) set.delete(c); },
    contains(c) { return set.has(c); },
    toArray() { return [...set]; }
  };
}

function makeStorage(initial) {
  const map = new Map(Object.entries(initial || {}));
  return {
    map,
    getItem(k) { return map.has(k) ? map.get(k) : null; },
    setItem(k, v) { map.set(k, String(v)); },
    removeItem(k) { map.delete(k); }
  };
}

function makeEventEmitters() {
  const listeners = Object.create(null);
  return {
    listeners,
    addEventListener(type, fn) {
      (listeners[type] = listeners[type] || []).push(fn);
    },
    dispatchEvent(ev) {
      const list = listeners[ev.type] || [];
      for (const fn of list.slice()) fn(ev);
      return true;
    }
  };
}

{
  const attrs = new Map();
  const seenEvents = [];
  const storage = makeStorage({ 'paragrav.barPosition': 'bottom' });
  const emitters = makeEventEmitters();
  const rootEl = {
    classList: makeClassList(),
    style: {},
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); }
  };
  const doc = {
    documentElement: rootEl,
    body: null,
    head: rootEl,
    querySelector() { return null; },
    querySelectorAll() { return []; },
    getElementById() { return null; },
    addEventListener() {}
  };
  const win = Object.assign({
    document: doc,
    localStorage: storage,
    innerWidth: 390,
    matchMedia: () => ({ matches: false }),
    getComputedStyle: () => ({}),
    requestAnimationFrame(cb) { cb(); return 1; },
    cancelAnimationFrame() {},
    CustomEvent: function (type, init) { return { type, detail: init && init.detail }; }
  }, emitters);

  const sandbox = {
    window: win,
    document: doc,
    setTimeout,
    clearTimeout,
    Promise,
    CustomEvent: win.CustomEvent,
    console
  };
  vm.createContext(sandbox);
  // Load config + bar position manager without running public-api install side-effects first
  const configSrc = fs.readFileSync(path.join(gemDir, 'config.js'), 'utf8');
  vm.runInContext(configSrc, sandbox);
  sandbox.initGeminiBarPosition(doc);

  assert.strictEqual(win.__AG_BAR_POSITION__, 'bottom', 'init reads bottom from storage');
  assert.strictEqual(rootEl.getAttribute('data-agy-bar-pos'), 'bottom', 'init applies bottom attr');
  assert.strictEqual(win.__agGetBarPosition(), 'bottom', 'getter returns bottom');
  assert.strictEqual(typeof win.__agSetBarPosition, 'function', 'setter exposed');

  // Changing to bottom dispatches event
  win.addEventListener('ag-bar-position-changed', (ev) => seenEvents.push(ev.detail));
  assert.strictEqual(win.__agSetBarPosition('invalid'), 'top', 'invalid normalized to top');
  assert.strictEqual(rootEl.getAttribute('data-agy-bar-pos'), null, 'top removes attr');
  assert.strictEqual(storage.getItem('paragrav.barPosition'), 'top', 'top persisted');
  assert.strictEqual(win.__AG_BAR_POSITION__, 'top', 'global updated to top');

  assert.strictEqual(win.__agSetBarPosition('BOTTOM'), 'bottom', 'BOTTOM normalized to bottom');
  assert.strictEqual(rootEl.getAttribute('data-agy-bar-pos'), 'bottom', 'bottom attr re-applied');
  assert.strictEqual(storage.getItem('paragrav.barPosition'), 'bottom', 'bottom persisted');
  assert.deepStrictEqual(JSON.parse(JSON.stringify(seenEvents)), [
    { position: 'top', previous: 'bottom' },
    { position: 'bottom', previous: 'top' }
  ], 'events emitted with position/previous');

  // Storage event updates without loop
  win.dispatchEvent({ type: 'storage', key: 'paragrav.barPosition', newValue: 'top' });
  assert.strictEqual(win.__agGetBarPosition(), 'top', 'storage event syncs to top');
  assert.strictEqual(rootEl.getAttribute('data-agy-bar-pos'), null, 'storage sync clears attr');
  assert.strictEqual(seenEvents.length, 3, 'storage sync dispatched event');
}

// Throwing localStorage must not break init or setter
{
  const attrs = new Map();
  const rootEl = {
    classList: makeClassList(),
    style: {},
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); }
  };
  const doc = { documentElement: rootEl, body: null, head: rootEl };
  const win = {
    document: doc,
    localStorage: {
      getItem() { throw new Error('blocked'); },
      setItem() { throw new Error('blocked'); }
    },
    __AG_BAR_POSITION__: 'bottom',
    addEventListener() {},
    dispatchEvent() { return true; }
  };
  const sandbox = { window: win, document: doc, console };
  vm.createContext(sandbox);
  const configSrc = fs.readFileSync(path.join(gemDir, 'config.js'), 'utf8');
  vm.runInContext(configSrc, sandbox);
  sandbox.initGeminiBarPosition(doc);
  assert.strictEqual(sandbox.getGeminiBarPosition(), 'bottom', 'falls back to __AG_BAR_POSITION__ when localStorage throws');
  assert.strictEqual(sandbox.setGeminiBarPosition('top'), 'top', 'setter works when localStorage throws');
  assert.strictEqual(rootEl.getAttribute('data-agy-bar-pos'), null, 'setter clears attr when localStorage throws');
}

// 2b. tagSettingsSearchWrapper inside syncSettingsLayoutState ignores ghost sidebars
{
  function makeNode(tag, attrs = {}) {
    const attrMap = new Map(Object.entries(attrs));
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      id: attrs.id || '',
      className: attrs.class || '',
      children: [],
      childNodes: [],
      parentElement: null,
      parentNode: null,
      isConnected: true,
      classList: makeClassList(),
      style: {},
      getAttribute(k) { return attrMap.has(k) ? attrMap.get(k) : null; },
      setAttribute(k, v) { attrMap.set(k, String(v)); },
      removeAttribute(k) { attrMap.delete(k); },
      hasAttribute(k) { return attrMap.has(k); },
      appendChild(ch) { ch.parentElement = el; ch.parentNode = el; el.children.push(ch); el.childNodes.push(ch); return ch; },
      insertBefore(ch, ref) {
        const idx = ref ? el.childNodes.indexOf(ref) : -1;
        if (idx === -1) { el.childNodes.push(ch); el.children.push(ch); }
        else { el.childNodes.splice(idx, 0, ch); el.children.push(ch); }
        ch.parentElement = el; ch.parentNode = el; return ch;
      },
      contains(node) { let c = node; while (c) { if (c === el) return true; c = c.parentElement; } return false; },
      closest(sel) {
        let c = el;
        while (c) {
          if (sel === '.sticky' && c.tagName === 'DIV' && c.classList.contains('sticky')) return c;
          if (sel.startsWith('.agy-gem-settings-ghost') && c.classList.contains(sel.slice(1))) return c;
          c = c.parentElement;
        }
        return null;
      },
      querySelector(sel) {
        for (const ch of el.children) {
          if (sel === '[data-testid="settings-sidebar"]' && ch.getAttribute('data-testid') === 'settings-sidebar') return ch;
          if (sel === '[data-testid="settings-search-input"]' && ch.getAttribute('data-testid') === 'settings-search-input') return ch;
          const f = ch.querySelector(sel);
          if (f) return f;
        }
        return null;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = (n) => {
          for (const ch of n.children) {
            if (sel === '[data-testid="settings-sidebar"]' && ch.getAttribute('data-testid') === 'settings-sidebar') out.push(ch);
            walk(ch);
          }
        };
        walk(el);
        return out;
      }
    };
    for (const c of String(attrs.class || '').split(/\s+/)) if (c) el.classList.add(c);
    return el;
  }

  const body = makeNode('body');
  // Live drawer sidebar
  const ghost = makeNode('div', { class: 'agy-gem-settings-ghost' });
  const ghostSidebar = makeNode('div', { 'data-testid': 'settings-sidebar' });
  const ghostWrap = makeNode('div');
  const ghostSticky = makeNode('div', { class: 'sticky top-0' });
  const ghostInput = makeNode('input', { 'data-testid': 'settings-search-input' });
  ghostSticky.appendChild(ghostInput);
  ghostWrap.appendChild(ghostSticky);
  ghostSidebar.appendChild(ghostWrap);
  ghost.appendChild(ghostSidebar);
  body.appendChild(ghost);

  const drawer = makeNode('div', { 'data-testid': 'settings-menu-drawer' });
  const sidebar = makeNode('div', { 'data-testid': 'settings-sidebar' });
  const scrollWrap = makeNode('div');
  const searchWrap = makeNode('div');
  const sticky = makeNode('div');
  const stickyEl = makeNode('div', { class: 'sticky top-0' });
  const input = makeNode('input', { 'data-testid': 'settings-search-input' });
  stickyEl.appendChild(input);
  sticky.appendChild(stickyEl);
  searchWrap.appendChild(sticky);
  scrollWrap.appendChild(searchWrap);
  sidebar.appendChild(scrollWrap);
  drawer.appendChild(sidebar);
  body.appendChild(drawer);

  const doc = {
    documentElement: makeNode('html'),
    body,
    querySelector(sel) {
      if (sel === '[data-testid="settings-main-scroller"]') return null;
      if (sel === '.settings-modal-container') return null;
      if (sel === '[data-testid="settings-menu-drawer"]:not(.agy-gem-settings-ghost)') return drawer;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === '[data-testid="settings-sidebar"]') return [sidebar, ghostSidebar];
      if (sel === '.agy-gem-settings-ghost') return [ghost];
      return [];
    },
    addEventListener() {}
  };
  const win = {
    document: doc,
    innerWidth: 390,
    localStorage: makeStorage(),
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    dispatchEvent() { return true; },
    requestAnimationFrame(cb) { cb(); return 1; }
  };
  const sandbox = { window: win, document: doc, setTimeout, clearTimeout, console };
  vm.createContext(sandbox);
  vm.runInContext(loadGeminiFragments(['config.js', 'dom-hooks.js']), sandbox);
  sandbox.initGeminiBarPosition(doc);
  sandbox.syncSettingsLayoutState(doc, { fastTransition: true });

  assert.strictEqual(stickyEl.classList.contains('agy-gem-settings-search-sticky'), true, 'live sticky search bar tagged');
  assert.strictEqual(sticky.classList.contains('agy-gem-settings-search-wrap'), true, 'search wrapper (stickyEl.parentElement) tagged');
  assert.strictEqual(searchWrap.classList.contains('agy-gem-settings-search-wrap'), false, 'grandparent not tagged');
  assert.strictEqual(ghostSticky.classList.contains('agy-gem-settings-search-sticky'), false, 'ghost sticky search bar NOT tagged');
  assert.strictEqual(ghostWrap.classList.contains('agy-gem-settings-search-wrap'), false, 'ghost search wrapper NOT tagged');
}

// ============================================================================
// 3. ambient_theme/settings-ui.js Settings -> Appearance Bar Position card
// ============================================================================
{
  function makeNode(tag, attrs = {}) {
    const attrMap = new Map(Object.entries(attrs));
    const listeners = Object.create(null);
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      id: attrs.id || '',
      className: attrs.class || '',
      textContent: '',
      innerHTML: '',
      type: '',
      value: '',
      children: [],
      childNodes: [],
      parentElement: null,
      parentNode: null,
      classList: makeClassList(),
      style: {},
      ownerDocument: null,
      get firstChild() { return el.childNodes[0] || null; },
      get nextSibling() {
        if (!el.parentNode) return null;
        const idx = el.parentNode.childNodes.indexOf(el);
        return idx >= 0 && idx + 1 < el.parentNode.childNodes.length ? el.parentNode.childNodes[idx + 1] : null;
      },
      getAttribute(k) { return attrMap.has(k) ? attrMap.get(k) : null; },
      setAttribute(k, v) {
        attrMap.set(k, String(v));
        if (k === 'id') el.id = String(v);
      },
      removeAttribute(k) { attrMap.delete(k); },
      appendChild(ch) {
        if (ch.parentNode) ch.parentNode.removeChild(ch);
        ch.parentElement = el; ch.parentNode = el;
        el.children.push(ch); el.childNodes.push(ch);
        return ch;
      },
      insertBefore(ch, ref) {
        if (ch.parentNode) ch.parentNode.removeChild(ch);
        ch.parentElement = el; ch.parentNode = el;
        const idx = ref ? el.childNodes.indexOf(ref) : -1;
        if (idx === -1) { el.childNodes.push(ch); el.children.push(ch); }
        else { el.childNodes.splice(idx, 0, ch); el.children.push(ch); }
        return ch;
      },
      removeChild(ch) {
        const i = el.children.indexOf(ch);
        if (i >= 0) el.children.splice(i, 1);
        const ni = el.childNodes.indexOf(ch);
        if (ni >= 0) el.childNodes.splice(ni, 1);
        ch.parentElement = null; ch.parentNode = null;
        return ch;
      },
      contains(node) { let c = node; while (c) { if (c === el) return true; c = c.parentElement; } return false; },
      addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
      click() { for (const fn of (listeners.click || []).slice()) fn({ target: el }); },
      _matches(sel) {
        if (sel.startsWith('#')) return el.id === sel.slice(1);
        const attrRe = /^\[([^=\]]+)(?:="([^"]*)")?\]$/;
        const m = sel.match(attrRe);
        if (m) {
          const v = el.getAttribute(m[1]);
          return m[2] !== undefined ? v === m[2] : v !== null;
        }
        if (sel.startsWith('.')) return el.className.split(/\s+/).includes(sel.slice(1));
        return el.tagName.toLowerCase() === sel.toLowerCase();
      },
      querySelector(sel) {
        for (const ch of el.children) {
          if (sel.split(',').some(s => ch._matches(s.trim()))) return ch;
          const f = ch.querySelector(sel);
          if (f) return f;
        }
        return null;
      },
      querySelectorAll(sel) {
        const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
        const out = [];
        const walk = (n) => {
          for (const ch of n.children) {
            if (parts.some(p => ch._matches(p))) out.push(ch);
            walk(ch);
          }
        };
        walk(el);
        return out;
      }
    };
    for (const c of String(attrs.class || '').split(/\s+/)) if (c) el.classList.add(c);
    return el;
  }

  const doc = {
    documentElement: makeNode('html'),
    body: null,
    head: null,
    lang: 'en',
    get activeElement() { return null; },
    createElement(tag) {
      const n = makeNode(tag);
      n.ownerDocument = doc;
      return n;
    },
    getElementById(id) { return doc.documentElement.querySelector('#' + id); },
    querySelector(sel) { return doc.documentElement.querySelector(sel); },
    querySelectorAll(sel) { return doc.documentElement.querySelectorAll(sel); }
  };
  doc.head = makeNode('head');
  doc.body = makeNode('body');
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);

  // Build Settings -> Appearance scroller with #theme anchor
  const scroller = makeNode('div', { 'data-testid': 'settings-main-scroller' });
  const maxW = makeNode('div', { class: 'max-w-2xl' });
  const themeSec = makeNode('section', { id: 'theme' });
  maxW.appendChild(themeSec);
  scroller.appendChild(maxW);
  doc.body.appendChild(scroller);

  const storage = makeStorage();
  const win = Object.assign({
    document: doc,
    localStorage: storage,
    innerWidth: 390,
    matchMedia: () => ({ matches: false }),
    getComputedStyle: () => ({}),
    requestAnimationFrame(cb) { cb(); return 1; },
    setTimeout,
    clearTimeout,
    CustomEvent: function (type, init) { return { type, detail: init && init.detail }; }
  }, makeEventEmitters());

  const sandbox = {
    window: win,
    document: doc,
    navigator: { language: 'en' },
    localStorage: storage,
    setTimeout,
    clearTimeout,
    Date,
    Math,
    Boolean,
    String,
    Number,
    Array,
    Object,
    JSON,
    RegExp,
    CustomEvent: win.CustomEvent,
    console
  };
  vm.createContext(sandbox);
  const ambDir = path.join(root, 'web/src/patches/ambient_theme');
  const ambCode = ['config.js', 'ai-activity.js', 'settings-ui.js']
    .map(f => fs.readFileSync(path.join(ambDir, f), 'utf8'))
    .join('\n');
  vm.runInContext(ambCode, sandbox);
  sandbox.ambientGetState = function () {
    return Object.assign({}, sandbox.AMBIENT_DEFAULT_STATE);
  };

  // Mount settings card
  const mounted = sandbox.ambientMountSettingsCard(doc);
  assert.ok(mounted, 'Ambient settings card mounted');
  const barPosCard = doc.getElementById('agy-bar-pos-settings-section');
  assert.ok(barPosCard, 'bar position settings section mounted inside #theme parent');
  assert.strictEqual(barPosCard.parentElement, maxW, 'bar position card mounted in same container');
  assert.strictEqual(doc.getElementById('agy-perf-settings-section').nextSibling, barPosCard,
    'bar position card inserted right after Performance & Motion section');

  const btnTop = barPosCard.querySelector('[data-testid="bar-position-top"]');
  const btnBottom = barPosCard.querySelector('[data-testid="bar-position-bottom"]');
  assert.ok(btnTop && btnBottom, 'Top and Bottom buttons rendered');
  assert.strictEqual(btnTop.getAttribute('aria-pressed'), 'true', 'Top active by default');
  assert.strictEqual(btnBottom.getAttribute('aria-pressed'), 'false', 'Bottom inactive by default');

  // Click Bottom
  btnBottom.click();
  assert.strictEqual(btnBottom.getAttribute('aria-pressed'), 'true', 'Bottom active after click');
  assert.strictEqual(btnTop.getAttribute('aria-pressed'), 'false', 'Top inactive after click');
  assert.strictEqual(storage.getItem('paragrav.barPosition'), 'bottom', 'Bottom persisted to localStorage');
  assert.strictEqual(doc.documentElement.getAttribute('data-agy-bar-pos'), 'bottom', 'html attr set to bottom');

  // Click Top
  btnTop.click();
  assert.strictEqual(btnTop.getAttribute('aria-pressed'), 'true', 'Top active after click');
  assert.strictEqual(btnBottom.getAttribute('aria-pressed'), 'false', 'Bottom inactive after click');
  assert.strictEqual(storage.getItem('paragrav.barPosition'), 'top', 'Top persisted to localStorage');
  assert.strictEqual(doc.documentElement.getAttribute('data-agy-bar-pos'), null, 'html attr cleared for top');

  // Leave Appearance screen -> card cleanup
  scroller.removeChild(maxW);
  sandbox.ambientMountSettingsCard(doc);
  assert.strictEqual(doc.getElementById('agy-bar-pos-settings-section'), null, 'bar position card cleaned up when leaving Appearance');
  assert.strictEqual(doc.getElementById('agy-perf-settings-section'), null, 'perf card cleaned up when leaving Appearance');
}

// ============================================================================
// 4. dom-hooks.js ensureHybridTopTitle & data-agy-drawer-remote runtime check
// ============================================================================
{
  function makeNode(tag, attrs = {}) {
    const attrMap = new Map(Object.entries(attrs));
    const listeners = Object.create(null);
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      id: attrs.id || '',
      className: attrs.class || '',
      textContent: '',
      innerHTML: '',
      children: [],
      childNodes: [],
      parentElement: null,
      parentNode: null,
      classList: makeClassList(),
      style: {},
      ownerDocument: null,
      get firstChild() { return el.childNodes[0] || null; },
      get nextElementSibling() {
        if (!el.parentElement) return null;
        const idx = el.parentElement.children.indexOf(el);
        return idx >= 0 ? (el.parentElement.children[idx + 1] || null) : null;
      },
      getAttribute(k) { return attrMap.has(k) ? attrMap.get(k) : null; },
      setAttribute(k, v) { attrMap.set(k, String(v)); if (k === 'id') el.id = String(v); },
      removeAttribute(k) { attrMap.delete(k); },
      appendChild(ch) { ch.parentElement = el; ch.parentNode = el; el.children.push(ch); el.childNodes.push(ch); return ch; },
      insertBefore(ch, ref) {
        const idx = ref ? el.childNodes.indexOf(ref) : -1;
        if (idx === -1) { el.childNodes.push(ch); el.children.push(ch); }
        else { el.childNodes.splice(idx, 0, ch); el.children.push(ch); }
        ch.parentElement = el; ch.parentNode = el; return ch;
      },
      removeChild(ch) {
        const i = el.children.indexOf(ch);
        if (i >= 0) el.children.splice(i, 1);
        const ni = el.childNodes.indexOf(ch);
        if (ni >= 0) el.childNodes.splice(ni, 1);
        ch.parentElement = null; ch.parentNode = null; return ch;
      },
      _matches(sel) {
        if (sel === '[data-main-content-header]') return el.getAttribute('data-main-content-header') !== null;
        if (sel.startsWith('#')) return el.id === sel.slice(1);
        const am = sel.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
        if (am) { const v = el.getAttribute(am[1]); return am[2] !== undefined ? v === am[2] : v !== null; }
        if (sel.startsWith('.')) return el.className.split(/\s+/).includes(sel.slice(1));
        return el.tagName.toLowerCase() === sel.toLowerCase();
      },
      querySelectorAll(sel) {
        const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
        const out = [];
        const matchDesc = (node, selector) => {
          const segs = selector.replace(/\s*>\s*/g, ' ').trim().split(/\s+/);
          if (segs.length === 1) return node._matches(segs[0]);
          if (!node._matches(segs[segs.length - 1])) return false;
          let cur = node.parentElement;
          for (let i = segs.length - 2; i >= 0; i--) {
            while (cur && !cur._matches(segs[i])) cur = cur.parentElement;
            if (!cur) return false;
            cur = cur.parentElement;
          }
          return true;
        };
        const walk = (n) => {
          for (const ch of n.children) {
            if (parts.some(p => matchDesc(ch, p))) out.push(ch);
            walk(ch);
          }
        };
        walk(el);
        return out;
      },
      querySelector(sel) { return el.querySelectorAll(sel)[0] || null; },
      closest(sel) {
        let c = el;
        while (c) { if (sel.split(',').some(s => c._matches(s.trim()))) return c; c = c.parentElement; }
        return null;
      },
      addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
      click() { for (const fn of (listeners.click || []).slice()) fn({ target: el }); }
    };
    for (const c of String(attrs.class || '').split(/\s+/)) if (c) el.classList.add(c);
    return el;
  }

  const doc = {
    documentElement: makeNode('html', { 'data-agy-bar-pos': 'bottom' }),
    body: makeNode('body', { class: 'agy-gem-home-active' }),
    createElement(tag) { return makeNode(tag); },
    getElementById(id) { return doc.documentElement.querySelector('#' + id) || doc.body.querySelector('#' + id); },
    querySelector(sel) { return doc.body.querySelector(sel); },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel); }
  };
  const sheet = makeNode('div', { class: 'agy-sheet agy-gem-home-active' });
  const bar = makeNode('div', { 'data-main-content-header': '' });
  const nav = makeNode('nav');
  const ol = makeNode('ol');
  const li1 = makeNode('li');
  const seg1 = makeNode('span', { 'data-testid': 'breadcrumb-segment' }); seg1.textContent = 'Paragrav';
  const li2 = makeNode('li');
  const seg2 = makeNode('span', { 'data-testid': 'breadcrumb-segment' }); seg2.textContent = 'Desktop Mode Error';
  li1.appendChild(seg1); li2.appendChild(seg2); ol.appendChild(li1); ol.appendChild(li2); nav.appendChild(ol); bar.appendChild(nav); sheet.appendChild(bar);
  doc.body.appendChild(sheet);

  const win = {
    document: doc,
    innerWidth: 390,
    localStorage: makeStorage({ 'paragrav.barPosition': 'bottom' }),
    matchMedia: () => ({ matches: false }),
    getComputedStyle: () => ({}),
    requestAnimationFrame(cb) { cb(); return 1; },
    addEventListener() {},
    dispatchEvent() { return true; }
  };
  const sandbox = { window: win, document: doc, setTimeout, clearTimeout, console };
  vm.createContext(sandbox);
  vm.runInContext(loadGeminiFragments(['config.js', 'tokens.js', 'dom-hooks.js']), sandbox);
  sandbox.initGeminiBarPosition(doc);

  // Home active -> hidden
  sandbox.ensureHybridTopTitle(doc);
  assert.strictEqual(sheet.getAttribute('data-agy-hybrid-title'), null, 'Home active hides hybrid top title');

  // Active Chat -> visible with project + title
  doc.body.classList.remove('agy-gem-home-active');
  sheet.classList.remove('agy-gem-home-active');
  assert.strictEqual(sandbox.ensureHybridTopTitle(doc), true, 'Active chat renders top title mirror');
  assert.strictEqual(sheet.getAttribute('data-agy-hybrid-title'), '1', 'sheet tagged data-agy-hybrid-title=1');
  const mirror = doc.getElementById('agy-gem-hybrid-top-title');
  assert.ok(mirror, 'mirror element created');
  assert.strictEqual(mirror.querySelector('.agy-gem-ht-project').textContent, 'Paragrav');
  assert.strictEqual(mirror.querySelector('.agy-gem-ht-title').textContent, 'Desktop Mode Error');
  assert.notStrictEqual(mirror.style.display, 'none');

  // Interactive instance-selector-trigger inside header -> bail out
  const sw = makeNode('button', { 'data-testid': 'instance-selector-trigger' });
  bar.appendChild(sw);
  assert.strictEqual(sandbox.ensureHybridTopTitle(doc), false, 'Skips interactive instance switcher');
  assert.strictEqual(sheet.getAttribute('data-agy-hybrid-title'), null, 'clears attr on switcher');
  assert.strictEqual(mirror.style.display, 'none', 'hides mirror on switcher');
  bar.removeChild(sw);

  // Switch back to Top -> clears
  sandbox.ensureHybridTopTitle(doc);
  assert.strictEqual(sheet.getAttribute('data-agy-hybrid-title'), '1');
  sandbox.setGeminiBarPosition('top');
  assert.strictEqual(sandbox.ensureHybridTopTitle(doc), false, 'Top mode hides mirror');
  assert.strictEqual(sheet.getAttribute('data-agy-hybrid-title'), null);

  // syncDrawerHeader sets/clears data-agy-drawer-remote without reparenting
  const dnav = makeNode('div', { role: 'navigation' });
  const hrow = makeNode('div');
  const closeBtn = makeNode('button', { 'aria-label': 'Close' });
  hrow.appendChild(closeBtn); dnav.appendChild(hrow);
  const origQS = doc.querySelector;
  doc.querySelector = function (sel) {
    if (sel === '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [role="navigation"] > div:first-child > div') {
      return hrow;
    }
    return origQS.call(this, sel);
  };
  sandbox.syncDrawerHeader(doc);
  assert.strictEqual(hrow.getAttribute('data-agy-drawer-remote'), null, 'local mode clears data-agy-drawer-remote');
  assert.strictEqual(closeBtn.parentElement, hrow, 'close button stays direct child of row');
  const swTrig = makeNode('button', { 'data-testid': 'instance-selector-trigger', 'data-agy-instance-name': 'Laptop' });
  dnav.appendChild(swTrig);
  sandbox.syncDrawerHeader(doc);
  assert.strictEqual(hrow.getAttribute('data-agy-drawer-remote'), '1', 'remote mode sets data-agy-drawer-remote=1');
  dnav.removeChild(swTrig);
  sandbox.syncDrawerHeader(doc);
  assert.strictEqual(hrow.getAttribute('data-agy-drawer-remote'), null, 'remote attr cleared when returning to local');
  doc.querySelector = origQS;
}

console.log('BAR_POSITION_RUNTIME_OK');
`
	scriptPath := filepath.Join(t.TempDir(), "bar_position_runtime_check.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bar position runtime test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "BAR_POSITION_RUNTIME_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

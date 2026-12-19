package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsDrawerGhostCssInvariants(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const drawerSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/drawer.js'), 'utf8');
const domHooksSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/dom-hooks.js'), 'utf8');
const touchSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/touch-gestures.js'), 'utf8');

const ctx = {};
vm.runInNewContext(drawerSrc, ctx);
const css = ctx.getGeminiDrawerCss();
assert.ok(typeof css === 'string' && css.length > 5000, 'drawer CSS rendered');

// Repo-wide invariant: zero :has() selectors
assert.strictEqual(css.indexOf(':has('), -1, 'drawer.js CSS must contain zero :has() selectors');
assert.strictEqual(touchSrc.indexOf(':has('), -1, 'touch-gestures.js must contain zero :has() selectors');

// Balanced CSS braces
let depth = 0;
for (let i = 0; i < css.length; i++) {
  if (css[i] === '{') depth++;
  else if (css[i] === '}') depth--;
  assert.ok(depth >= 0, 'negative CSS brace depth at offset ' + i);
}
assert.strictEqual(depth, 0, 'drawer.js CSS braces must be balanced');

// Ghost CSS invariants after stripping data-testid="settings-menu-drawer" from ghost clone
assert.ok(css.includes('html:not([data-agy-ambient="true"]) .agy-gem-settings-ghost > div'),
  'ghost inner wrapper stays transparent under Ambient theme without relying on leaked settings-menu-drawer testid');
assert.ok(css.includes('.agy-gem-settings-ghost') && css.includes('agyGemPushDrawerHide'),
  'ghost retains agyGemPushDrawerHide parallax exit animation');
assert.ok(css.includes('border-radius: 0 !important;'),
  'ghost pins zero border-radius explicitly');

// Source guards in dom-hooks.js
assert.ok(domHooksSrc.includes("clone.removeAttribute('data-testid')"),
  'prepareSettingsDrawerGhost must strip data-testid from ghost clone');
assert.ok(domHooksSrc.includes("clone.removeAttribute('data-agy-drawer-reveal')"),
  'prepareSettingsDrawerGhost must strip data-agy-drawer-reveal from ghost clone');
assert.ok(domHooksSrc.includes("clone.removeAttribute('data-agy-drawer-settled')"),
  'prepareSettingsDrawerGhost must strip data-agy-drawer-settled from ghost clone');

console.log('SETTINGS_DRAWER_GHOST_CSS_OK');
`

	scriptPath := filepath.Join(t.TempDir(), "settings_css_check.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("settings drawer ghost CSS check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "SETTINGS_DRAWER_GHOST_CSS_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

func TestSettingsMenuSwitchSingleSlideInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const configSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/config.js'), 'utf8');
const domHooksSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/dom-hooks.js'), 'utf8');
const domSchedSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/dom-scheduler.js'), 'utf8');
const touchSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/touch-gestures.js'), 'utf8');

function splitTopLevelSelectors(sel) {
  const out = [];
  let cur = '';
  let depth = 0;
  for (let i = 0; i < sel.length; i++) {
    const ch = sel[i];
    if (ch === '(' || ch === '[') depth++;
    else if (ch === ')' || ch === ']') depth--;
    if (ch === ',' && depth === 0) {
      if (cur.trim()) out.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  if (cur.trim()) out.push(cur.trim());
  return out;
}

function matchAtom(el, sel) {
  let s = sel.trim();
  if (!s) return false;
  const notRe = /:not\(([^)]+)\)/g;
  let m;
  while ((m = notRe.exec(s)) !== null) {
    if (matchAtom(el, m[1])) return false;
  }
  s = s.replace(/:not\([^)]+\)/g, '');
  const attrRe = /\[([^\]=^$*]+)(?:(\^?=)"([^"]*)")?\]/g;
  while ((m = attrRe.exec(s)) !== null) {
    const k = m[1];
    const op = m[2];
    const val = m[3];
    const actual = el.getAttribute(k);
    if (!op) {
      if (actual === null) return false;
    } else if (op === '=') {
      if (actual !== val) return false;
    } else if (op === '^=') {
      if (!actual || !actual.startsWith(val)) return false;
    }
  }
  s = s.replace(attrRe, '');
  const idRe = /#([A-Za-z0-9_-]+)/g;
  while ((m = idRe.exec(s)) !== null) {
    if (el.id !== m[1]) return false;
  }
  s = s.replace(idRe, '');
  const clsRe = /\.([A-Za-z0-9_-]+)/g;
  while ((m = clsRe.exec(s)) !== null) {
    if (!el.classList.contains(m[1])) return false;
  }
  s = s.replace(clsRe, '');
  if (s && s !== '*') {
    if (el.tagName.toLowerCase() !== s.toLowerCase()) return false;
  }
  return true;
}

function matchCompound(el, sel) {
  const tokens = sel.trim().split(/\s+/);
  let idx = tokens.length - 1;
  if (!matchAtom(el, tokens[idx])) return false;
  idx--;
  let cur = el;
  while (idx >= 0) {
    if (tokens[idx] === '>') {
      idx--;
      cur = cur.parentElement;
      if (!cur || !matchAtom(cur, tokens[idx])) return false;
      idx--;
    } else {
      let matched = false;
      let anc = cur.parentElement;
      while (anc) {
        if (matchAtom(anc, tokens[idx])) {
          cur = anc;
          matched = true;
          break;
        }
        anc = anc.parentElement;
      }
      if (!matched) return false;
      idx--;
    }
  }
  return true;
}

class MockEl {
  constructor(tag, doc) {
    this.tagName = tag.toUpperCase();
    this.nodeType = 1;
    this.ownerDocument = doc;
    this.children = [];
    this.parentNode = null;
    this.parentElement = null;
    this.attrs = {};
    this.style = {};
    this.listeners = {};
    this.scrollTop = 0;
    this._classSet = new Set();
    this._className = '';
    this._onClassMutate = null;
    const self = this;
    this.classList = {
      add(...cs) {
        for (const c of cs) {
          if (!c) continue;
          const had = self._classSet.has(c);
          self._classSet.add(c);
          self._syncClass();
          if (!had && self._onClassMutate) self._onClassMutate('add', c);
        }
      },
      remove(...cs) {
        for (const c of cs) {
          if (!c) continue;
          const had = self._classSet.has(c);
          self._classSet.delete(c);
          self._syncClass();
          if (had && self._onClassMutate) self._onClassMutate('remove', c);
        }
      },
      contains(c) { return self._classSet.has(c); }
    };
  }
  _syncClass() { this._className = Array.from(this._classSet).join(' '); }
  get className() { return this._className; }
  set className(v) {
    this._classSet.clear();
    for (const tok of String(v || '').split(/\s+/)) if (tok) this._classSet.add(tok);
    this._syncClass();
  }
  get isConnected() {
    let cur = this;
    while (cur) {
      if (cur === this.ownerDocument.body || cur === this.ownerDocument.documentElement) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  get id() { return this.attrs.id || ''; }
  set id(v) { this.attrs.id = String(v); }
  get childElementCount() { return this.children.length; }
  get firstChild() { return this.children[0] || null; }
  get previousElementSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i > 0 ? this.parentNode.children[i - 1] : null;
  }
  get nextElementSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i >= 0 && i + 1 < this.parentNode.children.length ? this.parentNode.children[i + 1] : null;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'class') this.className = v; }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
  removeAttribute(k) { delete this.attrs[k]; }
  appendChild(c) {
    if (c.parentNode) c.parentNode.removeChild(c);
    this.children.push(c);
    c.parentNode = this;
    c.parentElement = this;
    return c;
  }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.removeChild(c);
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx === -1) this.children.push(c);
    else this.children.splice(idx, 0, c);
    c.parentNode = this;
    c.parentElement = this;
    return c;
  }
  removeChild(c) {
    const i = this.children.indexOf(c);
    if (i !== -1) { this.children.splice(i, 1); c.parentNode = null; c.parentElement = null; }
    return c;
  }
  contains(node) {
    let cur = node;
    while (cur) { if (cur === this) return true; cur = cur.parentNode; }
    return false;
  }
  cloneNode(deep) {
    const c = new MockEl(this.tagName, this.ownerDocument);
    c.attrs = { ...this.attrs };
    c.className = this.className;
    c.style = { ...this.style };
    if (deep) for (const ch of this.children) c.appendChild(ch.cloneNode(true));
    return c;
  }
  matches(sel) {
    for (const part of splitTopLevelSelectors(sel)) {
      if (matchCompound(this, part)) return true;
    }
    return false;
  }
  closest(sel) {
    let cur = this;
    while (cur && cur.nodeType === 1) {
      if (cur.matches(sel)) return cur;
      cur = cur.parentElement;
    }
    return null;
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = (n) => {
      for (const ch of n.children) {
        if (ch.matches(sel)) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  addEventListener(type, fn, opts) {
    const cap = typeof opts === 'boolean' ? opts : Boolean(opts && opts.capture);
    const key = type + (cap ? ':cap' : ':bub');
    (this.listeners[key] = this.listeners[key] || []).push(fn);
  }
  removeEventListener(type, fn, opts) {
    const cap = typeof opts === 'boolean' ? opts : Boolean(opts && opts.capture);
    const key = type + (cap ? ':cap' : ':bub');
    if (this.listeners[key]) this.listeners[key] = this.listeners[key].filter(x => x !== fn);
  }
  dispatchEvent(ev) {
    ev.target = ev.target || this;
    for (const fn of (this.listeners[ev.type + ':bub'] || []).slice()) fn(ev);
  }
  getBoundingClientRect() { return { left: 0, top: 0, width: 390, height: 844, right: 390, bottom: 844 }; }
}

function createHarness() {
  const doc = {
    readyState: 'complete',
    visibilityState: 'visible',
    listeners: {},
    addEventListener(type, fn, opts) {
      const cap = typeof opts === 'boolean' ? opts : Boolean(opts && opts.capture);
      const key = type + (cap ? ':cap' : ':bub');
      (this.listeners[key] = this.listeners[key] || []).push(fn);
    },
    removeEventListener(type, fn, opts) {
      const cap = typeof opts === 'boolean' ? opts : Boolean(opts && opts.capture);
      const key = type + (cap ? ':cap' : ':bub');
      if (this.listeners[key]) this.listeners[key] = this.listeners[key].filter(x => x !== fn);
    },
    createElement(tag) { return new MockEl(tag, this); },
    getElementById(id) { return this.documentElement.querySelector('[id="' + id + '"]'); },
    querySelector(s) { return this.documentElement.querySelector(s); },
    querySelectorAll(s) { return this.documentElement.querySelectorAll(s); }
  };
  doc.documentElement = new MockEl('html', doc);
  doc.head = new MockEl('head', doc);
  doc.body = new MockEl('body', doc);
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);

  const modal = doc.createElement('div');
  modal.className = 'settings-modal-container';
  const modalCloseBtn = doc.createElement('button');
  modalCloseBtn.setAttribute('aria-label', 'Close');
  const shellWrap = doc.createElement('div');
  const shell = doc.createElement('div');
  shell.className = 'relative w-full h-full flex flex-col overflow-hidden';
  const header = doc.createElement('div');
  header.className = 'h-12 w-full bg-background';
  const menuBtn = doc.createElement('button');
  menuBtn.setAttribute('data-testid', 'open-settings-menu-btn');
  const pane = doc.createElement('div');
  pane.className = 'flex-1 min-h-0 w-full relative';
  const scroller = doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  pane.appendChild(scroller);
  shell.appendChild(header);
  shell.appendChild(menuBtn);
  shell.appendChild(pane);
  shellWrap.appendChild(shell);
  modal.appendChild(modalCloseBtn);
  modal.appendChild(shellWrap);
  doc.body.appendChild(modal);

  let activeBackdrop = null;
  let activeDrawer = null;

  function mountDrawer(settled) {
    if (activeDrawer && activeDrawer.isConnected) return activeDrawer;
    activeBackdrop = doc.createElement('div');
    activeBackdrop.setAttribute('data-testid', 'settings-menu-backdrop');
    activeBackdrop.className = 'absolute inset-0 bg-black/45 z-40';

    activeDrawer = doc.createElement('div');
    activeDrawer.setAttribute('data-testid', 'settings-menu-drawer');
    activeDrawer.className = 'surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50';
    if (settled) activeDrawer.setAttribute('data-agy-drawer-settled', '1');

    const topBar = doc.createElement('div');
    const closeBtn = doc.createElement('button');
    closeBtn.setAttribute('aria-label', 'Close');
    closeBtn.setAttribute('data-close-drawer', '1');
    topBar.appendChild(closeBtn);
    activeDrawer.appendChild(topBar);

    const sidebarWrap = doc.createElement('div');
    const sidebar = doc.createElement('div');
    sidebar.setAttribute('data-testid', 'settings-sidebar');
    const scrollBody = doc.createElement('div');
    scrollBody.scrollTop = 42;
    const navGeneral = doc.createElement('button');
    navGeneral.setAttribute('data-testid', 'settings-nav-item-General');
    const navAppearance = doc.createElement('button');
    navAppearance.setAttribute('data-testid', 'settings-nav-item-Appearance');
    navAppearance.className = 'bg-sidebar-secondary';
    scrollBody.appendChild(navGeneral);
    scrollBody.appendChild(navAppearance);
    sidebar.appendChild(scrollBody);
    sidebarWrap.appendChild(sidebar);
    activeDrawer.appendChild(sidebarWrap);

    shell.insertBefore(activeBackdrop, pane);
    shell.insertBefore(activeDrawer, pane);
    return activeDrawer;
  }

  function unmountDrawer() {
    if (activeBackdrop && activeBackdrop.parentNode) activeBackdrop.parentNode.removeChild(activeBackdrop);
    if (activeDrawer && activeDrawer.parentNode) activeDrawer.parentNode.removeChild(activeDrawer);
    activeBackdrop = null;
    activeDrawer = null;
  }

  let moCallback = null;
  class FakeMutationObserver {
    constructor(cb) { moCallback = cb; }
    observe() {}
    disconnect() {}
  }

  const sandbox = {
    window: {
      innerWidth: 390,
      innerHeight: 844,
      matchMedia: () => ({ matches: false }),
      getComputedStyle: () => ({ pointerEvents: 'auto', overflowX: 'visible', overflowY: 'visible', touchAction: 'auto' }),
      addEventListener: () => {},
      removeEventListener: () => {},
      setTimeout,
      clearTimeout,
      MutationObserver: FakeMutationObserver
    },
    document: doc,
    MutationObserver: FakeMutationObserver,
    console, setTimeout, clearTimeout, Date, Promise
  };
  sandbox.window.window = sandbox.window;
  sandbox.window.document = doc;

  vm.runInNewContext(
    domSchedSrc + '\ninstallDomScheduler(window, document);\n' +
    configSrc + '\n' +
    domHooksSrc + '\ninstallGeminiDomHooks(document);\n' +
    touchSrc + '\ninstallTouchGestures(window, document);\n',
    sandbox
  );

  function dispatchDocClick(target, reactAction) {
    for (const fn of (doc.listeners['click:cap'] || []).slice()) fn({ target });
    if (typeof reactAction === 'function') reactAction();
    for (const fn of (doc.listeners['click:bub'] || []).slice()) fn({ target });
  }

  function notifyDrawerMutation(removedNodes, addedNodes) {
    if (!moCallback) return;
    moCallback([{
      type: 'childList',
      target: shell,
      addedNodes: addedNodes || [],
      removedNodes: removedNodes || []
    }]);
  }

  const openEvents = [];
  shell._onClassMutate = (op, cls) => {
    if (cls === 'agy-gem-settings-drawer-open') {
      openEvents.push(op);
    }
  };

  return {
    doc, sandbox, modal, shell, pane, menuBtn,
    mountDrawer, unmountDrawer, dispatchDocClick, notifyDrawerMutation,
    openEvents,
    getDrawer: () => activeDrawer,
    getBackdrop: () => activeBackdrop
  };
}

const wait = (ms) => new Promise(r => setTimeout(r, ms));

(async () => {
  // === Scenario 1: Primary Bug #3 — Async menu switch + 16ms verifySettingsClose + mid-slide fast-path ===
  {
    const h = createHarness();
    const dr = h.mountDrawer(true);
    h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc);
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), true, 'drawer starts open');
    h.openEvents.length = 0;

    const navGeneral = dr.querySelector('[data-testid="settings-nav-item-General"]');
    assert.ok(navGeneral, 'navGeneral button exists');
    h.dispatchDocClick(navGeneral, null); // Async TanStack router navigation (not yet unmounted!)

    await wait(5);
    const removedDr = h.getDrawer();
    const removedBd = h.getBackdrop();
    h.unmountDrawer();
    h.notifyDrawerMutation([removedBd, removedDr], []);

    // Immediately after unmount: ghost is mounted and open class removed once
    const ghosts = h.shell.querySelectorAll('.agy-gem-settings-ghost');
    assert.strictEqual(ghosts.length, 1, 'exactly 1 close ghost mounted');
    const ghost = ghosts[0];
    assert.strictEqual(ghost.getAttribute('data-testid'), null, 'ghost MUST NOT carry data-testid="settings-menu-drawer"');
    assert.strictEqual(ghost.getAttribute('data-agy-drawer-settled'), null, 'ghost MUST NOT carry data-agy-drawer-settled');
    assert.strictEqual(ghost.getAttribute('data-agy-drawer-reveal'), null, 'ghost MUST NOT carry data-agy-drawer-reveal');
    assert.strictEqual(ghost.getAttribute('aria-hidden'), 'true', 'ghost marked aria-hidden');
    assert.strictEqual(ghost.getAttribute('data-agy-gemini'), '1', 'ghost marked as own injected node');
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), false, 'shell open removed on close');
    assert.strictEqual(h.doc.body.classList.contains('agy-gem-settings-drawer-open'), false, 'body open removed on close');
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-closing'), true, 'shell closing active');

    // Past 16ms verifySettingsClose + simulated mid-slide React DOM mutations + syncNow calls
    await wait(25);
    h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc, { fastTransition: true });
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), false, 't=30ms: MUST NOT re-add open');
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 1, 't=30ms: ghost stays intact');

    await wait(70);
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), false, 't=95ms: MUST NOT re-add open');
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 1, 't=95ms: ghost stays intact');

    // Simulate pane transitionend firing BEFORE the 260ms ghost timer + immediate syncNow
    await wait(60);
    h.pane.dispatchEvent({ type: 'transitionend', target: h.pane, propertyName: 'transform' });
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), false, 't=155ms (post-transitionend while ghost alive): MUST NOT re-add open!');
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 1, 't=155ms: ghost still alive until 260ms cleanup');

    // After 260ms ghost timer expires, ghost & closing class clean up with zero extra slide
    await wait(160);
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 0, 'ghost cleaned up after 260ms');
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-closing'), false, 'closing class cleaned up');
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-animating'), false, 'animating class cleaned up');
    assert.deepStrictEqual(h.openEvents, ['remove'], 'EXACTLY ONE slide close transition (no remove->add->remove double-slide!)');
  }

  // === Scenario 2: Synchronous close (X button / backdrop) + immediate MutationObserver ===
  {
    const h = createHarness();
    const dr = h.mountDrawer(true);
    h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc);
    h.openEvents.length = 0;

    const closeBtn = dr.querySelector('button[data-close-drawer="1"]');
    assert.ok(closeBtn, 'drawer close button exists');
    const removedDr = h.getDrawer();
    const removedBd = h.getBackdrop();
    h.dispatchDocClick(closeBtn, () => {
      h.unmountDrawer();
    });
    // Both Promise microtask AND immediate MutationObserver fast-path fire on same turn
    await Promise.resolve();
    h.notifyDrawerMutation([removedBd, removedDr], []);
    await wait(30);

    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), false, 'sync close keeps open=false');
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 1, 'sync close preserves ghost');
    await wait(280);
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 0, 'sync close cleans up ghost');
    assert.deepStrictEqual(h.openEvents, ['remove'], 'sync close emits exactly 1 remove transition');
  }

  // === Scenario 3: Two consecutive switches (Appearance -> General -> Appearance, matching user video) ===
  {
    const h = createHarness();
    h.openEvents.length = 0;

    // Cycle 1: Open -> tap General
    let dr1 = null;
    h.dispatchDocClick(h.menuBtn, () => { dr1 = h.mountDrawer(false); });
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), true, 'cycle 1 open');
    dr1.setAttribute('data-agy-drawer-settled', '1');
    await wait(30);

    const navGen = dr1.querySelector('[data-testid="settings-nav-item-General"]');
    h.dispatchDocClick(navGen, null);
    await wait(10);
    const rBd1 = h.getBackdrop();
    h.unmountDrawer();
    h.notifyDrawerMutation([rBd1, dr1], []);
    await wait(300);
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.deepStrictEqual(h.openEvents, ['add', 'remove'], 'cycle 1: strictly 1 open + 1 close');

    // Cycle 2: Open -> tap Appearance
    let dr2 = null;
    h.dispatchDocClick(h.menuBtn, () => { dr2 = h.mountDrawer(false); });
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), true, 'cycle 2 open');
    dr2.setAttribute('data-agy-drawer-settled', '1');
    await wait(30);

    const navApp = dr2.querySelector('[data-testid="settings-nav-item-Appearance"]');
    h.dispatchDocClick(navApp, null);
    await wait(10);
    const rBd2 = h.getBackdrop();
    h.unmountDrawer();
    h.notifyDrawerMutation([rBd2, dr2], []);
    await wait(300);
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.deepStrictEqual(h.openEvents, ['add', 'remove', 'add', 'remove'], 'cycle 2: strictly 1 open + 1 close per switch');
  }

  // === Scenario 4: Clicking already-active nav item keeps drawer open with zero ghost ===
  {
    const h = createHarness();
    const dr = h.mountDrawer(true);
    h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc);
    h.openEvents.length = 0;

    const navApp = dr.querySelector('[data-testid="settings-nav-item-Appearance"]');
    h.dispatchDocClick(navApp, null); // Drawer stays connected (no screen change)
    await wait(40);
    h.sandbox.window.__agGeminiSidebarHooks.syncNow(h.doc);
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), true, 'drawer remains open');
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 0, 'no ghost mounted while drawer open');
    assert.deepStrictEqual(h.openEvents, [], 'zero open-class toggles when staying on same menu');
  }

  // === Scenario 5: Re-opening drawer mid-close cleanly clears ghost and opens once ===
  {
    const h = createHarness();
    const dr1 = h.mountDrawer(true);
    h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc);
    h.openEvents.length = 0;

    const navGen = dr1.querySelector('[data-testid="settings-nav-item-General"]');
    h.dispatchDocClick(navGen, null);
    await wait(5);
    const rBd1 = h.getBackdrop();
    h.unmountDrawer();
    h.notifyDrawerMutation([rBd1, dr1], []);
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 1, 'ghost active mid-close');

    // User immediately taps menu button at t=60ms
    await wait(60);
    let dr2 = null;
    h.dispatchDocClick(h.menuBtn, () => { dr2 = h.mountDrawer(false); });
    assert.strictEqual(h.shell.querySelectorAll('.agy-gem-settings-ghost').length, 0, 're-open clears active ghost immediately');
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), true, 're-open sets drawer open');
    assert.strictEqual(dr2.getAttribute('data-agy-drawer-reveal'), '1', 'freshly opened drawer gets reveal attribute');
    assert.deepStrictEqual(h.openEvents, ['remove', 'add'], 'clean remove -> add with no extra toggles');
  }

  // === Scenario 6: Defense-in-depth — stale ghost WITH data-testid still ignored ===
  {
    const h = createHarness();
    h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc);
    h.openEvents.length = 0;

    const rogueGhost = h.doc.createElement('div');
    rogueGhost.className = 'agy-gem-settings-ghost surface-opaque';
    rogueGhost.setAttribute('data-testid', 'settings-menu-drawer');
    const sb = h.doc.createElement('div');
    sb.setAttribute('data-testid', 'settings-sidebar');
    rogueGhost.appendChild(sb);
    h.shell.appendChild(rogueGhost);

    const openNow = h.sandbox.window.__agGeminiSidebarHooks.syncSettingsImmediate(h.doc);
    assert.strictEqual(openNow, false, 'rogue ghost with data-testid MUST NOT report settingsDrawerOpen=true');
    assert.strictEqual(h.shell.classList.contains('agy-gem-settings-drawer-open'), false, 'shell stays closed');
    const parts = h.sandbox.window.__agGeminiSidebarHooks.findSettingsLayoutParts(h.doc);
    assert.strictEqual(parts.drawer, null, 'findSettingsLayoutParts ignores rogue ghost');
    assert.strictEqual(parts.isOpen, false, 'findSettingsLayoutParts reports isOpen=false');
    assert.deepStrictEqual(h.openEvents, [], 'zero open-class toggles from rogue ghost');
  }

  console.log('ALL_SETTINGS_MENU_SINGLE_SLIDE_TESTS_PASSED');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	scriptPath := filepath.Join(t.TempDir(), "settings_menu_anim_test.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("settings menu single-slide Node tests failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_SETTINGS_MENU_SINGLE_SLIDE_TESTS_PASSED") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

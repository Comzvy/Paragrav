package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchUpstreamThemeModeBridgeRealMainJS(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(repoRoot, "web", "main.js"))
	if err != nil {
		t.Fatalf("read web/main.js: %v", err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	patched, modified := PatchUpstreamThemeModeBridge(content)
	if !modified {
		t.Fatalf("PatchUpstreamThemeModeBridge did not modify real web/main.js")
	}
	if !strings.Contains(patched, "__agUpstreamThemeModeBridge") {
		t.Fatalf("patched main.js missing __agUpstreamThemeModeBridge marker")
	}
	if !strings.Contains(patched, "window.__agUpstreamThemeMode={get:()=>_p.getState(),set:v=>_p.pushUpdate(v)}") {
		t.Fatalf("patched main.js missing window.__agUpstreamThemeMode export")
	}
	if _, mod2 := PatchUpstreamThemeModeBridge(patched); mod2 {
		t.Fatalf("PatchUpstreamThemeModeBridge must be idempotent on second pass")
	}
	if strings.Count(patched, "__agUpstreamThemeModeBridge") != 1 {
		t.Fatalf("expected single __agUpstreamThemeModeBridge marker, got %d", strings.Count(patched, "__agUpstreamThemeModeBridge"))
	}
}

func TestDrawerHeaderRedesignCssAndDomHooks(t *testing.T) {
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
const tokensSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/tokens.js'), 'utf8');
const drawerSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/drawer.js'), 'utf8');
const domHooksSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/dom-hooks.js'), 'utf8');

// 1. CSS invariants
const cssCtx = {};
vm.runInNewContext(drawerSrc, cssCtx);
const css = cssCtx.getGeminiDrawerCss();
assert.ok(typeof css === 'string' && css.length > 5000, 'drawer CSS rendered');
assert.strictEqual(css.indexOf(':has('), -1, 'drawer.js CSS must contain zero :has() selectors');

let depth = 0;
for (let i = 0; i < css.length; i++) {
  if (css[i] === '{') depth++;
  else if (css[i] === '}') depth--;
  assert.ok(depth >= 0, 'negative CSS brace depth at offset ' + i);
}
assert.strictEqual(depth, 0, 'drawer.js CSS braces must be balanced');

for (const needle of [
  '.agy-gem-drawer-header-row',
  '.agy-gem-drawer-title',
  '.agy-gem-drawer-actions',
  '.agy-gem-drawer-action-btn',
  'background-color: #F0ECE6 !important;',
  'background-color: #232426 !important;',
  'data-agy-has-instance-switcher="1"',
  'data-agy-drawer-action="remote"',
  'display: none !important;'
]) {
  assert.ok(css.includes(needle), 'drawer CSS missing expected rule: ' + needle);
}

// 2. Mock DOM runtime test
class MockClassList {
  constructor(el, initial) {
    this.el = el;
    this.set = new Set((initial || '').split(/\s+/).filter(Boolean));
  }
  add(c) { this.set.add(c); this.el._syncClassName(); }
  remove(c) { this.set.delete(c); this.el._syncClassName(); }
  contains(c) { return this.set.has(c); }
  toggle(c, force) {
    if (force === undefined) {
      if (this.set.has(c)) { this.set.delete(c); this.el._syncClassName(); return false; }
      this.set.add(c); this.el._syncClassName(); return true;
    }
    if (force) this.set.add(c); else this.set.delete(c);
    this.el._syncClassName();
    return Boolean(force);
  }
}

class MockElement {
  constructor(tag, attrs = {}) {
    this.tagName = tag.toUpperCase();
    this.attrs = {};
    this.children = [];
    this.parentElement = null;
    this.listeners = {};
    this.style = {};
    this.textContent = '';
    this._innerHTML = '';
    this._cacheDirty = true;
    this._isRoot = false;
    this.classList = new MockClassList(this, attrs.class || '');
    for (const [k, v] of Object.entries(attrs)) {
      if (k === 'class') continue;
      this.attrs[k] = String(v);
    }
  }
  _syncClassName() {
    this.attrs.class = Array.from(this.classList.set).join(' ');
  }
  _markDirty() {
    let cur = this;
    while (cur) {
      cur._cacheDirty = true;
      if (cur._isRoot) break;
      cur = cur.parentElement;
    }
  }
  get className() { return this.attrs.class || ''; }
  set className(v) { this.attrs.class = String(v); this.classList = new MockClassList(this, v); }
  get id() { return this.attrs.id || ''; }
  set id(v) { this.attrs.id = String(v); }
  get title() { return this.attrs.title || ''; }
  set title(v) { this.attrs.title = String(v); }
  get type() { return this.attrs.type || ''; }
  set type(v) { this.attrs.type = String(v); }
  get innerHTML() { return this._innerHTML; }
  set innerHTML(v) { this._innerHTML = String(v); }
  get firstChild() { return this.children[0] || null; }
  get nextElementSibling() {
    if (!this.parentElement) return null;
    const idx = this.parentElement.children.indexOf(this);
    return idx >= 0 ? (this.parentElement.children[idx + 1] || null) : null;
  }
  get previousElementSibling() {
    if (!this.parentElement) return null;
    const idx = this.parentElement.children.indexOf(this);
    return idx > 0 ? this.parentElement.children[idx - 1] : null;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  removeAttribute(k) { delete this.attrs[k]; }
  appendChild(child) {
    if (child.parentElement) {
      const i = child.parentElement.children.indexOf(child);
      if (i >= 0) child.parentElement.children.splice(i, 1);
      child.parentElement._markDirty();
    }
    child.parentElement = this;
    this._markDirty();
    this.children.push(child);
    return child;
  }
  insertBefore(child, ref) {
    if (child.parentElement) {
      const i = child.parentElement.children.indexOf(child);
      if (i >= 0) child.parentElement.children.splice(i, 1);
      child.parentElement._markDirty();
    }
    child.parentElement = this;
    this._markDirty();
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx >= 0) this.children.splice(idx, 0, child);
    else this.children.push(child);
    return child;
  }
  removeChild(child) {
    const i = this.children.indexOf(child);
    if (i >= 0) {
      this.children.splice(i, 1);
      child.parentElement = null;
      this._markDirty();
    }
    return child;
  }
  addEventListener(ev, fn) {
    if (!this.listeners[ev]) this.listeners[ev] = [];
    this.listeners[ev].push(fn);
  }
  click() {
    const list = this.listeners.click || [];
    for (const fn of list) fn({ target: this, stopPropagation() {} });
  }
  matches(sel) {
    return sel.split(',').some(part => {
      part = part.trim();
      if (!part) return false;
      if (part.startsWith('.')) return this.classList.contains(part.slice(1));
      const attrMatch = part.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
      if (attrMatch) {
        const val = this.getAttribute(attrMatch[1]);
        if (attrMatch[2] !== undefined) return val === attrMatch[2];
        return val !== null;
      }
      return this.tagName.toLowerCase() === part.toLowerCase();
    });
  }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (cur.matches(sel)) return cur;
      cur = cur.parentElement;
    }
    return null;
  }
  querySelectorAll(sel) {
    const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
    const out = [];
    function walk(node) {
      for (const child of node.children) {
        if (parts.some(p => matchesDescendant(child, p))) out.push(child);
        walk(child);
      }
    }
    function matchesDescendant(el, selector) {
      const segs = selector.split('>').map(s => s.trim());
      if (segs.length === 1) return el.matches(segs[0]);
      const last = segs[segs.length - 1];
      if (!el.matches(last)) return false;
      let cur = el.parentElement;
      for (let i = segs.length - 2; i >= 0; i--) {
        while (cur && !cur.matches(segs[i])) cur = cur.parentElement;
        if (!cur) return false;
        cur = cur.parentElement;
      }
      return true;
    }
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  dispatchEvent(ev) { this._lastEvent = ev; }
}

function buildMockDoc({ withSwitcher = false, dark = false, ambient = false } = {}) {
  const doc = {
    documentElement: new MockElement('html', { class: dark ? 'dark' : 'light' }),
    body: new MockElement('body', { class: dark ? 'theme-dark' : 'theme-light' }),
    createElement(tag) { return new MockElement(tag); },
  };
  if (ambient) {
    doc.documentElement.setAttribute('data-agy-ambient', 'true');
    doc.documentElement.setAttribute('data-agy-ambient-mode', dark ? 'dark' : 'light');
  }
  const backdrop = new MockElement('div', { 'data-testid': 'sidebar-popover-backdrop' });
  backdrop.style.pointerEvents = 'auto';
  const dialog = new MockElement('div', { role: 'dialog', 'aria-hidden': 'false' });
  const nav = new MockElement('div', { role: 'navigation' });
  const headerWrap = new MockElement('div');
  const headerRow = new MockElement('div');
  headerRow._inHeaderRow = true;
  let closeClicks = 0;
  const closeBtn = new MockElement('button', { 'aria-label': 'Close' });
  closeBtn.addEventListener('click', () => { closeClicks++; });
  headerRow.appendChild(closeBtn);
  headerWrap.appendChild(headerRow);
  nav.appendChild(headerWrap);
  let switcherClicks = 0;
  let switcherEl = null;
  if (withSwitcher) {
    switcherEl = new MockElement('button', {
      'data-testid': 'instance-selector-trigger',
      'data-agy-instance-name': 'desktop-lunar-drift'
    });
    switcherEl.addEventListener('click', () => { switcherClicks++; });
    nav.appendChild(switcherEl);
  }
  dialog.appendChild(nav);
  doc.body.appendChild(backdrop);
  doc.body.appendChild(dialog);
  doc.body._isRoot = true;
  const searchBtn = new MockElement('button', { 'data-testid': 'mobile-search-conversations' });
  let searchClicks = 0;
  searchBtn.addEventListener('click', () => { searchClicks++; });
  doc.body.appendChild(searchBtn);
  doc.querySelectorAll = function (sel) {
    if (doc.body._cacheDirty) {
      doc._allCached = [];
      function collect(node) {
        for (const c of node.children) {
          doc._allCached.push(c);
          collect(c);
        }
      }
      collect(doc.body);
      doc.body._cacheDirty = false;
    }
    const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
    const all = [];
    for (const el of doc._allCached) {
      if (parts.some(p => {
        if (p === '[data-testid="sidebar-popover-backdrop"] + div[role="dialog"] [role="navigation"] > div:first-child > div') {
          return el.tagName === 'DIV' &&
            el.parentElement &&
            el.parentElement === headerWrap &&
            headerWrap.parentElement === nav &&
            nav.parentElement === dialog &&
            dialog.previousElementSibling === backdrop &&
            el._inHeaderRow;
        }
        return el.matches(p);
      })) {
        all.push(el);
      }
    }
    return all;
  };
  doc.querySelector = function (sel) {
    return doc.querySelectorAll(sel)[0] || null;
  };
  return { doc, nav, headerRow, closeBtn, switcherEl, getCloseClicks: () => closeClicks, getSearchClicks: () => searchClicks, getSwitcherClicks: () => switcherClicks };
}

const timers = [];
const win = {
  __AG_NATIVE_BRIDGE_TOKEN__: 'tok-123',
  KeyboardEvent: function (type, init) {
    return { type, key: init.key, code: init.code, ctrlKey: !!init.ctrlKey, metaKey: !!init.metaKey, bubbles: !!init.bubbles };
  },
  Android: {
    calls: [],
    setThemeByUser(tok, theme) { this.calls.push([tok, theme]); return true; }
  },
  __agAmbientTheme: {
    modeSet: [],
    enabled: false,
    getState() { return { enabled: this.enabled }; },
    setMode(m) { this.modeSet.push(m); }
  },
  __agUpstreamThemeMode: {
    setCalls: [],
    set(v) { this.setCalls.push(v); }
  }
};
const sandbox = {
  window: win,
  document: null,
  navigator: { platform: 'Linux armv8l' },
  setTimeout(fn, ms) { timers.push({ fn, ms }); return timers.length; },
  clearTimeout() {},
  console,
  Date,
  Math,
  Boolean,
  String,
  Number,
  Array,
  Object,
  Promise
};
vm.createContext(sandbox);
vm.runInContext(configSrc, sandbox);
vm.runInContext(tokensSrc, sandbox);
vm.runInContext(drawerSrc, sandbox);
vm.runInContext(domHooksSrc, sandbox);

// Test A: Light mode sync, idempotent, native close remains direct child of headerRow
{
  const m = buildMockDoc({ withSwitcher: false, dark: false });
  sandbox.document = m.doc;
  assert.strictEqual(sandbox.syncDrawerHeader(m.doc), true);
  assert.strictEqual(sandbox.syncDrawerHeader(m.doc), true);
  assert.ok(m.headerRow.classList.contains('agy-gem-drawer-header-row'));
  const titles = m.headerRow.querySelectorAll('.agy-gem-drawer-title');
  assert.strictEqual(titles.length, 1);
  assert.strictEqual(titles[0].textContent, 'Chats');
  const actions = m.headerRow.querySelectorAll('.agy-gem-drawer-actions');
  assert.strictEqual(actions.length, 1);
  assert.strictEqual(m.closeBtn.parentElement, m.headerRow, 'React close button stays direct child of row');
  const themeBtn = actions[0].querySelector('[data-agy-drawer-action="theme"]');
  assert.strictEqual(themeBtn.getAttribute('data-agy-theme-state'), 'light');
  assert.strictEqual(themeBtn.getAttribute('aria-label'), 'Switch to dark mode');
  assert.ok(themeBtn.innerHTML.includes('M21 12.79A9 9'), 'Light mode shows moon SVG');
  assert.strictEqual(m.nav.getAttribute('data-agy-has-instance-switcher'), null);
  assert.strictEqual(actions[0].querySelector('[data-agy-drawer-action="remote"]'), null, 'No remote button in local mode');

  // Click theme button -> upstream theme mode called with 3 (Dark), skipped by ambient (disabled)
  themeBtn.click();
  assert.deepStrictEqual(win.__agUpstreamThemeMode.setCalls, [3]);
  assert.strictEqual(win.__agAmbientTheme.modeSet.length, 0);
  assert.strictEqual(themeBtn.getAttribute('data-agy-theme-state'), 'dark');
  assert.ok(themeBtn.innerHTML.includes('cx="12" cy="12" r="4"'), 'After toggle shows sun SVG');

  // Click search button -> closes drawer via native close and clicks mobile-search-conversations
  const searchBtn = actions[0].querySelector('[data-agy-drawer-action="search"]');
  searchBtn.click();
  assert.strictEqual(m.getCloseClicks(), 1, 'Search closes drawer');
  const pending = timers.pop();
  pending.fn();
  assert.strictEqual(m.getSearchClicks(), 1, 'Search opens conversation picker');
}

// Test B: Dark mode + Ambient theme enabled + remote switcher icon button next to search
{
  const m = buildMockDoc({ withSwitcher: true, dark: true, ambient: true });
  sandbox.document = m.doc;
  win.__agAmbientTheme.enabled = true;
  win.__agUpstreamThemeMode.setCalls = [];
  win.__agRemoteDesktop = undefined;
  assert.strictEqual(sandbox.syncDrawerHeader(m.doc), true);
  assert.strictEqual(sandbox.syncDrawerHeader(m.doc), true, 'idempotent with remote button');
  assert.strictEqual(m.nav.getAttribute('data-agy-has-instance-switcher'), '1');
  const actions = m.headerRow.querySelector('.agy-gem-drawer-actions');
  const remoteBtns = actions.querySelectorAll('[data-agy-drawer-action="remote"]');
  assert.strictEqual(remoteBtns.length, 1, 'Exactly one remote button injected');
  const remoteBtn = remoteBtns[0];
  const searchBtn = actions.querySelector('[data-agy-drawer-action="search"]');
  assert.strictEqual(remoteBtn.nextElementSibling, searchBtn, 'Remote button placed right next to (before) search button');
  assert.strictEqual(remoteBtn.getAttribute('aria-label'), 'Remote Desktop: desktop-lunar-drift');
  assert.ok(remoteBtn.innerHTML.includes('<rect x="2.5" y="4"'), 'Remote button shows monitor SVG');
  // Fallback click delegates to native instance-selector-trigger when __agRemoteDesktop is absent
  remoteBtn.click();
  assert.strictEqual(m.getSwitcherClicks(), 1, 'Fallback click triggers instance-selector-trigger');

  // When __agRemoteDesktop public API is available, click invokes openModal directly
  let modalOpened = 0;
  win.__agRemoteDesktop = {
    openModal() { modalOpened++; },
    getWorkspaceState() { return { activeWorkspace: 'desktop', connected: true, name: 'Work-PC' }; }
  };
  assert.strictEqual(sandbox.syncDrawerHeader(m.doc), true);
  assert.strictEqual(remoteBtn.getAttribute('aria-label'), 'Remote Desktop: Work-PC');
  remoteBtn.click();
  assert.strictEqual(modalOpened, 1, 'Remote button invokes __agRemoteDesktop.openModal');

  // Direct Remote mode without instance-selector-trigger still displays remote button
  win.__AG_DIRECT_REMOTE__ = true;
  const direct = buildMockDoc({ withSwitcher: false, dark: true, ambient: false });
  sandbox.document = direct.doc;
  assert.strictEqual(sandbox.syncDrawerHeader(direct.doc), true);
  assert.ok(direct.headerRow.querySelector('[data-agy-drawer-action="remote"]'), 'Direct remote shows remote button');
  win.__AG_DIRECT_REMOTE__ = false;
  assert.strictEqual(sandbox.syncDrawerHeader(direct.doc), true);
  assert.strictEqual(direct.headerRow.querySelector('[data-agy-drawer-action="remote"]'), null, 'Remote button removed when leaving remote mode');
  win.__agRemoteDesktop = undefined;

  sandbox.document = m.doc;
  const themeBtn = m.headerRow.querySelector('[data-agy-drawer-action="theme"]');
  assert.strictEqual(themeBtn.getAttribute('data-agy-theme-state'), 'dark');
  assert.strictEqual(themeBtn.getAttribute('aria-label'), 'Switch to light mode');
  themeBtn.click();
  assert.deepStrictEqual(win.__agAmbientTheme.modeSet, ['light']);
  assert.strictEqual(win.__agUpstreamThemeMode.setCalls.length, 0, 'Ambient Glass takes priority when enabled');
}

// Test C: Fallback path when neither ambient nor upstream bridge exists
{
  const m = buildMockDoc({ withSwitcher: false, dark: false, ambient: false });
  sandbox.document = m.doc;
  win.__agAmbientTheme.enabled = false;
  win.__agUpstreamThemeMode = null;
  win.Android.calls = [];
  assert.strictEqual(sandbox.syncDrawerHeader(m.doc), true);
  const themeBtn = m.headerRow.querySelector('[data-agy-drawer-action="theme"]');
  themeBtn.click();
  assert.ok(m.doc.documentElement.classList.contains('dark'), 'Fallback toggles html.dark');
  assert.ok(m.doc.body.classList.contains('theme-dark'), 'Fallback toggles body.theme-dark');
  assert.deepStrictEqual(win.Android.calls, [['tok-123', 'dark']]);
}

console.log('DRAWER_HEADER_REDESIGN_OK');
`

	scriptPath := filepath.Join(t.TempDir(), "drawer_header_redesign_check.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("drawer header redesign check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "DRAWER_HEADER_REDESIGN_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

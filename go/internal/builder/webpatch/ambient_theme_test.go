package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchAmbientGlassThemeSnippetAndIdempotent(t *testing.T) {
	sample := strings.Join([]string{
		`var I_c={dark:new Set("Default Dark;Catppuccin;Dracula;Everforest;Gruvbox Material;Monokai;Nord;One Dark Pro;Tokyo Night;Solarized Dark;Vesper".split(";"))};`,
		`var e3={light:{},dark:{Vesper:{className:"#FFC799",regex:"#A0A0A0"}}};e3.light["Legacy Light"]=e3.light["Default Light"];`,
		`var UHd={dark:{"Default Dark":{background:"#101010",foregroundOverride:"#cccccc",primary:"#007acc"},Catppuccin:{background:"#24273A"}}};`,
		"function n0c(){if(true){document.documentElement.style.colorScheme=g===3?\"dark\":\"light\";document.body.style.color=\"var(--foreground)\";document.body.style.backgroundColor=\"var(--body-background, var(--background))\";document.documentElement.style.fontSize=\"16px\";c&&(Q_c(),\nl0c())}}",
		`var m=(0,H.useCallback)(W=>{W!==g&&d(W)},[d,g]);`,
	}, "\n")

	patched, mod := PatchAmbientGlassTheme(sample)
	if !mod {
		t.Fatalf("expected PatchAmbientGlassTheme to modify sample")
	}
	if failed := VerifyAmbientGlassTheme(patched); len(failed) != 0 {
		t.Fatalf("VerifyAmbientGlassTheme failed: %v", failed)
	}

	// Idempotent second pass must not modify content again.
	patched2, mod2 := PatchAmbientGlassTheme(patched)
	if mod2 {
		t.Fatalf("expected second PatchAmbientGlassTheme pass to be a no-op")
	}
	if patched2 != patched {
		t.Fatalf("expected second pass output to match first pass")
	}
}

func TestPatchAmbientGlassThemeRealMainJS(t *testing.T) {
	mainJS := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	patched, mod := PatchAmbientGlassTheme(content)
	if !mod {
		t.Fatalf("expected PatchAmbientGlassTheme to patch real web/main.js")
	}
	if failed := VerifyAmbientGlassTheme(patched); len(failed) != 0 {
		t.Fatalf("VerifyAmbientGlassTheme failed on real web/main.js: %v", failed)
	}
}

func TestAmbientThemeRuntimeBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ambBundle := filepath.Join(repoRoot, "web", "generated", "patches", "ambient_theme.js")
	if _, err := os.Stat(ambBundle); err != nil {
		t.Skipf("generated ambient_theme.js not built yet at %s", ambBundle)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const FILES = [
  path.join(root, 'web/generated/boot/theme-bootstrap.js'),
  path.join(root, 'web/generated/patches/theme_sync.js'),
  path.join(root, 'web/generated/patches/gemini_ui.js'),
  path.join(root, 'web/generated/patches/ambient_theme.js')
];

function makeStyle() {
  const map = new Map();
  return {
    colorScheme: '', display: '', backgroundImage: '', backgroundColor: '', borderColor: '', color: '', width: '',
    setProperty(k, v) { map.set(k, String(v)); },
    getPropertyValue(k) { return map.get(k) || ''; },
    removeProperty(k) { map.delete(k); }
  };
}
function makeClassList() {
  const set = new Set();
  return {
    add(...cls) { cls.forEach(c => set.add(c)); },
    remove(...cls) { cls.forEach(c => set.delete(c)); },
    contains(c) { return set.has(c); },
    toggle(c, f) {
      if (f === undefined) { if (set.has(c)) { set.delete(c); return false; } set.add(c); return true; }
      if (f) { set.add(c); return true; } set.delete(c); return false;
    }
  };
}
function makeEl(tag, doc) {
  const attrs = new Map();
  const listeners = new Map();
  return {
    tagName: String(tag).toUpperCase(),
    id: '', className: '', type: '', value: '', textContent: '', maxLength: 0,
    style: makeStyle(), classList: makeClassList(),
    children: [], parentNode: null, ownerDocument: doc,
    get firstChild() { return this.children[0] || null; },
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 && i + 1 < this.parentNode.children.length ? this.parentNode.children[i + 1] : null;
    },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === 'id') this.id = String(v); },
    getAttribute(k) { if (k === 'id' && this.id) return this.id; return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; this.children.push(c); return c; },
    insertBefore(c, r) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const i = r ? this.children.indexOf(r) : -1;
      if (i === -1) this.children.push(c); else this.children.splice(i, 0, c);
      return c;
    },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; } return c; },
    addEventListener(ev, fn) { if (!listeners.has(ev)) listeners.set(ev, []); listeners.get(ev).push(fn); },
    dispatchEvent(ev) { (listeners.get(ev.type) || []).forEach(fn => fn.call(this, ev)); return true; },
    click() { this.dispatchEvent({ type: 'click', target: this }); },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const sels = sel.split(',').map(s => s.trim()).filter(Boolean);
      const out = [];
      const hit = (n, s) => {
        if (s.startsWith('#')) return n.id === s.slice(1);
        if (s.startsWith('.')) return n.className.split(/\s+/).includes(s.slice(1));
        const eq = s.match(/^\[([^=\]]+)="([^"]*)"\]$/);
        if (eq) return n.getAttribute(eq[1]) === eq[2];
        const has = s.match(/^\[([^=\]]+)\]$/);
        if (has) return n.getAttribute(has[1]) !== null;
        return false;
      };
      const walk = (n) => { for (const c of n.children) { if (sels.some(s => hit(c, s))) out.push(c); walk(c); } };
      walk(this);
      return out;
    }
  };
}
function makeEnv(opts = {}) {
  const storage = new Map(Object.entries(opts.storage || {}));
  const schedulerSubs = [];
  const doc = {
    lang: opts.lang || 'en',
    activeElement: null,
    createElement(tag) { return makeEl(tag, doc); },
    getElementById(id) {
      const find = (n) => {
        if (!n) return null;
        if (n.id === id) return n;
        for (const c of n.children) { const h = find(c); if (h) return h; }
        return null;
      };
      return find(doc.head) || find(doc.body);
    },
    querySelector(s) { return doc.body.querySelector(s); },
    querySelectorAll(s) { return doc.body.querySelectorAll(s); },
    addEventListener() {}
  };
  doc.documentElement = makeEl('html', doc);
  doc.documentElement.lang = opts.lang || 'en';
  doc.head = makeEl('head', doc);
  doc.body = makeEl('body', doc);
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);

  const bridgeCalls = [];
  const win = {
    location: { search: '' },
    navigator: { language: opts.lang || 'en-US' },
    __AG_HOST_THEME__: opts.hostTheme || 'light',
    __AG_SYSTEM_THEME__: opts.systemTheme || 'light',
    __AG_RESOLVED_THEME__: opts.resolvedTheme || 'light',
    __AG_NATIVE_BRIDGE_TOKEN__: 'tok-test',
    __AG_AMBIENT_THEME__: opts.nativeAmbient,
    __agDomScheduler: {
      subscribe(name, fn, subOpts) {
        schedulerSubs.push({ name, fn, opts: subOpts });
        if (subOpts && subOpts.runOnStart) fn();
      }
    },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v))
    },
    Android: opts.isDesktop ? {
      getTheme: () => win.__AG_RESOLVED_THEME__,
      getSystemTheme: () => win.__AG_SYSTEM_THEME__,
      onVisualThemeChanged: (tok, t) => bridgeCalls.push(['onVisualThemeChanged', tok, t]),
      desktopSetPref: (tok, k, v) => { bridgeCalls.push(['desktopSetPref', tok, k, v]); return true; },
      performHapticFeedback: (tok, d) => bridgeCalls.push(['performHapticFeedback', tok, d])
    } : {
      getTheme: () => win.__AG_RESOLVED_THEME__,
      getSystemTheme: () => win.__AG_SYSTEM_THEME__,
      onVisualThemeChanged: (tok, t) => bridgeCalls.push(['onVisualThemeChanged', tok, t]),
      performHapticFeedback: (tok, d) => bridgeCalls.push(['performHapticFeedback', tok, d])
    },
    addEventListener() {},
    dispatchEvent() {},
    CustomEvent: function (t, init) { this.type = t; this.detail = init && init.detail; },
    URLSearchParams,
    document: doc,
    setTimeout: (fn) => { fn(); return 1; },
    clearTimeout: () => {}
  };
  win.window = win;
  return { win, doc, storage, bridgeCalls, schedulerSubs };
}
function run(env) {
  const ctx = vm.createContext(env.win);
  for (const f of FILES) {
    vm.runInContext(fs.readFileSync(f, 'utf8'), ctx, { filename: f });
  }
}

// 1. Authoritative native enabled:false MUST beat stale localStorage enabled:true (Remote/reload regression).
{
  const env = makeEnv({
    hostTheme: 'light',
    resolvedTheme: 'light',
    systemTheme: 'light',
    nativeAmbient: { enabled: false, color: '#264AD9', glass: 'balanced', glow: 'rich' },
    storage: { 'paragrav.ambientTheme.v1': JSON.stringify({ enabled: true, color: '#0F8A78', glass: 'crystal', glow: 'vivid' }) }
  });
  run(env);
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient'), null, 'native enabled:false must beat stale localStorage enabled:true');
  assert.strictEqual(env.doc.documentElement.classList.contains('light'), true, 'light theme preserved when native ambient disabled');
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false, 'store state honors native enabled:false');
  assert.strictEqual(JSON.parse(env.storage.get('paragrav.ambientTheme.v1')).enabled, false, 'stale localStorage scrubbed to native state');
}

// 2. applyHostUpdate updates window.__AG_AMBIENT_THEME__ and localStorage WITHOUT calling native bridge back.
{
  const env = makeEnv({
    hostTheme: 'light',
    resolvedTheme: 'light',
    nativeAmbient: { enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich' },
    isDesktop: true
  });
  run(env);
  env.bridgeCalls.length = 0;
  env.win.__agAmbientTheme.applyHostUpdate({ enabled: false, color: '#264AD9', glass: 'balanced', glow: 'rich' });
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.win.__AG_AMBIENT_THEME__.enabled, false, 'window.__AG_AMBIENT_THEME__ synced');
  assert.strictEqual(JSON.parse(env.storage.get('paragrav.ambientTheme.v1')).enabled, false, 'localStorage synced on applyHostUpdate');
  assert.strictEqual(env.bridgeCalls.some(c => c[0] === 'desktopSetPref' || c[0] === 'performHapticFeedback'), false, 'applyHostUpdate must not echo back to native bridge');
}

// 3. __agDomScheduler subscription is scoped strictly to ['settings'] context with proper debounce options.
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark' });
  run(env);
  const sub = env.schedulerSubs.find(s => s.name === 'ambient-theme-settings');
  assert.ok(sub, 'ambient-theme-settings subscribed to __agDomScheduler');
  assert.deepStrictEqual(JSON.parse(JSON.stringify(sub.opts)), { contexts: ['settings'], debounceMs: 40, maxWaitMs: 250, runOnStart: true });
}

// 4. Settings card mount, swatch click, Desktop persistence, and Light restoration on toggle OFF.
{
  const env = makeEnv({ hostTheme: 'light', resolvedTheme: 'light', isDesktop: true });
  run(env);
  const scroller = env.doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  const themeSection = env.doc.createElement('section');
  themeSection.id = 'theme';
  scroller.appendChild(themeSection);
  env.doc.body.appendChild(scroller);

  const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);
  assert.ok(card);
  card.querySelector('[data-testid="ambient-preset-indigo"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, true);
  assert.strictEqual(env.win.__agAmbientTheme.getState().color, '#5B3CE6');
  assert.ok(env.bridgeCalls.some(c => c[0] === 'desktopSetPref' && c[2] === 'ambientTheme' && c[3].includes('#5B3CE6')));
  card.querySelector('[data-testid="ambient-glass-toggle"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.doc.documentElement.classList.contains('light'), true);
}

// 5. Android directive persistence + upstream preset & Light mode selection sync + Indonesian i18n.
{
  const env = makeEnv({ lang: 'id', hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  env.win.__agAmbientTheme.onUpstreamThemeApplied('dark', 'Ambient Glass', {});
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, true);
  assert.ok(env.bridgeCalls.some(c => c[0] === 'performHapticFeedback' && c[2] === '__pref:ambient_theme=1|#264AD9|balanced|rich'));
  env.win.__agAmbientTheme.onUpstreamThemeApplied('dark', 'Dracula', {});
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  env.win.__agAmbientTheme.setEnabled(true);
  env.win.__agAmbientTheme.onUpstreamThemeModeSelected(2);
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);

  const scroller = env.doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  const themeSection = env.doc.createElement('section');
  themeSection.id = 'theme';
  scroller.appendChild(themeSection);
  env.doc.body.appendChild(scroller);
  const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);
  assert.strictEqual(card.querySelector('.agy-amb-section-title').textContent, 'Tema Ambient Kustom');
}
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node Ambient Glass runtime test failed: %v\n%s", err, string(out))
	}
}


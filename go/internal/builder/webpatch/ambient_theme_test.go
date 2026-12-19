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
		`Q=new U({cursorBlink:!0,theme:n,fontSize:13,minimumContrastRatio:4.5,screenReaderMode:Lo});`,
		"function wKc(){var a=vKc(\"--foreground\",\"#333333\"),b=vKc(\"--background\",\"#FFFFFE\"),c=vKc(\"--selection\",vKc(\"--editor-selection-background\",\"#00000040\"));return{foreground:a,background:b,cursor:a,cursorAccent:b,selectionBackground:c}}\nvar DX={useTerminalTheme(){var [a,b]=(0,H.useState)(()=>wKc());(0,H.useEffect)(()=>{var c=new MutationObserver(()=>{b(wKc())});c.observe(document.documentElement,{attributes:!0,attributeFilter:[\"class\",\"style\"]});return()=>c.disconnect()},[]);return a}};",
		"function wSd(a,b){a.current.contentWindow?.postMessage({type:\"theme-change\",payload:{theme:c.label,\nthemeType:c.type,cssVariables:k}},\"*\")}",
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

func TestAmbientThemeCssInvariantsAndCoverage(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stylesPath := filepath.Join(repoRoot, "web", "src", "patches", "ambient_theme", "styles.js")
	raw, err := os.ReadFile(stylesPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", stylesPath, err)
	}
	src := string(raw)

	// Extract only the CSS string lines inside getAmbientThemeCss() (excluding JS doc comments).
	startIdx := strings.Index(src, "function getAmbientThemeCss()")
	if startIdx == -1 {
		t.Fatalf("getAmbientThemeCss() not found in styles.js")
	}
	cssSection := src[startIdx:]

	forbidden := []string{
		"background-attachment: fixed",
		"background-attachment:fixed",
		"filter: blur(",
		"filter:blur(",
		"transition: all",
		"transition:all",
		":has(",
		`data-testid="pane-titlebar"`,
		".agy-session-speaker-pill",
		".agy-session-speaker-badge",
	}
	for _, bad := range forbidden {
		// Note: "backdrop-filter: blur(" contains substring "filter: blur(" so check standalone filter: blur
		if bad == "filter: blur(" || bad == "filter:blur(" {
			cleaned := strings.ReplaceAll(cssSection, "-webkit-backdrop-filter", "")
			cleaned = strings.ReplaceAll(cleaned, "backdrop-filter", "")
			if strings.Contains(cleaned, bad) {
				t.Fatalf("styles.js must not use expensive %q on ambient glow or UI layers", bad)
			}
			continue
		}
		if strings.Contains(cssSection, bad) {
			t.Fatalf("styles.js must not contain GPU-expensive pattern %q", bad)
		}
	}

	// Verify backdrop-filter: blur(...) appears ONLY inside the desktop fine-pointer media query block
	// and never on base/Android rules, scrolling chat items, composer, sidebars, drawers, or cards.
	desktopMediaAnchor := "@media (hover: hover) and (pointer: fine) and (min-width: 769px)"
	desktopIdx := strings.Index(cssSection, desktopMediaAnchor)
	if desktopIdx == -1 {
		t.Fatalf("expected desktop fine-pointer media guard %q in styles.js", desktopMediaAnchor)
	}
	beforeDesktop := cssSection[:desktopIdx]
	if strings.Contains(beforeDesktop, "backdrop-filter: blur(") {
		t.Fatalf("found backdrop-filter: blur(...) outside desktop fine-pointer media query (Android/mobile must have zero FBO blur!)")
	}
	reducedIdx := strings.Index(cssSection[desktopIdx:], "@media (prefers-reduced-transparency: reduce)")
	if reducedIdx == -1 {
		t.Fatalf("expected prefers-reduced-transparency block after desktop media block")
	}
	afterDesktop := cssSection[desktopIdx+reducedIdx:]
	if strings.Contains(afterDesktop, "backdrop-filter: blur(") {
		t.Fatalf("found backdrop-filter: blur(...) after desktop fine-pointer media query (preview card/orbs must stay zero-blur)")
	}
	desktopBlock := cssSection[desktopIdx : desktopIdx+reducedIdx]
	for _, mustNotBlur := range []string{
		".agy-user-bubble",
		".surface-composer",
		"conversation-list-sidebar",
		"sidebar-popover-backdrop",
		".agy-term-toolbar",
		".agy-card",
		".agy-teammate-bubble",
	} {
		if strings.Contains(desktopBlock, mustNotBlur) {
			t.Fatalf("scrolling/sliding surface %q must never receive backdrop-filter blur even on desktop", mustNotBlur)
		}
	}

	// Verify Issue 2 (Android drawer bleed-through & seasonal white line / x button artifacts)
	// and Issue 3 (universal menu coverage across Swarm, Terminal/xterm, Conversation, Modals).
	requiredSelectors := []string{
		// Issue 2: closed portrait push-drawers & seasonal overlays
		"--agy-amb-canvas-bg:",
		".agy-shell:not(.agy-gem-drawer-open):not(.agy-gem-drawer-pushing):not(.agy-gem-drawer-animating) [data-testid=\"sidebar-popover-backdrop\"] + div[role=\"dialog\"]",
		".agy-gem-settings-shell:not(.agy-gem-settings-drawer-open):not(.agy-gem-settings-drawer-pushing):not(.agy-gem-settings-drawer-animating):not(.agy-gem-settings-drawer-closing) [data-testid=\"settings-menu-drawer\"]",
		".agy-shell div.absolute.right-0.z-50 > div.bg-background",
		"data-testid=\"window-controls-reserve\"",
		"data-testid=\"pane-title-bar\"",
		"holiday-snow-overlay",
		"holiday-frost-overlay",
		"holiday-frost-dismiss-button",
		"autoscroll-top-fade",
		// Issue 3: Swarm / Coordinator / Subagents / Agent Board Sidecar / Feeds
		".agy-teammate-bubble",
		".agy-agent-bubble",
		".agy-session-speaker-avatar",
		".agy-session-speaker-name",
		"coordinator-worker-card",
		"remote-swarm-board-pill",
		"sidecars-view",
		"iframe[data-testid=\"sidecar-iframe\"]",
		"article[data-testid=\"feed-card\"]",
		"subagent-tab-content",
		// Issue 3: Terminal & xterm.js
		"bottom-terminal-panel",
		"standalone-terminal-view",
		"terminal-tab-surface",
		".agy-term-host",
		".xterm-viewport",
		".agy-term-toolbar:not(.collapsed)",
		".agy-term-key",
		// Issue 3: Conversation, Code, Diffs, Tool Calls, PDF, Media Zoom
		".agy-user-bubble",
		".agy-thinking",
		"mcp-tool-step",
		"run-command",
		".md-code-surface",
		"pre[class*=\"language-\"]",
		"changed-files-card",
		"tab-file-tree-sidebar",
		".pdf-sdk-root",
		".agy-mz-toolbar",
		// Issue 3: Settings, BYOK AI Models, Catalogue, Google Accounts, Remote Desktop, Updates, FastPick, Sheets
		".settings-modal-container",
		".agy-upd-card",
		".agy-upd-pill",
		".agy-upd-toggle-row",
		".agy-ai-modal",
		".agy-cat-modal",
		".agy-cat-shell",
		".agy-ga-modal",
		".agy-ga-banner",
		".agy-remote-modal",
		".agy-remote-status-overlay",
		".agy-swipe-card-shield",
		"[data-testid=\"sidebar-split\"] [role=\"navigation\"]",
		"[data-testid=\"conversation-view\"] div.absolute.bottom-0.pointer-events-none",
		"[data-testid=\"subagent-tab-conversation\"] div.absolute.bottom-0.pointer-events-none",
		"[data-testid=\"side-question-tab-conversation\"] div.absolute.bottom-0.pointer-events-none",
		"div[style*=\"linear-gradient\"][style*=\"var(--background)\"]",
		".agy-remote-byok-modes",
		".agy-remote-ws-tab-active",
		"customization-card",
		"data-testid=\"fastpick\"",
		".agy-picker-sheet",
	}
	for _, sel := range requiredSelectors {
		if !strings.Contains(cssSection, sel) {
			t.Errorf("missing required Ambient Glass selector/token %q in styles.js", sel)
		}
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
    removeProperty(k) { map.delete(k); },
    _keys() { return Array.from(map.keys()); }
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
    contentWindow: null,
    style: makeStyle(), classList: makeClassList(),
    children: [], parentNode: null, ownerDocument: doc,
    get firstChild() { return this.children[0] || null; },
    get lastElementChild() { return this.children[this.children.length - 1] || null; },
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
        const tagAttr = s.match(/^([a-zA-Z0-9]+)\[([^=\]]+)="([^"]*)"\]$/);
        if (tagAttr) return n.tagName === tagAttr[1].toUpperCase() && n.getAttribute(tagAttr[2]) === tagAttr[3];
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
  const docListeners = new Map();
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
    addEventListener(ev, fn) {
      if (!docListeners.has(ev)) docListeners.set(ev, []);
      docListeners.get(ev).push(fn);
    },
    dispatchEvent(ev) {
      (docListeners.get(ev.type) || []).forEach(fn => fn.call(doc, ev));
    }
  };
  doc.documentElement = makeEl('html', doc);
  doc.documentElement.lang = opts.lang || 'en';
  if (opts.isDesktop) {
    doc.documentElement.setAttribute('data-agy-desktop-platform', 'windows');
  }
  doc.head = makeEl('head', doc);
  doc.body = makeEl('body', doc);
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);

  const bridgeCalls = [];
  const win = {
    innerWidth: opts.innerWidth || (opts.isDesktop ? 1440 : 412),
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
    getComputedStyle(el) {
      return {
        getPropertyValue(k) { return (el && el.style && el.style.getPropertyValue(k)) || ''; }
      };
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
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), null, 'no fast attr when disabled');
  assert.strictEqual(env.doc.documentElement.classList.contains('light'), true, 'light theme preserved when native ambient disabled');
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false, 'store state honors native enabled:false');
  assert.strictEqual(env.win.__agAmbientTheme.getTerminalTheme(), null, 'terminal theme null when disabled');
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

// 4. Settings card mount, swatch click, Desktop modest <=12px blur tokens, and Light restoration on toggle OFF.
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
  assert.strictEqual(env.win.__agAmbientTheme.isFastGlass(), false, 'desktop is not fastGlass');
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), null);
  assert.ok(parseInt(env.doc.documentElement.style.getPropertyValue('--agy-amb-popover-blur'), 10) <= 12, 'desktop popover blur capped <= 12px');
  assert.ok(env.bridgeCalls.some(c => c[0] === 'desktopSetPref' && c[2] === 'ambientTheme' && c[3].includes('#5B3CE6')));
  card.querySelector('[data-testid="ambient-glass-toggle"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.doc.documentElement.classList.contains('light'), true);
  assert.strictEqual(env.doc.documentElement.style._keys().some(k => k.startsWith('--agy-amb-')), false, 'all --agy-amb-* vars removed when disabled');
}

// 5. Android Fast-Glass zero-blur mode + directive persistence + upstream preset & Light mode sync + Indonesian i18n.
{
  const env = makeEnv({ lang: 'id', hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  env.win.__agAmbientTheme.onUpstreamThemeApplied('dark', 'Ambient Glass', {});
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, true);
  assert.strictEqual(env.win.__agAmbientTheme.isFastGlass(), true, 'Android enables fast-glass mode');
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), 'true', 'data-agy-ambient-fast set on Android');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-blur'), '0px', 'Android blur token is 0px');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-popover-blur'), '0px', 'Android popover blur token is 0px');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-card-a'), '0.72', 'Android uses tuned fastCardAlpha');
  assert.ok(env.bridgeCalls.some(c => c[0] === 'performHapticFeedback' && c[2] === '__pref:ambient_theme=1|#264AD9|balanced|rich'));

  // Terminal theme active when enabled, null when disabled.
  const termTheme = env.win.__agAmbientTheme.getTerminalTheme();
  assert.ok(termTheme && termTheme.background === '#04071200' && termTheme.foreground === '#F5F7FF', 'transparent obsidian xterm theme active');
  env.win.__agAmbientTheme.setColor('#0F8A78');
  const auroraTerm = env.win.__agAmbientTheme.getTerminalTheme();
  assert.notStrictEqual(auroraTerm.cursor, termTheme.cursor, 'xterm cursor tracks ambient accent color');

  env.win.__agAmbientTheme.onUpstreamThemeApplied('dark', 'Dracula', {});
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), null, 'fast-glass attr cleared on disable');
  assert.strictEqual(env.win.__agAmbientTheme.getTerminalTheme(), null, 'xterm theme reverts to stock null when disabled');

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

// 6. Swarm Board & MCP App sidecar-iframe postMessage theme synchronization.
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  const posted = [];
  const iframe = env.doc.createElement('iframe');
  iframe.setAttribute('data-testid', 'sidecar-iframe');
  iframe.contentWindow = { postMessage(msg, origin) { posted.push({ msg, origin }); } };
  env.doc.body.appendChild(iframe);

  // Disabled -> getSidecarThemePayload leaves upstream payload untouched.
  const stockPayload = { theme: 'Default Dark', themeType: 'dark', cssVariables: { '--background': '#101010' } };
  assert.strictEqual(env.win.__agAmbientTheme.getSidecarThemePayload(stockPayload), stockPayload);

  // Enabling Ambient Glass pushes theme-change to connected Swarm Board sidecar iframes.
  env.win.__agAmbientTheme.setState({ enabled: true, color: '#5B3CE6' });
  assert.ok(posted.length >= 1, 'sidecar iframe received theme-change on enable');
  const lastEnableMsg = posted[posted.length - 1].msg;
  assert.strictEqual(lastEnableMsg.type, 'theme-change');
  assert.strictEqual(lastEnableMsg.payload.theme, 'Ambient Glass');
  assert.strictEqual(lastEnableMsg.payload.cssVariables['--background'], 'rgba(4, 7, 16, 0.34)');
  assert.strictEqual(lastEnableMsg.payload.cssVariables['--content'], 'transparent');

  // Newly loaded sidecar iframe also receives Ambient Glass theme immediately on load event.
  posted.length = 0;
  env.doc.dispatchEvent({ type: 'load', target: iframe });
  assert.strictEqual(posted.length, 1, 'late-loaded sidecar iframe synced on load');
  assert.strictEqual(posted[0].msg.payload.theme, 'Ambient Glass');

  // Disabling Ambient Glass broadcasts restoration theme-change back to sidecar iframes.
  posted.length = 0;
  env.win.__agAmbientTheme.setEnabled(false);
  assert.strictEqual(posted.length, 1, 'sidecar iframe restored on disable');
  assert.notStrictEqual(posted[0].msg.payload.theme, 'Ambient Glass');
}
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node Ambient Glass runtime test failed: %v\n%s", err, string(out))
	}
}

func TestAmbientThemeLiveChromiumComputedStyles(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	candidates := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}
	var browserBin string
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			browserBin = p
			break
		}
	}
	if browserBin == "" {
		if p, err := exec.LookPath("google-chrome"); err == nil {
			browserBin = p
		} else if p, err := exec.LookPath("chromium"); err == nil {
			browserBin = p
		}
	}
	if browserBin == "" {
		t.Skip("no headless Chromium/Edge binary available on host")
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
const http = require('http');
const net = require('net');
const os = require('os');
const path = require('path');
const { spawn } = require('child_process');

const ROOT = process.env.AGY_REPO_ROOT;
const BROWSER = process.env.AGY_BROWSER_BIN;
const WEB_DIR = path.join(ROOT, 'web');
const DESKTOP_CSS = path.join(ROOT, 'desktop', 'assets', 'desktop-ergonomics.css');

function getFreePort() {
  return new Promise((res, rej) => {
    const s = net.createServer();
    s.listen(0, '127.0.0.1', () => {
      const p = s.address().port;
      s.close(() => res(p));
    });
    s.on('error', rej);
  });
}

function pageHtml(mode) {
  const isDesktop = mode === 'desktop';
  return '<!DOCTYPE html><html lang="en" class="dark"' +
    (isDesktop ? ' data-agy-desktop-platform="windows" data-agy-desktop-mode="true"' : '') +
    '><head><meta charset="utf-8"/><meta name="viewport" content="width=device-width, initial-scale=1"/>' +
    '<script>' +
    'window.__AG_HOST_THEME__="dark";window.__AG_SYSTEM_THEME__="dark";window.__AG_RESOLVED_THEME__="dark";' +
    'window.__AG_AMBIENT_THEME__={enabled:true,color:"#264AD9",glass:"balanced",glow:"rich"};' +
    (isDesktop
      ? 'window.Android={getTheme:()=>"dark",getSystemTheme:()=>"dark",desktopSetPref:()=>true,onVisualThemeChanged:()=>{}};'
      : 'window.Android={getTheme:()=>"dark",getSystemTheme:()=>"dark",performHapticFeedback:()=>{},onVisualThemeChanged:()=>{}};') +
    '</script>' +
    '<script src="/generated/boot/theme-bootstrap.js"></script>' +
    '<link rel="stylesheet" href="/jetbox.css"/>' +
    '<link rel="stylesheet" href="/compiled_tailwind.css"/>' +
    (isDesktop ? '<link rel="stylesheet" href="/__desktop/desktop-ergonomics.css"/>' : '') +
    '</head><body data-agy-theme="gemini" class="dark theme-dark"><div id="root">' +
    '<div class="agy-shell">' +
      '<div data-testid="sidebar-split">' +
        '<div class="contents" style="--color-sidebar: var(--shell-canvas); --sidebar: var(--shell-canvas);">' +
          '<div id="desktop-sidebar-nav" role="navigation" class="h-full flex flex-col pb-2 bg-sidebar">' +
            '<div id="sidebar-top-nav" data-testid="sidebar-navigation-items"><button data-testid="new-conversation-button">New</button></div>' +
            '<div id="sidebar-mid-list" data-testid="conversation-list-sidebar" data-sidebar-scroll-container="true">' +
              '<div id="sidebar-sec-hdr" data-testid="section-header" class="group/section-header bg-sidebar">Projects</div>' +
            '</div>' +
            '<div id="sidebar-footer-wrap" class="bg-sidebar"><button data-testid="settings-button">Settings</button></div>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div data-testid="sidebar-popover-backdrop" style="pointer-events:none;opacity:0"></div>' +
      '<div role="dialog" aria-hidden="true" class="surface-opaque"><button data-testid="settings-button"></button></div>' +
      '<div class="agy-sheet">' +
        '<div data-testid="pane-title-bar"><button>Tab</button></div>' +
        '<div class="absolute right-0 z-50 flex items-center shrink-0">' +
          '<div id="aux-cluster-inner" class="relative flex items-center gap-1 bg-background"><button data-testid="toggle-aux-sidebar"></button></div>' +
          '<div data-testid="window-controls-reserve" class="bg-background"></div>' +
        '</div>' +
        '<div data-testid="conversation-view">' +
          '<div class="agy-teammate-bubble" style="--session-speaker-accent:#60A5FA">' +
            '<span class="agy-session-speaker-avatar">SM</span>' +
            '<span class="agy-session-speaker-name">@surface-mapper</span>' +
          '</div>' +
          '<div id="composer-bottom-fade" class="absolute bottom-0 z-10 pointer-events-none left-4" style="height:48px;background:linear-gradient(to top, var(--background), transparent)"></div>' +
          '<div id="tw-from-bg-fade" class="bg-gradient-to-t from-background to-transparent"></div>' +
          '<div id="hover-actions-bar" style="background:linear-gradient(to right, transparent 0%, var(--background) 30%)"><button>Copy</button></div>' +
          '<div class="surface-composer"><div class="surface-composer-card"><input id="comp-in" type="text"/></div></div>' +
        '</div>' +
        '<div id="plugins-page-wrap" class="flex-1 flex flex-col overflow-hidden h-full min-h-0 bg-background"></div>' +
      '</div>' +
    '</div>' +
    (isDesktop ? '<div id="agy-desktop-statusbar">Status</div>' : '') +
    '<div class="settings-modal-container agy-gem-settings-shell">' +
      '<div data-testid="settings-menu-drawer" class="agy-gem-settings-drawer"></div>' +
      '<div class="agy-gem-settings-pane">' +
        '<div class="agy-gem-settings-header"></div>' +
        '<div data-testid="settings-sidebar"><div class="sticky top-0"><div class="agy-field"><input data-testid="settings-search-input"/></div></div></div>' +
        '<div data-testid="settings-main-scroller"><div class="agy-upd-card"><span class="agy-upd-pill">Up to date</span></div></div>' +
      '</div>' +
    '</div>' +
    '<div class="agy-cat-backdrop" id="cat-bd"><div class="agy-cat-modal" id="cat-modal">' +
      '<div class="agy-sheet-handle" id="cat-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-cat-shell"><div class="agy-cat-header">Catalogue</div><div class="agy-cat-body"><div class="agy-cat-card">Item</div></div><div class="agy-cat-footer">Footer</div></div>' +
    '</div></div>' +
    '<div class="agy-remote-backdrop" id="rem-bd"><div class="agy-remote-modal" id="rem-modal">' +
      '<div class="agy-sheet-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-remote-header">Remote</div><div class="agy-remote-body"><div class="agy-remote-byok-card">BYOK</div><div class="agy-remote-card">Host</div></div>' +
    '</div></div>' +
    '<div class="agy-ai-backdrop" id="ai-bd"><div class="agy-ai-modal" id="ai-modal">' +
      '<div class="agy-sheet-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-ai-shell"><div class="agy-ai-header">AI</div><div class="agy-ai-body"><div class="agy-ai-section">Config</div></div><div class="agy-ai-footer">Save</div></div>' +
    '</div></div>' +
    '<div class="agy-ga-backdrop" id="ga-bd"><div class="agy-ga-modal" id="ga-modal">' +
      '<div class="agy-sheet-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-ga-header">Google</div><div class="agy-ga-body"><div class="agy-ga-card">Account</div></div><div class="agy-ga-footer">Done</div>' +
    '</div></div>' +
    '<div id="picker-overlay" class="agy-overlay surface-glass" data-popover-popup=""><div data-testid="model-selector-panel"><div role="separator" id="picker-sep"></div></div></div>' +
    '<div id="orch-overlay" class="agy-overlay"><div data-testid="orchestrator-picker-row"></div></div>' +
    '<div id="effort-overlay" class="agy-overlay"><div data-testid="orchestrator-picker-effort"></div></div>' +
    '<div id="quota-overlay" class="agy-overlay"><div data-testid="model-quota-panel"></div></div>' +
    '<div id="leaf-popover" data-popover-popup="">Leaf Popover</div>' +
    '</div>' +
    '<script src="/generated/patches/gemini_ui.js"></script>' +
    '<script src="/generated/patches/web_optimizations.js"></script>' +
    '<script src="/generated/patches/app_updates.js"></script>' +
    '<script src="/generated/patches/ambient_theme.js"></script>' +
    '<script src="/__lazy_modal_styles.js"></script>' +
    '<script>' +
    'if (typeof window.__agAttachSwipeDismiss === "function") {' +
      'window.__agAttachSwipeDismiss(document.getElementById("cat-bd"), document.getElementById("cat-modal"), function(){}, {});' +
      'window.__agAttachSwipeDismiss(document.getElementById("rem-bd"), document.getElementById("rem-modal"), function(){}, {});' +
      'window.__agAttachSwipeDismiss(document.getElementById("ai-bd"), document.getElementById("ai-modal"), function(){}, {});' +
      'window.__agAttachSwipeDismiss(document.getElementById("ga-bd"), document.getElementById("ga-modal"), function(){}, {});' +
    '}' +
    '</script>' +
    '</body></html>';
}

(async () => {
  const lazyModalStylesJs = [
    path.join(ROOT, 'web/src/patches/catalogue/styles.js'),
    path.join(ROOT, 'web/src/patches/remote_desktop/styles.js'),
    path.join(ROOT, 'web/src/patches/ai_models_menu/styles.js'),
    path.join(ROOT, 'web/src/patches/google_accounts/styles.js')
  ].map((f) => fs.readFileSync(f, 'utf8')).join('\n') +
    '\nensureCatalogueStyles();ensureRemoteStyles();ensureStyles();ensureGaStyles();\n';
  const srv = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://127.0.0.1');
    if (u.pathname === '/test') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(pageHtml(u.searchParams.get('mode') || 'android'));
      return;
    }
    if (u.pathname === '/__lazy_modal_styles.js') {
      res.writeHead(200, { 'Content-Type': 'application/javascript; charset=utf-8' });
      res.end(lazyModalStylesJs);
      return;
    }
    if (u.pathname === '/__desktop/desktop-ergonomics.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      res.end(fs.readFileSync(DESKTOP_CSS));
      return;
    }
    const full = path.resolve(WEB_DIR, u.pathname.replace(/^\/+/, ''));
    if (!full.startsWith(path.resolve(WEB_DIR)) || !fs.existsSync(full) || fs.statSync(full).isDirectory()) {
      res.writeHead(404); res.end(); return;
    }
    const ct = full.endsWith('.css') ? 'text/css' : (full.endsWith('.js') ? 'application/javascript' : 'application/octet-stream');
    res.writeHead(200, { 'Content-Type': ct });
    res.end(fs.readFileSync(full));
  });
  await new Promise((r) => srv.listen(0, '127.0.0.1', r));
  const httpPort = srv.address().port;
  const debugPort = await getFreePort();
  const profileDir = fs.mkdtempSync(path.join(os.tmpdir(), 'agy-amb-cdp-'));

  const proc = spawn(BROWSER, [
    '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
    '--disable-extensions', '--disable-background-networking', '--disable-sync', '--mute-audio',
    '--remote-debugging-port=' + debugPort, '--user-data-dir=' + profileDir, 'about:blank'
  ], { stdio: 'ignore' });

  try {
    let pageInfo = null;
    for (let i = 0; i < 200; i++) {
      if (proc.exitCode !== null) break;
      try {
        const list = await fetch('http://127.0.0.1:' + debugPort + '/json/list').then(r => r.json());
        pageInfo = list.find(t => t.type === 'page' && t.webSocketDebuggerUrl);
        if (pageInfo) break;
      } catch (_) {}
      await new Promise(r => setTimeout(r, 150));
    }
    assert.ok(pageInfo, 'connected to headless Chromium CDP target');
    const ws = new WebSocket(pageInfo.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.addEventListener('open', res, { once: true }); ws.addEventListener('error', rej, { once: true }); });
    let id = 0;
    const pending = new Map();
    ws.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data));
      if (m.id && pending.has(m.id)) {
        const p = pending.get(m.id); pending.delete(m.id);
        if (m.error) p.rej(new Error(m.error.message)); else p.res(m.result);
      }
    });
    const send = (method, params = {}) => new Promise((res, rej) => {
      const reqId = ++id; pending.set(reqId, { res, rej });
      ws.send(JSON.stringify({ id: reqId, method, params }));
    });
    await send('Page.enable');
    await send('Runtime.enable');
    await send('Emulation.setFocusEmulationEnabled', { enabled: true });

    const evalJs = async (expr) => {
      const r = await send('Runtime.evaluate', { returnByValue: true, expression: expr });
      if (r.exceptionDetails) {
        throw new Error('Runtime.evaluate exception: ' + JSON.stringify(r.exceptionDetails));
      }
      return r.result && r.result.value;
    };
    const navigateAndWaitReady = async (url) => {
      await send('Page.navigate', { url });
      for (let i = 0; i < 80; i++) {
        try {
          const ready = await evalJs('Boolean(document.readyState === "complete" && window.__agAmbientTheme && document.getElementById("leaf-popover"))');
          if (ready) return;
        } catch (_) {}
        await new Promise(r => setTimeout(r, 125));
      }
      throw new Error('Timed out waiting for page ready: ' + url);
    };

    // 1. Android 390x844 computed-style verification
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await navigateAndWaitReady('http://127.0.0.1:' + httpPort + '/test?mode=android');

    const android = await evalJs('(() => {' +
        'const cs = (s, p) => getComputedStyle(document.querySelector(s), p || null);' +
        'const bf = (s) => { const c = cs(s); return (c.backdropFilter && c.backdropFilter !== "none") ? c.backdropFilter : ((c.webkitBackdropFilter && c.webkitBackdropFilter !== "none") ? c.webkitBackdropFilter : "none"); };' +
        'let blurredCount = 0;' +
        'for (const el of document.querySelectorAll("*")) {' +
          'const c = getComputedStyle(el);' +
          'if ((c.backdropFilter && c.backdropFilter !== "none") || (c.webkitBackdropFilter && c.webkitBackdropFilter !== "none")) blurredCount++;' +
        '}' +
        'return {' +
          'fast: document.documentElement.getAttribute("data-agy-ambient-fast"),' +
          'blurredCount,' +
          'titleBarBg: cs("[data-testid=\\"pane-title-bar\\"]").backgroundColor,' +
          'auxClusterBg: cs("#aux-cluster-inner").backgroundColor,' +
          'winReserveBg: cs("[data-testid=\\"window-controls-reserve\\"]").backgroundColor,' +
          'leftDrawerVis: cs("[data-testid=\\"sidebar-popover-backdrop\\"] + div[role=\\"dialog\\"]").visibility,' +
          'leftDrawerAfterOp: cs("[data-testid=\\"sidebar-popover-backdrop\\"] + div[role=\\"dialog\\"]", "::after").opacity,' +
          'settingsDrawerVis: cs("[data-testid=\\"settings-menu-drawer\\"]").visibility,' +
          'settingsDrawerOp: cs("[data-testid=\\"settings-menu-drawer\\"]").opacity,' +
          'speakerAvatarShadow: cs(".agy-session-speaker-avatar").boxShadow,' +
          'updPillBg: cs(".agy-upd-pill").backgroundColor,' +
          'composerBlur: bf(".surface-composer"),' +
          'leafPopoverBlur: bf("#leaf-popover"),' +
          'composerFadeImg: cs("#composer-bottom-fade").backgroundImage,' +
          'composerFadeOp: cs("#composer-bottom-fade").opacity,' +
          'twFadeImg: cs("#tw-from-bg-fade").backgroundImage,' +
          'hoverBarImg: cs("#hover-actions-bar").backgroundImage,' +
          'hoverBarOp: cs("#hover-actions-bar").opacity,' +
          'pluginsPageBg: cs("#plugins-page-wrap").backgroundColor,' +
          'catModalBg: cs("#cat-modal").backgroundColor,' +
          'catModalImg: cs("#cat-modal").backgroundImage,' +
          'catShieldDisp: cs("#cat-modal > .agy-swipe-card-shield").display,' +
          'catHandleBg: cs("#cat-handle").backgroundColor,' +
          'catShellBg: cs("#cat-modal .agy-cat-shell").backgroundColor,' +
          'catHeaderBg: cs("#cat-modal .agy-cat-header").backgroundColor,' +
          'catBodyBg: cs("#cat-modal .agy-cat-body").backgroundColor,' +
          'catFooterBg: cs("#cat-modal .agy-cat-footer").backgroundColor,' +
          'catCardBg: cs("#cat-modal .agy-cat-card").backgroundColor,' +
          'remModalBg: cs("#rem-modal").backgroundColor,' +
          'remModalImg: cs("#rem-modal").backgroundImage,' +
          'remHeaderBg: cs("#rem-modal .agy-remote-header").backgroundColor,' +
          'remBodyBg: cs("#rem-modal .agy-remote-body").backgroundColor,' +
          'remByokBg: cs("#rem-modal .agy-remote-byok-card").backgroundColor,' +
          'aiModalBg: cs("#ai-modal").backgroundColor,' +
          'aiModalImg: cs("#ai-modal").backgroundImage,' +
          'aiHeaderBg: cs("#ai-modal .agy-ai-header").backgroundColor,' +
          'aiBodyBg: cs("#ai-modal .agy-ai-body").backgroundColor,' +
          'aiFooterBg: cs("#ai-modal .agy-ai-footer").backgroundColor,' +
          'aiSectionBg: cs("#ai-modal .agy-ai-section").backgroundColor,' +
          'gaModalBg: cs("#ga-modal").backgroundColor,' +
          'gaModalImg: cs("#ga-modal").backgroundImage,' +
          'gaHeaderBg: cs("#ga-modal .agy-ga-header").backgroundColor,' +
          'gaBodyBg: cs("#ga-modal .agy-ga-body").backgroundColor,' +
          'gaCardBg: cs("#ga-modal .agy-ga-card").backgroundColor' +
        '};' +
      '})()');

    assert.strictEqual(android.fast, 'true', 'Android activates fast-glass');
    assert.strictEqual(android.blurredCount, 0, 'Android fast-glass MUST have strictly blurredCount === 0 across entire DOM');
    assert.strictEqual(android.titleBarBg, 'rgba(4, 7, 18, 0.42)', 'pane-title-bar gets translucent glass header tint');
    assert.strictEqual(android.auxClusterBg, 'rgba(0, 0, 0, 0)', 'top-right aux cluster wrapper is transparent (not opaque #03050C)');
    assert.strictEqual(android.winReserveBg, 'rgba(0, 0, 0, 0)', 'window-controls-reserve is transparent');
    assert.strictEqual(android.leftDrawerVis, 'hidden', 'closed portrait left drawer hidden');
    assert.strictEqual(android.leftDrawerAfterOp, '0', 'portrait drawer ::after black fade neutralized');
    assert.strictEqual(android.settingsDrawerVis, 'hidden', 'closed portrait settings drawer hidden');
    assert.strictEqual(android.settingsDrawerOp, '0', 'closed portrait settings drawer opacity 0');
    assert.ok(android.speakerAvatarShadow && android.speakerAvatarShadow !== 'none', 'Swarm speaker avatar styled');
    assert.ok(android.updPillBg.startsWith('rgba(') && !android.updPillBg.includes('128, 128, 128'), 'Obtainium updates pill tinted');
    assert.strictEqual(android.composerBlur, 'none', 'zero composer blur on Android');
    assert.strictEqual(android.leafPopoverBlur, 'none', 'zero popover blur on Android fast-glass');
    assert.strictEqual(android.composerFadeImg, 'none', 'upstream 48px black composer bottom fade neutralized');
    assert.strictEqual(android.composerFadeOp, '0', 'upstream composer bottom fade opacity 0');
    assert.strictEqual(android.twFadeImg, 'none', 'Tailwind from-background fade neutralized');
    assert.strictEqual(android.hoverBarImg, 'none', 'hover action bar inline var(--background) gradient neutralized');
    assert.strictEqual(android.hoverBarOp, '1', 'hover action bar remains visible for interactive buttons');
    assert.strictEqual(android.pluginsPageBg, 'rgba(0, 0, 0, 0)', 'Plugins/Customizations bg-background shell transparent');
    // Request 2: All 4 modals match Settings Ambient Glass 1:1 even after lazy <style> + swipe-card-shield injection!
    for (const [label, bg, img] of [
      ['Catalogue modal', android.catModalBg, android.catModalImg],
      ['Remote Desktop modal', android.remModalBg, android.remModalImg],
      ['AI Models modal', android.aiModalBg, android.aiModalImg],
      ['Google Accounts modal', android.gaModalBg, android.gaModalImg]
    ]) {
      assert.strictEqual(bg, 'rgb(3, 5, 12)', label + ' outer canvas must be opaque #03050C (zero handle bleed)');
      assert.ok(img && img.includes('radial-gradient('), label + ' must carry --agy-amb-canvas-bg radial ambient glow');
    }
    assert.strictEqual(android.catShieldDisp, 'none', 'swipe-card-shield hidden under Ambient Glass (no #1e1f20 gray box)');
    assert.strictEqual(android.catHandleBg, 'rgba(0, 0, 0, 0)', 'sheet drag handle transparent over modal glow');
    for (const [label, val] of [
      ['cat-shell', android.catShellBg], ['cat-header', android.catHeaderBg], ['cat-body', android.catBodyBg], ['cat-footer', android.catFooterBg],
      ['rem-header', android.remHeaderBg], ['rem-body', android.remBodyBg],
      ['ai-header', android.aiHeaderBg], ['ai-body', android.aiBodyBg], ['ai-footer', android.aiFooterBg],
      ['ga-header', android.gaHeaderBg], ['ga-body', android.gaBodyBg]
    ]) {
      assert.strictEqual(val, 'rgba(0, 0, 0, 0)', label + ' must be transparent (zero opaque #1e1f20 gray)');
    }
    for (const [label, val] of [
      ['cat-card', android.catCardBg], ['rem-byok-card', android.remByokBg], ['ai-section', android.aiSectionBg], ['ga-card', android.gaCardBg]
    ]) {
      assert.strictEqual(val, 'rgba(255, 255, 255, 0.055)', label + ' matches Settings Ambient Glass glassy card');
    }

    // 2. Windows Desktop 1440x900 computed-style verification (with desktop-ergonomics.css loaded!)
    await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await navigateAndWaitReady('http://127.0.0.1:' + httpPort + '/test?mode=desktop');

    const desktop = await evalJs('(() => {' +
        'const cs = (s, p) => getComputedStyle(document.querySelector(s), p || null);' +
        'const bf = (s, p) => { const c = cs(s, p); return (c.backdropFilter && c.backdropFilter !== "none") ? c.backdropFilter : ((c.webkitBackdropFilter && c.webkitBackdropFilter !== "none") ? c.webkitBackdropFilter : "none"); };' +
        'const compEl = document.querySelector(".surface-composer");' +
        'compEl.style.setProperty("transition", "none", "important");' +
        'const restingBorder = cs(".surface-composer").borderColor;' +
        'document.getElementById("comp-in").focus();' +
        'const focusedBorder = cs(".surface-composer").borderColor;' +
        'const res = {' +
          'fast: document.documentElement.getAttribute("data-agy-ambient-fast"),' +
          'pickerBg: cs("#picker-overlay").backgroundColor,' +
          'pickerSelfBlur: bf("#picker-overlay"),' +
          'pickerBeforeBg: cs("#picker-overlay", "::before").backgroundColor,' +
          'pickerBeforeBlur: bf("#picker-overlay", "::before"),' +
          'orchBg: cs("#orch-overlay").backgroundColor,' +
          'effortBg: cs("#effort-overlay").backgroundColor,' +
          'quotaBg: cs("#quota-overlay").backgroundColor,' +
          'panelBg: cs("[data-testid=\\"model-selector-panel\\"]").backgroundColor,' +
          'quotaInnerBg: cs("[data-testid=\\"model-quota-panel\\"]").backgroundColor,' +
          'sepBg: cs("#picker-sep").backgroundColor,' +
          'leafPopoverBlur: bf("#leaf-popover"),' +
          'settingsSidebarBg: cs("[data-testid=\\"settings-sidebar\\"]").backgroundColor,' +
          'settingsStickyBg: cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundColor,' +
          'desktopNavBg: cs("#desktop-sidebar-nav").backgroundColor,' +
          'desktopNavBorderR: cs("#desktop-sidebar-nav").borderRightWidth,' +
          'desktopMidListBg: cs("#sidebar-mid-list").backgroundColor,' +
          'desktopMidListImg: cs("#sidebar-mid-list").backgroundImage,' +
          'desktopMidListBorderR: cs("#sidebar-mid-list").borderRightStyle,' +
          'desktopSecHdrBg: cs("#sidebar-sec-hdr").backgroundColor,' +
          'desktopFooterBg: cs("#sidebar-footer-wrap").backgroundColor,' +
          'statusBarBg: cs("#agy-desktop-statusbar").backgroundColor,' +
          'statusBarImg: cs("#agy-desktop-statusbar").backgroundImage,' +
          'composerFadeImg: cs("#composer-bottom-fade").backgroundImage,' +
          'catModalBg: cs("#cat-modal").backgroundColor,' +
          'catModalImg: cs("#cat-modal").backgroundImage,' +
          'composerBg: cs(".surface-composer").backgroundColor,' +
          'restingBorder,' +
          'focusedBorder' +
        '};' +
        'window.__agAmbientTheme.setEnabled(false);' +
        'res.disabledPickerBg = cs("#picker-overlay").backgroundColor;' +
        'return res;' +
      '})()');

    assert.strictEqual(desktop.fast, null, 'Desktop does not set fast-glass');
    assert.strictEqual(desktop.pickerBg, 'rgba(0, 0, 0, 0)', 'Desktop Model Picker .agy-overlay must be transparent (not opaque #1E2024)');
    assert.strictEqual(desktop.pickerSelfBlur, 'none', 'Desktop .agy-overlay wrapper keeps backdrop-filter:none for flyout escaping');
    assert.ok(desktop.pickerBeforeBg.startsWith('rgba('), 'Desktop .agy-overlay::before renders translucent ambient glass');
    assert.ok(desktop.pickerBeforeBlur.includes('blur(12px)'), 'Desktop .agy-overlay::before applies modest 12px blur: ' + desktop.pickerBeforeBlur);
    assert.strictEqual(desktop.orchBg, 'rgba(0, 0, 0, 0)', 'Desktop Orchestrator submenu .agy-overlay transparent');
    assert.strictEqual(desktop.effortBg, 'rgba(0, 0, 0, 0)', 'Desktop Effort submenu .agy-overlay transparent');
    assert.strictEqual(desktop.quotaBg, 'rgba(0, 0, 0, 0)', 'Desktop Quota .agy-overlay transparent');
    assert.strictEqual(desktop.panelBg, 'rgba(0, 0, 0, 0)', 'model-selector-panel transparent');
    assert.strictEqual(desktop.quotaInnerBg, 'rgba(0, 0, 0, 0)', 'model-quota-panel transparent');
    assert.strictEqual(desktop.sepBg, 'rgba(255, 255, 255, 0.11)', 'Desktop separator uses translucent hairline, not #2E323A');
    assert.ok(desktop.leafPopoverBlur.includes('blur(12px)'), 'Desktop standalone [data-popover-popup] gets 12px blur: ' + desktop.leafPopoverBlur);
    assert.strictEqual(desktop.settingsSidebarBg, 'rgba(5, 8, 18, 0.46)', 'Desktop settings-sidebar is translucent glass, not opaque #080A11');
    assert.strictEqual(desktop.settingsStickyBg, 'rgba(0, 0, 0, 0)', 'Desktop settings-sidebar .sticky.top-0 is transparent');
    assert.ok(desktop.desktopNavBg.startsWith('rgba(7, 10, 22,'), 'Desktop sidebar [role=navigation] renders unified full-height glass rail: ' + desktop.desktopNavBg);
    assert.strictEqual(desktop.desktopNavBorderR, '1px', 'Desktop sidebar [role=navigation] owns continuous full-height 1px right border');
    assert.strictEqual(desktop.desktopMidListBg, 'rgba(0, 0, 0, 0)', 'Inner conversation-list-sidebar is transparent (zero 4-band belang)');
    assert.strictEqual(desktop.desktopMidListImg, 'none', 'Inner conversation-list-sidebar has no separate gradient seam');
    assert.strictEqual(desktop.desktopMidListBorderR, 'none', 'Inner conversation-list-sidebar has no broken mid-height right border');
    assert.strictEqual(desktop.desktopSecHdrBg, 'rgba(0, 0, 0, 0)', 'Sidebar section-header is transparent');
    assert.strictEqual(desktop.desktopFooterBg, 'rgba(0, 0, 0, 0)', 'Sidebar bottom Settings wrapper is transparent');
    assert.strictEqual(desktop.statusBarBg, 'rgba(4, 7, 18, 0.42)', 'Desktop statusbar matches pane-title-bar translucent glass tint');
    assert.strictEqual(desktop.statusBarImg, 'none', 'Desktop statusbar has no mismatched bright blue gradient strip');
    assert.strictEqual(desktop.composerFadeImg, 'none', 'Desktop composer bottom black stripe neutralized');
    assert.strictEqual(desktop.catModalBg, 'rgb(3, 5, 12)', 'Desktop Catalogue modal matches Settings obsidian base');
    assert.ok(desktop.catModalImg && desktop.catModalImg.includes('radial-gradient('), 'Desktop Catalogue modal carries radial ambient glow');
    assert.ok(desktop.composerBg.startsWith('rgba('), 'Desktop composer is translucent glass');
    assert.notStrictEqual(desktop.focusedBorder, desktop.restingBorder, 'Desktop composer focus-within updates border');
    assert.notStrictEqual(desktop.focusedBorder, 'rgba(138, 180, 248, 0.4)', 'Desktop composer focus-within uses Ambient accent border, not Default Dark');
    assert.strictEqual(desktop.disabledPickerBg, 'rgb(30, 32, 36)', 'Disabling Ambient Glass restores Default Dark #1E2024 on Desktop');

    ws.close();
  } finally {
    proc.kill();
    srv.close();
    try { fs.rmSync(profileDir, { recursive: true, force: true }); } catch (_) {}
  }
})().catch((e) => { console.error(e); process.exit(1); });
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot, "AGY_BROWSER_BIN="+browserBin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Live Chromium Ambient Glass computed-style audit failed: %v\n%s", err, string(out))
	}
}

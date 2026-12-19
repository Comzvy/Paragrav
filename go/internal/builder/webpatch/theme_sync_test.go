package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestThemeSyncBehavioralReconciliation(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH: %v", err)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "web", "src", "patches", "theme_sync", "notify.js")); err != nil {
		t.Skipf("theme_sync source not found: %v", err)
	}

	script := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const assert = require('assert');

const root = process.env.REPO_ROOT;
const boot = fs.readFileSync(path.join(root, 'web/src/boot/theme-bootstrap.js'), 'utf8');
const parts = [
  'web/src/patches/theme_sync/config.js',
  'web/src/patches/theme_sync/resolve.js',
  'web/src/patches/theme_sync/notify.js',
  'web/src/patches/theme_sync/install.js',
  'web/src/patches/theme_sync/public-api.js'
];
const bundle = '(function(){\n' + parts.map(p => fs.readFileSync(path.join(root, p), 'utf8')).join('\n') + '\n})();\n';

new vm.Script(boot, { filename: 'theme-bootstrap.js' });
new vm.Script(bundle, { filename: 'theme_sync.js' });

function makeClassList(initial, onMutate) {
  const set = new Set(initial || []);
  return {
    contains: (c) => set.has(c),
    add: (...cs) => { let ch = false; cs.forEach(c => { if (!set.has(c)) { set.add(c); ch = true; } }); if (ch && onMutate) onMutate(); },
    remove: (...cs) => { let ch = false; cs.forEach(c => { if (set.has(c)) { set.delete(c); ch = true; } }); if (ch && onMutate) onMutate(); },
    toggle: (c, force) => {
      const want = force === undefined ? !set.has(c) : Boolean(force);
      if (want && !set.has(c)) { set.add(c); if (onMutate) onMutate(); }
      else if (!want && set.has(c)) { set.delete(c); if (onMutate) onMutate(); }
    }
  };
}

function makeEnv(opts) {
  const observers = [];
  const attrs = new Map();
  let now = 10000;
  const timers = new Map();
  let nextTimerId = 1;
  const notifyObservers = (target) => {
    for (const ob of observers) {
      if (ob.targets.includes(target)) ob.cb([]);
    }
  };
  const docEl = {
    style: { colorScheme: '', setProperty() {}, removeProperty() {} },
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    setAttribute: (k, v) => { attrs.set(k, String(v)); notifyObservers(docEl); },
    removeAttribute: (k) => { attrs.delete(k); notifyObservers(docEl); }
  };
  docEl.classList = makeClassList(opts.htmlClasses || [], () => notifyObservers(docEl));
  const body = { style: {} };
  body.classList = makeClassList(opts.bodyClasses || [], () => notifyObservers(body));
  const doc = { readyState: 'complete', documentElement: docEl, body, addEventListener() {} };
  const calls = [];
  let nativeTheme = opts.nativeTheme || 'light';
  let systemTheme = opts.systemTheme || 'light';
  const win = {
    document: doc,
    location: { search: opts.search || '' },
    __AG_HOST_THEME__: opts.hostTheme || 'system',
    __AG_SYSTEM_THEME__: systemTheme,
    __AG_RESOLVED_THEME__: nativeTheme,
    __AG_AMBIENT_THEME__: opts.nativeAmbient,
    __AG_NATIVE_BRIDGE_TOKEN__: 'tok-test',
    Android: {
      getTheme: () => nativeTheme,
      getSystemTheme: () => systemTheme,
      onVisualThemeChanged: (tok, t) => { calls.push(['onVisualThemeChanged', tok, t]); nativeTheme = t; }
    },
    MutationObserver: class {
      constructor(cb) { this.cb = cb; this.targets = []; observers.push(this); }
      observe(target) { this.targets.push(target); }
    },
    URLSearchParams,
    Date: { now: () => now },
    addEventListener() {},
    setTimeout(fn, ms) {
      const id = nextTimerId++;
      timers.set(id, { fn, at: now + (ms || 0) });
      return id;
    },
    clearTimeout(id) { timers.delete(id); }
  };
  win.window = win;
  const ctx = vm.createContext(win);
  vm.runInContext(boot, ctx, { filename: 'theme-bootstrap.js' });
  vm.runInContext(bundle, ctx, { filename: 'theme_sync.js' });
  return {
    win, docEl, body, calls,
    setNativeTheme: (t) => { nativeTheme = t; win.__AG_RESOLVED_THEME__ = t; },
    setSystemTheme: (t) => { systemTheme = t; win.__AG_SYSTEM_THEME__ = t; },
    advance(ms) {
      now += ms;
      for (const [id, t] of Array.from(timers.entries())) {
        if (t.at <= now) { timers.delete(id); t.fn(); }
      }
    }
  };
}

// 1. Pre-React startup without body.theme-* paints <html> but does NOT push speculative fallback to native.
{
  const env = makeEnv({ hostTheme: 'dark', nativeTheme: 'dark', systemTheme: 'light', bodyClasses: [] });
  assert.strictEqual(env.docEl.classList.contains('dark'), true);
  assert.strictEqual(env.calls.length, 0);
  env.body.classList.add('theme-light');
  assert.strictEqual(env.docEl.classList.contains('light'), true);
  env.advance(100);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'light']]);
}

// 2. Pinned Light on Light OS -> OS flips to Dark: settles and reconciles native back to light.
{
  const env = makeEnv({ hostTheme: 'system', nativeTheme: 'light', systemTheme: 'light', bodyClasses: ['theme-light'] });
  env.calls.length = 0;
  env.setSystemTheme('dark');
  env.setNativeTheme('dark');
  env.win.__agOnSystemThemeChanged();
  assert.strictEqual(env.calls.length, 0);
  env.body.classList.add('agy-gem-topbar-scrolled');
  env.advance(100);
  assert.strictEqual(env.calls.length, 0);
  env.advance(70);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'light']]);
  env.calls.length = 0;
  env.win.__agThemeSync.sync();
  assert.strictEqual(env.calls.length, 0);
}

// 3. System mode (not pinned) Dark -> OS flips to Light: waits for React body class update without pushing stale dark.
{
  const env = makeEnv({ hostTheme: 'system', nativeTheme: 'dark', systemTheme: 'dark', bodyClasses: ['theme-dark'] });
  env.calls.length = 0;
  env.setSystemTheme('light');
  env.setNativeTheme('light');
  env.win.__agOnSystemThemeChanged();
  assert.strictEqual(env.calls.length, 0);
  env.advance(16);
  env.body.classList.remove('theme-dark');
  env.body.classList.add('theme-light');
  env.advance(100);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'light']]);
  env.calls.length = 0;
  env.advance(200);
  assert.strictEqual(env.calls.length, 0);
}

// 4. Ambient Glass Night & Light mode mutations toggle native dark/light without redundant bridge spam.
{
  const env = makeEnv({ hostTheme: 'system', nativeTheme: 'light', systemTheme: 'light', bodyClasses: ['theme-light'] });
  env.calls.length = 0;
  env.docEl.setAttribute('data-agy-ambient', 'true');
  env.advance(100);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'dark']]);
  env.calls.length = 0;
  env.docEl.setAttribute('data-agy-ambient-mode', 'light');
  env.advance(100);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'light']]);
  env.calls.length = 0;
  env.docEl.setAttribute('data-agy-ambient-mode', 'dark');
  env.advance(100);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'dark']]);
  env.setNativeTheme('light');
  env.calls.length = 0;
  env.win.__agThemeSync.sync();
  assert.strictEqual(env.calls.length, 0);
  env.docEl.removeAttribute('data-agy-ambient');
  env.docEl.removeAttribute('data-agy-ambient-mode');
  env.advance(100);
  assert.deepStrictEqual(env.calls, [['onVisualThemeChanged', 'tok-test', 'light']]);
}

// 5. Ambient Glass Light mode cold boot sets html.light + colorScheme=light + breathe attr (zero dark flash).
{
  const env = makeEnv({
    hostTheme: 'dark',
    nativeTheme: 'light',
    systemTheme: 'dark',
    bodyClasses: [],
    nativeAmbient: { enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich', mode: 'light', breathe: true }
  });
  assert.strictEqual(env.docEl.getAttribute('data-agy-ambient'), 'true');
  assert.strictEqual(env.docEl.getAttribute('data-agy-ambient-mode'), 'light');
  assert.strictEqual(env.docEl.getAttribute('data-agy-ambient-breathe'), 'true');
  assert.strictEqual(env.docEl.classList.contains('light'), true);
  assert.strictEqual(env.docEl.classList.contains('dark'), false);
  assert.strictEqual(env.docEl.style.colorScheme, 'light');
  assert.strictEqual(env.win.__agThemeSync.getTheme(), 'light');
}

console.log('THEME_SYNC_BEHAVIORAL_OK');
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("theme_sync node behavioral test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "THEME_SYNC_BEHAVIORAL_OK") {
		t.Fatalf("expected THEME_SYNC_BEHAVIORAL_OK, got:\n%s", string(out))
	}
}

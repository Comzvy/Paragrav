package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEdgeToEdgeSafeBottomInsets(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH: %v", err)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	viewportPath := filepath.Join(repoRoot, "web", "src", "patches", "web_optimizations", "viewport.js")
	if _, err := os.Stat(viewportPath); err != nil {
		t.Skipf("viewport.js not found: %v", err)
	}

	script := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const assert = require('assert');

const root = process.env.REPO_ROOT;
const viewportSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/viewport.js'), 'utf8');

function runViewportEnv(opts) {
  const props = new Map();
  const attrs = new Map();
  if (opts.desktopPlatform) {
    attrs.set('data-agy-desktop-platform', opts.desktopPlatform);
  }
  const docEl = {
    style: {
      setProperty(k, v) { props.set(k, String(v)); },
      getPropertyValue(k) { return props.get(k) || ''; }
    },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    removeAttribute(k) { attrs.delete(k); }
  };
  const doc = {
    documentElement: docEl,
    body: {},
    visibilityState: 'visible',
    addEventListener() {}
  };
  const win = {
    document: doc,
    innerWidth: opts.width || 412,
    innerHeight: opts.height || 915,
    visualViewport: {
      width: opts.width || 412,
      height: opts.height || 915,
      addEventListener() {}
    },
    __AG_DESKTOP_PLATFORM__: opts.desktopPlatform,
    __AG_SAFE_INSETS__: opts.initialSafeInsets,
    addEventListener() {},
    setTimeout,
    clearTimeout
  };
  win.window = win;
  const ctx = vm.createContext(win);
  vm.runInContext(viewportSrc + '\ninstallViewport(window, document);\n', ctx, { filename: 'viewport.js' });
  return { win, props, attrs };
}

// 1. Android Gesture Navigation boot (24px CSS) -> 3-Button (48px) -> IME open (0px) -> IME close (24px)
{
  const env = runViewportEnv({ initialSafeInsets: { bottom: 24 } });
  assert.strictEqual(env.props.get('--agy-safe-bottom'), '24px', 'boot gesture nav sets --agy-safe-bottom');
  assert.strictEqual(env.attrs.get('data-agy-edge-bottom'), 'true', 'boot gesture nav sets data-agy-edge-bottom');

  env.win.__agSetSafeInsets({ bottom: 48 });
  assert.strictEqual(env.props.get('--agy-safe-bottom'), '48px', '3-button nav updates --agy-safe-bottom');
  assert.strictEqual(env.attrs.get('data-agy-edge-bottom'), 'true', '3-button nav keeps data-agy-edge-bottom');

  env.win.__agSetSafeInsets({ bottom: 0 });
  assert.strictEqual(env.props.get('--agy-safe-bottom'), '0px', 'IME open zeroes --agy-safe-bottom');
  assert.strictEqual(env.attrs.has('data-agy-edge-bottom'), false, 'IME open removes data-agy-edge-bottom');

  env.win.__agSetSafeInsets({ bottom: -16 });
  assert.strictEqual(env.props.get('--agy-safe-bottom'), '0px', 'negative inset clamped to 0px');
  assert.strictEqual(env.attrs.has('data-agy-edge-bottom'), false, 'negative inset keeps data-agy-edge-bottom absent');

  env.win.__agSetSafeInsets({ bottom: 23.6 });
  assert.strictEqual(env.props.get('--agy-safe-bottom'), '24px', 'fractional inset rounds cleanly');
  assert.strictEqual(env.attrs.get('data-agy-edge-bottom'), 'true', 'restoring nav inset re-enables data-agy-edge-bottom');
}

// 2. Windows Desktop host ignores safe bottom insets completely
{
  const env = runViewportEnv({ desktopPlatform: 'windows', initialSafeInsets: { bottom: 48 } });
  assert.strictEqual(env.props.has('--agy-safe-bottom'), false, 'Windows Desktop must not set --agy-safe-bottom at boot');
  assert.strictEqual(env.attrs.has('data-agy-edge-bottom'), false, 'Windows Desktop must not set data-agy-edge-bottom at boot');
  env.win.__agSetSafeInsets({ bottom: 48 });
  assert.strictEqual(env.props.has('--agy-safe-bottom'), false, 'Windows Desktop ignores dynamic __agSetSafeInsets');
}

// 3. Static CSS audit: every safe-area-inset-bottom rule across web/src/patches wraps var(--agy-safe-bottom, ...)
const styleFiles = [
  'web/src/patches/gemini_ui/composer.js',
  'web/src/patches/gemini_ui/drawer.js',
  'web/src/patches/gemini_ui/sheets.js',
  'web/src/patches/gemini_ui/surfaces.js',
  'web/src/patches/ai_models_menu/styles.js',
  'web/src/patches/catalogue/styles.js',
  'web/src/patches/google_accounts/styles.js',
  'web/src/patches/remote_desktop/styles.js',
  'web/src/patches/terminal_mobile/styles.js'
];
for (const rel of styleFiles) {
  const txt = fs.readFileSync(path.join(root, rel), 'utf8');
  assert.ok(txt.includes('--agy-safe-bottom'), rel + ' must reference --agy-safe-bottom');
  assert.ok(!/:has\s*\(/.test(txt), rel + ' must not contain :has()');
  // Every occurrence of env(safe-area-inset-bottom, 0px) must be wrapped in var(--agy-safe-bottom, ...)
  const matches = txt.match(/env\(safe-area-inset-bottom[^)]*\)/g) || [];
  for (const m of matches) {
    const wrapped = 'var(--agy-safe-bottom, ' + m + ')';
    assert.ok(txt.includes(wrapped), rel + ' has unwrapped ' + m);
  }
}

console.log('EDGE_TO_EDGE_SAFE_BOTTOM_OK');
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("edge-to-edge safe bottom test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "EDGE_TO_EDGE_SAFE_BOTTOM_OK") {
		t.Fatalf("unexpected test output:\n%s", string(out))
	}
}

package builder

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"agy/internal/builder/webpatch"
)

func repoRootForTest(t *testing.T) string {
	t.Helper()
	root, err := ResolveProjectRoot("")
	if err != nil {
		t.Fatalf("ResolveProjectRoot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "config", "app.env")); err != nil {
		t.Fatalf("config/app.env not found under %s: %v", root, err)
	}
	return root
}

func TestUpstreamLockConsistencyAndSync(t *testing.T) {
	root := repoRootForTest(t)

	// 1. Live repository must have zero drift against config/upstream.lock.json.
	lock, drifts, err := VerifyUpstreamConsistency(root)
	if err != nil {
		t.Fatalf("VerifyUpstreamConsistency failed: %v", err)
	}
	if len(drifts) > 0 {
		var msgs []string
		for _, d := range drifts {
			msgs = append(msgs, d.String())
		}
		t.Fatalf("upstream.lock.json drift detected (%d):\n  %s", len(drifts), strings.Join(msgs, "\n  "))
	}

	// 2. ResolvePatchedTargetSHA must read directly from upstream.lock.json.
	fullSHA, err := ResolvePatchedTargetSHA(root, false)
	if err != nil || fullSHA != lock.LinuxArm64.PatchedFullSHA256 {
		t.Fatalf("ResolvePatchedTargetSHA(full) = (%q, %v), want %q", fullSHA, err, lock.LinuxArm64.PatchedFullSHA256)
	}
	noBypassSHA, err := ResolvePatchedTargetSHA(root, true)
	if err != nil || noBypassSHA != lock.LinuxArm64.PatchedNoBypassSHA256 {
		t.Fatalf("ResolvePatchedTargetSHA(noBypass) = (%q, %v), want %q", noBypassSHA, err, lock.LinuxArm64.PatchedNoBypassSHA256)
	}

	// 3. Synthetic upgrade sync round-trip in an isolated temp repo.
	tmp := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if mkErr := os.MkdirAll(filepath.Dir(p), 0o755); mkErr != nil {
			t.Fatal(mkErr)
		}
		if wErr := os.WriteFile(p, []byte(content), 0o644); wErr != nil {
			t.Fatal(wErr)
		}
	}

	newLock := &UpstreamLock{
		SchemaVersion: 1,
		CoreVersion:   "2.43.0",
		BuildID:       "2.43.0-9999999999999999",
		BuildTag:      "go1.28-20270101-RC00",
		LinuxArm64: UpstreamLinuxArm64Spec{
			URL:                   "https://storage.googleapis.com/antigravity-public/antigravity-hub/2.43.0-9999999999999999/unsigned/language_server-linux-arm64",
			ArchiveFilename:       "language_server.tar.gz",
			ArchiveSHA256:         strings.Repeat("a", 64),
			BinaryFilename:        "language_server",
			PristineSHA256:        strings.Repeat("b", 64),
			PristineSize:          270000000,
			PatchedFullSHA256:     TargetSHAFull,
			PatchedNoBypassSHA256: TargetSHANoBypass,
		},
		WindowsX64: UpstreamWindowsX64Spec{
			CoreVersion: "2.43.0",
		},
	}
	if err := SaveUpstreamLock(tmp, newLock); err != nil {
		t.Fatalf("SaveUpstreamLock: %v", err)
	}
	mustWrite("config/app.env", "PKG=com.paragrav\nCORE_VERSION=2.42.0\n")
	mustWrite("modules/core/spec/version.env", "CORE_VERSION=2.42.0\nCORE_BUILD_TAG=go1.28-20261211-RC00\n")
	mustWrite("modules/core/spec/checksums.json", `{"archive":{"filename":"language_server.tar.gz","sha256":"`+strings.Repeat("0", 64)+`"},"binary":{"filename":"language_server","sha256":"`+strings.Repeat("1", 64)+`","size":100}}`)
	mustWrite("desktop/internal/config/paths.go", "package config\nconst CoreVersion = \"2.42.0\"\n")
	mustWrite("desktop/assets/desktop-ergonomics.js", "verRow.textContent = 'Version 1.0.0 (Core 2.42.0)';\n")
	mustWrite(".github/workflows/build-and-release.yml", "  LANGUAGE_SERVER_URL: 'https://storage.googleapis.com/old'\n")
	mustWrite("go/internal/runner/prepare.go", "package runner\nconst (\n\tTargetSHAFull = \""+strings.Repeat("0", 64)+"\"\n\tTargetSHANoBypass = \""+strings.Repeat("1", 64)+"\"\n)\n")
	mustWrite("README.md", "runs upstream Google Antigravity <code>language_server</code> (<code>v2.42.0</code>) natively\n")
	mustWrite(".github/SECURITY.md", "bundled/targeted with upstream `language_server` `v2.42.0`):\n| `v1.0.x` (Paragrav) | Android (ARM64) & Windows 11 Desktop (x64) | `v2.42.0` | Yes |\nStarting in upstream `language_server` `v2.42.0`, Google replaced...\n")
	mustWrite("site/index.html", "<span>Core v2.42.0</span>\n<code class=\"inline-code\">language_server v2.42.0</code>\n<span>Upstream Core v2.42.0</span>\n%LOCALAPPDATA%\\Paragrav\\core\\v2.42.0\n")
	mustWrite("site/app.js", `statusText.textContent = "Latest · Upstream Core v2.42.0 · Android";`+"\n")

	// Before sync, drifts must be detected across all stale files.
	_, beforeDrifts, err := VerifyUpstreamConsistency(tmp)
	if err != nil {
		t.Fatalf("VerifyUpstreamConsistency(before): %v", err)
	}
	if len(beforeDrifts) < 8 {
		t.Fatalf("expected >=8 drifts before sync, got %d: %+v", len(beforeDrifts), beforeDrifts)
	}

	// SyncUpstreamMetadata must bring all mirrored files to zero drift.
	updated, err := SyncUpstreamMetadata(tmp, newLock)
	if err != nil {
		t.Fatalf("SyncUpstreamMetadata: %v", err)
	}
	if len(updated) != 11 {
		t.Fatalf("expected 11 updated files, got %d: %v", len(updated), updated)
	}
	if sec, rErr := os.ReadFile(filepath.Join(tmp, ".github/SECURITY.md")); rErr != nil {
		t.Fatal(rErr)
	} else {
		s := string(sec)
		if !strings.Contains(s, "| `v1.0.x` (Paragrav) | Android (ARM64) & Windows 11 Desktop (x64) | `v2.43.0` | Yes |") {
			t.Fatalf("SECURITY.md table row was not updated: %s", s)
		}
		if !strings.Contains(s, "Starting in upstream `language_server` `v2.42.0`") {
			t.Fatalf("SECURITY.md historical note must stay untouched: %s", s)
		}
	}
	if html, rErr := os.ReadFile(filepath.Join(tmp, "site/index.html")); rErr != nil {
		t.Fatal(rErr)
	} else if strings.Contains(string(html), "2.42.0") {
		t.Fatalf("site/index.html still contains stale 2.42.0: %s", string(html))
	}
	if appJS, rErr := os.ReadFile(filepath.Join(tmp, "site/app.js")); rErr != nil {
		t.Fatal(rErr)
	} else if !strings.Contains(string(appJS), "Upstream Core v2.43.0") {
		t.Fatalf("site/app.js was not updated: %s", string(appJS))
	}
	_, afterDrifts, err := VerifyUpstreamConsistency(tmp)
	if err != nil {
		t.Fatalf("VerifyUpstreamConsistency(after): %v", err)
	}
	if len(afterDrifts) != 0 {
		t.Fatalf("expected 0 drifts after sync, got: %+v", afterDrifts)
	}

	// Corrupted lockfile must fail closed.
	mustWrite(UpstreamLockPathRel, `{"schema_version":1,"core_version":"bad"}`)
	if _, err := ResolvePatchedTargetSHA(tmp, false); err == nil {
		t.Fatal("expected corrupted upstream.lock.json to fail closed")
	}
}

func TestWebPatchDiagnoseFullMainJSAndNonFailFast(t *testing.T) {
	// 1. Non-fail-fast behavior on empty/broken upstream content must report multiple failures at once.
	broken := webpatch.DiagnoseMainContent("/* synthetic incompatible upstream main.js */\nconsole.log(1);\n")
	if broken.OK {
		t.Fatal("expected DiagnoseMainContent to fail on incompatible synthetic main.js")
	}
	if broken.TotalPatches != len(webpatch.CanonicalMainPatches()) {
		t.Fatalf("TotalPatches = %d, want %d", broken.TotalPatches, len(webpatch.CanonicalMainPatches()))
	}
	if broken.PanickedPatches != 0 {
		t.Fatalf("expected 0 panics on incompatible input, got %d", broken.PanickedPatches)
	}
	if len(broken.FailedChecks) < 10 {
		t.Fatalf("expected non-fail-fast diagnostics to report all failed checks (>=10), got %d", len(broken.FailedChecks))
	}
	if !strings.Contains(webpatch.FormatDiagnoseReport(broken), "[FAIL]") {
		t.Fatal("expected FormatDiagnoseReport to include [FAIL] header")
	}

	// 2. Full diagnostics against the real upstream web/main.js.
	root := repoRootForTest(t)
	mainJS := filepath.Join(root, "web", "main.js")
	if _, err := os.Stat(mainJS); err != nil {
		t.Skipf("web/main.js not present: %v", err)
	}
	rep, err := webpatch.DiagnoseMainFile(mainJS)
	if err != nil {
		t.Fatalf("DiagnoseMainFile(web/main.js): %v", err)
	}
	if !rep.OK || rep.PanickedPatches != 0 || len(rep.FailedChecks) != 0 || !rep.Idempotent {
		t.Fatalf("DiagnoseMainFile(web/main.js) failed:\n%s", webpatch.FormatDiagnoseReport(rep))
	}
}

func TestCrossPlatformBridgeContractParity(t *testing.T) {
	root := repoRootForTest(t)

	// 1. Extract all @JavascriptInterface methods from AndroidBridge.kt.
	ktRaw, err := os.ReadFile(filepath.Join(root, "app", "src", "main", "kotlin", "com", "paragrav", "bridge", "AndroidBridge.kt"))
	if err != nil {
		t.Fatalf("read AndroidBridge.kt: %v", err)
	}
	reKtMethod := regexp.MustCompile(`@JavascriptInterface\s+(?:@\w+\s+)*fun\s+([A-Za-z0-9_]+)\s*\(`)
	androidMethods := make(map[string]bool)
	for _, m := range reKtMethod.FindAllStringSubmatch(string(ktRaw), -1) {
		androidMethods[m[1]] = true
	}
	if len(androidMethods) < 80 {
		t.Fatalf("expected >=80 @JavascriptInterface methods in AndroidBridge.kt, found %d", len(androidMethods))
	}

	// 2. Extract all d.register("...") methods from desktop/internal/bridge/dispatcher.go.
	deskRaw, err := os.ReadFile(filepath.Join(root, "desktop", "internal", "bridge", "dispatcher.go"))
	if err != nil {
		t.Fatalf("read desktop dispatcher.go: %v", err)
	}
	reDeskMethod := regexp.MustCompile(`d\.register\(\s*"([A-Za-z0-9_]+)"`)
	desktopMethods := make(map[string]bool)
	for _, m := range reDeskMethod.FindAllStringSubmatch(string(deskRaw), -1) {
		desktopMethods[m[1]] = true
	}
	if len(desktopMethods) < 95 {
		t.Fatalf("expected >=95 registered desktop bridge methods, found %d", len(desktopMethods))
	}

	// 3. Scan every JS fragment in web/src/** for window.Android.<method> / global.Android.<method>.
	reWebCall := regexp.MustCompile(`(?:window|global)\.Android\.([A-Za-z0-9_]+)`)
	webMethods := make(map[string][]string)
	webSrcRoot := filepath.Join(root, "web", "src")
	err = filepath.WalkDir(webSrcRoot, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".js") {
			return wErr
		}
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			return rErr
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		for _, m := range reWebCall.FindAllStringSubmatch(string(raw), -1) {
			webMethods[m[1]] = append(webMethods[m[1]], rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk web/src: %v", err)
	}
	if len(webMethods) < 25 {
		t.Fatalf("expected >=25 Android bridge references in web/src, found %d", len(webMethods))
	}

	// Desktop-only / feature-probed optional methods intentionally absent on Android.
	optionalOnAndroid := map[string]bool{
		"desktopSetPref": true,
		"getAiSlotMap":   true,
		"saveAiSlotMap":  true,
	}

	var dangling []string
	var missingAndroid []string
	var missingDesktop []string
	for name := range webMethods {
		inAndroid := androidMethods[name]
		inDesktop := desktopMethods[name]
		if !inAndroid && !inDesktop {
			dangling = append(dangling, name)
		}
		if !inAndroid && !optionalOnAndroid[name] {
			missingAndroid = append(missingAndroid, name)
		}
		if !inDesktop {
			missingDesktop = append(missingDesktop, name)
		}
	}
	sort.Strings(dangling)
	sort.Strings(missingAndroid)
	sort.Strings(missingDesktop)

	if len(dangling) > 0 {
		t.Errorf("web/src calls undefined bridge method(s) missing from BOTH Android & Desktop: %v", dangling)
	}
	if len(missingAndroid) > 0 {
		t.Errorf("web/src calls Android bridge method(s) missing from AndroidBridge.kt: %v", missingAndroid)
	}
	if len(missingDesktop) > 0 {
		t.Errorf("web/src calls bridge method(s) missing from desktop/internal/bridge/dispatcher.go: %v", missingDesktop)
	}
}

func TestWebRuntimePatchIsolationSafeModeAndCircuitBreaker(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	root := repoRootForTest(t)
	webDir := filepath.Join(root, "web")
	genDir := filepath.Join(webDir, "generated")
	if _, err := os.Stat(filepath.Join(genDir, "boot", "custom-elements-guard.js")); err != nil {
		if _, bErr := BuildWebBundles(WebBuildOptions{WebDir: webDir, SkipMainPatch: true}); bErr != nil {
			t.Fatalf("BuildWebBundles: %v", bErr)
		}
	}

	// Build a Node.js VM harness that boots ALL generated boot + patch + core scripts in
	// exact web/index.html order and exercises:
	//  (1) Normal Android boot: 0 uncaught errors, 100% ok in __AG_PATCH_STATUS__
	//  (2) Safe Mode (?safeMode=1): cosmetic patches skipped cleanly, critical patches active
	//  (3) Fault isolation: throwing patch is caught, reported to onUiError, does not stop next patches
	//  (4) Guarded MutationObserver circuit breaker: trips on burst & consecutive errors
	//  (5) Crash-loop Safe Mode arming in startup_ready
	script := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const assert = require('assert');

const genDir = process.argv[1];
const patchBundles = [
  'patches/web_optimizations.js',
  'patches/touch_model_menu.js',
  'patches/theme_sync.js',
  'patches/ai_models_menu.js',
  'patches/google_accounts.js',
  'patches/catalogue.js',
  'patches/plugin_layout.js',
  'patches/remote_desktop.js',
  'patches/voice_input.js',
  'patches/terminal_mobile.js',
  'patches/media_zoom.js',
  'patches/context_indicator.js',
  'patches/agent_notifications.js',
  'patches/gemini_ui.js',
  'patches/ambient_theme.js',
  'patches/app_updates.js',
  'patches/startup_ready.js'
];

function createDomSandbox(searchStr, sessionInit) {
  const listeners = new Map();
  const uiErrors = [];
  const uiReadyReasons = [];
  const lsMap = new Map();
  const ssMap = new Map(Object.entries(sessionInit || {}));
  const observers = [];
  const timers = [];

  function makeStorage(m) {
    return {
      getItem: (k) => (m.has(String(k)) ? m.get(String(k)) : null),
      setItem: (k, v) => { m.set(String(k), String(v)); },
      removeItem: (k) => { m.delete(String(k)); },
      clear: () => { m.clear(); }
    };
  }

  function makeEl(tag) {
    const attrs = new Map();
    const classes = new Set();
    const children = [];
    const styleObj = {
      setProperty(k, v) { this[k] = v; },
      removeProperty(k) { delete this[k]; },
      getPropertyValue(k) { return this[k] || ''; }
    };
    const el = {
      tagName: String(tag || 'DIV').toUpperCase(),
      nodeType: 1,
      id: '',
      className: '',
      textContent: '',
      innerHTML: '',
      style: styleObj,
      dataset: {},
      children,
      childNodes: children,
      parentNode: null,
      parentElement: null,
      classList: {
        add: (...xs) => xs.forEach((x) => classes.add(x)),
        remove: (...xs) => xs.forEach((x) => classes.delete(x)),
        contains: (x) => classes.has(x),
        toggle: (x, f) => { const on = f === undefined ? !classes.has(x) : !!f; if (on) classes.add(x); else classes.delete(x); return on; }
      },
      setAttribute: (k, v) => attrs.set(k, String(v)),
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
      removeAttribute: (k) => attrs.delete(k),
      hasAttribute: (k) => attrs.has(k),
      appendChild: (c) => { if (c) { c.parentNode = el; c.parentElement = el; children.push(c); } return c; },
      removeChild: (c) => { const i = children.indexOf(c); if (i >= 0) children.splice(i, 1); return c; },
      insertBefore: (c) => { if (c) { c.parentNode = el; c.parentElement = el; children.push(c); } return c; },
      remove: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => true,
      querySelector: () => null,
      querySelectorAll: () => [],
      closest: () => null,
      matches: () => false,
      contains: () => false,
      getBoundingClientRect: () => ({ top: 0, left: 0, right: 390, bottom: 844, width: 390, height: 844 })
    };
    return el;
  }

  const head = makeEl('HEAD');
  const body = makeEl('BODY');
  const rootEl = makeEl('DIV');
  rootEl.id = 'root';
  body.appendChild(rootEl);
  const docEl = makeEl('HTML');
  docEl.appendChild(head);
  docEl.appendChild(body);

  const document = {
    readyState: 'complete',
    documentElement: docEl,
    head,
    body,
    title: 'Paragrav',
    cookie: '',
    visibilityState: 'visible',
    hidden: false,
    activeElement: body,
    createElement: (t) => makeEl(t),
    createElementNS: (_ns, t) => makeEl(t),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t || '') }),
    createDocumentFragment: () => makeEl('FRAGMENT'),
    getElementById: (id) => (id === 'root' ? rootEl : null),
    querySelector: () => null,
    querySelectorAll: () => [],
    getElementsByTagName: (t) => (t === 'head' ? [head] : t === 'body' ? [body] : []),
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => true
  };

  class FakeMutationObserver {
    constructor(cb) {
      this._cb = cb;
      this.connected = false;
      this.disconnected = false;
      observers.push(this);
    }
    observe() { this.connected = true; this.disconnected = false; }
    disconnect() { this.connected = false; this.disconnected = true; }
    takeRecords() { return []; }
    trigger(recs) { if (this.connected) this._cb(recs || [], this); }
  }

  const androidMock = {
    getTheme: () => 'dark',
    getSystemTheme: () => 'dark',
    isDesktopMode: () => true,
    isHybridAiMode: () => false,
    getAiConfig: () => JSON.stringify({ profiles: [], activeProfileId: '' }),
    getAiProfileHealth: () => '{}',
    getGoogleAccounts: () => '[]',
    listInstalledCatalogue: () => '[]',
    checkEngineReady: () => true,
    onUiReady: () => { uiReadyReasons.push('ready'); },
    onUiError: (_tok, msg) => { uiErrors.push(String(msg)); }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {}, info() {}, debug() {} },
    URL,
    URLSearchParams,
    Date,
    Math,
    JSON,
    Object,
    Array,
    String,
    Number,
    Boolean,
    RegExp,
    Error,
    TypeError,
    Promise,
    Map,
    Set,
    WeakMap,
    WeakSet,
    Symbol,
    Uint8Array,
    Int16Array,
    Float32Array,
    ArrayBuffer,
    DataView,
    TextEncoder,
    TextDecoder,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    encodeURIComponent,
    decodeURIComponent,
    btoa: (s) => Buffer.from(String(s), 'binary').toString('base64'),
    atob: (s) => Buffer.from(String(s), 'base64').toString('binary'),
    performance: { now: () => Date.now() },
    localStorage: makeStorage(lsMap),
    sessionStorage: makeStorage(ssMap),
    location: {
      href: 'http://127.0.0.1:45257/' + (searchStr || ''),
      origin: 'http://127.0.0.1:45257',
      protocol: 'http:',
      host: '127.0.0.1:45257',
      hostname: '127.0.0.1',
      port: '45257',
      pathname: '/',
      search: searchStr || '',
      hash: ''
    },
    navigator: {
      userAgent: 'Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/126.0.0.0 Mobile Safari/537.36',
      platform: 'Linux aarch64',
      maxTouchPoints: 5,
      languages: ['en-US'],
      language: 'en-US',
      clipboard: { writeText: () => Promise.resolve(), readText: () => Promise.resolve('') }
    },
    document,
    MutationObserver: FakeMutationObserver,
    ResizeObserver: class { observe(){} unobserve(){} disconnect(){} },
    IntersectionObserver: class { observe(){} unobserve(){} disconnect(){} },
    CustomEvent: class { constructor(type, init){ this.type = type; this.detail = init && init.detail; } },
    Event: class { constructor(type){ this.type = type; } },
    HTMLElement: class {},
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
    customElements: {
      _map: new Map(),
      define(n, c) { this._map.set(n, c); },
      get(n) { return this._map.get(n); }
    },
    matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }),
    getComputedStyle: () => ({ getPropertyValue: () => '' }),
    requestAnimationFrame: (fn) => { timers.push(fn); return timers.length; },
    cancelAnimationFrame: () => {},
    setTimeout: (fn) => { timers.push(fn); return timers.length; },
    clearTimeout: () => {},
    setInterval: (fn) => { timers.push(fn); return timers.length; },
    clearInterval: () => {},
    fetch: () => Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({}), text: () => Promise.resolve('') }),
    addEventListener: (ev, fn) => {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    removeEventListener: () => {},
    dispatchEvent: () => true,
    innerWidth: 390,
    innerHeight: 844,
    devicePixelRatio: 3,
    visualViewport: { width: 390, height: 844, offsetTop: 0, addEventListener() {}, removeEventListener() {} },
    __AG_NATIVE_BRIDGE_TOKEN__: 'test-token-64hex',
    __APP_CONFIG__: { enginePort: 45257, gatewayPort: 45260, csrfToken: 'test-csrf' },
    Android: androidMock
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;
  return { ctx: vm.createContext(sandbox), sandbox, uiErrors, uiReadyReasons, ssMap, observers };
}

function runBundle(ctx, relPath) {
  const code = fs.readFileSync(path.join(genDir, relPath), 'utf8');
  vm.runInContext(code, ctx, { filename: relPath });
}

// 1. Normal boot: all 17 patches + boot + bridge.core must succeed with 0 failures.
{
  const env = createDomSandbox('');
  runBundle(env.ctx, 'boot/custom-elements-guard.js');
  runBundle(env.ctx, 'boot/theme-bootstrap.js');
  for (const p of patchBundles) runBundle(env.ctx, p);
  runBundle(env.ctx, 'bridge.core.js');

  const health = env.sandbox.__AG_GET_PATCH_HEALTH__();
  assert.strictEqual(health.safeMode, false, 'normal boot must not enable safeMode');
  assert.strictEqual(health.total, patchBundles.length, 'all 17 patches must register in __AG_PATCH_STATUS__');
  assert.strictEqual(health.failed, 0, 'failed patches: ' + JSON.stringify(health.failedNames));
  assert.strictEqual(health.skippedSafeMode, 0, 'normal boot must not skip cosmetic patches');
  assert.strictEqual(health.ok, patchBundles.length, 'all patches must report ok');
}

// 1b. Normal Desktop boot (without window.Android, with __PARAGRAV_DESKTOP__): 0 failures.
{
  const env = createDomSandbox('');
  delete env.sandbox.Android;
  env.sandbox.__PARAGRAV_DESKTOP__ = true;
  runBundle(env.ctx, 'boot/custom-elements-guard.js');
  runBundle(env.ctx, 'boot/theme-bootstrap.js');
  for (const p of patchBundles) runBundle(env.ctx, p);
  runBundle(env.ctx, 'bridge.core.js');

  const health = env.sandbox.__AG_GET_PATCH_HEALTH__();
  assert.strictEqual(health.total, patchBundles.length, 'desktop boot must register all 17 patches');
  assert.strictEqual(health.failed, 0, 'desktop failed patches: ' + JSON.stringify(health.failedNames));
}

// 2. Safe Mode (?safeMode=1): cosmetic patches skipped, critical patches active.
{
  const env = createDomSandbox('?safeMode=1');
  runBundle(env.ctx, 'boot/custom-elements-guard.js');
  runBundle(env.ctx, 'boot/theme-bootstrap.js');
  for (const p of patchBundles) runBundle(env.ctx, p);
  runBundle(env.ctx, 'bridge.core.js');

  const health = env.sandbox.__AG_GET_PATCH_HEALTH__();
  assert.strictEqual(health.safeMode, true, '?safeMode=1 must activate safeMode');
  assert.strictEqual(health.failed, 0, 'safe mode boot must have 0 failures');
  assert.strictEqual(health.skippedSafeMode, 7, 'expected 7 cosmetic patches skipped in safeMode');
  assert.strictEqual(health.patches['patches/ambient_theme.js'].skippedSafeMode, true);
  assert.strictEqual(health.patches['patches/gemini_ui.js'].skippedSafeMode, true);
  assert.strictEqual(health.patches['patches/theme_sync.js'].skippedSafeMode, false);
  assert.strictEqual(health.patches['patches/startup_ready.js'].skippedSafeMode, false);
  assert.strictEqual(health.patches['patches/ai_models_menu.js'].skippedSafeMode, false);
}

// 3. Fault isolation: a broken patch must NOT prevent subsequent patches from running.
{
  const env = createDomSandbox('');
  runBundle(env.ctx, 'boot/custom-elements-guard.js');
  const ok1 = env.sandbox.__AG_RUN_PATCH__('patches/broken_demo.js', () => {
    throw new Error('upstream DOM selector changed');
  }, false);
  let ranNext = false;
  const ok2 = env.sandbox.__AG_RUN_PATCH__('patches/healthy_next.js', () => {
    ranNext = true;
  }, false);

  assert.strictEqual(ok1, false, 'broken patch must return false');
  assert.strictEqual(ok2, true, 'subsequent patch must succeed');
  assert.strictEqual(ranNext, true, 'subsequent patch body must execute');
  assert.strictEqual(env.sandbox.__AG_PATCH_STATUS__['patches/broken_demo.js'].ok, false);
  assert.ok(env.uiErrors.some((m) => m.includes('broken_demo.js')), 'broken patch must report to Android.onUiError');
}

// 4. Guarded MutationObserver circuit breaker: runaway bursts & error loops auto-disconnect.
{
  const env = createDomSandbox('');
  runBundle(env.ctx, 'boot/custom-elements-guard.js');

  let calls = 0;
  const burstObs = env.sandbox.__AG_CREATE_GUARDED_OBSERVER__('patches/burst_test.js', () => {
    calls++;
  }, { maxBurst: 5, windowMs: 1000 });
  burstObs.observe(env.sandbox.document.body, { childList: true });
  for (let i = 0; i < 12; i++) burstObs.trigger([]);
  assert.strictEqual(calls, 5, 'observer must stop firing after maxBurst');
  assert.strictEqual(burstObs.disconnected, true, 'observer must disconnect when burst circuit trips');
  assert.strictEqual(env.sandbox.__AG_PATCH_STATUS__['patches/burst_test.js'].observerTrips, 1);

  const errObs = env.sandbox.__AG_CREATE_GUARDED_OBSERVER__('patches/err_test.js', () => {
    throw new Error('bad node');
  }, { maxErrors: 3, maxBurst: 100 });
  errObs.observe(env.sandbox.document.body, { childList: true });
  for (let i = 0; i < 6; i++) errObs.trigger([]);
  assert.strictEqual(errObs.disconnected, true, 'observer must disconnect after maxErrors consecutive throws');
  assert.strictEqual(env.sandbox.__AG_PATCH_STATUS__['patches/err_test.js'].observerTrips, 1);
}

// 5. Crash-loop Safe Mode arming in startup_ready: 2nd fallback-timeout with patch failure arms ag_safe_mode=1.
{
  const env = createDomSandbox('', { ag_boot_failures: '1' });
  runBundle(env.ctx, 'boot/custom-elements-guard.js');
  env.sandbox.__AG_RUN_PATCH__('patches/sim_fail.js', () => { throw new Error('boom'); }, true);
  runBundle(env.ctx, 'patches/startup_ready.js');
  env.sandbox.__agStartupReady.signal('fallback-timeout');
  assert.strictEqual(env.ssMap.get('ag_safe_mode'), '1', '2nd failed boot timeout must arm ag_safe_mode=1');
}

console.log(JSON.stringify({ ok: true, checkedPatches: patchBundles.length }));
`

	cmd := exec.Command(nodeBin, "-e", script, genDir)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("runtime patch isolation test failed: %v\nstdout: %s\nstderr: %s", err, out.String(), errOut.String())
	}
	var verdict struct {
		OK             bool `json:"ok"`
		CheckedPatches int  `json:"checkedPatches"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &verdict); err != nil || !verdict.OK || verdict.CheckedPatches < 17 {
		t.Fatalf("unexpected Node smoke verdict: %q (err=%v)", out.String(), err)
	}
}

func TestCrossLanguageByokSecurityAndWireInvariants(t *testing.T) {
	root := repoRootForTest(t)

	// Verify 64 MiB request cap, bundle/state wire formats, and M1500..M1650 slot contract
	// remain synchronized across Kotlin, Go, MJS, and WebPatch.
	if webpatch.ByokValueMin != 2500 || webpatch.ByokValueMax != 2649 {
		t.Fatalf("webpatch BYOK enum range drifted: %d..%d (want 2500..2649)", webpatch.ByokValueMin, webpatch.ByokValueMax)
	}

	checks := []struct {
		rel      string
		mustHave []string
	}{
		{
			rel:      "app/src/main/assets/remote/byok-proxy.mjs",
			mustHave: []string{"64 * 1024 * 1024", "agy-byok-desktop-state-v1", "BYOK_PLACEHOLDER_MAX = 1650", "BYOK_ORCHESTRATOR_SLOT = 1650"},
		},
		{
			rel:      "go/internal/byok/crypto.go",
			mustHave: []string{`"agy-byok-bundle-v1"`, `"agy-byok-desktop-state-v1"`},
		},
		{
			rel:      "go/internal/byok/server.go",
			mustHave: []string{"MaxRequestBodyBytes = 64 * 1024 * 1024", "M1500", "M1650"},
		},
		{
			rel:      "app/src/main/kotlin/com/paragrav/ai/CloudCodeHybridProxy.kt",
			mustHave: []string{"64 * 1024 * 1024", "MODEL_PLACEHOLDER_M"},
		},
	}

	for _, chk := range checks {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(chk.rel)))
		if err != nil {
			t.Fatalf("read %s: %v", chk.rel, err)
		}
		txt := string(raw)
		for _, needle := range chk.mustHave {
			if !strings.Contains(txt, needle) {
				t.Errorf("%s missing required cross-language invariant %q", chk.rel, needle)
			}
		}
	}
}

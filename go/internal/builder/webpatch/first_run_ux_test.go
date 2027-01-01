package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstRunUxSourceInvariants(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	firstRun, err := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "ai_models_menu", "first_run.js"))
	if err != nil {
		t.Fatalf("read first_run.js: %v", err)
	}
	src := string(firstRun)
	for _, want := range []string{
		"Tambahkan API key",
		"Add an API key",
		"Turbo is on",
		"Turbo aktif",
		"paragrav.turboNotice.v1",
		"openAiModelsModal(undefined, 'edit')",
		"firstRunShouldBlockSend",
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("first_run.js missing %q", want)
		}
	}
	if strings.Contains(src, ":has(") {
		t.Fatal("first_run.js must not use :has()")
	}
	if !strings.Contains(src, "var(--popover, var(--card, #ffffff))") || !strings.Contains(src, "var(--popover, var(--card, #1e1f20))") {
		t.Fatal("first_run.js floating notice cards must use --popover before --card so Ambient Glass keeps text legible")
	}
	ambientStyles, err := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "ambient_theme", "styles.js"))
	if err != nil {
		t.Fatalf("read ambient_theme/styles.js: %v", err)
	}
	ambientSrc := string(ambientStyles)
	for _, want := range []string{
		"#agy-first-run-key-card",
		"#agy-first-run-turbo-card",
		"var(--agy-amb-tooltip-bg)",
		"var(--agy-amb-overlay-backdrop)",
		".agy-first-run-btn:not(.agy-first-run-btn-primary)",
	} {
		if !strings.Contains(ambientSrc, want) {
			t.Fatalf("ambient_theme/styles.js missing first-run overlay rule token %q", want)
		}
	}

	modal, err := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "ai_models_menu", "modal.js"))
	if err != nil {
		t.Fatalf("read modal.js: %v", err)
	}
	modalSrc := string(modal)
	noKey := strings.Index(modalSrc, "label: 'NO KEY'")
	active := strings.Index(modalSrc, "label: 'ACTIVE'")
	if noKey < 0 || active < 0 || noKey > active {
		t.Fatal("modal.js must report NO KEY before ACTIVE for a profile without a usable key")
	}

	for _, rel := range []string{
		filepath.Join("web", "src", "patches", "gemini_ui", "composer.js"),
		filepath.Join("web", "src", "patches", "gemini_ui", "surfaces.js"),
		filepath.Join("web", "src", "patches", "terminal_mobile", "styles.js"),
	} {
		raw, rErr := os.ReadFile(filepath.Join(repoRoot, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		css := string(raw)
		if strings.Contains(css, ":has(") {
			t.Fatalf("%s must not use :has()", rel)
		}
		if !strings.Contains(css, "48px") {
			t.Fatalf("%s must enlarge touch targets to 48px", rel)
		}
	}

	manifest, err := os.ReadFile(filepath.Join(repoRoot, "web", "src.manifest"))
	if err != nil {
		t.Fatalf("read src.manifest: %v", err)
	}
	if !strings.Contains(string(manifest), "src/patches/ai_models_menu/first_run.js") {
		t.Fatal("src.manifest must include first_run.js")
	}
}

func TestFirstRunUxBlocksSendWithoutKeyAndShowsTurboOnce(t *testing.T) {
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
const fragments = [
  'web/src/patches/ai_models_menu/config.js',
  'web/src/patches/ai_models_menu/styles.js',
  'web/src/patches/ai_models_menu/local_hf.js',
  'web/src/patches/ai_models_menu/modal.js',
  'web/src/patches/ai_models_menu/inject.js',
  'web/src/patches/ai_models_menu/mcp_plugins_fallback.js',
  'web/src/patches/ai_models_menu/first_run.js',
  'web/src/patches/ai_models_menu/public-api.js',
];
const bundleSrc = '(function() {\n' + fragments.map(f => fs.readFileSync(path.join(root, f), 'utf8')).join('\n') + '\n})();\n';

function makeEl(tag) {
  const el = {
    tagName: String(tag || 'div').toUpperCase(),
    id: '',
    className: '',
    textContent: '',
    children: [],
    parentNode: null,
    attributes: {},
    style: {},
    listeners: {},
    isContentEditable: false,
    disabled: false,
    setAttribute(k, v) { this.attributes[k] = String(v); if (k === 'id') this.id = String(v); },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attributes, k) ? this.attributes[k] : null; },
    appendChild(child) { child.parentNode = this; this.children.push(child); if (child.id) elementsById.set(child.id, child); return child; },
    removeChild(child) { this.children = this.children.filter(c => c !== child); child.parentNode = null; if (child.id) elementsById.delete(child.id); return child; },
    addEventListener(type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); },
    click() { (this.listeners.click || []).forEach(fn => fn({ preventDefault() {}, stopPropagation() {}, target: this })); },
    closest(sel) {
      let cur = this;
      while (cur) {
        if (matches(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelector(sel) { return queryAll(this, sel)[0] || null; },
    querySelectorAll(sel) { return queryAll(this, sel); },
  };
  return el;
}

function matches(el, sel) {
  if (!el || !sel) return false;
  return String(sel).split(',').some(part => matchOne(el, part.trim()));
}
function matchOne(el, sel) {
  if (!sel) return false;
  if (sel.startsWith('#')) return el.id === sel.slice(1);
  if (sel.startsWith('.')) return String(el.className || '').split(/\s+/).includes(sel.slice(1));
  const attr = sel.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
  if (attr) {
    const val = el.getAttribute(attr[1]);
    if (val == null) return false;
    return attr[2] == null ? true : val === attr[2];
  }
  const tagAttr = sel.match(/^([a-z0-9-]+)\[([^=\]]+)(?:="([^"]*)")?\]$/i);
  if (tagAttr) {
    if (el.tagName !== tagAttr[1].toUpperCase()) return false;
    const val = el.getAttribute(tagAttr[2]);
    if (val == null) return false;
    return tagAttr[3] == null ? true : val === tagAttr[3];
  }
  if (sel === '[contenteditable="true"]') return el.getAttribute('contenteditable') === 'true';
  return el.tagName === sel.toUpperCase();
}
function walk(node, out) {
  if (!node) return;
  out.push(node);
  (node.children || []).forEach(child => walk(child, out));
}
function queryAll(root, sel) {
  const all = [];
  walk(root, all);
  return all.filter(el => matches(el, sel) || String(sel).split(',').some(part => {
    const p = part.trim();
    if (p.includes(' ')) {
      const bits = p.split(/\s+/);
      return matchOne(el, bits[bits.length - 1]) && el.parentNode && matches(el.parentNode, bits[0]);
    }
    return matchOne(el, p);
  }));
}

const elementsById = new Map();
const docListeners = {};
const store = new Map();
const body = makeEl('body');
const head = makeEl('head');
const html = makeEl('html');
html.lang = 'en';
html.appendChild(head);
html.appendChild(body);

const document = {
  readyState: 'complete',
  body,
  head,
  documentElement: html,
  createElement: makeEl,
  getElementById(id) { return elementsById.get(id) || null; },
  querySelector(sel) { return queryAll(body, sel)[0] || queryAll(head, sel)[0] || null; },
  querySelectorAll(sel) { return queryAll(body, sel).concat(queryAll(head, sel)); },
  addEventListener(type, fn, opts) { (docListeners[type] = docListeners[type] || []).push({ fn, capture: !!(opts && (opts === true || opts.capture)) }); },
};

const composer = makeEl('div');
composer.className = 'surface-composer';
const editor = makeEl('div');
editor.setAttribute('contenteditable', 'true');
editor.isContentEditable = true;
editor.textContent = 'Tolong buat halaman web untuk toko kopi.';
const send = makeEl('button');
send.setAttribute('data-testid', 'send-button');
composer.appendChild(editor);
composer.appendChild(send);
body.appendChild(composer);

const model = makeEl('div');
model.setAttribute('data-testid', 'model-selector-trigger-label');
model.textContent = 'Configure API Key (BYOK)';
body.appendChild(model);

const perm = makeEl('button');
perm.setAttribute('data-testid', 'permissions-selector-trigger');
perm.setAttribute('aria-label', 'Turbo');
perm.textContent = 'Turbo';
body.appendChild(perm);

let storedCfg = { enabled: true, profiles: [{ id: 'p1', name: 'Gemini', providerId: 'gemini', enabled: true, apiKey: '' }], activeProfileId: 'p1' };
const window = {
  document,
  navigator: { language: 'en-US' },
  localStorage: {
    getItem(k) { return store.has(k) ? store.get(k) : null; },
    setItem(k, v) { store.set(k, String(v)); },
    removeItem(k) { store.delete(k); },
  },
  Android: {
    getAiConfig() { return JSON.stringify(storedCfg); },
    saveAiConfig(_tok, raw) { storedCfg = JSON.parse(raw); return true; },
    isHybridAiMode() { return false; },
  },
  addEventListener() {},
  dispatchEvent() { return true; },
  __agOpenAiModelsModal: null,
};
window.window = window;
window.chrome = { i18n: { getMessage(id) { return id === '8886642965462916654' ? 'Appearance' : ''; } } };

const ctx = {
  window,
  document,
  navigator: window.navigator,
  localStorage: window.localStorage,
  chrome: window.chrome,
  console,
  setTimeout,
  clearTimeout,
  setInterval,
  clearInterval,
  Event: function Event(type) { this.type = type; },
  MutationObserver: function () { this.observe = function () {}; this.disconnect = function () {}; },
};
ctx.global = ctx;
vm.createContext(ctx);
vm.runInContext(bundleSrc, ctx);

assert.strictEqual(typeof ctx.window.__agFirstRunUx, 'object', 'first-run API missing');
assert.strictEqual(ctx.window.__agFirstRunUx.needsApiKey(), true, 'send must require a key when BYOK profile has none');

let prevented = false;
const clickEv = {
  target: send,
  preventDefault() { prevented = true; },
  stopPropagation() {},
  stopImmediatePropagation() {},
};
(docListeners.click || []).filter(l => l.capture).forEach(l => l.fn(clickEv));
assert.strictEqual(prevented, true, 'send click must be intercepted without a key');
assert.ok(document.getElementById('agy-first-run-key-card'), 'missing-key card must appear');
assert.strictEqual(editor.textContent, 'Tolong buat halaman web untuk toko kopi.', 'typed message must stay in the composer');
assert.ok(!document.getElementById('agy-first-run-turbo-card'), 'Turbo notice waits until a key exists');

storedCfg.profiles[0].apiKey = 'test-key';
ctx.window.__agFirstRunUx.needsApiKey();
document.getElementById('agy-first-run-key-card');
// Simulate the config-changed path used after Save & Apply.
ctx.window.__agFirstRunUx.showKeyCard();
storedCfg.profiles[0].apiKey = 'test-key';
if (typeof ctx.window.__agAiModels === 'object') {
  // Force a re-read by invoking the hide path through a second send after the key exists.
}
prevented = false;
assert.strictEqual(ctx.window.__agFirstRunUx.needsApiKey(), false, 'usable key must clear the gate');

// Turbo notice appears on the next send, before any command runs.
(docListeners.click || []).filter(l => l.capture).forEach(l => l.fn(clickEv));
assert.strictEqual(prevented, true, 'first send with Turbo must wait for the notice');
assert.ok(document.getElementById('agy-first-run-turbo-card'), 'Turbo notice must appear before the first command');
assert.strictEqual(editor.textContent, 'Tolong buat halaman web untuk toko kopi.', 'Turbo notice must keep the typed message');

const turboCard = document.getElementById('agy-first-run-turbo-card');
const keepBtn = turboCard.children.find(c => c.className === 'agy-first-run-actions').children[0];
let resumed = false;
send.click = function () {
  resumed = true;
  (docListeners.click || []).filter(l => l.capture).forEach(l => l.fn({
    target: send,
    preventDefault() { prevented = true; },
    stopPropagation() {},
    stopImmediatePropagation() {},
  }));
};
prevented = false;
keepBtn.click();
assert.strictEqual(ctx.window.localStorage.getItem('paragrav.turboNotice.v1'), '1', 'Turbo notice must be remembered');
assert.ok(!document.getElementById('agy-first-run-turbo-card'), 'Turbo notice closes after acknowledgement');
assert.strictEqual(resumed, true, 'Keep Turbo must continue the pending send');
assert.strictEqual(prevented, false, 'the resumed send proceeds after the Turbo notice was shown');

prevented = false;
(docListeners.click || []).filter(l => l.capture).forEach(l => l.fn(clickEv));
assert.strictEqual(prevented, false, 'later sends proceed after the Turbo notice was shown');

console.log('FIRST_RUN_UX_OK');
process.exit(0);
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("first-run UX test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "FIRST_RUN_UX_OK") {
		t.Fatalf("unexpected test output:\n%s", string(out))
	}
}

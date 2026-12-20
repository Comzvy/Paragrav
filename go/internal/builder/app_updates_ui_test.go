package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestAndroidInAppUpdateModalAndSettingsUI executes the built web/generated/patches/app_updates.js
// bundle in Node with a lightweight DOM harness to verify:
//  1. Once-per-launch auto-popup modal on updateAvailable push
//  2. XSS-safe Markdown release notes rendering (zero <script>, zero javascript: links)
//  3. Live download progress -> dismiss modal -> floating pill -> ready install flow
//  4. Android Settings -> General -> Updates card token-gated bridge wiring (GitHub Releases only)
func repoRootForAppUpdatesTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cur := wd
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(cur, "config", "app.env")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	t.Fatalf("could not locate config/app.env from %s", wd)
	return ""
}

func TestAndroidInAppUpdateModalAndSettingsUI(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found on PATH")
	}
	root := repoRootForAppUpdatesTest(t)
	bundlePath := filepath.Join(root, "web", "generated", "patches", "app_updates.js")
	if _, err := os.Stat(bundlePath); err != nil {
		t.Fatalf("missing built bundle %s: %v", bundlePath, err)
	}

	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

class MiniNode {
  constructor(tag) {
    this.tagName = String(tag || 'DIV').toUpperCase();
    this.children = [];
    this.childNodes = this.children;
    this.parentNode = null;
    this.parentElement = null;
    this.attrs = {};
    this.style = {};
    this.listeners = {};
    this.id = '';
    this.className = '';
    this._text = '';
    this.checked = false;
    this.disabled = false;
    this.scrollTop = 0;
  }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() {
    if (!this.parentNode) return null;
    const idx = this.parentNode.children.indexOf(this);
    return idx >= 0 ? (this.parentNode.children[idx + 1] || null) : null;
  }
  get isConnected() {
    let cur = this;
    while (cur) {
      if (cur === doc.body || cur === doc.head || cur === doc.documentElement) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  get textContent() {
    if (this.tagName === '#TEXT') return this._text;
    if (this.children.length === 0) return this._text;
    return this.children.map(c => c.textContent).join('');
  }
  set textContent(v) {
    this._text = String(v == null ? '' : v);
    this.children.length = 0;
  }
  set innerHTML(v) {
    if (v === '') {
      this._text = '';
      this.children.length = 0;
    } else {
      throw new Error('Unexpected non-empty innerHTML assignment: ' + v);
    }
  }
  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.parentElement = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child, ref) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.parentElement = this;
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx >= 0) this.children.splice(idx, 0, child);
    else this.children.push(child);
    return child;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) {
      this.children.splice(idx, 1);
      child.parentNode = null;
      child.parentElement = null;
    }
    return child;
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
    if (k === 'id') this.id = String(v);
    if (k === 'class') this.className = String(v);
  }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  addEventListener(ev, fn) {
    (this.listeners[ev] = this.listeners[ev] || []).push(fn);
  }
  removeEventListener(ev, fn) {
    const arr = this.listeners[ev];
    if (!arr) return;
    const idx = arr.indexOf(fn);
    if (idx >= 0) arr.splice(idx, 1);
  }
  click() {
    for (const fn of (this.listeners.click || []).slice()) {
      fn({ target: this, preventDefault() {}, stopPropagation() {} });
    }
  }
  querySelectorAll(sel) {
    const out = [];
    const match = (el) => {
      if (!el || el.tagName === '#TEXT') return false;
      if (sel.startsWith('#')) return el.id === sel.slice(1);
      if (sel.startsWith('.')) return String(el.className || '').split(/\s+/).includes(sel.slice(1));
      const m = sel.match(/^\[([^=\]]+)="([^"]+)"\]$/);
      if (m) return el.getAttribute(m[1]) === m[2];
      return el.tagName.toLowerCase() === sel.toLowerCase();
    };
    const walk = (node) => {
      for (const ch of node.children) {
        if (match(ch)) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

const doc = {
  readyState: 'complete',
  documentElement: new MiniNode('HTML'),
  head: new MiniNode('HEAD'),
  body: new MiniNode('BODY'),
  listeners: {},
  createElement(tag) { return new MiniNode(tag); },
  createElementNS(_ns, tag) { return new MiniNode(tag); },
  createTextNode(t) { const n = new MiniNode('#TEXT'); n._text = String(t); return n; },
  getElementById(id) {
    return this.head.querySelector('#' + id) || this.body.querySelector('#' + id) || null;
  },
  querySelector(sel) { return this.body.querySelector(sel); },
  querySelectorAll(sel) { return this.body.querySelectorAll(sel); },
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); },
  removeEventListener(ev, fn) {
    const arr = this.listeners[ev];
    if (!arr) return;
    const idx = arr.indexOf(fn);
    if (idx >= 0) arr.splice(idx, 1);
  }
};
doc.documentElement.appendChild(doc.head);
doc.documentElement.appendChild(doc.body);

// Mount minimal Settings -> General anchor DOM so the Updates card injects cleanly.
const settingsStack = doc.createElement('div');
settingsStack.className = 'space-y-6';
const anchorRow = doc.createElement('div');
const anchorToggle = doc.createElement('div');
anchorToggle.id = 'screen-keep-awake';
anchorRow.appendChild(anchorToggle);
settingsStack.appendChild(anchorRow);
const navGeneral = doc.createElement('button');
navGeneral.setAttribute('data-testid', 'settings-nav-item-General');
doc.body.appendChild(navGeneral);
doc.body.appendChild(settingsStack);

const bridgeCalls = [];
let bridgeState = {
  ok: true,
  platform: 'android',
  packageName: 'com.paragrav',
  currentVersion: '1.0.0',
  state: 'idle',
  checking: false,
  updateAvailable: false,
  autoCheck: true,
  includePrereleases: false,
  latestRelease: null
};

const openedUrls = [];
const sandbox = {
  document: doc,
  console,
  setTimeout,
  clearTimeout,
  MutationObserver: function () { this.observe = function () {}; },
  __APP_CONFIG__: { appVersion: '1.0.0', isRemoteControl: false },
  __AG_NATIVE_BRIDGE_TOKEN__: 'tok123456',
  open(u) { openedUrls.push(u); },
  Android: {
    getAppUpdateState(tok) {
      assert.strictEqual(tok, 'tok123456');
      bridgeCalls.push(['status']);
      return JSON.stringify(bridgeState);
    },
    checkForAppUpdates(tok, force) {
      assert.strictEqual(tok, 'tok123456');
      bridgeCalls.push(['check', force]);
      return JSON.stringify({ ...bridgeState, checking: true, state: 'checking' });
    },
    downloadAppUpdate(tok) {
      assert.strictEqual(tok, 'tok123456');
      bridgeCalls.push(['download']);
      return JSON.stringify({ ...bridgeState, state: 'downloading', progressPercent: 10 });
    },
    cancelAppUpdateDownload(tok) {
      assert.strictEqual(tok, 'tok123456');
      bridgeCalls.push(['cancel']);
      return JSON.stringify({ ...bridgeState, state: 'available', progressPercent: 0 });
    },
    installAppUpdate(tok) {
      assert.strictEqual(tok, 'tok123456');
      bridgeCalls.push(['install']);
      return JSON.stringify({ ...bridgeState, state: 'ready', message: 'System installer opened' });
    },
    setAppUpdatePrefs(tok, raw) {
      assert.strictEqual(tok, 'tok123456');
      bridgeCalls.push(['prefs', JSON.parse(raw)]);
      return JSON.stringify(bridgeState);
    }
  }
};
sandbox.window = sandbox;
sandbox.AndroidBridge = sandbox.Android;

vm.createContext(sandbox);
vm.runInContext(fs.readFileSync(process.argv[1], 'utf8'), sandbox);

// 1. Settings card injected with Android native GitHub Releases updater controls (no Obtainium)
assert.ok(doc.getElementById('agy-app-updates-section'), 'Updates section injected');
assert.ok(doc.querySelector('[data-testid="android-check-updates-btn"]'), 'Android check button present');
assert.ok(doc.querySelector('[data-testid="app-updates-releases-btn"]'), 'GitHub Releases button present');
assert.strictEqual(doc.querySelector('[data-testid="obtainium-add-btn"]'), null, 'Obtainium add button removed');
assert.strictEqual(doc.querySelector('[data-testid="obtainium-copy-config-btn"]'), null, 'Obtainium copy button removed');
assert.strictEqual(sandbox.__agAppUpdates.openObtainium, undefined, 'openObtainium API removed');
assert.strictEqual(sandbox.__agAppUpdates.getObtainiumExportJson, undefined, 'getObtainiumExportJson API removed');

// 2. Push available update with Markdown + XSS probes -> auto-opens modal once
const updateState = {
  ok: true,
  platform: 'android',
  packageName: 'com.paragrav',
  currentVersion: '1.0.0',
  state: 'available',
  checking: false,
  updateAvailable: true,
  autoCheck: true,
  includePrereleases: false,
  message: 'Paragrav v1.2.0 is available.',
  latestRelease: {
    tagName: 'v1.2.0',
    version: '1.2.0',
    name: 'Paragrav v1.2.0',
    notes: '## Highlights\n- **Fast** \x60in-app\x60 updates\n- Safe [GitHub](https://github.com/Comzvy/Paragrav) and [Evil](javascript:alert(1))\n- <script>alert(1)</script>',
    releaseUrl: 'https://github.com/Comzvy/Paragrav/releases/tag/v1.2.0',
    assetName: 'paragrav-v1.2.0-arm64.apk',
    assetUrl: 'https://github.com/Comzvy/Paragrav/releases/download/v1.2.0/paragrav-v1.2.0-arm64.apk',
    assetSize: 28 * 1024 * 1024,
    assetSha256: 'a'.repeat(64)
  }
};
bridgeState = updateState;
sandbox.__onAgAppUpdateState(updateState);

const modal = doc.querySelector('[data-testid="app-update-modal"]');
assert.ok(modal, 'Auto-popup update modal rendered on updateAvailable');
assert.ok(navGeneral.querySelector('.agy-upd-nav-dot'), 'General nav dot rendered');

// Verify XSS-safe Markdown notes
const notesEl = doc.querySelector('[data-testid="app-update-modal-notes"]');
assert.ok(notesEl, 'Notes container rendered');
assert.strictEqual(notesEl.querySelectorAll('script').length, 0, 'Zero <script> elements allowed');
const anchors = notesEl.querySelectorAll('a');
assert.strictEqual(anchors.length, 1, 'Only safe https:// link rendered as <a>');
assert.strictEqual(anchors[0].href, 'https://github.com/Comzvy/Paragrav');
assert.ok(notesEl.querySelectorAll('strong').length >= 1, 'Bold rendered');
assert.ok(notesEl.querySelectorAll('code').length >= 1, 'Code span rendered');

// 3. Click Download Now -> invokes bridge download
const dlBtn = doc.querySelector('[data-testid="app-update-modal-download-btn"]');
assert.ok(dlBtn, 'Modal Download Now button present');
dlBtn.click();
assert.ok(bridgeCalls.some(c => c[0] === 'download'), 'downloadAppUpdate invoked');

// 4. Push live downloading progress, close modal -> floating pill shows live %
sandbox.__onAgAppUpdateState({
  ...updateState,
  state: 'downloading',
  progressPercent: 42,
  downloadedBytes: 12 * 1024 * 1024,
  totalBytes: 28 * 1024 * 1024
});
const hideBtn = doc.querySelector('[data-testid="app-update-modal-hide-btn"]');
assert.ok(hideBtn, 'Hide button visible while downloading');
hideBtn.click();
assert.strictEqual(doc.querySelector('[data-testid="app-update-modal"]'), null, 'Modal closed cleanly');
const pill = doc.querySelector('[data-testid="app-update-floating-pill"]');
assert.ok(pill, 'Floating pill appears while download runs in background');
assert.ok(pill.textContent.includes('42%'), 'Floating pill shows live download percentage: ' + pill.textContent);

// 5. Push ready state -> pill stays visible & does NOT re-auto-pop modal, clicking pill opens Install Now
sandbox.__onAgAppUpdateState({
  ...updateState,
  state: 'ready',
  progressPercent: 100,
  checksumVerified: true,
  downloadedPath: '/cache/updates/paragrav-v1.2.0-arm64.apk'
});
assert.strictEqual(doc.querySelector('[data-testid="app-update-modal"]'), null, 'Modal does not re-auto-pop for same version');
const readyPill = doc.querySelector('[data-testid="app-update-floating-pill"]');
assert.ok(readyPill && readyPill.textContent.includes('ready'), 'Ready pill visible: ' + (readyPill && readyPill.textContent));
readyPill.click();

const installBtn = doc.querySelector('[data-testid="app-update-modal-install-btn"]');
assert.ok(installBtn, 'Install Now button shown in reopened modal');
installBtn.click();
assert.ok(bridgeCalls.some(c => c[0] === 'install'), 'installAppUpdate invoked on explicit Install click');

console.log('ANDROID_APP_UPDATES_UI_TEST_OK');
`
	cmd := exec.Command(nodeBin, "-e", script, bundlePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("app_updates.js Android UI harness failed: %v\n%s", err, string(out))
	}
}

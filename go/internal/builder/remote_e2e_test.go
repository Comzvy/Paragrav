package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func locateHeadlessChromiumForTest() string {
	var candidates []string
	if envBin := strings.TrimSpace(os.Getenv("CHROME_BIN")); envBin != "" {
		candidates = append(candidates, envBin)
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		)
	} else {
		for _, bin := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func ensureBuiltWebDirForRemoteTests(t *testing.T) string {
	t.Helper()
	webDir, err := filepath.Abs(filepath.Join("..", "..", "..", "web"))
	if err != nil {
		t.Fatalf("resolve web dir: %v", err)
	}
	mainOut := filepath.Join(webDir, "generated", "main.js")
	remoteOut := filepath.Join(webDir, "generated", "patches", "remote_desktop.js")
	bridgeOut := filepath.Join(webDir, "generated", "bridge.core.js")
	needBuild := false
	for _, p := range []string{mainOut, remoteOut, bridgeOut} {
		if _, statErr := os.Stat(p); statErr != nil {
			needBuild = true
			break
		}
	}
	if !needBuild {
		if rawMain, rErr := os.ReadFile(mainOut); rErr != nil || !strings.Contains(string(rawMain), "__agRemoteControlBootPatch") {
			needBuild = true
		}
	}
	if needBuild {
		if _, bErr := BuildWebBundles(WebBuildOptions{WebDir: webDir}); bErr != nil {
			t.Fatalf("BuildWebBundles failed: %v", bErr)
		}
	}
	return webDir
}

// TestRemoteBundlesNodeSimulationAndPingPongOverlayLifecycle verifies both:
//  1. LAN Remote (`bridge.core.js` on non-loopback `http://192.168.1.42:45263/` without
//     `window.chrome.webview` or `window.Android`): preserves same-origin LAN endpoints,
//     rewrites relative ConnectRPC fetches onto the LAN origin with `same-origin` credentials,
//     never leaks to `127.0.0.1:45263`, and still blocks untrusted cross-origin `?endpoints=` query injection.
//  2. Relay Remote (`remote_desktop.js` + `theme-bootstrap.js` + `ambient_theme.js` +
//     `app_updates.js` + `ai_models_menu.js` + `agent_notifications.js` with `isRemoteControl: true`
//     and `window.AgyRemoteBridge`, without `window.Android`): replies `pong` to `MessagePort` `ping`,
//     refreshes ports on `PROXY_PORT_REFRESH_REQUEST`, keeps `#agy-remote-status-overlay` visible
//     until `#root` mounts actual children, and dismisses the overlay once `#root` mounts UI.
func TestRemoteBundlesNodeSimulationAndPingPongOverlayLifecycle(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	webDir := ensureBuiltWebDirForRemoteTests(t)

	script := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const assert = require('assert');

const webDir = process.argv[1];

(async () => {
// --- PART 1: LAN Remote bridge.core.js non-loopback origin & ?endpoints= security guard ---
{
  const bridgeSrc = fs.readFileSync(path.join(webDir, 'generated', 'bridge.core.js'), 'utf8');
  const fetchCalls = [];
  const loc = {
    protocol: 'http:',
    hostname: '192.168.1.42',
    host: '192.168.1.42:45263',
    port: '45263',
    origin: 'http://192.168.1.42:45263',
    pathname: '/',
    search: '?endpoints=' + encodeURIComponent('core=http://evil.example:9999'),
    hash: '',
    href: 'http://192.168.1.42:45263/?endpoints=core%3Dhttp%3A%2F%2Fevil.example%3A9999'
  };
  class FakeRequest {
    constructor(url, init = {}) {
      this.url = url;
      this.method = init.method || 'POST';
      this.headers = new Headers(init.headers || {});
      this._body = init.body || '{}';
      this.signal = init.signal || null;
    }
    clone() { return this; }
    arrayBuffer() { return Promise.resolve(Buffer.from(String(this._body))); }
  }
  const win = {
    location: loc,
    history: { state: null, replaceState() {} },
    document: { cookie: '', querySelector() { return null; } },
    Headers,
    URL,
    URLSearchParams,
    Request: FakeRequest,
    __AG_CSRF__: 'lan-csrf-tok-123',
    __APP_CONFIG__: {
      productName: 'Paragrav',
      engineBaseUrl: 'http://192.168.1.42:45263',
      enginePort: 45263,
      csrfToken: 'lan-csrf-tok-123'
    },
    __AG_ENDPOINTS__: {
      core: 'http://192.168.1.42:45263',
      core_http: 'http://192.168.1.42:45263',
      enginePort: 45263
    },
    fetch: (u, opts) => {
      fetchCalls.push({ url: String(u), opts });
      return Promise.resolve({ ok: true, status: 200, url: String(u) });
    },
    console,
    setTimeout,
    clearTimeout
  };
  win.window = win;
  win.globalThis = win;
  win.self = win;
  vm.runInNewContext(bridgeSrc, win, { filename: 'bridge.core.js' });

  // Untrusted evil.example query param MUST be rejected while trusted same-origin LAN endpoint is preserved!
  assert.strictEqual(win.__AG_ENDPOINTS__.core, 'http://192.168.1.42:45263');
  assert.strictEqual(win.__AG_ENDPOINTS__.core_http, 'http://192.168.1.42:45263');

  // Relative ConnectRPC string fetch MUST route to 192.168.1.42:45263, NEVER 127.0.0.1:45263
  win.fetch('/exa.language_server_pb.LanguageServerService/GetUserStatus', { method: 'POST', body: '{}' });
  assert.strictEqual(fetchCalls.length, 1);
  assert.ok(fetchCalls[0].url.startsWith('http://192.168.1.42:45263/exa.language_server_pb.LanguageServerService/GetUserStatus'),
    'unexpected fetch URL: ' + fetchCalls[0].url);
  assert.ok(!fetchCalls[0].url.includes('127.0.0.1'), 'must never leak 127.0.0.1 on LAN Remote');

  // Request-object rewrite MUST use credentials: 'same-origin' (not 'omit') so paragrav_remote_session cookie is sent!
  const req = new FakeRequest('file:///exa.language_server_pb.LanguageServerService/GetAuthStatus', { method: 'POST', body: '{}' });
  await win.fetch(req);
  assert.strictEqual(fetchCalls.length, 2);
  assert.ok(fetchCalls[1].url.startsWith('http://192.168.1.42:45263/exa.language_server_pb.LanguageServerService/GetAuthStatus'));
  assert.strictEqual(fetchCalls[1].opts.credentials, 'same-origin');
}

// --- PART 2: Relay Remote transport ping/pong, port refresh, overlay lifecycle & all patch bundles ---
await (async () => {
  class FakeEl {
    constructor(tag) {
      this.tagName = String(tag || 'DIV').toUpperCase();
      this.nodeType = 1;
      this.children = [];
      this.childNodes = this.children;
      this.parentNode = null;
      this.parentElement = null;
      this.attrs = Object.create(null);
      this.style = { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ''; }, removeProperty(k) { delete this[k]; } };
      this.className = '';
      this.id = '';
      this._text = '';
      this.listeners = Object.create(null);
      this.classList = {
        add: (...c) => { for (const x of c) if (!this.className.split(/\s+/).includes(x)) this.className = (this.className + ' ' + x).trim(); },
        remove: (...c) => { this.className = this.className.split(/\s+/).filter(x => !c.includes(x)).join(' '); },
        contains: (x) => this.className.split(/\s+/).includes(x),
        toggle: (x, f) => { if (f === undefined ? !this.classList.contains(x) : f) this.classList.add(x); else this.classList.remove(x); }
      };
    }
    get childElementCount() { return this.children.length; }
    get firstElementChild() { return this.children[0] || null; }
    get firstChild() { return this.children[0] || null; }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    set textContent(v) { this._text = String(v == null ? '' : v); this.children.length = 0; }
    get innerHTML() { return this._text; }
    set innerHTML(v) { this._text = String(v == null ? '' : v); this.children.length = 0; }
    setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'id') this.id = String(v); if (k === 'class') this.className = String(v); }
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    removeAttribute(k) { delete this.attrs[k]; }
    appendChild(c) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this; c.parentElement = this; this.children.push(c);
      notifyMutation();
      return c;
    }
    insertBefore(c, ref) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this; c.parentElement = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i >= 0) this.children.splice(i, 0, c); else this.children.push(c);
      notifyMutation();
      return c;
    }
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; c.parentElement = null; notifyMutation(); }
      return c;
    }
    contains(n) { let cur = n; while (cur) { if (cur === this) return true; cur = cur.parentNode; } return false; }
    addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
    removeEventListener(ev, fn) { const a = this.listeners[ev]; if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } }
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const ch of node.children) {
          if (sel.startsWith('#') && ch.id === sel.slice(1)) out.push(ch);
          else if (sel.startsWith('.') && ch.classList.contains(sel.slice(1))) out.push(ch);
          else if (sel === '[data-testid="conversation-list-sidebar"]' && ch.getAttribute('data-testid') === 'conversation-list-sidebar') out.push(ch);
          walk(ch);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  }

  const observers = new Set();
  function notifyMutation() {
    for (const cb of observers) {
      try { cb([]); } catch (_) {}
    }
  }
  class FakeMutationObserver {
    constructor(cb) { this.cb = cb; }
    observe() { observers.add(this.cb); }
    disconnect() { observers.delete(this.cb); }
  }

  let activeWs = null;
  class FakeWebSocket {
    constructor(url) {
      this.url = url;
      this.readyState = 0;
      this.sent = [];
      activeWs = this;
      setImmediate(() => {
        this.readyState = 1;
        if (this.onopen) this.onopen();
      });
    }
    send(s) { this.sent.push(JSON.parse(s)); }
    close() { this.readyState = 3; }
  }
  FakeWebSocket.CONNECTING = 0;
  FakeWebSocket.OPEN = 1;
  FakeWebSocket.CLOSING = 2;
  FakeWebSocket.CLOSED = 3;

  const htmlEl = new FakeEl('html');
  const headEl = new FakeEl('head');
  const bodyEl = new FakeEl('body');
  const rootEl = new FakeEl('div');
  rootEl.setAttribute('id', 'root');
  bodyEl.appendChild(rootEl);

  const winListeners = Object.create(null);
  const storage = new Map();
  const localStorage = {
    getItem: (k) => storage.has(k) ? storage.get(k) : null,
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k)
  };

  const BRIDGE_TOK = 'relay-bridge-tok-999';
  const win = {
    __APP_CONFIG__: { productName: 'Paragrav', isRemoteControl: true, appVersion: '1.0.0', coreVersion: '2.42.0', theme: 'dark' },
    __AG_REMOTE_TARGET__: {
      uuid: '11111111-2222-3333-4444-555555555555',
      name: 'Studio-PC',
      sessionId: 'sess-rc-1',
      wsUrl: 'ws://127.0.0.1:45262/_agy_relay/ws?token=abcdef123456',
      relayOrigin: 'http://127.0.0.1:45262'
    },
    __AG_REMOTE_BRIDGE_TOKEN__: BRIDGE_TOK,
    __AG_HOST_THEME__: 'dark',
    __AG_RESOLVED_THEME__: 'dark',
    __AG_SYSTEM_THEME__: 'dark',
    __AG_AMBIENT_THEME__: { enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich' },
    AgyRemoteBridge: {
      getWorkspaceState: () => JSON.stringify({ ok: true, activeWorkspace: 'desktop', connected: true, uuid: '11111111-2222-3333-4444-555555555555', name: 'Studio-PC' }),
      switchToLocal: () => {},
      connectDesktop: () => true,
      disconnectDesktop: () => {},
      fetchRemoteInstancesAsync: () => {},
      getRemoteConfig: () => JSON.stringify({ ok: true, openInApp: true, lastUuid: '', desktops: [] }),
      saveRemoteDesktop: () => JSON.stringify({ ok: true, desktops: [] }),
      deleteRemoteDesktop: () => JSON.stringify({ ok: true, desktops: [] }),
      getRemoteByokState: () => JSON.stringify({ ok: true, enabled: false, active: false, busy: false, mode: 'loopback', autoSync: false, detectedLanIps: [], modelCount: 0, hasAndroidProfiles: false, status: 'idle', message: '' }),
      saveRemoteByokPrefs: () => JSON.stringify({ ok: true, status: 'idle' }),
      enableRemoteByokAsync: () => {},
      disableRemoteByokAsync: () => {},
      getCachedRemoteDesktopAiConfig: () => JSON.stringify({ ok: true, loaded: false, supported: true }),
      loadRemoteDesktopAiConfigAsync: () => {},
      saveRemoteDesktopAiConfigAsync: () => {},
      fetchRemoteDesktopAiModelsAsync: () => {},
      testRemoteDesktopAiProfileAsync: () => {}
    },
    location: {
      protocol: 'http:',
      hostname: '127.0.0.1',
      host: '127.0.0.1:45262',
      port: '45262',
      origin: 'http://127.0.0.1:45262',
      pathname: '/',
      search: '?hostTheme=dark&target=11111111-2222-3333-4444-555555555555',
      hash: '',
      href: 'http://127.0.0.1:45262/?hostTheme=dark&target=11111111-2222-3333-4444-555555555555'
    },
    history: { state: null, replaceState() {} },
    navigator: { userAgent: 'Mozilla/5.0 (Linux; Android 14; Pixel 8; wv) Mobile Safari/537.36', maxTouchPoints: 5 },
    matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }),
    getComputedStyle: () => ({ getPropertyValue() { return ''; } }),
    requestAnimationFrame: (fn) => setTimeout(fn, 0),
    cancelAnimationFrame: clearTimeout,
    addEventListener(ev, fn) { (winListeners[ev] = winListeners[ev] || []).push(fn); },
    removeEventListener(ev, fn) { const a = winListeners[ev]; if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } },
    dispatchEvent() {},
    postMessage(data, targetOrigin, transfer) {
      const ev = { source: win, origin: win.location.origin, data, ports: transfer || [] };
      setImmediate(() => {
        for (const fn of (winListeners.message || []).slice()) fn(ev);
      });
    },
    MessageChannel,
    WebSocket: FakeWebSocket,
    MutationObserver: FakeMutationObserver,
    Headers,
    URL,
    URLSearchParams,
    Uint8Array,
    ArrayBuffer,
    Buffer,
    btoa: (s) => Buffer.from(s, 'binary').toString('base64'),
    atob: (s) => Buffer.from(s, 'base64').toString('binary'),
    localStorage,
    fetch: () => Promise.resolve({ ok: true, status: 200, json: async () => ({}) }),
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    console
  };
  win.document = {
    readyState: 'complete',
    documentElement: htmlEl,
    head: headEl,
    body: bodyEl,
    cookie: '',
    createElement: (t) => new FakeEl(t),
    createElementNS: (_ns, t) => new FakeEl(t),
    createTextNode: (txt) => { const e = new FakeEl('#text'); e._text = String(txt); return e; },
    getElementById: (id) => (id === 'root' ? rootEl : (headEl.querySelector('#' + id) || bodyEl.querySelector('#' + id))),
    querySelector: (s) => headEl.querySelector(s) || bodyEl.querySelector(s),
    querySelectorAll: (s) => [...headEl.querySelectorAll(s), ...bodyEl.querySelectorAll(s)],
    addEventListener() {},
    removeEventListener() {}
  };
  win.window = win;
  win.globalThis = win;
  win.self = win;
  win.parent = win;
  win.top = win;
  const ctx = vm.createContext(win);
  const vmGlobal = vm.runInContext('this', ctx);
  ctx.window = vmGlobal;
  ctx.globalThis = vmGlobal;
  ctx.self = vmGlobal;
  ctx.parent = vmGlobal;
  ctx.top = vmGlobal;
  win.postMessage = function(data, targetOrigin, transfer) {
    const ev = { source: vmGlobal, origin: win.location.origin, data, ports: transfer || [] };
    setImmediate(() => {
      for (const fn of (winListeners.message || []).slice()) fn(ev);
    });
  };

  // Execute all boot & patch bundles in web/index.html order (without window.Android!)
  const bundles = [
    'generated/bridge.core.js',
    'generated/boot/theme-bootstrap.js',
    'generated/patches/ambient_theme.js',
    'generated/patches/ai_models_menu.js',
    'generated/patches/app_updates.js',
    'generated/patches/agent_notifications.js',
    'generated/patches/remote_desktop.js'
  ];
  for (const rel of bundles) {
    const code = fs.readFileSync(path.join(webDir, rel), 'utf8');
    vm.runInContext(code, ctx, { filename: rel });
  }

  // Simulate main.js XChannelTransport registering its INITIAL_CONFIG listener
  let receivedConfig = null;
  let clientPort = null;
  let refreshedConfig = null;
  win.addEventListener('message', function onMainJsMsg(e) {
    if (e.data && e.data.type === 'INITIAL_CONFIG') {
      receivedConfig = e.data;
      clientPort = e.ports[0];
    } else if (e.data && e.data.type === 'PROXY_PORT_REFRESH') {
      refreshedConfig = { data: e.data, port: e.ports[0] };
    }
  });

  await new Promise(r => setTimeout(r, 30));
  assert.ok(receivedConfig, 'INITIAL_CONFIG must be dispatched to main.js listener');
  assert.strictEqual(receivedConfig.proxyPortRefreshEnabled, true);
  assert.ok(clientPort, 'MessagePort must be transferred');

  // Verify overlay is initially present while #root has 0 children
  assert.ok(win.document.getElementById('agy-remote-status-overlay'), 'Remote status overlay must be mounted while #root is empty');

  // 1. Test MessagePort ping -> pong
  const portReplies = [];
  clientPort.onmessage = (ev) => portReplies.push(ev.data);
  clientPort.postMessage({ sessionId: receivedConfig.portSessionId, id: 77, kind: 'ping' });
  await new Promise(r => setTimeout(r, 20));
  assert.ok(portReplies.some(m => m.kind === 'pong' && m.id === 77 && m.sessionId === receivedConfig.portSessionId),
    'transport.js must reply pong to MessagePort liveness ping');

  // 2. Test unary data arriving BEFORE #root mounts UI -> overlay MUST STAY VISIBLE (no blank white screen!)
  clientPort.postMessage({ sessionId: receivedConfig.portSessionId, id: 1, kind: 'unary', path: '/exa.language_server_pb.LanguageServerService/GetLocalUserInfo', headers: {}, body: new Uint8Array(0) });
  await new Promise(r => setTimeout(r, 20));
  activeWs.onmessage({ data: JSON.stringify({ type: 'data', id: 1, chunkB64: Buffer.from('{}').toString('base64'), headers: { 'content-type': 'application/json' } }) });
  await new Promise(r => setTimeout(r, 20));
  assert.strictEqual(rootEl.childElementCount, 0);
  assert.ok(win.document.getElementById('agy-remote-status-overlay'),
    'Overlay MUST NOT disappear on first unary packet while #root still has 0 children!');

  // 3. Once React renders UI into #root, overlay MUST automatically dismiss!
  const workspaceShell = new FakeEl('div');
  workspaceShell.className = 'agy-shell';
  rootEl.appendChild(workspaceShell);
  await new Promise(r => setTimeout(r, 20));
  assert.strictEqual(win.document.getElementById('agy-remote-status-overlay'), null,
    'Overlay must automatically dismiss as soon as #root mounts children');

  // 4. Test PROXY_PORT_REFRESH_REQUEST mints a live replacement MessagePort that also answers ping -> pong
  win.postMessage({ type: 'PROXY_PORT_REFRESH_REQUEST' }, win.location.origin);
  await new Promise(r => setTimeout(r, 30));
  assert.ok(refreshedConfig && refreshedConfig.port, 'PROXY_PORT_REFRESH must deliver a replacement MessagePort');
  const refreshedReplies = [];
  refreshedConfig.port.onmessage = (ev) => refreshedReplies.push(ev.data);
  refreshedConfig.port.postMessage({ sessionId: refreshedConfig.data.portSessionId, id: 88, kind: 'ping' });
  await new Promise(r => setTimeout(r, 20));
  assert.ok(refreshedReplies.some(m => m.kind === 'pong' && m.id === 88), 'refreshed MessagePort must answer ping');
  try { clientPort.close(); } catch (_) {}
  try { refreshedConfig.port.close(); } catch (_) {}

  // 5. Slow-load regression guard: even if the 1500ms fallback fires before main.js registers its
  // INITIAL_CONFIG listener, registering the listener later MUST still receive a fresh live MessagePort.
  await (async () => {
    const delayedListeners = Object.create(null);
    const scheduledTimeouts = [];
    const docListeners = Object.create(null);
    const lateWin = {
      __APP_CONFIG__: { productName: 'Paragrav', isRemoteControl: true, appVersion: '1.0.0', coreVersion: '2.42.0', theme: 'dark' },
      __AG_REMOTE_TARGET__: {
        uuid: '11111111-2222-3333-4444-555555555555',
        name: 'Studio-PC',
        sessionId: 'sess-rc-late',
        wsUrl: 'ws://127.0.0.1:45262/_agy_relay/ws?token=abcdef123456',
        relayOrigin: 'http://127.0.0.1:45262'
      },
      location: { protocol: 'http:', hostname: '127.0.0.1', host: '127.0.0.1:45262', port: '45262', origin: 'http://127.0.0.1:45262', pathname: '/', search: '', hash: '', href: 'http://127.0.0.1:45262/' },
      addEventListener(ev, fn) { (delayedListeners[ev] = delayedListeners[ev] || []).push(fn); },
      removeEventListener(ev, fn) { const a = delayedListeners[ev]; if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } },
      MessageChannel,
      WebSocket: FakeWebSocket,
      URL,
      Uint8Array,
      btoa: (s) => Buffer.from(s, 'binary').toString('base64'),
      atob: (s) => Buffer.from(s, 'base64').toString('binary'),
      setTimeout: (fn, ms) => { scheduledTimeouts.push({ fn, ms }); return scheduledTimeouts.length; },
      clearTimeout: () => {},
      console
    };
    lateWin.document = {
      readyState: 'loading',
      addEventListener(ev, fn) { (docListeners[ev] = docListeners[ev] || []).push(fn); },
      removeEventListener() {}
    };
    const lateCtx = vm.createContext(lateWin);
    const lateGlobal = vm.runInContext('this', lateCtx);
    lateCtx.window = lateGlobal;
    lateCtx.globalThis = lateGlobal;
    lateCtx.self = lateGlobal;
    lateCtx.parent = lateGlobal;
    lateWin.postMessage = function (data, _origin, transfer) {
      const ev = { source: lateGlobal, origin: lateWin.location.origin, data, ports: transfer || [] };
      setImmediate(() => {
        for (const fn of (delayedListeners.message || []).slice()) fn(ev);
      });
    };
    const remoteSrc = fs.readFileSync(path.join(webDir, 'generated', 'patches', 'remote_desktop.js'), 'utf8');
    vm.runInContext(remoteSrc, lateCtx, { filename: 'generated/patches/remote_desktop.js' });

    // While readyState === 'loading', fallback timer must wait for DOMContentLoaded (never fire prematurely).
    assert.strictEqual(scheduledTimeouts.filter(t => t.ms === 1500).length, 0,
      '1500ms fallback must wait until DOMContentLoaded while document is still loading');
    for (const fn of (docListeners.DOMContentLoaded || [])) fn();
    const fallbacks = scheduledTimeouts.filter(t => t.ms === 1500);
    assert.strictEqual(fallbacks.length, 1, 'Expected 1500ms fallback scheduled after DOMContentLoaded');

    // Simulate fallback firing BEFORE main.js registers its INITIAL_CONFIG listener.
    fallbacks[0].fn();
    await new Promise(r => setTimeout(r, 15));

    // Now main.js registers its listener late — it MUST still receive INITIAL_CONFIG and a working port!
    let lateCfg = null;
    let latePort = null;
    lateWin.addEventListener('message', function lateMainListener(e) {
      if (e.data && e.data.type === 'INITIAL_CONFIG') {
        lateCfg = e.data;
        latePort = e.ports[0];
      }
    });
    await new Promise(r => setTimeout(r, 25));
    assert.ok(lateCfg && latePort, 'Late INITIAL_CONFIG listener must still receive config + fresh MessagePort after premature fallback');
    const lateReplies = [];
    latePort.onmessage = (ev) => lateReplies.push(ev.data);
    latePort.postMessage({ sessionId: lateCfg.portSessionId, id: 99, kind: 'ping' });
    await new Promise(r => setTimeout(r, 20));
    assert.ok(lateReplies.some(m => m.kind === 'pong' && m.id === 99), 'Fresh MessagePort after premature fallback must answer ping');
    try { latePort.close(); } catch (_) {}
  })();

  console.log('REMOTE_NODE_SIM_OK');
  process.exit(0);
})();
})().catch(err => { console.error(err); process.exit(1); });
`
	cmd := exec.Command(nodeBin, "-e", script, webDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node Remote simulation failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "REMOTE_NODE_SIM_OK") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}

// TestRelayRemoteFullBrowserBundlesMountWithEmptyJetboxStateE2E boots a full
// RemoteRelayServer-equivalent HTTP + RFC 6455 WebSocket server over the real
// `web/index.html` and all 20 generated JS bundles (with 0-byte empty
// `JetboxSubscribeToStateResponse{}`, `isRemoteControl: true`, `window.AgyRemoteBridge`
// present, and `window.Android` absent) in Headless Chromium and proves every
// `<script src>` resolves 200 OK, zero uncaught exceptions occur, and React
// mounts the workspace UI into `#root` without getting stuck on a blank white screen.
func TestRelayRemoteFullBrowserBundlesMountWithEmptyJetboxStateE2E(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	chromeBin := locateHeadlessChromiumForTest()
	if chromeBin == "" {
		t.Skip("headless Chromium/Edge not installed on host")
	}
	webDir := ensureBuiltWebDirForRemoteTests(t)

	script := `
import http from 'node:http';
import net from 'node:net';
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import os from 'node:os';
import assert from 'node:assert';
import { spawn } from 'node:child_process';

const [webDir, chromeBin] = process.argv.slice(2);
const MIME = {
  '.html': 'text/html; charset=UTF-8',
  '.js': 'application/javascript; charset=UTF-8',
  '.mjs': 'application/javascript; charset=UTF-8',
  '.css': 'text/css; charset=UTF-8',
  '.json': 'application/json; charset=UTF-8',
  '.svg': 'image/svg+xml; charset=UTF-8',
  '.png': 'image/png',
  '.mp3': 'audio/mpeg',
  '.woff2': 'font/woff2',
  '.ttf': 'font/ttf',
};
const quoteJson = (s) => JSON.stringify(s || '').replace(/</g, '\\u003c').replace(/>/g, '\\u003e');

const relayToken = crypto.randomBytes(32).toString('hex');
const bootToken = crypto.randomBytes(32).toString('hex');
const sessionCookieToken = crypto.randomBytes(32).toString('hex');
const remoteBridgeToken = crypto.randomBytes(24).toString('hex');
const targetUuid = '11111111-2222-3333-4444-555555555555';
const targetName = 'Desktop-E2E';
const sessionId = 'agy-rc-e2e-1';
const scriptStatuses = new Map();

const server = http.createServer((req, res) => {
  const rawUrl = req.url || '/';
  const qIdx = rawUrl.indexOf('?');
  const urlPath = qIdx >= 0 ? rawUrl.slice(0, qIdx) : rawUrl;
  const query = qIdx >= 0 ? rawUrl.slice(qIdx + 1) : '';

  if (urlPath === '/' || urlPath === '/index.html') {
    const params = new URLSearchParams(query);
    const validBoot = params.get('boot') === bootToken;
    const validCookie = (req.headers.cookie || '').includes('agy_remote_session=' + sessionCookieToken);
    if (!validBoot && !validCookie) {
      res.writeHead(403); res.end('Forbidden'); return;
    }
    const port = server.address().port;
    const origin = 'http://127.0.0.1:' + port;
    const wsUrl = 'ws://127.0.0.1:' + port + '/_agy_relay/ws?token=' + relayToken;
    const csp = "default-src 'self' " + origin + " https: data: blob:; " +
      "script-src 'self' 'unsafe-inline' 'unsafe-eval' blob: data:; " +
      "style-src 'self' 'unsafe-inline' https:; " +
      "img-src 'self' " + origin + " https: data: blob:; font-src 'self' https: data:; media-src 'self' https: data: blob:; " +
      "connect-src 'self' " + origin + " http://localhost:* http://127.0.0.1:* ws://127.0.0.1:" + port + " https: wss: ws:; " +
      "frame-src 'self' https: http://localhost:* http://127.0.0.1:* data: blob:; worker-src 'self' blob: data:; object-src 'none'; base-uri 'self'";
    const boot = '<meta http-equiv="Content-Security-Policy" content="' + csp + '">' +
      '<script>(function(){' +
      'window.__APP_CONFIG__={"productName":"Paragrav","isRemoteControl":true,"appVersion":"1.0.0","coreVersion":"2.42.0","theme":"light"};' +
      'window.__AG_REMOTE_TARGET__={"uuid":' + quoteJson(targetUuid) + ',"name":' + quoteJson(targetName) + ',"sessionId":' + quoteJson(sessionId) + ',"wsUrl":' + quoteJson(wsUrl) + ',"relayOrigin":' + quoteJson(origin) + '};' +
      'window.__AG_REMOTE_BRIDGE_TOKEN__=' + quoteJson(remoteBridgeToken) + ';' +
      'window.__AG_HOST_THEME__="light";window.__AG_RESOLVED_THEME__="light";window.__AG_SYSTEM_THEME__="light";' +
      'window.__AG_AMBIENT_THEME__={"enabled":false};' +
      '})();</script>';

    const nonce = relayToken.slice(0, 8);
    let html = fs.readFileSync(path.join(webDir, 'index.html'), 'utf8');
    html = html.replace(/(<(?:script|link)\b[^>]*?\b(?:src|href)\s*=\s*)(["'])(\.\/[^"']+)\2/gi, (_m, pfx, q, u) => {
      const sep = u.includes('?') ? '&' : '?';
      return pfx + q + u + sep + 'v=' + nonce + q;
    });
    const hIdx = html.indexOf('<head>');
    const injected = hIdx >= 0 ? html.slice(0, hIdx + 6) + '\n' + boot + html.slice(hIdx + 6) : boot + html;
    const hdrs = { 'Content-Type': 'text/html; charset=UTF-8', 'Cache-Control': 'no-store' };
    if (validBoot) hdrs['Set-Cookie'] = 'agy_remote_session=' + sessionCookieToken + '; HttpOnly; SameSite=Strict; Path=/';
    res.writeHead(200, hdrs);
    res.end(injected);
    return;
  }

  const relPath = urlPath.replace(/^\/+/, '');
  const fp = path.join(webDir, relPath);
  if (!relPath || relPath.includes('..') || !fs.existsSync(fp) || !fs.statSync(fp).isFile()) {
    if (relPath.endsWith('.js')) scriptStatuses.set(relPath, 404);
    res.writeHead(404); res.end('Not Found'); return;
  }
  if (relPath.endsWith('.js')) scriptStatuses.set(relPath, 200);
  res.writeHead(200, { 'Content-Type': MIME[path.extname(fp).toLowerCase()] || 'application/octet-stream', 'Cache-Control': 'no-cache, no-store, must-revalidate' });
  fs.createReadStream(fp).pipe(res);
});

server.on('upgrade', (req, socket) => {
  socket.on('error', () => {});
  const u = new URL(req.url, 'http://127.0.0.1');
  if (u.pathname !== '/_agy_relay/ws' || u.searchParams.get('token') !== relayToken) {
    socket.write('HTTP/1.1 403 Forbidden\r\n\r\n'); socket.destroy(); return;
  }
  const accept = crypto.createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ' + accept + '\r\n\r\n');

  const sendWs = (obj) => {
    const data = Buffer.from(JSON.stringify(obj), 'utf8');
    let hdr;
    if (data.length < 126) hdr = Buffer.from([0x81, data.length]);
    else { hdr = Buffer.alloc(4); hdr[0] = 0x81; hdr[1] = 126; hdr.writeUInt16BE(data.length, 2); }
    try { socket.write(Buffer.concat([hdr, data])); } catch {}
  };

  let buf = Buffer.alloc(0);
  socket.on('data', (chunk) => {
    buf = Buffer.concat([buf, chunk]);
    while (buf.length >= 2) {
      const opcode = buf[0] & 0x0f;
      const masked = (buf[1] & 0x80) !== 0;
      let len = buf[1] & 0x7f, offset = 2;
      if (len === 126) { if (buf.length < 4) return; len = buf.readUInt16BE(2); offset = 4; }
      else if (len === 127) { if (buf.length < 10) return; len = Number(buf.readBigUInt64BE(2)); offset = 10; }
      const maskLen = masked ? 4 : 0;
      if (buf.length < offset + maskLen + len) return;
      const payload = Buffer.from(buf.subarray(offset + maskLen, offset + maskLen + len));
      if (masked) { const m = buf.subarray(offset, offset + 4); for (let i = 0; i < payload.length; i++) payload[i] ^= m[i & 3]; }
      buf = buf.subarray(offset + maskLen + len);
      if (opcode === 0x8) { socket.end(); return; }
      if (opcode === 0x1) {
        try {
          const msg = JSON.parse(payload.toString('utf8'));
          if (msg.type === 'unary') {
            const p = msg.path || '';
            let resp = {};
            if (p.endsWith('/GetLocalUserInfo')) resp = { email: 'user@example.com', name: 'Iyan' };
            else if (p.endsWith('/HasAuthToken')) resp = { hasToken: true };
            else if (p.endsWith('/GetAuthStatus')) resp = { authResult: { hasValidAuth: true } };
            else if (p.endsWith('/GetUserStatus')) resp = { userStatus: { name: 'Iyan', email: 'user@example.com', cascadeModelConfigData: { clientModelConfigs: [] } } };
            sendWs({ type: 'data', id: msg.id, chunkB64: Buffer.from(JSON.stringify(resp)).toString('base64'), headers: { 'content-type': 'application/json' } });
          } else if (msg.type === 'stream' && (msg.path || '').endsWith('/JetboxSubscribeToState')) {
            // Exact fresh Paragrav Desktop response: 0-byte JetboxSubscribeToStateResponse{} wrapped in 5-byte ConnectRPC frame
            sendWs({ type: 'data', id: msg.id, chunkB64: Buffer.from([0, 0, 0, 0, 0]).toString('base64'), headers: { 'content-type': 'application/connect+proto' } });
          }
        } catch {}
      }
    }
  });
});

await new Promise(r => server.listen(0, '127.0.0.1', r));
const port = server.address().port;
const bootUrl = 'http://127.0.0.1:' + port + '/?boot=' + encodeURIComponent(bootToken) + '&hostTheme=light&target=' + encodeURIComponent(targetUuid);

const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'paragrav-relay-e2e-'));
const debugPort = await new Promise((resolve) => {
  const srv = net.createServer();
  srv.listen(0, '127.0.0.1', () => {
    const p = srv.address().port;
    srv.close(() => resolve(p));
  });
});
const chrome = spawn(chromeBin, [
  '--headless=new', '--disable-gpu', '--no-sandbox', '--no-first-run', '--no-default-browser-check',
  '--remote-allow-origins=*', '--user-data-dir=' + userDataDir, '--remote-debugging-port=' + debugPort,
  '--window-size=390,844', 'about:blank'
], { stdio: ['ignore', 'ignore', 'pipe'] });
let chromeStderr = '';
chrome.stderr.on('data', (d) => { if (chromeStderr.length < 4096) chromeStderr += String(d); });

let ws;
try {
  let target = null;
  for (let i = 0; i < 200; i++) {
    try {
      const list = await (await fetch('http://127.0.0.1:' + debugPort + '/json/list')).json();
      target = list.find(t => t.type === 'page');
      if (target) break;
    } catch {}
    await new Promise(r => setTimeout(r, 100));
  }
  assert.ok(target, 'Chromium CDP page target did not start: ' + chromeStderr);
  ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise(r => ws.addEventListener('open', r, { once: true }));
  let nextId = 1;
  const pending = new Map();
  const exceptions = [];
  const consoleLogs = [];
  ws.addEventListener('message', (ev) => {
    const msg = JSON.parse(String(ev.data));
    if (msg.id && pending.has(msg.id)) {
      const p = pending.get(msg.id); pending.delete(msg.id);
      if (msg.error) p.reject(new Error(JSON.stringify(msg.error))); else p.resolve(msg.result);
    } else if (msg.method === 'Runtime.exceptionThrown') {
      const d = msg.params.exceptionDetails;
      exceptions.push((d.exception && d.exception.description) || d.text);
    } else if (msg.method === 'Runtime.consoleAPICalled') {
      if (consoleLogs.length < 40) {
        const text = (msg.params.args || []).map(a => a.value !== undefined ? String(a.value) : (a.description || a.type)).join(' ');
        consoleLogs.push(msg.params.type + ': ' + text);
      }
    }
  });
  const cdp = (method, params = {}) => new Promise((resolve, reject) => {
    const id = nextId++; pending.set(id, { resolve, reject }); ws.send(JSON.stringify({ id, method, params }));
  });

  await cdp('Page.enable');
  await cdp('Runtime.enable');
  await cdp('Page.bringToFront');
  await cdp('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2.75, mobile: true });
  await cdp('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 5 });
  await cdp('Page.addScriptToEvaluateOnNewDocument', {
    source: 'window.AgyRemoteBridge = {' +
      'getWorkspaceState: () => JSON.stringify({ ok: true, activeWorkspace: "desktop", connected: true, uuid: "11111111-2222-3333-4444-555555555555", name: "Desktop-E2E" }),' +
      'switchToLocal: () => {}, connectDesktop: () => true, disconnectDesktop: () => {}, fetchRemoteInstancesAsync: () => {},' +
      'getRemoteConfig: () => JSON.stringify({ ok: true, openInApp: true, lastUuid: "", desktops: [] }),' +
      'saveRemoteDesktop: () => JSON.stringify({ ok: true, desktops: [] }), deleteRemoteDesktop: () => JSON.stringify({ ok: true, desktops: [] }),' +
      'getRemoteByokState: () => JSON.stringify({ ok: true, enabled: false, active: false, busy: false, mode: "loopback", autoSync: false, detectedLanIps: [], modelCount: 0, hasAndroidProfiles: false, status: "idle", message: "" }),' +
      'saveRemoteByokPrefs: () => JSON.stringify({ ok: true, status: "idle" }), enableRemoteByokAsync: () => {}, disableRemoteByokAsync: () => {},' +
      'getCachedRemoteDesktopAiConfig: () => JSON.stringify({ ok: true, loaded: false, supported: true }), loadRemoteDesktopAiConfigAsync: () => {},' +
      'saveRemoteDesktopAiConfigAsync: () => {}, fetchRemoteDesktopAiModelsAsync: () => {}, testRemoteDesktopAiProfileAsync: () => {}' +
    '};'
  });

  await cdp('Page.navigate', { url: bootUrl });
  let domState = null;
  for (let i = 0; i < 120; i++) {
    await new Promise(r => setTimeout(r, 250));
    const ev = await cdp('Runtime.evaluate', {
      expression: 'JSON.stringify({ rootChildren: document.getElementById("root")?.children.length ?? 0, rootHtmlLen: document.getElementById("root")?.innerHTML.length ?? 0, overlay: !!document.getElementById("agy-remote-status-overlay"), transportInstalled: !!window.__AG_REMOTE_TRANSPORT_INSTALLED__, initialConfigReceived: !!window.__initialConfigReceived, remotePatchStatus: window.__AG_PATCH_STATUS__?.["patches/remote_desktop.js"] || null })',
      returnByValue: true
    });
    domState = JSON.parse(ev.result.value);
    if (domState.rootChildren > 0 && domState.rootHtmlLen > 1000 && !domState.overlay) break;
  }

  assert.strictEqual(exceptions.length, 0, 'Uncaught exceptions in Relay Remote E2E: ' + JSON.stringify(exceptions) + ' | domState=' + JSON.stringify(domState) + ' | scripts=' + JSON.stringify(Object.fromEntries(scriptStatuses)) + ' | console=' + JSON.stringify(consoleLogs));
  for (const reqScript of [
    'generated/bridge.core.js',
    'generated/boot/theme-bootstrap.js',
    'prism_bundle.js',
    'generated/main.js',
    'generated/patches/gemini_ui.js',
    'generated/patches/ambient_theme.js',
    'generated/patches/web_optimizations.js',
    'generated/patches/ai_models_menu.js',
    'generated/patches/app_updates.js',
    'generated/patches/agent_notifications.js',
    'generated/patches/remote_desktop.js'
  ]) {
    assert.strictEqual(scriptStatuses.get(reqScript), 200, 'Expected 200 OK for ' + reqScript + ', got ' + scriptStatuses.get(reqScript));
  }
  assert.ok(domState && domState.rootChildren > 0 && domState.rootHtmlLen > 1000, 'Expected non-blank mounted #root DOM, got ' + JSON.stringify(domState));
  assert.strictEqual(domState.overlay, false, 'Expected status overlay dismissed after #root mounted');
  console.log('RELAY_CHROME_E2E_OK');
} finally {
  try { if (ws) ws.close(); } catch {}
  try { chrome.kill(); } catch {}
  server.close();
  setTimeout(() => { try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {} }, 400);
}
`
	tmpScript := filepath.Join(t.TempDir(), "relay_e2e.mjs")
	if err := os.WriteFile(tmpScript, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, tmpScript, webDir, chromeBin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Relay Remote Chromium E2E failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "RELAY_CHROME_E2E_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

// TestDirectRemoteByokOnlyWebBehavior verifies account-free BYOK-only Direct Remote
// behavior in web/generated/patches/remote_desktop.js:
//  1. parseQrPayload accepts Direct LAN/HTTPS/paragrav:// pairing URLs, rejects unsafe/short tokens,
//     and preserves Cloud Relay URL/UUID parsing.
//  2. In Direct Remote mode (window.__AG_DIRECT_REMOTE__ = true without isRemoteControl: true),
//     remote_desktop.js routes workspace actions through window.AgyRemoteBridge, does NOT install
//     the Cloud MessagePort transport or blocking boot overlay, and never writes remote_token to localStorage.
func TestDirectRemoteByokOnlyWebBehavior(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	webDir := ensureBuiltWebDirForRemoteTests(t)

	script := `
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const assert = require('assert');

const webDir = process.argv[1];
const remoteSrc = fs.readFileSync(path.join(webDir, 'generated', 'patches', 'remote_desktop.js'), 'utf8');

class FakeEl {
  constructor(tag) {
    this.tagName = String(tag || 'DIV').toUpperCase();
    this.nodeType = 1;
    this.children = [];
    this.childNodes = this.children;
    this.parentNode = null;
    this.parentElement = null;
    this.attrs = Object.create(null);
    this.style = { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ''; }, removeProperty(k) { delete this[k]; } };
    this.className = '';
    this.id = '';
    this._text = '';
    this.listeners = Object.create(null);
  }
  get childElementCount() { return this.children.length; }
  get firstElementChild() { return this.children[0] || null; }
  get firstChild() { return this.children[0] || null; }
  get lastElementChild() { return this.children[this.children.length - 1] || null; }
  get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
  set textContent(v) { this._text = String(v == null ? '' : v); this.children.length = 0; }
  get innerHTML() { return this._text; }
  set innerHTML(v) { this._text = String(v == null ? '' : v); this.children.length = 0; }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'id') this.id = String(v); if (k === 'class') this.className = String(v); }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
  removeAttribute(k) { delete this.attrs[k]; }
  appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; c.parentElement = this; this.children.push(c); return c; }
  insertBefore(c, ref) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; c.parentElement = this; const i = ref ? this.children.indexOf(ref) : -1; if (i >= 0) this.children.splice(i, 0, c); else this.children.push(c); return c; }
  removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; c.parentElement = null; } return c; }
  contains(n) { let cur = n; while (cur) { if (cur === this) return true; cur = cur.parentNode; } return false; }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  removeEventListener(ev, fn) { const a = this.listeners[ev]; if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } }
  querySelectorAll(sel) {
    const out = [];
    const walk = (node) => {
      for (const ch of node.children) {
        if (sel.startsWith('#') && ch.id === sel.slice(1)) out.push(ch);
        else if (sel === '[data-testid="mobile-title-bar"]' && ch.getAttribute('data-testid') === 'mobile-title-bar') out.push(ch);
        else if (sel === '.agy-remote-topbar-name' && ch.className.split(/\s+/).includes('agy-remote-topbar-name')) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

const headEl = new FakeEl('head');
const bodyEl = new FakeEl('body');
const titleBar = new FakeEl('div');
titleBar.setAttribute('data-testid', 'mobile-title-bar');
bodyEl.appendChild(titleBar);

const storage = new Map();
const localStorage = {
  getItem: (k) => storage.has(k) ? storage.get(k) : null,
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k)
};

let switchedToLocal = false;
const BRIDGE_TOK = 'direct-bridge-tok-123';
const win = {
  __APP_CONFIG__: { productName: 'Paragrav', isRemoteControl: false },
  __AG_DIRECT_REMOTE__: true,
  __AG_LAN_REMOTE_CLIENT__: true,
  __AG_REMOTE_BRIDGE_TOKEN__: BRIDGE_TOK,
  __AG_REMOTE_TARGET__: {
    uuid: 'direct-1234567890ab',
    name: 'Workstation-BYOK',
    sessionId: 'agy-direct-1',
    mode: 'direct',
    relayOrigin: 'http://127.0.0.1:45262',
    directOrigin: 'http://192.168.1.42:45263'
  },
  AgyRemoteBridge: {
    getWorkspaceState(tok) {
      assert.strictEqual(tok, BRIDGE_TOK);
      return JSON.stringify({ ok: true, activeWorkspace: 'desktop', connected: true, uuid: 'direct-1234567890ab', name: 'Workstation-BYOK', mode: 'direct' });
    },
    switchToLocal(tok) {
      assert.strictEqual(tok, BRIDGE_TOK);
      switchedToLocal = true;
    },
    connectDesktop() { return true; },
    disconnectDesktop() {},
    fetchRemoteInstancesAsync() {},
    getRemoteConfig() { return JSON.stringify({ ok: true, desktops: [] }); },
    saveRemoteDesktop() { return JSON.stringify({ ok: false }); },
    deleteRemoteDesktop() { return JSON.stringify({ ok: true, desktops: [] }); }
  },
  Android: {
    // Desktop's own desktop-bridge.js is ALSO present as window.Android in Direct mode!
    getRemoteWorkspaceState() { throw new Error('Direct Remote must use AgyRemoteBridge, NOT Desktop window.Android!'); }
  },
  document: {
    readyState: 'complete',
    documentElement: new FakeEl('html'),
    head: headEl,
    body: bodyEl,
    createElement: (tag) => new FakeEl(tag),
    getElementById: (id) => bodyEl.querySelector('#' + id) || headEl.querySelector('#' + id),
    querySelector: (sel) => bodyEl.querySelector(sel) || headEl.querySelector(sel),
    querySelectorAll: (sel) => bodyEl.querySelectorAll(sel),
    addEventListener() {}
  },
  location: { origin: 'http://127.0.0.1:45262', href: 'http://127.0.0.1:45262/' },
  localStorage,
  URL,
  URLSearchParams,
  MutationObserver: class { observe() {} disconnect() {} },
  addEventListener() {},
  removeEventListener() {},
  setTimeout,
  clearTimeout,
  setInterval,
  clearInterval,
  console
};
win.window = win;
win.globalThis = win;
win.self = win;

vm.runInNewContext(remoteSrc, win, { filename: 'remote_desktop.js' });

// 1. Direct mode must NOT install Cloud MessagePort transport or blocking boot overlay
assert.strictEqual(Boolean(win.__AG_REMOTE_TRANSPORT_INSTALLED__), false, 'Direct Remote must not install Cloud MessagePort transport');
assert.strictEqual(win.document.getElementById('agy-remote-status-overlay'), null, 'Direct Remote must not show Cloud boot overlay');

// 2. Direct mode routes workspace state & switchToLocal through window.AgyRemoteBridge (NOT window.Android)
const st = win.__agRemoteDesktop.getWorkspaceState();
assert.strictEqual(st.activeWorkspace, 'desktop');
assert.strictEqual(st.mode, 'direct');
assert.strictEqual(st.name, 'Workstation-BYOK');
assert.strictEqual(win.__agRemoteDesktop.switchToLocal(), true);
assert.strictEqual(switchedToLocal, true);

// 3. Direct workspace switcher pill mounted in mobile-title-bar
const pill = win.document.getElementById('agy-direct-ws-pill');
assert.ok(pill, 'Expected Direct workspace pill mounted in mobile-title-bar');
assert.ok(pill.textContent.includes('Workstation-BYOK'), 'Pill should show Desktop name, got: ' + pill.textContent);

// 4. parseQrPayload covers LAN HTTP, HTTPS tunnel, paragrav:// wrapper, rejections, and Cloud Relay
const tok = 'abcdef0123456789abcdef0123456789';
const lanParsed = win.__agRemoteDesktop.parseQrPayload('http://192.168.1.42:45263/?remote_token=' + tok);
assert.ok(lanParsed && lanParsed.mode === 'direct' && lanParsed.origin === 'http://192.168.1.42:45263');
const tlsParsed = win.__agRemoteDesktop.parseQrPayload('https://my-pc.ts.net/?remote_token=' + tok);
assert.ok(tlsParsed && tlsParsed.mode === 'direct' && tlsParsed.origin === 'https://my-pc.ts.net');
const wrapParsed = win.__agRemoteDesktop.parseQrPayload('paragrav://?url=' + encodeURIComponent('http://192.168.1.42:45263/?remote_token=' + tok));
assert.ok(wrapParsed && wrapParsed.mode === 'direct' && wrapParsed.origin === 'http://192.168.1.42:45263');

assert.strictEqual(win.__agRemoteDesktop.parseQrPayload('http://192.168.1.42:45263/?remote_token=short'), null);
assert.strictEqual(win.__agRemoteDesktop.parseQrPayload('http://user:pass@192.168.1.42:45263/?remote_token=' + tok), null);
assert.strictEqual(win.__agRemoteDesktop.parseQrPayload('http://192.168.1.42:45263/../etc/?remote_token=' + tok), null);

const cloudParsed = win.__agRemoteDesktop.parseQrPayload('https://antigravity.google/remote/r/51b06cc8-fc33-4275-8abc-1234567890ab');
assert.ok(cloudParsed && cloudParsed.mode === 'cloud' && cloudParsed.instanceId === '51b06cc8-fc33-4275-8abc-1234567890ab');

console.log('DIRECT_REMOTE_WEB_OK');
`
	cmd := exec.Command(nodeBin, "-e", script, webDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Direct Remote web simulation failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "DIRECT_REMOTE_WEB_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

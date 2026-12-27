package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRemoteDesktopLocalAiUiInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	menuBundle := filepath.Join(repoRoot, "web", "generated", "patches", "ai_models_menu.js")
	if _, err := os.Stat(menuBundle); err != nil {
		t.Skipf("generated ai_models_menu.js not built yet at %s", menuBundle)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const MENU_FILE = path.join(root, 'web/generated/patches/ai_models_menu.js');

function makeStyle() {
  const map = new Map();
  return {
    display: '', width: '', justifyContent: '', gap: '', flex: '', minWidth: '', fontSize: '', fontWeight: '', marginTop: '',
    setProperty(k, v) { map.set(k, String(v)); },
    getPropertyValue(k) { return map.get(k) || ''; },
    removeProperty(k) { map.delete(k); }
  };
}
function makeClassList(el) {
  const tokens = () => String(el.className || '').split(/\s+/).filter(Boolean);
  const save = (set) => { el.className = Array.from(set).join(' '); };
  return {
    add(...cls) { const s = new Set(tokens()); cls.forEach(c => s.add(c)); save(s); },
    remove(...cls) { const s = new Set(tokens()); cls.forEach(c => s.delete(c)); save(s); },
    contains(c) { return tokens().includes(c); },
    toggle(c, f) {
      const s = new Set(tokens());
      if (f === undefined) { if (s.has(c)) { s.delete(c); save(s); return false; } s.add(c); save(s); return true; }
      if (f) { s.add(c); save(s); return true; }
      s.delete(c); save(s); return false;
    }
  };
}
function makeEl(tag, doc) {
  const attrs = new Map();
  const listeners = new Map();
  let _innerHTML = '';
  const el = {
    tagName: String(tag).toUpperCase(),
    id: '',
    className: '',
    type: '',
    value: '',
    checked: false,
    disabled: false,
    placeholder: '',
    title: '',
    textContent: '',
    scrollTop: 0,
    scrollHeight: 0,
    style: makeStyle(),
    children: [],
    childNodes: [],
    parentNode: null,
    get parentElement() { return this.parentNode; },
    ownerDocument: doc,
    get innerHTML() { return _innerHTML; },
    set innerHTML(v) {
      _innerHTML = String(v || '');
      if (_innerHTML === '') {
        this.children.forEach(c => { c.parentNode = null; });
        this.children = [];
        this.childNodes = [];
      }
    },
    get firstChild() { return this.children[0] || null; },
    get childElementCount() { return this.children.length; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === 'id') this.id = String(v); },
    getAttribute(k) { if (k === 'id' && this.id) return this.id; return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k) || (k === 'id' && Boolean(this.id)); },
    appendChild(c) {
      if (!c) return c;
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      this.children.push(c);
      this.childNodes.push(c);
      return c;
    },
    insertBefore(c, r) {
      if (!c) return c;
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const i = r ? this.children.indexOf(r) : -1;
      if (i === -1) { this.children.push(c); this.childNodes.push(c); }
      else { this.children.splice(i, 0, c); this.childNodes.splice(i, 0, c); }
      return c;
    },
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; }
      const j = this.childNodes.indexOf(c);
      if (j >= 0) this.childNodes.splice(j, 1);
      return c;
    },
    contains(target) {
      if (!target) return false;
      if (target === this) return true;
      for (const c of this.children) { if (c.contains && c.contains(target)) return true; }
      return false;
    },
    focus() {},
    addEventListener(ev, fn) { if (!listeners.has(ev)) listeners.set(ev, []); listeners.get(ev).push(fn); },
    removeEventListener(ev, fn) {
      const arr = listeners.get(ev);
      if (!arr) return;
      const idx = arr.indexOf(fn);
      if (idx >= 0) arr.splice(idx, 1);
    },
    dispatchEvent(ev) {
      const e = Object.assign({ preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {}, target: this }, ev);
      (listeners.get(e.type) || []).slice().forEach(fn => fn.call(this, e));
      return true;
    },
    click() {
      if (this.disabled) return;
      this.dispatchEvent({ type: 'click', target: this });
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const sels = sel.split(',').map(s => s.trim()).filter(Boolean);
      const out = [];
      const hit = (n, s) => {
        if (s.startsWith('#')) return n.id === s.slice(1);
        if (s.startsWith('.')) return String(n.className || '').split(/\s+/).includes(s.slice(1));
        const tagAttr = s.match(/^([a-zA-Z0-9]+)\[([^=\]]+)="([^"]*)"\]$/);
        if (tagAttr) return n.tagName === tagAttr[1].toUpperCase() && n.getAttribute(tagAttr[2]) === tagAttr[3];
        const eq = s.match(/^\[([^=\]]+)="([^"]*)"\]$/);
        if (eq) return n.getAttribute(eq[1]) === eq[2];
        const has = s.match(/^\[([^=\]]+)\]$/);
        if (has) return n.getAttribute(has[1]) !== null;
        return false;
      };
      const walk = (n) => {
        for (const c of n.children) {
          if (sels.some(s => hit(c, s))) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
  };
  el.classList = makeClassList(el);
  return el;
}

function collectText(node) {
  if (!node) return '';
  let out = node.textContent ? String(node.textContent) : '';
  for (const c of (node.children || [])) {
    out += ' ' + collectText(c);
  }
  return out;
}

function makeEnv(opts) {
  const storage = new Map();
  const intervals = new Map();
  const timeouts = new Map();
  let nextTimerId = 1;
  const doc = {
    readyState: 'complete',
    createElement(tag) { return makeEl(tag, doc); },
    createElementNS(_ns, tag) { return makeEl(tag, doc); },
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
    addEventListener() {},
    removeEventListener() {}
  };
  doc.documentElement = makeEl('html', doc);
  doc.head = makeEl('head', doc);
  doc.body = makeEl('body', doc);
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);

  const calls = [];
  let userStatusRefreshes = 0;
  let byokLoadCalls = 0;

  const win = {
    document: doc,
    location: { search: '', href: 'http://127.0.0.1:45262/' },
    navigator: { language: 'en-US' },
    __APP_CONFIG__: { isRemoteControl: true, remoteTargetName: 'desktop-bugkgo7-mighty-vertex' },
    __AG_REMOTE_TARGET__: { name: 'desktop-bugkgo7-mighty-vertex', uuid: 'desk-uuid-1' },
    __AG_REMOTE_BRIDGE_TOKEN__: 'rem-tok-42',
    __agUserStatusRefresh() { userStatusRefreshes++; },
    __agDomScheduler: { subscribe() {} },
    confirm: () => true,
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k)
    },
    setTimeout(fn, ms) {
      const id = nextTimerId++;
      timeouts.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) { timeouts.delete(id); },
    setInterval(fn, ms) {
      const id = nextTimerId++;
      intervals.set(id, { fn, ms });
      return id;
    },
    clearInterval(id) { intervals.delete(id); },
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    AgyRemoteBridge: {
      getRemoteDesktopAiConfig() {
        return JSON.stringify({
          loaded: true,
          supported: true,
          localAiCapable: opts.initialLocalAiCapable !== undefined ? opts.initialLocalAiCapable : true,
          targetName: 'desktop-bugkgo7-mighty-vertex',
          config: { enabled: true, profiles: [] },
          slotMap: {}
        });
      },
      loadRemoteDesktopAiConfigAsync(tok, reqId) {
        byokLoadCalls++;
        assert.strictEqual(tok, 'rem-tok-42', 'loadRemoteDesktopAiConfigAsync token mismatch');
        Promise.resolve().then(() => {
          if (typeof win.__onAgRemoteDesktopAiConfigResult === 'function') {
            win.__onAgRemoteDesktopAiConfigResult(reqId, {
              ok: true,
              loaded: true,
              supported: true,
              localAiCapable: opts.initialLocalAiCapable !== undefined ? opts.initialLocalAiCapable : true,
              config: { enabled: true, profiles: [] },
              slotMap: {}
            });
          }
        });
      },
      saveRemoteDesktopAiConfigAsync() {},
      getRemoteDesktopLocalAiState(tok) {
        assert.strictEqual(tok, 'rem-tok-42', 'getRemoteDesktopLocalAiState token mismatch');
        return opts.cachedLocalAiState ? JSON.stringify(opts.cachedLocalAiState) : '';
      },
      invokeRemoteDesktopLocalAiAsync(tok, reqId, reqJson) {
        assert.strictEqual(tok, 'rem-tok-42', 'invokeRemoteDesktopLocalAiAsync token mismatch');
        const req = JSON.parse(reqJson);
        calls.push({ reqId, action: req.action, params: req.params || {} });
        const reply = opts.onInvoke(req.action, req.params || {});
        Promise.resolve().then(() => {
          if (typeof win.__onAgRemoteDesktopLocalAiResult === 'function') {
            win.__onAgRemoteDesktopLocalAiResult(reqId, reply);
          }
        });
      }
    }
  };
  win.window = win;
  const ctx = vm.createContext(win);
  vm.runInContext(fs.readFileSync(MENU_FILE, 'utf8'), ctx, { filename: MENU_FILE });
  return {
    win, doc, calls, intervals, timeouts,
    getUserStatusRefreshes: () => userStatusRefreshes,
    getByokLoadCalls: () => byokLoadCalls
  };
}

function flushMicrotasks() {
  return new Promise(resolve => setImmediate(() => setImmediate(resolve)));
}

(async () => {
  // === Scenario A: Full interactive Desktop Local AI over Remote ===
  let desktopState = {
    runtime: {
      installed: true,
      installing: false,
      llamaBackend: 'cuda',
      llamaVersion: 'b5120',
      recommendedBackend: 'cuda',
      backends: { cuda: true, vulkan: true, cpu: true },
      gpu: {
        detected: true,
        name: 'NVIDIA GeForce RTX 4070',
        vendor: 'NVIDIA',
        cuda: true,
        vulkan: true,
        vramTotalMb: 12288,
        vramUsedMb: 2048,
        vramFreeMb: 10240
      },
      ollamaInstalled: true,
      ollamaRunning: true,
      ollamaBaseUrl: 'http://127.0.0.1:11434',
      ollamaModels: [{ name: 'qwen2.5-coder:7b', sizeMb: 4680 }]
    },
    device: { totalRamMb: 32768, cpuCores: 16 },
    server: {
      running: true,
      state: 'running',
      loadedModelId: 'llama-3.2-3b',
      loadedBackend: 'cuda',
      requestedBackend: 'cuda',
      effectiveContextSize: 16384
    },
    settings: {
      perfPreset: 'auto',
      backend: 'cuda',
      gpuLayers: -1,
      contextSize: 16384,
      kvCacheQuant: 'q8_0',
      threads: 0,
      threadsBatch: 0,
      batchSize: 512,
      ubatchSize: 512,
      flashAttn: true,
      flashAttnMode: 'on',
      cacheReuse: 256,
      mmapMode: 'auto',
      mlock: false,
      idleTimeoutSec: 300,
      compactLocalPrompt: true,
      reasoningBudget: 0,
      maxLocalTools: 24,
      hasHfToken: false
    },
    downloadedModels: [
      {
        id: 'qwen3-1.7b',
        displayName: 'Qwen3 1.7B',
        filename: 'Qwen3-1.7B-Q4_K_M.gguf',
        quantization: 'Q4_K_M',
        sizeMb: 1120,
        enabled: false,
        managedFile: true
      },
      {
        id: 'llama-3.2-3b',
        displayName: 'Llama 3.2 3B',
        filename: 'Llama-3.2-3B-Q4_K_M.gguf',
        quantization: 'Q4_K_M',
        sizeMb: 2048,
        enabled: true,
        managedFile: true
      }
    ],
    activeDownloads: [
      {
        modelId: 'gemma-3-4b',
        displayName: 'Gemma 3 4B',
        filename: 'gemma-3-4b-Q4_K_M.gguf',
        percent: 42,
        downloadedBytes: 1000000000,
        totalBytes: 2400000000,
        bytesPerSec: 15000000
      }
    ],
    curatedModels: [
      {
        id: 'qwen25-coder-3b',
        repoId: 'Qwen/Qwen2.5-Coder-3B-Instruct-GGUF',
        displayName: 'Qwen2.5 Coder 3B',
        filename: 'qwen2.5-coder-3b-instruct-q4_k_m.gguf',
        quantization: 'Q4_K_M',
        sizeMb: 1930
      }
    ]
  };

  const cloneState = () => JSON.parse(JSON.stringify(desktopState));

  const env = makeEnv({
    initialLocalAiCapable: true,
    onInvoke(action, params) {
      if (action === 'loadState' || action === 'refresh') {
        return { ok: true, capable: true, loaded: true, state: cloneState() };
      }
      if (action === 'toggleModel') {
        const m = desktopState.downloadedModels.find(x => x.id === params.modelId);
        if (m) m.enabled = Boolean(params.enabled);
        return { ok: true, capable: true, byokSynced: true, state: cloneState() };
      }
      if (action === 'startModel') {
        desktopState.server = {
          running: true, state: 'running', loadedModelId: params.modelId, loadedBackend: 'cuda',
          requestedBackend: 'cuda', effectiveContextSize: 16384
        };
        return { ok: true, capable: true, byokSynced: true, state: cloneState() };
      }
      if (action === 'stopRuntime') {
        desktopState.server = {
          running: false, state: 'stopped', loadedModelId: '', loadedBackend: '',
          requestedBackend: '', effectiveContextSize: 0
        };
        return { ok: true, capable: true, state: cloneState() };
      }
      if (action === 'updateSettings') {
        if (params.backend) desktopState.settings.backend = params.backend;
        if (params.gpuLayers !== undefined) desktopState.settings.gpuLayers = params.gpuLayers;
        if (params.perfPreset !== undefined) desktopState.settings.perfPreset = params.perfPreset;
        if (params.threads !== undefined) desktopState.settings.threads = params.threads;
        if (params.threadsBatch !== undefined) desktopState.settings.threadsBatch = params.threadsBatch;
        if (params.batchSize !== undefined) desktopState.settings.batchSize = params.batchSize;
        if (params.ubatchSize !== undefined) desktopState.settings.ubatchSize = params.ubatchSize;
        if (params.flashAttn !== undefined) desktopState.settings.flashAttn = params.flashAttn;
        if (params.flashAttnMode !== undefined) desktopState.settings.flashAttnMode = params.flashAttnMode;
        if (params.cacheReuse !== undefined) desktopState.settings.cacheReuse = params.cacheReuse;
        if (params.mmapMode !== undefined) desktopState.settings.mmapMode = params.mmapMode;
        if (params.mlock !== undefined) desktopState.settings.mlock = params.mlock;
        return { ok: true, capable: true, data: { restartRequired: false }, state: cloneState() };
      }
      if (action === 'installRuntime') {
        desktopState.runtime.installing = true;
        desktopState.runtime.installStatus = { installing: true, phase: 'downloading', percent: 20, message: 'Downloading llama.cpp CUDA...' };
        return { ok: true, capable: true, state: cloneState() };
      }
      if (action === 'scanModels') {
        return {
          ok: true,
          capable: true,
          data: {
            files: [{ path: 'C:\\Users\\Demo\\Models\\phi-4-mini-Q4_K_M.gguf', filename: 'phi-4-mini-Q4_K_M.gguf', sizeMb: 2300, alreadyRegistered: false }]
          },
          state: cloneState()
        };
      }
      if (action === 'importScannedModel') {
        return { ok: true, capable: true, byokSynced: true, state: cloneState() };
      }
      if (action === 'discoverOllama') {
        return {
          ok: true,
          capable: true,
          data: { ollamaRunning: true, ollamaModels: desktopState.runtime.ollamaModels },
          state: cloneState()
        };
      }
      if (action === 'cancelDownload') {
        desktopState.activeDownloads = [];
        return { ok: true, capable: true, state: cloneState() };
      }
      if (action === 'searchHuggingFace') {
        return {
          ok: true,
          capable: true,
          data: {
            ok: true,
            models: [{ repoId: 'Qwen/Qwen3-4B-GGUF', id: 'Qwen/Qwen3-4B-GGUF', downloads: 50000, likes: 300, formats: ['gguf'] }]
          },
          state: cloneState()
        };
      }
      if (action === 'listRepoFiles') {
        return {
          ok: true,
          capable: true,
          data: {
            files: [{ filename: 'Qwen3-4B-Q4_K_M.gguf', sizeBytes: 2500000000, quantization: 'Q4_K_M' }]
          },
          state: cloneState()
        };
      }
      if (action === 'downloadModel') {
        desktopState.activeDownloads = [{
          modelId: 'qwen3-4b',
          displayName: 'Qwen3 4B',
          filename: params.filename,
          percent: 5,
          downloadedBytes: 100000000,
          totalBytes: 2500000000
        }];
        return { ok: true, capable: true, state: cloneState() };
      }
      if (action === 'deleteModel') {
        desktopState.downloadedModels = desktopState.downloadedModels.filter(x => x.id !== params.modelId);
        return { ok: true, capable: true, byokSynced: true, state: cloneState() };
      }
      throw new Error('Unexpected action: ' + action);
    }
  });

  // Open modal directly on Local tab
  env.win.__agOpenAiModelsModal(null, 'local');
  await flushMicrotasks();

  // === Scenario A: Full interactive Desktop Local AI over Remote ===
  // Renders unified 3 sub-tabs: My Models | Gallery | Engines
  assert.ok(env.doc.querySelector('[data-agy-hf-subtab="models"]'), 'expected My Models sub-tab');
  assert.ok(env.doc.querySelector('[data-agy-hf-subtab="gallery"]'), 'expected Gallery sub-tab');
  assert.ok(env.doc.querySelector('[data-agy-hf-subtab="engines"]'), 'expected Engines sub-tab');
  assert.strictEqual(env.doc.querySelector('[data-testid="agy-ai-remote-local-panel"]'), null, 'must NOT show read-only placeholder when Desktop supports Local AI');

  const ollamaPanel = env.doc.querySelector('[data-testid="agy-remote-ollama-panel"]');
  assert.ok(ollamaPanel && collectText(ollamaPanel).includes('qwen2.5-coder:7b'), 'expected Ollama model card');

  assert.ok(env.intervals.size >= 1, 'expected live auto-poll interval while download is active');

  // 0. Desktop/Remote must never show LiteRT / NPU filter chip
  const galleryTabBtn = env.doc.querySelector('[data-agy-hf-subtab="gallery"]');
  assert.ok(galleryTabBtn, 'expected Gallery sub-tab button');
  galleryTabBtn.click();
  await flushMicrotasks();
  assert.strictEqual(env.doc.querySelector('[data-agy-hf-format-filter="litert"]'), null, 'Desktop/Remote Gallery must omit LiteRT / NPU filter chip');

  // Navigate back to My Models sub-tab for model/ollama/storage actions
  env.doc.querySelector('[data-agy-hf-subtab="models"]').click();
  await flushMicrotasks();

  // 1. Toggle model ON -> toggleModel + refresh BYOK / model picker
  const prevByokLoads = env.getByokLoadCalls();
  const prevUserRefreshes = env.getUserStatusRefreshes();
  const toggleBtn = env.doc.querySelector('[data-agy-hf-toggle-model="qwen3-1.7b"]');
  assert.ok(toggleBtn, 'expected Enable/Disable button for qwen3-1.7b');
  toggleBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'toggleModel' && c.params.modelId === 'qwen3-1.7b' && c.params.enabled === true), 'expected toggleModel RPC');
  assert.ok(env.getByokLoadCalls() > prevByokLoads || env.getUserStatusRefreshes() > prevUserRefreshes, 'expected BYOK/model picker refresh after toggleModel');

  // 2. Load model -> startModel
  const startBtn = env.doc.querySelector('[data-agy-hf-start-model="qwen3-1.7b"]');
  assert.ok(startBtn, 'expected Load button for qwen3-1.7b');
  startBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'startModel' && c.params.modelId === 'qwen3-1.7b'), 'expected startModel RPC');

  // 3. Scan Desktop Disk + 1-tap Add -> scanModels + importScannedModel
  const scanBtn = env.doc.querySelector('[data-agy-hf-scan-storage="1"]');
  assert.ok(scanBtn, 'expected Scan Desktop Disk button');
  scanBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'scanModels'), 'expected scanModels RPC');
  const importBtn = env.doc.querySelector('[data-agy-hf-import-path]');
  assert.ok(importBtn, 'expected Import button for scanned .gguf file');
  importBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'importScannedModel' && c.params.path.endsWith('phi-4-mini-Q4_K_M.gguf')), 'expected importScannedModel RPC');

  // 4. Refresh Ollama -> discoverOllama
  const ollamaBtn = env.doc.querySelector('[data-agy-hf-refresh-ollama="1"]');
  assert.ok(ollamaBtn, 'expected Refresh Ollama button');
  ollamaBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'discoverOllama'), 'expected discoverOllama RPC');

  // 5. Cancel active download -> cancelDownload
  const cancelBtn = env.doc.querySelector('[data-agy-hf-cancel-dl="gemma-3-4b"]');
  assert.ok(cancelBtn, 'expected Cancel download button');
  cancelBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'cancelDownload' && c.params.modelId === 'gemma-3-4b'), 'expected cancelDownload RPC');

  // 6. Delete model via card menu -> deleteModel
  const moreMenuBtn = env.doc.querySelector('[data-agy-hf-model-menu="qwen3-1.7b"]');
  assert.ok(moreMenuBtn, 'expected More menu button for qwen3-1.7b');
  moreMenuBtn.click();
  await flushMicrotasks();
  const menuBtns = env.doc.querySelectorAll('.agy-picker-item').filter(b => /Delete Model|Remove From List/i.test(collectText(b).trim()));
  assert.ok(menuBtns.length > 0, 'expected Delete Model option in model actions sheet');
  menuBtns[menuBtns.length - 1].click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'deleteModel' && c.params.modelId === 'qwen3-1.7b'), 'expected deleteModel RPC');

  // 7. Engines sub-tab: verify GPU telemetry, Stop server, accel Vulkan, -ngl, installRuntime, and Settings save payload
  env.doc.querySelector('[data-agy-hf-subtab="engines"]').click();
  await flushMicrotasks();

  assert.ok(env.doc.querySelector('[data-testid="agy-remote-localai-engine"]'), 'expected full interactive Desktop Local AI engine panel');
  assert.strictEqual(env.doc.querySelector('[data-agy-hf-litert-panel="1"]'), null, 'Desktop/Remote Engines must omit LiteRT-LM panel');
  assert.strictEqual(env.doc.querySelector('.agy-hf-engine-divider'), null, 'Desktop/Remote Engines must omit orphan engine divider');
  assert.strictEqual(env.doc.querySelector('[data-agy-hf-npu-info="1"]'), null, 'Desktop/Remote Device Overview must omit NPU tile');
  assert.strictEqual(env.doc.querySelector('[data-agy-hf-accel="npu"]'), null, 'Desktop/Remote must omit NPU accelerator button');

  const gpuEl = env.doc.querySelector('[data-testid="agy-remote-localai-gpu"]');
  assert.ok(gpuEl && collectText(gpuEl).includes('RTX 4070'), 'expected GPU telemetry bar with RTX 4070');

  // 8. Stop server -> stopRuntime
  const stopBtn = env.doc.querySelector('[data-agy-hf-stop-server="1"]');
  assert.ok(stopBtn, 'expected Stop Server button');
  stopBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'stopRuntime'), 'expected stopRuntime RPC');

  // 9. Switch accelerator to Vulkan -> updateSettings
  const vulkanBtn = env.doc.querySelector('[data-agy-hf-accel="vulkan"]');
  assert.ok(vulkanBtn, 'expected Vulkan accelerator button');
  vulkanBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'updateSettings' && c.params.backend === 'vulkan'), 'expected updateSettings(vulkan) RPC');

  // 10. Switch GPU offload layers -> updateSettings
  const nglBtn = env.doc.querySelector('[data-agy-hf-ngl="0"]');
  assert.ok(nglBtn, 'expected GPU layers button');
  nglBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'updateSettings' && c.params.gpuLayers === 0), 'expected updateSettings(gpuLayers:0) RPC');

  // 11. Install / Reinstall llama.cpp -> installRuntime
  const instBtn = env.doc.querySelector('[data-agy-hf-install-runtime="1"]');
  assert.ok(instBtn, 'expected Install/Update llama.cpp button');
  instBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'installRuntime'), 'expected installRuntime RPC');

  // 12. Open Settings -> apply preset -> expand Advanced -> Save -> verify full tuning payload
  const settingsToggle = env.doc.querySelector('.agy-hf-settings-toggle');
  assert.ok(settingsToggle, 'expected Engine Settings toggle');
  settingsToggle.click();
  await flushMicrotasks();
  const fastPresetBtn = env.doc.querySelector('[data-agy-hf-preset="fast"]');
  assert.ok(fastPresetBtn, 'expected Fastest performance preset button');
  fastPresetBtn.click();
  await flushMicrotasks();
  const advToggle = env.doc.querySelector('[data-agy-hf-advanced-toggle="1"]');
  assert.ok(advToggle, 'expected Advanced Performance Tuning toggle');
  advToggle.click();
  await flushMicrotasks();
  assert.ok(env.doc.querySelector('[data-agy-hf-advanced-box="1"]'), 'expected Advanced Performance Tuning controls visible');
  assert.ok(env.doc.querySelector('[data-agy-hf-threads-batch="1"]'), 'expected Batch Threads (-tb) field');
  assert.ok(env.doc.querySelector('[data-agy-hf-batch-size="1"]'), 'expected Prompt Batch Size (-b) field');
  assert.ok(env.doc.querySelector('[data-agy-hf-ubatch-size="1"]'), 'expected Micro-batch Size (-ub) field');
  assert.ok(env.doc.querySelector('[data-agy-hf-flash-attn-mode="1"]'), 'expected Flash Attention mode field');
  assert.ok(env.doc.querySelector('[data-agy-hf-cache-reuse="1"]'), 'expected Prompt Cache Reuse field');
  assert.ok(env.doc.querySelector('[data-agy-hf-mmap-mode="1"]'), 'expected Memory Mapping field');
  assert.ok(env.doc.querySelector('[data-agy-hf-mlock-cb="1"]'), 'expected mlock checkbox');

  const saveBtn = env.doc.querySelector('[data-agy-hf-save-settings="1"]');
  assert.ok(saveBtn, 'expected Save Local Settings button');
  saveBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c =>
    c.action === 'updateSettings' &&
    c.params.perfPreset === 'fast' &&
    typeof c.params.threadsBatch === 'number' &&
    typeof c.params.batchSize === 'number' &&
    typeof c.params.ubatchSize === 'number' &&
    typeof c.params.flashAttn === 'boolean' &&
    typeof c.params.flashAttnMode === 'string' &&
    typeof c.params.cacheReuse === 'number' &&
    typeof c.params.mmapMode === 'string' &&
    typeof c.params.mlock === 'boolean'
  ), 'expected updateSettings RPC with full performance tuning payload');

  // 13. Gallery sub-tab: Hugging Face search -> inspect repo files -> download
  env.doc.querySelector('[data-agy-hf-subtab="gallery"]').click();
  await flushMicrotasks();
  assert.strictEqual(env.doc.querySelector('[data-agy-hf-format-filter="litert"]'), null, 'Desktop/Remote Gallery must not show LiteRT / NPU chip');
  const searchInput = env.doc.querySelector('[data-agy-hf-search="1"]');
  const searchBtn = env.doc.querySelector('[data-agy-hf-search-btn="1"]');
  assert.ok(searchInput && searchBtn, 'expected HF search input and button');
  searchInput.value = 'qwen3';
  searchInput.dispatchEvent({ type: 'input', target: searchInput });
  searchBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'searchHuggingFace' && c.params.query === 'qwen3'), 'expected searchHuggingFace RPC');

  const inspectBtn = env.doc.querySelector('[data-agy-hf-inspect-repo="Qwen/Qwen3-4B-GGUF"]');
  assert.ok(inspectBtn, 'expected Inspect Files button on search result');
  inspectBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'listRepoFiles' && c.params.repoId === 'Qwen/Qwen3-4B-GGUF'), 'expected listRepoFiles RPC');

  const dlFileBtn = env.doc.querySelector('[data-agy-hf-download-file="Qwen/Qwen3-4B-GGUF/Qwen3-4B-Q4_K_M.gguf"]');
  assert.ok(dlFileBtn, 'expected Download button for repo GGUF file');
  dlFileBtn.click();
  await flushMicrotasks();
  assert.ok(env.calls.some(c => c.action === 'downloadModel' && c.params.repoId === 'Qwen/Qwen3-4B-GGUF' && c.params.filename === 'Qwen3-4B-Q4_K_M.gguf'), 'expected downloadModel RPC');

  // Close modal and verify polling intervals are cleaned up
  const closeBtn = env.doc.querySelector('[data-agy-hf-close="1"]');
  assert.ok(closeBtn, 'expected modal close button');
  closeBtn.click();
  assert.strictEqual(env.intervals.size, 0, 'polling interval must be cleared on modal close');

  // === Scenario B: Older Desktop without localAiCapable falls back cleanly ===
  const fallbackEnv = makeEnv({
    initialLocalAiCapable: true,
    onInvoke(action) {
      return { ok: false, capable: false, loaded: true, error: 'Upgrade Paragrav Desktop' };
    }
  });
  fallbackEnv.win.__agOpenAiModelsModal(null, 'local');
  await flushMicrotasks();
  assert.ok(fallbackEnv.doc.querySelector('[data-testid="agy-ai-remote-local-panel"]'), 'expected clean read-only fallback panel when Desktop reports capable=false');
  assert.strictEqual(fallbackEnv.doc.querySelector('[data-testid="agy-remote-localai-engine"]'), null, 'interactive engine panel must not stay mounted when capable=false');

  console.log('REMOTE_LOCAL_AI_UI_NODE_OK');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node Remote Local AI UI test failed: %v\nOutput:\n%s", err, string(out))
	}
}

func TestRemoteDesktopAmbientThemeSyncInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ambBundle := filepath.Join(repoRoot, "web", "generated", "patches", "ambient_theme.js")
	menuBundle := filepath.Join(repoRoot, "web", "generated", "patches", "ai_models_menu.js")
	if _, err := os.Stat(ambBundle); err != nil {
		t.Skipf("generated ambient_theme.js not built yet at %s", ambBundle)
	}
	if _, err := os.Stat(menuBundle); err != nil {
		t.Skipf("generated ai_models_menu.js not built yet at %s", menuBundle)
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
  path.join(root, 'web/generated/patches/ai_models_menu.js'),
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
  return {
    tagName: String(tag).toUpperCase(),
    id: '', className: '', textContent: '',
    style: makeStyle(), classList: makeClassList(),
    children: [], childNodes: [], parentNode: null, ownerDocument: doc,
    get firstChild() { return this.children[0] || null; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === 'id') this.id = String(v); },
    getAttribute(k) { if (k === 'id' && this.id) return this.id; return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; this.children.push(c); this.childNodes.push(c); return c; },
    insertBefore(c, r) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; const i = r ? this.children.indexOf(r) : -1; if (i === -1) this.children.push(c); else this.children.splice(i, 0, c); return c; },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; } return c; },
    addEventListener() {},
    removeEventListener() {},
    querySelector() { return null; },
    querySelectorAll() { return []; }
  };
}

const storage = new Map();
const timers = new Map();
let nextId = 1;
const remoteCalls = [];
const androidCalls = [];

const doc = {
  readyState: 'complete',
  createElement(t) { return makeEl(t, doc); },
  getElementById(id) {
    const find = (n) => {
      if (!n) return null;
      if (n.id === id) return n;
      for (const c of n.children) { const h = find(c); if (h) return h; }
      return null;
    };
    return find(doc.head) || find(doc.body);
  },
  querySelector() { return null; },
  querySelectorAll() { return []; },
  addEventListener() {},
  removeEventListener() {}
};
doc.documentElement = makeEl('html', doc);
doc.head = makeEl('head', doc);
doc.body = makeEl('body', doc);
doc.documentElement.appendChild(doc.head);
doc.documentElement.appendChild(doc.body);

const win = {
  document: doc,
  innerWidth: 412,
  location: { search: '' },
  navigator: { language: 'en-US' },
  __APP_CONFIG__: { isRemoteControl: true, remoteTargetName: 'desktop-demo' },
  __AG_REMOTE_BRIDGE_TOKEN__: 'rem-tok-amb',
  __AG_NATIVE_BRIDGE_TOKEN__: 'native-tok-local',
  __AG_HOST_THEME__: 'light',
  __AG_SYSTEM_THEME__: 'light',
  __AG_RESOLVED_THEME__: 'light',
  __AG_AMBIENT_THEME__: { enabled: false, color: '#264AD9', glass: 'balanced', glow: 'rich' },
  __agDomScheduler: { subscribe() {} },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k)
  },
  Android: {
    getTheme: () => 'light',
    getSystemTheme: () => 'light',
    onVisualThemeChanged: (t, v) => androidCalls.push(['onVisualThemeChanged', t, v]),
    performHapticFeedback: (t, d) => androidCalls.push(['performHapticFeedback', t, d]),
    desktopSetPref: (t, k, v) => androidCalls.push(['desktopSetPref', t, k, v])
  },
  AgyRemoteBridge: {
    invokeRemoteDesktopLocalAiAsync(tok, reqId, payload) {
      remoteCalls.push({ tok, reqId, payload: JSON.parse(payload) });
    }
  },
  getComputedStyle: () => ({ getPropertyValue: () => '' }),
  addEventListener() {},
  dispatchEvent() {},
  CustomEvent: function (t, init) { this.type = t; this.detail = init && init.detail; },
  URLSearchParams,
  setTimeout(fn, ms) {
    const id = nextId++;
    timers.set(id, { fn, ms });
    return id;
  },
  clearTimeout(id) { timers.delete(id); }
};
win.window = win;

const ctx = vm.createContext(win);
for (const f of FILES) {
  vm.runInContext(fs.readFileSync(f, 'utf8'), ctx, { filename: f });
}

// 1. Toggle ON -> immediate setAmbientTheme RPC to Desktop, NEVER mutates Android local prefs
win.__agAmbientTheme.setEnabled(true);
assert.strictEqual(remoteCalls.length, 1, 'toggle ON must dispatch setAmbientTheme immediately');
assert.strictEqual(remoteCalls[0].tok, 'rem-tok-amb');
assert.strictEqual(remoteCalls[0].payload.action, 'setAmbientTheme');
assert.strictEqual(remoteCalls[0].payload.params.enabled, true);
assert.strictEqual(androidCalls.some(c => c[0] === 'performHapticFeedback' || c[0] === 'desktopSetPref'), false, 'Remote toggle must never write Android local prefs');

// 2. While RPC #1 is in-flight, user drags color rapidly -> debounced + queued, anti-snapback guard protects UI
win.__agAmbientTheme.setColor('#112233');
win.__agAmbientTheme.setColor('#445566');
win.__agAmbientTheme.setColor('#0F8A78');
assert.strictEqual(remoteCalls.length, 1, 'rapid color drags must debounce while RPC #1 is in-flight');

// Stale host update from RPC #1 arrives while newer local color is queued -> MUST NOT snap back!
win.__agAmbientTheme.applyHostUpdate({ enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich' });
assert.strictEqual(win.__agAmbientTheme.getState().color, '#0F8A78', 'stale host update must not snap back queued local color drag');

// Flush debounce timer (180ms) -> queues pending state while RPC #1 is still in-flight
for (const [id, t] of Array.from(timers.entries())) {
  if (t.ms === 180) {
    timers.delete(id);
    t.fn();
  }
}
assert.strictEqual(remoteCalls.length, 1, 'serialized queue waits for RPC #1 completion before starting RPC #2');

// Complete RPC #1 -> automatically dispatches RPC #2 with latest color #0F8A78
win.__onAgRemoteDesktopLocalAiResult(remoteCalls[0].reqId, { ok: true, capable: true });
assert.strictEqual(remoteCalls.length, 2, 'completing RPC #1 must flush queued latest color as RPC #2');
assert.strictEqual(remoteCalls[1].payload.params.color, '#0F8A78');

// Complete RPC #2 -> queue now idle
win.__onAgRemoteDesktopLocalAiResult(remoteCalls[1].reqId, { ok: true, capable: true });

// 3. When idle, applyHostUpdate updates DOM + localStorage with ZERO echo RPCs
const countBeforeHost = remoteCalls.length;
win.__agAmbientTheme.applyHostUpdate({ enabled: true, color: '#A855F7', glass: 'crystal', glow: 'vivid' });
assert.strictEqual(win.__agAmbientTheme.getState().color, '#A855F7');
assert.strictEqual(win.__agAmbientTheme.getState().glass, 'crystal');
assert.strictEqual(win.__AG_AMBIENT_THEME__.color, '#A855F7');
assert.strictEqual(JSON.parse(storage.get('paragrav.ambientTheme.v1')).color, '#A855F7');
assert.strictEqual(remoteCalls.length, countBeforeHost, 'applyHostUpdate must NEVER echo setAmbientTheme back to Desktop');

console.log('REMOTE_AMBIENT_THEME_NODE_OK');
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node Remote Ambient Theme sync test failed: %v\nOutput:\n%s", err, string(out))
	}
}

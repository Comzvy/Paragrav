package webpatch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrchestratorModelSelectSuppressesComposerFocusInMainJS(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")

	patched, mod1 := PatchHybridModels(content)
	if !mod1 {
		t.Fatalf("PatchHybridModels did not modify real web/main.js")
	}
	patched, mod2 := PatchHybridOrchestrator(patched)
	if !mod2 {
		t.Fatalf("PatchHybridOrchestrator did not modify real web/main.js")
	}

	// 1. ice's setSelectedModel callback (V) must guard T()?.focus() against
	//    programmatic orchestrator updates and open AI Models / option picker modals.
	wantFocusGuard := `!(typeof window!=="undefined"&&window.__agSuppressModelSelectFocus)&&!(typeof document!=="undefined"&&typeof document.querySelector==="function"&&document.querySelector(".agy-ai-backdrop,.agy-picker-backdrop"))&&T()?.focus()`
	if !strings.Contains(patched, wantFocusGuard) {
		t.Fatalf("patched web/main.js missing focus guard on V's T()?.focus()")
	}
	if strings.Contains(patched, "console.error(`[Model Select] Invalid model label: ${ea.label}`);T()?.focus()") {
		t.Fatalf("patched web/main.js still contains unguarded T()?.focus() in setSelectedModel")
	}

	// 2. Both selectOrchestrator (Apply / Toggle ON / Use Hybrid in Chat) and
	//    setHybridEnabled OFF branch (Toggle OFF fallback model selection) must
	//    wrap b(...) with ref-counted __agSuppressModelSelectFocus.
	wantSelectWrap := `if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=(Number(window.__agSuppressModelSelectFocus)||0)+1;try{b(_agOrchOpt)}finally{if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=Math.max(0,(Number(window.__agSuppressModelSelectFocus)||1)-1)}`
	if !strings.Contains(patched, wantSelectWrap) {
		t.Fatalf("patched web/main.js missing __agSuppressModelSelectFocus wrapper in selectOrchestrator")
	}
	wantDisableWrap := `if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=(Number(window.__agSuppressModelSelectFocus)||0)+1;try{b(_gf)}finally{if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=Math.max(0,(Number(window.__agSuppressModelSelectFocus)||1)-1)}`
	if !strings.Contains(patched, wantDisableWrap) {
		t.Fatalf("patched web/main.js missing __agSuppressModelSelectFocus wrapper in setHybridEnabled OFF branch")
	}

	// 2b. BYOK ::effort= grouping must store effort order in rOc (v2.43.0) / tOc (v2.43.1) WeakMap, never sOc (function).
	if strings.Contains(patched, `sOc.set(`) {
		t.Fatalf("patched web/main.js contains invalid sOc.set(...) call (sOc is a function, not a WeakMap)")
	}
	isV2431 := strings.Contains(content, "var wOc=(a,b)=>")
	if isV2431 {
		if !strings.Contains(patched, `a.set(_gk,_d);tOc.set(_d,_l);`) {
			t.Fatalf("patched v2.43.1 web/main.js missing expected a.set(_gk,_d);tOc.set(_d,_l); WeakMap call")
		}
		// 2c. v2.43.1 orchestrator bridge must use GOc (not row-grouper KOc), yOc (not display-name rX).
		if !strings.Contains(patched, `_agOrchOpt=GOc(a.modelOptions||[])`) {
			t.Fatalf("patched v2.43.1 web/main.js missing expected _agOrchOpt=GOc(a.modelOptions||[])")
		}
		if strings.Contains(patched, `_agOrchOpt=KOc(`) {
			t.Fatalf("patched v2.43.1 web/main.js still contains invalid _agOrchOpt=KOc(...) call")
		}
		if !strings.Contains(patched, `yOc(v,void 0,_gk)`) {
			t.Fatalf("patched v2.43.1 web/main.js missing expected yOc(v,void 0,_gk)")
		}
		if strings.Contains(patched, `rX(v,void 0,_gk)`) {
			t.Fatalf("patched v2.43.1 web/main.js still contains invalid rX(v,void 0,_gk) call")
		}
		if !strings.Contains(patched, `yOc(b,c,u)`) || !strings.Contains(patched, `yOc(b,k?void 0:c,u.groupKey)`) {
			t.Fatalf("patched v2.43.1 web/main.js missing expected yOc(...) calls in UPc")
		}
		if strings.Contains(patched, `rX(b,c,u)`) || strings.Contains(patched, `rX(b,k?void 0:c,u.groupKey)`) {
			t.Fatalf("patched v2.43.1 web/main.js still contains invalid rX(...) effort calls in UPc")
		}
		if !strings.Contains(patched, `!Array.isArray(_agOrchOpt)&&(_agOrchOpt.isCustom||typeof _agOrchOpt.label==="string")`) {
			t.Fatalf("patched web/main.js missing non-array option guard in selectOrchestrator")
		}
	} else {
		if !strings.Contains(patched, `a.set(_gk,_d);rOc.set(_d,_l);`) {
			t.Fatalf("patched web/main.js missing expected a.set(_gk,_d);rOc.set(_d,_l); WeakMap call")
		}

		// 2c. v2.43.0 orchestrator bridge must use EOc (not row-grouper IOc), wOc (not display-name rX),
		//     and guard selectOrchestrator against non-option/array values.
		if !strings.Contains(patched, `_agOrchOpt=EOc(a.modelOptions||[])`) {
			t.Fatalf("patched web/main.js missing expected _agOrchOpt=EOc(a.modelOptions||[])")
		}
		if strings.Contains(patched, `_agOrchOpt=IOc(`) {
			t.Fatalf("patched web/main.js still contains invalid _agOrchOpt=IOc(...) call")
		}
		if !strings.Contains(patched, `wOc(v,void 0,_gk)`) {
			t.Fatalf("patched web/main.js missing expected wOc(v,void 0,_gk)")
		}
		if strings.Contains(patched, `rX(v,void 0,_gk)`) {
			t.Fatalf("patched web/main.js still contains invalid rX(v,void 0,_gk) call")
		}
		if !strings.Contains(patched, `wOc(b,c,u)`) || !strings.Contains(patched, `wOc(b,k?void 0:c,u.groupKey)`) {
			t.Fatalf("patched web/main.js missing expected wOc(...) calls in SPc")
		}
		if strings.Contains(patched, `rX(b,c,u)`) || strings.Contains(patched, `rX(b,k?void 0:c,u.groupKey)`) {
			t.Fatalf("patched web/main.js still contains invalid rX(...) effort calls in SPc")
		}
		if !strings.Contains(patched, `!Array.isArray(_agOrchOpt)&&(_agOrchOpt.isCustom||typeof _agOrchOpt.label==="string")`) {
			t.Fatalf("patched web/main.js missing non-array option guard in selectOrchestrator")
		}
	}

	// 3. Both patches must remain strictly idempotent.
	if _, mod1Again := PatchHybridModels(patched); mod1Again {
		t.Fatalf("PatchHybridModels must be idempotent")
	}
	if _, mod2Again := PatchHybridOrchestrator(patched); mod2Again {
		t.Fatalf("PatchHybridOrchestrator must be idempotent")
	}
}

func TestOrchestratorModalActionsDoNotOpenKeyboardInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	// Assemble ai_models_menu.js directly from web/src/patches/ai_models_menu/*
	// so this test runs reliably even before web/generated/ is built.
	fragments := []string{
		"web/src/patches/ai_models_menu/config.js",
		"web/src/patches/ai_models_menu/styles.js",
		"web/src/patches/ai_models_menu/local_hf.js",
		"web/src/patches/ai_models_menu/modal.js",
		"web/src/patches/ai_models_menu/inject.js",
		"web/src/patches/ai_models_menu/mcp_plugins_fallback.js",
		"web/src/patches/ai_models_menu/first_run.js",
		"web/src/patches/ai_models_menu/public-api.js",
	}
	var bundle bytes.Buffer
	bundle.WriteString("(function(){\n")
	for _, rel := range fragments {
		raw, rErr := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		bundle.Write(raw)
		bundle.WriteByte('\n')
	}
	bundle.WriteString("\n})();\n")

	tmpBundle := filepath.Join(t.TempDir(), "ai_models_menu.js")
	if err := os.WriteFile(tmpBundle, bundle.Bytes(), 0o644); err != nil {
		t.Fatalf("write temp bundle: %v", err)
	}

	chk := exec.Command(nodeBin, "--check", tmpBundle)
	if out, chkErr := chk.CombinedOutput(); chkErr != nil {
		t.Fatalf("node --check on assembled ai_models_menu.js failed: %v\n%s", chkErr, string(out))
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

const bundleCode = fs.readFileSync(process.env.AGY_TEST_BUNDLE, 'utf8');

function makeStyle() {
  const map = new Map();
  return {
    setProperty(k, v) { map.set(k, String(v)); },
    getPropertyValue(k) { return map.get(k) || ''; },
    removeProperty(k) { map.delete(k); }
  };
}

function createFakeDom() {
  const docListeners = Object.create(null);
  const winListeners = Object.create(null);
  let activeEl = null;

  class FakeEl {
    constructor(tag) {
      this.tagName = String(tag || 'DIV').toUpperCase();
      this.nodeType = 1;
      this.children = [];
      this.childNodes = this.children;
      this.parentNode = null;
      this.attrs = Object.create(null);
      this.style = makeStyle();
      this.className = '';
      this.id = '';
      this.type = '';
      this.value = '';
      this.checked = false;
      this.disabled = false;
      this.title = '';
      this.placeholder = '';
      this.scrollTop = 0;
      this.scrollHeight = 0;
      this.tabIndex = 0;
      this.isContentEditable = false;
      this._text = '';
      this._innerHTML = '';
      this.listeners = Object.create(null);
      this.focusCalls = 0;
      this.blurCalls = 0;
      this.classList = {
        add: (...c) => {
          const s = new Set(String(this.className || '').split(/\s+/).filter(Boolean));
          c.forEach(x => s.add(x));
          this.className = Array.from(s).join(' ');
        },
        remove: (...c) => {
          const s = new Set(String(this.className || '').split(/\s+/).filter(Boolean));
          c.forEach(x => s.delete(x));
          this.className = Array.from(s).join(' ');
        },
        contains: (c) => String(this.className || '').split(/\s+/).includes(c)
      };
    }
    get parentElement() { return this.parentNode; }
    get firstChild() { return this.children[0] || null; }
    get childElementCount() { return this.children.length; }
    get textContent() {
      if (this.children.length === 0) return this._text;
      return this._text + this.children.map(c => c.textContent).join('');
    }
    set textContent(v) {
      this.children.forEach(c => { c.parentNode = null; });
      this.children.length = 0;
      this._text = String(v == null ? '' : v);
    }
    get innerHTML() { return this._innerHTML; }
    set innerHTML(v) {
      this._innerHTML = String(v == null ? '' : v);
      if (this._innerHTML === '') {
        if (activeEl && this.contains(activeEl)) {
          activeEl = body;
        }
        this.children.forEach(c => { c.parentNode = null; });
        this.children.length = 0;
        this._text = '';
      }
    }
    appendChild(child) {
      if (!child) return child;
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.push(child);
      return child;
    }
    insertBefore(child, ref) {
      if (!child) return child;
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i === -1) this.children.push(child);
      else this.children.splice(i, 0, child);
      return child;
    }
    removeChild(child) {
      const i = this.children.indexOf(child);
      if (i >= 0) {
        if (activeEl && child.contains(activeEl)) activeEl = body;
        this.children.splice(i, 1);
        child.parentNode = null;
      }
      return child;
    }
    contains(el) {
      if (!el) return false;
      if (el === this) return true;
      for (const c of this.children) {
        if (c.contains(el)) return true;
      }
      return false;
    }
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k === 'id') this.id = String(v);
      if (k === 'contenteditable') this.isContentEditable = (String(v) === '' || String(v) === 'true' || String(v) === 'plaintext-only');
    }
    getAttribute(k) {
      if (k === 'id' && this.id) return this.id;
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    }
    removeAttribute(k) {
      delete this.attrs[k];
      if (k === 'contenteditable') this.isContentEditable = false;
    }
    addEventListener(type, fn) {
      (this.listeners[type] = this.listeners[type] || []).push(fn);
    }
    removeEventListener(type, fn) {
      const arr = this.listeners[type];
      if (!arr) return;
      const i = arr.indexOf(fn);
      if (i >= 0) arr.splice(i, 1);
    }
    focus() {
      this.focusCalls++;
      activeEl = this;
    }
    blur() {
      this.blurCalls++;
      if (activeEl === this) activeEl = body;
    }
    click() {
      this.focus();
      const arr = (this.listeners.click || []).slice();
      arr.forEach(fn => fn({ target: this, currentTarget: this, preventDefault() {}, stopPropagation() {} }));
    }
    toggleCheckbox(nextChecked) {
      this.focus();
      this.checked = !!nextChecked;
      const arr = (this.listeners.change || []).slice();
      arr.forEach(fn => fn({ target: this, currentTarget: this, preventDefault() {}, stopPropagation() {} }));
    }
    _matches(sel) {
      return sel.split(',').map(s => s.trim()).filter(Boolean).some(part => {
        if (part.startsWith('#')) return this.id === part.slice(1);
        if (part.startsWith('.')) return (' ' + this.className + ' ').includes(' ' + part.slice(1) + ' ');
        return this.tagName.toLowerCase() === part.toLowerCase();
      });
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const c of node.children) {
          if (c._matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
    closest(sel) {
      let cur = this;
      while (cur) {
        if (cur._matches(sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
  }

  const head = new FakeEl('head');
  const body = new FakeEl('body');
  const documentElement = new FakeEl('html');
  documentElement.appendChild(head);
  documentElement.appendChild(body);
  activeEl = body;

  const doc = {
    head,
    body,
    documentElement,
    readyState: 'complete',
    get activeElement() { return activeEl; },
    createElement: (tag) => new FakeEl(tag),
    createElementNS: (_ns, tag) => new FakeEl(tag),
    getElementById: (id) => documentElement.querySelector('#' + id),
    querySelector: (sel) => documentElement.querySelector(sel),
    querySelectorAll: (sel) => documentElement.querySelectorAll(sel),
    addEventListener: (t, fn) => { (docListeners[t] = docListeners[t] || []).push(fn); },
    removeEventListener: (t, fn) => {
      const a = docListeners[t];
      if (!a) return;
      const i = a.indexOf(fn);
      if (i >= 0) a.splice(i, 1);
    }
  };

  const storage = new Map();
  const win = {
    document: doc,
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => { storage.set(k, String(v)); },
      removeItem: (k) => { storage.delete(k); }
    },
    addEventListener: (t, fn) => { (winListeners[t] = winListeners[t] || []).push(fn); },
    removeEventListener: (t, fn) => {
      const a = winListeners[t];
      if (!a) return;
      const i = a.indexOf(fn);
      if (i >= 0) a.splice(i, 1);
    },
    dispatchEvent: (ev) => {
      const arr = (winListeners[ev.type] || []).slice();
      arr.forEach(fn => fn(ev));
    },
    CustomEvent: function CustomEvent(type, init) {
      this.type = type;
      this.detail = init && init.detail;
    },
    MutationObserver: class MutationObserver {
      observe() {}
      disconnect() {}
    },
    setTimeout,
    clearTimeout,
    setInterval: () => 1,
    clearInterval: () => {},
    Promise,
    console
  };
  win.window = win;
  win.self = win;

  return { win, doc, body, FakeEl };
}

(async function main() {
  const { win, doc, body } = createFakeDom();

  // Mount background chat composer (contenteditable Lexical root)
  const composer = doc.createElement('div');
  composer.id = 'chat-composer';
  composer.setAttribute('contenteditable', 'true');
  body.appendChild(composer);

  // Mirror patched ice() V callback & zvd() __agOrchestratorBridge from patches_hybrid.go
  let selectedModel = { value: 2650, modelId: 'gemini-pro-orchestrator-hybrid', label: 'Hybrid Orchestrator', tagTitle: 'Hybrid' };
  let hybridEnabled = true;
  let plannerValue = 2501;
  let executorValue = 2502;
  const planners = [
    { value: 101, modelId: 'gemini-pro', label: 'Gemini Pro', isByok: false },
    { value: 2501, modelId: 'agy-byok::prof_1::deepseek', label: 'deepseek [Appverse.id]', isByok: true }
  ];
  const executors = [
    { value: 102, modelId: 'gemini-flash', label: 'Gemini Flash', isByok: false },
    { value: 2502, modelId: 'agy-byok::prof_2::hydrogen', label: 'Gemini 4 Hydrogen [Centrouter.com]', isByok: true }
  ];
  const orchOpt = { value: 2650, modelId: 'gemini-pro-orchestrator-hybrid', label: 'Hybrid Orchestrator', tagTitle: 'Hybrid' };

  const lexicalEditor = {
    focus() { composer.focus(); }
  };
  const T = () => lexicalEditor;

  // Exact guarded model-select focus semantics from PatchHybridModels (V)
  let suppressSeenDuringSelect = [];
  function setSelectedModelV(opt) {
    selectedModel = opt;
    suppressSeenDuringSelect.push(win.__agSuppressModelSelectFocus || 0);
    !(typeof win !== 'undefined' && win.__agSuppressModelSelectFocus) &&
      !(typeof doc !== 'undefined' && typeof doc.querySelector === 'function' && doc.querySelector('.agy-ai-backdrop,.agy-picker-backdrop')) &&
      T()?.focus();
  }

  let failNextSetHybrid = false;
  win.__agOrchestratorBridge = {
    getState() {
      return {
        available: true,
        isCloudRemote: false,
        isOrchestratorSelected: selectedModel && selectedModel.value === 2650,
        hybridEnabled,
        savedHybrid: { enabled: hybridEnabled, plannerValue, executorValue },
        selectedModelLabel: selectedModel ? selectedModel.label : '',
        selectedModelId: selectedModel ? selectedModel.modelId : '',
        orchestratorOption: orchOpt,
        plannerValue,
        executorValue,
        effectivePlanner: planners.find(o => o.value === plannerValue) || planners[0],
        effectiveExecutor: executors.find(o => o.value === executorValue) || executors[0],
        planners,
        executors
      };
    },
    async setModels(pv, ev) {
      plannerValue = pv;
      executorValue = ev;
      return true;
    },
    async setDefault() {
      plannerValue = 0;
      executorValue = 0;
      return true;
    },
    selectOrchestrator() {
      win.__agSuppressModelSelectFocus = (Number(win.__agSuppressModelSelectFocus) || 0) + 1;
      try {
        setSelectedModelV(orchOpt);
      } finally {
        win.__agSuppressModelSelectFocus = Math.max(0, (Number(win.__agSuppressModelSelectFocus) || 1) - 1);
      }
      return true;
    },
    async setHybridEnabled(en, pv, ev) {
      if (failNextSetHybrid) {
        failNextSetHybrid = false;
        throw new Error('simulated bridge failure');
      }
      if (en) {
        hybridEnabled = true;
        await this.setModels(typeof pv === 'number' ? pv : plannerValue, typeof ev === 'number' ? ev : executorValue);
        this.selectOrchestrator();
      } else {
        hybridEnabled = false;
        await this.setDefault();
        if (selectedModel && (selectedModel.modelId === 'gemini-pro-orchestrator-hybrid' || selectedModel.tagTitle === 'Hybrid')) {
          win.__agSuppressModelSelectFocus = (Number(win.__agSuppressModelSelectFocus) || 0) + 1;
          try {
            setSelectedModelV(planners[0]);
          } finally {
            win.__agSuppressModelSelectFocus = Math.max(0, (Number(win.__agSuppressModelSelectFocus) || 1) - 1);
          }
        }
      }
      win.dispatchEvent(new win.CustomEvent('agy:hybrid-orch-changed'));
      return true;
    }
  };

  const ctx = vm.createContext(win);
  vm.runInContext(bundleCode, ctx);

  const flush = () => new Promise(r => setTimeout(r, 10));

  // 1. Composer initially focused -> opening Orchestrator modal blurs composer immediately
  composer.focus();
  assert.strictEqual(doc.activeElement, composer);
  composer.focusCalls = 0;
  composer.blurCalls = 0;

  win.__agOpenAiModelsModal(null, 'orchestrator');
  assert.strictEqual(composer.blurCalls, 1, 'opening modal must blur focused background chat composer');
  assert.notStrictEqual(doc.activeElement, composer, 'composer must not remain activeElement after opening modal');

  const backdrop = doc.querySelector('.agy-ai-backdrop');
  assert.ok(backdrop, 'AI Models modal backdrop must be mounted');
  assert.ok(backdrop.classList.contains('no-focus-agent-input'), 'backdrop must carry no-focus-agent-input');

  // 2. Click "Apply & Use Orchestrator" -> must NOT focus background chat composer
  const applyBtn = backdrop.querySelectorAll('button').find(b => b.textContent === 'Apply & Use Orchestrator');
  assert.ok(applyBtn, 'Apply & Use Orchestrator button must exist');
  applyBtn.click();
  await flush();

  assert.strictEqual(composer.focusCalls, 0, 'Apply & Use Orchestrator must NEVER focus chat composer (no keyboard popup)');
  assert.strictEqual(win.__agSuppressModelSelectFocus, 0, 'suppression refcount must return cleanly to 0 after Apply');
  assert.ok(suppressSeenDuringSelect.length >= 1 && suppressSeenDuringSelect[suppressSeenDuringSelect.length - 1] >= 1,
    'suppression flag must be active while Apply calls setSelectedModel');
  assert.ok(backdrop.textContent.includes('Hybrid Orchestrator applied and selected as active chat model!'),
    'Apply status confirmation must render');

  // 3. Toggle Hybrid Orchestrator checkbox OFF -> must NOT focus background chat composer
  let hybCheckbox = backdrop.querySelectorAll('input').find(i => i.type === 'checkbox');
  assert.ok(hybCheckbox && hybCheckbox.checked === true, 'Hybrid checkbox must start checked');
  hybCheckbox.toggleCheckbox(false);
  await flush();

  assert.strictEqual(hybridEnabled, false, 'Hybrid Orchestrator must be OFF after unchecking');
  assert.strictEqual(selectedModel.value, 101, 'Fallback Google model must be selected after turning OFF');
  assert.strictEqual(composer.focusCalls, 0, 'Toggling Hybrid OFF must NEVER focus chat composer (no keyboard popup)');
  assert.strictEqual(win.__agSuppressModelSelectFocus, 0, 'suppression refcount must return to 0 after toggle OFF');
  assert.notStrictEqual(doc.activeElement, hybCheckbox, 'removed checkbox must not remain activeElement');

  // 4. Toggle Hybrid Orchestrator checkbox ON -> must NOT focus background chat composer
  hybCheckbox = backdrop.querySelectorAll('input').find(i => i.type === 'checkbox');
  assert.ok(hybCheckbox && hybCheckbox.checked === false, 'Hybrid checkbox must be unchecked when OFF');
  hybCheckbox.toggleCheckbox(true);
  await flush();

  assert.strictEqual(hybridEnabled, true, 'Hybrid Orchestrator must be ON after checking');
  assert.strictEqual(selectedModel.value, 2650, 'Hybrid Orchestrator must be re-selected when turned ON');
  assert.strictEqual(composer.focusCalls, 0, 'Toggling Hybrid ON must NEVER focus chat composer (no keyboard popup)');
  assert.strictEqual(win.__agSuppressModelSelectFocus, 0, 'suppression refcount must return to 0 after toggle ON');

  // 5. Error/rejection path must STILL release suppression refcount cleanly
  failNextSetHybrid = true;
  hybCheckbox = backdrop.querySelectorAll('input').find(i => i.type === 'checkbox');
  hybCheckbox.toggleCheckbox(false);
  await flush();
  assert.strictEqual(win.__agSuppressModelSelectFocus, 0, 'suppression refcount must return to 0 on error/rejection');
  assert.strictEqual(composer.focusCalls, 0, 'error path must never focus composer');

  // 6. "Use Hybrid in Chat" button (when Hybrid is ON but another model is selected)
  selectedModel = planners[0];
  win.dispatchEvent(new win.CustomEvent('agy:hybrid-orch-changed'));
  const useChatBtn = backdrop.querySelectorAll('button').find(b => b.textContent === 'Use Hybrid in Chat');
  assert.ok(useChatBtn, 'Use Hybrid in Chat button must render when another chat model is active');
  useChatBtn.click();
  await flush();
  assert.strictEqual(selectedModel.value, 2650, 'Use Hybrid in Chat must select Hybrid Orchestrator');
  assert.strictEqual(composer.focusCalls, 0, 'Use Hybrid in Chat must NEVER focus chat composer');
  assert.strictEqual(win.__agSuppressModelSelectFocus, 0, 'suppression refcount must return to 0 after Use Hybrid in Chat');

  // 7. Defense-in-depth: even if an unpatched/legacy bridge DOES focus composer, modal blurs it back!
  const origSelect = win.__agOrchestratorBridge.selectOrchestrator;
  win.__agOrchestratorBridge.selectOrchestrator = function legacyUnpatchedSelect() {
    selectedModel = orchOpt;
    composer.focus(); // simulate legacy unpatched V
    return true;
  };
  selectedModel = planners[0];
  win.dispatchEvent(new win.CustomEvent('agy:hybrid-orch-changed'));
  const useChatBtn2 = backdrop.querySelectorAll('button').find(b => b.textContent === 'Use Hybrid in Chat');
  assert.ok(useChatBtn2);
  useChatBtn2.click();
  await flush();
  assert.notStrictEqual(doc.activeElement, composer, 'defense-in-depth must blur background composer if legacy bridge focused it');
  win.__agOrchestratorBridge.selectOrchestrator = origSelect;

  // 8. Close modal -> regular model selection OUTSIDE modal preserves normal V focus behavior
  win.__agAiModels.closeModal();
  assert.strictEqual(doc.querySelector('.agy-ai-backdrop'), null, 'modal backdrop must be removed on close');
  composer.focusCalls = 0;
  setSelectedModelV(planners[0]);
  assert.strictEqual(composer.focusCalls, 1, 'normal non-modal model selection preserves upstream composer focus');

  console.log('ALL_ORCHESTRATOR_KEYBOARD_TESTS_PASSED');
})().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_TEST_BUNDLE="+tmpBundle)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node orchestrator keyboard test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_ORCHESTRATOR_KEYBOARD_TESTS_PASSED") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}

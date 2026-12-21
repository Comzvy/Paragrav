package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func loadMediaZoomBundle(t *testing.T) (string, string) {
	t.Helper()
	rootDir := filepath.Join("..", "..", "..", "..")
	patchDir := filepath.Join(rootDir, "web", "src", "patches", "media_zoom")
	fragments := []string{
		"config.js",
		"math.js",
		"filter.js",
		"styles.js",
		"controller.js",
		"toolbar.js",
		"gallery.js",
		"lightbox.js",
		"manager.js",
		"public-api.js",
	}
	var b strings.Builder
	b.WriteString("(function(){\n")
	for _, name := range fragments {
		raw, err := os.ReadFile(filepath.Join(patchDir, name))
		if err != nil {
			t.Fatalf("read media_zoom/%s: %v", name, err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	b.WriteString("})();\n")
	return b.String(), rootDir
}

func TestMediaZoomGalleryManifestAndCSSInvariants(t *testing.T) {
	bundleSrc, rootDir := loadMediaZoomBundle(t)

	// 1. Manifest must include gallery.js before lightbox.js inside patches/media_zoom.js.
	manifestRaw, err := os.ReadFile(filepath.Join(rootDir, "web", "src.manifest"))
	if err != nil {
		t.Fatalf("read web/src.manifest: %v", err)
	}
	manifest := string(manifestRaw)
	galIdx := strings.Index(manifest, "src/patches/media_zoom/gallery.js")
	lbIdx := strings.Index(manifest, "src/patches/media_zoom/lightbox.js")
	if galIdx < 0 || lbIdx < 0 || galIdx >= lbIdx {
		t.Fatalf("web/src.manifest must list media_zoom/gallery.js before media_zoom/lightbox.js (gal=%d, lb=%d)", galIdx, lbIdx)
	}

	// 2. Zero :has() selector invariant across all media_zoom source files (especially styles.js).
	stylesRaw, err := os.ReadFile(filepath.Join(rootDir, "web", "src", "patches", "media_zoom", "styles.js"))
	if err != nil {
		t.Fatalf("read styles.js: %v", err)
	}
	stylesStr := string(stylesRaw)
	if strings.Contains(stylesStr, ":has(") {
		t.Fatalf("forbidden :has( selector found in web/src/patches/media_zoom/styles.js")
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	// 3. Syntax check every media_zoom fragment with node --check.
	entries, err := os.ReadDir(filepath.Join(rootDir, "web", "src", "patches", "media_zoom"))
	if err != nil {
		t.Fatalf("readdir media_zoom: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".js") {
			continue
		}
		p := filepath.Join(rootDir, "web", "src", "patches", "media_zoom", entry.Name())
		if out, checkErr := exec.Command(nodeBin, "--check", p).CombinedOutput(); checkErr != nil {
			t.Fatalf("node --check failed on %s: %v\n%s", entry.Name(), checkErr, string(out))
		}
	}

	// 4. Evaluate generated CSS for balanced braces, theme variables, 44px arrow targets, and Ambient Glass parity.
	cssCheck := `
"use strict";
const assert = require("assert");
const vm = require("vm");
const BUNDLE_SRC = ` + strconv.Quote(bundleSrc) + `;
const doc = {
  readyState: "complete",
  head: { appendChild() {} },
  documentElement: { getAttribute() { return null; } },
  getElementById() { return null; },
  querySelector() { return null; },
  querySelectorAll() { return []; },
  createElement() { return { style: {}, setAttribute() {} }; },
  addEventListener() {},
  removeEventListener() {}
};
const win = { document: doc, addEventListener() {}, removeEventListener() {} };
win.window = win;
const sandbox = { window: win, document: doc, setTimeout, clearTimeout, setInterval, clearInterval, console };
vm.createContext(sandbox);
vm.runInContext(BUNDLE_SRC, sandbox);

const css = win.__agMediaZoom.getCss();
assert(typeof css === "string" && css.length > 500, "CSS must be non-empty");
assert(!css.includes(":has("), "CSS must not contain :has(");
let depth = 0;
for (let i = 0; i < css.length; i++) {
  if (css[i] === "{") depth++;
  else if (css[i] === "}") {
    depth--;
    assert(depth >= 0, "Unbalanced closing brace in media_zoom CSS");
  }
}
assert.strictEqual(depth, 0, "Unbalanced braces in media_zoom CSS: depth=" + depth);
assert(css.includes(".agy-mz-nav-btn"), "Missing .agy-mz-nav-btn styles");
assert(css.includes(".agy-mz-nav-prev"), "Missing .agy-mz-nav-prev styles");
assert(css.includes(".agy-mz-nav-next"), "Missing .agy-mz-nav-next styles");
assert(css.includes(".agy-mz-counter"), "Missing .agy-mz-counter styles");
assert(css.includes("width: 44px;") && css.includes("height: 44px;"), "Arrow buttons must provide 44x44px touch targets");
assert(css.includes('html[data-agy-ambient="true"] .agy-mz-nav-btn'), "Missing Ambient Glass styling for gallery nav buttons");
assert(css.includes('html[data-agy-ambient="true"] .agy-mz-counter'), "Missing Ambient Glass styling for gallery counter");
assert(!/#[0-9a-fA-F]{3,8}\b/.test(css), "media_zoom CSS must remain theme-neutral without hardcoded hex colors");
console.log("CSS_INVARIANTS_OK");
`
	scriptPath := filepath.Join(t.TempDir(), "css_check.js")
	if err := os.WriteFile(scriptPath, []byte(cssCheck), 0o600); err != nil {
		t.Fatalf("write css_check.js: %v", err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("CSS invariant check failed: %v\n%s", runErr, string(out))
	}
	if !strings.Contains(string(out), "CSS_INVARIANTS_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

func TestMediaZoomGalleryRuntimeBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	bundleSrc, _ := loadMediaZoomBundle(t)

	harness := `
"use strict";
const assert = require("assert");
const vm = require("vm");

const BUNDLE_SRC = ` + strconv.Quote(bundleSrc) + `;

// Minimal but faithful DOM + EventTarget + Selector engine for behavioral tests.
function createMockDom() {
  let nowTick = 1000;
  let rafSeq = 1;
  const rafQueue = new Map();
  let timerSeq = 1;
  const timers = new Map();
  const observers = [];

  class MockClassList {
    constructor(el) {
      this._el = el;
      this._set = new Set();
    }
    _syncFromString(str) {
      this._set = new Set(String(str || "").split(/\s+/).filter(Boolean));
    }
    _syncToAttr() {
      this._el._attrs["class"] = Array.from(this._set).join(" ");
    }
    add(...names) { names.forEach(n => n && this._set.add(n)); this._syncToAttr(); }
    remove(...names) { names.forEach(n => this._set.delete(n)); this._syncToAttr(); }
    contains(n) { return this._set.has(n); }
    toString() { return Array.from(this._set).join(" "); }
  }

  function matchSingleSelector(el, rawSel) {
    const sel = rawSel.trim();
    if (!sel || !el || el.nodeType !== 1) return false;
    // Split combinators (only space and > needed for our selectors)
    if (sel.includes(" ") || sel.includes(">")) {
      // Handle descendant / child combinators right-to-left
      const tokens = [];
      let buf = "";
      let inBracket = 0;
      for (let i = 0; i < sel.length; i++) {
        const ch = sel[i];
        if (ch === "[") inBracket++;
        else if (ch === "]") inBracket = Math.max(0, inBracket - 1);
        if (inBracket === 0 && (ch === " " || ch === ">")) {
          if (buf.trim()) tokens.push(buf.trim());
          if (ch === ">") tokens.push(">");
          buf = "";
        } else {
          buf += ch;
        }
      }
      if (buf.trim()) tokens.push(buf.trim());
      if (tokens.length === 1) return matchSingleSelector(el, tokens[0]);
      const last = tokens[tokens.length - 1];
      if (!matchSingleSelector(el, last)) return false;
      let idx = tokens.length - 2;
      let cur = el;
      while (idx >= 0) {
        let direct = false;
        if (tokens[idx] === ">") {
          direct = true;
          idx--;
        }
        const need = tokens[idx];
        idx--;
        if (direct) {
          if (!cur.parentElement || !matchSingleSelector(cur.parentElement, need)) return false;
          cur = cur.parentElement;
        } else {
          let anc = cur.parentElement;
          let matched = null;
          while (anc) {
            if (matchSingleSelector(anc, need)) { matched = anc; break; }
            anc = anc.parentElement;
          }
          if (!matched) return false;
          cur = matched;
        }
      }
      return true;
    }

    // Handle :not(...)
    let base = sel;
    const notMatches = [];
    base = base.replace(/:not\(([^)]+)\)/g, (_, inner) => {
      notMatches.push(inner.trim());
      return "";
    });
    for (const neg of notMatches) {
      if (matchSingleSelector(el, neg)) return false;
    }

    // Parse tag, #id, .class, [attr], [attr="val"]
    let rest = base;
    const attrs = [];
    rest = rest.replace(/\[([^\]]+)\]/g, (_, inner) => {
      const eq = inner.indexOf("=");
      if (eq === -1) {
        attrs.push({ name: inner.trim(), hasVal: false });
      } else {
        const name = inner.slice(0, eq).trim();
        let val = inner.slice(eq + 1).trim();
        if ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith("'") && val.endsWith("'"))) {
          val = val.slice(1, -1);
        }
        attrs.push({ name, hasVal: true, val });
      }
      return "";
    });

    const classes = [];
    rest = rest.replace(/\.([a-zA-Z0-9_-]+)/g, (_, cls) => {
      classes.push(cls);
      return "";
    });

    let idReq = null;
    rest = rest.replace(/#([a-zA-Z0-9_-]+)/g, (_, id) => {
      idReq = id;
      return "";
    });

    const tagReq = rest.trim().toLowerCase();
    if (tagReq && tagReq !== "*" && el.tagName.toLowerCase() !== tagReq) return false;
    if (idReq && el.id !== idReq) return false;
    for (const c of classes) {
      if (!el.classList.contains(c)) return false;
    }
    for (const a of attrs) {
      if (!el.hasAttribute(a.name)) return false;
      if (a.hasVal && String(el.getAttribute(a.name)) !== a.val) return false;
    }
    return true;
  }

  function matchSelectorList(el, selectorList) {
    if (!selectorList) return false;
    const parts = [];
    let buf = "";
    let depth = 0;
    for (let i = 0; i < selectorList.length; i++) {
      const ch = selectorList[i];
      if (ch === "(" || ch === "[") depth++;
      else if (ch === ")" || ch === "]") depth = Math.max(0, depth - 1);
      if (depth === 0 && ch === ",") {
        parts.push(buf.trim());
        buf = "";
      } else {
        buf += ch;
      }
    }
    if (buf.trim()) parts.push(buf.trim());
    return parts.some(p => matchSingleSelector(el, p));
  }

  class MockEventTarget {
    constructor() {
      this._listeners = [];
    }
    addEventListener(type, fn, opts) {
      const capture = typeof opts === "boolean" ? opts : Boolean(opts && opts.capture);
      this._listeners.push({ type, fn, capture });
    }
    removeEventListener(type, fn, opts) {
      const capture = typeof opts === "boolean" ? opts : Boolean(opts && opts.capture);
      this._listeners = this._listeners.filter(l => !(l.type === type && l.fn === fn && l.capture === capture));
    }
    _invokeListeners(ev, capturePhase) {
      const snap = this._listeners.slice();
      for (const l of snap) {
        if (l.type === ev.type && l.capture === capturePhase) {
          if (ev._immediateStopped) break;
          ev.currentTarget = this;
          l.fn.call(this, ev);
        }
      }
    }
  }

  class MockElement extends MockEventTarget {
    constructor(tagName, ownerDocument) {
      super();
      this.nodeType = 1;
      this.tagName = String(tagName || "div").toUpperCase();
      this.localName = this.tagName.toLowerCase();
      this.ownerDocument = ownerDocument;
      this.parentNode = null;
      this.childNodes = [];
      this._attrs = Object.create(null);
      this.style = {};
      this.classList = new MockClassList(this);
      this.disabled = false;
      this.hidden = false;
      this.tabIndex = 0;
      this._rect = { left: 0, top: 0, width: 360, height: 640 };
      this._textContent = "";
      this.naturalWidth = 800;
      this.naturalHeight = 600;
      this.complete = true;
    }
    get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
    get children() { return this.childNodes.filter(c => c.nodeType === 1); }
    get childElementCount() { return this.children.length; }
    get firstChild() { return this.childNodes[0] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get previousElementSibling() {
      if (!this.parentNode) return null;
      const kids = this.parentNode.children;
      const idx = kids.indexOf(this);
      return idx > 0 ? kids[idx - 1] : null;
    }
    get isConnected() {
      let cur = this;
      while (cur) {
        if (cur === this.ownerDocument.documentElement || cur === this.ownerDocument) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    get id() { return this._attrs.id || ""; }
    set id(v) { this.setAttribute("id", String(v)); }
    get className() { return this._attrs["class"] || ""; }
    set className(v) {
      this._attrs["class"] = String(v || "");
      this.classList._syncFromString(v);
    }
    get src() { return this._attrs.src || ""; }
    set src(v) { this.setAttribute("src", String(v)); }
    get currentSrc() { return this._attrs.src || ""; }
    get alt() { return this._attrs.alt || ""; }
    set alt(v) { this.setAttribute("alt", String(v)); }
    get textContent() { return this._textContent; }
    set textContent(v) {
      this._textContent = String(v == null ? "" : v);
      if (this._textContent === "") this.childNodes = [];
    }
    get clientWidth() { return this._rect.width; }
    get clientHeight() { return this._rect.height; }
    get offsetWidth() { return this._rect.width; }
    get offsetHeight() { return this._rect.height; }
    setRect(r) { this._rect = Object.assign({ left: 0, top: 0, width: 360, height: 640 }, r); }
    getBoundingClientRect() {
      return {
        left: this._rect.left,
        top: this._rect.top,
        width: this._rect.width,
        height: this._rect.height,
        right: this._rect.left + this._rect.width,
        bottom: this._rect.top + this._rect.height
      };
    }
    setAttribute(name, val) {
      const k = String(name);
      const prev = this._attrs[k];
      this._attrs[k] = String(val);
      if (k === "class") this.classList._syncFromString(val);
      if (prev !== this._attrs[k]) {
        notifyObservers({ type: "attributes", target: this, attributeName: k, addedNodes: [], removedNodes: [] });
      }
    }
    getAttribute(name) {
      return Object.prototype.hasOwnProperty.call(this._attrs, name) ? this._attrs[name] : null;
    }
    hasAttribute(name) {
      return Object.prototype.hasOwnProperty.call(this._attrs, name);
    }
    removeAttribute(name) {
      const existed = this.hasAttribute(name);
      delete this._attrs[name];
      if (name === "class") this.classList._syncFromString("");
      if (existed) {
        notifyObservers({ type: "attributes", target: this, attributeName: name, addedNodes: [], removedNodes: [] });
      }
    }
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.childNodes.push(child);
      notifyObservers({ type: "childList", target: this, addedNodes: [child], removedNodes: [] });
      return child;
    }
    insertBefore(child, ref) {
      if (!ref) return this.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      const idx = this.childNodes.indexOf(ref);
      child.parentNode = this;
      if (idx < 0) this.childNodes.push(child);
      else this.childNodes.splice(idx, 0, child);
      notifyObservers({ type: "childList", target: this, addedNodes: [child], removedNodes: [] });
      return child;
    }
    removeChild(child) {
      const idx = this.childNodes.indexOf(child);
      if (idx >= 0) {
        this.childNodes.splice(idx, 1);
        child.parentNode = null;
        notifyObservers({ type: "childList", target: this, addedNodes: [], removedNodes: [child] });
      }
      return child;
    }
    contains(node) {
      let cur = node;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    matches(sel) { return matchSelectorList(this, sel); }
    closest(sel) {
      let cur = this;
      while (cur && cur.nodeType === 1) {
        if (cur.matches(sel)) return cur;
        cur = cur.parentElement;
      }
      return null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const c of node.children) {
          if (c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    focus() {}
    click() {
      dispatchEvent(this, createEvent("click", { button: 0, bubbles: true, cancelable: true }));
    }
    dispatchEvent(ev) { return dispatchEvent(this, ev); }
  }

  function notifyObservers(rec) {
    for (const obs of observers) {
      if (!obs._active) continue;
      for (const watch of obs._watches) {
        const target = watch.target;
        const opts = watch.opts || {};
        if (rec.type === "attributes" && opts.attributes) {
          const matchTarget = rec.target === target || (opts.subtree && target.contains(rec.target));
          const matchAttr = !opts.attributeFilter || opts.attributeFilter.includes(rec.attributeName);
          if (matchTarget && matchAttr) {
            obs._cb([rec]);
            break;
          }
        } else if (rec.type === "childList" && opts.childList) {
          if (rec.target === target || (opts.subtree && target.contains(rec.target))) {
            obs._cb([rec]);
            break;
          }
        }
      }
    }
  }

  class MockMutationObserver {
    constructor(cb) {
      this._cb = cb;
      this._watches = [];
      this._active = false;
      observers.push(this);
    }
    observe(target, opts) {
      this._active = true;
      this._watches.push({ target, opts });
    }
    disconnect() {
      this._active = false;
      this._watches = [];
    }
  }

  function createEvent(type, props) {
    const ev = Object.assign({
      type,
      bubbles: true,
      cancelable: true,
      defaultPrevented: false,
      _stopped: false,
      _immediateStopped: false,
      target: null,
      currentTarget: null,
      preventDefault() { if (this.cancelable !== false) this.defaultPrevented = true; },
      stopPropagation() { this._stopped = true; },
      stopImmediatePropagation() { this._immediateStopped = true; this._stopped = true; }
    }, props || {});
    return ev;
  }

  function dispatchEvent(target, ev) {
    ev.target = target;
    const path = [];
    let cur = target;
    while (cur) {
      path.push(cur);
      cur = cur.parentNode || (cur === doc.documentElement ? doc : null);
    }
    // Capture phase: root -> target
    for (let i = path.length - 1; i >= 0; i--) {
      if (ev._stopped) break;
      path[i]._invokeListeners(ev, true);
    }
    // Bubble phase: target -> root
    if (!ev._stopped && ev.bubbles !== false) {
      for (let i = 0; i < path.length; i++) {
        if (ev._stopped) break;
        path[i]._invokeListeners(ev, false);
      }
    }
    return !ev.defaultPrevented;
  }

  const doc = new MockEventTarget();
  doc.nodeType = 9;
  doc.readyState = "complete";
  doc.documentElement = new MockElement("html", doc);
  doc.head = new MockElement("head", doc);
  doc.body = new MockElement("body", doc);
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);
  doc.createElement = (tag) => new MockElement(tag, doc);
  doc.createElementNS = (_, tag) => new MockElement(tag, doc);
  doc.querySelector = (sel) => doc.documentElement.querySelector(sel);
  doc.querySelectorAll = (sel) => doc.documentElement.querySelectorAll(sel);
  doc.getElementById = (id) => doc.documentElement.querySelector("#" + id);
  doc.dispatchEvent = (ev) => dispatchEvent(doc, ev);

  const win = new MockEventTarget();
  win.document = doc;
  win.window = win;
  win.innerWidth = 360;
  win.innerHeight = 640;
  win.getSelection = () => "";
  win.matchMedia = () => ({ matches: false });
  doc.defaultView = win;

  const sandbox = {
    window: win,
    document: doc,
    performance: { now: () => nowTick },
    requestAnimationFrame: (fn) => {
      const id = rafSeq++;
      rafQueue.set(id, fn);
      return id;
    },
    cancelAnimationFrame: (id) => { rafQueue.delete(id); },
    setTimeout: (fn, ms) => {
      const id = timerSeq++;
      timers.set(id, { fn, due: nowTick + (Number(ms) || 0) });
      return id;
    },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: () => 0,
    clearInterval: () => {},
    MutationObserver: MockMutationObserver,
    KeyboardEvent: function (type, init) { return createEvent(type, init); },
    console
  };

  vm.createContext(sandbox);
  vm.runInContext(BUNDLE_SRC, sandbox);

  return {
    win,
    doc,
    sandbox,
    api: win.__agMediaZoom,
    createEvent,
    dispatchEvent,
    advance(ms) {
      nowTick += ms;
      // Drain RAFs
      const rafs = Array.from(rafQueue.entries());
      rafQueue.clear();
      for (const [, fn] of rafs) fn(nowTick);
      // Fire due timers
      for (const [id, entry] of Array.from(timers.entries())) {
        if (entry.due <= nowTick) {
          timers.delete(id);
          entry.fn();
        }
      }
    }
  };
}

function makeTouch(id, x, y, target) {
  return { identifier: id, clientX: x, clientY: y, target };
}

function swipe(env, target, x0, y0, x1, y1, stepMs) {
  const dt = stepMs || 25;
  const tStart = makeTouch(1, x0, y0, target);
  env.dispatchEvent(target, env.createEvent("touchstart", { touches: [tStart], changedTouches: [tStart] }));
  env.advance(dt);
  const tMid = makeTouch(1, (x0 + x1) / 2, (y0 + y1) / 2, target);
  env.dispatchEvent(target, env.createEvent("touchmove", { touches: [tMid], changedTouches: [tMid] }));
  env.advance(dt);
  const tEnd = makeTouch(1, x1, y1, target);
  env.dispatchEvent(target, env.createEvent("touchmove", { touches: [tEnd], changedTouches: [tEnd] }));
  env.advance(10);
  env.dispatchEvent(target, env.createEvent("touchend", { touches: [], changedTouches: [tEnd] }));
}

// =========================================================================
// 1. Pure Slide Math & Rubber-Band Boundary Physics
// =========================================================================
{
  const env = createMockDom();
  const m = env.api.math;

  // 1:1 tracking when neighbor exists
  assert.strictEqual(m.computeSlideOffset(-120, 360, true, true), -120);
  assert.strictEqual(m.computeSlideOffset(95, 360, true, true), 95);

  // Rubber-band resistance at boundaries
  const startRb = m.computeSlideOffset(140, 360, false, true);
  assert(startRb > 0 && startRb < 70, "Expected damped positive rubber-band at start boundary, got " + startRb);
  const endRb = m.computeSlideOffset(-140, 360, true, false);
  assert(endRb < 0 && endRb > -70, "Expected damped negative rubber-band at end boundary, got " + endRb);

  // Threshold & velocity decisions (normalize cross-realm VM objects via Object.assign)
  const norm = (o) => Object.assign({}, o);
  assert.deepStrictEqual(norm(m.evaluateSlideGesture(-90, -0.1, 360, true, true)), { commit: true, dir: 1 });
  assert.deepStrictEqual(norm(m.evaluateSlideGesture(90, 0.1, 360, true, true)), { commit: true, dir: -1 });
  assert.deepStrictEqual(norm(m.evaluateSlideGesture(-40, -0.05, 360, true, true)), { commit: false, dir: 0 });
  assert.deepStrictEqual(norm(m.evaluateSlideGesture(-35, -0.55, 360, true, true)), { commit: true, dir: 1 });
  assert.deepStrictEqual(norm(m.evaluateSlideGesture(120, 0.8, 360, false, true)), { commit: false, dir: 0 });
  assert.deepStrictEqual(norm(m.evaluateSlideGesture(-120, -0.8, 360, true, false)), { commit: false, dir: 0 });
}

// =========================================================================
// 2. Gallery Collection: user-message-media-scroll + inline .prose + standalone
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;

  // User message attachment strip with 2 images, 1 video preview, and 1 document chip
  const strip = doc.createElement("div");
  strip.setAttribute("data-testid", "user-message-media-scroll");
  const btn1 = doc.createElement("button");
  btn1.setAttribute("aria-label", "Screenshot 1");
  const img1 = doc.createElement("img");
  img1.src = "https://example.com/s1.png";
  img1.setRect({ width: 64, height: 64 });
  btn1.appendChild(img1);

  const btnVid = doc.createElement("button");
  const vidThumb = doc.createElement("img");
  vidThumb.src = "https://example.com/v1.png";
  vidThumb.setAttribute("data-testid", "user-message-video-preview");
  btnVid.appendChild(vidThumb);

  const docChip = doc.createElement("button");
  docChip.setAttribute("data-testid", "user-message-document-chip");

  const btn2 = doc.createElement("button");
  btn2.setAttribute("aria-label", "Screenshot 2");
  const img2 = doc.createElement("img");
  img2.src = "https://example.com/s2.png";
  img2.setRect({ width: 64, height: 64 });
  btn2.appendChild(img2);

  strip.appendChild(btn1);
  strip.appendChild(btnVid);
  strip.appendChild(docChip);
  strip.appendChild(btn2);
  doc.body.appendChild(strip);

  const col = api.collectGalleryForElement(img2, "modal");
  assert.strictEqual(col.items.length, 2, "Must exclude video preview and document chip");
  assert.strictEqual(col.index, 1);
  assert.strictEqual(col.items[0].src, "https://example.com/s1.png");
  assert.strictEqual(col.items[1].src, "https://example.com/s2.png");

  // Inline .prose with 2 inspectable images + 1 decorative icon
  const prose = doc.createElement("div");
  prose.className = "prose";
  const p1 = doc.createElement("img");
  p1.src = "https://example.com/p1.png";
  p1.setRect({ width: 300, height: 200 });
  const icon = doc.createElement("img");
  icon.src = "https://example.com/avatar.png";
  icon.className = "avatar";
  icon.setRect({ width: 24, height: 24 });
  const p2 = doc.createElement("img");
  p2.src = "https://example.com/p2.png";
  p2.setRect({ width: 300, height: 200 });
  prose.appendChild(p1);
  prose.appendChild(icon);
  prose.appendChild(p2);
  doc.body.appendChild(prose);

  const inlineCol = api.collectGalleryForElement(p1, "inline");
  assert.strictEqual(inlineCol.items.length, 2, "Must skip decorative avatar in inline gallery");
  assert.strictEqual(inlineCol.index, 0);

  // Standalone single image falls back to [img]
  const soloWrap = doc.createElement("article");
  const soloImg = doc.createElement("img");
  soloImg.src = "https://example.com/solo.png";
  soloImg.setRect({ width: 400, height: 300 });
  soloWrap.appendChild(soloImg);
  doc.body.appendChild(soloWrap);
  const soloCol = api.collectGalleryForElement(soloImg, "inline");
  assert.strictEqual(soloCol.items.length, 1);
  assert.strictEqual(soloCol.index, 0);
}

// =========================================================================
// 3. Standalone Lightbox: Single Image Hides Arrows & Counter
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;
  const ok = api.openInlineLightbox({ src: "https://example.com/only.png", alt: "Only" }, doc);
  assert.strictEqual(ok, true);
  assert.strictEqual(doc.querySelector('[data-testid="agy-mz-gallery-prev"]'), null, "Single image must hide prev arrow");
  assert.strictEqual(doc.querySelector('[data-testid="agy-mz-gallery-next"]'), null, "Single image must hide next arrow");
  assert.strictEqual(doc.querySelector('[data-testid="agy-mz-gallery-counter"]'), null, "Single image must hide counter");
  api.closeInlineLightbox();
}

// =========================================================================
// 4. Standalone Lightbox: Arrow Buttons, Boundaries, Counter, Zoom Reset & Keyboard
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;
  const items = [
    { src: "https://example.com/1.png", alt: "First" },
    { src: "https://example.com/2.png", alt: "Second" },
    { src: "https://example.com/3.png", alt: "Third" }
  ];
  assert.strictEqual(api.openInlineLightbox(items[0], doc, { items, index: 0 }), true);

  const prevBtn = doc.querySelector('[data-testid="agy-mz-gallery-prev"]');
  const nextBtn = doc.querySelector('[data-testid="agy-mz-gallery-next"]');
  const counter = doc.querySelector('[data-testid="agy-mz-gallery-counter"]');
  const img = doc.querySelector('[data-testid="agy-mz-lightbox-image"]');
  const zoomInBtn = doc.querySelector('[data-testid="agy-mz-zoom-in"]');
  const zoomReadout = doc.querySelector('[data-testid="agy-mz-zoom-reset"]');

  assert(prevBtn && nextBtn && counter && img, "Gallery controls must be rendered for multi-image lightbox");
  assert.strictEqual(counter.textContent, "1 / 3");
  assert.strictEqual(prevBtn.disabled, true, "Prev must be disabled at index 0");
  assert.strictEqual(nextBtn.disabled, false, "Next must be enabled at index 0");

  // Zoom in, then click Next -> must switch to image 2 AND reset zoom to 100% Fit!
  zoomInBtn.click();
  zoomInBtn.click();
  assert.notStrictEqual(zoomReadout.textContent, "100%", "Should be zoomed in before navigating");
  nextBtn.click();
  env.advance(300);
  assert.strictEqual(img.src, "https://example.com/2.png");
  assert.strictEqual(counter.textContent, "2 / 3");
  assert.strictEqual(prevBtn.disabled, false);
  assert.strictEqual(nextBtn.disabled, false);
  assert.strictEqual(zoomReadout.textContent, "100%", "Zoom must reset to Fit on image switch");

  // Click Next to reach end boundary (3 / 3)
  nextBtn.click();
  env.advance(300);
  assert.strictEqual(img.src, "https://example.com/3.png");
  assert.strictEqual(counter.textContent, "3 / 3");
  assert.strictEqual(nextBtn.disabled, true, "Next must be disabled at last image");
  assert.strictEqual(prevBtn.disabled, false);

  // Keyboard ArrowLeft at Fit navigates back to 2 / 3
  env.dispatchEvent(doc, env.createEvent("keydown", { key: "ArrowLeft" }));
  env.advance(300);
  assert.strictEqual(img.src, "https://example.com/2.png");
  assert.strictEqual(counter.textContent, "2 / 3");

  // Keyboard ArrowRight when ZOOMED IN must pan, NOT switch gallery image!
  zoomInBtn.click();
  zoomInBtn.click();
  zoomInBtn.click();
  env.advance(260);
  env.dispatchEvent(doc, env.createEvent("keydown", { key: "ArrowRight" }));
  env.advance(260);
  assert.strictEqual(img.src, "https://example.com/2.png", "ArrowRight while zoomed in must pan, not change image");
  assert.strictEqual(counter.textContent, "2 / 3");

  api.closeInlineLightbox();
}

// =========================================================================
// 5. 1:1 Horizontal Swipe at Fit vs Zoomed Pan Preservation + Drawer Isolation
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;
  const items = [
    { src: "https://example.com/a.png", alt: "A" },
    { src: "https://example.com/b.png", alt: "B" },
    { src: "https://example.com/c.png", alt: "C" }
  ];
  api.openInlineLightbox(items[0], doc, { items, index: 0 });

  const stage = doc.querySelector('[data-testid="agy-mz-lightbox-stage"]');
  const transformLayer = stage.querySelector(".agy-mz-transform-layer");
  const img = doc.querySelector('[data-testid="agy-mz-lightbox-image"]');
  const counter = doc.querySelector('[data-testid="agy-mz-gallery-counter"]');
  const zoomInBtn = doc.querySelector('[data-testid="agy-mz-zoom-in"]');

  // Verify touch propagation is stopped so swipe never leaks to background / drawer bubble listeners
  let leakedTouchMoves = 0;
  const onDocBubbleTouchMove = () => { leakedTouchMoves++; };
  doc.addEventListener("touchmove", onDocBubbleTouchMove, false);

  // At index 0, swiping RIGHT (+140px) hits boundary rubber-band and stays at index 0
  const t0 = makeTouch(1, 100, 300, img);
  env.dispatchEvent(img, env.createEvent("touchstart", { touches: [t0], changedTouches: [t0] }));
  env.advance(20);
  const t1 = makeTouch(1, 240, 302, img);
  env.dispatchEvent(img, env.createEvent("touchmove", { touches: [t1], changedTouches: [t1] }));
  const rbMatch = /translate3d\(([-0-9.]+)px/.exec(transformLayer.style.transform || "");
  assert(rbMatch, "Expected transform during boundary swipe, got: " + transformLayer.style.transform);
  const rbTx = parseFloat(rbMatch[1]);
  assert(rbTx > 0 && rbTx < 75, "Expected rubber-band damping at index 0 boundary, got tx=" + rbTx);
  env.advance(15);
  env.dispatchEvent(img, env.createEvent("touchend", { touches: [], changedTouches: [t1] }));
  env.advance(300);
  assert.strictEqual(counter.textContent, "1 / 3", "Boundary swipe right must stay on image 1");

  // Swiping LEFT (-120px) tracks 1:1 and commits to image 2 (2 / 3)
  const s0 = makeTouch(2, 300, 300, img);
  env.dispatchEvent(img, env.createEvent("touchstart", { touches: [s0], changedTouches: [s0] }));
  env.advance(20);
  const s1 = makeTouch(2, 180, 302, img);
  env.dispatchEvent(img, env.createEvent("touchmove", { touches: [s1], changedTouches: [s1] }));
  assert(String(transformLayer.style.transform || "").includes("-120.0px"), "Expected 1:1 tracking -120.0px, got " + transformLayer.style.transform);
  env.advance(15);
  env.dispatchEvent(img, env.createEvent("touchend", { touches: [], changedTouches: [s1] }));
  env.advance(300);
  assert.strictEqual(img.src, "https://example.com/b.png", "Swipe left must advance to image 2");
  assert.strictEqual(counter.textContent, "2 / 3");
  assert.strictEqual(leakedTouchMoves, 0, "Touch events inside lightbox must NOT bubble out to document");

  // Small swipe below threshold (-30px slow) springs back without changing image
  swipe(env, img, 220, 300, 190, 300, 120);
  env.advance(300);
  assert.strictEqual(img.src, "https://example.com/b.png", "Sub-threshold swipe must spring back to current image");
  assert.strictEqual(counter.textContent, "2 / 3");

  // Zoom in (scale > 1.01), then swipe horizontally -> MUST PAN, NEVER switch image!
  zoomInBtn.click();
  zoomInBtn.click();
  zoomInBtn.click();
  env.advance(260);
  swipe(env, img, 300, 300, 140, 300, 20);
  env.advance(300);
  assert.strictEqual(img.src, "https://example.com/b.png", "Horizontal drag while zoomed in must pan, NOT trigger slide");
  assert.strictEqual(counter.textContent, "2 / 3");

  // Reset to Fit, then vertical swipe down triggers dismiss (closes lightbox) without switching image
  doc.querySelector('[data-testid="agy-mz-zoom-reset"]').click();
  env.advance(260);
  swipe(env, img, 180, 180, 184, 380, 20);
  env.advance(350);
  assert.strictEqual(api.isInlineLightboxOpen(), false, "Vertical swipe-to-dismiss must still close lightbox");
  doc.removeEventListener("touchmove", onDocBubbleTouchMove, false);
}

// =========================================================================
// 6. Upstream Media Modal: Injected Gallery Mode (user-message-media-scroll)
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;

  // Build uploaded user-message strip with 3 screenshots
  const strip = doc.createElement("div");
  strip.setAttribute("data-testid", "user-message-media-scroll");
  const thumbs = ["https://example.com/u1.png", "https://example.com/u2.png", "https://example.com/u3.png"].map((src, i) => {
    const b = doc.createElement("button");
    b.setAttribute("aria-label", "Upload " + (i + 1));
    const im = doc.createElement("img");
    im.src = src;
    im.setRect({ width: 64, height: 64 });
    b.appendChild(im);
    strip.appendChild(b);
    return im;
  });
  doc.body.appendChild(strip);

  // User taps screenshot #2 (index 1) -> capture listener records gallery trigger
  thumbs[1].click();

  // Upstream React mounts [data-testid="media-modal"] WITHOUT prev/next buttons
  const modal = doc.createElement("div");
  modal.setAttribute("data-testid", "media-modal");
  const header = doc.createElement("div");
  header.setAttribute("data-testid", "media-modal-header");
  const stage = doc.createElement("div");
  stage.setAttribute("data-testid", "media-modal-stage");
  const txWrap = doc.createElement("div");
  const modalImg = doc.createElement("img");
  modalImg.setAttribute("data-testid", "media-modal-image");
  modalImg.src = "https://example.com/u2.png";
  txWrap.appendChild(modalImg);
  stage.appendChild(txWrap);
  modal.appendChild(header);
  modal.appendChild(stage);
  doc.body.appendChild(modal);

  const entry = api.enhanceMediaModal(modal);
  assert(entry, "enhanceMediaModal must succeed");

  const prevBtn = modal.querySelector('[data-testid="agy-mz-gallery-prev"]');
  const nextBtn = modal.querySelector('[data-testid="agy-mz-gallery-next"]');
  const counter = modal.querySelector('[data-testid="agy-mz-gallery-counter"]');
  assert(prevBtn && nextBtn && counter, "Injected gallery arrows & counter must appear for multi-image user uploads");
  assert.strictEqual(counter.textContent, "2 / 3");
  assert.strictEqual(prevBtn.disabled, false);
  assert.strictEqual(nextBtn.disabled, false);

  // Click Next -> switches to u3.png (3 / 3) and disables next
  nextBtn.click();
  env.advance(300);
  assert.strictEqual(modalImg.src, "https://example.com/u3.png");
  assert.strictEqual(counter.textContent, "3 / 3");
  assert.strictEqual(nextBtn.disabled, true);

  // Swipe right at Fit -> switches back to u2.png (2 / 3)
  swipe(env, modalImg, 100, 300, 240, 302, 20);
  env.advance(300);
  assert.strictEqual(modalImg.src, "https://example.com/u2.png");
  assert.strictEqual(counter.textContent, "2 / 3");

  // Swipe right again -> switches to u1.png (1 / 3) and disables prev
  swipe(env, modalImg, 100, 300, 240, 302, 20);
  env.advance(300);
  assert.strictEqual(modalImg.src, "https://example.com/u1.png");
  assert.strictEqual(counter.textContent, "1 / 3");
  assert.strictEqual(prevBtn.disabled, true);

  // React re-render reconciliation guard: if React resets img.src back to initial u2.png,
  // observer immediately restores active gallery item u1.png!
  modalImg.setAttribute("src", "https://example.com/u2.png");
  assert.strictEqual(modalImg.src, "https://example.com/u1.png", "React re-render must not overwrite active gallery image");

  entry.destroy();
  doc.body.removeChild(modal);

  // Fallback DOM match when modal opens without prior click (e.g. keyboard Enter)
  const modal2 = doc.createElement("div");
  modal2.setAttribute("data-testid", "media-modal");
  const stage2 = doc.createElement("div");
  stage2.setAttribute("data-testid", "media-modal-stage");
  const tx2 = doc.createElement("div");
  const img2 = doc.createElement("img");
  img2.setAttribute("data-testid", "media-modal-image");
  img2.src = "https://example.com/u3.png";
  tx2.appendChild(img2);
  stage2.appendChild(tx2);
  modal2.appendChild(stage2);
  doc.body.appendChild(modal2);

  const entry2 = api.enhanceMediaModal(modal2);
  assert(entry2);
  assert.strictEqual(modal2.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "3 / 3");
  assert.strictEqual(modal2.querySelector('[data-testid="agy-mz-gallery-next"]').disabled, true);
  assert.strictEqual(modal2.querySelector('[data-testid="agy-mz-gallery-prev"]').disabled, false);
  entry2.destroy();
  doc.body.removeChild(modal2);

  // Single-image attachment strip hides arrows & counter
  const soloModal = doc.createElement("div");
  soloModal.setAttribute("data-testid", "media-modal");
  const soloStage = doc.createElement("div");
  soloStage.setAttribute("data-testid", "media-modal-stage");
  const soloTx = doc.createElement("div");
  const soloImg = doc.createElement("img");
  soloImg.setAttribute("data-testid", "media-modal-image");
  soloImg.src = "https://example.com/standalone-only.png";
  soloTx.appendChild(soloImg);
  soloStage.appendChild(soloTx);
  soloModal.appendChild(soloStage);
  doc.body.appendChild(soloModal);

  const soloEntry = api.enhanceMediaModal(soloModal);
  assert(soloEntry);
  assert.strictEqual(soloModal.querySelector('[data-testid="agy-mz-gallery-prev"]'), null);
  assert.strictEqual(soloModal.querySelector('[data-testid="agy-mz-gallery-next"]'), null);
  assert.strictEqual(soloModal.querySelector('[data-testid="agy-mz-gallery-counter"]'), null);
  soloEntry.destroy();
  doc.body.removeChild(soloModal);
}

// =========================================================================
// 7. Upstream Media Modal: Upstream-Nav Mode (already has media-modal-previous/next)
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;

  const modal = doc.createElement("div");
  modal.setAttribute("data-testid", "media-modal");
  const stage = doc.createElement("div");
  stage.setAttribute("data-testid", "media-modal-stage");
  const txWrap = doc.createElement("div");
  const modalImg = doc.createElement("img");
  modalImg.setAttribute("data-testid", "media-modal-image");
  modalImg.src = "https://example.com/c1.png";
  txWrap.appendChild(modalImg);
  stage.appendChild(txWrap);

  let prevClicks = 0;
  let nextClicks = 0;
  const upPrev = doc.createElement("button");
  upPrev.setAttribute("data-testid", "media-modal-previous");
  upPrev.addEventListener("click", () => { prevClicks++; modalImg.src = "https://example.com/c0.png"; });
  const upNext = doc.createElement("button");
  upNext.setAttribute("data-testid", "media-modal-next");
  upNext.addEventListener("click", () => { nextClicks++; modalImg.src = "https://example.com/c2.png"; });

  modal.appendChild(stage);
  modal.appendChild(upPrev);
  modal.appendChild(upNext);
  doc.body.appendChild(modal);

  const entry = api.enhanceMediaModal(modal);
  assert(entry);
  // Must NOT duplicate arrows when upstream already mounts media-modal-previous/next
  assert.strictEqual(modal.querySelector('[data-testid="agy-mz-gallery-prev"]'), null);
  assert.strictEqual(modal.querySelector('[data-testid="agy-mz-gallery-next"]'), null);

  // Horizontal swipe left triggers upstream next button
  swipe(env, modalImg, 300, 300, 160, 302, 20);
  env.advance(300);
  assert.strictEqual(nextClicks, 1, "Swipe left must invoke upstream media-modal-next");
  assert.strictEqual(modalImg.src, "https://example.com/c2.png");

  // Horizontal swipe right triggers upstream previous button
  swipe(env, modalImg, 100, 300, 240, 302, 20);
  env.advance(300);
  assert.strictEqual(prevClicks, 1, "Swipe right must invoke upstream media-modal-previous");
  assert.strictEqual(modalImg.src, "https://example.com/c0.png");

  // Keyboard ArrowRight at Fit triggers upstream next button
  env.dispatchEvent(doc, env.createEvent("keydown", { key: "ArrowRight" }));
  env.advance(300);
  assert.strictEqual(nextClicks, 2, "ArrowRight at Fit must invoke upstream next");

  // 2-finger pinch must zoom without triggering slide navigation
  const p0 = makeTouch(10, 140, 300, modalImg);
  const p1 = makeTouch(11, 220, 300, modalImg);
  env.dispatchEvent(modalImg, env.createEvent("touchstart", { touches: [p0, p1], changedTouches: [p0, p1] }));
  env.advance(20);
  const p0b = makeTouch(10, 100, 300, modalImg);
  const p1b = makeTouch(11, 260, 300, modalImg);
  env.dispatchEvent(modalImg, env.createEvent("touchmove", { touches: [p0b, p1b], changedTouches: [p0b, p1b] }));
  env.advance(20);
  env.dispatchEvent(modalImg, env.createEvent("touchend", { touches: [], changedTouches: [p0b, p1b] }));
  env.advance(260);
  assert(entry.controller.getState().scale > 1.2, "2-finger pinch must zoom cleanly");
  assert.strictEqual(nextClicks, 2, "2-finger pinch must NOT trigger next");
  assert.strictEqual(prevClicks, 1, "2-finger pinch must NOT trigger prev");

  // Zoomed-in horizontal drag must pan, NOT click upstream next/prev
  swipe(env, modalImg, 300, 300, 140, 302, 20);
  env.advance(300);
  assert.strictEqual(nextClicks, 2, "Zoomed-in drag must NOT trigger upstream next");
  assert.strictEqual(prevClicks, 1, "Zoomed-in drag must NOT trigger upstream previous");

  entry.destroy();
  doc.body.removeChild(modal);
}

// =========================================================================
// 8. End-to-End Tap on Inline .prose Image Opens Lightbox With Full Gallery
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;
  const prose = doc.createElement("div");
  prose.className = "prose";
  const a = doc.createElement("img");
  a.src = "https://example.com/inline1.png";
  a.alt = "Inline 1";
  a.setRect({ width: 320, height: 220 });
  const b = doc.createElement("img");
  b.src = "https://example.com/inline2.png";
  b.alt = "Inline 2";
  b.setRect({ width: 320, height: 220 });
  prose.appendChild(a);
  prose.appendChild(b);
  doc.body.appendChild(prose);

  b.click();
  assert.strictEqual(api.isInlineLightboxOpen(), true, "Clicking inline .prose image must open lightbox");
  assert.strictEqual(doc.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "2 / 2");
  assert.strictEqual(doc.querySelector('[data-testid="agy-mz-gallery-next"]').disabled, true);
  assert.strictEqual(doc.querySelector('[data-testid="agy-mz-gallery-prev"]').disabled, false);
  api.closeInlineLightbox();
}

// =========================================================================
// 9. Thumbnail-Backed Composer input-attachment Gallery (Sync + Async React)
//    Navigating 1/2 -> 2/2 -> 1/2 MUST load full-res URLs, NEVER thumbnails,
//    and Copy/Download MUST always receive full-res URLs.
// =========================================================================
{
  const env = createMockDom();
  const { doc, win, sandbox, api } = env;

  const copiedUrls = [];
  const mockNav = {
    clipboard: {
      writeText(text) {
        copiedUrls.push(text);
        return Promise.resolve();
      }
    }
  };
  win.navigator = mockNav;
  sandbox.navigator = mockNav;
  const origAppend = doc.body.appendChild.bind(doc.body);
  const downloadedHrefs = [];
  doc.body.appendChild = (child) => {
    if (child && child.tagName === "A" && child.download) {
      downloadedHrefs.push({ href: child.href, download: child.download });
    }
    return origAppend(child);
  };

  // Build composer input-attachment strip with 2 images whose strip <img> tags
  // render tiny 320px compressed thumbnails while clicking [data-testid="input-attachment-open"]
  // causes React to update the shared [data-testid="media-modal-image"] to full-res.
  const composerStrip = doc.createElement("div");
  composerStrip.setAttribute("data-testid", "composer-attachments-strip");
  const fullUrls = [
    "data:image/png;base64,FULLRES_IMAGE_ONE_DATA",
    "data:image/png;base64,FULLRES_IMAGE_TWO_DATA"
  ];
  const thumbUrls = [
    "data:image/png;base64,TINY_THUMB_1",
    "data:image/png;base64,TINY_THUMB_2"
  ];

  let activeModal = null;
  let activeModalImg = null;
  let openModalForIndex = null;
  const openBtns = [];
  const thumbImgs = [];
  const triggerClickCounts = [0, 0];

  for (let i = 0; i < 2; i++) {
    const att = doc.createElement("div");
    att.setAttribute("data-testid", "input-attachment");
    const openBtn = doc.createElement("button");
    openBtn.setAttribute("type", "button");
    openBtn.setAttribute("data-testid", "input-attachment-open");
    openBtn.setAttribute("aria-label", "Preview photo " + (i + 1));
    const thumb = doc.createElement("img");
    thumb.src = thumbUrls[i];
    thumb.alt = "Image";
    thumb.setRect({ width: 32, height: 32 });
    openBtn.appendChild(thumb);

    const removeBtn = doc.createElement("button");
    removeBtn.setAttribute("type", "button");
    removeBtn.setAttribute("data-testid", "input-attachment-remove");

    openBtn.addEventListener("click", () => {
      triggerClickCounts[i]++;
      if (openModalForIndex) openModalForIndex(i);
    });

    att.appendChild(openBtn);
    att.appendChild(removeBtn);
    composerStrip.appendChild(att);
    openBtns.push(openBtn);
    thumbImgs.push(thumb);
  }
  doc.body.appendChild(composerStrip);

  let upstreamCopySrc = "";
  let upstreamDownloadSrc = "";
  let currentReactSlot = 0;

  openModalForIndex = (idx) => {
    currentReactSlot = idx;
    if (!activeModal) {
      activeModal = doc.createElement("div");
      activeModal.setAttribute("data-testid", "media-modal");
      const header = doc.createElement("div");
      header.setAttribute("data-testid", "media-modal-header");
      const copyBtn = doc.createElement("button");
      copyBtn.setAttribute("data-testid", "media-modal-copy");
      copyBtn.addEventListener("click", () => { upstreamCopySrc = fullUrls[currentReactSlot]; });
      const dlBtn = doc.createElement("button");
      dlBtn.setAttribute("data-testid", "media-modal-download");
      dlBtn.addEventListener("click", () => { upstreamDownloadSrc = fullUrls[currentReactSlot]; });
      header.appendChild(copyBtn);
      header.appendChild(dlBtn);

      const stage = doc.createElement("div");
      stage.setAttribute("data-testid", "media-modal-stage");
      const txWrap = doc.createElement("div");
      activeModalImg = doc.createElement("img");
      activeModalImg.setAttribute("data-testid", "media-modal-image");
      activeModalImg.src = fullUrls[idx];
      txWrap.appendChild(activeModalImg);
      stage.appendChild(txWrap);
      activeModal.appendChild(header);
      activeModal.appendChild(stage);
      doc.body.appendChild(activeModal);
    } else {
      // Simulate React 18/19 async commit updating the shared modal image to full-res
      sandbox.setTimeout(() => {
        if (activeModalImg) activeModalImg.setAttribute("src", fullUrls[idx]);
      }, 20);
    }
  };

  // 9a. User taps attachment 1/2 -> React mounts modal with full-1
  openBtns[0].click();
  assert.strictEqual(triggerClickCounts[0], 1);
  const entry = api.enhanceMediaModal(activeModal);
  assert(entry, "enhanceMediaModal must enhance thumbnail-backed input-attachment modal");
  assert.strictEqual(activeModalImg.src, fullUrls[0], "Slot 1/2 must show full-res image 1");
  assert.strictEqual(activeModal.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "1 / 2");

  // 9b. Navigate 1/2 -> 2/2: MUST delegate to sibling input-attachment-open trigger (with re-entrancy guard)
  //     and MUST NEVER assign TINY_THUMB_2 to media-modal-image!
  const seenModalSrcs = [];
  const origSetAttr = activeModalImg.setAttribute.bind(activeModalImg);
  activeModalImg.setAttribute = (k, v) => {
    if (k === "src") seenModalSrcs.push(String(v));
    return origSetAttr(k, v);
  };

  activeModal.querySelector('[data-testid="agy-mz-gallery-next"]').click();
  assert.strictEqual(triggerClickCounts[1], 1, "Next must synthetically click sibling [data-testid=input-attachment-open]");
  // Before async React commit fires, img must NOT have been overwritten with TINY_THUMB_2
  assert.strictEqual(seenModalSrcs.includes(thumbUrls[1]), false, "MUST NEVER write low-res thumbUrls[1] into media-modal-image");
  env.advance(30); // Async React commit resolves full-2
  assert.strictEqual(activeModalImg.src, fullUrls[1], "Slot 2/2 must display FULL-RES image 2");
  assert.strictEqual(activeModal.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "2 / 2");
  assert.strictEqual(seenModalSrcs.includes(thumbUrls[1]), false, "Low-res thumbnail 2 must NEVER be set on modal img");

  // Copy & Download on slot 2/2 (now React-managed at slot 1) get full-res image 2
  activeModal.querySelector('[data-testid="media-modal-copy"]').click();
  activeModal.querySelector('[data-testid="media-modal-download"]').click();
  assert.strictEqual(upstreamCopySrc, fullUrls[1], "Copy on slot 2/2 must copy full-res image 2");
  assert.strictEqual(upstreamDownloadSrc, fullUrls[1], "Download on slot 2/2 must download full-res image 2");

  // 9c. Navigate 2/2 -> 1/2: uses cached full-res slot 1 immediately (no extra click needed, no thumbnail!)
  activeModal.querySelector('[data-testid="agy-mz-gallery-prev"]').click();
  env.advance(300);
  assert.strictEqual(activeModalImg.src, fullUrls[0], "Returning to 1/2 must show FULL-RES image 1");
  assert.strictEqual(activeModal.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "1 / 2");
  assert.strictEqual(seenModalSrcs.includes(thumbUrls[0]), false, "Low-res thumbnail 1 must NEVER be set on modal img");

  // Copy & Download on slot 1/2 while React still points at slot 2/2 intercept and use FULL-RES image 1!
  copiedUrls.length = 0;
  downloadedHrefs.length = 0;
  activeModal.querySelector('[data-testid="media-modal-copy"]').click();
  activeModal.querySelector('[data-testid="media-modal-download"]').click();
  assert.strictEqual(copiedUrls.length, 1, "Intercepted copy must trigger with cached full-res slot 1");
  assert.strictEqual(copiedUrls[0], fullUrls[0], "Copied URL must be full-res image 1, never thumbnail");
  assert.strictEqual(downloadedHrefs.length, 1, "Intercepted download must trigger with cached full-res slot 1");
  assert.strictEqual(downloadedHrefs[0].href, fullUrls[0], "Downloaded URL must be full-res image 1, never thumbnail");

  // React reconciliation guard: if React re-renders slot 2/2 onto img while user is viewing 1/2,
  // imgObserver restores full-res image 1 (never thumbnail 1)!
  activeModalImg.setAttribute("src", fullUrls[1]);
  assert.strictEqual(activeModalImg.src, fullUrls[0], "Reconciliation must restore full-res image 1");

  // 9d. Navigate 1/2 -> 2/2 again: cached full-res image 2 is reused without re-clicking trigger
  activeModal.querySelector('[data-testid="agy-mz-gallery-next"]').click();
  env.advance(300);
  assert.strictEqual(activeModalImg.src, fullUrls[1], "Cached full-res image 2 restored on return to 2/2");
  assert.strictEqual(triggerClickCounts[1], 1, "Cached full-res slot 2 must not re-click trigger");

  entry.destroy();
  doc.body.removeChild(activeModal);
  doc.body.removeChild(composerStrip);
}

// =========================================================================
// 10. Thumbnail-Backed user-message-media-scroll Gallery with React DH Fiber
//     Each sent attachment has its own modal; DH fiber exposes full-res F3a()
//     so navigating 1/2 -> 2/2 shows FULL-RES image 2 without spawning a 2nd modal.
// =========================================================================
{
  const env = createMockDom();
  const { doc, api } = env;

  const strip = doc.createElement("div");
  strip.setAttribute("data-testid", "user-message-media-scroll");
  const thumbs = ["data:image/png;base64,SENT_THUMB_1", "data:image/png;base64,SENT_THUMB_2"];
  const fulls = ["https://127.0.0.1:45257/artifacts/sent-full-1.png", "https://127.0.0.1:45257/artifacts/sent-full-2.png"];
  const sentBtns = [];
  let secondBtnClicks = 0;

  for (let i = 0; i < 2; i++) {
    const btn = doc.createElement("button");
    btn.setAttribute("aria-label", "Sent Photo " + (i + 1));
    // Simulate React DH/CH fiber ancestor exposing src: () => F3a(...)
    btn["__reactFiber$test"] = {
      memoizedProps: {},
      return: {
        memoizedProps: {
          mediaType: "image",
          originalFilePath: "photo-" + (i + 1) + ".png",
          src: () => fulls[i]
        },
        return: null
      }
    };
    if (i === 1) {
      btn.addEventListener("click", () => { secondBtnClicks++; });
    }
    const im = doc.createElement("img");
    im.src = thumbs[i];
    im.setRect({ width: 64, height: 64 });
    btn.appendChild(im);
    strip.appendChild(btn);
    sentBtns.push(btn);
  }
  doc.body.appendChild(strip);

  // User taps sent attachment 1/2 -> React mounts EI modal with full-1 (or even initially thumb-1)
  sentBtns[0].click();
  const modal = doc.createElement("div");
  modal.setAttribute("data-testid", "media-modal");
  const stage = doc.createElement("div");
  stage.setAttribute("data-testid", "media-modal-stage");
  const tx = doc.createElement("div");
  const modalImg = doc.createElement("img");
  modalImg.setAttribute("data-testid", "media-modal-image");
  modalImg.src = fulls[0];
  tx.appendChild(modalImg);
  stage.appendChild(tx);
  modal.appendChild(stage);
  doc.body.appendChild(modal);

  const entry = api.enhanceMediaModal(modal);
  assert(entry);
  assert.strictEqual(modal.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "1 / 2");
  assert.strictEqual(modalImg.src, fulls[0]);

  // Navigate 1/2 -> 2/2 -> MUST resolve fulls[1] from DH fiber (NOT thumbs[1], and MUST NOT click sentBtns[1] to spawn a 2nd modal!)
  modal.querySelector('[data-testid="agy-mz-gallery-next"]').click();
  env.advance(300);
  assert.strictEqual(modalImg.src, fulls[1], "Sent message gallery 2/2 must display full-res artifact URL from DH fiber");
  assert.strictEqual(secondBtnClicks, 0, "user-message-media-scroll must NOT click sibling button (avoids duplicate modal)");
  assert.strictEqual(modal.querySelector('[data-testid="agy-mz-gallery-counter"]').textContent, "2 / 2");

  // Navigate back 2/2 -> 1/2 -> displays fulls[0]
  modal.querySelector('[data-testid="agy-mz-gallery-prev"]').click();
  env.advance(300);
  assert.strictEqual(modalImg.src, fulls[0], "Returning to sent message 1/2 must display full-res image 1");

  entry.destroy();
  doc.body.removeChild(modal);
  doc.body.removeChild(strip);
}

console.log("ALL_MEDIA_ZOOM_GALLERY_TESTS_PASSED");
`

	scriptPath := filepath.Join(t.TempDir(), "gallery_runtime_test.js")
	if err := os.WriteFile(scriptPath, []byte(harness), 0o600); err != nil {
		t.Fatalf("write gallery_runtime_test.js: %v", err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("media_zoom gallery Node behavioral tests failed: %v\n%s", runErr, string(out))
	}
	if !strings.Contains(string(out), "ALL_MEDIA_ZOOM_GALLERY_TESTS_PASSED") {
		t.Fatalf("unexpected test output:\n%s", string(out))
	}
}

package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSidePaneOverviewToggleButtonCSSContracts(t *testing.T) {
	surfacesPath := filepath.Join("..", "..", "..", "..", "web", "src", "patches", "gemini_ui", "surfaces.js")
	raw, err := os.ReadFile(surfacesPath)
	if err != nil {
		t.Fatalf("read surfaces.js: %v", err)
	}
	src := string(raw)

	if strings.Contains(src, ":has(") {
		t.Fatalf("surfaces.js must not contain any :has() CSS selector")
	}

	required := []string{
		`body.agy-gem-right-open [data-testid="toggle-overview-panel"]`,
		`body.agy-gem-right-open [data-overview-panel-toggle]`,
		`body.agy-gem-right-open [data-main-content-header] [data-testid="pane-titlebar-toolbar"] [data-testid="toggle-overview-panel"]`,
		`body.agy-gem-right-open [data-testid="pane-title-bar"] [data-testid="pane-titlebar-toolbar"] [data-testid="toggle-overview-panel"]`,
		`.agy-sheet[data-side-panel-maximized="true"] [data-testid="toggle-overview-panel"]`,
		`.agy-sheet[data-side-panel-maximized="true"] [data-overview-panel-toggle]`,
		`display: none !important;`,
		`pointer-events: none !important;`,
	}
	for _, needle := range required {
		if !strings.Contains(src, needle) {
			t.Fatalf("surfaces.js missing required side-pane overview-button hide rule: %q", needle)
		}
	}

	if strings.Contains(src, `data-side-panel-docked="true"`) {
		t.Fatalf("surfaces.js must not hide toggle-overview-panel in wide desktop/tablet docked split-view")
	}
}

func TestSidePaneRightOpenSyncBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	patchDir := filepath.Join("..", "..", "..", "..", "web", "src", "patches", "gemini_ui")
	fragments := []string{
		"config.js",
		"tokens.js",
		"surfaces.js",
		"composer.js",
		"drawer.js",
		"sheets.js",
		"dom-hooks.js",
		"public-api.js",
	}
	var bundle strings.Builder
	bundle.WriteString("(function(){\n")
	for _, name := range fragments {
		raw, readErr := os.ReadFile(filepath.Join(patchDir, name))
		if readErr != nil {
			t.Fatalf("read %s: %v", name, readErr)
		}
		bundle.Write(raw)
		bundle.WriteByte('\n')
	}
	bundle.WriteString("})();\n")

	harness := `
"use strict";
const assert = require("assert");
const vm = require("vm");

const BUNDLE_SRC = ` + strconv.Quote(bundle.String()) + `;

function makeClassList(el) {
  const set = new Set();
  return {
    add(...cls) { for (const c of cls) if (c) set.add(c); },
    remove(...cls) { for (const c of cls) set.delete(c); },
    contains(c) { return set.has(c); },
    toArray() { return [...set]; }
  };
}

function makeEl(tag, attrs = {}) {
  const attrMap = new Map(Object.entries(attrs));
  const listeners = Object.create(null);
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    get id() { return attrMap.has("id") ? String(attrMap.get("id")) : ""; },
    set id(v) { attrMap.set("id", String(v)); },
    style: {},
    children: [],
    parentElement: null,
    isConnected: true,
    classList: makeClassList(),
    getAttribute(k) { return attrMap.has(k) ? String(attrMap.get(k)) : null; },
    setAttribute(k, v) { attrMap.set(k, String(v)); },
    removeAttribute(k) { attrMap.delete(k); },
    hasAttribute(k) { return attrMap.has(k); },
    appendChild(child) {
      child.parentElement = el;
      el.children.push(child);
      return child;
    },
    removeChild(child) {
      const idx = el.children.indexOf(child);
      if (idx !== -1) el.children.splice(idx, 1);
      child.parentElement = null;
      return child;
    },
    contains(node) {
      let cur = node;
      while (cur) {
        if (cur === el) return true;
        cur = cur.parentElement;
      }
      return false;
    },
    get previousElementSibling() {
      if (!el.parentElement) return null;
      const idx = el.parentElement.children.indexOf(el);
      return idx > 0 ? el.parentElement.children[idx - 1] : null;
    },
    get nextElementSibling() {
      if (!el.parentElement) return null;
      const idx = el.parentElement.children.indexOf(el);
      return idx >= 0 && idx + 1 < el.parentElement.children.length ? el.parentElement.children[idx + 1] : null;
    },
    addEventListener(type, fn) {
      (listeners[type] = listeners[type] || []).push(fn);
    },
    removeEventListener(type, fn) {
      if (!listeners[type]) return;
      listeners[type] = listeners[type].filter(f => f !== fn);
    },
    _matchesSingle(sel) {
      sel = sel.trim();
      if (!sel) return false;
      if (sel.startsWith(".")) return el.classList.contains(sel.slice(1));
      const attrMatch = sel.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
      if (attrMatch) {
        const [, k, v] = attrMatch;
        return v === undefined ? el.hasAttribute(k) : el.getAttribute(k) === v;
      }
      if (sel.toUpperCase() === el.tagName) return true;
      return false;
    },
    matches(selector) {
      return selector.split(",").some(s => el._matchesSingle(s));
    },
    closest(selector) {
      let cur = el;
      while (cur) {
        if (cur.matches && cur.matches(selector)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelector(selector) {
      for (const ch of el.children) {
        if (ch.matches && ch.matches(selector)) return ch;
        const found = ch.querySelector(selector);
        if (found) return found;
      }
      return null;
    },
    querySelectorAll(selector) {
      const out = [];
      for (const ch of el.children) {
        if (ch.matches && ch.matches(selector)) out.push(ch);
        out.push(...ch.querySelectorAll(selector));
      }
      return out;
    }
  };
  return el;
}

async function runTests() {
  const docListeners = { capture: Object.create(null), bubble: Object.create(null) };
  const rafQueue = [];
  const motionCalls = [];

  const head = makeEl("head");
  const body = makeEl("body");
  const html = makeEl("html");
  html.appendChild(head);
  html.appendChild(body);

  const shell = makeEl("div"); shell.classList.add("agy-shell");
  const sheet = makeEl("div"); sheet.classList.add("agy-sheet");
  const host = makeEl("div");
  const main = makeEl("div");
  const popover = makeEl("div", { "data-testid": "side-panel-popover" });
  const backdrop = makeEl("div", { "data-testid": "side-panel-popover-backdrop" });
  const drawer = makeEl("div");
  const content = makeEl("div", { "data-testid": "side-panel-popover-content" });
  const innerPanel = makeEl("div", { "data-side-panel-open": "false" });
  drawer.style.visibility = "hidden";
  backdrop.style.pointerEvents = "none";

  content.appendChild(innerPanel);
  drawer.appendChild(content);
  popover.appendChild(backdrop);
  popover.appendChild(drawer);
  host.appendChild(main);
  host.appendChild(popover);

  const auxBtn = makeEl("button", { "data-testid": "toggle-aux-sidebar", "aria-expanded": "false" });
  const overviewBtn = makeEl("button", { "data-testid": "toggle-overview-panel", "data-overview-panel-toggle": "" });
  sheet.appendChild(overviewBtn);
  sheet.appendChild(host);
  shell.appendChild(sheet);
  shell.appendChild(auxBtn);
  body.appendChild(shell);

  let sidePanelOpen = false;
  function setReactSidePanelOpen(open) {
    sidePanelOpen = open;
    if (open) {
      main.setAttribute("data-split-overlaid", "true");
      drawer.style.visibility = "visible";
      backdrop.style.pointerEvents = "auto";
      innerPanel.setAttribute("data-side-panel-open", "true");
      auxBtn.setAttribute("aria-expanded", "true");
    } else {
      main.removeAttribute("data-split-overlaid");
      drawer.style.visibility = "hidden";
      backdrop.style.pointerEvents = "none";
      innerPanel.setAttribute("data-side-panel-open", "false");
      auxBtn.setAttribute("aria-expanded", "false");
    }
  }

  const doc = {
    documentElement: html,
    head,
    body,
    activeElement: body,
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return html.querySelector('[id="' + id + '"]'); },
    querySelector(sel) { return html.querySelector(sel); },
    querySelectorAll(sel) { return html.querySelectorAll(sel); },
    addEventListener(type, fn, opts) {
      const cap = typeof opts === "boolean" ? opts : Boolean(opts && opts.capture);
      const bucket = cap ? docListeners.capture : docListeners.bubble;
      (bucket[type] = bucket[type] || []).push(fn);
    }
  };

  function dispatchClick(target, reactHandler) {
    for (const fn of (docListeners.capture.click || [])) fn({ target });
    if (typeof reactHandler === "function") reactHandler();
    for (const fn of (docListeners.bubble.click || [])) fn({ target });
  }

  const win = {
    document: doc,
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    requestAnimationFrame(cb) { rafQueue.push(cb); return rafQueue.length; },
    cancelAnimationFrame() {},
    __agDomScheduler: {
      subscribe(id, cb) { return () => {}; },
      setMotionActive(active, key, maxMs) { motionCalls.push({ active, key, maxMs }); }
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    setTimeout,
    clearTimeout,
    Promise,
    requestAnimationFrame: win.requestAnimationFrame,
    cancelAnimationFrame: win.cancelAnimationFrame,
    console
  };
  vm.createContext(sandbox);
  vm.runInContext(BUNDLE_SRC, sandbox);

  // Check injected surfaces CSS contains the overview-button hide selectors & zero :has()
  const styleSurfaces = doc.getElementById("agy-gemini-surfaces");
  assert.ok(styleSurfaces, "agy-gemini-surfaces style element must be injected");
  assert.ok(styleSurfaces.textContent.includes('body.agy-gem-right-open [data-testid="toggle-overview-panel"]'),
    "injected CSS must hide toggle-overview-panel when body.agy-gem-right-open");
  assert.ok(!styleSurfaces.textContent.includes(":has("), "injected CSS must contain zero :has()");

  // 1. Initial closed state
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false, "initially closed");

  // 2. Sync click on toggle-aux-sidebar -> opens side pane immediately on frame 0
  dispatchClick(auxBtn, () => setReactSidePanelOpen(true));
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), true, "body.agy-gem-right-open immediately true on click open");
  assert.strictEqual(host.classList.contains("agy-gem-right-open"), true, "host.agy-gem-right-open immediately true on click open");

  // 3. Sync click on toggle-aux-sidebar -> closes side pane immediately on frame 0
  dispatchClick(auxBtn, () => setReactSidePanelOpen(false));
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false, "body.agy-gem-right-open immediately false on click close");

  // 4. Deferred React 18 rAF commit on toggle-aux-sidebar click (even while scheduler is paused)
  dispatchClick(auxBtn, null); // React has NOT committed yet during bubble
  await Promise.resolve();     // Still not committed during first microtask
  await Promise.resolve();
  setReactSidePanelOpen(true); // React commits before next animation frame
  assert.ok(rafQueue.length > 0, "must arm rAF fallback when React commit is deferred");
  while (rafQueue.length > 0) rafQueue.shift()();
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), true, "body.agy-gem-right-open flips on rAF without waiting 320ms");

  // 5. Clicking side-panel-popover-backdrop closes immediately even if RIGHT_BACKDROP class was removed
  backdrop.classList.remove("agy-gem-right-backdrop");
  dispatchClick(backdrop, () => setReactSidePanelOpen(false));
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false, "backdrop click clears agy-gem-right-open immediately");

  // 6. Programmatic open (e.g. clicking Review / file link inside Overview Panel -> syncState)
  setReactSidePanelOpen(true);
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), true, "programmatic open syncs body.agy-gem-right-open");

  // 7. Swipe-to-open cancelled: agy-gem-right-pushing prevents premature flicker mid-drag
  setReactSidePanelOpen(false);
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false);

  body.classList.add("agy-gem-right-pushing");
  host.classList.add("agy-gem-right-pushing");
  // Simulate touch-gestures pre-mount toggleBtn.click() mid-drag
  dispatchClick(auxBtn, () => setReactSidePanelOpen(true));
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false, "must NOT flip agy-gem-right-open mid-drag while agy-gem-right-pushing");
  // User cancels swipe -> revert
  setReactSidePanelOpen(false);
  body.classList.remove("agy-gem-right-pushing");
  host.classList.remove("agy-gem-right-pushing");
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false, "remains closed after cancelled swipe");

  // 8. Swipe-to-open committed -> touch-gestures applies agy-gem-right-open & clears pushing -> syncState keeps it open
  setReactSidePanelOpen(true);
  body.classList.add("agy-gem-right-open");
  host.classList.add("agy-gem-right-open");
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), true, "stays open after committed swipe");

  // 9. Resizing to wide desktop docked mode unmounts side-panel-popover -> syncState clears agy-gem-right-open
  host.removeChild(popover);
  sheet.setAttribute("data-side-panel-docked", "true");
  win.__agGeminiUi.syncState();
  assert.strictEqual(body.classList.contains("agy-gem-right-open"), false, "docked mode must NOT set agy-gem-right-open so overview toggle stays available");

  console.log("ALL_SIDEPANE_OVERVIEW_BTN_TESTS_PASSED");
}

runTests().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "sidepane_overview_btn_harness.js")
	if writeErr := os.WriteFile(scriptPath, []byte(harness), 0o600); writeErr != nil {
		t.Fatalf("write harness: %v", writeErr)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("node runtime test failed: %v\noutput:\n%s", runErr, string(out))
	}
	if !strings.Contains(string(out), "ALL_SIDEPANE_OVERVIEW_BTN_TESTS_PASSED") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}

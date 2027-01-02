package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestHeaderComposerRedesignStaticContracts(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	files := []string{
		filepath.Join("web", "src", "patches", "gemini_ui", "config.js"),
		filepath.Join("web", "src", "patches", "gemini_ui", "tokens.js"),
		filepath.Join("web", "src", "patches", "gemini_ui", "surfaces.js"),
		filepath.Join("web", "src", "patches", "gemini_ui", "composer.js"),
		filepath.Join("web", "src", "patches", "gemini_ui", "dom-hooks.js"),
	}

	var contents = make(map[string]string, len(files))
	for _, rel := range files {
		raw, rErr := os.ReadFile(filepath.Join(repoRoot, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		src := string(raw)
		if strings.Contains(src, ":has(") {
			t.Fatalf("%s must not contain :has() selector", rel)
		}
		contents[rel] = src
	}

	composer := contents[filepath.Join("web", "src", "patches", "gemini_ui", "composer.js")]
	if strings.Contains(composer, "width: 32px !important;") && strings.Contains(composer, ".agy-model-trigger-icon svg") &&
		strings.Contains(composer, "max-width: none !important;") {
		t.Fatal("composer.js must not force 32px oversized model trigger icon SVG")
	}
	for _, needle := range []string{
		".agy-model-trigger-short",
		"width: 16px !important;",
		"[data-agy-model-trunc=\"1\"] .agy-model-trigger-short",
		"width: 22px !important;",
		"max-width: 96px !important;",
		"min-width: 0 !important;",
		"width: 56px !important;",
		"height: 56px !important;",
		"[data-testid=\"input-attachment\"] > button.absolute",
		"border-radius: 9999px !important;",
		"width: 12px !important;",
		".surface-composer.agy-gem-composer-generating [data-testid=\"voice-live-pill\"]:not(.bg-red-600)",
		".surface-composer.agy-gem-composer-can-send [data-testid=\"voice-live-pill\"]:not(.bg-red-600)",
		"48px",
	} {
		if !strings.Contains(composer, needle) {
			t.Fatalf("composer.js missing expected redesign contract %q", needle)
		}
	}
	if strings.Contains(composer, "max-width: 68px !important;") {
		t.Fatal("composer.js must not clamp short model trigger label to 68px (truncates DeepSeek)")
	}
	if strings.Contains(composer, "[data-testid=\"voice-live-pill\"]::after") {
		t.Fatal("composer.js must not put ::after overlay on voice-live-pill wrapper (blocks taps on voice-start-button/voice-end-button)")
	}
	if !strings.Contains(composer, "[data-testid=\"voice-live-pill\"] [data-testid=\"voice-start-button\"]::after") {
		t.Fatal("composer.js must keep expanded ::after touch target on voice-start-button itself")
	}
	if strings.Contains(composer, "input-attachment-remove") || strings.Contains(composer, "chat-composer-attachment-remove") {
		t.Fatal("composer.js must keep attachment remove button circular without touching forbidden remove-testid selectors")
	}

	surfaces := contents[filepath.Join("web", "src", "patches", "gemini_ui", "surfaces.js")]
	if strings.Contains(surfaces, `data-agy-ambient="true"`) {
		t.Fatal("surfaces.js must not exclude Ambient Glass from Concept B mobile header or Concept E title scroll")
	}
	for _, needle := range []string{
		"[data-testid=\"pane-title-bar\"]",
		"[data-main-content-header]",
		"[data-main-content-header]::after",
		"div.absolute.left-0.top-0.z-50:not(.bottom-0):not(.surface-opaque)",
		"[data-testid=\"pane-titlebar-toolbar\"][data-reveal-on-hover]",
		"height: 56px !important;",
		"transition: opacity 80ms ease-out !important;",
		"calc(56px + env(safe-area-inset-top, 0px))",
		"height: 40px !important;",
		"width: 20px !important;",
		"var(--gem-header-fade, none)",
		".agy-gem-hdr-pill-left",
		".agy-gem-hdr-pill-right",
		"body.agy-gem-right-open [data-testid=\"pane-title-bar\"] [data-testid=\"pane-titlebar-toolbar\"] [data-testid=\"toggle-overview-panel\"]",
		"Concept E: phone conversation title scrolls on one line",
		"overflow-x: auto !important;",
		"data-agy-title-scroll",
		"scrollbar-width: none !important;",
		"48px",
	} {
		if !strings.Contains(surfaces, needle) {
			t.Fatalf("surfaces.js missing expected Concept B header contract %q", needle)
		}
	}
	if strings.Contains(composer, "background-color: rgba(255, 255, 255, 0.10) !important;") {
		t.Fatal("composer.js must use mode-aware --agy-amb-btn-bg instead of hardcoded dark-only rgba(255, 255, 255, 0.10)")
	}
	for _, needle := range []string{
		"var(--agy-amb-btn-bg,",
		"var(--agy-amb-border,",
	} {
		if !strings.Contains(composer, needle) {
			t.Fatalf("composer.js missing Ambient Light/Dark parity token %q", needle)
		}
	}
	drawerRaw, dErr := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "gemini_ui", "drawer.js"))
	if dErr != nil {
		t.Fatalf("read drawer.js: %v", dErr)
	}
	if strings.Contains(string(drawerRaw), `html:not([data-agy-ambient="true"]) .agy-gem-settings-header[data-agy-hdr-scrolled="1"]`) {
		t.Fatal("drawer.js must not exclude Ambient Glass from scrolled Settings collapsing header divider")
	}
	ambientStylesRaw, aErr := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "ambient_theme", "styles.js"))
	if aErr != nil {
		t.Fatalf("read ambient_theme/styles.js: %v", aErr)
	}
	ambientStyles := string(ambientStylesRaw)
	for _, needle := range []string{
		"--gem-header-fade: none !important;",
		"--gem-hdr-pill-bg: var(--agy-amb-glass-pill) !important;",
		"--gem-hdr-pill-border: var(--agy-amb-pill-border) !important;",
		".agy-gem-hdr-pill-left",
		".agy-gem-hdr-pill-right",
		".bg-background.agy-gem-hdr-pill-right",
		".agy-gem-settings-header[data-agy-hdr-scrolled=\"1\"]",
	} {
		if !strings.Contains(ambientStyles, needle) {
			t.Fatalf("ambient_theme/styles.js missing Concept B / Settings header parity rule %q", needle)
		}
	}
	for _, forbidden := range []string{
		"-webkit-line-clamp: 2",
		"Concept D",
	} {
		if strings.Contains(surfaces, forbidden) {
			t.Fatalf("surfaces.js must not contain removed Concept D rule %q", forbidden)
		}
	}
	domHooks := contents[filepath.Join("web", "src", "patches", "gemini_ui", "dom-hooks.js")]
	if !strings.Contains(domHooks, "syncConversationTitleScroll") {
		t.Fatal("dom-hooks.js missing expected Concept E contract \"syncConversationTitleScroll\"")
	}
	if strings.Contains(surfaces, `data-side-panel-docked="true"`) {
		t.Fatal("surfaces.js must not hide toggle-overview-panel in wide desktop docked view")
	}

	tokens := contents[filepath.Join("web", "src", "patches", "gemini_ui", "tokens.js")]
	for _, needle := range []string{
		"--gem-header-fade:",
		"--gem-hdr-pill-bg:",
		"--gem-hdr-pill-border:",
	} {
		if !strings.Contains(tokens, needle) {
			t.Fatalf("tokens.js missing expected header token %q", needle)
		}
	}
}

func TestHeaderComposerRedesignRuntimeInNode(t *testing.T) {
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

function makeStyle() {
  const props = new Map();
  return {
    display: "",
    getPropertyValue(k) { return props.get(k) || ""; },
    setProperty(k, v) { props.set(k, String(v)); },
    removeProperty(k) { props.delete(k); }
  };
}

function makeEl(tag, attrs = {}) {
  const attrMap = new Map(Object.entries(attrs));
  const listeners = Object.create(null);
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    id: "",
    className: "",
    textContent: "",
    innerHTML: "",
    hidden: false,
    style: makeStyle(),
    children: [],
    childNodes: [],
    parentElement: null,
    parentNode: null,
    isConnected: true,
    classList: makeClassList(),
    get firstChild() { return el.childNodes[0] || null; },
    get firstElementChild() { return el.children[0] || null; },
    get nextSibling() {
      if (!el.parentNode) return null;
      const idx = el.parentNode.childNodes.indexOf(el);
      return idx >= 0 && idx + 1 < el.parentNode.childNodes.length ? el.parentNode.childNodes[idx + 1] : null;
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
    getAttribute(k) { return attrMap.has(k) ? String(attrMap.get(k)) : null; },
    setAttribute(k, v) { attrMap.set(k, String(v)); },
    removeAttribute(k) { attrMap.delete(k); },
    hasAttribute(k) { return attrMap.has(k); },
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentElement = el;
      child.parentNode = el;
      el.children.push(child);
      el.childNodes.push(child);
      return child;
    },
    insertBefore(child, ref) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentElement = el;
      child.parentNode = el;
      const idx = ref ? el.childNodes.indexOf(ref) : -1;
      if (idx === -1) {
        el.childNodes.push(child);
        el.children.push(child);
      } else {
        el.childNodes.splice(idx, 0, child);
        const cIdx = el.children.indexOf(ref);
        if (cIdx === -1) el.children.push(child);
        else el.children.splice(cIdx, 0, child);
      }
      return child;
    },
    removeChild(child) {
      const idx = el.children.indexOf(child);
      if (idx !== -1) el.children.splice(idx, 1);
      const nIdx = el.childNodes.indexOf(child);
      if (nIdx !== -1) el.childNodes.splice(nIdx, 1);
      child.parentElement = null;
      child.parentNode = null;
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
    addEventListener(type, fn) {
      (listeners[type] = listeners[type] || []).push(fn);
    },
    removeEventListener(type, fn) {
      if (!listeners[type]) return;
      listeners[type] = listeners[type].filter(f => f !== fn);
    },
    getBoundingClientRect() {
      return el._rect || { left: 0, right: 390, width: 390, top: 0, bottom: 52, height: 52 };
    },
    _matchesSingle(sel) {
      sel = sel.trim();
      if (!sel) return false;
      if (sel === "*") return true;
      const hasCls = (c) => Boolean(el.classList.contains(c)) || el.className.split(/\s+/).includes(c);
      if (sel.includes(":not(:disabled)")) {
        const base = sel.replace(":not(:disabled)", "");
        return el._matchesSingle(base) && !el.hasAttribute("disabled");
      }
      const combMatch = sel.match(/^([a-zA-Z0-9-]+)(\[[^\]]+\])$/);
      if (combMatch) {
        return el._matchesSingle(combMatch[1]) && el._matchesSingle(combMatch[2]);
      }
      const multiClassMatch = sel.match(/^\.([a-zA-Z0-9_-]+)((?:\.[a-zA-Z0-9_-]+)+)$/);
      if (multiClassMatch) {
        const all = sel.split(".").filter(Boolean);
        return all.every(c => hasCls(c));
      }
      if (/^[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9_-]+)+$/.test(sel)) {
        const segs = sel.split(".");
        const tagName = segs[0];
        const clsList = segs.slice(1);
        return el.tagName.toUpperCase() === tagName.toUpperCase() && clsList.every(c => hasCls(c));
      }
      const parts = sel.split(/\s+/);
      if (parts.length > 1) {
        const last = parts[parts.length - 1];
        if (!el._matchesSingle(last)) return false;
        let cur = el.parentElement;
        let idx = parts.length - 2;
        while (cur && idx >= 0) {
          if (cur._matchesSingle(parts[idx])) idx--;
          cur = cur.parentElement;
        }
        return idx < 0;
      }
      if (sel.startsWith(".")) return hasCls(sel.slice(1));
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
  const head = makeEl("head");
  const body = makeEl("body");
  const html = makeEl("html");
  html.appendChild(head);
  html.appendChild(body);

  const doc = {
    documentElement: html,
    head,
    body,
    activeElement: body,
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return html.querySelector('[id="' + id + '"]'); },
    querySelector(sel) { return html.querySelector(sel); },
    querySelectorAll(sel) { return html.querySelectorAll(sel); },
    addEventListener() {}
  };

  const win = {
    document: doc,
    innerWidth: 390,
    matchMedia: () => ({ matches: false }),
    getComputedStyle: (el) => el.style,
    addEventListener() {},
    requestAnimationFrame(cb) { cb(); return 1; },
    cancelAnimationFrame() {},
    __agDomScheduler: {
      subscribe(id, cb) { return () => {}; },
      setMotionActive() {}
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

  const api = win.__agGeminiUi;
  assert.ok(api && typeof api.syncState === "function", "__agGeminiUi.syncState available");

  // 1. Model trigger short pill labels populated without mutating upstream label
  const cases = [
    ["Hybrid Orchestrator", "Hybrid"],
    ["Gemini 3.5 Flash", "Gemini"],
    ["Claude Sonnet 5.5", "Claude"],
    ["DeepSeek V4.1 Flash", "DeepSeek"],
    ["Custom API Key", "BYOK"],
    ["MysteryModel Pro", "MysteryMo"]
  ];
  for (const [full, expectShort] of cases) {
    const box = makeEl("div");
    const btn = makeEl("button", { "data-testid": "model-selector-trigger", "data-model-label": full });
    const lbl = makeEl("span", { "data-testid": "model-selector-trigger-label" });
    lbl.textContent = full;
    btn.appendChild(lbl);
    box.appendChild(btn);
    body.appendChild(box);
    api.syncState();
    const shortEl = btn.querySelector(".agy-model-trigger-short");
    assert.ok(shortEl, "short model pill span must exist");
    assert.strictEqual(shortEl.textContent, expectShort, "short label mismatch for " + full);
    assert.strictEqual(lbl.textContent, full, "upstream full label must remain intact");
    body.removeChild(box);
  }

  // 1b. Truncated model pill switches to icon-only mode (data-agy-model-trunc="1")
  {
    const box = makeEl("div");
    const btn = makeEl("button", { "data-testid": "model-selector-trigger", "data-model-label": "MysteryModel Long" });
    const lbl = makeEl("span", { "data-testid": "model-selector-trigger-label" });
    lbl.textContent = "MysteryModel Long";
    btn.appendChild(lbl);
    box.appendChild(btn);
    body.appendChild(box);
    api.syncState();
    const shortEl = btn.querySelector(".agy-model-trigger-short");
    assert.ok(shortEl, "short span created");
    shortEl.clientWidth = 60;
    shortEl.scrollWidth = 84;
    // Force re-measurement by clearing cached key
    btn.removeAttribute("data-agy-model-trunc-key");
    api.syncState();
    assert.strictEqual(btn.getAttribute("data-agy-model-trunc"), "1", "truncated label must set data-agy-model-trunc=1");

    // Now label fits cleanly -> trunc flag cleared
    const btn2 = makeEl("button", { "data-testid": "model-selector-trigger", "data-model-label": "Gemini Pro" });
    const lbl2 = makeEl("span", { "data-testid": "model-selector-trigger-label" });
    lbl2.textContent = "Gemini Pro";
    btn2.appendChild(lbl2);
    box.appendChild(btn2);
    api.syncState();
    const shortEl2 = btn2.querySelector(".agy-model-trigger-short");
    shortEl2.clientWidth = 68;
    shortEl2.scrollWidth = 44;
    btn2.removeAttribute("data-agy-model-trunc-key");
    api.syncState();
    assert.strictEqual(btn2.getAttribute("data-agy-model-trunc"), null, "fitting label must not set data-agy-model-trunc");

    // 1px subpixel rounding must not trigger icon-only truncation on DeepSeek
    const btn3 = makeEl("button", { "data-testid": "model-selector-trigger", "data-model-label": "DeepSeek V4.1 Flash" });
    const lbl3 = makeEl("span", { "data-testid": "model-selector-trigger-label" });
    lbl3.textContent = "DeepSeek V4.1 Flash";
    btn3.appendChild(lbl3);
    box.appendChild(btn3);
    api.syncState();
    const shortEl3 = btn3.querySelector(".agy-model-trigger-short");
    shortEl3.clientWidth = 60;
    shortEl3.scrollWidth = 61;
    btn3.removeAttribute("data-agy-model-trunc-key");
    api.syncState();
    assert.strictEqual(btn3.getAttribute("data-agy-model-trunc"), null, "1px subpixel rounding must not hide DeepSeek label");
    body.removeChild(box);
  }

  // 2. Composer action state isolation (Generating / Typing / Idle)
  const composerA = makeEl("div"); composerA.className = "surface-composer";
  const composerB = makeEl("div"); composerB.className = "surface-composer";
  const composerC = makeEl("div"); composerC.className = "surface-composer";
  body.appendChild(composerA);
  body.appendChild(composerB);
  body.appendChild(composerC);

  // A: Generating (cancel button present)
  const cancelA = makeEl("button", { "data-testid": "input-cancel-button" });
  composerA.appendChild(cancelA);

  // B: Typing with active send button
  const sendB = makeEl("button", { "data-testid": "send-button" });
  composerB.appendChild(sendB);

  // C: Idle with disabled send button
  const sendC = makeEl("button", { "data-testid": "send-button", disabled: "" });
  composerC.appendChild(sendC);

  api.syncState();
  assert.strictEqual(composerA.classList.contains("agy-gem-composer-generating"), true, "composerA generating");
  assert.strictEqual(composerA.classList.contains("agy-gem-composer-can-send"), false, "composerA not can-send");
  assert.strictEqual(composerB.classList.contains("agy-gem-composer-generating"), false, "composerB not generating");
  assert.strictEqual(composerB.classList.contains("agy-gem-composer-can-send"), true, "composerB can-send");
  assert.strictEqual(composerC.classList.contains("agy-gem-composer-generating"), false, "composerC not generating");
  assert.strictEqual(composerC.classList.contains("agy-gem-composer-can-send"), false, "composerC idle");

  // Transition A back to idle
  composerA.removeChild(cancelA);
  api.syncState();
  assert.strictEqual(composerA.classList.contains("agy-gem-composer-generating"), false, "composerA cleared generating");

  // 3. Header right-pill join state — single-pane upstream DOM ([data-main-content-header], no pane-title-bar testid)
  const shell = makeEl("div"); shell.className = "agy-shell";
  const mainHeader = makeEl("div", { "data-main-content-header": "true" });
  mainHeader._rect = { left: 0, right: 390, width: 390, top: 0, bottom: 56, height: 56 };
  const innerTitleWrapper = makeEl("div");
  innerTitleWrapper.className = "flex w-full min-w-0 select-none items-center justify-between overflow-hidden";
  const toolbar = makeEl("div", { "data-testid": "pane-titlebar-toolbar" });
  const fadeOverlay = makeEl("div", { "aria-hidden": "true" });
  fadeOverlay.className = "absolute pointer-events-none";
  toolbar.appendChild(fadeOverlay);
  const leftGrp = makeEl("div");
  leftGrp.className = "flex items-center gap-1";
  leftGrp._rect = { left: 310, right: 380, width: 70, top: 8, bottom: 48, height: 40 };
  const overflowBtn = makeEl("button", { "data-testid": "more-actions-overflow" });
  const overviewBtn = makeEl("button", { "data-testid": "toggle-overview-panel" });
  leftGrp.appendChild(overflowBtn);
  leftGrp.appendChild(overviewBtn);
  toolbar.appendChild(leftGrp);
  innerTitleWrapper.appendChild(toolbar);
  mainHeader.appendChild(innerTitleWrapper);

  const auxOuter = makeEl("div");
  auxOuter.className = "absolute right-0 z-50";
  const rightGrp = makeEl("div");
  rightGrp._rect = { left: 310, right: 380, width: 70, top: 12, bottom: 52, height: 40 };
  const auxBtn = makeEl("button", { "data-testid": "toggle-aux-sidebar" });
  rightGrp.appendChild(auxBtn);
  auxOuter.appendChild(rightGrp);

  shell.appendChild(mainHeader);
  shell.appendChild(auxOuter);
  body.appendChild(shell);

  api.syncState();
  assert.strictEqual(fadeOverlay.classList.contains("agy-gem-hdr-pill-left"), false, "aria-hidden fade overlay must never get pill class");
  assert.strictEqual(leftGrp.classList.contains("agy-gem-hdr-pill-left"), true, "single-pane left group joined");
  assert.strictEqual(toolbar.classList.contains("agy-gem-hdr-toolbar-joined"), true, "single-pane toolbar joined");
  assert.strictEqual(rightGrp.classList.contains("agy-gem-hdr-pill-right"), true, "single-pane right group joined");
  assert.strictEqual(toolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "80px", "single-pane toolbar recalculates aux join pad");
  assert.strictEqual(rightGrp.style.transform, "translateY(-4px)", "single-pane right group vertically aligned to left group center");

  // Fractional DPR pad uses floor so pill halves overlap instead of leaving a hairline seam
  rightGrp._rect = { left: 310.7, right: 380.7, width: 70, top: 12, bottom: 52, height: 40 };
  api.syncState();
  assert.strictEqual(toolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "79px", "fractional pad floors to avoid seam");
  rightGrp._rect = { left: 310, right: 380, width: 70, top: 12, bottom: 52, height: 40 };
  api.syncState();

  // Desktop width (> 600) clears inline pad variable and transform
  win.innerWidth = 1024;
  api.syncState();
  assert.strictEqual(toolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "", "desktop clears inline pad");
  assert.strictEqual(rightGrp.style.transform, "", "desktop clears transform");

  // Ambient Glass keeps Concept B joined header pills and Concept E title scroll enabled
  win.innerWidth = 390;
  const nav = makeEl("nav");
  const ol = makeEl("ol");
  const liProj = makeEl("li");
  const liTitle = makeEl("li");
  const segTitle = makeEl("span", { "data-testid": "breadcrumb-segment" });
  segTitle.clientWidth = 120;
  segTitle.scrollWidth = 260;
  segTitle.scrollLeft = 0;
  liTitle.appendChild(segTitle);
  ol.appendChild(liProj);
  ol.appendChild(liTitle);
  nav.appendChild(ol);
  mainHeader.appendChild(nav);
  const origQuerySelectorAll = doc.querySelectorAll;
  doc.querySelectorAll = (sel) => {
    if (sel.includes("nav ol > li:last-child [data-testid=\"breadcrumb-segment\"]")) {
      return [segTitle];
    }
    return origQuerySelectorAll(sel);
  };
  html.setAttribute("data-agy-ambient", "true");
  api.syncState();
  assert.strictEqual(leftGrp.classList.contains("agy-gem-hdr-pill-left"), true, "ambient glass keeps left pill joined");
  assert.strictEqual(toolbar.classList.contains("agy-gem-hdr-toolbar-joined"), true, "ambient glass keeps toolbar joined");
  assert.strictEqual(rightGrp.classList.contains("agy-gem-hdr-pill-right"), true, "ambient glass keeps right pill joined");
  assert.strictEqual(toolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "80px", "ambient glass computes aux join pad");
  assert.strictEqual(segTitle.getAttribute("data-agy-title-scroll"), "1", "ambient glass keeps overflowing conversation title scroll fade");
  doc.querySelectorAll = origQuerySelectorAll;
  mainHeader.removeChild(nav);
  html.removeAttribute("data-agy-ambient");

  // Empty toolbar (home screen) clears join classes
  toolbar.removeChild(leftGrp);
  api.syncState();
  assert.strictEqual(toolbar.classList.contains("agy-gem-hdr-toolbar-joined"), false, "empty toolbar clears joined");
  assert.strictEqual(rightGrp.classList.contains("agy-gem-hdr-pill-right"), false, "standalone right pill unjoined");
  body.removeChild(shell);

  // 3b. Multi-pane DOM ([data-testid="pane-title-bar"] without [data-main-content-header])
  win.innerWidth = 390;
  const multiShell = makeEl("div"); multiShell.className = "agy-shell";
  const paneBar = makeEl("div", { "data-testid": "pane-title-bar" });
  paneBar._rect = { left: 0, right: 390, width: 390, top: 0, bottom: 56, height: 56 };
  const multiToolbar = makeEl("div", { "data-testid": "pane-titlebar-toolbar" });
  const multiLeftGrp = makeEl("div");
  multiLeftGrp.className = "flex items-center gap-1";
  multiLeftGrp._rect = { left: 310, right: 380, width: 70, top: 8, bottom: 48, height: 40 };
  multiLeftGrp.appendChild(makeEl("button", { "data-testid": "more-actions-overflow" }));
  multiLeftGrp.appendChild(makeEl("button", { "data-testid": "toggle-overview-panel" }));
  multiToolbar.appendChild(multiLeftGrp);
  paneBar.appendChild(multiToolbar);
  const multiAuxOuter = makeEl("div");
  multiAuxOuter.className = "absolute right-0 z-50";
  const multiRightGrp = makeEl("div");
  multiRightGrp._rect = { left: 310, right: 380, width: 70, top: 12, bottom: 52, height: 40 };
  multiRightGrp.appendChild(makeEl("button", { "data-testid": "toggle-aux-sidebar" }));
  multiAuxOuter.appendChild(multiRightGrp);
  multiShell.appendChild(paneBar);
  multiShell.appendChild(multiAuxOuter);
  body.appendChild(multiShell);

  api.syncState();
  assert.strictEqual(multiLeftGrp.classList.contains("agy-gem-hdr-pill-left"), true, "multi-pane left group joined");
  assert.strictEqual(multiToolbar.classList.contains("agy-gem-hdr-toolbar-joined"), true, "multi-pane toolbar joined");
  assert.strictEqual(multiRightGrp.classList.contains("agy-gem-hdr-pill-right"), true, "multi-pane right group joined");
  assert.strictEqual(multiToolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "80px", "multi-pane toolbar recalculates aux join pad");
  assert.strictEqual(multiRightGrp.style.transform, "translateY(-4px)", "multi-pane right group vertically aligned");
  body.removeChild(multiShell);

  // 3c. Fallback DOM (toolbar under an untagged wrapper div, neither data-main-content-header nor pane-title-bar)
  const fallbackShell = makeEl("div"); fallbackShell.className = "agy-shell";
  const untaggedBar = makeEl("div");
  untaggedBar._rect = { left: 0, right: 390, width: 390, top: 0, bottom: 56, height: 56 };
  const fallbackToolbar = makeEl("div", { "data-testid": "pane-titlebar-toolbar" });
  const fallbackLeftGrp = makeEl("div");
  fallbackLeftGrp.className = "flex items-center gap-1";
  fallbackLeftGrp._rect = { left: 310, right: 380, width: 70, top: 8, bottom: 48, height: 40 };
  fallbackLeftGrp.appendChild(makeEl("button", { "data-testid": "more-actions-overflow" }));
  fallbackLeftGrp.appendChild(makeEl("button", { "data-testid": "toggle-overview-panel" }));
  fallbackToolbar.appendChild(fallbackLeftGrp);
  untaggedBar.appendChild(fallbackToolbar);
  const fallbackAuxOuter = makeEl("div");
  fallbackAuxOuter.className = "absolute right-0 z-50";
  const fallbackRightGrp = makeEl("div");
  fallbackRightGrp._rect = { left: 310, right: 380, width: 70, top: 12, bottom: 52, height: 40 };
  fallbackRightGrp.appendChild(makeEl("button", { "data-testid": "toggle-aux-sidebar" }));
  fallbackAuxOuter.appendChild(fallbackRightGrp);
  fallbackShell.appendChild(untaggedBar);
  fallbackShell.appendChild(fallbackAuxOuter);
  body.appendChild(fallbackShell);

  api.syncState();
  assert.strictEqual(fallbackLeftGrp.classList.contains("agy-gem-hdr-pill-left"), true, "fallback left group joined");
  assert.strictEqual(fallbackToolbar.classList.contains("agy-gem-hdr-toolbar-joined"), true, "fallback toolbar joined");
  assert.strictEqual(fallbackRightGrp.classList.contains("agy-gem-hdr-pill-right"), true, "fallback right group joined");
  assert.strictEqual(fallbackToolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "80px", "fallback toolbar recalculates aux join pad");
  assert.strictEqual(fallbackRightGrp.style.transform, "translateY(-4px)", "fallback right group vertically aligned");
  body.removeChild(fallbackShell);

  // 3d. Drawer transform resilience: left drawer open/slide must not inflate --agy-hdr-aux-join-pad,
  // right drawer slide must not collapse it, and zero-width auxOuter during transform must not overwrite it.
  const drawerShell = makeEl("div"); drawerShell.className = "agy-shell";
  const drawerHeader = makeEl("div", { "data-main-content-header": "true" });
  drawerHeader._rect = { left: 120, right: 510, width: 390, top: 0, bottom: 56, height: 56 };
  const drawerToolbar = makeEl("div", { "data-testid": "pane-titlebar-toolbar" });
  const drawerLeftGrp = makeEl("div");
  drawerLeftGrp.className = "flex items-center gap-1";
  drawerLeftGrp._rect = { left: 382, right: 458, width: 76, top: 8, bottom: 48, height: 40 };
  drawerLeftGrp.appendChild(makeEl("button", { "data-testid": "more-actions-overflow" }));
  drawerLeftGrp.appendChild(makeEl("button", { "data-testid": "toggle-overview-panel" }));
  drawerToolbar.appendChild(drawerLeftGrp);
  drawerHeader.appendChild(drawerToolbar);
  const drawerAuxOuter = makeEl("div");
  drawerAuxOuter.className = "absolute right-0 z-50";
  drawerAuxOuter._rect = { left: 338, right: 390, width: 52, top: 0, bottom: 56, height: 56 };
  const drawerRightGrp = makeEl("div");
  drawerRightGrp._rect = { left: 338, right: 380, width: 42, top: 10, bottom: 50, height: 40 };
  drawerRightGrp.appendChild(makeEl("button", { "data-testid": "toggle-aux-sidebar" }));
  drawerAuxOuter.appendChild(drawerRightGrp);
  drawerShell.appendChild(drawerHeader);
  drawerShell.appendChild(drawerAuxOuter);
  body.appendChild(drawerShell);

  body.classList.add("agy-gem-drawer-animating");
  api.syncState();
  assert.strictEqual(drawerToolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "52px", "left drawer mid-slide keeps exact 52px aux join pad");
  body.classList.remove("agy-gem-drawer-animating");
  body.classList.add("agy-gem-drawer-open");
  drawerHeader._rect = { left: 390, right: 780, width: 390, top: 0, bottom: 56, height: 56 };
  api.syncState();
  assert.strictEqual(drawerToolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "52px", "left drawer open keeps exact 52px aux join pad");
  body.classList.remove("agy-gem-drawer-open");

  body.classList.add("agy-gem-right-animating");
  drawerHeader._rect = { left: -200, right: 190, width: 390, top: 0, bottom: 56, height: 56 };
  api.syncState();
  assert.strictEqual(drawerToolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "52px", "right drawer mid-slide keeps exact 52px aux join pad");
  body.classList.remove("agy-gem-right-animating");

  drawerAuxOuter._rect = { left: 0, right: 0, width: 0, top: 0, bottom: 0, height: 0 };
  drawerHeader._rect = { left: 120, right: 510, width: 390, top: 0, bottom: 56, height: 56 };
  body.classList.add("agy-gem-drawer-animating");
  api.syncState();
  assert.strictEqual(drawerToolbar.style.getPropertyValue("--agy-hdr-aux-join-pad"), "52px", "zero-width auxOuter during drawer transform preserves existing 52px aux join pad");
  body.classList.remove("agy-gem-drawer-animating");
  body.removeChild(drawerShell);

  console.log("ALL_HEADER_COMPOSER_REDESIGN_TESTS_PASSED");
}

runTests().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "header_composer_redesign_harness.js")
	if writeErr := os.WriteFile(scriptPath, []byte(harness), 0o600); writeErr != nil {
		t.Fatalf("write harness: %v", writeErr)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("node runtime test failed: %v\noutput:\n%s", runErr, string(out))
	}
	if !strings.Contains(string(out), "ALL_HEADER_COMPOSER_REDESIGN_TESTS_PASSED") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}

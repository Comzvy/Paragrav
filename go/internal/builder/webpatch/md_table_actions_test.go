package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMarkdownTableActionsCSSContracts(t *testing.T) {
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
		`.md-table-host .md-table-action-btn,`,
		`width: 26px !important;`,
		`height: 26px !important;`,
		`min-width: 26px !important;`,
		`min-height: 26px !important;`,
		`[data-testid="conversation-view"] button[aria-label*="Copy"]:not(.md-table-action-btn),`,
		`[data-testid="conversation-view"] button[aria-label*="Salin"]:not(.md-table-action-btn),`,
		`[data-testid="conversation-view"] button[aria-label*="copy"]:not(.md-table-action-btn),`,
		`[data-testid="agent-response"] button[aria-label]:not(.md-table-action-btn) {`,
		`@media (hover: none), (pointer: coarse) {`,
		`.md-table-host[data-agy-table-active="1"] > .sticky > div {`,
	}
	for _, needle := range required {
		if !strings.Contains(src, needle) {
			t.Fatalf("surfaces.js missing required markdown table action CSS contract: %q", needle)
		}
	}
}

func TestMarkdownTableActionsScrollRevealInNode(t *testing.T) {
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
    contains(c) { return set.has(c); }
  };
}

function matchCompound(el, part) {
  part = part.trim();
  if (!part) return false;
  const tokens = part.match(/(?:^[a-zA-Z0-9_-]+|\.[a-zA-Z0-9_-]+|\[[^\]]+\])/g) || [];
  if (tokens.length === 0) return false;
  for (const tok of tokens) {
    if (tok.startsWith(".")) {
      if (!el.classList.contains(tok.slice(1))) return false;
    } else if (tok.startsWith("[")) {
      const m = tok.match(/^\[([^=\]]+)(?:="([^"]*)")?\]$/);
      if (!m) return false;
      const [, k, v] = m;
      if (v === undefined) {
        if (!el.hasAttribute(k)) return false;
      } else {
        if (el.getAttribute(k) !== v) return false;
      }
    } else {
      if (tok.toUpperCase() !== el.tagName) return false;
    }
  }
  return true;
}

function matchesSelector(el, selector) {
  return selector.split(",").some(sel => {
    const parts = sel.trim().split(/\s*>\s*/);
    if (parts.length > 2) return false;
    if (parts.length === 2) {
      const [parentSel, childSel] = parts;
      if (!matchCompound(el, childSel)) return false;
      if (!el.parentElement || !matchCompound(el.parentElement, parentSel)) return false;
      return true;
    }
    return matchCompound(el, parts[0]);
  });
}

function makeEl(tag, attrs = {}, classes = []) {
  const attrMap = new Map(Object.entries(attrs));
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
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
    matches(selector) { return matchesSelector(el, selector); },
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
  for (const c of classes) el.classList.add(c);
  return el;
}

async function runTests() {
  const docListeners = { capture: Object.create(null), bubble: Object.create(null) };
  const timers = new Map();
  let nextTimerId = 1;
  let now = 0;

  function fakeSetTimeout(fn, ms) {
    const id = nextTimerId++;
    timers.set(id, { fn, due: now + (ms || 0) });
    return id;
  }
  function fakeClearTimeout(id) {
    timers.delete(id);
  }
  function advanceTime(ms) {
    now += ms;
    while (true) {
      let earliestId = null;
      let earliest = null;
      for (const [id, entry] of timers.entries()) {
        if (entry.due <= now && (!earliest || entry.due < earliest.due)) {
          earliestId = id;
          earliest = entry;
        }
      }
      if (!earliest) break;
      timers.delete(earliestId);
      earliest.fn();
    }
  }

  const head = makeEl("head");
  const body = makeEl("body");
  const html = makeEl("html");
  html.appendChild(head);
  html.appendChild(body);

  const tableHost = makeEl("div", {}, ["md-table-host"]);
  const stickyWrap = makeEl("div", {}, ["sticky"]);
  const actionBar = makeEl("div");
  const menuBtn = makeEl("button", {
    "data-testid": "markdown-table-menu",
    "aria-expanded": "false"
  }, ["md-table-action-btn"]);
  const scrollWrap = makeEl("div", {}, ["md-table-scroll"]);

  actionBar.appendChild(menuBtn);
  stickyWrap.appendChild(actionBar);
  tableHost.appendChild(stickyWrap);
  tableHost.appendChild(scrollWrap);
  body.appendChild(tableHost);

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

  function dispatchEvent(type, target) {
    for (const fn of (docListeners.capture[type] || [])) fn({ target });
    for (const fn of (docListeners.bubble[type] || [])) fn({ target });
  }

  const win = {
    document: doc,
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    requestAnimationFrame() { return 0; },
    cancelAnimationFrame() {},
    __agDomScheduler: {
      subscribe() { return () => {}; },
      setMotionActive() {}
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    Promise,
    requestAnimationFrame: win.requestAnimationFrame,
    cancelAnimationFrame: win.cancelAnimationFrame,
    console
  };
  vm.createContext(sandbox);
  vm.runInContext(BUNDLE_SRC, sandbox);

  // 1. Initial idle state: inactive
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), null, "table actions start hidden when idle");

  // 2. Horizontal scroll reveals buttons
  dispatchEvent("scroll", scrollWrap);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), "1", "scrolling .md-table-scroll reveals table action buttons");

  // 3. Idle timeout hides buttons when menu is closed
  advanceTime(2100);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), null, "table actions auto-hide after idle timeout");

  // 4. Touch swipe inside table host reveals buttons
  dispatchEvent("touchmove", scrollWrap);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), "1", "touchmove inside .md-table-host reveals table action buttons");
  advanceTime(2100);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), null, "table actions hide again after touch idle timeout");

  // 5. Clicking inside sticky action area reveals buttons
  dispatchEvent("click", menuBtn);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), "1", "clicking action button reveals table action bar");

  // 6. Open menu keeps buttons visible across idle timeout until menu closes
  menuBtn.setAttribute("aria-expanded", "true");
  advanceTime(2100);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), "1", "open menu prevents auto-hide");
  advanceTime(2100);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), "1", "still visible while menu stays open");

  // 7. Closing menu lets next idle timeout hide buttons
  menuBtn.setAttribute("aria-expanded", "false");
  advanceTime(2100);
  assert.strictEqual(tableHost.getAttribute("data-agy-table-active"), null, "closing menu allows auto-hide after idle timeout");

  console.log("ALL_MD_TABLE_ACTIONS_TESTS_PASSED");
}

runTests().catch(err => {
  console.error(err);
  process.exit(1);
});
`

	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "md_table_actions_harness.js")
	if writeErr := os.WriteFile(scriptPath, []byte(harness), 0o600); writeErr != nil {
		t.Fatalf("write harness: %v", writeErr)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("node runtime test failed: %v\noutput:\n%s", runErr, string(out))
	}
	if !strings.Contains(string(out), "ALL_MD_TABLE_ACTIONS_TESTS_PASSED") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}

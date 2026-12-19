package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachmentThumbnailUpstreamDOMContracts(t *testing.T) {
	mainJS := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	content := string(raw)

	anchors := []struct {
		name   string
		substr string
	}{
		{"user_message_media_scroll", `dataTestId:"user-message-media-scroll"`},
		{"user_message_image_button", `overflow-hidden rounded-xl border border-gray-500/25`},
		{"user_message_image_img", `className:"h-16 w-16 object-cover","data-testid":v?"user-message-video-preview":void 0`},
		{"user_message_fallback_button", `flex shrink-0 h-16 w-16 cursor-pointer items-center justify-center rounded-xl`},
		{"user_message_document_chip", `"data-testid":"user-message-document-chip"`},
		{"input_attachment_root", `"data-testid":"input-attachment"`},
		{"input_attachment_open", `"data-testid":"input-attachment-open"`},
		{"input_attachment_remove", `"data-testid":"input-attachment-remove"`},
		{"input_attachment_img", `className:"h-8 w-8 object-cover cursor-pointer rounded-md"`},
		{"chat_composer_attachment_root", `"data-testid":"chat-composer-attachment"`},
		{"chat_composer_attachment_preview", `"data-testid":"chat-composer-attachment-preview"`},
		{"chat_composer_attachment_retry", `"data-testid":"chat-composer-attachment-retry"`},
		{"chat_composer_attachment_remove", `"data-testid":"chat-composer-attachment-remove"`},
		{"chat_composer_attachment_img_wrap", `className:"relative block h-8 w-8 overflow-hidden rounded-md"`},
	}

	for _, a := range anchors {
		if !strings.Contains(content, a.substr) {
			t.Errorf("upstream DOM contract %s changed in web/main.js (missing %q)", a.name, a.substr)
		}
	}
}

func TestAttachmentThumbnailShapeCssInvariantsAndCascade(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	// Verify zero `:has(` across all gemini_ui source fragments.
	geminiDir := filepath.Join(repoRoot, "web", "src", "patches", "gemini_ui")
	entries, err := os.ReadDir(geminiDir)
	if err != nil {
		t.Fatalf("failed to read %s: %v", geminiDir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".js") {
			continue
		}
		p := filepath.Join(geminiDir, entry.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("failed to read %s: %v", p, err)
		}
		if strings.Contains(string(b), ":has(") {
			t.Errorf("forbidden :has( selector found in %s", p)
		}
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const fragments = [
  'web/src/patches/gemini_ui/config.js',
  'web/src/patches/gemini_ui/tokens.js',
  'web/src/patches/gemini_ui/surfaces.js',
  'web/src/patches/gemini_ui/composer.js',
  'web/src/patches/gemini_ui/drawer.js',
  'web/src/patches/gemini_ui/sheets.js',
  'web/src/patches/gemini_ui/dom-hooks.js',
  'web/src/patches/gemini_ui/public-api.js',
];

const bundleSrc = '(function() {\n' +
  fragments.map(f => fs.readFileSync(path.join(root, f), 'utf8')).join('\n') +
  '\n})();\n';

const stylesById = new Map();
function makeEl(tag) {
  const attrs = new Map();
  return {
    tagName: tag.toUpperCase(),
    id: '',
    textContent: '',
    parentNode: null,
    children: [],
    classList: { contains: () => false, add: () => {}, remove: () => {} },
    style: { getPropertyValue: () => '', setProperty: () => {}, colorScheme: '' },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    appendChild(child) {
      child.parentNode = this;
      this.children.push(child);
      if (child.id) stylesById.set(child.id, child);
      return child;
    },
    querySelector: () => null,
    querySelectorAll: () => [],
  };
}

const head = makeEl('head');
const body = makeEl('body');
const documentElement = makeEl('html');
const doc = {
  head,
  body,
  documentElement,
  createElement: makeEl,
  getElementById: (id) => stylesById.get(id) || null,
  addEventListener: () => {},
  querySelector: () => null,
  querySelectorAll: () => [],
};
const win = {
  document: doc,
  addEventListener: () => {},
  removeEventListener: () => {},
  matchMedia: () => ({ matches: false, addEventListener: () => {} }),
};

vm.runInNewContext(bundleSrc, {
  window: win,
  document: doc,
  console,
  setTimeout: () => 0,
  clearTimeout: () => {},
  requestAnimationFrame: () => 0,
  cancelAnimationFrame: () => {},
  MutationObserver: function() { this.observe = () => {}; this.disconnect = () => {}; },
});

const expectedIds = [
  'agy-gemini-tokens',
  'agy-gemini-surfaces',
  'agy-gemini-composer',
  'agy-gemini-drawer',
  'agy-gemini-sheets',
];
for (const id of expectedIds) {
  const el = stylesById.get(id);
  assert(el && el.textContent.length > 0, 'missing style tag ' + id);
  assert(!el.textContent.includes(':has('), 'forbidden :has( in ' + id);
  let depth = 0;
  for (const ch of el.textContent) {
    if (ch === '{') depth++;
    else if (ch === '}') depth--;
    assert(depth >= 0, 'unbalanced closing brace in ' + id);
  }
  assert.strictEqual(depth, 0, 'unbalanced braces in ' + id);
}

const tokensCss = stylesById.get('agy-gemini-tokens').textContent;
const surfacesCss = stylesById.get('agy-gemini-surfaces').textContent;
const composerCss = stylesById.get('agy-gemini-composer').textContent;

// 1. Global tokens remain intact so modals/sheets/cards are unaffected.
assert(tokensCss.includes('--radius-xl: 28px;'), 'global --radius-xl must stay intact for sheets/cards');
assert(tokensCss.includes('--radius-md: 14px;'), 'global --radius-md must stay intact');

// Parse CSS rules (strip comments) to inspect exact declarations per selector.
function parseRules(css) {
  const clean = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const rules = [];
  let i = 0;
  function scan(str) {
    let pos = 0;
    while (pos < str.length) {
      const open = str.indexOf('{', pos);
      if (open === -1) break;
      const prelude = str.slice(pos, open).trim();
      let depth = 1;
      let j = open + 1;
      while (j < str.length && depth > 0) {
        if (str[j] === '{') depth++;
        else if (str[j] === '}') depth--;
        j++;
      }
      const bodyStr = str.slice(open + 1, j - 1).trim();
      pos = j;
      if (prelude.startsWith('@media') || prelude.startsWith('@supports')) {
        scan(bodyStr);
      } else if (!prelude.startsWith('@keyframes')) {
        const decls = {};
        for (const rawDecl of bodyStr.split(';')) {
          const colon = rawDecl.indexOf(':');
          if (colon === -1) continue;
          const prop = rawDecl.slice(0, colon).trim().toLowerCase();
          const val = rawDecl.slice(colon + 1).trim();
          if (prop) decls[prop] = val;
        }
        const selectors = prelude.split(',').map(s => s.trim()).filter(Boolean);
        rules.push({ selectors, decls });
      }
    }
  }
  scan(clean);
  return rules;
}

const surfaceRules = parseRules(surfacesCss);
const composerRules = parseRules(composerCss);

function findDecls(rules, exactSelector) {
  const merged = {};
  for (const r of rules) {
    if (r.selectors.includes(exactSelector)) {
      Object.assign(merged, r.decls);
    }
  }
  return merged;
}

// 2. User message media scroll container overrides local radius tokens to 12px.
const scrollDecls = findDecls(surfaceRules, '[data-testid="user-message-media-scroll"]');
assert.strictEqual(scrollDecls['--radius-xl'], '12px', 'user-message-media-scroll must scope --radius-xl to 12px');
assert.strictEqual(scrollDecls['--radius-md'], '12px', 'user-message-media-scroll must scope --radius-md to 12px');

// 3. User message image/video/fallback thumbnail buttons get 12px rounded-square corners + overflow hidden.
for (const sel of [
  '[data-testid="user-message-media-scroll"] button.rounded-xl',
  '[data-testid="user-message-media-scroll"] button[data-tooltip-id*="-img-"]',
]) {
  const d = findDecls(surfaceRules, sel);
  assert.strictEqual(d['border-radius'], '12px !important', sel + ' must have 12px !important border-radius');
  assert.strictEqual(d['overflow'], 'hidden !important', sel + ' must clip inner image via overflow: hidden');
}

// 4. Sibling MP4/document chips match 12px rounded corners.
for (const sel of [
  '[data-testid="user-message-media-scroll"] [data-testid="user-message-document-chip"]',
  '[data-testid="user-message-media-scroll"] .rounded-md',
]) {
  const d = findDecls(surfaceRules, sel);
  assert.strictEqual(d['border-radius'], '12px !important', sel + ' must match 12px !important corners');
}

// 5. Inner <img> elements clip concentrically (11px inside 1px border) with object-fit: cover.
for (const sel of [
  '[data-testid="user-message-media-scroll"] button.rounded-xl > img',
  '[data-testid="user-message-media-scroll"] button[data-tooltip-id*="-img-"] > img',
  '[data-testid="user-message-media-scroll"] img[data-testid="user-message-video-preview"]',
]) {
  const d = findDecls(surfaceRules, sel);
  assert.strictEqual(d['display'], 'block', sel + ' must be display: block');
  assert.strictEqual(d['border-radius'], '11px !important', sel + ' must clip concentrically at 11px');
  assert.strictEqual(d['object-fit'], 'cover', sel + ' must preserve object-fit: cover');
}

// 6. Composer pending attachments (both Ade input-attachment and DQb chat-composer-attachment):
//    outer container is 8px rounded square WITHOUT overflow: hidden (so floating X remove button stays unclipped).
for (const sel of [
  '[data-testid="input-attachment"]',
  '[data-testid="chat-composer-attachment"]',
]) {
  const d = findDecls(composerRules, sel);
  assert.strictEqual(d['--radius-md'], '8px', sel + ' must scope --radius-md to 8px');
  assert.strictEqual(d['border-radius'], '8px !important', sel + ' must have 8px !important border-radius');
  assert.strictEqual(d['overflow'], undefined, sel + ' must NOT set overflow: hidden (would clip floating remove button)');
}

// 7. Composer inner thumbnail buttons/spans & images get 7px concentric rounded squares + clipping.
for (const sel of [
  '[data-testid="input-attachment-open"]',
  '[data-testid="chat-composer-attachment-preview"]',
  '[data-testid="chat-composer-attachment-retry"]',
  '[data-testid="chat-composer-attachment"] > span.rounded-md',
  '[data-testid="chat-composer-attachment"] span.h-8.w-8.rounded-md',
]) {
  const d = findDecls(composerRules, sel);
  assert.strictEqual(d['border-radius'], '7px !important', sel + ' must have 7px !important inner radius');
  assert.strictEqual(d['overflow'], 'hidden', sel + ' must clip inner image');
}
for (const sel of [
  '[data-testid="input-attachment"] img',
  '[data-testid="chat-composer-attachment"] img',
]) {
  const d = findDecls(composerRules, sel);
  assert.strictEqual(d['display'], 'block', sel + ' must be display: block');
  assert.strictEqual(d['border-radius'], '7px !important', sel + ' must clip concentrically at 7px');
  assert.strictEqual(d['object-fit'], 'cover', sel + ' must preserve object-fit: cover');
}

// 8. Circular controls must NEVER be matched or flattened by attachment-shape rules.
const allSelectors = [...surfaceRules, ...composerRules].flatMap(r => r.selectors);
assert(!allSelectors.some(s => s.includes('input-attachment-remove') || s.includes('chat-composer-attachment-remove')),
  'attachment remove X buttons must keep circular rounded-full');
assert(findDecls(composerRules, 'button[data-testid="send-button"]')['border-radius'] === '50% !important',
  'send button must remain circular');
assert(findDecls(composerRules, '[data-testid="add-context-button"]')['border-radius'] === '50% !important',
  'add-context button must remain circular');
assert(findDecls(surfaceRules, '[data-testid="mobile-back-stack-avatar"]')['border-radius'] === '9999px',
  'avatars must remain circular');

// 9. Theme-agnostic coverage: attachment rules are NOT gated on html.light / html.dark / data-agy-custom-theme
//    so they apply identically across Light, Dark, Ambient, and Custom themes.
for (const sel of [
  '[data-testid="user-message-media-scroll"] button.rounded-xl',
  '[data-testid="input-attachment"]',
  '[data-testid="chat-composer-attachment"]',
]) {
  assert(!sel.includes('html.dark') && !sel.includes('html.light') && !sel.includes('custom-theme'),
    sel + ' must be theme-agnostic');
}

console.log('ALL_ATTACHMENT_SHAPE_TESTS_PASSED');
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node attachment shape verification failed: %v\nOutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_ATTACHMENT_SHAPE_TESTS_PASSED") {
		t.Fatalf("expected ALL_ATTACHMENT_SHAPE_TESTS_PASSED, got:\n%s", string(out))
	}
}

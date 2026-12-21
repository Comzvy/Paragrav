package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAmbientGlassSeamlessTopbarAndWrappers(t *testing.T) {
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
const configSrc = fs.readFileSync(path.join(root, 'web/src/patches/ambient_theme/config.js'), 'utf8');
const stylesSrc = fs.readFileSync(path.join(root, 'web/src/patches/ambient_theme/styles.js'), 'utf8');
const settingsUiSrc = fs.readFileSync(path.join(root, 'web/src/patches/ambient_theme/settings-ui.js'), 'utf8');

const ctx = {};
vm.runInNewContext(configSrc + '\n' + stylesSrc, ctx);
const css = ctx.getAmbientThemeCss();

assert.strictEqual(css.indexOf(':has('), -1, 'ambient_theme/styles.js must contain zero :has() selectors');
{
  let depth = 0;
  for (let i = 0; i < css.length; i++) {
    if (css[i] === '{') depth++;
    else if (css[i] === '}') depth--;
    assert.ok(depth >= 0, 'ambient_theme/styles.js negative CSS brace depth at ' + i);
  }
  assert.strictEqual(depth, 0, 'ambient_theme/styles.js CSS braces must be balanced');
}

// Base canvas gradient top stop MUST match Android status bar & sticky scrims (#03050C Night / #F6F8FC Light)
// so [data-main-content-header] never renders a darker pitch-black #010205 "belang" stripe below the status bar.
assert.strictEqual(css.indexOf('#010205'), -1, 'ambient_theme/styles.js must NOT use darker #010205 top stop (causes status-bar belang)');
assert.strictEqual(css.indexOf('#FAFBFD'), -1, 'ambient_theme/styles.js must NOT use brighter #FAFBFD top stop (causes light status-bar belang)');
assert.strictEqual(settingsUiSrc.indexOf('#010205'), -1, 'settings-ui.js preview gradient must match #03050C top stop');
assert.strictEqual(settingsUiSrc.indexOf('#FAFBFD'), -1, 'settings-ui.js preview gradient must match #F6F8FC top stop');

assert.ok(
  css.includes('--agy-amb-base-grad: linear-gradient(148deg, #03050C 0%, #03050C 48%, #050814 100%);'),
  'Night --agy-amb-base-grad must start at exact #03050C'
);
assert.ok(
  css.includes('--agy-amb-base-grad: linear-gradient(148deg, #F6F8FC 0%, #F6F8FC 48%, #EEF2F9 100%);'),
  'Light --agy-amb-base-grad must start at exact #F6F8FC'
);

// Nested full-height route/pane bg-background containers inside [data-main-content-body] / [data-side-panel-body]
// must be transparent so no route paints an opaque #03050C slab below the 40px top header.
for (const reqSel of [
  'html[data-agy-ambient="true"] body .agy-inset-shell',
  'html[data-agy-ambient="true"] [data-main-content-body] > div.flex-1.min-h-0 > div.bg-background:not(.sticky)',
  'html[data-agy-ambient="true"] [data-side-panel-body] > div.flex-1.min-h-0 > div.bg-background:not(.sticky)',
  'html[data-agy-ambient="true"] div.w-full.h-full.flex.flex-col.items-center.bg-background[data-media-drop-scope]',
  'html[data-agy-ambient="true"] div.h-full.w-full.overflow-hidden.bg-background:not(.text-foreground)',
  'html[data-agy-ambient="true"] [data-main-content-header] div.w-full.h-full.flex.justify-between.items-center.bg-background'
]) {
  assert.ok(css.includes(reqSel), 'missing transparent structural wrapper selector: ' + reqSel);
}

// Settings screen root & header wrappers must remain solid base background (no ambient radial color bleed in Settings).
for (const forbiddenSettingsSel of [
  'html[data-agy-ambient="true"] div.h-full.w-full.bg-background.text-foreground',
  'html[data-agy-ambient="true"] .settings-modal-container div.h-12.w-full.bg-background'
]) {
  assert.strictEqual(css.indexOf(forbiddenSettingsSel), -1, 'Settings menu wrapper must NOT be forced transparent over ambient glow: ' + forbiddenSettingsSel);
}

// Parse CSS rules (preserving @media context) and evaluate real selector matching against
// the Settings DBd root wrapper and portrait Base UI portal modal-backdrop DOM.
function splitTopLevelCommas(str) {
  const out = [];
  let cur = '';
  let paren = 0;
  let bracket = 0;
  let quote = '';
  for (let i = 0; i < str.length; i++) {
    const ch = str[i];
    if (quote) {
      cur += ch;
      if (ch === '\\' && i + 1 < str.length) { cur += str[++i]; continue; }
      if (ch === quote) quote = '';
      continue;
    }
    if (ch === '"' || ch === "'") { quote = ch; cur += ch; continue; }
    if (ch === '(') paren++;
    else if (ch === ')') paren--;
    else if (ch === '[') bracket++;
    else if (ch === ']') bracket--;
    else if (ch === ',' && paren === 0 && bracket === 0) {
      const t = cur.trim();
      if (t) out.push(t);
      cur = '';
      continue;
    }
    cur += ch;
  }
  const t = cur.trim();
  if (t) out.push(t);
  return out;
}

function parseCssRules(src, mediaCtx) {
  const clean = src.replace(/\/\*[\s\S]*?\*\//g, '');
  const rules = [];
  let i = 0;
  while (i < clean.length) {
    while (i < clean.length && /\s/.test(clean[i])) i++;
    if (i >= clean.length) break;
    const start = i;
    let quote = '';
    while (i < clean.length) {
      const ch = clean[i];
      if (quote) {
        if (ch === '\\' && i + 1 < clean.length) { i += 2; continue; }
        if (ch === quote) quote = '';
        i++;
        continue;
      }
      if (ch === '"' || ch === "'") { quote = ch; i++; continue; }
      if (ch === '{') break;
      i++;
    }
    if (i >= clean.length) break;
    const prelude = clean.slice(start, i).trim();
    i++; // skip '{'
    const bodyStart = i;
    let depth = 1;
    quote = '';
    while (i < clean.length && depth > 0) {
      const ch = clean[i];
      if (quote) {
        if (ch === '\\' && i + 1 < clean.length) { i += 2; continue; }
        if (ch === quote) quote = '';
        i++;
        continue;
      }
      if (ch === '"' || ch === "'") { quote = ch; i++; continue; }
      if (ch === '{') depth++;
      else if (ch === '}') depth--;
      i++;
    }
    const body = clean.slice(bodyStart, i - 1);
    if (prelude.startsWith('@media')) {
      rules.push(...parseCssRules(body, prelude.replace(/\s+/g, ' ')));
    } else if (prelude.startsWith('@keyframes')) {
      // skip keyframes
    } else {
      rules.push({
        media: mediaCtx || null,
        selectors: splitTopLevelCommas(prelude).map(s => s.replace(/\s+/g, ' ').trim()),
        body: body.trim()
      });
    }
  }
  return rules;
}

function makeDomNode(tag, attrs, parent) {
  const classSet = new Set(String((attrs && attrs.class) || '').split(/\s+/).filter(Boolean));
  const attrMap = Object.assign({}, attrs || {});
  delete attrMap.class;
  const node = {
    tagName: String(tag).toLowerCase(),
    id: attrMap.id || '',
    classes: classSet,
    attrs: attrMap,
    parentElement: parent || null,
    children: []
  };
  if (parent) parent.children.push(node);
  return node;
}

function tokenizeComplexSelector(sel) {
  const tokens = [];
  let cur = '';
  let paren = 0;
  let bracket = 0;
  let quote = '';
  for (let i = 0; i < sel.length; i++) {
    const ch = sel[i];
    if (quote) {
      cur += ch;
      if (ch === '\\' && i + 1 < sel.length) { cur += sel[++i]; continue; }
      if (ch === quote) quote = '';
      continue;
    }
    if (ch === '"' || ch === "'") { quote = ch; cur += ch; continue; }
    if (ch === '(') { paren++; cur += ch; continue; }
    if (ch === ')') { paren--; cur += ch; continue; }
    if (ch === '[') { bracket++; cur += ch; continue; }
    if (ch === ']') { bracket--; cur += ch; continue; }
    if (paren === 0 && bracket === 0) {
      if (ch === '>' || ch === '+' || ch === '~') {
        if (cur.trim()) tokens.push({ type: 'compound', value: cur.trim() });
        cur = '';
        if (tokens.length && tokens[tokens.length - 1].type === 'comb' && tokens[tokens.length - 1].value === ' ') {
          tokens.pop();
        }
        tokens.push({ type: 'comb', value: ch });
        continue;
      }
      if (/\s/.test(ch)) {
        if (cur.trim()) {
          tokens.push({ type: 'compound', value: cur.trim() });
          cur = '';
          tokens.push({ type: 'comb', value: ' ' });
        }
        continue;
      }
    }
    cur += ch;
  }
  if (cur.trim()) tokens.push({ type: 'compound', value: cur.trim() });
  while (tokens.length && tokens[tokens.length - 1].type === 'comb') tokens.pop();
  return tokens;
}

function matchesCompound(node, compound, strict) {
  if (!node) return false;
  let i = 0;
  while (i < compound.length) {
    const ch = compound[i];
    if (ch === '*') {
      i++;
    } else if (ch === '#') {
      i++;
      const start = i;
      while (i < compound.length && /[A-Za-z0-9_-]/.test(compound[i])) i++;
      if (node.id !== compound.slice(start, i)) return false;
    } else if (ch === '.') {
      i++;
      let cls = '';
      while (i < compound.length) {
        if (compound[i] === '\\' && i + 1 < compound.length) { cls += compound[i + 1]; i += 2; continue; }
        if (/[A-Za-z0-9_-]/.test(compound[i])) { cls += compound[i++]; continue; }
        break;
      }
      if (!node.classes.has(cls)) return false;
    } else if (ch === '[') {
      i++;
      const start = i;
      let quote = '';
      while (i < compound.length) {
        const c = compound[i];
        if (quote) {
          if (c === '\\' && i + 1 < compound.length) { i += 2; continue; }
          if (c === quote) quote = '';
          i++;
          continue;
        }
        if (c === '"' || c === "'") { quote = c; i++; continue; }
        if (c === ']') break;
        i++;
      }
      const expr = compound.slice(start, i).trim();
      i++; // skip ']'
      const m = expr.match(/^([A-Za-z0-9_-]+)(?:\s*([*^$|~]?=)\s*(?:"([^"]*)"|'([^']*)'|([^\s]+)))?$/);
      assert.ok(m, 'unparseable attribute selector: [' + expr + ']');
      const attrName = m[1];
      const op = m[2];
      const expected = m[3] !== undefined ? m[3] : (m[4] !== undefined ? m[4] : m[5]);
      const has = Object.prototype.hasOwnProperty.call(node.attrs, attrName);
      if (!has) return false;
      if (op) {
        const actual = String(node.attrs[attrName]);
        if (op === '=' && actual !== expected) return false;
        if (op === '*=' && !actual.includes(expected)) return false;
        if (op === '^=' && !actual.startsWith(expected)) return false;
        if (op === '$=' && !actual.endsWith(expected)) return false;
      }
    } else if (ch === ':') {
      if (compound[i + 1] === ':') {
        // Pseudo-element (::before / ::after) does not match the element itself
        return false;
      }
      i++;
      const start = i;
      while (i < compound.length && /[A-Za-z0-9_-]/.test(compound[i])) i++;
      const pseudo = compound.slice(start, i);
      if (pseudo === 'not' && compound[i] === '(') {
        i++;
        const argStart = i;
        let depth = 1;
        while (i < compound.length && depth > 0) {
          if (compound[i] === '(') depth++;
          else if (compound[i] === ')') depth--;
          i++;
        }
        const arg = compound.slice(argStart, i - 1).trim();
        for (const sub of splitTopLevelCommas(arg)) {
          if (matchesCompound(node, sub, strict)) return false;
        }
      } else if (pseudo === 'nth-child' && compound[i] === '(') {
        i++;
        const argStart = i;
        let depth = 1;
        while (i < compound.length && depth > 0) {
          if (compound[i] === '(') depth++;
          else if (compound[i] === ')') depth--;
          i++;
        }
        const idx = parseInt(compound.slice(argStart, i - 1).trim(), 10);
        const parent = node.parentElement;
        if (!parent || Number.isNaN(idx) || parent.children.indexOf(node) + 1 !== idx) return false;
      } else if (pseudo === 'first-child') {
        const parent = node.parentElement;
        if (!parent || parent.children.indexOf(node) !== 0) return false;
      } else if (strict) {
        assert.fail('unexpected pseudo-class in strict selector check: :' + pseudo + ' in ' + compound);
      } else {
        if (compound[i] === '(') {
          i++;
          let depth = 1;
          while (i < compound.length && depth > 0) {
            if (compound[i] === '(') depth++;
            else if (compound[i] === ')') depth--;
            i++;
          }
        }
        return false;
      }
    } else if (/[A-Za-z]/.test(ch)) {
      const start = i;
      while (i < compound.length && /[A-Za-z0-9_-]/.test(compound[i])) i++;
      const tag = compound.slice(start, i).toLowerCase();
      if (node.tagName !== tag) return false;
    } else {
      assert.fail('unparseable CSS selector token "' + ch + '" in compound: ' + compound);
    }
  }
  return true;
}

function matchesSelector(node, sel, strict) {
  const tokens = tokenizeComplexSelector(sel);
  assert.ok(tokens.length > 0, 'empty CSS selector');
  function matchFrom(curNode, tokIdx) {
    if (!curNode) return false;
    if (!matchesCompound(curNode, tokens[tokIdx].value, strict)) return false;
    if (tokIdx === 0) return true;
    const comb = tokens[tokIdx - 1].value;
    const prevIdx = tokIdx - 2;
    if (comb === '>') {
      return matchFrom(curNode.parentElement, prevIdx);
    }
    if (comb === ' ') {
      let anc = curNode.parentElement;
      while (anc) {
        if (matchFrom(anc, prevIdx)) return true;
        anc = anc.parentElement;
      }
      return false;
    }
    if (comb === '+') {
      const p = curNode.parentElement;
      if (!p) return false;
      const idx = p.children.indexOf(curNode);
      return idx > 0 ? matchFrom(p.children[idx - 1], prevIdx) : false;
    }
    if (comb === '~') {
      const p = curNode.parentElement;
      if (!p) return false;
      const idx = p.children.indexOf(curNode);
      for (let k = idx - 1; k >= 0; k--) {
        if (matchFrom(p.children[k], prevIdx)) return true;
      }
      return false;
    }
    assert.fail('unsupported combinator: ' + comb);
  }
  return matchFrom(node, tokens.length - 1);
}

const parsedRules = parseCssRules(css, null);

// Locate the transparent structural wrappers rule (L523-592 in ambient_theme/styles.js)
const transparentWrapperRules = parsedRules.filter(
  r => r.media === null && r.selectors.includes('html[data-agy-ambient="true"] #root')
);
assert.strictEqual(transparentWrapperRules.length, 1, 'expected exactly 1 top-level transparent-wrappers rule anchored on #root');
const transparentWrapperRule = transparentWrapperRules[0];
assert.ok(
  transparentWrapperRule.body.includes('background-color: transparent !important'),
  'transparent-wrappers rule must set background-color: transparent !important'
);
assert.ok(
  transparentWrapperRule.selectors.includes('html[data-agy-ambient="true"] div.h-full.w-full.overflow-hidden.bg-background:not(.text-foreground)'),
  'transparent-wrappers rule must scope div.h-full.w-full.overflow-hidden.bg-background with :not(.text-foreground)'
);

// Build real Settings DBd DOM tree (web/main.js FBd -> DBd) + non-Settings standalone xYd wrapper
const docHtml = makeDomNode('html', { 'data-agy-ambient': 'true', 'data-agy-ambient-mode': 'light', class: 'light' }, null);
const docBody = makeDomNode('body', { 'data-agy-theme': 'light', 'data-agy-ambient': 'true', class: 'theme-light agy-gem-settings-modal-open' }, docHtml);
const rootEl = makeDomNode('div', { id: 'root' }, docBody);
const standaloneXyd = makeDomNode('div', { class: 'h-full w-full overflow-hidden bg-background' }, rootEl);
const rootPortal = makeDomNode('div', { id: ':r1:', 'data-base-ui-portal': '' }, rootEl);
const rootPortalBackdrop = makeDomNode('div', { 'data-modal-shell': '', 'data-testid': 'modal-backdrop', class: 'fixed inset-0 bg-black/30' }, rootPortal);
const nestedPortal = makeDomNode('div', { id: ':r2:', 'data-base-ui-portal': '' }, rootPortal);
const nestedPortalBackdrop = makeDomNode('div', { 'data-modal-shell': '', 'data-testid': 'modal-backdrop', class: 'fixed inset-0 bg-black/30' }, nestedPortal);
const settingsBackdropWrap = makeDomNode('div', { class: 'fixed inset-0 flex items-center justify-center settings-modal-backdrop p-0' }, rootPortal);
const settingsModalContainer = makeDomNode('div', { role: 'dialog', class: 'agy-dialog bg-background settings-modal-container' }, settingsBackdropWrap);
const settingsFlexInner = makeDomNode('div', { class: 'flex-1 overflow-hidden min-h-0' }, settingsModalContainer);
const settingsDbd = makeDomNode('div', { class: 'h-full w-full bg-background text-foreground overflow-hidden' }, settingsFlexInner);

const bodyPortal = makeDomNode('div', { id: ':r3:', 'data-base-ui-portal': '' }, docBody);
const bodyPortalBackdrop = makeDomNode('div', { 'data-modal-shell': '', 'data-testid': 'modal-backdrop', class: 'fixed inset-0 bg-black/30' }, bodyPortal);

// Self-check matcher non-vacuity: unscoped selector WOULD match DBd, scoped selector matches standalone xYd only
assert.strictEqual(
  matchesSelector(settingsDbd, 'html[data-agy-ambient="true"] div.h-full.w-full.overflow-hidden.bg-background', true),
  true,
  'sanity check: unscoped overflow-hidden.bg-background matches Settings DBd'
);
assert.strictEqual(
  matchesSelector(settingsDbd, 'html[data-agy-ambient="true"] div.h-full.w-full.overflow-hidden.bg-background:not(.text-foreground)', true),
  false,
  'scoped selector must NOT match Settings DBd'
);
assert.strictEqual(
  matchesSelector(standaloneXyd, 'html[data-agy-ambient="true"] div.h-full.w-full.overflow-hidden.bg-background:not(.text-foreground)', true),
  true,
  'scoped selector MUST still match non-Settings standalone wrapper without .text-foreground'
);

// Check EVERY selector in the transparent-wrappers rule (strict mode: zero unparseable selectors allowed)
// and verify NO transparent-background rule anywhere in styles.js matches Settings DBd in either Light or Night mode.
for (const mode of ['light', 'night']) {
  if (mode === 'light') {
    docHtml.attrs['data-agy-ambient-mode'] = 'light';
    docHtml.classes = new Set(['light']);
    docBody.attrs['data-agy-theme'] = 'light';
    docBody.classes = new Set(['theme-light', 'agy-gem-settings-modal-open']);
  } else {
    delete docHtml.attrs['data-agy-ambient-mode'];
    docHtml.classes = new Set(['dark']);
    docBody.attrs['data-agy-theme'] = 'dark';
    docBody.classes = new Set(['theme-dark', 'agy-gem-settings-modal-open']);
  }
  for (const sel of transparentWrapperRule.selectors) {
    assert.strictEqual(
      matchesSelector(settingsDbd, sel, true),
      false,
      'transparent-wrappers selector (' + mode + ') must NOT match Settings DBd root wrapper: ' + sel
    );
  }
  for (const rule of parsedRules) {
    if (!/background-color\s*:\s*transparent\s*!important/.test(rule.body)) continue;
    for (const sel of rule.selectors) {
      assert.strictEqual(
        matchesSelector(settingsDbd, sel, false),
        false,
        'CSS rule (' + mode + ', ' + (rule.media || 'top-level') + ') must NOT make Settings DBd transparent: ' + sel
      );
    }
  }
}

// Verify both Base UI portal modal-backdrop selectors exist under body.agy-gem-settings-modal-open
// inside @media (max-width: 520px), match top-level Settings portals, and preserve nested dialog backdrops.
const portraitTransparentRules = parsedRules.filter(
  r => r.media === '@media (max-width: 520px)' && /background-color\s*:\s*transparent\s*!important/.test(r.body)
);
const portraitTransparentSelectors = new Set(portraitTransparentRules.flatMap(r => r.selectors));
const requiredBackdropSelectors = [
  'html[data-agy-ambient="true"] body.agy-gem-settings-modal-open .settings-modal-backdrop',
  'html[data-agy-ambient="true"] body.agy-gem-settings-modal-open #root > [data-testid="modal-backdrop"]',
  'html[data-agy-ambient="true"] body.agy-gem-settings-modal-open #root > [data-base-ui-portal] > [data-testid="modal-backdrop"]',
  'html[data-agy-ambient="true"] body.agy-gem-settings-modal-open > [data-testid="modal-backdrop"]',
  'html[data-agy-ambient="true"] body.agy-gem-settings-modal-open > [data-base-ui-portal] > [data-testid="modal-backdrop"]'
];
for (const reqBackdropSel of requiredBackdropSelectors) {
  assert.ok(
    portraitTransparentSelectors.has(reqBackdropSel),
    'missing portrait (<=520px) transparent Settings modal-backdrop selector: ' + reqBackdropSel
  );
}
assert.strictEqual(
  Array.from(portraitTransparentSelectors).some(sel => matchesSelector(rootPortalBackdrop, sel, false)),
  true,
  'portrait transparent rule must match #root > [data-base-ui-portal] > [data-testid="modal-backdrop"]'
);
assert.strictEqual(
  Array.from(portraitTransparentSelectors).some(sel => matchesSelector(bodyPortalBackdrop, sel, false)),
  true,
  'portrait transparent rule must match body > [data-base-ui-portal] > [data-testid="modal-backdrop"]'
);
assert.strictEqual(
  Array.from(portraitTransparentSelectors).some(sel => matchesSelector(nestedPortalBackdrop, sel, false)),
  false,
  'portrait transparent rule must NOT strip backdrop on nested dialog inside Settings (#root > [data-base-ui-portal] > [data-base-ui-portal] > [data-testid="modal-backdrop"])'
);

console.log('AMBIENT_BELANG_INVARIANTS_OK');
`

	scriptPath := filepath.Join(t.TempDir(), "ambient_belang_check.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ambient belang check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "AMBIENT_BELANG_INVARIANTS_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

func TestSlideTransitionsSmoothnessAndZeroUniversalRecalc(t *testing.T) {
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
const tokensSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/tokens.js'), 'utf8');
const drawerSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/drawer.js'), 'utf8');
const sheetsSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/sheets.js'), 'utf8');
const touchSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/touch-gestures.js'), 'utf8');
const mobileUxSrc = fs.readFileSync(path.join(root, 'web/src/patches/web_optimizations/mobile-ux.js'), 'utf8');
const domHooksSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/dom-hooks.js'), 'utf8');
const configSrc = fs.readFileSync(path.join(root, 'web/src/patches/gemini_ui/config.js'), 'utf8');

// 1. Static CSS & curve invariants
const tokCtx = {};
vm.runInNewContext(tokensSrc, tokCtx);
const tokensCss = tokCtx.getGeminiTokensCss();

const drwCtx = {};
vm.runInNewContext(drawerSrc, drwCtx);
const drawerCss = drwCtx.getGeminiDrawerCss();

const shtCtx = {};
vm.runInNewContext(sheetsSrc, shtCtx);
const sheetsCss = shtCtx.getGeminiSheetsCss();

for (const [name, css] of [['tokens.js', tokensCss], ['drawer.js', drawerCss], ['sheets.js', sheetsCss]]) {
  assert.strictEqual(css.indexOf(':has('), -1, name + ' must contain zero :has() selectors');
  let depth = 0;
  for (let i = 0; i < css.length; i++) {
    if (css[i] === '{') depth++;
    else if (css[i] === '}') depth--;
    assert.ok(depth >= 0, name + ' negative brace depth at ' + i);
  }
  assert.strictEqual(depth, 0, name + ' CSS braces must be balanced');
}

// Non-zero-initial-velocity deceleration curves (no zero-slope dead-start / mid-air brake curves)
for (const [name, src] of [
  ['tokens.js', tokensCss],
  ['drawer.js', drawerCss],
  ['sheets.js', sheetsCss],
  ['touch-gestures.js', touchSrc],
  ['mobile-ux.js', mobileUxSrc]
]) {
  assert.strictEqual(src.indexOf('cubic-bezier(0.2, 0, 0, 1)'), -1, name + ' must NOT use zero-initial-velocity cubic-bezier(0.2, 0, 0, 1)');
  assert.strictEqual(src.indexOf('cubic-bezier(0.3, 0, 0.8, 0.15)'), -1, name + ' must NOT use ease-in stall curve cubic-bezier(0.3, 0, 0.8, 0.15)');
}

// Universal '*' drag selector MUST NOT exist (triggers full-document 10k-node style recalc on every swipe lock/release)
assert.strictEqual(touchSrc.indexOf('html.agy-drawer-dragging *'), -1, 'touch-gestures.js must NOT use universal html.agy-drawer-dragging * selector');
assert.strictEqual(touchSrc.indexOf('html.agy-sheet-dragging *'), -1, 'touch-gestures.js must NOT use universal html.agy-sheet-dragging * selector');
assert.ok(touchSrc.includes('html.agy-drawer-dragging,'), 'touch-gestures.js keeps html.agy-drawer-dragging rule');
assert.ok(touchSrc.includes('html.agy-sheet-dragging,'), 'touch-gestures.js keeps html.agy-sheet-dragging rule');

// Sliding portrait foreground layers isolate layout/style containment during motion
assert.ok(drawerCss.includes('.agy-shell.agy-gem-drawer-pushing .agy-sheet') && drawerCss.includes('contain: layout style;'),
  'drawer.js must contain layout/style on sliding foreground sheets');

// 2. Live Node runtime check: zero touchstart layout/overlay thrash, frame-0 sync paint on lock,
//    and zero mid-swipe dom-hooks fallback DOM scan.
function makeClassList(el) {
  const set = new Set();
  return {
    add(...cls) { cls.forEach(c => c && set.add(c)); el.className = Array.from(set).join(' '); },
    remove(...cls) { cls.forEach(c => set.delete(c)); el.className = Array.from(set).join(' '); },
    toggle(c, force) {
      if (force === undefined) { if (set.has(c)) { set.delete(c); return false; } set.add(c); return true; }
      if (force) set.add(c); else set.delete(c);
      el.className = Array.from(set).join(' ');
      return Boolean(force);
    },
    contains(c) { return set.has(c); }
  };
}

function makeEl(tag, attrs) {
  const el = {
    nodeType: 1,
    tagName: String(tag || 'DIV').toUpperCase(),
    className: '',
    style: {},
    attrs: Object.assign({}, attrs || {}),
    children: [],
    parentElement: null,
    parentNode: null,
    isConnected: true,
    scrollWidth: 390,
    clientWidth: 390,
    scrollTop: 0,
    scrollHeight: 800,
    clientHeight: 800,
    listeners: {},
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    removeAttribute(k) { delete this.attrs[k]; },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
    appendChild(child) {
      child.parentElement = this;
      child.parentNode = this;
      this.children.push(child);
      return child;
    },
    contains(other) {
      let cur = other;
      while (cur) { if (cur === this) return true; cur = cur.parentElement; }
      return false;
    },
    get nextElementSibling() {
      if (!this.parentElement) return null;
      const idx = this.parentElement.children.indexOf(this);
      return idx >= 0 ? (this.parentElement.children[idx + 1] || null) : null;
    },
    get previousElementSibling() {
      if (!this.parentElement) return null;
      const idx = this.parentElement.children.indexOf(this);
      return idx > 0 ? (this.parentElement.children[idx - 1] || null) : null;
    },
    addEventListener(type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); },
    removeEventListener(type, fn) {
      const list = this.listeners[type];
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx !== -1) list.splice(idx, 1);
    },
    closest(sel) {
      let cur = this;
      while (cur && cur.nodeType === 1) {
        if (matchesSimple(cur, sel)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const res = [];
      (function walk(node) {
        for (const ch of node.children || []) {
          if (matchesSimple(ch, sel)) res.push(ch);
          walk(ch);
        }
      })(this);
      return res;
    },
    getBoundingClientRect() { return { top: 0, left: 0, width: 390, height: 844, right: 390, bottom: 844 }; }
  };
  el.classList = makeClassList(el);
  if (el.attrs.class) {
    el.attrs.class.split(/\s+/).forEach(c => c && el.classList.add(c));
    delete el.attrs.class;
  }
  return el;
}

function matchesSimple(el, selList) {
  for (const raw of String(selList || '').split(',')) {
    const s = raw.trim();
    if (!s) continue;
    if (s.startsWith('[data-testid="') && s.endsWith('"]')) {
      if (el.getAttribute('data-testid') === s.slice(14, -2)) return true;
    } else if (s.startsWith('.')) {
      if (el.classList.contains(s.slice(1))) return true;
    } else if (s.startsWith('[') && s.endsWith(']')) {
      const inner = s.slice(1, -1);
      const eq = inner.indexOf('=');
      if (eq === -1) { if (el.hasAttribute(inner)) return true; }
      else {
        const k = inner.slice(0, eq).trim();
        const v = inner.slice(eq + 1).trim().replace(/^["']|["']$/g, '');
        if (el.getAttribute(k) === v) return true;
      }
    }
  }
  return false;
}

const html = makeEl('html');
const head = makeEl('head');
const body = makeEl('body');
html.appendChild(head);
html.appendChild(body);

const shell = makeEl('div', { class: 'agy-shell' });
body.appendChild(shell);
const sheet = makeEl('div', { class: 'agy-sheet' });
shell.appendChild(sheet);

const sbBackdrop = makeEl('div', { 'data-testid': 'sidebar-popover-backdrop' });
sbBackdrop.style.pointerEvents = 'none';
sbBackdrop.style.opacity = '0';
const sbDrawer = makeEl('div', { role: 'dialog', 'aria-hidden': 'true' });
shell.appendChild(sbBackdrop);
shell.appendChild(sbDrawer);

const rightHost = makeEl('div');
sheet.appendChild(rightHost);
const rightMain = makeEl('div');
rightHost.appendChild(rightMain);
const rightPopover = makeEl('div', { 'data-testid': 'side-panel-popover' });
const rightBackdrop = makeEl('div', { 'data-testid': 'side-panel-popover-backdrop' });
rightBackdrop.style.pointerEvents = 'none';
rightBackdrop.style.opacity = '0';
const rightDrawer = makeEl('div');
rightDrawer.style.visibility = 'hidden';
rightPopover.appendChild(rightBackdrop);
rightPopover.appendChild(rightDrawer);
rightHost.appendChild(rightPopover);

let toggleRectReads = 0;
const auxBtn = makeEl('button', { 'data-testid': 'toggle-aux-sidebar' });
auxBtn.getBoundingClientRect = () => {
  toggleRectReads++;
  return { top: 0, left: 340, width: 36, height: 36, right: 376, bottom: 36 };
};
auxBtn.click = () => {
  rightMain.setAttribute('data-split-overlaid', 'true');
  rightDrawer.style.visibility = 'visible';
  rightDrawer.style.transform = 'translateX(0%)';
  rightBackdrop.style.pointerEvents = 'auto';
  for (const fn of (docListeners.capture.click || [])) fn({ target: auxBtn });
  for (const fn of (docListeners.bubble.click || [])) fn({ target: auxBtn });
};
rightMain.appendChild(auxBtn);

const docListeners = { capture: {}, bubble: {} };
let blockingOverlayScans = 0;
const doc = {
  documentElement: html,
  head,
  body,
  createElement: (tag) => makeEl(tag),
  querySelector: (sel) => html.querySelector(sel),
  querySelectorAll: (sel) => {
    if (String(sel).includes('[data-bottom-sheet-popup][data-open]')) {
      blockingOverlayScans++;
    }
    return html.querySelectorAll(sel);
  },
  addEventListener(type, fn, opts) {
    const bucket = (opts && (opts === true || opts.capture)) ? docListeners.capture : docListeners.bubble;
    (bucket[type] = bucket[type] || []).push(fn);
  },
  removeEventListener(type, fn, opts) {
    const bucket = (opts && (opts === true || opts.capture)) ? docListeners.capture : docListeners.bubble;
    const list = bucket[type];
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx !== -1) list.splice(idx, 1);
  }
};

let rafScheduled = 0;
const rafQueue = [];
let perfNow = 1000;
const win = {
  innerWidth: 390,
  innerHeight: 844,
  document: doc,
  performance: { now: () => perfNow },
  matchMedia: () => ({ matches: false }),
  getComputedStyle: () => ({ overflowX: 'visible', pointerEvents: 'auto' }),
  requestAnimationFrame: (fn) => { rafScheduled++; rafQueue.push(fn); return rafScheduled; },
  cancelAnimationFrame: () => {},
  setTimeout,
  clearTimeout
};
win.window = win;

const runtimeCtx = {
  window: win,
  document: doc,
  performance: win.performance,
  requestAnimationFrame: win.requestAnimationFrame,
  cancelAnimationFrame: win.cancelAnimationFrame,
  setTimeout,
  clearTimeout,
  Promise,
  console,
  Math,
  Date,
  Object,
  Array,
  Number,
  String,
  Boolean
};

vm.runInNewContext(configSrc + '\n' + domHooksSrc + '\n' + touchSrc, runtimeCtx);
runtimeCtx.installGeminiDomHooks(doc);
const tg = runtimeCtx.installTouchGestures(win, doc);

// Verify crisp settle / exit durations
assert.ok(tg.computeSettleDurationMs(390, 0) <= 220, 'drawer settle max must be <= 220ms');
assert.ok(tg.computeSettleDurationMs(50, 2.0) === 100, 'drawer fast-fling settle min must be 100ms');
assert.ok(tg.computeSheetExitDurationMs(400, 0) <= 170, 'sheet exit max must be <= 170ms');
assert.ok(tg.computeSheetExitDurationMs(60, 2.0) === 90, 'sheet fast-fling exit min must be 90ms');

function fireTouch(type, x, y, target) {
  const ev = {
    touches: type === 'touchend' ? [] : [{ clientX: x, clientY: y }],
    changedTouches: [{ clientX: x, clientY: y }],
    target,
    cancelable: true,
    preventDefault() {},
    stopPropagation() {}
  };
  for (const fn of (docListeners.capture[type] || [])) fn(ev);
  for (const fn of (docListeners.bubble[type] || [])) fn(ev);
}

// (A) Normal tap & vertical scroll: ZERO touchstart getBoundingClientRect & ZERO overlay querySelectorAll!
fireTouch('touchstart', 200, 300, rightMain);
assert.strictEqual(toggleRectReads, 0, 'touchstart MUST NOT force layout via toggleBtn.getBoundingClientRect()');
assert.strictEqual(blockingOverlayScans, 0, 'touchstart MUST NOT run 15-selector blocking-overlay querySelectorAll()');

perfNow = 1020;
fireTouch('touchmove', 200, 350, rightMain); // vertical scroll
fireTouch('touchend', 200, 350, rightMain);
assert.strictEqual(toggleRectReads, 0, 'vertical scroll MUST NOT read toggleBtn rect');
assert.strictEqual(blockingOverlayScans, 0, 'vertical scroll MUST NOT scan blocking overlays');

// (B) Horizontal swipe-left to open right pane:
//     - Deferred check runs ONCE on lock
//     - Frame 0 flushes synchronously BEFORE rAF runs
//     - dom-hooks MUST NOT schedule a fallback syncGeminiDomState rAF while RIGHT_PUSHING is active!
const rafBeforeLock = rafScheduled;
perfNow = 2000;
fireTouch('touchstart', 300, 300, rightMain);
assert.strictEqual(blockingOverlayScans, 0, 'touchstart stays zero-cost before swipe slop');
perfNow = 2016;
fireTouch('touchmove', 288, 300, rightMain); // 12px left -> crosses 6px slop & locks!
assert.strictEqual(blockingOverlayScans, 1, 'deferred overlay scan runs ONCE on confirmed horizontal lock');
assert.strictEqual(rightMain.style.transform, 'translate3d(0.0px, 0, 0)', 'frame 0 paints synchronously on lock before rAF');
assert.strictEqual(body.classList.contains('agy-gem-right-pushing'), true, 'RIGHT_PUSHING active on lock');

// Wait one microtask so any buggy dom-hooks Promise.resolve().then(...) would schedule rAF
Promise.resolve().then(() => {
  // Only touch-gestures' own 1 syncRightLockFrame rAF should have been scheduled (not an extra dom-hooks fallback rAF!)
  const scheduledDuringLock = rafScheduled - rafBeforeLock;
  assert.ok(scheduledDuringLock <= 1, 'dom-hooks MUST NOT schedule mid-swipe fallback rAF during RIGHT_PUSHING (got ' + scheduledDuringLock + ')');
  console.log('SLIDE_SMOOTHNESS_INVARIANTS_OK');
}).catch(err => {
  console.error(err);
  process.exit(1);
});
`

	scriptPath := filepath.Join(t.TempDir(), "slide_smoothness_check.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slide smoothness check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "SLIDE_SMOOTHNESS_INVARIANTS_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}

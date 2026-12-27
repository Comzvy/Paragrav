package webpatch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPureByokEffortGroupingAndDisplayLabel verifies that the patched vOc/wOc effort
// grouping in web/main.js works for Hybrid agy-byok::, Pure BYOK single-profile bare
// `::effort=`, Pure BYOK multi-profile `prof_1::...::effort=`, GenAI `models/...::effort=`,
// and label-only models (where modelId is undefined), and that formatAiModelDisplayLabel
// orders `[Profile]` before `(Effort)` and never leaks raw `::effort=` suffixes.
func TestPureByokEffortGroupingAndDisplayLabel(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}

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

	// Extract the full vOc function (starts at `function vOc(` and ends at its closing `mX.set(a,c);return a}}`).
	start := strings.Index(patched, "function vOc(")
	if start < 0 {
		t.Fatalf("patched web/main.js missing function vOc(")
	}
	endRel := strings.Index(patched[start:], "mX.set(a,c);return a}}")
	if endRel < 0 {
		t.Fatalf("patched web/main.js missing mX.set(a,c);return a}} in vOc")
	}
	vOcCode := patched[start : start+endRel+len("mX.set(a,c);return a}}")]
	// Guard against 2+ effort variants in web/main.js: vOc must also enter the group
	// builder when options lack modelId at entry (only label carries ::effort=), and the
	// fallback parser must include Generic entries (not pass through ungrouped) — we verify
	// via the explicit ::effort= pre-check rather than only relying on a `_l` marker.
	if !strings.Contains(vOcCode, "var _agOpts=a;a=new Map;") {
		t.Fatalf("patched vOc missing _agOpts capture before a=new Map;")
	}
	if !strings.Contains(vOcCode, "::effort=") || !strings.Contains(vOcCode, "(?:models\\/)?") {
		t.Fatalf("patched vOc missing generalized ::effort= parser")
	}

	// Assemble ai_models_menu.js to test formatAiModelDisplayLabel.
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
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
		b, rErr := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		bundle.Write(b)
		bundle.WriteByte('\n')
	}
	bundle.WriteString("\n})();\n")
	tmpBundle := filepath.Join(t.TempDir(), "ai_models_menu.js")
	if err := os.WriteFile(tmpBundle, bundle.Bytes(), 0o644); err != nil {
		t.Fatalf("write temp bundle: %v", err)
	}

	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

const vOcCode = process.env.AG_VOC_CODE;
const _agFmtModel = (s) => {
  let r = s == null ? '' : String(s);
  if (!r) return r;
  if (r === 'byok-setup-required') return 'Configure API Key (BYOK)';
  if (r === 'gemini-pro-orchestrator-hybrid') return 'Hybrid Orchestrator';
  return r.replace(/^prof_[A-Za-z0-9_-]+::/, '').replace(/^(?:agy-byok::)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/, '').split('::effort=')[0] || r;
};
const tOc = new WeakMap();
const rOcRe = /^(.*?)\s*\((none|low|medium|high|xhigh|extra\s+high|max)(?:\s+thinking)?\)\s*$/i;
const sOc = (a) => { const m = rOcRe.exec(a); return m ? { base: m[1], effort: m[2] } : undefined; };
const uOc = (a, b, c) => (c = c?.trim()) ? (a.has(c) ? c : b[0]) : (a.has('medium') ? 'medium' : b[0]);
const lX = (o) => o._l || undefined;
const nOc = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'];
const sandbox = { _agFmtModel, sOc, uOc, lX, nOc, Map, WeakMap, Object, Array, RegExp, String, Number, Boolean };
vm.createContext(sandbox);
// Note: in web/main.js, vOc is declared after the module-level sOc/lX/mX/tOc helpers,
// and references the module-level rOc regex as its fallback label parser (sOc(k.label)).
vm.runInContext('var mX=new WeakMap,tOc=new WeakMap;' + vOcCode + '\nthis.__vOc = vOc;', sandbox);
const vOc = sandbox.__vOc;

function runCase(name, opts, groupedModels, expectedGroups) {
  const map = vOc(opts, groupedModels || {}); if (!map) throw new Error('vOc returned undefined for ' + name);
  const entries = [...map.entries()];
  assert.strictEqual(entries.length, expectedGroups.length, name + ': group count expected ' + expectedGroups.length + ' got ' + entries.length + ' (' + JSON.stringify(entries.map(([k, v]) => [k, [...v.keys()]])) + ')');
  for (const cond of expectedGroups) {
    const d = map.get(cond.key);
    assert.ok(d instanceof Map, name + ': expected group ' + cond.key);
    assert.deepStrictEqual([...d.keys()], cond.efforts, name + ': efforts mismatch for ' + cond.key);
    const groupInfo = sandbox.mX.get(map)?.groupsByKey?.get(cond.key);
    assert.ok(groupInfo && typeof groupInfo.displayName === 'string' && groupInfo.displayName.length > 0, name + ': missing displayName for ' + cond.key);
    if (cond.minDisp) assert.ok(new RegExp(cond.minDisp, 'i').test(groupInfo.displayName), name + ': displayName mismatch: ' + groupInfo.displayName);
  }
}

// 1. Hybrid agy-byok:: variants
runCase('hybrid', [
  { label: 'DeepSeek V4.1 Flash [Auto] (High)', modelId: 'agy-byok::auto::deepseek::effort=high', value: 2501 },
  { label: 'DeepSeek V4.1 Flash [Auto] (Max)', modelId: 'agy-byok::auto::deepseek::effort=max', value: 2502 },
], null, [{ key: 'agy-byok::auto::deepseek', efforts: ['high', 'max'] }]);

// 2. Pure BYOK single profile (bare model::effort=, with modelId)
runCase('pure-byok-modelId', [
  { label: 'DeepSeek V4.1 Flash (High)', modelId: 'deepseek-v4.1-flash::effort=high', value: 'deepseek-v4.1-flash::effort=high' },
  { label: 'DeepSeek V4.1 Flash (Max)', modelId: 'deepseek-v4.1-flash::effort=max', value: 'deepseek-v4.1-flash::effort=max' },
], null, [{ key: 'deepseek-v4.1-flash', efforts: ['high', 'max'] }]);

// 3. Pure BYOK single profile (label-only, modelId undefined: label carries raw ::effort= ID)
runCase('pure-byok-label-only', [
  { label: 'deepseek-v4.1-flash::effort=high', value: 1001 },
  { label: 'deepseek-v4.1-flash::effort=max', value: 1002 },
], null, [{ key: 'deepseek-v4.1-flash', efforts: ['high', 'max'] }]);

// 4. Pure BYOK multi profile
runCase('pure-byok-multi', [
  { label: 'DeepSeek V4.1 Flash [Prof1] (High)', modelId: 'prof_1::deepseek-v4.1-flash::effort=high', value: 'prof_1::deepseek-v4.1-flash::effort=high' },
  { label: 'DeepSeek V4.1 Flash [Prof1] (Max)', modelId: 'prof_1::deepseek-v4.1-flash::effort=max', value: 'prof_1::deepseek-v4.1-flash::effort=max' },
  { label: 'Gemini 2.5 Pro [Prof2] (Low)', modelId: 'prof_2::gemini-2.5-pro::effort=low', value: 'prof_2::gemini-2.5-pro::effort=low' },
], null, [
  { key: 'prof_1::deepseek-v4.1-flash', efforts: ['high', 'max'] },
]);

// 5. GenAI models/ path (label-only and with modelId)
runCase('genai-models-prefix', [
  { label: 'Gemini 2.5 Pro (Low)', modelId: 'models/gemini-2.5-pro::effort=low', value: 'models/gemini-2.5-pro::effort=low' },
  { label: 'Gemini 2.5 Pro (High)', modelId: 'models/gemini-2.5-pro::effort=high', value: 'models/gemini-2.5-pro::effort=high' },
], null, [{ key: 'models/gemini-2.5-pro', efforts: ['low', 'high'] }]);

// 6. All options carry modelId (d=true) with agy-byok::effort= grouped (no supportedThinkingLevels)
runCase('d-true-plus-byok', [
  { label: 'Gemini 2.5 Pro', modelId: 'gemini-2.5-pro', value: 1 },
  { label: 'DeepSeek V4.1 Flash (High)', modelId: 'agy-byok::auto::deepseek::effort=high', value: 2501 },
  { label: 'DeepSeek V4.1 Flash (Max)', modelId: 'agy-byok::auto::deepseek::effort=max', value: 2502 },
], null, [
  { key: 'agy-byok::auto::deepseek', efforts: ['high', 'max'] },
]);

console.log('VOc_GROUPING_OK');

// Test formatAiModelDisplayLabel in ai_models_menu bundle
global.window = global;
global.window.Android = {
  getAiConfig: () => JSON.stringify({
    enabled: true,
    multiProviderMode: true,
    activeProfileId: 'prof_1',
    profiles: [
      {
        id: 'prof_1', name: 'Prof1', providerId: 'openai', enabled: true, wireProtocol: 'openai',
        models: [{ modelId: 'deepseek-v4.1-flash', displayName: 'DeepSeek V4.1 Flash', enabled: true }]
      },
      {
        id: 'prof_2', name: 'Prof2', providerId: 'gemini', enabled: true, wireProtocol: 'genai',
        models: [{ modelId: 'gemini-2.5-pro', displayName: 'Gemini 2.5 Pro', enabled: true }]
      }
    ]
  })
};
global.document = { readyState: 'loading', addEventListener() {}, querySelector() { return null; }, querySelectorAll() { return []; } };
global.chrome = { i18n: { getMessage() { return ''; } } };
global.localStorage = { getItem() { return null; }, setItem() {} };
vm.runInThisContext(fs.readFileSync(process.env.AG_BUNDLE, 'utf8'));

const res1 = window.__agFormatModelLabel('prof_1::deepseek-v4.1-flash::effort=high');
const res2 = window.__agFormatModelLabel('deepseek-v4.1-flash::effort=high');
const res3 = window.__agFormatModelLabel('models/gemini-2.5-pro::effort=high');
const res4 = window.__agFormatModelLabel('deepseek-v4.1-flash::effort=none');
assert.strictEqual(res1, 'DeepSeek V4.1 Flash [Prof1] (High)');
assert.ok(!res2.includes('::effort=') && res2.endsWith('(High)'), 'unpref effort must not leak: ' + res2);
assert.ok(!res3.includes('::effort=') && res3.endsWith('(High)'), 'models/ effort must not leak: ' + res3);
assert.ok(!res4.includes('::effort=') && res4.endsWith('(Off)'), 'none effort must not leak: ' + res4);
console.log('DISPLAY_LABEL_OK', JSON.stringify({ res1, res2, res3, res4 }));
`
	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(),
		"AG_VOC_CODE="+vOcCode,
		"AG_BUNDLE="+tmpBundle,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node effort grouping test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "VOc_GROUPING_OK") || !strings.Contains(string(out), "DISPLAY_LABEL_OK") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}

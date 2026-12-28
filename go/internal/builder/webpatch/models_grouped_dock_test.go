package webpatch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestConceptCGroupedModelsAndFloatingDock(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	stylesPath := filepath.Join(repoRoot, "web", "src", "patches", "ai_models_menu", "styles.js")
	stylesRaw, err := os.ReadFile(stylesPath)
	if err != nil {
		t.Fatalf("read styles.js: %v", err)
	}
	stylesTxt := string(stylesRaw)
	if strings.Contains(stylesTxt, ":has(") {
		t.Fatalf("styles.js must not contain :has( selectors")
	}
	for _, marker := range []string{
		".agy-ai-body.agy-ai-body-models",
		".agy-ai-models-group-header",
		".agy-ai-model-item.agy-ai-model-item-compact",
		".agy-ai-model-inspector",
		".agy-ai-floating-dock-wrap",
		".agy-ai-floating-dock",
		".agy-ai-dock-popover",
	} {
		if !strings.Contains(stylesTxt, marker) {
			t.Errorf("styles.js missing Concept C marker: %s", marker)
		}
	}

	modalPath := filepath.Join(repoRoot, "web", "src", "patches", "ai_models_menu", "modal.js")
	modalRaw, err := os.ReadFile(modalPath)
	if err != nil {
		t.Fatalf("read modal.js: %v", err)
	}
	modalTxt := string(modalRaw)
	for _, marker := range []string{
		"function classifyModelFamily(",
		"function ensureModelGroupDefaults(",
		"agy-ai-body-models",
		"agy-ai-models-group-header",
		"agy-ai-floating-dock",
		"data-agy-model-dock",
		"data-agy-model-group",
		"data-agy-model-add-drawer",
		"data-agy-model-bulk-menu",
	} {
		if !strings.Contains(modalTxt, marker) {
			t.Errorf("modal.js missing Concept C marker: %s", marker)
		}
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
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
		raw, rErr := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		bundle.Write(raw)
		bundle.WriteByte('\n')
	}
	bundle.WriteString("\nwindow.__agyTestClassifyModelFamily = typeof classifyModelFamily === 'function' ? classifyModelFamily : null;\n})();\n")

	tmpBundle := filepath.Join(t.TempDir(), "ai_models_menu.js")
	if err := os.WriteFile(tmpBundle, bundle.Bytes(), 0o644); err != nil {
		t.Fatalf("write temp bundle: %v", err)
	}

	chk := exec.Command(nodeBin, "--check", tmpBundle)
	if out, chkErr := chk.CombinedOutput(); chkErr != nil {
		t.Fatalf("node --check failed: %v\n%s", chkErr, string(out))
	}

	testScript := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');
const code = fs.readFileSync(process.env.AGY_TEST_BUNDLE, 'utf8');
const sandbox = {
  window: {},
  document: {
    head: { appendChild() {} },
    documentElement: { appendChild() {} },
    getElementById() { return null; },
    createElement() { return { style: {}, setAttribute() {}, appendChild() {} }; }
  },
  navigator: { userAgent: '' },
  console
};
sandbox.window = sandbox;
vm.createContext(sandbox);
vm.runInContext(code, sandbox);
assert.strictEqual(typeof sandbox.__agyTestClassifyModelFamily, 'function', 'classifyModelFamily must be exposed');
const fn = sandbox.__agyTestClassifyModelFamily;
assert.strictEqual(fn({ modelId: 'deepseek/deepseek-v4.1-flash' }).key, 'deepseek');
assert.strictEqual(fn({ modelId: 'z-ai/glm-5.3-flash' }).key, 'glm');
assert.strictEqual(fn({ modelId: 'google/gemini-2.5-pro' }).key, 'gemini');
assert.strictEqual(fn({ modelId: 'anthropic/claude-sonnet-4-5' }).key, 'claude');
assert.strictEqual(fn({ modelId: 'openai/gpt-4.1-nano' }).key, 'openai');
assert.strictEqual(fn({ modelId: 'openai/o4-mini' }).key, 'openai');
assert.strictEqual(fn({ modelId: 'qwen/qwen3-coder' }).key, 'qwen');
assert.strictEqual(fn({ modelId: 'meta/llama-4-maverick' }).key, 'llama');
assert.strictEqual(fn({ modelId: 'moonshot/kimi-k2' }).key, 'kimi');
assert.strictEqual(fn({ modelId: 'mistral/mistral-large-3' }).key, 'mistral');
assert.strictEqual(fn({ modelId: 'x-ai/grok-4' }).key, 'grok');
assert.strictEqual(fn({ modelId: 'minimax/minimax-m1' }).key, 'minimax');
assert.strictEqual(fn({ modelId: 'cohere/command-r-plus' }).key, 'cohere');
assert.strictEqual(fn({ modelId: 'nvidia/nemotron-4' }).key, 'nvidia');
const customVendor = fn({ modelId: 'stepfun/step-3' });
assert.strictEqual(customVendor.key, 'vendor:stepfun');
assert.strictEqual(customVendor.label, 'Stepfun');
assert.strictEqual(fn({ modelId: 'custom-model', displayName: 'My Private Model' }).key, 'other');
console.log('ok');
`
	run := exec.Command(nodeBin, "-e", testScript)
	run.Env = append(os.Environ(), "AGY_TEST_BUNDLE="+tmpBundle)
	if out, runErr := run.CombinedOutput(); runErr != nil {
		t.Fatalf("runtime classifyModelFamily test failed: %v\n%s", runErr, string(out))
	}
}

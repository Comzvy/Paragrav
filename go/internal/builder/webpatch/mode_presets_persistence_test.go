package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHybridPatchPersistsAndSafelyReplaysOrchestratorConfig(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	patched, mod, err := PatchMainContent(string(raw))
	if err != nil {
		t.Fatalf("PatchMainContent failed: %v", err)
	}
	if !mod {
		t.Fatal("expected PatchMainContent to modify web/main.js")
	}

	required := []string{
		`_agReadHybCfg=()=>`,
		`_agWriteHybCfg=_v=>`,
		`window.Android.getClientStorageItems`,
		`window.Android.updateClientStorageItems`,
		`_agHybCfg=_agReadHybCfg()`,
		`_agWriteHybCfg({enabled:!0,plannerValue:np,executorValue:ne})`,
		`_agWriteHybCfg({enabled:!1,plannerValue:sp,executorValue:se})`,
		`var _pc=_agReadHybCfg();`,
		`_pOk=!_pp||_agPlanners.some(o=>o&&o.value===_pp)`,
		`_eOk=!_pe||_agExecutors.some(o=>o&&o.value===_pe)`,
		`if((_pp||_pe)&&_pOk&&_eOk){window.__agHybReplayDone=!0;`,
	}
	for _, needle := range required {
		if !strings.Contains(patched, needle) {
			t.Fatalf("expected patched web/main.js to contain %q", needle)
		}
	}
}

func TestHybridModePresetsSurvivePortShiftAndByokRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available in PATH")
	}
	jsPath := filepath.Join("..", "..", "..", "..", "web", "src", "patches", "gemini_ui", "hybrid_mode.js")
	jsBytes, err := os.ReadFile(jsPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", jsPath, err)
	}

	script := `
const assert = require('assert');
const vm = require('vm');
const fs = require('fs');

function createStorage(seed) {
  const m = new Map(Object.entries(seed || {}));
  return {
    getItem(k) { return m.has(k) ? m.get(k) : null; },
    setItem(k, v) { m.set(String(k), String(v)); },
    removeItem(k) { m.delete(k); },
    _dump() { return Object.fromEntries(m.entries()); }
  };
}

function makeSandbox(nativeStore, lsSeed) {
  const events = [];
  const ls = createStorage(lsSeed);
  const ctx = {
    console,
    Date,
    JSON,
    Object,
    Array,
    Number,
    String,
    Boolean,
    RegExp,
    Math,
    Promise,
    CustomEvent: function(name) { this.type = name; },
    setTimeout,
    clearTimeout,
    localStorage: ls,
    window: {
      __AG_NATIVE_BRIDGE_TOKEN__: 'tok-test',
      Android: {
        getClientStorageItems(t) {
          assert.strictEqual(t, 'tok-test');
          return JSON.stringify(nativeStore);
        },
        updateClientStorageItems(t, deltaJson) {
          assert.strictEqual(t, 'tok-test');
          const delta = JSON.parse(deltaJson);
          for (const [k, v] of Object.entries(delta)) {
            if (v === null) delete nativeStore[k];
            else nativeStore[k] = v;
          }
          return true;
        }
      },
      dispatchEvent(ev) { events.push(ev.type); }
    },
    _events: events,
    _ls: ls
  };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync(process.argv[1], 'utf8'), ctx, { filename: 'hybrid_mode.js' });
  return ctx;
}

// 1. User customizes modes in Google Account mode -> written to localStorage + nativeStorage.
const nativeStore = {};
const s1 = makeSandbox(nativeStore, {});
s1.setHmModeOverride('fast', { modelId: 'gemini-helium-med', value: 101, baseName: 'Gemini Helium', effort: 'medium' });
s1.setHmModeOverride('balanced', { modelId: 'gemini-helium-high', value: 102, baseName: 'Gemini Helium', effort: 'high' });
s1.setHmModeOverride('deep', { modelId: 'gemini-helium-xhigh', value: 103, baseName: 'Gemini Helium', effort: 'xhigh' });
const savedHyb = JSON.stringify({ enabled: true, plannerValue: 1500, executorValue: 102 });
s1._ls.setItem('agy_hybrid_orchestrator_v1', savedHyb);
s1.hydrateHmPersistentStorage(); // backfills agy_hybrid_orchestrator_v1 into nativeStore

assert.ok(nativeStore.agy_model_mode_presets_v1, 'presets must be mirrored to native storage');
assert.strictEqual(nativeStore.agy_hybrid_orchestrator_v1, savedHyb, 'hybrid route must be backfilled to native storage');

// 2. Port shift during Google -> BYOK-only -> Google restart wipes localStorage.
const s2 = makeSandbox(nativeStore, {});
const restoredHybrid = s2.hydrateHmPersistentStorage();
assert.strictEqual(restoredHybrid, true, 'should report restored hybrid config');
assert.ok(s2._events.includes('agy:hybrid-orch-changed'), 'should notify React to re-read hybrid config');

const restoredOverrides = s2.getHmModeOverrides();
assert.strictEqual(restoredOverrides.fast.baseName, 'Gemini Helium');
assert.strictEqual(restoredOverrides.fast.effort, 'medium');
assert.strictEqual(restoredOverrides.balanced.effort, 'high');
assert.strictEqual(restoredOverrides.deep.effort, 'xhigh');
assert.strictEqual(s2._ls.getItem('agy_hybrid_orchestrator_v1'), savedHyb);

// 3. While in BYOK-only mode, Google models are absent -> resolveHmMode falls back visually
//    WITHOUT wiping stored overrides.
const byokState = {
  isCloudRemote: false,
  savedHybrid: JSON.parse(savedHyb),
  plannerValue: 1500,
  executorValue: 0,
  models: [{ value: 1500, modelId: 'agy-byok::prof_1::grok-4.7', label: 'grok-4.7', baseName: 'grok-4.7', effort: 'high', isByok: true }],
  planners: [{ value: 1500, modelId: 'agy-byok::prof_1::grok-4.7', label: 'grok-4.7', baseName: 'grok-4.7', effort: 'high', isByok: true }],
  executors: [{ value: 1500, modelId: 'agy-byok::prof_1::grok-4.7', label: 'grok-4.7', baseName: 'grok-4.7', effort: 'high', isByok: true }]
};
const byokFam = s2.groupHmModelsByFamily(byokState.models, false);
assert.strictEqual(s2.resolveHmMode('fast', byokFam, byokState).isCustom, false);
assert.strictEqual(s2.getHmModeOverrides().fast.baseName, 'Gemini Helium', 'stored override must remain intact during BYOK-only mode');

// 4. Draft recovers when Google executor loads asynchronously after returning from BYOK-only mode.
const s3 = makeSandbox(nativeStore, {});
s3.syncHmDraftFromState(byokState);
assert.strictEqual(s3.agyHmState.draft.plannerValue, 1500);
assert.strictEqual(s3.agyHmState.draft.executorValue, 0);

const googleRestoredState = {
  isCloudRemote: false,
  savedHybrid: JSON.parse(savedHyb),
  plannerValue: 1500,
  executorValue: 102,
  models: [
    { value: 101, modelId: 'gemini-helium-med', label: 'Gemini Helium (Medium)', baseName: 'Gemini Helium', effort: 'medium', isByok: false },
    { value: 102, modelId: 'gemini-helium-high', label: 'Gemini Helium (High)', baseName: 'Gemini Helium', effort: 'high', isByok: false },
    { value: 103, modelId: 'gemini-helium-xhigh', label: 'Gemini Helium (Extra High)', baseName: 'Gemini Helium', effort: 'xhigh', isByok: false },
    { value: 1500, modelId: 'agy-byok::prof_1::grok-4.7', label: 'grok-4.7', baseName: 'grok-4.7', effort: 'high', isByok: true }
  ],
  planners: [
    { value: 102, modelId: 'gemini-helium-high', label: 'Gemini Helium (High)', baseName: 'Gemini Helium', effort: 'high', isByok: false },
    { value: 1500, modelId: 'agy-byok::prof_1::grok-4.7', label: 'grok-4.7', baseName: 'grok-4.7', effort: 'high', isByok: true }
  ],
  executors: [
    { value: 102, modelId: 'gemini-helium-high', label: 'Gemini Helium (High)', baseName: 'Gemini Helium', effort: 'high', isByok: false },
    { value: 1500, modelId: 'agy-byok::prof_1::grok-4.7', label: 'grok-4.7', baseName: 'grok-4.7', effort: 'high', isByok: true }
  ]
};
s3.syncHmDraftFromState(googleRestoredState);
assert.strictEqual(s3.agyHmState.draft.executorValue, 102, 'draft executor must recover once Google model loads');
const gFam = s3.groupHmModelsByFamily(googleRestoredState.models, false);
assert.strictEqual(s3.resolveHmMode('fast', gFam, googleRestoredState).isCustom, true);
assert.strictEqual(s3.resolveHmMode('balanced', gFam, googleRestoredState).isCustom, true);
assert.strictEqual(s3.resolveHmMode('deep', gFam, googleRestoredState).isCustom, true);
assert.strictEqual(s3.resolveHmMode('hybrid', gFam, googleRestoredState).isCustom, true);

// 5. Explicit Reset all clears both localStorage and native storage and stays cleared on port shift.
s3.resetAllHmModeOverrides();
assert.strictEqual(nativeStore.agy_model_mode_presets_v1, '{}');
const s4 = makeSandbox(nativeStore, {});
s4.hydrateHmPersistentStorage();
assert.deepStrictEqual(s4.getHmModeOverrides(), {});

console.log('OK');
`
	_ = jsBytes
	cmd := exec.Command("node", "-e", script, jsPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node persistence test failed: %v\noutput: %s", err, string(out))
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}

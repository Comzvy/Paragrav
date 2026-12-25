package byok

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

type byokContractFixture struct {
	SchemaVersion int `json:"schemaVersion"`
	Constants     struct {
		CurrentSchemaVersion    int      `json:"currentSchemaVersion"`
		DefaultCooldownSeconds  int      `json:"defaultCooldownSeconds"`
		ByokModelPrefix         string   `json:"byokModelPrefix"`
		AutoProfileID           string   `json:"autoProfileId"`
		ByokEffortMarker        string   `json:"byokEffortMarker"`
		ByokPlaceholderStart    int      `json:"byokPlaceholderStart"`
		ByokPlaceholderMax      int      `json:"byokPlaceholderMax"`
		ByokOrchestratorSlot    int      `json:"byokOrchestratorSlot"`
		ByokOrchestratorModelID string   `json:"byokOrchestratorModelId"`
		CanonicalEffortOrder    []string `json:"canonicalEffortOrder"`
		ProviderOrder           []string `json:"providerOrder"`
	} `json:"constants"`
	ModelKeys []struct {
		ProfileID  string `json:"profileId"`
		RawModelID string `json:"rawModelId"`
		Effort     string `json:"effort"`
		WantKey    string `json:"wantKey"`
		WantEffort string `json:"wantEffort"`
		WantOk     bool   `json:"wantOk"`
	} `json:"modelKeys"`
	Efforts struct {
		Normalize []struct {
			In   string `json:"in"`
			Want string `json:"want"`
		} `json:"normalize"`
		Canonicalize []struct {
			In   []string `json:"in"`
			Want []string `json:"want"`
		} `json:"canonicalize"`
		Clamp []struct {
			Requested    string   `json:"requested"`
			Supported    []string `json:"supported"`
			HasSupported bool     `json:"hasSupported"`
			Want         string   `json:"want"`
		} `json:"clamp"`
	} `json:"efforts"`
	Placeholders []struct {
		In   string `json:"in"`
		Want int    `json:"want"`
	} `json:"placeholders"`
	ValidModelIds []struct {
		ID         string `json:"id"`
		AllowSlash bool   `json:"allowSlash"`
		Want       bool   `json:"want"`
	} `json:"validModelIds"`
	OfficialAnthropicURLs []struct {
		URL  string `json:"url"`
		Want bool   `json:"want"`
	} `json:"officialAnthropicUrls"`
	DangerousPropKeys []struct {
		Key  string `json:"key"`
		Want bool   `json:"want"`
	} `json:"dangerousPropKeys"`
	OpenAIChatURLs []struct {
		BaseURL      string `json:"baseUrl"`
		ProviderID   string `json:"providerId"`
		WireProtocol string `json:"wireProtocol"`
		Want         string `json:"want"`
	} `json:"openaiChatUrls"`
	AnthropicMessagesURLs []struct {
		BaseURL string `json:"baseUrl"`
		Want    string `json:"want"`
	} `json:"anthropicMessagesUrls"`
	GenAIURLs []struct {
		BaseURL string `json:"baseUrl"`
		ModelID string `json:"modelId"`
		Stream  bool   `json:"stream"`
		Want    string `json:"want"`
	} `json:"genAiUrls"`
}

func loadByokContractFixture(t *testing.T) (string, byokContractFixture) {
	t.Helper()
	fixturePath, err := filepath.Abs(filepath.Join("..", "..", "..", "tests", "contracts", "byok-contract.json"))
	if err != nil {
		t.Fatalf("resolve fixture path: %v", err)
	}
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read contract fixture %s: %v", fixturePath, err)
	}
	var f byokContractFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse contract fixture: %v", err)
	}
	return fixturePath, f
}

func TestByokContractGo(t *testing.T) {
	_, f := loadByokContractFixture(t)

	c := f.Constants
	if CurrentSchemaVersion != c.CurrentSchemaVersion {
		t.Errorf("CurrentSchemaVersion = %d, want %d", CurrentSchemaVersion, c.CurrentSchemaVersion)
	}
	if DefaultCooldownSeconds != c.DefaultCooldownSeconds {
		t.Errorf("DefaultCooldownSeconds = %d, want %d", DefaultCooldownSeconds, c.DefaultCooldownSeconds)
	}
	if ByokModelPrefix != c.ByokModelPrefix {
		t.Errorf("ByokModelPrefix = %q, want %q", ByokModelPrefix, c.ByokModelPrefix)
	}
	if AutoProfileID != c.AutoProfileID {
		t.Errorf("AutoProfileID = %q, want %q", AutoProfileID, c.AutoProfileID)
	}
	if ByokEffortMarker != c.ByokEffortMarker {
		t.Errorf("ByokEffortMarker = %q, want %q", ByokEffortMarker, c.ByokEffortMarker)
	}
	if ByokPlaceholderStart != c.ByokPlaceholderStart || ByokPlaceholderMax != c.ByokPlaceholderMax || ByokOrchestratorSlot != c.ByokOrchestratorSlot {
		t.Errorf("placeholder range mismatch: start=%d max=%d orch=%d", ByokPlaceholderStart, ByokPlaceholderMax, ByokOrchestratorSlot)
	}
	if ByokOrchestratorModelID != c.ByokOrchestratorModelID {
		t.Errorf("ByokOrchestratorModelID = %q, want %q", ByokOrchestratorModelID, c.ByokOrchestratorModelID)
	}
	if !reflect.DeepEqual(CanonicalEffortOrder, c.CanonicalEffortOrder) {
		t.Errorf("CanonicalEffortOrder = %v, want %v", CanonicalEffortOrder, c.CanonicalEffortOrder)
	}
	if !reflect.DeepEqual(ProviderOrder, c.ProviderOrder) {
		t.Errorf("ProviderOrder = %v, want %v", ProviderOrder, c.ProviderOrder)
	}

	for _, tc := range f.ModelKeys {
		gotKey := MakeByokModelKey(tc.ProfileID, tc.RawModelID, tc.Effort)
		if gotKey != tc.WantKey {
			t.Errorf("MakeByokModelKey(%q,%q,%q) = %q, want %q", tc.ProfileID, tc.RawModelID, tc.Effort, gotKey, tc.WantKey)
		}
		gotEff := ParseByokModelEffort(gotKey)
		if gotEff != tc.WantEffort {
			t.Errorf("ParseByokModelEffort(%q) = %q, want %q", gotKey, gotEff, tc.WantEffort)
		}
		gotPid, gotMid, ok := ParseByokModelKey(gotKey)
		if ok != tc.WantOk {
			t.Errorf("ParseByokModelKey(%q) ok = %v, want %v", gotKey, ok, tc.WantOk)
		}
		wantPid := tc.ProfileID
		if wantPid == "" {
			wantPid = AutoProfileID
		}
		if gotPid != wantPid || gotMid != tc.RawModelID {
			t.Errorf("ParseByokModelKey(%q) = (%q,%q), want (%q,%q)", gotKey, gotPid, gotMid, wantPid, tc.RawModelID)
		}
	}

	for _, tc := range f.Efforts.Normalize {
		if got := NormalizeEffortValue(tc.In); got != tc.Want {
			t.Errorf("NormalizeEffortValue(%q) = %q, want %q", tc.In, got, tc.Want)
		}
	}
	for _, tc := range f.Efforts.Canonicalize {
		if got := CanonicalizeEfforts(tc.In); !reflect.DeepEqual(got, tc.Want) {
			t.Errorf("CanonicalizeEfforts(%v) = %v, want %v", tc.In, got, tc.Want)
		}
	}
	for _, tc := range f.Efforts.Clamp {
		if got := ClampEffortForSupported(tc.Requested, tc.Supported, tc.HasSupported); got != tc.Want {
			t.Errorf("ClampEffortForSupported(%q,%v,%v) = %q, want %q", tc.Requested, tc.Supported, tc.HasSupported, got, tc.Want)
		}
	}

	for _, tc := range f.Placeholders {
		if got := ParsePlaceholderSlot(tc.In); got != tc.Want {
			t.Errorf("ParsePlaceholderSlot(%q) = %d, want %d", tc.In, got, tc.Want)
		}
	}
	for _, tc := range f.ValidModelIds {
		if got := IsValidModelID(tc.ID, tc.AllowSlash); got != tc.Want {
			t.Errorf("IsValidModelID(%q,%v) = %v, want %v", tc.ID, tc.AllowSlash, got, tc.Want)
		}
	}
	for _, tc := range f.OfficialAnthropicURLs {
		if got := IsOfficialAnthropicURL(tc.URL); got != tc.Want {
			t.Errorf("IsOfficialAnthropicURL(%q) = %v, want %v", tc.URL, got, tc.Want)
		}
	}
	for _, tc := range f.DangerousPropKeys {
		if got := IsDangerousPropKey(tc.Key); got != tc.Want {
			t.Errorf("IsDangerousPropKey(%q) = %v, want %v", tc.Key, got, tc.Want)
		}
	}

	for _, tc := range f.OpenAIChatURLs {
		got, err := ResolveOpenAIChatURL(tc.BaseURL, tc.ProviderID, tc.WireProtocol)
		if err != nil || got != tc.Want {
			t.Errorf("ResolveOpenAIChatURL(%q,%q,%q) = (%q,%v), want %q", tc.BaseURL, tc.ProviderID, tc.WireProtocol, got, err, tc.Want)
		}
	}
	for _, tc := range f.AnthropicMessagesURLs {
		got, err := ResolveAnthropicMessagesURL(tc.BaseURL)
		if err != nil || got != tc.Want {
			t.Errorf("ResolveAnthropicMessagesURL(%q) = (%q,%v), want %q", tc.BaseURL, got, err, tc.Want)
		}
	}
	for _, tc := range f.GenAIURLs {
		got, err := ResolveGenAIURL(tc.BaseURL, tc.ModelID, tc.Stream)
		if err != nil || got != tc.Want {
			t.Errorf("ResolveGenAIURL(%q,%q,%v) = (%q,%v), want %q", tc.BaseURL, tc.ModelID, tc.Stream, got, err, tc.Want)
		}
	}
}

func TestByokContractMatchesMJS(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping cross-runtime MJS contract test")
	}
	fixturePath, _ := loadByokContractFixture(t)
	mjsPath, err := filepath.Abs(filepath.Join("..", "..", "..", "app", "src", "main", "assets", "remote", "byok-proxy.mjs"))
	if err != nil {
		t.Fatalf("resolve byok-proxy.mjs path: %v", err)
	}

	script := `
import fs from 'node:fs';
import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';

const [fixturePath, mjsPath] = process.argv.slice(1);
const f = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const m = await import(pathToFileURL(mjsPath).href);

const c = f.constants;
assert.equal(m.CURRENT_SCHEMA_VERSION, c.currentSchemaVersion);
assert.equal(m.DEFAULT_COOLDOWN_SECONDS, c.defaultCooldownSeconds);
assert.equal(m.BYOK_MODEL_PREFIX, c.byokModelPrefix);
assert.equal(m.AUTO_PROFILE_ID, c.autoProfileId);
assert.equal(m.BYOK_EFFORT_MARKER, c.byokEffortMarker);
assert.equal(m.BYOK_PLACEHOLDER_START, c.byokPlaceholderStart);
assert.equal(m.BYOK_PLACEHOLDER_MAX, c.byokPlaceholderMax);
assert.equal(m.BYOK_ORCHESTRATOR_SLOT, c.byokOrchestratorSlot);
assert.equal(m.BYOK_ORCHESTRATOR_MODEL_ID, c.byokOrchestratorModelId);
assert.deepEqual([...m.CANONICAL_EFFORT_ORDER], c.canonicalEffortOrder);
const missing = new Set(c.mjsKnownMissingProviders || []);
const expectedMjsProviders = c.providerOrder.filter((p) => !missing.has(p));
assert.deepEqual([...m.PROVIDER_ORDER], expectedMjsProviders, 'PROVIDER_ORDER drifted beyond known missing providers');

for (const tc of f.modelKeys) {
  const key = m.makeByokModelKey(tc.profileId, tc.rawModelId, tc.effort);
  assert.equal(key, tc.wantKey, 'makeByokModelKey');
  assert.equal(m.parseByokModelEffort(key), tc.wantEffort, 'parseByokModelEffort');
  const parsed = m.parseByokModelKey(key);
  assert.equal(Boolean(parsed), tc.wantOk, 'parseByokModelKey ok');
  const wantPid = tc.profileId || c.autoProfileId;
  assert.equal(parsed[0], wantPid);
  assert.equal(parsed[1], tc.rawModelId);
}

for (const tc of f.efforts.normalize) {
  assert.equal(m.normalizeEffortValue(tc.in), tc.want, 'normalize:' + tc.in);
}
for (const tc of f.efforts.canonicalize) {
  assert.deepEqual(m.canonicalizeEfforts(tc.in), tc.want, 'canonicalize');
}
for (const tc of f.efforts.clamp) {
  assert.equal(
    m.clampEffortForSupported(tc.requested, tc.hasSupported ? tc.supported : null),
    tc.want,
    'clamp:' + tc.requested
  );
}

for (const tc of f.placeholders) {
  assert.equal(m.parsePlaceholderSlot(tc.in), tc.want, 'placeholder:' + tc.in);
}
for (const tc of f.validModelIds) {
  assert.equal(m.isValidModelId(tc.id, { allowSlash: tc.allowSlash }), tc.want, 'validModelId:' + tc.id);
}
for (const tc of f.officialAnthropicUrls) {
  assert.equal(m.isOfficialAnthropicUrl(tc.url), tc.want, 'anthropicUrl:' + tc.url);
}
for (const tc of f.dangerousPropKeys) {
  assert.equal(m.isDangerousPropKey(tc.key), tc.want, 'dangerousKey:' + tc.key);
}
for (const tc of f.openaiChatUrls) {
  assert.equal(m.resolveOpenAiChatUrl(tc.baseUrl, tc.providerId, tc.wireProtocol), tc.want, 'openaiUrl:' + tc.baseUrl);
}
for (const tc of f.anthropicMessagesUrls) {
  assert.equal(m.resolveAnthropicMessagesUrl(tc.baseUrl), tc.want, 'anthropicMsgUrl:' + tc.baseUrl);
}
for (const tc of f.genAiUrls) {
  assert.equal(m.resolveGenAiUrl(tc.baseUrl, tc.modelId, tc.stream), tc.want, 'genAiUrl:' + tc.baseUrl);
}
console.log('MJS_CONTRACT_OK');
`
	cmd := exec.Command(nodeBin, "--input-type=module", "-e", script, fixturePath, mjsPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("MJS contract test failed: %v\noutput:\n%s", err, string(out))
	}
}

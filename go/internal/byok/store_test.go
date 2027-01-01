package byok

import (
	"fmt"
	"strings"
	"testing"
)

func TestDefaultProvidersCatalog(t *testing.T) {
	cfg := BuildDefaultConfig()
	providers, ok := cfg["providers"].(map[string]any)
	if !ok {
		t.Fatalf("providers missing")
	}
	if len(providers) != len(ProviderOrder) || len(ProviderOrder) != 12 {
		t.Fatalf("expected 12 default providers, got %d", len(providers))
	}
	for _, pid := range ProviderOrder {
		p, ok := providers[pid].(map[string]any)
		if !ok {
			t.Fatalf("missing default provider %q", pid)
		}
		models, _ := p["models"].([]any)
		if len(models) == 0 {
			t.Fatalf("provider %q has empty default model list", pid)
		}
	}
}


func TestDefaultReasoningModelsCarryEffortsAndSchemaVersionPreserved(t *testing.T) {
	cfg := BuildDefaultConfig()
	providers, _ := cfg["providers"].(map[string]any)

	// Every reasoning default model must carry supportedEfforts + defaultEffort.
	checked := 0
	for pid, rawProv := range providers {
		prov, _ := rawProv.(map[string]any)
		models, _ := prov["models"].([]any)
		for _, rawM := range models {
			m, _ := rawM.(map[string]any)
			if !asBool(m["supportsThinking"], false) {
				continue
			}
			effs := ExtractCanonicalEfforts(m)
			if len(effs) == 0 {
				t.Fatalf("provider %s model %v missing supportedEfforts", pid, m["modelId"])
			}
			if def, _ := m["defaultEffort"].(string); def == "" {
				t.Fatalf("provider %s model %v missing defaultEffort", pid, m["modelId"])
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatalf("expected at least one reasoning default model checked")
	}

	// Exact live CommandCode preset values.
	ccProv, _ := providers["commandcode"].(map[string]any)
	ccModels, _ := ccProv["models"].([]any)
	wantCC := map[string]string{
		"deepseek/deepseek-v4.1-flash": "none,low,high,max",
		"deepseek/deepseek-v4-pro":     "none,high,max",
		"moonshotai/Kimi-K3.1-Pro":      "low,high,max",
		"z-ai/glm-5.3-flash":            "low,high,max",
		"claude-sonnet-5-5":             "low,medium,high,xhigh,max",
		"gpt-6.2-sol":                   "low,medium,high,xhigh,max",
	}
	if len(ccModels) != len(wantCC) {
		t.Fatalf("commandcode default models = %d, want %d", len(ccModels), len(wantCC))
	}
	for _, rawM := range ccModels {
		m, _ := rawM.(map[string]any)
		id, _ := m["modelId"].(string)
		want, ok := wantCC[id]
		if !ok {
			t.Fatalf("unexpected commandcode default model %q", id)
		}
		if got := strings.Join(ExtractCanonicalEfforts(m), ","); got != want {
			t.Fatalf("commandcode %s efforts = %s, want %s", id, got, want)
		}
	}

	// capabilitiesSchemaVersion survives normalization.
	in := map[string]any{
		"profiles": []any{
			map[string]any{
				"id": "prof_cc_keep", "name": "CommandCode", "providerId": "commandcode",
				"apiKey": "cc-key", "baseUrl": "https://api.commandcode.ai", "wireProtocol": "commandcode",
				"enabled": true, "capabilitiesSchemaVersion": CapabilitiesSchemaVersion,
				"models": []any{map[string]any{"modelId": "deepseek/deepseek-v4.1-flash", "enabled": true}},
			},
		},
	}
	out := MigrateAndNormalizeConfig(in)
	profs, _ := out["profiles"].([]any)
	if len(profs) != 1 {
		t.Fatalf("expected 1 normalized profile, got %+v", out["profiles"])
	}
	prof, _ := profs[0].(map[string]any)
	if v, ok := asInt(prof["capabilitiesSchemaVersion"]); !ok || v != CapabilitiesSchemaVersion {
		t.Fatalf("capabilitiesSchemaVersion after normalize = %v, want %d", prof["capabilitiesSchemaVersion"], CapabilitiesSchemaVersion)
	}
}

func TestPickCheaperTitleModel(t *testing.T) {
	heavy := &ProfileSpec{
		ID:              "prof_or",
		ProviderID:      "openrouter",
		BaseURL:         "https://openrouter.ai/api/v1",
		EnabledModelIDs: []string{"anthropic/claude-opus-4-6", "openai/gpt-4o", "anthropic/claude-haiku-4-5", "google/gemini-2.5-flash"},
	}
	// Heavy model switches to cheapest tier (haiku) and prefers same vendor prefix when tied
	if got := PickCheaperTitleModel(heavy, "anthropic/claude-opus-4-6"); got != "anthropic/claude-haiku-4-5" {
		t.Fatalf("PickCheaperTitleModel heavy = %q, want anthropic/claude-haiku-4-5", got)
	}
	// Already cheap model returns empty
	if got := PickCheaperTitleModel(heavy, "anthropic/claude-haiku-4-5"); got != "" {
		t.Fatalf("PickCheaperTitleModel cheap = %q, want empty", got)
	}
	// Local profiles never switch
	local := &ProfileSpec{
		ID:              LocalHFProfileID,
		ProviderID:      "custom",
		BaseURL:         "http://127.0.0.1:8080/v1",
		EnabledModelIDs: []string{"qwen-72b", "qwen-7b-mini"},
	}
	if got := PickCheaperTitleModel(local, "qwen-72b"); got != "" {
		t.Fatalf("PickCheaperTitleModel local = %q, want empty", got)
	}
}

func TestModelKeysEffortsProtocolsAndURLs(t *testing.T) {
	key := MakeByokModelKey("auto", "deepseek-v4", "EXTRA_HIGH")
	if key != "agy-byok::auto::deepseek-v4::effort=xhigh" {
		t.Fatalf("MakeByokModelKey = %q", key)
	}
	if ParseByokModelEffort(key) != "xhigh" {
		t.Fatalf("ParseByokModelEffort = %q", ParseByokModelEffort(key))
	}
	pid, mid, ok := ParseByokModelKey(key)
	if !ok || pid != "auto" || mid != "deepseek-v4" {
		t.Fatalf("ParseByokModelKey = (%q, %q, %v)", pid, mid, ok)
	}
	if _, _, ok := ParseByokModelKey("gemini-2.5-pro"); ok {
		t.Fatalf("non-BYOK key should not parse")
	}

	// StripEffortSuffix covers bare, prefixed, models/, multi-prefix, agy-byok::, and invalid values.
	stripCases := []struct {
		in    string
		clean string
		eff   string
	}{
		{"deepseek-v4.1-flash::effort=high", "deepseek-v4.1-flash", "high"},
		{"deepseek-v4.1-flash::effort=OFF", "deepseek-v4.1-flash", "none"},
		{"prof_1::deepseek-v4.1-flash::effort=xhigh", "prof_1::deepseek-v4.1-flash", "xhigh"},
		{"models/gemini-2.5-pro::effort=medium", "models/gemini-2.5-pro", "medium"},
		{"agy-byok::auto::deepseek-v4::effort=max", "agy-byok::auto::deepseek-v4", "max"},
		{"deepseek-v4.1-flash", "deepseek-v4.1-flash", ""},
		{"deepseek-v4.1-flash::effort=bogus", "deepseek-v4.1-flash::effort=bogus", ""},
		{"", "", ""},
	}
	for _, tc := range stripCases {
		gotClean, gotEff := StripEffortSuffix(tc.in)
		if gotClean != tc.clean || gotEff != tc.eff {
			t.Fatalf("StripEffortSuffix(%q) = (%q, %q), want (%q, %q)", tc.in, gotClean, gotEff, tc.clean, tc.eff)
		}
	}

	effs := CanonicalizeEfforts([]string{"max", "none", "high", "HIGH"})
	if len(effs) != 3 || effs[0] != "none" || effs[1] != "high" || effs[2] != "max" {
		t.Fatalf("CanonicalizeEfforts = %v", effs)
	}
	if PickDefaultEffort(effs, "") != "high" {
		t.Fatalf("PickDefaultEffort = %q, want high", PickDefaultEffort(effs, ""))
	}
	if FormatEffortDisplayName("none") != "Off" || FormatEffortDisplayName("xhigh") != "Extra High" {
		t.Fatalf("FormatEffortDisplayName mismatch")
	}
	if ClampEffortForSupported("medium", effs, true) != "high" {
		t.Fatalf("ClampEffortForSupported(medium) mismatch")
	}
	if ClampEffortForSupported("high", []string{}, true) != "" {
		t.Fatalf("ClampEffortForSupported(empty) should return empty")
	}
	if ClampEffortForSupported("high", nil, false) != "high" {
		t.Fatalf("ClampEffortForSupported(undeclared) should passthrough")
	}

	// Wire protocol alias normalization
	if NormalizeWireProtocol("google-genai", "custom") != "genai" ||
		NormalizeWireProtocol("gemini", "custom") != "genai" ||
		NormalizeWireProtocol("messages", "custom") != "anthropic" ||
		NormalizeWireProtocol("openai", "custom") != "openai" {
		t.Fatalf("NormalizeWireProtocol alias mismatch")
	}

	// URL builders
	u1, err := ResolveOpenAIChatURL("https://openrouter.ai/api/v1/", "openrouter", "openai")
	if err != nil || u1 != "https://openrouter.ai/api/v1/chat/completions" {
		t.Fatalf("ResolveOpenAIChatURL openrouter = (%q, %v)", u1, err)
	}
	u2, err := ResolveOpenAIChatURL("https://generativelanguage.googleapis.com", "gemini", "genai")
	if err != nil || u2 != "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions" {
		t.Fatalf("ResolveOpenAIChatURL gemini = (%q, %v)", u2, err)
	}
	u3, err := ResolveAnthropicMessagesURL("https://api.anthropic.com/v1")
	if err != nil || u3 != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("ResolveAnthropicMessagesURL official = (%q, %v)", u3, err)
	}
	u4, err := ResolveAnthropicMessagesURL("https://relay.example.com/anthropic")
	if err != nil || u4 != "https://relay.example.com/anthropic/messages" {
		t.Fatalf("ResolveAnthropicMessagesURL relay = (%q, %v)", u4, err)
	}
	u5, err := ResolveGenAIURL("https://generativelanguage.googleapis.com", "gemini-2.5-pro", true)
	if err != nil || u5 != "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse" {
		t.Fatalf("ResolveGenAIURL = (%q, %v)", u5, err)
	}

	// GenAI model ID injection blocked
	for _, bad := range []string{"../../v1/files?pageSize=100#", "foo/bar", "gemini 2.5", "gemini#frag", "gemini:evil"} {
		if _, err := ResolveGenAIURL("https://generativelanguage.googleapis.com", bad, false); err == nil {
			t.Fatalf("expected ResolveGenAIURL to reject %q", bad)
		}
	}

	// Exact Anthropic official hostname check
	if !IsOfficialAnthropicURL("https://api.anthropic.com/v1/messages") {
		t.Fatalf("official Anthropic URL rejected")
	}
	if IsOfficialAnthropicURL("https://evil.example.com/api.anthropic.com/v1/messages") ||
		IsOfficialAnthropicURL("https://api.anthropic.com.evil.example/v1/messages") {
		t.Fatalf("spoofed Anthropic URL accepted")
	}
}

func TestSSRFAndIMDSValidation(t *testing.T) {
	blocked := []struct {
		raw      string
		selfPort int
		wantSub  string
	}{
		{"file:///etc/passwd", 0, "scheme"},
		{"ftp://example.com/v1", 0, "scheme"},
		{"http://169.254.169.254/latest/meta-data", 0, "link-local"},
		{"http://0xa9fea9fe/latest/meta-data", 0, "link-local"},
		{"http://2852039166/latest/meta-data", 0, "link-local"},
		{"http://0251.0376.0251.0376/latest/meta-data", 0, "link-local"},
		{"http://100.100.100.200/latest/meta-data/", 0, "metadata"},
		{"http://[fe80::1]/v1", 0, "link-local"},
		{"http://[febf::1]/v1", 0, "link-local"},
		{"http://[::ffff:169.254.169.254]/latest", 0, "link-local"},
		{"http://[::ffff:100.100.100.200]/latest", 0, "metadata"},
		{"http://[::169.254.169.254]/latest/meta-data/", 0, "link-local"},
		{"http://[::ffff:0:169.254.169.254]/", 0, "link-local"},
		{"http://[64:ff9b::169.254.169.254]/", 0, "link-local"},
		{"http://metadata.google.internal/computeMetadata/v1", 0, "metadata"},
		{"http://metadata.goog/computeMetadata/v1", 0, "metadata"},
		{"http://metadata/latest", 0, "metadata"},
		{"http://instance-data/latest", 0, "metadata"},
		{"http://[fd00:ec2::254]/latest", 0, "metadata"},
		{"http://127.0.0.1:45269/v1", 45269, "self-proxy"},
		{"http://localhost:45269/v1", 45269, "self-proxy"},
		{"http://[::1]:45269/v1", 45269, "self-proxy"},
		{"http://[::ffff:127.0.0.1]:45269/v1", 45269, "self-proxy"},
		{"http://[::127.0.0.1]:45269/v1", 45269, "self-proxy"},
	}

	for _, tc := range blocked {
		_, err := ValidateUpstreamURL(tc.raw, tc.selfPort)
		if err == nil {
			t.Errorf("ValidateUpstreamURL(%q, selfPort=%d) succeeded, expected error containing %q", tc.raw, tc.selfPort, tc.wantSub)
			continue
		}
		if !strings.Contains(strings.ToLower(err.Error()), tc.wantSub) {
			t.Errorf("ValidateUpstreamURL(%q) error = %q, want substring %q", tc.raw, err.Error(), tc.wantSub)
		}
	}

	// Valid local Ollama on non-self port is permitted
	if _, err := ValidateUpstreamURL("http://127.0.0.1:11434/v1", 45269); err != nil {
		t.Fatalf("expected local Ollama URL allowed, got %v", err)
	}
}

func TestSlotAllocationEvictionAndCandidateChain(t *testing.T) {
	dirty := map[string]any{
		"__proto__":               1500,
		"constructor":             1501,
		"prototype":               1502,
		"agy-byok::auto::gpt-4.1": 1503,
	}
	clean := SanitizeSlotMap(dirty)
	if len(clean) != 1 || clean["agy-byok::auto::gpt-4.1"] != 1503 {
		t.Fatalf("SanitizeSlotMap = %+v", clean)
	}
	if _, changed := AllocateStableByokSlot(clean, "__proto__", nil); changed {
		t.Fatalf("dangerous key must not allocate slot")
	}

	slotMap := map[string]int{"agy-byok::auto::pinned": 1505}
	slot1, ch1 := AllocateStableByokSlot(slotMap, "agy-byok::auto::pinned", map[string]bool{"agy-byok::auto::pinned": true})
	if slot1 != 1505 || ch1 {
		t.Fatalf("pinned slot changed unexpectedly: (%d, %v)", slot1, ch1)
	}
	slot2, ch2 := AllocateStableByokSlot(slotMap, "agy-byok::auto::first", map[string]bool{"agy-byok::auto::first": true})
	if slot2 != ByokPlaceholderStart || !ch2 {
		t.Fatalf("first allocation = (%d, %v), want (%d, true)", slot2, ch2, ByokPlaceholderStart)
	}
	fillCount := ByokPlaceholderMax - ByokPlaceholderStart - 2
	for i := 0; i < fillCount; i++ {
		k := fmt.Sprintf("agy-byok::auto::m%d", i)
		AllocateStableByokSlot(slotMap, k, map[string]bool{"agy-byok::auto::pinned": true, k: true})
	}
	if len(slotMap) != ByokPlaceholderMax-ByokPlaceholderStart {
		t.Fatalf("slotMap len = %d, want 150", len(slotMap))
	}
	evicted, _ := AllocateStableByokSlot(slotMap, "agy-byok::auto::newcomer", map[string]bool{"agy-byok::auto::pinned": true})
	if evicted < ByokPlaceholderStart || evicted >= ByokPlaceholderMax {
		t.Fatalf("evicted slot out of range: %d", evicted)
	}
	if slotMap["agy-byok::auto::pinned"] != 1505 {
		t.Fatalf("pinned active slot was evicted!")
	}
	if len(slotMap) != ByokPlaceholderMax-ByokPlaceholderStart {
		t.Fatalf("slotMap len after eviction = %d, want 150", len(slotMap))
	}

	// Candidate failover chain ordering + cross-provider model resolution
	now := int64(1796731200000)
	health := NewAiProfileHealth()
	cfg := MigrateAndNormalizeConfig(map[string]any{
		"enabled":         true,
		"activeProfileId": "p1",
		"autoFailover":    true,
		"profiles": []any{
			map[string]any{"id": "p1", "name": "OR 1", "providerId": "openrouter", "apiKey": "k1", "priority": 0},
			map[string]any{"id": "p2", "name": "OR 2", "providerId": "openrouter", "apiKey": "k2", "priority": 1},
			map[string]any{"id": "p3", "name": "OAI 1", "providerId": "openai", "apiKey": "k3", "priority": 2},
		},
	})
	specs := ExtractSpecs(cfg)
	health.RecordFailure("p1", ClassifyHTTPFailure(429, "rpm limit", "60", 300000, now, nil), now)
	health.RecordFailure("p2", ClassifyHTTPFailure(401, "invalid key", "", 300000, now, nil), now)

	chain := BuildCandidateChain(specs, "p1", "auto", "", true, health, now+1000)
	if len(chain) != 2 || chain[0].ID != "p3" || chain[1].ID != "p1" {
		t.Fatalf("expected chain [p3, p1] excluding hard-blocked p2, got %+v", chain)
	}
	if resolved := ResolveModelForProfile(&specs[2], "google/gemini-2.5-pro-preview", "openrouter", true); resolved != "o4-mini" {
		t.Fatalf("ResolveModelForProfile = %q, want o4-mini", resolved)
	}

	// Exact normalized match wins over earlier shorter/longer substring (gpt-4.1 must not downgrade to gpt-4.1-mini)
	miniProfile := &ProfileSpec{
		ID:              "p-mini",
		EnabledModelIDs: []string{"gpt-4.1-mini", "gpt-4.1"},
		AllModelIDs:     []string{"gpt-4.1-mini", "gpt-4.1"},
	}
	if got := ResolveModelForProfile(miniProfile, "gpt-4.1", "openai", false); got != "gpt-4.1" {
		t.Fatalf("ResolveModelForProfile(gpt-4.1) = %q, want gpt-4.1", got)
	}
	// Boundary-aware IsReasoningModelID rejects unrelated substrings
	if IsReasoningModelID("pro1-mini") || IsReasoningModelID("studio3") {
		t.Fatal("IsReasoningModelID false-positived on unrelated substring")
	}
	if !IsReasoningModelID("o3-mini") || !IsReasoningModelID("openai/o4") {
		t.Fatal("IsReasoningModelID missed valid o-series model IDs")
	}
}

func TestSSRFIPv6EdgeCasesPlaceholderRangeBijectionAndQueryURLs(t *testing.T) {
	// Malformed IPv6, NAT64 /48 local-use, 6to4 IMDS, embedded octal IPv4-in-IPv6, and 0.0.0.0/8 loopback
	blocked := []struct {
		raw      string
		selfPort int
	}{
		{"http://[::ffff:169.254.169.254.]/", 0},
		{"http://[fe80::1::2]/v1", 0},
		{"http://[64:ff9b:1:abcd::169.254.169.254]/", 0},
		{"http://[2002:a9fe:a9fe::1]/latest", 0},
		{"http://[2002:6464:64c8::1]/latest", 0},
		{"http://[::ffff:0251.0376.0251.0376]/latest", 0},
		{"http://0.0.0.1:45269/v1", 45269},
		{"http://[::ffff:0.0.0.2]:45269/v1", 45269},
	}
	for _, tc := range blocked {
		if _, err := ValidateUpstreamURL(tc.raw, tc.selfPort); err == nil {
			t.Errorf("expected ValidateUpstreamURL(%q, %d) to be blocked", tc.raw, tc.selfPort)
		}
	}

	// Out-of-range placeholder slots (> 1650) must return -1 so future Google placeholders pass through
	if slot := ParsePlaceholderSlot("MODEL_PLACEHOLDER_M1700"); slot != -1 {
		t.Fatalf("ParsePlaceholderSlot(M1700) = %d, want -1", slot)
	}
	if slot := ParsePlaceholderSlot("MODEL_PLACEHOLDER_M2500"); slot != -1 {
		t.Fatalf("ParsePlaceholderSlot(M2500) = %d, want -1", slot)
	}
	if slot := ParsePlaceholderSlot("MODEL_PLACEHOLDER_M1650"); slot != ByokOrchestratorSlot {
		t.Fatalf("ParsePlaceholderSlot(M1650) = %d, want %d", slot, ByokOrchestratorSlot)
	}

	// AllocateStableByokSlot preserves 1:1 slot bijection even when all 150 slots are active
	fullMap := make(map[string]int)
	allActive := make(map[string]bool)
	for i := 0; i < ByokPlaceholderMax-ByokPlaceholderStart; i++ {
		k := fmt.Sprintf("agy-byok::auto::full-%03d", i)
		allActive[k] = true
		AllocateStableByokSlot(fullMap, k, allActive)
	}
	allActive["agy-byok::auto::overflow"] = true
	slot, changed := AllocateStableByokSlot(fullMap, "agy-byok::auto::overflow", allActive)
	if !changed || slot != ByokPlaceholderStart {
		t.Fatalf("overflow allocation = (%d, %v), want (%d, true)", slot, changed, ByokPlaceholderStart)
	}
	seenSlots := make(map[int]string)
	for k, s := range fullMap {
		if prev, dup := seenSlots[s]; dup {
			t.Fatalf("duplicate slot %d shared by %q and %q", s, prev, k)
		}
		seenSlots[s] = k
	}

	// Query parameters preserved cleanly when resolving provider URLs
	oaiQ, err := ResolveOpenAIChatURL("https://azure.example.com/openai/deployments/gpt4?api-version=2024-02-01#frag", "custom", "openai")
	if err != nil || oaiQ != "https://azure.example.com/openai/deployments/gpt4/v1/chat/completions?api-version=2024-02-01" {
		t.Fatalf("ResolveOpenAIChatURL with query = (%q, %v)", oaiQ, err)
	}
	anthQ, err := ResolveAnthropicMessagesURL("https://relay.example.com/v1?tenant=abc")
	if err != nil || anthQ != "https://relay.example.com/v1/messages?tenant=abc" {
		t.Fatalf("ResolveAnthropicMessagesURL with query = (%q, %v)", anthQ, err)
	}
	genQ, err := ResolveGenAIURL("https://relay.example.com/v1beta?foo=1", "gemini-2.5-pro", true)
	if err != nil || genQ != "https://relay.example.com/v1beta/models/gemini-2.5-pro:streamGenerateContent?foo=1&alt=sse" {
		t.Fatalf("ResolveGenAIURL with query = (%q, %v)", genQ, err)
	}

	// asInt/asExactInt guard float64 overflow
	if _, ok := asInt(1e30); ok {
		t.Fatalf("asInt(1e30) should return false")
	}
	if _, ok := asExactInt(1e30); ok {
		t.Fatalf("asExactInt(1e30) should return false")
	}
	if _, ok := asInt(-1e30); ok {
		t.Fatalf("asInt(-1e30) should return false")
	}

	// Direct deepCloneMap strips dangerous keys and isolates nested containers
	orig := map[string]any{
		"__proto__": map[string]any{"x": 1},
		"nested":    map[string]any{"list": []any{"a", "b"}},
	}
	cloned := deepCloneMap(orig)
	if _, bad := cloned["__proto__"]; bad {
		t.Fatalf("deepCloneMap did not strip __proto__")
	}
	cloned["nested"].(map[string]any)["list"].([]any)[0] = "mutated"
	if orig["nested"].(map[string]any)["list"].([]any)[0] != "a" {
		t.Fatalf("deepCloneMap aliased nested slice")
	}
}

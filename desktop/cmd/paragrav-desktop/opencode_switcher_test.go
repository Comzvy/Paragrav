//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDesktopByokModelEntriesParity(t *testing.T) {
	dir := t.TempDir()

	// 1. Disabled master flag returns nil
	disabledFile := filepath.Join(dir, "disabled.json")
	if err := os.WriteFile(disabledFile, []byte(`{
		"enabled": false,
		"activeProfileId": "p1",
		"profiles": [{"id":"p1","name":"P1","providerId":"openai","apiKey":"k","enabled":true,"enabledModelIds":["gpt-4o"]}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadDesktopByokModelEntries(disabledFile); len(got) != 0 {
		t.Fatalf("expected empty entries when enabled=false, got %+v", got)
	}

	// 2. Active Pool mode: unprefixed active profile IDs + orchestrator, all wire protocols included
	poolFile := filepath.Join(dir, "pool.json")
	if err := os.WriteFile(poolFile, []byte(`{
		"enabled": true,
		"activeProfileId": "p1",
		"activeProvider": "commandcode",
		"multiProviderMode": false,
		"profiles": [
			{"id":"p1","name":"CommandCode","providerId":"commandcode","apiKey":"cc-key","enabled":true,"enabledModelIds":["cc-model-a"],"allModelIds":["cc-model-a","cc-disabled"]},
			{"id":"p2","name":"Anthropic","providerId":"anthropic","apiKey":"sk-ant","enabled":true,"enabledModelIds":["claude-sonnet"]},
			{"id":"p3","name":"Gemini","providerId":"gemini","apiKey":"g-key","enabled":true,"enabledModelIds":["gemini-2.5-pro"]}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pool := loadDesktopByokModelEntries(poolFile)
	ids := map[string]bool{}
	for _, e := range pool {
		ids[e.ID] = true
	}
	if !ids["gemini-pro-orchestrator-hybrid"] {
		t.Fatalf("expected orchestrator model in pool entries: %+v", pool)
	}
	if !ids["cc-model-a"] || ids["cc-disabled"] || ids["p1::cc-model-a"] {
		t.Fatalf("expected unprefixed enabledModelIds only in Active Pool, got %+v", ids)
	}

	// 3. Combine All mode includes all enabled protocols prefixed with profile ID
	multiFile := filepath.Join(dir, "multi.json")
	if err := os.WriteFile(multiFile, []byte(`{
		"enabled": true,
		"activeProfileId": "p1",
		"multiProviderMode": true,
		"profiles": [
			{"id":"p1","name":"CommandCode","providerId":"commandcode","apiKey":"cc-key","enabled":true,"enabledModelIds":["cc-model-a"]},
			{"id":"p2","name":"Anthropic","providerId":"anthropic","apiKey":"sk-ant","enabled":true,"enabledModelIds":["claude-sonnet"]},
			{"id":"p3","name":"Gemini","providerId":"gemini","apiKey":"g-key","enabled":true,"enabledModelIds":["gemini-2.5-pro"]}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	multi := loadDesktopByokModelEntries(multiFile)
	mids := map[string]bool{}
	for _, e := range multi {
		mids[e.ID] = true
	}
	for _, want := range []string{"gemini-pro-orchestrator-hybrid", "p1::cc-model-a", "p2::claude-sonnet", "p3::gemini-2.5-pro"} {
		if !mids[want] {
			t.Fatalf("expected %q in Combine All entries, got %+v", want, mids)
		}
	}
}

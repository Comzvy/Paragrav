package opencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMergeConfigPreservesUserKeys(t *testing.T) {
	existing := map[string]any{
		"$schema":      "https://opencode.ai/config.json",
		"instructions": "keep-me",
		"mcp":          map[string]any{"my-mcp": map[string]any{"type": "local"}},
		"provider":     map[string]any{"custom": map[string]any{"npm": "@foo/bar"}},
	}
	merged := MergeConfig(
		existing,
		45260,
		45272,
		[]ModelEntry{{ID: "p1::gpt-4o", Name: "OpenAI: gpt-4o"}},
		[]ModelEntry{{ID: "qwen-3b", Name: "Qwen 3B"}},
	)
	if merged["instructions"] != "keep-me" {
		t.Fatalf("expected instructions preserved, got %v", merged["instructions"])
	}
	provs, ok := merged["provider"].(map[string]any)
	if !ok {
		t.Fatalf("provider map missing")
	}
	if _, ok := provs["custom"]; !ok {
		t.Fatalf("custom provider was not preserved")
	}
	byok, ok := provs[ProviderBYOKID].(map[string]any)
	if !ok {
		t.Fatalf("paragrav-byok missing")
	}
	opts := byok["options"].(map[string]any)
	if opts["baseURL"] != "http://127.0.0.1:45260/v1" {
		t.Fatalf("unexpected baseURL: %v", opts["baseURL"])
	}
	if opts["apiKey"] != GatewayTokenText {
		t.Fatalf("expected env reference apiKey, got %v", opts["apiKey"])
	}
	local, ok := provs[ProviderLocalID].(map[string]any)
	if !ok {
		t.Fatalf("paragrav-local missing")
	}
	localOpts := local["options"].(map[string]any)
	if localOpts["baseURL"] != "http://127.0.0.1:45260/v1" || localOpts["apiKey"] != GatewayTokenText {
		t.Fatalf("unexpected local options (expected gateway route): %v", localOpts)
	}
	fallbackMerged := MergeConfig(nil, 0, 45272, nil, []ModelEntry{{ID: "qwen-3b", Name: "Qwen 3B"}})
	fbLocalOpts := fallbackMerged["provider"].(map[string]any)[ProviderLocalID].(map[string]any)["options"].(map[string]any)
	if fbLocalOpts["baseURL"] != "http://127.0.0.1:45272/v1" || fbLocalOpts["apiKey"] != "local" {
		t.Fatalf("unexpected fallback local options: %v", fbLocalOpts)
	}
}

func TestSyncFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, ".config", "opencode", "opencode.json")
	ok, err := SyncFile(ConfigSyncOptions{
		ConfigFile:  cfgFile,
		GatewayPort: 45260,
		LocalAIPort: 45272,
		ByokModels:  []ModelEntry{{ID: "m1", Name: "Model 1"}},
		LocalModels: []ModelEntry{{ID: "loc1", Name: "Local 1"}},
	})
	if err != nil || !ok {
		t.Fatalf("SyncFile failed: ok=%v err=%v", ok, err)
	}
	raw, err := os.ReadFile(cfgFile)
	if err != nil || len(raw) == 0 {
		t.Fatalf("config file not written: %v", err)
	}
}

func TestMergeMCPAndImport(t *testing.T) {
	servers := map[string]any{
		"fs-local": map[string]any{
			"command":  "npx",
			"args":     []any{"-y", "@modelcontextprotocol/server-filesystem", "."},
			"env":      map[string]any{"API_KEY": "secret-val"},
			"disabled": true,
		},
		"remote-api": map[string]any{
			"serverUrl": "https://mcp.example.com/sse",
			"headers":   map[string]any{"Authorization": "Bearer tok"},
		},
		"bad-url": map[string]any{
			"serverUrl": "ftp://not-allowed.example.com",
		},
		"bad id!": map[string]any{
			"command": "echo",
		},
	}

	dir := t.TempDir()
	ocFile := filepath.Join(dir, "opencode.json")
	ok, err := SyncFile(ConfigSyncOptions{
		ConfigFile:  ocFile,
		GatewayPort: 45260,
		LocalAIPort: 45272,
		MCPServers:  servers,
	})
	if err != nil || !ok {
		t.Fatalf("SyncFile with MCP failed: ok=%v err=%v", ok, err)
	}
	raw, err := os.ReadFile(ocFile)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	mcp, ok := parsed["mcp"].(map[string]any)
	if !ok {
		t.Fatalf("expected mcp map in opencode.json")
	}
	local, ok := mcp["fs-local"].(map[string]any)
	if !ok || local["type"] != "local" || local["enabled"] != false {
		t.Fatalf("unexpected local mcp entry: %#v", mcp["fs-local"])
	}
	if _, ok := local["environment"].(map[string]any); !ok {
		t.Fatalf("expected environment map on local mcp entry")
	}
	remote, ok := mcp["remote-api"].(map[string]any)
	if !ok || remote["type"] != "remote" || remote["url"] != "https://mcp.example.com/sse" {
		t.Fatalf("unexpected remote mcp entry: %#v", mcp["remote-api"])
	}
	if _, exists := mcp["bad-url"]; exists {
		t.Fatalf("unsafe mcp url should have been skipped")
	}
	if _, exists := mcp["bad id!"]; exists {
		t.Fatalf("invalid mcp id should have been skipped")
	}

	// Import from OpenCode -> Paragrav mcp_config.json (non-destructive)
	mcpCfg := filepath.Join(dir, "mcp_config.json")
	if err := os.WriteFile(mcpCfg, []byte(`{"mcpServers":{"existing":{"command":"old"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ocCustom := map[string]any{
		"mcp": map[string]any{
			"existing":        map[string]any{"type": "local", "command": []any{"new"}},
			"imported-remote": map[string]any{"type": "remote", "url": "https://example.com/mcp", "headers": map[string]any{"X-Token": "abc"}},
			"imported-local":  map[string]any{"type": "local", "command": []any{"node", "server.js"}, "enabled": false, "environment": map[string]any{"FOO": "bar"}},
			"evil-id/../x":    map[string]any{"type": "local", "command": []any{"sh"}},
			"bad-scheme":      map[string]any{"type": "remote", "url": "javascript:alert(1)"},
		},
	}
	ocCustomBytes, _ := json.Marshal(ocCustom)
	if err := os.WriteFile(ocFile, ocCustomBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := ImportMCPFromOpenCode(ocFile, mcpCfg)
	if err != nil || imported != 2 {
		t.Fatalf("expected 2 imported MCP entries, got %d (err=%v)", imported, err)
	}
	rawMCP, err := os.ReadFile(mcpCfg)
	if err != nil {
		t.Fatal(err)
	}
	var mcpRoot map[string]any
	if err := json.Unmarshal(rawMCP, &mcpRoot); err != nil {
		t.Fatal(err)
	}
	serversOut := mcpRoot["mcpServers"].(map[string]any)
	if serversOut["existing"].(map[string]any)["command"] != "old" {
		t.Fatalf("existing MCP entry was overwritten")
	}
	if serversOut["imported-remote"].(map[string]any)["serverUrl"] != "https://example.com/mcp" {
		t.Fatalf("imported remote entry missing url")
	}
	if serversOut["imported-local"].(map[string]any)["disabled"] != true {
		t.Fatalf("imported local entry should be disabled")
	}
	if _, exists := serversOut["evil-id/../x"]; exists {
		t.Fatalf("rejected evil id should not be imported")
	}
	if _, exists := serversOut["bad-scheme"]; exists {
		t.Fatalf("rejected bad scheme should not be imported")
	}
}

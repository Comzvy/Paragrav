package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agy/internal/byok"
)

func TestMainRunVersionHelpAndErrorCodes(t *testing.T) {
	if code := run([]string{"--version"}); code != 0 {
		t.Fatalf("run(--version) = %d, want 0", code)
	}
	if code := run([]string{"--help"}); code != 0 {
		t.Fatalf("run(--help) = %d, want 0", code)
	}
	if code := run([]string{"unknown-subcommand"}); code == 0 {
		t.Fatalf("run(unknown-subcommand) = 0, want non-zero")
	}
	if code := run([]string{"models", "--nonexistent-flag"}); code == 0 {
		t.Fatalf("run(models --nonexistent-flag) = 0, want non-zero")
	}
}

func TestMainCLIRoundtripViaPackageEntrypoint(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")

	rawCfg := `{"schemaVersion":2,"enabled":false,"activeProfileId":"p1","profiles":[{"id":"p1","name":"Test","providerId":"openai","apiKey":"sk-main-test-secret","baseUrl":"https://api.openai.com/v1","wireProtocol":"openai","enabled":true,"models":[{"modelId":"gpt-4.1","displayName":"GPT-4.1","enabled":true}]}]}`
	var out, errOut bytes.Buffer
	env := byok.CLIEnv{
		Stdin:  strings.NewReader(rawCfg),
		Stdout: &out,
		Stderr: &errOut,
		Getenv: func(string) string { return "" },
	}
	if err := byok.RunCLI(context.Background(), []string{"import", "--enable", "-", "-c", cfgPath}, env); err != nil {
		t.Fatalf("import --enable - failed: %v", err)
	}

	out.Reset()
	errOut.Reset()
	if err := byok.RunCLI(context.Background(), []string{"models", "-c", cfgPath, "--json"}, env); err != nil {
		t.Fatalf("models --json failed: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("invalid models json: %v", err)
	}
	if payload["byokEnabled"] != true || payload["count"].(float64) != 1 {
		t.Fatalf("unexpected models payload: %+v", payload)
	}
}

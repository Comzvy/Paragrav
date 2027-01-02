package byok

import (
	"strings"
	"testing"
)

func TestParseClaudeModelsResponse(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"claude-sonnet-4-5-20250929","display_name":"Claude Sonnet 4.5","max_tokens":200000},
		{"id":"claude-3-5-haiku-latest","display_name":"Claude 3.5 Haiku","max_tokens":200000},
		{"id":"claude-opus-4-20250514","display_name":"Claude Opus 4","max_tokens":200000}
	]}`)
	models := parseClaudeModelsResponse(body)
	if len(models) != 3 {
		t.Fatalf("expected 3 models, got %d", len(models))
	}
	first := models[0].(map[string]any)
	if asString(first["modelId"]) != "claude-sonnet-4-5-20250929" || !asBool(first["supportsThinking"], false) {
		t.Fatalf("unexpected first model: %+v", first)
	}
}

func TestResolveClaudeModelsURL(t *testing.T) {
	got, err := resolveClaudeModelsURL("")
	if err != nil || got != "https://api.anthropic.com/v1/models" {
		t.Fatalf("resolveClaudeModelsURL empty = (%q,%v)", got, err)
	}
	got2, err := resolveClaudeModelsURL("https://api.anthropic.com/v1")
	if err != nil || got2 != "https://api.anthropic.com/v1/models" {
		t.Fatalf("resolveClaudeModelsURL v1 = (%q,%v)", got2, err)
	}
	if _, err := resolveClaudeModelsURL("http://api.anthropic.com/v1"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("expected https error, got %v", err)
	}
}

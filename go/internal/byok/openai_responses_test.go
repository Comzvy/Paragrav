package byok

import (
	"strings"
	"testing"
)

func TestGeminiToOpenAIResponsesRequest(t *testing.T) {
	geminiReq := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []any{map[string]any{"text": "You are helpful."}},
		},
		"contents": []any{
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"text": "Look at this"},
					map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": "AAAA"}},
				},
			},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"functionCall": map[string]any{"name": "read_file", "args": map[string]any{"path": "a.go"}}},
				},
			},
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"functionResponse": map[string]any{"name": "read_file", "response": map[string]any{"ok": true}}},
				},
			},
		},
		"tools": []any{
			map[string]any{
				"functionDeclarations": []any{
					map[string]any{
						"name":        "read_file",
						"description": "Read a file",
						"parameters": map[string]any{
							"type":       "object",
							"properties": map[string]any{"path": map[string]any{"type": "string"}},
						},
					},
				},
			},
		},
		"generationConfig": map[string]any{"maxOutputTokens": 4096},
	}

	out, err := GeminiToOpenAIResponsesRequest(geminiReq, "gpt-5.2", "high", "session-key-123456789012345678901234567890")
	if err != nil {
		t.Fatalf("GeminiToOpenAIResponsesRequest: %v", err)
	}
	if out["stream"] != true || out["store"] != false {
		t.Fatalf("expected stream=true store=false, got stream=%v store=%v", out["stream"], out["store"])
	}
	if !strings.Contains(asString(out["instructions"]), "You are helpful.") {
		t.Fatalf("missing instructions: %q", asString(out["instructions"]))
	}
	tools, _ := out["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("expected 1 flat tool, got %d", len(tools))
	}
	t0 := tools[0].(map[string]any)
	if t0["type"] != "function" || t0["name"] != "read_file" || t0["function"] != nil {
		t.Fatalf("unexpected tool shape: %+v", t0)
	}
	reasoning, _ := out["reasoning"].(map[string]any)
	if reasoning["effort"] != "high" || reasoning["summary"] != "auto" {
		t.Fatalf("unexpected reasoning: %+v", reasoning)
	}
	if out["prompt_cache_key"] != "session-key-12345678901234567890" {
		t.Fatalf("unexpected prompt_cache_key: %v", out["prompt_cache_key"])
	}
}

func TestStreamOpenAIResponsesToGemini(t *testing.T) {
	sse := strings.Join([]string{
		`event: response.reasoning_summary_text.delta`,
		`data: {"type":"response.reasoning_summary_text.delta","delta":"thinking..."}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"Hello "}`,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"world"}`,
		`event: response.output_item.added`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_abc","name":"read_file"}}`,
		`event: response.function_call_arguments.delta`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"path\":"}`,
		`event: response.function_call_arguments.delta`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"\"a.go\"}"}`,
		`event: response.function_call_arguments.done`,
		`data: {"type":"response.function_call_arguments.done","item_id":"fc_1","call_id":"call_abc","name":"read_file","arguments":"{\"path\":\"a.go\"}"}`,
		`event: response.output_item.done`,
		`data: {"type":"response.output_item.done","item":{"id":"fc_1","type":"function_call","call_id":"call_abc","name":"read_file","arguments":"{\"path\":\"a.go\"}"}}`,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":100,"output_tokens":25,"total_tokens":125,"input_tokens_details":{"cached_tokens":40},"output_tokens_details":{"reasoning_tokens":10}}}}`,
		``,
	}, "\n")

	events := make([]map[string]any, 0)
	err := StreamOpenAIResponsesToGemini(strings.NewReader(sse), func(ev map[string]any) error {
		events = append(events, ev)
		return nil
	}, StreamOptions{ApproxPromptTokens: 100})
	if err != nil {
		t.Fatalf("StreamOpenAIResponsesToGemini: %v", err)
	}

	var sawThought, sawText, sawTool bool
	toolCalls := 0
	for _, ev := range events {
		resp, _ := ev["response"].(map[string]any)
		cands, _ := resp["candidates"].([]any)
		if len(cands) > 0 {
			parts := cands[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
			for _, rp := range parts {
				p := rp.(map[string]any)
				if asBool(p["thought"], false) {
					sawThought = true
				}
				if asString(p["text"]) == "Hello " || asString(p["text"]) == "world" {
					sawText = true
				}
				if fc, ok := p["functionCall"].(map[string]any); ok {
					sawTool = true
					toolCalls++
					if asString(fc["name"]) != "read_file" || asString(fc["id"]) != "call_abc" {
						t.Fatalf("unexpected functionCall: %+v", fc)
					}
				}
			}
		}
	}
	if !sawThought || !sawText || !sawTool {
		t.Fatalf("missing events: thought=%v text=%v tool=%v", sawThought, sawText, sawTool)
	}
	if toolCalls != 1 {
		t.Fatalf("expected deduped single tool call emission, got %d", toolCalls)
	}

	collected, err := CollectOpenAIResponsesToGemini(strings.NewReader(sse), StreamOptions{ApproxPromptTokens: 100})
	if err != nil {
		t.Fatalf("CollectOpenAIResponsesToGemini: %v", err)
	}
	resp, _ := collected["response"].(map[string]any)
	if resp == nil {
		t.Fatalf("missing collected response")
	}
	um, _ := resp["usageMetadata"].(map[string]any)
	if um["promptTokenCount"] != 100 || um["candidatesTokenCount"] != 25 || um["cachedContentTokenCount"] != 40 || um["thoughtsTokenCount"] != 10 {
		t.Fatalf("unexpected usageMetadata: %+v", um)
	}
}

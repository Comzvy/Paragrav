package byok

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

type chunkedReader struct {
	data  []byte
	chunk int
	pos   int
}

func (c *chunkedReader) Read(p []byte) (int, error) {
	if c.pos >= len(c.data) {
		return 0, io.EOF
	}
	n := c.chunk
	if n > len(p) {
		n = len(p)
	}
	if c.pos+n > len(c.data) {
		n = len(c.data) - c.pos
	}
	copy(p[:n], c.data[c.pos:c.pos+n])
	c.pos += n
	return n, nil
}

func TestSchemaNormalizationAndPromptTokenEstimation(t *testing.T) {
	if NormalizeJSONSchemaType("OBJECT") != "object" || NormalizeJSONSchemaType("TYPE_UNSPECIFIED") != "string" {
		t.Fatalf("NormalizeJSONSchemaType mismatch")
	}
	poisoned := map[string]any{
		"type":        "OBJECT",
		"nullable":    true,
		"__proto__":   map[string]any{"polluted": true},
		"constructor": map[string]any{"bad": 1},
		"prototype":   map[string]any{"bad": 2},
		"properties": map[string]any{
			"count": map[string]any{"type": "INTEGER", "nullable": false},
		},
	}
	normAny, err := NormalizeSchemaTypes(poisoned, 0)
	if err != nil {
		t.Fatalf("NormalizeSchemaTypes failed: %v", err)
	}
	norm := normAny.(map[string]any)
	if norm["type"] != "object" {
		t.Fatalf("expected type object, got %v", norm["type"])
	}
	if _, ok := norm["nullable"]; ok {
		t.Fatalf("nullable should be stripped")
	}
	for _, badKey := range []string{"__proto__", "constructor", "prototype"} {
		if _, ok := norm[badKey]; ok {
			t.Fatalf("dangerous key %q should be stripped", badKey)
		}
	}
	props := norm["properties"].(map[string]any)
	cnt := props["count"].(map[string]any)
	if cnt["type"] != "integer" {
		t.Fatalf("expected integer, got %v", cnt["type"])
	}
	if _, ok := cnt["nullable"]; ok {
		t.Fatalf("nested nullable should be stripped")
	}

	// Schema depth > 32 rejected
	deep := map[string]any{"type": "STRING"}
	for i := 0; i <= MaxSchemaNestingDepth+2; i++ {
		deep = map[string]any{"type": "OBJECT", "properties": map[string]any{"child": deep}}
	}
	if _, err := NormalizeSchemaTypes(deep, 0); err == nil || !strings.Contains(strings.ToLower(err.Error()), "nesting depth exceeded") {
		t.Fatalf("expected nesting depth error, got %v", err)
	}

	// Base64 image excluded and charged flat 258 vision tokens
	imgReq := map[string]any{
		"contents": []any{
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"text": "Describe this image."},
					map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": strings.Repeat("A", 400_000)}},
				},
			},
		},
	}
	est := EstimateApproxPromptTokens(imgReq)
	if est < 258 || est >= 400 {
		t.Fatalf("EstimateApproxPromptTokens(image) = %d, want ~263", est)
	}
}

func TestOpenAIWireTranslationJSONAndSSE(t *testing.T) {
	geminiReq := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "Be helpful."}}},
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Weather in Tokyo?"}}},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"text": "Thinking...", "thought": true},
					map[string]any{"functionCall": map[string]any{"id": "fc_1", "name": "get_weather", "args": map[string]any{"city": "Tokyo"}}},
				},
			},
			// CloudCode edge case: functionResponse under role:"model" must become role:"tool"
			map[string]any{
				"role":  "model",
				"parts": []any{map[string]any{"functionResponse": map[string]any{"name": "get_weather", "response": map[string]any{"tempC": 22}}}},
			},
		},
		"tools": []any{
			map[string]any{
				"functionDeclarations": []any{
					map[string]any{
						"name":        "get_weather",
						"description": "Get weather",
						"parameters": map[string]any{
							"type":       "OBJECT",
							"properties": map[string]any{"city": map[string]any{"type": "STRING", "nullable": true}},
						},
					},
				},
			},
		},
		"generationConfig": map[string]any{"temperature": 0.2, "topP": 0.9, "maxOutputTokens": 2048, "stopSequences": []any{"END"}},
	}

	oaiReq, err := GeminiToOpenAIRequest(geminiReq, "anthropic/claude-sonnet-4", true, "high", "openrouter")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest failed: %v", err)
	}
	if oaiReq["model"] != "anthropic/claude-sonnet-4" || oaiReq["stream"] != true {
		t.Fatalf("unexpected openrouter model/stream: %+v", oaiReq)
	}
	reasoningObj, ok := oaiReq["reasoning"].(map[string]any)
	if !ok || reasoningObj["effort"] != "high" {
		t.Fatalf("expected openrouter reasoning.effort=high, got %+v", oaiReq["reasoning"])
	}
	msgs := oaiReq["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("expected 4 OpenAI messages, got %d", len(msgs))
	}
	if msgs[0].(map[string]any)["role"] != "system" || msgs[2].(map[string]any)["role"] != "assistant" || msgs[3].(map[string]any)["role"] != "tool" {
		t.Fatalf("unexpected OpenAI message roles: %+v", msgs)
	}
	if msgs[3].(map[string]any)["tool_call_id"] != "fc_1" {
		t.Fatalf("expected tool_call_id fc_1, got %v", msgs[3].(map[string]any)["tool_call_id"])
	}

	// Direct OpenAI uses reasoning_effort
	oaiDirect, err := GeminiToOpenAIRequest(geminiReq, "o3", false, "medium", "openai")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest direct failed: %v", err)
	}
	if oaiDirect["reasoning_effort"] != "medium" {
		t.Fatalf("expected reasoning_effort=medium, got %v", oaiDirect["reasoning_effort"])
	}
	if _, hasR := oaiDirect["reasoning"]; hasR {
		t.Fatalf("direct OpenAI should not have reasoning object")
	}

	// JSON conversion
	ccJSON := ConvertOpenAIJSONToCloudCode(map[string]any{
		"choices": []any{
			map[string]any{
				"finish_reason": "tool_calls",
				"message": map[string]any{
					"reasoning_content": "Need weather.",
					"content":           "Checking...",
					"tool_calls": []any{
						map[string]any{"id": "call_1", "function": map[string]any{"name": "get_weather", "arguments": `{"city":"Tokyo"}`}},
					},
				},
			},
		},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
	}, 0)
	respObj := ccJSON["response"].(map[string]any)
	parts := respObj["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	if parts[0].(map[string]any)["thought"] != true || parts[1].(map[string]any)["text"] != "Checking..." {
		t.Fatalf("unexpected converted parts: %+v", parts)
	}
	fc := parts[2].(map[string]any)["functionCall"].(map[string]any)
	if fc["name"] != "get_weather" || fc["args"].(map[string]any)["city"] != "Tokyo" {
		t.Fatalf("unexpected functionCall: %+v", fc)
	}

	// Chunked SSE conversion (13-byte splits)
	ssePayload :=
		"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Step 1\"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"function\":{\"name\":\"run\",\"arguments\":\"{\\\"x\\\":\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"42}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":8,\"total_tokens\":20}}\n\n" +
			"data: [DONE]\n\n"
	var events []map[string]any
	err = StreamOpenAISSEToCloudCode(&chunkedReader{data: []byte(ssePayload), chunk: 13}, func(ev map[string]any) error {
		events = append(events, ev)
		return nil
	}, StreamOptions{})
	if err != nil {
		t.Fatalf("StreamOpenAISSEToCloudCode failed: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("expected 4 SSE events, got %d", len(events))
	}
	ev2Parts := events[2]["response"].(map[string]any)["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	ev2FC := ev2Parts[0].(map[string]any)["functionCall"].(map[string]any)
	if ev2FC["id"] != "c1" || ev2FC["name"] != "run" {
		t.Fatalf("unexpected streamed tool call: %+v", ev2FC)
	}
	if um := events[3]["response"].(map[string]any)["usageMetadata"].(map[string]any); um["totalTokenCount"] != 20 {
		t.Fatalf("unexpected usageMetadata: %+v", um)
	}

	// Usage deduplication when reasoning + content + finish_reason share one chunk
	comboSSE := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"R\",\"content\":\"C\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":5,\"total_tokens\":25}}\n\ndata: [DONE]\n\n"
	var comboEvents []map[string]any
	if err := StreamOpenAISSEToCloudCode(strings.NewReader(comboSSE), func(ev map[string]any) error {
		comboEvents = append(comboEvents, ev)
		return nil
	}, StreamOptions{}); err != nil {
		t.Fatalf("combo SSE failed: %v", err)
	}
	usageCount := 0
	for _, ev := range comboEvents {
		if _, ok := ev["response"].(map[string]any)["usageMetadata"]; ok {
			usageCount++
		}
	}
	if usageCount != 1 {
		t.Fatalf("usageMetadata emitted %d times, want 1", usageCount)
	}

	// SSE line byte cap enforcement
	oversized := "data: " + strings.Repeat("a", 4096) + "\n\n"
	err = StreamOpenAISSEToCloudCode(strings.NewReader(oversized), func(ev map[string]any) error { return nil }, StreamOptions{MaxLineBytes: 1024})
	if err == nil || !strings.Contains(err.Error(), "SSE line exceeds maximum allowed size") {
		t.Fatalf("expected SSE line cap error, got %v", err)
	}
}

func TestAnthropicAndGenAIWireTranslation(t *testing.T) {
	if MapEffortToAnthropicBudget("high", 64000) != 16384 || MapEffortToAnthropicBudget("max", 8192) != 7168 || MapEffortToAnthropicBudget("none", 64000) != 0 {
		t.Fatalf("MapEffortToAnthropicBudget mismatch")
	}
	if MapEffortToGeminiLevel("minimal") != "LOW" || MapEffortToGeminiLevel("xhigh") != "HIGH" {
		t.Fatalf("MapEffortToGeminiLevel mismatch")
	}

	geminiReq := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "System prompt"}}},
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Hi"}}},
			map[string]any{"role": "model", "parts": []any{
				map[string]any{"functionCall": map[string]any{"id": "fc_tokyo", "name": "search", "args": map[string]any{"q": "tokyo"}}},
				map[string]any{"functionCall": map[string]any{"id": "fc_paris", "name": "search", "args": map[string]any{"q": "paris"}}},
			}},
			map[string]any{"role": "user", "parts": []any{
				map[string]any{"functionResponse": map[string]any{"name": "search", "response": map[string]any{"hits": 3}}},
				map[string]any{"functionResponse": map[string]any{"name": "search", "response": map[string]any{"hits": 5}}},
			}},
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Summarize"}}},
		},
		"generationConfig": map[string]any{"temperature": 0.7, "topP": 0.8, "maxOutputTokens": 4096},
	}

	anthReq, err := GeminiToAnthropicRequest(geminiReq, "claude-sonnet-4-5-20250929", nil, true, "medium")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest failed: %v", err)
	}
	thinking := anthReq["thinking"].(map[string]any)
	if thinking["type"] != "enabled" || thinking["budget_tokens"] != 3072 {
		t.Fatalf("unexpected thinking config: %+v", thinking)
	}
	if _, hasTemp := anthReq["temperature"]; hasTemp {
		t.Fatalf("temperature must be deleted when thinking is enabled")
	}
	if _, hasTopP := anthReq["top_p"]; hasTopP {
		t.Fatalf("top_p must be deleted when thinking is enabled")
	}
	anthMsgs := anthReq["messages"].([]any)
	if len(anthMsgs) != 3 {
		t.Fatalf("consecutive user turns should merge into 3 messages, got %d", len(anthMsgs))
	}
	user2Blocks := anthMsgs[2].(map[string]any)["content"].([]any)
	if user2Blocks[0].(map[string]any)["tool_use_id"] != "fc_tokyo" || user2Blocks[1].(map[string]any)["tool_use_id"] != "fc_paris" {
		t.Fatalf("FIFO parallel tool ID matching failed: %+v", user2Blocks)
	}

	// Anthropic JSON cache summing
	anthJSON := ConvertAnthropicJSONToCloudCode(map[string]any{
		"content":     []any{map[string]any{"type": "text", "text": "Cached reply"}},
		"stop_reason": "end_turn",
		"usage": map[string]any{
			"input_tokens":                5,
			"cache_creation_input_tokens": 2000,
			"cache_read_input_tokens":     80000,
			"output_tokens":               12,
		},
	}, 0)
	um := anthJSON["response"].(map[string]any)["usageMetadata"].(map[string]any)
	if um["promptTokenCount"] != 82005 || um["candidatesTokenCount"] != 12 || um["totalTokenCount"] != 82017 || um["cachedContentTokenCount"] != 80000 {
		t.Fatalf("Anthropic cache usage mismatch: %+v", um)
	}

	// Anthropic SSE EOF tool flush + fallback usage + error event
	anthEofSSE :=
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu_eof\",\"name\":\"lookup\"}}\n\n" +
			"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"k\\\":\\\"v\\\"}\"}}\n\n"
	var eofEvents []map[string]any
	if err := StreamAnthropicSSEToCloudCode(strings.NewReader(anthEofSSE), func(ev map[string]any) error {
		eofEvents = append(eofEvents, ev)
		return nil
	}, StreamOptions{ApproxPromptTokens: 50}); err != nil {
		t.Fatalf("Anthropic EOF flush failed: %v", err)
	}
	if len(eofEvents) != 2 {
		t.Fatalf("expected 2 events (flushed tool + fallback usage), got %d", len(eofEvents))
	}
	rawEv0, _ := json.Marshal(eofEvents[0])
	if !strings.Contains(string(rawEv0), `"tu_eof"`) {
		t.Fatalf("expected flushed tool tu_eof, got %s", string(rawEv0))
	}

	errSSE := "data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"overloaded\"}}\n\n"
	if err := StreamAnthropicSSEToCloudCode(strings.NewReader(errSSE), func(ev map[string]any) error { return nil }, StreamOptions{}); err == nil || !strings.Contains(err.Error(), "overloaded") {
		t.Fatalf("expected overloaded error, got %v", err)
	}

	// GenAI effort + SSE wrap
	genReq := ApplyGenAIThinkingEffort(map[string]any{"contents": []any{}}, "high")
	if genReq["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)["thinkingBudget"] != 16384 {
		t.Fatalf("expected GenAI thinkingBudget=16384, got %+v", genReq)
	}
	genOff := ApplyGenAIThinkingEffort(map[string]any{"contents": []any{}}, "none")
	if genOff["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)["thinkingBudget"] != 0 {
		t.Fatalf("expected GenAI thinkingBudget=0 for none, got %+v", genOff)
	}
	var genEvents []map[string]any
	if err := WrapGenAISSEToCloudCode(strings.NewReader("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]}}]}\n\n"), func(ev map[string]any) error {
		genEvents = append(genEvents, ev)
		return nil
	}, StreamOptions{}); err != nil {
		t.Fatalf("WrapGenAISSEToCloudCode failed: %v", err)
	}
	if len(genEvents) != 1 {
		t.Fatalf("expected 1 GenAI event, got %d", len(genEvents))
	}
}

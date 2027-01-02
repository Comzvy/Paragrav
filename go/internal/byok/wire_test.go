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
			"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"k\\\":\\\"v\\\"}\"}}\n\n" +
			"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n" +
			"data: {\"type\":\"message_stop\"}\n\n"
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
	if err := WrapGenAISSEToCloudCode(strings.NewReader("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]},\"finishReason\":\"STOP\"}]}\n\n"), func(ev map[string]any) error {
		genEvents = append(genEvents, ev)
		return nil
	}, StreamOptions{}); err != nil {
		t.Fatalf("WrapGenAISSEToCloudCode failed: %v", err)
	}
	if len(genEvents) != 1 {
		t.Fatalf("expected 1 GenAI event, got %d", len(genEvents))
	}
}

func TestNormalizeSchemaTypesProto3AndLlamaCppStrictness(t *testing.T) {
	// Reproduces language_server.exe v2.42.0 proto3 JSON where int64 schema keywords
	// (such as #/properties/steps.maxItems = "12") are encoded as JSON strings,
	// plus Gemini-specific flags, proto formats, conflicting bounds, and properties
	// literally named after JSON Schema keywords.
	protoSchema := map[string]any{
		"type":             "OBJECT",
		"nullable":         false,
		"propertyOrdering": []any{"steps", "format", "maxItems"},
		"minProperties":    "1",
		"maxProperties":    "10",
		"properties": map[string]any{
			"steps": map[string]any{
				"type":     "ARRAY",
				"minItems": "1",
				"maxItems": "12",
				"items": map[string]any{
					"type":      "STRING",
					"minLength": "2",
					"maxLength": "256",
					"format":    "enum",
				},
			},
			"badBounds": map[string]any{
				"type":          "ARRAY",
				"minItems":      "10",
				"maxItems":      "3", // conflicts with minItems -> dropped
				"minLength":     "-5",
				"maxLength":     "not-a-number",
				"minProperties": "5.5", // fractional -> dropped
			},
			"numericField": map[string]any{
				"type":             "NUMBER",
				"format":           "double", // proto numeric format -> dropped
				"minimum":          "-10",
				"maximum":          "99.5",
				"exclusiveMinimum": "0",
				"exclusiveMaximum": "100.25",
				"multipleOf":       "0.5",
			},
			"badMultiple": map[string]any{
				"type":       "INTEGER",
				"format":     "int64", // dropped
				"multipleOf": "0",     // must be > 0 -> dropped
				"minimum":    "20",
				"maximum":    "10", // conflicts with minimum -> dropped
			},
			"timestamp": map[string]any{
				"type":   "STRING",
				"format": "date-time", // standard JSON Schema format -> preserved
			},
			// Tool parameters literally named after JSON Schema keywords must NOT be dropped/mangled!
			"nullable": map[string]any{"type": "BOOLEAN"},
			"format":   map[string]any{"type": "STRING"},
			"maxItems": map[string]any{"type": "INTEGER", "format": "int32"},
			"type":     map[string]any{"type": "STRING"},
		},
		"$defs": map[string]any{
			"nullable": map[string]any{
				"type":      "STRING",
				"maxLength": "64",
			},
		},
	}

	oaiReq, err := GeminiToOpenAIRequest(map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "plan"}}},
		},
		"tools": []any{
			map[string]any{
				"functionDeclarations": []any{
					map[string]any{
						"name":        "update_steps",
						"description": "Updates checklist steps",
						"parameters":  protoSchema,
					},
				},
			},
		},
	}, "qwen3-1.7b", false, "", "custom")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest failed: %v", err)
	}

	rawBytes, err := marshalJSONNoEscape(oaiReq)
	if err != nil {
		t.Fatalf("marshalJSONNoEscape failed: %v", err)
	}
	rawJSON := string(rawBytes)
	if !strings.Contains(rawJSON, `"maxItems":12`) || !strings.Contains(rawJSON, `"minItems":1`) {
		t.Fatalf("expected integer maxItems/minItems in serialized tool schema, got: %s", rawJSON)
	}
	if strings.Contains(rawJSON, `"maxItems":"12"`) {
		t.Fatalf("proto3 stringified maxItems leaked into serialized JSON: %s", rawJSON)
	}

	tools := oaiReq["tools"].([]any)
	params := tools[0].(map[string]any)["function"].(map[string]any)["parameters"].(map[string]any)
	if _, has := params["propertyOrdering"]; has {
		t.Fatalf("propertyOrdering must be stripped")
	}
	if params["minProperties"] != int64(1) || params["maxProperties"] != int64(10) {
		t.Fatalf("expected int64 minProperties=1, maxProperties=10, got %#v / %#v", params["minProperties"], params["maxProperties"])
	}

	props := params["properties"].(map[string]any)
	steps := props["steps"].(map[string]any)
	if steps["minItems"] != int64(1) || steps["maxItems"] != int64(12) {
		t.Fatalf("expected steps minItems=1 maxItems=12, got %+v", steps)
	}
	stepItems := steps["items"].(map[string]any)
	if stepItems["minLength"] != int64(2) || stepItems["maxLength"] != int64(256) {
		t.Fatalf("expected stepItems minLength=2 maxLength=256, got %+v", stepItems)
	}
	if _, has := stepItems["format"]; has {
		t.Fatalf("proto format 'enum' must be stripped: %+v", stepItems)
	}

	badBounds := props["badBounds"].(map[string]any)
	if badBounds["minItems"] != int64(10) {
		t.Fatalf("expected badBounds.minItems=10, got %+v", badBounds)
	}
	for _, omitted := range []string{"maxItems", "minLength", "maxLength", "minProperties"} {
		if _, has := badBounds[omitted]; has {
			t.Fatalf("expected invalid/conflicting bound %q omitted, got %+v", omitted, badBounds)
		}
	}

	num := props["numericField"].(map[string]any)
	if _, has := num["format"]; has {
		t.Fatalf("proto format 'double' must be stripped")
	}
	if num["minimum"] != int64(-10) || num["maximum"] != 99.5 || num["exclusiveMinimum"] != int64(0) || num["exclusiveMaximum"] != 100.25 || num["multipleOf"] != 0.5 {
		t.Fatalf("unexpected numeric bounds: %+v", num)
	}

	badMult := props["badMultiple"].(map[string]any)
	if _, has := badMult["format"]; has {
		t.Fatalf("proto format 'int64' must be stripped")
	}
	if _, has := badMult["multipleOf"]; has {
		t.Fatalf("non-positive multipleOf must be stripped: %+v", badMult)
	}
	if _, has := badMult["maximum"]; has {
		t.Fatalf("conflicting maximum < minimum must be stripped: %+v", badMult)
	}

	ts := props["timestamp"].(map[string]any)
	if ts["format"] != "date-time" {
		t.Fatalf("standard JSON Schema format 'date-time' must be preserved, got %+v", ts)
	}

	// Verify properties & $defs named after schema keywords were preserved intact
	for _, propName := range []string{"nullable", "format", "maxItems", "type"} {
		if _, exists := props[propName]; !exists {
			t.Fatalf("property named %q inside properties map was erroneously stripped", propName)
		}
	}
	if _, has := props["maxItems"].(map[string]any)["format"]; has {
		t.Fatalf("proto format 'int32' inside property named 'maxItems' must still be stripped")
	}
	defs := params["$defs"].(map[string]any)
	defNullable, ok := defs["nullable"].(map[string]any)
	if !ok || defNullable["type"] != "string" || defNullable["maxLength"] != int64(64) {
		t.Fatalf("$defs entry named 'nullable' must be preserved and normalized, got %+v", defs)
	}
}

func TestWireHardeningReasoningParamsMixedTurnsInlineErrorsAndCaps(t *testing.T) {
	// 1. Direct OpenAI o3/o4-mini uses max_completion_tokens and omits temperature/top_p
	baseGemini := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Solve"}}},
		},
		"generation_config": map[string]any{
			"temperature":       0.5,
			"top_p":             0.85,
			"max_output_tokens": 4096,
			"stop_sequences":    []any{"DONE"},
		},
	}
	o3Req, err := GeminiToOpenAIRequest(baseGemini, "o3", false, "high", "openai")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest(o3): %v", err)
	}
	if o3Req["max_completion_tokens"] != 4096 {
		t.Fatalf("expected max_completion_tokens=4096 for OpenAI o3, got %+v", o3Req)
	}
	if _, has := o3Req["max_tokens"]; has {
		t.Fatalf("OpenAI o3 must not send max_tokens")
	}
	if _, has := o3Req["temperature"]; has {
		t.Fatalf("OpenAI o3 must not send temperature")
	}
	if _, has := o3Req["top_p"]; has {
		t.Fatalf("OpenAI o3 must not send top_p")
	}
	// Non-reasoning OpenAI gpt-4.1 preserves snake_case generation_config fields
	gptReq, err := GeminiToOpenAIRequest(baseGemini, "gpt-4.1", false, "", "openai")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest(gpt-4.1): %v", err)
	}
	if gptReq["max_tokens"] != 4096 || gptReq["temperature"] != 0.5 || gptReq["top_p"] != 0.85 {
		t.Fatalf("unexpected gpt-4.1 generation_config mapping: %+v", gptReq)
	}

	// 2. GeminiToAnthropicRequest separates tool_use (assistant) and tool_result (user) if mixed in one turn
	mixedTurnReq := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "hi"}}},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"functionCall": map[string]any{"id": "fc_mix", "name": "read", "args": map[string]any{"path": "a"}}},
					map[string]any{"functionResponse": map[string]any{"id": "fc_mix", "name": "read", "response": map[string]any{"ok": true}}},
				},
			},
		},
	}
	anthMixed, err := GeminiToAnthropicRequest(mixedTurnReq, "claude-sonnet-4-5-20250929", nil, false, "")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest mixed: %v", err)
	}
	aMsgs := anthMixed["messages"].([]any)
	if len(aMsgs) != 3 || aMsgs[1].(map[string]any)["role"] != "assistant" || aMsgs[2].(map[string]any)["role"] != "user" {
		t.Fatalf("mixed turn not split cleanly into assistant(tool_use) + user(tool_result): %+v", aMsgs)
	}

	// 3. ConvertOpenAIJSONToCloudCode accepts map[string]any arguments
	ccMapArgs := ConvertOpenAIJSONToCloudCode(map[string]any{
		"choices": []any{
			map[string]any{
				"finish_reason": "tool_calls",
				"message": map[string]any{
					"tool_calls": []any{
						map[string]any{"id": "c1", "function": map[string]any{"name": "run", "arguments": map[string]any{"cmd": "ls"}}},
					},
				},
			},
		},
	}, 0)
	fcParts := ccMapArgs["response"].(map[string]any)["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	if fcParts[0].(map[string]any)["functionCall"].(map[string]any)["args"].(map[string]any)["cmd"] != "ls" {
		t.Fatalf("map arguments not preserved: %+v", fcParts)
	}

	// 4. OpenAI SSE inline error surfaces as error + nil guards
	if err := StreamOpenAISSEToCloudCode(nil, func(map[string]any) error { return nil }, StreamOptions{}); err == nil {
		t.Fatalf("expected error on nil reader")
	}
	if err := StreamOpenAISSEToCloudCode(strings.NewReader(""), nil, StreamOptions{}); err == nil {
		t.Fatalf("expected error on nil emitter")
	}
	oaiErrSSE := "data: {\"error\":{\"message\":\"upstream overloaded\"}}\n\n"
	if err := StreamOpenAISSEToCloudCode(strings.NewReader(oaiErrSSE), func(map[string]any) error { return nil }, StreamOptions{}); err == nil || !strings.Contains(err.Error(), "upstream overloaded") {
		t.Fatalf("expected inline OpenAI SSE error, got %v", err)
	}

	// 5. Anthropic SSE preserves inline content_block.input when no input_json_delta arrives + nil guards
	if err := StreamAnthropicSSEToCloudCode(nil, func(map[string]any) error { return nil }, StreamOptions{}); err == nil {
		t.Fatalf("expected error on nil Anthropic reader")
	}
	if err := WrapGenAISSEToCloudCode(nil, func(map[string]any) error { return nil }, StreamOptions{}); err == nil {
		t.Fatalf("expected error on nil GenAI reader")
	}
	anthInlineSSE := "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu_inline\",\"name\":\"ping\",\"input\":{\"host\":\"local\"}}}\n\n" +
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"data: {\"type\":\"message_stop\"}\n\n"
	var inlineEvs []map[string]any
	if err := StreamAnthropicSSEToCloudCode(strings.NewReader(anthInlineSSE), func(ev map[string]any) error {
		inlineEvs = append(inlineEvs, ev)
		return nil
	}, StreamOptions{}); err != nil {
		t.Fatalf("Anthropic inline input SSE failed: %v", err)
	}
	if len(inlineEvs) != 1 {
		t.Fatalf("expected 1 inline tool event, got %d", len(inlineEvs))
	}
	inlineArgs := inlineEvs[0]["response"].(map[string]any)["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionCall"].(map[string]any)["args"].(map[string]any)
	if inlineArgs["host"] != "local" {
		t.Fatalf("expected inline tool input preserved, got %+v", inlineArgs)
	}

	// 6. ApplyGenAIThinkingEffort normalizes "OFF" and respects snake_case thinking_config
	genOff := ApplyGenAIThinkingEffort(map[string]any{
		"generation_config": map[string]any{
			"thinking_config": map[string]any{},
		},
	}, "OFF")
	tc := genOff["generation_config"].(map[string]any)["thinking_config"].(map[string]any)
	if tc["thinking_budget"] != 0 {
		t.Fatalf("expected thinking_budget=0 for OFF on snake_case config, got %+v", genOff)
	}
}

func TestUpdateStepsReminderConditional(t *testing.T) {
	updateStepsTool := map[string]any{
		"functionDeclarations": []any{
			map[string]any{"name": "update_steps", "description": "Updates checklist steps"},
		},
	}
	otherTool := map[string]any{
		"functionDeclarations": []any{
			map[string]any{"name": "read_file", "description": "Read file"},
		},
	}
	baseReq := func(sysText string, tool any) map[string]any {
		req := map[string]any{
			"contents": []any{
				map[string]any{
					"role":  "user",
					"parts": []any{map[string]any{"text": "hi"}},
				},
			},
		}
		if sysText != "" {
			req["systemInstruction"] = map[string]any{
				"parts": []any{map[string]any{"text": sysText}},
			}
		}
		if tool != nil {
			req["tools"] = []any{tool}
		}
		return req
	}

	// OpenAI: appends reminder when update_steps is declared (with existing systemInstruction)
	oaiReq, err := GeminiToOpenAIRequest(baseReq("You are helpful.", updateStepsTool), "gpt-4o", false, "", "custom")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest failed: %v", err)
	}
	oaiMsgs := oaiReq["messages"].([]any)
	if len(oaiMsgs) == 0 {
		t.Fatalf("expected system message")
	}
	oaiSys := asString(oaiMsgs[0].(map[string]any)["content"])
	if !strings.Contains(oaiSys, updateStepsReminderMarker) || !strings.HasPrefix(oaiSys, "You are helpful.") {
		t.Fatalf("expected reminder appended after system prompt, got %q", oaiSys)
	}

	// OpenAI: injects reminder even without existing systemInstruction
	oaiNoSysReq, err := GeminiToOpenAIRequest(baseReq("", updateStepsTool), "gpt-4o", false, "", "custom")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest(no sys) failed: %v", err)
	}
	oaiNoSysMsgs := oaiNoSysReq["messages"].([]any)
	if len(oaiNoSysMsgs) == 0 || !strings.Contains(asString(oaiNoSysMsgs[0].(map[string]any)["content"]), updateStepsReminderMarker) {
		t.Fatalf("expected synthesized system message with reminder, got %+v", oaiNoSysMsgs)
	}

	// OpenAI: does not add reminder when update_steps is absent or tools empty
	oaiOtherReq, err := GeminiToOpenAIRequest(baseReq("You are helpful.", otherTool), "gpt-4o", false, "", "custom")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest(other tool) failed: %v", err)
	}
	if strings.Contains(asString(oaiOtherReq["messages"].([]any)[0].(map[string]any)["content"]), updateStepsReminderMarker) {
		t.Fatalf("unexpected reminder when update_steps tool absent")
	}
	oaiNoToolsReq, err := GeminiToOpenAIRequest(baseReq("You are helpful.", nil), "gpt-4o", false, "", "custom")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest(no tools) failed: %v", err)
	}
	if strings.Contains(asString(oaiNoToolsReq["messages"].([]any)[0].(map[string]any)["content"]), updateStepsReminderMarker) {
		t.Fatalf("unexpected reminder when tools are empty")
	}

	// OpenAI: idempotent when reminder marker already present
	dupReq, err := GeminiToOpenAIRequest(baseReq("Already set. "+updateStepsReminderMarker, updateStepsTool), "gpt-4o", false, "", "custom")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequest(idempotent) failed: %v", err)
	}
	dupSys := asString(dupReq["messages"].([]any)[0].(map[string]any)["content"])
	if strings.Count(dupSys, updateStepsReminderMarker) != 1 {
		t.Fatalf("expected reminder marker once, got %q", dupSys)
	}

	// Anthropic: appends reminder when update_steps is declared, omits when absent
	anthReq, err := GeminiToAnthropicRequest(baseReq("You are helpful.", updateStepsTool), "claude-3-7-sonnet", nil, false, "")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest failed: %v", err)
	}
	if sysBlocks, ok := anthReq["system"].([]any); !ok || len(sysBlocks) == 0 {
		t.Fatalf("expected Anthropic system block array, got %#v", anthReq["system"])
	} else {
		blk := sysBlocks[0].(map[string]any)
		if !strings.Contains(asString(blk["text"]), updateStepsReminderMarker) {
			t.Fatalf("expected reminder in Anthropic system prompt, got %#v", blk)
		}
		cc, _ := blk["cache_control"].(map[string]any)
		if cc == nil || cc["type"] != "ephemeral" {
			t.Fatalf("expected Anthropic system cache_control ephemeral, got %#v", blk)
		}
	}
	anthOtherReq, err := GeminiToAnthropicRequest(baseReq("You are helpful.", otherTool), "claude-3-7-sonnet", nil, false, "")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest(other tool) failed: %v", err)
	}
	if sysBlocks, ok := anthOtherReq["system"].([]any); ok && len(sysBlocks) > 0 {
		if txt, _ := sysBlocks[0].(map[string]any)["text"].(string); strings.Contains(txt, updateStepsReminderMarker) {
			t.Fatalf("unexpected Anthropic reminder when update_steps absent")
		}
	}
}

func TestPerformanceBottleneckFixes(t *testing.T) {
	// 1. Anthropic adaptive thinking (Claude 4.6+: thinking.type=adaptive + output_config.effort; no budget_tokens)
	profileJSON := map[string]any{
		"models": []any{
			map[string]any{"modelId": "claude-sonnet-4-6", "maxOutputTokens": 16384},
			map[string]any{"modelId": "claude-opus-4-6", "maxOutputTokens": 32768},
			map[string]any{"modelId": "claude-sonnet-4-5-20250929", "maxOutputTokens": 16384},
			map[string]any{"modelId": "claude-opus-4-7", "maxOutputTokens": 64000},
		},
	}
	baseReq := func(maxOut int) map[string]any {
		return map[string]any{
			"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "Sys prompt"}}},
			"contents": []any{
				map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Hello"}}},
				map[string]any{"role": "model", "parts": []any{map[string]any{"text": "Hi"}}},
				map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Next"}}},
			},
			"generationConfig": map[string]any{"maxOutputTokens": maxOut},
			"tools": []any{
				map[string]any{"functionDeclarations": []any{
					map[string]any{"name": "read_file", "description": "Read a file"},
					map[string]any{"name": "write_file", "description": "Write a file"},
				}},
			},
		}
	}
	anthHigh, err := GeminiToAnthropicRequest(baseReq(16384), "claude-sonnet-4-6", profileJSON, false, "high")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest high failed: %v", err)
	}
	think46, _ := anthHigh["thinking"].(map[string]any)
	if think46 == nil || think46["type"] != "adaptive" || think46["budget_tokens"] != nil {
		t.Fatalf("expected adaptive thinking without budget_tokens on claude-sonnet-4-6, got %#v", think46)
	}
	if oc46, _ := anthHigh["output_config"].(map[string]any); oc46 == nil || oc46["effort"] != "high" {
		t.Fatalf("expected output_config.effort=high on claude-sonnet-4-6, got %#v", anthHigh["output_config"])
	}
	anthOpus, err := GeminiToAnthropicRequest(baseReq(16384), "claude-opus-4-6", profileJSON, false, "high")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest opus failed: %v", err)
	}
	if thinkOpus, _ := anthOpus["thinking"].(map[string]any); thinkOpus == nil || thinkOpus["type"] != "adaptive" {
		t.Fatalf("expected adaptive thinking on claude-opus-4-6, got %#v", anthOpus["thinking"])
	}
	// Claude 4.6 clamps xhigh -> high; Claude 4.7 preserves xhigh/max.
	anth47 := baseReq(16384)
	anth47["generationConfig"] = map[string]any{"maxOutputTokens": 16384, "temperature": 0.5}
	anthXHigh47, err := GeminiToAnthropicRequest(anth47, "claude-opus-4-7", profileJSON, false, "xhigh")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest 4.7 xhigh failed: %v", err)
	}
	if oc47, _ := anthXHigh47["output_config"].(map[string]any); oc47 == nil || oc47["effort"] != "xhigh" {
		t.Fatalf("expected claude-opus-4-7 output_config.effort=xhigh, got %#v", anthXHigh47["output_config"])
	}
	if _, hasTemp := anthXHigh47["temperature"]; hasTemp {
		t.Fatalf("temperature must be deleted for adaptive thinking")
	}
	// Legacy Claude 4.5 retains budget_tokens + >= 4096 output headroom.
	anthLegacy, err := GeminiToAnthropicRequest(baseReq(16384), "claude-sonnet-4-5-20250929", profileJSON, false, "high")
	if err != nil {
		t.Fatalf("GeminiToAnthropicRequest legacy failed: %v", err)
	}
	legacyThink, _ := anthLegacy["thinking"].(map[string]any)
	if legacyThink == nil || legacyThink["type"] != "enabled" || asIntDefault(legacyThink["budget_tokens"]) <= 0 {
		t.Fatalf("expected legacy enabled thinking on 4.5, got %#v", legacyThink)
	}
	legacyMax := asIntDefault(anthLegacy["max_tokens"])
	legacyBudget := asIntDefault(legacyThink["budget_tokens"])
	if legacyMax-legacyBudget < 4096 {
		t.Fatalf("expected >=4096 output headroom on legacy 4.5, got budget=%d max_tokens=%d", legacyBudget, legacyMax)
	}

	// 2. Anthropic prompt caching breakpoints: system, last tool, penultimate message (<=4)
	breakpoints := 0
	if sysArr, ok := anthHigh["system"].([]any); ok && len(sysArr) > 0 {
		if cc, _ := sysArr[0].(map[string]any)["cache_control"].(map[string]any); cc != nil && cc["type"] == "ephemeral" {
			breakpoints++
		}
	}
	if toolsArr, ok := anthHigh["tools"].([]any); ok && len(toolsArr) > 0 {
		lastTool := toolsArr[len(toolsArr)-1].(map[string]any)
		if cc, _ := lastTool["cache_control"].(map[string]any); cc != nil && cc["type"] == "ephemeral" {
			breakpoints++
		}
	}
	if msgs, ok := anthHigh["messages"].([]any); ok && len(msgs) >= 2 {
		penBlocks := msgs[len(msgs)-2].(map[string]any)["content"].([]any)
		if len(penBlocks) > 0 {
			if cc, _ := penBlocks[len(penBlocks)-1].(map[string]any)["cache_control"].(map[string]any); cc != nil && cc["type"] == "ephemeral" {
				breakpoints++
			}
		}
	}
	if breakpoints < 2 || breakpoints > 4 {
		t.Fatalf("expected 2-3 Anthropic cache breakpoints, got %d", breakpoints)
	}

	// 3. Anthropic thinking signature & redacted_thinking round-trip across tool turns
	sigSSE := strings.Join([]string{
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Let me check."}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc_123"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"redacted_xyz"}}`,
		`data: {"type":"content_block_stop","index":1}`,
		`data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu_1","name":"read_file","input":{}}}`,
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\"}"}}`,
		`data: {"type":"content_block_stop","index":2}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
		`data: {"type":"message_stop"}`,
	}, "\n\n")
	var evs []map[string]any
	if err := StreamAnthropicSSEToCloudCode(strings.NewReader(sigSSE), func(ev map[string]any) error {
		evs = append(evs, ev)
		return nil
	}, StreamOptions{}); err != nil {
		t.Fatalf("StreamAnthropicSSEToCloudCode sig failed: %v", err)
	}
	var gotSig, gotRedacted bool
	for _, ev := range evs {
		parts := ev["response"].(map[string]any)["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
		for _, rp := range parts {
			p := rp.(map[string]any)
			if p["thoughtSignature"] == "sig_abc_123" {
				gotSig = true
			}
			if p["redactedThinking"] == true && p["thoughtSignature"] == "redacted_xyz" {
				gotRedacted = true
			}
		}
	}
	if !gotSig || !gotRedacted {
		t.Fatalf("expected signature & redacted_thinking captured: sig=%v redacted=%v", gotSig, gotRedacted)
	}
	// Replay back to Anthropic request
	replayReq := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Read"}}},
			map[string]any{"role": "model", "parts": []any{
				map[string]any{"text": "Let me check.", "thought": true, "thoughtSignature": "sig_abc_123"},
				map[string]any{"text": "", "thought": true, "thoughtSignature": "redacted_xyz", "redactedThinking": true},
				map[string]any{"functionCall": map[string]any{"id": "tu_1", "name": "read_file", "args": map[string]any{"path": "a.txt"}}},
			}},
		},
	}
	replayReqOut, err := GeminiToAnthropicRequest(replayReq, "claude-sonnet-4-6", nil, false, "")
	if err != nil {
		t.Fatalf("replay GeminiToAnthropicRequest failed: %v", err)
	}
	replayAsstBlocks := replayReqOut["messages"].([]any)[1].(map[string]any)["content"].([]any)
	if len(replayAsstBlocks) < 3 {
		t.Fatalf("expected thinking + redacted_thinking + tool_use blocks, got %#v", replayAsstBlocks)
	}
	b0 := replayAsstBlocks[0].(map[string]any)
	b1 := replayAsstBlocks[1].(map[string]any)
	if b0["type"] != "thinking" || b0["signature"] != "sig_abc_123" || b1["type"] != "redacted_thinking" || b1["data"] != "redacted_xyz" {
		t.Fatalf("unexpected replayed thinking blocks: %#v %#v", b0, b1)
	}

	// 4. OpenAI reasoning_content replay for DeepSeek/OpenRouter vs omission for direct OpenAI
	thoughtTurnReq := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Solve"}}},
			map[string]any{"role": "model", "parts": []any{
				map[string]any{"text": "step 1 reasoning", "thought": true},
				map[string]any{"functionCall": map[string]any{"id": "c1", "name": "read", "args": map[string]any{"p": "a"}}},
			}},
		},
	}
	orReq, err := GeminiToOpenAIRequest(thoughtTurnReq, "deepseek/deepseek-v4.1-flash", false, "high", "openrouter")
	if err != nil {
		t.Fatalf("openrouter request failed: %v", err)
	}
	orAsst := orReq["messages"].([]any)[1].(map[string]any)
	if orAsst["reasoning_content"] != "step 1 reasoning" {
		t.Fatalf("expected reasoning_content replayed on openrouter/deepseek, got %#v", orAsst)
	}
	oaiReq, err := GeminiToOpenAIRequest(thoughtTurnReq, "o3-mini", false, "high", "openai")
	if err != nil {
		t.Fatalf("direct openai request failed: %v", err)
	}
	oaiAsst := oaiReq["messages"].([]any)[1].(map[string]any)
	if _, has := oaiAsst["reasoning_content"]; has {
		t.Fatalf("direct openai must not send reasoning_content: %#v", oaiAsst)
	}

	// 5. OpenAI gpt-5 uses max_completion_tokens, strips temperature/top_p, omits reasoning_effort:"none" on strict models
	gpt5Req := map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "Hi"}}}},
		"generationConfig": map[string]any{"maxOutputTokens": 4096, "temperature": 0.7, "topP": 0.9},
	}
	gpt5Out, err := GeminiToOpenAIRequest(gpt5Req, "gpt-5", false, "none", "openai")
	if err != nil {
		t.Fatalf("gpt-5 req failed: %v", err)
	}
	if gpt5Out["max_completion_tokens"] != 4096 || gpt5Out["max_tokens"] != nil || gpt5Out["temperature"] != nil || gpt5Out["reasoning_effort"] != nil {
		t.Fatalf("unexpected gpt-5 request: %#v", gpt5Out)
	}
	o3NoneOut, err := GeminiToOpenAIRequest(gpt5Req, "o3", false, "none", "openai")
	if err != nil {
		t.Fatalf("o3 none req failed: %v", err)
	}
	if _, has := o3NoneOut["reasoning_effort"]; has {
		t.Fatalf("o3 must omit reasoning_effort when none: %#v", o3NoneOut)
	}

	// 6. ApplyGenAIThinkingEffortForModel for Gemini 3 and Gemini 2.5 Pro
	g3 := ApplyGenAIThinkingEffortForModel(map[string]any{"contents": []any{}}, "high", "gemini-3-pro-preview")
	g3Think := g3["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)
	if g3Think["thinkingLevel"] != "HIGH" || g3Think["thinkingBudget"] != nil {
		t.Fatalf("expected Gemini 3 thinkingLevel=HIGH, got %#v", g3Think)
	}
	g25 := ApplyGenAIThinkingEffortForModel(map[string]any{"contents": []any{}}, "none", "gemini-2.5-pro")
	g25Think := g25["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)
	if g25Think["thinkingBudget"] != 128 {
		t.Fatalf("expected Gemini 2.5 Pro none thinkingBudget=128, got %#v", g25Think)
	}

	// 7. toolConfig/responseMimeType/fileData/functionResponse.name + malformed tool-call JSON
	richReq := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{
				map[string]any{"text": "Read doc"},
				map[string]any{"fileData": map[string]any{"fileUri": "gs://bucket/file.pdf", "mimeType": "application/pdf"}},
			}},
			map[string]any{"role": "model", "parts": []any{map[string]any{"functionCall": map[string]any{"id": "c1", "name": "read_file", "args": map[string]any{}}}}},
			map[string]any{"role": "user", "parts": []any{map[string]any{"functionResponse": map[string]any{"id": "c1", "name": "read_file", "response": map[string]any{"ok": true}}}}},
		},
		"toolConfig":       map[string]any{"functionCallingConfig": map[string]any{"mode": "ANY", "allowedFunctionNames": []any{"read_file"}}},
		"generationConfig": map[string]any{"responseMimeType": "application/json"},
	}
	richOut, err := GeminiToOpenAIRequest(richReq, "gpt-4o", false, "", "openai")
	if err != nil {
		t.Fatalf("rich request failed: %v", err)
	}
	if richOut["tool_choice"] == nil || richOut["response_format"] == nil {
		t.Fatalf("expected tool_choice and response_format translated: %#v", richOut)
	}
	foundFileNote := false
	foundToolName := false
	for _, rawM := range richOut["messages"].([]any) {
		m := rawM.(map[string]any)
		if m["role"] == "tool" && m["name"] == "read_file" {
			foundToolName = true
		}
		if s, ok := m["content"].(string); ok && strings.Contains(s, "gs://bucket/file.pdf") {
			foundFileNote = true
		}
	}
	if !foundFileNote || !foundToolName {
		t.Fatalf("expected fileData note and tool message name, file=%v name=%v msgs=%#v", foundFileNote, foundToolName, richOut["messages"])
	}

	// 8. OpenRouter disablePromptCaching: true omits cache_control breakpoints via WithProfile
	orCacheReq := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "Cached sys"}}},
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "u1"}}},
			map[string]any{"role": "model", "parts": []any{map[string]any{"text": "a1"}}},
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "u2"}}},
		},
	}
	orCached, err := GeminiToOpenAIRequestWithProfile(orCacheReq, "anthropic/claude-sonnet-4-6", nil, false, "", "openrouter")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequestWithProfile cached failed: %v", err)
	}
	orCachedSys := orCached["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)
	if orCachedSys["cache_control"] == nil {
		t.Fatalf("expected cache_control on OpenRouter Anthropic model when caching enabled")
	}
	orDisabled, err := GeminiToOpenAIRequestWithProfile(orCacheReq, "anthropic/claude-sonnet-4-6", map[string]any{"disablePromptCaching": true}, false, "", "openrouter")
	if err != nil {
		t.Fatalf("GeminiToOpenAIRequestWithProfile disabled failed: %v", err)
	}
	if orSysStr, ok := orDisabled["messages"].([]any)[0].(map[string]any)["content"].(string); !ok || orSysStr == "" {
		t.Fatalf("expected plain string system content when disablePromptCaching=true, got %#v", orDisabled["messages"].([]any)[0])
	}
	orDisMsgs := orDisabled["messages"].([]any)
	if penBlocks, ok := orDisMsgs[len(orDisMsgs)-2].(map[string]any)["content"].([]any); ok {
		for _, rb := range penBlocks {
			if b, ok := rb.(map[string]any); ok && b["cache_control"] != nil {
				t.Fatalf("unexpected cache_control when disablePromptCaching=true: %#v", b)
			}
		}
	}

	// 9. Claude adaptive thinking classification sanity check
	if IsAnthropicAdaptiveThinkingModel("claude-sonnet-4-6") != true || IsAnthropicAdaptiveThinkingModel("claude-opus-4-7") != true ||
		IsAnthropicAdaptiveThinkingModel("claude-sonnet-4-5-20250929") != false || IsAnthropicAdaptiveThinkingModel("claude-3-7-sonnet") != false {
		t.Fatalf("unexpected adaptive thinking model classification")
	}

	malformedOAI := ConvertOpenAIJSONToCloudCode(map[string]any{
		"choices": []any{map[string]any{
			"finish_reason": "tool_calls",
			"message": map[string]any{"tool_calls": []any{
				map[string]any{"id": "c_bad", "function": map[string]any{"name": "read_file", "arguments": "{not json"}},
			}},
		}},
	}, 0)
	malParts := malformedOAI["response"].(map[string]any)["candidates"].([]any)[0].(map[string]any)["content"].(map[string]any)["parts"].([]any)
	if len(malParts) != 1 {
		t.Fatalf("expected 1 warning part instead of bogus functionCall, got %#v", malParts)
	}
	if malParts[0].(map[string]any)["functionCall"] != nil || !strings.Contains(asString(malParts[0].(map[string]any)["text"]), "malformed tool call") {
		t.Fatalf("expected malformed tool warning part, got %#v", malParts[0])
	}
}

func asIntDefault(v any) int {
	n, _ := asInt(v)
	return n
}

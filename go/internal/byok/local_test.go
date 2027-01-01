package byok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolveCatalogMaxTokensAndInjectLocalProfile(t *testing.T) {
	// Small/local models must be floored >= 131072 so language_server.exe
	// MaxTokenLimit = maxTokens - 40000 is strictly positive.
	cases := []struct {
		raw      int
		local    bool
		compact  bool
		expected int
	}{
		{16384, true, true, CompactLocalCatalogMaxTokensFloor},
		{8192, true, true, CompactLocalCatalogMaxTokensFloor},
		{0, true, true, CompactLocalCatalogMaxTokensFloor},
		{32768, false, false, CompactLocalCatalogMaxTokensFloor}, // defensive EVERGREEN floor (< 65536)
		{65536, false, false, 65536},
		{128000, false, false, 128000},
		{200000, true, true, 200000},
	}
	for _, tc := range cases {
		got := ResolveCatalogMaxTokens(tc.raw, tc.local, tc.compact)
		if got != tc.expected {
			t.Fatalf("ResolveCatalogMaxTokens(%d, %v, %v) = %d, want %d", tc.raw, tc.local, tc.compact, got, tc.expected)
		}
		if got-40000 <= 0 {
			t.Fatalf("ResolveCatalogMaxTokens(%d, %v, %v) = %d would yield non-positive MaxTokenLimit", tc.raw, tc.local, tc.compact, got)
		}
	}

	// Simulate an existing on-disk byok-config.json (without explicit managedLocalLlm / compactLocalPrompt flags)
	// matching the user's real Qwen3 1.7B profile.
	cfg := MigrateAndNormalizeConfig(map[string]any{
		"schemaVersion":     2,
		"enabled":           true,
		"multiProviderMode": false,
		"activeProfileId":   LocalHFProfileID,
		"profiles": []any{
			map[string]any{
				"id":           LocalHFProfileID,
				"name":         "Local (llama.cpp)",
				"providerId":   "custom",
				"apiKey":       "",
				"baseUrl":      "http://127.0.0.1:45272/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"models": []any{
					map[string]any{
						"modelId":          "qwen3-1.7b-q4_k_m",
						"displayName":      "Qwen3 1.7B",
						"supportsThinking": true,
						"enabled":          true,
						"maxTokens":        16384,
						"maxOutputTokens":  4096,
					},
				},
			},
		},
	})

	root := map[string]any{
		"models":          map[string]any{},
		"agentModelSorts": []any{},
	}
	slotMap := map[string]int{}
	var rt CatalogRuntimeState
	InjectHybridModelsIntoCatalog(root, cfg, slotMap, NewAiProfileHealth(), &rt, time.Now().UnixMilli())

	modelsObj := root["models"].(map[string]any)
	entry, ok := modelsObj["agy-byok::auto::qwen3-1.7b-q4_k_m"].(map[string]any)
	if !ok {
		t.Fatalf("expected injected local Qwen3 entry, got keys: %+v", modelsObj)
	}
	if entry["maxTokens"] != CompactLocalCatalogMaxTokensFloor {
		t.Fatalf("expected catalog maxTokens=%d, got %v", CompactLocalCatalogMaxTokensFloor, entry["maxTokens"])
	}
	if entry["maxOutputTokens"] != 4096 {
		t.Fatalf("expected catalog maxOutputTokens=4096, got %v", entry["maxOutputTokens"])
	}
	if entry["supportsImages"] != false {
		t.Fatalf("expected local text-only model supportsImages=false, got %v", entry["supportsImages"])
	}
	if entry["tagTitle"] != "Local" {
		t.Fatalf("expected tagTitle=Local, got %v", entry["tagTitle"])
	}
	mimes := entry["supportedMimeTypes"].(map[string]any)
	if !asBool(mimes["text/plain"], false) || asBool(mimes["image/png"], false) {
		t.Fatalf("expected text-only supportedMimeTypes, got %+v", mimes)
	}

	// Verify MigrateAndNormalizeConfig preserves optional local metadata flags when present.
	withFlags := MigrateAndNormalizeConfig(map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": LocalHFProfileID,
		"profiles": []any{
			map[string]any{
				"id":                 LocalHFProfileID,
				"name":               "Local (llama.cpp)",
				"providerId":         "custom",
				"baseUrl":            "http://127.0.0.1:45272/v1",
				"wireProtocol":       "openai",
				"enabled":            true,
				"managedLocalLlm":    true,
				"compactLocalPrompt": false,
				"maxLocalTools":      12,
				"models":             []any{map[string]any{"modelId": "qwen3-1.7b", "enabled": true, "maxTokens": 16384}},
			},
		},
	})
	specs := ExtractSpecs(withFlags)
	if len(specs) != 1 || !IsManagedLocalProfile(&specs[0]) || ShouldCompactLocalPrompt(&specs[0]) || ResolveMaxLocalTools(&specs[0]) != 12 {
		t.Fatalf("local profile metadata flags not preserved: %+v", specs)
	}
}

func TestStripUnsupportedMediaAndSanitizeOpenAIMessages(t *testing.T) {
	req := map[string]any{
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "Describe this"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
				},
			},
			// Orphan tool message (must be dropped)
			map[string]any{"role": "tool", "tool_call_id": "orphan_1", "content": "ignored"},
			// Assistant with dangling tool_call and invalid arguments JSON
			map[string]any{
				"role": "assistant",
				"tool_calls": []any{
					map[string]any{
						"id":       "call_1",
						"type":     "function",
						"function": map[string]any{"name": "read_file", "arguments": "not-json"},
					},
				},
			},
			map[string]any{"role": "user", "content": "Next turn"},
		},
	}

	StripUnsupportedMediaForTextOnlyModel(req)
	SanitizeOpenAIMessages(req)

	msgs := req["messages"].([]any)
	// Expected order: user (text+note), assistant(call_1), synthetic tool(call_1), user("Next turn")
	if len(msgs) != 4 {
		t.Fatalf("expected 4 sanitized messages, got %d: %+v", len(msgs), msgs)
	}
	user0 := msgs[0].(map[string]any)["content"].(string)
	if !strings.Contains(user0, "Describe this") || !strings.Contains(user0, omittedMediaNote) {
		t.Fatalf("unexpected media-stripped user content: %q", user0)
	}
	asst := msgs[1].(map[string]any)
	tc := asst["tool_calls"].([]any)[0].(map[string]any)
	if tc["function"].(map[string]any)["arguments"] != "{}" {
		t.Fatalf("expected normalized arguments '{}', got %v", tc["function"].(map[string]any)["arguments"])
	}
	synthTool := msgs[2].(map[string]any)
	if synthTool["role"] != "tool" || synthTool["tool_call_id"] != "call_1" {
		t.Fatalf("expected synthetic tool response for dangling call_1, got %+v", synthTool)
	}
}

func TestCompactOpenAIRequestForLocal(t *testing.T) {
	heavySystem := "You are an assistant.\n" +
		"<skills>" + strings.Repeat("skill-doc ", 500) + "</skills>\n" +
		"<featured_plugins>" + strings.Repeat("plugin-doc ", 500) + "</featured_plugins>\n" +
		"<artifacts>" + strings.Repeat("artifact-doc ", 400) + "</artifacts>\n" +
		"Keep this core rule."

	tools := make([]any, 0, 40)
	for i := 0; i < 37; i++ {
		tools = append(tools, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        fmt.Sprintf("misc_tool_%d", i),
				"description": strings.Repeat("verbose description ", 20),
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string", "description": strings.Repeat("param ", 40)}}},
			},
		})
	}
	tools = append(tools,
		map[string]any{"type": "function", "function": map[string]any{"name": "read_file", "description": "Reads a file"}},
		map[string]any{"type": "function", "function": map[string]any{"name": "edit_file", "description": "Edits a file"}},
		map[string]any{"type": "function", "function": map[string]any{"name": "run_command", "description": "Runs shell command"}},
	)

	messages := []any{
		map[string]any{"role": "system", "content": heavySystem},
	}
	for i := 0; i < 6; i++ {
		messages = append(messages,
			map[string]any{"role": "user", "content": fmt.Sprintf("Old question %d: %s", i, strings.Repeat("history ", 300))},
			map[string]any{"role": "assistant", "content": fmt.Sprintf("Old answer %d: %s", i, strings.Repeat("reply ", 300))},
		)
	}
	finalUser := strings.Repeat("workspace context blob ", 800) + "\n<USER_REQUEST>Explain Qwen3 quantization.</USER_REQUEST>"
	messages = append(messages, map[string]any{"role": "user", "content": finalUser})

	req := map[string]any{
		"model":      "qwen3-1.7b",
		"max_tokens": 16384,
		"messages":   messages,
		"tools":      tools,
	}

	CompactOpenAIRequestForLocal(req, 16, 4096)

	outMsgs := req["messages"].([]any)
	sysContent := outMsgs[0].(map[string]any)["content"].(string)
	if strings.Contains(sysContent, "<skills>") || strings.Contains(sysContent, "<featured_plugins>") || strings.Contains(sysContent, "<artifacts>") {
		t.Fatalf("heavy XML tags were not stripped from system prompt: %q", sysContent)
	}
	if !strings.Contains(sysContent, "Keep this core rule.") {
		t.Fatalf("core system instruction lost: %q", sysContent)
	}

	if outTools, ok := req["tools"].([]any); ok {
		if len(outTools) > 16 {
			t.Fatalf("expected tools capped <= 16, got %d", len(outTools))
		}
		if len(outTools) > 0 {
			firstName := outTools[0].(map[string]any)["function"].(map[string]any)["name"].(string)
			if !isPriorityLocalTool(firstName) {
				t.Fatalf("expected priority tool first, got %q", firstName)
			}
		}
	}

	lastMsg := outMsgs[len(outMsgs)-1].(map[string]any)
	if lastMsg["role"] != "user" || !strings.Contains(lastMsg["content"].(string), "<USER_REQUEST>Explain Qwen3 quantization.</USER_REQUEST>") {
		t.Fatalf("final <USER_REQUEST> was not preserved: %+v", lastMsg)
	}

	maxTok, _ := asInt(req["max_tokens"])
	if maxTok <= 0 || maxTok >= 4096 {
		t.Fatalf("expected max_tokens clamped below n_ctx=4096, got %d", maxTok)
	}
}

func TestParseContextOverflowAndRetryBudget(t *testing.T) {
	info1 := ParseContextOverflowError(http.StatusBadRequest, `{"error":{"type":"exceed_context_size_error","n_ctx":8192,"n_prompt_tokens":10400}}`)
	if info1 == nil || info1.NCtx != 8192 || info1.NPromptTokens != 10400 {
		t.Fatalf("failed parsing JSON context overflow: %+v", info1)
	}
	info2 := ParseContextOverflowError(http.StatusBadRequest, `request (9200 tokens) exceeds the available context size (8192 tokens)`)
	if info2 == nil || info2.NCtx != 8192 || info2.NPromptTokens != 9200 {
		t.Fatalf("failed parsing plaintext context overflow: %+v", info2)
	}
	if ParseContextOverflowError(http.StatusInternalServerError, `exceed_context_size_error`) != nil {
		t.Fatalf("non-400 status should not parse as context overflow")
	}

	tighter := ComputeTighterRetryContextBudget(info1, 8192)
	if tighter < 1024 || tighter >= 8192-256 {
		t.Fatalf("unexpected tighter retry budget: %d", tighter)
	}
}

func TestHybridProxyLocalEndToEndAutoStartPropsCompactionAndOverflowRetry(t *testing.T) {
	var mu sync.Mutex
	var events []string
	var callBodies []string
	ensureErr := error(nil)
	chatAttempts := 0
	propsProbed := 0

	mockLlama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		events = append(events, r.Method+" "+r.URL.Path)
		mu.Unlock()

		if r.URL.Path == "/props" {
			mu.Lock()
			propsProbed++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"default_generation_settings":{"n_ctx":4096}}`))
			return
		}
		if r.URL.Path == "/v1/chat/completions" {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			chatAttempts++
			attempt := chatAttempts
			callBodies = append(callBodies, string(raw))
			mu.Unlock()

			var parsed map[string]any
			_ = json.Unmarshal(raw, &parsed)
			if attempt == 1 {
				// Verify initial compaction + image stripping + max_tokens clamp ran before first send.
				if strings.Contains(string(raw), "data:image/png") || strings.Contains(string(raw), "<skills>") {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":{"message":"expected image and skills stripped on attempt 1"}}`))
					return
				}
				if mt, _ := asInt(parsed["max_tokens"]); mt <= 0 || mt > 4096 {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(fmt.Sprintf(`{"error":{"message":"max_tokens not clamped: %d"}}`, mt)))
					return
				}
				// Trigger 1x adaptive overflow retry!
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"type":"exceed_context_size_error","message":"request (4500 tokens) exceeds the available context size (4096 tokens)","n_ctx":4096,"n_prompt_tokens":4500}}`))
				return
			}

			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Local Qwen3 OK\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockLlama.Close()

	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{},"agentModelSorts":[]}`))
	}))
	defer mockGoogle.Close()

	cfgPath := filepath.Join(t.TempDir(), "byok-config.json")
	initCfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": LocalHFProfileID,
		"profiles": []any{
			map[string]any{
				"id":           LocalHFProfileID,
				"name":         "Local (llama.cpp)",
				"providerId":   "custom",
				"apiKey":       "",
				"baseUrl":      mockLlama.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"models": []any{
					map[string]any{
						"modelId":          "qwen3-1.7b",
						"displayName":      "Qwen3 1.7B",
						"supportsThinking": true,
						"enabled":          true,
						"maxTokens":        16384,
						"maxOutputTokens":  4096,
					},
				},
			},
		},
	}
	if _, err := SaveStoredState(cfgPath, initCfg, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState: %v", err)
	}

	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:           "127.0.0.1",
		Port:           0,
		ServiceName:    ServiceDesktop,
		ConfigPath:     cfgPath,
		CloudCodeHosts: []string{mockGoogle.URL},
		Logger:         &silentLogger{},
		EnsureLocalModel: func(ctx context.Context, modelID string) error {
			mu.Lock()
			events = append(events, "ensure:"+modelID)
			ret := ensureErr
			mu.Unlock()
			return ret
		},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proxy.Stop(250 * time.Millisecond)

	client := testAuthedClient(proxy)

	// 1. /v1internal:countTokens returns compacted estimate for local profile
	hugePrompt := map[string]any{
		"model": "agy-byok::auto::qwen3-1.7b",
		"request": map[string]any{
			"systemInstruction": map[string]any{
				"parts": []any{map[string]any{"text": "Core.\n<skills>" + strings.Repeat("skill ", 8000) + "</skills>"}},
			},
			"contents": []any{
				map[string]any{"role": "user", "parts": []any{map[string]any{"text": "hi"}}},
			},
		},
	}
	ctBytes, _ := json.Marshal(hugePrompt)
	ctResp, err := client.Post(info.CloudCodeURL+"/v1internal:countTokens", "application/json", strings.NewReader(string(ctBytes)))
	if err != nil {
		t.Fatalf("countTokens: %v", err)
	}
	ctBody, _ := io.ReadAll(ctResp.Body)
	_ = ctResp.Body.Close()
	var ctOut map[string]any
	_ = json.Unmarshal(ctBody, &ctOut)
	totalTok, _ := asInt(ctOut["totalTokens"])
	if ctResp.StatusCode != 200 || totalTok <= 0 || totalTok > 2000 {
		t.Fatalf("expected compacted countTokens well under raw size, got status=%d totalTokens=%d body=%s", ctResp.StatusCode, totalTok, string(ctBody))
	}

	// 2. /v1internal:streamGenerateContent runs ensure -> /props -> compact -> 400 overflow retry -> 200 SSE
	streamReq := map[string]any{
		"model": "agy-byok::auto::qwen3-1.7b",
		"request": map[string]any{
			"systemInstruction": map[string]any{
				"parts": []any{map[string]any{"text": "System core.\n<skills>" + strings.Repeat("skill ", 1000) + "</skills>"}},
			},
			"generationConfig": map[string]any{"maxOutputTokens": 16384},
			"contents": []any{
				map[string]any{
					"role": "user",
					"parts": []any{
						map[string]any{"text": strings.Repeat("long history ", 400) + "\n<USER_REQUEST>Say hello.</USER_REQUEST>"},
						map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": "AAAA"}},
					},
				},
			},
		},
	}
	srBytes, _ := json.Marshal(streamReq)
	srResp, err := client.Post(info.CloudCodeURL+"/v1internal:streamGenerateContent?alt=sse", "application/json", strings.NewReader(string(srBytes)))
	if err != nil {
		t.Fatalf("streamGenerateContent: %v", err)
	}
	srBody, _ := io.ReadAll(srResp.Body)
	_ = srResp.Body.Close()
	if srResp.StatusCode != 200 || !strings.Contains(string(srBody), "Local Qwen3 OK") {
		t.Fatalf("expected 200 SSE after overflow retry, got status=%d body=%s", srResp.StatusCode, string(srBody))
	}

	mu.Lock()
	gotEvents := append([]string(nil), events...)
	gotAttempts := chatAttempts
	gotProps := propsProbed
	gotBodies := append([]string(nil), callBodies...)
	mu.Unlock()

	if gotAttempts != 2 || gotProps < 1 {
		t.Fatalf("expected 2 chat attempts (1 overflow retry) and >=1 /props probe, got attempts=%d props=%d events=%v", gotAttempts, gotProps, gotEvents)
	}
	if len(gotEvents) < 3 || gotEvents[0] != "ensure:qwen3-1.7b" || gotEvents[1] != "GET /props" {
		t.Fatalf("expected ensure BEFORE /props BEFORE chat/completions, got order: %v", gotEvents)
	}
	if len(gotBodies) == 2 && len(gotBodies[1]) >= len(gotBodies[0]) {
		t.Fatalf("expected tighter compacted retry body (%d bytes) < initial (%d bytes)", len(gotBodies[1]), len(gotBodies[0]))
	}

	// 3. When EnsureLocalModel fails, return HTTP 503 JSON and do NOT hard-block local-huggingface
	mu.Lock()
	ensureErr = errors.New("no GGUF model downloaded")
	mu.Unlock()

	failResp, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(string(srBytes)))
	if err != nil {
		t.Fatalf("generateContent on ensure failure: %v", err)
	}
	failBody, _ := io.ReadAll(failResp.Body)
	_ = failResp.Body.Close()
	if failResp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(failBody), "Local AI server failed to start") {
		t.Fatalf("expected 503 with clear message, got status=%d body=%s", failResp.StatusCode, string(failBody))
	}
	if proxy.Health().IsHardBlocked(LocalHFProfileID, time.Now().UnixMilli()) {
		t.Fatalf("local-huggingface must not be hard-blocked on transient startup failure")
	}
}

func TestLocalHardeningLoopbackNilCtxArrayToolAndMultiPartTruncation(t *testing.T) {
	// IsLoopbackBaseURL rejects non-http schemes and supports full 127.0.0.0/8 + ::1 + trailing dot
	if IsLoopbackBaseURL("ftp://127.0.0.1:8080/v1") || IsLoopbackBaseURL("file://localhost/etc/passwd") {
		t.Fatalf("IsLoopbackBaseURL must reject non-http(s) schemes")
	}
	if !IsLoopbackBaseURL("http://127.0.0.2:11434/v1") || !IsLoopbackBaseURL("http://localhost.:11434/v1") || !IsLoopbackBaseURL("http://[::1]:8080") {
		t.Fatalf("IsLoopbackBaseURL failed for valid loopback URLs")
	}

	// QueryLiveLocalContextTokens handles nil ctx and drains 404 bodies cleanly
	notFoundSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))
	}))
	defer notFoundSrv.Close()
	if got := QueryLiveLocalContextTokens(nil, nil, notFoundSrv.URL+"/v1", 6144); got != 6144 {
		t.Fatalf("QueryLiveLocalContextTokens(nil ctx, 404) = %d, want 6144", got)
	}

	// SanitizeOpenAIMessages preserves non-empty array content on tool role
	req := map[string]any{
		"messages": []any{
			map[string]any{
				"role": "assistant",
				"tool_calls": []any{
					map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "read", "arguments": "{}"}},
				},
			},
			map[string]any{
				"role":         "tool",
				"tool_call_id": "c1",
				"content":      []any{map[string]any{"type": "text", "text": "structured output"}},
			},
		},
	}
	SanitizeOpenAIMessages(req)
	toolMsg := req["messages"].([]any)[1].(map[string]any)
	arr, ok := toolMsg["content"].([]any)
	if !ok || len(arr) != 1 {
		t.Fatalf("SanitizeOpenAIMessages clobbered array tool content: %#v", toolMsg["content"])
	}

	// truncateSystemMessages must empty subsequent system messages once remaining hits 0
	sysMsgs := []any{
		map[string]any{"role": "system", "content": strings.Repeat("A", 500)},
		map[string]any{"role": "system", "content": strings.Repeat("B", 500)},
	}
	truncateSystemMessages(sysMsgs, 100)
	if got2 := sysMsgs[1].(map[string]any)["content"].(string); got2 != "" {
		t.Fatalf("second system message was not emptied after budget exhausted: len=%d", len(got2))
	}

	// truncateSingleMessageContent must empty subsequent text parts once remaining hits 0
	multiPartMsg := map[string]any{
		"role": "tool",
		"content": []any{
			map[string]any{"type": "text", "text": strings.Repeat("X", 200)},
			map[string]any{"type": "text", "text": strings.Repeat("Y", 200)},
		},
	}
	truncateSingleMessageContent(multiPartMsg, 80, false)
	parts := multiPartMsg["content"].([]any)
	if len(parts) < 2 || parts[1].(map[string]any)["text"] != "" {
		t.Fatalf("second text part was not emptied after budget exhausted: %#v", parts)
	}

	// Custom loopback provider must NOT silently auto-compact by default; explicit flag enables it.
	loopbackSpec := &ProfileSpec{
		ID:           "custom-litellm",
		ProviderID:   "custom",
		BaseURL:      "http://127.0.0.1:4000/v1",
		WireProtocol: "openai",
	}
	if ShouldCompactLocalPrompt(loopbackSpec) {
		t.Fatal("custom loopback provider should not auto-compact by default")
	}
	loopbackSpec.RawJSON = map[string]any{"compactLocalPrompt": true}
	if !ShouldCompactLocalPrompt(loopbackSpec) {
		t.Fatal("custom loopback provider with compactLocalPrompt=true should compact")
	}
}

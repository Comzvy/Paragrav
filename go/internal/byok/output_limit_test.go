package byok

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestKnownMaxOutputCap(t *testing.T) {
	cases := []struct {
		model string
		want  int
	}{
		{"gpt-4o", 16384},
		{"openai/gpt-4o-2024-11-20", 16384},
		{"gpt-4", 4096},
		{"claude-3-5-sonnet-20241022", 8192},
		{"anthropic/claude-3.5-haiku", 8192},
		{"claude-3-opus-20240229", 4096},
		{"claude-opus-4-20250514", 32000},
		{"claude-opus-4-1-20250805", 32000},
		{"claude-opus-4-6", 0},
		{"deepseek/deepseek-v4.1-flash", 0},
		{"gpt-6.2-sol", 0},
		{"", 0},
	}
	for _, tc := range cases {
		if got := KnownMaxOutputCap(tc.model); got != tc.want {
			t.Errorf("KnownMaxOutputCap(%q) = %d, want %d", tc.model, got, tc.want)
		}
	}
}

func TestResolveEffectiveOutboundMaxTokens(t *testing.T) {
	reqWithMax := func(n int) map[string]any {
		return map[string]any{
			"generationConfig": map[string]any{"maxOutputTokens": n},
		}
	}
	makeCand := func(proto string, modelID string, modelMax, modelCtx int) *ProfileSpec {
		m := map[string]any{"modelId": modelID}
		if modelMax > 0 {
			m["maxOutputTokens"] = modelMax
		}
		if modelCtx > 0 {
			m["maxTokens"] = modelCtx
		}
		return &ProfileSpec{
			ID:           "p1",
			ProviderID:   "commandcode",
			WireProtocol: proto,
			RawJSON:      map[string]any{"models": []any{m}},
		}
	}

	// 1. CommandCode stale 16384 -> 64000
	cc := makeCand("commandcode", "deepseek/deepseek-v4.1-flash", 16384, 1048576)
	if got := ResolveEffectiveOutboundMaxTokens(cc, "deepseek/deepseek-v4.1-flash", reqWithMax(16384), 0); got != 64000 {
		t.Fatalf("commandcode stale 16384 = %d, want 64000", got)
	}

	// 2. Generic OpenAI/xAI/custom stale 16384 -> 32768
	oai := makeCand("openai", "deepseek-v4.1-flash", 16384, 128000)
	if got := ResolveEffectiveOutboundMaxTokens(oai, "deepseek-v4.1-flash", reqWithMax(16384), 0); got != 32768 {
		t.Fatalf("openai stale 16384 = %d, want 32768", got)
	}

	// 3. gpt-4o capped by known model cap 16384
	gpt4o := makeCand("openai", "gpt-4o", 16384, 128000)
	if got := ResolveEffectiveOutboundMaxTokens(gpt4o, "gpt-4o", reqWithMax(16384), 0); got != 16384 {
		t.Fatalf("gpt-4o = %d, want 16384", got)
	}

	// 4. Small context window 32768 -> 16384
	smallCtx := makeCand("openai", "custom-model", 16384, 32768)
	if got := ResolveEffectiveOutboundMaxTokens(smallCtx, "custom-model", reqWithMax(16384), 0); got != 16384 {
		t.Fatalf("smallCtx = %d, want 16384", got)
	}

	// 5. Learned cap overrides higher floor
	if got := ResolveEffectiveOutboundMaxTokens(oai, "deepseek-v4.1-flash", reqWithMax(16384), 12000); got != 12000 {
		t.Fatalf("learnedCap = %d, want 12000", got)
	}

	// 6. Anthropic 64000 stays 64000
	anth := makeCand("anthropic", "claude-sonnet-4-5", 64000, 200000)
	if got := ResolveEffectiveOutboundMaxTokens(anth, "claude-sonnet-4-5", reqWithMax(64000), 0); got != 64000 {
		t.Fatalf("anthropic 64000 = %d, want 64000", got)
	}
}

func TestParseMaxOutputTokensLimitError(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		currentMax int
		wantLimit  int
		wantOK     bool
	}{
		{
			name:       "openai explicit <=",
			status:     400,
			body:       `{"error":{"message":"Invalid 'max_completion_tokens': integer below minimum value. Expected a value <= 16384, but got 32768.","type":"invalid_request_error"}}`,
			currentMax: 32768,
			wantLimit:  16384,
			wantOK:     true,
		},
		{
			name:       "anthropic <= phrasing",
			status:     400,
			body:       `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 32768 > 16384, which is the maximum allowed number of output tokens for claude-3-5-sonnet-20241022. Please use <= 16384."}}`,
			currentMax: 32768,
			wantLimit:  16384,
			wantOK:     true,
		},
		{
			name:       "deepseek at most",
			status:     400,
			body:       `{"error":{"message":"max_tokens is too large: 64000. This model supports at most 8192 completion tokens."}}`,
			currentMax: 64000,
			wantLimit:  8192,
			wantOK:     true,
		},
		{
			name:       "groq range",
			status:     400,
			body:       `{"error":{"message":"max_tokens must be in range [1, 8192]","type":"invalid_request_error"}}`,
			currentMax: 16384,
			wantLimit:  8192,
			wantOK:     true,
		},
		{
			name:       "openrouter parse cap",
			status:     400,
			body:       `{"error":{"message":"max_tokens exceeds maximum allowed value of 16384 for this model"}}`,
			currentMax: 32768,
			wantLimit:  16384,
			wantOK:     true,
		},
		{
			name:       "genai value exceeds maximum",
			status:     400,
			body:       `{"error":{"message":"* GenerateContentRequest.generation_config.max_output_tokens: value 32768 exceeds maximum allowed value 16384"}}`,
			currentMax: 32768,
			wantLimit:  16384,
			wantOK:     true,
		},
		{
			name:       "excludes required",
			status:     400,
			body:       `{"error":{"message":"max_tokens is required"}}`,
			currentMax: 32768,
			wantLimit:  0,
			wantOK:     false,
		},
		{
			name:       "excludes unsupported",
			status:     400,
			body:       `{"error":{"message":"Unsupported parameter: max_completion_tokens"}}`,
			currentMax: 32768,
			wantLimit:  0,
			wantOK:     false,
		},
		{
			name:       "excludes unknown parameter",
			status:     400,
			body:       `{"error":{"message":"Unknown parameter: max_output_tokens"}}`,
			currentMax: 32768,
			wantLimit:  0,
			wantOK:     false,
		},
		{
			name:       "fallback step-down 32768 -> 16384",
			status:     422,
			body:       `{"error":{"message":"max_tokens is too high for this model"}}`,
			currentMax: 32768,
			wantLimit:  16384,
			wantOK:     true,
		},
		{
			name:       "non 400 ignored",
			status:     500,
			body:       `{"error":{"message":"max_tokens <= 16384"}}`,
			currentMax: 32768,
			wantLimit:  0,
			wantOK:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseMaxOutputTokensLimitError(tc.status, tc.body, tc.currentMax)
			if ok != tc.wantOK || got != tc.wantLimit {
				t.Fatalf("ParseMaxOutputTokensLimitError() = (%d, %v), want (%d, %v)", got, ok, tc.wantLimit, tc.wantOK)
			}
			if tc.wantOK && !IsMaxOutputTokensValidationError(tc.status, tc.body) {
				t.Fatalf("IsMaxOutputTokensValidationError returned false for valid parse case")
			}
		})
	}
}

func TestApplyPayloadOutputTokenCap(t *testing.T) {
	// Anthropic with thinking budget >= newCap must shrink budget_tokens
	anthropicPayload := map[string]any{
		"max_tokens": 32768,
		"thinking": map[string]any{
			"type":          "enabled",
			"budget_tokens": 16384,
		},
	}
	prev, changed := ApplyPayloadOutputTokenCap("anthropic", anthropicPayload, 12000)
	if prev != 32768 || !changed {
		t.Fatalf("anthropic cap = (%d, %v), want (32768, true)", prev, changed)
	}
	if got := anthropicPayload["max_tokens"]; got != 12000 {
		t.Fatalf("anthropic max_tokens = %v, want 12000", got)
	}
	think := anthropicPayload["thinking"].(map[string]any)
	if think["budget_tokens"] != 7904 {
		t.Fatalf("anthropic budget_tokens = %v, want 7904", think["budget_tokens"])
	}

	// CommandCode payload
	ccPayload := map[string]any{
		"params": map[string]any{"max_tokens": 64000},
	}
	prev, changed = ApplyPayloadOutputTokenCap("commandcode", ccPayload, 16384)
	if prev != 64000 || !changed || ccPayload["params"].(map[string]any)["max_tokens"] != 16384 {
		t.Fatalf("commandcode cap failed: prev=%d changed=%v payload=%+v", prev, changed, ccPayload)
	}

	// OpenAI responses payload
	respPayload := map[string]any{"max_output_tokens": 32768}
	prev, changed = ApplyPayloadOutputTokenCap("openai_responses", respPayload, 16384)
	if prev != 32768 || !changed || respPayload["max_output_tokens"] != 16384 {
		t.Fatalf("responses cap failed: prev=%d changed=%v payload=%+v", prev, changed, respPayload)
	}
}

func TestDetectOutputTokenLimitRetry(t *testing.T) {
	req := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "hello"}}},
			map[string]any{"role": "model", "parts": []any{map[string]any{"text": "old done"}}},
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "A response attempt was discarded because its combined reasoning and output exceeded the output token limit\nPlease keep your reasoning and response shorter\nRetries remaining: 3"}}},
		},
	}
	isRetry, rem := DetectOutputTokenLimitRetry(req)
	if !isRetry || rem != 3 {
		t.Fatalf("DetectOutputTokenLimitRetry = (%v, %d), want (true, 3)", isRetry, rem)
	}

	// Old retry followed by a model turn must NOT trigger on later normal turns.
	reqLater := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "exceeded the output token limit\nRetries remaining: 0"}}},
			map[string]any{"role": "model", "parts": []any{map[string]any{"text": "recovered answer"}}},
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "next normal turn"}}},
		},
	}
	if isRetry, _ := DetectOutputTokenLimitRetry(reqLater); isRetry {
		t.Fatalf("expected no retry after model turn")
	}

	// Wrapped request object works too.
	wrapped := map[string]any{"request": req}
	if isRetry, rem := DetectOutputTokenLimitRetry(wrapped); !isRetry || rem != 3 {
		t.Fatalf("wrapped DetectOutputTokenLimitRetry = (%v, %d), want (true, 3)", isRetry, rem)
	}
}

func TestStepDownEffortForOutputRetry(t *testing.T) {
	// Retries remaining >= 3: drop 1 tier (max -> high)
	if got := StepDownEffortForOutputRetry("max", 3, nil, false); got != "high" {
		t.Fatalf("max/3 = %q, want high", got)
	}
	if got := StepDownEffortForOutputRetry("high", 3, nil, false); got != "medium" {
		t.Fatalf("high/3 = %q, want medium", got)
	}
	// Retries remaining == 2: cap at low
	if got := StepDownEffortForOutputRetry("max", 2, nil, false); got != "low" {
		t.Fatalf("max/2 = %q, want low", got)
	}
	// Retries remaining <= 1: none if available
	if got := StepDownEffortForOutputRetry("high", 1, []string{"none", "low", "high", "max"}, true); got != "none" {
		t.Fatalf("high/1 = %q, want none", got)
	}
	// Constrained supported efforts without none: lowest supported
	if got := StepDownEffortForOutputRetry("high", 0, []string{"high", "low", "medium"}, true); got != "low" {
		t.Fatalf("high/0 constrained = %q, want low", got)
	}
	// Already none stays none
	if got := StepDownEffortForOutputRetry("none", 3, nil, false); got != "none" {
		t.Fatalf("none/3 = %q, want none", got)
	}
}

func TestApplyOutputLimitRecoveryReminder(t *testing.T) {
	base := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []any{map[string]any{"text": "SYSTEM PROMPT"}},
		},
	}
	once := ApplyOutputLimitRecoveryReminder(base)
	sysOnce := once["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(sysOnce, OutputLimitRecoveryMarker) || !strings.HasPrefix(sysOnce, "SYSTEM PROMPT") {
		t.Fatalf("unexpected reminder injection: %q", sysOnce)
	}
	// Idempotent
	twice := ApplyOutputLimitRecoveryReminder(once)
	sysTwice := twice["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Count(sysTwice, OutputLimitRecoveryMarker) != 1 {
		t.Fatalf("reminder duplicated: %q", sysTwice)
	}
	// Original map unmutated
	origText := base["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if origText != "SYSTEM PROMPT" {
		t.Fatalf("base mutated: %q", origText)
	}

	// Wrapped request works too
	wrapped := map[string]any{
		"request": map[string]any{
			"system_instruction": map[string]any{
				"parts": []any{map[string]any{"text": "WRAPPED"}},
			},
		},
	}
	outWrapped := ApplyOutputLimitRecoveryReminder(wrapped)
	innerSys := outWrapped["request"].(map[string]any)["system_instruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(innerSys, OutputLimitRecoveryMarker) {
		t.Fatalf("wrapped reminder missing")
	}
}

func TestHybridProxyOutputLimitRecoveryEndToEnd(t *testing.T) {
	var ccSawMaxTokens []int
	var ccFailOnce atomic.Bool
	ccFailOnce.Store(true)

	ccServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		params, _ := req["params"].(map[string]any)
		mt, _ := asInt(params["max_tokens"])
		ccSawMaxTokens = append(ccSawMaxTokens, mt)
		w.Header().Set("Content-Type", "application/x-ndjson")
		if ccFailOnce.CompareAndSwap(true, false) {
			// Reject high cap once to verify live clamp-and-retry behavior.
			if mt > 16384 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"max_tokens must be <= 16384"}}`))
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"type":"text-delta","text":"ok"}` + "\n"))
		_, _ = w.Write([]byte(`{"type":"finish","finishReason":"stop"}` + "\n"))
	}))
	defer ccServer.Close()

	var googleSawBody []byte
	googleServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		googleSawBody = buf.Bytes()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]}` + "\n"))
	}))
	defer googleServer.Close()

	cfg := map[string]any{
		"schemaVersion":     2,
		"enabled":           true,
		"multiProviderMode": false,
		"activeProfileId":   "p_cc",
		"autoFailover":      false,
		"profiles": []any{
			map[string]any{
				"id":           "p_cc",
				"name":         "CommandCode",
				"providerId":   "commandcode",
				"apiKey":       "sk-test",
				"baseUrl":      ccServer.URL,
				"wireProtocol": "commandcode",
				"enabled":      true,
				"priority":     0,
				"models": []any{
					map[string]any{
						"modelId":          "deepseek/deepseek-v4.1-flash",
						"displayName":      "DeepSeek V4.1 Flash",
						"supportsThinking": true,
						"enabled":          true,
						"maxTokens":        1048576,
						"maxOutputTokens":  16384, // stale discovery cap
						"supportedEfforts": []any{"none", "low", "high", "max"},
					},
				},
			},
		},
	}

	now := time.Now().UnixMilli()
	slotMap := map[string]int{}
	var rtState CatalogRuntimeState
	root := map[string]any{"models": map[string]any{}}
	// Verify catalog buildCatalogModelEntry / BuildActiveByokEntries defaults
	InjectHybridModelsIntoCatalog(root, cfg, slotMap, NewAiProfileHealth(), &rtState, now)

	// Use googleServer as CloudCodeHosts for native retry check, but we also test direct BYOK via round-tripper.
	_ = googleServer

	// Start proxy server with direct handler (no managed local).
	const testToken = "0123456789abcdef0123456789abcdef"
	newLoopbackReq := func(method, target, body string) *http.Request {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Host = "127.0.0.1:45269"
		req.RemoteAddr = "127.0.0.1:41234"
		req.Header.Set(HeaderByokToken, testToken)
		return req
	}
	persistFalse := false
	srv, err := NewHybridProxyServer(ServerOptions{
		Host:           "127.0.0.1",
		Port:           0,
		InitialConfig:  cfg,
		InitialSlotMap: slotMap,
		PersistSlots:   &persistFalse,
		AuthToken:      testToken,
		CloudCodeHosts: []string{ccServer.URL},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}

	// (a) + (b) Call BYOK CommandCode model with stale maxOutputTokens: 16384 and reasoning effort "high".
	// 1st request sends 64000 -> upstream 400 -> clamped to 16384 -> retry succeeds -> cached cap.
	reqBody := `{"model":"agy-byok::p_cc::deepseek/deepseek-v4.1-flash::effort=high","request":{"contents":[{"role":"user","parts":[{"text":"write code"}]}],"generationConfig":{"maxOutputTokens":16384}}}`
	req := newLoopbackReq(http.MethodPost, "/cloudcode/v1internal:generateContent", reqBody)
	rec := httptest.NewRecorder()
	srv.serveHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first BYOK request status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(ccSawMaxTokens) != 2 || ccSawMaxTokens[0] != 64000 || ccSawMaxTokens[1] != 16384 {
		t.Fatalf("first request attempt caps = %v, want [64000 16384]", ccSawMaxTokens)
	}
	if srv.outputLimits.Get("p_cc", "deepseek/deepseek-v4.1-flash") != 16384 {
		t.Fatalf("learned cap not recorded: %d", srv.outputLimits.Get("p_cc", "deepseek/deepseek-v4.1-flash"))
	}

	// 2nd request should immediately send 16384 directly (only 1 upstream call).
	ccSawMaxTokens = nil
	req2 := newLoopbackReq(http.MethodPost, "/cloudcode/v1internal:generateContent", reqBody)
	rec2 := httptest.NewRecorder()
	srv.serveHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second BYOK request status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	if len(ccSawMaxTokens) != 1 || ccSawMaxTokens[0] != 16384 {
		t.Fatalf("second request caps = %v, want [16384]", ccSawMaxTokens)
	}

	// (c) Retry prompt containing "exceeded the output token limit / Retries remaining: 3"
	ccSawMaxTokens = nil
	retryPrompt := `{"model":"agy-byok::p_cc::deepseek/deepseek-v4.1-flash::effort=max","request":{"contents":[{"role":"user","parts":[{"text":"write code"}]},{"role":"user","parts":[{"text":"A response attempt was discarded because its combined reasoning and output exceeded the output token limit\nPlease keep your reasoning and response shorter\nRetries remaining: 3"}]}],"systemInstruction":{"parts":[{"text":"BASE SYS"}]}}}`
	var ccSawParams map[string]any
	var ccSawSystem string
	ccServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		ccSawParams, _ = req["params"].(map[string]any)
		ccSawSystem, _ = ccSawParams["system"].(string)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"type":"text-delta","text":"ok"}` + "\n"))
		_, _ = w.Write([]byte(`{"type":"finish","finishReason":"stop"}` + "\n"))
	})
	req3 := newLoopbackReq(http.MethodPost, "/cloudcode/v1internal:generateContent", retryPrompt)
	rec3 := httptest.NewRecorder()
	srv.serveHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("retry BYOK request status = %d, body = %s", rec3.Code, rec3.Body.String())
	}
	if ccSawParams["reasoning_effort"] != "high" {
		t.Fatalf("retry reasoning_effort = %v, want high (stepped down from max)", ccSawParams["reasoning_effort"])
	}
	if !strings.Contains(ccSawSystem, OutputLimitRecoveryMarker) {
		t.Fatalf("retry system prompt missing recovery marker: %q", ccSawSystem)
	}

	// (d) Native Google forward injects reminder ONLY on retry turn, leaves normal turn unchanged.
	googleServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		googleSawBody = buf.Bytes()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]}` + "\n"))
	})
	srv2, err := NewHybridProxyServer(ServerOptions{
		Host:           "127.0.0.1",
		Port:           0,
		InitialConfig:  map[string]any{"enabled": false, "profiles": []any{}},
		InitialSlotMap: map[string]int{},
		PersistSlots:   &persistFalse,
		AuthToken:      testToken,
		CloudCodeHosts: []string{googleServer.URL},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer google: %v", err)
	}
	normalNative := `{"model":"gemini-2.5-pro","request":{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"systemInstruction":{"parts":[{"text":"NATIVE SYS"}]}}}`
	reqN := newLoopbackReq(http.MethodPost, "/cloudcode/v1internal:generateContent", normalNative)
	recN := httptest.NewRecorder()
	srv2.serveHTTP(recN, reqN)
	if recN.Code != http.StatusOK || strings.Contains(string(googleSawBody), OutputLimitRecoveryMarker) {
		t.Fatalf("normal native turn unexpectedly modified: status=%d body=%s", recN.Code, string(googleSawBody))
	}

	retryNative := `{"model":"gemini-2.5-pro","request":{"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"user","parts":[{"text":"exceeded the output token limit\nRetries remaining: 2"}]}],"systemInstruction":{"parts":[{"text":"NATIVE SYS"}]}}}`
	reqR := newLoopbackReq(http.MethodPost, "/cloudcode/v1internal:generateContent", retryNative)
	recR := httptest.NewRecorder()
	srv2.serveHTTP(recR, reqR)
	if recR.Code != http.StatusOK || !strings.Contains(string(googleSawBody), OutputLimitRecoveryMarker) {
		t.Fatalf("retry native turn missing marker: status=%d body=%s", recR.Code, string(googleSawBody))
	}
}

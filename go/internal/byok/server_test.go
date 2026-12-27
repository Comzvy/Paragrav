package byok

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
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

type silentLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *silentLogger) Info(msg string) {
	l.mu.Lock()
	l.lines = append(l.lines, RedactSecrets(msg))
	l.mu.Unlock()
}

func (l *silentLogger) Warn(msg string) {
	l.mu.Lock()
	l.lines = append(l.lines, RedactSecrets(msg))
	l.mu.Unlock()
}

func (l *silentLogger) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestLoopbackHostEpochPrefixHeadersAndCatalogOrchestrator(t *testing.T) {
	if h, err := NormalizeLoopbackHost("127.0.0.1"); err != nil || h != "127.0.0.1" {
		t.Fatalf("NormalizeLoopbackHost(127.0.0.1) = (%q, %v)", h, err)
	}
	if h, err := NormalizeLoopbackHost("localhost"); err != nil || h != "127.0.0.1" {
		t.Fatalf("NormalizeLoopbackHost(localhost) = (%q, %v)", h, err)
	}
	if h, err := NormalizeLoopbackHost("::1"); err != nil || h != "::1" {
		t.Fatalf("NormalizeLoopbackHost(::1) = (%q, %v)", h, err)
	}
	if _, err := NormalizeLoopbackHost("0.0.0.0"); err == nil {
		t.Fatalf("0.0.0.0 must be refused")
	}
	if _, err := NormalizeLoopbackHost("192.168.1.10"); err == nil {
		t.Fatalf("LAN IP must be refused")
	}

	if StripProxyEpochPrefix("/s12/v1internal:fetchAvailableModels") != "/v1internal:fetchAvailableModels" {
		t.Fatalf("epoch strip failed")
	}
	if SanitizeURLForDisplay("https://alice:secret@cloudcode.example.com/") != "https://cloudcode.example.com" {
		t.Fatalf("SanitizeURLForDisplay leaked userinfo")
	}

	cleanHdrs := SanitizeCustomHeaders(map[string]any{
		"Host":              "evil.com",
		"Content-Length":    "999",
		"Transfer-Encoding": "chunked",
		"Connection":        "close",
		"Bad Header\r\n":    "x",
		"X-CRLF-Inject":     "ok\r\nX-Injected: bad",
		"X-Valid-Token":     "value-123",
	})
	if len(cleanHdrs) != 1 || cleanHdrs["X-Valid-Token"] != "value-123" {
		t.Fatalf("SanitizeCustomHeaders = %+v", cleanHdrs)
	}

	// Catalog maxOutputTokens <= 32768, API_PROVIDER_GOOGLE_EVERGREEN, and synthetic M1650 Orchestrator
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	cfg := map[string]any{
		"schemaVersion":     2,
		"enabled":           true,
		"multiProviderMode": false,
		"activeProfileId":   "p1",
		"autoFailover":      true,
		"profiles": []any{
			map[string]any{
				"id":           "p1",
				"name":         "LiteLLM",
				"providerId":   "custom",
				"apiKey":       "sk-test",
				"baseUrl":      "https://api.openai.com/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"priority":     0,
				"models": []any{
					map[string]any{"modelId": "litellm-1m", "displayName": "LiteLLM 1M", "enabled": true, "maxTokens": 1048576, "maxOutputTokens": 1048576},
				},
			},
		},
	}

	// Exhausted native orchestrator triggers synthetic M1650 pointing to BYOK
	exhaustedRoot := map[string]any{
		"models": map[string]any{
			"gemini-2.5-pro-high": map[string]any{
				"displayName": "Gemini 2.5 Pro",
				"model":       "MODEL_PLACEHOLDER_M26",
				"quotaInfo":   map[string]any{"remainingFraction": 1.0, "resetTime": time.UnixMilli(now + 3600_000).UTC().Format(time.RFC3339)},
			},
			"gemini-pro-orchestrator": map[string]any{
				"displayName": "Gemini Pro Orchestrator",
				"model":       "MODEL_PLACEHOLDER_M27",
				"quotaInfo":   map[string]any{"remainingFraction": 0.0, "resetTime": time.UnixMilli(now + 3600_000).UTC().Format(time.RFC3339)},
			},
		},
		"agentModelSorts": []any{map[string]any{"displayName": "Recommended", "groups": []any{map[string]any{"modelIds": []any{"gemini-2.5-pro-high", "gemini-pro-orchestrator"}}}}},
	}
	var rtState CatalogRuntimeState
	slotMap := map[string]int{}
	InjectHybridModelsIntoCatalog(exhaustedRoot, cfg, slotMap, NewAiProfileHealth(), &rtState, now)
	models := exhaustedRoot["models"].(map[string]any)
	huge := models["agy-byok::auto::litellm-1m"].(map[string]any)
	if huge["maxOutputTokens"] != 32768 || huge["apiProvider"] != "API_PROVIDER_GOOGLE_EVERGREEN" {
		t.Fatalf("unexpected injected model caps/provider: %+v", huge)
	}
	if _, ok := models[ByokOrchestratorModelID]; !ok {
		t.Fatalf("synthetic M1650 Orchestrator not injected for exhausted native orchestrator")
	}
	if rtState.HasNativeEnabledOrchestrator || !strings.HasPrefix(rtState.SyntheticOrchestratorFallbackModel, ByokModelPrefix) {
		t.Fatalf("unexpected orchestrator runtimeState: %+v", rtState)
	}
}

func TestEndToEndProxyIntegrationAndSecurity(t *testing.T) {
	var mu sync.Mutex
	var capturedAuth string
	primaryGoogleDown := false

	mockGooglePrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		capturedAuth = r.Header.Get("Authorization")
		down := primaryGoogleDown
		mu.Unlock()

		if down {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"primary unavailable"}}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1internal:fetchAvailableModels") {
			catalog := map[string]any{
				"models": map[string]any{
					"gemini-2.5-pro-high": map[string]any{"displayName": "Gemini 2.5 Pro (High)", "model": "MODEL_PLACEHOLDER_M26"},
				},
				"agentModelSorts": []any{map[string]any{"displayName": "Recommended", "groups": []any{map[string]any{"modelIds": []any{"gemini-2.5-pro-high"}}}}},
			}
			raw, _ := json.Marshal(catalog)
			gz := gzipBytes(t, raw)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"response":{"googlePassthrough":true}}`))
	}))
	defer mockGooglePrimary.Close()

	mockGoogleFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"cloudaicompanionProject":{"id":"proj-fallback-123"}}`))
	}))
	defer mockGoogleFallback.Close()

	openAI1Calls := 0
	openAI1Exhaust := false
	mockOpenAI1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		openAI1Calls++
		exhaust := openAI1Exhaust
		mu.Unlock()
		if exhaust {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota for sk-openai-primary-secret, credit balance exhausted"}}`))
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if asBool(req["stream"], false) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Stream OK\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"Primary OK"}}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`))
	}))
	defer mockOpenAI1.Close()

	openAI2Calls := 0
	mockOpenAI2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		openAI2Calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"Backup OK"}}]}`))
	}))
	defer mockOpenAI2.Close()

	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	initCfg := map[string]any{
		"schemaVersion":           2,
		"enabled":                 true,
		"multiProviderMode":       true,
		"activeProfileId":         "prof_oai1",
		"autoFailover":            true,
		"failoverCooldownSeconds": 300,
		"profiles": []any{
			map[string]any{
				"id":           "prof_oai1",
				"name":         "OpenAI Primary",
				"providerId":   "openai",
				"apiKey":       "sk-openai-primary-secret",
				"baseUrl":      mockOpenAI1.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"priority":     0,
				"models":       []any{map[string]any{"modelId": "o3", "displayName": "OpenAI o3", "supportsThinking": true, "enabled": true}},
			},
			map[string]any{
				"id":           "prof_oai2",
				"name":         "OpenAI Backup",
				"providerId":   "openai",
				"apiKey":       "sk-openai-backup-secret",
				"baseUrl":      mockOpenAI2.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"priority":     1,
				"models":       []any{map[string]any{"modelId": "o3", "displayName": "OpenAI o3", "supportsThinking": true, "enabled": true}},
			},
		},
	}
	if _, err := SaveStoredState(cfgPath, initCfg, map[string]int{"agy-byok::prof_oai1::o3": 1520}); err != nil {
		t.Fatalf("SaveStoredState: %v", err)
	}

	logger := &silentLogger{}
	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:                "127.0.0.1",
		Port:                0,
		ServiceName:         ServiceDesktop,
		ConfigPath:          cfgPath,
		CloudCodeHosts:      []string{mockGooglePrimary.URL, mockGoogleFallback.URL},
		MaxRequestBodyBytes: 64 * 1024,
		Logger:              logger,
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("proxy.Start: %v", err)
	}
	defer proxy.Stop(250 * time.Millisecond)

	client := testAuthedClient(proxy)

	// 1. /health returns ok, zero secret leaks
	hResp, err := client.Get(info.HealthURL)
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	hBody, _ := io.ReadAll(hResp.Body)
	_ = hResp.Body.Close()
	if hResp.StatusCode != 200 || strings.Contains(string(hBody), "sk-openai-primary-secret") {
		t.Fatalf("unexpected /health status=%d body=%s", hResp.StatusCode, string(hBody))
	}

	// 2. CSRF / DNS-rebinding guards: Origin 403, Sec-Fetch-Site 403, text/plain 415
	badOriginReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_oai1::o3"}`))
	badOriginReq.Header.Set("Origin", "https://attacker.evil")
	badOriginReq.Header.Set("Content-Type", "application/json")
	badOriginResp, err := client.Do(badOriginReq)
	if err != nil {
		t.Fatalf("Origin request failed: %v", err)
	}
	_ = badOriginResp.Body.Close()
	if badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Origin, got %d", badOriginResp.StatusCode)
	}

	sfsReq, _ := http.NewRequest(http.MethodGet, info.HealthURL, nil)
	sfsReq.Header.Set("Sec-Fetch-Site", "cross-site")
	sfsResp, _ := client.Do(sfsReq)
	_ = sfsResp.Body.Close()
	if sfsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", sfsResp.StatusCode)
	}

	ctReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{}`))
	ctReq.Header.Set("Content-Type", "text/plain; charset=utf-8")
	ctResp, _ := client.Do(ctReq)
	_ = ctResp.Body.Close()
	if ctResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain, got %d", ctResp.StatusCode)
	}

	// 3. fetchAvailableModels with epoch prefix + OAuth passthrough + preserved slot 1520 + M1650
	catReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/s4/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	catReq.Header.Set("Authorization", "Bearer ya29.test-google-oauth-secret")
	catReq.Header.Set("Content-Type", "application/json")
	catResp, err := client.Do(catReq)
	if err != nil {
		t.Fatalf("fetchAvailableModels: %v", err)
	}
	catBody, _ := io.ReadAll(catResp.Body)
	_ = catResp.Body.Close()
	if catResp.StatusCode != 200 {
		t.Fatalf("fetchAvailableModels status = %d body=%s", catResp.StatusCode, string(catBody))
	}
	mu.Lock()
	gotAuth := capturedAuth
	mu.Unlock()
	if gotAuth != "Bearer ya29.test-google-oauth-secret" {
		t.Fatalf("OAuth header not preserved: %q", gotAuth)
	}
	var catObj map[string]any
	_ = json.Unmarshal(catBody, &catObj)
	catModels := catObj["models"].(map[string]any)
	if catModels["agy-byok::prof_oai1::o3"].(map[string]any)["model"] != "MODEL_PLACEHOLDER_M1520" {
		t.Fatalf("preserved slot 1520 missing: %+v", catModels)
	}
	if catModels[ByokOrchestratorModelID].(map[string]any)["model"] != "MODEL_PLACEHOLDER_M1650" {
		t.Fatalf("synthetic M1650 missing")
	}

	// 4. Google host[0] -> host[1] fallback on 503
	mu.Lock()
	primaryGoogleDown = true
	mu.Unlock()
	fbReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:loadCodeAssist", strings.NewReader(`{}`))
	fbReq.Header.Set("Content-Type", "application/json")
	fbResp, err := client.Do(fbReq)
	if err != nil {
		t.Fatalf("loadCodeAssist fallback: %v", err)
	}
	fbBody, _ := io.ReadAll(fbResp.Body)
	_ = fbResp.Body.Close()
	mu.Lock()
	primaryGoogleDown = false
	mu.Unlock()
	if fbResp.StatusCode != 200 || !strings.Contains(string(fbBody), "proj-fallback-123") {
		t.Fatalf("host fallback failed: status=%d body=%s", fbResp.StatusCode, string(fbBody))
	}

	// 5. Placeholder enum routing (M1520) + unknown slot M1599 -> 400
	phReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"MODEL_PLACEHOLDER_M1520","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	phReq.Header.Set("Content-Type", "application/json")
	phResp, err := client.Do(phReq)
	if err != nil {
		t.Fatalf("placeholder M1520 request: %v", err)
	}
	phBody, _ := io.ReadAll(phResp.Body)
	_ = phResp.Body.Close()
	if phResp.StatusCode != 200 || !strings.Contains(string(phBody), "Primary OK") {
		t.Fatalf("placeholder M1520 unexpected: %d %s", phResp.StatusCode, string(phBody))
	}

	badPhReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"MODEL_PLACEHOLDER_M1599","request":{"contents":[]}}`))
	badPhReq.Header.Set("Content-Type", "application/json")
	badPhResp, _ := client.Do(badPhReq)
	_ = badPhResp.Body.Close()
	if badPhResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown placeholder expected 400, got %d", badPhResp.StatusCode)
	}

	// 6. Auto-failover on HTTP 429 quota exhaustion + secret redaction in /health
	mu.Lock()
	openAI1Exhaust = true
	callsBefore := openAI1Calls
	mu.Unlock()
	failReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_oai1::o3","request":{"contents":[{"role":"user","parts":[{"text":"failover"}]}]}}`))
	failReq.Header.Set("Content-Type", "application/json")
	failResp, err := client.Do(failReq)
	if err != nil {
		t.Fatalf("failover request: %v", err)
	}
	failBody, _ := io.ReadAll(failResp.Body)
	_ = failResp.Body.Close()
	if failResp.StatusCode != 200 || !strings.Contains(string(failBody), "Backup OK") {
		t.Fatalf("failover expected Backup OK, got %d %s", failResp.StatusCode, string(failBody))
	}
	if !proxy.Health().IsHardBlocked("prof_oai1", time.Now().UnixMilli()) {
		t.Fatalf("prof_oai1 should be hard-blocked")
	}

	// Subsequent call skips hard-blocked prof_oai1
	failReq2, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_oai1::o3","request":{"contents":[]}}`))
	failReq2.Header.Set("Content-Type", "application/json")
	failResp2, _ := client.Do(failReq2)
	_ = failResp2.Body.Close()
	mu.Lock()
	after1 := openAI1Calls
	after2 := openAI2Calls
	mu.Unlock()
	if after1 != callsBefore+1 || after2 != 2 {
		t.Fatalf("exhausted primary was retried or backup not called: oai1=%d (want %d), oai2=%d (want 2)", after1, callsBefore+1, after2)
	}

	// /health after failure must redact echoed secret
	hAfter, _ := client.Get(info.HealthURL)
	hAfterBody, _ := io.ReadAll(hAfter.Body)
	_ = hAfter.Body.Close()
	if strings.Contains(string(hAfterBody), "sk-openai-primary-secret") || !strings.Contains(string(hAfterBody), "[REDACTED]") {
		t.Fatalf("/health failed secret redaction: %s", string(hAfterBody))
	}

	// 7. Gzip bomb incoming request rejected with 413
	bombGz := gzipBytes(t, bytes.Repeat([]byte("A"), 128*1024))
	bombReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", bytes.NewReader(bombGz))
	bombReq.Header.Set("Content-Type", "application/json")
	bombReq.Header.Set("Content-Encoding", "gzip")
	bombResp, _ := client.Do(bombReq)
	_ = bombResp.Body.Close()
	if bombResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for gzip bomb, got %d", bombResp.StatusCode)
	}

	// Verify logs never leaked secrets
	if strings.Contains(logger.all(), "sk-openai-primary-secret") || strings.Contains(logger.all(), "ya29.test-google-oauth-secret") {
		t.Fatalf("logs leaked secret: %s", logger.all())
	}
}

func TestProxyAnthropicGenAICountTokensMalformedGzipHotReloadAndStop(t *testing.T) {
	var mu sync.Mutex
	var relayAuthHeader string
	backupCalled := 0

	mockAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		relayAuthHeader = r.Header.Get("Authorization")
		mu.Unlock()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if asBool(req["stream"], false) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":11}}}\n\n"))
			_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Claude SSE OK\"}}\n\n"))
			_, _ = w.Write([]byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":6}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"Anthropic JSON OK"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`))
	}))
	defer mockAnthropic.Close()

	mockGenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "AIza-genai-test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"GenAI OK"}]},"finishReason":"STOP"}]}`))
	}))
	defer mockGenAI.Close()

	mockBadGzip400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("not-valid-gzip-bytes!!!"))
	}))
	defer mockBadGzip400.Close()

	mockReloadTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer mistral_old_bad_key_11111" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid token mistral_old_bad_key_11111"}}`))
			return
		}
		mu.Lock()
		backupCalled++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"fresh key ok"}}]}`))
	}))
	defer mockReloadTarget.Close()

	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	cfg := map[string]any{
		"schemaVersion":     2,
		"enabled":           true,
		"multiProviderMode": true,
		"activeProfileId":   "prof_reload",
		"autoFailover":      false,
		"profiles": []any{
			map[string]any{
				"id":           "prof_reload",
				"name":         "Mistral Reload",
				"providerId":   "mistral",
				"apiKey":       "mistral_old_bad_key_11111",
				"baseUrl":      mockReloadTarget.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"priority":     0,
				"models":       []any{map[string]any{"modelId": "codestral-latest", "enabled": true}},
			},
			map[string]any{
				"id":           "prof_anth",
				"name":         "Claude Relay",
				"providerId":   "custom_anthropic",
				"apiKey":       "sk-ant-relay-secret",
				"baseUrl":      mockAnthropic.URL + "/api.anthropic.com/v1",
				"wireProtocol": "anthropic",
				"enabled":      true,
				"priority":     1,
				"models":       []any{map[string]any{"modelId": "claude-sonnet-4-5-20250929", "enabled": true}},
			},
			map[string]any{
				"id":           "prof_genai",
				"name":         "Gemini Key",
				"providerId":   "gemini",
				"apiKey":       "AIza-genai-test-secret",
				"baseUrl":      mockGenAI.URL,
				"wireProtocol": "genai",
				"enabled":      true,
				"priority":     2,
				"models":       []any{map[string]any{"modelId": "gemini-2.5-pro", "enabled": true}},
			},
			map[string]any{
				"id":           "prof_badgz",
				"name":         "BadGzip400",
				"providerId":   "openai",
				"apiKey":       "sk-badgz-secret",
				"baseUrl":      mockBadGzip400.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"priority":     3,
				"models":       []any{map[string]any{"modelId": "gpt-4.1", "enabled": true}},
			},
		},
	}
	if _, err := SaveStoredState(cfgPath, cfg, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState: %v", err)
	}

	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:       "127.0.0.1",
		Port:       0,
		ConfigPath: cfgPath,
		Logger:     &silentLogger{},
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

	// 1. BYOK countTokens
	ctReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:countTokens", strings.NewReader(`{"model":"agy-byok::prof_anth::claude-sonnet-4-5-20250929","request":{"contents":[{"role":"user","parts":[{"text":"hello world"}]}]}}`))
	ctReq.Header.Set("Content-Type", "application/json")
	ctResp, err := client.Do(ctReq)
	if err != nil {
		t.Fatalf("countTokens: %v", err)
	}
	ctBody, _ := io.ReadAll(ctResp.Body)
	_ = ctResp.Body.Close()
	if ctResp.StatusCode != 200 || !strings.Contains(string(ctBody), `"totalTokens"`) {
		t.Fatalf("unexpected countTokens response: %d %s", ctResp.StatusCode, string(ctBody))
	}

	// 2. Non-official Anthropic relay with api.anthropic.com in path still receives Bearer header
	anthReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_anth::claude-sonnet-4-5-20250929","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	anthReq.Header.Set("Content-Type", "application/json")
	anthResp, err := client.Do(anthReq)
	if err != nil {
		t.Fatalf("anthropic json: %v", err)
	}
	anthBody, _ := io.ReadAll(anthResp.Body)
	_ = anthResp.Body.Close()
	if anthResp.StatusCode != 200 || !strings.Contains(string(anthBody), "Anthropic JSON OK") {
		t.Fatalf("anthropic json unexpected: %d %s", anthResp.StatusCode, string(anthBody))
	}
	mu.Lock()
	gotRelayAuth := relayAuthHeader
	mu.Unlock()
	if gotRelayAuth != "Bearer sk-ant-relay-secret" {
		t.Fatalf("non-official Anthropic relay missing Bearer header: %q", gotRelayAuth)
	}

	// 3. Anthropic SSE streaming
	anthSseReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:streamGenerateContent?alt=sse", strings.NewReader(`{"model":"agy-byok::prof_anth::claude-sonnet-4-5-20250929","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	anthSseReq.Header.Set("Content-Type", "application/json")
	anthSseResp, err := client.Do(anthSseReq)
	if err != nil {
		t.Fatalf("anthropic sse: %v", err)
	}
	anthSseBody, _ := io.ReadAll(anthSseResp.Body)
	_ = anthSseResp.Body.Close()
	if anthSseResp.StatusCode != 200 || !strings.Contains(string(anthSseBody), "Claude SSE OK") {
		t.Fatalf("anthropic sse unexpected: %d %s", anthSseResp.StatusCode, string(anthSseBody))
	}

	// 4. Native GenAI with effort
	genReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_genai::gemini-2.5-pro::effort=high","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	genReq.Header.Set("Content-Type", "application/json")
	genResp, err := client.Do(genReq)
	if err != nil {
		t.Fatalf("genai: %v", err)
	}
	genBody, _ := io.ReadAll(genResp.Body)
	_ = genResp.Body.Close()
	if genResp.StatusCode != 200 || !strings.Contains(string(genBody), "GenAI OK") {
		t.Fatalf("genai unexpected: %d %s", genResp.StatusCode, string(genBody))
	}

	// 5. Malformed gzip HTTP 400 stays 400 without failover
	gzReq, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_badgz::gpt-4.1","request":{"contents":[]}}`))
	gzReq.Header.Set("Content-Type", "application/json")
	gzResp, err := client.Do(gzReq)
	if err != nil {
		t.Fatalf("badgz: %v", err)
	}
	gzBody, _ := io.ReadAll(gzResp.Body)
	_ = gzResp.Body.Close()
	if gzResp.StatusCode != http.StatusBadRequest || strings.Contains(string(gzBody), "sk-badgz-secret") {
		t.Fatalf("malformed gzip 400 unexpected: %d %s", gzResp.StatusCode, string(gzBody))
	}

	// 6. Hot-reload on disk clears previous 401 hard-block
	r1Req, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_reload::codestral-latest","request":{"contents":[]}}`))
	r1Req.Header.Set("Content-Type", "application/json")
	r1Resp, _ := client.Do(r1Req)
	_ = r1Resp.Body.Close()
	if r1Resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected initial 401, got %d", r1Resp.StatusCode)
	}
	if !proxy.Health().IsHardBlocked("prof_reload", time.Now().UnixMilli()) {
		t.Fatalf("prof_reload should be hard-blocked after 401")
	}

	// Update API key on disk -> live-reload clears hard-block
	cfg["profiles"].([]any)[0].(map[string]any)["apiKey"] = "mistral_new_good_key_2222222"
	if _, err := SaveStoredState(cfgPath, cfg, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState reload: %v", err)
	}
	r2Req, _ := http.NewRequest(http.MethodPost, info.CloudCodeURL+"/v1internal:generateContent", strings.NewReader(`{"model":"agy-byok::prof_reload::codestral-latest","request":{"contents":[]}}`))
	r2Req.Header.Set("Content-Type", "application/json")
	r2Resp, err := client.Do(r2Req)
	if err != nil {
		t.Fatalf("reload request: %v", err)
	}
	r2Body, _ := io.ReadAll(r2Resp.Body)
	_ = r2Resp.Body.Close()
	if r2Resp.StatusCode != 200 || !strings.Contains(string(r2Body), "fresh key ok") {
		t.Fatalf("hot-reloaded key expected 200 fresh key ok, got %d %s", r2Resp.StatusCode, string(r2Body))
	}
	mu.Lock()
	called := backupCalled
	mu.Unlock()
	if called != 1 {
		t.Fatalf("expected 1 successful call after reload, got %d", called)
	}

	// 7. Stop completes promptly (< 2s)
	t0 := time.Now()
	if err := proxy.Stop(250 * time.Millisecond); err != nil {
		t.Fatalf("Stop returned error: %v", err)
	}
	if time.Since(t0) >= 2*time.Second {
		t.Fatalf("Stop took too long: %v", time.Since(t0))
	}
}

func TestUpstreamRedirectSSRFAndCredentialStrip(t *testing.T) {
	var secondOriginAuth, secondOriginAPIKey string
	secondOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondOriginAuth = r.Header.Get("Authorization")
		secondOriginAPIKey = r.Header.Get("x-api-key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"redirected"}}]}`))
	}))
	defer secondOrigin.Close()

	var redirectTarget string
	redirectOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget, http.StatusFound)
	}))
	defer redirectOrigin.Close()

	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:   "127.0.0.1",
		Port:   0,
		Logger: &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = proxy.Stop(250 * time.Millisecond) }()

	// 1. Redirect to AWS/GCP IMDS must be rejected by CheckRedirect.
	redirectTarget = "http://169.254.169.254/latest/meta-data/"
	reqIMDS, _ := http.NewRequest(http.MethodGet, redirectOrigin.URL+"/v1/models", nil)
	if resp, rErr := proxy.httpClient.Do(reqIMDS); rErr == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected IMDS redirect to be blocked, got HTTP %d", resp.StatusCode)
	}

	// 2. Redirect to self-proxy loopback port must be rejected.
	redirectTarget = info.ListenURL + "/health"
	reqSelf, _ := http.NewRequest(http.MethodGet, redirectOrigin.URL+"/v1/models", nil)
	if resp, rErr := proxy.httpClient.Do(reqSelf); rErr == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected self-proxy redirect to be blocked, got HTTP %d", resp.StatusCode)
	}

	// 3. Cross-origin redirect to allowed host strips sensitive auth headers.
	redirectTarget = secondOrigin.URL + "/v1/chat/completions"
	reqCross, _ := http.NewRequest(http.MethodGet, redirectOrigin.URL+"/v1/chat/completions", nil)
	reqCross.Header.Set("Authorization", "Bearer sk-secret-should-strip")
	reqCross.Header.Set("x-api-key", "ant-secret-should-strip")
	respCross, err := proxy.httpClient.Do(reqCross)
	if err != nil {
		t.Fatalf("allowed cross-origin redirect failed unexpectedly: %v", err)
	}
	_ = respCross.Body.Close()
	if secondOriginAuth != "" || secondOriginAPIKey != "" {
		t.Fatalf("cross-origin redirect leaked credentials: Authorization=%q x-api-key=%q", secondOriginAuth, secondOriginAPIKey)
	}
}

func TestServerHardeningSecurityFailoverOrchestratorPanicAndIdleTimeout(t *testing.T) {
	// 1. Multi-header Origin / Sec-Fetch-Site / Content-Type bypasses rejected
	reqMultiOrigin := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45269/health", nil)
	reqMultiOrigin.Header.Add("Origin", "")
	reqMultiOrigin.Header.Add("Origin", "https://evil.example")
	if res := ValidateIncomingRequestSecurity(reqMultiOrigin, "/health"); res.OK || res.Status != http.StatusForbidden {
		t.Fatalf("multi-Origin bypass allowed: %+v", res)
	}

	reqMultiSFS := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45269/health", nil)
	reqMultiSFS.Header.Add("Sec-Fetch-Site", "none")
	reqMultiSFS.Header.Add("Sec-Fetch-Site", "cross-site")
	if res := ValidateIncomingRequestSecurity(reqMultiSFS, "/health"); res.OK || res.Status != http.StatusForbidden {
		t.Fatalf("multi-Sec-Fetch-Site bypass allowed: %+v", res)
	}

	// 2. SanitizeCustomHeaders rejects CTLs, __proto__, and oversized keys
	clean := SanitizeCustomHeaders(map[string]any{
		"X-Bell":     "abc\x07def",
		"X-Del":      "abc\x7fdef",
		"__proto__":  "bad",
		"X-Tab-Okay": "a\tb",
	})
	if len(clean) != 1 || clean["X-Tab-Okay"] != "a\tb" {
		t.Fatalf("SanitizeCustomHeaders CTL/proto filtering unexpected: %+v", clean)
	}

	// 3. buildForwardHeaders strips headers dynamically nominated in Connection
	inHdr := http.Header{}
	inHdr.Add("Connection", "keep-alive, X-Custom-Hop")
	inHdr.Set("X-Custom-Hop", "must-strip")
	inHdr.Set("X-Keep", "preserve")
	fwd := buildForwardHeaders(inHdr, http.MethodPost, nil)
	if fwd.Get("X-Custom-Hop") != "" || fwd.Get("X-Keep") != "preserve" {
		t.Fatalf("buildForwardHeaders did not strip Connection-nominated hop header: %+v", fwd)
	}

	// 4. Stacked content encodings rejected & NewDecodedReadCloser nil-safe + capped
	if IsSupportedContentEncoding("gzip, br") || IsSupportedContentEncoding("gzip, deflate") {
		t.Fatalf("stacked Content-Encoding should be unsupported")
	}
	if _, err := NewDecodedReadCloser(nil, "", 1024); err == nil {
		t.Fatalf("NewDecodedReadCloser(nil) should fail")
	}
	if _, err := DecodeEncodedBuffer(bytes.Repeat([]byte("z"), 200), "br", 100); err == nil {
		t.Fatalf("DecodeEncodedBuffer unknown encoding should still enforce maxOutputLength")
	}

	// 5. Panic recovery in ServeHTTP returns HTTP 500 JSON instead of crashing embedded callers
	panicSrv, err := NewHybridProxyServer(ServerOptions{
		Host: "127.0.0.1",
		Port: 0,
		GetState: func() (map[string]any, map[string]int) {
			panic("simulated state panic with sk-secret-panic-123456")
		},
		Logger: &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer panic test: %v", err)
	}
	panicReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45269/health", nil)
	AttachByokAuth(panicReq, panicSrv.AuthToken())
	panicRec := httptest.NewRecorder()
	panicSrv.ServeHTTP(panicRec, panicReq)
	if panicRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 after recovered panic, got %d: %s", panicRec.Code, panicRec.Body.String())
	}
	if strings.Contains(panicRec.Body.String(), "sk-secret-panic-123456") {
		t.Fatalf("panic recovery leaked secret: %s", panicRec.Body.String())
	}

	// 6. Double Start() and Start() after Stop() fail cleanly
	lifeSrv, err := NewHybridProxyServer(ServerOptions{Host: "127.0.0.1", Port: 0, Logger: &silentLogger{}})
	if err != nil {
		t.Fatalf("NewHybridProxyServer lifecycle: %v", err)
	}
	if _, err := lifeSrv.Start(); err != nil {
		t.Fatalf("first Start failed: %v", err)
	}
	if _, err := lifeSrv.Start(); err == nil {
		t.Fatalf("second Start should fail")
	}
	_ = lifeSrv.Stop(250 * time.Millisecond)
	if _, err := lifeSrv.Start(); err == nil {
		t.Fatalf("Start after Stop should fail")
	}

	// 7. Synthetic M1650 Google fallback rewrites "model" in forwarded request, M1700 passes through,
	//    and failover from OpenRouter (model with '/') to GenAI succeeds!
	var mu sync.Mutex
	var forwardedModels []string
	var genAICalledPath string
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1internal:fetchAvailableModels") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":{"gemini-2.5-pro-high":{"displayName":"Gemini 2.5 Pro","model":"MODEL_PLACEHOLDER_M26"}},"agentModelSorts":[]}`))
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		forwardedModels = append(forwardedModels, asString(req["model"]))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"googleOk":true}}`))
	}))
	defer mockGoogle.Close()

	mockGenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		genAICalledPath = r.URL.Path
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"GenAI Failover OK"}]},"finishReason":"STOP"}]}`))
	}))
	defer mockGenAI.Close()

	cfg := map[string]any{
		"schemaVersion":     2,
		"enabled":           true,
		"multiProviderMode": true,
		"activeProfileId":   "p_or",
		"autoFailover":      true,
		"profiles": []any{
			map[string]any{
				"id":           "p_or",
				"name":         "OpenRouter",
				"providerId":   "openrouter",
				"apiKey":       "sk-or-test-key",
				"baseUrl":      "https://openrouter.ai/api/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"priority":     0,
				"models":       []any{map[string]any{"modelId": "anthropic/claude-sonnet-4", "enabled": true}},
			},
			map[string]any{
				"id":           "p_gem",
				"name":         "Gemini Backup",
				"providerId":   "gemini",
				"apiKey":       "AIza-backup-key-1234567890",
				"baseUrl":      mockGenAI.URL,
				"wireProtocol": "genai",
				"enabled":      true,
				"priority":     1,
				"models":       []any{map[string]any{"modelId": "gemini-2.5-pro", "supportsThinking": true, "enabled": true}},
			},
		},
	}
	health := NewAiProfileHealth()
	health.RecordFailure("p_or", ClassifyHTTPFailure(402, "out of credits", "", 300_000, time.Now().UnixMilli(), nil), time.Now().UnixMilli())

	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:           "127.0.0.1",
		Port:           0,
		InitialConfig:  cfg,
		Health:         health,
		CloudCodeHosts: []string{mockGoogle.URL},
		Logger:         &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer failover: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proxy.Stop(250 * time.Millisecond)

	client := testAuthedClient(proxy)
	// Populate SyntheticOrchestratorFallbackModel = "gemini-2.5-pro-high" via fetchAvailableModels
	respCat, err := client.Post(info.CloudCodeURL+"/v1internal:fetchAvailableModels", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("fetchAvailableModels: %v", err)
	}
	_ = respCat.Body.Close()

	// Send MODEL_PLACEHOLDER_M1650 -> must rewrite to "gemini-2.5-pro-high" before forwarding to Google!
	respM1650, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"MODEL_PLACEHOLDER_M1650","request":{"contents":[]}}`))
	if err != nil {
		t.Fatalf("M1650: %v", err)
	}
	_ = respM1650.Body.Close()
	if respM1650.StatusCode != http.StatusOK {
		t.Fatalf("M1650 status = %d, want 200", respM1650.StatusCode)
	}

	// Send out-of-range MODEL_PLACEHOLDER_M1700 -> must pass through to Google instead of 400!
	respM1700, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"MODEL_PLACEHOLDER_M1700","request":{"contents":[]}}`))
	if err != nil {
		t.Fatalf("M1700: %v", err)
	}
	_ = respM1700.Body.Close()
	if respM1700.StatusCode != http.StatusOK {
		t.Fatalf("M1700 status = %d, want 200", respM1700.StatusCode)
	}

	mu.Lock()
	gotFwd := append([]string(nil), forwardedModels...)
	mu.Unlock()
	if len(gotFwd) != 2 || gotFwd[0] != "gemini-2.5-pro-high" || gotFwd[1] != "MODEL_PLACEHOLDER_M1700" {
		t.Fatalf("unexpected forwarded models to Google: %+v", gotFwd)
	}

	// Failover from hard-blocked OpenRouter (slash model ID) to Gemini GenAI backup
	respFO, err := client.Post(info.CloudCodeURL+"/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"agy-byok::p_or::anthropic/claude-sonnet-4","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	if err != nil {
		t.Fatalf("OpenRouter->GenAI failover: %v", err)
	}
	foBody, _ := io.ReadAll(respFO.Body)
	_ = respFO.Body.Close()
	if respFO.StatusCode != http.StatusOK || !strings.Contains(string(foBody), "GenAI Failover OK") {
		t.Fatalf("OpenRouter->GenAI failover failed: status=%d body=%s", respFO.StatusCode, string(foBody))
	}
	mu.Lock()
	gotPath := genAICalledPath
	mu.Unlock()
	if !strings.Contains(gotPath, "/models/gemini-2.5-pro:generateContent") {
		t.Fatalf("unexpected GenAI failover path: %q", gotPath)
	}

	// 8. idleTimeoutReadCloser cancels stalled reader cleanly
	pr, pw := io.Pipe()
	defer pw.Close()
	cancelled := make(chan struct{})
	wrapped := newIdleTimeoutReadCloser(pr, 40*time.Millisecond, func() {
		close(cancelled)
		_ = pr.Close()
	})
	defer wrapped.Close()
	buf := make([]byte, 16)
	_, readErr := wrapped.Read(buf)
	if readErr == nil {
		t.Fatalf("expected read error after idle timeout")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatalf("expected idle timeout cancel callback to fire")
	}
}

func TestPersistCurrentStateConcurrencyNoStaleOverwrite(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "byok_config.json")
	initCfg := map[string]any{
		"schemaVersion": 2,
		"enabled":       true,
		"profiles":      []any{},
	}
	if _, err := SaveStoredState(cfgPath, initCfg, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState init: %v", err)
	}

	srv, err := NewHybridProxyServer(ServerOptions{
		Host:       "127.0.0.1",
		Port:       0,
		ConfigPath: cfgPath,
		Logger:     &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-startCh
			key := fmt.Sprintf("prof_test::model-%02d", id)
			srv.stateMu.Lock()
			srv.state.slotMap[key] = 1500 + id
			srv.stateMu.Unlock()
			srv.persistCurrentState()
		}(i)
	}
	close(startCh)
	wg.Wait()

	loaded, err := LoadStoredState(cfgPath)
	if err != nil {
		t.Fatalf("LoadStoredState after concurrent persists: %v", err)
	}
	if len(loaded.SlotMap) != workers {
		t.Fatalf("stale overwrite detected: disk slotMap has %d entries, want %d (%v)", len(loaded.SlotMap), workers, loaded.SlotMap)
	}
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("prof_test::model-%02d", i)
		if loaded.SlotMap[key] != 1500+i {
			t.Fatalf("missing or wrong slot for %s: got %d, want %d", key, loaded.SlotMap[key], 1500+i)
		}
	}
	srv.stateMu.Lock()
	inMemHash := srv.state.configHash
	srv.stateMu.Unlock()
	if inMemHash != loaded.ConfigHash {
		t.Fatalf("in-memory configHash %q diverged from disk %q", inMemHash, loaded.ConfigHash)
	}
}

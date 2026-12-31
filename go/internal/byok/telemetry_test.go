package byok

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTelemetryStoreRecordQueryPersistAndReset(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, telemetryFileName)
	store := NewTelemetryStore(path)

	now := time.Now().UTC().UnixMilli()
	store.Record(TelemetryRecord{
		TsMs:           now - 2*60*1000,
		ModelID:        "gemini-helium",
		ModelLabel:     "Gemini Helium",
		Provider:       "google",
		AccountID:      "google:main",
		AccountLabel:   "Google Main",
		Pool:           "google",
		Status:         200,
		InputTokens:    1200,
		OutputTokens:   400,
		CachedTokens:   3000,
		TotalTokens:    1600,
		DNSAuthMs:      20,
		TTFTMs:         250,
		StreamMs:       5000,
		TotalLatencyMs: 5250,
		TokPerSec:      80.0,
	})
	store.Record(TelemetryRecord{
		TsMs:           now - 1*60*1000,
		ModelID:        "grok-4.7",
		ModelLabel:     "grok-4.7",
		Provider:       "xai",
		AccountID:      "byok:xai-1",
		AccountLabel:   "Custom Key xAI",
		Pool:           "byok",
		Status:         429,
		InputTokens:    500,
		OutputTokens:   0,
		TotalTokens:    500,
		TotalLatencyMs: 900,
		ErrorSnippet:   "Rate limit exceeded Bearer sk-secret-should-redact-1234567890",
	})
	store.Flush()

	// Ensure persistence file exists and secrets were redacted
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read persisted telemetry: %v", err)
	}
	if strings.Contains(string(raw), "sk-secret-should-redact") {
		t.Fatalf("secret leaked into persisted telemetry JSON")
	}

	// Reload in a fresh store to verify 30-day persistence across restarts
	reloaded := NewTelemetryStore(path)
	snapHour := reloaded.Query(TelemetryQuery{Range: "hour"})
	if !snapHour.OK || snapHour.Summary.RequestCount != 2 {
		t.Fatalf("expected 2 requests in hour snapshot, got %+v", snapHour.Summary)
	}
	if snapHour.Summary.RateLimitCount != 1 || snapHour.Summary.ErrorCount != 1 {
		t.Fatalf("expected 1 rate limit & error, got %+v", snapHour.Summary)
	}
	if len(snapHour.Heatmap) != 30 {
		t.Fatalf("expected 30 heatmap days, got %d", len(snapHour.Heatmap))
	}
	if snapHour.Summary.CachedTokens != 3000 || snapHour.Summary.InputTokens != 1700 || snapHour.Summary.OutputTokens != 400 {
		t.Fatalf("unexpected token totals: %+v", snapHour.Summary)
	}

	// Filter by model
	snapModel := reloaded.Query(TelemetryQuery{Range: "day", Model: "gemini-helium"})
	if snapModel.Summary.RequestCount != 1 || snapModel.Summary.TokPerSec != 80.0 {
		t.Fatalf("unexpected model-filtered snapshot: %+v", snapModel.Summary)
	}

	// Filter by account/status
	snapRL := reloaded.Query(TelemetryQuery{Range: "month", Account: "byok", Status: "rate_limit"})
	if snapRL.Summary.RequestCount != 1 || snapRL.Accounts[0].AccountID != "byok:xai-1" {
		t.Fatalf("unexpected status-filtered snapshot: %+v", snapRL.Summary)
	}

	// Active stream status flips live status to streaming
	endStream := reloaded.BeginStream()
	reloaded.UpdateLiveTPS(64.5)
	liveSnap := reloaded.Query(TelemetryQuery{Range: "hour"})
	if liveSnap.Live.Status != "streaming" || liveSnap.Live.ActiveStreams != 1 || liveSnap.Live.LiveTokPerSec != 64.5 {
		t.Fatalf("unexpected live streaming state: %+v", liveSnap.Live)
	}
	endStream()

	// Reset clears everything
	reloaded.Reset()
	afterReset := reloaded.Query(TelemetryQuery{Range: "month"})
	if afterReset.Summary.RequestCount != 0 || len(afterReset.Recent) != 0 {
		t.Fatalf("expected empty telemetry after reset, got %+v", afterReset.Summary)
	}
}

func TestTelemetryHTTPRoutesAndUsageParsing(t *testing.T) {
	srv, err := NewHybridProxyServer(ServerOptions{
		Host: "127.0.0.1",
		Port: 0,
		ConfigPath: filepath.Join(t.TempDir(), "ai_config.json"),
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	defer srv.Stop(100 * time.Millisecond)

	srv.Telemetry().Record(TelemetryRecord{
		ModelID:        "gemini-carbon",
		AccountID:      "google:active",
		Pool:           "google",
		Status:         200,
		InputTokens:    100,
		OutputTokens:   50,
		CachedTokens:   20,
		TotalLatencyMs: 1000,
		TTFTMs:         200,
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/telemetry?range=day", nil)
	req.Header.Set(HeaderByokToken, srv.AuthToken())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /telemetry status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap TelemetrySnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal telemetry response: %v", err)
	}
	if snap.Summary.RequestCount != 1 || snap.Summary.TotalTokens != 150 {
		t.Fatalf("unexpected HTTP telemetry summary: %+v", snap.Summary)
	}

	// Verify SSE usage parsing
	u, ok := ExtractUsageFromSSELine([]byte(`data: {"response":{"modelVersion":"gemini-2.5-flash","usageMetadata":{"promptTokenCount":80,"candidatesTokenCount":40,"cachedContentTokenCount":10,"totalTokenCount":120}}}`))
	if !ok || u.InputTokens != 80 || u.OutputTokens != 40 || u.CachedTokens != 10 || u.ModelVersion != "gemini-2.5-flash" {
		t.Fatalf("unexpected SSE usage: ok=%v u=%+v", ok, u)
	}

	// Unauthorized request must be rejected
	unauthReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/telemetry", nil)
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /telemetry, got %d", unauthRec.Code)
	}

	// Reset endpoint
	rstReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/telemetry/reset", nil)
	rstReq.Header.Set(HeaderByokToken, srv.AuthToken())
	rstRec := httptest.NewRecorder()
	srv.ServeHTTP(rstRec, rstReq)
	if rstRec.Code != http.StatusOK {
		t.Fatalf("POST /telemetry/reset status=%d", rstRec.Code)
	}
	if srv.Telemetry().Query(TelemetryQuery{Range: "month"}).Summary.RequestCount != 0 {
		t.Fatalf("expected 0 requests after POST /telemetry/reset")
	}
}

func TestTelemetryWeightedTPSAndShortStreamGuard(t *testing.T) {
	store := NewTelemetryStore("")
	now := time.Now().UTC().UnixMilli()

	// Burst/buffered response: 10ms streamMs with 400 output tokens must fall back to totalLatencyMs (2000ms -> 200 tok/s)
	store.Record(TelemetryRecord{
		TsMs:           now - 30_000,
		ModelID:        "gemini-burst",
		AccountID:      "google:main",
		Pool:           "google",
		Status:         200,
		InputTokens:    100,
		OutputTokens:   400,
		TTFTMs:         1990,
		StreamMs:       10,
		TotalLatencyMs: 2000,
	})
	// Slower, larger response: 1000 output tokens over 5000ms streamMs -> 200 tok/s
	store.Record(TelemetryRecord{
		TsMs:           now - 20_000,
		ModelID:        "gemini-large",
		AccountID:      "google:main",
		Pool:           "google",
		Status:         200,
		InputTokens:    500,
		OutputTokens:   1000,
		TTFTMs:         500,
		StreamMs:       5000,
		TotalLatencyMs: 5500,
	})
	// Tiny outlier request: 100 output tokens over 1000ms streamMs -> 100 tok/s
	store.Record(TelemetryRecord{
		TsMs:           now - 10_000,
		ModelID:        "gemini-small",
		AccountID:      "google:main",
		Pool:           "google",
		Status:         200,
		InputTokens:    50,
		OutputTokens:   100,
		TTFTMs:         200,
		StreamMs:       1000,
		TotalLatencyMs: 1200,
	})

	snap := store.Query(TelemetryQuery{Range: "day"})
	// Total weighted: (400 + 1000 + 100) / ((2000 + 5000 + 1000) / 1000) = 1500 / 8.0 = 187.5 tok/s
	if snap.Summary.TokPerSec != 187.5 {
		t.Fatalf("expected weighted tok/s 187.5, got %v", snap.Summary.TokPerSec)
	}
	for _, r := range snap.Recent {
		if r.ModelID == "gemini-burst" && r.TokPerSec != 200.0 {
			t.Fatalf("expected short-stream burst request tok/s 200.0, got %v", r.TokPerSec)
		}
	}

	// Capture writer ignores header/empty SSE frames for TTFT & handles non-streaming as streamMs=0
	nonStreamRec := httptest.NewRecorder()
	twNon := newTelemetryCaptureWriter(nonStreamRec, store, false)
	twNon.WriteHeader(http.StatusOK)
	_, _ = twNon.Write([]byte(`{"response":{"usageMetadata":{"promptTokenCount":50,"candidatesTokenCount":25,"totalTokenCount":75}}}`))
	twNon.finalize(TelemetryRecord{ModelID: "gemini-nonstream", AccountID: "google:main", Pool: "google"})

	afterNon := store.Query(TelemetryQuery{Range: "hour", Model: "gemini-nonstream"})
	if len(afterNon.Recent) != 1 || afterNon.Recent[0].StreamMs != 0 || afterNon.Recent[0].TTFTMs != afterNon.Recent[0].TotalLatencyMs {
		t.Fatalf("expected non-streaming streamMs=0 & ttft==total, got %+v", afterNon.Recent)
	}

	if sseLineHasTokenContent([]byte("HTTP/1.1 200 OK")) || sseLineHasTokenContent([]byte("data: {}")) {
		t.Fatalf("non-content line incorrectly flagged as token content")
	}
	if !sseLineHasTokenContent([]byte(`data: {"response":{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]}}`)) {
		t.Fatalf("content SSE chunk not detected as token content")
	}
}

func TestTelemetryRawEndpointAndMultiProviderUsage(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"enabled":true,"profiles":[]}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	srv, err := NewHybridProxyServer(ServerOptions{
		Host:       "127.0.0.1",
		Port:       0,
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	defer srv.Stop(100 * time.Millisecond)

	providers := []struct {
		model    string
		provider string
		account  string
		pool     string
	}{
		{"grok-4.7", "xai", "byok:prof_xai", "byok"},
		{"claude-sonnet-4", "commandcode", "byok:prof_cc", "byok"},
		{"gpt-5", "opencode", "byok:prof_oc", "byok"},
		{"future-v1", "future-provider", "byok:prof_future", "byok"},
	}
	for _, p := range providers {
		srv.Telemetry().Record(TelemetryRecord{
			ModelID:        p.model,
			Provider:       p.provider,
			AccountID:      p.account,
			Pool:           p.pool,
			Status:         200,
			InputTokens:    120,
			OutputTokens:   30,
			TotalLatencyMs: 500,
		})
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/telemetry?raw=1", nil)
	req.Header.Set(HeaderByokToken, srv.AuthToken())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /telemetry?raw=1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var raw TelemetryRawSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal raw snapshot: %v", err)
	}
	if len(raw.Recent) != len(providers) || len(raw.Hourly) == 0 || len(raw.Daily) == 0 {
		t.Fatalf("unexpected raw snapshot counts: recent=%d hourly=%d daily=%d", len(raw.Recent), len(raw.Hourly), len(raw.Daily))
	}

	// Unauthenticated raw request must be rejected.
	unauthReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/telemetry?raw=1", nil)
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /telemetry?raw=1, got %d", unauthRec.Code)
	}

	// OpenAI and Anthropic usage fallback parsing.
	oai := ParseUsageFromJSONPayload([]byte(`{"model":"grok-4.7","usage":{"prompt_tokens":90,"completion_tokens":45,"total_tokens":135,"prompt_tokens_details":{"cached_tokens":20}}}`))
	if oai.ModelVersion != "grok-4.7" || oai.InputTokens != 90 || oai.OutputTokens != 45 || oai.CachedTokens != 20 || oai.TotalTokens != 135 {
		t.Fatalf("unexpected OpenAI usage parse: %+v", oai)
	}
	anth := ParseUsageFromJSONPayload([]byte(`{"model":"claude-sonnet-4","usage":{"input_tokens":60,"output_tokens":30,"cache_read_input_tokens":15}}`))
	if anth.ModelVersion != "claude-sonnet-4" || anth.InputTokens != 60 || anth.OutputTokens != 30 || anth.CachedTokens != 15 || anth.TotalTokens != 90 {
		t.Fatalf("unexpected Anthropic usage parse: %+v", anth)
	}
}

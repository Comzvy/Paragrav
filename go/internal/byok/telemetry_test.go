package byok

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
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
		Host:       "127.0.0.1",
		Port:       0,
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

func TestTelemetryStatusFilterMixedBucketAndHeatmap(t *testing.T) {
	nowTime := time.Now().UTC()
	now := nowTime.UnixMilli()
	hourKey := nowTime.Format("2006-01-02T15")
	hourTs := nowTime.Truncate(time.Hour).UnixMilli()
	dayKey := nowTime.Format("2006-01-02")
	dayTs := time.Date(nowTime.Year(), nowTime.Month(), nowTime.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()

	// Explicit mixed-bucket store (one day bucket containing 1 OK + 1 Error, no recent).
	mixed := NewTelemetryStore("")
	okRec := TelemetryRecord{
		TsMs:           now - 2000,
		ModelID:        "gemini-mixed",
		AccountID:      "google:a1",
		Pool:           "google",
		Status:         200,
		StatusCategory: "ok",
		InputTokens:    100,
		OutputTokens:   50,
		TotalTokens:    150,
		TotalLatencyMs: 1000,
	}
	errRec := TelemetryRecord{
		TsMs:           now - 1000,
		ModelID:        "gemini-mixed",
		AccountID:      "google:a1",
		Pool:           "google",
		Status:         500,
		StatusCategory: "error",
		InputTokens:    10,
		OutputTokens:   0,
		TotalTokens:    10,
		TotalLatencyMs: 200,
	}
	mixed.mu.Lock()
	mixed.mergeIntoBucket(mixed.hourly, hourKey, hourTs, okRec)
	mixed.mergeIntoBucket(mixed.hourly, hourKey, hourTs, errRec)
	mixed.mergeIntoBucket(mixed.daily, dayKey, dayTs, okRec)
	mixed.mergeIntoBucket(mixed.daily, dayKey, dayTs, errRec)
	mixed.mu.Unlock()

	mixedErr := mixed.Query(TelemetryQuery{Range: "day", Status: "error"})
	if mixedErr.Summary.RequestCount != 1 || mixedErr.Summary.ErrorCount != 1 || mixedErr.Summary.TotalTokens != 10 {
		t.Fatalf("expected mixed bucket status=error to isolate error record, got %+v", mixedErr.Summary)
	}
	if mixedErr.Heatmap[29].RequestCount != 1 || mixedErr.Heatmap[29].TotalTokens != 10 {
		t.Fatalf("expected mixed bucket heatmap status=error to isolate 1 req/10 tok, got %+v", mixedErr.Heatmap[29])
	}
	mixedOk := mixed.Query(TelemetryQuery{Range: "month", Status: "ok"})
	if mixedOk.Summary.RequestCount != 1 || mixedOk.Summary.ErrorCount != 0 || mixedOk.Summary.TotalTokens != 150 {
		t.Fatalf("expected mixed bucket status=ok to isolate ok record, got %+v", mixedOk.Summary)
	}
	if mixedOk.Heatmap[29].RequestCount != 1 || mixedOk.Heatmap[29].TotalTokens != 150 {
		t.Fatalf("expected mixed bucket heatmap status=ok to isolate 1 req/150 tok, got %+v", mixedOk.Heatmap[29])
	}
}

func TestTelemetryRecentRangeLimitAndEmptyP95(t *testing.T) {
	store := NewTelemetryStore("")
	now := time.Now().UTC().UnixMilli()
	store.Record(TelemetryRecord{
		ID:             "old_1",
		TsMs:           now - 5*3600*1000,
		ModelID:        "gemini-old",
		TotalLatencyMs: 4000,
	})
	store.Record(TelemetryRecord{
		ID:             "recent_1",
		TsMs:           now - 10_000,
		ModelID:        "gemini-new",
		TotalLatencyMs: 1000,
	})
	store.Record(TelemetryRecord{
		ID:             "recent_2",
		TsMs:           now - 5_000,
		ModelID:        "gemini-new",
		TotalLatencyMs: 1000,
	})

	hourSnap := store.Query(TelemetryQuery{Range: "hour"})
	if len(hourSnap.Recent) != 2 || hourSnap.Recent[0].ID != "recent_2" {
		t.Fatalf("expected 2 recent records in hour range, got %+v", hourSnap.Recent)
	}

	limSnap := store.Query(TelemetryQuery{Range: "day", Limit: 1})
	if len(limSnap.Recent) != 1 || limSnap.Recent[0].ID != "recent_2" {
		t.Fatalf("expected limit=1 recent_2, got %+v", limSnap.Recent)
	}

	// Synthetic store with bucket-only old record (no recent samples in day cutoff) must not fabricate P95.
	store2 := NewTelemetryStore("")
	nowTime := time.UnixMilli(now).UTC()
	oldTime := nowTime.Add(-5 * time.Hour)
	oldHourKey := oldTime.Format("2006-01-02T15")
	store2.mu.Lock()
	store2.mergeIntoBucket(store2.hourly, oldHourKey, oldTime.Truncate(time.Hour).UnixMilli(), TelemetryRecord{
		TsMs:           oldTime.UnixMilli(),
		ModelID:        "m-old-only",
		Status:         200,
		TotalLatencyMs: 4000,
	})
	store2.mu.Unlock()
	daySnap := store2.Query(TelemetryQuery{Range: "day"})
	if daySnap.Summary.AvgLatencyMs != 4000 || daySnap.Summary.P50Ms != 4000 || daySnap.Summary.P95Ms != 0 || daySnap.Summary.LatencySampleCount != 0 {
		t.Fatalf("expected non-fabricated P95=0, got %+v", daySnap.Summary)
	}
}

func TestTelemetryModelRateLimitParityAndAccountSeriesTPS(t *testing.T) {
	store := NewTelemetryStore("")
	now := time.Now().UTC().UnixMilli()
	for i := 0; i < 4; i++ {
		status := 429
		if i == 0 {
			status = 200
		}
		store.Record(TelemetryRecord{
			TsMs:           now - int64(i+1)*1000,
			ModelID:        "grok-4.7",
			Provider:       "xai",
			AccountID:      "byok:prof_xai",
			Pool:           "byok",
			Status:         status,
			InputTokens:    100,
			OutputTokens:   50,
			TotalTokens:    150,
			TotalLatencyMs: 1000,
		})
	}
	snap := store.Query(TelemetryQuery{Range: "day"})
	if len(snap.Models) != 1 || snap.Models[0].Status != "degraded" {
		t.Fatalf("expected 75%% 429 model to be degraded (not error), got %+v", snap.Models)
	}
	if len(snap.Accounts) != 1 || len(snap.Accounts[0].SeriesTPS) != len(snap.Series) {
		t.Fatalf("expected account seriesTps aligned with series, got %+v", snap.Accounts)
	}
}

func TestTelemetryReasoningTokensCacheHitRateAndUTF8Truncate(t *testing.T) {
	gem := ParseUsageFromJSONPayload([]byte(`{"response":{"modelVersion":"gemini-3.5-pro","usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":100,"thoughtsTokenCount":200,"cachedContentTokenCount":400,"totalTokenCount":1300}}}`))
	if gem.ReasoningTokens != 200 || !gem.PromptIncludesCache {
		t.Fatalf("expected Gemini reasoningTokens=200 PromptIncludesCache=true, got %+v", gem)
	}
	anth := ParseUsageFromJSONPayload([]byte(`{"model":"claude-sonnet-4","usage":{"input_tokens":600,"output_tokens":100,"cache_read_input_tokens":400}}`))
	if anth.PromptIncludesCache {
		t.Fatalf("expected Anthropic PromptIncludesCache=false, got %+v", anth)
	}

	store := NewTelemetryStore("")
	now := time.Now().UTC().UnixMilli()
	store.Record(TelemetryRecord{
		TsMs:                now - 1000,
		ModelID:             "gemini-3.5-pro",
		AccountID:           "google:a1",
		Pool:                "google",
		Status:              200,
		InputTokens:         1000,
		OutputTokens:        100,
		CachedTokens:        400,
		TotalTokens:         1300,
		ReasoningTokens:     200,
		PromptIncludesCache: true,
		TotalLatencyMs:      1000,
	})
	snap := store.Query(TelemetryQuery{Range: "day"})
	if snap.Summary.CacheHitRate != 40.0 || snap.Models[0].CacheHitRate != 40.0 || snap.Accounts[0].CacheHitRate != 40.0 {
		t.Fatalf("expected 40.0%% cache hit rate across summary/models/accounts, got sum=%v/%v/%v", snap.Summary.CacheHitRate, snap.Models[0].CacheHitRate, snap.Accounts[0].CacheHitRate)
	}
	if len(snap.Recent) != 1 || snap.Recent[0].ReasoningTokens != 200 {
		t.Fatalf("expected reasoningTokens preserved in recent, got %+v", snap.Recent)
	}

	// Multi-byte UTF-8 truncation must remain valid UTF-8.
	utf := strings.Repeat("é", 200)
	tr := truncateText(utf, 180)
	if !strings.HasSuffix(tr, "…") || strings.ContainsRune(tr, '\uFFFD') {
		t.Fatalf("invalid UTF-8 truncation result")
	}
}

type failingReadCloser struct {
	data []byte
	sent bool
}

func (f *failingReadCloser) Read(p []byte) (int, error) {
	if !f.sent {
		f.sent = true
		n := copy(p, f.data)
		return n, nil
	}
	return 0, errors.New("upstream stream reset")
}

func (f *failingReadCloser) Close() error { return nil }

func TestTelemetryMidStreamAbortAndGzipDecode(t *testing.T) {
	store := NewTelemetryStore("")
	now := time.Now().UnixMilli()
	_ = now

	// 1. Mid-stream abort records non-200 error status instead of 200 OK.
	rawSse := []byte("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]}}]}}\n")
	tw := newTelemetryCaptureWriter(httptest.NewRecorder(), store, true)
	tw.WriteHeader(http.StatusOK)
	_, _ = tw.Write(rawSse)
	tw.finalize(TelemetryRecord{
		ModelID:      "gemini-stream",
		Status:       http.StatusBadGateway,
		ErrorSnippet: "upstream stream reset",
	})
	snap := store.Query(TelemetryQuery{Range: "hour", Model: "gemini-stream"})
	if len(snap.Recent) != 1 || snap.Recent[0].Status != http.StatusBadGateway || snap.Recent[0].StatusCategory != "error" {
		t.Fatalf("expected mid-stream abort recorded as 502 error, got %+v", snap.Recent)
	}

	// 2. Gzipped non-streaming JSON decoded before token extraction.
	var gz bytes.Buffer
	gw := gzip.NewWriter(&gz)
	_, _ = gw.Write([]byte(`{"response":{"modelVersion":"gemini-gz","usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":40,"cachedContentTokenCount":20,"totalTokenCount":160}}}`))
	_ = gw.Close()

	plain, err := DecodeEncodedBuffer(gz.Bytes(), "gzip", MaxRequestBodyBytes)
	if err != nil {
		t.Fatalf("DecodeEncodedBuffer gzip: %v", err)
	}
	twGz := newTelemetryCaptureWriter(httptest.NewRecorder(), store, false)
	twGz.WriteHeader(http.StatusOK)
	twGz.observeDecoded(plain)
	twGz.finalize(TelemetryRecord{ModelID: "gemini-gz"})
	gzSnap := store.Query(TelemetryQuery{Range: "hour", Model: "gemini-gz"})
	if len(gzSnap.Recent) != 1 || gzSnap.Recent[0].InputTokens != 120 || gzSnap.Recent[0].OutputTokens != 40 || gzSnap.Recent[0].TotalTokens != 160 {
		t.Fatalf("expected decoded gzip usage tokens, got %+v", gzSnap.Recent)
	}
}

func TestTelemetrySmartSLOLargeContextAndStrictMode(t *testing.T) {
	store := NewTelemetryStore("")
	now := time.Now().UTC().UnixMilli()
	// 634K prompt with 9.4s latency is fast (~67K prefill tok/s) and must be OK under Smart SLO.
	store.Record(TelemetryRecord{
		TsMs:           now - 10_000,
		ModelID:        "deepseek/deepseek-v4.1-flash",
		AccountID:      "google:acct_1",
		Pool:           "google",
		Status:         200,
		InputTokens:    634_000,
		OutputTokens:   410,
		TotalTokens:    634_410,
		TTFTMs:         8_400,
		StreamMs:       1_000,
		TotalLatencyMs: 9_400,
		DNSAuthMs:      48,
	})
	smart := store.Query(TelemetryQuery{Range: "day", SLOMode: "smart"})
	if smart.Summary.ServiceStatus != "operational" {
		t.Fatalf("expected Smart SLO operational for 634K context @ 9.4s, got %s", smart.Summary.ServiceStatus)
	}
	if len(smart.Models) != 1 || smart.Models[0].Status != "operational" {
		t.Fatalf("expected model operational under Smart SLO, got %+v", smart.Models)
	}
	if smart.Summary.DecodeTokPerSec != 410.0 || smart.Summary.PrefillTokPerSec != 75476.2 {
		t.Fatalf("unexpected decode/prefill speed: decode=%v prefill=%v", smart.Summary.DecodeTokPerSec, smart.Summary.PrefillTokPerSec)
	}
	if smart.Summary.AvgPromptTokens != 634_000 || smart.Summary.P99Ms != 9_400 {
		t.Fatalf("unexpected avgPrompt/p99: avg=%d p99=%d", smart.Summary.AvgPromptTokens, smart.Summary.P99Ms)
	}

	// Under strict SLO, >=5s entity avg latency is still flagged degraded.
	strict := store.Query(TelemetryQuery{Range: "day", SLOMode: "strict"})
	if strict.Summary.ServiceStatus != "degraded" || strict.Models[0].Status != "degraded" {
		t.Fatalf("expected strict SLO degraded, got sum=%s model=%s", strict.Summary.ServiceStatus, strict.Models[0].Status)
	}
}

func TestTelemetryV2FinOpsReasoningWaterfallAndRanges(t *testing.T) {
	store := NewTelemetryStore("")
	now := time.Now().UTC().UnixMilli()

	// 1. Gemini-style record where InputTokens includes CachedTokens.
	store.Record(TelemetryRecord{
		TsMs:                now - 5*60_000,
		ModelID:             "gemini-helium-high",
		ModelLabel:          "gemini-helium-high",
		Provider:            "google",
		AccountID:           "google:main",
		Pool:                "google",
		Status:              200,
		InputTokens:         100_000,
		OutputTokens:        200,
		CachedTokens:        40_000,
		ReasoningTokens:     500,
		TotalTokens:         100_700,
		PromptIncludesCache: true,
		TTFTMs:              2_000,
		StreamMs:            1_000,
		TotalLatencyMs:      3_050,
	})
	// 2. Short-burst Anthropic-style record where InputTokens excludes CachedTokens.
	store.Record(TelemetryRecord{
		TsMs:                now - 4*60_000,
		ModelID:             "claude-sonnet-4",
		ModelLabel:          "claude-sonnet-4",
		Provider:            "commandcode",
		AccountID:           "byok:prof_cc",
		Pool:                "byok",
		Status:              200,
		InputTokens:         2_000,
		OutputTokens:        60,
		CachedTokens:        1_000,
		TotalTokens:         2_060,
		PromptIncludesCache: false,
		TTFTMs:              1_200,
		StreamMs:            80,
		TotalLatencyMs:      1_280,
	})
	// 3. Cached zero-hit DeepSeek large context to trigger Optimization Advisor insight.
	for i := 0; i < 3; i++ {
		store.Record(TelemetryRecord{
			TsMs:           now - int64(i+1)*30_000,
			ModelID:        "deepseek/deepseek-v4.1-flash",
			ModelLabel:     "deepseek/deepseek-v4.1-flash",
			Provider:       "commandcode",
			AccountID:      "byok:prof_cc",
			Pool:           "byok",
			Status:         200,
			InputTokens:    300_000,
			OutputTokens:   300,
			CachedTokens:   0,
			TotalTokens:    300_300,
			TTFTMs:         6_000,
			StreamMs:       1_000,
			TotalLatencyMs: 7_000,
		})
	}
	// 4. 429 rate limit record for error taxonomy.
	store.Record(TelemetryRecord{
		TsMs:           now - 20_000,
		ModelID:        "deepseek/deepseek-v4.1-flash",
		Provider:       "commandcode",
		AccountID:      "byok:prof_cc",
		Pool:           "byok",
		Status:         429,
		InputTokens:    500,
		TotalLatencyMs: 300,
	})

	snap := store.Query(TelemetryQuery{Range: "day"})
	if snap.Summary.UncachedInputTokens != 60_000+2_000+900_000+500 {
		t.Fatalf("expected uncached input without double-counting cache, got %d", snap.Summary.UncachedInputTokens)
	}
	if snap.Summary.ReasoningTokens != 500 {
		t.Fatalf("expected reasoningTokens=500, got %d", snap.Summary.ReasoningTokens)
	}
	if snap.Summary.EstCostUSD <= 0 || snap.Summary.CacheSavingsUSD <= 0 {
		t.Fatalf("expected positive FinOps cost/savings, got cost=%v saved=%v", snap.Summary.EstCostUSD, snap.Summary.CacheSavingsUSD)
	}
	// Verify short-burst detection on claude-sonnet-4 record.
	foundClaudeBurst := false
	for _, r := range snap.Recent {
		if r.ModelID == "claude-sonnet-4" {
			foundClaudeBurst = r.IsShortBurst && r.DecodeTokPerSec == 0
		}
	}
	if !foundClaudeBurst {
		t.Fatalf("expected claude-sonnet-4 to be flagged IsShortBurst with DecodeTokPerSec=0")
	}
	// Price overrides must recompute cost dynamically.
	over := store.Query(TelemetryQuery{
		Range: "day",
		Prices: map[string]TelemetryPriceRate{
			"gemini-helium-high": {Input: 10, CachedInput: 1, Output: 20, Reasoning: 20},
		},
	})
	if over.Summary.EstCostUSD <= snap.Summary.EstCostUSD {
		t.Fatalf("expected overridden price to increase total cost, orig=%v over=%v", snap.Summary.EstCostUSD, over.Summary.EstCostUSD)
	}
	if snap.ErrorTaxonomy.RateLimit != 1 || snap.ErrorTaxonomy.Server5xx != 0 {
		t.Fatalf("unexpected error taxonomy: %+v", snap.ErrorTaxonomy)
	}
	if len(snap.ContextHistogram) != 5 || snap.ContextHistogram[0].Count != 2 || snap.ContextHistogram[2].Count != 1 || snap.ContextHistogram[3].Count != 3 {
		t.Fatalf("unexpected context histogram: %+v", snap.ContextHistogram)
	}
	if len(snap.Punchcard) == 0 || len(snap.Insights) == 0 {
		t.Fatalf("expected punchcard and insights populated: punch=%d insights=%d", len(snap.Punchcard), len(snap.Insights))
	}
	if len(snap.UptimeSlots) != len(snap.Series) {
		t.Fatalf("expected uptimeSlots aligned to series, got %d vs %d", len(snap.UptimeSlots), len(snap.Series))
	}
	// Extended ranges.
	for _, rng := range []string{"15m", "6h", "week"} {
		rs := store.Query(TelemetryQuery{Range: rng})
		if !rs.OK || len(rs.Series) == 0 || rs.Summary.RequestCount != 6 {
			t.Fatalf("range %s failed: ok=%v series=%d req=%d", rng, rs.OK, len(rs.Series), rs.Summary.RequestCount)
		}
	}

	// SSE thinking phase & finishReason capture.
	capStore := NewTelemetryStore("")
	rec := httptest.NewRecorder()
	tw := newTelemetryCaptureWriter(rec, capStore, true)
	tw.WriteHeader(http.StatusOK)
	_, _ = tw.Write([]byte("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hmm\",\"thought\":true}]}}]}}\n"))
	time.Sleep(25 * time.Millisecond)
	_, _ = tw.Write([]byte("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"answer\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":100,\"candidatesTokenCount\":30,\"thoughtsTokenCount\":12,\"totalTokenCount\":130}}}\n"))
	tw.finalize(TelemetryRecord{ModelID: "gemini-thinking", AccountID: "google:main", Pool: "google", Status: 200})
	tsnap := capStore.Query(TelemetryQuery{Range: "hour", Model: "gemini-thinking"})
	if len(tsnap.Recent) != 1 || tsnap.Recent[0].FinishReason != "STOP" || tsnap.Recent[0].ThinkingMs <= 0 {
		t.Fatalf("expected SSE thinkingMs>0 and finishReason=STOP, got %+v", tsnap.Recent)
	}
}

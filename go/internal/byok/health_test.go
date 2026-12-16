package byok

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHealthClassificationAndResetParsing(t *testing.T) {
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC).UnixMilli()

	d401 := ClassifyHTTPFailure(401, `{"error":{"message":"bad key"}}`, "", 300000, now, nil)
	if d401.Category != StatusAuthError || !d401.Permanent || !d401.ShouldFailover {
		t.Fatalf("unexpected 401 decision: %+v", d401)
	}
	d402 := ClassifyHTTPFailure(402, "no credits", "", 300000, now, nil)
	if d402.Category != StatusExhausted || !d402.Permanent {
		t.Fatalf("unexpected 402 decision: %+v", d402)
	}
	d429Rpm := ClassifyHTTPFailure(429, "Requests per minute exceeded", "45", 300000, now, nil)
	if d429Rpm.Category != StatusRateLimited || d429Rpm.CooldownMs != 45000 || d429Rpm.Permanent {
		t.Fatalf("unexpected 429 rpm decision: %+v", d429Rpm)
	}
	daily429 := ClassifyHTTPFailure(429, "Daily quota exhausted, try again in 2 h 15 min", "", 300000, now, nil)
	if daily429.Category != StatusExhausted || daily429.Permanent || daily429.CooldownMs != (2*3600+15*60)*1000 {
		t.Fatalf("unexpected daily 429 decision: %+v", daily429)
	}

	if got := ParseResetDurationMs("", "Limit resets at 14:30 UTC", now); got != 9_000_000 {
		t.Fatalf("UTC clock reset = %d, want 9000000", got)
	}
	if got := ParseResetDurationMs("", "Retry after 2026-12-08T13:00:00Z", now); got != 3_600_000 {
		t.Fatalf("ISO UTC reset = %d, want 3600000", got)
	}
	if got := ParseResetDurationMs("Tue, 08 Dec 2026 12:05:00 GMT", "", now); got != 300_000 {
		t.Fatalf("HTTP-date Retry-After = %d, want 300000", got)
	}

	if d := ClassifyHTTPFailure(503, "upstream unavailable", "", 300000, now, nil); d.Category != StatusServerError {
		t.Fatalf("503 category = %s", d.Category)
	}
	if d := ClassifyHTTPFailure(404, "model_not_found", "", 300000, now, nil); d.Category != StatusModelError {
		t.Fatalf("404 model_not_found category = %s", d.Category)
	}

	// Non-billing 400 validation errors must remain StatusClientError (no failover, not permanent)
	for _, body := range []string{
		`{"error":{"message":"thinking.budget_tokens: Input should be greater than or equal to 1024"}}`,
		`{"message":"insufficient context window for request"}`,
		`{"message":"unbalanced braces in schema"}`,
	} {
		d := ClassifyHTTPFailure(400, body, "", 300000, now, nil)
		if d.Category != StatusClientError || d.ShouldFailover || d.Permanent {
			t.Fatalf("400 validation body %q misclassified: %+v", body, d)
		}
	}

	// Genuine billing 400 classifies as permanent exhausted
	dBill := ClassifyHTTPFailure(400, `{"error":{"message":"Your credit balance is too low to access the Anthropic API"}}`, "", 300000, now, nil)
	if dBill.Category != StatusExhausted || !dBill.Permanent {
		t.Fatalf("billing 400 misclassified: %+v", dBill)
	}
}

func TestJSONFieldExtractionRedactionAndHealthTracker(t *testing.T) {
	if ExtractJSONStringField(`{"message":null,"code":"x"}`, "message") != "" {
		t.Fatalf("null field should return empty")
	}
	if ExtractJSONStringField(`{"message":123,"code":"x"}`, "message") != "" {
		t.Fatalf("numeric field should return empty")
	}
	if ExtractJSONStringField(`{"error":{"message":"real error"}}`, "message") != "real error" {
		t.Fatalf("nested error.message failed")
	}
	if ExtractJSONStringField(`{"message":null,"detail":"truncated`, "message") != "" {
		t.Fatalf("truncated null field grabbed next string")
	}

	netFail := ClassifyNetworkFailure(
		errors.New("connect failed https://user:superpass@relay.example/v1?key=customKey999 x-api-key: mistral_non_sk_987654"),
		300000,
		[]string{"mistral_non_sk_987654"},
	)
	if strings.Contains(netFail.ShortReason, "superpass") ||
		strings.Contains(netFail.ShortReason, "customKey999") ||
		strings.Contains(netFail.ShortReason, "mistral_non_sk_987654") {
		t.Fatalf("network failure leaked secret: %q", netFail.ShortReason)
	}
	if strings.Contains(RedactSensitiveTokens("x-goog-api-key: MyCustomKey123456", nil), "MyCustomKey123456") {
		t.Fatalf("x-goog-api-key not redacted")
	}
	if got := RedactSecrets("Authorization: Bearer ya29.secretToken123456 key=sk-proj-abc123456789"); got != "Authorization: Bearer [REDACTED] key=[REDACTED]" {
		t.Fatalf("RedactSecrets = %q", got)
	}

	now := int64(1796731200000)
	h := NewAiProfileHealth()
	h.RecordFailure("p_auth", ClassifyHTTPFailure(401, "bad key", "", 300000, now, nil), now)
	h.RecordFailure("p_srv", ClassifyHTTPFailure(503, "temp error", "", 300000, now, nil), now)
	h.ClearTransientIfNotExhausted("p_auth")
	h.ClearTransientIfNotExhausted("p_srv")
	if h.GetState("p_auth").Status != StatusAuthError {
		t.Fatalf("ClearTransientIfNotExhausted cleared auth error!")
	}
	if h.GetState("p_srv").Status != StatusHealthy {
		t.Fatalf("ClearTransientIfNotExhausted failed to clear transient server error")
	}

	// Exponential backoff capped at 300s (30s -> 60s -> 120s -> 240s -> 240s)
	dec503 := ClassifyHTTPFailure(503, "down", "", 300000, now, nil)
	h.RecordFailure("p_exp", dec503, now)
	if h.GetCooldownUntilMs("p_exp") != now+30_000 {
		t.Fatalf("1st failure cd = %d", h.GetCooldownUntilMs("p_exp")-now)
	}
	h.RecordFailure("p_exp", dec503, now)
	if h.GetCooldownUntilMs("p_exp") != now+60_000 {
		t.Fatalf("2nd failure cd = %d", h.GetCooldownUntilMs("p_exp")-now)
	}
	h.RecordFailure("p_exp", dec503, now)
	if h.GetCooldownUntilMs("p_exp") != now+120_000 {
		t.Fatalf("3rd failure cd = %d", h.GetCooldownUntilMs("p_exp")-now)
	}
	h.RecordFailure("p_exp", dec503, now)
	if h.GetCooldownUntilMs("p_exp") != now+240_000 {
		t.Fatalf("4th failure cd = %d", h.GetCooldownUntilMs("p_exp")-now)
	}

	// RecentSwitches max 10
	for i := 0; i < 15; i++ {
		h.RecordSwitchEvent(SwitchEvent{TimestampMs: now + int64(i), FromID: "a", ToID: fmt.Sprintf("b%d", i)})
	}
	if len(h.RecentSwitches()) != 10 || h.RecentSwitches()[0].ToID != "b14" {
		t.Fatalf("RecentSwitches cap/order mismatch: %+v", h.RecentSwitches())
	}

	// Concurrent safety under parallel goroutines
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			pid := fmt.Sprintf("p_conc_%d", id)
			h.RecordFailure(pid, dec503, now)
			_ = h.IsInCooldown(pid, now+1000)
			_ = h.IsHardBlocked(pid, now+1000)
			_ = h.ToStatusJSON(now+1000, pid)
			h.RecordSuccess(pid, now+2000)
		}(g)
	}
	wg.Wait()
}

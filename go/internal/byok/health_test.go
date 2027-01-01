package byok

import (
	"errors"
	"fmt"
	"math"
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
	// 429 mentioning both "usage limit" and "per minute" is transient rate limit, not 6h exhaustion.
	rpmUsage429 := ClassifyHTTPFailure(429, "Usage limit reached: too many requests per minute", "2", 300000, now, nil)
	if rpmUsage429.Category != StatusRateLimited || rpmUsage429.Permanent {
		t.Fatalf("unexpected rpm usage limit 429 decision: %+v", rpmUsage429)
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

	// Ordinary 400 text that merely mentions billing/auth words must stay a request error.
	for _, body := range []string{
		`{"error":{"message":"Your credit balance is too low to access the Anthropic API"}}`,
		`{"error":{"message":"tools[0].function.description: text about billing is too long"}}`,
		`{"error":{"message":"authentication header example is invalid JSON"}}`,
		`{"error":{"message":"unauthorized field in schema"}}`,
	} {
		d := ClassifyHTTPFailure(400, body, "", 300000, now, nil)
		if d.Category != StatusClientError || d.ShouldFailover || d.Permanent {
			t.Fatalf("loose 400 body %q misclassified: %+v", body, d)
		}
	}

	dBill := ClassifyHTTPFailure(400, `{"error":{"code":"insufficient_quota","message":"quota exceeded"}}`, "", 300000, now, nil)
	if dBill.Category != StatusExhausted || !dBill.Permanent || dBill.CooldownMs < PermanentBlockExpiryMs {
		t.Fatalf("structured billing 400 misclassified: %+v", dBill)
	}

	h := NewAiProfileHealth()
	h.RecordFailure("p_perm", d401, now)
	until := h.GetCooldownUntilMs("p_perm")
	if until <= now || until == math.MaxInt64 {
		t.Fatalf("permanent 401 cooldownUntil = %d, want finite expiry", until)
	}
	if !h.IsHardBlocked("p_perm", now+1000) {
		t.Fatalf("permanent 401 should still be blocked inside the expiry window")
	}
	if h.IsHardBlocked("p_perm", until) {
		t.Fatalf("permanent 401 should expire at cooldownUntil")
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

func TestHealthOverflowNilReceiverMultiISOTimestampAndRedaction(t *testing.T) {
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC).UnixMilli()

	// Huge Retry-After and relative reset strings must clamp cleanly instead of overflowing int64
	if got := ParseResetDurationMs("999999999999999999999", "", now); got != maxParsedResetMs {
		t.Fatalf("huge Retry-After = %d, want %d", got, maxParsedResetMs)
	}
	if got := ParseResetDurationMs("9223372036854775807", "", now); got != maxParsedResetMs {
		t.Fatalf("MaxInt64 Retry-After = %d, want %d", got, maxParsedResetMs)
	}
	if got := ParseResetDurationMs("", "try again in 999999999999999999999 hours", now); got != maxParsedResetMs {
		t.Fatalf("huge relative hours = %d, want %d", got, maxParsedResetMs)
	}
	if got := ParseResetDurationMs("", "retry in 9999999999999999999999.5 seconds", now); got != maxParsedResetMs {
		t.Fatalf("huge float seconds = %d, want %d", got, maxParsedResetMs)
	}

	// Multiple ISO timestamps: leading past timestamp must not mask later future resetTime
	multiISO := `{"timestamp":"2026-12-08T11:59:00Z","error":{"message":"Quota exceeded","resetTime":"2026-12-08T13:30:00Z"}}`
	if got := ParseResetDurationMs("", multiISO, now); got != 5_400_000 {
		t.Fatalf("multi ISO reset = %d, want 5400000", got)
	}

	// Nil receiver and zero-value AiProfileHealth must not panic
	var nilH *AiProfileHealth
	nilH.RecordFailure("p1", FailoverDecision{Category: StatusServerError, CooldownMs: 30_000}, now)
	nilH.RecordSuccess("p1", now)
	nilH.ClearTransientIfNotExhausted("p1")
	nilH.RecordSwitchEvent(SwitchEvent{FromID: "a", ToID: "b"})
	nilH.ClearProfile("p1")
	nilH.ClearAll()
	if nilH.IsHardBlocked("p1", now) || nilH.IsInCooldown("p1", now) || nilH.GetCooldownUntilMs("p1") != 0 {
		t.Fatalf("nil health returned unexpected truthy/non-zero state")
	}
	if !nilH.ToStatusJSON(now, "").OK {
		t.Fatalf("nil health ToStatusJSON should return OK empty snapshot")
	}

	var zeroH AiProfileHealth
	zeroH.RecordFailure("p_overflow", FailoverDecision{Category: StatusServerError, CooldownMs: math.MaxInt64 / 2}, now)
	if !zeroH.IsInCooldown("p_overflow", now+1000) {
		t.Fatalf("expected p_overflow to remain in cooldown without int64 wrap-around")
	}
	zeroH.RecordSuccess("p_ok", now)

	// Redaction: Basic auth + anthropic-api-key redacted; query email not mis-redacted as URL userinfo
	if got := RedactSensitiveTokens("Authorization: Basic dXNlcjpwYXNz anthropic-api-key: ant-secret-9999", nil); strings.Contains(got, "dXNlcjpwYXNz") || strings.Contains(got, "ant-secret-9999") {
		t.Fatalf("Basic or anthropic-api-key leaked: %q", got)
	}
	emailURL := "https://api.example.com/v1/users?email=alice@example.com"
	if got := RedactSensitiveTokens(emailURL, nil); got != emailURL {
		t.Fatalf("query email URL erroneously redacted: %q", got)
	}
	credURL := "https://alice:topsecret@api.example.com/v1"
	if got := RedactSensitiveTokens(credURL, nil); got != "https://[REDACTED]@api.example.com/v1" {
		t.Fatalf("URL userinfo redaction mismatch: %q", got)
	}
}

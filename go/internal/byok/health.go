package byok

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Health status categories matching Android AiProfileHealth.java and profile-health.mjs.
const (
	StatusHealthy      = "healthy"
	StatusExhausted    = "exhausted"
	StatusRateLimited  = "rate_limited"
	StatusAuthError    = "auth_error"
	StatusServerError  = "server_error"
	StatusModelError   = "model_error"
	StatusNetworkError = "network_error"
	StatusClientError  = "client_error"

	maxSwitchEvents  = 10
	maxParsedResetMs = 7 * 86_400_000

	// PermanentBlockExpiryMs is the finite lifetime of a "permanent" auth/quota block.
	// Keys recover after this window instead of staying disabled until process restart.
	PermanentBlockExpiryMs int64 = 3_600_000
)

var (
	relativeHMSRe = regexp.MustCompile(`(?i)\bin\s+(\d+)\s*h(?:ours?|rs?)?\b(?:\s*(?:,|and)?\s*(\d+)\s*m(?:in(?:utes?|s)?)?\b)?(?:\s*(?:,|and)?\s*(\d+)\s*s(?:ec(?:onds?|s)?)?\b)?`)
	relativeMSRe  = regexp.MustCompile(`(?i)\bin\s+(\d+)\s*m(?:in(?:utes?|s)?)?\b(?:\s*(?:,|and)?\s*(\d+)\s*s(?:ec(?:onds?|s)?)?\b)?`)
	relativeSRe   = regexp.MustCompile(`(?i)(?:\bin|retry(?:\s+again)?\s+in)\s+(\d+(?:\.\d+)?)\s*(s(?:ec(?:onds?|s)?)?|m(?:in(?:utes?|s)?)?|h(?:ours?|rs?)?)\b`)
	utcClockRe    = regexp.MustCompile(`(?i)resets?\s+(?:at\s+)?(\d{1,2}):(\d{2})(?::(\d{2}))?\s*UTC\b`)
	isoUTCRe      = regexp.MustCompile(`(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.\d+)?Z`)
	digitsOnlyRe  = regexp.MustCompile(`^\d+$`)
	whitespaceRe  = regexp.MustCompile(`\s+`)

	redactURLUserInfoRe = regexp.MustCompile(`(?i)(https?://)([^/@\s?#]+)@`)
	redactBearerRe      = regexp.MustCompile(`(?i)((?:Bearer|Basic)\s+)[A-Za-z0-9._~+/-]+=*`)
	redactHeaderKeyRe   = regexp.MustCompile(`(?i)((?:x-api-key|x-goog-api-key|anthropic-api-key|api[-_]?key)\s*[:=]\s*["']?)[A-Za-z0-9._~+/-]{4,}`)
	redactQueryKeyRe    = regexp.MustCompile(`(?i)([?&](?:key|api_key|apikey|token|access_token)=)[^&\s'"}\]]+`)
	redactKnownTokenRe  = regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{8,}|AIza[0-9A-Za-z_-]{16,}|ya29\.[0-9A-Za-z._-]{10,}|gsk_[0-9A-Za-z_-]{10,}|xai-[0-9A-Za-z_-]{10,}|hf_[0-9A-Za-z_-]{10,}|r8_[0-9A-Za-z_-]{10,})\b`)
)

// FailoverDecision describes how an upstream failure should be handled.
type FailoverDecision struct {
	ShouldFailover bool
	Category       string
	CooldownMs     int64
	ShortReason    string
	StatusCode     int
	Permanent      bool
}

// ProfileHealthState tracks cooldown and error state for a single BYOK profile.
type ProfileHealthState struct {
	Status              string
	LastError           string
	LastErrorCode       int
	FailedAtMs          int64
	CooldownUntilMs     int64
	LastSuccessAtMs     int64
	ConsecutiveFailures int
	Permanent           bool
}

// SwitchEvent records a profile failover event.
type SwitchEvent struct {
	TimestampMs int64  `json:"timestampMs"`
	FromID      string `json:"fromId"`
	FromName    string `json:"fromName"`
	ToID        string `json:"toId"`
	ToName      string `json:"toName"`
	Reason      string `json:"reason"`
	ModelUsed   string `json:"modelUsed"`
}

// ProfileStatusSnapshot is the JSON representation of a profile's health in /health.
type ProfileStatusSnapshot struct {
	Status              string `json:"status"`
	InCooldown          bool   `json:"inCooldown"`
	Permanent           bool   `json:"permanent"`
	HardBlocked         bool   `json:"hardBlocked"`
	CooldownRemainingMs int64  `json:"cooldownRemainingMs"`
	CooldownUntilMs     int64  `json:"cooldownUntilMs"`
	LastError           string `json:"lastError"`
	LastErrorCode       int    `json:"lastErrorCode"`
	FailedAtMs          int64  `json:"failedAtMs"`
	LastSuccessAtMs     int64  `json:"lastSuccessAtMs"`
	ConsecutiveFailures int    `json:"consecutiveFailures"`
}

// HealthStatusJSON is the top-level JSON structure returned by ToStatusJSON.
type HealthStatusJSON struct {
	OK              bool                             `json:"ok"`
	NowMs           int64                            `json:"nowMs"`
	ActiveProfileID string                           `json:"activeProfileId"`
	Profiles        map[string]ProfileStatusSnapshot `json:"profiles"`
	RecentSwitches  []SwitchEvent                    `json:"recentSwitches"`
}

func clampCooldown(ms int64) int64 {
	if ms <= 0 {
		return 300_000
	}
	if ms < 30_000 {
		return 30_000
	}
	if ms > 86_400_000 {
		return 86_400_000
	}
	return ms
}

func clampParsedReset(ms int64) int64 {
	if ms < 15_000 {
		return 15_000
	}
	if ms > maxParsedResetMs {
		return maxParsedResetMs
	}
	return ms
}

func parseIntSafe(s string) int64 {
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(s, "-") {
			return math.MaxInt64
		}
		return 0
	}
	return n
}

func extractStructuredErrorCodes(responseBody string) []string {
	trimmed := strings.TrimSpace(responseBody)
	if trimmed == "" {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || parsed == nil {
		return nil
	}
	out := make([]string, 0, 6)
	add := func(v any) {
		s := strings.ToLower(strings.TrimSpace(asString(v)))
		if s != "" {
			out = append(out, s)
		}
	}
	add(parsed["code"])
	add(parsed["type"])
	add(parsed["status"])
	if errObj, ok := parsed["error"].(map[string]any); ok && errObj != nil {
		add(errObj["code"])
		add(errObj["type"])
		add(errObj["status"])
	} else {
		add(parsed["error"])
	}
	return out
}

func structuredCodesMatch(codes []string, needles []string) bool {
	for _, code := range codes {
		for _, needle := range needles {
			if code == needle {
				return true
			}
		}
	}
	return false
}

func finitePermanentCooldown(baseCd, floorMs int64) int64 {
	cd := maxInt64(baseCd, floorMs)
	if cd < PermanentBlockExpiryMs {
		cd = PermanentBlockExpiryMs
	}
	return cd
}

func containsAny(haystack string, needles []string) bool {
	if haystack == "" {
		return false
	}
	for _, needle := range needles {
		if needle != "" && strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

// ExtractJSONStringField extracts a string field from top-level or nested `.error` JSON,
// falling back to a safe string scanner for truncated/non-JSON payloads.
func ExtractJSONStringField(rawJSON, field string) string {
	if rawJSON == "" || field == "" {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err == nil && parsed != nil {
		if v, ok := parsed[field].(string); ok {
			return strings.TrimSpace(v)
		}
		if errObj, ok := parsed["error"].(map[string]any); ok && errObj != nil {
			if v, ok := errObj[field].(string); ok {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}

	needle := `"` + field + `"`
	searchFrom := 0
	for searchFrom < len(rawJSON) {
		rel := strings.Index(rawJSON[searchFrom:], needle)
		if rel < 0 {
			return ""
		}
		idx := searchFrom + rel
		pos := idx + len(needle)
		for pos < len(rawJSON) && isASCIIWhitespace(rawJSON[pos]) {
			pos++
		}
		if pos >= len(rawJSON) || rawJSON[pos] != ':' {
			searchFrom = idx + len(needle)
			continue
		}
		pos++
		for pos < len(rawJSON) && isASCIIWhitespace(rawJSON[pos]) {
			pos++
		}
		if pos >= len(rawJSON) || rawJSON[pos] != '"' {
			// Non-string value (null, number, bool, object, array): do NOT grab next key/string.
			searchFrom = pos + 1
			continue
		}
		var out strings.Builder
		escaped := false
		for i := pos + 1; i < len(rawJSON); i++ {
			c := rawJSON[i]
			if escaped {
				switch c {
				case 'n':
					out.WriteByte('\n')
				case 'r':
					out.WriteByte('\r')
				case 't':
					out.WriteByte('\t')
				default:
					out.WriteByte(c)
				}
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				break
			} else {
				out.WriteByte(c)
			}
		}
		return strings.TrimSpace(out.String())
	}
	return ""
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

// RedactSensitiveTokens scrubs credentials, bearer tokens, API keys, and active secret values.
func RedactSensitiveTokens(text string, extraSecrets []string) string {
	if text == "" {
		return ""
	}
	out := redactURLUserInfoRe.ReplaceAllString(text, "${1}[REDACTED]@")
	out = redactBearerRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = redactHeaderKeyRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = redactQueryKeyRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = redactKnownTokenRe.ReplaceAllString(out, "[REDACTED]")

	if len(extraSecrets) > 0 {
		seen := make(map[string]bool, len(extraSecrets))
		uniq := make([]string, 0, len(extraSecrets))
		for _, s := range extraSecrets {
			t := strings.TrimSpace(s)
			if len(t) >= 6 && !seen[t] {
				seen[t] = true
				uniq = append(uniq, t)
			}
		}
		sort.Slice(uniq, func(i, j int) bool {
			if len(uniq[i]) != len(uniq[j]) {
				return len(uniq[i]) > len(uniq[j])
			}
			return uniq[i] < uniq[j]
		})
		for _, secret := range uniq {
			if strings.Contains(out, secret) {
				out = strings.ReplaceAll(out, secret, "[REDACTED]")
			}
		}
	}
	return out
}

func extractShortError(body string, extraSecrets []string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return ""
	}
	var extracted string
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil && parsed != nil {
		for _, field := range []string{"message", "detail"} {
			if v, ok := parsed[field].(string); ok {
				if t := strings.TrimSpace(v); t != "" {
					extracted = t
					break
				}
			}
			if errObj, ok := parsed["error"].(map[string]any); ok && errObj != nil {
				if v, ok := errObj[field].(string); ok {
					if t := strings.TrimSpace(v); t != "" {
						extracted = t
						break
					}
				}
			}
		}
	} else {
		extracted = ExtractJSONStringField(trimmed, "message")
		if extracted == "" {
			extracted = ExtractJSONStringField(trimmed, "detail")
		}
	}
	source := extracted
	if source == "" {
		source = trimmed
	}
	collapsed := whitespaceRe.ReplaceAllString(source, " ")
	clean := RedactSensitiveTokens(collapsed, extraSecrets)
	runes := []rune(clean)
	if len(runes) > 140 {
		return string(runes[:140]) + "..."
	}
	return clean
}

func formatReason(statusCode int, label, preview string) string {
	if preview == "" {
		return fmt.Sprintf("HTTP %d (%s)", statusCode, label)
	}
	return fmt.Sprintf("HTTP %d (%s): %s", statusCode, label, preview)
}

func parseRetryAfterMs(retryAfterHeader string, nowMs int64) int64 {
	trimmed := strings.TrimSpace(retryAfterHeader)
	if trimmed == "" {
		return 0
	}
	if digitsOnlyRe.MatchString(trimmed) {
		sec, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) {
				return maxParsedResetMs
			}
			return 0
		}
		if sec <= 0 {
			return 0
		}
		if sec >= maxParsedResetMs/1000 {
			return maxParsedResetMs
		}
		return clampParsedReset(sec * 1000)
	}
	if t, err := http.ParseTime(trimmed); err == nil {
		delta := t.UnixMilli() - nowMs
		if delta > 0 {
			return clampParsedReset(delta)
		}
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			delta := t.UnixMilli() - nowMs
			if delta > 0 {
				return clampParsedReset(delta)
			}
			return 0
		}
	}
	return 0
}

// ParseResetDurationMs extracts a cooldown duration from Retry-After headers or upstream error bodies.
func ParseResetDurationMs(retryAfterHeader, responseBody string, nowMs int64) int64 {
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	if hdrMs := parseRetryAfterMs(retryAfterHeader, nowMs); hdrMs > 0 {
		return hdrMs
	}
	if strings.TrimSpace(responseBody) == "" {
		return 0
	}

	if m := relativeHMSRe.FindStringSubmatch(responseBody); len(m) > 0 {
		h := parseIntSafe(m[1])
		min := parseIntSafe(m[2])
		sec := parseIntSafe(m[3])
		if h > maxParsedResetMs/3_600_000 || min > maxParsedResetMs/60_000 || sec > maxParsedResetMs/1000 {
			return maxParsedResetMs
		}
		ms := (h*3600 + min*60 + sec) * 1000
		if ms > 0 {
			return clampParsedReset(ms)
		}
	}

	if m := relativeMSRe.FindStringSubmatch(responseBody); len(m) > 0 {
		min := parseIntSafe(m[1])
		sec := parseIntSafe(m[2])
		if min > maxParsedResetMs/60_000 || sec > maxParsedResetMs/1000 {
			return maxParsedResetMs
		}
		ms := (min*60 + sec) * 1000
		if ms > 0 {
			return clampParsedReset(ms)
		}
	}

	if m := relativeSRe.FindStringSubmatch(responseBody); len(m) > 0 {
		val, err := strconv.ParseFloat(m[1], 64)
		if err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) && val > 0 {
			unit := strings.ToLower(m[2])
			mult := 1000.0
			if strings.HasPrefix(unit, "h") {
				mult = 3_600_000.0
			} else if strings.HasPrefix(unit, "m") {
				mult = 60_000.0
			}
			scaled := val * mult
			if math.IsInf(scaled, 0) || scaled >= float64(maxParsedResetMs) {
				return maxParsedResetMs
			}
			ms := int64(math.Round(scaled))
			if ms > 0 {
				return clampParsedReset(ms)
			}
		}
	}

	if m := utcClockRe.FindStringSubmatch(responseBody); len(m) > 0 {
		hour := int(parseIntSafe(m[1]))
		min := int(parseIntSafe(m[2]))
		sec := int(parseIntSafe(m[3]))
		if hour >= 0 && hour <= 23 && min >= 0 && min <= 59 && sec >= 0 && sec <= 59 {
			d := time.UnixMilli(nowMs).UTC()
			target := time.Date(d.Year(), d.Month(), d.Day(), hour, min, sec, 0, time.UTC).UnixMilli()
			if target <= nowMs {
				target += 86_400_000
			}
			return clampParsedReset(target - nowMs)
		}
	}

	for _, m := range isoUTCRe.FindAllStringSubmatch(responseBody, -1) {
		if len(m) < 2 {
			continue
		}
		if t, err := time.Parse("2006-01-02T15:04:05Z", m[1]+"Z"); err == nil {
			delta := t.UnixMilli() - nowMs
			if delta > 0 {
				return clampParsedReset(delta)
			}
		}
	}

	return 0
}

// ClassifyHTTPFailure maps an upstream HTTP status + body into a FailoverDecision.
func ClassifyHTTPFailure(
	statusCode int,
	responseBody string,
	retryAfterHeader string,
	configuredCooldownMs int64,
	nowMs int64,
	extraSecrets []string,
) FailoverDecision {
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	baseCd := clampCooldown(configuredCooldownMs)
	bodyLower := strings.ToLower(responseBody)
	preview := extractShortError(responseBody, extraSecrets)
	codes := extractStructuredErrorCodes(responseBody)
	quotaCodes := []string{
		"insufficient_quota",
		"insufficient_credits",
		"billing_hard_limit_reached",
		"credit_balance_too_low",
		"payment_required",
		"quota_exceeded",
		"resource_exhausted",
	}
	authCodes := []string{
		"invalid_api_key",
		"api_key_invalid",
		"authentication_error",
		"invalid_authentication",
		"unauthorized",
		"invalid_api_key_error",
	}
	modelCodes := []string{
		"model_not_found",
		"not_found_error",
		"model_not_available",
	}

	if statusCode == 401 {
		cd := finitePermanentCooldown(baseCd, 86_400_000)
		return FailoverDecision{
			ShouldFailover: true,
			Category:       StatusAuthError,
			CooldownMs:     cd,
			ShortReason:    formatReason(statusCode, "Invalid/expired API key", preview),
			StatusCode:     statusCode,
			Permanent:      true,
		}
	}
	if statusCode == 402 {
		cd := finitePermanentCooldown(baseCd, 86_400_000)
		return FailoverDecision{
			ShouldFailover: true,
			Category:       StatusExhausted,
			CooldownMs:     cd,
			ShortReason:    formatReason(statusCode, "Credit/payment required", preview),
			StatusCode:     statusCode,
			Permanent:      true,
		}
	}
	if statusCode == 403 {
		if structuredCodesMatch(codes, quotaCodes) {
			resetMs := ParseResetDurationMs(retryAfterHeader, responseBody, nowMs)
			if resetMs > 0 {
				return FailoverDecision{
					ShouldFailover: true,
					Category:       StatusExhausted,
					CooldownMs:     resetMs,
					ShortReason:    formatReason(statusCode, "Quota/credit exhausted", preview),
					StatusCode:     statusCode,
					Permanent:      false,
				}
			}
			return FailoverDecision{
				ShouldFailover: true,
				Category:       StatusExhausted,
				CooldownMs:     finitePermanentCooldown(baseCd, 86_400_000),
				ShortReason:    formatReason(statusCode, "Quota/access denied", preview),
				StatusCode:     statusCode,
				Permanent:      true,
			}
		}
		return FailoverDecision{
			ShouldFailover: true,
			Category:       StatusAuthError,
			CooldownMs:     finitePermanentCooldown(baseCd, PermanentBlockExpiryMs),
			ShortReason:    formatReason(statusCode, "API key rejected", preview),
			StatusCode:     statusCode,
			Permanent:      true,
		}
	}
	if statusCode == 429 {
		hardExhaustion := containsAny(bodyLower, []string{
			"insufficient_quota",
			"exceeded your current quota",
			"billing",
			"balance",
			"spend limit",
			"payment",
			"out of credits",
			"daily limit",
			"monthly limit",
			"perday",
			"per day",
			"rpd",
		})
		softExhaustion := containsAny(bodyLower, []string{
			"credit",
			"budget",
			"used up",
			"free usage",
			"usage limit",
			"resets at",
		})
		isPerMinuteBurst := containsAny(bodyLower, []string{
			"per minute",
			"perminute",
			"rpm",
			"tpm",
			"requests per minute",
			"tokens per minute",
			"too many requests per",
		})
		quotaHint := containsAny(bodyLower, []string{"quota", "resource_exhausted"})
		explicitExhaustion := hardExhaustion || (softExhaustion && !isPerMinuteBurst)

		if explicitExhaustion || (quotaHint && !isPerMinuteBurst) {
			resetMs := ParseResetDurationMs(retryAfterHeader, responseBody, nowMs)
			if resetMs > 0 {
				return FailoverDecision{
					ShouldFailover: true,
					Category:       StatusExhausted,
					CooldownMs:     resetMs,
					ShortReason:    formatReason(statusCode, "Quota/credit exhausted", preview),
					StatusCode:     statusCode,
					Permanent:      false,
				}
			}
			return FailoverDecision{
				ShouldFailover: true,
				Category:       StatusExhausted,
				CooldownMs:     finitePermanentCooldown(baseCd, 21_600_000),
				ShortReason:    formatReason(statusCode, "Quota/credit exhausted", preview),
				StatusCode:     statusCode,
				Permanent:      true,
			}
		}

		retryMs := ParseResetDurationMs(retryAfterHeader, responseBody, nowMs)
		cd := minInt64(baseCd, 60_000)
		if retryMs > 0 {
			cd = minInt64(retryMs, 1_800_000)
		}
		return FailoverDecision{
			ShouldFailover: true,
			Category:       StatusRateLimited,
			CooldownMs:     cd,
			ShortReason:    formatReason(statusCode, "Rate limited", preview),
			StatusCode:     statusCode,
			Permanent:      false,
		}
	}
	if statusCode == 500 || statusCode == 502 || statusCode == 503 || statusCode == 504 || (statusCode >= 520 && statusCode <= 529) {
		return FailoverDecision{
			ShouldFailover: true,
			Category:       StatusServerError,
			CooldownMs:     minInt64(baseCd, 30_000),
			ShortReason:    formatReason(statusCode, "Upstream server error", preview),
			StatusCode:     statusCode,
			Permanent:      false,
		}
	}
	if (statusCode == 400 || statusCode == 422) && IsMaxOutputTokensValidationError(statusCode, responseBody) &&
		!structuredCodesMatch(codes, quotaCodes) {
		// Outbound max-output-token validation errors are request-level 400/422s, not credential exhaustion.
		return FailoverDecision{
			ShouldFailover: false,
			Category:       StatusClientError,
			CooldownMs:     0,
			ShortReason:    formatReason(statusCode, "Bad request", preview),
			StatusCode:     statusCode,
			Permanent:      false,
		}
	}
	if statusCode == 400 || statusCode == 404 {
		if statusCode == 400 && strings.Contains(bodyLower, "budget") &&
			(strings.Contains(bodyLower, "thinking") || strings.Contains(bodyLower, "reasoning") || strings.Contains(bodyLower, "budget_tokens")) &&
			!structuredCodesMatch(codes, quotaCodes) {
			// Thinking/reasoning budget validation errors are request-level 400s, not credential exhaustion.
			return FailoverDecision{
				ShouldFailover: false,
				Category:       StatusClientError,
				CooldownMs:     0,
				ShortReason:    formatReason(statusCode, "Bad request", preview),
				StatusCode:     statusCode,
				Permanent:      false,
			}
		}
		if structuredCodesMatch(codes, quotaCodes) {
			return FailoverDecision{
				ShouldFailover: true,
				Category:       StatusExhausted,
				CooldownMs:     finitePermanentCooldown(baseCd, PermanentBlockExpiryMs),
				ShortReason:    formatReason(statusCode, "Credit/billing exhausted", preview),
				StatusCode:     statusCode,
				Permanent:      true,
			}
		}
		if structuredCodesMatch(codes, authCodes) {
			return FailoverDecision{
				ShouldFailover: true,
				Category:       StatusAuthError,
				CooldownMs:     finitePermanentCooldown(baseCd, PermanentBlockExpiryMs),
				ShortReason:    formatReason(statusCode, "Invalid/expired API key", preview),
				StatusCode:     statusCode,
				Permanent:      true,
			}
		}
		if statusCode == 404 || structuredCodesMatch(codes, modelCodes) {
			return FailoverDecision{
				ShouldFailover: true,
				Category:       StatusModelError,
				CooldownMs:     30_000,
				ShortReason:    formatReason(statusCode, "Model unavailable", preview),
				StatusCode:     statusCode,
				Permanent:      false,
			}
		}
		return FailoverDecision{
			ShouldFailover: false,
			Category:       StatusClientError,
			CooldownMs:     0,
			ShortReason:    formatReason(statusCode, "Bad request", preview),
			StatusCode:     statusCode,
			Permanent:      false,
		}
	}
	return FailoverDecision{
		ShouldFailover: false,
		Category:       StatusClientError,
		CooldownMs:     0,
		ShortReason:    formatReason(statusCode, "HTTP error", preview),
		StatusCode:     statusCode,
		Permanent:      false,
	}
}

// ClassifyNetworkFailure maps a transport/network error into a retryable FailoverDecision.
func ClassifyNetworkFailure(err error, configuredCooldownMs int64, extraSecrets []string) FailoverDecision {
	baseCd := clampCooldown(configuredCooldownMs)
	cd := minInt64(baseCd, 30_000)
	msg := "Network error"
	if err != nil {
		if trimmed := strings.TrimSpace(err.Error()); trimmed != "" {
			msg = trimmed
		}
	}
	msg = RedactSensitiveTokens(whitespaceRe.ReplaceAllString(msg, " "), extraSecrets)
	runes := []rune(msg)
	if len(runes) > 140 {
		msg = string(runes[:140]) + "..."
	}
	return FailoverDecision{
		ShouldFailover: true,
		Category:       StatusNetworkError,
		CooldownMs:     cd,
		ShortReason:    "Network error: " + msg,
		StatusCode:     0,
		Permanent:      false,
	}
}

func createEmptyHealthState() *ProfileHealthState {
	return &ProfileHealthState{
		Status: StatusHealthy,
	}
}

// AiProfileHealth is a thread-safe health, cooldown, and failover-event tracker.
type AiProfileHealth struct {
	mu             sync.Mutex
	states         map[string]*ProfileHealthState
	recentSwitches []SwitchEvent
}

// NewAiProfileHealth constructs an empty AiProfileHealth tracker.
func NewAiProfileHealth() *AiProfileHealth {
	return &AiProfileHealth{
		states:         make(map[string]*ProfileHealthState),
		recentSwitches: make([]SwitchEvent, 0, maxSwitchEvents),
	}
}

// RecordFailure records a failure decision for profileID with exponential backoff on transient failures.
func (h *AiProfileHealth) RecordFailure(profileID string, decision FailoverDecision, nowMs int64) {
	if h == nil || strings.TrimSpace(profileID) == "" {
		return
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.states == nil {
		h.states = make(map[string]*ProfileHealthState)
	}

	st, ok := h.states[profileID]
	if !ok {
		st = createEmptyHealthState()
		h.states[profileID] = st
	}
	prevConsec := st.ConsecutiveFailures
	st.Status = decision.Category
	st.LastError = decision.ShortReason
	st.LastErrorCode = decision.StatusCode
	st.FailedAtMs = nowMs
	st.Permanent = decision.Permanent
	st.ConsecutiveFailures = prevConsec + 1

	if decision.Permanent {
		cd := decision.CooldownMs
		if cd <= 0 {
			cd = PermanentBlockExpiryMs
		}
		if cd > math.MaxInt64-nowMs {
			st.CooldownUntilMs = math.MaxInt64
		} else {
			st.CooldownUntilMs = nowMs + cd
		}
	} else if decision.CooldownMs > 0 {
		effectiveCd := decision.CooldownMs
		if decision.Category != StatusExhausted && decision.Category != StatusAuthError {
			shift := prevConsec
			if shift > 3 {
				shift = 3
			}
			if shift < 0 {
				shift = 0
			}
			mult := int64(1) << uint(shift)
			capMs := maxInt64(decision.CooldownMs, 300_000)
			if decision.CooldownMs > math.MaxInt64/mult {
				effectiveCd = capMs
			} else {
				effectiveCd = minInt64(decision.CooldownMs*mult, capMs)
			}
		}
		if effectiveCd > math.MaxInt64-nowMs {
			st.CooldownUntilMs = math.MaxInt64
		} else {
			st.CooldownUntilMs = nowMs + effectiveCd
		}
	} else {
		st.CooldownUntilMs = 0
	}
}

// RecordSuccess marks profileID healthy and clears failure counters.
func (h *AiProfileHealth) RecordSuccess(profileID string, nowMs int64) {
	if h == nil || strings.TrimSpace(profileID) == "" {
		return
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.states == nil {
		h.states = make(map[string]*ProfileHealthState)
	}

	st, ok := h.states[profileID]
	if !ok {
		st = createEmptyHealthState()
		h.states[profileID] = st
	}
	st.Status = StatusHealthy
	st.LastError = ""
	st.LastErrorCode = 0
	st.CooldownUntilMs = 0
	st.LastSuccessAtMs = nowMs
	st.ConsecutiveFailures = 0
	st.Permanent = false
}

// ClearTransientIfNotExhausted resets transient failures while preserving exhausted and auth errors.
func (h *AiProfileHealth) ClearTransientIfNotExhausted(profileID string) {
	if h == nil || strings.TrimSpace(profileID) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	st, ok := h.states[profileID]
	if ok &&
		st.Status != StatusExhausted &&
		st.Status != StatusAuthError &&
		st.Status != StatusHealthy &&
		!st.Permanent {
		st.Status = StatusHealthy
		st.LastError = ""
		st.LastErrorCode = 0
		st.CooldownUntilMs = 0
		st.ConsecutiveFailures = 0
		st.Permanent = false
	}
}

// RecordSwitchEvent prepends a failover switch event, retaining at most 10 entries.
func (h *AiProfileHealth) RecordSwitchEvent(ev SwitchEvent) {
	if h == nil {
		return
	}
	if ev.TimestampMs <= 0 {
		ev.TimestampMs = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	h.recentSwitches = append([]SwitchEvent{ev}, h.recentSwitches...)
	if len(h.recentSwitches) > maxSwitchEvents {
		h.recentSwitches = h.recentSwitches[:maxSwitchEvents]
	}
}

func (h *AiProfileHealth) isHardBlockedLocked(profileID string, nowMs int64) bool {
	if profileID == "" {
		return false
	}
	st, ok := h.states[profileID]
	if !ok {
		return false
	}
	hardCategory := st.Status == StatusExhausted || st.Status == StatusAuthError
	if !hardCategory {
		return false
	}
	if st.CooldownUntilMs > 0 && nowMs < st.CooldownUntilMs {
		return true
	}
	if st.Permanent && st.CooldownUntilMs <= 0 {
		return true
	}
	st.Status = StatusHealthy
	st.CooldownUntilMs = 0
	st.Permanent = false
	return false
}

// IsHardBlocked returns true if profileID is exhausted or auth-errored and not yet reset.
func (h *AiProfileHealth) IsHardBlocked(profileID string, nowMs int64) bool {
	if h == nil {
		return false
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isHardBlockedLocked(profileID, nowMs)
}

func (h *AiProfileHealth) isInCooldownLocked(profileID string, nowMs int64) bool {
	if profileID == "" {
		return false
	}
	st, ok := h.states[profileID]
	if !ok {
		return false
	}
	if st.CooldownUntilMs <= 0 {
		return st.Permanent
	}
	if nowMs >= st.CooldownUntilMs {
		st.Status = StatusHealthy
		st.CooldownUntilMs = 0
		st.Permanent = false
		return false
	}
	return true
}

// IsInCooldown returns true if profileID is permanently blocked or in an active cooldown window.
func (h *AiProfileHealth) IsInCooldown(profileID string, nowMs int64) bool {
	if h == nil {
		return false
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isInCooldownLocked(profileID, nowMs)
}

// GetCooldownUntilMs returns the epoch ms when profileID's cooldown ends, or 0.
func (h *AiProfileHealth) GetCooldownUntilMs(profileID string) int64 {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if st, ok := h.states[profileID]; ok {
		return st.CooldownUntilMs
	}
	return 0
}

// GetEarliestHardBlockResetMs returns the shortest remaining reset duration among timed hard-blocked profiles.
func (h *AiProfileHealth) GetEarliestHardBlockResetMs(profileIDs []string, nowMs int64) int64 {
	if h == nil || len(profileIDs) == 0 {
		return 0
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	var earliest int64
	for _, id := range profileIDs {
		if !h.isHardBlockedLocked(id, nowMs) {
			continue
		}
		st := h.states[id]
		if st != nil && st.CooldownUntilMs > nowMs {
			rem := st.CooldownUntilMs - nowMs
			if earliest == 0 || rem < earliest {
				earliest = rem
			}
		}
	}
	return earliest
}

// GetState returns a copy of profileID's current health state.
func (h *AiProfileHealth) GetState(profileID string) ProfileHealthState {
	if h == nil {
		return *createEmptyHealthState()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if st, ok := h.states[profileID]; ok {
		return *st
	}
	return *createEmptyHealthState()
}

// RecentSwitches returns a copy of the most recent failover switch events (max 10).
func (h *AiProfileHealth) RecentSwitches() []SwitchEvent {
	if h == nil {
		return []SwitchEvent{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]SwitchEvent, len(h.recentSwitches))
	copy(out, h.recentSwitches)
	return out
}

// ClearProfile deletes health state for profileID.
func (h *AiProfileHealth) ClearProfile(profileID string) {
	if h == nil || profileID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.states, profileID)
}

// ClearAll clears all tracked health state and recent switch events.
func (h *AiProfileHealth) ClearAll() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states = make(map[string]*ProfileHealthState)
	h.recentSwitches = h.recentSwitches[:0]
}

// ToStatusJSON returns the serializable status snapshot matching /health's `health` object.
func (h *AiProfileHealth) ToStatusJSON(nowMs int64, activeProfileID string) HealthStatusJSON {
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	if h == nil {
		return HealthStatusJSON{
			OK:              true,
			NowMs:           nowMs,
			ActiveProfileID: activeProfileID,
			Profiles:        map[string]ProfileStatusSnapshot{},
			RecentSwitches:  []SwitchEvent{},
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	profiles := make(map[string]ProfileStatusSnapshot, len(h.states))
	for pid, st := range h.states {
		inCd := h.isInCooldownLocked(pid, nowMs)
		hardBlocked := h.isHardBlockedLocked(pid, nowMs)
		var remainingMs int64
		if inCd && st.CooldownUntilMs > nowMs {
			remainingMs = st.CooldownUntilMs - nowMs
		}
		status := StatusHealthy
		if inCd {
			status = st.Status
		}
		var cooldownUntil int64
		if inCd {
			cooldownUntil = st.CooldownUntilMs
		}
		profiles[pid] = ProfileStatusSnapshot{
			Status:              status,
			InCooldown:          inCd,
			Permanent:           inCd && st.Permanent,
			HardBlocked:         hardBlocked,
			CooldownRemainingMs: remainingMs,
			CooldownUntilMs:     cooldownUntil,
			LastError:           st.LastError,
			LastErrorCode:       st.LastErrorCode,
			FailedAtMs:          st.FailedAtMs,
			LastSuccessAtMs:     st.LastSuccessAtMs,
			ConsecutiveFailures: st.ConsecutiveFailures,
		}
	}
	switches := make([]SwitchEvent, len(h.recentSwitches))
	copy(switches, h.recentSwitches)

	return HealthStatusJSON{
		OK:              true,
		NowMs:           nowMs,
		ActiveProfileID: activeProfileID,
		Profiles:        profiles,
		RecentSwitches:  switches,
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

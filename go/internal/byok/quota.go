package byok

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// OpenRouterAPIBaseURL is the default OpenRouter API root used for key/credit lookups.
	OpenRouterAPIBaseURL = "https://openrouter.ai/api/v1"
	// DeepSeekAPIBaseURL is the default DeepSeek API root (balance lives outside /v1).
	DeepSeekAPIBaseURL = "https://api.deepseek.com"

	quotaAuthTimeout   = 10 * time.Second
	quotaMaxBodyBytes  = 512 * 1024
	quotaPreviewMaxLen = 160
)

var quotaHTTPClient = &http.Client{
	Timeout:   quotaAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, quotaAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return CheckSSRFRedirect(r, via, 5, 0)
	},
}

// OpenRouterQuota is the normalized OpenRouter key-limit and optional account-credit snapshot.
type OpenRouterQuota struct {
	OK               bool    `json:"ok"`
	FetchedAtMs      int64   `json:"fetchedAtMs"`
	Label            string  `json:"label,omitempty"`
	IsFreeTier       bool    `json:"isFreeTier"`
	HasLimit         bool    `json:"hasLimit"`
	Limit            float64 `json:"limit"`
	LimitRemaining   float64 `json:"limitRemaining"`
	LimitReset       string  `json:"limitReset,omitempty"`
	RemainingPercent int     `json:"remainingPercent"`
	Usage            float64 `json:"usage"`
	UsageDaily       float64 `json:"usageDaily"`
	UsageWeekly      float64 `json:"usageWeekly"`
	UsageMonthly     float64 `json:"usageMonthly"`
	HasCredits       bool    `json:"hasCredits"`
	TotalCredits     float64 `json:"totalCredits"`
	TotalUsage       float64 `json:"totalUsage"`
	CreditsRemaining float64 `json:"creditsRemaining"`
	Error            string  `json:"error,omitempty"`
}

// DeepSeekBalanceInfo is one currency row from DeepSeek GET /user/balance.
type DeepSeekBalanceInfo struct {
	Currency        string `json:"currency"`
	TotalBalance    string `json:"totalBalance"`
	GrantedBalance  string `json:"grantedBalance"`
	ToppedUpBalance string `json:"toppedUpBalance"`
}

// DeepSeekQuota is the normalized DeepSeek account balance snapshot.
type DeepSeekQuota struct {
	OK          bool                  `json:"ok"`
	FetchedAtMs int64                 `json:"fetchedAtMs"`
	IsAvailable bool                  `json:"isAvailable"`
	Balances    []DeepSeekBalanceInfo `json:"balances"`
	Error       string                `json:"error,omitempty"`
}

// ProfileUsageResult is the provider-agnostic usage/quota payload returned to the UI.
type ProfileUsageResult struct {
	OK                 bool   `json:"ok"`
	Supported          bool   `json:"supported"`
	ProviderID         string `json:"providerId,omitempty"`
	ProfileID          string `json:"profileId,omitempty"`
	FetchedAtMs        int64  `json:"fetchedAtMs,omitempty"`
	NeedsBillingConfig bool   `json:"needsBillingConfig,omitempty"`
	TeamID             string `json:"teamId,omitempty"`
	Quota              any    `json:"quota,omitempty"`
	Error              string `json:"error,omitempty"`
}

// IsProfileUsageSupported reports whether a provider exposes a balance/quota lookup.
func IsProfileUsageSupported(providerID string) bool {
	switch strings.ToLower(strings.TrimSpace(providerID)) {
	case "commandcode", "xai", "openrouter", "deepseek":
		return true
	default:
		return false
	}
}

func validateHTTPSQuotaURL(raw string) (*url.URL, error) {
	u, err := ValidateUpstreamURL(raw, 0)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("quota endpoint must use https: %q", raw)
	}
	return u, nil
}

func stripPathSuffix(raw, suffix string) string {
	if strings.HasSuffix(strings.ToLower(raw), suffix) {
		return TrimTrailingSlashes(raw[:len(raw)-len(suffix)])
	}
	return raw
}

// ResolveOpenRouterQuotaURLs maps a stored OpenRouter base URL to GET /key and GET /credits.
func ResolveOpenRouterQuotaURLs(rawBaseURL string) (string, string, error) {
	base := TrimTrailingSlashes(strings.TrimSpace(rawBaseURL))
	if base == "" {
		base = OpenRouterAPIBaseURL
	}
	base = stripPathSuffix(base, "/chat/completions")
	u, err := validateHTTPSQuotaURL(base)
	if err != nil {
		return "", "", err
	}
	path := strings.TrimRight(u.Path, "/")
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.HasSuffix(strings.ToLower(path), "/v1"):
		// already versioned
	case strings.HasSuffix(strings.ToLower(path), "/api"):
		path += "/v1"
	case path == "" && host == "openrouter.ai":
		path = "/api/v1"
	case path == "":
		path = "/v1"
	default:
		path += "/v1"
	}
	u.Path = path
	u.RawPath = ""
	root := TrimTrailingSlashes(u.String())
	return root + "/key", root + "/credits", nil
}

// ResolveDeepSeekBalanceURL maps a stored DeepSeek base URL to GET /user/balance.
// Paragrav stores https://api.deepseek.com/v1, but balance is served at the API root.
func ResolveDeepSeekBalanceURL(rawBaseURL string) (string, error) {
	base := TrimTrailingSlashes(strings.TrimSpace(rawBaseURL))
	if base == "" {
		base = DeepSeekAPIBaseURL
	}
	base = stripPathSuffix(base, "/chat/completions")
	base = stripPathSuffix(base, "/v1")
	u, err := validateHTTPSQuotaURL(base)
	if err != nil {
		return "", err
	}
	path := strings.TrimRight(u.Path, "/")
	u.Path = path + "/user/balance"
	u.RawPath = ""
	return u.String(), nil
}

func quotaPreview(body []byte, secret string) string {
	preview := RedactSecrets(strings.TrimSpace(string(body)), secret)
	if len(preview) > quotaPreviewMaxLen {
		preview = preview[:quotaPreviewMaxLen] + "..."
	}
	return preview
}

func quotaGET(ctx context.Context, targetURL, apiKey string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := quotaHTTPClient.Do(req)
	if err != nil {
		return 0, nil, errorsNewRedacted(err, apiKey)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	body, err := io.ReadAll(io.LimitReader(resp.Body, quotaMaxBodyBytes))
	if err != nil {
		return resp.StatusCode, nil, errorsNewRedacted(err, apiKey)
	}
	return resp.StatusCode, body, nil
}

func errorsNewRedacted(err error, secret string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", RedactSecrets(err.Error(), secret))
}

func decodeQuotaObject(body []byte) (map[string]any, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return map[string]any{}, nil
	}
	return raw, nil
}

func nestedDataObject(raw map[string]any) map[string]any {
	if data, ok := raw["data"].(map[string]any); ok && data != nil {
		return data
	}
	return raw
}

func quotaNumeric(m map[string]any, key string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	return asFloat(v)
}

func clampPercent(remaining, limit float64) int {
	if limit <= 0 {
		return -1
	}
	ratio := remaining / limit
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	return int(math.Round(ratio * 100.0))
}

func quotaStringValue(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return strings.TrimSpace(x.String())
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return ""
		}
		return strings.TrimSpace(strconvFormatFloat(x))
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func strconvFormatFloat(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", v), "0"), ".")
}

// FetchOpenRouterQuota queries GET /key (required) and best-effort GET /credits.
// A 401/403/404 on /credits does not fail the lookup when /key succeeded.
func FetchOpenRouterQuota(ctx context.Context, baseURL, apiKey string) *OpenRouterQuota {
	nowMs := time.Now().UTC().UnixMilli()
	q := &OpenRouterQuota{FetchedAtMs: nowMs, RemainingPercent: -1}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		q.Error = "OpenRouter API key cannot be empty"
		return q
	}
	keyURL, creditsURL, err := ResolveOpenRouterQuotaURLs(baseURL)
	if err != nil {
		q.Error = RedactSecrets(err.Error(), key)
		return q
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), quotaAuthTimeout)
		defer cancel()
	}
	status, body, err := quotaGET(ctx, keyURL, key)
	if err != nil {
		q.Error = fmt.Sprintf("OpenRouter key query failed: %s", RedactSecrets(err.Error(), key))
		return q
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		q.Error = fmt.Sprintf("OpenRouter quota unauthorized (HTTP %d): %s", status, quotaPreview(body, key))
		return q
	}
	if status < 200 || status >= 300 {
		q.Error = fmt.Sprintf("OpenRouter key query failed (HTTP %d): %s", status, quotaPreview(body, key))
		return q
	}
	raw, err := decodeQuotaObject(body)
	if err != nil {
		q.Error = fmt.Sprintf("invalid OpenRouter key JSON: %s", RedactSecrets(err.Error(), key))
		return q
	}
	data := nestedDataObject(raw)
	q.OK = true
	q.Label = strings.TrimSpace(asString(data["label"]))
	q.IsFreeTier = asBool(data["is_free_tier"], false)
	if limit, ok := quotaNumeric(data, "limit"); ok {
		q.HasLimit = true
		q.Limit = limit
	}
	if rem, ok := quotaNumeric(data, "limit_remaining"); ok {
		q.LimitRemaining = rem
	}
	if reset := quotaStringValue(data["limit_reset"]); reset != "" && !strings.EqualFold(reset, "null") {
		q.LimitReset = reset
	}
	if q.HasLimit && q.Limit > 0 {
		q.RemainingPercent = clampPercent(q.LimitRemaining, q.Limit)
	} else {
		q.RemainingPercent = -1
	}
	if v, ok := quotaNumeric(data, "usage"); ok {
		q.Usage = v
	}
	if v, ok := quotaNumeric(data, "usage_daily"); ok {
		q.UsageDaily = v
	}
	if v, ok := quotaNumeric(data, "usage_weekly"); ok {
		q.UsageWeekly = v
	}
	if v, ok := quotaNumeric(data, "usage_monthly"); ok {
		q.UsageMonthly = v
	}

	cStatus, cBody, cErr := quotaGET(ctx, creditsURL, key)
	if cErr != nil || cStatus < 200 || cStatus >= 300 {
		return q
	}
	cRaw, err := decodeQuotaObject(cBody)
	if err != nil {
		return q
	}
	cData := nestedDataObject(cRaw)
	totalCredits, hasCredits := quotaNumeric(cData, "total_credits")
	totalUsage, hasUsage := quotaNumeric(cData, "total_usage")
	if hasCredits || hasUsage {
		q.HasCredits = true
		q.TotalCredits = totalCredits
		q.TotalUsage = totalUsage
		q.CreditsRemaining = totalCredits - totalUsage
	}
	return q
}

// FetchDeepSeekQuota queries DeepSeek GET /user/balance.
func FetchDeepSeekQuota(ctx context.Context, baseURL, apiKey string) *DeepSeekQuota {
	nowMs := time.Now().UTC().UnixMilli()
	q := &DeepSeekQuota{FetchedAtMs: nowMs, Balances: []DeepSeekBalanceInfo{}}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		q.Error = "DeepSeek API key cannot be empty"
		return q
	}
	balanceURL, err := ResolveDeepSeekBalanceURL(baseURL)
	if err != nil {
		q.Error = RedactSecrets(err.Error(), key)
		return q
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), quotaAuthTimeout)
		defer cancel()
	}
	status, body, err := quotaGET(ctx, balanceURL, key)
	if err != nil {
		q.Error = fmt.Sprintf("DeepSeek balance query failed: %s", RedactSecrets(err.Error(), key))
		return q
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		q.Error = fmt.Sprintf("DeepSeek quota unauthorized (HTTP %d): %s", status, quotaPreview(body, key))
		return q
	}
	if status < 200 || status >= 300 {
		q.Error = fmt.Sprintf("DeepSeek balance query failed (HTTP %d): %s", status, quotaPreview(body, key))
		return q
	}
	raw, err := decodeQuotaObject(body)
	if err != nil {
		q.Error = fmt.Sprintf("invalid DeepSeek balance JSON: %s", RedactSecrets(err.Error(), key))
		return q
	}
	q.OK = true
	q.IsAvailable = asBool(raw["is_available"], false)
	if rows, ok := raw["balance_infos"].([]any); ok {
		for _, item := range rows {
			m, ok := item.(map[string]any)
			if !ok || m == nil {
				continue
			}
			q.Balances = append(q.Balances, DeepSeekBalanceInfo{
				Currency:        quotaStringValue(m["currency"]),
				TotalBalance:    quotaStringValue(m["total_balance"]),
				GrantedBalance:  quotaStringValue(m["granted_balance"]),
				ToppedUpBalance: quotaStringValue(m["topped_up_balance"]),
			})
		}
	}
	return q
}

func profileRawString(spec *ProfileSpec, key string) string {
	if spec == nil || spec.RawJSON == nil {
		return ""
	}
	return strings.TrimSpace(asString(spec.RawJSON[key]))
}

// FetchProfileUsage loads remaining usage/quota for a saved BYOK profile when the provider supports it.
func FetchProfileUsage(ctx context.Context, spec *ProfileSpec) *ProfileUsageResult {
	if spec == nil {
		return &ProfileUsageResult{
			OK:        false,
			Supported: false,
			Error:     "Save this profile first to check its usage/quota.",
		}
	}
	pid := strings.ToLower(strings.TrimSpace(spec.ProviderID))
	if !IsProfileUsageSupported(pid) {
		return &ProfileUsageResult{
			OK:         false,
			Supported:  false,
			ProviderID: pid,
			ProfileID:  spec.ID,
			Error:      "Usage/quota lookup is not supported for this provider.",
		}
	}
	key := strings.TrimSpace(spec.APIKey)
	if key == "" {
		return &ProfileUsageResult{
			OK:         false,
			Supported:  true,
			ProviderID: pid,
			ProfileID:  spec.ID,
			Error:      "Add an API key first to check usage/quota.",
		}
	}
	switch pid {
	case "commandcode":
		orgID := profileRawString(spec, "commandCodeOrgId")
		q := FetchCommandCodeQuota(ctx, spec.BaseURL, key, orgID)
		res := &ProfileUsageResult{
			Supported:  true,
			ProviderID: pid,
			ProfileID:  spec.ID,
			Quota:      q,
		}
		if q != nil {
			res.OK = q.OK
			res.FetchedAtMs = q.FetchedAtMs
			res.Error = q.Error
		}
		return res
	case "xai":
		teamID := profileRawString(spec, "xaiTeamId")
		mgmtKey := profileRawString(spec, "xaiManagementKey")
		nowMs := time.Now().UTC().UnixMilli()
		if teamID == "" || mgmtKey == "" {
			return &ProfileUsageResult{
				OK:                 false,
				Supported:          true,
				ProviderID:         "xai",
				ProfileID:          spec.ID,
				FetchedAtMs:        nowMs,
				NeedsBillingConfig: true,
				TeamID:             teamID,
				Error:              "Add your xAI Team ID and Management API Key to view prepaid balance & monthly spend.",
			}
		}
		q := FetchXaiQuota(ctx, XaiManagementAPIBaseURL, mgmtKey, teamID)
		res := &ProfileUsageResult{
			Supported:  true,
			ProviderID: "xai",
			ProfileID:  spec.ID,
			TeamID:     teamID,
			Quota:      q,
		}
		if q != nil {
			res.OK = q.OK
			res.FetchedAtMs = q.FetchedAtMs
			res.Error = q.Error
		}
		return res
	case "openrouter":
		q := FetchOpenRouterQuota(ctx, spec.BaseURL, key)
		res := &ProfileUsageResult{
			Supported:  true,
			ProviderID: pid,
			ProfileID:  spec.ID,
			Quota:      q,
		}
		if q != nil {
			res.OK = q.OK
			res.FetchedAtMs = q.FetchedAtMs
			res.Error = q.Error
		}
		return res
	case "deepseek":
		q := FetchDeepSeekQuota(ctx, spec.BaseURL, key)
		res := &ProfileUsageResult{
			Supported:  true,
			ProviderID: pid,
			ProfileID:  spec.ID,
			Quota:      q,
		}
		if q != nil {
			res.OK = q.OK
			res.FetchedAtMs = q.FetchedAtMs
			res.Error = q.Error
		}
		return res
	default:
		return &ProfileUsageResult{
			OK:         false,
			Supported:  false,
			ProviderID: pid,
			ProfileID:  spec.ID,
			Error:      "Usage/quota lookup is not supported for this provider.",
		}
	}
}

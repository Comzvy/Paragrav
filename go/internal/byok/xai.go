package byok

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// XaiAPIBaseURL is the default official OpenAI-compatible inference base URL for xAI.
	XaiAPIBaseURL = "https://api.x.ai/v1"
	// XaiModelsURL is the official xAI models validation and discovery endpoint.
	XaiModelsURL = "https://api.x.ai/v1/models"
	// XaiConsoleURL is the official xAI Console web page where users manage API keys.
	XaiConsoleURL = "https://console.x.ai"
	// XaiManagementAPIBaseURL is the official xAI Management API base URL for billing/credits.
	XaiManagementAPIBaseURL = "https://management-api.x.ai"
	// XaiOAuthIssuer is the default official xAI OAuth 2.0 / OIDC issuer.
	XaiOAuthIssuer = "https://auth.x.ai"
	// XaiDefaultOAuthScopes is the default scope string for official xAI OAuth 2.0 + PKCE.
	XaiDefaultOAuthScopes = "openid profile email offline_access"

	xaiAuthTimeout  = 10 * time.Second
	xaiRefreshSkew  = 60 * time.Second
	xaiMaxBodyBytes = 512 * 1024
)

var xaiHTTPClient = &http.Client{
	Timeout:   xaiAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, xaiAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return CheckSSRFRedirect(r, via, 5, 0)
	},
}

var xaiHTTPClientNoRedirects = &http.Client{
	Timeout:   xaiAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, xaiAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// XaiCredentials stores credentials returned by official xAI API key validation
// or OAuth 2.0 + PKCE login (and imported into "xai" BYOK profiles).
type XaiCredentials struct {
	AuthMode          string `json:"authMode"` // "api_key" or "oauth"
	APIKey            string `json:"apiKey"`   // API key or OAuth access token
	RefreshToken      string `json:"refreshToken,omitempty"`
	TokenExpiresAt    string `json:"tokenExpiresAt,omitempty"`
	OAuthClientID     string `json:"oauthClientId,omitempty"`
	OAuthClientSecret string `json:"oauthClientSecret,omitempty"`
	OAuthIssuer       string `json:"oauthIssuer,omitempty"`
	OAuthAuthorizeURL string `json:"oauthAuthorizeUrl,omitempty"`
	OAuthTokenURL     string `json:"oauthTokenUrl,omitempty"`
	OAuthUserinfoURL  string `json:"oauthUserinfoUrl,omitempty"`
	OAuthScopes       string `json:"oauthScopes,omitempty"`
	Email             string `json:"email,omitempty"`
	UserID            string `json:"userId,omitempty"`
	UserName          string `json:"userName,omitempty"`
	KeyName           string `json:"keyName,omitempty"`
	AuthenticatedAt   string `json:"authenticatedAt,omitempty"`
}

// XaiOAuthEndpoints holds the discovered official OAuth/OIDC endpoints.
type XaiOAuthEndpoints struct {
	Issuer        string `json:"issuer"`
	AuthorizeURL  string `json:"authorization_endpoint"`
	TokenURL      string `json:"token_endpoint"`
	UserinfoURL   string `json:"userinfo_endpoint"`
	DeviceAuthURL string `json:"device_authorization_endpoint,omitempty"`
}

// XaiOAuthLoginOptions configures the official loopback OAuth 2.0 + PKCE flow.
type XaiOAuthLoginOptions struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       string
	ModelsURL    string
	Port         int
	Timeout      time.Duration
	OnLoginURL   func(loginURL string)
}

// XaiTokenRefreshResult holds rotated OAuth tokens returned by RefreshXaiOAuthToken.
type XaiTokenRefreshResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    string
	ExpiresIn    int64
}

// XaiQuota holds cached prepaid credit balance and month-to-date spend fetched via
// xAI's official Management API (https://management-api.x.ai).
type XaiQuota struct {
	OK                  bool    `json:"ok"`
	FetchedAtMs         int64   `json:"fetchedAtMs"`
	TeamID              string  `json:"teamId,omitempty"`
	PrepaidBalanceCents int64   `json:"prepaidBalanceCents"`
	PrepaidBalanceUSD   float64 `json:"prepaidBalanceUsd"`
	MonthSpendUSD       float64 `json:"monthSpendUsd"`
	HasMonthSpend       bool    `json:"hasMonthSpend"`
	Currency            string  `json:"currency"`
	PeriodLabel         string  `json:"periodLabel,omitempty"`
	Error               string  `json:"error,omitempty"`
	UsageError          string  `json:"usageError,omitempty"`
}

var xaiTeamIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ValidateXaiTeamID validates an xAI team_id for Management API billing calls.
func ValidateXaiTeamID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("xAI team ID cannot be empty")
	}
	if !xaiTeamIDPattern.MatchString(trimmed) {
		return "", fmt.Errorf("invalid xAI team ID %q: expected 1..128 alphanumeric/._- characters", trimmed)
	}
	return trimmed, nil
}

func xaiParseCents(raw any) (int64, bool) {
	if raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i, true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(math.Round(f)), true
		}
		return 0, false
	default:
		if f, ok := asFloat(v); ok {
			return int64(math.Round(f)), true
		}
		return 0, false
	}
}

// FetchXaiQuota queries the official xAI Management API for prepaid credit balance
// (GET /v1/billing/teams/{team_id}/prepaid/balance) and UTC month-to-date spend
// (POST /v1/billing/teams/{team_id}/usage). Secrets are redacted in errors.
func FetchXaiQuota(ctx context.Context, managementBaseURL, managementKey, teamID string) *XaiQuota {
	now := time.Now().UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	periodEnd := now.AddDate(0, 0, 1)
	q := &XaiQuota{
		FetchedAtMs: now.UnixMilli(),
		TeamID:      strings.TrimSpace(teamID),
		Currency:    "USD",
		PeriodLabel: periodStart.Format("2006-01") + " UTC",
	}
	key := strings.TrimSpace(managementKey)
	if key == "" {
		q.Error = "xAI Management API key cannot be empty"
		return q
	}
	cleanTeam, err := ValidateXaiTeamID(teamID)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	q.TeamID = cleanTeam

	base := TrimTrailingSlashes(managementBaseURL)
	if base == "" {
		base = XaiManagementAPIBaseURL
	}
	baseURL, err := validateOfficialXaiAuthURL(base)
	if err != nil {
		q.Error = err.Error()
		return q
	}
	base = TrimTrailingSlashes(baseURL.String())

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), xaiAuthTimeout)
		defer cancel()
	}

	// 1. Prepaid credit balance
	balanceURL := base + "/v1/billing/teams/" + url.PathEscape(cleanTeam) + "/prepaid/balance"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, balanceURL, nil)
	if err != nil {
		q.Error = fmt.Sprintf("xAI billing request error: %s", RedactSecrets(err.Error(), key))
		return q
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	resp, err := xaiHTTPClient.Do(req)
	if err != nil {
		q.Error = fmt.Sprintf("xAI balance query failed: %s", RedactSecrets(err.Error(), key))
		return q
	}
	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, xaiMaxBodyBytes))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
	_ = resp.Body.Close()
	if readErr != nil {
		q.Error = fmt.Sprintf("read xAI balance response: %s", RedactSecrets(readErr.Error(), key))
		return q
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		q.Error = fmt.Sprintf("xAI balance query failed (HTTP %d): %s", resp.StatusCode, preview)
		return q
	}
	var balObj map[string]any
	if err := json.Unmarshal(bodyBytes, &balObj); err != nil {
		q.Error = fmt.Sprintf("invalid xAI balance JSON: %s", RedactSecrets(err.Error(), key))
		return q
	}
	if totalObj, ok := balObj["total"].(map[string]any); ok {
		if cents, ok := xaiParseCents(totalObj["val"]); ok {
			q.PrepaidBalanceCents = cents
			q.PrepaidBalanceUSD = float64(cents) / 100.0
			q.OK = true
		}
	} else if cents, ok := xaiParseCents(balObj["total"]); ok {
		q.PrepaidBalanceCents = cents
		q.PrepaidBalanceUSD = float64(cents) / 100.0
		q.OK = true
	}
	if !q.OK && q.Error == "" {
		q.Error = "xAI balance response missing total.val"
	}

	// 2. Month-to-date usage spend
	usageURL := base + "/v1/billing/teams/" + url.PathEscape(cleanTeam) + "/usage"
	usagePayload := map[string]any{
		"analyticsRequest": map[string]any{
			"timeRange": map[string]any{
				"startTime": periodStart.Format("2006-01-02 15:04:05"),
				"endTime":   periodEnd.Format("2006-01-02 15:04:05"),
				"timezone":  "Etc/GMT",
			},
			"timeUnit": "TIME_UNIT_DAY",
			"values": []any{
				map[string]any{"name": "usd", "aggregation": "AGGREGATION_SUM"},
			},
			"groupBy": []any{},
			"filters": []any{},
		},
	}
	usageBytes, _ := json.Marshal(usagePayload)
	usageReq, err := http.NewRequestWithContext(ctx, http.MethodPost, usageURL, strings.NewReader(string(usageBytes)))
	if err != nil {
		if q.OK {
			q.UsageError = fmt.Sprintf("xAI usage request error: %s", RedactSecrets(err.Error(), key))
		}
		return q
	}
	usageReq.Header.Set("Content-Type", "application/json")
	usageReq.Header.Set("Accept", "application/json")
	usageReq.Header.Set("Authorization", "Bearer "+key)

	usageResp, err := xaiHTTPClient.Do(usageReq)
	if err != nil {
		if q.OK {
			q.UsageError = fmt.Sprintf("xAI usage query failed: %s", RedactSecrets(err.Error(), key))
		}
		return q
	}
	usageBody, usageReadErr := io.ReadAll(io.LimitReader(usageResp.Body, xaiMaxBodyBytes))
	_, _ = io.Copy(io.Discard, io.LimitReader(usageResp.Body, 16*1024))
	_ = usageResp.Body.Close()
	if usageReadErr != nil {
		if q.OK {
			q.UsageError = fmt.Sprintf("read xAI usage response: %s", RedactSecrets(usageReadErr.Error(), key))
		}
		return q
	}
	if usageResp.StatusCode < 200 || usageResp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(usageBody)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		if q.OK {
			q.UsageError = fmt.Sprintf("xAI usage query failed (HTTP %d): %s", usageResp.StatusCode, preview)
		} else if q.Error == "" {
			q.Error = fmt.Sprintf("xAI billing failed (HTTP %d): %s", usageResp.StatusCode, preview)
		}
		return q
	}
	var usageObj map[string]any
	if err := json.Unmarshal(usageBody, &usageObj); err != nil {
		if q.OK {
			q.UsageError = fmt.Sprintf("invalid xAI usage JSON: %s", RedactSecrets(err.Error(), key))
		}
		return q
	}
	var totalSpend float64
	if series, ok := usageObj["timeSeries"].([]any); ok {
		for _, item := range series {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			points, ok := m["dataPoints"].([]any)
			if !ok {
				continue
			}
			for _, pt := range points {
				pm, ok := pt.(map[string]any)
				if !ok {
					continue
				}
				vals, ok := pm["values"].([]any)
				if !ok || len(vals) == 0 {
					continue
				}
				if v, ok := asFloat(vals[0]); ok {
					totalSpend += v
				}
			}
		}
	}
	q.MonthSpendUSD = totalSpend
	q.HasMonthSpend = true
	return q
}

// XaiDefaultModels returns the default official xAI / Grok model catalog.
func XaiDefaultModels() []any {
	return []any{
		makeDefaultModelWithEfforts("grok-4.7", "Grok 4.7", true, true, 500000, 65536, []string{"low", "medium", "high", "xhigh"}, "high"),
		makeDefaultModelWithEfforts("grok-4.20-0309-reasoning", "Grok 4.20 Reasoning", true, true, 256000, 65536, []string{"low", "medium", "high", "xhigh"}, "high"),
		makeDefaultModel("grok-4.20-0309-non-reasoning", "Grok 4.20 Non-Reasoning", false, true, 256000, 65536),
		makeDefaultModel("grok-3-beta", "Grok 3", false, true, 131072, 16384),
		makeDefaultModelWithEfforts("grok-3-mini-beta", "Grok 3 Mini (Reasoning)", true, true, 131072, 16384, []string{"low", "high"}, "low"),
	}
}

// ValidateXaiCallbackPort parses and validates an OAuth loopback callback port.
// Empty or "0" selects an ephemeral port. Explicit ports must be in 1024..65535
// and must not collide with Paragrav's reserved loopback range 45257..45274.
func ValidateXaiCallbackPort(raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0, fmt.Errorf("Invalid OAuth callback port %q: expected a decimal port or 0", raw)
		}
	}
	port, err := strconv.Atoi(trimmed)
	if err != nil || port < 0 || port > 65535 {
		return 0, fmt.Errorf("Invalid OAuth callback port %q: expected 0 or 1024..65535", raw)
	}
	if port == 0 {
		return 0, nil
	}
	if port < 1024 || port > 65535 {
		return 0, fmt.Errorf("Invalid OAuth callback port %d: port must be 0 (ephemeral) or in 1024..65535", port)
	}
	if port >= 45257 && port <= 45274 {
		return 0, fmt.Errorf("OAuth callback port %d is reserved by Paragrav (45257..45274); choose another port", port)
	}
	return port, nil
}

// GeneratePKCEPair generates an RFC 7636 S256 PKCE code_verifier and code_challenge.
func GeneratePKCEPair() (verifier string, challenge string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("generate PKCE verifier: %w", err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func validateOfficialXaiAuthURL(rawURL string) (*url.URL, error) {
	clean := TrimTrailingSlashes(rawURL)
	if clean == "" {
		return nil, fmt.Errorf("xAI OAuth URL is empty")
	}
	u, err := ValidateUpstreamURL(clean, 0)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("xAI OAuth endpoint must use https: %q", rawURL)
	}
	return u, nil
}

// DiscoverXaiOAuthEndpoints queries OIDC discovery at <issuer>/.well-known/openid-configuration
// with HTTPS/SSRF validation. On 404 it falls back to standard /oauth2/authorize,
// /oauth2/token, and /oauth2/userinfo paths under the same HTTPS issuer.
func DiscoverXaiOAuthEndpoints(ctx context.Context, issuer string) (*XaiOAuthEndpoints, error) {
	base := TrimTrailingSlashes(issuer)
	if base == "" {
		base = XaiOAuthIssuer
	}
	baseURL, err := validateOfficialXaiAuthURL(base)
	if err != nil {
		return nil, err
	}
	base = TrimTrailingSlashes(baseURL.String())

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), xaiAuthTimeout)
		defer cancel()
	}

	discoveryURL := base + "/.well-known/openid-configuration"
	if _, err := validateOfficialXaiAuthURL(discoveryURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := xaiHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xAI OIDC discovery failed: %s", RedactSecrets(err.Error()))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusNotFound {
		return fallbackXaiOAuthEndpoints(base)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("xAI OIDC discovery returned HTTP %d", resp.StatusCode)
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, xaiMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read xAI OIDC discovery response: %s", RedactSecrets(err.Error()))
	}
	var raw map[string]any
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		return nil, fmt.Errorf("invalid xAI OIDC discovery JSON: %w", err)
	}
	authURL := TrimTrailingSlashes(firstNonEmptyMapString(raw, "authorization_endpoint"))
	tokenURL := TrimTrailingSlashes(firstNonEmptyMapString(raw, "token_endpoint"))
	userinfoURL := TrimTrailingSlashes(firstNonEmptyMapString(raw, "userinfo_endpoint"))
	if authURL == "" || tokenURL == "" {
		return nil, fmt.Errorf("xAI OIDC discovery missing authorization_endpoint or token_endpoint")
	}
	if _, err := validateOfficialXaiAuthURL(authURL); err != nil {
		return nil, fmt.Errorf("unsafe authorization_endpoint: %w", err)
	}
	if _, err := validateOfficialXaiAuthURL(tokenURL); err != nil {
		return nil, fmt.Errorf("unsafe token_endpoint: %w", err)
	}
	if userinfoURL != "" {
		if _, err := validateOfficialXaiAuthURL(userinfoURL); err != nil {
			return nil, fmt.Errorf("unsafe userinfo_endpoint: %w", err)
		}
	}
	ep := &XaiOAuthEndpoints{
		Issuer:        firstNonEmptyMapString(raw, "issuer"),
		AuthorizeURL:  authURL,
		TokenURL:      tokenURL,
		UserinfoURL:   userinfoURL,
		DeviceAuthURL: TrimTrailingSlashes(firstNonEmptyMapString(raw, "device_authorization_endpoint")),
	}
	if ep.Issuer == "" {
		ep.Issuer = base
	}
	return ep, nil
}

func fallbackXaiOAuthEndpoints(base string) (*XaiOAuthEndpoints, error) {
	ep := &XaiOAuthEndpoints{
		Issuer:       base,
		AuthorizeURL: base + "/oauth2/authorize",
		TokenURL:     base + "/oauth2/token",
		UserinfoURL:  base + "/oauth2/userinfo",
	}
	if _, err := validateOfficialXaiAuthURL(ep.AuthorizeURL); err != nil {
		return nil, err
	}
	if _, err := validateOfficialXaiAuthURL(ep.TokenURL); err != nil {
		return nil, err
	}
	if _, err := validateOfficialXaiAuthURL(ep.UserinfoURL); err != nil {
		return nil, err
	}
	return ep, nil
}

// ValidateXaiAPIKey verifies an official xAI API key (or OAuth access token)
// against `GET https://api.x.ai/v1/models`, without following redirects.
func ValidateXaiAPIKey(ctx context.Context, modelsURL, apiKey string) (*XaiCredentials, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, fmt.Errorf("xAI API key cannot be empty")
	}
	target := TrimTrailingSlashes(modelsURL)
	if target == "" {
		target = XaiModelsURL
	}
	if _, err := validateOfficialXaiAuthURL(target); err != nil {
		return nil, err
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), xaiAuthTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	resp, err := xaiHTTPClientNoRedirects.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s", RedactSecrets(err.Error(), key))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, xaiMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%s", RedactSecrets(err.Error(), key))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("xAI credentials rejected (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, fmt.Errorf("xAI key validation failed (HTTP %d): %s", resp.StatusCode, preview)
	}
	return &XaiCredentials{
		AuthMode:        "api_key",
		APIKey:          key,
		AuthenticatedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func xaiOAuthAllowedLocalhostOrigin(origin string) string {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (host != "127.0.0.1" && host != "localhost") || port == "" {
		return ""
	}
	if _, err := strconv.Atoi(port); err != nil {
		return ""
	}
	return trimmed
}

func renderXaiCallbackHTML(title, message string, ok bool) string {
	accent := "#ef4444"
	if ok {
		accent = "#22c55e"
	}
	return fmt.Sprintf(
		`<!doctype html><html><head><meta charset="utf-8"><title>%s</title>`+
			`<style>body{font-family:system-ui,-apple-system,sans-serif;background:#0f0f12;color:#f4f4f5;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:24px}`+
			`.card{max-width:420px;width:100%%;background:#18181b;border:1px solid #27272a;border-radius:16px;padding:28px;text-align:center}`+
			`.dot{width:12px;height:12px;border-radius:999px;background:%s;display:inline-block;margin-bottom:12px}`+
			`h1{font-size:20px;margin:0 0 8px}p{font-size:14px;color:#a1a1aa;margin:0;line-height:1.5}</style></head>`+
			`<body><div class="card"><span class="dot"></span><h1>%s</h1><p>%s</p></div></body></html>`,
		html.EscapeString(title),
		accent,
		html.EscapeString(title),
		html.EscapeString(message),
	)
}

func parseXaiExpiresAt(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return time.Time{}, false
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, true
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, true
		}
		if sec, err := strconv.ParseInt(s, 10, 64); err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC(), true
		}
		return time.Time{}, false
	case int64:
		if v > 0 {
			return time.Unix(v, 0).UTC(), true
		}
	case int:
		if v > 0 {
			return time.Unix(int64(v), 0).UTC(), true
		}
	case float64:
		if v > 0 {
			return time.Unix(int64(v), 0).UTC(), true
		}
	case json.Number:
		if sec, err := v.Int64(); err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC(), true
		}
	}
	return time.Time{}, false
}

func xaiExpiresAtToProfileString(raw string) string {
	if t, ok := parseXaiExpiresAt(raw); ok {
		return t.UTC().Format(time.RFC3339)
	}
	return strings.TrimSpace(raw)
}

func xaiBuildAuthorizeURL(ep *XaiOAuthEndpoints, clientID, redirectURI, scopes, state, challenge string) (string, error) {
	u, err := url.Parse(ep.AuthorizeURL)
	if err != nil {
		return "", fmt.Errorf("invalid authorize URL: %w", err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", scopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func xaiExchangeCodeForToken(ctx context.Context, client *http.Client, tokenURL, clientID, clientSecret, code, redirectURI, verifier string) (*XaiTokenRefreshResult, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("code_verifier", verifier)
	if strings.TrimSpace(clientSecret) != "" {
		form.Set("client_secret", strings.TrimSpace(clientSecret))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xAI token exchange failed: %s", RedactSecrets(err.Error(), clientSecret, verifier, code))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, xaiMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read xAI token response: %s", RedactSecrets(err.Error(), clientSecret, verifier, code))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), clientSecret, verifier, code)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, fmt.Errorf("xAI token exchange failed (HTTP %d): %s", resp.StatusCode, preview)
	}
	var tokenObj map[string]any
	if err := json.Unmarshal(bodyBytes, &tokenObj); err != nil {
		return nil, fmt.Errorf("invalid xAI token JSON: %w", err)
	}
	accessToken := firstNonEmptyMapString(tokenObj, "access_token", "accessToken")
	if accessToken == "" {
		return nil, fmt.Errorf("xAI token response did not include access_token")
	}
	refreshToken := firstNonEmptyMapString(tokenObj, "refresh_token", "refreshToken")
	expiresIn := int64(0)
	if n, ok := asInt(tokenObj["expires_in"]); ok && n > 0 {
		expiresIn = int64(n)
	}
	expiresAt := ""
	if t, ok := parseXaiExpiresAt(tokenObj["expires_at"]); ok {
		expiresAt = t.UTC().Format(time.RFC3339)
	} else if expiresIn > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339)
	}
	return &XaiTokenRefreshResult{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt,
		ExpiresIn:    expiresIn,
	}, nil
}

func fetchXaiUserinfo(ctx context.Context, userinfoURL, accessToken string) (userID, userName, email string) {
	target := TrimTrailingSlashes(userinfoURL)
	if target == "" {
		return "", "", ""
	}
	if _, err := validateOfficialXaiAuthURL(target); err != nil {
		return "", "", ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", ""
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := xaiHTTPClient.Do(req)
	if err != nil {
		return "", "", ""
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", ""
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil {
		return "", "", ""
	}
	var raw map[string]any
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		return "", "", ""
	}
	userID = firstNonEmptyMapString(raw, "sub", "user_id", "userId", "id")
	userName = firstNonEmptyMapString(raw, "preferred_username", "username", "name", "userName")
	email = firstNonEmptyMapString(raw, "email")
	return userID, userName, email
}

// RunXaiOAuthBrowserLogin performs the official OAuth 2.0 Authorization Code + PKCE (S256)
// flow against a user-registered xAI OAuth Application (oauth_client_...).
func RunXaiOAuthBrowserLogin(ctx context.Context, opts XaiOAuthLoginOptions) (*XaiCredentials, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clientID := strings.TrimSpace(opts.ClientID)
	if clientID == "" {
		return nil, fmt.Errorf("xAI OAuth Client ID is required (register an app at console.x.ai)")
	}
	clientSecret := strings.TrimSpace(opts.ClientSecret)
	scopes := strings.TrimSpace(opts.Scopes)
	if scopes == "" {
		scopes = XaiDefaultOAuthScopes
	}
	port := opts.Port
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("invalid OAuth callback port %d", port)
	}
	if port != 0 {
		if _, err := ValidateXaiCallbackPort(strconv.Itoa(port)); err != nil {
			return nil, err
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	loginCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ep, err := DiscoverXaiOAuthEndpoints(loginCtx, opts.Issuer)
	if err != nil {
		return nil, err
	}
	state, err := randomHexState(16)
	if err != nil {
		return nil, err
	}
	verifier, challenge, err := GeneratePKCEPair()
	if err != nil {
		return nil, err
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to start xAI OAuth callback listener: %w", err)
	}
	tcpPort := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", tcpPort)

	type loginResult struct {
		code string
		err  error
	}
	resCh := make(chan loginResult, 1)
	var once sync.Once
	finish := func(code string, err error) {
		once.Do(func() {
			resCh <- loginResult{code: code, err: err}
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if corsOrigin := xaiOAuthAllowedLocalhostOrigin(r.Header.Get("Origin")); corsOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", corsOrigin)
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = io.WriteString(w, renderXaiCallbackHTML(
				"Return to Paragrav",
				"This endpoint completes xAI OAuth sign-in automatically.",
				false,
			))
			return
		}
		q := r.URL.Query()
		cbState := q.Get("state")
		cbErr := strings.TrimSpace(q.Get("error"))
		cbErrDesc := strings.TrimSpace(q.Get("error_description"))
		cbCode := strings.TrimSpace(q.Get("code"))

		if subtle.ConstantTimeCompare([]byte(cbState), []byte(state)) != 1 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, renderXaiCallbackHTML("Invalid state token", "Restart sign-in from Paragrav.", false))
			return
		}
		if cbErr != "" {
			msg := cbErrDesc
			if msg == "" {
				msg = cbErr
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, renderXaiCallbackHTML("Sign-in cancelled", msg, false))
			finish("", fmt.Errorf("%s", msg))
			return
		}
		if cbCode == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, renderXaiCallbackHTML("Missing authorization code", "Required parameters are missing.", false))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, renderXaiCallbackHTML(
			"Signed in to xAI",
			"Authorization complete. You can return to Paragrav now.",
			true,
		))
		finish(cbCode, nil)
	})

	srv := &http.Server{Handler: mux}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !strings.Contains(serveErr.Error(), "Server closed") {
			finish("", serveErr)
		}
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	loginURL, err := xaiBuildAuthorizeURL(ep, clientID, redirectURI, scopes, state, challenge)
	if err != nil {
		return nil, err
	}
	if opts.OnLoginURL != nil {
		opts.OnLoginURL(loginURL)
	}

	var res loginResult
	select {
	case res = <-resCh:
	case <-loginCtx.Done():
		return nil, loginCtx.Err()
	}
	if res.err != nil {
		return nil, res.err
	}

	tok, err := xaiExchangeCodeForToken(loginCtx, xaiHTTPClientNoRedirects, ep.TokenURL, clientID, clientSecret, res.code, redirectURI, verifier)
	if err != nil {
		return nil, err
	}

	userID, userName, email := fetchXaiUserinfo(loginCtx, ep.UserinfoURL, tok.AccessToken)
	modelsURL := opts.ModelsURL
	if modelsURL == "" {
		modelsURL = XaiModelsURL
	}
	if _, valErr := ValidateXaiAPIKey(loginCtx, modelsURL, tok.AccessToken); valErr != nil {
		return nil, valErr
	}

	return &XaiCredentials{
		AuthMode:          "oauth",
		APIKey:            tok.AccessToken,
		RefreshToken:      tok.RefreshToken,
		TokenExpiresAt:    tok.ExpiresAt,
		OAuthClientID:     clientID,
		OAuthClientSecret: clientSecret,
		OAuthIssuer:       ep.Issuer,
		OAuthAuthorizeURL: ep.AuthorizeURL,
		OAuthTokenURL:     ep.TokenURL,
		OAuthUserinfoURL:  ep.UserinfoURL,
		OAuthScopes:       scopes,
		Email:             email,
		UserID:            userID,
		UserName:          userName,
		AuthenticatedAt:   time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// NeedsXaiTokenRefresh reports whether an OAuth xAI profile has a refresh token
// and is expired or within 60 seconds of expiry.
func NeedsXaiTokenRefresh(profileRaw map[string]any, now time.Time) bool {
	if profileRaw == nil {
		return false
	}
	if strings.ToLower(strings.TrimSpace(asString(profileRaw["xaiAuthMode"]))) != "oauth" {
		return false
	}
	if strings.TrimSpace(asString(profileRaw["xaiRefreshToken"])) == "" {
		return false
	}
	exp, ok := parseXaiExpiresAt(profileRaw["xaiTokenExpiresAt"])
	if !ok {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return !now.Add(xaiRefreshSkew).Before(exp)
}

// RefreshXaiOAuthToken exchanges a stored refresh_token for a new access_token
// against the official xAI OAuth token endpoint.
func RefreshXaiOAuthToken(ctx context.Context, profileRaw map[string]any) (*XaiTokenRefreshResult, error) {
	if profileRaw == nil {
		return nil, fmt.Errorf("xAI OAuth profile metadata is nil")
	}
	refreshToken := strings.TrimSpace(asString(profileRaw["xaiRefreshToken"]))
	if refreshToken == "" {
		return nil, fmt.Errorf("xAI OAuth profile has no refresh_token")
	}
	clientID := strings.TrimSpace(asString(profileRaw["xaiOAuthClientId"]))
	if clientID == "" {
		return nil, fmt.Errorf("xAI OAuth profile has no xaiOAuthClientId")
	}
	clientSecret := strings.TrimSpace(asString(profileRaw["xaiOAuthClientSecret"]))
	tokenURL := TrimTrailingSlashes(asString(profileRaw["xaiOAuthTokenUrl"]))
	if tokenURL == "" {
		issuer := TrimTrailingSlashes(asString(profileRaw["xaiOAuthIssuer"]))
		if issuer == "" {
			issuer = XaiOAuthIssuer
		}
		tokenURL = issuer + "/oauth2/token"
	}
	if _, err := validateOfficialXaiAuthURL(tokenURL); err != nil {
		return nil, err
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), xaiAuthTimeout)
		defer cancel()
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := xaiHTTPClientNoRedirects.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xAI token refresh failed: %s", RedactSecrets(err.Error(), refreshToken, clientSecret))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, xaiMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read xAI token refresh response: %s", RedactSecrets(err.Error(), refreshToken, clientSecret))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), refreshToken, clientSecret)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, fmt.Errorf("xAI token refresh failed (HTTP %d): %s", resp.StatusCode, preview)
	}
	var tokenObj map[string]any
	if err := json.Unmarshal(bodyBytes, &tokenObj); err != nil {
		return nil, fmt.Errorf("invalid xAI token refresh JSON: %w", err)
	}
	accessToken := firstNonEmptyMapString(tokenObj, "access_token", "accessToken")
	if accessToken == "" {
		return nil, fmt.Errorf("xAI token refresh response did not include access_token")
	}
	newRefresh := firstNonEmptyMapString(tokenObj, "refresh_token", "refreshToken")
	if newRefresh == "" {
		newRefresh = refreshToken
	}
	expiresIn := int64(0)
	if n, ok := asInt(tokenObj["expires_in"]); ok && n > 0 {
		expiresIn = int64(n)
	}
	expiresAt := ""
	if t, ok := parseXaiExpiresAt(tokenObj["expires_at"]); ok {
		expiresAt = t.UTC().Format(time.RFC3339)
	} else if expiresIn > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339)
	}
	return &XaiTokenRefreshResult{
		AccessToken:  accessToken,
		RefreshToken: newRefresh,
		ExpiresAt:    expiresAt,
		ExpiresIn:    expiresIn,
	}, nil
}

type xaiRecentRefresh struct {
	oldToken string
	newTok   string
	newRef   string
	newExp   string
	at       time.Time
}

var xaiRefreshLocks sync.Map    // profileID -> *sync.Mutex
var xaiRecentRefreshes sync.Map // profileID -> xaiRecentRefresh

// EnsureFreshXaiAccessToken returns a valid access token for an xAI profile,
// performing at most one singleflight refresh per profile when expired or near expiry.
func EnsureFreshXaiAccessToken(
	ctx context.Context,
	cand *ProfileSpec,
	persist func(profileID, accessToken, refreshToken, expiresAt string) error,
) (string, error) {
	if cand == nil {
		return "", fmt.Errorf("xAI profile is nil")
	}
	if strings.ToLower(strings.TrimSpace(cand.ProviderID)) != "xai" {
		return strings.TrimSpace(cand.APIKey), nil
	}
	if !NeedsXaiTokenRefresh(cand.RawJSON, time.Now().UTC()) {
		return strings.TrimSpace(cand.APIKey), nil
	}
	lockKey := strings.TrimSpace(cand.ID)
	if lockKey == "" {
		lockKey = "default"
	}
	muAny, _ := xaiRefreshLocks.LoadOrStore(lockKey, &sync.Mutex{})
	mu := muAny.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	// Re-check after waiting in case another caller already rotated tokens.
	if cached, ok := xaiRecentRefreshes.Load(lockKey); ok {
		if r, ok := cached.(xaiRecentRefresh); ok && r.oldToken == strings.TrimSpace(cand.APIKey) && time.Since(r.at) < 2*time.Second {
			return r.newTok, nil
		}
	}
	if !NeedsXaiTokenRefresh(cand.RawJSON, time.Now().UTC()) {
		return strings.TrimSpace(cand.APIKey), nil
	}
	refreshed, err := RefreshXaiOAuthToken(ctx, cand.RawJSON)
	if err != nil {
		return "", err
	}
	newRefresh := refreshed.RefreshToken
	if newRefresh == "" {
		newRefresh = strings.TrimSpace(asString(cand.RawJSON["xaiRefreshToken"]))
	}
	newExpires := xaiExpiresAtToProfileString(refreshed.ExpiresAt)
	xaiRecentRefreshes.Store(lockKey, xaiRecentRefresh{
		oldToken: strings.TrimSpace(cand.APIKey),
		newTok:   refreshed.AccessToken,
		newRef:   newRefresh,
		newExp:   newExpires,
		at:       time.Now(),
	})
	if persist != nil {
		_ = persist(cand.ID, refreshed.AccessToken, newRefresh, newExpires)
	}
	return refreshed.AccessToken, nil
}

package byok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	ClaudeAPIBaseURL = "https://api.anthropic.com/v1"
	ClaudeModelsURL  = "https://api.anthropic.com/v1/models"
	ClaudeConsoleURL = "https://console.anthropic.com/settings/keys"

	claudeAuthTimeout  = 10 * time.Second
	claudeMaxBodyBytes = 512 * 1024
)

var claudeHTTPClientNoRedirects = &http.Client{
	Timeout:   claudeAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, claudeAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ClaudeCredentials holds validated Anthropic Console API key metadata.
// Consumer claude.ai subscription OAuth is intentionally unsupported per Anthropic policy.
type ClaudeCredentials struct {
	APIKey          string `json:"apiKey"`
	Email           string `json:"email,omitempty"`
	UserName        string `json:"userName,omitempty"`
	KeyName         string `json:"keyName,omitempty"`
	OrgID           string `json:"orgId,omitempty"`
	AuthenticatedAt string `json:"authenticatedAt,omitempty"`
}

func resolveClaudeModelsURL(rawBaseURL string) (string, error) {
	base := TrimTrailingSlashes(rawBaseURL)
	if base == "" {
		base = ClaudeAPIBaseURL
	}
	parsed, err := ValidateUpstreamURL(base, 0)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return "", errors.New("Claude API key validation requires an https:// endpoint")
	}
	p := strings.TrimRight(parsed.Path, "/")
	if hasSuffixFoldASCII(p, "/models") {
		return rebuildEndpointURL(parsed, p, ""), nil
	}
	if hasSuffixFoldASCII(p, "/messages") {
		p = trimSuffixFoldASCII(p, "/messages")
	}
	if hasSuffixFoldASCII(p, "/v1") {
		return rebuildEndpointURL(parsed, p+"/models", ""), nil
	}
	return rebuildEndpointURL(parsed, p+"/v1/models", ""), nil
}

func parseClaudeModelsResponse(bodyBytes []byte) []any {
	var parsed map[string]any
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil
	}
	dataArr, ok := parsed["data"].([]any)
	if !ok || len(dataArr) == 0 {
		return nil
	}
	out := make([]any, 0, len(dataArr))
	seen := make(map[string]bool)
	for _, raw := range dataArr {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(asString(m["id"]))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		disp := firstNonEmptyMapString(m, "display_name", "displayName")
		if disp == "" {
			disp = id
		}
		maxCtx := 200000
		if n, ok := asInt(m["max_tokens"]); ok && n > 0 {
			maxCtx = n
		}
		maxOut := 64000
		lower := strings.ToLower(id)
		if strings.Contains(lower, "haiku") {
			maxOut = 8192
		} else if strings.Contains(lower, "opus-4") {
			maxOut = 32000
		}
		thinking := IsReasoningModelID(id)
		if thinking {
			out = append(out, makeDefaultModelWithEfforts(id, disp, true, true, maxCtx, maxOut, []string{"none", "low", "medium", "high"}, "medium"))
		} else {
			out = append(out, makeDefaultModel(id, disp, false, true, maxCtx, maxOut))
		}
	}
	return out
}

// ValidateClaudeAPIKey verifies an official Anthropic Console API key via GET /v1/models
// sending x-api-key and anthropic-version (never Authorization: Bearer to official api.anthropic.com).
func ValidateClaudeAPIKey(ctx context.Context, baseURL, apiKey string) (*ClaudeCredentials, []any, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, nil, errors.New("Claude API key cannot be empty")
	}
	target, err := resolveClaudeModelsURL(baseURL)
	if err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), claudeAuthTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("x-api-key", key)
	if !IsOfficialAnthropicURL(target) {
		if u, err := url.Parse(target); err == nil && u.Hostname() != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}

	resp, err := claudeHTTPClientNoRedirects.Do(req)
	if err != nil {
		return nil, nil, errors.New(RedactSecrets(err.Error(), key))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, claudeMaxBodyBytes))
	if err != nil {
		return nil, nil, errors.New(RedactSecrets(err.Error(), key))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, nil, fmt.Errorf("Claude API key rejected (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, nil, fmt.Errorf("Claude key validation failed (HTTP %d): %s", resp.StatusCode, preview)
	}
	models := parseClaudeModelsResponse(bodyBytes)
	orgID := strings.TrimSpace(resp.Header.Get("anthropic-organization-id"))
	return &ClaudeCredentials{
		APIKey:          key,
		OrgID:           orgID,
		AuthenticatedAt: time.Now().UTC().Format(time.RFC3339),
	}, models, nil
}

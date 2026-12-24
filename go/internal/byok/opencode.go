package byok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// OpenCodeAPIBaseURL is the default OpenAI-compatible inference base URL for OpenCode Zen/Go.
	OpenCodeAPIBaseURL = "https://opencode.ai/inference/openai/v1"
	// OpenCodeModelsURL is the live model catalog discovery endpoint for OpenCode Console/Inference.
	OpenCodeModelsURL = "https://opencode.ai/inference/v1/models"
	// OpenCodeConsoleURL is the web console URL where users create/copy API keys.
	OpenCodeConsoleURL = "https://opencode.ai/console"

	openCodeAuthTimeout = 10 * time.Second
)

var openCodeHTTPClient = &http.Client{
	Timeout:   openCodeAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, openCodeAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return CheckSSRFRedirect(r, via, 5, 0)
	},
}

// OpenCodeCredentials stores credentials validated/imported for an OpenCode account.
type OpenCodeCredentials struct {
	APIKey          string `json:"apiKey"`
	Email           string `json:"email,omitempty"`
	UserID          string `json:"userId,omitempty"`
	UserName        string `json:"userName,omitempty"`
	KeyName         string `json:"keyName,omitempty"`
	AuthenticatedAt string `json:"authenticatedAt,omitempty"`
}

// ResolveOpenCodeAuthFilePath returns the standard OpenCode local auth.json path.
func ResolveOpenCodeAuthFilePath(homeDir string) string {
	h := strings.TrimSpace(homeDir)
	if h == "" {
		if envHome, err := os.UserHomeDir(); err == nil {
			h = envHome
		}
	}
	if h == "" {
		return ""
	}
	return filepath.Join(h, ".local", "share", "opencode", "auth.json")
}

// ReadOpenCodeAuthFile reads and parses an OpenCode auth.json file.
// Supports both legacy OpenCode v1 keyed format ({"opencode":{"type":"api","key":"..."}})
// and flat format ({"apiKey":"..."}).
func ReadOpenCodeAuthFile(path string) (*OpenCodeCredentials, error) {
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return nil, errors.New("opencode auth file path is empty")
	}
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid opencode auth.json: %w", err)
	}
	creds := &OpenCodeCredentials{
		APIKey:          firstNonEmptyMapString(raw, "apiKey"),
		Email:           firstNonEmptyMapString(raw, "email"),
		UserID:          firstNonEmptyMapString(raw, "userId", "id"),
		UserName:        firstNonEmptyMapString(raw, "userName", "name", "username"),
		KeyName:         firstNonEmptyMapString(raw, "keyName"),
		AuthenticatedAt: firstNonEmptyMapString(raw, "authenticatedAt"),
	}
	if creds.APIKey == "" {
		// Check OpenCode v1 provider-keyed entries: {"opencode":{"type":"api","key":"..."}}
		for _, providerKey := range []string{"opencode", "opencode-zen", "opencode-go", "opencode-zen-mobile"} {
			if entry, ok := raw[providerKey].(map[string]any); ok {
				if key := firstNonEmptyMapString(entry, "key", "apiKey"); key != "" {
					creds.APIKey = key
					if creds.UserName == "" {
						creds.UserName = firstNonEmptyMapString(entry, "name", "userName")
					}
					if creds.Email == "" {
						creds.Email = firstNonEmptyMapString(entry, "email")
					}
					break
				}
			}
		}
	}
	creds.APIKey = strings.TrimSpace(creds.APIKey)
	if creds.APIKey == "" {
		// As a fallback, scan any provider entry with type=="api" whose key looks like an OpenCode key.
		for name, val := range raw {
			entry, ok := val.(map[string]any)
			if !ok {
				continue
			}
			if strings.Contains(strings.ToLower(name), "opencode") {
				if key := strings.TrimSpace(firstNonEmptyMapString(entry, "key", "apiKey")); key != "" {
					creds.APIKey = key
					break
				}
			}
		}
	}
	if creds.APIKey == "" {
		return nil, errors.New("opencode auth.json does not contain an OpenCode API key")
	}
	return creds, nil
}

// ValidateOpenCodeAPIKey verifies an OpenCode Console API key against the models endpoint.
func ValidateOpenCodeAPIKey(ctx context.Context, modelsURL, apiKey string) (*OpenCodeCredentials, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, errors.New("OpenCode API key cannot be empty")
	}
	target := TrimTrailingSlashes(modelsURL)
	if target == "" {
		target = OpenCodeModelsURL
	}
	if _, err := ValidateUpstreamURL(target, 0); err != nil {
		return nil, err
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), openCodeAuthTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "Paragrav/1.0")

	resp, err := openCodeHTTPClient.Do(req)
	if err != nil {
		return nil, errors.New(RedactSecrets(err.Error(), key))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, errors.New(RedactSecrets(err.Error(), key))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("OpenCode API key rejected (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, fmt.Errorf("OpenCode key validation failed (HTTP %d): %s", resp.StatusCode, preview)
	}

	creds := &OpenCodeCredentials{
		APIKey:          key,
		AuthenticatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if resp.Header.Get("X-OpenCode-Email") != "" {
		creds.Email = strings.TrimSpace(resp.Header.Get("X-OpenCode-Email"))
	}
	return creds, nil
}

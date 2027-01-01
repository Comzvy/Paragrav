package byok

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	// OpenCodeCLIUserAgent is the OpenCode client User-Agent accepted by the
	// hosted inference gateway.
	OpenCodeCLIUserAgent = "opencode/2.6.7"
	// OpenCodeClientName is sent in x-opencode-client for attribution/compatibility.
	OpenCodeClientName = "opencode"

	openCodeAuthTimeout     = 10 * time.Second
	openCodeSessionAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var openCodeSession = initOpenCodeSessionID()

// initOpenCodeSessionID creates a valid OpenCode-format session ID (`ses_` + 12 hex
// timestamp + 14 base62 chars). It stays stable for the lifetime of the process so
// upstream prompt caching can reuse the conversation routing key.
func initOpenCodeSessionID() string {
	now := time.Now().UnixMilli()
	value := ^uint64(now)
	var timeBuf [6]byte
	for i := 0; i < 6; i++ {
		timeBuf[i] = byte((value >> uint(40-8*i)) & 0xff)
	}
	random := make([]byte, 14)
	if _, err := rand.Read(random); err != nil {
		for i := range random {
			random[i] = byte(time.Now().UnixNano() >> uint(i%8))
		}
	}
	var b strings.Builder
	b.Grow(40)
	b.WriteString("ses_")
	b.WriteString(hex.EncodeToString(timeBuf[:]))
	for _, v := range random {
		b.WriteByte(openCodeSessionAlphabet[int(v)%len(openCodeSessionAlphabet)])
	}
	return b.String()
}

// OpenCodeSessionID returns the process-wide OpenCode-compatible session ID.
func OpenCodeSessionID() string {
	return openCodeSession
}

// OpenCodeSessionIDForKey derives a deterministic valid OpenCode-format session ID
// (`ses_` + 12 hex + 14 base62 chars) scoped to sessionKey so concurrent conversations
// get isolated upstream prompt-cache routing while remaining stable across turns.
func OpenCodeSessionIDForKey(sessionKey string) string {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return openCodeSession
	}
	sum := sha256.Sum256([]byte(key))
	var b strings.Builder
	b.Grow(40)
	b.WriteString("ses_")
	b.WriteString(hex.EncodeToString(sum[:6]))
	for i := 0; i < 14; i++ {
		b.WriteByte(openCodeSessionAlphabet[int(sum[6+i])%len(openCodeSessionAlphabet)])
	}
	return b.String()
}

// OpenCodeDefaultModels returns the default OpenCode model catalog.
func OpenCodeDefaultModels() []any {
	return []any{
		makeDefaultModelWithEfforts("claude-sonnet-4-6", "Claude Sonnet 4.6 (OpenCode)", true, true, 200000, 64000, []string{"low", "medium", "high"}, "medium"),
		makeDefaultModelWithEfforts("gpt-5.2", "GPT-5.2 (OpenCode)", true, true, 400000, 32768, []string{"low", "medium", "high"}, "medium"),
		makeDefaultModelWithEfforts("gemini-3.5-flash", "Gemini 3.5 Flash (OpenCode)", true, true, 1048576, 65536, []string{"low", "medium", "high"}, "medium"),
		makeDefaultModelWithEfforts("glm-5.3", "GLM-5.3 (OpenCode)", true, true, 200000, 32768, []string{"low", "medium", "high"}, "medium"),
	}
}

// IsOpenCodeHost reports whether rawURL points at opencode.ai or a subdomain.
func IsOpenCodeHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "opencode.ai" || strings.HasSuffix(host, ".opencode.ai")
}

// ApplyOpenCodeCompatHeaders adds the OpenCode-compatible client headers required
// by the hosted inference gateway.
func ApplyOpenCodeCompatHeaders(h http.Header, apiKey string) {
	ApplyOpenCodeCompatHeadersForSession(h, apiKey, "")
}

// ApplyOpenCodeCompatHeadersForSession adds OpenCode compat headers with an optional
// per-conversation session key (falls back to process-wide OpenCodeSessionID when empty).
func ApplyOpenCodeCompatHeadersForSession(h http.Header, apiKey, sessionKey string) {
	if h == nil {
		return
	}
	h.Set("User-Agent", OpenCodeCLIUserAgent)
	h.Set("x-opencode-client", OpenCodeClientName)
	h.Set("x-opencode-session", OpenCodeSessionIDForKey(sessionKey))
	if key := strings.TrimSpace(apiKey); key != "" {
		h.Set("Authorization", "Bearer "+key)
	}
}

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
	req.Header.Set("User-Agent", OpenCodeCLIUserAgent)
	req.Header.Set("x-opencode-client", OpenCodeClientName)
	req.Header.Set("x-opencode-session", openCodeSession)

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

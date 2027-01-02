package byok

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ChatGptAPIBaseURL      = "https://api.openai.com/v1"
	ChatGptModelsURL       = "https://api.openai.com/v1/models"
	ChatGptResponsesURL    = "https://api.openai.com/v1/responses"
	ChatGptConsoleURL      = "https://platform.openai.com/api-keys"
	ChatGptOAuthIssuer     = "https://auth.openai.com"
	ChatGptAuthorizeURL    = "https://auth.openai.com/api/accounts/authorize"
	ChatGptTokenURL        = "https://auth.openai.com/api/accounts/oauth/token"
	ChatGptDynamicClientID = "dynamic_agent_client"
	ChatGptAgentNameHint   = "Paragrav"
	ChatGptOAuthScopes     = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	ChatGptOAuthResource   = "https://api.openai.com/v1"

	chatGptAuthTimeout  = 12 * time.Second
	chatGptRefreshSkew  = 60 * time.Second
	chatGptMaxBodyBytes = 1024 * 1024
)

var chatGptHTTPClientNoRedirects = &http.Client{
	Timeout:   chatGptAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, chatGptAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ChatGptCredentials holds credentials returned by Sign in with ChatGPT OAuth or OpenAI API key validation.
type ChatGptCredentials struct {
	AuthMode          string `json:"authMode"` // "oauth" or "api_key"
	APIKey            string `json:"apiKey"`
	RefreshToken      string `json:"refreshToken,omitempty"`
	TokenExpiresAt    string `json:"tokenExpiresAt,omitempty"`
	EarliestRefreshAt int64  `json:"earliestRefreshAt,omitempty"`
	OAuthClientID     string `json:"oauthClientId,omitempty"`
	Email             string `json:"email,omitempty"`
	UserID            string `json:"userId,omitempty"`
	UserName          string `json:"userName,omitempty"`
	PlanType          string `json:"planType,omitempty"`
	KeyName           string `json:"keyName,omitempty"`
	AuthenticatedAt   string `json:"authenticatedAt,omitempty"`
}

// ChatGptOAuthLoginOptions configures the loopback Sign in with ChatGPT OAuth 2.0 + PKCE flow.
type ChatGptOAuthLoginOptions struct {
	ClientID       string
	ExtAgentHostID string
	ConfigDir      string
	AuthorizeURL   string
	TokenURL       string
	ModelsURL      string
	Port           int
	Timeout        time.Duration
	OnLoginURL     func(loginURL string)
}

// ChatGptTokenRefreshResult holds rotated OAuth tokens returned by RefreshChatGptOAuthToken.
type ChatGptTokenRefreshResult struct {
	AccessToken       string
	RefreshToken      string
	IDToken           string
	ExpiresAt         string
	ExpiresIn         int64
	EarliestRefreshAt int64
}

// ChatGptDefaultModels returns the default ChatGPT / OpenAI model catalog.
func ChatGptDefaultModels() []any {
	return []any{
		makeDefaultModelWithEfforts("gpt-5.2", "GPT-5.2", true, true, 400000, 32768, []string{"low", "medium", "high", "xhigh"}, "medium"),
		makeDefaultModelWithEfforts("gpt-5", "GPT-5", true, true, 400000, 32768, []string{"low", "medium", "high"}, "medium"),
		makeDefaultModel("gpt-4.1", "GPT-4.1", false, true, 1047576, 32768),
		makeDefaultModel("gpt-4.1-mini", "GPT-4.1 Mini", false, true, 1047576, 32768),
		makeDefaultModelWithEfforts("o4-mini", "OpenAI o4-mini (Reasoning)", true, true, 200000, 100000, []string{"low", "medium", "high"}, "medium"),
		makeDefaultModelWithEfforts("o3", "OpenAI o3 (Reasoning)", true, true, 200000, 100000, []string{"low", "medium", "high"}, "medium"),
	}
}

// ValidateChatGptCallbackPort validates an OAuth callback port (0 ephemeral or 1024..65535 excluding 45257..45274).
func ValidateChatGptCallbackPort(raw string) (int, error) {
	return ValidateXaiCallbackPort(raw)
}

// ResolveOpenAIResponsesURL resolves an OpenAI base URL to the `/v1/responses` endpoint URL.
func ResolveOpenAIResponsesURL(rawBaseURL string) (string, error) {
	base := strings.TrimSpace(rawBaseURL)
	if base == "" {
		base = ChatGptAPIBaseURL
	}
	base = TrimTrailingSlashes(base)
	parsed, err := ValidateUpstreamURL(base, 0)
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(parsed.Path, "/")
	if hasSuffixFoldASCII(p, "/responses") {
		return rebuildEndpointURL(parsed, p, ""), nil
	}
	if hasSuffixFoldASCII(p, "/chat/completions") {
		p = trimSuffixFoldASCII(p, "/chat/completions")
	} else if hasSuffixFoldASCII(p, "/messages") {
		p = trimSuffixFoldASCII(p, "/messages")
	}
	if hasSuffixFoldASCII(p, "/v1") || hasSuffixFoldASCII(p, "/openai") {
		return rebuildEndpointURL(parsed, p+"/responses", ""), nil
	}
	return rebuildEndpointURL(parsed, p+"/v1/responses", ""), nil
}

func validateOfficialOpenAIAuthURL(rawURL string) (*url.URL, error) {
	clean := TrimTrailingSlashes(rawURL)
	if clean == "" {
		return nil, fmt.Errorf("OpenAI OAuth URL is empty")
	}
	u, err := ValidateUpstreamURL(clean, 0)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("OpenAI OAuth endpoint must use https")
	}
	host := strings.ToLower(u.Hostname())
	if host != "auth.openai.com" {
		return nil, fmt.Errorf("unsupported OpenAI OAuth host %q (expected auth.openai.com)", host)
	}
	return u, nil
}

func generateUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// EnsureChatGptExtAgentHostID returns a persistent urn:uuid host identifier stored with 0600 permissions.
func EnsureChatGptExtAgentHostID(configDir string) (string, error) {
	dir := strings.TrimSpace(configDir)
	if dir == "" {
		dir = filepath.Dir(GetDefaultConfigPath())
	}
	p := filepath.Join(dir, "chatgpt-host-id")
	if data, err := os.ReadFile(p); err == nil {
		val := strings.TrimSpace(string(data))
		if strings.HasPrefix(val, "urn:uuid:") && len(val) >= 20 {
			return val, nil
		}
	}
	uid, err := generateUUIDv4()
	if err != nil {
		return "", fmt.Errorf("generate ext_agent_host_id: %w", err)
	}
	val := "urn:uuid:" + uid
	if err := writeAtomicSecretBytes(p, []byte(val+"\n"), true); err != nil {
		return "", fmt.Errorf("persist ext_agent_host_id: %w", err)
	}
	return val, nil
}

// DecodeJWTClaimsUnverified decodes the payload of a JWT solely for non-authoritative display hints
// after receiving the token over a direct TLS exchange with auth.openai.com.
func DecodeJWTClaimsUnverified(token string) (map[string]any, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid JWT format")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode JWT payload: %w", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("parse JWT claims: %w", err)
	}
	return claims, nil
}

func extractChatGptIdentityFromClaims(claims map[string]any) (userID, email, userName, planType, audClientID string) {
	if claims == nil {
		return "", "", "", "", ""
	}
	userID = firstNonEmptyMapString(claims, "sub", "user_id")
	email = firstNonEmptyMapString(claims, "email")
	userName = firstNonEmptyMapString(claims, "name", "preferred_username")
	audClientID = firstNonEmptyMapString(claims, "client_id")
	if audClientID == "" {
		switch a := claims["aud"].(type) {
		case string:
			audClientID = strings.TrimSpace(a)
		case []any:
			if len(a) > 0 {
				audClientID = strings.TrimSpace(asString(a[0]))
			}
		}
	}
	if authObj, ok := claims["https://api.openai.com/auth"].(map[string]any); ok && authObj != nil {
		planType = firstNonEmptyMapString(authObj, "chatgpt_plan_type", "plan_type")
		if userID == "" {
			userID = firstNonEmptyMapString(authObj, "chatgpt_user_id", "user_id")
		}
	}
	return
}

func parseChatGptModelsResponse(bodyBytes []byte) []any {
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
		if vis, ok := m["visibility"].(string); ok && strings.TrimSpace(vis) != "" && strings.TrimSpace(vis) != "list" {
			continue
		}
		id := strings.TrimSpace(asString(m["id"]))
		if id == "" || seen[id] {
			continue
		}
		lower := strings.ToLower(id)
		if strings.Contains(lower, "embedding") || strings.Contains(lower, "whisper") ||
			strings.Contains(lower, "tts-") || strings.Contains(lower, "dall-e") ||
			strings.Contains(lower, "moderation") || strings.Contains(lower, "transcribe") {
			continue
		}
		seen[id] = true
		disp := firstNonEmptyMapString(m, "display_name", "displayName")
		if disp == "" {
			disp = id
		}
		maxCtx := 128000
		if n, ok := asInt(m["context_window"]); ok && n > 0 {
			maxCtx = n
		} else if n, ok := asInt(m["max_tokens"]); ok && n > 0 {
			maxCtx = n
		}
		maxOut := 32768
		if n, ok := asInt(m["max_output_tokens"]); ok && n > 0 {
			maxOut = n
		}
		thinking := IsReasoningModelID(id)
		if thinking {
			out = append(out, makeDefaultModelWithEfforts(id, disp, true, true, maxCtx, maxOut, []string{"low", "medium", "high"}, "medium"))
		} else {
			out = append(out, makeDefaultModel(id, disp, false, true, maxCtx, maxOut))
		}
	}
	return out
}

// ValidateChatGptAccessToken validates an OpenAI API key or ChatGPT OAuth access token via GET /v1/models,
// keeping only visibility=="list" entries when the visibility field is present.
func ValidateChatGptAccessToken(ctx context.Context, modelsURL, token string) (*ChatGptCredentials, []any, error) {
	key := strings.TrimSpace(token)
	if key == "" {
		return nil, nil, fmt.Errorf("ChatGPT token or API key cannot be empty")
	}
	target := TrimTrailingSlashes(modelsURL)
	if target == "" {
		target = ChatGptModelsURL
	}
	u, err := ValidateUpstreamURL(target, 0)
	if err != nil {
		return nil, nil, err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, nil, fmt.Errorf("ChatGPT validation requires an https:// endpoint")
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), chatGptAuthTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	resp, err := chatGptHTTPClientNoRedirects.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%s", RedactSecrets(err.Error(), key))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, chatGptMaxBodyBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("%s", RedactSecrets(err.Error(), key))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, nil, fmt.Errorf("ChatGPT/OpenAI credentials rejected (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, nil, fmt.Errorf("ChatGPT/OpenAI validation failed (HTTP %d): %s", resp.StatusCode, preview)
	}
	models := parseChatGptModelsResponse(bodyBytes)
	if len(models) == 0 {
		models = ChatGptDefaultModels()
	}
	return &ChatGptCredentials{
		AuthMode:        "api_key",
		APIKey:          key,
		AuthenticatedAt: time.Now().UTC().Format(time.RFC3339),
	}, models, nil
}

func renderChatGptCallbackHTML(title, message string, ok bool) string {
	accent := "#ef4444"
	if ok {
		accent = "#10a37f"
	}
	return fmt.Sprintf(
		`<!doctype html><html><head><meta charset="utf-8"><title>%s</title>`+
			`<style>body{font-family:system-ui,-apple-system,sans-serif;background:#0f0f12;color:#f4f4f5;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:24px}`+
			`.card{max-width:420px;width:100%%;background:#18181b;border:1px solid #27272a;border-radius:16px;padding:28px;text-align:center}`+
			`.dot{width:12px;height:12px;border-radius:999px;background:%s;display:inline-block;margin-bottom:12px}`+
			`h1{font-size:20px;margin:0 0 8px}p{font-size:14px;color:#a1a1aa;margin:0;line-height:1.5}</style></head>`+
			`<body><div class="card"><span class="dot"></span><h1>%s</h1><p>%s</p></div></body></html>`,
		html.EscapeString(title), accent, html.EscapeString(title), html.EscapeString(message),
	)
}

func chatGptBuildAuthorizeURL(baseAuthURL, clientID, extHostID, redirectURI, state, challenge string, isDynamic bool) (string, error) {
	u, err := url.Parse(baseAuthURL)
	if err != nil {
		return "", fmt.Errorf("invalid authorize URL: %w", err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", ChatGptOAuthScopes)
	q.Set("resource", ChatGptOAuthResource)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if isDynamic {
		q.Set("agent_name_hint", ChatGptAgentNameHint)
	}
	if extHostID != "" {
		q.Set("ext_agent_host_id", extHostID)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func chatGptParseEarliestRefresh(raw any) int64 {
	switch v := raw.(type) {
	case int64:
		if v > 0 {
			return v
		}
	case int:
		if v > 0 {
			return int64(v)
		}
	case float64:
		if v > 0 {
			return int64(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n > 0 {
			return n
		}
	case string:
		if s := strings.TrimSpace(v); s != "" {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				return n
			}
			if t, ok := parseXaiExpiresAt(s); ok {
				return t.Unix()
			}
		}
	}
	return 0
}

func chatGptPostToken(ctx context.Context, client *http.Client, tokenURL string, form url.Values, secrets ...string) (*ChatGptTokenRefreshResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ChatGPT token request failed: %s", RedactSecrets(err.Error(), secrets...))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, chatGptMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read ChatGPT token response: %s", RedactSecrets(err.Error(), secrets...))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), secrets...)
		if len(preview) > 180 {
			preview = preview[:180] + "..."
		}
		return nil, fmt.Errorf("ChatGPT token request failed (HTTP %d): %s", resp.StatusCode, preview)
	}
	var tokenObj map[string]any
	if err := json.Unmarshal(bodyBytes, &tokenObj); err != nil {
		return nil, fmt.Errorf("invalid ChatGPT token JSON: %w", err)
	}
	accessToken := firstNonEmptyMapString(tokenObj, "access_token", "accessToken")
	if accessToken == "" {
		return nil, fmt.Errorf("ChatGPT token response did not include access_token")
	}
	refreshToken := firstNonEmptyMapString(tokenObj, "refresh_token", "refreshToken")
	idToken := firstNonEmptyMapString(tokenObj, "id_token", "idToken")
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
	return &ChatGptTokenRefreshResult{
		AccessToken:       accessToken,
		RefreshToken:      refreshToken,
		IDToken:           idToken,
		ExpiresAt:         expiresAt,
		ExpiresIn:         expiresIn,
		EarliestRefreshAt: chatGptParseEarliestRefresh(tokenObj["earliest_refresh_at"]),
	}, nil
}

// RunChatGptOAuthLogin performs the official Sign in with ChatGPT OAuth 2.0 + PKCE (S256) flow
// using dynamic_agent_client registration (or a previously issued oaiapp_ client_id).
func RunChatGptOAuthLogin(ctx context.Context, opts ChatGptOAuthLoginOptions) (*ChatGptCredentials, []any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	port := opts.Port
	if port < 0 || port > 65535 {
		return nil, nil, fmt.Errorf("invalid OAuth callback port %d", port)
	}
	if port != 0 {
		if _, err := ValidateChatGptCallbackPort(strconv.Itoa(port)); err != nil {
			return nil, nil, err
		}
	}
	authURL := TrimTrailingSlashes(opts.AuthorizeURL)
	if authURL == "" {
		authURL = ChatGptAuthorizeURL
	}
	tokenURL := TrimTrailingSlashes(opts.TokenURL)
	if tokenURL == "" {
		tokenURL = ChatGptTokenURL
	}
	if _, err := validateOfficialOpenAIAuthURL(authURL); err != nil {
		return nil, nil, err
	}
	if _, err := validateOfficialOpenAIAuthURL(tokenURL); err != nil {
		return nil, nil, err
	}
	savedClientID := strings.TrimSpace(opts.ClientID)
	isDynamic := savedClientID == "" || savedClientID == ChatGptDynamicClientID
	reqClientID := ChatGptDynamicClientID
	if !isDynamic {
		reqClientID = savedClientID
	}
	extHostID := strings.TrimSpace(opts.ExtAgentHostID)
	if extHostID == "" {
		var hostErr error
		extHostID, hostErr = EnsureChatGptExtAgentHostID(opts.ConfigDir)
		if hostErr != nil {
			return nil, nil, hostErr
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	loginCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state, err := randomHexState(16)
	if err != nil {
		return nil, nil, err
	}
	verifier, challenge, err := GeneratePKCEPair()
	if err != nil {
		return nil, nil, err
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to start ChatGPT OAuth callback listener: %w", err)
	}
	tcpPort := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/auth/callback", tcpPort)

	type cbResult struct {
		code     string
		clientID string
		err      error
	}
	resCh := make(chan cbResult, 1)
	var once sync.Once
	finish := func(r cbResult) {
		once.Do(func() { resCh <- r })
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = io.WriteString(w, renderChatGptCallbackHTML("Return to Paragrav", "This endpoint completes ChatGPT sign-in automatically.", false))
			return
		}
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, renderChatGptCallbackHTML("Invalid state token", "Restart sign-in from Paragrav.", false))
			return
		}
		if cbErr := strings.TrimSpace(q.Get("error")); cbErr != "" {
			msg := strings.TrimSpace(q.Get("error_description"))
			if msg == "" {
				msg = cbErr
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, renderChatGptCallbackHTML("Sign-in cancelled", msg, false))
			finish(cbResult{err: fmt.Errorf("%s", msg)})
			return
		}
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, renderChatGptCallbackHTML("Missing authorization code", "Required parameters are missing.", false))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, renderChatGptCallbackHTML("Signed in with ChatGPT", "Authorization complete. You can return to Paragrav now.", true))
		finish(cbResult{code: code, clientID: strings.TrimSpace(q.Get("client_id"))})
	})

	srv := &http.Server{Handler: mux}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !strings.Contains(serveErr.Error(), "Server closed") {
			finish(cbResult{err: serveErr})
		}
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	loginURL, err := chatGptBuildAuthorizeURL(authURL, reqClientID, extHostID, redirectURI, state, challenge, isDynamic)
	if err != nil {
		return nil, nil, err
	}
	if opts.OnLoginURL != nil {
		opts.OnLoginURL(loginURL)
	}

	var cb cbResult
	select {
	case cb = <-resCh:
	case <-loginCtx.Done():
		return nil, nil, loginCtx.Err()
	}
	if cb.err != nil {
		return nil, nil, cb.err
	}

	exchangeClientID := cb.clientID
	if exchangeClientID == "" && !isDynamic {
		exchangeClientID = savedClientID
	}
	if exchangeClientID == "" {
		exchangeClientID = ChatGptDynamicClientID
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", exchangeClientID)
	form.Set("code", cb.code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	tok, err := chatGptPostToken(loginCtx, chatGptHTTPClientNoRedirects, tokenURL, form, cb.code, verifier, extHostID)
	if err != nil {
		return nil, nil, err
	}

	var userID, email, userName, planType, audClientID string
	if tok.IDToken != "" {
		if claims, err := DecodeJWTClaimsUnverified(tok.IDToken); err == nil {
			userID, email, userName, planType, audClientID = extractChatGptIdentityFromClaims(claims)
		}
	}
	if (exchangeClientID == "" || exchangeClientID == ChatGptDynamicClientID) && audClientID != "" {
		exchangeClientID = audClientID
	}
	if exchangeClientID == ChatGptDynamicClientID {
		exchangeClientID = ""
	}

	modelsURL := opts.ModelsURL
	if modelsURL == "" {
		modelsURL = ChatGptModelsURL
	}
	_, models, valErr := ValidateChatGptAccessToken(loginCtx, modelsURL, tok.AccessToken)
	if valErr != nil {
		return nil, nil, fmt.Errorf("ChatGPT sign-in succeeded but API validation failed: %w", valErr)
	}

	return &ChatGptCredentials{
		AuthMode:          "oauth",
		APIKey:            tok.AccessToken,
		RefreshToken:      tok.RefreshToken,
		TokenExpiresAt:    tok.ExpiresAt,
		EarliestRefreshAt: tok.EarliestRefreshAt,
		OAuthClientID:     exchangeClientID,
		Email:             email,
		UserID:            userID,
		UserName:          userName,
		PlanType:          planType,
		AuthenticatedAt:   time.Now().UTC().Format(time.RFC3339),
	}, models, nil
}

// NeedsChatGptTokenRefresh checks whether an OAuth ChatGPT profile should refresh its token,
// strictly honoring earliest_refresh_at unless the access token is already missing or expired.
func NeedsChatGptTokenRefresh(profileRaw map[string]any, accessToken string, now time.Time) bool {
	if profileRaw == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(asString(profileRaw["chatgptAuthMode"])), "oauth") {
		return false
	}
	if strings.TrimSpace(asString(profileRaw["chatgptRefreshToken"])) == "" {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if strings.TrimSpace(accessToken) == "" {
		return true
	}
	exp, hasExp := parseXaiExpiresAt(profileRaw["chatgptTokenExpiresAt"])
	if hasExp && !now.Before(exp) {
		return true
	}
	if earliest := chatGptParseEarliestRefresh(profileRaw["chatgptEarliestRefreshAt"]); earliest > 0 {
		if now.Unix() < earliest {
			return false
		}
		return true
	}
	if !hasExp {
		return false
	}
	return !now.Add(chatGptRefreshSkew).Before(exp)
}

// RefreshChatGptOAuthToken exchanges a stored refresh_token for rotated tokens at auth.openai.com.
func RefreshChatGptOAuthToken(ctx context.Context, refreshToken, clientID string) (*ChatGptTokenRefreshResult, error) {
	ref := strings.TrimSpace(refreshToken)
	if ref == "" {
		return nil, fmt.Errorf("ChatGPT OAuth profile has no refresh_token")
	}
	cid := strings.TrimSpace(clientID)
	if cid == "" {
		return nil, fmt.Errorf("ChatGPT OAuth profile has no chatgptOAuthClientId")
	}
	if _, err := validateOfficialOpenAIAuthURL(ChatGptTokenURL); err != nil {
		return nil, err
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), chatGptAuthTimeout)
		defer cancel()
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", cid)
	form.Set("refresh_token", ref)
	return chatGptPostToken(ctx, chatGptHTTPClientNoRedirects, ChatGptTokenURL, form, ref)
}

type chatGptRecentRefresh struct {
	oldToken string
	newTok   string
	at       time.Time
}

var chatGptRefreshLocks sync.Map
var chatGptRecentRefreshes sync.Map

// EnsureFreshChatGptAccessToken returns a valid ChatGPT OAuth access token with singleflight refresh
// that honors earliest_refresh_at.
func EnsureFreshChatGptAccessToken(
	ctx context.Context,
	cand *ProfileSpec,
	persist func(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error,
) (string, error) {
	if cand == nil {
		return "", fmt.Errorf("ChatGPT profile is nil")
	}
	if !strings.EqualFold(strings.TrimSpace(cand.ProviderID), "chatgpt") {
		return strings.TrimSpace(cand.APIKey), nil
	}
	if !NeedsChatGptTokenRefresh(cand.RawJSON, cand.APIKey, time.Now().UTC()) {
		return strings.TrimSpace(cand.APIKey), nil
	}
	lockKey := strings.TrimSpace(cand.ID)
	if lockKey == "" {
		lockKey = "default"
	}
	muAny, _ := chatGptRefreshLocks.LoadOrStore(lockKey, &sync.Mutex{})
	mu := muAny.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	if cached, ok := chatGptRecentRefreshes.Load(lockKey); ok {
		if r, ok := cached.(chatGptRecentRefresh); ok && r.oldToken == strings.TrimSpace(cand.APIKey) && time.Since(r.at) < 2*time.Second {
			return r.newTok, nil
		}
	}
	if !NeedsChatGptTokenRefresh(cand.RawJSON, cand.APIKey, time.Now().UTC()) {
		return strings.TrimSpace(cand.APIKey), nil
	}
	ref := strings.TrimSpace(asString(cand.RawJSON["chatgptRefreshToken"]))
	cid := strings.TrimSpace(asString(cand.RawJSON["chatgptOAuthClientId"]))
	refreshed, err := RefreshChatGptOAuthToken(ctx, ref, cid)
	if err != nil {
		return "", err
	}
	newRef := refreshed.RefreshToken
	if newRef == "" {
		newRef = ref
	}
	newExp := xaiExpiresAtToProfileString(refreshed.ExpiresAt)
	chatGptRecentRefreshes.Store(lockKey, chatGptRecentRefresh{
		oldToken: strings.TrimSpace(cand.APIKey),
		newTok:   refreshed.AccessToken,
		at:       time.Now(),
	})
	if persist != nil {
		_ = persist(cand.ID, refreshed.AccessToken, newRef, newExp, refreshed.EarliestRefreshAt)
	}
	return refreshed.AccessToken, nil
}

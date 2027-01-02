package byok

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// CommandCodeAPIBaseURL is the default production API base URL for CommandCode.
	CommandCodeAPIBaseURL = "https://api.commandcode.ai"
	// CommandCodeStudioURL is the default web studio URL used for browser sign-in.
	CommandCodeStudioURL = "https://commandcode.ai"
	// CommandCodeGeneratePath is the CommandCode streaming NDJSON inference endpoint.
	CommandCodeGeneratePath = "/v1/generate"
	// CommandCodeWhoamiPath is the CommandCode auth validation & account info endpoint.
	CommandCodeWhoamiPath = "/v1/whoami"
	// CommandCodeModelsPath is the CommandCode live model catalog endpoint.
	CommandCodeModelsPath = "/provider/v1/models?view=client"
	// CommandCodeCreditsPath is the CommandCode credits & rolling window quota endpoint.
	CommandCodeCreditsPath = "/alpha/billing/credits"
	// CommandCodeSubscriptionsPath is the CommandCode subscription status/plan endpoint.
	CommandCodeSubscriptionsPath = "/alpha/billing/subscriptions"
	// CommandCodeUsageSummaryPath is the CommandCode billing-period usage summary endpoint.
	CommandCodeUsageSummaryPath = "/alpha/usage/summary"
	// CommandCodeCLIVersion is the embedded CLI version checked by CommandCode API gates.
	CommandCodeCLIVersion = "1.99.0"
	// CommandCodeSurfaceVersion is the matching CommandCode desktop surface version.
	CommandCodeSurfaceVersion = "0.2.8"

	commandCodeAuthTimeout       = 10 * time.Second
	maxCommandCodeCallbackBytes  = 64 * 1024
	commandCodeDefaultMaxTokens  = 64000
	commandCodeMaxResponseTokens = 65536
)

var commandCodeHTTPClient = &http.Client{
	Timeout:   commandCodeAuthTimeout,
	Transport: NewSSRFGuardedTransport(nil, false, commandCodeAuthTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return CheckSSRFRedirect(r, via, 5, 0)
	},
}

// CommandCodeCredentials stores credentials returned by CommandCode browser login
// or loaded from `~/.commandcode/auth.json`.
type CommandCodeCredentials struct {
	APIKey          string `json:"apiKey"`
	UserID          string `json:"userId,omitempty"`
	UserName        string `json:"userName,omitempty"`
	KeyName         string `json:"keyName,omitempty"`
	AuthenticatedAt string `json:"authenticatedAt,omitempty"`
	PlanID          string `json:"planId,omitempty"`
}

// CommandCodeUser represents the subset of `/v1/whoami` fields Paragrav displays.
type CommandCodeUser struct {
	UserID   string         `json:"userId,omitempty"`
	UserName string         `json:"userName,omitempty"`
	Email    string         `json:"email,omitempty"`
	OrgID    string         `json:"orgId,omitempty"`
	OrgName  string         `json:"orgName,omitempty"`
	PlanID   string         `json:"planId,omitempty"`
	Raw      map[string]any `json:"raw,omitempty"`
}

// CommandCodeLoginOptions configures the loopback browser sign-in flow.
type CommandCodeLoginOptions struct {
	StudioBaseURL string
	APIBaseURL    string
	Port          int
	Timeout       time.Duration
	OnLoginURL    func(loginURL string)
}

// CommandCodeWindowLimit describes a rolling CommandCode quota window (5-hour, weekly, or monthly).
type CommandCodeWindowLimit struct {
	Used             float64 `json:"used"`
	Cap              float64 `json:"cap"`
	UsedPercent      int     `json:"usedPercent"`
	RemainingPercent int     `json:"remainingPercent"`
	Exceeded         bool    `json:"exceeded"`
	ResetAtMs        int64   `json:"resetAtMs"`
	ResetRemainingMs int64   `json:"resetRemainingMs"`
}

// CommandCodeQuota holds cached quota and credit snapshot fetched from CommandCode billing endpoints.
type CommandCodeQuota struct {
	OK                  bool                    `json:"ok"`
	FetchedAtMs         int64                   `json:"fetchedAtMs"`
	PlanID              string                  `json:"planId,omitempty"`
	SubscriptionStatus  string                  `json:"subscriptionStatus,omitempty"`
	PeriodEnd           string                  `json:"periodEnd,omitempty"`
	MonthlyCredits      float64                 `json:"monthlyCredits"`
	PurchasedCredits    float64                 `json:"purchasedCredits"`
	FreeCredits         float64                 `json:"freeCredits"`
	TotalMonthlyCredits float64                 `json:"totalMonthlyCredits"`
	BelowThreshold      bool                    `json:"belowThreshold"`
	Limited             bool                    `json:"limited"`
	FiveHour            *CommandCodeWindowLimit `json:"fiveHour"`
	Weekly              *CommandCodeWindowLimit `json:"weekly"`
	Monthly             *CommandCodeWindowLimit `json:"monthly"`
	Error               string                  `json:"error,omitempty"`
}

// ResolveCommandCodeAuthFilePath returns `<homeDir>/.commandcode/auth.json`.
func ResolveCommandCodeAuthFilePath(homeDir string) string {
	h := strings.TrimSpace(homeDir)
	if h == "" {
		if envHome, err := os.UserHomeDir(); err == nil {
			h = envHome
		}
	}
	if h == "" {
		return ""
	}
	return filepath.Join(h, ".commandcode", "auth.json")
}

// ReadCommandCodeAuthFile reads and parses a CommandCode `auth.json` file.
func ReadCommandCodeAuthFile(path string) (*CommandCodeCredentials, error) {
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return nil, errors.New("commandcode auth file path is empty")
	}
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, err
	}
	var creds CommandCodeCredentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("invalid commandcode auth.json: %w", err)
	}
	creds.APIKey = strings.TrimSpace(creds.APIKey)
	if creds.APIKey == "" {
		return nil, errors.New("commandcode auth.json does not contain apiKey")
	}
	return &creds, nil
}

// BuildCommandCodeLoginURL constructs the official CommandCode browser auth URL.
func BuildCommandCodeLoginURL(studioBaseURL string, port int, state string) string {
	base := TrimTrailingSlashes(studioBaseURL)
	if base == "" {
		base = CommandCodeStudioURL
	}
	cb := url.QueryEscape(fmt.Sprintf("http://127.0.0.1:%d/callback", port))
	st := url.QueryEscape(state)
	return fmt.Sprintf("%s/studio/auth/cli?callback=%s&state=%s&mode=redirect", base, cb, st)
}

// ValidateCommandCodeAPIKey verifies an API key against `GET /v1/whoami`.
func ValidateCommandCodeAPIKey(ctx context.Context, baseURL, apiKey string) (*CommandCodeUser, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, errors.New("CommandCode API key cannot be empty")
	}
	base := TrimTrailingSlashes(baseURL)
	if base == "" {
		base = CommandCodeAPIBaseURL
	}
	if _, err := ValidateUpstreamURL(base, 0); err != nil {
		return nil, err
	}
	if u, err := url.Parse(base); err != nil || !strings.EqualFold(u.Scheme, "https") {
		return nil, errors.New("CommandCode API key validation requires an https:// endpoint")
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), commandCodeAuthTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+CommandCodeWhoamiPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "cli")
	req.Header.Set("x-command-code-version", CommandCodeCLIVersion)
	req.Header.Set("x-cli-environment", "production")
	req.Header.Set("x-cli-surface", "desktop")
	req.Header.Set("x-cli-surface-version", CommandCodeSurfaceVersion)

	resp, err := commandCodeHTTPClient.Do(req)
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
		return nil, fmt.Errorf("CommandCode API key rejected (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(strings.TrimSpace(string(bodyBytes)), key)
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		return nil, fmt.Errorf("CommandCode whoami failed (HTTP %d): %s", resp.StatusCode, preview)
	}

	var raw map[string]any
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		return nil, fmt.Errorf("invalid whoami response: %w", err)
	}
	user := &CommandCodeUser{Raw: raw}
	if uObj, ok := raw["user"].(map[string]any); ok {
		user.UserID = firstNonEmptyMapString(uObj, "id", "userId")
		user.UserName = firstNonEmptyMapString(uObj, "name", "userName", "username", "login")
		user.Email = firstNonEmptyMapString(uObj, "email")
	}
	if user.UserID == "" {
		user.UserID = firstNonEmptyMapString(raw, "userId", "id")
	}
	if user.UserName == "" {
		user.UserName = firstNonEmptyMapString(raw, "userName", "name", "username", "login")
	}
	if user.Email == "" {
		user.Email = firstNonEmptyMapString(raw, "email")
	}
	if orgObj, ok := raw["org"].(map[string]any); ok {
		user.OrgID = firstNonEmptyMapString(orgObj, "id")
		user.OrgName = firstNonEmptyMapString(orgObj, "name")
		user.PlanID = firstNonEmptyMapString(orgObj, "planId", "plan")
	}
	return user, nil
}

func randomHexState(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func commandCodeAllowedCORSOrigin(origin string) string {
	switch origin {
	case "https://commandcode.ai", "https://staging.commandcode.ai", "http://localhost:3000":
		return origin
	default:
		return "https://commandcode.ai"
	}
}

func renderCommandCodeCallbackHTML(title, message string, ok bool) string {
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

// RunCommandCodeBrowserLogin starts a loopback callback server, emits the
// studio login URL via opts.OnLoginURL, waits for the browser redirect callback,
// validates the API key with `/v1/whoami`, and returns the resulting credentials.
func RunCommandCodeBrowserLogin(ctx context.Context, opts CommandCodeLoginOptions) (*CommandCodeCredentials, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	loginCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state, err := randomHexState(16)
	if err != nil {
		return nil, err
	}

	addr := fmt.Sprintf("127.0.0.1:%d", opts.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to start CommandCode callback listener: %w", err)
	}
	tcpPort := ln.Addr().(*net.TCPAddr).Port

	type loginResult struct {
		creds *CommandCodeCredentials
		err   error
	}
	resCh := make(chan loginResult, 1)
	var once sync.Once
	finish := func(creds *CommandCodeCredentials, err error) {
		once.Do(func() {
			resCh <- loginResult{creds: creds, err: err}
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", commandCodeAllowedCORSOrigin(r.Header.Get("Origin")))
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Cache-Control", "no-store")

		if r.Method == http.MethodOptions {
			if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
				w.Header().Set("Access-Control-Allow-Private-Network", "true")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = io.WriteString(w, renderCommandCodeCallbackHTML(
				"Return to Paragrav",
				"This endpoint completes CommandCode sign-in automatically.",
				false,
			))
			return
		}

		body, readErr := io.ReadAll(io.LimitReader(r.Body, maxCommandCodeCallbackBytes+1))
		if readErr != nil || len(body) > maxCommandCodeCallbackBytes {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = io.WriteString(w, `{"success":false,"error":"Payload too large"}`)
			return
		}

		ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
		var cbState, cbAPIKey, cbUserID, cbUserName, cbKeyName, cbErr, cbErrDesc string
		isForm := ct == "application/x-www-form-urlencoded"
		if isForm {
			vals, parseErr := url.ParseQuery(string(body))
			if parseErr != nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, renderCommandCodeCallbackHTML("Invalid callback", "Could not parse form payload.", false))
				return
			}
			cbState = vals.Get("state")
			cbAPIKey = vals.Get("apiKey")
			cbUserID = vals.Get("userId")
			cbUserName = vals.Get("userName")
			cbKeyName = vals.Get("keyName")
			cbErr = vals.Get("error")
			cbErrDesc = vals.Get("error_description")
		} else {
			var payload map[string]any
			if parseErr := json.Unmarshal(body, &payload); parseErr != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"success":false,"error":"Invalid JSON"}`)
				return
			}
			cbState = asString(payload["state"])
			cbAPIKey = asString(payload["apiKey"])
			cbUserID = asString(payload["userId"])
			cbUserName = asString(payload["userName"])
			cbKeyName = asString(payload["keyName"])
			cbErr = asString(payload["error"])
			cbErrDesc = asString(payload["error_description"])
		}

		if subtle.ConstantTimeCompare([]byte(cbState), []byte(state)) != 1 {
			if isForm {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, renderCommandCodeCallbackHTML("Invalid state token", "Restart sign-in from Paragrav.", false))
			} else {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"success":false,"error":"Invalid state token"}`)
			}
			return
		}

		if cbErr != "" {
			msg := cbErrDesc
			if msg == "" {
				msg = cbErr
			}
			if isForm {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, renderCommandCodeCallbackHTML("Sign-in cancelled", msg, false))
			} else {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"success":true}`)
			}
			finish(nil, errors.New(msg))
			return
		}

		cbAPIKey = strings.TrimSpace(cbAPIKey)
		if cbAPIKey == "" {
			if isForm {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, renderCommandCodeCallbackHTML("Missing API key", "Required parameters are missing.", false))
			} else {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"success":false,"error":"Missing apiKey"}`)
			}
			return
		}

		creds := &CommandCodeCredentials{
			APIKey:          cbAPIKey,
			UserID:          strings.TrimSpace(cbUserID),
			UserName:        strings.TrimSpace(cbUserName),
			KeyName:         strings.TrimSpace(cbKeyName),
			AuthenticatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if isForm {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			label := creds.UserName
			if label == "" {
				label = "your CommandCode account"
			}
			_, _ = io.WriteString(w, renderCommandCodeCallbackHTML(
				"Signed in to CommandCode",
				fmt.Sprintf("Connected as %s. You can return to Paragrav now.", label),
				true,
			))
		} else {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"success":true}`)
		}
		finish(creds, nil)
	})

	srv := &http.Server{Handler: mux}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			finish(nil, serveErr)
		}
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	loginURL := BuildCommandCodeLoginURL(opts.StudioBaseURL, tcpPort, state)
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

	// Best-effort /v1/whoami validation to confirm key & enrich account metadata.
	apiBase := opts.APIBaseURL
	if apiBase == "" {
		apiBase = CommandCodeAPIBaseURL
	}
	user, valErr := ValidateCommandCodeAPIKey(loginCtx, apiBase, res.creds.APIKey)
	if valErr != nil {
		return nil, valErr
	}
	if res.creds.UserID == "" {
		res.creds.UserID = user.UserID
	}
	if res.creds.UserName == "" {
		if user.UserName != "" {
			res.creds.UserName = user.UserName
		} else if user.Email != "" {
			res.creds.UserName = user.Email
		}
	}
	if res.creds.PlanID == "" && user.PlanID != "" {
		res.creds.PlanID = user.PlanID
	}
	return res.creds, nil
}

// ResolveCommandCodeGenerateURL resolves the POST `/v1/generate` endpoint URL.
func ResolveCommandCodeGenerateURL(rawBaseURL string) (string, error) {
	clean := TrimTrailingSlashes(rawBaseURL)
	if clean == "" {
		clean = CommandCodeAPIBaseURL
	}
	if _, err := ValidateUpstreamURL(clean, 0); err != nil {
		return "", err
	}
	if strings.HasSuffix(strings.ToLower(clean), CommandCodeGeneratePath) {
		return clean, nil
	}
	return clean + CommandCodeGeneratePath, nil
}

// GeminiToCommandCodeRequest translates a Gemini/CloudCode generateContent payload
// into the CommandCode `/v1/generate` request envelope.
func GeminiToCommandCodeRequest(geminiReq map[string]any, actualModelID string, reasoningEffort string) map[string]any {
	wireMessages := make([]any, 0)
	var systemText string

	if geminiReq != nil {
		if sysInst, ok := geminiReq["systemInstruction"].(map[string]any); ok {
			systemText = extractGeminiTextParts(sysInst)
		} else if sysInst, ok := geminiReq["system_instruction"].(map[string]any); ok {
			systemText = extractGeminiTextParts(sysInst)
		}

		if contents, ok := geminiReq["contents"].([]any); ok {
			callSeq := 0
			toolNameByID := make(map[string]string)
			pendingCallIDsByName := make(map[string][]string)
			lastSeenCallIDByName := make(map[string]string)

			buildToolResult := func(fr map[string]any) map[string]any {
				name := strings.TrimSpace(asString(fr["name"]))
				callID := strings.TrimSpace(asString(fr["id"]))
				if callID == "" {
					if q := pendingCallIDsByName[name]; len(q) > 0 {
						callID = q[0]
						pendingCallIDsByName[name] = q[1:]
					} else if last := lastSeenCallIDByName[name]; last != "" {
						callID = last
					} else {
						callSeq++
						prefix := name
						if prefix == "" {
							prefix = "tool"
						}
						callID = fmt.Sprintf("call_%s_%d", prefix, callSeq)
					}
				} else if q := pendingCallIDsByName[name]; len(q) > 0 {
					filtered := q[:0]
					removed := false
					for _, id := range q {
						if !removed && id == callID {
							removed = true
							continue
						}
						filtered = append(filtered, id)
					}
					pendingCallIDsByName[name] = filtered
				}
				if name == "" && callID != "" {
					name = toolNameByID[callID]
				}
				if name == "" {
					name = "unknown"
				}
				var valStr string
				if respObj := fr["response"]; respObj != nil {
					if s, ok := respObj.(string); ok {
						valStr = s
					} else if b, err := json.Marshal(respObj); err == nil {
						valStr = string(b)
					}
				}
				return map[string]any{
					"type":       "tool-result",
					"toolCallId": callID,
					"toolName":   name,
					"output": map[string]any{
						"type":  "text",
						"value": valStr,
					},
				}
			}

			for _, item := range contents {
				c, ok := item.(map[string]any)
				if !ok {
					continue
				}
				role := strings.ToLower(asString(c["role"]))
				parts, _ := c["parts"].([]any)

				if role == "model" || role == "assistant" {
					outParts := make([]any, 0, len(parts))
					toolParts := make([]any, 0)
					for _, rawPart := range parts {
						part, ok := rawPart.(map[string]any)
						if !ok {
							continue
						}
						if thought, _ := part["thought"].(bool); thought {
							if txt := asString(part["text"]); strings.TrimSpace(txt) != "" {
								outParts = append(outParts, map[string]any{
									"type": "reasoning",
									"text": txt,
								})
							}
							continue
						}
						fr, ok := part["functionResponse"].(map[string]any)
						if !ok {
							fr, ok = part["function_response"].(map[string]any)
						}
						if ok {
							toolParts = append(toolParts, buildToolResult(fr))
							continue
						}
						if txt, hasText := part["text"].(string); hasText && txt != "" {
							outParts = append(outParts, map[string]any{
								"type": "text",
								"text": txt,
							})
						}
						fc, ok := part["functionCall"].(map[string]any)
						if !ok {
							fc, ok = part["function_call"].(map[string]any)
						}
						if ok {
							name := strings.TrimSpace(asString(fc["name"]))
							if name == "" {
								continue
							}
							callID := strings.TrimSpace(asString(fc["id"]))
							if callID == "" {
								callSeq++
								callID = fmt.Sprintf("call_%s_%d", name, callSeq)
							}
							toolNameByID[callID] = name
							pendingCallIDsByName[name] = append(pendingCallIDsByName[name], callID)
							lastSeenCallIDByName[name] = callID
							input := fc["args"]
							if input == nil {
								input = map[string]any{}
							}
							outParts = append(outParts, map[string]any{
								"type":       "tool-call",
								"toolCallId": callID,
								"toolName":   name,
								"input":      input,
							})
						}
					}
					if len(outParts) > 0 {
						wireMessages = append(wireMessages, map[string]any{
							"role":    "assistant",
							"content": outParts,
						})
					}
					if len(toolParts) > 0 {
						wireMessages = append(wireMessages, map[string]any{
							"role":    "tool",
							"content": toolParts,
						})
					}
					continue
				}

				userParts := make([]any, 0, len(parts))
				toolParts := make([]any, 0)
				for _, rawPart := range parts {
					part, ok := rawPart.(map[string]any)
					if !ok {
						continue
					}
					fr, ok := part["functionResponse"].(map[string]any)
					if !ok {
						fr, ok = part["function_response"].(map[string]any)
					}
					if ok {
						toolParts = append(toolParts, buildToolResult(fr))
						continue
					}
					if txt, hasText := part["text"].(string); hasText && txt != "" {
						userParts = append(userParts, map[string]any{
							"type": "text",
							"text": txt,
						})
					}
					inline, ok := part["inlineData"].(map[string]any)
					if !ok {
						inline, ok = part["inline_data"].(map[string]any)
					}
					if ok {
						mime := asString(inline["mimeType"])
						if mime == "" {
							mime = asString(inline["mime_type"])
						}
						data := asString(inline["data"])
						if mime != "" && data != "" {
							userParts = append(userParts, map[string]any{
								"type":     "image",
								"image":    fmt.Sprintf("data:%s;base64,%s", mime, data),
								"mimeType": mime,
							})
						}
					}
				}
				if len(toolParts) > 0 {
					wireMessages = append(wireMessages, map[string]any{
						"role":    "tool",
						"content": toolParts,
					})
				}
				if len(userParts) > 0 {
					wireMessages = append(wireMessages, map[string]any{
						"role":    "user",
						"content": userParts,
					})
				}
			}
		}
	}

	wireTools := make([]any, 0)
	if geminiReq != nil {
		if rawTools, ok := geminiReq["tools"].([]any); ok {
			for _, rt := range rawTools {
				tObj, ok := rt.(map[string]any)
				if !ok {
					continue
				}
				decls, _ := tObj["functionDeclarations"].([]any)
				if len(decls) == 0 {
					decls, _ = tObj["function_declarations"].([]any)
				}
				for _, rd := range decls {
					d, ok := rd.(map[string]any)
					if !ok {
						continue
					}
					name := asString(d["name"])
					if name == "" {
						continue
					}
					schema := d["parameters"]
					if schema == nil {
						schema = d["parametersJsonSchema"]
					}
					if schema != nil {
						if norm, err := NormalizeSchemaTypes(schema, 0); err == nil && norm != nil {
							schema = norm
						}
					} else {
						schema = map[string]any{"type": "object", "properties": map[string]any{}}
					}
					wireTools = append(wireTools, map[string]any{
						"name":         name,
						"description":  asString(d["description"]),
						"input_schema": schema,
					})
				}
			}
		}
	}

	maxTokens := commandCodeDefaultMaxTokens
	var temperature any
	var topP any
	var stopSeqs []any
	if geminiReq != nil {
		if gc, ok := geminiReq["generationConfig"].(map[string]any); ok {
			if mt := ccAsInt(gc["maxOutputTokens"]); mt > 0 {
				if mt > commandCodeMaxResponseTokens {
					mt = commandCodeMaxResponseTokens
				}
				maxTokens = mt
			}
			if t, ok := gc["temperature"]; ok && t != nil {
				temperature = t
			}
			if p, ok := gc["topP"]; ok && p != nil {
				topP = p
			} else if p, ok := gc["top_p"]; ok && p != nil {
				topP = p
			}
			if stops := firstSlice(gc["stopSequences"], gc["stop_sequences"]); len(stops) > 0 {
				stopSeqs = stops
			}
		}
	}

	systemText = appendUpdateStepsReminder(systemText, geminiReq)

	params := map[string]any{
		"model":      actualModelID,
		"messages":   wireMessages,
		"tools":      wireTools,
		"system":     systemText,
		"max_tokens": maxTokens,
		"stream":     true,
	}
	if temperature != nil {
		params["temperature"] = temperature
	}
	if topP != nil {
		params["top_p"] = topP
	}
	if len(stopSeqs) > 0 {
		params["stop"] = stopSeqs
	}
	if tc := geminiToOpenAIToolChoice(geminiReq); tc != nil {
		params["tool_choice"] = tc
	}
	if rf := geminiToOpenAIResponseFormat(geminiReq); rf != nil {
		params["response_format"] = rf
	}
	if eff := NormalizeEffortValue(reasoningEffort); eff != "" {
		if eff == "none" {
			params["reasoning_effort"] = "off"
		} else {
			params["reasoning_effort"] = eff
		}
	}

	env := runtime.GOOS
	if env == "" {
		env = "linux"
	}
	config := buildCommandCodeWorkspaceConfig(extractCommandCodeWorkingDir(geminiReq), env, time.Now().UTC().Format("2006-01-02"))

	return map[string]any{
		"config":         config,
		"memory":         nil,
		"taste":          nil,
		"skills":         nil,
		"permissionMode": "standard",
		"params":         params,
	}
}

type commandCodeWorkspaceMeta struct {
	workingDir    string
	environment   string
	structure     []string
	isGitRepo     bool
	currentBranch string
	mainBranch    string
	gitStatus     string
	recentCommits []string
	fetchedAt     time.Time
}

var (
	commandCodeWorkspaceMu    sync.Mutex
	commandCodeWorkspaceCache = make(map[string]commandCodeWorkspaceMeta)
)

func extractCommandCodeWorkingDir(geminiReq map[string]any) string {
	if geminiReq == nil {
		return ""
	}
	var sysText string
	if sysInst, ok := geminiReq["systemInstruction"].(map[string]any); ok {
		sysText = extractGeminiTextParts(sysInst)
	} else if sysInst, ok := geminiReq["system_instruction"].(map[string]any); ok {
		sysText = extractGeminiTextParts(sysInst)
	}
	if sysText != "" {
		lines := strings.Split(sysText, "\n")
		for i, rawLine := range lines {
			line := strings.TrimSpace(rawLine)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "Command Working Directory:") {
				val := strings.TrimSpace(strings.TrimPrefix(line, "Command Working Directory:"))
				val = strings.Trim(val, "`\"'")
				if val != "" && filepath.IsAbs(val) {
					return filepath.Clean(val)
				}
			}
			if strings.HasPrefix(line, "Active Workspaces:") {
				for j := i + 1; j < len(lines); j++ {
					cand := strings.TrimSpace(lines[j])
					if cand == "" {
						continue
					}
					if strings.HasSuffix(cand, ":") && !filepath.IsAbs(strings.Trim(cand, "`\"'")) {
						break
					}
					cand = strings.TrimLeft(cand, "-*\u2022 ")
					cand = strings.TrimSpace(cand)
					if spaceIdx := strings.IndexByte(cand, ' '); spaceIdx > 0 && strings.HasPrefix(cand, "/") {
						if cand[spaceIdx+1] == '"' || strings.Contains(cand[spaceIdx+1:], "(") {
							cand = cand[:spaceIdx]
						}
					}
					cand = strings.Trim(cand, "`\"'")
					if cand != "" && filepath.IsAbs(cand) {
						return filepath.Clean(cand)
					}
				}
			}
		}
	}
	return ""
}

func runBoundedGit(dir string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	fullArgs := append([]string{"-c", "core.fsmonitor=false", "-c", "safe.directory=" + dir, "--no-pager", "-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func collectCommandCodeWorkspaceMeta(workingDir, env string) commandCodeWorkspaceMeta {
	meta := commandCodeWorkspaceMeta{
		workingDir:  workingDir,
		environment: env,
		structure:   []string{},
		fetchedAt:   time.Now(),
	}
	if workingDir == "" {
		return meta
	}
	info, err := os.Stat(workingDir)
	if err != nil || !info.IsDir() {
		meta.workingDir = ""
		return meta
	}
	skipNames := map[string]bool{
		".git": true, "node_modules": true, "build": true, "target": true, ".gradle": true, "dist": true,
	}
	if entries, err := os.ReadDir(workingDir); err == nil {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			name := e.Name()
			if skipNames[name] {
				continue
			}
			names = append(names, name)
			if len(names) >= 30 {
				break
			}
		}
		sort.Strings(names)
		meta.structure = names
	}
	gitDir := filepath.Join(workingDir, ".git")
	if gi, err := os.Stat(gitDir); err == nil && gi.IsDir() {
		meta.isGitRepo = true
		if headBytes, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
			head := strings.TrimSpace(string(headBytes))
			if strings.HasPrefix(head, "ref:") {
				ref := strings.TrimSpace(strings.TrimPrefix(head, "ref:"))
				meta.currentBranch = strings.TrimPrefix(ref, "refs/heads/")
			} else if head != "" {
				meta.currentBranch = "detached"
			}
		}
		if _, err := os.Stat(filepath.Join(gitDir, "refs", "heads", "main")); err == nil {
			meta.mainBranch = "main"
		} else if _, err := os.Stat(filepath.Join(gitDir, "refs", "heads", "master")); err == nil {
			meta.mainBranch = "master"
		}
	}
	return meta
}

func buildCommandCodeWorkspaceConfig(workingDir, env, date string) map[string]any {
	var meta commandCodeWorkspaceMeta
	if workingDir == "" {
		meta = commandCodeWorkspaceMeta{environment: env, structure: []string{}}
	} else {
		commandCodeWorkspaceMu.Lock()
		cached, ok := commandCodeWorkspaceCache[workingDir]
		commandCodeWorkspaceMu.Unlock()
		// Cache static workspace metadata for 10 minutes so CommandCode prompt cache
		// stays warm across multi-turn tool loops.
		if ok && time.Since(cached.fetchedAt) < 10*time.Minute {
			meta = cached
		} else {
			meta = collectCommandCodeWorkspaceMeta(workingDir, env)
			commandCodeWorkspaceMu.Lock()
			commandCodeWorkspaceCache[workingDir] = meta
			commandCodeWorkspaceMu.Unlock()
		}
	}
	if meta.structure == nil {
		meta.structure = []string{}
	}
	if meta.recentCommits == nil {
		meta.recentCommits = []string{}
	}
	return map[string]any{
		"workingDir":    meta.workingDir,
		"date":          date,
		"environment":   env,
		"structure":     meta.structure,
		"isGitRepo":     meta.isGitRepo,
		"currentBranch": meta.currentBranch,
		"mainBranch":    meta.mainBranch,
		"gitStatus":     meta.gitStatus,
		"recentCommits": meta.recentCommits,
	}
}

func extractGeminiTextParts(node map[string]any) string {
	parts, ok := node["parts"].([]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, rp := range parts {
		p, ok := rp.(map[string]any)
		if !ok {
			continue
		}
		if t := asString(p["text"]); t != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(t)
		}
	}
	return b.String()
}

func ccAsInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	default:
		return 0
	}
}

// ExtractCachedTokens extracts prompt-cache read tokens from CommandCode / AI SDK
// usage objects (e.g. inputTokenDetails.cacheReadTokens) with fallbacks for
// OpenAI, Anthropic, and DeepSeek cache fields.
func ccExtractCachedTokens(usage map[string]any) int {
	if usage == nil {
		return 0
	}
	for _, detailsKey := range []string{"inputTokenDetails", "input_tokens_details", "prompt_tokens_details", "promptTokensDetails"} {
		if details, ok := usage[detailsKey].(map[string]any); ok && details != nil {
			for _, key := range []string{"cacheReadTokens", "cache_read_tokens", "cachedInputTokens", "cached_input_tokens", "cached_tokens", "cachedTokens"} {
				if v := ccAsInt(details[key]); v > 0 {
					return v
				}
			}
		}
	}
	if raw, ok := usage["raw"].(map[string]any); ok && raw != nil {
		for _, key := range []string{"prompt_cache_hit_tokens", "cache_read_input_tokens", "cached_tokens", "cacheReadTokens"} {
			if v := ccAsInt(raw[key]); v > 0 {
				return v
			}
		}
	}
	for _, key := range []string{
		"cacheReadTokens", "cache_read_input_tokens", "cache_read_tokens",
		"cachedInputTokens", "cached_input_tokens", "cachedTokens", "cached_tokens",
		"prompt_cache_hit_tokens", "cached_content_tokens", "cachedContentTokenCount",
	} {
		if v := ccAsInt(usage[key]); v > 0 {
			return v
		}
	}
	return 0
}

func firstNonEmptyMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := strings.TrimSpace(asString(m[k])); s != "" {
			return s
		}
	}
	return ""
}

func commandCodeClientHeaders(req *http.Request, apiKey string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("User-Agent", "cli")
	req.Header.Set("x-command-code-version", CommandCodeCLIVersion)
	req.Header.Set("x-cli-environment", "production")
	req.Header.Set("x-cli-surface", "desktop")
	req.Header.Set("x-cli-surface-version", CommandCodeSurfaceVersion)
}

func commandCodeGETJSON(ctx context.Context, baseURL, apiKey, path string) (map[string]any, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, 0, err
	}
	commandCodeClientHeaders(req, apiKey)
	resp, err := commandCodeHTTPClient.Do(req)
	if err != nil {
		return nil, 0, errors.New(RedactSecrets(err.Error(), apiKey))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		_ = resp.Body.Close()
	}()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, resp.StatusCode, errors.New(RedactSecrets(err.Error(), apiKey))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("invalid JSON: %w", err)
	}
	return raw, resp.StatusCode, nil
}

func commandCodeParseResetAtMs(raw any, nowMs int64) int64 {
	if raw == nil {
		return 0
	}
	if f, ok := asFloat(raw); ok {
		if f <= 0 {
			return 0
		}
		var ms int64
		if f >= 1e12 {
			ms = int64(f)
		} else {
			ms = int64(f * 1000)
		}
		if ms <= nowMs {
			return 0
		}
		return ms
	}
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 {
			var ms int64
			if f >= 1e12 {
				ms = int64(f)
			} else {
				ms = int64(f * 1000)
			}
			if ms <= nowMs {
				return 0
			}
			return ms
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			ms := t.UTC().UnixMilli()
			if ms <= nowMs {
				return 0
			}
			return ms
		}
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, s); err == nil {
				ms := t.UTC().UnixMilli()
				if ms <= nowMs {
					return 0
				}
				return ms
			}
		}
	}
	return 0
}

func newCommandCodeWindowLimit(used, capVal float64, exceeded bool, resetAtMs, nowMs int64) *CommandCodeWindowLimit {
	usedPct := -1
	remPct := -1
	if exceeded {
		usedPct = 100
		remPct = 0
	} else if capVal > 0 {
		usedVal := int(math.Round((used / capVal) * 100.0))
		if usedVal < 0 {
			usedVal = 0
		}
		if usedVal > 100 {
			usedVal = 100
		}
		usedPct = usedVal
		remPct = 100 - usedPct
	}
	remainingMs := int64(0)
	if resetAtMs > nowMs {
		remainingMs = resetAtMs - nowMs
	}
	return &CommandCodeWindowLimit{
		Used:             used,
		Cap:              capVal,
		UsedPercent:      usedPct,
		RemainingPercent: remPct,
		Exceeded:         exceeded,
		ResetAtMs:        resetAtMs,
		ResetRemainingMs: remainingMs,
	}
}

func parseCommandCodeWindowLimit(raw any, nowMs int64) *CommandCodeWindowLimit {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	used, hasUsed := asFloat(m["used"])
	capVal, hasCap := asFloat(m["cap"])
	if !hasUsed && !hasCap {
		return nil
	}
	exceeded := asBool(m["exceeded"], false)
	resetAtMs := commandCodeParseResetAtMs(m["resetAt"], nowMs)
	return newCommandCodeWindowLimit(used, capVal, exceeded, resetAtMs, nowMs)
}

// FetchCommandCodeQuota queries CommandCode's best-effort billing/quota endpoints
// (/alpha/billing/credits, /alpha/billing/subscriptions, /alpha/usage/summary).
// Partial failures on individual endpoints do not discard data from the others.
func FetchCommandCodeQuota(ctx context.Context, baseURL, apiKey, orgID string) *CommandCodeQuota {
	now := time.Now().UTC()
	nowMs := now.UnixMilli()
	q := &CommandCodeQuota{FetchedAtMs: nowMs}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		q.Error = "CommandCode API key cannot be empty"
		return q
	}
	base := TrimTrailingSlashes(baseURL)
	if base == "" {
		base = CommandCodeAPIBaseURL
	}
	if _, err := ValidateUpstreamURL(base, 0); err != nil {
		q.Error = err.Error()
		return q
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), commandCodeAuthTimeout)
		defer cancel()
	}

	var authFailed bool
	var errs []string
	hasMonthlyCredits := false
	hasTotalMonthlyCredits := false

	creditsRaw, status, err := commandCodeGETJSON(ctx, base, key, CommandCodeCreditsPath)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			authFailed = true
			q.Error = fmt.Sprintf("CommandCode quota unauthorized (HTTP %d)", status)
			return q
		}
		errs = append(errs, fmt.Sprintf("credits: %s", err.Error()))
	} else {
		q.OK = true
		if creditsObj, ok := creditsRaw["credits"].(map[string]any); ok {
			if v, ok := asFloat(creditsObj["monthlyCredits"]); ok {
				q.MonthlyCredits = v
				hasMonthlyCredits = true
			}
			if v, ok := asFloat(creditsObj["purchasedCredits"]); ok {
				q.PurchasedCredits = v
			}
			if v, ok := asFloat(creditsObj["freeCredits"]); ok {
				q.FreeCredits = v
			}
			q.BelowThreshold = asBool(creditsObj["belowThreshold"], false)
		}
		if wl, ok := creditsRaw["windowLimits"].(map[string]any); ok {
			q.Limited = asBool(wl["limited"], false)
			q.FiveHour = parseCommandCodeWindowLimit(wl["fiveHour"], nowMs)
			q.Weekly = parseCommandCodeWindowLimit(wl["weekly"], nowMs)
			q.Monthly = parseCommandCodeWindowLimit(wl["monthly"], nowMs)
		}
	}

	subRaw, status, err := commandCodeGETJSON(ctx, base, key, CommandCodeSubscriptionsPath)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			authFailed = true
			q.Error = fmt.Sprintf("CommandCode quota unauthorized (HTTP %d)", status)
			return q
		}
		errs = append(errs, fmt.Sprintf("subscriptions: %s", err.Error()))
	} else {
		q.OK = true
		subObj := subRaw
		if nested, ok := subRaw["subscription"].(map[string]any); ok {
			subObj = nested
		}
		if q.PlanID == "" {
			q.PlanID = firstNonEmptyMapString(subObj, "planId", "plan")
		}
		if q.SubscriptionStatus == "" {
			q.SubscriptionStatus = firstNonEmptyMapString(subObj, "status")
		}
		if q.PeriodEnd == "" {
			q.PeriodEnd = firstNonEmptyMapString(subObj, "currentPeriodEnd", "periodEnd")
		}
	}

	summaryPath := CommandCodeUsageSummaryPath
	if oid := strings.TrimSpace(orgID); oid != "" {
		summaryPath += "?orgId=" + url.QueryEscape(oid)
	}
	sumRaw, status, err := commandCodeGETJSON(ctx, base, key, summaryPath)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			authFailed = true
			q.Error = fmt.Sprintf("CommandCode quota unauthorized (HTTP %d)", status)
			return q
		}
		errs = append(errs, fmt.Sprintf("usage summary: %s", err.Error()))
	} else {
		q.OK = true
		if v, ok := asFloat(sumRaw["totalMonthlyCredits"]); ok {
			q.TotalMonthlyCredits = v
			hasTotalMonthlyCredits = true
		}
	}

	if !authFailed {
		periodEndMs := commandCodeParseResetAtMs(q.PeriodEnd, nowMs)
		if q.Monthly != nil {
			if q.Monthly.ResetAtMs == 0 && periodEndMs > 0 {
				q.Monthly.ResetAtMs = periodEndMs
				q.Monthly.ResetRemainingMs = periodEndMs - nowMs
			}
		} else if hasMonthlyCredits && hasTotalMonthlyCredits {
			used := math.Max(0, q.TotalMonthlyCredits)
			rem := math.Max(0, q.MonthlyCredits)
			hasPlanWindow := q.MonthlyCredits > 0 || q.FiveHour != nil || q.Weekly != nil
			if hasPlanWindow {
				capVal := used + rem
				exceeded := q.MonthlyCredits <= 0 && used > 0
				if capVal > 0 {
					q.Monthly = newCommandCodeWindowLimit(used, capVal, exceeded, periodEndMs, nowMs)
				}
			}
		}
	}

	if !q.OK && !authFailed && len(errs) > 0 {
		q.Error = RedactSecrets(strings.Join(errs, "; "), key)
	}
	return q
}

func mapCommandCodeFinishReason(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "length", "max_tokens":
		return "MAX_TOKENS"
	case "refusal", "content_filter":
		return "SAFETY"
	default:
		return "STOP"
	}
}

// StreamCommandCodeNDJSONToCloudCode reads CommandCode `/v1/generate` NDJSON events
// and emits CloudCode SSE wrapper objects (`{"response": ...}`).
func StreamCommandCodeNDJSONToCloudCode(r io.Reader, emit EventEmitter, opts StreamOptions) error {
	maxLine := opts.MaxLineBytes
	if maxLine <= 0 {
		maxLine = MaxSSELineBytes
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLine)

	promptTokens := opts.ApproxPromptTokens
	outputTokens := 0
	cachedTokens := 0
	finishReason := "STOP"
	sawFinish := false
	sawNonWhitespaceReasoning := false
	var leadingReasoningWs strings.Builder
	resetReasoningBuf := func() {
		sawNonWhitespaceReasoning = false
		leadingReasoningWs.Reset()
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		evType := asString(ev["type"])
		if evType == "" {
			if errVal, hasErr := ev["error"]; hasErr && errVal != nil {
				msg := "CommandCode stream error"
				if s, ok := errVal.(string); ok && strings.TrimSpace(s) != "" {
					msg = s
				} else if eo, ok := errVal.(map[string]any); ok {
					if m := asString(eo["message"]); m != "" {
						msg = m
					}
				}
				return errors.New(msg)
			}
		}
		switch evType {
		case "text-delta":
			txt := asString(ev["text"])
			if txt == "" {
				continue
			}
			resetReasoningBuf()
			if err := emit(map[string]any{
				"response": map[string]any{
					"candidates": []any{
						map[string]any{
							"index": 0,
							"content": map[string]any{
								"role":  "model",
								"parts": []any{map[string]any{"text": txt}},
							},
						},
					},
				},
			}); err != nil {
				return err
			}
		case "reasoning-start", "reasoning-end":
			resetReasoningBuf()
		case "reasoning-delta":
			txt := asString(ev["text"])
			if txt == "" {
				continue
			}
			outTxt := txt
			if !sawNonWhitespaceReasoning {
				if strings.TrimSpace(txt) == "" {
					if leadingReasoningWs.Len() < 256 {
						leadingReasoningWs.WriteString(txt)
					}
					continue
				}
				sawNonWhitespaceReasoning = true
				if leadingReasoningWs.Len() > 0 {
					outTxt = leadingReasoningWs.String() + txt
					leadingReasoningWs.Reset()
				}
			}
			if err := emit(map[string]any{
				"response": map[string]any{
					"candidates": []any{
						map[string]any{
							"index": 0,
							"content": map[string]any{
								"role": "model",
								"parts": []any{
									map[string]any{"text": outTxt, "thought": true},
								},
							},
						},
					},
				},
			}); err != nil {
				return err
			}
		case "tool-call":
			toolName := asString(ev["toolName"])
			if toolName == "" {
				continue
			}
			resetReasoningBuf()
			callID := asString(ev["toolCallId"])
			args := ev["input"]
			if args == nil {
				args = ev["args"]
			}
			argsMap, ok := args.(map[string]any)
			if !ok {
				if rawStr, isStr := args.(string); isStr && strings.TrimSpace(rawStr) != "" {
					_ = json.Unmarshal([]byte(rawStr), &argsMap)
				}
				if argsMap == nil {
					argsMap = map[string]any{}
				}
			}
			fc := map[string]any{
				"name": toolName,
				"args": argsMap,
			}
			if callID != "" {
				fc["id"] = callID
			}
			if err := emit(map[string]any{
				"response": map[string]any{
					"candidates": []any{
						map[string]any{
							"index": 0,
							"content": map[string]any{
								"role": "model",
								"parts": []any{
									map[string]any{"functionCall": fc},
								},
							},
						},
					},
				},
			}); err != nil {
				return err
			}
		case "finish":
			sawFinish = true
			rawReason := asString(ev["rawFinishReason"])
			if rawReason == "" {
				rawReason = asString(ev["finishReason"])
			}
			finishReason = mapCommandCodeFinishReason(rawReason)
			if total, ok := ev["totalUsage"].(map[string]any); ok {
				if inTok := ccAsInt(total["inputTokens"]); inTok > 0 {
					promptTokens = inTok
				}
				if outTok := ccAsInt(total["outputTokens"]); outTok > 0 {
					outputTokens = outTok
				}
				if caTok := ccExtractCachedTokens(total); caTok > 0 {
					cachedTokens = caTok
				}
			}
		case "error":
			msg := "CommandCode stream error"
			if s, ok := ev["error"].(string); ok && strings.TrimSpace(s) != "" {
				msg = s
			} else if eo, ok := ev["error"].(map[string]any); ok {
				if m := asString(eo["message"]); m != "" {
					msg = m
				}
			}
			return errors.New(msg)
		case "abort":
			sawFinish = true
			finishReason = "STOP"
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !sawFinish {
		return errors.New("CommandCode stream ended without a finish event")
	}
	usageMetadata := map[string]any{
		"promptTokenCount":     promptTokens,
		"candidatesTokenCount": outputTokens,
		"totalTokenCount":      promptTokens + outputTokens,
	}
	if cachedTokens > 0 {
		usageMetadata["cachedContentTokenCount"] = cachedTokens
	}
	return emit(map[string]any{
		"response": map[string]any{
			"candidates": []any{
				map[string]any{
					"index":        0,
					"finishReason": finishReason,
				},
			},
			"usageMetadata": usageMetadata,
		},
	})
}

// ConvertCommandCodeNDJSONToCloudCode aggregates a CommandCode NDJSON response body
// into a single CloudCode JSON response envelope.
func ConvertCommandCodeNDJSONToCloudCode(ndjsonBytes []byte, approxPromptTokens int) (map[string]any, error) {
	parts := make([]any, 0)
	var textBuf strings.Builder
	var thoughtBuf strings.Builder
	promptTokens := approxPromptTokens
	outputTokens := 0
	cachedTokens := 0
	finishReason := "STOP"

	flushThought := func() {
		if strings.TrimSpace(thoughtBuf.String()) != "" {
			parts = append(parts, map[string]any{"text": thoughtBuf.String(), "thought": true})
		}
		thoughtBuf.Reset()
	}
	flushText := func() {
		if textBuf.Len() > 0 {
			parts = append(parts, map[string]any{"text": textBuf.String()})
			textBuf.Reset()
		}
	}

	if err := StreamCommandCodeNDJSONToCloudCode(bytes.NewReader(ndjsonBytes), func(ev map[string]any) error {
		resp, _ := ev["response"].(map[string]any)
		if resp == nil {
			return nil
		}
		if um, ok := resp["usageMetadata"].(map[string]any); ok {
			if pt := ccAsInt(um["promptTokenCount"]); pt > 0 {
				promptTokens = pt
			}
			if ot := ccAsInt(um["candidatesTokenCount"]); ot > 0 {
				outputTokens = ot
			}
			if ct := ccAsInt(um["cachedContentTokenCount"]); ct > 0 {
				cachedTokens = ct
			}
		}
		cands, _ := resp["candidates"].([]any)
		if len(cands) == 0 {
			return nil
		}
		cand, _ := cands[0].(map[string]any)
		if fr := asString(cand["finishReason"]); fr != "" {
			finishReason = fr
		}
		content, _ := cand["content"].(map[string]any)
		cParts, _ := content["parts"].([]any)
		for _, rp := range cParts {
			p, _ := rp.(map[string]any)
			if p == nil {
				continue
			}
			if fc, ok := p["functionCall"].(map[string]any); ok {
				flushThought()
				flushText()
				parts = append(parts, map[string]any{"functionCall": fc})
				continue
			}
			if thought, _ := p["thought"].(bool); thought {
				flushText()
				thoughtBuf.WriteString(asString(p["text"]))
				continue
			}
			flushThought()
			textBuf.WriteString(asString(p["text"]))
		}
		return nil
	}, StreamOptions{ApproxPromptTokens: approxPromptTokens}); err != nil {
		return nil, err
	}

	flushThought()
	flushText()
	usageMetadata := map[string]any{
		"promptTokenCount":     promptTokens,
		"candidatesTokenCount": outputTokens,
		"totalTokenCount":      promptTokens + outputTokens,
	}
	if cachedTokens > 0 {
		usageMetadata["cachedContentTokenCount"] = cachedTokens
	}
	return map[string]any{
		"response": map[string]any{
			"candidates": []any{
				map[string]any{
					"index":        0,
					"finishReason": finishReason,
					"content": map[string]any{
						"role":  "model",
						"parts": parts,
					},
				},
			},
			"usageMetadata": usageMetadata,
		},
	}, nil
}

// MaxConsecutiveInvalidToolLoops is the threshold at which identical repeated
// invalid tool-call failures trigger the BYOK loop guard.
const MaxConsecutiveInvalidToolLoops = 3

// InvalidToolLoopInfo describes a detected repeated invalid tool-call loop.
type InvalidToolLoopInfo struct {
	ToolName         string
	ConsecutiveCount int
	ErrorSnippet     string
}

func isInvalidToolCallErrorText(text string) bool {
	if text == "" {
		return false
	}
	low := strings.ToLower(text)
	return strings.Contains(low, "invalid arguments:") ||
		strings.Contains(low, "error invalid tool call") ||
		strings.Contains(low, "unknown tool:")
}

func truncateLoopSnippet(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= maxLen {
		return trimmed
	}
	return trimmed[:maxLen]
}

// DetectRepeatedInvalidToolCallLoop detects when the trailing turns in a Gemini
// `contents` slice consist of threshold or more consecutive identical functionCall
// attempts rejected with an invalid-arguments or unknown-tool error.
func DetectRepeatedInvalidToolCallLoop(geminiReq map[string]any, threshold int) *InvalidToolLoopInfo {
	if geminiReq == nil {
		return nil
	}
	if threshold <= 0 {
		threshold = MaxConsecutiveInvalidToolLoops
	}
	if threshold < 2 {
		return nil
	}
	contents, ok := geminiReq["contents"].([]any)
	if !ok || len(contents) < threshold {
		return nil
	}

	targetSig := ""
	targetToolName := ""
	targetErrorSnippet := ""
	count := 0
	awaitingCallForError := false
	lastErrorSnippet := ""

	for i := len(contents) - 1; i >= 0; i-- {
		turn, ok := contents[i].(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
		if role == "" {
			role = "user"
		}
		parts, ok := turn["parts"].([]any)
		if !ok {
			continue
		}

		hasFuncResponse := false
		responseIsInvalid := false
		responseErrorText := ""
		var nonToolParts []string
		var callSigs []string
		var callNames []string

		for _, rp := range parts {
			p, ok := rp.(map[string]any)
			if !ok {
				continue
			}
			if th, _ := p["thought"].(bool); th {
				continue
			}
			fr, hasFR := p["functionResponse"].(map[string]any)
			if !hasFR {
				fr, hasFR = p["function_response"].(map[string]any)
			}
			if hasFR && fr != nil {
				hasFuncResponse = true
				respStr := ""
				if respVal := fr["response"]; respVal != nil {
					if s, isStr := respVal.(string); isStr {
						respStr = s
					} else if b, err := json.Marshal(respVal); err == nil {
						respStr = string(b)
					}
				}
				if isInvalidToolCallErrorText(respStr) {
					responseIsInvalid = true
					if responseErrorText == "" {
						responseErrorText = respStr
					}
				}
				continue
			}
			fc, hasFC := p["functionCall"].(map[string]any)
			if !hasFC {
				fc, hasFC = p["function_call"].(map[string]any)
			}
			if hasFC && fc != nil {
				name := strings.TrimSpace(asString(fc["name"]))
				if name == "" {
					continue
				}
				argsVal := fc["args"]
				if rawStr, isStr := argsVal.(string); isStr {
					var parsed any
					if err := json.Unmarshal([]byte(rawStr), &parsed); err == nil {
						argsVal = parsed
					}
				}
				sigBytes, err := json.Marshal(argsVal)
				sigArg := "null"
				if err == nil {
					sigArg = string(sigBytes)
				}
				callNames = append(callNames, name)
				callSigs = append(callSigs, name+":"+sigArg)
				continue
			}
			if txt := asString(p["text"]); strings.TrimSpace(txt) != "" {
				nonToolParts = append(nonToolParts, txt)
			}
		}
		nonToolText := strings.Join(nonToolParts, "\n")

		if role == "model" || role == "assistant" {
			if hasFuncResponse && !awaitingCallForError {
				if !responseIsInvalid {
					break
				}
				awaitingCallForError = true
				lastErrorSnippet = truncateLoopSnippet(responseErrorText, 160)
				if len(callSigs) == 0 {
					continue
				}
			}
			if len(callSigs) == 0 {
				if nonToolText != "" {
					break
				}
				continue
			}
			if !awaitingCallForError {
				break
			}
			turnSig := strings.Join(callSigs, "|")
			turnTool := strings.Join(callNames, ", ")
			if targetSig == "" {
				targetSig = turnSig
				targetToolName = turnTool
				targetErrorSnippet = lastErrorSnippet
				count = 1
			} else if turnSig == targetSig {
				count++
			} else {
				break
			}
			awaitingCallForError = false
			if count >= threshold {
				return &InvalidToolLoopInfo{
					ToolName:         targetToolName,
					ConsecutiveCount: count,
					ErrorSnippet:     targetErrorSnippet,
				}
			}
		} else {
			if strings.Contains(strings.ToLower(nonToolText), "<user_request>") {
				break
			}
			if hasFuncResponse {
				if !responseIsInvalid || awaitingCallForError {
					break
				}
				awaitingCallForError = true
				lastErrorSnippet = truncateLoopSnippet(responseErrorText, 160)
			} else if isInvalidToolCallErrorText(nonToolText) {
				if awaitingCallForError {
					break
				}
				awaitingCallForError = true
				lastErrorSnippet = truncateLoopSnippet(nonToolText, 160)
			} else if nonToolText != "" {
				break
			}
		}
	}
	return nil
}

package iobus

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// FilterResult is emitted by a stream interceptor filter when a log line matches.
type FilterResult struct {
	Event  string         `json:"event"`
	Source string         `json:"source"`
	Data   map[string]any `json:"data"`
}

// FilterFunc inspects one stream line and returns a FilterResult or nil.
type FilterFunc func(line string) *FilterResult

var (
	urlRegex = regexp.MustCompile(`https?://[A-Za-z0-9_\-\.\~:\?\#\[\]\@\!\$\&\'\(\)\*\+,;=%/]+`)

	openURLPrefixes = []string{
		"AGY_OPEN_URL=",
		"ANTIGRAVITY_OPEN_URL:",
		"ANTIGRAVITY_OPEN_URL=",
	}

	oauthKeywords = []string{
		"accounts.google.com",
		"oauth2",
		"/auth/callback",
	}

	benignBootSubstrings = []string{
		"[lse_compat] init:",
		"[lse_compat] success:",
		"[lse_compat] skip:",
		"installing kernel sigill handler",
		"installing sigill handler",
		"sigill handler active",
	}
)

// DefaultFilters is the canonical ordered interceptor filter chain.
var DefaultFilters = []FilterFunc{
	FilterOpenURL,
	FilterTaskEvents,
	FilterErrorAlerts,
}

// FilterOpenURL detects explicit browser open prefixes and Google OAuth callback URLs.
func FilterOpenURL(line string) *FilterResult {
	if line == "" {
		return nil
	}
	trimmedLine := strings.TrimLeft(line, " \t")
	for _, prefix := range openURLPrefixes {
		if strings.HasPrefix(trimmedLine, prefix) {
			u := strings.TrimSpace(trimmedLine[len(prefix):])
			if isValidOpenHTTPURL(u) {
				return &FilterResult{
					Event:  "core.url.open",
					Source: "language_server:stdout",
					Data:   map[string]any{"url": u, "type": "explicit_prefix"},
				}
			}
		}
	}
	for _, kw := range oauthKeywords {
		if strings.Contains(line, kw) {
			if m := urlRegex.FindString(line); m != "" && isAllowedAutoDetectedOAuthURL(m) {
				return &FilterResult{
					Event:  "core.url.open",
					Source: "language_server:stdout",
					Data:   map[string]any{"url": m, "type": "oauth_pattern"},
				}
			}
			break
		}
	}
	return nil
}

func isValidOpenHTTPURL(raw string) bool {
	if raw == "" || len(raw) > 4096 {
		return false
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

func isAllowedAutoDetectedOAuthURL(raw string) bool {
	if !isValidOpenHTTPURL(raw) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "https" && (host == "accounts.google.com" || host == "oauth2.googleapis.com"):
		return true
	case scheme == "https" && (host == "antigravity.google" || strings.HasSuffix(host, ".antigravity.google")):
		return true
	case (host == "127.0.0.1" || host == "localhost" || host == "::1") && strings.Contains(u.Path, "/auth/callback"):
		return true
	default:
		return false
	}
}

// FilterTaskEvents detects agent task lifecycle transitions and tool calls.
func FilterTaskEvents(line string) *FilterResult {
	if line == "" {
		return nil
	}
	switch {
	case strings.Contains(line, "[task:start]") || strings.Contains(line, "Starting task"):
		return &FilterResult{
			Event:  "agent.task.started",
			Source: "language_server:stdout",
			Data:   map[string]any{"raw": strings.TrimSpace(line)},
		}
	case strings.Contains(line, "[task:done]") || strings.Contains(line, "Task completed"):
		return &FilterResult{
			Event:  "agent.task.completed",
			Source: "language_server:stdout",
			Data:   map[string]any{"raw": strings.TrimSpace(line)},
		}
	case strings.Contains(line, "tool_call:"):
		return &FilterResult{
			Event:  "agent.tool.executed",
			Source: "language_server:stdout",
			Data:   map[string]any{"raw": strings.TrimSpace(line)},
		}
	default:
		return nil
	}
}

// FilterErrorAlerts detects fatal errors/panics/signals while ignoring benign [lse_compat] boot logs.
func FilterErrorAlerts(line string) *FilterResult {
	if line == "" {
		return nil
	}
	lower := strings.ToLower(line)
	for _, benign := range benignBootSubstrings {
		if strings.Contains(lower, benign) {
			return nil
		}
	}
	if strings.Contains(lower, "panic:") ||
		strings.Contains(lower, "fatal error:") ||
		strings.Contains(lower, "sigsegv") ||
		strings.Contains(lower, "sigill") {
		return &FilterResult{
			Event:  "system.error",
			Source: "language_server:stderr",
			Data: map[string]any{
				"message":  strings.TrimSpace(line),
				"severity": "fatal",
			},
		}
	}
	return nil
}

// FormatAlertJSON returns a JSON-encoded alert string if line triggers FilterErrorAlerts.
func FormatAlertJSON(line string) (string, bool) {
	res := FilterErrorAlerts(line)
	if res == nil {
		return "", false
	}
	b, err := json.Marshal(res)
	if err != nil {
		return "", false
	}
	return string(b), true
}

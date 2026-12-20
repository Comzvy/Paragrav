package core

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	openURLPrefixes = []string{
		"ANTIGRAVITY_OPEN_URL:",
		"ANTIGRAVITY_OPEN_URL=",
		"AGY_OPEN_URL=",
	}
	openURLPattern = regexp.MustCompile(`https?://[\w\-.~:?#\[\]@!$&'()*+,;=%/]+`)
)

// OpenURLWatcher inspects language_server stdout/stderr lines for explicit
// `ANTIGRAVITY_OPEN_URL: <url>` markers (and OAuth fallback URLs) and dispatches
// safe external URLs to the host browser callback with short deduplication.
type OpenURLWatcher struct {
	mu                 sync.Mutex
	openFn             func(rawURL string) error
	pendingAddFn       func() bool
	lastDispatchedURL  string
	lastDispatchedTime time.Time
	dedupeWindow       time.Duration
	recentDispatches   []time.Time
}

// NewOpenURLWatcher creates a watcher invoking openFn whenever an external URL
// is emitted by the core process.
func NewOpenURLWatcher(openFn func(rawURL string) error) *OpenURLWatcher {
	return &OpenURLWatcher{
		openFn:       openFn,
		dedupeWindow: 1500 * time.Millisecond,
	}
}

// SetPendingAddChecker configures a predicate indicating whether an "+ Add Account"
// Google OAuth flow is active so `prompt=select_account` is injected into Google
// OAuth URLs.
func (w *OpenURLWatcher) SetPendingAddChecker(fn func() bool) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.pendingAddFn = fn
	w.mu.Unlock()
}

// HandleLine scans a single log line from language_server and invokes openFn
// asynchronously if an allowed URL is detected. Returns the dispatched URL (if any).
func (w *OpenURLWatcher) HandleLine(line string) string {
	if w == nil || line == "" {
		return ""
	}
	trimmedLine := strings.TrimLeft(line, " \t")
	for _, prefix := range openURLPrefixes {
		if strings.HasPrefix(trimmedLine, prefix) {
			candidate := strings.TrimSpace(trimmedLine[len(prefix):])
			// Strip trailing punctuation/quotes if wrapped in a log line.
			candidate = strings.TrimRight(candidate, `"'`)
			if space := strings.IndexAny(candidate, " \t\r\n"); space >= 0 {
				candidate = candidate[:space]
			}
			if dispatched, ok := w.dispatchIfValid(candidate); ok {
				return dispatched
			}
			return ""
		}
	}

	if strings.Contains(line, "accounts.google.com") ||
		strings.Contains(line, "antigravity.google") ||
		(strings.Contains(line, "/auth/callback") && strings.Contains(line, "http")) {
		for _, candidate := range openURLPattern.FindAllString(line, -1) {
			if isInternalGoogleEndpoint(candidate) {
				continue
			}
			if isAllowedAutoDetectedAuthURL(candidate) {
				if dispatched, ok := w.dispatchIfValid(candidate); ok {
					return dispatched
				}
			}
		}
	}
	return ""
}

func isAllowedAutoDetectedAuthURL(rawURL string) bool {
	if IsGoogleOAuthURL(rawURL) {
		return true
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	return (host == "127.0.0.1" || host == "localhost" || host == "::1") &&
		strings.Contains(parsed.Path, "/auth/callback")
}

func (w *OpenURLWatcher) dispatchIfValid(rawURL string) (string, bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" || len(u) > 4096 {
		return "", false
	}
	for _, r := range u {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	lower := strings.ToLower(u)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return "", false
	}
	if isInternalGoogleEndpoint(u) {
		return "", false
	}

	w.mu.Lock()
	pendingFn := w.pendingAddFn
	w.mu.Unlock()

	if pendingFn != nil && pendingFn() {
		u = EnsureSelectAccountPrompt(u)
	}

	now := time.Now()
	w.mu.Lock()
	if u == w.lastDispatchedURL && now.Sub(w.lastDispatchedTime) < w.dedupeWindow {
		w.mu.Unlock()
		return "", false
	}
	cutoff := now.Add(-10 * time.Second)
	kept := w.recentDispatches[:0]
	for _, ts := range w.recentDispatches {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= 3 {
		w.recentDispatches = kept
		w.mu.Unlock()
		return "", false
	}
	w.recentDispatches = append(kept, now)
	w.lastDispatchedURL = u
	w.lastDispatchedTime = now
	fn := w.openFn
	w.mu.Unlock()

	if fn != nil {
		go func(target string) {
			_ = fn(target)
		}(u)
	}
	return u, true
}

// IsGoogleOAuthURL reports whether rawURL is a legitimate Google / Antigravity /
// Paragrav OAuth authorization initiation URL that must open in the system browser
// (matching AuthUrlMatcher.kt).
func IsGoogleOAuthURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return false
	}
	if host == "accounts.google.com" ||
		strings.HasSuffix(host, ".accounts.google.com") ||
		host == "accounts.googleusercontent.com" ||
		host == "oauth2.googleapis.com" {
		return true
	}
	p := strings.ToLower(parsed.Path)
	if (host == "google.com" || strings.HasSuffix(host, ".google.com")) && strings.Contains(p, "/o/oauth2") {
		return true
	}
	if (host == "antigravity.google" || strings.HasSuffix(host, ".antigravity.google") ||
		host == "paragrav.app" || strings.HasSuffix(host, ".paragrav.app")) &&
		strings.Contains(p, "/auth") {
		return true
	}
	return false
}

// isInternalGoogleEndpoint checks parsed Hostname + Path ONLY (never query
// parameters such as `scope=https://www.googleapis.com/auth/...`) so legitimate
// Google OAuth URLs are never dropped.
func isInternalGoogleEndpoint(rawURL string) bool {
	if IsGoogleOAuthURL(rawURL) {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	p := strings.ToLower(parsed.Path)
	if host == "daily-cloudcode-pa.googleapis.com" {
		return true
	}
	if host == "googleapis.com" || strings.HasSuffix(host, ".googleapis.com") {
		return strings.HasPrefix(p, "/oauth2/v2/userinfo") || strings.HasPrefix(p, "/auth")
	}
	return false
}

// EnsureSelectAccountPrompt guarantees Google OAuth URLs include
// `prompt=select_account` when adding a new account (matching
// GoogleAccountPool.ensureSelectAccountPrompt).
func EnsureSelectAccountPrompt(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "https://accounts.google.com/") &&
		!strings.HasPrefix(lower, "http://accounts.google.com/") &&
		!strings.Contains(lower, "accounts.google.com/o/oauth2") {
		return trimmed
	}
	if strings.Contains(lower, "select_account") {
		return trimmed
	}

	base := trimmed
	fragment := ""
	if hashIdx := strings.IndexByte(trimmed, '#'); hashIdx >= 0 {
		base = trimmed[:hashIdx]
		fragment = trimmed[hashIdx:]
	}

	qIdx := strings.IndexByte(base, '?')
	if qIdx < 0 {
		return base + "?prompt=select_account" + fragment
	}
	pathPart := base[:qIdx]
	query := base[qIdx+1:]
	if query == "" {
		return pathPart + "?prompt=select_account" + fragment
	}

	parts := strings.Split(query, "&")
	out := make([]string, 0, len(parts)+1)
	replacedPrompt := false
	for _, part := range parts {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "prompt=") {
			val := part[len("prompt="):]
			if val == "" {
				out = append(out, "prompt=select_account")
			} else {
				out = append(out, "prompt=select_account%20"+val)
			}
			replacedPrompt = true
		} else {
			out = append(out, part)
		}
	}
	if !replacedPrompt {
		out = append(out, "prompt=select_account")
	}
	return pathPart + "?" + strings.Join(out, "&") + fragment
}

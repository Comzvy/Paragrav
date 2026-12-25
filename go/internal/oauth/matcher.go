// Package oauth holds shared cross-platform OAuth constants and URL matching
// logic mirrored from Android's `com.paragrav.oauth.{OAuthConstants,AuthUrlMatcher}`.
package oauth

import (
	"net/url"
	"strings"
)

const (
	CallbackSchemeParagrav = "paragrav"
	// CallbackSchemeUpstream retains compatibility with upstream language_server callbacks.
	CallbackSchemeUpstream = "antigravity"

	CallbackHost       = "oauth-success"
	CallbackHostCompat = "auth-success"

	TokenDir                = ".gemini"
	TokenNameUnified        = "jetski-standalone-oauth-token-unified"
	TokenNameUnifiedSession = "jetski-standalone-oauth-token-unified-session"
	TokenName               = "jetski-standalone-oauth-token"
)

// IsSupportedCallbackScheme reports whether scheme is a recognized OAuth callback scheme.
func IsSupportedCallbackScheme(scheme string, extraSchemes ...string) bool {
	if scheme == "" {
		return false
	}
	if strings.EqualFold(scheme, CallbackSchemeParagrav) || strings.EqualFold(scheme, CallbackSchemeUpstream) {
		return true
	}
	for _, extra := range extraSchemes {
		if extra != "" && strings.EqualFold(scheme, extra) {
			return true
		}
	}
	return false
}

func parseURLParts(raw string) (scheme, host, path string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		base := trimmed
		if idx := strings.IndexByte(base, '#'); idx >= 0 {
			base = base[:idx]
		}
		if idx := strings.IndexByte(base, '?'); idx >= 0 {
			base = base[:idx]
		}
		u, err = url.Parse(base)
		if err != nil {
			return "", "", "", false
		}
	}
	return u.Scheme, u.Hostname(), u.Path, true
}

// IsCallbackURL reports whether rawURL is a valid OAuth callback deep link
// (`paragrav://oauth-success` or `antigravity://oauth-success`, plus legacy `auth-success`).
func IsCallbackURL(rawURL string, extraSchemes ...string) bool {
	scheme, host, path, ok := parseURLParts(rawURL)
	if !ok || !IsSupportedCallbackScheme(scheme, extraSchemes...) {
		return false
	}
	h := strings.ToLower(host)
	p := strings.ToLower(path)
	return h == CallbackHost ||
		h == CallbackHostCompat ||
		strings.Contains(p, CallbackHost) ||
		strings.Contains(p, CallbackHostCompat)
}

// IsAuthURL reports whether rawURL is an OAuth initiation endpoint that should
// be opened in the system browser instead of an embedded WebView.
func IsAuthURL(rawURL string) bool {
	scheme, rawHost, path, ok := parseURLParts(rawURL)
	if !ok {
		return false
	}
	if !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
		return false
	}
	if rawHost == "" {
		return false
	}
	host := strings.ToLower(rawHost)
	if host == "accounts.google.com" ||
		strings.HasSuffix(host, ".accounts.google.com") ||
		host == "accounts.googleusercontent.com" ||
		host == "oauth2.googleapis.com" {
		return true
	}
	// The OAuth authorize endpoint: google.com/o/oauth2[/v2]/auth.
	if (host == "google.com" || strings.HasSuffix(host, ".google.com")) && strings.Contains(path, "/o/oauth2") {
		return true
	}
	// Paragrav and upstream antigravity.google OAuth initiation entry points.
	if (host == "paragrav.app" || strings.HasSuffix(host, ".paragrav.app") ||
		host == "antigravity.google" || strings.HasSuffix(host, ".antigravity.google")) &&
		strings.Contains(path, "/auth") {
		return true
	}
	return false
}

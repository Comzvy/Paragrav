package workbench

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"paragrav-desktop/internal/config"
)

const (
	uiSessionCookieName = "paragrav_ui"
	uiBootQueryKey      = "boot"
	sidecarSecretQuery  = "ag_wb"
)

func (s *Server) initUISecret() error {
	if strings.TrimSpace(s.uiSecret) != "" {
		return nil
	}
	tok, err := config.GenerateHexToken(32)
	if err != nil {
		return err
	}
	s.uiSecret = tok
	return nil
}

// NativeStartURL is the URL the native WebView should open. It carries the
// per-boot UI secret so the first load can mint the HttpOnly session cookie.
// StartURL() itself stays secret-free for logs and desktop-runtime.json.
func (s *Server) NativeStartURL() string {
	return s.WithBootSecret(s.StartURL())
}

// WithBootSecret appends the native boot secret to a workbench URL.
func (s *Server) WithBootSecret(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set(uiBootQueryKey, s.uiSecret)
	u.RawQuery = q.Encode()
	return u.String()
}

// UISessionCookieValue is the HttpOnly workbench session secret. The LAN
// remote host attaches it when proxying already-paired clients.
func (s *Server) UISessionCookieValue() string {
	return s.uiSecret
}

func (s *Server) isAllowedWorkbenchHost(r *http.Request) bool {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return false
	}
	hostname, portStr, err := net.SplitHostPort(host)
	if err != nil {
		hostname = host
		portStr = ""
	}
	if !isLoopbackHost(hostname) {
		return false
	}
	expected := s.Port()
	if expected <= 0 {
		return true
	}
	if portStr == "" {
		return false
	}
	got, convErr := strconv.Atoi(portStr)
	return convErr == nil && got == expected
}

func (s *Server) hasUISession(r *http.Request) bool {
	if s.uiSecret == "" {
		return false
	}
	if boot := strings.TrimSpace(r.URL.Query().Get(uiBootQueryKey)); boot != "" &&
		config.ConstantTimeEqual(s.uiSecret, boot) {
		return true
	}
	c, err := r.Cookie(uiSessionCookieName)
	if err != nil || c == nil {
		return false
	}
	return config.ConstantTimeEqual(s.uiSecret, strings.TrimSpace(c.Value))
}

func (s *Server) setUISessionCookie(w http.ResponseWriter) {
	if s.uiSecret == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     uiSessionCookieName,
		Value:    s.uiSecret,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) requireUISession(w http.ResponseWriter, r *http.Request) bool {
	if !s.hasUISession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "Workbench session required",
		})
		return false
	}
	if boot := strings.TrimSpace(r.URL.Query().Get(uiBootQueryKey)); boot != "" &&
		config.ConstantTimeEqual(s.uiSecret, boot) {
		s.setUISessionCookie(w)
	}
	return true
}

func (s *Server) writeFrameProtection(w http.ResponseWriter) {
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
}

func appendQuerySecret(rawURL, secret string) string {
	if secret == "" || rawURL == "" {
		return rawURL
	}
	if strings.Contains(rawURL, sidecarSecretQuery+"=") {
		return rawURL
	}
	hash := ""
	if i := strings.IndexByte(rawURL, '#'); i >= 0 {
		hash = rawURL[i:]
		rawURL = rawURL[:i]
	}
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return rawURL + sep + sidecarSecretQuery + "=" + url.QueryEscape(secret) + hash
}

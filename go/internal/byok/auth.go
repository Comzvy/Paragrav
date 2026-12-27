package byok

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	// AuthTokenEnv is the environment variable that carries the per-start sidecar secret.
	// The secret must never be passed on argv or written to logs.
	AuthTokenEnv = "AGY_BYOK_TOKEN"

	// HeaderByokToken is the request header legitimate callers use to present the sidecar secret.
	HeaderByokToken = "X-Agy-Byok-Token"

	authTokenBytes = 32
)

// GenerateAuthToken returns a cryptographically random 256-bit hex sidecar secret.
func GenerateAuthToken() (string, error) {
	buf := make([]byte, authTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate BYOK auth token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// NormalizeAuthToken trims and validates a sidecar secret. Empty or short values are rejected.
func NormalizeAuthToken(raw string) string {
	tok := strings.TrimSpace(raw)
	if len(tok) < 32 {
		return ""
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return ""
		}
	}
	return strings.ToLower(tok)
}

// ResolveAuthToken prefers an explicit token, then AGY_BYOK_TOKEN, then a freshly generated secret.
func ResolveAuthToken(explicit string) (string, error) {
	if tok := NormalizeAuthToken(explicit); tok != "" {
		return tok, nil
	}
	if tok := NormalizeAuthToken(os.Getenv(AuthTokenEnv)); tok != "" {
		return tok, nil
	}
	return GenerateAuthToken()
}

// AuthTokenPathForConfig returns the 0600 token file stored next to the proxy config.
func AuthTokenPathForConfig(cfgPath string) string {
	cfgPath = strings.TrimSpace(cfgPath)
	if cfgPath == "" {
		cfgPath = GetDefaultConfigPath()
	}
	return filepath.Join(filepath.Dir(cfgPath), "proxy.token")
}

// WriteAuthTokenFile writes the sidecar secret with owner-only permissions.
func WriteAuthTokenFile(path, token string) error {
	tok := NormalizeAuthToken(token)
	if tok == "" {
		return fmt.Errorf("refusing to write empty BYOK auth token")
	}
	resolved, err := filepath.Abs(path)
	if err != nil {
		resolved = path
	}
	return writeAtomicSecretBytes(resolved, []byte(tok+"\n"), true)
}

// ReadAuthTokenFile loads a sidecar secret from a 0600 token file.
func ReadAuthTokenFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	tok := NormalizeAuthToken(string(data))
	if tok == "" {
		return "", fmt.Errorf("BYOK auth token file is empty or invalid")
	}
	return tok, nil
}

// DeriveByokPathToken derives the URL path segment used by clients that cannot set headers.
func DeriveByokPathToken(authToken string) string {
	trimmed := NormalizeAuthToken(authToken)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("byok:" + trimmed))
	return "k" + hex.EncodeToString(sum[:16])
}

// TokensEqual compares two secrets in constant time.
func TokensEqual(expected, provided string) bool {
	a := NormalizeAuthToken(expected)
	b := NormalizeAuthToken(provided)
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func pathTokensEqual(expected, provided string) bool {
	if expected == "" || provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

// PresentedByokToken extracts the sidecar secret from the dedicated header.
// Authorization is intentionally ignored so Google OAuth Bearer tokens still pass through.
func PresentedByokToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	return NormalizeAuthToken(r.Header.Get(HeaderByokToken))
}

// AuthorizeSidecarRequest reports whether r presents the sidecar secret via header or derived path token.
// On success it returns the request path with any path token stripped.
func AuthorizeSidecarRequest(r *http.Request, authToken string) (strippedPath string, ok bool) {
	if r == nil || r.URL == nil {
		return "", false
	}
	pathname := r.URL.Path
	if pathname == "" {
		pathname = "/"
	}
	expected := NormalizeAuthToken(authToken)
	if expected == "" {
		return pathname, false
	}
	headerOK := TokensEqual(expected, PresentedByokToken(r))
	pathTok := DeriveByokPathToken(expected)
	stripped := pathname
	pathOK := false
	if pathTok != "" {
		if next, matched := stripPrefixedPathToken(pathname, "/health", pathTok); matched {
			stripped = next
			pathOK = true
		} else if next, matched := stripPrefixedPathToken(pathname, "/cloudcode", pathTok); matched {
			stripped = next
			pathOK = true
		}
	}
	if headerOK || pathOK {
		return stripped, true
	}
	return pathname, false
}

func stripPrefixedPathToken(pathname, prefix, expectedPathToken string) (string, bool) {
	if pathname == prefix {
		return pathname, false
	}
	need := prefix + "/"
	if !strings.HasPrefix(pathname, need) {
		return pathname, false
	}
	rest := pathname[len(need):]
	seg := rest
	remainder := ""
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		seg = rest[:slash]
		remainder = rest[slash:]
	}
	if !pathTokensEqual(expectedPathToken, seg) {
		return pathname, false
	}
	if remainder == "" {
		return prefix, true
	}
	return prefix + remainder, true
}

// AttachByokAuth sets the sidecar auth header on an outgoing request.
func AttachByokAuth(req *http.Request, token string) {
	if req == nil {
		return
	}
	if tok := NormalizeAuthToken(token); tok != "" {
		req.Header.Set(HeaderByokToken, tok)
	}
}

// BuildAuthenticatedCloudCodeURL returns a loopback /cloudcode URL that embeds the derived path token.
func BuildAuthenticatedCloudCodeURL(host string, port int, authToken string) string {
	return buildAuthenticatedSidecarURL(host, port, "/cloudcode", authToken)
}

// BuildAuthenticatedHealthURL returns a loopback /health URL that embeds the derived path token.
// Clients that cannot set headers (including existing smoke checks) can use this URL.
func BuildAuthenticatedHealthURL(host string, port int, authToken string) string {
	return buildAuthenticatedSidecarURL(host, port, "/health", authToken)
}

func buildAuthenticatedSidecarURL(host string, port int, prefix, authToken string) string {
	hostDisplay := host
	if hostDisplay == "::1" {
		hostDisplay = "[::1]"
	}
	pathTok := DeriveByokPathToken(authToken)
	if pathTok == "" {
		return fmt.Sprintf("http://%s:%d%s", hostDisplay, port, prefix)
	}
	return fmt.Sprintf("http://%s:%d%s/%s", hostDisplay, port, prefix, pathTok)
}

// PublicHealthURL strips a derived path token from a loopback health URL, if present.
func PublicHealthURL(healthURL string) string {
	trimmed := strings.TrimSpace(healthURL)
	u, err := url.Parse(trimmed)
	if err != nil || u == nil {
		return trimmed
	}
	if strings.HasPrefix(u.Path, "/health/") {
		u.Path = "/health"
		u.RawPath = ""
		return u.String()
	}
	return trimmed
}

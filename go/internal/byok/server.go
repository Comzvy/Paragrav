package byok

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server defaults, service identifiers, and payload caps.
const (
	DefaultProxyPort    = 45269
	ProxyVersion        = "1.0.0"
	ServiceDesktop      = "agy-desktop-byok-proxy"
	ServiceRemote       = "agy-remote-byok-proxy"
	MaxRequestBodyBytes = 64 * 1024 * 1024
	MaxErrorBodyBytes   = 1 * 1024 * 1024

	connectTimeout       = 15 * time.Second
	streamReadTimeout    = 300 * time.Second
	generateReadTimeout  = 300 * time.Second
	nonStreamReadTimeout = 60 * time.Second
)

// DefaultCloudCodeHosts are the upstream Google CloudCode endpoints tried in order.
var DefaultCloudCodeHosts = []string{
	"https://daily-cloudcode-pa.googleapis.com",
	"https://cloudcode-pa.googleapis.com",
}

// ErrBodyTooLarge signals that a request, response, or decoded payload exceeded its byte cap.
var ErrBodyTooLarge = errors.New("body exceeds maximum allowed size")

// ErrInvalidUpstreamURL signals that an upstream URL failed SSRF/scheme/self-proxy validation.
var ErrInvalidUpstreamURL = errors.New("invalid upstream URL")

var (
	loopbackHostHeaderRe = regexp.MustCompile(`(?i)^(127\.0\.0\.1|localhost|\[::1\])(:\d+)?$`)
	rfc7230TokenRe       = regexp.MustCompile(`^[!#$%&'*+\-.^_` + "`" + `|~0-9A-Za-z]+$`)
	secretHeaderNameRe   = regexp.MustCompile(`(?i)(auth|key|token|secret|cookie|credential|bearer|pass)`)
)

var corsSafelistedContentTypes = map[string]bool{
	"text/plain":                        true,
	"application/x-www-form-urlencoded": true,
	"multipart/form-data":               true,
}

var supportedContentEncodings = map[string]bool{
	"":         true,
	"identity": true,
	"gzip":     true,
	"x-gzip":   true,
	"deflate":  true,
}

var hopByHopHeaders = map[string]bool{
	"host":                true,
	"content-length":      true,
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"proxy-connection":    true,
	"te":                  true,
	"trailer":             true,
	"transfer-encoding":   true,
	"upgrade":             true,
	"content-encoding":    true,
	"x-agy-byok-token":    true,
}

// Logger captures informational and warning logs from HybridProxyServer.
type Logger interface {
	Info(msg string)
	Warn(msg string)
}

type defaultLogger struct{}

func (defaultLogger) Info(msg string) {
	fmt.Printf("[agy-byok-proxy] %s\n", RedactSecrets(msg))
}

func (defaultLogger) Warn(msg string) {
	fmt.Fprintf(os.Stderr, "[agy-byok-proxy] %s\n", RedactSecrets(msg))
}

// SecurityCheckResult is returned by ValidateIncomingRequestSecurity.
type SecurityCheckResult struct {
	OK      bool
	Status  int
	Message string
}

// ActiveByokEntry describes one BYOK catalog entry and its allocated M1500..M1649 placeholder slot.
type ActiveByokEntry struct {
	ModelKey         string `json:"modelKey"`
	DisplayName      string `json:"displayName"`
	SupportsThinking bool   `json:"supportsThinking"`
	SupportsImages   bool   `json:"-"`
	MaxTokens        int    `json:"-"`
	MaxOutputTokens  int    `json:"-"`
	TagTitle         string `json:"-"`
	Disabled         bool   `json:"disabled"`
	ProfileID        string `json:"profileId"`
	ProfileName      string `json:"profileName"`
	ProviderID       string `json:"providerId"`
	WireProtocol     string `json:"wireProtocol"`
	RawModelID       string `json:"rawModelId"`
	Effort           string `json:"-"`
	Slot             int    `json:"slot"`
	EnumName         string `json:"enumName"`
}

// CatalogRuntimeState tracks whether Google's native orchestrator is enabled and healthy.
type CatalogRuntimeState struct {
	HasNativeEnabledOrchestrator       bool
	SyntheticOrchestratorFallbackModel string
}

// ServerOptions configures NewHybridProxyServer.
type ServerOptions struct {
	Host                string
	Port                int // 0 binds an ephemeral loopback port; CLI commands default to DefaultProxyPort (45269).
	ServiceName         string
	ConfigPath          string
	CloudCodeHosts      []string
	InitialConfig       map[string]any
	InitialSlotMap      map[string]int
	GetState            func() (map[string]any, map[string]int)
	PersistSlots        *bool
	MaxRequestBodyBytes int64
	Health              *AiProfileHealth
	Logger              Logger

	// ActiveGoogleAccount optionally reports the currently active Google account
	// (id, label) for telemetry attribution instead of the default google:active.
	ActiveGoogleAccount func() (id, label string)

	// EnsureLocalModel is an optional callback invoked before dialing a managed
	// local LLM profile (e.g. local-huggingface) so the host runtime can
	// auto-start llama-server.exe on demand.
	EnsureLocalModel func(ctx context.Context, modelID string) error

	// BeforeCatalogInject runs outside stateMu right before fetchAvailableModels
	// injects BYOK models; hosts use it to backfill legacy supportedEfforts.
	BeforeCatalogInject func(ctx context.Context)

	// AuthToken is the per-start sidecar secret. Empty values are resolved from
	// AGY_BYOK_TOKEN or generated. The secret is never taken from argv.
	AuthToken string
}

// StartInfo describes the active bound listener endpoints returned by HybridProxyServer.Start.
type StartInfo struct {
	Host         string
	Port         int
	ListenURL    string
	CloudCodeURL string
	HealthURL    string
}

// HealthResponse is the JSON body returned by GET /health.
type HealthResponse struct {
	OK                bool             `json:"ok"`
	Service           string           `json:"service"`
	Version           string           `json:"version"`
	PID               int              `json:"pid"`
	Listen            string           `json:"listen"`
	CloudCodeURL      string           `json:"cloudCodeUrl"`
	ConfigPath        string           `json:"configPath"`
	ConfigHash        string           `json:"configHash"`
	ByokEnabled       bool             `json:"byokEnabled"`
	UsableProfiles    int              `json:"usableProfiles"`
	TotalProfiles     int              `json:"totalProfiles"`
	ActiveProfileID   string           `json:"activeProfileId"`
	MultiProviderMode bool             `json:"multiProviderMode"`
	ModelCount        int              `json:"modelCount"`
	InjectedSlotCount int              `json:"injectedSlotCount"`
	UpstreamHosts     []string         `json:"upstreamHosts"`
	Health            HealthStatusJSON `json:"health"`
}

// NormalizeLoopbackHost enforces strict loopback binding (`127.0.0.1` or `::1`).
func NormalizeLoopbackHost(host string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "127.0.0.1" || h == "localhost" {
		return "127.0.0.1", nil
	}
	if h == "::1" || h == "[::1]" {
		return "::1", nil
	}
	return "", fmt.Errorf(
		"Refusing non-loopback bind host %q. Desktop BYOK Proxy strictly binds to loopback (127.0.0.1) to protect OAuth tokens and API keys.",
		host,
	)
}

// RedactSecrets redacts credentials, bearer tokens, API keys, and optional active secrets.
func RedactSecrets(text string, extraSecrets ...string) string {
	return RedactSensitiveTokens(text, extraSecrets)
}

// SanitizeURLForDisplay strips URL userinfo credentials before exposing URLs in /health or logs.
func SanitizeURLForDisplay(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return RedactSecrets(rawURL)
	}
	u.User = nil
	return strings.TrimRight(u.String(), "/")
}

var streamCopyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 32*1024)
		return &buf
	},
}

var standardSystemCertFiles = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/ssl/cert.pem",
}

func resolveFallbackCertFile(goos string, getenv func(string) string, exePath string) string {
	if goos != "linux" && goos != "android" {
		return ""
	}
	if strings.TrimSpace(getenv("SSL_CERT_FILE")) != "" || strings.TrimSpace(getenv("SSL_CERT_DIR")) != "" {
		return ""
	}
	for _, p := range standardSystemCertFiles {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return ""
		}
	}
	var candidates []string
	if prefix := strings.TrimSpace(getenv("PREFIX")); prefix != "" {
		candidates = append(candidates, filepath.Join(prefix, "etc", "tls", "cert.pem"))
	}
	if home := strings.TrimSpace(getenv("HOME")); home != "" {
		candidates = append(candidates,
			filepath.Join(home, "runtime", "certs", "ca-certificates.crt"),
			filepath.Join(home, "usr", "etc", "tls", "cert.pem"),
		)
	}
	if exePath != "" {
		binDir := filepath.Dir(exePath)
		prefix := filepath.Dir(binDir)
		home := filepath.Dir(prefix)
		candidates = append(candidates,
			filepath.Join(prefix, "etc", "tls", "cert.pem"),
			filepath.Join(home, "runtime", "certs", "ca-certificates.crt"),
		)
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p
		}
	}
	return ""
}

func defaultTLSClientConfig() *tls.Config {
	exePath, _ := os.Executable()
	certFile := resolveFallbackCertFile(runtime.GOOS, os.Getenv, exePath)
	if certFile == "" {
		return nil
	}
	pemData, err := os.ReadFile(certFile)
	if err != nil || len(pemData) == 0 {
		return nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemData) {
		return nil
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    pool,
	}
}

// NewSSRFGuardedTransport builds an *http.Transport whose DialContext validates both the
// target host and ALL DNS-resolved IP addresses against ValidateUpstreamURL before dialing.
func NewSSRFGuardedTransport(selfPortFn func() int, disableCompression bool, responseHeaderTimeout time.Duration) *http.Transport {
	baseDialer := &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: 30 * time.Second,
	}
	resolver := defaultUpstreamResolver()
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = streamReadTimeout
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSClientConfig:       defaultTLSClientConfig(),
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		DisableCompression:    disableCompression,
	}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		h, p, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid dial address %q: %w", addr, err)
		}
		selfPort := 0
		if selfPortFn != nil {
			selfPort = selfPortFn()
		}
		if _, err := ValidateUpstreamURL("http://"+net.JoinHostPort(h, p), selfPort); err != nil {
			return nil, err
		}
		if _, parseErr := netip.ParseAddr(h); parseErr == nil {
			return baseDialer.DialContext(ctx, network, addr)
		}
		ips, err := resolver.LookupIPAddr(ctx, h)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %q", h)
		}
		// Validate EVERY resolved IP before dialing ANY of them to defeat mixed-DNS rebinding.
		dialTargets := make([]string, 0, len(ips))
		for _, ipAddr := range ips {
			ipStr := ipAddr.IP.String()
			if v4 := ipAddr.IP.To4(); v4 != nil {
				ipStr = v4.String()
			}
			if _, vErr := ValidateUpstreamURL("http://"+net.JoinHostPort(ipStr, p), selfPort); vErr != nil {
				return nil, fmt.Errorf("resolved address %s for %q blocked: %w", ipStr, h, vErr)
			}
			dialHost := ipStr
			if ipAddr.Zone != "" {
				dialHost = ipStr + "%" + ipAddr.Zone
			}
			dialTargets = append(dialTargets, net.JoinHostPort(dialHost, p))
		}
		var firstErr error
		for _, target := range dialTargets {
			conn, dErr := baseDialer.DialContext(ctx, network, target)
			if dErr == nil {
				return conn, nil
			}
			if firstErr == nil {
				firstErr = dErr
			}
		}
		return nil, firstErr
	}
	return transport
}

// CheckSSRFRedirect enforces redirect count limits, SSRF validation, and strips sensitive
// credentials (Authorization, x-api-key, x-goog-api-key, Cookie, etc.) on cross-origin hops.
func CheckSSRFRedirect(req *http.Request, via []*http.Request, maxRedirects int, selfPort int) error {
	if maxRedirects <= 0 {
		maxRedirects = 10
	}
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if _, err := ValidateUpstreamURL(req.URL.String(), selfPort); err != nil {
		return fmt.Errorf("redirect blocked: %w", err)
	}
	if len(via) > 0 {
		prev := via[len(via)-1]
		if !strings.EqualFold(prev.URL.Scheme, req.URL.Scheme) || !strings.EqualFold(prev.URL.Host, req.URL.Host) {
			for k := range req.Header {
				kl := strings.ToLower(k)
				if kl == "authorization" || kl == "proxy-authorization" || kl == "cookie" ||
					kl == "x-api-key" || kl == "x-goog-api-key" || secretHeaderNameRe.MatchString(k) {
					req.Header.Del(k)
				}
			}
		}
	}
	return nil
}

// ValidateIncomingRequestSecurity blocks DNS-rebinding Host headers, browser CSRF Origin/Sec-Fetch-Site,
// and CORS-safelisted Content-Type on mutating /cloudcode/* requests.
func ValidateIncomingRequestSecurity(r *http.Request, pathname string) SecurityCheckResult {
	if r == nil {
		return SecurityCheckResult{
			OK:      false,
			Status:  http.StatusForbidden,
			Message: "Forbidden: Host header must be a loopback address (127.0.0.1, localhost, or [::1])",
		}
	}
	hostHeader := strings.TrimSpace(r.Host)
	if hostHeader == "" {
		hostHeader = strings.TrimSpace(r.Header.Get("Host"))
	}
	if hostHeader == "" || !loopbackHostHeaderRe.MatchString(hostHeader) {
		return SecurityCheckResult{
			OK:      false,
			Status:  http.StatusForbidden,
			Message: "Forbidden: Host header must be a loopback address (127.0.0.1, localhost, or [::1])",
		}
	}

	for _, rawOrigin := range r.Header.Values("Origin") {
		if strings.TrimSpace(rawOrigin) != "" {
			return SecurityCheckResult{
				OK:      false,
				Status:  http.StatusForbidden,
				Message: "Forbidden: browser Origin header is not permitted",
			}
		}
	}

	for _, rawSFS := range r.Header.Values("Sec-Fetch-Site") {
		if sfs := strings.ToLower(strings.TrimSpace(rawSFS)); sfs != "" && sfs != "none" {
			return SecurityCheckResult{
				OK:      false,
				Status:  http.StatusForbidden,
				Message: "Forbidden: cross-origin Sec-Fetch-Site header is not permitted",
			}
		}
	}

	method := strings.ToUpper(r.Method)
	if method == "" {
		method = http.MethodGet
	}
	isCloudCode := pathname == "/cloudcode" || strings.HasPrefix(pathname, "/cloudcode/")
	if isCloudCode && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		for _, rawCT := range r.Header.Values("Content-Type") {
			mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(rawCT, ";", 2)[0]))
			if mediaType != "" && corsSafelistedContentTypes[mediaType] {
				return SecurityCheckResult{
					OK:      false,
					Status:  http.StatusUnsupportedMediaType,
					Message: fmt.Sprintf("Unsupported Media Type: %q is not permitted on /cloudcode/*; use application/json", mediaType),
				}
			}
		}
	}

	return SecurityCheckResult{OK: true, Status: http.StatusOK}
}

func hasInvalidHeaderValueControl(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return true
		}
	}
	return false
}

// SanitizeCustomHeaders filters hop-by-hop/framing headers, validates RFC 7230 tokens,
// rejects CR/LF/NUL/CTL injection, enforces length caps, and deduplicates case-insensitively.
func SanitizeCustomHeaders(rawCustomHeaders map[string]any) map[string]string {
	result := make(map[string]string)
	if len(rawCustomHeaders) == 0 {
		return result
	}
	keys := make([]string, 0, len(rawCustomHeaders))
	for k := range rawCustomHeaders {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	seenLower := make(map[string]string)
	for _, k := range keys {
		rawVal := rawCustomHeaders[k]
		if rawVal == nil {
			continue
		}
		kt := strings.TrimSpace(k)
		vt := strings.TrimSpace(fmt.Sprint(rawVal))
		if kt == "" || vt == "" || len(kt) > 128 || len(vt) > 16384 || IsDangerousPropKey(kt) {
			continue
		}
		kl := strings.ToLower(kt)
		if hopByHopHeaders[kl] {
			continue
		}
		if !rfc7230TokenRe.MatchString(kt) {
			continue
		}
		if hasInvalidHeaderValueControl(vt) {
			continue
		}
		if prevKey, exists := seenLower[kl]; exists && prevKey != kt {
			delete(result, prevKey)
		}
		seenLower[kl] = kt
		result[kt] = vt
	}
	return result
}

func setHTTPHeaderCaseInsensitive(h http.Header, name, value string) {
	targetLower := strings.ToLower(name)
	for existing := range h {
		if strings.ToLower(existing) == targetLower && existing != name {
			delete(h, existing)
		}
	}
	h[name] = []string{value}
}

func collectAttemptSecrets(cand *ProfileSpec, sanitizedCustom map[string]string) []string {
	var secrets []string
	if cand != nil {
		if k := strings.TrimSpace(cand.APIKey); k != "" {
			secrets = append(secrets, k)
		}
		if cand.RawJSON != nil {
			for _, metaSecretKey := range []string{"xaiRefreshToken", "xaiOAuthClientSecret", "xaiManagementKey", "chatgptRefreshToken"} {
				if s := strings.TrimSpace(asString(cand.RawJSON[metaSecretKey])); s != "" {
					secrets = append(secrets, s)
				}
			}
		}
	}
	for k, v := range sanitizedCustom {
		if secretHeaderNameRe.MatchString(k) {
			if tv := strings.TrimSpace(v); tv != "" {
				secrets = append(secrets, tv)
			}
		}
	}
	return secrets
}

// StripProxyEpochPrefix strips `/s<digits>` epoch prefixes used by language_server cache busting.
func StripProxyEpochPrefix(subPath string) string {
	if subPath == "" {
		return "/"
	}
	if strings.HasPrefix(subPath, "/s") && len(subPath) > 2 {
		i := 2
		for i < len(subPath) && subPath[i] >= '0' && subPath[i] <= '9' {
			i++
		}
		if i > 2 {
			if i == len(subPath) {
				return "/"
			}
			if subPath[i] == '/' {
				return subPath[i:]
			}
		}
	}
	return subPath
}

func isOrchestratorModelKey(k string) bool {
	return k == "gemini-pro-coordinator" ||
		k == "gemini-pro-orchestrator" ||
		strings.HasPrefix(k, "gemini-pro-orchestrator-")
}

func isCatalogQuotaExhausted(entry map[string]any, nowMs int64) bool {
	if entry == nil {
		return false
	}
	qi, ok := entry["quotaInfo"].(map[string]any)
	if !ok || qi == nil {
		return false
	}
	rem, okRem := asFloat(qi["remainingFraction"])
	if !okRem || rem > 0 {
		return false
	}
	var resetMs int64
	switch rt := qi["resetTime"].(type) {
	case string:
		trimmed := strings.TrimSpace(rt)
		if trimmed != "" {
			for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
				if t, err := time.Parse(layout, trimmed); err == nil {
					resetMs = t.UnixMilli()
					break
				}
			}
		}
	case float64:
		if !math.IsNaN(rt) && !math.IsInf(rt, 0) {
			if rt > 1e12 {
				resetMs = int64(rt)
			} else {
				resetMs = int64(rt * 1000)
			}
		}
	case int:
		v := int64(rt)
		if v > 1_000_000_000_000 {
			resetMs = v
		} else {
			resetMs = v * 1000
		}
	case int64:
		if rt > 1_000_000_000_000 {
			resetMs = rt
		} else {
			resetMs = rt * 1000
		}
	case map[string]any:
		sec, _ := asFloat(rt["seconds"])
		nanos, _ := asFloat(rt["nanos"])
		if sec > 0 {
			resetMs = int64(sec)*1000 + int64(nanos)/1_000_000
		}
	}
	return !(resetMs > 0 && resetMs <= nowMs)
}

func isStreamingPath(subPath string) bool {
	return strings.Contains(subPath, "streamGenerateContent") ||
		strings.Contains(subPath, "streamProxyCommand") ||
		strings.Contains(subPath, "StreamProxyCommand") ||
		strings.Contains(subPath, "connectInstance") ||
		strings.Contains(subPath, "ConnectInstance")
}

func resolveReadTimeout(subPath string, forceStream bool) time.Duration {
	if forceStream || isStreamingPath(subPath) {
		return streamReadTimeout
	}
	if strings.Contains(subPath, "generateContent") {
		return generateReadTimeout
	}
	return nonStreamReadTimeout
}

func buildCatalogModelEntry(
	displayName string,
	modelEnumName string,
	supportsThinking bool,
	supportsImages bool,
	maxTokens int,
	maxOutputTokens int,
	tagTitle string,
	disabled bool,
) map[string]any {
	effectiveMaxTokens := maxTokens
	if effectiveMaxTokens <= 0 {
		effectiveMaxTokens = 128000
	}
	// Defensive EVERGREEN safety floor: language_server.exe computes
	// MaxTokenLimit = maxTokens - 40000 and fails with
	// "maxMessageTokens must be positive, got 0" if maxTokens <= 40000.
	if effectiveMaxTokens < MinEvergreenCatalogMaxTokens {
		effectiveMaxTokens = CompactLocalCatalogMaxTokensFloor
	}
	desiredMaxOutputTokens := maxOutputTokens
	if desiredMaxOutputTokens <= 0 {
		desiredMaxOutputTokens = DefaultCloudMaxOutputTokens
	}
	// language_server computes MaxTokenLimit = contextWindow - 40000 and requires
	// MaxTokenLimit <= contextWindow - maxOutputTokens, so cap published maxOutputTokens at 32768.
	effectiveMaxOutputTokens := desiredMaxOutputTokens
	if effectiveMaxOutputTokens > effectiveMaxTokens {
		effectiveMaxOutputTokens = effectiveMaxTokens
	}
	if effectiveMaxOutputTokens > 32768 {
		effectiveMaxOutputTokens = 32768
	}
	remFrac := 1.0
	if disabled {
		remFrac = 0.0
	}
	supportedMimeTypes := map[string]any{
		"text/plain": true,
	}
	if supportsImages {
		supportedMimeTypes["image/png"] = true
		supportedMimeTypes["image/jpeg"] = true
		supportedMimeTypes["image/webp"] = true
		supportedMimeTypes["application/pdf"] = true
	}
	info := map[string]any{
		"displayName":      displayName,
		"model":            modelEnumName,
		"apiProvider":      "API_PROVIDER_GOOGLE_EVERGREEN",
		"modelProvider":    "MODEL_PROVIDER_GOOGLE",
		"supportsThinking": supportsThinking,
		"supportsImages":   supportsImages,
		"recommended":      true,
		"maxTokens":        effectiveMaxTokens,
		"maxOutputTokens":  effectiveMaxOutputTokens,
		"quotaInfo": map[string]any{
			"remainingFraction": remFrac,
		},
		"supportedMimeTypes": supportedMimeTypes,
	}
	if disabled {
		info["disabled"] = true
	}
	if supportsThinking {
		thinkingBudget := effectiveMaxTokens / 4
		if thinkingBudget < 1024 {
			thinkingBudget = 1024
		}
		if thinkingBudget > 16384 {
			thinkingBudget = 16384
		}
		maxThinking := effectiveMaxOutputTokens / 2
		if maxThinking > 0 && thinkingBudget > maxThinking {
			thinkingBudget = maxThinking
		}
		info["thinkingBudget"] = thinkingBudget
	}
	if tagTitle != "" {
		info["tagTitle"] = tagTitle
	}
	return info
}

// BuildActiveByokEntries computes active BYOK entries and allocates deterministic M1500..M1649 slots.
func BuildActiveByokEntries(cfg map[string]any, slotMap map[string]int, health *AiProfileHealth, nowMs int64) ([]ActiveByokEntry, bool) {
	if cfg == nil || !asBool(cfg["enabled"], false) {
		return nil, false
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}

	multiMode := asBool(cfg["multiProviderMode"], false) || asString(cfg["activeProvider"]) == "multi"
	autoFailover := asBool(cfg["autoFailover"], true)
	profiles := GetUsableProfilesForHybrid(cfg, health, nowMs)
	if len(profiles) == 0 {
		return nil, false
	}

	healthyModelIDs := make(map[string]bool)
	if multiMode {
		for i := range profiles {
			sp := &profiles[i]
			if health != nil && health.IsHardBlocked(sp.ID, nowMs) {
				continue
			}
			for _, mid := range sp.EnabledModelIDs {
				if mid != "" {
					healthyModelIDs[strings.ToLower(mid)] = true
				}
			}
		}
	}

	pending := make([]ActiveByokEntry, 0)
	activeKeys := make(map[string]bool)
	maxByokSlots := ByokPlaceholderMax - ByokPlaceholderStart
	limitCount := 1
	if multiMode {
		limitCount = len(profiles)
	}

	for pi := 0; pi < limitCount && pi < len(profiles); pi++ {
		spec := profiles[pi]
		if spec.RawJSON == nil {
			continue
		}
		isManagedLocal := IsManagedLocalProfile(&spec)
		isLocal := IsLocalProfile(&spec)
		compactLocal := ShouldCompactLocalPrompt(&spec)

		blocked := health != nil && health.IsHardBlocked(spec.ID, nowMs)
		tag := "API Key"
		if isManagedLocal {
			tag = "Local"
		}
		if blocked {
			statusCat := ""
			if health != nil {
				statusCat = health.GetState(spec.ID).Status
			}
			if statusCat == StatusAuthError {
				tag = "Auth Err"
			} else {
				tag = "Exhausted"
			}
		}
		targetPID := AutoProfileID
		if multiMode {
			targetPID = spec.ID
		}
		appendProfTag := multiMode && len(profiles) > 1

		mArr, _ := spec.RawJSON["models"].([]any)
		for _, rawM := range mArr {
			if len(pending) >= maxByokSlots {
				break
			}
			m, ok := rawM.(map[string]any)
			if !ok {
				continue
			}
			if enabled, has := m["enabled"].(bool); has && !enabled {
				continue
			}
			rawID := strings.TrimSpace(asString(m["modelId"]))
			if rawID == "" {
				continue
			}
			if multiMode && blocked && autoFailover && healthyModelIDs[strings.ToLower(rawID)] {
				continue
			}

			baseDisp := strings.TrimSpace(asString(m["displayName"]))
			if baseDisp == "" {
				baseDisp = rawID
			}
			if appendProfTag && !strings.Contains(baseDisp, spec.Name) {
				baseDisp = fmt.Sprintf("%s [%s]", baseDisp, spec.Name)
			}
			supportsThinking := asBool(m["supportsThinking"], false)
			supportsImages := ResolveModelSupportsImages(&spec, rawID)
			rawMaxTokens, _ := asInt(m["maxTokens"])
			realContextTokens := rawMaxTokens
			if realContextTokens <= 0 {
				if isLocal {
					realContextTokens = defaultLocalContextTokens
				} else {
					realContextTokens = 128000
				}
			}
			maxTokens := ResolveCatalogMaxTokens(rawMaxTokens, isLocal, compactLocal)
			maxOutputTokens, _ := asInt(m["maxOutputTokens"])
			if maxOutputTokens <= 0 {
				if isLocal {
					maxOutputTokens = realContextTokens / 2
					if maxOutputTokens < 512 {
						maxOutputTokens = 512
					}
					if maxOutputTokens > 4096 {
						maxOutputTokens = 4096
					}
				} else {
					maxOutputTokens = DefaultCloudMaxOutputTokens
				}
			}

			efforts := ExtractCanonicalEfforts(m)
			remainingSlots := maxByokSlots - len(pending)
			if len(efforts) >= 2 && len(efforts) <= remainingSlots {
				for _, ef := range efforts {
					efKey := MakeByokModelKey(targetPID, rawID, ef)
					if activeKeys[efKey] {
						continue
					}
					activeKeys[efKey] = true
					pending = append(pending, ActiveByokEntry{
						ModelKey:         efKey,
						DisplayName:      fmt.Sprintf("%s (%s)", baseDisp, FormatEffortDisplayName(ef)),
						SupportsThinking: ef != "none",
						SupportsImages:   supportsImages,
						MaxTokens:        maxTokens,
						MaxOutputTokens:  maxOutputTokens,
						TagTitle:         tag,
						Disabled:         blocked,
						ProfileID:        spec.ID,
						ProfileName:      spec.Name,
						ProviderID:       spec.ProviderID,
						WireProtocol:     spec.WireProtocol,
						RawModelID:       rawID,
						Effort:           ef,
					})
				}
			} else {
				modelKey := MakeByokModelKey(targetPID, rawID, "")
				if activeKeys[modelKey] {
					continue
				}
				activeKeys[modelKey] = true
				pending = append(pending, ActiveByokEntry{
					ModelKey:         modelKey,
					DisplayName:      baseDisp,
					SupportsThinking: supportsThinking,
					SupportsImages:   supportsImages,
					MaxTokens:        maxTokens,
					MaxOutputTokens:  maxOutputTokens,
					TagTitle:         tag,
					Disabled:         blocked,
					ProfileID:        spec.ID,
					ProfileName:      spec.Name,
					ProviderID:       spec.ProviderID,
					WireProtocol:     spec.WireProtocol,
					RawModelID:       rawID,
					Effort:           "",
				})
			}
		}
	}

	if slotMap == nil {
		slotMap = make(map[string]int)
	}
	slotMapChanged := false
	entries := make([]ActiveByokEntry, 0, len(pending))
	for _, item := range pending {
		if len(entries) >= maxByokSlots {
			break
		}
		slot, changed := AllocateStableByokSlot(slotMap, item.ModelKey, activeKeys)
		if changed {
			slotMapChanged = true
		}
		item.Slot = slot
		item.EnumName = fmt.Sprintf("MODEL_PLACEHOLDER_M%d", slot)
		entries = append(entries, item)
	}

	return entries, slotMapChanged
}

// InjectHybridModelsIntoCatalog injects active BYOK entries + synthetic Hybrid Orchestrator (M1650)
// into a CloudCode `v1internal:fetchAvailableModels` response root.
func InjectHybridModelsIntoCatalog(
	root map[string]any,
	cfg map[string]any,
	slotMap map[string]int,
	health *AiProfileHealth,
	runtimeState *CatalogRuntimeState,
	nowMs int64,
) ([]string, bool) {
	if root == nil || cfg == nil || !asBool(cfg["enabled"], false) {
		return nil, false
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}

	modelsObj, ok := root["models"].(map[string]any)
	if !ok || modelsObj == nil {
		modelsObj = map[string]any{}
		root["models"] = modelsObj
	}

	sortedIDs := make(map[string]bool)
	if sorts, ok := root["agentModelSorts"].([]any); ok {
		for _, rawSort := range sorts {
			sObj, ok := rawSort.(map[string]any)
			if !ok {
				continue
			}
			groups, ok := sObj["groups"].([]any)
			if !ok {
				continue
			}
			for _, rawGroup := range groups {
				gObj, ok := rawGroup.(map[string]any)
				if !ok {
					continue
				}
				mids, ok := gObj["modelIds"].([]any)
				if !ok {
					continue
				}
				for _, rawMid := range mids {
					if mid := strings.TrimSpace(asString(rawMid)); mid != "" {
						sortedIDs[mid] = true
					}
				}
			}
		}
	}

	// Deterministic iteration over modelsObj keys
	modelKeys := make([]string, 0, len(modelsObj))
	for k := range modelsObj {
		modelKeys = append(modelKeys, k)
	}
	sort.Strings(modelKeys)

	hasEnabledOrchestrator := false
	hadNativeOrchestrator := false
	firstEnabledGoogleModelID := ""
	for _, k := range modelKeys {
		entry, _ := modelsObj[k].(map[string]any)
		entryDisabled := entry != nil && asBool(entry["disabled"], false)
		if isOrchestratorModelKey(k) {
			if !entryDisabled && (len(sortedIDs) == 0 || sortedIDs[k]) {
				hadNativeOrchestrator = true
				if !isCatalogQuotaExhausted(entry, nowMs) {
					hasEnabledOrchestrator = true
				}
			}
			continue
		}
		if !strings.HasPrefix(k, ByokModelPrefix) && !entryDisabled && !isCatalogQuotaExhausted(entry, nowMs) {
			if firstEnabledGoogleModelID == "" {
				firstEnabledGoogleModelID = k
			} else {
				kLow := strings.ToLower(k)
				curLow := strings.ToLower(firstEnabledGoogleModelID)
				curGood := strings.Contains(curLow, "high") || strings.Contains(curLow, "medium")
				kGood := strings.Contains(kLow, "high") || strings.Contains(kLow, "medium")
				if !curGood && kGood {
					firstEnabledGoogleModelID = k
				}
			}
		}
	}
	if runtimeState != nil {
		runtimeState.HasNativeEnabledOrchestrator = hasEnabledOrchestrator
	}

	entries, slotMapChanged := BuildActiveByokEntries(cfg, slotMap, health, nowMs)
	if len(entries) == 0 {
		if runtimeState != nil {
			runtimeState.SyntheticOrchestratorFallbackModel = ""
		}
		return nil, slotMapChanged
	}

	injectedIDs := make([]string, 0, len(entries)+1)
	for _, entry := range entries {
		modelsObj[entry.ModelKey] = buildCatalogModelEntry(
			entry.DisplayName,
			entry.EnumName,
			entry.SupportsThinking,
			entry.SupportsImages,
			entry.MaxTokens,
			entry.MaxOutputTokens,
			entry.TagTitle,
			entry.Disabled,
		)
		injectedIDs = append(injectedIDs, entry.ModelKey)
	}

	if !hasEnabledOrchestrator {
		firstByokKey := injectedIDs[0]
		orchEnum := fmt.Sprintf("MODEL_PLACEHOLDER_M%d", ByokOrchestratorSlot)
		modelsObj[ByokOrchestratorModelID] = buildCatalogModelEntry(
			"Orchestrator",
			orchEnum,
			true,
			true,
			1048576,
			32768,
			"Hybrid",
			false,
		)
		injectedIDs = append([]string{ByokOrchestratorModelID}, injectedIDs...)
		if runtimeState != nil {
			if hadNativeOrchestrator || firstEnabledGoogleModelID == "" {
				runtimeState.SyntheticOrchestratorFallbackModel = firstByokKey
			} else {
				runtimeState.SyntheticOrchestratorFallbackModel = firstEnabledGoogleModelID
			}
		}
	} else if runtimeState != nil {
		runtimeState.SyntheticOrchestratorFallbackModel = ""
	}

	// Append injected IDs into agentModelSorts[0].groups[0].modelIds
	sorts, ok := root["agentModelSorts"].([]any)
	if !ok {
		sorts = []any{}
	}
	if len(sorts) == 0 {
		sorts = append(sorts, map[string]any{"displayName": "Recommended", "groups": []any{}})
	}
	firstSort, ok := sorts[0].(map[string]any)
	if !ok || firstSort == nil {
		firstSort = map[string]any{"displayName": "Recommended", "groups": []any{}}
		sorts[0] = firstSort
	}
	root["agentModelSorts"] = sorts

	groups, ok := firstSort["groups"].([]any)
	if !ok {
		groups = []any{}
	}
	if len(groups) == 0 {
		groups = append(groups, map[string]any{"modelIds": []any{}})
	}
	targetGroup, ok := groups[0].(map[string]any)
	if !ok || targetGroup == nil {
		targetGroup = map[string]any{"modelIds": []any{}}
		groups[0] = targetGroup
	}
	firstSort["groups"] = groups

	existingIDs, ok := targetGroup["modelIds"].([]any)
	if !ok {
		existingIDs = []any{}
	}
	presentInGroup := make(map[string]bool, len(existingIDs))
	for _, rawID := range existingIDs {
		if s, ok := rawID.(string); ok {
			presentInGroup[s] = true
		}
	}
	for _, id := range injectedIDs {
		if !presentInGroup[id] {
			existingIDs = append(existingIDs, id)
			presentInGroup[id] = true
		}
	}
	targetGroup["modelIds"] = existingIDs

	return injectedIDs, slotMapChanged
}

func normalizeContentEncoding(ce string) string {
	trimmed := strings.TrimSpace(ce)
	if trimmed == "" {
		return ""
	}
	if !strings.ContainsRune(trimmed, ',') {
		return strings.ToLower(trimmed)
	}
	parts := strings.Split(trimmed, ",")
	active := ""
	for _, part := range parts {
		tok := strings.ToLower(strings.TrimSpace(part))
		if tok == "" || tok == "identity" {
			continue
		}
		if !supportedContentEncodings[tok] {
			return tok
		}
		if active != "" {
			// Stacked non-identity encodings (e.g. "gzip, gzip" or "gzip, deflate") are unsupported.
			return "__stacked__"
		}
		active = tok
	}
	if active == "" {
		return "identity"
	}
	return active
}

// IsSupportedContentEncoding returns true for identity, gzip, x-gzip, and deflate.
func IsSupportedContentEncoding(ce string) bool {
	return supportedContentEncodings[normalizeContentEncoding(ce)]
}

// DecodeEncodedBuffer decompresses gzip or deflate payloads while enforcing maxOutputLength against bombs.
func DecodeEncodedBuffer(buf []byte, contentEncoding string, maxOutputLength int64) ([]byte, error) {
	if len(buf) == 0 {
		return buf, nil
	}
	if maxOutputLength <= 0 {
		maxOutputLength = MaxRequestBodyBytes
	}
	enc := normalizeContentEncoding(contentEncoding)
	if enc == "" || enc == "identity" {
		if int64(len(buf)) > maxOutputLength {
			return nil, fmt.Errorf("buffer exceeds maximum allowed size (%d bytes): %w", maxOutputLength, ErrBodyTooLarge)
		}
		return buf, nil
	}
	var decReader io.ReadCloser
	var err error
	switch enc {
	case "gzip", "x-gzip":
		decReader, err = gzip.NewReader(bytes.NewReader(buf))
	case "deflate":
		decReader, err = zlib.NewReader(bytes.NewReader(buf))
	default:
		if int64(len(buf)) > maxOutputLength {
			return nil, fmt.Errorf("buffer exceeds maximum allowed size (%d bytes): %w", maxOutputLength, ErrBodyTooLarge)
		}
		return buf, nil
	}
	if err != nil {
		return nil, err
	}
	defer decReader.Close()

	limited := io.LimitReader(decReader, maxOutputLength+1)
	out, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > maxOutputLength {
		return nil, fmt.Errorf("decoded body exceeds maximum allowed size (%d bytes): %w", maxOutputLength, ErrBodyTooLarge)
	}
	return out, nil
}

type limitedDecodeReadCloser struct {
	raw        io.ReadCloser
	decoder    io.ReadCloser
	maxBytes   int64
	readSoFar  int64
	closedOnce sync.Once
}

func (l *limitedDecodeReadCloser) Read(p []byte) (int, error) {
	n, err := l.decoder.Read(p)
	l.readSoFar += int64(n)
	if l.readSoFar > l.maxBytes {
		_ = l.Close()
		return 0, fmt.Errorf("decoded response stream exceeds maximum allowed size (%d bytes): %w", l.maxBytes, ErrBodyTooLarge)
	}
	return n, err
}

func (l *limitedDecodeReadCloser) Close() error {
	var firstErr error
	l.closedOnce.Do(func() {
		if l.decoder != nil && l.decoder != l.raw {
			if err := l.decoder.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if l.raw != nil {
			if err := l.raw.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	})
	return firstErr
}

// NewDecodedReadCloser wraps an upstream response body with streaming gzip/deflate decoding and a byte bomb cap.
func NewDecodedReadCloser(rc io.ReadCloser, contentEncoding string, maxOutputLength int64) (io.ReadCloser, error) {
	if rc == nil {
		return nil, errors.New("nil response body")
	}
	if maxOutputLength <= 0 {
		maxOutputLength = MaxRequestBodyBytes
	}
	enc := normalizeContentEncoding(contentEncoding)
	switch enc {
	case "", "identity":
		return &limitedDecodeReadCloser{
			raw:      rc,
			decoder:  rc,
			maxBytes: maxOutputLength,
		}, nil
	case "gzip", "x-gzip":
		gr, err := gzip.NewReader(rc)
		if err != nil {
			_ = rc.Close()
			return nil, err
		}
		return &limitedDecodeReadCloser{
			raw:      rc,
			decoder:  gr,
			maxBytes: maxOutputLength,
		}, nil
	case "deflate":
		zr, err := zlib.NewReader(rc)
		if err != nil {
			_ = rc.Close()
			return nil, err
		}
		return &limitedDecodeReadCloser{
			raw:      rc,
			decoder:  zr,
			maxBytes: maxOutputLength,
		}, nil
	default:
		return &limitedDecodeReadCloser{
			raw:      rc,
			decoder:  rc,
			maxBytes: maxOutputLength,
		}, nil
	}
}

func readLimitedBody(r io.Reader, maxBytes int64) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = MaxRequestBodyBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("body exceeds maximum allowed size (%d bytes): %w", maxBytes, ErrBodyTooLarge)
	}
	return data, nil
}

func writeJSONResponse(w http.ResponseWriter, status int, obj any, extraHeaders map[string]string) {
	body, err := marshalJSONNoEscape(obj)
	if err != nil {
		body = []byte(`{"error":{"message":"JSON serialization error","code":500}}`)
		status = http.StatusInternalServerError
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Content-Length", fmt.Sprintf("%d", len(body)))
	hdr.Set("Cache-Control", "no-store")
	for k, v := range extraHeaders {
		hdr.Set(k, v)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeHTTPJSONError(w http.ResponseWriter, status int, message string, extraHeaders map[string]string) {
	if message == "" {
		message = "Proxy error"
	}
	writeJSONResponse(
		w,
		status,
		map[string]any{
			"error": map[string]any{
				"message": message,
				"code":    status,
			},
		},
		extraHeaders,
	)
}

func buildForwardHeaders(incoming http.Header, method string, overrides map[string]string) http.Header {
	out := make(http.Header)
	overrideLower := make(map[string]bool, len(overrides))
	for k := range overrides {
		overrideLower[strings.ToLower(k)] = true
	}
	// Strip RFC 9110 §7.6.1 hop-by-hop headers nominated in Connection headers.
	connTokens := make(map[string]bool)
	for _, connVal := range incoming.Values("Connection") {
		for _, tok := range strings.Split(connVal, ",") {
			if t := strings.ToLower(strings.TrimSpace(tok)); t != "" {
				connTokens[t] = true
			}
		}
	}
	hasContentType := false
	for rawKey, vals := range incoming {
		kl := strings.ToLower(rawKey)
		if hopByHopHeaders[kl] || connTokens[kl] || overrideLower[kl] {
			continue
		}
		if kl == "content-type" {
			hasContentType = true
		}
		copied := make([]string, len(vals))
		copy(copied, vals)
		out[rawKey] = copied
	}
	for k, v := range overrides {
		out.Set(k, v)
		if strings.ToLower(k) == "content-type" {
			hasContentType = true
		}
	}
	if !hasContentType && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		out.Set("Content-Type", "application/json; charset=utf-8")
	}
	return out
}

type serverState struct {
	config     map[string]any
	slotMap    map[string]int
	mtimeNs    int64
	ctimeNs    int64
	size       int64
	ino        uint64
	configHash string
}

// HybridProxyServer is the strict-loopback Desktop & Remote Companion Hybrid BYOK Proxy.
type HybridProxyServer struct {
	host                string
	requestedPort       int
	serviceName         string
	configPath          string
	cloudCodeHosts      []string
	maxRequestBodyBytes int64
	persistSlots        bool
	getExternalState    func() (map[string]any, map[string]int)
	health              *AiProfileHealth
	telemetry           *TelemetryStore
	outputLimits        *OutputLimitTracker
	activeGoogleAccount func() (id, label string)
	logger              Logger

	ensureMu            sync.RWMutex
	ensureLocalModel    func(ctx context.Context, modelID string) error
	beforeCatalogInject func(ctx context.Context)

	stateMu      sync.Mutex
	persistMu    sync.Mutex
	state        serverState
	runtimeState CatalogRuntimeState

	transport      *http.Transport
	httpClient     *http.Client
	httpServer     *http.Server
	listenerMu     sync.Mutex
	listener       net.Listener
	boundPort      int
	stopped        bool
	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	authToken      string
}

// AuthToken returns the per-start sidecar secret required on every route.
func (s *HybridProxyServer) AuthToken() string {
	if s == nil {
		return ""
	}
	return s.authToken
}

// NewHybridProxyServer validates configuration and creates a HybridProxyServer ready to Start.
func NewHybridProxyServer(opts ServerOptions) (*HybridProxyServer, error) {
	host, err := NormalizeLoopbackHost(opts.Host)
	if err != nil {
		return nil, err
	}
	if opts.Port < 0 || opts.Port > 65535 {
		return nil, fmt.Errorf("Invalid port: %d", opts.Port)
	}

	serviceName := strings.TrimSpace(opts.ServiceName)
	if serviceName == "" {
		serviceName = ServiceDesktop
	}

	var cloudCodeHosts []string
	if len(opts.CloudCodeHosts) > 0 {
		cloudCodeHosts = make([]string, 0, len(opts.CloudCodeHosts))
		for _, h := range opts.CloudCodeHosts {
			cleaned := TrimTrailingSlashes(h)
			if _, err := ValidateUpstreamURL(cleaned, 0); err != nil {
				return nil, err
			}
			cloudCodeHosts = append(cloudCodeHosts, cleaned)
		}
	} else {
		cloudCodeHosts = make([]string, len(DefaultCloudCodeHosts))
		copy(cloudCodeHosts, DefaultCloudCodeHosts)
	}

	maxBody := opts.MaxRequestBodyBytes
	if maxBody <= 0 {
		maxBody = MaxRequestBodyBytes
	}

	persistSlots := opts.ConfigPath != ""
	if opts.PersistSlots != nil {
		persistSlots = *opts.PersistSlots && opts.ConfigPath != ""
	}

	health := opts.Health
	if health == nil {
		health = NewAiProfileHealth()
	}

	logger := opts.Logger
	if logger == nil {
		logger = defaultLogger{}
	}

	authToken, err := ResolveAuthToken(opts.AuthToken)
	if err != nil {
		return nil, err
	}

	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())

	s := &HybridProxyServer{
		host:                host,
		requestedPort:       opts.Port,
		serviceName:         serviceName,
		configPath:          opts.ConfigPath,
		cloudCodeHosts:      cloudCodeHosts,
		maxRequestBodyBytes: maxBody,
		persistSlots:        persistSlots,
		getExternalState:    opts.GetState,
		health:              health,
		telemetry:           NewTelemetryStore(DefaultTelemetryPathForConfig(opts.ConfigPath)),
		outputLimits:        NewOutputLimitTracker(),
		activeGoogleAccount: opts.ActiveGoogleAccount,
		logger:              logger,
		ensureLocalModel:    opts.EnsureLocalModel,
		beforeCatalogInject: opts.BeforeCatalogInject,
		state: serverState{
			config:  MigrateAndNormalizeConfig(opts.InitialConfig),
			slotMap: SanitizeSlotMapInt(opts.InitialSlotMap),
		},
		boundPort:      opts.Port,
		shutdownCtx:    shutdownCtx,
		shutdownCancel: shutdownCancel,
		authToken:      authToken,
	}

	// Guard resolved IPs against DNS-rebinding SSRF (IMDS/link-local/self-proxy loopback port)
	// while still permitting legitimate local LLM servers (Ollama/vLLM) on other ports.
	s.transport = NewSSRFGuardedTransport(s.BoundPort, true, streamReadTimeout)

	// Enforce SSRF validation on every HTTP redirect hop and strip credentials on cross-origin redirects.
	s.httpClient = &http.Client{
		Transport: s.transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return CheckSSRFRedirect(req, via, 10, s.BoundPort())
		},
	}

	s.httpServer = &http.Server{
		Handler:           http.HandlerFunc(s.serveHTTP),
		ReadHeaderTimeout: 60 * time.Second,
		IdleTimeout:       65 * time.Second,
	}

	if s.configPath != "" {
		s.reloadStateIfNeeded()
	}

	return s, nil
}

// Health returns the proxy's AiProfileHealth tracker.
func (s *HybridProxyServer) Health() *AiProfileHealth {
	return s.health
}

// Telemetry returns the proxy's real-time & persistent TelemetryStore.
func (s *HybridProxyServer) Telemetry() *TelemetryStore {
	return s.telemetry
}

// Host returns the normalized loopback bind host (`127.0.0.1` or `::1`).
func (s *HybridProxyServer) Host() string {
	return s.host
}

// BoundPort returns the active TCP port once started.
func (s *HybridProxyServer) BoundPort() int {
	s.listenerMu.Lock()
	defer s.listenerMu.Unlock()
	return s.boundPort
}

// SetBoundPort sets the active loopback port reported by BoundPort and /health
// when HybridProxyServer is embedded inside an outer http.Handler without calling Start.
func (s *HybridProxyServer) SetBoundPort(port int) {
	if port < 0 || port > 65535 {
		return
	}
	s.listenerMu.Lock()
	s.boundPort = port
	s.listenerMu.Unlock()
}

// SetEnsureLocalModel attaches or clears the on-demand Local AI auto-start callback.
func (s *HybridProxyServer) SetEnsureLocalModel(fn func(ctx context.Context, modelID string) error) {
	s.ensureMu.Lock()
	s.ensureLocalModel = fn
	s.ensureMu.Unlock()
}

func (s *HybridProxyServer) getEnsureLocalModel() func(ctx context.Context, modelID string) error {
	s.ensureMu.RLock()
	fn := s.ensureLocalModel
	s.ensureMu.RUnlock()
	return fn
}

// ServeHTTP handles /health and /cloudcode/* HTTP requests directly, allowing
// callers (such as the Paragrav Desktop System Gateway) to embed the proxy
// without opening an extra loopback TCP listener.
func (s *HybridProxyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.serveHTTP(w, r)
}

// GetState snapshots the current normalized config, slotMap, and configHash (live-reloading from disk if needed).
func (s *HybridProxyServer) GetState() (map[string]any, map[string]int, string) {
	s.stateMu.Lock()
	warn := s.reloadStateLocked()
	smCopy := make(map[string]int, len(s.state.slotMap))
	for k, v := range s.state.slotMap {
		smCopy[k] = v
	}
	cfg := deepCloneMap(s.state.config)
	hash := s.state.configHash
	s.stateMu.Unlock()
	if warn != "" {
		s.logger.Warn(warn)
	}
	return cfg, smCopy, hash
}

// Start binds the loopback TCP listener and starts serving HTTP requests asynchronously.
func (s *HybridProxyServer) Start() (*StartInfo, error) {
	s.listenerMu.Lock()
	if s.listener != nil {
		s.listenerMu.Unlock()
		return nil, errors.New("proxy server already started")
	}
	if s.stopped {
		s.listenerMu.Unlock()
		return nil, errors.New("proxy server has been stopped")
	}
	s.listenerMu.Unlock()

	addr := net.JoinHostPort(s.host, fmt.Sprintf("%d", s.requestedPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	port := s.requestedPort
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		port = tcpAddr.Port
	}

	s.listenerMu.Lock()
	if s.listener != nil || s.stopped {
		s.listenerMu.Unlock()
		_ = ln.Close()
		return nil, errors.New("proxy server cannot start in current state")
	}
	s.listener = ln
	s.boundPort = port
	s.listenerMu.Unlock()

	go func() {
		if err := s.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Warn(fmt.Sprintf("HTTP server exited with error: %v", err))
		}
	}()

	hostDisplay := s.host
	if hostDisplay == "::1" {
		hostDisplay = "[::1]"
	}
	return &StartInfo{
		Host:         s.host,
		Port:         port,
		ListenURL:    fmt.Sprintf("http://%s:%d", hostDisplay, port),
		CloudCodeURL: BuildAuthenticatedCloudCodeURL(s.host, port, s.authToken),
		HealthURL:    BuildAuthenticatedHealthURL(s.host, port, s.authToken),
	}, nil
}

// Stop cancels all active upstream streams and shuts down the HTTP server promptly.
func (s *HybridProxyServer) Stop(forceCloseDelay time.Duration) error {
	if forceCloseDelay <= 0 {
		forceCloseDelay = 250 * time.Millisecond
	}
	s.shutdownCancel()
	if s.telemetry != nil {
		s.telemetry.Flush()
	}
	s.transport.CloseIdleConnections()

	s.listenerMu.Lock()
	s.stopped = true
	ln := s.listener
	s.listener = nil
	s.listenerMu.Unlock()
	if ln == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), forceCloseDelay)
	defer cancel()
	err := s.httpServer.Shutdown(ctx)
	if err != nil {
		_ = s.httpServer.Close()
	}
	return nil
}

func (s *HybridProxyServer) clearHealthForChangedProfiles(prevConfig, nextConfig map[string]any) {
	prevSpecs := ExtractSpecs(prevConfig)
	prevByID := make(map[string]ProfileSpec, len(prevSpecs))
	for _, sp := range prevSpecs {
		prevByID[sp.ID] = sp
	}
	nextSpecs := ExtractSpecs(nextConfig)
	nextIDs := make(map[string]bool, len(nextSpecs))
	for _, nextSpec := range nextSpecs {
		nextIDs[nextSpec.ID] = true
		prevSpec, exists := prevByID[nextSpec.ID]
		if !exists ||
			prevSpec.APIKey != nextSpec.APIKey ||
			prevSpec.BaseURL != nextSpec.BaseURL ||
			prevSpec.ProviderID != nextSpec.ProviderID {
			s.health.ClearProfile(nextSpec.ID)
		}
	}
	for prevID := range prevByID {
		if !nextIDs[prevID] {
			s.health.ClearProfile(prevID)
		}
	}
}

func (s *HybridProxyServer) reloadStateIfNeeded() {
	s.stateMu.Lock()
	warn := s.reloadStateLocked()
	s.stateMu.Unlock()
	if warn != "" {
		s.logger.Warn(warn)
	}
}

func (s *HybridProxyServer) reloadStateLocked() string {
	if s.getExternalState != nil {
		extCfg, extSlotMap := s.getExternalState()
		if extCfg != nil {
			nextConfig := MigrateAndNormalizeConfig(extCfg)
			s.clearHealthForChangedProfiles(s.state.config, nextConfig)
			s.state.config = nextConfig
			if extSlotMap != nil {
				s.state.slotMap = SanitizeSlotMapInt(extSlotMap)
			}
		}
		return ""
	}
	if s.configPath == "" {
		return ""
	}
	info, err := os.Stat(s.configPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Sprintf("Failed to stat config: %s", RedactSecrets(err.Error()))
		}
		emptyCfg := MigrateAndNormalizeConfig(nil)
		if s.state.configHash != "" || len(ExtractSpecs(s.state.config)) > 0 {
			s.clearHealthForChangedProfiles(s.state.config, emptyCfg)
			s.state = serverState{
				config:  emptyCfg,
				slotMap: map[string]int{},
			}
		}
		return ""
	}
	meta := statPathMeta(s.configPath, info)
	if meta.mtimeNs != s.state.mtimeNs ||
		meta.ctimeNs != s.state.ctimeNs ||
		meta.size != s.state.size ||
		meta.ino != s.state.ino {
		loaded, err := LoadStoredState(s.configPath)
		if err != nil {
			return fmt.Sprintf("Failed to reload config: %s", RedactSecrets(err.Error()))
		}
		s.clearHealthForChangedProfiles(s.state.config, loaded.Config)
		s.state = serverState{
			config:     loaded.Config,
			slotMap:    loaded.SlotMap,
			mtimeNs:    loaded.MtimeNs,
			ctimeNs:    loaded.CtimeNs,
			size:       loaded.Size,
			ino:        loaded.Ino,
			configHash: loaded.ConfigHash,
		}
	}
	return ""
}

func (s *HybridProxyServer) persistCurrentState() {
	if !s.persistSlots || s.configPath == "" {
		return
	}
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	// Strict lock order: persistMu -> stateMu. Always snapshot the latest in-memory
	// state under persistMu so concurrent callers cannot overwrite newer state with a stale snapshot.
	s.stateMu.Lock()
	slotMap := make(map[string]int, len(s.state.slotMap))
	for k, v := range s.state.slotMap {
		slotMap[k] = v
	}
	memHash := s.state.configHash
	s.stateMu.Unlock()

	loaded, loadErr := LoadStoredState(s.configPath)
	if loadErr != nil {
		s.logger.Warn(fmt.Sprintf("Failed to re-read config before persist: %s", RedactSecrets(loadErr.Error())))
		return
	}
	if loaded == nil || !loaded.Exists {
		return
	}
	cfg := loaded.Config
	if loaded.ConfigHash != "" && memHash != "" && loaded.ConfigHash != memHash {
		s.stateMu.Lock()
		s.clearHealthForChangedProfiles(s.state.config, loaded.Config)
		s.state.config = loaded.Config
		s.state.configHash = loaded.ConfigHash
		s.state.mtimeNs = loaded.MtimeNs
		s.state.ctimeNs = loaded.CtimeNs
		s.state.size = loaded.Size
		s.state.ino = loaded.Ino
		s.stateMu.Unlock()
	}

	saved, err := SaveStoredState(s.configPath, cfg, slotMap)
	if err != nil {
		s.logger.Warn(fmt.Sprintf("Failed to persist updated slotMap: %s", RedactSecrets(err.Error())))
		return
	}
	var meta fileMeta
	hasMeta := false
	if info, statErr := os.Stat(s.configPath); statErr == nil {
		meta = statPathMeta(s.configPath, info)
		hasMeta = true
	}
	s.stateMu.Lock()
	if hasMeta {
		s.state.mtimeNs = meta.mtimeNs
		s.state.ctimeNs = meta.ctimeNs
		s.state.size = meta.size
		s.state.ino = meta.ino
	}
	s.state.configHash = saved.ConfigHash
	s.stateMu.Unlock()
}

func (s *HybridProxyServer) resolvePlaceholderSlotFromState(model string) (string, bool) {
	s.stateMu.Lock()
	warn := s.reloadStateLocked()
	key, ok := ResolvePlaceholderModelKey(model, s.state.slotMap)
	s.stateMu.Unlock()
	if warn != "" {
		s.logger.Warn(warn)
	}
	return key, ok
}

func (s *HybridProxyServer) persistXaiTokens(profileID, accessToken, refreshToken, expiresAt string) error {
	profileID = strings.TrimSpace(profileID)
	accessToken = strings.TrimSpace(accessToken)
	if profileID == "" || accessToken == "" {
		return nil
	}
	updateConfig := func(cfg map[string]any) {
		profs, ok := cfg["profiles"].([]any)
		if !ok {
			return
		}
		for _, item := range profs {
			p, ok := item.(map[string]any)
			if !ok || strings.TrimSpace(asString(p["id"])) != profileID {
				continue
			}
			p["apiKey"] = accessToken
			if strings.TrimSpace(refreshToken) != "" {
				p["xaiRefreshToken"] = strings.TrimSpace(refreshToken)
			}
			if strings.TrimSpace(expiresAt) != "" {
				p["xaiTokenExpiresAt"] = strings.TrimSpace(expiresAt)
			}
			break
		}
	}

	if !s.persistSlots || s.configPath == "" {
		s.stateMu.Lock()
		updateConfig(s.state.config)
		s.stateMu.Unlock()
		return nil
	}

	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	var cfg map[string]any
	var slotMap map[string]int
	loaded, loadErr := LoadStoredState(s.configPath)
	if loadErr == nil && loaded != nil && loaded.Exists {
		cfg = loaded.Config
		slotMap = loaded.SlotMap
	} else {
		s.stateMu.Lock()
		cfg = deepCloneMap(s.state.config)
		slotMap = make(map[string]int, len(s.state.slotMap))
		for k, v := range s.state.slotMap {
			slotMap[k] = v
		}
		s.stateMu.Unlock()
	}
	if cfg == nil {
		cfg = MigrateAndNormalizeConfig(nil)
	}
	updateConfig(cfg)

	saved, err := SaveStoredState(s.configPath, cfg, slotMap)
	if err != nil {
		return err
	}

	var meta fileMeta
	hasMeta := false
	if info, statErr := os.Stat(s.configPath); statErr == nil {
		meta = statPathMeta(s.configPath, info)
		hasMeta = true
	}
	normalized := MigrateAndNormalizeConfig(cfg)
	s.stateMu.Lock()
	if hasMeta {
		s.state.mtimeNs = meta.mtimeNs
		s.state.ctimeNs = meta.ctimeNs
		s.state.size = meta.size
		s.state.ino = meta.ino
	}
	s.state.config = normalized
	s.state.configHash = saved.ConfigHash
	s.stateMu.Unlock()
	return nil
}

func (s *HybridProxyServer) resolveFreshXaiAPIKey(ctx context.Context, cand *ProfileSpec) (string, []string, error) {
	if cand == nil || !strings.EqualFold(strings.TrimSpace(cand.ProviderID), "xai") {
		if cand == nil {
			return "", nil, nil
		}
		return cand.APIKey, nil, nil
	}
	key, err := EnsureFreshXaiAccessToken(ctx, cand, func(profileID, accessToken, refreshToken, expiresAt string) error {
		return s.persistXaiTokens(profileID, accessToken, refreshToken, expiresAt)
	})
	if err != nil {
		return "", nil, err
	}
	if key != cand.APIKey && key != "" {
		return key, []string{key}, nil
	}
	return key, nil, nil
}

func (s *HybridProxyServer) persistChatGptTokens(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error {
	profileID = strings.TrimSpace(profileID)
	accessToken = strings.TrimSpace(accessToken)
	if profileID == "" || accessToken == "" {
		return nil
	}
	updateConfig := func(cfg map[string]any) {
		profs, ok := cfg["profiles"].([]any)
		if !ok {
			return
		}
		for _, item := range profs {
			p, ok := item.(map[string]any)
			if !ok || strings.TrimSpace(asString(p["id"])) != profileID {
				continue
			}
			p["apiKey"] = accessToken
			if strings.TrimSpace(refreshToken) != "" {
				p["chatgptRefreshToken"] = strings.TrimSpace(refreshToken)
			}
			if strings.TrimSpace(expiresAt) != "" {
				p["chatgptTokenExpiresAt"] = strings.TrimSpace(expiresAt)
			}
			if earliestRefreshAt > 0 {
				p["chatgptEarliestRefreshAt"] = strconv.FormatInt(earliestRefreshAt, 10)
			}
			break
		}
	}

	if !s.persistSlots || s.configPath == "" {
		s.stateMu.Lock()
		updateConfig(s.state.config)
		s.stateMu.Unlock()
		return nil
	}

	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	var cfg map[string]any
	var slotMap map[string]int
	loaded, loadErr := LoadStoredState(s.configPath)
	if loadErr == nil && loaded != nil && loaded.Exists {
		cfg = loaded.Config
		slotMap = loaded.SlotMap
	} else {
		s.stateMu.Lock()
		cfg = deepCloneMap(s.state.config)
		slotMap = make(map[string]int, len(s.state.slotMap))
		for k, v := range s.state.slotMap {
			slotMap[k] = v
		}
		s.stateMu.Unlock()
	}
	if cfg == nil {
		cfg = MigrateAndNormalizeConfig(nil)
	}
	updateConfig(cfg)

	saved, err := SaveStoredState(s.configPath, cfg, slotMap)
	if err != nil {
		return err
	}

	var meta fileMeta
	hasMeta := false
	if info, statErr := os.Stat(s.configPath); statErr == nil {
		meta = statPathMeta(s.configPath, info)
		hasMeta = true
	}
	normalized := MigrateAndNormalizeConfig(cfg)
	s.stateMu.Lock()
	if hasMeta {
		s.state.mtimeNs = meta.mtimeNs
		s.state.ctimeNs = meta.ctimeNs
		s.state.size = meta.size
		s.state.ino = meta.ino
	}
	s.state.config = normalized
	s.state.configHash = saved.ConfigHash
	s.stateMu.Unlock()
	return nil
}

func (s *HybridProxyServer) resolveFreshChatGptAPIKey(ctx context.Context, cand *ProfileSpec) (string, []string, error) {
	if cand == nil {
		return "", nil, nil
	}
	if !strings.EqualFold(strings.TrimSpace(cand.ProviderID), "chatgpt") {
		return cand.APIKey, nil, nil
	}
	if cand.RawJSON != nil && !strings.EqualFold(strings.TrimSpace(asString(cand.RawJSON["chatgptAuthMode"])), "oauth") {
		return cand.APIKey, nil, nil
	}
	key, err := EnsureFreshChatGptAccessToken(ctx, cand, func(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error {
		return s.persistChatGptTokens(profileID, accessToken, refreshToken, expiresAt, earliestRefreshAt)
	})
	if err != nil {
		return "", nil, err
	}
	if key != cand.APIKey && key != "" {
		return key, []string{key}, nil
	}
	return key, nil, nil
}

func (s *HybridProxyServer) requestContext(r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(r.Context())
	stopAfter := context.AfterFunc(s.shutdownCtx, cancel)
	return ctx, func() {
		stopAfter()
		cancel()
	}
}

type idleTimeoutReadCloser struct {
	rc      io.ReadCloser
	timeout time.Duration
	cancel  context.CancelFunc
	mu      sync.Mutex
	timer   *time.Timer
	closed  bool
}

func newIdleTimeoutReadCloser(rc io.ReadCloser, timeout time.Duration, cancel context.CancelFunc) io.ReadCloser {
	if rc == nil || timeout <= 0 || cancel == nil {
		return rc
	}
	it := &idleTimeoutReadCloser{
		rc:      rc,
		timeout: timeout,
		cancel:  cancel,
	}
	it.timer = time.AfterFunc(timeout, cancel)
	return it
}

func (it *idleTimeoutReadCloser) Read(p []byte) (int, error) {
	n, err := it.rc.Read(p)
	if n > 0 || err == nil {
		it.mu.Lock()
		if !it.closed && it.timer != nil {
			it.timer.Reset(it.timeout)
		}
		it.mu.Unlock()
	}
	return n, err
}

func (it *idleTimeoutReadCloser) Close() error {
	it.mu.Lock()
	it.closed = true
	if it.timer != nil {
		it.timer.Stop()
	}
	it.mu.Unlock()
	return it.rc.Close()
}

func (s *HybridProxyServer) openHTTPRequest(
	ctx context.Context,
	urlString string,
	method string,
	headers http.Header,
	bodyBuf []byte,
	timeout time.Duration,
	isStream bool,
) (*http.Response, context.CancelFunc, error) {
	if ctx.Err() != nil {
		return nil, nil, errors.New("Client cancelled request")
	}
	if _, err := ValidateUpstreamURL(urlString, s.BoundPort()); err != nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrInvalidUpstreamURL, err.Error())
	}

	reqCtx := ctx
	var cancel context.CancelFunc = func() {}
	if !isStream && timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
	} else if isStream && timeout > 0 {
		reqCtx, cancel = context.WithCancel(ctx)
	}

	var bodyReader io.Reader
	if len(bodyBuf) > 0 && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		bodyReader = bytes.NewReader(bodyBuf)
	}

	req, err := http.NewRequestWithContext(reqCtx, method, urlString, bodyReader)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if t := traceTimingFromContext(reqCtx); t != nil {
		req = req.WithContext(httptrace.WithClientTrace(reqCtx, t.clientTrace()))
	}
	for k, vals := range headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		req.Header[k] = copied
	}
	if len(bodyBuf) > 0 && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		req.ContentLength = int64(len(bodyBuf))
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if isStream && timeout > 0 && resp.Body != nil {
		resp.Body = newIdleTimeoutReadCloser(resp.Body, timeout, cancel)
	}
	return resp, cancel, nil
}

func (s *HybridProxyServer) openGoogleUpstreamWithFallback(
	ctx context.Context,
	method string,
	subPath string,
	incomingHeaders http.Header,
	bodyBuf []byte,
	timeout time.Duration,
	isStream bool,
	headerOverrides map[string]string,
) (*http.Response, context.CancelFunc, error) {
	fwdHeaders := buildForwardHeaders(incomingHeaders, method, headerOverrides)
	normalizedSubPath := subPath
	if !strings.HasPrefix(normalizedSubPath, "/") {
		normalizedSubPath = "/" + normalizedSubPath
	}

	var lastErr error
	for i, base := range s.cloudCodeHosts {
		targetURL := base + normalizedSubPath
		resp, cancel, err := s.openHTTPRequest(ctx, targetURL, method, fwdHeaders, bodyBuf, timeout, isStream)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil || i+1 >= len(s.cloudCodeHosts) {
				return nil, nil, err
			}
			continue
		}
		status := resp.StatusCode
		if (status == 404 || status >= 500) && i+1 < len(s.cloudCodeHosts) && ctx.Err() == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
			_ = resp.Body.Close()
			cancel()
			continue
		}
		return resp, cancel, nil
	}
	if lastErr != nil {
		return nil, nil, lastErr
	}
	return nil, nil, errors.New("All CloudCode upstream hosts failed")
}

func (s *HybridProxyServer) forwardToGoogleUpstream(
	ctx context.Context,
	r *http.Request,
	w http.ResponseWriter,
	subPath string,
	plainBodyBuf []byte,
	prefetchedModel ...string,
) error {
	method := r.Method
	if method == "" {
		method = http.MethodPost
	}
	timeout := resolveReadTimeout(subPath, false)
	streamLikely := isStreamingPath(subPath)
	trackTelemetry := strings.HasPrefix(subPath, "/v1internal:generateContent") || strings.HasPrefix(subPath, "/v1internal:streamGenerateContent")
	var telW *telemetryCaptureWriter
	var dnsStart time.Time
	var dnsAuthMs int64
	reqModel := ""
	googleAcctID := "google:active"
	googleAcctLabel := "Google Account"
	if trackTelemetry && s.activeGoogleAccount != nil {
		if id, label := s.activeGoogleAccount(); strings.TrimSpace(id) != "" {
			googleAcctID = strings.TrimSpace(id)
			if strings.TrimSpace(label) != "" {
				googleAcctLabel = strings.TrimSpace(label)
			}
		}
	}
	if trackTelemetry && s.telemetry != nil {
		if len(prefetchedModel) > 0 && strings.TrimSpace(prefetchedModel[0]) != "" {
			reqModel = strings.TrimSpace(prefetchedModel[0])
		} else {
			reqModel = ExtractModelFromRequestJSON(plainBodyBuf)
		}
		telW = newTelemetryCaptureWriter(w, s.telemetry, streamLikely)
		w = telW
		dnsStart = time.Now()
	}
	var headerOverrides map[string]string
	if trackTelemetry && streamLikely {
		headerOverrides = map[string]string{"Accept-Encoding": "identity"}
	}
	resp, cancel, err := s.openGoogleUpstreamWithFallback(ctx, method, subPath, r.Header, plainBodyBuf, timeout, streamLikely, headerOverrides)
	if telW != nil {
		dnsAuthMs = time.Since(dnsStart).Milliseconds()
	}
	if err != nil {
		if telW != nil {
			telW.finalize(TelemetryRecord{
				ModelID:      reqModel,
				ModelLabel:   reqModel,
				Provider:     "google",
				AccountID:    googleAcctID,
				AccountLabel: googleAcctLabel,
				Pool:         "google",
				Status:       http.StatusBadGateway,
				DNSAuthMs:    dnsAuthMs,
				ErrorSnippet: err.Error(),
			})
		}
		return err
	}
	defer cancel()
	defer resp.Body.Close()

	status := resp.StatusCode
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	ce := resp.Header.Get("Content-Encoding")
	bodyless := strings.EqualFold(method, http.MethodHead) || status == http.StatusNoContent || status == http.StatusNotModified
	isLoadCodeAssist := strings.Contains(subPath, "loadCodeAssist") && status >= 200 && status < 300
	isStream := !bodyless && !isLoadCodeAssist && (strings.Contains(strings.ToLower(ct), "text/event-stream") || isStreamingPath(subPath))
	streamFailed := false
	streamErrMsg := ""
	if telW != nil {
		defer func() {
			recStatus := status
			errSnippet := ""
			if streamFailed {
				if recStatus < 400 {
					recStatus = http.StatusBadGateway
				}
				errSnippet = streamErrMsg
				if errSnippet == "" {
					errSnippet = "stream aborted before completion"
				}
			}
			telW.finalize(TelemetryRecord{
				ModelID:      reqModel,
				ModelLabel:   reqModel,
				Provider:     "google",
				AccountID:    googleAcctID,
				AccountLabel: googleAcctLabel,
				Pool:         "google",
				Status:       recStatus,
				DNSAuthMs:    dnsAuthMs,
				ErrorSnippet: errSnippet,
			})
		}()
	}

	if isStream {
		hdr := w.Header()
		hdr.Set("Content-Type", ct)
		hdr.Set("Cache-Control", "no-cache")
		if ce != "" {
			hdr.Set("Content-Encoding", ce)
		}
		w.WriteHeader(status)
		flusher, hasFlusher := w.(http.Flusher)
		if hasFlusher {
			flusher.Flush()
		}

		bufPtr := streamCopyBufPool.Get().(*[]byte)
		defer streamCopyBufPool.Put(bufPtr)
		buf := *bufPtr
		for {
			n, rErr := resp.Body.Read(buf)
			if n > 0 {
				if _, wErr := w.Write(buf[:n]); wErr != nil {
					streamFailed = true
					streamErrMsg = wErr.Error()
					return nil
				}
				if hasFlusher {
					flusher.Flush()
				}
			}
			if rErr != nil {
				if errors.Is(rErr, io.EOF) {
					return nil
				}
				streamFailed = true
				streamErrMsg = rErr.Error()
				panic(http.ErrAbortHandler)
			}
		}
	}

	var respBuf []byte
	if !bodyless {
		respBuf, err = readLimitedBody(resp.Body, s.maxRequestBodyBytes)
		if err != nil {
			if telW != nil {
				streamFailed = true
				streamErrMsg = err.Error()
			}
			return err
		}
	}
	if telW != nil && len(respBuf) > 0 && status < 400 && ce != "" && IsSupportedContentEncoding(ce) {
		if plain, decErr := DecodeEncodedBuffer(respBuf, ce, s.maxRequestBodyBytes); decErr == nil {
			telW.observeDecoded(plain)
		}
	}
	hdr := w.Header()
	hdr.Set("Content-Type", ct)
	hdr.Set("Content-Length", fmt.Sprintf("%d", len(respBuf)))
	if ce != "" {
		hdr.Set("Content-Encoding", ce)
	}
	w.WriteHeader(status)
	if len(respBuf) > 0 {
		_, _ = w.Write(respBuf)
	}
	return nil
}

func (s *HybridProxyServer) handleFetchAvailableModels(
	ctx context.Context,
	r *http.Request,
	w http.ResponseWriter,
	subPath string,
	plainBodyBuf []byte,
) error {
	method := r.Method
	if method == "" {
		method = http.MethodPost
	}
	resp, cancel, err := s.openGoogleUpstreamWithFallback(
		ctx,
		method,
		subPath,
		r.Header,
		plainBodyBuf,
		nonStreamReadTimeout,
		false,
		map[string]string{"Accept-Encoding": "gzip"},
	)
	if err != nil {
		return err
	}
	defer cancel()
	defer resp.Body.Close()

	status := resp.StatusCode
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	ce := resp.Header.Get("Content-Encoding")
	rawBuf, err := readLimitedBody(resp.Body, s.maxRequestBodyBytes)
	if err != nil {
		return err
	}

	if status < 200 || status >= 300 || !IsSupportedContentEncoding(ce) {
		hdr := w.Header()
		hdr.Set("Content-Type", ct)
		hdr.Set("Content-Length", fmt.Sprintf("%d", len(rawBuf)))
		if ce != "" {
			hdr.Set("Content-Encoding", ce)
		}
		w.WriteHeader(status)
		_, _ = w.Write(rawBuf)
		return nil
	}

	plainResp, err := DecodeEncodedBuffer(rawBuf, ce, s.maxRequestBodyBytes)
	if err != nil {
		return err
	}

	var root map[string]any
	trimmed := bytes.TrimSpace(plainResp)
	if len(trimmed) == 0 {
		root = map[string]any{}
	} else if err := json.Unmarshal(trimmed, &root); err != nil || root == nil {
		hdr := w.Header()
		hdr.Set("Content-Type", ct)
		hdr.Set("Content-Length", fmt.Sprintf("%d", len(plainResp)))
		w.WriteHeader(status)
		_, _ = w.Write(plainResp)
		return nil
	}

	shouldPersist := false
	if s.beforeCatalogInject != nil {
		s.beforeCatalogInject(ctx)
	}
	s.stateMu.Lock()
	warn := s.reloadStateLocked()
	_, slotMapChanged := InjectHybridModelsIntoCatalog(
		root,
		s.state.config,
		s.state.slotMap,
		s.health,
		&s.runtimeState,
		time.Now().UnixMilli(),
	)
	if slotMapChanged && s.persistSlots && s.configPath != "" {
		shouldPersist = true
	}
	s.stateMu.Unlock()
	if warn != "" {
		s.logger.Warn(warn)
	}

	if shouldPersist {
		s.persistCurrentState()
	}

	modified, err := marshalJSONNoEscape(root)
	if err != nil {
		return err
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Content-Length", fmt.Sprintf("%d", len(modified)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(modified)
	return nil
}

type attemptResult struct {
	outcome     string // "SUCCEEDED", "FAILOVER_RETRYABLE", "TERMINAL_ERROR", "COMMITTED_ERROR"
	decision    *FailoverDecision
	httpStatus  int
	contentType string
	errorBody   string
	retryAfter  string
}

func isTransientRetryableAttempt(res attemptResult) bool {
	if res.outcome != "FAILOVER_RETRYABLE" {
		return false
	}
	switch res.httpStatus {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, 529:
		return true
	case http.StatusTooManyRequests:
		if res.decision == nil || res.decision.Permanent || res.decision.Category == StatusExhausted {
			return false
		}
		// Retry-once transient 429s only when cooldown is briefly bounded (<= 30s).
		if res.decision.CooldownMs > 30_000 {
			return false
		}
		return true
	default:
		return false
	}
}

func computeTransientRetryBackoff(res attemptResult) time.Duration {
	backoff := 750 * time.Millisecond
	if ra := strings.TrimSpace(res.retryAfter); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs >= 1 && secs <= 5 {
			backoff = time.Duration(secs) * time.Second
			return backoff
		}
	}
	if res.decision != nil && res.decision.CooldownMs > 0 && res.decision.CooldownMs < 2000 {
		backoff = time.Duration(res.decision.CooldownMs) * time.Millisecond
		if backoff < 250*time.Millisecond {
			backoff = 250 * time.Millisecond
		}
	}
	return backoff
}

func capTitleGenMaxOutputTokens(req map[string]any, maxCap int) map[string]any {
	if req == nil || maxCap <= 0 {
		return req
	}
	cloned := make(map[string]any, len(req)+1)
	for k, v := range req {
		cloned[k] = v
	}
	cfgKey := "generationConfig"
	if _, hasSnake := cloned["generation_config"]; hasSnake {
		if _, hasCamel := cloned["generationConfig"]; !hasCamel {
			cfgKey = "generation_config"
		}
	}
	genCfg, ok := cloned[cfgKey].(map[string]any)
	if !ok || genCfg == nil {
		genCfg = map[string]any{}
	} else {
		clonedCfg := make(map[string]any, len(genCfg)+1)
		for k, v := range genCfg {
			clonedCfg[k] = v
		}
		genCfg = clonedCfg
	}
	cloned[cfgKey] = genCfg
	key := "maxOutputTokens"
	if cfgKey == "generation_config" {
		key = "max_output_tokens"
	}
	if cur, ok := asInt(genCfg[key]); !ok || cur <= 0 || cur > maxCap {
		genCfg[key] = maxCap
	}
	return cloned
}

func deriveConversationCacheSessionKey(geminiReq map[string]any) string {
	if geminiReq == nil {
		return ""
	}
	h := sha256.New()
	if sysInst := firstMap(geminiReq["systemInstruction"], geminiReq["system_instruction"]); sysInst != nil {
		if parts, ok := sysInst["parts"].([]any); ok {
			// Skip dynamic per-turn system sections (e.g. checklists/timestamps) by hashing
			// stable prefix up to the first checklist or runtime marker so prompt cache keys stay consistent.
			sysText := extractPartsText(parts)
			for _, marker := range []string{"[Checklist Discipline]", "Current date", "Current time", "Working directory:"} {
				if idx := strings.Index(sysText, marker); idx > 0 {
					sysText = sysText[:idx]
					break
				}
			}
			h.Write([]byte(strings.TrimSpace(sysText)))
		}
	}
	if contents, ok := geminiReq["contents"].([]any); ok {
		for _, raw := range contents {
			turn, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			parts, ok := turn["parts"].([]any)
			if !ok {
				continue
			}
			for _, rp := range parts {
				p, ok := rp.(map[string]any)
				if !ok {
					continue
				}
				if firstMap(p["functionResponse"], p["function_response"]) != nil {
					continue
				}
				if txt := asString(p["text"]); txt != "" {
					h.Write([]byte(txt))
					h.Write([]byte{0})
					return hex.EncodeToString(h.Sum(nil))
				}
			}
		}
	}
	sum := h.Sum(nil)
	if len(sum) == 0 {
		return ""
	}
	return hex.EncodeToString(sum)
}

func (s *HybridProxyServer) executeByokAttempt(
	ctx context.Context,
	cand *ProfileSpec,
	actualModelID string,
	effectiveEffort string,
	innerGeminiReq map[string]any,
	isStream bool,
	cooldownMs int64,
	w http.ResponseWriter,
) attemptResult {
	proto := cand.WireProtocol
	selfPort := s.BoundPort()
	isManagedLocal := IsManagedLocalProfile(cand)
	isLocal := IsLocalProfile(cand)
	compactLocal := ShouldCompactLocalPrompt(cand)
	supportsImages := ResolveModelSupportsImages(cand, actualModelID)
	var rawCustom map[string]any
	if cand.RawJSON != nil {
		rawCustom, _ = cand.RawJSON["customHeaders"].(map[string]any)
	}
	sanitizedCustom := SanitizeCustomHeaders(rawCustom)
	activeSecrets := collectAttemptSecrets(cand, sanitizedCustom)

	effectiveAPIKey := cand.APIKey
	if strings.EqualFold(strings.TrimSpace(cand.ProviderID), "xai") {
		freshKey, extraSecrets, refreshErr := s.resolveFreshXaiAPIKey(ctx, cand)
		if refreshErr != nil {
			if ctx.Err() != nil {
				return attemptResult{outcome: "COMMITTED_ERROR"}
			}
			errBytes, _ := marshalJSONNoEscape(map[string]any{
				"error": map[string]any{
					"message": "xAI OAuth token refresh failed: " + RedactSensitiveTokens(refreshErr.Error(), activeSecrets),
					"code":    http.StatusUnauthorized,
				},
			})
			return attemptResult{
				outcome:     "TERMINAL_ERROR",
				httpStatus:  http.StatusUnauthorized,
				contentType: "application/json; charset=utf-8",
				errorBody:   string(errBytes),
			}
		}
		effectiveAPIKey = freshKey
		activeSecrets = append(activeSecrets, extraSecrets...)
	}
	if strings.EqualFold(strings.TrimSpace(cand.ProviderID), "chatgpt") {
		freshKey, extraSecrets, refreshErr := s.resolveFreshChatGptAPIKey(ctx, cand)
		if refreshErr != nil {
			if ctx.Err() != nil {
				return attemptResult{outcome: "COMMITTED_ERROR"}
			}
			errBytes, _ := marshalJSONNoEscape(map[string]any{
				"error": map[string]any{
					"message": "ChatGPT OAuth token refresh failed: " + RedactSensitiveTokens(refreshErr.Error(), activeSecrets),
					"code":    http.StatusUnauthorized,
				},
			})
			return attemptResult{
				outcome:     "TERMINAL_ERROR",
				httpStatus:  http.StatusUnauthorized,
				contentType: "application/json; charset=utf-8",
				errorBody:   string(errBytes),
			}
		}
		effectiveAPIKey = freshKey
		activeSecrets = append(activeSecrets, extraSecrets...)
	}

	// On-demand auto-start for Paragrav-managed Local AI (llama-server.exe) BEFORE
	// probing /props or dialing chat/completions.
	if isManagedLocal {
		if ensureFn := s.getEnsureLocalModel(); ensureFn != nil {
			if ensureErr := ensureFn(ctx, actualModelID); ensureErr != nil {
				if ctx.Err() != nil {
					return attemptResult{outcome: "COMMITTED_ERROR"}
				}
				errBytes, _ := marshalJSONNoEscape(map[string]any{
					"error": map[string]any{
						"message": "Local AI server failed to start: " + RedactSensitiveTokens(ensureErr.Error(), activeSecrets),
						"code":    http.StatusServiceUnavailable,
					},
				})
				return attemptResult{
					outcome:     "TERMINAL_ERROR",
					httpStatus:  http.StatusServiceUnavailable,
					contentType: "application/json; charset=utf-8",
					errorBody:   string(errBytes),
				}
			}
		}
	}

	reqHeaders := make(http.Header)
	setHTTPHeaderCaseInsensitive(reqHeaders, "Content-Type", "application/json; charset=utf-8")
	setHTTPHeaderCaseInsensitive(reqHeaders, "User-Agent", "Paragrav-Desktop-BYOK-Proxy/"+ProxyVersion)
	if isStream {
		setHTTPHeaderCaseInsensitive(reqHeaders, "Accept", "text/event-stream")
	} else {
		setHTTPHeaderCaseInsensitive(reqHeaders, "Accept", "application/json")
	}

	var targetURL string
	var outPayload map[string]any
	var buildErr error
	currentLocalCtxBudget := 0

	switch proto {
	case "commandcode":
		targetURL, buildErr = ResolveCommandCodeGenerateURL(cand.BaseURL)
		if buildErr == nil {
			outPayload = GeminiToCommandCodeRequest(innerGeminiReq, actualModelID, effectiveEffort)
			if effectiveAPIKey != "" {
				setHTTPHeaderCaseInsensitive(reqHeaders, "Authorization", "Bearer "+effectiveAPIKey)
			}
			setHTTPHeaderCaseInsensitive(reqHeaders, "User-Agent", "cli")
			setHTTPHeaderCaseInsensitive(reqHeaders, "x-command-code-version", CommandCodeCLIVersion)
			setHTTPHeaderCaseInsensitive(reqHeaders, "x-cli-environment", "production")
			setHTTPHeaderCaseInsensitive(reqHeaders, "x-cli-surface", "desktop")
			setHTTPHeaderCaseInsensitive(reqHeaders, "x-cli-surface-version", CommandCodeSurfaceVersion)
		}
	case "openai_responses":
		targetURL, buildErr = ResolveOpenAIResponsesURL(cand.BaseURL)
		if buildErr == nil {
			sessionKey := deriveConversationCacheSessionKey(innerGeminiReq)
			outPayload, buildErr = GeminiToOpenAIResponsesRequest(innerGeminiReq, actualModelID, effectiveEffort, sessionKey)
		}
		if buildErr == nil {
			setHTTPHeaderCaseInsensitive(reqHeaders, "Accept", "text/event-stream")
			if effectiveAPIKey != "" {
				setHTTPHeaderCaseInsensitive(reqHeaders, "Authorization", "Bearer "+effectiveAPIKey)
			}
		}
	case "genai":
		var safeGenAIModel string
		safeGenAIModel, buildErr = ValidateGenAIModelID(actualModelID)
		if buildErr == nil {
			targetURL, buildErr = ResolveGenAIURL(cand.BaseURL, safeGenAIModel, isStream)
		}
		if buildErr == nil {
			outPayload = ApplyGenAIThinkingEffortForModel(innerGeminiReq, effectiveEffort, actualModelID)
			if effectiveAPIKey != "" {
				setHTTPHeaderCaseInsensitive(reqHeaders, "x-goog-api-key", effectiveAPIKey)
			}
		}
	case "anthropic":
		targetURL, buildErr = ResolveAnthropicMessagesURL(cand.BaseURL)
		if buildErr == nil {
			outPayload, buildErr = GeminiToAnthropicRequest(innerGeminiReq, actualModelID, cand.RawJSON, isStream, effectiveEffort)
		}
		if buildErr == nil {
			setHTTPHeaderCaseInsensitive(reqHeaders, "anthropic-version", "2023-06-01")
			if effectiveAPIKey != "" {
				setHTTPHeaderCaseInsensitive(reqHeaders, "x-api-key", effectiveAPIKey)
				if !IsOfficialAnthropicURL(targetURL) {
					setHTTPHeaderCaseInsensitive(reqHeaders, "Authorization", "Bearer "+effectiveAPIKey)
				}
			}
		}
	default:
		targetURL, buildErr = ResolveOpenAIChatURL(cand.BaseURL, cand.ProviderID, proto)
		if buildErr == nil {
			outPayload, buildErr = GeminiToOpenAIRequestWithProfile(innerGeminiReq, actualModelID, cand.RawJSON, isStream, effectiveEffort, cand.ProviderID)
		}
		if buildErr == nil {
			SanitizeOpenAIMessages(outPayload)
			if !supportsImages {
				StripUnsupportedMediaForTextOnlyModel(outPayload)
			}
			if isLocal {
				configuredCtx := ResolveConfiguredLocalContextTokens(cand, actualModelID)
				currentLocalCtxBudget = QueryLiveLocalContextTokens(ctx, s.httpClient, cand.BaseURL, configuredCtx)
				ClampLocalMaxTokens(outPayload, cand, actualModelID, currentLocalCtxBudget)
				if compactLocal {
					CompactOpenAIRequestForLocal(outPayload, ResolveMaxLocalTools(cand), currentLocalCtxBudget)
				}
			}
			if effectiveAPIKey != "" {
				setHTTPHeaderCaseInsensitive(reqHeaders, "Authorization", "Bearer "+effectiveAPIKey)
				if cand.ProviderID == "openrouter" {
					setHTTPHeaderCaseInsensitive(reqHeaders, "HTTP-Referer", "https://paragrav.app")
					setHTTPHeaderCaseInsensitive(reqHeaders, "X-Title", "Paragrav Desktop BYOK Proxy")
				}
			}
		}
	}

	if buildErr == nil {
		_, buildErr = ValidateUpstreamURL(targetURL, selfPort)
	}
	if buildErr != nil {
		errObj := map[string]any{
			"error": map[string]any{
				"message": RedactSensitiveTokens(buildErr.Error(), activeSecrets),
				"code":    400,
			},
		}
		errBytes, _ := marshalJSONNoEscape(errObj)
		return attemptResult{
			outcome:     "TERMINAL_ERROR",
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   string(errBytes),
		}
	}

	if buildErr == nil && IsOpenCodeHost(targetURL) {
		sessionKey := deriveConversationCacheSessionKey(innerGeminiReq)
		ApplyOpenCodeCompatHeadersForSession(reqHeaders, effectiveAPIKey, sessionKey)
	}
	if buildErr == nil && outPayload != nil && proto != "anthropic" && proto != "genai" && proto != "commandcode" {
		if _, hasKey := outPayload["prompt_cache_key"]; !hasKey {
			if sessionKey := deriveConversationCacheSessionKey(innerGeminiReq); sessionKey != "" {
				if strings.EqualFold(cand.ProviderID, "openai") || strings.Contains(strings.ToLower(cand.BaseURL), "api.openai.com") {
					outPayload["prompt_cache_key"] = sessionKey[:32]
				}
			}
		}
	}
	for k, v := range sanitizedCustom {
		setHTTPHeaderCaseInsensitive(reqHeaders, k, v)
	}

	outBytes, err := marshalJSONNoEscape(outPayload)
	if err != nil {
		errBytes, _ := marshalJSONNoEscape(map[string]any{
			"error": map[string]any{
				"message": "Failed to serialize upstream request",
				"code":    400,
			},
		})
		return attemptResult{
			outcome:     "TERMINAL_ERROR",
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   string(errBytes),
		}
	}

	approxPromptTokens := EstimateApproxPromptTokens(innerGeminiReq)
	if isLocal && compactLocal && proto != "genai" && proto != "anthropic" {
		if est := estimateOpenAIPromptTokens(outPayload); est > 0 {
			approxPromptTokens = est
		}
	}
	timeout := generateReadTimeout
	if isStream {
		timeout = streamReadTimeout
	}

	maxLocalAttempts := 1
	if isLocal && proto != "genai" && proto != "anthropic" {
		maxLocalAttempts = 2
	}

	localOverflowRetried := false
	outputCapRetriesUsed := 0
	maxAttempts := maxLocalAttempts + 2

	var resp *http.Response
	var cancel context.CancelFunc
	var ce string

	for localAttempt := 0; localAttempt < maxAttempts; localAttempt++ {
		var openErr error
		resp, cancel, openErr = s.openHTTPRequest(ctx, targetURL, http.MethodPost, reqHeaders, outBytes, timeout, isStream)
		if openErr != nil {
			if ctx.Err() != nil {
				return attemptResult{outcome: "COMMITTED_ERROR"}
			}
			if isManagedLocal {
				errBytes, _ := marshalJSONNoEscape(map[string]any{
					"error": map[string]any{
						"message": "Local AI server unreachable: " + RedactSensitiveTokens(openErr.Error(), activeSecrets),
						"code":    http.StatusServiceUnavailable,
					},
				})
				return attemptResult{
					outcome:     "TERMINAL_ERROR",
					httpStatus:  http.StatusServiceUnavailable,
					contentType: "application/json; charset=utf-8",
					errorBody:   string(errBytes),
				}
			}
			decision := ClassifyNetworkFailure(openErr, cooldownMs, activeSecrets)
			return attemptResult{
				outcome:     "FAILOVER_RETRYABLE",
				decision:    &decision,
				httpStatus:  http.StatusBadGateway,
				contentType: "application/json; charset=utf-8",
			}
		}

		status := resp.StatusCode
		ce = resp.Header.Get("Content-Encoding")
		if status >= 200 && status < 300 {
			break
		}

		rawErr, readErr := readLimitedBody(resp.Body, MaxErrorBodyBytes)
		retryAfter := resp.Header.Get("Retry-After")
		_ = resp.Body.Close()
		cancel()

		var errBody string
		var decodeErr error
		if readErr == nil {
			var decoded []byte
			decoded, decodeErr = DecodeEncodedBuffer(rawErr, ce, MaxErrorBodyBytes)
			if decodeErr == nil {
				errBody = string(decoded)
			}
		} else {
			decodeErr = readErr
		}
		if decodeErr != nil {
			if ctx.Err() != nil {
				return attemptResult{outcome: "COMMITTED_ERROR"}
			}
			fallbackMsg := RedactSensitiveTokens(decodeErr.Error(), activeSecrets)
			if len(rawErr) > 0 && normalizeContentEncoding(ce) == "" {
				limit := len(rawErr)
				if limit > 4096 {
					limit = 4096
				}
				errBody = string(rawErr[:limit])
			} else {
				fb, _ := marshalJSONNoEscape(map[string]any{
					"error": map[string]any{
						"code":    status,
						"message": fmt.Sprintf("Upstream HTTP %d (%s)", status, fallbackMsg),
					},
				})
				errBody = string(fb)
			}
		}

		if !localOverflowRetried && localAttempt == 0 && maxLocalAttempts > 1 {
			if overflow := ParseContextOverflowError(status, errBody); overflow != nil {
				localOverflowRetried = true
				tighterCtx := ComputeTighterRetryContextBudget(overflow, currentLocalCtxBudget)
				s.logger.Warn(fmt.Sprintf(
					"Local model context overflow (n_ctx=%d, n_prompt=%d); retrying once with tighter budget %d",
					overflow.NCtx, overflow.NPromptTokens, tighterCtx,
				))
				currentLocalCtxBudget = tighterCtx
				ClampLocalMaxTokens(outPayload, cand, actualModelID, currentLocalCtxBudget)
				CompactOpenAIRequestForLocal(outPayload, ResolveMaxLocalTools(cand), currentLocalCtxBudget)
				// On adaptive overflow retry also tighten max_tokens to 1/4 of tighter budget
				// so llama-server has extra headroom and the retry request is strictly smaller.
				if tighterCap := tighterCtx / 4; tighterCap >= 128 {
					if mt, okMt := asInt(outPayload["max_tokens"]); !okMt || mt > tighterCap {
						outPayload["max_tokens"] = tighterCap
					}
				}
				reBytes, reErr := marshalJSONNoEscape(outPayload)
				if reErr == nil {
					outBytes = reBytes
					if est := estimateOpenAIPromptTokens(outPayload); est > 0 {
						approxPromptTokens = est
					}
					continue
				}
			}
		}

		if !isLocal && outputCapRetriesUsed < 2 {
			curCap := GetPayloadOutputTokenCap(proto, outPayload)
			if curCap <= 0 {
				curCap = DefaultCloudMaxOutputTokens
			}
			if newCap, okCap := ParseMaxOutputTokensLimitError(status, errBody, curCap); okCap {
				outputCapRetriesUsed++
				if s.outputLimits != nil {
					s.outputLimits.RecordCap(cand.ID, actualModelID, newCap)
				}
				if _, changed := ApplyPayloadOutputTokenCap(proto, outPayload, newCap); changed {
					if reBytes, reErr := marshalJSONNoEscape(outPayload); reErr == nil {
						outBytes = reBytes
						s.logger.Warn(fmt.Sprintf(
							"BYOK outbound max output tokens rejected by upstream (HTTP %d, %s/%s); retrying with %d (%d/2)",
							status, cand.ID, actualModelID, newCap, outputCapRetriesUsed,
						))
						continue
					}
				}
			}
		}

		decision := ClassifyHTTPFailure(status, errBody, retryAfter, cooldownMs, time.Now().UnixMilli(), activeSecrets)
		if decision.ShouldFailover && !isManagedLocal {
			return attemptResult{
				outcome:     "FAILOVER_RETRYABLE",
				decision:    &decision,
				httpStatus:  status,
				contentType: "application/json; charset=utf-8",
				errorBody:   RedactSensitiveTokens(errBody, activeSecrets),
				retryAfter:  retryAfter,
			}
		}
		return attemptResult{
			outcome:     "TERMINAL_ERROR",
			httpStatus:  status,
			contentType: "application/json; charset=utf-8",
			errorBody:   RedactSensitiveTokens(errBody, activeSecrets),
		}
	}
	if resp == nil {
		return attemptResult{
			outcome:     "TERMINAL_ERROR",
			httpStatus:  http.StatusBadGateway,
			contentType: "application/json; charset=utf-8",
			errorBody:   `{"error":{"message":"Upstream returned no response","code":502}}`,
		}
	}
	defer cancel()
	defer resp.Body.Close()

	decodedStream, decErr := NewDecodedReadCloser(resp.Body, ce, s.maxRequestBodyBytes)
	if decErr != nil {
		if ctx.Err() != nil {
			return attemptResult{outcome: "COMMITTED_ERROR"}
		}
		decision := ClassifyNetworkFailure(decErr, cooldownMs, activeSecrets)
		return attemptResult{
			outcome:     "FAILOVER_RETRYABLE",
			decision:    &decision,
			httpStatus:  http.StatusBadGateway,
			contentType: "application/json; charset=utf-8",
		}
	}
	defer decodedStream.Close()

	if isStream {
		hdr := w.Header()
		hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
		hdr.Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher, hasFlusher := w.(http.Flusher)
		if hasFlusher {
			flusher.Flush()
		}

		var frameBuf bytes.Buffer
		emit := func(wrapperObj map[string]any) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lineBytes, mErr := marshalJSONNoEscape(wrapperObj)
			if mErr != nil {
				return mErr
			}
			frameBuf.Reset()
			frameBuf.Grow(len(lineBytes) + 8)
			frameBuf.WriteString("data: ")
			frameBuf.Write(lineBytes)
			frameBuf.WriteString("\n\n")
			if _, wErr := w.Write(frameBuf.Bytes()); wErr != nil {
				return wErr
			}
			if hasFlusher {
				flusher.Flush()
			}
			return nil
		}

		streamOpts := StreamOptions{
			ApproxPromptTokens: approxPromptTokens,
			MaxLineBytes:       MaxSSELineBytes,
		}
		var streamErr error
		switch proto {
		case "commandcode":
			streamErr = StreamCommandCodeNDJSONToCloudCode(decodedStream, emit, streamOpts)
		case "openai_responses":
			streamErr = StreamOpenAIResponsesToGemini(decodedStream, emit, streamOpts)
		case "genai":
			streamErr = WrapGenAISSEToCloudCode(decodedStream, emit, streamOpts)
		case "anthropic":
			streamErr = StreamAnthropicSSEToCloudCode(decodedStream, emit, streamOpts)
		default:
			streamErr = StreamOpenAISSEToCloudCode(decodedStream, emit, streamOpts)
		}
		if streamErr != nil {
			if ctx.Err() == nil {
				decision := ClassifyNetworkFailure(streamErr, cooldownMs, activeSecrets)
				if s.health != nil {
					s.health.RecordFailure(cand.ID, decision, time.Now().UnixMilli())
				}
				panic(http.ErrAbortHandler)
			}
			return attemptResult{outcome: "COMMITTED_ERROR"}
		}
		return attemptResult{outcome: "SUCCEEDED", httpStatus: http.StatusOK}
	}

	bodyBuf, readErr := readLimitedBody(decodedStream, s.maxRequestBodyBytes)
	if readErr != nil {
		if ctx.Err() != nil {
			return attemptResult{outcome: "COMMITTED_ERROR"}
		}
		decision := ClassifyNetworkFailure(readErr, cooldownMs, activeSecrets)
		return attemptResult{
			outcome:     "FAILOVER_RETRYABLE",
			decision:    &decision,
			httpStatus:  http.StatusBadGateway,
			contentType: "application/json; charset=utf-8",
		}
	}

	if proto == "commandcode" {
		ccObj, convErr := ConvertCommandCodeNDJSONToCloudCode(bodyBuf, approxPromptTokens)
		if convErr != nil {
			decision := ClassifyNetworkFailure(convErr, cooldownMs, activeSecrets)
			return attemptResult{
				outcome:     "FAILOVER_RETRYABLE",
				decision:    &decision,
				httpStatus:  http.StatusBadGateway,
				contentType: "application/json; charset=utf-8",
			}
		}
		writeJSONResponse(w, http.StatusOK, ccObj, nil)
		return attemptResult{outcome: "SUCCEEDED", httpStatus: http.StatusOK}
	}
	if proto == "openai_responses" {
		streamOpts := StreamOptions{
			ApproxPromptTokens: approxPromptTokens,
			MaxLineBytes:       MaxSSELineBytes,
		}
		ccObj, convErr := CollectOpenAIResponsesToGemini(bytes.NewReader(bodyBuf), streamOpts)
		if convErr != nil {
			decision := ClassifyNetworkFailure(convErr, cooldownMs, activeSecrets)
			return attemptResult{
				outcome:     "FAILOVER_RETRYABLE",
				decision:    &decision,
				httpStatus:  http.StatusBadGateway,
				contentType: "application/json; charset=utf-8",
			}
		}
		writeJSONResponse(w, http.StatusOK, ccObj, nil)
		return attemptResult{outcome: "SUCCEEDED", httpStatus: http.StatusOK}
	}

	var parsed map[string]any
	trimmed := bytes.TrimSpace(bodyBuf)
	if len(trimmed) == 0 {
		parsed = map[string]any{}
	} else if err := json.Unmarshal(trimmed, &parsed); err != nil {
		decision := ClassifyNetworkFailure(err, cooldownMs, activeSecrets)
		return attemptResult{
			outcome:     "FAILOVER_RETRYABLE",
			decision:    &decision,
			httpStatus:  http.StatusBadGateway,
			contentType: "application/json; charset=utf-8",
		}
	}
	if msg := ExtractProviderJSONError(parsed); msg != "" {
		decision := ClassifyNetworkFailure(errors.New(msg), cooldownMs, activeSecrets)
		return attemptResult{
			outcome:     "FAILOVER_RETRYABLE",
			decision:    &decision,
			httpStatus:  http.StatusBadGateway,
			contentType: "application/json; charset=utf-8",
		}
	}

	var ccObj map[string]any
	switch proto {
	case "genai":
		ccObj = map[string]any{"response": parsed}
	case "anthropic":
		ccObj = ConvertAnthropicJSONToCloudCode(parsed, approxPromptTokens)
	default:
		ccObj = ConvertOpenAIJSONToCloudCode(parsed, approxPromptTokens)
	}
	writeJSONResponse(w, http.StatusOK, ccObj, nil)
	return attemptResult{outcome: "SUCCEEDED", httpStatus: http.StatusOK}
}

func (s *HybridProxyServer) setupErrorText() string {
	if s.serviceName == ServiceRemote {
		return ByokRemoteSetupError
	}
	return ByokSetupError
}

func (s *HybridProxyServer) proxyByokInference(
	ctx context.Context,
	byokModelKey string,
	cloudCodeReq map[string]any,
	isStream bool,
	isTitleReq bool,
	w http.ResponseWriter,
) {
	preferredProfileID, baseModelID, ok := ParseByokModelKey(byokModelKey)
	if !ok {
		writeHTTPJSONError(w, http.StatusBadRequest, fmt.Sprintf("Invalid BYOK model key: %s", byokModelKey), nil)
		return
	}
	if !IsValidModelID(baseModelID, true) {
		writeHTTPJSONError(w, http.StatusBadRequest, fmt.Sprintf("Invalid BYOK model ID: %s", baseModelID), nil)
		return
	}

	cfg, _, _ := s.GetState()
	if !asBool(cfg["enabled"], false) {
		writeHTTPJSONError(w, http.StatusForbidden, "Custom BYOK providers are currently disabled", nil)
		return
	}
	allSpecs := ExtractSpecs(cfg)
	activeProfileID := asString(cfg["activeProfileId"])
	autoFailover := asBool(cfg["autoFailover"], true)
	cooldownSec, okCd := asInt(cfg["failoverCooldownSeconds"])
	if !okCd || cooldownSec <= 0 {
		cooldownSec = DefaultCooldownSeconds
	}
	if cooldownSec < 30 {
		cooldownSec = 30
	}
	cooldownMs := int64(cooldownSec) * 1000

	nowMs := time.Now().UnixMilli()
	usable := FilterUsableSpecs(allSpecs)
	chain := BuildCandidateChain(allSpecs, activeProfileID, preferredProfileID, "", autoFailover, s.health, nowMs)

	if len(chain) == 0 {
		errStatus := http.StatusTooManyRequests
		if len(usable) == 0 {
			errStatus = http.StatusBadRequest
		}
		writeHTTPJSONError(w, errStatus, BuildExhaustedPoolErrorMessage(usable, s.health, nowMs, s.setupErrorText()), nil)
		return
	}

	innerGeminiReq := cloudCodeReq
	if inner, ok := cloudCodeReq["request"].(map[string]any); ok && inner != nil {
		innerGeminiReq = inner
	}
	if loopInfo := DetectRepeatedInvalidToolCallLoop(innerGeminiReq, MaxConsecutiveInvalidToolLoops); loopInfo != nil {
		s.logger.Warn(fmt.Sprintf(
			"BYOK loop guard aborted repeated invalid tool call %q (%dx consecutive) on model=%s",
			loopInfo.ToolName, loopInfo.ConsecutiveCount, byokModelKey,
		))
		writeHTTPJSONError(
			w,
			http.StatusBadRequest,
			fmt.Sprintf(
				"BYOK loop guard stopped repeated invalid tool call '%s' (%d consecutive identical failures). Last error: %s. Switch executor model, run /compact, or start a new conversation.",
				loopInfo.ToolName, loopInfo.ConsecutiveCount, loopInfo.ErrorSnippet,
			),
			nil,
		)
		return
	}

	primary := chain[0]
	configuredActive := findSpecByID(allSpecs, activeProfileID)
	expectedPrimaryID := activeProfileID
	if preferredProfileID != "" && preferredProfileID != AutoProfileID {
		expectedPrimaryID = preferredProfileID
	}
	expectedPrimarySpec := findSpecByID(allSpecs, expectedPrimaryID)
	if expectedPrimarySpec == nil {
		expectedPrimarySpec = configuredActive
	}
	originProviderID := primary.ProviderID
	if expectedPrimarySpec != nil && expectedPrimarySpec.ProviderID != "" {
		originProviderID = expectedPrimarySpec.ProviderID
	}
	// Reject invalid GenAI model IDs (e.g. containing '/') upfront only when the request
	// directly targeted a GenAI profile; when failing over from a non-GenAI origin such as
	// OpenRouter (`anthropic/claude-sonnet-4`), allow ResolveModelForProfile to remap it.
	if (expectedPrimarySpec == nil || expectedPrimarySpec.WireProtocol == "genai") &&
		primary.WireProtocol == "genai" && !IsValidModelID(baseModelID, false) {
		writeHTTPJSONError(w, http.StatusBadRequest, fmt.Sprintf("Invalid GenAI model ID: %s", baseModelID), nil)
		return
	}

	requestedEffort := ParseByokModelEffort(byokModelKey)
	requestedIsReasoning := (requestedEffort != "" && requestedEffort != "none") || IsReasoningModelID(baseModelID)

	var failureParts []string
	lastReason := ""
	lastStatus := http.StatusBadGateway

	for i := range chain {
		cand := &chain[i]
		actualModelID := ResolveModelForProfile(cand, baseModelID, originProviderID, requestedIsReasoning)
		candEfforts, hasEfforts := FindModelSupportedEfforts(cand, actualModelID)
		effectiveEffort := ClampEffortForSupported(requestedEffort, candEfforts, hasEfforts)
		attemptGeminiReq := innerGeminiReq
		var titleFallbackModels []string
		if isTitleReq {
			// Title generation is a tiny 2-4 word utility call: prefer a cheaper enabled
			// model in the same profile, disable reasoning tokens, and cap maxOutputTokens.
			if cheaperModel := PickCheaperTitleModel(cand, actualModelID); cheaperModel != "" {
				titleFallbackModels = []string{actualModelID}
				actualModelID = cheaperModel
				candEfforts, hasEfforts = FindModelSupportedEfforts(cand, actualModelID)
			}
			if len(candEfforts) > 0 {
				effectiveEffort = ClampEffortForSupported("none", candEfforts, hasEfforts)
			} else {
				effectiveEffort = ""
			}
			attemptGeminiReq = capTitleGenMaxOutputTokens(innerGeminiReq, 512)
			if effectiveEffort != "" && effectiveEffort != "none" {
				// If the chosen title model cannot disable reasoning, give enough output
				// headroom so thinking does not consume the full title budget.
				attemptGeminiReq = capTitleGenMaxOutputTokens(innerGeminiReq, 2048)
			}
		}
		if !isTitleReq && !IsLocalProfile(cand) {
			if isOutRetry, retriesLeft := DetectOutputTokenLimitRetry(innerGeminiReq); isOutRetry {
				effectiveEffort = StepDownEffortForOutputRetry(effectiveEffort, retriesLeft, candEfforts, hasEfforts)
				attemptGeminiReq = ApplyOutputLimitRecoveryReminder(attemptGeminiReq)
				s.logger.Warn(fmt.Sprintf(
					"BYOK output-limit retry detected (retries remaining=%d) on model=%s; stepping down effort to %q and injecting recovery guidance",
					retriesLeft, actualModelID, effectiveEffort,
				))
			}
			learnedCap := 0
			if s.outputLimits != nil {
				learnedCap = s.outputLimits.Get(cand.ID, actualModelID)
			}
			if effMaxOut := ResolveEffectiveOutboundMaxTokens(cand, actualModelID, attemptGeminiReq, learnedCap); effMaxOut > 0 {
				attemptGeminiReq = ApplyOutboundMaxOutputTokens(attemptGeminiReq, effMaxOut)
			}
		}

		poolName := "byok"
		if IsLocalProfile(cand) {
			poolName = "local"
		}
		acctLabel := cand.Name
		if acctLabel == "" {
			acctLabel = cand.ProviderID
		}
		telW := newTelemetryCaptureWriter(w, s.telemetry, isStream)
		traceTiming := newHTTPTraceTiming()
		tracedCtx := withTraceTiming(ctx, traceTiming)
		attempt := func() attemptResult {
			finalized := false
			isHybrid := isOrchestratorModelKey(byokModelKey)
			defer func() {
				if !finalized {
					telW.dnsAuthMs = traceTiming.dnsAuthMs()
					telW.uploadQueueMs = traceTiming.uploadQueueMs()
					telW.finalize(TelemetryRecord{
						ModelID:      actualModelID,
						ModelLabel:   actualModelID,
						Provider:     cand.ProviderID,
						AccountID:    poolName + ":" + cand.ID,
						AccountLabel: acctLabel,
						Pool:         poolName,
						IsHybrid:     isHybrid,
						Status:       http.StatusBadGateway,
						RetryCount:   i,
						ErrorSnippet: "stream aborted before completion",
					})
				}
			}()
			res := s.executeByokAttempt(tracedCtx, cand, actualModelID, effectiveEffort, attemptGeminiReq, isStream, cooldownMs, telW)
			// Bounded title-gen fallback: if a cheaper sibling model failed before committing
			// bytes on this profile, retry once with the original selected model.
			if isTitleReq && !telW.wroteHead && res.outcome == "TERMINAL_ERROR" && len(titleFallbackModels) > 0 {
				fbModel := titleFallbackModels[0]
				fbEfforts, fbHas := FindModelSupportedEfforts(cand, fbModel)
				fbEffort := ""
				if len(fbEfforts) > 0 {
					fbEffort = ClampEffortForSupported("none", fbEfforts, fbHas)
				}
				res = s.executeByokAttempt(tracedCtx, cand, fbModel, fbEffort, attemptGeminiReq, isStream, cooldownMs, telW)
				if res.outcome == "SUCCEEDED" {
					actualModelID = fbModel
					effectiveEffort = fbEffort
				}
			}
			// Retry transient 5xx/529/429 once on primary before failing over to a secondary
			// profile, preserving prompt cache warmth instead of paying full cold prefill.
			if !telW.wroteHead && isTransientRetryableAttempt(res) && (i == len(chain)-1 || (i == 0 && res.httpStatus == 529 || i == 0 && res.httpStatus >= 500 && res.httpStatus <= 504 && len(chain) > 1)) {
				backoff := computeTransientRetryBackoff(res)
				if ctx.Err() == nil {
					timer := time.NewTimer(backoff)
					select {
					case <-ctx.Done():
						timer.Stop()
					case <-timer.C:
						if ctx.Err() == nil {
							res = s.executeByokAttempt(tracedCtx, cand, actualModelID, effectiveEffort, attemptGeminiReq, isStream, cooldownMs, telW)
						}
					}
				}
			}
			errSnip := ""
			if res.outcome != "SUCCEEDED" {
				if res.decision != nil && res.decision.ShortReason != "" {
					errSnip = res.decision.ShortReason
				} else if res.errorBody != "" {
					errSnip = res.errorBody
				}
			}
			recStatus := res.httpStatus
			if res.outcome == "SUCCEEDED" {
				recStatus = http.StatusOK
			}
			finalized = true
			telW.dnsAuthMs = traceTiming.dnsAuthMs()
			telW.uploadQueueMs = traceTiming.uploadQueueMs()
			telW.finalize(TelemetryRecord{
				ModelID:       actualModelID,
				ModelLabel:    actualModelID,
				Provider:      cand.ProviderID,
				AccountID:     poolName + ":" + cand.ID,
				AccountLabel:  acctLabel,
				Pool:          poolName,
				IsHybrid:      isHybrid,
				Status:        recStatus,
				DNSAuthMs:     traceTiming.dnsAuthMs(),
				UploadQueueMs: traceTiming.uploadQueueMs(),
				RetryCount:    i,
				ErrorSnippet:  errSnip,
			})
			return res
		}()

		switch attempt.outcome {
		case "SUCCEEDED":
			s.health.RecordSuccess(cand.ID, time.Now().UnixMilli())
			if i > 0 || (expectedPrimaryID != "" && cand.ID != expectedPrimaryID) {
				fromSpec := expectedPrimarySpec
				if i > 0 {
					fromSpec = &primary
				}
				reason := lastReason
				if reason == "" {
					reason = "Previous active profile exhausted/blocked"
				}
				fromID := ""
				fromName := "previous"
				if fromSpec != nil {
					fromID = fromSpec.ID
					fromName = fromSpec.Name
				}
				s.health.RecordSwitchEvent(SwitchEvent{
					TimestampMs: time.Now().UnixMilli(),
					FromID:      fromID,
					FromName:    fromName,
					ToID:        cand.ID,
					ToName:      cand.Name,
					Reason:      reason,
					ModelUsed:   actualModelID,
				})
				s.logger.Info(RedactSecrets(fmt.Sprintf("BYOK failover: %s -> %s (%s): %s", fromName, cand.Name, actualModelID, reason)))
			}
			return

		case "COMMITTED_ERROR":
			return

		case "TERMINAL_ERROR":
			ct := attempt.contentType
			if ct == "" {
				ct = "application/json; charset=utf-8"
			}
			bodyBytes := []byte(attempt.errorBody)
			hdr := w.Header()
			hdr.Set("Content-Type", ct)
			hdr.Set("Content-Length", fmt.Sprintf("%d", len(bodyBytes)))
			w.WriteHeader(attempt.httpStatus)
			_, _ = w.Write(bodyBytes)
			return

		default:
			if attempt.decision != nil {
				s.health.RecordFailure(cand.ID, *attempt.decision, time.Now().UnixMilli())
				lastReason = attempt.decision.ShortReason
				if attempt.decision.Category == StatusExhausted || attempt.decision.Category == StatusAuthError {
					s.logger.Warn(RedactSecrets(fmt.Sprintf("Profile %q marked %s: %s", cand.Name, attempt.decision.Category, lastReason)))
				}
			} else {
				lastReason = fmt.Sprintf("HTTP %d", attempt.httpStatus)
			}
			if attempt.httpStatus > 0 {
				lastStatus = attempt.httpStatus
			}
			failureParts = append(failureParts, fmt.Sprintf("%s: %s", cand.Name, lastReason))
		}
	}

	writeHTTPJSONError(
		w,
		lastStatus,
		RedactSecrets(fmt.Sprintf("All %d BYOK profile(s) failed: %s", len(chain), strings.Join(failureParts, "; "))),
		nil,
	)
}

func normalizeByokModelKey(rawModel string) string {
	m := strings.TrimSpace(rawModel)
	idx := strings.Index(m, ByokModelPrefix)
	if idx == 0 || (idx > 0 && m[idx-1] == '/') {
		return m[idx:]
	}
	return m
}

func (s *HybridProxyServer) resolveFallbackByokKeyFromConfig() string {
	cfg, _, _ := s.GetState()
	if cfg == nil {
		return ""
	}
	multiMode := asBool(cfg["multiProviderMode"], false) || asString(cfg["activeProvider"]) == "multi"
	profiles := GetUsableProfilesForHybrid(cfg, s.health, time.Now().UnixMilli())
	for i := range profiles {
		spec := &profiles[i]
		if len(spec.EnabledModelIDs) == 0 {
			continue
		}
		targetPID := AutoProfileID
		if multiMode {
			targetPID = spec.ID
		}
		return MakeByokModelKey(targetPID, spec.EnabledModelIDs[0], "")
	}
	return ""
}

func (s *HybridProxyServer) estimateCountTokensForByokModel(modelKey string, innerMap map[string]any, fallbackTarget any) int {
	if preferredProfileID, baseModelID, ok := ParseByokModelKey(modelKey); ok {
		cfg, _, _ := s.GetState()
		allSpecs := ExtractSpecs(cfg)
		activeProfileID := asString(cfg["activeProfileId"])
		autoFailover := asBool(cfg["autoFailover"], true)
		chain := BuildCandidateChain(allSpecs, activeProfileID, preferredProfileID, "", autoFailover, s.health, time.Now().UnixMilli())
		if len(chain) > 0 {
			primary := &chain[0]
			if IsLocalProfile(primary) && ShouldCompactLocalPrompt(primary) {
				actualModelID := ResolveModelForProfile(primary, baseModelID, primary.ProviderID, IsReasoningModelID(baseModelID))
				localCtx := ResolveConfiguredLocalContextTokens(primary, actualModelID)
				return EstimateCompactedLocalGeminiTokens(innerMap, localCtx)
			}
		}
	}
	return EstimateApproxPromptTokens(fallbackTarget)
}

func (s *HybridProxyServer) handleModelInference(
	ctx context.Context,
	r *http.Request,
	w http.ResponseWriter,
	subPath string,
	plainBodyBuf []byte,
) error {
	reqJSON := map[string]any{}
	if trimmed := bytes.TrimSpace(plainBodyBuf); len(trimmed) > 0 {
		_ = json.Unmarshal(trimmed, &reqJSON)
		if reqJSON == nil {
			reqJSON = map[string]any{}
		}
	}

	isTitleReq := false
	if !strings.HasPrefix(subPath, "/v1internal:countTokens") {
		if rewrittenTitleReq, ok := RewriteConversationTitleRequest(reqJSON); ok {
			reqJSON = rewrittenTitleReq
			isTitleReq = true
			if rewritten, err := marshalJSONNoEscape(reqJSON); err == nil {
				plainBodyBuf = rewritten
			}
		}
	}

	s.stateMu.Lock()
	hasNativeOrch := s.runtimeState.HasNativeEnabledOrchestrator
	synthFallback := s.runtimeState.SyntheticOrchestratorFallbackModel
	s.stateMu.Unlock()

	model := normalizeByokModelKey(asString(reqJSON["model"]))
	if model == ByokOrchestratorModelID || (!hasNativeOrch && model == "gemini-pro-orchestrator") {
		if synthFallback != "" {
			model = synthFallback
			if !strings.HasPrefix(model, ByokModelPrefix) {
				reqJSON["model"] = model
				if rewritten, err := marshalJSONNoEscape(reqJSON); err == nil {
					plainBodyBuf = rewritten
				}
			}
		}
	}

	placeholderSlot := ParsePlaceholderSlot(model)
	if placeholderSlot == ByokOrchestratorSlot {
		if synthFallback != "" {
			model = synthFallback
			if !strings.HasPrefix(model, ByokModelPrefix) {
				reqJSON["model"] = model
				if rewritten, err := marshalJSONNoEscape(reqJSON); err == nil {
					plainBodyBuf = rewritten
				}
			}
		} else {
			model = ByokOrchestratorModelID
		}
	} else if placeholderSlot >= 0 {
		placeholderKey, found := s.resolvePlaceholderSlotFromState(model)
		if !found {
			writeHTTPJSONError(
				w,
				http.StatusBadRequest,
				fmt.Sprintf("Unknown BYOK model slot %s. Re-select the model in the Model Picker.", model),
				nil,
			)
			return nil
		}
		model = placeholderKey
	}

	model = normalizeByokModelKey(model)
	if model == ByokOrchestratorModelID {
		fallbackByok := s.resolveFallbackByokKeyFromConfig()
		if fallbackByok != "" {
			model = fallbackByok
		} else {
			writeHTTPJSONError(
				w,
				http.StatusBadRequest,
				"Hybrid Orchestrator has no active fallback model. Refresh models or re-select a model in the Model Picker.",
				nil,
			)
			return nil
		}
	}

	if strings.HasPrefix(model, ByokModelPrefix) {
		if strings.HasPrefix(subPath, "/v1internal:countTokens") {
			target := any(reqJSON)
			innerMap := reqJSON
			if inner, ok := reqJSON["request"].(map[string]any); ok && inner != nil {
				target = inner
				innerMap = inner
			}
			approxTokens := s.estimateCountTokensForByokModel(model, innerMap, target)
			if approxTokens < 1 {
				approxTokens = 1
			}
			writeJSONResponse(w, http.StatusOK, map[string]any{"totalTokens": approxTokens}, nil)
			return nil
		}
		isStream := strings.Contains(subPath, "streamGenerateContent")
		outWriter := w
		if isTitleReq {
			tw := NewTitleSanitizingResponseWriter(w, isStream, MaxConversationTitleRunes)
			defer tw.Finish()
			outWriter = tw
		}
		s.proxyByokInference(ctx, model, reqJSON, isStream, isTitleReq, outWriter)
		return nil
	}

	outW := w
	if isTitleReq {
		tw := NewTitleSanitizingResponseWriter(w, isStreamingPath(subPath), MaxConversationTitleRunes)
		defer tw.Finish()
		outW = tw
	} else if isOutRetry, _ := DetectOutputTokenLimitRetry(reqJSON); isOutRetry {
		reqJSON = ApplyOutputLimitRecoveryReminder(reqJSON)
		if rewritten, err := marshalJSONNoEscape(reqJSON); err == nil {
			plainBodyBuf = rewritten
		}
	}
	return s.forwardToGoogleUpstream(ctx, r, outW, subPath, plainBodyBuf, model)
}

func (s *HybridProxyServer) handleHealth(w http.ResponseWriter) {
	cfg, slotMap, configHash := s.GetState()
	allSpecs := ExtractSpecs(cfg)
	usable := FilterUsableSpecs(allSpecs)
	nowMs := time.Now().UnixMilli()
	entries, _ := BuildActiveByokEntries(cfg, slotMap, s.health, nowMs)
	activePort := s.BoundPort()
	hostDisplay := s.host
	if hostDisplay == "::1" {
		hostDisplay = "[::1]"
	}

	resolvedCfgPath := ""
	if s.configPath != "" {
		if abs, err := filepath.Abs(s.configPath); err == nil {
			resolvedCfgPath = abs
		} else {
			resolvedCfgPath = s.configPath
		}
	}

	sanitizedHosts := make([]string, len(s.cloudCodeHosts))
	for i, h := range s.cloudCodeHosts {
		sanitizedHosts[i] = SanitizeURLForDisplay(h)
	}

	activeProfileID := asString(cfg["activeProfileId"])
	resp := HealthResponse{
		OK:                true,
		Service:           s.serviceName,
		Version:           ProxyVersion,
		PID:               os.Getpid(),
		Listen:            fmt.Sprintf("http://%s:%d", hostDisplay, activePort),
		CloudCodeURL:      BuildAuthenticatedCloudCodeURL(s.host, activePort, s.authToken),
		ConfigPath:        resolvedCfgPath,
		ConfigHash:        configHash,
		ByokEnabled:       asBool(cfg["enabled"], false),
		UsableProfiles:    len(usable),
		TotalProfiles:     len(allSpecs),
		ActiveProfileID:   activeProfileID,
		MultiProviderMode: asBool(cfg["multiProviderMode"], false),
		ModelCount:        len(entries),
		InjectedSlotCount: len(entries),
		UpstreamHosts:     sanitizedHosts,
		Health:            s.health.ToStatusJSON(nowMs, activeProfileID),
	}
	writeJSONResponse(w, http.StatusOK, resp, nil)
}

type trackingResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (tw *trackingResponseWriter) WriteHeader(code int) {
	tw.wroteHeader = true
	tw.ResponseWriter.WriteHeader(code)
}

func (tw *trackingResponseWriter) Write(b []byte) (int, error) {
	tw.wroteHeader = true
	return tw.ResponseWriter.Write(b)
}

func (tw *trackingResponseWriter) Flush() {
	if fl, ok := tw.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (tw *trackingResponseWriter) Unwrap() http.ResponseWriter {
	return tw.ResponseWriter
}

func (s *HybridProxyServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	tw := &trackingResponseWriter{ResponseWriter: w}
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(http.ErrAbortHandler)
			}
			s.logger.Warn(fmt.Sprintf("Recovered panic in BYOK proxy handler: %s", RedactSecrets(fmt.Sprint(rec))))
			if !tw.wroteHeader {
				writeHTTPJSONError(tw, http.StatusInternalServerError, "Internal proxy error", nil)
			} else {
				panic(http.ErrAbortHandler)
			}
		}
	}()
	w = tw

	if r == nil || r.URL == nil {
		writeHTTPJSONError(w, http.StatusBadRequest, "Invalid HTTP request", nil)
		return
	}

	ctx, cancel := s.requestContext(r)
	defer cancel()

	pathname := r.URL.Path
	if pathname == "" {
		pathname = "/"
	}

	sec := ValidateIncomingRequestSecurity(r, pathname)
	if !sec.OK {
		writeHTTPJSONError(w, sec.Status, sec.Message, nil)
		return
	}

	strippedPath, authed := AuthorizeSidecarRequest(r, s.authToken)
	if !authed {
		writeHTTPJSONError(w, http.StatusUnauthorized, "Unauthorized", nil)
		return
	}
	if strippedPath != pathname {
		cloned := r.Clone(r.Context())
		u := *r.URL
		u.Path = strippedPath
		if r.URL.RawPath != "" {
			u.RawPath = strippedPath
		}
		cloned.URL = &u
		r = cloned
		pathname = strippedPath
	}

	if pathname == "/health" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			return
		}
		s.handleHealth(w)
		return
	}

	if pathname == "/telemetry" && r.Method == http.MethodGet {
		qv := r.URL.Query()
		if qv.Get("raw") == "1" || strings.EqualFold(qv.Get("raw"), "true") {
			writeJSONResponse(w, http.StatusOK, s.telemetry.RawSnapshot(), nil)
			return
		}
		limitVal := 0
		if rawLimit := strings.TrimSpace(qv.Get("limit")); rawLimit != "" {
			if parsedLimit, perr := strconv.Atoi(rawLimit); perr == nil {
				limitVal = parsedLimit
			}
		}
		snap := s.telemetry.Query(TelemetryQuery{
			Range:   qv.Get("range"),
			Model:   qv.Get("model"),
			Account: qv.Get("account"),
			Status:  qv.Get("status"),
			SLOMode: qv.Get("sloMode"),
			Limit:   limitVal,
		})
		writeJSONResponse(w, http.StatusOK, snap, nil)
		return
	}

	if pathname == "/telemetry/reset" && r.Method == http.MethodPost {
		s.telemetry.Reset()
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true}, nil)
		return
	}

	if pathname != "/cloudcode" && !strings.HasPrefix(pathname, "/cloudcode/") {
		writeHTTPJSONError(w, http.StatusNotFound, "Not found. Use /health, /telemetry, or /cloudcode/*", nil)
		return
	}

	escapedPath := r.URL.EscapedPath()
	var rawSubPath string
	if escapedPath == "/cloudcode" || strings.HasPrefix(escapedPath, "/cloudcode/") {
		rawSubPath = strings.TrimPrefix(escapedPath, "/cloudcode")
	} else {
		rawSubPath = strings.TrimPrefix(pathname, "/cloudcode")
	}
	if rawSubPath == "" {
		rawSubPath = "/"
	}
	if r.URL.RawQuery != "" {
		rawSubPath += "?" + r.URL.RawQuery
	}
	subPath := StripProxyEpochPrefix(rawSubPath)
	if subPath == "" {
		subPath = "/"
	}

	incomingCE := r.Header.Get("Content-Encoding")
	if incomingCE != "" && !IsSupportedContentEncoding(incomingCE) {
		writeHTTPJSONError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("Unsupported Content-Encoding: %s", incomingCE), nil)
		return
	}

	rawBody, err := readLimitedBody(r.Body, s.maxRequestBodyBytes)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		safeMsg := RedactSecrets(err.Error())
		if errors.Is(err, ErrBodyTooLarge) {
			s.logger.Warn(fmt.Sprintf("Payload too large on %s: %s", pathname, safeMsg))
			writeHTTPJSONError(w, http.StatusRequestEntityTooLarge, "Payload too large: "+safeMsg, map[string]string{"Connection": "close"})
			return
		}
		s.logger.Warn(fmt.Sprintf("Failed reading body on %s: %s", pathname, safeMsg))
		writeHTTPJSONError(w, http.StatusBadRequest, safeMsg, nil)
		return
	}

	plainBody, err := DecodeEncodedBuffer(rawBody, incomingCE, s.maxRequestBodyBytes)
	if err != nil {
		safeMsg := RedactSecrets(err.Error())
		if errors.Is(err, ErrBodyTooLarge) {
			s.logger.Warn(fmt.Sprintf("Payload too large on %s: %s", pathname, safeMsg))
			writeHTTPJSONError(w, http.StatusRequestEntityTooLarge, "Payload too large: "+safeMsg, map[string]string{"Connection": "close"})
			return
		}
		s.logger.Warn(fmt.Sprintf("Rejected request on %s (400): %s", pathname, safeMsg))
		writeHTTPJSONError(w, http.StatusBadRequest, safeMsg, nil)
		return
	}

	var routeErr error
	switch {
	case strings.HasPrefix(subPath, "/v1internal:fetchAvailableModels"):
		routeErr = s.handleFetchAvailableModels(ctx, r, w, subPath, plainBody)
	case strings.HasPrefix(subPath, "/v1internal:streamGenerateContent"),
		strings.HasPrefix(subPath, "/v1internal:generateContent"),
		strings.HasPrefix(subPath, "/v1internal:countTokens"):
		routeErr = s.handleModelInference(ctx, r, w, subPath, plainBody)
	default:
		routeErr = s.forwardToGoogleUpstream(ctx, r, w, subPath, plainBody)
	}

	if routeErr != nil {
		if ctx.Err() != nil {
			return
		}
		safeMsg := RedactSecrets(routeErr.Error())
		if errors.Is(routeErr, ErrBodyTooLarge) {
			s.logger.Warn(fmt.Sprintf("Payload too large on %s: %s", pathname, safeMsg))
			writeHTTPJSONError(w, http.StatusRequestEntityTooLarge, "Payload too large: "+safeMsg, map[string]string{"Connection": "close"})
			return
		}
		if errors.Is(routeErr, ErrInvalidUpstreamURL) {
			s.logger.Warn(fmt.Sprintf("Rejected request on %s (400): %s", pathname, safeMsg))
			writeHTTPJSONError(w, http.StatusBadRequest, safeMsg, nil)
			return
		}
		s.logger.Warn(fmt.Sprintf("Proxy error on %s: %s", pathname, safeMsg))
		writeHTTPJSONError(w, http.StatusBadGateway, "CloudCode proxy error: "+safeMsg, nil)
	}
}

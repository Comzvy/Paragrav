package gateway

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

const (
	// DefaultRemoteHostPort is the default LAN Remote Control Host TCP port,
	// distinct from Core (45257), Workbench (45259), Gateway (45260),
	// RemoteRelay (45262/45264), Gateway fallbacks (45266/45268), and LocalAI (45272).
	DefaultRemoteHostPort = config.DefaultRemoteHostPort

	remoteHostAltPort1 = config.DefaultRemoteHostAlt1
	remoteHostAltPort2 = config.DefaultRemoteHostAlt2

	remoteSessionCookieName = "paragrav_remote_session"
	remoteTokenQueryParam   = "remote_token"
	remoteTokenHeaderName   = "X-Paragrav-Remote-Token"
	remoteClientHeaderName  = "X-Paragrav-Client"
	remoteClientIDHeader    = "X-Paragrav-Client-Id"
	remoteInfoPath          = "/__paragrav_remote_info"

	remoteSessionIdleTTL   = 5 * time.Minute
	maxRemoteSessions      = 64
	maxRemoteWSConns       = 128
	maxRemoteBodyBytes     = 64 << 20 // 64 MiB
	maxRemoteHTMLRewriteSz = 16 << 20 // 16 MiB
)

// Compile-time interface check.
var _ contracts.RemoteHostService = (*RemoteHost)(nil)

// RemoteHostOptions configures Paragrav Desktop's opt-in LAN Remote Control Host.
type RemoteHostOptions struct {
	// Port is the preferred TCP port (defaults to DefaultRemoteHostPort = 45263 when <= 0,
	// unless EphemeralPort is true).
	Port int

	// EphemeralPort binds port 0 (OS-assigned) when true (primarily for tests).
	EphemeralPort bool

	// BindHost is the listen interface IP (defaults to "0.0.0.0" for LAN access;
	// tests may set "127.0.0.1").
	BindHost string

	// WorkbenchBaseURL is the local loopback Workbench URL (e.g. "http://127.0.0.1:45259").
	WorkbenchBaseURL string

	// DeviceName optionally sets the human-readable PC name returned by
	// /__paragrav_remote_info (defaults to os.Hostname() or "Paragrav Desktop").
	DeviceName string

	// AuthModeProvider optionally reports the Desktop's current auth mode
	// ("byok_only" or "hybrid") for /__paragrav_remote_info.
	AuthModeProvider func() string

	// Events optionally publishes native-to-JS notifications if desired.
	Events contracts.EventPublisher

	// Logger optionally records lifecycle & security logs.
	Logger func(source, level, msg string)
}

type remoteSession struct {
	id          string
	remoteAddr  string
	userAgent   string
	createdAt   time.Time
	lastSeen    time.Time
	activeConns int
}

// RemoteHost implements contracts.RemoteHostService: an opt-in LAN HTTP +
// WebSocket reverse proxy exposing the local Workbench behind a 256-bit
// pairing token + HttpOnly SameSite=Strict session cookie.
type RemoteHost struct {
	requestedPort    int
	ephemeralPort    bool
	bindHost         string
	events           contracts.EventPublisher
	logFn            func(source, level, msg string)
	authModeProvider func() string

	mu                sync.RWMutex
	enabled           bool
	boundPort         int
	pairingToken      string
	workbenchBaseURL  string
	workbenchUICookie string
	deviceName        string
	lastError         string
	listener          net.Listener
	httpServer        *http.Server
	serverCancel      context.CancelFunc
	onStopFn          func()

	sessionsMu    sync.Mutex
	sessions      map[string]*remoteSession
	directClients map[string]*remoteSession
	activeConns   map[net.Conn]struct{}
	sessionEpoch  uint64

	transport *http.Transport

	// Test hook: overrides LAN IP discovery when non-nil.
	discoverLANIPsFn func() []string
}

// NewRemoteHost creates a stopped (opt-in) RemoteHost ready to Start(ctx).
func NewRemoteHost(opts RemoteHostOptions) *RemoteHost {
	port := opts.Port
	if !opts.EphemeralPort && port <= 0 {
		port = DefaultRemoteHostPort
	}
	bindHost := strings.TrimSpace(opts.BindHost)
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	return &RemoteHost{
		requestedPort:    port,
		ephemeralPort:    opts.EphemeralPort,
		bindHost:         bindHost,
		workbenchBaseURL: strings.TrimSpace(opts.WorkbenchBaseURL),
		deviceName:       strings.TrimSpace(opts.DeviceName),
		authModeProvider: opts.AuthModeProvider,
		events:           opts.Events,
		logFn:            opts.Logger,
		sessions:         make(map[string]*remoteSession),
		directClients:    make(map[string]*remoteSession),
		activeConns:      make(map[net.Conn]struct{}),
		transport: &http.Transport{
			Proxy: nil, // Never route loopback Workbench requests via HTTP_PROXY.
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          32,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 0, // Permit long-lived SSE & ConnectRPC streams.
			DisableCompression:    false,
		},
	}
}

func (rh *RemoteHost) logf(level, format string, args ...any) {
	if rh.logFn != nil {
		rh.logFn("remote-host", level, fmt.Sprintf(format, args...))
	}
}

// SetWorkbenchBaseURL updates the target local loopback Workbench URL.
func (rh *RemoteHost) SetWorkbenchBaseURL(rawURL string) {
	rh.mu.Lock()
	rh.workbenchBaseURL = strings.TrimSpace(rawURL)
	rh.mu.Unlock()
}

// SetWorkbenchUICookie attaches the loopback workbench session cookie when
// proxying already-paired remote clients. Other local accounts never see it.
func (rh *RemoteHost) SetWorkbenchUICookie(value string) {
	rh.mu.Lock()
	rh.workbenchUICookie = strings.TrimSpace(value)
	rh.mu.Unlock()
}

func (rh *RemoteHost) workbenchCookieHeader(existing string) string {
	rh.mu.RLock()
	secret := rh.workbenchUICookie
	rh.mu.RUnlock()
	stripped := stripCookieFromHeader(existing, remoteSessionCookieName)
	if secret == "" {
		return stripped
	}
	pair := "paragrav_ui=" + secret
	if stripped == "" {
		return pair
	}
	return stripped + "; " + pair
}

// SetDeviceName updates the friendly PC name advertised on /__paragrav_remote_info.
func (rh *RemoteHost) SetDeviceName(name string) {
	rh.mu.Lock()
	rh.deviceName = strings.TrimSpace(name)
	rh.mu.Unlock()
}

// SetOnStop registers an optional callback invoked whenever Stop transitions
// the Remote Control Host off (e.g. to tear down an attached quick tunnel).
func (rh *RemoteHost) SetOnStop(fn func()) {
	rh.mu.Lock()
	rh.onStopFn = fn
	rh.mu.Unlock()
}

func (rh *RemoteHost) resolveDeviceName() string {
	rh.mu.RLock()
	custom := rh.deviceName
	rh.mu.RUnlock()
	if custom != "" {
		return custom
	}
	if host, err := os.Hostname(); err == nil {
		if trimmed := strings.TrimSpace(host); trimmed != "" {
			return trimmed
		}
	}
	return "Paragrav Desktop"
}

func (rh *RemoteHost) resolveAuthMode() string {
	if rh.authModeProvider != nil {
		if m := strings.TrimSpace(rh.authModeProvider()); m != "" {
			return m
		}
	}
	return "byok_only"
}

// Start enables the LAN Remote Control Host, binds 0.0.0.0:<port>, generates a
// fresh 64-hex pairing token, and starts serving paired clients.
func (rh *RemoteHost) Start(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	rh.mu.Lock()
	if rh.enabled {
		rh.mu.Unlock()
		return nil
	}
	wbURL := rh.workbenchBaseURL
	reqPort := rh.requestedPort
	ephemeral := rh.ephemeralPort
	bindHost := rh.bindHost
	rh.mu.Unlock()

	if wbURL != "" {
		if _, err := parseLoopbackWorkbenchURL(wbURL); err != nil {
			rh.setLastError(err.Error())
			return err
		}
	}

	tok, err := config.GenerateHexToken(32)
	if err != nil {
		rh.setLastError("generate pairing token failed: " + err.Error())
		return fmt.Errorf("generate remote pairing token: %w", err)
	}

	excludePort := extractURLPort(wbURL)
	ln, boundPort, err := bindRemoteHostListener(bindHost, reqPort, ephemeral, excludePort)
	if err != nil {
		rh.setLastError(err.Error())
		return err
	}

	srvCtx, srvCancel := context.WithCancel(context.Background())
	httpSrv := &http.Server{
		Handler:           rh.Handler(),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       90 * time.Second,
		BaseContext: func(_ net.Listener) context.Context {
			return srvCtx
		},
	}

	rh.sessionsMu.Lock()
	clear(rh.sessions)
	clear(rh.directClients)
	rh.sessionEpoch++
	rh.sessionsMu.Unlock()

	rh.mu.Lock()
	rh.listener = ln
	rh.httpServer = httpSrv
	rh.serverCancel = srvCancel
	rh.boundPort = boundPort
	rh.pairingToken = tok
	rh.enabled = true
	rh.lastError = ""
	rh.mu.Unlock()

	rh.logf("INFO", "Remote Control Host listening on %s:%d", bindHost, boundPort)

	go func() {
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			rh.setLastError(serveErr.Error())
			rh.logf("WARN", "Remote Control Host HTTP server exited: %v", serveErr)
		}
	}()

	return nil
}

// Stop disables the LAN Remote Control Host, closes the listener, terminates
// all active WebSocket/SSE connections immediately, and invalidates all sessions.
func (rh *RemoteHost) Stop(ctx context.Context) error {
	rh.mu.Lock()
	wasEnabled := rh.enabled
	httpSrv := rh.httpServer
	ln := rh.listener
	cancel := rh.serverCancel
	onStop := rh.onStopFn
	rh.enabled = false
	rh.pairingToken = ""
	rh.boundPort = 0
	rh.httpServer = nil
	rh.listener = nil
	rh.serverCancel = nil
	rh.mu.Unlock()

	if onStop != nil && wasEnabled {
		onStop()
	}

	if cancel != nil {
		cancel()
	}

	// Clear all sessions and force-close all tracked hijacked WebSocket tunnels.
	rh.revokeAllSessionsAndConns()

	if rh.transport != nil {
		rh.transport.CloseIdleConnections()
	}

	var firstErr error
	if httpSrv != nil {
		shutdownCtx := ctx
		var sdCancel context.CancelFunc
		if shutdownCtx == nil {
			shutdownCtx, sdCancel = context.WithTimeout(context.Background(), 2*time.Second)
			defer sdCancel()
		}
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			firstErr = err
		}
		_ = httpSrv.Close()
	} else if ln != nil {
		_ = ln.Close()
	}

	if wasEnabled {
		rh.logf("INFO", "Remote Control Host stopped")
	}
	return firstErr
}

// RotateToken replaces the pairing token with a fresh 64-hex secret and
// immediately invalidates all previously paired client sessions and tunnels.
func (rh *RemoteHost) RotateToken() (contracts.RemoteHostState, error) {
	rh.mu.Lock()
	if !rh.enabled {
		rh.mu.Unlock()
		return rh.State(), errors.New("remote host is not enabled")
	}
	rh.mu.Unlock()

	tok, err := config.GenerateHexToken(32)
	if err != nil {
		rh.setLastError("rotate token failed: " + err.Error())
		return rh.State(), fmt.Errorf("rotate remote pairing token: %w", err)
	}

	rh.mu.Lock()
	if !rh.enabled {
		rh.mu.Unlock()
		return rh.State(), errors.New("remote host is not enabled")
	}
	rh.pairingToken = tok
	rh.lastError = ""
	rh.mu.Unlock()

	rh.revokeAllSessionsAndConns()
	rh.logf("INFO", "Rotated Remote Control Host pairing token; invalidated previous sessions")
	return rh.State(), nil
}

// State returns a snapshot of the Remote Control Host's live status, LAN IPs,
// pairing URL, active pairing token (when enabled), and connected client count.
func (rh *RemoteHost) State() contracts.RemoteHostState {
	rh.mu.RLock()
	enabled := rh.enabled
	port := rh.boundPort
	if !enabled && port <= 0 {
		port = rh.requestedPort
	}
	token := rh.pairingToken
	lastErr := rh.lastError
	rh.mu.RUnlock()

	lanIPs := rh.discoverLANIPs()
	if lanIPs == nil {
		lanIPs = []string{}
	}

	var primaryURL string
	if enabled && port > 0 && token != "" {
		host := "127.0.0.1"
		if len(lanIPs) > 0 {
			host = lanIPs[0]
		}
		primaryURL = fmt.Sprintf("http://%s:%d/?%s=%s", host, port, remoteTokenQueryParam, token)
	}

	return contracts.RemoteHostState{
		Enabled:          enabled,
		Port:             port,
		LANIPs:           lanIPs,
		PrimaryURL:       primaryURL,
		Token:            token,
		ConnectedClients: rh.connectedClientCount(),
		Error:            lastErr,
	}
}

// StatusJSON returns the compact JSON encoding of State().
func (rh *RemoteHost) StatusJSON() string {
	st := rh.State()
	b, err := json.Marshal(st)
	if err != nil {
		return `{"enabled":false,"port":0,"lanIps":[],"connectedClients":0,"error":"marshal failed"}`
	}
	return string(b)
}

// Handler returns the HTTP/WebSocket handler for paired remote clients.
func (rh *RemoteHost) Handler() http.Handler {
	return http.HandlerFunc(rh.serveHTTP)
}

func (rh *RemoteHost) setLastError(msg string) {
	rh.mu.Lock()
	rh.lastError = msg
	rh.mu.Unlock()
}

func (rh *RemoteHost) revokeAllSessionsAndConns() {
	rh.sessionsMu.Lock()
	clear(rh.sessions)
	clear(rh.directClients)
	rh.sessionEpoch++
	conns := make([]net.Conn, 0, len(rh.activeConns))
	for c := range rh.activeConns {
		conns = append(conns, c)
	}
	clear(rh.activeConns)
	rh.sessionsMu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
}

func (rh *RemoteHost) connectedClientCount() int {
	now := time.Now()
	rh.sessionsMu.Lock()
	defer rh.sessionsMu.Unlock()
	count := 0
	for id, sess := range rh.sessions {
		if sess.activeConns > 0 || now.Sub(sess.lastSeen) <= remoteSessionIdleTTL {
			count++
		} else {
			delete(rh.sessions, id)
		}
	}
	for id, sess := range rh.directClients {
		if sess.activeConns > 0 || now.Sub(sess.lastSeen) <= remoteSessionIdleTTL {
			count++
		} else {
			delete(rh.directClients, id)
		}
	}
	return count
}

func (rh *RemoteHost) registerSession(r *http.Request) (string, error) {
	sid, err := config.GenerateHexToken(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	rh.sessionsMu.Lock()
	defer rh.sessionsMu.Unlock()

	// Evict stale sessions first, then oldest if at cap.
	for id, sess := range rh.sessions {
		if sess.activeConns <= 0 && now.Sub(sess.lastSeen) > remoteSessionIdleTTL {
			delete(rh.sessions, id)
		}
	}
	if len(rh.sessions) >= maxRemoteSessions {
		var oldestID string
		var oldestTime time.Time
		for id, sess := range rh.sessions {
			if oldestID == "" || sess.lastSeen.Before(oldestTime) {
				oldestID = id
				oldestTime = sess.lastSeen
			}
		}
		if oldestID != "" {
			delete(rh.sessions, oldestID)
		}
	}

	rh.sessions[sid] = &remoteSession{
		id:         sid,
		remoteAddr: r.RemoteAddr,
		userAgent:  r.UserAgent(),
		createdAt:  now,
		lastSeen:   now,
	}
	return sid, nil
}

// validateSessionCookie checks the session cookie using constant-time key
// comparisons across active cookie sessions (never direct-header presence maps),
// enforces remoteSessionIdleTTL, and refreshes lastSeen on match.
func (rh *RemoteHost) validateSessionCookie(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(remoteSessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return "", false
	}
	presented := strings.TrimSpace(cookie.Value)
	if strings.HasPrefix(presented, "direct:") {
		return "", false
	}

	rh.sessionsMu.Lock()
	defer rh.sessionsMu.Unlock()
	now := time.Now()
	var matchedID string
	for id := range rh.sessions {
		if config.ConstantTimeEqual(id, presented) {
			matchedID = id
		}
	}
	if matchedID == "" {
		return "", false
	}
	sess, ok := rh.sessions[matchedID]
	if !ok {
		return "", false
	}
	if sess.activeConns <= 0 && now.Sub(sess.lastSeen) > remoteSessionIdleTTL {
		delete(rh.sessions, matchedID)
		return "", false
	}
	sess.lastSeen = now
	return matchedID, true
}

func (rh *RemoteHost) touchDirectHeaderSession(r *http.Request) string {
	clientKey := strings.TrimSpace(r.Header.Get(remoteClientIDHeader))
	if clientKey == "" {
		host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
		if err != nil || host == "" {
			host = strings.TrimSpace(r.RemoteAddr)
		}
		if host == "" {
			host = "direct"
		}
		clientKey = host
	}
	if len(clientKey) > 64 {
		clientKey = clientKey[:64]
	}
	sid := "direct:" + clientKey
	now := time.Now()
	rh.sessionsMu.Lock()
	defer rh.sessionsMu.Unlock()

	if existing, ok := rh.directClients[sid]; ok {
		existing.lastSeen = now
		return sid
	}
	for id, sess := range rh.directClients {
		if sess.activeConns <= 0 && now.Sub(sess.lastSeen) > remoteSessionIdleTTL {
			delete(rh.directClients, id)
		}
	}
	if len(rh.directClients) >= maxRemoteSessions {
		var oldestID string
		var oldestTime time.Time
		for id, sess := range rh.directClients {
			if oldestID == "" || sess.lastSeen.Before(oldestTime) {
				oldestID = id
				oldestTime = sess.lastSeen
			}
		}
		if oldestID != "" {
			delete(rh.directClients, oldestID)
		}
	}
	rh.directClients[sid] = &remoteSession{
		id:         sid,
		remoteAddr: r.RemoteAddr,
		userAgent:  r.UserAgent(),
		createdAt:  now,
		lastSeen:   now,
	}
	return sid
}

func (rh *RemoteHost) handleRemoteInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeGatewayJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"ok":    false,
			"error": "method not allowed",
		})
		return
	}
	rh.mu.RLock()
	port := rh.boundPort
	rh.mu.RUnlock()

	payload := map[string]any{
		"ok":               true,
		"format":           "paragrav-direct-remote-v1",
		"product":          "Paragrav Desktop",
		"name":             rh.resolveDeviceName(),
		"version":          config.AppVersionName,
		"coreVersion":      config.CoreVersion,
		"platform":         runtime.GOOS,
		"mode":             "direct",
		"port":             port,
		"connectedClients": rh.connectedClientCount(),
		"authMode":         rh.resolveAuthMode(),
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeGatewayJSON(w, http.StatusOK, payload)
}

func (rh *RemoteHost) currentSessionEpoch() uint64 {
	rh.sessionsMu.Lock()
	ep := rh.sessionEpoch
	rh.sessionsMu.Unlock()
	return ep
}

func (rh *RemoteHost) trackConn(sessionID string, c net.Conn, expectedEpoch uint64) bool {
	rh.sessionsMu.Lock()
	defer rh.sessionsMu.Unlock()
	if rh.sessionEpoch != expectedEpoch || len(rh.activeConns) >= maxRemoteWSConns*2 {
		return false
	}
	rh.activeConns[c] = struct{}{}
	if sessionID != "" {
		if sess, ok := rh.sessions[sessionID]; ok {
			sess.activeConns++
			sess.lastSeen = time.Now()
		} else if sess, ok := rh.directClients[sessionID]; ok {
			sess.activeConns++
			sess.lastSeen = time.Now()
		}
	}
	return true
}

func (rh *RemoteHost) untrackConn(sessionID string, c net.Conn) {
	rh.sessionsMu.Lock()
	delete(rh.activeConns, c)
	if sessionID != "" {
		if sess, ok := rh.sessions[sessionID]; ok {
			if sess.activeConns > 0 {
				sess.activeConns--
			}
			sess.lastSeen = time.Now()
		} else if sess, ok := rh.directClients[sessionID]; ok {
			if sess.activeConns > 0 {
				sess.activeConns--
			}
			sess.lastSeen = time.Now()
		}
	}
	rh.sessionsMu.Unlock()
}

// ---------------------------------------------------------------------------
// HTTP & WebSocket Request Handling
// ---------------------------------------------------------------------------

func (rh *RemoteHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			writeGatewayJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": "internal remote host error",
			})
		}
	}()

	rh.mu.RLock()
	enabled := rh.enabled
	expectedToken := rh.pairingToken
	wbRawURL := rh.workbenchBaseURL
	rh.mu.RUnlock()

	if !enabled || expectedToken == "" {
		writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "remote host is disabled",
		})
		return
	}

	// Validate Host header strictly before any HTML/Location rewriting.
	if rawHost := strings.TrimSpace(r.Host); rawHost != "" && !isValidRemoteHostHeader(rawHost) {
		writeGatewayJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "invalid Host header",
		})
		return
	}

	reqEpoch := rh.currentSessionEpoch()

	// 1. Pairing token exchange via ?remote_token=<64-hex>.
	q := r.URL.Query()
	if q.Has(remoteTokenQueryParam) {
		presented := strings.TrimSpace(q.Get(remoteTokenQueryParam))
		if !config.ConstantTimeEqual(expectedToken, presented) {
			w.Header().Set("Connection", "close")
			writeGatewayJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":    false,
				"error": "unauthorized: invalid remote token",
			})
			return
		}
		sid, err := rh.registerSession(r)
		if err != nil {
			writeGatewayJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": "failed to create remote session",
			})
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     remoteSessionCookieName,
			Value:    sid,
			Path:     "/",
			HttpOnly: true,
			Secure:   effectiveRemoteScheme(r) == "https",
			SameSite: http.SameSiteStrictMode,
		})

		// Redirect to clean URL with remote_token stripped so it doesn't stay in history/Referer.
		q.Del(remoteTokenQueryParam)
		cleanPath := r.URL.Path
		if cleanPath == "" || !strings.HasPrefix(cleanPath, "/") ||
			strings.HasPrefix(cleanPath, "//") || strings.HasPrefix(cleanPath, `/\`) ||
			strings.ContainsAny(cleanPath, "\r\n\\") {
			cleanPath = "/"
		}
		redirectTarget := cleanPath
		if enc := q.Encode(); enc != "" {
			redirectTarget += "?" + enc
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, redirectTarget, http.StatusFound)
		return
	}

	// 2. Authenticate via session cookie OR direct header token (X-Paragrav-Remote-Token / Bearer).
	sessionID, authed := rh.validateSessionCookie(r)
	authedByHeader := false
	if !authed {
		hdrTok := strings.TrimSpace(r.Header.Get(remoteTokenHeaderName))
		if hdrTok == "" {
			if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
				hdrTok = strings.TrimSpace(auth[7:])
			}
		}
		if config.ConstantTimeEqual(expectedToken, hdrTok) {
			authed = true
			authedByHeader = true
		}
	}
	if !authed {
		w.Header().Set("Connection", "close")
		writeGatewayJSON(w, http.StatusUnauthorized, map[string]any{
			"ok":    false,
			"error": "unauthorized: pairing required",
		})
		return
	}

	// Enforce exact Origin match against Host on browser-initiated requests & WS upgrades
	// to block same-site cross-port CSRF and CSWSH before rewriting Origin for Workbench.
	if !isValidRemoteOrigin(r) {
		writeGatewayJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "forbidden: origin mismatch",
		})
		return
	}

	// 2b. Authenticated lightweight metadata/reachability endpoint for Paragrav Direct Remote clients.
	if r.URL.Path == remoteInfoPath {
		rh.handleRemoteInfo(w, r)
		return
	}

	// Track active direct-header clients (e.g. Paragrav Android Direct Remote) on real workspace requests.
	if authedByHeader && sessionID == "" {
		if isWSUpgradeRequest(r) || r.URL.Path == "/" || r.URL.Path == "/index.html" || r.URL.Path == "/__paragrav_standalone" || r.URL.Path == "/__paragrav_events" {
			sessionID = rh.touchDirectHeaderSession(r)
		}
	}

	target, err := parseLoopbackWorkbenchURL(wbRawURL)
	if err != nil {
		writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "workbench target unavailable: " + err.Error(),
		})
		return
	}

	// 3. WebSocket upgrade tunnel (/connect-websocket or any WebSocket route).
	if isWSUpgradeRequest(r) {
		rh.handleWebSocketProxy(w, r, target, sessionID, reqEpoch)
		return
	}

	// Cap non-WebSocket HTTP request bodies to prevent memory/bandwidth exhaustion.
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		r.Body = http.MaxBytesReader(w, r.Body, maxRemoteBodyBytes)
	}

	// 4. Reverse proxy HTTP requests (HTML, static, ConnectRPC, bridge, SSE) to local Workbench.
	rh.handleHTTPProxy(w, r, target, expectedToken)
}

func (rh *RemoteHost) handleHTTPProxy(w http.ResponseWriter, r *http.Request, target *url.URL, pairingToken string) {
	incomingHost := strings.TrimSpace(r.Host)
	if incomingHost == "" {
		st := rh.State()
		if len(st.LANIPs) > 0 {
			incomingHost = fmt.Sprintf("%s:%d", st.LANIPs[0], st.Port)
		} else {
			incomingHost = fmt.Sprintf("127.0.0.1:%d", st.Port)
		}
	}
	incomingScheme := effectiveRemoteScheme(r)
	incomingPort := extractHostPort(incomingHost, defaultPortForScheme(incomingScheme))
	targetOrigin := target.Scheme + "://" + target.Host
	targetPort := extractHostPort(target.Host, 80)

	forceMobileClient := strings.EqualFold(strings.TrimSpace(r.Header.Get(remoteClientHeaderName)), "android-direct")

	proxy := &httputil.ReverseProxy{
		Transport:     rh.transport,
		FlushInterval: -1, // Zero buffering for /__paragrav_events SSE and ConnectRPC streams.
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host

			// Rewrite Origin & Referer to loopback Workbench origin (already validated by isValidRemoteOrigin).
			if pr.In.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", targetOrigin)
			}
			if pr.In.Header.Get("Referer") != "" {
				pr.Out.Header.Set("Referer", targetOrigin+"/")
			}

			// Strip pairing token headers & session cookie before forwarding upstream.
			pr.Out.Header.Del(remoteTokenHeaderName)
			if auth := strings.TrimSpace(pr.In.Header.Get("Authorization")); len(auth) > 7 &&
				strings.EqualFold(auth[:7], "Bearer ") &&
				config.ConstantTimeEqual(pairingToken, strings.TrimSpace(auth[7:])) {
				pr.Out.Header.Del("Authorization")
			}
			if cookieHdr := rh.workbenchCookieHeader(pr.In.Header.Get("Cookie")); cookieHdr != "" {
				pr.Out.Header.Set("Cookie", cookieHdr)
			} else {
				pr.Out.Header.Del("Cookie")
			}

			// Request uncompressed payloads from local loopback Workbench so HTML rewrites never corrupt gzip bodies.
			pr.Out.Header.Set("Accept-Encoding", "identity")
		},
		ModifyResponse: func(resp *http.Response) error {
			// Rewrite Location redirects pointing to local loopback Workbench back to LAN/tunnel host.
			if loc := resp.Header.Get("Location"); loc != "" {
				resp.Header.Set("Location", rewriteLoopbackOriginStringWithScheme(loc, target.Host, incomingScheme, incomingHost))
			}

			// Never rewrite proxied sidecar HTML with host LAN/platform scripts.
			if resp.Request != nil && strings.HasPrefix(resp.Request.URL.Path, "/__paragrav_sidecar/") {
				return nil
			}
			ct := strings.ToLower(resp.Header.Get("Content-Type"))
			if strings.Contains(ct, "text/html") && resp.Body != nil {
				ce := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
				var bodyReader io.Reader = resp.Body
				var gz *gzip.Reader
				if ce == "gzip" {
					gr, gErr := gzip.NewReader(resp.Body)
					if gErr != nil {
						return nil // Leave non-decodable compressed body untouched.
					}
					gz = gr
					bodyReader = gr
				} else if ce != "" && ce != "identity" {
					// Unknown content encoding: avoid corrupting compressed bytes.
					return nil
				}
				raw, readErr := io.ReadAll(io.LimitReader(bodyReader, maxRemoteHTMLRewriteSz+1))
				if gz != nil {
					_ = gz.Close()
				}
				_ = resp.Body.Close()
				if readErr != nil {
					return readErr
				}
				if len(raw) > maxRemoteHTMLRewriteSz {
					return errors.New("HTML response exceeds rewrite size limit")
				}
				rewritten := rewriteBootHTMLForLANWithScheme(string(raw), target.Host, targetPort, incomingScheme, incomingHost, incomingPort, forceMobileClient)
				raw = []byte(rewritten)
				resp.Body = io.NopCloser(bytes.NewReader(raw))
				resp.ContentLength = int64(len(raw))
				resp.Header.Set("Content-Length", strconv.Itoa(len(raw)))
				resp.Header.Del("Content-Encoding")
				resp.Header.Del("Transfer-Encoding")
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeGatewayJSON(rw, http.StatusBadGateway, map[string]any{
				"ok":    false,
				"error": "remote workbench proxy error: " + err.Error(),
			})
		},
	}
	proxy.ServeHTTP(w, r)
}

func (rh *RemoteHost) handleWebSocketProxy(w http.ResponseWriter, r *http.Request, target *url.URL, sessionID string, reqEpoch uint64) {
	rh.sessionsMu.Lock()
	wsOverLimit := len(rh.activeConns) >= maxRemoteWSConns*2
	rh.sessionsMu.Unlock()
	if wsOverLimit {
		writeGatewayJSON(w, http.StatusTooManyRequests, map[string]any{
			"ok":    false,
			"error": "too many active remote websocket connections",
		})
		return
	}

	dialAddr := target.Host
	if _, _, err := net.SplitHostPort(dialAddr); err != nil {
		dialAddr = net.JoinHostPort(dialAddr, "80")
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	upConn, err := dialer.DialContext(r.Context(), "tcp", dialAddr)
	if err != nil {
		writeGatewayJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "remote websocket dial failed: " + err.Error(),
		})
		return
	}

	upReq := &http.Request{
		Method:     http.MethodGet,
		URL:        r.URL,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Host:       target.Host,
		Header:     make(http.Header),
	}

	for _, h := range []string{
		"Upgrade",
		"Connection",
		"Sec-WebSocket-Key",
		"Sec-WebSocket-Version",
		"Sec-WebSocket-Protocol",
		"Sec-WebSocket-Extensions",
		"X-Codeium-Csrf-Token",
		"Connect-Protocol-Version",
		"User-Agent",
		"Accept-Language",
	} {
		for _, v := range r.Header.Values(h) {
			upReq.Header.Add(h, v)
		}
	}
	if cookieHdr := rh.workbenchCookieHeader(r.Header.Get("Cookie")); cookieHdr != "" {
		upReq.Header.Set("Cookie", cookieHdr)
	}
	// Rewrite Origin to match loopback Workbench so Workbench's origin guard permits the tunnel.
	upReq.Header.Set("Origin", target.Scheme+"://"+target.Host)

	_ = upConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := upReq.Write(upConn); err != nil {
		_ = upConn.Close()
		writeGatewayJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "remote websocket handshake write failed",
		})
		return
	}

	upReader := bufio.NewReader(upConn)
	upResp, err := http.ReadResponse(upReader, upReq)
	if err != nil {
		_ = upConn.Close()
		writeGatewayJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "remote websocket handshake read failed",
		})
		return
	}

	if upResp.StatusCode != http.StatusSwitchingProtocols {
		defer upResp.Body.Close()
		defer upConn.Close()
		for k, vals := range upResp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(upResp.StatusCode)
		_, _ = io.Copy(w, upResp.Body)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upConn.Close()
		writeGatewayJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "websocket hijacking unsupported",
		})
		return
	}
	clientConn, clientRW, err := hj.Hijack()
	if err != nil {
		_ = upConn.Close()
		return
	}

	if !rh.trackConn(sessionID, clientConn, reqEpoch) {
		_ = upConn.Close()
		_ = clientConn.Close()
		return
	}
	if !rh.trackConn("", upConn, reqEpoch) {
		rh.untrackConn(sessionID, clientConn)
		_ = upConn.Close()
		_ = clientConn.Close()
		return
	}
	defer func() {
		rh.untrackConn(sessionID, clientConn)
		rh.untrackConn("", upConn)
		_ = upConn.Close()
		_ = clientConn.Close()
	}()

	_ = clientConn.SetDeadline(time.Time{})
	_ = upConn.SetDeadline(time.Time{})

	// Forward the 101 Switching Protocols response status & headers to the remote client.
	var hdrBuf bytes.Buffer
	fmt.Fprintf(&hdrBuf, "HTTP/1.1 %s\r\n", upResp.Status)
	_ = upResp.Header.Write(&hdrBuf)
	hdrBuf.WriteString("\r\n")
	if _, err := clientConn.Write(hdrBuf.Bytes()); err != nil {
		return
	}

	var clientSrc io.Reader = clientConn
	if clientRW != nil && clientRW.Reader.Buffered() > 0 {
		clientSrc = clientRW.Reader
	}

	var wg sync.WaitGroup
	wg.Add(2)

	// client -> upstream Workbench
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(upConn, clientSrc)
		closeWrite(upConn)
	}()

	// upstream Workbench -> client
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(clientConn, upReader)
		closeWrite(clientConn)
	}()

	wg.Wait()
}

// ---------------------------------------------------------------------------
// LAN IPv4 Discovery & URL/HTML Rewriting Helpers
// ---------------------------------------------------------------------------

// DiscoverLANIPv4Addresses returns active, reachable IPv4 addresses on this
// machine ordered with physical Wi-Fi/Ethernet LAN adapters first, skipping
// loopback, APIPA (169.254.0.0/16), multicast, and virtual WSL/Hyper-V/Docker
// adapters.
func DiscoverLANIPv4Addresses() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	return filterAndRankLANInterfaces(ifaces)
}

func (rh *RemoteHost) discoverLANIPs() []string {
	if rh.discoverLANIPsFn != nil {
		ips := rh.discoverLANIPsFn()
		if ips == nil {
			return []string{}
		}
		return ips
	}
	return DiscoverLANIPv4Addresses()
}

type rankedIP struct {
	ip       string
	priority int
}

func filterAndRankLANInterfaces(ifaces []net.Interface) []string {
	var ranked []rankedIP
	seen := make(map[string]bool)

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isVirtualOrIgnoredInterfaceName(iface.Name) {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			v4 := ip.To4()
			if v4 == nil {
				continue
			}
			// Skip loopback, unspecified, link-local APIPA (169.254/16), and multicast/reserved.
			if v4[0] == 127 || v4[0] == 0 || (v4[0] == 169 && v4[1] == 254) || v4[0] >= 224 {
				continue
			}
			ipStr := v4.String()
			if seen[ipStr] {
				continue
			}
			seen[ipStr] = true
			ranked = append(ranked, rankedIP{
				ip:       ipStr,
				priority: scoreLANInterface(iface.Name, v4),
			})
		}
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].priority != ranked[j].priority {
			return ranked[i].priority < ranked[j].priority
		}
		return ranked[i].ip < ranked[j].ip
	})

	out := make([]string, 0, len(ranked))
	for _, r := range ranked {
		out = append(out, r.ip)
	}
	return out
}

func isVirtualOrIgnoredInterfaceName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	for _, needle := range []string{
		"vethernet",
		"hyper-v",
		"wsl",
		"docker",
		"podman",
		"virtualbox",
		"vbox",
		"vmware",
		"vmnet",
		"loopback",
		"npcap",
		"bluetooth",
		"teredo",
		"isatap",
		"6to4",
		"local area connection*",
		"wi-fi direct",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func scoreLANInterface(name string, v4 net.IP) int {
	low := strings.ToLower(strings.TrimSpace(name))
	score := 50

	isPhysical := strings.Contains(low, "wi-fi") ||
		strings.Contains(low, "wifi") ||
		strings.Contains(low, "wlan") ||
		strings.Contains(low, "wireless") ||
		strings.Contains(low, "ethernet") ||
		strings.HasPrefix(low, "eth") ||
		strings.HasPrefix(low, "en")
	isVPN := strings.Contains(low, "tailscale") ||
		strings.Contains(low, "wireguard") ||
		strings.Contains(low, "zerotier") ||
		strings.Contains(low, "vpn")

	switch {
	case isPhysical:
		score = 10
	case isVPN:
		score = 70
	default:
		score = 30
	}

	// Prefer standard home/office LAN ranges (192.168.x.x -> 10.x.x.x -> 172.16-31.x.x).
	switch {
	case v4[0] == 192 && v4[1] == 168:
		score += 0
	case v4[0] == 10:
		score += 2
	case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31:
		score += 4
	case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
		score += 8 // CGNAT / Tailscale
	default:
		score += 6
	}
	return score
}

func bindRemoteHostListener(bindHost string, preferred int, ephemeral bool, excludePort int) (net.Listener, int, error) {
	candidates := buildRemoteHostPortCandidates(preferred, ephemeral, excludePort)
	var lastErr error
	for _, port := range candidates {
		addr := net.JoinHostPort(bindHost, strconv.Itoa(port))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			lastErr = err
			continue
		}
		tcpAddr, ok := ln.Addr().(*net.TCPAddr)
		if !ok || tcpAddr.Port <= 0 {
			_ = ln.Close()
			lastErr = errors.New("bound remote listener has invalid TCP address")
			continue
		}
		return ln, tcpAddr.Port, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no available TCP port for Remote Control Host")
	}
	return nil, 0, lastErr
}

func buildRemoteHostPortCandidates(preferred int, ephemeral bool, excludePort int) []int {
	if ephemeral {
		return []int{0}
	}
	if preferred <= 0 {
		preferred = DefaultRemoteHostPort
	}
	reserved := map[int]bool{
		config.DefaultCorePort:        true,
		config.DefaultCoreDevPort:     true,
		config.DefaultWorkbenchPort:   true,
		config.DefaultGatewayPort:     true,
		config.DefaultGatewayDevPort:  true,
		config.DefaultRemoteRelayPort: true,
		config.DefaultRemoteRelayAlt:  true,
		config.DefaultGatewayAlt1:     true,
		config.DefaultGatewayAlt2:     true,
		config.DefaultLocalAIPort:     true,
	}
	if excludePort > 0 {
		reserved[excludePort] = true
	}

	raw := []int{preferred, remoteHostAltPort1, remoteHostAltPort2, 0}
	seen := make(map[int]bool, len(raw))
	out := make([]int, 0, len(raw))
	for _, p := range raw {
		if p != 0 && reserved[p] {
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(out) == 0 || out[len(out)-1] != 0 {
		out = append(out, 0)
	}
	return out
}

func parseLoopbackWorkbenchURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("workbench base URL is not set")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil {
		return nil, fmt.Errorf("invalid workbench URL %q", raw)
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return nil, fmt.Errorf("unsupported workbench URL scheme %q", u.Scheme)
	}
	h := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if h != "127.0.0.1" && h != "localhost" && h != "::1" {
		return nil, fmt.Errorf("refusing non-loopback workbench target %q", h)
	}
	if u.Host == "" {
		return nil, errors.New("workbench URL missing host")
	}
	return u, nil
}

func isValidRemoteHostHeader(rawHost string) bool {
	h := strings.TrimSpace(rawHost)
	if h == "" || len(h) > 255 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '-' || c == ':' || c == '[' || c == ']'
		if !ok {
			return false
		}
	}
	host := h
	if strings.HasPrefix(h, "[") {
		if strings.Contains(h, "]:") {
			var portStr string
			var err error
			host, portStr, err = net.SplitHostPort(h)
			if err != nil {
				return false
			}
			p, pErr := strconv.Atoi(portStr)
			if pErr != nil || p < 1 || p > 65535 {
				return false
			}
		} else if strings.HasSuffix(h, "]") {
			host = h[1 : len(h)-1]
		} else {
			return false
		}
		return net.ParseIP(host) != nil
	}
	if strings.Count(h, ":") == 1 {
		var portStr string
		var err error
		host, portStr, err = net.SplitHostPort(h)
		if err != nil {
			return false
		}
		p, pErr := strconv.Atoi(portStr)
		if pErr != nil || p < 1 || p > 65535 {
			return false
		}
	} else if strings.Contains(h, ":") {
		return false
	}
	if host == "" || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

func isValidRemoteOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u == nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return false
	}
	reqHost := strings.TrimSpace(r.Host)
	if reqHost == "" {
		return false
	}
	originHost := strings.ToLower(u.Hostname())
	originPort := u.Port()
	if originPort == "" {
		if scheme == "https" {
			originPort = "443"
		} else {
			originPort = "80"
		}
	}

	reqHostname := reqHost
	reqPort := ""
	if h, p, splitErr := net.SplitHostPort(reqHost); splitErr == nil {
		reqHostname = h
		reqPort = p
	} else {
		reqHostname = strings.TrimSuffix(strings.TrimPrefix(reqHost, "["), "]")
		if effectiveRemoteScheme(r) == "https" {
			reqPort = "443"
		} else {
			reqPort = "80"
		}
	}
	return strings.EqualFold(originHost, reqHostname) && originPort == reqPort
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return false
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func defaultPortForScheme(scheme string) int {
	if strings.EqualFold(scheme, "https") {
		return 443
	}
	return 80
}

// effectiveRemoteScheme returns "https" when the connection uses TLS or arrives
// from a trusted loopback reverse proxy (cloudflared / tailscale serve) carrying
// X-Forwarded-Proto: https or Cf-Visitor: {"scheme":"https"}.
func effectiveRemoteScheme(r *http.Request) string {
	if r == nil {
		return "http"
	}
	if r.TLS != nil {
		return "https"
	}
	if !isLoopbackRemoteAddr(r.RemoteAddr) {
		return "http"
	}
	if xfp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); xfp != "" {
		first := strings.TrimSpace(strings.Split(xfp, ",")[0])
		if strings.EqualFold(first, "https") {
			return "https"
		}
		if strings.EqualFold(first, "http") {
			return "http"
		}
	}
	if cfv := strings.TrimSpace(r.Header.Get("Cf-Visitor")); cfv != "" {
		var parsed struct {
			Scheme string `json:"scheme"`
		}
		if err := json.Unmarshal([]byte(cfv), &parsed); err == nil && strings.EqualFold(strings.TrimSpace(parsed.Scheme), "https") {
			return "https"
		}
	}
	return "http"
}

func isWSUpgradeRequest(r *http.Request) bool {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func stripCookieFromHeader(rawCookieHeader, dropName string) string {
	if strings.TrimSpace(rawCookieHeader) == "" {
		return ""
	}
	parts := strings.Split(rawCookieHeader, ";")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		name := trimmed
		if eq >= 0 {
			name = strings.TrimSpace(trimmed[:eq])
		}
		if strings.EqualFold(name, dropName) {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, "; ")
}

func extractURLPort(rawURL string) int {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return 0
	}
	if ps := u.Port(); ps != "" {
		if p, err := strconv.Atoi(ps); err == nil && p > 0 {
			return p
		}
	}
	return 0
}

func extractHostPort(host string, fallback int) int {
	if _, ps, err := net.SplitHostPort(host); err == nil {
		if p, pErr := strconv.Atoi(ps); pErr == nil && p > 0 {
			return p
		}
	}
	return fallback
}

func rewriteLoopbackOriginString(s, targetHost, incomingHost string) string {
	return rewriteLoopbackOriginStringWithScheme(s, targetHost, "http", incomingHost)
}

func rewriteLoopbackOriginStringWithScheme(s, targetHost, incomingScheme, incomingHost string) string {
	if targetHost == "" || incomingHost == "" || (targetHost == incomingHost && !strings.EqualFold(incomingScheme, "https")) {
		return s
	}
	httpScheme := "http"
	wsScheme := "ws"
	if strings.EqualFold(incomingScheme, "https") {
		httpScheme = "https"
		wsScheme = "wss"
	}
	out := strings.ReplaceAll(s, "http://"+targetHost, httpScheme+"://"+incomingHost)
	out = strings.ReplaceAll(out, "ws://"+targetHost, wsScheme+"://"+incomingHost)
	if _, port, err := net.SplitHostPort(targetHost); err == nil && port != "" {
		out = strings.ReplaceAll(out, "http://localhost:"+port, httpScheme+"://"+incomingHost)
		out = strings.ReplaceAll(out, "ws://localhost:"+port, wsScheme+"://"+incomingHost)
	}
	return out
}

func rewriteBootHTMLForLAN(html, targetHost string, targetPort int, incomingHost string, incomingPort int) string {
	return rewriteBootHTMLForLANWithScheme(html, targetHost, targetPort, "http", incomingHost, incomingPort, false)
}

func rewriteBootHTMLForLANWithMode(html, targetHost string, targetPort int, incomingHost string, incomingPort int, forceMobileClient bool) string {
	return rewriteBootHTMLForLANWithScheme(html, targetHost, targetPort, "http", incomingHost, incomingPort, forceMobileClient)
}

func rewriteBootHTMLForLANWithScheme(html, targetHost string, targetPort int, incomingScheme, incomingHost string, incomingPort int, forceMobileClient bool) string {
	out := rewriteLoopbackOriginStringWithScheme(html, targetHost, incomingScheme, incomingHost)
	if targetPort > 0 && incomingPort > 0 && targetPort != incomingPort {
		out = strings.ReplaceAll(out, fmt.Sprintf(`"enginePort":%d`, targetPort), fmt.Sprintf(`"enginePort":%d`, incomingPort))
		out = strings.ReplaceAll(out, fmt.Sprintf(`"enginePort":"%d"`, targetPort), fmt.Sprintf(`"enginePort":"%d"`, incomingPort))
	}
	const desktopPlatformInit = `window.__AG_DESKTOP_PLATFORM__="windows";`
	const desktopPlatformInitNoSemi = `;window.__AG_DESKTOP_PLATFORM__="windows"`
	lanRemotePlatformInit := `window.__AG_LAN_REMOTE_CLIENT__=true;if(!(navigator.maxTouchPoints>0&&/Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent||""))){window.__AG_DESKTOP_PLATFORM__="windows";}`
	if forceMobileClient {
		lanRemotePlatformInit = `window.__AG_LAN_REMOTE_CLIENT__=true;window.__AG_DIRECT_REMOTE__=true;`
	}
	if !strings.Contains(out, `__AG_LAN_REMOTE_CLIENT__`) {
		if strings.Contains(out, desktopPlatformInit) {
			out = strings.Replace(out, desktopPlatformInit, lanRemotePlatformInit, 1)
		} else if strings.Contains(out, desktopPlatformInitNoSemi) {
			out = strings.Replace(out, desktopPlatformInitNoSemi, `;`+strings.TrimSuffix(lanRemotePlatformInit, `;`), 1)
		}
	}
	return out
}

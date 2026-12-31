// Package workbench implements Paragrav Desktop's loopback HTTP front-door
// (default http://127.0.0.1:45259). It serves web/ with AppHtmlInjector boot
// parity, hosts the synchronous /__paragrav_bridge/* and SSE /__paragrav_events
// endpoints, reverse-proxies ConnectRPC and /connect-websocket to Core,
// proxies Standalone UI AI/Sys calls to the System Gateway, and provides a
// loopback-guarded sidecar proxy.
package workbench

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/assets"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// Options configures a Paragrav Desktop Workbench HTTP server.
type Options struct {
	// Port is the loopback TCP port to listen on. Defaults to
	// config.DefaultWorkbenchPort (45259) when negative; 0 binds an ephemeral
	// loopback port (useful in tests).
	Port int

	// WebDir is the path to Paragrav's web/ directory (containing index.html).
	// When empty, the server falls back to Standalone UI.
	WebDir string

	// Paths supplies isolated Windows directories injected into window.__APP_CONFIG__.
	Paths *config.Paths

	// Ports holds the active session PortPlan for health reporting and sidecar exclusions.
	Ports config.PortPlan

	// Tokens holds the per-boot BridgeToken, GatewayToken, and CSRFToken.
	Tokens *config.SessionTokens

	// Prefs optionally provides persisted desktop preferences (e.g. WorkspaceRoot).
	Prefs *config.PrefsStore

	// Core supervises the optional Windows language_server.exe process.
	Core contracts.CoreSupervisor

	// Gateway owns port 45260 (System Gateway, BYOK & Local AI inference).
	Gateway contracts.GatewayService

	// LocalAI optionally reports Local AI status in /__paragrav_health.
	LocalAI contracts.LocalAIService

	// Bridge handles the 86 synchronous window.Android.* calls and boot metadata.
	Bridge contracts.BridgeDispatcher

	// Events fans out the 17 native->JS callbacks over /__paragrav_events SSE.
	Events contracts.EventPublisher

	// Notifications optionally exposes native notification history for /__paragrav_health.
	Notifications contracts.NotificationHistory

	// Updater optionally provides built-in GitHub Releases auto-updates over /__paragrav_updates/*.
	Updater contracts.UpdaterService

	// CoreDownloader optionally provides 1-click official Windows core download over /__paragrav_core/*.
	CoreDownloader contracts.CoreDownloaderService

	// RemoteTunnel optionally provides Cloudflare Quick Tunnel + Tailscale Serve
	// auto-detection over /__paragrav_remote_tunnel/*.
	RemoteTunnel contracts.RemoteTunnelService

	// OpenCode optionally provides the second engine supervisor + binary downloader over /__paragrav_opencode/* and /__oc_api/*.
	OpenCode           contracts.OpenCodeService
	OpenCodeDownloader contracts.OpenCodeDownloaderService
	OpenCodeSwitcher   contracts.OpenCodeSwitcher

	// ForceStandalone forces Standalone UI on StartURL() and "/" (e.g. --no-core).
	ForceStandalone bool

	// NativeTitlebar falls back to the classic Win32 OS titlebar when true;
	// false (default) uses Paragrav's integrated 38px Windows 11 titlebar.
	NativeTitlebar bool
}

// Server fulfills contracts.WorkbenchService over 127.0.0.1.
type Server struct {
	opts Options

	mu           sync.RWMutex
	ln           net.Listener
	httpServer   *http.Server
	boundPort    int
	started      bool
	shutdownCh   chan struct{}
	assetVersion string
	webDirCanon  string

	mainJSCacheMu      sync.RWMutex
	mainJSCachePath    string
	mainJSCacheSize    int64
	mainJSCacheModUnix int64
	mainJSCacheBytes   []byte

	notifMu    sync.RWMutex
	notifCount int
	lastNotif  *contracts.NotificationRecord

	handler       http.Handler
	coreTransport *http.Transport
	gwTransport   *http.Transport
	ocTransport   *http.Transport
	sidecarProxy  *sidecarProxy

	uiSecret string

	ocTokenOnce sync.Once
	ocTokenVal  string
}

// Compile-time interface check.
var _ contracts.WorkbenchService = (*Server)(nil)

// New constructs a Workbench Server. Call Start(ctx) to listen on loopback, or
// inspect Handler() directly in httptest tests.
func New(opts Options) (*Server, error) {
	if opts.Port < 0 {
		opts.Port = config.DefaultWorkbenchPort
	}
	if opts.Ports.WorkbenchPort == 0 && opts.Port > 0 {
		opts.Ports.WorkbenchPort = opts.Port
	}

	var webDirCanon string
	if strings.TrimSpace(opts.WebDir) != "" {
		abs, err := filepath.Abs(opts.WebDir)
		if err != nil {
			return nil, fmt.Errorf("resolve web dir: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			webDirCanon = resolved
		} else {
			webDirCanon = abs
		}
		opts.WebDir = abs
	}

	s := &Server{
		opts:          opts,
		boundPort:     opts.Port,
		shutdownCh:    make(chan struct{}),
		webDirCanon:   webDirCanon,
		coreTransport: newLoopbackCoreTransport(),
		gwTransport:   newLoopbackPlainTransport(),
		ocTransport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          16,
			IdleConnTimeout:       60 * time.Second,
			DisableCompression:    true,
			ForceAttemptHTTP2:     false,
			ResponseHeaderTimeout: 0,
		},
		sidecarProxy: newSidecarProxy(),
	}
	if err := s.initUISecret(); err != nil {
		return nil, fmt.Errorf("generate workbench UI secret: %w", err)
	}
	s.assetVersion = ComputeWebAssetVersion(opts.WebDir, config.AppVersionCode, assets.AssetVersion())
	s.handler = http.HandlerFunc(s.serveHTTP)
	return s, nil
}

// Start binds 127.0.0.1:<Port> and begins serving requests in a background goroutine.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	port := s.opts.Port
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("workbench listen %s: %w", addr, err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if ok {
		s.boundPort = tcpAddr.Port
	}
	s.ln = ln
	s.shutdownCh = make(chan struct{})
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 15 * time.Second,
	}
	s.httpServer = srv
	s.started = true
	s.mu.Unlock()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// Listener closed unexpectedly; stop gracefully.
			_ = s.Stop(context.Background())
		}
	}()

	if ctx != nil && ctx.Done() != nil {
		stopCh := s.shutdownCh
		go func() {
			select {
			case <-ctx.Done():
				_ = s.Stop(context.Background())
			case <-stopCh:
			}
		}()
	}
	return nil
}

// Stop gracefully closes the HTTP server, SSE streams, and idle proxy connections.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	srv := s.httpServer
	shutdownCh := s.shutdownCh
	s.started = false
	s.httpServer = nil
	s.ln = nil
	s.mu.Unlock()

	select {
	case <-shutdownCh:
	default:
		close(shutdownCh)
	}

	s.coreTransport.CloseIdleConnections()
	s.gwTransport.CloseIdleConnections()
	if s.ocTransport != nil {
		s.ocTransport.CloseIdleConnections()
	}
	s.sidecarProxy.closeIdle()

	if srv == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	shutdownCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return srv.Close()
	}
	return nil
}

// Port returns the bound loopback port (or configured port before Start).
func (s *Server) Port() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.boundPort > 0 {
		return s.boundPort
	}
	return s.opts.Port
}

// BaseURL returns the Chromium Secure Context loopback base URL (http://127.0.0.1:<port>).
func (s *Server) BaseURL() string {
	p := s.Port()
	if p <= 0 {
		return "http://127.0.0.1"
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p)
}

// StartURL returns the initial URL the WebView2 window should navigate to.
// In real Core mode this is "/?hostTheme=<mode>"; in --no-core / Standalone
// fallback mode this is "/__paragrav_standalone?hostTheme=<mode>&useWebSocket=false".
func (s *Server) StartURL() string {
	if s.isOpenCodeEngineActive() {
		return s.BaseURL() + "/"
	}
	themeMode := s.hostThemeMode()
	q := url.Values{}
	q.Set("hostTheme", themeMode)
	if s.isStandaloneMode() {
		q.Set("useWebSocket", "false")
		return s.BaseURL() + "/__paragrav_standalone?" + q.Encode()
	}
	return s.BaseURL() + "/?" + q.Encode()
}

// Handler returns the root http.Handler for direct testing or embedding.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) isStandaloneMode() bool {
	if s.opts.ForceStandalone {
		return true
	}
	if s.opts.WebDir == "" {
		return true
	}
	if s.opts.Core != nil && s.opts.Core.Mode() == contracts.CoreModeStandalone {
		return true
	}
	return false
}

func (s *Server) effectiveMode() contracts.CoreMode {
	if s.isStandaloneMode() {
		return contracts.CoreModeStandalone
	}
	if s.opts.Core != nil {
		return s.opts.Core.Mode()
	}
	return contracts.CoreModeReal
}

func (s *Server) hostThemeMode() string {
	if s.opts.Bridge != nil {
		if m := strings.TrimSpace(s.opts.Bridge.GetThemeMode()); m != "" {
			return config.NormalizeThemeMode(m)
		}
	}
	if s.opts.Prefs != nil {
		return config.NormalizeThemeMode(s.opts.Prefs.Get().Theme)
	}
	return config.ThemeModeSystem
}

func (s *Server) resolvedTheme() string {
	if s.opts.Bridge != nil {
		if t := strings.ToLower(strings.TrimSpace(s.opts.Bridge.GetResolvedTheme())); t == "light" || t == "dark" {
			return t
		}
	}
	switch s.hostThemeMode() {
	case config.ThemeModeLight:
		return "light"
	case config.ThemeModeDark:
		return "dark"
	default:
		return s.systemTheme()
	}
}

func (s *Server) systemTheme() string {
	if s.opts.Bridge != nil {
		if t := strings.ToLower(strings.TrimSpace(s.opts.Bridge.GetSystemTheme())); t == "light" || t == "dark" {
			return t
		}
	}
	return "dark"
}

func (s *Server) bridgeToken() string {
	if s.opts.Bridge != nil {
		if tok := s.opts.Bridge.BridgeToken(); tok != "" {
			return tok
		}
	}
	if s.opts.Tokens != nil {
		return s.opts.Tokens.BridgeToken
	}
	return ""
}

func (s *Server) csrfToken() string {
	if s.opts.Tokens != nil && s.opts.Tokens.CSRFToken != "" {
		return s.opts.Tokens.CSRFToken
	}
	return "agy-standalone-token"
}

func (s *Server) gatewayToken() string {
	if s.opts.Gateway != nil {
		if tok := s.opts.Gateway.GatewayToken(); tok != "" {
			return tok
		}
	}
	if s.opts.Tokens != nil {
		return s.opts.Tokens.GatewayToken
	}
	return ""
}

func (s *Server) gatewayPort() int {
	if s.opts.Gateway != nil && s.opts.Gateway.Port() > 0 {
		return s.opts.Gateway.Port()
	}
	return s.opts.Ports.GatewayPort
}

func (s *Server) localAIPort() int {
	if s.opts.LocalAI != nil && s.opts.LocalAI.ActivePort() > 0 {
		return s.opts.LocalAI.ActivePort()
	}
	return s.opts.Ports.LocalAIPort
}

func (s *Server) shutdownSignal() <-chan struct{} {
	s.mu.RLock()
	ch := s.shutdownCh
	s.mu.RUnlock()
	return ch
}

// effectiveBaseAndPort derives the client-visible http://127.0.0.1:<port> origin
// for boot injection, preferring the bound port or falling back to r.Host in
// httptest scenarios where Start() was not called.
func (s *Server) effectiveBaseAndPort(r *http.Request) (string, int) {
	p := s.Port()
	if p > 0 {
		return fmt.Sprintf("http://127.0.0.1:%d", p), p
	}
	if r != nil && r.Host != "" {
		host, portStr, err := net.SplitHostPort(r.Host)
		if err == nil {
			var parsed int
			if _, scanErr := fmt.Sscanf(portStr, "%d", &parsed); scanErr == nil && parsed > 0 {
				if isLoopbackHost(host) {
					return fmt.Sprintf("http://127.0.0.1:%d", parsed), parsed
				}
			}
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%d", config.DefaultWorkbenchPort), config.DefaultWorkbenchPort
}

// serveHTTP is the central router for the Paragrav Desktop Workbench front-door.
func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": "internal workbench error",
			})
		}
	}()

	path := r.URL.Path

	if !s.isAllowedWorkbenchHost(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "Forbidden host",
		})
		return
	}

	// 1. Paragrav Desktop internal endpoints (always handled locally).
	switch {
	case strings.HasPrefix(path, "/__paragrav_bridge/"):
		s.handleBridge(w, r)
		return
	case path == "/__paragrav_events":
		s.handleEvents(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_assets/"):
		s.handleEmbeddedAsset(w, r)
		return
	case path == "/__paragrav_health":
		s.handleHealth(w, r)
		return
	case path == "/__paragrav_core_recovery":
		s.handleCoreRecovery(w, r)
		return
	case path == "/__paragrav_standalone" || path == "/__paragrav_standalone/":
		s.handleStandalonePage(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_ai/"):
		s.handleGatewayAIProxy(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_sys/"):
		s.handleGatewaySysProxy(w, r)
		return
	case path == "/__paragrav_sidecar/register":
		s.handleSidecarRegister(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_sidecar/"):
		s.handleSidecarProxy(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_updates/"):
		s.handleUpdates(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_core/"):
		s.handleCoreDownload(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_remote_tunnel/"):
		s.handleRemoteTunnel(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_opencode"):
		s.handleOpenCodeStatic(w, r)
		return
	case path == "/__oc_android_boot.js":
		s.handleOpenCodeBootScript(w, r)
		return
	case strings.HasPrefix(path, "/__oc_api/"):
		s.handleOpenCodeAPI(w, r)
		return
	case strings.HasPrefix(path, "/__paragrav_engine/"):
		s.handleOpenCodeEngine(w, r)
		return
	}

	// 1b. When OpenCode engine is active, serve OpenCode's official built-in v2
	// web SPA (HTML, assets, /api/* REST/SSE, /__file_raw, and WebSockets) on the
	// same loopback origin — matching Android's OpenCodeEngineProxy.kt 1:1.
	if s.isOpenCodeEngineActive() {
		s.handleOpenCodeNativeSPA(w, r)
		return
	}

	// 2. WebSocket upgrade tunnel (/connect-websocket or any Upgrade: websocket).
	if path == "/connect-websocket" || strings.Contains(path, "connect-websocket") || isWebSocketUpgrade(r) {
		s.handleWebSocketTunnel(w, r)
		return
	}

	// 3. Explicit ConnectRPC / Core API routes -> always proxy to Core.
	if isCoreAPIRoute(path) {
		s.handleCoreProxy(w, r)
		return
	}

	// 4. Root HTML document ("/" or "/index.html").
	if path == "/" || path == "/index.html" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.handleCoreProxy(w, r)
			return
		}
		if s.opts.OpenCodeSwitcher != nil && s.opts.OpenCodeSwitcher.ActiveEngine() == "opencode" {
			if !s.requireUISession(w, r) {
				return
			}
			http.Redirect(w, r, "/__paragrav_opencode/", http.StatusFound)
			return
		}
		if s.isStandaloneMode() && r.URL.Query().Get("workbench") != "1" {
			s.handleStandalonePage(w, r)
			return
		}
		s.handleWorkbenchIndex(w, r)
		return
	}

	// 5. Static web/ assets (GET/HEAD only, matching LocalAssetServer.kt).
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && s.tryServeWebStatic(w, r) {
		return
	}

	// 6. Any non-static API route falls through to Core reverse proxy.
	s.handleCoreProxy(w, r)
}

func isCoreAPIRoute(path string) bool {
	return strings.HasPrefix(path, "/exa.") ||
		strings.HasPrefix(path, "/jetski.") ||
		strings.Contains(path, "Service/")
}

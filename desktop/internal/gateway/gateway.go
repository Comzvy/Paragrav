// Package gateway implements Paragrav Desktop's loopback System & AI Gateway
// (default 127.0.0.1:45260), fulfilling contracts.GatewayService:
//   - Strict 127.0.0.1 binding with atomic gateway.token (owner-only ACL) & gateway.port
//   - Security guards: Origin 403, 64 MiB request body 413, constant-time token auth
//   - SSRF-guarded CONNECT and absolute-URI HTTP forward proxy
//   - Direct embedded mount of agy/pkg/byok.HybridProxyServer on /cloudcode/*
//   - Pure-BYOK & Local AI router (/v1/*, /v1beta/*, /models, /chat/completions, /messages)
//   - System Gateway (/gateway/*) including Windows PowerShell/cmd exec and Win32 delegation
package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

const (
	// MaxRequestBodyBytes is the hard 64 MiB cap on incoming request bodies.
	MaxRequestBodyBytes = int64(64 * 1024 * 1024)

	HeaderGatewayToken  = "X-Agy-Gateway-Token"
	HeaderAuthorization = "Authorization"
	HeaderGoogAPIKey    = "x-goog-api-key"

	LocalHFProfileID   = "local-huggingface"
	LocalHFProfileName = "Local (llama.cpp)"
	BYOKSetupModelID   = "byok-setup-required"

	maxTokenFileBytes   = 4096
	defaultLogRingCap   = 500
	defaultCmdRingCap   = 200
	defaultReadHdrTime  = 30 * time.Second
	defaultIdleTime     = 90 * time.Second
	defaultShutdownWait = 3 * time.Second
)

// Compile-time interface check.
var _ contracts.GatewayService = (*Server)(nil)

// LocalAIEnsurer is an optional lifecycle hook (satisfied by *localai.Service)
// that ensures the Paragrav-managed llama-server.exe process is running and
// healthy before the gateway dials Local AI inference endpoints.
type LocalAIEnsurer interface {
	EnsureRunning(ctx context.Context, modelHint string) error
}

// Options configures a new Paragrav Desktop System & AI Gateway server.
type Options struct {
	Paths    *config.Paths
	PortPlan config.PortPlan
	Tokens   *config.SessionTokens
	Win32    contracts.Win32Host
	Events   contracts.EventPublisher

	// Optional overrides (primarily for testing or custom deployments).
	CloudCodeHosts      []string
	MaxRequestBodyBytes int64
	BrowserCDPPort      int
	BrowserCDPMode      string
	RemoteHost          contracts.RemoteHostService
	LocalAI             LocalAIEnsurer
}

// Server implements contracts.GatewayService on strict loopback 127.0.0.1.
type Server struct {
	paths         *config.Paths
	requestedPort int
	localAIPort   int
	maxBodyBytes  int64
	gatewayToken  string
	win32         contracts.Win32Host
	events        contracts.EventPublisher

	browserMu      sync.RWMutex
	browserCDPPort int
	browserCDPMode string

	remoteHostMu sync.RWMutex
	remoteHost   contracts.RemoteHostService

	localAIMu sync.RWMutex
	localAI   LocalAIEnsurer

	mu             sync.RWMutex
	running        bool
	ready          bool
	boundPort      int
	publishedToken string
	listener       net.Listener
	httpServer     *http.Server

	aiWriteMu             sync.Mutex
	aiMu                  sync.RWMutex
	aiConfig              map[string]any
	pendingSlotMap        map[string]int
	aiConfigFilePath      string
	capSyncMu             sync.Mutex
	syncedCapKeys         map[string]bool
	aiConfigExists        bool
	aiConfigMtimeNs       int64
	aiConfigSize          int64
	aiExternalSyncPending bool

	health      *byok.AiProfileHealth
	hybridProxy *byok.HybridProxyServer

	upstreamTransport *http.Transport
	upstreamClient    *http.Client

	logs       *logRingBuffer
	cmdHistory *commandHistory
	wakelocks  *wakeLockManager

	tunnelMu      sync.Mutex
	activeTunnels map[net.Conn]struct{}

	crashMu     sync.RWMutex
	latestCrash *string

	// Test hooks (unexported; nil/false in production).
	proxyAllowPrivateForTest bool
	proxyResolverForTest     func(ctx context.Context, host string) ([]net.IPAddr, error)
}

type gatewayByokLogger struct {
	logs *logRingBuffer
}

func (l gatewayByokLogger) Info(msg string) {
	if l.logs != nil {
		l.logs.Append("byok", "INFO", byok.RedactSecrets(msg))
	}
}

func (l gatewayByokLogger) Warn(msg string) {
	if l.logs != nil {
		l.logs.Append("byok", "WARN", byok.RedactSecrets(msg))
	}
}

// New constructs a configured Gateway Server ready for Start(ctx).
func New(opts Options) (*Server, error) {
	gwToken := ""
	if opts.Tokens != nil {
		gwToken = strings.TrimSpace(opts.Tokens.GatewayToken)
	}
	if gwToken == "" {
		var err error
		gwToken, err = config.GenerateHexToken(32)
		if err != nil {
			return nil, fmt.Errorf("generate gateway token: %w", err)
		}
	}

	maxBody := opts.MaxRequestBodyBytes
	if maxBody <= 0 {
		maxBody = MaxRequestBodyBytes
	}

	localPort := opts.PortPlan.LocalAIPort
	if localPort <= 0 {
		localPort = config.DefaultLocalAIPort
	}

	cdpPort := opts.BrowserCDPPort
	cdpMode := strings.TrimSpace(opts.BrowserCDPMode)
	if cdpPort <= 0 {
		cdpPort = -1
		if cdpMode == "" {
			cdpMode = "stopped"
		}
	} else if cdpMode == "" {
		cdpMode = "active"
	}

	cfgPath := ""
	if opts.Paths != nil {
		cfgPath = strings.TrimSpace(opts.Paths.BYOKConfigFile)
	}

	var initialCfg map[string]any
	var initialSlotMap map[string]int
	if cfgPath != "" {
		loaded, err := byok.LoadStoredState(cfgPath)
		if err == nil && loaded != nil {
			initialCfg = loaded.Config
			initialSlotMap = loaded.SlotMap
		}
	}
	if initialCfg == nil {
		initialCfg = byok.BuildDefaultConfig()
	}
	initialCfg = byok.MigrateAndNormalizeConfig(initialCfg)
	if initialSlotMap == nil {
		initialSlotMap = map[string]int{}
	}

	logs := newLogRingBuffer(defaultLogRingCap)
	health := byok.NewAiProfileHealth()

	s := &Server{
		paths:            opts.Paths,
		requestedPort:    opts.PortPlan.GatewayPort,
		localAIPort:      localPort,
		maxBodyBytes:     maxBody,
		gatewayToken:     gwToken,
		win32:            opts.Win32,
		events:           opts.Events,
		browserCDPPort:   cdpPort,
		browserCDPMode:   cdpMode,
		remoteHost:       opts.RemoteHost,
		localAI:          opts.LocalAI,
		aiConfig:         initialCfg,
		aiConfigFilePath: cfgPath,
		health:           health,
		logs:             logs,
		cmdHistory:       newCommandHistory(defaultCmdRingCap),
		wakelocks:        newWakeLockManager(opts.Win32),
	}
	s.recordAIConfigFileStat()

	// Pure in-memory mode (no Paths) publishes the token immediately so Handler()
	// can be exercised directly with httptest without disk files. When Paths is
	// configured, Start() writes logs/gateway.token and reads it back (fail-closed).
	if opts.Paths == nil {
		s.publishedToken = gwToken
	}

	persistSlots := cfgPath != ""
	var beforeCatalog func(context.Context)
	if opts.Paths != nil {
		beforeCatalog = s.ensureCapabilitiesSyncedOnce
	}
	hybrid, err := byok.NewHybridProxyServer(byok.ServerOptions{
		Host:                "127.0.0.1",
		Port:                opts.PortPlan.GatewayPort,
		ServiceName:         byok.ServiceDesktop,
		ConfigPath:          cfgPath,
		CloudCodeHosts:      opts.CloudCodeHosts,
		InitialConfig:       cloneMap(initialCfg),
		InitialSlotMap:      initialSlotMap,
		GetState:            s.snapshotStateForHybrid,
		PersistSlots:        &persistSlots,
		MaxRequestBodyBytes: maxBody,
		Health:              health,
		Logger:              gatewayByokLogger{logs: logs},
		EnsureLocalModel:    s.ensureLocalAIForModel,
		BeforeCatalogInject: beforeCatalog,
		AuthToken:           gwToken,
	})
	if err != nil {
		return nil, fmt.Errorf("init embedded hybrid proxy: %w", err)
	}
	s.hybridProxy = hybrid
	s.upstreamTransport, s.upstreamClient = s.newAIUpstreamClient()

	return s, nil
}

// Start binds strictly to 127.0.0.1:<port>, writes gateway.token (owner-only ACL)
// and gateway.port synchronously, and begins serving requests.
func (s *Server) Start(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	requestedPort := s.requestedPort
	s.mu.Unlock()

	ln, boundPort, err := bindLoopbackCandidates(requestedPort)
	if err != nil {
		s.logs.Append("gateway", "WARN", fmt.Sprintf("Gateway bind failed on port %d: %v", requestedPort, err))
		return err
	}

	publishedTok := s.gatewayToken
	if s.paths != nil {
		publishedTok, err = s.publishGatewayFiles(boundPort)
		if err != nil {
			_ = ln.Close()
			return err
		}
	}

	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: defaultReadHdrTime,
		IdleTimeout:       defaultIdleTime,
	}

	s.mu.Lock()
	s.listener = ln
	s.httpServer = httpSrv
	s.boundPort = boundPort
	s.publishedToken = publishedTok
	s.running = true
	s.ready = true
	s.mu.Unlock()

	if s.hybridProxy != nil {
		s.hybridProxy.SetBoundPort(boundPort)
	}

	s.logs.Append("gateway", "INFO", fmt.Sprintf("System Gateway listening on http://127.0.0.1:%d/gateway", boundPort))

	go func() {
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			s.logs.Append("gateway", "WARN", fmt.Sprintf("Gateway HTTP server exited: %v", serveErr))
		}
	}()

	return nil
}

// Stop gracefully shuts down the HTTP server, cancels active hybrid proxy
// streams, and releases any held wakelock leases.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.running && s.httpServer == nil {
		s.ready = false
		s.mu.Unlock()
		s.wakelocks.ReleaseAll()
		s.closeActiveTunnels()
		return nil
	}
	s.running = false
	s.ready = false
	httpSrv := s.httpServer
	ln := s.listener
	s.httpServer = nil
	s.listener = nil
	s.mu.Unlock()

	s.wakelocks.ReleaseAll()
	s.closeActiveTunnels()

	if rh := s.RemoteHost(); rh != nil {
		_ = rh.Stop(ctx)
	}

	if s.hybridProxy != nil {
		_ = s.hybridProxy.Stop(250 * time.Millisecond)
	}
	if s.upstreamTransport != nil {
		s.upstreamTransport.CloseIdleConnections()
	}

	var firstErr error
	if httpSrv != nil {
		shutdownCtx := ctx
		var cancel context.CancelFunc
		if shutdownCtx == nil {
			shutdownCtx, cancel = context.WithTimeout(context.Background(), defaultShutdownWait)
			defer cancel()
		}
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			firstErr = err
			_ = httpSrv.Close()
		}
	} else if ln != nil {
		_ = ln.Close()
	}

	s.logs.Append("gateway", "INFO", "System Gateway stopped.")
	return firstErr
}

// IsReady returns true once the loopback listener is bound and state files are published.
func (s *Server) IsReady() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ready
}

// Port returns the active bound loopback TCP port (or requested port before Start).
func (s *Server) Port() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.boundPort > 0 {
		return s.boundPort
	}
	return s.requestedPort
}

// GatewayToken returns the per-boot 256-bit hex gateway token.
func (s *Server) GatewayToken() string {
	return s.gatewayToken
}

// Handler returns the root http.Handler for the gateway server.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

// RemoteHost returns the attached LAN Remote Control Host (if configured).
func (s *Server) RemoteHost() contracts.RemoteHostService {
	s.remoteHostMu.RLock()
	defer s.remoteHostMu.RUnlock()
	return s.remoteHost
}

// SetRemoteHost attaches or replaces the LAN Remote Control Host exposed via
// /gateway remote_host_* commands.
func (s *Server) SetRemoteHost(rh contracts.RemoteHostService) {
	s.remoteHostMu.Lock()
	s.remoteHost = rh
	s.remoteHostMu.Unlock()
}

// LocalAIEnsurer returns the attached on-demand Local AI runner (if configured).
func (s *Server) LocalAIEnsurer() LocalAIEnsurer {
	s.localAIMu.RLock()
	defer s.localAIMu.RUnlock()
	return s.localAI
}

// SetLocalAIEnsurer attaches or replaces the on-demand Local AI runner used to
// auto-start llama-server.exe before /cloudcode/* and /v1/* Local AI inference.
func (s *Server) SetLocalAIEnsurer(ensurer LocalAIEnsurer) {
	s.localAIMu.Lock()
	s.localAI = ensurer
	s.localAIMu.Unlock()
}

func (s *Server) ensureLocalAIForModel(ctx context.Context, modelHint string) error {
	ensurer := s.LocalAIEnsurer()
	if ensurer == nil {
		return nil
	}
	if err := ensurer.EnsureRunning(ctx, modelHint); err != nil {
		s.logs.Append("localai", "WARN", fmt.Sprintf("On-demand Local AI start failed for %q: %v", modelHint, err))
		return err
	}
	return nil
}

// SetBrowserCDPStatus updates the status reported by POST /gateway {"command":"browser_status"}.
func (s *Server) SetBrowserCDPStatus(port int, mode string) {
	s.browserMu.Lock()
	defer s.browserMu.Unlock()
	s.browserCDPPort = port
	if strings.TrimSpace(mode) != "" {
		s.browserCDPMode = strings.TrimSpace(mode)
	} else if port > 0 {
		s.browserCDPMode = "active"
	} else {
		s.browserCDPMode = "stopped"
	}
}

// RecordCrash stores the latest crash diagnostic string exposed by /gateway/crash.
func (s *Server) RecordCrash(details string) {
	trimmed := strings.TrimSpace(details)
	s.crashMu.Lock()
	defer s.crashMu.Unlock()
	if trimmed == "" {
		s.latestCrash = nil
		return
	}
	cp := trimmed
	s.latestCrash = &cp
}

// RecentLogs returns up to tail recent structured log entries.
func (s *Server) RecentLogs(tail int) []contracts.LogEntry {
	return s.logs.Recent(tail)
}

// RecentCommands returns up to limit recent command execution records.
func (s *Server) RecentCommands(limit int) []contracts.CommandRecord {
	return s.cmdHistory.Recent(limit)
}

// GetCommandByID looks up a recorded command execution by ID.
func (s *Server) GetCommandByID(id string) (*contracts.CommandRecord, bool) {
	return s.cmdHistory.GetByID(id)
}

func (s *Server) publishGatewayFiles(boundPort int) (string, error) {
	logsDir := strings.TrimSpace(s.paths.LogsDir)
	tokenFile := strings.TrimSpace(s.paths.GatewayTokenFile)
	if tokenFile == "" && logsDir != "" {
		tokenFile = filepath.Join(logsDir, "gateway.token")
	}
	portFile := strings.TrimSpace(s.paths.GatewayPortFile)
	if portFile == "" && logsDir != "" {
		portFile = filepath.Join(logsDir, "gateway.port")
	}

	if tokenFile == "" {
		return "", errors.New("gateway token file path is empty")
	}

	// Write owner-only ACL gateway.token BEFORE publishing gateway.port.
	if err := config.WriteSecretFileAtomic(tokenFile, []byte(s.gatewayToken+"\n")); err != nil {
		return "", fmt.Errorf("write gateway.token: %w", err)
	}

	// Fail-closed readback verification: the gate only trusts what is readable on disk.
	readBack, err := readPublishedTokenFile(tokenFile)
	if err != nil || !config.ConstantTimeEqual(s.gatewayToken, readBack) {
		s.logs.Append("gateway", "WARN", "gateway.token readback verification failed; gateway auth will fail closed")
		return "", fmt.Errorf("verify gateway.token readback: %w", err)
	}

	if portFile != "" {
		if err := config.WriteTextFileAtomic(portFile, []byte(fmt.Sprintf("%d\n", boundPort))); err != nil {
			return "", fmt.Errorf("write gateway.port: %w", err)
		}
	}
	return readBack, nil
}

func readPublishedTokenFile(tokenFile string) (string, error) {
	f, err := os.Open(tokenFile)
	if err != nil {
		return "", err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxTokenFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxTokenFileBytes {
		return "", errors.New("gateway.token exceeds maximum size")
	}
	tok := strings.TrimSpace(string(data))
	if tok == "" {
		return "", errors.New("gateway.token is empty")
	}
	return tok, nil
}

// BuildBindPortCandidates returns the ordered candidate port list avoiding
// Remote Relay reserved ports (45262, 45264) and terminating with ephemeral 0.
func BuildBindPortCandidates(preferred int) []int {
	if preferred <= 0 {
		return []int{0}
	}
	raw := []int{
		preferred,
		config.DefaultGatewayAlt1,
		config.DefaultGatewayAlt2,
		0,
	}
	seen := make(map[int]bool, len(raw))
	out := make([]int, 0, len(raw))
	for _, p := range raw {
		if p == config.DefaultRemoteRelayPort || p == config.DefaultRemoteRelayAlt {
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

func bindLoopbackCandidates(preferred int) (net.Listener, int, error) {
	candidates := BuildBindPortCandidates(preferred)
	var lastErr error
	for _, cand := range candidates {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cand))
		if err != nil {
			lastErr = err
			continue
		}
		tcpAddr, ok := ln.Addr().(*net.TCPAddr)
		if !ok || tcpAddr.Port <= 0 {
			_ = ln.Close()
			lastErr = errors.New("bound listener has invalid TCP address")
			continue
		}
		return ln, tcpAddr.Port, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no available loopback port for System Gateway")
	}
	return nil, 0, lastErr
}

// ---------------------------------------------------------------------------
// Root HTTP Dispatch & Security Guards
// ---------------------------------------------------------------------------

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			if s.logs != nil {
				s.logs.Append("gateway", "ERROR", fmt.Sprintf("recovered panic in HTTP handler %s %s: %v", r.Method, r.URL.Path, rec))
			}
			writeGatewayJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": "internal gateway error",
			})
		}
	}()

	// 1. Block ANY non-empty Origin header with HTTP 403 JSON (CSRF defense).
	if HasNonEmptyOriginHeader(r.Header) {
		writeGatewayJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "forbidden origin",
		})
		return
	}

	// 2. Enforce 64 MiB request body limit early when Content-Length is known.
	if r.Method != http.MethodConnect && r.ContentLength > s.maxBodyBytes {
		writePayloadTooLarge(w)
		return
	}

	// 3. Forward proxy CONNECT host:port (SSRF-guarded). Requires the gateway token.
	if strings.EqualFold(r.Method, http.MethodConnect) {
		if !s.isAuthorizedProxyRequest(r) {
			writeGatewayJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":    false,
				"error": "unauthorized",
			})
			return
		}
		s.handleConnectProxy(w, r)
		return
	}

	// 4. Forward proxy absolute-URI http://... (SSRF-guarded). Requires the gateway token.
	if isAbsoluteHTTPProxyRequest(r) {
		if !s.isAuthorizedProxyRequest(r) {
			writeGatewayJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":    false,
				"error": "unauthorized",
			})
			return
		}
		s.handleHTTPForwardProxy(w, r)
		return
	}

	reqPath := r.URL.Path
	if reqPath == "" {
		reqPath = "/"
	}

	// 5. Authenticate all gated gateway, model discovery, and inference routes
	//    using constant-time comparison before any route dispatch.
	if IsAuthRequiredPath(reqPath) && !s.isAuthorizedRequest(r) {
		writeGatewayJSON(w, http.StatusUnauthorized, map[string]any{
			"ok":    false,
			"error": "unauthorized",
		})
		return
	}

	cleanPath := cleanRoutePath(reqPath)

	// 6. Direct mount of agy/pkg/byok.HybridProxyServer on /cloudcode/*.
	//    Authenticated via either standard gateway token headers OR the per-boot
	//    derived path segment `/cloudcode/k<32-hex>/...` injected into language_server.
	if cleanPath == "/cloudcode" || strings.HasPrefix(cleanPath, "/cloudcode/") {
		s.mu.RLock()
		expectedToken := s.publishedToken
		s.mu.RUnlock()

		forwardReq := r
		if expectedToken != "" {
			expectedPathTok := byok.DeriveCloudCodePathToken(expectedToken)
			strippedPath, strippedRaw, pathAuthed := byok.StripAndValidateCloudCodePath(
				r.URL.Path, r.URL.RawPath, expectedPathTok,
			)
			if !pathAuthed && !s.isAuthorizedRequest(r) {
				writeGatewayJSON(w, http.StatusUnauthorized, map[string]any{
					"ok":    false,
					"error": "unauthorized",
				})
				return
			}
			if pathAuthed {
				cloned := r.Clone(r.Context())
				u := *r.URL
				u.Path = strippedPath
				u.RawPath = strippedRaw
				cloned.URL = &u
				forwardReq = cloned
			}
		}

		if s.hybridProxy == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]any{
				"ok":    false,
				"error": "hybrid proxy unavailable",
			})
			return
		}
		if tok := s.hybridProxy.AuthToken(); tok != "" {
			cloned := forwardReq.Clone(forwardReq.Context())
			cloned.Header = forwardReq.Header.Clone()
			byok.AttachByokAuth(cloned, tok)
			forwardReq = cloned
		}
		s.hybridProxy.ServeHTTP(w, forwardReq)
		return
	}

	// 7. Pure-BYOK & Local AI router.
	switch {
	case r.Method == http.MethodGet && (cleanPath == "/v1/models" || strings.HasPrefix(cleanPath, "/v1/models/") ||
		cleanPath == "/models" || strings.HasPrefix(cleanPath, "/models/")):
		s.handleGetOpenAIModels(w, r)
		return

	case r.Method == http.MethodGet && (cleanPath == "/v1beta/models" || strings.HasPrefix(cleanPath, "/v1beta/models/")):
		s.handleGetGenAIModels(w, r)
		return

	case r.Method == http.MethodPost && (cleanPath == "/v1/chat/completions" || strings.HasPrefix(cleanPath, "/v1/chat/completions/") ||
		cleanPath == "/chat/completions" || strings.HasPrefix(cleanPath, "/chat/completions/")):
		s.handlePostChatCompletions(w, r)
		return

	case r.Method == http.MethodPost && (cleanPath == "/v1/messages" || strings.HasPrefix(cleanPath, "/v1/messages/") ||
		cleanPath == "/messages" || strings.HasPrefix(cleanPath, "/messages/")):
		s.handlePostAnthropicMessages(w, r)
		return

	case r.Method == http.MethodPost && strings.HasPrefix(cleanPath, "/v1beta/"):
		s.handlePostGenAI(w, r)
		return
	}

	// 8. System Gateway /gateway endpoints.
	switch {
	case r.Method == http.MethodGet && (cleanPath == "/gateway/status" || strings.HasPrefix(cleanPath, "/gateway/status/")):
		writeGatewayJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"status": "online",
			"port":   s.Port(),
		})
		return

	case r.Method == http.MethodGet && (cleanPath == "/gateway/logs" || strings.HasPrefix(cleanPath, "/gateway/logs/")):
		tail := parsePositiveIntQuery(r, "tail", 50)
		writeGatewayJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"logs": s.RecentLogs(tail),
		})
		return

	case r.Method == http.MethodGet && (cleanPath == "/gateway/commands" || strings.HasPrefix(cleanPath, "/gateway/commands/")):
		limit := parsePositiveIntQuery(r, "limit", 20)
		writeGatewayJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"commands": s.RecentCommands(limit),
		})
		return

	case r.Method == http.MethodGet && (cleanPath == "/gateway/crash" || strings.HasPrefix(cleanPath, "/gateway/crash/")):
		writeGatewayJSON(w, http.StatusOK, map[string]any{
			"ok":    true,
			"crash": s.getLatestCrash(),
		})
		return

	case r.Method == http.MethodPost && (cleanPath == "/gateway" || strings.HasPrefix(cleanPath, "/gateway/")):
		s.handlePostGatewayCommand(w, r)
		return
	}

	writeGatewayJSON(w, http.StatusNotFound, map[string]any{
		"ok":    false,
		"error": "not found",
	})
}

func cleanRoutePath(raw string) string {
	p := raw
	if q := strings.IndexByte(p, '?'); q >= 0 {
		p = p[:q]
	}
	if p == "" {
		return "/"
	}
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	return cleaned
}

// HasNonEmptyOriginHeader returns true if any Origin header carries a non-blank value.
func HasNonEmptyOriginHeader(hdr http.Header) bool {
	if len(hdr) == 0 {
		return false
	}
	for k, vals := range hdr {
		if strings.EqualFold(strings.TrimSpace(k), "origin") {
			for _, v := range vals {
				if strings.TrimSpace(v) != "" {
					return true
				}
			}
		}
	}
	return false
}

// IsAuthRequiredPath returns true for all routes gated by the per-boot gateway token:
// /gateway*, /v1*, /v1beta*, /models*, /chat/completions*, /messages*.
func IsAuthRequiredPath(rawPath string) bool {
	if rawPath == "" {
		return false
	}
	if q := strings.IndexByte(rawPath, '?'); q >= 0 {
		rawPath = rawPath[:q]
	}
	check := func(p string) bool {
		return strings.HasPrefix(p, "/gateway") ||
			p == "/v1" || strings.HasPrefix(p, "/v1/") ||
			p == "/v1beta" || strings.HasPrefix(p, "/v1beta/") ||
			strings.HasPrefix(p, "/models") ||
			strings.HasPrefix(p, "/chat/completions") ||
			strings.HasPrefix(p, "/messages")
	}
	return check(rawPath) || check(cleanRoutePath(rawPath))
}

func (s *Server) isAuthorizedRequest(r *http.Request) bool {
	s.mu.RLock()
	expected := s.publishedToken
	s.mu.RUnlock()
	if expected == "" {
		return false
	}
	gwTok, bearerTok, apiKeyTok := extractPresentedTokens(r.Header)
	return config.ConstantTimeEqual(expected, gwTok) ||
		config.ConstantTimeEqual(expected, bearerTok) ||
		config.ConstantTimeEqual(expected, apiKeyTok)
}

func (s *Server) isAuthorizedProxyRequest(r *http.Request) bool {
	if s.isAuthorizedRequest(r) {
		return true
	}
	s.mu.RLock()
	expected := s.publishedToken
	s.mu.RUnlock()
	if expected == "" {
		return false
	}
	return config.ConstantTimeEqual(expected, extractProxyAuthorizationToken(r.Header))
}

func extractPresentedTokens(hdr http.Header) (gatewayTok, bearerTok, googAPIKey string) {
	for k, vals := range hdr {
		if len(vals) == 0 {
			continue
		}
		v := strings.TrimSpace(vals[0])
		if v == "" {
			continue
		}
		switch {
		case strings.EqualFold(k, HeaderGatewayToken):
			gatewayTok = v
		case strings.EqualFold(k, HeaderAuthorization):
			if len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
				bearerTok = strings.TrimSpace(v[7:])
			}
		case strings.EqualFold(k, HeaderGoogAPIKey):
			googAPIKey = v
		}
	}
	return gatewayTok, bearerTok, googAPIKey
}

func extractProxyAuthorizationToken(hdr http.Header) string {
	if hdr == nil {
		return ""
	}
	raw := strings.TrimSpace(hdr.Get("Proxy-Authorization"))
	if raw == "" {
		return ""
	}
	if len(raw) > 7 && strings.EqualFold(raw[:7], "Bearer ") {
		return strings.TrimSpace(raw[7:])
	}
	if len(raw) > 6 && strings.EqualFold(raw[:6], "Basic ") {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw[6:]))
		if err != nil {
			return ""
		}
		pair := string(decoded)
		if i := strings.IndexByte(pair, ':'); i >= 0 {
			user := pair[:i]
			pass := pair[i+1:]
			if pass != "" {
				return pass
			}
			return user
		}
		return pair
	}
	return raw
}

func (s *Server) readRequestBodyLimited(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > s.maxBodyBytes {
		writePayloadTooLarge(w)
		return nil, false
	}
	if r.Body == nil {
		return nil, true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, s.maxBodyBytes+1))
	if err != nil {
		writeGatewayJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "failed reading request body",
		})
		return nil, false
	}
	if int64(len(data)) > s.maxBodyBytes {
		writePayloadTooLarge(w)
		return nil, false
	}
	return data, true
}

func writePayloadTooLarge(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	writeGatewayJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
		"ok":    false,
		"error": "payload too large",
	})
}

func writeGatewayJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		data = []byte(`{"ok":false,"error":"json serialization failed"}`)
		status = http.StatusInternalServerError
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeGatewayRawJSON(w http.ResponseWriter, status int, body string) {
	data := []byte(body)
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (s *Server) getLatestCrash() any {
	s.crashMu.RLock()
	defer s.crashMu.RUnlock()
	if s.latestCrash == nil {
		return nil
	}
	return *s.latestCrash
}

// ---------------------------------------------------------------------------
// Ring Buffers for Logs & Command History
// ---------------------------------------------------------------------------

type logRingBuffer struct {
	mu      sync.Mutex
	cap     int
	entries []contracts.LogEntry
}

func newLogRingBuffer(capacity int) *logRingBuffer {
	if capacity <= 0 {
		capacity = defaultLogRingCap
	}
	return &logRingBuffer{
		cap:     capacity,
		entries: make([]contracts.LogEntry, 0, capacity),
	}
}

func (b *logRingBuffer) Append(source, level, message string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry := contracts.LogEntry{
		TimestampMs: time.Now().UnixMilli(),
		Source:      source,
		Level:       level,
		Message:     message,
	}
	if len(b.entries) >= b.cap {
		copy(b.entries, b.entries[1:])
		b.entries[len(b.entries)-1] = entry
	} else {
		b.entries = append(b.entries, entry)
	}
}

func (b *logRingBuffer) Recent(tail int) []contracts.LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tail <= 0 || tail > len(b.entries) {
		tail = len(b.entries)
	}
	start := len(b.entries) - tail
	out := make([]contracts.LogEntry, tail)
	copy(out, b.entries[start:])
	return out
}

type commandHistory struct {
	mu      sync.Mutex
	cap     int
	records []contracts.CommandRecord
}

func newCommandHistory(capacity int) *commandHistory {
	if capacity <= 0 {
		capacity = defaultCmdRingCap
	}
	return &commandHistory{
		cap:     capacity,
		records: make([]contracts.CommandRecord, 0, capacity),
	}
}

func (h *commandHistory) Record(rec contracts.CommandRecord) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.records) >= h.cap {
		copy(h.records, h.records[1:])
		h.records[len(h.records)-1] = rec
	} else {
		h.records = append(h.records, rec)
	}
}

func (h *commandHistory) Recent(limit int) []contracts.CommandRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	if limit <= 0 || limit > len(h.records) {
		limit = len(h.records)
	}
	// Return newest-first, matching Android CommandHistory.getRecent(limit)
	out := make([]contracts.CommandRecord, 0, limit)
	for i := len(h.records) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, h.records[i])
	}
	return out
}

func (h *commandHistory) GetByID(id string) (*contracts.CommandRecord, bool) {
	if strings.TrimSpace(id) == "" {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := len(h.records) - 1; i >= 0; i-- {
		if h.records[i].ID == id {
			cp := h.records[i]
			return &cp, true
		}
	}
	return nil, false
}

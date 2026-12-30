package core

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

var _ contracts.CoreSupervisor = (*Supervisor)(nil)

// Options configures a CoreSupervisor instance.
type Options struct {
	Paths              *config.Paths
	Ports              config.PortPlan
	Tokens             *config.SessionTokens
	Prefs              *config.PrefsStore
	WebDir             string
	ExplicitCoreBin    string
	NoCore             bool
	ExplicitSeedDir    string
	ExplicitAgentsPath string
	ThemeOverride      string
	Gateway            contracts.GatewayService
	Win32              contracts.Win32Host
	OnLogLine          func(line string)
	ReadyTimeout       time.Duration
	StopGraceTimeout   time.Duration
	HybridModeOverride *bool
	// DisableAutoRestart turns off unexpected-exit recovery. Intended Stop,
	// Restart, update, and engine-switch paths already suppress auto-restart.
	DisableAutoRestart bool
	MaxAutoRestarts    int
	AutoRestartBase    time.Duration
	AutoRestartMax     time.Duration
	SustainedReady     time.Duration
}

type managedProcess struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	job       *processJob
	done      chan struct{}
	exitMu    sync.Mutex
	exitErr   error
	exited    bool
	streamsWG sync.WaitGroup
}

func (p *managedProcess) isExited() bool {
	p.exitMu.Lock()
	defer p.exitMu.Unlock()
	return p.exited
}

func (p *managedProcess) getExitErr() error {
	p.exitMu.Lock()
	defer p.exitMu.Unlock()
	return p.exitErr
}

type cachedProbe struct {
	path    string
	modTime int64
	size    int64
	caps    *FlagCapabilities
}

// Supervisor manages the optional Windows language_server.exe child process and
// implements contracts.CoreSupervisor with clean standalone fallback.
type Supervisor struct {
	opts           Options
	lifecycleMu    sync.Mutex
	stateMu        sync.RWMutex
	proc           *managedProcess
	mode           contracts.CoreMode
	running        bool
	ready          bool
	binaryPath     string
	binaryVersion  string
	httpsPort      int
	httpPort       int
	backendBaseURL      string
	upstreamHTTPS       bool
	gatewayMode         bool
	gatewayWireProtocol string
	pid                 int
	lastError      string
	caps           *FlagCapabilities
	probeCache     *cachedProbe
	logs           *logRing
	openURL        *OpenURLWatcher
	httpClient     *http.Client

	autoRestart        bool
	intentionalStop    bool
	everReady          bool
	recoveryStart      bool
	restarting         bool
	recoveryExhausted  bool
	restartAttempt     int
	autoRestartCount   int
	restartGen         uint64
	restartLoopRunning bool
	restartCancel      context.CancelFunc
	restartStopCh      chan struct{}
	readyAt            time.Time
	holdAutoRestart    bool
}

// NewSupervisor creates a new language_server.exe supervisor.
func NewSupervisor(opts Options) *Supervisor {
	if opts.ReadyTimeout <= 0 {
		opts.ReadyTimeout = defaultReadyTimeout
	}
	if opts.StopGraceTimeout <= 0 {
		opts.StopGraceTimeout = 1500 * time.Millisecond
	}
	if opts.MaxAutoRestarts <= 0 {
		opts.MaxAutoRestarts = defaultMaxAutoRestarts
	}
	if opts.AutoRestartBase <= 0 {
		opts.AutoRestartBase = defaultAutoRestartBase
	}
	if opts.AutoRestartMax <= 0 {
		opts.AutoRestartMax = defaultAutoRestartMax
	}
	if opts.SustainedReady <= 0 {
		opts.SustainedReady = defaultSustainedReady
	}

	var secrets []string
	if opts.Tokens != nil {
		secrets = append(secrets,
			opts.Tokens.CSRFToken,
			opts.Tokens.HubAuthSecret,
			opts.Tokens.GatewayToken,
			opts.Tokens.BridgeToken,
		)
	}
	logPath := ""
	if opts.Paths != nil {
		logPath = opts.Paths.CoreLogFile
	}

	var openFn func(string) error
	if opts.Win32 != nil {
		win32Host := opts.Win32
		openFn = func(rawURL string) error {
			return win32Host.OpenExternalURL(rawURL)
		}
	}

	openWatcher := NewOpenURLWatcher(openFn)
	if opts.Paths != nil {
		pathsRef := opts.Paths
		openWatcher.SetPendingAddChecker(func() bool {
			return IsPendingAddGoogleAccount(pathsRef)
		})
	}

	return &Supervisor{
		opts:            opts,
		mode:            contracts.CoreModeStandalone,
		httpsPort:       opts.Ports.CorePort,
		httpPort:        opts.Ports.CoreHTTPPort,
		logs:            newLogRing(defaultLogRingCapacity, logPath, secrets),
		openURL:         openWatcher,
		httpClient:      NewLoopbackHTTPClient(httpProbeTimeout),
		autoRestart:     !opts.DisableAutoRestart && !opts.NoCore,
		intentionalStop: true,
	}
}

// Start seeds isolated onboarding state, discovers and probes language_server.exe,
// launches it under a Windows Job Object, and waits until loopback HTTP/HTTPS
// becomes responsive. If --no-core is set, the binary is absent, or startup fails,
// Start transitions cleanly to CoreModeStandalone with a clear LastError reason.
func (s *Supervisor) Start(ctx context.Context) error {
	return s.startWithMode(ctx, false)
}

func (s *Supervisor) startWithMode(ctx context.Context, recovery bool) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.stateMu.Lock()
	s.recoveryStart = recovery
	if !recovery {
		s.intentionalStop = false
	}
	s.stateMu.Unlock()

	if s.IsRunning() && s.IsReady() {
		s.stateMu.Lock()
		s.recoveryStart = false
		s.restarting = false
		s.stateMu.Unlock()
		return nil
	}

	// Ensure any stale process handle is cleaned up first.
	s.stopLocked()

	if s.opts.Paths != nil {
		if err := SeedOnboarding(s.opts.Paths, SeedOptions{
			ExplicitSeedDir:    s.opts.ExplicitSeedDir,
			ExplicitAgentsPath: s.opts.ExplicitAgentsPath,
			ThemeOverride:      s.opts.ThemeOverride,
		}); err != nil {
			s.logs.Append("WARN", fmt.Sprintf("onboarding seed warning: %v", err))
		}
	}

	if s.opts.NoCore {
		s.failLaunchLocked("Core disabled via --no-core (Standalone mode)", "", "")
		return nil
	}

	prefsBin := ""
	if s.opts.Prefs != nil {
		prefsBin = s.opts.Prefs.Get().CoreBinaryPath
	}

	binPath, err := DiscoverBinary(s.opts.ExplicitCoreBin, prefsBin, s.opts.Paths)
	if err != nil {
		s.failLaunchLocked(err.Error(), "", "")
		return nil
	}

	caps, err := s.probeFlagsCached(ctx, binPath)
	if err != nil {
		s.failLaunchLocked(fmt.Sprintf("failed to probe core binary flags: %v", err), binPath, "")
		return nil
	}
	binVersion := ParseStampVersion(caps.StampOutput, binPath)

	gwPort, gwToken, byokCfg := s.resolveGatewayContext()
	csrfToken := ""
	hubSecret := ""
	if s.opts.Tokens != nil {
		csrfToken = s.opts.Tokens.CSRFToken
		hubSecret = s.opts.Tokens.HubAuthSecret
	}

	corePort := s.opts.Ports.CorePort
	coreHTTPPort := s.opts.Ports.CoreHTTPPort
	geminiDir := ""
	workDir := ""
	if s.opts.Paths != nil {
		geminiDir = s.opts.Paths.GeminiDir
		workDir = s.opts.Paths.WorkspaceDir
		if workDir == "" {
			workDir = s.opts.Paths.HomeDir
		}
	}

	hybridMode := IsHybridModeActive(s.opts.Paths)
	if s.opts.HybridModeOverride != nil {
		hybridMode = *s.opts.HybridModeOverride
	}
	useLocalCloudCodeProxy := ShouldUseLocalCloudCodeProxy(hybridMode, byokCfg)
	launchGatewayMode := !hybridMode
	launchGatewayWireProtocol := ResolveGatewayWireProtocol(hybridMode, byokCfg)

	args := BuildLaunchArgs(caps, LaunchOptions{
		CorePort:               corePort,
		CoreHTTPPort:           coreHTTPPort,
		GatewayPort:            gwPort,
		GatewayToken:           gwToken,
		WebDir:                 s.opts.WebDir,
		GeminiDir:              geminiDir,
		CSRFToken:              csrfToken,
		CoreVersion:            config.CoreVersion,
		UseLocalCloudCodeProxy: &useLocalCloudCodeProxy,
	})

	env := BuildEnvironment(os.Environ(), EnvOptions{
		Paths:        s.opts.Paths,
		Tokens:       s.opts.Tokens,
		GatewayPort:  gwPort,
		GatewayToken: gwToken,
		BYOKConfig:   byokCfg,
		HybridMode:   &hybridMode,
		CoreBinDir:   filepath.Dir(binPath),
	})

	cmd := exec.Command(binPath, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	cmd.Env = env
	applyHiddenWindowAttr(cmd)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		s.failLaunchLocked(fmt.Sprintf("open core stdin pipe: %v", err), binPath, binVersion)
		return nil
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		s.failLaunchLocked(fmt.Sprintf("open core stdout pipe: %v", err), binPath, binVersion)
		return nil
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPipe.Close()
		s.failLaunchLocked(fmt.Sprintf("open core stderr pipe: %v", err), binPath, binVersion)
		return nil
	}

	job, jobErr := createKillOnCloseJob()
	if jobErr != nil {
		s.logs.Append("WARN", fmt.Sprintf("create Windows Job Object failed (continuing with kill fallback): %v", jobErr))
	}

	s.logs.Append("INFO", fmt.Sprintf("starting core binary %s (version=%s, https=%d, http=%d, hybrid=%v, cloudCodeProxy=%v)", binPath, binVersion, corePort, coreHTTPPort, hybridMode, useLocalCloudCodeProxy))

	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		if job != nil {
			_ = job.Close()
		}
		s.failLaunchLocked(fmt.Sprintf("launch language_server failed: %v", err), binPath, binVersion)
		return nil
	}

	if job != nil && cmd.Process != nil {
		if aErr := job.AssignPID(cmd.Process.Pid); aErr != nil {
			s.logs.Append("WARN", fmt.Sprintf("assign core PID %d to Job Object failed: %v", cmd.Process.Pid, aErr))
		}
	}

	// Keep stdin open for the entire child lifetime; write hub auth secret when advertised.
	if caps.ReadHubAuthSecretFromStdin && hubSecret != "" {
		if _, wErr := io.WriteString(stdinPipe, hubSecret+"\n"); wErr != nil {
			s.logs.Append("WARN", fmt.Sprintf("write hub auth secret to core stdin failed: %v", wErr))
		}
	}

	mp := &managedProcess{
		cmd:   cmd,
		stdin: stdinPipe,
		job:   job,
		done:  make(chan struct{}),
	}

	mp.streamsWG.Add(2)
	go s.streamOutput(mp, stdoutPipe, "INFO")
	go s.streamOutput(mp, stderrPipe, "WARN")

	go func() {
		mp.streamsWG.Wait()
		waitErr := cmd.Wait()
		mp.exitMu.Lock()
		mp.exited = true
		mp.exitErr = waitErr
		mp.exitMu.Unlock()
		close(mp.done)

		s.stateMu.Lock()
		unexpected := false
		if s.proc == mp {
			s.running = false
			s.ready = false
			s.pid = 0
			s.backendBaseURL = ""
			s.upstreamHTTPS = false
			if waitErr != nil {
				s.lastError = fmt.Sprintf("language_server exited: %v", waitErr)
			} else if s.lastError == "" {
				s.lastError = "language_server exited"
			}
			unexpected = s.autoRestart && !s.intentionalStop && !s.holdAutoRestart && s.everReady && !s.recoveryStart
		}
		s.stateMu.Unlock()
		if unexpected {
			s.noteUnexpectedExit()
		}
	}()

	s.stateMu.Lock()
	s.proc = mp
	s.mode = contracts.CoreModeReal
	s.running = true
	s.ready = false
	s.binaryPath = binPath
	s.binaryVersion = binVersion
	s.httpsPort = corePort
	if caps.HTTPServerPort {
		s.httpPort = coreHTTPPort
	} else {
		s.httpPort = 0
	}
	s.backendBaseURL = ""
	s.upstreamHTTPS = false
	s.gatewayMode = launchGatewayMode
	s.gatewayWireProtocol = launchGatewayWireProtocol
	if cmd.Process != nil {
		s.pid = cmd.Process.Pid
	}
	s.lastError = ""
	s.caps = caps
	s.stateMu.Unlock()

	httpProbePort := 0
	if caps.HTTPServerPort {
		httpProbePort = coreHTTPPort
	}
	httpsProbePort := 0
	if caps.HTTPSServerPort {
		httpsProbePort = corePort
	}
	if httpProbePort == 0 && httpsProbePort == 0 {
		httpsProbePort = corePort
	}

	res, probeErr := s.waitForReady(ctx, mp, httpProbePort, httpsProbePort)
	if probeErr != nil {
		s.terminateProcess(mp)
		if ctx.Err() != nil {
			s.failLaunchLocked(fmt.Sprintf("core startup cancelled: %v", ctx.Err()), binPath, binVersion)
			return ctx.Err()
		}
		s.failLaunchLocked(probeErr.Error(), binPath, binVersion)
		return nil
	}

	s.stateMu.Lock()
	s.mode = contracts.CoreModeReal
	s.running = true
	s.ready = true
	s.backendBaseURL = res.BaseURL
	s.upstreamHTTPS = res.IsHTTPS
	s.lastError = ""
	s.everReady = true
	s.restarting = false
	s.recoveryExhausted = false
	s.recoveryStart = false
	s.readyAt = time.Now()
	readyPID := s.pid
	s.stateMu.Unlock()

	s.logs.Append("INFO", fmt.Sprintf("core ready at %s (pid=%d, https=%v)", res.BaseURL, readyPID, res.IsHTTPS))
	s.scheduleBudgetRefill()
	return nil
}

// Stop gracefully shuts down the language_server process tree (closing stdin
// first for --exit_on_stdin_close, then closing the Job Object / killing fallback).
func (s *Supervisor) Stop() error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.markIntentionalStop()
	s.stopLocked()
	return nil
}

// Restart cleanly stops any running core process and launches a fresh instance.
func (s *Supervisor) Restart(ctx context.Context) error {
	s.resetAutoRestartBudget()
	if err := s.Stop(); err != nil {
		return err
	}
	return s.Start(ctx)
}

// HoldAutoRestart suppresses unexpected-exit recovery until ReleaseAutoRestart.
// Use around updates that stop the core without going through a long shutdown.
func (s *Supervisor) HoldAutoRestart() {
	s.stateMu.Lock()
	s.holdAutoRestart = true
	s.restartGen++
	s.restarting = false
	s.stateMu.Unlock()
}

// ReleaseAutoRestart allows unexpected-exit recovery again after HoldAutoRestart.
func (s *Supervisor) ReleaseAutoRestart() {
	s.stateMu.Lock()
	s.holdAutoRestart = false
	s.stateMu.Unlock()
}

func (s *Supervisor) stopLocked() {
	s.stateMu.Lock()
	mp := s.proc
	s.proc = nil
	s.running = false
	s.ready = false
	s.pid = 0
	s.backendBaseURL = ""
	s.upstreamHTTPS = false
	s.gatewayMode = false
	s.gatewayWireProtocol = ""
	s.stateMu.Unlock()

	if mp != nil {
		s.logs.Append("INFO", "stopping core process")
		s.terminateProcess(mp)
	}
	s.logs.Close()
}

func (s *Supervisor) terminateProcess(mp *managedProcess) {
	if mp == nil {
		return
	}
	// Step 1: Close stdin first so `--exit_on_stdin_close` can perform graceful shutdown.
	if mp.stdin != nil {
		_ = mp.stdin.Close()
		mp.stdin = nil
	}

	if !mp.isExited() {
		timer := time.NewTimer(s.opts.StopGraceTimeout)
		select {
		case <-mp.done:
			timer.Stop()
		case <-timer.C:
		}
	}

	// Step 2: Close Windows Job Object (terminates entire process tree) + kill fallback.
	if mp.job != nil {
		_ = mp.job.Close()
		mp.job = nil
	}
	if !mp.isExited() && mp.cmd != nil && mp.cmd.Process != nil {
		_ = mp.cmd.Process.Kill()
	}

	// Wait briefly for OS process handle & loopback sockets to release.
	if !mp.isExited() {
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-mp.done:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *Supervisor) enterStandaloneLocked(reason, binPath, binVersion string) {
	s.logs.Append("WARN", fmt.Sprintf("entering standalone fallback mode: %s", reason))
	s.logs.Close()
	s.stateMu.Lock()
	s.proc = nil
	s.mode = contracts.CoreModeStandalone
	s.running = false
	s.ready = false
	s.pid = 0
	s.backendBaseURL = ""
	s.upstreamHTTPS = false
	s.gatewayMode = false
	s.gatewayWireProtocol = ""
	s.binaryPath = binPath
	s.binaryVersion = binVersion
	s.lastError = reason
	s.stateMu.Unlock()
}

func (s *Supervisor) waitForReady(ctx context.Context, mp *managedProcess, httpPort, httpsPort int) (probeResult, error) {
	start := time.Now()
	deadline := start.Add(s.opts.ReadyTimeout)

	for {
		if ctx.Err() != nil {
			return probeResult{}, ctx.Err()
		}
		select {
		case <-mp.done:
			tail := s.logs.TailLines(10)
			msg := fmt.Sprintf("language_server exited before ready (%v)", mp.getExitErr())
			if tail != "" {
				msg += "\n" + tail
			}
			return probeResult{}, fmt.Errorf("%s", msg)
		default:
		}

		res := probeReadyOnce(ctx, s.httpClient, httpPort, httpsPort)
		if res.Ready {
			// Confirm our own child stays alive briefly so a foreign process on the port
			// cannot produce a false-positive ready transition.
			select {
			case <-mp.done:
				return probeResult{}, fmt.Errorf("language_server exited immediately after port probe (%v)", mp.getExitErr())
			case <-time.After(25 * time.Millisecond):
			case <-ctx.Done():
				return probeResult{}, ctx.Err()
			}
			return res, nil
		}

		if time.Now().After(deadline) {
			tail := s.logs.TailLines(10)
			msg := fmt.Sprintf("language_server did not become ready within %s", s.opts.ReadyTimeout)
			if tail != "" {
				msg += "\n" + tail
			}
			return probeResult{}, fmt.Errorf("%s", msg)
		}

		delay := probeRetryDelay(time.Since(start))
		timer := time.NewTimer(delay)
		select {
		case <-mp.done:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return probeResult{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *Supervisor) streamOutput(mp *managedProcess, r io.ReadCloser, level string) {
	defer mp.streamsWG.Done()
	defer r.Close()

	const maxLineBytes = 512 * 1024
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		var lineBuf []byte
		discarded := false
		for {
			chunk, isPrefix, err := br.ReadLine()
			if !discarded {
				if len(lineBuf)+len(chunk) <= maxLineBytes {
					lineBuf = append(lineBuf, chunk...)
				} else {
					remaining := maxLineBytes - len(lineBuf)
					if remaining > 0 {
						lineBuf = append(lineBuf, chunk[:remaining]...)
					}
					discarded = true
				}
			}
			if !isPrefix || err != nil {
				if len(lineBuf) > 0 || !discarded {
					if len(lineBuf) > 0 {
						line := string(lineBuf)
						s.logs.Append(level, line)
						if s.openURL != nil {
							s.openURL.HandleLine(line)
						}
						if s.opts.OnLogLine != nil {
							s.opts.OnLogLine(line)
						}
					}
				}
				if err != nil {
					return
				}
				break
			}
		}
	}
}

func (s *Supervisor) probeFlagsCached(ctx context.Context, binPath string) (*FlagCapabilities, error) {
	info, statErr := os.Stat(binPath)
	s.stateMu.RLock()
	cached := s.probeCache
	s.stateMu.RUnlock()

	if statErr == nil && cached != nil &&
		strings.EqualFold(cached.path, binPath) &&
		cached.size == info.Size() &&
		cached.modTime == info.ModTime().UnixNano() &&
		cached.caps != nil {
		cp := *cached.caps
		return &cp, nil
	}

	caps, err := ProbeFlags(ctx, binPath)
	if err != nil {
		return nil, err
	}
	if statErr == nil {
		cp := *caps
		s.stateMu.Lock()
		s.probeCache = &cachedProbe{
			path:    binPath,
			modTime: info.ModTime().UnixNano(),
			size:    info.Size(),
			caps:    &cp,
		}
		s.stateMu.Unlock()
	}
	return caps, nil
}

func (s *Supervisor) resolveGatewayContext() (int, string, map[string]any) {
	gwPort := s.opts.Ports.GatewayPort
	gwToken := ""
	if s.opts.Tokens != nil {
		gwToken = s.opts.Tokens.GatewayToken
	}
	var cfg map[string]any

	if s.opts.Gateway != nil {
		if p := s.opts.Gateway.Port(); p > 0 {
			gwPort = p
		}
		if tok := strings.TrimSpace(s.opts.Gateway.GatewayToken()); tok != "" {
			gwToken = tok
		}
		cfg = s.opts.Gateway.GetAIConfig()
	}
	if cfg == nil && s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.BYOKConfigFile) != "" {
		if stored, err := byok.LoadStoredState(s.opts.Paths.BYOKConfigFile); err == nil && stored != nil {
			cfg = stored.Config
		}
	}
	return gwPort, gwToken, cfg
}

// IsRunning returns true while the language_server child process is alive.
func (s *Supervisor) IsRunning() bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.running && s.proc != nil && !s.proc.isExited()
}

// IsReady returns true when language_server is alive and its loopback endpoint passed probing.
func (s *Supervisor) IsReady() bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.ready && s.running && s.proc != nil && !s.proc.isExited()
}

// Mode returns CoreModeReal when backed by language_server.exe or CoreModeStandalone otherwise.
func (s *Supervisor) Mode() contracts.CoreMode {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.mode
}

// Status returns a snapshot of the supervisor's current state.
func (s *Supervisor) Status() contracts.CoreStatus {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	running := s.running && s.proc != nil && !s.proc.isExited()
	ready := s.ready && running
	return contracts.CoreStatus{
		Mode:           s.mode,
		Running:        running,
		Ready:          ready,
		BinaryPath:     s.binaryPath,
		BinaryVersion:  s.binaryVersion,
		HTTPSPort:      s.httpsPort,
		HTTPPort:       s.httpPort,
		BackendBaseURL:      s.backendBaseURL,
		PID:                 s.pid,
		LastError:           s.lastError,
		GatewayMode:         s.gatewayMode,
		GatewayWireProtocol: s.gatewayWireProtocol,
		Restarting:          s.restarting,
		RecoveryExhausted:   s.recoveryExhausted,
		RestartAttempt:      s.restartAttempt,
	}
}

// HTTPSPort returns the configured loopback HTTPS port for language_server.
func (s *Supervisor) HTTPSPort() int {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.httpsPort
}

// HTTPPort returns the active loopback HTTP port (0 if --http_server_port is unsupported).
func (s *Supervisor) HTTPPort() int {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.httpPort
}

// BackendBaseURL returns the active loopback upstream URL (preferring HTTP if
// --http_server_port responded, otherwise HTTPS).
func (s *Supervisor) BackendBaseURL() string {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.backendBaseURL
}

// UpstreamURL returns the active loopback upstream URL (alias for BackendBaseURL).
func (s *Supervisor) UpstreamURL() string {
	return s.BackendBaseURL()
}

// UpstreamIsHTTPS reports whether BackendBaseURL/UpstreamURL uses HTTPS.
func (s *Supervisor) UpstreamIsHTTPS() bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.upstreamHTTPS
}

// FlagCapabilities returns a copy of the probed CLI capabilities (nil if not yet probed).
func (s *Supervisor) FlagCapabilities() *FlagCapabilities {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	if s.caps == nil {
		return nil
	}
	cp := *s.caps
	return &cp
}

// RecentLogs returns up to `tail` most recent redacted log entries (all if tail <= 0).
func (s *Supervisor) RecentLogs(tail int) []contracts.LogEntry {
	return s.logs.Recent(tail)
}

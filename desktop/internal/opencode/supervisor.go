package opencode

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultReadyTimeout     = 30 * time.Second
	defaultMaxRestarts      = 3
	defaultRestartBaseDelay = time.Second
	defaultRestartMaxDelay  = 8 * time.Second
	sustainedReadyReset     = 60 * time.Second
)

// SupervisorOptions configures the Windows opencode.exe process supervisor.
type SupervisorOptions struct {
	BinaryPath   string
	Port         int
	HomeDir      string
	GatewayToken string
	GatewayPort  int
	LocalAIPort  int
	ConfigSync   func()
	Logger       func(string, ...any)

	ReadyTimeout     time.Duration
	MaxRestarts      int
	RestartBaseDelay time.Duration
}

// SupervisorStatus reports live process state for status endpoints and health.
type SupervisorStatus struct {
	Mode       string `json:"mode"`
	Running    bool   `json:"running"`
	Ready      bool   `json:"ready"`
	BinaryPath string `json:"binaryPath,omitempty"`
	Port       int    `json:"port"`
	PID        int    `json:"pid,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	Restarts   int    `json:"restarts,omitempty"`
}

// Supervisor runs `opencode.exe serve --hostname 127.0.0.1 --port <port>` inside
// a Windows Job Object (KILL_ON_JOB_CLOSE) so no orphan survives.
type Supervisor struct {
	opts SupervisorOptions

	mu           sync.RWMutex
	cmd          *exec.Cmd
	job          *processJob
	port         int
	authHeader   string
	password     string
	running      bool
	ready        bool
	wantRunning  bool
	cancel       context.CancelFunc
	runCtx       context.Context
	lastError    string
	restarts     int
	generation   uint64
	waitDone     chan struct{}
	readyAt      time.Time
}

// NewSupervisor builds an OpenCode Supervisor.
func NewSupervisor(opts SupervisorOptions) *Supervisor {
	if opts.Port <= 0 {
		opts.Port = 45273
	}
	if opts.ReadyTimeout <= 0 {
		opts.ReadyTimeout = defaultReadyTimeout
	}
	if opts.MaxRestarts <= 0 {
		opts.MaxRestarts = defaultMaxRestarts
	}
	if opts.RestartBaseDelay <= 0 {
		opts.RestartBaseDelay = defaultRestartBaseDelay
	}
	return &Supervisor{opts: opts}
}

// SetOptions configures/reconfigures target options before starting.
func (s *Supervisor) SetOptions(opts SupervisorOptions) {
	if opts.Port <= 0 {
		opts.Port = 45273
	}
	if opts.ReadyTimeout <= 0 {
		opts.ReadyTimeout = defaultReadyTimeout
	}
	if opts.MaxRestarts <= 0 {
		opts.MaxRestarts = defaultMaxRestarts
	}
	if opts.RestartBaseDelay <= 0 {
		opts.RestartBaseDelay = defaultRestartBaseDelay
	}
	s.mu.Lock()
	s.opts = opts
	s.mu.Unlock()
}

// HomeDir returns the isolated home directory passed to the OpenCode process.
func (s *Supervisor) HomeDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.opts.HomeDir
}

func (s *Supervisor) Start(ctx context.Context) error {
	return s.start(ctx, true)
}

func (s *Supervisor) start(ctx context.Context, resetBudget bool) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	if !resetBudget && !s.wantRunning {
		s.mu.Unlock()
		return fmt.Errorf("OpenCode stopped")
	}
	if resetBudget {
		s.restarts = 0
	}
	bin := strings.TrimSpace(s.opts.BinaryPath)
	if bin == "" || !fileExists(bin) {
		bin, _ = DiscoverBinary(DownloaderOptions{InstallDir: filepath.Dir(s.opts.BinaryPath), SavedBinary: s.opts.BinaryPath})
	}
	if bin == "" || !fileExists(bin) {
		s.lastError = "OpenCode binary not installed"
		s.mu.Unlock()
		return fmt.Errorf("%s", s.lastError)
	}
	secret := randomHex(32)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+secret))
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.runCtx = runCtx
	s.wantRunning = true
	s.generation++
	gen := s.generation

	args := []string{"serve", "--hostname", "127.0.0.1", "--port", fmt.Sprintf("%d", s.opts.Port)}
	cmd := exec.CommandContext(runCtx, bin, args...)
	if s.opts.HomeDir != "" {
		cmd.Dir = s.opts.HomeDir
	}
	env := os.Environ()
	overrides := map[string]string{
		"OPENCODE_SERVER_USERNAME": "opencode",
		"OPENCODE_SERVER_PASSWORD": secret,
		"NO_PROXY":                 "127.0.0.1,localhost,::1",
		"no_proxy":                 "127.0.0.1,localhost,::1",
	}
	if s.opts.HomeDir != "" {
		overrides["HOME"] = s.opts.HomeDir
		overrides["USERPROFILE"] = s.opts.HomeDir
		overrides["XDG_CONFIG_HOME"] = filepath.Join(s.opts.HomeDir, ".config")
		overrides["XDG_DATA_HOME"] = filepath.Join(s.opts.HomeDir, ".local", "share")
	}
	if s.opts.GatewayToken != "" {
		overrides["PARAGRAV_GATEWAY_TOKEN"] = s.opts.GatewayToken
	}
	if s.opts.GatewayPort > 0 && s.opts.GatewayToken != "" {
		proxyURL := fmt.Sprintf("http://agy:%s@127.0.0.1:%d", s.opts.GatewayToken, s.opts.GatewayPort)
		overrides["HTTP_PROXY"] = proxyURL
		overrides["http_proxy"] = proxyURL
		overrides["HTTPS_PROXY"] = proxyURL
		overrides["https_proxy"] = proxyURL
	}
	env = mergeEnvCaseInsensitive(env, overrides)
	cmd.Env = env
	applyHiddenWindowAttr(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		s.wantRunning = false
		s.mu.Unlock()
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		cancel()
		s.wantRunning = false
		s.lastError = err.Error()
		s.mu.Unlock()
		return err
	}
	job, _ := createKillOnCloseJob()
	if job != nil && cmd.Process != nil {
		_ = job.AssignPID(cmd.Process.Pid)
	}
	done := make(chan struct{})
	s.cmd = cmd
	s.job = job
	s.port = s.opts.Port
	s.authHeader = auth
	s.password = secret
	s.running = true
	s.ready = false
	s.lastError = ""
	s.waitDone = done
	p := s.port
	s.mu.Unlock()

	go s.drainOutput(stdout)
	go s.waitProcess(cmd, job, done, gen)

	// Sync opencode.json if enabled (best-effort).
	if s.opts.ConfigSync != nil {
		s.opts.ConfigSync()
	} else if s.opts.HomeDir != "" {
		_, _ = SyncFile(ConfigSyncOptions{
			ConfigFile:  filepath.Join(s.opts.HomeDir, ".config", "opencode", "opencode.json"),
			GatewayPort: s.opts.GatewayPort,
			LocalAIPort: s.opts.LocalAIPort,
		})
	}

	ready := s.waitReady(ctx, p, auth)
	s.mu.Lock()
	if s.generation != gen {
		s.mu.Unlock()
		return fmt.Errorf("OpenCode start superseded")
	}
	if ready && s.running {
		s.ready = true
		s.readyAt = time.Now()
		s.mu.Unlock()
		return nil
	}
	s.lastError = fmt.Sprintf("OpenCode server did not become ready on 127.0.0.1:%d", p)
	s.mu.Unlock()
	s.Stop()
	return fmt.Errorf("%s", s.lastError)
}

func mergeEnvCaseInsensitive(base []string, overrides map[string]string) []string {
	drop := make(map[string]bool, len(overrides))
	for k := range overrides {
		drop[strings.ToUpper(k)] = true
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		eq := strings.IndexByte(entry, '=')
		if eq > 0 && drop[strings.ToUpper(entry[:eq])] {
			continue
		}
		out = append(out, entry)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func (s *Supervisor) drainOutput(stdout io.Reader) {
	s.mu.RLock()
	pw := s.password
	gwTok := s.opts.GatewayToken
	auth := s.authHeader
	s.mu.RUnlock()
	r := bufio.NewReader(stdout)
	for {
		line, err := r.ReadString('\n')
		if len(line) > 0 && s.opts.Logger != nil {
			clean := strings.TrimRight(line, "\r\n")
			if pw != "" {
				clean = strings.ReplaceAll(clean, pw, "[REDACTED]")
			}
			if gwTok != "" {
				clean = strings.ReplaceAll(clean, gwTok, "[REDACTED]")
			}
			if auth != "" {
				clean = strings.ReplaceAll(clean, auth, "[REDACTED]")
			}
			s.opts.Logger("[opencode] %s", clean)
		}
		if err != nil {
			return
		}
	}
}

func (s *Supervisor) waitProcess(cmd *exec.Cmd, job *processJob, done chan struct{}, gen uint64) {
	err := cmd.Wait()
	close(done)

	s.mu.Lock()
	if s.generation != gen || s.cmd != cmd {
		s.mu.Unlock()
		if job != nil {
			_ = job.Close()
		}
		return
	}
	unexpected := s.wantRunning
	s.running = false
	s.ready = false
	s.port = 0
	s.authHeader = ""
	s.cmd = nil
	s.job = nil
	if err != nil {
		s.lastError = fmt.Sprintf("OpenCode exited: %v", err)
	} else {
		s.lastError = "OpenCode exited unexpectedly"
	}
	readyAt := s.readyAt
	restarts := s.restarts
	maxRestarts := s.opts.MaxRestarts
	baseDelay := s.opts.RestartBaseDelay
	runCtx := s.runCtx
	s.mu.Unlock()

	if job != nil {
		_ = job.Close()
	}
	if !unexpected {
		return
	}
	if !readyAt.IsZero() && time.Since(readyAt) >= sustainedReadyReset {
		restarts = 0
	}
	next := restarts + 1
	if next > maxRestarts {
		s.mu.Lock()
		if s.generation == gen {
			s.wantRunning = false
			s.lastError = fmt.Sprintf("OpenCode crashed %d times; restart limit reached", maxRestarts)
		}
		s.mu.Unlock()
		if s.opts.Logger != nil {
			s.opts.Logger("[opencode] crash restart limit reached (%d)", maxRestarts)
		}
		return
	}
	s.mu.Lock()
	if s.generation == gen {
		s.restarts = next
	}
	s.mu.Unlock()

	delay := restartDelay(next, baseDelay)
	if s.opts.Logger != nil {
		s.opts.Logger("[opencode] crashed; restarting in %s (attempt %d/%d)", delay, next, maxRestarts)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	if runCtx == nil {
		runCtx = context.Background()
	}
	select {
	case <-runCtx.Done():
		return
	case <-timer.C:
	}
	s.mu.RLock()
	stillWanted := s.wantRunning && s.generation == gen
	s.mu.RUnlock()
	if !stillWanted {
		return
	}
	if startErr := s.start(runCtx, false); startErr != nil && s.opts.Logger != nil {
		s.opts.Logger("[opencode] restart failed: %v", startErr)
	}
}

func restartDelay(attempt int, base time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := base
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= defaultRestartMaxDelay {
			return defaultRestartMaxDelay
		}
	}
	if delay > defaultRestartMaxDelay {
		return defaultRestartMaxDelay
	}
	return delay
}

func (s *Supervisor) waitReady(ctx context.Context, port int, auth string) bool {
	timeout := s.opts.ReadyTimeout
	if timeout <= 0 {
		timeout = defaultReadyTimeout
	}
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 700 * time.Millisecond}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		default:
		}
		s.mu.RLock()
		alive := s.running
		s.mu.RUnlock()
		if !alive {
			return false
		}
		for _, p := range []string{"/global/health", "/api/info"} {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", port, p), nil)
			if err != nil {
				continue
			}
			req.Header.Set("Authorization", auth)
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					return true
				}
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}

// Stop cleanly terminates opencode.exe and closes its Job Object.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	s.wantRunning = false
	s.generation++
	cancel := s.cancel
	cmd := s.cmd
	job := s.job
	done := s.waitDone
	s.cancel = nil
	s.cmd = nil
	s.job = nil
	s.waitDone = nil
	s.running = false
	s.ready = false
	s.port = 0
	s.authHeader = ""
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	if job != nil {
		_ = job.Close()
	}
}

// Restart stops and restarts the OpenCode server.
func (s *Supervisor) Restart(ctx context.Context) error {
	s.Stop()
	return s.Start(ctx)
}

// Status returns a thread-safe snapshot.
func (s *Supervisor) Status() SupervisorStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pid := 0
	if s.cmd != nil && s.cmd.Process != nil {
		pid = s.cmd.Process.Pid
	}
	return SupervisorStatus{
		Mode:       "opencode",
		Running:    s.running,
		Ready:      s.ready,
		BinaryPath: s.opts.BinaryPath,
		Port:       s.port,
		PID:        pid,
		LastError:  s.lastError,
		Restarts:   s.restarts,
	}
}

// Port returns the active loopback port, or 0 when not running.
func (s *Supervisor) Port() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.port
}

// AuthHeader returns the server-side Basic Authorization header value.
func (s *Supervisor) AuthHeader() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.authHeader
}

// BaseURL returns `http://127.0.0.1:<port>` or "".
func (s *Supervisor) BaseURL() string {
	p := s.Port()
	if p <= 0 {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p)
}

// StatusJSON returns a JSON-encoded SupervisorStatus snapshot.
func (s *Supervisor) StatusJSON() string {
	raw, err := json.Marshal(s.Status())
	if err != nil {
		return `{"mode":"opencode","running":false,"ready":false,"error":"marshal failed"}`
	}
	return string(raw)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

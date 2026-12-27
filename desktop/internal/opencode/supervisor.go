package opencode

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
}

// Supervisor runs `opencode.exe serve --hostname 127.0.0.1 --port <port>` inside
// a Windows Job Object (KILL_ON_JOB_CLOSE) so no orphan survives.
type Supervisor struct {
	opts SupervisorOptions

	mu         sync.RWMutex
	cmd        *exec.Cmd
	job        *processJob
	port       int
	authHeader string
	password   string
	running    bool
	ready      bool
	cancel     context.CancelFunc
	lastError  string
}

// NewSupervisor builds an OpenCode Supervisor.
func NewSupervisor(opts SupervisorOptions) *Supervisor {
	if opts.Port <= 0 {
		opts.Port = 45273
	}
	return &Supervisor{opts: opts}
}

// SetOptions configures/reconfigures target options before starting.
func (s *Supervisor) SetOptions(opts SupervisorOptions) {
	s.mu.Lock()
	s.opts = opts
	s.mu.Unlock()
}
func (s *Supervisor) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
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

	args := []string{"serve", "--hostname", "127.0.0.1", "--port", fmt.Sprintf("%d", s.opts.Port)}
	cmd := exec.CommandContext(runCtx, bin, args...)
	if s.opts.HomeDir != "" {
		cmd.Dir = s.opts.HomeDir
	}
	env := os.Environ()
	env = append(env,
		"OPENCODE_SERVER_USERNAME=opencode",
		"OPENCODE_SERVER_PASSWORD="+secret,
		"NO_PROXY=127.0.0.1,localhost,::1",
		"no_proxy=127.0.0.1,localhost,::1",
	)
	if s.opts.HomeDir != "" {
		env = append(env,
			"HOME="+s.opts.HomeDir,
			"USERPROFILE="+s.opts.HomeDir,
			"XDG_CONFIG_HOME="+filepath.Join(s.opts.HomeDir, ".config"),
			"XDG_DATA_HOME="+filepath.Join(s.opts.HomeDir, ".local", "share"),
		)
	}
	if s.opts.GatewayToken != "" {
		env = append(env, "PARAGRAV_GATEWAY_TOKEN="+s.opts.GatewayToken)
	}
	if s.opts.GatewayPort > 0 && s.opts.GatewayToken != "" {
		proxyURL := fmt.Sprintf("http://agy:%s@127.0.0.1:%d", s.opts.GatewayToken, s.opts.GatewayPort)
		env = append(env,
			"HTTP_PROXY="+proxyURL,
			"http_proxy="+proxyURL,
			"HTTPS_PROXY="+proxyURL,
			"https_proxy="+proxyURL,
		)
	}
	cmd.Env = env
	applyHiddenWindowAttr(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		s.mu.Unlock()
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		cancel()
		s.lastError = err.Error()
		s.mu.Unlock()
		return err
	}
	job, _ := createKillOnCloseJob()
	if job != nil && cmd.Process != nil {
		_ = job.AssignPID(cmd.Process.Pid)
	}
	s.cmd = cmd
	s.job = job
	s.port = s.opts.Port
	s.authHeader = auth
	s.password = secret
	s.running = true
	s.ready = false
	s.lastError = ""
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	p := s.port
	s.mu.Unlock()

	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if s.opts.Logger != nil {
				s.opts.Logger("[opencode] %s", sc.Text())
			}
		}
	}()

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
	if ready {
		s.ready = true
	} else {
		s.lastError = fmt.Sprintf("OpenCode server did not become ready on 127.0.0.1:%d", p)
		s.mu.Unlock()
		s.Stop()
		return fmt.Errorf("%s", s.lastError)
	}
	s.mu.Unlock()
	_ = pid
	return nil
}

func (s *Supervisor) waitReady(ctx context.Context, port int, auth string) bool {
	deadline := time.Now().Add(30 * time.Second)
	client := &http.Client{Timeout: 700 * time.Millisecond}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		default:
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
	cancel := s.cancel
	cmd := s.cmd
	job := s.job
	s.cancel = nil
	s.cmd = nil
	s.job = nil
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
		_, _ = cmd.Process.Wait()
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

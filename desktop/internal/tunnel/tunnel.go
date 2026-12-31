// Package tunnel provides an opt-in Cloudflare Quick Tunnel (cloudflared)
// manager and read-only Tailscale Serve auto-detection for Paragrav Desktop's
// Direct / LAN Remote Control Host.
package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/win32"
)

const (
	StateIdle        = "idle"
	StateDownloading = "downloading"
	StateStarting    = "starting"
	StateActive      = "active"
	StateError       = "error"

	ProviderCloudflare = "cloudflare"

	defaultDownloadBaseURL  = "https://github.com/cloudflare/cloudflared/releases/latest/download/"
	defaultUserAgent        = "Paragrav-Desktop-Tunnel/1.0"
	defaultStallTimeout     = 30 * time.Second
	defaultStartupTimeout   = 45 * time.Second
	defaultDetectCacheTTL   = 15 * time.Second
	defaultTailscaleTimeout = 2500 * time.Millisecond
	maxDownloadBytes        = 160 * 1024 * 1024
	minBinaryBytes          = 1 * 1024 * 1024
)

var (
	tryCloudflareURLRe = regexp.MustCompile(`https://[a-zA-Z0-9][a-zA-Z0-9-]*\.trycloudflare\.com`)
	allowedHosts       = map[string]bool{
		"github.com":                         true,
		"objects.githubusercontent.com":      true,
		"release-assets.githubusercontent.com": true,
		"raw.githubusercontent.com":          true,
	}
)

// Status describes the live tunnel and auto-detected Tailscale Serve state.
type Status struct {
	OK                 bool   `json:"ok"`
	State              string `json:"state"`
	Provider           string `json:"provider,omitempty"`
	Running            bool   `json:"running"`
	Installed          bool   `json:"installed"`
	BinaryPath         string `json:"binaryPath,omitempty"`
	TunnelURL          string `json:"tunnelUrl,omitempty"`
	LocalPort          int    `json:"localPort,omitempty"`
	Percent            int    `json:"percent,omitempty"`
	DownloadedBytes    int64  `json:"downloadedBytes,omitempty"`
	TotalBytes         int64  `json:"totalBytes,omitempty"`
	Message            string `json:"message,omitempty"`
	LastError          string `json:"lastError,omitempty"`
	TailscaleInstalled bool   `json:"tailscaleInstalled,omitempty"`
	TailscaleServeURL  string `json:"tailscaleServeUrl,omitempty"`
	TailscaleDNSName   string `json:"tailscaleDnsName,omitempty"`
	TailscaleIP        string `json:"tailscaleIp,omitempty"`
}

// TailscaleInfo holds read-only Tailscale discovery results.
type TailscaleInfo struct {
	Installed bool
	ServeURL  string
	DNSName   string
	IP        string
}

// Options configures a tunnel Manager.
type Options struct {
	InstallDir     string
	RemoteHost     contracts.RemoteHostService
	TargetPortFn   func() (enabled bool, port int)
	DownloadURL    string
	HTTPClient     *http.Client
	AllowTestHosts bool
	MinBinaryBytes int64
	StallTimeout   time.Duration
	StartupTimeout time.Duration
	Logger         func(string, ...any)

	// Optional hooks for unit tests.
	DiscoverBinaryFn  func() string
	DetectTailscaleFn func(ctx context.Context, targetPort int) TailscaleInfo
	TunnelArgsFn      func(localURL string) []string
}

// Manager implements contracts.RemoteTunnelService.
type Manager struct {
	opts Options

	mu              sync.Mutex
	status          Status
	cancel          context.CancelFunc
	cmd             *exec.Cmd
	job             *win32.ProcessJob
	runSeq          uint64
	lastDetectAt    time.Time
	lastDetectPort  int
	cachedTailscale TailscaleInfo
	detecting       bool
}

var _ contracts.RemoteTunnelService = (*Manager)(nil)

// NewManager creates an idle tunnel Manager. It never downloads binaries or
// spawns cloudflared until StartJSON is explicitly invoked.
func NewManager(opts Options) *Manager {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{
			Timeout: 0,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 {
					return errors.New("too many redirects")
				}
				if !IsAllowedDownloadURL(req.URL.String(), opts.AllowTestHosts) {
					return fmt.Errorf("blocked redirect to %s", req.URL.Host)
				}
				return nil
			},
		}
	}
	if opts.StallTimeout <= 0 {
		opts.StallTimeout = defaultStallTimeout
	}
	if opts.StartupTimeout <= 0 {
		opts.StartupTimeout = defaultStartupTimeout
	}
	if opts.MinBinaryBytes <= 0 {
		opts.MinBinaryBytes = minBinaryBytes
	}
	m := &Manager{
		opts: opts,
		status: Status{
			OK:    true,
			State: StateIdle,
		},
	}
	m.refreshBinaryLocked()
	return m
}

func (m *Manager) logf(format string, args ...any) {
	if m.opts.Logger != nil {
		m.opts.Logger("[remote-tunnel] "+format, args...)
	}
}

func (m *Manager) targetPort() (bool, int) {
	if m.opts.TargetPortFn != nil {
		return m.opts.TargetPortFn()
	}
	if m.opts.RemoteHost == nil {
		return false, 0
	}
	st := m.opts.RemoteHost.State()
	return st.Enabled, st.Port
}

func (m *Manager) binaryFileName() string {
	if runtime.GOOS == "windows" {
		return "cloudflared.exe"
	}
	return "cloudflared"
}

func (m *Manager) defaultDownloadURL() string {
	if strings.TrimSpace(m.opts.DownloadURL) != "" {
		return strings.TrimSpace(m.opts.DownloadURL)
	}
	switch runtime.GOOS {
	case "windows":
		if runtime.GOARCH == "386" {
			return defaultDownloadBaseURL + "cloudflared-windows-386.exe"
		}
		return defaultDownloadBaseURL + "cloudflared-windows-amd64.exe"
	case "darwin":
		if runtime.GOARCH == "arm64" {
			return defaultDownloadBaseURL + "cloudflared-darwin-arm64.tgz"
		}
		return defaultDownloadBaseURL + "cloudflared-darwin-amd64.tgz"
	default:
		if runtime.GOARCH == "arm64" {
			return defaultDownloadBaseURL + "cloudflared-linux-arm64"
		}
		return defaultDownloadBaseURL + "cloudflared-linux-amd64"
	}
}

// IsAllowedDownloadURL verifies HTTPS and strict GitHub release host allowlist
// (or loopback http/https when allowTestHosts is true).
func IsAllowedDownloadURL(raw string, allowTestHosts bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if allowTestHosts && (host == "127.0.0.1" || host == "localhost" || host == "::1") && (scheme == "http" || scheme == "https") {
		return true
	}
	if scheme != "https" {
		return false
	}
	return allowedHosts[host]
}

// ExtractTryCloudflareURL returns the normalized origin of the first
// trycloudflare.com HTTPS URL found in text, or "" if none is present.
func ExtractTryCloudflareURL(text string) string {
	match := tryCloudflareURLRe.FindString(text)
	if match == "" {
		return ""
	}
	return strings.ToLower(match)
}

func (m *Manager) discoverBinary() string {
	if m.opts.DiscoverBinaryFn != nil {
		return strings.TrimSpace(m.opts.DiscoverBinaryFn())
	}
	candidates := make([]string, 0, 6)
	if strings.TrimSpace(m.opts.InstallDir) != "" {
		candidates = append(candidates, filepath.Join(m.opts.InstallDir, m.binaryFileName()))
	}
	if found, err := exec.LookPath("cloudflared"); err == nil && strings.TrimSpace(found) != "" {
		candidates = append(candidates, found)
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if dir := strings.TrimSpace(os.Getenv(env)); dir != "" {
				candidates = append(candidates, filepath.Join(dir, "cloudflared", "cloudflared.exe"))
			}
		}
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p
		}
	}
	return ""
}

func (m *Manager) refreshBinaryLocked() {
	bin := m.discoverBinary()
	m.status.BinaryPath = bin
	m.status.Installed = bin != ""
}

func (m *Manager) snapshotLocked() Status {
	st := m.status
	st.OK = true
	st.TailscaleInstalled = m.cachedTailscale.Installed
	st.TailscaleServeURL = m.cachedTailscale.ServeURL
	st.TailscaleDNSName = m.cachedTailscale.DNSName
	st.TailscaleIP = m.cachedTailscale.IP
	return st
}

func marshalStatus(st Status) string {
	b, err := json.Marshal(st)
	if err != nil {
		return `{"ok":false,"state":"error","lastError":"failed to serialize tunnel status"}`
	}
	return string(b)
}

// StatusJSON returns the current tunnel status plus cached Tailscale discovery
// (refreshing Tailscale discovery asynchronously when stale so UI stays snappy).
func (m *Manager) StatusJSON(ctx context.Context) string {
	_, port := m.targetPort()
	m.mu.Lock()
	m.refreshBinaryLocked()
	if port > 0 && !m.status.Running {
		m.status.LocalPort = port
	}
	needDetect := !m.detecting && (m.lastDetectAt.IsZero() || m.lastDetectPort != port || time.Since(m.lastDetectAt) > defaultDetectCacheTTL)
	if needDetect {
		m.detecting = true
	}
	snap := m.snapshotLocked()
	m.mu.Unlock()

	if needDetect {
		if ctx == nil {
			ctx = context.Background()
		}
		go m.runTailscaleDetect(context.WithoutCancel(ctx), port)
	}
	return marshalStatus(snap)
}

// DetectJSON performs a fresh synchronous Tailscale Serve & cloudflared check.
func (m *Manager) DetectJSON(ctx context.Context) string {
	_, port := m.targetPort()
	if ctx == nil {
		ctx = context.Background()
	}
	info := m.detectTailscale(ctx, port)
	m.mu.Lock()
	m.cachedTailscale = info
	m.lastDetectAt = time.Now()
	m.lastDetectPort = port
	m.detecting = false
	m.refreshBinaryLocked()
	if port > 0 && !m.status.Running {
		m.status.LocalPort = port
	}
	snap := m.snapshotLocked()
	m.mu.Unlock()
	return marshalStatus(snap)
}

func (m *Manager) runTailscaleDetect(ctx context.Context, port int) {
	info := m.detectTailscale(ctx, port)
	m.mu.Lock()
	m.cachedTailscale = info
	m.lastDetectAt = time.Now()
	m.lastDetectPort = port
	m.detecting = false
	m.mu.Unlock()
}

func (m *Manager) detectTailscale(ctx context.Context, targetPort int) TailscaleInfo {
	if m.opts.DetectTailscaleFn != nil {
		return m.opts.DetectTailscaleFn(ctx, targetPort)
	}
	return detectTailscaleCLI(ctx, targetPort)
}

// StartJSON starts the Cloudflare Quick Tunnel in the background (downloading
// cloudflared automatically first if it is not yet installed).
func (m *Manager) StartJSON(ctx context.Context) string {
	enabled, port := m.targetPort()
	if !enabled || port <= 0 {
		st := Status{
			OK:        false,
			State:     StateError,
			LastError: "Enable Direct / LAN Remote Control before starting a Quick Tunnel.",
		}
		m.mu.Lock()
		m.refreshBinaryLocked()
		st.Installed = m.status.Installed
		st.BinaryPath = m.status.BinaryPath
		st.TailscaleInstalled = m.cachedTailscale.Installed
		st.TailscaleServeURL = m.cachedTailscale.ServeURL
		st.TailscaleDNSName = m.cachedTailscale.DNSName
		st.TailscaleIP = m.cachedTailscale.IP
		m.mu.Unlock()
		return marshalStatus(st)
	}

	m.mu.Lock()
	if m.status.Running {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return marshalStatus(snap)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	m.runSeq++
	seq := m.runSeq
	m.cancel = cancel
	m.refreshBinaryLocked()
	needDownload := !m.status.Installed
	binPath := m.status.BinaryPath
	m.status.Provider = ProviderCloudflare
	m.status.Running = true
	m.status.LocalPort = port
	m.status.TunnelURL = ""
	m.status.LastError = ""
	m.status.Percent = 0
	m.status.DownloadedBytes = 0
	m.status.TotalBytes = 0
	if needDownload {
		m.status.State = StateDownloading
		m.status.Message = "Downloading official cloudflared binary..."
	} else {
		m.status.State = StateStarting
		m.status.Message = "Starting Cloudflare Quick Tunnel..."
	}
	snap := m.snapshotLocked()
	m.mu.Unlock()

	go m.runTunnel(runCtx, seq, binPath, port)
	return marshalStatus(snap)
}

// StopJSON stops any active Quick Tunnel or ongoing cloudflared download.
func (m *Manager) StopJSON() string {
	m.Stop()
	m.mu.Lock()
	m.refreshBinaryLocked()
	snap := m.snapshotLocked()
	m.mu.Unlock()
	return marshalStatus(snap)
}

// Stop cancels any active download or running cloudflared process cleanly.
func (m *Manager) Stop() {
	m.mu.Lock()
	m.runSeq++
	cancel := m.cancel
	cmd := m.cmd
	job := m.job
	m.cancel = nil
	m.cmd = nil
	m.job = nil
	m.status.Running = false
	m.status.State = StateIdle
	m.status.TunnelURL = ""
	m.status.Message = ""
	m.status.LastError = ""
	m.status.Percent = 0
	m.status.DownloadedBytes = 0
	m.status.TotalBytes = 0
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if job != nil {
		_ = job.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (m *Manager) failRun(seq uint64, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runSeq != seq {
		return
	}
	m.cancel = nil
	m.cmd = nil
	if m.job != nil {
		_ = m.job.Close()
		m.job = nil
	}
	m.status.Running = false
	m.status.State = StateError
	m.status.TunnelURL = ""
	m.status.Message = ""
	m.status.LastError = strings.TrimSpace(errMsg)
}

func (m *Manager) runTunnel(ctx context.Context, seq uint64, binPath string, port int) {
	if binPath == "" {
		downloaded, err := m.downloadCloudflared(ctx, seq)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			m.logf("download failed: %v", err)
			m.failRun(seq, "Failed to download cloudflared: "+err.Error())
			return
		}
		binPath = downloaded
	}

	m.mu.Lock()
	if m.runSeq != seq || ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.status.Installed = true
	m.status.BinaryPath = binPath
	m.status.State = StateStarting
	m.status.Message = "Starting Cloudflare Quick Tunnel..."
	m.mu.Unlock()

	localURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	args := []string{"tunnel", "--no-autoupdate", "--url", localURL}
	if m.opts.TunnelArgsFn != nil {
		args = m.opts.TunnelArgsFn(localURL)
	}

	cmd := exec.CommandContext(ctx, binPath, args...)
	win32.ApplyHiddenWindowAttr(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.failRun(seq, "Failed to capture cloudflared stdout: "+err.Error())
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		m.failRun(seq, "Failed to capture cloudflared stderr: "+err.Error())
		return
	}

	if err := cmd.Start(); err != nil {
		m.failRun(seq, "Failed to start cloudflared: "+err.Error())
		return
	}

	job, jobErr := win32.CreateKillOnCloseJob()
	if jobErr == nil && job != nil {
		if assignErr := job.AssignPID(cmd.Process.Pid); assignErr != nil {
			_ = job.Close()
			job = nil
		}
	}

	m.mu.Lock()
	if m.runSeq != seq || ctx.Err() != nil {
		m.mu.Unlock()
		if job != nil {
			_ = job.Close()
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return
	}
	m.cmd = cmd
	m.job = job
	m.mu.Unlock()

	m.logf("cloudflared started (pid=%d, target=%s)", cmd.Process.Pid, localURL)

	urlCh := make(chan string, 1)
	var tailMu sync.Mutex
	var tailLines []string
	appendTail := func(line string) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			return
		}
		tailMu.Lock()
		tailLines = append(tailLines, trimmed)
		if len(tailLines) > 8 {
			tailLines = tailLines[len(tailLines)-8:]
		}
		tailMu.Unlock()
	}

	scanPipe := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 16*1024), 128*1024)
		for sc.Scan() {
			line := sc.Text()
			if found := ExtractTryCloudflareURL(line); found != "" {
				select {
				case urlCh <- found:
				default:
				}
			}
			appendTail(line)
		}
	}

	go scanPipe(stdout)
	go scanPipe(stderr)

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	timer := time.NewTimer(m.opts.StartupTimeout)
	defer timer.Stop()

	select {
	case foundURL := <-urlCh:
		m.mu.Lock()
		if m.runSeq == seq && ctx.Err() == nil {
			m.status.State = StateActive
			m.status.TunnelURL = foundURL
			m.status.Message = "Cloudflare Quick Tunnel active."
			m.status.LastError = ""
			m.logf("quick tunnel active: %s", foundURL)
		}
		m.mu.Unlock()

		err = <-waitCh
		m.mu.Lock()
		stillCurrent := m.runSeq == seq
		m.mu.Unlock()
		if stillCurrent && ctx.Err() == nil {
			msg := "Cloudflare Quick Tunnel stopped unexpectedly."
			if err != nil {
				msg = fmt.Sprintf("Cloudflare Quick Tunnel exited: %v", err)
			}
			m.failRun(seq, msg)
		}
	case err = <-waitCh:
		if ctx.Err() != nil {
			return
		}
		tailMu.Lock()
		detail := strings.Join(tailLines, " | ")
		tailMu.Unlock()
		msg := "cloudflared exited before providing a tunnel URL."
		if err != nil {
			msg = fmt.Sprintf("cloudflared exited (%v)", err)
		}
		if detail != "" {
			if len(detail) > 260 {
				detail = detail[len(detail)-260:]
			}
			msg += ": " + detail
		}
		m.failRun(seq, msg)
	case <-timer.C:
		if job != nil {
			_ = job.Close()
		}
		_ = cmd.Process.Kill()
		<-waitCh
		m.failRun(seq, "Timed out waiting for Cloudflare Quick Tunnel URL. Check your internet connection or firewall.")
	case <-ctx.Done():
		if job != nil {
			_ = job.Close()
		}
		_ = cmd.Process.Kill()
		<-waitCh
	}
}

func (m *Manager) downloadCloudflared(ctx context.Context, seq uint64) (string, error) {
	if strings.TrimSpace(m.opts.InstallDir) == "" {
		return "", errors.New("cloudflared install directory is not configured")
	}
	dlURL := m.defaultDownloadURL()
	if !IsAllowedDownloadURL(dlURL, m.opts.AllowTestHosts) {
		return "", fmt.Errorf("blocked untrusted download URL: %s", dlURL)
	}
	if err := os.MkdirAll(m.opts.InstallDir, 0o755); err != nil {
		return "", err
	}
	targetPath := filepath.Join(m.opts.InstallDir, m.binaryFileName())
	tmpPath := targetPath + ".tmp"
	_ = os.Remove(tmpPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := m.opts.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d downloading cloudflared", resp.StatusCode)
	}

	total := resp.ContentLength
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}

	var downloaded int64
	buf := make([]byte, 64*1024)
	var header [2]byte
	headerRead := 0
	lastReport := time.Time{}

	cleanupTmp := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	for {
		if ctx.Err() != nil {
			cleanupTmp()
			return "", ctx.Err()
		}
		stallTimer := time.AfterFunc(m.opts.StallTimeout, func() {
			_ = resp.Body.Close()
		})
		n, readErr := resp.Body.Read(buf)
		stallTimer.Stop()

		if n > 0 {
			if headerRead < 2 {
				copyN := 2 - headerRead
				if copyN > n {
					copyN = n
				}
				copy(header[headerRead:], buf[:copyN])
				headerRead += copyN
			}
			downloaded += int64(n)
			if downloaded > maxDownloadBytes {
				cleanupTmp()
				return "", errors.New("cloudflared download exceeded size limit")
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				cleanupTmp()
				return "", wErr
			}
			if time.Since(lastReport) >= 150*time.Millisecond || (total > 0 && downloaded >= total) {
				lastReport = time.Now()
				pct := 0
				if total > 0 {
					pct = int((downloaded * 100) / total)
					if pct > 100 {
						pct = 100
					}
				}
				m.mu.Lock()
				if m.runSeq == seq {
					m.status.DownloadedBytes = downloaded
					m.status.TotalBytes = total
					m.status.Percent = pct
					if total > 0 {
						m.status.Message = fmt.Sprintf("Downloading cloudflared... %d%%", pct)
					} else {
						m.status.Message = fmt.Sprintf("Downloading cloudflared... %.1f MB", float64(downloaded)/(1024*1024))
					}
				}
				m.mu.Unlock()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanupTmp()
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", readErr
		}
	}

	if downloaded < m.opts.MinBinaryBytes {
		cleanupTmp()
		return "", fmt.Errorf("downloaded cloudflared binary is unexpectedly small (%d bytes)", downloaded)
	}
	if strings.HasSuffix(strings.ToLower(targetPath), ".exe") && (headerRead < 2 || header[0] != 'M' || header[1] != 'Z') {
		cleanupTmp()
		return "", errors.New("downloaded file is not a valid Windows executable")
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return targetPath, nil
}

// ---------------------------------------------------------------------------
// Read-only Tailscale Serve Auto-Detection
// ---------------------------------------------------------------------------

func findTailscaleCLI() string {
	if found, err := exec.LookPath("tailscale"); err == nil && strings.TrimSpace(found) != "" {
		return found
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if dir := strings.TrimSpace(os.Getenv(env)); dir != "" {
				candidate := filepath.Join(dir, "Tailscale", "tailscale.exe")
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate
				}
			}
		}
	}
	return ""
}

func runCLIWithTimeout(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, defaultTailscaleTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	win32.ApplyHiddenWindowAttr(cmd)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

func detectTailscaleCLI(ctx context.Context, targetPort int) TailscaleInfo {
	bin := findTailscaleCLI()
	if bin == "" {
		return TailscaleInfo{}
	}
	info := TailscaleInfo{Installed: true}

	if targetPort > 0 {
		if out, err := runCLIWithTimeout(ctx, bin, "serve", "status", "--json"); err == nil && len(out) > 0 {
			if serveURL := ParseTailscaleServeStatusJSON(out, targetPort); serveURL != "" {
				info.ServeURL = serveURL
			}
		}
	}

	if out, err := runCLIWithTimeout(ctx, bin, "status", "--json"); err == nil && len(out) > 0 {
		dns, ip := ParseTailscaleStatusJSON(out)
		info.DNSName = dns
		info.IP = ip
	}
	return info
}

// ParseTailscaleServeStatusJSON extracts an HTTPS origin from `tailscale serve status --json`
// that proxies directly to localhost:<targetPort> (or 127.0.0.1:<targetPort>).
func ParseTailscaleServeStatusJSON(raw []byte, targetPort int) string {
	if targetPort <= 0 || len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var parsed struct {
		Web map[string]struct {
			Handlers map[string]struct {
				Proxy string `json:"Proxy"`
			} `json:"Handlers"`
		} `json:"Web"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	portStr := strconv.Itoa(targetPort)
	for hostPort, web := range parsed.Web {
		for mountPath, handler := range web.Handlers {
			if mountPath != "/" && mountPath != "" {
				continue
			}
			if !proxyTargetsLocalPort(handler.Proxy, portStr) {
				continue
			}
			origin := normalizeTailscaleWebOrigin(hostPort)
			if origin != "" {
				return origin
			}
		}
	}
	return ""
}

func proxyTargetsLocalPort(proxyURL, portStr string) bool {
	trimmed := strings.TrimSpace(proxyURL)
	if trimmed == "" {
		return false
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "http://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if h != "127.0.0.1" && h != "localhost" && h != "::1" {
		return false
	}
	return u.Port() == portStr
}

func normalizeTailscaleWebOrigin(hostPort string) string {
	hp := strings.TrimSpace(hostPort)
	if hp == "" {
		return ""
	}
	if strings.HasSuffix(hp, ":443") {
		hp = strings.TrimSuffix(hp, ":443")
	}
	hp = strings.TrimSuffix(hp, ".")
	if hp == "" {
		return ""
	}
	u, err := url.Parse("https://" + hp)
	if err != nil || u == nil || u.Hostname() == "" {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}

// ParseTailscaleStatusJSON extracts the node DNS name and first IPv4 Tailscale IP
// from `tailscale status --json`.
func ParseTailscaleStatusJSON(raw []byte) (dnsName, ip string) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", ""
	}
	var parsed struct {
		Self struct {
			DNSName      string   `json:"DNSName"`
			TailscaleIPs []string `json:"TailscaleIPs"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", ""
	}
	dnsName = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Self.DNSName), "."))
	for _, candidate := range parsed.Self.TailscaleIPs {
		c := strings.TrimSpace(candidate)
		if c != "" && !strings.Contains(c, ":") {
			ip = c
			break
		}
	}
	return dnsName, ip
}

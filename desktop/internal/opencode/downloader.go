package opencode

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/updater"
)

const (
	ReleasesAPIURL       = "https://api.github.com/repos/anomalyco/opencode/releases/latest"
	maxDownloadBytes     = 400 * 1024 * 1024
	maxUncompressedBytes = 450 * 1024 * 1024
	maxZipEntries        = 128
	installerUserAgent   = "Paragrav-OpenCode-Installer/1.0"
	defaultStallTimeout  = 30 * time.Second
	releaseLookupTimeout = 25 * time.Second
)

var allowedHosts = map[string]bool{
	"api.github.com":                     true,
	"github.com":                         true,
	"objects.githubusercontent.com":      true,
	"release-assets.githubusercontent.com": true,
	"raw.githubusercontent.com":          true,
}

// DownloadStatus describes the live state of the OpenCode binary downloader.
type DownloadStatus struct {
	OK              bool   `json:"ok"`
	State           string `json:"state"`
	Running         bool   `json:"running"`
	Installed       bool   `json:"installed"`
	Version         string `json:"version,omitempty"`
	Percent         int    `json:"percent"`
	Message         string `json:"message,omitempty"`
	LastError       string `json:"lastError,omitempty"`
	BinaryPath      string `json:"binaryPath,omitempty"`
	BinarySizeBytes int64  `json:"binarySizeBytes,omitempty"`
	ELFKind         string `json:"elfKind,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable,omitempty"`
	LastSyncAt      int64  `json:"lastSyncAt,omitempty"`
	DownloadedBytes int64  `json:"downloadedBytes,omitempty"`
	TotalBytes      int64  `json:"totalBytes,omitempty"`
}

// DownloaderOptions configures the Windows OpenCode binary downloader.
type DownloaderOptions struct {
	InstallDir     string
	ExeDir         string
	SavedBinary    string
	HomeDir        string
	GatewayPort    int
	LocalAIPort    int
	ConfigSync     func(cfgFile string) string
	ReleasesAPIURL string
	HTTPClient     *http.Client
	AllowTestHosts bool
	Logger         func(string, ...any)
	StallTimeout   time.Duration
}

// Downloader fetches and extracts opencode.exe on demand with SHA-256 verification.
type Downloader struct {
	opts   DownloaderOptions
	mu     sync.Mutex
	status DownloadStatus
	cancel context.CancelFunc
}

// NewDownloader creates a Downloader with safe HTTPS allowlist defaults.
func NewDownloader(opts DownloaderOptions) *Downloader {
	if opts.ReleasesAPIURL == "" {
		opts.ReleasesAPIURL = ReleasesAPIURL
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{
			Timeout: 0, // stall timeout + user cancel, not a whole-body deadline
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if !IsAllowedURL(req.URL.String(), opts.AllowTestHosts) {
					return fmt.Errorf("blocked redirect to %s", req.URL.Host)
				}
				return nil
			},
		}
	}
	if opts.StallTimeout <= 0 {
		opts.StallTimeout = defaultStallTimeout
	}
	d := &Downloader{opts: opts}
	if opts.InstallDir != "" {
		if raw, err := os.ReadFile(filepath.Join(opts.InstallDir, ".opencode-version")); err == nil {
			if v := strings.TrimPrefix(strings.TrimSpace(string(raw)), "v"); v != "" {
				d.status.Version = v
			}
		}
	}
	return d
}

// IsAllowedURL enforces HTTPS + strict GitHub host allowlist (or http loopback in tests).
func IsAllowedURL(raw string, allowTestHosts bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if allowTestHosts && scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return true
	}
	return scheme == "https" && allowedHosts[host]
}

// DiscoverBinary implements tiered opencode.exe lookup.
func DiscoverBinary(opts DownloaderOptions) (string, bool) {
	candidates := []string{}
	if opts.SavedBinary != "" {
		candidates = append(candidates, opts.SavedBinary)
	}
	if opts.InstallDir != "" {
		candidates = append(candidates, filepath.Join(opts.InstallDir, "opencode.exe"))
	}
	if opts.ExeDir != "" {
		candidates = append(candidates, filepath.Join(opts.ExeDir, "engines", "opencode", "opencode.exe"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, true
		}
	}
	if p, err := exec.LookPath("opencode.exe"); err == nil && p != "" {
		return p, true
	}
	if p, err := exec.LookPath("opencode"); err == nil && p != "" {
		return p, true
	}
	return "", false
}

// StatusJSON returns the downloader status as a JSON string.
func (d *Downloader) StatusJSON() string {
	raw, err := json.Marshal(d.Status())
	if err != nil {
		return `{"ok":false,"error":"marshal failed"}`
	}
	return string(raw)
}

// SyncConfigJSON performs a best-effort non-destructive config sync and returns JSON.
func (d *Downloader) SyncConfigJSON() string {
	homeDir := d.opts.HomeDir
	if homeDir == "" {
		homeDir = filepath.Dir(d.opts.InstallDir)
	}
	cfgFile := filepath.Join(homeDir, ".config", "opencode", "opencode.json")
	if d.opts.ConfigSync != nil {
		return d.opts.ConfigSync(cfgFile)
	}
	ok, err := SyncFile(ConfigSyncOptions{
		ConfigFile:  cfgFile,
		GatewayPort: d.opts.GatewayPort,
		LocalAIPort: d.opts.LocalAIPort,
	})
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		return string(raw)
	}
	raw, _ := json.Marshal(map[string]any{"ok": ok})
	return string(raw)
}

// Status returns a thread-safe copy of the downloader status.
func (d *Downloader) Status() DownloadStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.status
	if p, ok := DiscoverBinary(d.opts); ok {
		st.Installed = true
		st.BinaryPath = p
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			st.BinarySizeBytes = info.Size()
		}
		lower := strings.ToLower(filepath.Ext(p))
		if lower == ".exe" {
			st.ELFKind = "PE64"
		} else {
			st.ELFKind = "BINARY"
		}
	} else {
		st.Installed = false
		st.BinarySizeBytes = 0
		st.ELFKind = ""
	}
	return st
}

func (d *Downloader) installedPath() string {
	p, ok := DiscoverBinary(d.opts)
	if !ok {
		return ""
	}
	return p
}

// StartAsync launches the official GitHub Releases download or custom archive URL.
func (d *Downloader) StartAsync(customURL, expectedSHA string) bool {
	d.mu.Lock()
	if d.status.Running {
		d.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.status = DownloadStatus{OK: true, State: "checking", Running: true, Message: "Checking GitHub Releases..."}
	d.mu.Unlock()

	go d.run(ctx, strings.TrimSpace(customURL), strings.TrimSpace(expectedSHA))
	return true
}

// Cancel aborts any active download.
func (d *Downloader) Cancel() {
	d.mu.Lock()
	cancel := d.cancel
	d.cancel = nil
	d.status.Running = false
	d.status.State = "idle"
	d.status.Percent = 0
	d.status.LastError = ""
	d.status.Message = "Cancelled"
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func isNewerVersion(latest, current string) bool {
	l := strings.TrimPrefix(strings.TrimSpace(latest), "v")
	c := strings.TrimPrefix(strings.TrimSpace(current), "v")
	if l == "" {
		return false
	}
	if c == "" {
		return true
	}
	return updater.IsNewerVersion(l, c)
}

// CheckUpdateAsync queries GitHub Releases without downloading to check whether an update is available.
func (d *Downloader) CheckUpdateAsync() bool {
	d.mu.Lock()
	if d.status.Running {
		d.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.status = DownloadStatus{OK: true, State: "checking", Running: true, Message: "Checking GitHub Releases..."}
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			d.status.Running = false
			d.mu.Unlock()
		}()
		_, latest, _, err := d.fetchLatestRelease(ctx)
		if err != nil {
			d.fail(err.Error())
			return
		}
		latest = strings.TrimPrefix(strings.TrimSpace(latest), "v")
		installed := d.installedPath() != ""
		d.mu.Lock()
		current := strings.TrimPrefix(strings.TrimSpace(d.status.Version), "v")
		d.mu.Unlock()
		updateAvailable := !installed || isNewerVersion(latest, current)
		msg := "OpenCode is up to date (v" + latest + ")."
		if !installed {
			msg = "OpenCode v" + latest + " is ready to install."
		} else if updateAvailable {
			msg = "Update available: v" + latest
		}
		d.mu.Lock()
		d.status.State = "up_to_date"
		if updateAvailable {
			d.status.State = "update_available"
		}
		d.status.Percent = 0
		d.status.LatestVersion = latest
		d.status.UpdateAvailable = updateAvailable
		d.status.Message = msg
		d.status.LastError = ""
		d.mu.Unlock()
	}()
	return true
}

// Uninstall removes the managed OpenCode binary from InstallDir and clears status metadata.
func (d *Downloader) Uninstall() error {
	d.mu.Lock()
	if d.status.Running {
		d.mu.Unlock()
		return errors.New("Cannot uninstall while an install/update is running.")
	}
	d.mu.Unlock()

	binPath, found := DiscoverBinary(d.opts)
	if !found || binPath == "" {
		d.update(func(st *DownloadStatus) {
			st.State = "idle"
			st.Version = ""
			st.BinaryPath = ""
			st.SHA256 = ""
			st.BinarySizeBytes = 0
			st.UpdateAvailable = false
			st.Message = "OpenCode binary removed."
			st.LastError = ""
		})
		return nil
	}
	installDir := strings.TrimSpace(d.opts.InstallDir)
	if installDir == "" {
		return errors.New("Refusing to delete OpenCode binary outside managed install directory")
	}
	dirClean := filepath.Clean(installDir)
	if eval, err := filepath.EvalSymlinks(dirClean); err == nil && eval != "" {
		dirClean = eval
	}
	binClean := filepath.Clean(binPath)
	if eval, err := filepath.EvalSymlinks(binClean); err == nil && eval != "" {
		binClean = eval
	}
	if !strings.HasPrefix(binClean, dirClean+string(filepath.Separator)) {
		return errors.New("Refusing to delete OpenCode binary outside managed install directory")
	}
	if err := os.Remove(binClean); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("Failed to delete %s: %v", filepath.Base(binClean), err)
	}
	ptyClean := filepath.Join(filepath.Dir(binClean), "opencode-pty.exe")
	_ = os.Remove(ptyClean)
	_ = os.Remove(filepath.Join(dirClean, ".opencode-version"))
	d.update(func(st *DownloadStatus) {
		st.State = "idle"
		st.Percent = 0
		st.Version = ""
		st.BinaryPath = ""
		st.SHA256 = ""
		st.BinarySizeBytes = 0
		st.UpdateAvailable = false
		st.Message = "OpenCode binary removed."
		st.LastError = ""
	})
	return nil
}

func (d *Downloader) update(fn func(*DownloadStatus)) {
	d.mu.Lock()
	fn(&d.status)
	d.mu.Unlock()
}

func (d *Downloader) run(ctx context.Context, customURL, expectedSHA string) {
	defer func() {
		d.mu.Lock()
		d.status.Running = false
		d.mu.Unlock()
	}()
	targetDir := d.opts.InstallDir
	if targetDir == "" {
		d.update(func(st *DownloadStatus) {
			st.State = "error"
			st.LastError = "Install directory not configured"
		})
		return
	}
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		d.fail(err.Error())
		return
	}
	archiveURL := customURL
	version := ""
	sha := strings.ToLower(expectedSHA)
	if archiveURL == "" {
		relURL, relVer, digest, err := d.fetchLatestRelease(ctx)
		if err != nil {
			d.fail(err.Error())
			return
		}
		archiveURL = relURL
		version = relVer
		if sha == "" {
			sha = digest
		}
	} else {
		if !IsAllowedURL(archiveURL, d.opts.AllowTestHosts) {
			d.fail("Blocked URL host; only trusted HTTPS hosts allowed")
			return
		}
		if !strings.HasSuffix(strings.ToLower(archiveURL), ".zip") {
			d.fail("Custom URL must point to a .zip archive")
			return
		}
	}
	if sha == "" {
		d.fail("SHA-256 is required for OpenCode downloads")
		return
	}
	if err := d.downloadExtract(ctx, archiveURL, targetDir, version, sha); err != nil {
		d.fail(err.Error())
		return
	}
	if strings.TrimSpace(version) != "" {
		_ = os.WriteFile(filepath.Join(targetDir, ".opencode-version"), []byte(strings.TrimPrefix(strings.TrimSpace(version), "v")+"\n"), 0o600)
	}
	d.update(func(st *DownloadStatus) {
		st.State = "installed"
		st.Percent = 100
		st.Version = version
		st.SHA256 = sha
		st.Message = "OpenCode installed"
		st.LastError = ""
		st.BinaryPath = filepath.Join(targetDir, "opencode.exe")
	})
}

func (d *Downloader) fail(msg string) {
	d.update(func(st *DownloadStatus) {
		st.State = "error"
		st.LastError = msg
		st.Message = msg
	})
}

func (d *Downloader) fetchLatestRelease(ctx context.Context) (string, string, string, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, releaseLookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(lookupCtx, http.MethodGet, d.opts.ReleasesAPIURL, nil)
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", installerUserAgent)
	resp, err := d.opts.HTTPClient.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("GitHub Releases API returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return "", "", "", err
	}
	for _, a := range payload.Assets {
		lower := strings.ToLower(a.Name)
		if strings.Contains(lower, "windows") && (strings.Contains(lower, "x64") || strings.Contains(lower, "amd64")) && strings.HasSuffix(lower, ".zip") {
			if !IsAllowedURL(a.BrowserDownloadURL, d.opts.AllowTestHosts) {
				continue
			}
			digest := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(a.Digest)), "sha256:")
			return a.BrowserDownloadURL, strings.TrimPrefix(payload.TagName, "v"), digest, nil
		}
	}
	return "", "", "", errors.New("could not find opencode-windows-x64.zip release asset")
}

func (d *Downloader) downloadExtract(ctx context.Context, archiveURL, targetDir, version, expectedSHA string) error {
	if strings.TrimSpace(expectedSHA) == "" {
		return errors.New("SHA-256 is required for OpenCode downloads")
	}
	d.update(func(st *DownloadStatus) {
		st.State = "downloading"
		st.Message = "Downloading OpenCode..."
		st.Version = version
	})
	dlCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, archiveURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", installerUserAgent)
	resp, err := d.opts.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadBytes {
		return errors.New("archive exceeds 400 MiB limit")
	}
	f, err := os.CreateTemp("", "paragrav-opencode-*.zip")
	if err != nil {
		return err
	}
	tmpZip := f.Name()
	defer os.Remove(tmpZip)
	h := sha256.New()
	var readBytes int64
	buf := make([]byte, 32*1024)
	body := newStallReader(resp.Body, d.opts.StallTimeout, cancel)
	defer body.Stop()
	for {
		select {
		case <-dlCtx.Done():
			f.Close()
			if body.Stalled() {
				return fmt.Errorf("download stalled for %s", d.opts.StallTimeout)
			}
			return dlCtx.Err()
		default:
		}
		n, rerr := body.Read(buf)
		if n > 0 {
			readBytes += int64(n)
			if readBytes > maxDownloadBytes {
				f.Close()
				return errors.New("download exceeded 400 MiB limit")
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			h.Write(buf[:n])
			pct := 0
			if resp.ContentLength > 0 {
				pct = int(readBytes * 100 / resp.ContentLength)
			}
			d.update(func(st *DownloadStatus) {
				st.Percent = pct
				st.DownloadedBytes = readBytes
				st.TotalBytes = resp.ContentLength
				if resp.ContentLength > 0 {
					st.Message = fmt.Sprintf("Downloading OpenCode... %d%%", pct)
				} else {
					st.Message = fmt.Sprintf("Downloading OpenCode... %d bytes", readBytes)
				}
			})
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			f.Close()
			if body.Stalled() {
				return fmt.Errorf("download stalled for %s", d.opts.StallTimeout)
			}
			return rerr
		}
	}
	f.Close()
	actualSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actualSHA, expectedSHA) {
		return fmt.Errorf("SHA-256 mismatch (expected %s, got %s)", expectedSHA, actualSHA)
	}
	d.update(func(st *DownloadStatus) { st.State = "verifying"; st.Message = "Extracting opencode.exe..." })
	return extractZipSafe(tmpZip, targetDir)
}

type stallReader struct {
	r       io.ReadCloser
	timeout time.Duration
	cancel  context.CancelFunc
	mu      sync.Mutex
	timer   *time.Timer
	stalled bool
	stopped bool
}

func newStallReader(r io.ReadCloser, timeout time.Duration, cancel context.CancelFunc) *stallReader {
	s := &stallReader{r: r, timeout: timeout, cancel: cancel}
	if timeout > 0 {
		s.timer = time.AfterFunc(timeout, s.onStall)
	}
	return s
}

func (s *stallReader) onStall() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stalled = true
	cancel := s.cancel
	body := s.r
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if body != nil {
		_ = body.Close()
	}
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.mu.Lock()
		if s.timer != nil && !s.stopped && !s.stalled {
			s.timer.Reset(s.timeout)
		}
		s.mu.Unlock()
	}
	return n, err
}

func (s *stallReader) Stalled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stalled
}

func (s *stallReader) Stop() {
	s.mu.Lock()
	s.stopped = true
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
}

func extractZipSafe(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) > maxZipEntries {
		return errors.New("too many archive entries")
	}
	var found bool
	var total int64
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		name := filepath.ToSlash(zf.Name)
		if strings.Contains(name, "..") {
			continue
		}
		base := strings.ToLower(filepath.Base(name))
		if base != "opencode.exe" && base != "opencode-pty.exe" {
			continue
		}
		if zf.UncompressedSize64 > maxUncompressedBytes || total+int64(zf.UncompressedSize64) > maxUncompressedBytes {
			return errors.New("archive exceeds uncompressed size limit")
		}
		total += int64(zf.UncompressedSize64)
		outPath := filepath.Join(destDir, base)
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
		if err != nil {
			rc.Close()
			return err
		}
		_, cerr := io.Copy(out, io.LimitReader(rc, maxUncompressedBytes))
		out.Close()
		rc.Close()
		if cerr != nil {
			return cerr
		}
		if base == "opencode.exe" {
			found = true
		}
	}
	if !found {
		return errors.New("archive did not contain opencode.exe")
	}
	return nil
}

// ImportLocal copies a user-chosen local binary into InstallDir/opencode.exe.
func (d *Downloader) ImportLocal(srcPath string) (string, error) {
	srcPath = strings.TrimSpace(srcPath)
	if srcPath == "" {
		return "", errors.New("empty binary path")
	}
	st, err := os.Stat(srcPath)
	if err != nil || st.IsDir() {
		return "", errors.New("binary file not found")
	}
	targetDir := d.opts.InstallDir
	if targetDir == "" {
		return "", errors.New("install directory not configured")
	}
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(targetDir, "opencode.exe")
	if filepath.Clean(srcPath) == filepath.Clean(dst) {
		return dst, nil
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer src.Close()
	var hdr [64]byte
	if _, err := io.ReadFull(src, hdr[:]); err != nil {
		return "", errors.New("file is not a valid Windows PE executable (missing MZ header)")
	}
	if hdr[0] != 'M' || hdr[1] != 'Z' {
		return "", errors.New("file is not a valid Windows PE executable (missing MZ header)")
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	tmpFile, err := os.CreateTemp(targetDir, ".opencode-import-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmpFile, io.LimitReader(src, maxUncompressedBytes+1)); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}
	_ = os.Chmod(tmpPath, 0o700)
	if err := os.Rename(tmpPath, dst); err != nil {
		return "", err
	}
	cleanup = false
	d.update(func(s *DownloadStatus) {
		s.OK = true
		s.State = "installed"
		s.Percent = 100
		s.Installed = true
		s.BinaryPath = dst
		s.Message = "OpenCode binary imported"
		s.LastError = ""
	})
	return dst, nil
}

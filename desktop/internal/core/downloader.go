package core

import (
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	// DefaultCoreManifestURL is Google's official Antigravity Hub auto-updater
	// manifest for Windows x64 (`electron-updater` YAML format).
	DefaultCoreManifestURL = "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/latest-x64-win.yml"

	defaultManifestHost = "antigravity-hub-auto-updater-974169037036.us-central1.run.app"
	defaultBucketHost   = "storage.googleapis.com"
	defaultBucketPrefix = "/antigravity-public/antigravity-hub/"

	maxCoreManifestBytes  = 256 * 1024        // 256 KiB
	maxCoreInstallerBytes = 512 * 1024 * 1024 // 512 MiB
)

// CoreReleaseInfo describes the official Windows x64 installer entry parsed
// from Google's electron-updater manifest (`latest-x64-win.yml`).
type CoreReleaseInfo struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA512  string `json:"sha512,omitempty"` // base64-encoded SHA-512
	Size    int64  `json:"size,omitempty"`
}

// CoreDownloadStatus is the live snapshot returned by /__paragrav_core/*.
type CoreDownloadStatus struct {
	OK              bool   `json:"ok"`
	State           string `json:"state"` // idle | checking | downloading | verifying | extracting | installed | error | cancelled
	Running         bool   `json:"running"`
	Installed       bool   `json:"installed"`
	RestartRequired bool   `json:"restartRequired"`
	Version         string `json:"version,omitempty"`
	TargetDir       string `json:"targetDir,omitempty"`
	InstalledPath   string `json:"installedPath,omitempty"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	Percent         int    `json:"percent"`
	Message         string `json:"message,omitempty"`
	LastError       string `json:"lastError,omitempty"`
}

// DownloaderOptions configures the 1-click Windows Core downloader.
type DownloaderOptions struct {
	Paths          *config.Paths
	TargetDir      string // overrides Paths.CoreDir when set
	ManifestURL    string // overrides DefaultCoreManifestURL when set
	HTTPClient     *http.Client
	AllowTestHosts bool // tests only: allow http://127.0.0.1 loopback fixtures
	Logger         func(format string, args ...any)

	// ExtractFn optionally overrides ExtractCoreFromInstaller in unit tests.
	ExtractFn func(ctx context.Context, installerPath, targetDir string) (string, error)
}

// Downloader fetches the official Antigravity Windows x64 installer from
// Google's auto-updater feed, verifies its SHA-512 digest, and extracts
// `language_server.exe` (+ companion helpers) into Paragrav's isolated CoreDir
// without ever executing the installer.
type Downloader struct {
	opts      DownloaderOptions
	targetDir string
	manifest  string
	client    *http.Client
	extractFn func(ctx context.Context, installerPath, targetDir string) (string, error)

	mu     sync.Mutex
	status CoreDownloadStatus
	cancel context.CancelFunc
}

// NewDownloader constructs a 1-click Core Downloader service.
func NewDownloader(opts DownloaderOptions) *Downloader {
	targetDir := strings.TrimSpace(opts.TargetDir)
	if targetDir == "" && opts.Paths != nil {
		targetDir = opts.Paths.CoreDir
	}
	manifestURL := strings.TrimSpace(opts.ManifestURL)
	if manifestURL == "" {
		manifestURL = DefaultCoreManifestURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: 0, // controlled per-phase via context
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if !isAllowedCoreURL(req.URL.String(), opts.AllowTestHosts) {
					return fmt.Errorf("blocked redirect to untrusted URL: %s", req.URL.String())
				}
				return nil
			},
		}
	}
	extractFn := opts.ExtractFn
	if extractFn == nil {
		extractFn = ExtractCoreFromInstaller
	}

	d := &Downloader{
		opts:      opts,
		targetDir: targetDir,
		manifest:  manifestURL,
		client:    client,
		extractFn: extractFn,
		status: CoreDownloadStatus{
			OK:        true,
			State:     "idle",
			TargetDir: targetDir,
		},
	}

	if existing := d.findExistingManagedCore(); existing != "" {
		d.status.Installed = true
		d.status.InstalledPath = existing
		d.status.Message = "Core binary is already installed at " + existing
	} else {
		d.status.Message = "Core binary is not installed yet. Click Install Core to download and extract it into Paragrav's isolated folder."
	}
	return d
}

func (d *Downloader) logf(format string, args ...any) {
	if d.opts.Logger != nil {
		d.opts.Logger("[core-downloader] "+format, args...)
	}
}

func (d *Downloader) findExistingManagedCore() string {
	if d.targetDir == "" {
		return ""
	}
	cand := filepath.Join(d.targetDir, "language_server.exe")
	if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Size() > 0 {
		return cand
	}
	return ""
}

// Status returns a snapshot of the downloader's current state.
func (d *Downloader) Status() CoreDownloadStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.status
	if !st.Running && !st.Installed {
		if existing := d.findExistingManagedCore(); existing != "" {
			st.Installed = true
			st.InstalledPath = existing
			d.status.Installed = true
			d.status.InstalledPath = existing
		}
	}
	return st
}

// StatusJSON returns the current status encoded as JSON.
func (d *Downloader) StatusJSON() string {
	return marshalStatus(d.Status())
}

// Start begins downloading and extracting the official core binary in the
// background if no download is currently running.
func (d *Downloader) Start() CoreDownloadStatus {
	d.mu.Lock()
	if d.status.Running {
		st := d.status
		d.mu.Unlock()
		return st
	}
	if d.targetDir == "" {
		d.status.OK = false
		d.status.State = "error"
		d.status.LastError = "Core target directory is not configured"
		st := d.status
		d.mu.Unlock()
		return st
	}

	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.status = CoreDownloadStatus{
		OK:        true,
		State:     "checking",
		Running:   true,
		Installed: d.status.Installed,
		TargetDir: d.targetDir,
		Message:   "Checking official Antigravity feed for Windows x64 core...",
	}
	st := d.status
	d.mu.Unlock()

	go d.run(ctx)
	return st
}

// StartJSON starts the download and returns the updated status JSON.
func (d *Downloader) StartJSON() string {
	return marshalStatus(d.Start())
}

// Cancel stops an in-flight download/extraction.
func (d *Downloader) Cancel() CoreDownloadStatus {
	d.mu.Lock()
	cancel := d.cancel
	if d.status.Running && cancel != nil {
		d.status.Message = "Cancelling..."
		cancel()
	}
	st := d.status
	d.mu.Unlock()
	return st
}

// CancelJSON cancels any active download and returns the updated status JSON.
func (d *Downloader) CancelJSON() string {
	return marshalStatus(d.Cancel())
}

func (d *Downloader) setStatus(fn func(s *CoreDownloadStatus)) {
	d.mu.Lock()
	fn(&d.status)
	d.mu.Unlock()
}

func (d *Downloader) fail(err error, cancelled bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancel = nil
	d.status.Running = false
	if cancelled || errors.Is(err, context.Canceled) {
		d.status.OK = true
		d.status.State = "cancelled"
		d.status.LastError = ""
		d.status.Message = "Core download cancelled."
		return
	}
	d.status.OK = false
	d.status.State = "error"
	d.status.LastError = err.Error()
	d.status.Message = "Core installation failed: " + err.Error()
}

func (d *Downloader) run(ctx context.Context) {
	// 1. Fetch official manifest.
	release, err := d.fetchManifest(ctx)
	if err != nil {
		d.logf("manifest fetch failed: %v", err)
		d.fail(err, ctx.Err() != nil)
		return
	}
	if !isAllowedCoreURL(release.URL, d.opts.AllowTestHosts) {
		d.fail(fmt.Errorf("untrusted installer URL in manifest: %s", release.URL), false)
		return
	}
	d.logf("resolved Windows x64 installer v%s (%d bytes)", release.Version, release.Size)

	if err := os.MkdirAll(d.targetDir, 0o755); err != nil {
		d.fail(fmt.Errorf("create core dir: %w", err), false)
		return
	}

	// 2. Download installer to temporary file inside CoreDir (cleaned up unconditionally).
	tmpFile, err := os.CreateTemp(d.targetDir, ".antigravity-installer-*.exe")
	if err != nil {
		d.fail(fmt.Errorf("create temp installer file: %w", err), false)
		return
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	d.setStatus(func(s *CoreDownloadStatus) {
		s.State = "downloading"
		s.Version = release.Version
		s.TotalBytes = release.Size
		s.DownloadedBytes = 0
		s.Percent = 0
		s.Message = fmt.Sprintf("Downloading Antigravity v%s installer...", release.Version)
	})

	actualSHA512, err := d.downloadAndHash(ctx, release.URL, release.Size, tmpFile)
	if err != nil {
		d.logf("download failed: %v", err)
		d.fail(err, ctx.Err() != nil)
		return
	}
	if err := tmpFile.Close(); err != nil {
		d.fail(fmt.Errorf("close temp installer: %w", err), false)
		return
	}

	// 3. Verify SHA-512 unconditionally (fail-closed if missing, invalid, or mismatched).
	digest := strings.TrimSpace(release.SHA512)
	if digest == "" {
		d.fail(errors.New("official manifest is missing required SHA-512 digest"), false)
		return
	}
	d.setStatus(func(s *CoreDownloadStatus) {
		s.State = "verifying"
		s.Percent = 100
		s.Message = "Verifying SHA-512 checksum..."
	})
	expectedRaw, err := base64.StdEncoding.DecodeString(digest)
	if err != nil || len(expectedRaw) != sha512.Size {
		d.fail(errors.New("invalid SHA-512 digest in official manifest"), false)
		return
	}
	if subtle.ConstantTimeCompare(expectedRaw, actualSHA512) != 1 {
		d.fail(errors.New("SHA-512 checksum mismatch on downloaded installer"), false)
		return
	}

	// 4. Extract language_server.exe (+ companions) without executing the installer.
	d.setStatus(func(s *CoreDownloadStatus) {
		s.State = "extracting"
		s.Message = "Extracting language_server.exe (installer is never executed)..."
	})
	extractedPath, err := d.extractFn(ctx, tmpPath, d.targetDir)
	if err != nil {
		d.logf("extraction failed: %v", err)
		d.fail(err, ctx.Err() != nil)
		return
	}

	d.logf("installed core binary v%s -> %s", release.Version, extractedPath)
	d.mu.Lock()
	d.cancel = nil
	d.status = CoreDownloadStatus{
		OK:              true,
		State:           "installed",
		Running:         false,
		Installed:       true,
		RestartRequired: true,
		Version:         release.Version,
		TargetDir:       d.targetDir,
		InstalledPath:   extractedPath,
		DownloadedBytes: d.status.DownloadedBytes,
		TotalBytes:      d.status.TotalBytes,
		Percent:         100,
		Message:         fmt.Sprintf("Installed Antigravity core v%s. Restart Paragrav Desktop to switch to full Google Account & Agent mode.", release.Version),
	}
	d.mu.Unlock()
}

func (d *Downloader) fetchManifest(ctx context.Context) (CoreReleaseInfo, error) {
	if !isAllowedCoreURL(d.manifest, d.opts.AllowTestHosts) {
		return CoreReleaseInfo{}, fmt.Errorf("untrusted manifest URL: %s", d.manifest)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, d.manifest, nil)
	if err != nil {
		return CoreReleaseInfo{}, err
	}
	req.Header.Set("User-Agent", "Paragrav-Desktop/"+config.AppVersionName)

	resp, err := d.client.Do(req)
	if err != nil {
		return CoreReleaseInfo{}, fmt.Errorf("fetch manifest: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return CoreReleaseInfo{}, fmt.Errorf("manifest returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCoreManifestBytes+1))
	if err != nil {
		return CoreReleaseInfo{}, fmt.Errorf("read manifest: %w", err)
	}
	if len(body) > maxCoreManifestBytes {
		return CoreReleaseInfo{}, errors.New("manifest exceeds maximum size limit")
	}
	return ParseWindowsInstallerManifest(body)
}

func (d *Downloader) downloadAndHash(ctx context.Context, rawURL string, expectedSize int64, dst *os.File) ([]byte, error) {
	dlCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Paragrav-Desktop/"+config.AppVersionName)

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download installer: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("installer download returned HTTP %d", resp.StatusCode)
	}

	total := expectedSize
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	if total > maxCoreInstallerBytes {
		return nil, fmt.Errorf("installer too large (%d bytes)", total)
	}

	hasher := sha512.New()
	buf := make([]byte, 64*1024)
	var written int64
	lastUpdate := time.Now()

	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxCoreInstallerBytes {
				return nil, errors.New("installer download exceeded maximum allowed size")
			}
			if _, wErr := dst.Write(buf[:n]); wErr != nil {
				return nil, fmt.Errorf("write temp installer: %w", wErr)
			}
			_, _ = hasher.Write(buf[:n])

			if now := time.Now(); now.Sub(lastUpdate) >= 150*time.Millisecond || rErr == io.EOF {
				lastUpdate = now
				pct := 0
				if total > 0 {
					pct = int((written * 100) / total)
					if pct > 99 {
						pct = 99
					}
				}
				d.setStatus(func(s *CoreDownloadStatus) {
					s.DownloadedBytes = written
					s.TotalBytes = total
					s.Percent = pct
					if total > 0 {
						s.Message = fmt.Sprintf("Downloading installer: %.1f / %.1f MB (%d%%)",
							float64(written)/(1024*1024), float64(total)/(1024*1024), pct)
					} else {
						s.Message = fmt.Sprintf("Downloading installer: %.1f MB", float64(written)/(1024*1024))
					}
				})
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return nil, fmt.Errorf("read installer stream: %w", rErr)
		}
	}

	if written == 0 {
		return nil, errors.New("downloaded installer is empty")
	}
	return hasher.Sum(nil), nil
}

// ParseWindowsInstallerManifest parses Google Antigravity's electron-updater
// `latest-x64-win.yml` manifest without external YAML dependencies.
func ParseWindowsInstallerManifest(raw []byte) (CoreReleaseInfo, error) {
	var info CoreReleaseInfo
	inFiles := false
	gotFirstFile := false

	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "files:") {
			inFiles = true
			continue
		}
		if strings.HasPrefix(trimmed, "version:") && info.Version == "" {
			info.Version = unquoteYAML(strings.TrimPrefix(trimmed, "version:"))
			continue
		}
		if inFiles {
			if strings.HasPrefix(trimmed, "- url:") {
				if gotFirstFile {
					break
				}
				info.URL = unquoteYAML(strings.TrimPrefix(trimmed, "- url:"))
				gotFirstFile = true
				continue
			}
			if gotFirstFile && strings.HasPrefix(trimmed, "sha512:") && info.SHA512 == "" {
				info.SHA512 = unquoteYAML(strings.TrimPrefix(trimmed, "sha512:"))
				continue
			}
			if gotFirstFile && strings.HasPrefix(trimmed, "size:") && info.Size == 0 {
				if sz, err := strconv.ParseInt(unquoteYAML(strings.TrimPrefix(trimmed, "size:")), 10, 64); err == nil && sz > 0 {
					info.Size = sz
				}
				continue
			}
			// Top-level key terminates the files block.
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(trimmed, "-") {
				inFiles = false
			}
		}
	}

	if strings.TrimSpace(info.URL) == "" {
		return CoreReleaseInfo{}, errors.New("official manifest missing Windows installer URL")
	}
	if strings.TrimSpace(info.Version) == "" {
		info.Version = "latest"
	}
	return info, nil
}

func unquoteYAML(val string) string {
	v := strings.TrimSpace(val)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func isAllowedCoreURL(rawURL string, allowTestHosts bool) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	if strings.Contains(u.Path, "..") || strings.Contains(u.RawPath, "..") {
		return false
	}
	cleanPath := path.Clean(u.Path)
	host := strings.ToLower(u.Hostname())
	if allowTestHosts && (host == "127.0.0.1" || host == "localhost" || host == "::1") && (u.Scheme == "http" || u.Scheme == "https") {
		return true
	}
	if u.Scheme != "https" {
		return false
	}
	switch host {
	case defaultManifestHost:
		return strings.HasPrefix(cleanPath, "/manifest/")
	case defaultBucketHost:
		return strings.HasPrefix(cleanPath, defaultBucketPrefix)
	default:
		return false
	}
}

func marshalStatus(st CoreDownloadStatus) string {
	b, err := json.Marshal(st)
	if err != nil {
		return `{"ok":false,"state":"error","lastError":"failed to encode status"}`
	}
	return string(b)
}

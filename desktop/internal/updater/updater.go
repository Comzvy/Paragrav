// Package updater implements Paragrav Desktop's Obtainium-style automatic
// GitHub Releases updater (direct release polling, regex asset selection,
// fallback to older releases, SHA-256 verification against SHA256SUMS.txt,
// Zip-Slip-safe extraction, and atomic Windows executable swap with rollback).
package updater

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

const (
	DefaultRepoOwner = "Comzvy"
	DefaultRepoName  = "Paragrav"
	DefaultRepoURL   = "https://github.com/Comzvy/Paragrav"
	DefaultAPIBase   = "https://api.github.com"

	// Obtainium-style regex asset filters matching .github/workflows/build-and-release.yml.
	DefaultDesktopAssetFilterRegEx = `^paragrav-desktop-v.*-windows-amd64\.(zip|exe)$`
	DefaultAndroidAssetFilterRegEx = `^paragrav-v.*-arm64\.apk$`

	DefaultCheckInterval = 6 * time.Hour
	DefaultStartupDelay  = 25 * time.Second

	updaterPrefsFilename     = "updater-prefs.json"
	maxReleasesResponseBytes = 4 * 1024 * 1024   // 4 MiB
	maxChecksumBytes         = 256 * 1024        // 256 KiB
	maxDownloadBytes         = 512 * 1024 * 1024 // 512 MiB
	maxZipEntries            = 4096
	maxZipTotalBytes         = 1024 * 1024 * 1024 // 1 GiB
)

var (
	allowedGitHubExact = map[string]bool{
		"github.com":                           true,
		"api.github.com":                       true,
		"objects.githubusercontent.com":        true,
		"release-assets.githubusercontent.com": true,
	}
	allowedGitHubSuffix = []string{
		".github.com",
		".githubusercontent.com",
	}
)

// ObtainiumAdditionalSettings matches Obtainium's GitHub AppSource additionalSettings schema.
type ObtainiumAdditionalSettings struct {
	IncludePrereleases              bool   `json:"includePrereleases"`
	FallbackToOlderReleases         bool   `json:"fallbackToOlderReleases"`
	FilterReleaseTitlesByRegEx      string `json:"filterReleaseTitlesByRegEx"`
	FilterReleaseNotesByRegEx       string `json:"filterReleaseNotesByRegEx"`
	VerifyLatestTag                 bool   `json:"verifyLatestTag"`
	SortMethodChoice                string `json:"sortMethodChoice"`
	UseLatestAssetDateAsReleaseDate bool   `json:"useLatestAssetDateAsReleaseDate"`
	TrackOnly                       bool   `json:"trackOnly"`
	VersionExtractionRegEx          string `json:"versionExtractionRegEx"`
	MatchGroupToUse                 string `json:"matchGroupToUse"`
	VersionDetection                bool   `json:"versionDetection"`
	APKFilterRegEx                  string `json:"apkFilterRegEx"`
	InvertAPKFilter                 bool   `json:"invertAPKFilter"`
	AutoAPKFilterByArch             bool   `json:"autoApkFilterByArch"`
	ExemptFromBackgroundUpdates     bool   `json:"exemptFromBackgroundUpdates"`
	SkipUpdateNotifications         bool   `json:"skipUpdateNotifications"`
	About                           string `json:"about"`
}

// ObtainiumAppEntry matches Obtainium's App.fromJson() schema (lib/models/app.dart).
type ObtainiumAppEntry struct {
	ID                 string `json:"id"`
	URL                string `json:"url"`
	Author             string `json:"author"`
	Name               string `json:"name"`
	PreferredAPKIndex  int    `json:"preferredApkIndex"`
	AdditionalSettings string `json:"additionalSettings"`
}

// ObtainiumExportPayload matches Obtainium's AppsProviderImportExport.import() file schema.
type ObtainiumExportPayload struct {
	Apps []ObtainiumAppEntry `json:"apps"`
}

// CanonicalObtainiumAppEntry returns Paragrav's canonical Obtainium Android config.
func CanonicalObtainiumAppEntry() ObtainiumAppEntry {
	additional := ObtainiumAdditionalSettings{
		IncludePrereleases:              false,
		FallbackToOlderReleases:         true,
		FilterReleaseTitlesByRegEx:      "",
		FilterReleaseNotesByRegEx:       "",
		VerifyLatestTag:                 false,
		SortMethodChoice:                "date",
		UseLatestAssetDateAsReleaseDate: false,
		TrackOnly:                       false,
		VersionExtractionRegEx:          "",
		MatchGroupToUse:                 "",
		VersionDetection:                true,
		APKFilterRegEx:                  DefaultAndroidAssetFilterRegEx,
		InvertAPKFilter:                 false,
		AutoAPKFilterByArch:             true,
		ExemptFromBackgroundUpdates:     false,
		SkipUpdateNotifications:         false,
		About:                           "Ultra-lightweight AI workbench for Android ARM64 - auto-updates from official Paragrav GitHub Releases.",
	}
	inner, _ := json.Marshal(additional)
	return ObtainiumAppEntry{
		ID:                 "com.paragrav",
		URL:                DefaultRepoURL,
		Author:             DefaultRepoOwner,
		Name:               config.AppName,
		PreferredAPKIndex:  0,
		AdditionalSettings: string(inner),
	}
}

// BuildObtainiumExportJSON returns pretty-printed Obtainium import JSON matching obtainium.json.
func BuildObtainiumExportJSON() string {
	b, _ := json.MarshalIndent(ObtainiumExportPayload{
		Apps: []ObtainiumAppEntry{CanonicalObtainiumAppEntry()},
	}, "", "  ")
	return string(b)
}

// BuildObtainiumDeepLink returns `obtainium://app/<encodeURIComponent(json)>`.
func BuildObtainiumDeepLink() string {
	compact, _ := json.Marshal(CanonicalObtainiumAppEntry())
	return "obtainium://app/" + encodeURIComponent(string(compact))
}

// BuildObtainiumRedirectURL returns the official apps.obtainium.imranr.dev redirect link.
func BuildObtainiumRedirectURL() string {
	return "https://apps.obtainium.imranr.dev/redirect?r=" + BuildObtainiumDeepLink()
}

// encodeURIComponent matches ECMA-262 encodeURIComponent byte-for-byte.
func encodeURIComponent(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '!' || c == '~' || c == '*' || c == '\'' || c == '(' || c == ')' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}
	return b.String()
}

// Prefs holds persisted Obtainium-style Desktop auto-update preferences.
type Prefs struct {
	AutoCheck               bool   `json:"autoCheck"`
	IncludePrereleases      bool   `json:"includePrereleases"`
	FallbackToOlderReleases bool   `json:"fallbackToOlderReleases"`
	SkippedVersion          string `json:"skippedVersion,omitempty"`
	LastCheckAt             string `json:"lastCheckAt,omitempty"`
	LastKnownVersion        string `json:"lastKnownVersion,omitempty"`
}

// DefaultPrefs returns Paragrav Desktop's default auto-update settings.
func DefaultPrefs() Prefs {
	return Prefs{
		AutoCheck:               true,
		IncludePrereleases:      false,
		FallbackToOlderReleases: true,
	}
}

// PrefsPatch updates a subset of updater preferences.
type PrefsPatch struct {
	AutoCheck               *bool   `json:"autoCheck,omitempty"`
	IncludePrereleases      *bool   `json:"includePrereleases,omitempty"`
	FallbackToOlderReleases *bool   `json:"fallbackToOlderReleases,omitempty"`
	SkippedVersion          *string `json:"skippedVersion,omitempty"`
}

// GitHubReleaseAsset mirrors one asset returned by GitHub's Releases API.
type GitHubReleaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// GitHubRelease mirrors the subset of fields needed from GitHub's Releases API.
type GitHubRelease struct {
	TagName     string               `json:"tag_name"`
	Name        string               `json:"name"`
	Body        string               `json:"body"`
	HTMLURL     string               `json:"html_url"`
	PublishedAt string               `json:"published_at"`
	Prerelease  bool                 `json:"prerelease"`
	Draft       bool                 `json:"draft"`
	Assets      []GitHubReleaseAsset `json:"assets"`
}

// ReleaseInfo summarizes a selected Paragrav Desktop release.
type ReleaseInfo struct {
	TagName     string `json:"tagName"`
	Version     string `json:"version"`
	Name        string `json:"name,omitempty"`
	Body        string `json:"body,omitempty"`
	HTMLURL     string `json:"htmlUrl"`
	PublishedAt string `json:"publishedAt,omitempty"`
	Prerelease  bool   `json:"prerelease"`
	AssetName   string `json:"assetName,omitempty"`
	AssetURL    string `json:"assetUrl,omitempty"`
	AssetSize   int64  `json:"assetSize,omitempty"`
	ChecksumURL string `json:"checksumUrl,omitempty"`
}

// StatusSnapshot is the JSON payload returned by GET/POST /__paragrav_updates/*.
type StatusSnapshot struct {
	OK                      bool         `json:"ok"`
	Platform                string       `json:"platform"`
	CurrentVersion          string       `json:"currentVersion"`
	CoreVersion             string       `json:"coreVersion"`
	RepoURL                 string       `json:"repoUrl"`
	ReleasesURL             string       `json:"releasesUrl"`
	AssetFilterRegEx        string       `json:"assetFilterRegEx"`
	State                   string       `json:"state"`
	Checking                bool         `json:"checking"`
	UpdateAvailable         bool         `json:"updateAvailable"`
	LatestRelease           *ReleaseInfo `json:"latestRelease,omitempty"`
	AutoCheck               bool         `json:"autoCheck"`
	IncludePrereleases      bool         `json:"includePrereleases"`
	FallbackToOlderReleases bool         `json:"fallbackToOlderReleases"`
	SkippedVersion          string       `json:"skippedVersion,omitempty"`
	LastCheckAt             string       `json:"lastCheckAt,omitempty"`
	ProgressPercent         int          `json:"progressPercent"`
	DownloadedBytes         int64        `json:"downloadedBytes"`
	TotalBytes              int64        `json:"totalBytes"`
	DownloadedPath          string       `json:"downloadedPath,omitempty"`
	DownloadedSHA256        string       `json:"downloadedSha256,omitempty"`
	ChecksumVerified        bool         `json:"checksumVerified"`
	StagedDir               string       `json:"stagedDir,omitempty"`
	RestartRequired         bool         `json:"restartRequired"`
	ManualInstallRequired   bool         `json:"manualInstallRequired"`
	Message                 string       `json:"message,omitempty"`
	LastError               string       `json:"lastError,omitempty"`
	ObtainiumRedirectURL    string       `json:"obtainiumRedirectUrl"`
	ObtainiumDeepLink       string       `json:"obtainiumDeepLink"`
	ObtainiumJSON           string       `json:"obtainiumJson"`
}

// Options configures a Desktop Updater Service.
type Options struct {
	Paths             *config.Paths
	CurrentVersion    string
	CoreVersion       string
	RepoOwner         string
	RepoName          string
	APIBaseURL        string
	AssetFilterRegEx  string
	HTTPClient        *http.Client
	AllowTestHosts    bool
	TargetExePath     string
	StartupDelay      time.Duration
	CheckInterval     time.Duration
	Host              contracts.Win32Host
	OnUpdateAvailable func(rel ReleaseInfo)
	Logger            func(format string, args ...any)
}

// Service manages Paragrav Desktop's Obtainium-style GitHub Releases updates.
type Service struct {
	paths            *config.Paths
	prefsPath        string
	updatesDir       string
	currentVersion   string
	coreVersion      string
	repoOwner        string
	repoName         string
	repoURL          string
	apiBaseURL       string
	assetFilterRegEx string
	assetRe          *regexp.Regexp
	allowTestHosts   bool
	targetExePath    string
	startupDelay     time.Duration
	checkInterval    time.Duration
	httpClient       *http.Client
	downloadClient   *http.Client
	host             contracts.Win32Host
	onUpdateFound    func(rel ReleaseInfo)
	logger           func(format string, args ...any)

	obtainiumRedirectURL string
	obtainiumDeepLink    string
	obtainiumJSON        string

	mu                    sync.RWMutex
	prefs                 Prefs
	state                 string
	checking              bool
	updateAvailable       bool
	latestRelease         *ReleaseInfo
	progressPercent       int
	downloadedBytes       int64
	totalBytes            int64
	downloadedPath        string
	downloadedVersion     string
	downloadedSHA256      string
	checksumVerified      bool
	stagedDir             string
	restartRequired       bool
	manualInstallRequired bool
	message               string
	lastError             string
	notifiedVersion       string

	bgMu     sync.Mutex
	bgCancel context.CancelFunc
	bgDone   chan struct{}
}

// Compile-time check that *Service implements contracts.UpdaterService.
var _ contracts.UpdaterService = (*Service)(nil)

// NewService constructs a configured Desktop Updater Service and loads persisted prefs.
func NewService(opts Options) *Service {
	owner := strings.TrimSpace(opts.RepoOwner)
	if owner == "" {
		owner = DefaultRepoOwner
	}
	repo := strings.TrimSpace(opts.RepoName)
	if repo == "" {
		repo = DefaultRepoName
	}
	curVer := strings.TrimSpace(opts.CurrentVersion)
	if curVer == "" {
		curVer = config.AppVersionName
	}
	coreVer := strings.TrimSpace(opts.CoreVersion)
	if coreVer == "" {
		coreVer = config.CoreVersion
	}
	apiBase := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	filterStr := strings.TrimSpace(opts.AssetFilterRegEx)
	if filterStr == "" {
		filterStr = DefaultDesktopAssetFilterRegEx
	}
	re, err := regexp.Compile(filterStr)
	if err != nil {
		filterStr = DefaultDesktopAssetFilterRegEx
		re = regexp.MustCompile(filterStr)
	}
	startupDelay := opts.StartupDelay
	if startupDelay <= 0 {
		startupDelay = DefaultStartupDelay
	}
	checkInterval := opts.CheckInterval
	if checkInterval <= 0 {
		checkInterval = DefaultCheckInterval
	}

	var prefsPath, updatesDir string
	if opts.Paths != nil {
		if strings.TrimSpace(opts.Paths.ConfigDir) != "" {
			prefsPath = filepath.Join(opts.Paths.ConfigDir, updaterPrefsFilename)
		}
		if strings.TrimSpace(opts.Paths.DataDir) != "" {
			updatesDir = filepath.Join(opts.Paths.DataDir, "updates")
		}
	}

	allowTest := opts.AllowTestHosts
	client := opts.HTTPClient
	dlClient := opts.HTTPClient
	if client == nil {
		client = newGuardedHTTPClient(allowTest, 45*time.Second)
		dlClient = newGuardedHTTPClient(allowTest, 15*time.Minute)
	}

	s := &Service{
		paths:                opts.Paths,
		prefsPath:            prefsPath,
		updatesDir:           updatesDir,
		currentVersion:       NormalizeVersion(curVer),
		coreVersion:          coreVer,
		repoOwner:            owner,
		repoName:             repo,
		repoURL:              fmt.Sprintf("https://github.com/%s/%s", owner, repo),
		apiBaseURL:           apiBase,
		assetFilterRegEx:     filterStr,
		assetRe:              re,
		allowTestHosts:       allowTest,
		targetExePath:        strings.TrimSpace(opts.TargetExePath),
		startupDelay:         startupDelay,
		checkInterval:        checkInterval,
		httpClient:           client,
		downloadClient:       dlClient,
		host:                 opts.Host,
		onUpdateFound:        opts.OnUpdateAvailable,
		logger:               opts.Logger,
		obtainiumRedirectURL: BuildObtainiumRedirectURL(),
		obtainiumDeepLink:    BuildObtainiumDeepLink(),
		obtainiumJSON:        BuildObtainiumExportJSON(),
		prefs:                DefaultPrefs(),
		state:                "idle",
	}
	s.loadPrefs()
	return s
}

func newGuardedHTTPClient(allowTestHosts bool, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			return ValidateAllowedURL(req.URL.String(), allowTestHosts)
		},
	}
}

// ValidateAllowedURL enforces strict HTTPS and GitHub host allowlisting (SSRF guard).
func ValidateAllowedURL(rawURL string, allowTestHosts bool) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("empty URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("malformed URL: %w", err)
	}
	if u.User != nil {
		return errors.New("URL credentials not allowed")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return errors.New("missing URL host")
	}
	if allowTestHosts && (host == "127.0.0.1" || host == "localhost" || host == "::1") && (scheme == "http" || scheme == "https") {
		return nil
	}
	if scheme != "https" {
		return fmt.Errorf("disallowed URL scheme %q (https required)", scheme)
	}
	if allowedGitHubExact[host] {
		return nil
	}
	for _, suf := range allowedGitHubSuffix {
		if strings.HasSuffix(host, suf) && len(host) > len(suf) {
			return nil
		}
	}
	return fmt.Errorf("disallowed update host %q", host)
}

func (s *Service) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger(format, args...)
	}
}

func (s *Service) loadPrefs() {
	if s.prefsPath == "" {
		return
	}
	raw, err := os.ReadFile(s.prefsPath)
	if err != nil {
		return
	}
	p := DefaultPrefs()
	if err := json.Unmarshal(raw, &p); err != nil {
		return
	}
	p.SkippedVersion = NormalizeVersion(p.SkippedVersion)
	s.mu.Lock()
	s.prefs = p
	s.mu.Unlock()
}

func (s *Service) savePrefsLocked(p Prefs) error {
	if s.prefsPath == "" {
		return nil
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return config.WriteTextFileAtomic(s.prefsPath, data)
}

// StartBackgroundLoop begins non-blocking periodic GitHub Release update checks.
func (s *Service) StartBackgroundLoop(ctx context.Context) {
	s.bgMu.Lock()
	if s.bgCancel != nil {
		s.bgMu.Unlock()
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.bgCancel = cancel
	s.bgDone = done
	s.bgMu.Unlock()

	go func() {
		defer close(done)
		initial := time.NewTimer(s.startupDelay)
		defer initial.Stop()
		select {
		case <-loopCtx.Done():
			return
		case <-initial.C:
		}

		runOnce := func() {
			s.mu.RLock()
			enabled := s.prefs.AutoCheck
			s.mu.RUnlock()
			if !enabled {
				return
			}
			checkCtx, cCancel := context.WithTimeout(loopCtx, 25*time.Second)
			defer cCancel()
			snap := s.Check(checkCtx)
			if snap.UpdateAvailable && snap.LatestRelease != nil {
				s.maybeNotifyUpdate(*snap.LatestRelease)
			}
		}

		runOnce()

		ticker := time.NewTicker(s.checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				runOnce()
			}
		}
	}()
}

// Stop stops any active background update check loop.
func (s *Service) Stop() {
	s.bgMu.Lock()
	cancel := s.bgCancel
	done := s.bgDone
	s.bgCancel = nil
	s.bgDone = nil
	s.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *Service) maybeNotifyUpdate(rel ReleaseInfo) {
	s.mu.Lock()
	if rel.Version == "" || rel.Version == s.prefs.SkippedVersion || rel.Version == s.notifiedVersion {
		s.mu.Unlock()
		return
	}
	s.notifiedVersion = rel.Version
	cb := s.onUpdateFound
	host := s.host
	s.mu.Unlock()

	if cb != nil {
		cb(rel)
		return
	}
	if host != nil {
		_ = host.ShowNotification(
			"paragrav-update-"+rel.Version,
			"Paragrav Update Available",
			fmt.Sprintf("Paragrav v%s is ready to download in Settings -> General -> Updates.", rel.Version),
			false,
		)
	}
}

// Snapshot returns a thread-safe copy of the current updater status.
func (s *Service) Snapshot() StatusSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked()
}

func (s *Service) snapshotLocked() StatusSnapshot {
	var relCopy *ReleaseInfo
	if s.latestRelease != nil {
		cp := *s.latestRelease
		relCopy = &cp
	}
	return StatusSnapshot{
		OK:                      s.lastError == "",
		Platform:                "windows",
		CurrentVersion:          s.currentVersion,
		CoreVersion:             s.coreVersion,
		RepoURL:                 s.repoURL,
		ReleasesURL:             s.repoURL + "/releases",
		AssetFilterRegEx:        s.assetFilterRegEx,
		State:                   s.state,
		Checking:                s.checking,
		UpdateAvailable:         s.updateAvailable,
		LatestRelease:           relCopy,
		AutoCheck:               s.prefs.AutoCheck,
		IncludePrereleases:      s.prefs.IncludePrereleases,
		FallbackToOlderReleases: s.prefs.FallbackToOlderReleases,
		SkippedVersion:          s.prefs.SkippedVersion,
		LastCheckAt:             s.prefs.LastCheckAt,
		ProgressPercent:         s.progressPercent,
		DownloadedBytes:         s.downloadedBytes,
		TotalBytes:              s.totalBytes,
		DownloadedPath:          s.downloadedPath,
		DownloadedSHA256:        s.downloadedSHA256,
		ChecksumVerified:        s.checksumVerified,
		StagedDir:               s.stagedDir,
		RestartRequired:         s.restartRequired,
		ManualInstallRequired:   s.manualInstallRequired,
		Message:                 s.message,
		LastError:               s.lastError,
		ObtainiumRedirectURL:    s.obtainiumRedirectURL,
		ObtainiumDeepLink:       s.obtainiumDeepLink,
		ObtainiumJSON:           s.obtainiumJSON,
	}
}

// StatusJSON implements contracts.UpdaterService.
func (s *Service) StatusJSON() string {
	b, _ := json.Marshal(s.Snapshot())
	return string(b)
}

// UpdatePrefsJSON implements contracts.UpdaterService.
func (s *Service) UpdatePrefsJSON(patchJSON string) string {
	var patch PrefsPatch
	if err := json.Unmarshal([]byte(patchJSON), &patch); err != nil {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": "Invalid preferences JSON"})
		return string(b)
	}
	snap := s.UpdatePrefs(patch)
	b, _ := json.Marshal(snap)
	return string(b)
}

// UpdatePrefs updates and persists Obtainium-style Desktop update preferences.
func (s *Service) UpdatePrefs(patch PrefsPatch) StatusSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if patch.AutoCheck != nil {
		s.prefs.AutoCheck = *patch.AutoCheck
	}
	if patch.IncludePrereleases != nil {
		s.prefs.IncludePrereleases = *patch.IncludePrereleases
	}
	if patch.FallbackToOlderReleases != nil {
		s.prefs.FallbackToOlderReleases = *patch.FallbackToOlderReleases
	}
	if patch.SkippedVersion != nil {
		s.prefs.SkippedVersion = NormalizeVersion(*patch.SkippedVersion)
	}
	if err := s.savePrefsLocked(s.prefs); err != nil {
		s.lastError = fmt.Sprintf("save updater prefs: %v", err)
	} else {
		s.lastError = ""
	}
	return s.snapshotLocked()
}

// SelectRelease applies Obtainium-style GitHub Releases filtering:
// skips drafts, respects includePrereleases, matches Desktop assets with assetRe
// (preferring .zip over .exe), and honors fallbackToOlderReleases when the newest
// release does not include a matching Windows Desktop asset.
func SelectRelease(
	releases []GitHubRelease,
	assetRe *regexp.Regexp,
	includePrereleases bool,
	fallbackToOlder bool,
) (*ReleaseInfo, bool) {
	if assetRe == nil {
		assetRe = regexp.MustCompile(DefaultDesktopAssetFilterRegEx)
	}
	checkedEligible := 0
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		if rel.Prerelease && !includePrereleases {
			continue
		}
		ver := NormalizeVersion(rel.TagName)
		if _, ok := ParseSemver(ver); !ok {
			continue
		}
		checkedEligible++

		var chosenAsset *GitHubReleaseAsset
		var checksumURL string
		for i := range rel.Assets {
			a := rel.Assets[i]
			if strings.EqualFold(a.Name, "SHA256SUMS.txt") {
				checksumURL = a.BrowserDownloadURL
				continue
			}
			if !assetRe.MatchString(a.Name) {
				continue
			}
			// Prefer .zip bundle (contains paragrav-desktop.exe + web/) over standalone .exe.
			if chosenAsset == nil ||
				(strings.HasSuffix(strings.ToLower(a.Name), ".zip") &&
					!strings.HasSuffix(strings.ToLower(chosenAsset.Name), ".zip")) {
				cp := a
				chosenAsset = &cp
			}
		}

		if chosenAsset != nil {
			htmlURL := strings.TrimSpace(rel.HTMLURL)
			if htmlURL == "" {
				htmlURL = fmt.Sprintf("%s/releases/tag/%s", DefaultRepoURL, rel.TagName)
			}
			return &ReleaseInfo{
				TagName:     rel.TagName,
				Version:     ver,
				Name:        strings.TrimSpace(rel.Name),
				Body:        rel.Body,
				HTMLURL:     htmlURL,
				PublishedAt: rel.PublishedAt,
				Prerelease:  rel.Prerelease,
				AssetName:   chosenAsset.Name,
				AssetURL:    chosenAsset.BrowserDownloadURL,
				AssetSize:   chosenAsset.Size,
				ChecksumURL: checksumURL,
			}, true
		}

		if !fallbackToOlder && checkedEligible >= 1 {
			// Latest eligible release has no Desktop asset and fallback is disabled.
			return nil, false
		}
	}
	return nil, false
}

// CheckJSON implements contracts.UpdaterService.
func (s *Service) CheckJSON(ctx context.Context) string {
	b, _ := json.Marshal(s.Check(ctx))
	return string(b)
}

// Check queries GitHub Releases for the latest matching Paragrav Desktop release.
func (s *Service) Check(ctx context.Context) StatusSnapshot {
	s.mu.Lock()
	if s.checking || s.state == "downloading" || s.state == "applying" {
		snap := s.snapshotLocked()
		s.mu.Unlock()
		return snap
	}
	s.checking = true
	s.state = "checking"
	s.lastError = ""
	s.message = "Checking GitHub Releases..."
	includePre := s.prefs.IncludePrereleases
	fallbackOlder := s.prefs.FallbackToOlderReleases
	s.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}

	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases?per_page=20", s.apiBaseURL, s.repoOwner, s.repoName)
	releases, fetchErr := s.fetchReleases(ctx, endpoint)

	nowRFC3339 := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.checking = false
	s.prefs.LastCheckAt = nowRFC3339

	if fetchErr != nil {
		s.state = "error"
		s.lastError = fetchErr.Error()
		s.message = "Update check failed"
		_ = s.savePrefsLocked(s.prefs)
		s.logf("[updater] check failed: %v", fetchErr)
		return s.snapshotLocked()
	}

	selected, found := SelectRelease(releases, s.assetRe, includePre, fallbackOlder)
	if !found {
		s.latestRelease = nil
		s.updateAvailable = false
		s.state = "up-to-date"
		s.lastError = ""
		s.message = fmt.Sprintf("Paragrav Desktop v%s is up to date (no newer Desktop release published yet)", s.currentVersion)
		_ = s.savePrefsLocked(s.prefs)
		return s.snapshotLocked()
	}

	s.latestRelease = selected
	s.prefs.LastKnownVersion = selected.Version
	if IsNewerVersion(selected.Version, s.currentVersion) {
		s.updateAvailable = true
		if s.downloadedPath != "" && NormalizeVersion(s.downloadedVersion) == NormalizeVersion(selected.Version) && s.checksumVerified {
			s.state = "downloaded"
			s.message = fmt.Sprintf("Update v%s downloaded and verified — ready to apply", selected.Version)
		} else {
			s.state = "available"
			s.message = fmt.Sprintf("Paragrav Desktop v%s is available (current: v%s)", selected.Version, s.currentVersion)
		}
	} else {
		s.updateAvailable = false
		s.state = "up-to-date"
		s.message = fmt.Sprintf("Paragrav Desktop v%s is up to date", s.currentVersion)
	}
	s.lastError = ""
	_ = s.savePrefsLocked(s.prefs)
	return s.snapshotLocked()
}

func (s *Service) fetchReleases(ctx context.Context, endpoint string) ([]GitHubRelease, error) {
	if err := ValidateAllowedURL(endpoint, s.allowTestHosts); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", fmt.Sprintf("Paragrav-Desktop/%s", s.currentVersion))

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request GitHub Releases: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		// Repository has no published releases yet or is private.
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub Releases API returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleasesResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read GitHub Releases response: %w", err)
	}
	var releases []GitHubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("parse GitHub Releases JSON: %w", err)
	}
	return releases, nil
}

// DownloadJSON implements contracts.UpdaterService.
func (s *Service) DownloadJSON(ctx context.Context) string {
	b, _ := json.Marshal(s.Download(ctx))
	return string(b)
}

// Download downloads the latest matched Desktop release asset into <DataDir>/updates/v<ver>/
// and verifies SHA-256 against SHA256SUMS.txt (fail-closed if SHA256SUMS.txt is present).
func (s *Service) Download(ctx context.Context) StatusSnapshot {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if s.state == "downloading" || s.state == "applying" {
		snap := s.snapshotLocked()
		s.mu.Unlock()
		return snap
	}
	rel := s.latestRelease
	avail := s.updateAvailable
	s.mu.Unlock()

	if rel == nil || !avail {
		snap := s.Check(ctx)
		if !snap.UpdateAvailable || snap.LatestRelease == nil {
			return snap
		}
		rel = snap.LatestRelease
	}

	if strings.TrimSpace(rel.AssetURL) == "" || strings.TrimSpace(rel.AssetName) == "" {
		return s.setErrorState("Release has no downloadable Desktop asset")
	}
	if err := ValidateAllowedURL(rel.AssetURL, s.allowTestHosts); err != nil {
		return s.setErrorState(fmt.Sprintf("Blocked unsafe download URL: %v", err))
	}

	cleanAsset := filepath.Base(strings.ReplaceAll(rel.AssetName, "\\", "/"))
	if cleanAsset == "" || cleanAsset == "." || cleanAsset == "/" || strings.Contains(cleanAsset, "..") {
		return s.setErrorState("Invalid release asset filename")
	}

	baseDir := s.updatesDir
	if baseDir == "" {
		baseDir = filepath.Join(os.TempDir(), "paragrav-updates")
	}
	verDir, verErr := resolveSafeVersionDir(baseDir, rel.Version)
	if verErr != nil {
		return s.setErrorState(fmt.Sprintf("Blocked unsafe release version path: %v", verErr))
	}
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		return s.setErrorState(fmt.Sprintf("Create update directory: %v", err))
	}
	destPath := filepath.Join(verDir, cleanAsset)
	partPath := destPath + ".part"

	s.mu.Lock()
	if s.state == "downloading" || s.state == "applying" {
		snap := s.snapshotLocked()
		s.mu.Unlock()
		return snap
	}
	s.state = "downloading"
	s.lastError = ""
	s.progressPercent = 0
	s.downloadedBytes = 0
	s.totalBytes = rel.AssetSize
	s.checksumVerified = false
	s.downloadedPath = ""
	s.downloadedSHA256 = ""
	s.message = fmt.Sprintf("Downloading %s...", cleanAsset)
	s.mu.Unlock()

	dlClient := s.downloadClient
	if dlClient == nil {
		dlClient = newGuardedHTTPClient(s.allowTestHosts, 15*time.Minute)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.AssetURL, nil)
	if err != nil {
		return s.setErrorState(fmt.Sprintf("Create download request: %v", err))
	}
	req.Header.Set("User-Agent", fmt.Sprintf("Paragrav-Desktop/%s", s.currentVersion))

	resp, err := dlClient.Do(req)
	if err != nil {
		return s.setErrorState(fmt.Sprintf("Download failed: %v", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.setErrorState(fmt.Sprintf("Download server returned HTTP %d", resp.StatusCode))
	}
	total := resp.ContentLength
	if total <= 0 {
		total = rel.AssetSize
	}

	outFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return s.setErrorState(fmt.Sprintf("Create temp download file: %v", err))
	}

	buf := make([]byte, 64*1024)
	var written int64
	limited := io.LimitReader(resp.Body, maxDownloadBytes+1)
	for {
		n, rErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxDownloadBytes {
				_ = outFile.Close()
				_ = os.Remove(partPath)
				return s.setErrorState("Download exceeded maximum allowed size (512 MiB)")
			}
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				_ = outFile.Close()
				_ = os.Remove(partPath)
				return s.setErrorState(fmt.Sprintf("Write download file: %v", wErr))
			}
			s.mu.Lock()
			s.downloadedBytes = written
			s.totalBytes = total
			if total > 0 {
				pct := int((written * 100) / total)
				if pct > 99 {
					pct = 99
				}
				s.progressPercent = pct
			}
			s.mu.Unlock()
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			_ = outFile.Close()
			_ = os.Remove(partPath)
			return s.setErrorState(fmt.Sprintf("Download stream interrupted: %v", rErr))
		}
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(partPath)
		return s.setErrorState(fmt.Sprintf("Close download file: %v", err))
	}

	// Verify SHA-256 against SHA256SUMS.txt (strictly fail-closed!).
	actualHash, hashErr := ComputeFileSHA256(partPath)
	if hashErr != nil {
		_ = os.Remove(partPath)
		return s.setErrorState(fmt.Sprintf("Compute SHA-256: %v", hashErr))
	}
	if strings.TrimSpace(rel.ChecksumURL) == "" {
		_ = os.Remove(partPath)
		return s.setErrorState("Release is missing required SHA256SUMS.txt checksum manifest")
	}
	expectedHash, csErr := s.fetchExpectedChecksum(ctx, rel.ChecksumURL, cleanAsset)
	if csErr != nil {
		_ = os.Remove(partPath)
		return s.setErrorState(fmt.Sprintf("SHA-256 checksum fetch failed: %v", csErr))
	}
	if expectedHash == "" {
		_ = os.Remove(partPath)
		return s.setErrorState(fmt.Sprintf("SHA256SUMS.txt is missing an entry for %s", cleanAsset))
	}
	if _, vErr := VerifyFileSHA256(partPath, expectedHash); vErr != nil {
		_ = os.Remove(partPath)
		return s.setErrorState(fmt.Sprintf("Verification failed: %v", vErr))
	}
	verified := true

	_ = os.Remove(destPath)
	if err := os.Rename(partPath, destPath); err != nil {
		_ = os.Remove(partPath)
		return s.setErrorState(fmt.Sprintf("Finalize download file: %v", err))
	}

	s.mu.Lock()
	s.state = "downloaded"
	s.progressPercent = 100
	s.downloadedBytes = written
	if s.totalBytes <= 0 {
		s.totalBytes = written
	}
	s.downloadedPath = destPath
	s.downloadedVersion = NormalizeVersion(rel.Version)
	s.downloadedSHA256 = actualHash
	s.checksumVerified = verified
	s.lastError = ""
	s.message = fmt.Sprintf("Downloaded & SHA-256 verified %s — ready to apply", cleanAsset)
	snap := s.snapshotLocked()
	s.mu.Unlock()
	return snap
}

func (s *Service) fetchExpectedChecksum(ctx context.Context, checksumURL, assetName string) (string, error) {
	if err := ValidateAllowedURL(checksumURL, s.allowTestHosts); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("Paragrav-Desktop/%s", s.currentVersion))

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d fetching SHA256SUMS.txt", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumBytes))
	if err != nil {
		return "", err
	}
	sums := ParseSHA256Sums(string(raw))
	return sums[assetName], nil
}

// ApplyJSON implements contracts.UpdaterService.
func (s *Service) ApplyJSON(ctx context.Context) string {
	b, _ := json.Marshal(s.Apply(ctx))
	return string(b)
}

// Apply extracts (if .zip) and atomically swaps the installed Paragrav Desktop
// executable (plus adjacent web/ assets if bundled). Falls back cleanly to
// ManualInstallRequired if the current install directory is read-only or ephemeral.
func (s *Service) Apply(ctx context.Context) StatusSnapshot {
	s.mu.Lock()
	if s.state == "downloading" || s.state == "applying" || (s.state == "applied" && s.restartRequired) {
		snap := s.snapshotLocked()
		s.mu.Unlock()
		return snap
	}
	dlPath := s.downloadedPath
	rel := s.latestRelease
	s.mu.Unlock()

	if dlPath == "" {
		snap := s.Download(ctx)
		if snap.LastError != "" || snap.DownloadedPath == "" {
			return snap
		}
		dlPath = snap.DownloadedPath
		rel = snap.LatestRelease
	}

	s.mu.Lock()
	if s.state == "applying" || (s.state == "applied" && s.restartRequired) {
		snap := s.snapshotLocked()
		s.mu.Unlock()
		return snap
	}
	s.state = "applying"
	s.lastError = ""
	s.message = "Staging update..."
	s.mu.Unlock()

	var stagedDir, stagedExe, stagedWeb string
	if strings.HasSuffix(strings.ToLower(dlPath), ".zip") {
		stagedDir = filepath.Join(filepath.Dir(dlPath), "staged")
		_ = os.RemoveAll(stagedDir)
		if err := SafeExtractZip(dlPath, stagedDir); err != nil {
			return s.setErrorState(fmt.Sprintf("Extract update archive: %v", err))
		}
		var findErr error
		stagedExe, stagedWeb, findErr = findStagedDesktopPayload(stagedDir)
		if findErr != nil {
			return s.setErrorState(findErr.Error())
		}
	} else if strings.HasSuffix(strings.ToLower(dlPath), ".exe") {
		stagedDir = filepath.Dir(dlPath)
		stagedExe = dlPath
	} else {
		return s.setErrorState("Unsupported update package format")
	}

	targetExe := s.targetExePath
	explicitTarget := targetExe != ""
	if targetExe == "" {
		if exe, err := os.Executable(); err == nil {
			targetExe = exe
		}
	}

	canAutoSwap := targetExe != "" &&
		(explicitTarget || !isRunningFromTempGoBuild(targetExe)) &&
		canSwapExecutableInPlace(targetExe)

	if !canAutoSwap {
		s.mu.Lock()
		s.state = "applied"
		s.stagedDir = stagedDir
		s.manualInstallRequired = true
		s.restartRequired = false
		s.lastError = ""
		s.message = fmt.Sprintf("Verified update staged at %s — open folder to replace paragrav-desktop.exe", stagedDir)
		snap := s.snapshotLocked()
		s.mu.Unlock()
		return snap
	}

	if err := ApplyStagedUpdate(targetExe, stagedExe, stagedWeb); err != nil {
		return s.setErrorState(fmt.Sprintf("Apply update failed (original executable preserved): %v", err))
	}

	verLabel := ""
	if rel != nil && rel.Version != "" {
		verLabel = "v" + rel.Version + " "
	}
	s.mu.Lock()
	s.state = "applied"
	s.stagedDir = stagedDir
	s.restartRequired = true
	s.manualInstallRequired = false
	s.lastError = ""
	s.message = fmt.Sprintf("Paragrav Desktop %sinstalled — restart Paragrav to launch the new version", verLabel)
	snap := s.snapshotLocked()
	s.mu.Unlock()
	return snap
}

// OpenUpdateFolder opens the downloaded/staged update folder in Explorer via Win32Host.
func (s *Service) OpenUpdateFolder() error {
	s.mu.RLock()
	dir := s.stagedDir
	if dir == "" && s.downloadedPath != "" {
		dir = filepath.Dir(s.downloadedPath)
	}
	if dir == "" {
		dir = s.updatesDir
	}
	host := s.host
	s.mu.RUnlock()

	if dir == "" {
		return errors.New("no update directory available yet")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if host == nil {
		return errors.New("desktop host unavailable")
	}
	return host.OpenLocalFile(dir)
}

// OpenReleasePage opens the selected GitHub Release (or Releases overview / Obtainium redirect)
// in the system browser via Win32Host.
func (s *Service) OpenReleasePage(kind string) error {
	s.mu.RLock()
	host := s.host
	target := s.repoURL + "/releases"
	if kind == "obtainium" {
		target = s.obtainiumRedirectURL
	} else if s.latestRelease != nil && strings.TrimSpace(s.latestRelease.HTMLURL) != "" {
		cand := strings.TrimSpace(s.latestRelease.HTMLURL)
		if ValidateAllowedURL(cand, s.allowTestHosts) == nil {
			target = cand
		}
	}
	s.mu.RUnlock()

	if host == nil {
		return errors.New("desktop host unavailable")
	}
	return host.OpenExternalURL(target)
}

func (s *Service) setErrorState(msg string) StatusSnapshot {
	s.mu.Lock()
	s.state = "error"
	s.checking = false
	s.lastError = msg
	s.message = msg
	snap := s.snapshotLocked()
	s.mu.Unlock()
	return snap
}

// resolveSafeVersionDir computes `<absBase>/v<version>` while strictly validating
// SemVer 2.0.0 syntax and ensuring the resulting directory stays a single direct
// child inside baseDir (zero path traversal).
func resolveSafeVersionDir(baseDir, rawVersion string) (string, error) {
	norm := NormalizeVersion(rawVersion)
	if _, ok := ParseSemver(norm); !ok {
		return "", fmt.Errorf("invalid release version %q", rawVersion)
	}
	if strings.ContainsAny(norm, `/\:`) || strings.Contains(norm, "..") {
		return "", fmt.Errorf("unsafe characters in release version %q", rawVersion)
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	verDir := filepath.Join(absBase, "v"+norm)
	rel, err := filepath.Rel(absBase, verDir)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		strings.ContainsAny(rel, `/\`) {
		return "", fmt.Errorf("version directory %q escapes updates root", verDir)
	}
	return verDir, nil
}

// SafeExtractZip extracts zipPath into destDir with strict Zip-Slip, symlink,
// entry-count, and total-byte protection.
func SafeExtractZip(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	if len(zr.File) == 0 {
		return errors.New("zip archive is empty")
	}
	if len(zr.File) > maxZipEntries {
		return fmt.Errorf("zip archive exceeds max entry count (%d)", maxZipEntries)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	var totalWritten int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink entry in zip: %s", f.Name)
		}
		relName := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(relName, "/") || strings.Contains(relName, ":") {
			return fmt.Errorf("refusing unsafe zip entry path: %s", f.Name)
		}
		targetPath := filepath.Join(cleanDest, filepath.FromSlash(relName))
		relCheck, rErr := filepath.Rel(cleanDest, targetPath)
		if rErr != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
			return fmt.Errorf("zip-slip path rejected: %s", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return err
		}
		remaining := maxZipTotalBytes - totalWritten
		if remaining <= 0 {
			_ = out.Close()
			_ = rc.Close()
			return errors.New("zip archive exceeds maximum extracted size")
		}
		n, cErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		_ = out.Close()
		_ = rc.Close()
		if cErr != nil {
			return cErr
		}
		totalWritten += n
		if totalWritten > maxZipTotalBytes {
			return errors.New("zip archive exceeds maximum extracted size")
		}
	}
	return nil
}

func findStagedDesktopPayload(stagedDir string) (exePath string, webDir string, err error) {
	// Support both flat zip (`paragrav-desktop.exe`, `web/`) and single top-level folder zip.
	directExe := filepath.Join(stagedDir, "paragrav-desktop.exe")
	if info, stErr := os.Stat(directExe); stErr == nil && !info.IsDir() {
		exePath = directExe
		candWeb := filepath.Join(stagedDir, "web")
		if wInfo, wErr := os.Stat(filepath.Join(candWeb, "index.html")); wErr == nil && !wInfo.IsDir() {
			webDir = candWeb
		}
		return exePath, webDir, nil
	}
	entries, rErr := os.ReadDir(stagedDir)
	if rErr != nil {
		return "", "", rErr
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub := filepath.Join(stagedDir, e.Name())
		subExe := filepath.Join(sub, "paragrav-desktop.exe")
		if info, stErr := os.Stat(subExe); stErr == nil && !info.IsDir() {
			exePath = subExe
			candWeb := filepath.Join(sub, "web")
			if wInfo, wErr := os.Stat(filepath.Join(candWeb, "index.html")); wErr == nil && !wInfo.IsDir() {
				webDir = candWeb
			}
			return exePath, webDir, nil
		}
	}
	return "", "", errors.New("staged update archive is missing paragrav-desktop.exe")
}

// ApplyStagedUpdate copies stagedExe onto the same volume as currentExePath,
// atomically swaps currentExePath -> currentExePath.bak -> new exe (with rollback
// if the second rename fails), and updates an adjacent web/ directory when present.
func ApplyStagedUpdate(currentExePath, stagedExePath, stagedWebDir string) error {
	if strings.TrimSpace(currentExePath) == "" || strings.TrimSpace(stagedExePath) == "" {
		return errors.New("missing executable paths")
	}
	installDir := filepath.Dir(currentExePath)
	sameVolNew := filepath.Join(installDir, "."+filepath.Base(currentExePath)+".new")
	backupExe := currentExePath + ".bak"

	if err := copyFileAtomicTemp(stagedExePath, sameVolNew); err != nil {
		return fmt.Errorf("stage new executable: %w", err)
	}
	_ = os.Remove(backupExe)
	if err := os.Rename(currentExePath, backupExe); err != nil {
		_ = os.Remove(sameVolNew)
		return fmt.Errorf("backup running executable: %w", err)
	}
	if err := os.Rename(sameVolNew, currentExePath); err != nil {
		// Rollback original executable immediately.
		_ = os.Rename(backupExe, currentExePath)
		_ = os.Remove(sameVolNew)
		return fmt.Errorf("install new executable: %w", err)
	}

	// If a bundled web/ directory was shipped and an adjacent web/ exists next to the exe,
	// swap it safely too so UI assets stay in sync with the updated executable.
	if stagedWebDir != "" {
		targetWeb := filepath.Join(installDir, "web")
		if info, err := os.Stat(targetWeb); err == nil && info.IsDir() {
			newWeb := filepath.Join(installDir, ".web.new")
			bakWeb := filepath.Join(installDir, ".web.bak")
			_ = os.RemoveAll(newWeb)
			if err := copyDirRecursive(stagedWebDir, newWeb); err != nil {
				_ = os.RemoveAll(newWeb)
				return fmt.Errorf("stage updated web assets: %w", err)
			}
			_ = os.RemoveAll(bakWeb)
			if rErr := os.Rename(targetWeb, bakWeb); rErr != nil {
				_ = os.RemoveAll(newWeb)
				return fmt.Errorf("backup existing web assets: %w", rErr)
			}
			if rErr2 := os.Rename(newWeb, targetWeb); rErr2 != nil {
				_ = os.Rename(bakWeb, targetWeb)
				_ = os.RemoveAll(newWeb)
				return fmt.Errorf("install updated web assets: %w", rErr2)
			}
			_ = os.RemoveAll(bakWeb)
		}
	}
	return nil
}

func copyFileAtomicTemp(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func copyDirRecursive(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFileAtomicTemp(p, target)
	})
}

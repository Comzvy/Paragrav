package builder

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agy/internal/builder/webpatch"
)

const (
	// Official Google Antigravity Hub Electron auto-updater manifest base URL
	// (verified directly from upstream resources/app-update.yml).
	DefaultAutoUpdaterBaseURL = "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest"
	// Official Antigravity download page used as a resilient secondary discovery source.
	DefaultDownloadPageURL = "https://antigravity.google/download"
	// Official Google Cloud Storage public bucket prefix for Antigravity Hub artifacts.
	DefaultPublicBucketBaseURL = "https://storage.googleapis.com/antigravity-public/antigravity-hub"

	maxUpdaterManifestBytes = 2 * 1024 * 1024   // 2 MiB
	maxDownloadPageBytes    = 4 * 1024 * 1024   // 4 MiB
	maxUpstreamBinaryBytes  = 512 * 1024 * 1024 // 512 MiB
	maxEmbeddedZipEntries   = 4096
	maxEmbeddedZipBytes     = 256 * 1024 * 1024 // 256 MiB
	maxUpstreamRedirects    = 5
)

var (
	allowedUpstreamHosts = map[string]bool{
		"antigravity-hub-auto-updater-974169037036.us-central1.run.app": true,
		"antigravity.google":                                            true,
		"storage.googleapis.com":                                        true,
	}

	// Paragrav-owned top-level paths inside web/ that upstream sync MUST NEVER overwrite or delete.
	paragravOwnedWebTopLevel = map[string]bool{
		"index.html":    true,
		"jetbox.css":    true,
		"dark.png":      true,
		"light.png":     true,
		"src":           true,
		"src.manifest":  true,
		"generated":     true,
		"README.md":     true,
		"tests":         true,
		"build.sh":      true,
		"patch_main.py": true,
	}

	// Upstream-owned directories under web/ whose stale files should be pruned on upgrade.
	upstreamManagedWebDirs = map[string]bool{
		"i18n":          true,
		"prism":         true,
		"symbols-icons": true,
		"voices":        true,
		"workers":       true,
	}

	reHubBuildIDInURL   = regexp.MustCompile(`/antigravity-hub/([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?-[0-9]+)/`)
	reYAMLVersionLine   = regexp.MustCompile(`(?m)^\s*version:\s*['"]?([^\s'"#]+)['"]?\s*$`)
	reYAMLURLLine       = regexp.MustCompile(`(?m)^\s*(?:-\s*)?url:\s*['"]?(https?://[^\s'"#]+)['"]?\s*$`)
	reYAMLSHA512Line    = regexp.MustCompile(`(?m)^\s*sha512:\s*['"]?([A-Za-z0-9+/=]+)['"]?\s*$`)
	reYAMLSizeLine      = regexp.MustCompile(`(?m)^\s*size:\s*([0-9]+)\s*$`)
	reGoBuildTag        = regexp.MustCompile(`go1\.[0-9]+(?:-[0-9]{8}-RC[0-9]+|\.[0-9]+(?:-[A-Za-z0-9._-]+)?)`)
	rePatcherStdoutLine = regexp.MustCompile(`^\s+\[(OK|FAIL|SKIP)\]\s+([a-z0-9_]+)\s*:\s*(.*)$`)
)

// IsAllowedUpstreamURL enforces HTTPS and an exact allowlist of official Google Antigravity hosts.
func IsAllowedUpstreamURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	if u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if !allowedUpstreamHosts[host] {
		return false
	}
	if host == "storage.googleapis.com" {
		cleaned := path.Clean(u.Path)
		if !strings.HasPrefix(cleaned, "/antigravity-public/antigravity-hub/") {
			return false
		}
	}
	return true
}

// ParseBuildID splits a Google Antigravity build identifier (e.g. "2.42.0-6194469217894400")
// into its semantic core version ("2.42.0") and numeric build counter (6194469217894400).
func ParseBuildID(buildID string) (version string, buildNum uint64, ok bool) {
	buildID = strings.TrimSpace(buildID)
	idx := strings.LastIndexByte(buildID, '-')
	if idx <= 0 || idx >= len(buildID)-1 {
		return "", 0, false
	}
	ver := buildID[:idx]
	numStr := buildID[idx+1:]
	if !reSemverStrict.MatchString(ver) {
		return "", 0, false
	}
	n, err := strconv.ParseUint(numStr, 10, 64)
	if err != nil {
		return "", 0, false
	}
	return ver, n, true
}

func parseNumericTriple(v string) (major, minor, patch uint64, ok bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	ma, err1 := strconv.ParseUint(parts[0], 10, 64)
	mi, err2 := strconv.ParseUint(parts[1], 10, 64)
	pa, err3 := strconv.ParseUint(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return ma, mi, pa, true
}

func splitSemverCoreAndPre(v string) (core, pre string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		return v[:idx], v[idx+1:]
	}
	return v, ""
}

// CompareCoreVersions compares two semantic versions (returning -1, 0, or +1).
// Stable releases sort higher than pre-releases of the same major.minor.patch.
func CompareCoreVersions(a, b string) int {
	ac, ap := splitSemverCoreAndPre(a)
	bc, bp := splitSemverCoreAndPre(b)
	ama, ami, apa, aok := parseNumericTriple(ac)
	bma, bmi, bpa, bok := parseNumericTriple(bc)
	if aok && bok {
		if ama != bma {
			if ama < bma {
				return -1
			}
			return 1
		}
		if ami != bmi {
			if ami < bmi {
				return -1
			}
			return 1
		}
		if apa != bpa {
			if apa < bpa {
				return -1
			}
			return 1
		}
		switch {
		case ap == "" && bp == "":
			return 0
		case ap == "":
			return 1
		case bp == "":
			return -1
		case ap < bp:
			return -1
		case ap > bp:
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
}

// CompareBuildIDs compares two Antigravity build IDs by semantic version first,
// then by numeric build suffix.
func CompareBuildIDs(a, b string) int {
	av, an, aok := ParseBuildID(a)
	bv, bn, bok := ParseBuildID(b)
	if !aok || !bok {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	if cmp := CompareCoreVersions(av, bv); cmp != 0 {
		return cmp
	}
	if an < bn {
		return -1
	}
	if an > bn {
		return 1
	}
	return 0
}

// BuildLinuxArm64URL builds the canonical unsigned Linux ARM64 language_server download URL
// for a validated Google Antigravity build ID.
func BuildLinuxArm64URL(bucketBaseURL, buildID string) string {
	base := strings.TrimRight(strings.TrimSpace(bucketBaseURL), "/")
	if base == "" {
		base = DefaultPublicBucketBaseURL
	}
	return fmt.Sprintf("%s/%s/unsigned/language_server-linux-arm64", base, strings.TrimSpace(buildID))
}

// UpstreamRelease describes a discovered Google Antigravity Hub release candidate.
type UpstreamRelease struct {
	CoreVersion    string `json:"core_version"`
	BuildID        string `json:"build_id"`
	LinuxArm64URL  string `json:"linux_arm64_url"`
	Source         string `json:"source"`
	DesktopURL     string `json:"desktop_url,omitempty"`
	DesktopSHA512  string `json:"desktop_sha512,omitempty"`
	DesktopSize    int64  `json:"desktop_size,omitempty"`
	ContentLength  int64  `json:"content_length,omitempty"`
	LastModified   string `json:"last_modified,omitempty"`
	ETag           string `json:"etag,omitempty"`
	BinaryVerified bool   `json:"binary_verified"`
}

// ParseUpdaterManifestYAML parses Google Antigravity's electron-updater latest-*.yml manifest.
func ParseUpdaterManifestYAML(raw []byte, bucketBaseURL, source string) (UpstreamRelease, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	verMatch := reYAMLVersionLine.FindStringSubmatch(text)
	urlMatch := reYAMLURLLine.FindStringSubmatch(text)
	if len(urlMatch) < 2 {
		return UpstreamRelease{}, errors.New("updater manifest missing release file url")
	}
	desktopURL := strings.TrimSpace(urlMatch[1])
	bidMatch := reHubBuildIDInURL.FindStringSubmatch(desktopURL)
	if len(bidMatch) < 2 {
		return UpstreamRelease{}, fmt.Errorf("could not extract antigravity-hub build_id from %q", desktopURL)
	}
	buildID := bidMatch[1]
	parsedVer, _, ok := ParseBuildID(buildID)
	if !ok {
		return UpstreamRelease{}, fmt.Errorf("invalid build_id %q in manifest", buildID)
	}
	ver := parsedVer
	if len(verMatch) >= 2 && reSemverStrict.MatchString(strings.TrimSpace(verMatch[1])) {
		ver = strings.TrimSpace(verMatch[1])
		if ver != parsedVer {
			return UpstreamRelease{}, fmt.Errorf("manifest version %q mismatches build_id %q", ver, buildID)
		}
	}
	rel := UpstreamRelease{
		CoreVersion:   ver,
		BuildID:       buildID,
		LinuxArm64URL: BuildLinuxArm64URL(bucketBaseURL, buildID),
		Source:        source,
		DesktopURL:    desktopURL,
	}
	if m := reYAMLSHA512Line.FindStringSubmatch(text); len(m) >= 2 {
		rel.DesktopSHA512 = strings.TrimSpace(m[1])
	}
	if m := reYAMLSizeLine.FindStringSubmatch(text); len(m) >= 2 {
		if sz, err := strconv.ParseInt(m[1], 10, 64); err == nil && sz > 0 {
			rel.DesktopSize = sz
		}
	}
	return rel, nil
}

// ParseDownloadPageHTML extracts the highest Google Antigravity Hub build_id from antigravity.google/download.
func ParseDownloadPageHTML(raw []byte, bucketBaseURL, source string) (UpstreamRelease, error) {
	matches := reHubBuildIDInURL.FindAllSubmatch(raw, -1)
	if len(matches) == 0 {
		return UpstreamRelease{}, errors.New("download page did not contain any antigravity-hub build URLs")
	}
	bestBuildID := ""
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		cand := string(m[1])
		if _, _, ok := ParseBuildID(cand); !ok {
			continue
		}
		if bestBuildID == "" || CompareBuildIDs(cand, bestBuildID) > 0 {
			bestBuildID = cand
		}
	}
	if bestBuildID == "" {
		return UpstreamRelease{}, errors.New("no valid antigravity-hub build_id found on download page")
	}
	ver, _, _ := ParseBuildID(bestBuildID)
	return UpstreamRelease{
		CoreVersion:   ver,
		BuildID:       bestBuildID,
		LinuxArm64URL: BuildLinuxArm64URL(bucketBaseURL, bestBuildID),
		Source:        source,
	}, nil
}

// WatchOptions configures Google Antigravity upstream release discovery.
type WatchOptions struct {
	ProjectRoot          string
	AutoUpdaterBaseURL   string
	DownloadPageURL      string
	PublicBucketBaseURL  string
	HTTPClient           *http.Client
	SkipHeadCheck        bool
	AllowCustomEndpoints bool // unit-test hook for local httptest servers; always false in production CLI
}

// WatchResult compares the pinned lockfile version against Google's latest live Antigravity Hub release.
type WatchResult struct {
	OK              bool            `json:"ok"`
	CheckedAt       string          `json:"checked_at"`
	CurrentVersion  string          `json:"current_version"`
	CurrentBuildID  string          `json:"current_build_id"`
	Latest          UpstreamRelease `json:"latest"`
	UpdateAvailable bool            `json:"update_available"`
	Reason          string          `json:"reason"` // up-to-date | newer-version | newer-build | older-than-lock
	Errors          []string        `json:"errors,omitempty"`
}

func newUpstreamHTTPClient(base *http.Client, allowCustom bool, timeout time.Duration) *http.Client {
	var transport http.RoundTripper
	if base != nil {
		transport = base.Transport
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxUpstreamRedirects {
				return fmt.Errorf("stopped after %d redirects", maxUpstreamRedirects)
			}
			if !allowCustom && !IsAllowedUpstreamURL(req.URL.String()) {
				return fmt.Errorf("blocked redirect to untrusted host: %s", req.URL.Hostname())
			}
			return nil
		},
	}
}

func fetchBoundedUpstream(ctx context.Context, client *http.Client, rawURL string, maxBytes int64, allowCustom bool) ([]byte, error) {
	if !allowCustom && !IsAllowedUpstreamURL(rawURL) {
		return nil, fmt.Errorf("refusing untrusted upstream URL: %s", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Paragrav-Upstream-Watcher/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeded %d bytes", rawURL, maxBytes)
	}
	return body, nil
}

func headUpstreamBinary(ctx context.Context, client *http.Client, rawURL string, allowCustom bool) (size int64, lastModified, etag string, err error) {
	if !allowCustom && !IsAllowedUpstreamURL(rawURL) {
		return 0, "", "", fmt.Errorf("refusing untrusted binary URL: %s", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return 0, "", "", err
	}
	req.Header.Set("User-Agent", "Paragrav-Upstream-Watcher/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", "", fmt.Errorf("HTTP %d on HEAD %s", resp.StatusCode, rawURL)
	}
	return resp.ContentLength, resp.Header.Get("Last-Modified"), resp.Header.Get("ETag"), nil
}

// WatchUpstream queries Google's official Antigravity Hub auto-updater manifests
// (falling back to antigravity.google/download) and compares the result against config/upstream.lock.json.
func WatchUpstream(ctx context.Context, opts WatchOptions) (*WatchResult, error) {
	root, err := ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		return nil, err
	}
	lock, err := LoadUpstreamLock(root)
	if err != nil {
		return nil, err
	}

	updaterBase := strings.TrimRight(strings.TrimSpace(opts.AutoUpdaterBaseURL), "/")
	if updaterBase == "" {
		updaterBase = DefaultAutoUpdaterBaseURL
	}
	downloadPage := strings.TrimSpace(opts.DownloadPageURL)
	if downloadPage == "" {
		downloadPage = DefaultDownloadPageURL
	}
	bucketBase := strings.TrimRight(strings.TrimSpace(opts.PublicBucketBaseURL), "/")
	if bucketBase == "" {
		bucketBase = DefaultPublicBucketBaseURL
	}

	client := newUpstreamHTTPClient(opts.HTTPClient, opts.AllowCustomEndpoints, 25*time.Second)

	var (
		discovered UpstreamRelease
		found      bool
		errs       []string
	)

	manifestCandidates := []struct {
		name string
		url  string
	}{
		{"auto-updater:latest-x64-win.yml", updaterBase + "/latest-x64-win.yml"},
		{"auto-updater:latest-x64-linux.yml", updaterBase + "/latest-x64-linux.yml"},
	}

	for _, cand := range manifestCandidates {
		body, fErr := fetchBoundedUpstream(ctx, client, cand.url, maxUpdaterManifestBytes, opts.AllowCustomEndpoints)
		if fErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", cand.name, fErr))
			continue
		}
		rel, pErr := ParseUpdaterManifestYAML(body, bucketBase, cand.name)
		if pErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", cand.name, pErr))
			continue
		}
		discovered = rel
		found = true
		break
	}

	if !found {
		body, fErr := fetchBoundedUpstream(ctx, client, downloadPage, maxDownloadPageBytes, opts.AllowCustomEndpoints)
		if fErr != nil {
			errs = append(errs, fmt.Sprintf("download-page: %v", fErr))
		} else {
			rel, pErr := ParseDownloadPageHTML(body, bucketBase, "download-page")
			if pErr != nil {
				errs = append(errs, fmt.Sprintf("download-page: %v", pErr))
			} else {
				discovered = rel
				found = true
			}
		}
	}

	if !found {
		return nil, fmt.Errorf("failed to discover latest Google Antigravity release (%s)", strings.Join(errs, "; "))
	}

	if !opts.SkipHeadCheck {
		sz, lm, etag, hErr := headUpstreamBinary(ctx, client, discovered.LinuxArm64URL, opts.AllowCustomEndpoints)
		if hErr != nil {
			return nil, fmt.Errorf("discovered %s (%s) via %s, but linux-arm64 binary HEAD check failed: %w",
				discovered.CoreVersion, discovered.BuildID, discovered.Source, hErr)
		}
		discovered.ContentLength = sz
		discovered.LastModified = lm
		discovered.ETag = etag
		discovered.BinaryVerified = true
	}

	res := &WatchResult{
		OK:             true,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
		CurrentVersion: lock.CoreVersion,
		CurrentBuildID: lock.BuildID,
		Latest:         discovered,
		Errors:         errs,
	}

	verCmp := CompareCoreVersions(discovered.CoreVersion, lock.CoreVersion)
	bidCmp := CompareBuildIDs(discovered.BuildID, lock.BuildID)
	switch {
	case verCmp > 0:
		res.UpdateAvailable = true
		res.Reason = "newer-version"
	case verCmp == 0 && bidCmp > 0:
		res.UpdateAvailable = true
		res.Reason = "newer-build"
	case bidCmp == 0:
		res.UpdateAvailable = false
		res.Reason = "up-to-date"
	default:
		res.UpdateAvailable = false
		res.Reason = "older-than-lock"
	}

	return res, nil
}

// ReadGoBuildTag extracts the Go toolchain build tag (e.g. "go1.28-20261211-RC00")
// from an upstream language_server binary via Go's stdlib debug/buildinfo with regex fallback.
func ReadGoBuildTag(binaryPath string) (string, error) {
	if bi, err := buildinfo.ReadFile(binaryPath); err == nil && strings.TrimSpace(bi.GoVersion) != "" {
		fields := strings.Fields(bi.GoVersion)
		if len(fields) > 0 && strings.HasPrefix(fields[0], "go") {
			return fields[0], nil
		}
	}

	// Fallback chunked scan for synthetic/non-standard binaries.
	f, err := os.Open(binaryPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	const chunkSize = 1024 * 1024
	const overlap = 64
	buf := make([]byte, chunkSize+overlap)
	carry := 0
	for {
		n, rErr := f.Read(buf[carry:])
		total := carry + n
		if total > 0 {
			if m := reGoBuildTag.Find(buf[:total]); len(m) > 0 {
				return string(m), nil
			}
			if total > overlap {
				copy(buf[:overlap], buf[total-overlap:total])
				carry = overlap
			} else {
				carry = total
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return "", rErr
		}
	}
	return "", fmt.Errorf("could not detect Go build tag in %s", binaryPath)
}

// ExtractedWebSummary summarizes the embedded web bundle extracted from an upstream language_server binary.
type ExtractedWebSummary struct {
	ZipOffset  int64    `json:"zip_offset"`
	ZipSize    int64    `json:"zip_size"`
	FileCount  int      `json:"file_count"`
	TotalBytes int64    `json:"total_bytes"`
	MainJSPath string   `json:"main_js_path"`
	TopLevel   []string `json:"top_level"`
}

func locateEmbeddedWebZip(f *os.File, fileSize int64) (zipStart, zipSize int64, err error) {
	eocdSig := []byte{'P', 'K', 0x05, 0x06}
	localSig := []byte{'P', 'K', 0x03, 0x04}

	const chunkSize = 1024 * 1024
	const eocdMinLen = 22
	buf := make([]byte, chunkSize+eocdMinLen)
	var offset int64
	var eocdHdr [eocdMinLen]byte
	var head4 [4]byte

	for offset < fileSize {
		toRead := int64(len(buf))
		if offset+toRead > fileSize {
			toRead = fileSize - offset
		}
		n, rErr := f.ReadAt(buf[:toRead], offset)
		if n < 4 && rErr != nil {
			break
		}
		window := buf[:n]
		searchFrom := 0
		for {
			idx := bytes.Index(window[searchFrom:], eocdSig)
			if idx < 0 {
				break
			}
			absEOCD := offset + int64(searchFrom+idx)
			searchFrom += idx + 4
			if absEOCD+eocdMinLen > fileSize {
				continue
			}
			if _, err := f.ReadAt(eocdHdr[:], absEOCD); err != nil {
				continue
			}
			cdSize := int64(uint32(eocdHdr[12]) | uint32(eocdHdr[13])<<8 | uint32(eocdHdr[14])<<16 | uint32(eocdHdr[15])<<24)
			cdOff := int64(uint32(eocdHdr[16]) | uint32(eocdHdr[17])<<8 | uint32(eocdHdr[18])<<16 | uint32(eocdHdr[19])<<24)
			commentLen := int64(uint16(eocdHdr[20]) | uint16(eocdHdr[21])<<8)

			candStart := absEOCD - cdSize - cdOff
			candSize := cdSize + cdOff + eocdMinLen + commentLen
			if candStart < 0 || candSize <= eocdMinLen || candStart+candSize > fileSize {
				continue
			}
			if _, err := f.ReadAt(head4[:], candStart); err != nil || !bytes.Equal(head4[:], localSig) {
				continue
			}
			zr, zErr := zip.NewReader(io.NewSectionReader(f, candStart, candSize), candSize)
			if zErr != nil {
				continue
			}
			hasMainJS := false
			hasTailwind := false
			for _, zf := range zr.File {
				name := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(zf.Name, "\\", "/")), "/")
				if name == "main.js" {
					hasMainJS = true
				} else if name == "compiled_tailwind.css" {
					hasTailwind = true
				}
				if hasMainJS && hasTailwind {
					return candStart, candSize, nil
				}
			}
		}
		if offset+int64(n) >= fileSize {
			break
		}
		offset += int64(n) - eocdMinLen
	}
	return 0, 0, errors.New("no embedded Antigravity web ZIP containing main.js and compiled_tailwind.css found in binary")
}

// ExtractEmbeddedWebZip streams the embedded web ZIP directly out of an upstream language_server binary
// into destDir without loading the full binary into memory, enforcing zip-slip and size limits.
func ExtractEmbeddedWebZip(binaryPath, destDir string) (*ExtractedWebSummary, error) {
	f, err := os.Open(binaryPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	zipStart, zipSize, err := locateEmbeddedWebZip(f, st.Size())
	if err != nil {
		return nil, err
	}

	zr, err := zip.NewReader(io.NewSectionReader(f, zipStart, zipSize), zipSize)
	if err != nil {
		return nil, fmt.Errorf("open embedded web zip: %w", err)
	}
	if len(zr.File) > maxEmbeddedZipEntries {
		return nil, fmt.Errorf("embedded web zip has too many entries (%d > %d)", len(zr.File), maxEmbeddedZipEntries)
	}

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return nil, err
	}

	topSet := map[string]bool{}
	var (
		fileCount  int
		totalBytes int64
	)

	for _, zf := range zr.File {
		rawName := zf.Name
		if strings.Contains(rawName, "\\") || strings.HasPrefix(rawName, "/") || strings.Contains(rawName, "\x00") {
			return nil, fmt.Errorf("unsafe embedded zip entry path: %q", rawName)
		}
		cleanRel := path.Clean(rawName)
		if cleanRel == "." || cleanRel == "" {
			continue
		}
		if cleanRel == ".." || strings.HasPrefix(cleanRel, "../") {
			return nil, fmt.Errorf("zip-slip path rejected: %q", rawName)
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink entry rejected in embedded web zip: %q", rawName)
		}

		dstPath := filepath.Join(absDest, filepath.FromSlash(cleanRel))
		if dstPath != absDest && !strings.HasPrefix(dstPath, absDest+string(os.PathSeparator)) {
			return nil, fmt.Errorf("destination escape rejected for %q", rawName)
		}

		topKey := cleanRel
		if slash := strings.IndexByte(cleanRel, '/'); slash >= 0 {
			topKey = cleanRel[:slash+1]
		}
		topSet[topKey] = true

		if zf.FileInfo().IsDir() || strings.HasSuffix(rawName, "/") {
			if err := os.MkdirAll(dstPath, 0o755); err != nil {
				return nil, err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return nil, err
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("open zip entry %s: %w", cleanRel, err)
		}
		remaining := maxEmbeddedZipBytes - totalBytes
		if remaining < 0 {
			_ = rc.Close()
			return nil, fmt.Errorf("embedded web zip exceeded max extracted limit (%d bytes)", maxEmbeddedZipBytes)
		}

		outF, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return nil, err
		}
		n, cpErr := io.Copy(outF, io.LimitReader(rc, remaining+1))
		closeErr := outF.Close()
		_ = rc.Close()
		if cpErr != nil {
			return nil, fmt.Errorf("extract %s: %w", cleanRel, cpErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		totalBytes += n
		if totalBytes > maxEmbeddedZipBytes {
			return nil, fmt.Errorf("embedded web zip exceeded max extracted limit (%d bytes)", maxEmbeddedZipBytes)
		}
		fileCount++
	}

	topLevel := make([]string, 0, len(topSet))
	for k := range topSet {
		topLevel = append(topLevel, k)
	}
	sort.Strings(topLevel)

	mainJSPath := filepath.Join(absDest, "main.js")
	if _, err := os.Stat(mainJSPath); err != nil {
		return nil, fmt.Errorf("extracted web bundle missing main.js: %w", err)
	}

	return &ExtractedWebSummary{
		ZipOffset:  zipStart,
		ZipSize:    zipSize,
		FileCount:  fileCount,
		TotalBytes: totalBytes,
		MainJSPath: mainJSPath,
		TopLevel:   topLevel,
	}, nil
}

// BrandI18nJSON deterministically applies Paragrav branding ("Google Antigravity" / "Antigravity" -> "Paragrav")
// across message values of a Chrome-i18n-format locale JSON file while preserving placeholders and keys.
func BrandI18nJSON(raw []byte) ([]byte, error) {
	var catalog map[string]map[string]any
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, fmt.Errorf("parse i18n json: %w", err)
	}
	for _, entry := range catalog {
		if msg, ok := entry["message"].(string); ok {
			branded := strings.ReplaceAll(msg, "Google Antigravity", "Paragrav")
			branded = strings.ReplaceAll(branded, "Antigravity", "Paragrav")
			entry["message"] = branded
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(catalog); err != nil {
		return nil, err
	}
	out := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return out, nil
}

// WebSyncSummary summarizes upstream web asset updates applied into web/.
type WebSyncSummary struct {
	UpdatedFiles     int      `json:"updated_files"`
	BrandedI18nFiles int      `json:"branded_i18n_files"`
	RemovedFiles     []string `json:"removed_files,omitempty"`
	PreservedEntries []string `json:"preserved_entries"`
}

// SyncUpstreamWebAssets copies proprietary upstream assets from extractedDir into webDir,
// strictly preserving Paragrav-owned files (index.html, jetbox.css, dark.png, light.png, src/, etc.),
// applying deterministic Paragrav branding to i18n/*.json, and pruning stale files inside upstream-managed dirs.
func SyncUpstreamWebAssets(extractedDir, webDir string) (*WebSyncSummary, error) {
	entries, err := os.ReadDir(extractedDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		return nil, err
	}

	summary := &WebSyncSummary{}
	preservedSet := map[string]bool{}
	upstreamPresent := map[string]bool{}

	for _, entry := range entries {
		name := entry.Name()
		if paragravOwnedWebTopLevel[name] {
			preservedSet[name] = true
			continue
		}
		srcPath := filepath.Join(extractedDir, name)
		dstPath := filepath.Join(webDir, name)
		if entry.IsDir() {
			err = filepath.Walk(srcPath, func(p string, info os.FileInfo, wErr error) error {
				if wErr != nil {
					return wErr
				}
				relFromExtracted, rErr := filepath.Rel(extractedDir, p)
				if rErr != nil {
					return rErr
				}
				relSlash := filepath.ToSlash(relFromExtracted)
				target := filepath.Join(webDir, relFromExtracted)
				if info.IsDir() {
					return os.MkdirAll(target, 0o755)
				}
				upstreamPresent[relSlash] = true

				data, readErr := os.ReadFile(p)
				if readErr != nil {
					return readErr
				}
				if strings.HasPrefix(relSlash, "i18n/") && strings.HasSuffix(relSlash, ".json") {
					branded, bErr := BrandI18nJSON(data)
					if bErr != nil {
						return fmt.Errorf("brand %s: %w", relSlash, bErr)
					}
					data = branded
					summary.BrandedI18nFiles++
				}
				if existing, exErr := os.ReadFile(target); exErr == nil && bytes.Equal(existing, data) {
					return nil
				}
				if wErr := writeFileAtomic(target, data, 0o644); wErr != nil {
					return wErr
				}
				summary.UpdatedFiles++
				return nil
			})
			if err != nil {
				return nil, err
			}
		} else {
			data, readErr := os.ReadFile(srcPath)
			if readErr != nil {
				return nil, readErr
			}
			if existing, exErr := os.ReadFile(dstPath); exErr == nil && bytes.Equal(existing, data) {
				continue
			}
			if wErr := writeFileAtomic(dstPath, data, 0o644); wErr != nil {
				return nil, wErr
			}
			summary.UpdatedFiles++
		}
	}

	// Prune stale upstream files inside upstream-managed subdirectories (e.g. dropped locales).
	for dirName := range upstreamManagedWebDirs {
		managedAbs := filepath.Join(webDir, dirName)
		if info, stErr := os.Stat(managedAbs); stErr != nil || !info.IsDir() {
			continue
		}
		// Only prune if extractedDir actually shipped this directory.
		if srcInfo, stErr := os.Stat(filepath.Join(extractedDir, dirName)); stErr != nil || !srcInfo.IsDir() {
			continue
		}
		var stale []string
		_ = filepath.Walk(managedAbs, func(p string, info os.FileInfo, wErr error) error {
			if wErr != nil || info.IsDir() {
				return nil
			}
			rel, rErr := filepath.Rel(webDir, p)
			if rErr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if !upstreamPresent[relSlash] {
				stale = append(stale, relSlash)
			}
			return nil
		})
		sort.Strings(stale)
		for _, relSlash := range stale {
			if rmErr := os.Remove(filepath.Join(webDir, filepath.FromSlash(relSlash))); rmErr == nil {
				summary.RemovedFiles = append(summary.RemovedFiles, relSlash)
			}
		}
	}

	for k := range preservedSet {
		summary.PreservedEntries = append(summary.PreservedEntries, k)
	}
	sort.Strings(summary.PreservedEntries)

	return summary, nil
}

// PackagePristineTarGz creates a deterministic tar.gz archive containing `language_server` (mode 0755,
// zero mtime/uid/gid) atomically at outTarGzPath, returning its lowercase SHA-256 hex digest and size.
func PackagePristineTarGz(binaryPath, outTarGzPath string) (sha256Hex string, archiveSize int64, err error) {
	inF, err := os.Open(binaryPath)
	if err != nil {
		return "", 0, err
	}
	defer inF.Close()

	st, err := inF.Stat()
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(outTarGzPath), 0o755); err != nil {
		return "", 0, err
	}

	tmpF, err := os.CreateTemp(filepath.Dir(outTarGzPath), ".ls-targz-*.tmp")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmpF.Name()
	success := false
	defer func() {
		if !success {
			_ = tmpF.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	var counter countingWriter
	mw := io.MultiWriter(tmpF, hasher, &counter)

	gzw, err := gzip.NewWriterLevel(mw, gzip.DefaultCompression)
	if err != nil {
		return "", 0, err
	}
	gzw.Header.ModTime = time.Time{}
	gzw.Header.OS = 255

	tw := tar.NewWriter(gzw)
	hdr := &tar.Header{
		Name:     "language_server",
		Mode:     0o755,
		Size:     st.Size(),
		ModTime:  time.Unix(0, 0).UTC(),
		Typeflag: tar.TypeReg,
		Format:   tar.FormatUSTAR,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return "", 0, err
	}
	if _, err := io.CopyBuffer(tw, inF, make([]byte, 1024*1024)); err != nil {
		return "", 0, err
	}
	if err := tw.Close(); err != nil {
		return "", 0, err
	}
	if err := gzw.Close(); err != nil {
		return "", 0, err
	}
	if err := tmpF.Sync(); err != nil {
		return "", 0, err
	}
	if err := tmpF.Close(); err != nil {
		return "", 0, err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmpPath, outTarGzPath); err != nil {
		return "", 0, err
	}
	success = true
	return hex.EncodeToString(hasher.Sum(nil)), counter.n, nil
}

type countingWriter struct {
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// BinaryPatchGroupResult captures one agy-patcher module's verification/patch outcome.
type BinaryPatchGroupResult struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	OK     bool   `json:"ok"`
}

// BinaryPatchEvalResult summarizes one agy-patcher evaluation pass (full or --skip-gates).
type BinaryPatchEvalResult struct {
	Mode         string                   `json:"mode"` // full | nobypass
	OK           bool                     `json:"ok"`
	SHA256Final  string                   `json:"sha256_final,omitempty"`
	Groups       []BinaryPatchGroupResult `json:"groups"`
	FailedGroups []string                 `json:"failed_groups,omitempty"`
	Error        string                   `json:"error,omitempty"`
}

type patcherManifestJSON struct {
	OK   bool `json:"ok"`
	Core struct {
		SHA256Initial string `json:"sha256_initial"`
		SHA256Final   string `json:"sha256_final"`
	} `json:"core"`
	Groups []map[string]any `json:"groups"`
}

func isSuccessfulPatchGroupStatus(status string, skipGates, dryRunDiag bool) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	switch s {
	case "patched", "already_patched", "ok":
		return true
	case "dry_run":
		return dryRunDiag
	case "skipped_no_bypass":
		return skipGates
	}
	return false
}

func parsePatcherManifest(path string, skipGates, dryRunDiag bool) (shaFinal string, groups []BinaryPatchGroupResult, failed []string, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, nil, err
	}
	var m patcherManifestJSON
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", nil, nil, err
	}
	for _, g := range m.Groups {
		name, _ := g["name"].(string)
		status, _ := g["status"].(string)
		if name == "" {
			continue
		}
		ok := isSuccessfulPatchGroupStatus(status, skipGates, dryRunDiag)
		groups = append(groups, BinaryPatchGroupResult{Name: name, Status: status, OK: ok})
		if !ok {
			failed = append(failed, fmt.Sprintf("%s (%s)", name, status))
		}
	}
	return strings.ToLower(strings.TrimSpace(m.Core.SHA256Final)), groups, failed, nil
}

func parsePatcherStdout(out string) (groups []BinaryPatchGroupResult, failed []string) {
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		m := rePatcherStdoutLine.FindStringSubmatch(line)
		if len(m) != 4 {
			continue
		}
		tag, name, status := m[1], m[2], strings.TrimSpace(m[3])
		ok := tag == "OK" || tag == "SKIP"
		groups = append(groups, BinaryPatchGroupResult{Name: name, Status: status, OK: ok})
		if !ok {
			failed = append(failed, fmt.Sprintf("%s (%s)", name, status))
		}
	}
	return groups, failed
}

func runPatcherEvalPass(ctx context.Context, patcherBin, binaryPath, workDir string, skipGates bool) BinaryPatchEvalResult {
	modeName := "full"
	if skipGates {
		modeName = "nobypass"
	}
	res := BinaryPatchEvalResult{Mode: modeName}

	// Copy pristine binary into an isolated scratch file so agy-patcher computes the real
	// patched bytes and final SHA-256 without mutating the caller's pristine binary.
	stagedCopy := filepath.Join(workDir, fmt.Sprintf("language_server.stage.%s", modeName))
	_ = os.Remove(stagedCopy)
	if _, cpErr := copyFileWithMode(binaryPath, stagedCopy, 0o755); cpErr != nil {
		res.OK = false
		res.Error = fmt.Sprintf("stage binary copy for %s pass: %v", modeName, cpErr)
		return res
	}
	defer os.Remove(stagedCopy)

	manifestPath := filepath.Join(workDir, fmt.Sprintf("patcher-%s-manifest.json", modeName))
	_ = os.Remove(manifestPath)
	defer os.Remove(manifestPath)

	args := []string{stagedCopy, "--manifest", manifestPath}
	if skipGates {
		args = append(args, "--skip-gates")
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, patcherBin, args...)
	outBytes, runErr := cmd.CombinedOutput()
	outStr := string(outBytes)

	if runErr == nil {
		shaFinal, groups, failed, mErr := parsePatcherManifest(manifestPath, skipGates, false)
		if mErr != nil {
			res.OK = false
			res.Error = fmt.Sprintf("parse patcher manifest: %v", mErr)
			return res
		}
		if !reHex64Lower.MatchString(shaFinal) {
			res.OK = false
			res.Error = fmt.Sprintf("patcher manifest returned invalid sha256_final %q", shaFinal)
			return res
		}
		res.SHA256Final = shaFinal
		res.Groups = groups
		res.FailedGroups = failed
		res.OK = len(failed) == 0
		return res
	}

	// Strict run failed: record failure details and run a secondary non-fail-fast --dry-run --allow-missing
	// diagnostic pass (for full mode) so maintainers see every broken binary patch at once.
	res.OK = false
	res.Error = strings.TrimSpace(outStr)
	if res.Error == "" {
		res.Error = runErr.Error()
	}
	res.Groups, res.FailedGroups = parsePatcherStdout(outStr)

	if !skipGates {
		diagManifest := filepath.Join(workDir, "patcher-diag-allow-missing.json")
		_ = os.Remove(diagManifest)
		defer os.Remove(diagManifest)
		diagCtx, diagCancel := context.WithTimeout(ctx, 3*time.Minute)
		defer diagCancel()
		diagCmd := exec.CommandContext(diagCtx, patcherBin, binaryPath, "--dry-run", "--allow-missing", "--manifest", diagManifest)
		if diagErr := diagCmd.Run(); diagErr == nil {
			if _, diagGroups, diagFailed, pErr := parsePatcherManifest(diagManifest, false, true); pErr == nil && len(diagGroups) > 0 {
				res.Groups = diagGroups
				if len(diagFailed) > 0 {
					res.FailedGroups = diagFailed
				}
			}
		}
	}
	return res
}

func downloadUpstreamBinary(ctx context.Context, client *http.Client, rawURL, destPath string, allowCustom bool) (sha256Hex string, size int64, err error) {
	if !allowCustom && !IsAllowedUpstreamURL(rawURL) {
		return "", 0, fmt.Errorf("refusing untrusted binary download URL: %s", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Paragrav-Upstream-Watcher/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, rawURL)
	}
	if resp.ContentLength > maxUpstreamBinaryBytes {
		return "", 0, fmt.Errorf("binary Content-Length %d exceeds limit %d", resp.ContentLength, maxUpstreamBinaryBytes)
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", 0, err
	}
	tmpF, err := os.CreateTemp(filepath.Dir(destPath), ".ls-download-*.tmp")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmpF.Name()
	success := false
	defer func() {
		if !success {
			_ = tmpF.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	mw := io.MultiWriter(tmpF, hasher)
	n, cpErr := io.CopyBuffer(mw, io.LimitReader(resp.Body, maxUpstreamBinaryBytes+1), make([]byte, 1024*1024))
	if cpErr != nil {
		return "", 0, fmt.Errorf("stream download %s: %w", rawURL, cpErr)
	}
	if n > maxUpstreamBinaryBytes {
		return "", 0, fmt.Errorf("downloaded binary exceeded %d bytes", maxUpstreamBinaryBytes)
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		return "", 0, fmt.Errorf("truncated download: got %d bytes, expected %d", n, resp.ContentLength)
	}
	if err := tmpF.Sync(); err != nil {
		return "", 0, err
	}
	if err := tmpF.Close(); err != nil {
		return "", 0, err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return "", 0, err
	}
	success = true
	return hex.EncodeToString(hasher.Sum(nil)), n, nil
}

// EvaluateOptions configures end-to-end compatibility evaluation (and optional apply) of an upstream Antigravity release.
type EvaluateOptions struct {
	ProjectRoot          string
	BuildID              string // optional; discovered via WatchUpstream if empty
	BinaryURL            string // optional; derived from BuildID if empty
	BinaryPath           string // optional local pristine binary path (skips network download)
	PatcherBin           string // optional explicit agy-patcher binary
	WorkDir              string // optional scratch directory (temp dir created and removed if empty)
	Apply                bool   // fail-closed: applies lockfile, synced metadata, web assets & pristine tar.gz ONLY when OK
	BumpAppPatch         bool   // optional: when Apply succeeds, also bump APP_VERSION_NAME patch + APP_VERSION_CODE
	AutoUpdaterBaseURL   string
	DownloadPageURL      string
	PublicBucketBaseURL  string
	HTTPClient           *http.Client
	AllowCustomEndpoints bool
}

// EvaluateReport is the complete machine-readable verdict of evaluating a Google Antigravity upstream candidate.
type EvaluateReport struct {
	OK               bool                     `json:"ok"`
	EvaluatedAt      string                   `json:"evaluated_at"`
	CurrentVersion   string                   `json:"current_version"`
	CurrentBuildID   string                   `json:"current_build_id"`
	CandidateVersion string                   `json:"candidate_version"`
	CandidateBuildID string                   `json:"candidate_build_id"`
	CandidateURL     string                   `json:"candidate_url"`
	BuildTag         string                   `json:"build_tag,omitempty"`
	PristineSize     int64                    `json:"pristine_size"`
	PristineSHA256   string                   `json:"pristine_sha256"`
	ArchiveSHA256    string                   `json:"archive_sha256,omitempty"`
	BinaryFull       BinaryPatchEvalResult    `json:"binary_full"`
	BinaryNoBypass   BinaryPatchEvalResult    `json:"binary_nobypass"`
	WebExtract       *ExtractedWebSummary     `json:"web_extract,omitempty"`
	WebDiagnose      *webpatch.DiagnoseReport `json:"web_diagnose,omitempty"`
	CandidateLock    *UpstreamLock            `json:"candidate_lock,omitempty"`
	Applied          bool                     `json:"applied"`
	SyncedFiles      []string                 `json:"synced_files,omitempty"`
	WebSync          *WebSyncSummary          `json:"web_sync,omitempty"`
	AppBump          *AppVersionBumpResult    `json:"app_bump,omitempty"`
	Errors           []string                 `json:"errors,omitempty"`
}

// EvaluateUpstream downloads (or reads locally) a Google Antigravity Linux ARM64 language_server,
// runs both agy-patcher passes (11 binary patches), extracts the embedded web bundle, runs all 35
// web/main.js patches + idempotency checks, and optionally applies the verified upgrade atomically.
func EvaluateUpstream(ctx context.Context, opts EvaluateOptions) (*EvaluateReport, error) {
	root, err := ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		return nil, err
	}
	curLock, err := LoadUpstreamLock(root)
	if err != nil {
		return nil, err
	}

	patcherBin, err := findRustTool(root, opts.PatcherBin, "AGY_PATCHER_BIN", "agy-patcher")
	if err != nil {
		return nil, err
	}

	workDir := strings.TrimSpace(opts.WorkDir)
	cleanWorkDir := false
	if workDir == "" {
		tmp, tErr := os.MkdirTemp("", "paragrav-upstream-eval-*")
		if tErr != nil {
			return nil, tErr
		}
		workDir = tmp
		cleanWorkDir = true
	} else if mkErr := os.MkdirAll(workDir, 0o755); mkErr != nil {
		return nil, mkErr
	}
	if cleanWorkDir {
		defer os.RemoveAll(workDir)
	}

	bucketBase := strings.TrimRight(strings.TrimSpace(opts.PublicBucketBaseURL), "/")
	if bucketBase == "" {
		bucketBase = DefaultPublicBucketBaseURL
	}

	buildID := strings.TrimSpace(opts.BuildID)
	binaryURL := strings.TrimSpace(opts.BinaryURL)

	if buildID == "" {
		if opts.BinaryPath != "" {
			buildID = curLock.BuildID
		} else {
			wRes, wErr := WatchUpstream(ctx, WatchOptions{
				ProjectRoot:          root,
				AutoUpdaterBaseURL:   opts.AutoUpdaterBaseURL,
				DownloadPageURL:      opts.DownloadPageURL,
				PublicBucketBaseURL:  bucketBase,
				HTTPClient:           opts.HTTPClient,
				SkipHeadCheck:        true,
				AllowCustomEndpoints: opts.AllowCustomEndpoints,
			})
			if wErr != nil {
				return nil, wErr
			}
			buildID = wRes.Latest.BuildID
			if binaryURL == "" {
				binaryURL = wRes.Latest.LinuxArm64URL
			}
		}
	}

	candVer, _, ok := ParseBuildID(buildID)
	if !ok {
		return nil, fmt.Errorf("invalid candidate build_id %q (expected <semver>-<digits>)", buildID)
	}
	if binaryURL == "" {
		binaryURL = BuildLinuxArm64URL(bucketBase, buildID)
	}

	rep := &EvaluateReport{
		EvaluatedAt:      time.Now().UTC().Format(time.RFC3339),
		CurrentVersion:   curLock.CoreVersion,
		CurrentBuildID:   curLock.BuildID,
		CandidateVersion: candVer,
		CandidateBuildID: buildID,
		CandidateURL:     binaryURL,
	}

	// 1. Obtain pristine language_server binary (local or streamed HTTPS download).
	var (
		binPath     string
		pristineSHA string
		pristineSz  int64
	)
	if opts.BinaryPath != "" {
		binPath = opts.BinaryPath
		st, stErr := os.Stat(binPath)
		if stErr != nil {
			return nil, fmt.Errorf("stat local binary %s: %w", binPath, stErr)
		}
		pristineSz = st.Size()
		pristineSHA, err = SHA256File(binPath)
		if err != nil {
			return nil, fmt.Errorf("sha256 local binary %s: %w", binPath, err)
		}
	} else {
		client := newUpstreamHTTPClient(opts.HTTPClient, opts.AllowCustomEndpoints, 10*time.Minute)
		binPath = filepath.Join(workDir, "language_server")
		pristineSHA, pristineSz, err = downloadUpstreamBinary(ctx, client, binaryURL, binPath, opts.AllowCustomEndpoints)
		if err != nil {
			return nil, err
		}
	}
	rep.PristineSize = pristineSz
	rep.PristineSHA256 = pristineSHA

	// 2. Read Go build tag (CORE_BUILD_TAG).
	if tag, tagErr := ReadGoBuildTag(binPath); tagErr != nil {
		rep.Errors = append(rep.Errors, "build_tag: "+tagErr.Error())
		rep.BuildTag = curLock.BuildTag
	} else {
		rep.BuildTag = tag
	}

	// 3. Run both agy-patcher passes (read-only --dry-run --manifest).
	rep.BinaryFull = runPatcherEvalPass(ctx, patcherBin, binPath, workDir, false)
	rep.BinaryNoBypass = runPatcherEvalPass(ctx, patcherBin, binPath, workDir, true)
	if !rep.BinaryFull.OK {
		rep.Errors = append(rep.Errors, "binary_full patches failed: "+strings.Join(rep.BinaryFull.FailedGroups, ", "))
	}
	if !rep.BinaryNoBypass.OK {
		rep.Errors = append(rep.Errors, "binary_nobypass patches failed: "+strings.Join(rep.BinaryNoBypass.FailedGroups, ", "))
	}

	// 4. Extract embedded web ZIP directly from language_server and diagnose all 35 web/main.js patches.
	webExtractDir := filepath.Join(workDir, "extracted-web")
	webSummary, extErr := ExtractEmbeddedWebZip(binPath, webExtractDir)
	if extErr != nil {
		rep.Errors = append(rep.Errors, "web_extract: "+extErr.Error())
	} else {
		rep.WebExtract = webSummary
		wDiag, dErr := webpatch.DiagnoseMainFile(webSummary.MainJSPath)
		if dErr != nil {
			rep.Errors = append(rep.Errors, "web_diagnose: "+dErr.Error())
		} else {
			rep.WebDiagnose = &wDiag
			if !wDiag.OK {
				rep.Errors = append(rep.Errors, fmt.Sprintf("web_diagnose failed (%d failed checks, %d panics, idempotent=%v)",
					len(wDiag.FailedChecks), wDiag.PanickedPatches, wDiag.Idempotent))
			}
		}
	}

	// 5. Build deterministic pristine language_server.tar.gz to compute archive_sha256.
	tarGzTmp := filepath.Join(workDir, "language_server.tar.gz")
	archSHA, _, tarErr := PackagePristineTarGz(binPath, tarGzTmp)
	if tarErr != nil {
		rep.Errors = append(rep.Errors, "package_tar_gz: "+tarErr.Error())
	} else {
		rep.ArchiveSHA256 = archSHA
	}

	rep.OK = len(rep.Errors) == 0 &&
		rep.BinaryFull.OK &&
		rep.BinaryNoBypass.OK &&
		rep.WebDiagnose != nil &&
		rep.WebDiagnose.OK &&
		reHex64Lower.MatchString(rep.ArchiveSHA256)

	if rep.OK {
		candLock := &UpstreamLock{
			SchemaVersion: 1,
			CoreVersion:   candVer,
			BuildID:       buildID,
			BuildTag:      rep.BuildTag,
			LinuxArm64: UpstreamLinuxArm64Spec{
				URL:                   binaryURL,
				ArchiveFilename:       "language_server.tar.gz",
				ArchiveSHA256:         rep.ArchiveSHA256,
				BinaryFilename:        "language_server",
				PristineSHA256:        rep.PristineSHA256,
				PristineSize:          rep.PristineSize,
				PatchedFullSHA256:     rep.BinaryFull.SHA256Final,
				PatchedNoBypassSHA256: rep.BinaryNoBypass.SHA256Final,
			},
			WindowsX64: UpstreamWindowsX64Spec{
				CoreVersion: candVer,
			},
		}
		if vErr := candLock.Validate(); vErr != nil {
			rep.OK = false
			rep.Errors = append(rep.Errors, "candidate_lock invalid: "+vErr.Error())
		} else {
			rep.CandidateLock = candLock
		}
	}

	// 6. Fail-closed apply: ONLY mutate repository files if EVERY binary & web patch passed.
	if opts.Apply {
		if !rep.OK || rep.CandidateLock == nil {
			return rep, fmt.Errorf("refusing to apply incompatible upstream %s (%s): %s",
				candVer, buildID, strings.Join(rep.Errors, "; "))
		}
		webSync, sErr := SyncUpstreamWebAssets(webExtractDir, filepath.Join(root, "web"))
		if sErr != nil {
			return rep, fmt.Errorf("sync upstream web assets: %w", sErr)
		}
		rep.WebSync = webSync

		if err := SaveUpstreamLock(root, rep.CandidateLock); err != nil {
			return rep, fmt.Errorf("save %s: %w", UpstreamLockPathRel, err)
		}
		updated, err := SyncUpstreamMetadata(root, rep.CandidateLock)
		if err != nil {
			return rep, fmt.Errorf("sync upstream metadata: %w", err)
		}
		rep.SyncedFiles = append([]string{UpstreamLockPathRel}, updated...)

		// Stage gitignored pristine archive locally for immediate follow-up tests/builds.
		pristineDst := filepath.Join(root, "modules", "core", "pristine", "language_server.tar.gz")
		if err := os.MkdirAll(filepath.Dir(pristineDst), 0o755); err != nil {
			return rep, err
		}
		if _, err := copyFileWithMode(tarGzTmp, pristineDst, 0o644); err != nil {
			return rep, fmt.Errorf("stage %s: %w", pristineDst, err)
		}

		if opts.BumpAppPatch {
			bump, bErr := BumpAppPatchVersion(root)
			if bErr != nil {
				return rep, fmt.Errorf("bump app patch version: %w", bErr)
			}
			rep.AppBump = bump
		}

		rep.Applied = true
	}

	return rep, nil
}

// FormatEvaluateMarkdown renders a clean GitHub-Flavored Markdown compatibility report
// suitable for Pull Requests, diagnostic Issues, and GitHub Actions job summaries.
func FormatEvaluateMarkdown(rep *EvaluateReport) string {
	var sb strings.Builder

	statusBadge := "COMPATIBLE (Ready for Verification)"
	if !rep.OK {
		statusBadge = "INCOMPATIBLE (Patch Adaptation Required)"
	}

	sb.WriteString(fmt.Sprintf("## Upstream Antigravity Evaluation: `v%s`\n\n", rep.CandidateVersion))
	sb.WriteString(fmt.Sprintf("**Verdict:** %s\n\n", statusBadge))

	sb.WriteString("| Field | Value |\n| :--- | :--- |\n")
	sb.WriteString(fmt.Sprintf("| Current Pinned Core | `v%s` (`%s`) |\n", rep.CurrentVersion, rep.CurrentBuildID))
	sb.WriteString(fmt.Sprintf("| Candidate Core | `v%s` (`%s`) |\n", rep.CandidateVersion, rep.CandidateBuildID))
	if rep.BuildTag != "" {
		sb.WriteString(fmt.Sprintf("| Go Build Tag | `%s` |\n", rep.BuildTag))
	}
	sb.WriteString(fmt.Sprintf("| Linux ARM64 Binary | `%d` bytes, SHA-256 `%s` |\n", rep.PristineSize, rep.PristineSHA256))
	if rep.BinaryFull.SHA256Final != "" {
		sb.WriteString(fmt.Sprintf("| Patched Full SHA-256 | `%s` |\n", rep.BinaryFull.SHA256Final))
	}
	if rep.BinaryNoBypass.SHA256Final != "" {
		sb.WriteString(fmt.Sprintf("| Patched No-Bypass SHA-256 | `%s` |\n", rep.BinaryNoBypass.SHA256Final))
	}
	if rep.WebExtract != nil {
		sb.WriteString(fmt.Sprintf("| Embedded Web Bundle | %d files (%d bytes uncompressed) |\n", rep.WebExtract.FileCount, rep.WebExtract.TotalBytes))
	}
	if rep.AppBump != nil {
		sb.WriteString(fmt.Sprintf("| App Version Bump | `v%s` (%d) → `v%s` (%d) |\n",
			rep.AppBump.OldVersionName, rep.AppBump.OldVersionCode, rep.AppBump.NewVersionName, rep.AppBump.NewVersionCode))
	}
	sb.WriteString("\n")

	// Binary patch matrix
	sb.WriteString("### 1. Core Binary Patches (`agy-patcher`)\n\n")
	sb.WriteString(fmt.Sprintf("- **Full mode (11 modules):** `%v`\n", rep.BinaryFull.OK))
	sb.WriteString(fmt.Sprintf("- **No-bypass mode (`--skip-gates`):** `%v`\n\n", rep.BinaryNoBypass.OK))
	if len(rep.BinaryFull.Groups) > 0 {
		sb.WriteString("| Module | Status | Pass |\n| :--- | :--- | :---: |\n")
		for _, g := range rep.BinaryFull.Groups {
			mark := "PASS"
			if !g.OK {
				mark = "FAIL"
			}
			sb.WriteString(fmt.Sprintf("| `%s` | `%s` | %s |\n", g.Name, g.Status, mark))
		}
		sb.WriteString("\n")
	}
	if !rep.BinaryFull.OK && len(rep.BinaryFull.FailedGroups) > 0 {
		sb.WriteString("**Failed binary modules (full):**\n")
		for _, fg := range rep.BinaryFull.FailedGroups {
			sb.WriteString(fmt.Sprintf("- `%s`\n", fg))
		}
		sb.WriteString("\n")
	}

	// Web patch matrix
	sb.WriteString("### 2. Web UI Patches (`web/main.js`)\n\n")
	if rep.WebDiagnose == nil {
		sb.WriteString("- **Status:** `FAIL` (web bundle extraction or diagnosis did not complete)\n\n")
	} else {
		wd := rep.WebDiagnose
		sb.WriteString(fmt.Sprintf("- **Status:** `ok=%v`, `modified=%d/%d`, `panics=%d`, `failed_checks=%d`, `idempotent=%v` (`%dms`)\n\n",
			wd.OK, wd.ModifiedPatches, wd.TotalPatches, wd.PanickedPatches, len(wd.FailedChecks), wd.Idempotent, wd.TotalDurationMs))
		if len(wd.FailedChecks) > 0 {
			sb.WriteString("**Failed `VerifyPatchedContent` checks:**\n")
			for _, fc := range wd.FailedChecks {
				sb.WriteString(fmt.Sprintf("- `%s`\n", fc))
			}
			sb.WriteString("\n")
		}
		if len(wd.SecondPassModified) > 0 {
			sb.WriteString("**Non-idempotent second-pass patches:**\n")
			for _, sp := range wd.SecondPassModified {
				sb.WriteString(fmt.Sprintf("- `%s`\n", sp))
			}
			sb.WriteString("\n")
		}
	}

	if rep.WebSync != nil {
		sb.WriteString("### 3. Synced Upstream Web Assets\n\n")
		sb.WriteString(fmt.Sprintf("- Updated files: `%d` (Paragrav-branded `i18n/*.json`: `%d`)\n", rep.WebSync.UpdatedFiles, rep.WebSync.BrandedI18nFiles))
		sb.WriteString(fmt.Sprintf("- Preserved Paragrav-owned entries: `%s`\n", strings.Join(rep.WebSync.PreservedEntries, "`, `")))
		if len(rep.WebSync.RemovedFiles) > 0 {
			sb.WriteString(fmt.Sprintf("- Removed stale upstream files: `%s`\n", strings.Join(rep.WebSync.RemovedFiles, "`, `")))
		}
		sb.WriteString("\n")
	}

	if !rep.OK {
		sb.WriteString("### Local Reproduction\n\n```bash\n")
		sb.WriteString(fmt.Sprintf("(cd go && go run ./cmd/agy-build upstream evaluate --build-id %s --json)\n", rep.CandidateBuildID))
		sb.WriteString("```\n")
	}

	return sb.String()
}

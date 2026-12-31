package localai

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	strataRepoPath              = "Niko1221/Strata"
	strataMetaFile              = ".strata-meta.json"
	maxStrataChecksumBytes      = 1 * 1024 * 1024
	maxStrataArchiveEntries     = 4096
	maxStrataExtractFileBytes   = 2 * 1024 * 1024 * 1024 // 2 GiB per file
	maxStrataExtractTotalBytes  = 6 * 1024 * 1024 * 1024 // 6 GiB total archive cap
)

var (
	strataControlZipRe = regexp.MustCompile(`(?i)^strata-control-([0-9][0-9A-Za-z._-]*)-windows-x86_64\.zip$`)
	strataEngineTarRe  = regexp.MustCompile(`(?i)^strata-(q4-lite|nemochonk|hy4)-([0-9][0-9A-Za-z._-]*)-windows-x86_64-(cuda-cuda13|cuda-cuda12|hip|sycl)\.tar\.gz$`)
)

// StrataShapeMeta records one installed headless Strata model-shape engine.
type StrataShapeMeta struct {
	Shape       string `json:"shape"`
	Backend     string `json:"backend"`
	Version     string `json:"version"`
	Dir         string `json:"dir"`
	InstalledAt int64  `json:"installedAt"`
}

// StrataMeta records metadata about the managed headless Strata installation
// under `<DataDir>\bin\strata\`.
type StrataMeta struct {
	ReleaseTag     string                     `json:"releaseTag"`
	ControlVersion string                     `json:"controlVersion"`
	BinaryPath     string                     `json:"binaryPath"`
	Shapes         map[string]StrataShapeMeta `json:"shapes"`
	InstalledAt    int64                      `json:"installedAt"`
}

// StrataInstallPlan holds the resolved headless Strata release assets to fetch.
type StrataInstallPlan struct {
	ReleaseTag     string
	ControlVersion string
	EngineVersion  string
	Shape          string
	Backend        string
	ControlAsset   GitHubReleaseAsset
	EngineAsset    GitHubReleaseAsset
	ChecksumAsset  *GitHubReleaseAsset
}

// NormalizeStrataShape normalizes a model-shape identifier to canonical snake_case.
func NormalizeStrataShape(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	switch s {
	case "q4_lite", "qwen4", "qwen4_35b":
		return "q4_lite"
	case "nemochonk", "nemo", "nemo_chonk":
		return "nemochonk"
	case "hy4", "hy4_flash", "tencent_hy4":
		return "hy4"
	default:
		return DefaultStrataShape
	}
}

// StrataShapeAssetSlug returns the hyphenated release-asset slug for shape.
func StrataShapeAssetSlug(shape string) string {
	return strings.ReplaceAll(NormalizeStrataShape(shape), "_", "-")
}

// NormalizeStrataBackend maps user/UI backend names to Strata Windows asset suffixes.
func NormalizeStrataBackend(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cuda-cuda13", "cuda13", "cuda":
		return "cuda-cuda13"
	case "cuda-cuda12", "cuda12":
		return "cuda-cuda12"
	case "hip", "amd", "rocm":
		return "hip"
	case "sycl", "intel":
		return "sycl"
	default:
		return ""
	}
}

// RecommendedStrataBackend picks the preferred Windows x64 Strata GPU backend.
func RecommendedStrataBackend(gpu GPUInfo) string {
	vendor := strings.ToLower(strings.TrimSpace(gpu.Vendor))
	name := strings.ToLower(strings.TrimSpace(gpu.Name))
	switch {
	case gpu.CUDA || strings.Contains(vendor, "nvidia") || strings.Contains(name, "nvidia") || strings.Contains(name, "geforce") || strings.Contains(name, "rtx"):
		return "cuda-cuda13"
	case strings.Contains(vendor, "amd") || strings.Contains(name, "radeon") || strings.Contains(name, "amd"):
		return "hip"
	case strings.Contains(vendor, "intel") || strings.Contains(name, "arc"):
		return "sycl"
	default:
		return "cuda-cuda13"
	}
}

// ManagedStrataDir returns `<DataDir>\bin\strata`.
func ManagedStrataDir(paths *config.Paths) string {
	if paths == nil || strings.TrimSpace(paths.DataDir) == "" {
		return ""
	}
	return filepath.Join(paths.DataDir, "bin", "strata")
}

// ManagedStrataControlDir returns `<DataDir>\bin\strata\control`.
func ManagedStrataControlDir(paths *config.Paths) string {
	dir := ManagedStrataDir(paths)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "control")
}

// ManagedStrataEngineDir returns `<DataDir>\bin\strata\engines\<shape>`.
func ManagedStrataEngineDir(paths *config.Paths, shape string) string {
	dir := ManagedStrataDir(paths)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "engines", NormalizeStrataShape(shape))
}

// ReadStrataMeta reads `.strata-meta.json` under strataDir if present.
func ReadStrataMeta(strataDir string) (StrataMeta, bool) {
	if strings.TrimSpace(strataDir) == "" {
		return StrataMeta{}, false
	}
	raw, err := os.ReadFile(filepath.Join(strataDir, strataMetaFile))
	if err != nil || len(raw) == 0 {
		return StrataMeta{}, false
	}
	var meta StrataMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return StrataMeta{}, false
	}
	if meta.Shapes == nil {
		meta.Shapes = make(map[string]StrataShapeMeta)
	}
	return meta, true
}

func writeStrataMetaAtomic(strataDir string, meta StrataMeta) error {
	if err := os.MkdirAll(strataDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	metaPath := filepath.Join(strataDir, strataMetaFile)
	tmpPath := metaPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, metaPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// DetectInstalledStrataShapes returns sorted canonical shape IDs installed under
// `<DataDir>\bin\strata\engines\`.
func DetectInstalledStrataShapes(paths *config.Paths) []string {
	strataDir := ManagedStrataDir(paths)
	if strataDir == "" {
		return []string{}
	}
	seen := make(map[string]bool)
	if meta, ok := ReadStrataMeta(strataDir); ok {
		for k, info := range meta.Shapes {
			dir := strings.TrimSpace(info.Dir)
			if dir == "" {
				dir = filepath.Join(strataDir, "engines", NormalizeStrataShape(k))
			}
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				seen[NormalizeStrataShape(k)] = true
			}
		}
	}
	enginesRoot := filepath.Join(strataDir, "engines")
	if entries, err := os.ReadDir(enginesRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			norm := NormalizeStrataShape(e.Name())
			if strings.ReplaceAll(strings.ToLower(e.Name()), "-", "_") == norm {
				seen[norm] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SelectStrataAssets selects ONLY headless Windows x64 packages (`strata-control`
// zip + `strata-<shape>` engine tar.gz + `SHA256SUMS.txt`). GUI installers
// (`Strata-*-setup.exe`, `.AppImage`, `.dmg`) are strictly ignored.
func SelectStrataAssets(rel GitHubRelease, requestedShape, requestedBackend string) (StrataInstallPlan, bool) {
	shape := NormalizeStrataShape(requestedShape)
	shapeSlug := StrataShapeAssetSlug(shape)

	backendPref := NormalizeStrataBackend(requestedBackend)
	backendOrder := []string{"cuda-cuda13", "cuda-cuda12", "hip", "sycl"}
	if backendPref != "" {
		ordered := []string{backendPref}
		if backendPref == "cuda-cuda13" {
			ordered = append(ordered, "cuda-cuda12")
		} else if backendPref == "cuda-cuda12" {
			ordered = append(ordered, "cuda-cuda13")
		}
		for _, b := range backendOrder {
			dup := false
			for _, o := range ordered {
				if o == b {
					dup = true
					break
				}
			}
			if !dup {
				ordered = append(ordered, b)
			}
		}
		backendOrder = ordered
	}

	var controlAsset *GitHubReleaseAsset
	controlVer := ""
	var checksumAsset *GitHubReleaseAsset
	engineByBackend := make(map[string]struct {
		asset   GitHubReleaseAsset
		version string
	})

	for i := range rel.Assets {
		a := rel.Assets[i]
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		if strings.EqualFold(name, "SHA256SUMS.txt") {
			cp := a
			checksumAsset = &cp
			continue
		}
		if m := strataControlZipRe.FindStringSubmatch(name); len(m) == 2 {
			cp := a
			controlAsset = &cp
			controlVer = m[1]
			continue
		}
		if m := strataEngineTarRe.FindStringSubmatch(name); len(m) == 4 {
			if strings.EqualFold(m[1], shapeSlug) {
				b := strings.ToLower(m[3])
				engineByBackend[b] = struct {
					asset   GitHubReleaseAsset
					version string
				}{asset: a, version: m[2]}
			}
		}
	}

	if controlAsset == nil {
		return StrataInstallPlan{}, false
	}
	for _, b := range backendOrder {
		if eng, ok := engineByBackend[b]; ok {
			return StrataInstallPlan{
				ReleaseTag:     strings.TrimSpace(rel.TagName),
				ControlVersion: controlVer,
				EngineVersion:  eng.version,
				Shape:          shape,
				Backend:        b,
				ControlAsset:   *controlAsset,
				EngineAsset:    eng.asset,
				ChecksumAsset:  checksumAsset,
			}, true
		}
	}
	return StrataInstallPlan{}, false
}

// ParseSHA256Sums parses standard `<64-hex>  <filename>` checksum manifests.
func ParseSHA256Sums(content string) map[string]string {
	out := make(map[string]string)
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(hash) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil {
			continue
		}
		fname := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		fname = filepath.Base(strings.ReplaceAll(fname, `\`, "/"))
		if fname != "" {
			out[fname] = hash
			out[strings.ToLower(fname)] = hash
		}
	}
	return out
}

func verifyFileSHA256(path, expectedHex string) error {
	expected := strings.ToLower(strings.TrimSpace(expectedHex))
	if len(expected) != 64 {
		return fmt.Errorf("invalid expected SHA-256 hash")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("SHA-256 mismatch for %s (got %s, want %s)", filepath.Base(path), actual, expected)
	}
	return nil
}

// StrataInstaller downloads, verifies (SHA-256 fail-closed), and extracts
// ONLY headless Strata packages (`strata-control` + `strata-<shape>` engine)
// into `<DataDir>\bin\strata\`.
type StrataInstaller struct {
	GitHubAPIBase          string
	HTTPClient             *http.Client
	AllowInsecureDownloads bool // unit-test only
}

func (r *StrataInstaller) apiBase() string {
	b := strings.TrimRight(strings.TrimSpace(r.GitHubAPIBase), "/")
	if b == "" {
		return DefaultGitHubAPIBase
	}
	return b
}

func (r *StrataInstaller) delegate() *RuntimeInstaller {
	return &RuntimeInstaller{
		GitHubAPIBase:          r.apiBase(),
		HTTPClient:             r.HTTPClient,
		AllowInsecureDownloads: r.AllowInsecureDownloads,
	}
}

// ResolveInstallPlan fetches the latest Niko1221/Strata release and picks
// headless control + shape-engine assets for Windows x64.
func (r *StrataInstaller) ResolveInstallPlan(ctx context.Context, requestedShape, requestedBackend string) (StrataInstallPlan, error) {
	d := r.delegate()
	latestURL := r.apiBase() + "/repos/" + strataRepoPath + "/releases/latest"
	if body, err := d.fetchGitHubJSON(ctx, latestURL); err == nil {
		var rel GitHubRelease
		if json.Unmarshal(body, &rel) == nil && !rel.Draft {
			if plan, ok := SelectStrataAssets(rel, requestedShape, requestedBackend); ok {
				return plan, nil
			}
		}
	}

	listURL := r.apiBase() + "/repos/" + strataRepoPath + "/releases?per_page=10"
	body, err := d.fetchGitHubJSON(ctx, listURL)
	if err != nil {
		return StrataInstallPlan{}, fmt.Errorf("failed to query Strata releases: %w", err)
	}
	var releases []GitHubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return StrataInstallPlan{}, fmt.Errorf("invalid Strata releases response: %w", err)
	}
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		if plan, ok := SelectStrataAssets(rel, requestedShape, requestedBackend); ok {
			return plan, nil
		}
	}
	return StrataInstallPlan{}, fmt.Errorf("no headless Strata release found for shape=%q backend=%q", NormalizeStrataShape(requestedShape), requestedBackend)
}

func (r *StrataInstaller) fetchChecksums(ctx context.Context, rawURL string) (map[string]string, error) {
	currentURL := rawURL
	d := r.delegate()
	client := d.client()
	var resp *http.Response
	for hop := 0; hop <= maxDownloadRedirects; hop++ {
		if !r.AllowInsecureDownloads && !IsAllowedGitHubDownloadURL(currentURL) {
			return nil, fmt.Errorf("blocked disallowed checksum URL")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, currentURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if isRedirectStatus(res.StatusCode) {
			loc := strings.TrimSpace(res.Header.Get("Location"))
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1024))
			_ = res.Body.Close()
			if loc == "" || !isSafeHeaderValue(loc) {
				return nil, fmt.Errorf("redirect missing or unsafe Location header")
			}
			baseParsed, bErr := url.Parse(currentURL)
			locParsed, lErr := url.Parse(loc)
			if bErr != nil || lErr != nil {
				return nil, fmt.Errorf("invalid redirect URL")
			}
			currentURL = baseParsed.ResolveReference(locParsed).String()
			continue
		}
		resp = res
		break
	}
	if resp == nil {
		return nil, fmt.Errorf("too many redirects fetching SHA256SUMS.txt")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("SHA256SUMS.txt returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStrataChecksumBytes))
	if err != nil {
		return nil, err
	}
	sums := ParseSHA256Sums(string(body))
	if len(sums) == 0 {
		return nil, fmt.Errorf("SHA256SUMS.txt is empty or invalid")
	}
	return sums, nil
}

// Install downloads, verifies SHA-256 fail-closed, extracts `strata-control`
// and the selected `strata-<shape>` engine archive into strataDir, and writes
// `.strata-meta.json`.
func (r *StrataInstaller) Install(
	ctx context.Context,
	requestedShape string,
	requestedBackend string,
	strataDir string,
	onProgress func(RuntimeInstallProgress),
) (StrataMeta, error) {
	emit := func(p RuntimeInstallProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	if strings.TrimSpace(strataDir) == "" {
		return StrataMeta{}, fmt.Errorf("strata install directory is empty")
	}
	emit(RuntimeInstallProgress{
		Phase:   "resolving",
		Message: "Resolving headless Strata release packages...",
		Percent: 2,
	})
	plan, err := r.ResolveInstallPlan(ctx, requestedShape, requestedBackend)
	if err != nil {
		return StrataMeta{}, err
	}
	if plan.ChecksumAsset == nil {
		return StrataMeta{}, fmt.Errorf("Strata release %s is missing SHA256SUMS.txt (fail-closed)", plan.ReleaseTag)
	}
	emit(RuntimeInstallProgress{
		Phase:   "verifying",
		Message: fmt.Sprintf("Fetching SHA256SUMS.txt for Strata %s...", plan.ReleaseTag),
		Percent: 5,
	})
	sums, err := r.fetchChecksums(ctx, plan.ChecksumAsset.BrowserDownloadURL)
	if err != nil {
		return StrataMeta{}, fmt.Errorf("failed to fetch checksums: %w", err)
	}
	controlHash := sums[plan.ControlAsset.Name]
	if controlHash == "" {
		controlHash = sums[strings.ToLower(plan.ControlAsset.Name)]
	}
	engineHash := sums[plan.EngineAsset.Name]
	if engineHash == "" {
		engineHash = sums[strings.ToLower(plan.EngineAsset.Name)]
	}
	if controlHash == "" || engineHash == "" {
		return StrataMeta{}, fmt.Errorf("SHA256SUMS.txt missing entry for headless Strata asset(s)")
	}

	tmpDir, err := os.MkdirTemp("", "paragrav-strata-*")
	if err != nil {
		return StrataMeta{}, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	d := r.delegate()
	totalSize := plan.ControlAsset.Size + plan.EngineAsset.Size
	var completedBytes int64

	// 1. Download & verify strata-control zip.
	controlTmp := filepath.Join(tmpDir, "control.zip")
	makeProgress := func(label string, base int64) DownloadProgressCallback {
		return func(dl, curTotal int64, bps float64) {
			grandTotal := totalSize
			if grandTotal <= 0 {
				grandTotal = curTotal
			}
			pct := 10
			if grandTotal > 0 {
				pct = 10 + int((base+dl)*70/grandTotal)
			}
			if pct > 80 {
				pct = 80
			}
			emit(RuntimeInstallProgress{
				Phase:           "downloading",
				Message:         fmt.Sprintf("Downloading %s...", label),
				Percent:         pct,
				DownloadedBytes: base + dl,
				TotalBytes:      grandTotal,
				BytesPerSec:     bps,
			})
		}
	}

	ctrlBytes, err := d.downloadAsset(ctx, plan.ControlAsset.BrowserDownloadURL, controlTmp, makeProgress(plan.ControlAsset.Name, 0))
	if err != nil {
		return StrataMeta{}, fmt.Errorf("download %s: %w", plan.ControlAsset.Name, err)
	}
	if err := verifyFileSHA256(controlTmp, controlHash); err != nil {
		return StrataMeta{}, err
	}
	completedBytes += ctrlBytes

	// 2. Download & verify strata-<shape> engine tar.gz.
	engineTmp := filepath.Join(tmpDir, "engine.tar.gz")
	if _, err := d.downloadAsset(ctx, plan.EngineAsset.BrowserDownloadURL, engineTmp, makeProgress(plan.EngineAsset.Name, completedBytes)); err != nil {
		return StrataMeta{}, fmt.Errorf("download %s: %w", plan.EngineAsset.Name, err)
	}
	if err := verifyFileSHA256(engineTmp, engineHash); err != nil {
		return StrataMeta{}, err
	}

	// 3. Extract control archive into staging, then swap into <strataDir>/control.
	emit(RuntimeInstallProgress{
		Phase:   "extracting",
		Message: fmt.Sprintf("Extracting headless Strata control %s...", plan.ControlVersion),
		Percent: 84,
	})
	if err := os.MkdirAll(strataDir, 0o755); err != nil {
		return StrataMeta{}, err
	}
	controlStage := filepath.Join(strataDir, "control.staging")
	_ = os.RemoveAll(controlStage)
	if err := extractSafeZip(controlTmp, controlStage); err != nil {
		_ = os.RemoveAll(controlStage)
		return StrataMeta{}, fmt.Errorf("extract %s: %w", plan.ControlAsset.Name, err)
	}
	controlDir := filepath.Join(strataDir, "control")
	_ = os.RemoveAll(controlDir + ".old")
	if _, err := os.Stat(controlDir); err == nil {
		if err := os.Rename(controlDir, controlDir+".old"); err != nil {
			_ = os.RemoveAll(controlStage)
			return StrataMeta{}, fmt.Errorf("swap strata control dir: %w", err)
		}
	}
	if err := os.Rename(controlStage, controlDir); err != nil {
		_ = os.Rename(controlDir+".old", controlDir)
		_ = os.RemoveAll(controlStage)
		return StrataMeta{}, fmt.Errorf("activate strata control dir: %w", err)
	}
	_ = os.RemoveAll(controlDir + ".old")

	// 4. Extract shape engine archive into staging, then swap into <strataDir>/engines/<shape>.
	emit(RuntimeInstallProgress{
		Phase:   "extracting",
		Message: fmt.Sprintf("Extracting Strata engine %s (%s)...", plan.Shape, plan.Backend),
		Percent: 92,
	})
	enginesRoot := filepath.Join(strataDir, "engines")
	if err := os.MkdirAll(enginesRoot, 0o755); err != nil {
		return StrataMeta{}, err
	}
	engineStage := filepath.Join(enginesRoot, plan.Shape+".staging")
	_ = os.RemoveAll(engineStage)
	if err := extractSafeTarGz(engineTmp, engineStage); err != nil {
		_ = os.RemoveAll(engineStage)
		return StrataMeta{}, fmt.Errorf("extract %s: %w", plan.EngineAsset.Name, err)
	}
	engineDir := filepath.Join(enginesRoot, plan.Shape)
	_ = os.RemoveAll(engineDir + ".old")
	if _, err := os.Stat(engineDir); err == nil {
		if err := os.Rename(engineDir, engineDir+".old"); err != nil {
			_ = os.RemoveAll(engineStage)
			return StrataMeta{}, fmt.Errorf("swap strata engine dir: %w", err)
		}
	}
	if err := os.Rename(engineStage, engineDir); err != nil {
		_ = os.Rename(engineDir+".old", engineDir)
		_ = os.RemoveAll(engineStage)
		return StrataMeta{}, fmt.Errorf("activate strata engine dir: %w", err)
	}
	_ = os.RemoveAll(engineDir + ".old")

	// 5. Persist metadata atomically (merging any previously installed shapes).
	binPath := findStrataExeInDir(controlDir)
	now := time.Now().Unix()
	meta, _ := ReadStrataMeta(strataDir)
	if meta.Shapes == nil {
		meta.Shapes = make(map[string]StrataShapeMeta)
	}
	meta.ReleaseTag = plan.ReleaseTag
	meta.ControlVersion = plan.ControlVersion
	meta.BinaryPath = binPath
	meta.InstalledAt = now
	meta.Shapes[plan.Shape] = StrataShapeMeta{
		Shape:       plan.Shape,
		Backend:     plan.Backend,
		Version:     plan.EngineVersion,
		Dir:         engineDir,
		InstalledAt: now,
	}
	if err := writeStrataMetaAtomic(strataDir, meta); err != nil {
		return StrataMeta{}, fmt.Errorf("write %s: %w", strataMetaFile, err)
	}

	emit(RuntimeInstallProgress{
		Phase:   "done",
		Message: fmt.Sprintf("Installed headless Strata %s (%s / %s)", plan.ControlVersion, plan.Shape, plan.Backend),
		Percent: 100,
	})
	return meta, nil
}

func findStrataExeInDir(dir string) string {
	for _, exe := range []string{"strata.exe", "strata"} {
		cand := filepath.Join(dir, exe)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Size() > 0 {
			return cand
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		for _, exe := range []string{"strata.exe", "strata"} {
			cand := filepath.Join(dir, e.Name(), exe)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Size() > 0 {
				return cand
			}
		}
	}
	return ""
}

func safeArchiveTarget(absDest, rawName string) (string, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(rawName), `\`, "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "\x00") {
		return "", false
	}
	// Reject Windows drive-letter paths (e.g. C:/foo).
	if len(cleaned) >= 2 && cleaned[1] == ':' {
		return "", false
	}
	rel := filepath.Clean(filepath.FromSlash(cleaned))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", false
	}
	target := filepath.Join(absDest, rel)
	relCheck, err := filepath.Rel(absDest, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
		return "", false
	}
	return target, true
}

func extractSafeZip(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) > maxStrataArchiveEntries {
		return fmt.Errorf("zip has too many entries (%d > %d)", len(zr.File), maxStrataArchiveEntries)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	var total int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("blocked symlink in zip: %s", f.Name)
		}
		target, ok := safeArchiveTarget(absDest, f.Name)
		if !ok {
			return fmt.Errorf("blocked unsafe zip path: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode() & 0o755
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			_ = rc.Close()
			return err
		}
		rem := int64(maxStrataExtractTotalBytes) - total
		limit := int64(maxStrataExtractFileBytes)
		if rem < limit {
			limit = rem
		}
		if limit < 0 {
			limit = 0
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, limit+1))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			_ = os.Remove(target)
			return copyErr
		}
		if closeErr != nil {
			_ = os.Remove(target)
			return closeErr
		}
		if n > limit {
			_ = os.Remove(target)
			return fmt.Errorf("zip entry %s exceeded extraction size limit", f.Name)
		}
		total += n
	}
	return nil
}

func extractSafeTarGz(tarGzPath, destDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip: %w", err)
	}
	defer gzr.Close()

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	tr := tar.NewReader(gzr)
	count := 0
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		count++
		if count > maxStrataArchiveEntries {
			return fmt.Errorf("tar.gz has too many entries (> %d)", maxStrataArchiveEntries)
		}
		// Reject symlinks, hardlinks, device nodes, and FIFOs fail-closed.
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink ||
			hdr.Typeflag == tar.TypeChar || hdr.Typeflag == tar.TypeBlock ||
			hdr.Typeflag == tar.TypeFifo {
			return fmt.Errorf("blocked unsafe tar entry type (%c): %s", hdr.Typeflag, hdr.Name)
		}
		if hdr.Name == "./" || hdr.Name == "." {
			continue
		}
		target, ok := safeArchiveTarget(absDest, hdr.Name)
		if !ok {
			return fmt.Errorf("blocked unsafe tar path: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o755
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			rem := int64(maxStrataExtractTotalBytes) - total
			limit := int64(maxStrataExtractFileBytes)
			if rem < limit {
				limit = rem
			}
			if limit < 0 {
				limit = 0
			}
			n, copyErr := io.Copy(out, io.LimitReader(tr, limit+1))
			closeErr := out.Close()
			if copyErr != nil {
				_ = os.Remove(target)
				return copyErr
			}
			if closeErr != nil {
				_ = os.Remove(target)
				return closeErr
			}
			if n > limit {
				_ = os.Remove(target)
				return fmt.Errorf("tar entry %s exceeded extraction size limit", hdr.Name)
			}
			total += n
		}
	}
	return nil
}

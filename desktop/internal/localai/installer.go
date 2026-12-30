package localai

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	DefaultGitHubAPIBase   = "https://api.github.com"
	llamaRuntimeMetaFile   = ".runtime-meta.json"
	maxGitHubReleaseBytes   = 4 * 1024 * 1024
	maxZipExtractFileBytes  = 2 * 1024 * 1024 * 1024 // 2 GiB safety cap per zip entry
	maxZipExtractTotalBytes = 4 * 1024 * 1024 * 1024 // 4 GiB total archive extraction cap
)

var (
	cuda12AssetRe  = regexp.MustCompile(`(?i)^llama-[^/\\]+-bin-win-cuda-(12\.[0-9]+)-x64\.zip$`)
	cudaAnyAssetRe = regexp.MustCompile(`(?i)^llama-[^/\\]+-bin-win-cuda-([0-9]+\.[0-9]+)-x64\.zip$`)
	vulkanAssetRe  = regexp.MustCompile(`(?i)^llama-[^/\\]+-bin-win-vulkan-x64\.zip$`)
	cpuAssetRe     = regexp.MustCompile(`(?i)^llama-[^/\\]+-bin-win-cpu-x64\.zip$`)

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

// LlamaRuntimeMeta records metadata about the managed llama.cpp runtime
// installed under `%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`.
type LlamaRuntimeMeta struct {
	Backend     string `json:"backend"`
	ReleaseTag  string `json:"releaseTag"`
	BinaryPath  string `json:"binaryPath"`
	InstalledAt int64  `json:"installedAt"`
}

// GitHubReleaseAsset mirrors one asset from the GitHub Releases API.
type GitHubReleaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// GitHubRelease mirrors the subset of fields needed from GitHub Releases API.
type GitHubRelease struct {
	TagName    string               `json:"tag_name"`
	Prerelease bool                 `json:"prerelease"`
	Draft      bool                 `json:"draft"`
	Assets     []GitHubReleaseAsset `json:"assets"`
}

// RuntimeInstallPlan holds the resolved release tag and asset list to download.
type RuntimeInstallPlan struct {
	Backend    string
	ReleaseTag string
	Assets     []GitHubReleaseAsset
}

// RuntimeInstallProgress reports download/extraction/verification status.
type RuntimeInstallProgress struct {
	Phase           string
	Message         string
	Percent         int
	DownloadedBytes int64
	TotalBytes      int64
	BytesPerSec     float64
}

// ManagedLlamaDir returns `%LOCALAPPDATA%\Paragrav\bin\llama-cpp` (under paths.DataDir).
func ManagedLlamaDir(paths *config.Paths) string {
	if paths == nil || strings.TrimSpace(paths.DataDir) == "" {
		return ""
	}
	return filepath.Join(paths.DataDir, "bin", "llama-cpp")
}

// ManagedLlamaServerPath returns `<DataDir>\bin\llama-cpp\llama-server.exe`.
func ManagedLlamaServerPath(paths *config.Paths) string {
	dir := ManagedLlamaDir(paths)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "llama-server.exe")
}

// ReadLlamaRuntimeMeta reads `.runtime-meta.json` adjacent to binPath if present.
func ReadLlamaRuntimeMeta(binPath string) (LlamaRuntimeMeta, bool) {
	if strings.TrimSpace(binPath) == "" {
		return LlamaRuntimeMeta{}, false
	}
	metaPath := filepath.Join(filepath.Dir(binPath), llamaRuntimeMetaFile)
	raw, err := os.ReadFile(metaPath)
	if err != nil || len(raw) == 0 {
		return LlamaRuntimeMeta{}, false
	}
	var meta LlamaRuntimeMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return LlamaRuntimeMeta{}, false
	}
	return meta, true
}

// DetectInstalledLlamaBackend determines whether the installed llama-server.exe
// supports CUDA, Vulkan, or CPU by checking `.runtime-meta.json` and sibling DLLs.
func DetectInstalledLlamaBackend(binPath string) (backend string, version string) {
	if strings.TrimSpace(binPath) == "" {
		return "", ""
	}
	if meta, ok := ReadLlamaRuntimeMeta(binPath); ok {
		b := strings.ToLower(strings.TrimSpace(meta.Backend))
		if b != "" {
			return b, strings.TrimSpace(meta.ReleaseTag)
		}
	}
	dir := filepath.Dir(binPath)
	entries, err := os.ReadDir(dir)
	if err == nil {
		hasCUDA := false
		hasVulkan := false
		for _, e := range entries {
			low := strings.ToLower(e.Name())
			if strings.Contains(low, "ggml-cuda") || strings.HasPrefix(low, "cublas64_") || strings.HasPrefix(low, "cudart64_") {
				hasCUDA = true
			}
			if strings.Contains(low, "ggml-vulkan") {
				hasVulkan = true
			}
		}
		if hasCUDA {
			return "cuda", ""
		}
		if hasVulkan {
			return "vulkan", ""
		}
	}
	return "cpu", ""
}

// SelectReleaseAssets chooses the best Windows x64 llama.cpp archive(s) from
// release for requestedBackend ("cuda", "vulkan", or "cpu").
// For CUDA it prefers CUDA 12.x (`llama-*-bin-win-cuda-12.*-x64.zip` + matching
// `cudart-llama-bin-win-cuda-12.*-x64.zip`) for broad NVIDIA driver compatibility,
// falling back to the latest CUDA asset if no 12.x build is present.
func SelectReleaseAssets(rel GitHubRelease, requestedBackend string) (RuntimeInstallPlan, bool) {
	norm := strings.ToLower(strings.TrimSpace(requestedBackend))
	if norm == "gpu" {
		norm = "cuda"
	}

	switch norm {
	case "cuda":
		// Prefer CUDA 12.x + matching cudart bundle.
		var mainAsset *GitHubReleaseAsset
		var cudaVer string
		for i := range rel.Assets {
			a := rel.Assets[i]
			if m := cuda12AssetRe.FindStringSubmatch(a.Name); len(m) == 2 {
				cp := a
				mainAsset = &cp
				cudaVer = m[1]
				break
			}
		}
		if mainAsset == nil {
			for i := range rel.Assets {
				a := rel.Assets[i]
				if m := cudaAnyAssetRe.FindStringSubmatch(a.Name); len(m) == 2 {
					cp := a
					mainAsset = &cp
					cudaVer = m[1]
					break
				}
			}
		}
		if mainAsset == nil {
			return RuntimeInstallPlan{}, false
		}
		assets := []GitHubReleaseAsset{*mainAsset}
		wantCudart := strings.ToLower(fmt.Sprintf("cudart-llama-bin-win-cuda-%s-x64.zip", cudaVer))
		for i := range rel.Assets {
			if strings.ToLower(rel.Assets[i].Name) == wantCudart {
				assets = append(assets, rel.Assets[i])
				break
			}
		}
		return RuntimeInstallPlan{
			Backend:    "cuda",
			ReleaseTag: rel.TagName,
			Assets:     assets,
		}, true

	case "vulkan":
		for i := range rel.Assets {
			if vulkanAssetRe.MatchString(rel.Assets[i].Name) {
				return RuntimeInstallPlan{
					Backend:    "vulkan",
					ReleaseTag: rel.TagName,
					Assets:     []GitHubReleaseAsset{rel.Assets[i]},
				}, true
			}
		}
		return RuntimeInstallPlan{}, false

	default:
		for i := range rel.Assets {
			if cpuAssetRe.MatchString(rel.Assets[i].Name) {
				return RuntimeInstallPlan{
					Backend:    "cpu",
					ReleaseTag: rel.TagName,
					Assets:     []GitHubReleaseAsset{rel.Assets[i]},
				}, true
			}
		}
		return RuntimeInstallPlan{}, false
	}
}

// IsAllowedGitHubDownloadURL strictly validates HTTPS GitHub release URLs.
func IsAllowedGitHubDownloadURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > 4096 {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	if p := u.Port(); p != "" && p != "443" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || net.ParseIP(host) != nil {
		return false
	}
	if allowedGitHubExact[host] {
		return true
	}
	for _, suf := range allowedGitHubSuffix {
		if strings.HasSuffix(host, suf) && len(host) > len(suf) {
			return true
		}
	}
	return false
}

// RuntimeInstaller downloads and extracts official Windows x64 llama.cpp
// releases (CUDA / Vulkan / CPU) into `%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`.
type RuntimeInstaller struct {
	GitHubAPIBase          string
	HTTPClient             *http.Client
	AllowInsecureDownloads bool // unit-test only
}

func (r *RuntimeInstaller) apiBase() string {
	b := strings.TrimRight(strings.TrimSpace(r.GitHubAPIBase), "/")
	if b == "" {
		return DefaultGitHubAPIBase
	}
	return b
}

func (r *RuntimeInstaller) client() *http.Client {
	if r.HTTPClient != nil {
		return r.HTTPClient
	}
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ResolveInstallPlan queries GitHub `/releases/latest` first and falls back to
// `/releases?per_page=15` (since ggml-org/llama.cpp publishes Windows binary
// builds under `bXXXX` releases) to find the newest matching Windows x64 plan.
func (r *RuntimeInstaller) ResolveInstallPlan(ctx context.Context, requestedBackend string) (RuntimeInstallPlan, error) {
	// 1. Try /releases/latest first.
	latestURL := r.apiBase() + "/repos/ggml-org/llama.cpp/releases/latest"
	if body, err := r.fetchGitHubJSON(ctx, latestURL); err == nil {
		var rel GitHubRelease
		if json.Unmarshal(body, &rel) == nil && !rel.Draft {
			if plan, ok := SelectReleaseAssets(rel, requestedBackend); ok {
				return plan, nil
			}
		}
	}

	// 2. Fall back to recent releases list (handles ggml-org bXXXX binary builds).
	listURL := r.apiBase() + "/repos/ggml-org/llama.cpp/releases?per_page=15"
	body, err := r.fetchGitHubJSON(ctx, listURL)
	if err != nil {
		return RuntimeInstallPlan{}, fmt.Errorf("fetch llama.cpp releases: %w", err)
	}
	var releases []GitHubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return RuntimeInstallPlan{}, fmt.Errorf("parse llama.cpp releases JSON: %w", err)
	}
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		if plan, ok := SelectReleaseAssets(rel, requestedBackend); ok {
			return plan, nil
		}
	}
	return RuntimeInstallPlan{}, fmt.Errorf("no Windows x64 %s llama.cpp release asset found", requestedBackend)
}

func (r *RuntimeInstaller) fetchGitHubJSON(ctx context.Context, targetURL string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := r.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub API returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubReleaseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxGitHubReleaseBytes {
		return nil, fmt.Errorf("GitHub API response exceeded size limit")
	}
	return body, nil
}

// Install downloads, extracts, verifies, and atomically installs llama-server.exe
// and its runtime DLLs into targetDir (e.g. `%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`).
func (r *RuntimeInstaller) Install(
	ctx context.Context,
	requestedBackend string,
	targetDir string,
	onProgress func(RuntimeInstallProgress),
) (LlamaRuntimeMeta, error) {
	emit := func(p RuntimeInstallProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}

	emit(RuntimeInstallProgress{
		Phase:   "resolving",
		Message: fmt.Sprintf("Checking latest official llama.cpp (%s) release on GitHub...", strings.ToUpper(requestedBackend)),
	})

	plan, err := r.ResolveInstallPlan(ctx, requestedBackend)
	if err != nil {
		return LlamaRuntimeMeta{}, err
	}

	var grandTotal int64
	for _, a := range plan.Assets {
		if a.Size > 0 {
			grandTotal += a.Size
		}
	}

	parentDir := filepath.Dir(targetDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return LlamaRuntimeMeta{}, fmt.Errorf("mkdir %s: %w", parentDir, err)
	}

	stageDir, err := os.MkdirTemp(parentDir, ".llama-cpp-stage-*")
	if err != nil {
		return LlamaRuntimeMeta{}, fmt.Errorf("create staging dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	extractDir := filepath.Join(stageDir, "unpacked")
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return LlamaRuntimeMeta{}, err
	}

	var completedBytes int64
	for idx, asset := range plan.Assets {
		emit(RuntimeInstallProgress{
			Phase:           "downloading",
			Message:         fmt.Sprintf("Downloading (%d/%d) %s (%.1f MB)...", idx+1, len(plan.Assets), asset.Name, float64(asset.Size)/(1024*1024)),
			DownloadedBytes: completedBytes,
			TotalBytes:      grandTotal,
		})

		zipPath := filepath.Join(stageDir, fmt.Sprintf("asset-%d.zip", idx))
		gotBytes, dlErr := r.downloadAsset(ctx, asset.BrowserDownloadURL, zipPath, func(got, total int64, bps float64) {
			cumGot := completedBytes + got
			cumTotal := grandTotal
			if cumTotal <= 0 && total > 0 {
				cumTotal = total
			}
			pct := 0
			if cumTotal > 0 {
				pct = int((cumGot * 94) / cumTotal)
				if pct > 94 {
					pct = 94
				}
			}
			emit(RuntimeInstallProgress{
				Phase:           "downloading",
				Message:         fmt.Sprintf("Downloading %s: %.1f / %.1f MB (%d%% · %.1f MB/s)", asset.Name, float64(cumGot)/(1024*1024), float64(cumTotal)/(1024*1024), pct, bps/(1024*1024)),
				Percent:         pct,
				DownloadedBytes: cumGot,
				TotalBytes:      cumTotal,
				BytesPerSec:     bps,
			})
		})
		if dlErr != nil {
			return LlamaRuntimeMeta{}, fmt.Errorf("download %s: %w", asset.Name, dlErr)
		}
		completedBytes += gotBytes

		extractPct := 95
		if idx+1 < len(plan.Assets) && grandTotal > 0 {
			extractPct = int((completedBytes * 94) / grandTotal)
		} else if idx+1 == len(plan.Assets) {
			extractPct = 96
		}
		emit(RuntimeInstallProgress{
			Phase:           "extracting",
			Message:         fmt.Sprintf("Extracting (%d/%d) %s...", idx+1, len(plan.Assets), asset.Name),
			Percent:         extractPct,
			DownloadedBytes: completedBytes,
			TotalBytes:      grandTotal,
		})
		if err := extractLlamaZipFlat(zipPath, extractDir); err != nil {
			return LlamaRuntimeMeta{}, fmt.Errorf("extract %s: %w", asset.Name, err)
		}
		_ = os.Remove(zipPath)
	}

	stagedBin := filepath.Join(extractDir, "llama-server.exe")
	info, err := os.Stat(stagedBin)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return LlamaRuntimeMeta{}, fmt.Errorf("extracted archive did not contain llama-server.exe")
	}

	emit(RuntimeInstallProgress{
		Phase:   "verifying",
		Message: fmt.Sprintf("Verifying llama-server.exe (%s %s)...", strings.ToUpper(plan.Backend), plan.ReleaseTag),
		Percent: 98,
	})
	if err := verifyLlamaBinaryExecutable(ctx, stagedBin); err != nil {
		return LlamaRuntimeMeta{}, fmt.Errorf("verify llama-server.exe: %w", err)
	}

	// Swap staging directory into targetDir cleanly.
	backupDir := targetDir + ".prev"
	_ = os.RemoveAll(backupDir)
	hadPrev := false
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.Rename(targetDir, backupDir); err != nil {
			return LlamaRuntimeMeta{}, fmt.Errorf("replace existing llama-cpp dir (stop running local server first): %w", err)
		}
		hadPrev = true
	}
	if err := os.Rename(extractDir, targetDir); err != nil {
		if hadPrev {
			_ = os.Rename(backupDir, targetDir)
		}
		return LlamaRuntimeMeta{}, fmt.Errorf("install llama-cpp dir: %w", err)
	}
	if hadPrev {
		_ = os.RemoveAll(backupDir)
	}

	finalBin := filepath.Join(targetDir, "llama-server.exe")
	meta := LlamaRuntimeMeta{
		Backend:     plan.Backend,
		ReleaseTag:  plan.ReleaseTag,
		BinaryPath:  finalBin,
		InstalledAt: time.Now().UnixMilli(),
	}
	if rawMeta, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = config.WriteTextFileAtomic(filepath.Join(targetDir, llamaRuntimeMetaFile), append(rawMeta, '\n'))
	}

	emit(RuntimeInstallProgress{
		Phase:   "done",
		Message: fmt.Sprintf("Installed llama.cpp %s (%s) at %s", plan.ReleaseTag, strings.ToUpper(plan.Backend), finalBin),
		Percent: 100,
	})
	return meta, nil
}

func (r *RuntimeInstaller) downloadAsset(
	ctx context.Context,
	initialURL string,
	dstPath string,
	onProgress DownloadProgressCallback,
) (int64, error) {
	currentURL := initialURL
	client := r.client()

	var resp *http.Response
	for hop := 0; hop <= maxDownloadRedirects; hop++ {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if !r.AllowInsecureDownloads && !IsAllowedGitHubDownloadURL(currentURL) {
			return 0, fmt.Errorf("blocked disallowed download URL")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, currentURL, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
		res, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		if isRedirectStatus(res.StatusCode) {
			loc := strings.TrimSpace(res.Header.Get("Location"))
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1024))
			_ = res.Body.Close()
			if loc == "" || !isSafeHeaderValue(loc) {
				return 0, fmt.Errorf("redirect missing or unsafe Location header")
			}
			baseParsed, bErr := url.Parse(currentURL)
			locParsed, lErr := url.Parse(loc)
			if bErr != nil || lErr != nil {
				return 0, fmt.Errorf("invalid redirect URL")
			}
			currentURL = baseParsed.ResolveReference(locParsed).String()
			continue
		}
		resp = res
		break
	}
	if resp == nil {
		return 0, fmt.Errorf("too many redirects downloading release asset")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	const maxDownloadAssetBytes int64 = 2 * 1024 * 1024 * 1024 // 2 GiB
	if resp.ContentLength > maxDownloadAssetBytes {
		return 0, fmt.Errorf("release asset exceeds maximum size (%d bytes)", maxDownloadAssetBytes)
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}

	buf := make([]byte, 128*1024)
	var written int64
	total := resp.ContentLength
	start := time.Now()
	var lastEmit time.Time

	for {
		if ctx.Err() != nil {
			_ = f.Close()
			_ = os.Remove(dstPath)
			return written, ctx.Err()
		}
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if written+int64(n) > maxDownloadAssetBytes {
				_ = f.Close()
				_ = os.Remove(dstPath)
				return written, fmt.Errorf("release asset exceeded maximum size (%d bytes)", maxDownloadAssetBytes)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				_ = f.Close()
				_ = os.Remove(dstPath)
				return written, wErr
			}
			written += int64(n)
			now := time.Now()
			if onProgress != nil && (lastEmit.IsZero() || now.Sub(lastEmit) >= 350*time.Millisecond) {
				sec := now.Sub(start).Seconds()
				if sec < 0.001 {
					sec = 0.001
				}
				onProgress(written, total, float64(written)/sec)
				lastEmit = now
			}
		}
		if rErr != nil {
			if rErr == io.EOF {
				break
			}
			_ = f.Close()
			return written, rErr
		}
	}

	if err := f.Close(); err != nil {
		return written, err
	}
	if onProgress != nil {
		sec := time.Since(start).Seconds()
		if sec < 0.001 {
			sec = 0.001
		}
		onProgress(written, total, float64(written)/sec)
	}
	return written, nil
}

// extractLlamaZipFlat safely extracts `llama-server.exe` and runtime `*.dll`
// libraries from a llama.cpp or cudart release zip directly into destDir so
// Windows always resolves sibling CUDA/Vulkan DLLs next to llama-server.exe.
func extractLlamaZipFlat(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	const maxZipEntries = 512
	if len(zr.File) > maxZipEntries {
		return fmt.Errorf("zip archive has too many entries (%d > %d)", len(zr.File), maxZipEntries)
	}

	var totalExtracted int64
	seenFiles := make(map[string]string)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("blocked symlink entry in zip archive: %s", f.Name)
		}
		cleanRel := filepath.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
			return fmt.Errorf("blocked unsafe zip path: %s", f.Name)
		}
		base := filepath.Base(cleanRel)
		low := strings.ToLower(base)
		// Keep llama-server.exe and all runtime DLLs (cublas, cudart, ggml-*, llama.dll, etc.).
		if low != "llama-server.exe" && !strings.HasSuffix(low, ".dll") {
			continue
		}
		if prev, dup := seenFiles[low]; dup {
			return fmt.Errorf("ambiguous duplicate archive entry for %s (%s and %s)", base, prev, f.Name)
		}
		seenFiles[low] = f.Name
		target := filepath.Join(absDest, base)
		relCheck, rErr := filepath.Rel(absDest, target)
		if rErr != nil || strings.HasPrefix(relCheck, "..") || filepath.IsAbs(relCheck) {
			return fmt.Errorf("blocked zip extraction outside target dir: %s", f.Name)
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		remainingTotal := int64(maxZipExtractTotalBytes) - totalExtracted
		entryLimit := int64(maxZipExtractFileBytes)
		if remainingTotal < entryLimit {
			entryLimit = remainingTotal
		}
		if entryLimit < 0 {
			entryLimit = 0
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, entryLimit+1))
		closeOutErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			_ = os.Remove(target)
			return copyErr
		}
		if closeOutErr != nil {
			_ = os.Remove(target)
			return closeOutErr
		}
		if n > entryLimit {
			_ = os.Remove(target)
			return fmt.Errorf("zip entry %s exceeded extraction size limit", base)
		}
		totalExtracted += n
	}
	return nil
}

func verifyLlamaBinaryExecutable(ctx context.Context, binPath string) error {
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binPath, "--version")
	cmd.Dir = filepath.Dir(binPath)
	applyHiddenWindowAttr(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Some builds print help/version on --help even if --version exits non-zero.
		cmd2 := exec.CommandContext(probeCtx, binPath, "--help")
		cmd2.Dir = filepath.Dir(binPath)
		applyHiddenWindowAttr(cmd2)
		out2, err2 := cmd2.CombinedOutput()
		if err2 != nil && !strings.Contains(strings.ToLower(string(out2)), "n-gpu-layers") {
			return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

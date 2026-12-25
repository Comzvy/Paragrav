package builder

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	// TargetSHAFull is the locked v2.42.0 patched core SHA-256 (region bypass enabled).
	TargetSHAFull = "2927266191c99fee1ca4b7e9b7dd175d1dbabcb4194b56a2fbfd9d83ed92627a"
	// TargetSHANoBypass is the locked v2.42.0 patched core SHA-256 (--skip-gates / standard).
	TargetSHANoBypass = "f3aa5a4ac5c6fe762fa9f3815a14c108f5f8c4f0a085f00ce43fa805141f931a"
)

var (
	reservedAssetDirs = map[string]bool{
		"runtime": true,
		"web":     true,
		"env":     true,
	}

	webTopLevelIgnored = map[string]bool{
		"main.js":       true,
		"src":           true,
		"tests":         true,
		"build.sh":      true,
		"patch_main.py": true,
		"src.manifest":  true,
		"__pycache__":   true,
		"README.md":     true,
	}

	storedAssetExts = map[string]bool{
		".gz":  true,
		".tgz": true,
		".zip": true,
		".png": true,
		".jpg": true,
	}

	manifestPkgRe = regexp.MustCompile(`package="([^"]+)"`)
	digitsOnlyRe  = regexp.MustCompile(`^[0-9]+$`)
)

// ResolveProjectRoot walks upward from cwd looking for config/app.env, falling back to cwd.
func ResolveProjectRoot(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	if envRoot := os.Getenv("PROJECT_ROOT"); envRoot != "" {
		return filepath.Abs(envRoot)
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for {
		if _, stErr := os.Stat(filepath.Join(dir, "config", "app.env")); stErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return wd, nil
}

// DiscoverHostEnv enriches PATH / JAVA_HOME for on-device AGY / Termux / JVM setups.
func DiscoverHostEnv() {
	if runtime.GOOS == "windows" {
		return
	}
	var binCandidates []string
	if prefix := strings.TrimSpace(os.Getenv("PREFIX")); prefix != "" {
		binCandidates = append(binCandidates, filepath.Join(prefix, "bin"))
	}
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		binCandidates = append(binCandidates, filepath.Join(home, "usr", "bin"))
	}
	binCandidates = append(binCandidates,
		"/data/user/0/com.paragrav.dev/files/usr/bin",
		"/data/user/0/com.paragrav/files/usr/bin",
	)
	for _, usrBin := range binCandidates {
		if st, err := os.Stat(usrBin); err == nil && st.IsDir() {
			curPath := os.Getenv("PATH")
			present := false
			for _, seg := range filepath.SplitList(curPath) {
				if filepath.Clean(seg) == filepath.Clean(usrBin) {
					present = true
					break
				}
			}
			if !present {
				if curPath == "" {
					_ = os.Setenv("PATH", usrBin)
				} else {
					_ = os.Setenv("PATH", usrBin+string(os.PathListSeparator)+curPath)
				}
			}
			break
		}
	}

	_, javaErr := exec.LookPath("java")
	_, javacErr := exec.LookPath("javac")
	if javaErr == nil && javacErr == nil {
		return
	}

	var candidates []string
	if jh := os.Getenv("JAVA_HOME"); jh != "" {
		candidates = append(candidates, filepath.Join(jh, "bin"))
	}
	var jvmBases []string
	if prefix := strings.TrimSpace(os.Getenv("PREFIX")); prefix != "" {
		jvmBases = append(jvmBases, prefix)
	}
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		jvmBases = append(jvmBases, filepath.Join(home, "usr"))
	}
	jvmBases = append(jvmBases,
		"/data/user/0/com.paragrav.dev/files/usr",
		"/data/user/0/com.paragrav/files/usr",
	)
	for _, base := range jvmBases {
		matches, _ := filepath.Glob(filepath.Join(base, "lib", "jvm", "*", "bin"))
		sort.Strings(matches)
		candidates = append(candidates, matches...)
	}
	for _, binDir := range candidates {
		if _, err1 := os.Stat(filepath.Join(binDir, "java")); err1 == nil {
			if _, err2 := os.Stat(filepath.Join(binDir, "javac")); err2 == nil {
				curPath := os.Getenv("PATH")
				_ = os.Setenv("PATH", binDir+string(os.PathListSeparator)+curPath)
				if os.Getenv("JAVA_HOME") == "" {
					_ = os.Setenv("JAVA_HOME", filepath.Dir(binDir))
				}
				return
			}
		}
	}
}

func isIgnoredAppAssetName(name string) bool {
	if name == "__pycache__" || name == ".DS_Store" {
		return true
	}
	return strings.HasSuffix(name, ".pyc") || strings.HasSuffix(name, ".pyo")
}

// VerifyWebGeneratedParity fails closed unless webDst/generated is byte-identical
// (per-file SHA-256, no missing or stale files) to webSrc/generated (audit V8).
func VerifyWebGeneratedParity(webSrc, webDst string) (int, error) {
	srcGen := filepath.Join(webSrc, "generated")
	dstGen := filepath.Join(webDst, "generated")

	if info, err := os.Stat(srcGen); err != nil || !info.IsDir() {
		return 0, fmt.Errorf("missing web bundle source directory: %s", srcGen)
	}
	if info, err := os.Stat(dstGen); err != nil || !info.IsDir() {
		return 0, fmt.Errorf("missing staged web bundle directory: %s", dstGen)
	}

	srcFiles, err := collectRelFiles(srcGen)
	if err != nil {
		return 0, err
	}
	dstFiles, err := collectRelFiles(dstGen)
	if err != nil {
		return 0, err
	}
	if len(srcFiles) == 0 {
		return 0, fmt.Errorf("no web bundles found in %s; refusing to stage an empty bundle set", srcGen)
	}

	var srcKeys, dstKeys []string
	for k := range srcFiles {
		srcKeys = append(srcKeys, k)
	}
	for k := range dstFiles {
		dstKeys = append(dstKeys, k)
	}
	sort.Strings(srcKeys)
	sort.Strings(dstKeys)

	var problems []string
	for _, rel := range srcKeys {
		if _, ok := dstFiles[rel]; !ok {
			problems = append(problems, fmt.Sprintf("missing from staging: generated/%s", rel))
		}
	}
	for _, rel := range dstKeys {
		if _, ok := srcFiles[rel]; !ok {
			problems = append(problems, fmt.Sprintf("stale in staging (absent from source): generated/%s", rel))
		}
	}
	for _, rel := range srcKeys {
		dstPath, ok := dstFiles[rel]
		if !ok {
			continue
		}
		srcPath := srcFiles[rel]
		srcSHA, err := SHA256File(srcPath)
		if err != nil {
			return 0, err
		}
		dstSHA, err := SHA256File(dstPath)
		if err != nil {
			return 0, err
		}
		if srcSHA != dstSHA {
			srcInfo, _ := os.Stat(srcPath)
			dstInfo, _ := os.Stat(dstPath)
			var srcSize, dstSize int64
			if srcInfo != nil {
				srcSize = srcInfo.Size()
			}
			if dstInfo != nil {
				dstSize = dstInfo.Size()
			}
			problems = append(problems, fmt.Sprintf(
				"sha256 mismatch: generated/%s (source %s/%d B, staged %s/%d B)",
				rel, srcSHA[:12], srcSize, dstSHA[:12], dstSize,
			))
		}
	}

	if len(problems) > 0 {
		return 0, fmt.Errorf(
			"staged web bundles differ from web/generated (a stale staging tree would regress the shipped APK):\n  %s",
			strings.Join(problems, "\n  "),
		)
	}
	return len(srcFiles), nil
}

// StageAppAssets copies app/src/main/assets/* into assetsDir, rejecting reserved
// top-level names (runtime, web, env) before mutating assetsDir and filtering
// __pycache__, *.pyc, *.pyo, and .DS_Store recursively.
func StageAppAssets(assetsDir, appAssetsSrc string) (int, error) {
	info, err := os.Stat(appAssetsSrc)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, nil
	}

	fmt.Printf("[*] Staging app assets from %s -> %s...\n", appAssetsSrc, assetsDir)
	entries, err := os.ReadDir(appAssetsSrc)
	if err != nil {
		return 0, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	// Validate reserved names BEFORE touching assetsDir.
	for _, entry := range entries {
		name := entry.Name()
		if reservedAssetDirs[name] {
			return 0, fmt.Errorf(
				"Reserved asset name '%s' found in %s: it would collide with the '%s' tree staged by stage_assets(). Rename it (e.g. '%s-extra')",
				name, appAssetsSrc, name, name,
			)
		}
	}

	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return 0, err
	}

	stagedCount := 0
	for _, entry := range entries {
		name := entry.Name()
		if isIgnoredAppAssetName(name) {
			continue
		}
		srcItem := filepath.Join(appAssetsSrc, name)
		dstItem := filepath.Join(assetsDir, name)
		if entry.IsDir() {
			if err := os.RemoveAll(dstItem); err != nil {
				return stagedCount, err
			}
			n, cpErr := copyTreeFilter(srcItem, dstItem, func(_relDir, fname string, _isDir bool) bool {
				return isIgnoredAppAssetName(fname)
			})
			if cpErr != nil {
				return stagedCount, cpErr
			}
			stagedCount += n
		} else {
			st, stErr := entry.Info()
			mode := os.FileMode(0o644)
			if stErr == nil && st.Mode().Perm() != 0 {
				mode = st.Mode().Perm()
			}
			if _, cpErr := copyFileWithMode(srcItem, dstItem, mode); cpErr != nil {
				return stagedCount, cpErr
			}
			stagedCount++
		}
	}
	fmt.Printf("[OK] Staged %d app asset file(s).\n", stagedCount)
	return stagedCount, nil
}

// PrepareRuntimeOptions configures runtime extraction, patching, and assembly
// via the locked Rust CLIs (agy-core-kit and agy-patcher).
type PrepareRuntimeOptions struct {
	ProjectRoot    string
	CoreDir        string
	DestRuntimeDir string
	NoBypass       bool
	CacheDir       string
	CoreKitBin     string
	PatcherBin     string
}

type checksumSpec struct {
	Binary struct {
		Filename string `json:"filename"`
		SHA256   string `json:"sha256"`
		Size     *int64 `json:"size"`
	} `json:"binary"`
}

// VerifyPristineBinary validates a freshly extracted pristine core binary's size
// and SHA-256 against modules/core/spec/checksums.json.
func VerifyPristineBinary(stagedBin, checksumsPath string) (string, error) {
	raw, err := os.ReadFile(checksumsPath)
	if err != nil {
		return "", fmt.Errorf("pristine checksum spec not found: %s (%w)", checksumsPath, err)
	}
	var spec checksumSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return "", fmt.Errorf("parse checksum spec %s: %w", checksumsPath, err)
	}
	if spec.Binary.SHA256 == "" {
		return "", fmt.Errorf("invalid checksum spec (missing binary.sha256): %s", checksumsPath)
	}
	info, err := os.Stat(stagedBin)
	if err != nil {
		return "", err
	}
	if spec.Binary.Size != nil && info.Size() != *spec.Binary.Size {
		return "", fmt.Errorf("pristine core size mismatch: expected %d bytes, got %d bytes", *spec.Binary.Size, info.Size())
	}
	expectedSHA := strings.ToLower(spec.Binary.SHA256)
	actualSHA, err := SHA256File(stagedBin)
	if err != nil {
		return "", err
	}
	if actualSHA != expectedSHA {
		return "", fmt.Errorf("pristine core SHA-256 mismatch: expected %s, got %s", expectedSHA, actualSHA)
	}
	return actualSHA, nil
}

func findRustTool(projectRoot, explicit, envKey, binName string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if v := os.Getenv(envKey); v != "" {
		return v, nil
	}
	exeSuffix := ""
	if runtime.GOOS == "windows" {
		exeSuffix = ".exe"
	}
	candidates := []string{
		filepath.Join(projectRoot, "go", "bin", binName+exeSuffix),
		filepath.Join(projectRoot, "rust", "target", "release", binName+exeSuffix),
		filepath.Join(projectRoot, "rust", "target", "debug", binName+exeSuffix),
	}
	// env/overlay/bin ships Android ARM64 binaries; only consider them on Linux/Android ARM64 hosts.
	if runtime.GOARCH == "arm64" && (runtime.GOOS == "linux" || runtime.GOOS == "android") {
		candidates = append(candidates, filepath.Join(projectRoot, "env", "overlay", "bin", binName))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
				continue
			}
			return c, nil
		}
	}
	if p, err := exec.LookPath(binName); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("required Rust CLI tool %q not found (build rust workspace or set %s)", binName, envKey)
}

func resolveCacheDir(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if v := os.Getenv("AGY_CACHE_DIR"); v != "" {
		return v
	}
	if runtime.GOOS != "windows" {
		for _, base := range []string{"/data/user/0/com.paragrav.dev", "/data/user/0/com.paragrav"} {
			if info, err := os.Stat(base); err == nil && info.IsDir() {
				cand := filepath.Join(base, "cache")
				if mkErr := os.MkdirAll(cand, 0o755); mkErr == nil {
					return cand
				}
			}
		}
	}
	return filepath.Join(os.TempDir(), "agy_cache")
}

func atomicCacheWrite(srcPath, dstPath string) error {
	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tmpF, err := os.CreateTemp(dstDir, ".cache_tmp_*")
	if err != nil {
		return err
	}
	tmpPath := tmpF.Name()
	srcF, err := os.Open(srcPath)
	if err != nil {
		tmpF.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	buf := make([]byte, 1024*1024)
	_, cpErr := io.CopyBuffer(tmpF, srcF, buf)
	srcF.Close()
	syncErr := tmpF.Sync()
	closeErr := tmpF.Close()
	if cpErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if cpErr != nil {
			return cpErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// PrepareRuntime prepares a fully patched and verified runtime tree in DestRuntimeDir
// using the locked Rust CLI contract (agy-core-kit and agy-patcher) with SHA-256 caching.
func PrepareRuntime(opts PrepareRuntimeOptions) error {
	projectRoot := opts.ProjectRoot
	if projectRoot == "" {
		var err error
		projectRoot, err = ResolveProjectRoot("")
		if err != nil {
			return err
		}
	}
	coreDir := opts.CoreDir
	if coreDir == "" {
		coreDir = filepath.Join(projectRoot, "modules", "core")
	}
	noBypass := opts.NoBypass || os.Getenv("NO_BYPASS") == "1" || os.Getenv("SKIP_GATES") == "1"

	coreKitBin, err := findRustTool(projectRoot, opts.CoreKitBin, "AGY_CORE_KIT_BIN", "agy-core-kit")
	if err != nil {
		return err
	}
	patcherBin, err := findRustTool(projectRoot, opts.PatcherBin, "AGY_PATCHER_BIN", "agy-patcher")
	if err != nil {
		return err
	}

	destRuntimeDir, err := filepath.Abs(opts.DestRuntimeDir)
	if err != nil {
		return err
	}
	archivePath := filepath.Join(coreDir, "pristine", "language_server.tar.gz")
	checksumsPath := filepath.Join(coreDir, "spec", "checksums.json")

	modeTag := "[WITH BYPASS]"
	cachePrefix := "language_server_patched_"
	if noBypass {
		modeTag = "[NO BYPASS]"
		cachePrefix = "language_server_patched_nobypass_"
	}
	targetSHA, err := ResolvePatchedTargetSHA(projectRoot, noBypass)
	if err != nil {
		return fmt.Errorf("resolve patched target SHA: %w", err)
	}

	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  PREPARING NEW MODULAR RUNTIME %s\n", modeTag)
	fmt.Println(strings.Repeat("=", 60))

	tmpDir, err := os.MkdirTemp("", "agy_staging_")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	cacheDir := resolveCacheDir(opts.CacheDir)
	_ = os.MkdirAll(cacheDir, 0o755)
	cachedPatched := filepath.Join(cacheDir, cachePrefix+targetSHA[:8])

	stagedBin := filepath.Join(tmpDir, "language_server")
	cacheValid := false
	if _, stErr := os.Stat(cachedPatched); stErr == nil {
		if cachedSHA, shaErr := SHA256File(cachedPatched); shaErr == nil && cachedSHA == targetSHA {
			cacheValid = true
			fmt.Printf("\n[1-2/4] Reusing cached patched core (SHA-256 verified: %s...)...\n", targetSHA[:8])
			if _, cpErr := copyFileWithMode(cachedPatched, stagedBin, 0o755); cpErr != nil {
				return fmt.Errorf("copy cached core: %w", cpErr)
			}
		} else if shaErr == nil {
			fmt.Printf("\n[!] Cached core SHA mismatch (%s != %s); re-patching...\n", cachedSHA[:8], targetSHA[:8])
		}
	}

	if !cacheValid {
		// 1. Extract and verify pristine core against checksums.json via agy-core-kit
		fmt.Println("\n[1/4] Extracting and verifying pristine core archive...")
		if err := runCommandStream(projectRoot, coreKitBin, "unpack", archivePath, stagedBin); err != nil {
			return fmt.Errorf("agy-core-kit unpack failed: %w", err)
		}
		pristineSHA, err := VerifyPristineBinary(stagedBin, checksumsPath)
		if err != nil {
			return err
		}
		if err := runCommandStream(projectRoot, coreKitBin, "validate", stagedBin, "--checksums", checksumsPath); err != nil {
			return fmt.Errorf("agy-core-kit validate failed: %w", err)
		}
		st, _ := os.Stat(stagedBin)
		var sizeBytes int64
		if st != nil {
			sizeBytes = st.Size()
		}
		fmt.Printf("  [OK] Extracted & verified pristine SHA-256: %s... (%d bytes)\n", pristineSHA[:12], sizeBytes)

		// 2. Apply binary patches via agy-patcher (fail-closed)
		fmt.Printf("\n[2/4] Applying agy-patcher pipeline (skip_gates=%v)...\n", noBypass)
		patchArgs := []string{stagedBin}
		if noBypass {
			patchArgs = append(patchArgs, "--skip-gates")
		}
		if err := runCommandStream(projectRoot, patcherBin, patchArgs...); err != nil {
			return fmt.Errorf("agy-patcher failed: %w", err)
		}

		patchedSHA, err := SHA256File(stagedBin)
		if err != nil {
			return err
		}
		if patchedSHA != targetSHA {
			return fmt.Errorf("patched core SHA-256 mismatch: expected %s, got %s", targetSHA, patchedSHA)
		}
		fmt.Printf("  [OK] Patches applied and target SHA-256 verified (%s...).\n", patchedSHA[:12])
		if cacheErr := atomicCacheWrite(stagedBin, cachedPatched); cacheErr != nil {
			fmt.Fprintf(os.Stderr, "  [WARN] Could not populate patched core cache (%s): %v\n", cachedPatched, cacheErr)
		}
	}

	// 3. Assemble runtime assets into destination via agy-core-kit
	fmt.Printf("\n[3/4] Assembling runtime assets -> %s...\n", destRuntimeDir)
	if err := os.RemoveAll(destRuntimeDir); err != nil {
		return err
	}
	if err := runCommandStream(projectRoot, coreKitBin, "assemble", "--core-bin", stagedBin, "--module-root", coreDir, "--out-dir", destRuntimeDir); err != nil {
		return fmt.Errorf("agy-core-kit assemble failed: %w", err)
	}

	// 4. Verify cryptographic manifest via agy-core-kit
	fmt.Println("\n[4/4] Verifying destination integrity...")
	manifestPath := filepath.Join(destRuntimeDir, "manifest.json")
	if err := runCommandStream(projectRoot, coreKitBin, "verify", manifestPath, destRuntimeDir); err != nil {
		return fmt.Errorf("agy-core-kit verify failed: %w", err)
	}
	fmt.Println("  [OK] Cryptographic manifest verified 100% byte-for-byte.")
	return nil
}

// StageAssetsOptions configures Phase 05 asset staging (05_stage_assets.py port).
type StageAssetsOptions struct {
	ProjectRoot      string
	StagingDir       string
	NoBypass         bool
	AllowMissingNode bool
	CoreKitBin       string
	PatcherBin       string
}

// StageAssets prepares patched runtime, builds and verifies web bundles (V8),
// stages env assets, stages app/src/main/assets (rejecting reserved dirs), and
// verifies 16 KiB PT_LOAD alignment on every staged runtime ELF.
func StageAssets(opts StageAssetsOptions) (string, error) {
	projectRoot := opts.ProjectRoot
	if projectRoot == "" {
		var err error
		projectRoot, err = ResolveProjectRoot("")
		if err != nil {
			return "", err
		}
	}
	stagingDir := opts.StagingDir
	if stagingDir == "" {
		stagingDir = filepath.Join(projectRoot, "build", "staging")
	}
	noBypass := opts.NoBypass || os.Getenv("NO_BYPASS") == "1" || os.Getenv("SKIP_GATES") == "1"

	assetsDir := filepath.Join(stagingDir, "assets")
	runtimeDst := filepath.Join(assetsDir, "runtime")
	webDst := filepath.Join(assetsDir, "web")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return "", err
	}

	fmt.Printf("[*] Staging fully patched runtime assets (no_bypass=%v) -> %s...\n", noBypass, runtimeDst)
	if err := PrepareRuntime(PrepareRuntimeOptions{
		ProjectRoot:    projectRoot,
		DestRuntimeDir: runtimeDst,
		NoBypass:       noBypass,
		CoreKitBin:     opts.CoreKitBin,
		PatcherBin:     opts.PatcherBin,
	}); err != nil {
		return "", fmt.Errorf("prepare runtime assets: %w", err)
	}

	webSrc := filepath.Join(projectRoot, "web")
	if info, err := os.Stat(webSrc); err == nil && info.IsDir() {
		if _, err := os.Stat(filepath.Join(webSrc, "src.manifest")); err == nil {
			fmt.Printf("[*] Building web bundles in %s...\n", webSrc)
			if _, err := BuildWebBundles(WebBuildOptions{
				WebDir:           webSrc,
				AllowMissingNode: opts.AllowMissingNode,
			}); err != nil {
				return "", fmt.Errorf("build web bundles: %w", err)
			}
		}

		fmt.Printf("[*] Staging web assets from %s -> %s...\n", webSrc, webDst)
		if err := os.RemoveAll(webDst); err != nil {
			return "", err
		}
		if _, err := copyTreeFilter(webSrc, webDst, func(relDir, name string, _isDir bool) bool {
			if name == "__pycache__" || strings.HasSuffix(name, ".pyc") || strings.HasSuffix(name, ".pyo") {
				return true
			}
			if relDir == "." && webTopLevelIgnored[name] {
				return true
			}
			return false
		}); err != nil {
			return "", fmt.Errorf("copy web assets: %w", err)
		}

		stagedBundles, err := VerifyWebGeneratedParity(webSrc, webDst)
		if err != nil {
			return "", err
		}
		fmt.Printf("[OK] Staged web assets (%d generated bundle(s), sha256-verified against web/generated).\n", stagedBundles)
	}

	envSrc := filepath.Join(projectRoot, "env", "dist", "env")
	envDst := filepath.Join(assetsDir, "env")
	fmt.Printf("[*] Staging env assets from %s -> %s...\n", envSrc, envDst)
	if _, err := os.Stat(filepath.Join(envSrc, "manifest.json")); err != nil {
		fmt.Println("[*] env manifest missing, building env assets...")
		if err := PackEnvAssets(EnvPackOptions{
			ProjectRoot: projectRoot,
			Mode:        "assets",
		}); err != nil {
			return "", fmt.Errorf("build env assets: %w", err)
		}
	}
	if err := os.RemoveAll(envDst); err != nil {
		return "", err
	}
	if _, err := copyTreeFilter(envSrc, envDst, nil); err != nil {
		return "", fmt.Errorf("copy env assets: %w", err)
	}
	fmt.Println("[OK] Staged env assets.")

	if _, err := StageAppAssets(assetsDir, filepath.Join(projectRoot, "app", "src", "main", "assets")); err != nil {
		return "", err
	}

	if _, err := VerifyStagedELFAlignment(runtimeDst, GlibcELFAlignment); err != nil {
		return "", err
	}

	fmt.Printf("[OK] Staged all assets into %s\n", assetsDir)
	return assetsDir, nil
}

// GenerateRJava implements Phase 02 (02_r_java.sh), generating R.java via aapt
// (with aapt2 fallback) and generating fallback com.paragrav.R when manifest package != com.paragrav.
func GenerateRJava(genDir, manifestPath, resDir, androidJar, buildResDir string) error {
	if os.Getenv("ANDROID_DATA") == "" {
		_ = os.Setenv("ANDROID_DATA", "/data")
	}
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest %s: %w", manifestPath, err)
	}
	pkg := "com.paragrav"
	if m := manifestPkgRe.FindSubmatch(rawManifest); m != nil {
		pkg = string(m[1])
	}

	if err := os.MkdirAll(genDir, 0o755); err != nil {
		return err
	}

	fmt.Println("[*] [02_r_java] Generating R.java...")
	if aaptBin, lookErr := exec.LookPath("aapt"); lookErr == nil {
		resArgs := []string{}
		if buildResDir != "" {
			if info, stErr := os.Stat(buildResDir); stErr == nil && info.IsDir() {
				resArgs = append(resArgs, "-S", buildResDir)
			}
		}
		resArgs = append(resArgs, "-S", resDir, "--auto-add-overlay")

		args := append([]string{"package", "-f", "-m", "-J", genDir, "-M", manifestPath}, resArgs...)
		args = append(args, "-I", androidJar)
		if err := runCommandStream("", aaptBin, args...); err != nil {
			return fmt.Errorf("aapt R.java generation failed: %w", err)
		}

		if pkg != "com.paragrav" {
			fmt.Printf("[*] [02_r_java] Generating fallback com.paragrav.R for package %s...\n", pkg)
			fbArgs := append([]string{"package", "-f", "-m", "-J", genDir, "-M", manifestPath}, resArgs...)
			fbArgs = append(fbArgs, "-I", androidJar, "--custom-package", "com.paragrav")
			if err := runCommandStream("", aaptBin, fbArgs...); err != nil {
				return fmt.Errorf("aapt fallback com.paragrav.R generation failed: %w", err)
			}
		}
		fmt.Printf("[OK] [02_r_java] R.java generated in %s\n", genDir)
		return nil
	}

	// Fallback to aapt2 compile + link --java
	aapt2Bin, err := exec.LookPath("aapt2")
	if err != nil {
		return errors.New("missing required build tool: aapt (or aapt2)")
	}
	flatDir, err := os.MkdirTemp("", "agy_aapt2_flat_")
	if err != nil {
		return err
	}
	defer os.RemoveAll(flatDir)

	var flatArchives []string
	compileRes := func(dir, outZip string) error {
		if dir == "" {
			return nil
		}
		if info, stErr := os.Stat(dir); stErr != nil || !info.IsDir() {
			return nil
		}
		if cErr := runCommandStream("", aapt2Bin, "compile", "--dir", dir, "-o", outZip); cErr != nil {
			return cErr
		}
		flatArchives = append(flatArchives, outZip)
		return nil
	}
	if err := compileRes(resDir, filepath.Join(flatDir, "main_res.zip")); err != nil {
		return fmt.Errorf("aapt2 compile res: %w", err)
	}
	if err := compileRes(buildResDir, filepath.Join(flatDir, "gen_res.zip")); err != nil {
		return fmt.Errorf("aapt2 compile build res: %w", err)
	}

	dummyOut := filepath.Join(flatDir, "r_only.apk")
	linkArgs := []string{"link", "-o", dummyOut, "-I", androidJar, "--manifest", manifestPath, "--java", genDir, "--auto-add-overlay"}
	for _, z := range flatArchives {
		linkArgs = append(linkArgs, "-R", z)
	}
	if pkg != "com.paragrav" {
		linkArgs = append(linkArgs, "--extra-packages", "com.paragrav")
	}
	if err := runCommandStream("", aapt2Bin, linkArgs...); err != nil {
		return fmt.Errorf("aapt2 link R.java failed: %w", err)
	}
	fmt.Printf("[OK] [02_r_java] R.java generated via aapt2 in %s\n", genDir)
	return nil
}

func discoverKotlinStdlib(projectRoot, kotlincBin string) string {
	var candidates []string
	if kh := os.Getenv("KOTLIN_HOME"); kh != "" {
		candidates = append(candidates, filepath.Join(kh, "lib", "kotlin-stdlib.jar"))
	}
	if kotlincBin != "" {
		resolved, err := filepath.EvalSymlinks(kotlincBin)
		if err != nil {
			resolved = kotlincBin
		}
		candidates = append(candidates, filepath.Join(filepath.Dir(filepath.Dir(resolved)), "lib", "kotlin-stdlib.jar"))
	}
	candidates = append(candidates, filepath.Join(projectRoot, "tools", "kotlin-stdlib.jar"))
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// CompileSources implements Phase 03 (03_compile_java.sh + Kotlin compilation support).
// Returns the optional path to kotlin-stdlib.jar if Kotlin sources were compiled.
func CompileSources(projectRoot, buildDir, objDir, genDir, javaSrcDir, kotlinSrcDir, androidJar string) (string, error) {
	DiscoverHostEnv()
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		return "", err
	}

	collectExt := func(root, ext string) ([]string, error) {
		var files []string
		if root == "" {
			return nil, nil
		}
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		if !info.IsDir() {
			return nil, nil
		}
		err = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), ext) {
				files = append(files, p)
			}
			return nil
		})
		sort.Strings(files)
		return files, err
	}

	ktFiles, err := collectExt(kotlinSrcDir, ".kt")
	if err != nil {
		return "", err
	}
	javaFiles, err := collectExt(javaSrcDir, ".java")
	if err != nil {
		return "", err
	}
	genJavaFiles, err := collectExt(genDir, ".java")
	if err != nil {
		return "", err
	}
	if len(ktFiles) == 0 && len(javaFiles) == 0 {
		return "", fmt.Errorf("no Kotlin or Java sources found under %s / %s", kotlinSrcDir, javaSrcDir)
	}
	if len(genJavaFiles) == 0 {
		return "", fmt.Errorf("no generated Java sources found under %s", genDir)
	}

	allJava := append(append([]string(nil), javaFiles...), genJavaFiles...)
	javaArgFile := filepath.Join(buildDir, "java_sources.txt")
	var jBuf strings.Builder
	for _, f := range allJava {
		fmt.Fprintf(&jBuf, "\"%s\"\n", strings.ReplaceAll(f, `\`, `\\`))
	}
	if err := os.WriteFile(javaArgFile, []byte(jBuf.String()), 0o644); err != nil {
		return "", err
	}

	kotlinStdlibJar := ""
	javaTarget := "1.8"

	if len(ktFiles) > 0 {
		fmt.Printf("[*] [03_compile] Compiling %d Kotlin source(s)...\n", len(ktFiles))
		kotlincBin, kErr := exec.LookPath("kotlinc")
		if kErr != nil {
			return "", fmt.Errorf("kotlinc not found in PATH (required to compile %d Kotlin sources, or use --gradle): %w", len(ktFiles), kErr)
		}
		kotlinStdlibJar = discoverKotlinStdlib(projectRoot, kotlincBin)
		ktArgFile := filepath.Join(buildDir, "kotlin_sources.txt")
		var kBuf strings.Builder
		for _, f := range ktFiles {
			kBuf.WriteString(f)
			kBuf.WriteByte('\n')
		}
		for _, f := range allJava {
			kBuf.WriteString(f)
			kBuf.WriteByte('\n')
		}
		if err := os.WriteFile(ktArgFile, []byte(kBuf.String()), 0o644); err != nil {
			return "", err
		}
		ktArgs := []string{"-jvm-target", "17", "-cp", androidJar, "-d", objDir, "@" + ktArgFile}
		if err := runCommandStream(projectRoot, kotlincBin, ktArgs...); err != nil {
			return "", fmt.Errorf("kotlinc failed: %w", err)
		}
		javaTarget = "17"
	}

	fmt.Printf("[*] [03_compile] Compiling %d Java source(s)...\n", len(allJava))
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		return "", fmt.Errorf("javac not found in PATH: %w", err)
	}
	cpParts := []string{androidJar}
	if len(ktFiles) > 0 {
		cpParts = append(cpParts, objDir)
		if kotlinStdlibJar != "" {
			cpParts = append(cpParts, kotlinStdlibJar)
		}
	}
	javacArgs := []string{
		"-encoding", "UTF-8",
		"-J-Dfile.encoding=UTF-8",
		"-source", javaTarget,
		"-target", javaTarget,
		"-d", objDir,
		"-cp", strings.Join(cpParts, string(os.PathListSeparator)),
		"@" + javaArgFile,
	}
	if err := runCommandStream(projectRoot, javacBin, javacArgs...); err != nil {
		return "", fmt.Errorf("javac failed: %w", err)
	}

	classFiles, _ := collectExt(objDir, ".class")
	fmt.Printf("[OK] [03_compile] Compiled %d class(es) into %s\n", len(classFiles), objDir)
	return kotlinStdlibJar, nil
}

// DexClasses implements Phase 04 (04_dex.sh), converting compiled .class files into
// classes.dex via D8 using an unquoted one-path-per-line @argfile (safe for spaces).
func DexClasses(buildDir, dexDir, objDir, r8Jar, androidJar string, minAPI int, extraInputJars ...string) error {
	DiscoverHostEnv()
	if minAPI <= 0 {
		minAPI = 24
	}
	if err := os.MkdirAll(dexDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		return err
	}

	var classFiles []string
	err := filepath.WalkDir(objDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".class") {
			classFiles = append(classFiles, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(classFiles) == 0 {
		return fmt.Errorf("no class files found under %s", objDir)
	}
	sort.Strings(classFiles)

	classList := filepath.Join(buildDir, "class_files.txt")
	var buf strings.Builder
	for _, cf := range classFiles {
		buf.WriteString(cf)
		buf.WriteByte('\n')
	}
	for _, jar := range extraInputJars {
		if jar != "" {
			buf.WriteString(jar)
			buf.WriteByte('\n')
		}
	}
	if err := os.WriteFile(classList, []byte(buf.String()), 0o644); err != nil {
		return err
	}

	javaBin, err := exec.LookPath("java")
	if err != nil {
		return fmt.Errorf("java not found in PATH: %w", err)
	}

	fmt.Println("[*] [04_dex] Running D8 dexer...")
	args := []string{
		"-cp", r8Jar,
		"com.android.tools.r8.D8",
		"--output", dexDir,
		"--lib", androidJar,
		"--min-api", strconv.Itoa(minAPI),
		"@" + classList,
	}
	if err := runCommandStream("", javaBin, args...); err != nil {
		return fmt.Errorf("D8 dexing failed: %w", err)
	}

	dexPath := filepath.Join(dexDir, "classes.dex")
	st, err := os.Stat(dexPath)
	if err != nil {
		return fmt.Errorf("D8 did not produce classes.dex in %s", dexDir)
	}
	fmt.Printf("[OK] [04_dex] Produced %d bytes classes.dex\n", st.Size())
	return nil
}

// PackageAPK implements Phase 06 (06_package.sh), packaging base resources via aapt/aapt2
// and injecting classes*.dex, staged assets, and stored .so jniLibs natively in Go.
func PackageAPK(unalignedAPK, manifestPath, resDir, androidJar, stageAssetsDir, dexPath, buildResDir, jniLibsDir string) error {
	if os.Getenv("ANDROID_DATA") == "" {
		_ = os.Setenv("ANDROID_DATA", "/data")
	}
	if err := os.MkdirAll(filepath.Dir(unalignedAPK), 0o755); err != nil {
		return err
	}

	fmt.Println("[*] [06_package] Packaging base resources into unaligned APK...")
	if aaptBin, lookErr := exec.LookPath("aapt"); lookErr == nil {
		args := []string{"package", "-f", "-M", manifestPath}
		if buildResDir != "" {
			if info, stErr := os.Stat(buildResDir); stErr == nil && info.IsDir() {
				args = append(args, "-S", buildResDir)
			}
		}
		args = append(args, "-S", resDir, "--auto-add-overlay", "-I", androidJar, "-F", unalignedAPK)
		if err := runCommandStream("", aaptBin, args...); err != nil {
			return fmt.Errorf("aapt package failed: %w", err)
		}
	} else if aapt2Bin, lookErr2 := exec.LookPath("aapt2"); lookErr2 == nil {
		flatDir, err := os.MkdirTemp("", "agy_aapt2_pkg_")
		if err != nil {
			return err
		}
		defer os.RemoveAll(flatDir)

		var flatArchives []string
		compileRes := func(dir, outZip string) error {
			if dir == "" {
				return nil
			}
			if info, stErr := os.Stat(dir); stErr != nil || !info.IsDir() {
				return nil
			}
			if cErr := runCommandStream("", aapt2Bin, "compile", "--dir", dir, "-o", outZip); cErr != nil {
				return cErr
			}
			flatArchives = append(flatArchives, outZip)
			return nil
		}
		if err := compileRes(resDir, filepath.Join(flatDir, "main_res.zip")); err != nil {
			return err
		}
		if err := compileRes(buildResDir, filepath.Join(flatDir, "gen_res.zip")); err != nil {
			return err
		}
		linkArgs := []string{"link", "-o", unalignedAPK, "-I", androidJar, "--manifest", manifestPath, "--auto-add-overlay"}
		for _, z := range flatArchives {
			linkArgs = append(linkArgs, "-R", z)
		}
		if err := runCommandStream("", aapt2Bin, linkArgs...); err != nil {
			return fmt.Errorf("aapt2 link failed: %w", err)
		}
	} else {
		return errors.New("missing required build tool: aapt (or aapt2)")
	}

	fmt.Println("[*] [06_package] Injecting classes.dex and assets into APK...")
	if err := InjectAPKEntries(unalignedAPK, dexPath, stageAssetsDir, jniLibsDir); err != nil {
		return err
	}
	if st, err := os.Stat(unalignedAPK); err == nil {
		fmt.Printf("[OK] [06_package] Created %d bytes unaligned.apk\n", st.Size())
	}
	return nil
}

// InjectAPKEntries copies all existing entries in apkPath verbatim and appends
// classes*.dex, staged assets (storing already-compressed extensions), and stored
// jniLibs/**/*.so entries.
func InjectAPKEntries(apkPath, dexPath, stageAssetsDir, jniLibsDir string) error {
	zr, err := zip.OpenReader(apkPath)
	if err != nil {
		return fmt.Errorf("open base apk %s: %w", apkPath, err)
	}

	outF, err := os.CreateTemp(filepath.Dir(apkPath), ".pkg_tmp_*")
	if err != nil {
		zr.Close()
		return err
	}
	tmpAPK := outF.Name()
	zw := zip.NewWriter(outF)

	fail := func(retErr error) error {
		zw.Close()
		outF.Close()
		zr.Close()
		_ = os.Remove(tmpAPK)
		return retErr
	}

	for _, f := range zr.File {
		if err := zw.Copy(f); err != nil {
			return fail(fmt.Errorf("copy base zip entry %s: %w", f.Name, err))
		}
	}

	addFile := func(diskPath, arcName string, method uint16) error {
		info, stErr := os.Stat(diskPath)
		if stErr != nil {
			return stErr
		}
		hdr, hErr := zip.FileInfoHeader(info)
		if hErr != nil {
			return hErr
		}
		hdr.Name = filepath.ToSlash(arcName)
		hdr.Method = method
		w, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			return cErr
		}
		inF, oErr := os.Open(diskPath)
		if oErr != nil {
			return oErr
		}
		_, cpErr := io.Copy(w, inF)
		inF.Close()
		return cpErr
	}

	// Add primary classes.dex + any additional multidex classesN.dex siblings.
	if err := addFile(dexPath, "classes.dex", zip.Deflate); err != nil {
		return fail(fmt.Errorf("inject classes.dex: %w", err))
	}
	dexDir := filepath.Dir(dexPath)
	if extraDex, gErr := filepath.Glob(filepath.Join(dexDir, "classes*.dex")); gErr == nil {
		sort.Strings(extraDex)
		for _, ed := range extraDex {
			base := filepath.Base(ed)
			if base == "classes.dex" {
				continue
			}
			if err := addFile(ed, base, zip.Deflate); err != nil {
				return fail(fmt.Errorf("inject %s: %w", base, err))
			}
		}
	}

	// Add staged assets (assets/**)
	if stageAssetsDir != "" {
		if info, stErr := os.Stat(stageAssetsDir); stErr == nil && info.IsDir() {
			stagingParent := filepath.Dir(filepath.Clean(stageAssetsDir))
			var assetPaths []string
			wErr := filepath.WalkDir(stageAssetsDir, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if !d.IsDir() {
					assetPaths = append(assetPaths, p)
				}
				return nil
			})
			if wErr != nil {
				return fail(wErr)
			}
			sort.Strings(assetPaths)
			for _, full := range assetPaths {
				rel, rErr := filepath.Rel(stagingParent, full)
				if rErr != nil {
					return fail(rErr)
				}
				ext := strings.ToLower(filepath.Ext(full))
				method := zip.Deflate
				if storedAssetExts[ext] {
					method = zip.Store
				}
				if err := addFile(full, filepath.ToSlash(rel), method); err != nil {
					return fail(fmt.Errorf("inject asset %s: %w", rel, err))
				}
			}
		}
	}

	// Add jniLibs/**/*.so stored uncompressed (aligned to 16 KiB in Phase 07)
	if jniLibsDir != "" {
		if info, stErr := os.Stat(jniLibsDir); stErr == nil && info.IsDir() {
			var soPaths []string
			wErr := filepath.WalkDir(jniLibsDir, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if !d.IsDir() && strings.HasSuffix(d.Name(), ".so") {
					soPaths = append(soPaths, p)
				}
				return nil
			})
			if wErr != nil {
				return fail(wErr)
			}
			sort.Strings(soPaths)
			for _, full := range soPaths {
				rel, rErr := filepath.Rel(jniLibsDir, full)
				if rErr != nil {
					return fail(rErr)
				}
				arcName := "lib/" + filepath.ToSlash(rel)
				if err := addFile(full, arcName, zip.Store); err != nil {
					return fail(fmt.Errorf("inject jniLib %s: %w", arcName, err))
				}
			}
		}
	}

	if err := zw.Close(); err != nil {
		outF.Close()
		zr.Close()
		_ = os.Remove(tmpAPK)
		return err
	}
	if err := outF.Close(); err != nil {
		zr.Close()
		_ = os.Remove(tmpAPK)
		return err
	}
	zr.Close()

	if err := os.Rename(tmpAPK, apkPath); err != nil {
		_ = os.Remove(tmpAPK)
		return fmt.Errorf("replace apk %s: %w", apkPath, err)
	}
	return nil
}

// SignOptions configures Phase 08 APK signing (08_sign.sh port).
type SignOptions struct {
	Mode           string // "", "release", or "dev"
	AlignedAPK     string
	OutAPK         string
	Keystore       string
	KeyAlias       string
	KeyPass        string
	StorePass      string
	ExpectedSHA256 string
	ToolsDir       string
}

// VerifyOptions configures Phase 09 APK verification (09_verify.sh port).
type VerifyOptions struct {
	Mode           string // "", "release", or "dev"
	APKPath        string
	MinSDK         string
	ExpectedSHA256 string
}

// ResolveSignMode implements V13 signing/verification mode resolution:
// explicit flag -> AGY_SIGN_MODE -> release enforcement env -> default dev.
func ResolveSignMode(explicitMode string) (string, string, error) {
	if explicitMode != "" {
		if explicitMode != "release" && explicitMode != "dev" {
			return "", "", fmt.Errorf("sign mode must be 'release' or 'dev' (got %q)", explicitMode)
		}
		return explicitMode, "--" + explicitMode, nil
	}
	switch envMode := os.Getenv("AGY_SIGN_MODE"); envMode {
	case "release":
		return "release", "AGY_SIGN_MODE=release", nil
	case "dev":
		return "dev", "AGY_SIGN_MODE=dev", nil
	case "":
	default:
		return "", "", fmt.Errorf("AGY_SIGN_MODE must be 'release' or 'dev' (got %q)", envMode)
	}
	if os.Getenv("AGY_REQUIRE_RELEASE_KEYSTORE") == "1" || os.Getenv("AGY_EXPECTED_CERT_SHA256") != "" {
		return "release", "release enforcement requested via env", nil
	}
	return "dev", "default (no release enforcement requested)", nil
}

// ValidateReleaseSignPolicy enforces fail-closed release signing rules before
// invoking apksigner (exported for direct unit testing).
func ValidateReleaseSignPolicy(mode, keystore, keyAlias, keyPass, storePass, expectedSHA256, toolsDir string) error {
	requireRelease := mode == "release" || os.Getenv("AGY_REQUIRE_RELEASE_KEYSTORE") == "1"
	if _, err := os.Stat(keystore); err != nil {
		return fmt.Errorf("keystore not found: %s", keystore)
	}
	ksBase := filepath.Base(keystore)
	if requireRelease {
		if strings.EqualFold(ksBase, "debug.keystore") || keyAlias == "androiddebugkey" || storePass == "android" || keyPass == "android" {
			return errors.New("AGY_REQUIRE_RELEASE_KEYSTORE=1 forbids signing with debug.keystore/default credentials")
		}
		if toolsDir != "" {
			toolsDebugKS := filepath.Join(toolsDir, "debug.keystore")
			if _, stErr := os.Stat(toolsDebugKS); stErr == nil {
				absToolsKS, err1 := filepath.Abs(toolsDebugKS)
				absKS, err2 := filepath.Abs(keystore)
				if err1 == nil && err2 == nil {
					if eval1, e1 := filepath.EvalSymlinks(absToolsKS); e1 == nil {
						absToolsKS = eval1
					}
					if eval2, e2 := filepath.EvalSymlinks(absKS); e2 == nil {
						absKS = eval2
					}
					if samePath(absKS, absToolsKS) {
						return fmt.Errorf("release signing must not use the git-tracked debug keystore (%s)", absToolsKS)
					}
				}
			}
		}
	}
	if requireRelease && expectedSHA256 == "" {
		return errors.New("release signing requires AGY_EXPECTED_CERT_SHA256 (pinned signing certificate SHA-256)")
	}
	return nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func normalizeCertSHA256(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
}

func extractCertSHA256(apksignerBin, apkPath string) (string, error) {
	cmd := exec.Command(apksignerBin, "verify", "--print-certs", apkPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("apksigner verify --print-certs failed: %w\n%s", err, string(out))
	}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "certificate SHA-256 digest:") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				return strings.ToLower(fields[len(fields)-1]), nil
			}
		}
	}
	return "", fmt.Errorf("unable to read the signing certificate SHA-256 from %s", apkPath)
}

// SignAPK implements Phase 08 (08_sign.sh): v2/v3-only signing, env-only passwords,
// and fail-closed release keystore & pinned certificate SHA-256 enforcement.
func SignAPK(opts SignOptions) error {
	DiscoverHostEnv()
	mode, modeSource, err := ResolveSignMode(opts.Mode)
	if err != nil {
		return err
	}

	keystore := opts.Keystore
	if keystore == "" {
		keystore = os.Getenv("AGY_KEYSTORE_PATH")
	}
	if keystore == "" && opts.ToolsDir != "" {
		keystore = filepath.Join(opts.ToolsDir, "debug.keystore")
	}
	keyAlias := opts.KeyAlias
	if keyAlias == "" {
		keyAlias = os.Getenv("AGY_KEY_ALIAS")
	}
	if keyAlias == "" {
		keyAlias = "androiddebugkey"
	}
	keyPass := opts.KeyPass
	if keyPass == "" {
		keyPass = os.Getenv("AGY_KEY_PASS")
	}
	if keyPass == "" {
		keyPass = "android"
	}
	storePass := opts.StorePass
	if storePass == "" {
		storePass = os.Getenv("AGY_STORE_PASS")
	}
	if storePass == "" {
		storePass = "android"
	}
	expectedSHA := opts.ExpectedSHA256
	if expectedSHA == "" {
		expectedSHA = os.Getenv("AGY_EXPECTED_CERT_SHA256")
	}

	if mode != "release" {
		fmt.Fprintf(os.Stderr, "[WARN] [08_sign] dev signing mode (%s): release keystore enforcement is disabled.\n", modeSource)
	}

	if err := ValidateReleaseSignPolicy(mode, keystore, keyAlias, keyPass, storePass, expectedSHA, opts.ToolsDir); err != nil {
		return err
	}

	apksignerBin, err := exec.LookPath("apksigner")
	if err != nil {
		return fmt.Errorf("apksigner not found in PATH: %w", err)
	}

	fmt.Printf("[*] [08_sign] Signing APK with %s (alias=%s, mode=%s, v2/v3 only)...\n", filepath.Base(keystore), keyAlias, mode)
	if err := os.MkdirAll(filepath.Dir(opts.OutAPK), 0o755); err != nil {
		return err
	}

	// Pass passwords strictly via environment variables (never argv / cmdline).
	envMap := environMap()
	envMap["AGY_SIGN_STORE_PASS"] = storePass
	envMap["AGY_SIGN_KEY_PASS"] = keyPass

	cmd := exec.Command(
		apksignerBin, "sign",
		"--v1-signing-enabled", "false",
		"--v2-signing-enabled", "true",
		"--v3-signing-enabled", "true",
		"--ks", keystore,
		"--ks-key-alias", keyAlias,
		"--ks-pass", "env:AGY_SIGN_STORE_PASS",
		"--key-pass", "env:AGY_SIGN_KEY_PASS",
		"--out", opts.OutAPK,
		opts.AlignedAPK,
	)
	cmd.Env = mapToEnviron(envMap)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("apksigner sign failed: %w", err)
	}

	if expectedSHA != "" {
		actualSHA, err := extractCertSHA256(apksignerBin, opts.OutAPK)
		if err != nil {
			_ = os.Remove(opts.OutAPK)
			_ = os.Remove(opts.OutAPK + ".idsig")
			return err
		}
		expectedNorm := normalizeCertSHA256(expectedSHA)
		if actualSHA != expectedNorm {
			_ = os.Remove(opts.OutAPK)
			_ = os.Remove(opts.OutAPK + ".idsig")
			return fmt.Errorf("signed APK cert SHA-256 mismatch (got %q, expected %q)", actualSHA, expectedNorm)
		}
		fmt.Printf("[OK] [08_sign] Verified signing cert SHA-256: %s\n", actualSHA)
	}

	if st, err := os.Stat(opts.OutAPK); err == nil {
		fmt.Printf("[OK] [08_sign] Signed APK created: %s (%d bytes)\n", opts.OutAPK, st.Size())
	}
	return nil
}

// AssertApksignerSchemes verifies that apksigner --verbose output proves
// v1=false, v2=true, and v3=true (fail-closed).
func AssertApksignerSchemes(verifyOut string) error {
	required := []struct {
		label    string
		pattern  string
		expected string
	}{
		{"v1", "Verified using v1 scheme (JAR signing):", "false"},
		{"v2", "Verified using v2 scheme (APK Signature Scheme v2):", "true"},
		{"v3", "Verified using v3 scheme (APK Signature Scheme v3):", "true"},
	}

	lines := strings.Split(verifyOut, "\n")
	for _, req := range required {
		matchedLine := ""
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if strings.Contains(l, req.pattern) {
				matchedLine = l
				break
			}
		}
		if matchedLine == "" {
			return fmt.Errorf("apksigner output is missing the %s scheme line; cannot assert the signature scheme", req.label)
		}
		if !strings.HasSuffix(matchedLine, ": "+req.expected) {
			return fmt.Errorf("expected %s scheme = %s, got %q", req.label, req.expected, matchedLine)
		}
	}
	return nil
}

// VerifyAPK implements Phase 09 (09_verify.sh): verifies APK signature integrity,
// and in release mode asserts v1=false, v2=true, v3=true, min-sdk-version, and
// pinned signing certificate SHA-256.
func VerifyAPK(opts VerifyOptions) error {
	DiscoverHostEnv()
	mode, modeSource, err := ResolveSignMode(opts.Mode)
	if err != nil {
		return err
	}
	if _, err := os.Stat(opts.APKPath); err != nil {
		return fmt.Errorf("APK not found: %s", opts.APKPath)
	}

	minSDK := opts.MinSDK
	if minSDK == "" {
		minSDK = os.Getenv("AGY_MIN_SDK_VERSION")
	}
	if minSDK == "" {
		minSDK = "24"
	}
	expectedSHA := opts.ExpectedSHA256
	if expectedSHA == "" {
		expectedSHA = os.Getenv("AGY_EXPECTED_CERT_SHA256")
	}

	apksignerBin, err := exec.LookPath("apksigner")
	if err != nil {
		return fmt.Errorf("apksigner not found in PATH: %w", err)
	}

	fmt.Printf("[*] [09_verify] Verifying APK signature (mode=%s)...\n", mode)
	if mode != "release" {
		fmt.Fprintf(os.Stderr, "[WARN] [09_verify] dev verify mode (%s): signature scheme/cert assertions are disabled.\n", modeSource)
		if err := runCommandStream("", apksignerBin, "verify", "--verbose", opts.APKPath); err != nil {
			return fmt.Errorf("apksigner verify failed: %w", err)
		}
		if expectedSHA != "" {
			actualSHA, err := extractCertSHA256(apksignerBin, opts.APKPath)
			if err != nil {
				return err
			}
			expectedNorm := normalizeCertSHA256(expectedSHA)
			if actualSHA != expectedNorm {
				return fmt.Errorf("APK cert SHA-256 mismatch (got %q, expected %q)", actualSHA, expectedNorm)
			}
			fmt.Printf("[OK] [09_verify] Verified signing cert SHA-256: %s\n", actualSHA)
		}
		fmt.Printf("[SUCCESS] [09_verify] APK verification PASSED: %s\n", opts.APKPath)
		return nil
	}

	// Release mode: fail-closed assertions.
	if expectedSHA == "" {
		return errors.New("release verification requires AGY_EXPECTED_CERT_SHA256 (pinned signing certificate SHA-256)")
	}
	if !digitsOnlyRe.MatchString(minSDK) {
		return fmt.Errorf("AGY_MIN_SDK_VERSION must be an integer (got %q)", minSDK)
	}

	cmd := exec.Command(apksignerBin, "verify", "--verbose", "--min-sdk-version", minSDK, opts.APKPath)
	outBytes, err := cmd.CombinedOutput()
	verifyOut := string(outBytes)
	if err != nil {
		fmt.Fprintln(os.Stderr, verifyOut)
		return fmt.Errorf("apksigner verify failed for %s (min-sdk-version %s): %w", opts.APKPath, minSDK, err)
	}
	fmt.Print(verifyOut)

	if err := AssertApksignerSchemes(verifyOut); err != nil {
		return err
	}

	actualSHA, err := extractCertSHA256(apksignerBin, opts.APKPath)
	if err != nil {
		return err
	}
	expectedNorm := normalizeCertSHA256(expectedSHA)
	if actualSHA != expectedNorm {
		return fmt.Errorf("APK cert SHA-256 mismatch (got %q, expected %q)", actualSHA, expectedNorm)
	}

	fmt.Printf("[OK] [09_verify] v2/v3 asserted, min-sdk %s, cert SHA-256 %s\n", minSDK, actualSHA)
	fmt.Printf("[SUCCESS] [09_verify] APK verification PASSED: %s\n", opts.APKPath)
	return nil
}

// APKBuildOptions configures the master APK build orchestrator (build_apk.sh port).
type APKBuildOptions struct {
	ProjectRoot      string
	DevMode          bool
	NoBypass         bool
	CustomPrefix     string
	CustomOut        string
	UseGradle        bool
	ReleaseSign      bool
	SkipRust         bool
	BuildGoAndroid   bool
	AllowMissingNode bool
}

// ResolveAPKOutput resolves the output APK path and human-readable edition label
// matching build_apk.sh lines 86-107.
func ResolveAPKOutput(distDir string, devMode, noBypass bool, customPrefix, customOut string) (string, string) {
	basePrefix := customPrefix
	if basePrefix == "" {
		basePrefix = "paragrav"
	}
	if customOut != "" {
		return customOut, fmt.Sprintf("CUSTOM OUTPUT (%s)", customOut)
	}
	if devMode {
		if !noBypass {
			return filepath.Join(distDir, basePrefix+"-dev-region-bypass.apk"),
				"DEV EDITION WITH REGION BYPASS (com.paragrav.dev, port 45258, debuggable)"
		}
		return filepath.Join(distDir, basePrefix+"-dev.apk"),
			"DEV EDITION STANDARD (com.paragrav.dev, port 45258, debuggable, standard gates)"
	}
	if !noBypass {
		return filepath.Join(distDir, basePrefix+"-region-bypass.apk"),
			"RELEASE EDITION WITH REGION BYPASS (com.paragrav, port 45257, with account eligibility bypass)"
	}
	return filepath.Join(distDir, basePrefix+".apk"),
		"RELEASE EDITION STANDARD (com.paragrav, port 45257, original gates)"
}

// BuildAPK runs the full 9-phase APK pipeline (standalone or --gradle delegation).
func BuildAPK(opts APKBuildOptions) (string, error) {
	DiscoverHostEnv()

	projectRoot, err := ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		return "", err
	}
	buildDir := filepath.Join(projectRoot, "build")
	distDir := filepath.Join(projectRoot, "dist")
	appDir := filepath.Join(projectRoot, "app")
	toolsDir := filepath.Join(projectRoot, "tools")

	outAPK, editionLabel := ResolveAPKOutput(distDir, opts.DevMode, opts.NoBypass, opts.CustomPrefix, opts.CustomOut)

	fmt.Println(strings.Repeat("=", 60))
	fmt.Println("  PARAGRAV V2 APK BUILD PIPELINE")
	fmt.Printf("  %s\n", editionLabel)
	fmt.Println(strings.Repeat("=", 60))

	// Clean previous build directories
	fmt.Println("[*] Cleaning build directories...")
	for _, sub := range []string{"gen", "res", "obj", "dex", "staging", "unaligned.apk", "aligned.apk"} {
		_ = os.RemoveAll(filepath.Join(buildDir, sub))
	}
	for _, dir := range []string{
		filepath.Join(buildDir, "gen"),
		filepath.Join(buildDir, "res"),
		filepath.Join(buildDir, "obj"),
		filepath.Join(buildDir, "dex"),
		filepath.Join(buildDir, "staging"),
		distDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}

	// Phase 00: Native Rust Runtime
	if !opts.SkipRust {
		fmt.Println("\n>>> [0/8] Building Native Rust Runtime...")
		if err := BuildRust(RustBuildOptions{
			ProjectRoot:    projectRoot,
			BuildGoAndroid: opts.BuildGoAndroid,
		}); err != nil {
			return "", err
		}
	}

	signMode := ""
	if opts.ReleaseSign {
		signMode = "release"
	}

	if opts.UseGradle {
		return buildAPKGradle(projectRoot, buildDir, toolsDir, outAPK, signMode, opts)
	}

	// Phase 01: Config Generation
	fmt.Println("\n>>> [1/8] Generating Configs...")
	cfg, err := GenConfig(ConfigOptions{
		ProjectRoot: projectRoot,
		BuildDir:    buildDir,
		DevMode:     opts.DevMode,
		IgnoreEnv:   true,
	})
	if err != nil {
		return "", err
	}

	androidJar := filepath.Join(toolsDir, "android.jar")
	r8Jar := filepath.Join(toolsDir, "r8.jar")
	resDir := filepath.Join(appDir, "src", "main", "res")

	// Phase 02: Generate R.java
	fmt.Println("\n>>> [2/8] Generating R.java...")
	if err := GenerateRJava(
		filepath.Join(buildDir, "gen"),
		cfg.ManifestPath,
		resDir,
		androidJar,
		filepath.Join(buildDir, "res"),
	); err != nil {
		return "", err
	}

	// Phase 03: Compile Kotlin/Java Sources
	fmt.Println("\n>>> [3/8] Compiling Sources...")
	kotlinStdlibJar, err := CompileSources(
		projectRoot,
		buildDir,
		filepath.Join(buildDir, "obj"),
		filepath.Join(buildDir, "gen"),
		filepath.Join(appDir, "src", "main", "java"),
		filepath.Join(appDir, "src", "main", "kotlin"),
		androidJar,
	)
	if err != nil {
		return "", err
	}

	// Phase 04: D8 Dexing
	fmt.Println("\n>>> [4/8] Converting Bytecode to classes.dex (D8)...")
	minAPI, _ := strconv.Atoi(cfg.MinAPI)
	if minAPI <= 0 {
		minAPI = 24
	}
	if err := DexClasses(
		buildDir,
		filepath.Join(buildDir, "dex"),
		filepath.Join(buildDir, "obj"),
		r8Jar,
		androidJar,
		minAPI,
		kotlinStdlibJar,
	); err != nil {
		return "", err
	}

	// Phase 05: Stage Assets
	fmt.Println("\n>>> [5/8] Staging Runtime and Web Assets...")
	stagedAssetsDir, err := StageAssets(StageAssetsOptions{
		ProjectRoot:      projectRoot,
		StagingDir:       filepath.Join(buildDir, "staging"),
		NoBypass:         opts.NoBypass,
		AllowMissingNode: opts.AllowMissingNode,
	})
	if err != nil {
		return "", err
	}

	// Phase 06: Package Unaligned APK
	fmt.Println("\n>>> [6/8] Packaging Unaligned APK...")
	unalignedAPK := filepath.Join(buildDir, "unaligned.apk")
	if err := PackageAPK(
		unalignedAPK,
		cfg.ManifestPath,
		resDir,
		androidJar,
		stagedAssetsDir,
		filepath.Join(buildDir, "dex", "classes.dex"),
		filepath.Join(buildDir, "res"),
		filepath.Join(appDir, "src", "main", "jniLibs"),
	); err != nil {
		return "", err
	}

	// Phase 07: ZipAlign (4B + 16 KiB .so with mandatory proof)
	fmt.Println("\n>>> [7/8] ZipAligning APK...")
	alignedAPK := filepath.Join(buildDir, "aligned.apk")
	if err := AlignAPK(unalignedAPK, alignedAPK, DefaultAlignment); err != nil {
		return "", err
	}

	// Phase 08 & 09: Sign (v2/v3 only) and Verify APK
	fmt.Println("\n>>> [8/8] Signing and Verifying APK...")
	if err := SignAPK(SignOptions{
		Mode:       signMode,
		AlignedAPK: alignedAPK,
		OutAPK:     outAPK,
		ToolsDir:   toolsDir,
	}); err != nil {
		return "", err
	}
	if err := VerifyAPK(VerifyOptions{
		Mode:    signMode,
		APKPath: outAPK,
	}); err != nil {
		return "", err
	}

	if st, err := os.Stat(outAPK); err == nil {
		fmt.Println(strings.Repeat("=", 60))
		fmt.Println("  BUILD SUCCESSFUL! APK CREATED:")
		fmt.Printf("  %s (%d bytes)\n", outAPK, st.Size())
		fmt.Println(strings.Repeat("=", 60))
	}
	return outAPK, nil
}

// RestoreGradleCompressedAssets fixes AGP's mergeAssets behavior that automatically
// decompresses `.gz` files and strips their `.gz` extension (e.g. turning
// `assets/env/bootstrap/bootstrap.tar.gz` into `assets/env/bootstrap/bootstrap.tar`).
// It rewrites inAPK to outAPK, dropping any AGP-stripped counterparts and storing
// every pristine `.gz`/`.tgz` file from stageAssetsDir verbatim with zip.Store,
// matching InjectAPKEntries / 06_package.sh. Returns the count of restored entries.
func RestoreGradleCompressedAssets(inAPK, outAPK, stageAssetsDir string) (int, error) {
	if stageAssetsDir == "" {
		return 0, nil
	}
	info, err := os.Stat(stageAssetsDir)
	if err != nil || !info.IsDir() {
		return 0, nil
	}

	allStaged := make(map[string]bool)
	replaceMap := make(map[string]string)
	err = filepath.WalkDir(stageAssetsDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(stageAssetsDir, p)
		if rErr != nil {
			return rErr
		}
		arcName := "assets/" + filepath.ToSlash(rel)
		allStaged[arcName] = true
		ext := strings.ToLower(filepath.Ext(arcName))
		if ext == ".gz" || ext == ".tgz" {
			replaceMap[arcName] = p
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(replaceMap) == 0 {
		return 0, nil
	}

	dropSet := make(map[string]bool, len(replaceMap)*2)
	sortedArcs := make([]string, 0, len(replaceMap))
	for arcName := range replaceMap {
		sortedArcs = append(sortedArcs, arcName)
		dropSet[arcName] = true
		if strings.HasSuffix(strings.ToLower(arcName), ".gz") {
			stripped := arcName[:len(arcName)-3]
			// Only drop the AGP-ungzipped twin when no real uncompressed file of that name was staged.
			if !allStaged[stripped] {
				dropSet[stripped] = true
			}
		}
	}
	sort.Strings(sortedArcs)

	zr, err := zip.OpenReader(inAPK)
	if err != nil {
		return 0, fmt.Errorf("open gradle apk %s: %w", inAPK, err)
	}

	if err := os.MkdirAll(filepath.Dir(outAPK), 0o755); err != nil {
		zr.Close()
		return 0, err
	}
	outF, err := os.CreateTemp(filepath.Dir(outAPK), ".gzfix_tmp_*")
	if err != nil {
		zr.Close()
		return 0, err
	}
	tmpAPK := outF.Name()
	zw := zip.NewWriter(outF)

	fail := func(retErr error) (int, error) {
		zw.Close()
		outF.Close()
		zr.Close()
		_ = os.Remove(tmpAPK)
		return 0, retErr
	}

	for _, f := range zr.File {
		if dropSet[f.Name] {
			continue
		}
		if err := zw.Copy(f); err != nil {
			return fail(fmt.Errorf("copy apk entry %s: %w", f.Name, err))
		}
	}

	for _, arcName := range sortedArcs {
		diskPath := replaceMap[arcName]
		st, stErr := os.Stat(diskPath)
		if stErr != nil {
			return fail(stErr)
		}
		hdr, hErr := zip.FileInfoHeader(st)
		if hErr != nil {
			return fail(hErr)
		}
		hdr.Name = arcName
		hdr.Method = zip.Store
		w, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			return fail(cErr)
		}
		inF, oErr := os.Open(diskPath)
		if oErr != nil {
			return fail(oErr)
		}
		_, cpErr := io.Copy(w, inF)
		inF.Close()
		if cpErr != nil {
			return fail(fmt.Errorf("store compressed asset %s: %w", arcName, cpErr))
		}
	}

	if err := zw.Close(); err != nil {
		outF.Close()
		zr.Close()
		_ = os.Remove(tmpAPK)
		return 0, err
	}
	if err := outF.Close(); err != nil {
		zr.Close()
		_ = os.Remove(tmpAPK)
		return 0, err
	}
	if err := zr.Close(); err != nil {
		_ = os.Remove(tmpAPK)
		return 0, err
	}
	if err := os.Rename(tmpAPK, outAPK); err != nil {
		_ = os.Remove(tmpAPK)
		return 0, err
	}
	return len(sortedArcs), nil
}

func buildAPKGradle(projectRoot, buildDir, toolsDir, outAPK, signMode string, opts APKBuildOptions) (string, error) {
	// Stage assets first so app/build.gradle.kts picks up build/staging/assets.
	fmt.Println("\n>>> [Gradle 1/3] Staging Runtime and Web Assets...")
	stagedAssetsDir, err := StageAssets(StageAssetsOptions{
		ProjectRoot:      projectRoot,
		StagingDir:       filepath.Join(buildDir, "staging"),
		NoBypass:         opts.NoBypass,
		AllowMissingNode: opts.AllowMissingNode,
	})
	if err != nil {
		return "", err
	}

	gradlew := filepath.Join(projectRoot, "gradlew")
	if runtime.GOOS == "windows" {
		gradlew = filepath.Join(projectRoot, "gradlew.bat")
	}
	gradleBin := gradlew
	if _, err := os.Stat(gradleBin); err != nil {
		p, lookErr := exec.LookPath("gradle")
		if lookErr != nil {
			return "", fmt.Errorf("neither %s nor gradle found in PATH", gradlew)
		}
		gradleBin = p
	}

	task := ":app:assembleStandardRelease"
	apkGlob := filepath.Join(projectRoot, "app", "build", "outputs", "apk", "standard", "release", "*.apk")
	if opts.DevMode {
		task = ":app:assembleDevDebug"
		apkGlob = filepath.Join(projectRoot, "app", "build", "outputs", "apk", "dev", "debug", "*.apk")
	}

	fmt.Printf("\n>>> [Gradle 2/3] Running %s %s...\n", filepath.Base(gradleBin), task)
	if err := runCommandStream(projectRoot, gradleBin, task); err != nil {
		return "", fmt.Errorf("gradle build failed: %w", err)
	}

	matches, _ := filepath.Glob(apkGlob)
	sort.Strings(matches)
	if len(matches) == 0 {
		return "", fmt.Errorf("gradle did not produce an APK matching %s", apkGlob)
	}
	gradleAPK := matches[0]

	// AGP mergeAssets automatically ungzips .gz files and strips their .gz suffix
	// (e.g. bootstrap.tar.gz -> bootstrap.tar), breaking env manifest SHA-256 checks.
	// Restore every pristine staged .gz/.tgz asset verbatim with zip.Store before aligning.
	restoredAPK := filepath.Join(buildDir, "unaligned.apk")
	restoredCount, err := RestoreGradleCompressedAssets(gradleAPK, restoredAPK, stagedAssetsDir)
	if err != nil {
		return "", fmt.Errorf("restore compressed assets in gradle APK: %w", err)
	}
	if restoredCount > 0 {
		fmt.Printf("  [OK] Restored %d pristine .gz/.tgz asset(s) (zip.Store) after AGP mergeAssets.\n", restoredCount)
		gradleAPK = restoredAPK
	}

	// Align with 16 KiB .so proof, re-sign v2/v3 only, and verify fail-closed.
	fmt.Println("\n>>> [Gradle 3/3] Aligning (16 KiB .so), Signing (v2/v3), and Verifying...")
	alignedAPK := filepath.Join(buildDir, "aligned.apk")
	if err := AlignAPK(gradleAPK, alignedAPK, DefaultAlignment); err != nil {
		return "", err
	}
	if err := SignAPK(SignOptions{
		Mode:       signMode,
		AlignedAPK: alignedAPK,
		OutAPK:     outAPK,
		ToolsDir:   toolsDir,
	}); err != nil {
		return "", err
	}
	if err := VerifyAPK(VerifyOptions{
		Mode:    signMode,
		APKPath: outAPK,
	}); err != nil {
		return "", err
	}

	if st, err := os.Stat(outAPK); err == nil {
		fmt.Println(strings.Repeat("=", 60))
		fmt.Println("  GRADLE BUILD SUCCESSFUL! APK CREATED:")
		fmt.Printf("  %s (%d bytes)\n", outAPK, st.Size())
		fmt.Println(strings.Repeat("=", 60))
	}
	return outAPK, nil
}

func runCommandStream(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

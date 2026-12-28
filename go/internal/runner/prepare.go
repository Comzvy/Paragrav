package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	TargetSHAFull       = "f7bd4d5eae1c4b2f25a1e441fd425eff8efd23ba3645fb0736755904514f8c05"
	TargetSHANoBypass   = "30942427847660e09fde55c0d341e979090f7b85907e935d47dc87c24352b105"
	DefaultRuntimeDest  = "/data/user/0/com.paragrav/files/standalone_runtime"
	runtimeManifestName = "manifest.json"
)

// PrepareOptions configures standalone runtime assembly.
type PrepareOptions struct {
	DestRuntimeDir string
	NoBypass       bool
	CoreDir        string
	ProjectRoot    string
	CoreKitBin     string
	PatcherBin     string
}

type checksumsSpec struct {
	Binary struct {
		Filename string `json:"filename"`
		SHA256   string `json:"sha256"`
		Size     *int64 `json:"size"`
	} `json:"binary"`
}

// SHA256File computes lowercase hex SHA-256 of path using a 1 MiB streaming buffer.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1024*1024)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyPristineBinary validates size and SHA-256 of stagedBin against modules/core/spec/checksums.json.
func VerifyPristineBinary(stagedBin, checksumsPath string) (string, error) {
	raw, err := os.ReadFile(checksumsPath)
	if err != nil {
		return "", fmt.Errorf("pristine checksum spec not found: %s: %w", checksumsPath, err)
	}
	var spec checksumsSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return "", fmt.Errorf("invalid checksum spec %s: %w", checksumsPath, err)
	}
	if strings.TrimSpace(spec.Binary.SHA256) == "" {
		return "", fmt.Errorf("invalid checksum spec (missing binary.sha256): %s", checksumsPath)
	}
	info, err := os.Stat(stagedBin)
	if err != nil {
		return "", err
	}
	if spec.Binary.Size != nil && info.Size() != *spec.Binary.Size {
		return "", fmt.Errorf("pristine core size mismatch: expected %d bytes, got %d bytes", *spec.Binary.Size, info.Size())
	}
	expected := strings.ToLower(strings.TrimSpace(spec.Binary.SHA256))
	actual, err := SHA256File(stagedBin)
	if err != nil {
		return "", err
	}
	if actual != expected {
		return "", fmt.Errorf("pristine core SHA-256 mismatch: expected %s, got %s", expected, actual)
	}
	return actual, nil
}

// AtomicCacheWrite copies srcPath to dstPath atomically with fsync.
func AtomicCacheWrite(srcPath, dstPath string) error {
	absDst, err := filepath.Abs(dstPath)
	if err != nil {
		return err
	}
	dstDir := filepath.Dir(absDst)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tmpF, err := os.CreateTemp(dstDir, ".cache_tmp_*")
	if err != nil {
		return err
	}
	tmpPath := tmpF.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	srcF, err := os.Open(srcPath)
	if err != nil {
		_ = tmpF.Close()
		return err
	}
	buf := make([]byte, 1024*1024)
	_, copyErr := io.CopyBuffer(tmpF, srcF, buf)
	_ = srcF.Close()
	if copyErr != nil {
		_ = tmpF.Close()
		return copyErr
	}
	if err := tmpF.Sync(); err != nil {
		_ = tmpF.Close()
		return err
	}
	if err := tmpF.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, absDst); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func copyFile(src, dst string) error {
	inF, err := os.Open(src)
	if err != nil {
		return err
	}
	defer inF.Close()
	outF, err := os.Create(dst)
	if err != nil {
		return err
	}
	buf := make([]byte, 1024*1024)
	_, err = io.CopyBuffer(outF, inF, buf)
	cerr := outF.Close()
	if err != nil {
		return err
	}
	return cerr
}

// FindRustTool locates agy-core-kit or agy-patcher across env overrides, workspace release builds, overlay, and PATH.
func FindRustTool(projectRoot, name, envVar string) (string, error) {
	if envVar != "" {
		if v := strings.TrimSpace(os.Getenv(envVar)); v != "" {
			if info, err := os.Stat(v); err == nil && !info.IsDir() {
				return v, nil
			}
		}
	}
	exeName := name
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	var candidates []string
	if projectRoot != "" {
		candidates = append(candidates,
			filepath.Join(projectRoot, "go", "bin", exeName),
			filepath.Join(projectRoot, "rust", "target", "release", exeName),
			filepath.Join(projectRoot, "rust", "target", "debug", exeName),
		)
		// env/overlay/bin contains prebuilt Android ARM64 binaries; only consider them on Linux/Android ARM64 hosts.
		if runtime.GOARCH == "arm64" && (runtime.GOOS == "linux" || runtime.GOOS == "android") {
			candidates = append(candidates, filepath.Join(projectRoot, "env", "overlay", "bin", name))
		}
	}
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		candidates = append(candidates, filepath.Join(prefix, "bin", exeName))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("required Rust CLI %q not found (build rust workspace or set %s)", name, envVar)
}

func resolveCacheDir() string {
	if v := strings.TrimSpace(os.Getenv("AGY_CACHE_DIR")); v != "" {
		return v
	}
	for _, base := range []string{"/data/user/0/com.paragrav.dev", "/data/user/0/com.paragrav"} {
		if info, err := os.Stat(base); err == nil && info.IsDir() {
			cache := filepath.Join(base, "cache")
			if err := os.MkdirAll(cache, 0o755); err == nil {
				return cache
			}
		}
	}
	return filepath.Join(os.TempDir(), "agy_cache")
}

// PrepareRuntime extracts, verifies, patches (via Rust agy-patcher), assembles, and verifies (via Rust agy-core-kit) a runtime tree.
func PrepareRuntime(opts PrepareOptions, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	noBypass := opts.NoBypass || os.Getenv("NO_BYPASS") == "1" || os.Getenv("SKIP_GATES") == "1"
	dest := opts.DestRuntimeDir
	if dest == "" {
		dest = DefaultRuntimeDest
	}
	dest, _ = filepath.Abs(dest)
	if err := assertReplaceableRuntimeDest(dest); err != nil {
		return err
	}

	projectRoot := opts.ProjectRoot
	if projectRoot == "" {
		projectRoot = detectProjectRoot()
	}
	coreDir := opts.CoreDir
	if coreDir == "" {
		coreDir = filepath.Join(projectRoot, "modules", "core")
	}
	coreDir, _ = filepath.Abs(coreDir)

	coreKit := opts.CoreKitBin
	if coreKit == "" {
		var err error
		coreKit, err = FindRustTool(projectRoot, "agy-core-kit", "AGY_CORE_KIT_BIN")
		if err != nil {
			return err
		}
	}
	patcher := opts.PatcherBin
	if patcher == "" {
		var err error
		patcher, err = FindRustTool(projectRoot, "agy-patcher", "AGY_PATCHER_BIN")
		if err != nil {
			return err
		}
	}

	modeLabel := "[WITH BYPASS]"
	if noBypass {
		modeLabel = "[NO BYPASS]"
	}
	fmt.Fprintln(stdout, strings.Repeat("=", 60))
	fmt.Fprintf(stdout, "  PREPARING NEW MODULAR RUNTIME %s\n", modeLabel)
	fmt.Fprintln(stdout, strings.Repeat("=", 60))

	archivePath := filepath.Join(coreDir, "pristine", "language_server.tar.gz")
	checksumsPath := filepath.Join(coreDir, "spec", "checksums.json")

	tmpDir, err := os.MkdirTemp("", "agy_staging_*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	cacheDir := resolveCacheDir()
	_ = os.MkdirAll(cacheDir, 0o755)
	targetSHA := TargetSHAFull
	cachePrefix := "language_server_patched_"
	if noBypass {
		targetSHA = TargetSHANoBypass
		cachePrefix = "language_server_patched_nobypass_"
	}
	cachedPatched := filepath.Join(cacheDir, cachePrefix+targetSHA[:8])
	stagedBin := filepath.Join(tmpDir, "language_server")

	cacheValid := false
	if info, err := os.Stat(cachedPatched); err == nil && !info.IsDir() {
		if cachedSHA, err := SHA256File(cachedPatched); err == nil && cachedSHA == strings.ToLower(targetSHA) {
			cacheValid = true
			fmt.Fprintf(stdout, "\n[1-2/4] Reusing cached patched core (SHA-256 verified: %s...)...\n", targetSHA[:8])
			if err := copyFile(cachedPatched, stagedBin); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(stdout, "\n[!] Cached core SHA mismatch; re-patching...\n")
		}
	}

	if !cacheValid {
		fmt.Fprintln(stdout, "\n[1/4] Extracting and verifying pristine core archive...")
		if err := runSubCmd(coreKit, []string{"unpack", archivePath, stagedBin}, stdout, stderr); err != nil {
			return fmt.Errorf("agy-core-kit unpack failed: %w", err)
		}
		pristineSHA, err := VerifyPristineBinary(stagedBin, checksumsPath)
		if err != nil {
			return err
		}
		if err := runSubCmd(coreKit, []string{"validate", stagedBin, "--checksums", checksumsPath}, stdout, stderr); err != nil {
			return fmt.Errorf("agy-core-kit validate failed: %w", err)
		}
		var stagedSize int64
		if info, statErr := os.Stat(stagedBin); statErr == nil {
			stagedSize = info.Size()
		}
		fmt.Fprintf(stdout, "  [OK] Extracted & verified pristine SHA-256: %s... (%d bytes)\n", shortPrefix(pristineSHA, 12), stagedSize)

		fmt.Fprintf(stdout, "\n[2/4] Applying Rust agy-patcher pipeline (skip_gates=%v)...\n", noBypass)
		patchArgs := []string{stagedBin}
		if noBypass {
			patchArgs = append(patchArgs, "--skip-gates")
		}
		if err := runSubCmd(patcher, patchArgs, stdout, stderr); err != nil {
			return fmt.Errorf("agy-patcher failed: %w", err)
		}

		patchedSHA, err := SHA256File(stagedBin)
		if err != nil {
			return err
		}
		if patchedSHA != strings.ToLower(targetSHA) {
			return fmt.Errorf("patched core SHA-256 mismatch: expected %s, got %s", targetSHA, patchedSHA)
		}
		fmt.Fprintf(stdout, "  [OK] Patches applied and target SHA-256 verified (%s...).\n", shortPrefix(patchedSHA, 12))
		if err := AtomicCacheWrite(stagedBin, cachedPatched); err != nil {
			fmt.Fprintf(stderr, "  [WARN] Could not populate patched core cache (%s): %v\n", cachedPatched, err)
		}
	}

	fmt.Fprintf(stdout, "\n[3/4] Assembling runtime assets -> %s...\n", dest)
	if err := replaceRuntimeDest(dest); err != nil {
		return err
	}
	if err := runSubCmd(coreKit, []string{"assemble", "--core-bin", stagedBin, "--module-root", coreDir, "--out-dir", dest}, stdout, stderr); err != nil {
		return fmt.Errorf("agy-core-kit assemble failed: %w", err)
	}

	fmt.Fprintln(stdout, "\n[4/4] Verifying destination integrity...")
	manifestPath := filepath.Join(dest, "manifest.json")
	if err := runSubCmd(coreKit, []string{"verify", manifestPath, dest}, stdout, stderr); err != nil {
		return fmt.Errorf("manifest verification failed on assembled runtime: %w", err)
	}
	fmt.Fprintln(stdout, "  [OK] Cryptographic manifest verified 100% byte-for-byte.")

	fmt.Fprintln(stdout, "\n"+strings.Repeat("=", 60))
	if noBypass {
		fmt.Fprintln(stdout, "  RUNTIME PREPARED AND READY FOR EXECUTION! [NO BYPASS]")
	} else {
		fmt.Fprintln(stdout, "  RUNTIME PREPARED AND READY FOR EXECUTION!")
	}
	fmt.Fprintln(stdout, strings.Repeat("=", 60)+"\n")
	return nil
}

// assertReplaceableRuntimeDest allows a missing path, an empty directory, or a
// directory that already looks like a Paragrav runtime (schema-1 manifest.json).
func assertReplaceableRuntimeDest(dest string) error {
	if strings.TrimSpace(dest) == "" {
		return fmt.Errorf("runtime destination is empty")
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	clean := filepath.Clean(abs)
	if isFilesystemRoot(clean) {
		return fmt.Errorf("refusing to replace filesystem root %s", clean)
	}
	info, err := os.Lstat(clean)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to replace symlink destination %s", clean)
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to replace %s: destination is not a directory", clean)
	}
	entries, err := os.ReadDir(clean)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if isMarkedRuntimeDir(clean) {
		return nil
	}
	return fmt.Errorf("refusing to delete %s: destination is not an empty folder or a marked runtime directory", clean)
}

func isFilesystemRoot(path string) bool {
	clean := filepath.Clean(path)
	if clean == string(filepath.Separator) {
		return true
	}
	vol := filepath.VolumeName(clean)
	return vol != "" && (clean == vol || clean == vol+string(filepath.Separator))
}

func isMarkedRuntimeDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, runtimeManifestName))
	if err != nil {
		return false
	}
	var manifest struct {
		Schema int               `json:"schema"`
		Files  map[string]string `json:"files"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return false
	}
	return manifest.Schema >= 1 && manifest.Files != nil
}

func replaceRuntimeDest(dest string) error {
	if err := assertReplaceableRuntimeDest(dest); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		return fmt.Errorf("could not clear runtime destination %s: %w", dest, err)
	}
	return nil
}

func shortPrefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func runSubCmd(bin string, args []string, stdout, stderr io.Writer) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

func detectProjectRoot() string {
	if v := strings.TrimSpace(os.Getenv("PROJECT_ROOT")); v != "" {
		return v
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	cur := cwd
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(cur, "config", "app.env")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return cwd
}

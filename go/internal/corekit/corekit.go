package corekit

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"

	"agy/internal/agycommon"
)

const (
	// Version matches the legacy Rust crate version.
	Version = "1.0.0"

	DefaultBinaryName     = "language_server"
	ManifestSchemaVersion = 1

	TypeNotFound = "not_found"
	TypeTarGz    = "tar_gz"
	TypeELF      = "elf"
	TypeUnknown  = "unknown"

	maxDecompressedBytes = 4 * 1024 * 1024 * 1024 // 4 GiB
	maxWalkDepth         = 64
)

var (
	extractTmpSeq uint64

	browserDelegates = [][2]string{
		{"chrome.sh", "chrome"},
		{"chromium.sh", "chromium"},
		{"gnome_open.sh", "gnome-open"},
		{"google_chrome.sh", "google-chrome"},
		{"open.sh", "open"},
		{"sensible_browser.sh", "sensible-browser"},
		{"x_www_browser.sh", "x-www-browser"},
	}
)

const xdgDelegateFallback = "#!/system/bin/sh\nexec \"$(dirname \"$0\")/xdg-open\" \"$@\"\n"

// DetectType inspects leading magic bytes of filePath.
func DetectType(filePath string) string {
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() {
		return TypeNotFound
	}
	f, err := os.Open(filePath)
	if err != nil {
		return TypeNotFound
	}
	defer f.Close()
	var magic [4]byte
	n, err := io.ReadFull(f, magic[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return TypeUnknown
	}
	if n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		return TypeTarGz
	}
	if n >= 4 && string(magic[:4]) == "\x7fELF" {
		return TypeELF
	}
	return TypeUnknown
}

// MakeExecutable adds POSIX read/execute bits (| 0555).
func MakeExecutable(filePath string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	return os.Chmod(filePath, info.Mode().Perm()|0o555)
}

// MakeReadable adds POSIX read bits (| 0444).
func MakeReadable(filePath string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	return os.Chmod(filePath, info.Mode().Perm()|0o444)
}

type boundedReader struct {
	r     io.Reader
	read  uint64
	limit uint64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.read += uint64(n)
		if b.read > b.limit {
			return n, errors.New("decompressed archive exceeds safety cap")
		}
	}
	return n, err
}

func reserveSiblingTemp(destPath string) (string, *os.File, error) {
	dir := filepath.Dir(destPath)
	pid := os.Getpid()
	for i := 0; i < 64; i++ {
		seq := atomic.AddUint64(&extractTmpSeq, 1) - 1
		cand := filepath.Join(dir, fmt.Sprintf(".agy_extract.%d.%d.tmp", pid, seq))
		f, err := os.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return cand, f, nil
		}
		if os.IsExist(err) {
			continue
		}
		return "", nil, err
	}
	return "", nil, errors.New("failed to allocate unique extraction temp file")
}

// ExtractCore extracts binaryName from a .tar.gz archive or copies a raw ELF file.
func ExtractCore(srcPath, destPath, binaryName string) (bool, error) {
	if _, err := os.Stat(srcPath); err != nil {
		return false, fmt.Errorf("source file not found: %s", srcPath)
	}
	if parent := filepath.Dir(destPath); parent != "" && parent != "." {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return false, err
		}
	}
	kind := DetectType(srcPath)
	switch kind {
	case TypeTarGz:
		tmpPath, out, err := reserveSiblingTemp(destPath)
		if err != nil {
			return false, err
		}
		cleanup := func() {
			_ = out.Close()
			_ = os.Remove(tmpPath)
		}
		f, err := os.Open(srcPath)
		if err != nil {
			cleanup()
			return false, err
		}
		defer f.Close()
		gzr, err := gzip.NewReader(bufio.NewReaderSize(f, 256*1024))
		if err != nil {
			cleanup()
			return false, err
		}
		defer gzr.Close()
		br := &boundedReader{r: gzr, limit: maxDecompressedBytes}
		tr := tar.NewReader(br)
		found := false
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				cleanup()
				return false, err
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				continue
			}
			cleanName := strings.TrimPrefix(path.Clean(strings.ReplaceAll(hdr.Name, "\\", "/")), "/")
			if path.Base(cleanName) == binaryName {
				if _, err := io.CopyBuffer(out, tr, make([]byte, 256*1024)); err != nil {
					cleanup()
					return false, err
				}
				found = true
				break
			}
		}
		if !found {
			cleanup()
			return false, fmt.Errorf("binary %q not found in archive %s", binaryName, srcPath)
		}
		// Drain remaining bytes so gzip CRC-32/ISIZE trailer is verified before rename.
		if _, err := io.Copy(io.Discard, br); err != nil {
			cleanup()
			return false, err
		}
		if err := out.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return false, err
		}
		if err := os.Rename(tmpPath, destPath); err != nil {
			_ = os.Remove(tmpPath)
			return false, err
		}
	case TypeELF:
		srcAbs, _ := filepath.EvalSymlinks(srcPath)
		dstAbs, _ := filepath.EvalSymlinks(destPath)
		if srcAbs == "" || dstAbs == "" || srcAbs != dstAbs {
			tmpPath, out, err := reserveSiblingTemp(destPath)
			if err != nil {
				return false, err
			}
			in, err := os.Open(srcPath)
			if err != nil {
				_ = out.Close()
				_ = os.Remove(tmpPath)
				return false, err
			}
			_, cpErr := io.Copy(out, in)
			_ = in.Close()
			closeErr := out.Close()
			if cpErr != nil || closeErr != nil {
				_ = os.Remove(tmpPath)
				if cpErr != nil {
					return false, cpErr
				}
				return false, closeErr
			}
			if err := os.Rename(tmpPath, destPath); err != nil {
				_ = os.Remove(tmpPath)
				return false, err
			}
		}
	default:
		return false, fmt.Errorf("unsupported format in source file: %s", srcPath)
	}
	info, err := os.Stat(destPath)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0, nil
}

// ChecksumSpec holds parsed spec/checksums.json fields.
type ChecksumSpec struct {
	ArchiveFilename string
	ArchiveSHA256   string
	BinaryFilename  string
	BinarySHA256    string
	HasBinarySize   bool
	BinarySize      uint64
}

func validateSafeFilename(name, field string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:`+"\x00") {
		return fmt.Errorf("unsafe %s filename: %q", field, name)
	}
	return nil
}

// LoadChecksumSpec parses and validates checksums.json.
func LoadChecksumSpec(specPath string) (ChecksumSpec, error) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return ChecksumSpec{}, err
	}
	var parsed struct {
		Archive struct {
			Filename string `json:"filename"`
			SHA256   string `json:"sha256"`
		} `json:"archive"`
		Binary struct {
			Filename string  `json:"filename"`
			SHA256   string  `json:"sha256"`
			Size     *uint64 `json:"size"`
		} `json:"binary"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ChecksumSpec{}, err
	}
	if parsed.Archive.Filename == "" || parsed.Archive.SHA256 == "" ||
		parsed.Binary.Filename == "" || parsed.Binary.SHA256 == "" {
		return ChecksumSpec{}, errors.New("checksums.json missing required archive/binary fields")
	}
	if err := validateSafeFilename(parsed.Archive.Filename, "archive.filename"); err != nil {
		return ChecksumSpec{}, err
	}
	if err := validateSafeFilename(parsed.Binary.Filename, "binary.filename"); err != nil {
		return ChecksumSpec{}, err
	}
	spec := ChecksumSpec{
		ArchiveFilename: parsed.Archive.Filename,
		ArchiveSHA256:   parsed.Archive.SHA256,
		BinaryFilename:  parsed.Binary.Filename,
		BinarySHA256:    parsed.Binary.SHA256,
	}
	if parsed.Binary.Size != nil {
		spec.HasBinarySize = true
		spec.BinarySize = *parsed.Binary.Size
	}
	return spec, nil
}

// ValidateELF validates ELF64 LE + AArch64 + ET_EXEC|ET_DYN and returns type string.
func ValidateELF(binaryPath string) (string, error) {
	f, err := elf.Open(binaryPath)
	if err != nil {
		return "", fmt.Errorf("invalid ELF header (%s): %w", binaryPath, err)
	}
	defer f.Close()
	if f.Class != elf.ELFCLASS64 {
		return "", fmt.Errorf("not ELF64: %v", f.Class)
	}
	if f.Data != elf.ELFDATA2LSB {
		return "", fmt.Errorf("not little-endian: %v", f.Data)
	}
	if f.Machine != elf.EM_AARCH64 {
		return "", fmt.Errorf("not AArch64: %v", f.Machine)
	}
	switch f.Type {
	case elf.ET_EXEC:
		return "ET_EXEC", nil
	case elf.ET_DYN:
		return "ET_DYN", nil
	default:
		return "", fmt.Errorf("unsupported ELF type: %v", f.Type)
	}
}

// ValidateBinaryWithSpec validates ELF headers and optional checksums/archive specs.
func ValidateBinaryWithSpec(binaryPath, checksumsPath, archivePath string) (string, error) {
	elfType, err := ValidateELF(binaryPath)
	if err != nil {
		return "", err
	}
	if checksumsPath != "" {
		spec, err := LoadChecksumSpec(checksumsPath)
		if err != nil {
			return "", err
		}
		if spec.HasBinarySize {
			info, err := os.Stat(binaryPath)
			if err != nil {
				return "", err
			}
			if uint64(info.Size()) != spec.BinarySize {
				return "", fmt.Errorf("binary size mismatch: got %d, expected %d", info.Size(), spec.BinarySize)
			}
		}
		actual, err := agycommon.SHA256File1M(binaryPath)
		if err != nil {
			return "", err
		}
		if actual != strings.ToLower(strings.TrimSpace(spec.BinarySHA256)) {
			return "", fmt.Errorf("SHA-256 mismatch for %s: got %s, expected %s", binaryPath, actual, spec.BinarySHA256)
		}
		if archivePath != "" {
			if fmtType := DetectType(archivePath); fmtType != TypeTarGz {
				return "", fmt.Errorf("unexpected archive format: %s", fmtType)
			}
			archSHA, err := agycommon.SHA256File1M(archivePath)
			if err != nil {
				return "", err
			}
			if archSHA != strings.ToLower(strings.TrimSpace(spec.ArchiveSHA256)) {
				return "", fmt.Errorf("SHA-256 mismatch for %s: got %s, expected %s", archivePath, archSHA, spec.ArchiveSHA256)
			}
		}
	} else if archivePath != "" {
		if fmtType := DetectType(archivePath); fmtType != TypeTarGz {
			return "", fmt.Errorf("unexpected archive format: %s", fmtType)
		}
	}
	return elfType, nil
}

// Manifest represents schema-1 runtime manifest.json.
type Manifest struct {
	Files       map[string]string `json:"files"`
	GeneratedAt string            `json:"generated_at"`
	Schema      int               `json:"schema"`
}

// BuildManifest hashes all files under runtimeDir (skipping manifest.json) and writes JSON if outFile != "".
func BuildManifest(runtimeDir, outFile string) (Manifest, error) {
	info, err := os.Stat(runtimeDir)
	if err != nil || !info.IsDir() {
		return Manifest{}, fmt.Errorf("directory not found: %s", runtimeDir)
	}
	files := make(map[string]string)
	if err := walkAndHash(runtimeDir, "", files, 0); err != nil {
		return Manifest{}, err
	}
	m := Manifest{
		Files:       files,
		GeneratedAt: agycommon.NowUTCISO8601(),
		Schema:      ManifestSchemaVersion,
	}
	if outFile != "" {
		if parent := filepath.Dir(outFile); parent != "" && parent != "." {
			if err := os.MkdirAll(parent, 0o755); err != nil {
				return Manifest{}, err
			}
		}
		// encoding/json sorts map keys lexicographically, matching Python json.dump(indent=2, sort_keys=True).
		pretty, err := agycommon.MarshalPrettyJSON(m)
		if err != nil {
			return Manifest{}, err
		}
		if err := os.WriteFile(outFile, []byte(pretty+"\n"), 0o644); err != nil {
			return Manifest{}, err
		}
	}
	return m, nil
}

func walkAndHash(dir, relPrefix string, files map[string]string, depth int) error {
	if depth > maxWalkDepth {
		return errors.New("runtime directory exceeds maximum recursion depth")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(dir, name)
		rel := name
		if relPrefix != "" {
			rel = relPrefix + "/" + name
		}
		linfo, err := os.Lstat(full)
		if err != nil {
			return err
		}
		if linfo.IsDir() {
			if err := walkAndHash(full, rel, files, depth+1); err != nil {
				return err
			}
			continue
		}
		isFile := linfo.Mode().IsRegular()
		if !isFile && linfo.Mode()&os.ModeSymlink != 0 {
			if targetInfo, serr := os.Stat(full); serr == nil && targetInfo.Mode().IsRegular() {
				isFile = true
			}
		}
		if isFile {
			if rel == "manifest.json" {
				continue
			}
			sum, err := agycommon.SHA256File1M(full)
			if err != nil {
				return err
			}
			files[rel] = sum
		}
	}
	return nil
}

func resolveManifestRelPath(targetDir, relPath string) (string, error) {
	if relPath == "" || strings.ContainsRune(relPath, 0) ||
		strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, `\`) {
		return "", fmt.Errorf("Unsafe manifest path: %s", relPath)
	}
	full := targetDir
	pushed := false
	for _, seg := range strings.Split(relPath, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." || strings.ContainsAny(seg, `\:`) {
			return "", fmt.Errorf("Unsafe manifest path: %s", relPath)
		}
		full = filepath.Join(full, seg)
		pushed = true
	}
	if !pushed {
		return "", fmt.Errorf("Unsafe manifest path: %s", relPath)
	}
	return full, nil
}

// VerifyManifestDetailed validates every entry in manifestPath against targetDir.
func VerifyManifestDetailed(manifestPath, targetDir string) ([]string, error) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("invalid manifest JSON: %w", err)
	}
	filesAny, ok := root["files"]
	if !ok {
		return nil, errors.New("manifest missing required 'files' field")
	}
	filesMap, ok := filesAny.(map[string]any)
	if !ok {
		return nil, errors.New("manifest 'files' field must be a JSON object")
	}
	canonTarget, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		canonTarget, _ = filepath.Abs(targetDir)
	}
	keys := make([]string, 0, len(filesMap))
	for k := range filesMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var errs []string
	for _, rel := range keys {
		expHash, ok := filesMap[rel].(string)
		if !ok {
			errs = append(errs, fmt.Sprintf("Invalid hash entry for %s: expected string", rel))
			continue
		}
		full, err := resolveManifestRelPath(targetDir, rel)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() {
			errs = append(errs, fmt.Sprintf("Missing file: %s", rel))
			continue
		}
		canonFull, err := filepath.EvalSymlinks(full)
		if err != nil || (canonFull != canonTarget && !strings.HasPrefix(canonFull, canonTarget+string(os.PathSeparator))) {
			errs = append(errs, fmt.Sprintf("Path escapes target directory: %s", rel))
			continue
		}
		actual, err := agycommon.SHA256File1M(full)
		if err != nil {
			return nil, err
		}
		if actual != strings.ToLower(expHash) {
			errs = append(errs, fmt.Sprintf("Corrupted file: %s (expected %s, got %s)", rel, expHash, actual))
		}
	}
	return errs, nil
}

// AssembleRuntime packs core binary, glibc loader, shims, libs, certs, seed, and manifest.json.
func AssembleRuntime(coreBinPath, moduleRoot, outDir string, dryRun bool, stdout io.Writer) error {
	glibcDir := filepath.Join(moduleRoot, "glibc")
	loaderPath := filepath.Join(glibcDir, "ld-linux-aarch64.so.1")
	shimsDir := filepath.Join(moduleRoot, "shims")
	certsDir := filepath.Join(moduleRoot, "certs")
	seedDir := filepath.Join(moduleRoot, "seed")

	_, _ = fmt.Fprintf(stdout, "[*] Assembling runtime assets -> %s\n", outDir)
	if dryRun {
		_, _ = fmt.Fprintln(stdout, "[*] (Dry-run mode: verifying inputs only)")
		checks := []struct {
			p     string
			isDir bool
			label string
		}{
			{coreBinPath, false, "core binary"},
			{loaderPath, false, "loader"},
			{shimsDir, true, "shims"},
			{certsDir, true, "certs"},
			{seedDir, true, "seed"},
		}
		for _, c := range checks {
			info, err := os.Stat(c.p)
			if err != nil || info.IsDir() != c.isDir {
				return fmt.Errorf("missing %s: %s", c.label, c.p)
			}
		}
		_, _ = fmt.Fprintln(stdout, "[OK] Dry-run passed. All inputs verified.")
		return nil
	}

	dirs := make(map[string]string, 5)
	for _, sub := range []string{"bin", "lib", "certs", "seed", "etc"} {
		d := filepath.Join(outDir, sub)
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		dirs[sub] = d
	}

	binCount, err := packBinaries(coreBinPath, loaderPath, shimsDir, dirs["bin"])
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "  + Packed %d binaries and shims\n", binCount)

	libCount, err := packLibraries(glibcDir, dirs["lib"], dirs["etc"])
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "  + Packed %d libraries and configs\n", libCount)

	certCount, err := copyDirFiles(certsDir, dirs["certs"])
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "  + Packed %d cert files\n", certCount)

	seedCount, err := copyDirFiles(seedDir, dirs["seed"])
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "  + Packed %d seed files\n", seedCount)

	manifest, err := BuildManifest(outDir, filepath.Join(outDir, "manifest.json"))
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "[OK] Assembled successfully. Manifest files: %d\n", len(manifest.Files))
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, cpErr := io.Copy(out, in)
	closeErr := out.Close()
	if cpErr != nil {
		return cpErr
	}
	return closeErr
}

func createRelativeSymlink(target, linkPath string) error {
	if _, err := os.Lstat(linkPath); err == nil {
		_ = os.Remove(linkPath)
	}
	return os.Symlink(target, linkPath)
}

func packBinaries(coreBin, loaderPath, shimsDir, destBin string) (int, error) {
	count := 0
	copyExec := func(src, name string) error {
		dst := filepath.Join(destBin, name)
		if err := copyFile(src, dst); err != nil {
			return err
		}
		if err := MakeExecutable(dst); err != nil {
			return err
		}
		count++
		return nil
	}
	if err := copyExec(coreBin, "liblanguage_server.so"); err != nil {
		return 0, err
	}
	if err := copyExec(loaderPath, "libloader.so"); err != nil {
		return 0, err
	}
	if err := copyExec(loaderPath, "ld-linux-aarch64.so.1"); err != nil {
		return 0, err
	}
	sysDir := filepath.Join(shimsDir, "system")
	if info, err := os.Stat(filepath.Join(sysDir, "xdg_open.sh")); err == nil && info.Mode().IsRegular() {
		if err := copyExec(filepath.Join(sysDir, "xdg_open.sh"), "xdg-open"); err != nil {
			return 0, err
		}
	}
	browserDir := filepath.Join(shimsDir, "browser")
	if info, err := os.Stat(browserDir); err == nil && info.IsDir() {
		for _, pair := range browserDelegates {
			dst := filepath.Join(destBin, pair[1])
			if err := createRelativeSymlink("xdg-open", dst); err != nil {
				src := filepath.Join(browserDir, pair[0])
				if sinfo, serr := os.Stat(src); serr == nil && sinfo.Mode().IsRegular() {
					_ = copyFile(src, dst)
				} else {
					_ = os.WriteFile(dst, []byte(xdgDelegateFallback), 0o755)
				}
				_ = MakeExecutable(dst)
			}
			count++
		}
	}
	openHelper := filepath.Join(sysDir, "open_helper.sh")
	if info, err := os.Stat(openHelper); err == nil && info.Mode().IsRegular() {
		dst := filepath.Join(destBin, "open_helper")
		if err := createRelativeSymlink("xdg-open", dst); err != nil {
			_ = copyFile(openHelper, dst)
			_ = MakeExecutable(dst)
		}
		count++
	}
	privDir := filepath.Join(shimsDir, "privilege")
	if info, err := os.Stat(privDir); err == nil && info.IsDir() {
		rish := filepath.Join(privDir, "rish.sh")
		if sinfo, serr := os.Stat(rish); serr == nil && sinfo.Mode().IsRegular() {
			if err := copyExec(rish, "rish"); err != nil {
				return 0, err
			}
		}
		dex := filepath.Join(privDir, "rish_shizuku.dex")
		if sinfo, serr := os.Stat(dex); serr == nil && sinfo.Mode().IsRegular() {
			if err := copyFile(dex, filepath.Join(destBin, "rish_shizuku.dex")); err != nil {
				return 0, err
			}
			count++
		}
	}
	return count, nil
}

func packLibraries(glibcDir, destLib, destEtc string) (int, error) {
	entries, err := os.ReadDir(glibcDir)
	if err != nil {
		return 0, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.Contains(e.Name(), ".so") {
			continue
		}
		dst := filepath.Join(destLib, e.Name())
		if err := copyFile(filepath.Join(glibcDir, e.Name()), dst); err != nil {
			return 0, err
		}
		if err := MakeExecutable(dst); err != nil {
			return 0, err
		}
		count++
	}
	etcSrc := filepath.Join(glibcDir, "etc")
	if info, err := os.Stat(etcSrc); err == nil && info.IsDir() {
		etcEntries, err := os.ReadDir(etcSrc)
		if err != nil {
			return 0, err
		}
		sort.Slice(etcEntries, func(i, j int) bool { return etcEntries[i].Name() < etcEntries[j].Name() })
		for _, e := range etcEntries {
			if e.IsDir() {
				continue
			}
			dst := filepath.Join(destEtc, e.Name())
			if err := copyFile(filepath.Join(etcSrc, e.Name()), dst); err != nil {
				return 0, err
			}
			if err := MakeReadable(dst); err != nil {
				return 0, err
			}
			count++
		}
	}
	return count, nil
}

func copyDirFiles(srcDir, dstDir string) (int, error) {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return 0, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	count := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := copyFile(filepath.Join(srcDir, e.Name()), filepath.Join(dstDir, e.Name())); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

// RunVerifyPipeline executes the 5-step Core module verification pipeline.
func RunVerifyPipeline(coreDir string, stdout io.Writer) error {
	specPath := filepath.Join(coreDir, "spec", "checksums.json")
	spec, err := LoadChecksumSpec(specPath)
	if err != nil {
		return err
	}
	archivePath := filepath.Join(coreDir, "pristine", spec.ArchiveFilename)
	_, _ = fmt.Fprintf(stdout, "[1/5] Verifying archive checksum: %s\n", archivePath)
	if DetectType(archivePath) != TypeTarGz {
		return fmt.Errorf("unexpected archive format: %s", archivePath)
	}
	archSHA, err := agycommon.SHA256File1M(archivePath)
	if err != nil {
		return err
	}
	if archSHA != strings.ToLower(spec.ArchiveSHA256) {
		return fmt.Errorf("archive SHA-256 mismatch: got %s, expected %s", archSHA, spec.ArchiveSHA256)
	}

	tmpDir, err := os.MkdirTemp("", "agy_verify_pipeline_*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	extracted := filepath.Join(tmpDir, spec.BinaryFilename)
	_, _ = fmt.Fprintf(stdout, "[2/5] Extracting %s...\n", spec.BinaryFilename)
	ok, err := ExtractCore(archivePath, extracted, spec.BinaryFilename)
	if err != nil || !ok {
		return fmt.Errorf("extract failed: %v", err)
	}

	_, _ = fmt.Fprintln(stdout, "[3/5] Validating ELF header, AArch64 arch, size, and SHA-256...")
	if _, err := ValidateBinaryWithSpec(extracted, specPath, ""); err != nil {
		return err
	}
	loaderPath := filepath.Join(coreDir, "glibc", "ld-linux-aarch64.so.1")
	if _, err := ValidateELF(loaderPath); err != nil {
		return fmt.Errorf("loader ELF check failed: %w", err)
	}

	rtOut := filepath.Join(tmpDir, "runtime")
	_, _ = fmt.Fprintln(stdout, "[4/5] Assembling runtime bundle...")
	if err := AssembleRuntime(extracted, coreDir, rtOut, false, stdout); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(stdout, "[5/5] Verifying manifest.json...")
	errs, err := VerifyManifestDetailed(filepath.Join(rtOut, "manifest.json"), rtOut)
	if err != nil {
		return err
	}
	if len(errs) > 0 {
		return fmt.Errorf("manifest verification failed: %s", strings.Join(errs, "; "))
	}
	_, _ = fmt.Fprintln(stdout, "[OK] Core module verification pipeline PASSED")
	return nil
}

// Keep unused fs import guard clean.
var _ = fs.ModePerm

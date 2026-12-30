package upgrade

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"agy/internal/agycommon"
)

const (
	// Version matches the legacy Rust crate version.
	Version = "1.0.0"

	maxDirDepth          = 64
	backupDirName        = "agy-backups"
	legacyBackupRoot     = "/storage/emulated/0/Documents/antigravity-backup"
	maxRestoreEntries    = 200000
	maxRestoreTotalBytes = 4 * 1024 * 1024 * 1024 // 4 GiB
	maxTarTrailerDrain   = 1024 * 1024            // 1 MiB
	maxTarMetaBytes      = 1024 * 1024            // 1 MiB
)

var tmpArchiveSeq uint64

// secretExcludePatterns are matched case-insensitively against the entry
// basename and the slash-separated relative path.
var secretExcludePatterns = []string{
	"*oauth*",
	"*credential*",
	"*secret*",
	"*api_key*", "*api-key*", "*apikey*",
	"*byok*",
	"*cookie*",
	"agy-google-accounts.json", "agy-google-accounts.json.*",
	"mcp_config.json", "mcp_config.json.*",
	"local_llm_config.json", "local_llm_config.json.*",
	"tasks.json", "tasks.json.*",
	"daemon.log", "daemon.log.*",
	"*.pem", "*.key", "*.p12", "*.pfx", "*.jks", "*.keystore",
	"id_rsa*", "id_ed25519*",
	".bash_history", ".bash_history.*",
	".git-credentials", ".netrc", ".npmrc",
	".env", ".env.*",
	"agent_browser.state", "agent_browser.state.*",
	"devtoolsactiveport", "devtoolsactiveport.*",
	// Token-like secret files. Harmless names that merely contain "token"
	// (for example tokenizer.json) stay in the archive.
	"token", "token.*", "*.token",
	"*access_token*", "*refresh_token*", "*id_token*", "*auth_token*",
	"*oauth_token*", "*session_token*", "*api_token*", "*bearer_token*",
	"*csrf_token*", "*secret_token*",
}

const usageText = `Paragrav Safe Upgrade & State Preservation Manager (agy-upgrade)

Usage:
  agy-upgrade backup [--include-secrets] [destination.tar.gz]
                                            Create a backup of agent brain, skills, rules, and
                                            user package manifests. Credential/token files and
                                            shell history are excluded by default; pass
                                            --include-secrets to archive them anyway.
  agy-upgrade restore [--yes] [--include-shell-startup] [backup.tar.gz]
                                            Restore agent brain, skills, and reinstall user packages.
                                            Without a path, only $HOME/agy-backups/latest.tar.gz is
                                            used. Shared-storage archives require an explicit path,
                                            print a preview, and skip .bashrc/.profile unless
                                            --include-shell-startup is set. Pass --yes to restore a
                                            shared-storage archive without a prompt.
  agy-upgrade apply [--include-secrets] <path_to_apk>
                                            Safe 1-step upgrade: backs up current state, then
                                            installs new APK via pm install -r.
  agy-upgrade list                          List all available backups (default: $HOME/agy-backups).
  agy-upgrade status                        Display current agent memory, skills, and package stats.
  agy-upgrade --version | -V                Show version information.`

func isAllowedRestoreTopLevel(first string) bool {
	switch first {
	case ".gemini", "backup_meta", ".bashrc", ".profile", ".gitconfig", ".bash_history":
		return true
	}
	return false
}

func isShellStartupPath(comps []string) bool {
	if len(comps) == 0 {
		return false
	}
	switch comps[0] {
	case ".bashrc", ".profile":
		return true
	}
	return false
}

func isSharedStoragePath(p string) bool {
	return strings.HasPrefix(p, "/storage/emulated/") ||
		strings.HasPrefix(p, "/sdcard") ||
		strings.HasPrefix(p, "/mnt/sdcard")
}

func isExcludedBySecretPattern(relPath string) bool {
	rel := strings.ToLower(filepath.ToSlash(relPath))
	base := path.Base(rel)
	for _, pat := range secretExcludePatterns {
		if ok, _ := path.Match(pat, base); ok {
			return true
		}
		if ok, _ := path.Match(pat, rel); ok {
			return true
		}
	}
	return false
}

func parseBackupArgs(args []string) (dest string, excludeSecrets bool, err error) {
	excludeSecrets = true
	for _, arg := range args {
		switch {
		case arg == "--exclude-secrets":
			excludeSecrets = true
		case arg == "--include-secrets":
			excludeSecrets = false
		case strings.HasPrefix(arg, "-"):
			return "", true, fmt.Errorf("Unknown backup option: %s", arg)
		default:
			if dest != "" {
				return "", true, fmt.Errorf("Unexpected extra backup argument: %s", arg)
			}
			dest = arg
		}
	}
	return dest, excludeSecrets, nil
}

type restoreOptions struct {
	src                 string
	assumeYes           bool
	includeShellStartup bool
}

func parseRestoreArgs(args []string) (restoreOptions, error) {
	var opt restoreOptions
	for _, arg := range args {
		switch arg {
		case "--yes", "-y":
			opt.assumeYes = true
		case "--include-shell-startup":
			opt.includeShellStartup = true
		default:
			if strings.HasPrefix(arg, "-") {
				return restoreOptions{}, fmt.Errorf("Unknown restore option: %s", arg)
			}
			if opt.src != "" {
				return restoreOptions{}, fmt.Errorf("Unexpected extra restore argument: %s", arg)
			}
			opt.src = arg
		}
	}
	return opt, nil
}

func parseApplyArgs(args []string) (apk string, excludeSecrets bool, err error) {
	excludeSecrets = true
	for _, arg := range args {
		switch {
		case arg == "--exclude-secrets":
			excludeSecrets = true
		case arg == "--include-secrets":
			excludeSecrets = false
		case strings.HasPrefix(arg, "-"):
			return "", true, fmt.Errorf("Unknown apply option: %s", arg)
		default:
			if apk != "" {
				return "", true, fmt.Errorf("Unexpected extra apply argument: %s", arg)
			}
			apk = arg
		}
	}
	if apk == "" {
		return "", true, errors.New("Missing APK path. Usage: agy-upgrade apply [--include-secrets] <path_to_apk>")
	}
	return apk, excludeSecrets, nil
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func resolveHomeAndPrefix() (home, prefix string) {
	inferredPrefix := "/data/user/0/com.paragrav/files/usr"
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Dir(filepath.Dir(exe))
		if cand != "" && cand != "." && cand != string(os.PathSeparator) {
			inferredPrefix = cand
		}
	}
	prefix = envOrDefault("PREFIX", inferredPrefix)
	inferredHome := filepath.Dir(prefix)
	if inferredHome == "" || inferredHome == "." || inferredHome == string(os.PathSeparator) {
		inferredHome = "/data/user/0/com.paragrav/files"
	}
	home = envOrDefault("HOME", inferredHome)
	return home, prefix
}

func defaultBackupRoot(home string) string {
	return filepath.Join(home, backupDirName)
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

func restrictFile(p string) {
	if runtime.GOOS != "windows" {
		_ = os.Chmod(p, 0o600)
	}
}

func createPrivateTempFile(dest, tag string) (string, *os.File, error) {
	dir := filepath.Dir(dest)
	pid := os.Getpid()
	for i := 0; i < 64; i++ {
		seq := atomic.AddUint64(&tmpArchiveSeq, 1) - 1
		cand := filepath.Join(dir, fmt.Sprintf(".agy_%s.%d.%d.tmp", tag, pid, seq))
		f, err := os.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return cand, f, nil
		}
		if os.IsExist(err) {
			continue
		}
		return "", nil, err
	}
	return "", nil, errors.New("could not allocate unique temp file")
}

func copyFilePrivateAtomic(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmpPath, out, err := createPrivateTempFile(dest, "latest")
	if err != nil {
		return err
	}
	_, cpErr := io.Copy(out, in)
	closeErr := out.Close()
	if cpErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if cpErr != nil {
			return cpErr
		}
		return closeErr
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func buildPMInstallCmd(apkPath string) string {
	return "pm install -r " + shellQuote(apkPath)
}

func formatTimestampTag() string {
	return time.Now().UTC().Format("20060102_150405")
}

func formatHumanSize(bytes int64) string {
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
	)
	b := float64(bytes)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", b/gb)
	case b >= mb:
		return fmt.Sprintf("%.2f MB", b/mb)
	case b >= kb:
		return fmt.Sprintf("%.1f KB", b/kb)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func dirSizeBytes(p string) int64 {
	return dirSizeBytesDepth(p, 0)
}

func dirSizeBytesDepth(p string, depth int) int64 {
	if depth > maxDirDepth {
		return 0
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		full := filepath.Join(p, e.Name())
		info, err := os.Lstat(full)
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		} else if info.IsDir() {
			total += dirSizeBytesDepth(full, depth+1)
		}
	}
	return total
}

func countSubdirs(p string) int {
	entries, err := os.ReadDir(p)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() {
			count++
		}
	}
	return count
}

func runCapture(program string, args ...string) (string, bool) {
	out, err := exec.Command(program, args...).Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func normalizeRelativeTarPath(raw string, allowEmptyDir bool) ([]string, error) {
	if strings.ContainsRune(raw, 0) {
		return nil, errors.New("NUL byte in tar entry path")
	}
	if strings.HasPrefix(raw, "/") {
		return nil, fmt.Errorf("Absolute path not permitted in archive: %s", raw)
	}
	var comps []string
	for _, seg := range strings.Split(raw, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			return nil, fmt.Errorf("Path traversal '..' in archive entry: %s", raw)
		default:
			comps = append(comps, seg)
		}
	}
	if !allowEmptyDir && len(comps) == 0 {
		return nil, fmt.Errorf("Empty or root-only archive entry path: %s", raw)
	}
	return comps, nil
}

func splitCleanAbsComponents(p string) ([]string, error) {
	if !strings.HasPrefix(p, "/") {
		return nil, fmt.Errorf("Expected absolute path: %s", p)
	}
	var segs []string
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			return nil, fmt.Errorf("Path traversal '..' not permitted in absolute symlink target: %s", p)
		default:
			segs = append(segs, seg)
		}
	}
	if len(segs) == 0 {
		return nil, fmt.Errorf("Root-only absolute symlink target not permitted: %s", p)
	}
	return segs, nil
}

func validateSymlinkTargetWithRoot(entryComps []string, target, allowedAbsGeminiRoot string) ([]string, error) {
	if target == "" {
		return nil, errors.New("Empty symlink target in archive")
	}
	if strings.ContainsRune(target, 0) {
		return nil, errors.New("NUL byte in symlink target")
	}
	if strings.HasPrefix(target, "/") {
		if allowedAbsGeminiRoot != "" && len(entryComps) > 0 && entryComps[0] == ".gemini" {
			rootSegs, err := splitCleanAbsComponents(filepath.ToSlash(allowedAbsGeminiRoot))
			if err != nil {
				return nil, err
			}
			targetSegs, err := splitCleanAbsComponents(target)
			if err != nil {
				return nil, err
			}
			if len(targetSegs) > len(rootSegs) {
				match := true
				for i := range rootSegs {
					if targetSegs[i] != rootSegs[i] {
						match = false
						break
					}
				}
				if match {
					rel := make([]string, 0, 1+len(targetSegs)-len(rootSegs))
					rel = append(rel, ".gemini")
					rel = append(rel, targetSegs[len(rootSegs):]...)
					return rel, nil
				}
			}
		}
		return nil, fmt.Errorf("Absolute symlink target not permitted: %s", target)
	}
	resolved := make([]string, 0, len(entryComps))
	if len(entryComps) > 0 {
		resolved = append(resolved, entryComps[:len(entryComps)-1]...)
	}
	descended := false
	for _, seg := range strings.Split(target, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			if descended {
				return nil, fmt.Errorf("Non-canonical '..' after path segment in symlink target: %s", target)
			}
			if len(resolved) == 0 {
				return nil, fmt.Errorf("Symlink target escapes extraction root: %s", target)
			}
			resolved = resolved[:len(resolved)-1]
		default:
			descended = true
			resolved = append(resolved, seg)
		}
	}
	return resolved, nil
}

func validateTarStreamWithRoot(r io.Reader, allowedAbsGeminiRoot string) error {
	_, err := inspectTarStream(r, allowedAbsGeminiRoot, false, nil)
	return err
}

func inspectTarStream(r io.Reader, allowedAbsGeminiRoot string, skipUnsupported bool, warn io.Writer) ([]string, error) {
	tr := tar.NewReader(r)
	symlinks := make(map[string]struct{})
	seenParents := make(map[string]struct{})
	entryCount := 0
	var totalBytes uint64
	var names []string

	joinKey := func(parts []string) string {
		return strings.Join(parts, "\x00")
	}
	skip := func(name, reason string) {
		if warn != nil {
			_, _ = fmt.Fprintf(warn, "[WARNING] Skipping archive entry %s: %s\n", name, reason)
		}
	}

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return names, fmt.Errorf("Failed reading tar stream: %w", err)
		}
		entryCount++
		if entryCount > maxRestoreEntries {
			return names, fmt.Errorf("Archive entry count exceeds safety limit (%d)", maxRestoreEntries)
		}
		for k := range hdr.PAXRecords {
			if strings.HasPrefix(k, "GNU.sparse.") {
				return names, errors.New("Sparse PAX entries are not permitted in backup archives")
			}
		}
		if hdr.Size < 0 {
			return names, fmt.Errorf("Negative entry size for %s", hdr.Name)
		}
		totalBytes += uint64(hdr.Size)
		if totalBytes > maxRestoreTotalBytes {
			return names, fmt.Errorf("Archive decompressed size exceeds safety limit (%d bytes)", uint64(maxRestoreTotalBytes))
		}

		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeRegA, tar.TypeCont:
			isLegacyDir := strings.HasSuffix(hdr.Name, "/")
			if isLegacyDir && hdr.Size != 0 {
				return names, fmt.Errorf("Non-zero size on legacy directory tar entry not permitted: %s", hdr.Name)
			}
			comps, err := normalizeRelativeTarPath(hdr.Name, isLegacyDir)
			if err != nil {
				return names, err
			}
			if allowedAbsGeminiRoot != "" && len(comps) > 0 && !isAllowedRestoreTopLevel(comps[0]) {
				return names, fmt.Errorf("Archive entry targets disallowed top-level path outside restore allowlist: %s", hdr.Name)
			}
			for k := 1; k <= len(comps); k++ {
				if _, hit := symlinks[joinKey(comps[:k])]; hit {
					return names, fmt.Errorf("Archive entry traverses or overwrites symlinked path: %s", hdr.Name)
				}
			}
			parentLimit := len(comps) - 1
			if isLegacyDir {
				parentLimit = len(comps)
			}
			for k := 1; k <= parentLimit; k++ {
				seenParents[joinKey(comps[:k])] = struct{}{}
			}
			names = append(names, hdr.Name)
		case tar.TypeDir:
			if hdr.Size != 0 {
				return names, fmt.Errorf("Non-zero size on directory tar entry not permitted: %s", hdr.Name)
			}
			comps, err := normalizeRelativeTarPath(hdr.Name, true)
			if err != nil {
				return names, err
			}
			if allowedAbsGeminiRoot != "" && len(comps) > 0 && !isAllowedRestoreTopLevel(comps[0]) {
				return names, fmt.Errorf("Archive directory targets disallowed top-level path outside restore allowlist: %s", hdr.Name)
			}
			for k := 1; k <= len(comps); k++ {
				if _, hit := symlinks[joinKey(comps[:k])]; hit {
					return names, fmt.Errorf("Archive directory traverses or overwrites symlinked path: %s", hdr.Name)
				}
			}
			for k := 1; k <= len(comps); k++ {
				seenParents[joinKey(comps[:k])] = struct{}{}
			}
			names = append(names, hdr.Name)
		case tar.TypeSymlink:
			if hdr.Size != 0 {
				return names, fmt.Errorf("Non-zero size on symlink tar entry not permitted: %s", hdr.Name)
			}
			comps, err := normalizeRelativeTarPath(hdr.Name, false)
			if err != nil {
				return names, err
			}
			if allowedAbsGeminiRoot != "" && len(comps) > 0 && !isAllowedRestoreTopLevel(comps[0]) {
				return names, fmt.Errorf("Symlink entry targets disallowed top-level path outside restore allowlist: %s", hdr.Name)
			}
			for k := 1; k <= len(comps); k++ {
				if _, hit := symlinks[joinKey(comps[:k])]; hit {
					return names, fmt.Errorf("Symlink entry traverses or duplicates symlinked path: %s", hdr.Name)
				}
			}
			if _, hit := seenParents[joinKey(comps)]; hit {
				return names, fmt.Errorf("Symlink entry collides with existing parent directory: %s", hdr.Name)
			}
			if _, err := validateSymlinkTargetWithRoot(comps, hdr.Linkname, allowedAbsGeminiRoot); err != nil {
				if skipUnsupported {
					skip(hdr.Name, err.Error())
					continue
				}
				return names, err
			}
			for k := 1; k < len(comps); k++ {
				seenParents[joinKey(comps[:k])] = struct{}{}
			}
			symlinks[joinKey(comps)] = struct{}{}
			names = append(names, hdr.Name)
		case tar.TypeLink:
			msg := fmt.Sprintf("Hardlink entry not permitted in backup archive: %s -> %s", hdr.Name, hdr.Linkname)
			if skipUnsupported {
				skip(hdr.Name, msg)
				continue
			}
			return names, errors.New(msg)
		case tar.TypeChar:
			msg := fmt.Sprintf("Character device entry not permitted in backup archive: %s", hdr.Name)
			if skipUnsupported {
				skip(hdr.Name, msg)
				continue
			}
			return names, errors.New(msg)
		case tar.TypeBlock:
			msg := fmt.Sprintf("Block device entry not permitted in backup archive: %s", hdr.Name)
			if skipUnsupported {
				skip(hdr.Name, msg)
				continue
			}
			return names, errors.New(msg)
		case tar.TypeFifo:
			msg := fmt.Sprintf("FIFO entry not permitted in backup archive: %s", hdr.Name)
			if skipUnsupported {
				skip(hdr.Name, msg)
				continue
			}
			return names, errors.New(msg)
		default:
			msg := fmt.Sprintf("Unsupported tar entry type '%c' (0x%02x) for: %s", hdr.Typeflag, hdr.Typeflag, hdr.Name)
			if skipUnsupported {
				skip(hdr.Name, msg)
				continue
			}
			return names, errors.New(msg)
		}
	}
	return names, nil
}

func validateTarGzFileForHome(srcFile *os.File, home string) error {
	_, err := inspectTarGzFileForHome(srcFile, home, false, nil)
	return err
}

func inspectTarGzFileForHome(srcFile *os.File, home string, skipUnsupported bool, warn io.Writer) ([]string, error) {
	gzr, err := gzip.NewReader(bufio.NewReader(srcFile))
	if err != nil {
		return nil, fmt.Errorf("Invalid gzip archive: %w", err)
	}
	defer gzr.Close()
	geminiRoot := ""
	if home != "" {
		geminiRoot = filepath.Join(home, ".gemini")
	}
	names, err := inspectTarStream(gzr, geminiRoot, skipUnsupported, warn)
	if err != nil {
		return names, err
	}
	// Drain bounded trailer to catch corrupt CRC/ISIZE.
	drained, err := io.Copy(io.Discard, io.LimitReader(gzr, maxTarTrailerDrain+1))
	if err != nil {
		return names, fmt.Errorf("Invalid gzip trailer: %w", err)
	}
	if drained > maxTarTrailerDrain {
		return names, errors.New("Oversized tar trailer exceeds safety limit")
	}
	return names, nil
}

func backupSkipReason(home, rel, linkTarget string, info os.FileInfo) string {
	mode := info.Mode()
	switch {
	case mode.IsRegular() || mode.IsDir():
		return ""
	case mode&os.ModeSymlink != 0:
		comps, err := normalizeRelativeTarPath(rel, false)
		if err != nil {
			return err.Error()
		}
		if _, err := validateSymlinkTargetWithRoot(comps, linkTarget, filepath.Join(home, ".gemini")); err != nil {
			return err.Error()
		}
		return ""
	case mode&os.ModeNamedPipe != 0:
		return "FIFO entries are not restored"
	case mode&os.ModeSocket != 0:
		return "socket entries are not restored"
	case mode&os.ModeDevice != 0:
		return "device entries are not restored"
	default:
		return "unsupported file type"
	}
}

func createTarGz(dest, home string, tarItems []string, excludeSecrets bool, warn io.Writer) ([]string, error) {
	tmpPath, outFile, err := createPrivateTempFile(dest, "backup")
	if err != nil {
		return nil, fmt.Errorf("Failed to create temp archive for %s: %w", dest, err)
	}
	gzw := gzip.NewWriter(outFile)
	tw := tar.NewWriter(gzw)
	var skipped []string

	cleanup := func() {
		_ = tw.Close()
		_ = gzw.Close()
		_ = outFile.Close()
		_ = os.Remove(tmpPath)
	}
	noteSkip := func(rel, reason string) {
		skipped = append(skipped, rel)
		if warn != nil {
			_, _ = fmt.Fprintf(warn, "[WARNING] Skipping %s: %s\n", rel, reason)
		}
	}

	for _, item := range tarItems {
		rootPath := filepath.Join(home, item)
		err := filepath.WalkDir(rootPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if os.IsNotExist(walkErr) {
					return nil
				}
				return walkErr
			}
			relOS, err := filepath.Rel(home, p)
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(relOS)
			if excludeSecrets && isExcludedBySecretPattern(rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := os.Lstat(p)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			linkTarget := ""
			if info.Mode()&os.ModeSymlink != 0 {
				linkTarget, err = os.Readlink(p)
				if err != nil {
					return err
				}
			}
			if reason := backupSkipReason(home, rel, linkTarget, info); reason != "" {
				noteSkip(rel, reason)
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			hdr, err := tar.FileInfoHeader(info, linkTarget)
			if err != nil {
				noteSkip(rel, err.Error())
				return nil
			}
			hdr.Name = rel
			if info.IsDir() && !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
			if !info.Mode().IsRegular() {
				hdr.Size = 0
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				f, err := os.Open(p)
				if err != nil {
					if os.IsNotExist(err) {
						return nil
					}
					return err
				}
				_, cpErr := io.CopyN(tw, f, hdr.Size)
				_ = f.Close()
				if cpErr != nil && cpErr != io.EOF {
					return cpErr
				}
			}
			return nil
		})
		if err != nil {
			cleanup()
			return skipped, fmt.Errorf("Failed archiving %s: %w", item, err)
		}
	}

	if err := tw.Close(); err != nil {
		cleanup()
		return skipped, err
	}
	if err := gzw.Close(); err != nil {
		cleanup()
		return skipped, err
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return skipped, err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		_ = os.Remove(tmpPath)
		return skipped, fmt.Errorf("Failed to finalize archive %s: %w", dest, err)
	}

	f, err := os.Open(dest)
	if err != nil {
		_ = os.Remove(dest)
		return skipped, fmt.Errorf("Failed to reopen archive for restore validation: %w", err)
	}
	valErr := validateTarGzFileForHome(f, home)
	_ = f.Close()
	if valErr != nil {
		_ = os.Remove(dest)
		return skipped, fmt.Errorf("Backup archive failed restore validation: %w", valErr)
	}
	return skipped, nil
}

func extractTarGzFromFile(srcFile *os.File, destDir string) error {
	return extractTarGzFromFileOpts(srcFile, destDir, destDir, false, nil)
}

func extractTarGzFromFileOpts(srcFile *os.File, destDir, home string, skipShellStartup bool, warn io.Writer) error {
	gzr, err := gzip.NewReader(srcFile)
	if err != nil {
		return fmt.Errorf("gzip failed: %w", err)
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	geminiRoot := ""
	if home != "" {
		geminiRoot = filepath.Join(home, ".gemini")
	}

	symlinks := make(map[string]struct{})
	seenParents := make(map[string]struct{})
	entryCount := 0
	var totalBytes uint64
	joinKey := func(parts []string) string {
		return strings.Join(parts, "\x00")
	}

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("tar extraction failed: %w", err)
		}
		entryCount++
		if entryCount > maxRestoreEntries {
			return fmt.Errorf("archive entry count exceeds safety limit (%d)", maxRestoreEntries)
		}
		for k := range hdr.PAXRecords {
			if strings.HasPrefix(k, "GNU.sparse.") {
				return errors.New("sparse PAX entries are not permitted in backup archives")
			}
		}
		if hdr.Size < 0 {
			return fmt.Errorf("negative entry size for %s", hdr.Name)
		}
		totalBytes += uint64(hdr.Size)
		if totalBytes > maxRestoreTotalBytes {
			return fmt.Errorf("archive decompressed size exceeds safety limit (%d bytes)", uint64(maxRestoreTotalBytes))
		}
		isDir := hdr.Typeflag == tar.TypeDir || strings.HasSuffix(hdr.Name, "/")
		comps, err := normalizeRelativeTarPath(hdr.Name, isDir)
		if err != nil {
			return err
		}
		if len(comps) == 0 {
			continue
		}
		if geminiRoot != "" && !isAllowedRestoreTopLevel(comps[0]) {
			return fmt.Errorf("archive entry targets disallowed top-level path outside restore allowlist: %s", hdr.Name)
		}
		for k := 1; k <= len(comps); k++ {
			if _, hit := symlinks[joinKey(comps[:k])]; hit {
				return fmt.Errorf("archive entry traverses or overwrites symlinked path: %s", hdr.Name)
			}
		}
		if skipShellStartup && isShellStartupPath(comps) {
			if warn != nil {
				_, _ = fmt.Fprintf(warn, "[WARNING] Skipping shell startup file %s (pass --include-shell-startup to restore it)\n", hdr.Name)
			}
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			if hdr.Size != 0 {
				return fmt.Errorf("non-zero size on symlink tar entry not permitted: %s", hdr.Name)
			}
			if _, hit := seenParents[joinKey(comps)]; hit {
				return fmt.Errorf("symlink entry collides with existing parent directory: %s", hdr.Name)
			}
			if _, err := validateSymlinkTargetWithRoot(comps, hdr.Linkname, geminiRoot); err != nil {
				if warn != nil {
					_, _ = fmt.Fprintf(warn, "[WARNING] Skipping unsafe symlink %s: %v\n", hdr.Name, err)
				}
				continue
			}
			for k := 1; k < len(comps); k++ {
				seenParents[joinKey(comps[:k])] = struct{}{}
			}
			symlinks[joinKey(comps)] = struct{}{}
		case tar.TypeDir:
			if hdr.Size != 0 {
				return fmt.Errorf("non-zero size on directory tar entry not permitted: %s", hdr.Name)
			}
			for k := 1; k <= len(comps); k++ {
				seenParents[joinKey(comps[:k])] = struct{}{}
			}
		case tar.TypeReg, tar.TypeRegA, tar.TypeCont:
			if isDir && hdr.Size != 0 {
				return fmt.Errorf("non-zero size on legacy directory tar entry not permitted: %s", hdr.Name)
			}
			parentLimit := len(comps) - 1
			if isDir {
				parentLimit = len(comps)
			}
			for k := 1; k <= parentLimit; k++ {
				seenParents[joinKey(comps[:k])] = struct{}{}
			}
		default:
			if warn != nil {
				_, _ = fmt.Fprintf(warn, "[WARNING] Skipping unsupported archive entry %s\n", hdr.Name)
			}
			continue
		}
		targetPath := filepath.Join(append([]string{destDir}, comps...)...)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, (fs.FileMode(hdr.Mode)&0o777)|0o700); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(hdr.Linkname, targetPath); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA, tar.TypeCont:
			if isDir {
				if err := os.MkdirAll(targetPath, 0o755); err != nil {
					return err
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			f, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			_, cpErr := io.Copy(f, io.LimitReader(tr, hdr.Size+1))
			closeErr := f.Close()
			if cpErr != nil {
				return cpErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	return nil
}

func isValidPkgName(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		ok := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			b == '+' || b == '.' || b == '_' || b == ':' || b == '-'
		if !ok {
			return false
		}
	}
	return true
}

func parsePkgNamesFromManifestJSON(jsonStr string) []string {
	parsed, err := agycommon.ParseJSON(jsonStr)
	if err != nil {
		return nil
	}
	m, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	arr, ok := m["pkg"].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			continue
		}
		fields := strings.Fields(s)
		if len(fields) == 0 {
			continue
		}
		first := fields[0]
		if strings.HasPrefix(first, "Listing") {
			continue
		}
		pkgName := strings.SplitN(first, "/", 2)[0]
		if isValidPkgName(pkgName) {
			out = append(out, pkgName)
		}
	}
	return out
}

func cmdBackup(destArg string, excludeSecrets bool, stdout, stderr io.Writer) int {
	return cmdBackupMaybeLatest(destArg, excludeSecrets, true, stdout, stderr)
}

func cmdBackupMaybeLatest(destArg string, excludeSecrets, updateLatest bool, stdout, stderr io.Writer) int {
	home, prefix := resolveHomeAndPrefix()
	backupRoot := defaultBackupRoot(home)
	dest := destArg
	if dest == "" {
		dest = filepath.Join(backupRoot, fmt.Sprintf("backup_%s.tar.gz", formatTimestampTag()))
		if err := ensurePrivateDir(backupRoot); err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot create backup directory %s: %v\n", backupRoot, err)
			return 1
		}
	}
	if parent := filepath.Dir(dest); parent != "" && parent != "." {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot create destination directory %s: %v\n", parent, err)
			return 1
		}
	}

	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintln(stdout, "  AGY SAFE BACKUP: Preserving Agent Brain, Skills & Packages")
	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintf(stdout, "[*] Destination: %s\n", dest)
	_, _ = fmt.Fprintf(stdout, "[*] Scanning Home: %s\n", home)
	_, _ = fmt.Fprintf(stdout, "[*] Scanning Prefix: %s\n", prefix)

	pkgLines := splitNonEmptyLines(captureOrEmpty("pkg", "installed"))
	pipLines := splitNonEmptyLines(captureOrEmpty("pip", "list", "--format=freeze"))
	npmRaw := strings.TrimSpace(captureOrEmpty("npm", "list", "-g", "--depth=0", "--json"))
	if !strings.HasPrefix(npmRaw, "{") {
		npmRaw = "{}"
	} else if _, err := agycommon.ParseJSON(npmRaw); err != nil {
		npmRaw = "{}"
	}

	tmpMetaDir := filepath.Join(home, "backup_meta")
	_ = os.RemoveAll(tmpMetaDir)
	if err := os.MkdirAll(tmpMetaDir, 0o700); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot create metadata staging dir: %v\n", err)
		return 1
	}
	defer os.RemoveAll(tmpMetaDir)

	pkgJSON, _ := json.Marshal(pkgLines)
	pipJSON, _ := json.Marshal(pipLines)
	if pkgLines == nil {
		pkgJSON = []byte("[]")
	}
	if pipLines == nil {
		pipJSON = []byte("[]")
	}
	manifestsJSON := fmt.Sprintf("{\n  \"pkg\": %s,\n  \"pip\": %s,\n  \"npm\": %s\n}\n", pkgJSON, pipJSON, npmRaw)
	if err := os.WriteFile(filepath.Join(tmpMetaDir, "manifests.json"), []byte(manifestsJSON), 0o600); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Failed to write manifests.json: %v\n", err)
		return 1
	}

	metaJSON := fmt.Sprintf(
		"{\n  \"timestamp\": %d,\n  \"home\": %s,\n  \"prefix\": %s,\n  \"packages_count\": %d,\n  \"pip_count\": %d,\n  \"exclude_secrets\": %v\n}\n",
		time.Now().Unix(),
		agycommon.EscapeJSONString(home),
		agycommon.EscapeJSONString(prefix),
		len(pkgLines),
		len(pipLines),
		excludeSecrets,
	)
	if err := os.WriteFile(filepath.Join(tmpMetaDir, "metadata.json"), []byte(metaJSON), 0o600); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Failed to write metadata.json: %v\n", err)
		return 1
	}

	_, _ = fmt.Fprintln(stdout, "[*] Packaging Agent State (.gemini, brain, skills, configs)...")
	var tarItems []string
	if info, err := os.Stat(filepath.Join(home, ".gemini")); err == nil && info.IsDir() {
		if excludeSecrets {
			_, _ = fmt.Fprintln(stdout, "  + Adding ~/.gemini (excluding OAuth tokens, account credentials, and key files)")
		} else {
			_, _ = fmt.Fprintln(stdout, "  + Adding ~/.gemini (conversations, brain, skills, rules, config)")
			suffix := ""
			if isSharedStoragePath(dest) {
				suffix = " (world-accessible shared storage)"
			}
			_, _ = fmt.Fprintf(stderr,
				"[SECURITY WARNING] Backing up ~/.gemini in plaintext to %s%s.\n"+
					"This archive may contain OAuth tokens, Google account credentials, and API keys.\n"+
					"Protect or delete the archive after migration, or drop --include-secrets to omit credential files.\n",
				dest, suffix,
			)
		}
		tarItems = append(tarItems, ".gemini")
	}
	confs := []string{".bashrc", ".profile", ".gitconfig"}
	if !excludeSecrets {
		confs = append(confs, ".bash_history")
	}
	for _, conf := range confs {
		if info, err := os.Stat(filepath.Join(home, conf)); err == nil && info.Mode().IsRegular() {
			_, _ = fmt.Fprintf(stdout, "  + Adding %s\n", conf)
			tarItems = append(tarItems, conf)
		}
	}
	tarItems = append(tarItems, "backup_meta")

	skipped, err := createTarGz(dest, home, tarItems, excludeSecrets, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
		return 1
	}
	if len(skipped) > 0 {
		_, _ = fmt.Fprintf(stderr, "[WARNING] Skipped %d unsupported backup entries; restore will accept this archive.\n", len(skipped))
	}
	restrictFile(dest)

	latest := filepath.Join(backupRoot, "latest.tar.gz")
	if updateLatest && dest != latest {
		if info, err := os.Stat(backupRoot); err == nil && info.IsDir() {
			_ = copyFilePrivateAtomic(dest, latest)
		}
	}
	var sizeBytes int64
	if info, err := os.Stat(dest); err == nil {
		sizeBytes = info.Size()
	}
	_, _ = fmt.Fprintf(stdout, "[SUCCESS] Backup created successfully: %s (%.2f MB)\n", dest, float64(sizeBytes)/(1024.0*1024.0))
	if updateLatest {
		if info, err := os.Stat(latest); err == nil && info.Mode().IsRegular() {
			_, _ = fmt.Fprintf(stdout, "[SUCCESS] Updated latest pointer: %s\n", latest)
		}
	}
	if destArg == "" {
		_, _ = fmt.Fprintf(stdout,
			"[NOTE] Saved in app-private storage (%s). Uninstalling the app deletes $HOME; "+
				"before a clean-install uninstall, pass a shared-storage path (e.g. agy-upgrade backup %s/latest.tar.gz).\n",
			backupRoot, legacyBackupRoot,
		)
	}
	return 0
}

func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func confirmSharedRestore(src string, assumeYes bool, stdout io.Writer) bool {
	if assumeYes {
		return true
	}
	if !stdinIsTerminal() {
		_, _ = fmt.Fprintf(stdout, "[ERROR] Shared-storage restore of %s requires --yes after reviewing the preview.\n", src)
		return false
	}
	_, _ = fmt.Fprintf(stdout, "Restore from shared storage %s? [y/N] ", src)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func previewArchiveEntries(names []string, stdout io.Writer) {
	_, _ = fmt.Fprintln(stdout, "[*] Archive preview:")
	limit := 40
	for i, name := range names {
		if i >= limit {
			_, _ = fmt.Fprintf(stdout, "  ... %d more entries\n", len(names)-limit)
			break
		}
		_, _ = fmt.Fprintf(stdout, "  %s\n", name)
	}
	if len(names) == 0 {
		_, _ = fmt.Fprintln(stdout, "  (empty archive)")
	}
}

func swapRestoredTree(staging, home string) error {
	entries, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	type moved struct {
		live, bak string
	}
	var done []moved
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = os.RemoveAll(done[i].live)
			if done[i].bak != "" {
				_ = os.Rename(done[i].bak, done[i].live)
			}
		}
	}
	for _, e := range entries {
		live := filepath.Join(home, e.Name())
		staged := filepath.Join(staging, e.Name())
		bak := ""
		if _, err := os.Lstat(live); err == nil {
			bak = live + ".agy-pre-restore"
			_ = os.RemoveAll(bak)
			if err := os.Rename(live, bak); err != nil {
				rollback()
				return err
			}
		}
		if err := os.Rename(staged, live); err != nil {
			if bak != "" {
				_ = os.Rename(bak, live)
			}
			rollback()
			return err
		}
		done = append(done, moved{live: live, bak: bak})
	}
	for _, m := range done {
		if m.bak != "" {
			_ = os.RemoveAll(m.bak)
		}
	}
	return nil
}

func cmdRestore(opt restoreOptions, stdout, stderr io.Writer) int {
	home, _ := resolveHomeAndPrefix()
	src := opt.src
	if src == "" {
		primary := filepath.Join(defaultBackupRoot(home), "latest.tar.gz")
		if info, err := os.Stat(primary); err == nil && info.Mode().IsRegular() {
			src = primary
		} else {
			_, _ = fmt.Fprintf(stderr, "[ERROR] No private backup at %s.\n", primary)
			_, _ = fmt.Fprintf(stderr, "Pass an explicit archive path to restore from shared storage, for example:\n  agy-upgrade restore --yes %s/latest.tar.gz\n", legacyBackupRoot)
			return 1
		}
	}
	if info, err := os.Stat(src); err != nil || !info.Mode().IsRegular() {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Backup archive not found: %s\n", src)
		return 1
	}

	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintln(stdout, "  AGY SAFE RESTORE: Restoring Agent State & Dependencies")
	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintf(stdout, "[*] Source: %s\n", src)
	_, _ = fmt.Fprintf(stdout, "[*] Restoring to: %s\n", home)

	f, err := os.Open(src)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Failed to open backup archive %s: %v\n", src, err)
		return 1
	}
	defer f.Close()

	names, err := inspectTarGzFileForHome(f, home, true, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[SECURITY ERROR] Unsafe or invalid backup archive: %v\n", err)
		return 1
	}
	previewArchiveEntries(names, stdout)
	if isSharedStoragePath(src) {
		if !confirmSharedRestore(src, opt.assumeYes, stderr) {
			return 1
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Failed to rewind archive descriptor: %v\n", err)
		return 1
	}

	backupRoot := defaultBackupRoot(home)
	if err := ensurePrivateDir(backupRoot); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot create backup directory for safety copy: %v\n", err)
		return 1
	}
	safety := filepath.Join(backupRoot, fmt.Sprintf("pre_restore_%s.tar.gz", formatTimestampTag()))
	_, _ = fmt.Fprintf(stdout, "[*] Writing private safety copy of current state (including secrets) to %s\n", safety)
	if rc := cmdBackupMaybeLatest(safety, false, false, stdout, stderr); rc != 0 {
		_, _ = fmt.Fprintln(stderr, "[ERROR] Could not write pre-restore safety copy; aborting restore.")
		return 1
	}

	staging := filepath.Join(home, fmt.Sprintf(".agy-restore-staging.%d", os.Getpid()))
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot create restore staging directory: %v\n", err)
		return 1
	}
	defer os.RemoveAll(staging)

	if err := extractTarGzFromFileOpts(f, staging, home, !opt.includeShellStartup, stderr); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Restore extraction failed: %v\n", err)
		return 1
	}
	if err := swapRestoredTree(staging, home); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Restore swap failed: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "[OK] Agent state, brain, and configs restored.")

	metaDir := filepath.Join(home, "backup_meta")
	manifestsFile := filepath.Join(metaDir, "manifests.json")
	pkgRC := 0
	if data, err := os.ReadFile(manifestsFile); err == nil {
		pkgs := parsePkgNamesFromManifestJSON(string(data))
		if len(pkgs) > 0 {
			_, _ = fmt.Fprintf(stdout, "[*] Found %d saved user packages.\n", len(pkgs))
			_, _ = fmt.Fprintln(stdout, "[*] Reinstalling missing user dependencies...")
			cmd := exec.Command("pkg", append([]string{"install"}, pkgs...)...)
			cmd.Stdout = stdout
			cmd.Stderr = stderr
			if err := cmd.Run(); err != nil {
				pkgRC = exitCodeFromErr(err)
				_, _ = fmt.Fprintf(stderr, "[ERROR] pkg install failed with exit code %d\n", pkgRC)
			}
		}
	}
	_ = os.RemoveAll(metaDir)

	_, _ = fmt.Fprintln(stdout, "[*] Aligning paths and symlinks with agy-fix-paths...")
	fixCmd := exec.Command("agy-fix-paths")
	fixCmd.Stdout = stdout
	fixCmd.Stderr = stderr
	_ = fixCmd.Run()

	if pkgRC != 0 {
		return pkgRC
	}
	_, _ = fmt.Fprintln(stdout, "[SUCCESS] All agent memory, skills, and dependencies fully restored!")
	return 0
}

func cmdApply(apkArg string, excludeSecrets bool, stdout, stderr io.Writer) int {
	info, err := os.Stat(apkArg)
	if err != nil || !info.Mode().IsRegular() {
		_, _ = fmt.Fprintf(stderr, "[ERROR] APK file not found: %s\n", apkArg)
		return 1
	}
	absAPK, err := filepath.EvalSymlinks(apkArg)
	if err != nil {
		absAPK, _ = filepath.Abs(apkArg)
	}
	home, _ := resolveHomeAndPrefix()

	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintln(stdout, "  AGY IN-PLACE SAFE UPGRADE")
	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintln(stdout, ">>> Step 1/3: Creating pre-update safeguard backup...")
	backupRoot := defaultBackupRoot(home)
	if err := ensurePrivateDir(backupRoot); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot create backup directory: %v\n", err)
		return 1
	}
	preBackup := filepath.Join(backupRoot, fmt.Sprintf("pre_update_%s.tar.gz", formatTimestampTag()))
	if rc := cmdBackup(preBackup, excludeSecrets, stdout, stderr); rc != 0 {
		return rc
	}

	_, _ = fmt.Fprintf(stdout, "\n>>> Step 2/3: Installing updated APK: %s\n", absAPK)
	idOut, ok := runCapture("rish", "-c", "id")
	if ok && strings.Contains(idOut, "uid=") {
		_, _ = fmt.Fprintln(stdout, "[*] Shizuku is active! Performing silent in-place upgrade via pm install -r...")
		c := exec.Command("rish", "-c", buildPMInstallCmd(absAPK))
		c.Stdout = stdout
		c.Stderr = stderr
		if err := c.Run(); err != nil {
			code := exitCodeFromErr(err)
			_, _ = fmt.Fprintf(stderr, "[ERROR] Shizuku pm install -r failed with exit code %d.\n", code)
			return code
		}
		_, _ = fmt.Fprintln(stdout, "[OK] APK installed successfully via Shizuku!")
		_, _ = fmt.Fprintln(stdout, "\n>>> Step 3/3: Upgrade completed!")
		_, _ = fmt.Fprintln(stdout, "All conversation histories, brain artifacts, and custom skills are preserved.")
		return 0
	}

	_, _ = fmt.Fprintln(stdout, "[*] Shizuku is not available or server is not running.")
	sharedDir := "/storage/emulated/0/Download"
	sharedAPK := filepath.Join(sharedDir, "agy_update.apk")
	_ = os.MkdirAll(sharedDir, 0o755)
	if err := copyFilePlain(absAPK, sharedAPK); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Cannot copy APK to %s: %v\n", sharedAPK, err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "[*] APK prepared at shared location: %s\n", sharedAPK)
	opened := exec.Command("termux-open", "--view", "--content-type", "application/vnd.android.package-archive", sharedAPK).Run() == nil ||
		exec.Command("xdg-open", sharedAPK).Run() == nil
	if !opened {
		_, _ = fmt.Fprintln(stdout, "\n============================================================")
		_, _ = fmt.Fprintln(stdout, "  MANUAL / SYSTEM INSTALL INSTRUCTION")
		_, _ = fmt.Fprintln(stdout, "============================================================")
		_, _ = fmt.Fprintln(stdout, "1. Open your Android File Manager.")
		_, _ = fmt.Fprintln(stdout, "2. Go to 'Downloads' folder.")
		_, _ = fmt.Fprintln(stdout, "3. Tap on 'agy_update.apk' to install the update.")
		_, _ = fmt.Fprintln(stdout, "============================================================")
		_, _ = fmt.Fprintln(stdout, "\n>>> Step 3/3: APK copied; install it manually to finish the upgrade.")
	} else {
		_, _ = fmt.Fprintln(stdout, "\n>>> Step 3/3: APK copied; waiting for the system installer to finish.")
	}
	_, _ = fmt.Fprintln(stdout, "Conversation histories, brain artifacts, and custom skills were backed up before this step.")
	return 0
}

func cmdList(stdout io.Writer) int {
	home, _ := resolveHomeAndPrefix()
	roots := []string{defaultBackupRoot(home), legacyBackupRoot}
	any := false
	for _, root := range roots {
		type item struct {
			name string
			size int64
		}
		var items []item
		entries, err := os.ReadDir(root)
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".gz") {
					info, serr := e.Info()
					var sz int64
					if serr == nil {
						sz = info.Size()
					}
					items = append(items, item{name: e.Name(), size: sz})
				}
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].name > items[j].name })
		_, _ = fmt.Fprintf(stdout, "Available Backups in %s:\n", root)
		_, _ = fmt.Fprintln(stdout, "------------------------------------------------------------")
		if len(items) == 0 {
			_, _ = fmt.Fprintln(stdout, "No backups found yet.")
		} else {
			any = true
			for _, it := range items {
				_, _ = fmt.Fprintf(stdout, "  %-38s %s\n", it.name, formatHumanSize(it.size))
			}
		}
	}
	if !any {
		_, _ = fmt.Fprintln(stdout, "No backups found yet.")
	}
	_, _ = fmt.Fprintln(stdout, "------------------------------------------------------------")
	return 0
}

func cmdStatus(stdout io.Writer) int {
	home, prefix := resolveHomeAndPrefix()
	gemini := filepath.Join(home, ".gemini")
	brain := filepath.Join(gemini, "antigravity-app", "brain")
	skillsCfg := filepath.Join(gemini, "config", "skills")
	skillsLegacy := filepath.Join(gemini, "antigravity-app", "skills")

	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintln(stdout, "  AGY AGENT & ENVIRONMENT STATUS")
	_, _ = fmt.Fprintln(stdout, "============================================================")
	_, _ = fmt.Fprintf(stdout, "App Root (HOME):    %s\n", home)
	_, _ = fmt.Fprintf(stdout, "Prefix (PREFIX):    %s\n", prefix)

	if info, err := os.Stat(brain); err == nil && info.IsDir() {
		_, _ = fmt.Fprintf(stdout, "Conversations:      %d active conversations (%s)\n", countSubdirs(brain), formatHumanSize(dirSizeBytes(brain)))
	} else {
		_, _ = fmt.Fprintln(stdout, "Conversations:      0 (clean state)")
	}
	skillCount := countSubdirs(skillsCfg) + countSubdirs(skillsLegacy)
	_, _ = fmt.Fprintf(stdout, "Custom Skills:      %d installed\n", skillCount)
	pkgCount := len(splitNonEmptyLines(captureOrEmpty("pkg", "installed")))
	_, _ = fmt.Fprintf(stdout, "Installed Packages: %d packages\n", pkgCount)
	_, _ = fmt.Fprintln(stdout, "============================================================")
	return 0
}

func captureOrEmpty(prog string, args ...string) string {
	s, ok := runCapture(prog, args...)
	if !ok {
		return ""
	}
	return s
}

func splitNonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func exitCodeFromErr(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return 1
}

func copyFilePlain(src, dst string) error {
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

// Run executes the agy-upgrade CLI and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	action := "help"
	var rest []string
	if len(args) > 0 {
		action = args[0]
		rest = args[1:]
	}
	switch action {
	case "backup", "restore", "apply", "install", "list", "status":
		for _, a := range rest {
			if a == "--help" || a == "-h" {
				_, _ = fmt.Fprintln(stdout, usageText)
				return 0
			}
		}
	}
	switch action {
	case "backup":
		dest, exclude, err := parseBackupArgs(rest)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 2
		}
		return cmdBackup(dest, exclude, stdout, stderr)
	case "restore":
		opt, err := parseRestoreArgs(rest)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 2
		}
		return cmdRestore(opt, stdout, stderr)
	case "apply", "install":
		apk, exclude, err := parseApplyArgs(rest)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 2
		}
		return cmdApply(apk, exclude, stdout, stderr)
	case "list":
		return cmdList(stdout)
	case "status":
		return cmdStatus(stdout)
	case "--version", "-V", "version":
		_, _ = fmt.Fprintf(stdout, "agy-upgrade %s\n", Version)
		return 0
	case "help", "--help", "-h":
		_, _ = fmt.Fprintln(stdout, usageText)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "Unknown command: %s\n", action)
		_, _ = fmt.Fprintln(stdout, usageText)
		return 1
	}
}

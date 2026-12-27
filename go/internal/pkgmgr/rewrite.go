package pkgmgr

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	foreignPrefixRe = regexp.MustCompile(`/data/(data|user/[0-9]+)/[A-Za-z0-9._-]+/files/usr`)
	validBridgeRe   = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
)

const maxRewriteFileBytes = 16 * 1024 * 1024

// ShQuote single-quotes a string safely for POSIX sh.
func ShQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ValidBridgeName validates a runtime/bin wrapper filename against shell injection & traversal.
func ValidBridgeName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return validBridgeRe.MatchString(name)
}

func rewriteSingleFile(path string, targetPrefix []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxRewriteFileBytes {
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	probe := make([]byte, 8192)
	n, err := f.Read(probe)
	f.Close()
	if err != nil && err != io.EOF {
		return nil
	}
	head := probe[:n]
	// Fast skip binary/ELF files (matching grep -I behavior)
	if bytes.HasPrefix(head, []byte("\x7fELF")) || bytes.IndexByte(head, 0) >= 0 {
		return nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	if !bytes.Contains(data, []byte("/data/")) {
		return nil
	}
	if !foreignPrefixRe.Match(data) {
		return nil
	}

	replaced := foreignPrefixRe.ReplaceAllLiteral(data, targetPrefix)
	if bytes.Equal(data, replaced) {
		return nil
	}
	return writeAtomicFile(path, replaced, info.Mode().Perm())
}

// RewritePrefix rewrites /data/(data|user/<id>)/<app>/files/usr occurrences to prefix
// in text regular files only (no symlink traversal, idempotent).
func RewritePrefix(prefix string, targets ...string) error {
	if len(targets) == 0 {
		targets = []string{prefix}
	}
	targetBytes := []byte(filepath.ToSlash(prefix))

	for _, t := range targets {
		if t == "" {
			continue
		}
		info, err := os.Lstat(t)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.Mode().IsRegular() {
			if err := rewriteSingleFile(t, targetBytes); err != nil {
				return err
			}
			continue
		}
		if info.IsDir() {
			if err := filepath.WalkDir(t, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				if d.Type().IsRegular() {
					return rewriteSingleFile(p, targetBytes)
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// BridgeCreate generates $PREFIX/../runtime/bin/<name> wrappers for newly installed bin/* entries.
func BridgeCreate(prefix string, pkgFiles []string, stderr io.Writer) {
	runtimeBin := filepath.Join(prefix, "..", "runtime", "bin")
	if info, err := os.Stat(runtimeBin); err != nil || !info.IsDir() {
		return
	}
	qPrefix := ShQuote(prefix)
	for _, rel := range pkgFiles {
		if !strings.HasPrefix(rel, "bin/") {
			continue
		}
		bname := strings.TrimPrefix(rel, "bin/")
		if bname == "" || strings.Contains(bname, "/") {
			continue
		}
		if !ValidBridgeName(bname) {
			if stderr != nil {
				fmt.Fprintf(stderr, "pkg: warn: skipping unsafe bridge binary name: %s\n", bname)
			}
			continue
		}
		binFile := filepath.Join(prefix, "bin", bname)
		if _, err := os.Lstat(binFile); err != nil {
			continue
		}
		bridgePath := filepath.Join(runtimeBin, bname)
		if _, err := os.Lstat(bridgePath); err == nil {
			continue
		}
		qBin := ShQuote(binFile)
		script := fmt.Sprintf(`#!/system/bin/sh
PREFIX=%s
export PREFIX
if [ -f "$PREFIX/lib/libtermux-exec.so" ] && [ ! -e /system/bin/houdini64 ] && [ ! -e /vendor/bin/houdini64 ] && [ ! -e /system/bin/ndk_translation_program_runner_binfmt_misc_arm64 ]; then
  if [ -f "$PREFIX/lib/libparagrav-exec.so" ]; then
    export LD_PRELOAD="$PREFIX/lib/libparagrav-exec.so:$PREFIX/lib/libtermux-exec.so"
  else
    export LD_PRELOAD="$PREFIX/lib/libtermux-exec.so"
  fi
elif [ -f "$PREFIX/lib/libparagrav-exec.so" ] && [ ! -e /system/bin/houdini64 ] && [ ! -e /vendor/bin/houdini64 ] && [ ! -e /system/bin/ndk_translation_program_runner_binfmt_misc_arm64 ]; then
  export LD_PRELOAD="$PREFIX/lib/libparagrav-exec.so"
else
  unset LD_PRELOAD
fi
export LD_LIBRARY_PATH="$PREFIX/lib"
export PATH="$PREFIX/bin:/system/bin"
unset GODEBUG
export OPENSSL_CONF="$PREFIX/etc/tls/openssl.cnf"
export SSL_CERT_FILE="$PREFIX/etc/tls/cert.pem"
exec %s "$@"
`, qPrefix, qBin)
		_ = writeAtomicFile(bridgePath, []byte(script), 0o755)
	}
}

// BridgeRemove deletes an orphaned runtime/bin wrapper when its bin/* target is gone.
func BridgeRemove(prefix, relPath string) {
	runtimeBin := filepath.Join(prefix, "..", "runtime", "bin")
	if info, err := os.Stat(runtimeBin); err != nil || !info.IsDir() {
		return
	}
	if !strings.HasPrefix(relPath, "bin/") {
		return
	}
	bname := strings.TrimPrefix(relPath, "bin/")
	if bname == "" || strings.Contains(bname, "/") || !ValidBridgeName(bname) {
		return
	}
	binFile := filepath.Join(prefix, "bin", bname)
	if _, err := os.Lstat(binFile); os.IsNotExist(err) {
		_ = os.Remove(filepath.Join(runtimeBin, bname))
	}
}

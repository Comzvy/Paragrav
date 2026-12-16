package iobus

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ErrFifoUnsupported is returned when POSIX mkfifo is invoked on platforms without named FIFOs.
var ErrFifoUnsupported = errors.New("named POSIX FIFOs are not supported on this platform")

var fusePrefixes = []string{
	"/storage/",
	"/sdcard/",
	"/mnt/sdcard/",
	"/mnt/runtime/",
}

// GetSafeRuntimeDir returns a writable internal directory safe for FIFOs and UNIX sockets
// (avoiding Android FUSE /storage/emulated/0 where mkfifo fails with PermissionError).
func GetSafeRuntimeDir() string {
	candidates := []string{
		os.Getenv("AGY_RUNTIME_DIR"),
		"/data/user/0/com.paragrav/files/runtime",
		"/data/user/0/com.paragrav.dev/files/runtime",
		os.Getenv("TMPDIR"),
		os.TempDir(),
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if err := os.MkdirAll(c, 0o755); err != nil {
			continue
		}
		if f, err := os.CreateTemp(c, ".agy-fifo-probe-*"); err == nil {
			name := f.Name()
			_ = f.Close()
			_ = os.Remove(name)
			return c
		}
	}
	return os.TempDir()
}

func isFusePath(p string) bool {
	slashed := filepath.ToSlash(p)
	for _, prefix := range fusePrefixes {
		if strings.HasPrefix(slashed, prefix) {
			return true
		}
	}
	return false
}

// GetSafePipePath redirects Android FUSE FIFO paths to GetSafeRuntimeDir().
func GetSafePipePath(fifoPath string) string {
	if isFusePath(fifoPath) {
		return filepath.Join(GetSafeRuntimeDir(), path.Base(filepath.ToSlash(fifoPath)))
	}
	abs, err := filepath.Abs(fifoPath)
	if err != nil {
		abs = fifoPath
	}
	if isFusePath(abs) {
		return filepath.Join(GetSafeRuntimeDir(), filepath.Base(abs))
	}
	return abs
}

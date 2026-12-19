//go:build windows

package updater

import (
	"os"
	"path/filepath"
	"strings"
)

// isRunningFromTempGoBuild reports whether exePath looks like an ephemeral
// `go run` / `go test` build binary under TEMP that should not be overwritten.
func isRunningFromTempGoBuild(exePath string) bool {
	low := strings.ToLower(filepath.Clean(exePath))
	return strings.Contains(low, `\go-build`) || strings.HasSuffix(low, `.test.exe`)
}

// canSwapExecutableInPlace verifies dir is writable by creating and removing a
// temporary probe file.
func canSwapExecutableInPlace(exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return false
	}
	dir := filepath.Dir(exePath)
	f, err := os.CreateTemp(dir, ".paragrav-update-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

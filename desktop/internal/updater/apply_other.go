//go:build !windows

package updater

import (
	"os"
	"path/filepath"
	"strings"
)

func isRunningFromTempGoBuild(exePath string) bool {
	low := strings.ToLower(filepath.Clean(exePath))
	return strings.Contains(low, "/go-build") || strings.HasSuffix(low, ".test")
}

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

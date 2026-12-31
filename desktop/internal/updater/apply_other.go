//go:build !windows

package updater

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var errElevationCancelled = errors.New("administrator permission prompt was cancelled")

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

func defaultElevatedApply(_, _, _, _ string, _ int, _ bool) error {
	return errors.New("elevated in-place update is supported on Windows only")
}

func defaultRelaunchExecutable(_ string) error {
	return errors.New("automatic relaunch is supported on Windows only")
}

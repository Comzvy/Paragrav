//go:build !windows

package byok

import (
	"os"
	"os/signal"
	"syscall"
)

// WindowsACLPrincipal returns empty string on non-Windows platforms.
func WindowsACLPrincipal() string {
	return ""
}

// EnforceWindowsUserOnlyACL is a no-op on non-Windows platforms and returns false.
func EnforceWindowsUserOnlyACL(_ string, _ bool) bool {
	return false
}

func enforcePosixMode(targetPath string, mode os.FileMode) {
	// Ignore errors on filesystems that do not support POSIX chmod (e.g. FUSE/vfat).
	_ = os.Chmod(targetPath, mode)
}

func ignoreSIGHUP() {
	signal.Ignore(syscall.SIGHUP)
}

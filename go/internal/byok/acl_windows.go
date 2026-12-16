//go:build windows

package byok

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// WindowsACLPrincipal resolves the current interactive user principal (`DOMAIN\user` or `user`).
func WindowsACLPrincipal() string {
	user := os.Getenv("USERNAME")
	if user == "" {
		return ""
	}
	domain := os.Getenv("USERDOMAIN")
	if domain != "" {
		return domain + `\` + user
	}
	return user
}

// EnforceWindowsUserOnlyACL applies an owner-only NTFS DACL via `icacls` without a shell.
// Directories receive `(OI)(CI)(F)` inheritance; files receive `(F)`.
func EnforceWindowsUserOnlyACL(targetPath string, directory bool) bool {
	if targetPath == "" {
		return false
	}
	principal := WindowsACLPrincipal()
	if principal == "" {
		return false
	}
	grant := principal + ":(F)"
	if directory {
		grant = principal + ":(OI)(CI)(F)"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "icacls", targetPath, "/inheritance:r", "/grant:r", grant)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}

func enforcePosixMode(_ string, _ os.FileMode) {
	// POSIX chmod is a no-op on Windows; NTFS ACLs are applied via EnforceWindowsUserOnlyACL.
}

func ignoreSIGHUP() {
	// SIGHUP is not delivered to Windows processes.
}

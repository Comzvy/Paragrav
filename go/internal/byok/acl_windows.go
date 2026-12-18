//go:build windows

package byok

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// WindowsACLPrincipal resolves the current interactive user principal (`DOMAIN\user` or `user`).
// Prefers the OS process token lookup via os/user.Current() over spoofable environment variables.
func WindowsACLPrincipal() string {
	if u, err := user.Current(); err == nil && u != nil {
		if name := strings.TrimSpace(u.Username); name != "" {
			return name
		}
	}
	userEnv := strings.TrimSpace(os.Getenv("USERNAME"))
	if userEnv == "" {
		return ""
	}
	domain := strings.TrimSpace(os.Getenv("USERDOMAIN"))
	if domain != "" {
		return domain + `\` + userEnv
	}
	return userEnv
}

func windowsACLICACLSPrincipal() string {
	if u, err := user.Current(); err == nil && u != nil {
		if sid := strings.TrimSpace(u.Uid); strings.HasPrefix(sid, "S-") {
			return "*" + sid
		}
		if name := strings.TrimSpace(u.Username); name != "" {
			return name
		}
	}
	return WindowsACLPrincipal()
}

func resolveICACLSExecutable() string {
	for _, envKey := range []string{"SystemRoot", "WINDIR"} {
		root := strings.TrimSpace(os.Getenv(envKey))
		if root == "" {
			continue
		}
		candidate := filepath.Join(root, "System32", "icacls.exe")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return "icacls"
}

// EnforceWindowsUserOnlyACL applies an owner-only NTFS DACL via `icacls` without a shell.
// Directories receive `(OI)(CI)(F)` inheritance; files receive `(F)`.
func EnforceWindowsUserOnlyACL(targetPath string, directory bool) bool {
	cleaned := strings.TrimSpace(targetPath)
	if cleaned == "" {
		return false
	}
	cleaned = filepath.Clean(cleaned)
	principal := windowsACLICACLSPrincipal()
	if principal == "" {
		return false
	}
	grant := principal + ":(F)"
	if directory {
		grant = principal + ":(OI)(CI)(F)"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, resolveICACLSExecutable(), cleaned, "/inheritance:r", "/grant:r", grant)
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

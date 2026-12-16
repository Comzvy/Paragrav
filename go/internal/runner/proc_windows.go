//go:build windows

package runner

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	winProcessQueryLimitedInfo = 0x1000
	winStillActive             = 259
)

var (
	winKernel32            = syscall.NewLazyDLL("kernel32.dll")
	procWinOpenProcess     = winKernel32.NewProc("OpenProcess")
	procWinGetExitCodeProc = winKernel32.NewProc("GetExitCodeProcess")
	procWinCloseHandle     = winKernel32.NewProc("CloseHandle")
)

// IsProcessAlive checks whether pid is active on Windows.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, _ := procWinOpenProcess.Call(uintptr(winProcessQueryLimitedInfo), 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer procWinCloseHandle.Call(h)
	var code uint32
	r1, _, _ := procWinGetExitCodeProc.Call(h, uintptr(unsafe.Pointer(&code)))
	if r1 == 0 {
		return false
	}
	return code == winStillActive
}

// ReadProcCmdline returns empty string on Windows (/proc does not exist).
func ReadProcCmdline(pid int) string {
	_ = pid
	return ""
}

// ReadProcPGID returns pid on Windows.
func ReadProcPGID(pid int) int {
	return pid
}

func killPID(pid int, sig syscall.Signal) {
	_ = sig
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func killPGID(pgid int, sig syscall.Signal) {
	killPID(pgid, sig)
}

func setNewProcessGroup(cmd *exec.Cmd) {
	_ = cmd
}

func makeFIFO(path string) error {
	return fmt.Errorf("POSIX mkfifo not supported on Windows (%s)", path)
}

// FindOrphanStandaloneCores returns nil on Windows (Android/Linux runtime only).
func FindOrphanStandaloneCores(port int) []int {
	_ = port
	return nil
}

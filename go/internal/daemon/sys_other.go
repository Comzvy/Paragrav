//go:build !unix

package daemon

import (
	"os"
	"os/exec"
	"syscall"
)

func flockEx(*os.File) error   { return nil }
func flockExNB(*os.File) error { return nil }
func flockUn(*os.File)         {}

func setDetachSysProcAttr(*exec.Cmd)       {}
func setProcessGroupSysProcAttr(*exec.Cmd) {}

func killProcessGroup(pid int, _ syscall.Signal) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func pidAlive(pid int) bool { return false }

func signalTerminate(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func signalForceKill(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

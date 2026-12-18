//go:build !windows

package runner

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// IsProcessAlive returns true if PID currently exists and is not a zombie/dead task.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && err != syscall.EPERM {
		return false
	}
	// On Linux/Android, zombie processes (state Z/X) still answer kill(pid, 0) == 0.
	// Inspect /proc/<pid>/stat so same-process StopCore does not hang on un-reaped zombies.
	if raw, rerr := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat")); rerr == nil {
		s := string(raw)
		if rp := strings.LastIndexByte(s, ')'); rp >= 0 && rp+2 < len(s) {
			fields := strings.Fields(s[rp+2:])
			if len(fields) >= 1 && (fields[0] == "Z" || fields[0] == "X" || fields[0] == "x") {
				return false
			}
		}
	} else if os.IsNotExist(rerr) {
		return false
	}
	return true
}

// ReadProcCmdline reads /proc/<pid>/cmdline with NULs converted to spaces.
func ReadProcCmdline(pid int) string {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(bytes.ReplaceAll(raw, []byte{0}, []byte{' '})))
}

// ReadProcPGID returns the process group ID for pid via syscall.Getpgid or /proc/<pid>/stat.
func ReadProcPGID(pid int) int {
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid > 0 {
		return pgid
	}
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return pid
	}
	s := string(raw)
	if rp := strings.LastIndexByte(s, ')'); rp >= 0 && rp+2 < len(s) {
		fields := strings.Fields(s[rp+2:])
		// After ") ": field[0]=state, field[1]=ppid, field[2]=pgrp
		if len(fields) >= 3 {
			if pgid, err := strconv.Atoi(fields[2]); err == nil && pgid > 0 {
				return pgid
			}
		}
	}
	return pid
}

func killPID(pid int, sig syscall.Signal) {
	if pid > 0 {
		_ = syscall.Kill(pid, sig)
	}
}

func killPGID(pgid int, sig syscall.Signal) {
	if pgid > 1 && pgid != syscall.Getpgrp() {
		_ = syscall.Kill(-pgid, sig)
	}
}

func setNewProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func makeFIFO(path string) error {
	_ = os.Remove(path)
	return syscall.Mkfifo(path, 0o600)
}

// FindOrphanStandaloneCores scans /proc for orphaned standalone language_server processes on port.
func FindOrphanStandaloneCores(port int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 {
			continue
		}
		cmd := ReadProcCmdline(pid)
		// Strictly match standalone core + exact port flag; never touch primary IDE core.
		if matchesStandaloneCoreCmdline(cmd, port) {
			pids = append(pids, pid)
		}
	}
	return pids
}

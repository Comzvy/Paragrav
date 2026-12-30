//go:build !windows

package win32

import "os/exec"

// ProcessJob is a no-op stub on non-Windows hosts so unit tests compile cleanly.
type ProcessJob struct{}

// ApplyHiddenWindowAttr is a no-op on non-Windows hosts.
func ApplyHiddenWindowAttr(_ *exec.Cmd) {}

// CreateKillOnCloseJob returns a no-op ProcessJob on non-Windows hosts.
func CreateKillOnCloseJob() (*ProcessJob, error) {
	return &ProcessJob{}, nil
}

// AssignPID is a no-op on non-Windows hosts.
func (j *ProcessJob) AssignPID(_ int) error { return nil }

// Close is a no-op on non-Windows hosts.
func (j *ProcessJob) Close() error { return nil }

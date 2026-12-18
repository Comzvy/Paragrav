//go:build !windows

package gateway

import "os/exec"

type execJob struct{}

func applyHiddenWindowAttr(cmd *exec.Cmd) {}

func createKillOnCloseJob() (*execJob, error) {
	return &execJob{}, nil
}

func (j *execJob) AssignPID(pid int) error {
	return nil
}

func (j *execJob) Close() error {
	return nil
}

//go:build !windows

package opencode

import "os/exec"

type processJob struct{}

func applyHiddenWindowAttr(_ *exec.Cmd) {}

func createKillOnCloseJob() (*processJob, error) { return &processJob{}, nil }
func (j *processJob) AssignPID(_ int) error      { return nil }
func (j *processJob) Close() error               { return nil }

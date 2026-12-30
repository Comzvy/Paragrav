package opencode

import "paragrav-desktop/internal/win32"

type processJob = win32.ProcessJob

var (
	applyHiddenWindowAttr = win32.ApplyHiddenWindowAttr
	createKillOnCloseJob  = win32.CreateKillOnCloseJob
)

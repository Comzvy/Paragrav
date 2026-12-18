//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

var (
	k32              = windows.NewLazySystemDLL("kernel32.dll")
	procAttachCons   = k32.NewProc("AttachConsole")
	procGetStdHandle = k32.NewProc("GetStdHandle")
)

const (
	attachParentProcess = ^uintptr(0)  // (DWORD)-1
	stdOutputHandle     = ^uintptr(10) // (DWORD)-11
)

// attachParentConsoleIfCLI attaches to the parent terminal when the binary is
// compiled with -H=windowsgui and run in CLI-only modes (--version, --headless,
// --install-core) without redirected stdout/stderr. Double-click GUI launches
// never invoke this and never flash a console window.
func attachParentConsoleIfCLI() {
	hOut, _, _ := procGetStdHandle.Call(stdOutputHandle)
	if hOut != 0 && hOut != uintptr(windows.InvalidHandle) {
		return // stdout is already attached or redirected (pipe/file)
	}
	r, _, _ := procAttachCons.Call(attachParentProcess)
	if r == 0 {
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = f
		os.Stderr = f
	}
}

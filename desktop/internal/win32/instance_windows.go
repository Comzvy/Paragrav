//go:build windows

package win32

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

// SingleInstance holds a per-DataDir Windows named mutex so double-clicking
// paragrav-desktop.exe focuses the existing instance instead of spawning a
// duplicate on the same data directory, while isolated --data-dir runs never collide.
type SingleInstance struct {
	mu       sync.Mutex
	handle   windows.Handle
	mutexKey string
	hwndFile string
	released bool
}

// SingleInstanceMutexName returns the deterministic Local\ mutex name scoped to dataDir.
func SingleInstanceMutexName(dataDir string) string {
	norm := strings.TrimSpace(dataDir)
	if norm == "" {
		norm = "default"
	} else if abs, err := filepath.Abs(norm); err == nil {
		norm = strings.ToLower(filepath.Clean(abs))
	} else {
		norm = strings.ToLower(filepath.Clean(norm))
	}
	sum := sha256.Sum256([]byte(norm))
	return `Local\ParagravDesktop_` + hex.EncodeToString(sum[:8])
}

// AcquireSingleInstance acquires a named Windows mutex scoped to dataDir.
// Returns (lock, true, nil) for the primary instance.
// If another instance already holds the mutex for the same dataDir, this helper
// attempts to restore and focus the existing window via <logsDir>/desktop.hwnd
// and returns (nil, false, nil).
func AcquireSingleInstance(dataDir, logsDir string) (*SingleInstance, bool, error) {
	mutexName := SingleInstanceMutexName(dataDir)
	namePtr, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, false, fmt.Errorf("win32: encode mutex name: %w", err)
	}

	hwndFile := ""
	if strings.TrimSpace(logsDir) != "" {
		hwndFile = filepath.Join(logsDir, "desktop.hwnd")
	}

	h, createErr := windows.CreateMutex(nil, false, namePtr)
	if h == 0 {
		return nil, false, fmt.Errorf("win32: CreateMutex(%s) failed: %w", mutexName, createErr)
	}

	if errors.Is(createErr, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(h)
		activateExistingInstance(hwndFile)
		return nil, false, nil
	}

	return &SingleInstance{
		handle:   h,
		mutexKey: mutexName,
		hwndFile: hwndFile,
	}, true, nil
}

// PublishHWND persists the primary window HWND into <logsDir>/desktop.hwnd so
// future duplicate launches can restore and focus this window immediately.
func (s *SingleInstance) PublishHWND(hwnd uintptr) {
	if s == nil || s.hwndFile == "" || hwnd == 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.hwndFile), 0o755)
	_ = os.WriteFile(s.hwndFile, []byte(strconv.FormatUint(uint64(hwnd), 10)+"\n"), 0o644)
}

// Release removes the published HWND marker and releases the Windows mutex.
func (s *SingleInstance) Release() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.released {
		s.mu.Unlock()
		return
	}
	s.released = true
	h := s.handle
	s.handle = 0
	hwndFile := s.hwndFile
	s.mu.Unlock()

	if hwndFile != "" {
		_ = os.Remove(hwndFile)
	}
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

func activateExistingInstance(hwndFile string) {
	if hwndFile == "" {
		return
	}
	raw, err := os.ReadFile(hwndFile)
	if err != nil {
		return
	}
	val, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || val == 0 {
		return
	}
	hwnd := uintptr(val)
	valid, _, _ := procIsWindow.Call(hwnd)
	if valid == 0 {
		return
	}
	_, _, _ = procPostMessageW.Call(hwnd, wmActivateInstance, 0, 0)
	// Only call SW_RESTORE when minimized; calling SW_RESTORE on a maximized
	// window would un-maximize it. Hidden-to-tray windows are restored by wmActivateInstance.
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

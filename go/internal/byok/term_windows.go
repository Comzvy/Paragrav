//go:build windows

package byok

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unsafe"
)

const (
	winEnableEchoInput = 0x0004
	maxPassphraseBytes = 64 * 1024
)

var (
	kernel32DLL        = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleMode = kernel32DLL.NewProc("GetConsoleMode")
	procSetConsoleMode = kernel32DLL.NewProc("SetConsoleMode")
)

func getWindowsConsoleMode(handle uintptr) (uint32, bool) {
	var mode uint32
	r1, _, _ := procGetConsoleMode.Call(handle, uintptr(unsafe.Pointer(&mode)))
	if r1 == 0 {
		return 0, false
	}
	return mode, true
}

func setWindowsConsoleMode(handle uintptr, mode uint32) bool {
	r1, _, _ := procSetConsoleMode.Call(handle, uintptr(mode))
	return r1 != 0
}

// promptHiddenTTY reads a hidden passphrase from a Windows console without echoing characters.
func promptHiddenTTY(promptText string, errOut io.Writer) (string, error) {
	if errOut == nil {
		errOut = io.Discard
	}
	if os.Stdin == nil {
		return "", errors.New("Passphrase required. Supply AGY_BYOK_PASSPHRASE (or --passphrase) in non-interactive shells.")
	}
	handle := os.Stdin.Fd()
	origMode, isConsole := getWindowsConsoleMode(handle)
	if !isConsole {
		return "", errors.New("Passphrase required. Supply AGY_BYOK_PASSPHRASE (or --passphrase) in non-interactive shells.")
	}

	if !setWindowsConsoleMode(handle, origMode&^winEnableEchoInput) {
		return "", errors.New("Passphrase required. Unable to disable console echo; supply AGY_BYOK_PASSPHRASE (or --passphrase).")
	}
	defer func() {
		_ = setWindowsConsoleMode(handle, origMode)
	}()

	// Intercept Ctrl+C while echo is disabled so defer restores the console mode cleanly.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)

	_, _ = io.WriteString(errOut, promptText)
	reader := bufio.NewReader(io.LimitReader(os.Stdin, maxPassphraseBytes+1))
	line, err := reader.ReadString('\n')
	_, _ = io.WriteString(errOut, "\n")
	select {
	case <-sigCh:
		return "", errors.New("Prompt cancelled")
	default:
	}
	if len(line) > maxPassphraseBytes {
		return "", errors.New("Passphrase exceeds maximum allowed length")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if errors.Is(err, io.EOF) && line == "" {
		return "", errors.New("Prompt cancelled (EOF)")
	}
	line = strings.TrimRight(line, "\r\n")
	return line, nil
}

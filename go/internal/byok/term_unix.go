//go:build !windows

package byok

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"
)

func isStdinTTY() bool {
	if os.Stdin == nil {
		return false
	}
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// promptHiddenTTY reads a hidden passphrase from a POSIX TTY without echoing characters.
func promptHiddenTTY(promptText string, errOut io.Writer) (string, error) {
	if errOut == nil {
		errOut = io.Discard
	}
	if !isStdinTTY() {
		return "", errors.New("Passphrase required. Supply AGY_BYOK_PASSPHRASE (or --passphrase) in non-interactive shells.")
	}

	// Capture existing terminal state via `stty -g` so we always restore cleanly.
	saveCmd := exec.Command("stty", "-g")
	saveCmd.Stdin = os.Stdin
	savedBytes, err := saveCmd.Output()
	if err != nil {
		return "", errors.New("Passphrase required. Unable to disable terminal echo; supply AGY_BYOK_PASSPHRASE (or --passphrase).")
	}
	savedState := strings.TrimSpace(string(savedBytes))
	if savedState == "" {
		return "", errors.New("Passphrase required. Unable to disable terminal echo; supply AGY_BYOK_PASSPHRASE (or --passphrase).")
	}

	rawCmd := exec.Command("stty", "raw", "-echo")
	rawCmd.Stdin = os.Stdin
	if err := rawCmd.Run(); err != nil {
		return "", errors.New("Passphrase required. Unable to enter raw hidden input mode; supply AGY_BYOK_PASSPHRASE (or --passphrase).")
	}
	defer func() {
		restoreCmd := exec.Command("stty", savedState)
		restoreCmd.Stdin = os.Stdin
		_ = restoreCmd.Run()
	}()

	_, _ = io.WriteString(errOut, promptText)
	state := &HiddenPromptState{EscState: "none"}
	buf := make([]byte, 32)
	pending := make([]byte, 0, 36)
	defer func() {
		zeroBytes(buf)
		zeroBytes(pending[:cap(pending)])
	}()
	for {
		n, rErr := os.Stdin.Read(buf)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			pos := 0
			for pos < len(pending) {
				if !utf8.FullRune(pending[pos:]) {
					break
				}
				_, size := utf8.DecodeRune(pending[pos:])
				if size <= 0 {
					size = 1
				}
				pos += size
			}
			if pos > 0 {
				res := ProcessHiddenPromptChunk(state, string(pending[:pos]))
				zeroBytes(pending[:pos])
				rem := copy(pending, pending[pos:])
				pending = pending[:rem]
				if res.Action == "submit" {
					_, _ = io.WriteString(errOut, "\r\n")
					return res.Value, nil
				}
				if res.Action == "cancel" {
					_, _ = io.WriteString(errOut, "\r\n")
					return "", errors.New(res.Reason)
				}
			}
		}
		if rErr != nil {
			if len(pending) > 0 {
				res := ProcessHiddenPromptChunk(state, string(pending))
				zeroBytes(pending)
				pending = pending[:0]
				if res.Action == "submit" {
					_, _ = io.WriteString(errOut, "\r\n")
					return res.Value, nil
				}
				if res.Action == "cancel" {
					_, _ = io.WriteString(errOut, "\r\n")
					return "", errors.New(res.Reason)
				}
			}
			_, _ = io.WriteString(errOut, "\r\n")
			if errors.Is(rErr, io.EOF) {
				return "", errors.New("Prompt cancelled (EOF)")
			}
			return "", rErr
		}
	}
}

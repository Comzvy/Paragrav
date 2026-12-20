package iobus

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const defaultOutputCmdTimeout = 5 * time.Second

// DefaultEventLogPath returns the append-only JSONL file sink path.
func DefaultEventLogPath() string {
	if env := strings.TrimSpace(os.Getenv("AGY_EVENT_LOG")); env != "" {
		return env
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, ".gemini", "events.jsonl")
	}
	return filepath.Join(os.TempDir(), "events.jsonl")
}

// AppendEventToFileSink appends a single JSON event line to logPath (or AGY_EVENT_LOG / ~/.gemini/events.jsonl).
func AppendEventToFileSink(line, logPath string) error {
	target := strings.TrimSpace(logPath)
	if target == "" {
		target = DefaultEventLogPath()
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absTarget), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(absTarget, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(strings.TrimSpace(line) + "\n")
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func runOutputCommand(timeout time.Duration, name string, args ...string) {
	if timeout <= 0 {
		timeout = defaultOutputCmdTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 500 * time.Millisecond
	_ = cmd.Run()
}

// NotifyTray dispatches an event envelope to agy-notify, Android am broadcast, or stdout fallback.
func NotifyTray(env *Envelope, stdout io.Writer) {
	notifyTrayWithTimeout(env, stdout, defaultOutputCmdTimeout)
}

func notifyTrayWithTimeout(env *Envelope, stdout io.Writer, timeout time.Duration) {
	if env == nil {
		return
	}
	msg, _ := env.Data["message"].(string)
	if msg == "" {
		msg, _ = env.Data["url"].(string)
	}
	if msg == "" {
		msg = "Event received: " + env.Event
	}

	if notifyBin, err := exec.LookPath("agy-notify"); err == nil {
		runOutputCommand(timeout, notifyBin, "post", "-t", "Paragrav: "+env.Event, "-m", msg)
		return
	}
	if info, err := os.Stat("/system/bin/am"); err == nil && !info.IsDir() {
		runOutputCommand(timeout, "/system/bin/am", "broadcast", "-a", "com.paragrav.ACTION_NOTIFY", "--es", "title", "Paragrav", "--es", "message", msg)
		return
	}
	if stdout != nil {
		fmt.Fprintf(stdout, "[NOTIFY] %s: %s\n", env.Event, msg)
	}
}

// BroadcastOpenURL emits the Android com.paragrav.ACTION_OPEN_URL broadcast for both com.paragrav and com.paragrav.dev.
func BroadcastOpenURL(env *Envelope) {
	broadcastOpenURLWithTimeout(env, defaultOutputCmdTimeout)
}

func broadcastOpenURLWithTimeout(env *Envelope, timeout time.Duration) {
	if env == nil {
		return
	}
	u, _ := env.Data["url"].(string)
	u = strings.TrimSpace(u)
	if !isValidOpenHTTPURL(u) {
		return
	}
	pkg := strings.TrimSpace(os.Getenv("AGY_APPLICATION_ID"))
	if pkg != "com.paragrav" && pkg != "com.paragrav.dev" {
		if os.Getenv("DEV_MODE") == "1" || strings.Contains(os.Getenv("HOME"), "com.paragrav.dev") {
			pkg = "com.paragrav.dev"
		} else {
			pkg = "com.paragrav"
		}
	}
	if info, err := os.Stat("/system/bin/am"); err == nil && !info.IsDir() {
		runOutputCommand(timeout, "/system/bin/am", "broadcast", "-a", "com.paragrav.ACTION_OPEN_URL", "-p", pkg, "--es", "url", u)
	}
}

package iobus

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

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
	if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(absTarget, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(strings.TrimSpace(line) + "\n")
	return err
}

// NotifyTray dispatches an event envelope to agy-notify, Android am broadcast, or stdout fallback.
func NotifyTray(env *Envelope, stdout io.Writer) {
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
		_ = exec.Command(notifyBin, "post", "-t", "Paragrav: "+env.Event, "-m", msg).Run()
		return
	}
	if info, err := os.Stat("/system/bin/am"); err == nil && !info.IsDir() {
		_ = exec.Command("/system/bin/am", "broadcast", "-a", "com.paragrav.ACTION_NOTIFY", "--es", "title", "Paragrav", "--es", "message", msg).Run()
		return
	}
	if stdout != nil {
		fmt.Fprintf(stdout, "[NOTIFY] %s: %s\n", env.Event, msg)
	}
}

// BroadcastOpenURL emits the Android com.paragrav.ACTION_OPEN_URL broadcast for both com.paragrav and com.paragrav.dev.
func BroadcastOpenURL(env *Envelope) {
	if env == nil {
		return
	}
	u, _ := env.Data["url"].(string)
	if u == "" {
		return
	}
	if info, err := os.Stat("/system/bin/am"); err == nil && !info.IsDir() {
		_ = exec.Command("/system/bin/am", "broadcast", "-a", "com.paragrav.ACTION_OPEN_URL", "-p", "com.paragrav", "--es", "url", u).Run()
		_ = exec.Command("/system/bin/am", "broadcast", "-a", "com.paragrav.ACTION_OPEN_URL", "-p", "com.paragrav.dev", "--es", "url", u).Run()
	}
}

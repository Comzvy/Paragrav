package daemon

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCronAndDuration(t *testing.T) {
	cases := []struct {
		in   string
		want uint64
	}{
		{"4h", 14400},
		{"30m", 1800},
		{"15s", 15},
		{"2d", 172800},
		{"1d", 86400},
		{"60", 60},
	}
	for _, tc := range cases {
		if got, err := ParseDuration(tc.in); err != nil || got != tc.want {
			t.Fatalf("ParseDuration(%q) = (%d, %v), want %d", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"-5s", "NaNs", "infs", "-1"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}

	dt := time.Date(2026, 11, 29, 3, 15, 0, 0, time.Local)
	if !MatchesCron("*/5 3 * * 0", dt) {
		t.Fatal("expected cron match")
	}
	if !MatchesCron("15 1-5 29 11 7", dt) {
		t.Fatal("expected Sunday=7 cron match")
	}
	if MatchesCron("0 3 * * *", dt) {
		t.Fatal("unexpected cron match")
	}

	next, ok := NextMatchUnixSecs("*/5 * * * *", 1796000017)
	if !ok || next <= 1796000017 || next%60 != 0 {
		t.Fatalf("bad NextMatchUnixSecs: %d %v", next, ok)
	}
	if err := ValidateCron("99 99 * * bogus"); err == nil {
		t.Fatal("expected invalid cron to be rejected")
	}
	if err := ValidateCron("0 3 * * *"); err != nil {
		t.Fatalf("expected valid cron: %v", err)
	}
}

func TestTaskCRUDAndClear(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", home+"/usr")

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"task", "add", "--name", "demo", "--interval", "1h", "--command", "echo hi", "--json"}, &out, &errBuf); rc != 0 {
		t.Fatalf("task add failed: rc=%d err=%q", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), `"status": "success"`) {
		t.Fatalf("unexpected add output: %q", out.String())
	}

	out.Reset()
	if rc := Run([]string{"task", "list", "--json"}, &out, &errBuf); rc != 0 || !strings.Contains(out.String(), "demo") {
		t.Fatalf("task list failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	if rc := Run([]string{"task", "pause", "demo"}, &out, &errBuf); rc != 0 {
		t.Fatalf("task pause failed: %d", rc)
	}
	out.Reset()
	if rc := Run([]string{"task", "list", "--active-only", "--json"}, &out, &errBuf); rc != 0 || strings.Contains(out.String(), "demo") {
		t.Fatalf("paused task should be hidden from --active-only: %q", out.String())
	}
	out.Reset()
	if rc := Run([]string{"task", "resume", "demo"}, &out, &errBuf); rc != 0 {
		t.Fatalf("task resume failed: %d", rc)
	}
	out.Reset()
	if rc := Run([]string{"task", "remove", "demo"}, &out, &errBuf); rc != 0 {
		t.Fatalf("task remove failed: %d", rc)
	}
	out.Reset()
	if rc := Run([]string{"clear", "--json"}, &out, &errBuf); rc != 0 || !strings.Contains(out.String(), "cleared") {
		t.Fatalf("clear failed: %q", out.String())
	}
}

func TestTaskAddRejectsBadSchedules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", home+"/usr")

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"task", "add", "--delay", "2d", "--command", "echo hi"}, &out, &errBuf); rc != 0 {
		t.Fatalf("2d delay should be accepted: rc=%d err=%q", rc, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"task", "add", "--interval", "1d", "--command", "echo hi"}, &out, &errBuf); rc != 0 {
		t.Fatalf("1d interval should be accepted: rc=%d err=%q", rc, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"task", "add", "--delay", "nope", "--command", "echo hi"}, &out, &errBuf); rc == 0 {
		t.Fatal("invalid delay must be rejected")
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"task", "add", "--interval", "bogus", "--command", "echo hi"}, &out, &errBuf); rc == 0 {
		t.Fatal("invalid interval must be rejected")
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"task", "add", "--cron", "99 99 * * bogus", "--command", "echo hi"}, &out, &errBuf); rc == 0 {
		t.Fatal("invalid cron must be rejected")
	}
}

func TestTimedOutTaskAlwaysEnds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix process groups")
	}
	cmd := exec.Command("sh", "-c", "setsid sleep 8")
	start := time.Now()
	outcome := runWithTimeout(cmd, 1*time.Second)
	elapsed := time.Since(start)
	if !outcome.timedOut {
		t.Fatalf("expected timeout, got %+v", outcome)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timed-out task blocked for %s", elapsed)
	}
}

func TestWebhookUsesCurrentTaskToken(t *testing.T) {
	tasks := []map[string]any{
		{
			"id":      "old",
			"enabled": true,
			"trigger": map[string]any{"type": "webhook", "port": float64(45199), "token": "old-token"},
		},
	}
	got := matchWebhookTask(tasks, 45199)
	if got == nil || strField(got["trigger"].(map[string]any), "token") != "old-token" {
		t.Fatalf("expected original webhook task, got %#v", got)
	}
	tasks[0] = map[string]any{
		"id":      "new",
		"enabled": true,
		"trigger": map[string]any{"type": "webhook", "port": float64(45199), "token": "new-token"},
	}
	got = matchWebhookTask(tasks, 45199)
	if got == nil || strField(got, "id") != "new" {
		t.Fatalf("expected replacement task, got %#v", got)
	}
	if strField(got["trigger"].(map[string]any), "token") != "new-token" {
		t.Fatal("webhook lookup must use the current task token")
	}
	if matchWebhookTask(nil, 45199) != nil {
		t.Fatal("missing webhook task should not match")
	}
}

func TestDaemonInstanceLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix flock")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", filepath.Join(home, "usr"))
	p := ResolvePaths()
	f, err := acquireDaemonInstanceLock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		flockUn(f)
		_ = f.Close()
	}()
	if !daemonInstanceHeld(p) {
		t.Fatal("expected daemon lock to be held")
	}
	if _, err := acquireDaemonInstanceLock(p); err == nil {
		t.Fatal("second daemon instance lock must fail")
	}
}

func TestGitHubTriggerRequiresNewerID(t *testing.T) {
	if githubIDIsNewer(10, 9) {
		t.Fatal("closing the newest item must not look like a newer ID")
	}
	if !githubIDIsNewer(10, 11) {
		t.Fatal("a strictly newer ID should fire")
	}
	if githubIDIsNewer(0, 11) {
		t.Fatal("the first observed ID should only be recorded")
	}
}

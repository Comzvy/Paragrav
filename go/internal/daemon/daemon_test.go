package daemon

import (
	"bytes"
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

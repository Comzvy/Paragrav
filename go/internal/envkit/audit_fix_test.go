package envkit

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandLogRedactsCapsAndKeepsHistoryAfterHugeControlChars(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("AGY_GATEWAY_TOKEN", "gateway-secret-token-value")

	secret := "sk-live-secret-value-123456"
	v := false
	rec := RunShellCommand("printf '%s\\n' '"+secret+"' && printf 'Authorization: Bearer ya29.leakedTokenValue99\\n'", "", nil, 10, "test", &v, io.Discard)
	if rec.ExitCode != 0 {
		t.Fatalf("command failed: %+v", rec)
	}
	if !strings.Contains(rec.Stdout, secret) {
		t.Fatalf("live command output should keep the original text, got %q", rec.Stdout)
	}

	raw, err := os.ReadFile(filepath.Join(tmpHome, "logs", "commands.jsonl"))
	if err != nil {
		t.Fatalf("read command log: %v", err)
	}
	logged := string(raw)
	if strings.Contains(logged, secret) || strings.Contains(logged, "ya29.leakedTokenValue99") || strings.Contains(logged, "gateway-secret-token-value") {
		t.Fatalf("command log kept a secret: %s", logged)
	}
	if !strings.Contains(logged, "[REDACTED]") {
		t.Fatalf("expected redacted marker in log: %s", logged)
	}

	huge := CommandRecord{
		ID:     "cmd_huge_controls",
		Cmd:    "print-controls --api-key " + secret,
		Stdout: strings.Repeat("\x01", 1024*1024),
		Stderr: "password=hunter2secret",
		Status: "SUCCESS",
		Source: "test",
	}
	appendCommandLog(filepath.Join(tmpHome, "logs"), huge)

	follow := RunShellCommand("printf 'after-huge\\n'", "", nil, 10, "test", &v, io.Discard)
	if follow.ExitCode != 0 {
		t.Fatalf("follow-up command failed: %+v", follow)
	}

	recent := ListRecentCommands(5)
	if len(recent) == 0 {
		t.Fatal("expected recent commands after oversized control-character record")
	}
	foundFollow := false
	for _, r := range recent {
		if strings.Contains(r.Stdout, "after-huge") {
			foundFollow = true
		}
		if len(r.Stdout) > maxLoggedFieldBytes+32 {
			t.Fatalf("stored stdout exceeded cap: %d", len(r.Stdout))
		}
		if strings.Contains(r.Cmd, secret) || strings.Contains(r.Stdout, secret) {
			t.Fatalf("recent history leaked secret: %+v", r)
		}
	}
	if !foundFollow {
		t.Fatalf("newer command missing from history after huge line: %+v", recent)
	}

	logRaw, err := os.ReadFile(filepath.Join(tmpHome, "logs", "commands.jsonl"))
	if err != nil {
		t.Fatalf("read rotated/current log: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(logRaw)), "\n") {
		if len(line) > maxLoggedLineBytes {
			t.Fatalf("log line exceeded cap: %d", len(line))
		}
		if strings.Contains(line, "\x01") {
			t.Fatal("control characters were written raw into the command log")
		}
	}
}

func TestCommandLogRotatesAndListRecentReadsBackups(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	logDir := filepath.Join(tmpHome, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}

	payload := strings.Repeat("a", 60*1024)
	for i := 0; i < 24; i++ {
		appendCommandLog(logDir, CommandRecord{
			ID:     "cmd_rot_" + string(rune('a'+i)),
			Cmd:    "echo rotate",
			Stdout: payload,
			Status: "SUCCESS",
			Source: "test",
		})
	}

	if _, err := os.Stat(filepath.Join(logDir, "commands.jsonl.1")); err != nil {
		t.Fatalf("expected commands.jsonl to rotate: %v", err)
	}
	info, err := os.Stat(filepath.Join(logDir, "commands.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxCommandsLogFileBytes {
		t.Fatalf("current command log grew past rotation limit: %d", info.Size())
	}

	recent := ListRecentCommands(3)
	if len(recent) != 3 {
		t.Fatalf("expected 3 recent records across rotated files, got %d", len(recent))
	}
	if recent[2].ID != "cmd_rot_"+string(rune('a'+23)) {
		t.Fatalf("newest rotated record missing: %+v", recent)
	}
}

func TestListRecentCommandsSkipsLegacyOversizedLine(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	logDir := filepath.Join(tmpHome, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(logDir, "commands.jsonl")
	var buf bytes.Buffer
	first, _ := json.Marshal(CommandRecord{ID: "before", Cmd: "echo before", Status: "SUCCESS"})
	buf.Write(first)
	buf.WriteByte('\n')
	buf.WriteString(strings.Repeat("x", maxJSONLScanLineBytes+64))
	buf.WriteByte('\n')
	after, _ := json.Marshal(CommandRecord{ID: "after", Cmd: "echo after", Status: "SUCCESS"})
	buf.Write(after)
	buf.WriteByte('\n')
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	recent := ListRecentCommands(5)
	if len(recent) != 2 || recent[0].ID != "before" || recent[1].ID != "after" {
		t.Fatalf("expected history to survive a legacy oversized line, got %+v", recent)
	}
}

func TestSystemCLIJSONFailuresReturnNonZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "gateway refused"})
	}))
	defer srv.Close()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGY_GATEWAY_URL", srv.URL+"/gateway")
	t.Setenv("AGY_GATEWAY_TOKEN", strings.Repeat("b", 64))
	t.Setenv("DEV_MODE", "")

	cases := [][]string{
		{"--json", "info"},
		{"--json", "notify", "-m", "hello"},
		{"--json", "open", "https://example.invalid"},
		{"--json", "wakelock", "on"},
		{"--json", "clipboard", "get"},
		{"--json", "clipboard", "set", "text"},
		{"info"},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		code := RunSystemCLI(args, strings.NewReader(""), &stdout, &stderr)
		if code == 0 {
			t.Fatalf("RunSystemCLI(%v) returned 0 on failure; stdout=%s stderr=%s", args, stdout.String(), stderr.String())
		}
	}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "battery": 50, "text": "clip"})
	}))
	defer okSrv.Close()
	t.Setenv("AGY_GATEWAY_URL", okSrv.URL+"/gateway")
	var stdout, stderr bytes.Buffer
	if code := RunSystemCLI([]string{"--json", "info"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("successful --json info returned %d: %s", code, stdout.String())
	}
}

func TestSendCommandUsesOnlyPublishedGatewayPort(t *testing.T) {
	published := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "published gateway down", http.StatusBadGateway)
	}))
	defer published.Close()

	altHits := 0
	alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		altHits++
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer alt.Close()

	tmpHome := t.TempDir()
	logsDir := filepath.Join(tmpHome, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	port := strings.TrimPrefix(published.URL, "http://127.0.0.1:")
	if err := os.WriteFile(filepath.Join(logsDir, "gateway.port"), []byte(port+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "gateway.token"), []byte(strings.Repeat("c", 64)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", tmpHome)
	t.Setenv("AGY_GATEWAY_URL", "")
	t.Setenv("AGY_GATEWAY_TOKEN", "")
	t.Setenv("DEV_MODE", "")
	t.Setenv("AGY_APPLICATION_ID", "")

	res := SendCommand("clipboard", map[string]any{"action": "set", "text": "private clipboard"}, "", "")
	if ok, _ := res["ok"].(bool); ok {
		t.Fatalf("expected published gateway failure, got %+v", res)
	}
	if altHits != 0 {
		t.Fatalf("alternate listener received %d request(s)", altHits)
	}

	// Also prove the old hardcoded fallback ports are not contacted.
	for _, fallbackPort := range []string{"45260", "45261"} {
		ln, err := net.Listen("tcp", "127.0.0.1:"+fallbackPort)
		if err != nil {
			continue
		}
		got := make(chan struct{}, 1)
		go func() {
			_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(1500 * time.Millisecond))
			conn, acceptErr := ln.Accept()
			if acceptErr == nil {
				_ = conn.Close()
				got <- struct{}{}
			}
		}()
		_ = SendCommand("clipboard", map[string]any{"action": "get"}, "", "")
		select {
		case <-got:
			_ = ln.Close()
			t.Fatalf("SendCommand contacted fallback port %s", fallbackPort)
		case <-time.After(200 * time.Millisecond):
		}
		_ = ln.Close()
	}
}

package envkit

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContextAndEnvBuilder(t *testing.T) {
	t.Setenv("AGY_APPLICATION_ID", "")
	t.Setenv("APPLICATION_ID", "")
	t.Setenv("DEV_MODE", "")

	if got := GetApplicationID(); got != "com.paragrav" {
		t.Fatalf("default app id = %q, want com.paragrav", got)
	}
	paths, err := LoadPaths("", "")
	if err != nil {
		t.Fatalf("LoadPaths: %v", err)
	}
	if paths["app_root"] != "/data/user/0/com.paragrav/files" {
		t.Fatalf("app_root = %q", paths["app_root"])
	}

	t.Setenv("DEV_MODE", "1")
	if got := GetApplicationID(); got != "com.paragrav.dev" {
		t.Fatalf("DEV_MODE app id = %q, want com.paragrav.dev", got)
	}

	sub1, err := ResolveSubpath("runtime", "bin/test", "", "com.paragrav.custom")
	sub2, err2 := ResolveSubpath("runtime", "/bin/test", "", "com.paragrav.custom")
	if err != nil || err2 != nil || sub1 != sub2 || sub2 != "/data/user/0/com.paragrav.custom/files/runtime/bin/test" {
		t.Fatalf("ResolveSubpath mismatch: %q vs %q (%v, %v)", sub1, sub2, err, err2)
	}

	env, err := BuildProcessEnv("", "com.paragrav", map[string]string{"CUSTOM_VAR": "test1234"})
	if err != nil {
		t.Fatalf("BuildProcessEnv: %v", err)
	}
	if env["LANG"] != "C.UTF-8" || env["GODEBUG"] != "netdns=go" || env["PREFIX"] != "/data/user/0/com.paragrav/files/usr" ||
		env["GIT_CONFIG_NOSYSTEM"] != "1" || env["CUSTOM_VAR"] != "test1234" {
		t.Fatalf("unexpected process env: %+v", env)
	}
}

func TestDiagnosticsAndLogging(t *testing.T) {
	tmp := t.TempDir()
	pf := RunPreflight(tmp, 1)
	if !pf.SpaceOK || !pf.WriteOK {
		t.Fatalf("expected temp dir preflight space & write ok: %+v", pf)
	}

	pc := CheckPortAvailable(0, "127.0.0.1")
	if !pc.Available {
		t.Fatalf("expected ephemeral port available: %+v", pc)
	}

	logFile := filepath.Join(tmp, "test.jsonl")
	var out, errOut bytes.Buffer
	Log("INFO", "TEST", "Testing message", map[string]any{"step": 1}, logFile, &out, &errOut)
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read logFile: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &rec); err != nil {
		t.Fatalf("invalid jsonl: %v", err)
	}
	if rec["level"] != "INFO" || rec["tag"] != "TEST" || rec["msg"] != "Testing message" {
		t.Fatalf("unexpected log record: %+v", rec)
	}

	snapFile := filepath.Join(tmp, "crash.json")
	written, err := RecordCrashSnapshot("Fatal test error", snapFile, map[string]any{"culprit": "test"})
	if err != nil {
		t.Fatalf("RecordCrashSnapshot: %v", err)
	}
	snapRaw, err := os.ReadFile(written)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var snap map[string]any
	if err := json.Unmarshal(snapRaw, &snap); err != nil || snap["error"] != "Fatal test error" {
		t.Fatalf("unexpected crash snapshot: %v / %+v", err, snap)
	}
}

func TestGatewayBridgeAndClipboard(t *testing.T) {
	expectedToken := strings.Repeat("a", 64)
	storedClip := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(GatewayTokenHeader) != expectedToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error":"unauthorized"}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/gateway/logs" {
			_, _ = w.Write([]byte(`{"ok":true,"logs":[{"msg":"hello"}]}`))
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["command"] == "clipboard" {
			payload, _ := req["payload"].(map[string]any)
			if payload["action"] == "set" {
				storedClip, _ = payload["text"].(string)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "length": len(storedClip)})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "text": storedClip})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "echo": req["command"]})
	}))
	defer srv.Close()

	tmpHome := t.TempDir()
	logsDir := filepath.Join(tmpHome, "logs")
	_ = os.MkdirAll(logsDir, 0o755)
	port := strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
	_ = os.WriteFile(filepath.Join(logsDir, "gateway.port"), []byte(port+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(logsDir, "gateway.token"), []byte(expectedToken+"\n"), 0o600)

	t.Setenv("HOME", tmpHome)
	t.Setenv("AGY_GATEWAY_TOKEN", "")
	t.Setenv("AGY_GATEWAY_URL", "")

	if got := ResolveGatewayToken(nil); got != expectedToken {
		t.Fatalf("ResolveGatewayToken = %q", got)
	}

	res := SendCommand("system_info", nil, srv.URL+"/gateway", "")
	if ok, _ := res["ok"].(bool); !ok || res["echo"] != "system_info" {
		t.Fatalf("SendCommand failed: %+v", res)
	}

	bad := SendCommand("system_info", nil, srv.URL+"/gateway", "wrong")
	if fb, _ := bad["fallback"].(bool); !fb {
		t.Fatalf("expected fallback on 401: %+v", bad)
	}

	// Clipboard round-trip including unicode, newlines, quotes, control chars, and non-UTF8 bytes
	samples := []string{
		"3E78-1CD1",
		"",
		"\n",
		"line1\nline2\n\n",
		`back\slash"quote\"end`,
		"ctrl:\x1b[31mred\x1b[0m\x08\x0c\r\t!",
		"unicode: café 日本語 😀\n",
	}
	for _, s := range samples {
		var errBuf bytes.Buffer
		if rc := RunClipboardSet(nil, strings.NewReader(s), &errBuf); rc != 0 {
			t.Fatalf("RunClipboardSet(%q) rc=%d err=%s", s, rc, errBuf.String())
		}
		var outBuf bytes.Buffer
		if rc := RunClipboardGet(&outBuf, &errBuf); rc != 0 {
			t.Fatalf("RunClipboardGet rc=%d err=%s", rc, errBuf.String())
		}
		if outBuf.String() != s {
			t.Fatalf("clipboard mismatch: got %q want %q", outBuf.String(), s)
		}
	}

	// Invalid UTF-8 bytes replaced with U+FFFD
	var errBuf bytes.Buffer
	if rc := RunClipboardSet(nil, bytes.NewReader([]byte("raw\xff\xfebytes")), &errBuf); rc != 0 {
		t.Fatalf("binary RunClipboardSet failed: %d", rc)
	}
	if storedClip != "raw\uFFFD\uFFFDbytes" {
		t.Fatalf("binary stdin got %q", storedClip)
	}

	// Default gateway URL fallback when gateway.port is absent
	emptyHome := t.TempDir()
	t.Setenv("HOME", emptyHome)
	t.Setenv("PREFIX", "")
	t.Setenv("AGY_LOG_DIR", "")
	t.Setenv("AGY_APPLICATION_ID", "")
	t.Setenv("DEV_MODE", "")
	if got := ResolveGatewayURL(); got != "http://127.0.0.1:45260/gateway" {
		t.Fatalf("ResolveGatewayURL() default = %q, want http://127.0.0.1:45260/gateway", got)
	}
	t.Setenv("DEV_MODE", "1")
	if got := ResolveGatewayURL(); got != "http://127.0.0.1:45261/gateway" {
		t.Fatalf("ResolveGatewayURL() dev = %q, want http://127.0.0.1:45261/gateway", got)
	}
}

func TestResolveSubpathRejectsTraversal(t *testing.T) {
	if _, err := ResolveSubpath("runtime", "../../etc/passwd", "", "com.paragrav"); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
	if _, err := ResolveSubpath("runtime", "bin/\x00evil", "", "com.paragrav"); err == nil {
		t.Fatal("expected NUL byte in path to be rejected")
	}
	got, err := ResolveSubpath("runtime", "bin/../lib/x.so", "", "com.paragrav")
	if err != nil || got != "/data/user/0/com.paragrav/files/runtime/lib/x.so" {
		t.Fatalf("expected valid internal relative path, got %q (%v)", got, err)
	}
}

func TestTruncateRunesAndRecentCommandsRing(t *testing.T) {
	// Multibyte UTF-8 must not split a rune
	s := strings.Repeat("日", 20)
	tr := truncateRunes(s, 10)
	if len([]rune(tr)) != 10 || !strings.HasSuffix(tr, "...") {
		t.Fatalf("unexpected rune truncation: %q", tr)
	}

	tmpHome := t.TempDir()
	logsDir := filepath.Join(tmpHome, "logs")
	_ = os.MkdirAll(logsDir, 0o755)
	var lines []string
	for i := 1; i <= 7; i++ {
		b, _ := json.Marshal(CommandRecord{ID: string(rune('a' + i - 1)), Cmd: "echo"})
		lines = append(lines, string(b))
	}
	_ = os.WriteFile(filepath.Join(logsDir, "commands.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	t.Setenv("HOME", tmpHome)

	recent := ListRecentCommands(3)
	if len(recent) != 3 || recent[0].ID != "e" || recent[1].ID != "f" || recent[2].ID != "g" {
		t.Fatalf("unexpected ring buffer result: %+v", recent)
	}
}

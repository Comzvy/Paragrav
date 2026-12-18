package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestReservedPortsRejected(t *testing.T) {
	tmp := t.TempDir()
	for _, reserved := range []int{45257, 45258} {
		err := StartCore(StartOptions{RuntimeDir: tmp, Port: reserved}, &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Fatalf("expected reserved port %d to be rejected, got: %v", reserved, err)
		}
	}
}

func TestProbeServerHTTPAndFailFastDeadPID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized) // 401 still proves server is UP
	}))
	defer srv.Close()

	portStr := strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
	port, _ := strconv.Atoi(portStr)

	var out, errOut bytes.Buffer
	if !ProbeServer(port, 5, "", &out, &errOut) {
		t.Fatalf("expected probe to succeed on HTTP 401, stderr=%s", errOut.String())
	}

	// Dead PID should fail-fast immediately
	out.Reset()
	errOut.Reset()
	if ProbeServer(59997, 10, "99999999", &out, &errOut) {
		t.Fatal("expected probe with dead PID to fail-fast")
	}
	if !strings.Contains(errOut.String(), "Fail-fast") {
		t.Fatalf("expected fail-fast error message, got %q", errOut.String())
	}
}

func TestVerifyPristineBinaryAndAtomicCache(t *testing.T) {
	tmp := t.TempDir()
	payload := []byte("pristine-core-test-payload")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	binPath := filepath.Join(tmp, "language_server")
	_ = os.WriteFile(binPath, payload, 0o755)
	specPath := filepath.Join(tmp, "checksums.json")
	spec := fmt.Sprintf(`{"binary":{"filename":"language_server","sha256":%q,"size":%d}}`, hexSum, len(payload))
	_ = os.WriteFile(specPath, []byte(spec), 0o644)

	gotSHA, err := VerifyPristineBinary(binPath, specPath)
	if err != nil || gotSHA != hexSum {
		t.Fatalf("VerifyPristineBinary failed: sha=%q err=%v", gotSHA, err)
	}

	// Corrupt payload -> fail closed
	_ = os.WriteFile(binPath, []byte("corrupted"), 0o755)
	if _, err := VerifyPristineBinary(binPath, specPath); err == nil {
		t.Fatal("expected VerifyPristineBinary to fail on mismatch")
	}

	// AtomicCacheWrite
	src := filepath.Join(tmp, "src.bin")
	dst := filepath.Join(tmp, "cache", "cached.bin")
	_ = os.WriteFile(src, payload, 0o644)
	if err := AtomicCacheWrite(src, dst); err != nil {
		t.Fatalf("AtomicCacheWrite: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, payload) {
		t.Fatalf("cached bytes mismatch")
	}
}

func TestStopCorePIDRecyclingProtection(t *testing.T) {
	tmp := t.TempDir()
	// Write our own PID (not language_server) -> StopCore must refuse to kill and clean stale files.
	pidFile := filepath.Join(tmp, "standalone.pid")
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)

	var out, errOut bytes.Buffer
	if err := StopCore(tmp, &out, &errOut); err != nil {
		t.Fatalf("StopCore returned error: %v", err)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatal("expected stale pid file to be cleaned up")
	}
}

func TestInvalidPortAndCLIGuards(t *testing.T) {
	tmp := t.TempDir()
	for _, bad := range []int{-1, 65536, 99999} {
		err := StartCore(StartOptions{RuntimeDir: tmp, Port: bad}, &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "invalid port") {
			t.Fatalf("expected invalid port %d error, got: %v", bad, err)
		}
	}

	var out, errOut bytes.Buffer
	if code := Run([]string{"prepare", "--core-dir"}, &out, &errOut); code == 0 {
		t.Fatal("expected non-zero exit when --core-dir lacks value")
	}
	errOut.Reset()
	if code := Run([]string{"probe", "notaport"}, &out, &errOut); code == 0 {
		t.Fatal("expected non-zero exit for invalid probe port")
	}
	errOut.Reset()
	if code := Run([]string{"e2e", tmp, "70000"}, &out, &errOut); code == 0 {
		t.Fatal("expected non-zero exit for out-of-range e2e port")
	}
}

func TestMatchesStandaloneCoreCmdlineExactPort(t *testing.T) {
	cmd := "/rt/bin/ld --preload /rt/lib/liblse_compat.so /rt/bin/language_server --standalone --http_server_port 45259 --app_data_dir antigravity-app-standalone"
	if !matchesStandaloneCoreCmdline(cmd, 45259) {
		t.Fatal("expected exact port 45259 to match")
	}
	if matchesStandaloneCoreCmdline(cmd, 4525) {
		t.Fatal("substring port 4525 must not match 45259")
	}
	if matchesStandaloneCoreCmdline(strings.ReplaceAll(cmd, "antigravity-app-standalone", "antigravity-app"), 45259) {
		t.Fatal("primary IDE core must not match standalone matcher")
	}
}

func TestResolveCSRFTokenRandomAndPreserved(t *testing.T) {
	tok1, err := resolveCSRFToken(map[string]string{})
	if err != nil {
		t.Fatalf("resolveCSRFToken #1: %v", err)
	}
	tok2, err := resolveCSRFToken(map[string]string{"ANTIGRAVITY_SERVER_CSRF_TOKEN": "   "})
	if err != nil {
		t.Fatalf("resolveCSRFToken #2: %v", err)
	}
	if len(tok1) != 64 || len(tok2) != 64 {
		t.Fatalf("expected 64-hex random CSRF tokens, got lens %d and %d", len(tok1), len(tok2))
	}
	if tok1 == tok2 || tok1 == "test-csrf-token-12345" {
		t.Fatalf("CSRF token was static or repeated: %q vs %q", tok1, tok2)
	}
	for _, r := range tok1 {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			t.Fatalf("non-hex rune %q in generated CSRF token %q", r, tok1)
		}
	}

	caller := "caller-supplied-token-abc"
	got, err := resolveCSRFToken(map[string]string{"ANTIGRAVITY_SERVER_CSRF_TOKEN": caller})
	if err != nil || got != caller {
		t.Fatalf("expected caller-supplied CSRF token preserved, got %q (err=%v)", got, err)
	}
}

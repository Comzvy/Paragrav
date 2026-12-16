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

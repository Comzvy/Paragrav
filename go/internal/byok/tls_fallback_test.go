package byok

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveFallbackCertFile(t *testing.T) {
	tmp := t.TempDir()
	home := tmp
	prefix := filepath.Join(home, "usr")
	prefixCert := filepath.Join(prefix, "etc", "tls", "cert.pem")
	runtimeCert := filepath.Join(home, "runtime", "certs", "ca-certificates.crt")
	exePath := filepath.Join(prefix, "bin", "agy-svc")

	if err := os.MkdirAll(filepath.Dir(prefixCert), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(runtimeCert), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefixCert, []byte("cert-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimeCert, []byte("cert-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	makeEnv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	// Respects explicit SSL_CERT_FILE / SSL_CERT_DIR.
	if got := resolveFallbackCertFile("linux", makeEnv(map[string]string{"SSL_CERT_FILE": "/custom.pem", "PREFIX": prefix}), exePath); got != "" {
		t.Fatalf("expected empty when SSL_CERT_FILE is set, got %q", got)
	}
	if got := resolveFallbackCertFile("linux", makeEnv(map[string]string{"SSL_CERT_DIR": "/custom/certs", "PREFIX": prefix}), exePath); got != "" {
		t.Fatalf("expected empty when SSL_CERT_DIR is set, got %q", got)
	}

	// No-op on non-linux/android OS.
	if got := resolveFallbackCertFile("windows", makeEnv(map[string]string{"PREFIX": prefix}), exePath); got != "" {
		t.Fatalf("expected empty on windows, got %q", got)
	}

	// Resolves from PREFIX, HOME, or executable path when no standard /etc cert exists.
	hasSystemCert := false
	for _, p := range standardSystemCertFiles {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			hasSystemCert = true
			break
		}
	}
	if hasSystemCert {
		t.Skip("host has standard system CA bundle; skipping missing-/etc fallback assertion")
	}

	if got := resolveFallbackCertFile("linux", makeEnv(map[string]string{"PREFIX": prefix}), ""); got != prefixCert {
		t.Fatalf("PREFIX fallback: expected %q, got %q", prefixCert, got)
	}
	if got := resolveFallbackCertFile("linux", makeEnv(map[string]string{"HOME": home}), ""); got != runtimeCert {
		t.Fatalf("HOME fallback: expected %q, got %q", runtimeCert, got)
	}
	if got := resolveFallbackCertFile("linux", makeEnv(map[string]string{}), exePath); got != prefixCert {
		t.Fatalf("exePath fallback: expected %q, got %q", prefixCert, got)
	}
}

package testrunner

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTestCert(t *testing.T, path string, notAfter time.Time) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(path, pemBytes, 0o644); err != nil {
		t.Fatalf("write cert: %v", err)
	}
}

func TestCheckBundledCertExpiry(t *testing.T) {
	tmp := t.TempDir()
	now := time.Now()

	okCert := filepath.Join(tmp, "ok.pem")
	writeTestCert(t, okCert, now.Add(90*24*time.Hour))
	days, warn, err := CheckBundledCertExpiry(okCert, now)
	if err != nil || warn != "" || days < 85 {
		t.Fatalf("expected valid cert: days=%d warn=%q err=%v", days, warn, err)
	}

	warnCert := filepath.Join(tmp, "warn.pem")
	writeTestCert(t, warnCert, now.Add(45*24*time.Hour))
	_, warn, err = CheckBundledCertExpiry(warnCert, now)
	if err != nil || warn == "" {
		t.Fatalf("expected 60d warning: warn=%q err=%v", warn, err)
	}

	expCert := filepath.Join(tmp, "exp.pem")
	writeTestCert(t, expCert, now.Add(10*24*time.Hour))
	if _, _, err := CheckBundledCertExpiry(expCert, now); err == nil {
		t.Fatal("expected <30d cert to fail closed")
	}
}

func TestCheckNoHasSelectors(t *testing.T) {
	tmp := t.TempDir()
	_ = os.MkdirAll(filepath.Join(tmp, "web", "src", "patches", "demo"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "web", "jetbox.css"), []byte(".btn { color: red; }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "web", "src", "patches", "demo", "styles.js"), []byte("const css = '.a { opacity: 1 }';\n"), 0o644)

	v, err := CheckNoHasSelectors(tmp)
	if err != nil || len(v) != 0 {
		t.Fatalf("expected zero :has() violations, got %v (%v)", v, err)
	}

	_ = os.WriteFile(filepath.Join(tmp, "web", "jetbox.css"), []byte(".card:has(.x) { display: none; }\n"), 0o644)
	v, err = CheckNoHasSelectors(tmp)
	if err != nil || len(v) != 1 {
		t.Fatalf("expected 1 :has() violation, got %v (%v)", v, err)
	}
}

func TestV9FailClosedOnSkippedJVMTests(t *testing.T) {
	tmp := t.TempDir()
	_ = os.MkdirAll(filepath.Join(tmp, "app", "src", "main", "res", "raw"), 0o755)
	writeTestCert(t, filepath.Join(tmp, "app", "src", "main", "res", "raw", "agy_core_cert.pem"), time.Now().Add(120*24*time.Hour))

	// Run only kotlin gate against empty project with no gradlew -> must record SKIP and fail closed under V9
	t.Setenv("AGY_ALLOW_JVM_SKIP", "")
	t.Setenv("AGY_ALLOW_JAVA_SKIP", "")
	t.Setenv("PATH", "")

	var out, errOut bytes.Buffer
	sum := RunSuite(Options{ProjectRoot: tmp, Only: "kotlin", AllowJVMSkip: false}, &out, &errOut)
	if !sum.JVMSkipped || sum.OK {
		t.Fatalf("expected V9 fail-closed when JVM tests skip: %+v", sum)
	}

	out.Reset()
	errOut.Reset()
	sumOptOut := RunSuite(Options{ProjectRoot: tmp, Only: "kotlin", AllowJVMSkip: true}, &out, &errOut)
	if !sumOptOut.JVMSkipped || !sumOptOut.OK {
		t.Fatalf("expected opt-out to succeed with skip recorded: %+v", sumOptOut)
	}
}

func TestRunCLIValidatesOnlyAndMissingValues(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"--only", "nonexistent"}, &out, &errOut); code != 2 {
		t.Fatalf("expected exit 2 for unknown gate, got %d", code)
	}
	errOut.Reset()
	if code := Run([]string{"--only"}, &out, &errOut); code != 2 {
		t.Fatalf("expected exit 2 for missing --only value, got %d", code)
	}
	errOut.Reset()
	if code := Run([]string{"--root"}, &out, &errOut); code != 2 {
		t.Fatalf("expected exit 2 for missing --root value, got %d", code)
	}
}

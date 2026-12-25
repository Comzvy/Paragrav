package opencode

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIsAllowedURL(t *testing.T) {
	if !IsAllowedURL("https://api.github.com/repos/anomalyco/opencode/releases/latest", false) {
		t.Fatal("expected api.github.com allowed")
	}
	if !IsAllowedURL("https://github.com/anomalyco/opencode/releases/download/v1/opencode-windows-x64.zip", false) {
		t.Fatal("expected github.com allowed")
	}
	if IsAllowedURL("http://github.com/anomalyco/opencode", false) {
		t.Fatal("expected http rejected")
	}
	if IsAllowedURL("https://github.com.evil.com/opencode.zip", false) {
		t.Fatal("expected lookalike host rejected")
	}
	if !IsAllowedURL("http://127.0.0.1:12345/x.zip", true) {
		t.Fatal("expected loopback allowed in test mode")
	}
}

func TestDownloaderExtractsAndVerifiesSHA(t *testing.T) {
	pe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...)
	zipBytes := makeTestZip(t, map[string][]byte{"opencode.exe": pe})
	sum := sha256.Sum256(zipBytes)
	sha := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.1.0",
				"assets": []map[string]any{{
					"name":                 "opencode-windows-x64.zip",
					"browser_download_url": srv.URL + "/opencode-windows-x64.zip",
					"digest":               "sha256:" + sha,
				}},
			})
		case "/opencode-windows-x64.zip":
			w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dl := NewDownloader(DownloaderOptions{
		InstallDir:     dir,
		ReleasesAPIURL: srv.URL + "/latest",
		AllowTestHosts: true,
	})
	if !dl.StartAsync("", "") {
		t.Fatal("expected StartAsync to succeed")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := dl.Status()
		if !st.Running {
			if st.State != "installed" {
				t.Fatalf("expected installed, got state=%s err=%s", st.State, st.LastError)
			}
			if _, err := os.Stat(filepath.Join(dir, "opencode.exe")); err != nil {
				t.Fatalf("opencode.exe missing: %v", err)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for download")
}

func TestImportLocalValidatesMZ(t *testing.T) {
	dir := t.TempDir()
	dl := NewDownloader(DownloaderOptions{InstallDir: dir})
	bad := filepath.Join(dir, "bad.exe")
	_ = os.WriteFile(bad, []byte("not a PE file"), 0o600)
	if _, err := dl.ImportLocal(bad); err == nil {
		t.Fatal("expected invalid PE rejected")
	}
	good := filepath.Join(dir, "good.exe")
	_ = os.WriteFile(good, append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...), 0o600)
	dst, err := dl.ImportLocal(good)
	if err != nil {
		t.Fatalf("expected valid PE import: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("imported binary missing: %v", err)
	}
}

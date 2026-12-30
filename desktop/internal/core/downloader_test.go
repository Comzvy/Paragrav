package core

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseWindowsInstallerManifest(t *testing.T) {
	raw := []byte("version: 2.42.0\r\nfiles:\r\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-6194469217894400/windows-x64/Antigravity-x64.exe\r\n    sha512: ABCDEF==\r\n    size: 195000000\r\npath: Antigravity-x64.exe\r\n")
	info, err := ParseWindowsInstallerManifest(raw)
	if err != nil {
		t.Fatalf("ParseWindowsInstallerManifest failed: %v", err)
	}
	if info.Version != "2.42.0" {
		t.Fatalf("expected version 2.42.0, got %q", info.Version)
	}
	if !strings.HasSuffix(info.URL, "/Antigravity-x64.exe") {
		t.Fatalf("unexpected url: %q", info.URL)
	}
	if info.SHA512 != "ABCDEF==" {
		t.Fatalf("unexpected sha512: %q", info.SHA512)
	}
	if info.Size != 195000000 {
		t.Fatalf("unexpected size: %d", info.Size)
	}

	if _, err := ParseWindowsInstallerManifest([]byte("version: 2.42.0\n")); err == nil {
		t.Fatalf("expected error for manifest missing installer URL")
	}
}

func TestIsAllowedCoreURL(t *testing.T) {
	allow := []string{
		DefaultCoreManifestURL,
		"https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-123/windows-x64/Antigravity-x64.exe",
	}
	for _, u := range allow {
		if !isAllowedCoreURL(u, false) {
			t.Errorf("expected URL to be allowed: %s", u)
		}
	}

	deny := []string{
		"http://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-123/windows-x64/Antigravity-x64.exe",
		"https://evil.example.com/antigravity-public/antigravity-hub/2.42.0-123/windows-x64/Antigravity-x64.exe",
		"https://storage.googleapis.com/other-bucket/Antigravity-x64.exe",
		"https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/other",
	}
	for _, u := range deny {
		if isAllowedCoreURL(u, false) {
			t.Errorf("expected URL to be denied: %s", u)
		}
	}
}

func TestDownloaderSuccessAndCleanup(t *testing.T) {
	payload := []byte("fake-nsis-installer-bytes-for-test-only")
	sum := sha512.Sum512(payload)
	sumB64 := base64.StdEncoding.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest/latest-x64-win.yml":
			fmt.Fprintf(w, "version: 2.42.0\nfiles:\n  - url: %s/installer/Antigravity-x64.exe\n    sha512: %s\n    size: %d\n", srv.URL, sumB64, len(payload))
		case "/installer/Antigravity-x64.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	targetDir := t.TempDir()
	extractCalled := false
	dl := NewDownloader(DownloaderOptions{
		TargetDir:      targetDir,
		ManifestURL:    srv.URL + "/manifest/latest-x64-win.yml",
		AllowTestHosts: true,
		ExtractFn: func(ctx context.Context, installerPath, dstDir string) (string, error) {
			extractCalled = true
			got, err := os.ReadFile(installerPath)
			if err != nil {
				return "", err
			}
			if string(got) != string(payload) {
				return "", fmt.Errorf("payload mismatch")
			}
			out := filepath.Join(dstDir, "language_server.exe")
			if err := os.WriteFile(out, []byte("mock-core"), 0o755); err != nil {
				return "", err
			}
			return out, nil
		},
	})

	dl.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := dl.Status()
		if !st.Running && st.State != "idle" {
			if st.State != "installed" {
				t.Fatalf("expected state=installed, got %s (err=%s)", st.State, st.LastError)
			}
			if !st.Installed || !st.RestartRequired {
				t.Fatalf("expected Installed=true and RestartRequired=true, got %+v", st)
			}
			if !extractCalled {
				t.Fatalf("expected ExtractFn to be called")
			}
			entries, _ := os.ReadDir(targetDir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".antigravity-installer-") {
					t.Fatalf("temp installer file was not cleaned up: %s", e.Name())
				}
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for downloader completion")
}

func TestDownloaderSHA512MismatchFailsClosed(t *testing.T) {
	payload := []byte("tampered-bytes")
	wrongSum := sha512.Sum512([]byte("expected-bytes"))
	wrongB64 := base64.StdEncoding.EncodeToString(wrongSum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest/latest-x64-win.yml":
			fmt.Fprintf(w, "version: 2.42.0\nfiles:\n  - url: %s/installer/Antigravity-x64.exe\n    sha512: %s\n    size: %d\n", srv.URL, wrongB64, len(payload))
		case "/installer/Antigravity-x64.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	extractCalled := false
	dl := NewDownloader(DownloaderOptions{
		TargetDir:      t.TempDir(),
		ManifestURL:    srv.URL + "/manifest/latest-x64-win.yml",
		AllowTestHosts: true,
		ExtractFn: func(ctx context.Context, installerPath, dstDir string) (string, error) {
			extractCalled = true
			return "", nil
		},
	})

	dl.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := dl.Status()
		if !st.Running && st.State != "idle" {
			if st.State != "error" || !strings.Contains(st.LastError, "SHA-512") {
				t.Fatalf("expected SHA-512 error, got %+v", st)
			}
			if extractCalled {
				t.Fatalf("ExtractFn must not be called on checksum mismatch")
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for SHA-512 mismatch error")
}

func TestDownloaderEmptySHA512AndBadURLFailClosed(t *testing.T) {
	payload := []byte("unsigned-bytes")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest/latest-x64-win.yml":
			fmt.Fprintf(w, "version: 2.42.0\nfiles:\n  - url: %s/installer/Antigravity-x64.exe\n    size: %d\n", srv.URL, len(payload))
		case "/installer/Antigravity-x64.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dl := NewDownloader(DownloaderOptions{
		TargetDir:      t.TempDir(),
		ManifestURL:    srv.URL + "/manifest/latest-x64-win.yml",
		AllowTestHosts: true,
		ExtractFn: func(ctx context.Context, installerPath, dstDir string) (string, error) {
			return "", errors.New("must not extract without SHA-512")
		},
	})
	dl.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := dl.Status()
		if !st.Running && st.State != "idle" {
			if st.State != "error" || !strings.Contains(st.LastError, "missing required SHA-512") {
				t.Fatalf("expected missing SHA-512 error, got %+v", st)
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if isAllowedCoreURL("https://user:pass@storage.googleapis.com/antigravity-public/antigravity-hub/a.exe", false) {
		t.Fatal("must reject URL with userinfo")
	}
	if isAllowedCoreURL("https://storage.googleapis.com/antigravity-public/antigravity-hub/../secret", false) {
		t.Fatal("must reject URL with .. traversal")
	}
}

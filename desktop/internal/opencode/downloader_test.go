package opencode

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func waitDownloadDone(t *testing.T, dl *Downloader, timeout time.Duration) DownloadStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st := dl.Status()
		if !st.Running {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for download: %+v", dl.Status())
	return DownloadStatus{}
}

func TestDownloaderRejectsMissingSHA256(t *testing.T) {
	pe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...)
	zipBytes := makeTestZip(t, map[string][]byte{"opencode.exe": pe})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.1.0",
				"assets": []map[string]any{{
					"name":                 "opencode-windows-x64.zip",
					"browser_download_url": srv.URL + "/opencode-windows-x64.zip",
				}},
			})
		case "/opencode-windows-x64.zip":
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dl := NewDownloader(DownloaderOptions{
		InstallDir:     t.TempDir(),
		ReleasesAPIURL: srv.URL + "/latest",
		AllowTestHosts: true,
	})
	if !dl.StartAsync("", "") {
		t.Fatal("expected StartAsync to launch")
	}
	st := waitDownloadDone(t, dl, 5*time.Second)
	if st.State != "error" || !strings.Contains(st.LastError, "SHA-256") {
		t.Fatalf("expected missing digest to fail closed, got %+v", st)
	}

	dl2 := NewDownloader(DownloaderOptions{
		InstallDir:     t.TempDir(),
		AllowTestHosts: true,
	})
	if !dl2.StartAsync(srv.URL+"/opencode-windows-x64.zip", "") {
		t.Fatal("expected custom StartAsync to launch")
	}
	st2 := waitDownloadDone(t, dl2, 5*time.Second)
	if st2.State != "error" || !strings.Contains(st2.LastError, "SHA-256") {
		t.Fatalf("expected custom URL without SHA-256 to fail closed, got %+v", st2)
	}
}

func TestDownloaderSlowProgressingDownloadExceedsOldTotalTimeout(t *testing.T) {
	pe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...)
	zipBytes := makeTestZip(t, map[string][]byte{"opencode.exe": pe})
	sum := sha256.Sum256(zipBytes)
	sha := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipBytes)))
		flusher, _ := w.(http.Flusher)
		parts := 32
		chunk := (len(zipBytes) + parts - 1) / parts
		if chunk < 1 {
			chunk = 1
		}
		for i := 0; i < len(zipBytes); i += chunk {
			time.Sleep(time.Second)
			end := i + chunk
			if end > len(zipBytes) {
				end = len(zipBytes)
			}
			if _, err := w.Write(zipBytes[i:end]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dl := NewDownloader(DownloaderOptions{
		InstallDir:     dir,
		AllowTestHosts: true,
		StallTimeout: 3 * time.Second,
	})
	started := time.Now()
	if !dl.StartAsync(srv.URL+"/opencode-windows-x64.zip", sha) {
		t.Fatal("expected StartAsync to succeed")
	}
	st := waitDownloadDone(t, dl, 90*time.Second)
	elapsed := time.Since(started)
	if st.State != "installed" {
		t.Fatalf("slow progressing download failed: %+v", st)
	}
	if elapsed < 30*time.Second {
		t.Fatalf("slow server finished too quickly (%s); test did not exceed the old 30s total timeout", elapsed)
	}
	if _, err := os.Stat(filepath.Join(dir, "opencode.exe")); err != nil {
		t.Fatalf("opencode.exe missing: %v", err)
	}
}

func TestDownloaderSlowProgressingDownloadNotCutByTotalTime(t *testing.T) {
	pe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...)
	zipBytes := makeTestZip(t, map[string][]byte{"opencode.exe": pe})
	sum := sha256.Sum256(zipBytes)
	sha := hex.EncodeToString(sum[:])

	const (
		parts         = 12
		chunkInterval = 150 * time.Millisecond
		totalCap      = 500 * time.Millisecond
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipBytes)))
		flusher, _ := w.(http.Flusher)
		chunk := (len(zipBytes) + parts - 1) / parts
		if chunk < 1 {
			chunk = 1
		}
		for i := 0; i < len(zipBytes); i += chunk {
			time.Sleep(chunkInterval)
			end := i + chunk
			if end > len(zipBytes) {
				end = len(zipBytes)
			}
			if _, err := w.Write(zipBytes[i:end]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dl := NewDownloader(DownloaderOptions{
		InstallDir:     dir,
		AllowTestHosts: true,
		StallTimeout:   800 * time.Millisecond,
	})
	started := time.Now()
	if !dl.StartAsync(srv.URL+"/opencode-windows-x64.zip", sha) {
		t.Fatal("expected StartAsync to succeed")
	}
	st := waitDownloadDone(t, dl, 10*time.Second)
	elapsed := time.Since(started)
	if st.State != "installed" {
		t.Fatalf("slow progressing download was cut off: %+v", st)
	}
	if elapsed <= totalCap {
		t.Fatalf("download finished in %s; test did not outlast a %s total-time cap", elapsed, totalCap)
	}
	if _, err := os.Stat(filepath.Join(dir, "opencode.exe")); err != nil {
		t.Fatalf("opencode.exe missing: %v", err)
	}
}

func TestDownloaderStallTimeout(t *testing.T) {
	pe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...)
	zipBytes := makeTestZip(t, map[string][]byte{"opencode.exe": pe})
	sum := sha256.Sum256(zipBytes)
	sha := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipBytes)))
		_, _ = w.Write(zipBytes[:8])
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	dl := NewDownloader(DownloaderOptions{
		InstallDir:     t.TempDir(),
		AllowTestHosts: true,
		StallTimeout:   300 * time.Millisecond,
	})
	if !dl.StartAsync(srv.URL+"/opencode-windows-x64.zip", sha) {
		t.Fatal("expected StartAsync to succeed")
	}
	st := waitDownloadDone(t, dl, 5*time.Second)
	if st.State != "error" || !strings.Contains(strings.ToLower(st.LastError), "stall") {
		t.Fatalf("expected stall timeout, got %+v", st)
	}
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

func TestIsNewerVersion(t *testing.T) {
	if !isNewerVersion("2.6.8", "2.6.7") {
		t.Fatal("expected 2.6.8 > 2.6.7")
	}
	if isNewerVersion("2.6.7", "2.6.7") {
		t.Fatal("expected 2.6.7 == 2.6.7 false")
	}
	if isNewerVersion("2.6.2", "2.6.7") {
		t.Fatal("expected 2.6.2 < 2.6.7 false")
	}
}

func TestCheckUpdateAsyncAndUninstall(t *testing.T) {
	pe := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 64)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v2.6.8",
			"assets": []map[string]any{{
				"name":                 "opencode-windows-x64.zip",
				"browser_download_url": "https://github.com/anomalyco/opencode/releases/download/v2.6.8/opencode-windows-x64.zip",
			}},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	binPath := filepath.Join(dir, "opencode.exe")
	if err := os.WriteFile(binPath, pe, 0o700); err != nil {
		t.Fatal(err)
	}
	dl := NewDownloader(DownloaderOptions{
		InstallDir:     dir,
		ReleasesAPIURL: srv.URL,
		AllowTestHosts: true,
	})
	if !dl.CheckUpdateAsync() {
		t.Fatal("expected CheckUpdateAsync to start")
	}
	st := waitDownloadDone(t, dl, 5*time.Second)
	if st.State != "update_available" || st.LatestVersion != "2.6.8" || !st.UpdateAvailable {
		t.Fatalf("expected update_available 2.6.8, got %+v", st)
	}

	if err := dl.Uninstall(); err != nil {
		t.Fatalf("expected uninstall success: %v", err)
	}
	if _, err := os.Stat(binPath); !os.IsNotExist(err) {
		t.Fatalf("expected binary removed, stat err=%v", err)
	}

	// Outside managed InstallDir should be refused
	outsideDir := t.TempDir()
	outsideBin := filepath.Join(outsideDir, "opencode.exe")
	if err := os.WriteFile(outsideBin, pe, 0o700); err != nil {
		t.Fatal(err)
	}
	dlOutside := NewDownloader(DownloaderOptions{
		InstallDir:  dir,
		SavedBinary: outsideBin,
	})
	if err := dlOutside.Uninstall(); err == nil || !strings.Contains(err.Error(), "Refusing to delete") {
		t.Fatalf("expected refusal for outside binary, got %v", err)
	}
	if _, err := os.Stat(outsideBin); err != nil {
		t.Fatalf("outside binary should remain intact: %v", err)
	}
}

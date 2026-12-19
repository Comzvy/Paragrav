package updater

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

func TestCompareSemverAndIsNewerVersion(t *testing.T) {
	cases := []struct {
		a, b    string
		wantCmp int
		wantOK  bool
	}{
		{"1.0.0", "1.0.0", 0, true},
		{"v1.0.0", "1.0.0", 0, true},
		{"v1.0.1", "1.0.0", 1, true},
		{"1.0.0", "v1.0.1", -1, true},
		{"v1.10.0", "v1.2.0", 1, true},
		{"v2.0.0", "v1.9.9", 1, true},
		{"v1.1.0-beta.1", "v1.1.0", -1, true},
		{"v1.1.0", "v1.1.0-beta.1", 1, true},
		{"v1.1.0-alpha.1", "v1.1.0-beta.1", -1, true},
		{"v1.1.0-beta.2", "v1.1.0-beta.10", -1, true},
		{"v1.0.0+build.1", "v1.0.0+build.2", 0, true},
		{"not-a-version", "1.0.0", 0, false},
		{"1.0.0", "bad", 0, false},
		{"v9.9.9-../../evil", "1.0.0", 0, false},
		{"v9.9.9+../../evil", "1.0.0", 0, false},
		{"v9.9.9-a/b", "1.0.0", 0, false},
		{"v9.9.9-a\\b", "1.0.0", 0, false},
		{"v9.9.9+", "1.0.0", 0, false},
		{"v9.9.9-", "1.0.0", 0, false},
		{"v9.9.9-beta..1", "1.0.0", 0, false},
	}
	for _, tc := range cases {
		got, ok := CompareSemver(tc.a, tc.b)
		if ok != tc.wantOK || got != tc.wantCmp {
			t.Errorf("CompareSemver(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.wantCmp, tc.wantOK)
		}
	}
	if !IsNewerVersion("v1.0.1", "1.0.0") {
		t.Errorf("expected v1.0.1 > 1.0.0")
	}
	if IsNewerVersion("v1.0.0", "1.0.0") {
		t.Errorf("expected v1.0.0 not newer than 1.0.0")
	}
	if IsNewerVersion("v0.9.9", "1.0.0") {
		t.Errorf("expected v0.9.9 not newer than 1.0.0")
	}
}

func TestValidateAllowedURL(t *testing.T) {
	allowed := []string{
		"https://api.github.com/repos/Comzvy/Paragrav/releases",
		"https://github.com/Comzvy/Paragrav/releases/download/v1.1.0/paragrav-desktop-v1.1.0-windows-amd64.zip",
		"https://objects.githubusercontent.com/github-production-release-asset/123",
		"https://release-assets.githubusercontent.com/file.zip",
	}
	for _, u := range allowed {
		if err := ValidateAllowedURL(u, false); err != nil {
			t.Errorf("ValidateAllowedURL(%q, false) unexpected error: %v", u, err)
		}
	}
	blocked := []string{
		"",
		"http://api.github.com/repos/Comzvy/Paragrav/releases",
		"https://evil.example.com/paragrav.zip",
		"https://github.com.evil.com/file.zip",
		"https://user:pass@github.com/Comzvy/Paragrav",
		"http://127.0.0.1:8080/releases",
		"file:///C:/Windows/System32/cmd.exe",
	}
	for _, u := range blocked {
		if err := ValidateAllowedURL(u, false); err == nil {
			t.Errorf("ValidateAllowedURL(%q, false) expected error, got nil", u)
		}
	}
	if err := ValidateAllowedURL("http://127.0.0.1:8080/releases", true); err != nil {
		t.Errorf("expected loopback allowed when allowTestHosts=true, got %v", err)
	}
}

func TestSelectReleaseFilteringAndFallback(t *testing.T) {
	re := regexp.MustCompile(DefaultDesktopAssetFilterRegEx)
	releases := []GitHubRelease{
		{
			TagName: "v1.3.0",
			Draft:   true,
			Assets: []GitHubReleaseAsset{
				{Name: "paragrav-desktop-v1.3.0-windows-amd64.zip", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.3.0/paragrav-desktop-v1.3.0-windows-amd64.zip"},
			},
		},
		{
			TagName:    "v1.2.0-rc.1",
			Prerelease: true,
			Assets: []GitHubReleaseAsset{
				{Name: "paragrav-desktop-v1.2.0-rc.1-windows-amd64.zip", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.2.0-rc.1/paragrav-desktop-v1.2.0-rc.1-windows-amd64.zip"},
			},
		},
		{
			TagName: "v1.1.1",
			// Android-only hotfix release (no Desktop asset)
			Assets: []GitHubReleaseAsset{
				{Name: "paragrav-v1.1.1-arm64.apk", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.1.1/paragrav-v1.1.1-arm64.apk"},
			},
		},
		{
			TagName: "v1.1.0",
			Assets: []GitHubReleaseAsset{
				{Name: "paragrav-v1.1.0-arm64.apk", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.1.0/paragrav-v1.1.0-arm64.apk"},
				{Name: "paragrav-desktop-v1.1.0-windows-amd64.exe", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.1.0/paragrav-desktop-v1.1.0-windows-amd64.exe"},
				{Name: "paragrav-desktop-v1.1.0-windows-amd64.zip", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.1.0/paragrav-desktop-v1.1.0-windows-amd64.zip"},
				{Name: "SHA256SUMS.txt", BrowserDownloadURL: "https://github.com/Comzvy/Paragrav/releases/download/v1.1.0/SHA256SUMS.txt"},
			},
		},
	}

	// Stable + fallbackToOlder=true skips draft, skips prerelease, skips Android-only v1.1.1, picks v1.1.0 .zip over .exe.
	got, ok := SelectRelease(releases, re, false, true)
	if !ok {
		t.Fatalf("expected fallback release v1.1.0 to match")
	}
	if got.Version != "1.1.0" || got.AssetName != "paragrav-desktop-v1.1.0-windows-amd64.zip" {
		t.Fatalf("unexpected selected release: %+v", got)
	}
	if !strings.HasSuffix(got.ChecksumURL, "SHA256SUMS.txt") {
		t.Fatalf("expected ChecksumURL populated, got %q", got.ChecksumURL)
	}

	// Stable + fallbackToOlder=false stops at Android-only v1.1.1.
	if _, ok := SelectRelease(releases, re, false, false); ok {
		t.Fatalf("expected no match when fallbackToOlder=false and latest stable lacks Desktop asset")
	}

	// Prereleases enabled picks v1.2.0-rc.1 (still skipping draft v1.3.0).
	pre, ok := SelectRelease(releases, re, true, true)
	if !ok || pre.Version != "1.2.0-rc.1" {
		t.Fatalf("expected prerelease 1.2.0-rc.1, got %+v (ok=%v)", pre, ok)
	}
}

func TestParseAndVerifySHA256Sums(t *testing.T) {
	tmp := t.TempDir()
	f := filepath.Join(tmp, "paragrav-desktop-v1.1.0-windows-amd64.zip")
	payload := []byte("paragrav desktop zip test payload")
	if err := os.WriteFile(f, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	manifest := "# comment\n" +
		"deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef  paragrav-v1.1.0-arm64.apk\n" +
		strings.ToUpper(hexSum) + "  *./paragrav-desktop-v1.1.0-windows-amd64.zip\n"
	parsed := ParseSHA256Sums(manifest)
	if parsed["paragrav-desktop-v1.1.0-windows-amd64.zip"] != hexSum {
		t.Fatalf("parsed map = %+v, want %s", parsed, hexSum)
	}

	if got, err := VerifyFileSHA256(f, hexSum); err != nil || got != hexSum {
		t.Fatalf("VerifyFileSHA256 valid failed: got=%q err=%v", got, err)
	}
	wrong := strings.Repeat("0", 64)
	if _, err := VerifyFileSHA256(f, wrong); err == nil {
		t.Fatalf("VerifyFileSHA256 expected mismatch error")
	}
}

func makeTestDesktopZip(t *testing.T, zipPath string, files map[string][]byte) []byte {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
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
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSafeExtractZipRejectsZipSlip(t *testing.T) {
	tmp := t.TempDir()
	evilZip := filepath.Join(tmp, "evil.zip")
	makeTestDesktopZip(t, evilZip, map[string][]byte{
		"../escaped.exe": []byte("evil"),
	})
	dest := filepath.Join(tmp, "out")
	if err := SafeExtractZip(evilZip, dest); err == nil {
		t.Fatalf("expected Zip-Slip path to be rejected")
	}
}

type mockUpdaterHost struct {
	openedURLs  []string
	openedFiles []string
}

func (m *mockUpdaterHost) GetSystemTheme() string                            { return "dark" }
func (m *mockUpdaterHost) SetTitleBarTheme(bool)                             {}
func (m *mockUpdaterHost) SetKeepScreenOn(bool) error                        { return nil }
func (m *mockUpdaterHost) ReadClipboard() (string, error)                    { return "", nil }
func (m *mockUpdaterHost) WriteClipboard(string) error                       { return nil }
func (m *mockUpdaterHost) OpenExternalURL(u string) error                    { m.openedURLs = append(m.openedURLs, u); return nil }
func (m *mockUpdaterHost) OpenLocalFile(p string) error                      { m.openedFiles = append(m.openedFiles, p); return nil }
func (m *mockUpdaterHost) PickDirectory(string, string) (string, error)      { return "", nil }
func (m *mockUpdaterHost) PickModelFile(string, string) (string, error)      { return "", nil }
func (m *mockUpdaterHost) ShowNotification(string, string, string, bool) error { return nil }
func (m *mockUpdaterHost) CancelNotification(string) error                   { return nil }
func (m *mockUpdaterHost) IsForeground() bool                                { return true }
func (m *mockUpdaterHost) EvalJS(string) error                               { return nil }
func (m *mockUpdaterHost) SystemInfo(string) contracts.SystemInfoSnapshot    { return contracts.SystemInfoSnapshot{} }

func TestEndToEndCheckDownloadVerifyAndApply(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	// Prepare fake installed portable directory with existing exe + web/
	installDir := filepath.Join(tmp, "install")
	if err := os.MkdirAll(filepath.Join(installDir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(installDir, "paragrav-desktop.exe")
	if err := os.WriteFile(exePath, []byte("OLD-BINARY-v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "web", "index.html"), []byte("<html>old</html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build a valid Desktop release zip for v1.2.0
	zipBytes := makeTestDesktopZip(t, filepath.Join(tmp, "release.zip"), map[string][]byte{
		"paragrav-desktop.exe": []byte("NEW-BINARY-v1.2.0"),
		"web/index.html":       []byte("<html>v1.2.0</html>"),
	})
	zipHashArr := sha256.Sum256(zipBytes)
	zipHash := hex.EncodeToString(zipHashArr[:])
	assetName := "paragrav-desktop-v1.2.0-windows-amd64.zip"

	tamperChecksum := false
	omitAssetFromSums := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Comzvy/Paragrav/releases":
			rels := []GitHubRelease{
				{
					TagName:     "v1.2.0",
					Name:        "Paragrav v1.2.0",
					HTMLURL:     "https://github.com/Comzvy/Paragrav/releases/tag/v1.2.0",
					PublishedAt: time.Now().UTC().Format(time.RFC3339),
					Assets: []GitHubReleaseAsset{
						{Name: "paragrav-v1.2.0-arm64.apk", Size: 1234, BrowserDownloadURL: srv.URL + "/apk"},
						{Name: assetName, Size: int64(len(zipBytes)), BrowserDownloadURL: srv.URL + "/download/" + assetName},
						{Name: "SHA256SUMS.txt", Size: 128, BrowserDownloadURL: srv.URL + "/download/SHA256SUMS.txt"},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rels)
		case "/download/" + assetName:
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		case "/download/SHA256SUMS.txt":
			if omitAssetFromSums {
				_, _ = w.Write([]byte(strings.Repeat("b", 64) + "  paragrav-v1.2.0-arm64.apk\n"))
				return
			}
			h := zipHash
			if tamperChecksum {
				h = strings.Repeat("a", 64)
			}
			_, _ = w.Write([]byte(h + "  " + assetName + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := &mockUpdaterHost{}
	svc := NewService(Options{
		Paths:          paths,
		CurrentVersion: "1.0.0",
		APIBaseURL:     srv.URL,
		AllowTestHosts: true,
		TargetExePath:  exePath,
		Host:           host,
	})

	// 1. Check finds v1.2.0
	snap := svc.Check(context.Background())
	if !snap.OK || !snap.UpdateAvailable || snap.LatestRelease == nil || snap.LatestRelease.Version != "1.2.0" {
		t.Fatalf("Check failed: %+v", snap)
	}

	// 2a. Missing asset entry in SHA256SUMS.txt must fail closed!
	omitAssetFromSums = true
	missingSumDl := svc.Download(context.Background())
	if missingSumDl.LastError == "" || missingSumDl.ChecksumVerified || missingSumDl.DownloadedPath != "" {
		t.Fatalf("expected fail-closed rejection when SHA256SUMS.txt omits desktop asset, got %+v", missingSumDl)
	}
	omitAssetFromSums = false

	// 2b. Tampered SHA-256 must fail closed and leave no downloaded file!
	tamperChecksum = true
	badDl := svc.Download(context.Background())
	if badDl.LastError == "" || badDl.ChecksumVerified || badDl.DownloadedPath != "" {
		t.Fatalf("expected fail-closed SHA-256 rejection, got %+v", badDl)
	}

	// 3. Valid SHA-256 download succeeds and verifies!
	tamperChecksum = false
	dl := svc.Download(context.Background())
	if dl.LastError != "" || !dl.ChecksumVerified || dl.DownloadedSHA256 != zipHash || dl.DownloadedPath == "" {
		t.Fatalf("expected verified download, got %+v", dl)
	}

	// 4. Apply atomically swaps exe and adjacent web/
	ap := svc.Apply(context.Background())
	if ap.LastError != "" || !ap.RestartRequired || ap.ManualInstallRequired {
		t.Fatalf("expected atomic apply with RestartRequired=true, got %+v", ap)
	}
	// Calling Apply() a second time while awaiting restart must be an idempotent no-op
	// preserving both the installed executable and original .bak backup.
	ap2 := svc.Apply(context.Background())
	if ap2.LastError != "" || !ap2.RestartRequired || ap2.State != "applied" {
		t.Fatalf("second Apply() should be idempotent, got %+v", ap2)
	}
	gotExe, err := os.ReadFile(exePath)
	if err != nil || string(gotExe) != "NEW-BINARY-v1.2.0" {
		t.Fatalf("exe content = %q (err=%v), want NEW-BINARY-v1.2.0", string(gotExe), err)
	}
	gotBak, err := os.ReadFile(exePath + ".bak")
	if err != nil || string(gotBak) != "OLD-BINARY-v1.0.0" {
		t.Fatalf("backup exe content = %q (err=%v), want OLD-BINARY-v1.0.0", string(gotBak), err)
	}
	gotWeb, err := os.ReadFile(filepath.Join(installDir, "web", "index.html"))
	if err != nil || string(gotWeb) != "<html>v1.2.0</html>" {
		t.Fatalf("web/index.html = %q (err=%v), want updated web bundle", string(gotWeb), err)
	}

	// 5. Prefs persistence round-trip
	fBool := false
	tBool := true
	skipVer := "v1.2.0"
	updated := svc.UpdatePrefs(PrefsPatch{
		AutoCheck:          &fBool,
		IncludePrereleases: &tBool,
		SkippedVersion:     &skipVer,
	})
	if updated.AutoCheck || !updated.IncludePrereleases || updated.SkippedVersion != "1.2.0" {
		t.Fatalf("UpdatePrefs mismatch: %+v", updated)
	}
	svcReloaded := NewService(Options{Paths: paths})
	reloaded := svcReloaded.Snapshot()
	if reloaded.AutoCheck || !reloaded.IncludePrereleases || reloaded.SkippedVersion != "1.2.0" {
		t.Fatalf("reloaded prefs mismatch: %+v", reloaded)
	}

	// 6. OpenReleasePage & OpenUpdateFolder delegate safely to Win32Host
	if err := svc.OpenReleasePage("obtainium"); err != nil {
		t.Fatalf("OpenReleasePage(obtainium): %v", err)
	}
	if err := svc.OpenReleasePage("release"); err != nil {
		t.Fatalf("OpenReleasePage(release): %v", err)
	}
	if err := svc.OpenUpdateFolder(); err != nil {
		t.Fatalf("OpenUpdateFolder: %v", err)
	}
	if len(host.openedURLs) != 2 || !strings.HasPrefix(host.openedURLs[0], "https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/") {
		t.Fatalf("unexpected openedURLs: %+v", host.openedURLs)
	}
	if len(host.openedFiles) != 1 || host.openedFiles[0] == "" {
		t.Fatalf("unexpected openedFiles: %+v", host.openedFiles)
	}
}

func TestObtainiumCanonicalConfigMatchesSchema(t *testing.T) {
	exportRaw := BuildObtainiumExportJSON()
	var payload ObtainiumExportPayload
	if err := json.Unmarshal([]byte(exportRaw), &payload); err != nil {
		t.Fatalf("invalid export JSON: %v", err)
	}
	if len(payload.Apps) != 1 {
		t.Fatalf("expected 1 app in export payload, got %d", len(payload.Apps))
	}
	app := payload.Apps[0]
	if app.ID != "com.paragrav" || app.URL != DefaultRepoURL || app.Author != "Comzvy" || app.Name != "Paragrav" {
		t.Fatalf("unexpected app identity: %+v", app)
	}
	var inner ObtainiumAdditionalSettings
	if err := json.Unmarshal([]byte(app.AdditionalSettings), &inner); err != nil {
		t.Fatalf("additionalSettings is not valid JSON string: %v", err)
	}
	re, err := regexp.Compile(inner.APKFilterRegEx)
	if err != nil {
		t.Fatalf("invalid apkFilterRegEx %q: %v", inner.APKFilterRegEx, err)
	}
	if !re.MatchString("paragrav-v1.0.0-arm64.apk") {
		t.Fatalf("apkFilterRegEx did not match paragrav-v1.0.0-arm64.apk")
	}
	if re.MatchString("paragrav-desktop-v1.0.0-windows-amd64.zip") {
		t.Fatalf("apkFilterRegEx must not match Desktop zip")
	}

	redirect := BuildObtainiumRedirectURL()
	prefix := "https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/"
	if !strings.HasPrefix(redirect, prefix) {
		t.Fatalf("redirect URL missing prefix: %s", redirect)
	}
	decoded, err := url.PathUnescape(strings.TrimPrefix(redirect, prefix))
	if err != nil {
		t.Fatalf("PathUnescape failed: %v", err)
	}
	var decodedApp ObtainiumAppEntry
	if err := json.Unmarshal([]byte(decoded), &decodedApp); err != nil {
		t.Fatalf("decoded deep link JSON invalid: %v", err)
	}
	if decodedApp != app {
		t.Fatalf("decoded deep link app != canonical app:\ngot:  %+v\nwant: %+v", decodedApp, app)
	}

	// Verify byte-for-byte parity with repo-root obtainium.json when present.
	repoObtainium := filepath.Join("..", "..", "..", "obtainium.json")
	if rawFile, err := os.ReadFile(repoObtainium); err == nil {
		if strings.TrimSpace(string(rawFile)) != strings.TrimSpace(exportRaw) {
			t.Fatalf("obtainium.json diverged from BuildObtainiumExportJSON():\nfile:\n%s\nwant:\n%s", string(rawFile), exportRaw)
		}
	}
}

func TestResolveSafeVersionDirRejectsTraversal(t *testing.T) {
	base := t.TempDir()
	for _, bad := range []string{
		"9.9.9-../../evil",
		"9.9.9+../../evil",
		"v9.9.9-a/b",
		"v9.9.9-a\\b",
		"../escape",
		"1.0.0+bad..meta",
		"",
	} {
		if got, err := resolveSafeVersionDir(base, bad); err == nil {
			t.Errorf("resolveSafeVersionDir(%q) = %q, want error", bad, got)
		}
	}
	goodDir, err := resolveSafeVersionDir(base, "v1.2.3-rc.1+build.42")
	if err != nil {
		t.Fatalf("resolveSafeVersionDir valid semver failed: %v", err)
	}
	if filepath.Dir(goodDir) != base || filepath.Base(goodDir) != "v1.2.3-rc.1+build.42" {
		t.Fatalf("unexpected goodDir: %q (base=%q)", goodDir, base)
	}
}

func TestDownloadClientHasDedicatedLongTimeoutAndSSRFGuard(t *testing.T) {
	svc := NewService(Options{})
	if svc.httpClient == nil || svc.downloadClient == nil {
		t.Fatalf("expected both httpClient and downloadClient initialized")
	}
	if svc.httpClient.Timeout != 45*time.Second {
		t.Fatalf("httpClient.Timeout = %v, want 45s", svc.httpClient.Timeout)
	}
	if svc.downloadClient.Timeout != 15*time.Minute {
		t.Fatalf("downloadClient.Timeout = %v, want 15m", svc.downloadClient.Timeout)
	}
	if svc.downloadClient == svc.httpClient {
		t.Fatalf("downloadClient must be distinct from 45s api httpClient")
	}
	// Verify CheckRedirect enforces GitHub host allowlist on downloadClient too.
	evilReq, _ := http.NewRequest(http.MethodGet, "https://evil.example.com/payload.zip", nil)
	if err := svc.downloadClient.CheckRedirect(evilReq, nil); err == nil {
		t.Fatalf("expected downloadClient.CheckRedirect to reject non-GitHub redirect host")
	}
}

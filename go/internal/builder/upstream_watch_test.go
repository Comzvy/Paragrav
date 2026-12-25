package builder

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestIsAllowedUpstreamURL(t *testing.T) {
	allowed := []string{
		"https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/latest-x64-win.yml",
		"https://antigravity.google/download",
		"https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-6194469217894400/unsigned/language_server-linux-arm64",
	}
	for _, u := range allowed {
		if !IsAllowedUpstreamURL(u) {
			t.Errorf("expected allowed URL: %s", u)
		}
	}

	rejected := []string{
		"",
		"http://storage.googleapis.com/antigravity-public/file",
		"https://evil.example.com/latest-x64-win.yml",
		"https://storage.googleapis.com.evil.com/file",
		"https://user:pass@storage.googleapis.com/file",
		"file:///etc/passwd",
		"https://antigravity.google/download\r\nX-Inject: 1",
	}
	for _, u := range rejected {
		if IsAllowedUpstreamURL(u) {
			t.Errorf("expected rejected URL: %q", u)
		}
	}
}

func TestVersionAndBuildIDComparison(t *testing.T) {
	ver, num, ok := ParseBuildID("2.42.0-6194469217894400")
	if !ok || ver != "2.42.0" || num != 6194469217894400 {
		t.Fatalf("ParseBuildID = (%q, %d, %v), want (2.42.0, 6194469217894400, true)", ver, num, ok)
	}
	if _, _, ok := ParseBuildID("2.42.0"); ok {
		t.Fatal("expected ParseBuildID to reject missing build number")
	}
	if _, _, ok := ParseBuildID("bad-123"); ok {
		t.Fatal("expected ParseBuildID to reject invalid semver")
	}

	if CompareCoreVersions("2.43.0", "2.42.0") <= 0 {
		t.Fatal("2.43.0 must be > 2.42.0")
	}
	if CompareCoreVersions("2.42.10", "2.42.2") <= 0 {
		t.Fatal("2.42.10 must be > 2.42.2")
	}
	if CompareCoreVersions("2.42.0", "2.42.0-rc1") <= 0 {
		t.Fatal("stable 2.42.0 must be > 2.42.0-rc1")
	}
	if CompareBuildIDs("2.42.0-6194469217894401", "2.42.0-6194469217894400") <= 0 {
		t.Fatal("higher build counter must compare >")
	}
	if CompareBuildIDs("2.41.9-9999999999999999", "2.42.0-1") >= 0 {
		t.Fatal("lower semver must compare < regardless of build counter")
	}
}

func TestParseUpdaterManifestYAMLAndDownloadHTML(t *testing.T) {
	winYAML := []byte("version: 2.43.1\r\nfiles:\r\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.43.1-6200000000001234/windows-x64/Antigravity-x64.exe\r\n    sha512: ABC123==\r\n    size: 195000000\r\npath: Antigravity-x64.exe\r\n")
	rel, err := ParseUpdaterManifestYAML(winYAML, DefaultPublicBucketBaseURL, "test-win")
	if err != nil {
		t.Fatalf("ParseUpdaterManifestYAML: %v", err)
	}
	if rel.CoreVersion != "2.43.1" || rel.BuildID != "2.43.1-6200000000001234" {
		t.Fatalf("unexpected release: %+v", rel)
	}
	wantURL := "https://storage.googleapis.com/antigravity-public/antigravity-hub/2.43.1-6200000000001234/unsigned/language_server-linux-arm64"
	if rel.LinuxArm64URL != wantURL {
		t.Fatalf("LinuxArm64URL = %q, want %q", rel.LinuxArm64URL, wantURL)
	}
	if rel.DesktopSHA512 != "ABC123==" || rel.DesktopSize != 195000000 {
		t.Fatalf("unexpected desktop metadata: %+v", rel)
	}

	// Version/build_id mismatch must fail closed.
	mismatch := []byte("version: 2.99.0\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.43.1-123/windows-x64/Antigravity-x64.exe\n")
	if _, err := ParseUpdaterManifestYAML(mismatch, DefaultPublicBucketBaseURL, "mismatch"); err == nil {
		t.Fatal("expected version/build_id mismatch to fail")
	}

	// Download HTML fallback must pick the highest build_id.
	html := []byte(`
		<a href="https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-100/linux-arm/Antigravity.tar.gz">old</a>
		<a href="https://storage.googleapis.com/antigravity-public/antigravity-hub/2.44.0-200/linux-arm/Antigravity.tar.gz">new</a>
	`)
	hRel, err := ParseDownloadPageHTML(html, DefaultPublicBucketBaseURL, "html")
	if err != nil {
		t.Fatalf("ParseDownloadPageHTML: %v", err)
	}
	if hRel.CoreVersion != "2.44.0" || hRel.BuildID != "2.44.0-200" {
		t.Fatalf("ParseDownloadPageHTML picked %+v, want 2.44.0-200", hRel)
	}
}

func writeSyntheticUpstreamRepo(t *testing.T, coreVer, buildID string) string {
	t.Helper()
	tmp := t.TempDir()
	lock := &UpstreamLock{
		SchemaVersion: 1,
		CoreVersion:   coreVer,
		BuildID:       buildID,
		BuildTag:      "go1.28-20261211-RC00",
		LinuxArm64: UpstreamLinuxArm64Spec{
			URL:                   BuildLinuxArm64URL(DefaultPublicBucketBaseURL, buildID),
			ArchiveFilename:       "language_server.tar.gz",
			ArchiveSHA256:         strings.Repeat("1", 64),
			BinaryFilename:        "language_server",
			PristineSHA256:        strings.Repeat("2", 64),
			PristineSize:          1024,
			PatchedFullSHA256:     TargetSHAFull,
			PatchedNoBypassSHA256: TargetSHANoBypass,
		},
		WindowsX64: UpstreamWindowsX64Spec{CoreVersion: coreVer},
	}
	if err := SaveUpstreamLock(tmp, lock); err != nil {
		t.Fatalf("SaveUpstreamLock: %v", err)
	}
	mustWrite := func(rel, content string) {
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("config/app.env", "PKG=com.paragrav\nAPP_VERSION_NAME=1.0.0\nAPP_VERSION_CODE=1\nCORE_VERSION="+coreVer+"\n")
	mustWrite("modules/core/spec/version.env", "CORE_VERSION="+coreVer+"\nCORE_BUILD_TAG=go1.28-20261211-RC00\n")
	mustWrite("modules/core/spec/checksums.json", `{"archive":{"filename":"language_server.tar.gz","sha256":"`+strings.Repeat("1", 64)+`"},"binary":{"filename":"language_server","sha256":"`+strings.Repeat("2", 64)+`","size":1024}}`)
	mustWrite("desktop/internal/config/paths.go", "package config\nconst CoreVersion = \""+coreVer+"\"\nvar AppVersionName = \"1.0.0\"\n")
	mustWrite("desktop/assets/desktop-ergonomics.js", "verRow.textContent = 'Version 1.0.0 (Core "+coreVer+")';\n")
	mustWrite(".github/workflows/build-and-release.yml", "  LANGUAGE_SERVER_URL: '"+BuildLinuxArm64URL(DefaultPublicBucketBaseURL, buildID)+"'\n")
	mustWrite("go/internal/builder/apk.go", "package builder\nconst TargetSHAFull = \""+TargetSHAFull+"\"\nconst TargetSHANoBypass = \""+TargetSHANoBypass+"\"\n")
	mustWrite("go/internal/runner/prepare.go", "package runner\nconst TargetSHAFull = \""+TargetSHAFull+"\"\nconst TargetSHANoBypass = \""+TargetSHANoBypass+"\"\n")
	return tmp
}

func TestWatchUpstreamDiscoveryFallbackAndReasons(t *testing.T) {
	tmp := writeSyntheticUpstreamRepo(t, "2.42.0", "2.42.0-6194469217894400")

	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest/latest-x64-win.yml":
			if mode == "fallback-html" {
				http.NotFound(w, r)
				return
			}
			if mode == "same" {
				fmt.Fprintf(w, "version: 2.42.0\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-6194469217894400/windows-x64/Antigravity-x64.exe\n")
				return
			}
			fmt.Fprintf(w, "version: 2.43.0\nfiles:\n  - url: https://storage.googleapis.com/antigravity-public/antigravity-hub/2.43.0-7000000000000000/windows-x64/Antigravity-x64.exe\n")
		case "/manifest/latest-x64-linux.yml":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "/download":
			fmt.Fprintf(w, `<a href="https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-6194469217899999/linux-arm/Antigravity.tar.gz">dl</a>`)
		case "/bucket/2.43.0-7000000000000000/unsigned/language_server-linux-arm64",
			"/bucket/2.42.0-6194469217894400/unsigned/language_server-linux-arm64",
			"/bucket/2.42.0-6194469217899999/unsigned/language_server-linux-arm64":
			w.Header().Set("Content-Length", "263934952")
			w.Header().Set("Last-Modified", "Sun, 20 Dec 2026 00:00:00 GMT")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Newer version discovered via primary manifest.
	mode = "newer"
	res, err := WatchUpstream(context.Background(), WatchOptions{
		ProjectRoot:          tmp,
		AutoUpdaterBaseURL:   srv.URL + "/manifest",
		DownloadPageURL:      srv.URL + "/download",
		PublicBucketBaseURL:  srv.URL + "/bucket",
		AllowCustomEndpoints: true,
	})
	if err != nil {
		t.Fatalf("WatchUpstream(newer): %v", err)
	}
	if !res.UpdateAvailable || res.Reason != "newer-version" || res.Latest.CoreVersion != "2.43.0" || !res.Latest.BinaryVerified {
		t.Fatalf("unexpected WatchResult(newer): %+v", res)
	}

	// 2. Identical build_id -> up-to-date.
	mode = "same"
	res, err = WatchUpstream(context.Background(), WatchOptions{
		ProjectRoot:          tmp,
		AutoUpdaterBaseURL:   srv.URL + "/manifest",
		DownloadPageURL:      srv.URL + "/download",
		PublicBucketBaseURL:  srv.URL + "/bucket",
		AllowCustomEndpoints: true,
	})
	if err != nil {
		t.Fatalf("WatchUpstream(same): %v", err)
	}
	if res.UpdateAvailable || res.Reason != "up-to-date" {
		t.Fatalf("unexpected WatchResult(same): %+v", res)
	}

	// 3. Both YAML manifests fail -> fallback to download HTML discovers newer build_id.
	mode = "fallback-html"
	res, err = WatchUpstream(context.Background(), WatchOptions{
		ProjectRoot:          tmp,
		AutoUpdaterBaseURL:   srv.URL + "/manifest",
		DownloadPageURL:      srv.URL + "/download",
		PublicBucketBaseURL:  srv.URL + "/bucket",
		AllowCustomEndpoints: true,
	})
	if err != nil {
		t.Fatalf("WatchUpstream(fallback-html): %v", err)
	}
	if !res.UpdateAvailable || res.Reason != "newer-build" || res.Latest.Source != "download-page" {
		t.Fatalf("unexpected WatchResult(fallback-html): %+v", res)
	}

	// 4. Production fail-closed host guard must refuse non-allowlisted custom URL when AllowCustomEndpoints=false.
	if _, err := WatchUpstream(context.Background(), WatchOptions{
		ProjectRoot:          tmp,
		AutoUpdaterBaseURL:   srv.URL + "/manifest",
		DownloadPageURL:      srv.URL + "/download",
		PublicBucketBaseURL:  srv.URL + "/bucket",
		AllowCustomEndpoints: false,
	}); err == nil {
		t.Fatal("expected AllowCustomEndpoints=false to reject non-Google HTTP URL")
	}
}

func makeBinaryWithEmbeddedZip(t *testing.T, files map[string]string, buildTag string) string {
	t.Helper()
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	var bin bytes.Buffer
	bin.WriteString("\x7fELF-synthetic-header-padding-")
	bin.WriteString(buildTag)
	bin.Write(bytes.Repeat([]byte{0x00, 0x90, 0xaa}, 4096))
	bin.Write(zbuf.Bytes())
	bin.Write(bytes.Repeat([]byte{0xff, 0x11}, 1024))

	p := filepath.Join(t.TempDir(), "language_server")
	if err := os.WriteFile(p, bin.Bytes(), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractEmbeddedWebZipBrandAndSyncPreservation(t *testing.T) {
	binPath := makeBinaryWithEmbeddedZip(t, map[string]string{
		"main.js":               "console.log('upstream-v2.43');",
		"compiled_tailwind.css": "body{margin:0}",
		"google_signin.svg":     "<svg/>",
		"index.html":            "<title>UPSTREAM MUST NOT OVERWRITE</title>",
		"jetbox.css":            "/* UPSTREAM MUST NOT OVERWRITE */",
		"dark.png":              "UPSTREAM-PNG",
		"i18n/en.json":          `{"1":{"message":"Welcome to Google Antigravity and Antigravity IDE <ok>","placeholders":{"X":{"content":"$1"}}}}`,
		"i18n/id.json":          `{"1":{"message":"Selamat datang di Antigravity"}}`,
	}, "go1.28-20270105-RC00")

	tag, err := ReadGoBuildTag(binPath)
	if err != nil || tag != "go1.28-20270105-RC00" {
		t.Fatalf("ReadGoBuildTag = (%q, %v), want go1.28-20270105-RC00", tag, err)
	}

	extractDir := filepath.Join(t.TempDir(), "ext")
	summary, err := ExtractEmbeddedWebZip(binPath, extractDir)
	if err != nil {
		t.Fatalf("ExtractEmbeddedWebZip: %v", err)
	}
	if summary.FileCount != 8 {
		t.Fatalf("FileCount = %d, want 8", summary.FileCount)
	}

	// Seed a synthetic web/ dir with Paragrav-owned assets and a stale upstream locale.
	webDir := filepath.Join(t.TempDir(), "web")
	mustWrite := func(rel, body string) {
		p := filepath.Join(webDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("index.html", "<title>Paragrav Owned</title>")
	mustWrite("jetbox.css", "/* Paragrav Owned */")
	mustWrite("dark.png", "PARAGRAV-PNG")
	mustWrite("src/boot/guard.js", "// custom")
	mustWrite("i18n/en-XA.json", `{"stale":true}`)

	syncRes, err := SyncUpstreamWebAssets(extractDir, webDir)
	if err != nil {
		t.Fatalf("SyncUpstreamWebAssets: %v", err)
	}
	if syncRes.BrandedI18nFiles != 2 {
		t.Fatalf("BrandedI18nFiles = %d, want 2", syncRes.BrandedI18nFiles)
	}
	if len(syncRes.RemovedFiles) != 1 || syncRes.RemovedFiles[0] != "i18n/en-XA.json" {
		t.Fatalf("expected stale i18n/en-XA.json removal, got %v", syncRes.RemovedFiles)
	}

	// Paragrav-owned files MUST remain intact.
	for rel, want := range map[string]string{
		"index.html":        "<title>Paragrav Owned</title>",
		"jetbox.css":        "/* Paragrav Owned */",
		"dark.png":          "PARAGRAV-PNG",
		"src/boot/guard.js": "// custom",
	} {
		got, err := os.ReadFile(filepath.Join(webDir, filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Fatalf("Paragrav-owned %s was corrupted: got %q (%v), want %q", rel, string(got), err, want)
		}
	}

	// Branded i18n must replace Google Antigravity & Antigravity without HTML-escaping '<ok>'.
	enRaw, err := os.ReadFile(filepath.Join(webDir, "i18n", "en.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(enRaw), "Antigravity") {
		t.Fatalf("unbranded Antigravity leaked into en.json: %s", string(enRaw))
	}
	if !strings.Contains(string(enRaw), "Welcome to Paragrav and Paragrav IDE <ok>") {
		t.Fatalf("unexpected branded en.json content: %s", string(enRaw))
	}
	var parsed map[string]map[string]any
	if err := json.Unmarshal(enRaw, &parsed); err != nil {
		t.Fatalf("branded en.json is not valid JSON: %v", err)
	}

	// Zip-slip rejection test.
	evilBin := makeBinaryWithEmbeddedZip(t, map[string]string{
		"main.js":               "ok",
		"compiled_tailwind.css": "ok",
		"../escape.txt":         "pwned",
	}, "go1.28-20270105-RC00")
	if _, err := ExtractEmbeddedWebZip(evilBin, filepath.Join(t.TempDir(), "evil")); err == nil {
		t.Fatal("expected zip-slip entry ../escape.txt to be rejected fail-closed")
	}
}

func TestPackagePristineTarGzDeterministic(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "language_server")
	if err := os.WriteFile(bin, []byte("deterministic-core-payload-1234567890"), 0o755); err != nil {
		t.Fatal(err)
	}
	out1 := filepath.Join(t.TempDir(), "a.tar.gz")
	out2 := filepath.Join(t.TempDir(), "b.tar.gz")

	sha1, sz1, err := PackagePristineTarGz(bin, out1)
	if err != nil {
		t.Fatalf("PackagePristineTarGz #1: %v", err)
	}
	sha2, sz2, err := PackagePristineTarGz(bin, out2)
	if err != nil {
		t.Fatalf("PackagePristineTarGz #2: %v", err)
	}
	if sha1 != sha2 || sz1 != sz2 || sha1 == "" {
		t.Fatalf("non-deterministic tar.gz: (%s,%d) vs (%s,%d)", sha1, sz1, sha2, sz2)
	}
}

func TestBumpAppPatchVersion(t *testing.T) {
	tmp := writeSyntheticUpstreamRepo(t, "2.42.0", "2.42.0-6194469217894400")
	res, err := BumpAppPatchVersion(tmp)
	if err != nil {
		t.Fatalf("BumpAppPatchVersion: %v", err)
	}
	if res.OldVersionName != "1.0.0" || res.NewVersionName != "1.0.1" || res.OldVersionCode != 1 || res.NewVersionCode != 2 {
		t.Fatalf("unexpected bump result: %+v", res)
	}
	if len(res.UpdatedFiles) != 3 {
		t.Fatalf("expected 3 updated files, got %v", res.UpdatedFiles)
	}
	envMap, err := ParseAppEnv(filepath.Join(tmp, "config", "app.env"))
	if err != nil || envMap["APP_VERSION_NAME"] != "1.0.1" || envMap["APP_VERSION_CODE"] != "2" {
		t.Fatalf("config/app.env not bumped: %+v (%v)", envMap, err)
	}
	pathsGo, _ := os.ReadFile(filepath.Join(tmp, "desktop", "internal", "config", "paths.go"))
	if !strings.Contains(string(pathsGo), `var AppVersionName = "1.0.1"`) {
		t.Fatalf("desktop paths.go not bumped: %s", string(pathsGo))
	}
	ergJS, _ := os.ReadFile(filepath.Join(tmp, "desktop", "assets", "desktop-ergonomics.js"))
	if !strings.Contains(string(ergJS), "Version 1.0.1 (Core 2.42.0)") {
		t.Fatalf("desktop ergonomics.js not bumped: %s", string(ergJS))
	}

	// Pre-release numeric suffix bump: 1.1.5-rc.21 -> 1.1.5-rc.22 (code 27 -> 28).
	tmpPre := writeSyntheticUpstreamRepo(t, "2.43.0", "2.43.0-5263520628080640")
	preEnvPath := filepath.Join(tmpPre, "config", "app.env")
	if err := os.WriteFile(preEnvPath, []byte("PKG=com.paragrav\nAPP_VERSION_NAME=1.1.5-rc.21\nAPP_VERSION_CODE=27\nCORE_VERSION=2.43.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	preRes, err := BumpAppPatchVersion(tmpPre)
	if err != nil {
		t.Fatalf("BumpAppPatchVersion(pre-release): %v", err)
	}
	if preRes.OldVersionName != "1.1.5-rc.21" || preRes.NewVersionName != "1.1.5-rc.22" || preRes.OldVersionCode != 27 || preRes.NewVersionCode != 28 {
		t.Fatalf("unexpected pre-release bump result: %+v", preRes)
	}
	preEnv, err := ParseAppEnv(preEnvPath)
	if err != nil || preEnv["APP_VERSION_NAME"] != "1.1.5-rc.22" || preEnv["APP_VERSION_CODE"] != "28" {
		t.Fatalf("pre-release config/app.env not bumped: %+v (%v)", preEnv, err)
	}
	prePathsGo, _ := os.ReadFile(filepath.Join(tmpPre, "desktop", "internal", "config", "paths.go"))
	if !strings.Contains(string(prePathsGo), `var AppVersionName = "1.1.5-rc.22"`) {
		t.Fatalf("pre-release desktop paths.go not bumped: %s", string(prePathsGo))
	}
	preErgJS, _ := os.ReadFile(filepath.Join(tmpPre, "desktop", "assets", "desktop-ergonomics.js"))
	if !strings.Contains(string(preErgJS), "Version 1.1.5-rc.22 (Core 2.43.0)") {
		t.Fatalf("pre-release desktop ergonomics.js not bumped: %s", string(preErgJS))
	}
	if _, drifts, vErr := VerifyUpstreamConsistency(tmpPre); vErr != nil || len(drifts) != 0 {
		t.Fatalf("expected 0 drifts after pre-release bump, got err=%v drifts=%+v", vErr, drifts)
	}

	// Non-numeric / non-incrementable versions must fail closed.
	for _, badVer := range []string{"1.1.5-custom", "dev"} {
		tmpBad := writeSyntheticUpstreamRepo(t, "2.43.0", "2.43.0-5263520628080640")
		badEnvPath := filepath.Join(tmpBad, "config", "app.env")
		if err := os.WriteFile(badEnvPath, []byte("PKG=com.paragrav\nAPP_VERSION_NAME="+badVer+"\nAPP_VERSION_CODE=27\nCORE_VERSION=2.43.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := BumpAppPatchVersion(tmpBad); err == nil {
			t.Fatalf("expected BumpAppPatchVersion(%q) to fail closed", badVer)
		}
	}
}

func TestEvaluateUpstreamFailClosedAndMarkdownReport(t *testing.T) {
	root := repoRootForTest(t)
	realMainJSPath := filepath.Join(root, "web", "main.js")
	realMainJS, err := os.ReadFile(realMainJSPath)
	if err != nil {
		t.Skipf("real web/main.js not present: %v", err)
	}

	tmpRepo := writeSyntheticUpstreamRepo(t, "2.42.0", "2.42.0-6194469217894400")

	// Create a tiny executable mock agy-patcher script in t.TempDir() (which is on executable tmpfs/cache, not noexec shared storage).
	mockPass := filepath.Join(t.TempDir(), "mock-patcher-pass.sh")
	mockFail := filepath.Join(t.TempDir(), "mock-patcher-fail.sh")
	fullSHA := strings.Repeat("a", 64)
	noBypassSHA := strings.Repeat("b", 64)

	passScript := fmt.Sprintf(`#!/system/bin/sh
manifest=""
skip=0
while [ $# -gt 0 ]; do
  case "$1" in
    --manifest) manifest="$2"; shift 2 ;;
    --skip-gates) skip=1; shift ;;
    *) shift ;;
  esac
done
sha="%s"
[ "$skip" = "1" ] && sha="%s"
cat > "$manifest" <<EOF
{"schema":1,"ok":true,"core":{"sha256_initial":"%s","sha256_final":"$sha"},"groups":[{"name":"cli_gate","status":"patched"},{"name":"faccessat","status":"patched"}]}
EOF
exit 0
`, fullSHA, noBypassSHA, strings.Repeat("0", 64))
	if _, err := os.Stat("/system/bin/sh"); err != nil {
		passScript = strings.Replace(passScript, "#!/system/bin/sh", "#!/bin/sh", 1)
	}
	if err := os.WriteFile(mockPass, []byte(passScript), 0o755); err != nil {
		t.Fatal(err)
	}

	failScript := `#!/system/bin/sh
echo "  [OK]   cli_gate            : patched"
echo "  [FAIL] enterprise_auth     : missing"
exit 1
`
	if _, err := os.Stat("/system/bin/sh"); err != nil {
		failScript = strings.Replace(failScript, "#!/system/bin/sh", "#!/bin/sh", 1)
	}
	if err := os.WriteFile(mockFail, []byte(failScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Compatible candidate with real web/main.js -> EvaluateUpstream(--apply) must succeed and zero-drift.
	goodBin := makeBinaryWithEmbeddedZip(t, map[string]string{
		"main.js":               string(realMainJS),
		"compiled_tailwind.css": "body{margin:0}",
		"i18n/en.json":          `{"1":{"message":"Google Antigravity"}}`,
	}, "go1.28-20270201-RC00")

	rep, err := EvaluateUpstream(context.Background(), EvaluateOptions{
		ProjectRoot:  tmpRepo,
		BuildID:      "2.43.0-7777777777777777",
		BinaryPath:   goodBin,
		PatcherBin:   mockPass,
		Apply:        true,
		BumpAppPatch: true,
	})
	if err != nil {
		t.Fatalf("EvaluateUpstream(pass+apply): %v", err)
	}
	if !rep.OK || !rep.Applied || rep.CandidateLock == nil || rep.AppBump == nil {
		t.Fatalf("expected OK+Applied evaluation, got: %+v", rep)
	}
	if rep.CandidateLock.LinuxArm64.PatchedFullSHA256 != fullSHA || rep.CandidateLock.LinuxArm64.PatchedNoBypassSHA256 != noBypassSHA {
		t.Fatalf("unexpected patched SHAs: %+v", rep.CandidateLock.LinuxArm64)
	}
	_, drifts, vErr := VerifyUpstreamConsistency(tmpRepo)
	if vErr != nil || len(drifts) != 0 {
		t.Fatalf("expected 0 drifts after --apply, got err=%v drifts=%+v", vErr, drifts)
	}
	if _, err := os.Stat(filepath.Join(tmpRepo, "modules", "core", "pristine", "language_server.tar.gz")); err != nil {
		t.Fatalf("expected pristine tar.gz staged on --apply: %v", err)
	}
	md := FormatEvaluateMarkdown(rep)
	if !strings.Contains(md, "COMPATIBLE") || !strings.Contains(md, "2.43.0") {
		t.Fatalf("unexpected markdown output:\n%s", md)
	}

	// 2. Incompatible candidate (broken binary + incompatible main.js) -> --apply MUST fail closed without mutating lockfile!
	brokenBin := makeBinaryWithEmbeddedZip(t, map[string]string{
		"main.js":               "/* incompatible upstream main.js */ console.log(1);",
		"compiled_tailwind.css": "body{}",
	}, "go1.28-20270301-RC00")

	beforeLock, _ := os.ReadFile(filepath.Join(tmpRepo, UpstreamLockPathRel))
	badRep, err := EvaluateUpstream(context.Background(), EvaluateOptions{
		ProjectRoot: tmpRepo,
		BuildID:     "2.44.0-8888888888888888",
		BinaryPath:  brokenBin,
		PatcherBin:  mockFail,
		Apply:       true,
	})
	if err == nil {
		t.Fatal("expected incompatible EvaluateUpstream(--apply) to return error")
	}
	if badRep == nil || badRep.OK || badRep.Applied {
		t.Fatalf("expected fail-closed report (OK=false, Applied=false), got: %+v", badRep)
	}
	afterLock, _ := os.ReadFile(filepath.Join(tmpRepo, UpstreamLockPathRel))
	if !bytes.Equal(beforeLock, afterLock) {
		t.Fatal("fail-closed violation: upstream.lock.json was modified despite failed evaluation")
	}
	badMD := FormatEvaluateMarkdown(badRep)
	if !strings.Contains(badMD, "INCOMPATIBLE") || !strings.Contains(badMD, "enterprise_auth") || !strings.Contains(badMD, "Local Reproduction") {
		t.Fatalf("expected diagnostic markdown to list failure details:\n%s", badMD)
	}
	// Sanity check raw sha256 helper consistency
	rawBytes, _ := os.ReadFile(brokenBin)
	sum := sha256.Sum256(rawBytes)
	if badRep.PristineSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("pristine_sha256 mismatch: %s vs %x", badRep.PristineSHA256, sum)
	}
}

func TestUpstreamWatchWorkflowContract(t *testing.T) {
	root := repoRootForTest(t)
	wfPath := filepath.Join(root, ".github", "workflows", "upstream-watch.yml")
	raw, err := os.ReadFile(wfPath)
	if err != nil {
		t.Fatalf("read %s: %v", wfPath, err)
	}
	text := string(raw)

	for _, mustContain := range []string{
		"schedule:",
		"cron:",
		"workflow_dispatch:",
		"agy-build upstream watch --json",
		"agy-build upstream evaluate",
		"permissions:\n  contents: read",
		"pull-requests: write",
		"issues: write",
		"pr create --base main",
		"gh issue create",
	} {
		if !strings.Contains(text, mustContain) {
			t.Errorf("upstream-watch.yml missing required directive %q", mustContain)
		}
	}

	// Every `uses:` action reference MUST be pinned to a full 40-hex commit SHA.
	reUses := regexp.MustCompile(`(?m)^\s*uses:\s*([^\s#]+)`)
	rePinned := regexp.MustCompile(`@[0-9a-f]{40}$`)
	matches := reUses.FindAllStringSubmatch(text, -1)
	if len(matches) < 5 {
		t.Fatalf("expected >=5 GitHub Actions uses: entries, found %d", len(matches))
	}
	for _, m := range matches {
		if !rePinned.MatchString(m[1]) {
			t.Errorf("unpinned GitHub Action reference in upstream-watch.yml: %s", m[1])
		}
	}

	// Guard against GitHub Actions script injection of untrusted inputs directly inside run: blocks.
	if strings.Contains(text, "${{ github.event.inputs.") {
		for _, line := range strings.Split(text, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.Contains(trimmed, "${{ github.event.inputs.") && !strings.HasPrefix(trimmed, "INPUT_") && !strings.HasPrefix(trimmed, "AUTO_BUMP_") {
				t.Errorf("github.event.inputs must only be passed via env: variables, found: %s", trimmed)
			}
		}
	}
}

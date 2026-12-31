package localai

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"paragrav-desktop/internal/config"
)

func buildTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func buildTestTarGz(t *testing.T, files map[string][]byte, extraSymlink string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	if extraSymlink != "" {
		hdr := &tar.Header{
			Name:     extraSymlink,
			Typeflag: tar.TypeSymlink,
			Linkname: "/etc/passwd",
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar symlink header: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestSelectStrataAssetsHeadlessOnly(t *testing.T) {
	rel := GitHubRelease{
		TagName: "v0.2.48",
		Assets: []GitHubReleaseAsset{
			{Name: "Strata-0.2.48-windows-x64-setup.exe", Size: 83_000_000, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/Strata-0.2.48-windows-x64-setup.exe"},
			{Name: "Strata-0.2.48-linux-x86_64.AppImage", Size: 260_000_000, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/Strata-0.2.48-linux-x86_64.AppImage"},
			{Name: "SHA256SUMS.txt", Size: 1024, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/SHA256SUMS.txt"},
			{Name: "strata-control-0.1.100-windows-x86_64.zip", Size: 61_000_000, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/strata-control-0.1.100-windows-x86_64.zip"},
			{Name: "strata-q4-lite-0.1.100-windows-x86_64-cuda-cuda13.tar.gz", Size: 675_000_000, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/strata-q4-lite-0.1.100-windows-x86_64-cuda-cuda13.tar.gz"},
			{Name: "strata-q4-lite-0.1.100-windows-x86_64-hip.tar.gz", Size: 822_000_000, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/strata-q4-lite-0.1.100-windows-x86_64-hip.tar.gz"},
			{Name: "strata-nemochonk-0.1.100-windows-x86_64-cuda-cuda12.tar.gz", Size: 890_000_000, BrowserDownloadURL: "https://github.com/Niko1221/Strata/releases/download/v0.2.48/strata-nemochonk-0.1.100-windows-x86_64-cuda-cuda12.tar.gz"},
		},
	}

	plan, ok := SelectStrataAssets(rel, "q4_lite", "cuda13")
	if !ok {
		t.Fatal("expected q4_lite cuda13 plan")
	}
	if strings.Contains(strings.ToLower(plan.ControlAsset.Name), "setup.exe") {
		t.Fatalf("must never select GUI installer: %s", plan.ControlAsset.Name)
	}
	if plan.ControlVersion != "0.1.100" || plan.Backend != "cuda-cuda13" || plan.Shape != "q4_lite" {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if plan.ChecksumAsset == nil {
		t.Fatal("expected SHA256SUMS.txt asset")
	}

	hipPlan, ok := SelectStrataAssets(rel, "q4-lite", "amd")
	if !ok || hipPlan.Backend != "hip" {
		t.Fatalf("expected hip plan for amd, got ok=%v plan=%+v", ok, hipPlan)
	}

	nemoPlan, ok := SelectStrataAssets(rel, "nemochonk", "cuda")
	if !ok || nemoPlan.Backend != "cuda-cuda12" {
		t.Fatalf("expected cuda13->cuda12 fallback for nemochonk, got ok=%v plan=%+v", ok, nemoPlan)
	}

	if _, ok := SelectStrataAssets(rel, "hy4", "cuda13"); ok {
		t.Fatal("did not expect plan for missing hy4 asset")
	}
}

func TestProbeRunningStrata(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"qwen4-35b-a3b","owned_by":"strata","created":1700000000}]}`))
	}))
	defer okSrv.Close()

	running, authReq, models := ProbeRunningStrata(context.Background(), okSrv.Client(), okSrv.URL+"/v1", "")
	if !running || authReq || len(models) != 1 || models[0].ID != "qwen4-35b-a3b" {
		t.Fatalf("unexpected probe result: running=%v auth=%v models=%+v", running, authReq, models)
	}

	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"nemochonk-95b"}]}`))
	}))
	defer authSrv.Close()

	running, authReq, models = ProbeRunningStrata(context.Background(), authSrv.Client(), authSrv.URL, "")
	if !running || !authReq || len(models) != 0 {
		t.Fatalf("expected running+authRequired without key, got running=%v auth=%v models=%+v", running, authReq, models)
	}

	running, authReq, models = ProbeRunningStrata(context.Background(), authSrv.Client(), authSrv.URL, "secret-key")
	if !running || authReq || len(models) != 1 || models[0].ID != "nemochonk-95b" {
		t.Fatalf("expected authenticated model list, got running=%v auth=%v models=%+v", running, authReq, models)
	}
}

func TestSafeArchiveExtractionRejectsTraversalAndSymlinks(t *testing.T) {
	tmp := t.TempDir()

	badZip := filepath.Join(tmp, "bad.zip")
	if err := os.WriteFile(badZip, buildTestZip(t, map[string][]byte{
		"../escape.txt": []byte("evil"),
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractSafeZip(badZip, filepath.Join(tmp, "out-zip")); err == nil {
		t.Fatal("expected traversal zip to fail")
	}

	badTar := filepath.Join(tmp, "bad.tar.gz")
	if err := os.WriteFile(badTar, buildTestTarGz(t, map[string][]byte{
		"engine/bin": []byte("ok"),
	}, "engine/link"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractSafeTarGz(badTar, filepath.Join(tmp, "out-tar")); err == nil {
		t.Fatal("expected symlink tar.gz to fail")
	}
}

func TestStrataInstallerEndToEndAndChecksumFailClosed(t *testing.T) {
	ctrlZip := buildTestZip(t, map[string][]byte{
		"strata-control/strata.exe": []byte("fake-strata-cli"),
	})
	engTar := buildTestTarGz(t, map[string][]byte{
		"bin/strata-q4-lite.exe": []byte("fake-q4-lite-engine"),
	}, "")

	const ctrlName = "strata-control-0.1.100-windows-x86_64.zip"
	const engName = "strata-q4-lite-0.1.100-windows-x86_64-cuda-cuda13.tar.gz"
	tamper := false

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Niko1221/Strata/releases/latest":
			_ = json.NewEncoder(w).Encode(GitHubRelease{
				TagName: "v0.2.48",
				Assets: []GitHubReleaseAsset{
					{Name: "SHA256SUMS.txt", Size: 200, BrowserDownloadURL: srv.URL + "/dl/SHA256SUMS.txt"},
					{Name: ctrlName, Size: int64(len(ctrlZip)), BrowserDownloadURL: srv.URL + "/dl/" + ctrlName},
					{Name: engName, Size: int64(len(engTar)), BrowserDownloadURL: srv.URL + "/dl/" + engName},
				},
			})
		case "/dl/SHA256SUMS.txt":
			hEng := sha256Hex(engTar)
			if tamper {
				hEng = strings.Repeat("0", 64)
			}
			_, _ = w.Write([]byte(sha256Hex(ctrlZip) + "  " + ctrlName + "\n" + hEng + "  " + engName + "\n"))
		case "/dl/" + ctrlName:
			_, _ = w.Write(ctrlZip)
		case "/dl/" + engName:
			_, _ = w.Write(engTar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	paths := &config.Paths{
		DataDir:            dataDir,
		LogsDir:            filepath.Join(dataDir, "logs"),
		ModelsDir:          filepath.Join(dataDir, "models"),
		LocalLLMConfigFile: filepath.Join(dataDir, "local_llm_config.json"),
	}
	inst := &StrataInstaller{
		GitHubAPIBase:          srv.URL,
		HTTPClient:             srv.Client(),
		AllowInsecureDownloads: true,
	}

	// 1. Tampered checksum MUST fail closed.
	tamper = true
	if _, err := inst.Install(context.Background(), "q4_lite", "cuda13", ManagedStrataDir(paths), nil); err == nil {
		t.Fatal("expected tampered checksum to fail closed")
	}

	// 2. Valid checksum installs headless control + engine shape and updates metadata.
	tamper = false
	meta, err := inst.Install(context.Background(), "q4_lite", "cuda13", ManagedStrataDir(paths), nil)
	if err != nil {
		t.Fatalf("install failed: %v", err)
	}
	if meta.ControlVersion != "0.1.100" || meta.BinaryPath == "" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if shapes := DetectInstalledStrataShapes(paths); len(shapes) != 1 || shapes[0] != "q4_lite" {
		t.Fatalf("expected installed shape [q4_lite], got %+v", shapes)
	}
	if got := DiscoverStrataBinary("", paths); got == "" {
		t.Fatal("expected DiscoverStrataBinary to find extracted strata.exe")
	}
}

func TestStrataConfigAndServiceState(t *testing.T) {
	strataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen4-35b-a3b","owned_by":"strata"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer strataSrv.Close()

	dataDir := t.TempDir()
	paths := &config.Paths{
		DataDir:            dataDir,
		LogsDir:            filepath.Join(dataDir, "logs"),
		ModelsDir:          filepath.Join(dataDir, "models"),
		LocalLLMConfigFile: filepath.Join(dataDir, "local_llm_config.json"),
	}
	svc := NewService(Options{
		Paths:         paths,
		StrataBaseURL: strataSrv.URL,
		HTTPClient:    strataSrv.Client(),
	})

	if got := SanitizeStrataBaseURL("ftp://bad-host"); got != DefaultStrataBaseURL {
		t.Fatalf("expected safe fallback for ftp URL, got %q", got)
	}
	if got := SanitizeStrataBaseURL("http://user:pass@127.0.0.1:8080"); got != DefaultStrataBaseURL {
		t.Fatalf("expected safe fallback for URL with credentials, got %q", got)
	}

	rawState := svc.GetStateJSON(context.Background())
	var state map[string]any
	if err := json.Unmarshal([]byte(rawState), &state); err != nil {
		t.Fatalf("invalid state JSON: %v", err)
	}
	rt, _ := state["runtime"].(map[string]any)
	if running, _ := rt["strataRunning"].(bool); !running {
		t.Fatalf("expected strataRunning=true in runtime state, got %+v", rt)
	}

	rawCheck := svc.CheckStrataConnection(context.Background(), strataSrv.URL, "")
	var chk map[string]any
	if err := json.Unmarshal([]byte(rawCheck), &chk); err != nil {
		t.Fatalf("invalid check JSON: %v", err)
	}
	if ok, _ := chk["ok"].(bool); !ok {
		t.Fatalf("expected check ok=true, got %+v", chk)
	}
	if cnt, _ := chk["modelCount"].(float64); cnt != 1 {
		t.Fatalf("expected modelCount=1, got %+v", chk)
	}
}

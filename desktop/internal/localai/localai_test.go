package localai

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

type recordingEventPublisher struct {
	mu     sync.Mutex
	events []contracts.BridgeEvent
	ch     chan contracts.BridgeEvent
}

func newRecordingEventPublisher() *recordingEventPublisher {
	return &recordingEventPublisher{
		ch: make(chan contracts.BridgeEvent, 64),
	}
}

func (p *recordingEventPublisher) Publish(ev contracts.BridgeEvent) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
	select {
	case p.ch <- ev:
	default:
	}
}

func (p *recordingEventPublisher) Subscribe() (<-chan contracts.BridgeEvent, func()) {
	return p.ch, func() {}
}

func (p *recordingEventPublisher) waitForEventType(t *testing.T, wantType string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-p.ch:
			if ev.Callback != "__onAgLocalLlmEvent" || len(ev.Args) == 0 {
				continue
			}
			if m, ok := ev.Args[0].(map[string]any); ok {
				if typ, _ := m["type"].(string); typ == wantType {
					return m
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for __onAgLocalLlmEvent type=%q", wantType)
		}
	}
}

type stubGatewaySync struct {
	mu          sync.Mutex
	lastBaseURL string
	lastModels  []contracts.LocalModelSummary
	syncCalls   int
}

func (g *stubGatewaySync) Start(context.Context) error                                        { return nil }
func (g *stubGatewaySync) Stop(context.Context) error                                         { return nil }
func (g *stubGatewaySync) IsReady() bool                                                      { return true }
func (g *stubGatewaySync) Port() int                                                          { return 45260 }
func (g *stubGatewaySync) GatewayToken() string                                               { return "gw-tok" }
func (g *stubGatewaySync) GetAIConfig() map[string]any                                        { return map[string]any{} }
func (g *stubGatewaySync) GetAIConfigJSON() string                                            { return "{}" }
func (g *stubGatewaySync) SaveAIConfigJSON(string) (bool, error)                              { return true, nil }
func (g *stubGatewaySync) GetAIProfileHealthJSON() string                                     { return "{}" }
func (g *stubGatewaySync) ResetAIProfileHealth(string)                                        {}
func (g *stubGatewaySync) GetAITelemetryJSON(string) string                                   { return "{}" }
func (g *stubGatewaySync) ResetAITelemetry()                                                  {}
func (g *stubGatewaySync) FetchAIModelsJSON(context.Context, string, string, string, string) string {
	return "{}"
}
func (g *stubGatewaySync) TestAIProfileJSON(context.Context, string, string, string, string, string) string {
	return "{}"
}
func (g *stubGatewaySync) RecentLogs(int) []contracts.LogEntry               { return nil }
func (g *stubGatewaySync) RecentCommands(int) []contracts.CommandRecord      { return nil }
func (g *stubGatewaySync) GetCommandByID(string) (*contracts.CommandRecord, bool) { return nil, false }
func (g *stubGatewaySync) ExecCommand(context.Context, contracts.ExecRequest) contracts.CommandRecord {
	return contracts.CommandRecord{}
}
func (g *stubGatewaySync) SyncLocalAIProfile(localBaseURL string, models []contracts.LocalModelSummary) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastBaseURL = localBaseURL
	g.lastModels = append([]contracts.LocalModelSummary(nil), models...)
	g.syncCalls++
	return nil
}

func writeValidGGUF(t *testing.T, p string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if size < 16 {
		size = 16
	}
	data := make([]byte, size)
	copy(data[0:4], []byte("GGUF"))
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatalf("write gguf %s: %v", p, err)
	}
}

func buildFakeLlamaServer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := `package main
import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
)
func main() {
	for _, a := range os.Args[1:] {
		if a == "--version" {
			fmt.Println("version: 13435 (fake-cuda)")
			return
		}
		if a == "--help" || a == "-h" {
			fmt.Println("llama-server options:")
			fmt.Println("  --model FNAME")
			fmt.Println("  --host HOST")
			fmt.Println("  --port PORT")
			fmt.Println("  --ctx-size N")
			fmt.Println("  --alias NAME")
			fmt.Println("  --threads N")
			fmt.Println("  --batch-size N")
			fmt.Println("  --ubatch-size N")
			fmt.Println("  -ctk, --cache-type-k TYPE")
			fmt.Println("  -ctv, --cache-type-v TYPE")
			fmt.Println("  -ngl, --n-gpu-layers N")
			fmt.Println("  -fa, --flash-attn [on|off|auto]")
			fmt.Println("  --jinja")
			fmt.Println("  --reasoning-budget N")
			return
		}
	}
	fs := flag.NewFlagSet("llama-server", flag.ContinueOnError)
	model := fs.String("model", "", "")
	host := fs.String("host", "127.0.0.1", "")
	port := fs.Int("port", 45272, "")
	ctxSize := fs.Int("ctx-size", 8192, "")
	fs.String("alias", "", "")
	fs.Int("threads", 4, "")
	fs.Int("batch-size", 512, "")
	fs.Int("ubatch-size", 512, "")
	fs.String("ctk", "q8_0", "")
	fs.String("ctv", "q8_0", "")
	fs.String("cache-type-k", "q8_0", "")
	fs.String("cache-type-v", "q8_0", "")
	fs.Int("ngl", 0, "")
	fs.Int("n-gpu-layers", 0, "")
	fs.String("flash-attn", "auto", "")
	fs.Bool("jinja", false, "")
	fs.Int("reasoning-budget", 0, "")
	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *model == "" {
		os.Exit(3)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"status\":\"ok\"}"))
	})
	mux.HandleFunc("/props", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, "{\"default_generation_settings\":{\"n_ctx\":%d}}", *ctxSize)
	})
	mux.HandleFunc("/args", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(os.Args[1:])
	})
	_ = http.ListenAndServe(fmt.Sprintf("%s:%d", *host, *port), mux)
}
`
	srcPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatalf("write fake llama-server: %v", err)
	}
	outPath := filepath.Join(dir, "llama-server.exe")
	cmd := exec.Command("go", "build", "-o", outPath, srcPath)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake llama-server: %v\n%s", err, string(out))
	}
	return outPath
}

func TestModelStoreSettingsAndRedaction(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	svc := NewService(Options{
		Paths:         paths,
		Ports:         config.PortPlan{LocalAIPort: 45272},
		OllamaBaseURL: "http://127.0.0.1:1", // unreachable fast fail
	})

	// Save settings with secret HF token.
	resp := svc.SaveSettingsJSON(`{"contextSize":16384,"threads":6,"kvCacheQuant":"q4_0","hfToken":"hf_super_secret_token_999"}`)
	if strings.Contains(resp, "hf_super_secret_token_999") {
		t.Fatalf("raw hfToken leaked in SaveSettingsJSON response: %s", resp)
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(resp), &parsed); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	settings := parsed["settings"].(map[string]any)
	if settings["hasHfToken"] != true {
		t.Fatalf("expected hasHfToken=true, got %v", settings["hasHfToken"])
	}
	if int(settings["contextSize"].(float64)) != 16384 || settings["kvCacheQuant"] != "q4_0" {
		t.Fatalf("unexpected saved settings: %+v", settings)
	}

	// Subsequent update with blank hfToken preserves existing secret.
	_ = svc.SaveSettingsJSON(`{"contextSize":8192,"hfToken":""}`)
	if tok := svc.Store().LoadConfig(16384).HFToken; tok != "hf_super_secret_token_999" {
		t.Fatalf("expected hfToken preserved on blank patch, got %q", tok)
	}

	// Explicit clearHfToken wipes the secret.
	_ = svc.SaveSettingsJSON(`{"clearHfToken":true}`)
	if tok := svc.Store().LoadConfig(16384).HFToken; tok != "" {
		t.Fatalf("expected hfToken cleared, got %q", tok)
	}
}

func TestGGUFScannerAndZeroCopyImportAndSafeDelete(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	_ = paths.EnsureDirs()

	externalDir := filepath.Join(tmp, "user-models")
	validExt := filepath.Join(externalDir, "Qwen3-4B-Q4_K_M.gguf")
	corruptExt := filepath.Join(externalDir, "corrupt-Q4_K_M.gguf")
	nonGGUF := filepath.Join(externalDir, "notes.txt")
	managedGGUF := filepath.Join(paths.ModelsDir, "local-managed-Q8_0.gguf")

	writeValidGGUF(t, validExt, 2048)
	_ = os.WriteFile(corruptExt, []byte("NOT_A_GGUF_HEADER_DATA"), 0o644)
	_ = os.WriteFile(nonGGUF, []byte("hello"), 0o644)
	writeValidGGUF(t, managedGGUF, 4096)

	events := newRecordingEventPublisher()
	gw := &stubGatewaySync{}
	svc := NewService(Options{
		Paths:                   paths,
		Ports:                   config.PortPlan{LocalAIPort: 45272},
		Gateway:                 gw,
		Events:                  events,
		OllamaBaseURL:           "http://127.0.0.1:1",
		DefaultScanDirsOverride: []string{externalDir},
	})

	// Scan should find ONLY the 2 valid GGUF files (ignoring corrupt & txt).
	rawScan := svc.ScanLocalModels(context.Background())
	var scanRes struct {
		OK    bool               `json:"ok"`
		Files []ScannedModelFile `json:"files"`
	}
	if err := json.Unmarshal([]byte(rawScan), &scanRes); err != nil {
		t.Fatalf("unmarshal scan result: %v", err)
	}
	if !scanRes.OK || len(scanRes.Files) != 2 {
		t.Fatalf("expected 2 valid scanned GGUF files, got %+v", scanRes)
	}

	// Import external GGUF zero-copy.
	rawImp := svc.ImportLocalModelPath(validExt)
	var impRes struct {
		OK             bool        `json:"ok"`
		LinkedZeroCopy bool        `json:"linkedZeroCopy"`
		ModelID        string      `json:"modelId"`
		Model          ModelRecord `json:"model"`
	}
	if err := json.Unmarshal([]byte(rawImp), &impRes); err != nil {
		t.Fatalf("unmarshal import result: %v", err)
	}
	if !impRes.OK || !impRes.LinkedZeroCopy || impRes.Model.Quantization != "Q4_K_M" || !impRes.Model.SupportsThinking {
		t.Fatalf("unexpected import result: %+v", impRes)
	}
	if gw.syncCalls == 0 || len(gw.lastModels) != 1 || gw.lastModels[0].ModelID != impRes.ModelID {
		t.Fatalf("expected SyncLocalAIProfile called after import, got calls=%d models=%+v", gw.syncCalls, gw.lastModels)
	}

	// Corrupt file must be rejected on import.
	if badRaw := svc.ImportLocalModelPath(corruptExt); !strings.Contains(badRaw, `"ok":false`) {
		t.Fatalf("expected corrupt GGUF import rejected, got %s", badRaw)
	}

	// Deleting zero-copy linked model MUST preserve original file on disk!
	_ = svc.DeleteModelAsync(impRes.ModelID)
	delEv := events.waitForEventType(t, "model_deleted", 3*time.Second)
	if delEv["preservedExternalFile"] != true {
		t.Fatalf("expected preservedExternalFile=true, got %+v", delEv)
	}
	if _, err := os.Stat(validExt); err != nil {
		t.Fatalf("external user file was unexpectedly deleted: %v", err)
	}

	// Managed model copy SHOULD delete its backing file in ModelsDir.
	managedRec, linked, err := svc.Store().ImportLocalModelPath(validExt, true, 16384)
	if err != nil || linked || !managedRec.ManagedFile {
		t.Fatalf("expected managed copy import, got rec=%+v linked=%v err=%v", managedRec, linked, err)
	}
	if _, err := os.Stat(managedRec.FilePath); err != nil {
		t.Fatalf("expected managed copy file at %s", managedRec.FilePath)
	}
	_ = svc.DeleteModelAsync(managedRec.ID)
	delManagedEv := events.waitForEventType(t, "model_deleted", 3*time.Second)
	if delManagedEv["preservedExternalFile"] != false || delManagedEv["ok"] != true {
		t.Fatalf("expected managed model deleted cleanly, got %+v", delManagedEv)
	}
	if _, err := os.Stat(managedRec.FilePath); !os.IsNotExist(err) {
		t.Fatalf("expected managed file removed from disk, stat err=%v", err)
	}
}

func TestHuggingFaceSearchAndRepoFilesWithHTTPTest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/models" && r.URL.Query().Get("search") == "qwen":
			_, _ = w.Write([]byte(`[
				{"id":"unsloth/Qwen3-4B-GGUF","downloads":50000,"likes":420,"gated":false,"library_name":"gguf","tags":["gguf"]},
				{"id":"bartowski/Qwen2.5-Coder-7B-Instruct-GGUF","downloads":90000,"likes":810,"gated":false,"tags":["gguf"]},
				{"id":"invalid-no-slash","downloads":999999}
			]`))
		case r.URL.Path == "/api/models/unsloth/Qwen3-4B-GGUF":
			_, _ = w.Write([]byte(`{
				"id":"unsloth/Qwen3-4B-GGUF",
				"gated":false,
				"siblings":[
					{"rfilename":"README.md","size":1200},
					{"rfilename":"mmproj-model-f16.gguf","size":500000000},
					{"rfilename":"Qwen3-4B-Q8_0.gguf","lfs":{"size":4294967296}},
					{"rfilename":"Qwen3-4B-Q4_K_M.gguf","size":2684354560}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	tmp := t.TempDir()
	paths, _ := config.ResolvePaths(filepath.Join(tmp, "data"))
	svc := NewService(Options{
		Paths:         paths,
		HFBaseURL:     ts.URL,
		OllamaBaseURL: "http://127.0.0.1:1",
	})

	// Search parser test.
	rawSearch := svc.SearchHuggingFace(context.Background(), "qwen", "gguf")
	var searchRes struct {
		OK     bool             `json:"ok"`
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal([]byte(rawSearch), &searchRes); err != nil {
		t.Fatalf("unmarshal search: %v", err)
	}
	if !searchRes.OK || len(searchRes.Models) != 2 {
		t.Fatalf("expected 2 valid repos sorted by downloads, got %+v", searchRes)
	}
	if searchRes.Models[0]["repoId"] != "bartowski/Qwen2.5-Coder-7B-Instruct-GGUF" {
		t.Fatalf("expected highest downloads repo first, got %+v", searchRes.Models[0])
	}

	// Repo files parser test (filters README & mmproj, sorts Q4_K_M ahead of Q8_0, reads lfs.size).
	rawFiles := svc.ListHuggingFaceRepoFiles(context.Background(), "unsloth/Qwen3-4B-GGUF")
	var filesRes struct {
		OK    bool             `json:"ok"`
		Files []map[string]any `json:"files"`
	}
	if err := json.Unmarshal([]byte(rawFiles), &filesRes); err != nil {
		t.Fatalf("unmarshal files: %v", err)
	}
	if !filesRes.OK || len(filesRes.Files) != 2 {
		t.Fatalf("expected 2 GGUF files (excluding README & mmproj), got %+v", filesRes)
	}
	if filesRes.Files[0]["filename"] != "Qwen3-4B-Q4_K_M.gguf" || filesRes.Files[0]["quantization"] != "Q4_K_M" {
		t.Fatalf("expected Q4_K_M sorted first, got %+v", filesRes.Files[0])
	}
	if filesRes.Files[1]["filename"] != "Qwen3-4B-Q8_0.gguf" || int64(filesRes.Files[1]["sizeBytes"].(float64)) != 4294967296 {
		t.Fatalf("expected Q8_0 with lfs.size parsed, got %+v", filesRes.Files[1])
	}
}

func TestHuggingFaceResumableDownloadAndCancellation(t *testing.T) {
	fullPayload := make([]byte, 32*1024)
	copy(fullPayload[:4], []byte("GGUF"))
	for i := 4; i < len(fullPayload); i++ {
		fullPayload[i] = byte(i % 251)
	}

	sawRange := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "slow.gguf") {
			w.Header().Set("Content-Length", "10485760")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("GGUF"))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
			return
		}
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			sawRange = true
			var start int
			_, _ = fmt.Sscanf(rng, "bytes=%d-", &start)
			if start < 0 || start > len(fullPayload) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			rem := fullPayload[start:]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(fullPayload)-1, len(fullPayload)))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(rem)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(rem)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fullPayload)
	}))
	defer ts.Close()

	tmp := t.TempDir()
	paths, _ := config.ResolvePaths(filepath.Join(tmp, "data"))
	_ = paths.EnsureDirs()

	events := newRecordingEventPublisher()
	gw := &stubGatewaySync{}
	svc := NewService(Options{
		Paths:                        paths,
		Ports:                        config.PortPlan{LocalAIPort: 45272},
		Gateway:                      gw,
		Events:                       events,
		HFBaseURL:                    ts.URL,
		OllamaBaseURL:                "http://127.0.0.1:1",
		AllowInsecureDownloadForTest: true,
	})

	// Pre-seed first 4096 bytes into .part to test HTTP Range resume!
	modelID, err := MakeLocalModelID("unsloth/Qwen3-1.7B-GGUF", "Qwen3-1.7B-Q4_K_M.gguf")
	if err != nil {
		t.Fatalf("MakeLocalModelID: %v", err)
	}
	targetFile, _ := svc.Store().ManagedModelPath(modelID)
	if err := os.WriteFile(targetFile+".part", fullPayload[:4096], 0o644); err != nil {
		t.Fatalf("seed .part: %v", err)
	}

	svc.DownloadModelAsync(context.Background(), `{"repoId":"unsloth/Qwen3-1.7B-GGUF","filename":"Qwen3-1.7B-Q4_K_M.gguf"}`)
	doneEv := events.waitForEventType(t, "download_complete", 5*time.Second)
	if doneEv["modelId"] != modelID {
		t.Fatalf("unexpected download_complete event: %+v", doneEv)
	}
	if !sawRange {
		t.Fatalf("expected Range header for resumable download")
	}
	gotBytes, err := os.ReadFile(targetFile)
	if err != nil || len(gotBytes) != len(fullPayload) {
		t.Fatalf("expected finalized file of %d bytes, got %d (err=%v)", len(fullPayload), len(gotBytes), err)
	}
	if gw.syncCalls == 0 {
		t.Fatalf("expected SyncLocalAIProfile invoked on download completion")
	}

	// Cancellation test.
	slowID, _ := MakeLocalModelID("unsloth/Test-GGUF", "slow.gguf")
	svc.DownloadModelAsync(context.Background(), `{"repoId":"unsloth/Test-GGUF","filename":"slow.gguf"}`)
	time.Sleep(150 * time.Millisecond)
	if !svc.CancelDownload(slowID) {
		t.Fatalf("expected CancelDownload(%s) to return true", slowID)
	}
	cancelEv := events.waitForEventType(t, "download_cancelled", 5*time.Second)
	if cancelEv["modelId"] != slowID {
		t.Fatalf("unexpected cancel event: %+v", cancelEv)
	}
}

func TestRedirectURLAllowlist(t *testing.T) {
	allowed := []string{
		"https://huggingface.co/unsloth/Qwen3-4B-GGUF/resolve/main/Qwen3-4B-Q4_K_M.gguf",
		"https://cdn-lfs.hf.co/repos/abc/model.gguf",
		"https://cas-bridge.xethub.hf.co/xet/blob",
		"https://d1234.cloudfront.net/file.gguf",
	}
	for _, u := range allowed {
		if !IsAllowedDownloadRedirectURL(u) {
			t.Fatalf("expected URL allowed: %s", u)
		}
	}

	blocked := []string{
		"http://huggingface.co/model.gguf",
		"https://127.0.0.1/model.gguf",
		"https://169.254.169.254/latest/meta-data/",
		"https://user:pass@huggingface.co/model.gguf",
		"https://huggingface.co:8443/model.gguf",
		"https://evil.example.com/model.gguf",
		"https://localhost/model.gguf",
	}
	for _, u := range blocked {
		if IsAllowedDownloadRedirectURL(u) {
			t.Fatalf("expected URL blocked: %s", u)
		}
	}
}

func TestOllamaDiscoveryWithHTTPTest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"models": [
				{
					"name": "qwen2.5-coder:7b",
					"model": "qwen2.5-coder:7b",
					"size": 4683075271,
					"details": {"parameter_size": "7.6B", "quantization_level": "Q4_K_M", "family": "qwen2"}
				}
			]
		}`))
	}))
	defer ts.Close()

	tmp := t.TempDir()
	paths, _ := config.ResolvePaths(filepath.Join(tmp, "data"))
	svc := NewService(Options{
		Paths:         paths,
		OllamaBaseURL: ts.URL,
	})

	rawState := svc.GetStateJSON(context.Background())
	var state map[string]any
	if err := json.Unmarshal([]byte(rawState), &state); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	rt := state["runtime"].(map[string]any)
	if rt["ollamaRunning"] != true {
		t.Fatalf("expected ollamaRunning=true, got %+v", rt)
	}
	models := rt["ollamaModels"].([]any)
	if len(models) != 1 || models[0].(map[string]any)["name"] != "qwen2.5-coder:7b" {
		t.Fatalf("expected discovered ollama model qwen2.5-coder:7b, got %+v", models)
	}
}

func TestLlamaServerSupervisionWithFakeBinary(t *testing.T) {
	fakeLlama := buildFakeLlamaServer(t)
	tmp := t.TempDir()
	paths, _ := config.ResolvePaths(filepath.Join(tmp, "data"))
	_ = paths.EnsureDirs()

	ports, err := config.ResolvePortPlan(0, 0, 0, 0)
	if err != nil {
		t.Fatalf("ResolvePortPlan: %v", err)
	}

	modelPath := filepath.Join(tmp, "Tiny-Q4_K_M.gguf")
	writeValidGGUF(t, modelPath, 2048)

	events := newRecordingEventPublisher()
	gw := &stubGatewaySync{}
	svc := NewService(Options{
		Paths:                     paths,
		Ports:                     ports,
		Gateway:                   gw,
		Events:                    events,
		OllamaBaseURL:             "http://127.0.0.1:1",
		LlamaServerBinaryOverride: fakeLlama,
		ServerStartTimeout:        8 * time.Second,
	})
	defer svc.Stop()

	rawImp := svc.ImportLocalModelPath(modelPath)
	var imp struct {
		OK      bool   `json:"ok"`
		ModelID string `json:"modelId"`
	}
	_ = json.Unmarshal([]byte(rawImp), &imp)
	if !imp.OK {
		t.Fatalf("import failed: %s", rawImp)
	}

	rawStart := svc.StartServerAsync(context.Background(), imp.ModelID, "cpu", 4096)
	if !strings.Contains(rawStart, `"starting":true`) {
		t.Fatalf("expected starting=true response, got %s", rawStart)
	}
	_ = events.waitForEventType(t, "server_starting", 3*time.Second)
	startedEv := events.waitForEventType(t, "server_started", 8*time.Second)
	if startedEv["modelId"] != imp.ModelID {
		t.Fatalf("unexpected server_started event: %+v", startedEv)
	}
	if !svc.IsServerRunning() {
		t.Fatalf("expected IsServerRunning() == true")
	}
	if svc.ActivePort() != ports.LocalAIPort {
		t.Fatalf("expected ActivePort=%d, got %d", ports.LocalAIPort, svc.ActivePort())
	}

	expectedBase := fmt.Sprintf("http://127.0.0.1:%d/v1", ports.LocalAIPort)
	if gw.lastBaseURL != expectedBase {
		t.Fatalf("expected synced local-huggingface baseURL %q, got %q", expectedBase, gw.lastBaseURL)
	}

	// Changing contextSize while running should report restartRequired=true.
	saveResp := svc.SaveSettingsJSON(`{"contextSize":16384}`)
	var saveState map[string]any
	_ = json.Unmarshal([]byte(saveResp), &saveState)
	if saveState["restartRequired"] != true {
		t.Fatalf("expected restartRequired=true after contextSize change while running, got %v", saveState["restartRequired"])
	}

	// Clean stop via StopServerAsync.
	_ = svc.StopServerAsync()
	_ = events.waitForEventType(t, "server_stopped", 5*time.Second)
	if svc.IsServerRunning() {
		t.Fatalf("expected server stopped after StopServerAsync")
	}
}

func TestWindowsDesktopMetadataAndGPUDetection(t *testing.T) {
	// 1. Verify ParseGPUAdapters ignores virtual adapters and prefers discrete NVIDIA GPU.
	gpu := ParseGPUAdapters([]rawGPUAdapter{
		{Name: "MuMuPlayer Virtual Display Adapter", VRAMBytes: 0},
		{Name: "Microsoft Basic Display Adapter", VRAMBytes: 0},
		{Name: "Intel(R) UHD Graphics", VRAMBytes: 128 * 1024 * 1024},
		{Name: "NVIDIA GeForce RTX 3050 6GB Laptop GPU", VRAMBytes: 6 * 1024 * 1024 * 1024},
	}, true, true, true)
	if !gpu.Detected || gpu.Vendor != "nvidia" || !gpu.CUDA || !gpu.Vulkan || !gpu.OpenCL {
		t.Fatalf("unexpected parsed GPUInfo: %+v", gpu)
	}
	if gpu.Name != "NVIDIA GeForce RTX 3050 6GB Laptop GPU" || gpu.VRAMMB != 6144 {
		t.Fatalf("expected discrete NVIDIA RTX 3050 (6144 MB), got %+v", gpu)
	}
	if len(gpu.Adapters) != 2 {
		t.Fatalf("expected virtual adapters filtered out (2 physical adapters), got %+v", gpu.Adapters)
	}

	// 2. Verify empty / virtual-only adapters produce clean x64 CPU fallback without Android/NPU wording.
	cpuOnly := ParseGPUAdapters([]rawGPUAdapter{
		{Name: "Microsoft Basic Display Adapter"},
	}, false, false, false)
	if cpuOnly.Detected || cpuOnly.CUDA || (runtime.GOARCH != "arm64" && strings.Contains(cpuOnly.StatusMessage, "ARM64")) || strings.Contains(cpuOnly.StatusMessage, "NPU") {
		t.Fatalf("unexpected CPU-only GPUInfo: %+v", cpuOnly)
	}

	// 3. Verify GetStateJSON exposes crisp Windows Desktop metadata with zero Android/storage-emulated copy.
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	svc := NewService(Options{
		Paths:         paths,
		Ports:         config.PortPlan{LocalAIPort: 45272},
		OllamaBaseURL: "http://127.0.0.1:1",
	})

	rawState := svc.GetStateJSON(context.Background())
	forbiddenCopy := []string{"/storage/emulated/0", "Android-only"}
	if runtime.GOARCH != "arm64" {
		forbiddenCopy = append(forbiddenCopy, "ARM64")
	}
	for _, forbidden := range forbiddenCopy {
		if strings.Contains(rawState, forbidden) {
			t.Fatalf("GetStateJSON must not contain Android/mobile wording %q: %s", forbidden, rawState)
		}
	}

	var state map[string]any
	if err := json.Unmarshal([]byte(rawState), &state); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if state["platform"] != runtime.GOOS || state["arch"] != desktopArchLabel() {
		t.Fatalf("expected %s/%s platform metadata, got platform=%v arch=%v", runtime.GOOS, desktopArchLabel(), state["platform"], state["arch"])
	}
	dev := state["device"].(map[string]any)
	if dev["cpuArchLabel"] != desktopArchLabel()+" CPU" {
		t.Fatalf("unexpected cpuArchLabel: %v", dev["cpuArchLabel"])
	}
	if summary, _ := dev["hardwareSummary"].(string); !strings.Contains(summary, "Windows") {
		t.Fatalf("expected Windows hardwareSummary, got %q", summary)
	}

	rt := state["runtime"].(map[string]any)
	gpuMap, ok := rt["gpu"].(map[string]any)
	if !ok {
		t.Fatalf("missing runtime.gpu metadata: %+v", rt)
	}
	if _, hasDetected := gpuMap["detected"]; !hasDetected {
		t.Fatalf("missing runtime.gpu.detected: %+v", gpuMap)
	}

	// 4. Verify DefaultWindowsScanDirs includes ModelsDir, Downloads, and Documents.
	dirs := DefaultWindowsScanDirs(paths, nil)
	joined := strings.ToLower(strings.Join(dirs, "|"))
	for _, want := range []string{strings.ToLower(paths.ModelsDir), "downloads", "documents"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected DefaultWindowsScanDirs to contain %q, got %v", want, dirs)
		}
	}
}

func TestRejectOllamaShimLlamaServer(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	_ = paths.EnsureDirs()

	// Create a 24 KB shim inside Ollama's internal lib\ollama directory and another tiny shim in <DataDir>\bin.
	ollamaShim := filepath.Join(tmp, "Programs", "Ollama", "lib", "ollama", "llama-server.exe")
	_ = os.MkdirAll(filepath.Dir(ollamaShim), 0o755)
	_ = os.WriteFile(ollamaShim, make([]byte, 24*1024), 0o755)
	if isValidStandaloneLlamaServer(ollamaShim) {
		t.Fatalf("expected Ollama 24 KB shim to be rejected")
	}
	// Even a >1 MiB binary under lib\ollama must be rejected as an internal Ollama shim.
	bigOllamaShim := filepath.Join(tmp, "Programs", "Ollama", "lib", "ollama", "big-llama-server.exe")
	_ = os.WriteFile(bigOllamaShim, make([]byte, 2*1024*1024), 0o755)
	if isValidStandaloneLlamaServer(bigOllamaShim) {
		t.Fatalf("expected binary inside lib/ollama to be rejected")
	}

	tinyManaged := filepath.Join(paths.DataDir, "bin", "llama-server.exe")
	_ = os.MkdirAll(filepath.Dir(tinyManaged), 0o755)
	_ = os.WriteFile(tinyManaged, make([]byte, 24*1024), 0o755)
	if isValidStandaloneLlamaServer(tinyManaged) {
		t.Fatalf("expected 24 KB shim in bin/ to be rejected")
	}

	// Real standalone binary (> 1 MiB) inside <DataDir>\bin\llama-cpp\ with ggml-cuda.dll MUST be discovered.
	managedDir := ManagedLlamaDir(paths)
	_ = os.MkdirAll(managedDir, 0o755)
	realBin := filepath.Join(managedDir, "llama-server.exe")
	_ = os.WriteFile(realBin, make([]byte, 2*1024*1024), 0o755)
	_ = os.WriteFile(filepath.Join(managedDir, "ggml-cuda.dll"), []byte("cuda-dll"), 0o644)

	found := DiscoverLlamaServerBinary("", paths)
	if !strings.EqualFold(filepath.Clean(found), filepath.Clean(realBin)) {
		t.Fatalf("expected managed binary %q, got %q", realBin, found)
	}
	backend, _ := DetectInstalledLlamaBackend(found)
	if backend != "cuda" {
		t.Fatalf("expected detected backend 'cuda', got %q", backend)
	}

	// Official modern shared-DLL llama.cpp builds ship a ~10 KB launcher next to llama-server-impl.dll / llama.dll.
	_ = os.WriteFile(realBin, make([]byte, 10*1024), 0o755)
	if isValidStandaloneLlamaServer(realBin) {
		t.Fatalf("expected 10 KB exe without sibling llama DLLs to be rejected")
	}
	_ = os.WriteFile(filepath.Join(managedDir, "llama-server-impl.dll"), make([]byte, 512*1024), 0o644)
	if !isValidStandaloneLlamaServer(realBin) {
		t.Fatalf("expected 10 KB modular llama-server.exe with sibling llama-server-impl.dll to be accepted")
	}
}

func TestNvidiaSMIParsingAndGPULayerRecommendations(t *testing.T) {
	csvOut := "NVIDIA GeForce RTX 3050 6GB Laptop GPU, 6144, 5900, 244, 621.40\n"
	snap, ok := ParseNvidiaSMICSV(csvOut)
	if !ok {
		t.Fatalf("expected valid nvidia-smi parse")
	}
	if snap.Name != "NVIDIA GeForce RTX 3050 6GB Laptop GPU" || snap.VRAMTotalMB != 6144 || snap.VRAMFreeMB != 5900 || snap.VRAMUsedMB != 244 || snap.DriverVersion != "621.40" {
		t.Fatalf("unexpected nvidia-smi snapshot: %+v", snap)
	}

	gpu := ApplyNvidiaSMISnapshot(GPUInfo{Vulkan: true}, snap)
	if !gpu.CUDA || gpu.VRAMTotalMB != 6144 || gpu.VRAMFreeMB != 5900 || gpu.CUDADriverVersion != "621.40" {
		t.Fatalf("unexpected merged GPUInfo: %+v", gpu)
	}
	if got := RecommendedBackend(gpu); got != "cuda" {
		t.Fatalf("expected RecommendedBackend=cuda, got %q", got)
	}
	if got := RecommendedContextSize(gpu, 16384); got != 8192 {
		t.Fatalf("expected RecommendedContextSize=8192 for 6GB VRAM, got %d", got)
	}

	// 1.7B Q4_K_M (~1.1 GB) fits comfortably in 5900 MB free VRAM -> full offload (99).
	if layers := RecommendedGPULayers(1150*1024*1024, gpu); layers != 99 {
		t.Fatalf("expected full offload (99) for 1.1 GB model on 6GB RTX 3050, got %d", layers)
	}
	// Large 10 GB model exceeds 5900 MB VRAM -> smart partial offload (between 4 and 48).
	if layers := RecommendedGPULayers(10*1024*1024*1024, gpu); layers < 4 || layers >= 99 {
		t.Fatalf("expected partial offload (4..48) for 10 GB model on 6GB RTX 3050, got %d", layers)
	}
	// CPU-only host -> 0 GPU layers.
	if layers := RecommendedGPULayers(1150*1024*1024, GPUInfo{Detected: false}); layers != 0 {
		t.Fatalf("expected 0 GPU layers on CPU-only host, got %d", layers)
	}

	// Verify modern --help probing produces CUDA desktop flags (--n-gpu-layers, --flash-attn on, --batch-size 512, --jinja).
	caps := ParseLlamaHelpFlags(`
	  --batch-size N
	  --ubatch-size N
	  -ctk, --cache-type-k TYPE
	  -ctv, --cache-type-v TYPE
	  -ngl, --n-gpu-layers N
	  -fa, --flash-attn [on|off|auto]
	  --jinja
	  --reasoning-budget N
	`)
	args := BuildOptimizedLlamaServerArgs(LlamaLaunchOptions{
		ModelPath:    "C:\\models\\qwen3.gguf",
		Port:         45272,
		ContextSize:  8192,
		ModelID:      "qwen3-1.7b",
		Threads:      4,
		KVCacheQuant: "q8_0",
		Backend:      "cuda",
		GPULayers:    99,
		FlashAttn:    true,
	}, caps)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--n-gpu-layers 99",
		"--flash-attn on",
		"--batch-size 512",
		"--ubatch-size 512",
		"--cache-type-k q8_0",
		"--cache-type-v q8_0",
		"--jinja",
		"--ctx-size 8192",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in CUDA launch args, got: %s", want, joined)
		}
	}
}

func makeZipBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestRuntimeInstallerWithHTTPTest(t *testing.T) {
	fakeLlamaBin := buildFakeLlamaServer(t)
	fakeBinBytes, err := os.ReadFile(fakeLlamaBin)
	if err != nil {
		t.Fatalf("read fake llama-server.exe: %v", err)
	}

	mainZip := makeZipBytes(t, map[string][]byte{
		"build/bin/llama-server.exe": fakeBinBytes,
		"build/bin/ggml-cuda.dll":    []byte("fake-ggml-cuda-dll"),
		"build/bin/llama.dll":        []byte("fake-llama-dll"),
		"README.md":                  []byte("ignored"),
	})
	cudartZip := makeZipBytes(t, map[string][]byte{
		"cudart64_12.dll": []byte("fake-cudart-dll"),
		"cublas64_12.dll": []byte("fake-cublas-dll"),
	})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/ggml-org/llama.cpp/releases/latest":
			// Mirror real GitHub: /releases/latest has 0 Windows zip assets -> must fall back to /releases list.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","draft":false,"prerelease":false,"assets":[]}`))
		case "/repos/ggml-org/llama.cpp/releases":
			w.Header().Set("Content-Type", "application/json")
			payload := fmt.Sprintf(`[
				{
					"tag_name": "b13435",
					"draft": false,
					"prerelease": true,
					"assets": [
						{"name":"llama-b13435-bin-win-cuda-12.4-x64.zip","size":%d,"browser_download_url":"%s/dl/main.zip"},
						{"name":"cudart-llama-bin-win-cuda-12.4-x64.zip","size":%d,"browser_download_url":"%s/dl/cudart.zip"},
						{"name":"llama-b13435-bin-win-vulkan-x64.zip","size":100,"browser_download_url":"%s/dl/vulkan.zip"}
					]
				}
			]`, len(mainZip), ts.URL, len(cudartZip), ts.URL, ts.URL)
			_, _ = w.Write([]byte(payload))
		case "/dl/main.zip":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(mainZip)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(mainZip)
		case "/dl/cudart.zip":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(cudartZip)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(cudartZip)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	// Verify GitHub URL allowlist rejects non-GitHub hosts.
	if !IsAllowedGitHubDownloadURL("https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama.zip") {
		t.Fatalf("expected github.com release URL allowed")
	}
	if !IsAllowedGitHubDownloadURL("https://release-assets.githubusercontent.com/github-production-release-asset/123") {
		t.Fatalf("expected release-assets.githubusercontent.com URL allowed")
	}
	if IsAllowedGitHubDownloadURL("https://evil.example.com/llama.zip") || IsAllowedGitHubDownloadURL("http://github.com/llama.zip") {
		t.Fatalf("expected non-HTTPS / non-GitHub download URL blocked")
	}

	tmp := t.TempDir()
	paths, _ := config.ResolvePaths(filepath.Join(tmp, "data"))
	_ = paths.EnsureDirs()

	events := newRecordingEventPublisher()
	svc := NewService(Options{
		Paths:                        paths,
		Ports:                        config.PortPlan{LocalAIPort: 45272},
		Events:                       events,
		GitHubAPIBaseURL:             ts.URL,
		OllamaBaseURL:                "http://127.0.0.1:1",
		AllowInsecureDownloadForTest: true,
	})

	svc.InstallRuntimeAsync(context.Background(), "cuda")
	_ = events.waitForEventType(t, "install_start", 5*time.Second)
	doneEv := events.waitForEventType(t, "install_done", 15*time.Second)
	if doneEv["ok"] != true || doneEv["backend"] != "cuda" || doneEv["version"] != "b13435" {
		t.Fatalf("unexpected install_done event: %+v", doneEv)
	}

	// Verify flat extraction into <DataDir>\bin\llama-cpp\.
	managedDir := ManagedLlamaDir(paths)
	for _, fname := range []string{"llama-server.exe", "ggml-cuda.dll", "llama.dll", "cudart64_12.dll", "cublas64_12.dll", ".runtime-meta.json"} {
		if _, err := os.Stat(filepath.Join(managedDir, fname)); err != nil {
			t.Fatalf("expected extracted file %s in %s: %v", fname, managedDir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(managedDir, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("non-binary README.md should not have been extracted")
	}

	// Verify GetStateJSON reflects installed CUDA runtime & telemetry fields.
	rawState := svc.GetStateJSON(context.Background())
	var state map[string]any
	if err := json.Unmarshal([]byte(rawState), &state); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	rt := state["runtime"].(map[string]any)
	if rt["llamaInstalled"] != true || rt["llamaBackend"] != "cuda" || rt["llamaVersion"] != "b13435" {
		t.Fatalf("expected installed CUDA b13435 runtime in GetStateJSON, got %+v", rt)
	}
	for _, key := range []string{"vramTotalMb", "vramFreeMb", "vramUsedMb", "cudaReady", "recommendedGpuLayers", "recommendedCtxSize"} {
		if _, exists := rt[key]; !exists {
			t.Fatalf("missing expected runtime field %q in GetStateJSON", key)
		}
	}
}

func TestEnsureRunningAutoStartSingleflightAndModelSwitch(t *testing.T) {
	fakeLlama := buildFakeLlamaServer(t)
	tmp := t.TempDir()
	paths, _ := config.ResolvePaths(filepath.Join(tmp, "data"))
	_ = paths.EnsureDirs()

	ports, err := config.ResolvePortPlan(0, 0, 0, 0)
	if err != nil {
		t.Fatalf("ResolvePortPlan: %v", err)
	}

	events := newRecordingEventPublisher()
	svc := NewService(Options{
		Paths:                     paths,
		Ports:                     ports,
		Events:                    events,
		OllamaBaseURL:             "http://127.0.0.1:1",
		LlamaServerBinaryOverride: fakeLlama,
		ServerStartTimeout:        10 * time.Second,
	})
	defer svc.Stop()

	// 1. With no models registered, EnsureRunning returns a clear error.
	if err := svc.EnsureRunning(context.Background(), ""); err == nil {
		t.Fatalf("expected error when no GGUF models are available")
	}

	// Register two valid local GGUF models.
	model1Path := filepath.Join(tmp, "Qwen3-1.7B-Q4_K_M.gguf")
	model2Path := filepath.Join(tmp, "Qwen3-4B-Q4_K_M.gguf")
	writeValidGGUF(t, model1Path, 2048)
	writeValidGGUF(t, model2Path, 4096)

	var imp1, imp2 struct {
		OK      bool   `json:"ok"`
		ModelID string `json:"modelId"`
	}
	_ = json.Unmarshal([]byte(svc.ImportLocalModelPath(model1Path)), &imp1)
	_ = json.Unmarshal([]byte(svc.ImportLocalModelPath(model2Path)), &imp2)
	if !imp1.OK || !imp2.OK {
		t.Fatalf("failed importing test models: imp1=%+v imp2=%+v", imp1, imp2)
	}

	// 2. Concurrent cold-start: 5 callers invoke EnsureRunning simultaneously -> singleflight startup, all succeed!
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = svc.EnsureRunning(context.Background(), "")
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("concurrent EnsureRunning[%d] failed: %v", i, e)
		}
	}
	if !svc.IsServerRunning() || svc.loadedModel() != imp1.ModelID {
		t.Fatalf("expected model1 (%q) running after cold EnsureRunning, got running=%v loaded=%q", imp1.ModelID, svc.IsServerRunning(), svc.loadedModel())
	}

	// Verify only 1 server_started event was emitted during the 5-way singleflight burst.
	events.mu.Lock()
	startedCount := 0
	for _, ev := range events.events {
		if len(ev.Args) > 0 {
			if m, ok := ev.Args[0].(map[string]any); ok && m["type"] == "server_started" {
				startedCount++
			}
		}
	}
	events.mu.Unlock()
	if startedCount != 1 {
		t.Fatalf("expected exactly 1 server_started event across 5 concurrent callers, got %d", startedCount)
	}

	// 3. Fast path when already running & healthy (no restart).
	svc.srvMu.Lock()
	firstProc := svc.proc
	svc.srvMu.Unlock()
	if err := svc.EnsureRunning(context.Background(), "agy-byok::auto::"+imp1.ModelID); err != nil {
		t.Fatalf("fast-path EnsureRunning failed: %v", err)
	}
	svc.srvMu.Lock()
	sameProc := svc.proc == firstProc
	svc.srvMu.Unlock()
	if !sameProc {
		t.Fatalf("expected fast-path EnsureRunning to reuse running llama-server process")
	}

	// 4. Explicit modelHint targeting model2 switches cleanly to model2.
	if err := svc.EnsureRunning(context.Background(), "agy-byok::local-huggingface::"+imp2.ModelID); err != nil {
		t.Fatalf("model switch EnsureRunning(model2) failed: %v", err)
	}
	if svc.loadedModel() != imp2.ModelID {
		t.Fatalf("expected loaded model switched to %q, got %q", imp2.ModelID, svc.loadedModel())
	}
	if eff := svc.EffectiveContextTokens(); eff <= 0 {
		t.Fatalf("expected positive EffectiveContextTokens, got %d", eff)
	}
}

func TestStopCancelsInFlightInstallAndZipTraversalBlocked(t *testing.T) {
	// 1. Stop() cancels an in-flight InstallRuntimeAsync cleanly.
	started := make(chan struct{}, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer ts.Close()

	tmp := t.TempDir()
	paths, err := config.ResolvePaths(tmp)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	_ = paths.EnsureDirs()
	events := newRecordingEventPublisher()
	svc := NewService(Options{
		Paths:                        paths,
		Events:                       events,
		GitHubAPIBaseURL:             ts.URL,
		OllamaBaseURL:                "http://127.0.0.1:1",
		AllowInsecureDownloadForTest: true,
	})
	svc.InstallRuntimeAsync(context.Background(), "cpu")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for InstallRuntimeAsync HTTP request")
	}
	_ = svc.Stop()
	errEv := events.waitForEventType(t, "install_error", 3*time.Second)
	if errEv["type"] != "install_error" {
		t.Fatalf("expected install_error on Stop() cancellation, got %+v", errEv)
	}

	// 2. extractLlamaZipFlat blocks zip-slip paths.
	badZip := filepath.Join(tmp, "bad.zip")
	zf, err := os.Create(badZip)
	if err != nil {
		t.Fatalf("create bad.zip: %v", err)
	}
	zw := zip.NewWriter(zf)
	wEntry, err := zw.Create("../escape.dll")
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	_, _ = wEntry.Write([]byte("evil"))
	_ = zw.Close()
	_ = zf.Close()

	if err := extractLlamaZipFlat(badZip, filepath.Join(tmp, "out")); err == nil {
		t.Fatalf("expected extractLlamaZipFlat to reject zip traversal path")
	}
}

func TestCPUHardwareTuningFlagsAndSettingsClamping(t *testing.T) {
	// 1. CPU recommended threads + batch size helpers
	if got := computeRecommendedCPUThreads(16, 8); got != 8 {
		t.Fatalf("expected 8 physical threads for 16 logical / 8 physical, got %d", got)
	}
	if got := computeRecommendedCPUThreads(2, 1); got != 2 {
		t.Fatalf("expected 2 threads for 2 logical CPUs, got %d", got)
	}
	if got := computeRecommendedCPUThreads(64, 32); got != 24 {
		t.Fatalf("expected 24 thread cap for 64 logical / 32 physical, got %d", got)
	}
	b, ub := RecommendedBatchSizes(GPUInfo{Detected: true, CUDA: true, VRAMTotalMB: 12288}, 32768)
	if b != 1024 || ub != 512 {
		t.Fatalf("expected (1024, 512) for 12GB VRAM, got (%d, %d)", b, ub)
	}
	b2, ub2 := RecommendedBatchSizes(GPUInfo{}, 8192)
	if b2 != 512 || ub2 != 256 {
		t.Fatalf("expected (512, 256) for low RAM CPU host, got (%d, %d)", b2, ub2)
	}

	// 2. ParseLlamaHelpFlags new flags + BuildOptimizedLlamaServerArgs gating
	caps := ParseLlamaHelpFlags(`
	  --batch-size N
	  --ubatch-size N
	  --threads-batch N
	  --cache-reuse N
	  -ctk, --cache-type-k TYPE
	  -ctv, --cache-type-v TYPE
	  -ngl, --n-gpu-layers N
	  -fa, --flash-attn [on|off|auto]
	  --no-mmap
	  --mmap
	  --mlock
	  --jinja
	  --reasoning-budget N
	`)
	if !caps.HasThreadsBatch || !caps.HasCacheReuse || !caps.HasMlock || !caps.HasNoMmap || !caps.HasMmap || !caps.FlashAttnTakesArg {
		t.Fatalf("expected new help flags detected, got %+v", caps)
	}
	args := BuildOptimizedLlamaServerArgs(LlamaLaunchOptions{
		ModelPath:     "C:\\models\\qwen3.gguf",
		Port:          45272,
		ContextSize:   8192,
		ModelID:       "qwen3-1.7b",
		Threads:       8,
		ThreadsBatch:  8,
		KVCacheQuant:  "q8_0",
		Backend:       "cuda",
		GPULayers:     99,
		FlashAttn:     true,
		FlashAttnMode: "auto",
		BatchSize:     1024,
		UBatchSize:    512,
		CacheReuse:    256,
		MmapMode:      "no_mmap",
		Mlock:         true,
	}, caps)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--threads-batch 8",
		"--batch-size 1024",
		"--ubatch-size 512",
		"--cache-reuse 256",
		"--flash-attn auto",
		"--no-mmap",
		"--mlock",
		"--n-gpu-layers 99",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in tuned launch args, got: %s", want, joined)
		}
	}

	// Capability gating: build without --no-mmap/--mlock/--threads-batch never emits them
	minCaps := ParseLlamaHelpFlags("  --batch-size N\n  --jinja\n")
	argsMin := strings.Join(BuildOptimizedLlamaServerArgs(LlamaLaunchOptions{
		ModelPath:     "C:\\models\\qwen3.gguf",
		Port:          45272,
		ContextSize:   8192,
		Threads:       4,
		ThreadsBatch:  8,
		KVCacheQuant:  "q8_0",
		Backend:       "cpu",
		FlashAttnMode: "on",
		MmapMode:      "no_mmap",
		Mlock:         true,
		CacheReuse:    256,
	}, minCaps), " ")
	for _, forbidden := range []string{"--no-mmap", "--mlock", "--threads-batch", "--cache-reuse", "--ubatch-size"} {
		if strings.Contains(argsMin, forbidden) {
			t.Fatalf("expected unprobed/unadvertised flag %s omitted, got: %s", forbidden, argsMin)
		}
	}

	// 3. ModelStore settings persistence, flashAttn <-> flashAttnMode sync, and ubatchSize clamping
	dir := t.TempDir()
	st := NewModelStore(filepath.Join(dir, "local_llm_config.json"), filepath.Join(dir, "models"), DefaultPort)
	_, cfg, err := st.UpdateSettings(map[string]any{
		"perfPreset":    "fast",
		"threadsBatch":  6,
		"batchSize":     512,
		"ubatchSize":    1024, // exceeds batchSize -> clamped to 512
		"flashAttnMode": "auto",
		"cacheReuse":    512,
		"mmapMode":      "no_mmap",
		"mlock":         true,
	}, 16384)
	if err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	if cfg.PerfPreset != "fast" || cfg.ThreadsBatch != 6 || cfg.BatchSize != 512 || cfg.UBatchSize != 512 ||
		cfg.FlashAttnMode != "auto" || !cfg.FlashAttn || cfg.CacheReuse != 512 || cfg.MmapMode != "no_mmap" || !cfg.Mlock {
		t.Fatalf("unexpected normalized config after update: %+v", cfg)
	}
	_, cfg2, err := st.UpdateSettings(map[string]any{"flashAttnMode": "off"}, 16384)
	if err != nil || cfg2.FlashAttn || cfg2.FlashAttnMode != "off" {
		t.Fatalf("expected flashAttn=false when flashAttnMode=off, got cfg2=%+v err=%v", cfg2, err)
	}
	red := RedactedSettingsMap(cfg2)
	for _, k := range []string{"perfPreset", "threadsBatch", "batchSize", "ubatchSize", "flashAttnMode", "cacheReuse", "mmapMode", "mlock"} {
		if _, exists := red[k]; !exists {
			t.Fatalf("expected %q in redacted settings map", k)
		}
	}
}

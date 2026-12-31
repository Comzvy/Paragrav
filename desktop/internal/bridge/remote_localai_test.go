package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/gateway"
	"paragrav-desktop/internal/localai"
)

func writeFakeGGUFFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
	}
	payload := append([]byte("GGUF"), make([]byte, 256)...)
	if err := os.WriteFile(p, payload, 0o644); err != nil {
		t.Fatalf("write fake gguf %s: %v", p, err)
	}
}

func setupRealRemoteLocalAIEnv(t *testing.T, hfServerURL, ollamaURL string) (*RemoteLocalAIBridge, *localai.Service, *gateway.Server, *Dispatcher, *EventHub, *config.Paths, *mockWin32Host, *atomic.Int32) {
	t.Helper()
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(tmp)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}

	gwPort, err := config.ResolveAvailablePort(0, nil, nil)
	if err != nil {
		t.Fatalf("ResolveAvailablePort: %v", err)
	}
	ports := config.PortPlan{
		CorePort:      45257,
		WorkbenchPort: 45259,
		GatewayPort:   gwPort,
		LocalAIPort:   45272,
	}

	events := NewEventHub(nil)
	host := &mockWin32Host{systemTheme: "light"}

	gw, err := gateway.New(gateway.Options{
		Paths:    paths,
		PortPlan: ports,
		Tokens:   tokens,
		Win32:    host,
		Events:   events,
	})
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	if err := gw.Start(context.Background()); err != nil {
		t.Fatalf("gateway.Start: %v", err)
	}
	t.Cleanup(func() {
		_ = gw.Stop(context.Background())
	})

	scanDir := filepath.Join(tmp, "allowed-scan")
	_ = os.MkdirAll(scanDir, 0o755)
	svc := localai.NewService(localai.Options{
		Paths:                        paths,
		Ports:                        ports,
		Gateway:                      gw,
		Events:                       events,
		Win32:                        host,
		HFBaseURL:                    hfServerURL,
		OllamaBaseURL:                ollamaURL,
		StrataBaseURL:                ollamaURL,
		AllowInsecureDownloadForTest: true,
		DefaultScanDirsOverride:      []string{scanDir},
	})
	t.Cleanup(func() {
		_ = svc.Stop()
	})

	var metaRefreshCount atomic.Int32
	disp := NewDispatcher(Options{
		Paths:   paths,
		Prefs:   prefs,
		Tokens:  tokens,
		Ports:   ports,
		Events:  events,
		Host:    host,
		Gateway: gw,
		LocalAI: svc,
		OnAmbientThemeChanged: func(config.AmbientThemePrefs) {
			metaRefreshCount.Add(1)
		},
	})

	rem := NewRemoteLocalAIBridge(RemoteLocalAIOptions{
		Paths:          paths,
		LocalAI:        svc,
		Dispatcher:     disp,
		Events:         events,
		DesktopVersion: "1.0.0-test",
		PollInterval:   25 * time.Millisecond,
		OnMetadataRefresh: func() {
			metaRefreshCount.Add(1)
		},
	})
	return rem, svc, gw, disp, events, paths, host, &metaRefreshCount
}

func TestRemoteLocalAIActionAllowlistAndSecurityRejections(t *testing.T) {
	rem, _, _, _, _, paths, _, _ := setupRealRemoteLocalAIEnv(t, "", "")

	// 1. Unknown action rejected
	res := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		Format:    RemoteLocalAICmdFormat,
		RequestID: "req-unknown-1",
		Action:    "execShell",
		Params:    map[string]any{"cmd": "whoami"},
	})
	if res.OK || !strings.Contains(res.Error, "Unsupported") {
		t.Fatalf("expected unknown action rejected, got %+v", res)
	}

	// 2. Invalid/traversal requestId rejected
	for _, badID := range []string{"", "../evil", "req with space", strings.Repeat("a", 130)} {
		r := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
			RequestID: badID,
			Action:    "status",
		})
		if r.OK {
			t.Fatalf("expected bad requestId %q rejected, got %+v", badID, r)
		}
	}

	// 3. Replayed requestId rejected
	r1 := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		Format:    RemoteLocalAICmdFormat,
		RequestID: "req-replay-1",
		Action:    "status",
	})
	if !r1.OK {
		t.Fatalf("first status command failed: %+v", r1)
	}
	r2 := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		Format:    RemoteLocalAICmdFormat,
		RequestID: "req-replay-1",
		Action:    "status",
	})
	if r2.OK || !strings.Contains(strings.ToLower(r2.Error), "replay") {
		t.Fatalf("expected replayed requestId rejected, got %+v", r2)
	}

	// 4. Stale timestampMs rejected
	rStale := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID:   "req-stale-1",
		Action:      "status",
		TimestampMs: time.Now().Add(-30 * time.Minute).UnixMilli(),
	})
	if rStale.OK || !strings.Contains(strings.ToLower(rStale.Error), "stale") {
		t.Fatalf("expected stale command rejected, got %+v", rStale)
	}

	// 5. downloadModel rejects direct URL / traversal params
	rRawURL := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-dl-url",
		Action:    "downloadModel",
		Params: map[string]any{
			"repoId":   "unsloth/Qwen3-1.7B-GGUF",
			"filename": "Qwen3-1.7B-Q4_K_M.gguf",
			"url":      "http://127.0.0.1:45260/evil.gguf",
		},
	})
	if rRawURL.OK {
		t.Fatalf("expected direct url param rejected: %+v", rRawURL)
	}
	rTrav := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-dl-trav",
		Action:    "downloadModel",
		Params: map[string]any{
			"repoId":   "../evil",
			"filename": "../../escape.gguf",
		},
	})
	if rTrav.OK {
		t.Fatalf("expected traversal download rejected: %+v", rTrav)
	}

	// 6. deleteModel rejects raw path and traversal modelId
	rDelPath := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-del-path",
		Action:    "deleteModel",
		Params:    map[string]any{"path": paths.BYOKConfigFile},
	})
	if rDelPath.OK {
		t.Fatalf("expected path deletion rejected: %+v", rDelPath)
	}
	rDelTrav := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-del-trav",
		Action:    "deleteModel",
		Params:    map[string]any{"modelId": "..\\config\\byok-config"},
	})
	if rDelTrav.OK {
		t.Fatalf("expected traversal modelId rejected: %+v", rDelTrav)
	}

	// 7. installRuntime rejects unsupported backends
	rBadRT := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-rt-bad",
		Action:    "installRuntime",
		Params:    map[string]any{"backend": "litert"},
	})
	if rBadRT.OK {
		t.Fatalf("expected unsupported installRuntime backend rejected: %+v", rBadRT)
	}

	// 8. updateSettings rejects port / extraScanDirs / unknown keys
	for _, badKey := range []string{"port", "extraScanDirs", "shellCmd"} {
		rBadSet := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
			RequestID: "req-set-" + badKey,
			Action:    "updateSettings",
			Params:    map[string]any{badKey: 9999},
		})
		if rBadSet.OK {
			t.Fatalf("expected updateSettings key %q rejected: %+v", badKey, rBadSet)
		}
	}

	// 8b. sanitizeRemoteSettingsPatch validates new tuning keys strictly
	validPatch, errMsg := sanitizeRemoteSettingsPatch(map[string]any{
		"perfPreset":    "fast",
		"threadsBatch":  8,
		"batchSize":     1024,
		"ubatchSize":    512,
		"flashAttnMode": "auto",
		"cacheReuse":    256,
		"mmapMode":      "no_mmap",
		"mlock":         true,
	})
	if errMsg != "" || validPatch["perfPreset"] != "fast" || validPatch["batchSize"] != 1024 || validPatch["mlock"] != true {
		t.Fatalf("expected valid tuning patch accepted, got patch=%+v err=%q", validPatch, errMsg)
	}
	invalidPatches := []map[string]any{
		{"batchSize": 99999},
		{"ubatchSize": 4},
		{"mmapMode": "bad"},
		{"flashAttnMode": "yes"},
		{"mlock": "true"},
		{"perfPreset": "turbo"},
		{"threadsBatch": -1},
		{"cacheReuse": 99999},
	}
	for i, badPatch := range invalidPatches {
		if _, msg := sanitizeRemoteSettingsPatch(badPatch); msg == "" {
			t.Fatalf("expected invalid tuning patch #%d (%+v) rejected", i, badPatch)
		}
	}

	// 9. importScannedModel rejects file outside allowed scan directories
	outsideFile := filepath.Join(t.TempDir(), "outside.gguf")
	writeFakeGGUFFile(t, outsideFile)
	rOut := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-imp-outside",
		Action:    "importScannedModel",
		Params:    map[string]any{"path": outsideFile},
	})
	if rOut.OK {
		t.Fatalf("expected outside scan dir import rejected: %+v", rOut)
	}

	// 10. Oversized cmd file (> 64 KiB) rejected and unlinked
	oversized := make([]byte, maxRemoteLocalAICmdBytes+1024)
	for i := range oversized {
		oversized[i] = ' '
	}
	if err := os.WriteFile(paths.RemoteLocalAICmdFile, oversized, 0o600); err != nil {
		t.Fatalf("write oversized cmd: %v", err)
	}
	if !rem.PollCommandOnce(context.Background()) {
		t.Fatal("expected PollCommandOnce to process oversized cmd file")
	}
	if _, err := os.Stat(paths.RemoteLocalAICmdFile); !os.IsNotExist(err) {
		t.Fatalf("expected oversized cmd file to be removed after rejection")
	}
	resBytes, err := os.ReadFile(paths.RemoteLocalAIResFile)
	if err != nil {
		t.Fatalf("read res file: %v", err)
	}
	if !strings.Contains(string(resBytes), "64 KiB") {
		t.Fatalf("expected 64 KiB error in res file, got %s", string(resBytes))
	}
}

func TestRemoteLocalAIEndToEndFileIPCAndBYOKSync(t *testing.T) {
	// Mock Hugging Face Hub + GGUF binary download + Ollama /api/tags
	hfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/models") && r.URL.Query().Get("search") != "":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"unsloth/Qwen3-1.7B-GGUF","downloads":50000,"likes":400,"tags":["gguf"]}]`))
		case r.URL.Path == "/api/models/unsloth/Qwen3-1.7B-GGUF":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"unsloth/Qwen3-1.7B-GGUF","siblings":[{"rfilename":"Qwen3-1.7B-Q4_K_M.gguf","size":512}]}`))
		case strings.HasPrefix(r.URL.Path, "/unsloth/Qwen3-1.7B-GGUF/resolve/main/Qwen3-1.7B-Q4_K_M.gguf"):
			payload := append([]byte("GGUF"), make([]byte, 508)...)
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer hfSrv.Close()

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3.2:3b","size":2147483648,"details":{"parameter_size":"3B","quantization_level":"Q4_K_M"}}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollamaSrv.Close()

	rem, _, gw, disp, events, paths, _, _ := setupRealRemoteLocalAIEnv(t, hfSrv.URL, ollamaSrv.URL)

	evCh, unsub := events.Subscribe()
	defer unsub()

	rem.Start()
	defer rem.Stop()

	// Helper: send a file-backed command via cmd.json and wait for correlated res.json.
	sendCmd := func(reqID, action string, params map[string]any) RemoteLocalAIResponse {
		t.Helper()
		cmdBytes, _ := json.Marshal(RemoteLocalAICommand{
			Format:      RemoteLocalAICmdFormat,
			RequestID:   reqID,
			Action:      action,
			Params:      params,
			TimestampMs: time.Now().UnixMilli(),
		})
		if err := config.WriteSecretFileAtomic(paths.RemoteLocalAICmdFile, cmdBytes); err != nil {
			t.Fatalf("write cmd %s: %v", reqID, err)
		}
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			raw, err := os.ReadFile(paths.RemoteLocalAIResFile)
			if err == nil && len(raw) > 0 {
				var resp RemoteLocalAIResponse
				if json.Unmarshal(raw, &resp) == nil && resp.RequestID == reqID {
					return resp
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for response to %s (%s)", reqID, action)
		return RemoteLocalAIResponse{}
	}

	// 1. Initial state file exists and is secret-free.
	stateRaw, err := os.ReadFile(paths.RemoteLocalAIStateFile)
	if err != nil {
		t.Fatalf("read initial state file: %v", err)
	}
	if strings.Contains(string(stateRaw), disp.BridgeToken()) || strings.Contains(string(stateRaw), gw.GatewayToken()) {
		t.Fatalf("state snapshot leaked session tokens!")
	}

	// 2. scanModels / discoverOllama detects mock Ollama model + scanned GGUF.
	allowedGGUF := filepath.Join(paths.ModelsDir, "local-scan-test.gguf")
	writeFakeGGUFFile(t, allowedGGUF)
	scanResp := sendCmd("req-scan-1", "scanModels", nil)
	if !scanResp.OK {
		t.Fatalf("scanModels failed: %+v", scanResp)
	}
	if running, _ := scanResp.Data["ollamaRunning"].(bool); !running {
		t.Fatalf("expected ollamaRunning=true in scanModels, got %+v", scanResp.Data)
	}
	// 2b. discoverStrata / checkStrataConnection respond cleanly (Strata not running in mock env).
	strataDisc := sendCmd("req-strata-disc", "discoverStrata", nil)
	if !strataDisc.OK {
		t.Fatalf("discoverStrata failed: %+v", strataDisc)
	}
	strataChk := sendCmd("req-strata-chk", "checkStrataConnection", map[string]any{"baseUrl": "http://127.0.0.1:1"})
	if strataChk.OK {
		// Unreachable port returns okResp with inner ok=false/running=false.
		if running, _ := strataChk.Data["running"].(bool); running {
			t.Fatalf("expected strata running=false on unreachable port, got %+v", strataChk.Data)
		}
	}

	// 3. importScannedModel adds the GGUF and syncs BYOK.
	impResp := sendCmd("req-imp-1", "importScannedModel", map[string]any{"path": allowedGGUF})
	if !impResp.OK || !impResp.ByokSynced {
		t.Fatalf("importScannedModel failed: %+v", impResp)
	}
	modelID, _ := impResp.Data["modelId"].(string)
	if modelID == "" {
		t.Fatalf("expected non-empty modelId from import, got %+v", impResp.Data)
	}

	// 4. toggleModel disables -> syncs byok-config.json enabled=false, then enables -> enabled=true.
	togOff := sendCmd("req-tog-off", "toggleModel", map[string]any{"modelId": modelID, "enabled": false})
	if !togOff.OK || !togOff.ByokSynced {
		t.Fatalf("toggleModel(false) failed: %+v", togOff)
	}
	enMap, profEn := disp.LocalAIEnabledState()
	if profEn || enMap[modelID] {
		t.Fatalf("expected model disabled in BYOK after toggleModel(false), got profEn=%v map=%+v", profEn, enMap)
	}

	togOn := sendCmd("req-tog-on", "toggleModel", map[string]any{"modelId": modelID, "enabled": true})
	if !togOn.OK || !togOn.ByokSynced {
		t.Fatalf("toggleModel(true) failed: %+v", togOn)
	}
	enMap2, profEn2 := disp.LocalAIEnabledState()
	if !profEn2 || !enMap2[modelID] {
		t.Fatalf("expected model enabled in BYOK after toggleModel(true), got profEn=%v map=%+v", profEn2, enMap2)
	}

	// Verify __onAgAiProfileSwitched fired on Desktop UI!
	sawSwitch := false
	drainDeadline := time.After(500 * time.Millisecond)
drainLoop:
	for !sawSwitch {
		select {
		case ev := <-evCh:
			if ev.Callback == CallbackAiProfileSwitched {
				sawSwitch = true
			}
		case <-drainDeadline:
			break drainLoop
		}
	}
	if !sawSwitch {
		t.Fatal("expected CallbackAiProfileSwitched event after toggleModel")
	}

	// 5. updateSettings persists contextSize/gpuLayers/backend/hfToken and NEVER leaks hfToken.
	const secretHF = "hf_super_secret_token_99999"
	setResp := sendCmd("req-set-1", "updateSettings", map[string]any{
		"contextSize": 16384,
		"gpuLayers":   32,
		"backend":     "vulkan",
		"hfToken":     secretHF,
	})
	if !setResp.OK {
		t.Fatalf("updateSettings failed: %+v", setResp)
	}
	resRaw, _ := os.ReadFile(paths.RemoteLocalAIResFile)
	stateRaw2, _ := os.ReadFile(paths.RemoteLocalAIStateFile)
	if strings.Contains(string(resRaw), secretHF) || strings.Contains(string(stateRaw2), secretHF) {
		t.Fatalf("hfToken leaked into remote state or response file!")
	}
	if _, err := os.Stat(paths.RemoteLocalAICmdFile); !os.IsNotExist(err) {
		t.Fatalf("cmd file should have been deleted immediately so hfToken never lingers")
	}

	// 6. searchHuggingFace + listRepoFiles + downloadModel complete cleanly.
	sr := sendCmd("req-search-1", "searchHuggingFace", map[string]any{"query": "qwen3"})
	if !sr.OK {
		t.Fatalf("searchHuggingFace failed: %+v", sr)
	}
	lr := sendCmd("req-files-1", "listRepoFiles", map[string]any{"repoId": "unsloth/Qwen3-1.7B-GGUF"})
	if !lr.OK {
		t.Fatalf("listRepoFiles failed: %+v", lr)
	}
	dl := sendCmd("req-dl-1", "downloadModel", map[string]any{
		"repoId":   "unsloth/Qwen3-1.7B-GGUF",
		"filename": "Qwen3-1.7B-Q4_K_M.gguf",
	})
	if !dl.OK {
		t.Fatalf("downloadModel failed: %+v", dl)
	}
	dlModelID, _ := dl.Data["modelId"].(string)

	// Wait for background download completion to appear in paragrav-desktop-localai-state.json.
	dlDone := false
	dlDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(dlDeadline) {
		raw, rErr := os.ReadFile(paths.RemoteLocalAIStateFile)
		if rErr == nil && strings.Contains(string(raw), dlModelID) && strings.Contains(string(raw), `"status": "complete"`) {
			dlDone = true
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !dlDone {
		raw, _ := os.ReadFile(paths.RemoteLocalAIStateFile)
		t.Fatalf("expected downloaded model %q + complete status in state.json, got:\n%s", dlModelID, string(raw))
	}

	// 7. deleteModel removes the managed downloaded model cleanly.
	delResp := sendCmd("req-del-1", "deleteModel", map[string]any{"modelId": dlModelID})
	if !delResp.OK || !delResp.ByokSynced {
		t.Fatalf("deleteModel failed: %+v", delResp)
	}
}

func TestRemoteAmbientThemePersistenceAndLiveBroadcast(t *testing.T) {
	rem, _, _, disp, events, paths, host, metaRefreshCount := setupRealRemoteLocalAIEnv(t, "", "")

	var sinkMu sync.Mutex
	var sinkScripts []string
	events.SetScriptSink(func(js string) {
		sinkMu.Lock()
		sinkScripts = append(sinkScripts, js)
		sinkMu.Unlock()
	})
	evCh, unsub := events.Subscribe()
	defer unsub()

	rem.Start()
	defer rem.Stop()

	// Send setAmbientTheme via remote cmd.json (simulating Android Remote saving Desktop's theme).
	cmdBytes, _ := json.Marshal(RemoteLocalAICommand{
		Format:    RemoteLocalAICmdFormat,
		RequestID: "req-amb-1",
		Action:    "setAmbientTheme",
		Params: map[string]any{
			"enabled": true,
			"color":   "#0f8a78",
			"glass":   "crystal",
			"glow":    "vivid",
		},
		TimestampMs: time.Now().UnixMilli(),
	})
	if err := config.WriteSecretFileAtomic(paths.RemoteLocalAICmdFile, cmdBytes); err != nil {
		t.Fatalf("write cmd: %v", err)
	}

	var resp RemoteLocalAIResponse
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(paths.RemoteLocalAIResFile)
		if err == nil && json.Unmarshal(raw, &resp) == nil && resp.RequestID == "req-amb-1" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !resp.OK {
		t.Fatalf("setAmbientTheme failed: %+v", resp)
	}
	if !resp.AmbientTheme.Enabled || resp.AmbientTheme.Color != "#0F8A78" || resp.AmbientTheme.Glass != config.AmbientGlassCrystal || resp.AmbientTheme.Glow != config.AmbientGlowVivid {
		t.Fatalf("unexpected normalized response ambientTheme: %+v", resp.AmbientTheme)
	}

	// 1. Persisted atomically to desktop-prefs.json (survives full restart!).
	reloaded, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("reload desktop-prefs.json: %v", err)
	}
	gotPersisted := reloaded.Get().AmbientTheme
	if !gotPersisted.Enabled || gotPersisted.Color != "#0F8A78" || gotPersisted.Glass != config.AmbientGlassCrystal || gotPersisted.Glow != config.AmbientGlowVivid {
		t.Fatalf("desktop-prefs.json did not persist AmbientTheme: %+v", gotPersisted)
	}

	// 2. DWM titlebar updated live to dark polarity.
	if host.titleBarDark == nil || !*host.titleBarDark {
		t.Fatalf("expected DWM titlebar dark=true when Ambient enabled, got %v", host.titleBarDark)
	}

	// 3. Live EventHub SSE + WebView2 ExecuteScript broadcast fired for Desktop UI & LAN tabs!
	sawAmbientEv := false
	evDeadline := time.After(time.Second)
	for !sawAmbientEv {
		select {
		case ev := <-evCh:
			if ev.Callback == CallbackAmbientThemeChanged {
				sawAmbientEv = true
			}
		case <-evDeadline:
			t.Fatal("timed out waiting for CallbackAmbientThemeChanged event")
		}
	}
	sinkMu.Lock()
	foundSink := false
	for _, s := range sinkScripts {
		if strings.Contains(s, "__onAgAmbientThemeChanged") && strings.Contains(s, "#0F8A78") {
			foundSink = true
			break
		}
	}
	sinkMu.Unlock()
	if !foundSink {
		t.Fatalf("expected WebView2 ScriptSink to receive __onAgAmbientThemeChanged, got %v", sinkScripts)
	}

	// 4. Remote metadata refresh hook fired and state.json reflects updated ambientTheme.
	if metaRefreshCount.Load() < 1 {
		t.Fatalf("expected OnMetadataRefresh / OnAmbientThemeChanged called")
	}
	stateRaw, err := os.ReadFile(paths.RemoteLocalAIStateFile)
	if err != nil {
		t.Fatalf("read state.json: %v", err)
	}
	if !strings.Contains(string(stateRaw), `"#0F8A78"`) {
		t.Fatalf("state.json missing updated ambientTheme color: %s", string(stateRaw))
	}

	// 5. getAmbientTheme returns exact saved value.
	getResp := rem.ExecuteCommand(context.Background(), RemoteLocalAICommand{
		RequestID: "req-amb-get",
		Action:    "getAmbientTheme",
	})
	if !getResp.OK || !getResp.AmbientTheme.Enabled || getResp.AmbientTheme.Color != "#0F8A78" {
		t.Fatalf("getAmbientTheme mismatch: %+v", getResp)
	}

	// 6. Local desktopSetPref("ambientTheme", ...) (e.g. from LAN Remote :45263) also broadcasts live!
	prevCount := metaRefreshCount.Load()
	tok := disp.BridgeToken()
	disRes := disp.Dispatch(context.Background(), "desktopSetPref", rawArgs(tok, "ambientTheme", `{"enabled":false,"color":"#264AD9","glass":"subtle","glow":"soft"}`), tok)
	if !disRes.OK || disRes.Value != true {
		t.Fatalf("desktopSetPref(ambientTheme) disable failed: %+v", disRes)
	}
	if metaRefreshCount.Load() <= prevCount {
		t.Fatalf("expected OnAmbientThemeChanged invoked on desktopSetPref")
	}
	if host.titleBarDark == nil || *host.titleBarDark {
		t.Fatalf("expected DWM titlebar restored to light=false after ambient disable, got %v", host.titleBarDark)
	}
}

func TestRemoteLocalAIPollConsecutiveSameSizeAndIdenticalMtime(t *testing.T) {
	rem, _, _, disp, _, paths, _, _ := setupRealRemoteLocalAIEnv(t, "", "")

	fixedTime := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	nowMs := time.Now().UnixMilli()

	cmd1 := fmt.Sprintf(
		`{"format":"%s","requestId":"req-same-1","action":"setAmbientTheme","params":{"enabled":true,"color":"#112233","glass":"balanced","glow":"rich"},"sentAtMs":%d}`,
		RemoteLocalAICmdFormat, nowMs,
	)
	cmd2 := fmt.Sprintf(
		`{"format":"%s","requestId":"req-same-2","action":"setAmbientTheme","params":{"enabled":true,"color":"#445566","glass":"balanced","glow":"rich"},"sentAtMs":%d}`,
		RemoteLocalAICmdFormat, nowMs,
	)
	if len(cmd1) != len(cmd2) {
		t.Fatalf("test setup error: expected identical byte lengths, got %d vs %d", len(cmd1), len(cmd2))
	}

	// Command 1 with fixed timestamp
	if err := os.WriteFile(paths.RemoteLocalAICmdFile, []byte(cmd1), 0o600); err != nil {
		t.Fatalf("write cmd1: %v", err)
	}
	if err := os.Chtimes(paths.RemoteLocalAICmdFile, fixedTime, fixedTime); err != nil {
		t.Fatalf("chtimes cmd1: %v", err)
	}
	if !rem.PollCommandOnce(context.Background()) {
		t.Fatal("expected PollCommandOnce to process cmd1")
	}
	if got := disp.GetAmbientTheme().Color; got != "#112233" {
		t.Fatalf("expected #112233 after cmd1, got %q", got)
	}
	if _, err := os.Stat(paths.RemoteLocalAICmdFile); !os.IsNotExist(err) {
		t.Fatalf("cmd1 file should have been removed after read")
	}

	// Command 2 with EXACT same byte size and EXACT same Windows timestamp tick!
	if err := os.WriteFile(paths.RemoteLocalAICmdFile, []byte(cmd2), 0o600); err != nil {
		t.Fatalf("write cmd2: %v", err)
	}
	if err := os.Chtimes(paths.RemoteLocalAICmdFile, fixedTime, fixedTime); err != nil {
		t.Fatalf("chtimes cmd2: %v", err)
	}
	if !rem.PollCommandOnce(context.Background()) {
		t.Fatal("expected PollCommandOnce to process consecutive same-size cmd2 with identical mtime")
	}
	var resp2 RemoteLocalAIResponse
	raw2, err := os.ReadFile(paths.RemoteLocalAIResFile)
	if err != nil {
		t.Fatalf("read res2: %v", err)
	}
	if err := json.Unmarshal(raw2, &resp2); err != nil {
		t.Fatalf("unmarshal res2: %v", err)
	}
	if !resp2.OK || resp2.RequestID != "req-same-2" {
		t.Fatalf("expected ok response for req-same-2, got %+v", resp2)
	}
	if got := disp.GetAmbientTheme().Color; got != "#445566" {
		t.Fatalf("expected #445566 after cmd2, got %q", got)
	}
}

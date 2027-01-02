package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/catalogue"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// ---------------------------------------------------------------------------
// Test Doubles
// ---------------------------------------------------------------------------

type mockWin32Host struct {
	mu                 sync.Mutex
	systemTheme        string
	titleBarDark       *bool
	keepScreenOn       *bool
	clipboard          string
	openedFiles        []string
	pickedDir          string
	pickedModelFile    string
	shownNotifs        []string
	cancelledNotifs    []string
	evalScripts        []string
	foreground         bool
	savedBlobPath      string
	savedBlobFilename  string
	savedBlobRawBase64 string
	enableSaveBlobHook bool
}

func (m *mockWin32Host) GetSystemTheme() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.systemTheme == "" {
		return "dark"
	}
	return m.systemTheme
}
func (m *mockWin32Host) SetTitleBarTheme(dark bool) {
	m.mu.Lock()
	m.titleBarDark = &dark
	m.mu.Unlock()
}
func (m *mockWin32Host) SetKeepScreenOn(enabled bool) error {
	m.mu.Lock()
	m.keepScreenOn = &enabled
	m.mu.Unlock()
	return nil
}
func (m *mockWin32Host) ReadClipboard() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clipboard, nil
}
func (m *mockWin32Host) WriteClipboard(text string) error {
	m.mu.Lock()
	m.clipboard = text
	m.mu.Unlock()
	return nil
}
func (m *mockWin32Host) OpenExternalURL(_ string) error { return nil }
func (m *mockWin32Host) OpenLocalFile(absPath string) error {
	m.mu.Lock()
	m.openedFiles = append(m.openedFiles, absPath)
	m.mu.Unlock()
	return nil
}
func (m *mockWin32Host) PickDirectory(_, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pickedDir, nil
}
func (m *mockWin32Host) PickModelFile(_, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pickedModelFile, nil
}
func (m *mockWin32Host) ShowNotification(tag, _, _ string, _ bool) error {
	m.mu.Lock()
	m.shownNotifs = append(m.shownNotifs, tag)
	m.mu.Unlock()
	return nil
}
func (m *mockWin32Host) CancelNotification(tag string) error {
	m.mu.Lock()
	m.cancelledNotifs = append(m.cancelledNotifs, tag)
	m.mu.Unlock()
	return nil
}
func (m *mockWin32Host) IsForeground() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.foreground
}
func (m *mockWin32Host) EvalJS(script string) error {
	m.mu.Lock()
	m.evalScripts = append(m.evalScripts, script)
	m.mu.Unlock()
	return nil
}
func (m *mockWin32Host) SystemInfo(_ string) contracts.SystemInfoSnapshot {
	return contracts.SystemInfoSnapshot{OK: true, OS: "windows"}
}

type mockWin32HostWithSaveBlob struct {
	*mockWin32Host
}

func (m *mockWin32HostWithSaveBlob) SaveBlob(base64Data, filename, _ string) (string, error) {
	m.mu.Lock()
	m.savedBlobRawBase64 = base64Data
	m.savedBlobFilename = filename
	m.savedBlobPath = filepath.Join("C:\\Downloads", filename)
	m.mu.Unlock()
	return m.savedBlobPath, nil
}

type mockCoreSupervisor struct {
	mu                  sync.Mutex
	ready               bool
	running             bool
	mode                contracts.CoreMode
	httpPort            int
	gatewayMode         bool
	gatewayWireProtocol string
	restartCount        int
}

func (m *mockCoreSupervisor) Start(context.Context) error { return nil }
func (m *mockCoreSupervisor) Stop() error                 { return nil }
func (m *mockCoreSupervisor) Restart(context.Context) error {
	m.mu.Lock()
	m.restartCount++
	m.mu.Unlock()
	return nil
}
func (m *mockCoreSupervisor) IsRunning() bool          { return m.running }
func (m *mockCoreSupervisor) IsReady() bool            { return m.ready }
func (m *mockCoreSupervisor) Mode() contracts.CoreMode { return m.mode }
func (m *mockCoreSupervisor) Status() contracts.CoreStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return contracts.CoreStatus{
		Mode:                m.mode,
		Ready:               m.ready,
		GatewayMode:         m.gatewayMode,
		GatewayWireProtocol: m.gatewayWireProtocol,
	}
}
func (m *mockCoreSupervisor) HTTPSPort() int             { return 45257 }
func (m *mockCoreSupervisor) HTTPPort() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.httpPort
}
func (m *mockCoreSupervisor) BackendBaseURL() string     { return "https://127.0.0.1:45257" }
func (m *mockCoreSupervisor) RecentLogs(int) []contracts.LogEntry { return nil }

type mockLocalAIService struct {
	mu               sync.Mutex
	lastRuntime      string
	lastDownloadSpec string
	lastSettings     string
	lastStartModel   string
	lastStartOpts    string
	lastStartCtx     int
}

func (m *mockLocalAIService) GetStateJSON(context.Context) string {
	return `{"ok":true,"running":false,"models":[]}`
}
func (m *mockLocalAIService) SearchHuggingFace(_ context.Context, query, format string) string {
	b, _ := json.Marshal(map[string]any{"ok": true, "query": query, "format": format, "models": []any{}})
	return string(b)
}
func (m *mockLocalAIService) ListHuggingFaceRepoFiles(_ context.Context, repoID string) string {
	b, _ := json.Marshal(map[string]any{"ok": true, "repoId": repoID, "files": []any{}})
	return string(b)
}
func (m *mockLocalAIService) ScanLocalModels(context.Context) string {
	return `{"ok":true,"files":["C:\\models\\qwen.gguf"]}`
}
func (m *mockLocalAIService) ImportLocalModelPath(filePath string) string {
	b, _ := json.Marshal(map[string]any{
		"ok":             true,
		"linkedZeroCopy": true,
		"modelId":        "qwen-local",
		"model":          map[string]any{"id": "qwen-local", "path": filePath},
	})
	return string(b)
}
func (m *mockLocalAIService) DownloadModelAsync(_ context.Context, specJSON string) {
	m.mu.Lock()
	m.lastDownloadSpec = specJSON
	m.mu.Unlock()
}
func (m *mockLocalAIService) CancelDownload(string) bool   { return true }
func (m *mockLocalAIService) DeleteModelAsync(id string) string { return `{"ok":true,"deleting":true,"modelId":"` + id + `"}` }
func (m *mockLocalAIService) StartServerAsync(_ context.Context, modelID, runtimeMode string, ctxOverride int) string {
	m.mu.Lock()
	m.lastStartModel = modelID
	m.lastStartOpts = runtimeMode
	m.lastStartCtx = ctxOverride
	m.mu.Unlock()
	return `{"ok":true,"starting":true}`
}
func (m *mockLocalAIService) StopServerAsync() string { return `{"ok":true,"stopping":true}` }
func (m *mockLocalAIService) Stop() error             { return nil }
func (m *mockLocalAIService) SaveSettingsJSON(s string) string {
	m.mu.Lock()
	m.lastSettings = s
	m.mu.Unlock()
	return `{"ok":true}`
}
func (m *mockLocalAIService) InstallRuntimeAsync(_ context.Context, backend string) {
	m.mu.Lock()
	m.lastRuntime = backend
	m.mu.Unlock()
}
func (m *mockLocalAIService) IsServerRunning() bool { return false }
func (m *mockLocalAIService) ActivePort() int       { return 45272 }

func rawArgs(vals ...any) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(vals))
	for _, v := range vals {
		b, _ := json.Marshal(v)
		out = append(out, json.RawMessage(b))
	}
	return out
}

func setupTestDispatcher(t *testing.T) (*Dispatcher, *config.Paths, *config.PrefsStore, *config.SessionTokens, *EventHub, *mockWin32Host, *mockCoreSupervisor, *mockLocalAIService) {
	t.Helper()
	paths := setupBridgeTestPaths(t)
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	hub := NewEventHub(nil)
	host := &mockWin32Host{systemTheme: "dark", foreground: true}
	core := &mockCoreSupervisor{
		ready:               true,
		running:             true,
		mode:                contracts.CoreModeReal,
		gatewayMode:         true,
		gatewayWireProtocol: "genai",
	}
	localAI := &mockLocalAIService{}
	cat := catalogue.NewManager(paths, hub)

	d := NewDispatcher(Options{
		Paths:     paths,
		Prefs:     prefs,
		Tokens:    tokens,
		Events:    hub,
		Host:      host,
		Core:      core,
		LocalAI:   localAI,
		Catalogue: cat,
	})
	return d, paths, prefs, tokens, hub, host, core, localAI
}

// ---------------------------------------------------------------------------
// Authoritative 86-Method Registration & Unauthorized Contract Test
// ---------------------------------------------------------------------------

func TestAll86MethodsRegisteredAndUnauthorizedShapes(t *testing.T) {
	d, _, _, _, _, _, _, _ := setupTestDispatcher(t)

	expectedNoToken := map[string]string{
		"getTheme":                    "string",
		"getSystemTheme":              "string",
		"isDesktopMode":               "bool",
		"isVoiceRecognitionAvailable": "bool",
		"performTouchHaptic":          "void",
	}

	expectedTokenGated := map[string]struct {
		kind  string
		unauth any
	}{
		// UI / Files / Nav (6 token-gated)
		"onUiReady":           {"void", nil},
		"onUiError":           {"void", nil},
		"openDirectoryPicker": {"void", nil},
		"openAgentBrowser":    {"bool", false},
		"openLocalFile":       {"bool", false},
		"setDesktopMode":      {"void", nil},
		// Theme (3 token-gated)
		"setTheme":             {"bool", false},
		"setThemeByUser":       {"bool", false},
		"onVisualThemeChanged": {"void", nil},
		// AI / BYOK & Engine Ready (12 token-gated)
		"isHybridAiMode":       {"bool", false},
		"enterLocalByokMode":   {"bool", false},
		"getAiConfig":          {"json", UnauthorizedConfigJSON},
		"saveAiConfig":         {"bool", false},
		"getAiSlotMap":         {"json", UnauthorizedConfigJSON},
		"saveAiSlotMap":        {"bool", false},
		"fetchAiModels":        {"json", UnauthorizedJSON},
		"testAiProfile":        {"json", UnauthorizedJSON},
		"testAiProfileAsync":   {"void", nil},
		"getAiProfileHealth":   {"json", UnauthorizedJSON},
		"resetAiProfileHealth": {"bool", false},
		"getAiTelemetry":       {"json", UnauthorizedJSON},
		"resetAiTelemetry":     {"bool", false},
		"fetchAiProfileUsageAsync": {"void", nil},
		"checkEngineReady":     {"bool", false},
		// Local AI (16 token-gated)
		"getLocalLlmState":                  {"json", UnauthorizedJSON},
		"installLocalLlmRuntime":            {"void", nil},
		"installLiteRtRuntime":              {"void", nil},
		"searchHuggingFaceModels":           {"void", nil},
		"searchHuggingFaceModelsWithFormat": {"void", nil},
		"openLocalModelFilePicker":          {"bool", false},
		"scanExternalLocalModels":           {"void", nil},
		"importLocalModelPath":              {"json", UnauthorizedJSON},
		"listHuggingFaceRepoFiles":          {"void", nil},
		"downloadLocalLlmModel":             {"void", nil},
		"cancelLocalLlmDownload":            {"bool", false},
		"deleteLocalLlmModel":               {"json", UnauthorizedJSON},
		"startLocalLlmServer":               {"json", UnauthorizedJSON},
		"startLocalLlmServerWithOptions":    {"json", UnauthorizedJSON},
		"stopLocalLlmServer":                {"json", UnauthorizedJSON},
		"saveLocalLlmSettings":              {"json", UnauthorizedJSON},
		// Google Accounts (13 token-gated)
		"getGoogleAccounts":             {"json", UnauthorizedJSON},
		"beginAddGoogleAccount":         {"json", UnauthorizedJSON},
		"resumeOrAddGoogleAccount":      {"json", UnauthorizedSwitchJSON},
		"cancelAddGoogleAccount":        {"json", UnauthorizedJSON},
		"switchGoogleAccount":           {"json", UnauthorizedSwitchJSON},
		"removeGoogleAccount":           {"json", UnauthorizedJSON},
		"setGoogleAccountEnabled":       {"json", UnauthorizedJSON},
		"moveGoogleAccountPriority":     {"json", UnauthorizedJSON},
		"resetGoogleAccountCooldown":    {"json", UnauthorizedJSON},
		"saveGoogleAccountSettings":     {"json", UnauthorizedJSON},
		"reportGoogleQuotaExhausted":    {"json", UnauthorizedSwitchJSON},
		"syncGoogleAccountMetadata":     {"void", nil},
		"syncGoogleAccountQuotaDetails": {"void", nil},
		// Full-screen Account & CommandCode Multi-Account (5 token-gated)
		"openFullScreenAccount":     {"bool", false},
		"getCommandCodeAccounts":    {"json", UnauthorizedJSON},
		"beginCommandCodeLogin":     {"bool", false},
		"switchCommandCodeAccount":  {"bool", false},
		"removeCommandCodeAccount":  {"bool", false},
		"syncCommandCodeQuota":      {"bool", false},
		// Dual-Engine OpenCode Switcher (6 token-gated)
		"getEngineStatus":        {"json", UnauthorizedJSON},
		"switchEngine":           {"bool", false},
		"installOpenCodeBinary":  {"bool", false},
		"cancelOpenCodeInstall":  {"bool", false},
		"importOpenCodeBinary":   {"bool", false},
		"syncOpenCodeConfig":     {"bool", false},

		// OpenCode Multi-Account (6 token-gated)
		"getOpenCodeAccounts":       {"json", UnauthorizedJSON},
		"beginOpenCodeLogin":        {"bool", false},
		"addOpenCodeApiKey":         {"bool", false},
		"importOpenCodeAuthFile":    {"bool", false},
		"switchOpenCodeAccount":     {"bool", false},
		"removeOpenCodeAccount":     {"bool", false},
		// xAI / Grok Build Multi-Account (6 token-gated)
		"getXaiAccounts":       {"json", UnauthorizedJSON},
		"beginXaiOAuthLogin":   {"bool", false},
		"openXaiConsole":       {"bool", false},
		"addXaiApiKey":         {"bool", false},
		"switchXaiAccount":     {"bool", false},
		"removeXaiAccount":     {"bool", false},
		"saveXaiBillingConfig": {"bool", false},
		"syncXaiQuota":         {"bool", false},
		// ChatGPT Account (6 token-gated)
		"getChatGptAccounts":     {"json", UnauthorizedJSON},
		"beginChatGptOAuthLogin": {"bool", false},
		"addChatGptApiKey":       {"bool", false},
		"openChatGptConsole":     {"bool", false},
		"switchChatGptAccount":   {"bool", false},
		"removeChatGptAccount":   {"bool", false},
		// Claude Console Account (5 token-gated)
		"getClaudeAccounts":   {"json", UnauthorizedJSON},
		"addClaudeApiKey":     {"bool", false},
		"openClaudeConsole":   {"bool", false},
		"switchClaudeAccount": {"bool", false},
		"removeClaudeAccount": {"bool", false},
		// Voice (6 token-gated)
		"startVoiceRecognition":  {"bool", false},
		"stopVoiceRecognition":   {"void", nil},
		"cancelVoiceRecognition": {"void", nil},
		"transcribeAudio":        {"json", UnauthorizedJSON},
		"speakText":              {"void", nil},
		"stopSpeaking":           {"void", nil},
		// Catalogue & Local Plugins (6 token-gated)
		"listInstalledCatalogue":  {"json", UnauthorizedJSON},
		"installCatalogueItem":    {"json", UnauthorizedJSON},
		"uninstallCatalogueItem":  {"json", UnauthorizedJSON},
		"restartCoreForCatalogue": {"bool", false},
		"installLocalPlugin":      {"json", UnauthorizedJSON},
		"removeLocalPlugin":       {"json", UnauthorizedJSON},
		// Remote Desktop (9 token-gated)
		"getRemoteConfig":           {"json", UnauthorizedJSON},
		"saveRemoteDesktop":         {"json", UnauthorizedJSON},
		"deleteRemoteDesktop":       {"json", UnauthorizedJSON},
		"setRemotePreferences":      {"json", UnauthorizedJSON},
		"connectRemoteDesktop":      {"bool", false},
		"getRemoteWorkspaceState":   {"json", UnauthorizedJSON},
		"fetchRemoteInstancesAsync": {"void", nil},
		"switchToLocalWorkspace":    {"void", nil},
		"disconnectRemoteDesktop":   {"void", nil},
		// Haptics / Clipboard / Terminal / Notifications / Download (12 token-gated)
		"performHapticFeedback":                   {"void", nil},
		"showToast":                               {"void", nil},
		"copyToClipboard":                         {"bool", false},
		"readClipboard":                           {"string", ""},
		"setTerminalContextActive":                {"void", nil},
		"hasNotificationPermission":               {"bool", false},
		"requestNotificationPermission":           {"bool", false},
		"showAgentNotification":                   {"bool", false},
		"cancelAgentNotification":                 {"void", nil},
		"cancelAgentNotificationsForConversation": {"void", nil},
		"isAppInForeground":                       {"bool", false},
		"saveBlob":                                {"void", nil},
		"getClientStorageItems":                   {"json", UnauthorizedConfigJSON},
		"updateClientStorageItems":                {"bool", false},
		// Windows Desktop Chrome, Zoom, Fullscreen, UI Prefs, Notifications & Remote Host (15 token-gated)
		"desktopStartDrag":             {"void", nil},
		"desktopMinimize":              {"void", nil},
		"desktopToggleMaximize":        {"bool", false},
		"desktopClose":                 {"void", nil},
		"desktopToggleFullscreen":      {"bool", false},
		"desktopSetZoom":               {"json", UnauthorizedJSON},
		"desktopGetWindowState":        {"json", UnauthorizedJSON},
		"desktopOpenDevTools":          {"bool", false},
		"desktopRestartCore":           {"bool", false},
		"desktopSetPref":               {"bool", false},
		"desktopGetPrefs":              {"json", UnauthorizedJSON},
		"desktopGetRemoteHostState":    {"json", UnauthorizedJSON},
		"desktopSetRemoteHostEnabled":  {"json", UnauthorizedJSON},
		"desktopRotateRemoteHostToken": {"json", UnauthorizedJSON},
		"desktopShowNotification":      {"bool", false},
	}

	registered := d.RegisteredMethods()
	if len(registered) != 145 {
		t.Fatalf("expected exactly 145 registered methods (96 Android + 15 Desktop + 12 OpenCode + 9 xAI/CommandCode + 11 ChatGPT/Claude + 2 AI Telemetry), got %d", len(registered))
	}
	if len(expectedNoToken)+len(expectedTokenGated) != 145 {
		t.Fatalf("test table mismatch: %d", len(expectedNoToken)+len(expectedTokenGated))
	}

	// Verify all 5 no-token methods succeed without any token.
	for method, wantKind := range expectedNoToken {
		res := d.Dispatch(context.Background(), method, nil, "")
		if !res.OK || res.StatusCode != http.StatusOK || res.ReturnKind != wantKind {
			t.Fatalf("no-token method %s failed: %+v", method, res)
		}
	}

	// Verify all 81 token-gated methods reject missing AND wrong tokens with exact Android shapes.
	for method, spec := range expectedTokenGated {
		for _, tc := range []struct {
			name   string
			args   []json.RawMessage
			hdrTok string
		}{
			{"empty", nil, ""},
			{"wrong_arg", rawArgs("wrong-token"), "wrong-token"},
			{"wrong_arg_valid_hdr", rawArgs("wrong-token"), d.BridgeToken()},
			{"valid_arg_wrong_hdr", rawArgs(d.BridgeToken()), "wrong-token"},
		} {
			res := d.Dispatch(context.Background(), method, tc.args, tc.hdrTok)
			if res.OK || res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s (%s): expected 401 unauthorized, got %+v", method, tc.name, res)
			}
			if res.ReturnKind != spec.kind {
				t.Fatalf("%s (%s): ReturnKind = %q, want %q", method, tc.name, res.ReturnKind, spec.kind)
			}
			if res.Value != spec.unauth {
				t.Fatalf("%s (%s): unauthorized Value = %#v, want %#v", method, tc.name, res.Value, spec.unauth)
			}
		}
	}

	// Verify unknown method returns 404.
	unknown := d.Dispatch(context.Background(), "nonExistentMethod", nil, d.BridgeToken())
	if unknown.OK || unknown.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown method, got %+v", unknown)
	}
}

func TestKeepScreenOnAndTouchHapticsDirectives(t *testing.T) {
	d, _, prefs, tokens, _, host, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken

	// Toggle keep_screen_on ON via performHapticFeedback directive.
	res := d.Dispatch(context.Background(), "performHapticFeedback", rawArgs(tok, "__pref:keep_screen_on=1"), tok)
	if !res.OK {
		t.Fatalf("performHapticFeedback failed: %+v", res)
	}
	if !d.IsKeepScreenOn() || !prefs.Get().KeepScreenOn {
		t.Fatalf("expected KeepScreenOn persisted true")
	}
	if host.keepScreenOn == nil || !*host.keepScreenOn {
		t.Fatalf("expected Win32Host.SetKeepScreenOn(true) called")
	}

	// Toggle keep_screen_on OFF via false directive.
	res = d.Dispatch(context.Background(), "performHapticFeedback", rawArgs(tok, "__pref:keep_screen_on=false"), tok)
	if !res.OK || d.IsKeepScreenOn() || prefs.Get().KeepScreenOn {
		t.Fatalf("expected KeepScreenOn persisted false")
	}
	if host.keepScreenOn == nil || *host.keepScreenOn {
		t.Fatalf("expected Win32Host.SetKeepScreenOn(false) called")
	}

	// Toggle touch_haptics ON and OFF.
	d.Dispatch(context.Background(), "performHapticFeedback", rawArgs(tok, "__pref:touch_haptics=true"), tok)
	if !d.IsTouchHapticsEnabled() {
		t.Fatalf("expected touchHapticsEnabled=true")
	}
	d.Dispatch(context.Background(), "performHapticFeedback", rawArgs(tok, "__pref:touch_haptics=0"), tok)
	if d.IsTouchHapticsEnabled() {
		t.Fatalf("expected touchHapticsEnabled=false")
	}
}

func TestThemeMethodsAndSystemThemeEvent(t *testing.T) {
	d, _, prefs, tokens, hub, host, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken

	ch, unsub := hub.Subscribe()
	defer unsub()

	// Explicit setTheme -> light
	res := d.Dispatch(context.Background(), "setTheme", rawArgs(tok, "light"), tok)
	if !res.OK || res.Value != true {
		t.Fatalf("setTheme(light) failed: %+v", res)
	}
	if prefs.Get().Theme != "light" || d.GetResolvedTheme() != "light" {
		t.Fatalf("expected light theme, got prefs=%q resolved=%q", prefs.Get().Theme, d.GetResolvedTheme())
	}
	if host.titleBarDark == nil || *host.titleBarDark {
		t.Fatalf("expected SetTitleBarTheme(false)")
	}

	// Invalid theme rejected
	bad := d.Dispatch(context.Background(), "setThemeByUser", rawArgs(tok, "neon-pink"), tok)
	if !bad.OK || bad.Value != false {
		t.Fatalf("expected setThemeByUser(invalid) to return false, got %+v", bad)
	}

	// onVisualThemeChanged matching OS theme ("dark") reconciles back to "system"
	d.Dispatch(context.Background(), "onVisualThemeChanged", rawArgs(tok, "dark"), tok)
	if prefs.Get().Theme != "system" {
		t.Fatalf("expected reconciled theme 'system', got %q", prefs.Get().Theme)
	}
	if host.titleBarDark == nil || !*host.titleBarDark {
		t.Fatalf("expected SetTitleBarTheme(true)")
	}

	// System theme change notification updates titlebar & publishes event.
	host.mu.Lock()
	host.systemTheme = "light"
	host.mu.Unlock()
	d.NotifySystemThemeChanged()
	if host.titleBarDark == nil || *host.titleBarDark {
		t.Fatalf("expected SetTitleBarTheme(false) after OS theme switch to light")
	}
	select {
	case ev := <-ch:
		if ev.Callback != CallbackSystemThemeChanged {
			t.Fatalf("unexpected callback %q", ev.Callback)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for __agOnSystemThemeChanged")
	}
}

func TestBYOKRoundTripAndAsyncProfileTest(t *testing.T) {
	d, _, _, tokens, hub, _, core, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken

	// Mock OpenAI-compatible provider models endpoint.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o","object":"model"},{"id":"o3-mini","object":"model"}]}`))
	}))
	defer srv.Close()

	// Save BYOK config and round-trip via getAiConfig.
	savePayload := `{
		"schemaVersion": 2,
		"enabled": true,
		"activeProfileId": "openai-main",
		"profiles": [{
			"id": "openai-main",
			"name": "OpenAI Main",
			"providerId": "openai",
			"baseUrl": "` + srv.URL + `/v1",
			"apiKey": "sk-test-roundtrip",
			"wireProtocol": "openai",
			"enabled": true,
			"models": [{"modelId":"gpt-4o","displayName":"GPT-4o","enabled":true}]
		}]
	}`
	saveRes := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, savePayload), tok)
	if !saveRes.OK || saveRes.Value != true {
		t.Fatalf("saveAiConfig failed: %+v", saveRes)
	}
	d.WaitBackground()
	if core.restartCount != 0 {
		t.Fatalf("expected ZERO CoreSupervisor.Restart calls on compatible pure-BYOK saveAiConfig, got %d", core.restartCount)
	}

	getRes := d.Dispatch(context.Background(), "getAiConfig", rawArgs(tok), tok)
	if !getRes.OK {
		t.Fatalf("getAiConfig failed: %+v", getRes)
	}
	cfgStr, _ := getRes.Value.(string)
	if !strings.Contains(cfgStr, `"openai-main"`) || !strings.Contains(cfgStr, `"enabled":true`) {
		t.Fatalf("unexpected getAiConfig payload: %s", cfgStr)
	}

	// testAiProfileAsync emits __onAgAiProfileTestResult over EventHub.
	ch, unsub := hub.Subscribe()
	defer unsub()

	asyncRes := d.Dispatch(
		context.Background(),
		"testAiProfileAsync",
		rawArgs(tok, "req-42", "openai-main", "openai", srv.URL+"/v1", "sk-test-roundtrip", "openai"),
		tok,
	)
	if !asyncRes.OK || asyncRes.ReturnKind != "void" {
		t.Fatalf("testAiProfileAsync failed: %+v", asyncRes)
	}
	select {
	case ev := <-ch:
		if ev.Callback != CallbackAiProfileTestResult {
			t.Fatalf("unexpected callback: %q", ev.Callback)
		}
		if len(ev.Args) != 2 || ev.Args[0] != "req-42" {
			t.Fatalf("unexpected args: %#v", ev.Args)
		}
		rawObj, err := json.Marshal(ev.Args[1])
		if err != nil || !strings.Contains(string(rawObj), `"gpt-4o"`) {
			t.Fatalf("expected discovered gpt-4o in test result, got %s", string(rawObj))
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for __onAgAiProfileTestResult")
	}

	// Health snapshot & reset.
	hRes := d.Dispatch(context.Background(), "getAiProfileHealth", rawArgs(tok), tok)
	if !hRes.OK || !strings.Contains(hRes.Value.(string), `"ok":true`) {
		t.Fatalf("getAiProfileHealth unexpected: %+v", hRes)
	}
	rRes := d.Dispatch(context.Background(), "resetAiProfileHealth", rawArgs(tok, "openai-main"), tok)
	if !rRes.OK || rRes.Value != true {
		t.Fatalf("resetAiProfileHealth failed: %+v", rRes)
	}
}

func waitProfileUsageEvent(t *testing.T, ch <-chan contracts.BridgeEvent, reqID string) map[string]any {
	t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Callback != CallbackAiProfileUsageResult {
				continue
			}
			if len(ev.Args) != 2 || ev.Args[0] != reqID {
				t.Fatalf("unexpected usage event args: %#v", ev.Args)
			}
			raw, err := json.Marshal(ev.Args[1])
			if err != nil {
				t.Fatalf("marshal usage event: %v", err)
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatalf("unmarshal usage event %s: %v", raw, err)
			}
			return obj
		case <-deadline:
			t.Fatalf("timed out waiting for usage result %s", reqID)
			return nil
		}
	}
}

func TestFetchAIProfileUsageAsync(t *testing.T) {
	d, _, _, tokens, hub, _, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken
	ch, unsub := hub.Subscribe()
	defer unsub()

	unauth := d.Dispatch(context.Background(), "fetchAiProfileUsageAsync", rawArgs("not-the-token", "req-unauth", "missing"), "not-the-token")
	if unauth.OK || unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized fetchAiProfileUsageAsync: %+v", unauth)
	}

	missing := d.Dispatch(context.Background(), "fetchAiProfileUsageAsync", rawArgs(tok, "req-missing", "does-not-exist"), tok)
	if !missing.OK || missing.ReturnKind != "void" {
		t.Fatalf("missing-profile dispatch: %+v", missing)
	}
	missingObj := waitProfileUsageEvent(t, ch, "req-missing")
	if missingObj["ok"] != false || missingObj["supported"] != false {
		t.Fatalf("missing profile: %#v", missingObj)
	}

	savePayload := `{
		"schemaVersion": 2,
		"enabled": true,
		"activeProfileId": "openai-main",
		"profiles": [
			{"id":"openai-main","name":"OpenAI","providerId":"openai","baseUrl":"https://api.openai.com/v1","apiKey":"sk-test-usage","wireProtocol":"openai","enabled":true,"models":[{"modelId":"gpt-4o","enabled":true}]},
			{"id":"xai-main","name":"xAI","providerId":"xai","baseUrl":"https://api.x.ai/v1","apiKey":"xai-test-usage","wireProtocol":"openai","enabled":true,"models":[{"modelId":"grok-3","enabled":true}]},
			{"id":"ds-empty","name":"DeepSeek","providerId":"deepseek","baseUrl":"https://api.deepseek.com/v1","apiKey":"","wireProtocol":"openai","enabled":true,"models":[{"modelId":"deepseek-chat","enabled":true}]}
		]
	}`
	saveRes := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, savePayload), tok)
	if !saveRes.OK || saveRes.Value != true {
		t.Fatalf("saveAiConfig for usage test failed: %+v", saveRes)
	}
	d.WaitBackground()

	openaiRes := d.Dispatch(context.Background(), "fetchAiProfileUsageAsync", rawArgs(tok, "req-openai", "openai-main"), tok)
	if !openaiRes.OK {
		t.Fatalf("openai usage dispatch: %+v", openaiRes)
	}
	openaiObj := waitProfileUsageEvent(t, ch, "req-openai")
	if openaiObj["ok"] != false || openaiObj["supported"] != false || openaiObj["providerId"] != "openai" {
		t.Fatalf("unsupported openai: %#v", openaiObj)
	}

	xaiRes := d.Dispatch(context.Background(), "fetchAiProfileUsageAsync", rawArgs(tok, "req-xai", "xai-main"), tok)
	if !xaiRes.OK {
		t.Fatalf("xai usage dispatch: %+v", xaiRes)
	}
	xaiObj := waitProfileUsageEvent(t, ch, "req-xai")
	if xaiObj["ok"] != false || xaiObj["supported"] != true || xaiObj["needsBillingConfig"] != true {
		t.Fatalf("xai missing billing: %#v", xaiObj)
	}

	dsRes := d.Dispatch(context.Background(), "fetchAiProfileUsageAsync", rawArgs(tok, "req-ds", "ds-empty"), tok)
	if !dsRes.OK {
		t.Fatalf("deepseek usage dispatch: %+v", dsRes)
	}
	dsObj := waitProfileUsageEvent(t, ch, "req-ds")
	if dsObj["ok"] != false || dsObj["supported"] != true {
		t.Fatalf("deepseek missing key: %#v", dsObj)
	}
}

func TestLocalAIAsyncFilesClipboardNotificationsAndSaveBlob(t *testing.T) {
	d, paths, _, tokens, hub, host, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken

	ch, unsub := hub.Subscribe()
	defer unsub()

	// 1. Directory picker emits __onDirectoryPicked.
	host.pickedDir = `C:\Users\Dev\Project`
	d.Dispatch(context.Background(), "openDirectoryPicker", rawArgs(tok), tok)
	select {
	case ev := <-ch:
		if ev.Callback != CallbackDirectoryPicked || len(ev.Args) != 1 || ev.Args[0] != `C:\Users\Dev\Project` {
			t.Fatalf("unexpected directory pick event: %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for __onDirectoryPicked")
	}

	// 2. Local model file picker emits __onAgLocalLlmEvent(local_model_imported).
	host.pickedModelFile = `C:\models\qwen.gguf`
	pickRes := d.Dispatch(context.Background(), "openLocalModelFilePicker", rawArgs(tok), tok)
	if !pickRes.OK || pickRes.Value != true {
		t.Fatalf("openLocalModelFilePicker failed: %+v", pickRes)
	}
	select {
	case ev := <-ch:
		if ev.Callback != CallbackLocalLlmEvent {
			t.Fatalf("expected __onAgLocalLlmEvent, got %q", ev.Callback)
		}
		b, _ := json.Marshal(ev.Args[0])
		if !strings.Contains(string(b), `"local_model_imported"`) {
			t.Fatalf("unexpected import event: %s", string(b))
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for local_model_imported")
	}

	// 3. HuggingFace search emits __onAgLocalLlmSearchResult.
	d.Dispatch(context.Background(), "searchHuggingFaceModelsWithFormat", rawArgs(tok, "hf-1", "qwen", "gguf"), tok)
	select {
	case ev := <-ch:
		if ev.Callback != CallbackLocalLlmSearchResult || ev.Args[0] != "hf-1" {
			t.Fatalf("unexpected search event: %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for __onAgLocalLlmSearchResult")
	}

	// 4. openLocalFile normalizes file:///C:/... and blocks sensitive secret files.
	sampleFile := filepath.Join(paths.WorkspaceDir, "hello world.txt")
	if err := os.WriteFile(sampleFile, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileURI := "file:///" + strings.TrimPrefix(strings.ReplaceAll(filepath.ToSlash(sampleFile), " ", "%20"), "/")
	openRes := d.Dispatch(context.Background(), "openLocalFile", rawArgs(tok, fileURI), tok)
	if !openRes.OK || openRes.Value != true {
		t.Fatalf("openLocalFile(%s) failed: %+v", fileURI, openRes)
	}
	// Block internal secret file.
	if err := os.WriteFile(paths.BYOKConfigFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	secRes := d.Dispatch(context.Background(), "openLocalFile", rawArgs(tok, paths.BYOKConfigFile), tok)
	if !secRes.OK || secRes.Value != false {
		t.Fatalf("expected openLocalFile to block BYOKConfigFile, got %+v", secRes)
	}

	// 5. Clipboard copy & 256,000 char read clamp.
	longText := strings.Repeat("a", MaxClipboardChars+500)
	if cpTooBig := d.Dispatch(context.Background(), "copyToClipboard", rawArgs(tok, longText), tok); cpTooBig.Value != false {
		t.Fatalf("expected copyToClipboard > 256000 chars to return false")
	}
	if cpOK := d.Dispatch(context.Background(), "copyToClipboard", rawArgs(tok, "hello clip"), tok); cpOK.Value != true {
		t.Fatalf("copyToClipboard failed")
	}
	host.mu.Lock()
	host.clipboard = longText
	host.mu.Unlock()
	rd := d.Dispatch(context.Background(), "readClipboard", rawArgs(tok), tok)
	if len([]rune(rd.Value.(string))) != MaxClipboardChars {
		t.Fatalf("expected readClipboard clamped to %d chars, got %d", MaxClipboardChars, len([]rune(rd.Value.(string))))
	}

	// 6. Notifications & cancel by conversation cascadeId.
	showRes := d.Dispatch(context.Background(), "showAgentNotification", rawArgs(tok, "tag-1", "Done", "Ready", false, "conv-99"), tok)
	if !showRes.OK || showRes.Value != true {
		t.Fatalf("showAgentNotification failed: %+v", showRes)
	}
	d.Dispatch(context.Background(), "cancelAgentNotificationsForConversation", rawArgs(tok, "conv-99"), tok)
	if len(host.cancelledNotifs) != 1 || host.cancelledNotifs[0] != "tag-1" {
		t.Fatalf("expected tag-1 cancelled for conv-99, got %#v", host.cancelledNotifs)
	}

	// 7. saveBlob fallback writes decoded bytes safely under WorkspaceDir/Downloads.
	dataURL := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("hello blob"))
	d.Dispatch(context.Background(), "saveBlob", rawArgs(tok, dataURL, "../evil/export.txt", "text/plain"), tok)
	d.WaitBackground()
	savedBytes, err := os.ReadFile(filepath.Join(paths.WorkspaceDir, "Downloads", "export.txt"))
	if err != nil || string(savedBytes) != "hello blob" {
		t.Fatalf("saveBlob fallback mismatch: %q (%v)", string(savedBytes), err)
	}

	// 8. Remote Desktop config CRUD & local workspace state.
	saveRem := d.Dispatch(context.Background(), "saveRemoteDesktop", rawArgs(tok, `{"url":"https://antigravity.google/remote/r/12345678-abcd-efgh","name":"Workstation"}`), tok)
	if !saveRem.OK || !strings.Contains(saveRem.Value.(string), `"Workstation"`) {
		t.Fatalf("saveRemoteDesktop failed: %+v", saveRem)
	}
	wsState := d.Dispatch(context.Background(), "getRemoteWorkspaceState", rawArgs(tok), tok)
	if !wsState.OK || !strings.Contains(wsState.Value.(string), `"activeWorkspace":"local"`) {
		t.Fatalf("getRemoteWorkspaceState failed: %+v", wsState)
	}

	// 9. Engine config & endpoints JSON contain real Windows paths & workbench origin.
	engJSON := d.GetEngineConfigJSON("http://127.0.0.1:45259", 45259)
	if !strings.Contains(engJSON, `"engineBaseUrl":"http://127.0.0.1:45259"`) || strings.Contains(engJSON, "/storage/emulated/0") {
		t.Fatalf("unexpected GetEngineConfigJSON: %s", engJSON)
	}
	epJSON := d.GetEndpointsJSON("http://127.0.0.1:45259", 45259)
	if !strings.Contains(epJSON, `"core":"http://127.0.0.1:45259"`) {
		t.Fatalf("unexpected GetEndpointsJSON: %s", epJSON)
	}
}

func TestSaveBlobDelegatesToHostWhenSupported(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	tokens, _ := config.GenerateSessionTokens()
	baseHost := &mockWin32Host{systemTheme: "dark"}
	host := &mockWin32HostWithSaveBlob{mockWin32Host: baseHost}
	d := NewDispatcher(Options{
		Paths:  paths,
		Tokens: tokens,
		Host:   host,
	})
	tok := tokens.BridgeToken
	d.Dispatch(context.Background(), "saveBlob", rawArgs(tok, "aGVsbG8=", "notes.txt", "text/plain"), tok)
	d.WaitBackground()
	if host.savedBlobFilename != "notes.txt" || host.savedBlobRawBase64 != "aGVsbG8=" {
		t.Fatalf("expected Win32Host SaveBlob hook called, got file=%q data=%q", host.savedBlobFilename, host.savedBlobRawBase64)
	}
}

type mockGatewayService struct {
	mu           sync.Mutex
	cfg          map[string]any
	cfgJSON      string
	reloaded     int
	resetProfile string
}

func (g *mockGatewayService) Start(context.Context) error { return nil }
func (g *mockGatewayService) Stop(context.Context) error  { return nil }
func (g *mockGatewayService) IsReady() bool               { return true }
func (g *mockGatewayService) Port() int                   { return 45260 }
func (g *mockGatewayService) GatewayToken() string        { return "gw-tok" }
func (g *mockGatewayService) GetAIConfig() map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}
func (g *mockGatewayService) GetAIConfigJSON() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfgJSON
}
func (g *mockGatewayService) SaveAIConfigJSON(rawJSON string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfgJSON = rawJSON
	var m map[string]any
	_ = json.Unmarshal([]byte(rawJSON), &m)
	g.cfg = m
	g.reloaded++ // mirrors real gateway.Server.SaveAIConfigJSON hot-reload
	return true, nil
}
func (g *mockGatewayService) ReloadConfig() error {
	g.mu.Lock()
	g.reloaded++
	g.mu.Unlock()
	return nil
}
func (g *mockGatewayService) GetAIProfileHealthJSON() string { return `{"ok":true,"profiles":{}}` }
func (g *mockGatewayService) ResetAIProfileHealth(pid string) {
	g.mu.Lock()
	g.resetProfile = pid
	g.mu.Unlock()
}
func (g *mockGatewayService) GetAITelemetryJSON(string) string { return `{"ok":true,"range":"day"}` }
func (g *mockGatewayService) ResetAITelemetry()                {}
func (g *mockGatewayService) FetchAIModelsJSON(context.Context, string, string, string, string) string {
	return `{"ok":true,"models":[]}`
}
func (g *mockGatewayService) TestAIProfileJSON(context.Context, string, string, string, string, string) string {
	return `{"ok":true,"models":[{"modelId":"mock-1"}]}`
}
func (g *mockGatewayService) SyncLocalAIProfile(string, []contracts.LocalModelSummary) error {
	return nil
}
func (g *mockGatewayService) RecentLogs(int) []contracts.LogEntry          { return nil }
func (g *mockGatewayService) RecentCommands(int) []contracts.CommandRecord { return nil }
func (g *mockGatewayService) GetCommandByID(string) (*contracts.CommandRecord, bool) {
	return nil, false
}
func (g *mockGatewayService) ExecCommand(context.Context, contracts.ExecRequest) contracts.CommandRecord {
	return contracts.CommandRecord{OK: true}
}

func TestGatewayCatalogueRemoteAndVoiceDelegation(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	prefs, _ := config.LoadPrefsStore(paths.PrefsFile)
	tokens, _ := config.GenerateSessionTokens()
	hub := NewEventHub(nil)
	gw := &mockGatewayService{cfg: map[string]any{"enabled": false}, cfgJSON: `{"enabled":false}`}
	core := &mockCoreSupervisor{
		ready:               true,
		running:             true,
		mode:                contracts.CoreModeReal,
		gatewayMode:         true,
		gatewayWireProtocol: "genai",
	}
	cat := catalogue.NewManager(paths, hub)

	d := NewDispatcher(Options{
		Paths:     paths,
		Prefs:     prefs,
		Tokens:    tokens,
		Events:    hub,
		Core:      core,
		Gateway:   gw,
		Catalogue: cat,
	})
	tok := tokens.BridgeToken
	ch, unsub := hub.Subscribe()
	defer unsub()

	// Gateway save in pure-BYOK mode triggers ReloadConfig with ZERO Core Restart.
	res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, `{"enabled":true}`), tok)
	if !res.OK || res.Value != true {
		t.Fatalf("saveAiConfig via gateway failed: %+v", res)
	}
	d.WaitBackground()
	if gw.reloaded != 1 || core.restartCount != 0 {
		t.Fatalf("expected gateway reload=1 and core restart=0, got reload=%d restart=%d", gw.reloaded, core.restartCount)
	}

	// Catalogue + Local Plugin + restartCoreForCatalogue.
	ins := d.Dispatch(context.Background(), "installLocalPlugin", rawArgs(tok, "demo-plug", "Demo", "Desc"), tok)
	if !ins.OK || !strings.Contains(ins.Value.(string), `"ok":true`) {
		t.Fatalf("installLocalPlugin failed: %+v", ins)
	}
	list := d.Dispatch(context.Background(), "listInstalledCatalogue", rawArgs(tok), tok)
	if !list.OK || !strings.Contains(list.Value.(string), `"demo-plug"`) {
		t.Fatalf("listInstalledCatalogue missing demo-plug: %+v", list)
	}
	rc := d.Dispatch(context.Background(), "restartCoreForCatalogue", rawArgs(tok), tok)
	d.WaitBackground()
	if !rc.OK || rc.Value != true || core.restartCount != 1 {
		t.Fatalf("restartCoreForCatalogue unexpected: %+v restarts=%d", rc, core.restartCount)
	}
	rm := d.Dispatch(context.Background(), "removeLocalPlugin", rawArgs(tok, "demo-plug"), tok)
	if !rm.OK || !strings.Contains(rm.Value.(string), `"ok":true`) {
		t.Fatalf("removeLocalPlugin failed: %+v", rm)
	}

	// Remote Desktop prefs, delete, async instances & workspace events.
	prefRes := d.Dispatch(context.Background(), "setRemotePreferences", rawArgs(tok, `{"byokMode":"lan","byokAutoSync":false,"lanHostOverride":"192.168.1.10"}`), tok)
	if !prefRes.OK || !strings.Contains(prefRes.Value.(string), `"byokMode":"lan"`) {
		t.Fatalf("setRemotePreferences failed: %+v", prefRes)
	}
	d.Dispatch(context.Background(), "fetchRemoteInstancesAsync", rawArgs(tok, "rc-1"), tok)
	select {
	case ev := <-ch:
		if ev.Callback != CallbackRemoteInstancesResult || ev.Args[0] != "rc-1" {
			t.Fatalf("unexpected remote instances event: %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for __onAgRemoteInstancesResult")
	}

	// Voice honest capability reporting.
	if avail := d.Dispatch(context.Background(), "isVoiceRecognitionAvailable", nil, ""); avail.Value != false {
		t.Fatalf("expected isVoiceRecognitionAvailable=false, got %+v", avail)
	}
	if start := d.Dispatch(context.Background(), "startVoiceRecognition", rawArgs(tok, "sess-1", false, "en-US"), tok); start.Value != false {
		t.Fatalf("expected startVoiceRecognition=false, got %+v", start)
	}
	select {
	case ev := <-ch:
		if ev.Callback != CallbackVoiceEvent {
			t.Fatalf("expected __onAgVoiceEvent, got %q", ev.Callback)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for __onAgVoiceEvent")
	}
	tr := d.Dispatch(context.Background(), "transcribeAudio", rawArgs(tok, "AAAA", "audio/webm"), tok)
	if !tr.OK || !strings.Contains(tr.Value.(string), `"ok":false`) {
		t.Fatalf("expected graceful error JSON from transcribeAudio, got %+v", tr)
	}
}

type mockWindowController struct {
	mu             sync.Mutex
	dragCount      int
	minimizeCount  int
	closeCount     int
	devToolsCount  int
	maximized      bool
	fullscreen     bool
	zoomFactor     float64
	nativeTitlebar bool
	minimizeToTray bool
}

func (w *mockWindowController) StartWindowDrag() {
	w.mu.Lock()
	w.dragCount++
	w.mu.Unlock()
}
func (w *mockWindowController) MinimizeWindow() {
	w.mu.Lock()
	w.minimizeCount++
	w.mu.Unlock()
}
func (w *mockWindowController) ToggleMaximizeWindow() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.maximized = !w.maximized
	return w.maximized
}
func (w *mockWindowController) CloseWindow() {
	w.mu.Lock()
	w.closeCount++
	w.mu.Unlock()
}
func (w *mockWindowController) IsMaximized() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.maximized
}
func (w *mockWindowController) ToggleFullscreen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fullscreen = !w.fullscreen
	return w.fullscreen
}
func (w *mockWindowController) IsFullscreen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fullscreen
}
func (w *mockWindowController) GetZoomFactor() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.zoomFactor <= 0 {
		return 1.0
	}
	return w.zoomFactor
}
func (w *mockWindowController) SetZoomFactor(factor float64) float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.zoomFactor = config.ClampZoomFactor(factor)
	return w.zoomFactor
}
func (w *mockWindowController) OpenDevTools() error {
	w.mu.Lock()
	w.devToolsCount++
	w.mu.Unlock()
	return nil
}
func (w *mockWindowController) SetMinimizeToTray(enabled bool) {
	w.mu.Lock()
	w.minimizeToTray = enabled
	w.mu.Unlock()
}
func (w *mockWindowController) GetWindowState() contracts.WindowState {
	w.mu.Lock()
	defer w.mu.Unlock()
	z := w.zoomFactor
	if z <= 0 {
		z = 1.0
	}
	return contracts.WindowState{
		Maximized:      w.maximized,
		Fullscreen:     w.fullscreen,
		ZoomFactor:     z,
		NativeTitlebar: w.nativeTitlebar,
		MinimizeToTray: w.minimizeToTray,
	}
}

type mockHostWithWindowController struct {
	*mockWin32Host
	*mockWindowController
}

func TestDesktopChromeZoomPrefsAndWindowFallback(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	baseHost := &mockWin32Host{systemTheme: "dark", foreground: true}
	winCtrl := &mockWindowController{zoomFactor: 1.0, nativeTitlebar: false}
	combinedHost := &mockHostWithWindowController{
		mockWin32Host:        baseHost,
		mockWindowController: winCtrl,
	}
	core := &mockCoreSupervisor{
		ready:               true,
		running:             true,
		mode:                contracts.CoreModeReal,
		gatewayMode:         true,
		gatewayWireProtocol: "genai",
	}

	// Leave Options.Window nil to verify automatic Host.(contracts.WindowController) fallback.
	d := NewDispatcher(Options{
		Paths:  paths,
		Prefs:  prefs,
		Tokens: tokens,
		Host:   combinedHost,
		Core:   core,
	})
	tok := tokens.BridgeToken

	// 1. Window actions: drag, minimize, toggle maximize, toggle fullscreen, devTools, close, restart core.
	if res := d.Dispatch(context.Background(), "desktopStartDrag", rawArgs(tok), tok); !res.OK {
		t.Fatalf("desktopStartDrag failed: %+v", res)
	}
	if res := d.Dispatch(context.Background(), "desktopMinimize", rawArgs(tok), tok); !res.OK {
		t.Fatalf("desktopMinimize failed: %+v", res)
	}
	if res := d.Dispatch(context.Background(), "desktopToggleMaximize", rawArgs(tok), tok); !res.OK || res.Value != true {
		t.Fatalf("desktopToggleMaximize failed: %+v", res)
	}
	if res := d.Dispatch(context.Background(), "desktopToggleFullscreen", rawArgs(tok), tok); !res.OK || res.Value != true {
		t.Fatalf("desktopToggleFullscreen failed: %+v", res)
	}
	if res := d.Dispatch(context.Background(), "desktopOpenDevTools", rawArgs(tok), tok); !res.OK || res.Value != true {
		t.Fatalf("desktopOpenDevTools failed: %+v", res)
	}
	if res := d.Dispatch(context.Background(), "desktopClose", rawArgs(tok), tok); !res.OK {
		t.Fatalf("desktopClose failed: %+v", res)
	}
	if res := d.Dispatch(context.Background(), "desktopRestartCore", rawArgs(tok), tok); !res.OK || res.Value != true {
		t.Fatalf("desktopRestartCore failed: %+v", res)
	}
	d.WaitBackground()

	if winCtrl.dragCount != 1 || winCtrl.minimizeCount != 1 || winCtrl.devToolsCount != 1 || winCtrl.closeCount != 1 || core.restartCount != 1 {
		t.Fatalf("unexpected controller call counts: drag=%d min=%d dev=%d close=%d restart=%d",
			winCtrl.dragCount, winCtrl.minimizeCount, winCtrl.devToolsCount, winCtrl.closeCount, core.restartCount)
	}

	// 2. desktopSetZoom clamps and persists to PrefsStore + calls Window.SetZoomFactor.
	zoomRes := d.Dispatch(context.Background(), "desktopSetZoom", rawArgs(tok, 1.5), tok)
	if !zoomRes.OK {
		t.Fatalf("desktopSetZoom failed: %+v", zoomRes)
	}
	var zoomParsed struct {
		OK         bool    `json:"ok"`
		ZoomFactor float64 `json:"zoomFactor"`
	}
	if err := json.Unmarshal([]byte(zoomRes.Value.(string)), &zoomParsed); err != nil || !zoomParsed.OK || zoomParsed.ZoomFactor != 1.5 {
		t.Fatalf("unexpected desktopSetZoom JSON: %v", zoomRes.Value)
	}
	if prefs.Get().ZoomFactor != 1.5 || winCtrl.GetZoomFactor() != 1.5 {
		t.Fatalf("expected persisted & applied zoomFactor=1.5, got prefs=%v win=%v", prefs.Get().ZoomFactor, winCtrl.GetZoomFactor())
	}
	// Out-of-range zoom clamps to MaxZoomFactor (2.0).
	clampRes := d.Dispatch(context.Background(), "desktopSetZoom", rawArgs(tok, 9.5), tok)
	if !strings.Contains(clampRes.Value.(string), `"zoomFactor":2`) {
		t.Fatalf("expected zoom clamped to 2.0, got %v", clampRes.Value)
	}

	// 3. desktopSetPref persists sidebarWidth, rightPanelWidth, minimizeToTray, zoomFactor, keepScreenOn, theme.
	prefUpdates := []struct {
		key string
		val any
	}{
		{"sidebarWidth", 320},
		{"rightPanelWidth", 450},
		{"minimizeToTray", true},
		{"zoomFactor", 1.25},
		{"keepScreenOn", true},
		{"theme", "light"},
	}
	for _, u := range prefUpdates {
		res := d.Dispatch(context.Background(), "desktopSetPref", rawArgs(tok, u.key, u.val), tok)
		if !res.OK || res.Value != true {
			t.Fatalf("desktopSetPref(%s=%v) failed: %+v", u.key, u.val, res)
		}
	}
	// Unknown pref key and bad value types return false.
	if badKey := d.Dispatch(context.Background(), "desktopSetPref", rawArgs(tok, "unknownKey", 1), tok); !badKey.OK || badKey.Value != false {
		t.Fatalf("expected unknown pref key to return false, got %+v", badKey)
	}
	if badVal := d.Dispatch(context.Background(), "desktopSetPref", rawArgs(tok, "sidebarWidth", "not-a-num"), tok); !badVal.OK || badVal.Value != false {
		t.Fatalf("expected invalid sidebarWidth to return false, got %+v", badVal)
	}

	// Verify PrefsStore disk persistence by reloading from disk.
	reloadedPrefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("reload PrefsStore: %v", err)
	}
	gotP := reloadedPrefs.Get()
	if gotP.SidebarWidth != 320 || gotP.RightPanelWidth != 450 || !gotP.MinimizeToTray ||
		gotP.ZoomFactor != 1.25 || !gotP.KeepScreenOn || gotP.Theme != "light" {
		t.Fatalf("persisted prefs mismatch: %+v", gotP)
	}
	if baseHost.keepScreenOn == nil || !*baseHost.keepScreenOn {
		t.Fatalf("expected SetKeepScreenOn(true) called via desktopSetPref")
	}
	if baseHost.titleBarDark == nil || *baseHost.titleBarDark {
		t.Fatalf("expected SetTitleBarTheme(false) called via desktopSetPref(theme=light)")
	}
	if !winCtrl.minimizeToTray {
		t.Fatalf("expected SetMinimizeToTray(true) forwarded to WindowController")
	}

	// 4. desktopGetWindowState & desktopGetPrefs reflect live + persisted values.
	wsRes := d.Dispatch(context.Background(), "desktopGetWindowState", rawArgs(tok), tok)
	var wsParsed map[string]any
	if err := json.Unmarshal([]byte(wsRes.Value.(string)), &wsParsed); err != nil {
		t.Fatalf("unmarshal desktopGetWindowState: %v", err)
	}
	if wsParsed["ok"] != true || wsParsed["maximized"] != true || wsParsed["fullscreen"] != true ||
		wsParsed["zoomFactor"] != 1.25 || wsParsed["minimizeToTray"] != true ||
		wsParsed["sidebarWidth"] != float64(320) || wsParsed["rightPanelWidth"] != float64(450) {
		t.Fatalf("unexpected desktopGetWindowState: %#v", wsParsed)
	}

	gpRes := d.Dispatch(context.Background(), "desktopGetPrefs", rawArgs(tok), tok)
	var gpParsed map[string]any
	if err := json.Unmarshal([]byte(gpRes.Value.(string)), &gpParsed); err != nil {
		t.Fatalf("unmarshal desktopGetPrefs: %v", err)
	}
	if gpParsed["ok"] != true || gpParsed["sidebarWidth"] != float64(320) ||
		gpParsed["rightPanelWidth"] != float64(450) || gpParsed["minimizeToTray"] != true ||
		gpParsed["zoomFactor"] != 1.25 || gpParsed["theme"] != "light" ||
		gpParsed["keepScreenOn"] != true || gpParsed["workspaceRoot"] != paths.WorkspaceDir {
		t.Fatalf("unexpected desktopGetPrefs: %#v", gpParsed)
	}

	// 5. Verify graceful nil WindowController behavior (no panics).
	dNoWin := NewDispatcher(Options{
		Paths:  paths,
		Prefs:  prefs,
		Tokens: tokens,
	})
	if res := dNoWin.Dispatch(context.Background(), "desktopToggleMaximize", rawArgs(tok), tok); !res.OK || res.Value != false {
		t.Fatalf("nil WindowController desktopToggleMaximize: %+v", res)
	}
	if res := dNoWin.Dispatch(context.Background(), "desktopOpenDevTools", rawArgs(tok), tok); !res.OK || res.Value != false {
		t.Fatalf("nil WindowController desktopOpenDevTools: %+v", res)
	}
	if res := dNoWin.Dispatch(context.Background(), "desktopStartDrag", rawArgs(tok), tok); !res.OK {
		t.Fatalf("nil WindowController desktopStartDrag: %+v", res)
	}
	if res := dNoWin.Dispatch(context.Background(), "desktopGetWindowState", rawArgs(tok), tok); !res.OK || !strings.Contains(res.Value.(string), `"ok":true`) {
		t.Fatalf("nil WindowController desktopGetWindowState: %+v", res)
	}
}

type mockRemoteHostService struct {
	mu          sync.Mutex
	state       contracts.RemoteHostState
	rotateCount int
}

func (r *mockRemoteHostService) Start(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.Enabled = true
	r.state.Port = 45263
	r.state.LANIPs = []string{"192.168.1.42"}
	r.state.Token = "tok-initial-123"
	r.state.PrimaryURL = "http://192.168.1.42:45263/?remote_token=tok-initial-123"
	return nil
}

func (r *mockRemoteHostService) Stop(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.Enabled = false
	r.state.PrimaryURL = ""
	r.state.Token = ""
	return nil
}

func (r *mockRemoteHostService) RotateToken() (contracts.RemoteHostState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rotateCount++
	r.state.Token = "tok-rotated-456"
	r.state.PrimaryURL = "http://192.168.1.42:45263/?remote_token=tok-rotated-456"
	return r.state, nil
}

func (r *mockRemoteHostService) State() contracts.RemoteHostState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

func (r *mockRemoteHostService) StatusJSON() string {
	b, _ := json.Marshal(r.State())
	return string(b)
}

func (r *mockRemoteHostService) SetWorkbenchBaseURL(string) {}

func TestRemoteHostBridgeThemeConfigSyncAndGoogleLoginReload(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	// Seed existing <GeminiDir>/config/config.json to verify theme sync preserves other settings.
	coreCfgFile := filepath.Join(paths.GeminiConfigDir, "config.json")
	if err := os.WriteFile(coreCfgFile, []byte(`{"userSettings":{"enableTerminalSandbox":false,"fontSize":13,"themeMode":"THEME_MODE_INHERIT"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	host := &mockWin32Host{systemTheme: "dark", foreground: true}
	core := &mockCoreSupervisor{
		ready:               true,
		running:             true,
		mode:                contracts.CoreModeReal,
		gatewayMode:         true,
		gatewayWireProtocol: "genai",
	}
	remoteHost := &mockRemoteHostService{}

	d := NewDispatcher(Options{
		Paths:      paths,
		Prefs:      prefs,
		Tokens:     tokens,
		Host:       host,
		Core:       core,
		RemoteHost: remoteHost,
	})
	tok := tokens.BridgeToken

	// 1. Theme persistence syncs to <GeminiDir>/config/config.json without clobbering existing fields.
	for _, tc := range []struct {
		mode     string
		wantEnum string
	}{
		{"dark", "THEME_MODE_DARK"},
		{"light", "THEME_MODE_LIGHT"},
		{"system", "THEME_MODE_INHERIT"},
	} {
		res := d.Dispatch(context.Background(), "setThemeByUser", rawArgs(tok, tc.mode), tok)
		if !res.OK || res.Value != true {
			t.Fatalf("setThemeByUser(%s) failed: %+v", tc.mode, res)
		}
		raw, err := os.ReadFile(coreCfgFile)
		if err != nil {
			t.Fatalf("read config.json: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("unmarshal config.json: %v", err)
		}
		us := parsed["userSettings"].(map[string]any)
		if us["themeMode"] != tc.wantEnum {
			t.Fatalf("theme %s -> config.json themeMode=%v, want %s", tc.mode, us["themeMode"], tc.wantEnum)
		}
		if us["enableTerminalSandbox"] != false || us["fontSize"] != float64(13) {
			t.Fatalf("config.json existing userSettings clobbered: %#v", us)
		}
	}

	// 2. Remote Host bridge methods (get / enable / rotate / disable / nil fallback).
	st0 := d.Dispatch(context.Background(), "desktopGetRemoteHostState", rawArgs(tok), tok)
	if !st0.OK || !strings.Contains(st0.Value.(string), `"enabled":false`) {
		t.Fatalf("desktopGetRemoteHostState initial failed: %+v", st0)
	}
	en := d.Dispatch(context.Background(), "desktopSetRemoteHostEnabled", rawArgs(tok, true), tok)
	if !en.OK || !strings.Contains(en.Value.(string), `"enabled":true`) || !strings.Contains(en.Value.(string), `"tok-initial-123"`) {
		t.Fatalf("desktopSetRemoteHostEnabled(true) failed: %+v", en)
	}
	rot := d.Dispatch(context.Background(), "desktopRotateRemoteHostToken", rawArgs(tok), tok)
	if !rot.OK || !strings.Contains(rot.Value.(string), `"tok-rotated-456"`) || remoteHost.rotateCount != 1 {
		t.Fatalf("desktopRotateRemoteHostToken failed: %+v", rot)
	}
	dis := d.Dispatch(context.Background(), "desktopSetRemoteHostEnabled", rawArgs(tok, false), tok)
	if !dis.OK || !strings.Contains(dis.Value.(string), `"enabled":false`) {
		t.Fatalf("desktopSetRemoteHostEnabled(false) failed: %+v", dis)
	}
	badEn := d.Dispatch(context.Background(), "desktopSetRemoteHostEnabled", rawArgs(tok, "not-a-bool"), tok)
	if !badEn.OK || !strings.Contains(badEn.Value.(string), `"ok":false`) {
		t.Fatalf("expected error JSON on invalid enabled arg: %+v", badEn)
	}

	// 3. Google Account Login triggers pendingAddAccount persistence, Core.Restart, and WebView reload.
	addRes := d.Dispatch(context.Background(), "beginAddGoogleAccount", rawArgs(tok), tok)
	if !addRes.OK || !strings.Contains(addRes.Value.(string), `"pendingAddAccount":true`) {
		t.Fatalf("beginAddGoogleAccount failed: %+v", addRes)
	}
	d.WaitBackground()
	if core.restartCount != 1 {
		t.Fatalf("expected Core.Restart called once, got %d", core.restartCount)
	}
	host.mu.Lock()
	evalCopy := append([]string(nil), host.evalScripts...)
	host.mu.Unlock()
	if len(evalCopy) == 0 || evalCopy[len(evalCopy)-1] != "window.location.reload();" {
		t.Fatalf("expected WebView reload via EvalJS after Google login restart, got %#v", evalCopy)
	}
}

func TestAISlotMapAndHybridSetCloudCodeURL(t *testing.T) {
	d, paths, _, tokens, _, host, core, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken

	// 1. getAiSlotMap starts empty, saveAiSlotMap validates/persists & preserves AI config.
	initSlots := d.Dispatch(context.Background(), "getAiSlotMap", rawArgs(tok), tok)
	if !initSlots.OK || initSlots.Value != "{}" {
		t.Fatalf("initial getAiSlotMap = %+v, want {}", initSlots)
	}

	// Reject malformed / out-of-range slot payloads.
	if bad := d.Dispatch(context.Background(), "saveAiSlotMap", rawArgs(tok, `{"bad":999}`), tok); !bad.OK || bad.Value != false {
		t.Fatalf("expected out-of-range slot map to return false, got %+v", bad)
	}
	if bad := d.Dispatch(context.Background(), "saveAiSlotMap", rawArgs(tok, `not-json`), tok); !bad.OK || bad.Value != false {
		t.Fatalf("expected malformed slot map to return false, got %+v", bad)
	}

	// Persist valid BYOK slot map (including Hybrid placeholder slots in [1500, 1650)).
	slotJSON := `{"agy-byok::prof_1::gpt-4o":1500,"agy-byok::prof_1::claude-sonnet-4":1501,"__proto__":1502,"out_of_range":1650}`
	if sv := d.Dispatch(context.Background(), "saveAiSlotMap", rawArgs(tok, slotJSON), tok); !sv.OK || sv.Value != true {
		t.Fatalf("saveAiSlotMap valid failed: %+v", sv)
	}
	gotSlots := d.Dispatch(context.Background(), "getAiSlotMap", rawArgs(tok), tok)
	if !gotSlots.OK {
		t.Fatalf("getAiSlotMap failed: %+v", gotSlots)
	}
	var parsedSlots map[string]int
	if err := json.Unmarshal([]byte(gotSlots.Value.(string)), &parsedSlots); err != nil {
		t.Fatalf("unmarshal getAiSlotMap: %v", err)
	}
	if len(parsedSlots) != 2 || parsedSlots["agy-byok::prof_1::gpt-4o"] != 1500 || parsedSlots["agy-byok::prof_1::claude-sonnet-4"] != 1501 {
		t.Fatalf("unexpected sanitized slotMap: %#v", parsedSlots)
	}

	// 2. Hybrid mode: plant isolated OAuth token + mock language_server SetCloudCodeURL HTTP endpoint.
	if err := os.MkdirAll(filepath.Dir(paths.OAuthUnifiedTokenFile), 0o700); err != nil {
		t.Fatalf("mkdir oauth: %v", err)
	}
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(`{"token":{"access_token":"ya29.test","refresh_token":"1//test"},"email":"dev@example.com"}`), 0o600); err != nil {
		t.Fatalf("write oauth token: %v", err)
	}
	if err := os.WriteFile(paths.OAuthUnifiedSessionFile, []byte{}, 0o600); err != nil {
		t.Fatalf("write oauth session: %v", err)
	}

	var rpcMu sync.Mutex
	var receivedURLs []string
	var receivedCSRFs []string
	mockLS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exa.language_server_pb.LanguageServerService/SetCloudCodeURL" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rpcMu.Lock()
		receivedURLs = append(receivedURLs, body.URL)
		receivedCSRFs = append(receivedCSRFs, r.Header.Get("X-Codeium-Csrf-Token"))
		rpcMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer mockLS.Close()

	u, err := url.Parse(mockLS.URL)
	if err != nil {
		t.Fatalf("parse mockLS url: %v", err)
	}
	lsPort, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("atoi mockLS port: %v", err)
	}
	core.mu.Lock()
	core.httpPort = lsPort
	core.mu.Unlock()

	// Enable usable BYOK while logged into Google -> posts SetCloudCodeURL to local /cloudcode/s1 without restarting core.
	hybridEnablePayload := `{
		"schemaVersion": 2,
		"enabled": true,
		"multiProviderMode": true,
		"autoFailover": true,
		"failoverCooldownSeconds": 180,
		"activeProfileId": "prof_1",
		"profiles": [{
			"id": "prof_1",
			"name": "OpenAI",
			"providerId": "openai",
			"baseUrl": "https://api.openai.com/v1",
			"apiKey": "sk-hybrid-test",
			"wireProtocol": "openai",
			"enabled": true,
			"models": [{"modelId":"gpt-4o","displayName":"GPT-4o","enabled":true}]
		}]
	}`
	if res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, hybridEnablePayload), tok); !res.OK || res.Value != true {
		t.Fatalf("saveAiConfig (hybrid enable) failed: %+v", res)
	}
	d.WaitBackground()

	// Verify schema v2 fields + existing slotMap were preserved.
	cfgRes := d.Dispatch(context.Background(), "getAiConfig", rawArgs(tok), tok)
	var cfgObj map[string]any
	if err := json.Unmarshal([]byte(cfgRes.Value.(string)), &cfgObj); err != nil {
		t.Fatalf("unmarshal getAiConfig: %v", err)
	}
	if cfgObj["multiProviderMode"] != true || cfgObj["autoFailover"] != true || cfgObj["failoverCooldownSeconds"] != float64(180) {
		t.Fatalf("expected schema v2 fields preserved, got %#v", cfgObj)
	}
	slotsAfterCfg := d.Dispatch(context.Background(), "getAiSlotMap", rawArgs(tok), tok)
	if !strings.Contains(slotsAfterCfg.Value.(string), `"agy-byok::prof_1::gpt-4o":1500`) {
		t.Fatalf("expected slotMap preserved across saveAiConfig, got %s", slotsAfterCfg.Value)
	}

	rpcMu.Lock()
	gotURLs := append([]string(nil), receivedURLs...)
	gotCSRFs := append([]string(nil), receivedCSRFs...)
	rpcMu.Unlock()
	wantCC := byok.BuildCloudCodeEndpointURL(45260, tokens.GatewayToken, 1)
	if len(gotURLs) != 1 || gotURLs[0] != wantCC {
		t.Fatalf("expected SetCloudCodeURL %q, got %#v", wantCC, gotURLs)
	}
	if gotCSRFs[0] != tokens.CSRFToken {
		t.Fatalf("expected CSRF header %q, got %q", tokens.CSRFToken, gotCSRFs[0])
	}
	if core.restartCount != 0 {
		t.Fatalf("expected zero core restarts when SetCloudCodeURL succeeds, got %d", core.restartCount)
	}

	// Disable BYOK -> posts direct Google CloudCode host without restarting core.
	hybridDisablePayload := `{"schemaVersion":2,"enabled":false,"profiles":[]}`
	if res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, hybridDisablePayload), tok); !res.OK || res.Value != true {
		t.Fatalf("saveAiConfig (hybrid disable) failed: %+v", res)
	}
	d.WaitBackground()

	rpcMu.Lock()
	gotURLs = append([]string(nil), receivedURLs...)
	rpcMu.Unlock()
	if len(gotURLs) != 2 || gotURLs[1] != byok.DefaultCloudCodeHosts[0] {
		t.Fatalf("expected SetCloudCodeURL direct host %q, got %#v", byok.DefaultCloudCodeHosts[0], gotURLs)
	}
	if core.restartCount != 0 {
		t.Fatalf("expected zero core restarts on direct SetCloudCodeURL, got %d", core.restartCount)
	}

	// Close mock SetCloudCodeURL server and re-enable BYOK -> must fall back to core.Restart + EvalJS reload!
	mockLS.Close()
	if res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, hybridEnablePayload), tok); !res.OK || res.Value != true {
		t.Fatalf("saveAiConfig (fallback restart) failed: %+v", res)
	}
	d.WaitBackground()
	if core.restartCount != 1 {
		t.Fatalf("expected fallback Core.Restart when SetCloudCodeURL fails on routing change, got %d", core.restartCount)
	}
	host.mu.Lock()
	evals := append([]string(nil), host.evalScripts...)
	host.mu.Unlock()
	if len(evals) == 0 || evals[len(evals)-1] != "window.location.reload();" {
		t.Fatalf("expected WebView reload after fallback restart, got %#v", evals)
	}
}

type mockNotificationSender struct {
	mu    sync.Mutex
	calls []struct {
		title  string
		body   string
		tag    string
		silent bool
	}
}

func (m *mockNotificationSender) ShowNotification(title, body, tag string, silent bool) error {
	m.mu.Lock()
	m.calls = append(m.calls, struct {
		title  string
		body   string
		tag    string
		silent bool
	}{title: title, body: body, tag: tag, silent: silent})
	m.mu.Unlock()
	return nil
}

func TestDesktopShowNotificationSenderAndClickCallback(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	hub := NewEventHub(nil)
	ch, unsub := hub.Subscribe()
	defer unsub()

	sender := &mockNotificationSender{}
	var observed []string
	d := NewDispatcher(Options{
		Paths:         paths,
		Prefs:         prefs,
		Tokens:        tokens,
		Events:        hub,
		Notifications: sender,
		OnNotification: func(tag, title, body, cascadeID string, silent bool) {
			observed = append(observed, tag+"|"+title+"|"+body+"|"+cascadeID)
		},
	})
	tok := tokens.BridgeToken

	// 1. Unauthorized rejected cleanly.
	if unauth := d.Dispatch(context.Background(), "desktopShowNotification", rawArgs("bad", `{"title":"Paragrav","body":"Agent finished"}`), "bad"); unauth.OK || unauth.StatusCode != http.StatusUnauthorized || unauth.Value != false {
		t.Fatalf("expected 401 false on unauthorized desktopShowNotification, got %+v", unauth)
	}

	// 2. Empty / malformed JSON rejected cleanly.
	if bad := d.Dispatch(context.Background(), "desktopShowNotification", rawArgs(tok, `{"title":"","body":""}`), tok); !bad.OK || bad.Value != false {
		t.Fatalf("expected false on empty title+body, got %+v", bad)
	}
	if bad := d.Dispatch(context.Background(), "desktopShowNotification", rawArgs(tok, `not-json`), tok); !bad.OK || bad.Value != false {
		t.Fatalf("expected false on malformed json, got %+v", bad)
	}

	// 3. Valid JSON string payload routes to NotificationSender(title, body, tag, silent) and invokes OnNotification.
	payload := `{"title":"Paragrav","body":"Agent finished: Fix bug","tag":"agent-finished-conv-abc-7","cascadeId":"conv-abc","silent":true}`
	res := d.Dispatch(context.Background(), "desktopShowNotification", rawArgs(tok, payload), tok)
	if !res.OK || res.Value != true {
		t.Fatalf("desktopShowNotification JSON string failed: %+v", res)
	}

	// 4. Direct JSON object payload without explicit cascadeId infers cascadeId from agent-finished-<id>-<step> tag.
	objArg := map[string]any{
		"title":  "",
		"body":   "Agent finished: Hello",
		"tag":    "agent-finished-conv-xyz-12",
		"silent": false,
	}
	res2 := d.Dispatch(context.Background(), "desktopShowNotification", rawArgs(tok, objArg), tok)
	if !res2.OK || res2.Value != true {
		t.Fatalf("desktopShowNotification object arg failed: %+v", res2)
	}

	sender.mu.Lock()
	if len(sender.calls) != 2 {
		sender.mu.Unlock()
		t.Fatalf("expected 2 NotificationSender calls, got %d", len(sender.calls))
	}
	if sender.calls[0].title != "Paragrav" || sender.calls[0].body != "Agent finished: Fix bug" || sender.calls[0].tag != "agent-finished-conv-abc-7" || !sender.calls[0].silent {
		sender.mu.Unlock()
		t.Fatalf("unexpected call[0]: %+v", sender.calls[0])
	}
	if sender.calls[1].title != config.AppName || sender.calls[1].tag != "agent-finished-conv-xyz-12" || sender.calls[1].silent {
		sender.mu.Unlock()
		t.Fatalf("unexpected call[1]: %+v", sender.calls[1])
	}
	sender.mu.Unlock()

	if len(observed) != 2 || !strings.HasSuffix(observed[0], "|conv-abc") || !strings.HasSuffix(observed[1], "|conv-xyz") {
		t.Fatalf("unexpected OnNotification observations: %#v", observed)
	}

	// 5. NotifyNotificationClicked resolves tag -> cascadeID and emits __onAgNotificationClick(tag, cascadeId).
	d.NotifyNotificationClicked("agent-finished-conv-abc-7")
	select {
	case ev := <-ch:
		if ev.Callback != CallbackNotificationClick {
			t.Fatalf("unexpected callback %q, want %q", ev.Callback, CallbackNotificationClick)
		}
		if len(ev.Args) != 2 || ev.Args[0] != "agent-finished-conv-abc-7" || ev.Args[1] != "conv-abc" {
			t.Fatalf("unexpected click args: %#v", ev.Args)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for __onAgNotificationClick event")
	}

	// 6. Fallback to Win32Host.ShowNotification(tag, title, body, silent) when Notifications is nil:
	//    - While foregrounded (default host.foreground == true), "agent-finished-*" MUST be suppressed.
	//    - Non-agent-finished (e.g. action-required) notifications remain allowed while foregrounded.
	//    - Once backgrounded (host.foreground == false), "agent-finished-*" IS delivered.
	dHost, _, _, tok2, _, host, _, _ := setupTestDispatcher(t)
	hSuppressed := dHost.Dispatch(context.Background(), "desktopShowNotification", rawArgs(tok2.BridgeToken, `{"title":"Paragrav","body":"Agent finished: Done","tag":"agent-finished-conv-host-3"}`), tok2.BridgeToken)
	if !hSuppressed.OK || hSuppressed.Value != false {
		t.Fatalf("expected foreground agent-finished suppressed (false), got %+v", hSuppressed)
	}
	hSuppressedShow := dHost.Dispatch(context.Background(), "showAgentNotification", rawArgs(tok2.BridgeToken, "agent-finished-conv-host-4", "Paragrav", "Agent finished: Done", false, "conv-host"), tok2.BridgeToken)
	if !hSuppressedShow.OK || hSuppressedShow.Value != false {
		t.Fatalf("expected foreground showAgentNotification suppressed (false), got %+v", hSuppressedShow)
	}
	hActionReq := dHost.Dispatch(context.Background(), "showAgentNotification", rawArgs(tok2.BridgeToken, "5conv-other", "Requesting permission", "Command: npm test", false, "conv-other"), tok2.BridgeToken)
	if !hActionReq.OK || hActionReq.Value != true {
		t.Fatalf("expected action-required notification allowed in foreground, got %+v", hActionReq)
	}

	host.mu.Lock()
	host.foreground = false
	host.mu.Unlock()

	hRes := dHost.Dispatch(context.Background(), "desktopShowNotification", rawArgs(tok2.BridgeToken, `{"title":"Paragrav","body":"Agent finished: Done","tag":"agent-finished-conv-host-3"}`), tok2.BridgeToken)
	if !hRes.OK || hRes.Value != true {
		t.Fatalf("desktopShowNotification host fallback in background failed: %+v", hRes)
	}
	host.mu.Lock()
	shown := append([]string(nil), host.shownNotifs...)
	host.mu.Unlock()
	if len(shown) != 2 || shown[0] != "5conv-other" || shown[1] != "agent-finished-conv-host-3" {
		t.Fatalf("expected [5conv-other agent-finished-conv-host-3] recorded, got %#v", shown)
	}
}

func TestIsAgentFinishedNotificationClassifier(t *testing.T) {
	positives := [][2]string{
		{"agent-finished-conv-1-5", "Done"},
		{"AGENT-FINISHED-conv-2-0", ""},
		{"agent-finished", "Complete"},
		{"agy_agent:agent-finished-abc-3", "Ready"},
		{"custom-tag", "Agent finished"},
		{"custom-tag", "Agent finished: built APK"},
		{"", "  agent finished: lowercase  "},
	}
	for _, tc := range positives {
		if !isAgentFinishedNotification(tc[0], tc[1]) {
			t.Errorf("isAgentFinishedNotification(%q, %q) = false, want true", tc[0], tc[1])
		}
	}
	negatives := [][2]string{
		{"5conv-c", "Command: npm test"},
		{"remote-control-session-1", "Connected from Pixel"},
		{"agy_task", "Build finished"},
		{"tag-1", "Ready"},
	}
	for _, tc := range negatives {
		if isAgentFinishedNotification(tc[0], tc[1]) {
			t.Errorf("isAgentFinishedNotification(%q, %q) = true, want false", tc[0], tc[1])
		}
	}
}

func TestSanitizeDownloadFilenameOpenDirAndTokenSizeCap(t *testing.T) {
	// Windows reserved device names & trailing dots/spaces must be neutralized.
	if got := sanitizeDownloadFilename("CON.txt"); got != "_CON.txt" {
		t.Fatalf("sanitizeDownloadFilename(CON.txt) = %q, want _CON.txt", got)
	}
	if got := sanitizeDownloadFilename("nul"); got != "_nul" {
		t.Fatalf("sanitizeDownloadFilename(nul) = %q, want _nul", got)
	}
	if got := sanitizeDownloadFilename("report... "); got != "report" {
		t.Fatalf("sanitizeDownloadFilename('report... ') = %q, want report", got)
	}

	// openLocalFile allows normal workspace directory while blocking sensitive internal config dirs.
	d, paths, _, tokens, _, host, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken
	wsRes := d.Dispatch(context.Background(), "openLocalFile", rawArgs(tok, paths.WorkspaceDir), tok)
	if !wsRes.OK || wsRes.Value != true {
		t.Fatalf("expected openLocalFile to allow WorkspaceDir, got %+v", wsRes)
	}
	host.mu.Lock()
	openedCount := len(host.openedFiles)
	host.mu.Unlock()
	if openedCount != 1 {
		t.Fatalf("expected WorkspaceDir forwarded to host.OpenLocalFile, count=%d", openedCount)
	}
	if secDir := d.Dispatch(context.Background(), "openLocalFile", rawArgs(tok, paths.GeminiConfigDir), tok); !secDir.OK || secDir.Value != false {
		t.Fatalf("expected openLocalFile to block GeminiConfigDir, got %+v", secDir)
	}

	// Oversized OAuth token file exceeding maxOAuthTokenScanBytes must be rejected without reading into memory.
	bigTok := filepath.Join(t.TempDir(), "oversized_token.json")
	if err := os.WriteFile(bigTok, make([]byte, maxOAuthTokenScanBytes+64), 0o600); err != nil {
		t.Fatal(err)
	}
	if hasValidTokenFile(bigTok) {
		t.Fatal("expected oversized token file to be rejected")
	}
}

func TestOnVisualThemeChangedPreservesExplicitThemePin(t *testing.T) {
	d, _, prefs, tokens, _, host, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken
	host.systemTheme = config.ThemeModeDark

	// User explicitly pins Dark while Windows OS is already Dark.
	res := d.Dispatch(context.Background(), "setThemeByUser", rawArgs(tok, "dark"), tok)
	if !res.OK || res.Value != true {
		t.Fatalf("setThemeByUser(dark) failed: %+v", res)
	}
	if got := d.GetThemeMode(); got != config.ThemeModeDark {
		t.Fatalf("GetThemeMode() = %q, want dark", got)
	}
	if got := prefs.Get().Theme; got != config.ThemeModeDark {
		t.Fatalf("prefs.Theme = %q, want dark", got)
	}

	// Follow-up visual theme sync with "dark" must NOT overwrite the explicit "dark" pin to "system".
	_ = d.Dispatch(context.Background(), "onVisualThemeChanged", rawArgs(tok, "dark"), tok)
	if got := d.GetThemeMode(); got != config.ThemeModeDark {
		t.Fatalf("GetThemeMode() after onVisualThemeChanged(dark) = %q, want dark", got)
	}
	if got := prefs.Get().Theme; got != config.ThemeModeDark {
		t.Fatalf("prefs.Theme after onVisualThemeChanged(dark) = %q, want dark", got)
	}

	// When upstream UI genuinely diverges (visual becomes "light" while pinned "dark"),
	// reconciliation updates the persisted mode cleanly.
	_ = d.Dispatch(context.Background(), "onVisualThemeChanged", rawArgs(tok, "light"), tok)
	if got := d.GetThemeMode(); got != config.ThemeModeLight || prefs.Get().Theme != config.ThemeModeLight {
		t.Fatalf("expected reconciliation to light on visual divergence, got mode=%q pref=%q", d.GetThemeMode(), prefs.Get().Theme)
	}
}

func TestAmbientThemePrefBridgeSyncAndTitlebar(t *testing.T) {
	d, paths, prefs, tokens, _, host, _, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken
	host.systemTheme = config.ThemeModeLight

	// Start in explicit light mode.
	_ = d.Dispatch(context.Background(), "setThemeByUser", rawArgs(tok, "light"), tok)
	if host.titleBarDark == nil || *host.titleBarDark {
		t.Fatalf("expected light titlebar initially")
	}

	// Enable Ambient Glass via desktopSetPref JSON payload.
	payload := `{"enabled":true,"color":"#0f8a78","glass":"crystal","glow":"vivid"}`
	res := d.Dispatch(context.Background(), "desktopSetPref", rawArgs(tok, "ambientTheme", payload), tok)
	if !res.OK || res.Value != true {
		t.Fatalf("desktopSetPref(ambientTheme) failed: %+v", res)
	}
	amb := d.GetAmbientTheme()
	if !amb.Enabled || amb.Color != "#0F8A78" || amb.Glass != config.AmbientGlassCrystal || amb.Glow != config.AmbientGlowVivid {
		t.Fatalf("unexpected GetAmbientTheme: %+v", amb)
	}
	if host.titleBarDark == nil || !*host.titleBarDark {
		t.Fatalf("expected dark DWM titlebar while Ambient Glass is enabled")
	}

	// onVisualThemeChanged("dark") while Ambient Glass is active must NOT clobber user's light Theme pin.
	_ = d.Dispatch(context.Background(), "onVisualThemeChanged", rawArgs(tok, "dark"), tok)
	if got := prefs.Get().Theme; got != config.ThemeModeLight {
		t.Fatalf("expected underlying themeMode preserved as light while Ambient Glass active, got %q", got)
	}

	// desktopGetPrefs exposes normalized ambientTheme.
	gpRes := d.Dispatch(context.Background(), "desktopGetPrefs", rawArgs(tok), tok)
	var gp map[string]any
	if err := json.Unmarshal([]byte(gpRes.Value.(string)), &gp); err != nil {
		t.Fatalf("unmarshal desktopGetPrefs: %v", err)
	}
	ambMap, ok := gp["ambientTheme"].(map[string]any)
	if !ok || ambMap["enabled"] != true || ambMap["color"] != "#0F8A78" || ambMap["glass"] != "crystal" || ambMap["glow"] != "vivid" {
		t.Fatalf("desktopGetPrefs ambientTheme mismatch: %#v", gp["ambientTheme"])
	}

	// performHapticFeedback directive also updates and persists Ambient Glass (Android parity).
	_ = d.Dispatch(context.Background(), "performHapticFeedback", rawArgs(tok, "__pref:ambient_theme=0|#264AD9|balanced|rich"), tok)
	reloaded, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("reload prefs: %v", err)
	}
	if reloaded.Get().AmbientTheme.Enabled || reloaded.Get().AmbientTheme.Color != "#264AD9" {
		t.Fatalf("expected directive disable persisted, got %+v", reloaded.Get().AmbientTheme)
	}
	if host.titleBarDark == nil || *host.titleBarDark {
		t.Fatalf("expected titlebar to restore to light when Ambient Glass is disabled")
	}

	// Malformed desktopSetPref ambientTheme returns false.
	if bad := d.Dispatch(context.Background(), "desktopSetPref", rawArgs(tok, "ambientTheme", "{broken"), tok); !bad.OK || bad.Value != false {
		t.Fatalf("expected malformed ambientTheme JSON to return false, got %+v", bad)
	}
}

func TestPureBYOKSaveLiveRefreshNoReloadAndProtocolGuards(t *testing.T) {
	d, _, _, tokens, _, host, core, _ := setupTestDispatcher(t)
	tok := tokens.BridgeToken

	var rpcMu sync.Mutex
	var rpcPaths []string
	var rpcBodies []string
	var rpcCSRFs []string
	mockLS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		rpcMu.Lock()
		rpcPaths = append(rpcPaths, r.URL.Path)
		rpcBodies = append(rpcBodies, strings.TrimSpace(body.String()))
		rpcCSRFs = append(rpcCSRFs, r.Header.Get("X-Codeium-Csrf-Token"))
		rpcMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"userStatus":{}}`))
	}))
	defer mockLS.Close()

	u, err := url.Parse(mockLS.URL)
	if err != nil {
		t.Fatalf("parse mockLS url: %v", err)
	}
	lsPort, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("atoi mockLS port: %v", err)
	}
	core.mu.Lock()
	core.httpPort = lsPort
	core.gatewayMode = true
	core.gatewayWireProtocol = "genai"
	core.mu.Unlock()

	openAIPayload := `{
		"schemaVersion": 2,
		"enabled": true,
		"activeProfileId": "prof_oai",
		"profiles": [{
			"id": "prof_oai",
			"name": "OpenAI",
			"providerId": "openai",
			"baseUrl": "https://api.openai.com/v1",
			"apiKey": "sk-live-test",
			"wireProtocol": "openai",
			"enabled": true,
			"models": [{"modelId":"gpt-4.1","displayName":"GPT-4.1","enabled":true}]
		}]
	}`
	geminiPayload := `{
		"schemaVersion": 2,
		"enabled": true,
		"activeProfileId": "prof_gem",
		"profiles": [{
			"id": "prof_gem",
			"name": "Gemini",
			"providerId": "gemini",
			"baseUrl": "https://generativelanguage.googleapis.com",
			"apiKey": "AIza-live-test",
			"wireProtocol": "genai",
			"enabled": true,
			"models": [{"modelId":"gemini-2.5-pro","displayName":"Gemini 2.5 Pro","enabled":true}]
		}]
	}`
	multiGeminiPayload := `{
		"schemaVersion": 2,
		"enabled": true,
		"multiProviderMode": true,
		"activeProfileId": "prof_gem",
		"profiles": [
			{
				"id": "prof_gem",
				"name": "Gemini 1",
				"providerId": "gemini",
				"baseUrl": "https://generativelanguage.googleapis.com",
				"apiKey": "AIza-1",
				"wireProtocol": "genai",
				"enabled": true,
				"models": [{"modelId":"gemini-2.5-pro","displayName":"Gemini 2.5 Pro","enabled":true}]
			},
			{
				"id": "prof_gem2",
				"name": "Gemini 2",
				"providerId": "gemini",
				"baseUrl": "https://generativelanguage.googleapis.com",
				"apiKey": "AIza-2",
				"wireProtocol": "genai",
				"enabled": true,
				"models": [{"modelId":"gemini-2.5-flash","displayName":"Gemini 2.5 Flash","enabled":true}]
			}
		]
	}`
	disabledPayload := `{"schemaVersion":2,"enabled":false,"profiles":[]}`

	// 1. Unified genai gateway running: OpenAI, Gemini, Multi-Gemini, and Disabled all refresh live with ZERO restarts & ZERO reloads.
	for i, payload := range []string{openAIPayload, geminiPayload, multiGeminiPayload, disabledPayload} {
		if res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, payload), tok); !res.OK || res.Value != true {
			t.Fatalf("case %d saveAiConfig failed: %+v", i, res)
		}
		d.WaitBackground()
	}
	if core.restartCount != 0 {
		t.Fatalf("expected ZERO restarts in genai gateway mode, got %d", core.restartCount)
	}
	host.mu.Lock()
	if len(host.evalScripts) != 0 {
		t.Fatalf("expected ZERO WebView reloads in genai gateway mode, got %#v", host.evalScripts)
	}
	host.mu.Unlock()
	rpcMu.Lock()
	if len(rpcPaths) != 4 {
		t.Fatalf("expected 4 GetUserStatus forceRefresh calls, got %d (%#v)", len(rpcPaths), rpcPaths)
	}
	for i := range rpcPaths {
		if rpcPaths[i] != "/exa.language_server_pb.LanguageServerService/GetUserStatus" {
			t.Fatalf("unexpected RPC path[%d] = %q", i, rpcPaths[i])
		}
		if rpcBodies[i] != `{"forceRefresh":true}` {
			t.Fatalf("unexpected RPC body[%d] = %q", i, rpcBodies[i])
		}
		if rpcCSRFs[i] != tokens.CSRFToken {
			t.Fatalf("unexpected CSRF[%d] = %q", i, rpcCSRFs[i])
		}
	}
	rpcMu.Unlock()

	// 2. SyncExternalBYOKChange in pure-BYOK mode also calls GetUserStatus(forceRefresh=true) with ZERO reload.
	d.SyncExternalBYOKChange()
	d.WaitBackground()
	if core.restartCount != 0 {
		t.Fatalf("expected ZERO restarts on SyncExternalBYOKChange in genai gateway mode, got %d", core.restartCount)
	}
	rpcMu.Lock()
	if len(rpcPaths) != 5 {
		t.Fatalf("expected 5th GetUserStatus call from SyncExternalBYOKChange, got %d", len(rpcPaths))
	}
	rpcMu.Unlock()

	// 3. Legacy pre-upgrade openai-protocol core requires a safe restart + reload when saving.
	core.mu.Lock()
	core.gatewayWireProtocol = "openai"
	core.mu.Unlock()
	if res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, openAIPayload), tok); !res.OK || res.Value != true {
		t.Fatalf("legacy openai-core saveAiConfig failed: %+v", res)
	}
	d.WaitBackground()
	if core.restartCount != 1 {
		t.Fatalf("expected 1 restart on legacy openai-protocol core transition, got %d", core.restartCount)
	}
	host.mu.Lock()
	if len(host.evalScripts) != 1 || host.evalScripts[0] != "window.location.reload();" {
		t.Fatalf("expected reload after legacy openai-protocol restart, got %#v", host.evalScripts)
	}
	host.mu.Unlock()

	// 5. Initial Login / Onboarding gate (pendingAddAccount=true, gatewayMode=false) clears pendingAddAccount & restarts core + reloads.
	if _, needRestart := d.googleVault.BeginAddAccount(false); !needRestart || !d.googleVault.IsPendingAddAccount() {
		t.Fatalf("expected pendingAddAccount=true after BeginAddAccount")
	}
	core.mu.Lock()
	core.gatewayMode = false
	core.gatewayWireProtocol = ""
	core.mu.Unlock()
	if res := d.Dispatch(context.Background(), "saveAiConfig", rawArgs(tok, openAIPayload), tok); !res.OK || res.Value != true {
		t.Fatalf("login-gate saveAiConfig failed: %+v", res)
	}
	d.WaitBackground()
	if d.googleVault.IsPendingAddAccount() {
		t.Fatalf("expected pendingAddAccount cleared after saving BYOK config from login gate")
	}
	if core.restartCount != 2 {
		t.Fatalf("expected restart when exiting login gate into BYOK mode, got %d", core.restartCount)
	}
}

func TestSaveAndSwitchMultipleCommandCodeAccounts(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	hub := NewEventHub(nil)
	core := &mockCoreSupervisor{
		ready:               true,
		running:             true,
		mode:                contracts.CoreModeReal,
		gatewayMode:         true,
		gatewayWireProtocol: "genai",
	}
	initialCfg := map[string]any{
		"enabled":         false,
		"activeProvider":  "gemini",
		"activeProfileId": "",
		"profiles": []any{
			map[string]any{
				"id":            "prof_commandcode_legacy",
				"name":          "CommandCode Account",
				"providerId":    "commandcode",
				"apiKey":        "cc_key_legacy",
				"baseUrl":       byok.CommandCodeAPIBaseURL,
				"wireProtocol":  "commandcode",
				"enabled":       true,
				"priority":      0,
				"customHeaders": map[string]any{},
				"models":        []any{},
			},
		},
	}
	initialJSON, _ := json.Marshal(initialCfg)
	gw := &mockGatewayService{cfg: initialCfg, cfgJSON: string(initialJSON)}
	cat := catalogue.NewManager(paths, hub)

	d := NewDispatcher(Options{
		Paths:     paths,
		Prefs:     prefs,
		Tokens:    tokens,
		Events:    hub,
		Core:      core,
		Gateway:   gw,
		Catalogue: cat,
	})
	tok := tokens.BridgeToken

	type ccAccountResp struct {
		ID     string `json:"id"`
		APIKey string `json:"apiKey"`
		Email  string `json:"email"`
		UserID string `json:"userId"`
		Active bool   `json:"active"`
	}
	getAccounts := func() []ccAccountResp {
		t.Helper()
		res := d.Dispatch(context.Background(), "getCommandCodeAccounts", rawArgs(tok), tok)
		if !res.OK {
			t.Fatalf("getCommandCodeAccounts failed: %+v", res)
		}
		var payload struct {
			OK       bool            `json:"ok"`
			Accounts []ccAccountResp `json:"accounts"`
		}
		if err := json.Unmarshal([]byte(res.Value.(string)), &payload); err != nil {
			t.Fatalf("unmarshal getCommandCodeAccounts: %v", err)
		}
		return payload.Accounts
	}
	activeProfile := func() (id, apiKey string) {
		t.Helper()
		raw := gw.GetAIConfigJSON()
		var cfg map[string]any
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Fatalf("unmarshal saved config: %v", err)
		}
		activeID, _ := cfg["activeProfileId"].(string)
		profiles, _ := cfg["profiles"].([]any)
		for _, r := range profiles {
			p, _ := r.(map[string]any)
			if asStringValue(p["id"]) == activeID {
				return activeID, asStringValue(p["apiKey"])
			}
		}
		return activeID, ""
	}
	switchAccount := func(id string) {
		t.Helper()
		res := d.Dispatch(context.Background(), "switchCommandCodeAccount", rawArgs(tok, id), tok)
		if !res.OK || res.Value != true {
			t.Fatalf("switchCommandCodeAccount(%s) failed: %+v", id, res)
		}
	}

	// 1. Add account A: legacy preserved, total = 2.
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc_key_a",
		UserID:   "u1",
		UserName: "alice@example.com",
	}) {
		t.Fatalf("saveCommandCodeAccount A failed")
	}
	accts := getAccounts()
	if len(accts) != 2 {
		t.Fatalf("expected 2 accounts after adding A (legacy + A), got %d: %+v", len(accts), accts)
	}
	if accts[0].ID != "prof_commandcode_legacy" || accts[0].Active {
		t.Fatalf("expected legacy profile first and inactive, got %+v", accts[0])
	}
	if !accts[1].Active || accts[1].Email != "alice@example.com" || accts[1].UserID != "u1" {
		t.Fatalf("expected account A active, got %+v", accts[1])
	}
	idA := accts[1].ID

	// 2. Add account B: total = 3 (legacy + A + B).
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc_key_b",
		UserID:   "u2",
		UserName: "bob@example.com",
	}) {
		t.Fatalf("saveCommandCodeAccount B failed")
	}
	accts = getAccounts()
	if len(accts) != 3 {
		t.Fatalf("expected 3 accounts after adding B, got %d: %+v", len(accts), accts)
	}
	if !accts[2].Active || accts[2].Email != "bob@example.com" || accts[2].UserID != "u2" {
		t.Fatalf("expected account B active, got %+v", accts[2])
	}

	// 3. Add account C sharing B's email but different userId: total = 4.
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc_key_c",
		UserID:   "u3",
		UserName: "bob@example.com",
	}) {
		t.Fatalf("saveCommandCodeAccount C failed")
	}
	accts = getAccounts()
	if len(accts) != 4 {
		t.Fatalf("expected 4 accounts after adding C with same email/different userId, got %d: %+v", len(accts), accts)
	}
	if accts[3].UserID != "u3" || !accts[3].Active {
		t.Fatalf("expected account C active with u3, got %+v", accts[3])
	}

	// 4. Re-save account A with rotated API key: updates in place, total stays 4.
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc_key_a_new",
		UserID:   "u1",
		UserName: "alice@example.com",
	}) {
		t.Fatalf("re-save commandcode A failed")
	}
	accts = getAccounts()
	if len(accts) != 4 {
		t.Fatalf("expected still 4 accounts after rotating A key, got %d: %+v", len(accts), accts)
	}
	if accts[1].ID != idA || !accts[1].Active {
		t.Fatalf("expected account A (%s) updated & active, got %+v", idA, accts[1])
	}
	if activeID, activeKey := activeProfile(); activeID != idA || activeKey != "cc_key_a_new" {
		t.Fatalf("expected rotated key cc_key_a_new for %s, got id=%q key=%q", idA, activeID, activeKey)
	}

	// 5. Switch to account A via bridge: all 4 remain saved, only A active.
	switchAccount(idA)
	accts = getAccounts()
	if len(accts) != 4 {
		t.Fatalf("expected 4 accounts after switch to A, got %d", len(accts))
	}
	activeCount := 0
	for _, a := range accts {
		if a.Active {
			activeCount++
			if a.ID != idA {
				t.Fatalf("expected only %s active, got %s active", idA, a.ID)
			}
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly 1 active account, got %d", activeCount)
	}

	// 6. Switch back to legacy profile ID: active moves to legacy, all 4 remain saved.
	switchAccount("prof_commandcode_legacy")
	accts = getAccounts()
	if len(accts) != 4 {
		t.Fatalf("expected 4 accounts after switch to legacy, got %d", len(accts))
	}
	activeCount = 0
	for _, a := range accts {
		if a.Active {
			activeCount++
			if a.ID != "prof_commandcode_legacy" {
				t.Fatalf("expected legacy profile active, got %s", a.ID)
			}
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly 1 active account after legacy switch, got %d", activeCount)
	}

	// 7. Distinct JSON null / literal "null" identities do not collide.
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc_key_null_1",
		UserID:   "null",
		UserName: "null",
	}) {
		t.Fatalf("save null 1 failed")
	}
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc_key_null_2",
		UserID:   "null",
		UserName: "null",
	}) {
		t.Fatalf("save null 2 failed")
	}
	accts = getAccounts()
	if len(accts) != 6 {
		t.Fatalf("expected 6 accounts after adding 2 null-metadata accounts, got %d: %+v", len(accts), accts)
	}
}

func TestSaveAndSwitchMultipleXaiAccounts(t *testing.T) {
	d, _, _, _, _, _, _, _ := setupTestDispatcher(t)
	tok := d.BridgeToken()

	if !d.saveXaiAccount(byok.XaiCredentials{
		AuthMode:          "oauth",
		APIKey:            "xai-secret-access-1",
		RefreshToken:      "xai-secret-refresh-1",
		OAuthClientID:     "oauth_client_1",
		OAuthClientSecret: "xai-secret-client-secret-1",
		Email:             "alice@x.ai",
		UserID:            "u_xai_1",
	}) {
		t.Fatalf("saveXaiAccount A failed")
	}
	if !d.saveXaiAccount(byok.XaiCredentials{
		AuthMode: "api_key",
		APIKey:   "xai-secret-key-2",
		KeyName:  "work",
	}) {
		t.Fatalf("saveXaiAccount B failed")
	}

	res := d.Dispatch(context.Background(), "getXaiAccounts", rawArgs(tok), tok)
	if !res.OK || res.ReturnKind != "json" {
		t.Fatalf("getXaiAccounts kind=%+v", res)
	}
	rawJSON, _ := res.Value.(string)
	if strings.Contains(rawJSON, "xai-secret-access-1") ||
		strings.Contains(rawJSON, "xai-secret-refresh-1") ||
		strings.Contains(rawJSON, "xai-secret-client-secret-1") ||
		strings.Contains(rawJSON, "xai-secret-key-2") {
		t.Fatalf("getXaiAccounts leaked secret: %s", rawJSON)
	}
	var parsed struct {
		OK       bool             `json:"ok"`
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatalf("unmarshal getXaiAccounts: %v", err)
	}
	if !parsed.OK || len(parsed.Accounts) != 2 {
		t.Fatalf("expected 2 xai accounts, got %+v", parsed)
	}
	oauthAcct := parsed.Accounts[0]
	if oauthAcct["email"] != "alice@x.ai" || oauthAcct["hasRefreshToken"] != true || oauthAcct["hasClientSecret"] != true {
		t.Fatalf("expected secret booleans and email for oauth account: %+v", oauthAcct)
	}
	apiKeyAcct := parsed.Accounts[1]
	if apiKeyAcct["authMode"] != "api_key" || apiKeyAcct["hasRefreshToken"] != false {
		t.Fatalf("expected api_key account metadata: %+v", apiKeyAcct)
	}
	secondID, _ := apiKeyAcct["id"].(string)
	if secondID == "" {
		t.Fatalf("missing second xai account id")
	}
	switchRes := d.Dispatch(context.Background(), "switchXaiAccount", rawArgs(tok, secondID), tok)
	if !switchRes.OK || switchRes.Value != true {
		t.Fatalf("switchXaiAccount failed: %+v", switchRes)
	}
	rmRes := d.Dispatch(context.Background(), "removeXaiAccount", rawArgs(tok, secondID), tok)
	if !rmRes.OK || rmRes.Value != true {
		t.Fatalf("removeXaiAccount failed: %+v", rmRes)
	}

	// Billing config save / preserve / clear + zero secret leakage in getXaiAccounts.
	oauthID, _ := oauthAcct["id"].(string)
	saveRes := d.Dispatch(context.Background(), "saveXaiBillingConfig", rawArgs(tok, oauthID, "mgmt-super-secret", "team_abc"), tok)
	if !saveRes.OK || saveRes.Value != true {
		t.Fatalf("saveXaiBillingConfig failed: %+v", saveRes)
	}
	res2 := d.Dispatch(context.Background(), "getXaiAccounts", rawArgs(tok), tok)
	raw2, _ := res2.Value.(string)
	if strings.Contains(raw2, "mgmt-super-secret") {
		t.Fatalf("getXaiAccounts leaked xaiManagementKey: %s", raw2)
	}
	if !strings.Contains(raw2, `"hasManagementKey":true`) || !strings.Contains(raw2, `"teamId":"team_abc"`) {
		t.Fatalf("expected saved teamId and hasManagementKey in: %s", raw2)
	}
	// Blank key preserves saved management key while updating teamId.
	presRes := d.Dispatch(context.Background(), "saveXaiBillingConfig", rawArgs(tok, oauthID, "", "team_xyz"), tok)
	if !presRes.OK || presRes.Value != true {
		t.Fatalf("preserve key saveXaiBillingConfig failed: %+v", presRes)
	}
	res3 := d.Dispatch(context.Background(), "getXaiAccounts", rawArgs(tok), tok)
	raw3, _ := res3.Value.(string)
	if !strings.Contains(raw3, `"hasManagementKey":true`) || !strings.Contains(raw3, `"teamId":"team_xyz"`) {
		t.Fatalf("expected preserved key with updated teamId: %s", raw3)
	}
	// Both blank clears billing config.
	clrRes := d.Dispatch(context.Background(), "saveXaiBillingConfig", rawArgs(tok, oauthID, "", ""), tok)
	if !clrRes.OK || clrRes.Value != true {
		t.Fatalf("clear saveXaiBillingConfig failed: %+v", clrRes)
	}
	res4 := d.Dispatch(context.Background(), "getXaiAccounts", rawArgs(tok), tok)
	raw4, _ := res4.Value.(string)
	if !strings.Contains(raw4, `"hasManagementKey":false`) || strings.Contains(raw4, `"team_xyz"`) {
		t.Fatalf("expected cleared billing config: %s", raw4)
	}
}

func TestCommandCodePlanIDExposedInAccountsStatus(t *testing.T) {
	d, _, _, _, _, _, _, _ := setupTestDispatcher(t)
	tok := d.BridgeToken()
	if !d.saveCommandCodeAccount(byok.CommandCodeCredentials{
		APIKey:   "cc-plan-key-1",
		UserID:   "u_plan_1",
		UserName: "alice@example.com",
		PlanID:   "individual-goat",
	}) {
		t.Fatalf("saveCommandCodeAccount failed")
	}
	res := d.Dispatch(context.Background(), "getCommandCodeAccounts", rawArgs(tok), tok)
	if !res.OK || res.ReturnKind != "json" {
		t.Fatalf("getCommandCodeAccounts failed: %+v", res)
	}
	raw, _ := res.Value.(string)
	if strings.Contains(raw, "cc-plan-key-1") {
		t.Fatalf("getCommandCodeAccounts leaked apiKey: %s", raw)
	}
	if !strings.Contains(raw, `"planId":"individual-goat"`) {
		t.Fatalf("expected planId in getCommandCodeAccounts: %s", raw)
	}
}

func TestSaveAndSwitchMultipleChatGptAccounts(t *testing.T) {
	d, _, _, _, _, _, _, _ := setupTestDispatcher(t)
	tok := d.BridgeToken()

	if !d.saveChatGptAccount(byok.ChatGptCredentials{
		AuthMode:          "oauth",
		APIKey:            "oaiapp-secret-access-1",
		RefreshToken:      "chatgpt-secret-refresh-1",
		OAuthClientID:     "oaiapp_client_1",
		Email:             "alice@example.com",
		UserID:            "user_chatgpt_1",
		UserName:          "Alice",
		PlanType:          "plus",
		EarliestRefreshAt: 1800000000,
	}, nil) {
		t.Fatalf("saveChatGptAccount oauth failed")
	}
	if !d.saveChatGptAccount(byok.ChatGptCredentials{
		AuthMode: "api_key",
		APIKey:   "sk-chatgpt-secret-key-2",
		KeyName:  "work",
	}, nil) {
		t.Fatalf("saveChatGptAccount api_key failed")
	}

	cfg := d.currentAIConfig()
	profiles, _ := cfg["profiles"].([]any)
	if len(profiles) != 2 {
		t.Fatalf("expected 2 chatgpt profiles, got %d", len(profiles))
	}
	p0, _ := profiles[0].(map[string]any)
	p1, _ := profiles[1].(map[string]any)
	if p0["providerId"] != "chatgpt" || p0["chatgptAuthMode"] != "oauth" || p0["wireProtocol"] != "openai_responses" {
		t.Fatalf("unexpected oauth profile fields: %+v", p0)
	}
	if p0["chatgptEmail"] != "alice@example.com" || p0["chatgptRefreshToken"] != "chatgpt-secret-refresh-1" || p0["chatgptUserId"] != "user_chatgpt_1" {
		t.Fatalf("expected direct metadata keys on oauth profile: %+v", p0)
	}
	if p1["providerId"] != "chatgpt" || p1["chatgptAuthMode"] != "api_key" || p1["wireProtocol"] != "openai" {
		t.Fatalf("unexpected api_key profile fields: %+v", p1)
	}
	if _, nested := p0["rawJson"]; nested {
		t.Fatalf("metadata must be stored directly on profile, not under rawJson")
	}

	res := d.Dispatch(context.Background(), "getChatGptAccounts", rawArgs(tok), tok)
	if !res.OK || res.ReturnKind != "json" {
		t.Fatalf("getChatGptAccounts kind=%+v", res)
	}
	rawJSON, _ := res.Value.(string)
	if strings.Contains(rawJSON, "oaiapp-secret-access-1") ||
		strings.Contains(rawJSON, "chatgpt-secret-refresh-1") ||
		strings.Contains(rawJSON, "sk-chatgpt-secret-key-2") {
		t.Fatalf("getChatGptAccounts leaked secret: %s", rawJSON)
	}
	var parsed struct {
		OK       bool             `json:"ok"`
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatalf("unmarshal getChatGptAccounts: %v", err)
	}
	if !parsed.OK || len(parsed.Accounts) != 2 {
		t.Fatalf("expected 2 chatgpt accounts, got %+v", parsed)
	}
	oauthAcct := parsed.Accounts[0]
	if oauthAcct["authMode"] != "oauth" || oauthAcct["email"] != "alice@example.com" || oauthAcct["hasRefreshToken"] != true {
		t.Fatalf("unexpected oauth account metadata: %+v", oauthAcct)
	}
	apiKeyAcct := parsed.Accounts[1]
	if apiKeyAcct["authMode"] != "api_key" || apiKeyAcct["keyName"] != "work" || apiKeyAcct["hasRefreshToken"] != false {
		t.Fatalf("unexpected api_key account metadata: %+v", apiKeyAcct)
	}
	firstID, _ := oauthAcct["id"].(string)
	secondID, _ := apiKeyAcct["id"].(string)
	if firstID == "" || secondID == "" {
		t.Fatalf("missing chatgpt account ids: first=%q second=%q", firstID, secondID)
	}

	switchRes := d.Dispatch(context.Background(), "switchChatGptAccount", rawArgs(tok, firstID), tok)
	if !switchRes.OK || switchRes.Value != true {
		t.Fatalf("switchChatGptAccount failed: %+v", switchRes)
	}
	if d.currentAIConfig()["activeProfileId"] != firstID {
		t.Fatalf("expected activeProfileId=%s after switch", firstID)
	}

	rmRes := d.Dispatch(context.Background(), "removeChatGptAccount", rawArgs(tok, secondID), tok)
	if !rmRes.OK || rmRes.Value != true {
		t.Fatalf("removeChatGptAccount failed: %+v", rmRes)
	}
	resAfter := d.Dispatch(context.Background(), "getChatGptAccounts", rawArgs(tok), tok)
	rawAfter, _ := resAfter.Value.(string)
	var parsedAfter struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(rawAfter), &parsedAfter); err != nil {
		t.Fatalf("unmarshal getChatGptAccounts after remove: %v", err)
	}
	if len(parsedAfter.Accounts) != 1 {
		t.Fatalf("expected 1 chatgpt account after remove, got %d", len(parsedAfter.Accounts))
	}
}

func TestSaveAndSwitchMultipleClaudeAccounts(t *testing.T) {
	d, _, _, _, _, _, _, _ := setupTestDispatcher(t)
	tok := d.BridgeToken()

	if !d.saveClaudeAccount(byok.ClaudeCredentials{
		APIKey:          "sk-ant-secret-key-1",
		KeyName:         "personal",
		Email:           "alice@example.com",
		OrgID:           "org_abc123",
		AuthenticatedAt: "2026-01-01T00:00:00Z",
	}, nil) {
		t.Fatalf("saveClaudeAccount A failed")
	}
	if !d.saveClaudeAccount(byok.ClaudeCredentials{
		APIKey:  "sk-ant-secret-key-2",
		KeyName: "work",
	}, nil) {
		t.Fatalf("saveClaudeAccount B failed")
	}

	cfg := d.currentAIConfig()
	profiles, _ := cfg["profiles"].([]any)
	if len(profiles) != 2 {
		t.Fatalf("expected 2 claude profiles, got %d", len(profiles))
	}
	p0, _ := profiles[0].(map[string]any)
	if p0["providerId"] != "anthropic" || p0["wireProtocol"] != "anthropic" || p0["anthropicKeyName"] != "personal" || p0["anthropicOrgId"] != "org_abc123" {
		t.Fatalf("unexpected claude profile fields: %+v", p0)
	}
	if _, nested := p0["rawJson"]; nested {
		t.Fatalf("claude metadata must be stored directly on profile, not under rawJson")
	}

	res := d.Dispatch(context.Background(), "getClaudeAccounts", rawArgs(tok), tok)
	if !res.OK || res.ReturnKind != "json" {
		t.Fatalf("getClaudeAccounts kind=%+v", res)
	}
	rawJSON, _ := res.Value.(string)
	if strings.Contains(rawJSON, "sk-ant-secret-key-1") || strings.Contains(rawJSON, "sk-ant-secret-key-2") {
		t.Fatalf("getClaudeAccounts leaked apiKey: %s", rawJSON)
	}
	var parsed struct {
		OK           bool             `json:"ok"`
		PolicyNotice string           `json:"policyNotice"`
		Accounts     []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatalf("unmarshal getClaudeAccounts: %v", err)
	}
	if !parsed.OK || len(parsed.Accounts) != 2 || !strings.Contains(parsed.PolicyNotice, "Claude Console API key") {
		t.Fatalf("unexpected getClaudeAccounts payload: %+v", parsed)
	}
	firstID, _ := parsed.Accounts[0]["id"].(string)
	secondID, _ := parsed.Accounts[1]["id"].(string)
	if firstID == "" || secondID == "" {
		t.Fatalf("missing claude account ids: first=%q second=%q", firstID, secondID)
	}

	switchRes := d.Dispatch(context.Background(), "switchClaudeAccount", rawArgs(tok, firstID), tok)
	if !switchRes.OK || switchRes.Value != true {
		t.Fatalf("switchClaudeAccount failed: %+v", switchRes)
	}
	if d.currentAIConfig()["activeProfileId"] != firstID {
		t.Fatalf("expected activeProfileId=%s after claude switch", firstID)
	}

	rmRes := d.Dispatch(context.Background(), "removeClaudeAccount", rawArgs(tok, secondID), tok)
	if !rmRes.OK || rmRes.Value != true {
		t.Fatalf("removeClaudeAccount failed: %+v", rmRes)
	}
	resAfter := d.Dispatch(context.Background(), "getClaudeAccounts", rawArgs(tok), tok)
	rawAfter, _ := resAfter.Value.(string)
	var parsedAfter struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(rawAfter), &parsedAfter); err != nil {
		t.Fatalf("unmarshal getClaudeAccounts after remove: %v", err)
	}
	if len(parsedAfter.Accounts) != 1 {
		t.Fatalf("expected 1 claude account after remove, got %d", len(parsedAfter.Accounts))
	}
}

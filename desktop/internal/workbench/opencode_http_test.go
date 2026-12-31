package workbench

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

type mockOpenCode struct {
	baseURL    string
	authHeader string
	port       int
}

func (m *mockOpenCode) Port() int                     { return m.port }
func (m *mockOpenCode) BaseURL() string               { return m.baseURL }
func (m *mockOpenCode) AuthHeader() string            { return m.authHeader }
func (m *mockOpenCode) Start(context.Context) error   { return nil }
func (m *mockOpenCode) Stop()                         {}
func (m *mockOpenCode) Restart(context.Context) error { return nil }
func (m *mockOpenCode) StatusJSON() string            { return `{"ok":true}` }

var _ contracts.OpenCodeService = (*mockOpenCode)(nil)

type mockOpenCodeSwitcher struct {
	engine string
	oc     contracts.OpenCodeService
}

func (s *mockOpenCodeSwitcher) SwitchEngine(engineID string) error {
	s.engine = engineID
	return nil
}
func (s *mockOpenCodeSwitcher) ActiveEngine() string {
	if s.engine == "" {
		return "opencode"
	}
	return s.engine
}
func (s *mockOpenCodeSwitcher) EngineStatusJSON() string { return `{"openCode":{"running":true}}` }
func (s *mockOpenCodeSwitcher) OpenCode() contracts.OpenCodeService {
	return s.oc
}

var _ contracts.OpenCodeSwitcher = (*mockOpenCodeSwitcher)(nil)

func newOpenCodeTestServer(t *testing.T, upstream http.Handler) (*Server, *httptest.Server, *mockOpenCode) {
	t.Helper()
	webDir := t.TempDir()
	ocDir := filepath.Join(webDir, "opencode")
	if err := os.MkdirAll(ocDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "index.html"), []byte("<!doctype html><html><head></head><body>oc</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "app.js"), []byte("console.log('oc');"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "__oc_android_boot.js"), []byte("window.__OC_ANDROID_BOOTED__=true;"), 0o644); err != nil {
		t.Fatal(err)
	}
	patchDir := filepath.Join(webDir, "generated", "patches")
	if err := os.MkdirAll(patchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(patchDir, "engine_switcher.js"), []byte("window.__agEngineSwitcher={};"), 0o644); err != nil {
		t.Fatal(err)
	}

	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)

	uPort := 0
	if idx := strings.LastIndex(up.URL, ":"); idx >= 0 {
		var p int
		_, _ = fmt.Sscanf(up.URL[idx+1:], "%d", &p)
		uPort = p
	}

	tokens := &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	mockOC := &mockOpenCode{
		baseURL:    up.URL,
		authHeader: "Basic b3BlbmNvZGU6c2VjcmV0",
		port:       uPort,
	}
	srv, err := New(Options{
		Port:             0,
		WebDir:           webDir,
		Tokens:           tokens,
		OpenCode:         mockOC,
		OpenCodeSwitcher: &mockOpenCodeSwitcher{engine: "opencode"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts, mockOC
}

func TestOpenCodeStaticInjectsBootAndCookie(t *testing.T) {
	srv, ts, _ := newOpenCodeTestServer(t, http.NotFoundHandler())
	resp, err := http.Get(srv.WithBootSecret(ts.URL + "/__paragrav_opencode/"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])
	if !strings.Contains(body, "__PARAGRAV_OPENCODE_BOOT__") {
		t.Fatalf("boot injection missing: %s", body)
	}
	foundCookie := false
	for _, c := range resp.Cookies() {
		if c.Name == "paragrav_oc_token" && c.HttpOnly && len(c.Value) == 64 {
			foundCookie = true
		}
	}
	if !foundCookie {
		t.Fatalf("expected HttpOnly 64-hex paragrav_oc_token cookie, got %v", resp.Cookies())
	}
}

func TestOpenCodeAPIAuthOriginAndUpstreamForwarding(t *testing.T) {
	var sawAuth string
	srv, ts, _ := newOpenCodeTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/event" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"hello\"}\n\n"))
			if fl != nil {
				fl.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"healthy":true,"version":"0.0.1"}`))
	}))

	// 1. Missing auth -> 401
	resp, _ := http.Get(ts.URL + "/__oc_api/global/health")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Prime token via static index
	idxResp, _ := http.Get(srv.WithBootSecret(ts.URL + "/__paragrav_opencode/"))
	idxResp.Body.Close()
	var tokCookie string
	for _, c := range idxResp.Cookies() {
		if c.Name == "paragrav_oc_token" {
			tokCookie = c.Value
		}
	}
	if tokCookie == "" {
		t.Fatal("missing session cookie")
	}

	// 2. Foreign Origin -> 403
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/__oc_api/global/health", nil)
	req.Header.Set("X-Paragrav-OC-Token", tokCookie)
	req.Header.Set("Origin", "https://evil.example")
	resp2, _ := http.DefaultClient.Do(req)
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got %d", resp2.StatusCode)
	}
	resp2.Body.Close()

	// 3. Valid token -> 200 with injected Basic auth
	req3, _ := http.NewRequest(http.MethodGet, ts.URL+"/__oc_api/global/health", nil)
	req3.Header.Set("X-Paragrav-OC-Token", tokCookie)
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp3.StatusCode)
	}
	resp3.Body.Close()
	if !strings.HasPrefix(sawAuth, "Basic ") {
		t.Fatalf("expected injected Basic Authorization, got %q", sawAuth)
	}

	// 4. SSE stream forwarding
	req4, _ := http.NewRequest(http.MethodGet, ts.URL+"/__oc_api/event", nil)
	req4.Header.Set("X-Paragrav-OC-Token", tokCookie)
	resp4, err := http.DefaultClient.Do(req4)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(resp4.Body)
	sawSSE := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"hello"`) {
			sawSSE = true
			break
		}
	}
	resp4.Body.Close()
	if !sawSSE {
		t.Fatal("expected SSE event payload")
	}
}

func TestOpenCodeEngineStatusTokenGate(t *testing.T) {
	srv, ts, _ := newOpenCodeTestServer(t, http.NotFoundHandler())
	_ = srv
	resp, _ := http.Get(ts.URL + "/__paragrav_engine/status")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bridge token, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/__paragrav_engine/status", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with bridge token, got %d", resp2.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["ok"] != true {
		t.Fatalf("expected ok=true, got %v", payload)
	}
}

func TestOpenCodeEngineWorkspacesHandoffSkillsAndTraversal(t *testing.T) {
	webDir := t.TempDir()
	ocDir := filepath.Join(webDir, "opencode")
	if err := os.MkdirAll(ocDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "index.html"), []byte("<!doctype html><html><head></head><body>oc</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := &config.Paths{
		DataDir:        filepath.Join(t.TempDir(), "data"),
		HomeDir:        filepath.Join(t.TempDir(), "home"),
		WorkspaceDir:   filepath.Join(t.TempDir(), "ws"),
		MCPConfigFile:  filepath.Join(t.TempDir(), "mcp_config.json"),
		SkillsDir:      filepath.Join(t.TempDir(), "skills"),
		PluginsDir:     filepath.Join(t.TempDir(), "plugins"),
		BYOKConfigFile: filepath.Join(t.TempDir(), "byok.json"),
		ConfigDir:      filepath.Join(t.TempDir(), "cfg"),
		PrefsFile:      filepath.Join(t.TempDir(), "prefs.json"),
	}
	if err := os.MkdirAll(paths.WorkspaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prefs, err := config.LoadPrefsStore(paths.PrefsFile)
	if err != nil {
		t.Fatal(err)
	}
	tokens := &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	srv, err := New(Options{
		Port:             0,
		WebDir:           webDir,
		Paths:            paths,
		Prefs:            prefs,
		Tokens:           tokens,
		OpenCodeSwitcher: &mockOpenCodeSwitcher{engine: "opencode"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	callEngine := func(action string, body string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/__paragrav_engine/"+action, strings.NewReader(body))
		req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s request failed: %v", action, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 1. Workspaces: disallowed traversal path -> 400
	code, out := callEngine("setWorkspace", `{"path":"/../../etc"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal workspace path, got %d (%v)", code, out)
	}

	// 2. Valid subdir under WorkspaceDir -> 200
	subWS := filepath.Join(paths.WorkspaceDir, "proj1")
	code, out = callEngine("setWorkspace", `{"path":"`+subWS+`"}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("expected 200 setWorkspace inside WorkspaceDir, got %d (%v)", code, out)
	}
	code, out = callEngine("workspaces", "")
	if code != http.StatusOK || out["active"] != subWS {
		t.Fatalf("expected active workspace %q, got %d (%v)", subWS, code, out)
	}

	// 3. Rules write + read
	code, out = callEngine("writeRules", `{"content":"# Paragrav Rules\n"}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("writeRules failed: %d (%v)", code, out)
	}
	code, out = callEngine("readRules", `{}`)
	if code != http.StatusOK || out["content"] != "# Paragrav Rules\n" {
		t.Fatalf("readRules mismatch: %d (%v)", code, out)
	}

	// 4. Handoff round-trip
	code, out = callEngine("saveHandoff", `{"source":"antigravity","title":"Test","markdown":"hello handoff"}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("saveHandoff failed: %d (%v)", code, out)
	}
	code, out = callEngine("readHandoff", `{}`)
	if code != http.StatusOK || out["ok"] != true || out["markdown"] != "hello handoff" {
		t.Fatalf("readHandoff mismatch: %d (%v)", code, out)
	}

	// 5. Skills traversal rejection + valid save
	code, out = callEngine("saveSkill", `{"name":"../evil","content":"x"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal skill name, got %d (%v)", code, out)
	}
	code, out = callEngine("saveSkill", `{"name":"demo-skill","content":"# Skill"}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("saveSkill failed: %d (%v)", code, out)
	}
	code, out = callEngine("listSkills", `{}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("listSkills failed: %d (%v)", code, out)
	}
	if list, ok := out["openCodeSkills"].([]any); !ok || len(list) != 1 {
		t.Fatalf("expected 1 openCode skill, got %v", out["openCodeSkills"])
	}

	// 6. aiSummary endpoint returns non-secret summary and summaryText matches profile state
	byokCfg := map[string]any{
		"enabled":                 true,
		"activeProfileId":         "p1",
		"activeProvider":          "openai",
		"autoFailover":            true,
		"failoverCooldownSeconds": 300,
		"multiProviderMode":       false,
		"profiles": []any{
			map[string]any{
				"id":         "p1",
				"name":       "CommandCode",
				"providerId": "commandcode",
				"apiKey":     "cc-super-secret-key",
				"enabled":    true,
			},
			map[string]any{
				"id":         "p2",
				"name":       "Backup",
				"providerId": "openai",
				"apiKey":     "sk-another-secret",
				"enabled":    true,
			},
		},
	}
	byokRaw, _ := json.Marshal(byokCfg)
	if err := os.WriteFile(paths.BYOKConfigFile, byokRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	code, sumOut := callEngine("aiSummary", "{}")
	if code != http.StatusOK || sumOut["ok"] != true {
		t.Fatalf("aiSummary failed: %d (%v)", code, sumOut)
	}
	if sumOut["summaryText"] != "Active: CommandCode (2 profile(s))" {
		t.Fatalf("unexpected summaryText: %v", sumOut["summaryText"])
	}
	if sumOut["enabledCount"] != float64(2) || sumOut["totalCount"] != float64(2) {
		t.Fatalf("unexpected profile counts: %v", sumOut)
	}
	sumRaw, _ := json.Marshal(sumOut)
	if strings.Contains(string(sumRaw), "cc-super-secret-key") || strings.Contains(string(sumRaw), "apiKey") || strings.Contains(string(sumRaw), "customHeaders") {
		t.Fatalf("aiSummary leaked secrets: %s", string(sumRaw))
	}

	// 7. /__paragrav_opencode/ai_models_menu.js serves generated/patches/ai_models_menu.js
	patchesDir := filepath.Join(webDir, "generated", "patches")
	if err := os.MkdirAll(patchesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(patchesDir, "ai_models_menu.js"), []byte("window.__agOpenAiModelsModal=function(){};"), 0o644); err != nil {
		t.Fatal(err)
	}
	menuResp, err := http.Get(ts.URL + "/__paragrav_opencode/ai_models_menu.js")
	if err != nil {
		t.Fatal(err)
	}
	defer menuResp.Body.Close()
	if menuResp.StatusCode != http.StatusOK || !strings.Contains(menuResp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("expected 200 JS for ai_models_menu.js, got %d (%s)", menuResp.StatusCode, menuResp.Header.Get("Content-Type"))
	}
}

type stubDownloader struct {
	status       string
	checkCalled  bool
	uninstCalled bool
	uninstErr    error
}

func (d *stubDownloader) StatusJSON() string          { return d.status }
func (d *stubDownloader) StartAsync(string, string) bool { return true }
func (d *stubDownloader) CheckUpdateAsync() bool      { d.checkCalled = true; return true }
func (d *stubDownloader) Cancel()                     {}
func (d *stubDownloader) ImportLocal(string) (string, error) {
	return "", nil
}
func (d *stubDownloader) SyncConfigJSON() string { return `{"ok":true}` }
func (d *stubDownloader) Uninstall() error {
	d.uninstCalled = true
	return d.uninstErr
}

func TestOpenCodeAPIUsesLiveSupervisorAfterAntigravityStart(t *testing.T) {
	webDir := t.TempDir()
	ocDir := filepath.Join(webDir, "opencode")
	if err := os.MkdirAll(ocDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ocDir, "index.html"), []byte("<!doctype html><html><head></head><body>oc</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(up.Close)
	uPort := 0
	if idx := strings.LastIndex(up.URL, ":"); idx >= 0 {
		_, _ = fmt.Sscanf(up.URL[idx+1:], "%d", &uPort)
	}
	live := &mockOpenCode{baseURL: up.URL, authHeader: "Basic b3BlbmNvZGU6c2VjcmV0", port: uPort}
	sw := &mockOpenCodeSwitcher{engine: "antigravity"}

	var typedNil *mockOpenCode
	tokens := &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	srv, err := New(Options{
		Port:             0,
		WebDir:           webDir,
		Tokens:           tokens,
		OpenCode:         typedNil,
		OpenCodeSwitcher: sw,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	idxResp, err := http.Get(srv.WithBootSecret(ts.URL + "/__paragrav_opencode/"))
	if err != nil {
		t.Fatal(err)
	}
	idxResp.Body.Close()
	var tok string
	for _, c := range idxResp.Cookies() {
		if c.Name == "paragrav_oc_token" {
			tok = c.Value
		}
	}
	if tok == "" {
		t.Fatal("missing session cookie")
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/__oc_api/session", nil)
	req.Header.Set("X-Paragrav-OC-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("typed-nil supervisor should be 503, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	sw.oc = live
	sw.engine = "opencode"
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/__oc_api/session", nil)
	req2.Header.Set("X-Paragrav-OC-Token", tok)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("live supervisor after switch should proxy, got %d", resp2.StatusCode)
	}
}

func TestEngineStatusExposesDownloaderProgress(t *testing.T) {
	webDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDir, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	tokens := &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	srv, err := New(Options{
		Port:               0,
		WebDir:             webDir,
		Tokens:             tokens,
		OpenCodeDownloader: &stubDownloader{status: `{"ok":true,"state":"downloading","percent":42,"message":"Downloading OpenCode... 42%","installed":false}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/__paragrav_engine/status", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["installState"] != "downloading" {
		t.Fatalf("expected top-level installState from downloader, got %v", out)
	}
	if int(out["percent"].(float64)) != 42 {
		t.Fatalf("expected percent 42, got %v", out["percent"])
	}
}

func TestEngineDesktopParityEndpoints(t *testing.T) {
	webDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDir, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	tokens := &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	prefsPath := filepath.Join(t.TempDir(), "prefs.json")
	prefsStore, err := config.LoadPrefsStore(prefsPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = prefsStore.Update(func(p *config.DesktopPrefs) {
		p.WorkspaceRoot = `C:\work`
	})
	logFile := filepath.Join(t.TempDir(), "desktop.log")
	if err := os.WriteFile(logFile, []byte("line1\nline2-openCode-tail\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dl := &stubDownloader{status: `{"ok":true,"state":"installed","installed":true,"version":"2.6.7","binarySizeBytes":1048576,"elfKind":"PE64"}`}
	sw := &mockOpenCodeSwitcher{engine: "opencode"}
	srv, err := New(Options{
		Port:               0,
		WebDir:             webDir,
		Tokens:             tokens,
		Prefs:              prefsStore,
		Paths:              &config.Paths{DesktopLogFile: logFile},
		OpenCodeDownloader: dl,
		OpenCodeSwitcher:   sw,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	doReq := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		} else {
			rdr = strings.NewReader("")
		}
		req, _ := http.NewRequest(method, ts.URL+"/__paragrav_engine/"+path, rdr)
		req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// setAutoSync
	code, out := doReq(http.MethodPost, "setAutoSync", `{"enabled":false}`)
	if code != http.StatusOK || out["autoSyncByok"] != false {
		t.Fatalf("expected setAutoSync false, got %d %v", code, out)
	}
	if prefsStore.Get().OpenCodeAutoSyncBYOKEnabled() {
		t.Fatal("expected prefs autoSync false")
	}

	// checkUpdate
	code, out = doReq(http.MethodPost, "checkUpdate", `{}`)
	if code != http.StatusOK || out["ok"] != true || !dl.checkCalled {
		t.Fatalf("expected checkUpdate ok, got %d %v", code, out)
	}

	// uninstall rejected while opencode active
	code, out = doReq(http.MethodPost, "uninstall", `{}`)
	if code != http.StatusBadRequest || dl.uninstCalled {
		t.Fatalf("expected uninstall rejected while opencode active, got %d %v", code, out)
	}
	// uninstall succeeds when antigravity active
	sw.engine = "antigravity"
	_, _ = prefsStore.Update(func(p *config.DesktopPrefs) { p.OpenCodeBinaryPath = "C:\\old\\opencode.exe" })
	code, out = doReq(http.MethodPost, "uninstall", `{}`)
	if code != http.StatusOK || out["ok"] != true || !dl.uninstCalled {
		t.Fatalf("expected uninstall ok under antigravity, got %d %v", code, out)
	}
	if prefsStore.Get().OpenCodeBinaryPath != "" {
		t.Fatalf("expected OpenCodeBinaryPath cleared, got %q", prefsStore.Get().OpenCodeBinaryPath)
	}

	// diagnostics includes logTail
	code, out = doReq(http.MethodGet, "diagnostics", "")
	if code != http.StatusOK || !strings.Contains(fmt.Sprint(out["logTail"]), "line2-openCode-tail") {
		t.Fatalf("expected diagnostics logTail, got %d %v", code, out)
	}
}

func TestOpenCodeNativeSPAParity(t *testing.T) {
	var sawPath, sawQuery, sawAuth string
	srv, ts, _ := newOpenCodeTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path
		sawQuery = r.URL.RawQuery
		sawAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/", "/new-session":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'self'")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>OpenCode</title></head><body><div id="root"></div></body></html>`))
		case "/assets/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`console.log("oc-v2");`))
		case "/api/info":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":"2.7.0"}`))
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"ok\":true}\n\n"))
			if fl != nil {
				fl.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))

	// 1. StartURL points to root / (native OpenCode v2 SPA), not legacy /__paragrav_opencode/.
	if got := srv.StartURL(); !strings.HasSuffix(got, "/") || strings.Contains(got, "__paragrav_opencode") {
		t.Fatalf("expected StartURL to point to root /, got %q", got)
	}

	// 2. Unauthenticated root HTML request rejected with 403.
	unauthResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated /, got %d", unauthResp.StatusCode)
	}

	// 3. Boot-authenticated root HTML injects Android-parity boot payload + __oc_android_boot.js and strips ?boot=.
	resp, err := http.Get(srv.WithBootSecret(ts.URL + "/"))
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for boot /, got %d", resp.StatusCode)
	}
	if strings.Contains(sawQuery, "boot=") {
		t.Fatalf("expected boot param stripped before upstream, got query=%q", sawQuery)
	}
	if sawAuth == "" {
		t.Fatal("expected Basic Authorization header forwarded upstream")
	}
	html := string(bodyBytes)
	for _, want := range []string{
		"window.__PARAGRAV_OC_BOOT__=",
		"window.__AG_NATIVE_BRIDGE_TOKEN__=",
		`window.__AG_DESKTOP_PLATFORM__="windows"`,
		`<script src="/__oc_android_boot.js"></script>`,
		`"nativeSpa":true`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("native SPA HTML missing %q:\n%s", want, html)
		}
	}
	var ocCookie, uiCookie string
	for _, c := range resp.Cookies() {
		if c.Name == "paragrav_oc_token" && c.HttpOnly {
			ocCookie = c.Value
		}
		if c.Name == "paragrav_ui" && c.HttpOnly {
			uiCookie = c.Value
		}
	}
	if ocCookie == "" || uiCookie == "" {
		t.Fatalf("expected both paragrav_oc_token and paragrav_ui cookies, got %v", resp.Cookies())
	}

	// 4. Static assets and /__oc_android_boot.js load cleanly.
	assetResp, err := http.Get(ts.URL + "/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	assetResp.Body.Close()
	if assetResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for static /assets/app.js, got %d", assetResp.StatusCode)
	}
	bootResp, err := http.Get(ts.URL + "/__oc_android_boot.js")
	if err != nil {
		t.Fatal(err)
	}
	bootBody, _ := io.ReadAll(bootResp.Body)
	bootResp.Body.Close()
	if bootResp.StatusCode != http.StatusOK || !strings.Contains(string(bootBody), "__OC_ANDROID_BOOTED__") {
		t.Fatalf("expected /__oc_android_boot.js 200 with boot script, got %d", bootResp.StatusCode)
	}
	engResp, err := http.Get(ts.URL + "/__paragrav_opencode/engine_switcher.js")
	if err != nil {
		t.Fatal(err)
	}
	engResp.Body.Close()
	if engResp.StatusCode != http.StatusOK {
		t.Fatalf("expected /__paragrav_opencode/engine_switcher.js 200, got %d", engResp.StatusCode)
	}

	// 5. /api/info and /api/event work with session cookie and reject unauthenticated requests.
	noAuthAPI, _ := http.Get(ts.URL + "/api/info")
	noAuthAPI.Body.Close()
	if noAuthAPI.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/info, got %d", noAuthAPI.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/info", nil)
	req.AddCookie(&http.Cookie{Name: "paragrav_oc_token", Value: ocCookie})
	apiResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	apiBody, _ := io.ReadAll(apiResp.Body)
	apiResp.Body.Close()
	if apiResp.StatusCode != http.StatusOK || sawPath != "/api/info" || !strings.Contains(string(apiBody), `"2.7.0"`) {
		t.Fatalf("expected /api/info 200, got %d path=%q body=%s", apiResp.StatusCode, sawPath, string(apiBody))
	}

	sseReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/event", nil)
	sseReq.AddCookie(&http.Cookie{Name: "paragrav_oc_token", Value: ocCookie})
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	sseBody, _ := io.ReadAll(sseResp.Body)
	sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.Contains(string(sseBody), `data: {"ok":true}`) {
		t.Fatalf("expected /api/event SSE 200, got %d body=%s", sseResp.StatusCode, string(sseBody))
	}

	// 6. Parity engine actions: ready, theme, openEngineSheet, openAiModelsSheet.
	for _, tc := range []struct {
		action string
		body   string
	}{
		{"ready", `{}`},
		{"theme", `{"mode":"dark","visual":"dark"}`},
		{"openEngineSheet", `{}`},
		{"openAiModelsSheet", `{}`},
	} {
		er, _ := http.NewRequest(http.MethodPost, ts.URL+"/__paragrav_engine/"+tc.action, strings.NewReader(tc.body))
		er.Header.Set("X-Paragrav-Bridge-Token", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
		er.Header.Set("Content-Type", "application/json")
		eresp, err := http.DefaultClient.Do(er)
		if err != nil {
			t.Fatal(err)
		}
		eb, _ := io.ReadAll(eresp.Body)
		eresp.Body.Close()
		if eresp.StatusCode != http.StatusOK || !strings.Contains(string(eb), `"ok":true`) {
			t.Fatalf("expected %s ok, got %d %s", tc.action, eresp.StatusCode, string(eb))
		}
	}
}

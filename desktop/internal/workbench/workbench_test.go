package workbench

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// --- Test Fakes ---

type fakeBridge struct {
	mu           sync.Mutex
	token        string
	themeMode    string
	resolved     string
	systemTheme  string
	keepScreenOn bool
	calls        []fakeBridgeCall
	dispatchFn   func(method string, args []json.RawMessage, headerToken string) contracts.BridgeResult
}

type fakeBridgeCall struct {
	Method      string
	Args        []json.RawMessage
	HeaderToken string
}

func (f *fakeBridge) Dispatch(_ context.Context, method string, args []json.RawMessage, headerToken string) contracts.BridgeResult {
	f.mu.Lock()
	f.calls = append(f.calls, fakeBridgeCall{Method: method, Args: args, HeaderToken: headerToken})
	fn := f.dispatchFn
	f.mu.Unlock()
	if fn != nil {
		return fn(method, args, headerToken)
	}
	switch method {
	case "getTheme":
		return contracts.BridgeResult{OK: true, ReturnKind: "string", Value: f.GetResolvedTheme()}
	case "getSystemTheme":
		return contracts.BridgeResult{OK: true, ReturnKind: "string", Value: f.GetSystemTheme()}
	case "isDesktopMode":
		return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: true}
	case "isVoiceRecognitionAvailable":
		return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: false}
	case "performTouchHaptic":
		return contracts.BridgeResult{OK: true, ReturnKind: "void"}
	default:
		return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: true}
	}
}

func (f *fakeBridge) BridgeToken() string { return f.token }
func (f *fakeBridge) GetEngineConfigJSON(baseURL string, port int) string {
	b, _ := json.Marshal(map[string]any{
		"engineBaseUrl":    baseURL,
		"enginePort":       port,
		"customFromBridge": "yes",
	})
	return string(b)
}
func (f *fakeBridge) GetEndpointsJSON(baseURL string, port int) string {
	b, _ := json.Marshal(map[string]any{
		"core":       baseURL,
		"core_http":  baseURL,
		"enginePort": port,
	})
	return string(b)
}
func (f *fakeBridge) GetThemeMode() string {
	if f.themeMode == "" {
		return config.ThemeModeSystem
	}
	return f.themeMode
}
func (f *fakeBridge) GetResolvedTheme() string {
	if f.resolved == "" {
		return "dark"
	}
	return f.resolved
}
func (f *fakeBridge) GetSystemTheme() string {
	if f.systemTheme == "" {
		return "dark"
	}
	return f.systemTheme
}
func (f *fakeBridge) IsKeepScreenOn() bool      { return f.keepScreenOn }
func (f *fakeBridge) IsDesktopMode() bool       { return true }
func (f *fakeBridge) NotifySystemThemeChanged() {}

type fakeEventHub struct {
	mu   sync.Mutex
	subs map[chan contracts.BridgeEvent]struct{}
}

func newFakeEventHub() *fakeEventHub {
	return &fakeEventHub{subs: make(map[chan contracts.BridgeEvent]struct{})}
}

func (h *fakeEventHub) Publish(ev contracts.BridgeEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (h *fakeEventHub) Subscribe() (<-chan contracts.BridgeEvent, func()) {
	ch := make(chan contracts.BridgeEvent, 16)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

type fakeCore struct {
	mode        contracts.CoreMode
	ready       bool
	running     bool
	upstreamURL string
	httpsPort   int
	httpPort    int
}

func (c *fakeCore) Start(context.Context) error   { return nil }
func (c *fakeCore) Stop() error                   { return nil }
func (c *fakeCore) Restart(context.Context) error { return nil }
func (c *fakeCore) IsRunning() bool               { return c.running }
func (c *fakeCore) IsReady() bool                 { return c.ready }
func (c *fakeCore) Mode() contracts.CoreMode      { return c.mode }
func (c *fakeCore) HTTPSPort() int                { return c.httpsPort }
func (c *fakeCore) HTTPPort() int                 { return c.httpPort }
func (c *fakeCore) BackendBaseURL() string        { return c.upstreamURL }
func (c *fakeCore) UpstreamURL() string           { return c.upstreamURL }
func (c *fakeCore) RecentLogs(int) []contracts.LogEntry {
	return nil
}
func (c *fakeCore) Status() contracts.CoreStatus {
	return contracts.CoreStatus{
		Mode:           c.mode,
		Running:        c.running,
		Ready:          c.ready,
		HTTPSPort:      c.httpsPort,
		HTTPPort:       c.httpPort,
		BackendBaseURL: c.upstreamURL,
	}
}

type fakeGateway struct {
	port  int
	token string
	ready bool
}

func (g *fakeGateway) Start(context.Context) error           { return nil }
func (g *fakeGateway) Stop(context.Context) error            { return nil }
func (g *fakeGateway) IsReady() bool                         { return g.ready }
func (g *fakeGateway) Port() int                             { return g.port }
func (g *fakeGateway) GatewayToken() string                  { return g.token }
func (g *fakeGateway) GetAIConfig() map[string]any           { return nil }
func (g *fakeGateway) GetAIConfigJSON() string               { return "{}" }
func (g *fakeGateway) SaveAIConfigJSON(string) (bool, error) { return true, nil }
func (g *fakeGateway) GetAIProfileHealthJSON() string        { return "{}" }
func (g *fakeGateway) ResetAIProfileHealth(string)           {}
func (g *fakeGateway) GetAITelemetryJSON(string) string      { return "{}" }
func (g *fakeGateway) ResetAITelemetry()                     {}
func (g *fakeGateway) FetchAIModelsJSON(context.Context, string, string, string, string) string {
	return "{}"
}
func (g *fakeGateway) TestAIProfileJSON(context.Context, string, string, string, string, string) string {
	return "{}"
}
func (g *fakeGateway) SyncLocalAIProfile(string, []contracts.LocalModelSummary) error { return nil }
func (g *fakeGateway) RecentLogs(int) []contracts.LogEntry                            { return nil }
func (g *fakeGateway) RecentCommands(int) []contracts.CommandRecord                   { return nil }
func (g *fakeGateway) GetCommandByID(string) (*contracts.CommandRecord, bool)         { return nil, false }
func (g *fakeGateway) ExecCommand(context.Context, contracts.ExecRequest) contracts.CommandRecord {
	return contracts.CommandRecord{OK: true}
}

func createTestWebDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("index.html", `<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <!-- comment with <script src="./should-not-version.js"></script> -->
    <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg/%3E" />
    <link rel="stylesheet" href="./jetbox.css" />
    <script src="./generated/boot/custom-elements-guard.js"></script>
    <script src="./generated/boot/theme-bootstrap.js"></script>
    <link rel="preload" as="script" href="./generated/main.js" />
    <script>var literal = '<script src="./inline-untouched.js"></script>';</script>
  </head>
  <body>
    <div id="root"></div>
    <script defer src="./generated/main.js"></script>
  </body>
</html>`)
	mustWrite("jetbox.css", `body { color: #e3e3e3; }`)
	mustWrite("generated/boot/custom-elements-guard.js", `window.__ceGuard=1;`)
	mustWrite("generated/boot/theme-bootstrap.js", `window.__tb=1;`)
	mustWrite("generated/patches/startup_ready.js", `window.__sr=1;`)
	mustWrite("generated/main.js", `console.log("paragrav-main");`)
	return dir
}

// --- Tests ---

func TestHTMLInjectionOrderAndBootConfig(t *testing.T) {
	webDir := createTestWebDir(t)
	dataDir := t.TempDir()
	paths, err := config.ResolvePaths(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	tokens := &config.SessionTokens{
		BridgeToken:  "bridge-tok-0123456789abcdef0123456789abcdef",
		GatewayToken: "gw-tok-secret",
		CSRFToken:    "11111111-2222-4333-8444-555555555555",
	}
	bridge := &fakeBridge{
		token:        tokens.BridgeToken,
		themeMode:    "system",
		resolved:     "dark",
		systemTheme:  "dark",
		keepScreenOn: true,
	}

	srv, err := New(Options{
		Port:   0,
		WebDir: webDir,
		Paths:  paths,
		Tokens: tokens,
		Bridge: bridge,
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	resp, err := http.Get(srv.NativeStartURL())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}

	// Verify csrfToken & csrf_token cookies.
	cookieMap := make(map[string]string)
	for _, c := range resp.Cookies() {
		cookieMap[c.Name] = c.Value
	}
	if cookieMap["csrfToken"] != tokens.CSRFToken || cookieMap["csrf_token"] != tokens.CSRFToken {
		t.Fatalf("CSRF cookies = %+v, want %q for both", cookieMap, tokens.CSRFToken)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	html := string(raw)

	// CRITICAL ORDER assertions:
	// CSP -> inline boot script -> desktop-bridge.js -> startup_ready.js -> desktop-ergonomics -> theme-bootstrap.js
	idxCSP := strings.Index(html, `http-equiv="Content-Security-Policy"`)
	idxBoot := strings.Index(html, `window.__APP_CONFIG__=`)
	idxBridge := strings.Index(html, `/__paragrav_assets/desktop-bridge.js?v=`)
	idxStartup := strings.Index(html, `./generated/patches/startup_ready.js?v=`)
	idxErgCSS := strings.Index(html, `/__paragrav_assets/desktop-ergonomics.css?v=`)
	idxErgJS := strings.Index(html, `/__paragrav_assets/desktop-ergonomics.js?v=`)
	idxThemeBoot := strings.Index(html, `./generated/boot/theme-bootstrap.js?v=`)

	for name, pos := range map[string]int{
		"CSP":             idxCSP,
		"boot":            idxBoot,
		"desktop-bridge":  idxBridge,
		"startup_ready":   idxStartup,
		"ergonomics.css":  idxErgCSS,
		"ergonomics.js":   idxErgJS,
		"theme-bootstrap": idxThemeBoot,
	} {
		if pos < 0 {
			t.Fatalf("missing %s in injected HTML", name)
		}
	}
	if !(idxCSP < idxBoot && idxBoot < idxBridge && idxBridge < idxStartup && idxStartup < idxErgCSS && idxErgCSS < idxErgJS && idxErgJS < idxThemeBoot) {
		t.Fatalf("injection order violated: csp=%d boot=%d bridge=%d startup=%d ergCss=%d ergJs=%d themeBoot=%d",
			idxCSP, idxBoot, idxBridge, idxStartup, idxErgCSS, idxErgJS, idxThemeBoot)
	}

	// Verify CSP permits ws://127.0.0.1:<uiPort>.
	wantWS := fmt.Sprintf("ws://127.0.0.1:%d", srv.Port())
	if !strings.Contains(html, wantWS) {
		t.Fatalf("CSP missing %q", wantWS)
	}

	// Verify all required boot globals.
	for _, needle := range []string{
		`window.__AG_CSRF__="` + tokens.CSRFToken + `"`,
		`window.__AG_HOST_THEME__="system"`,
		`window.__AG_RESOLVED_THEME__="dark"`,
		`window.__AG_SYSTEM_THEME__="dark"`,
		`window.__AG_NATIVE_BRIDGE_TOKEN__="` + tokens.BridgeToken + `"`,
		`window.__AG_TOUCH_HAPTICS_ENABLED__=false`,
		`window.__AG_KEEP_SCREEN_ON__=true`,
		`window.__AG_DESKTOP_PLATFORM__="windows"`,
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("injected HTML missing %s", needle)
		}
	}

	// Extract and verify window.__APP_CONFIG__ Windows paths and engineBaseUrl.
	cfgRe := regexp.MustCompile(`window\.__APP_CONFIG__=(\{.*?\});window\.__AG_ENDPOINTS__=(\{.*?\});`)
	m := cfgRe.FindStringSubmatch(html)
	if len(m) != 3 {
		t.Fatalf("could not extract __APP_CONFIG__ / __AG_ENDPOINTS__ JSON")
	}
	var appCfg map[string]any
	if err := json.Unmarshal([]byte(m[1]), &appCfg); err != nil {
		t.Fatalf("unmarshal __APP_CONFIG__: %v", err)
	}
	if appCfg["engineBaseUrl"] != srv.BaseURL() {
		t.Errorf("engineBaseUrl = %v, want %q", appCfg["engineBaseUrl"], srv.BaseURL())
	}
	if int(appCfg["enginePort"].(float64)) != srv.Port() {
		t.Errorf("enginePort = %v, want %d", appCfg["enginePort"], srv.Port())
	}
	if appCfg["csrfToken"] != tokens.CSRFToken {
		t.Errorf("csrfToken = %v, want %q", appCfg["csrfToken"], tokens.CSRFToken)
	}
	if appCfg["workspaceRoot"] != paths.WorkspaceDir {
		t.Errorf("workspaceRoot = %v, want %q", appCfg["workspaceRoot"], paths.WorkspaceDir)
	}
	if appCfg["home"] != paths.HomeDir {
		t.Errorf("home = %v, want %q", appCfg["home"], paths.HomeDir)
	}
	if appCfg["filesDir"] != paths.DataDir {
		t.Errorf("filesDir = %v, want %q", appCfg["filesDir"], paths.DataDir)
	}
	if appCfg["appDataDir"] != paths.AppDataDir {
		t.Errorf("appDataDir = %v, want %q", appCfg["appDataDir"], paths.AppDataDir)
	}
	if appCfg["tmpDir"] != paths.TmpDir {
		t.Errorf("tmpDir = %v, want %q", appCfg["tmpDir"], paths.TmpDir)
	}

	var endpoints map[string]any
	if err := json.Unmarshal([]byte(m[2]), &endpoints); err != nil {
		t.Fatalf("unmarshal __AG_ENDPOINTS__: %v", err)
	}
	if endpoints["core"] != srv.BaseURL() || endpoints["core_http"] != srv.BaseURL() || int(endpoints["enginePort"].(float64)) != srv.Port() {
		t.Errorf("unexpected __AG_ENDPOINTS__: %+v", endpoints)
	}

	// Verify HTML comments and inline script bodies were NOT mutated.
	if !strings.Contains(html, `<!-- comment with <script src="./should-not-version.js"></script> -->`) {
		t.Errorf("HTML comment was mutated")
	}
	if !strings.Contains(html, `'<script src="./inline-untouched.js"></script>'`) {
		t.Errorf("inline script string literal was mutated")
	}
	if !strings.Contains(html, `./jetbox.css?v=`) {
		t.Errorf("jetbox.css missing version query param")
	}
}

func TestStaticAssetsAndPathTraversal(t *testing.T) {
	webDir := createTestWebDir(t)
	srv, err := New(Options{
		Port:   0,
		WebDir: webDir,
		Bridge: &fakeBridge{token: "tok"},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Versioned static asset -> immutable + ETag + 304 support.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/jetbox.css?v=1-abcdef123456", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /jetbox.css status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != cacheControlImmutable {
		t.Errorf("Cache-Control = %q, want %q", got, cacheControlImmutable)
	}
	if got := rec.Header().Get("ETag"); got != `"1-abcdef123456"` {
		t.Errorf("ETag = %q, want %q", got, `"1-abcdef123456"`)
	}

	// Conditional ETag -> 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/jetbox.css?v=1-abcdef123456", nil)
	req304.Header.Set("If-None-Match", `"1-abcdef123456"`)
	rec304 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", rec304.Code)
	}

	// Embedded desktop assets.
	for _, tc := range []struct {
		path string
		mime string
	}{
		{"/__paragrav_assets/desktop-bridge.js?v=abc123", "application/javascript"},
		{"/__paragrav_assets/desktop-ergonomics.css?v=abc123", "text/css"},
		{"/__paragrav_assets/desktop-ergonomics.js?v=abc123", "application/javascript"},
		{"/__paragrav_assets/paragrav.ico", "image/x-icon"},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259"+tc.path, nil)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, w.Code)
		}
		if !strings.Contains(w.Header().Get("Content-Type"), tc.mime) {
			t.Errorf("GET %s Content-Type = %q, want %q", tc.path, w.Header().Get("Content-Type"), tc.mime)
		}
	}

	// Path traversal attempt must NOT serve files outside WebDir (falls through to Core -> 503 when Core nil).
	travReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/../secret.txt", nil)
	travRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(travRec, travReq)
	if travRec.Code == http.StatusOK {
		t.Fatalf("traversal request unexpectedly succeeded with 200")
	}
}

func TestBridgeEndpointAuthAndDispatch(t *testing.T) {
	const tok = "secret-bridge-token-abcdef"
	bridge := &fakeBridge{
		token:       tok,
		resolved:    "light",
		systemTheme: "dark",
	}
	srv, err := New(Options{
		Port:   45259,
		Bridge: bridge,
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. All 5 no-token getters work without X-Paragrav-Bridge-Token.
	for _, method := range []string{"getTheme", "getSystemTheme", "isDesktopMode", "isVoiceRecognitionAvailable", "performTouchHaptic"} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/"+method, strings.NewReader(`{"args":[]}`))
		req.Header.Set("Origin", "http://127.0.0.1:45259")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("no-token getter %s status = %d, want 200 (body=%s)", method, rec.Code, rec.Body.String())
		}
	}

	// 2. Cross-origin evil Origin is rejected with 403 even with valid token.
	evilReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/setTheme", strings.NewReader(`{"args":["`+tok+`","dark"]}`))
	evilReq.Header.Set("Origin", "https://evil.example")
	evilReq.Header.Set("X-Paragrav-Bridge-Token", tok)
	evilRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("evil Origin status = %d, want 403", evilRec.Code)
	}

	// 3. Unauthorized token-gated calls return 401 with exact Android fallback Value and do NOT invoke Dispatch.
	beforeCalls := len(bridge.calls)
	unauthCases := []struct {
		method    string
		wantValue any
	}{
		{"setTheme", false},
		{"getAiConfig", "{}"},
		{"readClipboard", ""},
		{"getGoogleAccounts", unauthorizedJSON},
		{"resumeOrAddGoogleAccount", unauthorizedSwitchJSON},
	}
	for _, tc := range unauthCases {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/"+tc.method, strings.NewReader(`{"args":["wrong"]}`))
		req.Header.Set("Origin", "http://127.0.0.1:45259")
		req.Header.Set("X-Paragrav-Bridge-Token", "wrong")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s bad token status = %d, want 401", tc.method, rec.Code)
		}
		var res contracts.BridgeResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("%s unmarshal 401 body: %v", tc.method, err)
		}
		if res.OK {
			t.Errorf("%s expected ok=false", tc.method)
		}
		if res.Value != tc.wantValue {
			t.Errorf("%s unauth value = %#v, want %#v", tc.method, res.Value, tc.wantValue)
		}
	}
	if len(bridge.calls) != beforeCalls {
		t.Fatalf("unauthorized calls invoked BridgeDispatcher (%d extra calls)", len(bridge.calls)-beforeCalls)
	}

	// 4. Valid token dispatches with exact args and headerToken.
	bridge.dispatchFn = func(method string, args []json.RawMessage, headerToken string) contracts.BridgeResult {
		if method != "setThemeByUser" || headerToken != tok || len(args) != 2 {
			t.Errorf("unexpected dispatch: method=%s tok=%s args=%d", method, headerToken, len(args))
		}
		return contracts.BridgeResult{OK: true, StatusCode: http.StatusOK, ReturnKind: "bool", Value: true}
	}
	okReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/setThemeByUser", strings.NewReader(`{"args":["`+tok+`","light"]}`))
	okReq.Header.Set("Origin", "http://127.0.0.1:45259")
	okReq.Header.Set("X-Paragrav-Bridge-Token", tok)
	okRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("authorized call status = %d, want 200", okRec.Code)
	}
	var okRes contracts.BridgeResult
	if err := json.Unmarshal(okRec.Body.Bytes(), &okRes); err != nil {
		t.Fatal(err)
	}
	if !okRes.OK || okRes.Value != true {
		t.Fatalf("unexpected authorized result: %+v", okRes)
	}
}

func TestEventsSSEStreamDelivery(t *testing.T) {
	const tok = "sse-secret-token-999"
	hub := newFakeEventHub()
	srv, err := New(Options{
		Port:   0,
		Bridge: &fakeBridge{token: tok},
		Events: hub,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	// Missing token -> 401.
	badResp, err := http.Get(srv.BaseURL() + "/__paragrav_events")
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /__paragrav_events without token = %d, want 401", badResp.StatusCode)
	}

	// Authorized SSE stream receives live events.
	reqCtx, reqCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer reqCancel()
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.BaseURL()+"/__paragrav_events?token="+tok, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("SSE Content-Type = %q", ct)
	}

	reader := bufio.NewReader(resp.Body)
	// First line should be ": connected".
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read initial SSE line: %v", err)
	}
	if !strings.HasPrefix(line, ": connected") {
		t.Fatalf("first SSE line = %q, want : connected", line)
	}
	_, _ = reader.ReadString('\n') // blank separator

	// Publish two events and verify live SSE delivery.
	wantEvents := []contracts.BridgeEvent{
		{Callback: "__onDirectoryPicked", Args: []any{`C:\Users\Dev\Project`}},
		{Callback: "__agOnSystemThemeChanged", Args: []any{"light"}},
	}
	for _, ev := range wantEvents {
		hub.Publish(ev)
		dataLine, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE event %s: %v", ev.Callback, err)
		}
		_, _ = reader.ReadString('\n')
		if !strings.HasPrefix(dataLine, "data: ") {
			t.Fatalf("unexpected SSE frame: %q", dataLine)
		}
		var got contracts.BridgeEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(dataLine), "data: ")), &got); err != nil {
			t.Fatalf("unmarshal SSE data: %v", err)
		}
		if got.Callback != ev.Callback || len(got.Args) != 1 || got.Args[0] != ev.Args[0] {
			t.Fatalf("got event %+v, want %+v", got, ev)
		}
	}
}

func TestCoreReverseProxyAndStreaming(t *testing.T) {
	const csrf = "csrf-proxy-test-uuid"
	chunk1Sent := make(chan struct{})
	allowChunk2 := make(chan struct{})
	mockWriteErr := make(chan error, 1)
	chunk2Done := make(chan struct{})

	// Mock loopback HTTPS Core server with self-signed cert.
	mockCore := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/exa.language_server_pb.LanguageServerService/StreamTest" {
			if r.Header.Get("x-codeium-csrf-token") != csrf {
				http.Error(w, "missing csrf", http.StatusForbidden)
				return
			}
			if r.Header.Get("Connect-Protocol-Version") != "1" {
				http.Error(w, "missing connect header", http.StatusBadRequest)
				return
			}
			if !strings.HasPrefix(r.Header.Get("Origin"), "https://127.0.0.1:") {
				http.Error(w, "bad origin "+r.Header.Get("Origin"), http.StatusForbidden)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			if _, err := w.Write([]byte("chunk-1\n")); err != nil {
				mockWriteErr <- err
				return
			}
			flusher.Flush()
			close(chunk1Sent)
			<-allowChunk2
			if _, err := w.Write([]byte("chunk-2\n")); err != nil {
				mockWriteErr <- err
				return
			}
			flusher.Flush()
			close(chunk2Done)
			return
		}
		http.NotFound(w, r)
	}))
	defer mockCore.Close()

	srv, err := New(Options{
		Port:   0,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{CSRFToken: csrf, BridgeToken: "btok"},
		Core: &fakeCore{
			mode:        contracts.CoreModeReal,
			running:     true,
			ready:       true,
			upstreamURL: mockCore.URL,
		},
		Bridge: &fakeBridge{token: "btok"},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/exa.language_server_pb.LanguageServerService/StreamTest", strings.NewReader(`{}`))
	req.Header.Set("Origin", srv.BaseURL())
	req.Header.Set("Connect-Protocol-Version", "1")
	req.AddCookie(&http.Cookie{Name: uiSessionCookieName, Value: srv.UISessionCookieValue()})
	client := &http.Client{}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("proxy status = %d, want 200 (body=%s)", resp.StatusCode, string(body))
	}

	// Verify streaming flush: chunk-1 must arrive BEFORE chunk-2 is released!
	br := bufio.NewReader(resp.Body)
	line1, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read chunk 1: %v", err)
	}
	if line1 != "chunk-1\n" {
		t.Fatalf("chunk 1 = %q, want %q", line1, "chunk-1\n")
	}
	<-chunk1Sent
	close(allowChunk2)

	line2, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read chunk 2: %v", err)
	}
	if line2 != "chunk-2\n" {
		t.Fatalf("chunk 2 = %q, want %q", line2, "chunk-2\n")
	}
	<-chunk2Done
	select {
	case werr := <-mockWriteErr:
		t.Fatalf("mock core write error: %v", werr)
	default:
	}
}

func computeWebSocketAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

func TestWebSocketUpgradeTunnel(t *testing.T) {
	const csrf = "ws-csrf-token-42"

	// Mock upstream WebSocket echo server over loopback TLS (self-signed cert).
	upstreamWS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connect-websocket" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Codeium-Csrf-Token") != csrf || r.URL.Query().Get("csrf_token") != csrf {
			http.Error(w, "bad csrf", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Sec-WebSocket-Protocol") != "connect-ws" {
			http.Error(w, "missing subprotocol", http.StatusBadRequest)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Origin"), "https://127.0.0.1:") {
			http.Error(w, "origin not rewritten: "+r.Header.Get("Origin"), http.StatusForbidden)
			return
		}
		if !strings.Contains(r.Header.Get("Cookie"), "session=abc") {
			http.Error(w, "cookie not forwarded", http.StatusBadRequest)
			return
		}

		accept := computeWebSocketAccept(r.Header.Get("Sec-WebSocket-Key"))
		hj := w.(http.Hijacker)
		conn, brw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()

		// Send 101 + an immediate initial banner frame in the same write to test
		// buffered-byte draining after http.ReadResponse!
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + accept + "\r\n" +
			"Sec-WebSocket-Protocol: connect-ws\r\n\r\n" +
			"HELLO-BANNER\n")
		_ = brw.Flush()

		// Echo subsequent lines back until EOF.
		for {
			line, rErr := brw.ReadString('\n')
			if rErr != nil {
				return
			}
			_, _ = brw.WriteString("ECHO:" + line)
			if fErr := brw.Flush(); fErr != nil {
				return
			}
		}
	}))
	defer upstreamWS.Close()

	srv, err := New(Options{
		Port:   0,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{CSRFToken: csrf, BridgeToken: "btok"},
		Core: &fakeCore{
			mode:        contracts.CoreModeReal,
			running:     true,
			ready:       true,
			upstreamURL: upstreamWS.URL,
		},
		Bridge: &fakeBridge{token: "btok"},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", srv.Port()), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	wsKey := "dGhlIHNhbXBsZSBub25jZQ=="
	rawReq := fmt.Sprintf("GET /connect-websocket HTTP/1.1\r\n"+
		"Host: 127.0.0.1:%d\r\n"+
		"Origin: http://127.0.0.1:%d\r\n"+
		"Upgrade: websocket\r\n"+
		"Connection: Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\n"+
		"Sec-WebSocket-Version: 13\r\n"+
		"Sec-WebSocket-Protocol: connect-ws\r\n"+
		"Cookie: session=abc; paragrav_ui=%s\r\n\r\n", srv.Port(), srv.Port(), wsKey, srv.UISessionCookieValue())
	if _, err := conn.Write([]byte(rawReq)); err != nil {
		t.Fatal(err)
	}

	br := bufio.NewReader(conn)
	upResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read 101 response: %v", err)
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(upResp.Body)
		t.Fatalf("WS upgrade status = %d, want 101 (body=%s)", upResp.StatusCode, string(body))
	}
	if got := upResp.Header.Get("Sec-WebSocket-Accept"); got != computeWebSocketAccept(wsKey) {
		t.Fatalf("Sec-WebSocket-Accept = %q, want %q", got, computeWebSocketAccept(wsKey))
	}
	if got := upResp.Header.Get("Sec-WebSocket-Protocol"); got != "connect-ws" {
		t.Fatalf("Sec-WebSocket-Protocol = %q, want connect-ws", got)
	}

	// Verify initial banner delivered cleanly.
	banner, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read WS banner: %v", err)
	}
	if banner != "HELLO-BANNER\n" {
		t.Fatalf("banner = %q, want HELLO-BANNER\\n", banner)
	}

	// Verify bidirectional echo over hijacked tunnel.
	if _, err := conn.Write([]byte("ping-paragrav\n")); err != nil {
		t.Fatal(err)
	}
	reply, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read WS echo: %v", err)
	}
	if reply != "ECHO:ping-paragrav\n" {
		t.Fatalf("echo = %q, want ECHO:ping-paragrav\\n", reply)
	}
}

func TestStandaloneModeHealthGatewayAndSidecarProxies(t *testing.T) {
	const bridgeTok = "standalone-bridge-token"
	const gwTok = "super-secret-gateway-token"

	// Mock System & AI Gateway verifying server-side X-Agy-Gateway-Token injection
	// and Origin stripping.
	mockGW := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			http.Error(w, "origin not stripped", http.StatusForbidden)
			return
		}
		if r.Header.Get("X-Paragrav-Bridge-Token") != "" {
			http.Error(w, "bridge token leaked to gateway", http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Agy-Gateway-Token") != gwTok {
			http.Error(w, "missing gateway token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			writeJSON(w, http.StatusOK, map[string]any{
				"data": []map[string]any{{"id": "gpt-4o-mini"}},
			})
		case "/gateway":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["command"] != "exec" {
				http.Error(w, "expected command=exec", http.StatusBadRequest)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":        true,
				"exit_code": 0,
				"stdout":    "PowerShell OK",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGW.Close()
	gwURL, _ := url.Parse(mockGW.URL)
	var gwPort int
	_, _ = fmt.Sscanf(gwURL.Port(), "%d", &gwPort)

	// Mock Loopback Sidecar requiring ?token= / X-Sidecar-Token initially, issuing
	// Set-Cookie, and requiring Cookie on follow-up subresource request.
	const sidecarTok = "sidecar-tok-xyz"
	mockSidecar, scPort := newNonReservedSidecarServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.URL.Query().Get("token") != sidecarTok || r.Header.Get("X-Sidecar-Token") != sidecarTok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sc_sess", Value: "valid123", Path: "/", SameSite: http.SameSiteStrictMode})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body>Sidecar OK</body></html>"))
		case "/app.js":
			if !strings.Contains(r.Header.Get("Cookie"), "sc_sess=valid123") {
				http.Error(w, "missing session cookie", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte("console.log('sidecar-app');"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSidecar.Close()

	webDir := createTestWebDir(t)
	srv, err := New(Options{
		Port:            0,
		WebDir:          webDir,
		ForceStandalone: true,
		Ports: config.PortPlan{
			CorePort:    config.DefaultCorePort,
			GatewayPort: gwPort,
			LocalAIPort: config.DefaultLocalAIPort,
		},
		Tokens:  &config.SessionTokens{BridgeToken: bridgeTok, GatewayToken: gwTok, CSRFToken: "standalone-csrf"},
		Core:    &fakeCore{mode: contracts.CoreModeStandalone},
		Gateway: &fakeGateway{port: gwPort, token: gwTok, ready: true},
		Bridge:  &fakeBridge{token: bridgeTok, themeMode: "dark", resolved: "dark", systemTheme: "dark"},
		Events:  newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	// 1. StartURL() points to Standalone UI when ForceStandalone=true.
	if !strings.Contains(srv.StartURL(), "/__paragrav_standalone") || !strings.Contains(srv.StartURL(), "useWebSocket=false") {
		t.Fatalf("StartURL() = %q, want /__paragrav_standalone with useWebSocket=false", srv.StartURL())
	}

	// 2. GET / automatically serves Standalone UI with boot injection and bridge script.
	rootResp, err := http.Get(srv.NativeStartURL())
	if err != nil {
		t.Fatal(err)
	}
	rootBody, _ := io.ReadAll(rootResp.Body)
	rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / standalone status = %d", rootResp.StatusCode)
	}
	rootStr := string(rootBody)
	for _, needle := range []string{
		"Paragrav Desktop — Standalone",
		"/__paragrav_assets/desktop-bridge.js?v=",
		`window.__AG_NATIVE_BRIDGE_TOKEN__="` + bridgeTok + `"`,
		"agy-keep-screen-on-row",
	} {
		if !strings.Contains(rootStr, needle) {
			t.Errorf("standalone HTML missing %q", needle)
		}
	}
	// Gateway token must NEVER be leaked into HTML!
	if strings.Contains(rootStr, gwTok) {
		t.Fatalf("CRITICAL: gateway token leaked into standalone HTML!")
	}

	// 3. GET /__paragrav_health redacts webDir unauthenticated and returns full payload authenticated.
	hRespUnauth, err := http.Get(srv.BaseURL() + "/__paragrav_health")
	if err != nil {
		t.Fatal(err)
	}
	var healthUnauth HealthResponse
	if err := json.NewDecoder(hRespUnauth.Body).Decode(&healthUnauth); err != nil {
		t.Fatal(err)
	}
	hRespUnauth.Body.Close()
	if !healthUnauth.Ready || healthUnauth.WebDir != "" || healthUnauth.LastNotification != nil {
		t.Fatalf("expected unauthenticated health redaction, got: %+v", healthUnauth)
	}

	hReqAuth, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/__paragrav_health", nil)
	hReqAuth.Header.Set("X-Paragrav-Bridge-Token", bridgeTok)
	hResp, err := http.DefaultClient.Do(hReqAuth)
	if err != nil {
		t.Fatal(err)
	}
	var health HealthResponse
	if err := json.NewDecoder(hResp.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	hResp.Body.Close()
	if !health.Ready || health.Mode != contracts.CoreModeStandalone || health.GatewayPort != gwPort || health.Theme != "dark" || health.WebDir != webDir {
		t.Fatalf("unexpected health payload: %+v", health)
	}

	// 4. /__paragrav_ai/v1/models requires bridge token and injects gateway token server-side.
	aiReqNoTok, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/__paragrav_ai/v1/models", nil)
	aiRespNoTok, err := http.DefaultClient.Do(aiReqNoTok)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, aiRespNoTok.Body)
	aiRespNoTok.Body.Close()
	if aiRespNoTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/__paragrav_ai without token = %d, want 401", aiRespNoTok.StatusCode)
	}

	aiReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/__paragrav_ai/v1/models", nil)
	aiReq.Header.Set("Origin", srv.BaseURL())
	aiReq.Header.Set("X-Paragrav-Bridge-Token", bridgeTok)
	aiResp, err := http.DefaultClient.Do(aiReq)
	if err != nil {
		t.Fatal(err)
	}
	aiBody, _ := io.ReadAll(aiResp.Body)
	aiResp.Body.Close()
	if aiResp.StatusCode != http.StatusOK || !strings.Contains(string(aiBody), "gpt-4o-mini") {
		t.Fatalf("/__paragrav_ai/v1/models = %d body=%s", aiResp.StatusCode, string(aiBody))
	}

	// 5. POST /__paragrav_sys/exec wraps ExecRequest and injects gateway token.
	execReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/__paragrav_sys/exec", strings.NewReader(`{"cmd":"echo hi","shell":"powershell"}`))
	execReq.Header.Set("Origin", srv.BaseURL())
	execReq.Header.Set("X-Paragrav-Bridge-Token", bridgeTok)
	execResp, err := http.DefaultClient.Do(execReq)
	if err != nil {
		t.Fatal(err)
	}
	execBody, _ := io.ReadAll(execResp.Body)
	execResp.Body.Close()
	if execResp.StatusCode != http.StatusOK || !strings.Contains(string(execBody), "PowerShell OK") {
		t.Fatalf("/__paragrav_sys/exec = %d body=%s", execResp.StatusCode, string(execBody))
	}

	// 6. Sidecar proxy: rejects reserved ports, rejects unregistered without token, captures & replays Set-Cookie.
	resPortResp, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/?token=x", srv.BaseURL(), config.DefaultGatewayPort))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resPortResp.Body)
	resPortResp.Body.Close()
	if resPortResp.StatusCode != http.StatusForbidden {
		t.Fatalf("sidecar reserved port status = %d, want 403", resPortResp.StatusCode)
	}

	unregResp, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/app.js", srv.BaseURL(), scPort))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, unregResp.Body)
	unregResp.Body.Close()
	if unregResp.StatusCode != http.StatusForbidden {
		t.Fatalf("unregistered sidecar port without token = %d, want 403", unregResp.StatusCode)
	}

	scSecret, err := srv.registerSidecar(scPort, sidecarTok)
	if err != nil {
		t.Fatalf("register sidecar: %v", err)
	}

	scDocResp, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/?token=%s&ag_wb=%s", srv.BaseURL(), scPort, sidecarTok, scSecret))
	if err != nil {
		t.Fatal(err)
	}
	scDocBody, _ := io.ReadAll(scDocResp.Body)
	scDocResp.Body.Close()
	if scDocResp.StatusCode != http.StatusOK || !strings.Contains(string(scDocBody), "Sidecar OK") {
		t.Fatalf("sidecar doc = %d body=%s", scDocResp.StatusCode, string(scDocBody))
	}
	if scDocResp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("sidecar Set-Cookie should be stripped from browser response")
	}
	if !strings.Contains(scDocResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("sidecar HTML missing sandbox CSP: %q", scDocResp.Header.Get("Content-Security-Policy"))
	}

	// Follow-up subresource request WITHOUT ?token= still needs the per-port secret
	// and replays the captured sidecar Cookie automatically.
	scSubResp, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/app.js?ag_wb=%s", srv.BaseURL(), scPort, scSecret))
	if err != nil {
		t.Fatal(err)
	}
	scSubBody, _ := io.ReadAll(scSubResp.Body)
	scSubResp.Body.Close()
	if scSubResp.StatusCode != http.StatusOK || !strings.Contains(string(scSubBody), "sidecar-app") {
		t.Fatalf("sidecar subresource = %d body=%s", scSubResp.StatusCode, string(scSubBody))
	}
}

func TestRealRepoWebIndexInjection(t *testing.T) {
	realWebDir, err := config.ResolveWebDir("")
	if err != nil {
		t.Skipf("repo web/ not found: %v", err)
	}
	srv, err := New(Options{
		Port:   45259,
		WebDir: realWebDir,
		Tokens: &config.SessionTokens{BridgeToken: "real-btok", CSRFToken: "real-csrf"},
		Bridge: &fakeBridge{token: "real-btok"},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, srv.WithBootSecret("http://127.0.0.1:45259/"), nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / on real web/ status = %d", rec.Code)
	}
	html := rec.Body.String()
	bridgeIdx := strings.Index(html, `/__paragrav_assets/desktop-bridge.js?v=`)
	themeIdx := strings.Index(html, `./generated/boot/theme-bootstrap.js?v=`)
	if bridgeIdx < 0 || themeIdx < 0 || bridgeIdx >= themeIdx {
		t.Fatalf("real web/index.html order failed: bridgeIdx=%d themeIdx=%d", bridgeIdx, themeIdx)
	}
	if !strings.Contains(html, `./generated/main.js?v=`) {
		t.Errorf("real web/index.html missing versioned main.js")
	}
	if !strings.Contains(html, `"userHome":`) {
		t.Errorf("real web/index.html missing userHome in window.__APP_CONFIG__")
	}

	// Verify real web/generated/main.js is transformed in-memory so UL() touchInput
	// evaluates false on Windows Desktop without modifying web/ on disk!
	mainReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/generated/main.js?v=real-test", nil)
	mainRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mainRec, mainReq)
	if mainRec.Code != http.StatusOK {
		t.Fatalf("GET /generated/main.js status = %d, want 200", mainRec.Code)
	}
	mainBody := mainRec.Body.String()
	wantGuard := `(!window.__AG_DESKTOP_PLATFORM__&&(!!window.Android||navigator.maxTouchPoints>0))`
	if !strings.Contains(mainBody, wantGuard) {
		t.Fatalf("served real /generated/main.js missing Windows desktop touchInput guard")
	}
	if strings.Contains(mainBody, "Paragrav Android desktop app.") {
		t.Errorf("served real /generated/main.js still contains 'Paragrav Android desktop app.'")
	}
	wantSidecarRewriteRe := regexp.MustCompile(`window\.__agRewriteSidecarUrl\?window\.__agRewriteSidecarUrl\([A-Za-z0-9_$]+\):[A-Za-z0-9_$]+`)
	if !wantSidecarRewriteRe.MatchString(mainBody) {
		t.Fatalf("served real /generated/main.js missing sidecar iframe URL rewrite")
	}
	if strings.Contains(mainBody, "/storage/emulated/0") {
		t.Fatalf("served real /generated/main.js still contains hardcoded Android '/storage/emulated/0'!")
	}
	if !strings.Contains(mainBody, "window.__APP_CONFIG__.userHome") {
		t.Fatalf("served real /generated/main.js missing Windows userHome folder picker default")
	}
	if strings.Contains(mainBody, `"conversation-open-in-new-tab-menu-item"`) {
		t.Fatalf("served real /generated/main.js should omit conversation-open-in-new-tab-menu-item on Windows Desktop")
	}
	if !strings.Contains(mainBody, "window.__agPickNativeFolder") {
		t.Fatalf("served real /generated/main.js missing native File Explorer __agPickNativeFolder hook for Add Folder")
	}
	// Verify native Antigravity Desktop Remote Control unlocks (Workstream D #100)
	// and background-only Agent-finished gating (never unlocked in foreground):
	for _, rcNeedle := range []string{
		`==="remote-control-setting-enabled"`,
		`"remote-control-setting-enabled"]`,
		`host:[ej.Electron,ej.Web.Desktop,ej.Web.Desktop.RemoteControl,ej.Web.Mobile.RemoteControl]`,
		`showEnvironmentsScreen:b||c||a||d`,
		`window.__agNativeRemotePrefs=`,
		`window.__agNativeRemoteRpc=`,
	} {
		if !strings.Contains(mainBody, rcNeedle) {
			t.Fatalf("served real /generated/main.js missing v7 desktop unlock %q", rcNeedle)
		}
	}
	if matched, _ := regexp.MatchString(`\(b\|\|f\)&&[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,null\)`, mainBody); !matched {
		t.Fatalf("served real /generated/main.js missing v7 desktop unlock (b||f)&&React.createElement(RemoteControl,null)")
	}
	if matched, _ := regexp.MatchString(`if\(\(window\.__agAgentNotifications\?\.isHostForeground\?window\.__agAgentNotifications\.isHostForeground\(\):\(typeof document!=="undefined"&&document\.visibilityState==="visible"&&document\.hasFocus\(\)\)\)\|\|l\(p,[A-Za-z0-9_$]+\(t\)\?\?void 0\)\)continue;f\.cascadeDone&&g\?\.\(\{soundFile:f\.cascadeDone\}\);`, mainBody); !matched {
		t.Fatalf("served real /generated/main.js missing v7 desktop foreground Agent-finished gate")
	}
	if strings.Contains(mainBody, `window.__agAllowForegroundAgentFinished`) {
		t.Fatalf("served real /generated/main.js must NOT bypass foreground suppression for Agent finished")
	}

	// Verify transformed real main.js has 100% valid JS syntax when node is available.
	if nodeBin, err := exec.LookPath("node"); err == nil {
		txFile := filepath.Join(t.TempDir(), "main.transformed.js")
		if err := os.WriteFile(txFile, mainRec.Body.Bytes(), 0o600); err != nil {
			t.Fatalf("write transformed main.js: %v", err)
		}
		if out, err := exec.Command(nodeBin, "--check", txFile).CombinedOutput(); err != nil {
			t.Fatalf("transformed real /generated/main.js failed node --check: %v\n%s", err, string(out))
		}
	}

	// Verify real web/generated/bridge.core.js also has zero /storage/emulated/0!
	bcReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/generated/bridge.core.js?v=real-test", nil)
	bcRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(bcRec, bcReq)
	if bcRec.Code == http.StatusOK {
		bcBody := bcRec.Body.String()
		if strings.Contains(bcBody, "/storage/emulated/0") {
			t.Fatalf("served real /generated/bridge.core.js still contains '/storage/emulated/0'!")
		}
	}
}

func TestMainJSTouchGateWindowsTransformAndTitlebarFlags(t *testing.T) {
	webDir := createTestWebDir(t)
	mainPath := filepath.Join(webDir, "generated", "main.js")
	origMain := `touchInput:{feature:{enabled:!1},applyFirst:[{runtimeGating:{host:[ej.Web.Desktop]},feature:{enabled:typeof window!=="undefined"&&(!!window.Android||navigator.maxTouchPoints>0)}}]};var m="Browser tools are not available in the Paragrav Android desktop app.",d="/storage/emulated/0";if(l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?`
	if err := os.WriteFile(mainPath, []byte(origMain), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := New(Options{
		Port:           45259,
		WebDir:         webDir,
		NativeTitlebar: true,
		Tokens:         &config.SessionTokens{BridgeToken: "tok-win", CSRFToken: "csrf-win"},
		Bridge:         &fakeBridge{token: "tok-win"},
		Events:         newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Served /generated/main.js is transformed cleanly in-memory.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/generated/main.js?v=abc123", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /generated/main.js = %d, want 200", rec.Code)
	}
	got := rec.Body.String()
	if !strings.Contains(got, `(!window.__AG_DESKTOP_PLATFORM__&&(!!window.Android||navigator.maxTouchPoints>0))`) {
		t.Fatalf("main.js touch gate was not transformed: %s", got)
	}
	if !strings.Contains(got, `Paragrav Windows desktop app.`) || strings.Contains(got, `Paragrav Android desktop app.`) {
		t.Fatalf("main.js Android desktop app wording was not transformed: %s", got)
	}
	if strings.Contains(got, `/storage/emulated/0`) || !strings.Contains(got, `window.__APP_CONFIG__.userHome`) {
		t.Fatalf("main.js /storage/emulated/0 default dir was not transformed: %s", got)
	}
	if strings.Contains(got, `window.__agAllowForegroundAgentFinished`) {
		t.Fatalf("main.js must never unlock foreground Agent finished notifications: %s", got)
	}
	if !strings.Contains(got, `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,Rn(t)??void 0))continue;`) {
		t.Fatalf("main.js legacy agent-finished gate was not upgraded to background-only: %s", got)
	}
	// Idempotency check on already-upgraded main.js.
	if again := string(TransformMainJSForWindowsDesktop([]byte(got))); again != got {
		t.Fatalf("TransformMainJSForWindowsDesktop is not idempotent on upgraded agent-finished gate")
	}
	etag := rec.Header().Get("ETag")
	if !strings.Contains(etag, mainJSTransformRevision) {
		t.Errorf("ETag = %q, want revision %q", etag, mainJSTransformRevision)
	}

	// 2. Conditional GET with ETag returns 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/generated/main.js?v=abc123", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET /generated/main.js = %d, want 304", rec304.Code)
	}

	// 3. Original file on disk must remain completely untouched!
	diskBytes, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(diskBytes) != origMain {
		t.Fatalf("main.js on disk was mutated!")
	}

	// 4. NativeTitlebar=true injects window.__AG_NATIVE_TITLEBAR__=true and reports it in health.
	idxReq := httptest.NewRequest(http.MethodGet, srv.WithBootSecret("http://127.0.0.1:45259/"), nil)
	idxRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(idxRec, idxReq)
	idxHTML := idxRec.Body.String()
	if !strings.Contains(idxHTML, `window.__AG_NATIVE_TITLEBAR__=true`) {
		t.Errorf("expected window.__AG_NATIVE_TITLEBAR__=true in injected HTML")
	}
	if !strings.Contains(idxHTML, `setAttribute("data-agy-desktop-platform","windows")`) {
		t.Errorf("expected data-agy-desktop-platform boot attribute in injected HTML")
	}

	hReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_health", nil)
	hRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hRec, hReq)
	var health HealthResponse
	if err := json.Unmarshal(hRec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if !health.NativeTitlebar {
		t.Errorf("health.NativeTitlebar = false, want true")
	}

	// 5. Unauthorized calls to the 11 new desktop bridge methods return 401 with exact fallback types.
	desktopMethods := []struct {
		name      string
		wantValue any
	}{
		{"desktopStartDrag", nil},
		{"desktopMinimize", nil},
		{"desktopClose", nil},
		{"desktopToggleMaximize", false},
		{"desktopToggleFullscreen", false},
		{"desktopOpenDevTools", false},
		{"desktopRestartCore", false},
		{"desktopSetPref", false},
		{"desktopSetZoom", unauthorizedJSON},
		{"desktopGetWindowState", unauthorizedJSON},
		{"desktopGetPrefs", unauthorizedJSON},
		{"desktopGetRemoteHostState", unauthorizedJSON},
		{"desktopSetRemoteHostEnabled", unauthorizedJSON},
		{"desktopRotateRemoteHostToken", unauthorizedJSON},
		{"desktopShowNotification", false},
		{"getAiSlotMap", "{}"},
		{"saveAiSlotMap", false},
	}
	for _, tc := range desktopMethods {
		breq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/"+tc.name, strings.NewReader(`{"args":["bad"]}`))
		breq.Header.Set("Origin", "http://127.0.0.1:45259")
		breq.Header.Set("X-Paragrav-Bridge-Token", "bad")
		brec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(brec, breq)
		if brec.Code != http.StatusUnauthorized {
			t.Fatalf("%s bad token status = %d, want 401", tc.name, brec.Code)
		}
		var res contracts.BridgeResult
		if err := json.Unmarshal(brec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Value != tc.wantValue {
			t.Errorf("%s unauth value = %#v, want %#v", tc.name, res.Value, tc.wantValue)
		}
	}
}

func newNonReservedSidecarServer(t *testing.T, handler http.Handler) (*httptest.Server, int) {
	t.Helper()
	var rejected []*httptest.Server
	defer func() {
		for _, srv := range rejected {
			srv.Close()
		}
	}()
	for attempt := 0; attempt < 8; attempt++ {
		srv := httptest.NewServer(handler)
		u, err := url.Parse(srv.URL)
		if err != nil {
			srv.Close()
			t.Fatalf("parse sidecar URL %q: %v", srv.URL, err)
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil {
			srv.Close()
			t.Fatalf("parse sidecar port %q: %v", u.Port(), err)
		}
		if !config.IsReservedLoopbackPort(port) {
			return srv, port
		}
		rejected = append(rejected, srv)
	}
	t.Fatal("could not bind non-reserved loopback port for sidecar test server after 8 attempts")
	return nil, 0
}

func TestSidecarProxyHTMLCSSRedirectAndWebSocketRewriting(t *testing.T) {
	const sidecarTok = "swarm-sidecar-secret"

	// Mock Swarm-like sidecar server requiring SameSite=Strict cookie + root-absolute assets + WS
	sidecarSrv, scPort := newNonReservedSidecarServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/swarm_board/" && r.URL.Query().Get("token") == sidecarTok {
			http.SetCookie(w, &http.Cookie{
				Name:     "swarm_sid",
				Value:    "valid-swarm-cookie",
				Path:     "/",
				SameSite: http.SameSiteStrictMode,
			})
			w.Header().Set("Location", "/swarm_board/ui")
			w.WriteHeader(http.StatusFound)
			return
		}
		if !strings.Contains(r.Header.Get("Cookie"), "swarm_sid=valid-swarm-cookie") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("missing cookie"))
			return
		}
		switch r.URL.Path {
		case "/swarm_board/ui":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Frame-Options", "DENY")
			_, _ = w.Write([]byte(`<!doctype html><html><head><link rel="stylesheet" href="/styles.css"><script src="/app.js"></script></head><body>Swarm UI</body></html>`))
		case "/styles.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = w.Write([]byte(`body { background: url(/bg.png); font-family: sans-serif; }`))
		case "/ws":
			if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: dummy\r\n\r\n")
			_ = rw.Flush()
			buf := make([]byte, 32)
			n, _ := rw.Read(buf)
			if n > 0 {
				_, _ = rw.Write([]byte("echo:" + string(buf[:n])))
				_ = rw.Flush()
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sidecarSrv.Close()

	webDir := createTestWebDir(t)
	srv, err := New(Options{
		Port:   0,
		WebDir: webDir,
		Tokens: &config.SessionTokens{BridgeToken: "sc-btok", CSRFToken: "sc-csrf"},
		Bridge: &fakeBridge{token: "sc-btok"},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	scSecret, err := srv.registerSidecar(scPort, sidecarTok)
	if err != nil {
		t.Fatalf("register sidecar: %v", err)
	}

	// 1. Token exchange 302 redirect Location header is rewritten inside /__paragrav_sidecar/<port>/
	noRedirClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	r1, err := noRedirClient.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/swarm_board/?token=%s&ag_wb=%s", srv.BaseURL(), scPort, sidecarTok, scSecret))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, r1.Body)
	r1.Body.Close()
	if r1.StatusCode != http.StatusFound {
		t.Fatalf("sidecar redirect status = %d, want 302", r1.StatusCode)
	}
	wantLoc := fmt.Sprintf("/__paragrav_sidecar/%d/swarm_board/ui?ag_wb=%s", scPort, scSecret)
	if gotLoc := r1.Header.Get("Location"); gotLoc != wantLoc {
		t.Fatalf("rewritten Location = %q, want %q", gotLoc, wantLoc)
	}

	// 2. HTML document strips X-Frame-Options, rewrites /styles.css + /app.js, and injects fetch/WS shim!
	r2, err := http.Get(fmt.Sprintf("%s%s", srv.BaseURL(), wantLoc))
	if err != nil {
		t.Fatal(err)
	}
	htmlBytes, _ := io.ReadAll(r2.Body)
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("sidecar HTML status = %d, want 200", r2.StatusCode)
	}
	if r2.Header.Get("X-Frame-Options") != "" {
		t.Errorf("sidecar X-Frame-Options should be stripped, got %q", r2.Header.Get("X-Frame-Options"))
	}
	htmlStr := string(htmlBytes)
	prefix := fmt.Sprintf("/__paragrav_sidecar/%d", scPort)
	for _, needle := range []string{
		`href="` + prefix + `/styles.css?ag_wb=` + scSecret + `"`,
		`src="` + prefix + `/app.js?ag_wb=` + scSecret + `"`,
		`window.__agSidecarShim`,
	} {
		if !strings.Contains(htmlStr, needle) {
			t.Errorf("rewritten sidecar HTML missing %q\nHTML=%s", needle, htmlStr)
		}
	}

	// 3. CSS asset replays captured cookie and rewrites url(/bg.png) -> url(/__paragrav_sidecar/<port>/bg.png)!
	r3, err := http.Get(fmt.Sprintf("%s%s/styles.css?ag_wb=%s", srv.BaseURL(), prefix, scSecret))
	if err != nil {
		t.Fatal(err)
	}
	cssBytes, _ := io.ReadAll(r3.Body)
	r3.Body.Close()
	if r3.StatusCode != http.StatusOK {
		t.Fatalf("sidecar CSS status = %d, want 200", r3.StatusCode)
	}
	if !strings.Contains(string(cssBytes), "url("+prefix+"/bg.png?ag_wb="+scSecret+")") {
		t.Errorf("rewritten sidecar CSS = %q, want prefixed url()", string(cssBytes))
	}

	// 4. WebSocket tunnel through /__paragrav_sidecar/<port>/ws replays captured cookie & pipes bytes!
	wbURL, _ := url.Parse(srv.BaseURL())
	conn, err := net.DialTimeout("tcp", wbURL.Host, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	wsReq := fmt.Sprintf(
		"GET %s/ws?ag_wb=%s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n",
		prefix, scSecret, wbURL.Host,
	)
	if _, err := conn.Write([]byte(wsReq)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statusLine, "101") {
		t.Fatalf("sidecar WS handshake = %q, want 101", statusLine)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	respBuf := make([]byte, 9)
	if _, err := io.ReadFull(br, respBuf); err != nil {
		t.Fatal(err)
	}
	if string(respBuf) != "echo:ping" {
		t.Fatalf("sidecar WS echo = %q, want %q", string(respBuf), "echo:ping")
	}
}

func TestDesktopNotificationBridgeAndHealthTelemetry(t *testing.T) {
	const btok = "notif-bridge-tok"
	fb := &fakeBridge{
		token: btok,
		dispatchFn: func(method string, args []json.RawMessage, _ string) contracts.BridgeResult {
			if method == "desktopShowNotification" || method == "showAgentNotification" {
				return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: true}
			}
			return contracts.BridgeResult{OK: true, ReturnKind: "void"}
		},
	}
	srv, err := New(Options{
		Port:   45259,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{BridgeToken: btok, CSRFToken: "csrf-n"},
		Bridge: fb,
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Authorized desktopShowNotification succeeds and updates /__paragrav_health telemetry.
	payload := `{"args":["` + btok + `","{\"tag\":\"agent-finished-abc-3\",\"title\":\"Paragrav\",\"body\":\"Agent finished: Built v7\",\"cascadeId\":\"abc\",\"silent\":false}"]}`
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/desktopShowNotification", strings.NewReader(payload))
	req.Header.Set("Origin", "http://127.0.0.1:45259")
	req.Header.Set("X-Paragrav-Bridge-Token", btok)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("desktopShowNotification status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}

	// 2. Authorized showAgentNotification also updates /__paragrav_health telemetry.
	payload2 := `{"args":["` + btok + `","agent-finished-xyz-7","Paragrav","Agent finished: Tests green",false,"xyz"]}`
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/showAgentNotification", strings.NewReader(payload2))
	req2.Header.Set("Origin", "http://127.0.0.1:45259")
	req2.Header.Set("X-Paragrav-Bridge-Token", btok)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("showAgentNotification status = %d, want 200 (body=%s)", rec2.Code, rec2.Body.String())
	}

	// 3. /__paragrav_health redacts lastNotification unauthenticated and exposes details authenticated.
	hReqUnauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_health", nil)
	hRecUnauth := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hRecUnauth, hReqUnauth)
	var healthUnauth HealthResponse
	if err := json.Unmarshal(hRecUnauth.Body.Bytes(), &healthUnauth); err != nil {
		t.Fatalf("unmarshal unauth health: %v", err)
	}
	if healthUnauth.LastNotification != nil || healthUnauth.WebDir != "" {
		t.Fatalf("expected unauthenticated health redaction, got %+v", healthUnauth)
	}

	hReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_health", nil)
	hReq.Header.Set("X-Paragrav-Bridge-Token", btok)
	hRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hRec, hReq)
	var health HealthResponse
	if err := json.Unmarshal(hRec.Body.Bytes(), &health); err != nil {
		t.Fatalf("unmarshal health: %v", err)
	}
	if health.NotificationCount != 2 {
		t.Fatalf("health.NotificationCount = %d, want 2", health.NotificationCount)
	}
	if health.LastNotification == nil || health.LastNotification.Tag != "agent-finished-xyz-7" || health.LastNotification.Body != "Agent finished: Tests green" {
		t.Fatalf("health.LastNotification = %+v, want agent-finished-xyz-7", health.LastNotification)
	}
}

func TestFirstPaintThemeInjectionAndSidecarEvictionConsistency(t *testing.T) {
	// 1. Dark and light first-paint classes, data-theme & colorScheme are injected synchronously in <head>
	//    WITHOUT inline style.backgroundColor so Custom Themes & CSS var(--bg-main) stay overridable.
	darkHTML := InjectWorkbenchHTML("<html><head></head><body></body></html>", BootInjectionData{
		ResolvedTheme: "dark",
	})
	if !strings.Contains(darkHTML, `_r.setAttribute("data-theme","dark")`) ||
		!strings.Contains(darkHTML, `_r.style.colorScheme="dark"`) ||
		!strings.Contains(darkHTML, `_r.classList.add("dark")`) {
		t.Fatalf("expected dark first-paint theme injection, got: %s", darkHTML)
	}
	if strings.Contains(darkHTML, "style.backgroundColor") {
		t.Fatalf("must not emit inline style.backgroundColor (blocks Custom Themes): %s", darkHTML)
	}
	lightHTML := InjectStandaloneHTML("<html><head></head><body></body></html>", BootInjectionData{
		ResolvedTheme: "light",
	})
	if !strings.Contains(lightHTML, `_r.setAttribute("data-theme","light")`) ||
		!strings.Contains(lightHTML, `_r.style.colorScheme="light"`) ||
		!strings.Contains(lightHTML, `_r.classList.add("light")`) {
		t.Fatalf("expected light first-paint theme injection, got: %s", lightHTML)
	}
	if strings.Contains(lightHTML, "style.backgroundColor") {
		t.Fatalf("must not emit inline style.backgroundColor: %s", lightHTML)
	}

	// 2. sidecarProxy LRU eviction evicts only the single oldest entry (no clear-all DoS) while preserving active port.
	sp := newSidecarProxy()
	for p := 20000; p < 20000+maxSidecarTrackedPorts; p++ {
		sp.tokens[p] = fmt.Sprintf("tok-%d", p)
		sp.cookies[p] = fmt.Sprintf("sid=%d", p)
		sp.registered[p] = true
		sp.lastUsed[p] = time.Unix(int64(p), 0)
	}
	sp.tokens[29999] = "tok-active"
	sp.registerPort(29999)
	if len(sp.tokens) != maxSidecarTrackedPorts || sp.tokens[29999] != "tok-active" || !sp.registered[29999] || sp.registered[20000] {
		t.Fatalf("unexpected sidecarProxy post-eviction state: len=%d active=%v oldestReg=%v", len(sp.tokens), sp.registered[29999], sp.registered[20000])
	}

	// 3. Panic inside bridge dispatch is recovered into HTTP 500 JSON cleanly,
	//    while http.ErrAbortHandler is re-panicked so net/http aborts the stream cleanly.
	const btok = "panic-bridge-tok"
	var panicVal any = "simulated bridge panic"
	srv, err := New(Options{
		Port:   45259,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{BridgeToken: btok, CSRFToken: "csrf-p"},
		Bridge: &fakeBridge{
			token: btok,
			dispatchFn: func(string, []json.RawMessage, string) contracts.BridgeResult {
				panic(panicVal)
			},
		},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/getTheme", strings.NewReader(`{"args":[]}`))
	req.Header.Set("Origin", "http://127.0.0.1:45259")
	req.Header.Set("X-Paragrav-Bridge-Token", btok)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal workbench error") {
		t.Fatalf("expected 500 JSON from workbench panic recovery, got (%d): %s", rec.Code, rec.Body.String())
	}

	panicVal = http.ErrAbortHandler
	var rePanicked any
	func() {
		defer func() { rePanicked = recover() }()
		req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_bridge/getTheme", strings.NewReader(`{"args":[]}`))
		req2.Header.Set("Origin", "http://127.0.0.1:45259")
		req2.Header.Set("X-Paragrav-Bridge-Token", btok)
		srv.Handler().ServeHTTP(httptest.NewRecorder(), req2)
	}()
	if rePanicked != http.ErrAbortHandler {
		t.Fatalf("expected http.ErrAbortHandler to be re-panicked, got %v", rePanicked)
	}
}

func TestInjectWorkbenchHTMLAmbientThemeBootGlobals(t *testing.T) {
	rawHTML := `<!doctype html><html><head><title>Paragrav</title></head><body></body></html>`

	// Enabled Ambient Glass injects __AG_AMBIENT_THEME__, forces dark boot polarity & data-agy-ambient="true".
	ambHTML := InjectWorkbenchHTML(rawHTML, BootInjectionData{
		ResolvedTheme:    "light",
		HostTheme:        "light",
		SystemTheme:      "light",
		AmbientEnabled:   true,
		AmbientThemeJSON: `{"enabled":true,"color":"#264AD9","glass":"balanced","glow":"rich"}`,
	})
	if !strings.Contains(ambHTML, `window.__AG_AMBIENT_THEME__={"enabled":true,"color":"#264AD9","glass":"balanced","glow":"rich"};`) {
		t.Fatalf("missing injected __AG_AMBIENT_THEME__ payload: %s", ambHTML)
	}
	if !strings.Contains(ambHTML, `_r.setAttribute("data-agy-ambient","true")`) {
		t.Fatalf("expected data-agy-ambient pre-paint attribute when enabled: %s", ambHTML)
	}
	if !strings.Contains(ambHTML, `_r.style.colorScheme="dark"`) {
		t.Fatalf("expected dark colorScheme override while Ambient Glass enabled: %s", ambHTML)
	}

	// Disabled Ambient Glass leaves Light theme completely untouched.
	lightHTML := InjectWorkbenchHTML(rawHTML, BootInjectionData{
		ResolvedTheme:  "light",
		HostTheme:      "light",
		SystemTheme:    "light",
		AmbientEnabled: false,
	})
	if strings.Contains(lightHTML, `data-agy-ambient`) {
		t.Fatalf("did not expect data-agy-ambient when disabled: %s", lightHTML)
	}
	if !strings.Contains(lightHTML, `_r.style.colorScheme="light"`) {
		t.Fatalf("expected light colorScheme preserved when disabled: %s", lightHTML)
	}
}

func TestWorkbenchSecurityHardeningAIProxyCoreProxyAndSidecar(t *testing.T) {
	// C4: /__paragrav_ai/* allowlist blocks /gateway* and /cloudcode* while permitting inference routes.
	for _, blocked := range []string{"/gateway", "/gateway/status", "/v1/../gateway", "/cloudcode/v1internal:generateContent", "/admin"} {
		if isAllowedGatewayAIPath(blocked) {
			t.Fatalf("C4 regression: %q must be blocked on /__paragrav_ai/*", blocked)
		}
	}
	for _, allowed := range []string{"/health", "/v1/models", "/v1/chat/completions", "/v1beta/models", "/models", "/messages"} {
		if !isAllowedGatewayAIPath(allowed) {
			t.Fatalf("C4 regression: %q must be allowed on /__paragrav_ai/*", allowed)
		}
	}

	const btok = "sec-bridge-tok"
	srv, err := New(Options{
		Port:   45259,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{BridgeToken: btok, CSRFToken: "csrf-sec"},
		Bridge: &fakeBridge{token: btok},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// C5: Sidecar rejects privileged ports < 1024 and prevents token overwrite on already-registered ports.
	if srv.isAllowedSidecarPort(80) || srv.isAllowedSidecarPort(1023) {
		t.Fatalf("C5 regression: ports < 1024 must be rejected by sidecar proxy")
	}
	if srv.isAllowedSidecarPort(config.DefaultOpenCodePort) || srv.isAllowedSidecarPort(config.DefaultOpenCodeDevPort) {
		t.Fatalf("C5 regression: OpenCode ports must be rejected by sidecar proxy")
	}
	if !srv.isAllowedSidecarPort(33573) {
		t.Fatalf("C5 regression: unprivileged sidecar port 33573 must be allowed")
	}

	// C4 live check: POST /__paragrav_ai/gateway returns 403 Forbidden even with valid BridgeToken.
	aiReq := httptest.NewRequest(http.MethodPost, "/__paragrav_ai/gateway", strings.NewReader(`{"command":"exec"}`))
	aiReq.Header.Set("Origin", "http://127.0.0.1:45259")
	aiReq.Header.Set("Content-Type", "application/json")
	aiReq.Header.Set("X-Paragrav-Bridge-Token", btok)
	aiRec := httptest.NewRecorder()
	srv.handleGatewayAIProxy(aiRec, aiReq)
	if aiRec.Code != http.StatusForbidden {
		t.Fatalf("C4 regression: /__paragrav_ai/gateway expected 403, got %d", aiRec.Code)
	}

	// H17 live check: Cross-origin POST to handleCoreProxy returns 403 Forbidden.
	coreReq := httptest.NewRequest(http.MethodPost, "/exa.language_server_pb.LanguageServerService/Ping", strings.NewReader(`{}`))
	coreReq.Header.Set("Origin", "https://evil.example")
	coreReq.Header.Set("Content-Type", "text/plain")
	coreRec := httptest.NewRecorder()
	srv.handleCoreProxy(coreRec, coreReq)
	if coreRec.Code != http.StatusForbidden {
		t.Fatalf("H17 regression: cross-origin handleCoreProxy expected 403, got %d", coreRec.Code)
	}
}

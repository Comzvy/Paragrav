package gateway_test

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/gateway"
	"paragrav-desktop/internal/workbench"
)

type e2eBridge struct {
	token       string
	uiReadyHits atomic.Int32
}

func (b *e2eBridge) Dispatch(_ context.Context, method string, _ []json.RawMessage, headerToken string) contracts.BridgeResult {
	switch method {
	case "getTheme", "getSystemTheme":
		return contracts.BridgeResult{OK: true, ReturnKind: "string", Value: "dark"}
	case "isDesktopMode":
		return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: true}
	case "isVoiceRecognitionAvailable":
		return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: false}
	case "performTouchHaptic":
		return contracts.BridgeResult{OK: true, ReturnKind: "void"}
	}
	if headerToken != b.token {
		return contracts.BridgeResult{OK: false, Error: "unauthorized"}
	}
	if method == "onUiReady" {
		b.uiReadyHits.Add(1)
		return contracts.BridgeResult{OK: true, ReturnKind: "void"}
	}
	switch method {
	case "getAmbientThemePrefsJson":
		return contracts.BridgeResult{OK: true, ReturnKind: "string", Value: `{"enabled":false}`}
	case "getAiConfig", "getAiSlotMap":
		return contracts.BridgeResult{OK: true, ReturnKind: "string", Value: `{}`}
	default:
		return contracts.BridgeResult{OK: true, ReturnKind: "bool", Value: true}
	}
}

func (b *e2eBridge) BridgeToken() string { return b.token }
func (b *e2eBridge) GetEngineConfigJSON(baseURL string, port int) string {
	raw, _ := json.Marshal(map[string]any{
		"productName":   "Paragrav",
		"engineBaseUrl": baseURL,
		"enginePort":    port,
		"userHome":      `C:\Users\Test`,
		"workspaceRoot": `C:\Users\Test`,
	})
	return string(raw)
}
func (b *e2eBridge) GetEndpointsJSON(baseURL string, port int) string {
	raw, _ := json.Marshal(map[string]any{
		"core":       baseURL,
		"core_http":  baseURL,
		"enginePort": port,
	})
	return string(raw)
}
func (b *e2eBridge) GetThemeMode() string        { return config.ThemeModeDark }
func (b *e2eBridge) GetResolvedTheme() string    { return "dark" }
func (b *e2eBridge) GetSystemTheme() string      { return "dark" }
func (b *e2eBridge) IsKeepScreenOn() bool        { return false }
func (b *e2eBridge) IsDesktopMode() bool         { return true }
func (b *e2eBridge) NotifySystemThemeChanged()   {}

type e2eEventHub struct{}

func (e2eEventHub) Publish(contracts.BridgeEvent) {}
func (e2eEventHub) Subscribe() (<-chan contracts.BridgeEvent, func()) {
	ch := make(chan contracts.BridgeEvent)
	var once sync.Once
	return ch, func() { once.Do(func() { close(ch) }) }
}

type e2eCore struct {
	upstreamURL string
	httpPort    int
}

func (c *e2eCore) Start(context.Context) error             { return nil }
func (c *e2eCore) Stop() error                             { return nil }
func (c *e2eCore) Restart(context.Context) error           { return nil }
func (c *e2eCore) IsRunning() bool                         { return true }
func (c *e2eCore) IsReady() bool                           { return true }
func (c *e2eCore) Mode() contracts.CoreMode                { return contracts.CoreModeReal }
func (c *e2eCore) HTTPSPort() int                          { return 0 }
func (c *e2eCore) HTTPPort() int                           { return c.httpPort }
func (c *e2eCore) BackendBaseURL() string                  { return c.upstreamURL }
func (c *e2eCore) UpstreamURL() string                     { return c.upstreamURL }
func (c *e2eCore) RecentLogs(int) []contracts.LogEntry     { return nil }
func (c *e2eCore) Status() contracts.CoreStatus {
	return contracts.CoreStatus{
		Mode:           contracts.CoreModeReal,
		Running:        true,
		Ready:          true,
		HTTPPort:       c.httpPort,
		BackendBaseURL: c.upstreamURL,
	}
}

func writeWSJSONFrame(w io.Writer, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var hdr []byte
	switch {
	case len(payload) < 126:
		hdr = []byte{0x81, byte(len(payload))}
	case len(payload) <= 65535:
		hdr = []byte{0x81, 126, byte(len(payload) >> 8), byte(len(payload))}
	default:
		hdr = make([]byte, 10)
		hdr[0] = 0x81
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:], uint64(len(payload)))
	}
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

func readMaskedWSFrame(r io.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	opcode := h[0] & 0x0f
	masked := (h[1] & 0x80) != 0
	length := uint64(h[1] & 0x7f)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range buf {
			buf[i] ^= mask[i&3]
		}
	}
	return opcode, buf, nil
}

func startMockCoreUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connect-websocket" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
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
			key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
			sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
			accept := base64.StdEncoding.EncodeToString(sum[:])
			_, _ = fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)

			var reader io.Reader = conn
			if rw != nil && rw.Reader.Buffered() > 0 {
				reader = io.MultiReader(rw.Reader, conn)
			}
			var writeMu sync.Mutex
			sendJSON := func(v any) {
				writeMu.Lock()
				defer writeMu.Unlock()
				_ = writeWSJSONFrame(conn, v)
			}

			for {
				op, payload, rErr := readMaskedWSFrame(reader)
				if rErr != nil || op == 0x8 {
					return
				}
				if op != 0x1 {
					continue
				}
				var msg struct {
					StreamID  string `json:"streamId"`
					Type      string `json:"type"`
					Procedure string `json:"procedure"`
					Stream    bool   `json:"stream"`
				}
				if json.Unmarshal(payload, &msg) != nil || msg.Type != "start" {
					continue
				}
				if !msg.Stream {
					resp := map[string]any{}
					switch {
					case strings.HasSuffix(msg.Procedure, "/HasAuthToken"):
						resp = map[string]any{"hasToken": true}
					case strings.HasSuffix(msg.Procedure, "/GetAuthStatus"):
						resp = map[string]any{"authResult": map[string]any{"hasValidAuth": true}}
					case strings.HasSuffix(msg.Procedure, "/GetLocalUserInfo"):
						resp = map[string]any{"email": "user@example.com", "name": "Iyan"}
					case strings.HasSuffix(msg.Procedure, "/GetUserStatus"):
						resp = map[string]any{
							"userStatus": map[string]any{
								"name":                   "Iyan",
								"email":                  "user@example.com",
								"cascadeModelConfigData": map[string]any{"clientModelConfigs": []any{}},
							},
						}
					}
					sendJSON(map[string]any{"streamId": msg.StreamID, "type": "data", "payload": resp})
					sendJSON(map[string]any{"streamId": msg.StreamID, "type": "end", "statusCode": 0})
				} else if strings.HasSuffix(msg.Procedure, "/JetboxSubscribeToState") {
					sendJSON(map[string]any{"streamId": msg.StreamID, "type": "data", "payload": map[string]any{}})
				}
			}
		}

		if strings.HasPrefix(r.URL.Path, "/exa.") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func findHeadlessBrowserBinary() string {
	var candidates []string
	if envBin := strings.TrimSpace(os.Getenv("CHROME_BIN")); envBin != "" {
		candidates = append(candidates, envBin)
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		)
	} else {
		for _, bin := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// TestRemoteHostFullWebBundlesAndAndroidWebViewE2E tests loading the real Paragrav
// web/ HTML + transformed main.js + transformed bridge.core.js + all 20 patch bundles
// through gateway.RemoteHost -> workbench.Server over a non-loopback LAN Host
// with an Android WebView User-Agent (no window.chrome.webview, no native window.Android),
// proving:
//  1. Every <script src> and <link href> in the rewritten LAN Remote HTML resolves 200 OK.
//  2. Transformed generated/main.js and generated/bridge.core.js pass `node --check`.
//  3. In Headless Chromium on a real LAN IPv4 (when available), main.js + all patch scripts
//     parse and execute with zero uncaught exceptions, zero 127.0.0.1 leaked fetches,
//     mount the React workspace into #root, omit Win11 window controls on mobile LAN,
//     and signal UI ready (`onUiReady`).
func TestRemoteHostFullWebBundlesAndAndroidWebViewE2E(t *testing.T) {
	webDir, err := filepath.Abs(filepath.Join("..", "..", "..", "web"))
	if err != nil {
		t.Fatalf("resolve web dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "generated", "main.js")); err != nil {
		t.Skipf("web/generated/main.js not built at %s (%v); run `agy-build web build` first", webDir, err)
	}

	coreSrv := startMockCoreUpstream(t)
	defer coreSrv.Close()
	corePort := coreSrv.Listener.Addr().(*net.TCPAddr).Port

	bridge := &e2eBridge{token: "lan-e2e-bridge-token-123456"}
	wb, err := workbench.New(workbench.Options{
		Port:   0,
		WebDir: webDir,
		Tokens: &config.SessionTokens{
			BridgeToken:  bridge.token,
			GatewayToken: "lan-e2e-gw-token",
			CSRFToken:    "lan-e2e-csrf-token",
		},
		Core:   &e2eCore{upstreamURL: coreSrv.URL, httpPort: corePort},
		Bridge: bridge,
		Events: e2eEventHub{},
	})
	if err != nil {
		t.Fatalf("workbench.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := wb.Start(ctx); err != nil {
		t.Fatalf("workbench.Start: %v", err)
	}
	defer func() { _ = wb.Stop(context.Background()) }()

	lanIPs := gateway.DiscoverLANIPv4Addresses()
	bindHost := "127.0.0.1"
	dialHost := "127.0.0.1"
	if len(lanIPs) > 0 {
		bindHost = "0.0.0.0"
		dialHost = lanIPs[0]
	}

	rh := gateway.NewRemoteHost(gateway.RemoteHostOptions{
		BindHost:         bindHost,
		EphemeralPort:    true,
		WorkbenchBaseURL: wb.BaseURL(),
	})
	rh.SetWorkbenchUICookie(wb.UISessionCookieValue())
	if err := rh.Start(ctx); err != nil {
		t.Fatalf("RemoteHost.Start: %v", err)
	}
	defer func() { _ = rh.Stop(context.Background()) }()

	st := rh.State()
	baseURL := fmt.Sprintf("http://%s:%d", dialHost, st.Port)

	noRedir := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// 1. Pair via ?remote_token= and obtain session cookie.
	pairResp, err := noRedir.Get(fmt.Sprintf("%s/?remote_token=%s", baseURL, st.Token))
	if err != nil {
		t.Fatalf("pair GET: %v", err)
	}
	_ = pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 on pairing, got %d", pairResp.StatusCode)
	}
	var sessionCookie *http.Cookie
	for _, c := range pairResp.Cookies() {
		if c.Name == "paragrav_remote_session" {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil {
		t.Fatalf("missing paragrav_remote_session cookie")
	}

	// 2. Fetch rewritten LAN HTML using a non-loopback LAN Host header (`192.168.1.42:<port>`).
	simHost := fmt.Sprintf("192.168.1.42:%d", st.Port)
	htmlReq, _ := http.NewRequest(http.MethodGet, baseURL+"/", nil)
	htmlReq.Host = simHost
	htmlReq.Header.Set("Accept", "text/html")
	htmlReq.AddCookie(sessionCookie)
	htmlResp, err := noRedir.Do(htmlReq)
	if err != nil {
		t.Fatalf("GET / over RemoteHost: %v", err)
	}
	htmlBytes, _ := io.ReadAll(htmlResp.Body)
	_ = htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", htmlResp.StatusCode)
	}
	htmlStr := string(htmlBytes)

	for _, mustContain := range []string{
		`window.__AG_LAN_REMOTE_CLIENT__=true;`,
		`"engineBaseUrl":"http://` + simHost + `"`,
		`"core":"http://` + simHost + `"`,
		fmt.Sprintf(`"enginePort":%d`, st.Port),
		`ws://` + simHost,
	} {
		if !strings.Contains(htmlStr, mustContain) {
			t.Fatalf("rewritten LAN Remote HTML missing %q", mustContain)
		}
	}

	// 3. Every <script src="..."> and <link href="..."> in the served HTML must resolve 200 OK.
	assetRe := regexp.MustCompile(`(?i)<(?:script|link)\b[^>]*?\b(?:src|href)\s*=\s*["']([^"']+)["']`)
	matches := assetRe.FindAllStringSubmatch(htmlStr, -1)
	if len(matches) < 12 {
		t.Fatalf("expected at least 12 asset tags in Remote HTML, found %d", len(matches))
	}

	var mainJSBytes, bridgeCoreBytes []byte
	for _, m := range matches {
		assetRef := m[1]
		if strings.HasPrefix(assetRef, "http://") || strings.HasPrefix(assetRef, "https://") || strings.HasPrefix(assetRef, "data:") {
			continue
		}
		cleanRef := strings.TrimPrefix(assetRef, "./")
		if !strings.HasPrefix(cleanRef, "/") {
			cleanRef = "/" + cleanRef
		}
		aReq, _ := http.NewRequest(http.MethodGet, baseURL+cleanRef, nil)
		aReq.Host = simHost
		aReq.AddCookie(sessionCookie)
		aResp, aErr := noRedir.Do(aReq)
		if aErr != nil {
			t.Fatalf("GET asset %s: %v", cleanRef, aErr)
		}
		body, _ := io.ReadAll(aResp.Body)
		_ = aResp.Body.Close()
		if aResp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("asset %s returned status=%d len=%d, want 200 non-empty", cleanRef, aResp.StatusCode, len(body))
		}
		if strings.HasPrefix(cleanRef, "/generated/main.js") {
			mainJSBytes = body
		} else if strings.HasPrefix(cleanRef, "/generated/bridge.core.js") {
			bridgeCoreBytes = body
		}
	}
	if len(mainJSBytes) == 0 || len(bridgeCoreBytes) == 0 {
		t.Fatalf("did not capture transformed main.js (%d) or bridge.core.js (%d)", len(mainJSBytes), len(bridgeCoreBytes))
	}

	// 4. Verify `node --check` passes on transformed main.js and bridge.core.js.
	nodeBin, nodeErr := exec.LookPath("node")
	if nodeErr == nil {
		tmpDir := t.TempDir()
		mainTmp := filepath.Join(tmpDir, "main.transformed.js")
		bridgeTmp := filepath.Join(tmpDir, "bridge.transformed.js")
		if err := os.WriteFile(mainTmp, mainJSBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bridgeTmp, bridgeCoreBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{bridgeTmp, mainTmp} {
			if out, cErr := exec.Command(nodeBin, "--check", f).CombinedOutput(); cErr != nil {
				t.Fatalf("node --check failed on %s: %v\n%s", filepath.Base(f), cErr, string(out))
			}
		}
	}

	// 5. Full Headless Chromium Android WebView E2E against live RemoteHost -> workbench.Server!
	chromeBin := findHeadlessBrowserBinary()
	if nodeErr != nil || chromeBin == "" {
		return
	}

	cdpScript := `
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import assert from 'node:assert';
import { spawn } from 'node:child_process';

const [chromeBin, pairUrl, expectedOrigin] = process.argv.slice(2);
const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'paragrav-rh-e2e-'));
const debugPort = await new Promise((resolve) => {
  const srv = net.createServer();
  srv.listen(0, '127.0.0.1', () => {
    const p = srv.address().port;
    srv.close(() => resolve(p));
  });
});
const chrome = spawn(chromeBin, [
  '--headless=new', '--disable-gpu', '--no-sandbox', '--no-first-run', '--no-default-browser-check',
  '--remote-allow-origins=*', '--user-data-dir=' + userDataDir, '--remote-debugging-port=' + debugPort,
  '--window-size=390,844', 'about:blank'
], { stdio: 'ignore' });

let ws;
try {
  let target = null;
  for (let i = 0; i < 120; i++) {
    try {
      const list = await (await fetch('http://127.0.0.1:' + debugPort + '/json/list')).json();
      target = list.find(t => t.type === 'page');
      if (target) break;
    } catch {}
    await new Promise(r => setTimeout(r, 100));
  }
  assert.ok(target, 'Chromium CDP page target did not start');
  ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise(r => ws.addEventListener('open', r, { once: true }));

  let nextId = 1;
  const pending = new Map();
  const exceptions = [];
  const requestUrls = [];
  ws.addEventListener('message', (ev) => {
    const msg = JSON.parse(String(ev.data));
    if (msg.id && pending.has(msg.id)) {
      const p = pending.get(msg.id); pending.delete(msg.id);
      if (msg.error) p.reject(new Error(JSON.stringify(msg.error))); else p.resolve(msg.result);
    } else if (msg.method === 'Runtime.exceptionThrown') {
      const d = msg.params.exceptionDetails;
      exceptions.push((d.exception && d.exception.description) || d.text);
    } else if (msg.method === 'Network.requestWillBeSent') {
      requestUrls.push(msg.params.request.url);
    }
  });
  const cdp = (method, params = {}) => new Promise((resolve, reject) => {
    const id = nextId++; pending.set(id, { resolve, reject }); ws.send(JSON.stringify({ id, method, params }));
  });

  await cdp('Page.enable');
  await cdp('Runtime.enable');
  await cdp('Network.enable');
  await cdp('Page.bringToFront');
  await cdp('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2.75, mobile: true });
  await cdp('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 5 });
  await cdp('Emulation.setUserAgentOverride', {
    userAgent: 'Mozilla/5.0 (Linux; Android 14; Pixel 8 Build/UQ1A.240205.004; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/124.0.6367.82 Mobile Safari/537.36'
  });

  await cdp('Page.navigate', { url: pairUrl });
  let state = null;
  for (let i = 0; i < 120; i++) {
    await new Promise(r => setTimeout(r, 250));
    const ev = await cdp('Runtime.evaluate', {
      expression: 'JSON.stringify({' +
        'href: location.href,' +
        'hasChromeWebview: !!(window.chrome && window.chrome.webview),' +
        'rootChildren: document.getElementById("root")?.children.length ?? 0,' +
        'rootHtmlLen: document.getElementById("root")?.innerHTML.length ?? 0,' +
        'winControls: !!document.getElementById("agy-win-controls"),' +
        'endpointsCore: window.__AG_ENDPOINTS__ && window.__AG_ENDPOINTS__.core' +
      '})',
      returnByValue: true
    });
    state = JSON.parse(ev.result.value);
    if (state.rootChildren > 0 && state.rootHtmlLen > 1000) break;
  }

  // Also prove relative ConnectRPC fetch routes to expectedOrigin with session cookie (200 OK)
  const fetchRes = await cdp('Runtime.evaluate', {
    expression: '(async () => {' +
      'const r = await fetch("/exa.language_server_pb.LanguageServerService/GetUserStatus", { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });' +
      'return JSON.stringify({ url: r.url, status: r.status });' +
    '})()',
    awaitPromise: true,
    returnByValue: true
  });
  const parsedFetch = JSON.parse(fetchRes.result.value);

  assert.strictEqual(exceptions.length, 0, 'Uncaught JS exceptions on LAN Remote: ' + JSON.stringify(exceptions));
  assert.strictEqual(state.hasChromeWebview, false);
  assert.strictEqual(state.winControls, false, 'Win11 window controls must NOT mount on LAN Remote client');
  assert.strictEqual(state.endpointsCore, expectedOrigin);
  assert.ok(state.rootChildren > 0 && state.rootHtmlLen > 1000, 'Expected non-blank #root DOM, got ' + JSON.stringify(state));
  assert.ok(parsedFetch.url.startsWith(expectedOrigin + '/exa.language_server_pb.LanguageServerService/GetUserStatus'), 'Unexpected fetch URL: ' + parsedFetch.url);
  assert.strictEqual(parsedFetch.status, 200);
  if (!expectedOrigin.includes('127.0.0.1')) {
    const leaked = requestUrls.filter(u => u.includes('127.0.0.1') || u.includes('localhost'));
    assert.strictEqual(leaked.length, 0, 'Leaked loopback requests on non-loopback LAN Remote: ' + JSON.stringify(leaked));
  }
  console.log('LAN_REMOTE_CHROME_E2E_OK');
} finally {
  try { if (ws) ws.close(); } catch {}
  try { chrome.kill(); } catch {}
  setTimeout(() => { try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {} }, 400);
}
`
	scriptPath := filepath.Join(t.TempDir(), "lan_remote_e2e.mjs")
	if err := os.WriteFile(scriptPath, []byte(cdpScript), 0o644); err != nil {
		t.Fatal(err)
	}
	pairURL := fmt.Sprintf("%s/?remote_token=%s", baseURL, st.Token)
	out, cErr := exec.Command(nodeBin, scriptPath, chromeBin, pairURL, baseURL).CombinedOutput()
	if cErr != nil {
		t.Fatalf("LAN Remote Headless Chromium E2E failed: %v\noutput:\n%s", cErr, string(out))
	}
	if !strings.Contains(string(out), "LAN_REMOTE_CHROME_E2E_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
	if bridge.uiReadyHits.Load() < 1 {
		t.Fatalf("expected startup_ready.js to invoke onUiReady at least once over /__paragrav_bridge/onUiReady, got %d", bridge.uiReadyHits.Load())
	}
}

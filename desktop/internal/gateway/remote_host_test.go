package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

func TestRemoteHostOptInStateAndLANIPFiltering(t *testing.T) {
	rh := NewRemoteHost(RemoteHostOptions{
		WorkbenchBaseURL: "http://127.0.0.1:45259",
	})

	// Opt-in: disabled by default with no exposed pairing token or URL.
	st := rh.State()
	if st.Enabled {
		t.Fatal("expected RemoteHost disabled by default")
	}
	if st.Port != DefaultRemoteHostPort {
		t.Fatalf("expected default port %d, got %d", DefaultRemoteHostPort, st.Port)
	}
	if st.Token != "" || st.PrimaryURL != "" {
		t.Fatalf("expected empty token/primaryUrl when disabled, got token=%q url=%q", st.Token, st.PrimaryURL)
	}
	if st.LANIPs == nil {
		t.Fatal("expected non-nil LANIPs slice so JSON encodes []")
	}
	if _, err := rh.RotateToken(); err == nil {
		t.Fatal("expected RotateToken to error while RemoteHost is stopped")
	}

	// Verify virtual adapter name filtering.
	for _, virt := range []string{
		"vEthernet (WSL (Hyper-V firewall))",
		"vEthernet (Default Switch)",
		"WSL",
		"DockerNAT",
		"VMware Network Adapter VMnet8",
		"VirtualBox Host-Only Network",
		"Local Area Connection* 10",
		"Bluetooth Network Connection",
		"Loopback Pseudo-Interface 1",
	} {
		if !isVirtualOrIgnoredInterfaceName(virt) {
			t.Errorf("expected virtual interface %q to be ignored", virt)
		}
	}
	for _, phys := range []string{"Wi-Fi", "Ethernet", "Ethernet 2", "WLAN", "Tailscale"} {
		if isVirtualOrIgnoredInterfaceName(phys) {
			t.Errorf("expected active interface %q NOT to be ignored", phys)
		}
	}

	// Verify priority scoring: Wi-Fi 192.168.* < Ethernet 10.* < Tailscale 100.64.*.
	wifiScore := scoreLANInterface("Wi-Fi", net.ParseIP("192.168.1.42").To4())
	eth10Score := scoreLANInterface("Ethernet", net.ParseIP("10.0.0.15").To4())
	tsScore := scoreLANInterface("Tailscale", net.ParseIP("100.64.5.10").To4())
	if !(wifiScore < eth10Score && eth10Score < tsScore) {
		t.Fatalf("unexpected LAN scoring order: wifi=%d eth10=%d tailscale=%d", wifiScore, eth10Score, tsScore)
	}

	// Real DiscoverLANIPv4Addresses() must never leak loopback, APIPA, unspecified, or multicast.
	for _, ipStr := range DiscoverLANIPv4Addresses() {
		v4 := net.ParseIP(ipStr).To4()
		if v4 == nil {
			t.Fatalf("DiscoverLANIPv4Addresses returned non-IPv4 %q", ipStr)
		}
		if v4[0] == 127 || v4[0] == 0 || (v4[0] == 169 && v4[1] == 254) || v4[0] >= 224 {
			t.Fatalf("DiscoverLANIPv4Addresses leaked non-LAN IP %q", ipStr)
		}
	}

	// Port candidate selection never collides with reserved Paragrav service ports.
	cands := buildRemoteHostPortCandidates(DefaultRemoteHostPort, false, 45263)
	for _, p := range cands {
		if p == config.DefaultCorePort || p == config.DefaultWorkbenchPort ||
			p == config.DefaultGatewayPort || p == config.DefaultRemoteRelayPort ||
			p == config.DefaultRemoteRelayAlt || p == config.DefaultLocalAIPort || p == 45263 {
			t.Fatalf("candidate port %d collided with reserved/excluded port: %v", p, cands)
		}
	}

	// Reject non-loopback WorkbenchBaseURL to prevent open-proxy abuse.
	badRH := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: "http://example.com:80",
	})
	if err := badRH.Start(context.Background()); err == nil {
		_ = badRH.Stop(context.Background())
		t.Fatal("expected Start to reject non-loopback WorkbenchBaseURL")
	}
}

func TestRemoteHostAuthCookieExchangeProxyAndHTMLRewrite(t *testing.T) {
	// Mock local Workbench server on loopback.
	var wbPort int
	var wbURL string
	var gotOrigin string
	var gotCookie string

	wbMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<!doctype html><html><head><script>window.__APP_CONFIG__={"engineBaseUrl":"http://127.0.0.1:%d","enginePort":%d};window.__AG_ENDPOINTS__={"core":"http://127.0.0.1:%d"};</script></head><body>Paragrav Live Workbench</body></html>`, wbPort, wbPort, wbPort)
		case "/__paragrav_bridge/getTheme":
			gotOrigin = r.Header.Get("Origin")
			gotCookie = r.Header.Get("Cookie")
			if gotOrigin != wbURL {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"ok":false,"error":"origin mismatch"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"returnKind":"string","value":"dark"}`))
		case "/__paragrav_events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"callback\":\"__agOnSystemThemeChanged\"}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer wbMock.Close()

	wbURL = wbMock.URL
	wbPort = wbMock.Listener.Addr().(*net.TCPAddr).Port

	rh := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: wbURL,
	})
	rh.discoverLANIPsFn = func() []string { return []string{"192.168.1.42"} }

	if err := rh.Start(context.Background()); err != nil {
		t.Fatalf("RemoteHost.Start: %v", err)
	}
	defer func() {
		_ = rh.Stop(context.Background())
	}()

	st := rh.State()
	if !st.Enabled || st.Port <= 0 || len(st.Token) != 64 {
		t.Fatalf("unexpected enabled RemoteHostState: %+v", st)
	}
	wantPrimary := fmt.Sprintf("http://192.168.1.42:%d/?remote_token=%s", st.Port, st.Token)
	if st.PrimaryURL != wantPrimary {
		t.Fatalf("PrimaryURL mismatch:\n got: %s\nwant: %s", st.PrimaryURL, wantPrimary)
	}

	// Verify StatusJSON schema fields.
	var parsedStatus contracts.RemoteHostState
	if err := json.Unmarshal([]byte(rh.StatusJSON()), &parsedStatus); err != nil {
		t.Fatalf("StatusJSON invalid JSON: %v", err)
	}
	if !parsedStatus.Enabled || parsedStatus.PrimaryURL != wantPrimary {
		t.Fatalf("unexpected StatusJSON round-trip: %+v", parsedStatus)
	}

	base := fmt.Sprintf("http://127.0.0.1:%d", st.Port)
	noRedirectClient := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Unauthenticated requests must 401.
	for _, rawURL := range []string{base + "/", base + "/__paragrav_bridge/getTheme", base + "/?remote_token=deadbeef"} {
		resp, err := noRedirectClient.Get(rawURL)
		if err != nil {
			t.Fatalf("GET %s: %v", rawURL, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("GET %s: expected 401, got %d", rawURL, resp.StatusCode)
		}
	}

	// Bogus cookie must also 401.
	badCookieReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	badCookieReq.AddCookie(&http.Cookie{Name: remoteSessionCookieName, Value: "not-a-valid-session"})
	badCookieResp, err := noRedirectClient.Do(badCookieReq)
	if err != nil {
		t.Fatalf("bogus cookie req: %v", err)
	}
	_ = badCookieResp.Body.Close()
	if badCookieResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bogus session cookie, got %d", badCookieResp.StatusCode)
	}

	// 2. Valid ?remote_token= exchanges into HttpOnly SameSite=Strict cookie + 302 redirect to "/".
	pairResp, err := noRedirectClient.Get(fmt.Sprintf("%s/?remote_token=%s", base, st.Token))
	if err != nil {
		t.Fatalf("pairing GET: %v", err)
	}
	_ = pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 redirect on valid remote_token, got %d", pairResp.StatusCode)
	}
	if loc := pairResp.Header.Get("Location"); loc != "/" {
		t.Fatalf("expected redirect Location=/, got %q", loc)
	}

	var sessionCookie *http.Cookie
	for _, c := range pairResp.Cookies() {
		if c.Name == remoteSessionCookieName {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("missing %s Set-Cookie header: %v", remoteSessionCookieName, pairResp.Header.Values("Set-Cookie"))
	}
	if !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly + SameSite=Strict cookie, got HttpOnly=%v SameSite=%v", sessionCookie.HttpOnly, sessionCookie.SameSite)
	}

	// 3. Follow up with paired session cookie -> proxied HTML with LAN origin & enginePort rewritten.
	htmlReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	htmlReq.Header.Set("Accept", "text/html")
	htmlReq.AddCookie(sessionCookie)
	htmlResp, err := noRedirectClient.Do(htmlReq)
	if err != nil {
		t.Fatalf("paired GET /: %v", err)
	}
	htmlBody, _ := io.ReadAll(htmlResp.Body)
	_ = htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("paired GET /: expected 200, got %d (%s)", htmlResp.StatusCode, string(htmlBody))
	}
	wantEngineURL := fmt.Sprintf(`"engineBaseUrl":"http://127.0.0.1:%d"`, st.Port)
	wantEnginePort := fmt.Sprintf(`"enginePort":%d`, st.Port)
	if !strings.Contains(string(htmlBody), "Paragrav Live Workbench") ||
		!strings.Contains(string(htmlBody), wantEngineURL) ||
		!strings.Contains(string(htmlBody), wantEnginePort) {
		t.Fatalf("HTML loopback origin rewrite failed:\n%s", string(htmlBody))
	}

	// 4. Bridge call with LAN Origin + mixed cookies: Origin rewritten to Workbench, remote session cookie stripped, csrfToken kept.
	bridgeReq, _ := http.NewRequest(http.MethodPost, base+"/__paragrav_bridge/getTheme", strings.NewReader(`{"args":[]}`))
	bridgeReq.Header.Set("Origin", base)
	bridgeReq.Header.Set("Cookie", fmt.Sprintf("%s=%s; csrfToken=keep-me-123", remoteSessionCookieName, sessionCookie.Value))
	bridgeResp, err := noRedirectClient.Do(bridgeReq)
	if err != nil {
		t.Fatalf("paired bridge POST: %v", err)
	}
	bridgeBody, _ := io.ReadAll(bridgeResp.Body)
	_ = bridgeResp.Body.Close()
	if bridgeResp.StatusCode != http.StatusOK || !strings.Contains(string(bridgeBody), `"value":"dark"`) {
		t.Fatalf("paired bridge call failed (%d): %s", bridgeResp.StatusCode, string(bridgeBody))
	}
	if strings.Contains(gotCookie, remoteSessionCookieName) || !strings.Contains(gotCookie, "csrfToken=keep-me-123") {
		t.Fatalf("unexpected upstream Cookie header: %q", gotCookie)
	}

	// 5. ConnectedClients must track the active paired session.
	if got := rh.State().ConnectedClients; got != 1 {
		t.Fatalf("expected ConnectedClients=1, got %d", got)
	}

	// 6. Direct header auth (X-Paragrav-Remote-Token) works for SSE streaming too.
	sseReq, _ := http.NewRequest(http.MethodGet, base+"/__paragrav_events", nil)
	sseReq.Header.Set(remoteTokenHeaderName, st.Token)
	sseResp, err := noRedirectClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE header auth: %v", err)
	}
	sseBody, _ := io.ReadAll(sseResp.Body)
	_ = sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.Contains(string(sseBody), "__agOnSystemThemeChanged") {
		t.Fatalf("SSE proxy failed (%d): %s", sseResp.StatusCode, string(sseBody))
	}
}

func TestRemoteHostWebSocketTunnelAndTokenRotation(t *testing.T) {
	// Mock local Workbench accepting WebSocket upgrade on /connect-websocket and echoing frames.
	var wbURL string
	wbMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connect-websocket" || !isWSUpgradeRequest(r) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Origin") != wbURL {
			w.WriteHeader(http.StatusForbidden)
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
		_, _ = conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: mock-accept\r\n\r\n"))
		_, _ = io.Copy(conn, rw.Reader)
	}))
	defer wbMock.Close()
	wbURL = wbMock.URL

	rh := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: wbURL,
	})
	if err := rh.Start(context.Background()); err != nil {
		t.Fatalf("RemoteHost.Start: %v", err)
	}

	st := rh.State()
	base := fmt.Sprintf("http://127.0.0.1:%d", st.Port)

	// 1. Unauthenticated WebSocket upgrade must 401.
	rawUnauthWS := sendRawTCPRequest(t, st.Port,
		fmt.Sprintf("GET /connect-websocket HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", st.Port))
	if !strings.Contains(rawUnauthWS, "401 Unauthorized") {
		t.Fatalf("expected 401 on unauthenticated WS upgrade, got: %s", rawUnauthWS)
	}

	// 2. Pair to obtain session cookie.
	noRedir := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	pairResp, err := noRedir.Get(fmt.Sprintf("%s/?remote_token=%s", base, st.Token))
	if err != nil {
		t.Fatalf("pair GET: %v", err)
	}
	_ = pairResp.Body.Close()
	if len(pairResp.Cookies()) == 0 {
		t.Fatal("expected session cookie on pairing")
	}
	oldCookie := pairResp.Cookies()[0]
	oldToken := st.Token

	// 3. Open live WebSocket tunnel with paired session cookie.
	wsConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", st.Port), 3*time.Second)
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer wsConn.Close()
	_ = wsConn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = fmt.Fprintf(wsConn,
		"GET /connect-websocket HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nOrigin: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nCookie: %s=%s\r\n\r\n",
		st.Port, base, oldCookie.Name, oldCookie.Value)

	br := bufio.NewReader(wsConn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101 Switching Protocols") {
		t.Fatalf("expected 101 Switching Protocols over RemoteHost WS tunnel, got %q (err=%v)", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			break
		}
	}

	// Verify bidirectional payload relay through tunnel.
	if _, err := wsConn.Write([]byte("ping-paragrav-lan\n")); err != nil {
		t.Fatalf("write WS payload: %v", err)
	}
	echoed, err := br.ReadString('\n')
	if err != nil || echoed != "ping-paragrav-lan\n" {
		t.Fatalf("unexpected WS tunnel echo: %q (err=%v)", echoed, err)
	}

	// 4. RotateToken() generates a new token, invalidates old token & cookie, and closes old WS tunnel.
	rotated, err := rh.RotateToken()
	if err != nil {
		t.Fatalf("RotateToken: %v", err)
	}
	if rotated.Token == "" || rotated.Token == oldToken || len(rotated.Token) != 64 {
		t.Fatalf("expected distinct 64-hex rotated token, got %q", rotated.Token)
	}
	if rotated.ConnectedClients != 0 {
		t.Fatalf("expected ConnectedClients=0 immediately after RotateToken, got %d", rotated.ConnectedClients)
	}

	// Old WS tunnel must close promptly after RotateToken.
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 16)
	if _, readErr := br.Read(buf); readErr == nil {
		t.Fatal("expected old WS tunnel to be closed after RotateToken")
	}

	// Old pairing token & old session cookie must both return 401.
	oldTokResp, err := noRedir.Get(fmt.Sprintf("%s/?remote_token=%s", base, oldToken))
	if err != nil {
		t.Fatalf("old token GET: %v", err)
	}
	_ = oldTokResp.Body.Close()
	if oldTokResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old token after RotateToken, got %d", oldTokResp.StatusCode)
	}

	oldCookReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	oldCookReq.AddCookie(oldCookie)
	oldCookResp, err := noRedir.Do(oldCookReq)
	if err != nil {
		t.Fatalf("old cookie GET: %v", err)
	}
	_ = oldCookResp.Body.Close()
	if oldCookResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old session cookie after RotateToken, got %d", oldCookResp.StatusCode)
	}

	// New token pairs cleanly.
	newTokResp, err := noRedir.Get(fmt.Sprintf("%s/?remote_token=%s", base, rotated.Token))
	if err != nil {
		t.Fatalf("new token GET: %v", err)
	}
	_ = newTokResp.Body.Close()
	if newTokResp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 for new rotated token, got %d", newTokResp.StatusCode)
	}

	// 5. Clean Stop closes listener immediately and resets state.
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := rh.Stop(stopCtx); err != nil {
		t.Fatalf("RemoteHost.Stop: %v", err)
	}
	stopped := rh.State()
	if stopped.Enabled || stopped.Token != "" || stopped.PrimaryURL != "" || stopped.ConnectedClients != 0 {
		t.Fatalf("unexpected state after Stop: %+v", stopped)
	}
	if _, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", st.Port), 300*time.Millisecond); dialErr == nil {
		t.Fatal("expected TCP listener to be closed after Stop()")
	}
}

func TestGatewayRemoteHostCommands(t *testing.T) {
	wbMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer wbMock.Close()

	rh := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: wbMock.URL,
	})

	srv, _ := newTestGateway(t, func(o *Options) {
		o.RemoteHost = rh
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}
	callCmd := func(cmd string) map[string]any {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"command": cmd})
		req, _ := http.NewRequest(http.MethodPost, base+"/gateway", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(HeaderGatewayToken, srv.GatewayToken())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /gateway %s: %v", cmd, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal %s (%s): %v", cmd, string(raw), err)
		}
		return out
	}

	// Initially stopped
	st0 := callCmd("remote_host_status")
	if st0["ok"] != true {
		t.Fatalf("remote_host_status failed: %+v", st0)
	}
	if stateMap, _ := st0["state"].(map[string]any); stateMap["enabled"] != false {
		t.Fatalf("expected enabled=false initially: %+v", st0)
	}

	// Start via /gateway
	st1 := callCmd("remote_host_start")
	if st1["ok"] != true {
		t.Fatalf("remote_host_start failed: %+v", st1)
	}
	state1, _ := st1["state"].(map[string]any)
	tok1, _ := state1["token"].(string)
	if state1["enabled"] != true || len(tok1) != 64 {
		t.Fatalf("unexpected remote_host_start state: %+v", st1)
	}

	// Rotate token via /gateway
	st2 := callCmd("remote_host_rotate_token")
	if st2["ok"] != true {
		t.Fatalf("remote_host_rotate_token failed: %+v", st2)
	}
	state2, _ := st2["state"].(map[string]any)
	tok2, _ := state2["token"].(string)
	if tok2 == "" || tok2 == tok1 {
		t.Fatalf("expected rotated token different from %q, got %q", tok1, tok2)
	}

	// Stop via /gateway
	st3 := callCmd("remote_host_stop")
	if st3["ok"] != true {
		t.Fatalf("remote_host_stop failed: %+v", st3)
	}
	if state3, _ := st3["state"].(map[string]any); state3["enabled"] != false {
		t.Fatalf("expected enabled=false after stop: %+v", st3)
	}
}

func TestRemoteHostDirectAndroidInfoAndClientTracking(t *testing.T) {
	var wbPort int
	wbMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<!doctype html><html><head><script>window.__AG_DESKTOP_PLATFORM__="windows";window.__APP_CONFIG__={"engineBaseUrl":"http://127.0.0.1:%d","enginePort":%d};</script></head><body>BYOK Workbench</body></html>`, wbPort, wbPort)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer wbMock.Close()
	wbPort = wbMock.Listener.Addr().(*net.TCPAddr).Port

	rh := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: wbMock.URL,
		DeviceName:       "Workstation-BYOK",
		AuthModeProvider: func() string { return "byok_only" },
	})
	if err := rh.Start(context.Background()); err != nil {
		t.Fatalf("RemoteHost.Start: %v", err)
	}
	defer func() { _ = rh.Stop(context.Background()) }()

	st := rh.State()
	base := fmt.Sprintf("http://127.0.0.1:%d", st.Port)
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. /__paragrav_remote_info must reject unauthenticated and wrong-token calls with 401.
	for _, tok := range []string{"", "wrong-token-value"} {
		req, _ := http.NewRequest(http.MethodGet, base+remoteInfoPath, nil)
		if tok != "" {
			req.Header.Set(remoteTokenHeaderName, tok)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", remoteInfoPath, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for tok=%q, got %d", tok, resp.StatusCode)
		}
	}

	// 2. Authenticated /__paragrav_remote_info returns BYOK-only metadata and does NOT inflate ConnectedClients.
	infoReq, _ := http.NewRequest(http.MethodGet, base+remoteInfoPath, nil)
	infoReq.Header.Set(remoteTokenHeaderName, st.Token)
	infoReq.Header.Set(remoteClientHeaderName, "android-direct")
	infoResp, err := client.Do(infoReq)
	if err != nil {
		t.Fatalf("GET %s authed: %v", remoteInfoPath, err)
	}
	infoBytes, _ := io.ReadAll(infoResp.Body)
	_ = infoResp.Body.Close()
	if infoResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on %s, got %d (%s)", remoteInfoPath, infoResp.StatusCode, string(infoBytes))
	}
	var info map[string]any
	if err := json.Unmarshal(infoBytes, &info); err != nil {
		t.Fatalf("invalid JSON from %s: %v", remoteInfoPath, err)
	}
	if info["ok"] != true || info["name"] != "Workstation-BYOK" || info["authMode"] != "byok_only" || info["mode"] != "direct" {
		t.Fatalf("unexpected remote info payload: %+v", info)
	}
	if got := rh.State().ConnectedClients; got != 0 {
		t.Fatalf("passive /__paragrav_remote_info probe must not inflate ConnectedClients, got %d", got)
	}

	// 3. Interactive GET / with X-Paragrav-Client: android-direct strips Windows desktop platform and tracks client.
	htmlReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	htmlReq.Header.Set(remoteTokenHeaderName, st.Token)
	htmlReq.Header.Set(remoteClientHeaderName, "android-direct")
	htmlReq.Header.Set(remoteClientIDHeader, "agy-direct-test-client-1")
	htmlResp, err := client.Do(htmlReq)
	if err != nil {
		t.Fatalf("GET / android-direct: %v", err)
	}
	htmlBytes, _ := io.ReadAll(htmlResp.Body)
	_ = htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on android-direct GET /, got %d", htmlResp.StatusCode)
	}
	htmlStr := string(htmlBytes)
	if !strings.Contains(htmlStr, `window.__AG_LAN_REMOTE_CLIENT__=true;window.__AG_DIRECT_REMOTE__=true;`) {
		t.Fatalf("expected __AG_DIRECT_REMOTE__ injection in android-direct HTML, got:\n%s", htmlStr)
	}
	if strings.Contains(htmlStr, `window.__AG_DESKTOP_PLATFORM__="windows"`) {
		t.Fatalf("android-direct HTML must not set __AG_DESKTOP_PLATFORM__=\"windows\", got:\n%s", htmlStr)
	}
	if got := rh.State().ConnectedClients; got != 1 {
		t.Fatalf("expected ConnectedClients=1 after android-direct session, got %d", got)
	}

	// 4. RotateToken clears direct-header client session and invalidates old token.
	rotated, err := rh.RotateToken()
	if err != nil {
		t.Fatalf("RotateToken: %v", err)
	}
	if rotated.ConnectedClients != 0 {
		t.Fatalf("expected ConnectedClients=0 after RotateToken, got %d", rotated.ConnectedClients)
	}
	oldInfoReq, _ := http.NewRequest(http.MethodGet, base+remoteInfoPath, nil)
	oldInfoReq.Header.Set(remoteTokenHeaderName, st.Token)
	oldInfoResp, err := client.Do(oldInfoReq)
	if err != nil {
		t.Fatalf("old token info req: %v", err)
	}
	_ = oldInfoResp.Body.Close()
	if oldInfoResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for rotated old token, got %d", oldInfoResp.StatusCode)
	}
}

func TestRemoteHostSecurityHardeningDirectCookieOriginHostAndRedirect(t *testing.T) {
	wb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(remoteTokenHeaderName) != "" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("leaked remote token header"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head></head><body>ok</body></html>"))
	}))
	defer wb.Close()

	rh := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: wb.URL,
	})
	if err := rh.Start(context.Background()); err != nil {
		t.Fatalf("RemoteHost.Start: %v", err)
	}
	defer func() { _ = rh.Stop(context.Background()) }()

	st := rh.State()
	base := fmt.Sprintf("http://127.0.0.1:%d", st.Port)
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// 1. Direct-header client registers in rh.directClients (NOT rh.sessions).
	directReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	directReq.Header.Set(remoteTokenHeaderName, st.Token)
	directReq.Header.Set(remoteClientHeaderName, "android-direct")
	directResp, err := client.Do(directReq)
	if err != nil {
		t.Fatalf("direct GET /: %v", err)
	}
	_ = directResp.Body.Close()
	if directResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on direct GET / (and no leaked token), got %d", directResp.StatusCode)
	}

	// 2. C1: Spoofed cookie `direct:127.0.0.1` MUST be rejected with 401.
	spoofReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	spoofReq.AddCookie(&http.Cookie{Name: remoteSessionCookieName, Value: "direct:127.0.0.1"})
	spoofResp, err := client.Do(spoofReq)
	if err != nil {
		t.Fatalf("spoof GET /: %v", err)
	}
	_ = spoofResp.Body.Close()
	if spoofResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("C1 regression: direct:<IP> cookie must return 401, got %d", spoofResp.StatusCode)
	}

	// 3. H15: Cross-port Origin mismatch MUST be rejected with 403.
	originReq, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	originReq.Header.Set(remoteTokenHeaderName, st.Token)
	originReq.Header.Set("Origin", "http://127.0.0.1:3000")
	originResp, err := client.Do(originReq)
	if err != nil {
		t.Fatalf("origin mismatch GET /: %v", err)
	}
	_ = originResp.Body.Close()
	if originResp.StatusCode != http.StatusForbidden {
		t.Fatalf("H15 regression: cross-port Origin must return 403, got %d", originResp.StatusCode)
	}

	// 4. H16: Malformed Host header with JS/CRLF injection MUST return 400.
	badHostReq := httptest.NewRequest(http.MethodGet, "/?remote_token="+st.Token, nil)
	badHostReq.Host = `evil.com";alert(1)//`
	badHostRec := httptest.NewRecorder()
	rh.serveHTTP(badHostRec, badHostReq)
	if badHostRec.Code != http.StatusBadRequest {
		t.Fatalf("H16 regression: malformed Host header must return 400, got %d", badHostRec.Code)
	}

	// 5. M10: Open-redirect via `/\evil.com?remote_token=...` MUST normalize Location to `/`.
	redirReq := httptest.NewRequest(http.MethodGet, `/\evil.com?remote_token=`+st.Token, nil)
	redirReq.Host = fmt.Sprintf("127.0.0.1:%d", st.Port)
	redirRec := httptest.NewRecorder()
	rh.serveHTTP(redirRec, redirReq)
	if redirRec.Code != http.StatusFound || redirRec.Header().Get("Location") != "/" {
		t.Fatalf("M10 regression: expected 302 Location=/, got %d Location=%q", redirRec.Code, redirRec.Header().Get("Location"))
	}
}

func TestRemoteHostHTTPSTunnelProxyHeadersAndOnStop(t *testing.T) {
	wb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<script>var u="http://%s/api";var ws="ws://%s/ws";window.__AG_DESKTOP_PLATFORM__="windows";</script>`, r.Host, r.Host)
	}))
	defer wb.Close()

	stoppedCalled := 0
	rh := NewRemoteHost(RemoteHostOptions{
		BindHost:         "127.0.0.1",
		EphemeralPort:    true,
		WorkbenchBaseURL: wb.URL,
	})
	rh.SetOnStop(func() { stoppedCalled++ })
	if err := rh.Start(context.Background()); err != nil {
		t.Fatalf("RemoteHost.Start: %v", err)
	}
	defer func() { _ = rh.Stop(context.Background()) }()
	st := rh.State()

	// 1. Loopback proxy carrying X-Forwarded-Proto: https gets Secure cookie.
	pairReq := httptest.NewRequest(http.MethodGet, "/?remote_token="+st.Token, nil)
	pairReq.RemoteAddr = "127.0.0.1:54321"
	pairReq.Host = "demo-tunnel.trycloudflare.com"
	pairReq.Header.Set("X-Forwarded-Proto", "https")
	pairRec := httptest.NewRecorder()
	rh.serveHTTP(pairRec, pairReq)
	if pairRec.Code != http.StatusFound {
		t.Fatalf("expected 302 pairing redirect, got %d", pairRec.Code)
	}
	cookies := pairRec.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].Secure {
		t.Fatalf("expected Secure session cookie behind HTTPS tunnel, got %+v", cookies)
	}

	// 2. Origin https://demo-tunnel.trycloudflare.com passes when forwarded from loopback.
	okReq := httptest.NewRequest(http.MethodGet, "/", nil)
	okReq.RemoteAddr = "127.0.0.1:54321"
	okReq.Host = "demo-tunnel.trycloudflare.com"
	okReq.Header.Set("Origin", "https://demo-tunnel.trycloudflare.com")
	okReq.Header.Set("Cf-Visitor", `{"scheme":"https"}`)
	okReq.Header.Set(remoteTokenHeaderName, st.Token)
	okRec := httptest.NewRecorder()
	rh.serveHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 behind Cloudflare HTTPS tunnel, got %d body=%s", okRec.Code, okRec.Body.String())
	}
	body := okRec.Body.String()
	if !strings.Contains(body, "https://demo-tunnel.trycloudflare.com/api") || !strings.Contains(body, "wss://demo-tunnel.trycloudflare.com/ws") {
		t.Fatalf("expected https/wss rewrite in HTML body, got: %s", body)
	}

	// 3. Non-loopback client spoofing X-Forwarded-Proto: https MUST be rejected (403).
	spoofReq := httptest.NewRequest(http.MethodGet, "/", nil)
	spoofReq.RemoteAddr = "192.168.1.55:54321"
	spoofReq.Host = "demo-tunnel.trycloudflare.com"
	spoofReq.Header.Set("Origin", "https://demo-tunnel.trycloudflare.com")
	spoofReq.Header.Set("X-Forwarded-Proto", "https")
	spoofReq.Header.Set(remoteTokenHeaderName, st.Token)
	spoofRec := httptest.NewRecorder()
	rh.serveHTTP(spoofRec, spoofReq)
	if spoofRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when non-loopback client spoofs X-Forwarded-Proto: https, got %d", spoofRec.Code)
	}

	// 4. Stop invokes OnStop hook exactly once.
	if err := rh.Stop(context.Background()); err != nil {
		t.Fatalf("RemoteHost.Stop: %v", err)
	}
	if stoppedCalled != 1 {
		t.Fatalf("expected OnStop called once, got %d", stoppedCalled)
	}
}

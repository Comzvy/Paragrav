package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// ---------------------------------------------------------------------------
// Test Doubles (Win32Host & EventPublisher)
// ---------------------------------------------------------------------------

type mockWin32Host struct {
	mu           sync.Mutex
	clipboard    string
	openedURLs   []string
	keepScreenOn bool
	notifs       []string
	cancelled    []string
}

func (m *mockWin32Host) GetSystemTheme() string         { return "dark" }
func (m *mockWin32Host) SetTitleBarTheme(dark bool)     {}
func (m *mockWin32Host) OpenLocalFile(abs string) error { return nil }
func (m *mockWin32Host) PickDirectory(title, init string) (string, error) {
	return "", nil
}
func (m *mockWin32Host) PickModelFile(title, init string) (string, error) {
	return "", nil
}
func (m *mockWin32Host) IsForeground() bool         { return true }
func (m *mockWin32Host) EvalJS(script string) error { return nil }
func (m *mockWin32Host) SetKeepScreenOn(en bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keepScreenOn = en
	return nil
}
func (m *mockWin32Host) ReadClipboard() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clipboard, nil
}
func (m *mockWin32Host) WriteClipboard(text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clipboard = text
	return nil
}
func (m *mockWin32Host) OpenExternalURL(rawURL string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.openedURLs = append(m.openedURLs, rawURL)
	return nil
}
func (m *mockWin32Host) ShowNotification(tag, title, body string, silent bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifs = append(m.notifs, fmt.Sprintf("%s:%s:%s:%v", tag, title, body, silent))
	return nil
}
func (m *mockWin32Host) CancelNotification(tag string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelled = append(m.cancelled, tag)
	return nil
}
func (m *mockWin32Host) SystemInfo(storagePath string) contracts.SystemInfoSnapshot {
	return contracts.SystemInfoSnapshot{
		OK:            true,
		OS:            "windows",
		Arch:          "amd64",
		Battery:       88,
		Charging:      true,
		Network:       "ethernet",
		StorageFreeMB: 42000,
		MemoryFreeMB:  8192,
		TotalRAMMB:    16384,
		AvailRAMMB:    8192,
		CPUCores:      8,
	}
}

type mockEventPublisher struct {
	mu     sync.Mutex
	events []contracts.BridgeEvent
}

func (p *mockEventPublisher) Publish(ev contracts.BridgeEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, ev)
}

func (p *mockEventPublisher) Subscribe() (<-chan contracts.BridgeEvent, func()) {
	ch := make(chan contracts.BridgeEvent)
	return ch, func() { close(ch) }
}

func (p *mockEventPublisher) Snapshot() []contracts.BridgeEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := make([]contracts.BridgeEvent, len(p.events))
	copy(cp, p.events)
	return cp
}

func newTestGateway(t *testing.T, optsModifier func(*Options)) (*Server, *config.Paths) {
	t.Helper()
	tmpDir := t.TempDir()
	paths, err := config.ResolvePaths(tmpDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	opts := Options{
		Paths:    paths,
		PortPlan: config.PortPlan{GatewayPort: 0, LocalAIPort: config.DefaultLocalAIPort},
		Tokens:   tokens,
	}
	if optsModifier != nil {
		optsModifier(&opts)
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	})
	return srv, paths
}

func sendRawTCPRequest(t *testing.T, port int, rawReq string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(rawReq)); err != nil {
		t.Fatalf("write raw request: %v", err)
	}
	respBytes, _ := io.ReadAll(conn)
	return string(respBytes)
}

// ---------------------------------------------------------------------------
// 1. Lifecycle, Binding, Token & Port File Publishing
// ---------------------------------------------------------------------------

func TestStartPublishesTokenAndPortFiles(t *testing.T) {
	// Verify fallback port candidate ordering never collides with Remote Relay 45262/45264.
	for _, pref := range []int{45260, 45261, 45262, 45264, 45266, 45268, 50000} {
		cands := BuildBindPortCandidates(pref)
		if len(cands) < 2 || cands[len(cands)-1] != 0 {
			t.Fatalf("candidates for %d should end with ephemeral 0: %v", pref, cands)
		}
		for _, c := range cands {
			if c == config.DefaultRemoteRelayPort || c == config.DefaultRemoteRelayAlt {
				t.Fatalf("candidate %d collides with reserved Remote Relay port for preferred %d", c, pref)
			}
		}
	}

	srv, paths := newTestGateway(t, nil)
	if !srv.IsReady() {
		t.Fatal("expected IsReady() immediately after Start()")
	}
	if srv.Port() <= 0 {
		t.Fatalf("expected bound port > 0, got %d", srv.Port())
	}

	rawTok, err := os.ReadFile(paths.GatewayTokenFile)
	if err != nil {
		t.Fatalf("read gateway.token: %v", err)
	}
	tok := strings.TrimSpace(string(rawTok))
	if len(tok) != 64 || tok != srv.GatewayToken() {
		t.Fatalf("unexpected gateway.token content: len=%d match=%v", len(tok), tok == srv.GatewayToken())
	}

	rawPort, err := os.ReadFile(paths.GatewayPortFile)
	if err != nil {
		t.Fatalf("read gateway.port: %v", err)
	}
	portNum, err := strconv.Atoi(strings.TrimSpace(string(rawPort)))
	if err != nil || portNum != srv.Port() {
		t.Fatalf("gateway.port mismatch: file=%q server=%d", string(rawPort), srv.Port())
	}
}

// ---------------------------------------------------------------------------
// 2. Security Guards: Auth, Origin 403, 64 MiB Body Limit 413
// ---------------------------------------------------------------------------

func TestAuthGatingAndConstantTimeTokens(t *testing.T) {
	// Verify path classification helper directly.
	mustGate := []string{
		"/gateway",
		"/gateway/status",
		"/gateway/logs?tail=10",
		"/gateway/commands",
		"/gateway/crash",
		"/v1",
		"/v1/models",
		"/v1/models?pageSize=50",
		"/models",
		"/v1/chat/completions",
		"/chat/completions",
		"/v1/messages",
		"/messages",
		"/v1beta",
		"/v1beta/models",
		"/v1beta/models/gemini-2.5-flash:generateContent",
		"//gateway/status",
		"/foo/../v1/models",
	}
	for _, p := range mustGate {
		if !IsAuthRequiredPath(p) {
			t.Errorf("expected IsAuthRequiredPath(%q) = true", p)
		}
	}
	if IsAuthRequiredPath("/cloudcode/v1internal:fetchAvailableModels") {
		t.Error("expected /cloudcode/* NOT to require gateway token")
	}

	// Verify fail-closed before Start() when Paths is configured.
	tmpDir := t.TempDir()
	paths, _ := config.ResolvePaths(tmpDir)
	_ = paths.EnsureDirs()
	unstarted, err := New(Options{Paths: paths})
	if err != nil {
		t.Fatalf("New unstarted: %v", err)
	}
	reqUnstarted := httptest.NewRequest(http.MethodGet, "/gateway/status", nil)
	reqUnstarted.Host = "127.0.0.1:45260"
	reqUnstarted.Header.Set(HeaderGatewayToken, unstarted.GatewayToken())
	recUnstarted := httptest.NewRecorder()
	unstarted.Handler().ServeHTTP(recUnstarted, reqUnstarted)
	if recUnstarted.Code != http.StatusUnauthorized {
		t.Fatalf("expected fail-closed 401 before Start() publishes token file, got %d", recUnstarted.Code)
	}

	// Live server auth verification.
	srv, _ := newTestGateway(t, nil)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated requests on gated paths must 401.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/gateway/status", ""},
		{http.MethodGet, "/gateway/logs", ""},
		{http.MethodGet, "/gateway/commands", ""},
		{http.MethodGet, "/gateway/crash", ""},
		{http.MethodPost, "/gateway", `{}`},
		{http.MethodGet, "/v1/models", ""},
		{http.MethodGet, "/models", ""},
		{http.MethodGet, "/v1beta/models", ""},
		{http.MethodPost, "/v1/chat/completions", `{}`},
		{http.MethodPost, "/chat/completions", `{}`},
		{http.MethodPost, "/v1/messages", `{}`},
		{http.MethodPost, "/messages", `{}`},
		{http.MethodPost, "/v1beta/models/gemini-2.5-flash:generateContent", `{}`},
	} {
		req, _ := http.NewRequest(tc.method, base+tc.path, strings.NewReader(tc.body))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s without token: expected 401, got %d", tc.method, tc.path, resp.StatusCode)
		}
	}

	// Wrong token must 401.
	reqBad, _ := http.NewRequest(http.MethodGet, base+"/gateway/status", nil)
	reqBad.Header.Set(HeaderGatewayToken, "deadbeef")
	respBad, err := client.Do(reqBad)
	if err != nil {
		t.Fatalf("bad token req: %v", err)
	}
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: expected 401, got %d", respBad.StatusCode)
	}

	// Valid token accepted via all three headers: X-Agy-Gateway-Token, Authorization: Bearer, x-goog-api-key.
	for _, hdr := range []struct {
		name string
		val  string
	}{
		{HeaderGatewayToken, srv.GatewayToken()},
		{HeaderAuthorization, "Bearer " + srv.GatewayToken()},
		{HeaderAuthorization, "bearer " + srv.GatewayToken()},
		{HeaderGoogAPIKey, srv.GatewayToken()},
	} {
		req, _ := http.NewRequest(http.MethodGet, base+"/gateway/status", nil)
		req.Header.Set(hdr.name, hdr.val)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("valid auth via %s: %v", hdr.name, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("valid auth via %s: expected 200, got %d (%s)", hdr.name, resp.StatusCode, string(body))
		}
		if !strings.Contains(string(body), `"status":"online"`) {
			t.Fatalf("unexpected /gateway/status body: %s", string(body))
		}
	}
}

func TestSecurityGuardsOrigin403AndBodyLimit413(t *testing.T) {
	srv, _ := newTestGateway(t, nil)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Origin 403 JSON on authenticated, unauthenticated, cloudcode, and CONNECT.
	for _, originVal := range []string{"https://evil.example", "null", "http://127.0.0.1:45259"} {
		for _, path := range []string{"/gateway/status", "/v1/models", "/cloudcode/v1internal:fetchAvailableModels"} {
			req, _ := http.NewRequest(http.MethodGet, base+path, nil)
			req.Header.Set("Origin", originVal)
			req.Header.Set(HeaderGatewayToken, srv.GatewayToken())
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("Origin=%q %s: %v", originVal, path, err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("Origin=%q %s: expected 403, got %d (%s)", originVal, path, resp.StatusCode, string(body))
			}
			if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") || !strings.Contains(string(body), `"forbidden origin"`) {
				t.Fatalf("expected 403 JSON body, got ct=%q body=%s", resp.Header.Get("Content-Type"), string(body))
			}
		}
	}

	// Origin 403 on CONNECT as well.
	rawConnectOrigin := sendRawTCPRequest(t, srv.Port(),
		"CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\nOrigin: https://evil.example\r\nConnection: close\r\n\r\n")
	if !strings.Contains(rawConnectOrigin, "403 Forbidden") || !strings.Contains(rawConnectOrigin, `"forbidden origin"`) {
		t.Fatalf("expected 403 JSON on CONNECT with Origin, got: %s", rawConnectOrigin)
	}

	rawConnectUnauth := sendRawTCPRequest(t, srv.Port(),
		"CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\nConnection: close\r\n\r\n")
	if !strings.Contains(rawConnectUnauth, "401") || !strings.Contains(rawConnectUnauth, `"unauthorized"`) {
		t.Fatalf("expected 401 JSON on CONNECT without gateway token, got: %s", rawConnectUnauth)
	}
	basic := base64.StdEncoding.EncodeToString([]byte("agy:" + srv.GatewayToken()))
	rawConnectProxyAuth := sendRawTCPRequest(t, srv.Port(),
		"CONNECT 127.0.0.1:1 HTTP/1.1\r\nHost: 127.0.0.1:1\r\nProxy-Authorization: Basic "+basic+"\r\nConnection: close\r\n\r\n")
	if !strings.Contains(rawConnectProxyAuth, "403 Forbidden") {
		t.Fatalf("expected 403 on CONNECT with Proxy-Authorization to blocked loopback, got: %s", rawConnectProxyAuth)
	}

	// 2. 64 MiB Content-Length limit -> HTTP 413 JSON (fast raw header check).
	if MaxRequestBodyBytes != 64*1024*1024 {
		t.Fatalf("expected MaxRequestBodyBytes = 64 MiB, got %d", MaxRequestBodyBytes)
	}
	oversizedLen := MaxRequestBodyBytes + 1
	rawOversized := sendRawTCPRequest(t, srv.Port(),
		fmt.Sprintf("POST /gateway HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nX-Agy-Gateway-Token: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
			srv.Port(), srv.GatewayToken(), oversizedLen))
	if !strings.Contains(rawOversized, "413") || !strings.Contains(rawOversized, `"payload too large"`) {
		t.Fatalf("expected 413 JSON for Content-Length > 64 MiB, got: %s", rawOversized)
	}

	// 3. Streaming/chunked body exceeding limit -> HTTP 413 JSON (using smaller limit override for instant test).
	smallSrv, _ := newTestGateway(t, func(o *Options) {
		o.MaxRequestBodyBytes = 1024
	})
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(bytes.Repeat([]byte("A"), 2048))
		_ = pw.Close()
	}()
	chunkReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/gateway", smallSrv.Port()), pr)
	chunkReq.ContentLength = -1 // Force chunked transfer encoding
	chunkReq.Header.Set(HeaderGatewayToken, smallSrv.GatewayToken())
	chunkResp, err := client.Do(chunkReq)
	if err != nil {
		t.Fatalf("chunked oversized req: %v", err)
	}
	chunkBody, _ := io.ReadAll(chunkResp.Body)
	_ = chunkResp.Body.Close()
	if chunkResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized chunked body, got %d (%s)", chunkResp.StatusCode, string(chunkBody))
	}
	if !strings.Contains(string(chunkBody), `"payload too large"`) {
		t.Fatalf("unexpected 413 JSON body: %s", string(chunkBody))
	}
}

// ---------------------------------------------------------------------------
// 3. SSRF-Guarded Forward Proxy (CONNECT & Absolute-URI http://)
// ---------------------------------------------------------------------------

func TestSSRFBlockingUnitAndLiveProxy(t *testing.T) {
	blockedIPs := []string{
		"0.0.0.0",
		"0.1.2.3",
		"127.0.0.1",
		"127.255.255.254",
		"10.0.0.1",
		"10.255.255.254",
		"172.16.0.1",
		"172.31.255.254",
		"192.168.0.1",
		"192.168.255.254",
		"169.254.169.254", // AWS/GCP/Azure IMDS
		"169.254.0.1",
		"100.64.0.1",      // CGNAT start
		"100.100.100.200", // Alibaba IMDS inside CGNAT
		"100.127.255.254", // CGNAT end
		"224.0.0.1",       // Multicast
		"239.255.255.250", // Multicast
		"240.0.0.1",       // Reserved
		"255.255.255.255", // Broadcast
		"::",
		"::1",
		"fe80::1",
		"febf::ffff",
		"fc00::1",
		"fd00:ec2::254", // AWS IPv6 IMDS
		"ff02::1",       // IPv6 multicast
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:100.64.0.1",
		"::ffff:10.0.0.5",
		"64:ff9b::169.254.169.254", // NAT64 IMDS
		"64:ff9b::100.64.1.1",      // NAT64 CGNAT
		"2002:a9fe:a9fe::1",        // 6to4 IMDS
	}
	for _, s := range blockedIPs {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("failed to parse test IP %q", s)
		}
		if !IsBlockedProxyIP(ip) {
			t.Errorf("expected IsBlockedProxyIP(%q) = true", s)
		}
	}

	allowedIPs := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"100.63.255.255",
		"100.128.0.1",
		"172.15.255.255",
		"172.32.0.1",
		"2606:2800:220:1:248:1893:25c8:1946",
	}
	for _, s := range allowedIPs {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("failed to parse test IP %q", s)
		}
		if IsBlockedProxyIP(ip) {
			t.Errorf("expected IsBlockedProxyIP(%q) = false (public IP)", s)
		}
	}

	for _, h := range []string{"localhost", "foo.localhost", "metadata.google.internal", "fe80::1%eth0", "0.0.0.0", "::1"} {
		if !IsBlockedProxyHostname(h) {
			t.Errorf("expected IsBlockedProxyHostname(%q) = true", h)
		}
	}

	// Live SSRF blocking on CONNECT and absolute-URI http:// (including mixed DNS resolution).
	srv, _ := newTestGateway(t, nil)
	srv.proxyResolverForTest = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "dual-cgnat.test":
			return []net.IPAddr{
				{IP: net.ParseIP("93.184.216.34")},
				{IP: net.ParseIP("100.64.1.9")},
			}, nil
		case "dual-linklocal-v6.test":
			return []net.IPAddr{
				{IP: net.ParseIP("93.184.216.34")},
				{IP: net.ParseIP("fe80::1234")},
			}, nil
		case "rebind-loopback.test":
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		default:
			return nil, errors.New("nxdomain")
		}
	}

	connectBlocked := []string{
		fmt.Sprintf("127.0.0.1:%d", srv.Port()),
		"localhost:443",
		"10.0.0.1:443",
		"172.16.1.2:443",
		"192.168.1.1:443",
		"169.254.169.254:80",
		"100.64.0.1:443",
		"224.0.0.1:443",
		"0.0.0.0:443",
		"[::1]:443",
		"[fe80::1]:443",
		"dual-cgnat.test:443",
		"dual-linklocal-v6.test:443",
		"rebind-loopback.test:443",
	}
	for _, target := range connectBlocked {
		raw := sendRawTCPRequest(t, srv.Port(),
			fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nX-Agy-Gateway-Token: %s\r\nConnection: close\r\n\r\n", target, target, srv.GatewayToken()))
		if !strings.Contains(raw, "403 Forbidden") {
			t.Fatalf("CONNECT %s: expected 403 Forbidden, got: %s", target, raw)
		}
	}

	httpBlocked := []string{
		fmt.Sprintf("http://127.0.0.1:%d/gateway/status", srv.Port()),
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/internal",
		"http://10.1.2.3/admin",
		"http://[fe80::1]/meta",
		"http://dual-cgnat.test/probe",
		"http://dual-linklocal-v6.test/probe",
	}
	for _, targetURL := range httpBlocked {
		raw := sendRawTCPRequest(t, srv.Port(),
			fmt.Sprintf("GET %s HTTP/1.1\r\nHost: example.com\r\nX-Agy-Gateway-Token: %s\r\nConnection: close\r\n\r\n", targetURL, srv.GatewayToken()))
		if !strings.Contains(raw, "403 Forbidden") {
			t.Fatalf("GET %s: expected 403 Forbidden, got: %s", targetURL, raw)
		}
	}

	// Verify positive CONNECT tunnel & HTTP forward proxy end-to-end when loopback allowed strictly for test.
	echoTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Proxy-Echo", "ok")
		_, _ = w.Write([]byte("proxied:" + r.URL.Path))
	}))
	defer echoTarget.Close()

	srv.proxyAllowPrivateForTest = true
	// Absolute-URI HTTP forward proxy
	rawFwd := sendRawTCPRequest(t, srv.Port(),
		fmt.Sprintf("GET %s/hello HTTP/1.1\r\nHost: %s\r\nX-Agy-Gateway-Token: %s\r\nConnection: close\r\n\r\n", echoTarget.URL, echoTarget.Listener.Addr().String(), srv.GatewayToken()))
	if !strings.Contains(rawFwd, "200 OK") || !strings.Contains(rawFwd, "proxied:/hello") {
		t.Fatalf("expected proxied 200 OK, got: %s", rawFwd)
	}

	// CONNECT tunnel to echo HTTP server
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", srv.Port()), 3*time.Second)
	if err != nil {
		t.Fatalf("dial gateway for CONNECT: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	addr := echoTarget.Listener.Addr().String()
	_, _ = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nX-Agy-Gateway-Token: %s\r\n\r\n", addr, addr, srv.GatewayToken())
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "200 Connection Established") {
		t.Fatalf("expected 200 Connection Established, got %q (err=%v)", statusLine, err)
	}
	// Consume blank line after CONNECT headers
	for {
		line, err := br.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			break
		}
	}
	// Send HTTP request through the established CONNECT tunnel
	_, _ = fmt.Fprintf(conn, "GET /tunnel-ok HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", addr)
	tunnelResp, _ := io.ReadAll(br)
	if !strings.Contains(string(tunnelResp), "proxied:/tunnel-ok") {
		t.Fatalf("expected tunnel payload 'proxied:/tunnel-ok', got: %s", string(tunnelResp))
	}
}

// ---------------------------------------------------------------------------
// 4. Embedded /cloudcode/* HybridProxyServer Mount & Hot ReloadConfig()
// ---------------------------------------------------------------------------

func TestEmbeddedCloudCodeMountAndHotReload(t *testing.T) {
	// Mock Google CloudCode upstream
	cloudCodeMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "fetchAvailableModels") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"models": {
					"gemini-2.5-pro": {
						"displayName": "Gemini 2.5 Pro",
						"model": "MODEL_GEMINI_25_PRO",
						"quotaInfo": {"remainingFraction": 1.0}
					}
				},
				"agentModelSorts": [{"displayName":"Recommended","groups":[{"modelIds":["gemini-2.5-pro"]}]}]
			}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer cloudCodeMock.Close()

	// Mock BYOK OpenAI upstream
	openAIMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{
				"id": "chatcmpl-cc-1",
				"object": "chat.completion",
				"model": %q,
				"choices": [{"index":0,"message":{"role":"assistant","content":"hello from embedded hybrid byok"},"finish_reason":"stop"}],
				"usage": {"prompt_tokens":10,"completion_tokens":6,"total_tokens":16}
			}`, req["model"])
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer openAIMock.Close()

	srv, paths := newTestGateway(t, func(o *Options) {
		o.CloudCodeHosts = []string{cloudCodeMock.URL}
	})

	// Configure active OpenAI BYOK profile via SaveAIConfigJSON
	cfgJSON := fmt.Sprintf(`{
		"schemaVersion": 2,
		"enabled": true,
		"activeProfileId": "prof_oai",
		"profiles": [{
			"id": "prof_oai",
			"name": "Mock OpenAI",
			"providerId": "openai",
			"apiKey": "sk-test-12345678",
			"baseUrl": %q,
			"wireProtocol": "openai",
			"enabled": true,
			"models": [
				{"modelId": "gpt-4.1", "displayName": "GPT-4.1", "enabled": true, "maxTokens": 128000, "maxOutputTokens": 16384}
			]
		}]
	}`, openAIMock.URL+"/v1")
	if ok, err := srv.SaveAIConfigJSON(cfgJSON); !ok || err != nil {
		t.Fatalf("SaveAIConfigJSON: ok=%v err=%v", ok, err)
	}

	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	ccPathTok := byok.DeriveCloudCodePathToken(srv.GatewayToken())
	ccBase := base + "/cloudcode/" + ccPathTok
	client := &http.Client{Timeout: 5 * time.Second}

	// 0. Unauthenticated bare /cloudcode/* MUST fail closed with 401 Unauthorized.
	unauthReq, _ := http.NewRequest(http.MethodPost, base+"/cloudcode/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	unauthReq.Header.Set("Content-Type", "application/json")
	unauthResp, err := client.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth fetchAvailableModels: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /cloudcode/*, got %d", unauthResp.StatusCode)
	}

	// 1. /cloudcode/k<32-hex>/v1internal:fetchAvailableModels injects BYOK model
	req, _ := http.NewRequest(http.MethodPost, ccBase+"/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("fetchAvailableModels: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /cloudcode/k.../v1internal:fetchAvailableModels, got %d: %s", resp.StatusCode, string(body))
	}
	if !strings.Contains(string(body), "agy-byok::auto::gpt-4.1") {
		t.Fatalf("expected injected BYOK model in catalog, got: %s", string(body))
	}

	// 2. /cloudcode/k<32-hex>/s1/v1internal:generateContent routes BYOK model directly to OpenAI mock
	genReqBody := `{"model":"agy-byok::auto::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`
	genReq, _ := http.NewRequest(http.MethodPost, ccBase+"/s1/v1internal:generateContent", strings.NewReader(genReqBody))
	genReq.Header.Set("Content-Type", "application/json")
	genResp, err := client.Do(genReq)
	if err != nil {
		t.Fatalf("cloudcode generateContent: %v", err)
	}
	genBody, _ := io.ReadAll(genResp.Body)
	_ = genResp.Body.Close()
	if genResp.StatusCode != http.StatusOK || !strings.Contains(string(genBody), "hello from embedded hybrid byok") {
		t.Fatalf("unexpected cloudcode generateContent response (%d): %s", genResp.StatusCode, string(genBody))
	}

	// 3. Hot ReloadConfig() after external disk write to byok-config.json
	updatedCfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "prof_oai",
		"profiles": []any{
			map[string]any{
				"id":           "prof_oai",
				"name":         "Mock OpenAI",
				"providerId":   "openai",
				"apiKey":       "sk-test-12345678",
				"baseUrl":      openAIMock.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"models": []any{
					map[string]any{"modelId": "gpt-4.1-hotreload", "displayName": "GPT-4.1 Hot", "enabled": true, "maxTokens": 128000, "maxOutputTokens": 16384},
				},
			},
		},
	}
	if _, err := byok.SaveStoredState(paths.BYOKConfigFile, updatedCfg, map[string]int{}); err != nil {
		t.Fatalf("external SaveStoredState: %v", err)
	}
	if err := srv.ReloadConfig(); err != nil {
		t.Fatalf("ReloadConfig: %v", err)
	}

	// Also verify header-authenticated /cloudcode/* works.
	req2, _ := http.NewRequest(http.MethodPost, base+"/cloudcode/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("fetchAvailableModels after reload: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(string(body2), "agy-byok::auto::gpt-4.1-hotreload") {
		t.Fatalf("expected hot-reloaded model in catalog, got: %s", string(body2))
	}
}

// ---------------------------------------------------------------------------
// 5. Pure-BYOK & Local AI Router (/v1/models, /v1/chat/completions, /v1/messages, /v1beta/*)
// ---------------------------------------------------------------------------

func TestPureBYOKModelsChatFailoverAndLocalAI(t *testing.T) {
	// Primary mock fails with 429 quota exhausted; secondary succeeds; Anthropic & GenAI mocks succeed.
	primaryFails := true
	primaryOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1","context_window":128000}]}`))
			return
		}
		if primaryFails {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"insufficient_quota: credit balance is too low","type":"insufficient_quota"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-primary","object":"chat.completion","model":"gpt-4.1","choices":[{"index":0,"message":{"role":"assistant","content":"from primary"},"finish_reason":"stop"}]}`))
	}))
	defer primaryOpenAI.Close()

	secondaryOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"stream-ok\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-secondary","object":"chat.completion","model":"gpt-4.1-mini","choices":[{"index":0,"message":{"role":"assistant","content":"failover secondary ok"},"finish_reason":"stop"}]}`))
	}))
	defer secondaryOpenAI.Close()

	anthropicMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-ant-test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_s1\",\"model\":\"claude-sonnet-4-20250514\",\"usage\":{\"input_tokens\":5}}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"claude stream hello\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-20250514","content":[{"type":"text","text":"claude json hello"}],"stop_reason":"end_turn","usage":{"input_tokens":7,"output_tokens":3}}`))
	}))
	defer anthropicMock.Close()

	genaiMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Ensure dummy gateway ?key= query param was stripped and real x-goog-api-key header sent.
		if r.URL.Query().Get("key") != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"key query param must be stripped"}}`))
			return
		}
		if r.Header.Get("x-goog-api-key") != "AIza-test-gemini-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"genai ok"}]}}]}`))
	}))
	defer genaiMock.Close()

	localAIMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-local","object":"chat.completion","model":"qwen2.5-coder:7b","choices":[{"index":0,"message":{"role":"assistant","content":"local llama ok"},"finish_reason":"stop"}]}`))
	}))
	defer localAIMock.Close()

	events := &mockEventPublisher{}
	srv, _ := newTestGateway(t, func(o *Options) {
		o.Events = events
	})
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	// Default disabled config -> /v1/models returns byok-setup-required
	req0, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req0.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	resp0, err := client.Do(req0)
	if err != nil {
		t.Fatalf("GET /v1/models default: %v", err)
	}
	b0, _ := io.ReadAll(resp0.Body)
	_ = resp0.Body.Close()
	if resp0.StatusCode != http.StatusOK || !strings.Contains(string(b0), BYOKSetupModelID) {
		t.Fatalf("expected byok-setup-required in default /v1/models, got (%d): %s", resp0.StatusCode, string(b0))
	}

	// Save multi-profile BYOK config (Primary OpenAI, Secondary OpenAI, Anthropic, Gemini)
	cfgJSON := fmt.Sprintf(`{
		"schemaVersion": 2,
		"enabled": true,
		"multiProviderMode": true,
		"autoFailover": true,
		"activeProfileId": "prof_1",
		"profiles": [
			{
				"id": "prof_1",
				"name": "Primary OpenAI",
				"providerId": "openai",
				"apiKey": "sk-primary-111111",
				"baseUrl": %q,
				"wireProtocol": "openai",
				"enabled": true,
				"priority": 0,
				"models": [{"modelId":"gpt-4.1","displayName":"GPT-4.1","enabled":true}]
			},
			{
				"id": "prof_2",
				"name": "Backup OpenAI",
				"providerId": "openai",
				"apiKey": "sk-backup-222222",
				"baseUrl": %q,
				"wireProtocol": "openai",
				"enabled": true,
				"priority": 1,
				"models": [{"modelId":"gpt-4.1-mini","displayName":"GPT-4.1 Mini","enabled":true}]
			},
			{
				"id": "prof_ant",
				"name": "Anthropic Direct",
				"providerId": "anthropic",
				"apiKey": "sk-ant-test-key",
				"baseUrl": %q,
				"wireProtocol": "anthropic",
				"enabled": true,
				"priority": 2,
				"models": [{"modelId":"claude-sonnet-4-20250514","displayName":"Claude 4 Sonnet","enabled":true}]
			},
			{
				"id": "prof_gem",
				"name": "Gemini GenAI",
				"providerId": "gemini",
				"apiKey": "AIza-test-gemini-key",
				"baseUrl": %q,
				"wireProtocol": "genai",
				"enabled": true,
				"priority": 3,
				"models": [{"modelId":"gemini-2.5-pro","displayName":"Gemini 2.5 Pro","enabled":true,"maxTokens":1048576,"maxOutputTokens":65536}]
			}
		]
	}`, primaryOpenAI.URL+"/v1", secondaryOpenAI.URL+"/v1", anthropicMock.URL+"/v1", genaiMock.URL)
	if ok, err := srv.SaveAIConfigJSON(cfgJSON); !ok || err != nil {
		t.Fatalf("SaveAIConfigJSON: ok=%v err=%v", ok, err)
	}

	// Sync Local AI profile -> appears in /v1/models alongside BYOK profiles
	if err := srv.SyncLocalAIProfile(localAIMock.URL+"/v1", []contracts.LocalModelSummary{
		{ModelID: "qwen2.5-coder:7b", DisplayName: "Qwen 2.5 Coder 7B", Enabled: true, MaxTokens: 32768, MaxOutputTokens: 4096},
	}); err != nil {
		t.Fatalf("SyncLocalAIProfile: %v", err)
	}

	// Check GET /v1/models and GET /models
	for _, p := range []string{"/v1/models", "/models"} {
		req, _ := http.NewRequest(http.MethodGet, base+p, nil)
		req.Header.Set(HeaderAuthorization, "Bearer "+srv.GatewayToken())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		s := string(b)
		if resp.StatusCode != http.StatusOK ||
			!strings.Contains(s, `"object":"list"`) ||
			!strings.Contains(s, "prof_1::gpt-4.1") ||
			!strings.Contains(s, "local-huggingface::qwen2.5-coder:7b") {
			t.Fatalf("unexpected %s response (%d): %s", p, resp.StatusCode, s)
		}
	}

	// Check GET /v1beta/models (unified Pure BYOK catalog exposes all usable profiles,
	// including non-GenAI OpenAI profiles with preserved context limits, and setup sentinel when disabled).
	reqGemModels, _ := http.NewRequest(http.MethodGet, base+"/v1beta/models", nil)
	reqGemModels.Header.Set(HeaderGoogAPIKey, srv.GatewayToken())
	respGemModels, err := client.Do(reqGemModels)
	if err != nil {
		t.Fatalf("GET /v1beta/models: %v", err)
	}
	bGemModels, _ := io.ReadAll(respGemModels.Body)
	_ = respGemModels.Body.Close()
	sGemModels := string(bGemModels)
	if respGemModels.StatusCode != http.StatusOK ||
		!strings.Contains(sGemModels, "models/prof_gem::gemini-2.5-pro") ||
		!strings.Contains(sGemModels, "models/prof_1::gpt-4.1") ||
		!strings.Contains(sGemModels, "models/local-huggingface::qwen2.5-coder:7b") {
		t.Fatalf("unexpected /v1beta/models (%d): %s", respGemModels.StatusCode, sGemModels)
	}

	// 1. POST /v1/chat/completions triggers failover from prof_1 (429) -> prof_2 (200)
	chatReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"prof_1::gpt-4.1","messages":[{"role":"user","content":"hello"}]}`))
	chatReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	chatResp, err := client.Do(chatReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions failover: %v", err)
	}
	chatBody, _ := io.ReadAll(chatResp.Body)
	_ = chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusOK || !strings.Contains(string(chatBody), "failover secondary ok") {
		t.Fatalf("expected failover response, got (%d): %s", chatResp.StatusCode, string(chatBody))
	}

	// Health snapshot must reflect prof_1 exhausted + switch event + published bridge event.
	healthJSON := srv.GetAIProfileHealthJSON()
	if !strings.Contains(healthJSON, `"prof_1"`) || !strings.Contains(healthJSON, `"exhausted"`) || !strings.Contains(healthJSON, `"prof_2"`) {
		t.Fatalf("expected prof_1 exhausted and switch in health JSON: %s", healthJSON)
	}
	evList := events.Snapshot()
	if len(evList) == 0 || evList[0].Callback != "__onAgAiProfileSwitched" {
		t.Fatalf("expected __onAgAiProfileSwitched event, got: %+v", evList)
	}

	// Reset health clears prof_1 cooldown from profiles map
	srv.ResetAIProfileHealth("prof_1")
	var parsedHealth struct {
		Profiles map[string]any `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(srv.GetAIProfileHealthJSON()), &parsedHealth); err != nil {
		t.Fatalf("unmarshal health JSON: %v", err)
	}
	if _, stillPresent := parsedHealth.Profiles["prof_1"]; stillPresent {
		t.Fatalf("expected prof_1 cleared from health.profiles: %s", srv.GetAIProfileHealthJSON())
	}

	// 2. Streaming POST /chat/completions via prof_2
	streamReq, _ := http.NewRequest(http.MethodPost, base+"/chat/completions",
		strings.NewReader(`{"model":"prof_2::gpt-4.1-mini","stream":true,"messages":[{"role":"user","content":"stream"}]}`))
	streamReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	streamResp, err := client.Do(streamReq)
	if err != nil {
		t.Fatalf("POST /chat/completions stream: %v", err)
	}
	streamBody, _ := io.ReadAll(streamResp.Body)
	_ = streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK || !strings.Contains(string(streamBody), "stream-ok") {
		t.Fatalf("unexpected streaming response (%d): %s", streamResp.StatusCode, string(streamBody))
	}

	// 3. OpenAI -> Anthropic translation (JSON & SSE) on /v1/chat/completions
	antChatReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"prof_ant::claude-sonnet-4-20250514","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`))
	antChatReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	antChatResp, err := client.Do(antChatReq)
	if err != nil {
		t.Fatalf("OpenAI->Anthropic JSON: %v", err)
	}
	antChatBody, _ := io.ReadAll(antChatResp.Body)
	_ = antChatResp.Body.Close()
	if antChatResp.StatusCode != http.StatusOK || !strings.Contains(string(antChatBody), `"chat.completion"`) || !strings.Contains(string(antChatBody), "claude json hello") {
		t.Fatalf("unexpected OpenAI->Anthropic JSON (%d): %s", antChatResp.StatusCode, string(antChatBody))
	}

	antStreamReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"prof_ant::claude-sonnet-4-20250514","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	antStreamReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	antStreamResp, err := client.Do(antStreamReq)
	if err != nil {
		t.Fatalf("OpenAI->Anthropic SSE: %v", err)
	}
	antStreamBody, _ := io.ReadAll(antStreamResp.Body)
	_ = antStreamResp.Body.Close()
	if antStreamResp.StatusCode != http.StatusOK || !strings.Contains(string(antStreamBody), "claude stream hello") || !strings.Contains(string(antStreamBody), "data: [DONE]") {
		t.Fatalf("unexpected OpenAI->Anthropic SSE (%d): %s", antStreamResp.StatusCode, string(antStreamBody))
	}

	// 4. Native POST /v1/messages
	msgReq, _ := http.NewRequest(http.MethodPost, base+"/v1/messages",
		strings.NewReader(`{"model":"prof_ant::claude-sonnet-4-20250514","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`))
	msgReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	msgResp, err := client.Do(msgReq)
	if err != nil {
		t.Fatalf("POST /v1/messages: %v", err)
	}
	msgBody, _ := io.ReadAll(msgResp.Body)
	_ = msgResp.Body.Close()
	if msgResp.StatusCode != http.StatusOK || !strings.Contains(string(msgBody), "claude json hello") {
		t.Fatalf("unexpected /v1/messages (%d): %s", msgResp.StatusCode, string(msgBody))
	}

	// 5. Native POST /v1beta/models/...:generateContent (with ?key= stripped)
	gemReq, _ := http.NewRequest(http.MethodPost, base+"/v1beta/models/prof_gem::gemini-2.5-pro:generateContent?key=dummy-gw-key",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	gemReq.Header.Set(HeaderGoogAPIKey, srv.GatewayToken())
	gemResp, err := client.Do(gemReq)
	if err != nil {
		t.Fatalf("POST /v1beta generateContent: %v", err)
	}
	gemBody, _ := io.ReadAll(gemResp.Body)
	_ = gemResp.Body.Close()
	if gemResp.StatusCode != http.StatusOK || !strings.Contains(string(gemBody), "genai ok") {
		t.Fatalf("unexpected /v1beta response (%d): %s", gemResp.StatusCode, string(gemBody))
	}

	// 6. Local AI routing via local-huggingface::<modelId>
	localReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"local-huggingface::qwen2.5-coder:7b","messages":[{"role":"user","content":"hi local"}]}`))
	localReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	localResp, err := client.Do(localReq)
	if err != nil {
		t.Fatalf("Local AI chat: %v", err)
	}
	localBody, _ := io.ReadAll(localResp.Body)
	_ = localResp.Body.Close()
	if localResp.StatusCode != http.StatusOK || !strings.Contains(string(localBody), "local llama ok") {
		t.Fatalf("unexpected Local AI response (%d): %s", localResp.StatusCode, string(localBody))
	}

	// 7. FetchAIModelsJSON & TestAIProfileJSON
	fetched := srv.FetchAIModelsJSON(context.Background(), "openai", primaryOpenAI.URL+"/v1", "sk-primary-111111", "openai")
	if !strings.Contains(fetched, `"ok":true`) || !strings.Contains(fetched, `"gpt-4.1"`) {
		t.Fatalf("unexpected FetchAIModelsJSON: %s", fetched)
	}
	tested := srv.TestAIProfileJSON(context.Background(), "prof_1", "openai", primaryOpenAI.URL+"/v1", "sk-primary-111111", "openai")
	if !strings.Contains(tested, `"ok":true`) {
		t.Fatalf("unexpected TestAIProfileJSON: %s", tested)
	}
}

// ---------------------------------------------------------------------------
// 6. System Gateway (/gateway/*, exec, system_info, Win32 & Headless)
// ---------------------------------------------------------------------------

func TestSystemGatewayExecAndSystemInfo(t *testing.T) {
	winMock := &mockWin32Host{}
	srv, paths := newTestGateway(t, func(o *Options) {
		o.Win32 = winMock
		o.BrowserCDPPort = 45270
		o.BrowserCDPMode = "active"
	})
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 30 * time.Second}

	postGateway := func(cmd string, payload map[string]any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"command": cmd, "payload": payload})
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
			t.Fatalf("unmarshal /gateway %s response (%s): %v", cmd, string(raw), err)
		}
		return resp.StatusCode, out
	}

	// 1. Default shell exec (PowerShell on Windows, /bin/sh on POSIX CI hosts)
	execCmd := "Write-Output 'paragrav-ps-ok'"
	if runtime.GOOS != "windows" {
		execCmd = "echo paragrav-ps-ok"
	}
	status, psRes := postGateway("exec", map[string]any{
		"cmd":    execCmd,
		"source": "unit-test",
	})
	if status != http.StatusOK || psRes["ok"] != true || psRes["status"] != "SUCCESS" {
		t.Fatalf("PowerShell exec failed: status=%d res=%+v", status, psRes)
	}
	if stdout, _ := psRes["stdout"].(string); !strings.Contains(stdout, "paragrav-ps-ok") {
		t.Fatalf("unexpected PowerShell stdout: %q", stdout)
	}
	cmdID, _ := psRes["id"].(string)
	if cmdID == "" {
		t.Fatal("expected non-empty command id")
	}

	// 2. cmd.exe exec
	if runtime.GOOS == "windows" {
		status, cmdRes := postGateway("exec", map[string]any{
			"cmd":   "echo paragrav-cmd-ok",
			"shell": "cmd",
			"cwd":   paths.WorkspaceDir,
		})
		if status != http.StatusOK || cmdRes["ok"] != true || !strings.Contains(fmt.Sprint(cmdRes["stdout"]), "paragrav-cmd-ok") {
			t.Fatalf("cmd.exe exec failed: status=%d res=%+v", status, cmdRes)
		}

		// Timeout test (short timeout)
		status, toRes := postGateway("exec", map[string]any{
			"cmd":        "Start-Sleep -Seconds 5",
			"shell":      "powershell",
			"timeout_ms": 250,
		})
		if status != http.StatusOK || toRes["ok"] != false || toRes["status"] != "TIMEOUT" {
			t.Fatalf("expected TIMEOUT on slow PowerShell command, got status=%d res=%+v", status, toRes)
		}
	}

	// Invalid cwd rejected cleanly
	_, badCwdRes := postGateway("exec", map[string]any{
		"cmd": "echo hi",
		"cwd": filepath.Join(paths.DataDir, "does-not-exist-xyz"),
	})
	if badCwdRes["ok"] != false || badCwdRes["status"] != "ERROR" {
		t.Fatalf("expected ERROR for non-existent cwd, got: %+v", badCwdRes)
	}

	// 3. Command history lookup via command_get and GET /gateway/commands
	_, getRes := postGateway("command_get", map[string]any{"id": cmdID})
	if getRes["ok"] != true || getRes["command"] == nil {
		t.Fatalf("command_get failed for %s: %+v", cmdID, getRes)
	}

	reqCmds, _ := http.NewRequest(http.MethodGet, base+"/gateway/commands?limit=5", nil)
	reqCmds.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	respCmds, err := client.Do(reqCmds)
	if err != nil {
		t.Fatalf("GET /gateway/commands: %v", err)
	}
	rawCmds, _ := io.ReadAll(respCmds.Body)
	_ = respCmds.Body.Close()
	if respCmds.StatusCode != http.StatusOK || !strings.Contains(string(rawCmds), cmdID) {
		t.Fatalf("expected %s in /gateway/commands, got (%d): %s", cmdID, respCmds.StatusCode, string(rawCmds))
	}

	// 4. system_info with Win32Host
	status, sysRes := postGateway("system_info", nil)
	if status != http.StatusOK || sysRes["ok"] != true || sysRes["battery"] != float64(88) || sysRes["cpu_cores"] != float64(8) {
		t.Fatalf("unexpected system_info with mock Win32Host: %+v", sysRes)
	}

	// 5. clipboard_set + clipboard get
	_, clipSetRes := postGateway("clipboard_set", map[string]any{"text": "hello clipboard"})
	if clipSetRes["ok"] != true || clipSetRes["length"] != float64(len("hello clipboard")) {
		t.Fatalf("clipboard_set failed: %+v", clipSetRes)
	}
	_, clipGetRes := postGateway("clipboard", map[string]any{"action": "get"})
	if clipGetRes["ok"] != true || clipGetRes["text"] != "hello clipboard" {
		t.Fatalf("clipboard get failed: %+v", clipGetRes)
	}

	// 6. open_url (allows https, blocks file://)
	_, openOK := postGateway("open_url", map[string]any{"url": "https://paragrav.app"})
	if openOK["ok"] != true {
		t.Fatalf("open_url https failed: %+v", openOK)
	}
	_, openBlocked := postGateway("open_url", map[string]any{"url": "file:///C:/Windows/System32/cmd.exe"})
	if openBlocked["ok"] != false {
		t.Fatalf("expected file:// scheme blocked in open_url, got: %+v", openBlocked)
	}

	// 7. notify post + cancel
	_, notifPost := postGateway("notify", map[string]any{"tag": "build", "title": "Done", "message": "All green"})
	if notifPost["ok"] != true {
		t.Fatalf("notify post failed: %+v", notifPost)
	}
	_, notifCancel := postGateway("notify", map[string]any{"action": "cancel", "tag": "build"})
	if notifCancel["ok"] != true || notifCancel["cancelled"] != true {
		t.Fatalf("notify cancel failed: %+v", notifCancel)
	}

	// 8. wakelock acquire -> status -> release -> invalid action 400
	_, wlAcq := postGateway("wakelock", map[string]any{"action": "acquire", "tag": "agent_run", "timeout_ms": 60000})
	if wlAcq["ok"] != true || wlAcq["held"] != true || !winMock.keepScreenOn {
		t.Fatalf("wakelock acquire failed: res=%+v keepScreenOn=%v", wlAcq, winMock.keepScreenOn)
	}
	_, wlStat := postGateway("wakelock", map[string]any{"action": "status", "tag": "agent_run"})
	if wlStat["ok"] != true || wlStat["held"] != true {
		t.Fatalf("wakelock status failed: %+v", wlStat)
	}
	_, wlRel := postGateway("wakelock", map[string]any{"action": "release", "tag": "agent_run"})
	if wlRel["ok"] != true || wlRel["held"] != false || winMock.keepScreenOn {
		t.Fatalf("wakelock release failed: res=%+v keepScreenOn=%v", wlRel, winMock.keepScreenOn)
	}
	wlBadStatus, wlBad := postGateway("wakelock", map[string]any{"action": "bogus"})
	if wlBadStatus != http.StatusBadRequest || wlBad["ok"] != false {
		t.Fatalf("expected 400 for invalid wakelock action, got %d %+v", wlBadStatus, wlBad)
	}

	// 9. toast, vibrate, logs, crash, open_agent_browser, browser_status
	_, toastRes := postGateway("toast", map[string]any{"message": "hi"})
	if toastRes["ok"] != true {
		t.Fatalf("toast failed: %+v", toastRes)
	}
	_, vibRes := postGateway("vibrate", map[string]any{"duration_ms": 50})
	if vibRes["ok"] != true {
		t.Fatalf("vibrate desktop no-op should return ok:true, got: %+v", vibRes)
	}
	_, logsRes := postGateway("logs", map[string]any{"tail": 10})
	if logsRes["ok"] != true {
		t.Fatalf("logs failed: %+v", logsRes)
	}
	srv.RecordCrash("panic: test crash")
	_, crashRes := postGateway("crash", nil)
	if crashRes["ok"] != true || crashRes["crash"] != "panic: test crash" {
		t.Fatalf("crash failed: %+v", crashRes)
	}
	_, openBrowserRes := postGateway("open_agent_browser", nil)
	if openBrowserRes["ok"] != true {
		t.Fatalf("open_agent_browser failed: %+v", openBrowserRes)
	}
	_, brStatusRes := postGateway("browser_status", nil)
	if brStatusRes["ok"] != true || brStatusRes["cdp_port"] != float64(45270) || brStatusRes["mode"] != "active" {
		t.Fatalf("browser_status failed: %+v", brStatusRes)
	}

	// 10. Headless mode (nil Win32Host) degrades gracefully without panic
	headlessSrv, _ := newTestGateway(t, nil)
	headlessBase := fmt.Sprintf("http://127.0.0.1:%d", headlessSrv.Port())
	headlessPost := func(cmd string, payload map[string]any) map[string]any {
		b, _ := json.Marshal(map[string]any{"command": cmd, "payload": payload})
		req, _ := http.NewRequest(http.MethodPost, headlessBase+"/gateway", bytes.NewReader(b))
		req.Header.Set(HeaderGatewayToken, headlessSrv.GatewayToken())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("headless %s: %v", cmd, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	hSys := headlessPost("system_info", nil)
	if hSys["ok"] != true || hSys["os"] != runtime.GOOS {
		t.Fatalf("headless system_info should succeed gracefully: %+v", hSys)
	}
	hClip := headlessPost("clipboard", map[string]any{"action": "get"})
	if hClip["ok"] != false {
		t.Fatalf("headless clipboard should return ok:false gracefully: %+v", hClip)
	}
	hVib := headlessPost("vibrate", nil)
	if hVib["ok"] != true {
		t.Fatalf("headless vibrate should return ok:true: %+v", hVib)
	}
	hWL := headlessPost("wakelock", map[string]any{"action": "acquire", "tag": "t1"})
	if hWL["ok"] != true || hWL["held"] != true {
		t.Fatalf("headless wakelock should track leases gracefully: %+v", hWL)
	}
}

type mockLocalAIEnsurer struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (m *mockLocalAIEnsurer) EnsureRunning(ctx context.Context, modelHint string) error {
	m.mu.Lock()
	m.calls = append(m.calls, modelHint)
	err := m.err
	m.mu.Unlock()
	return err
}

func (m *mockLocalAIEnsurer) snapshotCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.calls))
	copy(out, m.calls)
	return out
}

func TestLocalAIAutoStartCatalogFloorAndOverflowRetry(t *testing.T) {
	var mu sync.Mutex
	chatCalls := 0
	var seenReqBodies []string

	mockLlama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/props" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"default_generation_settings":{"n_ctx":4096}}`))
			return
		}
		if r.URL.Path == "/v1/chat/completions" {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			chatCalls++
			callNum := chatCalls
			seenReqBodies = append(seenReqBodies, string(raw))
			mu.Unlock()

			// On the /v1/chat/completions path (call 2), simulate a 1x context overflow retry!
			if callNum == 2 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"type":"exceed_context_size_error","n_ctx":4096,"n_prompt_tokens":4400}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-local-qwen","object":"chat.completion","model":"qwen3-1.7b","choices":[{"index":0,"message":{"role":"assistant","content":"hello from qwen3 local"},"finish_reason":"stop"}],"usage":{"prompt_tokens":32,"completion_tokens":6,"total_tokens":38}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockLlama.Close()

	cloudCodeMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{},"agentModelSorts":[]}`))
	}))
	defer cloudCodeMock.Close()

	srv, _ := newTestGateway(t, func(o *Options) {
		o.CloudCodeHosts = []string{cloudCodeMock.URL}
	})
	ensurer := &mockLocalAIEnsurer{}
	srv.SetLocalAIEnsurer(ensurer)

	// Sync a local Qwen3 1.7B model with real maxTokens=16384, maxOutputTokens=4096
	if err := srv.SyncLocalAIProfile(mockLlama.URL+"/v1", []contracts.LocalModelSummary{
		{
			ModelID:          "qwen3-1.7b",
			DisplayName:      "Qwen3 1.7B",
			SupportsThinking: true,
			Enabled:          true,
			MaxTokens:        16384,
			MaxOutputTokens:  4096,
		},
	}); err != nil {
		t.Fatalf("SyncLocalAIProfile: %v", err)
	}

	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	ccBase := base + "/cloudcode/" + byok.DeriveCloudCodePathToken(srv.GatewayToken())
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. /cloudcode/k.../v1internal:fetchAvailableModels advertises floored maxTokens=131072 (> 40000)
	//    while preserving real maxTokens=16384 in stored byok-config.json.
	catReq, _ := http.NewRequest(http.MethodPost, ccBase+"/v1internal:fetchAvailableModels", strings.NewReader(`{}`))
	catReq.Header.Set("Content-Type", "application/json")
	catResp, err := client.Do(catReq)
	if err != nil {
		t.Fatalf("fetchAvailableModels: %v", err)
	}
	catBody, _ := io.ReadAll(catResp.Body)
	_ = catResp.Body.Close()
	if catResp.StatusCode != http.StatusOK {
		t.Fatalf("fetchAvailableModels status=%d body=%s", catResp.StatusCode, string(catBody))
	}
	var catObj map[string]any
	_ = json.Unmarshal(catBody, &catObj)
	modelsMap := catObj["models"].(map[string]any)
	qwenEntry, ok := modelsMap["agy-byok::auto::qwen3-1.7b"].(map[string]any)
	if !ok {
		t.Fatalf("missing injected Qwen3 entry in catalog: %+v", modelsMap)
	}
	if gotMax := int(qwenEntry["maxTokens"].(float64)); gotMax != byok.CompactLocalCatalogMaxTokensFloor {
		t.Fatalf("expected floored catalog maxTokens=%d, got %d", byok.CompactLocalCatalogMaxTokensFloor, gotMax)
	}
	if qwenEntry["supportsImages"] != false {
		t.Fatalf("expected supportsImages=false on local Qwen3 catalog entry, got %v", qwenEntry["supportsImages"])
	}

	// Verify real context size (16384) and local flags remain stored in config.
	cfgSpecs := byok.ExtractSpecs(srv.GetAIConfig())
	if len(cfgSpecs) != 1 || byok.ResolveConfiguredLocalContextTokens(&cfgSpecs[0], "qwen3-1.7b") != 16384 {
		t.Fatalf("expected real configured context 16384 preserved on disk, got specs=%+v", cfgSpecs)
	}

	// 2. /cloudcode/k.../v1internal:generateContent triggers EnsureRunning("qwen3-1.7b") on demand
	ccBody := `{"model":"agy-byok::auto::qwen3-1.7b","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`
	ccReq, _ := http.NewRequest(http.MethodPost, ccBase+"/v1internal:generateContent", strings.NewReader(ccBody))
	ccReq.Header.Set("Content-Type", "application/json")
	ccResp, err := client.Do(ccReq)
	if err != nil {
		t.Fatalf("cloudcode generateContent: %v", err)
	}
	ccRespBody, _ := io.ReadAll(ccResp.Body)
	_ = ccResp.Body.Close()
	if ccResp.StatusCode != http.StatusOK || !strings.Contains(string(ccRespBody), "hello from qwen3 local") {
		t.Fatalf("unexpected cloudcode local response (%d): %s", ccResp.StatusCode, string(ccRespBody))
	}

	// 3. Pure-BYOK POST /v1/chat/completions triggers EnsureRunning + compaction + 1x overflow retry
	oaiPayload := map[string]any{
		"model":      "local-huggingface::qwen3-1.7b",
		"max_tokens": 16384,
		"messages": []any{
			map[string]any{"role": "system", "content": "Core.\n<skills>" + strings.Repeat("skill ", 1000) + "</skills>"},
			map[string]any{"role": "user", "content": strings.Repeat("context ", 750) + "\n<USER_REQUEST>Ping local.</USER_REQUEST>"},
		},
	}
	oaiBytes, _ := json.Marshal(oaiPayload)
	oaiReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(oaiBytes))
	oaiReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	oaiReq.Header.Set("Content-Type", "application/json")
	oaiResp, err := client.Do(oaiReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions local: %v", err)
	}
	oaiRespBody, _ := io.ReadAll(oaiResp.Body)
	_ = oaiResp.Body.Close()
	if oaiResp.StatusCode != http.StatusOK || !strings.Contains(string(oaiRespBody), "hello from qwen3 local") {
		t.Fatalf("unexpected /v1/chat/completions local response (%d): %s", oaiResp.StatusCode, string(oaiRespBody))
	}

	calls := ensurer.snapshotCalls()
	if len(calls) != 2 || calls[0] != "qwen3-1.7b" || calls[1] != "qwen3-1.7b" {
		t.Fatalf("expected EnsureRunning called for both /cloudcode and /v1/chat/completions, got %v", calls)
	}
	mu.Lock()
	totalChatCalls := chatCalls
	bodies := append([]string(nil), seenReqBodies...)
	mu.Unlock()
	if totalChatCalls != 3 {
		t.Fatalf("expected 3 total upstream chat calls (1 cloudcode + 2 pure-BYOK w/ overflow retry), got %d", totalChatCalls)
	}
	var req1, req2 map[string]any
	if err := json.Unmarshal([]byte(bodies[1]), &req1); err != nil {
		t.Fatalf("unmarshal call2: %v", err)
	}
	if err := json.Unmarshal([]byte(bodies[2]), &req2); err != nil {
		t.Fatalf("unmarshal call3: %v", err)
	}
	msgs1, _ := req1["messages"].([]any)
	msgs2, _ := req2["messages"].([]any)
	sys1, _ := msgs1[0].(map[string]any)["content"].(string)
	user2, _ := msgs2[len(msgs2)-1].(map[string]any)["content"].(string)
	if strings.Contains(sys1, "<skills>") {
		t.Fatalf("expected <skills> stripped on call2, got sys=%q", sys1)
	}
	if len(bodies[2]) >= len(bodies[1]) {
		t.Fatalf("expected tighter retry payload: call2=%d bytes call3=%d bytes", len(bodies[1]), len(bodies[2]))
	}
	if !strings.Contains(user2, "<USER_REQUEST>Ping local.</USER_REQUEST>") {
		t.Fatalf("expected <USER_REQUEST> preserved on tighter retry, got user=%q", user2)
	}
	if mt2, _ := req2["max_tokens"].(float64); mt2 <= 0 || mt2 >= 4096 {
		t.Fatalf("expected clamped max_tokens on retry (< 4096), got %v", req2["max_tokens"])
	}

	// 4. When EnsureRunning returns an error, /v1/chat/completions returns HTTP 503 cleanly
	ensurer.mu.Lock()
	ensurer.err = errors.New("llama-server.exe not found")
	ensurer.mu.Unlock()

	failReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(oaiBytes))
	failReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	failReq.Header.Set("Content-Type", "application/json")
	failResp, err := client.Do(failReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions ensure error: %v", err)
	}
	failBody, _ := io.ReadAll(failResp.Body)
	_ = failResp.Body.Close()
	if failResp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(failBody), "Local AI server failed to start") {
		t.Fatalf("expected 503 on EnsureRunning failure, got (%d): %s", failResp.StatusCode, string(failBody))
	}
}

type panickingWin32Host struct {
	mockWin32Host
	panicVal any
}

func (p *panickingWin32Host) ReadClipboard() (string, error) {
	if p.panicVal != nil {
		panic(p.panicVal)
	}
	panic("simulated win32 clipboard panic")
}

func TestGatewayPanicRecoveryNilHybridGuardAndExecTimeout(t *testing.T) {
	// 1. Panic inside a gateway command handler is recovered into HTTP 500 JSON,
	//    while http.ErrAbortHandler is re-panicked cleanly for net/http.
	host := &panickingWin32Host{panicVal: "simulated win32 clipboard panic"}
	srv, _ := newTestGateway(t, func(opts *Options) {
		opts.Win32 = host
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/gateway", strings.NewReader(`{"command":"clipboard","payload":{"action":"get"}}`))
	req.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal gateway error") {
		t.Fatalf("expected 500 JSON from panic recovery, got (%d): %s", rec.Code, rec.Body.String())
	}

	host.panicVal = http.ErrAbortHandler
	var rePanicked any
	func() {
		defer func() { rePanicked = recover() }()
		reqAbort := httptest.NewRequest(http.MethodPost, "/gateway", strings.NewReader(`{"command":"clipboard","payload":{"action":"get"}}`))
		reqAbort.Header.Set(HeaderGatewayToken, srv.GatewayToken())
		reqAbort.Header.Set("Content-Type", "application/json")
		srv.Handler().ServeHTTP(httptest.NewRecorder(), reqAbort)
	}()
	if rePanicked != http.ErrAbortHandler {
		t.Fatalf("expected http.ErrAbortHandler to be re-panicked, got %v", rePanicked)
	}

	// 2. Nil hybridProxy on /cloudcode/* returns 503 JSON instead of panicking (when authenticated).
	srv.hybridProxy = nil
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/cloudcode/"+byok.DeriveCloudCodePathToken(srv.GatewayToken())+"/v1internal:generateContent", strings.NewReader(`{}`))
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when hybridProxy is nil, got (%d): %s", rec2.Code, rec2.Body.String())
	}

	// 3. ExecCommand with short timeout terminates process cleanly under Kill-On-Close Job Object.
	cmdStr := "Start-Sleep -Seconds 15"
	if runtime.GOOS != "windows" {
		cmdStr = "sleep 15"
	}
	res := srv.ExecCommand(context.Background(), contracts.ExecRequest{
		Cmd:       cmdStr,
		Source:    "test",
		TimeoutMs: 1000,
	})
	if res.Status != "TIMEOUT" {
		t.Fatalf("expected TIMEOUT status, got %+v", res)
	}
}

func TestGatewayExternalBYOKConfigDiskHotReload(t *testing.T) {
	srv, paths := newTestGateway(t, nil)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	// Initially BYOK is disabled.
	if enabled, _ := srv.GetAIConfig()["enabled"].(bool); enabled {
		t.Fatal("expected initial BYOK config disabled")
	}

	// Simulate an authenticated Remote Control session writing <DataDir>/config/byok-config.json directly.
	remoteEnvelope := map[string]any{
		"format":    byok.LocalStateFormat,
		"version":   1,
		"updatedAt": time.Now().UTC().Format(time.RFC3339),
		"config": map[string]any{
			"schemaVersion":   2,
			"enabled":         true,
			"activeProfileId": "prof_remote_1",
			"profiles": []any{
				map[string]any{
					"id":           "prof_remote_1",
					"name":         "Remote OpenAI Key",
					"providerId":   "openai",
					"apiKey":       "sk-remote-hotreload-123456",
					"baseUrl":      "https://api.openai.com/v1",
					"wireProtocol": "openai",
					"enabled":      true,
					"models": []any{
						map[string]any{
							"modelId":     "gpt-4.1-mini",
							"displayName": "GPT-4.1 Mini (Remote)",
							"enabled":     true,
						},
					},
				},
			},
		},
		"slotMap": map[string]int{
			"prof_remote_1::gpt-4.1-mini": 1501,
		},
	}
	raw1, err := json.MarshalIndent(remoteEnvelope, "", "  ")
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	if err := os.WriteFile(paths.BYOKConfigFile, raw1, 0o600); err != nil {
		t.Fatalf("write external byok-config.json: %v", err)
	}

	// 1. GetAIConfig() automatically detects the external disk write and reloads.
	cfg1 := srv.GetAIConfig()
	if enabled, _ := cfg1["enabled"].(bool); !enabled {
		t.Fatalf("expected GetAIConfig() to hot-reload enabled=true, got %+v", cfg1)
	}
	if activeID, _ := cfg1["activeProfileId"].(string); activeID != "prof_remote_1" {
		t.Fatalf("expected activeProfileId=prof_remote_1, got %q", activeID)
	}

	// 2. /v1/models serves the newly hot-reloaded model immediately without restart.
	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "gpt-4.1-mini") {
		t.Fatalf("expected /v1/models to expose hot-reloaded gpt-4.1-mini, got (%d): %s", resp.StatusCode, string(bodyBytes))
	}

	// 3. Even though GetAIConfig() and /v1/models already reloaded byok-config.json,
	//    MaybeReloadAIConfigFromDisk() MUST still report true once so Desktop's 2s
	//    external-sync watcher does not miss SyncExternalBYOKChange() when boq blocks SetCloudCodeURL.
	changedPending, err := srv.MaybeReloadAIConfigFromDisk()
	if err != nil || !changedPending {
		t.Fatalf("expected MaybeReloadAIConfigFromDisk() to return (true, nil) once after GetAIConfig() reload, got (%v, %v)", changedPending, err)
	}
	// Subsequent call with unchanged file is a no-op.
	changedNoop, err := srv.MaybeReloadAIConfigFromDisk()
	if err != nil || changedNoop {
		t.Fatalf("expected (false, nil) on unchanged byok-config.json after pending sync consumed, got (%v, %v)", changedNoop, err)
	}

	// 4. Second external write with bumped mtime & updated model triggers MaybeReloadAIConfigFromDisk() == true.
	remoteEnvelope["config"].(map[string]any)["profiles"].([]any)[0].(map[string]any)["models"] = []any{
		map[string]any{
			"modelId":     "gpt-4.1",
			"displayName": "GPT-4.1 Updated",
			"enabled":     true,
		},
	}
	raw2, _ := json.MarshalIndent(remoteEnvelope, "", "  ")
	if err := os.WriteFile(paths.BYOKConfigFile, raw2, 0o600); err != nil {
		t.Fatalf("write second byok-config.json: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(paths.BYOKConfigFile, future, future)

	changed2, err := srv.MaybeReloadAIConfigFromDisk()
	if err != nil || !changed2 {
		t.Fatalf("expected (true, nil) after second external write, got (%v, %v)", changed2, err)
	}

	// 5. Corrupt/partial write on disk returns error without wiping valid in-memory config.
	if err := os.WriteFile(paths.BYOKConfigFile, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatalf("write corrupt byok-config.json: %v", err)
	}
	future2 := time.Now().Add(4 * time.Second)
	_ = os.Chtimes(paths.BYOKConfigFile, future2, future2)
	if changedBad, badErr := srv.MaybeReloadAIConfigFromDisk(); badErr == nil || changedBad {
		t.Fatalf("expected reload error on corrupt JSON, got changed=%v err=%v", changedBad, badErr)
	}
	if activeID, _ := srv.GetAIConfig()["activeProfileId"].(string); activeID != "prof_remote_1" {
		t.Fatalf("expected previous valid in-memory config preserved after corrupt write, got %q", activeID)
	}
}

func TestPureByokEffortExpansionAndInferenceTranslation(t *testing.T) {
	var mu sync.Mutex
	var lastOpenAIReq map[string]any
	var lastOpenRouterReq map[string]any
	var lastAnthropicReq map[string]any
	var lastGenAIReq map[string]any
	var lastGenAIPath string
	failPrimary := false

	openaiMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		fail := failPrimary
		if fail {
			mu.Unlock()
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		lastOpenAIReq = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-oai","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"openai ok"},"finish_reason":"stop"}]}`))
	}))
	defer openaiMock.Close()

	openrouterMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		lastOpenRouterReq = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-or","object":"chat.completion","model":"two-efforts-model","choices":[{"index":0,"message":{"role":"assistant","content":"openrouter ok"},"finish_reason":"stop"}]}`))
	}))
	defer openrouterMock.Close()

	anthropicMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		lastAnthropicReq = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_ant","type":"message","role":"assistant","model":"claude-sonnet-4-20250514","content":[{"type":"text","text":"anthropic ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer anthropicMock.Close()

	genaiMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		lastGenAIReq = body
		lastGenAIPath = r.URL.Path
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"genai ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer genaiMock.Close()

	srv, _ := newTestGateway(t, nil)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	cfgJSON := fmt.Sprintf(`{
		"schemaVersion": 2,
		"enabled": true,
		"multiProviderMode": false,
		"autoFailover": true,
		"activeProfileId": "prof_oai",
		"profiles": [
			{
				"id": "prof_oai",
				"name": "Primary OpenAI",
				"providerId": "openai",
				"apiKey": "sk-oai-key",
				"baseUrl": %q,
				"wireProtocol": "openai",
				"enabled": true,
				"priority": 0,
				"models": [
					{"modelId":"deepseek-v4.1-flash","displayName":"DeepSeek V4.1 Flash","supportsThinking":true,"enabled":true,"supportedEfforts":["high","max"]},
					{"modelId":"single-effort-model","displayName":"Single Effort","supportsThinking":true,"enabled":true,"supportedEfforts":["high"]}
				]
			},
			{
				"id": "prof_or",
				"name": "OpenRouter Backup",
				"providerId": "openrouter",
				"apiKey": "sk-or-key",
				"baseUrl": %q,
				"wireProtocol": "openai",
				"enabled": true,
				"priority": 1,
				"models": [
					{"modelId":"two-efforts-model","displayName":"Two Efforts","supportsThinking":true,"enabled":true,"supportedEfforts":["low","medium"]}
				]
			},
			{
				"id": "prof_ant",
				"name": "Anthropic Direct",
				"providerId": "anthropic",
				"apiKey": "sk-ant-key",
				"baseUrl": %q,
				"wireProtocol": "anthropic",
				"enabled": true,
				"priority": 2,
				"models": [
					{"modelId":"claude-sonnet-4-20250514","displayName":"Claude 4 Sonnet","supportsThinking":true,"enabled":true,"maxOutputTokens":16384,"supportedEfforts":["none","medium","high"]}
				]
			},
			{
				"id": "prof_gem",
				"name": "Gemini GenAI",
				"providerId": "gemini",
				"apiKey": "AIza-test",
				"baseUrl": %q,
				"wireProtocol": "genai",
				"enabled": true,
				"priority": 3,
				"models": [
					{"modelId":"gemini-2.5-pro","displayName":"Gemini 2.5 Pro","supportsThinking":true,"enabled":true,"maxTokens":1048576,"maxOutputTokens":65536,"supportedEfforts":["low","high"]}
				]
			}
		]
	}`, openaiMock.URL+"/v1", openrouterMock.URL+"/v1", anthropicMock.URL+"/v1", genaiMock.URL)
	if ok, err := srv.SaveAIConfigJSON(cfgJSON); !ok || err != nil {
		t.Fatalf("SaveAIConfigJSON: ok=%v err=%v", ok, err)
	}

	// 1. /v1/models expands supportedEfforts (single mode active profile, multi mode all profiles)
	reqModels, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	reqModels.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	respModels, err := client.Do(reqModels)
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	bModels, _ := io.ReadAll(respModels.Body)
	_ = respModels.Body.Close()
	sModels := string(bModels)
	if respModels.StatusCode != http.StatusOK ||
		!strings.Contains(sModels, `"deepseek-v4.1-flash::effort=high"`) ||
		!strings.Contains(sModels, `"deepseek-v4.1-flash::effort=max"`) ||
		!strings.Contains(sModels, `"single-effort-model"`) ||
		strings.Contains(sModels, `"two-efforts-model"`) {
		t.Fatalf("unexpected single-mode /v1/models (%d): %s", respModels.StatusCode, sModels)
	}

	// 2. /v1beta/models in single mode returns active profile (prof_oai) models with effort expansion.
	reqGenModels, _ := http.NewRequest(http.MethodGet, base+"/v1beta/models", nil)
	reqGenModels.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	respGenModels, err := client.Do(reqGenModels)
	if err != nil {
		t.Fatalf("GET /v1beta/models: %v", err)
	}
	bGenModels, _ := io.ReadAll(respGenModels.Body)
	_ = respGenModels.Body.Close()
	sGenModels := string(bGenModels)
	if respGenModels.StatusCode != http.StatusOK ||
		!strings.Contains(sGenModels, `"models/deepseek-v4.1-flash::effort=high"`) ||
		!strings.Contains(sGenModels, `"inputTokenLimit":128000`) ||
		!strings.Contains(sGenModels, `"models/deepseek-v4.1-flash::effort=max"`) ||
		!strings.Contains(sGenModels, `"models/single-effort-model"`) {
		t.Fatalf("unexpected /v1beta/models (%d): %s", respGenModels.StatusCode, sGenModels)
	}

	// 3. POST /v1/chat/completions strips ::effort= and forwards reasoning_effort on OpenAI
	chatReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"deepseek-v4.1-flash::effort=max","messages":[{"role":"user","content":"hi"}]}`))
	chatReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	chatResp, err := client.Do(chatReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions effort: %v", err)
	}
	bChat, _ := io.ReadAll(chatResp.Body)
	_ = chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusOK || !strings.Contains(string(bChat), "openai ok") {
		t.Fatalf("POST /v1/chat/completions effort failed (%d): %s", chatResp.StatusCode, string(bChat))
	}
	mu.Lock()
	gotOaiModel, _ := lastOpenAIReq["model"].(string)
	gotOaiEffort, _ := lastOpenAIReq["reasoning_effort"].(string)
	mu.Unlock()
	if gotOaiModel != "deepseek-v4.1-flash" || gotOaiEffort != "max" {
		t.Fatalf("OpenAI upstream got model=%q reasoning_effort=%q, want deepseek-v4.1-flash / max", gotOaiModel, gotOaiEffort)
	}

	// 4. OpenRouter sends reasoning.effort
	mu.Lock()
	failPrimary = true
	mu.Unlock()
	orReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"prof_or::two-efforts-model::effort=medium","messages":[{"role":"user","content":"hi"}]}`))
	orReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	orResp, err := client.Do(orReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions openrouter: %v", err)
	}
	bOr, _ := io.ReadAll(orResp.Body)
	_ = orResp.Body.Close()
	if orResp.StatusCode != http.StatusOK || !strings.Contains(string(bOr), "openrouter ok") {
		t.Fatalf("OpenRouter effort failed (%d): %s", orResp.StatusCode, string(bOr))
	}
	mu.Lock()
	failPrimary = false
	gotOrModel, _ := lastOpenRouterReq["model"].(string)
	gotOrReasoning, _ := lastOpenRouterReq["reasoning"].(map[string]any)
	mu.Unlock()
	if gotOrModel != "two-efforts-model" || gotOrReasoning == nil || gotOrReasoning["effort"] != "medium" {
		t.Fatalf("OpenRouter upstream got model=%q reasoning=%v, want two-efforts-model / medium", gotOrModel, gotOrReasoning)
	}

	// 5. Anthropic fallback via /v1/chat/completions clamps effort to supportedEfforts + sets thinking budget
	// prof_ant supports ["none","medium","high"] with max_tokens=65536 -> max (32768) clamps to high (16384).
	antChatReq, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"prof_ant::claude-sonnet-4-20250514::effort=max","max_tokens":65536,"temperature":0.3,"messages":[{"role":"user","content":"hi"}]}`))
	antChatReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	antChatResp, err := client.Do(antChatReq)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions anthropic: %v", err)
	}
	bAntChat, _ := io.ReadAll(antChatResp.Body)
	_ = antChatResp.Body.Close()
	if antChatResp.StatusCode != http.StatusOK || !strings.Contains(string(bAntChat), "anthropic ok") {
		t.Fatalf("Anthropic via OpenAI failed (%d): %s", antChatResp.StatusCode, string(bAntChat))
	}
	mu.Lock()
	gotAntModel, _ := lastAnthropicReq["model"].(string)
	gotAntThink, _ := lastAnthropicReq["thinking"].(map[string]any)
	_, hasAntTemp := lastAnthropicReq["temperature"]
	mu.Unlock()
	if gotAntModel != "claude-sonnet-4-20250514" || gotAntThink == nil || gotAntThink["budget_tokens"] != float64(16384) || hasAntTemp {
		t.Fatalf("Anthropic/clamped max->high upstream got model=%q thinking=%v temp=%v", gotAntModel, gotAntThink, lastAnthropicReq["temperature"])
	}

	// 6. Native POST /v1/messages handles ::effort=none (strips thinking)
	antNativeReq, _ := http.NewRequest(http.MethodPost, base+"/v1/messages",
		strings.NewReader(`{"model":"claude-sonnet-4-20250514::effort=none","max_tokens":4096,"thinking":{"type":"enabled","budget_tokens":2048},"messages":[{"role":"user","content":"hi"}]}`))
	antNativeReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	antNativeResp, err := client.Do(antNativeReq)
	if err != nil {
		t.Fatalf("POST /v1/messages: %v", err)
	}
	_ = antNativeResp.Body.Close()
	if antNativeResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages status = %d", antNativeResp.StatusCode)
	}
	mu.Lock()
	gotNativeModel, _ := lastAnthropicReq["model"].(string)
	_, hasNativeThinking := lastAnthropicReq["thinking"]
	mu.Unlock()
	if gotNativeModel != "claude-sonnet-4-20250514" || hasNativeThinking {
		t.Fatalf("Native Anthropic none got model=%q thinking=%v", gotNativeModel, lastAnthropicReq["thinking"])
	}

	// 7. Native POST /v1beta/models/... with percent-encoded ::effort=high injects thinkingConfig.thinkingBudget
	// Uses explicit prof_gem:: prefix so it routes to the Gemini GenAI profile even though activeProfileId is prof_oai (unified genai mode).
	genReq, _ := http.NewRequest(http.MethodPost, base+"/v1beta/models/prof_gem::gemini-2.5-pro%3A%3Aeffort%3Dhigh:generateContent",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	genReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	genResp, err := client.Do(genReq)
	if err != nil {
		t.Fatalf("POST /v1beta/models effort: %v", err)
	}
	_ = genResp.Body.Close()
	if genResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1beta/models effort status = %d", genResp.StatusCode)
	}
	mu.Lock()
	gotGenPath := lastGenAIPath
	gotGenBody := lastGenAIReq
	mu.Unlock()
	genCfg, _ := gotGenBody["generationConfig"].(map[string]any)
	thinkCfg, _ := genCfg["thinkingConfig"].(map[string]any)
	if !strings.Contains(gotGenPath, "/models/gemini-2.5-pro:generateContent") || strings.Contains(gotGenPath, "effort") ||
		thinkCfg == nil || thinkCfg["thinkingBudget"] != float64(16384) {
		t.Fatalf("GenAI upstream got path=%q thinkingConfig=%v", gotGenPath, thinkCfg)
	}
}

func TestPureBYOKUnifiedGenAIForNonGenAIProfiles(t *testing.T) {
	var mu sync.Mutex
	var lastOpenAIReq map[string]any
	var lastOpenAIPath string
	var lastAnthropicReq map[string]any

	openaiMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		lastOpenAIReq = body
		lastOpenAIPath = r.URL.Path
		mu.Unlock()
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"id\":\"ds-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"halo deepseek\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ds-json","object":"chat.completion","model":"deepseek/deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"deepseek json"},"finish_reason":"stop"}]}`))
	}))
	defer openaiMock.Close()

	anthropicMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		lastAnthropicReq = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-20250514","content":[{"type":"text","text":"claude via genai"}],"stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":3}}`))
	}))
	defer anthropicMock.Close()

	srv, _ := newTestGateway(t, nil)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	client := &http.Client{Timeout: 5 * time.Second}

	// Default disabled config -> /v1beta/models advertises byok-setup-required.
	defReq, _ := http.NewRequest(http.MethodGet, base+"/v1beta/models", nil)
	defReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	defResp, err := client.Do(defReq)
	if err != nil {
		t.Fatalf("GET default /v1beta/models: %v", err)
	}
	defBody, _ := io.ReadAll(defResp.Body)
	_ = defResp.Body.Close()
	if defResp.StatusCode != http.StatusOK || !strings.Contains(string(defBody), "models/"+BYOKSetupModelID) {
		t.Fatalf("expected models/byok-setup-required in disabled /v1beta/models (%d): %s", defResp.StatusCode, string(defBody))
	}

	cfgJSON := fmt.Sprintf(`{
		"schemaVersion": 2,
		"enabled": true,
		"multiProviderMode": false,
		"autoFailover": true,
		"activeProfileId": "prof_ds",
		"profiles": [
			{
				"id": "prof_ds",
				"name": "DeepSeek V4.1 Flash",
				"providerId": "openai",
				"apiKey": "sk-ds-key",
				"baseUrl": %q,
				"wireProtocol": "openai",
				"enabled": true,
				"priority": 0,
				"models": [
					{"modelId":"deepseek/deepseek-v4.1-flash","displayName":"DeepSeek V4.1 Flash","supportsThinking":true,"enabled":true,"maxTokens":1000000,"maxOutputTokens":65536,"supportedEfforts":["off","low","high","max"]},
					{"modelId":"tiny-model","displayName":"Tiny Model","enabled":true,"maxTokens":32000,"maxOutputTokens":65536}
				]
			},
			{
				"id": "prof_ant",
				"name": "Anthropic Direct",
				"providerId": "anthropic",
				"apiKey": "sk-ant-key",
				"baseUrl": %q,
				"wireProtocol": "anthropic",
				"enabled": true,
				"priority": 1,
				"models": [
					{"modelId":"claude-sonnet-4-20250514","displayName":"Claude 4 Sonnet","enabled":true,"maxTokens":200000,"maxOutputTokens":32768}
				]
			}
		]
	}`, openaiMock.URL+"/v1", anthropicMock.URL+"/v1")
	if ok, err := srv.SaveAIConfigJSON(cfgJSON); !ok || err != nil {
		t.Fatalf("SaveAIConfigJSON: ok=%v err=%v", ok, err)
	}

	// 1. GET /v1beta/models preserves 1.0M context for non-GenAI profile and floors <65536 -> 131072.
	reqModels, _ := http.NewRequest(http.MethodGet, base+"/v1beta/models", nil)
	reqModels.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	respModels, err := client.Do(reqModels)
	if err != nil {
		t.Fatalf("GET /v1beta/models: %v", err)
	}
	bModels, _ := io.ReadAll(respModels.Body)
	_ = respModels.Body.Close()
	var cat struct {
		Models []struct {
			Name             string `json:"name"`
			InputTokenLimit  int    `json:"inputTokenLimit"`
			OutputTokenLimit int    `json:"outputTokenLimit"`
		} `json:"models"`
	}
	if err := json.Unmarshal(bModels, &cat); err != nil {
		t.Fatalf("unmarshal /v1beta/models: %v (%s)", err, string(bModels))
	}
	var foundDS, foundTiny bool
	for _, m := range cat.Models {
		if strings.HasPrefix(m.Name, "models/deepseek/deepseek-v4.1-flash::effort=") {
			foundDS = true
			if m.InputTokenLimit != 1000000 || m.OutputTokenLimit != 32768 {
				t.Fatalf("deepseek model limits = (%d, %d), want (1000000, 32768)", m.InputTokenLimit, m.OutputTokenLimit)
			}
		}
		if m.Name == "models/tiny-model" {
			foundTiny = true
			if m.InputTokenLimit != 131072 {
				t.Fatalf("tiny-model inputTokenLimit = %d, want 131072", m.InputTokenLimit)
			}
		}
	}
	if !foundDS || !foundTiny {
		t.Fatalf("expected deepseek and tiny-model in /v1beta/models: %s", string(bModels))
	}

	// 2. POST /v1beta/models/deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse -> unwrapped native Gemini SSE with intact slash model ID.
	sReq, _ := http.NewRequest(http.MethodPost, base+"/v1beta/models/deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"halo"}]}]}`))
	sReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	sResp, err := client.Do(sReq)
	if err != nil {
		t.Fatalf("POST /v1beta streamGenerateContent: %v", err)
	}
	sBody, _ := io.ReadAll(sResp.Body)
	_ = sResp.Body.Close()
	sBodyStr := string(sBody)
	if sResp.StatusCode != http.StatusOK || !strings.Contains(sBodyStr, "halo deepseek") {
		t.Fatalf("unexpected streamGenerateContent (%d): %s", sResp.StatusCode, sBodyStr)
	}
	if strings.Contains(sBodyStr, `"response"`) {
		t.Fatalf("native /v1beta SSE must be unwrapped (no outer response key): %s", sBodyStr)
	}
	mu.Lock()
	gotModel, _ := lastOpenAIReq["model"].(string)
	gotPath := lastOpenAIPath
	mu.Unlock()
	if gotModel != "deepseek/deepseek-v4.1-flash" || !strings.HasSuffix(gotPath, "/chat/completions") {
		t.Fatalf("upstream OpenAI got model=%q path=%q, want deepseek/deepseek-v4.1-flash /chat/completions", gotModel, gotPath)
	}

	// 3. POST /v1beta/models/deepseek/deepseek-v4.1-flash:generateContent -> unwrapped Gemini JSON.
	gReq, _ := http.NewRequest(http.MethodPost, base+"/v1beta/models/deepseek/deepseek-v4.1-flash:generateContent",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"halo"}]}]}`))
	gReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	gResp, err := client.Do(gReq)
	if err != nil {
		t.Fatalf("POST /v1beta generateContent: %v", err)
	}
	gBody, _ := io.ReadAll(gResp.Body)
	_ = gResp.Body.Close()
	if gResp.StatusCode != http.StatusOK || !strings.Contains(string(gBody), "deepseek json") {
		t.Fatalf("unexpected generateContent (%d): %s", gResp.StatusCode, string(gBody))
	}
	var gParsed map[string]any
	if err := json.Unmarshal(gBody, &gParsed); err != nil {
		t.Fatalf("unmarshal generateContent JSON: %v", err)
	}
	if _, hasResp := gParsed["response"]; hasResp {
		t.Fatalf("native /v1beta JSON must be unwrapped (no outer response key): %s", string(gBody))
	}
	if _, hasCands := gParsed["candidates"]; !hasCands {
		t.Fatalf("expected top-level candidates in native /v1beta JSON: %s", string(gBody))
	}

	// 4. POST /v1beta/models/deepseek/deepseek-v4.1-flash:countTokens -> HTTP 200 {"totalTokens": ...}.
	cReq, _ := http.NewRequest(http.MethodPost, base+"/v1beta/models/deepseek/deepseek-v4.1-flash:countTokens",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hitung token kalimat ini"}]}]}`))
	cReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	cResp, err := client.Do(cReq)
	if err != nil {
		t.Fatalf("POST /v1beta countTokens: %v", err)
	}
	cBody, _ := io.ReadAll(cResp.Body)
	_ = cResp.Body.Close()
	if cResp.StatusCode != http.StatusOK || !strings.Contains(string(cBody), `"totalTokens"`) {
		t.Fatalf("unexpected countTokens (%d): %s", cResp.StatusCode, string(cBody))
	}

	// 5. Anthropic profile routed via /v1beta/models/... -> unwrapped native Gemini JSON.
	aReq, _ := http.NewRequest(http.MethodPost, base+"/v1beta/models/prof_ant::claude-sonnet-4-20250514:generateContent",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi claude"}]}]}`))
	aReq.Header.Set(HeaderGatewayToken, srv.GatewayToken())
	aResp, err := client.Do(aReq)
	if err != nil {
		t.Fatalf("POST /v1beta Anthropic translate: %v", err)
	}
	aBody, _ := io.ReadAll(aResp.Body)
	_ = aResp.Body.Close()
	if aResp.StatusCode != http.StatusOK || !strings.Contains(string(aBody), "claude via genai") {
		t.Fatalf("unexpected Anthropic via /v1beta (%d): %s", aResp.StatusCode, string(aBody))
	}
	var aParsed map[string]any
	if err := json.Unmarshal(aBody, &aParsed); err != nil {
		t.Fatalf("unmarshal Anthropic via /v1beta JSON: %v", err)
	}
	if _, hasResp := aParsed["response"]; hasResp {
		t.Fatalf("Anthropic via /v1beta must be unwrapped: %s", string(aBody))
	}
	mu.Lock()
	gotAntModel, _ := lastAnthropicReq["model"].(string)
	mu.Unlock()
	if gotAntModel != "claude-sonnet-4-20250514" {
		t.Fatalf("Anthropic upstream got model=%q", gotAntModel)
	}
}

func TestDesktopAnthropicStopCacheControlAndMaxTokensStreamFinish(t *testing.T) {
	// convertOpenAIToAnthropicRequest forwards stop -> stop_sequences and sets cache_control.
	req := convertOpenAIToAnthropicRequest(map[string]any{
		"model":      "claude-sonnet-4-20250514",
		"max_tokens": float64(4096),
		"stop":       []any{"END_TOKEN"},
		"messages": []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "user", "content": "first"},
			map[string]any{"role": "assistant", "content": "reply"},
			map[string]any{"role": "user", "content": "second"},
		},
		"tools": []any{
			map[string]any{"type": "function", "function": map[string]any{"name": "read_file", "parameters": map[string]any{"type": "object"}}},
		},
	}, "claude-sonnet-4-20250514", nil)
	if req["stop_sequences"] == nil {
		t.Fatalf("expected stop_sequences forwarded: %+v", req)
	}
	sysBlocks, ok := req["system"].([]any)
	if !ok || len(sysBlocks) == 0 {
		t.Fatalf("expected system block array with cache_control, got %#v", req["system"])
	}
	if cc, _ := sysBlocks[0].(map[string]any)["cache_control"].(map[string]any); cc == nil || cc["type"] != "ephemeral" {
		t.Fatalf("expected system cache_control ephemeral, got %#v", sysBlocks[0])
	}
	toolsArr := req["tools"].([]any)
	if cc, _ := toolsArr[len(toolsArr)-1].(map[string]any)["cache_control"].(map[string]any); cc == nil || cc["type"] != "ephemeral" {
		t.Fatalf("expected last tool cache_control ephemeral, got %#v", toolsArr[len(toolsArr)-1])
	}

	// streamAnthropicSSEToOpenAI must report finish_reason=length when stop_reason=max_tokens even with an active tool block.
	sse := strings.Join([]string{
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_1","name":"read_file"}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a\"}"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":5}}`,
		`data: {"type":"message_stop"}`,
	}, "\n\n")
	rec := httptest.NewRecorder()
	if err := streamAnthropicSSEToOpenAI(context.Background(), rec, strings.NewReader(sse), "claude-sonnet-4-20250514"); err != nil {
		t.Fatalf("streamAnthropicSSEToOpenAI failed: %v", err)
	}
	bodyStr := rec.Body.String()
	if !strings.Contains(bodyStr, `"finish_reason":"length"`) {
		t.Fatalf("expected finish_reason=length on max_tokens with active tool block, got %s", bodyStr)
	}
}

func TestDesktopAnthropicAdaptiveThinkingResponseFormatAndThinkingReplay(t *testing.T) {
	// 1. response_format + signed thinking_blocks replay
	req := convertOpenAIToAnthropicRequest(map[string]any{
		"model":           "claude-opus-4-7",
		"reasoning_effort": "xhigh",
		"response_format": map[string]any{"type": "json_object"},
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
			map[string]any{
				"role":              "assistant",
				"content":           "done",
				"reasoning_content": "",
				"thinking_blocks": []any{
					map[string]any{"type": "thinking", "thinking": "plan", "signature": "sig_42"},
					map[string]any{"type": "redacted_thinking", "data": "red_99"},
				},
			},
			map[string]any{"role": "user", "content": "next"},
		},
	}, "claude-opus-4-7", nil)
	sysText := ""
	if sysBlocks, ok := req["system"].([]any); ok && len(sysBlocks) > 0 {
		sysText, _ = sysBlocks[0].(map[string]any)["text"].(string)
	} else if s, ok := req["system"].(string); ok {
		sysText = s
	}
	if !strings.Contains(sysText, "valid JSON") {
		t.Fatalf("expected response_format JSON instruction in system prompt, got %q", sysText)
	}
	if think, _ := req["thinking"].(map[string]any); think == nil || think["type"] != "adaptive" {
		t.Fatalf("expected adaptive thinking on claude-opus-4-7, got %#v", req["thinking"])
	}
	if oc, _ := req["output_config"].(map[string]any); oc == nil || oc["effort"] != "xhigh" {
		t.Fatalf("expected output_config.effort=xhigh on claude-opus-4-7, got %#v", req["output_config"])
	}
	msgs := req["messages"].([]any)
	asstBlocks := msgs[1].(map[string]any)["content"].([]any)
	if len(asstBlocks) < 3 {
		t.Fatalf("expected thinking + redacted_thinking + text blocks, got %#v", asstBlocks)
	}
	b0 := asstBlocks[0].(map[string]any)
	b1 := asstBlocks[1].(map[string]any)
	if b0["type"] != "thinking" || b0["signature"] != "sig_42" || b1["type"] != "redacted_thinking" || b1["data"] != "red_99" {
		t.Fatalf("unexpected replayed thinking blocks: %#v %#v", b0, b1)
	}

	// 2. Legacy Claude 4.5 with profileJSON maxOutputTokens preserves headroom
	profile := map[string]any{"models": []any{map[string]any{"modelId": "claude-sonnet-4-5-20250929", "maxOutputTokens": float64(16384)}}}
	reqLegacy := convertOpenAIToAnthropicRequest(map[string]any{
		"model":            "claude-sonnet-4-5-20250929",
		"max_tokens":       float64(16384),
		"reasoning_effort": "high",
		"messages":         []any{map[string]any{"role": "user", "content": "hi"}},
	}, "claude-sonnet-4-5-20250929", profile)
	lt, _ := reqLegacy["thinking"].(map[string]any)
	if lt == nil || lt["type"] != "enabled" {
		t.Fatalf("expected legacy enabled thinking on 4.5, got %#v", reqLegacy["thinking"])
	}
	if jsonInt(reqLegacy["max_tokens"])-jsonInt(lt["budget_tokens"]) < 4096 {
		t.Fatalf("expected >=4096 headroom on legacy 4.5, got max_tokens=%d budget=%d", jsonInt(reqLegacy["max_tokens"]), jsonInt(lt["budget_tokens"]))
	}
}

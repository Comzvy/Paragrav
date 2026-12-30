package workbench

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
)

var (
	sidecarHTMLRootAttrRe = regexp.MustCompile(`(?i)(\b(?:href|src|action|poster)\s*=\s*)(["'])(/[^"'/][^"']*)(["'])`)
	sidecarCSSRootURLRe   = regexp.MustCompile(`(?i)(url\(\s*)(["']?)(/[^)"'/][^)"']*)(["']?\s*\))`)
)

const (
	maxSidecarTrackedPorts = 64
	maxSidecarRespBytes    = 16 << 20 // 16 MiB
	maxSysExecBodyBytes    = 4 << 20  // 4 MiB
)

type upstreamURLProvider interface {
	UpstreamURL() string
}

func newLoopbackCoreTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil, // Never route loopback Core calls through HTTP_PROXY.
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			// Loopback-only self-signed language_server.exe certificate.
			InsecureSkipVerify: true, //nolint:gosec // Strictly enforced loopback-only in resolveCoreUpstreamURL.
		},
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:    false,
	}
}

func newLoopbackPlainTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 0, // Allow long streaming inference / exec calls.
	}
}

// resolveCoreUpstreamURL returns the validated loopback upstream URL for the
// active Core language_server process, or (nil, false) when Core is absent.
func (s *Server) resolveCoreUpstreamURL() (*url.URL, bool) {
	if s.opts.Core == nil {
		return nil, false
	}

	candidates := make([]string, 0, 5)
	if provider, ok := s.opts.Core.(upstreamURLProvider); ok {
		if u := strings.TrimSpace(provider.UpstreamURL()); u != "" {
			candidates = append(candidates, u)
		}
	}
	if u := strings.TrimSpace(s.opts.Core.BackendBaseURL()); u != "" {
		candidates = append(candidates, u)
	}
	st := s.opts.Core.Status()
	if u := strings.TrimSpace(st.BackendBaseURL); u != "" {
		candidates = append(candidates, u)
	}
	if st.HTTPPort > 0 {
		candidates = append(candidates, fmt.Sprintf("http://127.0.0.1:%d", st.HTTPPort))
	} else if p := s.opts.Core.HTTPPort(); p > 0 {
		candidates = append(candidates, fmt.Sprintf("http://127.0.0.1:%d", p))
	}
	if st.HTTPSPort > 0 {
		candidates = append(candidates, fmt.Sprintf("https://127.0.0.1:%d", st.HTTPSPort))
	} else if p := s.opts.Core.HTTPSPort(); p > 0 {
		candidates = append(candidates, fmt.Sprintf("https://127.0.0.1:%d", p))
	}

	for _, raw := range candidates {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
			continue
		}
		if u.Host == "" || !isLoopbackHost(u.Hostname()) {
			continue
		}
		return u, true
	}
	return nil, false
}

func isCrossSiteFetch(r *http.Request) bool {
	sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	return sfs != "" && sfs != "same-origin" && sfs != "none"
}

func isCORSSafelistedMediaType(r *http.Request) bool {
	for _, rawCT := range r.Header.Values("Content-Type") {
		mt := strings.ToLower(strings.TrimSpace(strings.SplitN(rawCT, ";", 2)[0]))
		if mt == "application/x-www-form-urlencoded" || mt == "multipart/form-data" || mt == "text/plain" {
			return true
		}
	}
	return false
}

// isAllowedGatewayAIPath restricts /__paragrav_ai/* strictly to AI inference
// and model-discovery endpoints, blocking privilege escalation to /gateway*.
func isAllowedGatewayAIPath(rawSubPath string) bool {
	clean := path.Clean("/" + strings.TrimSpace(rawSubPath))
	if clean == "/health" ||
		clean == "/v1" || strings.HasPrefix(clean, "/v1/") ||
		clean == "/v1beta" || strings.HasPrefix(clean, "/v1beta/") ||
		clean == "/models" || strings.HasPrefix(clean, "/models/") ||
		clean == "/chat/completions" || strings.HasPrefix(clean, "/chat/completions/") ||
		clean == "/messages" || strings.HasPrefix(clean, "/messages/") {
		return true
	}
	return false
}

// handleCoreProxy reverse-proxies ConnectRPC (/exa.*, /jetski.*, *Service/*)
// and any non-static API routes to the loopback Core server with FlushInterval: -1
// for zero-buffer SSE/ConnectRPC server streaming.
func (s *Server) handleCoreProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requireUISession(w, r) {
		return
	}
	if !s.isAllowedOrigin(r) || isCrossSiteFetch(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "Forbidden origin",
		})
		return
	}
	if (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch) &&
		strings.TrimSpace(r.Header.Get("Origin")) != "" && isCORSSafelistedMediaType(r) {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{
			"ok":    false,
			"error": "Unsupported media type on Core RPC route",
		})
		return
	}

	target, ok := s.resolveCoreUpstreamURL()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "Paragrav Core is not running",
			"mode":  s.effectiveMode(),
		})
		return
	}

	csrf := s.csrfToken()
	upstreamOrigin := target.Scheme + "://" + target.Host

	proxy := &httputil.ReverseProxy{
		Transport:     s.coreTransport,
		FlushInterval: -1, // Immediate flush for ConnectRPC / SSE streaming responses.
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			if csrf != "" && pr.Out.Header.Get("x-codeium-csrf-token") == "" {
				pr.Out.Header.Set("x-codeium-csrf-token", csrf)
			}
			if pr.In.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", upstreamOrigin)
			}
			if pr.In.Header.Get("Referer") != "" {
				pr.Out.Header.Set("Referer", upstreamOrigin+"/")
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeJSON(rw, http.StatusBadGateway, map[string]any{
				"ok":    false,
				"error": "Core upstream proxy error: " + err.Error(),
			})
		},
	}
	proxy.ServeHTTP(w, r)
}

func isWebSocketUpgrade(r *http.Request) bool {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	conn := strings.ToLower(r.Header.Get("Connection"))
	return strings.Contains(conn, "upgrade")
}

// handleWebSocketTunnel performs a pure-Go HTTP Upgrade Hijack and raw
// bidirectional TCP/TLS tunnel to Core for /connect-websocket.
func (s *Server) handleWebSocketTunnel(w http.ResponseWriter, r *http.Request) {
	if !s.requireUISession(w, r) {
		return
	}
	if !s.isAllowedOrigin(r) || isCrossSiteFetch(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden WebSocket origin"})
		return
	}
	target, ok := s.resolveCoreUpstreamURL()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "Paragrav Core is not running",
			"mode":  s.effectiveMode(),
		})
		return
	}

	dialAddr := target.Host
	if _, _, err := net.SplitHostPort(dialAddr); err != nil {
		if strings.EqualFold(target.Scheme, "https") {
			dialAddr = net.JoinHostPort(dialAddr, "443")
		} else {
			dialAddr = net.JoinHostPort(dialAddr, "80")
		}
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var (
		upstreamConn net.Conn
		err          error
	)
	if strings.EqualFold(target.Scheme, "https") {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config: &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec // Verified loopback-only target.
			},
		}
		upstreamConn, err = tlsDialer.DialContext(r.Context(), "tcp", dialAddr)
	} else {
		upstreamConn, err = dialer.DialContext(r.Context(), "tcp", dialAddr)
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "Core WebSocket dial failed: " + err.Error(),
		})
		return
	}

	csrf := s.csrfToken()
	reqURL := *r.URL
	if csrf != "" {
		q := reqURL.Query()
		if q.Get("csrf_token") == "" && q.Get("csrfToken") == "" {
			q.Set("csrf_token", csrf)
			reqURL.RawQuery = q.Encode()
		}
	}

	upReq := &http.Request{
		Method:     http.MethodGet,
		URL:        &reqURL,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Host:       target.Host,
		Header:     make(http.Header),
	}

	forwardHeaders := []string{
		"Upgrade",
		"Connection",
		"Sec-WebSocket-Key",
		"Sec-WebSocket-Version",
		"Sec-WebSocket-Protocol",
		"Sec-WebSocket-Extensions",
		"X-Codeium-Csrf-Token",
		"Connect-Protocol-Version",
		"Cookie",
		"User-Agent",
		"Accept-Language",
	}
	for _, h := range forwardHeaders {
		if vals := r.Header.Values(h); len(vals) > 0 {
			for _, v := range vals {
				upReq.Header.Add(h, v)
			}
		}
	}
	if upReq.Header.Get("Upgrade") == "" {
		upReq.Header.Set("Upgrade", "websocket")
	}
	if upReq.Header.Get("Connection") == "" {
		upReq.Header.Set("Connection", "Upgrade")
	}
	if csrf != "" && upReq.Header.Get("X-Codeium-Csrf-Token") == "" {
		upReq.Header.Set("X-Codeium-Csrf-Token", csrf)
	}
	// Rewrite Origin to upstream loopback origin so Core accepts the upgrade.
	upReq.Header.Set("Origin", target.Scheme+"://"+target.Host)

	_ = upstreamConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := upReq.Write(upstreamConn); err != nil {
		_ = upstreamConn.Close()
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "Core WebSocket handshake write failed: " + err.Error(),
		})
		return
	}

	upstreamBR := bufio.NewReader(upstreamConn)
	upResp, err := http.ReadResponse(upstreamBR, upReq)
	if err != nil {
		_ = upstreamConn.Close()
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "Core WebSocket handshake read failed: " + err.Error(),
		})
		return
	}

	// Non-101 upstream response: forward status, headers, and body cleanly without Hijack.
	if upResp.StatusCode != http.StatusSwitchingProtocols {
		defer upResp.Body.Close()
		defer upstreamConn.Close()
		copyHeader(w.Header(), upResp.Header)
		w.WriteHeader(upResp.StatusCode)
		_, _ = io.Copy(w, upResp.Body)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstreamConn.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":    false,
			"error": "HTTP hijacking unsupported",
		})
		return
	}
	clientConn, clientBRW, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		return
	}
	_ = upstreamConn.SetDeadline(time.Time{})
	_ = clientConn.SetDeadline(time.Time{})

	// Write raw HTTP/1.1 101 Switching Protocols response back to WebView2/client.
	var respBuf bytes.Buffer
	respBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = upResp.Header.Write(&respBuf)
	respBuf.WriteString("\r\n")
	if _, err := clientConn.Write(respBuf.Bytes()); err != nil {
		_ = clientConn.Close()
		_ = upstreamConn.Close()
		return
	}

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = clientConn.Close()
			_ = upstreamConn.Close()
		})
	}
	defer closeBoth()

	// Drain any buffered frame bytes already read during handshake parsing.
	if n := upstreamBR.Buffered(); n > 0 {
		if _, err := io.CopyN(clientConn, upstreamBR, int64(n)); err != nil {
			return
		}
	}
	if n := clientBRW.Reader.Buffered(); n > 0 {
		if _, err := io.CopyN(upstreamConn, clientBRW.Reader, int64(n)); err != nil {
			return
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(upstreamConn, clientConn)
		closeWrite(upstreamConn)
	}()
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(clientConn, upstreamConn)
		closeWrite(clientConn)
	}()

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()

	select {
	case <-doneCh:
	case <-s.shutdownSignal():
		closeBoth()
		<-doneCh
	}
}

func closeWrite(c net.Conn) {
	type halfCloser interface {
		CloseWrite() error
	}
	if hc, ok := c.(halfCloser); ok {
		_ = hc.CloseWrite()
		return
	}
	_ = c.Close()
}

// handleGatewayAIProxy proxies token-gated same-origin requests from
// /__paragrav_ai/* to the local System/AI Gateway (injecting X-Agy-Gateway-Token
// server-side and stripping browser Origin so Gateway accepts them cleanly).
func (s *Server) handleGatewayAIProxy(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeStandaloneProxy(w, r) {
		return
	}
	subPath := strings.TrimPrefix(r.URL.Path, "/__paragrav_ai")
	if subPath == "" {
		subPath = "/"
	}
	cleanSubPath := path.Clean("/" + subPath)
	if !isAllowedGatewayAIPath(cleanSubPath) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "Forbidden AI gateway route",
		})
		return
	}
	gwPort := s.gatewayPort()
	if gwPort <= 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Gateway unavailable"})
		return
	}
	target, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", gwPort))
	subPath = cleanSubPath
	gwToken := s.gatewayToken()

	proxy := &httputil.ReverseProxy{
		Transport:     s.gwTransport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = subPath
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			// Gateway rejects any non-empty Origin with 403; workbench already verified same-origin.
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("X-Paragrav-Bridge-Token")
			if gwToken != "" {
				pr.Out.Header.Set("X-Agy-Gateway-Token", gwToken)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeJSON(rw, http.StatusBadGateway, map[string]any{
				"ok":    false,
				"error": "AI Gateway proxy error: " + err.Error(),
			})
		},
	}
	proxy.ServeHTTP(w, r)
}

// handleGatewaySysProxy proxies token-gated same-origin requests from
// /__paragrav_sys/* (including POST /__paragrav_sys/exec -> POST /gateway)
// to the local System Gateway, injecting X-Agy-Gateway-Token server-side.
func (s *Server) handleGatewaySysProxy(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeStandaloneProxy(w, r) {
		return
	}
	gwPort := s.gatewayPort()
	if gwPort <= 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Gateway unavailable"})
		return
	}

	sub := strings.TrimPrefix(r.URL.Path, "/__paragrav_sys/")
	gwToken := s.gatewayToken()
	baseTarget := fmt.Sprintf("http://127.0.0.1:%d", gwPort)

	if sub == "exec" {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxSysExecBodyBytes)
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "Request body too large"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid exec body"})
			return
		}

		// Wrap ExecRequest into Gateway's {"command":"exec","payload":...} envelope
		// unless the caller already sent an explicit {"command":...} object.
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(rawBody, &probe); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Malformed JSON payload"})
			return
		}
		outBody := rawBody
		if _, hasCmd := probe["command"]; !hasCmd {
			env := map[string]any{
				"command": "exec",
				"payload": json.RawMessage(rawBody),
			}
			wrapped, mErr := json.Marshal(env)
			if mErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "Failed to encode exec request"})
				return
			}
			outBody = wrapped
		}

		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, baseTarget+"/gateway", bytes.NewReader(outBody))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if gwToken != "" {
			req.Header.Set("X-Agy-Gateway-Token", gwToken)
		}

		resp, err := (&http.Client{Transport: s.gwTransport}).Do(req)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Gateway exec failed: " + err.Error()})
			return
		}
		defer resp.Body.Close()

		copyHeader(w.Header(), resp.Header)
		w.Header().Set("Cache-Control", cacheControlNoStore)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}

	var gwPath string
	switch sub {
	case "", "gateway":
		gwPath = "/gateway"
	default:
		gwPath = path.Clean("/gateway/" + strings.TrimPrefix(sub, "/"))
		if gwPath != "/gateway" && !strings.HasPrefix(gwPath, "/gateway/") {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden gateway path"})
			return
		}
	}

	target, _ := url.Parse(baseTarget)
	proxy := &httputil.ReverseProxy{
		Transport:     s.gwTransport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = gwPath
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("X-Paragrav-Bridge-Token")
			if gwToken != "" {
				pr.Out.Header.Set("X-Agy-Gateway-Token", gwToken)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeJSON(rw, http.StatusBadGateway, map[string]any{
				"ok":    false,
				"error": "System Gateway proxy error: " + err.Error(),
			})
		},
	}
	proxy.ServeHTTP(w, r)
}

func (s *Server) authorizeStandaloneProxy(w http.ResponseWriter, r *http.Request) bool {
	if !s.isAllowedOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
		return false
	}
	tok := r.Header.Get("X-Paragrav-Bridge-Token")
	if !config.ConstantTimeEqual(s.bridgeToken(), tok) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized proxy request"})
		return false
	}
	return true
}

// sidecarProxy mirrors SidecarAuthProxy.kt for /__paragrav_sidecar/<port>/*
// with strict loopback-only port allowlisting, token & cookie replay, SSE
// streaming, and a 16 MiB cap on non-SSE buffered responses.
type sidecarProxy struct {
	mu         sync.RWMutex
	tokens     map[int]string
	secrets    map[int]string
	cookies    map[int]string
	registered map[int]bool
	lastUsed   map[int]time.Time
	transport  *http.Transport
}

func newSidecarProxy() *sidecarProxy {
	return &sidecarProxy{
		tokens:     make(map[int]string),
		secrets:    make(map[int]string),
		cookies:    make(map[int]string),
		registered: make(map[int]bool),
		lastUsed:   make(map[int]time.Time),
		transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:    16,
			IdleConnTimeout: 60 * time.Second,
		},
	}
}

func (p *sidecarProxy) closeIdle() {
	if p != nil && p.transport != nil {
		p.transport.CloseIdleConnections()
	}
}

func (s *Server) isAllowedSidecarPort(port int) bool {
	if port < 1024 || port > 65535 {
		return false
	}
	if config.IsReservedLoopbackPort(port) {
		return false
	}
	if port == s.Port() || port == s.opts.Ports.WorkbenchPort ||
		port == s.opts.Ports.CorePort || port == s.opts.Ports.CoreHTTPPort ||
		port == s.opts.Ports.GatewayPort || port == s.opts.Ports.LocalAIPort ||
		port == s.opts.Ports.OpenCodePort ||
		port == config.DefaultOpenCodePort || port == config.DefaultOpenCodeDevPort ||
		port == s.gatewayPort() || port == s.localAIPort() {
		return false
	}
	if s.opts.OpenCode != nil {
		if ocPort := s.opts.OpenCode.Port(); ocPort > 0 && port == ocPort {
			return false
		}
	}
	if s.opts.Core != nil {
		if port == s.opts.Core.HTTPSPort() || port == s.opts.Core.HTTPPort() {
			return false
		}
	}
	return true
}

func sidecarPresentedSecret(r *http.Request) string {
	if v := strings.TrimSpace(r.URL.Query().Get(sidecarSecretQuery)); v != "" {
		return v
	}
	return strings.TrimSpace(r.Header.Get("X-Paragrav-Sidecar-Secret"))
}

func (s *Server) isAllowedSidecarOrigin(r *http.Request, secretOK bool) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if strings.EqualFold(origin, "null") {
		// Sandboxed sidecar iframes use an opaque origin. Accept it only after
		// the per-port workbench secret has already been checked.
		return secretOK
	}
	return s.isAllowedOrigin(r)
}

func (s *Server) handleSidecarRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
		return
	}
	if !s.requireUISession(w, r) {
		return
	}
	if !s.isAllowedOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
		return
	}
	tok := r.Header.Get("X-Paragrav-Bridge-Token")
	if !config.ConstantTimeEqual(s.bridgeToken(), tok) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized"})
		return
	}
	var req struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid register payload"})
		return
	}
	secret, err := s.registerSidecar(req.Port, req.Token)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "secret": secret, "port": req.Port})
}

func (s *Server) registerSidecar(port int, sidecarToken string) (string, error) {
	if !s.isAllowedSidecarPort(port) {
		return "", fmt.Errorf("sidecar port not allowed")
	}
	sidecarToken = strings.TrimSpace(sidecarToken)
	s.sidecarProxy.mu.Lock()
	defer s.sidecarProxy.mu.Unlock()
	if existing := s.sidecarProxy.secrets[port]; existing != "" && s.sidecarProxy.registered[port] {
		if sidecarToken != "" {
			s.sidecarProxy.tokens[port] = sidecarToken
		}
		s.sidecarProxy.lastUsed[port] = time.Now()
		return existing, nil
	}
	secret, err := config.GenerateHexToken(32)
	if err != nil {
		return "", fmt.Errorf("sidecar secret: %w", err)
	}
	s.sidecarProxy.pruneIfFullLocked(port)
	s.sidecarProxy.secrets[port] = secret
	s.sidecarProxy.tokens[port] = sidecarToken
	s.sidecarProxy.registered[port] = true
	s.sidecarProxy.lastUsed[port] = time.Now()
	return secret, nil
}

func (s *Server) handleSidecarProxy(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/__paragrav_sidecar/")
	slash := strings.IndexByte(trimmed, '/')
	portStr := trimmed
	subPath := "/"
	if slash >= 0 {
		portStr = trimmed[:slash]
		subPath = trimmed[slash:]
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || !s.isAllowedSidecarPort(port) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Sidecar port not allowed"})
		return
	}

	presented := sidecarPresentedSecret(r)
	s.sidecarProxy.mu.Lock()
	alreadyRegistered := s.sidecarProxy.registered[port]
	knownSecret := s.sidecarProxy.secrets[port]
	knownToken := s.sidecarProxy.tokens[port]
	cookie := s.sidecarProxy.cookies[port]
	if alreadyRegistered {
		s.sidecarProxy.lastUsed[port] = time.Now()
	}
	s.sidecarProxy.mu.Unlock()

	secretOK := alreadyRegistered && knownSecret != "" && config.ConstantTimeEqual(knownSecret, presented)
	if !secretOK {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Sidecar port not registered"})
		return
	}
	if !s.isAllowedSidecarOrigin(r, secretOK) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
		return
	}

	// Support CORS preflight from CSP-sandboxed (Origin: null) sidecar iframes
	// strictly scoped to /__paragrav_sidecar/<port>/* after the secret check.
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Origin")), "null") {
		w.Header().Set("Access-Control-Allow-Origin", "null")
		w.Header().Set("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS")
			if reqHdrs := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers")); reqHdrs != "" {
				w.Header().Set("Access-Control-Allow-Headers", reqHdrs)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}

	// Support WebSocket upgrades over /__paragrav_sidecar/<port>/* (e.g. live sidecar RPC/events).
	if isWebSocketUpgrade(r) {
		s.handleSidecarWebSocketTunnel(w, r, port, subPath, knownToken, cookie)
		return
	}

	q := r.URL.Query()
	q.Del(sidecarSecretQuery)
	q.Del(uiBootQueryKey)
	if cookie == "" && q.Get("token") == "" && knownToken != "" {
		q.Set("token", knownToken)
	}
	targetURL := fmt.Sprintf("http://127.0.0.1:%d%s", port, subPath)
	if encodedQ := q.Encode(); encodedQ != "" {
		targetURL += "?" + encodedQ
	}

	var reqBody io.Reader
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		reqBody = http.MaxBytesReader(w, r.Body, maxSidecarRespBytes)
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, reqBody)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid sidecar request"})
		return
	}
	for _, h := range []string{"Accept", "Accept-Language", "Content-Type", "Range", "Cache-Control", "Pragma", "Last-Event-ID"} {
		if v := r.Header.Get(h); v != "" {
			upReq.Header.Set(h, v)
		}
	}
	upReq.Header.Set("Accept-Encoding", "identity")
	if knownToken != "" {
		upReq.Header.Set("X-Sidecar-Token", knownToken)
	}
	upReq.Header.Set("Sec-Fetch-Site", "same-origin")
	upReq.Header.Set("Referer", fmt.Sprintf("http://127.0.0.1:%d%s", port, subPath))
	// Origin is rewritten only for ports the workbench registered and that
	// presented the per-port secret. Unregistered ports never reach this path.
	if r.Header.Get("Origin") != "" {
		upReq.Header.Set("Origin", fmt.Sprintf("http://127.0.0.1:%d", port))
	}
	if cookie != "" {
		upReq.Header.Set("Cookie", cookie)
	}

	client := &http.Client{
		Transport: s.sidecarProxy.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(upReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar upstream error: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	_ = s.sidecarProxy.captureCookies(port, resp.Header.Values("Set-Cookie"))
	ct := strings.ToLower(resp.Header.Get("Content-Type"))

	sidecarPrefix := fmt.Sprintf("/__paragrav_sidecar/%d", port)
	copySafeSidecarHeaders := func(stripValidators bool) {
		for k, vals := range resp.Header {
			kl := strings.ToLower(k)
			if kl == "set-cookie" || kl == "transfer-encoding" || kl == "connection" ||
				kl == "content-length" || kl == "x-frame-options" ||
				kl == "content-security-policy" || kl == "content-security-policy-report-only" {
				continue
			}
			if stripValidators && (kl == "etag" || kl == "last-modified") {
				continue
			}
			if kl == "location" {
				for _, v := range vals {
					w.Header().Add(k, appendQuerySecret(rewriteSidecarLocation(v, port, sidecarPrefix), knownSecret))
				}
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		applySidecarIsolation(w)
	}

	// Stream SSE directly without buffering.
	if strings.Contains(ct, "text/event-stream") && r.Method != http.MethodHead {
		copySafeSidecarHeaders(false)
		w.WriteHeader(resp.StatusCode)
		flusher, canFlush := w.(http.Flusher)
		buf := make([]byte, 4096)
		for {
			n, rErr := resp.Body.Read(buf)
			if n > 0 {
				if _, wErr := w.Write(buf[:n]); wErr != nil {
					return
				}
				if canFlush {
					flusher.Flush()
				}
			}
			if rErr != nil {
				return
			}
		}
	}

	if r.Method == http.MethodHead || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		copySafeSidecarHeaders(false)
		w.WriteHeader(resp.StatusCode)
		return
	}

	if resp.ContentLength > maxSidecarRespBytes {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar response exceeded size limit"})
		return
	}
	limited := io.LimitReader(resp.Body, maxSidecarRespBytes+1)
	bodyBytes, err := io.ReadAll(limited)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar read error"})
		return
	}
	if len(bodyBytes) > maxSidecarRespBytes {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar response exceeded size limit"})
		return
	}

	rewritten := false
	isHTMLResp := strings.Contains(ct, "text/html")
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if isHTMLResp {
			bodyBytes = rewriteSidecarHTML(bodyBytes, port, sidecarPrefix, knownSecret)
			rewritten = true
		} else if strings.Contains(ct, "text/css") {
			bodyBytes = rewriteSidecarCSS(bodyBytes, sidecarPrefix, knownSecret)
			rewritten = true
		}
	}

	copySafeSidecarHeaders(rewritten)
	if rewritten {
		w.Header().Set("Cache-Control", cacheControlNoStore)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(bodyBytes)))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(bodyBytes)
}

func rewriteSidecarLocation(loc string, port int, sidecarPrefix string) string {
	trimmed := strings.TrimSpace(loc)
	if trimmed == "" {
		return loc
	}
	if strings.HasPrefix(trimmed, sidecarPrefix+"/") || trimmed == sidecarPrefix {
		return trimmed
	}
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		return sidecarPrefix + trimmed
	}
	u, err := url.Parse(trimmed)
	if err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && isLoopbackHost(u.Hostname()) {
		if p, pErr := strconv.Atoi(u.Port()); pErr == nil && p == port {
			path := u.EscapedPath()
			if path == "" {
				path = "/"
			}
			out := sidecarPrefix + path
			if u.RawQuery != "" {
				out += "?" + u.RawQuery
			}
			if u.Fragment != "" {
				out += "#" + u.Fragment
			}
			return out
		}
	}
	return loc
}

func applySidecarIsolation(w http.ResponseWriter) {
	// Isolate every proxied sidecar response, including SVG, XHTML, and
	// untyped bodies, so a document load cannot read the workbench token.
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-modals allow-popups allow-downloads; frame-ancestors 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.TrimSpace(w.Header().Get("Content-Type")) == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
}

func rewriteSidecarHTML(raw []byte, port int, sidecarPrefix, secret string) []byte {
	html := string(raw)
	html = sidecarHTMLRootAttrRe.ReplaceAllStringFunc(html, func(match string) string {
		sub := sidecarHTMLRootAttrRe.FindStringSubmatch(match)
		if len(sub) != 5 {
			return match
		}
		p := sub[3]
		if strings.HasPrefix(p, sidecarPrefix+"/") || p == sidecarPrefix || strings.HasPrefix(p, "/__paragrav_") {
			return match
		}
		return sub[1] + sub[2] + appendQuerySecret(sidecarPrefix+p, secret) + sub[4]
	})

	shim := fmt.Sprintf(`<script>(function(){if(window.__agSidecarShim)return;window.__agSidecarShim=1;`+
		`var P=%q,PORT=%d,SEC=%q;`+
		`function withSec(u){if(typeof u!=="string"||!u||!SEC)return u;if(u.indexOf("ag_wb=")>=0)return u;return u+(u.indexOf("?")>=0?"&":"?")+"ag_wb="+encodeURIComponent(SEC);}`+
		`function rw(u){if(typeof u!=="string"||!u)return u;`+
		`if(u.indexOf(P+"/")===0||u===P)return withSec(u);`+
		`if(u.charAt(0)==="/"&&u.charAt(1)!=="/"){if(u.indexOf("/__paragrav_")===0)return u;return withSec(P+u);}`+
		`try{var p=new URL(u,location.href);`+
		`var h=(p.hostname||"").toLowerCase();`+
		`if((h==="127.0.0.1"||h==="localhost"||h==="::1")&&Number(p.port)===PORT){`+
		`var sch=(p.protocol==="ws:"||p.protocol==="wss:")?(location.protocol==="https:"?"wss:":"ws:"):location.protocol;`+
		`return withSec(sch+"//"+location.host+P+(p.pathname||"/")+p.search+p.hash);}`+
		`}catch(_){}return u;}`+
		`var of=window.fetch;if(typeof of==="function"){window.fetch=function(i,init){`+
		`if(typeof i==="string"){i=rw(i);}else if(i&&typeof Request!=="undefined"&&i instanceof Request){`+
		`var nu=rw(i.url);if(nu!==i.url){try{i=new Request(nu,i);}catch(_){}}}`+
		`return of.call(this,i,init);};}`+
		`if(window.XMLHttpRequest&&XMLHttpRequest.prototype){var oo=XMLHttpRequest.prototype.open;`+
		`XMLHttpRequest.prototype.open=function(m,u){var a=Array.prototype.slice.call(arguments);a[1]=rw(u);return oo.apply(this,a);};}`+
		`var OE=window.EventSource;if(typeof OE==="function"){window.EventSource=function(u,c){return new OE(rw(u),c);};window.EventSource.prototype=OE.prototype;}`+
		`var OW=window.WebSocket;if(typeof OW==="function"){window.WebSocket=function(u,pr){return pr!==undefined?new OW(rw(u),pr):new OW(rw(u));};window.WebSocket.prototype=OW.prototype;window.WebSocket.CONNECTING=OW.CONNECTING;window.WebSocket.OPEN=OW.OPEN;window.WebSocket.CLOSING=OW.CLOSING;window.WebSocket.CLOSED=OW.CLOSED;}`+
		`})();</script>`, sidecarPrefix, port, secret)

	return []byte(injectHeadSnippet(html, shim))
}

func rewriteSidecarCSS(raw []byte, sidecarPrefix, secret string) []byte {
	css := string(raw)
	css = sidecarCSSRootURLRe.ReplaceAllStringFunc(css, func(match string) string {
		sub := sidecarCSSRootURLRe.FindStringSubmatch(match)
		if len(sub) != 5 {
			return match
		}
		p := sub[3]
		if strings.HasPrefix(p, sidecarPrefix+"/") || p == sidecarPrefix || strings.HasPrefix(p, "/__paragrav_") {
			return match
		}
		return sub[1] + sub[2] + appendQuerySecret(sidecarPrefix+p, secret) + sub[4]
	})
	return []byte(css)
}

func (s *Server) handleSidecarWebSocketTunnel(w http.ResponseWriter, r *http.Request, port int, subPath, knownToken, cookie string) {
	dialAddr := fmt.Sprintf("127.0.0.1:%d", port)
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	upstreamConn, err := dialer.DialContext(r.Context(), "tcp", dialAddr)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar WebSocket dial failed: " + err.Error()})
		return
	}

	reqURL := *r.URL
	reqURL.Path = subPath
	reqURL.RawPath = ""
	q := reqURL.Query()
	q.Del(sidecarSecretQuery)
	q.Del(uiBootQueryKey)
	if cookie == "" && q.Get("token") == "" && knownToken != "" {
		q.Set("token", knownToken)
	}
	reqURL.RawQuery = q.Encode()

	upReq := &http.Request{
		Method:     http.MethodGet,
		URL:        &reqURL,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Host:       dialAddr,
		Header:     make(http.Header),
	}
	for _, h := range []string{"Upgrade", "Connection", "Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol", "Sec-WebSocket-Extensions", "User-Agent"} {
		for _, v := range r.Header.Values(h) {
			upReq.Header.Add(h, v)
		}
	}
	if upReq.Header.Get("Upgrade") == "" {
		upReq.Header.Set("Upgrade", "websocket")
	}
	if upReq.Header.Get("Connection") == "" {
		upReq.Header.Set("Connection", "Upgrade")
	}
	upReq.Header.Set("X-Sidecar-Token", knownToken)
	upReq.Header.Set("Origin", "http://"+dialAddr)
	if cookie != "" {
		upReq.Header.Set("Cookie", cookie)
	}

	_ = upstreamConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := upReq.Write(upstreamConn); err != nil {
		_ = upstreamConn.Close()
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar WS write failed: " + err.Error()})
		return
	}
	upstreamBR := bufio.NewReader(upstreamConn)
	upResp, err := http.ReadResponse(upstreamBR, upReq)
	if err != nil {
		_ = upstreamConn.Close()
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Sidecar WS read failed: " + err.Error()})
		return
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols {
		defer upResp.Body.Close()
		defer upstreamConn.Close()
		copyHeader(w.Header(), upResp.Header)
		w.WriteHeader(upResp.StatusCode)
		_, _ = io.Copy(w, upResp.Body)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstreamConn.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "HTTP hijacking unsupported"})
		return
	}
	clientConn, clientBRW, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		return
	}
	_ = upstreamConn.SetDeadline(time.Time{})
	_ = clientConn.SetDeadline(time.Time{})

	var respBuf bytes.Buffer
	respBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = upResp.Header.Write(&respBuf)
	respBuf.WriteString("\r\n")
	if _, err := clientConn.Write(respBuf.Bytes()); err != nil {
		_ = clientConn.Close()
		_ = upstreamConn.Close()
		return
	}

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = clientConn.Close()
			_ = upstreamConn.Close()
		})
	}
	defer closeBoth()

	if n := upstreamBR.Buffered(); n > 0 {
		if _, err := io.CopyN(clientConn, upstreamBR, int64(n)); err != nil {
			return
		}
	}
	if n := clientBRW.Reader.Buffered(); n > 0 {
		if _, err := io.CopyN(upstreamConn, clientBRW.Reader, int64(n)); err != nil {
			return
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(upstreamConn, clientConn)
		closeWrite(upstreamConn)
	}()
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(clientConn, upstreamConn)
		closeWrite(clientConn)
	}()

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()

	select {
	case <-doneCh:
	case <-s.shutdownSignal():
		closeBoth()
		<-doneCh
	}
}

func (p *sidecarProxy) pruneIfFullLocked(keepPort int) {
	if len(p.tokens) < maxSidecarTrackedPorts &&
		len(p.cookies) < maxSidecarTrackedPorts &&
		len(p.registered) < maxSidecarTrackedPorts {
		return
	}
	// Evict only the single least-recently-used port (preferring unregistered entries)
	// rather than wiping all active sidecar sessions.
	evictPort := -1
	var oldest time.Time
	for port := range p.tokens {
		if port == keepPort || p.registered[port] {
			continue
		}
		lu := p.lastUsed[port]
		if evictPort == -1 || lu.Before(oldest) {
			evictPort = port
			oldest = lu
		}
	}
	if evictPort == -1 {
		for port := range p.tokens {
			if port == keepPort {
				continue
			}
			lu := p.lastUsed[port]
			if evictPort == -1 || lu.Before(oldest) {
				evictPort = port
				oldest = lu
			}
		}
	}
	if evictPort != -1 {
		delete(p.tokens, evictPort)
		delete(p.secrets, evictPort)
		delete(p.cookies, evictPort)
		delete(p.registered, evictPort)
		delete(p.lastUsed, evictPort)
	}
}

func (p *sidecarProxy) registerPort(port int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.registered[port] {
		p.pruneIfFullLocked(port)
	}
	p.registered[port] = true
	p.lastUsed[port] = time.Now()
}

func (p *sidecarProxy) captureCookies(port int, setCookies []string) bool {
	if len(setCookies) == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	current := p.cookies[port]
	captured := false
	for _, raw := range setCookies {
		nv := extractCookieNameValue(raw)
		if nv != "" {
			current = mergeCookieHeader(current, nv)
			captured = true
		}
	}
	if current != "" {
		if p.cookies[port] == "" {
			p.pruneIfFullLocked(port)
		}
		p.cookies[port] = current
	}
	return captured
}

func extractCookieNameValue(setCookie string) string {
	semi := strings.IndexByte(setCookie, ';')
	pair := setCookie
	if semi >= 0 {
		pair = setCookie[:semi]
	}
	pair = strings.TrimSpace(pair)
	eq := strings.IndexByte(pair, '=')
	if eq <= 0 || strings.TrimSpace(pair[:eq]) == "" {
		return ""
	}
	return pair
}

func mergeCookieHeader(existing, nameValue string) string {
	clean := strings.TrimSpace(nameValue)
	eq := strings.IndexByte(clean, '=')
	if eq <= 0 {
		return existing
	}
	newName := strings.TrimSpace(clean[:eq])
	order := make([]string, 0, 8)
	vals := make(map[string]string, 8)
	if existing != "" {
		for _, part := range strings.Split(existing, ";") {
			t := strings.TrimSpace(part)
			peq := strings.IndexByte(t, '=')
			if peq > 0 {
				k := strings.TrimSpace(t[:peq])
				if k != "" {
					if _, exists := vals[k]; !exists {
						order = append(order, k)
					}
					vals[k] = t
				}
			}
		}
	}
	if _, exists := vals[newName]; !exists {
		order = append(order, newName)
	}
	vals[newName] = clean
	parts := make([]string, 0, len(order))
	for _, k := range order {
		parts = append(parts, vals[k])
	}
	return strings.Join(parts, "; ")
}

var hopByHopHeaders = map[string]bool{
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"proxy-connection":    true,
	"te":                  true,
	"trailer":             true,
	"transfer-encoding":   true,
	"upgrade":             true,
}

func copyHeader(dst, src http.Header) {
	connTokens := make(map[string]bool)
	for _, val := range src.Values("Connection") {
		for _, part := range strings.Split(val, ",") {
			if tok := strings.ToLower(strings.TrimSpace(part)); tok != "" {
				connTokens[tok] = true
			}
		}
	}
	for k, vals := range src {
		kl := strings.ToLower(strings.TrimSpace(k))
		if hopByHopHeaders[kl] || connTokens[kl] {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

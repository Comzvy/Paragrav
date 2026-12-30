package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	proxyConnectTimeout    = 15 * time.Second
	proxyHTTPTimeout       = 30 * time.Second
	proxyTunnelIdleTimeout = 5 * time.Minute
	maxActiveProxyTunnels  = 64
)

var (
	errForbiddenProxyTarget = errors.New("forbidden proxy target")
	errInvalidProxyTarget   = errors.New("invalid proxy target")
)

var proxyHopByHopHeaders = map[string]bool{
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

func isAbsoluteHTTPProxyRequest(r *http.Request) bool {
	if r == nil || strings.EqualFold(r.Method, http.MethodConnect) {
		return false
	}
	raw := strings.TrimSpace(r.RequestURI)
	if raw != "" {
		return len(raw) >= 7 && strings.EqualFold(raw[:7], "http://")
	}
	return r.URL != nil && strings.EqualFold(r.URL.Scheme, "http") && strings.TrimSpace(r.URL.Host) != ""
}

// IsBlockedProxyHostname returns true for loopback, unspecified, zone-scoped,
// and cloud metadata hostnames that the forward proxy must never reach.
func IsBlockedProxyHostname(host string) bool {
	norm := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(norm, "[") && strings.HasSuffix(norm, "]") && len(norm) >= 2 {
		norm = norm[1 : len(norm)-1]
	}
	norm = strings.TrimRight(norm, ".")
	if norm == "" {
		return true
	}
	// RFC 6874 IPv6 zone identifiers only exist for non-global (link-local) scopes.
	if strings.ContainsRune(norm, '%') {
		return true
	}
	if norm == "localhost" || strings.HasSuffix(norm, ".localhost") {
		return true
	}
	if norm == "metadata.google.internal" ||
		strings.HasSuffix(norm, ".metadata.google.internal") ||
		norm == "metadata.goog" ||
		norm == "metadata" ||
		norm == "instance-data" {
		return true
	}
	switch norm {
	case "0.0.0.0", "::", "::1", "0:0:0:0:0:0:0:0", "0:0:0:0:0:0:0:1":
		return true
	}
	return false
}

// IsBlockedProxyIP returns true if ip belongs to loopback, RFC1918 private,
// CGNAT (100.64.0.0/10), link-local/IMDS (169.254.0.0/16, fe80::/10),
// multicast, unspecified, ULA, or any embedded IPv4-in-IPv6 mapping of them.
func IsBlockedProxyIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() ||
		ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsPrivate() {
		return true
	}

	// net.IP.To4 handles both 4-byte IPv4 and ::ffff:0:0/96 IPv4-mapped IPv6.
	if v4 := ip.To4(); v4 != nil {
		return isBlockedIPv4(v4[0], v4[1], v4[2], v4[3])
	}

	ip16 := ip.To16()
	if ip16 == nil || len(ip16) != net.IPv6len {
		return true
	}

	// fc00::/7 Unique Local Addresses (also covers AWS IPv6 IMDS fd00:ec2::254).
	if (ip16[0] & 0xfe) == 0xfc {
		return true
	}
	// fe80::/10 link-local and fec0::/10 deprecated site-local.
	if ip16[0] == 0xfe && ((ip16[1]&0xc0) == 0x80 || (ip16[1]&0xc0) == 0xc0) {
		return true
	}
	// ff00::/8 multicast.
	if ip16[0] == 0xff {
		return true
	}

	// Embedded IPv4 in IPv6 prefixes:
	// - ::ffff:0:0/96 (IPv4-mapped)
	// - ::ffff:0:0:0/96 (IPv4-translated)
	// - ::a.b.c.d (IPv4-compatible)
	// - 64:ff9b::/96 and 64:ff9b:1::/48 (NAT64)
	// - 2002::/16 (6to4)
	allZeroFirst8 := isAllZero(ip16[0:8])
	if allZeroFirst8 {
		// ::ffff:0:0:0/96 IPv4-translated
		if ip16[8] == 0xff && ip16[9] == 0xff && ip16[10] == 0 && ip16[11] == 0 {
			return isBlockedIPv4(ip16[12], ip16[13], ip16[14], ip16[15])
		}
		if ip16[8] == 0 && ip16[9] == 0 {
			// ::ffff:0:0/96 IPv4-mapped
			if ip16[10] == 0xff && ip16[11] == 0xff {
				return isBlockedIPv4(ip16[12], ip16[13], ip16[14], ip16[15])
			}
			// ::a.b.c.d IPv4-compatible (:: and ::1 already blocked above)
			if ip16[10] == 0 && ip16[11] == 0 {
				return isBlockedIPv4(ip16[12], ip16[13], ip16[14], ip16[15])
			}
		}
	}

	// NAT64 well-known 64:ff9b::/96 and local-use 64:ff9b:1::/48
	if ip16[0] == 0x00 && ip16[1] == 0x64 && ip16[2] == 0xff && ip16[3] == 0x9b &&
		ip16[4] == 0x00 && (ip16[5] == 0x00 || ip16[5] == 0x01) && isAllZero(ip16[6:12]) {
		return isBlockedIPv4(ip16[12], ip16[13], ip16[14], ip16[15])
	}

	// 6to4 2002::/16 embeds IPv4 in bytes [2..5]
	if ip16[0] == 0x20 && ip16[1] == 0x02 {
		return isBlockedIPv4(ip16[2], ip16[3], ip16[4], ip16[5])
	}

	return false
}

func isAllZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func isBlockedIPv4(a, b, c, d byte) bool {
	_ = c
	_ = d
	if a == 0 {
		return true // 0.0.0.0/8 unspecified
	}
	if a == 10 {
		return true // 10.0.0.0/8 RFC1918
	}
	if a == 100 && b >= 64 && b <= 127 {
		return true // 100.64.0.0/10 CGNAT (also covers 100.100.100.200 IMDS)
	}
	if a == 127 {
		return true // 127.0.0.0/8 loopback
	}
	if a == 169 && b == 254 {
		return true // 169.254.0.0/16 link-local / IMDS
	}
	if a == 172 && b >= 16 && b <= 31 {
		return true // 172.16.0.0/12 RFC1918
	}
	if a == 192 && b == 168 {
		return true // 192.168.0.0/16 RFC1918
	}
	if a >= 224 {
		return true // 224.0.0.0/4 multicast & 240.0.0.0/4 reserved/broadcast
	}
	return false
}

func isProxySelfLoop(host string, port, selfGatewayPort int) bool {
	if selfGatewayPort <= 0 || port != selfGatewayPort {
		return false
	}
	norm := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(norm, "[") && strings.HasSuffix(norm, "]") && len(norm) >= 2 {
		norm = norm[1 : len(norm)-1]
	}
	switch norm {
	case "127.0.0.1", "localhost", "::1", "0:0:0:0:0:0:0:1", "::ffff:127.0.0.1", "0.0.0.0", "::":
		return true
	}
	if ip := net.ParseIP(norm); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return true
	}
	return false
}

func hasControlOrSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func parseConnectAuthority(rawTarget string) (string, int, error) {
	if rawTarget == "" || hasControlOrSpace(rawTarget) {
		return "", 0, errInvalidProxyTarget
	}
	host, portStr, err := net.SplitHostPort(rawTarget)
	if err != nil {
		return "", 0, errInvalidProxyTarget
	}
	if host == "" || strings.ContainsAny(host, "/\\?#@[]") {
		return "", 0, errInvalidProxyTarget
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, errInvalidProxyTarget
	}
	return host, port, nil
}

func parseAbsoluteHTTPProxyURL(r *http.Request) (*url.URL, string, int, error) {
	raw := strings.TrimSpace(r.RequestURI)
	if raw == "" || !strings.HasPrefix(strings.ToLower(raw), "http://") {
		if r.URL != nil {
			raw = r.URL.String()
		}
	}
	if raw == "" || hasControlOrSpace(raw) {
		return nil, "", 0, errInvalidProxyTarget
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "http") {
		return nil, "", 0, errInvalidProxyTarget
	}
	if u.User != nil {
		return nil, "", 0, errInvalidProxyTarget
	}
	host := u.Hostname()
	if host == "" || strings.ContainsAny(host, "/\\?#@[]") {
		return nil, "", 0, errInvalidProxyTarget
	}
	port := 80
	if ps := u.Port(); ps != "" {
		p, pErr := strconv.Atoi(ps)
		if pErr != nil || p < 1 || p > 65535 {
			return nil, "", 0, errInvalidProxyTarget
		}
		port = p
	}
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u, host, port, nil
}

// resolveAndValidateProxyIPs resolves host to all IPv4 & IPv6 addresses and
// rejects the entire target if ANY resolved address is blocked (SSRF-safe).
func (s *Server) resolveAndValidateProxyIPs(ctx context.Context, host string, port int) ([]net.IP, error) {
	if isProxySelfLoop(host, port, s.Port()) {
		return nil, errForbiddenProxyTarget
	}
	if !s.proxyAllowPrivateForTest && IsBlockedProxyHostname(host) {
		return nil, errForbiddenProxyTarget
	}

	if ip := net.ParseIP(host); ip != nil {
		if !s.proxyAllowPrivateForTest && IsBlockedProxyIP(ip) {
			return nil, errForbiddenProxyTarget
		}
		return []net.IP{ip}, nil
	}

	var addrs []net.IPAddr
	var err error
	if s.proxyResolverForTest != nil {
		addrs, err = s.proxyResolverForTest(ctx, host)
	} else {
		addrs, err = net.DefaultResolver.LookupIPAddr(ctx, host)
	}
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("no IP addresses resolved for %q", host)
	}

	// Validate ALL resolved IPv4 & IPv6 addresses before dialing ANY candidate.
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if a.IP == nil {
			return nil, errForbiddenProxyTarget
		}
		if !s.proxyAllowPrivateForTest {
			if a.Zone != "" || IsBlockedProxyIP(a.IP) {
				return nil, errForbiddenProxyTarget
			}
		}
		ips = append(ips, a.IP)
	}
	return orderDualStackIPs(ips), nil
}

func orderDualStackIPs(ips []net.IP) []net.IP {
	if len(ips) <= 1 {
		return ips
	}
	seen := make(map[string]bool, len(ips))
	var primary, secondary []net.IP
	firstIsV4 := ips[0].To4() != nil
	for _, ip := range ips {
		key := ip.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if (ip.To4() != nil) == firstIsV4 {
			primary = append(primary, ip)
		} else {
			secondary = append(secondary, ip)
		}
	}
	out := make([]net.IP, 0, len(primary)+len(secondary))
	for i := 0; i < len(primary) || i < len(secondary); i++ {
		if i < len(primary) {
			out = append(out, primary[i])
		}
		if i < len(secondary) {
			out = append(out, secondary[i])
		}
	}
	return out
}

func (s *Server) dialValidatedProxyIPs(ctx context.Context, ips []net.IP, port int) (net.Conn, error) {
	if len(ips) == 0 {
		return nil, errors.New("no resolved IP candidates")
	}
	deadline := time.Now().Add(proxyConnectTimeout)
	portStr := strconv.Itoa(port)
	var lastErr error

	for i, ip := range ips {
		// Defense-in-depth re-check immediately prior to dialing.
		if !s.proxyAllowPrivateForTest && IsBlockedProxyIP(ip) {
			return nil, errForbiddenProxyTarget
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		remCount := len(ips) - i
		attemptTimeout := remaining
		if remCount > 1 {
			share := remaining / time.Duration(remCount)
			if share > 5*time.Second {
				share = 5 * time.Second
			}
			if share < 250*time.Millisecond {
				share = 250 * time.Millisecond
			}
			attemptTimeout = share
		}
		d := &net.Dialer{
			Timeout:   attemptTimeout,
			KeepAlive: 30 * time.Second,
		}
		target := net.JoinHostPort(ip.String(), portStr)
		conn, err := d.DialContext(ctx, "tcp", target)
		if err == nil {
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetNoDelay(true)
				_ = tc.SetKeepAlive(true)
			}
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("all upstream proxy addresses failed")
	}
	return nil, lastErr
}

func (s *Server) registerTunnelPair(c1, c2 net.Conn) bool {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	if s.activeTunnels == nil {
		s.activeTunnels = make(map[net.Conn]struct{})
	}
	if len(s.activeTunnels)/2 >= maxActiveProxyTunnels {
		return false
	}
	s.activeTunnels[c1] = struct{}{}
	s.activeTunnels[c2] = struct{}{}
	return true
}

func (s *Server) unregisterTunnelPair(c1, c2 net.Conn) {
	s.tunnelMu.Lock()
	delete(s.activeTunnels, c1)
	delete(s.activeTunnels, c2)
	s.tunnelMu.Unlock()
}

func (s *Server) closeActiveTunnels() {
	s.tunnelMu.Lock()
	conns := make([]net.Conn, 0, len(s.activeTunnels))
	for c := range s.activeTunnels {
		conns = append(conns, c)
	}
	s.activeTunnels = nil
	s.tunnelMu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func copyWithIdleDeadline(dst net.Conn, src io.Reader, srcConn net.Conn, idle time.Duration) {
	buf := make([]byte, 32*1024)
	for {
		if idle > 0 {
			dl := time.Now().Add(idle)
			if srcConn != nil {
				_ = srcConn.SetReadDeadline(dl)
			}
			_ = dst.SetWriteDeadline(dl)
		}
		n, rErr := src.Read(buf)
		if n > 0 {
			if idle > 0 {
				_ = dst.SetWriteDeadline(time.Now().Add(idle))
			}
			if _, wErr := dst.Write(buf[:n]); wErr != nil {
				return
			}
		}
		if rErr != nil {
			return
		}
	}
}

func (s *Server) handleConnectProxy(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.RequestURI)
	if target == "" {
		target = strings.TrimSpace(r.Host)
	}
	host, port, err := parseConnectAuthority(target)
	if err != nil {
		writeProxyTextError(w, http.StatusBadRequest, "Bad Request")
		return
	}

	s.tunnelMu.Lock()
	activePairs := len(s.activeTunnels) / 2
	s.tunnelMu.Unlock()
	if activePairs >= maxActiveProxyTunnels {
		writeProxyTextError(w, http.StatusServiceUnavailable, "Too Many Tunnels")
		return
	}

	ips, err := s.resolveAndValidateProxyIPs(r.Context(), host, port)
	if err != nil {
		if errors.Is(err, errForbiddenProxyTarget) {
			writeProxyTextError(w, http.StatusForbidden, "Forbidden")
			return
		}
		writeProxyTextError(w, http.StatusBadGateway, "Bad Gateway")
		return
	}

	upstreamConn, err := s.dialValidatedProxyIPs(r.Context(), ips, port)
	if err != nil {
		if errors.Is(err, errForbiddenProxyTarget) {
			writeProxyTextError(w, http.StatusForbidden, "Forbidden")
			return
		}
		writeProxyTextError(w, http.StatusBadGateway, "Bad Gateway")
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstreamConn.Close()
		writeProxyTextError(w, http.StatusBadGateway, "Hijacking unsupported")
		return
	}
	clientConn, bufRW, err := hj.Hijack()
	if err != nil {
		_ = upstreamConn.Close()
		return
	}
	if !s.registerTunnelPair(clientConn, upstreamConn) {
		_, _ = clientConn.Write([]byte("HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
		_ = upstreamConn.Close()
		_ = clientConn.Close()
		return
	}
	defer func() {
		s.unregisterTunnelPair(clientConn, upstreamConn)
		_ = upstreamConn.Close()
		_ = clientConn.Close()
	}()
	if tc, ok := clientConn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetKeepAlive(true)
	}
	_ = clientConn.SetDeadline(time.Now().Add(proxyTunnelIdleTimeout))
	_ = upstreamConn.SetDeadline(time.Now().Add(proxyTunnelIdleTimeout))

	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}

	var clientReader io.Reader = clientConn
	if bufRW != nil && bufRW.Reader.Buffered() > 0 {
		clientReader = bufRW.Reader
	}

	var wg sync.WaitGroup
	wg.Add(2)

	// client -> upstream
	go func() {
		defer func() {
			if rec := recover(); rec != nil && s.logs != nil {
				s.logs.Append("proxy", "ERROR", fmt.Sprintf("recovered panic in CONNECT client->upstream: %v", rec))
			}
			wg.Done()
		}()
		copyWithIdleDeadline(upstreamConn, clientReader, clientConn, proxyTunnelIdleTimeout)
		closeWrite(upstreamConn)
	}()

	// upstream -> client
	go func() {
		defer func() {
			if rec := recover(); rec != nil && s.logs != nil {
				s.logs.Append("proxy", "ERROR", fmt.Sprintf("recovered panic in CONNECT upstream->client: %v", rec))
			}
			wg.Done()
		}()
		copyWithIdleDeadline(clientConn, upstreamConn, upstreamConn, proxyTunnelIdleTimeout)
		closeWrite(clientConn)
	}()

	wg.Wait()
}

func closeWrite(c net.Conn) {
	type halfCloser interface {
		CloseWrite() error
	}
	if hc, ok := c.(halfCloser); ok {
		_ = hc.CloseWrite()
	}
}

func (s *Server) handleHTTPForwardProxy(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := s.readRequestBodyLimited(w, r)
	if !ok {
		return
	}

	parsedURL, host, port, err := parseAbsoluteHTTPProxyURL(r)
	if err != nil {
		writeProxyTextError(w, http.StatusBadRequest, "Bad Request")
		return
	}

	ips, err := s.resolveAndValidateProxyIPs(r.Context(), host, port)
	if err != nil {
		if errors.Is(err, errForbiddenProxyTarget) {
			writeProxyTextError(w, http.StatusForbidden, "Forbidden")
			return
		}
		writeProxyTextError(w, http.StatusBadGateway, "Bad Gateway")
		return
	}

	// Build a one-shot transport that dials ONLY our already-validated IPs.
	tr := &http.Transport{
		DisableKeepAlives:     true,
		DisableCompression:    true,
		ResponseHeaderTimeout: proxyHTTPTimeout,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return s.dialValidatedProxyIPs(ctx, ips, port)
		},
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   proxyHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Forward proxy returns 3xx responses directly to client without following.
			return http.ErrUseLastResponse
		},
	}

	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, parsedURL.String(), bodyReader)
	if err != nil {
		writeProxyTextError(w, http.StatusBadRequest, "Bad Request")
		return
	}
	if len(bodyBytes) > 0 {
		outReq.ContentLength = int64(len(bodyBytes))
	}

	s.mu.RLock()
	expectedToken := s.publishedToken
	s.mu.RUnlock()

	connTokens := parseConnectionHeaderTokens(r.Header)
	for k, vals := range r.Header {
		kl := strings.ToLower(strings.TrimSpace(k))
		if proxyHopByHopHeaders[kl] || connTokens[kl] || kl == "host" || kl == "content-length" || kl == "x-agy-gateway-token" {
			continue
		}
		if kl == "authorization" && expectedToken != "" {
			if len(vals) > 0 {
				rawAuth := strings.TrimSpace(vals[0])
				candTok := rawAuth
				if len(rawAuth) > 7 && strings.EqualFold(rawAuth[:7], "Bearer ") {
					candTok = strings.TrimSpace(rawAuth[7:])
				}
				if config.ConstantTimeEqual(expectedToken, candTok) {
					continue
				}
			}
		}
		if kl == "x-goog-api-key" && expectedToken != "" {
			if len(vals) > 0 && config.ConstantTimeEqual(expectedToken, strings.TrimSpace(vals[0])) {
				continue
			}
		}
		copied := make([]string, len(vals))
		copy(copied, vals)
		outReq.Header[k] = copied
	}
	if r.Host != "" {
		outReq.Host = r.Host
	} else {
		outReq.Host = parsedURL.Host
	}

	resp, err := client.Do(outReq)
	if err != nil {
		if errors.Is(err, errForbiddenProxyTarget) {
			writeProxyTextError(w, http.StatusForbidden, "Forbidden")
			return
		}
		writeProxyTextError(w, http.StatusBadGateway, "Bad Gateway")
		return
	}
	defer resp.Body.Close()

	respConnTokens := parseConnectionHeaderTokens(resp.Header)
	dst := w.Header()
	for k, vals := range resp.Header {
		kl := strings.ToLower(strings.TrimSpace(k))
		if proxyHopByHopHeaders[kl] || respConnTokens[kl] {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func parseConnectionHeaderTokens(h http.Header) map[string]bool {
	tokens := make(map[string]bool)
	for _, val := range h.Values("Connection") {
		for _, part := range strings.Split(val, ",") {
			if tok := strings.ToLower(strings.TrimSpace(part)); tok != "" {
				tokens[tok] = true
			}
		}
	}
	return tokens
}

func writeProxyTextError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Connection", "close")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg))
}

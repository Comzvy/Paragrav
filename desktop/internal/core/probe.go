package core

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

const (
	defaultReadyTimeout = 30 * time.Second
	tcpPrecheckTimeout  = 80 * time.Millisecond
	httpProbeTimeout    = 750 * time.Millisecond
	fastProbeInterval   = 25 * time.Millisecond
	slowProbeInterval   = 75 * time.Millisecond
	fastProbePhase      = 2 * time.Second
)

// probeResult describes the active upstream endpoint discovered during readiness probing.
type probeResult struct {
	Ready   bool
	BaseURL string
	IsHTTPS bool
}

// NewLoopbackHTTPClient creates an HTTP client safe for probing loopback
// language_server endpoints. InsecureSkipVerify is strictly scoped to
// 127.0.0.1 because language_server generates an ephemeral self-signed cert.
func NewLoopbackHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = httpProbeTimeout
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy: nil, // Never loop readiness probes through HTTP_PROXY.
			DialContext: (&net.Dialer{
				Timeout:   timeout,
				KeepAlive: 15 * time.Second,
			}).DialContext,
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // Loopback-only (127.0.0.1) ephemeral self-signed cert.
				MinVersion:         tls.VersionTLS12,
			},
		},
	}
}

func isLoopbackTCPListening(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), tcpPrecheckTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func probeLoopbackEndpoint(ctx context.Context, client *http.Client, scheme string, port int) bool {
	if port <= 0 || !isLoopbackTCPListening(port) {
		return false
	}
	probeURL := fmt.Sprintf("%s://127.0.0.1:%d/", scheme, port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	return resp.StatusCode >= 100 && resp.StatusCode <= 599
}

// probeReadyOnce checks loopback HTTP first (if httpPort > 0), then loopback HTTPS
// (if httpsPort > 0). Prefers plain loopback HTTP when available to eliminate TLS
// overhead between Workbench and language_server.
func probeReadyOnce(ctx context.Context, client *http.Client, httpPort, httpsPort int) probeResult {
	if httpPort > 0 && probeLoopbackEndpoint(ctx, client, "http", httpPort) {
		return probeResult{
			Ready:   true,
			BaseURL: fmt.Sprintf("http://127.0.0.1:%d", httpPort),
			IsHTTPS: false,
		}
	}
	if httpsPort > 0 && probeLoopbackEndpoint(ctx, client, "https", httpsPort) {
		return probeResult{
			Ready:   true,
			BaseURL: fmt.Sprintf("https://127.0.0.1:%d", httpsPort),
			IsHTTPS: true,
		}
	}
	return probeResult{}
}

func probeRetryDelay(elapsed time.Duration) time.Duration {
	if elapsed < fastProbePhase {
		return fastProbeInterval
	}
	return slowProbeInterval
}

package workbench

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"paragrav-desktop/internal/config"
)

type fakeRemoteTunnel struct {
	detectCalls int
	startCalls  int
	stopCalls   int
}

func (f *fakeRemoteTunnel) StatusJSON(_ context.Context) string {
	return `{"ok":true,"state":"idle","installed":false,"tailscaleServeUrl":"https://pc.ts.net"}`
}

func (f *fakeRemoteTunnel) DetectJSON(_ context.Context) string {
	f.detectCalls++
	return `{"ok":true,"state":"idle","installed":true,"tailscaleServeUrl":"https://pc.ts.net"}`
}

func (f *fakeRemoteTunnel) StartJSON(_ context.Context) string {
	f.startCalls++
	return `{"ok":true,"state":"starting","running":true,"installed":true}`
}

func (f *fakeRemoteTunnel) StopJSON() string {
	f.stopCalls++
	return `{"ok":true,"state":"idle","running":false,"installed":true}`
}

func (f *fakeRemoteTunnel) Stop() {
	f.stopCalls++
}

func TestHandleRemoteTunnelAuthAndRoutes(t *testing.T) {
	ft := &fakeRemoteTunnel{}
	tok := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv, err := New(Options{
		Port:         0,
		Tokens:       &config.SessionTokens{BridgeToken: tok},
		RemoteTunnel: ft,
	})
	if err != nil {
		t.Fatalf("New workbench server: %v", err)
	}
	h := srv.Handler()

	// Missing token -> 401
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_remote_tunnel/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Bad Origin -> 403
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_remote_tunnel/status", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("X-Paragrav-Bridge-Token", tok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad origin, got %d", rec.Code)
	}

	// Valid status GET
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_remote_tunnel/status", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", tok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "https://pc.ts.net") {
		t.Fatalf("unexpected status response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Wrong method on start -> 405
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_remote_tunnel/start", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", tok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /start, got %d", rec.Code)
	}

	// Valid POST detect/start/stop
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/__paragrav_remote_tunnel/detect", `"installed":true`},
		{"/__paragrav_remote_tunnel/start", `"state":"starting"`},
		{"/__paragrav_remote_tunnel/stop", `"state":"idle"`},
	} {
		req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259"+tc.path, nil)
		req.Header.Set("X-Paragrav-Bridge-Token", tok)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s failed: code=%d body=%s", tc.path, rec.Code, rec.Body.String())
		}
	}
	if ft.detectCalls != 1 || ft.startCalls != 1 || ft.stopCalls != 1 {
		t.Fatalf("unexpected call counts: detect=%d start=%d stop=%d", ft.detectCalls, ft.startCalls, ft.stopCalls)
	}
}

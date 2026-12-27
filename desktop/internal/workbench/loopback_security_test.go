package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"paragrav-desktop/internal/config"
)

func TestWorkbenchHostAndSessionProtectBridgeToken(t *testing.T) {
	const bridgeTok = "host-session-bridge-token-0123456789abcdef"
	srv, err := New(Options{
		Port:   0,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{BridgeToken: bridgeTok, CSRFToken: "csrf-host"},
		Bridge: &fakeBridge{token: bridgeTok},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(ctx)

	bare, err := http.Get(srv.BaseURL() + "/")
	if err != nil {
		t.Fatal(err)
	}
	bareBody, _ := io.ReadAll(bare.Body)
	bare.Body.Close()
	if bare.StatusCode != http.StatusForbidden {
		t.Fatalf("GET / without session = %d, want 403", bare.StatusCode)
	}
	if strings.Contains(string(bareBody), bridgeTok) {
		t.Fatal("bridge token leaked to unauthenticated GET /")
	}

	rebindReq, _ := http.NewRequest(http.MethodGet, srv.NativeStartURL(), nil)
	rebindReq.Host = fmt.Sprintf("attacker.example:%d", srv.Port())
	rebindResp, err := http.DefaultClient.Do(rebindReq)
	if err != nil {
		t.Fatal(err)
	}
	rebindBody, _ := io.ReadAll(rebindResp.Body)
	rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("rebinding Host GET / = %d, want 403", rebindResp.StatusCode)
	}
	if strings.Contains(string(rebindBody), bridgeTok) {
		t.Fatal("bridge token leaked to DNS-rebinding Host")
	}

	okResp, err := http.Get(srv.NativeStartURL())
	if err != nil {
		t.Fatal(err)
	}
	okBody, _ := io.ReadAll(okResp.Body)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || !strings.Contains(string(okBody), bridgeTok) {
		t.Fatalf("authenticated GET / = %d body missing token", okResp.StatusCode)
	}
	if okResp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options = %q, want SAMEORIGIN", okResp.Header.Get("X-Frame-Options"))
	}
	if !strings.Contains(okResp.Header.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Fatalf("missing frame-ancestors CSP: %q", okResp.Header.Get("Content-Security-Policy"))
	}
	foundUICookie := false
	for _, c := range okResp.Cookies() {
		if c.Name == uiSessionCookieName && c.HttpOnly && c.Value == srv.UISessionCookieValue() {
			foundUICookie = true
		}
	}
	if !foundUICookie {
		t.Fatal("expected HttpOnly paragrav_ui cookie after native boot load")
	}

	cookieReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/", nil)
	cookieReq.AddCookie(&http.Cookie{Name: uiSessionCookieName, Value: srv.UISessionCookieValue()})
	cookieResp, err := http.DefaultClient.Do(cookieReq)
	if err != nil {
		t.Fatal(err)
	}
	cookieBody, _ := io.ReadAll(cookieResp.Body)
	cookieResp.Body.Close()
	if cookieResp.StatusCode != http.StatusOK || !strings.Contains(string(cookieBody), bridgeTok) {
		t.Fatalf("cookie-authenticated GET / = %d", cookieResp.StatusCode)
	}
}

func TestSidecarProxyRequiresRegisteredPortAndSecret(t *testing.T) {
	const sidecarTok = "sidecar-secret-token"
	var sawOrigin string
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawOrigin = r.Header.Get("Origin")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body>preview-ok</body></html>"))
		case "/icon.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>window.pwned=1</script></svg>`))
		case "/blob":
			_, _ = w.Write([]byte("<html><script>window.pwned=1</script></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer sidecar.Close()
	scURL, _ := url.Parse(sidecar.URL)
	scPort, _ := strconv.Atoi(scURL.Port())

	srv, err := New(Options{
		Port:   0,
		WebDir: createTestWebDir(t),
		Tokens: &config.SessionTokens{BridgeToken: "btok-sc", CSRFToken: "csrf-sc"},
		Bridge: &fakeBridge{token: "btok-sc"},
		Events: newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(ctx)

	unreg, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/?token=anything", srv.BaseURL(), scPort))
	if err != nil {
		t.Fatal(err)
	}
	unreg.Body.Close()
	if unreg.StatusCode != http.StatusForbidden {
		t.Fatalf("unregistered port with arbitrary token = %d, want 403", unreg.StatusCode)
	}
	if sawOrigin != "" {
		t.Fatalf("unregistered port must not be proxied, saw Origin %q", sawOrigin)
	}

	nullReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/__paragrav_sidecar/%d/", srv.BaseURL(), scPort), nil)
	nullReq.Header.Set("Origin", "null")
	nullResp, err := http.DefaultClient.Do(nullReq)
	if err != nil {
		t.Fatal(err)
	}
	nullResp.Body.Close()
	if nullResp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin null without secret = %d, want 403", nullResp.StatusCode)
	}

	secret, err := srv.registerSidecar(scPort, sidecarTok)
	if err != nil {
		t.Fatal(err)
	}

	noSecret, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/", srv.BaseURL(), scPort))
	if err != nil {
		t.Fatal(err)
	}
	noSecret.Body.Close()
	if noSecret.StatusCode != http.StatusForbidden {
		t.Fatalf("registered port without secret = %d, want 403", noSecret.StatusCode)
	}

	okReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/__paragrav_sidecar/%d/?ag_wb=%s", srv.BaseURL(), scPort, secret), nil)
	okReq.Header.Set("Origin", "null")
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatal(err)
	}
	okBody, _ := io.ReadAll(okResp.Body)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || !strings.Contains(string(okBody), "preview-ok") {
		t.Fatalf("registered sidecar preview = %d body=%s", okResp.StatusCode, string(okBody))
	}
	if !strings.Contains(okResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("HTML sidecar missing sandbox: %q", okResp.Header.Get("Content-Security-Policy"))
	}

	svgResp, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/icon.svg?ag_wb=%s", srv.BaseURL(), scPort, secret))
	if err != nil {
		t.Fatal(err)
	}
	svgResp.Body.Close()
	if svgResp.StatusCode != http.StatusOK {
		t.Fatalf("svg status = %d", svgResp.StatusCode)
	}
	if !strings.Contains(svgResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("SVG sidecar missing sandbox: %q", svgResp.Header.Get("Content-Security-Policy"))
	}
	if svgResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("SVG missing nosniff")
	}

	blobResp, err := http.Get(fmt.Sprintf("%s/__paragrav_sidecar/%d/blob?ag_wb=%s", srv.BaseURL(), scPort, secret))
	if err != nil {
		t.Fatal(err)
	}
	blobResp.Body.Close()
	if blobResp.Header.Get("Content-Type") == "" {
		t.Fatal("untyped sidecar response must get an explicit Content-Type")
	}
	if !strings.Contains(blobResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("untyped sidecar missing sandbox: %q", blobResp.Header.Get("Content-Security-Policy"))
	}

	regBody := strings.NewReader(fmt.Sprintf(`{"port":%d,"token":"%s"}`, scPort, sidecarTok))
	regReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/__paragrav_sidecar/register", regBody)
	regReq.Header.Set("Content-Type", "application/json")
	regReq.Header.Set("Origin", srv.BaseURL())
	regReq.Header.Set("X-Paragrav-Bridge-Token", "btok-sc")
	regReq.AddCookie(&http.Cookie{Name: uiSessionCookieName, Value: srv.UISessionCookieValue()})
	regResp, err := http.DefaultClient.Do(regReq)
	if err != nil {
		t.Fatal(err)
	}
	defer regResp.Body.Close()
	if regResp.StatusCode != http.StatusOK {
		t.Fatalf("register endpoint = %d", regResp.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(regResp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["secret"] != secret {
		t.Fatalf("re-register secret = %v, want stable %s", payload["secret"], secret)
	}
}

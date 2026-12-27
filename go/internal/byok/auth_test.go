package byok

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type byokAuthTransport struct {
	token string
	base  http.RoundTripper
}

func (t byokAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	AttachByokAuth(cloned, t.token)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(cloned)
}

func authedClient(token string) *http.Client {
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: byokAuthTransport{token: token},
	}
}

func TestSidecarRejectsMissingTokenAndServesAuthenticatedFlow(t *testing.T) {
	var gotAuth string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.Header.Get(HeaderByokToken) != "" {
			t.Errorf("sidecar auth header leaked to fake provider")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-fake","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"fake-ok"}}]}`))
	}))
	defer provider.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "prof_fake",
		"profiles": []any{
			map[string]any{
				"id":           "prof_fake",
				"name":         "Fake",
				"providerId":   "openai",
				"apiKey":       "sk-fake-provider-key",
				"baseUrl":      provider.URL + "/v1",
				"wireProtocol": "openai",
				"enabled":      true,
				"models":       []any{map[string]any{"modelId": "gpt-4.1", "enabled": true}},
			},
		},
	}
	if _, err := SaveStoredState(cfgPath, cfg, map[string]int{"agy-byok::prof_fake::gpt-4.1": 1500}); err != nil {
		t.Fatalf("SaveStoredState: %v", err)
	}

	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatalf("GenerateAuthToken: %v", err)
	}
	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:           "127.0.0.1",
		Port:           0,
		ServiceName:    ServiceDesktop,
		ConfigPath:     cfgPath,
		CloudCodeHosts: []string{"https://daily-cloudcode-pa.googleapis.com"},
		AuthToken:      token,
		Logger:         &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proxy.Stop(250 * time.Millisecond)

	plain := &http.Client{Timeout: 3 * time.Second}
	unauthHealth, err := plain.Get(info.ListenURL + "/health")
	if err != nil {
		t.Fatalf("unauth health: %v", err)
	}
	unauthBody, _ := io.ReadAll(unauthHealth.Body)
	_ = unauthHealth.Body.Close()
	if unauthHealth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /health status=%d body=%s", unauthHealth.StatusCode, unauthBody)
	}
	if strings.Contains(string(unauthBody), cfgPath) || strings.Contains(string(unauthBody), "prof_fake") {
		t.Fatalf("unauthenticated /health leaked internals: %s", unauthBody)
	}

	unauthInfer, err := plain.Post(info.ListenURL+"/cloudcode/v1internal:generateContent", "application/json", strings.NewReader(`{"model":"agy-byok::prof_fake::gpt-4.1","request":{"contents":[]}}`))
	if err != nil {
		t.Fatalf("unauth infer: %v", err)
	}
	_ = unauthInfer.Body.Close()
	if unauthInfer.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated inference status=%d", unauthInfer.StatusCode)
	}

	client := authedClient(token)
	hResp, err := client.Get(info.HealthURL)
	if err != nil {
		t.Fatalf("auth health: %v", err)
	}
	hBody, _ := io.ReadAll(hResp.Body)
	_ = hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated /health status=%d body=%s", hResp.StatusCode, hBody)
	}
	pathHealth, err := plain.Get(info.HealthURL)
	if err != nil {
		t.Fatalf("path-token health: %v", err)
	}
	_ = pathHealth.Body.Close()
	if pathHealth.StatusCode != http.StatusOK {
		t.Fatalf("path-token /health status=%d", pathHealth.StatusCode)
	}
	var hr HealthResponse
	if err := json.Unmarshal(hBody, &hr); err != nil || !hr.OK {
		t.Fatalf("authenticated /health JSON: %v %+v", err, hr)
	}

	pathURL := info.ListenURL + "/cloudcode/" + DeriveByokPathToken(token) + "/v1internal:generateContent"
	pathReq, _ := http.NewRequest(http.MethodPost, pathURL, strings.NewReader(`{"model":"agy-byok::prof_fake::gpt-4.1","request":{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}}`))
	pathReq.Header.Set("Content-Type", "application/json")
	pathResp, err := plain.Do(pathReq)
	if err != nil {
		t.Fatalf("path-token infer: %v", err)
	}
	pathBody, _ := io.ReadAll(pathResp.Body)
	_ = pathResp.Body.Close()
	if pathResp.StatusCode != http.StatusOK {
		t.Fatalf("path-token inference status=%d body=%s", pathResp.StatusCode, pathBody)
	}
	if !strings.Contains(gotAuth, "sk-fake-provider-key") {
		t.Fatalf("fake provider did not receive stored key, got Authorization=%q", gotAuth)
	}

	originReq, _ := http.NewRequest(http.MethodGet, info.HealthURL, nil)
	AttachByokAuth(originReq, token)
	originReq.Header.Set("Origin", "https://evil.example")
	originResp, err := plain.Do(originReq)
	if err != nil {
		t.Fatalf("origin request: %v", err)
	}
	_ = originResp.Body.Close()
	if originResp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin check should still run before auth success, got %d", originResp.StatusCode)
	}
}

func TestLaunchDoesNotReuseUnauthenticatedListener(t *testing.T) {
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"service":"agy-desktop-byok-proxy","configPath":"/tmp/fake"}`))
	}))
	defer impostor.Close()

	if _, ok := CheckProxyHealth(impostor.URL+"/health", ServiceDesktop, ""); ok {
		t.Fatal("health check without token must fail")
	}
	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatalf("GenerateAuthToken: %v", err)
	}
	if _, ok := CheckProxyHealth(impostor.URL+"/health", ServiceDesktop, token); ok {
		t.Fatal("impostor listener must not be treated as a healthy proxy")
	}

	realToken, err := GenerateAuthToken()
	if err != nil {
		t.Fatalf("GenerateAuthToken: %v", err)
	}
	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:        "127.0.0.1",
		Port:        0,
		ServiceName: ServiceDesktop,
		AuthToken:   realToken,
		Logger:      &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	info, err := proxy.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proxy.Stop(250 * time.Millisecond)
	if _, ok := CheckProxyHealth(info.HealthURL, ServiceDesktop, realToken); !ok {
		t.Fatal("authenticated health check should accept the real proxy")
	}
}

func TestAuthTokenFileModeAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "proxy.token")
	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatalf("GenerateAuthToken: %v", err)
	}
	if err := WriteAuthTokenFile(path, token); err != nil {
		t.Fatalf("WriteAuthTokenFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode=%o, want 0600", info.Mode().Perm())
	}
	got, err := ReadAuthTokenFile(path)
	if err != nil || got != token {
		t.Fatalf("ReadAuthTokenFile=%q err=%v", got, err)
	}
}

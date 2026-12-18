package byok

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFacadeDefaultConfigAndHealth(t *testing.T) {
	cfg := BuildDefaultConfig()
	if cfg == nil {
		t.Fatal("BuildDefaultConfig returned nil")
	}
	if len(ProviderOrder) != 10 {
		t.Fatalf("expected 10 built-in providers, got %d", len(ProviderOrder))
	}
	h := NewAiProfileHealth()
	snap := h.ToStatusJSON(1000, "")
	if !snap.OK {
		t.Fatal("expected healthy status JSON")
	}
}

func TestEmbeddedHybridProxyServeHTTP(t *testing.T) {
	srv, err := NewHybridProxyServer(ServerOptions{
		Host:          "127.0.0.1",
		Port:          0,
		ServiceName:   ServiceDesktop,
		InitialConfig: BuildDefaultConfig(),
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer: %v", err)
	}
	srv.SetBoundPort(45260)
	if srv.BoundPort() != 45260 {
		t.Fatalf("expected BoundPort=45260, got %d", srv.BoundPort())
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45260/health", nil)
	req.Host = "127.0.0.1:45260"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /health, got %d: %s", rec.Code, rec.Body.String())
	}
	var hr HealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &hr); err != nil {
		t.Fatalf("unmarshal health: %v", err)
	}
	if !hr.OK || hr.CloudCodeURL != "http://127.0.0.1:45260/cloudcode" {
		t.Fatalf("unexpected health response: %+v", hr)
	}
}

func TestFetchModelsAndProfileHealth(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			if r.Header.Get("Authorization") != "Bearer sk-test-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"invalid api key sk-test-secret"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1","context_window":1047576},{"id":"text-embedding-3-large"}]}`))
			return
		}
		if r.URL.Path == "/v1beta/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","supportedGenerationMethods":["generateContent"],"inputTokenLimit":1048576,"outputTokenLimit":65536}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	// Success OpenAI
	health := NewAiProfileHealth()
	res := TestProfileAndFetchModels(context.Background(), health, BuildDefaultConfig(), "prof_1", "openai", ts.URL+"/v1", "sk-test-secret", "openai")
	if !res.OK || len(res.Models) != 1 || res.Models[0].ModelID != "gpt-4.1" {
		t.Fatalf("unexpected OpenAI models result: %+v", res)
	}

	// Failure 401 records auth error and redacts API key
	failRes := TestProfileAndFetchModels(context.Background(), health, BuildDefaultConfig(), "prof_1", "openai", ts.URL+"/v1", "sk-wrong-secret-9999", "openai")
	if failRes.OK || failRes.Status != http.StatusUnauthorized {
		t.Fatalf("expected 401 failure, got %+v", failRes)
	}
	if strings.Contains(failRes.Error, "sk-wrong-secret-9999") {
		t.Fatalf("API key leaked in error: %s", failRes.Error)
	}
	if !health.IsHardBlocked("prof_1", 0) {
		t.Fatal("expected prof_1 to be hard-blocked after 401")
	}

	// Success GenAI
	genRes := FetchModelsFromProvider(context.Background(), "gemini", ts.URL, "AIza-test", "genai")
	if !genRes.OK || len(genRes.Models) != 1 || genRes.Models[0].ModelID != "gemini-2.5-pro" || !genRes.Models[0].SupportsThinking {
		t.Fatalf("unexpected GenAI models result: %+v", genRes)
	}
}

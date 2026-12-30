package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

func TestHandleCoreRecoveryReportsStoppedCore(t *testing.T) {
	core := &fakeCore{
		mode:    contracts.CoreModeReal,
		ready:   false,
		running: false,
	}
	tokens := &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	srv, err := New(Options{
		Port:   0,
		Core:   core,
		Tokens: tokens,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Unauthenticated request is rejected.
	reqUnauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_core_recovery", nil)
	recUnauth := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusForbidden {
		t.Fatalf("unauth status = %d, want 403", recUnauth.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_core_recovery", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body CoreRecoveryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.OK || body.Ready || body.Running {
		t.Fatalf("expected stopped core recovery payload, got %+v", body)
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_core_recovery", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
}

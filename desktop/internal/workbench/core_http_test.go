package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"paragrav-desktop/internal/config"
)

type fakeCoreDownloader struct {
	started   bool
	cancelled bool
}

func (f *fakeCoreDownloader) StatusJSON() string {
	b, _ := json.Marshal(map[string]any{"ok": true, "state": "idle", "started": f.started, "cancelled": f.cancelled})
	return string(b)
}

func (f *fakeCoreDownloader) StartJSON() string {
	f.started = true
	return `{"ok":true,"state":"checking","running":true}`
}

func (f *fakeCoreDownloader) CancelJSON() string {
	f.cancelled = true
	return `{"ok":true,"state":"cancelled","running":false}`
}

func TestHandleCoreDownloadAuthAndRoutes(t *testing.T) {
	fake := &fakeCoreDownloader{}
	tokens := &config.SessionTokens{BridgeToken: "tok-core-test"}
	srv, err := New(Options{
		Port:           0,
		Tokens:         tokens,
		CoreDownloader: fake,
	})
	if err != nil {
		t.Fatalf("New workbench server: %v", err)
	}

	// Missing token -> 401.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_core/status", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Status with valid token -> 200.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_core/status", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", "tok-core-test")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for status, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Download -> 200 & sets started.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_core/download", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", "tok-core-test")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !fake.started {
		t.Fatalf("expected 200 and started=true, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Cancel -> 200 & sets cancelled.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_core/cancel", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", "tok-core-test")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !fake.cancelled {
		t.Fatalf("expected 200 and cancelled=true, got %d (%s)", rec.Code, rec.Body.String())
	}
}

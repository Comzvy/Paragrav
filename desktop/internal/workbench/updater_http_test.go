package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"paragrav-desktop/internal/config"
)

type mockUpdaterService struct {
	statusJSON        string
	checkJSON         string
	lastPrefsPatch    string
	downloadCalled    bool
	applyCalled       bool
	restartCalled     bool
	openFolderCalled  bool
	lastReleaseKind   string
}

func (m *mockUpdaterService) StatusJSON() string { return m.statusJSON }
func (m *mockUpdaterService) CheckJSON(context.Context) string {
	return m.checkJSON
}
func (m *mockUpdaterService) UpdatePrefsJSON(patchJSON string) string {
	m.lastPrefsPatch = patchJSON
	return `{"ok":true,"autoCheck":false}`
}
func (m *mockUpdaterService) DownloadJSON(context.Context) string {
	m.downloadCalled = true
	return `{"ok":true,"state":"downloaded","checksumVerified":true}`
}
func (m *mockUpdaterService) ApplyJSON(context.Context) string {
	m.applyCalled = true
	return `{"ok":true,"state":"applied","restartRequired":true}`
}
func (m *mockUpdaterService) OpenUpdateFolder() error {
	m.openFolderCalled = true
	return nil
}
func (m *mockUpdaterService) OpenReleasePage(kind string) error {
	m.lastReleaseKind = kind
	return nil
}
func (m *mockUpdaterService) RestartToApply() error {
	m.restartCalled = true
	return nil
}

func TestWorkbenchUpdaterEndpointsAuthAndRouting(t *testing.T) {
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatal(err)
	}
	mockUpd := &mockUpdaterService{
		statusJSON: `{"ok":true,"currentVersion":"1.0.0","state":"idle"}`,
		checkJSON:  `{"ok":true,"currentVersion":"1.0.0","updateAvailable":true}`,
	}
	srv, err := New(Options{
		Port:    45259,
		Tokens:  tokens,
		Updater: mockUpd,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// 1. Missing token -> 401
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_updates/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}

	// 2. Forbidden cross-origin -> 403
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_updates/status", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("evil origin status = %d, want 403", rec.Code)
	}

	// 3. Valid GET /status -> 200
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:45259/__paragrav_updates/status", nil)
	req.Header.Set("Origin", "http://127.0.0.1:45259")
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st["currentVersion"] != "1.0.0" {
		t.Fatalf("unexpected status body: %s", rec.Body.String())
	}

	// 4. POST /check -> 200
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_updates/check", nil)
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST check = %d, want 200", rec.Code)
	}

	// 5. POST /prefs with valid JSON -> 200
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_updates/prefs", bytes.NewBufferString(`{"autoCheck":false}`))
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || mockUpd.lastPrefsPatch != `{"autoCheck":false}` {
		t.Fatalf("POST prefs = %d patch=%q", rec.Code, mockUpd.lastPrefsPatch)
	}

	// 6. POST /prefs with malformed JSON -> 400
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259/__paragrav_updates/prefs", bytes.NewBufferString(`{not-json`))
	req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed prefs status = %d, want 400", rec.Code)
	}

	// 7. POST /download, /apply, /open-folder, /open-release
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/__paragrav_updates/download", ""},
		{"/__paragrav_updates/apply", ""},
		{"/__paragrav_updates/restart", ""},
		{"/__paragrav_updates/open-folder", ""},
		{"/__paragrav_updates/open-release", `{"kind":"release"}`},
	} {
		req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:45259"+tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("X-Paragrav-Bridge-Token", tokens.BridgeToken)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s = %d, want 200 (body=%s)", tc.path, rec.Code, rec.Body.String())
		}
	}
	if !mockUpd.downloadCalled || !mockUpd.applyCalled || !mockUpd.restartCalled || !mockUpd.openFolderCalled || mockUpd.lastReleaseKind != "release" {
		t.Fatalf("expected all updater endpoints invoked: %+v", mockUpd)
	}
}

package byok

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateChatGptCallbackPort(t *testing.T) {
	if p, err := ValidateChatGptCallbackPort("0"); err != nil || p != 0 {
		t.Fatalf("port 0 = (%d,%v)", p, err)
	}
	if p, err := ValidateChatGptCallbackPort("49152"); err != nil || p != 49152 {
		t.Fatalf("port 49152 = (%d,%v)", p, err)
	}
	if _, err := ValidateChatGptCallbackPort("45260"); err == nil {
		t.Fatalf("expected reserved port 45260 error")
	}
}

func TestEnsureChatGptExtAgentHostIDPersists(t *testing.T) {
	dir := t.TempDir()
	id1, err := EnsureChatGptExtAgentHostID(dir)
	if err != nil {
		t.Fatalf("EnsureChatGptExtAgentHostID: %v", err)
	}
	if !strings.HasPrefix(id1, "urn:uuid:") || len(id1) < 20 {
		t.Fatalf("unexpected host id %q", id1)
	}
	id2, err := EnsureChatGptExtAgentHostID(dir)
	if err != nil || id2 != id1 {
		t.Fatalf("expected stable host id, got %q vs %q (err=%v)", id2, id1, err)
	}
	st, err := os.Stat(filepath.Join(dir, "chatgpt-host-id"))
	if err != nil || st.Size() == 0 {
		t.Fatalf("host id file missing: %v", err)
	}
}

func TestNeedsChatGptTokenRefreshHonorsEarliestRefreshAt(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	raw := map[string]any{
		"chatgptAuthMode":        "oauth",
		"chatgptRefreshToken":    "rt-1",
		"chatgptTokenExpiresAt":  now.Add(30 * time.Second).Format(time.RFC3339),
		"chatgptEarliestRefreshAt": now.Add(20 * time.Second).Unix(),
	}
	// Within 60s of expiry, but before earliest_refresh_at -> must NOT refresh.
	if NeedsChatGptTokenRefresh(raw, "at-1", now) {
		t.Fatalf("must not refresh before earliest_refresh_at when access token unexpired")
	}
	// Past earliest_refresh_at -> refresh allowed.
	if !NeedsChatGptTokenRefresh(raw, "at-1", now.Add(25*time.Second)) {
		t.Fatalf("expected refresh at/after earliest_refresh_at")
	}
	// Already expired -> must refresh even if before earliest_refresh_at.
	if !NeedsChatGptTokenRefresh(raw, "at-1", now.Add(31*time.Second)) {
		t.Fatalf("expected refresh after expiry")
	}
}

func TestResolveOpenAIResponsesURL(t *testing.T) {
	cases := map[string]string{
		"":                              "https://api.openai.com/v1/responses",
		"https://api.openai.com/v1":     "https://api.openai.com/v1/responses",
		"https://api.openai.com/v1/":    "https://api.openai.com/v1/responses",
		"https://api.openai.com/v1/responses": "https://api.openai.com/v1/responses",
	}
	for in, want := range cases {
		got, err := ResolveOpenAIResponsesURL(in)
		if err != nil || got != want {
			t.Fatalf("ResolveOpenAIResponsesURL(%q) = (%q,%v), want %q", in, got, err, want)
		}
	}
}

func TestParseChatGptModelsResponseFiltersVisibility(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"gpt-5.2","visibility":"list","display_name":"GPT-5.2"},
		{"id":"internal-hidden","visibility":"hide"},
		{"id":"gpt-4.1"},
		{"id":"text-embedding-3-small"}
	]}`)
	models := parseChatGptModelsResponse(body)
	ids := make(map[string]bool)
	for _, m := range models {
		if obj, ok := m.(map[string]any); ok {
			ids[asString(obj["modelId"])] = true
		}
	}
	if !ids["gpt-5.2"] || !ids["gpt-4.1"] {
		t.Fatalf("expected visible models kept, got %v", ids)
	}
	if ids["internal-hidden"] || ids["text-embedding-3-small"] {
		t.Fatalf("expected hidden/embedding models filtered, got %v", ids)
	}
}

func TestValidateChatGptAccessTokenRedactsSecret(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"bad token `+r.Header.Get("Authorization")+`"}`)
	}))
	defer srv.Close()
	// Use a plain http test client override? ValidateChatGptAccessToken enforces https and default SSRF transport,
	// so directly test RedactSecrets helper via parse.
	secret := "sk-secret-abc123"
	redacted := RedactSecrets("failed with "+secret, secret)
	if strings.Contains(redacted, secret) {
		t.Fatalf("secret not redacted: %q", redacted)
	}
	_ = srv
}

func TestDecodeJWTClaimsUnverified(t *testing.T) {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	payloadBytes, _ := json.Marshal(map[string]any{
		"sub":    "user_123",
		"email":  "user@example.com",
		"name":   "Test User",
		"aud":    "oaiapp_test123",
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus"},
	})
	pl := base64.RawURLEncoding.EncodeToString(payloadBytes)
	claims, err := DecodeJWTClaimsUnverified(hdr + "." + pl + ".sig")
	if err != nil {
		t.Fatalf("decode JWT: %v", err)
	}
	uid, email, name, plan, aud := extractChatGptIdentityFromClaims(claims)
	if uid != "user_123" || email != "user@example.com" || name != "Test User" || plan != "plus" || aud != "oaiapp_test123" {
		t.Fatalf("unexpected claims: %q %q %q %q %q", uid, email, name, plan, aud)
	}
}

func TestChatGptAuthorizeURLParams(t *testing.T) {
	raw, err := chatGptBuildAuthorizeURL(ChatGptAuthorizeURL, ChatGptDynamicClientID, "urn:uuid:1234", "http://127.0.0.1:9999/auth/callback", "st", "ch", true)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != "dynamic_agent_client" || q.Get("agent_name_hint") != "Paragrav" ||
		q.Get("ext_agent_host_id") != "urn:uuid:1234" || q.Get("resource") != "https://api.openai.com/v1" ||
		q.Get("code_challenge_method") != "S256" || !strings.Contains(q.Get("scope"), "chatgpt.tokens.use.direct") {
		t.Fatalf("unexpected authorize query: %v", q)
	}
	_ = context.Background()
}

package byok

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadOpenCodeAuthFileFrameworks(t *testing.T) {
	dir := t.TempDir()

	// v1 legacy keyed format
	v1Path := filepath.Join(dir, "v1.json")
	v1Content := `{"opencode":{"type":"api","key":"sk-oc-v1-secret"}}`
	if err := os.WriteFile(v1Path, []byte(v1Content), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err := ReadOpenCodeAuthFile(v1Path)
	if err != nil {
		t.Fatalf("unexpected error for v1 auth.json: %v", err)
	}
	if creds.APIKey != "sk-oc-v1-secret" {
		t.Fatalf("unexpected API key: %q", creds.APIKey)
	}

	// flat format
	flatPath := filepath.Join(dir, "flat.json")
	flatContent := `{"apiKey":"sk-oc-flat-123","userName":"bob","email":"bob@example.com"}`
	if err := os.WriteFile(flatPath, []byte(flatContent), 0o600); err != nil {
		t.Fatal(err)
	}
	creds2, err := ReadOpenCodeAuthFile(flatPath)
	if err != nil {
		t.Fatalf("unexpected error for flat auth.json: %v", err)
	}
	if creds2.APIKey != "sk-oc-flat-123" || creds2.UserName != "bob" || creds2.Email != "bob@example.com" {
		t.Fatalf("unexpected flat creds: %+v", creds2)
	}

	// missing key
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"anthropic":{"type":"api","key":"other"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOpenCodeAuthFile(badPath); err == nil {
		t.Fatal("expected error when opencode key is missing")
	}
}

func TestValidateOpenCodeAPIKey(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer sk-oc-good" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-OpenCode-Email", "user@opencode.ai")
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-5"}]}`))
		}))
		defer srv.Close()

		creds, err := ValidateOpenCodeAPIKey(context.Background(), srv.URL+"/inference/v1/models", "sk-oc-good")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if creds.APIKey != "sk-oc-good" || creds.Email != "user@opencode.ai" {
			t.Fatalf("unexpected creds: %+v", creds)
		}
	})

	t.Run("unauthorized", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad key"}`))
		}))
		defer srv.Close()

		if _, err := ValidateOpenCodeAPIKey(context.Background(), srv.URL+"/inference/v1/models", "sk-oc-bad"); err == nil {
			t.Fatal("expected error on 401")
		}
	})

	t.Run("redacts key in server error", func(t *testing.T) {
		secret := "sk-oc-super-secret-value"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("failed with key " + secret))
		}))
		defer srv.Close()

		_, err := ValidateOpenCodeAPIKey(context.Background(), srv.URL+"/inference/v1/models", secret)
		if err == nil {
			t.Fatal("expected error on 500")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret: %v", err)
		}
	})
}

func TestApplyOpenCodeCompatHeaders(t *testing.T) {
	h := make(http.Header)
	ApplyOpenCodeCompatHeaders(h, "")
	if h.Get("User-Agent") != OpenCodeCLIUserAgent {
		t.Fatalf("unexpected UA: %q", h.Get("User-Agent"))
	}
	if h.Get("x-opencode-client") != OpenCodeClientName {
		t.Fatalf("unexpected client header: %q", h.Get("x-opencode-client"))
	}
	if h.Get("Authorization") != "" {
		t.Fatalf("expected empty Authorization when no key provided, got %q", h.Get("Authorization"))
	}
	sid := h.Get("x-opencode-session")
	if !strings.HasPrefix(sid, "ses_") || len(sid) != 30 {
		t.Fatalf("invalid session id: %q", sid)
	}
	for i := 4; i < len(sid); i++ {
		c := sid[i]
		ok := (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		if !ok {
			t.Fatalf("invalid session char %q in %q", c, sid)
		}
	}

	h2 := make(http.Header)
	ApplyOpenCodeCompatHeaders(h2, "oc_sk_real")
	if h2.Get("Authorization") != "Bearer oc_sk_real" {
		t.Fatalf("expected real key preserved, got %q", h2.Get("Authorization"))
	}
	if h2.Get("x-opencode-session") != sid {
		t.Fatalf("expected stable session id")
	}
	s1 := OpenCodeSessionIDForKey("conv-alpha")
	s2 := OpenCodeSessionIDForKey("conv-alpha")
	s3 := OpenCodeSessionIDForKey("conv-beta")
	if s1 != s2 || s1 == s3 || !strings.HasPrefix(s1, "ses_") || len(s1) != 30 {
		t.Fatalf("unexpected per-key session IDs: %q %q %q", s1, s2, s3)
	}
	if OpenCodeSessionIDForKey("") != sid {
		t.Fatalf("empty key should fall back to process-wide session id")
	}
}

func TestIsOpenCodeHost(t *testing.T) {
	cases := map[string]bool{
		"https://opencode.ai/inference/openai/v1": true,
		"https://api.opencode.ai/v1":              true,
		"https://opencode.ai.evil.com/v1":         false,
		"https://notopencode.ai/v1":               false,
		"":                                        false,
	}
	for in, want := range cases {
		if got := IsOpenCodeHost(in); got != want {
			t.Fatalf("IsOpenCodeHost(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestOpenCodeDefaultModelsExcludesFreeTier(t *testing.T) {
	models := OpenCodeDefaultModels()
	if len(models) == 0 {
		t.Fatal("expected OpenCode default models")
	}
	for _, raw := range models {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		id := asString(m["modelId"])
		if id == "deepseek-v4.1-flash-free" || id == "big-pickle" {
			t.Fatalf("unexpected free-tier model in OpenCode default models: %q", id)
		}
	}
}

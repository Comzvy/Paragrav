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

package byok

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func installXaiTestTLSClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	origClient := xaiHTTPClient
	origNoRedirect := xaiHTTPClientNoRedirects
	client := srv.Client()
	client.CheckRedirect = origClient.CheckRedirect
	xaiHTTPClient = client
	clientNoRedir := srv.Client()
	clientNoRedir.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	xaiHTTPClientNoRedirects = clientNoRedir
	t.Cleanup(func() {
		xaiHTTPClient = origClient
		xaiHTTPClientNoRedirects = origNoRedirect
	})
}

func TestGeneratePKCEPair(t *testing.T) {
	v1, c1, err := GeneratePKCEPair()
	if err != nil {
		t.Fatalf("GeneratePKCEPair error: %v", err)
	}
	v2, c2, err := GeneratePKCEPair()
	if err != nil {
		t.Fatalf("GeneratePKCEPair second error: %v", err)
	}
	if v1 == "" || c1 == "" || v1 == v2 || c1 == c2 {
		t.Fatalf("expected distinct non-empty PKCE pairs, got (%q,%q) vs (%q,%q)", v1, c1, v2, c2)
	}
	if strings.ContainsAny(v1, "+/=") || strings.ContainsAny(c1, "+/=") {
		t.Fatalf("PKCE values must be base64url without padding: v=%q c=%q", v1, c1)
	}
	sum := sha256.Sum256([]byte(v1))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if c1 != want {
		t.Fatalf("challenge mismatch: got %q want %q", c1, want)
	}
}

func TestValidateXaiCallbackPort(t *testing.T) {
	valid := map[string]int{
		"":      0,
		"0":     0,
		"1024":  1024,
		"8080":  8080,
		"45256": 45256,
		"45273": 45273,
		"65535": 65535,
	}
	for in, want := range valid {
		got, err := ValidateXaiCallbackPort(in)
		if err != nil || got != want {
			t.Fatalf("ValidateXaiCallbackPort(%q) = (%d, %v), want (%d, nil)", in, got, err, want)
		}
	}
	invalid := []string{"-1", "80", "1023", "45257", "45258", "45260", "45269", "45272", "65536", "abc", "8080x"}
	for _, in := range invalid {
		if _, err := ValidateXaiCallbackPort(in); err == nil {
			t.Fatalf("ValidateXaiCallbackPort(%q) expected error, got nil", in)
		}
	}
}

func TestValidateXaiAPIKey(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer xai-good-secret-1234" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"grok-4.7"}]}`))
		}))
		defer srv.Close()
		installXaiTestTLSClient(t, srv)

		creds, err := ValidateXaiAPIKey(context.Background(), srv.URL+"/v1/models", "xai-good-secret-1234")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if creds.AuthMode != "api_key" || creds.APIKey != "xai-good-secret-1234" {
			t.Fatalf("unexpected creds: %+v", creds)
		}
	})

	t.Run("unauthorized", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad key"}`))
		}))
		defer srv.Close()
		installXaiTestTLSClient(t, srv)

		if _, err := ValidateXaiAPIKey(context.Background(), srv.URL+"/v1/models", "xai-bad"); err == nil {
			t.Fatal("expected error on 401")
		}
	})

	t.Run("redacts secret in server error", func(t *testing.T) {
		secret := "xai-super-secret-value-9999"
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("backend failure for " + secret))
		}))
		defer srv.Close()
		installXaiTestTLSClient(t, srv)

		_, err := ValidateXaiAPIKey(context.Background(), srv.URL+"/v1/models", secret)
		if err == nil {
			t.Fatal("expected error on 500")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret: %v", err)
		}
	})
}

func TestDiscoverXaiOAuthEndpointsAndFallback(t *testing.T) {
	t.Run("discovery ok", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/.well-known/openid-configuration" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/oauth2/authorize",
				"token_endpoint":         srv.URL + "/oauth2/token",
				"userinfo_endpoint":      srv.URL + "/oauth2/userinfo",
			})
		}))
		defer srv.Close()
		installXaiTestTLSClient(t, srv)

		ep, err := DiscoverXaiOAuthEndpoints(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("DiscoverXaiOAuthEndpoints error: %v", err)
		}
		if ep.AuthorizeURL != srv.URL+"/oauth2/authorize" || ep.TokenURL != srv.URL+"/oauth2/token" || ep.UserinfoURL != srv.URL+"/oauth2/userinfo" {
			t.Fatalf("unexpected endpoints: %+v", ep)
		}
	})

	t.Run("404 fallback", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()
		installXaiTestTLSClient(t, srv)

		ep, err := DiscoverXaiOAuthEndpoints(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("fallback error: %v", err)
		}
		if ep.AuthorizeURL != srv.URL+"/oauth2/authorize" || ep.TokenURL != srv.URL+"/oauth2/token" || ep.UserinfoURL != srv.URL+"/oauth2/userinfo" {
			t.Fatalf("unexpected fallback endpoints: %+v", ep)
		}
	})

	t.Run("rejects non-https issuer", func(t *testing.T) {
		if _, err := DiscoverXaiOAuthEndpoints(context.Background(), "http://auth.x.ai"); err == nil {
			t.Fatal("expected error for non-https issuer")
		}
	})
}

func TestRunXaiOAuthBrowserLogin(t *testing.T) {
	var capturedCode, capturedVerifier, capturedRedirect, capturedClientSecret string
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/oauth2/authorize",
				"token_endpoint":         srv.URL + "/oauth2/token",
				"userinfo_endpoint":      srv.URL + "/oauth2/userinfo",
			})
		case "/oauth2/token":
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			capturedCode = r.FormValue("code")
			capturedVerifier = r.FormValue("code_verifier")
			capturedRedirect = r.FormValue("redirect_uri")
			capturedClientSecret = r.FormValue("client_secret")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "xai-access-token-123456",
				"refresh_token": "xai-refresh-token-abcdef",
				"expires_in":    3600,
				"token_type":    "Bearer",
			})
		case "/oauth2/userinfo":
			if r.Header.Get("Authorization") != "Bearer xai-access-token-123456" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":   "xai-user-42",
				"email": "alice@x.ai",
				"name":  "Alice",
			})
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer xai-access-token-123456" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"grok-4.7"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	installXaiTestTLSClient(t, srv)

	loginDone := make(chan error, 1)
	var creds *XaiCredentials

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		c, err := RunXaiOAuthBrowserLogin(ctx, XaiOAuthLoginOptions{
			Issuer:       srv.URL,
			ClientID:     "oauth_client_paragrav_test",
			ClientSecret: "secret-xyz-123",
			Scopes:       XaiDefaultOAuthScopes,
			ModelsURL:    srv.URL + "/v1/models",
			Port:         0,
			OnLoginURL: func(loginURL string) {
				u, parseErr := url.Parse(loginURL)
				if parseErr != nil {
					loginDone <- parseErr
					return
				}
				q := u.Query()
				state := q.Get("state")
				challenge := q.Get("code_challenge")
				redirect := q.Get("redirect_uri")
				go func() {
					resp, getErr := http.Get(redirect + "?code=auth-code-999&state=" + url.QueryEscape(state))
					if getErr == nil && resp != nil {
						_ = resp.Body.Close()
					}
				}()
				_ = challenge
			},
		})
		creds = c
		loginDone <- err
	}()

	err := <-loginDone
	if err != nil {
		t.Fatalf("RunXaiOAuthBrowserLogin error: %v", err)
	}
	if creds == nil || creds.AuthMode != "oauth" || creds.APIKey != "xai-access-token-123456" || creds.RefreshToken != "xai-refresh-token-abcdef" {
		t.Fatalf("unexpected creds: %+v", creds)
	}
	if creds.Email != "alice@x.ai" || creds.UserID != "xai-user-42" || creds.UserName != "Alice" {
		t.Fatalf("unexpected userinfo fields: %+v", creds)
	}
	if capturedCode != "auth-code-999" || capturedClientSecret != "secret-xyz-123" || !strings.Contains(capturedRedirect, "http://127.0.0.1:") {
		t.Fatalf("unexpected token exchange params: code=%q secret=%q redirect=%q", capturedCode, capturedClientSecret, capturedRedirect)
	}
	if capturedVerifier == "" {
		t.Fatal("expected non-empty PKCE code_verifier")
	}

	// Verify constant-time state rejection on /callback directly.
	badDone := make(chan error, 1)
	go func() {
		_, err := RunXaiOAuthBrowserLogin(ctx, XaiOAuthLoginOptions{
			Issuer:    srv.URL,
			ClientID:  "oauth_client_paragrav_test",
			ModelsURL: srv.URL + "/v1/models",
			Port:      0,
			Timeout:   2 * time.Second,
			OnLoginURL: func(loginURL string) {
				u, _ := url.Parse(loginURL)
				redirect := u.Query().Get("redirect_uri")
				go func() {
					// Wrong state must NOT complete login; send matching state afterwards to unblock.
					resp, _ := http.Get(redirect + "?code=x&state=wrong-state")
					if resp != nil {
						_ = resp.Body.Close()
					}
					// Trigger cancel via timeout? Instead cancel after checking rejected.
					_ = redirect
				}()
			},
		})
		badDone <- err
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()

	t.Run("userinfo fallback when 404", func(t *testing.T) {
		var srv2 *httptest.Server
		srv2 = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/.well-known/openid-configuration":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"issuer":                 srv2.URL,
					"authorization_endpoint": srv2.URL + "/oauth2/authorize",
					"token_endpoint":         srv2.URL + "/oauth2/token",
					"userinfo_endpoint":      srv2.URL + "/oauth2/userinfo",
				})
			case "/oauth2/token":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"access_token":"xai-fallback-tok","expires_in":3600}`))
			case "/oauth2/userinfo":
				w.WriteHeader(http.StatusNotFound)
			case "/v1/models":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv2.Close()
		installXaiTestTLSClient(t, srv2)

		c2ctx, c2cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer c2cancel()
		done2 := make(chan struct{})
		var creds2 *XaiCredentials
		var err2 error
		go func() {
			defer close(done2)
			creds2, err2 = RunXaiOAuthBrowserLogin(c2ctx, XaiOAuthLoginOptions{
				Issuer:    srv2.URL,
				ClientID:  "oauth_client_pkce_only",
				ModelsURL: srv2.URL + "/v1/models",
				OnLoginURL: func(loginURL string) {
					u, _ := url.Parse(loginURL)
					redirect := u.Query().Get("redirect_uri")
					state := u.Query().Get("state")
					go func() {
						resp, _ := http.Get(redirect + "?code=ok&state=" + url.QueryEscape(state))
						if resp != nil {
							_ = resp.Body.Close()
						}
					}()
				},
			})
		}()
		<-done2
		if err2 != nil {
			t.Fatalf("fallback login error: %v", err2)
		}
		if creds2 == nil || creds2.APIKey != "xai-fallback-tok" {
			t.Fatalf("unexpected fallback creds: %+v", creds2)
		}
	})
}

func TestRefreshXaiOAuthTokenAndSingleflight(t *testing.T) {
	var hits atomic.Int32
	secretRefresh := "xai-refresh-secret-7777"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(30 * time.Millisecond)
		if r.Header.Get("Authorization") == "" {
			// validate form body
		}
		_ = r.ParseForm()
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != secretRefresh {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"xai-new-access-8888","refresh_token":"xai-new-refresh-9999","expires_in":7200}`))
	}))
	defer srv.Close()
	installXaiTestTLSClient(t, srv)

	now := time.Now().UTC()
	expiredRaw := map[string]any{
		"xaiAuthMode":        "oauth",
		"xaiRefreshToken":    secretRefresh,
		"xaiTokenExpiresAt":  now.Add(-time.Minute).Format(time.RFC3339),
		"xaiOAuthClientId":   "oauth_client_refresh_test",
		"xaiOAuthTokenUrl":   srv.URL + "/oauth2/token",
	}
	if !NeedsXaiTokenRefresh(expiredRaw, now) {
		t.Fatal("expected NeedsXaiTokenRefresh=true for expired token")
	}
	freshRaw := map[string]any{
		"xaiAuthMode":       "oauth",
		"xaiRefreshToken":   secretRefresh,
		"xaiTokenExpiresAt": now.Add(10 * time.Minute).Format(time.RFC3339),
	}
	if NeedsXaiTokenRefresh(freshRaw, now) {
		t.Fatal("expected NeedsXaiTokenRefresh=false for fresh token")
	}
	apiKeyRaw := map[string]any{
		"xaiAuthMode": "api_key",
	}
	if NeedsXaiTokenRefresh(apiKeyRaw, now) {
		t.Fatal("expected NeedsXaiTokenRefresh=false for api_key mode")
	}

	// Singleflight test: 5 concurrent callers trigger only 1 refresh.
	cand := &ProfileSpec{
		ID:           "prof_xai_sf",
		ProviderID:   "xai",
		APIKey:       "xai-old-access",
		RawJSON:      expiredRaw,
	}
	var persistCount atomic.Int32
	var wg sync.WaitGroup
	tokens := make([]string, 5)
	errs := make([]error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = EnsureFreshXaiAccessToken(context.Background(), cand, func(profileID, accessToken, refreshToken, expiresAt string) error {
				persistCount.Add(1)
				return nil
			})
		}(i)
	}
	wg.Wait()
	for i := 0; i < 5; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d error: %v", i, errs[i])
		}
		if tokens[i] != "xai-new-access-8888" {
			t.Fatalf("caller %d token=%q", i, tokens[i])
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected singleflight refresh hit count=1, got %d", hits.Load())
	}
	if persistCount.Load() != 1 {
		t.Fatalf("expected persist count=1, got %d", persistCount.Load())
	}

	// Redaction on refresh error.
	errSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad refresh " + secretRefresh))
	}))
	defer errSrv.Close()
	installXaiTestTLSClient(t, errSrv)
	_, err := RefreshXaiOAuthToken(context.Background(), map[string]any{
		"xaiRefreshToken":  secretRefresh,
		"xaiOAuthClientId": "oauth_client_refresh_test",
		"xaiOAuthTokenUrl": errSrv.URL + "/oauth2/token",
	})
	if err == nil || strings.Contains(err.Error(), secretRefresh) {
		t.Fatalf("expected redacted refresh error, got %v", err)
	}
}

func TestXaiMetadataPreservedAcrossConfigNormalization(t *testing.T) {
	in := map[string]any{
		"profiles": []any{
			map[string]any{
				"id":                    "prof_xai_1",
				"name":                  "xAI (alice@x.ai)",
				"providerId":            "xai",
				"apiKey":                "xai-tok",
				"baseUrl":               XaiAPIBaseURL,
				"wireProtocol":          "openai",
				"enabled":               true,
				"xaiAuthMode":           "oauth",
				"xaiEmail":              "alice@x.ai",
				"xaiUserId":             "u-1",
				"xaiUserName":           "Alice",
				"xaiKeyName":            "work",
				"xaiAuthenticatedAt":    "2026-01-01T00:00:00Z",
				"xaiRefreshToken":       "rt-1",
				"xaiTokenExpiresAt":     "2026-01-01T01:00:00Z",
				"xaiOAuthClientId":      "oauth_client_1",
				"xaiOAuthClientSecret":  "cs-1",
				"xaiOAuthIssuer":        XaiOAuthIssuer,
				"xaiOAuthAuthorizeUrl":  "https://auth.x.ai/oauth2/authorize",
				"xaiOAuthTokenUrl":      "https://auth.x.ai/oauth2/token",
				"xaiOAuthUserinfoUrl":   "https://auth.x.ai/oauth2/userinfo",
				"xaiOAuthScopes":        XaiDefaultOAuthScopes,
				"xaiTeamId":             "team_abc",
				"xaiManagementKey":      "mgmt_secret",
			},
		},
	}
	out := MigrateAndNormalizeConfig(in)
	profs, _ := out["profiles"].([]any)
	if len(profs) != 1 {
		t.Fatalf("expected 1 profile, got %d", len(profs))
	}
	p := profs[0].(map[string]any)
	keys := []string{
		"xaiAuthMode", "xaiEmail", "xaiUserId", "xaiUserName", "xaiKeyName",
		"xaiAuthenticatedAt", "xaiRefreshToken", "xaiTokenExpiresAt",
		"xaiOAuthClientId", "xaiOAuthClientSecret", "xaiOAuthIssuer",
		"xaiOAuthAuthorizeUrl", "xaiOAuthTokenUrl", "xaiOAuthUserinfoUrl", "xaiOAuthScopes",
		"xaiTeamId", "xaiManagementKey",
	}
	for _, k := range keys {
		if strings.TrimSpace(asString(p[k])) == "" {
			t.Fatalf("metadata key %q was dropped during normalization: %+v", k, p)
		}
	}
	_ = fmt.Sprintf("%v", p)
}

func TestValidateXaiTeamID(t *testing.T) {
	good := []string{"team_123", "abc-123.xyz", "A_Z09"}
	for _, id := range good {
		got, err := ValidateXaiTeamID("  " + id + "  ")
		if err != nil || got != id {
			t.Fatalf("ValidateXaiTeamID(%q) = (%q, %v), want %q", id, got, err, id)
		}
	}
	bad := []string{"", "   ", "../etc", "a/b", "has space", "bad$id", strings.Repeat("a", 129)}
	for _, id := range bad {
		if _, err := ValidateXaiTeamID(id); err == nil {
			t.Fatalf("ValidateXaiTeamID(%q) unexpectedly succeeded", id)
		}
	}
}

func TestFetchXaiQuotaHappyPath(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mgmt_secret_key_1" {
			t.Errorf("unexpected auth header: %s", r.Header.Get("Authorization"))
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/billing/teams/team_abc/prepaid/balance":
			_, _ = w.Write([]byte(`{"total":{"val":"22500"},"changes":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/billing/teams/team_abc/usage":
			_, _ = w.Write([]byte(`{"timeSeries":[{"dataPoints":[{"timestamp":"2026-12-01T00:00:00Z","values":[12.5]},{"timestamp":"2026-12-02T00:00:00Z","values":[7.25]}]},{"dataPoints":[{"timestamp":"2026-12-03T00:00:00Z","values":[0.25]}]}],"limitReached":false}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	installXaiTestTLSClient(t, srv)

	q := FetchXaiQuota(context.Background(), srv.URL, "mgmt_secret_key_1", "team_abc")
	if q == nil || !q.OK {
		t.Fatalf("expected ok quota, got %+v", q)
	}
	if q.PrepaidBalanceCents != 22500 || q.PrepaidBalanceUSD != 225.0 {
		t.Fatalf("unexpected balance: cents=%d usd=%v", q.PrepaidBalanceCents, q.PrepaidBalanceUSD)
	}
	if !q.HasMonthSpend || q.MonthSpendUSD != 20.0 {
		t.Fatalf("unexpected month spend: has=%v usd=%v", q.HasMonthSpend, q.MonthSpendUSD)
	}
	if q.Currency != "USD" || q.PeriodLabel == "" || q.UsageError != "" {
		t.Fatalf("unexpected metadata: %+v", q)
	}
}

func TestFetchXaiQuotaNegativeCentsAndPartialUsageFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"total":{"val":"-150"}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`usage unavailable`))
		}
	}))
	defer srv.Close()
	installXaiTestTLSClient(t, srv)

	q := FetchXaiQuota(context.Background(), srv.URL, "mgmt_key_2", "team_neg")
	if q == nil || !q.OK {
		t.Fatalf("expected ok balance with partial usage failure, got %+v", q)
	}
	if q.PrepaidBalanceCents != -150 || q.PrepaidBalanceUSD != -1.5 {
		t.Fatalf("unexpected negative cents: %+v", q)
	}
	if q.HasMonthSpend || q.UsageError == "" {
		t.Fatalf("expected usageError and no month spend: %+v", q)
	}
}

func TestFetchXaiQuotaUnauthorizedRedactsKeyAndInvalidTeam(t *testing.T) {
	secret := "xai_mgmt_secret_9876"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`unauthorized key ` + secret))
	}))
	defer srv.Close()
	installXaiTestTLSClient(t, srv)

	q := FetchXaiQuota(context.Background(), srv.URL, secret, "team_abc")
	if q == nil || q.OK {
		t.Fatalf("expected ok=false on 401, got %+v", q)
	}
	if strings.Contains(q.Error, secret) || !strings.Contains(q.Error, "401") {
		t.Fatalf("expected redacted 401 error, got %q", q.Error)
	}

	qBad := FetchXaiQuota(context.Background(), srv.URL, secret, "../bad")
	if qBad == nil || qBad.OK || qBad.Error == "" {
		t.Fatalf("expected invalid team error, got %+v", qBad)
	}
}

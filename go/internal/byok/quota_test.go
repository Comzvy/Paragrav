package byok

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func installQuotaTestTLSClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := quotaHTTPClient
	client := srv.Client()
	client.Timeout = orig.Timeout
	if orig != nil {
		client.CheckRedirect = orig.CheckRedirect
	}
	quotaHTTPClient = client
	t.Cleanup(func() {
		quotaHTTPClient = orig
	})
}

func TestResolveOpenRouterQuotaURLs(t *testing.T) {
	key, credits, err := ResolveOpenRouterQuotaURLs("")
	if err != nil || key != "https://openrouter.ai/api/v1/key" || credits != "https://openrouter.ai/api/v1/credits" {
		t.Fatalf("default = (%q, %q, %v)", key, credits, err)
	}
	key, credits, err = ResolveOpenRouterQuotaURLs("https://openrouter.ai/api/v1/")
	if err != nil || key != "https://openrouter.ai/api/v1/key" || credits != "https://openrouter.ai/api/v1/credits" {
		t.Fatalf("/api/v1 = (%q, %q, %v)", key, credits, err)
	}
	key, credits, err = ResolveOpenRouterQuotaURLs("https://openrouter.ai/api")
	if err != nil || key != "https://openrouter.ai/api/v1/key" {
		t.Fatalf("/api = (%q, %q, %v)", key, credits, err)
	}
	key, credits, err = ResolveOpenRouterQuotaURLs("https://openrouter.ai")
	if err != nil || key != "https://openrouter.ai/api/v1/key" {
		t.Fatalf("root = (%q, %q, %v)", key, credits, err)
	}
	key, credits, err = ResolveOpenRouterQuotaURLs("https://openrouter.ai/api/v1/chat/completions")
	if err != nil || key != "https://openrouter.ai/api/v1/key" || credits != "https://openrouter.ai/api/v1/credits" {
		t.Fatalf("chat/completions = (%q, %q, %v)", key, credits, err)
	}
	if _, _, err = ResolveOpenRouterQuotaURLs("http://openrouter.ai/api/v1"); err == nil {
		t.Fatal("expected non-HTTPS OpenRouter URL to be rejected")
	}
}

func TestResolveDeepSeekBalanceURL(t *testing.T) {
	got, err := ResolveDeepSeekBalanceURL("")
	if err != nil || got != "https://api.deepseek.com/user/balance" {
		t.Fatalf("default = (%q, %v)", got, err)
	}
	got, err = ResolveDeepSeekBalanceURL("https://api.deepseek.com/v1")
	if err != nil || got != "https://api.deepseek.com/user/balance" {
		t.Fatalf("/v1 = (%q, %v)", got, err)
	}
	got, err = ResolveDeepSeekBalanceURL("https://api.deepseek.com/v1/chat/completions")
	if err != nil || got != "https://api.deepseek.com/user/balance" {
		t.Fatalf("chat/completions = (%q, %v)", got, err)
	}
	if _, err = ResolveDeepSeekBalanceURL("http://api.deepseek.com/v1"); err == nil {
		t.Fatal("expected non-HTTPS DeepSeek URL to be rejected")
	}
}

func TestFetchOpenRouterQuotaHappyPathAndPartialCredits(t *testing.T) {
	secret := "sk-or-v1-secret-key"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/key":
			_, _ = w.Write([]byte(`{"data":{"label":"Work","is_free_tier":false,"usage":1.25,"usage_daily":0.1,"usage_weekly":0.4,"usage_monthly":1.25,"limit":2,"limit_remaining":0.75,"limit_reset":"2026-01-01T00:00:00Z"}}`))
		case "/v1/credits":
			_, _ = w.Write([]byte(`{"data":{"total_credits":20,"total_usage":4.5}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	installQuotaTestTLSClient(t, srv)

	q := FetchOpenRouterQuota(context.Background(), srv.URL, secret)
	if q == nil || !q.OK {
		t.Fatalf("expected ok quota, got %+v", q)
	}
	if q.Label != "Work" || !q.HasLimit || q.Limit != 2 || q.LimitRemaining != 0.75 || q.RemainingPercent != 38 {
		t.Fatalf("unexpected key fields: %+v", q)
	}
	if q.Usage != 1.25 || q.UsageDaily != 0.1 || q.UsageWeekly != 0.4 || q.UsageMonthly != 1.25 {
		t.Fatalf("unexpected usage fields: %+v", q)
	}
	if !q.HasCredits || q.TotalCredits != 20 || q.TotalUsage != 4.5 || q.CreditsRemaining != 15.5 {
		t.Fatalf("unexpected credits: %+v", q)
	}
	if q.LimitReset != "2026-01-01T00:00:00Z" {
		t.Fatalf("limit reset = %q", q.LimitReset)
	}

	partial := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/credits" {
			http.Error(w, "management only", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"label":"App","usage":0.5,"limit":null,"is_free_tier":true}}`))
	}))
	defer partial.Close()
	installQuotaTestTLSClient(t, partial)
	unlimited := FetchOpenRouterQuota(context.Background(), partial.URL, "sk-or-standard")
	if unlimited == nil || !unlimited.OK || unlimited.HasLimit || unlimited.RemainingPercent != -1 || unlimited.HasCredits {
		t.Fatalf("expected unlimited key without credits, got %+v", unlimited)
	}
	if !unlimited.IsFreeTier || unlimited.Label != "App" {
		t.Fatalf("unexpected unlimited metadata: %+v", unlimited)
	}
}

func TestFetchOpenRouterQuotaUnauthorizedRedactsKey(t *testing.T) {
	secret := "sk-or-v1-do-not-leak"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rejected "+secret, http.StatusUnauthorized)
	}))
	defer srv.Close()
	installQuotaTestTLSClient(t, srv)
	q := FetchOpenRouterQuota(context.Background(), srv.URL, secret)
	if q == nil || q.OK || !strings.Contains(q.Error, "HTTP 401") || strings.Contains(q.Error, secret) {
		t.Fatalf("expected redacted 401, got %+v", q)
	}
	empty := FetchOpenRouterQuota(context.Background(), srv.URL, "  ")
	if empty == nil || empty.OK || empty.Error == "" {
		t.Fatalf("expected empty-key error, got %+v", empty)
	}
}

func TestFetchDeepSeekQuota(t *testing.T) {
	secret := "sk-deepseek-secret"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/balance" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "nope "+secret, http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"},{"currency":"USD","total_balance":"1.50","granted_balance":"0.00","topped_up_balance":"1.50"}]}`))
	}))
	defer srv.Close()
	installQuotaTestTLSClient(t, srv)

	q := FetchDeepSeekQuota(context.Background(), srv.URL+"/v1", secret)
	if q == nil || !q.OK || q.IsAvailable {
		t.Fatalf("expected unavailable-but-ok quota, got %+v", q)
	}
	if len(q.Balances) != 2 || q.Balances[0].Currency != "CNY" || q.Balances[0].TotalBalance != "110.00" || q.Balances[1].Currency != "USD" {
		t.Fatalf("unexpected balances: %+v", q.Balances)
	}

	denied := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rejected "+secret, http.StatusUnauthorized)
	}))
	defer denied.Close()
	installQuotaTestTLSClient(t, denied)
	bad := FetchDeepSeekQuota(context.Background(), denied.URL, secret)
	if bad == nil || bad.OK || !strings.Contains(bad.Error, "HTTP 401") || strings.Contains(bad.Error, secret) {
		t.Fatalf("expected redacted 401, got %+v", bad)
	}
}

func TestFetchProfileUsageDispatch(t *testing.T) {
	if res := FetchProfileUsage(context.Background(), nil); res == nil || res.Supported || res.OK || res.Error == "" {
		t.Fatalf("nil profile: %+v", res)
	}
	unsupported := FetchProfileUsage(context.Background(), &ProfileSpec{ID: "p1", ProviderID: "openai", APIKey: "sk-openai"})
	if unsupported.Supported || unsupported.OK || unsupported.ProviderID != "openai" {
		t.Fatalf("unsupported: %+v", unsupported)
	}
	missing := FetchProfileUsage(context.Background(), &ProfileSpec{ID: "p2", ProviderID: "deepseek"})
	if !missing.Supported || missing.OK || missing.Error == "" {
		t.Fatalf("missing key: %+v", missing)
	}
	xai := FetchProfileUsage(context.Background(), &ProfileSpec{
		ID:         "p3",
		ProviderID: "xai",
		APIKey:     "xai-inference-key",
		RawJSON:    map[string]any{},
	})
	if xai.OK || !xai.Supported || !xai.NeedsBillingConfig || xai.ProviderID != "xai" {
		t.Fatalf("xai billing: %+v", xai)
	}

	secret := "sk-or-profile"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/key":
			_, _ = w.Write([]byte(`{"data":{"label":"Profile","usage":1,"limit":4,"limit_remaining":3}}`))
		case "/user/balance":
			_, _ = w.Write([]byte(`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"2.00","granted_balance":"0","topped_up_balance":"2.00"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	installQuotaTestTLSClient(t, srv)

	or := FetchProfileUsage(context.Background(), &ProfileSpec{
		ID:         "or1",
		ProviderID: "OpenRouter",
		APIKey:     secret,
		BaseURL:    srv.URL + "/api/v1",
	})
	if or == nil || !or.OK || or.ProviderID != "openrouter" {
		t.Fatalf("openrouter profile: %+v", or)
	}
	oq, ok := or.Quota.(*OpenRouterQuota)
	if !ok || oq == nil || !oq.HasLimit || oq.RemainingPercent != 75 {
		t.Fatalf("openrouter quota: %#v", or.Quota)
	}

	ds := FetchProfileUsage(context.Background(), &ProfileSpec{
		ID:         "ds1",
		ProviderID: "deepseek",
		APIKey:     "sk-ds",
		BaseURL:    srv.URL + "/v1",
	})
	if ds == nil || !ds.OK {
		t.Fatalf("deepseek profile: %+v", ds)
	}
	dq, ok := ds.Quota.(*DeepSeekQuota)
	if !ok || dq == nil || !dq.IsAvailable || len(dq.Balances) != 1 {
		t.Fatalf("deepseek quota: %#v", ds.Quota)
	}
}

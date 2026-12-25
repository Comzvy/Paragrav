package oauth

import "testing"

func TestIsSupportedCallbackScheme(t *testing.T) {
	cases := []struct {
		scheme string
		extra  []string
		want   bool
	}{
		{"paragrav", nil, true},
		{"PARAGRAV", nil, true},
		{"antigravity", nil, true},
		{"Antigravity", nil, true},
		{"paragrav-dev", []string{"paragrav-dev"}, true},
		{"paragrav-dev", nil, false},
		{"https", nil, false},
		{"", nil, false},
	}
	for _, tc := range cases {
		if got := IsSupportedCallbackScheme(tc.scheme, tc.extra...); got != tc.want {
			t.Errorf("IsSupportedCallbackScheme(%q, %v) = %v, want %v", tc.scheme, tc.extra, got, tc.want)
		}
	}
}

func TestIsCallbackURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"paragrav://oauth-success?code=abc&state=xyz", true},
		{"antigravity://oauth-success?code=abc", true},
		{"paragrav://auth-success#token=1", true},
		{"paragrav://app/oauth-success", true},
		{"PARAGRAV://OAUTH-SUCCESS?ok=1", true},
		{"paragrav://settings", false},
		{"https://oauth-success/callback", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsCallbackURL(tc.url); got != tc.want {
			t.Errorf("IsCallbackURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestIsAuthURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"https://accounts.google.com/o/oauth2/v2/auth?client_id=1", true},
		{"https://foo.accounts.google.com/signin", true},
		{"https://accounts.googleusercontent.com/continue", true},
		{"https://oauth2.googleapis.com/token", true},
		{"https://www.google.com/o/oauth2/auth", true},
		{"https://paragrav.app/auth/start", true},
		{"https://sub.paragrav.app/v1/auth", true},
		{"https://antigravity.google/auth?next=/", true},
		{"https://evil-accounts.google.com.attacker.test/o/oauth2/auth", false},
		{"https://paragrav.app/docs", false},
		{"https://example.com/auth", false},
		{"javascript://accounts.google.com/%0aalert(1)", false},
		{"paragrav://oauth-success?code=1", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsAuthURL(tc.url); got != tc.want {
			t.Errorf("IsAuthURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

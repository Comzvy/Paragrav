package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestDirectInstanceIDFromURLAndExtractInstanceID(t *testing.T) {
	sum := sha256.Sum256([]byte("http://192.168.1.42:45263"))
	wantLAN := "direct-" + hex.EncodeToString(sum[:])[:12]

	// Same origin with different pairing tokens must yield identical, secret-free ID.
	id1 := DirectInstanceIDFromURL("http://192.168.1.42:45263/?remote_token=abcdef0123456789abcdef")
	id2 := DirectInstanceIDFromURL("http://192.168.1.42:45263/?remote_token=zzzzzz9999999999zzzzzz")
	if id1 != wantLAN {
		t.Fatalf("DirectInstanceIDFromURL LAN = %q, want %q", id1, wantLAN)
	}
	if id2 != id1 {
		t.Fatalf("expected deterministic ID across token rotation: %q vs %q", id1, id2)
	}
	if strings.Contains(id1, "abcdef012345") {
		t.Fatalf("DirectInstanceIDFromURL leaked token into ID: %q", id1)
	}

	// ExtractInstanceID must recognize Direct pairing URLs (including paragrav:// wrappers).
	if got := ExtractInstanceID("http://192.168.1.42:45263/?remote_token=abcdef0123456789abcdef"); got != wantLAN {
		t.Fatalf("ExtractInstanceID direct LAN = %q, want %q", got, wantLAN)
	}
	if got := ExtractInstanceID("paragrav://?url=http%3A%2F%2F192.168.1.42%3A45263%2F%3Fremote_token%3Dabcdef0123456789abcdef"); got != wantLAN {
		t.Fatalf("ExtractInstanceID wrapped direct LAN = %q, want %q", got, wantLAN)
	}

	// Default ports (:80 for http, :443 for https) normalize identically to omitted port.
	tls1 := DirectInstanceIDFromURL("https://my-pc.ts.net/?remote_token=abcdef0123456789abcdef")
	tls2 := DirectInstanceIDFromURL("https://MY-PC.TS.NET:443/?remote_token=abcdef0123456789abcdef")
	if tls1 == "" || tls1 != tls2 {
		t.Fatalf("expected canonical HTTPS default-port parity: %q vs %q", tls1, tls2)
	}

	// Reject malformed / unsafe inputs.
	for _, bad := range []string{
		"",
		"http://192.168.1.42:45263/?remote_token=short",
		"http://user:pass@192.168.1.42:45263/?remote_token=abcdef0123456789abcdef",
		"ftp://192.168.1.42:45263/?remote_token=abcdef0123456789abcdef",
		"http://192.168.1.42:45263/",
	} {
		if got := DirectInstanceIDFromURL(bad); got != "" {
			t.Errorf("DirectInstanceIDFromURL(%q) = %q, want empty", bad, got)
		}
	}

	// Cloud Relay URLs & bare UUIDs continue working unchanged.
	cloudUUID := "51b06cc8-fc33-4275-8abc-1234567890ab"
	if got := ExtractInstanceID("https://antigravity.google/remote/r/" + cloudUUID); got != cloudUUID {
		t.Fatalf("ExtractInstanceID cloud URL = %q, want %q", got, cloudUUID)
	}
	if got := ExtractInstanceID(cloudUUID); got != cloudUUID {
		t.Fatalf("ExtractInstanceID bare UUID = %q, want %q", got, cloudUUID)
	}
}

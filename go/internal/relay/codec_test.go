package relay

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestBase64RoundTripAndTolerance(t *testing.T) {
	if got := Base64Encode(nil); got != "" {
		t.Fatalf("nil encode = %q, want empty", got)
	}
	if got := Base64Encode([]byte{}); got != "" {
		t.Fatalf("empty encode = %q, want empty", got)
	}
	if got := Base64Decode(""); len(got) != 0 {
		t.Fatalf("empty decode = %v, want empty", got)
	}

	cases := [][]byte{
		[]byte("f"),
		[]byte("fo"),
		[]byte("foo"),
		[]byte("foobar"),
		[]byte{0xFF, 0xFE, 0xFD, 0xFC, 0xFB},
		[]byte("hello world!"),
	}
	for _, in := range cases {
		enc := Base64Encode(in)
		dec := Base64Decode(enc)
		if !reflect.DeepEqual(dec, in) {
			t.Fatalf("roundtrip %v -> %q -> %v", in, enc, dec)
		}
	}
	if got := Base64Encode([]byte("subjects?_d")); got != "c3ViamVjdHM/X2Q=" {
		t.Fatalf("standard encode = %q", got)
	}
	// URL-safe tolerance (- for +, _ for /) and ignores invalid bytes
	if got := Base64Decode("c3ViamVjdHM_X2Q="); string(got) != "subjects?_d" {
		t.Fatalf("url-safe decode = %q, want subjects?_d", string(got))
	}
	if got := Base64Decode("c3Vj\t !"); string(got) != "suc" {
		t.Fatalf("ignore invalid bytes decode = %q, want suc (%v)", string(got), got)
	}
}

func TestParseSSEStream(t *testing.T) {
	input := strings.Join([]string{
		": keepalive comment",
		"data: {\"a\":1}",
		"",
		"data:{\"b\":",
		"data: 2}",
		"",
		"data: [DONE]",
		"",
		"data: {\"c\":3}",
	}, "\n") // note: final event lacks trailing blank line to test EOF flush

	var got []string
	err := ParseSSEStream(strings.NewReader(input), func(payload string) error {
		got = append(got, payload)
		return nil
	})
	if err != nil {
		t.Fatalf("ParseSSEStream error: %v", err)
	}
	want := []string{`{"a":1}`, "{\"b\":\n2}", `{"c":3}`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SSE payloads = %#v, want %#v", got, want)
	}

	// Handler error propagation
	sentinel := errors.New("stop")
	err = ParseSSEStream(strings.NewReader("data: {\"x\":1}\n\n"), func(_ string) error {
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("handler error = %v, want sentinel", err)
	}
}

func TestParseJSONArrayStream(t *testing.T) {
	input := `[{"id":1,"text":"hello {world} \"quoted\""},` +
		"{\"id\":2,\"nested\":{\"k\":\"v}\"}}\n" +
		`{"id":3}`
	var got []string
	err := ParseJSONArrayStream(strings.NewReader(input), func(obj string) error {
		got = append(got, obj)
		return nil
	})
	if err != nil {
		t.Fatalf("ParseJSONArrayStream error: %v", err)
	}
	want := []string{
		`{"id":1,"text":"hello {world} \"quoted\""}`,
		`{"id":2,"nested":{"k":"v}"}}`,
		`{"id":3}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON array objects = %#v, want %#v", got, want)
	}
}

func TestStatusMappings(t *testing.T) {
	googleCases := []struct {
		name string
		http int
		want int
	}{
		{"cancelled", 500, 1}, {"canceled", 500, 1}, {"unknown", 500, 2},
		{"invalid_argument", 500, 3}, {"deadline_exceeded", 500, 4},
		{"not_found", 500, 5}, {"already_exists", 500, 6},
		{"permission_denied", 500, 7}, {"resource_exhausted", 500, 8},
		{"failed_precondition", 500, 9}, {"aborted", 500, 10},
		{"out_of_range", 500, 11}, {"unimplemented", 500, 12},
		{"internal", 500, 13}, {"unavailable", 500, 14},
		{"data_loss", 500, 15}, {"unauthenticated", 500, 16},
		{"  UNAVAILABLE  ", 400, 14},
		{"", 429, 8},
		{"unknown-token", 503, 14},
	}
	for _, tc := range googleCases {
		if got := MapGoogleStatusToCanonical(tc.name, tc.http); got != tc.want {
			t.Errorf("MapGoogleStatusToCanonical(%q,%d) = %d, want %d", tc.name, tc.http, got, tc.want)
		}
	}

	connectCases := []struct {
		code string
		want int
	}{
		{"", 0}, {"not-a-code", 0}, {"canceled", 1}, {"cancelled", 1},
		{"unknown", 2}, {"invalid_argument", 3}, {"deadline_exceeded", 4},
		{"not_found", 5}, {"already_exists", 6}, {"permission_denied", 7},
		{"resource_exhausted", 8}, {"failed_precondition", 9}, {"aborted", 10},
		{"out_of_range", 11}, {"unimplemented", 12}, {"internal", 13},
		{"unavailable", 14}, {"data_loss", 15}, {"unauthenticated", 16},
		{"  INTERNAL ", 13},
	}
	for _, tc := range connectCases {
		if got := MapConnectCodeToCanonical(tc.code); got != tc.want {
			t.Errorf("MapConnectCodeToCanonical(%q) = %d, want %d", tc.code, got, tc.want)
		}
	}

	httpCases := []struct {
		status int
		want   int
	}{
		{400, 3}, {401, 16}, {403, 7}, {404, 5}, {408, 4}, {409, 10}, {429, 8},
		{499, 1}, {501, 12}, {502, 14}, {503, 14}, {504, 4}, {500, 13}, {599, 13},
		{200, 2}, {302, 2}, {0, 2},
	}
	for _, tc := range httpCases {
		if got := MapHTTPStatusToCanonical(tc.status); got != tc.want {
			t.Errorf("MapHTTPStatusToCanonical(%d) = %d, want %d", tc.status, got, tc.want)
		}
	}
}

func TestExtractUpstreamErrorStatus(t *testing.T) {
	if got := ExtractUpstreamErrorStatus(nil); got != "" {
		t.Fatalf("nil headers = %q, want empty", got)
	}
	if got := ExtractUpstreamErrorStatus(map[string]string{"X-HTTP-Status": " 429 "}); got != "429" {
		t.Fatalf("x-http-status = %q, want 429", got)
	}
	if got := ExtractUpstreamErrorStatus(map[string]string{"x-http-status": "200"}); got != "" {
		t.Fatalf("2xx header should be ignored, got %q", got)
	}
	if got := ExtractUpstreamErrorStatus(map[string]string{":status": "503"}); got != "503" {
		t.Fatalf(":status = %q, want 503", got)
	}
	if got := ExtractUpstreamErrorStatus(map[string]string{"status": "not-a-number"}); got != "" {
		t.Fatalf("non-numeric header = %q, want empty", got)
	}
}

func TestBytesToHexAndRandomHex(t *testing.T) {
	if got := BytesToHex([]byte{0x00, 0x0f, 0xa5, 0xff}); got != "000fa5ff" {
		t.Fatalf("BytesToHex = %q, want 000fa5ff", got)
	}
	hexStr, err := RandomHex(16)
	if err != nil {
		t.Fatalf("RandomHex error: %v", err)
	}
	if len(hexStr) != 32 {
		t.Fatalf("RandomHex len = %d, want 32 (%q)", len(hexStr), hexStr)
	}
	for i := 0; i < len(hexStr); i++ {
		c := hexStr[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Fatalf("RandomHex contains non-hex byte: %q", hexStr)
		}
	}
	if zero, err := RandomHex(0); err != nil || zero != "" {
		t.Fatalf("RandomHex(0) = %q, %v", zero, err)
	}
}

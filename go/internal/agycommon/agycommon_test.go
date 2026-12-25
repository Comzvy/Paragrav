package agycommon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSHA256Vectors(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq", "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1"},
	}
	for _, tc := range cases {
		if got := SHA256Bytes([]byte(tc.in)); got != tc.want {
			t.Fatalf("SHA256Bytes(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}

	tmp := filepath.Join(t.TempDir(), "sha.bin")
	payload := bytes.Repeat([]byte("a"), 300*1024)
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	want := SHA256Bytes(payload)
	if got, err := SHA256File(tmp); err != nil || got != want {
		t.Fatalf("SHA256File = %q, %v; want %s", got, err, want)
	}
	if got, err := SHA256File1M(tmp); err != nil || got != want {
		t.Fatalf("SHA256File1M = %q, %v; want %s", got, err, want)
	}
}

func TestPrefixAndShebangRewrites(t *testing.T) {
	target := []byte("/data/user/0/com.paragrav/files/usr")
	input := []byte("#!/data/data/com.termux/files/usr/bin/bash\nFOO=/data/user/0/com.paragrav.dev/files/usr/lib\n")
	out, changed := RewriteAndroidPrefixes(input, target)
	if !changed {
		t.Fatal("expected rewrite change")
	}
	want := "#!/data/user/0/com.paragrav/files/usr/bin/bash\nFOO=/data/user/0/com.paragrav/files/usr/lib\n"
	if string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
	if _, ch := RewriteAndroidPrefixes(out, target); ch {
		t.Fatal("expected idempotent skip")
	}
	if _, ch := RewriteAndroidPrefixes([]byte("echo hello world\n"), target); ch {
		t.Fatal("expected no change without /data/")
	}

	shebangs := []struct {
		in   string
		want string
		ok   bool
	}{
		{"#!/usr/bin/env bash\n", "#!/data/user/0/com.paragrav/files/usr/bin/bash\n", true},
		{"#!/usr/bin/env -S python3 -u\n", "#!/data/user/0/com.paragrav/files/usr/bin/env -S python3 -u\n", true},
		{"#!/usr/bin/env FOO=1 bash\n", "#!/data/user/0/com.paragrav/files/usr/bin/env FOO=1 bash\n", true},
		{"#!/usr/bin/env /bin/sh\n", "#!/data/user/0/com.paragrav/files/usr/bin/env /bin/sh\n", true},
		{"#!/usr/bin/env   \r\n", "", false},
		{"#!/usr/bin/env\t\n", "", false},
	}
	for _, tc := range shebangs {
		got, ok := RewriteEnvShebang([]byte(tc.in), target)
		if ok != tc.ok || (ok && string(got) != tc.want) {
			t.Fatalf("RewriteEnvShebang(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

type countingReader struct {
	data []byte
	pos  int
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.pos >= len(c.data) {
		return 0, os.ErrClosed
	}
	rem := len(c.data) - c.pos
	n := len(p)
	if n > rem {
		n = rem
	}
	copy(p, c.data[c.pos:c.pos+n])
	c.pos += n
	c.read += n
	return n, nil
}

func TestReadTextBounds(t *testing.T) {
	r := &countingReader{data: []byte("text")}
	if _, ok := ReadTextFromReader(r, MaxTextFileBytes+1); ok {
		t.Fatal("expected oversized rejection")
	}
	if r.read != 0 {
		t.Fatalf("expected 0 bytes read, got %d", r.read)
	}

	elf := bytes.Repeat([]byte("X"), 64*1024)
	copy(elf, "\x7fELF\x02\x01\x01\x00")
	r2 := &countingReader{data: elf}
	if _, ok := ReadTextFromReader(r2, int64(len(elf))); ok {
		t.Fatal("expected binary rejection")
	}
	if r2.read > BinaryProbeBytes {
		t.Fatalf("read %d bytes > %d", r2.read, BinaryProbeBytes)
	}
}

func TestFormatUTCISO8601(t *testing.T) {
	cases := []struct {
		sec  int64
		want string
	}{
		{0, "1970-01-01T00:00:00Z"},
		{1700000000, "2023-11-14T22:13:20Z"},
		{1709210096, "2024-02-29T12:34:56Z"},
		{1740787200, "2025-03-01T00:00:00Z"},
	}
	for _, tc := range cases {
		if got := FormatUTCISO8601(tc.sec); got != tc.want {
			t.Fatalf("FormatUTCISO8601(%d) = %s, want %s", tc.sec, got, tc.want)
		}
	}
}

func TestJSONDepthAndRoundtrip(t *testing.T) {
	okArr := strings.Repeat("[", MaxJSONDepth) + strings.Repeat("]", MaxJSONDepth)
	if _, err := ParseJSON(okArr); err != nil {
		t.Fatalf("depth %d should pass: %v", MaxJSONDepth, err)
	}
	deepArr := strings.Repeat("[", MaxJSONDepth+1) + strings.Repeat("]", MaxJSONDepth+1)
	if _, err := ParseJSON(deepArr); err == nil || !strings.Contains(err.Error(), "nesting depth") {
		t.Fatalf("expected depth error, got %v", err)
	}
	v, err := ParseJSON(`{"b":[1,true,null,"hi\n\"\\"],"a":"\uD83D\uDE80"}`)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if m["a"] != "🚀" {
		t.Fatalf("got %q", m["a"])
	}
	if _, err := ParseJSON("1e999"); err == nil {
		t.Fatal("expected overflow error")
	}
	if _, ok := FiniteInt64(9223372036854775808.0); ok {
		t.Fatal("expected 2^63 rejected")
	}
	if _, ok := FiniteUint64(18446744073709551616.0); ok {
		t.Fatal("expected 2^64 rejected")
	}
}

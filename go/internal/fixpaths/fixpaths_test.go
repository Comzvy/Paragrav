package fixpaths

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseArgsAndRun(t *testing.T) {
	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--version"}, &out, &errBuf); rc != 0 || !strings.Contains(out.String(), Version) {
		t.Fatalf("version failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--bogus"}, &out, &errBuf); rc != 2 || !strings.Contains(errBuf.String(), "unknown option") {
		t.Fatalf("unknown flag: rc=%d err=%q", rc, errBuf.String())
	}

	tmp := t.TempDir()
	script := filepath.Join(tmp, "hello.sh")
	orig := "#!/usr/bin/env bash\necho /data/data/com.termux/files/usr/bin\n"
	if err := os.WriteFile(script, []byte(orig), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREFIX", "/data/user/0/com.paragrav/files/usr")
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"--", tmp}, &out, &errBuf); rc != 0 {
		t.Fatalf("run failed: rc=%d err=%q", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "rewrote 1 file(s)") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
	got, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	want := "#!/data/user/0/com.paragrav/files/usr/bin/bash\necho /data/user/0/com.paragrav/files/usr/bin\n"
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Second run is idempotent.
	out.Reset()
	if rc := Run([]string{tmp}, &out, &errBuf); rc != 0 || !strings.Contains(out.String(), "rewrote 0 file(s)") {
		t.Fatalf("second run: rc=%d out=%q", rc, out.String())
	}
}

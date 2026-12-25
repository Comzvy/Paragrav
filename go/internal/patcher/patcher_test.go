package patcher

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestParseArgs(t *testing.T) {
	cfg, help, ver, err := ParseArgs([]string{"core.bin", "--dry-run", "--skip-gates", "--manifest", "out.json"})
	if err != nil || help || ver {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Target != "core.bin" || !cfg.DryRun || !cfg.SkipGates || cfg.Manifest != "out.json" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if _, h, _, err := ParseArgs([]string{"--help"}); err != nil || !h {
		t.Fatal("expected help")
	}
	if _, _, v, err := ParseArgs([]string{"-V"}); err != nil || !v {
		t.Fatal("expected version")
	}
	if _, _, _, err := ParseArgs([]string{"--unknown"}); err == nil {
		t.Fatal("expected error for unknown flag")
	}
}

func TestEncodeMOVZ(t *testing.T) {
	b, err := EncodeMOVZX0(439)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(b[:]); got != 0xD28036E0 {
		t.Fatalf("got 0x%x, want 0xd28036e0", got)
	}
	b, err = EncodeMOVZX0(48)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(b[:]); got != 0xD2800600 {
		t.Fatalf("got 0x%x, want 0xd2800600", got)
	}
}

func TestSimplePatchModules(t *testing.T) {
	// pty_shell
	buf := []byte("prefix /bin/bash suffix")
	out := applyPTYShell(buf, PatchOptions{})
	if !out.OK || out.Status() != "patched" || !bytes.Contains(buf, []byte("/bin///sh")) {
		t.Fatalf("pty_shell failed: %+v %q", out, buf)
	}
	if out2 := applyPTYShell(buf, PatchOptions{Verify: true}); !out2.OK || out2.Status() != "verified" {
		t.Fatalf("pty_shell verify failed: %+v", out2)
	}

	// resolv_redirect rejects adjacent / . \
	adj := []byte("/prefix//etc/resolv.conf")
	if out := applyResolvRedirect(adj, PatchOptions{}); out.OK {
		t.Fatal("expected adjacent resolv path rejected")
	}
	okRes := []byte("\x00/etc/resolv.conf\x00")
	if out := applyResolvRedirect(okRes, PatchOptions{}); !out.OK || !bytes.Contains(okRes, []byte("etc//resolv.conf")) {
		t.Fatalf("resolv_redirect failed: %+v", out)
	}

	// sigill_handler
	sig := append([]byte(nil), sigillTarget...)
	if out := applySigillHandler(sig, PatchOptions{}); !out.OK || !bytes.Equal(sig, sigillRepl) {
		t.Fatalf("sigill failed: %+v", out)
	}

	// cli_gate (2 occurrences)
	var cli []byte
	for i := 0; i < 2; i++ {
		cli = append(cli, cliRawPrefix...)
		cli = append(cli, 0x00, 0x00, 0x00, 0x37)
		cli = append(cli, cliTail...)
	}
	if out := applyCLIGate(cli, PatchOptions{}); !out.OK || out.Status() != "patched" {
		t.Fatalf("cli_gate failed: %+v", out)
	}
}

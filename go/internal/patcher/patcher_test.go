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

func TestCheckpointCapModule(t *testing.T) {
	buf := append([]byte{0x11, 0x22, 0x33, 0x44}, checkpointCapClean...)
	buf = append(buf, 0x55, 0x66)

	// dry_run leaves bytes unchanged
	if out := applyCheckpointCap(buf, PatchOptions{DryRun: true}); !out.OK || out.Status() != "dry_run" {
		t.Fatalf("checkpoint_cap dry_run failed: %+v", out)
	}
	if !bytes.Equal(buf[4:28], checkpointCapClean) {
		t.Fatalf("dry_run modified buffer")
	}

	// live patch
	if out := applyCheckpointCap(buf, PatchOptions{}); !out.OK || out.Status() != "patched" {
		t.Fatalf("checkpoint_cap patch failed: %+v", out)
	}
	if !bytes.Equal(buf[4:28], checkpointCapRepl) {
		t.Fatalf("checkpoint_cap replacement bytes mismatch: %x", buf[4:28])
	}

	// verify succeeds
	if out := applyCheckpointCap(buf, PatchOptions{Verify: true}); !out.OK || out.Status() != "verified" {
		t.Fatalf("checkpoint_cap verify failed: %+v", out)
	}

	// idempotent re-apply
	if out := applyCheckpointCap(buf, PatchOptions{}); !out.OK || out.Status() != "already_patched" {
		t.Fatalf("checkpoint_cap idempotency failed: %+v", out)
	}

	// missing signature fails closed unless AllowMissing
	missing := []byte("no signature here")
	if out := applyCheckpointCap(missing, PatchOptions{}); out.OK || out.Status() != "missing_signature" {
		t.Fatalf("checkpoint_cap missing signature should fail: %+v", out)
	}
	if out := applyCheckpointCap(missing, PatchOptions{AllowMissing: true}); !out.OK || out.Status() != "skipped_missing" {
		t.Fatalf("checkpoint_cap AllowMissing failed: %+v", out)
	}

	// verify fails on clean/missing
	cleanBuf := append([]byte(nil), checkpointCapClean...)
	if out := applyCheckpointCap(cleanBuf, PatchOptions{Verify: true}); out.OK || out.Status() != "unverified" {
		t.Fatalf("checkpoint_cap verify on clean should fail: %+v", out)
	}
}

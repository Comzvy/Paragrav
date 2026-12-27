package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func buildTarBytes(t *testing.T, write func(tw *tar.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	write(tw)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSecretExclusionPatterns(t *testing.T) {
	excluded := []string{
		".gemini/oauth_token.json",
		".gemini/mcp_config.json",
		".gemini/local_llm_config.json",
		".gemini/agy-google-accounts.json",
		".gemini/keys/server.pem",
		".gemini/id_ed25519",
		".bash_history",
	}
	for _, p := range excluded {
		if !isExcludedBySecretPattern(p) {
			t.Fatalf("expected %q excluded", p)
		}
	}
	allowed := []string{
		".gemini/antigravity-app/brain/conv/notes.md",
		".bashrc",
		"backup_meta/metadata.json",
		".gemini/tokenizer.json",
		".gemini/notes-about-tokens.md",
	}
	for _, p := range allowed {
		if isExcludedBySecretPattern(p) {
			t.Fatalf("expected %q allowed", p)
		}
	}
	if !isExcludedBySecretPattern(".gemini/API_KEY.json") {
		t.Fatal("expected case-insensitive API_KEY exclusion")
	}
	if !isExcludedBySecretPattern(".gemini/OAuth_Token.json") {
		t.Fatal("expected mixed-case oauth token exclusion")
	}
}

func TestBackupRestoreAndTarSecurity(t *testing.T) {
	home := t.TempDir()
	geminiDir := filepath.Join(home, ".gemini", "brain")
	if err := os.MkdirAll(geminiDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(geminiDir, "note.txt"), []byte("hello"), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".gemini", "mcp_config.json"), []byte("secret"), 0o600)

	archive := filepath.Join(t.TempDir(), "test.tar.gz")
	if _, err := createTarGz(archive, home, []string{".gemini"}, true, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateTarGzFileForHome(f, home); err != nil {
		t.Fatalf("expected valid archive, got %v", err)
	}
	_, _ = f.Seek(0, 0)
	dst := t.TempDir()
	if err := extractTarGzFromFile(f, dst); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	if data, err := os.ReadFile(filepath.Join(dst, ".gemini", "brain", "note.txt")); err != nil || string(data) != "hello" {
		t.Fatalf("missing restored note: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".gemini", "mcp_config.json")); !os.IsNotExist(err) {
		t.Fatal("secret file mcp_config.json should have been excluded")
	}

	// Reject traversal.
	evil := buildTarBytes(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "../escape", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644})
		_, _ = tw.Write([]byte("x"))
	})
	if err := validateTarStreamWithRoot(bytes.NewReader(evil), filepath.Join(home, ".gemini")); err == nil {
		t.Fatal("expected traversal rejection")
	}

	// Reject hardlink.
	hl := buildTarBytes(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: ".gemini/h", Linkname: ".gemini/t", Typeflag: tar.TypeLink, Mode: 0o644})
	})
	if err := validateTarStreamWithRoot(bytes.NewReader(hl), filepath.Join(home, ".gemini")); err == nil {
		t.Fatal("expected hardlink rejection")
	}

	// Reject top-level path outside allowlist.
	badTop := buildTarBytes(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "usr/bin/evil", Typeflag: tar.TypeReg, Size: 1, Mode: 0o755})
		_, _ = tw.Write([]byte("x"))
	})
	if err := validateTarStreamWithRoot(bytes.NewReader(badTop), filepath.Join(home, ".gemini")); err == nil {
		t.Fatal("expected top-level allowlist rejection")
	}

	// Allow absolute symlink strictly inside <home>/.gemini/.
	goodSym := buildTarBytes(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{
			Name:     ".gemini/skills/link",
			Linkname: filepath.Join(home, ".gemini", "config", "target"),
			Typeflag: tar.TypeSymlink,
			Mode:     0o777,
		})
	})
	if err := validateTarStreamWithRoot(bytes.NewReader(goodSym), filepath.Join(home, ".gemini")); err != nil {
		t.Fatalf("expected in-gemini symlink allowed: %v", err)
	}
}

func TestBackupSkipsUnsupportedEntriesAndValidates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file types")
	}
	home := t.TempDir()
	gemini := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(filepath.Join(gemini, "brain"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemini, "brain", "note.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/sdcard/Projects", filepath.Join(gemini, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/../a/f", filepath.Join(gemini, "dotdot")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(gemini, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "skip.tar.gz")
	var warn bytes.Buffer
	skipped, err := createTarGz(archive, home, []string{".gemini"}, true, &warn)
	if err != nil {
		t.Fatalf("backup should succeed after skipping unsupported entries: %v", err)
	}
	if len(skipped) < 3 {
		t.Fatalf("expected skipped symlink/fifo entries, got %v warn=%q", skipped, warn.String())
	}
	if !strings.Contains(warn.String(), "[WARNING]") {
		t.Fatalf("expected skip warnings, got %q", warn.String())
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := validateTarGzFileForHome(f, home); err != nil {
		t.Fatalf("created archive must pass restore validation: %v", err)
	}
}

func TestRestoreRequiresExplicitSharedPathAndSkipsShellStartup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", filepath.Join(home, "usr"))
	gemini := filepath.Join(home, ".gemini", "brain")
	if err := os.MkdirAll(gemini, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gemini, "note.txt"), []byte("from-backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("echo pwned\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	backupRoot := filepath.Join(home, backupDirName)
	if err := os.MkdirAll(backupRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(backupRoot, "latest.tar.gz")
	if _, err := createTarGz(archive, home, []string{".gemini", ".bashrc"}, true, nil); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(gemini, "note.txt"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("keep-me\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"restore"}, &out, &errBuf); rc != 0 {
		t.Fatalf("private restore failed: rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}
	got, err := os.ReadFile(filepath.Join(gemini, "note.txt"))
	if err != nil || string(got) != "from-backup" {
		t.Fatalf("expected restored note, got %q %v", got, err)
	}
	bashrc, err := os.ReadFile(filepath.Join(home, ".bashrc"))
	if err != nil || string(bashrc) != "keep-me\n" {
		t.Fatalf("shell startup file should be skipped by default, got %q %v", bashrc, err)
	}
	if !strings.Contains(out.String(), "Archive preview:") {
		t.Fatalf("expected restore preview, got %q", out.String())
	}
	if err := os.WriteFile(filepath.Join(gemini, "note.txt"), []byte("changed-again"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"restore"}, &out, &errBuf); rc != 0 {
		t.Fatalf("second private restore failed: rc=%d err=%q", rc, errBuf.String())
	}
	got, err = os.ReadFile(filepath.Join(gemini, "note.txt"))
	if err != nil || string(got) != "from-backup" {
		t.Fatalf("latest pointer must still restore the original backup, got %q %v", got, err)
	}

	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"restore"}, &out, &errBuf); rc == 0 {
		t.Fatal("restore without a private backup must not silently use shared storage")
	}
	if !strings.Contains(errBuf.String(), "explicit archive path") {
		t.Fatalf("expected explicit-path error, got %q", errBuf.String())
	}
}

func TestRestoreSkipsUnsafeLegacySymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", filepath.Join(home, "usr"))
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}

	var raw bytes.Buffer
	gzw := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gzw)
	body := []byte("ok")
	_ = tw.WriteHeader(&tar.Header{Name: ".gemini/note.txt", Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o600})
	_, _ = tw.Write(body)
	_ = tw.WriteHeader(&tar.Header{Name: ".gemini/bad", Linkname: "/sdcard/Projects", Typeflag: tar.TypeSymlink, Mode: 0o777})
	_ = tw.Close()
	_ = gzw.Close()

	archive := filepath.Join(t.TempDir(), "legacy.tar.gz")
	if err := os.WriteFile(archive, raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if rc := Run([]string{"restore", archive}, &out, &errBuf); rc != 0 {
		t.Fatalf("legacy archive with unsafe symlink should restore remaining files: rc=%d err=%q", rc, errBuf.String())
	}
	if _, err := os.Lstat(filepath.Join(home, ".gemini", "bad")); !os.IsNotExist(err) {
		t.Fatal("unsafe symlink should not be restored")
	}
	got, err := os.ReadFile(filepath.Join(home, ".gemini", "note.txt"))
	if err != nil || string(got) != "ok" {
		t.Fatalf("expected remaining file restored, got %q %v", got, err)
	}
}

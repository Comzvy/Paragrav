package upgrade

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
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
	}
	for _, p := range allowed {
		if isExcludedBySecretPattern(p) {
			t.Fatalf("expected %q allowed", p)
		}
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
	if err := createTarGz(archive, home, []string{".gemini"}, true); err != nil {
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

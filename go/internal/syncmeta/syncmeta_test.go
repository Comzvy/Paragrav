package syncmeta

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncMetaUpdateAndCheck(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "config"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "site"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "config", "app.env"), []byte("APP_VERSION_NAME=1.2.3\nAPP_VERSION_CODE=42\nCORE_VERSION=2.45.0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "config", "upstream.lock.json"), []byte(`{"core_version":"2.45.0","build_id":"abc123"}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "RELEASE_NOTES.md"), []byte("## v1.2.3\n- **Feature A:** Details here.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "site", "index.html"), []byte(`<span data-release-version>v0.0.1</span><span data-core-version>v0.0.2</span>`), 0o644)

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--root", root, "--check"}, &out, &errBuf); rc != 1 {
		t.Fatalf("expected out of sync rc=1, got %d (%s)", rc, out.String())
	}
	out.Reset()
	if rc := Run([]string{"--root", root}, &out, &errBuf); rc != 0 {
		t.Fatalf("sync failed: rc=%d err=%s", rc, errBuf.String())
	}
	html, _ := os.ReadFile(filepath.Join(root, "site", "index.html"))
	if !strings.Contains(string(html), "v1.2.3") || !strings.Contains(string(html), "v2.45.0") {
		t.Fatalf("unexpected html: %s", html)
	}
	out.Reset()
	if rc := Run([]string{"--root", root, "--check"}, &out, &errBuf); rc != 0 {
		t.Fatalf("expected in-sync rc=0, got %d (%s)", rc, out.String())
	}
}

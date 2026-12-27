package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareRuntimeRefusesUnsafeDestination(t *testing.T) {
	tmp := t.TempDir()
	unsafeDir := filepath.Join(tmp, "user-docs")
	if err := os.MkdirAll(unsafeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(unsafeDir, "notes.txt")
	if err := os.WriteFile(keep, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	err := PrepareRuntime(PrepareOptions{DestRuntimeDir: unsafeDir, ProjectRoot: tmp}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "not an empty folder or a marked runtime directory") {
		t.Fatalf("expected unsafe dest to be refused, got %v", err)
	}
	got, readErr := os.ReadFile(keep)
	if readErr != nil || string(got) != "keep me" {
		t.Fatalf("unsafe dest was modified: %v %q", readErr, got)
	}
}

func TestReplaceRuntimeDestAllowsEmptyAndMarkedRuntime(t *testing.T) {
	tmp := t.TempDir()

	missing := filepath.Join(tmp, "missing-runtime")
	if err := replaceRuntimeDest(missing); err != nil {
		t.Fatalf("missing dest should be allowed: %v", err)
	}

	empty := filepath.Join(tmp, "empty-runtime")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceRuntimeDest(empty); err != nil {
		t.Fatalf("empty dest should be allowed: %v", err)
	}
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Fatal("empty dest should be cleared")
	}

	marked := filepath.Join(tmp, "marked-runtime")
	if err := os.MkdirAll(filepath.Join(marked, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"schema":1,"files":{"bin/language_server":"abc"},"generated_at":"2026-01-01T00:00:00Z"}`)
	if err := os.WriteFile(filepath.Join(marked, "manifest.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(marked, "bin", "language_server"), []byte("core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceRuntimeDest(marked); err != nil {
		t.Fatalf("marked runtime dest should be replaceable: %v", err)
	}
	if _, err := os.Stat(marked); !os.IsNotExist(err) {
		t.Fatal("marked runtime dest should be cleared")
	}

	fileDest := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(fileDest, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := assertReplaceableRuntimeDest(fileDest); err == nil {
		t.Fatal("expected file destination to be refused")
	}

	if err := assertReplaceableRuntimeDest("/"); err == nil {
		t.Fatal("expected filesystem root to be refused")
	}
}

func TestPrepareCLIReportsUnsafeDestination(t *testing.T) {
	tmp := t.TempDir()
	dest := filepath.Join(tmp, "project")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "README.md"), []byte("src"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"prepare", dest}, &out, &errOut); code == 0 {
		t.Fatal("expected prepare of a non-runtime directory to fail")
	}
	if _, err := os.Stat(filepath.Join(dest, "README.md")); err != nil {
		t.Fatal("prepare deleted a non-runtime destination")
	}
}

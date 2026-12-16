package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCLIFlagRejectionAndHelp(t *testing.T) {
	if code := run([]string{"--help"}); code != 0 {
		t.Fatalf("expected --help exit 0, got %d", code)
	}
	if code := run([]string{"help"}); code != 0 {
		t.Fatalf("expected help exit 0, got %d", code)
	}
	if code := run([]string{"apk", "--help"}); code != 0 {
		t.Fatalf("expected apk --help exit 0, got %d", code)
	}

	badCases := [][]string{
		{"--bogus-flag"},
		{"apk", "--bogus-flag"},
		{"--out"},
		{"--prefix"},
		{"apk", "--out"},
		{"apk", "--prefix"},
		{"unknown-subcmd"},
		{"align"},
		{"sign"},
		{"verify"},
		{"web", "bogus"},
	}
	for _, args := range badCases {
		if code := run(args); code != 2 {
			t.Errorf("run(%v) = %d, want exit code 2", args, code)
		}
	}
}

func TestCLIConfigSubcommand(t *testing.T) {
	tmp := t.TempDir()
	_ = os.MkdirAll(filepath.Join(tmp, "config"), 0o755)
	_ = os.MkdirAll(filepath.Join(tmp, "app", "src", "main"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "config", "app.env"), []byte("PKG=com.paragrav\nAPP_VERSION_NAME=2.41.1\nAPP_VERSION_CODE=50\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "app", "src", "main", "AndroidManifest.xml"), []byte(`<manifest package="com.paragrav" android:versionCode="1" android:versionName="1.0"><application /></manifest>`), 0o644)

	buildDir := filepath.Join(tmp, "out_build")
	if code := run([]string{"config", "--project-root", tmp, buildDir}); code != 0 {
		t.Fatalf("config subcommand failed with code %d", code)
	}
	if _, err := os.Stat(filepath.Join(buildDir, "gen", "com", "paragrav", "BuildConfig.java")); err != nil {
		t.Fatalf("BuildConfig.java missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(buildDir, "res", "values", "gen.xml")); err != nil {
		t.Fatalf("gen.xml missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(buildDir, "AndroidManifest.xml")); err != nil {
		t.Fatalf("AndroidManifest.xml missing: %v", err)
	}
}

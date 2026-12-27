package notify

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestShellQuoteAndBuilders(t *testing.T) {
	if got := shellQuote("a'b"); got != `'a'\''b'` {
		t.Fatalf("got %q", got)
	}
	if got := buildCancelCmd("tag; $(id)"); got != "cmd notification cancel 'tag; $(id)'" {
		t.Fatalf("got %q", got)
	}
	wantPost := "cmd notification post -S bigtext -t 'T'\\''1' 'tag$(id)' 'msg`id`'"
	if got := buildPostCmd("T'1", "tag$(id)", "msg`id`", ""); got != wantPost {
		t.Fatalf("got %q, want %q", got, wantPost)
	}
	wantIcon := "cmd notification post -S bigtext -I 'file:///data/local/tmp/.agy_notify_shell/agy_logo.png' -t 'Title' 'tag1' 'body'"
	if got := buildPostCmd("Title", "tag1", "body", logoCacheFile); got != wantIcon {
		t.Fatalf("got %q, want %q", got, wantIcon)
	}
}

func TestParseCancelTag(t *testing.T) {
	ok := []struct {
		args []string
		want string
	}{
		{[]string{"task_123"}, "task_123"},
		{[]string{"-t", "Build Finished"}, "Build Finished"},
		{[]string{"--tag", "post_456"}, "post_456"},
		{[]string{"--tag=post_789"}, "post_789"},
	}
	for _, tc := range ok {
		got, err := parseCancelTag(tc.args)
		if err != nil || got != tc.want {
			t.Fatalf("parseCancelTag(%v) = (%q, %v), want %q", tc.args, got, err, tc.want)
		}
	}
	bad := [][]string{
		{},
		{"-t"},
		{"-t", ""},
		{"--tag="},
		{"--unknown", "x"},
		{"a", "b"},
	}
	for _, args := range bad {
		if _, err := parseCancelTag(args); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
}

func TestStageLogoSecurity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell test")
	}
	root := t.TempDir()
	pwn := filepath.Join(root, "pwned")
	src := filepath.Join(root, "logo 'q' $(touch pwned) `touch pwned` \";.png")
	if err := os.WriteFile(src, []byte("PNG_BYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(root, "cache_dir")
	cacheFile := filepath.Join(cacheDir, "agy_logo.png")
	cmd := exec.Command("sh", "-c", buildStageLogoCmd(src, cacheDir, cacheFile))
	cmd.Dir = root
	if err := cmd.Run(); err != nil {
		t.Fatalf("stage failed: %v", err)
	}
	if _, err := os.Stat(pwn); !os.IsNotExist(err) {
		t.Fatal("command injection occurred")
	}
	data, err := os.ReadFile(cacheFile)
	if err != nil || string(data) != "PNG_BYTES" {
		t.Fatalf("unexpected staged content: %q %v", data, err)
	}

	// Reject symlink cache directory.
	symRoot := t.TempDir()
	victimDir := filepath.Join(symRoot, "victim_dir")
	_ = os.Mkdir(victimDir, 0o700)
	symCache := filepath.Join(symRoot, "cache_dir")
	if err := os.Symlink(victimDir, symCache); err != nil {
		t.Fatal(err)
	}
	src2 := filepath.Join(symRoot, "src.png")
	_ = os.WriteFile(src2, []byte("PNG_BYTES"), 0o644)
	if err := exec.Command("sh", "-c", buildStageLogoCmd(src2, symCache, filepath.Join(symCache, "agy_logo.png"))).Run(); err == nil {
		t.Fatal("expected symlink cache dir rejection")
	}
}

func TestPostFailsWhenNoNotifierAvailable(t *testing.T) {
	t.Setenv("PREFIX", t.TempDir())
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"post", "-t", "Title", "-m", "Body"}, &stdout, &stderr)
	if rc == 0 {
		t.Fatalf("expected non-zero exit when every post method failed, stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

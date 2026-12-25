package main

import (
	"bytes"
	"strings"
	"testing"
)

func runDispatch(argv0 string, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := dispatch(argv0, args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestHelpAndEmptyArgs(t *testing.T) {
	cases := [][]string{
		nil,
		{"help"},
		{"-h"},
		{"--help"},
	}
	for _, args := range cases {
		code, out, errOut := runDispatch("agy-svc", args...)
		if code != 0 {
			t.Fatalf("args=%v: got exit code %d, want 0 (stderr=%q)", args, code, errOut)
		}
		for _, svc := range canonicalServices {
			if !strings.Contains(out, svc) {
				t.Errorf("args=%v: usage missing service %q: %s", args, svc, out)
			}
		}
	}
}

func TestListServices(t *testing.T) {
	code, out, errOut := runDispatch("agy-svc", "list")
	if code != 0 {
		t.Fatalf("list: got exit code %d, want 0 (stderr=%q)", code, errOut)
	}
	got := strings.Fields(out)
	if len(got) != len(canonicalServices) {
		t.Fatalf("list: got %v, want %v", got, canonicalServices)
	}
	for i, want := range canonicalServices {
		if got[i] != want {
			t.Errorf("list[%d]: got %q, want %q", i, got[i], want)
		}
	}
}

func TestUnknownService(t *testing.T) {
	code, _, errOut := runDispatch("agy-svc", "does-not-exist")
	if code != 2 {
		t.Fatalf("unknown: got exit code %d, want 2", code)
	}
	if !strings.Contains(errOut, "does-not-exist") {
		t.Errorf("unknown: expected service name in stderr, got %q", errOut)
	}
}

func TestExplicitSubcommandHelp(t *testing.T) {
	cases := []struct {
		sub    string
		help   string
		expect string
	}{
		{"byok", "help", "agy-byok-proxy"},
		{"env", "help", "agy-env"},
		{"pkg", "help", "pkg"},
		{"bus", "help", "agy-bus"},
		{"runner", "help", "agy-runner"},
	}
	for _, tc := range cases {
		code, out, errOut := runDispatch("agy-svc", tc.sub, tc.help)
		if code != 0 {
			t.Fatalf("%s %s: got exit code %d, want 0 (stdout=%q stderr=%q)", tc.sub, tc.help, code, out, errOut)
		}
		combined := out + errOut
		if strings.TrimSpace(combined) == "" {
			t.Fatalf("%s %s: expected non-empty help output", tc.sub, tc.help)
		}
		if strings.Contains(combined, "agy-svc -- Paragrav unified multicall") {
			t.Fatalf("%s %s: unexpectedly fell back to agy-svc usage: %q", tc.sub, tc.help, combined)
		}
		if !strings.Contains(strings.ToLower(combined), strings.ToLower(tc.expect)) {
			t.Errorf("%s %s: expected output to contain %q, got %q", tc.sub, tc.help, tc.expect, combined)
		}
	}
}

func TestArgv0DispatchAndExeStripping(t *testing.T) {
	cases := []struct {
		argv0  string
		args   []string
		expect string
	}{
		{"/usr/bin/agy-byok-proxy.exe", []string{"help"}, "agy-byok-proxy"},
		{"/usr/bin/agy-env", []string{"help"}, "agy-env"},
		{"/usr/bin/agy-system", []string{"--help"}, "system"},
		{"/usr/bin/agy-logs", []string{"--help"}, "logs"},
		{"/usr/bin/pkg", []string{"help"}, "pkg"},
		{"/usr/bin/agy-bus", []string{"help"}, "agy-bus"},
		{"/usr/bin/agy-runner", []string{"help"}, "agy-runner"},
	}
	for _, tc := range cases {
		code, out, errOut := runDispatch(tc.argv0, tc.args...)
		if code != 0 {
			t.Fatalf("argv0=%q args=%v: got exit code %d, want 0 (stdout=%q stderr=%q)", tc.argv0, tc.args, code, out, errOut)
		}
		combined := out + errOut
		if strings.Contains(combined, "agy-svc -- Paragrav unified multicall") {
			t.Fatalf("argv0=%q args=%v: unexpectedly fell back to agy-svc usage: %q", tc.argv0, tc.args, combined)
		}
		if !strings.Contains(strings.ToLower(combined), strings.ToLower(tc.expect)) {
			t.Errorf("argv0=%q args=%v: expected output to contain %q, got %q", tc.argv0, tc.args, tc.expect, combined)
		}
	}
}

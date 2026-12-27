package byok

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCLIArgParsingPortValidationAndHiddenPrompt(t *testing.T) {
	if _, err := ParseCLIArgs([]string{"start", "--unknown-flag"}); err == nil {
		t.Fatalf("expected error for --unknown-flag")
	}
	if _, err := ParseCLIArgs([]string{"start", "--bogus=1"}); err == nil {
		t.Fatalf("expected error for --bogus=1")
	}
	if _, err := ParseCLIArgs([]string{"start", "-z"}); err == nil {
		t.Fatalf("expected error for -z")
	}

	parsed, err := ParseCLIArgs([]string{"import", "--enable=true", "--json=false", "--plain=1", "-"})
	if err != nil {
		t.Fatalf("ParseCLIArgs failed: %v", err)
	}
	if !parsed.BoolFlag("enable") || parsed.BoolFlag("json") || !parsed.BoolFlag("plain") {
		t.Fatalf("unexpected bool flags: %+v", parsed.BoolFlags)
	}
	if len(parsed.Positionals) != 2 || parsed.Positionals[0] != "import" || parsed.Positionals[1] != "-" {
		t.Fatalf("unexpected positionals: %+v", parsed.Positionals)
	}

	// Dash-prefixed passphrase accepted as value
	dashParsed, err := ParseCLIArgs([]string{"import", "bundle.json", "--passphrase", "-dash-pass-2026"})
	if err != nil {
		t.Fatalf("dash passphrase parse failed: %v", err)
	}
	if v, ok := dashParsed.ValueFlag("passphrase"); !ok || v != "-dash-pass-2026" {
		t.Fatalf("dash passphrase = (%q, %v)", v, ok)
	}

	// Launch `--` extra args captured in DashArgs
	launchParsed, err := ParseCLIArgs([]string{"launch", "--port", "45269", "--", "--flag1", "val1"})
	if err != nil {
		t.Fatalf("launch parse failed: %v", err)
	}
	if len(launchParsed.DashArgs) != 2 || launchParsed.DashArgs[0] != "--flag1" {
		t.Fatalf("unexpected DashArgs: %+v", launchParsed.DashArgs)
	}

	// Strict port validation
	if p, err := ParseStrictPort("45269"); err != nil || p != 45269 {
		t.Fatalf("ParseStrictPort(45269) = (%d, %v)", p, err)
	}
	if p, err := ParseStrictPort("0"); err != nil || p != 0 {
		t.Fatalf("ParseStrictPort(0) = (%d, %v)", p, err)
	}
	for _, bad := range []string{"45269abc", "70000", "-1", ""} {
		if _, err := ParseStrictPort(bad); err == nil {
			t.Fatalf("ParseStrictPort(%q) should fail", bad)
		}
	}

	// Hidden prompt state machine
	st := &HiddenPromptState{EscState: "none"}
	if r := ProcessHiddenPromptChunk(st, "ab\x1b[A\x1b[3~c\x7fd"); r.Action != "continue" || st.Buf != "abd" {
		t.Fatalf("hidden prompt chunk mismatch: res=%+v buf=%q", r, st.Buf)
	}
	if r := ProcessHiddenPromptChunk(st, "\r"); r.Action != "submit" || r.Value != "abd" {
		t.Fatalf("hidden prompt submit mismatch: %+v", r)
	}
	if r := ProcessHiddenPromptChunk(&HiddenPromptState{Buf: "x"}, "\x04"); r.Action != "cancel" {
		t.Fatalf("Ctrl-D should cancel: %+v", r)
	}
	if r := ProcessHiddenPromptChunk(&HiddenPromptState{Buf: "x"}, "\x03"); r.Action != "cancel" {
		t.Fatalf("Ctrl-C should cancel: %+v", r)
	}
}

func TestCLIImportModelsExportAndRemoteMode(t *testing.T) {
	tmpDir := t.TempDir()
	cfgDest := filepath.Join(tmpDir, "desktop-config.json")
	inBundlePath := filepath.Join(tmpDir, "android-export.json")
	reExportPath := filepath.Join(tmpDir, "re-export.json")
	plainExportPath := filepath.Join(tmpDir, "plain-export.json")
	pidPath := filepath.Join(tmpDir, "remote.pid")

	encBundle, err := EncryptBundle(EncryptBundleOptions{
		Config: map[string]any{
			"schemaVersion":   2,
			"enabled":         true,
			"activeProfileId": "p_cli",
			"profiles": []any{
				map[string]any{
					"id":           "p_cli",
					"name":         "CLI OpenAI",
					"providerId":   "openai",
					"apiKey":       "sk-cli-secret-do-not-print",
					"baseUrl":      "https://api.openai.com/v1",
					"wireProtocol": "openai",
					"enabled":      true,
					"models":       []any{map[string]any{"modelId": "gpt-4.1", "displayName": "GPT-4.1", "enabled": true}},
				},
			},
		},
		SlotMap:    map[string]int{"agy-byok::auto::gpt-4.1": 1542},
		Passphrase: "cli-test-password",
		Iterations: MinPBKDF2Iterations,
	})
	if err != nil {
		t.Fatalf("EncryptBundle: %v", err)
	}
	rawBundle, _ := json.Marshal(encBundle)
	if err := os.WriteFile(inBundlePath, rawBundle, 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}

	// 1. import with AGY_BYOK_PASSPHRASE
	var outBuf, errBuf bytes.Buffer
	env := CLIEnv{
		Stdout: &outBuf,
		Stderr: &errBuf,
		Getenv: func(k string) string {
			if k == "AGY_BYOK_PASSPHRASE" {
				return "cli-test-password"
			}
			return ""
		},
	}
	if err := RunCLI(context.Background(), []string{"import", inBundlePath, "--config", cfgDest}, env); err != nil {
		t.Fatalf("CLI import failed: %v", err)
	}
	if !strings.Contains(outBuf.String(), "Imported BYOK bundle successfully!") || strings.Contains(outBuf.String(), "sk-cli-secret-do-not-print") {
		t.Fatalf("unexpected import output: %s", outBuf.String())
	}

	// 2. models --json
	outBuf.Reset()
	errBuf.Reset()
	if err := RunCLI(context.Background(), []string{"models", "--config", cfgDest, "--json"}, env); err != nil {
		t.Fatalf("CLI models failed: %v", err)
	}
	if strings.Contains(outBuf.String(), "sk-cli-secret-do-not-print") {
		t.Fatalf("models --json leaked API key")
	}
	var modelsJSON map[string]any
	if err := json.Unmarshal(outBuf.Bytes(), &modelsJSON); err != nil {
		t.Fatalf("models --json invalid JSON: %v", err)
	}
	if modelsJSON["count"].(float64) != 1 {
		t.Fatalf("expected 1 model, got %v", modelsJSON["count"])
	}

	// 3. export encrypted & export --plain before positional path
	outBuf.Reset()
	errBuf.Reset()
	if err := RunCLI(context.Background(), []string{"export", reExportPath, "--config", cfgDest, "--passphrase", "re-export-pass"}, env); err != nil {
		t.Fatalf("CLI export encrypted failed: %v", err)
	}
	if !strings.Contains(errBuf.String(), "Warning: --passphrase exposes secrets") {
		t.Fatalf("expected passphrase exposure warning on stderr")
	}
	reRaw, _ := os.ReadFile(reExportPath)
	reImp, err := ParseImportInput(string(reRaw), "re-export-pass")
	if err != nil || ExtractSpecs(reImp.Config)[0].APIKey != "sk-cli-secret-do-not-print" {
		t.Fatalf("re-export decrypt mismatch: %v", err)
	}

	outBuf.Reset()
	errBuf.Reset()
	if err := RunCLI(context.Background(), []string{"export", "--plain", plainExportPath, "--config", cfgDest}, env); err != nil {
		t.Fatalf("CLI export --plain failed: %v", err)
	}
	plainRaw, _ := os.ReadFile(plainExportPath)
	plainImp, err := ParseImportInput(string(plainRaw), "")
	if err != nil || plainImp.Encrypted || plainImp.SlotMap["agy-byok::auto::gpt-4.1"] != 1542 {
		t.Fatalf("plain export mismatch: %+v err=%v", plainImp, err)
	}

	// 4. Flag-only remote mode (`--host --port 0 --config --pid-file`): emits startup JSON, writes/removes PID file
	outBuf.Reset()
	errBuf.Reset()
	remoteCtx, cancelRemote := context.WithCancel(context.Background())
	startedCh := make(chan struct{})
	remoteEnv := CLIEnv{
		Stdout: &outBuf,
		Stderr: &errBuf,
		Getenv: func(string) string { return "" },
		WaitForSignal: func(ctx context.Context) os.Signal {
			close(startedCh)
			<-ctx.Done()
			return os.Interrupt
		},
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- RunCLI(remoteCtx, []string{"--host", "127.0.0.1", "--port", "0", "--config", cfgDest, "--pid-file", pidPath}, remoteEnv)
	}()

	select {
	case <-startedCh:
	case <-time.After(5 * time.Second):
		cancelRemote()
		t.Fatalf("remote proxy did not start in time")
	}

	// Verify startup JSON on stdout, live /health with ServiceRemote, and PID file presence
	var startup RemoteStartupInfo
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &startup); err != nil {
		cancelRemote()
		t.Fatalf("invalid remote startup JSON %q: %v", outBuf.String(), err)
	}
	if !startup.OK || startup.Service != ServiceRemote || startup.Port <= 0 || startup.PID != os.Getpid() {
		cancelRemote()
		t.Fatalf("unexpected remote startup JSON: %+v", startup)
	}
	if _, err := os.Stat(pidPath); err != nil {
		cancelRemote()
		t.Fatalf("PID file missing while remote proxy running: %v", err)
	}
	token, tokErr := ReadAuthTokenFile(AuthTokenPathForConfig(cfgDest))
	if tokErr != nil {
		cancelRemote()
		t.Fatalf("read remote auth token: %v", tokErr)
	}
	hr, ok := CheckProxyHealth(startup.HealthURL, ServiceRemote, token)
	if !ok || hr.ModelCount != 1 || hr.ConfigHash == "" {
		cancelRemote()
		t.Fatalf("remote /health check failed: ok=%v hr=%+v", ok, hr)
	}

	cancelRemote()
	if err := <-doneCh; err != nil {
		t.Fatalf("remote CLI returned error: %v", err)
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("own PID file should have been removed on shutdown")
	}

	// 5. Launch validates port range 1..65535 and warns on --config mismatch when reusing healthy proxy
	if err := RunCLI(context.Background(), []string{"launch", "--port", "0"}, env); err == nil || !strings.Contains(err.Error(), "Invalid port") {
		t.Fatalf("launch --port 0 should fail, got %v", err)
	}
	cfgA := filepath.Join(tmpDir, "a.json")
	cfgB := filepath.Join(tmpDir, "b.json")
	_, _ = SaveStoredState(cfgA, map[string]any{"schemaVersion": 2, "enabled": false, "profiles": []any{}}, map[string]int{})
	_, _ = SaveStoredState(cfgB, map[string]any{"schemaVersion": 2, "enabled": false, "profiles": []any{}}, map[string]int{})
	runningProxy, err := NewHybridProxyServer(ServerOptions{
		Host:        "127.0.0.1",
		Port:        0,
		ServiceName: ServiceDesktop,
		ConfigPath:  cfgA,
		Logger:      &silentLogger{},
	})
	if err != nil {
		t.Fatalf("NewHybridProxyServer for launch reuse: %v", err)
	}
	rInfo, err := runningProxy.Start()
	if err != nil {
		t.Fatalf("Start for launch reuse: %v", err)
	}
	defer runningProxy.Stop(250 * time.Millisecond)
	if err := WriteAuthTokenFile(AuthTokenPathForConfig(cfgA), runningProxy.AuthToken()); err != nil {
		t.Fatalf("write reuse token: %v", err)
	}

	outBuf.Reset()
	errBuf.Reset()
	launchEnv := CLIEnv{
		Stdout:    &outBuf,
		Stderr:    &errBuf,
		Getenv:    func(string) string { return "" },
		DetectApp: func(string) (string, bool) { return "", false },
	}
	if err := RunCLI(context.Background(), []string{"launch", "--port", strconv.Itoa(rInfo.Port), "--config", cfgB}, launchEnv); err != nil {
		t.Fatalf("launch reuse failed: %v", err)
	}
	if !strings.Contains(outBuf.String(), "Reusing already-running healthy proxy") {
		t.Fatalf("expected reuse notice on stdout, got %s", outBuf.String())
	}
	if !strings.Contains(errBuf.String(), "not requested --config") {
		t.Fatalf("expected config mismatch warning on stderr, got %s", errBuf.String())
	}

	// 6. Oversized > 2 MiB stdin import rejected
	oversizedEnv := CLIEnv{
		Stdin:  bytes.NewReader(bytes.Repeat([]byte(" "), MaxBundleBytes+128)),
		Stdout: &outBuf,
		Stderr: &errBuf,
		Getenv: func(string) string { return "" },
	}
	if err := RunCLI(context.Background(), []string{"import", "-"}, oversizedEnv); err == nil || !strings.Contains(strings.ToLower(err.Error()), "maximum allowed size") {
		t.Fatalf("expected max size error for oversized stdin, got %v", err)
	}

	// 7. DetectDesktopApp prefers PARAGRAV_DESKTOP_BIN and falls back to ANTIGRAVITY_DESKTOP_BIN
	t.Setenv("PARAGRAV_DESKTOP_BIN", "/opt/Paragrav/paragrav")
	t.Setenv("ANTIGRAVITY_DESKTOP_BIN", "/opt/Antigravity/antigravity")
	if got, ok := DetectDesktopApp(""); !ok || got != "/opt/Paragrav/paragrav" {
		t.Fatalf("DetectDesktopApp should prefer PARAGRAV_DESKTOP_BIN, got (%q, %v)", got, ok)
	}
	t.Setenv("PARAGRAV_DESKTOP_BIN", "")
	if got, ok := DetectDesktopApp(""); !ok || got != "/opt/Antigravity/antigravity" {
		t.Fatalf("DetectDesktopApp should fall back to ANTIGRAVITY_DESKTOP_BIN, got (%q, %v)", got, ok)
	}
}

func TestLauncherHardeningNilGuardsDirectoryImportHostAndEnvOverride(t *testing.T) {
	// ProcessHiddenPromptChunk nil state guard
	if res := ProcessHiddenPromptChunk(nil, "abc\n"); res.Action != "submit" || res.Value != "abc" {
		t.Fatalf("ProcessHiddenPromptChunk(nil) unexpected: %+v", res)
	}

	// RunCLI nil context guard
	var out, errOut bytes.Buffer
	if err := RunCLI(nil, []string{"--version"}, CLIEnv{Stdout: &out, Stderr: &errOut}); err != nil {
		t.Fatalf("RunCLI(nil, --version) failed: %v", err)
	}

	// CheckProxyHealth rejects non-loopback URLs
	if _, ok := CheckProxyHealth("http://169.254.169.254/latest/meta-data/", ServiceDesktop, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"); ok {
		t.Fatalf("CheckProxyHealth must reject non-loopback URL")
	}

	// cmdImport rejects a directory path cleanly
	dir := t.TempDir()
	if err := RunCLI(context.Background(), []string{"import", dir}, CLIEnv{Stdout: &out, Stderr: &errOut}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "directory") {
		t.Fatalf("expected directory import error, got %v", err)
	}

	// cmdLaunch rejects non-loopback --host
	if err := RunCLI(context.Background(), []string{"launch", "--host", "0.0.0.0", "--port", "45269"}, CLIEnv{Stdout: &out, Stderr: &errOut}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "non-loopback") {
		t.Fatalf("expected non-loopback rejection in launch, got %v", err)
	}

	// withEnvOverride deduplicates CLOUD_CODE_URL
	envSlice := withEnvOverride([]string{"FOO=1", "CLOUD_CODE_URL=http://old:1/cloudcode", "BAR=2"}, "CLOUD_CODE_URL", "http://127.0.0.1:45269/cloudcode")
	ccCount := 0
	for _, e := range envSlice {
		if strings.HasPrefix(strings.ToUpper(e), "CLOUD_CODE_URL=") {
			ccCount++
			if !strings.HasSuffix(e, "http://127.0.0.1:45269/cloudcode") {
				t.Fatalf("stale CLOUD_CODE_URL retained: %q", e)
			}
		}
	}
	if ccCount != 1 {
		t.Fatalf("expected exactly 1 CLOUD_CODE_URL entry, got %d: %v", ccCount, envSlice)
	}

	// resolveCLIConfigPath respects injected env.Getenv("AGY_BYOK_CONFIG_PATH")
	customCfg := filepath.Join(dir, "injected.json")
	parsed, _ := ParseCLIArgs([]string{"models"})
	gotCfg := resolveCLIConfigPath(parsed, CLIEnv{
		Getenv: func(k string) string {
			if k == "AGY_BYOK_CONFIG_PATH" {
				return customCfg
			}
			return ""
		},
	})
	if gotCfg != customCfg {
		t.Fatalf("resolveCLIConfigPath = %q, want %q", gotCfg, customCfg)
	}
}

func TestLoginRefusesUnreadableConfigAndPrintsPath(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	original := []byte(`{"schemaVersion":2,"enabled":true,"profiles":[{"id":"keep","apiKey":"sk-keep-fake-key",}],"activeProfileId":"keep"}`)
	if err := os.WriteFile(cfgPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(authPath, []byte(`{"apiKey":"sk-oc-fake-login-key","email":"login@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := RunCLI(context.Background(), []string{"opencode-login", "--auth-file", authPath, "--config", cfgPath, "--json"}, CLIEnv{
		Stdout: &stdout,
		Stderr: &stderr,
		Getenv: func(string) string { return "" },
	})
	if err == nil {
		t.Fatalf("expected unreadable config to stop login, stdout=%s", stdout.String())
	}
	got, readErr := os.ReadFile(cfgPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("unreadable config was overwritten: %s", got)
	}

	goodCfg := map[string]any{
		"schemaVersion":   2,
		"enabled":         true,
		"activeProfileId": "keep",
		"profiles": []any{
			map[string]any{"id": "keep", "name": "Keep", "providerId": "openai", "apiKey": "sk-keep-fake-key", "enabled": true, "models": []any{}},
		},
	}
	if _, err := SaveStoredState(cfgPath, goodCfg, map[string]int{}); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if err := RunCLI(context.Background(), []string{"opencode-login", "--auth-file", authPath, "--config", cfgPath}, CLIEnv{
		Stdout: &stdout,
		Stderr: &stderr,
		Getenv: func(string) string { return "" },
	}); err != nil {
		t.Fatalf("login on readable config: %v stderr=%s", err, stderr.String())
	}
	if strings.Contains(stdout.String(), "&{") {
		t.Fatalf("login printed a struct instead of a path: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), cfgPath) {
		t.Fatalf("login did not print config path: %s", stdout.String())
	}
	if _, err := os.Stat(cfgPath + ".bak"); err != nil {
		t.Fatalf("expected .bak copy: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	_ = RunCLI(context.Background(), []string{"opencode-login", "--api-key", "sk-oc-visible-fake", "--config", cfgPath}, CLIEnv{
		Stdout: &stdout,
		Stderr: &stderr,
		Getenv: func(string) string { return "" },
	})
	if !strings.Contains(stderr.String(), "--api-key exposes secrets") {
		t.Fatalf("expected --api-key warning, stderr=%s", stderr.String())
	}
}

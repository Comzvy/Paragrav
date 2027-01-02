package core

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

type stubWin32Host struct {
	mu          sync.Mutex
	openedURLs  []string
	openSignalC chan string
}

func newStubWin32Host() *stubWin32Host {
	return &stubWin32Host{
		openSignalC: make(chan string, 16),
	}
}

func (h *stubWin32Host) GetSystemTheme() string                              { return "dark" }
func (h *stubWin32Host) SetTitleBarTheme(bool)                               {}
func (h *stubWin32Host) SetKeepScreenOn(bool) error                          { return nil }
func (h *stubWin32Host) ReadClipboard() (string, error)                      { return "", nil }
func (h *stubWin32Host) WriteClipboard(string) error                         { return nil }
func (h *stubWin32Host) OpenLocalFile(string) error                          { return nil }
func (h *stubWin32Host) PickDirectory(string, string) (string, error)        { return "", nil }
func (h *stubWin32Host) PickModelFile(string, string) (string, error)        { return "", nil }
func (h *stubWin32Host) ShowNotification(string, string, string, bool) error { return nil }
func (h *stubWin32Host) CancelNotification(string) error                     { return nil }
func (h *stubWin32Host) IsForeground() bool                                  { return true }
func (h *stubWin32Host) EvalJS(string) error                                 { return nil }
func (h *stubWin32Host) SystemInfo(string) contracts.SystemInfoSnapshot {
	return contracts.SystemInfoSnapshot{OK: true}
}
func (h *stubWin32Host) OpenExternalURL(rawURL string) error {
	h.mu.Lock()
	h.openedURLs = append(h.openedURLs, rawURL)
	h.mu.Unlock()
	select {
	case h.openSignalC <- rawURL:
	default:
	}
	return nil
}

func buildFakeBinary(t *testing.T, name, goSrc string) string {
	t.Helper()
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(srcPath, []byte(goSrc), 0o644); err != nil {
		t.Fatalf("write fake source: %v", err)
	}
	outPath := filepath.Join(dir, name+".exe")
	cmd := exec.Command("go", "build", "-o", outPath, srcPath)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake binary %s: %v\n%s", name, err, string(out))
	}
	return outPath
}

func TestDiscoveryOrder(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	exeDir := filepath.Join(tmp, "app")
	localAppData := filepath.Join(tmp, "localappdata")

	cliBin := filepath.Join(tmp, "cli", "language_server.exe")
	prefsBin := filepath.Join(tmp, "prefs", "language_server.exe")
	managedBin := paths.CoreBinaryFile
	exeBin := filepath.Join(exeDir, "core", "language_server.exe")
	hostBin := filepath.Join(localAppData, "Programs", "antigravity", "resources", "bin", "language_server.exe")

	writeDummy := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("MZ"), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	// Only host install exists -> picks host install.
	writeDummy(hostBin)
	got, err := discoverBinaryFromCandidates(DiscoveryCandidates("", "", paths, exeDir, localAppData))
	if err != nil || !strings.EqualFold(got, hostBin) {
		t.Fatalf("expected hostBin %q, got %q (err=%v)", hostBin, got, err)
	}

	// Exe sibling overrides host install.
	writeDummy(exeBin)
	got, err = discoverBinaryFromCandidates(DiscoveryCandidates("", "", paths, exeDir, localAppData))
	if err != nil || !strings.EqualFold(got, exeBin) {
		t.Fatalf("expected exeBin %q, got %q (err=%v)", exeBin, got, err)
	}

	// Managed core path overrides exe sibling.
	writeDummy(managedBin)
	got, err = discoverBinaryFromCandidates(DiscoveryCandidates("", "", paths, exeDir, localAppData))
	if err != nil || !strings.EqualFold(got, managedBin) {
		t.Fatalf("expected managedBin %q, got %q (err=%v)", managedBin, got, err)
	}

	// Prefs overrides managed.
	writeDummy(prefsBin)
	got, err = discoverBinaryFromCandidates(DiscoveryCandidates("", prefsBin, paths, exeDir, localAppData))
	if err != nil || !strings.EqualFold(got, prefsBin) {
		t.Fatalf("expected prefsBin %q, got %q (err=%v)", prefsBin, got, err)
	}

	// Explicit CLI flag overrides everything.
	writeDummy(cliBin)
	got, err = discoverBinaryFromCandidates(DiscoveryCandidates(cliBin, prefsBin, paths, exeDir, localAppData))
	if err != nil || !strings.EqualFold(got, cliBin) {
		t.Fatalf("expected cliBin %q, got %q (err=%v)", cliBin, got, err)
	}

	// None exist -> clear error.
	if _, err := discoverBinaryFromCandidates(DiscoveryCandidates("", "", nil, filepath.Join(tmp, "empty"), filepath.Join(tmp, "empty2"))); err == nil {
		t.Fatalf("expected error when no candidate exists")
	}
}

func TestSeedOnboardingIsolationAndIdempotency(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "isolated-data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}

	if err := SeedOnboarding(paths, SeedOptions{}); err != nil {
		t.Fatalf("SeedOnboarding: %v", err)
	}

	// Assert all expected files exist strictly inside isolated paths.GeminiDir.
	expectedFiles := []string{
		filepath.Join(paths.AppDataDir, "antigravity_state.pbtxt"),
		filepath.Join(paths.AppDataDir, "jetski_state.pbtxt"),
		filepath.Join(paths.GeminiConfigDir, "AGENTS.md"),
		filepath.Join(paths.GeminiConfigDir, ".migrated"),
		filepath.Join(paths.GeminiConfigDir, "config.json"),
		filepath.Join(paths.ProjectsDir, "outside-of-project.json"),
	}
	for _, f := range expectedFiles {
		if !strings.HasPrefix(strings.ToLower(f), strings.ToLower(paths.GeminiDir)) {
			t.Fatalf("expected seeded file %s to be inside %s", f, paths.GeminiDir)
		}
		info, err := os.Stat(f)
		if err != nil || info.IsDir() {
			t.Fatalf("expected seeded file %s to exist (err=%v)", f, err)
		}
	}

	// Check config.json required fields.
	rawCfg, err := os.ReadFile(filepath.Join(paths.GeminiConfigDir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		t.Fatalf("unmarshal config.json: %v", err)
	}
	us, ok := cfg["userSettings"].(map[string]any)
	if !ok {
		t.Fatalf("missing userSettings in config.json: %s", string(rawCfg))
	}
	if sandbox, ok := us["enableTerminalSandbox"].(bool); !ok || sandbox {
		t.Fatalf("expected enableTerminalSandbox=false, got %v", us["enableTerminalSandbox"])
	}
	if us["themeMode"] != "THEME_MODE_INHERIT" {
		t.Fatalf("expected themeMode=THEME_MODE_INHERIT, got %v", us["themeMode"])
	}
	if fs, _ := us["fontSize"].(float64); int(fs) != 14 {
		t.Fatalf("expected fontSize=14, got %v", us["fontSize"])
	}

	// Check outside-of-project.json id.
	rawOut, err := os.ReadFile(filepath.Join(paths.ProjectsDir, "outside-of-project.json"))
	if err != nil {
		t.Fatalf("read outside-of-project.json: %v", err)
	}
	var outside map[string]any
	if err := json.Unmarshal(rawOut, &outside); err != nil {
		t.Fatalf("unmarshal outside-of-project.json: %v", err)
	}
	if outside["id"] != "outside-of-project" {
		t.Fatalf("expected id=outside-of-project, got %v", outside["id"])
	}

	// Idempotency: custom user settings preserved, while enableTerminalSandbox=true is forced back to false.
	us["enableTerminalSandbox"] = true
	us["customKey"] = "keep-me"
	modBytes, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(filepath.Join(paths.GeminiConfigDir, "config.json"), modBytes, 0o644); err != nil {
		t.Fatalf("write modified config.json: %v", err)
	}
	customState := "custom_state_marker: true\n"
	if err := os.WriteFile(filepath.Join(paths.AppDataDir, "antigravity_state.pbtxt"), []byte(customState), 0o644); err != nil {
		t.Fatalf("write custom state: %v", err)
	}

	if err := SeedOnboarding(paths, SeedOptions{}); err != nil {
		t.Fatalf("second SeedOnboarding: %v", err)
	}

	gotState, _ := os.ReadFile(filepath.Join(paths.AppDataDir, "antigravity_state.pbtxt"))
	if string(gotState) != customState {
		t.Fatalf("expected existing antigravity_state.pbtxt to be untouched, got %q", string(gotState))
	}
	rawCfg2, _ := os.ReadFile(filepath.Join(paths.GeminiConfigDir, "config.json"))
	var cfg2 map[string]any
	_ = json.Unmarshal(rawCfg2, &cfg2)
	us2 := cfg2["userSettings"].(map[string]any)
	if us2["enableTerminalSandbox"] != false {
		t.Fatalf("expected enableTerminalSandbox normalized to false, got %v", us2["enableTerminalSandbox"])
	}
	if us2["customKey"] != "keep-me" {
		t.Fatalf("expected customKey preserved, got %v", us2["customKey"])
	}

	// ThemeOverride forces userSettings.themeMode in isolated config.json, while
	// empty ThemeOverride preserves the existing setting.
	readTheme := func() string {
		t.Helper()
		b, rErr := os.ReadFile(filepath.Join(paths.GeminiConfigDir, "config.json"))
		if rErr != nil {
			t.Fatalf("read config.json: %v", rErr)
		}
		var m map[string]any
		if uErr := json.Unmarshal(b, &m); uErr != nil {
			t.Fatalf("unmarshal config.json: %v", uErr)
		}
		return m["userSettings"].(map[string]any)["themeMode"].(string)
	}

	if err := SeedOnboarding(paths, SeedOptions{ThemeOverride: "dark"}); err != nil {
		t.Fatalf("SeedOnboarding(dark): %v", err)
	}
	if got := readTheme(); got != "THEME_MODE_DARK" {
		t.Fatalf("expected THEME_MODE_DARK, got %q", got)
	}

	// Empty ThemeOverride must preserve user/previous dark mode.
	if err := SeedOnboarding(paths, SeedOptions{}); err != nil {
		t.Fatalf("SeedOnboarding(empty): %v", err)
	}
	if got := readTheme(); got != "THEME_MODE_DARK" {
		t.Fatalf("expected THEME_MODE_DARK preserved on empty override, got %q", got)
	}

	if err := SeedOnboarding(paths, SeedOptions{ThemeOverride: "light"}); err != nil {
		t.Fatalf("SeedOnboarding(light): %v", err)
	}
	if got := readTheme(); got != "THEME_MODE_LIGHT" {
		t.Fatalf("expected THEME_MODE_LIGHT, got %q", got)
	}

	if err := SeedOnboarding(paths, SeedOptions{ThemeOverride: "system"}); err != nil {
		t.Fatalf("SeedOnboarding(system): %v", err)
	}
	if got := readTheme(); got != "THEME_MODE_INHERIT" {
		t.Fatalf("expected THEME_MODE_INHERIT, got %q", got)
	}
}

func TestFakeBinaryFlagProbingAndHiddenStampFlags(t *testing.T) {
	// Fake binary #1: mirrors real v2.42.0 where --enable_sidecars and
	// --read_hub_auth_secret_from_stdin are HIDDEN from --help, yet accepted with --stamp.
	fakeWithHidden := buildFakeBinary(t, "fake_hidden_core", `package main
import (
	"flag"
	"fmt"
	"os"
)
func main() {
	fs := flag.NewFlagSet("core", flag.ContinueOnError)
	stamp := fs.Bool("stamp", false, "print build stamp")
	fs.Bool("enable_sidecars", false, "")
	fs.Bool("read_hub_auth_secret_from_stdin", false, "")
	fs.Bool("exit_on_stdin_close", false, "")
	fs.String("gemini_dir", "", "")
	fs.String("csrf_token", "", "")
	fs.Int("http_server_port", 0, "")
	fs.Int("https_server_port", 0, "")
	fs.String("cloud_code_endpoint", "", "")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage of fake_core:")
		fmt.Fprintln(os.Stderr, "  -gemini_dir string")
		fmt.Fprintln(os.Stderr, "  -exit_on_stdin_close")
		fmt.Fprintln(os.Stderr, "  -http_server_port int")
		fmt.Fprintln(os.Stderr, "  -https_server_port int")
		fmt.Fprintln(os.Stderr, "  -csrf_token string")
		fmt.Fprintln(os.Stderr, "  -cloud_code_endpoint string")
		fmt.Fprintln(os.Stderr, "  -stamp")
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *stamp {
		fmt.Println("Built on: 2026-12-18 03:29:54 +0700")
		fmt.Println("Built at CL: 1047352452")
		os.Exit(0)
	}
}
`)

	caps, err := ProbeFlags(context.Background(), fakeWithHidden)
	if err != nil {
		t.Fatalf("ProbeFlags(fakeWithHidden): %v", err)
	}
	if !caps.Stamp || !caps.EnableSidecars || !caps.ReadHubAuthSecretFromStdin ||
		!caps.GeminiDir || !caps.ExitOnStdinClose || !caps.HTTPServerPort ||
		!caps.HTTPSServerPort || !caps.CSRFToken || !caps.CloudCodeEndpoint {
		t.Fatalf("expected all supported + hidden flags detected, got %+v", caps)
	}
	if caps.ParentPipePath {
		t.Fatalf("expected unsupported --parent_pipe_path to be false")
	}
	if ver := ParseStampVersion(caps.StampOutput, `C:\Paragrav\core\v2.42.0\language_server.exe`); ver != "v2.42.0 (CL 1047352452)" {
		t.Fatalf("unexpected ParseStampVersion: %q", ver)
	}

	// Fake binary #2: minimal older binary that omits --enable_sidecars, --read_hub_auth_secret_from_stdin, --http_server_port.
	fakeMinimal := buildFakeBinary(t, "fake_minimal_core", `package main
import (
	"fmt"
	"os"
)
func main() {
	for _, a := range os.Args[1:] {
		if a == "--help" || a == "-h" {
			fmt.Fprintln(os.Stderr, "Usage:")
			fmt.Fprintln(os.Stderr, "  --https_server_port int")
			fmt.Fprintln(os.Stderr, "  --cloud_code_endpoint string")
			os.Exit(0)
		}
	}
	os.Exit(2)
}
`)

	minCaps, err := ProbeFlags(context.Background(), fakeMinimal)
	if err != nil {
		t.Fatalf("ProbeFlags(fakeMinimal): %v", err)
	}
	if minCaps.EnableSidecars || minCaps.ReadHubAuthSecretFromStdin || minCaps.HTTPServerPort || minCaps.GeminiDir || minCaps.ExitOnStdinClose || minCaps.CSRFToken {
		t.Fatalf("expected unsupported flags to stay false, got %+v", minCaps)
	}
	if !minCaps.HTTPSServerPort || !minCaps.CloudCodeEndpoint {
		t.Fatalf("expected advertised flags true, got %+v", minCaps)
	}

	args := BuildLaunchArgs(minCaps, LaunchOptions{
		CorePort:     45257,
		CoreHTTPPort: 50001,
		GatewayPort:  45260,
		WebDir:       `C:\Paragrav\web`,
		GeminiDir:    `C:\Paragrav\home\.gemini`,
		CSRFToken:    "csrf-123",
	})
	joined := strings.Join(args, " ")
	for _, forbidden := range []string{"--enable_sidecars", "--read_hub_auth_secret_from_stdin", "--http_server_port", "--gemini_dir", "--exit_on_stdin_close", "--csrf_token"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("BuildLaunchArgs emitted unsupported flag %s: %s", forbidden, joined)
		}
	}
	if !strings.Contains(joined, "--https_server_port 45257") || !strings.Contains(joined, "--cloud_code_endpoint http://127.0.0.1:45260/cloudcode") {
		t.Fatalf("BuildLaunchArgs missing expected core args: %s", joined)
	}
}

func TestBuildEnvironmentIsolationAndBYOKModes(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}

	envToMap := func(list []string) map[string]string {
		m := make(map[string]string, len(list))
		for _, kv := range list {
			if idx := strings.IndexByte(kv, '='); idx > 0 {
				m[kv[:idx]] = kv[idx+1:]
			}
		}
		return m
	}

	// 1. Pure-BYOK OpenAI mode (no isolated OAuth token).
	byokCfg := map[string]any{
		"enabled":         true,
		"activeProfileId": "p-openai",
		"profiles": []any{
			map[string]any{
				"id":           "p-openai",
				"name":         "OpenAI",
				"providerId":   "openai",
				"apiKey":       "sk-test-1234",
				"baseUrl":      "https://api.openai.com/v1",
				"wireProtocol": "openai",
				"enabled":      true,
			},
		},
	}
	env1 := envToMap(BuildEnvironment([]string{`USERPROFILE=C:\Users\HostUser`, `CLOUD_CODE_URL=https://stale`}, EnvOptions{
		Paths:       paths,
		Tokens:      tokens,
		GatewayPort: 45260,
		BYOKConfig:  byokCfg,
	}))

	if env1["USERPROFILE"] != paths.HomeDir || env1["HOME"] != paths.HomeDir {
		t.Fatalf("expected isolated HOME/USERPROFILE=%q, got USERPROFILE=%q HOME=%q", paths.HomeDir, env1["USERPROFILE"], env1["HOME"])
	}
	if env1["LOCALAPPDATA"] != paths.DataDir {
		t.Fatalf("expected LOCALAPPDATA=%q, got %q", paths.DataDir, env1["LOCALAPPDATA"])
	}
	if env1["TEMP"] != paths.TmpDir || env1["TMP"] != paths.TmpDir {
		t.Fatalf("expected TEMP/TMP=%q, got TEMP=%q TMP=%q", paths.TmpDir, env1["TEMP"], env1["TMP"])
	}
	if env1["ANTIGRAVITY_SERVER_CSRF_TOKEN"] != tokens.CSRFToken {
		t.Fatalf("missing CSRF env")
	}
	if env1["ANTIGRAVITY_VSCODE_HOST"] != "1" {
		t.Fatalf("missing ANTIGRAVITY_VSCODE_HOST=1")
	}
	wantProxy := "http://agy:" + tokens.GatewayToken + "@127.0.0.1:45260"
	if env1["HTTP_PROXY"] != wantProxy || env1["HTTPS_PROXY"] != wantProxy || env1["NO_PROXY"] != "127.0.0.1,localhost,::1" {
		t.Fatalf("unexpected proxy env: HTTP_PROXY=%q HTTPS_PROXY=%q NO_PROXY=%q", env1["HTTP_PROXY"], env1["HTTPS_PROXY"], env1["NO_PROXY"])
	}
	if _, hasCloudCode := env1["CLOUD_CODE_URL"]; hasCloudCode {
		t.Fatalf("expected CLOUD_CODE_URL cleared in pure-BYOK mode")
	}
	if env1["AGY_LLM_GATEWAY_URL"] != "http://127.0.0.1:45260" || env1["AGY_LLM_GATEWAY_WIRE_PROTOCOL"] != "genai" {
		t.Fatalf("unexpected BYOK gateway env: url=%q proto=%q", env1["AGY_LLM_GATEWAY_URL"], env1["AGY_LLM_GATEWAY_WIRE_PROTOCOL"])
	}
	if _, hasGeminiKey := env1["GEMINI_API_KEY"]; hasGeminiKey {
		t.Fatalf("expected GEMINI_API_KEY unset for non-genai OpenAI profile in pure-BYOK mode")
	}
	if !strings.Contains(env1["AGY_LLM_GATEWAY_HEADERS"], tokens.GatewayToken) {
		t.Fatalf("expected gateway auth header JSON to include gateway token")
	}

	// 2. Hybrid mode (isolated OAuth token file + session marker exist inside isolated GeminiDir).
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	if env1["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"] != "1" {
		t.Fatalf("expected AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 for isolated Windows token storage")
	}

	// Placeholder {"token":null} must NOT activate Hybrid mode.
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(`{"token":null}`), 0o600); err != nil {
		t.Fatalf("write placeholder token: %v", err)
	}
	if err := os.WriteFile(paths.OAuthUnifiedSessionFile, []byte{}, 0o600); err != nil {
		t.Fatalf("write session marker: %v", err)
	}
	if HasIsolatedOAuthToken(paths) || IsHybridModeActive(paths) {
		t.Fatalf("expected placeholder token not to count as valid OAuth token")
	}

	// Real token JSON + session marker activates Hybrid mode with BYOK coexistence.
	validTok := `{"token":{"access_token":"ya29.test","refresh_token":"1//test"},"id_token_email":"user@example.com"}`
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(validTok), 0o600); err != nil {
		t.Fatalf("write oauth token: %v", err)
	}
	env2 := envToMap(BuildEnvironment([]string{`AGY_LLM_GATEWAY_URL=http://stale`}, EnvOptions{
		Paths:       paths,
		Tokens:      tokens,
		GatewayPort: 45260,
		BYOKConfig:  byokCfg,
	}))
	expectedCC := byok.BuildCloudCodeEndpointURL(45260, tokens.GatewayToken, 0)
	if env2["CLOUD_CODE_URL"] != expectedCC {
		t.Fatalf("expected Hybrid CLOUD_CODE_URL %q with BYOK enabled, got %q", expectedCC, env2["CLOUD_CODE_URL"])
	}
	if _, exists := env2["AGY_LLM_GATEWAY_URL"]; exists {
		t.Fatalf("expected AGY_LLM_GATEWAY_URL cleared in hybrid mode")
	}

	// 3. pendingAddAccount=true (no token on disk) MUST activate Hybrid mode so Google OAuth works!
	_ = os.Remove(paths.OAuthUnifiedTokenFile)
	_ = os.Remove(paths.OAuthUnifiedSessionFile)
	if err := os.WriteFile(paths.GoogleAccountsFile, []byte(`{"schemaVersion":1,"pendingAddAccount":true}`), 0o600); err != nil {
		t.Fatalf("write google accounts vault: %v", err)
	}
	if !IsPendingAddGoogleAccount(paths) || !IsHybridModeActive(paths) {
		t.Fatalf("expected pendingAddAccount=true to activate Hybrid mode")
	}
	env3 := envToMap(BuildEnvironment([]string{`AGY_LLM_GATEWAY_URL=http://stale`}, EnvOptions{
		Paths:       paths,
		Tokens:      tokens,
		GatewayPort: 45260,
		BYOKConfig:  map[string]any{"enabled": false},
	}))
	if _, exists := env3["AGY_LLM_GATEWAY_URL"]; exists {
		t.Fatalf("expected AGY_LLM_GATEWAY_URL unset during pendingAddAccount OAuth flow")
	}
	if _, exists := env3["CLOUD_CODE_URL"]; exists {
		t.Fatalf("expected CLOUD_CODE_URL unset in pure Google mode with BYOK disabled")
	}
}

func TestSupervisorStandaloneFallback(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	tokens, _ := config.GenerateSessionTokens()

	// 1. Explicit --no-core fallback.
	supNoCore := NewSupervisor(Options{
		Paths:  paths,
		Tokens: tokens,
		NoCore: true,
	})
	if err := supNoCore.Start(context.Background()); err != nil {
		t.Fatalf("Start(--no-core): %v", err)
	}
	if supNoCore.Mode() != contracts.CoreModeStandalone || supNoCore.IsRunning() || supNoCore.IsReady() {
		t.Fatalf("expected standalone mode, got %+v", supNoCore.Status())
	}
	if !strings.Contains(supNoCore.Status().LastError, "--no-core") {
		t.Fatalf("expected --no-core reason in LastError, got %q", supNoCore.Status().LastError)
	}

	// 2. Premature crash fallback.
	crashingBin := buildFakeBinary(t, "fake_crashing_core", `package main
import (
	"fmt"
	"os"
)
func main() {
	for _, a := range os.Args[1:] {
		if a == "--help" {
			fmt.Fprintln(os.Stderr, "  --https_server_port int")
			os.Exit(0)
		}
	}
	fmt.Fprintln(os.Stderr, "fatal startup error: simulated crash")
	os.Exit(1)
}
`)
	crashPorts, pErr := config.ResolvePortPlan(0, 0, 0, 0)
	if pErr != nil {
		t.Fatalf("ResolvePortPlan: %v", pErr)
	}
	supCrash := NewSupervisor(Options{
		Paths:           paths,
		Ports:           crashPorts,
		Tokens:          tokens,
		ExplicitCoreBin: crashingBin,
		ReadyTimeout:    3 * time.Second,
	})
	if err := supCrash.Start(context.Background()); err != nil {
		t.Fatalf("Start(crashingBin) should gracefully fallback, got error: %v", err)
	}
	st := supCrash.Status()
	if st.Mode != contracts.CoreModeStandalone || st.Running || st.Ready {
		t.Fatalf("expected standalone fallback on crash, got %+v", st)
	}
	if !strings.Contains(st.LastError, "exited before ready") {
		t.Fatalf("expected premature exit reason in LastError, got %q", st.LastError)
	}
}

func TestSupervisorRealLifecycleFakeCore(t *testing.T) {
	fakeCore := buildFakeBinary(t, "fake_live_core", `package main
import (
	"bufio"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
)
func main() {
	fs := flag.NewFlagSet("core", flag.ContinueOnError)
	stamp := fs.Bool("stamp", false, "")
	standalone := fs.Bool("standalone", false, "")
	_ = standalone
	fs.String("override_ide_name", "", "")
	fs.String("subclient_type", "", "")
	fs.String("override_ide_version", "", "")
	fs.String("override_user_agent_name", "", "")
	fs.Int("https_server_port", 0, "")
	httpPort := fs.Int("http_server_port", 0, "")
	fs.String("app_data_dir", "", "")
	fs.String("web_bundle_path", "", "")
	fs.String("cloud_code_endpoint", "", "")
	fs.String("gemini_dir", "", "")
	exitOnEOF := fs.Bool("exit_on_stdin_close", false, "")
	csrfFlag := fs.String("csrf_token", "", "")
	fs.Bool("enable_sidecars", false, "")
	readSecret := fs.Bool("read_hub_auth_secret_from_stdin", false, "")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage:")
		fmt.Fprintln(os.Stderr, "  -https_server_port int")
		fmt.Fprintln(os.Stderr, "  -http_server_port int")
		fmt.Fprintln(os.Stderr, "  -gemini_dir string")
		fmt.Fprintln(os.Stderr, "  -exit_on_stdin_close")
		fmt.Fprintln(os.Stderr, "  -csrf_token string")
		fmt.Fprintln(os.Stderr, "  -cloud_code_endpoint string")
		fmt.Fprintln(os.Stderr, "  -stamp")
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *stamp {
		fmt.Println("Built at CL: 999999")
		os.Exit(0)
	}

	reader := bufio.NewReader(os.Stdin)
	if *readSecret {
		line, err := reader.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			fmt.Fprintln(os.Stderr, "missing hub auth secret on stdin")
			os.Exit(3)
		}
		fmt.Println("received hub secret len=", len(strings.TrimSpace(line)))
	}

	// Emit CSRF token (should be redacted in logs) and open URL trigger.
	fmt.Printf("booting with csrf=%s\n", *csrfFlag)
	fmt.Println("ANTIGRAVITY_OPEN_URL: https://accounts.google.com/o/oauth2/auth?client_id=paragrav-test")

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	go func() {
		_ = http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", *httpPort), mux)
	}()

	if *exitOnEOF {
		buf := make([]byte, 16)
		for {
			if _, err := reader.Read(buf); err != nil {
				os.Exit(0)
			}
		}
	}
	select {}
}
`)

	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	ports, err := config.ResolvePortPlan(0, 0, 0, 0)
	if err != nil {
		t.Fatalf("ResolvePortPlan: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	win32 := newStubWin32Host()
	var logLineMu sync.Mutex
	var observedLines []string

	sup := NewSupervisor(Options{
		Paths:           paths,
		Ports:           ports,
		Tokens:          tokens,
		WebDir:          filepath.Join(tmp, "web"),
		ExplicitCoreBin: fakeCore,
		Win32:           win32,
		OnLogLine: func(line string) {
			logLineMu.Lock()
			observedLines = append(observedLines, line)
			logLineMu.Unlock()
		},
		ReadyTimeout: 8 * time.Second,
	})

	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sup.Stop()

	if sup.Mode() != contracts.CoreModeReal {
		t.Fatalf("expected CoreModeReal, got %s (lastErr=%s)", sup.Mode(), sup.Status().LastError)
	}
	if !sup.IsRunning() || !sup.IsReady() {
		t.Fatalf("expected running & ready, got %+v", sup.Status())
	}
	expectedURL := "http://127.0.0.1:"
	if !strings.HasPrefix(sup.UpstreamURL(), expectedURL) || sup.UpstreamIsHTTPS() {
		t.Fatalf("expected HTTP UpstreamURL preferred, got %q (https=%v)", sup.UpstreamURL(), sup.UpstreamIsHTTPS())
	}

	// Verify ANTIGRAVITY_OPEN_URL triggered Win32Host.OpenExternalURL.
	select {
	case opened := <-win32.openSignalC:
		if opened != "https://accounts.google.com/o/oauth2/auth?client_id=paragrav-test" {
			t.Fatalf("unexpected opened URL: %q", opened)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for ANTIGRAVITY_OPEN_URL dispatch")
	}

	// Verify CSRF token is redacted from RecentLogs.
	logs := sup.RecentLogs(50)
	if len(logs) == 0 {
		t.Fatalf("expected non-empty core logs")
	}
	for _, entry := range logs {
		if strings.Contains(entry.Message, tokens.CSRFToken) {
			t.Fatalf("CSRF token leaked unredacted in log entry: %q", entry.Message)
		}
	}

	// Verify OnLogLine observed streamed core output.
	logLineMu.Lock()
	sawOpenURL := false
	for _, ln := range observedLines {
		if strings.Contains(ln, "ANTIGRAVITY_OPEN_URL:") {
			sawOpenURL = true
			break
		}
	}
	logLineMu.Unlock()
	if !sawOpenURL {
		t.Fatalf("expected Options.OnLogLine to receive ANTIGRAVITY_OPEN_URL line")
	}

	// Verify clean Stop via stdin close.
	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if sup.IsRunning() || sup.IsReady() {
		t.Fatalf("expected supervisor stopped after Stop()")
	}
}

func TestLocateEmbedded7zHeaderParsing(t *testing.T) {
	tmp := t.TempDir()
	installer := filepath.Join(tmp, "fake-installer.exe")

	// Build a fake file: 512 bytes prefix + valid 32-byte 7z header + 128 bytes body + 40 bytes next header + 64 bytes trailing.
	prefix := make([]byte, 512)
	nextHeaderOffset := uint64(128)
	nextHeaderSize := uint64(40)
	hdr := make([]byte, 32)
	copy(hdr[0:6], sevenZipSignature)
	hdr[6], hdr[7] = 0, 4
	binary.LittleEndian.PutUint64(hdr[12:20], nextHeaderOffset)
	binary.LittleEndian.PutUint64(hdr[20:28], nextHeaderSize)
	binary.LittleEndian.PutUint32(hdr[28:32], 0x12345678)
	binary.LittleEndian.PutUint32(hdr[8:12], crc32.ChecksumIEEE(hdr[12:32]))

	payload := make([]byte, 0, 512+32+128+40+64)
	payload = append(payload, prefix...)
	payload = append(payload, hdr...)
	payload = append(payload, make([]byte, 128+40+64)...)

	if err := os.WriteFile(installer, payload, 0o644); err != nil {
		t.Fatalf("write fake installer: %v", err)
	}

	slice, err := LocateEmbedded7z(installer)
	if err != nil {
		t.Fatalf("LocateEmbedded7z: %v", err)
	}
	if slice.Offset != 512 || slice.Size != int64(32+nextHeaderOffset+nextHeaderSize) {
		t.Fatalf("unexpected slice: %+v", slice)
	}

	// Corrupt CRC -> must fail cleanly.
	payload[512+8] ^= 0xff
	corrupt := filepath.Join(tmp, "corrupt.exe")
	_ = os.WriteFile(corrupt, payload, 0o644)
	if _, err := LocateEmbedded7z(corrupt); err == nil {
		t.Fatalf("expected error for corrupted 7z start header CRC")
	}
}

func TestOpenURLWatcherFilteringAndDedupe(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	w := NewOpenURLWatcher(func(rawURL string) error {
		mu.Lock()
		seen = append(seen, rawURL)
		mu.Unlock()
		return nil
	})

	// Internal Google endpoints must be ignored.
	if got := w.HandleLine("ANTIGRAVITY_OPEN_URL: https://www.googleapis.com/oauth2/v2/userinfo"); got != "" {
		t.Fatalf("expected internal endpoint ignored, got %q", got)
	}
	if got := w.HandleLine("ANTIGRAVITY_OPEN_URL: https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"); got != "" {
		t.Fatalf("expected internal cloudcode endpoint ignored, got %q", got)
	}

	// Real Google OAuth authorize URL with unencoded googleapis.com/auth scope MUST dispatch!
	oauthWithScope := "https://accounts.google.com/o/oauth2/auth?client_id=123&prompt=consent&redirect_uri=http%3A%2F%2Flocalhost%3A53516%2Fauth%2Fcallback&scope=https://www.googleapis.com/auth/flexible-api"
	if got := w.HandleLine("ANTIGRAVITY_OPEN_URL: " + oauthWithScope); got != oauthWithScope {
		t.Fatalf("expected Google OAuth URL with googleapis.com/auth scope dispatched, got %q", got)
	}

	// When pendingAddAccount is active, prompt=select_account must be injected.
	w.SetPendingAddChecker(func() bool { return true })
	oauthPending := "https://accounts.google.com/o/oauth2/auth?client_id=456&prompt=consent&scope=https%3A%2F%2Fwww.googleapis.com%2Fauth%2Fcloud-platform"
	gotPending := w.HandleLine("ANTIGRAVITY_OPEN_URL: " + oauthPending)
	if !strings.Contains(gotPending, "prompt=select_account%20consent") {
		t.Fatalf("expected prompt=select_account injected, got %q", gotPending)
	}

	// Allowed URL dispatches once, duplicate within window is suppressed.
	if got := w.HandleLine("ANTIGRAVITY_OPEN_URL: https://example.com/auth"); got != "https://example.com/auth" {
		t.Fatalf("expected dispatched URL, got %q", got)
	}
	if got := w.HandleLine("ANTIGRAVITY_OPEN_URL: https://example.com/auth"); got != "" {
		t.Fatalf("expected duplicate suppressed, got %q", got)
	}
}

func TestExtractCoreFromInstallerWithCompanions(t *testing.T) {
	tarBin := `C:\Windows\System32\tar.exe`
	if _, err := os.Stat(tarBin); err != nil {
		if p, lErr := exec.LookPath("tar.exe"); lErr == nil {
			tarBin = p
		} else {
			t.Skip("tar.exe unavailable for .7z archive test")
		}
	}

	buildFakeNSIS := func(files map[string]string) string {
		t.Helper()
		stage := t.TempDir()
		for rel, body := range files {
			full := filepath.Join(stage, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", full, err)
			}
			if err := os.WriteFile(full, []byte(body), 0o755); err != nil {
				t.Fatalf("write %s: %v", full, err)
			}
		}
		archPath := filepath.Join(stage, "app-64.7z")
		cmd := exec.Command(tarBin, "-a", "-cf", archPath, "-C", stage, "resources")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create test .7z via tar.exe: %v (%s)", err, string(out))
		}
		archBytes, err := os.ReadFile(archPath)
		if err != nil {
			t.Fatalf("read test .7z: %v", err)
		}
		// Prefix with dummy overlay padding + trailing bytes like an NSIS PE installer.
		installer := filepath.Join(stage, "Antigravity-x64.exe")
		payload := make([]byte, 0, 512+len(archBytes)+64)
		payload = append(payload, make([]byte, 512)...)
		payload = append(payload, archBytes...)
		payload = append(payload, make([]byte, 64)...)
		if err := os.WriteFile(installer, payload, 0o644); err != nil {
			t.Fatalf("write fake NSIS installer: %v", err)
		}
		return installer
	}

	// 1. Full installer containing language_server.exe + agy-desktop-rtc.exe + agy-desktop-helper.exe.
	fullInstaller := buildFakeNSIS(map[string]string{
		"resources/bin/language_server.exe":    "MZ-fake-language-server-2.42.0",
		"resources/bin/agy-desktop-rtc.exe":    "MZ-fake-desktop-rtc-2.42.0",
		"resources/bin/agy-desktop-helper.exe": "MZ-fake-desktop-helper-2.42.0",
	})
	outDir := filepath.Join(t.TempDir(), "core-full")
	coreBin, err := ExtractCoreFromInstaller(context.Background(), fullInstaller, outDir)
	if err != nil {
		t.Fatalf("ExtractCoreFromInstaller(full): %v", err)
	}
	if !strings.EqualFold(filepath.Clean(coreBin), filepath.Clean(filepath.Join(outDir, "language_server.exe"))) {
		t.Fatalf("unexpected coreBin: %q", coreBin)
	}
	for name, wantBody := range map[string]string{
		"language_server.exe":    "MZ-fake-language-server-2.42.0",
		"agy-desktop-rtc.exe":    "MZ-fake-desktop-rtc-2.42.0",
		"agy-desktop-helper.exe": "MZ-fake-desktop-helper-2.42.0",
	} {
		got, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("expected extracted %s: %v", name, err)
		}
		if string(got) != wantBody {
			t.Fatalf("unexpected content for %s: got %q, want %q", name, string(got), wantBody)
		}
	}

	// 2. Minimal installer containing ONLY language_server.exe still succeeds cleanly.
	minInstaller := buildFakeNSIS(map[string]string{
		"resources/bin/language_server.exe": "MZ-minimal-core",
	})
	minOutDir := filepath.Join(t.TempDir(), "core-min")
	if _, err := ExtractCoreFromInstaller(context.Background(), minInstaller, minOutDir); err != nil {
		t.Fatalf("ExtractCoreFromInstaller(minimal): %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(minOutDir, "language_server.exe")); err != nil || string(got) != "MZ-minimal-core" {
		t.Fatalf("expected minimal language_server.exe extracted, got %q (err=%v)", string(got), err)
	}

	// 3. BuildEnvironment prepends CoreBinDir onto PATH so sibling helper binaries resolve via LookPath.
	envSlice := BuildEnvironment([]string{`PATH=C:\Windows\System32`}, EnvOptions{
		CoreBinDir: outDir,
	})
	pathVal := ""
	for _, kv := range envSlice {
		if idx := strings.IndexByte(kv, '='); idx > 0 && strings.EqualFold(kv[:idx], "PATH") {
			pathVal = kv[idx+1:]
			break
		}
	}
	if !strings.HasPrefix(strings.ToLower(pathVal), strings.ToLower(filepath.Clean(outDir))+string(os.PathListSeparator)) {
		t.Fatalf("expected CoreBinDir prepended to PATH, got %q", pathVal)
	}
}

func TestUniqueInstallationUUIDMigrationAndStability(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}

	// 1. Fresh seed MUST replace SharedSeedInstallationUUID with a unique per-PC UUIDv4 identically across both pbtxt files.
	if err := SeedOnboarding(paths, SeedOptions{}); err != nil {
		t.Fatalf("SeedOnboarding(fresh): %v", err)
	}
	agPath := filepath.Join(paths.AppDataDir, "antigravity_state.pbtxt")
	jkPath := filepath.Join(paths.AppDataDir, "jetski_state.pbtxt")

	readUUID := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		id, ok := extractInstallationUUID(string(b))
		if !ok || id == "" {
			t.Fatalf("missing installation_uuid in %s: %s", p, string(b))
		}
		return id
	}

	uuid1 := readUUID(agPath)
	uuid1Jk := readUUID(jkPath)
	if uuid1 == SharedSeedInstallationUUID {
		t.Fatalf("fresh seed MUST NOT keep SharedSeedInstallationUUID %q", SharedSeedInstallationUUID)
	}
	if uuid1 != uuid1Jk {
		t.Fatalf("expected matching UUID across antigravity_state (%q) and jetski_state (%q)", uuid1, uuid1Jk)
	}
	if len(uuid1) != 36 || uuid1[14] != '4' {
		t.Fatalf("expected RFC 4122 UUIDv4, got %q", uuid1)
	}

	// 2. Subsequent SeedOnboarding calls MUST preserve the unique UUID stably across restarts.
	if err := SeedOnboarding(paths, SeedOptions{}); err != nil {
		t.Fatalf("SeedOnboarding(second): %v", err)
	}
	if got := readUUID(agPath); got != uuid1 {
		t.Fatalf("expected stable UUID %q across restart, got %q", uuid1, got)
	}

	// 3. Existing install carrying the legacy shared seed UUID (5b21c18a-...) MUST auto-migrate while preserving all other fields.
	legacyAG := "last_selected_agent_model: MODEL_PLACEHOLDER_M537\ninstallation_uuid: \"" + SharedSeedInstallationUUID + "\"\nmigrations: {\n  key: 14\n}\n"
	legacyJK := "last_selected_agent_model: MODEL_PLACEHOLDER_M319\ninstallation_uuid: \"" + SharedSeedInstallationUUID + "\"\n"
	_ = os.WriteFile(agPath, []byte(legacyAG), 0o644)
	_ = os.WriteFile(jkPath, []byte(legacyJK), 0o644)

	if err := SeedOnboarding(paths, SeedOptions{}); err != nil {
		t.Fatalf("SeedOnboarding(migrate): %v", err)
	}
	migratedAG := readUUID(agPath)
	migratedJK := readUUID(jkPath)
	if migratedAG == SharedSeedInstallationUUID || migratedJK == SharedSeedInstallationUUID {
		t.Fatalf("expected legacy shared UUID migrated, got ag=%q jk=%q", migratedAG, migratedJK)
	}
	if migratedAG != migratedJK {
		t.Fatalf("expected migrated UUIDs to match, got ag=%q jk=%q", migratedAG, migratedJK)
	}
	rawMigratedAG, _ := os.ReadFile(agPath)
	if !strings.Contains(string(rawMigratedAG), "MODEL_PLACEHOLDER_M537") || !strings.Contains(string(rawMigratedAG), "key: 14") {
		t.Fatalf("expected existing pbtxt fields preserved during UUID migration, got:\n%s", string(rawMigratedAG))
	}
}

func TestValidate7zStartHeaderOverflowRejected(t *testing.T) {
	var hdr [32]byte
	copy(hdr[:6], sevenZipSignature)
	// Craft nextHeaderOffset + nextHeaderSize that would overflow uint64 if added naively.
	binary.LittleEndian.PutUint64(hdr[12:20], ^uint64(0)-10)
	binary.LittleEndian.PutUint64(hdr[20:28], 100)
	binary.LittleEndian.PutUint32(hdr[8:12], crc32.ChecksumIEEE(hdr[12:32]))

	if _, ok := validate7zStartHeader(hdr[:], 0, 1024); ok {
		t.Fatal("expected validate7zStartHeader to reject uint64-overflowing offset+size")
	}
	if _, ok := validate7zStartHeader(hdr[:], -1, 1024); ok {
		t.Fatal("expected validate7zStartHeader to reject negative offset")
	}
}

func TestLogRingPersistentHandleAndClose(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "logs", "core.log")
	ring := newLogRing(8, logPath, []string{"super-secret-token"})
	ring.Append("INFO", "hello super-secret-token world")
	ring.Append("WARN", "second line")
	ring.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read core.log: %v", err)
	}
	text := string(data)
	if strings.Contains(text, "super-secret-token") {
		t.Fatalf("secret leaked into core.log: %s", text)
	}
	if !strings.Contains(text, "second line") {
		t.Fatalf("expected second line in core.log: %s", text)
	}
	// Verify writing after Close reopens lazily and Close releases handle cleanly.
	ring.Append("INFO", "after reopen")
	ring.Close()
	data2, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(data2), "after reopen") {
		t.Fatalf("expected reopened log write, got err=%v text=%s", err, string(data2))
	}
}

func TestResolveGatewayWireProtocol(t *testing.T) {
	openAICfg := map[string]any{
		"enabled":         true,
		"activeProfileId": "p1",
		"profiles": []any{
			map[string]any{
				"id":           "p1",
				"providerId":   "openai",
				"baseUrl":      "https://api.openai.com/v1",
				"apiKey":       "sk-test",
				"wireProtocol": "openai",
				"enabled":      true,
			},
		},
	}
	genAICfg := map[string]any{
		"enabled":         true,
		"activeProfileId": "g1",
		"profiles": []any{
			map[string]any{
				"id":           "g1",
				"providerId":   "gemini",
				"baseUrl":      "https://generativelanguage.googleapis.com",
				"apiKey":       "AIza-test",
				"wireProtocol": "genai",
				"enabled":      true,
			},
		},
	}
	disabledCfg := map[string]any{"enabled": false, "profiles": []any{}}

	if got := ResolveGatewayWireProtocol(true, openAICfg); got != "" {
		t.Fatalf("hybrid mode wire protocol = %q, want empty", got)
	}
	if got := ResolveGatewayWireProtocol(false, disabledCfg); got != "genai" {
		t.Fatalf("pure BYOK disabled wire protocol = %q, want genai", got)
	}
	if got := ResolveGatewayWireProtocol(false, openAICfg); got != "genai" {
		t.Fatalf("pure BYOK openai wire protocol = %q, want genai", got)
	}
	if got := ResolveGatewayWireProtocol(false, genAICfg); got != "genai" {
		t.Fatalf("pure BYOK genai-only wire protocol = %q, want genai", got)
	}
}

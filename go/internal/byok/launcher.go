package byok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

var (
	cliBooleanFlags = map[string]bool{
		"plain":      true,
		"enable":     true,
		"json":       true,
		"help":       true,
		"version":    true,
		"proxy-only": true,
		"import":     true,
	}
	cliValueFlags = map[string]bool{
		"passphrase": true,
		"config":     true,
		"port":       true,
		"host":       true,
		"upstream":   true,
		"app":        true,
		"pid-file":   true,
		"api-key":    true,
		"auth-file":  true,
	}
)

// ParsedCLI holds parsed positional arguments, flags, and post-`--` passthrough arguments.
type ParsedCLI struct {
	Positionals []string
	DashArgs    []string
	BoolFlags   map[string]bool
	ValueFlags  map[string]string
}

// HasBoolFlag reports whether a boolean flag was explicitly supplied.
func (p *ParsedCLI) HasBoolFlag(name string) bool {
	if p == nil {
		return false
	}
	_, ok := p.BoolFlags[name]
	return ok
}

// BoolFlag returns the boolean value for name (false if absent).
func (p *ParsedCLI) BoolFlag(name string) bool {
	if p == nil {
		return false
	}
	return p.BoolFlags[name]
}

// ValueFlag returns the string value for name and whether it was provided.
func (p *ParsedCLI) ValueFlag(name string) (string, bool) {
	if p == nil {
		return "", false
	}
	v, ok := p.ValueFlags[name]
	return v, ok
}

func parseBooleanFlagValue(flagName, rawVal string) (bool, error) {
	norm := strings.ToLower(strings.TrimSpace(rawVal))
	switch norm {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("Invalid boolean value for --%s: %q (expected true or false)", flagName, rawVal)
	}
}

// ParseStrictPort validates that rawPort is an ASCII decimal integer in [0, 65535].
func ParseStrictPort(rawPort string) (int, error) {
	trimmed := strings.TrimSpace(rawPort)
	if trimmed == "" {
		return 0, fmt.Errorf("Invalid port: %s", rawPort)
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0, fmt.Errorf("Invalid port: %s", rawPort)
		}
	}
	port, err := strconv.Atoi(trimmed)
	if err != nil || port < 0 || port > 65535 {
		return 0, fmt.Errorf("Invalid port: %s", rawPort)
	}
	return port, nil
}

// ParseCLIArgs strictly parses CLI flags and positionals matching cli.mjs, start-desktop.*, and byok-proxy.mjs.
func ParseCLIArgs(argv []string) (*ParsedCLI, error) {
	parsed := &ParsedCLI{
		Positionals: make([]string, 0),
		DashArgs:    make([]string, 0),
		BoolFlags:   make(map[string]bool),
		ValueFlags:  make(map[string]string),
	}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			parsed.DashArgs = append(parsed.DashArgs, argv[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "--") {
			eqIdx := strings.IndexByte(arg, '=')
			if eqIdx >= 0 {
				key := arg[2:eqIdx]
				val := arg[eqIdx+1:]
				if cliValueFlags[key] {
					parsed.ValueFlags[key] = val
				} else if cliBooleanFlags[key] {
					b, err := parseBooleanFlagValue(key, val)
					if err != nil {
						return nil, err
					}
					parsed.BoolFlags[key] = b
				} else {
					return nil, fmt.Errorf("Unknown option: --%s", key)
				}
			} else {
				key := arg[2:]
				if cliBooleanFlags[key] {
					parsed.BoolFlags[key] = true
				} else if cliValueFlags[key] {
					if i+1 >= len(argv) {
						return nil, fmt.Errorf("Option --%s requires a value", key)
					}
					i++
					parsed.ValueFlags[key] = argv[i]
				} else {
					return nil, fmt.Errorf("Unknown option: --%s", key)
				}
			}
		} else if arg == "-h" {
			parsed.BoolFlags["help"] = true
		} else if arg == "-p" {
			if i+1 >= len(argv) {
				return nil, errors.New("Option -p requires a value")
			}
			i++
			parsed.ValueFlags["port"] = argv[i]
		} else if arg == "-c" {
			if i+1 >= len(argv) {
				return nil, errors.New("Option -c requires a value")
			}
			i++
			parsed.ValueFlags["config"] = argv[i]
		} else if arg == "-v" {
			parsed.BoolFlags["version"] = true
		} else if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			return nil, fmt.Errorf("Unknown option: %s", arg)
		} else {
			parsed.Positionals = append(parsed.Positionals, arg)
		}
	}
	return parsed, nil
}

// HiddenPromptState holds incremental state for hidden terminal passphrase input.
type HiddenPromptState struct {
	Buf      string
	EscState string
}

// HiddenPromptResult is returned by ProcessHiddenPromptChunk.
type HiddenPromptResult struct {
	Action string // "continue", "submit", "cancel"
	Value  string
	Reason string
}

// ProcessHiddenPromptChunk is a pure state machine handling Enter, Backspace,
// Ctrl-C (\x03), Ctrl-D (\x04), and ANSI CSI/SS3 escape sequences.
func ProcessHiddenPromptChunk(state *HiddenPromptState, chunk string) HiddenPromptResult {
	if state == nil {
		state = &HiddenPromptState{EscState: "none"}
	}
	if state.EscState == "" {
		state.EscState = "none"
	}
	for _, r := range chunk {
		if state.EscState == "esc" {
			if r == '[' || r == 'O' {
				state.EscState = "csi"
			} else {
				state.EscState = "none"
			}
			continue
		}
		if state.EscState == "csi" {
			if r >= 0x40 && r <= 0x7e {
				state.EscState = "none"
			}
			continue
		}

		if r == 0x1b {
			state.EscState = "esc"
			continue
		}
		if r == '\r' || r == '\n' {
			return HiddenPromptResult{Action: "submit", Value: state.Buf}
		}
		if r == 0x03 {
			return HiddenPromptResult{Action: "cancel", Reason: "Prompt cancelled"}
		}
		if r == 0x04 {
			return HiddenPromptResult{Action: "cancel", Reason: "Prompt cancelled (EOF)"}
		}
		if r == 0x7f || r == '\b' {
			if len(state.Buf) > 0 {
				_, size := utf8.DecodeLastRuneInString(state.Buf)
				if size > 0 {
					state.Buf = state.Buf[:len(state.Buf)-size]
				}
			}
			continue
		}
		if r < 0x20 {
			continue
		}
		state.Buf += string(r)
	}
	return HiddenPromptResult{Action: "continue"}
}

// PromptHidden prompts interactively on a TTY without echo (or fails cleanly in non-interactive shells).
func PromptHidden(promptText string, errOut io.Writer) (string, error) {
	if errOut == nil {
		errOut = os.Stderr
	}
	return promptHiddenTTY(promptText, errOut)
}

// CLIEnv injects I/O streams and environment hooks so CLI commands are 100% testable in-process.
type CLIEnv struct {
	Stdin         io.Reader
	Stdout        io.Writer
	Stderr        io.Writer
	Getenv        func(string) string
	PromptHidden  func(promptText string) (string, error)
	DetectApp     func(explicit string) (string, bool)
	WaitForSignal func(ctx context.Context) os.Signal
}

// DefaultCLIEnv constructs a production CLIEnv wired to standard OS streams and signals.
func DefaultCLIEnv() CLIEnv {
	return CLIEnv{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
		PromptHidden: func(promptText string) (string, error) {
			return PromptHidden(promptText, os.Stderr)
		},
		DetectApp: DetectDesktopApp,
		WaitForSignal: func(ctx context.Context) os.Signal {
			sigCh := make(chan os.Signal, 2)
			signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
			defer signal.Stop(sigCh)
			select {
			case sig := <-sigCh:
				return sig
			case <-ctx.Done():
				return os.Interrupt
			}
		},
	}
}

func (e *CLIEnv) fillDefaults() {
	if e.Stdin == nil {
		e.Stdin = os.Stdin
	}
	if e.Stdout == nil {
		e.Stdout = os.Stdout
	}
	if e.Stderr == nil {
		e.Stderr = os.Stderr
	}
	if e.Getenv == nil {
		e.Getenv = os.Getenv
	}
	if e.PromptHidden == nil {
		errOut := e.Stderr
		e.PromptHidden = func(promptText string) (string, error) {
			return PromptHidden(promptText, errOut)
		}
	}
	if e.DetectApp == nil {
		e.DetectApp = DetectDesktopApp
	}
	if e.WaitForSignal == nil {
		e.WaitForSignal = func(ctx context.Context) os.Signal {
			sigCh := make(chan os.Signal, 2)
			signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
			defer signal.Stop(sigCh)
			select {
			case sig := <-sigCh:
				return sig
			case <-ctx.Done():
				return os.Interrupt
			}
		}
	}
}

func readAllStdinBounded(r io.Reader, maxBytes int64) (string, error) {
	if maxBytes <= 0 {
		maxBytes = MaxBundleBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > maxBytes {
		return "", fmt.Errorf("Stdin bundle exceeds maximum allowed size (%d bytes)", maxBytes)
	}
	return string(data), nil
}

func warnCLIPassphraseExposure(errOut io.Writer) {
	_, _ = fmt.Fprintln(
		errOut,
		"Warning: --passphrase exposes secrets in process listings (ps) and shell history; prefer the interactive prompt or AGY_BYOK_PASSPHRASE.",
	)
}

func warnCLIAPIKeyExposure(errOut io.Writer) {
	_, _ = fmt.Fprintln(
		errOut,
		"Warning: --api-key exposes secrets in process listings (ps) and shell history; prefer --api-key - (stdin) or the interactive prompt.",
	)
}

func resolveLoginAPIKey(parsed *ParsedCLI, env CLIEnv) (string, bool, error) {
	rawKey, hasKey := parsed.ValueFlag("api-key")
	if !hasKey {
		return "", false, nil
	}
	warnCLIAPIKeyExposure(env.Stderr)
	key := strings.TrimSpace(rawKey)
	if key == "-" {
		text, err := readAllStdinBounded(env.Stdin, 16*1024)
		if err != nil {
			return "", true, err
		}
		key = strings.TrimSpace(text)
	}
	if key == "" {
		return "", true, errors.New("Option --api-key cannot be empty")
	}
	return key, true, nil
}

func loadConfigForLogin(destPath string) (map[string]any, map[string]int, error) {
	existing, loadErr := LoadStoredState(destPath)
	if loadErr != nil {
		return nil, nil, fmt.Errorf("refusing to overwrite unreadable config %s: %w", destPath, loadErr)
	}
	cfg := BuildDefaultConfig()
	slotMap := map[string]int{}
	if existing != nil {
		if existing.Config != nil {
			cfg = existing.Config
		}
		if existing.SlotMap != nil {
			slotMap = existing.SlotMap
		}
	}
	return cfg, slotMap, nil
}

func backupConfigBeforeSave(destPath string) error {
	if strings.TrimSpace(destPath) == "" {
		destPath = GetDefaultConfigPath()
	}
	resolved, err := filepath.Abs(destPath)
	if err != nil {
		resolved = destPath
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("refusing to overwrite unreadable config %s: %w", resolved, err)
	}
	bak := resolved + ".bak"
	if err := os.WriteFile(bak, raw, 0o600); err != nil {
		return fmt.Errorf("failed to write config backup %s: %w", bak, err)
	}
	return nil
}

// PrintUsage writes the CLI help screen to out.
func PrintUsage(out io.Writer) {
	_, _ = fmt.Fprintf(out, `Paragrav Desktop Companion Hybrid BYOK Proxy v%s

Usage:
  agy-byok-proxy <command> [options]
  agy-byok-proxy [--host 127.0.0.1] [--port %d] [--config <path>] [--pid-file <path>] [--upstream <urls>]

Commands:
  import <file|->    Import an Android agy-byok-bundle-v1 (encrypted or plaintext)
                     or raw config_json_v1 into local Desktop storage (0600 perms).
                     Options:
                       --passphrase <str>  Bundle passphrase (prefer prompt or AGY_BYOK_PASSPHRASE;
                                           CLI args are visible in process listings & shell history)
                       -c, --config <path> Destination config path
                       --enable            Force BYOK enabled=true on import

  start              Start the strict-loopback CloudCode Hybrid Proxy server.
                     Options:
                       -p, --port <num>    Loopback port (default: %d or AGY_BYOK_PROXY_PORT)
                       --host <loopback>   Loopback bind host (default: 127.0.0.1; non-loopback refused)
                       -c, --config <path> Path to imported config file
                       --upstream <urls>   Comma-separated CloudCode upstream base URLs

  models             List active BYOK models and their M1500..M1649 placeholder slots.
                     Options:
                       -c, --config <path> Path to imported config file
                       --json              Emit machine-readable JSON output

  export [file|-]    Re-export stored BYOK profiles as agy-byok-bundle-v1.
                     Options:
                       --plain             Export unencrypted plaintext bundle
                       --passphrase <str>  Encryption passphrase (prefer prompt or AGY_BYOK_PASSPHRASE)
                       -c, --config <path> Source config file path

  launch             Start/reuse the loopback proxy and launch Paragrav Desktop with CLOUD_CODE_URL.
                     Options:
                       -p, --port <num>    Loopback proxy port (1..65535, default: %d)
                       -c, --config <path> Path to imported BYOK config.json
                       --app <binary>      Path to Paragrav Desktop binary / .app bundle
                       --proxy-only        Start and keep only the proxy running in foreground
                       --upstream <urls>   Comma-separated CloudCode upstream base URLs
                       -- <desktop-args>   Extra arguments passed to Paragrav Desktop

  remote             Run in Remote Desktop mode (ignores SIGHUP, writes 0600 PID file,
                     emits single-line startup JSON on stdout). Also triggered by flag-only invocation.
                     Options:
                       -p, --port <num>    Loopback port (default: %d or AGY_BYOK_PROXY_PORT)
                       --host <loopback>   Loopback bind host (default: 127.0.0.1)
                       -c, --config <path> Path to config.json
                       --pid-file <path>   PID file path (default: <configDir>/proxy.pid)
                       --upstream <urls>   Comma-separated CloudCode upstream base URLs

  help               Show this help message (-h, --help, -v, --version).

Default config path:
  %s
`, ProxyVersion, DefaultProxyPort, DefaultProxyPort, DefaultProxyPort, DefaultProxyPort, GetDefaultConfigPath())
}

var proxyHealthHTTPClient = &http.Client{
	Timeout: 1500 * time.Millisecond,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// CheckProxyHealth queries a loopback proxy's `/health` endpoint and verifies expected service identity.
// The per-start sidecar token is required; a listener that answers without it is not trusted.
func CheckProxyHealth(healthURL string, expectedService string, authToken string) (*HealthResponse, bool) {
	if !IsLoopbackBaseURL(healthURL) {
		return nil, false
	}
	if NormalizeAuthToken(authToken) == "" {
		return nil, false
	}
	// An open listener that answers /health without the secret is not our proxy.
	probe, err := http.NewRequest(http.MethodGet, PublicHealthURL(healthURL), nil)
	if err != nil {
		return nil, false
	}
	probeResp, err := proxyHealthHTTPClient.Do(probe)
	if err != nil {
		return nil, false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(probeResp.Body, 64*1024))
	_ = probeResp.Body.Close()
	if probeResp.StatusCode == http.StatusOK {
		return nil, false
	}

	req, err := http.NewRequest(http.MethodGet, healthURL, nil)
	if err != nil {
		return nil, false
	}
	AttachByokAuth(req, authToken)
	resp, err := proxyHealthHTTPClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, false
	}
	var hr HealthResponse
	if err := json.Unmarshal(body, &hr); err != nil {
		return nil, false
	}
	if !hr.OK {
		return nil, false
	}
	if expectedService != "" && hr.Service != expectedService {
		return nil, false
	}
	return &hr, true
}

func resolveCLIAuthToken(env CLIEnv) (string, error) {
	if env.Getenv != nil {
		if tok := NormalizeAuthToken(env.Getenv(AuthTokenEnv)); tok != "" {
			return tok, nil
		}
	}
	return GenerateAuthToken()
}

func prepareCLIAuthToken(cfgPath string, env CLIEnv) (string, error) {
	tok, err := resolveCLIAuthToken(env)
	if err != nil {
		return "", err
	}
	if err := WriteAuthTokenFile(AuthTokenPathForConfig(cfgPath), tok); err != nil {
		return "", err
	}
	return tok, nil
}

func readCLIAuthToken(cfgPath string, env CLIEnv) string {
	if env.Getenv != nil {
		if tok := NormalizeAuthToken(env.Getenv(AuthTokenEnv)); tok != "" {
			return tok
		}
	}
	tok, err := ReadAuthTokenFile(AuthTokenPathForConfig(cfgPath))
	if err != nil {
		return ""
	}
	return tok
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// DetectDesktopApp auto-detects the Paragrav Desktop binary across Windows, macOS, and Linux,
// retaining upstream Antigravity Desktop install paths as fallback for compatibility.
func DetectDesktopApp(explicitApp string) (string, bool) {
	if trimmed := strings.TrimSpace(explicitApp); trimmed != "" {
		return trimmed, true
	}
	if envBin := strings.TrimSpace(os.Getenv("PARAGRAV_DESKTOP_BIN")); envBin != "" {
		return envBin, true
	}
	// Upstream Desktop fallback environment variable
	if envBin := strings.TrimSpace(os.Getenv("ANTIGRAVITY_DESKTOP_BIN")); envBin != "" {
		return envBin, true
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		var candidates []string
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			candidates = append(candidates, filepath.Join(localAppData, "Programs", "Paragrav", "Paragrav.exe"))
		}
		if progFiles := os.Getenv("ProgramFiles"); progFiles != "" {
			candidates = append(candidates, filepath.Join(progFiles, "Paragrav", "Paragrav.exe"))
		}
		// Upstream Desktop fallback install paths
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			candidates = append(candidates, filepath.Join(localAppData, "Programs", "Antigravity", "Antigravity.exe"))
		}
		if progFiles := os.Getenv("ProgramFiles"); progFiles != "" {
			candidates = append(candidates, filepath.Join(progFiles, "Antigravity", "Antigravity.exe"))
		}
		for _, cand := range candidates {
			if isExecutableFile(cand) {
				return cand, true
			}
		}
	case "darwin":
		candidates := []string{
			"/Applications/Paragrav.app/Contents/MacOS/Paragrav",
		}
		if home != "" {
			candidates = append(candidates, filepath.Join(home, "Applications", "Paragrav.app", "Contents", "MacOS", "Paragrav"))
		}
		// Upstream Desktop fallback install paths
		candidates = append(candidates, "/Applications/Antigravity.app/Contents/MacOS/Antigravity")
		if home != "" {
			candidates = append(candidates, filepath.Join(home, "Applications", "Antigravity.app", "Contents", "MacOS", "Antigravity"))
		}
		for _, cand := range candidates {
			if isExecutableFile(cand) {
				return cand, true
			}
		}
	default:
		if found, err := exec.LookPath("paragrav"); err == nil && found != "" {
			return found, true
		}
		candidates := []string{
			"/usr/bin/paragrav",
			"/opt/Paragrav/paragrav",
		}
		if home != "" {
			candidates = append(candidates, filepath.Join(home, ".local", "bin", "paragrav"))
		}
		for _, cand := range candidates {
			if isExecutableFile(cand) {
				return cand, true
			}
		}
		// Upstream Desktop fallback install paths
		if found, err := exec.LookPath("antigravity"); err == nil && found != "" {
			return found, true
		}
		fallbackCandidates := []string{
			"/usr/bin/antigravity",
			"/opt/Antigravity/antigravity",
		}
		if home != "" {
			fallbackCandidates = append(fallbackCandidates, filepath.Join(home, ".local", "bin", "antigravity"))
		}
		for _, cand := range fallbackCandidates {
			if isExecutableFile(cand) {
				return cand, true
			}
		}
	}
	return "", false
}

func parseUpstreamList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func resolveCLIConfigPath(parsed *ParsedCLI, env CLIEnv) string {
	if cfgFlag, ok := parsed.ValueFlag("config"); ok && strings.TrimSpace(cfgFlag) != "" {
		if abs, err := filepath.Abs(cfgFlag); err == nil {
			return abs
		}
		return cfgFlag
	}
	if env.Getenv != nil {
		if p := strings.TrimSpace(env.Getenv("AGY_BYOK_CONFIG_PATH")); p != "" {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
		if d := strings.TrimSpace(env.Getenv("AGY_BYOK_CONFIG_DIR")); d != "" {
			if abs, err := filepath.Abs(d); err == nil {
				return filepath.Join(abs, "config.json")
			}
			return filepath.Join(d, "config.json")
		}
	}
	return GetDefaultConfigPath()
}

func resolveCLIPort(parsed *ParsedCLI, env CLIEnv) (int, error) {
	if rawPort, ok := parsed.ValueFlag("port"); ok {
		return ParseStrictPort(rawPort)
	}
	if envPort := strings.TrimSpace(env.Getenv("AGY_BYOK_PROXY_PORT")); envPort != "" {
		return ParseStrictPort(envPort)
	}
	return DefaultProxyPort, nil
}

func resolveCLIUpstreams(parsed *ParsedCLI, env CLIEnv) []string {
	if raw, ok := parsed.ValueFlag("upstream"); ok {
		return parseUpstreamList(raw)
	}
	return parseUpstreamList(env.Getenv("AGY_CLOUDCODE_UPSTREAM"))
}

// RunCLI executes the agy-byok-proxy CLI with full command & flag-only remote mode parity.
func RunCLI(ctx context.Context, argv []string, env CLIEnv) error {
	if ctx == nil {
		ctx = context.Background()
	}
	env.fillDefaults()
	parsed, err := ParseCLIArgs(argv)
	if err != nil {
		return err
	}
	if parsed.BoolFlag("version") {
		_, _ = fmt.Fprintln(env.Stdout, ProxyVersion)
		return nil
	}
	if parsed.BoolFlag("help") {
		PrintUsage(env.Stdout)
		return nil
	}

	if len(parsed.Positionals) == 0 {
		// Flag-only invocation (e.g., `--host 127.0.0.1 --port 45269 --config ... --pid-file ...`)
		// runs in remote mode matching `byok-proxy.mjs`.
		_, hasHost := parsed.ValueFlag("host")
		_, hasPort := parsed.ValueFlag("port")
		_, hasConfig := parsed.ValueFlag("config")
		_, hasPidFile := parsed.ValueFlag("pid-file")
		_, hasUpstream := parsed.ValueFlag("upstream")
		if hasHost || hasPort || hasConfig || hasPidFile || hasUpstream {
			return cmdRemote(ctx, parsed, env)
		}
		PrintUsage(env.Stdout)
		return nil
	}

	cmd := parsed.Positionals[0]
	restPos := append([]string{}, parsed.Positionals[1:]...)
	if cmd != "launch" && len(parsed.DashArgs) > 0 {
		restPos = append(restPos, parsed.DashArgs...)
	}

	switch cmd {
	case "help":
		PrintUsage(env.Stdout)
		return nil
	case "import":
		return cmdImport(restPos, parsed, env)
	case "start":
		return cmdStart(ctx, parsed, env)
	case "models":
		return cmdModels(parsed, env)
	case "export":
		return cmdExport(restPos, parsed, env)
	case "launch":
		return cmdLaunch(ctx, parsed, env)
	case "remote":
		return cmdRemote(ctx, parsed, env)
	case "commandcode-login":
		return cmdCommandCodeLogin(ctx, parsed, env)
	case "opencode-login":
		return cmdOpenCodeLogin(ctx, parsed, env)
	default:
		return fmt.Errorf(`Unknown command %q. Run "agy-byok-proxy help" for usage.`, cmd)
	}
}

func cmdCommandCodeLogin(ctx context.Context, parsed *ParsedCLI, env CLIEnv) error {
	var creds *CommandCodeCredentials
	var err error

	if key, hasKey, keyErr := resolveLoginAPIKey(parsed, env); keyErr != nil {
		return keyErr
	} else if hasKey {
		user, valErr := ValidateCommandCodeAPIKey(ctx, CommandCodeAPIBaseURL, key)
		if valErr != nil {
			return valErr
		}
		creds = &CommandCodeCredentials{
			APIKey:          key,
			UserID:          user.UserID,
			UserName:        user.UserName,
			AuthenticatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if creds.UserName == "" {
			creds.UserName = user.Email
		}
	} else if parsed.BoolFlag("import") {
		authPath, hasPath := parsed.ValueFlag("auth-file")
		if !hasPath || strings.TrimSpace(authPath) == "" {
			authPath = ResolveCommandCodeAuthFilePath(env.Getenv("HOME"))
		}
		creds, err = ReadCommandCodeAuthFile(authPath)
		if err != nil {
			return err
		}
		if user, valErr := ValidateCommandCodeAPIKey(ctx, CommandCodeAPIBaseURL, creds.APIKey); valErr == nil {
			if creds.UserID == "" {
				creds.UserID = user.UserID
			}
			if creds.UserName == "" {
				if user.UserName != "" {
					creds.UserName = user.UserName
				} else {
					creds.UserName = user.Email
				}
			}
		}
	} else {
		creds, err = RunCommandCodeBrowserLogin(ctx, CommandCodeLoginOptions{
			StudioBaseURL: CommandCodeStudioURL,
			APIBaseURL:    CommandCodeAPIBaseURL,
			OnLoginURL: func(loginURL string) {
				fmt.Fprintf(env.Stderr, "Open this URL to sign in with CommandCode:\n  %s\n", loginURL)
			},
		})
		if err != nil {
			return err
		}
	}

	destPath := resolveCLIConfigPath(parsed, env)
	cfg, slotMap, loadErr := loadConfigForLogin(destPath)
	if loadErr != nil {
		return loadErr
	}
	cfg = MigrateAndNormalizeConfig(cfg)

	displayName := "CommandCode Account"
	if creds.UserName != "" {
		displayName = "CommandCode (" + creds.UserName + ")"
	}
	defaultModels := []any{}
	if defProvs, ok := BuildDefaultConfig()["providers"].(map[string]any); ok {
		if ccProv, ok := defProvs["commandcode"].(map[string]any); ok {
			if dm, ok := ccProv["models"].([]any); ok {
				defaultModels = dm
			}
		}
	}

	profiles, _ := cfg["profiles"].([]any)
	updated := false
	for i, raw := range profiles {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(asString(p["providerId"]), "commandcode") {
			p["name"] = displayName
			p["apiKey"] = creds.APIKey
			p["baseUrl"] = CommandCodeAPIBaseURL
			p["wireProtocol"] = "commandcode"
			p["enabled"] = true
			profiles[i] = p
			cfg["activeProfileId"] = asString(p["id"])
			updated = true
			break
		}
	}
	if !updated {
		newID := "prof_commandcode"
		profiles = append(profiles, map[string]any{
			"id":            newID,
			"name":          displayName,
			"providerId":    "commandcode",
			"apiKey":        creds.APIKey,
			"baseUrl":       CommandCodeAPIBaseURL,
			"wireProtocol":  "commandcode",
			"enabled":       true,
			"priority":      len(profiles),
			"customHeaders": map[string]any{},
			"models":        defaultModels,
		})
		cfg["activeProfileId"] = newID
	}
	cfg["profiles"] = profiles
	cfg["activeProvider"] = "commandcode"
	if parsed.BoolFlag("enable") {
		cfg["enabled"] = true
	}

	if err := backupConfigBeforeSave(destPath); err != nil {
		return err
	}
	saved, err := SaveStoredState(destPath, cfg, slotMap)
	if err != nil {
		return err
	}
	if parsed.BoolFlag("json") {
		out := map[string]any{
			"ok":         true,
			"configPath": saved.FilePath,
			"userName":   creds.UserName,
			"userId":     creds.UserID,
			"keyName":    creds.KeyName,
		}
		b, _ := json.Marshal(out)
		fmt.Fprintln(env.Stdout, string(b))
		return nil
	}
	fmt.Fprintf(env.Stdout, "Connected CommandCode account: %s\nSaved to: %s\n", displayName, saved.FilePath)
	return nil
}

func cmdOpenCodeLogin(ctx context.Context, parsed *ParsedCLI, env CLIEnv) error {
	var creds *OpenCodeCredentials
	var err error

	if key, hasKey, keyErr := resolveLoginAPIKey(parsed, env); keyErr != nil {
		return keyErr
	} else if hasKey {
		creds, err = ValidateOpenCodeAPIKey(ctx, OpenCodeModelsURL, key)
		if err != nil {
			return err
		}
	} else {
		authPath, hasPath := parsed.ValueFlag("auth-file")
		if !hasPath || strings.TrimSpace(authPath) == "" {
			authPath = ResolveOpenCodeAuthFilePath(env.Getenv("HOME"))
		}
		creds, err = ReadOpenCodeAuthFile(authPath)
		if err != nil {
			return err
		}
		if validated, valErr := ValidateOpenCodeAPIKey(ctx, OpenCodeModelsURL, creds.APIKey); valErr == nil {
			if creds.AuthenticatedAt == "" {
				creds.AuthenticatedAt = validated.AuthenticatedAt
			}
			if creds.Email == "" {
				creds.Email = validated.Email
			}
		}
	}

	destPath := resolveCLIConfigPath(parsed, env)
	cfg, slotMap, loadErr := loadConfigForLogin(destPath)
	if loadErr != nil {
		return loadErr
	}
	cfg = MigrateAndNormalizeConfig(cfg)

	displayName := "OpenCode Account"
	if creds.Email != "" {
		displayName = "OpenCode (" + creds.Email + ")"
	} else if creds.UserName != "" {
		displayName = "OpenCode (" + creds.UserName + ")"
	}
	defaultModels := []any{}
	if defProvs, ok := BuildDefaultConfig()["providers"].(map[string]any); ok {
		if ocProv, ok := defProvs["opencode"].(map[string]any); ok {
			if dm, ok := ocProv["models"].([]any); ok {
				defaultModels = dm
			}
		}
	}

	profiles, _ := cfg["profiles"].([]any)
	updated := false
	for i, raw := range profiles {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(asString(p["providerId"]), "opencode") {
			p["name"] = displayName
			p["apiKey"] = creds.APIKey
			p["baseUrl"] = OpenCodeAPIBaseURL
			p["wireProtocol"] = "openai"
			p["enabled"] = true
			if creds.Email != "" {
				p["openCodeEmail"] = creds.Email
			}
			profiles[i] = p
			cfg["activeProfileId"] = asString(p["id"])
			updated = true
			break
		}
	}
	if !updated {
		newID := "prof_opencode"
		profiles = append(profiles, map[string]any{
			"id":               newID,
			"name":             displayName,
			"providerId":       "opencode",
			"apiKey":           creds.APIKey,
			"baseUrl":          OpenCodeAPIBaseURL,
			"wireProtocol":     "openai",
			"enabled":          true,
			"priority":         len(profiles),
			"customHeaders":    map[string]any{},
			"models":           defaultModels,
			"openCodeEmail":    creds.Email,
			"openCodeUserId":   creds.UserID,
			"openCodeUserName": creds.UserName,
		})
		cfg["activeProfileId"] = newID
	}
	cfg["profiles"] = profiles
	cfg["activeProvider"] = "opencode"
	if parsed.BoolFlag("enable") {
		cfg["enabled"] = true
	}

	if err := backupConfigBeforeSave(destPath); err != nil {
		return err
	}
	saved, err := SaveStoredState(destPath, cfg, slotMap)
	if err != nil {
		return err
	}
	if parsed.BoolFlag("json") {
		out := map[string]any{
			"ok":         true,
			"configPath": saved.FilePath,
			"email":      creds.Email,
			"userName":   creds.UserName,
			"userId":     creds.UserID,
		}
		b, _ := json.Marshal(out)
		fmt.Fprintln(env.Stdout, string(b))
		return nil
	}
	fmt.Fprintf(env.Stdout, "Connected OpenCode account: %s\nSaved to: %s\n", displayName, saved.FilePath)
	return nil
}

func cmdImport(positionals []string, parsed *ParsedCLI, env CLIEnv) error {
	if len(positionals) == 0 || positionals[0] == "" {
		return errors.New("Usage: agy-byok-proxy import <bundle.json|-> [--passphrase <pass>] [--config <dest>]")
	}
	inputArg := positionals[0]
	var rawText string
	if inputArg == "-" {
		var err error
		rawText, err = readAllStdinBounded(env.Stdin, MaxBundleBytes)
		if err != nil {
			return err
		}
	} else {
		absIn, err := filepath.Abs(inputArg)
		if err != nil {
			absIn = inputArg
		}
		f, err := os.Open(absIn)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("Input file not found: %s", absIn)
			}
			return err
		}
		info, statErr := f.Stat()
		if statErr != nil {
			_ = f.Close()
			return statErr
		}
		if info.IsDir() {
			_ = f.Close()
			return fmt.Errorf("Input path is a directory: %s", absIn)
		}
		if info.Size() > MaxBundleBytes {
			_ = f.Close()
			return fmt.Errorf("Input file exceeds maximum allowed bundle size (%d bytes): %s", MaxBundleBytes, absIn)
		}
		rawBytes, readErr := io.ReadAll(io.LimitReader(f, MaxBundleBytes+1))
		_ = f.Close()
		if readErr != nil {
			return readErr
		}
		defer zeroBytes(rawBytes)
		if len(rawBytes) > MaxBundleBytes {
			return fmt.Errorf("Input file exceeds maximum allowed bundle size (%d bytes): %s", MaxBundleBytes, absIn)
		}
		rawText = string(rawBytes)
	}

	var preParsedAny any
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawText)), &preParsedAny); err != nil {
		return fmt.Errorf("Input file is not valid JSON: %v", err)
	}
	preParsed, ok := preParsedAny.(map[string]any)
	if !ok || preParsed == nil {
		return errors.New("Bundle root must be a JSON object")
	}

	passphrase := ""
	if pFlag, hasPass := parsed.ValueFlag("passphrase"); hasPass {
		warnCLIPassphraseExposure(env.Stderr)
		passphrase = pFlag
	} else if envPass := env.Getenv("AGY_BYOK_PASSPHRASE"); envPass != "" {
		passphrase = envPass
	} else if IsEncryptedBundleObject(preParsed) {
		var err error
		passphrase, err = env.PromptHidden("Enter bundle passphrase: ")
		if err != nil {
			return err
		}
	}

	imported, err := ParseImportObject(preParsed, passphrase)
	if err != nil {
		return err
	}
	if parsed.BoolFlag("enable") {
		imported.Config["enabled"] = true
	}

	destPath := resolveCLIConfigPath(parsed, env)
	slotMapCopy := make(map[string]int, len(imported.SlotMap))
	for k, v := range imported.SlotMap {
		slotMapCopy[k] = v
	}
	health := NewAiProfileHealth()
	entries, _ := BuildActiveByokEntries(imported.Config, slotMapCopy, health, time.Now().UnixMilli())

	saved, err := SaveStoredState(destPath, imported.Config, slotMapCopy)
	if err != nil {
		return err
	}

	allSpecs := ExtractSpecs(imported.Config)
	usable := FilterUsableSpecs(allSpecs)

	encLabel := " (plaintext)"
	if imported.Encrypted {
		encLabel = " (AES-256-GCM encrypted)"
	}
	enabledStr := "no"
	if asBool(imported.Config["enabled"], false) {
		enabledStr = "yes"
	}

	_, _ = fmt.Fprintln(env.Stdout, "Imported BYOK bundle successfully!")
	_, _ = fmt.Fprintf(env.Stdout, "  Source format:   %s%s\n", imported.SourceFormat, encLabel)
	_, _ = fmt.Fprintf(env.Stdout, "  Saved to:        %s (mode 0600 on POSIX)\n", saved.FilePath)
	_, _ = fmt.Fprintf(env.Stdout, "  BYOK enabled:    %s\n", enabledStr)
	_, _ = fmt.Fprintf(env.Stdout, "  Profiles:        %d usable / %d total\n", len(usable), len(allSpecs))
	_, _ = fmt.Fprintf(env.Stdout, "  Active slots:    %d (MODEL_PLACEHOLDER_M1500..M1649)\n", len(entries))
	if !asBool(imported.Config["enabled"], false) && len(usable) > 0 {
		_, _ = fmt.Fprintln(env.Stdout, "  Note: BYOK is disabled in the imported config. Re-run with --enable to activate.")
	}
	return nil
}

func cmdModels(parsed *ParsedCLI, env CLIEnv) error {
	cfgPath := resolveCLIConfigPath(parsed, env)
	loaded, err := LoadStoredState(cfgPath)
	if err != nil {
		return err
	}
	health := NewAiProfileHealth()
	slotMapCopy := make(map[string]int, len(loaded.SlotMap))
	for k, v := range loaded.SlotMap {
		slotMapCopy[k] = v
	}
	entries, _ := BuildActiveByokEntries(loaded.Config, slotMapCopy, health, time.Now().UnixMilli())

	if parsed.BoolFlag("json") {
		type jsonModelRow struct {
			Slot             int     `json:"slot"`
			EnumName         string  `json:"enumName"`
			ModelKey         string  `json:"modelKey"`
			DisplayName      string  `json:"displayName"`
			ProfileID        string  `json:"profileId"`
			ProfileName      string  `json:"profileName"`
			ProviderID       string  `json:"providerId"`
			WireProtocol     string  `json:"wireProtocol"`
			RawModelID       string  `json:"rawModelId"`
			Effort           *string `json:"effort"`
			SupportsThinking bool    `json:"supportsThinking"`
			Disabled         bool    `json:"disabled"`
		}
		safeEntries := make([]jsonModelRow, 0, len(entries))
		for _, e := range entries {
			var effPtr *string
			if e.Effort != "" {
				ef := e.Effort
				effPtr = &ef
			}
			safeEntries = append(safeEntries, jsonModelRow{
				Slot:             e.Slot,
				EnumName:         e.EnumName,
				ModelKey:         e.ModelKey,
				DisplayName:      e.DisplayName,
				ProfileID:        e.ProfileID,
				ProfileName:      e.ProfileName,
				ProviderID:       e.ProviderID,
				WireProtocol:     e.WireProtocol,
				RawModelID:       e.RawModelID,
				Effort:           effPtr,
				SupportsThinking: e.SupportsThinking,
				Disabled:         e.Disabled,
			})
		}
		outObj := map[string]any{
			"configPath":        loaded.FilePath,
			"exists":            loaded.Exists,
			"byokEnabled":       asBool(loaded.Config["enabled"], false),
			"multiProviderMode": asBool(loaded.Config["multiProviderMode"], false),
			"count":             len(safeEntries),
			"models":            safeEntries,
		}
		b, err := marshalJSONIndentNoEscape(outObj)
		if err != nil {
			return err
		}
		_, _ = env.Stdout.Write(b)
		return nil
	}

	if !loaded.Exists {
		_, _ = fmt.Fprintf(env.Stdout, "No imported config found at %s\n", loaded.FilePath)
		_, _ = fmt.Fprintln(env.Stdout, "Run: agy-byok-proxy import <android-export.json>")
		return nil
	}

	allSpecs := ExtractSpecs(loaded.Config)
	usable := FilterUsableSpecs(allSpecs)
	enabledStr := "no"
	if asBool(loaded.Config["enabled"], false) {
		enabledStr = "yes"
	}
	multiStr := "off"
	if asBool(loaded.Config["multiProviderMode"], false) {
		multiStr = "on"
	}
	_, _ = fmt.Fprintf(env.Stdout, "Config: %s\n", loaded.FilePath)
	_, _ = fmt.Fprintf(env.Stdout, "BYOK enabled: %s | Profiles: %d/%d usable | Multi-provider: %s\n", enabledStr, len(usable), len(allSpecs), multiStr)
	if len(entries) == 0 {
		_, _ = fmt.Fprintln(env.Stdout, "No active BYOK models will be injected.")
		return nil
	}
	_, _ = fmt.Fprintln(env.Stdout, "")
	_, _ = fmt.Fprintln(env.Stdout, "SLOT   PROTOCOL   DISPLAY NAME                           SYNTHETIC MODEL KEY")
	_, _ = fmt.Fprintln(env.Stdout, "-----  ---------  -------------------------------------  ----------------------------------------")
	for _, e := range entries {
		slotStr := fmt.Sprintf("%-5s", fmt.Sprintf("M%d", e.Slot))
		protoStr := fmt.Sprintf("%-9s", e.WireProtocol)
		nameRunes := []rune(e.DisplayName)
		nameStr := e.DisplayName
		if len(nameRunes) > 37 {
			nameStr = string(nameRunes[:34]) + "..."
		} else {
			nameStr = fmt.Sprintf("%-37s", e.DisplayName)
		}
		_, _ = fmt.Fprintf(env.Stdout, "%s  %s  %s  %s\n", slotStr, protoStr, nameStr, e.ModelKey)
	}
	return nil
}

func cmdExport(positionals []string, parsed *ParsedCLI, env CLIEnv) error {
	outArg := "-"
	if len(positionals) > 0 && positionals[0] != "" {
		outArg = positionals[0]
	}
	cfgPath := resolveCLIConfigPath(parsed, env)
	loaded, err := LoadStoredState(cfgPath)
	if err != nil {
		return err
	}
	if !loaded.Exists {
		return fmt.Errorf("No imported config found at %s", loaded.FilePath)
	}

	var bundleObj any
	encrypted := false
	if parsed.BoolFlag("plain") {
		plain, err := CreatePlainBundle(loaded.Config, loaded.SlotMap, "")
		if err != nil {
			return err
		}
		bundleObj = plain
		_, _ = fmt.Fprintln(env.Stderr, "Warning: exporting UNENCRYPTED plaintext bundle containing API keys.")
	} else {
		passphrase := ""
		if pFlag, hasPass := parsed.ValueFlag("passphrase"); hasPass {
			warnCLIPassphraseExposure(env.Stderr)
			passphrase = pFlag
		} else if envPass := env.Getenv("AGY_BYOK_PASSPHRASE"); envPass != "" {
			passphrase = envPass
		} else {
			p1, err := env.PromptHidden("Enter passphrase to encrypt bundle: ")
			if err != nil {
				return err
			}
			if p1 == "" {
				return errors.New("Passphrase cannot be empty (use --plain for unencrypted export).")
			}
			p2, err := env.PromptHidden("Confirm passphrase: ")
			if err != nil {
				return err
			}
			if p1 != p2 {
				return errors.New("Passphrases do not match.")
			}
			passphrase = p1
		}
		enc, err := EncryptBundle(EncryptBundleOptions{
			Config:     loaded.Config,
			SlotMap:    loaded.SlotMap,
			Passphrase: passphrase,
		})
		if err != nil {
			return err
		}
		bundleObj = enc
		encrypted = true
	}

	if outArg == "-" {
		b, err := marshalJSONIndentNoEscape(bundleObj)
		if err != nil {
			return err
		}
		_, err = env.Stdout.Write(b)
		return err
	}

	saved, err := WriteSecretJSONFile(outArg, bundleObj)
	if err != nil {
		return err
	}
	kind := "plaintext"
	if encrypted {
		kind = "encrypted"
	}
	_, _ = fmt.Fprintf(env.Stdout, "Exported %s (%s) to %s\n", BundleFormat, kind, saved)
	return nil
}

func cmdStart(ctx context.Context, parsed *ParsedCLI, env CLIEnv) error {
	port, err := resolveCLIPort(parsed, env)
	if err != nil {
		return err
	}
	hostFlag, _ := parsed.ValueFlag("host")
	host, err := NormalizeLoopbackHost(hostFlag)
	if err != nil {
		return err
	}
	cfgPath := resolveCLIConfigPath(parsed, env)
	cloudCodeHosts := resolveCLIUpstreams(parsed, env)

	loaded, err := LoadStoredState(cfgPath)
	if err != nil {
		return err
	}

	authToken, err := prepareCLIAuthToken(cfgPath, env)
	if err != nil {
		return err
	}

	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:           host,
		Port:           port,
		ServiceName:    ServiceDesktop,
		ConfigPath:     cfgPath,
		CloudCodeHosts: cloudCodeHosts,
		AuthToken:      authToken,
	})
	if err != nil {
		return err
	}

	info, err := proxy.Start()
	if err != nil {
		return err
	}

	cfg, slotMap, _ := proxy.GetState()
	allSpecs := ExtractSpecs(cfg)
	usable := FilterUsableSpecs(allSpecs)
	entries, _ := BuildActiveByokEntries(cfg, slotMap, proxy.Health(), time.Now().UnixMilli())
	cfgStatus := "not yet imported"
	if loaded.Exists {
		cfgStatus = "loaded"
	}

	_, _ = fmt.Fprintf(env.Stdout, "Paragrav Desktop Companion BYOK Proxy v%s\n", ProxyVersion)
	_, _ = fmt.Fprintf(env.Stdout, "  Listen:         %s\n", info.ListenURL)
	_, _ = fmt.Fprintf(env.Stdout, "  CLOUD_CODE_URL: %s\n", info.CloudCodeURL)
	_, _ = fmt.Fprintf(env.Stdout, "  Health:         %s\n", info.HealthURL)
	_, _ = fmt.Fprintf(env.Stdout, "  Config:         %s (%s)\n", cfgPath, cfgStatus)
	_, _ = fmt.Fprintf(env.Stdout, "  BYOK status:    enabled=%v, usableProfiles=%d, activeSlots=%d\n", asBool(cfg["enabled"], false), len(usable), len(entries))
	_, _ = fmt.Fprintln(env.Stdout, "")
	_, _ = fmt.Fprintln(env.Stdout, "Launch Paragrav Desktop with:")
	_, _ = fmt.Fprintf(env.Stdout, "  CLOUD_CODE_URL=%s\n", info.CloudCodeURL)
	_, _ = fmt.Fprintln(env.Stdout, "Press Ctrl+C to stop.")

	sig := env.WaitForSignal(ctx)
	_, _ = fmt.Fprintf(env.Stdout, "\nReceived %v; shutting down Desktop BYOK Proxy...\n", sig)
	_ = proxy.Stop(250 * time.Millisecond)
	return nil
}

func sameFilesystemPath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func withEnvOverride(environ []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if runtime.GOOS == "windows" {
			if len(entry) >= len(prefix) && strings.EqualFold(entry[:len(prefix)], prefix) {
				continue
			}
		} else if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, prefix+value)
}

func cmdLaunch(ctx context.Context, parsed *ParsedCLI, env CLIEnv) error {
	port, err := resolveCLIPort(parsed, env)
	if err != nil {
		return err
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("Invalid port '%d'. Expected an integer in 1..65535.", port)
	}

	if parsed.BoolFlag("proxy-only") {
		return cmdStart(ctx, parsed, env)
	}

	hostFlag, _ := parsed.ValueFlag("host")
	host, err := NormalizeLoopbackHost(hostFlag)
	if err != nil {
		return err
	}
	hostDisplay := host
	if hostDisplay == "::1" {
		hostDisplay = "[::1]"
	}

	reqConfigPath, hasExplicitConfig := parsed.ValueFlag("config")
	if !hasExplicitConfig {
		if envCfg := strings.TrimSpace(env.Getenv("AGY_BYOK_CONFIG_PATH")); envCfg != "" {
			reqConfigPath = envCfg
			hasExplicitConfig = true
		}
	}
	cfgPath := resolveCLIConfigPath(parsed, env)
	cloudCodeHosts := resolveCLIUpstreams(parsed, env)

	healthURL := fmt.Sprintf("http://%s:%d/health", hostDisplay, port)
	cloudCodeURL := fmt.Sprintf("http://%s:%d/cloudcode", hostDisplay, port)
	reuseToken := readCLIAuthToken(cfgPath, env)

	var ownProxy *HybridProxyServer
	if existingHealth, ok := CheckProxyHealth(healthURL, ServiceDesktop, reuseToken); ok {
		if existingHealth.CloudCodeURL != "" {
			cloudCodeURL = existingHealth.CloudCodeURL
		} else {
			cloudCodeURL = BuildAuthenticatedCloudCodeURL(host, port, reuseToken)
		}
		_, _ = fmt.Fprintf(env.Stdout, "[agy-byok-proxy] Reusing already-running healthy proxy at %s\n", healthURL)
		if hasExplicitConfig && strings.TrimSpace(reqConfigPath) != "" {
			resolvedReq, absErr := filepath.Abs(reqConfigPath)
			if absErr != nil {
				resolvedReq = reqConfigPath
			}
			runningCfg := existingHealth.ConfigPath
			if !sameFilesystemPath(runningCfg, resolvedReq) {
				shown := runningCfg
				if shown == "" {
					shown = "<unknown>"
				}
				_, _ = fmt.Fprintf(
					env.Stderr,
					"Warning: Running proxy at %s is using config '%s', not requested --config '%s'.\n         Stop the existing proxy or pass a different --port to use the requested config.\n",
					healthURL,
					shown,
					resolvedReq,
				)
			}
		}
	} else {
		authToken, tokErr := prepareCLIAuthToken(cfgPath, env)
		if tokErr != nil {
			return tokErr
		}
		p, err := NewHybridProxyServer(ServerOptions{
			Host:           host,
			Port:           port,
			ServiceName:    ServiceDesktop,
			ConfigPath:     cfgPath,
			CloudCodeHosts: cloudCodeHosts,
			AuthToken:      authToken,
		})
		if err != nil {
			return err
		}
		info, startErr := p.Start()
		if startErr != nil {
			return startErr
		}
		cloudCodeURL = info.CloudCodeURL
		ownProxy = p
		defer func() {
			_ = ownProxy.Stop(250 * time.Millisecond)
		}()
		if _, ok := CheckProxyHealth(healthURL, ServiceDesktop, authToken); !ok {
			return fmt.Errorf("Proxy failed health check at %s", healthURL)
		}
		_, _ = fmt.Fprintf(env.Stdout, "[agy-byok-proxy] Healthy at %s\n", healthURL)
	}

	_, _ = fmt.Fprintf(env.Stdout, "[agy-byok-proxy] CLOUD_CODE_URL=%s\n", cloudCodeURL)

	explicitApp, _ := parsed.ValueFlag("app")
	if explicitApp == "" {
		explicitApp = strings.TrimSpace(env.Getenv("PARAGRAV_DESKTOP_BIN"))
	}
	if explicitApp == "" {
		explicitApp = strings.TrimSpace(env.Getenv("ANTIGRAVITY_DESKTOP_BIN"))
	}
	detectedApp, found := env.DetectApp(explicitApp)
	if found && detectedApp != "" {
		_, _ = fmt.Fprintf(env.Stdout, "[agy-byok-proxy] Launching Paragrav Desktop: %s\n", detectedApp)
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" && strings.HasSuffix(detectedApp, ".app") {
			openArgs := append([]string{"-W", "-a", detectedApp, "--args"}, parsed.DashArgs...)
			cmd = exec.CommandContext(ctx, "open", openArgs...)
		} else {
			cmd = exec.CommandContext(ctx, detectedApp, parsed.DashArgs...)
		}
		cmd.Env = withEnvOverride(os.Environ(), "CLOUD_CODE_URL", cloudCodeURL)
		cmd.Stdout = env.Stdout
		cmd.Stderr = env.Stderr
		cmd.Stdin = env.Stdin
		return cmd.Run()
	}

	_, _ = fmt.Fprintln(env.Stdout, "")
	_, _ = fmt.Fprintln(env.Stdout, "Paragrav Desktop binary was not auto-detected.")
	_, _ = fmt.Fprintln(env.Stdout, "Launch Paragrav Desktop from another terminal with:")
	if runtime.GOOS == "windows" {
		_, _ = fmt.Fprintf(env.Stdout, "  $env:CLOUD_CODE_URL = %q; & \"<path-to-Paragrav.exe>\"\n", cloudCodeURL)
	} else {
		_, _ = fmt.Fprintf(env.Stdout, "  CLOUD_CODE_URL=%q paragrav\n", cloudCodeURL)
	}
	_, _ = fmt.Fprintln(env.Stdout, "")
	if ownProxy != nil {
		_, _ = fmt.Fprintf(env.Stdout, "Proxy is running (PID %d). Press Ctrl+C to stop.\n", os.Getpid())
		_ = env.WaitForSignal(ctx)
	}
	return nil
}

// RemoteStartupInfo is the single-line startup JSON emitted by remote mode on stdout.
type RemoteStartupInfo struct {
	OK           bool   `json:"ok"`
	Service      string `json:"service"`
	PID          int    `json:"pid"`
	Port         int    `json:"port"`
	CloudCodeURL string `json:"cloudCodeUrl"`
	HealthURL    string `json:"healthUrl"`
}

func cmdRemote(ctx context.Context, parsed *ParsedCLI, env CLIEnv) error {
	port, err := resolveCLIPort(parsed, env)
	if err != nil {
		return err
	}
	hostFlag, _ := parsed.ValueFlag("host")
	host, err := NormalizeLoopbackHost(hostFlag)
	if err != nil {
		return err
	}
	cfgPath := resolveCLIConfigPath(parsed, env)
	pidFile, hasPid := parsed.ValueFlag("pid-file")
	if hasPid && strings.TrimSpace(pidFile) != "" {
		if abs, absErr := filepath.Abs(pidFile); absErr == nil {
			pidFile = abs
		}
	} else {
		pidFile = filepath.Join(filepath.Dir(cfgPath), "proxy.pid")
	}
	cloudCodeHosts := resolveCLIUpstreams(parsed, env)

	// Ignore SIGHUP on Unix so closing a setup PTY never terminates the detached loopback proxy.
	ignoreSIGHUP()

	authToken, err := prepareCLIAuthToken(cfgPath, env)
	if err != nil {
		return err
	}

	proxy, err := NewHybridProxyServer(ServerOptions{
		Host:           host,
		Port:           port,
		ServiceName:    ServiceRemote,
		ConfigPath:     cfgPath,
		CloudCodeHosts: cloudCodeHosts,
		AuthToken:      authToken,
	})
	if err != nil {
		return err
	}

	info, err := proxy.Start()
	if err != nil {
		return err
	}
	if pidErr := WritePIDFile(pidFile); pidErr != nil {
		_, _ = fmt.Fprintf(env.Stderr, "Warning: failed to write PID file %s: %s\n", pidFile, RedactSecrets(pidErr.Error()))
	}
	defer RemoveOwnPIDFile(pidFile)

	startup := RemoteStartupInfo{
		OK:           true,
		Service:      ServiceRemote,
		PID:          os.Getpid(),
		Port:         info.Port,
		CloudCodeURL: info.CloudCodeURL,
		HealthURL:    info.HealthURL,
	}
	line, err := marshalJSONNoEscape(startup)
	if err != nil {
		_ = proxy.Stop(250 * time.Millisecond)
		return err
	}
	_, _ = fmt.Fprintln(env.Stdout, string(line))

	_ = env.WaitForSignal(ctx)
	_ = proxy.Stop(250 * time.Millisecond)
	return nil
}

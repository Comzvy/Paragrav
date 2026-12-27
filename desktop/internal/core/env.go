package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
)

const gatewayTokenHeader = "X-Agy-Gateway-Token"

// LaunchOptions controls CLI flag assembly for language_server.exe.
type LaunchOptions struct {
	CorePort               int
	CoreHTTPPort           int
	GatewayPort            int
	GatewayToken           string
	WebDir                 string
	GeminiDir              string
	CSRFToken              string
	CoreVersion            string
	UseLocalCloudCodeProxy *bool // nil defaults to true when GatewayPort > 0
}

// EnvOptions controls isolated child process environment assembly for
// language_server.exe.
type EnvOptions struct {
	Paths        *config.Paths
	Tokens       *config.SessionTokens
	GatewayPort  int
	GatewayToken string
	BYOKConfig   map[string]any
	HybridMode   *bool  // nil = auto-detect from isolated OAuth token files under Paths.GeminiDir
	CoreBinDir   string // directory holding language_server.exe + agy-desktop-rtc.exe + agy-desktop-helper.exe
}

// BuildLaunchArgs constructs the language_server.exe CLI arguments gated by
// dynamically probed FlagCapabilities so unsupported flags are never emitted.
func BuildLaunchArgs(caps *FlagCapabilities, opts LaunchOptions) []string {
	if caps == nil {
		caps = &FlagCapabilities{
			HTTPSServerPort:   true,
			CloudCodeEndpoint: true,
		}
	}
	coreVer := strings.TrimSpace(opts.CoreVersion)
	if coreVer == "" {
		coreVer = config.CoreVersion
	}

	args := make([]string, 0, 28)
	args = append(args,
		"--standalone",
		"--override_ide_name", "antigravity",
		"--subclient_type", "hub",
		"--override_ide_version", coreVer,
		"--override_user_agent_name", "antigravity",
	)

	if caps.HTTPSServerPort && opts.CorePort > 0 {
		args = append(args, "--https_server_port", strconv.Itoa(opts.CorePort))
	}
	if caps.HTTPServerPort && opts.CoreHTTPPort > 0 {
		args = append(args, "--http_server_port", strconv.Itoa(opts.CoreHTTPPort))
	}

	args = append(args, "--app_data_dir", "antigravity-app")

	if webDir := strings.TrimSpace(opts.WebDir); webDir != "" {
		args = append(args, "--web_bundle_path", webDir)
	}
	useCloudCodeProxy := true
	if opts.UseLocalCloudCodeProxy != nil {
		useCloudCodeProxy = *opts.UseLocalCloudCodeProxy
	}
	if caps.CloudCodeEndpoint && useCloudCodeProxy && opts.GatewayPort > 0 {
		args = append(args, "--cloud_code_endpoint", byok.BuildCloudCodeEndpointURL(opts.GatewayPort, opts.GatewayToken, 0))
	}
	if caps.GeminiDir && strings.TrimSpace(opts.GeminiDir) != "" {
		args = append(args, "--gemini_dir", opts.GeminiDir)
	}
	if caps.ExitOnStdinClose {
		args = append(args, "--exit_on_stdin_close")
	}
	if caps.CSRFToken && strings.TrimSpace(opts.CSRFToken) != "" {
		args = append(args, "--csrf_token", opts.CSRFToken)
	}
	if caps.EnableSidecars {
		args = append(args, "--enable_sidecars")
	}
	if caps.ReadHubAuthSecretFromStdin {
		args = append(args, "--read_hub_auth_secret_from_stdin")
	}
	return args
}

// IsValidOAuthTokenJSON returns true when rawJSON contains a non-null "token"
// object with a non-empty "access_token" or "refresh_token" (rejecting the
// core's `{"token":null}` logged-out placeholder, matching OAuthTokenStore.kt).
func IsValidOAuthTokenJSON(rawJSON string) bool {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil || root == nil {
		return false
	}
	tokObj, ok := root["token"].(map[string]any)
	if !ok || tokObj == nil {
		return false
	}
	access, _ := tokObj["access_token"].(string)
	refresh, _ := tokObj["refresh_token"].(string)
	return strings.TrimSpace(access) != "" || strings.TrimSpace(refresh) != ""
}

func hasValidOAuthTokenFile(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 64*1024 {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return IsValidOAuthTokenJSON(string(raw))
}

// HasIsolatedOAuthToken returns true if a real (non-placeholder) Google OAuth
// token exists inside Paragrav's isolated GeminiDir (never inspecting host
// `~/.gemini`). Matches OAuthTokenStore.kt: unified token requires companion
// `-unified-session` flag file; otherwise falls back to legacy token file.
func HasIsolatedOAuthToken(paths *config.Paths) bool {
	if paths == nil {
		return false
	}
	if hasValidOAuthTokenFile(paths.OAuthUnifiedTokenFile) {
		if info, err := os.Stat(paths.OAuthUnifiedSessionFile); err == nil && !info.IsDir() {
			return true
		}
	}
	return hasValidOAuthTokenFile(paths.OAuthLegacyTokenFile)
}

// IsPendingAddGoogleAccount returns true when the isolated Google accounts
// vault (`<GeminiDir>/agy-google-accounts.json`) has `pendingAddAccount: true`.
func IsPendingAddGoogleAccount(paths *config.Paths) bool {
	if paths == nil || strings.TrimSpace(paths.GoogleAccountsFile) == "" {
		return false
	}
	raw, err := os.ReadFile(paths.GoogleAccountsFile)
	if err != nil || len(raw) == 0 {
		return false
	}
	var st struct {
		PendingAddAccount bool `json:"pendingAddAccount"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return false
	}
	return st.PendingAddAccount
}

// IsHybridModeActive returns true when language_server should boot in Google
// OAuth / Hybrid mode (either an active isolated OAuth token exists OR the user
// initiated "+ Add Account" / Sign in with Google), matching AiModelManager.kt.
func IsHybridModeActive(paths *config.Paths) bool {
	return HasIsolatedOAuthToken(paths) || IsPendingAddGoogleAccount(paths)
}

// ShouldUseLocalCloudCodeProxy reports whether language_server in Hybrid Google
// mode should route CloudCode calls through the local Gateway `/cloudcode`
// coexistence proxy (only when BYOK is enabled with at least one usable profile).
func ShouldUseLocalCloudCodeProxy(hybridMode bool, cfg map[string]any) bool {
	if !hybridMode || cfg == nil {
		return false
	}
	enabled, _ := cfg["enabled"].(bool)
	if !enabled {
		return false
	}
	usable := byok.FilterUsableSpecs(byok.ExtractSpecs(cfg))
	return len(usable) > 0
}

// BuildEnvironment builds the isolated environment vector for language_server.exe
// starting from baseEnv (typically os.Environ()), isolating Windows profile and
// temp paths, proxy routing, CSRF token, open-URL hook, and Hybrid vs Pure-BYOK
// gateway configuration.
func BuildEnvironment(baseEnv []string, opts EnvOptions) []string {
	envMap := make(map[string]string, len(baseEnv)+24)
	// Preserve canonical case while deduplicating Windows case-insensitive keys.
	keyCanon := make(map[string]string, len(baseEnv)+24)
	setEnv := func(k, v string) {
		low := strings.ToLower(k)
		if prev, exists := keyCanon[low]; exists && prev != k {
			delete(envMap, prev)
		}
		keyCanon[low] = k
		envMap[k] = v
	}
	unsetEnv := func(k string) {
		low := strings.ToLower(k)
		if prev, exists := keyCanon[low]; exists {
			delete(envMap, prev)
			delete(keyCanon, low)
		}
	}

	for _, entry := range baseEnv {
		idx := strings.IndexByte(entry, '=')
		if idx <= 0 {
			continue
		}
		k := entry[:idx]
		v := entry[idx+1:]
		setEnv(k, v)
	}

	// Strict Windows path isolation: child processes NEVER read/write host %USERPROFILE%\.gemini.
	if opts.Paths != nil {
		homeDir := filepath.Clean(opts.Paths.HomeDir)
		setEnv("USERPROFILE", homeDir)
		setEnv("HOME", homeDir)

		vol := filepath.VolumeName(homeDir)
		if vol != "" {
			homePath := strings.TrimPrefix(homeDir, vol)
			if homePath == "" {
				homePath = string(filepath.Separator)
			}
			setEnv("HOMEDRIVE", vol)
			setEnv("HOMEPATH", homePath)
		} else {
			unsetEnv("HOMEDRIVE")
			setEnv("HOMEPATH", homeDir)
		}

		setEnv("LOCALAPPDATA", filepath.Clean(opts.Paths.DataDir))
		roamingDir := filepath.Join(opts.Paths.DataDir, "roaming")
		_ = os.MkdirAll(roamingDir, 0o755)
		setEnv("APPDATA", roamingDir)

		tmpDir := filepath.Clean(opts.Paths.TmpDir)
		setEnv("TEMP", tmpDir)
		setEnv("TMP", tmpDir)
		setEnv("TMPDIR", tmpDir)
	}

	// Ensure sibling desktop helper binaries (agy-desktop-rtc.exe, agy-desktop-helper.exe)
	// in CoreBinDir are discoverable via PATH as well as executable-relative lookup.
	if binDir := strings.TrimSpace(opts.CoreBinDir); binDir != "" {
		cleanBinDir := filepath.Clean(binDir)
		existingPath := ""
		if canon, ok := keyCanon["path"]; ok {
			existingPath = envMap[canon]
		}
		if existingPath == "" {
			setEnv("PATH", cleanBinDir)
		} else if !strings.Contains(strings.ToLower(existingPath), strings.ToLower(cleanBinDir)) {
			setEnv("PATH", cleanBinDir+string(os.PathListSeparator)+existingPath)
		}
	}

	// CSRF token, open-URL stdout hook, and strict isolated file-based OAuth token
	// storage so language_server.exe NEVER reads/writes host Windows Credential Manager.
	if opts.Tokens != nil && strings.TrimSpace(opts.Tokens.CSRFToken) != "" {
		setEnv("ANTIGRAVITY_SERVER_CSRF_TOKEN", opts.Tokens.CSRFToken)
	}
	setEnv("ANTIGRAVITY_VSCODE_HOST", "1")
	setEnv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")

	gwToken := strings.TrimSpace(opts.GatewayToken)
	if gwToken == "" && opts.Tokens != nil {
		gwToken = strings.TrimSpace(opts.Tokens.GatewayToken)
	}

	// Route outbound HTTP(S) through System Gateway proxy while bypassing loopback.
	if opts.GatewayPort > 0 {
		proxyURL := fmt.Sprintf("http://127.0.0.1:%d", opts.GatewayPort)
		if gwToken != "" {
			proxyURL = fmt.Sprintf("http://agy:%s@127.0.0.1:%d", gwToken, opts.GatewayPort)
		}
		setEnv("HTTP_PROXY", proxyURL)
		setEnv("HTTPS_PROXY", proxyURL)
		setEnv("NO_PROXY", "127.0.0.1,localhost,::1")
	}

	// Apply Hybrid vs Pure-BYOK AI gateway environment variables matching AiModelManager.kt.
	hybridMode := IsHybridModeActive(opts.Paths)
	if opts.HybridMode != nil {
		hybridMode = *opts.HybridMode
	}
	applyBYOKEnvironment(setEnv, unsetEnv, opts.BYOKConfig, hybridMode, opts.GatewayPort, gwToken)

	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	result := make([]string, 0, len(keys))
	for _, k := range keys {
		result = append(result, k+"="+envMap[k])
	}
	return result
}

func applyBYOKEnvironment(
	setEnv func(string, string),
	unsetEnv func(string),
	cfg map[string]any,
	hybridMode bool,
	gwPort int,
	gatewayToken string,
) {
	unsetEnv("AGY_LLM_GATEWAY_MODELS")
	unsetEnv("AGY_LLM_GATEWAY_EXTRA_MODELS")
	unsetEnv("AGY_LLM_GATEWAY_TIER_PRO")
	unsetEnv("AGY_LLM_GATEWAY_TIER_FLASH")
	unsetEnv("AGY_LLM_GATEWAY_TIER_FLASH_LITE")

	if gwPort <= 0 {
		unsetEnv("CLOUD_CODE_URL")
		unsetEnv("AGY_LLM_GATEWAY_URL")
		unsetEnv("AGY_LLM_GATEWAY_WIRE_PROTOCOL")
		unsetEnv("AGY_LLM_GATEWAY_API_KEY")
		unsetEnv("AGY_LLM_GATEWAY_HEADERS")
		unsetEnv("GEMINI_API_KEY")
		return
	}

	enabled := false
	if cfg != nil {
		enabled, _ = cfg["enabled"].(bool)
	}
	var allSpecs []byok.ProfileSpec
	var usable []byok.ProfileSpec
	if cfg != nil {
		allSpecs = byok.ExtractSpecs(cfg)
		usable = byok.FilterUsableSpecs(allSpecs)
	}

	if hybridMode {
		if enabled && len(usable) > 0 {
			setEnv("CLOUD_CODE_URL", byok.BuildCloudCodeEndpointURL(gwPort, gatewayToken, 0))
		} else {
			unsetEnv("CLOUD_CODE_URL")
		}
		unsetEnv("AGY_LLM_GATEWAY_URL")
		unsetEnv("AGY_LLM_GATEWAY_WIRE_PROTOCOL")
		unsetEnv("AGY_LLM_GATEWAY_API_KEY")
		unsetEnv("AGY_LLM_GATEWAY_HEADERS")
		unsetEnv("GEMINI_API_KEY")
		return
	}

	unsetEnv("CLOUD_CODE_URL")
	setGatewayAuthHeaders := func() {
		if hdr := buildGatewayAuthHeadersJSON(gatewayToken); hdr != "" {
			setEnv("AGY_LLM_GATEWAY_HEADERS", hdr)
		} else {
			unsetEnv("AGY_LLM_GATEWAY_HEADERS")
		}
	}

	if !enabled || len(usable) == 0 {
		setEnv("AGY_LLM_GATEWAY_URL", fmt.Sprintf("http://127.0.0.1:%d/v1", gwPort))
		setEnv("AGY_LLM_GATEWAY_WIRE_PROTOCOL", "openai")
		setEnv("AGY_LLM_GATEWAY_API_KEY", "agy-local-byok-setup")
		setGatewayAuthHeaders()
		unsetEnv("GEMINI_API_KEY")
		return
	}

	activeProfileID, _ := cfg["activeProfileId"].(string)
	activeSpec := byok.ResolveActiveSpec(usable, allSpecs, activeProfileID)
	autoFailover := true
	if v, ok := cfg["autoFailover"].(bool); ok {
		autoFailover = v
	}
	multiMode, _ := cfg["multiProviderMode"].(bool)
	if activeProvider, _ := cfg["activeProvider"].(string); activeProvider == "multi" {
		multiMode = true
	}

	if shouldUseNativeGenAIGateway(usable, activeSpec, autoFailover, multiMode) {
		setEnv("AGY_LLM_GATEWAY_URL", fmt.Sprintf("http://127.0.0.1:%d", gwPort))
		setEnv("AGY_LLM_GATEWAY_WIRE_PROTOCOL", "genai")
		setEnv("AGY_LLM_GATEWAY_API_KEY", "agy-local-genai-router")
		setGatewayAuthHeaders()
		if activeSpec != nil && strings.TrimSpace(activeSpec.APIKey) != "" {
			setEnv("GEMINI_API_KEY", strings.TrimSpace(activeSpec.APIKey))
		} else {
			unsetEnv("GEMINI_API_KEY")
		}
		return
	}

	setEnv("AGY_LLM_GATEWAY_URL", fmt.Sprintf("http://127.0.0.1:%d/v1", gwPort))
	setEnv("AGY_LLM_GATEWAY_WIRE_PROTOCOL", "openai")
	if multiMode {
		setEnv("AGY_LLM_GATEWAY_API_KEY", "agy-local-multi-router")
	} else {
		setEnv("AGY_LLM_GATEWAY_API_KEY", "agy-local-router")
	}
	setGatewayAuthHeaders()
	unsetEnv("GEMINI_API_KEY")
}

// ResolveGatewayWireProtocol returns the AGY_LLM_GATEWAY_WIRE_PROTOCOL ("openai"
// or "genai") that language_server will launch with in Pure BYOK mode
// (hybridMode == false), or "" in Hybrid Google OAuth mode.
func ResolveGatewayWireProtocol(hybridMode bool, cfg map[string]any) string {
	if hybridMode {
		return ""
	}
	if cfg == nil {
		return "openai"
	}
	enabled, _ := cfg["enabled"].(bool)
	allSpecs := byok.ExtractSpecs(cfg)
	usable := byok.FilterUsableSpecs(allSpecs)
	if !enabled || len(usable) == 0 {
		return "openai"
	}
	activeProfileID, _ := cfg["activeProfileId"].(string)
	activeSpec := byok.ResolveActiveSpec(usable, allSpecs, activeProfileID)
	autoFailover := true
	if v, ok := cfg["autoFailover"].(bool); ok {
		autoFailover = v
	}
	multiMode, _ := cfg["multiProviderMode"].(bool)
	if activeProvider, _ := cfg["activeProvider"].(string); activeProvider == "multi" {
		multiMode = true
	}
	if shouldUseNativeGenAIGateway(usable, activeSpec, autoFailover, multiMode) {
		return "genai"
	}
	return "openai"
}

func shouldUseNativeGenAIGateway(
	enabledUsable []byok.ProfileSpec,
	active *byok.ProfileSpec,
	autoFailover bool,
	multiProviderMode bool,
) bool {
	if multiProviderMode || active == nullProfileSpec() || active.WireProtocol != "genai" {
		return false
	}
	if !autoFailover || len(enabledUsable) == 0 {
		return true
	}
	for _, p := range enabledUsable {
		if p.WireProtocol != "genai" {
			return false
		}
	}
	return true
}

func nullProfileSpec() *byok.ProfileSpec { return nil }

func buildGatewayAuthHeadersJSON(token string) string {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return ""
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] <= 0x20 || trimmed[i] == 0x7f {
			return ""
		}
	}
	raw, err := json.Marshal(map[string]string{gatewayTokenHeader: trimmed})
	if err != nil {
		return ""
	}
	return string(raw)
}

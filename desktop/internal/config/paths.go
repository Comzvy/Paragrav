// Package config manages isolated paths, loopback port allocation, per-boot
// cryptographic session tokens, and persisted desktop preferences for Paragrav Desktop.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"agy/pkg/byok"
)

const (
	AppName        = "Paragrav"
	AppVersionCode = 5
	CoreVersion    = "2.43.1"
)

// AppVersionName is the Paragrav Desktop version string; overridden at release
// build time via `-ldflags "-X paragrav-desktop/internal/config.AppVersionName=<ver>"`.
var AppVersionName = "1.1.5-rc.22"

// Paths holds the isolated on-disk directory layout for Paragrav Desktop.
// Child processes receive HomeDir as HOME/USERPROFILE and GeminiDir via
// --gemini_dir so Paragrav Desktop NEVER touches the host user's ~/.gemini.
type Paths struct {
	DataDir string
	HomeDir string

	// Isolated ~/.gemini hierarchy under HomeDir
	GeminiDir               string
	AppDataDir              string
	GeminiConfigDir         string
	ProjectsDir             string
	SkillsDir               string
	PluginsDir              string
	MCPConfigFile           string
	LocalLLMConfigFile      string
	GoogleAccountsFile      string
	OAuthUnifiedTokenFile   string
	OAuthUnifiedSessionFile string
	OAuthLegacyTokenFile    string
	RemoteMetaFile          string
	RemoteMetaGeminiFile    string
	RemoteMetaScratchFile   string
	RemoteLocalAIStateFile  string
	RemoteLocalAICmdFile    string
	RemoteLocalAIResFile    string

	// Desktop host config, secrets, logs, and runtime dirs under DataDir
	CoreDir             string
	CoreBinaryFile      string
	ConfigDir           string
	PrefsFile           string
	BYOKConfigFile      string
	LogsDir             string
	GatewayTokenFile    string
	GatewayPortFile     string
	CoreLogFile         string
	DesktopLogFile      string
	ModelsDir           string
	WebView2UserDataDir string
	TmpDir              string
	WorkspaceDir        string
}

// DefaultDataDir returns %LOCALAPPDATA%\Paragrav on Windows (or OS equivalent).
func DefaultDataDir() (string, error) {
	if envDir := strings.TrimSpace(os.Getenv("PARAGRAV_DATA_DIR")); envDir != "" {
		return filepath.Abs(envDir)
	}
	if runtime.GOOS == "windows" {
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			return filepath.Abs(filepath.Join(localAppData, AppName))
		}
	}
	cfgBase, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgBase) == "" {
		home, hErr := os.UserHomeDir()
		if hErr != nil || strings.TrimSpace(home) == "" {
			return filepath.Abs(filepath.Join(".", ".paragrav-data"))
		}
		cfgBase = home
	}
	return filepath.Abs(filepath.Join(cfgBase, AppName))
}

// ResolvePaths computes the full isolated directory tree for overrideDataDir
// (or DefaultDataDir when blank).
func ResolvePaths(overrideDataDir string) (*Paths, error) {
	var dataDir string
	var err error
	if trimmed := strings.TrimSpace(overrideDataDir); trimmed != "" {
		dataDir, err = filepath.Abs(trimmed)
	} else {
		dataDir, err = DefaultDataDir()
	}
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}

	homeDir := filepath.Join(dataDir, "home")
	geminiDir := filepath.Join(homeDir, ".gemini")
	geminiCfgDir := filepath.Join(geminiDir, "config")
	configDir := filepath.Join(dataDir, "config")
	logsDir := filepath.Join(dataDir, "logs")
	coreDir := filepath.Join(dataDir, "core", "v"+CoreVersion)

	return &Paths{
		DataDir:                 dataDir,
		HomeDir:                 homeDir,
		GeminiDir:               geminiDir,
		AppDataDir:              filepath.Join(geminiDir, "antigravity-app"),
		GeminiConfigDir:         geminiCfgDir,
		ProjectsDir:             filepath.Join(geminiCfgDir, "projects"),
		SkillsDir:               filepath.Join(geminiCfgDir, "skills"),
		PluginsDir:              filepath.Join(geminiCfgDir, "plugins"),
		MCPConfigFile:           filepath.Join(geminiCfgDir, "mcp_config.json"),
		LocalLLMConfigFile:      filepath.Join(geminiCfgDir, "local_llm_config.json"),
		GoogleAccountsFile:      filepath.Join(geminiDir, "agy-google-accounts.json"),
		OAuthUnifiedTokenFile:   filepath.Join(geminiDir, "jetski-standalone-oauth-token-unified"),
		OAuthUnifiedSessionFile: filepath.Join(geminiDir, "jetski-standalone-oauth-token-unified-session"),
		OAuthLegacyTokenFile:    filepath.Join(geminiDir, "jetski-standalone-oauth-token"),
		RemoteMetaFile:          filepath.Join(geminiDir, "antigravity-app", "paragrav-desktop-remote.json"),
		RemoteMetaGeminiFile:    filepath.Join(geminiDir, "paragrav-desktop-remote.json"),
		RemoteMetaScratchFile:   filepath.Join(geminiDir, "antigravity-app", "scratch", "paragrav-desktop-remote.json"),
		RemoteLocalAIStateFile:  filepath.Join(geminiDir, "antigravity-app", "scratch", "paragrav-desktop-localai-state.json"),
		RemoteLocalAICmdFile:    filepath.Join(geminiDir, "antigravity-app", "scratch", "paragrav-desktop-localai-cmd.json"),
		RemoteLocalAIResFile:    filepath.Join(geminiDir, "antigravity-app", "scratch", "paragrav-desktop-localai-res.json"),
		CoreDir:                 coreDir,
		CoreBinaryFile:          filepath.Join(coreDir, "language_server.exe"),
		ConfigDir:               configDir,
		PrefsFile:               filepath.Join(configDir, "desktop-prefs.json"),
		BYOKConfigFile:          filepath.Join(configDir, "byok-config.json"),
		LogsDir:                 logsDir,
		GatewayTokenFile:        filepath.Join(logsDir, "gateway.token"),
		GatewayPortFile:         filepath.Join(logsDir, "gateway.port"),
		CoreLogFile:             filepath.Join(logsDir, "core.log"),
		DesktopLogFile:          filepath.Join(logsDir, "desktop.log"),
		ModelsDir:               filepath.Join(dataDir, "models"),
		WebView2UserDataDir:     filepath.Join(dataDir, "webview2"),
		TmpDir:                  filepath.Join(dataDir, "tmp"),
		WorkspaceDir:            filepath.Join(dataDir, "workspace"),
	}, nil
}

// EnsureDirs creates the full isolated directory tree and applies owner-only
// ACLs on sensitive directories (ConfigDir, LogsDir, GeminiDir).
func (p *Paths) EnsureDirs() error {
	if p == nil {
		return fmt.Errorf("paths is nil")
	}
	// Create root + owner-only secret directories FIRST so children inherit restricted ACLs.
	for _, rootDir := range []string{p.DataDir, p.HomeDir} {
		if err := os.MkdirAll(rootDir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", rootDir, err)
		}
	}
	secretDirs := []string{
		p.GeminiDir,
		p.ConfigDir,
		p.LogsDir,
		p.WebView2UserDataDir,
	}
	for _, d := range secretDirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
		if ok := byok.EnforceWindowsUserOnlyACL(d, true); !ok && runtime.GOOS == "windows" {
			return fmt.Errorf("enforce owner-only ACL on %s", d)
		}
	}
	normalDirs := []string{
		p.AppDataDir,
		filepath.Join(p.AppDataDir, "scratch"),
		p.GeminiConfigDir,
		p.ProjectsDir,
		p.SkillsDir,
		p.PluginsDir,
		p.CoreDir,
		p.ModelsDir,
		p.TmpDir,
		p.WorkspaceDir,
	}
	for _, d := range normalDirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	return nil
}

// ResolveWebDir locates Paragrav's web/ workbench directory (containing
// index.html and generated/main.js). When explicitWebDir is non-empty it is
// validated fail-closed without falling back to PARAGRAV_WEB_DIR or ancestor
// directories; otherwise PARAGRAV_WEB_DIR, executable dir, working directory,
// and ancestor repo roots are searched.
func ResolveWebDir(explicitWebDir string) (string, error) {
	if trimmed := strings.TrimSpace(explicitWebDir); trimmed != "" {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid explicit web dir %q: %w", trimmed, err)
		}
		if !isValidWebDir(abs) {
			return "", fmt.Errorf("explicit web dir %q is missing index.html or generated/main.js", abs)
		}
		return abs, nil
	}

	candidates := make([]string, 0, 16)
	if envDir := strings.TrimSpace(os.Getenv("PARAGRAV_WEB_DIR")); envDir != "" {
		candidates = append(candidates, envDir)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = appendAncestorSubdirs(candidates, filepath.Dir(exe), "web", 6)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = appendAncestorSubdirs(candidates, wd, "web", 6)
	}

	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		if isValidWebDir(abs) {
			return abs, nil
		}
	}
	return "", fmt.Errorf("could not locate Paragrav web/ directory (checked %d candidate paths)", len(seen))
}

func appendAncestorSubdirs(dst []string, startDir, relSubdir string, maxLevels int) []string {
	cur := startDir
	for i := 0; i <= maxLevels && cur != ""; i++ {
		dst = append(dst, filepath.Join(cur, relSubdir))
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return dst
}

func isValidWebDir(dir string) bool {
	idxInfo, err := os.Stat(filepath.Join(dir, "index.html"))
	if err != nil || idxInfo.IsDir() {
		return false
	}
	mainInfo, err := os.Stat(filepath.Join(dir, "generated", "main.js"))
	return err == nil && !mainInfo.IsDir()
}

// ResolveSeedDir locates modules/core/seed/ relative to an explicit path,
// executable dir, or working directory. Returns "" if absent.
func ResolveSeedDir(explicitSeedDir string) string {
	candidates := make([]string, 0, 16)
	if trimmed := strings.TrimSpace(explicitSeedDir); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, "seed"))
		candidates = appendAncestorSubdirs(candidates, exeDir, filepath.Join("modules", "core", "seed"), 6)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = appendAncestorSubdirs(candidates, wd, filepath.Join("modules", "core", "seed"), 6)
	}
	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		if info, err := os.Stat(filepath.Join(abs, "antigravity_state.pbtxt")); err == nil && !info.IsDir() {
			return abs
		}
	}
	return ""
}

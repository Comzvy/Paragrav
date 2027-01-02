package core

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"paragrav-desktop/internal/config"
)

// SharedSeedInstallationUUID is the legacy hardcoded installation_uuid shipped
// in modules/core/seed/{antigravity_state,jetski_state}.pbtxt (which Paragrav
// Android also uses). Windows Desktop MUST replace this with a unique per-PC
// UUIDv4 so Paragrav Android's RemoteRelayClient.listInstances() does not treat
// Windows Desktop as Android's own selfInstanceId and filter it out as Offline!
const SharedSeedInstallationUUID = "5b21c18a-32a1-46bf-95f3-19a809c25df0"

var installationUUIDLineRe = regexp.MustCompile(`(?m)^(\s*installation_uuid\s*:\s*")([^"]*)(")`)

const defaultStatePbtxt = `post_onboarding: {
  completed_steps: POST_ONBOARDING_STEP_TYPE_MANAGER_WELCOME
  completed_steps: POST_ONBOARDING_STEP_TYPE_USAGE_MODE
  completed_steps: POST_ONBOARDING_STEP_TYPE_AGENT_CONFIGURATION
  completed_steps: POST_ONBOARDING_STEP_TYPE_ADD_WORKSPACE
}
seen_nuxs: {
  uids: 38
  uids: 29
  uids: 24
  uids: 36
  uids: 43
  uids: 45
}
agent_onboarding_completed: AGENT_ONBOARDING_STATE_COMPLETED
last_selected_agent_model: MODEL_PLACEHOLDER_M319
migrate_convos_into_projects: MIGRATION_STATUS_COMPLETED
installation_uuid: "5b21c18a-32a1-46bf-95f3-19a809c25df0"
migrate_retroactive_projects: RETROACTIVE_MIGRATION_STATUS_COMPLETED_UNNECESSARY
migrations: {
  key: 3
  value: MIGRATION_STATUS_COMPLETED
}
migrations: {
  key: 4
  value: MIGRATION_STATUS_COMPLETED
}
migrations: {
  key: 5
  value: MIGRATION_STATUS_COMPLETED
}
`

const defaultAgentsMD = `# Paragrav Windows Desktop Agent Rules

- This workspace runs inside an isolated Paragrav Desktop environment.
- Local development servers should bind to 127.0.0.1 / localhost and avoid Paragrav reserved ports (45257-45274).
- Never mutate host user files outside the active project workspace unless explicitly requested.
`

// SeedOptions controls optional source locations and explicit CLI overrides for
// onboarding seed files.
type SeedOptions struct {
	ExplicitSeedDir    string
	ExplicitAgentsPath string
	// ThemeOverride optionally forces userSettings.themeMode in isolated
	// <GeminiDir>/config/config.json ("dark" -> THEME_MODE_DARK,
	// "light" -> THEME_MODE_LIGHT, "system" -> THEME_MODE_INHERIT).
	// When empty, any existing user preference in config.json is preserved.
	ThemeOverride string
}

// MapThemeModeToCoreEnum converts a desktop theme mode ("dark", "light", "system")
// into the language_server userSettings.themeMode protobuf enum string.
// Returns "" when raw is empty or unrecognized.
func MapThemeModeToCoreEnum(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case config.ThemeModeDark, "theme_mode_dark":
		return "THEME_MODE_DARK"
	case config.ThemeModeLight, "theme_mode_light":
		return "THEME_MODE_LIGHT"
	case config.ThemeModeSystem, "theme_mode_inherit":
		return "THEME_MODE_INHERIT"
	default:
		return ""
	}
}

// SeedOnboarding materializes a fully-onboarded, isolated state tree strictly
// inside `paths.GeminiDir`. It NEVER reads or modifies the host user's
// `%USERPROFILE%\.gemini`.
//
// Files seeded (idempotent & non-destructive):
//   - <GeminiDir>/antigravity-app/antigravity_state.pbtxt
//   - <GeminiDir>/antigravity-app/jetski_state.pbtxt
//   - <GeminiDir>/config/AGENTS.md
//   - <GeminiDir>/config/.migrated
//   - <GeminiDir>/config/config.json
//   - <GeminiDir>/config/projects/outside-of-project.json
func SeedOnboarding(paths *config.Paths, opts SeedOptions) error {
	if paths == nil {
		return fmt.Errorf("paths is nil")
	}
	if err := paths.EnsureDirs(); err != nil {
		return fmt.Errorf("ensure dirs: %w", err)
	}

	seedDir := config.ResolveSeedDir(opts.ExplicitSeedDir)

	antigravityStateFile := filepath.Join(paths.AppDataDir, "antigravity_state.pbtxt")
	jetskiStateFile := filepath.Join(paths.AppDataDir, "jetski_state.pbtxt")

	if err := seedIfMissing(
		antigravityStateFile,
		[]string{joinIfNonEmpty(seedDir, "antigravity_state.pbtxt")},
		defaultStatePbtxt,
	); err != nil {
		return fmt.Errorf("seed antigravity_state.pbtxt: %w", err)
	}

	if err := seedIfMissing(
		jetskiStateFile,
		[]string{joinIfNonEmpty(seedDir, "jetski_state.pbtxt")},
		defaultStatePbtxt,
	); err != nil {
		return fmt.Errorf("seed jetski_state.pbtxt: %w", err)
	}

	// Ensure this Windows Desktop installation has its own unique installation_uuid
	// (never the shared seed UUID used by Paragrav Android), migrating existing
	// installs automatically while preserving all other pbtxt fields & stability.
	if err := ensureUniqueInstallationUUID(antigravityStateFile, jetskiStateFile); err != nil {
		return fmt.Errorf("ensure unique installation_uuid: %w", err)
	}

	agentsCandidates := make([]string, 0, 4)
	if trimmed := strings.TrimSpace(opts.ExplicitAgentsPath); trimmed != "" {
		agentsCandidates = append(agentsCandidates, trimmed)
	} else if seedDir != "" {
		agentsCandidates = append(agentsCandidates, filepath.Join(seedDir, "AGENTS.md"))
	}
	// fall back to lean Windows-specific defaultAgentsMD without injecting Android repo rules
	if err := seedIfMissing(
		filepath.Join(paths.GeminiConfigDir, "AGENTS.md"),
		agentsCandidates,
		defaultAgentsMD,
	); err != nil {
		return fmt.Errorf("seed AGENTS.md: %w", err)
	}

	migratedFile := filepath.Join(paths.GeminiConfigDir, ".migrated")
	if info, err := os.Stat(migratedFile); err != nil || info.IsDir() {
		if err := config.WriteTextFileAtomic(migratedFile, []byte{}); err != nil {
			return fmt.Errorf("seed .migrated: %w", err)
		}
	}

	if err := seedUserConfig(filepath.Join(paths.GeminiConfigDir, "config.json"), opts.ThemeOverride); err != nil {
		return fmt.Errorf("seed config.json: %w", err)
	}

	if err := seedOutsideProject(filepath.Join(paths.ProjectsDir, "outside-of-project.json")); err != nil {
		return fmt.Errorf("seed outside-of-project.json: %w", err)
	}

	return nil
}

func joinIfNonEmpty(dir, file string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, file)
}

func resolveRepoAgentsPaths() []string {
	var out []string
	walkAncestors := func(start string) {
		cur := start
		for i := 0; i <= 6 && cur != ""; i++ {
			out = append(out, filepath.Join(cur, "config", "AGENTS.md"))
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		walkAncestors(filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		walkAncestors(wd)
	}
	return out
}

func generateUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // RFC 4122 version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant 10
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func extractInstallationUUID(pbtxt string) (string, bool) {
	m := installationUUIDLineRe.FindStringSubmatch(pbtxt)
	if len(m) < 4 {
		return "", false
	}
	return strings.TrimSpace(m[2]), true
}

func isSharedOrEmptyInstallationUUID(id string) bool {
	trimmed := strings.TrimSpace(id)
	return trimmed == "" || strings.EqualFold(trimmed, SharedSeedInstallationUUID)
}

func ensureUniqueInstallationUUID(stateFiles ...string) error {
	type fileEntry struct {
		path    string
		content string
		uuid    string
		hasKey  bool
	}

	entries := make([]fileEntry, 0, len(stateFiles))
	chosenUUID := ""
	needsMigration := false

	for _, p := range stateFiles {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		text := string(raw)
		id, hasKey := extractInstallationUUID(text)
		entries = append(entries, fileEntry{
			path:    p,
			content: text,
			uuid:    id,
			hasKey:  hasKey,
		})
		if hasKey && isSharedOrEmptyInstallationUUID(id) {
			needsMigration = true
		} else if hasKey && !isSharedOrEmptyInstallationUUID(id) && chosenUUID == "" {
			chosenUUID = id
		}
	}

	if !needsMigration || len(entries) == 0 {
		return nil
	}

	if chosenUUID == "" {
		fresh, err := generateUUIDv4()
		if err != nil {
			return fmt.Errorf("generate installation_uuid: %w", err)
		}
		chosenUUID = fresh
	}

	for _, e := range entries {
		if !e.hasKey || !isSharedOrEmptyInstallationUUID(e.uuid) {
			continue
		}
		updated := installationUUIDLineRe.ReplaceAllString(e.content, `${1}`+chosenUUID+`${3}`)
		if err := config.WriteTextFileAtomic(e.path, []byte(updated)); err != nil {
			return err
		}
	}
	return nil
}

func seedIfMissing(target string, sourceCandidates []string, fallback string) error {
	if info, err := os.Stat(target); err == nil && !info.IsDir() && info.Size() > 0 {
		return nil
	}
	for _, src := range sourceCandidates {
		src = strings.TrimSpace(src)
		if src == "" {
			continue
		}
		data, err := os.ReadFile(src)
		if err == nil && len(data) > 0 {
			return config.WriteTextFileAtomic(target, data)
		}
	}
	return config.WriteTextFileAtomic(target, []byte(fallback))
}

func seedUserConfig(configFile, themeOverride string) error {
	root := make(map[string]any)
	needsWrite := true

	if raw, err := os.ReadFile(configFile); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		var parsed map[string]any
		if uErr := json.Unmarshal(raw, &parsed); uErr == nil && parsed != nil {
			root = parsed
			needsWrite = false
		}
	}

	userSettings, ok := root["userSettings"].(map[string]any)
	if !ok || userSettings == nil {
		userSettings = make(map[string]any)
		root["userSettings"] = userSettings
		needsWrite = true
	}

	// Always enforce enableTerminalSandbox = false on Paragrav Desktop.
	if v, exists := userSettings["enableTerminalSandbox"]; !exists {
		userSettings["enableTerminalSandbox"] = false
		needsWrite = true
	} else if b, ok := v.(bool); !ok || b {
		userSettings["enableTerminalSandbox"] = false
		needsWrite = true
	}

	autoExec, _ := userSettings["autoExecutionPolicy"].(string)
	if autoExec == "" ||
		autoExec == "CASCADE_COMMANDS_AUTO_EXECUTION_PROCEED_IN_SANDBOX" ||
		autoExec == "CASCADE_COMMANDS_AUTO_EXECUTION_UNSPECIFIED" {
		userSettings["autoExecutionPolicy"] = "CASCADE_COMMANDS_AUTO_EXECUTION_EAGER"
		needsWrite = true
	}

	fileAccess, _ := userSettings["nonWorkspaceFileAccessPolicy"].(string)
	if fileAccess == "" || fileAccess == "AGENT_SETTING_POLICY_UNSPECIFIED" {
		userSettings["nonWorkspaceFileAccessPolicy"] = "AGENT_SETTING_POLICY_ALLOW"
		needsWrite = true
	}

	if _, exists := userSettings["artifactReviewMode"]; !exists {
		userSettings["artifactReviewMode"] = "ARTIFACT_REVIEW_MODE_ALWAYS"
		needsWrite = true
	}

	themeMode, _ := userSettings["themeMode"].(string)
	if overrideEnum := MapThemeModeToCoreEnum(themeOverride); overrideEnum != "" {
		if themeMode != overrideEnum {
			userSettings["themeMode"] = overrideEnum
			needsWrite = true
		}
	} else if themeMode == "" || themeMode == "THEME_MODE_UNSPECIFIED" {
		userSettings["themeMode"] = "THEME_MODE_INHERIT"
		needsWrite = true
	}

	fontSize, hasFont := numericToInt(userSettings["fontSize"])
	if !hasFont || fontSize <= 0 {
		userSettings["fontSize"] = 14
		needsWrite = true
	}

	if !needsWrite {
		return nil
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return config.WriteTextFileAtomic(configFile, encoded)
}

func seedOutsideProject(outsideFile string) error {
	obj := make(map[string]any)
	if raw, err := os.ReadFile(outsideFile); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		var parsed map[string]any
		if uErr := json.Unmarshal(raw, &parsed); uErr == nil && parsed != nil {
			obj = parsed
		}
	}
	if id, _ := obj["id"].(string); id == "outside-of-project" {
		return nil
	}
	obj["id"] = "outside-of-project"
	encoded, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return config.WriteTextFileAtomic(outsideFile, encoded)
}

func numericToInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

package config

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
)

const (
	PrefsSchemaVersion     = 1
	ThemeModeSystem        = "system"
	ThemeModeDark          = "dark"
	ThemeModeLight         = "light"
	DefaultWindowWidth     = 1360
	DefaultWindowHeight    = 860
	MinWindowWidth         = 960
	MinWindowHeight        = 640
	DefaultZoomFactor      = 1.0
	MinZoomFactor          = 0.5
	MaxZoomFactor          = 2.0
	DefaultSidebarWidth    = 260
	MinSidebarWidth        = 180
	MaxSidebarWidth        = 480
	DefaultRightPanelWidth        = 380
	MinRightPanelWidth            = 260
	MaxRightPanelWidth            = 720
	DefaultAmbientColor           = "#264AD9"
	AmbientGlassSubtle            = "subtle"
	AmbientGlassBalanced          = "balanced"
	AmbientGlassCrystal           = "crystal"
	AmbientGlowSoft               = "soft"
	AmbientGlowRich               = "rich"
	AmbientGlowVivid              = "vivid"
	AmbientThemeDirectivePrefix   = "__pref:ambient_theme="
	MaxAmbientThemeDirectiveChars = 96
)

// AmbientThemePrefs stores the user's Ambient Glass custom theme configuration.
type AmbientThemePrefs struct {
	Enabled bool   `json:"enabled"`
	Color   string `json:"color"`
	Glass   string `json:"glass"`
	Glow    string `json:"glow"`
}

// DefaultAmbientThemePrefs returns the default Ambient Glass theme configuration
// (disabled by default; deep cobalt/indigo glow + balanced frosted glass when enabled).
func DefaultAmbientThemePrefs() AmbientThemePrefs {
	return AmbientThemePrefs{
		Enabled: false,
		Color:   DefaultAmbientColor,
		Glass:   AmbientGlassBalanced,
		Glow:    AmbientGlowRich,
	}
}

// RemoteDesktopEntry mirrors Android RemoteDesktopManager's saved desktop record.
type RemoteDesktopEntry struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	UUID          string `json:"uuid"`
	URL           string `json:"url,omitempty"`
	LastConnected int64  `json:"lastConnected,omitempty"`
}

// RemoteDesktopPrefs mirrors Android RemoteDesktopManager's BYOK/workspace preferences.
type RemoteDesktopPrefs struct {
	LastRemoteUUID  string `json:"lastRemoteUuid,omitempty"`
	ByokMode        string `json:"byokMode"`
	ByokAutoSync    bool   `json:"byokAutoSync"`
	LanHostOverride string `json:"lanHostOverride,omitempty"`
}

// DesktopPrefs is persisted in <DataDir>/config/desktop-prefs.json.
type DesktopPrefs struct {
	SchemaVersion   int                  `json:"schemaVersion"`
	Theme           string               `json:"theme"`
	AmbientTheme    AmbientThemePrefs    `json:"ambientTheme,omitempty"`
	KeepScreenOn    bool                 `json:"keepScreenOn"`
	DesktopMode     bool                 `json:"desktopMode"`
	WindowX         int                  `json:"windowX"`
	WindowY         int                  `json:"windowY"`
	HasWindowPos    bool                 `json:"hasWindowPos"`
	WindowWidth     int                  `json:"windowWidth"`
	WindowHeight    int                  `json:"windowHeight"`
	WindowMaximized bool                 `json:"windowMaximized"`
	ZoomFactor      float64              `json:"zoomFactor,omitempty"`
	MinimizeToTray  bool                 `json:"minimizeToTray,omitempty"`
	SidebarWidth    int                  `json:"sidebarWidth,omitempty"`
	RightPanelWidth int                  `json:"rightPanelWidth,omitempty"`
	CoreBinaryPath         string               `json:"coreBinaryPath,omitempty"`
	WorkspaceRoot          string               `json:"workspaceRoot,omitempty"`
	ActiveEngine           string               `json:"activeEngine,omitempty"`
	OpenCodeBinaryPath     string               `json:"openCodeBinaryPath,omitempty"`
	OpenCodeAutoSyncBYOK   *bool                `json:"openCodeAutoSyncByok,omitempty"`
	OpenCodeLastSyncAt     int64                `json:"openCodeLastSyncAt,omitempty"`
	OpenCodeRecentWorkspaces []string            `json:"openCodeRecentWorkspaces,omitempty"`
	RemoteConfigs          []RemoteDesktopEntry `json:"remoteConfigs"`
	RemotePrefs     RemoteDesktopPrefs   `json:"remotePrefs"`
}

// OpenCodeAutoSyncBYOKEnabled returns true unless explicitly disabled (safe for legacy prefs).
func (p DesktopPrefs) OpenCodeAutoSyncBYOKEnabled() bool {
	if p.OpenCodeAutoSyncBYOK == nil {
		return true
	}
	return *p.OpenCodeAutoSyncBYOK
}

// ActiveEngineOrDefault returns the normalized active engine ("antigravity" or "opencode").
func (p DesktopPrefs) ActiveEngineOrDefault() string {
	if strings.EqualFold(strings.TrimSpace(p.ActiveEngine), "opencode") {
		return "opencode"
	}
	return "antigravity"
}

// DefaultDesktopPrefs returns sane desktop defaults matching Paragrav's
// System-theme default and Windows desktop viewport behavior.
func DefaultDesktopPrefs() DesktopPrefs {
	return DesktopPrefs{
		SchemaVersion:   PrefsSchemaVersion,
		Theme:           ThemeModeSystem,
		AmbientTheme:    DefaultAmbientThemePrefs(),
		KeepScreenOn:    false,
		DesktopMode:     true,
		WindowWidth:     DefaultWindowWidth,
		WindowHeight:    DefaultWindowHeight,
		ZoomFactor:      DefaultZoomFactor,
		MinimizeToTray:  false,
		SidebarWidth:    DefaultSidebarWidth,
		RightPanelWidth: DefaultRightPanelWidth,
		ActiveEngine:    "antigravity",
		RemoteConfigs:   []RemoteDesktopEntry{},
		RemotePrefs: RemoteDesktopPrefs{
			ByokMode:     "loopback",
			ByokAutoSync: true,
		},
	}
}

// ClampZoomFactor clamps a WebView2 zoom multiplier to [MinZoomFactor, MaxZoomFactor]
// (defaulting to 1.0 when <= 0, NaN, or Inf).
func ClampZoomFactor(z float64) float64 {
	if math.IsNaN(z) || math.IsInf(z, 0) || z <= 0 {
		return DefaultZoomFactor
	}
	if z < MinZoomFactor {
		return MinZoomFactor
	}
	if z > MaxZoomFactor {
		return MaxZoomFactor
	}
	return z
}

// ClampSidebarWidth clamps the desktop left sidebar width to [MinSidebarWidth, MaxSidebarWidth].
func ClampSidebarWidth(w int) int {
	if w <= 0 {
		return DefaultSidebarWidth
	}
	if w < MinSidebarWidth {
		return MinSidebarWidth
	}
	if w > MaxSidebarWidth {
		return MaxSidebarWidth
	}
	return w
}

// ClampRightPanelWidth clamps the desktop right panel width to [MinRightPanelWidth, MaxRightPanelWidth].
func ClampRightPanelWidth(w int) int {
	if w <= 0 {
		return DefaultRightPanelWidth
	}
	if w < MinRightPanelWidth {
		return MinRightPanelWidth
	}
	if w > MaxRightPanelWidth {
		return MaxRightPanelWidth
	}
	return w
}

// NormalizeThemeMode maps any user/bridge theme string to "system", "dark", or "light".
func NormalizeThemeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ThemeModeDark:
		return ThemeModeDark
	case ThemeModeLight:
		return ThemeModeLight
	default:
		return ThemeModeSystem
	}
}

// NormalizeAmbientHexColor normalizes a #RGB or #RRGGBB hex string to uppercase
// #RRGGBB, falling back to DefaultAmbientColor on malformed input.
func NormalizeAmbientHexColor(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultAmbientColor
	}
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		var expanded [6]byte
		for i := 0; i < 3; i++ {
			if !isHexDigit(s[i]) {
				return DefaultAmbientColor
			}
			expanded[i*2] = s[i]
			expanded[i*2+1] = s[i]
		}
		return "#" + strings.ToUpper(string(expanded[:]))
	}
	if len(s) != 6 {
		return DefaultAmbientColor
	}
	for i := 0; i < 6; i++ {
		if !isHexDigit(s[i]) {
			return DefaultAmbientColor
		}
	}
	return "#" + strings.ToUpper(s)
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// NormalizeAmbientGlass maps any glass level string to subtle, balanced, or crystal.
func NormalizeAmbientGlass(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AmbientGlassSubtle:
		return AmbientGlassSubtle
	case AmbientGlassCrystal:
		return AmbientGlassCrystal
	default:
		return AmbientGlassBalanced
	}
}

// NormalizeAmbientGlow maps any glow intensity string to soft, rich, or vivid.
func NormalizeAmbientGlow(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AmbientGlowSoft:
		return AmbientGlowSoft
	case AmbientGlowVivid:
		return AmbientGlowVivid
	default:
		return AmbientGlowRich
	}
}

// NormalizeAmbientThemePrefs clamps all fields of an AmbientThemePrefs struct.
func NormalizeAmbientThemePrefs(p AmbientThemePrefs) AmbientThemePrefs {
	return AmbientThemePrefs{
		Enabled: p.Enabled,
		Color:   NormalizeAmbientHexColor(p.Color),
		Glass:   NormalizeAmbientGlass(p.Glass),
		Glow:    NormalizeAmbientGlow(p.Glow),
	}
}

// ParseAmbientThemeDirective parses "__pref:ambient_theme=1|#264AD9|balanced|rich".
func ParseAmbientThemeDirective(raw string) (AmbientThemePrefs, bool) {
	if len(raw) > MaxAmbientThemeDirectiveChars {
		return AmbientThemePrefs{}, false
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, AmbientThemeDirectivePrefix) {
		return AmbientThemePrefs{}, false
	}
	body := trimmed[len(AmbientThemeDirectivePrefix):]
	parts := strings.Split(body, "|")
	if len(parts) < 1 || len(parts) > 4 {
		return AmbientThemePrefs{}, false
	}
	var enabled bool
	switch strings.ToLower(strings.TrimSpace(parts[0])) {
	case "1", "true":
		enabled = true
	case "0", "false":
		enabled = false
	default:
		return AmbientThemePrefs{}, false
	}
	res := DefaultAmbientThemePrefs()
	res.Enabled = enabled
	if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
		res.Color = NormalizeAmbientHexColor(parts[1])
	}
	if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
		res.Glass = NormalizeAmbientGlass(parts[2])
	}
	if len(parts) >= 4 && strings.TrimSpace(parts[3]) != "" {
		res.Glow = NormalizeAmbientGlow(parts[3])
	}
	return res, true
}

func normalizeDesktopPrefs(p DesktopPrefs) DesktopPrefs {
	p.SchemaVersion = PrefsSchemaVersion
	p.Theme = NormalizeThemeMode(p.Theme)
	p.AmbientTheme = NormalizeAmbientThemePrefs(p.AmbientTheme)
	if p.WindowWidth < MinWindowWidth {
		p.WindowWidth = DefaultWindowWidth
	}
	if p.WindowHeight < MinWindowHeight {
		p.WindowHeight = DefaultWindowHeight
	}
	p.ZoomFactor = ClampZoomFactor(p.ZoomFactor)
	p.SidebarWidth = ClampSidebarWidth(p.SidebarWidth)
	p.RightPanelWidth = ClampRightPanelWidth(p.RightPanelWidth)
	if p.RemoteConfigs == nil {
		p.RemoteConfigs = []RemoteDesktopEntry{}
	}
	if p.RemotePrefs.ByokMode != "lan" {
		p.RemotePrefs.ByokMode = "loopback"
	}
	return p
}

// PrefsStore provides thread-safe, atomic persistence for DesktopPrefs.
type PrefsStore struct {
	mu       sync.RWMutex
	filePath string
	prefs    DesktopPrefs
}

// LoadPrefsStore reads filePath if present, falling back to DefaultDesktopPrefs
// when missing or malformed.
func LoadPrefsStore(filePath string) (*PrefsStore, error) {
	store := &PrefsStore{
		filePath: filePath,
		prefs:    DefaultDesktopPrefs(),
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return store, nil
		}
		return store, fmt.Errorf("read prefs %s: %w", filePath, err)
	}
	var parsed DesktopPrefs
	if err := json.Unmarshal(raw, &parsed); err != nil {
		// Recover cleanly to defaults on corrupt JSON rather than crashing startup.
		return store, nil
	}
	store.prefs = normalizeDesktopPrefs(parsed)
	return store, nil
}

// Get returns a defensive copy of the current preferences.
func (s *PrefsStore) Get() DesktopPrefs {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.prefs
	cp.RemoteConfigs = append([]RemoteDesktopEntry(nil), s.prefs.RemoteConfigs...)
	return cp
}

// Update mutates the preferences under lock, normalizes them, and atomically
// persists them to disk.
func (s *PrefsStore) Update(fn func(p *DesktopPrefs)) (DesktopPrefs, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.prefs
	next.RemoteConfigs = append([]RemoteDesktopEntry(nil), s.prefs.RemoteConfigs...)
	if fn != nil {
		fn(&next)
	}
	next = normalizeDesktopPrefs(next)
	if err := s.saveLocked(next); err != nil {
		return s.prefs, err
	}
	s.prefs = next
	cp := next
	cp.RemoteConfigs = append([]RemoteDesktopEntry(nil), next.RemoteConfigs...)
	return cp, nil
}

// Save atomically persists the current preferences to disk.
func (s *PrefsStore) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(s.prefs)
}

func (s *PrefsStore) saveLocked(p DesktopPrefs) error {
	if strings.TrimSpace(s.filePath) == "" {
		return nil
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal prefs: %w", err)
	}
	data = append(data, '\n')
	return WriteSecretFileAtomic(s.filePath, data)
}

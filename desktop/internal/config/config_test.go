package config

import (
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePathsIsolation(t *testing.T) {
	tmp := t.TempDir()
	paths, err := ResolvePaths(tmp)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	hostHome, _ := os.UserHomeDir()
	hostGemini := filepath.Join(hostHome, ".gemini")
	if strings.EqualFold(filepath.Clean(paths.GeminiDir), filepath.Clean(hostGemini)) {
		t.Fatalf("GeminiDir MUST be isolated from host %s", hostGemini)
	}
	if !strings.HasPrefix(paths.HomeDir, paths.DataDir) {
		t.Fatalf("HomeDir %s not inside DataDir %s", paths.HomeDir, paths.DataDir)
	}
	if !strings.HasPrefix(paths.GeminiDir, paths.HomeDir) {
		t.Fatalf("GeminiDir %s not inside HomeDir %s", paths.GeminiDir, paths.HomeDir)
	}

	for _, dir := range []string{paths.HomeDir, paths.GeminiDir, paths.ConfigDir, paths.LogsDir, paths.ModelsDir, paths.WebView2UserDataDir} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("expected directory %s to exist", dir)
		}
	}
}

func TestResolveWebDirFindsRepoWeb(t *testing.T) {
	// 1. Deterministic synthetic web/ directory test (works even in fresh checkouts
	// where gitignored web/generated/main.js has not been built yet).
	synthRoot := t.TempDir()
	synthWeb := filepath.Join(synthRoot, "web")
	if err := os.MkdirAll(filepath.Join(synthWeb, "generated"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(synthWeb, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Missing generated/main.js must be rejected.
	if _, err := ResolveWebDir(synthWeb); err == nil {
		t.Fatalf("ResolveWebDir accepted directory missing generated/main.js")
	}
	if err := os.WriteFile(filepath.Join(synthWeb, "generated", "main.js"), []byte("console.log(1);"), 0o644); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveWebDir(synthWeb)
	if err != nil {
		t.Fatalf("ResolveWebDir(synthWeb): %v", err)
	}
	if filepath.Clean(resolved) != filepath.Clean(synthWeb) {
		t.Fatalf("ResolveWebDir(synthWeb) = %q, want %q", resolved, synthWeb)
	}

	// 2. Verify PARAGRAV_WEB_DIR env override and that an invalid explicit path
	//    fails closed without falling back to PARAGRAV_WEB_DIR or ancestor web/.
	t.Setenv("PARAGRAV_WEB_DIR", synthWeb)
	envResolved, err := ResolveWebDir("")
	if err != nil || filepath.Clean(envResolved) != filepath.Clean(synthWeb) {
		t.Fatalf("ResolveWebDir via PARAGRAV_WEB_DIR = (%q, %v), want %q", envResolved, err, synthWeb)
	}
	badExplicit := filepath.Join(synthRoot, "missing-web")
	if err := os.MkdirAll(badExplicit, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveWebDir(badExplicit); err == nil {
		t.Fatalf("ResolveWebDir(%q) fell back instead of failing closed while PARAGRAV_WEB_DIR was valid", badExplicit)
	}

	// 3. When repo web/generated/main.js is built, verify auto-discovery too.
	t.Setenv("PARAGRAV_WEB_DIR", "")
	if repoWeb, err := ResolveWebDir(""); err == nil {
		if _, err := os.Stat(filepath.Join(repoWeb, "index.html")); err != nil {
			t.Fatalf("missing index.html in %s: %v", repoWeb, err)
		}
		if _, err := os.Stat(filepath.Join(repoWeb, "generated", "main.js")); err != nil {
			t.Fatalf("missing generated/main.js in %s: %v", repoWeb, err)
		}
	}

	seedDir := ResolveSeedDir("")
	if seedDir == "" {
		t.Fatal("ResolveSeedDir returned empty string inside repo")
	}
}

func TestClampZoomFactorHandlesNonFinite(t *testing.T) {
	if got := ClampZoomFactor(math.NaN()); got != DefaultZoomFactor {
		t.Fatalf("ClampZoomFactor(NaN) = %v, want %v", got, DefaultZoomFactor)
	}
	if got := ClampZoomFactor(math.Inf(1)); got != DefaultZoomFactor {
		t.Fatalf("ClampZoomFactor(+Inf) = %v, want %v", got, DefaultZoomFactor)
	}
	if got := ClampZoomFactor(math.Inf(-1)); got != DefaultZoomFactor {
		t.Fatalf("ClampZoomFactor(-Inf) = %v, want %v", got, DefaultZoomFactor)
	}
	if got := ClampZoomFactor(-1.0); got != DefaultZoomFactor {
		t.Fatalf("ClampZoomFactor(-1.0) = %v, want %v", got, DefaultZoomFactor)
	}
	if got := ClampZoomFactor(0.1); got != MinZoomFactor {
		t.Fatalf("ClampZoomFactor(0.1) = %v, want %v", got, MinZoomFactor)
	}
	if got := ClampZoomFactor(9.9); got != MaxZoomFactor {
		t.Fatalf("ClampZoomFactor(9.9) = %v, want %v", got, MaxZoomFactor)
	}
}

func TestPortsAndFallback(t *testing.T) {
	if !IsReservedLoopbackPort(45257) || !IsReservedLoopbackPort(45260) || !IsReservedLoopbackPort(45157) {
		t.Fatal("expected Paragrav and legacy ports to be marked reserved")
	}
	if !IsReservedLoopbackPort(45273) || !IsReservedLoopbackPort(45274) {
		t.Fatal("expected OpenCode ports 45273 and 45274 to be reserved")
	}
	if IsReservedLoopbackPort(54321) {
		t.Fatal("54321 should not be reserved")
	}

	// Hold an ephemeral port and verify ResolveAvailablePort skips it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	if CanBindLoopbackPort(busyPort) {
		t.Fatalf("busyPort %d reported bindable", busyPort)
	}

	got, err := ResolveAvailablePort(busyPort, nil, nil)
	if err != nil {
		t.Fatalf("ResolveAvailablePort: %v", err)
	}
	if got == busyPort || got <= 0 || IsReservedLoopbackPort(got) {
		t.Fatalf("unexpected resolved fallback port: %d (busy=%d)", got, busyPort)
	}

	// Gateway port must never pick Remote Relay 45262 or 45264.
	gwPort, err := ResolveGatewayPort(DefaultRemoteRelayPort, nil)
	if err != nil {
		t.Fatalf("ResolveGatewayPort: %v", err)
	}
	if gwPort == DefaultRemoteRelayPort || gwPort == DefaultRemoteRelayAlt {
		t.Fatalf("gateway collided with remote relay port: %d", gwPort)
	}

	// Workbench fallback must never collide with Remote Host ports (45263/45265/45267).
	wbPort, err := ResolveWorkbenchPort(busyPort, nil)
	if err != nil {
		t.Fatalf("ResolveWorkbenchPort: %v", err)
	}
	if wbPort == DefaultRemoteHostPort || wbPort == DefaultRemoteHostAlt1 || wbPort == DefaultRemoteHostAlt2 {
		t.Fatalf("workbench fallback collided with remote host port: %d", wbPort)
	}

	plan, err := ResolvePortPlan(0, 0, 0, 0)
	if err != nil {
		t.Fatalf("ResolvePortPlan: %v", err)
	}
	uniq := map[int]bool{
		plan.CorePort:      true,
		plan.CoreHTTPPort:  true,
		plan.WorkbenchPort: true,
		plan.GatewayPort:   true,
		plan.LocalAIPort:   true,
		plan.OpenCodePort:  true,
	}
	if len(uniq) != 6 {
		t.Fatalf("expected 6 distinct ports in plan, got %+v", plan)
	}
}

func TestTokensAndAtomicSecretFile(t *testing.T) {
	t1, err := GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	t2, err := GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens 2: %v", err)
	}

	if len(t1.BridgeToken) != 64 || len(t1.GatewayToken) != 64 || len(t1.HubAuthSecret) != 64 {
		t.Fatalf("expected 64-hex tokens, got lengths %d/%d/%d", len(t1.BridgeToken), len(t1.GatewayToken), len(t1.HubAuthSecret))
	}
	if len(t1.CSRFToken) != 36 || strings.Count(t1.CSRFToken, "-") != 4 {
		t.Fatalf("expected UUID v4 CSRFToken, got %q", t1.CSRFToken)
	}
	if t1.BridgeToken == t2.BridgeToken || t1.GatewayToken == t2.GatewayToken || t1.CSRFToken == t2.CSRFToken {
		t.Fatal("expected distinct random tokens per boot")
	}

	if !ConstantTimeEqual(t1.BridgeToken, t1.BridgeToken) {
		t.Fatal("ConstantTimeEqual failed for matching tokens")
	}
	if ConstantTimeEqual(t1.BridgeToken, t2.BridgeToken) {
		t.Fatal("ConstantTimeEqual matched distinct tokens")
	}
	if ConstantTimeEqual("", "") || ConstantTimeEqual(t1.BridgeToken, "") {
		t.Fatal("ConstantTimeEqual must fail closed on empty strings")
	}

	secretPath := filepath.Join(t.TempDir(), "logs", "gateway.token")
	if err := WriteSecretFileAtomic(secretPath, []byte(t1.GatewayToken+"\n")); err != nil {
		t.Fatalf("WriteSecretFileAtomic: %v", err)
	}
	raw, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatalf("read secret file: %v", err)
	}
	if strings.TrimSpace(string(raw)) != t1.GatewayToken {
		t.Fatalf("secret file content mismatch: %q", string(raw))
	}
}

func TestPrefsStorePersistence(t *testing.T) {
	prefsPath := filepath.Join(t.TempDir(), "config", "desktop-prefs.json")
	store, err := LoadPrefsStore(prefsPath)
	if err != nil {
		t.Fatalf("LoadPrefsStore missing: %v", err)
	}
	def := store.Get()
	if def.Theme != ThemeModeSystem || def.KeepScreenOn || !def.DesktopMode ||
		def.WindowWidth != DefaultWindowWidth || def.WindowHeight != DefaultWindowHeight ||
		def.ZoomFactor != DefaultZoomFactor || def.SidebarWidth != DefaultSidebarWidth ||
		def.RightPanelWidth != DefaultRightPanelWidth {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	updated, err := store.Update(func(p *DesktopPrefs) {
		p.Theme = "DARK"
		p.KeepScreenOn = true
		p.WindowX = 120
		p.WindowY = 80
		p.HasWindowPos = true
		p.WindowWidth = 1440
		p.WindowHeight = 900
		p.ZoomFactor = 1.25
		p.MinimizeToTray = true
		p.SidebarWidth = 300
		p.RightPanelWidth = 420
		p.WorkspaceRoot = `C:\Projects\Demo`
		p.RemoteConfigs = []RemoteDesktopEntry{{ID: "r1", Name: "Workstation", UUID: "1111-2222"}}
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Theme != ThemeModeDark || !updated.KeepScreenOn || updated.WindowWidth != 1440 ||
		!updated.HasWindowPos || updated.WindowX != 120 || updated.WindowY != 80 ||
		updated.ZoomFactor != 1.25 || !updated.MinimizeToTray ||
		updated.SidebarWidth != 300 || updated.RightPanelWidth != 420 {
		t.Fatalf("unexpected updated prefs: %+v", updated)
	}

	reloaded, err := LoadPrefsStore(prefsPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := reloaded.Get()
	if got.Theme != ThemeModeDark || !got.KeepScreenOn || got.WorkspaceRoot != `C:\Projects\Demo` ||
		len(got.RemoteConfigs) != 1 || got.ZoomFactor != 1.25 || got.SidebarWidth != 300 ||
		got.RightPanelWidth != 420 || !got.MinimizeToTray || !got.HasWindowPos {
		t.Fatalf("reloaded mismatch: %+v", got)
	}

	// Verify clamping and legacy JSON backwards-compatibility.
	clamped, err := store.Update(func(p *DesktopPrefs) {
		p.WindowWidth = 400
		p.WindowHeight = 300
		p.ZoomFactor = 9.0
		p.SidebarWidth = 999
		p.RightPanelWidth = 50
	})
	if err != nil {
		t.Fatalf("clamped Update: %v", err)
	}
	if clamped.WindowWidth != DefaultWindowWidth || clamped.WindowHeight != DefaultWindowHeight ||
		clamped.ZoomFactor != MaxZoomFactor || clamped.SidebarWidth != MaxSidebarWidth ||
		clamped.RightPanelWidth != MinRightPanelWidth {
		t.Fatalf("clamping failed: %+v", clamped)
	}
}

func TestAmbientThemePrefsNormalizationDirectiveAndPersistence(t *testing.T) {
	// Hex normalization
	if got := NormalizeAmbientHexColor("abc"); got != "#AABBCC" {
		t.Fatalf("NormalizeAmbientHexColor(abc) = %q, want #AABBCC", got)
	}
	if got := NormalizeAmbientHexColor("  #1f4ad9 "); got != "#1F4AD9" {
		t.Fatalf("NormalizeAmbientHexColor(#1f4ad9) = %q, want #1F4AD9", got)
	}
	if got := NormalizeAmbientHexColor("not-a-hex"); got != DefaultAmbientColor {
		t.Fatalf("NormalizeAmbientHexColor(invalid) = %q, want %q", got, DefaultAmbientColor)
	}

	// Glass & glow normalization
	if got := NormalizeAmbientGlass("CRYSTAL"); got != AmbientGlassCrystal {
		t.Fatalf("NormalizeAmbientGlass(CRYSTAL) = %q", got)
	}
	if got := NormalizeAmbientGlass("invalid"); got != AmbientGlassBalanced {
		t.Fatalf("NormalizeAmbientGlass(invalid) = %q", got)
	}
	if got := NormalizeAmbientGlow("vivid"); got != AmbientGlowVivid {
		t.Fatalf("NormalizeAmbientGlow(vivid) = %q", got)
	}
	if got := NormalizeAmbientGlow("unknown"); got != AmbientGlowRich {
		t.Fatalf("NormalizeAmbientGlow(unknown) = %q", got)
	}

	// Directive parsing
	parsed, ok := ParseAmbientThemeDirective("__pref:ambient_theme=1|#0f8a78|crystal|vivid")
	if !ok || !parsed.Enabled || parsed.Color != "#0F8A78" || parsed.Glass != AmbientGlassCrystal || parsed.Glow != AmbientGlowVivid {
		t.Fatalf("ParseAmbientThemeDirective valid = (%+v, %v)", parsed, ok)
	}
	if _, ok := ParseAmbientThemeDirective("tap"); ok {
		t.Fatal("unrelated haptic kind must not parse as ambient theme directive")
	}
	if _, ok := ParseAmbientThemeDirective("__pref:ambient_theme=maybe|#264AD9"); ok {
		t.Fatal("invalid enabled flag must be rejected")
	}
	if _, ok := ParseAmbientThemeDirective("__pref:ambient_theme=1|" + strings.Repeat("A", MaxAmbientThemeDirectiveChars)); ok {
		t.Fatal("oversized directive must be rejected")
	}

	// Disk persistence round-trip
	prefsPath := filepath.Join(t.TempDir(), "config", "desktop-prefs.json")
	store, err := LoadPrefsStore(prefsPath)
	if err != nil {
		t.Fatalf("LoadPrefsStore: %v", err)
	}
	if store.Get().AmbientTheme.Enabled || store.Get().AmbientTheme.Color != DefaultAmbientColor {
		t.Fatalf("unexpected default AmbientTheme: %+v", store.Get().AmbientTheme)
	}
	if _, err := store.Update(func(p *DesktopPrefs) {
		p.AmbientTheme = AmbientThemePrefs{
			Enabled: true,
			Color:   "#5b3ce6",
			Glass:   "subtle",
			Glow:    "soft",
		}
	}); err != nil {
		t.Fatalf("Update AmbientTheme: %v", err)
	}
	reloaded, err := LoadPrefsStore(prefsPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := reloaded.Get().AmbientTheme
	if !got.Enabled || got.Color != "#5B3CE6" || got.Glass != AmbientGlassSubtle || got.Glow != AmbientGlowSoft {
		t.Fatalf("reloaded AmbientTheme mismatch: %+v", got)
	}
}

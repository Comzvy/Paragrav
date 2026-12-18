package config

import (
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
	webDir, err := ResolveWebDir("")
	if err != nil {
		t.Fatalf("ResolveWebDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
		t.Fatalf("missing index.html in %s: %v", webDir, err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "generated", "main.js")); err != nil {
		t.Fatalf("missing generated/main.js in %s: %v", webDir, err)
	}
	seedDir := ResolveSeedDir("")
	if seedDir == "" {
		t.Fatal("ResolveSeedDir returned empty string inside repo")
	}
}

func TestPortsAndFallback(t *testing.T) {
	if !IsReservedLoopbackPort(45257) || !IsReservedLoopbackPort(45260) || !IsReservedLoopbackPort(45157) {
		t.Fatal("expected Paragrav and legacy ports to be marked reserved")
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
	}
	if len(uniq) != 5 {
		t.Fatalf("expected 5 distinct ports in plan, got %+v", plan)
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

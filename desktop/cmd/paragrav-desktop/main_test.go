//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/win32"
	"paragrav-desktop/internal/workbench"
)

func TestParseFlagsAndVersionString(t *testing.T) {
	want := fmt.Sprintf("Paragrav Desktop %s (Core target %s)", config.AppVersionName, config.CoreVersion)
	if got := VersionString(); got != want {
		t.Fatalf("VersionString() = %q, want %q", got, want)
	}

	cfg, err := ParseFlags([]string{
		"--data-dir", `C:\Temp\pg`,
		"--port", "45300",
		"--core-port", "45301",
		"--gateway-port", "45302",
		"--localai-port", "45303",
		"--no-core",
		"--headless",
		"--native-titlebar",
		"--allow-multiple-instances",
		"--theme", "light",
		"--devtools",
		"--screenshot", `C:\Temp\shot.png`,
		"--screenshot-delay-ms", "1200",
		"--exit-after-screenshot",
		"--url-path", "/__paragrav_standalone",
	})
	if err != nil {
		t.Fatalf("ParseFlags error: %v", err)
	}
	if !cfg.NoCore || !cfg.Headless || !cfg.NativeTitlebar || !cfg.AllowMultipleInstances || !cfg.DevTools || !cfg.ExitAfterScreenshot {
		t.Fatalf("unexpected bool flags: %+v", cfg)
	}
	if cfg.Port != 45300 || cfg.GatewayPort != 45302 || cfg.ScreenshotDelayMs != 1200 || cfg.Theme != "light" {
		t.Fatalf("unexpected scalar flags: %+v", cfg)
	}

	if splashDark := prepareSplashHTML(true); !strings.Contains(splashDark, `class="dark"`) || !strings.Contains(splashDark, `__setSplashTheme(true)`) {
		t.Fatalf("prepareSplashHTML(true) missing dark bootstrap")
	}
	if splashLight := prepareSplashHTML(false); strings.Contains(splashLight, `class="dark"`) || !strings.Contains(splashLight, `__setSplashTheme(false)`) {
		t.Fatalf("prepareSplashHTML(false) missing light bootstrap")
	}
}

func TestFullStackHeadlessStandaloneIntegration(t *testing.T) {
	dataDir := t.TempDir()
	cfg, err := ParseFlags([]string{
		"--data-dir", dataDir,
		"--port", "0",
		"--gateway-port", "0",
		"--no-core",
		"--headless",
		"--theme", "dark",
	})
	if err != nil {
		t.Fatalf("ParseFlags error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	app, err := StartAppWithHooks(ctx, cfg, BootHooks{
		RemoteHostBindHost:  "127.0.0.1",
		RemoteHostEphemeral: true,
	})
	if err != nil {
		t.Fatalf("StartApp error: %v", err)
	}
	stopped := false
	defer func() {
		if !stopped {
			app.Stop(context.Background())
		}
	}()

	wbBase := app.Workbench.BaseURL()
	gwBase := fmt.Sprintf("http://127.0.0.1:%d", app.Ports.GatewayPort)
	client := &http.Client{Timeout: 10 * time.Second}
	if app.Gateway.LocalAIEnsurer() == nil {
		t.Fatal("Gateway.LocalAIEnsurer() must be wired to LocalAI for on-demand CUDA auto-start")
	}

	// 1. GET /__paragrav_health
	t.Run("WorkbenchHealth", func(t *testing.T) {
		resp, err := client.Get(wbBase + "/__paragrav_health")
		if err != nil {
			t.Fatalf("GET /__paragrav_health error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var body workbench.HealthResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode health JSON: %v", err)
		}
		if !body.Ready || !body.GatewayReady {
			t.Fatalf("health not ready: %+v", body)
		}
		if body.Mode != contracts.CoreModeStandalone {
			t.Fatalf("health mode = %q, want %q", body.Mode, contracts.CoreModeStandalone)
		}
		if body.WorkbenchURL != wbBase || body.GatewayPort != app.Ports.GatewayPort {
			t.Fatalf("health endpoints mismatch: %+v (want wb=%s gw=%d)", body, wbBase, app.Ports.GatewayPort)
		}
	})

	// 2. POST /__paragrav_bridge/getTheme & /__paragrav_bridge/isDesktopMode (+ token gating)
	t.Run("BridgeEndpoints", func(t *testing.T) {
		postBridge := func(method string, token string, args []any) (*http.Response, contracts.BridgeResult) {
			payload, _ := json.Marshal(map[string]any{"args": args})
			req, err := http.NewRequest(http.MethodPost, wbBase+"/__paragrav_bridge/"+method, bytes.NewReader(payload))
			if err != nil {
				t.Fatalf("new req: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", wbBase)
			if token != "" {
				req.Header.Set("X-Paragrav-Bridge-Token", token)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("POST bridge/%s error: %v", method, err)
			}
			defer resp.Body.Close()
			var res contracts.BridgeResult
			_ = json.NewDecoder(resp.Body).Decode(&res)
			return resp, res
		}

		// No-token getter: getTheme -> "dark"
		resp, res := postBridge("getTheme", "", []any{})
		if resp.StatusCode != http.StatusOK || res.Value != "dark" {
			t.Fatalf("getTheme status=%d res=%+v, want 200/'dark'", resp.StatusCode, res)
		}

		// No-token getter: isDesktopMode -> true
		resp, res = postBridge("isDesktopMode", "", []any{})
		if resp.StatusCode != http.StatusOK || res.Value != true {
			t.Fatalf("isDesktopMode status=%d res=%+v, want 200/true", resp.StatusCode, res)
		}

		// Token-gated method rejects bad token with 401
		resp, _ = postBridge("getAiConfig", "wrong-token", []any{"wrong-token"})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("getAiConfig(bad token) status=%d, want 401", resp.StatusCode)
		}

		// Token-gated method succeeds with valid BridgeToken
		resp, res = postBridge("getAiConfig", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("getAiConfig(valid token) status=%d res=%+v, want 200/ok", resp.StatusCode, res)
		}

		// Desktop WindowController & Prefs bridge methods over HTTP:
		// 1. Unauthorized desktopGetWindowState -> 401
		resp, _ = postBridge("desktopGetWindowState", "bad", []any{"bad"})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("desktopGetWindowState(bad) status=%d, want 401", resp.StatusCode)
		}

		// 2. desktopSetPref persists sidebarWidth & minimizeToTray + syncs WindowController via hostProxy
		resp, res = postBridge("desktopSetPref", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken, "sidebarWidth", 312})
		if resp.StatusCode != http.StatusOK || res.Value != true {
			t.Fatalf("desktopSetPref(sidebarWidth) status=%d res=%+v", resp.StatusCode, res)
		}
		resp, res = postBridge("desktopSetPref", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken, "minimizeToTray", true})
		if resp.StatusCode != http.StatusOK || res.Value != true {
			t.Fatalf("desktopSetPref(minimizeToTray) status=%d res=%+v", resp.StatusCode, res)
		}

		// 3. desktopSetZoom updates HeadlessHost zoomFactor through hostProxy
		resp, res = postBridge("desktopSetZoom", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken, 1.25})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopSetZoom status=%d res=%+v", resp.StatusCode, res)
		}

		// 4. desktopGetWindowState & desktopGetPrefs reflect updated WindowController + PrefsStore state
		resp, res = postBridge("desktopGetWindowState", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopGetWindowState status=%d res=%+v", resp.StatusCode, res)
		}
		wsStr, _ := res.Value.(string)
		var wsMap map[string]any
		if err := json.Unmarshal([]byte(wsStr), &wsMap); err != nil {
			t.Fatalf("unmarshal desktopGetWindowState %q: %v", wsStr, err)
		}
		if wsMap["sidebarWidth"] != float64(312) || wsMap["minimizeToTray"] != true || wsMap["zoomFactor"] != 1.25 || wsMap["nativeTitlebar"] != false {
			t.Fatalf("unexpected desktopGetWindowState payload: %+v", wsMap)
		}

		resp, res = postBridge("desktopGetPrefs", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopGetPrefs status=%d res=%+v", resp.StatusCode, res)
		}
		prefsStr, _ := res.Value.(string)
		var prefsMap map[string]any
		if err := json.Unmarshal([]byte(prefsStr), &prefsMap); err != nil {
			t.Fatalf("unmarshal desktopGetPrefs %q: %v", prefsStr, err)
		}
		if prefsMap["sidebarWidth"] != float64(312) || prefsMap["minimizeToTray"] != true || prefsMap["zoomFactor"] != 1.25 {
			t.Fatalf("unexpected desktopGetPrefs payload: %+v", prefsMap)
		}
		if app.HostProxy.GetZoomFactor() != 1.25 || !app.HostProxy.GetWindowState().MinimizeToTray {
			t.Fatalf("hostProxy WindowController did not sync: zoom=%v state=%+v", app.HostProxy.GetZoomFactor(), app.HostProxy.GetWindowState())
		}

		// 5. Desktop Remote Control Host bridge lifecycle (opt-in disabled -> enable -> rotate -> disable)
		resp, _ = postBridge("desktopGetRemoteHostState", "bad", []any{"bad"})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("desktopGetRemoteHostState(bad) status=%d, want 401", resp.StatusCode)
		}

		decodeRemoteState := func(r contracts.BridgeResult) contracts.RemoteHostState {
			s, _ := r.Value.(string)
			var st contracts.RemoteHostState
			if err := json.Unmarshal([]byte(s), &st); err != nil {
				t.Fatalf("unmarshal RemoteHostState %q: %v", s, err)
			}
			return st
		}

		resp, res = postBridge("desktopGetRemoteHostState", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopGetRemoteHostState status=%d res=%+v", resp.StatusCode, res)
		}
		if st := decodeRemoteState(res); st.Enabled {
			t.Fatalf("RemoteHost must start disabled (opt-in), got %+v", st)
		}

		resp, res = postBridge("desktopSetRemoteHostEnabled", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken, true})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopSetRemoteHostEnabled(true) status=%d res=%+v", resp.StatusCode, res)
		}
		stOn := decodeRemoteState(res)
		if !stOn.Enabled || len(stOn.Token) != 64 || stOn.Port <= 0 || !strings.Contains(stOn.PrimaryURL, "remote_token=") {
			t.Fatalf("unexpected enabled RemoteHostState: %+v", stOn)
		}

		resp, res = postBridge("desktopRotateRemoteHostToken", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopRotateRemoteHostToken status=%d res=%+v", resp.StatusCode, res)
		}
		stRot := decodeRemoteState(res)
		if !stRot.Enabled || len(stRot.Token) != 64 || stRot.Token == stOn.Token {
			t.Fatalf("expected fresh rotated token, before=%q after=%+v", stOn.Token, stRot)
		}

		resp, res = postBridge("desktopSetRemoteHostEnabled", app.Tokens.BridgeToken, []any{app.Tokens.BridgeToken, false})
		if resp.StatusCode != http.StatusOK || !res.OK {
			t.Fatalf("desktopSetRemoteHostEnabled(false) status=%d res=%+v", resp.StatusCode, res)
		}
		if stOff := decodeRemoteState(res); stOff.Enabled {
			t.Fatalf("RemoteHost still enabled after disable: %+v", stOff)
		}

		// 6. Agent notification foreground suppression + background delivery + click routing
		evCh, unsub := app.Events.Subscribe()
		defer unsub()

		// While host is foregrounded (default HeadlessHost state), Agent finished MUST be suppressed.
		resp, res = postBridge("showAgentNotification", app.Tokens.BridgeToken, []any{
			app.Tokens.BridgeToken,
			"agent-finished-cid-test-fg",
			"Paragrav",
			"Agent finished: foreground suppressed",
			false,
			"cid-test",
		})
		if resp.StatusCode != http.StatusOK || res.Value != false {
			t.Fatalf("expected foreground agent-finished suppressed (false), status=%d res=%+v", resp.StatusCode, res)
		}
		if lastNotif := app.HostProxy.LastNotification(); lastNotif != nil {
			t.Fatalf("expected no notification delivered while foregrounded, got %+v", lastNotif)
		}

		// Background the host window and verify Agent finished delivers cleanly.
		if hh, ok := app.HostProxy.current().(*win32.HeadlessHost); ok {
			hh.SetForeground(false)
			defer hh.SetForeground(true)
		} else {
			t.Fatalf("expected HeadlessHost in headless integration test")
		}
		resp, res = postBridge("showAgentNotification", app.Tokens.BridgeToken, []any{
			app.Tokens.BridgeToken,
			"agent-finished-cid-test-1",
			"Paragrav",
			"Agent finished: test task",
			false,
			"cid-test",
		})
		if resp.StatusCode != http.StatusOK || res.Value != true {
			t.Fatalf("showAgentNotification status=%d res=%+v", resp.StatusCode, res)
		}
		if lastNotif := app.HostProxy.LastNotification(); lastNotif == nil || lastNotif.Tag != "agent-finished-cid-test-1" || lastNotif.Body != "Agent finished: test task" {
			t.Fatalf("HostProxy.LastNotification = %+v", lastNotif)
		}
		app.HandleNotificationClick("agent-finished-cid-test-1")
		select {
		case ev := <-evCh:
			if ev.Callback != "__onAgNotificationClick" || len(ev.Args) < 2 || ev.Args[0] != "agent-finished-cid-test-1" || ev.Args[1] != "cid-test" {
				t.Fatalf("expected __onAgNotificationClick(tag, cascadeId), got %+v", ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for __onAgNotificationClick event")
		}

		// Verify /__paragrav_health reports the dispatched notification for live E2E observability.
		healthResp, err := client.Get(wbBase + "/__paragrav_health")
		if err != nil {
			t.Fatalf("GET /__paragrav_health after notification error: %v", err)
		}
		var healthBody workbench.HealthResponse
		_ = json.NewDecoder(healthResp.Body).Decode(&healthBody)
		_ = healthResp.Body.Close()
		if healthBody.NotificationCount < 1 || healthBody.LastNotification == nil || healthBody.LastNotification.Tag != "agent-finished-cid-test-1" {
			t.Fatalf("expected notification telemetry in /__paragrav_health, got count=%d last=%+v", healthBody.NotificationCount, healthBody.LastNotification)
		}
	})

	// 3. GET /__paragrav_standalone
	t.Run("StandaloneHTML", func(t *testing.T) {
		resp, err := client.Get(app.Workbench.WithBootSecret(wbBase + "/__paragrav_standalone"))
		if err != nil {
			t.Fatalf("GET /__paragrav_standalone error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read standalone HTML: %v", err)
		}
		html := string(raw)
		for _, needle := range []string{
			"Paragrav",
			"desktop-bridge.js",
			"__APP_CONFIG__",
			"__AG_NATIVE_BRIDGE_TOKEN__",
		} {
			if !strings.Contains(html, needle) {
				t.Fatalf("standalone HTML missing %q", needle)
			}
		}
	})

	// 4. Gateway /gateway/status & /v1/models (direct with X-Agy-Gateway-Token)
	t.Run("GatewayStatusAndModels", func(t *testing.T) {
		// Unauthenticated request must return 401.
		respUnauth, err := client.Get(gwBase + "/gateway/status")
		if err != nil {
			t.Fatalf("GET /gateway/status unauth error: %v", err)
		}
		_ = respUnauth.Body.Close()
		if respUnauth.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauth /gateway/status = %d, want 401", respUnauth.StatusCode)
		}

		// Authenticated /gateway/status -> 200
		req, _ := http.NewRequest(http.MethodGet, gwBase+"/gateway/status", nil)
		req.Header.Set("X-Agy-Gateway-Token", app.Tokens.GatewayToken)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET /gateway/status auth error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("/gateway/status auth = %d, want 200", resp.StatusCode)
		}
		var st map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			t.Fatalf("decode gateway status: %v", err)
		}
		if okVal, _ := st["ok"].(bool); !okVal {
			t.Fatalf("gateway status ok != true: %+v", st)
		}

		// Authenticated /v1/models -> 200 OpenAI list shape
		reqModels, _ := http.NewRequest(http.MethodGet, gwBase+"/v1/models", nil)
		reqModels.Header.Set("X-Agy-Gateway-Token", app.Tokens.GatewayToken)
		respModels, err := client.Do(reqModels)
		if err != nil {
			t.Fatalf("GET /v1/models error: %v", err)
		}
		defer respModels.Body.Close()
		if respModels.StatusCode != http.StatusOK {
			t.Fatalf("/v1/models status = %d, want 200", respModels.StatusCode)
		}
		var modelsBody map[string]any
		if err := json.NewDecoder(respModels.Body).Decode(&modelsBody); err != nil {
			t.Fatalf("decode /v1/models: %v", err)
		}
		if obj, _ := modelsBody["object"].(string); obj != "list" {
			t.Fatalf("/v1/models object = %q, want list", obj)
		}
	})

	// 5. Workbench proxy to Gateway PowerShell exec (/__paragrav_sys/exec)
	t.Run("WorkbenchProxiedSystemExec", func(t *testing.T) {
		payload := []byte(`{"command":"exec","payload":{"cmd":"Write-Output paragrav-desktop-ok","shell":"powershell"}}`)
		req, _ := http.NewRequest(http.MethodPost, wbBase+"/__paragrav_sys/exec", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", wbBase)
		req.Header.Set("X-Paragrav-Bridge-Token", app.Tokens.BridgeToken)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /__paragrav_sys/exec error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("/__paragrav_sys/exec status=%d body=%s", resp.StatusCode, string(b))
		}
		raw, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(raw), "paragrav-desktop-ok") {
			t.Fatalf("exec output missing expected marker: %s", string(raw))
		}
	})

	// 6. Verify <LogsDir>/desktop-runtime.json is secret-free & accurate,
	//    and <GeminiDir>/config/config.json received --theme dark -> THEME_MODE_DARK.
	t.Run("RuntimeStatusFileAndThemeSeedSync", func(t *testing.T) {
		coreCfgPath := filepath.Join(app.Paths.GeminiConfigDir, "config.json")
		coreCfgRaw, err := os.ReadFile(coreCfgPath)
		if err != nil {
			t.Fatalf("read seeded core config.json: %v", err)
		}
		if !strings.Contains(string(coreCfgRaw), "THEME_MODE_DARK") {
			t.Fatalf("seeded core config.json missing THEME_MODE_DARK: %s", string(coreCfgRaw))
		}

		rtPath := filepath.Join(app.Paths.LogsDir, "desktop-runtime.json")
		raw, err := os.ReadFile(rtPath)
		if err != nil {
			t.Fatalf("read desktop-runtime.json: %v", err)
		}
		rawStr := string(raw)
		for name, secret := range map[string]string{
			"BridgeToken":   app.Tokens.BridgeToken,
			"GatewayToken":  app.Tokens.GatewayToken,
			"CSRFToken":     app.Tokens.CSRFToken,
			"HubAuthSecret": app.Tokens.HubAuthSecret,
		} {
			if secret != "" && strings.Contains(rawStr, secret) {
				t.Fatalf("SECURITY VIOLATION: desktop-runtime.json contains %s!", name)
			}
		}

		var rt RuntimeStatus
		if err := json.Unmarshal(raw, &rt); err != nil {
			t.Fatalf("unmarshal desktop-runtime.json: %v", err)
		}
		if !rt.Running || !rt.Headless || rt.Mode != contracts.CoreModeStandalone {
			t.Fatalf("unexpected RuntimeStatus: %+v", rt)
		}
		if rt.WorkbenchPort != app.Ports.WorkbenchPort || rt.GatewayPort != app.Ports.GatewayPort {
			t.Fatalf("port mismatch in RuntimeStatus: %+v vs %+v", rt, app.Ports)
		}
	})

	// 6b. Verify paragrav-desktop-remote.json is written to AppDataDir/scratch, AppDataDir,
	//     and GeminiDir, accurate, and strictly secret-free so authenticated Remote clients
	//     can discover Desktop BYOK directly from GetStandaloneDir (v2.42.0 returns .../scratch).
	t.Run("RemoteMetadataFilesAreSecretFreeAndAccurate", func(t *testing.T) {
		for _, metaPath := range []string{app.Paths.RemoteMetaScratchFile, app.Paths.RemoteMetaFile, app.Paths.RemoteMetaGeminiFile} {
			raw, err := os.ReadFile(metaPath)
			if err != nil {
				t.Fatalf("read %s: %v", metaPath, err)
			}
			rawStr := string(raw)
			for name, secret := range map[string]string{
				"BridgeToken":   app.Tokens.BridgeToken,
				"GatewayToken":  app.Tokens.GatewayToken,
				"CSRFToken":     app.Tokens.CSRFToken,
				"HubAuthSecret": app.Tokens.HubAuthSecret,
			} {
				if secret != "" && strings.Contains(rawStr, secret) {
					t.Fatalf("SECURITY VIOLATION: %s contains %s!", metaPath, name)
				}
			}
			var meta DesktopRemoteMetadata
			if err := json.Unmarshal(raw, &meta); err != nil {
				t.Fatalf("unmarshal %s: %v", metaPath, err)
			}
			if meta.Format != "paragrav-desktop-remote-v1" || meta.BYOKConfigPath != app.Paths.BYOKConfigFile || meta.GatewayPort != app.Ports.GatewayPort {
				t.Fatalf("unexpected DesktopRemoteMetadata in %s: %+v", metaPath, meta)
			}
			if !meta.LocalAICapable || meta.LocalAIStatePath != app.Paths.RemoteLocalAIStateFile ||
				meta.LocalAICmdPath != app.Paths.RemoteLocalAICmdFile || meta.LocalAIResPath != app.Paths.RemoteLocalAIResFile {
				t.Fatalf("missing Local AI IPC paths in %s: %+v", metaPath, meta)
			}
			if meta.AmbientTheme.Color == "" || meta.AmbientTheme.Glass == "" || meta.AmbientTheme.Glow == "" {
				t.Fatalf("missing normalized AmbientTheme in %s: %+v", metaPath, meta.AmbientTheme)
			}
		}

		// Verify live Remote Local AI state snapshot exists and is strictly secret-free.
		stateRaw, err := os.ReadFile(app.Paths.RemoteLocalAIStateFile)
		if err != nil {
			t.Fatalf("read %s: %v", app.Paths.RemoteLocalAIStateFile, err)
		}
		stateStr := string(stateRaw)
		for name, secret := range map[string]string{
			"BridgeToken":   app.Tokens.BridgeToken,
			"GatewayToken":  app.Tokens.GatewayToken,
			"CSRFToken":     app.Tokens.CSRFToken,
			"HubAuthSecret": app.Tokens.HubAuthSecret,
		} {
			if secret != "" && strings.Contains(stateStr, secret) {
				t.Fatalf("SECURITY VIOLATION: %s contains %s!", app.Paths.RemoteLocalAIStateFile, name)
			}
		}

		// Send setAmbientTheme via scratch cmd file -> persists to prefs & refreshes remote metadata.
		cmdPayload := []byte(`{"format":"paragrav-desktop-localai-cmd-v1","requestId":"main-test-amb-1","action":"setAmbientTheme","params":{"enabled":true,"color":"#8B5CF6","glass":"crystal","glow":"vivid"}}`)
		if err := os.WriteFile(app.Paths.RemoteLocalAICmdFile, cmdPayload, 0o600); err != nil {
			t.Fatalf("write remote cmd: %v", err)
		}
		deadline := time.Now().Add(3 * time.Second)
		gotRes := false
		for time.Now().Before(deadline) {
			if raw, rErr := os.ReadFile(app.Paths.RemoteLocalAIResFile); rErr == nil && strings.Contains(string(raw), `"main-test-amb-1"`) && strings.Contains(string(raw), `"#8B5CF6"`) {
				gotRes = true
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
		if !gotRes {
			t.Fatalf("timed out waiting for App RemoteLocalAI response to setAmbientTheme")
		}
		if gotAmb := app.Prefs.Get().AmbientTheme; !gotAmb.Enabled || gotAmb.Color != "#8B5CF6" {
			t.Fatalf("App prefs did not persist remote setAmbientTheme: %+v", gotAmb)
		}
		metaAfterRaw, _ := os.ReadFile(app.Paths.RemoteMetaScratchFile)
		if !strings.Contains(string(metaAfterRaw), `"#8B5CF6"`) {
			t.Fatalf("paragrav-desktop-remote.json was not refreshed after setAmbientTheme: %s", string(metaAfterRaw))
		}
	})

	// 7. Verify clean teardown updates desktop-runtime.json running=false
	app.Stop(context.Background())
	stopped = true

	rawAfter, err := os.ReadFile(filepath.Join(app.Paths.LogsDir, "desktop-runtime.json"))
	if err != nil {
		t.Fatalf("read desktop-runtime.json after Stop: %v", err)
	}
	var rtAfter RuntimeStatus
	if err := json.Unmarshal(rawAfter, &rtAfter); err != nil {
		t.Fatalf("unmarshal desktop-runtime.json after Stop: %v", err)
	}
	if rtAfter.Running {
		t.Fatalf("desktop-runtime.json still reports running=true after Stop")
	}
}

package assets

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedAssetsNonEmpty(t *testing.T) {
	files := []string{
		"desktop-bridge.js",
		"desktop-ergonomics.css",
		"desktop-ergonomics.js",
		"standalone.html",
		"splash.html",
		"paragrav.ico",
	}
	for _, name := range files {
		data, err := FS.ReadFile(name)
		if err != nil {
			t.Fatalf("FS.ReadFile(%q) error = %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("embedded file %q is empty", name)
		}
	}
	if len(AssetVersion()) != 12 {
		t.Fatalf("AssetVersion() = %q, want 12-hex string", AssetVersion())
	}
}

func TestParagravICOFormatAndSizes(t *testing.T) {
	ico := ParagravICO
	if len(ico) < 6+4*16 {
		t.Fatalf("paragrav.ico too short: %d bytes", len(ico))
	}
	reserved := binary.LittleEndian.Uint16(ico[0:2])
	typ := binary.LittleEndian.Uint16(ico[2:4])
	count := binary.LittleEndian.Uint16(ico[4:6])
	if reserved != 0 || typ != 1 || count != 4 {
		t.Fatalf("ICO header = (reserved=%d, type=%d, count=%d), want (0, 1, 4)", reserved, typ, count)
	}

	wantSizes := []int{16, 32, 48, 256}
	for i, want := range wantSizes {
		entry := ico[6+i*16 : 6+(i+1)*16]
		w := int(entry[0])
		h := int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w != want || h != want {
			t.Fatalf("entry %d dimensions = %dx%d, want %dx%d", i, w, h, want, want)
		}
		size := binary.LittleEndian.Uint32(entry[8:12])
		offset := binary.LittleEndian.Uint32(entry[12:16])
		if int(offset+size) > len(ico) {
			t.Fatalf("entry %d out of bounds: offset=%d size=%d total=%d", i, offset, size, len(ico))
		}
		payload := ico[offset : offset+size]
		cfg, err := png.DecodeConfig(bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("entry %d payload is not valid PNG: %v", i, err)
		}
		if cfg.Width != want || cfg.Height != want {
			t.Fatalf("entry %d PNG dimensions = %dx%d, want %dx%d", i, cfg.Width, cfg.Height, want, want)
		}
	}
}

func TestDesktopBridgeContainsAll108MethodsAnd18Callbacks(t *testing.T) {
	src := string(DesktopBridgeJS)
	methods := []string{
		"getTheme", "getSystemTheme", "isDesktopMode", "isVoiceRecognitionAvailable", "performTouchHaptic",
		"onUiReady", "onUiError", "openDirectoryPicker", "openAgentBrowser", "openLocalFile", "setDesktopMode",
		"setTheme", "setThemeByUser", "onVisualThemeChanged",
		"isHybridAiMode", "enterLocalByokMode", "getAiConfig", "saveAiConfig", "getAiSlotMap", "saveAiSlotMap", "fetchAiModels",
		"testAiProfile", "testAiProfileAsync", "fetchAiProfileUsageAsync", "getAiProfileHealth", "resetAiProfileHealth",
		"getAiTelemetry", "resetAiTelemetry",
		"getLocalLlmState", "installLocalLlmRuntime", "installLiteRtRuntime", "searchHuggingFaceModels",
		"searchHuggingFaceModelsWithFormat", "openLocalModelFilePicker", "scanExternalLocalModels",
		"importLocalModelPath", "listHuggingFaceRepoFiles", "downloadLocalLlmModel", "cancelLocalLlmDownload",
		"deleteLocalLlmModel", "startLocalLlmServer", "startLocalLlmServerWithOptions", "stopLocalLlmServer",
		"saveLocalLlmSettings",
		"getGoogleAccounts", "beginAddGoogleAccount", "resumeOrAddGoogleAccount", "cancelAddGoogleAccount",
		"switchGoogleAccount", "removeGoogleAccount", "setGoogleAccountEnabled", "moveGoogleAccountPriority",
		"resetGoogleAccountCooldown", "saveGoogleAccountSettings", "reportGoogleQuotaExhausted",
		"syncGoogleAccountMetadata", "syncGoogleAccountQuotaDetails",
		"openFullScreenAccount", "getCommandCodeAccounts", "beginCommandCodeLogin",
		"switchCommandCodeAccount", "removeCommandCodeAccount", "syncCommandCodeQuota",
		"getOpenCodeAccounts", "beginOpenCodeLogin", "addOpenCodeApiKey",
		"importOpenCodeAuthFile", "switchOpenCodeAccount", "removeOpenCodeAccount",
		"getXaiAccounts", "beginXaiOAuthLogin", "openXaiConsole",
		"addXaiApiKey", "switchXaiAccount", "removeXaiAccount",
		"saveXaiBillingConfig", "syncXaiQuota",
		"getChatGptAccounts", "beginChatGptOAuthLogin", "addChatGptApiKey",
		"openChatGptConsole", "switchChatGptAccount", "removeChatGptAccount",
		"getClaudeAccounts", "addClaudeApiKey", "openClaudeConsole",
		"switchClaudeAccount", "removeClaudeAccount",
		"checkEngineReady", "startVoiceRecognition", "stopVoiceRecognition", "cancelVoiceRecognition",
		"transcribeAudio", "speakText", "stopSpeaking",
		"listInstalledCatalogue", "installCatalogueItem", "uninstallCatalogueItem", "restartCoreForCatalogue",
		"installLocalPlugin", "removeLocalPlugin",
		"getRemoteConfig", "saveRemoteDesktop", "deleteRemoteDesktop", "setRemotePreferences",
		"connectRemoteDesktop", "getRemoteWorkspaceState", "fetchRemoteInstancesAsync",
		"switchToLocalWorkspace", "disconnectRemoteDesktop",
		"performHapticFeedback", "showToast", "copyToClipboard", "readClipboard", "setTerminalContextActive",
		"hasNotificationPermission", "requestNotificationPermission", "showAgentNotification",
		"cancelAgentNotification", "cancelAgentNotificationsForConversation", "isAppInForeground", "saveBlob",
		"getClientStorageItems", "updateClientStorageItems",
		"desktopStartDrag", "desktopMinimize", "desktopToggleMaximize", "desktopClose",
		"desktopToggleFullscreen", "desktopSetZoom", "desktopGetWindowState", "desktopOpenDevTools",
		"desktopRestartCore", "desktopSetPref", "desktopGetPrefs",
		"desktopGetRemoteHostState", "desktopSetRemoteHostEnabled", "desktopRotateRemoteHostToken",
		"desktopShowNotification",
		"getEngineStatus", "switchEngine", "installOpenCodeBinary",
		"cancelOpenCodeInstall", "importOpenCodeBinary", "syncOpenCodeConfig",
	}
	if len(methods) != 145 {
		t.Fatalf("expected 145 methods in test list, got %d", len(methods))
	}
	for _, m := range methods {
		if !strings.Contains(src, m+":") {
			t.Errorf("desktop-bridge.js missing method %q", m)
		}
	}
	if !strings.Contains(src, "__agStartWindowDrag") || !strings.Contains(src, `{"paragrav":"drag"}`) {
		t.Errorf("desktop-bridge.js missing __agStartWindowDrag WebView2 postMessage fast-path")
	}
	if !strings.Contains(src, "__agRewriteSidecarUrl") || !strings.Contains(src, "/__paragrav_sidecar/") {
		t.Errorf("desktop-bridge.js missing __agRewriteSidecarUrl helper")
	}
	if !strings.Contains(src, "__agPickNativeFolder") || !strings.Contains(src, "canceled: true") {
		t.Errorf("desktop-bridge.js missing __agPickNativeFolder native File Explorer helper")
	}

	callbacks := []string{
		"__onDirectoryPicked",
		"__agOnSystemThemeChanged",
		"__onAgAiProfileTestResult",
		"__onAgAiProfileUsageResult",
		"__onAgAiProfileSwitched",
		"__onAgCommandCodeLoginResult",
		"__onAgCommandCodeQuotaResult",
		"__onAgOpenCodeLoginResult",
		"__onAgXaiLoginResult",
		"__onAgXaiQuotaResult",
		"__onAgLocalLlmEvent",
		"__onAgLocalLlmSearchResult",
		"__onAgLocalLlmFilesResult",
		"__onAgLocalLlmScanResult",
		"__onAgCatalogueEvent",
		"__onAgRemoteInstancesResult",
		"__onAgRemoteConnectResult",
		"__onAgWorkspaceState",
		"__onAgVoiceEvent",
		"__onAgNotificationClick",
		"__onAgNotificationPermissionResult",
		"__onAgWindowStateChanged",
		"__agDesktopShortcut",
		"__onAgAmbientThemeChanged",
	}
	if len(callbacks) != 24 {
		t.Fatalf("expected 24 callbacks in test list, got %d", len(callbacks))
	}
	for _, cb := range callbacks {
		if !strings.Contains(src, cb+": true") {
			t.Errorf("desktop-bridge.js missing callback %q", cb)
		}
	}
}

func TestDesktopErgonomicsAndSplashContracts(t *testing.T) {
	css := string(DesktopErgonomicsCSS)
	if strings.Contains(css, ":has(") {
		t.Errorf("desktop-ergonomics.css must not contain :has() selectors")
	}
	for _, sel := range []string{
		"#appearance-desktop-mode",
		"#agy-touch-vibration-row",
		"#agy-keep-screen-on-row",
		"div.space-y-2.agy-has-haptics-row",
		"section.agy-has-haptics-row",
		"#agy-win-controls",
		"#agy-desktop-statusbar",
		"#agy-shortcuts-modal",
		"--pane-titlebar-height: 38px",
		"--right-cluster-width: 192px",
		"--right-cluster-width: 208px",
		`div.absolute.right-0.agy-has-aux-sidebar`,
		`[data-side-panel-strip].agy-gem-strip-empty`,
		`[data-side-panel-strip].agy-strip-below-controls`,
		`max-width: 100% !important;`,
		`[data-testid="side-panel-tab-strip-scroller"]`,
		`[data-split-root="true"] > div:first-child.agy-has-settings-sidebar`,
		`[data-testid="side-panel-new-tab-view"]`,
		`[data-testid="fast-pick-viewport"]`,
		`[data-testid="fastpick"]`,
		`.agy-fastpick-close`,
		`#agy-desktop-remote-host-panel`,
		`.agy-rh-lan-details`,
		`.agy-rh-device-input`,
		`.agy-rh-pairing-code`,
		`#agy-desktop-cuda-panel`,
		`.agy-app-menu-trigger`,
		`.agy-app-menu`,
		`.agy-app-submenu`,
		`[data-testid="conversation-open-in-new-tab-menu-item"]`,
		`[data-testid="model-quota-panel"]`,
		`max-height: calc(100vh - 84px) !important`,
		`contain: none !important`,
		`translate: none !important`,
		`overflow: visible !important`,
		`[data-testid="model-quota-panel"] .grid > span:nth-child(2)`,
		`background-color: #FFFFFF !important`,
		`background-color: #1E2024 !important`,
		`border: 1px solid #DCDCE0 !important`,
		`border: 1px solid #32363E !important`,
		`background-color: #F1F3F6 !important`,
		`background-color: #2A2D34 !important`,
		`width: 336px !important`,
		`width: 264px !important`,
		`width: 184px !important`,
		`width: 312px !important`,
		`.agy-overlay.agy-has-orch-row:not(.agy-has-model-selector)`,
		`.agy-overlay.agy-has-quota-panel:not(.agy-has-model-selector)`,
		`[data-testid="model-selector-orchestrator"] > span.shrink-0.pl-1`,
		`#agy-agent-toast-stack`,
		`.agy-agent-toast`,
		`[data-testid="orchestrator-picker-row"] > span.min-w-0.flex-1:first-child`,
		`[data-testid="orchestrator-picker-row"] > span:first-child > span.min-w-0.flex-1`,
		`[data-testid="byok-section-header"] + div span[data-icon][aria-hidden="true"]:empty`,
		`.agy-remote-modal > .agy-remote-body`,
		`font-variation-settings: "wght" 450`,
		`font-variation-settings: "wght" 500`,
		`[data-testid="settings-search-input"]`,
		`backdrop-filter: none !important`,
		`z-index: 100020 !important`,
		`z-index: 100030 !important`,
		`.agy-ai-backdrop:not([hidden]):not([data-closed]):not([aria-hidden="true"])`,
		`.agy-has-fastpick`,
		`agy-seasonal-off`,
		`[data-agy-hf-litert-panel="1"]`,
		`[data-agy-hf-npu-info="1"]`,
		`[data-agy-hf-accel="npu"]`,
		`[data-testid="sidebar-navigation-items"] a`,
		"width: 248px",
		".agy-desktop-modal-close",
		"#agy-core-recovery",
		"backdrop-filter: blur(12px)",
		"data-agy-plugin-icon-fix",
		`html[data-agy-ambient="true"][data-agy-desktop-platform="windows"]`,
		`var(--agy-amb-popover-backdrop, blur(24px) saturate(140%))`,
		`var(--agy-amb-overlay-backdrop, blur(24px) saturate(140%))`,
		`.animate-overview-panel:not(.bg-transparent):not([data-cards-overlay="true"])`,
		`[data-testid="overview-panel-overview-card"]`,
		`[data-testid="overview-panel"][data-layout="cards"] .bg-card`,
		`.agy-overlay.overflow-y-auto`,
		`html.dark:not([data-agy-ambient="true"])[data-agy-desktop-platform="windows"][data-agy-desktop-mode="true"] body .agy-overlay.surface-glass`,
		`[data-popover-popup]:not(.agy-overlay):not(.surface-glass)`,
		`--app-mobile-font-offset: 0.125rem`,
		`--sdk-font-size-sm: 14px`,
		`.text-\[10px\]`,
		`.text-\[11px\]`,
	} {
		if !strings.Contains(css, sel) {
			t.Errorf("desktop-ergonomics.css missing %q", sel)
		}
	}
	for _, forbidden := range []string{
		`body [data-testid="modal-backdrop"]`,
		`[data-testid="orchestrator-picker-row"] span.min-w-0.flex-1,`,
		`.agy-overlay:has([data-testid="orchestrator-picker-row"]),`,
		`.agy-overlay:has([data-testid="orchestrator-picker-effort"]),`,
		`.agy-overlay:has([data-testid="model-quota-panel"]) {`,
		`blur(var(--agy-amb-popover-blur, 24px))`,
		`blur(var(--agy-amb-blur, 20px))`,
		`var(--agy-amb-canvas-bg)`,
	} {
		if strings.Contains(css, forbidden) {
			t.Errorf("desktop-ergonomics.css must NEVER contain forbidden selector %q", forbidden)
		}
	}
	js := string(DesktopErgonomicsJS)
	for _, needle := range []string{
		"data-agy-kb-open",
		"__agTerminalMobile",
		"setToolbarEnabled(false)",
		"__agAttachSwipeDismiss",
		"dismissAnimated",
		"__agDesktopShortcut",
		"__onAgWindowStateChanged",
		"agy-desktop-modal-close",
		"agy-shortcuts-modal",
		"desktopSetPref",
		"CPU (x64)",
		"This PC",
		"enforceTopbarClearance",
		"clampModelFlyoutsIntoViewport",
		"clampUsageFlyoutIntoViewport",
		"positionLeafFlyout",
		"clearOverlayClamp",
		"attachFlyoutObservers",
		"showAgentNotificationToast",
		"paragrav:agent-notification",
		"installFallbackDesktopNotificationPolyfill",
		"stripModelPickerNativeTitles",
		"polishFastPickModal",
		"formatDesktopModelLabel",
		"__agOpenAiModelsModal",
		"applyDesktopThemeMode",
		"encodeQrMatrix",
		"generateQrSvg",
		"desktopGetRemoteHostState",
		"desktopSetRemoteHostEnabled",
		"desktopRotateRemoteHostToken",
		"agy-desktop-remote-host-panel",
		"buildNativeRemotePairingUrl",
		"refreshNativeRemoteInfo",
		"Cloud WebRTC Remote Control (This PC)",
		"desktop-remote-lan-panel",
		"agy-rh-instance-id",
		"__agNativeRemotePrefs",
		"__agNativeRemoteRpc",
		"agy-desktop-cuda-panel",
		"Install llama.cpp (CUDA)",
		"agy-app-menu",
		"Restart Core Engine",
		"agy-core-recovery",
		"Paragrav stopped working",
		"Paragrav berhenti bekerja",
		"Core Stopped",
		"Inti berhenti",
		"Core Restarting",
		"adjustDesktopZoom",
		"normalizeSettingsSidebar",
		"setSeasonalTouchesEnabled",
		"syncDesktopParentMarkers",
		"agy-nav-svg-icon",
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("desktop-ergonomics.js missing %q", needle)
		}
	}

	if !regexp.MustCompile(`Version \d+\.\d+\.\d+(?:-[A-Za-z0-9._-]+)? \(Core \d+\.\d+\.\d+(?:-[A-Za-z0-9._-]+)?\)`).MatchString(js) {
		t.Errorf("desktop-ergonomics.js missing Version ... (Core ...) string")
	}

	splash := string(SplashHTML)
	for _, needle := range []string{"__setSplashStatus", "__setSplashTheme", "#131314", "#FBF9F7", "Paragrav", "wingBreathe", "70px", "splash-dots"} {
		if !strings.Contains(splash, needle) {
			t.Errorf("splash.html missing %q", needle)
		}
	}
	for _, forbidden := range []string{"wing-wrap", "progress-track", "footer-pill"} {
		if strings.Contains(splash, forbidden) {
			t.Errorf("splash.html should match minimal Android splash without %q", forbidden)
		}
	}

	standalone := string(StandaloneHTML)
	for _, needle := range []string{
		`data-paragrav-standalone="1"`,
		`data-agy-drag-region="1"`,
		`id="btn-app-menu"`,
		`data-agy-app-menu-trigger="1"`,
		"standalone-statusbar",
		"isPlaceholderModelId",
		"text/event-stream",
		"renderMarkdownInto",
		"btn-chat-stop",
		"termHistory",
	} {
		if !strings.Contains(standalone, needle) {
			t.Errorf("standalone.html missing %q", needle)
		}
	}
}

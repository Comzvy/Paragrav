package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/win32"
)

const (
	// MaxClipboardChars matches AndroidBridge.MAX_CLIPBOARD_CHARS (256,000 chars).
	MaxClipboardChars = 256_000
	// MaxBlobBytes matches FileDownloader.MAX_BLOB_BYTES (64 MiB).
	MaxBlobBytes = 64 * 1024 * 1024

	maxHapticPrefChars         = 32
	maxClientStorageDeltaChars = 1024 * 1024
	maxClientStorageBatchKeys  = 512
	maxClientStorageKeyChars   = 256

	// Exact unauthorized JSON payloads matching AndroidBridge.kt & board #8.
	UnauthorizedJSON       = `{"ok":false,"error":"Unauthorized bridge call"}`
	UnauthorizedSwitchJSON = `{"ok":false,"switched":false,"error":"Unauthorized bridge call"}`
	UnauthorizedConfigJSON = `{}`
)

type configReloader interface {
	ReloadConfig() error
}

type blobSaver interface {
	SaveBlob(base64Data, filename, mimeType string) (string, error)
}

type trayMinimizeSetter interface {
	SetMinimizeToTray(enabled bool)
}

// NotificationSender is an optional native notification backend with
// (title, body, tag, silent) parameter order. When nil, Dispatcher delegates
// directly to Options.Host.ShowNotification(tag, title, body, silent).
type NotificationSender interface {
	ShowNotification(title, body, tag string, silent bool) error
}

type methodHandler func(ctx context.Context, args []json.RawMessage) contracts.BridgeResult

type methodSpec struct {
	name             string
	requiresToken    bool
	returnKind       string // "void" | "bool" | "string" | "json"
	unauthorizedVal  any
	handler          methodHandler
}

// Options wires the Paragrav Desktop subsystems into the BridgeDispatcher.
type Options struct {
	Paths          *config.Paths
	Prefs          *config.PrefsStore
	Tokens         *config.SessionTokens
	Ports          config.PortPlan
	Events         contracts.EventPublisher
	Host           contracts.Win32Host
	Window         contracts.WindowController
	Notifications  NotificationSender
	Core           contracts.CoreSupervisor
	Gateway        contracts.GatewayService
	LocalAI        contracts.LocalAIService
	Catalogue      contracts.CatalogueService
	RemoteHost     contracts.RemoteHostService
	GoogleVault    *GoogleAccountVault
	OnUIReady             func()
	OnUIError             func(msg string)
	OnOpenBrowser         func() bool
	OnNotification        func(tag, title, body, cascadeID string, silent bool)
	OnAmbientThemeChanged func(config.AmbientThemePrefs)
}

// Dispatcher implements contracts.BridgeDispatcher for all window.Android
// methods (88 baseline + multi-account + client storage + OpenCode switcher)
// plus the 15 Windows desktop shell, preference, notification & remote host methods (145 total).
type Dispatcher struct {
	paths          *config.Paths
	prefs          *config.PrefsStore
	tokens         *config.SessionTokens
	ports          config.PortPlan
	events         contracts.EventPublisher
	host           contracts.Win32Host
	window         contracts.WindowController
	notifications  NotificationSender
	core           contracts.CoreSupervisor
	gateway        contracts.GatewayService
	localAI        contracts.LocalAIService
	catalogue      contracts.CatalogueService
	remoteHost     contracts.RemoteHostService
	googleVault    *GoogleAccountVault
	openCodeMu     sync.RWMutex
	openCodeDL     contracts.OpenCodeDownloaderService
	openCodeSwitch contracts.OpenCodeSwitcher
	onUIReady             func()
	onUIError             func(msg string)
	onOpenBrowser         func() bool
	onNotification        func(tag, title, body, cascadeID string, silent bool)
	onAmbientThemeChanged func(config.AmbientThemePrefs)

	// Fallback BYOK health tracker & lock when GatewayService is nil (e.g. unit tests).
	byokMu           sync.Mutex
	byokHealth       *byok.AiProfileHealth
	quotaMu          sync.RWMutex
	commandCodeQuota map[string]*byok.CommandCodeQuota
	xaiQuota         map[string]*byok.XaiQuota
	cloudCodeEpoch             atomic.Int64
	commandCodeLoginInProgress atomic.Bool
	openCodeLoginInProgress    atomic.Bool
	xaiLoginInProgress         atomic.Bool
	chatGptLoginInProgress     atomic.Bool
	coreConfigMu               sync.Mutex
	coreRestartMu  sync.Mutex
	loopbackClient *http.Client

	// In-memory mirrored preferences & notification tracking.
	stateMu               sync.RWMutex
	themeMode             string
	ambientTheme          config.AmbientThemePrefs
	keepScreenOn          bool
	desktopMode           bool
	touchHapticsEnabled   bool
	zoomFactor            float64
	minimizeToTray        bool
	sidebarWidth          int
	rightPanelWidth       int
	workspaceRoot         string
	terminalContextActive atomic.Bool

	notifMu          sync.Mutex
	notifSeq         atomic.Int64
	cascadeNotifTags map[string]map[string]bool
	tagToCascade     map[string]string
	tagOrder         []string

	clientStorageMu     sync.RWMutex
	clientStorageLoaded bool
	clientStorage       map[string]string

	methods  map[string]methodSpec
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

var _ contracts.BridgeDispatcher = (*Dispatcher)(nil)

// NewDispatcher constructs a BridgeDispatcher with all 132 registered bridge
// methods.
func NewDispatcher(opts Options) *Dispatcher {
	vault := opts.GoogleVault
	if vault == nil && opts.Paths != nil {
		vault = NewGoogleAccountVault(opts.Paths)
	}
	initPrefs := config.DefaultDesktopPrefs()
	if opts.Prefs != nil {
		initPrefs = opts.Prefs.Get()
	}
	winCtrl := opts.Window
	if winCtrl == nil && opts.Host != nil {
		if wc, ok := opts.Host.(contracts.WindowController); ok {
			winCtrl = wc
		}
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	d := &Dispatcher{
		paths:               opts.Paths,
		prefs:               opts.Prefs,
		tokens:              opts.Tokens,
		ports:               opts.Ports,
		events:              opts.Events,
		host:                opts.Host,
		window:              winCtrl,
		notifications:       opts.Notifications,
		core:                opts.Core,
		gateway:             opts.Gateway,
		localAI:             opts.LocalAI,
		catalogue:           opts.Catalogue,
		remoteHost:          opts.RemoteHost,
		googleVault:         vault,
		onUIReady:             opts.OnUIReady,
		onUIError:             opts.OnUIError,
		onOpenBrowser:         opts.OnOpenBrowser,
		onNotification:        opts.OnNotification,
		onAmbientThemeChanged: opts.OnAmbientThemeChanged,
		byokHealth: byok.NewAiProfileHealth(),
		loopbackClient: &http.Client{
			Timeout: 3 * time.Second,
			Transport: &http.Transport{
				Proxy:               nil,
				MaxIdleConns:        8,
				IdleConnTimeout:     30 * time.Second,
				DisableKeepAlives:   false,
				TLSHandshakeTimeout: 3 * time.Second,
			},
		},
		themeMode:           config.NormalizeThemeMode(initPrefs.Theme),
		ambientTheme:        config.NormalizeAmbientThemePrefs(initPrefs.AmbientTheme),
		keepScreenOn:        initPrefs.KeepScreenOn,
		desktopMode:         initPrefs.DesktopMode,
		touchHapticsEnabled: false, // desktop default
		zoomFactor:          config.ClampZoomFactor(initPrefs.ZoomFactor),
		minimizeToTray:      initPrefs.MinimizeToTray,
		sidebarWidth:        config.ClampSidebarWidth(initPrefs.SidebarWidth),
		rightPanelWidth:     config.ClampRightPanelWidth(initPrefs.RightPanelWidth),
		workspaceRoot:       initPrefs.WorkspaceRoot,
		cascadeNotifTags:    make(map[string]map[string]bool),
		tagToCascade:        make(map[string]string),
		clientStorage:       make(map[string]string),
		methods:             make(map[string]methodSpec, 136),
		bgCtx:               bgCtx,
		bgCancel:            bgCancel,
	}
	d.registerAllMethods()
	return d
}

// Shutdown cancels background bridge operations and waits for them to finish.
func (d *Dispatcher) Shutdown() {
	if d.bgCancel != nil {
		d.bgCancel()
	}
	d.bgWG.Wait()
}

func (d *Dispatcher) bgContext() context.Context {
	if d.bgCtx != nil {
		return d.bgCtx
	}
	return context.Background()
}

// WaitBackground waits for any async bridge goroutines to complete (useful in tests/shutdown).
func (d *Dispatcher) WaitBackground() {
	d.bgWG.Wait()
}

// GoogleVault returns the dispatcher's isolated GoogleAccountVault.
func (d *Dispatcher) GoogleVault() *GoogleAccountVault {
	return d.googleVault
}

// ObserveCoreLogLine forwards core stdout/stderr lines to the Google account vault
// so completed OAuth logins are vaulted immediately.
func (d *Dispatcher) ObserveCoreLogLine(line string) {
	if d.googleVault != nil {
		d.googleVault.ObserveCoreLogLine(line)
	}
}

// RegisteredMethods returns a sorted list of all registered window.Android method names.
func (d *Dispatcher) RegisteredMethods() []string {
	names := make([]string, 0, len(d.methods))
	for name := range d.methods {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// IsTouchHapticsEnabled returns the synced touch haptics preference state.
func (d *Dispatcher) IsTouchHapticsEnabled() bool {
	d.stateMu.RLock()
	v := d.touchHapticsEnabled
	d.stateMu.RUnlock()
	return v
}

// IsTerminalContextActive returns the current terminal selection context flag.
func (d *Dispatcher) IsTerminalContextActive() bool {
	return d.terminalContextActive.Load()
}

// BridgeToken returns the per-session constant-time bridge token.
func (d *Dispatcher) BridgeToken() string {
	if d.tokens == nil {
		return ""
	}
	return d.tokens.BridgeToken
}

// GetThemeMode returns the persisted theme preference ("system", "dark", or "light").
func (d *Dispatcher) GetThemeMode() string {
	if d.prefs != nil {
		return config.NormalizeThemeMode(d.prefs.Get().Theme)
	}
	d.stateMu.RLock()
	m := d.themeMode
	d.stateMu.RUnlock()
	return config.NormalizeThemeMode(m)
}

// GetSystemTheme returns the live OS theme as "dark" or "light".
func (d *Dispatcher) GetSystemTheme() string {
	if d.host != nil {
		raw := strings.ToLower(strings.TrimSpace(d.host.GetSystemTheme()))
		if raw == config.ThemeModeLight || raw == config.ThemeModeDark {
			return raw
		}
	}
	return config.ThemeModeDark
}

// GetResolvedTheme returns the effective theme ("dark" or "light"), resolving "system".
func (d *Dispatcher) GetResolvedTheme() string {
	mode := d.GetThemeMode()
	if mode == config.ThemeModeLight || mode == config.ThemeModeDark {
		return mode
	}
	return d.GetSystemTheme()
}

// IsKeepScreenOn returns the persisted keep-screen-on preference.
func (d *Dispatcher) IsKeepScreenOn() bool {
	if d.prefs != nil {
		return d.prefs.Get().KeepScreenOn
	}
	d.stateMu.RLock()
	v := d.keepScreenOn
	d.stateMu.RUnlock()
	return v
}

// IsDesktopMode returns whether desktop viewport mode is enabled (true on Windows Desktop).
func (d *Dispatcher) IsDesktopMode() bool {
	if d.prefs != nil {
		return d.prefs.Get().DesktopMode
	}
	d.stateMu.RLock()
	v := d.desktopMode
	d.stateMu.RUnlock()
	return v
}

// GetAmbientTheme returns the current normalized Ambient Glass theme config.
func (d *Dispatcher) GetAmbientTheme() config.AmbientThemePrefs {
	d.stateMu.RLock()
	v := d.ambientTheme
	d.stateMu.RUnlock()
	return config.NormalizeAmbientThemePrefs(v)
}

// ApplyAmbientTheme persists normalized Ambient Glass theme settings, updates
// the Win32 DWM titlebar polarity, pushes live updates to Desktop WebView2 and
// any connected LAN SSE clients, and triggers the OnAmbientThemeChanged hook.
func (d *Dispatcher) ApplyAmbientTheme(raw config.AmbientThemePrefs) (config.AmbientThemePrefs, bool) {
	next := config.NormalizeAmbientThemePrefs(raw)
	if !d.applyAmbientTheme(next) {
		return d.GetAmbientTheme(), false
	}
	return next, true
}

// applyAmbientTheme persists Ambient Glass theme settings, syncs DWM titlebar
// polarity, broadcasts live updates via EventHub, and notifies hooks.
func (d *Dispatcher) applyAmbientTheme(raw config.AmbientThemePrefs) bool {
	next := config.NormalizeAmbientThemePrefs(raw)
	d.stateMu.Lock()
	d.ambientTheme = next
	cb := d.onAmbientThemeChanged
	d.stateMu.Unlock()
	if d.prefs != nil {
		if _, err := d.prefs.Update(func(p *config.DesktopPrefs) {
			p.AmbientTheme = next
		}); err != nil {
			return false
		}
	}
	if d.host != nil {
		d.host.SetTitleBarTheme(next.Enabled || d.GetResolvedTheme() == config.ThemeModeDark)
	}
	// Broadcast live to Desktop WebView2 (via ScriptSink) & connected LAN Remote SSE tabs.
	d.publishEvent(CallbackAmbientThemeChanged, next)
	if cb != nil {
		cb(next)
	}
	return true
}

// SetOnAmbientThemeChanged attaches or replaces the post-save ambient theme hook.
func (d *Dispatcher) SetOnAmbientThemeChanged(fn func(config.AmbientThemePrefs)) {
	d.stateMu.Lock()
	d.onAmbientThemeChanged = fn
	d.stateMu.Unlock()
}

// LocalAIEnabledState inspects Desktop's current BYOK config for the managed
// `local-huggingface` profile and returns per-model enabled flags + profile enabled state.
func (d *Dispatcher) LocalAIEnabledState() (map[string]bool, bool) {
	cfg := d.currentAIConfig()
	out := make(map[string]bool)
	profileEnabled := false
	profiles, _ := cfg["profiles"].([]any)
	for _, item := range profiles {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := p["id"].(string)
		managed, _ := p["managedLocalLlm"].(bool)
		if id != "local-huggingface" && !managed {
			continue
		}
		pEn := true
		if v, ok := p["enabled"].(bool); ok {
			pEn = v
		}
		profileEnabled = pEn
		models, _ := p["models"].([]any)
		for _, mItem := range models {
			m, ok := mItem.(map[string]any)
			if !ok {
				continue
			}
			mid, _ := m["modelId"].(string)
			mid = strings.TrimSpace(mid)
			if mid == "" {
				continue
			}
			mEn := true
			if v, ok := m["enabled"].(bool); ok {
				mEn = v
			}
			out[mid] = pEn && mEn
		}
	}
	return out, profileEnabled
}

// NotifySystemThemeChanged updates the native window titlebar when in "system"
// theme mode and emits __agOnSystemThemeChanged() to the frontend.
func (d *Dispatcher) NotifySystemThemeChanged() {
	if d.host != nil {
		d.host.SetTitleBarTheme(d.GetAmbientTheme().Enabled || d.GetResolvedTheme() == config.ThemeModeDark)
	}
	d.publishEvent(CallbackSystemThemeChanged)
}

// GetEngineConfigJSON serializes window.__APP_CONFIG__ with real Windows paths
// and front-door workbench endpoints (avoiding /storage/emulated/0 defaults).
func (d *Dispatcher) GetEngineConfigJSON(workbenchBaseURL string, workbenchPort int) string {
	csrf := ""
	if d.tokens != nil {
		csrf = d.tokens.CSRFToken
	}
	homeDir := ""
	filesDir := ""
	appDataDir := ""
	tmpDir := ""
	runtimeDir := ""
	workspaceRoot := ""
	if d.paths != nil {
		homeDir = d.paths.HomeDir
		filesDir = d.paths.HomeDir
		appDataDir = d.paths.AppDataDir
		tmpDir = d.paths.TmpDir
		runtimeDir = d.paths.CoreDir
		workspaceRoot = d.paths.WorkspaceDir
	}
	if d.prefs != nil {
		if custom := strings.TrimSpace(d.prefs.Get().WorkspaceRoot); custom != "" {
			workspaceRoot = custom
		}
	}
	baseURL := strings.TrimRight(strings.TrimSpace(workbenchBaseURL), "/")
	if baseURL == "" && workbenchPort > 0 {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", workbenchPort)
	}

	cfg := map[string]any{
		"productName":      config.AppName,
		"csrfToken":        csrf,
		"appVersion":       config.AppVersionName,
		"appVersionCode":   config.AppVersionCode,
		"coreVersion":      config.CoreVersion,
		"releaseChannel":   "stable",
		"devMode":          false,
		"enginePort":       workbenchPort,
		"engineBaseUrl":    baseURL,
		"filesDir":         filesDir,
		"runtimeDir":       runtimeDir,
		"home":             homeDir,
		"tmpDir":           tmpDir,
		"appDataDir":       appDataDir,
		"workspaceRoot":    workspaceRoot,
		"shizukuAvailable": false,
		"theme":            d.GetResolvedTheme(),
		"desktopPlatform":  runtime.GOOS,
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// GetEndpointsJSON serializes window.__AG_ENDPOINTS__ pointing at the HTTP front-door.
func (d *Dispatcher) GetEndpointsJSON(workbenchBaseURL string, workbenchPort int) string {
	baseURL := strings.TrimRight(strings.TrimSpace(workbenchBaseURL), "/")
	if baseURL == "" && workbenchPort > 0 {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", workbenchPort)
	}
	b, err := json.Marshal(map[string]any{
		"core":       baseURL,
		"core_http":  baseURL,
		"enginePort": workbenchPort,
	})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// Dispatch invokes a registered window.Android method with strict constant-time
// token verification and exact Android return/unauthorized shapes.
func (d *Dispatcher) Dispatch(
	ctx context.Context,
	method string,
	args []json.RawMessage,
	headerToken string,
) contracts.BridgeResult {
	spec, ok := d.methods[method]
	if !ok {
		return contracts.BridgeResult{
			OK:         false,
			StatusCode: http.StatusNotFound,
			ReturnKind: "void",
			Error:      "unknown bridge method: " + method,
		}
	}
	if spec.requiresToken && !d.verifyToken(args, headerToken) {
		return contracts.BridgeResult{
			OK:         false,
			StatusCode: http.StatusUnauthorized,
			ReturnKind: spec.returnKind,
			Value:      spec.unauthorizedVal,
			Error:      "Unauthorized bridge call",
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return spec.handler(ctx, args)
}

func (d *Dispatcher) verifyToken(args []json.RawMessage, headerToken string) bool {
	expected := d.BridgeToken()
	if expected == "" {
		return false
	}
	if headerToken != "" && !config.ConstantTimeEqual(expected, headerToken) {
		return false
	}
	if len(args) > 0 {
		argTok, ok := decodeStringArg(args, 0)
		if !ok || !config.ConstantTimeEqual(expected, argTok) {
			return false
		}
		return true
	}
	return config.ConstantTimeEqual(expected, headerToken)
}

func (d *Dispatcher) register(name string, requiresToken bool, returnKind string, unauthorizedVal any, handler methodHandler) {
	d.methods[name] = methodSpec{
		name:            name,
		requiresToken:   requiresToken,
		returnKind:      returnKind,
		unauthorizedVal: unauthorizedVal,
		handler:         handler,
	}
}

func (d *Dispatcher) registerAllMethods() {
	// -------------------------------------------------------------------------
	// 1. UI / Files / Navigation (7 methods)
	// -------------------------------------------------------------------------
	d.register("onUiReady", true, "void", nil, d.handleOnUIReady)
	d.register("onUiError", true, "void", nil, d.handleOnUIError)
	d.register("openDirectoryPicker", true, "void", nil, d.handleOpenDirectoryPicker)
	d.register("openAgentBrowser", true, "bool", false, d.handleOpenAgentBrowser)
	d.register("openLocalFile", true, "bool", false, d.handleOpenLocalFile)
	d.register("isDesktopMode", false, "bool", false, d.handleIsDesktopMode)
	d.register("setDesktopMode", true, "void", nil, d.handleSetDesktopMode)

	// -------------------------------------------------------------------------
	// 2. Theme (5 methods)
	// -------------------------------------------------------------------------
	d.register("getTheme", false, "string", "", d.handleGetTheme)
	d.register("getSystemTheme", false, "string", "", d.handleGetSystemTheme)
	d.register("setTheme", true, "bool", false, d.handleSetTheme)
	d.register("setThemeByUser", true, "bool", false, d.handleSetThemeByUser)
	d.register("onVisualThemeChanged", true, "void", nil, d.handleOnVisualThemeChanged)

	// -------------------------------------------------------------------------
	// 3. AI / BYOK & Engine Ready (13 methods)
	// -------------------------------------------------------------------------
	d.register("isHybridAiMode", true, "bool", false, d.handleIsHybridAIMode)
	d.register("enterLocalByokMode", true, "bool", false, d.handleEnterLocalByokMode)
	d.register("getAiConfig", true, "json", UnauthorizedConfigJSON, d.handleGetAIConfig)
	d.register("saveAiConfig", true, "bool", false, d.handleSaveAIConfig)
	d.register("getAiSlotMap", true, "json", UnauthorizedConfigJSON, d.handleGetAISlotMap)
	d.register("saveAiSlotMap", true, "bool", false, d.handleSaveAISlotMap)
	d.register("fetchAiModels", true, "json", UnauthorizedJSON, d.handleFetchAIModels)
	d.register("testAiProfile", true, "json", UnauthorizedJSON, d.handleTestAIProfile)
	d.register("testAiProfileAsync", true, "void", nil, d.handleTestAIProfileAsync)
	d.register("getAiProfileHealth", true, "json", UnauthorizedJSON, d.handleGetAIProfileHealth)
	d.register("resetAiProfileHealth", true, "bool", false, d.handleResetAIProfileHealth)
	d.register("getAiTelemetry", true, "json", UnauthorizedJSON, d.handleGetAITelemetry)
	d.register("resetAiTelemetry", true, "bool", false, d.handleResetAITelemetry)
	d.register("fetchAiProfileUsageAsync", true, "void", nil, d.handleFetchAIProfileUsageAsync)
	d.register("checkEngineReady", true, "bool", false, d.handleCheckEngineReady)

	// -------------------------------------------------------------------------
	// 4. Local AI / Hugging Face / LiteRT-LM (16 methods)
	// -------------------------------------------------------------------------
	d.register("getLocalLlmState", true, "json", UnauthorizedJSON, d.handleGetLocalLLMState)
	d.register("installLocalLlmRuntime", true, "void", nil, d.handleInstallLocalLLMRuntime)
	d.register("installLiteRtRuntime", true, "void", nil, d.handleInstallLiteRTRuntime)
	d.register("searchHuggingFaceModels", true, "void", nil, d.handleSearchHuggingFaceModels)
	d.register("searchHuggingFaceModelsWithFormat", true, "void", nil, d.handleSearchHuggingFaceModelsWithFormat)
	d.register("openLocalModelFilePicker", true, "bool", false, d.handleOpenLocalModelFilePicker)
	d.register("scanExternalLocalModels", true, "void", nil, d.handleScanExternalLocalModels)
	d.register("importLocalModelPath", true, "json", UnauthorizedJSON, d.handleImportLocalModelPath)
	d.register("listHuggingFaceRepoFiles", true, "void", nil, d.handleListHuggingFaceRepoFiles)
	d.register("downloadLocalLlmModel", true, "void", nil, d.handleDownloadLocalLLMModel)
	d.register("cancelLocalLlmDownload", true, "bool", false, d.handleCancelLocalLLMDownload)
	d.register("deleteLocalLlmModel", true, "json", UnauthorizedJSON, d.handleDeleteLocalLLMModel)
	d.register("startLocalLlmServer", true, "json", UnauthorizedJSON, d.handleStartLocalLLMServer)
	d.register("startLocalLlmServerWithOptions", true, "json", UnauthorizedJSON, d.handleStartLocalLLMServerWithOptions)
	d.register("stopLocalLlmServer", true, "json", UnauthorizedJSON, d.handleStopLocalLLMServer)
	d.register("saveLocalLlmSettings", true, "json", UnauthorizedJSON, d.handleSaveLocalLLMSettings)

	// -------------------------------------------------------------------------
	// 5. Google Accounts OAuth (13 methods)
	// -------------------------------------------------------------------------
	d.register("getGoogleAccounts", true, "json", UnauthorizedJSON, d.handleGetGoogleAccounts)
	d.register("beginAddGoogleAccount", true, "json", UnauthorizedJSON, d.handleBeginAddGoogleAccount)
	d.register("resumeOrAddGoogleAccount", true, "json", UnauthorizedSwitchJSON, d.handleResumeOrAddGoogleAccount)
	d.register("cancelAddGoogleAccount", true, "json", UnauthorizedJSON, d.handleCancelAddGoogleAccount)
	d.register("switchGoogleAccount", true, "json", UnauthorizedSwitchJSON, d.handleSwitchGoogleAccount)
	d.register("removeGoogleAccount", true, "json", UnauthorizedJSON, d.handleRemoveGoogleAccount)
	d.register("setGoogleAccountEnabled", true, "json", UnauthorizedJSON, d.handleSetGoogleAccountEnabled)
	d.register("moveGoogleAccountPriority", true, "json", UnauthorizedJSON, d.handleMoveGoogleAccountPriority)
	d.register("resetGoogleAccountCooldown", true, "json", UnauthorizedJSON, d.handleResetGoogleAccountCooldown)
	d.register("saveGoogleAccountSettings", true, "json", UnauthorizedJSON, d.handleSaveGoogleAccountSettings)
	d.register("reportGoogleQuotaExhausted", true, "json", UnauthorizedSwitchJSON, d.handleReportGoogleQuotaExhausted)
	d.register("syncGoogleAccountMetadata", true, "void", nil, d.handleSyncGoogleAccountMetadata)
	d.register("syncGoogleAccountQuotaDetails", true, "void", nil, d.handleSyncGoogleAccountQuotaDetails)

	// ---------------------------------------------------------------------------
	// 5b. CommandCode Multi-Account (4 methods)
	// ---------------------------------------------------------------------------
	d.register("openFullScreenAccount", true, "bool", false, d.handleOpenFullScreenAccount)
	d.register("getCommandCodeAccounts", true, "json", UnauthorizedJSON, d.handleGetCommandCodeAccounts)
	d.register("beginCommandCodeLogin", true, "bool", false, d.handleBeginCommandCodeLogin)
	d.register("switchCommandCodeAccount", true, "bool", false, d.handleSwitchCommandCodeAccount)
	d.register("removeCommandCodeAccount", true, "bool", false, d.handleRemoveCommandCodeAccount)
	d.register("syncCommandCodeQuota", true, "bool", false, d.handleSyncCommandCodeQuota)

	// ---------------------------------------------------------------------------
	// 5c. OpenCode Multi-Account (5 methods)
	// ---------------------------------------------------------------------------
	d.register("getOpenCodeAccounts", true, "json", UnauthorizedJSON, d.handleGetOpenCodeAccounts)
	d.register("beginOpenCodeLogin", true, "bool", false, d.handleBeginOpenCodeLogin)
	d.register("addOpenCodeApiKey", true, "bool", false, d.handleAddOpenCodeApiKey)
	d.register("importOpenCodeAuthFile", true, "bool", false, d.handleImportOpenCodeAuthFile)
	d.register("switchOpenCodeAccount", true, "bool", false, d.handleSwitchOpenCodeAccount)
	d.register("removeOpenCodeAccount", true, "bool", false, d.handleRemoveOpenCodeAccount)

	// ---------------------------------------------------------------------------
	// 5d. xAI / Grok Build Multi-Account (6 methods)
	// ---------------------------------------------------------------------------
	d.register("getXaiAccounts", true, "json", UnauthorizedJSON, d.handleGetXaiAccounts)
	d.register("beginXaiOAuthLogin", true, "bool", false, d.handleBeginXaiOAuthLogin)
	d.register("openXaiConsole", true, "bool", false, d.handleOpenXaiConsole)
	d.register("addXaiApiKey", true, "bool", false, d.handleAddXaiApiKey)
	d.register("switchXaiAccount", true, "bool", false, d.handleSwitchXaiAccount)
	d.register("removeXaiAccount", true, "bool", false, d.handleRemoveXaiAccount)
	d.register("saveXaiBillingConfig", true, "bool", false, d.handleSaveXaiBillingConfig)
	d.register("syncXaiQuota", true, "bool", false, d.handleSyncXaiQuota)

	// ---------------------------------------------------------------------------
	// 5e. ChatGPT Account (6 methods)
	// ---------------------------------------------------------------------------
	d.register("getChatGptAccounts", true, "json", UnauthorizedJSON, d.handleGetChatGptAccounts)
	d.register("beginChatGptOAuthLogin", true, "bool", false, d.handleBeginChatGptOAuthLogin)
	d.register("addChatGptApiKey", true, "bool", false, d.handleAddChatGptApiKey)
	d.register("openChatGptConsole", true, "bool", false, d.handleOpenChatGptConsole)
	d.register("switchChatGptAccount", true, "bool", false, d.handleSwitchChatGptAccount)
	d.register("removeChatGptAccount", true, "bool", false, d.handleRemoveChatGptAccount)

	// ---------------------------------------------------------------------------
	// 5f. Claude Console Multi-Account (5 methods)
	// ---------------------------------------------------------------------------
	d.register("getClaudeAccounts", true, "json", UnauthorizedJSON, d.handleGetClaudeAccounts)
	d.register("addClaudeApiKey", true, "bool", false, d.handleAddClaudeApiKey)
	d.register("openClaudeConsole", true, "bool", false, d.handleOpenClaudeConsole)
	d.register("switchClaudeAccount", true, "bool", false, d.handleSwitchClaudeAccount)
	d.register("removeClaudeAccount", true, "bool", false, d.handleRemoveClaudeAccount)

	// -------------------------------------------------------------------------
	// 6. Voice (7 methods)
	// -------------------------------------------------------------------------
	d.register("isVoiceRecognitionAvailable", false, "bool", false, d.handleIsVoiceRecognitionAvailable)
	d.register("startVoiceRecognition", true, "bool", false, d.handleStartVoiceRecognition)
	d.register("stopVoiceRecognition", true, "void", nil, d.handleStopVoiceRecognition)
	d.register("cancelVoiceRecognition", true, "void", nil, d.handleCancelVoiceRecognition)
	d.register("transcribeAudio", true, "json", UnauthorizedJSON, d.handleTranscribeAudio)
	d.register("speakText", true, "void", nil, d.handleSpeakText)
	d.register("stopSpeaking", true, "void", nil, d.handleStopSpeaking)

	// -------------------------------------------------------------------------
	// 7. Catalogue & Local Plugins (6 methods)
	// -------------------------------------------------------------------------
	d.register("listInstalledCatalogue", true, "json", UnauthorizedJSON, d.handleListInstalledCatalogue)
	d.register("installCatalogueItem", true, "json", UnauthorizedJSON, d.handleInstallCatalogueItem)
	d.register("uninstallCatalogueItem", true, "json", UnauthorizedJSON, d.handleUninstallCatalogueItem)
	d.register("restartCoreForCatalogue", true, "bool", false, d.handleRestartCoreForCatalogue)
	d.register("installLocalPlugin", true, "json", UnauthorizedJSON, d.handleInstallLocalPlugin)
	d.register("removeLocalPlugin", true, "json", UnauthorizedJSON, d.handleRemoveLocalPlugin)

	// -------------------------------------------------------------------------
	// 8. Remote Desktop (9 methods)
	// -------------------------------------------------------------------------
	d.register("getRemoteConfig", true, "json", UnauthorizedJSON, d.handleGetRemoteConfig)
	d.register("saveRemoteDesktop", true, "json", UnauthorizedJSON, d.handleSaveRemoteDesktop)
	d.register("deleteRemoteDesktop", true, "json", UnauthorizedJSON, d.handleDeleteRemoteDesktop)
	d.register("setRemotePreferences", true, "json", UnauthorizedJSON, d.handleSetRemotePreferences)
	d.register("connectRemoteDesktop", true, "bool", false, d.handleConnectRemoteDesktop)
	d.register("getRemoteWorkspaceState", true, "json", UnauthorizedJSON, d.handleGetRemoteWorkspaceState)
	d.register("fetchRemoteInstancesAsync", true, "void", nil, d.handleFetchRemoteInstancesAsync)
	d.register("switchToLocalWorkspace", true, "void", nil, d.handleSwitchToLocalWorkspace)
	d.register("disconnectRemoteDesktop", true, "void", nil, d.handleDisconnectRemoteDesktop)

	// -------------------------------------------------------------------------
	// 9. Haptics / Clipboard / Terminal / Notifications / Download (13 methods)
	// -------------------------------------------------------------------------
	d.register("performHapticFeedback", true, "void", nil, d.handlePerformHapticFeedback)
	d.register("performTouchHaptic", false, "void", nil, d.handlePerformTouchHaptic)
	d.register("showToast", true, "void", nil, d.handleShowToast)
	d.register("copyToClipboard", true, "bool", false, d.handleCopyToClipboard)
	d.register("readClipboard", true, "string", "", d.handleReadClipboard)
	d.register("setTerminalContextActive", true, "void", nil, d.handleSetTerminalContextActive)
	d.register("hasNotificationPermission", true, "bool", false, d.handleHasNotificationPermission)
	d.register("requestNotificationPermission", true, "bool", false, d.handleRequestNotificationPermission)
	d.register("showAgentNotification", true, "bool", false, d.handleShowAgentNotification)
	d.register("cancelAgentNotification", true, "void", nil, d.handleCancelAgentNotification)
	d.register("cancelAgentNotificationsForConversation", true, "void", nil, d.handleCancelAgentNotificationsForConversation)
	d.register("isAppInForeground", true, "bool", false, d.handleIsAppInForeground)
	d.register("saveBlob", true, "void", nil, d.handleSaveBlob)
	d.register("getClientStorageItems", true, "json", UnauthorizedConfigJSON, d.handleGetClientStorageItems)
	d.register("updateClientStorageItems", true, "bool", false, d.handleUpdateClientStorageItems)

	// -------------------------------------------------------------------------
	// 10. Windows Desktop Chrome, Zoom, Fullscreen, UI Prefs, Notifications & Remote Host (15 methods)
	// -------------------------------------------------------------------------
	d.register("desktopStartDrag", true, "void", nil, d.handleDesktopStartDrag)
	d.register("desktopMinimize", true, "void", nil, d.handleDesktopMinimize)
	d.register("desktopToggleMaximize", true, "bool", false, d.handleDesktopToggleMaximize)
	d.register("desktopClose", true, "void", nil, d.handleDesktopClose)
	d.register("desktopToggleFullscreen", true, "bool", false, d.handleDesktopToggleFullscreen)
	d.register("desktopSetZoom", true, "json", UnauthorizedJSON, d.handleDesktopSetZoom)
	d.register("desktopGetWindowState", true, "json", UnauthorizedJSON, d.handleDesktopGetWindowState)
	d.register("desktopOpenDevTools", true, "bool", false, d.handleDesktopOpenDevTools)
	d.register("desktopRestartCore", true, "bool", false, d.handleDesktopRestartCore)
	d.register("desktopSetPref", true, "bool", false, d.handleDesktopSetPref)
	d.register("desktopGetPrefs", true, "json", UnauthorizedJSON, d.handleDesktopGetPrefs)
	d.register("desktopGetRemoteHostState", true, "json", UnauthorizedJSON, d.handleDesktopGetRemoteHostState)
	d.register("desktopSetRemoteHostEnabled", true, "json", UnauthorizedJSON, d.handleDesktopSetRemoteHostEnabled)
	d.register("desktopRotateRemoteHostToken", true, "json", UnauthorizedJSON, d.handleDesktopRotateRemoteHostToken)
	d.register("desktopShowNotification", true, "bool", false, d.handleDesktopShowNotification)

	// Dual-Engine OpenCode Switcher (6 token-gated methods)
	d.register("getEngineStatus", true, "json", UnauthorizedJSON, d.handleGetEngineStatus)
	d.register("switchEngine", true, "bool", false, d.handleSwitchEngine)
	d.register("installOpenCodeBinary", true, "bool", false, d.handleInstallOpenCodeBinary)
	d.register("cancelOpenCodeInstall", true, "bool", false, d.handleCancelOpenCodeInstall)
	d.register("importOpenCodeBinary", true, "bool", false, d.handleImportOpenCodeBinary)
	d.register("syncOpenCodeConfig", true, "bool", false, d.handleSyncOpenCodeConfig)
}

// ---------------------------------------------------------------------------
// 1. UI / Files / Navigation Handlers
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleOnUIReady(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.onUIReady != nil {
		d.onUIReady()
	}
	return okVoid()
}

func (d *Dispatcher) handleOnUIError(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	msg, _ := decodeStringArg(args, 1)
	if d.onUIError != nil {
		d.onUIError(msg)
	}
	return okVoid()
}

func (d *Dispatcher) handleOpenDirectoryPicker(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	d.runAsync(func() {
		if d.host == nil {
			d.publishEvent(CallbackDirectoryPicked, nil)
			return
		}
		initialDir := ""
		if d.prefs != nil {
			initialDir = strings.TrimSpace(d.prefs.Get().WorkspaceRoot)
		}
		if initialDir == "" && d.paths != nil {
			initialDir = d.paths.WorkspaceDir
		}
		picked, err := d.host.PickDirectory("Select Workspace Directory", initialDir)
		if err != nil || strings.TrimSpace(picked) == "" {
			d.publishEvent(CallbackDirectoryPicked, nil)
			return
		}
		d.publishEvent(CallbackDirectoryPicked, picked)
	})
	return okVoid()
}

func (d *Dispatcher) handleOpenAgentBrowser(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.onOpenBrowser != nil {
		return okBool(d.onOpenBrowser())
	}
	return okBool(false)
}

func (d *Dispatcher) handleOpenLocalFile(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	raw, _ := decodeStringArg(args, 1)
	if d.host == nil {
		return okBool(false)
	}
	cleanPath, ok := normalizeLocalFilePath(raw)
	if !ok {
		return okBool(false)
	}
	if _, err := os.Stat(cleanPath); err != nil {
		return okBool(false)
	}
	if d.isSensitiveInternalPath(cleanPath) {
		return okBool(false)
	}
	if err := d.host.OpenLocalFile(cleanPath); err != nil {
		return okBool(false)
	}
	return okBool(true)
}

func (d *Dispatcher) handleIsDesktopMode(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okBool(d.IsDesktopMode())
}

func (d *Dispatcher) handleSetDesktopMode(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	enabled := decodeBoolArg(args, 1, true)
	d.stateMu.Lock()
	d.desktopMode = enabled
	d.stateMu.Unlock()
	if d.prefs != nil {
		_, _ = d.prefs.Update(func(p *config.DesktopPrefs) {
			p.DesktopMode = enabled
		})
	}
	return okVoid()
}

// ---------------------------------------------------------------------------
// 2. Theme Handlers
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetTheme(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okString(d.GetResolvedTheme())
}

func (d *Dispatcher) handleGetSystemTheme(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okString(d.GetSystemTheme())
}

func (d *Dispatcher) applyExplicitTheme(rawMode string) bool {
	var normalized string
	switch strings.ToLower(strings.TrimSpace(rawMode)) {
	case config.ThemeModeLight:
		normalized = config.ThemeModeLight
	case config.ThemeModeDark:
		normalized = config.ThemeModeDark
	case config.ThemeModeSystem, "default":
		normalized = config.ThemeModeSystem
	default:
		return false
	}
	d.stateMu.Lock()
	d.themeMode = normalized
	d.stateMu.Unlock()
	if d.prefs != nil {
		_, _ = d.prefs.Update(func(p *config.DesktopPrefs) {
			p.Theme = normalized
		})
	}
	d.syncThemeToCoreConfig(normalized)
	if d.host != nil {
		d.host.SetTitleBarTheme(d.GetAmbientTheme().Enabled || d.GetResolvedTheme() == config.ThemeModeDark)
	}
	return true
}

func (d *Dispatcher) syncThemeToCoreConfig(normalizedMode string) {
	if d.paths == nil || strings.TrimSpace(d.paths.GeminiConfigDir) == "" {
		return
	}
	var coreEnum string
	switch normalizedMode {
	case config.ThemeModeDark:
		coreEnum = "THEME_MODE_DARK"
	case config.ThemeModeLight:
		coreEnum = "THEME_MODE_LIGHT"
	default:
		coreEnum = "THEME_MODE_INHERIT"
	}

	d.coreConfigMu.Lock()
	defer d.coreConfigMu.Unlock()

	configFile := filepath.Join(d.paths.GeminiConfigDir, "config.json")
	root := make(map[string]any)
	if raw, err := os.ReadFile(configFile); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil && parsed != nil {
			root = parsed
		}
	}
	userSettings, ok := root["userSettings"].(map[string]any)
	if !ok || userSettings == nil {
		userSettings = make(map[string]any)
		root["userSettings"] = userSettings
	}
	if prev, _ := userSettings["themeMode"].(string); prev == coreEnum {
		return
	}
	userSettings["themeMode"] = coreEnum
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return
	}
	encoded = append(encoded, '\n')
	_ = config.WriteTextFileAtomic(configFile, encoded)
}

func (d *Dispatcher) handleSetTheme(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	mode, _ := decodeStringArg(args, 1)
	return okBool(d.applyExplicitTheme(mode))
}

func (d *Dispatcher) handleSetThemeByUser(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	mode, _ := decodeStringArg(args, 1)
	return okBool(d.applyExplicitTheme(mode))
}

func (d *Dispatcher) handleOnVisualThemeChanged(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	visual, _ := decodeStringArg(args, 1)
	low := strings.ToLower(strings.TrimSpace(visual))
	if low != config.ThemeModeDark && low != config.ThemeModeLight {
		return okVoid()
	}
	dark := low == config.ThemeModeDark
	// When Ambient Glass is active, the UI renders in dark obsidian polarity —
	// keep the DWM titlebar dark without overwriting the user's underlying themeMode.
	if d.GetAmbientTheme().Enabled {
		if d.host != nil {
			d.host.SetTitleBarTheme(true)
		}
		return okVoid()
	}
	// Only reconcile persisted themeMode when the painted visual theme actually
	// diverges from the current resolved mode — preserves explicit "dark"/"light"
	// user pins when the OS happens to match.
	if d.GetResolvedTheme() != low {
		sysDark := d.GetSystemTheme() == config.ThemeModeDark
		reconciled := config.ThemeModeLight
		if dark == sysDark {
			reconciled = config.ThemeModeSystem
		} else if dark {
			reconciled = config.ThemeModeDark
		}
		if reconciled != d.GetThemeMode() {
			d.stateMu.Lock()
			d.themeMode = reconciled
			d.stateMu.Unlock()
			if d.prefs != nil {
				_, _ = d.prefs.Update(func(p *config.DesktopPrefs) {
					p.Theme = reconciled
				})
			}
		}
	}
	if d.host != nil {
		d.host.SetTitleBarTheme(dark)
	}
	return okVoid()
}

// ---------------------------------------------------------------------------
// 3. AI / BYOK & Engine Ready Handlers
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleIsHybridAIMode(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.googleVault == nil {
		return okBool(false)
	}
	return okBool(d.googleVault.HasDiskToken())
}

func (d *Dispatcher) handleEnterLocalByokMode(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.googleVault == nil {
		return okBool(false)
	}
	ok := d.googleVault.EnterLocalByokMode()
	if ok {
		d.restartCoreAndReloadAsync()
	}
	return okBool(ok)
}

func (d *Dispatcher) currentAIConfig() map[string]any {
	if d.gateway != nil {
		if cfg := d.gateway.GetAIConfig(); cfg != nil {
			return cfg
		}
	}
	return d.loadFallbackBYOKConfig()
}

func (d *Dispatcher) isBYOKEnabled() bool {
	cfg := d.currentAIConfig()
	enabled, _ := cfg["enabled"].(bool)
	return enabled
}

func shouldUseLocalCloudCodeProxy(cfg map[string]any) bool {
	if cfg == nil {
		return false
	}
	enabled, _ := cfg["enabled"].(bool)
	if !enabled {
		return false
	}
	return len(byok.FilterUsableSpecs(byok.ExtractSpecs(cfg))) > 0
}

func (d *Dispatcher) resolveGatewayPort() int {
	if d.gateway != nil && d.gateway.Port() > 0 {
		return d.gateway.Port()
	}
	if d.ports.GatewayPort > 0 {
		return d.ports.GatewayPort
	}
	return config.DefaultGatewayPort
}

// invalidateCoreCloudCodeCache mirrors CloudCodeHybridProxy.invalidateCoreCaches:
// posts SetCloudCodeURL to language_server's local HTTP ConnectRPC port so it
// flushes CodeAssistClient caches and switches Direct <-> Local /cloudcode Proxy
// routing in-place without restarting the core process.
func (d *Dispatcher) invalidateCoreCloudCodeCache(wantProxy bool) bool {
	if d.core == nil || !d.core.IsReady() {
		return false
	}
	httpPort := d.core.HTTPPort()
	csrf := ""
	if d.tokens != nil {
		csrf = strings.TrimSpace(d.tokens.CSRFToken)
	}
	if httpPort <= 0 || csrf == "" {
		return false
	}
	var targetURL string
	if wantProxy {
		gwPort := d.resolveGatewayPort()
		if gwPort <= 0 {
			return false
		}
		gwToken := ""
		if d.gateway != nil {
			gwToken = strings.TrimSpace(d.gateway.GatewayToken())
		}
		if gwToken == "" && d.tokens != nil {
			gwToken = strings.TrimSpace(d.tokens.GatewayToken)
		}
		epoch := d.cloudCodeEpoch.Add(1)
		targetURL = byok.BuildCloudCodeEndpointURL(gwPort, gwToken, int(epoch))
	} else {
		if len(byok.DefaultCloudCodeHosts) == 0 {
			return false
		}
		targetURL = byok.DefaultCloudCodeHosts[0]
	}
	body, err := json.Marshal(map[string]string{"url": targetURL})
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/exa.language_server_pb.LanguageServerService/SetCloudCodeURL", httpPort)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("X-Codeium-Csrf-Token", csrf)
	client := d.loopbackClient
	if client == nil {
		client = &http.Client{
			Timeout:   3 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// invalidateCoreGatewayCache posts GetUserStatus({forceRefresh:true}) to
// language_server's local HTTP ConnectRPC port so Pure BYOK (AGY_LLM_GATEWAY_*)
// mode re-fetches /v1/models or /v1beta/models in-place without restarting the
// core process or reloading WebView2.
func (d *Dispatcher) invalidateCoreGatewayCache() bool {
	if d.core == nil || !d.core.IsReady() {
		return false
	}
	httpPort := d.core.HTTPPort()
	csrf := ""
	if d.tokens != nil {
		csrf = strings.TrimSpace(d.tokens.CSRFToken)
	}
	if httpPort <= 0 || csrf == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/exa.language_server_pb.LanguageServerService/GetUserStatus", httpPort)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader([]byte(`{"forceRefresh":true}`)))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("X-Codeium-Csrf-Token", csrf)
	client := d.loopbackClient
	if client == nil {
		client = &http.Client{
			Timeout:   3 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// isPureBYOKConfigCompatibleWithGateway reports whether newCfg can be served
// live by a running language_server in Pure BYOK gateway mode without a restart.
// Mirrors AiModelManager.isPureByokConfigCompatibleWithRunningGateway on Android.
func isPureBYOKConfigCompatibleWithGateway(runningGatewayMode bool, runningWireProtocol string, cfg map[string]any) bool {
	if !runningGatewayMode {
		return false
	}
	return strings.ToLower(strings.TrimSpace(runningWireProtocol)) == "genai"
}

func (d *Dispatcher) loadFallbackBYOKConfig() map[string]any {
	d.byokMu.Lock()
	defer d.byokMu.Unlock()
	if d.paths != nil && d.paths.BYOKConfigFile != "" {
		if st, err := byok.LoadStoredState(d.paths.BYOKConfigFile); err == nil && st != nil && st.Config != nil {
			return st.Config
		}
	}
	return byok.BuildDefaultConfig()
}

func (d *Dispatcher) handleGetAIConfig(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.gateway != nil {
		raw := strings.TrimSpace(d.gateway.GetAIConfigJSON())
		if raw != "" {
			return okJSON(raw)
		}
	}
	cfg := d.loadFallbackBYOKConfig()
	b, err := json.Marshal(cfg)
	if err != nil {
		return okJSON("{}")
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleSaveAIConfig(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	rawJSON, _ := decodeStringArg(args, 1)
	if strings.TrimSpace(rawJSON) == "" {
		return okBool(false)
	}

	prevCfg := d.currentAIConfig()
	prevEnabled, _ := prevCfg["enabled"].(bool)
	prevShouldProxy := shouldUseLocalCloudCodeProxy(prevCfg)
	saved := false
	if d.gateway != nil {
		ok, err := d.gateway.SaveAIConfigJSON(rawJSON)
		if err != nil || !ok {
			return okBool(false)
		}
		saved = true
	} else {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil || parsed == nil {
			return okBool(false)
		}
		normalized := byok.MigrateAndNormalizeConfig(parsed)
		if d.paths != nil && d.paths.BYOKConfigFile != "" {
			d.byokMu.Lock()
			var existingSlots map[string]int
			if st, err := byok.LoadStoredState(d.paths.BYOKConfigFile); err == nil && st != nil {
				existingSlots = st.SlotMap
			}
			_, err := byok.SaveStoredState(d.paths.BYOKConfigFile, normalized, existingSlots)
			d.byokMu.Unlock()
			if err != nil {
				return okBool(false)
			}
		}
		saved = true
	}

	if saved {
		hasGoogleToken := d.googleVault != nil && d.googleVault.HasDiskToken()
		wasPendingAddAccount := !hasGoogleToken && d.googleVault != nil && d.googleVault.IsPendingAddAccount()
		if wasPendingAddAccount {
			d.googleVault.ClearPendingAddAccount()
		}
		newCfg := d.currentAIConfig()
		newEnabled, _ := newCfg["enabled"].(bool)
		newShouldProxy := shouldUseLocalCloudCodeProxy(newCfg)

		if !hasGoogleToken {
			if wasPendingAddAccount {
				// Exiting Google login/add-account gate into Pure BYOK gateway mode: restart core + reload.
				d.restartCoreAndReloadAsync()
			} else if d.core != nil && d.core.IsReady() {
				st := d.core.Status()
				if isPureBYOKConfigCompatibleWithGateway(st.GatewayMode, st.GatewayWireProtocol, newCfg) {
					// Pure BYOK mode already running on a compatible gateway protocol:
					// bust language_server's gateway model cache in-place via
					// GetUserStatus(forceRefresh=true) with ZERO core restart and ZERO WebView reload.
					d.runAsync(func() {
						_ = d.invalidateCoreGatewayCache()
					})
				} else {
					// Core was not in gateway mode or needs a genai -> openai wire-protocol switch.
					d.restartCoreAndReloadAsync()
				}
			}
		} else if newShouldProxy || prevShouldProxy || prevEnabled != newEnabled {
			// Hybrid Google + BYOK mode: invalidate core's CloudCode catalog caches in-place via
			// SetCloudCodeURL (AndroidBridge.kt parity), falling back to restart+reload if RPC fails
			// when proxy routing changed.
			routingChanged := prevShouldProxy != newShouldProxy || prevEnabled != newEnabled
			d.runAsync(func() {
				if d.invalidateCoreCloudCodeCache(newShouldProxy) {
					return
				}
				if routingChanged {
					d.restartCoreAndReloadSync()
				}
			})
		}
	}
	return okBool(saved)
}

// SyncExternalBYOKChange refreshes language_server's CloudCode routing (or Pure BYOK
// gateway model cache) and notifies the local workbench UI after byok-config.json is
// modified externally (e.g., saved from an authenticated Paragrav Android Remote session).
func (d *Dispatcher) SyncExternalBYOKChange() {
	cfg := d.currentAIConfig()
	wantProxy := shouldUseLocalCloudCodeProxy(cfg)
	hasGoogleToken := d.googleVault != nil && d.googleVault.HasDiskToken()
	if hasGoogleToken {
		d.runAsync(func() {
			_ = d.invalidateCoreCloudCodeCache(wantProxy)
		})
	} else if d.core != nil && d.core.IsReady() {
		st := d.core.Status()
		if isPureBYOKConfigCompatibleWithGateway(st.GatewayMode, st.GatewayWireProtocol, cfg) {
			d.runAsync(func() {
				_ = d.invalidateCoreGatewayCache()
			})
		} else {
			d.restartCoreAndReloadAsync()
		}
	}
	if d.events != nil {
		activeID, _ := cfg["activeProfileId"].(string)
		d.events.Publish(contracts.BridgeEvent{
			Callback: "__onAgAiProfileSwitched",
			Args: []any{
				map[string]any{
					"toId":   activeID,
					"reason": "remote_sync",
				},
			},
		})
	}
}

func (d *Dispatcher) handleGetAISlotMap(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	slots := map[string]int{}
	if d.paths != nil && d.paths.BYOKConfigFile != "" {
		d.byokMu.Lock()
		st, err := byok.LoadStoredState(d.paths.BYOKConfigFile)
		d.byokMu.Unlock()
		if err == nil && st != nil && st.SlotMap != nil {
			slots = byok.SanitizeSlotMapInt(st.SlotMap)
		}
	}
	b, err := json.Marshal(slots)
	if err != nil {
		return okJSON("{}")
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleSaveAISlotMap(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	rawJSON, _ := decodeStringArg(args, 1)
	if strings.TrimSpace(rawJSON) == "" {
		return okBool(false)
	}
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &rawMap); err != nil || rawMap == nil {
		return okBool(false)
	}
	clean := byok.SanitizeSlotMap(rawMap)
	if len(rawMap) > 0 && len(clean) == 0 {
		return okBool(false)
	}

	if d.paths != nil && d.paths.BYOKConfigFile != "" {
		cfg := d.currentAIConfig()
		d.byokMu.Lock()
		if cfg == nil {
			if st, err := byok.LoadStoredState(d.paths.BYOKConfigFile); err == nil && st != nil && st.Config != nil {
				cfg = st.Config
			} else {
				cfg = byok.BuildDefaultConfig()
			}
		}
		_, err := byok.SaveStoredState(d.paths.BYOKConfigFile, cfg, clean)
		d.byokMu.Unlock()
		if err != nil {
			return okBool(false)
		}
	}

	if d.gateway != nil {
		if reloader, ok := d.gateway.(configReloader); ok {
			_ = reloader.ReloadConfig()
		}
	}
	if d.googleVault != nil && d.googleVault.HasDiskToken() && shouldUseLocalCloudCodeProxy(d.currentAIConfig()) {
		d.runAsync(func() {
			d.invalidateCoreCloudCodeCache(true)
		})
	}
	return okBool(true)
}

func (d *Dispatcher) handleFetchAIModels(ctx context.Context, args []json.RawMessage) contracts.BridgeResult {
	providerID, _ := decodeStringArg(args, 1)
	baseURL, _ := decodeStringArg(args, 2)
	apiKey, _ := decodeStringArg(args, 3)
	wireProtocol, _ := decodeStringArg(args, 4)

	if d.gateway != nil {
		return okJSON(d.gateway.FetchAIModelsJSON(ctx, providerID, baseURL, apiKey, wireProtocol))
	}
	res := byok.FetchModelsFromProvider(ctx, providerID, baseURL, apiKey, wireProtocol)
	return okJSON(byok.MarshalFetchModelsResult(res))
}

func (d *Dispatcher) runTestAIProfile(ctx context.Context, profileID, providerID, baseURL, apiKey, wireProtocol string) string {
	if d.gateway != nil {
		return d.gateway.TestAIProfileJSON(ctx, profileID, providerID, baseURL, apiKey, wireProtocol)
	}
	cfg := d.loadFallbackBYOKConfig()
	res := byok.TestProfileAndFetchModels(ctx, d.byokHealth, cfg, profileID, providerID, baseURL, apiKey, wireProtocol)
	return byok.MarshalFetchModelsResult(res)
}

func (d *Dispatcher) handleTestAIProfile(ctx context.Context, args []json.RawMessage) contracts.BridgeResult {
	profileID, _ := decodeStringArg(args, 1)
	providerID, _ := decodeStringArg(args, 2)
	baseURL, _ := decodeStringArg(args, 3)
	apiKey, _ := decodeStringArg(args, 4)
	wireProtocol, _ := decodeStringArg(args, 5)
	return okJSON(d.runTestAIProfile(ctx, profileID, providerID, baseURL, apiKey, wireProtocol))
}

func (d *Dispatcher) handleTestAIProfileAsync(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	profileID, _ := decodeStringArg(args, 2)
	providerID, _ := decodeStringArg(args, 3)
	baseURL, _ := decodeStringArg(args, 4)
	apiKey, _ := decodeStringArg(args, 5)
	wireProtocol, _ := decodeStringArg(args, 6)

	d.runAsync(func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		raw := d.runTestAIProfile(bgCtx, profileID, providerID, baseURL, apiKey, wireProtocol)
		d.publishEvent(CallbackAiProfileTestResult, requestID, parseJSONObjectArg(raw))
	})
	return okVoid()
}

func (d *Dispatcher) handleGetAIProfileHealth(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.gateway != nil {
		return okJSON(d.gateway.GetAIProfileHealthJSON())
	}
	cfg := d.loadFallbackBYOKConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	snap := d.byokHealth.ToStatusJSON(time.Now().UnixMilli(), activeID)
	b, err := json.Marshal(snap)
	if err != nil {
		return okJSON(`{"ok":false,"error":"failed to serialize health"}`)
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleResetAIProfileHealth(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	profileID, _ := decodeStringArg(args, 1)
	if d.gateway != nil {
		d.gateway.ResetAIProfileHealth(profileID)
		return okBool(true)
	}
	if strings.TrimSpace(profileID) == "" {
		d.byokHealth.ClearAll()
	} else {
		d.byokHealth.ClearProfile(strings.TrimSpace(profileID))
	}
	return okBool(true)
}

func (d *Dispatcher) handleGetAITelemetry(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	queryJSON, _ := decodeStringArg(args, 1)
	if d.gateway != nil {
		return okJSON(d.gateway.GetAITelemetryJSON(queryJSON))
	}
	return okJSON(`{"ok":true,"range":"day","live":{"activeStreams":0,"liveTokPerSec":0,"status":"ok"},"summary":{"requestCount":0,"totalTokens":0,"serviceStatus":"operational"},"filters":{"models":[],"accounts":[]},"series":[],"heatmap":[],"recent":[],"models":[],"accounts":[]}`)
}

func (d *Dispatcher) handleResetAITelemetry(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.gateway != nil {
		d.gateway.ResetAITelemetry()
		return okBool(true)
	}
	return okBool(false)
}

func (d *Dispatcher) handleFetchAIProfileUsageAsync(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	profileID, _ := decodeStringArg(args, 2)
	profileID = strings.TrimSpace(profileID)
	d.runAsync(func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var spec *byok.ProfileSpec
		if profileID != "" {
			for _, sp := range byok.ExtractSpecs(d.currentAIConfig()) {
				if sp.ID == profileID {
					copySpec := sp
					spec = &copySpec
					break
				}
			}
		}
		res := byok.FetchProfileUsage(bgCtx, spec)
		if res != nil && res.OK && spec != nil {
			switch res.ProviderID {
			case "commandcode":
				if q, ok := res.Quota.(*byok.CommandCodeQuota); ok && q != nil {
					d.setCommandCodeQuota(spec.ID, q)
					if planID := strings.TrimSpace(q.PlanID); planID != "" {
						d.updateCommandCodeConfig(func(c map[string]any) bool {
							profs, ok := c["profiles"].([]any)
							if !ok {
								return false
							}
							target := findProfileMapByID(profs, spec.ID)
							if target == nil {
								return false
							}
							target["commandCodePlanId"] = planID
							return true
						})
					}
				}
			case "xai":
				if q, ok := res.Quota.(*byok.XaiQuota); ok && q != nil {
					d.setXaiQuota(spec.ID, q)
				}
			}
		}
		if res == nil {
			res = &byok.ProfileUsageResult{
				OK:        false,
				Supported: false,
				ProfileID: profileID,
				Error:     "Empty usage response",
			}
		}
		d.publishEvent(CallbackAiProfileUsageResult, requestID, res)
	})
	return okVoid()
}

func (d *Dispatcher) handleCheckEngineReady(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.core == nil {
		return okBool(false)
	}
	return okBool(d.core.IsReady())
}

// ---------------------------------------------------------------------------
// 4. Local AI / Hugging Face / LiteRT-LM Handlers (16 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetLocalLLMState(ctx context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.GetStateJSON(ctx))
}

func (d *Dispatcher) handleInstallLocalLLMRuntime(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	backend, _ := decodeStringArg(args, 1)
	if d.localAI == nil {
		d.publishEvent(CallbackLocalLlmEvent, map[string]any{
			"type":  "runtime_error",
			"ok":    false,
			"error": "Local AI service unavailable",
		})
		return okVoid()
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(backend)), "strata") {
		strataExt, ok := d.localAI.(remoteLocalAIStrataExt)
		if !ok {
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type":  "strata_install_error",
				"ok":    false,
				"error": "Headless Strata engine installation is unavailable",
			})
			return okVoid()
		}
		shape := ""
		strataBackend := ""
		parts := strings.Split(strings.TrimSpace(backend), ":")
		if len(parts) >= 2 {
			shape = strings.TrimSpace(parts[1])
		}
		if len(parts) >= 3 {
			strataBackend = strings.TrimSpace(parts[2])
		}
		strataExt.InstallStrataAsync(context.Background(), shape, strataBackend)
		return okVoid()
	}
	d.localAI.InstallRuntimeAsync(context.Background(), backend)
	return okVoid()
}

func (d *Dispatcher) handleInstallLiteRTRuntime(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.localAI == nil {
		d.publishEvent(CallbackLocalLlmEvent, map[string]any{
			"type":  "runtime_error",
			"ok":    false,
			"error": "LiteRT-LM NPU runtime is Android-only; use llama.cpp or Ollama on Windows Desktop",
		})
		return okVoid()
	}
	d.localAI.InstallRuntimeAsync(context.Background(), "litert")
	return okVoid()
}

func (d *Dispatcher) handleSearchHuggingFaceModels(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	query, _ := decodeStringArg(args, 2)
	d.searchHuggingFaceAsync(requestID, query, "all")
	return okVoid()
}

func (d *Dispatcher) handleSearchHuggingFaceModelsWithFormat(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	query, _ := decodeStringArg(args, 2)
	format, _ := decodeStringArg(args, 3)
	if strings.TrimSpace(format) == "" {
		format = "all"
	}
	d.searchHuggingFaceAsync(requestID, query, format)
	return okVoid()
}

func (d *Dispatcher) searchHuggingFaceAsync(requestID, query, format string) {
	d.runAsync(func() {
		if d.localAI == nil {
			d.publishEvent(CallbackLocalLlmSearchResult, requestID, map[string]any{
				"ok":     false,
				"error":  "Local AI service unavailable",
				"models": []any{},
			})
			return
		}
		bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		raw := d.localAI.SearchHuggingFace(bgCtx, query, format)
		d.publishEvent(CallbackLocalLlmSearchResult, requestID, parseJSONObjectArg(raw))
	})
}

func (d *Dispatcher) handleOpenLocalModelFilePicker(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(false)
	}
	d.runAsync(func() {
		initialDir := ""
		if d.paths != nil {
			initialDir = d.paths.ModelsDir
		}
		picked, err := d.host.PickModelFile("Select Local Model File (.gguf)", initialDir)
		if err != nil {
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type":  "local_model_import_error",
				"ok":    false,
				"error": err.Error(),
			})
			return
		}
		if strings.TrimSpace(picked) == "" {
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type": "local_model_import_cancelled",
			})
			return
		}
		if d.localAI == nil {
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type":  "local_model_import_error",
				"ok":    false,
				"error": "Local AI service unavailable",
			})
			return
		}
		raw := d.localAI.ImportLocalModelPath(picked)
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed == nil {
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type":  "local_model_import_error",
				"ok":    false,
				"error": "Failed to parse import result",
			})
			return
		}
		if okVal, _ := parsed["ok"].(bool); okVal {
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type":           "local_model_imported",
				"ok":             true,
				"linkedZeroCopy": parsed["linkedZeroCopy"],
				"modelId":        parsed["modelId"],
				"model":          parsed["model"],
			})
		} else {
			errMsg, _ := parsed["error"].(string)
			if errMsg == "" {
				errMsg = "Failed to open selected model file."
			}
			d.publishEvent(CallbackLocalLlmEvent, map[string]any{
				"type":  "local_model_import_error",
				"ok":    false,
				"error": errMsg,
			})
		}
	})
	return okBool(true)
}

func (d *Dispatcher) handleScanExternalLocalModels(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	d.runAsync(func() {
		if d.localAI == nil {
			d.publishEvent(CallbackLocalLlmScanResult, requestID, map[string]any{
				"ok":    false,
				"error": "Local AI service unavailable",
				"files": []any{},
			})
			return
		}
		bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		raw := d.localAI.ScanLocalModels(bgCtx)
		d.publishEvent(CallbackLocalLlmScanResult, requestID, parseJSONObjectArg(raw))
	})
	return okVoid()
}

func (d *Dispatcher) handleImportLocalModelPath(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	filePath, _ := decodeStringArg(args, 1)
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.ImportLocalModelPath(filePath))
}

func (d *Dispatcher) handleListHuggingFaceRepoFiles(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	repoID, _ := decodeStringArg(args, 2)
	d.runAsync(func() {
		if d.localAI == nil {
			d.publishEvent(CallbackLocalLlmFilesResult, requestID, map[string]any{
				"ok":    false,
				"error": "Local AI service unavailable",
				"files": []any{},
			})
			return
		}
		bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		raw := d.localAI.ListHuggingFaceRepoFiles(bgCtx, repoID)
		d.publishEvent(CallbackLocalLlmFilesResult, requestID, parseJSONObjectArg(raw))
	})
	return okVoid()
}

func (d *Dispatcher) handleDownloadLocalLLMModel(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	specJSON, _ := decodeStringArg(args, 1)
	trimmed := strings.TrimSpace(specJSON)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		d.publishEvent(CallbackLocalLlmEvent, map[string]any{
			"type":  "download_error",
			"error": "Invalid download spec JSON",
		})
		return okVoid()
	}
	if d.localAI == nil {
		d.publishEvent(CallbackLocalLlmEvent, map[string]any{
			"type":  "download_error",
			"error": "Local AI service unavailable",
		})
		return okVoid()
	}
	d.localAI.DownloadModelAsync(context.Background(), trimmed)
	return okVoid()
}

func (d *Dispatcher) handleCancelLocalLLMDownload(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	modelID, _ := decodeStringArg(args, 1)
	if d.localAI == nil {
		return okBool(false)
	}
	return okBool(d.localAI.CancelDownload(modelID))
}

func (d *Dispatcher) handleDeleteLocalLLMModel(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	modelID, _ := decodeStringArg(args, 1)
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.DeleteModelAsync(modelID))
}

func (d *Dispatcher) handleStartLocalLLMServer(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	modelID, _ := decodeStringArg(args, 1)
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.StartServerAsync(context.Background(), modelID, "", 0))
}

func (d *Dispatcher) handleStartLocalLLMServerWithOptions(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	modelID, _ := decodeStringArg(args, 1)
	runtimeMode, _ := decodeStringArg(args, 2)
	ctxOverride := decodeIntArg(args, 3, 0)
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.StartServerAsync(context.Background(), modelID, runtimeMode, ctxOverride))
}

func (d *Dispatcher) handleStopLocalLLMServer(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.StopServerAsync())
}

func (d *Dispatcher) handleSaveLocalLLMSettings(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	settingsJSON, _ := decodeStringArg(args, 1)
	if d.localAI == nil {
		return okJSON(`{"ok":false,"error":"Local AI service unavailable"}`)
	}
	return okJSON(d.localAI.SaveSettingsJSON(settingsJSON))
}

// ---------------------------------------------------------------------------
// 5. Google Accounts OAuth Handlers (13 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetGoogleAccounts(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	return okJSON(d.googleVault.GetAccountsStatusJSON(d.isBYOKEnabled()))
}

func (d *Dispatcher) handleBeginAddGoogleAccount(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	out, needRestart := d.googleVault.BeginAddAccount(d.isBYOKEnabled())
	if needRestart {
		d.restartCoreAndReloadAsync()
	}
	return okJSON(out)
}

func (d *Dispatcher) handleResumeOrAddGoogleAccount(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"switched":false,"error":"Google account vault unavailable"}`)
	}
	out, needRestart := d.googleVault.ResumeOrAddAccount(d.isBYOKEnabled())
	if needRestart {
		d.restartCoreAndReloadAsync()
	}
	return okJSON(out)
}

func (d *Dispatcher) handleCancelAddGoogleAccount(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	out, needRestart := d.googleVault.CancelAddAccount(d.isBYOKEnabled())
	if needRestart {
		d.restartCoreAndReloadAsync()
	}
	return okJSON(out)
}

func (d *Dispatcher) handleSwitchGoogleAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"switched":false,"error":"Google account vault unavailable"}`)
	}
	out, _, needRestart := d.googleVault.SwitchToAccount(accountID, "Manual switch", false, d.isBYOKEnabled())
	if needRestart {
		d.restartCoreAndReloadAsync()
	}
	return okJSON(out)
}

func (d *Dispatcher) handleRemoveGoogleAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	out, needRestart := d.googleVault.RemoveAccount(accountID, d.isBYOKEnabled())
	if needRestart {
		d.restartCoreAndReloadAsync()
	}
	return okJSON(out)
}

func (d *Dispatcher) handleSetGoogleAccountEnabled(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	enabled := decodeBoolArg(args, 2, true)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	return okJSON(d.googleVault.SetAccountEnabled(accountID, enabled, d.isBYOKEnabled()))
}

func (d *Dispatcher) handleMoveGoogleAccountPriority(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	delta := decodeIntArg(args, 2, 0)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	return okJSON(d.googleVault.MoveAccountPriority(accountID, delta, d.isBYOKEnabled()))
}

func (d *Dispatcher) handleResetGoogleAccountCooldown(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	return okJSON(d.googleVault.ResetAccountCooldown(accountID, d.isBYOKEnabled()))
}

func (d *Dispatcher) handleSaveGoogleAccountSettings(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	autoSwitch := decodeBoolArg(args, 1, false)
	defaultCooldown := decodeIntArg(args, 2, googleDefaultCooldownSec)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"error":"Google account vault unavailable"}`)
	}
	return okJSON(d.googleVault.UpdateSettings(autoSwitch, defaultCooldown, d.isBYOKEnabled()))
}

func (d *Dispatcher) handleReportGoogleQuotaExhausted(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	modelLabel, _ := decodeStringArg(args, 1)
	resetTimestamp, _ := decodeStringArg(args, 2)
	reason, _ := decodeStringArg(args, 3)
	if d.googleVault == nil {
		return okJSON(`{"ok":false,"switched":false}`)
	}
	return okJSON(d.googleVault.ReportQuotaExhausted(modelLabel, resetTimestamp, reason, d.isBYOKEnabled()))
}

func (d *Dispatcher) handleSyncGoogleAccountMetadata(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	email, _ := decodeStringArg(args, 1)
	displayName, _ := decodeStringArg(args, 2)
	planName, _ := decodeStringArg(args, 3)
	quotaSummary, _ := decodeStringArg(args, 4)
	if d.googleVault != nil {
		d.googleVault.UpdateUserMetadata(email, displayName, planName, quotaSummary, "")
	}
	return okVoid()
}

func (d *Dispatcher) handleSyncGoogleAccountQuotaDetails(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	email, _ := decodeStringArg(args, 1)
	displayName, _ := decodeStringArg(args, 2)
	planName, _ := decodeStringArg(args, 3)
	quotaSummary, _ := decodeStringArg(args, 4)
	quotaModelsJSON, _ := decodeStringArg(args, 5)
	if d.googleVault != nil {
		d.googleVault.UpdateUserMetadata(email, displayName, planName, quotaSummary, quotaModelsJSON)
	}
	return okVoid()
}

// ---------------------------------------------------------------------------
// 5b. CommandCode Multi-Account Handlers (4 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleOpenFullScreenAccount(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host != nil {
		_ = d.host.EvalJS("if(window.__agGoogleAccounts&&typeof window.__agGoogleAccounts.openFullScreen==='function'){window.__agGoogleAccounts.openFullScreen();}else if(typeof window.__agSettingsNavigateScreen==='function'){window.__agSettingsNavigateScreen('Account');}")
	}
	return okBool(true)
}

func (d *Dispatcher) handleGetCommandCodeAccounts(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	cfg := d.currentAIConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	activeProvider, _ := cfg["activeProvider"].(string)
	hybridActive := !strings.EqualFold(activeProvider, "commandcode") || strings.TrimSpace(activeID) == ""
	profiles := byok.ExtractSpecs(cfg)
		type ccAccount struct {
			id        string
			name      string
			email     string
			userId    string
			keyName   string
			authAt    string
			planID    string
			active    bool
			enabled   bool
			priority  int
		}
		accounts := make([]ccAccount, 0)
		for _, sp := range profiles {
			if !strings.EqualFold(sp.ProviderID, "commandcode") || strings.TrimSpace(sp.APIKey) == "" {
				continue
			}
			raw := sp.RawJSON
			email := strings.TrimSpace(asStringValue(raw["commandCodeEmail"]))
			if email == "" {
				email = strings.TrimSpace(asStringValue(raw["email"]))
			}
			userID := strings.TrimSpace(asStringValue(raw["commandCodeUserId"]))
			if userID == "" {
				userID = strings.TrimSpace(asStringValue(raw["userId"]))
			}
			keyName := strings.TrimSpace(asStringValue(raw["commandCodeKeyName"]))
			authAt := strings.TrimSpace(asStringValue(raw["commandCodeAuthenticatedAt"]))
			planID := strings.TrimSpace(asStringValue(raw["commandCodePlanId"]))
			name := strings.TrimSpace(sp.Name)
			if name == "" {
				name = "CommandCode Account"
			}
			accounts = append(accounts, ccAccount{
				id:       sp.ID,
				name:     name,
				email:    email,
				userId:   userID,
				keyName:  keyName,
				authAt:   authAt,
				planID:   planID,
				active:   sp.ID == activeID && !hybridActive,
				enabled:  sp.Enabled,
				priority: sp.Priority,
			})
		}
		sort.SliceStable(accounts, func(i, j int) bool { return accounts[i].priority < accounts[j].priority })
		arr := make([]map[string]any, 0, len(accounts))
		activeAccountID := ""
		activeAccountName := ""
		for _, a := range accounts {
			if a.active {
				activeAccountID = a.id
				activeAccountName = a.name
			}
			item := map[string]any{
				"id":              a.id,
				"name":            a.name,
				"email":           a.email,
				"userId":          a.userId,
				"keyName":         a.keyName,
				"authenticatedAt": a.authAt,
				"planId":          a.planID,
				"active":          a.active,
				"enabled":         a.enabled,
				"priority":        a.priority,
			}
			if q := d.getCommandCodeQuota(a.id); q != nil {
				item["quota"] = q
			}
			arr = append(arr, item)
		}
	hasLocalAuth := false
	if d.paths != nil {
		authPath := byok.ResolveCommandCodeAuthFilePath(d.paths.HomeDir)
		if authPath != "" {
			if info, err := os.Stat(authPath); err == nil && info != nil && !info.IsDir() && info.Size() > 0 {
				hasLocalAuth = true
			}
		}
	}
	payload := map[string]any{
		"ok":                true,
		"activeAccountId":   activeAccountID,
		"activeAccountName": activeAccountName,
		"connected":         activeAccountID != "",
		"signedIn":          activeAccountID != "",
		"hasLocalAuthFile":  hasLocalAuth,
		"loginInProgress":   d.commandCodeLoginInProgress.Load(),
		"accounts":          arr,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return okJSON(`{"ok":false,"error":"failed to serialize commandcode accounts"}`)
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleBeginCommandCodeLogin(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(false)
	}
	if d.commandCodeLoginInProgress.CompareAndSwap(false, true) {
		d.runAsync(func() {
			defer d.commandCodeLoginInProgress.Store(false)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			creds, err := byok.RunCommandCodeBrowserLogin(ctx, byok.CommandCodeLoginOptions{
				StudioBaseURL: byok.CommandCodeStudioURL,
				APIBaseURL:    byok.CommandCodeAPIBaseURL,
				OnLoginURL: func(loginURL string) {
					if d.host != nil && strings.TrimSpace(loginURL) != "" {
						_ = d.host.OpenExternalURL(loginURL)
					}
				},
			})
			if err != nil || creds == nil {
				msg := "CommandCode sign-in failed"
				if err != nil {
					msg = err.Error()
				}
				d.publishEvent(CallbackCommandCodeLoginResult, map[string]any{
					"ok":    false,
					"error": msg,
				})
				return
			}
			ok := d.saveCommandCodeAccount(*creds)
			d.publishEvent(CallbackCommandCodeLoginResult, map[string]any{
				"ok":     ok,
				"name":   creds.UserName,
				"userId": creds.UserID,
			})
		})
	}
	return okBool(true)
}

func (d *Dispatcher) handleSwitchCommandCodeAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	ok := d.updateCommandCodeConfig(func(cfg map[string]any) bool {
		id := strings.TrimSpace(accountID)
		if id == "" {
			return false
		}
		profiles, _ := cfg["profiles"].([]any)
		found := false
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if asStringValue(p["id"]) == id &&
				strings.EqualFold(asStringValue(p["providerId"]), "commandcode") &&
				strings.TrimSpace(asStringValue(p["apiKey"])) != "" {
				p["enabled"] = true
				cfg["activeProfileId"] = id
				cfg["activeProvider"] = "commandcode"
				cfg["enabled"] = true
				found = true
				break
			}
		}
		return found
	})
	return okBool(ok)
}

func (d *Dispatcher) handleRemoveCommandCodeAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	ok := d.updateCommandCodeConfig(func(cfg map[string]any) bool {
		id := strings.TrimSpace(accountID)
		if id == "" {
			return false
		}
		profiles, _ := cfg["profiles"].([]any)
		kept := make([]any, 0, len(profiles))
		removed := false
		removedActive := false
		activeID := asStringValue(cfg["activeProfileId"])
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			isCC := strings.EqualFold(asStringValue(p["providerId"]), "commandcode")
			if isCC && asStringValue(p["id"]) == id {
				removed = true
				if asStringValue(p["id"]) == activeID {
					removedActive = true
				}
				continue
			}
			kept = append(kept, p)
		}
		if !removed {
			return false
		}
		for i, raw := range kept {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = kept
		if removedActive {
			replacement := ""
			if len(kept) > 0 {
				if first, ok := kept[0].(map[string]any); ok {
					replacement = asStringValue(first["id"])
				}
			}
			cfg["activeProfileId"] = replacement
		}
		return true
	})
	if ok {
		d.setCommandCodeQuota(accountID, nil)
	}
	return okBool(ok)
}

func (d *Dispatcher) getCommandCodeQuota(accountID string) *byok.CommandCodeQuota {
	d.quotaMu.RLock()
	defer d.quotaMu.RUnlock()
	if d.commandCodeQuota == nil {
		return nil
	}
	return d.commandCodeQuota[accountID]
}

func (d *Dispatcher) setCommandCodeQuota(accountID string, q *byok.CommandCodeQuota) {
	d.quotaMu.Lock()
	defer d.quotaMu.Unlock()
	if d.commandCodeQuota == nil {
		d.commandCodeQuota = make(map[string]*byok.CommandCodeQuota)
	}
	if q == nil {
		delete(d.commandCodeQuota, accountID)
		return
	}
	d.commandCodeQuota[accountID] = q
}

func (d *Dispatcher) handleSyncCommandCodeQuota(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		cfg := d.currentAIConfig()
		var spec *byok.ProfileSpec
		for _, sp := range byok.ExtractSpecs(cfg) {
			if sp.ID == accountID && strings.EqualFold(sp.ProviderID, "commandcode") && strings.TrimSpace(sp.APIKey) != "" {
				copySpec := sp
				spec = &copySpec
				break
			}
		}
		if spec == nil {
			d.publishEvent(CallbackCommandCodeQuotaResult, map[string]any{
				"ok":        false,
				"accountId": accountID,
				"error":     "CommandCode account not found.",
			})
			return
		}
		orgID := ""
		if spec.RawJSON != nil {
			orgID = strings.TrimSpace(asStringValue(spec.RawJSON["commandCodeOrgId"]))
		}
		base := spec.BaseURL
		if base == "" {
			base = byok.CommandCodeAPIBaseURL
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		q := byok.FetchCommandCodeQuota(ctx, base, spec.APIKey, orgID)
		if q != nil && q.OK {
			d.setCommandCodeQuota(accountID, q)
			if strings.TrimSpace(q.PlanID) != "" {
				d.updateCommandCodeConfig(func(c map[string]any) bool {
					if profs, ok := c["profiles"].([]any); ok {
						if target := findProfileMapByID(profs, accountID); target != nil {
							target["commandCodePlanId"] = strings.TrimSpace(q.PlanID)
							return true
						}
					}
					return false
				})
			}
		}
		payload := map[string]any{
			"ok":        q != nil && q.OK,
			"accountId": accountID,
		}
		if q != nil {
			payload["quota"] = q
			if q.Error != "" {
				payload["error"] = q.Error
			}
		}
		d.publishEvent(CallbackCommandCodeQuotaResult, payload)
	})
	return okBool(true)
}

func cleanCommandCodeStr(raw string) string {
	v := strings.TrimSpace(raw)
	if strings.EqualFold(v, "null") {
		return ""
	}
	return v
}

func (d *Dispatcher) saveCommandCodeAccount(creds byok.CommandCodeCredentials) bool {
	return d.updateCommandCodeConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		apiKey := cleanCommandCodeStr(creds.APIKey)
		uid := cleanCommandCodeStr(creds.UserID)
		userName := cleanCommandCodeStr(creds.UserName)
		keyName := cleanCommandCodeStr(creds.KeyName)
		email := userName
		identity := email
		if identity == "" || !strings.Contains(identity, "@") {
			if uid != "" {
				identity = uid
			} else if identity == "" {
				identity = "cc-" + shortCommandCodeHash(creds.APIKey)
			}
		}
		displayName := "CommandCode Account"
		if userName != "" {
			displayName = "CommandCode (" + userName + ")"
		} else if strings.Contains(identity, "@") {
			displayName = "CommandCode (" + identity + ")"
		}
		var target map[string]any
		// Pass 1: exact API key match updates in place and backfills legacy metadata.
		if apiKey != "" {
			for _, raw := range profiles {
				p, ok := raw.(map[string]any)
				if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "commandcode") {
					continue
				}
				if cleanCommandCodeStr(asStringValue(p["apiKey"])) == apiKey {
					target = p
					break
				}
			}
		}
		// Pass 2: identity match on saved metadata; never overwrite unmatched legacy profiles.
		if target == nil {
			for _, raw := range profiles {
				p, ok := raw.(map[string]any)
				if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "commandcode") {
					continue
				}
				pUser := cleanCommandCodeStr(asStringValue(p["commandCodeUserId"]))
				pEmail := cleanCommandCodeStr(asStringValue(p["commandCodeEmail"]))
				if pUser == "" && pEmail == "" {
					continue
				}
				if uid != "" && pUser != "" {
					if pUser == uid {
						target = p
						break
					}
				} else if email != "" && pEmail != "" && strings.EqualFold(pEmail, email) {
					target = p
					break
				}
			}
		}
		var defaultModels []any
		if providers, ok := cfg["providers"].(map[string]any); ok {
			if ccProv, ok := providers["commandcode"].(map[string]any); ok {
				if dm, ok := ccProv["models"].([]any); ok {
					defaultModels = dm
				}
			}
		}
		if defaultModels == nil {
			defaultModels = []any{}
		}
		cloneModels := func() []any {
			return append([]any(nil), defaultModels...)
		}
		if target == nil {
			base := "prof_commandcode_" + shortCommandCodeHash(identity)
			unique := base
			for suffix := 1; findProfileMapByID(profiles, unique) != nil; suffix++ {
				unique = base + "_" + strconv.Itoa(suffix)
			}
			target = map[string]any{
				"id":            unique,
				"name":          displayName,
				"providerId":    "commandcode",
				"apiKey":        apiKey,
				"baseUrl":       byok.CommandCodeAPIBaseURL,
				"wireProtocol":  "commandcode",
				"enabled":       true,
				"priority":      len(profiles),
				"customHeaders": map[string]any{},
				"models":        cloneModels(),
			}
			profiles = append(profiles, target)
		}
		target["name"] = displayName
		target["providerId"] = "commandcode"
		target["apiKey"] = apiKey
		target["baseUrl"] = byok.CommandCodeAPIBaseURL
		target["wireProtocol"] = "commandcode"
		target["enabled"] = true
		if ms, ok := target["models"].([]any); !ok || len(ms) == 0 {
			target["models"] = cloneModels()
		}
		target["commandCodeEmail"] = identity
		if uid != "" {
			target["commandCodeUserId"] = uid
		}
		if userName != "" {
			target["commandCodeUserName"] = userName
		}
		if keyName != "" {
			target["commandCodeKeyName"] = keyName
		}
		authAt := strings.TrimSpace(creds.AuthenticatedAt)
		if authAt == "" {
			authAt = time.Now().UTC().Format(time.RFC3339)
		}
		target["commandCodeAuthenticatedAt"] = authAt
		if cleanCommandCodeStr(creds.PlanID) != "" {
			target["commandCodePlanId"] = cleanCommandCodeStr(creds.PlanID)
		}
		for i, raw := range profiles {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = profiles
		cfg["activeProfileId"] = asStringValue(target["id"])
		cfg["activeProvider"] = "commandcode"
		cfg["enabled"] = true
		return true
	})
}

func (d *Dispatcher) updateCommandCodeConfig(mutator func(cfg map[string]any) bool) bool {
	cfg := d.currentAIConfig()
	next := make(map[string]any, len(cfg))
	for k, v := range cfg {
		next[k] = v
	}
	if !mutator(next) {
		return false
	}
	normalized := byok.MigrateAndNormalizeConfig(next)
	raw, err := json.Marshal(normalized)
	if err != nil {
		return false
	}
	if d.gateway != nil {
		ok, err := d.gateway.SaveAIConfigJSON(string(raw))
		if err != nil || !ok {
			return false
		}
	} else if d.paths != nil && d.paths.BYOKConfigFile != "" {
		d.byokMu.Lock()
		var existingSlots map[string]int
		if st, loadErr := byok.LoadStoredState(d.paths.BYOKConfigFile); loadErr == nil && st != nil {
			existingSlots = st.SlotMap
		}
		_, saveErr := byok.SaveStoredState(d.paths.BYOKConfigFile, normalized, existingSlots)
		d.byokMu.Unlock()
		if saveErr != nil {
			return false
		}
	}
	d.syncCommandCodeRuntimeAsync(normalized)
	return true
}

func (d *Dispatcher) syncCommandCodeRuntimeAsync(cfg map[string]any) {
	if d.googleVault != nil && d.googleVault.HasDiskToken() {
		d.runAsync(func() { _ = d.invalidateCoreCloudCodeCache(shouldUseLocalCloudCodeProxy(cfg)) })
		return
	}
	if d.core != nil && d.core.IsReady() {
		status := d.core.Status()
		if isPureBYOKConfigCompatibleWithGateway(status.GatewayMode, status.GatewayWireProtocol, cfg) {
			d.runAsync(func() { _ = d.invalidateCoreGatewayCache() })
			return
		}
	}
	d.restartCoreAndReloadAsync()
}

func shortCommandCodeHash(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return hex.EncodeToString(sum[:4])
}

// ---------------------------------------------------------------------------
// 5c. OpenCode Multi-Account Handlers (5 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetOpenCodeAccounts(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	cfg := d.currentAIConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	activeProvider, _ := cfg["activeProvider"].(string)
	hybridActive := !strings.EqualFold(activeProvider, "opencode") || strings.TrimSpace(activeID) == ""
	profiles := byok.ExtractSpecs(cfg)
	type ocAccount struct {
		id       string
		name     string
		email    string
		userId   string
		keyName  string
		authAt   string
		active   bool
		enabled  bool
		priority int
	}
	accounts := make([]ocAccount, 0)
	for _, sp := range profiles {
		if !strings.EqualFold(sp.ProviderID, "opencode") || strings.TrimSpace(sp.APIKey) == "" {
			continue
		}
		raw := sp.RawJSON
		email := strings.TrimSpace(asStringValue(raw["openCodeEmail"]))
		if email == "" {
			email = strings.TrimSpace(asStringValue(raw["email"]))
		}
		userID := strings.TrimSpace(asStringValue(raw["openCodeUserId"]))
		if userID == "" {
			userID = strings.TrimSpace(asStringValue(raw["userId"]))
		}
		keyName := strings.TrimSpace(asStringValue(raw["openCodeKeyName"]))
		authAt := strings.TrimSpace(asStringValue(raw["openCodeAuthenticatedAt"]))
		name := strings.TrimSpace(sp.Name)
		if name == "" {
			name = "OpenCode Account"
		}
		accounts = append(accounts, ocAccount{
			id:       sp.ID,
			name:     name,
			email:    email,
			userId:   userID,
			keyName:  keyName,
			authAt:   authAt,
			active:   sp.ID == activeID && !hybridActive,
			enabled:  sp.Enabled,
			priority: sp.Priority,
		})
	}
	sort.SliceStable(accounts, func(i, j int) bool { return accounts[i].priority < accounts[j].priority })
	arr := make([]map[string]any, 0, len(accounts))
	activeAccountID := ""
	activeAccountName := ""
	for _, a := range accounts {
		if a.active {
			activeAccountID = a.id
			activeAccountName = a.name
		}
		arr = append(arr, map[string]any{
			"id":              a.id,
			"name":            a.name,
			"email":           a.email,
			"userId":          a.userId,
			"keyName":         a.keyName,
			"authenticatedAt": a.authAt,
			"active":          a.active,
			"enabled":         a.enabled,
			"priority":        a.priority,
		})
	}
	hasLocalAuth := false
	if d.paths != nil {
		authPath := byok.ResolveOpenCodeAuthFilePath(d.paths.HomeDir)
		if authPath != "" {
			if info, err := os.Stat(authPath); err == nil && info != nil && !info.IsDir() && info.Size() > 0 {
				hasLocalAuth = true
			}
		}
	}
	payload := map[string]any{
		"ok":                true,
		"activeAccountId":   activeAccountID,
		"activeAccountName": activeAccountName,
		"connected":         activeAccountID != "",
		"signedIn":          activeAccountID != "",
		"hasLocalAuthFile":  hasLocalAuth,
		"loginInProgress":   d.openCodeLoginInProgress.Load(),
		"accounts":          arr,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return okJSON(`{"ok":false,"error":"failed to serialize opencode accounts"}`)
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleBeginOpenCodeLogin(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(false)
	}
	opened := d.host.OpenExternalURL(byok.OpenCodeConsoleURL) == nil
	if opened {
		d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
			"ok":         true,
			"consoleUrl": byok.OpenCodeConsoleURL,
		})
	} else {
		d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
			"ok":    false,
			"error": "Could not open OpenCode Console in browser",
		})
	}
	return okBool(opened)
}

func (d *Dispatcher) handleAddOpenCodeApiKey(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	apiKey, _ := decodeStringArg(args, 1)
	label, _ := decodeStringArg(args, 2)
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		creds, err := byok.ValidateOpenCodeAPIKey(ctx, byok.OpenCodeModelsURL, key)
		if err != nil || creds == nil {
			msg := "OpenCode API key validation failed"
			if err != nil {
				msg = err.Error()
			}
			d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
				"ok":    false,
				"error": msg,
			})
			return
		}
		if trimmedLabel := strings.TrimSpace(label); trimmedLabel != "" {
			creds.KeyName = trimmedLabel
		}
		ok := d.saveOpenCodeAccount(*creds, label)
		d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
			"ok":    ok,
			"name":  creds.Email,
			"email": creds.Email,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleImportOpenCodeAuthFile(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.paths == nil || strings.TrimSpace(d.paths.HomeDir) == "" {
		return okBool(false)
	}
	authPath := byok.ResolveOpenCodeAuthFilePath(d.paths.HomeDir)
	if authPath == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		creds, err := byok.ReadOpenCodeAuthFile(authPath)
		if err != nil || creds == nil {
			msg := "No ~/.local/share/opencode/auth.json found. Add an API key or open Console."
			if err != nil {
				msg = err.Error()
			}
			d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
				"ok":    false,
				"error": msg,
			})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if validated, valErr := byok.ValidateOpenCodeAPIKey(ctx, byok.OpenCodeModelsURL, creds.APIKey); valErr == nil && validated != nil {
			if creds.Email == "" {
				creds.Email = validated.Email
			}
			if creds.AuthenticatedAt == "" {
				creds.AuthenticatedAt = validated.AuthenticatedAt
			}
		} else if valErr != nil {
			d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
				"ok":    false,
				"error": valErr.Error(),
			})
			return
		}
		ok := d.saveOpenCodeAccount(*creds, "")
		d.publishEvent(CallbackOpenCodeLoginResult, map[string]any{
			"ok":    ok,
			"name":  creds.Email,
			"email": creds.Email,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleSwitchOpenCodeAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	ok := d.updateOpenCodeConfig(func(cfg map[string]any) bool {
		id := strings.TrimSpace(accountID)
		if id == "" {
			return false
		}
		profiles, _ := cfg["profiles"].([]any)
		found := false
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if asStringValue(p["id"]) == id &&
				strings.EqualFold(asStringValue(p["providerId"]), "opencode") &&
				strings.TrimSpace(asStringValue(p["apiKey"])) != "" {
				p["enabled"] = true
				cfg["activeProfileId"] = id
				cfg["activeProvider"] = "opencode"
				cfg["enabled"] = true
				found = true
				break
			}
		}
		return found
	})
	return okBool(ok)
}

func (d *Dispatcher) handleRemoveOpenCodeAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	ok := d.updateOpenCodeConfig(func(cfg map[string]any) bool {
		id := strings.TrimSpace(accountID)
		if id == "" {
			return false
		}
		profiles, _ := cfg["profiles"].([]any)
		kept := make([]any, 0, len(profiles))
		removed := false
		removedActive := false
		activeID := asStringValue(cfg["activeProfileId"])
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			isOC := strings.EqualFold(asStringValue(p["providerId"]), "opencode")
			if isOC && asStringValue(p["id"]) == id {
				removed = true
				if asStringValue(p["id"]) == activeID {
					removedActive = true
				}
				continue
			}
			kept = append(kept, p)
		}
		if !removed {
			return false
		}
		for i, raw := range kept {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = kept
		if removedActive {
			replacement := ""
			if len(kept) > 0 {
				if first, ok := kept[0].(map[string]any); ok {
					replacement = asStringValue(first["id"])
				}
			}
			cfg["activeProfileId"] = replacement
		}
		return true
	})
	return okBool(ok)
}

func (d *Dispatcher) saveOpenCodeAccount(creds byok.OpenCodeCredentials, label string) bool {
	return d.updateOpenCodeConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		email := strings.TrimSpace(creds.Email)
		identity := email
		if identity == "" {
			if uid := strings.TrimSpace(creds.UserID); uid != "" {
				identity = uid
			} else {
				identity = "oc-" + shortCommandCodeHash(creds.APIKey)
			}
		}
		displayName := strings.TrimSpace(label)
		if displayName == "" {
			displayName = "OpenCode Account"
			if strings.Contains(identity, "@") {
				displayName = "OpenCode (" + identity + ")"
			}
		}
		var target map[string]any
		firstLegacyIdx := -1
		for i, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "opencode") {
				continue
			}
			pUser := strings.TrimSpace(asStringValue(p["openCodeUserId"]))
			pEmail := strings.TrimSpace(asStringValue(p["openCodeEmail"]))
			if pUser != "" || pEmail != "" {
				if (creds.UserID != "" && pUser == strings.TrimSpace(creds.UserID)) ||
					(email != "" && strings.EqualFold(pEmail, email)) {
					target = p
					break
				}
			} else if firstLegacyIdx < 0 {
				firstLegacyIdx = i
				if strings.TrimSpace(asStringValue(p["apiKey"])) == strings.TrimSpace(creds.APIKey) {
					target = p
					break
				}
			}
		}
		if target == nil && firstLegacyIdx >= 0 {
			target, _ = profiles[firstLegacyIdx].(map[string]any)
		}
		var defaultModels []any
		if providers, ok := cfg["providers"].(map[string]any); ok {
			if ocProv, ok := providers["opencode"].(map[string]any); ok {
				if dm, ok := ocProv["models"].([]any); ok {
					defaultModels = dm
				}
			}
		}
		if defaultModels == nil {
			defaultModels = []any{}
		}
		if target == nil {
			base := "prof_opencode_" + shortCommandCodeHash(identity)
			unique := base
			for suffix := 1; findProfileMapByID(profiles, unique) != nil; suffix++ {
				unique = base + "_" + strconv.Itoa(suffix)
			}
			target = map[string]any{
				"id":            unique,
				"name":          displayName,
				"providerId":    "opencode",
				"apiKey":        strings.TrimSpace(creds.APIKey),
				"baseUrl":       byok.OpenCodeAPIBaseURL,
				"wireProtocol":  "openai",
				"enabled":       true,
				"priority":      len(profiles),
				"customHeaders": map[string]any{},
				"models":        defaultModels,
			}
			profiles = append(profiles, target)
		}
		target["name"] = displayName
		target["providerId"] = "opencode"
		target["apiKey"] = strings.TrimSpace(creds.APIKey)
		target["baseUrl"] = byok.OpenCodeAPIBaseURL
		target["wireProtocol"] = "openai"
		target["enabled"] = true
		if ms, ok := target["models"].([]any); !ok || len(ms) == 0 {
			target["models"] = defaultModels
		}
		target["openCodeEmail"] = identity
		if strings.TrimSpace(creds.UserID) != "" {
			target["openCodeUserId"] = strings.TrimSpace(creds.UserID)
		}
		if strings.TrimSpace(creds.UserName) != "" {
			target["openCodeUserName"] = strings.TrimSpace(creds.UserName)
		}
		if strings.TrimSpace(creds.KeyName) != "" {
			target["openCodeKeyName"] = strings.TrimSpace(creds.KeyName)
		}
		authAt := strings.TrimSpace(creds.AuthenticatedAt)
		if authAt == "" {
			authAt = time.Now().UTC().Format(time.RFC3339)
		}
		target["openCodeAuthenticatedAt"] = authAt
		for i, raw := range profiles {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = profiles
		cfg["activeProfileId"] = asStringValue(target["id"])
		cfg["activeProvider"] = "opencode"
		cfg["enabled"] = true
		return true
	})
}

func (d *Dispatcher) updateOpenCodeConfig(mutator func(cfg map[string]any) bool) bool {
	cfg := d.currentAIConfig()
	next := make(map[string]any, len(cfg))
	for k, v := range cfg {
		next[k] = v
	}
	if !mutator(next) {
		return false
	}
	normalized := byok.MigrateAndNormalizeConfig(next)
	raw, err := json.Marshal(normalized)
	if err != nil {
		return false
	}
	if d.gateway != nil {
		ok, err := d.gateway.SaveAIConfigJSON(string(raw))
		if err != nil || !ok {
			return false
		}
	} else if d.paths != nil && d.paths.BYOKConfigFile != "" {
		d.byokMu.Lock()
		var existingSlots map[string]int
		if st, loadErr := byok.LoadStoredState(d.paths.BYOKConfigFile); loadErr == nil && st != nil {
			existingSlots = st.SlotMap
		}
		_, saveErr := byok.SaveStoredState(d.paths.BYOKConfigFile, normalized, existingSlots)
		d.byokMu.Unlock()
		if saveErr != nil {
			return false
		}
	}
	d.syncCommandCodeRuntimeAsync(normalized)
	return true
}

// ---------------------------------------------------------------------------
// 5d. xAI / Grok Build Multi-Account Handlers (6 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetXaiAccounts(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	cfg := d.currentAIConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	activeProvider, _ := cfg["activeProvider"].(string)
	hybridActive := !strings.EqualFold(activeProvider, "xai") || strings.TrimSpace(activeID) == ""
	profiles := byok.ExtractSpecs(cfg)
	type xaiAccount struct {
		id              string
		name            string
		authMode        string
		email           string
		userID          string
		keyName         string
		authAt          string
		tokenExpiresAt  string
		hasRefreshToken bool
		hasClientSecret bool
		clientID        string
		scopes          string
		issuer          string
		teamID          string
		hasMgmtKey      bool
		active          bool
		enabled         bool
		priority        int
	}
	accounts := make([]xaiAccount, 0)
	for _, sp := range profiles {
		if !strings.EqualFold(sp.ProviderID, "xai") || strings.TrimSpace(sp.APIKey) == "" {
			continue
		}
		raw := sp.RawJSON
		authMode := strings.ToLower(strings.TrimSpace(asStringValue(raw["xaiAuthMode"])))
		if authMode == "" {
			authMode = "api_key"
		}
		email := strings.TrimSpace(asStringValue(raw["xaiEmail"]))
		if email == "" {
			email = strings.TrimSpace(asStringValue(raw["email"]))
		}
		userID := strings.TrimSpace(asStringValue(raw["xaiUserId"]))
		if userID == "" {
			userID = strings.TrimSpace(asStringValue(raw["userId"]))
		}
		name := strings.TrimSpace(sp.Name)
		if name == "" {
			name = "xAI Account"
		}
		accounts = append(accounts, xaiAccount{
			id:              sp.ID,
			name:            name,
			authMode:        authMode,
			email:           email,
			userID:          userID,
			keyName:         strings.TrimSpace(asStringValue(raw["xaiKeyName"])),
			authAt:          strings.TrimSpace(asStringValue(raw["xaiAuthenticatedAt"])),
			tokenExpiresAt:  strings.TrimSpace(asStringValue(raw["xaiTokenExpiresAt"])),
			hasRefreshToken: strings.TrimSpace(asStringValue(raw["xaiRefreshToken"])) != "",
			hasClientSecret: strings.TrimSpace(asStringValue(raw["xaiOAuthClientSecret"])) != "",
			clientID:        strings.TrimSpace(asStringValue(raw["xaiOAuthClientId"])),
			scopes:          strings.TrimSpace(asStringValue(raw["xaiOAuthScopes"])),
			issuer:          strings.TrimSpace(asStringValue(raw["xaiOAuthIssuer"])),
			teamID:          strings.TrimSpace(asStringValue(raw["xaiTeamId"])),
			hasMgmtKey:      strings.TrimSpace(asStringValue(raw["xaiManagementKey"])) != "",
			active:          sp.ID == activeID && !hybridActive,
			enabled:         sp.Enabled,
			priority:        sp.Priority,
		})
	}
	sort.SliceStable(accounts, func(i, j int) bool { return accounts[i].priority < accounts[j].priority })
	arr := make([]map[string]any, 0, len(accounts))
	activeAccountID := ""
	activeAccountName := ""
	for _, a := range accounts {
		if a.active {
			activeAccountID = a.id
			activeAccountName = a.name
		}
		item := map[string]any{
			"id":               a.id,
			"name":             a.name,
			"authMode":         a.authMode,
			"email":            a.email,
			"userId":           a.userID,
			"keyName":          a.keyName,
			"authenticatedAt":  a.authAt,
			"tokenExpiresAt":   a.tokenExpiresAt,
			"hasRefreshToken":  a.hasRefreshToken,
			"hasClientSecret":  a.hasClientSecret,
			"clientId":         a.clientID,
			"scopes":           a.scopes,
			"issuer":           a.issuer,
			"hasManagementKey": a.hasMgmtKey,
			"active":           a.active,
			"enabled":          a.enabled,
			"priority":         a.priority,
		}
		if a.teamID != "" {
			item["teamId"] = a.teamID
		}
		if q := d.getXaiQuota(a.id); q != nil {
			item["quota"] = q
		}
		arr = append(arr, item)
	}
	payload := map[string]any{
		"ok":                true,
		"connected":         activeAccountID != "",
		"signedIn":          activeAccountID != "",
		"loginInProgress":   d.xaiLoginInProgress.Load(),
		"activeAccountId":   activeAccountID,
		"activeAccountName": activeAccountName,
		"accounts":          arr,
	}
	b, _ := json.Marshal(payload)
	return okJSON(string(b))
}

func argStringOrNumber(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return strings.TrimSpace(n.String())
	}
	return strings.TrimSpace(trimmed)
}

func (d *Dispatcher) handleBeginXaiOAuthLogin(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	if len(args) < 5 {
		return okBool(false)
	}
	clientID, _ := decodeStringArg(args, 1)
	clientSecret, _ := decodeStringArg(args, 2)
	scopes, _ := decodeStringArg(args, 3)
	callbackPortRaw := argStringOrNumber(args[4])
	if !d.xaiLoginInProgress.CompareAndSwap(false, true) {
		return okBool(false)
	}
	d.runAsync(func() {
		defer d.xaiLoginInProgress.Store(false)
		port := 0
		if p, err := byok.ValidateXaiCallbackPort(callbackPortRaw); err == nil {
			port = p
		} else {
			d.publishEvent(CallbackXaiLoginResult, map[string]any{"ok": false, "error": byok.RedactSecrets(err.Error(), clientSecret)})
			return
		}
		creds, err := byok.RunXaiOAuthBrowserLogin(d.bgContext(), byok.XaiOAuthLoginOptions{
			Issuer:       byok.XaiOAuthIssuer,
			ClientID:     clientID,
			ClientSecret: clientSecret,
			Scopes:       scopes,
			ModelsURL:    byok.XaiModelsURL,
			Port:         port,
			OnLoginURL: func(loginURL string) {
				d.publishEvent(CallbackXaiLoginResult, map[string]any{"ok": false, "loginUrl": loginURL})
			},
		})
		if err != nil {
			msg := byok.RedactSecrets(err.Error(), clientSecret, clientID)
			d.publishEvent(CallbackXaiLoginResult, map[string]any{"ok": false, "error": msg})
			return
		}
		ok := d.saveXaiAccount(*creds)
		email := strings.TrimSpace(creds.Email)
		if email == "" {
			email = strings.TrimSpace(creds.UserName)
		}
		saveErr := ""
		if !ok {
			saveErr = "Failed to save xAI account to local configuration."
		}
		d.publishEvent(CallbackXaiLoginResult, map[string]any{
			"ok":       ok,
			"authMode": creds.AuthMode,
			"email":    email,
			"userName": strings.TrimSpace(creds.UserName),
			"error":    saveErr,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleOpenXaiConsole(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(false)
	}
	opened := d.host.OpenExternalURL(byok.XaiConsoleURL) == nil
	if opened {
		d.publishEvent(CallbackXaiLoginResult, map[string]any{
			"ok":         true,
			"consoleUrl": byok.XaiConsoleURL,
		})
	} else {
		d.publishEvent(CallbackXaiLoginResult, map[string]any{
			"ok":    false,
			"error": "Could not open xAI Console in browser",
		})
	}
	return okBool(opened)
}

func (d *Dispatcher) handleAddXaiApiKey(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	apiKey, _ := decodeStringArg(args, 1)
	label, _ := decodeStringArg(args, 2)
	apiKey = strings.TrimSpace(apiKey)
	label = strings.TrimSpace(label)
	if apiKey == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		creds, err := byok.ValidateXaiAPIKey(d.bgContext(), byok.XaiModelsURL, apiKey)
		if err != nil {
			msg := byok.RedactSecrets(err.Error(), apiKey)
			d.publishEvent(CallbackXaiLoginResult, map[string]any{"ok": false, "error": msg})
			return
		}
		creds.KeyName = label
		ok := d.saveXaiAccount(*creds)
		saveErr := ""
		if !ok {
			saveErr = "Failed to save xAI account to local configuration."
		}
		d.publishEvent(CallbackXaiLoginResult, map[string]any{
			"ok":       ok,
			"authMode": "api_key",
			"name":     label,
			"email":    "",
			"error":    saveErr,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleSwitchXaiAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	id = strings.TrimSpace(id)
	if id == "" {
		return okBool(false)
	}
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if asStringValue(p["id"]) == id &&
				strings.EqualFold(asStringValue(p["providerId"]), "xai") &&
				strings.TrimSpace(asStringValue(p["apiKey"])) != "" {
				p["enabled"] = true
				cfg["activeProfileId"] = id
				cfg["activeProvider"] = "xai"
				cfg["enabled"] = true
				return true
			}
		}
		return false
	})
	return okBool(ok)
}

func (d *Dispatcher) handleRemoveXaiAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	id = strings.TrimSpace(id)
	if id == "" {
		return okBool(false)
	}
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		kept := make([]any, 0, len(profiles))
		removedActive := false
		activeID := asStringValue(cfg["activeProfileId"])
		removedAny := false
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				kept = append(kept, raw)
				continue
			}
			if strings.EqualFold(asStringValue(p["providerId"]), "xai") && asStringValue(p["id"]) == id {
				if asStringValue(p["id"]) == activeID {
					removedActive = true
				}
				removedAny = true
				continue
			}
			kept = append(kept, p)
		}
		if !removedAny {
			return false
		}
		for i, raw := range kept {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = kept
		if removedActive {
			if len(kept) > 0 {
				if first, ok := kept[0].(map[string]any); ok {
					cfg["activeProfileId"] = asStringValue(first["id"])
				} else {
					cfg["activeProfileId"] = ""
				}
			} else {
				cfg["activeProfileId"] = ""
			}
		}
		return true
	})
	if ok {
		d.setXaiQuota(id, nil)
	}
	return okBool(ok)
}

func (d *Dispatcher) saveXaiAccount(creds byok.XaiCredentials) bool {
	return d.updateXaiConfig(func(cfg map[string]any) bool {
		apiKey := strings.TrimSpace(creds.APIKey)
		if apiKey == "" {
			return false
		}
		uid := strings.TrimSpace(creds.UserID)
		userName := strings.TrimSpace(creds.UserName)
		email := strings.TrimSpace(creds.Email)
		identity := email
		if identity == "" && strings.Contains(userName, "@") {
			identity = userName
		}
		if identity == "" {
			if uid != "" {
				identity = uid
			} else {
				identity = "xai-" + shortCommandCodeHash(apiKey)
			}
		}
		authMode := strings.ToLower(strings.TrimSpace(creds.AuthMode))
		if authMode == "" {
			authMode = "api_key"
		}
		displayName := "xAI Account"
		if email != "" {
			displayName = "xAI (" + email + ")"
		} else if userName != "" && !strings.HasPrefix(userName, "xai-") {
			displayName = "xAI (" + userName + ")"
		} else if !strings.HasPrefix(identity, "xai-") {
			displayName = "xAI (" + identity + ")"
		}

		profiles, _ := cfg["profiles"].([]any)
		var target map[string]any
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "xai") {
				continue
			}
			if strings.TrimSpace(asStringValue(p["apiKey"])) == apiKey {
				target = p
				break
			}
		}
		if target == nil {
			for _, raw := range profiles {
				p, ok := raw.(map[string]any)
				if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "xai") {
					continue
				}
				pUser := strings.TrimSpace(asStringValue(p["xaiUserId"]))
				pEmail := strings.TrimSpace(asStringValue(p["xaiEmail"]))
				if pUser == "" && pEmail == "" {
					continue
				}
				if uid != "" && pUser != "" && pUser == uid {
					target = p
					break
				}
				if email != "" && pEmail != "" && strings.EqualFold(pEmail, email) {
					target = p
					break
				}
			}
		}
		var defaultModels []any
		if providers, ok := cfg["providers"].(map[string]any); ok {
			if xp, ok := providers["xai"].(map[string]any); ok {
				defaultModels, _ = xp["models"].([]any)
			}
		}
		if len(defaultModels) == 0 {
			defaultModels = byok.XaiDefaultModels()
		}
		if target == nil {
			base := "prof_xai_" + shortCommandCodeHash(identity)
			uniqueID := base
			suffix := 1
			for findProfileMapByID(profiles, uniqueID) != nil {
				uniqueID = base + "_" + strconv.Itoa(suffix)
				suffix++
			}
			target = map[string]any{
				"id":            uniqueID,
				"priority":      len(profiles),
				"customHeaders": map[string]any{},
				"models":        defaultModels,
				"enabled":       true,
			}
			profiles = append(profiles, target)
		}
		target["name"] = displayName
		target["providerId"] = "xai"
		target["apiKey"] = apiKey
		target["baseUrl"] = byok.XaiAPIBaseURL
		target["wireProtocol"] = "openai"
		target["enabled"] = true
		if ms, ok := target["models"].([]any); !ok || len(ms) == 0 {
			target["models"] = defaultModels
		}
		target["xaiAuthMode"] = authMode
		target["xaiEmail"] = identity
		if uid != "" {
			target["xaiUserId"] = uid
		}
		if userName != "" {
			target["xaiUserName"] = userName
		}
		if strings.TrimSpace(creds.KeyName) != "" {
			target["xaiKeyName"] = strings.TrimSpace(creds.KeyName)
		}
		authAt := strings.TrimSpace(creds.AuthenticatedAt)
		if authAt == "" {
			authAt = time.Now().UTC().Format(time.RFC3339)
		}
		target["xaiAuthenticatedAt"] = authAt
		if strings.TrimSpace(creds.RefreshToken) != "" {
			target["xaiRefreshToken"] = strings.TrimSpace(creds.RefreshToken)
		}
		if strings.TrimSpace(creds.TokenExpiresAt) != "" {
			target["xaiTokenExpiresAt"] = strings.TrimSpace(creds.TokenExpiresAt)
		}
		if strings.TrimSpace(creds.OAuthClientID) != "" {
			target["xaiOAuthClientId"] = strings.TrimSpace(creds.OAuthClientID)
		}
		if strings.TrimSpace(creds.OAuthClientSecret) != "" {
			target["xaiOAuthClientSecret"] = strings.TrimSpace(creds.OAuthClientSecret)
		}
		if strings.TrimSpace(creds.OAuthIssuer) != "" {
			target["xaiOAuthIssuer"] = strings.TrimSpace(creds.OAuthIssuer)
		}
		if strings.TrimSpace(creds.OAuthAuthorizeURL) != "" {
			target["xaiOAuthAuthorizeUrl"] = strings.TrimSpace(creds.OAuthAuthorizeURL)
		}
		if strings.TrimSpace(creds.OAuthTokenURL) != "" {
			target["xaiOAuthTokenUrl"] = strings.TrimSpace(creds.OAuthTokenURL)
		}
		if strings.TrimSpace(creds.OAuthUserinfoURL) != "" {
			target["xaiOAuthUserinfoUrl"] = strings.TrimSpace(creds.OAuthUserinfoURL)
		}
		if strings.TrimSpace(creds.OAuthScopes) != "" {
			target["xaiOAuthScopes"] = strings.TrimSpace(creds.OAuthScopes)
		}
		for i, raw := range profiles {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = profiles
		cfg["activeProfileId"] = asStringValue(target["id"])
		cfg["activeProvider"] = "xai"
		cfg["enabled"] = true
		return true
	})
}

func (d *Dispatcher) updateXaiConfig(mutator func(cfg map[string]any) bool) bool {
	return d.updateOpenCodeConfig(mutator)
}

// ---------------------------------------------------------------------------
// 5e. ChatGPT Account Handlers (6 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetChatGptAccounts(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	cfg := d.currentAIConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	activeProvider, _ := cfg["activeProvider"].(string)
	hybridActive := !strings.EqualFold(activeProvider, "chatgpt") || strings.TrimSpace(activeID) == ""
	profiles := byok.ExtractSpecs(cfg)
	type chatGptAccount struct {
		id                string
		name              string
		authMode          string
		email             string
		userID            string
		userName          string
		planType          string
		keyName           string
		authAt            string
		tokenExpiresAt    string
		earliestRefreshAt int64
		hasRefreshToken   bool
		clientID          string
		active            bool
		enabled           bool
		priority          int
	}
	accounts := make([]chatGptAccount, 0)
	for _, sp := range profiles {
		if !strings.EqualFold(sp.ProviderID, "chatgpt") || strings.TrimSpace(sp.APIKey) == "" {
			continue
		}
		raw := sp.RawJSON
		authMode := strings.ToLower(strings.TrimSpace(asStringValue(raw["chatgptAuthMode"])))
		if authMode == "" {
			authMode = "oauth"
		}
		email := strings.TrimSpace(asStringValue(raw["chatgptEmail"]))
		if email == "" {
			email = strings.TrimSpace(asStringValue(raw["email"]))
		}
		name := strings.TrimSpace(sp.Name)
		if name == "" {
			name = "ChatGPT Account"
		}
		earliest, _ := asInt64Value(raw["chatgptEarliestRefreshAt"])
		accounts = append(accounts, chatGptAccount{
			id:                sp.ID,
			name:              name,
			authMode:          authMode,
			email:             email,
			userID:            strings.TrimSpace(asStringValue(raw["chatgptUserId"])),
			userName:          strings.TrimSpace(asStringValue(raw["chatgptUserName"])),
			planType:          strings.TrimSpace(asStringValue(raw["chatgptPlanType"])),
			keyName:           strings.TrimSpace(asStringValue(raw["chatgptKeyName"])),
			authAt:            strings.TrimSpace(asStringValue(raw["chatgptAuthenticatedAt"])),
			tokenExpiresAt:    strings.TrimSpace(asStringValue(raw["chatgptTokenExpiresAt"])),
			earliestRefreshAt: earliest,
			hasRefreshToken:   strings.TrimSpace(asStringValue(raw["chatgptRefreshToken"])) != "",
			clientID:          strings.TrimSpace(asStringValue(raw["chatgptOAuthClientId"])),
			active:            sp.ID == activeID && !hybridActive,
			enabled:           sp.Enabled,
			priority:          sp.Priority,
		})
	}
	sort.SliceStable(accounts, func(i, j int) bool { return accounts[i].priority < accounts[j].priority })
	arr := make([]map[string]any, 0, len(accounts))
	activeAccountID := ""
	activeAccountName := ""
	for _, a := range accounts {
		if a.active {
			activeAccountID = a.id
			activeAccountName = a.name
		}
		arr = append(arr, map[string]any{
			"id":                a.id,
			"name":              a.name,
			"authMode":          a.authMode,
			"email":             a.email,
			"userId":            a.userID,
			"userName":          a.userName,
			"planType":          a.planType,
			"keyName":           a.keyName,
			"authenticatedAt":   a.authAt,
			"tokenExpiresAt":    a.tokenExpiresAt,
			"earliestRefreshAt": a.earliestRefreshAt,
			"hasRefreshToken":   a.hasRefreshToken,
			"clientId":          a.clientID,
			"active":            a.active,
			"enabled":           a.enabled,
			"priority":          a.priority,
		})
	}
	payload := map[string]any{
		"ok":                true,
		"connected":         activeAccountID != "",
		"signedIn":          activeAccountID != "",
		"loginInProgress":   d.chatGptLoginInProgress.Load(),
		"activeAccountId":   activeAccountID,
		"activeAccountName": activeAccountName,
		"accounts":          arr,
	}
	b, _ := json.Marshal(payload)
	return okJSON(string(b))
}

func (d *Dispatcher) handleBeginChatGptOAuthLogin(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	optionsRaw := ""
	if len(args) > 1 {
		optionsRaw, _ = decodeStringArg(args, 1)
	}
	clientID := ""
	callbackPortRaw := ""
	if trimmed := strings.TrimSpace(optionsRaw); trimmed != "" {
		var opt map[string]any
		if err := json.Unmarshal([]byte(trimmed), &opt); err == nil {
			clientID = strings.TrimSpace(asStringValue(opt["clientId"]))
			callbackPortRaw = strings.TrimSpace(asStringValue(opt["callbackPort"]))
		}
	}
	if !d.chatGptLoginInProgress.CompareAndSwap(false, true) {
		return okBool(false)
	}
	d.runAsync(func() {
		defer d.chatGptLoginInProgress.Store(false)
		port := 0
		if p, err := byok.ValidateChatGptCallbackPort(callbackPortRaw); err == nil {
			port = p
		} else {
			d.publishEvent(CallbackChatGptLoginResult, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		cfgDir := ""
		if d.paths != nil {
			cfgDir = d.paths.ConfigDir
		}
		creds, models, err := byok.RunChatGptOAuthLogin(d.bgContext(), byok.ChatGptOAuthLoginOptions{
			ClientID:     clientID,
			ConfigDir:    cfgDir,
			AuthorizeURL: byok.ChatGptAuthorizeURL,
			TokenURL:     byok.ChatGptTokenURL,
			ModelsURL:    byok.ChatGptModelsURL,
			Port:         port,
			OnLoginURL: func(loginURL string) {
				if d.host != nil {
					_ = d.host.OpenExternalURL(loginURL)
				}
				d.publishEvent(CallbackChatGptLoginResult, map[string]any{"ok": false, "loginUrl": loginURL})
			},
		})
		if err != nil {
			d.publishEvent(CallbackChatGptLoginResult, map[string]any{"ok": false, "error": byok.RedactSecrets(err.Error(), clientID)})
			return
		}
		ok := d.saveChatGptAccount(*creds, models)
		saveErr := ""
		if !ok {
			saveErr = "Failed to save ChatGPT account to local configuration."
		}
		d.publishEvent(CallbackChatGptLoginResult, map[string]any{
			"ok":       ok,
			"authMode": creds.AuthMode,
			"email":    strings.TrimSpace(creds.Email),
			"userName": strings.TrimSpace(creds.UserName),
			"error":    saveErr,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleAddChatGptApiKey(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	apiKey, _ := decodeStringArg(args, 1)
	label, _ := decodeStringArg(args, 2)
	apiKey = strings.TrimSpace(apiKey)
	label = strings.TrimSpace(label)
	if apiKey == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		creds, models, err := byok.ValidateChatGptAccessToken(d.bgContext(), byok.ChatGptModelsURL, apiKey)
		if err != nil {
			d.publishEvent(CallbackChatGptLoginResult, map[string]any{"ok": false, "error": byok.RedactSecrets(err.Error(), apiKey)})
			return
		}
		creds.KeyName = label
		ok := d.saveChatGptAccount(*creds, models)
		saveErr := ""
		if !ok {
			saveErr = "Failed to save ChatGPT API key to local configuration."
		}
		d.publishEvent(CallbackChatGptLoginResult, map[string]any{
			"ok":       ok,
			"authMode": "api_key",
			"name":     label,
			"email":    "",
			"error":    saveErr,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleOpenChatGptConsole(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(false)
	}
	opened := d.host.OpenExternalURL(byok.ChatGptConsoleURL) == nil
	if opened {
		d.publishEvent(CallbackChatGptLoginResult, map[string]any{"ok": true, "consoleUrl": byok.ChatGptConsoleURL})
	} else {
		d.publishEvent(CallbackChatGptLoginResult, map[string]any{"ok": false, "error": "Could not open OpenAI Platform console in browser"})
	}
	return okBool(opened)
}

func (d *Dispatcher) handleSwitchChatGptAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	id = strings.TrimSpace(id)
	if id == "" {
		return okBool(false)
	}
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if asStringValue(p["id"]) == id &&
				strings.EqualFold(asStringValue(p["providerId"]), "chatgpt") &&
				strings.TrimSpace(asStringValue(p["apiKey"])) != "" {
				p["enabled"] = true
				cfg["activeProfileId"] = id
				cfg["activeProvider"] = "chatgpt"
				cfg["enabled"] = true
				return true
			}
		}
		return false
	})
	return okBool(ok)
}

func (d *Dispatcher) handleRemoveChatGptAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	id = strings.TrimSpace(id)
	if id == "" {
		return okBool(false)
	}
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		kept := make([]any, 0, len(profiles))
		removedActive := false
		activeID := asStringValue(cfg["activeProfileId"])
		removedAny := false
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				kept = append(kept, raw)
				continue
			}
			if strings.EqualFold(asStringValue(p["providerId"]), "chatgpt") && asStringValue(p["id"]) == id {
				if asStringValue(p["id"]) == activeID {
					removedActive = true
				}
				removedAny = true
				continue
			}
			kept = append(kept, p)
		}
		if !removedAny {
			return false
		}
		for i, raw := range kept {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = kept
		if removedActive {
			if len(kept) > 0 {
				if first, ok := kept[0].(map[string]any); ok {
					cfg["activeProfileId"] = asStringValue(first["id"])
				} else {
					cfg["activeProfileId"] = ""
				}
			} else {
				cfg["activeProfileId"] = ""
			}
		}
		return true
	})
	return okBool(ok)
}

func (d *Dispatcher) saveChatGptAccount(creds byok.ChatGptCredentials, discoveredModels []any) bool {
	return d.updateXaiConfig(func(cfg map[string]any) bool {
		apiKey := strings.TrimSpace(creds.APIKey)
		if apiKey == "" {
			return false
		}
		uid := strings.TrimSpace(creds.UserID)
		userName := strings.TrimSpace(creds.UserName)
		email := strings.TrimSpace(creds.Email)
		identity := email
		if identity == "" && strings.Contains(userName, "@") {
			identity = userName
		}
		if identity == "" {
			if uid != "" {
				identity = uid
			} else {
				identity = "chatgpt-" + shortCommandCodeHash(apiKey)
			}
		}
		authMode := strings.ToLower(strings.TrimSpace(creds.AuthMode))
		if authMode == "" {
			authMode = "oauth"
		}
		displayName := "ChatGPT Account"
		if email != "" {
			displayName = "ChatGPT (" + email + ")"
		} else if userName != "" {
			displayName = "ChatGPT (" + userName + ")"
		} else if !strings.HasPrefix(identity, "chatgpt-") {
			displayName = "ChatGPT (" + identity + ")"
		}

		profiles, _ := cfg["profiles"].([]any)
		var target map[string]any
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "chatgpt") {
				continue
			}
			if strings.TrimSpace(asStringValue(p["apiKey"])) == apiKey {
				target = p
				break
			}
		}
		if target == nil {
			for _, raw := range profiles {
				p, ok := raw.(map[string]any)
				if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "chatgpt") {
					continue
				}
				pUser := strings.TrimSpace(asStringValue(p["chatgptUserId"]))
				pEmail := strings.TrimSpace(asStringValue(p["chatgptEmail"]))
				if pUser == "" && pEmail == "" {
					continue
				}
				if uid != "" && pUser != "" && pUser == uid {
					target = p
					break
				}
				if email != "" && pEmail != "" && strings.EqualFold(pEmail, email) {
					target = p
					break
				}
			}
		}
		models := discoveredModels
		if len(models) == 0 {
			if providers, ok := cfg["providers"].(map[string]any); ok {
				if cp, ok := providers["chatgpt"].(map[string]any); ok {
					models, _ = cp["models"].([]any)
				}
			}
		}
		if len(models) == 0 {
			models = byok.ChatGptDefaultModels()
		}
		if target == nil {
			base := "prof_chatgpt_" + shortCommandCodeHash(identity)
			uniqueID := base
			suffix := 1
			for findProfileMapByID(profiles, uniqueID) != nil {
				uniqueID = base + "_" + strconv.Itoa(suffix)
				suffix++
			}
			target = map[string]any{
				"id":            uniqueID,
				"priority":      len(profiles),
				"customHeaders": map[string]any{},
				"models":        models,
				"enabled":       true,
			}
			profiles = append(profiles, target)
		}
		target["name"] = displayName
		target["providerId"] = "chatgpt"
		target["apiKey"] = apiKey
		target["baseUrl"] = byok.ChatGptAPIBaseURL
		if authMode == "api_key" {
			target["wireProtocol"] = "openai"
		} else {
			target["wireProtocol"] = "openai_responses"
		}
		target["enabled"] = true
		target["models"] = models
		target["chatgptAuthMode"] = authMode
		if email != "" {
			target["chatgptEmail"] = email
		}
		if uid != "" {
			target["chatgptUserId"] = uid
		}
		if userName != "" {
			target["chatgptUserName"] = userName
		}
		if strings.TrimSpace(creds.PlanType) != "" {
			target["chatgptPlanType"] = strings.TrimSpace(creds.PlanType)
		}
		if strings.TrimSpace(creds.KeyName) != "" {
			target["chatgptKeyName"] = strings.TrimSpace(creds.KeyName)
		}
		authAt := strings.TrimSpace(creds.AuthenticatedAt)
		if authAt == "" {
			authAt = time.Now().UTC().Format(time.RFC3339)
		}
		target["chatgptAuthenticatedAt"] = authAt
		if strings.TrimSpace(creds.RefreshToken) != "" {
			target["chatgptRefreshToken"] = strings.TrimSpace(creds.RefreshToken)
		}
		if strings.TrimSpace(creds.TokenExpiresAt) != "" {
			target["chatgptTokenExpiresAt"] = strings.TrimSpace(creds.TokenExpiresAt)
		}
		if creds.EarliestRefreshAt > 0 {
			target["chatgptEarliestRefreshAt"] = strconv.FormatInt(creds.EarliestRefreshAt, 10)
		}
		if strings.TrimSpace(creds.OAuthClientID) != "" {
			target["chatgptOAuthClientId"] = strings.TrimSpace(creds.OAuthClientID)
		}
		for i, raw := range profiles {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = profiles
		cfg["activeProfileId"] = asStringValue(target["id"])
		cfg["activeProvider"] = "chatgpt"
		cfg["enabled"] = true
		return true
	})
}

// ---------------------------------------------------------------------------
// 5f. Claude Console Multi-Account Handlers (5 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetClaudeAccounts(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	cfg := d.currentAIConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	activeProvider, _ := cfg["activeProvider"].(string)
	hybridActive := !strings.EqualFold(activeProvider, "anthropic") || strings.TrimSpace(activeID) == ""
	profiles := byok.ExtractSpecs(cfg)
	type claudeAccount struct {
		id         string
		name       string
		email      string
		keyName    string
		orgID      string
		authAt     string
		active     bool
		enabled    bool
		priority   int
	}
	accounts := make([]claudeAccount, 0)
	for _, sp := range profiles {
		if !strings.EqualFold(sp.ProviderID, "anthropic") || strings.TrimSpace(sp.APIKey) == "" {
			continue
		}
		raw := sp.RawJSON
		name := strings.TrimSpace(sp.Name)
		if name == "" {
			name = "Claude Account"
		}
		accounts = append(accounts, claudeAccount{
			id:       sp.ID,
			name:     name,
			email:    strings.TrimSpace(asStringValue(raw["anthropicEmail"])),
			keyName:  strings.TrimSpace(asStringValue(raw["anthropicKeyName"])),
			orgID:    strings.TrimSpace(asStringValue(raw["anthropicOrgId"])),
			authAt:   strings.TrimSpace(asStringValue(raw["anthropicAuthenticatedAt"])),
			active:   sp.ID == activeID && !hybridActive,
			enabled:  sp.Enabled,
			priority: sp.Priority,
		})
	}
	sort.SliceStable(accounts, func(i, j int) bool { return accounts[i].priority < accounts[j].priority })
	arr := make([]map[string]any, 0, len(accounts))
	activeAccountID := ""
	activeAccountName := ""
	for _, a := range accounts {
		if a.active {
			activeAccountID = a.id
			activeAccountName = a.name
		}
		arr = append(arr, map[string]any{
			"id":              a.id,
			"name":            a.name,
			"email":           a.email,
			"keyName":         a.keyName,
			"orgId":           a.orgID,
			"authenticatedAt": a.authAt,
			"active":          a.active,
			"enabled":         a.enabled,
			"priority":        a.priority,
		})
	}
	payload := map[string]any{
		"ok":                true,
		"connected":         activeAccountID != "",
		"signedIn":          activeAccountID != "",
		"activeAccountId":   activeAccountID,
		"activeAccountName": activeAccountName,
		"policyNotice":      "Claude Pro/Max/Team consumer OAuth is not supported by Anthropic for third-party apps; use an official Claude Console API key.",
		"accounts":          arr,
	}
	b, _ := json.Marshal(payload)
	return okJSON(string(b))
}

func (d *Dispatcher) handleAddClaudeApiKey(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	apiKey, _ := decodeStringArg(args, 1)
	label, _ := decodeStringArg(args, 2)
	apiKey = strings.TrimSpace(apiKey)
	label = strings.TrimSpace(label)
	if apiKey == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		creds, models, err := byok.ValidateClaudeAPIKey(d.bgContext(), byok.ClaudeAPIBaseURL, apiKey)
		if err != nil {
			d.publishEvent(CallbackClaudeLoginResult, map[string]any{"ok": false, "error": byok.RedactSecrets(err.Error(), apiKey)})
			return
		}
		creds.KeyName = label
		ok := d.saveClaudeAccount(*creds, models)
		saveErr := ""
		if !ok {
			saveErr = "Failed to save Claude API key to local configuration."
		}
		d.publishEvent(CallbackClaudeLoginResult, map[string]any{
			"ok":    ok,
			"name":  label,
			"error": saveErr,
		})
	})
	return okBool(true)
}

func (d *Dispatcher) handleOpenClaudeConsole(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(false)
	}
	opened := d.host.OpenExternalURL(byok.ClaudeConsoleURL) == nil
	if opened {
		d.publishEvent(CallbackClaudeLoginResult, map[string]any{"ok": true, "consoleUrl": byok.ClaudeConsoleURL})
	} else {
		d.publishEvent(CallbackClaudeLoginResult, map[string]any{"ok": false, "error": "Could not open Claude Console in browser"})
	}
	return okBool(opened)
}

func (d *Dispatcher) handleSwitchClaudeAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	id = strings.TrimSpace(id)
	if id == "" {
		return okBool(false)
	}
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if asStringValue(p["id"]) == id &&
				strings.EqualFold(asStringValue(p["providerId"]), "anthropic") &&
				strings.TrimSpace(asStringValue(p["apiKey"])) != "" {
				p["enabled"] = true
				cfg["activeProfileId"] = id
				cfg["activeProvider"] = "anthropic"
				cfg["enabled"] = true
				return true
			}
		}
		return false
	})
	return okBool(ok)
}

func (d *Dispatcher) handleRemoveClaudeAccount(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	id = strings.TrimSpace(id)
	if id == "" {
		return okBool(false)
	}
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		kept := make([]any, 0, len(profiles))
		removedActive := false
		activeID := asStringValue(cfg["activeProfileId"])
		removedAny := false
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok {
				kept = append(kept, raw)
				continue
			}
			if strings.EqualFold(asStringValue(p["providerId"]), "anthropic") && asStringValue(p["id"]) == id {
				if asStringValue(p["id"]) == activeID {
					removedActive = true
				}
				removedAny = true
				continue
			}
			kept = append(kept, p)
		}
		if !removedAny {
			return false
		}
		for i, raw := range kept {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = kept
		if removedActive {
			if len(kept) > 0 {
				if first, ok := kept[0].(map[string]any); ok {
					cfg["activeProfileId"] = asStringValue(first["id"])
				} else {
					cfg["activeProfileId"] = ""
				}
			} else {
				cfg["activeProfileId"] = ""
			}
		}
		return true
	})
	return okBool(ok)
}

func asInt64Value(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false
		}
		var i int64
		if err := json.Unmarshal([]byte(s), &i); err == nil {
			return i, true
		}
	}
	return 0, false
}

func (d *Dispatcher) saveClaudeAccount(creds byok.ClaudeCredentials, discoveredModels []any) bool {
	return d.updateXaiConfig(func(cfg map[string]any) bool {
		apiKey := strings.TrimSpace(creds.APIKey)
		if apiKey == "" {
			return false
		}
		keyName := strings.TrimSpace(creds.KeyName)
		displayName := "Claude Account"
		if keyName != "" {
			displayName = "Claude (" + keyName + ")"
		}
		profiles, _ := cfg["profiles"].([]any)
		var target map[string]any
		for _, raw := range profiles {
			p, ok := raw.(map[string]any)
			if !ok || !strings.EqualFold(asStringValue(p["providerId"]), "anthropic") {
				continue
			}
			if strings.TrimSpace(asStringValue(p["apiKey"])) == apiKey {
				target = p
				break
			}
		}
		if len(discoveredModels) == 0 {
			if providers, ok := cfg["providers"].(map[string]any); ok {
				if ap, ok := providers["anthropic"].(map[string]any); ok {
					discoveredModels, _ = ap["models"].([]any)
				}
			}
		}
		if target == nil {
			base := "prof_claude_" + shortCommandCodeHash(apiKey)
			uniqueID := base
			suffix := 1
			for findProfileMapByID(profiles, uniqueID) != nil {
				uniqueID = base + "_" + strconv.Itoa(suffix)
				suffix++
			}
			target = map[string]any{
				"id":            uniqueID,
				"priority":      len(profiles),
				"customHeaders": map[string]any{},
				"models":        discoveredModels,
				"enabled":       true,
			}
			profiles = append(profiles, target)
		}
		target["name"] = displayName
		target["providerId"] = "anthropic"
		target["apiKey"] = apiKey
		target["baseUrl"] = byok.ClaudeAPIBaseURL
		target["wireProtocol"] = "anthropic"
		target["enabled"] = true
		if ms, ok := target["models"].([]any); !ok || len(ms) == 0 {
			target["models"] = discoveredModels
		}
		if strings.TrimSpace(creds.Email) != "" {
			target["anthropicEmail"] = strings.TrimSpace(creds.Email)
		}
		if keyName != "" {
			target["anthropicKeyName"] = keyName
		}
		if strings.TrimSpace(creds.OrgID) != "" {
			target["anthropicOrgId"] = strings.TrimSpace(creds.OrgID)
		}
		authAt := strings.TrimSpace(creds.AuthenticatedAt)
		if authAt == "" {
			authAt = time.Now().UTC().Format(time.RFC3339)
		}
		target["anthropicAuthenticatedAt"] = authAt
		for i, raw := range profiles {
			if p, ok := raw.(map[string]any); ok {
				p["priority"] = i
			}
		}
		cfg["profiles"] = profiles
		cfg["activeProfileId"] = asStringValue(target["id"])
		cfg["activeProvider"] = "anthropic"
		cfg["enabled"] = true
		return true
	})
}

func (d *Dispatcher) getXaiQuota(accountID string) *byok.XaiQuota {
	d.quotaMu.RLock()
	defer d.quotaMu.RUnlock()
	if d.xaiQuota == nil {
		return nil
	}
	return d.xaiQuota[accountID]
}

func (d *Dispatcher) setXaiQuota(accountID string, q *byok.XaiQuota) {
	d.quotaMu.Lock()
	defer d.quotaMu.Unlock()
	if d.xaiQuota == nil {
		d.xaiQuota = make(map[string]*byok.XaiQuota)
	}
	if q == nil {
		delete(d.xaiQuota, accountID)
		return
	}
	d.xaiQuota[accountID] = q
}

func (d *Dispatcher) handleSaveXaiBillingConfig(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	mgmtKey, _ := decodeStringArg(args, 2)

teamID, _ := decodeStringArg(args, 3)
	accountID = strings.TrimSpace(accountID)
	mgmtKey = strings.TrimSpace(mgmtKey)
	teamID = strings.TrimSpace(teamID)
	if accountID == "" {
		return okBool(false)
	}
	validatedTeam := ""
	if teamID != "" {
		clean, err := byok.ValidateXaiTeamID(teamID)
		if err != nil {
			return okBool(false)
		}
		validatedTeam = clean
	}
	var errMsg string
	ok := d.updateXaiConfig(func(cfg map[string]any) bool {
		profiles, _ := cfg["profiles"].([]any)
		target := findProfileMapByID(profiles, accountID)
		if target == nil || !strings.EqualFold(asStringValue(target["providerId"]), "xai") || strings.TrimSpace(asStringValue(target["apiKey"])) == "" {
			errMsg = "xAI account not found."
			return false
		}
		if validatedTeam == "" && mgmtKey == "" {
			delete(target, "xaiTeamId")
			delete(target, "xaiManagementKey")
			return true
		}
		if validatedTeam == "" {
			errMsg = "Team ID is required when configuring xAI Management API billing."
			return false
		}
		target["xaiTeamId"] = validatedTeam
		if mgmtKey != "" {
			target["xaiManagementKey"] = mgmtKey
		}
		return true
	})
	if !ok {
		if errMsg == "" {
			errMsg = "Failed to save xAI billing config."
		}
		d.publishEvent(CallbackXaiQuotaResult, map[string]any{
			"ok":        false,
			"accountId": accountID,
			"error":     errMsg,
		})
		return okBool(false)
	}
	d.setXaiQuota(accountID, nil)
	hasBilling := false
	if validatedTeam != "" {
		if mgmtKey != "" {
			hasBilling = true
		} else {
			for _, sp := range byok.ExtractSpecs(d.currentAIConfig()) {
				if sp.ID == accountID && sp.RawJSON != nil && strings.TrimSpace(asStringValue(sp.RawJSON["xaiManagementKey"])) != "" {
					hasBilling = true
					break
				}
			}
		}
	}
	d.publishEvent(CallbackXaiQuotaResult, map[string]any{
		"ok":         true,
		"accountId":  accountID,
		"configured": hasBilling,
	})
	return okBool(true)
}

func (d *Dispatcher) handleSyncXaiQuota(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	accountID, _ := decodeStringArg(args, 1)
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		cfg := d.currentAIConfig()
		var spec *byok.ProfileSpec
		for _, sp := range byok.ExtractSpecs(cfg) {
			if sp.ID == accountID && strings.EqualFold(sp.ProviderID, "xai") && strings.TrimSpace(sp.APIKey) != "" {
				copySpec := sp
				spec = &copySpec
				break
			}
		}
		if spec == nil {
			d.publishEvent(CallbackXaiQuotaResult, map[string]any{
				"ok":        false,
				"accountId": accountID,
				"error":     "xAI account not found.",
			})
			return
		}
		teamID := ""
		mgmtKey := ""
		if spec.RawJSON != nil {
			teamID = strings.TrimSpace(asStringValue(spec.RawJSON["xaiTeamId"]))
			mgmtKey = strings.TrimSpace(asStringValue(spec.RawJSON["xaiManagementKey"]))
		}
		if teamID == "" || mgmtKey == "" {
			d.publishEvent(CallbackXaiQuotaResult, map[string]any{
				"ok":        false,
				"accountId": accountID,
				"error":     "Add your xAI Team ID and Management API Key to sync balance.",
			})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		q := byok.FetchXaiQuota(ctx, byok.XaiManagementAPIBaseURL, mgmtKey, teamID)
		if q != nil && q.OK {
			d.setXaiQuota(accountID, q)
		}
		payload := map[string]any{
			"ok":        q != nil && q.OK,
			"accountId": accountID,
		}
		if q != nil {
			payload["quota"] = q
			if q.Error != "" {
				payload["error"] = q.Error
			}
		}
		d.publishEvent(CallbackXaiQuotaResult, payload)
	})
	return okBool(true)
}

func findProfileMapByID(profiles []any, id string) map[string]any {
	for _, raw := range profiles {
		if p, ok := raw.(map[string]any); ok && asStringValue(p["id"]) == id {
			return p
		}
	}
	return nil
}

func asStringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// ---------------------------------------------------------------------------
// 6. Voice Handlers (7 methods — honest Windows Desktop capability reporting)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleIsVoiceRecognitionAvailable(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okBool(false)
}

func (d *Dispatcher) handleStartVoiceRecognition(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	sessionID, _ := decodeStringArg(args, 1)
	d.publishEvent(CallbackVoiceEvent, map[string]any{
		"sessionId": sessionID,
		"type":      "fallback_webaudio",
		"error":     "Native Windows speech recognition unavailable; using browser audio capture",
	})
	return okBool(false)
}

func (d *Dispatcher) handleStopVoiceRecognition(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okVoid()
}

func (d *Dispatcher) handleCancelVoiceRecognition(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okVoid()
}

func (d *Dispatcher) handleTranscribeAudio(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okJSON(`{"ok":false,"error":"Voice transcription is not configured on Windows Desktop"}`)
}

func (d *Dispatcher) handleSpeakText(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okVoid()
}

func (d *Dispatcher) handleStopSpeaking(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okVoid()
}

// ---------------------------------------------------------------------------
// 7. Catalogue & Local Plugins Handlers (6 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleListInstalledCatalogue(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.catalogue == nil {
		return okJSON(`{"ok":false,"error":"Catalogue service unavailable"}`)
	}
	return okJSON(d.catalogue.ListInstalledJSON())
}

func (d *Dispatcher) handleInstallCatalogueItem(ctx context.Context, args []json.RawMessage) contracts.BridgeResult {
	itemJSON, _ := decodeStringArg(args, 1)
	if d.catalogue == nil {
		return okJSON(`{"ok":false,"error":"Catalogue service unavailable"}`)
	}
	return okJSON(d.catalogue.InstallItemAsync(ctx, itemJSON))
}

func (d *Dispatcher) handleUninstallCatalogueItem(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	isPlugin := decodeBoolArg(args, 2, false)
	if d.catalogue == nil {
		return okJSON(`{"ok":false,"error":"Catalogue service unavailable"}`)
	}
	return okJSON(d.catalogue.UninstallItem(id, isPlugin))
}

func (d *Dispatcher) handleRestartCoreForCatalogue(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.core == nil {
		return okBool(false)
	}
	d.restartCoreAndReloadAsync()
	return okBool(true)
}

func (d *Dispatcher) handleInstallLocalPlugin(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	uid, _ := decodeStringArg(args, 1)
	name, _ := decodeStringArg(args, 2)
	desc, _ := decodeStringArg(args, 3)
	if d.catalogue == nil {
		return okJSON(`{"ok":false,"error":"Catalogue service unavailable"}`)
	}
	return okJSON(d.catalogue.InstallLocalPlugin(uid, name, desc))
}

func (d *Dispatcher) handleRemoveLocalPlugin(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	uid, _ := decodeStringArg(args, 1)
	if d.catalogue == nil {
		return okJSON(`{"ok":false,"error":"Catalogue service unavailable"}`)
	}
	return okJSON(d.catalogue.RemoveLocalPlugin(uid))
}

// ---------------------------------------------------------------------------
// 8. Remote Desktop Handlers (9 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handleGetRemoteConfig(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okJSON(buildRemoteConfigJSON(d.prefs))
}

func (d *Dispatcher) handleSaveRemoteDesktop(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	rawJSON, _ := decodeStringArg(args, 1)
	return okJSON(saveRemoteDesktopJSON(d.prefs, rawJSON))
}

func (d *Dispatcher) handleDeleteRemoteDesktop(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	id, _ := decodeStringArg(args, 1)
	return okJSON(deleteRemoteDesktopByID(d.prefs, id))
}

func (d *Dispatcher) handleSetRemotePreferences(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	rawJSON, _ := decodeStringArg(args, 1)
	return okJSON(setRemotePreferencesJSON(d.prefs, rawJSON))
}

func (d *Dispatcher) handleConnectRemoteDesktop(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	urlOrUUID, _ := decodeStringArg(args, 1)
	uuid := ExtractInstanceID(urlOrUUID)
	if uuid == "" {
		return okBool(false)
	}
	d.runAsync(func() {
		d.publishEvent(CallbackRemoteConnectResult, map[string]any{
			"ok":    false,
			"uuid":  uuid,
			"error": "Remote Desktop sessions are initiated from mobile clients; this Windows host is already in local desktop mode.",
		})
	})
	return okBool(false)
}

func (d *Dispatcher) handleGetRemoteWorkspaceState(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okJSON(localWorkspaceStateJSON())
}

func (d *Dispatcher) handleFetchRemoteInstancesAsync(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	requestID, _ := decodeStringArg(args, 1)
	d.runAsync(func() {
		d.publishEvent(CallbackRemoteInstancesResult, requestID, map[string]any{
			"ok":        true,
			"instances": []any{},
		})
	})
	return okVoid()
}

func (d *Dispatcher) handleSwitchToLocalWorkspace(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	d.publishEvent(CallbackWorkspaceState, localWorkspaceStateMap())
	return okVoid()
}

func (d *Dispatcher) handleDisconnectRemoteDesktop(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	d.publishEvent(CallbackWorkspaceState, localWorkspaceStateMap())
	return okVoid()
}

// ---------------------------------------------------------------------------
// 9. Haptics / Clipboard / Terminal / Notifications / Download (13 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) handlePerformHapticFeedback(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	kind, _ := decodeStringArg(args, 1)
	if keepOn, matched := parseKeepScreenOnPrefDirective(kind); matched {
		d.stateMu.Lock()
		d.keepScreenOn = keepOn
		d.stateMu.Unlock()
		if d.prefs != nil {
			_, _ = d.prefs.Update(func(p *config.DesktopPrefs) {
				p.KeepScreenOn = keepOn
			})
		}
		if d.host != nil {
			_ = d.host.SetKeepScreenOn(keepOn)
		}
		return okVoid()
	}
	if hapticsOn, matched := parseTouchHapticsPrefDirective(kind); matched {
		d.stateMu.Lock()
		d.touchHapticsEnabled = hapticsOn
		d.stateMu.Unlock()
		return okVoid()
	}
	if amb, matched := config.ParseAmbientThemeDirective(kind); matched {
		_ = d.applyAmbientTheme(amb)
		return okVoid()
	}
	return okVoid()
}

func (d *Dispatcher) handlePerformTouchHaptic(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	// Desktop has no touch vibration motor; clean no-op.
	return okVoid()
}

func (d *Dispatcher) handleShowToast(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	// Clean non-blocking desktop no-op.
	return okVoid()
}

func (d *Dispatcher) handleCopyToClipboard(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	text, _ := decodeStringArg(args, 1)
	if d.host == nil {
		return okBool(false)
	}
	if len([]rune(text)) > MaxClipboardChars {
		return okBool(false)
	}
	if err := d.host.WriteClipboard(text); err != nil {
		return okBool(false)
	}
	return okBool(true)
}

func (d *Dispatcher) handleReadClipboard(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okString("")
	}
	text, err := d.host.ReadClipboard()
	if err != nil {
		return okString("")
	}
	return okString(clampClipboardText(text))
}

func (d *Dispatcher) handleSetTerminalContextActive(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	active := decodeBoolArg(args, 1, false)
	d.terminalContextActive.Store(active)
	return okVoid()
}

func (d *Dispatcher) handleHasNotificationPermission(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	return okBool(true)
}

func (d *Dispatcher) handleRequestNotificationPermission(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	d.publishEvent(CallbackNotificationPermissionResult, true)
	return okBool(false) // Already granted on Windows (matches Android ALREADY_GRANTED return)
}

// NotifyNotificationClicked resolves tag -> cascadeID and emits
// window.__onAgNotificationClick(tag, cascadeId) to WebView2 so clicking a
// Windows toast/balloon navigates straight to the originating conversation.
func (d *Dispatcher) NotifyNotificationClicked(tag string) {
	cleanTag := strings.TrimSpace(tag)
	var cascadeID string
	if cleanTag != "" {
		d.notifMu.Lock()
		if cid, ok := d.tagToCascade[cleanTag]; ok {
			cascadeID = cid
			delete(d.tagToCascade, cleanTag)
			if tags := d.cascadeNotifTags[cid]; tags != nil {
				delete(tags, cleanTag)
				if len(tags) == 0 {
					delete(d.cascadeNotifTags, cid)
				}
			}
		}
		d.notifMu.Unlock()
		if cascadeID == "" {
			cascadeID = extractCascadeIDFromNotificationTag(cleanTag)
		}
	}
	d.publishEvent(CallbackNotificationClick, cleanTag, cascadeID)
}

func extractCascadeIDFromNotificationTag(tag string) string {
	const prefix = "agent-finished-"
	if !strings.HasPrefix(tag, prefix) {
		return ""
	}
	rest := tag[len(prefix):]
	lastDash := strings.LastIndexByte(rest, '-')
	if lastDash <= 0 || lastDash >= len(rest)-1 {
		return ""
	}
	stepPart := rest[lastDash+1:]
	for i := 0; i < len(stepPart); i++ {
		if stepPart[i] < '0' || stepPart[i] > '9' {
			return ""
		}
	}
	return strings.TrimSpace(rest[:lastDash])
}

func isAgentFinishedNotification(tag, body string) bool {
	cleanTag := strings.ToLower(strings.TrimSpace(tag))
	if cleanTag == "agent-finished" ||
		strings.HasPrefix(cleanTag, "agent-finished-") ||
		strings.HasPrefix(cleanTag, "agy_agent:agent-finished-") {
		return true
	}
	cleanBody := strings.ToLower(strings.TrimSpace(body))
	return cleanBody == "agent finished" || strings.HasPrefix(cleanBody, "agent finished:")
}

func (d *Dispatcher) dispatchNotification(tag, title, body string, silent bool, cascadeID string) bool {
	cleanTitle := strings.TrimSpace(title)
	cleanBody := strings.TrimSpace(body)
	if cleanTitle == "" && cleanBody == "" {
		return false
	}
	if cleanTitle == "" {
		cleanTitle = config.AppName
	}
	cleanTag := strings.TrimSpace(tag)
	if cleanTag == "" {
		cleanTag = fmt.Sprintf("agy-notif-%d", d.notifSeq.Add(1))
	}
	// Suppress "Agent finished" notifications whenever the desktop window is
	// open and active in the foreground; deliver only when genuinely backgrounded.
	if isAgentFinishedNotification(cleanTag, cleanBody) && d.host != nil && d.host.IsForeground() {
		return false
	}
	cleanCascade := strings.TrimSpace(cascadeID)
	if cleanCascade == "" {
		cleanCascade = extractCascadeIDFromNotificationTag(cleanTag)
	}

	var err error
	if d.notifications != nil {
		err = d.notifications.ShowNotification(cleanTitle, cleanBody, cleanTag, silent)
	} else if d.host != nil {
		err = d.host.ShowNotification(cleanTag, cleanTitle, cleanBody, silent)
	} else {
		return false
	}
	if err != nil {
		return false
	}

	if cleanCascade != "" {
		d.notifMu.Lock()
		if _, exists := d.tagToCascade[cleanTag]; !exists {
			for len(d.tagToCascade) >= 256 && len(d.tagOrder) > 0 {
				oldestTag := d.tagOrder[0]
				d.tagOrder = d.tagOrder[1:]
				if oldCID, ok := d.tagToCascade[oldestTag]; ok {
					delete(d.tagToCascade, oldestTag)
					if tags := d.cascadeNotifTags[oldCID]; tags != nil {
						delete(tags, oldestTag)
						if len(tags) == 0 {
							delete(d.cascadeNotifTags, oldCID)
						}
					}
				}
			}
			d.tagOrder = append(d.tagOrder, cleanTag)
		}
		if d.cascadeNotifTags[cleanCascade] == nil {
			d.cascadeNotifTags[cleanCascade] = make(map[string]bool)
		}
		d.cascadeNotifTags[cleanCascade][cleanTag] = true
		d.tagToCascade[cleanTag] = cleanCascade
		d.notifMu.Unlock()
	}
	if d.onNotification != nil {
		d.onNotification(cleanTag, cleanTitle, cleanBody, cleanCascade, silent)
	}
	return true
}

func (d *Dispatcher) handleShowAgentNotification(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	tag, _ := decodeStringArg(args, 1)
	title, _ := decodeStringArg(args, 2)
	body, _ := decodeStringArg(args, 3)
	silent := decodeBoolArg(args, 4, false)
	cascadeID, _ := decodeStringArg(args, 5)
	return okBool(d.dispatchNotification(tag, title, body, silent, cascadeID))
}

func (d *Dispatcher) handleCancelAgentNotification(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	tag, _ := decodeStringArg(args, 1)
	cleanTag := strings.TrimSpace(tag)
	if d.host != nil && cleanTag != "" {
		_ = d.host.CancelNotification(cleanTag)
	}
	if cleanTag != "" {
		d.notifMu.Lock()
		if cid, ok := d.tagToCascade[cleanTag]; ok {
			delete(d.tagToCascade, cleanTag)
			if tags := d.cascadeNotifTags[cid]; tags != nil {
				delete(tags, cleanTag)
				if len(tags) == 0 {
					delete(d.cascadeNotifTags, cid)
				}
			}
		}
		d.notifMu.Unlock()
	}
	return okVoid()
}

func (d *Dispatcher) handleCancelAgentNotificationsForConversation(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	cascadeID, _ := decodeStringArg(args, 1)
	cleanCascade := strings.TrimSpace(cascadeID)
	if cleanCascade == "" {
		return okVoid()
	}
	d.notifMu.Lock()
	var tags []string
	if tagSet := d.cascadeNotifTags[cleanCascade]; tagSet != nil {
		for tag := range tagSet {
			tags = append(tags, tag)
			delete(d.tagToCascade, tag)
		}
		delete(d.cascadeNotifTags, cleanCascade)
	}
	d.notifMu.Unlock()

	if d.host != nil {
		for _, tag := range tags {
			_ = d.host.CancelNotification(tag)
		}
	}
	return okVoid()
}

func (d *Dispatcher) handleIsAppInForeground(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.host == nil {
		return okBool(true)
	}
	return okBool(d.host.IsForeground())
}

func (d *Dispatcher) handleSaveBlob(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	rawBase64, _ := decodeStringArg(args, 1)
	filename, _ := decodeStringArg(args, 2)
	mimeType, _ := decodeStringArg(args, 3)
	if strings.TrimSpace(rawBase64) == "" {
		return okVoid()
	}
	d.runAsync(func() {
		if saver, ok := d.host.(blobSaver); ok {
			_, _ = saver.SaveBlob(rawBase64, filename, mimeType)
			return
		}
		_, _ = win32.SaveBlob(rawBase64, filename, mimeType, d.resolveDownloadsDir())
	})
	return okVoid()
}

func (d *Dispatcher) resolveDownloadsDir() string {
	if d.paths != nil && d.paths.WorkspaceDir != "" {
		return filepath.Join(d.paths.WorkspaceDir, "Downloads")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads")
	}
	return os.TempDir()
}

// ---------------------------------------------------------------------------
// 10. Windows Desktop Chrome, Zoom, Fullscreen & UI Prefs (11 methods)
// ---------------------------------------------------------------------------

func (d *Dispatcher) windowController() contracts.WindowController {
	if d.window != nil {
		return d.window
	}
	if d.host != nil {
		if wc, ok := d.host.(contracts.WindowController); ok {
			return wc
		}
	}
	return nil
}

func (d *Dispatcher) currentDesktopPrefs() config.DesktopPrefs {
	if d.prefs != nil {
		return d.prefs.Get()
	}
	d.stateMu.RLock()
	defer d.stateMu.RUnlock()
	p := config.DefaultDesktopPrefs()
	p.Theme = config.NormalizeThemeMode(d.themeMode)
	p.AmbientTheme = config.NormalizeAmbientThemePrefs(d.ambientTheme)
	p.KeepScreenOn = d.keepScreenOn
	p.DesktopMode = d.desktopMode
	p.ZoomFactor = config.ClampZoomFactor(d.zoomFactor)
	p.MinimizeToTray = d.minimizeToTray
	p.SidebarWidth = config.ClampSidebarWidth(d.sidebarWidth)
	p.RightPanelWidth = config.ClampRightPanelWidth(d.rightPanelWidth)
	p.WorkspaceRoot = d.workspaceRoot
	return p
}

func (d *Dispatcher) handleDesktopStartDrag(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if win := d.windowController(); win != nil {
		win.StartWindowDrag()
	}
	return okVoid()
}

func (d *Dispatcher) handleDesktopMinimize(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if win := d.windowController(); win != nil {
		win.MinimizeWindow()
	}
	return okVoid()
}

func (d *Dispatcher) handleDesktopToggleMaximize(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	win := d.windowController()
	if win == nil {
		return okBool(false)
	}
	return okBool(win.ToggleMaximizeWindow())
}

func (d *Dispatcher) handleDesktopClose(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if win := d.windowController(); win != nil {
		win.CloseWindow()
	}
	return okVoid()
}

func (d *Dispatcher) handleDesktopToggleFullscreen(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	win := d.windowController()
	if win == nil {
		return okBool(false)
	}
	return okBool(win.ToggleFullscreen())
}

func (d *Dispatcher) applyZoomFactor(raw float64) float64 {
	applied := config.ClampZoomFactor(raw)
	if win := d.windowController(); win != nil {
		if ret := win.SetZoomFactor(applied); ret > 0 {
			applied = config.ClampZoomFactor(ret)
		}
	}
	d.stateMu.Lock()
	d.zoomFactor = applied
	d.stateMu.Unlock()
	if d.prefs != nil {
		_, _ = d.prefs.Update(func(p *config.DesktopPrefs) {
			p.ZoomFactor = applied
		})
	}
	return applied
}

func (d *Dispatcher) handleDesktopSetZoom(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	factor, ok := decodeFloatArgStrict(args, 1)
	if !ok {
		factor = config.DefaultZoomFactor
	}
	applied := d.applyZoomFactor(factor)
	b, err := json.Marshal(map[string]any{
		"ok":         true,
		"zoomFactor": applied,
	})
	if err != nil {
		return okJSON(`{"ok":false,"error":"failed to serialize zoom state"}`)
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleDesktopGetWindowState(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	prefs := d.currentDesktopPrefs()
	st := contracts.WindowState{
		ZoomFactor:     config.ClampZoomFactor(prefs.ZoomFactor),
		MinimizeToTray: prefs.MinimizeToTray,
	}
	if win := d.windowController(); win != nil {
		st = win.GetWindowState()
		if st.ZoomFactor <= 0 {
			st.ZoomFactor = config.ClampZoomFactor(prefs.ZoomFactor)
		}
	}
	minToTray := st.MinimizeToTray
	if d.prefs != nil {
		minToTray = prefs.MinimizeToTray
	}
	b, err := json.Marshal(map[string]any{
		"ok":              true,
		"maximized":       st.Maximized,
		"fullscreen":      st.Fullscreen,
		"zoomFactor":      st.ZoomFactor,
		"nativeTitlebar":  st.NativeTitlebar,
		"minimizeToTray":  minToTray,
		"sidebarWidth":    config.ClampSidebarWidth(prefs.SidebarWidth),
		"rightPanelWidth": config.ClampRightPanelWidth(prefs.RightPanelWidth),
	})
	if err != nil {
		return okJSON(`{"ok":false,"error":"failed to serialize window state"}`)
	}
	return okJSON(string(b))
}

func (d *Dispatcher) handleDesktopOpenDevTools(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	win := d.windowController()
	if win == nil {
		return okBool(false)
	}
	return okBool(win.OpenDevTools() == nil)
}

func (d *Dispatcher) handleDesktopRestartCore(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.core == nil {
		return okBool(false)
	}
	d.restartCoreAndReloadAsync()
	return okBool(true)
}

func (d *Dispatcher) handleDesktopSetPref(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	key, ok := decodeStringArg(args, 1)
	if !ok {
		return okBool(false)
	}
	switch strings.TrimSpace(key) {
	case "sidebarWidth":
		w, valid := decodeIntArgStrict(args, 2)
		if !valid {
			return okBool(false)
		}
		clamped := config.ClampSidebarWidth(w)
		d.stateMu.Lock()
		d.sidebarWidth = clamped
		d.stateMu.Unlock()
		if d.prefs != nil {
			if _, err := d.prefs.Update(func(p *config.DesktopPrefs) {
				p.SidebarWidth = clamped
			}); err != nil {
				return okBool(false)
			}
		}
		return okBool(true)

	case "rightPanelWidth":
		w, valid := decodeIntArgStrict(args, 2)
		if !valid {
			return okBool(false)
		}
		clamped := config.ClampRightPanelWidth(w)
		d.stateMu.Lock()
		d.rightPanelWidth = clamped
		d.stateMu.Unlock()
		if d.prefs != nil {
			if _, err := d.prefs.Update(func(p *config.DesktopPrefs) {
				p.RightPanelWidth = clamped
			}); err != nil {
				return okBool(false)
			}
		}
		return okBool(true)

	case "minimizeToTray":
		enabled, valid := decodeBoolArgStrict(args, 2)
		if !valid {
			return okBool(false)
		}
		d.stateMu.Lock()
		d.minimizeToTray = enabled
		d.stateMu.Unlock()
		if d.prefs != nil {
			if _, err := d.prefs.Update(func(p *config.DesktopPrefs) {
				p.MinimizeToTray = enabled
			}); err != nil {
				return okBool(false)
			}
		}
		if win := d.windowController(); win != nil {
			if setter, ok := win.(trayMinimizeSetter); ok {
				setter.SetMinimizeToTray(enabled)
			}
		}
		return okBool(true)

	case "zoomFactor":
		z, valid := decodeFloatArgStrict(args, 2)
		if !valid {
			return okBool(false)
		}
		d.applyZoomFactor(z)
		return okBool(true)

	case "keepScreenOn":
		enabled, valid := decodeBoolArgStrict(args, 2)
		if !valid {
			return okBool(false)
		}
		d.stateMu.Lock()
		d.keepScreenOn = enabled
		d.stateMu.Unlock()
		if d.prefs != nil {
			if _, err := d.prefs.Update(func(p *config.DesktopPrefs) {
				p.KeepScreenOn = enabled
			}); err != nil {
				return okBool(false)
			}
		}
		if d.host != nil {
			_ = d.host.SetKeepScreenOn(enabled)
		}
		return okBool(true)

	case "theme":
		mode, valid := decodeStringArg(args, 2)
		if !valid {
			return okBool(false)
		}
		return okBool(d.applyExplicitTheme(mode))

	case "ambientTheme":
		if len(args) < 3 {
			return okBool(false)
		}
		var parsed config.AmbientThemePrefs
		if rawStr, ok := decodeStringArg(args, 2); ok {
			trimmed := strings.TrimSpace(rawStr)
			if trimmed == "" {
				return okBool(false)
			}
			if dir, matched := config.ParseAmbientThemeDirective(trimmed); matched {
				return okBool(d.applyAmbientTheme(dir))
			}
			if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
				return okBool(false)
			}
		} else {
			if err := json.Unmarshal(args[2], &parsed); err != nil {
				return okBool(false)
			}
		}
		return okBool(d.applyAmbientTheme(parsed))

	case "workspaceRoot":
		root, valid := decodeStringArg(args, 2)
		if !valid {
			return okBool(false)
		}
		trimmed := strings.TrimSpace(root)
		for i := 0; i < len(trimmed); i++ {
			if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
				return okBool(false)
			}
		}
		d.stateMu.Lock()
		d.workspaceRoot = trimmed
		d.stateMu.Unlock()
		if d.prefs != nil {
			if _, err := d.prefs.Update(func(p *config.DesktopPrefs) {
				p.WorkspaceRoot = trimmed
			}); err != nil {
				return okBool(false)
			}
		}
		return okBool(true)

	default:
		return okBool(false)
	}
}

func (d *Dispatcher) handleDesktopGetPrefs(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	prefs := d.currentDesktopPrefs()
	workspaceRoot := strings.TrimSpace(prefs.WorkspaceRoot)
	if workspaceRoot == "" && d.paths != nil {
		workspaceRoot = d.paths.WorkspaceDir
	}
	b, err := json.Marshal(map[string]any{
		"ok":              true,
		"sidebarWidth":    config.ClampSidebarWidth(prefs.SidebarWidth),
		"rightPanelWidth": config.ClampRightPanelWidth(prefs.RightPanelWidth),
		"minimizeToTray":  prefs.MinimizeToTray,
		"zoomFactor":      config.ClampZoomFactor(prefs.ZoomFactor),
		"theme":           config.NormalizeThemeMode(prefs.Theme),
		"resolvedTheme":   d.GetResolvedTheme(),
		"ambientTheme":    config.NormalizeAmbientThemePrefs(prefs.AmbientTheme),
		"keepScreenOn":    prefs.KeepScreenOn,
		"workspaceRoot":   workspaceRoot,
	})
	if err != nil {
		return okJSON(`{"ok":false,"error":"failed to serialize desktop prefs"}`)
	}
	return okJSON(string(b))
}

func marshalRemoteHostStateJSON(st contracts.RemoteHostState, ok bool, fallbackErr string) string {
	ips := st.LANIPs
	if ips == nil {
		ips = []string{}
	}
	errMsg := strings.TrimSpace(st.Error)
	if errMsg == "" {
		errMsg = strings.TrimSpace(fallbackErr)
	}
	payload := map[string]any{
		"ok":               ok,
		"enabled":          st.Enabled,
		"port":             st.Port,
		"lanIps":           ips,
		"primaryUrl":       st.PrimaryURL,
		"token":            st.Token,
		"connectedClients": st.ConnectedClients,
	}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return `{"ok":false,"enabled":false,"port":0,"lanIps":[],"connectedClients":0,"error":"failed to serialize remote host state"}`
	}
	return string(b)
}

func (d *Dispatcher) handleDesktopGetRemoteHostState(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.remoteHost == nil {
		return okJSON(marshalRemoteHostStateJSON(contracts.RemoteHostState{}, false, "Remote Control Host unavailable"))
	}
	return okJSON(marshalRemoteHostStateJSON(d.remoteHost.State(), true, ""))
}

func (d *Dispatcher) handleDesktopSetRemoteHostEnabled(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	enabled, valid := decodeBoolArgStrict(args, 1)
	if !valid {
		return okJSON(marshalRemoteHostStateJSON(contracts.RemoteHostState{}, false, "enabled must be a boolean"))
	}
	if d.remoteHost == nil {
		return okJSON(marshalRemoteHostStateJSON(contracts.RemoteHostState{}, false, "Remote Control Host unavailable"))
	}
	var err error
	if enabled {
		// Use background context so the LAN listener outlives this synchronous bridge HTTP call.
		err = d.remoteHost.Start(context.Background())
	} else {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = d.remoteHost.Stop(stopCtx)
		cancel()
	}
	st := d.remoteHost.State()
	if err != nil {
		return okJSON(marshalRemoteHostStateJSON(st, false, err.Error()))
	}
	return okJSON(marshalRemoteHostStateJSON(st, true, ""))
}

func (d *Dispatcher) handleDesktopRotateRemoteHostToken(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	if d.remoteHost == nil {
		return okJSON(marshalRemoteHostStateJSON(contracts.RemoteHostState{}, false, "Remote Control Host unavailable"))
	}
	st, err := d.remoteHost.RotateToken()
	if err != nil {
		return okJSON(marshalRemoteHostStateJSON(st, false, err.Error()))
	}
	return okJSON(marshalRemoteHostStateJSON(st, true, ""))
}

type desktopNotificationPayload struct {
	Title     string `json:"title"`
	Body      string `json:"body"`
	Tag       string `json:"tag"`
	CascadeID string `json:"cascadeId"`
	Silent    bool   `json:"silent"`
}

func (d *Dispatcher) handleDesktopShowNotification(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	if len(args) < 2 {
		return okBool(false)
	}
	var payload desktopNotificationPayload
	if rawStr, ok := decodeStringArg(args, 1); ok {
		trimmed := strings.TrimSpace(rawStr)
		if trimmed == "" || json.Unmarshal([]byte(trimmed), &payload) != nil {
			return okBool(false)
		}
	} else {
		if err := json.Unmarshal(args[1], &payload); err != nil {
			return okBool(false)
		}
	}
	return okBool(d.dispatchNotification(payload.Tag, payload.Title, payload.Body, payload.Silent, payload.CascadeID))
}

// ---------------------------------------------------------------------------
// Internal Helpers
// ---------------------------------------------------------------------------

func (d *Dispatcher) publishEvent(callback string, args ...any) {
	if d.events == nil {
		return
	}
	d.events.Publish(contracts.BridgeEvent{
		Callback: callback,
		Args:     args,
	})
}

func (d *Dispatcher) runAsync(fn func()) {
	d.bgWG.Add(1)
	go func() {
		defer d.bgWG.Done()
		defer func() {
			_ = recover()
		}()
		fn()
	}()
}

func (d *Dispatcher) restartCoreAndReloadSync() {
	if d.core == nil {
		return
	}
	d.coreRestartMu.Lock()
	defer d.coreRestartMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.core.Restart(ctx); err == nil && d.core.IsReady() && d.host != nil {
		_ = d.host.EvalJS("window.location.reload();")
	}
}

func (d *Dispatcher) restartCoreAndReloadAsync() {
	if d.core == nil {
		return
	}
	d.runAsync(d.restartCoreAndReloadSync)
}

func (d *Dispatcher) isSensitiveInternalPath(absPath string) bool {
	if d.paths == nil {
		return false
	}
	cleanTarget := filepath.Clean(absPath)
	if resolved, err := filepath.EvalSymlinks(cleanTarget); err == nil && resolved != "" {
		cleanTarget = filepath.Clean(resolved)
	}
	sensitiveFiles := []string{
		d.paths.GatewayTokenFile,
		d.paths.BYOKConfigFile,
		d.paths.GoogleAccountsFile,
		d.paths.OAuthUnifiedTokenFile,
		d.paths.OAuthUnifiedSessionFile,
		d.paths.OAuthLegacyTokenFile,
		d.paths.MCPConfigFile,
		d.paths.PrefsFile,
		d.paths.LocalLLMConfigFile,
	}
	for _, sf := range sensitiveFiles {
		if sf == "" {
			continue
		}
		cleanSF := filepath.Clean(sf)
		if resolved, err := filepath.EvalSymlinks(cleanSF); err == nil && resolved != "" {
			cleanSF = filepath.Clean(resolved)
		}
		if runtime.GOOS == "windows" {
			if strings.EqualFold(cleanTarget, cleanSF) {
				return true
			}
		} else if cleanTarget == cleanSF {
			return true
		}
	}
	sensitiveDirs := []string{
		d.paths.GeminiConfigDir,
		d.paths.LogsDir,
		d.paths.WebView2UserDataDir,
		filepath.Dir(d.paths.OAuthUnifiedTokenFile),
	}
	for _, sd := range sensitiveDirs {
		if sd == "" {
			continue
		}
		cleanSD := filepath.Clean(sd)
		if resolved, err := filepath.EvalSymlinks(cleanSD); err == nil && resolved != "" {
			cleanSD = filepath.Clean(resolved)
		}
		if isSameOrInsidePath(cleanTarget, cleanSD) {
			return true
		}
	}
	return false
}

func isSameOrInsidePath(target, dir string) bool {
	if runtime.GOOS == "windows" {
		lt := strings.ToLower(target)
		ld := strings.ToLower(dir)
		if lt == ld {
			return true
		}
		sep := string(filepath.Separator)
		if !strings.HasSuffix(ld, sep) {
			ld += sep
		}
		return strings.HasPrefix(lt, ld)
	}
	if target == dir {
		return true
	}
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// ParseKeepScreenOnPrefDirective parses "__pref:keep_screen_on=1|0|true|false".
func parseKeepScreenOnPrefDirective(raw string) (bool, bool) {
	if len(raw) > maxHapticPrefChars {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "__pref:keep_screen_on=1", "__pref:keep_screen_on=true":
		return true, true
	case "__pref:keep_screen_on=0", "__pref:keep_screen_on=false":
		return false, true
	default:
		return false, false
	}
}

// ParseTouchHapticsPrefDirective parses "__pref:touch_haptics=1|0|true|false".
func parseTouchHapticsPrefDirective(raw string) (bool, bool) {
	if len(raw) > maxHapticPrefChars {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "__pref:touch_haptics=1", "__pref:touch_haptics=true":
		return true, true
	case "__pref:touch_haptics=0", "__pref:touch_haptics=false":
		return false, true
	default:
		return false, false
	}
}

func clampClipboardText(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) > MaxClipboardChars {
		return string(runes[:MaxClipboardChars])
	}
	return s
}

func normalizeLocalFilePath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return "", false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", false
		}
	}
	lower := strings.ToLower(trimmed)
	var candidate string
	switch {
	case strings.HasPrefix(lower, "file://"):
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", false
		}
		// Reject remote UNC hosts in file://host/share.
		if h := strings.ToLower(strings.TrimSpace(u.Hostname())); h != "" && h != "localhost" {
			return "", false
		}
		unescaped, err := url.PathUnescape(u.Path)
		if err != nil {
			unescaped = u.Path
		}
		// file:///C:/Users/... -> C:/Users/...
		if len(unescaped) >= 3 && unescaped[0] == '/' && isASCIIAlpha(unescaped[1]) && unescaped[2] == ':' {
			unescaped = unescaped[1:]
		}
		candidate = unescaped
	case len(trimmed) >= 3 && trimmed[0] == '/' && isASCIIAlpha(trimmed[1]) && trimmed[2] == ':':
		// /C:/Users/... -> C:/Users/...
		candidate = trimmed[1:]
	case len(trimmed) >= 3 && isASCIIAlpha(trimmed[0]) && trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/'):
		candidate = trimmed
	case strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//"):
		candidate = trimmed
	default:
		return "", false
	}

	if strings.HasPrefix(candidate, `\\`) || strings.HasPrefix(candidate, "//") {
		return "", false
	}
	cleaned := filepath.Clean(filepath.FromSlash(candidate))
	if !filepath.IsAbs(cleaned) {
		return "", false
	}
	return cleaned, true
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

var windowsReservedDeviceNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {}, "COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {}, "LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

func sanitizeDownloadFilename(raw string) string {
	name := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if idx := strings.LastIndexByte(name, '/'); idx >= 0 {
		name = name[idx+1:]
	}
	var sb strings.Builder
	for _, r := range name {
		if sb.Len() >= 180 {
			break
		}
		switch {
		case r < 0x20 || r == 0x7f:
			sb.WriteByte('_')
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			sb.WriteByte('_')
		default:
			sb.WriteRune(r)
		}
	}
	cleaned := strings.Trim(strings.TrimSpace(sb.String()), " .")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}
	ext := filepath.Ext(cleaned)
	stem := strings.TrimSuffix(cleaned, ext)
	if _, reserved := windowsReservedDeviceNames[strings.ToUpper(strings.TrimSpace(stem))]; reserved {
		cleaned = "_" + cleaned
	}
	return cleaned
}

func uniqueFilePath(dir, name string) string {
	initial := filepath.Join(dir, name)
	if _, err := os.Stat(initial); os.IsNotExist(err) {
		return initial
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%d%s", base, time.Now().UnixNano(), ext))
}

func decodeStringArg(args []json.RawMessage, idx int) (string, bool) {
	if idx < 0 || idx >= len(args) {
		return "", false
	}
	raw := strings.TrimSpace(string(args[idx]))
	if raw == "" || raw == "null" {
		return "", false
	}
	var s string
	if err := json.Unmarshal(args[idx], &s); err == nil {
		return s, true
	}
	return "", false
}

func decodeBoolArg(args []json.RawMessage, idx int, fallback bool) bool {
	if idx < 0 || idx >= len(args) {
		return fallback
	}
	var b bool
	if err := json.Unmarshal(args[idx], &b); err == nil {
		return b
	}
	var s string
	if err := json.Unmarshal(args[idx], &s); err == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true", "1":
			return true
		case "false", "0":
			return false
		}
	}
	return fallback
}

func decodeIntArg(args []json.RawMessage, idx int, fallback int) int {
	if v, ok := decodeIntArgStrict(args, idx); ok {
		return v
	}
	return fallback
}

func decodeIntArgStrict(args []json.RawMessage, idx int) (int, bool) {
	if idx < 0 || idx >= len(args) {
		return 0, false
	}
	raw := strings.TrimSpace(string(args[idx]))
	if raw == "" || raw == "null" {
		return 0, false
	}
	var n int
	if err := json.Unmarshal(args[idx], &n); err == nil {
		return n, true
	}
	var f float64
	if err := json.Unmarshal(args[idx], &f); err == nil {
		return int(f), true
	}
	var s string
	if err := json.Unmarshal(args[idx], &s); err == nil {
		trimmed := strings.TrimSpace(s)
		if parsed, err := strconv.Atoi(trimmed); err == nil {
			return parsed, true
		}
		if parsedF, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return int(parsedF), true
		}
	}
	return 0, false
}

func decodeFloatArgStrict(args []json.RawMessage, idx int) (float64, bool) {
	if idx < 0 || idx >= len(args) {
		return 0, false
	}
	raw := strings.TrimSpace(string(args[idx]))
	if raw == "" || raw == "null" {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(args[idx], &f); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, true
	}
	var s string
	if err := json.Unmarshal(args[idx], &s); err == nil {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			return parsed, true
		}
	}
	return 0, false
}

func decodeBoolArgStrict(args []json.RawMessage, idx int) (bool, bool) {
	if idx < 0 || idx >= len(args) {
		return false, false
	}
	raw := strings.TrimSpace(string(args[idx]))
	if raw == "" || raw == "null" {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(args[idx], &b); err == nil {
		return b, true
	}
	var s string
	if err := json.Unmarshal(args[idx], &s); err == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true", "1":
			return true, true
		case "false", "0":
			return false, true
		}
	}
	return false, false
}

func okVoid() contracts.BridgeResult {
	return contracts.BridgeResult{
		OK:         true,
		StatusCode: http.StatusOK,
		ReturnKind: "void",
	}
}

func okBool(v bool) contracts.BridgeResult {
	return contracts.BridgeResult{
		OK:         true,
		StatusCode: http.StatusOK,
		ReturnKind: "bool",
		Value:      v,
	}
}

func okString(v string) contracts.BridgeResult {
	return contracts.BridgeResult{
		OK:         true,
		StatusCode: http.StatusOK,
		ReturnKind: "string",
		Value:      v,
	}
}

func okJSON(v string) contracts.BridgeResult {
	return contracts.BridgeResult{
		OK:         true,
		StatusCode: http.StatusOK,
		ReturnKind: "json",
		Value:      v,
	}
}

// SetOpenCodeServices injects optional OpenCode engine downloader/switcher.
func (d *Dispatcher) SetOpenCodeServices(
	_ contracts.OpenCodeService,
	dl contracts.OpenCodeDownloaderService,
	sw contracts.OpenCodeSwitcher,
) {
	d.openCodeMu.Lock()
	d.openCodeDL = dl
	d.openCodeSwitch = sw
	d.openCodeMu.Unlock()
}

func (d *Dispatcher) getOpenCodeServices() (contracts.OpenCodeDownloaderService, contracts.OpenCodeSwitcher) {
	d.openCodeMu.RLock()
	dl := d.openCodeDL
	sw := d.openCodeSwitch
	d.openCodeMu.RUnlock()
	return dl, sw
}

func (d *Dispatcher) handleGetEngineStatus(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	dl, sw := d.getOpenCodeServices()
	payload := map[string]any{"ok": true}
	if sw != nil {
		payload["activeEngine"] = sw.ActiveEngine()
		if raw := sw.EngineStatusJSON(); raw != "" {
			var parsed map[string]any
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				for k, v := range parsed {
					payload[k] = v
				}
			}
		}
	}
	if dl != nil {
		payload["downloader"] = json.RawMessage(dl.StatusJSON())
	}
	raw, _ := json.Marshal(payload)
	return okJSON(string(raw))
}

func (d *Dispatcher) handleSwitchEngine(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	engineID, _ := decodeStringArg(args, 1)
	_, sw := d.getOpenCodeServices()
	if sw == nil {
		return okBool(false)
	}
	return okBool(sw.SwitchEngine(engineID) == nil)
}

func (d *Dispatcher) handleInstallOpenCodeBinary(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	customURL, _ := decodeStringArg(args, 1)
	sha, _ := decodeStringArg(args, 2)
	dl, _ := d.getOpenCodeServices()
	if dl == nil {
		return okBool(false)
	}
	return okBool(dl.StartAsync(customURL, sha))
}

func (d *Dispatcher) handleCancelOpenCodeInstall(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	dl, _ := d.getOpenCodeServices()
	if dl == nil {
		return okBool(false)
	}
	dl.Cancel()
	return okBool(true)
}

func (d *Dispatcher) handleImportOpenCodeBinary(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	srcPath, _ := decodeStringArg(args, 1)
	dl, _ := d.getOpenCodeServices()
	if dl == nil {
		return okBool(false)
	}
	_, err := dl.ImportLocal(srcPath)
	return okBool(err == nil)
}

func (d *Dispatcher) handleSyncOpenCodeConfig(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	dl, _ := d.getOpenCodeServices()
	if dl == nil {
		return okBool(false)
	}
	raw := dl.SyncConfigJSON()
	var res struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal([]byte(raw), &res)
	return okBool(res.OK)
}

// ---------------------------------------------------------------------------
// Persistent Client Storage (port-independent UI & mode preset state)
// ---------------------------------------------------------------------------

func (d *Dispatcher) clientStorageFilePath() string {
	if d.paths == nil || strings.TrimSpace(d.paths.ConfigDir) == "" {
		return ""
	}
	return filepath.Join(d.paths.ConfigDir, "client-storage.json")
}

func (d *Dispatcher) loadClientStorageLocked() {
	if d.clientStorageLoaded {
		return
	}
	d.clientStorageLoaded = true
	if d.clientStorage == nil {
		d.clientStorage = make(map[string]string)
	}
	path := d.clientStorageFilePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var parsed map[string]string
	if json.Unmarshal(raw, &parsed) == nil && parsed != nil {
		d.clientStorage = parsed
	}
}

func (d *Dispatcher) persistClientStorageLocked() error {
	path := d.clientStorageFilePath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(d.clientStorage, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteSecretFileAtomic(path, raw)
}

func (d *Dispatcher) handleGetClientStorageItems(_ context.Context, _ []json.RawMessage) contracts.BridgeResult {
	d.clientStorageMu.Lock()
	d.loadClientStorageLocked()
	out := make(map[string]string, len(d.clientStorage))
	for k, v := range d.clientStorage {
		out[k] = v
	}
	d.clientStorageMu.Unlock()

	raw, err := json.Marshal(out)
	if err != nil {
		return okJSON("{}")
	}
	return okJSON(string(raw))
}

func (d *Dispatcher) handleUpdateClientStorageItems(_ context.Context, args []json.RawMessage) contracts.BridgeResult {
	deltaRaw, ok := decodeStringArg(args, 1)
	if !ok || strings.TrimSpace(deltaRaw) == "" || len(deltaRaw) > maxClientStorageDeltaChars {
		return okBool(false)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(deltaRaw), &obj); err != nil || obj == nil {
		return okBool(false)
	}

	d.clientStorageMu.Lock()
	defer d.clientStorageMu.Unlock()
	d.loadClientStorageLocked()

	count := 0
	for k, v := range obj {
		if count >= maxClientStorageBatchKeys {
			break
		}
		if k == "" || len(k) > maxClientStorageKeyChars {
			continue
		}
		trimmed := strings.TrimSpace(string(v))
		if trimmed == "null" {
			delete(d.clientStorage, k)
		} else {
			var strVal string
			if err := json.Unmarshal(v, &strVal); err != nil {
				continue
			}
			d.clientStorage[k] = strVal
		}
		count++
	}
	if err := d.persistClientStorageLocked(); err != nil {
		return okBool(false)
	}
	return okBool(true)
}

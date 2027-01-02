// Package contracts defines the shared Go interfaces and DTOs decoupling
// Paragrav Desktop's subsystems (gateway, core, localai, catalogue, bridge,
// workbench, win32) so they can be developed, tested, and wired independently.
package contracts

import (
	"context"
	"encoding/json"
	"net/http"
)

// CoreMode indicates whether Paragrav Desktop is backed by a real Windows
// language_server binary or running in standalone BYOK / Local AI fallback mode.
type CoreMode string

const (
	CoreModeReal       CoreMode = "real"
	CoreModeStandalone CoreMode = "standalone"
)

// CoreStatus describes the live state of the language_server supervisor.
type CoreStatus struct {
	Mode                CoreMode `json:"mode"`
	Running             bool     `json:"running"`
	Ready               bool     `json:"ready"`
	BinaryPath          string   `json:"binaryPath,omitempty"`
	BinaryVersion       string   `json:"binaryVersion,omitempty"`
	HTTPSPort           int      `json:"httpsPort"`
	HTTPPort            int      `json:"httpPort,omitempty"`
	BackendBaseURL      string   `json:"backendBaseUrl,omitempty"`
	PID                 int      `json:"pid,omitempty"`
	LastError           string   `json:"lastError,omitempty"`
	GatewayMode         bool     `json:"gatewayMode,omitempty"`
	GatewayWireProtocol string   `json:"gatewayWireProtocol,omitempty"`
	Restarting          bool     `json:"restarting,omitempty"`
	RecoveryExhausted   bool     `json:"recoveryExhausted,omitempty"`
	RestartAttempt      int      `json:"restartAttempt,omitempty"`
}

// LogEntry represents a structured log line exposed via /gateway/logs.
type LogEntry struct {
	TimestampMs int64  `json:"timestamp"`
	Source      string `json:"source"`
	Level       string `json:"level"`
	Message     string `json:"message"`
}

// ExecRequest is the payload for POST /gateway {"command":"exec","payload":...}.
type ExecRequest struct {
	Cmd       string `json:"cmd"`
	Shell     string `json:"shell,omitempty"` // "powershell" (default) | "cmd"
	Cwd       string `json:"cwd,omitempty"`
	Source    string `json:"source,omitempty"`
	TimeoutMs int64  `json:"timeout_ms,omitempty"`
}

// CommandRecord mirrors Android CommandRecord JSON for /gateway/commands.
type CommandRecord struct {
	OK         bool   `json:"ok"`
	ID         string `json:"id"`
	Timestamp  int64  `json:"timestamp"`
	Cmd        string `json:"cmd"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Status     string `json:"status"` // SUCCESS | FAILED | TIMEOUT | ERROR
	Source     string `json:"source"`
}

// SystemInfoSnapshot holds native host telemetry for /gateway system_info and Local AI.
type SystemInfoSnapshot struct {
	OK            bool   `json:"ok"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Battery       int    `json:"battery"`
	Charging      bool   `json:"charging"`
	Network       string `json:"network"`
	StorageFreeMB int64  `json:"storage_free_mb"`
	MemoryFreeMB  int64  `json:"memory_free_mb"`
	TotalRAMMB    int64  `json:"total_ram_mb"`
	AvailRAMMB    int64  `json:"avail_ram_mb"`
	CPUCores      int    `json:"cpu_cores"`
}

// LocalModelSummary is a lightweight model descriptor synced from LocalAIService
// into GatewayService's local-huggingface BYOK profile.
type LocalModelSummary struct {
	ModelID          string `json:"modelId"`
	DisplayName      string `json:"displayName"`
	SupportsThinking bool   `json:"supportsThinking"`
	SupportsImages   bool   `json:"supportsImages,omitempty"`
	MaxTokens        int    `json:"maxTokens"`
	MaxOutputTokens  int    `json:"maxOutputTokens"`
	Enabled          bool   `json:"enabled"`
}

// BridgeEvent represents an asynchronous native-to-JS callback delivered over
// SSE (/__paragrav_events) and/or WebView2 EvalJS.
//
// Canonical Callback names expected by web/src/**:
//   - "__onDirectoryPicked" (path string)
//   - "__agOnSystemThemeChanged" ()
//   - "__onAgAiProfileTestResult" (requestId string, resultObj any)
//   - "__onAgAiProfileSwitched" (eventObj any)
//   - "__onAgLocalLlmEvent" (eventObj any)
//   - "__onAgLocalLlmSearchResult" (requestId string, resultObj any)
//   - "__onAgLocalLlmFilesResult" (requestId string, resultObj any)
//   - "__onAgLocalLlmScanResult" (requestId string, resultObj any)
//   - "__onAgCatalogueEvent" (eventObj any)
//   - "__onAgRemoteInstancesResult" (requestId string, dataObj any)
//   - "__onAgRemoteConnectResult" (resultObj any)
//   - "__onAgWorkspaceState" (stateObj any)
//   - "__onAgVoiceEvent" (eventObj any)
//   - "__onAgNotificationClick" (cascadeId string)
//   - "__onAgNotificationPermissionResult" (granted bool)
//   - "__onAgWindowStateChanged" (stateObj WindowState)
//   - "__agDesktopShortcut" (action string)
type BridgeEvent struct {
	EventID  uint64 `json:"eventId,omitempty"`
	Callback string `json:"callback"`
	Args     []any  `json:"args,omitempty"`
}

// BridgeResult is the wire response for synchronous /__paragrav_bridge/<method> calls.
// ReturnKind is one of "void", "bool", "string", "json".
type BridgeResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"-"` // HTTP status (200, 401, 403, 404)
	ReturnKind string `json:"returnKind"`
	Value      any    `json:"value,omitempty"`
	Error      string `json:"error,omitempty"`
}

// EventPublisher fans out native-to-JS BridgeEvents to connected workbench
// clients (SSE and/or WebView2 EvalJS).
type EventPublisher interface {
	Publish(ev BridgeEvent)
	Subscribe() (ch <-chan BridgeEvent, unsubscribe func())
}

// WindowState captures the live Windows desktop chrome, fullscreen, zoom, and
// tray state synchronized between the native Win32 host and the frontend UI.
type WindowState struct {
	Maximized      bool    `json:"maximized"`
	Fullscreen     bool    `json:"fullscreen"`
	ZoomFactor     float64 `json:"zoomFactor"`
	NativeTitlebar bool    `json:"nativeTitlebar"`
	MinimizeToTray bool    `json:"minimizeToTray"`
}

// WindowController exposes native Windows 11 desktop window chrome, zoom,
// fullscreen, and DevTools controls without breaking existing Win32Host mocks.
type WindowController interface {
	StartWindowDrag()
	MinimizeWindow()
	ToggleMaximizeWindow() bool
	CloseWindow()
	IsMaximized() bool
	ToggleFullscreen() bool
	IsFullscreen() bool
	GetZoomFactor() float64
	SetZoomFactor(factor float64) float64
	OpenDevTools() error
	GetWindowState() WindowState
}

// NotificationRecord captures a desktop notification dispatched via Win32Host
// for structured logging, diagnostics, and automated verification.
type NotificationRecord struct {
	Tag         string `json:"tag"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Silent      bool   `json:"silent"`
	TimestampMs int64  `json:"timestampMs"`
}

// NotificationHistory is an optional interface implemented by Win32Host
// implementations to inspect recently dispatched desktop notifications.
type NotificationHistory interface {
	RecentNotifications(limit int) []NotificationRecord
	LastNotification() *NotificationRecord
}

// Win32Host abstracts native Windows OS & WebView2 window integration so all
// backend packages remain unit-testable in headless mode.
type Win32Host interface {
	GetSystemTheme() string
	SetTitleBarTheme(dark bool)
	SetKeepScreenOn(enabled bool) error
	ReadClipboard() (string, error)
	WriteClipboard(text string) error
	OpenExternalURL(rawURL string) error
	OpenLocalFile(absPath string) error
	PickDirectory(title, initialDir string) (string, error)
	PickModelFile(title, initialDir string) (string, error)
	ShowNotification(tag, title, body string, silent bool) error
	CancelNotification(tag string) error
	IsForeground() bool
	EvalJS(script string) error
	SystemInfo(storagePath string) SystemInfoSnapshot
}

// CoreSupervisor manages the optional Windows language_server.exe child process
// on port 45257 (with clean standalone fallback when absent or --no-core).
type CoreSupervisor interface {
	Start(ctx context.Context) error
	Stop() error
	Restart(ctx context.Context) error
	IsRunning() bool
	IsReady() bool
	Mode() CoreMode
	Status() CoreStatus
	HTTPSPort() int
	HTTPPort() int
	BackendBaseURL() string
	RecentLogs(tail int) []LogEntry
}

// GatewayService owns port 45260: System Gateway commands, SSRF-checked
// CONNECT/HTTP proxy, embedded Hybrid CloudCode /cloudcode/* proxy, and
// pure-BYOK /v1/* + /v1beta/* inference router.
type GatewayService interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	IsReady() bool
	Port() int
	GatewayToken() string

	GetAIConfig() map[string]any
	GetAIConfigJSON() string
	SaveAIConfigJSON(rawJSON string) (bool, error)
	GetAIProfileHealthJSON() string
	ResetAIProfileHealth(profileID string)
	GetAITelemetryJSON(queryJSON string) string
	ResetAITelemetry()
	FetchAIModelsJSON(ctx context.Context, providerID, baseURL, apiKey, wireProtocol string) string
	TestAIProfileJSON(ctx context.Context, profileID, providerID, baseURL, apiKey, wireProtocol string) string
	SyncLocalAIProfile(localBaseURL string, models []LocalModelSummary) error

	RecentLogs(tail int) []LogEntry
	RecentCommands(limit int) []CommandRecord
	GetCommandByID(id string) (*CommandRecord, bool)
	ExecCommand(ctx context.Context, req ExecRequest) CommandRecord
}

// LocalAIService owns port 45272: Ollama & llama-server.exe discovery/supervision,
// .gguf model scanning/import, and Hugging Face catalog search & download.
type LocalAIService interface {
	GetStateJSON(ctx context.Context) string
	SearchHuggingFace(ctx context.Context, query, format string) string
	ListHuggingFaceRepoFiles(ctx context.Context, repoID string) string
	ScanLocalModels(ctx context.Context) string
	ImportLocalModelPath(filePath string) string
	DownloadModelAsync(ctx context.Context, specJSON string)
	CancelDownload(modelID string) bool
	DeleteModelAsync(modelID string) string
	StartServerAsync(ctx context.Context, modelID, runtimeMode string, ctxOverride int) string
	StopServerAsync() string
	Stop() error
	SaveSettingsJSON(settingsJSON string) string
	InstallRuntimeAsync(ctx context.Context, backend string)
	IsServerRunning() bool
	ActivePort() int
}

// CatalogueService owns ~/.gemini/config/{skills,plugins,mcp_config.json}
// management with secret redaction and safe Windows command/path validation.
type CatalogueService interface {
	ListInstalledJSON() string
	InstallItemAsync(ctx context.Context, itemJSON string) string
	UninstallItem(id string, isPlugin bool) string
	InstallLocalPlugin(uid, name, description string) string
	RemoveLocalPlugin(uid string) string
}

// BridgeDispatcher executes all 86 window.Android.* bridge calls with
// constant-time token gating and provides injected boot config/theme metadata.
type BridgeDispatcher interface {
	Dispatch(ctx context.Context, method string, args []json.RawMessage, headerToken string) BridgeResult
	BridgeToken() string
	GetEngineConfigJSON(workbenchBaseURL string, workbenchPort int) string
	GetEndpointsJSON(workbenchBaseURL string, workbenchPort int) string
	GetThemeMode() string
	GetResolvedTheme() string
	GetSystemTheme() string
	IsKeepScreenOn() bool
	IsDesktopMode() bool
	NotifySystemThemeChanged()
}

// RemoteHostState describes the live status of Paragrav Desktop's opt-in LAN
// Remote Control Host (QR pairing server for mobile Paragrav / remote browsers).
type RemoteHostState struct {
	Enabled          bool     `json:"enabled"`
	Port             int      `json:"port"`
	LANIPs           []string `json:"lanIps"`
	PrimaryURL       string   `json:"primaryUrl,omitempty"`
	Token            string   `json:"token,omitempty"`
	ConnectedClients int      `json:"connectedClients"`
	Error            string   `json:"error,omitempty"`
}

// RemoteHostService manages Paragrav Desktop's opt-in LAN Remote Control Host,
// exposing a token-gated reverse proxy + WebSocket tunnel to the local Workbench.
type RemoteHostService interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	RotateToken() (RemoteHostState, error)
	State() RemoteHostState
	StatusJSON() string
	SetWorkbenchBaseURL(url string)
}

// RemoteTunnelService manages an opt-in HTTPS Quick Tunnel (cloudflared) and
// read-only Tailscale Serve auto-detection for Paragrav Desktop's Direct Remote Host.
type RemoteTunnelService interface {
	StatusJSON(ctx context.Context) string
	DetectJSON(ctx context.Context) string
	StartJSON(ctx context.Context) string
	StopJSON() string
	Stop()
}

// WorkbenchService owns the HTTP front-door (default http://127.0.0.1:45259)
// serving web/ with boot injection, ConnectRPC + WebSocket proxying,
// SidecarAuthProxy, /__paragrav_bridge/*, /__paragrav_events, and standalone fallback.
type WorkbenchService interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Port() int
	BaseURL() string
	StartURL() string
	Handler() http.Handler
}

// UpdaterService manages Paragrav Desktop's built-in GitHub Releases
// auto-update checks, SHA-256-verified downloads, and safe staging/application.
type UpdaterService interface {
	StatusJSON() string
	CheckJSON(ctx context.Context) string
	UpdatePrefsJSON(patchJSON string) string
	DownloadJSON(ctx context.Context) string
	ApplyJSON(ctx context.Context) string
	OpenUpdateFolder() error
	OpenReleasePage(kind string) error
}

// CoreDownloaderService manages the 1-click download, SHA-512 verification, and
// safe extraction of the official Windows language_server.exe core binary.
type CoreDownloaderService interface {
	StatusJSON() string
	StartJSON() string
	CancelJSON() string
}

// OpenCodeService manages the optional OpenCode Windows engine (`opencode.exe`).
type OpenCodeService interface {
	Port() int
	BaseURL() string
	AuthHeader() string
	Start(ctx context.Context) error
	Stop()
	Restart(ctx context.Context) error
	StatusJSON() string
}

// OpenCodeDownloaderService manages downloading/importing opencode.exe and syncing opencode.json.
type OpenCodeDownloaderService interface {
	StatusJSON() string
	StartAsync(customURL, expectedSHA string) bool
	CheckUpdateAsync() bool
	Cancel()
	ImportLocal(srcPath string) (string, error)
	SyncConfigJSON() string
	Uninstall() error
}

// OpenCodeSwitcher coordinates mutually exclusive Antigravity ↔ OpenCode engine switches.
type OpenCodeSwitcher interface {
	SwitchEngine(engineID string) error
	ActiveEngine() string
	EngineStatusJSON() string
	// OpenCode returns the live supervisor, or nil when OpenCode is not running.
	OpenCode() OpenCodeService
}

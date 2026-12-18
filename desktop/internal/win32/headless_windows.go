//go:build windows

package win32

import (
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// Compile-time checks that *HeadlessHost satisfies contracts.Win32Host,
// contracts.WindowController, and contracts.NotificationHistory.
var (
	_ contracts.Win32Host           = (*HeadlessHost)(nil)
	_ contracts.WindowController    = (*HeadlessHost)(nil)
	_ contracts.NotificationHistory = (*HeadlessHost)(nil)
)

// HeadlessNotification records a notification issued in headless/test mode.
type HeadlessNotification struct {
	Tag    string
	Title  string
	Body   string
	Silent bool
}

// HeadlessOptions configures HeadlessHost for --headless mode and automated tests.
type HeadlessOptions struct {
	DownloadDir     string
	StoragePath     string
	SystemTheme     string // Optional override ("dark" or "light"); defaults to live ReadSystemTheme()
	PickDirResult   string // Optional return value for PickDirectory
	PickModelResult string // Optional return value for PickModelFile
	DisableOSCalls  bool   // When true, SetKeepScreenOn / OpenExternalURL / OpenLocalFile record without calling Win32
	InitialDark     bool
	NativeTitlebar      bool
	MinimizeToTray      bool
	ZoomFactor          float64
	OnNotificationShown func(rec contracts.NotificationRecord)
	OnNotificationClick func(tag string)
}

// HeadlessHost implements contracts.Win32Host and contracts.WindowController
// without creating a Win32 HWND or WebView2 instance. Used for `--headless` CLI
// runs and deterministic unit tests.
type HeadlessHost struct {
	opts HeadlessOptions

	mu             sync.Mutex
	darkTheme      bool
	keepScreenOn   bool
	foreground     bool
	maximized      bool
	fullscreen     bool
	minimizeToTray bool
	zoomFactor     float64
	dragCount      int
	minimizeCount  int
	closeCount     int
	devToolsCount  int
	clipboard      string
	evalScripts    []string
	openedURLs     []string
	openedFiles    []string
	notifications  map[string]HeadlessNotification
	activeNotifTag string
	notifHistory   []contracts.NotificationRecord
}

// NewHeadlessHost returns a HeadlessHost ready for use.
func NewHeadlessHost(opts HeadlessOptions) *HeadlessHost {
	return &HeadlessHost{
		opts:           opts,
		darkTheme:      opts.InitialDark,
		foreground:     true,
		minimizeToTray: opts.MinimizeToTray,
		zoomFactor:     config.ClampZoomFactor(opts.ZoomFactor),
		notifications:  make(map[string]HeadlessNotification),
	}
}

// --- contracts.WindowController implementation ---

func (h *HeadlessHost) StartWindowDrag() {
	h.mu.Lock()
	h.dragCount++
	h.mu.Unlock()
}

func (h *HeadlessHost) MinimizeWindow() {
	h.mu.Lock()
	h.minimizeCount++
	h.mu.Unlock()
}

func (h *HeadlessHost) ToggleMaximizeWindow() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.maximized = !h.maximized
	return h.maximized
}

func (h *HeadlessHost) CloseWindow() {
	h.mu.Lock()
	h.closeCount++
	h.mu.Unlock()
}

func (h *HeadlessHost) IsMaximized() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.maximized
}

func (h *HeadlessHost) ToggleFullscreen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fullscreen = !h.fullscreen
	return h.fullscreen
}

func (h *HeadlessHost) IsFullscreen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fullscreen
}

func (h *HeadlessHost) GetZoomFactor() float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.zoomFactor
}

func (h *HeadlessHost) SetZoomFactor(factor float64) float64 {
	clamped := config.ClampZoomFactor(math.Round(factor*100) / 100)
	h.mu.Lock()
	h.zoomFactor = clamped
	h.mu.Unlock()
	return clamped
}

func (h *HeadlessHost) OpenDevTools() error {
	h.mu.Lock()
	h.devToolsCount++
	h.mu.Unlock()
	return nil
}

func (h *HeadlessHost) GetWindowState() contracts.WindowState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return contracts.WindowState{
		Maximized:      h.maximized,
		Fullscreen:     h.fullscreen,
		ZoomFactor:     h.zoomFactor,
		NativeTitlebar: h.opts.NativeTitlebar,
		MinimizeToTray: h.minimizeToTray,
	}
}

// --- contracts.Win32Host implementation ---

func (h *HeadlessHost) GetSystemTheme() string {
	if h.opts.SystemTheme != "" {
		return h.opts.SystemTheme
	}
	return ReadSystemTheme()
}

func (h *HeadlessHost) SetTitleBarTheme(dark bool) {
	h.mu.Lock()
	h.darkTheme = dark
	h.mu.Unlock()
}

func (h *HeadlessHost) SetKeepScreenOn(enabled bool) error {
	h.mu.Lock()
	h.keepScreenOn = enabled
	disableOS := h.opts.DisableOSCalls
	h.mu.Unlock()
	if disableOS {
		return nil
	}
	return SetKeepScreenOn(enabled)
}

func (h *HeadlessHost) ReadClipboard() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clipboard, nil
}

func (h *HeadlessHost) WriteClipboard(text string) error {
	h.mu.Lock()
	h.clipboard = clampClipboardText(text)
	h.mu.Unlock()
	return nil
}

func (h *HeadlessHost) OpenExternalURL(rawURL string) error {
	cleanURL, err := SanitizeExternalURL(rawURL)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.openedURLs = append(h.openedURLs, cleanURL)
	disableOS := h.opts.DisableOSCalls
	h.mu.Unlock()
	if disableOS {
		return nil
	}
	return OpenExternalURL(cleanURL)
}

func (h *HeadlessHost) OpenLocalFile(absPath string) error {
	cleanPath, err := NormalizeLocalFilePath(absPath)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.openedFiles = append(h.openedFiles, cleanPath)
	disableOS := h.opts.DisableOSCalls
	h.mu.Unlock()
	if disableOS {
		return nil
	}
	return OpenLocalFile(cleanPath)
}

func (h *HeadlessHost) PickDirectory(_, _ string) (string, error) {
	return h.opts.PickDirResult, nil
}

func (h *HeadlessHost) PickModelFile(_, _ string) (string, error) {
	return h.opts.PickModelResult, nil
}

func (h *HeadlessHost) ShowNotification(tag, title, body string, silent bool) error {
	cleanTag := strings.TrimSpace(tag)
	normTitle, normBody := normalizeNotificationText(title, body, "Paragrav")
	rec := contracts.NotificationRecord{
		Tag:         cleanTag,
		Title:       normTitle,
		Body:        normBody,
		Silent:      silent,
		TimestampMs: time.Now().UnixMilli(),
	}
	h.mu.Lock()
	h.notifications[cleanTag] = HeadlessNotification{
		Tag:    cleanTag,
		Title:  normTitle,
		Body:   normBody,
		Silent: silent,
	}
	h.activeNotifTag = cleanTag
	h.notifHistory = append(h.notifHistory, rec)
	if len(h.notifHistory) > maxNotificationHistory {
		h.notifHistory = append([]contracts.NotificationRecord(nil), h.notifHistory[len(h.notifHistory)-maxNotificationHistory:]...)
	}
	cb := h.opts.OnNotificationShown
	h.mu.Unlock()
	if cb != nil {
		cb(rec)
	}
	return nil
}

func (h *HeadlessHost) CancelNotification(tag string) error {
	cleanTag := strings.TrimSpace(tag)
	h.mu.Lock()
	delete(h.notifications, cleanTag)
	if cleanTag == "" || h.activeNotifTag == cleanTag {
		h.activeNotifTag = ""
	}
	h.mu.Unlock()
	return nil
}

// RecentNotifications returns up to limit recent notifications (oldest first; all if limit <= 0).
func (h *HeadlessHost) RecentNotifications(limit int) []contracts.NotificationRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := len(h.notifHistory)
	if n == 0 {
		return nil
	}
	start := 0
	if limit > 0 && limit < n {
		start = n - limit
	}
	out := make([]contracts.NotificationRecord, n-start)
	copy(out, h.notifHistory[start:])
	return out
}

// LastNotification returns a copy of the most recently dispatched notification, or nil.
func (h *HeadlessHost) LastNotification() *contracts.NotificationRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.notifHistory) == 0 {
		return nil
	}
	cp := h.notifHistory[len(h.notifHistory)-1]
	return &cp
}

// TriggerNotificationClick invokes OnNotificationClick for tag (or the latest active tag if empty).
func (h *HeadlessHost) TriggerNotificationClick(tag string) {
	h.mu.Lock()
	resolved := strings.TrimSpace(tag)
	if resolved == "" {
		resolved = h.activeNotifTag
	}
	cb := h.opts.OnNotificationClick
	h.mu.Unlock()
	if cb != nil {
		cb(resolved)
	}
}

func (h *HeadlessHost) IsForeground() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.foreground
}

func (h *HeadlessHost) EvalJS(script string) error {
	h.mu.Lock()
	h.evalScripts = append(h.evalScripts, script)
	h.mu.Unlock()
	return nil
}

func (h *HeadlessHost) SystemInfo(storagePath string) contracts.SystemInfoSnapshot {
	if storagePath == "" {
		storagePath = h.opts.StoragePath
	}
	return ReadSystemInfo(storagePath)
}

// SaveBlob decodes and saves a base64 download into DownloadDir (or %USERPROFILE%\Downloads).
func (h *HeadlessHost) SaveBlob(base64Data, filename, mimeType string) (string, error) {
	return SaveBlob(base64Data, filename, mimeType, h.opts.DownloadDir)
}

// CaptureWindowPNG reports that screenshot capture requires a visible Win32 window.
func (h *HeadlessHost) CaptureWindowPNG(_ string) error {
	return errors.New("win32: CaptureWindowPNG is unavailable in headless mode")
}

// Convenience aliases matching alternate method names.
func (h *HeadlessHost) SetTitlebarTheme(dark bool)                                { h.SetTitleBarTheme(dark) }
func (h *HeadlessHost) CopyToClipboard(text string) error                         { return h.WriteClipboard(text) }
func (h *HeadlessHost) OpenURL(rawURL string) error                               { return h.OpenExternalURL(rawURL) }
func (h *HeadlessHost) OpenFolderDialog(title, initialDir string) (string, error) { return h.PickDirectory(title, initialDir) }
func (h *HeadlessHost) OpenFileDialog(title, initialDir string) (string, error)   { return h.PickModelFile(title, initialDir) }
func (h *HeadlessHost) ExecuteScript(script string) error                         { return h.EvalJS(script) }

// --- Test inspection helpers ---

func (h *HeadlessHost) IsDarkTheme() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.darkTheme
}

func (h *HeadlessHost) IsKeepScreenOn() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.keepScreenOn
}

func (h *HeadlessHost) SetForeground(v bool) {
	h.mu.Lock()
	h.foreground = v
	h.mu.Unlock()
}

func (h *HeadlessHost) SetMinimizeToTray(v bool) {
	h.mu.Lock()
	h.minimizeToTray = v
	h.mu.Unlock()
}

func (h *HeadlessHost) RecordedScripts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.evalScripts))
	copy(out, h.evalScripts)
	return out
}

func (h *HeadlessHost) RecordedURLs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.openedURLs))
	copy(out, h.openedURLs)
	return out
}

func (h *HeadlessHost) ActiveNotifications() map[string]HeadlessNotification {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]HeadlessNotification, len(h.notifications))
	for k, v := range h.notifications {
		out[k] = v
	}
	return out
}

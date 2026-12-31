//go:build windows

package win32

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// Compile-time checks that *Host satisfies contracts.Win32Host,
// contracts.WindowController, and contracts.NotificationHistory.
var (
	_ contracts.Win32Host           = (*Host)(nil)
	_ contracts.WindowController    = (*Host)(nil)
	_ contracts.NotificationHistory = (*Host)(nil)
)

var (
	// ErrHostClosed is returned when a UI action is requested after the window closed.
	ErrHostClosed = errors.New("win32: desktop window is closed")
)

const (
	windowClassName              = "ParagravDesktopWindowClass"
	vtblICoreWebView2CtrlClose   = 24
	defaultWindowWidth           = config.DefaultWindowWidth
	defaultWindowHeight          = config.DefaultWindowHeight
	defaultMinWindowWidth        = config.MinWindowWidth
	defaultMinWindowHeight       = config.MinWindowHeight
	trayIconUID           uint32 = 1
	topResizeStripDIP            = 4
	maxPendingScripts            = 256
	maxCrashReloadsPerMinute     = 3
)

// WindowBounds captures normal restored window geometry plus maximized state.
type WindowBounds struct {
	X         int
	Y         int
	Width     int
	Height    int
	HasPos    bool
	Maximized bool
}

// WindowOptions configures the native Windows 11 WebView2 host window.
type WindowOptions struct {
	Title                string
	X                    int
	Y                    int
	HasPos               bool
	Width                int
	Height               int
	MinWidth             int
	MinHeight            int
	Maximized            bool
	NoActivate           bool
	DarkTheme            bool
	NativeTitlebar       bool // false (default) = Option A unified Win11 chrome; true = Option B native caption
	MinimizeToTray       bool
	DisableTray          bool // true in automated screenshot/test runs
	ZoomFactor           float64
	IconBytes            []byte
	UserDataDir          string
	WorkbenchPort        int
	StartURL             string
	InitialHTML          string // optional instant startup splash HTML loaded via NavigateToString
	DebugDevTools        bool
	DownloadDir          string
	StoragePath          string
	SingleInstance       *SingleInstance
	Events               contracts.EventPublisher
	OnThemeChanged       func(theme string)
	OnWindowStateChanged func(state contracts.WindowState)
	OnShortcut           func(action string)
	OnQueryTrayState     func() TrayState
	OnTrayAction         func(action string)
	OnNotificationClick  func(tag string)
	OnNotificationShown  func(rec contracts.NotificationRecord)
	OnReady              func(h *Host)
	OnNavCompleted       func(h *Host)
	OnGeometryChange     func(bounds WindowBounds)
	OnBoundsChange       func(width, height int, maximized bool)
	OnClose              func()
}

// Host owns the native Win32 top-level window, WebView2 Chromium controller,
// Option A/B Win11 DWM chrome, system theme watcher, persistent tray,
// keyboard accelerators, navigation guards, and thread-safe UI marshaling.
type Host struct {
	opts WindowOptions

	hwnd           atomic.Uintptr
	darkTheme      atomic.Bool
	foreground     atomic.Bool
	maximized      atomic.Bool
	fullscreen     atomic.Bool
	minimizeToTray atomic.Bool
	chromiumReady  atomic.Bool
	navGuardsReady atomic.Bool
	closing        atomic.Bool
	forceQuit      atomic.Bool
	closed         atomic.Bool
	trayAdded      atomic.Bool
	dialogActive   atomic.Bool
	zoomBits       atomic.Uint64
	workbenchPort  atomic.Int64

	chromium  *edge.Chromium
	navGuards *navGuards
	wvPadding edge.Rect

	hIconBig   uintptr
	hIconSmall uintptr
	darkBrush  uintptr
	lightBrush uintptr

	// Saved style & placement for borderless F11 fullscreen restore (UI thread only).
	savedStyle     uintptr
	savedPlacement windowPlacement

	uiMu           sync.Mutex
	uiQueue        []func()
	pendingScripts []string

	notifMu        sync.Mutex
	activeNotifTag string
	notifHistory   []contracts.NotificationRecord

	crashMu      sync.Mutex
	crashReloads []time.Time

	zoomEmitMu    sync.Mutex
	zoomEmitTimer *time.Timer

	closeOnce sync.Once
	doneCh    chan struct{}
}

var (
	classRegOnce      sync.Once
	classRegErr       error
	wndProcCB         uintptr
	taskbarCreatedMsg uint32
	hostsMu           sync.RWMutex
	hostsByHWND       = make(map[uintptr]*Host)
	creatingMu        sync.Mutex
	creatingHost      atomic.Pointer[Host]
)

// NewHost constructs a native Windows 11 WebView2 Host configured with opts.
// Call Run() on the main goroutine to create the HWND, embed WebView2, and
// enter the Win32 message loop.
func NewHost(opts WindowOptions) (*Host, error) {
	if strings.TrimSpace(opts.Title) == "" {
		opts.Title = "Paragrav"
	}
	if opts.Width <= 0 {
		opts.Width = defaultWindowWidth
	}
	if opts.Height <= 0 {
		opts.Height = defaultWindowHeight
	}
	if opts.MinWidth <= 0 {
		opts.MinWidth = defaultMinWindowWidth
	}
	if opts.MinHeight <= 0 {
		opts.MinHeight = defaultMinWindowHeight
	}
	opts.ZoomFactor = config.ClampZoomFactor(opts.ZoomFactor)

	h := &Host{
		opts:   opts,
		doneCh: make(chan struct{}),
	}
	h.darkTheme.Store(opts.DarkTheme)
	h.maximized.Store(opts.Maximized)
	h.minimizeToTray.Store(opts.MinimizeToTray)
	h.zoomBits.Store(math.Float64bits(opts.ZoomFactor))
	h.workbenchPort.Store(int64(opts.WorkbenchPort))
	return h, nil
}

// ClampWindowRectToMonitor clamps desired physical window bounds (x, y, w, h)
// onto the nearest visible monitor's work area so unplugged monitors or large
// saved dimensions never push the window off-screen.
func ClampWindowRectToMonitor(x, y, w, h int, hasPos bool, minW, minH int) (int, int, int, int) {
	if minW <= 0 {
		minW = 320
	}
	if minH <= 0 {
		minH = 240
	}
	if w < minW {
		w = minW
	}
	if h < minH {
		h = minH
	}

	probeRect := winRect{
		Left:   int32(x),
		Top:    int32(y),
		Right:  int32(x + w),
		Bottom: int32(y + h),
	}
	if !hasPos {
		probeRect = winRect{Left: 0, Top: 0, Right: int32(w), Bottom: int32(h)}
	}

	work := getMonitorWorkRect(probeRect)
	workW := int(work.Right - work.Left)
	workH := int(work.Bottom - work.Top)
	if workW > 0 && w > workW {
		w = workW
	}
	if workH > 0 && h > workH {
		h = workH
	}

	if !hasPos {
		x = int(work.Left) + (workW-w)/2
		y = int(work.Top) + (workH-h)/2
	} else {
		// Keep restored window fully inside the target monitor's work area so
		// top-right window controls and bottom status bar are never pushed off-screen
		// after unplugging a display or changing display scaling.
		maxX := int(work.Right) - w
		if maxX < int(work.Left) {
			maxX = int(work.Left)
		}
		if x < int(work.Left) {
			x = int(work.Left)
		} else if x > maxX {
			x = maxX
		}
		maxY := int(work.Bottom) - h
		if maxY < int(work.Top) {
			maxY = int(work.Top)
		}
		if y < int(work.Top) {
			y = int(work.Top)
		} else if y > maxY {
			y = maxY
		}
	}

	if x < int(work.Left) {
		x = int(work.Left)
	}
	if y < int(work.Top) {
		y = int(work.Top)
	}
	return x, y, w, h
}

func getMonitorWorkRect(probe winRect) winRect {
	if procMonitorFromRect.Find() == nil && procGetMonitorInfoW.Find() == nil {
		hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&probe)), monitorDefaultToNearest)
		if hMon != 0 {
			var mi monitorInfo
			mi.CbSize = uint32(unsafe.Sizeof(mi))
			if r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
				if mi.RcWork.Right > mi.RcWork.Left && mi.RcWork.Bottom > mi.RcWork.Top {
					return mi.RcWork
				}
			}
		}
	}
	screenW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if screenW == 0 {
		screenW = 1920
	}
	if screenH == 0 {
		screenH = 1080
	}
	return winRect{Left: 0, Top: 0, Right: int32(screenW), Bottom: int32(screenH)}
}

// Run initializes DPI awareness, creates the Win32 window, embeds Edge WebView2,
// attaches navigation/new-window guards, starts the Windows theme watcher and
// persistent tray icon, and runs the Win32 message loop until the window closes.
func (h *Host) Run() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.doneCh)

	EnablePerMonitorV2DPI()
	if coHR, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); coHR == 0 || coHR == 1 {
		defer procCoUninitialize.Call()
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	if err := ensureWindowClassRegistered(hInstance); err != nil {
		return err
	}

	h.darkBrush, _, _ = procCreateSolidBrush.Call(uintptr(colorRef(darkBgR, darkBgG, darkBgB)))
	h.lightBrush, _, _ = procCreateSolidBrush.Call(uintptr(colorRef(lightBgR, lightBgG, lightBgB)))
	defer func() {
		if h.darkBrush != 0 {
			_, _, _ = procDeleteObject.Call(h.darkBrush)
			h.darkBrush = 0
		}
		if h.lightBrush != 0 {
			_, _, _ = procDeleteObject.Call(h.lightBrush)
			h.lightBrush = 0
		}
	}()

	if len(h.opts.IconBytes) > 0 {
		h.hIconBig = LoadIconFromICOBytes(h.opts.IconBytes, 48, 48)
		h.hIconSmall = LoadIconFromICOBytes(h.opts.IconBytes, 16, 16)
	}
	defer func() {
		DestroyIcon(h.hIconBig)
		DestroyIcon(h.hIconSmall)
		h.hIconBig = 0
		h.hIconSmall = 0
	}()

	dpi := getWindowDPI(0)
	if h.opts.HasPos {
		dpi = getMonitorDPIForRect(winRect{
			Left:   int32(h.opts.X),
			Top:    int32(h.opts.Y),
			Right:  int32(h.opts.X + h.opts.Width),
			Bottom: int32(h.opts.Y + h.opts.Height),
		})
	}
	winW := scaleForDPI(h.opts.Width, dpi)
	winH := scaleForDPI(h.opts.Height, dpi)
	minW := scaleForDPI(h.opts.MinWidth, dpi)
	minH := scaleForDPI(h.opts.MinHeight, dpi)
	posX, posY, winW, winH := ClampWindowRectToMonitor(
		h.opts.X, h.opts.Y, winW, winH, h.opts.HasPos, minW, minH,
	)

	classPtr, err := windows.UTF16PtrFromString(windowClassName)
	if err != nil {
		return err
	}
	titlePtr, err := windows.UTF16PtrFromString(h.opts.Title)
	if err != nil {
		return err
	}

	creatingMu.Lock()
	creatingHost.Store(h)
	hwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsOverlappedWindow|wsClipChildren|wsClipSiblings,
		uintptr(posX),
		uintptr(posY),
		uintptr(winW),
		uintptr(winH),
		0,
		0,
		hInstance,
		0,
	)
	creatingHost.Store(nil)
	creatingMu.Unlock()

	if hwnd == 0 {
		return fmt.Errorf("win32: CreateWindowExW failed: %w", createErr)
	}

	h.hwnd.Store(hwnd)
	registerHostHWND(hwnd, h)
	defer unregisterHostHWND(hwnd)

	if h.opts.SingleInstance != nil {
		h.opts.SingleInstance.PublishHWND(hwnd)
	}

	if h.hIconBig != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, h.hIconBig)
	}
	if h.hIconSmall != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, h.hIconSmall)
	}

	ApplyDWMWindowPolish(hwnd, h.darkTheme.Load(), h.opts.NativeTitlebar)

	// Force WM_NCCALCSIZE recalculation so Option A borderless-top chrome applies before first paint.
	if !h.opts.NativeTitlebar {
		_, _, _ = procSetWindowPos.Call(
			hwnd, 0, 0, 0, 0, 0,
			swpFrameChanged|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate,
		)
	}

	showCmd := uintptr(swShow)
	if h.opts.Maximized {
		showCmd = swShowMaximized
	} else if h.opts.NoActivate {
		showCmd = swShowNoActivate
	}
	_, _, _ = procShowWindow.Call(hwnd, showCmd)
	_, _, _ = procUpdateWindow.Call(hwnd)

	zoomed, _, _ := procIsZoomed.Call(hwnd)
	h.maximized.Store(zoomed != 0)

	// Register persistent native Windows system tray icon (skipped in automated screenshot/test mode).
	h.ensureTrayIconUI()

	// Initialize Edge WebView2 inside hwnd.
	chromium := edge.NewChromium()
	chromium.DataPath = h.opts.UserDataDir
	chromium.Debug = h.opts.DebugDevTools
	chromium.SetErrorCallback(func(err error) {
		log.Printf("[win32/webview2] error: %v", err)
	})
	// Permissions (ClipboardRead, Notifications, Microphone) are scoped strictly
	// to the trusted Workbench loopback origin via navGuards' PermissionRequested
	// COM handler instead of granting globally across third-party iframes.

	// Zero-latency postMessage handler for window drag and fast native window commands.
	chromium.MessageCallback = func(message string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[win32/webview2] recovered panic in MessageCallback: %v", rec)
			}
		}()
		if args != nil {
			src, err := args.GetSource()
			if err != nil {
				return
			}
			trimmedSrc := strings.TrimSpace(src)
			if !isTrustedWorkbenchOriginURI(trimmedSrc, int(h.workbenchPort.Load())) {
				return
			}
			if u, uErr := url.Parse(trimmedSrc); uErr == nil && strings.HasPrefix(u.Path, "/__paragrav_sidecar/") {
				return
			}
		}
		h.handleWebMessage(message)
	}
	chromium.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[win32/webview2] recovered panic in NavigationCompletedCallback: %v", rec)
			}
		}()
		active := h.IsForeground()
		h.foreground.Store(active)
		h.syncHostForegroundJSUI(active)
		if h.opts.OnNavCompleted != nil {
			go h.opts.OnNavCompleted(h)
		}
	}
	chromium.ProcessFailedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[win32/webview2] recovered panic in ProcessFailedCallback: %v", rec)
			}
		}()
		h.handleProcessFailedUI(sender, args)
	}
	// Leave chromium.AcceleratorKeyCallback nil so go-webview2's AcceleratorKeyPressed
	// returns immediately without executing its unconditional args.PutHandled(false) bug.
	// Accelerators are handled directly via our COM ICoreWebView2AcceleratorKeyPressedEventHandler.
	chromium.AcceleratorKeyCallback = nil

	h.chromium = chromium
	if ok := chromium.Embed(hwnd); !ok {
		h.removeTrayIcon()
		_, _, _ = procDestroyWindow.Call(hwnd)
		return errors.New("win32: WebView2 Embed returned false")
	}

	h.uiMu.Lock()
	h.chromiumReady.Store(true)
	queuedScripts := h.pendingScripts
	h.pendingScripts = nil
	h.uiMu.Unlock()

	// Paint WebView2's default background with the exact Paragrav surface color
	// (#131314 dark / #FBF9F7 light) BEFORE sizing or showing to guarantee zero flash.
	h.applyWebViewBackground(h.darkTheme.Load())
	h.configureWebViewSettingsUI(chromium)

	guards, guardErr := attachNavigationGuards(
		chromium,
		int(h.workbenchPort.Load()),
		func(rawURL string) {
			if err := OpenExternalURL(rawURL); err != nil {
				log.Printf("[win32/nav] open external failed: %v", err)
			}
		},
		func(rawURL string) {
			_ = h.Navigate(rawURL)
		},
		h.handleAcceleratorKeyUI,
	)
	if guardErr != nil {
		log.Printf("[win32/nav] attachNavigationGuards warning: %v", guardErr)
	} else {
		h.uiMu.Lock()
		h.navGuards = guards
		h.uiMu.Unlock()
		h.navGuardsReady.Store(true)
	}

	h.updateTopResizePaddingUI(hwnd)
	h.safeResizeUI()

	// Kick off initial content (StartURL or instant Android-parity splash HTML)
	// right before making WebView2 visible so transition from Win32 brush is seamless.
	if strings.TrimSpace(h.opts.StartURL) != "" {
		h.safeNavigateUI(h.opts.StartURL)
	} else if strings.TrimSpace(h.opts.InitialHTML) != "" {
		h.safeNavigateToStringUI(h.opts.InitialHTML)
	}

	_ = chromium.Show()
	if !h.opts.NoActivate {
		h.safeFocusChromiumUI(hwnd)
	}

	// If Shutdown was requested while WebView2 was still initializing, close safely now.
	if h.closing.Load() || h.forceQuit.Load() {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}

	// Flush any scripts queued prior to WebView2 initialization.
	for _, s := range queuedScripts {
		h.safeEvalUI(s)
	}

	// Start live Windows registry theme watcher.
	watchCtx, cancelWatch := context.WithCancel(context.Background())
	stopWatch := WatchSystemTheme(watchCtx, func(theme string) {
		if h.opts.Events != nil {
			h.opts.Events.Publish(contracts.BridgeEvent{
				Callback: "__agOnSystemThemeChanged",
			})
		}
		if h.opts.OnThemeChanged != nil {
			h.opts.OnThemeChanged(theme)
		}
	})
	defer func() {
		cancelWatch()
		stopWatch()
	}()

	if h.opts.OnReady != nil {
		go h.opts.OnReady(h)
	}

	// Main Win32 message loop.
	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	h.removeTrayIcon()
	return nil
}

func (h *Host) configureWebViewSettingsUI(chromium *edge.Chromium) {
	if chromium == nil {
		return
	}
	if settings, err := chromium.GetSettings(); err == nil && settings != nil {
		_ = settings.PutIsScriptEnabled(true)
		_ = settings.PutIsWebMessageEnabled(true)
		_ = settings.PutAreDefaultScriptDialogsEnabled(true)
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(true)
		_ = settings.PutIsZoomControlEnabled(true)
		_ = settings.PutIsPinchZoomEnabled(false)
		_ = settings.PutAreDevToolsEnabled(true)
	}
	_ = chromium.PutIsSwipeNavigationEnabled(false)
	_ = chromium.PutIsGeneralAutofillEnabled(false)
	_ = chromium.PutIsPasswordAutosaveEnabled(false)

	// Re-enable WebView2 native monitor scale detection (go-webview2 disables it by
	// default in Controller3), so dragging between 100%/125%/150%/200% DPI monitors
	// rescales WebView2 cleanly without blur or broken layout.
	if ctrl := chromium.GetController(); ctrl != nil {
		if ctrl3 := ctrl.GetICoreWebView2Controller3(); ctrl3 != nil {
			_ = ctrl3.PutShouldDetectMonitorScaleChanges(true)
			_, _, _ = ctrl3.Vtbl.Release.Call(uintptr(unsafe.Pointer(ctrl3)))
		}
	}

	if z := h.GetZoomFactor(); z != 1.0 {
		h.safePutZoomFactorUI(z)
	}
}

func (h *Host) handleProcessFailedUI(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
	if h.closing.Load() || h.closed.Load() {
		return
	}
	var kind edge.COREWEBVIEW2_PROCESS_FAILED_KIND = edge.COREWEBVIEW2_PROCESS_FAILED_KIND_UNKNOWN_PROCESS_EXITED
	if args != nil {
		if k, err := args.GetProcessFailedKind(); err == nil {
			kind = k
		}
	}
	log.Printf("[win32/webview2] process failed event received (kind=%d)", kind)

	// Auto-reload on recoverable renderer crashes (rate-limited to avoid reload loops).
	if kind == edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED ||
		kind == edge.COREWEBVIEW2_PROCESS_FAILED_KIND_FRAME_RENDER_PROCESS_EXITED {
		now := time.Now()
		h.crashMu.Lock()
		cutoff := now.Add(-60 * time.Second)
		kept := h.crashReloads[:0]
		for _, ts := range h.crashReloads {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		allowReload := len(kept) < maxCrashReloadsPerMinute
		if allowReload {
			kept = append(kept, now)
		}
		h.crashReloads = kept
		h.crashMu.Unlock()

		if allowReload && sender != nil {
			log.Printf("[win32/webview2] reloading WebView2 after recoverable renderer crash")
			reloadWebView(sender)
		}
	}
}

func (h *Host) safeFocusChromiumUI(hwnd uintptr) {
	if hwnd == 0 || !h.chromiumReady.Load() || h.chromium == nil || h.closing.Load() || h.closed.Load() {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if iconic != 0 || visible == 0 {
		return
	}
	ctrl := h.chromium.GetController()
	if ctrl == nil {
		return
	}
	if err := ctrl.MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC); err != nil {
		log.Printf("[win32/webview2] MoveFocus warning (ignored): %v", err)
	}
}

func (h *Host) withCoreWebView2UI(fn func(wv *edge.ICoreWebView2)) {
	if !h.chromiumReady.Load() || h.chromium == nil || h.closing.Load() || h.closed.Load() {
		return
	}
	ctrl := h.chromium.GetController()
	if ctrl == nil {
		return
	}
	wv, err := ctrl.GetCoreWebView2()
	if err != nil || wv == nil {
		if err != nil {
			log.Printf("[win32/webview2] GetCoreWebView2 warning: %v", err)
		}
		return
	}
	defer wv.Release()
	fn(wv)
}

func (h *Host) safeEvalUI(script string) {
	if strings.TrimSpace(script) == "" {
		return
	}
	h.withCoreWebView2UI(func(wv *edge.ICoreWebView2) {
		if err := wv.ExecuteScript(script, nil); err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
			log.Printf("[win32/webview2] ExecuteScript warning (ignored): %v", err)
		}
	})
}

func (h *Host) safeNavigateUI(rawURL string) {
	h.withCoreWebView2UI(func(wv *edge.ICoreWebView2) {
		if err := wv.Navigate(rawURL); err != nil {
			log.Printf("[win32/webview2] Navigate(%q) warning: %v", rawURL, err)
		}
	})
}

func (h *Host) safeNavigateToStringUI(html string) {
	h.withCoreWebView2UI(func(wv *edge.ICoreWebView2) {
		if err := wv.NavigateToString(html); err != nil {
			log.Printf("[win32/webview2] NavigateToString warning: %v", err)
		}
	})
}

func (h *Host) safeOpenDevToolsUI() {
	h.withCoreWebView2UI(func(wv *edge.ICoreWebView2) {
		if err := wv.OpenDevToolsWindow(); err != nil {
			log.Printf("[win32/webview2] OpenDevToolsWindow warning: %v", err)
		}
	})
}

func (h *Host) safePutZoomFactorUI(factor float64) {
	if !h.chromiumReady.Load() || h.chromium == nil || h.closing.Load() || h.closed.Load() {
		return
	}
	ctrl := h.chromium.GetController()
	if ctrl == nil {
		return
	}
	if err := ctrl.PutZoomFactor(factor); err != nil {
		log.Printf("[win32/webview2] PutZoomFactor warning (ignored): %v", err)
	}
}

func (h *Host) safeResizeUI() {
	if !h.chromiumReady.Load() || h.chromium == nil || h.closing.Load() || h.closed.Load() {
		return
	}
	hwnd := h.hwnd.Load()
	if hwnd == 0 {
		return
	}
	ctrl := h.chromium.GetController()
	if ctrl == nil {
		return
	}
	var rc winRect
	if r, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	bounds := edge.Rect{
		Left:   rc.Left + h.wvPadding.Left,
		Top:    rc.Top + h.wvPadding.Top,
		Right:  rc.Right - h.wvPadding.Right,
		Bottom: rc.Bottom - h.wvPadding.Bottom,
	}
	if bounds.Right < bounds.Left {
		bounds.Right = bounds.Left
	}
	if bounds.Bottom < bounds.Top {
		bounds.Bottom = bounds.Top
	}
	if err := ctrl.PutBounds(bounds); err != nil {
		log.Printf("[win32/webview2] PutBounds warning (ignored): %v", err)
	}
}

func (h *Host) safeSetPaddingUI(pad edge.Rect) {
	if h.wvPadding == pad {
		return
	}
	h.wvPadding = pad
	h.safeResizeUI()
}

// HWND returns the native window handle (0 before Run creates the window or after destroy).
func (h *Host) HWND() uintptr {
	return h.hwnd.Load()
}

// IsDarkTheme reports whether the window chrome is currently configured for dark mode.
func (h *Host) IsDarkTheme() bool {
	return h.darkTheme.Load()
}

// NavGuardsAttached reports whether COM NavigationStarting & NewWindowRequested guards attached.
func (h *Host) NavGuardsAttached() bool {
	return h.navGuardsReady.Load()
}

// SetWorkbenchPort updates the navigation guard's active workbench loopback port
// (useful when the splash window opens before Workbench binds its final port).
func (h *Host) SetWorkbenchPort(port int) {
	h.workbenchPort.Store(int64(port))
	h.uiMu.Lock()
	g := h.navGuards
	h.uiMu.Unlock()
	if g != nil {
		g.setWorkbenchPort(port)
	}
}

// WorkbenchPort returns the currently configured workbench port.
func (h *Host) WorkbenchPort() int {
	return int(h.workbenchPort.Load())
}

// SetSplashStatus updates the instant startup splash status message cleanly.
func (h *Host) SetSplashStatus(msg string) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return h.EvalJS(fmt.Sprintf("window.__setSplashStatus && window.__setSplashStatus(%s);", string(raw)))
}

// SetSplashTheme synchronizes both the native DWM chrome / WebView2 surface color
// and the instant splash HTML theme cleanly with zero flash.
func (h *Host) SetSplashTheme(dark bool) {
	h.SetTitleBarTheme(dark)
	if dark {
		_ = h.EvalJS("window.__setSplashTheme && window.__setSplashTheme(true);")
	} else {
		_ = h.EvalJS("window.__setSplashTheme && window.__setSplashTheme(false);")
	}
}

// SetMinimizeToTray updates whether clicking Close hides to the system tray.
func (h *Host) SetMinimizeToTray(enabled bool) {
	h.minimizeToTray.Store(enabled)
	h.emitWindowStateChanged()
}

// ShowAndFocus restores the window (from minimized or hidden tray state) and focuses it.
func (h *Host) ShowAndFocus() {
	_ = h.postUI(func() {
		hwnd := h.hwnd.Load()
		if hwnd != 0 && !h.closed.Load() {
			h.showAndFocusUI(hwnd)
		}
	})
}

// Quit forces a real window close & exit (bypassing MinimizeToTray).
func (h *Host) Quit() {
	h.forceQuit.Store(true)
	h.Shutdown()
}

// Shutdown requests an orderly close of the native window from any goroutine.
func (h *Host) Shutdown() {
	h.forceQuit.Store(true)
	h.closeOnce.Do(func() {
		h.closing.Store(true)
		hwnd := h.hwnd.Load()
		if hwnd != 0 && h.chromiumReady.Load() {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
	})
}

// Done returns a channel closed when Run() exits.
func (h *Host) Done() <-chan struct{} {
	return h.doneCh
}

// Navigate navigates WebView2 to rawURL on the UI thread.
func (h *Host) Navigate(rawURL string) error {
	if h.closed.Load() || h.closing.Load() {
		return ErrHostClosed
	}
	if !h.postUI(func() {
		h.safeNavigateUI(rawURL)
	}) {
		return ErrHostClosed
	}
	return nil
}

// Focus moves keyboard focus into the embedded WebView2 control.
func (h *Host) Focus() error {
	if h.closed.Load() || h.closing.Load() {
		return ErrHostClosed
	}
	if !h.postUI(func() {
		h.safeFocusChromiumUI(h.hwnd.Load())
	}) {
		return ErrHostClosed
	}
	return nil
}

// CaptureWindowPNG captures the live window (including WebView2 GPU surface) to outPath.
func (h *Host) CaptureWindowPNG(outPath string) error {
	return CaptureWindowPNG(h.hwnd.Load(), outPath)
}

// SaveBlob saves a base64-encoded download payload to the user's Downloads folder
// (or WindowOptions.DownloadDir if configured).
func (h *Host) SaveBlob(base64Data, filename, mimeType string) (string, error) {
	return SaveBlob(base64Data, filename, mimeType, h.opts.DownloadDir)
}

// --- contracts.WindowController implementation ---

func (h *Host) StartWindowDrag() {
	if h.fullscreen.Load() || h.closed.Load() || h.closing.Load() {
		return
	}
	// Always defer via postUI so neither WebView2 MessageCallback nor sync XHR blocks.
	_ = h.postUI(func() {
		hwnd := h.hwnd.Load()
		if hwnd == 0 || h.fullscreen.Load() || h.closed.Load() {
			return
		}
		_, _, _ = procReleaseCapture.Call()
		_, _, _ = procSendMessageW.Call(hwnd, wmNCLButtonDown, htCaption, 0)
	})
}

func (h *Host) MinimizeWindow() {
	_ = h.postUI(func() {
		hwnd := h.hwnd.Load()
		if hwnd != 0 && !h.closed.Load() {
			_, _, _ = procShowWindow.Call(hwnd, swMinimize)
		}
	})
}

func (h *Host) ToggleMaximizeWindow() bool {
	if h.fullscreen.Load() {
		h.ToggleFullscreen()
		return h.IsMaximized()
	}
	next := !h.IsMaximized()
	_ = h.postUI(func() {
		hwnd := h.hwnd.Load()
		if hwnd == 0 || h.closed.Load() {
			return
		}
		zoomed, _, _ := procIsZoomed.Call(hwnd)
		if zoomed != 0 {
			_, _, _ = procShowWindow.Call(hwnd, swRestore)
		} else {
			_, _, _ = procShowWindow.Call(hwnd, swShowMaximized)
		}
	})
	return next
}

func (h *Host) CloseWindow() {
	hwnd := h.hwnd.Load()
	if hwnd != 0 && !h.closed.Load() {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func (h *Host) IsMaximized() bool {
	hwnd := h.hwnd.Load()
	if hwnd != 0 {
		zoomed, _, _ := procIsZoomed.Call(hwnd)
		return zoomed != 0
	}
	return h.maximized.Load()
}

func (h *Host) ToggleFullscreen() bool {
	next := !h.fullscreen.Load()
	_ = h.postUI(func() {
		h.setFullscreenUI(next)
	})
	return next
}

func (h *Host) IsFullscreen() bool {
	return h.fullscreen.Load()
}

func (h *Host) GetZoomFactor() float64 {
	return config.ClampZoomFactor(math.Float64frombits(h.zoomBits.Load()))
}

func (h *Host) SetZoomFactor(factor float64) float64 {
	clamped := config.ClampZoomFactor(math.Round(factor*100) / 100)
	h.zoomBits.Store(math.Float64bits(clamped))
	_ = h.postUI(func() {
		h.safePutZoomFactorUI(clamped)
	})
	h.emitZoomStateChangedDebounced()
	return clamped
}

func (h *Host) emitZoomStateChangedDebounced() {
	h.zoomEmitMu.Lock()
	if h.zoomEmitTimer != nil {
		h.zoomEmitTimer.Stop()
	}
	h.zoomEmitTimer = time.AfterFunc(120*time.Millisecond, func() {
		if h.closed.Load() || h.closing.Load() {
			return
		}
		h.emitWindowStateChanged()
	})
	h.zoomEmitMu.Unlock()
}

func (h *Host) OpenDevTools() error {
	if h.closed.Load() || h.closing.Load() {
		return ErrHostClosed
	}
	if !h.postUI(func() {
		h.safeOpenDevToolsUI()
	}) {
		return ErrHostClosed
	}
	return nil
}

func (h *Host) GetWindowState() contracts.WindowState {
	return contracts.WindowState{
		Maximized:      h.IsMaximized(),
		Fullscreen:     h.IsFullscreen(),
		ZoomFactor:     h.GetZoomFactor(),
		NativeTitlebar: h.opts.NativeTitlebar,
		MinimizeToTray: h.minimizeToTray.Load(),
	}
}

// --- contracts.Win32Host implementation ---

func (h *Host) GetSystemTheme() string {
	return ReadSystemTheme()
}

func (h *Host) SetTitleBarTheme(dark bool) {
	h.darkTheme.Store(dark)
	_ = h.postUI(func() {
		hwnd := h.hwnd.Load()
		if hwnd == 0 || h.closed.Load() {
			return
		}
		ApplyDWMWindowPolish(hwnd, dark, h.opts.NativeTitlebar)
		h.applyWebViewBackground(dark)
		_, _, _ = procInvalidateRect.Call(hwnd, 0, 1)
	})
}

func (h *Host) SetKeepScreenOn(enabled bool) error {
	return SetKeepScreenOn(enabled)
}

func (h *Host) ReadClipboard() (string, error) {
	return ReadClipboard()
}

func (h *Host) WriteClipboard(text string) error {
	return WriteClipboard(text)
}

func (h *Host) OpenExternalURL(rawURL string) error {
	return OpenExternalURL(rawURL)
}

func (h *Host) OpenLocalFile(absPath string) error {
	return OpenLocalFile(absPath)
}

func (h *Host) PickDirectory(title, initialDir string) (string, error) {
	if !h.dialogActive.CompareAndSwap(false, true) {
		return "", nil
	}
	defer func() {
		h.dialogActive.Store(false)
		_ = h.Focus()
	}()
	return PickDirectory(h.hwnd.Load(), title, initialDir)
}

func (h *Host) PickModelFile(title, initialDir string) (string, error) {
	if !h.dialogActive.CompareAndSwap(false, true) {
		return "", nil
	}
	defer func() {
		h.dialogActive.Store(false)
		_ = h.Focus()
	}()
	return PickModelFile(h.hwnd.Load(), title, initialDir)
}

const maxNotificationHistory = 64

func (h *Host) ShowNotification(tag, title, body string, silent bool) error {
	if h.closed.Load() {
		return nil
	}
	cleanTag := strings.TrimSpace(tag)
	normTitle, normBody := normalizeNotificationText(title, body, h.opts.Title)
	rec := contracts.NotificationRecord{
		Tag:         cleanTag,
		Title:       normTitle,
		Body:        normBody,
		Silent:      silent,
		TimestampMs: time.Now().UnixMilli(),
	}

	h.notifMu.Lock()
	h.activeNotifTag = cleanTag
	h.notifHistory = append(h.notifHistory, rec)
	if len(h.notifHistory) > maxNotificationHistory {
		h.notifHistory = append([]contracts.NotificationRecord(nil), h.notifHistory[len(h.notifHistory)-maxNotificationHistory:]...)
	}
	h.notifMu.Unlock()

	if h.opts.OnNotificationShown != nil {
		go h.opts.OnNotificationShown(rec)
	}

	hwnd := h.hwnd.Load()
	if hwnd == 0 {
		return nil
	}
	_ = h.postUI(func() {
		h.showBalloonUI(normTitle, normBody, silent)
		h.flashTaskbarIfUnfocusedUI()
	})
	return nil
}

func (h *Host) CancelNotification(tag string) error {
	cleanTag := strings.TrimSpace(tag)
	h.notifMu.Lock()
	if cleanTag == "" || h.activeNotifTag == cleanTag {
		h.activeNotifTag = ""
	}
	h.notifMu.Unlock()

	if h.hwnd.Load() == 0 || h.closed.Load() {
		return nil
	}
	// If persistent tray is disabled, remove transient icon; otherwise just clear balloon text.
	_ = h.postUI(func() {
		if h.opts.DisableTray {
			h.removeTrayIcon()
		} else {
			h.clearBalloonUI()
		}
	})
	return nil
}

// ActiveNotificationTag returns the tag of the most recently shown notification.
func (h *Host) ActiveNotificationTag() string {
	h.notifMu.Lock()
	defer h.notifMu.Unlock()
	return h.activeNotifTag
}

// RecentNotifications returns up to limit recent notifications (oldest first; all if limit <= 0).
func (h *Host) RecentNotifications(limit int) []contracts.NotificationRecord {
	h.notifMu.Lock()
	defer h.notifMu.Unlock()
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
func (h *Host) LastNotification() *contracts.NotificationRecord {
	h.notifMu.Lock()
	defer h.notifMu.Unlock()
	if len(h.notifHistory) == 0 {
		return nil
	}
	cp := h.notifHistory[len(h.notifHistory)-1]
	return &cp
}

func (h *Host) dispatchNotificationClick(tag string) {
	if h.opts.OnNotificationClick != nil {
		go h.opts.OnNotificationClick(tag)
		return
	}
	if h.opts.Events != nil {
		h.opts.Events.Publish(contracts.BridgeEvent{
			Callback: "__onAgNotificationClick",
			Args:     []any{tag, ""},
		})
	}
}

// isWindowActiveForeground evaluates whether hwnd is genuinely open, visible,
// non-minimized, and the active OS foreground window.
func isWindowActiveForeground(hwnd, fg uintptr, visible, iconic bool) bool {
	if hwnd == 0 || !visible || iconic {
		return false
	}
	return fg != 0 && fg == hwnd
}

func (h *Host) IsForeground() bool {
	hwnd := h.hwnd.Load()
	if hwnd == 0 {
		return false
	}
	fg, _, _ := procGetForegroundWindow.Call()
	visible := isWindowVisible(hwnd)
	iconic, _, _ := procIsIconic.Call(hwnd)
	return isWindowActiveForeground(hwnd, fg, visible, iconic != 0)
}

func (h *Host) setForegroundUI(active bool) {
	prev := h.foreground.Swap(active)
	if prev == active {
		return
	}
	// Defer ExecuteScript outside synchronous WM_ACTIVATE/WM_SIZE WndProc dispatch
	// so modal file-dialog transitions never hit RPC_E_CANTCALLOUT_ININPUTSYNCCALL.
	_ = h.postUI(func() {
		h.syncHostForegroundJSUI(h.foreground.Load())
	})
}

func (h *Host) syncHostForegroundJSUI(active bool) {
	if !h.chromiumReady.Load() || h.chromium == nil || h.closing.Load() || h.closed.Load() {
		return
	}
	state := "false"
	if active {
		state = "true"
	}
	h.safeEvalUI(
		"(function(){try{window.__AG_HOST_FOREGROUND__=" + state + ";" +
			"if(window.__agAgentNotifications&&typeof window.__agAgentNotifications.setHostForeground==='function'){" +
			"window.__agAgentNotifications.setHostForeground(" + state + ");}}catch(e){}})();",
	)
}

func (h *Host) EvalJS(script string) error {
	if h.closed.Load() || h.closing.Load() {
		return ErrHostClosed
	}
	if strings.TrimSpace(script) == "" {
		return nil
	}
	h.uiMu.Lock()
	if !h.chromiumReady.Load() {
		if len(h.pendingScripts) >= maxPendingScripts {
			copy(h.pendingScripts, h.pendingScripts[1:])
			h.pendingScripts[len(h.pendingScripts)-1] = script
		} else {
			h.pendingScripts = append(h.pendingScripts, script)
		}
		h.uiMu.Unlock()
		return nil
	}
	h.uiMu.Unlock()
	if !h.postUI(func() {
		h.safeEvalUI(script)
	}) {
		return ErrHostClosed
	}
	return nil
}

func (h *Host) SystemInfo(storagePath string) contracts.SystemInfoSnapshot {
	if storagePath == "" {
		storagePath = h.opts.StoragePath
	}
	return ReadSystemInfo(storagePath)
}

// Convenience aliases matching alternate method names.
func (h *Host) SetTitlebarTheme(dark bool)                                { h.SetTitleBarTheme(dark) }
func (h *Host) CopyToClipboard(text string) error                         { return h.WriteClipboard(text) }
func (h *Host) OpenURL(rawURL string) error                               { return h.OpenExternalURL(rawURL) }
func (h *Host) OpenFolderDialog(title, initialDir string) (string, error) { return h.PickDirectory(title, initialDir) }
func (h *Host) OpenFileDialog(title, initialDir string) (string, error)   { return h.PickModelFile(title, initialDir) }
func (h *Host) ExecuteScript(script string) error                         { return h.EvalJS(script) }

// --- Internal Win32 / WebView2 helpers ---

type webMsgEnvelope struct {
	Paragrav string `json:"paragrav"`
}

func (h *Host) handleWebMessage(raw string) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return
	}
	var env webMsgEnvelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return
	}
	switch env.Paragrav {
	case "drag":
		h.StartWindowDrag()
	case "minimize":
		h.MinimizeWindow()
	case "toggleMaximize":
		h.ToggleMaximizeWindow()
	case "close":
		h.CloseWindow()
	case "toggleFullscreen":
		h.ToggleFullscreen()
	}
}

func (h *Host) handleAcceleratorKeyUI(vk uint, repeat bool) bool {
	ctrl := isKeyDown(vkControl)
	shift := isKeyDown(vkShift)
	alt := isKeyDown(vkMenu)

	// F11 -> Borderless fullscreen toggle.
	if vk == vkF11 && !ctrl && !alt {
		if !repeat {
			h.setFullscreenUI(!h.fullscreen.Load())
		}
		return true
	}

	// F12 or Ctrl+Shift+I -> Open WebView2 DevTools.
	if (vk == vkF12 && !ctrl && !alt) || (ctrl && shift && !alt && vk == vkI) {
		if !repeat && h.chromium != nil {
			h.safeOpenDevToolsUI()
		}
		return true
	}

	// Alt+Left / Alt+Right -> Suppress accidental browser history back/forward navigation.
	if alt && !ctrl && (vk == vkLeft || vk == vkRight) {
		return true
	}

	// Ctrl shortcuts (NEVER intercept Ctrl+C/V/X/A/Z/Y/F!).
	if ctrl && !alt {
		switch vk {
		case vkOEMPlus, vkAdd:
			h.SetZoomFactor(h.GetZoomFactor() + 0.1)
			return true
		case vkOEMMinus, vkSubtract:
			h.SetZoomFactor(h.GetZoomFactor() - 0.1)
			return true
		case vk0, vkNumpad0:
			if !shift {
				if !repeat {
					h.SetZoomFactor(1.0)
				}
				return true
			}
		case vkN:
			if !shift {
				if !repeat {
					h.dispatchShortcut("new-conversation")
				}
				return true
			}
		case vkK:
			if !shift {
				if !repeat {
					h.dispatchShortcut("search")
				}
				return true
			}
		case vkOEMComma:
			if !shift {
				if !repeat {
					h.dispatchShortcut("settings")
				}
				return true
			}
		case vkB:
			if !shift {
				if !repeat {
					h.dispatchShortcut("toggle-sidebar")
				}
				return true
			}
		case vkOEM5: // Ctrl+\
			if !shift {
				if !repeat {
					h.dispatchShortcut("toggle-right-panel")
				}
				return true
			}
		case vkOEM2: // Ctrl+/
			if !shift {
				if !repeat {
					h.dispatchShortcut("shortcuts-help")
				}
				return true
			}
		}
	}

	return false
}

func (h *Host) dispatchShortcut(action string) {
	if h.opts.OnShortcut != nil {
		go h.opts.OnShortcut(action)
		return
	}
	if h.opts.Events != nil {
		h.opts.Events.Publish(contracts.BridgeEvent{
			Callback: "__agDesktopShortcut",
			Args:     []any{action},
		})
		return
	}
	raw, _ := json.Marshal(action)
	_ = h.EvalJS(fmt.Sprintf("window.__agDesktopShortcut && window.__agDesktopShortcut(%s);", string(raw)))
}

func (h *Host) emitWindowStateChanged() {
	st := h.GetWindowState()
	if h.opts.OnWindowStateChanged != nil {
		go h.opts.OnWindowStateChanged(st)
		return
	}
	if h.opts.Events != nil {
		h.opts.Events.Publish(contracts.BridgeEvent{
			Callback: "__onAgWindowStateChanged",
			Args:     []any{st},
		})
	}
}

func (h *Host) setFullscreenUI(enable bool) {
	hwnd := h.hwnd.Load()
	if hwnd == 0 || h.closed.Load() {
		return
	}
	if enable == h.fullscreen.Load() {
		return
	}

	if enable {
		h.savedStyle, _, _ = procGetWindowLongPtrW.Call(hwnd, gwlStyle)
		h.savedPlacement = windowPlacement{Length: uint32(unsafe.Sizeof(windowPlacement{}))}
		_, _, _ = procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&h.savedPlacement)))

		hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
		var mi monitorInfo
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if hMon != 0 {
			_, _, _ = procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		}
		rc := mi.RcMonitor
		if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
			rc = getMonitorWorkRect(winRect{})
		}

		h.fullscreen.Store(true)
		newStyle := (h.savedStyle &^ wsOverlappedWindow) | wsPopup | wsVisible
		_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlStyle, newStyle)
		h.updateTopResizePaddingUI(hwnd)
		_, _, _ = procSetWindowPos.Call(
			hwnd,
			hwndTop,
			uintptr(rc.Left),
			uintptr(rc.Top),
			uintptr(rc.Right-rc.Left),
			uintptr(rc.Bottom-rc.Top),
			swpNoOwnerZOrder|swpFrameChanged,
		)
	} else {
		h.fullscreen.Store(false)
		if h.savedStyle != 0 {
			_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlStyle, h.savedStyle)
		}
		if h.savedPlacement.Length != 0 {
			_, _, _ = procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&h.savedPlacement)))
		}
		_, _, _ = procSetWindowPos.Call(
			hwnd, 0, 0, 0, 0, 0,
			swpNoMove|swpNoSize|swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged,
		)
		ApplyDWMWindowPolish(hwnd, h.darkTheme.Load(), h.opts.NativeTitlebar)
		h.updateTopResizePaddingUI(hwnd)
	}

	h.safeResizeUI()
	h.emitWindowStateChanged()
}

func (h *Host) updateTopResizePaddingUI(hwnd uintptr) {
	if !h.chromiumReady.Load() || h.chromium == nil {
		return
	}
	if h.opts.NativeTitlebar || h.fullscreen.Load() || h.IsMaximized() {
		h.safeSetPaddingUI(edge.Rect{})
		return
	}
	dpi := getWindowDPI(hwnd)
	padTop := int32(scaleForDPI(topResizeStripDIP, dpi))
	h.safeSetPaddingUI(edge.Rect{Top: padTop})
}

func (h *Host) showAndFocusUI(hwnd uintptr) {
	if hwnd == 0 || h.closed.Load() {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else if visible == 0 {
		if h.maximized.Load() {
			_, _, _ = procShowWindow.Call(hwnd, swShowMaximized)
		} else {
			_, _, _ = procShowWindow.Call(hwnd, swShow)
		}
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	h.safeFocusChromiumUI(hwnd)
}

func (h *Host) applyWebViewBackground(dark bool) {
	if !h.chromiumReady.Load() || h.chromium == nil || h.closing.Load() || h.closed.Load() {
		return
	}
	ctrl := h.chromium.GetController()
	if ctrl == nil {
		return
	}
	ctrl2 := ctrl.GetICoreWebView2Controller2()
	if ctrl2 == nil {
		return
	}
	defer func() {
		if obj := (*comObject)(unsafe.Pointer(ctrl2)); obj != nil && obj.vtbl != nil {
			_, _, _ = obj.vtbl[2].Call(uintptr(unsafe.Pointer(ctrl2)))
		}
	}()
	r, g, b := themeBackgroundRGB(dark)
	if err := ctrl2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: r, G: g, B: b}); err != nil {
		log.Printf("[win32/webview2] PutDefaultBackgroundColor warning (ignored): %v", err)
	}
}

func (h *Host) postUI(fn func()) bool {
	if fn == nil || h.closed.Load() {
		return false
	}
	hwnd := h.hwnd.Load()
	if hwnd == 0 {
		return false
	}
	h.uiMu.Lock()
	if h.closed.Load() {
		h.uiMu.Unlock()
		return false
	}
	h.uiQueue = append(h.uiQueue, fn)
	h.uiMu.Unlock()

	r, _, _ := procPostMessageW.Call(hwnd, wmInvokeUI, 0, 0)
	return r != 0
}

func (h *Host) drainUIQueue() {
	h.uiMu.Lock()
	if len(h.uiQueue) == 0 {
		h.uiMu.Unlock()
		return
	}
	tasks := h.uiQueue
	h.uiQueue = nil
	h.uiMu.Unlock()

	for _, fn := range tasks {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("[win32/ui] recovered panic in queued UI task: %v", rec)
				}
			}()
			fn()
		}()
	}
}

func (h *Host) showBalloonUI(title, body string, silent bool) {
	hwnd := h.hwnd.Load()
	if hwnd == 0 || h.closed.Load() {
		return
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconUID
	nid.UCallbackMessage = wmTrayCallback
	nid.HIcon = h.hIconSmall
	if nid.HIcon == 0 {
		nid.HIcon = h.hIconBig
	}
	tip := h.opts.Title
	if strings.TrimSpace(tip) == "" {
		tip = "Paragrav"
	}
	copyUTF16Fixed(nid.SzTip[:], tip+" — Windows Desktop")

	// Prefer Paragrav's crisp 48x48 icon in Windows 11 Action Center / toast banner.
	// Omit NIIF_RESPECT_QUIET_TIME so user-facing Agent Finished banners are never
	// silently suppressed during fresh-logon quiet windows.
	usedCustomIcon := false
	if h.hIconBig != 0 {
		nid.HBalloonIcon = h.hIconBig
		nid.DwInfoFlags = niifUser | niifLargeIcon
		usedCustomIcon = true
	} else if h.hIconSmall != 0 {
		nid.HBalloonIcon = h.hIconSmall
		nid.DwInfoFlags = niifUser
		usedCustomIcon = true
	} else {
		nid.DwInfoFlags = niifInfo
	}
	if silent {
		nid.DwInfoFlags |= niifNoSound
	}

	copyUTF16Fixed(nid.SzInfoTitle[:], title)
	copyUTF16Fixed(nid.SzInfo[:], body)

	// If tray icon was not yet registered (e.g. DisableTray=true), combine NIF_INFO
	// into the single NIM_ADD call so Explorer does not drop a same-tick NIM_MODIFY.
	if !h.trayAdded.Load() {
		nid.UFlags = nifMessage | nifTip | nifInfo
		if nid.HIcon != 0 {
			nid.UFlags |= nifIcon
		}
		r, _, callErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
		if r == 0 && usedCustomIcon {
			nid.HBalloonIcon = 0
			nid.DwInfoFlags = niifInfo
			if silent {
				nid.DwInfoFlags |= niifNoSound
			}
			r, _, callErr = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
		}
		if r != 0 {
			h.trayAdded.Store(true)
		} else {
			log.Printf("[win32/notification] Shell_NotifyIconW(NIM_ADD, NIF_INFO) failed: %v", callErr)
		}
		return
	}

	nid.UFlags = nifInfo
	r, _, callErr := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if r == 0 && usedCustomIcon {
		// Fallback to standard info icon if shell rejects custom HBalloonIcon.
		nid.HBalloonIcon = 0
		nid.DwInfoFlags = niifInfo
		if silent {
			nid.DwInfoFlags |= niifNoSound
		}
		r, _, callErr = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	}
	if r == 0 {
		log.Printf("[win32/notification] Shell_NotifyIconW(NIM_MODIFY, NIF_INFO) failed: %v", callErr)
	}
}

func (h *Host) flashTaskbarIfUnfocusedUI() {
	hwnd := h.hwnd.Load()
	if hwnd == 0 || h.closed.Load() {
		return
	}
	fg, _, _ := procGetForegroundWindow.Call()
	iconic, _, _ := procIsIconic.Call(hwnd)
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if fg == hwnd && iconic == 0 && visible != 0 {
		return
	}
	fwi := flashWInfo{
		CbSize:    uint32(unsafe.Sizeof(flashWInfo{})),
		Hwnd:      hwnd,
		DwFlags:   flashwTray | flashwTimerNoFg,
		UCount:    3,
		DwTimeout: 0,
	}
	_, _, _ = procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fwi)))
}

func (h *Host) clearBalloonUI() {
	hwnd := h.hwnd.Load()
	if hwnd == 0 || !h.trayAdded.Load() {
		return
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconUID
	nid.UFlags = nifInfo
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (h *Host) removeTrayIcon() {
	if !h.trayAdded.Swap(false) {
		return
	}
	hwnd := h.hwnd.Load()
	if hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconUID
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (h *Host) closeWebViewController() {
	if h.chromium == nil {
		return
	}
	h.uiMu.Lock()
	g := h.navGuards
	h.navGuards = nil
	h.uiMu.Unlock()
	if g != nil {
		g.detach(h.chromium)
	}
	h.chromium.ShuttingDown()
	h.chromiumReady.Store(false)
	if ctrl := h.chromium.GetController(); ctrl != nil {
		obj := (*comObject)(unsafe.Pointer(ctrl))
		if obj.vtbl != nil {
			_, _, _ = obj.vtbl[vtblICoreWebView2CtrlClose].Call(uintptr(unsafe.Pointer(ctrl)))
		}
	}
}

func (h *Host) reportCurrentBounds(hwnd uintptr) {
	if hwnd == 0 || (h.opts.OnGeometryChange == nil && h.opts.OnBoundsChange == nil) {
		return
	}

	dpi := getWindowDPI(hwnd)
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	isMax := zoomed != 0
	iconic, _, _ := procIsIconic.Call(hwnd)
	isMin := iconic != 0

	// When restored and visible, GetWindowRect returns true screen coordinates directly
	// (avoiding GetWindowPlacement workspace-coordinate drift when taskbar is top/left).
	if !isMax && !isMin && !h.fullscreen.Load() {
		var rc winRect
		if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
			physW := int(rc.Right - rc.Left)
			physH := int(rc.Bottom - rc.Top)
			logicalW := unscaleForDPI(physW, dpi)
			logicalH := unscaleForDPI(physH, dpi)
			if logicalW > 0 && logicalH > 0 {
				if h.opts.OnGeometryChange != nil {
					h.opts.OnGeometryChange(WindowBounds{
						X:         int(rc.Left),
						Y:         int(rc.Top),
						Width:     logicalW,
						Height:    logicalH,
						HasPos:    true,
						Maximized: false,
					})
				}
				if h.opts.OnBoundsChange != nil {
					h.opts.OnBoundsChange(physW, physH, false)
				}
				return
			}
		}
	}

	// When maximized, minimized, or fullscreen, read the restored rect from
	// GetWindowPlacement and translate workspace coords -> screen coords using
	// the monitor's work-area offset.
	var wp windowPlacement
	wp.Length = uint32(unsafe.Sizeof(wp))
	if r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); r != 0 {
		rc := wp.RcNormalPosition
		offsetX, offsetY := int32(0), int32(0)
		if hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest); hMon != 0 {
			var mi monitorInfo
			mi.CbSize = uint32(unsafe.Sizeof(mi))
			if mr, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); mr != 0 {
				offsetX = mi.RcWork.Left - mi.RcMonitor.Left
				offsetY = mi.RcWork.Top - mi.RcMonitor.Top
			}
		}
		screenX := int(rc.Left + offsetX)
		screenY := int(rc.Top + offsetY)
		physW := int(rc.Right - rc.Left)
		physH := int(rc.Bottom - rc.Top)
		logicalW := unscaleForDPI(physW, dpi)
		logicalH := unscaleForDPI(physH, dpi)
		if logicalW > 0 && logicalH > 0 {
			if h.opts.OnGeometryChange != nil {
				h.opts.OnGeometryChange(WindowBounds{
					X:         screenX,
					Y:         screenY,
					Width:     logicalW,
					Height:    logicalH,
					HasPos:    true,
					Maximized: isMax,
				})
			}
			if h.opts.OnBoundsChange != nil {
				h.opts.OnBoundsChange(physW, physH, isMax)
			}
			return
		}
	}
}

func (h *Host) handleWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if taskbarCreatedMsg != 0 && msg == taskbarCreatedMsg {
		// Explorer restarted; re-add the persistent tray icon so it doesn't vanish.
		h.trayAdded.Store(false)
		h.ensureTrayIconUI()
		return 0
	}

	switch msg {
	case wmInvokeUI:
		h.drainUIQueue()
		return 0

	case wmTrayCallback:
		h.handleTrayCallback(hwnd, lParam)
		return 0

	case wmActivateInstance:
		h.showAndFocusUI(hwnd)
		return 0

	case wmNCCalcSize:
		if !h.opts.NativeTitlebar && !h.fullscreen.Load() && wParam != 0 && lParam != 0 {
			var ncp nccalcSizeParams
			_, _, _ = procRtlMoveMemory.Call(
				uintptr(unsafe.Pointer(&ncp)),
				lParam,
				unsafe.Sizeof(ncp),
			)
			origTop := ncp.Rgrc[0].Top

			// Let DefWindowProcW compute native DPI-exact Left/Right/Bottom resize frames & maximized clamping.
			_, _, _ = procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)

			_, _, _ = procRtlMoveMemory.Call(
				uintptr(unsafe.Pointer(&ncp)),
				lParam,
				unsafe.Sizeof(ncp),
			)
			zoomed, _, _ := procIsZoomed.Call(hwnd)
			if zoomed != 0 {
				dpi := getWindowDPI(hwnd)
				ncp.Rgrc[0].Top = origTop + int32(getTopFrameThickness(dpi))
			} else {
				ncp.Rgrc[0].Top = origTop
			}
			_, _, _ = procRtlMoveMemory.Call(
				lParam,
				uintptr(unsafe.Pointer(&ncp)),
				unsafe.Sizeof(ncp),
			)
			return 0
		}

	case wmNCHitTest:
		if !h.opts.NativeTitlebar && !h.fullscreen.Load() {
			res, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			if res != htClient {
				return res
			}
			zoomed, _, _ := procIsZoomed.Call(hwnd)
			if zoomed == 0 {
				sx := signedLoword(lParam)
				sy := signedHiword(lParam)
				var rc winRect
				if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
					dpi := getWindowDPI(hwnd)
					topBand := int32(scaleForDPI(topResizeStripDIP+1, dpi))
					cornerBand := int32(scaleForDPI(12, dpi))
					if sy >= rc.Top && sy < rc.Top+topBand {
						if sx < rc.Left+cornerBand {
							return htTopLeft
						}
						if sx >= rc.Right-cornerBand {
							return htTopRight
						}
						return htTop
					}
				}
			}
			return htClient
		}

	case wmEraseBkgnd:
		var rc winRect
		if r, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
			brush := h.lightBrush
			if h.darkTheme.Load() {
				brush = h.darkBrush
			}
			if brush != 0 {
				_, _, _ = procFillRect.Call(wParam, uintptr(unsafe.Pointer(&rc)), brush)
				return 1
			}
		}

	case wmSize:
		if wParam == sizeMinimized {
			h.setForegroundUI(false)
			return 0
		}
		if wParam == sizeMaximized || wParam == sizeRestored {
			nowMax := wParam == sizeMaximized
			if prev := h.maximized.Swap(nowMax); prev != nowMax {
				h.updateTopResizePaddingUI(hwnd)
				h.emitWindowStateChanged()
			}
		}
		h.safeResizeUI()
		return 0

	case wmMove, wmMoving:
		if h.chromiumReady.Load() && h.chromium != nil && !h.closing.Load() {
			_ = h.chromium.NotifyParentWindowPositionChanged()
		}

	case wmDPIChanged:
		if lParam != 0 {
			var suggested winRect
			_, _, _ = procRtlMoveMemory.Call(
				uintptr(unsafe.Pointer(&suggested)),
				lParam,
				unsafe.Sizeof(suggested),
			)
			_, _, _ = procSetWindowPos.Call(
				hwnd,
				0,
				uintptr(suggested.Left),
				uintptr(suggested.Top),
				uintptr(suggested.Right-suggested.Left),
				uintptr(suggested.Bottom-suggested.Top),
				swpNoZOrder|swpNoActivate,
			)
		}
		h.updateTopResizePaddingUI(hwnd)
		h.safeResizeUI()
		return 0

	case wmGetMinMaxInfo:
		if lParam != 0 {
			var mmi minMaxInfo
			_, _, _ = procRtlMoveMemory.Call(
				uintptr(unsafe.Pointer(&mmi)),
				lParam,
				unsafe.Sizeof(mmi),
			)
			dpi := getWindowDPI(hwnd)
			mmi.PtMinTrackSize.X = int32(scaleForDPI(h.opts.MinWidth, dpi))
			mmi.PtMinTrackSize.Y = int32(scaleForDPI(h.opts.MinHeight, dpi))
			_, _, _ = procRtlMoveMemory.Call(
				lParam,
				uintptr(unsafe.Pointer(&mmi)),
				unsafe.Sizeof(mmi),
			)
			return 0
		}

	case wmActivate:
		active := loword(wParam) != waInactive && hiword(wParam) == 0 && isWindowVisible(hwnd)
		h.setForegroundUI(active)

	case wmSetFocus:
		// Defer MoveFocus outside synchronous WM_SETFOCUS delivery so closing a
		// modal Windows Open/Save file dialog never fails with RPC_E_CANTCALLOUT_ININPUTSYNCCALL.
		_ = h.postUI(func() {
			if !h.dialogActive.Load() {
				h.safeFocusChromiumUI(hwnd)
			}
		})

	case wmClose:
		// If MinimizeToTray is enabled and this isn't an explicit Quit/Shutdown, hide to tray cleanly.
		if h.minimizeToTray.Load() && !h.forceQuit.Load() && !h.opts.DisableTray {
			h.reportCurrentBounds(hwnd)
			h.ensureTrayIconUI()
			_, _, _ = procShowWindow.Call(hwnd, swHide)
			h.setForegroundUI(false)
			return 0
		}
		h.closing.Store(true)
		h.reportCurrentBounds(hwnd)
		h.removeTrayIcon()
		if h.opts.OnClose != nil {
			h.opts.OnClose()
		}
		h.closeWebViewController()
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		h.closed.Store(true)
		h.hwnd.Store(0)
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func ensureWindowClassRegistered(hInstance uintptr) error {
	classRegOnce.Do(func() {
		wndProcCB = windows.NewCallback(globalWndProc)
		classNamePtr, err := windows.UTF16PtrFromString(windowClassName)
		if err != nil {
			classRegErr = err
			return
		}
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			Style:         0, // Omit CS_HREDRAW|CS_VREDRAW to avoid WebView2 resize flicker/tearing.
			LpfnWndProc:   wndProcCB,
			HInstance:     hInstance,
			HCursor:       cursor,
			LpszClassName: classNamePtr,
		}
		atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			classRegErr = fmt.Errorf("win32: RegisterClassExW failed: %w", regErr)
		}
		if tcName, tcErr := windows.UTF16PtrFromString("TaskbarCreated"); tcErr == nil {
			if msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tcName))); msgID != 0 {
				taskbarCreatedMsg = uint32(msgID)
			}
		}
	})
	return classRegErr
}

func registerHostHWND(hwnd uintptr, h *Host) {
	hostsMu.Lock()
	hostsByHWND[hwnd] = h
	hostsMu.Unlock()
}

func unregisterHostHWND(hwnd uintptr) {
	hostsMu.Lock()
	delete(hostsByHWND, hwnd)
	hostsMu.Unlock()
}

func lookupHostHWND(hwnd uintptr) *Host {
	hostsMu.RLock()
	h := hostsByHWND[hwnd]
	hostsMu.RUnlock()
	if h != nil {
		return h
	}
	return creatingHost.Load()
}

func activeRegisteredHWND() uintptr {
	hostsMu.RLock()
	defer hostsMu.RUnlock()
	for hwnd := range hostsByHWND {
		if hwnd != 0 {
			if valid, _, _ := procIsWindow.Call(hwnd); valid != 0 {
				return hwnd
			}
		}
	}
	return 0
}

func globalWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) (ret uintptr) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[win32/wndproc] recovered panic on msg 0x%x: %v", msg, rec)
			ret, _, _ = procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		}
	}()
	if h := lookupHostHWND(hwnd); h != nil {
		return h.handleWndProc(hwnd, msg, wParam, lParam)
	}
	ret, _, _ = procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

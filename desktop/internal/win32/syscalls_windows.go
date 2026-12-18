//go:build windows

// Package win32 implements native Windows 11 OS integration, Win32 windowing,
// WebView2 lifecycle management, navigation guards, DWM theme sync, native
// dialogs, system tray, single-instance activation, window screenshot capture,
// and a headless host for Paragrav Desktop.
//
// Every implementation in this package compiles cleanly with CGO_ENABLED=0
// using golang.org/x/sys/windows and github.com/wailsapp/go-webview2/pkg/edge.
package win32

import (
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	modGdi32    = windows.NewLazySystemDLL("gdi32.dll")
	modDwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	modShcore   = windows.NewLazySystemDLL("shcore.dll")
	modShell32  = windows.NewLazySystemDLL("shell32.dll")
	modOle32    = windows.NewLazySystemDLL("ole32.dll")
	modComdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
	modAdvapi32 = windows.NewLazySystemDLL("advapi32.dll")

	// user32.dll
	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = modUser32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	procGetDpiForSystem               = modUser32.NewProc("GetDpiForSystem")
	procGetSystemMetrics              = modUser32.NewProc("GetSystemMetrics")
	procGetSystemMetricsForDpi        = modUser32.NewProc("GetSystemMetricsForDpi")
	procRegisterClassExW              = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW               = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW                = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow                 = modUser32.NewProc("DestroyWindow")
	procShowWindow                    = modUser32.NewProc("ShowWindow")
	procUpdateWindow                  = modUser32.NewProc("UpdateWindow")
	procInvalidateRect                = modUser32.NewProc("InvalidateRect")
	procGetMessageW                   = modUser32.NewProc("GetMessageW")
	procTranslateMessage              = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW              = modUser32.NewProc("DispatchMessageW")
	procPostMessageW                  = modUser32.NewProc("PostMessageW")
	procSendMessageW                  = modUser32.NewProc("SendMessageW")
	procPostQuitMessage               = modUser32.NewProc("PostQuitMessage")
	procRegisterWindowMessageW        = modUser32.NewProc("RegisterWindowMessageW")
	procLoadCursorW                   = modUser32.NewProc("LoadCursorW")
	procGetClientRect                 = modUser32.NewProc("GetClientRect")
	procGetWindowRect                 = modUser32.NewProc("GetWindowRect")
	procSetWindowPos                  = modUser32.NewProc("SetWindowPos")
	procGetWindowPlacement            = modUser32.NewProc("GetWindowPlacement")
	procSetWindowPlacement            = modUser32.NewProc("SetWindowPlacement")
	procGetWindowLongPtrW             = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW             = modUser32.NewProc("SetWindowLongPtrW")
	procMonitorFromRect               = modUser32.NewProc("MonitorFromRect")
	procMonitorFromWindow             = modUser32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW               = modUser32.NewProc("GetMonitorInfoW")
	procIsZoomed                      = modUser32.NewProc("IsZoomed")
	procIsIconic                      = modUser32.NewProc("IsIconic")
	procIsWindow                      = modUser32.NewProc("IsWindow")
	procIsWindowVisible               = modUser32.NewProc("IsWindowVisible")
	procGetForegroundWindow           = modUser32.NewProc("GetForegroundWindow")
	procSetForegroundWindow           = modUser32.NewProc("SetForegroundWindow")
	procFlashWindowEx                 = modUser32.NewProc("FlashWindowEx")
	procReleaseCapture                = modUser32.NewProc("ReleaseCapture")
	procGetKeyState                   = modUser32.NewProc("GetKeyState")
	procGetCursorPos                  = modUser32.NewProc("GetCursorPos")
	procCreatePopupMenu               = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = modUser32.NewProc("AppendMenuW")
	procSetMenuDefaultItem            = modUser32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenuEx              = modUser32.NewProc("TrackPopupMenuEx")
	procDestroyMenu                   = modUser32.NewProc("DestroyMenu")
	procFillRect                      = modUser32.NewProc("FillRect")
	procGetDC                         = modUser32.NewProc("GetDC")
	procReleaseDC                     = modUser32.NewProc("ReleaseDC")
	procPrintWindow                   = modUser32.NewProc("PrintWindow")
	procCreateIconFromResourceEx      = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon                   = modUser32.NewProc("DestroyIcon")
	procOpenClipboard                 = modUser32.NewProc("OpenClipboard")
	procCloseClipboard                = modUser32.NewProc("CloseClipboard")
	procEmptyClipboard                = modUser32.NewProc("EmptyClipboard")
	procIsClipboardFormatAvailable    = modUser32.NewProc("IsClipboardFormatAvailable")
	procGetClipboardData              = modUser32.NewProc("GetClipboardData")
	procSetClipboardData              = modUser32.NewProc("SetClipboardData")

	// kernel32.dll
	procGetModuleHandleW     = modKernel32.NewProc("GetModuleHandleW")
	procSetThreadExecutionSt = modKernel32.NewProc("SetThreadExecutionState")
	procGlobalAlloc          = modKernel32.NewProc("GlobalAlloc")
	procGlobalFree           = modKernel32.NewProc("GlobalFree")
	procGlobalLock           = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock         = modKernel32.NewProc("GlobalUnlock")
	procLstrlenW             = modKernel32.NewProc("lstrlenW")
	procRtlMoveMemory        = modKernel32.NewProc("RtlMoveMemory")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemPowerStatus = modKernel32.NewProc("GetSystemPowerStatus")

	// gdi32.dll
	procCreateSolidBrush   = modGdi32.NewProc("CreateSolidBrush")
	procDeleteObject       = modGdi32.NewProc("DeleteObject")
	procCreateCompatibleDC = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection   = modGdi32.NewProc("CreateDIBSection")
	procSelectObject       = modGdi32.NewProc("SelectObject")
	procBitBlt             = modGdi32.NewProc("BitBlt")
	procGdiFlush           = modGdi32.NewProc("GdiFlush")

	// dwmapi.dll
	procDwmSetWindowAttribute       = modDwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrameIntoClientArea = modDwmapi.NewProc("DwmExtendFrameIntoClientArea")

	// shcore.dll
	procSetProcessDpiAwareness = modShcore.NewProc("SetProcessDpiAwareness")
	procGetDpiForMonitor       = modShcore.NewProc("GetDpiForMonitor")

	// shell32.dll
	procShellExecuteW               = modShell32.NewProc("ShellExecuteW")
	procSHCreateItemFromParsingName = modShell32.NewProc("SHCreateItemFromParsingName")
	procShellNotifyIconW            = modShell32.NewProc("Shell_NotifyIconW")

	// ole32.dll
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")

	// comdlg32.dll
	procGetOpenFileNameW = modComdlg32.NewProc("GetOpenFileNameW")

	// advapi32.dll
	procRegNotifyChangeKeyValue = modAdvapi32.NewProc("RegNotifyChangeKeyValue")
)

// Win32 window message & hit-test constants.
const (
	wmNull             = 0x0000
	wmDestroy          = 0x0002
	wmMove             = 0x0003
	wmSize             = 0x0005
	wmActivate         = 0x0006
	wmSetFocus         = 0x0007
	wmClose            = 0x0010
	wmEraseBkgnd       = 0x0014
	wmGetMinMaxInfo    = 0x0024
	wmContextMenu      = 0x007B
	wmSetIcon          = 0x0080
	wmNCCalcSize       = 0x0083
	wmNCHitTest        = 0x0084
	wmNCLButtonDown    = 0x00A1
	wmLButtonUp        = 0x0202
	wmLButtonDblClk    = 0x0203
	wmRButtonUp        = 0x0205
	wmMoving           = 0x0216
	wmDPIChanged       = 0x02E0
	wmUser             = 0x0400
	wmApp              = 0x8000
	wmInvokeUI         = wmApp + 1
	wmTrayCallback     = wmApp + 2
	wmActivateInstance = wmApp + 3

	// Shell_NotifyIcon balloon/toast callback events (lParam LOWORD).
	ninBalloonShow      = wmUser + 2 // 0x0402
	ninBalloonHide      = wmUser + 3 // 0x0403
	ninBalloonTimeout   = wmUser + 4 // 0x0404
	ninBalloonUserClick = wmUser + 5 // 0x0405

	// FlashWindowEx flags.
	flashwStop      = 0x00000000
	flashwCaption   = 0x00000001
	flashwTray      = 0x00000002
	flashwAll       = 0x00000003
	flashwTimer     = 0x00000004
	flashwTimerNoFg = 0x0000000C

	waInactive = 0

	// WM_NCHITTEST return values.
	htClient   = 1
	htCaption  = 2
	htTop      = 12
	htTopLeft  = 13
	htTopRight = 14

	// WM_SIZE wParam values.
	sizeRestored  = 0
	sizeMinimized = 1
	sizeMaximized = 2

	iconSmall = 0
	iconBig   = 1

	wsOverlappedWindow = 0x00CF0000
	wsPopup            = 0x80000000
	wsVisible          = 0x10000000
	wsClipChildren     = 0x02000000
	wsClipSiblings     = 0x04000000

	gwlStyle = ^uintptr(15) // -16 (GWL_STYLE)

	csHRedraw = 0x0002
	csVRedraw = 0x0001

	swHide           = 0
	swShowMaximized  = 3
	swShowNoActivate = 4
	swShow           = 5
	swMinimize       = 6
	swRestore        = 9

	swpNoSize        = 0x0001
	swpNoMove        = 0x0002
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpFrameChanged  = 0x0020
	swpNoOwnerZOrder = 0x0200

	hwndTop = 0

	monitorDefaultToNearest = 0x00000002

	idcArrow = 32512

	smCXScreen       = 0
	smCYScreen       = 1
	smCXFrame        = 32
	smCYFrame        = 33
	smCXPaddedBorder = 92

	// Virtual key codes for desktop accelerators.
	vkControl   = 0x11
	vkMenu      = 0x12 // Alt
	vkShift     = 0x10
	vkLeft      = 0x25
	vkRight     = 0x27
	vk0         = 0x30
	vkB         = 0x42
	vkI         = 0x49
	vkK         = 0x4B
	vkN         = 0x4E
	vkNumpad0   = 0x60
	vkAdd       = 0x6B
	vkSubtract  = 0x6D
	vkF11       = 0x7A
	vkF12       = 0x7B
	vkOEMPlus   = 0xBB // = / +
	vkOEMComma  = 0xBC // ,
	vkOEMMinus  = 0xBD // -
	vkOEM2      = 0xBF // / ?
	vkOEM5      = 0xDC // \ |

	// Menu flags.
	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfPopup     = 0x00000010
	mfSeparator = 0x00000800
	tpmRightBtn = 0x0002
	tpmNonotify = 0x0080
	tpmRetCmd   = 0x0100

	// DPI awareness contexts.
	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
	processPerMonitorDPIAware            = 2
	mdtEffectiveDPI                      = 0

	// DWM attributes.
	dwmwaUseImmersiveDarkMode        = 20
	dwmwaUseImmersiveDarkModePre20H1 = 19
	dwmwaWindowCornerPreference      = 33
	dwmwaBorderColor                 = 34
	dwmwaCaptionColor                = 35
	dwmwaTextColor                   = 36
	dwmwcpRound                      = 2

	// Execution state flags.
	esContinuous      = 0x80000000
	esDisplayRequired = 0x00000002
	esSystemRequired  = 0x00000001

	// Clipboard / Global memory constants.
	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	// GDI / Capture constants.
	dibRGBColors        = 0
	biRGB               = 0
	srccopy             = 0x00CC0020
	captureblt          = 0x40000000
	pwRenderFullContent = 0x00000002

	// COM constants.
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1

	// Registry notification filter.
	regNotifyChangeLastSet = 0x00000004

	// Shell_NotifyIcon constants.
	nimAdd        = 0x00000000
	nimModify     = 0x00000001
	nimDelete     = 0x00000002
	nifMessage    = 0x00000001
	nifIcon       = 0x00000002
	nifTip        = 0x00000004
	nifInfo       = 0x00000010
	niifNone      = 0x00000000
	niifInfo      = 0x00000001
	niifWarning   = 0x00000002
	niifError     = 0x00000003
	niifUser      = 0x00000004
	niifNoSound   = 0x00000010
	niifLargeIcon = 0x00000020
	niifRespectQT = 0x00000080

	// Paragrav surface RGB colors (exact match with web/src theme tokens).
	// Dark surface: #131314; Light surface: #FBF9F7.
	darkBgR, darkBgG, darkBgB             uint8 = 0x13, 0x13, 0x14
	lightBgR, lightBgG, lightBgB          uint8 = 0xFB, 0xF9, 0xF7
	darkBorderR, darkBorderG, darkBorderB uint8 = 0x2C, 0x2C, 0x2E
	lightBorderR, lightBorderG, lightBorderB uint8 = 0xD9, 0xD7, 0xD4
)

type winPoint struct {
	X int32
	Y int32
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type dwmMargins struct {
	CxLeftWidth    int32
	CxRightWidth   int32
	CyTopHeight    int32
	CyBottomHeight int32
}

type nccalcSizeParams struct {
	Rgrc  [3]winRect
	Lppos uintptr
}

type windowPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    winPoint
	PtMaxPosition    winPoint
	RcNormalPosition winRect
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type minMaxInfo struct {
	PtReserved     winPoint
	PtMaxSize      winPoint
	PtMaxPosition  winPoint
	PtMinTrackSize winPoint
	PtMaxTrackSize winPoint
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UTimeoutOrVer    uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type flashWInfo struct {
	CbSize    uint32
	Hwnd      uintptr
	DwFlags   uint32
	UCount    uint32
	DwTimeout uint32
}

type openFileNameW struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        unsafe.Pointer
	DwReserved        uint32
	FlagsEx           uint32
}

// colorRef constructs a Win32 COLORREF (0x00BBGGRR).
func colorRef(r, g, b uint8) uint32 {
	return uint32(r) | (uint32(g) << 8) | (uint32(b) << 16)
}

func themeBackgroundRGB(dark bool) (uint8, uint8, uint8) {
	if dark {
		return darkBgR, darkBgG, darkBgB
	}
	return lightBgR, lightBgG, lightBgB
}

func themeBorderColorRef(dark bool) uint32 {
	if dark {
		return colorRef(darkBorderR, darkBorderG, darkBorderB)
	}
	return colorRef(lightBorderR, lightBorderG, lightBorderB)
}

func loword(v uintptr) uint16 {
	return uint16(v & 0xFFFF)
}

func hiword(v uintptr) uint16 {
	return uint16((v >> 16) & 0xFFFF)
}

func signedLoword(v uintptr) int32 {
	return int32(int16(v & 0xFFFF))
}

func signedHiword(v uintptr) int32 {
	return int32(int16((v >> 16) & 0xFFFF))
}

func isKeyDown(vk int) bool {
	state, _, _ := procGetKeyState.Call(uintptr(vk))
	return (uint16(state) & 0x8000) != 0
}

func getWindowDPI(hwnd uintptr) uint32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi >= 96 {
			return uint32(dpi)
		}
	}
	if procGetDpiForSystem.Find() == nil {
		dpi, _, _ := procGetDpiForSystem.Call()
		if dpi >= 96 {
			return uint32(dpi)
		}
	}
	return 96
}

func getMonitorDPIForRect(probe winRect) uint32 {
	if procMonitorFromRect.Find() == nil && procGetDpiForMonitor.Find() == nil {
		hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&probe)), monitorDefaultToNearest)
		if hMon != 0 {
			var dpiX, dpiY uint32
			hr, _, _ := procGetDpiForMonitor.Call(
				hMon,
				mdtEffectiveDPI,
				uintptr(unsafe.Pointer(&dpiX)),
				uintptr(unsafe.Pointer(&dpiY)),
			)
			if hr == 0 && dpiX >= 96 {
				return dpiX
			}
		}
	}
	return getWindowDPI(0)
}

func scaleForDPI(px int, dpi uint32) int {
	if dpi == 0 || dpi == 96 {
		return px
	}
	return int(math.Round(float64(px) * float64(dpi) / 96.0))
}

func unscaleForDPI(px int, dpi uint32) int {
	if dpi == 0 || dpi == 96 {
		return px
	}
	return int(math.Round(float64(px) * 96.0 / float64(dpi)))
}

func getSystemMetricForDPI(index int, dpi uint32) int {
	if dpi >= 96 && procGetSystemMetricsForDpi.Find() == nil {
		v, _, _ := procGetSystemMetricsForDpi.Call(uintptr(index), uintptr(dpi))
		return int(v)
	}
	v, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(v)
}

func getTopFrameThickness(dpi uint32) int {
	cy := getSystemMetricForDPI(smCYFrame, dpi)
	pad := getSystemMetricForDPI(smCXPaddedBorder, dpi)
	total := cy + pad
	if total <= 0 {
		return 8
	}
	return total
}

//go:build windows

package win32

import (
	"context"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const personalizeKeyPath = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`

var dpiInitOnce sync.Once

// EnablePerMonitorV2DPI enables Per-Monitor DPI v2 awareness for the current
// process so Win32 chrome, dialogs, and WebView2 render crisply at any Windows
// scaling factor (e.g. 125%, 150%, 200%). Safe to call multiple times.
func EnablePerMonitorV2DPI() {
	dpiInitOnce.Do(func() {
		if procSetProcessDpiAwarenessContext.Find() == nil {
			r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2)
			if r != 0 {
				return
			}
		}
		if procSetProcessDpiAwareness.Find() == nil {
			hr, _, _ := procSetProcessDpiAwareness.Call(processPerMonitorDPIAware)
			if hr == 0 {
				return
			}
		}
		if procSetProcessDPIAware.Find() == nil {
			_, _, _ = procSetProcessDPIAware.Call()
		}
	})
}

// ReadSystemTheme queries Windows' current app theme preference from
// HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize\AppsUseLightTheme.
// Returns "light" when AppsUseLightTheme == 1, or "dark" when 0 or unavailable.
func ReadSystemTheme() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return "dark"
	}
	defer k.Close()

	val, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return "dark"
	}
	if val != 0 {
		return "light"
	}
	return "dark"
}

// ApplyDWMTitleBarTheme configures the Windows 11/10 native title bar dark
// mode, matching Paragrav caption background color, rounded corners, and subtle
// themed border color on hwnd.
func ApplyDWMTitleBarTheme(hwnd uintptr, dark bool) {
	ApplyDWMWindowPolish(hwnd, dark, true)
}

// ApplyDWMWindowPolish configures Windows 11 DWM attributes for either
// Option A (hybrid borderless-top chrome with native Win11 rounded corners,
// drop shadow, and themed 1px border) or Option B (native Win11 caption bar).
func ApplyDWMWindowPolish(hwnd uintptr, dark bool, nativeTitlebar bool) {
	if hwnd == 0 || procDwmSetWindowAttribute.Find() != nil {
		return
	}

	var darkVal uint32
	if dark {
		darkVal = 1
	}

	hr, _, _ := procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaUseImmersiveDarkMode,
		uintptr(unsafe.Pointer(&darkVal)),
		unsafe.Sizeof(darkVal),
	)
	if hr != 0 {
		// Fallback for older Windows 10 builds (< 20H1).
		_, _, _ = procDwmSetWindowAttribute.Call(
			hwnd,
			dwmwaUseImmersiveDarkModePre20H1,
			uintptr(unsafe.Pointer(&darkVal)),
			unsafe.Sizeof(darkVal),
		)
	}

	// Native Windows 11 rounded corners.
	cornerPref := uint32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaWindowCornerPreference,
		uintptr(unsafe.Pointer(&cornerPref)),
		unsafe.Sizeof(cornerPref),
	)

	// Subtle themed 1px border matching Paragrav Gemini 2026 Dark/Light palette.
	borderColor := themeBorderColorRef(dark)
	_, _, _ = procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaBorderColor,
		uintptr(unsafe.Pointer(&borderColor)),
		unsafe.Sizeof(borderColor),
	)

	// On Windows 11 22000+, tint caption & text colors for native titlebar / task-switcher consistency.
	r, g, b := themeBackgroundRGB(dark)
	captionColor := colorRef(r, g, b)
	_, _, _ = procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaCaptionColor,
		uintptr(unsafe.Pointer(&captionColor)),
		unsafe.Sizeof(captionColor),
	)

	var textColor uint32
	if dark {
		textColor = colorRef(0xE3, 0xE3, 0xE3)
	} else {
		textColor = colorRef(0x1F, 0x1F, 0x1F)
	}
	_, _, _ = procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaTextColor,
		uintptr(unsafe.Pointer(&textColor)),
		unsafe.Sizeof(textColor),
	)

	// Under Option A (custom integrated titlebar), extend a 1px DWM frame margin
	// so Windows 11 preserves native drop shadow and crisp rounded top corners.
	if !nativeTitlebar && procDwmExtendFrameIntoClientArea.Find() == nil {
		margins := dwmMargins{
			CxLeftWidth:    0,
			CxRightWidth:   0,
			CyTopHeight:    1,
			CyBottomHeight: 0,
		}
		_, _, _ = procDwmExtendFrameIntoClientArea.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	}
}

// WatchSystemTheme monitors HKCU Personalize registry changes via
// RegNotifyChangeKeyValue and invokes onChange whenever ReadSystemTheme()
// flips between "dark" and "light". It exits cleanly when ctx is cancelled.
func WatchSystemTheme(ctx context.Context, onChange func(theme string)) (stop func()) {
	watchCtx, cancel := context.WithCancel(ctx)
	if onChange == nil {
		return cancel
	}

	done := make(chan struct{})
	go func() {
		defer close(done)

		k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKeyPath, registry.NOTIFY|registry.QUERY_VALUE)
		if err != nil {
			return
		}
		defer k.Close()

		notifyEv, err := windows.CreateEvent(nil, 0, 0, nil)
		if err != nil {
			return
		}
		defer windows.CloseHandle(notifyEv)

		stopEv, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return
		}
		defer windows.CloseHandle(stopEv)

		stopWake := context.AfterFunc(watchCtx, func() {
			_ = windows.SetEvent(stopEv)
		})
		defer stopWake()

		lastTheme := ReadSystemTheme()
		handles := []windows.Handle{stopEv, notifyEv}

		for {
			if watchCtx.Err() != nil {
				return
			}

			r, _, _ := procRegNotifyChangeKeyValue.Call(
				uintptr(k),
				0, // bWatchSubtree = FALSE
				regNotifyChangeLastSet,
				uintptr(notifyEv),
				1, // fAsynchronous = TRUE
			)
			if r != 0 {
				return
			}

			event, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil || event == windows.WAIT_OBJECT_0 {
				return
			}
			if event != windows.WAIT_OBJECT_0+1 {
				return
			}

			nextTheme := ReadSystemTheme()
			if nextTheme != lastTheme {
				lastTheme = nextTheme
				onChange(nextTheme)
			}
		}
	}()

	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			cancel()
			<-done
		})
	}
}

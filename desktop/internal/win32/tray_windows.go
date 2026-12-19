//go:build windows

package win32

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TrayState describes dynamic menu checkmark/label state queried right before
// the native Windows tray right-click menu pops up.
type TrayState struct {
	ThemeMode      string // "system" | "dark" | "light"
	IsStandalone   bool
	MinimizeToTray bool
	Visible        bool
}

// Canonical tray menu action identifiers passed to WindowOptions.OnTrayAction.
const (
	TrayActionToggleVisible        = "toggle-visible"
	TrayActionNewConversation      = "new-conversation"
	TrayActionThemeSystem          = "theme-system"
	TrayActionThemeDark            = "theme-dark"
	TrayActionThemeLight           = "theme-light"
	TrayActionOpenWorkspace        = "open-workspace"
	TrayActionToggleMode           = "toggle-mode"
	TrayActionOpenDevTools         = "open-devtools"
	TrayActionRestartCore          = "restart-core"
	TrayActionToggleMinimizeToTray = "toggle-minimize-to-tray"
	TrayActionQuit                 = "quit"
)

const (
	trayCmdShowHide        uintptr = 1001
	trayCmdNewChat         uintptr = 1002
	trayCmdThemeSystem     uintptr = 1003
	trayCmdThemeDark       uintptr = 1004
	trayCmdThemeLight      uintptr = 1005
	trayCmdOpenWorkspace   uintptr = 1006
	trayCmdToggleMode      uintptr = 1007
	trayCmdOpenDevTools    uintptr = 1008
	trayCmdRestartCore     uintptr = 1009
	trayCmdMinimizeToTray  uintptr = 1010
	trayCmdQuit            uintptr = 1011
)

func (h *Host) ensureTrayIconUI() {
	if h.opts.DisableTray || h.closed.Load() {
		return
	}
	hwnd := h.hwnd.Load()
	if hwnd == 0 || h.trayAdded.Load() {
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

	nid.UFlags = nifMessage | nifTip
	if nid.HIcon != 0 {
		nid.UFlags |= nifIcon
	}
	if r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); r != 0 {
		h.trayAdded.Store(true)
	}
}

func (h *Host) handleTrayCallback(hwnd uintptr, lParam uintptr) {
	event := loword(lParam)
	switch uint32(event) {
	case wmLButtonUp, wmLButtonDblClk:
		h.showAndFocusUI(hwnd)
	case wmRButtonUp, wmContextMenu:
		h.showTrayContextMenuUI(hwnd)
	case ninBalloonUserClick:
		h.handleNotificationClickUI(hwnd)
	}
}

func (h *Host) handleNotificationClickUI(hwnd uintptr) {
	h.showAndFocusUI(hwnd)
	h.dispatchNotificationClick(h.ActiveNotificationTag())
}

func (h *Host) showTrayContextMenuUI(hwnd uintptr) {
	if hwnd == 0 || h.closed.Load() {
		return
	}

	state := TrayState{
		ThemeMode:      "system",
		MinimizeToTray: h.minimizeToTray.Load(),
		Visible:        isWindowVisible(hwnd),
	}
	if h.opts.OnQueryTrayState != nil {
		state = h.opts.OnQueryTrayState()
		state.Visible = isWindowVisible(hwnd)
	}

	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	showHideLabel := "Show Paragrav"
	if state.Visible {
		showHideLabel = "Hide Paragrav"
	}
	appendMenuString(menu, mfString, trayCmdShowHide, showHideLabel)
	_, _, _ = procSetMenuDefaultItem.Call(menu, trayCmdShowHide, 0)
	appendMenuString(menu, mfString, trayCmdNewChat, "New Conversation\tCtrl+N")
	appendMenuSeparator(menu)

	// Theme submenu with radio/check state.
	themeMenu, _, _ := procCreatePopupMenu.Call()
	if themeMenu != 0 {
		themeMode := strings.ToLower(strings.TrimSpace(state.ThemeMode))
		appendMenuString(menuOr(themeMenu), checkedFlag(themeMode == "system" || themeMode == ""), trayCmdThemeSystem, "System")
		appendMenuString(menuOr(themeMenu), checkedFlag(themeMode == "dark"), trayCmdThemeDark, "Dark")
		appendMenuString(menuOr(themeMenu), checkedFlag(themeMode == "light"), trayCmdThemeLight, "Light")
		appendMenuPopup(menu, themeMenu, "Theme")
	}

	appendMenuString(menu, mfString, trayCmdOpenWorkspace, "Open Workspace Folder")
	modeLabel := "Open Standalone Mode"
	if state.IsStandalone {
		modeLabel = "Switch to Core Workbench"
	}
	appendMenuString(menu, mfString, trayCmdToggleMode, modeLabel)
	appendMenuString(menu, mfString, trayCmdOpenDevTools, "Open DevTools\tF12")
	appendMenuString(menu, mfString, trayCmdRestartCore, "Restart Core Engine")
	appendMenuSeparator(menu)
	appendMenuString(menu, checkedFlag(state.MinimizeToTray), trayCmdMinimizeToTray, "Minimize to Tray on Close")
	appendMenuString(menu, mfString, trayCmdQuit, "Quit Paragrav")

	// SetForegroundWindow is mandatory before TrackPopupMenuEx so clicking outside dismisses the menu.
	_, _, _ = procSetForegroundWindow.Call(hwnd)

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	cmd, _, _ := procTrackPopupMenuEx.Call(
		menu,
		tpmRetCmd|tpmNonotify|tpmRightBtn,
		uintptr(pt.X),
		uintptr(pt.Y),
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)

	if cmd == 0 {
		return
	}
	h.dispatchTrayCommandUI(hwnd, cmd)
}

func (h *Host) dispatchTrayCommandUI(hwnd uintptr, cmd uintptr) {
	switch cmd {
	case trayCmdShowHide:
		if isWindowVisible(hwnd) {
			_, _, _ = procShowWindow.Call(hwnd, swHide)
			h.setForegroundUI(false)
		} else {
			h.showAndFocusUI(hwnd)
		}
		h.notifyTrayAction(TrayActionToggleVisible)
	case trayCmdNewChat:
		h.showAndFocusUI(hwnd)
		h.dispatchShortcut("new-conversation")
		h.notifyTrayAction(TrayActionNewConversation)
	case trayCmdThemeSystem:
		h.notifyTrayAction(TrayActionThemeSystem)
	case trayCmdThemeDark:
		h.notifyTrayAction(TrayActionThemeDark)
	case trayCmdThemeLight:
		h.notifyTrayAction(TrayActionThemeLight)
	case trayCmdOpenWorkspace:
		h.notifyTrayAction(TrayActionOpenWorkspace)
	case trayCmdToggleMode:
		h.showAndFocusUI(hwnd)
		h.notifyTrayAction(TrayActionToggleMode)
	case trayCmdOpenDevTools:
		h.showAndFocusUI(hwnd)
		if h.chromiumReady.Load() && h.chromium != nil {
			h.chromium.OpenDevToolsWindow()
		}
		h.notifyTrayAction(TrayActionOpenDevTools)
	case trayCmdRestartCore:
		h.notifyTrayAction(TrayActionRestartCore)
	case trayCmdMinimizeToTray:
		next := !h.minimizeToTray.Load()
		h.minimizeToTray.Store(next)
		h.emitWindowStateChanged()
		h.notifyTrayAction(TrayActionToggleMinimizeToTray)
	case trayCmdQuit:
		h.notifyTrayAction(TrayActionQuit)
		h.Quit()
	}
}

func (h *Host) notifyTrayAction(action string) {
	if h.opts.OnTrayAction != nil {
		go h.opts.OnTrayAction(action)
	}
}

func isWindowVisible(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	v, _, _ := procIsWindowVisible.Call(hwnd)
	return v != 0
}

func checkedFlag(checked bool) uintptr {
	if checked {
		return mfString | mfChecked
	}
	return mfString
}

func menuOr(m uintptr) uintptr { return m }

func appendMenuString(menu, flags, id uintptr, label string) {
	ptr, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func appendMenuPopup(menu, subMenu uintptr, label string) {
	ptr, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(menu, mfPopup|mfString, subMenu, uintptr(unsafe.Pointer(ptr)))
}

func appendMenuSeparator(menu uintptr) {
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
}

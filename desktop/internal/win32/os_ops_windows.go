//go:build windows

package win32

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"paragrav-desktop/internal/contracts"
)

const (
	maxClipboardRunes = 256_000
	hresultCancelled  = 0x800704C7       // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	hresultAbort      = 0x80004004       // E_ABORT

	fosNoChangeDir     = 0x00000008
	fosPickFolders     = 0x00000020
	fosForceFileSystem = 0x00000040
	fosPathMustExist   = 0x00000800
	fosFileMustExist   = 0x00001000

	sigdnFileSysPath = 0x80058000

	ofnFileMustExist = 0x00001000
	ofnPathMustExist = 0x00000800
	ofnNoChangeDir   = 0x00000008
	ofnExplorer      = 0x00080000
)

var (
	clsidFileOpenDialog = windows.GUID{
		Data1: 0xDC1C5A9C,
		Data2: 0xE88A,
		Data3: 0x4DDE,
		Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7},
	}
	iidIFileOpenDialog = windows.GUID{
		Data1: 0xD57C7288,
		Data2: 0xD4AD,
		Data3: 0x4768,
		Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60},
	}
	iidIShellItem = windows.GUID{
		Data1: 0x43826D1E,
		Data2: 0xE718,
		Data3: 0x42EE,
		Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE},
	}
)

type comdlgFilterSpec struct {
	Name *uint16
	Spec *uint16
}

type comInterface struct {
	vtbl *[32]uintptr
}

type fileDialogResult struct {
	path string
	err  error
}

type keepScreenReq struct {
	enabled bool
	errCh   chan error
}

var (
	keepScreenOnce sync.Once
	keepScreenCh   chan keepScreenReq
)

// SetKeepScreenOn toggles Windows display/system sleep prevention on a single
// dedicated OS-locked thread so SetThreadExecutionState's per-thread affinity
// guarantees SetKeepScreenOn(false) always clears the flag set by true.
func SetKeepScreenOn(enabled bool) error {
	keepScreenOnce.Do(func() {
		keepScreenCh = make(chan keepScreenReq, 8)
		go func() {
			runtime.LockOSThread()
			for req := range keepScreenCh {
				flags := uintptr(esContinuous)
				if req.enabled {
					flags |= esDisplayRequired | esSystemRequired
				}
				prev, _, err := procSetThreadExecutionSt.Call(flags)
				if prev == 0 {
					req.errCh <- fmt.Errorf("win32: SetThreadExecutionState failed: %w", err)
				} else {
					req.errCh <- nil
				}
			}
		}()
	})
	errCh := make(chan error, 1)
	keepScreenCh <- keepScreenReq{enabled: enabled, errCh: errCh}
	return <-errCh
}

// clampClipboardText enforces the Paragrav 256,000-rune clipboard safety cap.
func clampClipboardText(s string) string {
	if utf8.RuneCountInString(s) <= maxClipboardRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxClipboardRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func openClipboardWithRetry() error {
	var lastErr error
	for i := 0; i < 6; i++ {
		r, _, err := procOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		lastErr = err
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("win32: OpenClipboard failed: %w", lastErr)
}

// ReadClipboard reads Unicode text from the Windows clipboard.
func ReadClipboard() (string, error) {
	if err := openClipboardWithRetry(); err != nil {
		return "", err
	}
	defer procCloseClipboard.Call()

	avail, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText)
	if avail == 0 {
		return "", nil
	}

	hMem, _, err := procGetClipboardData.Call(cfUnicodeText)
	if hMem == 0 {
		return "", fmt.Errorf("win32: GetClipboardData failed: %w", err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return "", fmt.Errorf("win32: GlobalLock failed: %w", err)
	}
	defer procGlobalUnlock.Call(hMem)

	text := utf16AddrToString(ptr, maxClipboardRunes+1)
	return clampClipboardText(text), nil
}

// utf16AddrToString reads a NUL-terminated UTF-16 string from a Win32 heap address
// (such as GlobalLock) safely within maxUnits without triggering go vet unsafeptr.
func utf16AddrToString(addr uintptr, maxUnits int) string {
	if addr == 0 || maxUnits <= 0 {
		return ""
	}
	// Use lstrlenW to get exact UTF-16 code unit count via kernel32, then RtlMoveMemory into a Go slice.
	n, _, _ := procLstrlenW.Call(addr)
	length := int(n)
	if length <= 0 {
		return ""
	}
	if length > maxUnits {
		length = maxUnits
	}
	buf := make([]uint16, length)
	_, _, _ = procRtlMoveMemory.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		addr,
		uintptr(length*2),
	)
	return windows.UTF16ToString(buf)
}

// WriteClipboard writes Unicode text to the Windows clipboard (clamped to 256k runes).
func WriteClipboard(text string) error {
	text = clampClipboardText(text)
	u16, err := windows.UTF16FromString(text)
	if err != nil {
		// Strip embedded NUL runes if present so clipboard write succeeds cleanly.
		cleaned := strings.ReplaceAll(text, "\x00", "")
		u16, err = windows.UTF16FromString(cleaned)
		if err != nil {
			return fmt.Errorf("win32: encode clipboard utf16: %w", err)
		}
	}

	byteLen := uintptr(len(u16) * 2)
	hMem, _, allocErr := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return fmt.Errorf("win32: GlobalAlloc failed: %w", allocErr)
	}

	ptr, _, lockErr := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("win32: GlobalLock failed: %w", lockErr)
	}

	_, _, _ = procRtlMoveMemory.Call(
		ptr,
		uintptr(unsafe.Pointer(&u16[0])),
		byteLen,
	)
	_, _, _ = procGlobalUnlock.Call(hMem)

	if err := openClipboardWithRetry(); err != nil {
		_, _, _ = procGlobalFree.Call(hMem)
		return err
	}
	defer procCloseClipboard.Call()

	if r, _, emptyErr := procEmptyClipboard.Call(); r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("win32: EmptyClipboard failed: %w", emptyErr)
	}

	// On success Windows takes ownership of hMem; only free on failure.
	if r, _, setErr := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("win32: SetClipboardData failed: %w", setErr)
	}
	return nil
}

// SanitizeExternalURL validates that rawURL is a clean http:// or https:// URL
// free of control characters and with a non-empty host.
func SanitizeExternalURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("win32: empty URL")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("win32: URL contains control characters")
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("win32: invalid URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("win32: blocked external URL scheme %q (only http/https allowed)", parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", errors.New("win32: external URL missing host")
	}
	return parsed.String(), nil
}

// OpenExternalURL opens a validated http(s):// URL in the user's default browser.
func OpenExternalURL(rawURL string) error {
	cleanURL, err := SanitizeExternalURL(rawURL)
	if err != nil {
		return err
	}
	return shellExecuteOpen(cleanURL)
}

// NormalizeLocalFilePath converts a Windows path or file:/// URI into a clean
// absolute Windows filesystem path and rejects non-file URI schemes or control chars.
func NormalizeLocalFilePath(pathOrURI string) (string, error) {
	trimmed := strings.TrimSpace(pathOrURI)
	if trimmed == "" {
		return "", errors.New("win32: empty local file path")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("win32: file path contains control characters")
		}
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("win32: invalid file URI: %w", err)
		}
		if parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost") {
			return "", errors.New("win32: remote UNC file URI is not permitted")
		}
		unescaped, err := url.PathUnescape(parsed.Path)
		if err != nil {
			return "", fmt.Errorf("win32: unescape file URI: %w", err)
		}
		// Strip leading slash on drive paths like /C:/Users/...
		if len(unescaped) >= 3 && unescaped[0] == '/' && unicode.IsLetter(rune(unescaped[1])) && unescaped[2] == ':' {
			unescaped = unescaped[1:]
		}
		trimmed = filepath.FromSlash(unescaped)
	} else if idx := strings.Index(trimmed, "://"); idx > 0 {
		return "", fmt.Errorf("win32: unsupported scheme %q for local file", trimmed[:idx])
	}

	// Reject UNC paths (\\host\share, //host/share, \\?\UNC\...) to prevent NTLMv2 leaks & remote exec.
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", errors.New("win32: UNC network paths are not permitted")
	}

	cleaned := filepath.Clean(trimmed)
	if strings.HasPrefix(cleaned, `\\`) || strings.HasPrefix(cleaned, `//`) {
		return "", errors.New("win32: UNC network paths are not permitted")
	}
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("win32: local file path must be absolute: %q", cleaned)
	}
	// Reject NTFS Alternate Data Streams (e.g. C:\foo\bar.txt:hidden.exe).
	rest := cleaned
	if len(rest) >= 2 && unicode.IsLetter(rune(rest[0])) && rest[1] == ':' {
		rest = rest[2:]
	}
	if strings.ContainsRune(rest, ':') {
		return "", errors.New("win32: NTFS alternate data streams are not permitted")
	}
	return cleaned, nil
}

var blockedLocalOpenExtensions = map[string]bool{
	".exe": true, ".bat": true, ".cmd": true, ".com": true, ".pif": true,
	".ps1": true, ".psm1": true, ".psd1": true, ".vbs": true, ".vbe": true,
	".js": true, ".jse": true, ".wsf": true, ".wsh": true, ".hta": true,
	".lnk": true, ".msi": true, ".msp": true, ".scr": true, ".reg": true,
	".cpl": true, ".msc": true, ".jar": true, ".dll": true, ".inf": true,
	".chm": true, ".url": true, ".scf": true, ".appref-ms": true, ".application": true,
	".py": true, ".pyw": true, ".iso": true, ".vhd": true, ".vhdx": true,
}

// OpenLocalFile validates that pathOrURI resolves to an existing local file or
// directory and opens it with the default Windows handler via ShellExecuteW.
func OpenLocalFile(pathOrURI string) error {
	absPath, err := NormalizeLocalFilePath(pathOrURI)
	if err != nil {
		return err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return fmt.Errorf("win32: local path not found: %w", err)
	}
	if !info.IsDir() {
		ext := strings.ToLower(filepath.Ext(absPath))
		if blockedLocalOpenExtensions[ext] {
			return fmt.Errorf("win32: refusing to launch executable/script file type %q", ext)
		}
	}
	return shellExecuteOpen(absPath)
}

func shellExecuteOpen(target string) error {
	// Per Microsoft docs, ShellExecuteW delegates to COM shell handlers (including
	// Windows 11 AppX/Edge/Chrome browser handlers) and must run on an STA thread
	// with COM initialized so launches from background goroutines never fail silently.
	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
		if hrInit == 0 || hrInit == 1 { // S_OK or S_FALSE
			defer procCoUninitialize.Call()
		}

		verbPtr, err := windows.UTF16PtrFromString("open")
		if err != nil {
			errCh <- err
			return
		}
		filePtr, err := windows.UTF16PtrFromString(target)
		if err != nil {
			errCh <- err
			return
		}
		r, _, callErr := procShellExecuteW.Call(
			0,
			uintptr(unsafe.Pointer(verbPtr)),
			uintptr(unsafe.Pointer(filePtr)),
			0,
			0,
			swShow,
		)
		if r <= 32 {
			errCh <- fmt.Errorf("win32: ShellExecuteW failed (code=%d): %w", r, callErr)
			return
		}
		errCh <- nil
	}()
	return <-errCh
}

// PickDirectory opens the native Windows Explorer folder picker dialog owned by
// ownerHWND (falling back to the active Paragrav HWND if ownerHWND is 0) on a
// dedicated STA thread so it opens modal in front of WebView2 without blocking
// the UI pump. Returns ("", nil) cleanly when the user cancels.
func PickDirectory(ownerHWND uintptr, title, initialDir string) (string, error) {
	if title == "" {
		title = "Select Project Folder"
	}
	owner := resolveDialogOwnerHWND(ownerHWND)
	return runNativeFileDialogSTA(owner, title, initialDir, true, nil)
}

// PickModelFile opens the native Windows file picker filtered to local GGUF
// model files owned by ownerHWND on a dedicated STA thread. Returns ("", nil) on cancel.
func PickModelFile(ownerHWND uintptr, title, initialDir string) (string, error) {
	if title == "" {
		title = "Select Local AI Model"
	}
	owner := resolveDialogOwnerHWND(ownerHWND)
	filters := [][2]string{
		{"GGUF Model Files (*.gguf)", "*.gguf;*.bin"},
		{"All Files (*.*)", "*.*"},
	}
	path, err := runNativeFileDialogSTA(owner, title, initialDir, false, filters)
	if err == nil {
		return path, nil
	}
	// Fallback to classic comdlg32 GetOpenFileNameW if COM dialog creation fails.
	return runClassicOpenFileDialogSTA(owner, title, initialDir)
}

// resolveDialogOwnerHWND returns ownerHWND when valid, or falls back to the
// active registered Paragrav Desktop HWND so File Explorer never opens unowned
// behind WebView2.
func resolveDialogOwnerHWND(ownerHWND uintptr) uintptr {
	if ownerHWND != 0 {
		if valid, _, _ := procIsWindow.Call(ownerHWND); valid != 0 {
			return ownerHWND
		}
	}
	return activeRegisteredHWND()
}

func resolveDialogInitialDir(initialDir string) string {
	trimmed := strings.TrimSpace(initialDir)
	if trimmed != "" {
		if info, err := os.Stat(trimmed); err == nil && info.IsDir() {
			return trimmed
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if info, statErr := os.Stat(home); statErr == nil && info.IsDir() {
			return home
		}
	}
	return ""
}

func isDialogCancelHR(hr uintptr) bool {
	code := uint32(hr)
	return code == hresultCancelled || code == hresultAbort
}

func runNativeFileDialogSTA(ownerHWND uintptr, title, initialDir string, pickFolders bool, filters [][2]string) (string, error) {
	ch := make(chan fileDialogResult, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
		if hrInit == 0 || hrInit == 1 { // S_OK or S_FALSE
			defer procCoUninitialize.Call()
		}

		path, err := showIFileOpenDialog(ownerHWND, title, initialDir, pickFolders, filters)
		ch <- fileDialogResult{path: path, err: err}
	}()
	res := <-ch
	return res.path, res.err
}

func showIFileOpenDialog(ownerHWND uintptr, title, initialDir string, pickFolders bool, filters [][2]string) (string, error) {
	var dialog *comInterface
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)),
		uintptr(unsafe.Pointer(&dialog)),
	)
	if hr != 0 || dialog == nil {
		return "", fmt.Errorf("win32: CoCreateInstance(FileOpenDialog) failed: 0x%08x", uint32(hr))
	}
	dialogPtr := uintptr(unsafe.Pointer(dialog))
	vtbl := dialog.vtbl
	defer syscall.SyscallN(vtbl[2], dialogPtr) // IUnknown::Release

	// Read existing options (slot 10: GetOptions) and update (slot 9: SetOptions).
	var opts uint32
	_, _, _ = syscall.SyscallN(vtbl[10], dialogPtr, uintptr(unsafe.Pointer(&opts)))
	opts |= fosForceFileSystem | fosPathMustExist | fosNoChangeDir
	if pickFolders {
		opts |= fosPickFolders
	} else {
		opts |= fosFileMustExist
	}
	_, _, _ = syscall.SyscallN(vtbl[9], dialogPtr, uintptr(opts))

	// Title (slot 17: SetTitle) and OK button label (slot 18: SetOkButtonLabel).
	if title != "" {
		if titlePtr, err := windows.UTF16PtrFromString(title); err == nil {
			_, _, _ = syscall.SyscallN(vtbl[17], dialogPtr, uintptr(unsafe.Pointer(titlePtr)))
		}
	}
	if pickFolders {
		if okPtr, err := windows.UTF16PtrFromString("Select Folder"); err == nil {
			_, _, _ = syscall.SyscallN(vtbl[18], dialogPtr, uintptr(unsafe.Pointer(okPtr)))
		}
	}

	// File filters (slot 4: SetFileTypes).
	if !pickFolders && len(filters) > 0 {
		specs := make([]comdlgFilterSpec, 0, len(filters))
		pinned := make([]*uint16, 0, len(filters)*2)
		for _, pair := range filters {
			nPtr, err1 := windows.UTF16PtrFromString(pair[0])
			sPtr, err2 := windows.UTF16PtrFromString(pair[1])
			if err1 == nil && err2 == nil {
				pinned = append(pinned, nPtr, sPtr)
				specs = append(specs, comdlgFilterSpec{Name: nPtr, Spec: sPtr})
			}
		}
		if len(specs) > 0 {
			_, _, _ = syscall.SyscallN(vtbl[4], dialogPtr, uintptr(len(specs)), uintptr(unsafe.Pointer(&specs[0])))
			runtime.KeepAlive(pinned)
			runtime.KeepAlive(specs)
		}
	}

	// Initial folder (slot 12: SetFolder / slot 11: SetDefaultFolder) via SHCreateItemFromParsingName.
	resolvedDir := resolveDialogInitialDir(initialDir)
	if resolvedDir != "" {
		if dirPtr, err := windows.UTF16PtrFromString(resolvedDir); err == nil {
			var shellItem *comInterface
			hrItem, _, _ := procSHCreateItemFromParsingName.Call(
				uintptr(unsafe.Pointer(dirPtr)),
				0,
				uintptr(unsafe.Pointer(&iidIShellItem)),
				uintptr(unsafe.Pointer(&shellItem)),
			)
			if hrItem == 0 && shellItem != nil {
				itemPtr := uintptr(unsafe.Pointer(shellItem))
				if strings.TrimSpace(initialDir) != "" {
					_, _, _ = syscall.SyscallN(vtbl[12], dialogPtr, itemPtr) // SetFolder
				} else {
					_, _, _ = syscall.SyscallN(vtbl[11], dialogPtr, itemPtr) // SetDefaultFolder
				}
				_, _, _ = syscall.SyscallN(shellItem.vtbl[2], itemPtr) // Release
			}
		}
	}

	// Ensure owner window is foreground so Explorer opens cleanly IN FRONT of Paragrav,
	// and restore focus to owner once Explorer closes (selected or cancelled).
	if ownerHWND != 0 {
		_, _, _ = procSetForegroundWindow.Call(ownerHWND)
		defer procSetForegroundWindow.Call(ownerHWND)
	}

	// Show dialog (slot 3: IModalWindow::Show).
	hrShow, _, _ := syscall.SyscallN(vtbl[3], dialogPtr, ownerHWND)
	if isDialogCancelHR(hrShow) {
		return "", nil
	}
	if hrShow != 0 {
		return "", fmt.Errorf("win32: IFileOpenDialog::Show failed: 0x%08x", uint32(hrShow))
	}

	// GetResult (slot 20).
	var resultItem *comInterface
	hrRes, _, _ := syscall.SyscallN(vtbl[20], dialogPtr, uintptr(unsafe.Pointer(&resultItem)))
	if hrRes != 0 || resultItem == nil {
		return "", fmt.Errorf("win32: IFileOpenDialog::GetResult failed: 0x%08x", uint32(hrRes))
	}
	resPtr := uintptr(unsafe.Pointer(resultItem))
	defer syscall.SyscallN(resultItem.vtbl[2], resPtr) // Release

	// IShellItem::GetDisplayName (slot 5) with SIGDN_FILESYSPATH.
	var namePtr *uint16
	hrName, _, _ := syscall.SyscallN(resultItem.vtbl[5], resPtr, sigdnFileSysPath, uintptr(unsafe.Pointer(&namePtr)))
	if hrName != 0 || namePtr == nil {
		return "", fmt.Errorf("win32: IShellItem::GetDisplayName failed: 0x%08x", uint32(hrName))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(namePtr))

	return windows.UTF16PtrToString(namePtr), nil
}

func runClassicOpenFileDialogSTA(ownerHWND uintptr, title, initialDir string) (string, error) {
	ch := make(chan fileDialogResult, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		buf := make([]uint16, 4096)
		// Double-NUL-terminated filter string.
		filter := utf16DoubleNull([]string{
			"GGUF Model Files (*.gguf)",
			"*.gguf;*.bin",
			"All Files (*.*)",
			"*.*",
		})
		titlePtr, _ := windows.UTF16PtrFromString(title)
		var initPtr *uint16
		if initialDir != "" {
			initPtr, _ = windows.UTF16PtrFromString(initialDir)
		}

		ofn := openFileNameW{
			LStructSize:     uint32(unsafe.Sizeof(openFileNameW{})),
			HwndOwner:       ownerHWND,
			LpstrFilter:     &filter[0],
			NFilterIndex:    1,
			LpstrFile:       &buf[0],
			NMaxFile:        uint32(len(buf)),
			LpstrInitialDir: initPtr,
			LpstrTitle:      titlePtr,
			Flags:           ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir,
		}

		r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
		runtime.KeepAlive(buf)
		runtime.KeepAlive(filter)
		runtime.KeepAlive(titlePtr)
		runtime.KeepAlive(initPtr)
		runtime.KeepAlive(&ofn)
		if r == 0 {
			ch <- fileDialogResult{path: "", err: nil}
			return
		}
		ch <- fileDialogResult{path: windows.UTF16ToString(buf), err: nil}
	}()
	res := <-ch
	return res.path, res.err
}

func utf16DoubleNull(parts []string) []uint16 {
	var out []uint16
	for _, p := range parts {
		u, err := windows.UTF16FromString(p)
		if err != nil {
			continue
		}
		out = append(out, u...)
	}
	out = append(out, 0)
	return out
}

// ReadSystemInfo gathers live Windows host telemetry (RAM, disk free space,
// battery/AC status, CPU cores, active network type).
func ReadSystemInfo(storagePath string) contracts.SystemInfoSnapshot {
	snap := contracts.SystemInfoSnapshot{
		OK:       true,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Battery:  100,
		Charging: true,
		Network:  detectNetworkKind(),
		CPUCores: runtime.NumCPU(),
	}

	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r != 0 {
		snap.TotalRAMMB = int64(ms.TotalPhys / (1024 * 1024))
		snap.AvailRAMMB = int64(ms.AvailPhys / (1024 * 1024))
		snap.MemoryFreeMB = snap.AvailRAMMB
	}

	var sps systemPowerStatus
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&sps))); r != 0 {
		if sps.BatteryLifePercent <= 100 {
			snap.Battery = int(sps.BatteryLifePercent)
		} else {
			snap.Battery = 100 // No system battery (desktop AC power)
		}
		snap.Charging = sps.ACLineStatus == 1 || (sps.BatteryFlag&8) != 0
	}

	diskPath := strings.TrimSpace(storagePath)
	if diskPath == "" {
		diskPath = os.TempDir()
	}
	if diskPath != "" {
		if pathPtr, err := windows.UTF16PtrFromString(diskPath); err == nil {
			var freeAvail, totalBytes, totalFree uint64
			if err := windows.GetDiskFreeSpaceEx(pathPtr, &freeAvail, &totalBytes, &totalFree); err == nil {
				snap.StorageFreeMB = int64(freeAvail / (1024 * 1024))
			}
		}
	}

	return snap
}

func detectNetworkKind() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "none"
	}
	foundWired := false
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil || len(addrs) == 0 {
			continue
		}
		hasUnicast := false
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && !ipNet.IP.IsLoopback() && !ipNet.IP.IsLinkLocalUnicast() {
				hasUnicast = true
				break
			}
		}
		if !hasUnicast {
			continue
		}
		lower := strings.ToLower(iface.Name)
		if strings.Contains(lower, "wi-fi") || strings.Contains(lower, "wifi") || strings.Contains(lower, "wlan") || strings.Contains(lower, "wireless") {
			return "wifi"
		}
		foundWired = true
	}
	if foundWired {
		return "ethernet"
	}
	return "none"
}

func copyUTF16Fixed(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	for i := range dst {
		dst[i] = 0
	}
	cleaned := strings.ReplaceAll(s, "\x00", "")
	u16, err := windows.UTF16FromString(cleaned)
	if err != nil {
		return
	}
	maxCopy := len(dst) - 1
	if len(u16)-1 < maxCopy {
		maxCopy = len(u16) - 1
	}
	// Never split a UTF-16 surrogate pair across the truncation boundary.
	if maxCopy > 0 && u16[maxCopy-1] >= 0xD800 && u16[maxCopy-1] <= 0xDBFF {
		maxCopy--
	}
	if maxCopy > 0 {
		copy(dst[:maxCopy], u16[:maxCopy])
	}
	dst[maxCopy] = 0
}

// normalizeNotificationText sanitizes notification title and body for Windows
// Shell_NotifyIconW(NIF_INFO). Crucially, Windows treats an empty SzInfo body
// as a dismiss command, so empty bodies fall back to the title.
func normalizeNotificationText(title, body, defaultTitle string) (string, string) {
	clean := func(v string) string {
		v = strings.ReplaceAll(v, "\x00", "")
		v = strings.ReplaceAll(v, "\r\n", "\n")
		return strings.TrimSpace(v)
	}
	t := clean(title)
	b := clean(body)
	if t == "" {
		t = clean(defaultTitle)
	}
	if t == "" {
		t = "Paragrav"
	}
	if b == "" {
		b = t
	}
	return t, b
}

//go:build windows

package win32

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"paragrav-desktop/internal/contracts"
)

func TestEnablePerMonitorV2DPIAndThemeWatcher(t *testing.T) {
	EnablePerMonitorV2DPI()
	EnablePerMonitorV2DPI() // idempotent

	theme := ReadSystemTheme()
	if theme != "dark" && theme != "light" {
		t.Fatalf("ReadSystemTheme() = %q, want dark or light", theme)
	}

	ctx, cancel := context.WithCancel(context.Background())
	stop := WatchSystemTheme(ctx, func(string) {})

	// Ensure watcher stops promptly without leaking when cancelled.
	done := make(chan struct{})
	go func() {
		cancel()
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("WatchSystemTheme did not stop promptly after context cancellation")
	}
}

func TestReadSystemInfo(t *testing.T) {
	info := ReadSystemInfo(t.TempDir())
	if !info.OK {
		t.Fatalf("SystemInfo.OK = false, want true")
	}
	if info.OS != "windows" {
		t.Fatalf("SystemInfo.OS = %q, want windows", info.OS)
	}
	if info.Arch != runtime.GOARCH {
		t.Fatalf("SystemInfo.Arch = %q, want %q", info.Arch, runtime.GOARCH)
	}
	if info.CPUCores <= 0 {
		t.Fatalf("SystemInfo.CPUCores = %d, want > 0", info.CPUCores)
	}
	if info.TotalRAMMB <= 0 || info.AvailRAMMB <= 0 || info.MemoryFreeMB != info.AvailRAMMB {
		t.Fatalf("unexpected RAM metrics: %+v", info)
	}
	if info.StorageFreeMB <= 0 {
		t.Fatalf("SystemInfo.StorageFreeMB = %d, want > 0", info.StorageFreeMB)
	}
	if info.Battery < 0 || info.Battery > 100 {
		t.Fatalf("SystemInfo.Battery = %d, want 0..100", info.Battery)
	}
}

func TestSetKeepScreenOn(t *testing.T) {
	if err := SetKeepScreenOn(true); err != nil {
		t.Fatalf("SetKeepScreenOn(true) error: %v", err)
	}
	if err := SetKeepScreenOn(false); err != nil {
		t.Fatalf("SetKeepScreenOn(false) error: %v", err)
	}
}

func TestEvaluateNavigation(t *testing.T) {
	const wbPort = 45259
	cases := []struct {
		url  string
		want NavDecision
	}{
		{"http://127.0.0.1:45259/", NavAllow},
		{"http://127.0.0.1:45259/index.html?desktop=1", NavAllow},
		{"http://127.0.0.1:45260/gateway/health", NavAllow},
		{"http://localhost:45272/v1/models", NavAllow},
		{"https://127.0.0.1:45257/", NavAllow},
		{"about:blank", NavAllow},
		{"about:srcdoc", NavAllow},
		{"blob:http://127.0.0.1:45259/abc-123", NavAllow},
		{"data:text/html,<h1>Hi</h1>", NavAllow},
		{"https://www.googleapis.com/oauth2/v2/userinfo", NavBlock},
		{"https://googleapis.com/oauth2/v2/userinfo?alt=json", NavBlock},
		{"https://www.googleapis.com/auth/userinfo.email", NavBlock},
		{"https://accounts.google.com/o/oauth2/v2/auth?client_id=123&scope=https://www.googleapis.com/auth/userinfo.email+https://www.googleapis.com/auth/cloud-platform", NavOpenExternal},
		{"https://oauth2.googleapis.com/auth/start", NavOpenExternal},
		{"https://antigravity.google/auth?state=abc", NavOpenExternal},
		{"https://paragrav.app/auth/callback", NavOpenExternal},
		{"https://github.com/google", NavOpenExternal},
		{"http://example.com/docs", NavOpenExternal},
		{"https://huggingface.co/models", NavOpenExternal},
		{"javascript:alert(1)", NavBlock},
		{"file:///C:/Windows/System32/cmd.exe", NavBlock},
		{"ms-msdt:/id", NavBlock},
		{"antigravity://oauth-success", NavBlock},
		{"paragrav://oauth-success", NavBlock},
	}

	for _, tc := range cases {
		got := EvaluateNavigation(tc.url, wbPort)
		if got != tc.want {
			t.Errorf("EvaluateNavigation(%q) = %s, want %s", tc.url, got, tc.want)
		}
	}

	if !IsGoogleOAuthURL("https://accounts.google.com/o/oauth2/v2/auth?scope=https://www.googleapis.com/auth/cloud-platform") {
		t.Fatal("IsGoogleOAuthURL failed to recognize accounts.google.com OAuth URL")
	}
	if !IsGoogleOAuthURL("https://oauth2.googleapis.com/token") {
		t.Fatal("IsGoogleOAuthURL failed to recognize oauth2.googleapis.com")
	}
	if IsGoogleOAuthURL("https://www.googleapis.com/oauth2/v2/userinfo") {
		t.Fatal("IsGoogleOAuthURL must not match internal userinfo API endpoint")
	}

	subCases := []struct {
		url  string
		want NavDecision
	}{
		{"http://127.0.0.1:54321/swarm_board/", NavAllow},
		{"http://localhost:54321/swarm_board/app.css", NavAllow},
		{"http://[::1]:54321/index.html", NavAllow},
		{"https://example.com/embed", NavAllow},
		{"about:blank", NavAllow},
		{"about:srcdoc", NavAllow},
		{"blob:http://127.0.0.1:45259/id", NavAllow},
		{"data:text/html,ok", NavAllow},
		{"http://evil.example/insecure", NavBlock},
		{"file:///C:/Windows/win.ini", NavBlock},
		{"javascript:alert(1)", NavBlock},
	}
	for _, tc := range subCases {
		if got := EvaluateSubframeNavigation(tc.url); got != tc.want {
			t.Errorf("EvaluateSubframeNavigation(%q) = %s, want %s", tc.url, got, tc.want)
		}
	}
}

func TestSanitizeExternalURL(t *testing.T) {
	okURLs := []string{
		"https://example.com/path?a=1",
		"http://127.0.0.1:45259/health",
	}
	for _, raw := range okURLs {
		got, err := SanitizeExternalURL(raw)
		if err != nil || got == "" {
			t.Errorf("SanitizeExternalURL(%q) unexpected err=%v got=%q", raw, err, got)
		}
	}

	badURLs := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"file:///C:/Windows/win.ini",
		"https://example.com/\r\nInjected",
		"https:///no-host",
	}
	for _, raw := range badURLs {
		if _, err := SanitizeExternalURL(raw); err == nil {
			t.Errorf("SanitizeExternalURL(%q) = nil error, want rejection", raw)
		}
	}
}

func TestNormalizeLocalFilePath(t *testing.T) {
	got, err := NormalizeLocalFilePath("file:///C:/Users/Test%20User/notes.md")
	if err != nil {
		t.Fatalf("NormalizeLocalFilePath file URI error: %v", err)
	}
	if got != `C:\Users\Test User\notes.md` {
		t.Fatalf("NormalizeLocalFilePath got %q, want %q", got, `C:\Users\Test User\notes.md`)
	}

	got2, err := NormalizeLocalFilePath(`C:\Project\Paragrav\README.md`)
	if err != nil || got2 != `C:\Project\Paragrav\README.md` {
		t.Fatalf("NormalizeLocalFilePath direct path got=%q err=%v", got2, err)
	}

	for _, bad := range []string{"", "relative/path.txt", "http://example.com/a", "C:\\bad\npath"} {
		if _, err := NormalizeLocalFilePath(bad); err == nil {
			t.Errorf("NormalizeLocalFilePath(%q) = nil error, want error", bad)
		}
	}
}

func TestSaveBlob(t *testing.T) {
	dir := t.TempDir()
	raw := []byte("hello paragrav desktop")
	encoded := base64.StdEncoding.EncodeToString(raw)

	// 1. Standard save with path traversal & illegal chars stripped.
	saved1, err := SaveBlob("data:text/plain;base64,"+encoded, `..\..\evil/report?.txt`, "", dir)
	if err != nil {
		t.Fatalf("SaveBlob 1 failed: %v", err)
	}
	if filepath.Dir(saved1) != dir {
		t.Fatalf("saved outside target dir: %q vs %q", saved1, dir)
	}
	if filepath.Base(saved1) != "report_.txt" {
		t.Fatalf("unexpected sanitized filename: %q", filepath.Base(saved1))
	}
	gotBytes, err := os.ReadFile(saved1)
	if err != nil || !bytes.Equal(gotBytes, raw) {
		t.Fatalf("saved content mismatch: %q err=%v", gotBytes, err)
	}

	// 2. Collision appends " (1)".
	saved2, err := SaveBlob(encoded, "report_.txt", "text/plain", dir)
	if err != nil {
		t.Fatalf("SaveBlob collision failed: %v", err)
	}
	if filepath.Base(saved2) != "report_ (1).txt" {
		t.Fatalf("collision filename = %q, want %q", filepath.Base(saved2), "report_ (1).txt")
	}

	// 3. Windows reserved device name neutralized + MIME extension inference.
	saved3, err := SaveBlob(encoded, "CON", "application/json", dir)
	if err != nil {
		t.Fatalf("SaveBlob reserved name failed: %v", err)
	}
	if filepath.Base(saved3) != "_CON.json" {
		t.Fatalf("reserved filename = %q, want _CON.json", filepath.Base(saved3))
	}

	// 4. Invalid base64 rejected.
	if _, err := SaveBlob("%%%not-base64%%%", "bad.bin", "", dir); err == nil {
		t.Fatal("SaveBlob accepted invalid base64")
	}
}

func TestLoadIconFromICOBytes(t *testing.T) {
	// Empty / invalid inputs gracefully return 0.
	if h := LoadIconFromICOBytes(nil, 32, 32); h != 0 {
		DestroyIcon(h)
		t.Fatalf("LoadIconFromICOBytes(nil) = %v, want 0", h)
	}
	if h := LoadIconFromICOBytes([]byte("not an ico"), 32, 32); h != 0 {
		DestroyIcon(h)
		t.Fatalf("LoadIconFromICOBytes(garbage) = %v, want 0", h)
	}

	// Build a valid single-frame 16x16 PNG-compressed .ico in memory.
	icoBytes := buildTestPNGICO(t, 16, 16)
	hIcon := LoadIconFromICOBytes(icoBytes, 16, 16)
	if hIcon == 0 {
		t.Fatal("LoadIconFromICOBytes(valid 16x16 PNG ICO) returned 0")
	}
	DestroyIcon(hIcon)
}

func buildTestPNGICO(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 0x42, G: 0x85, B: 0xF4, A: 0xFF})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png for ico: %v", err)
	}
	pngData := pngBuf.Bytes()

	// ICONDIR (6 bytes) + 1 ICONDIRENTRY (16 bytes) + PNG payload.
	ico := make([]byte, 6+16+len(pngData))
	binary.LittleEndian.PutUint16(ico[0:2], 0) // reserved
	binary.LittleEndian.PutUint16(ico[2:4], 1) // type = ICO
	binary.LittleEndian.PutUint16(ico[4:6], 1) // count = 1
	if w < 256 {
		ico[6] = byte(w)
	}
	if h < 256 {
		ico[7] = byte(h)
	}
	binary.LittleEndian.PutUint16(ico[10:12], 1)                     // color planes
	binary.LittleEndian.PutUint16(ico[12:14], 32)                    // bpp
	binary.LittleEndian.PutUint32(ico[14:18], uint32(len(pngData)))  // bytes in res
	binary.LittleEndian.PutUint32(ico[18:22], 22)                    // image offset
	copy(ico[22:], pngData)
	return ico
}

func TestHeadlessHostContract(t *testing.T) {
	dir := t.TempDir()
	h := NewHeadlessHost(HeadlessOptions{
		DownloadDir:     dir,
		StoragePath:     dir,
		SystemTheme:     "dark",
		PickDirResult:   `C:\Workspace`,
		PickModelResult: `C:\Models\qwen.gguf`,
		DisableOSCalls:  true,
		InitialDark:     true,
	})

	var iface contracts.Win32Host = h

	if got := iface.GetSystemTheme(); got != "dark" {
		t.Fatalf("GetSystemTheme = %q, want dark", got)
	}
	iface.SetTitleBarTheme(false)
	if h.IsDarkTheme() {
		t.Fatal("IsDarkTheme = true after SetTitleBarTheme(false)")
	}
	if err := iface.SetKeepScreenOn(true); err != nil || !h.IsKeepScreenOn() {
		t.Fatalf("SetKeepScreenOn failed: err=%v state=%v", err, h.IsKeepScreenOn())
	}

	// Clipboard roundtrip + clamping.
	big := strings.Repeat("a", maxClipboardRunes+500)
	if err := iface.WriteClipboard(big); err != nil {
		t.Fatalf("WriteClipboard error: %v", err)
	}
	gotClip, err := iface.ReadClipboard()
	if err != nil || len(gotClip) != maxClipboardRunes {
		t.Fatalf("ReadClipboard len=%d err=%v, want %d", len(gotClip), err, maxClipboardRunes)
	}

	if err := iface.OpenExternalURL("https://example.com"); err != nil {
		t.Fatalf("OpenExternalURL valid failed: %v", err)
	}
	if err := iface.OpenExternalURL("javascript:alert(1)"); err == nil {
		t.Fatal("OpenExternalURL accepted javascript:")
	}

	if picked, err := iface.PickDirectory("Pick", ""); err != nil || picked != `C:\Workspace` {
		t.Fatalf("PickDirectory = (%q, %v)", picked, err)
	}
	if picked, err := iface.PickModelFile("Model", ""); err != nil || picked != `C:\Models\qwen.gguf` {
		t.Fatalf("PickModelFile = (%q, %v)", picked, err)
	}

	_ = iface.ShowNotification("job-1", "Done", "Build finished", false)
	if len(h.ActiveNotifications()) != 1 {
		t.Fatalf("ActiveNotifications len = %d, want 1", len(h.ActiveNotifications()))
	}
	_ = iface.CancelNotification("job-1")
	if len(h.ActiveNotifications()) != 0 {
		t.Fatalf("ActiveNotifications len = %d after cancel, want 0", len(h.ActiveNotifications()))
	}

	if err := iface.EvalJS("window.__ping()"); err != nil {
		t.Fatalf("EvalJS error: %v", err)
	}
	if scripts := h.RecordedScripts(); len(scripts) != 1 || scripts[0] != "window.__ping()" {
		t.Fatalf("RecordedScripts = %v", scripts)
	}

	if !iface.IsForeground() {
		t.Fatal("IsForeground = false, want true")
	}
	if info := iface.SystemInfo(""); !info.OK || info.CPUCores <= 0 {
		t.Fatalf("SystemInfo invalid: %+v", info)
	}
	if err := h.CaptureWindowPNG(filepath.Join(dir, "out.png")); err == nil {
		t.Fatal("HeadlessHost.CaptureWindowPNG should return an error")
	}

	// Verify contracts.WindowController implementation on HeadlessHost.
	var wc contracts.WindowController = h
	wc.StartWindowDrag()
	wc.MinimizeWindow()
	if !wc.ToggleMaximizeWindow() || !wc.IsMaximized() {
		t.Fatal("ToggleMaximizeWindow expected true")
	}
	if !wc.ToggleFullscreen() || !wc.IsFullscreen() {
		t.Fatal("ToggleFullscreen expected true")
	}
	if gotZoom := wc.SetZoomFactor(1.3); gotZoom != 1.3 || wc.GetZoomFactor() != 1.3 {
		t.Fatalf("SetZoomFactor(1.3) = %v / %v", gotZoom, wc.GetZoomFactor())
	}
	if clamped := wc.SetZoomFactor(9.9); clamped != 2.0 {
		t.Fatalf("SetZoomFactor(9.9) = %v, want 2.0", clamped)
	}
	if err := wc.OpenDevTools(); err != nil {
		t.Fatalf("OpenDevTools error: %v", err)
	}
	st := wc.GetWindowState()
	if !st.Maximized || !st.Fullscreen || st.ZoomFactor != 2.0 {
		t.Fatalf("unexpected WindowState: %+v", st)
	}
	wc.CloseWindow()
}

func TestSingleInstancePerDataDir(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "dataA")
	logsA := filepath.Join(dirA, "logs")
	dirB := filepath.Join(t.TempDir(), "dataB")
	logsB := filepath.Join(dirB, "logs")

	if SingleInstanceMutexName(dirA) == SingleInstanceMutexName(dirB) {
		t.Fatal("distinct DataDirs produced identical mutex names")
	}

	lockA, primaryA, err := AcquireSingleInstance(dirA, logsA)
	if err != nil || !primaryA || lockA == nil {
		t.Fatalf("AcquireSingleInstance(dirA) = (%v, %v, %v), want primary", lockA, primaryA, err)
	}
	defer lockA.Release()

	// Second acquisition on same DataDir must detect existing instance.
	lockA2, primaryA2, err := AcquireSingleInstance(dirA, logsA)
	if err != nil || primaryA2 || lockA2 != nil {
		t.Fatalf("second AcquireSingleInstance(dirA) = (%v, %v, %v), want (nil, false, nil)", lockA2, primaryA2, err)
	}

	// Distinct DataDir must NOT collide.
	lockB, primaryB, err := AcquireSingleInstance(dirB, logsB)
	if err != nil || !primaryB || lockB == nil {
		t.Fatalf("AcquireSingleInstance(dirB) = (%v, %v, %v), want primary", lockB, primaryB, err)
	}
	lockB.Release()

	// Releasing dirA allows clean re-acquisition.
	lockA.Release()
	lockA3, primaryA3, err := AcquireSingleInstance(dirA, logsA)
	if err != nil || !primaryA3 || lockA3 == nil {
		t.Fatalf("re-acquire dirA after Release = (%v, %v, %v), want primary", lockA3, primaryA3, err)
	}
	lockA3.Release()
}

func TestClampWindowRectToMonitor(t *testing.T) {
	// Centered placement when hasPos=false.
	x, y, w, h := ClampWindowRectToMonitor(0, 0, 1000, 700, false, 960, 640)
	if w < 960 || h < 640 {
		t.Fatalf("clamped dimensions too small: %dx%d", w, h)
	}
	if x < -10000 || y < -10000 {
		t.Fatalf("invalid centered origin: (%d,%d)", x, y)
	}

	// Off-screen coordinates get clamped back onto visible monitor work area.
	cx, cy, cw, ch := ClampWindowRectToMonitor(-50000, -50000, 500, 400, true, 960, 640)
	if cw < 960 || ch < 640 {
		t.Fatalf("min size not enforced: %dx%d", cw, ch)
	}
	if cx < -1000 || cy < -1000 {
		t.Fatalf("off-screen coordinates were not clamped: (%d,%d)", cx, cy)
	}
}

func TestDialogHelpersAndCancelHR(t *testing.T) {
	if !isDialogCancelHR(hresultCancelled) || !isDialogCancelHR(hresultAbort) {
		t.Fatal("expected ERROR_CANCELLED and E_ABORT to be recognized as clean cancel")
	}
	if isDialogCancelHR(0) || isDialogCancelHR(0x80004005) {
		t.Fatal("unexpected cancel match for S_OK / E_FAIL")
	}

	tmp := t.TempDir()
	if got := resolveDialogInitialDir(tmp); got != tmp {
		t.Fatalf("resolveDialogInitialDir(existing) = %q, want %q", got, tmp)
	}
	if got := resolveDialogInitialDir(filepath.Join(tmp, "does-not-exist")); got == "" {
		t.Fatal("resolveDialogInitialDir(missing) expected fallback to Windows UserHomeDir")
	}
	if got := resolveDialogOwnerHWND(0); got != 0 {
		t.Fatalf("resolveDialogOwnerHWND(0) with no registered hosts = %v, want 0", got)
	}
}

func TestHostConstructorAndWindowCaptureSmoke(t *testing.T) {
	h, err := NewHost(WindowOptions{
		DarkTheme:     true,
		WorkbenchPort: 45259,
	})
	if err != nil {
		t.Fatalf("NewHost error: %v", err)
	}
	if !h.IsDarkTheme() {
		t.Fatal("Host.IsDarkTheme = false, want true")
	}
	if err := h.EvalJS("console.log('queued')"); err != nil {
		t.Fatalf("Host.EvalJS before ready should queue without error: %v", err)
	}
	if err := CaptureWindowPNG(0, filepath.Join(t.TempDir(), "zero.png")); err == nil {
		t.Fatal("CaptureWindowPNG(0) expected error")
	}

	// Smoke-test real Win32 window creation, DWM dark title bar, and CaptureWindowPNG
	// on a dedicated STA goroutine without stealing focus (SW_SHOWNOACTIVATE).
	outPNG := filepath.Join(t.TempDir(), "win32_smoke.png")
	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInst, _, _ := procGetModuleHandleW.Call(0)
		if err := ensureWindowClassRegistered(hInst); err != nil {
			errCh <- err
			return
		}
		classPtr, _ := windows.UTF16PtrFromString(windowClassName)
		titlePtr, _ := windows.UTF16PtrFromString("Paragrav Win32 Smoke")
		hwnd, _, createErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(classPtr)),
			uintptr(unsafe.Pointer(titlePtr)),
			wsOverlappedWindow,
			uintptr(100),
			uintptr(100),
			uintptr(320),
			uintptr(240),
			0, 0, hInst, 0,
		)
		if hwnd == 0 {
			errCh <- createErr
			return
		}
		defer procDestroyWindow.Call(hwnd)

		ApplyDWMTitleBarTheme(hwnd, true)
		const swShowNoActivate = 4
		_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
		_, _, _ = procUpdateWindow.Call(hwnd)

		errCh <- CaptureWindowPNG(hwnd, outPNG)
	}()

	if err := <-errCh; err != nil {
		t.Fatalf("live Win32 window capture smoke failed: %v", err)
	}

	f, err := os.Open(outPNG)
	if err != nil {
		t.Fatalf("open captured PNG: %v", err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode captured PNG: %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		t.Fatalf("captured PNG dimensions invalid: %dx%d", cfg.Width, cfg.Height)
	}
	t.Logf("Verified live Win32 DWM + CaptureWindowPNG: %dx%d PNG", cfg.Width, cfg.Height)
}

func TestHostWebView2LifecycleSmoke(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="margin:0;background:#131314;color:#e3e3e3;font-family:sans-serif"><h1 id="ok">Paragrav WebView2 Live</h1></body></html>`))
	}))
	defer srv.Close()

	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse httptest URL: %v", err)
	}
	port, _ := strconv.Atoi(parsed.Port())

	userDataDir, err := os.MkdirTemp("", "paragrav-wv2-smoke-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer func() {
		// Edge WebView2 child processes may release locks briefly after window close.
		for i := 0; i < 6; i++ {
			if err := os.RemoveAll(userDataDir); err == nil {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	}()

	outPNG := filepath.Join(t.TempDir(), "webview2_live.png")
	navDone := make(chan struct{})
	var navOnce sync.Once
	var captureErr error
	var stateMu sync.Mutex
	var stateEvents []contracts.WindowState
	var gotGeom WindowBounds
	var gotGeomFlag bool

	splashHTML := `<!doctype html><html><body style="margin:0;background:#131314;color:#e3e3e3"><div id="status">Booting...</div><script>window.__setSplashStatus=function(m){document.getElementById('status').textContent=m;};</script></body></html>`

	h, err := NewHost(WindowOptions{
		Title:          "Paragrav WebView2 Option A Smoke",
		Width:          960,
		Height:         640,
		MinWidth:       960,
		MinHeight:      640,
		NoActivate:     true,
		DarkTheme:      true,
		NativeTitlebar: false, // Exercise Option A hybrid WM_NCCALCSIZE frameless chrome!
		DisableTray:    true,
		IconBytes:      buildTestPNGICO(t, 32, 32),
		UserDataDir:    userDataDir,
		WorkbenchPort:  0,
		InitialHTML:    splashHTML,
		DebugDevTools:  false,
		OnReady: func(host *Host) {
			_ = host.SetSplashStatus("Starting Workbench...")
			host.SetWorkbenchPort(port)
			_ = host.Navigate(srv.URL)
		},
		OnWindowStateChanged: func(st contracts.WindowState) {
			stateMu.Lock()
			stateEvents = append(stateEvents, st)
			stateMu.Unlock()
		},
		OnGeometryChange: func(b WindowBounds) {
			gotGeom = b
			gotGeomFlag = true
		},
		OnNavCompleted: func(host *Host) {
			// Wait until we've navigated to srv.URL (not just initial splash).
			if host.WorkbenchPort() == 0 {
				return
			}
			navOnce.Do(func() {
				defer close(navDone)
				_ = host.EvalJS(`document.title = "Paragrav Verified";`)
				if z := host.SetZoomFactor(1.2); z != 1.2 {
					t.Errorf("SetZoomFactor(1.2) = %v", z)
				}
				if z := host.SetZoomFactor(1.0); z != 1.0 {
					t.Errorf("SetZoomFactor(1.0) = %v", z)
				}
				host.SetTitleBarTheme(false)
				host.SetTitleBarTheme(true)
				time.Sleep(250 * time.Millisecond)
				captureErr = host.CaptureWindowPNG(outPNG)
				host.Shutdown()
			})
		},
	})
	if err != nil {
		t.Fatalf("NewHost error: %v", err)
	}

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- h.Run()
	}()

	select {
	case <-navDone:
	case <-time.After(15 * time.Second):
		h.Shutdown()
		t.Fatal("timed out waiting for WebView2 NavigationCompleted")
	}

	select {
	case runErr := <-runErrCh:
		if runErr != nil {
			t.Fatalf("Host.Run() returned error: %v", runErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Host.Run() shutdown")
	}

	if !h.NavGuardsAttached() {
		t.Fatal("NavGuardsAttached() = false; COM NavigationStarting/NewWindowRequested hooks failed")
	}
	if captureErr != nil {
		t.Fatalf("Host.CaptureWindowPNG error: %v", captureErr)
	}
	if !gotGeomFlag || gotGeom.Width <= 0 || gotGeom.Height <= 0 {
		t.Fatalf("OnGeometryChange did not capture valid bounds: flag=%v bounds=%+v", gotGeomFlag, gotGeom)
	}
	stateMu.Lock()
	evCount := len(stateEvents)
	stateMu.Unlock()
	if evCount < 2 {
		t.Fatalf("expected >= 2 WindowState events from zoom changes, got %d", evCount)
	}
	if st := h.GetWindowState(); st.NativeTitlebar || st.ZoomFactor != 1.0 {
		t.Fatalf("unexpected final WindowState: %+v", st)
	}
	f, err := os.Open(outPNG)
	if err != nil {
		t.Fatalf("open webview2 PNG: %v", err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode webview2 PNG: %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		t.Fatalf("invalid webview2 PNG dimensions: %dx%d", cfg.Width, cfg.Height)
	}
	t.Logf("Verified FULL live Option A Edge WebView2 Host (splash + COM nav guards + WindowController zoom + DWM polish + CaptureWindowPNG %dx%d + placement %dx%d + clean Shutdown)", cfg.Width, cfg.Height, gotGeom.Width, gotGeom.Height)
}

func TestNotificationUTF16TruncationAndNormalization(t *testing.T) {
	if runtime.GOARCH == "amd64" {
		if sz := unsafe.Sizeof(notifyIconDataW{}); sz != 976 {
			t.Fatalf("sizeof(notifyIconDataW) = %d, want 976 (Win64 NOTIFYICONDATAW_V4)", sz)
		}
		if sz := unsafe.Sizeof(flashWInfo{}); sz != 32 {
			t.Fatalf("sizeof(flashWInfo) = %d, want 32 (Win64 FLASHWINFO)", sz)
		}
	}

	// Title [64]uint16 -> max 63 UTF-16 code units + NUL.
	var titleBuf [64]uint16
	copyUTF16Fixed(titleBuf[:], strings.Repeat("A", 100))
	if titleBuf[63] != 0 {
		t.Fatalf("titleBuf[63] = %d, want NUL", titleBuf[63])
	}
	if got := windows.UTF16ToString(titleBuf[:]); len(got) != 63 {
		t.Fatalf("truncated title len = %d, want 63", len(got))
	}

	// Body [256]uint16 -> max 255 UTF-16 code units + NUL.
	var bodyBuf [256]uint16
	copyUTF16Fixed(bodyBuf[:], strings.Repeat("B", 400))
	if bodyBuf[255] != 0 {
		t.Fatalf("bodyBuf[255] = %d, want NUL", bodyBuf[255])
	}
	if got := windows.UTF16ToString(bodyBuf[:]); len(got) != 255 {
		t.Fatalf("truncated body len = %d, want 255", len(got))
	}

	// Surrogate pair (U+1F680 rocket = 2 UTF-16 units) straddling index 62..63 must not split.
	copyUTF16Fixed(titleBuf[:], strings.Repeat("X", 62)+"🚀")
	for i := 0; i < 63; i++ {
		if titleBuf[i] >= 0xD800 && titleBuf[i] <= 0xDBFF {
			t.Fatalf("dangling high surrogate at index %d: 0x%04X", i, titleBuf[i])
		}
	}
	if got := windows.UTF16ToString(titleBuf[:]); got != strings.Repeat("X", 62) {
		t.Fatalf("surrogate-safe truncation got %q (len=%d), want 62 Xs", got, len(got))
	}

	// Embedded NUL must be stripped instead of blanking the whole field.
	copyUTF16Fixed(titleBuf[:], "Agent\x00 finished")
	if got := windows.UTF16ToString(titleBuf[:]); got != "Agent finished" {
		t.Fatalf("embedded NUL handling got %q, want %q", got, "Agent finished")
	}

	// Empty body must fall back to title so Shell_NotifyIconW(NIF_INFO) never treats it as dismiss.
	nt, nb := normalizeNotificationText("Agent finished", "   ", "Paragrav")
	if nt != "Agent finished" || nb != "Agent finished" {
		t.Fatalf("normalizeNotificationText empty body = (%q, %q)", nt, nb)
	}
	nt2, nb2 := normalizeNotificationText("", "Task complete\r\nReady", "Paragrav")
	if nt2 != "Paragrav" || nb2 != "Task complete\nReady" {
		t.Fatalf("normalizeNotificationText empty title = (%q, %q)", nt2, nb2)
	}
}

func TestHostAndHeadlessNotificationTrackingAndClick(t *testing.T) {
	shownCh := make(chan contracts.NotificationRecord, 2)
	clickCh := make(chan string, 2)

	h, err := NewHost(WindowOptions{
		Title: "Paragrav",
		OnNotificationShown: func(rec contracts.NotificationRecord) {
			shownCh <- rec
		},
		OnNotificationClick: func(tag string) {
			clickCh <- tag
		},
	})
	if err != nil {
		t.Fatalf("NewHost error: %v", err)
	}

	if err := h.ShowNotification("agent-finished-cid-42-3", "Paragrav", "Agent finished: build ok", true); err != nil {
		t.Fatalf("Host.ShowNotification error: %v", err)
	}

	select {
	case rec := <-shownCh:
		if rec.Tag != "agent-finished-cid-42-3" || rec.Title != "Paragrav" || rec.Body != "Agent finished: build ok" || !rec.Silent {
			t.Fatalf("unexpected OnNotificationShown record: %+v", rec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnNotificationShown")
	}

	if gotTag := h.ActiveNotificationTag(); gotTag != "agent-finished-cid-42-3" {
		t.Fatalf("ActiveNotificationTag = %q, want agent-finished-cid-42-3", gotTag)
	}
	last := h.LastNotification()
	if last == nil || last.Tag != "agent-finished-cid-42-3" {
		t.Fatalf("LastNotification = %+v", last)
	}
	if hist := h.RecentNotifications(5); len(hist) != 1 {
		t.Fatalf("RecentNotifications len = %d, want 1", len(hist))
	}

	// Simulate Windows Explorer delivering NIN_BALLOONUSERCLICK (0x0405) via wmTrayCallback.
	h.handleTrayCallback(0, uintptr(ninBalloonUserClick))
	select {
	case clickedTag := <-clickCh:
		if clickedTag != "agent-finished-cid-42-3" {
			t.Fatalf("OnNotificationClick tag = %q, want agent-finished-cid-42-3", clickedTag)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnNotificationClick via NIN_BALLOONUSERCLICK")
	}

	_ = h.CancelNotification("agent-finished-cid-42-3")
	if gotTag := h.ActiveNotificationTag(); gotTag != "" {
		t.Fatalf("ActiveNotificationTag after Cancel = %q, want empty", gotTag)
	}

	// Verify HeadlessHost contracts.NotificationHistory + click callback.
	var headlessClicked string
	hh := NewHeadlessHost(HeadlessOptions{
		DisableOSCalls: true,
		OnNotificationClick: func(tag string) {
			headlessClicked = tag
		},
	})
	_ = hh.ShowNotification("agent-finished-cid-99-1", "Paragrav", "Agent finished", false)
	if lastH := hh.LastNotification(); lastH == nil || lastH.Body != "Agent finished" {
		t.Fatalf("HeadlessHost.LastNotification = %+v", lastH)
	}
	hh.TriggerNotificationClick("")
	if headlessClicked != "agent-finished-cid-99-1" {
		t.Fatalf("HeadlessHost click tag = %q, want agent-finished-cid-99-1", headlessClicked)
	}
}

func TestIsWindowActiveForegroundStates(t *testing.T) {
	const myHWND uintptr = 0x1234
	const otherHWND uintptr = 0x9999

	if !isWindowActiveForeground(myHWND, myHWND, true, false) {
		t.Fatal("visible non-minimized foreground HWND must return true")
	}
	if isWindowActiveForeground(myHWND, myHWND, true, true) {
		t.Fatal("minimized (iconic) window must return false")
	}
	if isWindowActiveForeground(myHWND, myHWND, false, false) {
		t.Fatal("hidden-to-tray (invisible) window must return false")
	}
	if isWindowActiveForeground(myHWND, otherHWND, true, false) {
		t.Fatal("unfocused window (another app active) must return false")
	}
	if isWindowActiveForeground(myHWND, 0, true, false) {
		t.Fatal("lock-screen / null foreground HWND must return false")
	}
	if isWindowActiveForeground(0, 0, true, false) {
		t.Fatal("zero window handle must return false")
	}
}

func TestDPIRoundingRightEdgeClampCOMQueryInterfaceAndPendingScriptCap(t *testing.T) {
	// 1. scaleForDPI / unscaleForDPI round-trip cleanly without 1-2px truncation drift at 125% / 150%.
	for _, dpi := range []uint32{96, 120, 144, 168, 192} {
		for _, logical := range []int{960, 1025, 1281, 1440} {
			phys := scaleForDPI(logical, dpi)
			back := unscaleForDPI(phys, dpi)
			if back != logical {
				t.Fatalf("DPI=%d round-trip drifted: %d -> %d -> %d", dpi, logical, phys, back)
			}
		}
	}

	// 2. ClampWindowRectToMonitor keeps far-right off-screen windows fully inside the work area
	//    so top-right window controls stay accessible.
	work := getMonitorWorkRect(winRect{Left: 0, Top: 0, Right: 1000, Bottom: 700})
	rx, ry, rw, rh := ClampWindowRectToMonitor(50000, 50000, 1000, 700, true, 960, 640)
	if rx+rw > int(work.Right) || ry+rh > int(work.Bottom) || rx < int(work.Left) || ry < int(work.Top) {
		t.Fatalf("far-right/bottom window not clamped inside work area %+v: got (%d,%d %dx%d)", work, rx, ry, rw, rh)
	}

	// 3. COM QueryInterface returns S_OK + this for IID_IUnknown, E_NOINTERFACE + NULL for unknown IIDs,
	//    and E_POINTER for NULL ppvObject.
	handler := &navStartingHandler{vtbl: &navStartingVtbl}
	var outPtr uintptr = 0xdeadbeef
	if hr := navStartingQueryInterface(handler, &iidIUnknown, &outPtr); hr != 0 || outPtr != uintptr(unsafe.Pointer(handler)) {
		t.Fatalf("QI(IID_IUnknown) = (0x%x, 0x%x), want (0, %p)", hr, outPtr, handler)
	}
	otherGUID := windows.GUID{Data1: 0x12345678}
	outPtr = 0xdeadbeef
	if hr := navStartingQueryInterface(handler, &otherGUID, &outPtr); hr != comENoInterface || outPtr != 0 {
		t.Fatalf("QI(unknown) = (0x%x, 0x%x), want (0x%x, 0)", hr, outPtr, comENoInterface)
	}
	if hr := navStartingQueryInterface(handler, &iidIUnknown, nil); hr != comEPointer {
		t.Fatalf("QI(NULL ppv) = 0x%x, want 0x%x", hr, comEPointer)
	}

	// 4. EvalJS pending script queue is bounded by maxPendingScripts.
	h, err := NewHost(WindowOptions{})
	if err != nil {
		t.Fatalf("NewHost: %v", err)
	}
	for i := 0; i < maxPendingScripts+50; i++ {
		if err := h.EvalJS(strconv.Itoa(i)); err != nil {
			t.Fatalf("EvalJS(%d): %v", i, err)
		}
	}
	h.uiMu.Lock()
	qLen := len(h.pendingScripts)
	last := h.pendingScripts[qLen-1]
	h.uiMu.Unlock()
	if qLen != maxPendingScripts {
		t.Fatalf("pendingScripts len = %d, want %d", qLen, maxPendingScripts)
	}
	if last != strconv.Itoa(maxPendingScripts+49) {
		t.Fatalf("pendingScripts tail = %q, want newest script", last)
	}
}

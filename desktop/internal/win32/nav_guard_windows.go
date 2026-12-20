//go:build windows

package win32

import (
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// NavDecision is the security policy verdict for a top-level WebView2 navigation
// or new-window request.
type NavDecision int

const (
	// NavAllow permits WebView2 to navigate inside the app window.
	NavAllow NavDecision = iota
	// NavBlock cancels the navigation silently without launching anything externally.
	NavBlock
	// NavOpenExternal cancels the in-app navigation and opens the URL in the OS browser.
	NavOpenExternal
)

func (d NavDecision) String() string {
	switch d {
	case NavAllow:
		return "allow"
	case NavBlock:
		return "block"
	case NavOpenExternal:
		return "open_external"
	default:
		return "unknown"
	}
}

// IsGoogleOAuthURL reports whether rawURL is an OAuth sign-in / authorization URL
// matching Android AuthUrlMatcher.kt that MUST leave WebView2 for the default
// Windows system browser (Google blocks embedded WebView logins).
func IsGoogleOAuthURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return false
	}
	if host == "accounts.google.com" ||
		strings.HasSuffix(host, ".accounts.google.com") ||
		host == "accounts.googleusercontent.com" ||
		host == "oauth2.googleapis.com" {
		return true
	}
	p := strings.ToLower(parsed.Path)
	if (host == "google.com" || strings.HasSuffix(host, ".google.com")) && strings.Contains(p, "/o/oauth2") {
		return true
	}
	if (host == "paragrav.app" || strings.HasSuffix(host, ".paragrav.app") ||
		host == "antigravity.google" || strings.HasSuffix(host, ".antigravity.google")) &&
		strings.Contains(p, "/auth") {
		return true
	}
	return false
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isWorkbenchOrigin(rawURL string, workbenchPort int) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if !isLoopbackHostname(parsed.Hostname()) {
		return false
	}
	if workbenchPort <= 0 {
		return true
	}
	return parsed.Port() == strconv.Itoa(workbenchPort)
}

// EvaluateNavigation enforces Paragrav Desktop's top-level navigation policy
// (aligned with Android AgyWebViewClient.kt + AuthUrlMatcher.kt):
//   - Allows about:blank, about:srcdoc, blob:, data:
//   - Routes all Google/Paragrav OAuth URLs (accounts.google.com, oauth2.googleapis.com,
//     google.com/o/oauth2*, antigravity.google/auth*, paragrav.app/auth*) directly to
//     the default Windows browser (NavOpenExternal) — checked BEFORE internal googleapis blocks
//   - Blocks internal backend googleapis.com/oauth2/v2/userinfo & googleapis.com/auth API URLs
//   - Allows loopback workbench http://127.0.0.1:<workbenchPort>/* and loopback sidecars
//   - Routes all other http(s):// URLs to the system browser (NavOpenExternal)
//   - Blocks unknown/dangerous schemes (file:, javascript:, ms-msdt:, cmd:, antigravity:, paragrav:, etc.)
func EvaluateNavigation(rawURL string, workbenchPort int) NavDecision {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return NavAllow
	}

	lower := strings.ToLower(trimmed)
	if lower == "about:blank" || lower == "about:srcdoc" || strings.HasPrefix(lower, "blob:") || strings.HasPrefix(lower, "data:") {
		return NavAllow
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return NavBlock
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return NavBlock
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return NavBlock
	}

	// Always open Google/Paragrav OAuth sign-in URLs in the default Windows browser
	// (checked before googleapis.com internal endpoint filters so oauth2.googleapis.com
	// and accounts.google.com?scope=https://www.googleapis.com/auth/... are never blocked).
	if IsGoogleOAuthURL(trimmed) {
		return NavOpenExternal
	}

	// Block internal Google API endpoints from hijacking the top-level WebView.
	if host == "googleapis.com" || host == "www.googleapis.com" {
		p := strings.ToLower(parsed.Path)
		if strings.HasPrefix(p, "/oauth2/v2/userinfo") || strings.HasPrefix(p, "/auth") {
			return NavBlock
		}
	}

	// Allow only the trusted Workbench loopback port in the top-level WebView;
	// other loopback ports (e.g. local dev servers) open in the external browser.
	if isLoopbackHostname(host) {
		if workbenchPort <= 0 || parsed.Port() == strconv.Itoa(workbenchPort) {
			return NavAllow
		}
		return NavOpenExternal
	}

	return NavOpenExternal
}

// EvaluateSubframeNavigation mirrors Android AgyWebViewClient.kt's subframe policy:
// permits https:, about:, blob:, data:, and ALL loopback HTTP plugin sidecar iframes
// (e.g. Swarm http://127.0.0.1:<ephemeral>/*, http://localhost:<ephemeral>/*) while
// blocking insecure external http: and file:/javascript:/intent: subframes.
func EvaluateSubframeNavigation(rawURL string) NavDecision {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return NavAllow
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "about:") || strings.HasPrefix(lower, "blob:") || strings.HasPrefix(lower, "data:") {
		return NavAllow
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return NavBlock
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme == "https" {
		return NavAllow
	}
	if scheme == "http" && isLoopbackHostname(parsed.Hostname()) {
		return NavAllow
	}
	return NavBlock
}

// ICoreWebView2 / ICoreWebView2Controller vtable indices verified against
// go-webview2@v1.0.23/pkg/edge/corewebview2.go and ICoreWebView2Controller.go.
const (
	vtblICoreWebView2AddNavigationStarting          = 7
	vtblICoreWebView2RemoveNavigationStarting       = 8
	vtblICoreWebView2AddFrameNavigationStarting      = 17
	vtblICoreWebView2RemoveFrameNavigationStarting   = 18
	vtblICoreWebView2AddPermissionRequested          = 23
	vtblICoreWebView2RemovePermissionRequested       = 24
	vtblICoreWebView2Reload                          = 31
	vtblICoreWebView2AddNewWindowRequested           = 44
	vtblICoreWebView2RemoveNewWindowRequested        = 45
	vtblICoreWebView2CtrlAddAcceleratorKeyPressed    = 19
	vtblICoreWebView2CtrlRemoveAcceleratorKeyPressed = 20
	vtblNavStartingArgsGetUri                        = 3
	vtblNavStartingArgsPutCancel                     = 8
	vtblNewWindowArgsGetUri                          = 3
	vtblNewWindowArgsPutHandled                      = 6
	vtblPermRequestedArgsGetUri                      = 3
	vtblPermRequestedArgsGetPermissionKind           = 4
	vtblPermRequestedArgsPutState                    = 7

	comENoInterface uintptr = 0x80004002
	comEPointer     uintptr = 0x80004003
)

var iidIUnknown = windows.GUID{
	Data1: 0x00000000,
	Data2: 0x0000,
	Data3: 0x0000,
	Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
}

func comQueryInterfaceIUnknown(thisPtr uintptr, riid *windows.GUID, ppvObject *uintptr) uintptr {
	if ppvObject == nil {
		return comEPointer
	}
	*ppvObject = 0
	if riid == nil {
		return comENoInterface
	}
	if *riid == iidIUnknown {
		*ppvObject = thisPtr
		return 0 // S_OK
	}
	return comENoInterface
}

type comEventHandlerVtbl struct {
	QueryInterface edge.ComProc
	AddRef         edge.ComProc
	Release        edge.ComProc
	Invoke         edge.ComProc
}

type comObject struct {
	vtbl *[64]edge.ComProc
}

type navStartingHandler struct {
	vtbl          *comEventHandlerVtbl
	workbenchPort atomic.Int64
	onOpenExt     func(rawURL string)
}

type frameNavStartingHandler struct {
	vtbl *comEventHandlerVtbl
}

type newWindowHandler struct {
	vtbl          *comEventHandlerVtbl
	workbenchPort atomic.Int64
	onOpenExt     func(rawURL string)
	onNavigate    func(rawURL string)
}

type acceleratorKeyHandler struct {
	vtbl  *comEventHandlerVtbl
	onKey func(vk uint, repeat bool) bool
}

type permissionRequestedHandler struct {
	vtbl          *comEventHandlerVtbl
	workbenchPort atomic.Int64
}

var (
	navStartingVtbl = comEventHandlerVtbl{
		QueryInterface: edge.NewComProc(navStartingQueryInterface),
		AddRef:         edge.NewComProc(navStartingAddRef),
		Release:        edge.NewComProc(navStartingRelease),
		Invoke:         edge.NewComProc(navStartingInvoke),
	}
	frameNavStartingVtbl = comEventHandlerVtbl{
		QueryInterface: edge.NewComProc(frameNavStartingQueryInterface),
		AddRef:         edge.NewComProc(frameNavStartingAddRef),
		Release:        edge.NewComProc(frameNavStartingRelease),
		Invoke:         edge.NewComProc(frameNavStartingInvoke),
	}
	newWindowVtbl = comEventHandlerVtbl{
		QueryInterface: edge.NewComProc(newWindowQueryInterface),
		AddRef:         edge.NewComProc(newWindowAddRef),
		Release:        edge.NewComProc(newWindowRelease),
		Invoke:         edge.NewComProc(newWindowInvoke),
	}
	acceleratorKeyVtbl = comEventHandlerVtbl{
		QueryInterface: edge.NewComProc(acceleratorKeyQueryInterface),
		AddRef:         edge.NewComProc(acceleratorKeyAddRef),
		Release:        edge.NewComProc(acceleratorKeyRelease),
		Invoke:         edge.NewComProc(acceleratorKeyInvoke),
	}
	permissionRequestedVtbl = comEventHandlerVtbl{
		QueryInterface: edge.NewComProc(permissionRequestedQueryInterface),
		AddRef:         edge.NewComProc(permissionRequestedAddRef),
		Release:        edge.NewComProc(permissionRequestedRelease),
		Invoke:         edge.NewComProc(permissionRequestedInvoke),
	}
)

func isTrustedWorkbenchOriginURI(rawURI string, workbenchPort int) bool {
	if workbenchPort <= 0 {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURI))
	if err != nil {
		return false
	}
	if !strings.EqualFold(parsed.Scheme, "http") {
		return false
	}
	if !isLoopbackHostname(parsed.Hostname()) {
		return false
	}
	return parsed.Port() == strconv.Itoa(workbenchPort)
}

func permissionRequestedQueryInterface(this *permissionRequestedHandler, riid *windows.GUID, ppv *uintptr) uintptr {
	return comQueryInterfaceIUnknown(uintptr(unsafe.Pointer(this)), riid, ppv)
}
func permissionRequestedAddRef(_ *permissionRequestedHandler) uintptr  { return 1 }
func permissionRequestedRelease(_ *permissionRequestedHandler) uintptr { return 1 }

func permissionRequestedInvoke(this *permissionRequestedHandler, _ uintptr, args *comObject) uintptr {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[win32/perm] recovered panic in PermissionRequested: %v", rec)
		}
	}()
	if this == nil || args == nil || args.vtbl == nil {
		return 0
	}
	uri, ok := comGetStringProp(args, vtblPermRequestedArgsGetUri)
	if !ok {
		return 0
	}
	var kind edge.CoreWebView2PermissionKind
	hr, _, _ := args.vtbl[vtblPermRequestedArgsGetPermissionKind].Call(
		uintptr(unsafe.Pointer(args)),
		uintptr(unsafe.Pointer(&kind)),
	)
	if windows.Handle(hr) != windows.S_OK {
		return 0
	}
	state := edge.CoreWebView2PermissionStateDeny
	if isTrustedWorkbenchOriginURI(uri, int(this.workbenchPort.Load())) {
		switch kind {
		case edge.CoreWebView2PermissionKindClipboardRead,
			edge.CoreWebView2PermissionKindNotifications,
			edge.CoreWebView2PermissionKindMicrophone:
			state = edge.CoreWebView2PermissionStateAllow
		}
	}
	_, _, _ = args.vtbl[vtblPermRequestedArgsPutState].Call(
		uintptr(unsafe.Pointer(args)),
		uintptr(state),
	)
	return 0
}

func navStartingQueryInterface(this *navStartingHandler, riid *windows.GUID, ppv *uintptr) uintptr {
	return comQueryInterfaceIUnknown(uintptr(unsafe.Pointer(this)), riid, ppv)
}
func navStartingAddRef(_ *navStartingHandler) uintptr  { return 1 }
func navStartingRelease(_ *navStartingHandler) uintptr { return 1 }

func navStartingInvoke(this *navStartingHandler, _ uintptr, args *comObject) uintptr {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[win32/nav] recovered panic in NavigationStarting: %v", rec)
		}
	}()
	if this == nil || args == nil {
		return 0
	}
	uri, ok := comGetStringProp(args, vtblNavStartingArgsGetUri)
	if !ok {
		return 0
	}

	decision := EvaluateNavigation(uri, int(this.workbenchPort.Load()))
	switch decision {
	case NavAllow:
		return 0
	case NavBlock:
		comPutBoolProp(args, vtblNavStartingArgsPutCancel, true)
		return 0
	case NavOpenExternal:
		comPutBoolProp(args, vtblNavStartingArgsPutCancel, true)
		if this.onOpenExt != nil {
			go this.onOpenExt(uri)
		}
		return 0
	}
	return 0
}

func frameNavStartingQueryInterface(this *frameNavStartingHandler, riid *windows.GUID, ppv *uintptr) uintptr {
	return comQueryInterfaceIUnknown(uintptr(unsafe.Pointer(this)), riid, ppv)
}
func frameNavStartingAddRef(_ *frameNavStartingHandler) uintptr  { return 1 }
func frameNavStartingRelease(_ *frameNavStartingHandler) uintptr { return 1 }

func frameNavStartingInvoke(this *frameNavStartingHandler, _ uintptr, args *comObject) uintptr {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[win32/nav] recovered panic in FrameNavigationStarting: %v", rec)
		}
	}()
	if this == nil || args == nil {
		return 0
	}
	uri, ok := comGetStringProp(args, vtblNavStartingArgsGetUri)
	if !ok {
		return 0
	}
	if EvaluateSubframeNavigation(uri) != NavAllow {
		comPutBoolProp(args, vtblNavStartingArgsPutCancel, true)
	}
	return 0
}

func newWindowQueryInterface(this *newWindowHandler, riid *windows.GUID, ppv *uintptr) uintptr {
	return comQueryInterfaceIUnknown(uintptr(unsafe.Pointer(this)), riid, ppv)
}
func newWindowAddRef(_ *newWindowHandler) uintptr  { return 1 }
func newWindowRelease(_ *newWindowHandler) uintptr { return 1 }

func newWindowInvoke(this *newWindowHandler, _ uintptr, args *comObject) uintptr {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[win32/nav] recovered panic in NewWindowRequested: %v", rec)
		}
	}()
	if this == nil || args == nil {
		return 0
	}
	// Always mark handled so WebView2 never spawns an unmanaged browser popup window.
	comPutBoolProp(args, vtblNewWindowArgsPutHandled, true)

	uri, ok := comGetStringProp(args, vtblNewWindowArgsGetUri)
	if !ok || strings.TrimSpace(uri) == "" {
		return 0
	}

	wbPort := int(this.workbenchPort.Load())
	decision := EvaluateNavigation(uri, wbPort)
	switch decision {
	case NavOpenExternal:
		if this.onOpenExt != nil {
			go this.onOpenExt(uri)
		}
	case NavAllow:
		// Only navigate the main workbench for URLs on the workbench origin itself;
		// open sidecar or external loopback popups in the system browser so they never
		// hijack the main Paragrav workbench view.
		if isWorkbenchOrigin(uri, wbPort) {
			if this.onNavigate != nil {
				this.onNavigate(uri)
			}
		} else if this.onOpenExt != nil {
			go this.onOpenExt(uri)
		}
	case NavBlock:
		// Swallow blocked popups silently.
	}
	return 0
}

func acceleratorKeyQueryInterface(this *acceleratorKeyHandler, riid *windows.GUID, ppv *uintptr) uintptr {
	return comQueryInterfaceIUnknown(uintptr(unsafe.Pointer(this)), riid, ppv)
}
func acceleratorKeyAddRef(_ *acceleratorKeyHandler) uintptr  { return 1 }
func acceleratorKeyRelease(_ *acceleratorKeyHandler) uintptr { return 1 }

// acceleratorKeyInvoke handles ICoreWebView2Controller::AcceleratorKeyPressed directly
// to avoid go-webview2@v1.0.23's bug that unconditionally overwrites PutHandled(true)
// with PutHandled(false) at the end of Chromium.AcceleratorKeyPressed.
func acceleratorKeyInvoke(this *acceleratorKeyHandler, _ uintptr, args *edge.ICoreWebView2AcceleratorKeyPressedEventArgs) uintptr {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[win32/accel] recovered panic in AcceleratorKeyPressed: %v", rec)
		}
	}()
	if this == nil || args == nil || this.onKey == nil {
		return 0
	}
	eventKind, err := args.GetKeyEventKind()
	if err != nil {
		return 0
	}
	if eventKind != edge.COREWEBVIEW2_KEY_EVENT_KIND_KEY_DOWN &&
		eventKind != edge.COREWEBVIEW2_KEY_EVENT_KIND_SYSTEM_KEY_DOWN {
		return 0
	}
	vk, err := args.GetVirtualKey()
	if err != nil {
		return 0
	}
	status, stErr := args.GetPhysicalKeyStatus()
	repeat := stErr == nil && status.WasKeyDown
	if this.onKey(vk, repeat) {
		_ = args.PutHandled(true)
	}
	return 0
}

func comGetStringProp(obj *comObject, vtableSlot int) (string, bool) {
	if obj == nil || obj.vtbl == nil {
		return "", false
	}
	var out *uint16
	hr, _, _ := obj.vtbl[vtableSlot].Call(uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&out)))
	if windows.Handle(hr) != windows.S_OK || out == nil {
		return "", false
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(out))
	return windows.UTF16PtrToString(out), true
}

func comPutBoolProp(obj *comObject, vtableSlot int, value bool) {
	if obj == nil || obj.vtbl == nil {
		return
	}
	var v uintptr
	if value {
		v = 1
	}
	_, _, _ = obj.vtbl[vtableSlot].Call(uintptr(unsafe.Pointer(obj)), v)
}

func callRemoveEventToken(proc edge.ComProc, iface uintptr, token int64) {
	if proc == 0 || iface == 0 {
		return
	}
	if unsafe.Sizeof(uintptr(0)) == 8 {
		_, _, _ = proc.Call(iface, uintptr(token))
		return
	}
	_, _, _ = proc.Call(iface, uintptr(uint32(token)), uintptr(uint32(uint64(token)>>32)))
}

func reloadWebView(webview *edge.ICoreWebView2) {
	if webview == nil {
		return
	}
	obj := (*comObject)(unsafe.Pointer(webview))
	if obj.vtbl == nil {
		return
	}
	_, _, _ = obj.vtbl[vtblICoreWebView2Reload].Call(uintptr(unsafe.Pointer(webview)))
}

type navGuards struct {
	navStarting      *navStartingHandler
	frameNavStarting *frameNavStartingHandler
	newWindow        *newWindowHandler
	accelKey         *acceleratorKeyHandler
	permReq          *permissionRequestedHandler

	navToken   int64
	hasNav     bool
	frameToken int64
	hasFrame   bool
	nwToken    int64
	hasNW      bool
	accelToken int64
	hasAccel   bool
	permToken  int64
	hasPerm    bool
}

func (g *navGuards) setWorkbenchPort(port int) {
	if g == nil {
		return
	}
	if g.navStarting != nil {
		g.navStarting.workbenchPort.Store(int64(port))
	}
	if g.newWindow != nil {
		g.newWindow.workbenchPort.Store(int64(port))
	}
	if g.permReq != nil {
		g.permReq.workbenchPort.Store(int64(port))
	}
}

func (g *navGuards) detach(chromium *edge.Chromium) {
	if g == nil || chromium == nil {
		return
	}
	controller := chromium.GetController()
	if controller == nil {
		return
	}
	if g.hasAccel {
		ctrlObj := (*comObject)(unsafe.Pointer(controller))
		if ctrlObj.vtbl != nil {
			callRemoveEventToken(
				ctrlObj.vtbl[vtblICoreWebView2CtrlRemoveAcceleratorKeyPressed],
				uintptr(unsafe.Pointer(controller)),
				g.accelToken,
			)
		}
		g.hasAccel = false
	}
	webview, err := controller.GetCoreWebView2()
	if err != nil || webview == nil {
		return
	}
	defer webview.Release()

	wvObj := (*comObject)(unsafe.Pointer(webview))
	if wvObj.vtbl == nil {
		return
	}
	wvPtr := uintptr(unsafe.Pointer(webview))
	if g.hasNav {
		callRemoveEventToken(wvObj.vtbl[vtblICoreWebView2RemoveNavigationStarting], wvPtr, g.navToken)
		g.hasNav = false
	}
	if g.hasFrame {
		callRemoveEventToken(wvObj.vtbl[vtblICoreWebView2RemoveFrameNavigationStarting], wvPtr, g.frameToken)
		g.hasFrame = false
	}
	if g.hasNW {
		callRemoveEventToken(wvObj.vtbl[vtblICoreWebView2RemoveNewWindowRequested], wvPtr, g.nwToken)
		g.hasNW = false
	}
	if g.hasPerm {
		callRemoveEventToken(wvObj.vtbl[vtblICoreWebView2RemovePermissionRequested], wvPtr, g.permToken)
		g.hasPerm = false
	}
}

// attachNavigationGuards hooks ICoreWebView2::add_NavigationStarting,
// add_FrameNavigationStarting, add_NewWindowRequested, and
// ICoreWebView2Controller::add_AcceleratorKeyPressed on chromium's WebView2.
// The returned *navGuards MUST be kept alive for the lifetime of the WebView2
// and detached via detach() before Controller::Close().
func attachNavigationGuards(
	chromium *edge.Chromium,
	workbenchPort int,
	onOpenExt func(rawURL string),
	onNavigate func(rawURL string),
	onAccelKey func(vk uint, repeat bool) bool,
) (*navGuards, error) {
	if chromium == nil {
		return nil, fmt.Errorf("win32: nil chromium instance")
	}
	controller := chromium.GetController()
	if controller == nil {
		return nil, fmt.Errorf("win32: nil WebView2 controller")
	}
	webview, err := controller.GetCoreWebView2()
	if err != nil || webview == nil {
		return nil, fmt.Errorf("win32: GetCoreWebView2 failed: %w", err)
	}
	defer webview.Release()

	wvObj := (*comObject)(unsafe.Pointer(webview))
	if wvObj.vtbl == nil {
		return nil, fmt.Errorf("win32: nil CoreWebView2 vtable")
	}

	guards := &navGuards{
		navStarting: &navStartingHandler{
			vtbl:      &navStartingVtbl,
			onOpenExt: onOpenExt,
		},
		frameNavStarting: &frameNavStartingHandler{
			vtbl: &frameNavStartingVtbl,
		},
		newWindow: &newWindowHandler{
			vtbl:       &newWindowVtbl,
			onOpenExt:  onOpenExt,
			onNavigate: onNavigate,
		},
		permReq: &permissionRequestedHandler{
			vtbl: &permissionRequestedVtbl,
		},
	}
	guards.setWorkbenchPort(workbenchPort)

	var navToken int64
	hr, _, _ := wvObj.vtbl[vtblICoreWebView2AddNavigationStarting].Call(
		uintptr(unsafe.Pointer(webview)),
		uintptr(unsafe.Pointer(guards.navStarting)),
		uintptr(unsafe.Pointer(&navToken)),
	)
	if windows.Handle(hr) != windows.S_OK {
		return nil, fmt.Errorf("win32: add_NavigationStarting failed: 0x%08x", uint32(hr))
	}
	guards.navToken = navToken
	guards.hasNav = true

	var frameToken int64
	hr, _, _ = wvObj.vtbl[vtblICoreWebView2AddFrameNavigationStarting].Call(
		uintptr(unsafe.Pointer(webview)),
		uintptr(unsafe.Pointer(guards.frameNavStarting)),
		uintptr(unsafe.Pointer(&frameToken)),
	)
	if windows.Handle(hr) != windows.S_OK {
		log.Printf("[win32/nav] add_FrameNavigationStarting warning: 0x%08x", uint32(hr))
	} else {
		guards.frameToken = frameToken
		guards.hasFrame = true
	}

	var nwToken int64
	hr, _, _ = wvObj.vtbl[vtblICoreWebView2AddNewWindowRequested].Call(
		uintptr(unsafe.Pointer(webview)),
		uintptr(unsafe.Pointer(guards.newWindow)),
		uintptr(unsafe.Pointer(&nwToken)),
	)
	if windows.Handle(hr) != windows.S_OK {
		guards.detach(chromium)
		return nil, fmt.Errorf("win32: add_NewWindowRequested failed: 0x%08x", uint32(hr))
	}
	guards.nwToken = nwToken
	guards.hasNW = true

	var permToken int64
	hr, _, _ = wvObj.vtbl[vtblICoreWebView2AddPermissionRequested].Call(
		uintptr(unsafe.Pointer(webview)),
		uintptr(unsafe.Pointer(guards.permReq)),
		uintptr(unsafe.Pointer(&permToken)),
	)
	if windows.Handle(hr) != windows.S_OK {
		log.Printf("[win32/perm] add_PermissionRequested warning: 0x%08x", uint32(hr))
	} else {
		guards.permToken = permToken
		guards.hasPerm = true
	}

	if onAccelKey != nil {
		ctrlObj := (*comObject)(unsafe.Pointer(controller))
		if ctrlObj.vtbl != nil {
			guards.accelKey = &acceleratorKeyHandler{
				vtbl:  &acceleratorKeyVtbl,
				onKey: onAccelKey,
			}
			var accelToken int64
			hr, _, _ = ctrlObj.vtbl[vtblICoreWebView2CtrlAddAcceleratorKeyPressed].Call(
				uintptr(unsafe.Pointer(controller)),
				uintptr(unsafe.Pointer(guards.accelKey)),
				uintptr(unsafe.Pointer(&accelToken)),
			)
			if windows.Handle(hr) != windows.S_OK {
				log.Printf("[win32/accel] add_AcceleratorKeyPressed warning: 0x%08x", uint32(hr))
			} else {
				guards.accelToken = accelToken
				guards.hasAccel = true
			}
		}
	}

	return guards, nil
}

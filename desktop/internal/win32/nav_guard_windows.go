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

	// Allow loopback workbench and local sidecar ports.
	if isLoopbackHostname(host) {
		if workbenchPort > 0 && parsed.Port() == strconv.Itoa(workbenchPort) {
			return NavAllow
		}
		return NavAllow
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

// ICoreWebView2 vtable indices verified against go-webview2@v1.0.23/pkg/edge/corewebview2.go.
const (
	vtblICoreWebView2AddNavigationStarting      = 7
	vtblICoreWebView2AddFrameNavigationStarting = 17
	vtblICoreWebView2AddNewWindowRequested      = 44
	vtblNavStartingArgsGetUri                   = 3
	vtblNavStartingArgsPutCancel                = 8
	vtblNewWindowArgsGetUri                     = 3
	vtblNewWindowArgsPutHandled                 = 6
)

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
)

func navStartingQueryInterface(_ *navStartingHandler, _, _ uintptr) uintptr { return 0 }
func navStartingAddRef(_ *navStartingHandler) uintptr                       { return 1 }
func navStartingRelease(_ *navStartingHandler) uintptr                      { return 1 }

func navStartingInvoke(this *navStartingHandler, _ uintptr, args *comObject) uintptr {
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

func frameNavStartingQueryInterface(_ *frameNavStartingHandler, _, _ uintptr) uintptr { return 0 }
func frameNavStartingAddRef(_ *frameNavStartingHandler) uintptr                       { return 1 }
func frameNavStartingRelease(_ *frameNavStartingHandler) uintptr                      { return 1 }

func frameNavStartingInvoke(this *frameNavStartingHandler, _ uintptr, args *comObject) uintptr {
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

func newWindowQueryInterface(_ *newWindowHandler, _, _ uintptr) uintptr { return 0 }
func newWindowAddRef(_ *newWindowHandler) uintptr                       { return 1 }
func newWindowRelease(_ *newWindowHandler) uintptr                      { return 1 }

func newWindowInvoke(this *newWindowHandler, _ uintptr, args *comObject) uintptr {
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

type navGuards struct {
	navStarting      *navStartingHandler
	frameNavStarting *frameNavStartingHandler
	newWindow        *newWindowHandler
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
}

// attachNavigationGuards hooks ICoreWebView2::add_NavigationStarting,
// add_FrameNavigationStarting, and add_NewWindowRequested on chromium's CoreWebView2.
// The returned *navGuards MUST be kept alive for the lifetime of the WebView2.
func attachNavigationGuards(
	chromium *edge.Chromium,
	workbenchPort int,
	onOpenExt func(rawURL string),
	onNavigate func(rawURL string),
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

	var frameToken int64
	hr, _, _ = wvObj.vtbl[vtblICoreWebView2AddFrameNavigationStarting].Call(
		uintptr(unsafe.Pointer(webview)),
		uintptr(unsafe.Pointer(guards.frameNavStarting)),
		uintptr(unsafe.Pointer(&frameToken)),
	)
	if windows.Handle(hr) != windows.S_OK {
		log.Printf("[win32/nav] add_FrameNavigationStarting warning: 0x%08x", uint32(hr))
	}

	var nwToken int64
	hr, _, _ = wvObj.vtbl[vtblICoreWebView2AddNewWindowRequested].Call(
		uintptr(unsafe.Pointer(webview)),
		uintptr(unsafe.Pointer(guards.newWindow)),
		uintptr(unsafe.Pointer(&nwToken)),
	)
	if windows.Handle(hr) != windows.S_OK {
		return nil, fmt.Errorf("win32: add_NewWindowRequested failed: 0x%08x", uint32(hr))
	}

	return guards, nil
}

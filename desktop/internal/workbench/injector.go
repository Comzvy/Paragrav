package workbench

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"paragrav-desktop/assets"
	"paragrav-desktop/internal/config"
)

const readyScriptPath = "./generated/patches/startup_ready.js"

var localAssetTagAttrRe = regexp.MustCompile(`(?i)(<(?:script|link)\b[^>]*?\b(?:src|href)\s*=\s*)(["'])(\./[^"']+)(["'])`)

// BuildDesktopCSP builds the workbench Content-Security-Policy permitting
// same-origin loopback assets, ws://127.0.0.1:<uiPort>, http://127.0.0.1:*,
// https:, data:, and blob:.
func BuildDesktopCSP(uiPort int) string {
	wsOrigin := "ws://127.0.0.1:*"
	if uiPort > 0 {
		wsOrigin = fmt.Sprintf("ws://127.0.0.1:%d", uiPort)
	}
	return strings.Join([]string{
		"default-src 'self' https: http://127.0.0.1:* http://localhost:* data: blob:",
		"script-src 'self' 'unsafe-inline' 'unsafe-eval' http://127.0.0.1:* http://localhost:* blob: data:",
		"style-src 'self' 'unsafe-inline' https: http://127.0.0.1:* http://localhost:*",
		"img-src 'self' https: http://127.0.0.1:* data: blob:",
		"font-src 'self' https: data:",
		"media-src 'self' https: data: blob:",
		"connect-src 'self' " + wsOrigin + " http://127.0.0.1:* http://localhost:* https: wss: ws:",
		"frame-src 'self' https: http://localhost:* http://127.0.0.1:* data: blob:",
		"worker-src 'self' blob: data:",
		"object-src 'none'",
		"base-uri 'self'",
	}, "; ")
}

// BootInjectionData captures all per-session values spliced into <head>.
type BootInjectionData struct {
	AppConfigJSON    string
	EndpointsJSON    string
	CSRFToken        string
	HostTheme        string
	ResolvedTheme    string
	SystemTheme      string
	BridgeToken      string
	KeepScreenOn     bool
	AmbientThemeJSON string
	AmbientEnabled   bool
	NativeTitlebar   bool
	SidebarWidth     int
	RightPanelWidth  int
	UIPort           int
	WebAssetVersion  string
	DeskAssetVersion string
	IncludeStartupJS bool
}

// InjectWorkbenchHTML rewrites static "./..." asset tags with ?v=<webVer> and
// injects CSP, window.__APP_CONFIG__ / __AG_* globals, desktop-bridge.js
// (STRICTLY BEFORE theme-bootstrap.js), startup_ready.js, and
// desktop-ergonomics.{css,js} at the top of <head>.
func InjectWorkbenchHTML(rawHTML string, data BootInjectionData) string {
	versioned := AppendAssetVersionToHTML(rawHTML, data.WebAssetVersion)
	return injectHeadSnippet(versioned, buildBootHeadSnippet(data))
}

// InjectStandaloneHTML injects the desktop CSP, boot globals, desktop-bridge.js,
// and desktop-ergonomics.{css,js} into standalone.html <head>.
func InjectStandaloneHTML(rawHTML string, data BootInjectionData) string {
	data.IncludeStartupJS = false
	return injectHeadSnippet(rawHTML, buildBootHeadSnippet(data))
}

func buildBootHeadSnippet(data BootInjectionData) string {
	csp := BuildDesktopCSP(data.UIPort)
	deskVer := SanitizeVersionToken(data.DeskAssetVersion)
	if deskVer == "" {
		deskVer = assets.AssetVersion()
	}

	appCfg := strings.TrimSpace(data.AppConfigJSON)
	if appCfg == "" || !json.Valid([]byte(appCfg)) {
		appCfg = "{}"
	}
	endpoints := strings.TrimSpace(data.EndpointsJSON)
	if endpoints == "" || !json.Valid([]byte(endpoints)) {
		endpoints = "{}"
	}

	var b strings.Builder
	b.Grow(1024)
	b.WriteString(`<meta http-equiv="Content-Security-Policy" content="`)
	b.WriteString(csp)
	b.WriteString(`">`)
	b.WriteString(`<script>(function(){`)
	b.WriteString(`window.__APP_CONFIG__=`)
	b.WriteString(escapeJSONForInlineScript(appCfg))
	b.WriteString(`;window.__AG_ENDPOINTS__=`)
	b.WriteString(escapeJSONForInlineScript(endpoints))
	b.WriteString(`;window.__AG_CSRF__=`)
	b.WriteString(jsStringLiteral(data.CSRFToken))
	b.WriteString(`;window.__AG_HOST_THEME__=`)
	b.WriteString(jsStringLiteral(data.HostTheme))
	b.WriteString(`;window.__AG_RESOLVED_THEME__=`)
	b.WriteString(jsStringLiteral(data.ResolvedTheme))
	b.WriteString(`;window.__AG_SYSTEM_THEME__=`)
	b.WriteString(jsStringLiteral(data.SystemTheme))
	b.WriteString(`;window.__AG_NATIVE_BRIDGE_TOKEN__=`)
	b.WriteString(jsStringLiteral(data.BridgeToken))
	b.WriteString(`;window.__AG_TOUCH_HAPTICS_ENABLED__=false`)
	b.WriteString(fmt.Sprintf(`;window.__AG_KEEP_SCREEN_ON__=%t`, data.KeepScreenOn))
	ambientJSON := strings.TrimSpace(data.AmbientThemeJSON)
	if ambientJSON == "" || !json.Valid([]byte(ambientJSON)) {
		ambientJSON = `{"enabled":false,"color":"#264AD9","glass":"balanced","glow":"rich"}`
	}
	b.WriteString(`;window.__AG_AMBIENT_THEME__=`)
	b.WriteString(escapeJSONForInlineScript(ambientJSON))
	b.WriteString(`;window.__AG_DESKTOP_PLATFORM__="windows"`)
	b.WriteString(fmt.Sprintf(`;window.__AG_NATIVE_TITLEBAR__=%t`, data.NativeTitlebar))
	if data.SidebarWidth > 0 {
		b.WriteString(fmt.Sprintf(`;window.__AG_INITIAL_SIDEBAR_WIDTH__=%d`, data.SidebarWidth))
	}
	if data.RightPanelWidth > 0 {
		b.WriteString(fmt.Sprintf(`;window.__AG_INITIAL_RIGHT_PANEL_WIDTH__=%d`, data.RightPanelWidth))
	}
	themeClass := "dark"
	if !data.AmbientEnabled && strings.EqualFold(strings.TrimSpace(data.ResolvedTheme), "light") {
		themeClass = "light"
	}
	b.WriteString(`;try{var _r=document.documentElement;if(_r){if(window.__AG_DESKTOP_PLATFORM__==="windows"){_r.setAttribute("data-agy-desktop-platform","windows");_r.setAttribute("data-agy-desktop-mode","true");_r.setAttribute("data-agy-native-titlebar",`)
	b.WriteString(fmt.Sprintf(`%q`, fmt.Sprintf("%t", data.NativeTitlebar)))
	b.WriteString(`);}_r.setAttribute("data-theme",`)
	b.WriteString(jsStringLiteral(themeClass))
	b.WriteString(`);`)
	if data.AmbientEnabled {
		b.WriteString(`_r.setAttribute("data-agy-ambient","true");_r.setAttribute("data-agy-custom-theme","true");`)
	}
	b.WriteString(`_r.style.colorScheme=`)
	b.WriteString(jsStringLiteral(themeClass))
	b.WriteString(`;_r.classList.remove("dark","light");_r.classList.add(`)
	b.WriteString(jsStringLiteral(themeClass))
	b.WriteString(`);}}catch(_){}`)
	b.WriteString(`;try{if(window.history&&typeof window.history.replaceState==="function"&&window.location&&window.location.search&&window.location.search.indexOf("boot=")!==-1){var _u=new URL(window.location.href);if(_u.searchParams.has("boot")){_u.searchParams.delete("boot");window.history.replaceState(null,"",_u.pathname+_u.search+_u.hash);}}}catch(_){}`)
	b.WriteString(`;})();</script>`)

	// CRITICAL order: desktop-bridge.js MUST load BEFORE theme-bootstrap.js so
	// window.Android.getSystemTheme() / getTheme() are ready on first paint.
	b.WriteString(`<script src="/__paragrav_assets/desktop-bridge.js?v=`)
	b.WriteString(deskVer)
	b.WriteString(`"></script>`)

	if data.IncludeStartupJS {
		readyURL := AppendVersionToURL(readyScriptPath, data.WebAssetVersion)
		b.WriteString(`<script src="`)
		b.WriteString(readyURL)
		b.WriteString(`"></script>`)
	}

	b.WriteString(`<link rel="stylesheet" href="/__paragrav_assets/desktop-ergonomics.css?v=`)
	b.WriteString(deskVer)
	b.WriteString(`">`)
	b.WriteString(`<script src="/__paragrav_assets/desktop-ergonomics.js?v=`)
	b.WriteString(deskVer)
	b.WriteString(`"></script>`)
	return b.String()
}

func injectHeadSnippet(html, snippet string) string {
	lower := strings.ToLower(html)
	idx := strings.Index(lower, "<head>")
	if idx >= 0 {
		at := idx + len("<head>")
		return html[:at] + "\n" + snippet + html[at:]
	}
	// Support <head ...> with attributes if ever present.
	if headOpen := strings.Index(lower, "<head "); headOpen >= 0 {
		if gt := strings.IndexByte(html[headOpen:], '>'); gt >= 0 {
			at := headOpen + gt + 1
			return html[:at] + "\n" + snippet + html[at:]
		}
	}
	return snippet + html
}

func (s *Server) buildBootInjectionData(r *http.Request, includeStartupJS bool) BootInjectionData {
	baseURL, uiPort := s.effectiveBaseAndPort(r)
	csrf := s.csrfToken()
	hostTheme := s.hostThemeMode()
	if qTheme := strings.TrimSpace(r.URL.Query().Get("hostTheme")); qTheme != "" {
		hostTheme = config.NormalizeThemeMode(qTheme)
	}
	sysTheme := s.systemTheme()
	resolvedTheme := s.resolvedTheme()
	switch hostTheme {
	case config.ThemeModeLight:
		resolvedTheme = "light"
	case config.ThemeModeDark:
		resolvedTheme = "dark"
	case config.ThemeModeSystem:
		resolvedTheme = sysTheme
	}

	keepScreenOn := false
	ambientPrefs := config.DefaultAmbientThemePrefs()
	sidebarWidth := config.DefaultSidebarWidth
	rightPanelWidth := config.DefaultRightPanelWidth
	if s.opts.Prefs != nil {
		p := s.opts.Prefs.Get()
		keepScreenOn = p.KeepScreenOn
		ambientPrefs = config.NormalizeAmbientThemePrefs(p.AmbientTheme)
		sidebarWidth = config.ClampSidebarWidth(p.SidebarWidth)
		rightPanelWidth = config.ClampRightPanelWidth(p.RightPanelWidth)
	}
	if s.opts.Bridge != nil {
		keepScreenOn = s.opts.Bridge.IsKeepScreenOn()
	}
	ambientBytes, err := json.Marshal(ambientPrefs)
	ambientJSON := `{"enabled":false,"color":"#264AD9","glass":"balanced","glow":"rich"}`
	if err == nil && len(ambientBytes) > 0 {
		ambientJSON = string(ambientBytes)
	}

	appCfgJSON := s.buildAppConfigJSON(baseURL, uiPort, csrf, resolvedTheme)
	endpointsJSON := s.buildEndpointsJSON(baseURL, uiPort)

	return BootInjectionData{
		AppConfigJSON:    appCfgJSON,
		EndpointsJSON:    endpointsJSON,
		CSRFToken:        csrf,
		HostTheme:        hostTheme,
		ResolvedTheme:    resolvedTheme,
		SystemTheme:      sysTheme,
		BridgeToken:      s.bridgeToken(),
		KeepScreenOn:     keepScreenOn,
		AmbientThemeJSON: ambientJSON,
		AmbientEnabled:   ambientPrefs.Enabled,
		NativeTitlebar:   s.opts.NativeTitlebar,
		SidebarWidth:     sidebarWidth,
		RightPanelWidth:  rightPanelWidth,
		UIPort:           uiPort,
		WebAssetVersion:  s.assetVersion,
		DeskAssetVersion: assets.AssetVersion(),
		IncludeStartupJS: includeStartupJS,
	}
}

func (s *Server) buildAppConfigJSON(baseURL string, uiPort int, csrf, resolvedTheme string) string {
	cfg := make(map[string]any, 20)
	if s.opts.Bridge != nil {
		raw := strings.TrimSpace(s.opts.Bridge.GetEngineConfigJSON(baseURL, uiPort))
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &cfg)
		}
	}

	workspaceRoot := ""
	if s.opts.Prefs != nil {
		workspaceRoot = strings.TrimSpace(s.opts.Prefs.Get().WorkspaceRoot)
	}
	if workspaceRoot == "" && s.opts.Paths != nil {
		workspaceRoot = s.opts.Paths.WorkspaceDir
	}

	cfg["productName"] = config.AppName
	cfg["appName"] = config.AppName
	cfg["appVersion"] = config.AppVersionName
	cfg["appVersionCode"] = config.AppVersionCode
	cfg["coreVersion"] = config.CoreVersion
	cfg["isStandalone"] = true
	cfg["platform"] = "windows"
	cfg["desktopPlatform"] = "windows"
	cfg["arch"] = runtime.GOARCH
	cfg["engineBaseUrl"] = baseURL
	cfg["enginePort"] = uiPort
	cfg["csrfToken"] = csrf
	cfg["theme"] = resolvedTheme
	cfg["shizukuAvailable"] = false

	if workspaceRoot != "" {
		cfg["workspaceRoot"] = workspaceRoot
	}
	userHome := ""
	if uh, err := os.UserHomeDir(); err == nil && strings.TrimSpace(uh) != "" {
		userHome = filepath.Clean(uh)
	}
	if userHome == "" {
		if workspaceRoot != "" {
			userHome = workspaceRoot
		} else if s.opts.Paths != nil && s.opts.Paths.HomeDir != "" {
			userHome = s.opts.Paths.HomeDir
		} else if runtime.GOOS == "windows" {
			userHome = `C:\`
		}
	}
	if userHome != "" {
		cfg["userHome"] = userHome
	}
	if s.opts.Paths != nil {
		if s.opts.Paths.HomeDir != "" {
			cfg["home"] = s.opts.Paths.HomeDir
		}
		if s.opts.Paths.DataDir != "" {
			cfg["filesDir"] = s.opts.Paths.DataDir
		}
		if s.opts.Paths.AppDataDir != "" {
			cfg["appDataDir"] = s.opts.Paths.AppDataDir
		}
		if s.opts.Paths.TmpDir != "" {
			cfg["tmpDir"] = s.opts.Paths.TmpDir
		}
		if s.opts.Paths.CoreDir != "" {
			cfg["runtimeDir"] = s.opts.Paths.CoreDir
		}
	}

	encoded, err := json.Marshal(cfg)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func (s *Server) buildEndpointsJSON(baseURL string, uiPort int) string {
	ep := make(map[string]any, 4)
	if s.opts.Bridge != nil {
		raw := strings.TrimSpace(s.opts.Bridge.GetEndpointsJSON(baseURL, uiPort))
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &ep)
		}
	}
	// CRITICAL: Point all core endpoints to the HTTP front-door (http://127.0.0.1:<uiPort>),
	// never directly to https://127.0.0.1:45257 (avoids self-signed cert & CORS errors).
	ep["core"] = baseURL
	ep["core_http"] = baseURL
	ep["enginePort"] = uiPort

	encoded, err := json.Marshal(ep)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func (s *Server) handleWorkbenchIndex(w http.ResponseWriter, r *http.Request) {
	if !s.requireUISession(w, r) {
		return
	}
	if s.opts.WebDir == "" {
		s.handleStandalonePage(w, r)
		return
	}
	indexPath := filepath.Join(s.opts.WebDir, "index.html")
	rawBytes, err := os.ReadFile(indexPath)
	if err != nil {
		s.handleStandalonePage(w, r)
		return
	}

	data := s.buildBootInjectionData(r, true)
	injected := InjectWorkbenchHTML(string(rawBytes), data)
	s.writeInjectedHTML(w, r, injected, data.CSRFToken)
}

func (s *Server) handleStandalonePage(w http.ResponseWriter, r *http.Request) {
	if !s.requireUISession(w, r) {
		return
	}
	data := s.buildBootInjectionData(r, false)
	injected := InjectStandaloneHTML(string(assets.StandaloneHTML), data)
	s.writeInjectedHTML(w, r, injected, data.CSRFToken)
}

func (s *Server) writeInjectedHTML(w http.ResponseWriter, r *http.Request, html, csrf string) {
	if csrf != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     "csrfToken",
			Value:    csrf,
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
		})
		http.SetCookie(w, &http.Cookie{
			Name:     "csrf_token",
			Value:    csrf,
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
		})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControlNoStore)
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.writeFrameProtection(w)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(html))
	}
}

func jsStringLiteral(val string) string {
	encoded, err := json.Marshal(val)
	if err != nil {
		return `""`
	}
	return escapeJSONForInlineScript(string(encoded))
}

func escapeJSONForInlineScript(raw string) string {
	r := strings.NewReplacer(
		"</", `<\/`,
		"<!--", `<\!--`,
		"\u2028", `\u2028`,
		"\u2029", `\u2029`,
	)
	return r.Replace(raw)
}

// AppendAssetVersionToHTML mirrors AppHtmlInjector.kt: rewrites local static
// <script src="./..."> and <link href="./..."> URLs to include ?v=<safeVer>,
// leaving HTML comments, inline <script>/<style> bodies, external URLs, data:
// URIs, HTML files, and already-versioned URLs untouched.
func AppendAssetVersionToHTML(html, assetVersion string) string {
	safeVer := SanitizeVersionToken(assetVersion)
	if html == "" || safeVer == "" {
		return html
	}
	n := len(html)
	var out strings.Builder
	out.Grow(n + 256)

	i := 0
	for i < n {
		lt := strings.IndexByte(html[i:], '<')
		if lt < 0 {
			out.WriteString(html[i:])
			break
		}
		lt += i
		out.WriteString(html[i:lt])

		// Preserve HTML comments verbatim.
		if strings.HasPrefix(html[lt:], "<!--") {
			end := strings.Index(html[lt+4:], "-->")
			if end < 0 {
				out.WriteString(html[lt:])
				break
			}
			next := lt + 4 + end + 3
			out.WriteString(html[lt:next])
			i = next
			continue
		}

		if matchesTagStart(html, lt, "script") {
			gt := findTagEnd(html, lt)
			if gt < 0 {
				out.WriteString(html[lt:])
				break
			}
			openTag := html[lt : gt+1]
			out.WriteString(rewriteSingleTag(openTag, safeVer))
			closeStart := findClosingTag(html, gt+1, "script")
			if closeStart < 0 {
				out.WriteString(html[gt+1:])
				break
			}
			closeEnd := strings.IndexByte(html[closeStart:], '>')
			if closeEnd < 0 {
				out.WriteString(html[gt+1:])
				break
			}
			next := closeStart + closeEnd + 1
			out.WriteString(html[gt+1 : next])
			i = next
			continue
		}

		if matchesTagStart(html, lt, "style") {
			gt := findTagEnd(html, lt)
			if gt < 0 {
				out.WriteString(html[lt:])
				break
			}
			closeStart := findClosingTag(html, gt+1, "style")
			if closeStart < 0 {
				out.WriteString(html[lt:])
				break
			}
			closeEnd := strings.IndexByte(html[closeStart:], '>')
			if closeEnd < 0 {
				out.WriteString(html[lt:])
				break
			}
			next := closeStart + closeEnd + 1
			out.WriteString(html[lt:next])
			i = next
			continue
		}

		if matchesTagStart(html, lt, "link") {
			gt := findTagEnd(html, lt)
			if gt < 0 {
				out.WriteString(html[lt:])
				break
			}
			openTag := html[lt : gt+1]
			out.WriteString(rewriteSingleTag(openTag, safeVer))
			i = gt + 1
			continue
		}

		out.WriteByte('<')
		i = lt + 1
	}
	return out.String()
}

func rewriteSingleTag(openTag, safeVer string) string {
	return localAssetTagAttrRe.ReplaceAllStringFunc(openTag, func(match string) string {
		sub := localAssetTagAttrRe.FindStringSubmatch(match)
		if len(sub) != 5 || sub[2] != sub[4] {
			return match
		}
		rewritten := AppendVersionToURL(sub[3], safeVer)
		return sub[1] + sub[2] + rewritten + sub[4]
	})
}

func matchesTagStart(html string, lt int, tagName string) bool {
	nameStart := lt + 1
	nameLen := len(tagName)
	if nameStart+nameLen > len(html) {
		return false
	}
	if !strings.EqualFold(html[nameStart:nameStart+nameLen], tagName) {
		return false
	}
	if nameStart+nameLen == len(html) {
		return true
	}
	c := html[nameStart+nameLen]
	return isASCIIWhitespace(c) || c == '>' || c == '/'
}

func findTagEnd(html string, start int) int {
	var quote byte
	for i := start + 1; i < len(html); i++ {
		c := html[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
		} else if c == '"' || c == '\'' {
			quote = c
		} else if c == '>' {
			return i
		}
	}
	return -1
}

func findClosingTag(html string, fromIndex int, tagName string) int {
	n := len(html)
	nameLen := len(tagName)
	idx := fromIndex
	for idx < n {
		rel := strings.Index(html[idx:], "</")
		if rel < 0 {
			return -1
		}
		pos := idx + rel
		if pos+2+nameLen > n {
			return -1
		}
		if strings.EqualFold(html[pos+2:pos+2+nameLen], tagName) {
			after := pos + 2 + nameLen
			if after == n {
				return pos
			}
			c := html[after]
			if isASCIIWhitespace(c) || c == '>' {
				return pos
			}
		}
		idx = pos + 2
	}
	return -1
}

func isASCIIWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// AppendVersionToURL appends ?v=<safeVer> (or &v=<safeVer>) to cacheable static
// asset URLs, preserving fragments and skipping already-versioned URLs.
func AppendVersionToURL(rawURL, assetVersion string) string {
	safeVer := SanitizeVersionToken(assetVersion)
	if rawURL == "" || safeVer == "" {
		return rawURL
	}
	withoutFrag := rawURL
	frag := ""
	if idx := strings.IndexByte(rawURL, '#'); idx >= 0 {
		withoutFrag = rawURL[:idx]
		frag = rawURL[idx:]
	}
	pathPart := withoutFrag
	queryPart := ""
	if idx := strings.IndexByte(withoutFrag, '?'); idx >= 0 {
		pathPart = withoutFrag[:idx]
		queryPart = withoutFrag[idx+1:]
	}
	if !IsCacheableStaticAsset(pathPart) {
		return rawURL
	}
	if ExtractVersionToken(queryPart) != "" {
		return rawURL
	}
	sep := "?"
	if queryPart != "" {
		sep = "&"
	}
	return withoutFrag + sep + "v=" + safeVer + frag
}

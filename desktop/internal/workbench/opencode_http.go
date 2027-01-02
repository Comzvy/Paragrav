package workbench

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/opencode"
)

const (
	maxOpenCodeProxyBodyBytes = 64 * 1024 * 1024
	maxOpenCodeRulesBytes     = 256 * 1024
	maxOpenCodeHandoffBytes   = 128 * 1024
	maxRecentWorkspaces       = 16
)

var safeOpenCodeIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func (s *Server) openCodeSessionToken() string {
	s.ocTokenOnce.Do(func() {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			if tok, genErr := config.GenerateHexToken(32); genErr == nil {
				s.ocTokenVal = tok
			}
		} else {
			s.ocTokenVal = hex.EncodeToString(buf)
		}
	})
	return s.ocTokenVal
}

func (s *Server) isOpenCodeEngineActive() bool {
	return s.opts.OpenCodeSwitcher != nil && s.opts.OpenCodeSwitcher.ActiveEngine() == "opencode"
}

var openCodeStaticAssetExts = map[string]bool{
	"js": true, "mjs": true, "css": true, "png": true, "jpg": true,
	"jpeg": true, "gif": true, "webp": true, "svg": true, "ico": true,
	"woff": true, "woff2": true, "ttf": true, "otf": true, "wasm": true,
	"map": true, "txt": true,
}

func isOpenCodeStaticAssetPath(pathOnly string) bool {
	if strings.HasPrefix(pathOnly, "/api/") || pathOnly == "/api" ||
		strings.HasPrefix(pathOnly, "/__oc_api/") || pathOnly == "/__oc_api" ||
		strings.HasPrefix(pathOnly, "/__file_raw") ||
		strings.HasPrefix(pathOnly, "/__paragrav_engine/") {
		return false
	}
	if strings.Contains(pathOnly, "..") || strings.ContainsRune(pathOnly, '\\') {
		return false
	}
	low := strings.ToLower(pathOnly)
	dot := strings.LastIndexByte(low, '.')
	slash := strings.LastIndexByte(low, '/')
	if dot <= slash || dot < 0 {
		return false
	}
	return openCodeStaticAssetExts[low[dot+1:]]
}

func (s *Server) buildOpenCodeBootMap() map[string]any {
	defaultWs := s.defaultOpenCodeWorkspace()
	activeWs := s.activeOpenCodeWorkspace()
	bridgeTok := s.bridgeToken()
	hostTheme := s.hostThemeMode()
	sysTheme := s.systemTheme()
	resolvedTheme := s.resolvedTheme()
	return map[string]any{
		"platform":         "windows",
		"activeEngine":     "opencode",
		"useHttpEngineApi": true,
		"appVersion":       config.AppVersionName,
		"nativeTitlebar":   s.opts.NativeTitlebar,
		"bridgeToken":      bridgeTok,
		"workspaceRoot":    activeWs,
		"defaultWorkspace": defaultWs,
		"activeWorkspace":  activeWs,
		"recentWorkspaces": s.recentOpenCodeWorkspaces(),
		"hostTheme":        hostTheme,
		"systemTheme":      sysTheme,
		"resolvedTheme":    resolvedTheme,
		"hostLocale":       "en",
		"capabilities": map[string]any{
			"mcpSync":      true,
			"handoff":      true,
			"skills":       true,
			"plugins":      true,
			"nativeSpa":    true,
			"aiModelsSync": true,
		},
		"ambientTheme": s.resolveOpenCodeAmbientTheme(),
	}
}

func injectOpenCodeBootIntoHTML(html string, bootJSON []byte, bridgeTok string) string {
	bridgeTokJSON, _ := json.Marshal(bridgeTok)
	snippet := "<script>window.__PARAGRAV_OC_BOOT__=" + escapeJSONForInlineScript(string(bootJSON)) +
		";window.__AG_NATIVE_BRIDGE_TOKEN__=" + escapeJSONForInlineScript(string(bridgeTokJSON)) + ";" +
		"window.__AG_DESKTOP_PLATFORM__=\"windows\";</script>" +
		"<script src=\"/__oc_android_boot.js\"></script>"
	low := strings.ToLower(html)
	if idx := strings.Index(low, "</head>"); idx >= 0 {
		return html[:idx] + snippet + html[idx:]
	}
	if re := regexp.MustCompile(`(?i)<head\b[^>]*>`); re.MatchString(html) {
		loc := re.FindStringIndex(html)
		return html[:loc[1]] + snippet + html[loc[1]:]
	}
	return snippet + html
}

// handleOpenCodeBootScript serves web/opencode/__oc_android_boot.js directly so
// OpenCode's official built-in v2 web SPA receives identical Paragrav integration
// on Windows Desktop as on Android.
func (s *Server) handleOpenCodeBootScript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.webDirCanon == "" {
		http.Error(w, "Web directory unavailable", http.StatusNotFound)
		return
	}
	base := filepath.Join(s.webDirCanon, "opencode")
	target := filepath.Clean(filepath.Join(base, "__oc_android_boot.js"))
	if target != base && !strings.HasPrefix(target, base+string(filepath.Separator)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(raw)
}

func (s *Server) setOpenCodeSessionCookie(w http.ResponseWriter) {
	tok := s.openCodeSessionToken()
	if tok == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "paragrav_oc_token",
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) stripBootParam(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return rawQuery
	}
	q.Del(uiBootQueryKey)
	q.Del("oc_token")
	return q.Encode()
}

// handleOpenCodeNativeSPA reverse-proxies OpenCode's official built-in v2 web SPA
// (`opencode.exe serve`) on the same loopback workbench origin — matching Android's
// OpenCodeEngineProxy.kt 1:1 (HTML boot injection, Basic Auth injection server-side,
// SSE flushing, static asset passthrough, and WebSocket PTY tunneling).
func (s *Server) handleOpenCodeNativeSPA(w http.ResponseWriter, r *http.Request) {
	pathOnly := r.URL.Path
	isUpgrade := isWebSocketUpgrade(r)
	isApiOrProtected := strings.HasPrefix(pathOnly, "/api/") ||
		pathOnly == "/api" ||
		strings.HasPrefix(pathOnly, "/__oc_api/") ||
		pathOnly == "/__oc_api" ||
		strings.HasPrefix(pathOnly, "/__file_raw")
	isStatic := !isUpgrade && !isApiOrProtected &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		isOpenCodeStaticAssetPath(pathOnly)

	mintCookies := false
	if isUpgrade || isApiOrProtected || !isStatic {
		hasBoot := false
		if boot := strings.TrimSpace(r.URL.Query().Get(uiBootQueryKey)); boot != "" &&
			s.uiSecret != "" && config.ConstantTimeEqual(s.uiSecret, boot) {
			hasBoot = true
			mintCookies = true
		}
		if !hasBoot && !s.hasUISession(r) && !s.isOpenCodeAuthValid(r) {
			if isApiOrProtected || isUpgrade {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized"})
			} else {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Workbench session required"})
			}
			return
		}
		if !s.isOpenCodeOriginAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
			return
		}
		if hasBoot {
			s.setUISessionCookie(w)
		}
	}

	oc := s.liveOpenCode()
	if oc == nil || oc.Port() <= 0 {
		if isApiOrProtected || isUpgrade {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode engine not ready"})
			return
		}
		// Render a lightweight auto-retrying page while opencode.exe finishes starting.
		s.setOpenCodeSessionCookie(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		s.writeFrameProtection(w)
		dark := s.resolvedTheme() == "dark"
		bg := "#fafafa"
		fg := "#18181b"
		if dark {
			bg = "#080808"
			fg = "#f4f4f5"
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="refresh" content="2"><title>Paragrav — OpenCode</title><style>html,body{margin:0;height:100%%;display:flex;align-items:center;justify-content:center;background:%s;color:%s;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;font-size:14px;}</style></head><body><div>Starting OpenCode engine…</div></body></html>`, bg, fg)
		return
	}

	if r.ContentLength > maxOpenCodeProxyBodyBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "Payload too large"})
		return
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxOpenCodeProxyBodyBytes)
	}

	cleanQuery := s.stripBootParam(r.URL.RawQuery)
	upstreamPath := pathOnly
	switch {
	case strings.HasPrefix(pathOnly, "/__oc_api/"):
		upstreamPath = strings.TrimPrefix(pathOnly, "/__oc_api")
	case pathOnly == "/__oc_api":
		upstreamPath = "/"
	case strings.HasPrefix(pathOnly, "/__file_raw"):
		upstreamPath = "/file/content"
	}
	if upstreamPath == "" {
		upstreamPath = "/"
	}
	if cleanQuery != "" {
		upstreamPath += "?" + cleanQuery
	}

	if isUpgrade {
		s.proxyOpenCodeWebSocket(w, r, upstreamPath)
		return
	}

	targetBase := strings.TrimRight(oc.BaseURL(), "/")
	if targetBase == "" {
		targetBase = fmt.Sprintf("http://127.0.0.1:%d", oc.Port())
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetBase+upstreamPath, r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	req.Header.Set("Authorization", oc.AuthHeader())
	wantHTMLCheck := !isApiOrProtected && !isStatic && (r.Method == http.MethodGet || r.Method == http.MethodHead)
	for k, vals := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" || lk == "authorization" || lk == "cookie" || lk == "origin" ||
			lk == "referer" || lk == "x-paragrav-oc-token" || (wantHTMLCheck && lk == "accept-encoding") {
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}

	transport := s.ocTransport
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 nil,
			DisableCompression:    true,
			ForceAttemptHTTP2:     false,
			ResponseHeaderTimeout: 0,
		}
	}
	client := &http.Client{Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "OpenCode upstream unreachable"})
		return
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	isHTML := wantHTMLCheck && strings.Contains(ct, "text/html")
	isEventStream := strings.Contains(ct, "text/event-stream")

	if isHTML && r.Method == http.MethodGet {
		const maxHTMLBytes = 16 * 1024 * 1024
		rawBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBytes+1))
		if readErr != nil || len(rawBytes) > maxHTMLBytes {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "Failed to read OpenCode HTML"})
			return
		}
		bootJSON, _ := json.Marshal(s.buildOpenCodeBootMap())
		injected := []byte(injectOpenCodeBootIntoHTML(string(rawBytes), bootJSON, s.bridgeToken()))
		for k, vals := range resp.Header {
			lk := strings.ToLower(k)
			if lk == "connection" || lk == "transfer-encoding" || lk == "content-length" ||
				lk == "content-encoding" || lk == "content-security-policy" ||
				lk == "set-cookie" || lk == "cache-control" {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		s.setOpenCodeSessionCookie(w)
		if mintCookies {
			s.setUISessionCookie(w)
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		s.writeFrameProtection(w)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(injected)))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(injected)
		return
	}

	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		if lk == "connection" || lk == "transfer-encoding" || lk == "content-length" {
			continue
		}
		if isEventStream && (lk == "cache-control" || lk == "x-accel-buffering") {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	if isEventStream {
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(resp.StatusCode)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	buf := make([]byte, 8192)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if rerr != nil {
			return
		}
	}
}

func (s *Server) handleOpenCodeStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	relCheck := strings.TrimPrefix(r.URL.Path, "/__paragrav_opencode")
	relCheck = strings.TrimPrefix(relCheck, "/")
	if relCheck == "" || relCheck == "index.html" {
		if !s.requireUISession(w, r) {
			return
		}
	}
	rel := strings.TrimPrefix(r.URL.Path, "/__paragrav_opencode")
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		rel = "index.html"
	}
	if strings.Contains(rel, "..") || strings.ContainsRune(rel, '\\') {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if s.webDirCanon == "" {
		http.Error(w, "Web directory unavailable", http.StatusNotFound)
		return
	}
	if rel == "ai_models_menu.js" || rel == "engine_switcher.js" {
		patchesBase := filepath.Join(s.webDirCanon, "generated", "patches")
		patchedTarget := filepath.Clean(filepath.Join(patchesBase, rel))
		if patchedTarget != patchesBase && !strings.HasPrefix(patchedTarget, patchesBase+string(filepath.Separator)) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		menuRaw, menuErr := os.ReadFile(patchedTarget)
		if menuErr != nil {
			http.Error(w, "Not Found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(menuRaw)
		return
	}

	base := filepath.Join(s.webDirCanon, "opencode")
	target := filepath.Clean(filepath.Join(base, filepath.FromSlash(rel)))
	if target != base && !strings.HasPrefix(target, base+string(filepath.Separator)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	tok := s.openCodeSessionToken()
	if rel == "index.html" {
		defaultWs := s.defaultOpenCodeWorkspace()
		activeWs := s.activeOpenCodeWorkspace()
		bridgeTok := s.bridgeToken()
		boot := map[string]any{
			"platform":         "windows",
			"activeEngine":     "opencode",
			"useHttpEngineApi": true,
			"bridgeToken":      bridgeTok,
			"ocToken":          tok,
			"theme":            s.resolveOpenCodeTheme(),
			"ambientTheme":     s.resolveOpenCodeAmbientTheme(),
			"workspaceRoot":    activeWs,
			"defaultWorkspace": defaultWs,
			"activeWorkspace":  activeWs,
			"recentWorkspaces": s.recentOpenCodeWorkspaces(),
			"capabilities": map[string]any{
				"mcpSync":      true,
				"handoff":      true,
				"skills":       true,
				"plugins":      true,
				"aiModelsSync": true,
			},
		}
		bootJSON, _ := json.Marshal(boot)
		bridgeTokJSON, _ := json.Marshal(bridgeTok)
		injected := "<script>window.__PARAGRAV_OPENCODE_BOOT__=" + escapeJSONForInlineScript(string(bootJSON)) +
			";window.__AG_NATIVE_BRIDGE_TOKEN__=" + escapeJSONForInlineScript(string(bridgeTokJSON)) + ";" +
			"window.__AG_DESKTOP_PLATFORM__=\"windows\";</script>" +
			"<script src=\"/__paragrav_assets/desktop-bridge.js\"></script>"
		html := strings.Replace(string(raw), "</head>", injected+"</head>", 1)
		raw = []byte(html)
		http.SetCookie(w, &http.Cookie{
			Name:     "paragrav_oc_token",
			Value:    tok,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		s.writeFrameProtection(w)
	} else if strings.HasSuffix(rel, ".js") {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	} else if strings.HasSuffix(rel, ".css") {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	} else if strings.HasSuffix(rel, ".svg") {
		w.Header().Set("Content-Type", "image/svg+xml")
	} else if strings.HasSuffix(rel, ".png") {
		w.Header().Set("Content-Type", "image/png")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(raw)
}

func (s *Server) resolveOpenCodeTheme() string {
	mode := ""
	if s.opts.Prefs != nil {
		p := s.opts.Prefs.Get()
		mode = strings.ToLower(strings.TrimSpace(p.Theme))
	}
	if strings.HasPrefix(mode, config.AmbientThemeDirectivePrefix) {
		mode = strings.TrimPrefix(mode, config.AmbientThemeDirectivePrefix)
		if idx := strings.IndexAny(mode, "|;"); idx >= 0 {
			mode = mode[:idx]
		}
	}
	switch mode {
	case "dark", "light":
		return mode
	case "system":
		return s.systemTheme()
	default:
		return s.resolvedTheme()
	}
}

func (s *Server) resolveOpenCodeAmbientTheme() config.AmbientThemePrefs {
	if s.opts.Prefs == nil {
		return config.DefaultAmbientThemePrefs()
	}
	return s.opts.Prefs.Get().AmbientTheme
}

func (s *Server) workspaceRoot() string {
	if s.opts.Prefs != nil {
		p := s.opts.Prefs.Get()
		if strings.TrimSpace(p.WorkspaceRoot) != "" {
			return p.WorkspaceRoot
		}
	}
	if s.opts.Paths != nil {
		return s.opts.Paths.WorkspaceDir
	}
	return ""
}

func (s *Server) defaultOpenCodeWorkspace() string {
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.WorkspaceDir) != "" {
		return s.opts.Paths.WorkspaceDir
	}
	return s.workspaceRoot()
}

func (s *Server) activeOpenCodeWorkspace() string {
	if ws := s.workspaceRoot(); ws != "" {
		return ws
	}
	return s.defaultOpenCodeWorkspace()
}

func (s *Server) recentOpenCodeWorkspaces() []string {
	out := []string{}
	if s.opts.Prefs == nil {
		return out
	}
	p := s.opts.Prefs.Get()
	seen := map[string]bool{}
	for _, w := range p.OpenCodeRecentWorkspaces {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	if cur := strings.TrimSpace(p.WorkspaceRoot); cur != "" && !seen[cur] {
		out = append([]string{cur}, out...)
	}
	return out
}

func (s *Server) openCodeConfigPath() string {
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.HomeDir) != "" {
		return filepath.Join(s.opts.Paths.HomeDir, ".config", "opencode", "opencode.json")
	}
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.ConfigDir) != "" {
		return filepath.Join(s.opts.Paths.ConfigDir, "opencode.json")
	}
	return ""
}

func (s *Server) mcpConfigPath() string {
	if s.opts.Paths != nil {
		return s.opts.Paths.MCPConfigFile
	}
	return ""
}

func (s *Server) handoffFilePath() string {
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.DataDir) != "" {
		return filepath.Join(s.opts.Paths.DataDir, "handoff", "latest.json")
	}
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.ConfigDir) != "" {
		return filepath.Join(s.opts.Paths.ConfigDir, "handoff", "latest.json")
	}
	return ""
}

func (s *Server) openCodeSkillsRoot() string {
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.HomeDir) != "" {
		return filepath.Join(s.opts.Paths.HomeDir, ".config", "opencode", "skills")
	}
	return ""
}

func (s *Server) validateAndEnsureOpenCodeWorkspace(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "..") || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("Invalid workspace path")
	}
	cleaned := filepath.Clean(raw)
	if !filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("Workspace path must be absolute")
	}
	resolved := cleaned
	if eval, err := filepath.EvalSymlinks(cleaned); err == nil && eval != "" {
		resolved = eval
	}
	allowed := false
	if s.opts.Paths != nil {
		for _, root := range []string{s.opts.Paths.WorkspaceDir, s.opts.Paths.DataDir, s.opts.Paths.HomeDir} {
			if root == "" {
				continue
			}
			rClean := filepath.Clean(root)
			if resolved == rClean || strings.HasPrefix(resolved, rClean+string(filepath.Separator)) {
				allowed = true
				break
			}
			if eval, err := filepath.EvalSymlinks(rClean); err == nil && eval != "" {
				if resolved == eval || strings.HasPrefix(resolved, eval+string(filepath.Separator)) {
					allowed = true
					break
				}
			}
		}
	}
	if !allowed {
		return "", fmt.Errorf("Workspace path is outside allowed roots")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if err := os.MkdirAll(resolved, 0o755); err != nil {
			return "", fmt.Errorf("Failed to create workspace directory")
		}
		return resolved, nil
	}
	if !info.IsDir() {
		return "", fmt.Errorf("Workspace path is not a directory")
	}
	return resolved, nil
}

func (s *Server) recordOpenCodeWorkspace(path string) {
	if s.opts.Prefs == nil {
		return
	}
	_, _ = s.opts.Prefs.Update(func(p *config.DesktopPrefs) {
		p.WorkspaceRoot = path
		recent := []string{path}
		seen := map[string]bool{path: true}
		for _, w := range p.OpenCodeRecentWorkspaces {
			w = strings.TrimSpace(w)
			if w == "" || seen[w] {
				continue
			}
			seen[w] = true
			recent = append(recent, w)
			if len(recent) >= maxRecentWorkspaces {
				break
			}
		}
		p.OpenCodeRecentWorkspaces = recent
	})
}

func (s *Server) isOpenCodeAuthValid(r *http.Request) bool {
	want := s.openCodeSessionToken()
	if want == "" {
		return false
	}
	if hdr := strings.TrimSpace(r.Header.Get("X-Paragrav-OC-Token")); hdr != "" {
		return subtle.ConstantTimeCompare([]byte(hdr), []byte(want)) == 1
	}
	if c, err := r.Cookie("paragrav_oc_token"); err == nil && c != nil && c.Value != "" {
		return subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1
	}
	if qtok := r.URL.Query().Get("oc_token"); qtok != "" {
		if decoded, err := url.QueryUnescape(qtok); err == nil {
			qtok = decoded
		}
		return subtle.ConstantTimeCompare([]byte(qtok), []byte(want)) == 1
	}
	return false
}

func (s *Server) isOpenCodeOriginAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	_, port := s.effectiveBaseAndPort(r)
	return origin == fmt.Sprintf("http://127.0.0.1:%d", port) || origin == fmt.Sprintf("http://localhost:%d", port)
}

func openCodeServiceNil(oc contracts.OpenCodeService) bool {
	if oc == nil {
		return true
	}
	v := reflect.ValueOf(oc)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func:
		return v.IsNil()
	default:
		return false
	}
}

func (s *Server) liveOpenCode() contracts.OpenCodeService {
	if s.opts.OpenCodeSwitcher != nil {
		if oc := s.opts.OpenCodeSwitcher.OpenCode(); !openCodeServiceNil(oc) {
			return oc
		}
	}
	if openCodeServiceNil(s.opts.OpenCode) {
		return nil
	}
	return s.opts.OpenCode
}

func (s *Server) handleOpenCodeAPI(w http.ResponseWriter, r *http.Request) {
	if !s.isOpenCodeAuthValid(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized"})
		return
	}
	if !s.isOpenCodeOriginAllowed(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
		return
	}
	oc := s.liveOpenCode()
	if oc == nil || oc.Port() <= 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode engine not ready"})
		return
	}
	if r.ContentLength > maxOpenCodeProxyBodyBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "Payload too large"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOpenCodeProxyBodyBytes)

	upstreamPath := strings.TrimPrefix(r.URL.Path, "/__oc_api")
	if upstreamPath == "" {
		upstreamPath = "/"
	}
	if r.URL.RawQuery != "" {
		q := r.URL.Query()
		q.Del("oc_token")
		encoded := q.Encode()
		if encoded != "" {
			upstreamPath += "?" + encoded
		}
	}

	if isWebSocketUpgrade(r) {
		s.proxyOpenCodeWebSocket(w, r, upstreamPath)
		return
	}

	targetBase := strings.TrimRight(oc.BaseURL(), "/")
	if targetBase == "" {
		targetBase = fmt.Sprintf("http://127.0.0.1:%d", oc.Port())
	}
	targetURL := targetBase + upstreamPath

	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	req.Header.Set("Authorization", oc.AuthHeader())
	for k, vals := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" || lk == "authorization" || lk == "cookie" || lk == "origin" || lk == "referer" || lk == "x-paragrav-oc-token" {
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	transport := s.ocTransport
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 nil,
			DisableCompression:    true,
			ForceAttemptHTTP2:     false,
			ResponseHeaderTimeout: 0,
		}
	}
	client := &http.Client{Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "OpenCode upstream unreachable"})
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		if lk == "connection" || lk == "transfer-encoding" || lk == "content-length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	buf := make([]byte, 8192)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				return
			}
			return
		}
	}
}

func (s *Server) proxyOpenCodeWebSocket(w http.ResponseWriter, r *http.Request, upstreamPath string) {
	oc := s.liveOpenCode()
	if oc == nil || oc.Port() <= 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode engine not ready"})
		return
	}
	upstreamAddr := fmt.Sprintf("127.0.0.1:%d", oc.Port())
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	upConn, err := dialer.DialContext(r.Context(), "tcp", upstreamAddr)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "OpenCode upstream unreachable"})
		return
	}

	reqURL := *r.URL
	if qIdx := strings.IndexByte(upstreamPath, '?'); qIdx >= 0 {
		reqURL.Path = upstreamPath[:qIdx]
		reqURL.RawQuery = upstreamPath[qIdx+1:]
	} else {
		reqURL.Path = upstreamPath
		reqURL.RawQuery = ""
	}
	reqURL.RawPath = ""

	upReq := &http.Request{
		Method:     http.MethodGet,
		URL:        &reqURL,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Host:       upstreamAddr,
		Header:     make(http.Header),
	}
	upReq.Header.Set("Authorization", oc.AuthHeader())
	for k, vals := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" || lk == "authorization" || lk == "cookie" || lk == "origin" || lk == "referer" || lk == "x-paragrav-oc-token" {
			continue
		}
		for _, v := range vals {
			upReq.Header.Add(k, v)
		}
	}
	if upReq.Header.Get("Upgrade") == "" {
		upReq.Header.Set("Upgrade", "websocket")
	}
	if upReq.Header.Get("Connection") == "" {
		upReq.Header.Set("Connection", "Upgrade")
	}
	upReq.Header.Set("Origin", "http://"+upstreamAddr)

	_ = upConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := upReq.Write(upConn); err != nil {
		_ = upConn.Close()
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "upstream write failed"})
		return
	}

	upstreamBR := bufio.NewReader(upConn)
	upResp, err := http.ReadResponse(upstreamBR, upReq)
	if err != nil {
		_ = upConn.Close()
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "upstream handshake failed"})
		return
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols {
		defer upResp.Body.Close()
		defer upConn.Close()
		copyHeader(w.Header(), upResp.Header)
		w.WriteHeader(upResp.StatusCode)
		_, _ = io.Copy(w, upResp.Body)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upConn.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "hijack unsupported"})
		return
	}
	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		_ = upConn.Close()
		return
	}
	_ = clientConn.SetDeadline(time.Time{})
	_ = upConn.SetDeadline(time.Time{})

	var respBuf bytes.Buffer
	respBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = upResp.Header.Write(&respBuf)
	respBuf.WriteString("\r\n")
	if _, err := clientConn.Write(respBuf.Bytes()); err != nil {
		_ = clientConn.Close()
		_ = upConn.Close()
		return
	}

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = clientConn.Close()
			_ = upConn.Close()
		})
	}
	defer closeBoth()

	if n := upstreamBR.Buffered(); n > 0 {
		if _, err := io.CopyN(clientConn, upstreamBR, int64(n)); err != nil {
			return
		}
	}
	if clientBuf != nil {
		if n := clientBuf.Reader.Buffered(); n > 0 {
			if _, err := io.CopyN(upConn, clientBuf.Reader, int64(n)); err != nil {
				return
			}
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(upConn, clientConn)
		closeWrite(upConn)
	}()
	go func() {
		defer func() {
			_ = recover()
			wg.Done()
		}()
		_, _ = io.Copy(clientConn, upConn)
		closeWrite(clientConn)
	}()

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()

	select {
	case <-doneCh:
	case <-s.shutdownSignal():
		closeBoth()
		<-doneCh
	}
}

func (s *Server) handleOpenCodeEngine(w http.ResponseWriter, r *http.Request) {
	if !s.isOpenCodeOriginAllowed(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
		return
	}
	tok := r.Header.Get("X-Paragrav-Bridge-Token")
	if !config.ConstantTimeEqual(s.bridgeToken(), tok) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized"})
		return
	}
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/__paragrav_engine/"), "/")
	switch action {
	case "switch", "install", "cancel", "setAutoSync", "checkUpdate", "uninstall", "import", "syncConfig", "setWorkspace", "importMcp", "writeRules", "saveSkill", "saveHandoff":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
	}
	switch action {
	case "", "status":
		status := map[string]any{"ok": true}
		if s.opts.OpenCodeSwitcher != nil {
			status["activeEngine"] = s.opts.OpenCodeSwitcher.ActiveEngine()
			if raw := s.opts.OpenCodeSwitcher.EngineStatusJSON(); raw != "" {
				var parsed map[string]any
				if json.Unmarshal([]byte(raw), &parsed) == nil {
					for k, v := range parsed {
						status[k] = v
					}
				}
			}
		}
		if s.opts.OpenCodeDownloader != nil {
			raw := s.opts.OpenCodeDownloader.StatusJSON()
			status["downloader"] = json.RawMessage(raw)
			var dl map[string]any
			if json.Unmarshal([]byte(raw), &dl) == nil {
				if st, ok := dl["state"].(string); ok && st != "" {
					status["installState"] = st
				}
				if pct, ok := dl["percent"].(float64); ok {
					status["percent"] = int(pct)
				}
				if msg, ok := dl["message"].(string); ok {
					status["message"] = msg
				}
				if errMsg, ok := dl["lastError"].(string); ok {
					status["lastError"] = errMsg
				}
				if installed, ok := dl["installed"].(bool); ok {
					status["installed"] = installed
				}
				if v, ok := dl["version"].(string); ok && v != "" {
					status["version"] = v
				}
				if v, ok := dl["latestVersion"].(string); ok && v != "" {
					status["latestVersion"] = v
				}
				if ua, ok := dl["updateAvailable"].(bool); ok {
					status["updateAvailable"] = ua
				}
				if sz, ok := dl["binarySizeBytes"].(float64); ok {
					status["binarySizeBytes"] = int64(sz)
				}
				if ek, ok := dl["elfKind"].(string); ok && ek != "" {
					status["elfKind"] = ek
				}
				if sha, ok := dl["sha256"].(string); ok && sha != "" {
					status["sha256"] = sha
				}
				if bp, ok := dl["binaryPath"].(string); ok && bp != "" {
					status["binaryPath"] = bp
				}
			}
		}
		if s.opts.Prefs != nil {
			p := s.opts.Prefs.Get()
			if _, exists := status["autoSyncByok"]; !exists {
				status["autoSyncByok"] = p.OpenCodeAutoSyncBYOKEnabled()
			}
			if _, exists := status["lastSyncAt"]; !exists {
				status["lastSyncAt"] = p.OpenCodeLastSyncAt
			}
		}
		writeJSON(w, http.StatusOK, status)
	case "switch":
		var req struct {
			Engine string `json:"engine"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		if s.opts.OpenCodeSwitcher == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Engine switcher unavailable"})
			return
		}
		if err := s.opts.OpenCodeSwitcher.SwitchEngine(req.Engine); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "activeEngine": s.opts.OpenCodeSwitcher.ActiveEngine()})
	case "ready":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "theme":
		var req struct {
			Mode   string `json:"mode"`
			Visual string `json:"visual"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		visual := strings.ToLower(strings.TrimSpace(req.Visual))
		if s.opts.Bridge != nil {
			tokArg, _ := json.Marshal(s.bridgeToken())
			if mode == "dark" || mode == "light" || mode == "system" {
				modeArg, _ := json.Marshal(mode)
				_ = s.opts.Bridge.Dispatch(r.Context(), "setTheme", []json.RawMessage{tokArg, modeArg}, s.bridgeToken())
			} else if visual == "dark" || visual == "light" {
				visArg, _ := json.Marshal(visual)
				_ = s.opts.Bridge.Dispatch(r.Context(), "onVisualThemeChanged", []json.RawMessage{tokArg, visArg}, s.bridgeToken())
			}
		} else if s.opts.Prefs != nil && (mode == "dark" || mode == "light" || mode == "system") {
			norm := config.NormalizeThemeMode(mode)
			_, _ = s.opts.Prefs.Update(func(p *config.DesktopPrefs) {
				p.Theme = norm
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "openEngineSheet":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "desktopAction": "openEngineSheet"})
	case "openAiModelsSheet":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "desktopAction": "openAiModelsSheet"})
	case "install":
		var req struct {
			URL    string `json:"url"`
			SHA256 string `json:"sha256"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		if s.opts.OpenCodeDownloader == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode downloader unavailable"})
			return
		}
		ok := s.opts.OpenCodeDownloader.StartAsync(req.URL, req.SHA256)
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
	case "cancel":
		if s.opts.OpenCodeDownloader != nil {
			s.opts.OpenCodeDownloader.Cancel()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "setAutoSync":
		var req struct {
			Enabled bool `json:"enabled"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		if s.opts.Prefs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Preferences store unavailable"})
			return
		}
		enabled := req.Enabled
		if _, err := s.opts.Prefs.Update(func(p *config.DesktopPrefs) {
			p.OpenCodeAutoSyncBYOK = &enabled
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "autoSyncByok": enabled})
	case "checkUpdate":
		if s.opts.OpenCodeDownloader == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode downloader unavailable"})
			return
		}
		ok := s.opts.OpenCodeDownloader.CheckUpdateAsync()
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
	case "uninstall":
		if s.opts.OpenCodeSwitcher != nil && s.opts.OpenCodeSwitcher.ActiveEngine() == "opencode" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Switch to Antigravity before uninstalling OpenCode."})
			return
		}
		if oc := s.liveOpenCode(); !openCodeServiceNil(oc) && oc.Port() > 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Stop OpenCode runtime before uninstalling."})
			return
		}
		if s.opts.OpenCodeDownloader == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode downloader unavailable"})
			return
		}
		if err := s.opts.OpenCodeDownloader.Uninstall(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if s.opts.Prefs != nil {
			_, _ = s.opts.Prefs.Update(func(p *config.DesktopPrefs) {
				p.OpenCodeBinaryPath = ""
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "diagnostics":
		diag := map[string]any{
			"ok":              true,
			"activeEngine":    "antigravity",
			"isRunning":       false,
			"proxyPort":       0,
			"openCodePort":    0,
			"installed":       false,
			"incompatible":    false,
			"version":         "",
			"elfKind":         "",
			"sha256":          "",
			"binarySizeBytes": int64(0),
			"binaryPath":      "",
			"activeWorkspace": "",
			"lastSyncAt":      int64(0),
			"logPath":         "",
			"logTail":         "",
		}
		if s.opts.OpenCodeSwitcher != nil {
			diag["activeEngine"] = s.opts.OpenCodeSwitcher.ActiveEngine()
			if raw := s.opts.OpenCodeSwitcher.EngineStatusJSON(); raw != "" {
				var parsed map[string]any
				if json.Unmarshal([]byte(raw), &parsed) == nil {
					for _, k := range []string{"isRunning", "openCodePort", "lastSyncAt", "activeWorkspace"} {
						if v, ok := parsed[k]; ok {
							diag[k] = v
						}
					}
				}
			}
		}
		if oc := s.liveOpenCode(); !openCodeServiceNil(oc) {
			diag["isRunning"] = oc.Port() > 0
			diag["openCodePort"] = oc.Port()
		}
		if s.opts.OpenCodeDownloader != nil {
			raw := s.opts.OpenCodeDownloader.StatusJSON()
			var dl map[string]any
			if json.Unmarshal([]byte(raw), &dl) == nil {
				for _, k := range []string{"installed", "version", "elfKind", "sha256", "binaryPath", "lastSyncAt"} {
					if v, ok := dl[k]; ok {
						diag[k] = v
					}
				}
				if sz, ok := dl["binarySizeBytes"].(float64); ok {
					diag["binarySizeBytes"] = int64(sz)
				}
			}
		}
		if s.opts.Prefs != nil {
			p := s.opts.Prefs.Get()
			if isZeroNumeric(diag["lastSyncAt"]) && p.OpenCodeLastSyncAt > 0 {
				diag["lastSyncAt"] = p.OpenCodeLastSyncAt
			}
			if ws, _ := diag["activeWorkspace"].(string); ws == "" {
				ws = p.WorkspaceRoot
				if len(p.OpenCodeRecentWorkspaces) > 0 && strings.TrimSpace(p.OpenCodeRecentWorkspaces[0]) != "" {
					ws = p.OpenCodeRecentWorkspaces[0]
				}
				diag["activeWorkspace"] = ws
			}
		}
		if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.DesktopLogFile) != "" {
			diag["logPath"] = s.opts.Paths.DesktopLogFile
			diag["logTail"] = s.redactLogTail(readFileTail(s.opts.Paths.DesktopLogFile, 32768))
		}
		writeJSON(w, http.StatusOK, diag)
	case "import":
		var req struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		if s.opts.OpenCodeDownloader == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode downloader unavailable"})
			return
		}
		dst, err := s.opts.OpenCodeDownloader.ImportLocal(req.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dst})
	case "syncConfig":
		if s.opts.OpenCodeDownloader == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "OpenCode downloader unavailable"})
			return
		}
		raw := s.opts.OpenCodeDownloader.SyncConfigJSON()
		if s.opts.Prefs != nil {
			var parsed map[string]any
			if json.Unmarshal([]byte(raw), &parsed) == nil && parsed["ok"] == true {
				nowMs := time.Now().UnixMilli()
				_, _ = s.opts.Prefs.Update(func(p *config.DesktopPrefs) {
					p.OpenCodeLastSyncAt = nowMs
				})
				parsed["lastSyncAt"] = nowMs
				if updated, err := json.Marshal(parsed); err == nil {
					raw = string(updated)
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(raw))
	case "aiSummary":
		writeJSON(w, http.StatusOK, s.buildDesktopAiSummary())
	case "workspaces":
		defaultDir := s.defaultOpenCodeWorkspace()
		if r.Method == http.MethodPost {
			var req struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
			if strings.TrimSpace(req.Path) != "" {
				validated, err := s.validateAndEnsureOpenCodeWorkspace(req.Path)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
					return
				}
				s.recordOpenCodeWorkspace(validated)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"active":     s.activeOpenCodeWorkspace(),
			"defaultDir": defaultDir,
			"recent":     s.recentOpenCodeWorkspaces(),
		})
	case "setWorkspace":
		var req struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		validated, err := s.validateAndEnsureOpenCodeWorkspace(req.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.recordOpenCodeWorkspace(validated)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"active": validated,
			"recent": s.recentOpenCodeWorkspaces(),
		})
	case "importMcp":
		imported, err := opencode.ImportMCPFromOpenCode(s.openCodeConfigPath(), s.mcpConfigPath())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "imported": imported})
	case "readRules":
		ws := s.activeOpenCodeWorkspace()
		rulesPath := ""
		content := ""
		if ws != "" {
			rulesPath = filepath.Join(ws, "AGENTS.md")
			if info, err := os.Stat(rulesPath); err == nil && !info.IsDir() && info.Size() <= maxOpenCodeRulesBytes {
				if raw, rerr := os.ReadFile(rulesPath); rerr == nil {
					content = string(raw)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": rulesPath, "content": content})
	case "writeRules":
		var req struct {
			Content string `json:"content"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, maxOpenCodeRulesBytes*4)).Decode(&req)
		if len(req.Content) > maxOpenCodeRulesBytes {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "AGENTS.md exceeds 256 KiB limit"})
			return
		}
		ws := s.activeOpenCodeWorkspace()
		if ws == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Workspace directory unavailable"})
			return
		}
		wsClean := filepath.Clean(ws)
		target := filepath.Clean(filepath.Join(wsClean, "AGENTS.md"))
		if filepath.Dir(target) != wsClean {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid rules path"})
			return
		}
		if err := os.MkdirAll(wsClean, 0o755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Refusing to overwrite symlink AGENTS.md"})
			return
		}
		if err := os.WriteFile(target, []byte(req.Content), 0o644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": target})
	case "listSkills":
		ocSkills := []map[string]any{}
		if root := s.openCodeSkillsRoot(); root != "" {
			if entries, err := os.ReadDir(root); err == nil {
				for _, e := range entries {
					if !e.IsDir() || !safeOpenCodeIDRe.MatchString(e.Name()) {
						continue
					}
					md := filepath.Join(root, e.Name(), "SKILL.md")
					_, statErr := os.Stat(md)
					ocSkills = append(ocSkills, map[string]any{
						"name":   e.Name(),
						"source": "opencode",
						"path":   md,
						"exists": statErr == nil,
					})
				}
			}
		}
		pgSkills := []map[string]any{}
		if s.opts.Paths != nil && s.opts.Paths.SkillsDir != "" {
			if entries, err := os.ReadDir(s.opts.Paths.SkillsDir); err == nil {
				for _, e := range entries {
					if !e.IsDir() || !safeOpenCodeIDRe.MatchString(e.Name()) {
						continue
					}
					pgSkills = append(pgSkills, map[string]any{
						"name":   e.Name(),
						"source": "paragrav",
					})
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":             true,
			"openCodeSkills": ocSkills,
			"paragravSkills": pgSkills,
		})
	case "saveSkill":
		var req struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, maxOpenCodeRulesBytes*4)).Decode(&req)
		if !safeOpenCodeIDRe.MatchString(strings.TrimSpace(req.Name)) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid skill name"})
			return
		}
		if len(req.Content) > maxOpenCodeRulesBytes {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Skill exceeds 256 KiB limit"})
			return
		}
		root := s.openCodeSkillsRoot()
		if root == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Skills root unavailable"})
			return
		}
		rootClean := filepath.Clean(root)
		dir := filepath.Clean(filepath.Join(rootClean, strings.TrimSpace(req.Name)))
		if filepath.Dir(dir) != rootClean {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid skill path"})
			return
		}
		if fi, lerr := os.Lstat(dir); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Refusing to write into symlink skill directory"})
			return
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		md := filepath.Join(dir, "SKILL.md")
		if fi, lerr := os.Lstat(md); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Refusing to overwrite symlink SKILL.md"})
			return
		}
		if err := os.WriteFile(md, []byte(req.Content), 0o600); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": strings.TrimSpace(req.Name), "path": md})
	case "saveHandoff":
		var req struct {
			Source    string `json:"source"`
			Title     string `json:"title"`
			Workspace string `json:"workspace"`
			Markdown  string `json:"markdown"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, maxOpenCodeHandoffBytes*4)).Decode(&req)
		if req.Markdown == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Empty handoff payload"})
			return
		}
		if len(req.Markdown) > maxOpenCodeHandoffBytes {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Handoff payload exceeds 128 KiB limit"})
			return
		}
		hf := s.handoffFilePath()
		if hf == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Handoff storage unavailable"})
			return
		}
		if req.Source == "" {
			req.Source = "opencode"
		}
		if req.Title == "" {
			req.Title = "Untitled"
		}
		if req.Workspace == "" {
			req.Workspace = s.activeOpenCodeWorkspace()
		}
		now := time.Now().UTC().Format(time.RFC3339)
		payload := map[string]any{
			"source":    req.Source,
			"title":     req.Title,
			"workspace": req.Workspace,
			"markdown":  req.Markdown,
			"updatedAt": now,
		}
		data, _ := json.MarshalIndent(payload, "", "  ")
		if err := os.MkdirAll(filepath.Dir(hf), 0o700); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := config.WriteSecretFileAtomic(hf, data); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updatedAt": now})
	case "readHandoff":
		hf := s.handoffFilePath()
		if hf == "" {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "No handoff context found"})
			return
		}
		raw, err := os.ReadFile(hf)
		if err != nil || len(raw) > maxOpenCodeHandoffBytes*2 {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "No handoff context found"})
			return
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Malformed handoff payload"})
			return
		}
		parsed["ok"] = true
		writeJSON(w, http.StatusOK, parsed)
	case "listPlugins":
		ocPlugins := []string{}
		if cfgPath := s.openCodeConfigPath(); cfgPath != "" {
			if raw, err := os.ReadFile(cfgPath); err == nil && len(raw) <= maxOpenCodeRulesBytes {
				var cfg map[string]any
				if json.Unmarshal(raw, &cfg) == nil {
					if arr, ok := cfg["plugin"].([]any); ok {
						for _, item := range arr {
							if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
								ocPlugins = append(ocPlugins, strings.TrimSpace(s))
							}
						}
					}
				}
			}
		}
		pgPlugins := []string{}
		if s.opts.Paths != nil && s.opts.Paths.PluginsDir != "" {
			if entries, err := os.ReadDir(s.opts.Paths.PluginsDir); err == nil {
				for _, e := range entries {
					if e.IsDir() && strings.TrimSpace(e.Name()) != "" {
						pgPlugins = append(pgPlugins, e.Name())
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"openCodePlugins": ocPlugins,
			"paragravPlugins": pgPlugins,
		})
	case "shellExec":
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Shell exec fallback unavailable"})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Unknown engine action"})
	}
}

// silence unused warnings on platforms if needed
var _ = bufio.NewReader

func (s *Server) buildDesktopAiSummary() map[string]any {
	hybrid := false
	if s.opts.Paths != nil {
		for _, f := range []string{s.opts.Paths.OAuthUnifiedTokenFile, s.opts.Paths.GoogleAccountsFile} {
			if strings.TrimSpace(f) == "" {
				continue
			}
			if info, err := os.Stat(f); err == nil && !info.IsDir() && info.Size() > 0 {
				hybrid = true
				break
			}
		}
	}
	var cfg map[string]any
	if s.opts.Paths != nil && strings.TrimSpace(s.opts.Paths.BYOKConfigFile) != "" {
		if raw, err := os.ReadFile(s.opts.Paths.BYOKConfigFile); err == nil && len(raw) > 0 {
			_ = json.Unmarshal(raw, &cfg)
			if state, ok := cfg["state"].(map[string]any); ok && state != nil {
				cfg = state
			}
		}
	}
	enabled, _ := cfg["enabled"].(bool)
	activeID, _ := cfg["activeProfileId"].(string)
	activeID = strings.TrimSpace(activeID)
	autoFailover := true
	if v, ok := cfg["autoFailover"].(bool); ok {
		autoFailover = v
	}
	cooldown := 300
	if v, ok := cfg["failoverCooldownSeconds"].(float64); ok && v > 0 {
		cooldown = int(v)
	}
	activeProvider, _ := cfg["activeProvider"].(string)
	multiMode, _ := cfg["multiProviderMode"].(bool)
	if strings.EqualFold(strings.TrimSpace(activeProvider), "multi") {
		multiMode = true
	}

	profiles, _ := cfg["profiles"].([]any)
	enabledCount := 0
	totalCount := 0
	activeName := ""
	activeProvID := ""
	firstName := ""
	firstProvID := ""
	for _, rawP := range profiles {
		p, ok := rawP.(map[string]any)
		if !ok {
			continue
		}
		totalCount++
		id, _ := p["id"].(string)
		name, _ := p["name"].(string)
		provID, _ := p["providerId"].(string)
		isEnabled := true
		if en, has := p["enabled"].(bool); has {
			isEnabled = en
		}
		if isEnabled {
			enabledCount++
		}
		if firstName == "" {
			firstName = strings.TrimSpace(name)
			firstProvID = strings.TrimSpace(provID)
		}
		if activeID != "" && strings.TrimSpace(id) == activeID {
			activeName = strings.TrimSpace(name)
			activeProvID = strings.TrimSpace(provID)
		}
	}
	if activeName == "" {
		activeName = firstName
		activeProvID = firstProvID
	}
	if activeName == "" {
		activeName = strings.TrimSpace(activeProvider)
		if activeName == "" {
			activeName = "BYOK"
		}
	}

	var summary string
	switch {
	case !enabled && hybrid:
		summary = "Google Account active — Enable Custom API Key models to use both side-by-side"
	case !enabled && !hybrid:
		summary = "No-Login BYOK Mode — Tap Manage Keys to add your API key (no Google login required)"
	default:
		prefix := "Active: "
		if hybrid {
			prefix = "Hybrid (Google + API Key): "
		}
		summary = fmt.Sprintf("%s%s (%d profile(s))", prefix, activeName, enabledCount)
	}

	return map[string]any{
		"ok":                true,
		"enabled":           enabled,
		"hybridMode":        hybrid,
		"activeProfileId":   activeID,
		"activeProfileName": activeName,
		"activeProviderId":  activeProvID,
		"enabledCount":      enabledCount,
		"totalCount":        totalCount,
		"autoFailover":      autoFailover,
		"cooldownSeconds":   cooldown,
		"multiProviderMode": multiMode,
		"summaryText":       summary,
	}
}

var logSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?i)(remote_token|boot|token|csrf_token|ag_wb|api[_-]?key|password|secret)=([^\s&"';]+)`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}\b`),
}

func isZeroNumeric(v any) bool {
	switch n := v.(type) {
	case nil:
		return true
	case int:
		return n == 0
	case int64:
		return n == 0
	case float64:
		return n == 0
	default:
		return false
	}
}

func (s *Server) redactLogTail(text string) string {
	if text == "" {
		return ""
	}
	out := text
	for _, secret := range []string{s.bridgeToken(), s.gatewayToken(), s.csrfToken(), s.uiSecret, s.ocTokenVal} {
		if len(secret) >= 8 {
			out = strings.ReplaceAll(out, secret, "[REDACTED]")
		}
	}
	out = logSecretPatterns[0].ReplaceAllString(out, "${1}[REDACTED]")
	out = logSecretPatterns[1].ReplaceAllString(out, "${1}=[REDACTED]")
	out = logSecretPatterns[2].ReplaceAllString(out, "[REDACTED]")
	return out
}

func readFileTail(path string, maxBytes int64) string {
	if strings.TrimSpace(path) == "" || maxBytes <= 0 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return ""
	}
	size := info.Size()
	if size <= 0 {
		return ""
	}
	start := int64(0)
	if size > maxBytes {
		start = size - maxBytes
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return ""
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return ""
	}
	return string(buf)
}

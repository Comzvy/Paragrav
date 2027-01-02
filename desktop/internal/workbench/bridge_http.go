package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

const (
	maxBridgeBodyBytes = 16 << 20 // 16 MiB (accommodates saveBlob base64 payloads)

	unauthorizedJSON       = `{"ok":false,"error":"Unauthorized bridge call"}`
	unauthorizedSwitchJSON = `{"ok":false,"switched":false,"error":"Unauthorized bridge call"}`
)

// noTokenBridgeMethods lists the 5 AndroidBridge.kt no-token getters/helpers.
var noTokenBridgeMethods = map[string]bool{
	"getTheme":                    true,
	"getSystemTheme":              true,
	"isDesktopMode":               true,
	"isVoiceRecognitionAvailable": true,
	"performTouchHaptic":          true,
}

type bridgeMethodMeta struct {
	returnKind   string
	unauthResult any
}

var tokenGatedMethodMeta = map[string]bridgeMethodMeta{
	// Void (28)
	"onUiReady":                             {returnKind: "void"},
	"onUiError":                             {returnKind: "void"},
	"openDirectoryPicker":                   {returnKind: "void"},
	"onVisualThemeChanged":                  {returnKind: "void"},
	"setDesktopMode":                        {returnKind: "void"},
	"testAiProfileAsync":                    {returnKind: "void"},
	"fetchAiProfileUsageAsync":              {returnKind: "void"},
	"installLocalLlmRuntime":                {returnKind: "void"},
	"installLiteRtRuntime":                  {returnKind: "void"},
	"searchHuggingFaceModels":               {returnKind: "void"},
	"searchHuggingFaceModelsWithFormat":     {returnKind: "void"},
	"scanExternalLocalModels":               {returnKind: "void"},
	"listHuggingFaceRepoFiles":              {returnKind: "void"},
	"downloadLocalLlmModel":                 {returnKind: "void"},
	"syncGoogleAccountMetadata":             {returnKind: "void"},
	"syncGoogleAccountQuotaDetails":         {returnKind: "void"},
	"stopVoiceRecognition":                  {returnKind: "void"},
	"cancelVoiceRecognition":                {returnKind: "void"},
	"speakText":                             {returnKind: "void"},
	"stopSpeaking":                          {returnKind: "void"},
	"fetchRemoteInstancesAsync":             {returnKind: "void"},
	"switchToLocalWorkspace":                {returnKind: "void"},
	"disconnectRemoteDesktop":               {returnKind: "void"},
	"performHapticFeedback":                 {returnKind: "void"},
	"showToast":                             {returnKind: "void"},
	"setTerminalContextActive":              {returnKind: "void"},
	"cancelAgentNotification":               {returnKind: "void"},
	"cancelAgentNotificationsForConversation": {returnKind: "void"},
	"saveBlob":                              {returnKind: "void"},
	"desktopStartDrag":                      {returnKind: "void"},
	"desktopMinimize":                       {returnKind: "void"},
	"desktopClose":                          {returnKind: "void"},

	// Bool
	"openAgentBrowser":            {returnKind: "bool", unauthResult: false},
	"openLocalFile":               {returnKind: "bool", unauthResult: false},
	"setTheme":                    {returnKind: "bool", unauthResult: false},
	"setThemeByUser":              {returnKind: "bool", unauthResult: false},
	"isHybridAiMode":              {returnKind: "bool", unauthResult: false},
	"enterLocalByokMode":          {returnKind: "bool", unauthResult: false},
	"saveAiConfig":                {returnKind: "bool", unauthResult: false},
	"saveAiSlotMap":               {returnKind: "bool", unauthResult: false},
	"resetAiProfileHealth":        {returnKind: "bool", unauthResult: false},
	"openLocalModelFilePicker":    {returnKind: "bool", unauthResult: false},
	"cancelLocalLlmDownload":      {returnKind: "bool", unauthResult: false},
	"openFullScreenAccount":       {returnKind: "bool", unauthResult: false},
	"beginCommandCodeLogin":       {returnKind: "bool", unauthResult: false},
	"switchCommandCodeAccount":    {returnKind: "bool", unauthResult: false},
	"removeCommandCodeAccount":    {returnKind: "bool", unauthResult: false},
	"syncCommandCodeQuota":        {returnKind: "bool", unauthResult: false},
	"beginOpenCodeLogin":          {returnKind: "bool", unauthResult: false},
	"addOpenCodeApiKey":           {returnKind: "bool", unauthResult: false},
	"importOpenCodeAuthFile":      {returnKind: "bool", unauthResult: false},
	"switchOpenCodeAccount":       {returnKind: "bool", unauthResult: false},
	"removeOpenCodeAccount":       {returnKind: "bool", unauthResult: false},
	"beginXaiOAuthLogin":          {returnKind: "bool", unauthResult: false},
	"openXaiConsole":              {returnKind: "bool", unauthResult: false},
	"addXaiApiKey":                {returnKind: "bool", unauthResult: false},
	"switchXaiAccount":            {returnKind: "bool", unauthResult: false},
	"removeXaiAccount":            {returnKind: "bool", unauthResult: false},
	"saveXaiBillingConfig":        {returnKind: "bool", unauthResult: false},
	"syncXaiQuota":                {returnKind: "bool", unauthResult: false},
	"beginChatGptOAuthLogin":      {returnKind: "bool", unauthResult: false},
	"addChatGptApiKey":            {returnKind: "bool", unauthResult: false},
	"openChatGptConsole":          {returnKind: "bool", unauthResult: false},
	"switchChatGptAccount":        {returnKind: "bool", unauthResult: false},
	"removeChatGptAccount":        {returnKind: "bool", unauthResult: false},
	"addClaudeApiKey":             {returnKind: "bool", unauthResult: false},
	"openClaudeConsole":           {returnKind: "bool", unauthResult: false},
	"switchClaudeAccount":         {returnKind: "bool", unauthResult: false},
	"removeClaudeAccount":         {returnKind: "bool", unauthResult: false},
	"checkEngineReady":            {returnKind: "bool", unauthResult: false},
	"startVoiceRecognition":       {returnKind: "bool", unauthResult: false},
	"restartCoreForCatalogue":     {returnKind: "bool", unauthResult: false},
	"connectRemoteDesktop":        {returnKind: "bool", unauthResult: false},
	"copyToClipboard":             {returnKind: "bool", unauthResult: false},
	"hasNotificationPermission":   {returnKind: "bool", unauthResult: false},
	"requestNotificationPermission": {returnKind: "bool", unauthResult: false},
	"showAgentNotification":       {returnKind: "bool", unauthResult: false},
	"isAppInForeground":           {returnKind: "bool", unauthResult: false},
	"updateClientStorageItems":    {returnKind: "bool", unauthResult: false},
	"desktopToggleMaximize":       {returnKind: "bool", unauthResult: false},
	"desktopToggleFullscreen":     {returnKind: "bool", unauthResult: false},
	"desktopOpenDevTools":         {returnKind: "bool", unauthResult: false},
	"desktopRestartCore":          {returnKind: "bool", unauthResult: false},
	"desktopSetPref":              {returnKind: "bool", unauthResult: false},
	"desktopShowNotification":     {returnKind: "bool", unauthResult: false},
	"switchEngine":                {returnKind: "bool", unauthResult: false},
	"installOpenCodeBinary":       {returnKind: "bool", unauthResult: false},
	"cancelOpenCodeInstall":       {returnKind: "bool", unauthResult: false},
	"importOpenCodeBinary":        {returnKind: "bool", unauthResult: false},
	"syncOpenCodeConfig":          {returnKind: "bool", unauthResult: false},
	"resetAiTelemetry":            {returnKind: "bool", unauthResult: false},

	// Plain string (1)
	"readClipboard": {returnKind: "string", unauthResult: ""},

	// JSON string
	"getAiConfig":                    {returnKind: "json", unauthResult: "{}"},
	"getAiSlotMap":                   {returnKind: "json", unauthResult: "{}"},
	"fetchAiModels":                  {returnKind: "json", unauthResult: unauthorizedJSON},
	"testAiProfile":                  {returnKind: "json", unauthResult: unauthorizedJSON},
	"getAiProfileHealth":             {returnKind: "json", unauthResult: unauthorizedJSON},
	"getAiTelemetry":                 {returnKind: "json", unauthResult: unauthorizedJSON},
	"getLocalLlmState":               {returnKind: "json", unauthResult: unauthorizedJSON},
	"importLocalModelPath":           {returnKind: "json", unauthResult: unauthorizedJSON},
	"deleteLocalLlmModel":            {returnKind: "json", unauthResult: unauthorizedJSON},
	"startLocalLlmServer":            {returnKind: "json", unauthResult: unauthorizedJSON},
	"startLocalLlmServerWithOptions": {returnKind: "json", unauthResult: unauthorizedJSON},
	"stopLocalLlmServer":             {returnKind: "json", unauthResult: unauthorizedJSON},
	"saveLocalLlmSettings":           {returnKind: "json", unauthResult: unauthorizedJSON},
	"getGoogleAccounts":              {returnKind: "json", unauthResult: unauthorizedJSON},
	"beginAddGoogleAccount":          {returnKind: "json", unauthResult: unauthorizedJSON},
	"resumeOrAddGoogleAccount":       {returnKind: "json", unauthResult: unauthorizedSwitchJSON},
	"cancelAddGoogleAccount":         {returnKind: "json", unauthResult: unauthorizedJSON},
	"switchGoogleAccount":            {returnKind: "json", unauthResult: unauthorizedSwitchJSON},
	"removeGoogleAccount":            {returnKind: "json", unauthResult: unauthorizedJSON},
	"setGoogleAccountEnabled":        {returnKind: "json", unauthResult: unauthorizedJSON},
	"moveGoogleAccountPriority":      {returnKind: "json", unauthResult: unauthorizedJSON},
	"resetGoogleAccountCooldown":     {returnKind: "json", unauthResult: unauthorizedJSON},
	"saveGoogleAccountSettings":      {returnKind: "json", unauthResult: unauthorizedJSON},
	"reportGoogleQuotaExhausted":     {returnKind: "json", unauthResult: unauthorizedSwitchJSON},
	"getCommandCodeAccounts":         {returnKind: "json", unauthResult: unauthorizedJSON},
	"getOpenCodeAccounts":            {returnKind: "json", unauthResult: unauthorizedJSON},
	"getXaiAccounts":                 {returnKind: "json", unauthResult: unauthorizedJSON},
	"getChatGptAccounts":             {returnKind: "json", unauthResult: unauthorizedJSON},
	"getClaudeAccounts":              {returnKind: "json", unauthResult: unauthorizedJSON},
	"transcribeAudio":                {returnKind: "json", unauthResult: unauthorizedJSON},
	"listInstalledCatalogue":         {returnKind: "json", unauthResult: unauthorizedJSON},
	"installCatalogueItem":           {returnKind: "json", unauthResult: unauthorizedJSON},
	"uninstallCatalogueItem":         {returnKind: "json", unauthResult: unauthorizedJSON},
	"installLocalPlugin":             {returnKind: "json", unauthResult: unauthorizedJSON},
	"removeLocalPlugin":              {returnKind: "json", unauthResult: unauthorizedJSON},
	"getRemoteConfig":                {returnKind: "json", unauthResult: unauthorizedJSON},
	"saveRemoteDesktop":              {returnKind: "json", unauthResult: unauthorizedJSON},
	"deleteRemoteDesktop":            {returnKind: "json", unauthResult: unauthorizedJSON},
	"setRemotePreferences":           {returnKind: "json", unauthResult: unauthorizedJSON},
	"getRemoteWorkspaceState":        {returnKind: "json", unauthResult: unauthorizedJSON},
	"getClientStorageItems":          {returnKind: "json", unauthResult: "{}"},
	"desktopSetZoom":                 {returnKind: "json", unauthResult: unauthorizedJSON},
	"desktopGetWindowState":          {returnKind: "json", unauthResult: unauthorizedJSON},
	"desktopGetPrefs":                {returnKind: "json", unauthResult: unauthorizedJSON},
	"desktopGetRemoteHostState":      {returnKind: "json", unauthResult: unauthorizedJSON},
	"desktopSetRemoteHostEnabled":    {returnKind: "json", unauthResult: unauthorizedJSON},
	"desktopRotateRemoteHostToken":   {returnKind: "json", unauthResult: unauthorizedJSON},
	"getEngineStatus":                {returnKind: "json", unauthResult: unauthorizedJSON},
}

type bridgeCallPayload struct {
	Args []json.RawMessage `json:"args"`
}

func (s *Server) handleBridge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, contracts.BridgeResult{
			OK:    false,
			Error: "Method not allowed",
		})
		return
	}
	if !s.isAllowedOrigin(r) {
		writeJSON(w, http.StatusForbidden, contracts.BridgeResult{
			OK:    false,
			Error: "Forbidden origin",
		})
		return
	}

	method := strings.TrimPrefix(r.URL.Path, "/__paragrav_bridge/")
	if method == "" || strings.Contains(method, "/") {
		writeJSON(w, http.StatusNotFound, contracts.BridgeResult{
			OK:    false,
			Error: "Unknown bridge method",
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBridgeBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, contracts.BridgeResult{
				OK:    false,
				Error: "Request body too large",
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, contracts.BridgeResult{
			OK:    false,
			Error: "Invalid request body",
		})
		return
	}

	var payload bridgeCallPayload
	if len(strings.TrimSpace(string(rawBody))) > 0 {
		if err := json.Unmarshal(rawBody, &payload); err != nil {
			writeJSON(w, http.StatusBadRequest, contracts.BridgeResult{
				OK:    false,
				Error: "Malformed bridge JSON payload",
			})
			return
		}
	}

	headerToken := r.Header.Get("X-Paragrav-Bridge-Token")
	if !noTokenBridgeMethods[method] {
		if !config.ConstantTimeEqual(s.bridgeToken(), headerToken) {
			meta, known := tokenGatedMethodMeta[method]
			if !known {
				writeJSON(w, http.StatusUnauthorized, contracts.BridgeResult{
					OK:         false,
					ReturnKind: "json",
					Value:      unauthorizedJSON,
					Error:      "Unauthorized bridge call",
				})
				return
			}
			writeJSON(w, http.StatusUnauthorized, contracts.BridgeResult{
				OK:         false,
				ReturnKind: meta.returnKind,
				Value:      meta.unauthResult,
				Error:      "Unauthorized bridge call",
			})
			return
		}
	}

	if s.opts.Bridge == nil {
		writeJSON(w, http.StatusServiceUnavailable, contracts.BridgeResult{
			OK:    false,
			Error: "Bridge dispatcher unavailable",
		})
		return
	}

	res := s.opts.Bridge.Dispatch(r.Context(), method, payload.Args, headerToken)
	if res.OK {
		if okVal, isBool := res.Value.(bool); isBool && okVal &&
			(method == "showAgentNotification" || method == "desktopShowNotification") {
			s.recordBridgeNotification(method, payload.Args)
		}
	}
	status := res.StatusCode
	if status <= 0 {
		status = http.StatusOK
	}
	writeJSON(w, status, res)
}

func (s *Server) recordBridgeNotification(method string, args []json.RawMessage) {
	rec := contracts.NotificationRecord{
		Title:       "Paragrav",
		TimestampMs: time.Now().UnixMilli(),
	}
	switch method {
	case "showAgentNotification":
		if len(args) > 1 {
			_ = json.Unmarshal(args[1], &rec.Tag)
		}
		if len(args) > 2 {
			_ = json.Unmarshal(args[2], &rec.Title)
		}
		if len(args) > 3 {
			_ = json.Unmarshal(args[3], &rec.Body)
		}
		if len(args) > 4 {
			_ = json.Unmarshal(args[4], &rec.Silent)
		}
	case "desktopShowNotification":
		if len(args) > 1 {
			var rawStr string
			var obj struct {
				Tag    string `json:"tag"`
				Title  string `json:"title"`
				Body   string `json:"body"`
				Silent bool   `json:"silent"`
			}
			if err := json.Unmarshal(args[1], &rawStr); err == nil && strings.TrimSpace(rawStr) != "" {
				_ = json.Unmarshal([]byte(rawStr), &obj)
			} else {
				_ = json.Unmarshal(args[1], &obj)
			}
			if obj.Tag != "" {
				rec.Tag = obj.Tag
			}
			if obj.Title != "" {
				rec.Title = obj.Title
			}
			if obj.Body != "" {
				rec.Body = obj.Body
			}
			rec.Silent = obj.Silent
		}
	}
	if strings.TrimSpace(rec.Title) == "" {
		rec.Title = "Paragrav"
	}
	s.notifMu.Lock()
	s.notifCount++
	cp := rec
	s.lastNotif = &cp
	s.notifMu.Unlock()
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
		return
	}
	if !s.isAllowedOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden origin"})
		return
	}

	token := r.Header.Get("X-Paragrav-Bridge-Token")
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	if !config.ConstantTimeEqual(s.bridgeToken(), token) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized events stream"})
		return
	}
	if s.opts.Events == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Event publisher unavailable"})
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "Streaming unsupported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, unsubscribe := s.opts.Events.Subscribe()
	defer unsubscribe()

	// Emit initial SSE comment so EventSource transitions to OPEN immediately.
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	shutdownCh := s.shutdownSignal()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-shutdownCh:
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			encoded, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", encoded); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// HealthResponse is the JSON payload returned by GET /__paragrav_health.
type HealthResponse struct {
	Ready             bool                          `json:"ready"`
	Mode              contracts.CoreMode            `json:"mode"`
	WorkbenchURL      string                        `json:"workbenchUrl"`
	CoreStatus        contracts.CoreStatus          `json:"coreStatus"`
	GatewayPort       int                           `json:"gatewayPort"`
	GatewayReady      bool                          `json:"gatewayReady"`
	LocalAIPort       int                           `json:"localAiPort"`
	LocalAIRunning    bool                          `json:"localAiRunning"`
	Theme             string                        `json:"theme"`
	ThemeMode         string                        `json:"themeMode"`
	SystemTheme       string                        `json:"systemTheme"`
	WebDir            string                        `json:"webDir"`
	NativeTitlebar    bool                          `json:"nativeTitlebar"`
	NotificationCount int                           `json:"notificationCount"`
	LastNotification  *contracts.NotificationRecord `json:"lastNotification,omitempty"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
		return
	}
	baseURL, _ := s.effectiveBaseAndPort(r)

	coreStatus := contracts.CoreStatus{
		Mode:      contracts.CoreModeStandalone,
		HTTPSPort: s.opts.Ports.CorePort,
		HTTPPort:  s.opts.Ports.CoreHTTPPort,
	}
	if s.opts.Core != nil {
		coreStatus = s.opts.Core.Status()
	}

	gwReady := false
	if s.opts.Gateway != nil {
		gwReady = s.opts.Gateway.IsReady()
	}

	localRunning := false
	if s.opts.LocalAI != nil {
		localRunning = s.opts.LocalAI.IsServerRunning()
	}

	s.notifMu.RLock()
	notifCount := s.notifCount
	var lastNotif *contracts.NotificationRecord
	if s.lastNotif != nil {
		cp := *s.lastNotif
		lastNotif = &cp
	}
	s.notifMu.RUnlock()
	if s.opts.Notifications != nil {
		if hostLast := s.opts.Notifications.LastNotification(); hostLast != nil {
			if lastNotif == nil || hostLast.TimestampMs >= lastNotif.TimestampMs {
				cp := *hostLast
				lastNotif = &cp
			}
			if recent := s.opts.Notifications.RecentNotifications(64); len(recent) > notifCount {
				notifCount = len(recent)
			}
		}
	}

	authed := s.hasUISession(r) || config.ConstantTimeEqual(s.bridgeToken(), r.Header.Get("X-Paragrav-Bridge-Token"))
	webDir := s.opts.WebDir
	if !authed {
		webDir = ""
		lastNotif = nil
	}
	resp := HealthResponse{
		Ready:             true,
		Mode:              s.effectiveMode(),
		WorkbenchURL:      baseURL,
		CoreStatus:        coreStatus,
		GatewayPort:       s.gatewayPort(),
		GatewayReady:      gwReady,
		LocalAIPort:       s.localAIPort(),
		LocalAIRunning:    localRunning,
		Theme:             s.resolvedTheme(),
		ThemeMode:         s.hostThemeMode(),
		SystemTheme:       s.systemTheme(),
		WebDir:            webDir,
		NativeTitlebar:    s.opts.NativeTitlebar,
		NotificationCount: notifCount,
		LastNotification:  lastNotif,
	}
	writeJSON(w, http.StatusOK, resp)
}

// isAllowedOrigin enforces same-origin loopback access when an Origin header is
// present. Empty Origin is allowed (non-CORS GETs and local clients).
func (s *Server) isAllowedOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return false
	}
	host := u.Hostname()
	if !isLoopbackHost(host) {
		return false
	}

	// Match exact workbench port when known.
	expectedPort := s.Port()
	if expectedPort == 0 && r.Host != "" {
		if _, pStr, splitErr := net.SplitHostPort(r.Host); splitErr == nil {
			_, _ = fmt.Sscanf(pStr, "%d", &expectedPort)
		}
	}
	if expectedPort > 0 {
		originPort := u.Port()
		if originPort == "" {
			originPort = "80"
		}
		if originPort != fmt.Sprintf("%d", expectedPort) {
			return false
		}
	}
	return true
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte(`{"ok":false,"error":"internal marshal error"}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControlNoStore)
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}

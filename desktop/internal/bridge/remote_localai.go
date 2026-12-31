package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/localai"
)

const (
	RemoteLocalAIStateFormat = "paragrav-desktop-localai-state-v1"
	RemoteLocalAICmdFormat   = "paragrav-desktop-localai-cmd-v1"
	RemoteLocalAIResFormat   = "paragrav-desktop-localai-res-v1"

	maxRemoteLocalAICmdBytes = 64 * 1024 // 64 KiB strict upper bound
	maxRemoteReqIDRing       = 256
	maxRemoteCmdAgeMs        = 10 * 60 * 1000 // 10 minutes skew/staleness guard
	defaultRemotePollGap     = 250 * time.Millisecond
	progressPublishMinGap    = 400 * time.Millisecond
)

var validRemoteRequestIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// remoteLocalAIAllowlist enumerates the exact set of actions accepted by
// RemoteLocalAIBridge over <AppDataDir>/scratch/paragrav-desktop-localai-cmd.json.
var remoteLocalAIAllowlist = map[string]bool{
	"status":             true,
	"refresh":            true,
	"toggleModel":        true,
	"startModel":         true,
	"startRuntime":       true,
	"stopModel":          true,
	"unloadModel":        true,
	"stopRuntime":        true,
	"installRuntime":     true,
	"updateSettings":     true,
	"searchHuggingFace":  true,
	"listRepoFiles":      true,
	"downloadModel":      true,
	"cancelDownload":     true,
	"scanModels":            true,
	"discoverOllama":        true,
	"discoverStrata":        true,
	"installStrataRuntime":  true,
	"startStrataRuntime":    true,
	"stopStrataRuntime":     true,
	"checkStrataConnection": true,
	"importScannedModel":    true,
	"deleteModel":        true,
	"getAmbientTheme":    true,
	"setAmbientTheme":    true,
}

// remoteLocalAIServiceExt represents extended capabilities provided by
// *localai.Service beyond the baseline contracts.LocalAIService interface.
type remoteLocalAIServiceExt interface {
	SetModelEnabledJSON(modelID string, enabled bool) string
	DeleteModelSync(modelID string) string
	IsPathInAllowedScanDirs(filePath string) bool
}

// remoteLocalAIStrataExt represents optional headless Strata engine methods
// implemented by *localai.Service.
type remoteLocalAIStrataExt interface {
	InstallStrataAsync(ctx context.Context, shape, backend string)
	StartStrataServerAsync(ctx context.Context, modelPath, shape string, port int) string
	StopStrataServer()
	CheckStrataConnection(ctx context.Context, baseURL, apiKey string) string
}

// RemoteLocalAIOptions configures a RemoteLocalAIBridge instance.
type RemoteLocalAIOptions struct {
	Paths             *config.Paths
	LocalAI           contracts.LocalAIService
	Dispatcher        *Dispatcher
	Events            *EventHub
	DesktopVersion    string
	PollInterval      time.Duration
	OnMetadataRefresh func()
	Logger            func(format string, args ...any)
}

// RemoteLocalAICommand is the validated wire schema for paragrav-desktop-localai-cmd.json.
type RemoteLocalAICommand struct {
	Format      string         `json:"format,omitempty"`
	RequestID   string         `json:"requestId"`
	Action      string         `json:"action"`
	Params      map[string]any `json:"params,omitempty"`
	TimestampMs int64          `json:"timestampMs,omitempty"`
}

// RemoteLocalAIResponse is the wire schema written atomically to
// paragrav-desktop-localai-res.json.
type RemoteLocalAIResponse struct {
	Format        string                   `json:"format"`
	RequestID     string                   `json:"requestId"`
	Action        string                   `json:"action"`
	OK            bool                     `json:"ok"`
	Error         string                   `json:"error,omitempty"`
	ByokSynced    bool                     `json:"byokSynced,omitempty"`
	Data          map[string]any           `json:"data,omitempty"`
	State         map[string]any           `json:"state,omitempty"`
	AmbientTheme  config.AmbientThemePrefs `json:"ambientTheme"`
	RespondedAtMs int64                    `json:"respondedAtMs"`
}

// RemoteLocalAIBridge provides a zero-new-port, strictly allowlisted,
// secret-free file-backed RPC channel in <AppDataDir>/scratch/ so authenticated
// Paragrav Android Remote clients can control Desktop's Local AI subsystem and
// Desktop's Ambient Theme over both Google Remote Relay and LAN.
type RemoteLocalAIBridge struct {
	opts RemoteLocalAIOptions

	stopOnce   sync.Once
	stopCh     chan struct{}
	stopCtx    context.Context
	stopCancel context.CancelFunc
	wg         sync.WaitGroup

	cmdMu     sync.Mutex
	seenSet   map[string]struct{}
	seenRing  []string
	lastMtime int64
	lastSize  int64

	pubMu         sync.Mutex
	lastPublishAt time.Time
}

// NewRemoteLocalAIBridge constructs a RemoteLocalAIBridge.
func NewRemoteLocalAIBridge(opts RemoteLocalAIOptions) *RemoteLocalAIBridge {
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultRemotePollGap
	}
	if strings.TrimSpace(opts.DesktopVersion) == "" {
		opts.DesktopVersion = config.AppVersionName
	}
	stopCtx, stopCancel := context.WithCancel(context.Background())
	return &RemoteLocalAIBridge{
		opts:       opts,
		stopCh:     make(chan struct{}),
		stopCtx:    stopCtx,
		stopCancel: stopCancel,
		seenSet:    make(map[string]struct{}, maxRemoteReqIDRing),
		seenRing:   make([]string, 0, maxRemoteReqIDRing),
	}
}

func (b *RemoteLocalAIBridge) logf(format string, args ...any) {
	if b.opts.Logger != nil {
		b.opts.Logger(format, args...)
	}
}

// Start publishes the initial state snapshot and launches the command watcher
// and EventHub state publisher goroutines.
func (b *RemoteLocalAIBridge) Start() {
	if b == nil || b.opts.Paths == nil {
		return
	}
	if err := b.PublishState(context.Background()); err != nil {
		b.logf("[remote-localai] initial state publish warning: %v", err)
	}

	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		b.watchCommandsLoop()
	}()

	if b.opts.Events != nil {
		evCh, unsub := b.opts.Events.Subscribe()
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			defer unsub()
			b.watchEventsLoop(evCh)
		}()
	}
}

// Stop cleanly shuts down background watchers and waits for them to exit.
func (b *RemoteLocalAIBridge) Stop() {
	if b == nil {
		return
	}
	b.stopOnce.Do(func() {
		if b.stopCancel != nil {
			b.stopCancel()
		}
		close(b.stopCh)
	})
	b.wg.Wait()
}

func (b *RemoteLocalAIBridge) watchCommandsLoop() {
	base := b.opts.PollInterval
	if base <= 0 {
		base = defaultRemotePollGap
	}
	maxGap := base * 8
	if maxGap < 2*time.Second {
		maxGap = 2 * time.Second
	}
	delay := base
	idleCount := 0
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-b.stopCh:
			return
		case <-timer.C:
			if b.PollCommandOnce(b.stopCtx) {
				idleCount = 0
				delay = base
			} else {
				idleCount++
				if idleCount >= 8 {
					delay = maxGap
				}
			}
			timer.Reset(delay)
		}
	}
}

func (b *RemoteLocalAIBridge) watchEventsLoop(evCh <-chan contracts.BridgeEvent) {
	for {
		select {
		case <-b.stopCh:
			return
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			switch ev.Callback {
			case CallbackAmbientThemeChanged, CallbackAiProfileSwitched:
				_ = b.PublishState(b.stopCtx)
			case CallbackLocalLlmEvent:
				kind := extractLocalEventKind(ev)
				if isHighFreqLocalEvent(kind) {
					b.publishStateThrottled(b.stopCtx)
				} else {
					if isByokAffectingLocalEvent(kind) && b.opts.Dispatcher != nil {
						b.opts.Dispatcher.SyncExternalBYOKChange()
					}
					_ = b.PublishState(context.Background())
				}
			}
		}
	}
}

func extractLocalEventKind(ev contracts.BridgeEvent) string {
	if len(ev.Args) == 0 {
		return ""
	}
	if m, ok := ev.Args[0].(map[string]any); ok {
		if t, ok := m["type"].(string); ok {
			return t
		}
	}
	return ""
}

func isHighFreqLocalEvent(kind string) bool {
	return kind == "download_progress" || kind == "install_log" || kind == "strata_install_log" || kind == "local_model_import_progress"
}

func isByokAffectingLocalEvent(kind string) bool {
	return kind == "download_complete" || kind == "model_deleted" || kind == "local_model_imported" || kind == "server_started"
}

func (b *RemoteLocalAIBridge) publishStateThrottled(ctx context.Context) {
	b.pubMu.Lock()
	if time.Since(b.lastPublishAt) < progressPublishMinGap {
		b.pubMu.Unlock()
		return
	}
	b.lastPublishAt = time.Now()
	b.pubMu.Unlock()
	_ = b.PublishState(ctx)
}

// BuildStateSnapshot constructs the strictly secret-free state map written to
// paragrav-desktop-localai-state.json.
func (b *RemoteLocalAIBridge) BuildStateSnapshot(ctx context.Context) map[string]any {
	var stateObj map[string]any
	if b.opts.LocalAI != nil {
		raw := b.opts.LocalAI.GetStateJSON(ctx)
		if err := json.Unmarshal([]byte(raw), &stateObj); err != nil || stateObj == nil {
			stateObj = map[string]any{"ok": false, "error": "Failed to read Local AI state"}
		}
	} else {
		stateObj = map[string]any{"ok": false, "error": "Local AI service unavailable"}
	}

	ambient := config.DefaultAmbientThemePrefs()
	byokLocalEnabled := map[string]bool{}
	byokProfileEnabled := false
	if b.opts.Dispatcher != nil {
		ambient = b.opts.Dispatcher.GetAmbientTheme()
		byokLocalEnabled, byokProfileEnabled = b.opts.Dispatcher.LocalAIEnabledState()
	}

	// Reconcile per-model enabled flag in stateObj.models with BYOK config when available
	// so UI reflects exact routing state (e.g., if user disabled local-huggingface in Profiles tab).
	if models, ok := stateObj["models"].([]any); ok && len(byokLocalEnabled) > 0 {
		for _, item := range models {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			mid, _ := m["id"].(string)
			if mid == "" {
				continue
			}
			if byokEn, exists := byokLocalEnabled[mid]; exists {
				// Respect explicit local disabled flag AND BYOK profile/model state.
				localDisabled, _ := m["disabled"].(bool)
				effEnabled := !localDisabled && byokEn
				m["enabled"] = effEnabled
				m["byokEnabled"] = byokEn
			}
		}
	}

	now := time.Now().UTC()
	return map[string]any{
		"format":                  RemoteLocalAIStateFormat,
		"updatedAt":               now.Format(time.RFC3339Nano),
		"updatedAtMs":             now.UnixMilli(),
		"desktopVersion":          b.opts.DesktopVersion,
		"ambientTheme":            ambient,
		"state":                   stateObj,
		"byokLocalEnabled":        byokLocalEnabled,
		"byokLocalProfileEnabled": byokProfileEnabled,
	}
}

// PublishState atomically writes the current secret-free Local AI + Ambient Theme
// state snapshot to <AppDataDir>/scratch/paragrav-desktop-localai-state.json with
// owner-only permissions (0600 + Windows user-only ACL).
func (b *RemoteLocalAIBridge) PublishState(ctx context.Context) error {
	if b == nil || b.opts.Paths == nil || strings.TrimSpace(b.opts.Paths.RemoteLocalAIStateFile) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	snap := b.BuildStateSnapshot(ctx)
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal remote localai state: %w", err)
	}
	data = append(data, '\n')
	b.pubMu.Lock()
	b.lastPublishAt = time.Now()
	b.pubMu.Unlock()
	return config.WriteSecretFileAtomic(b.opts.Paths.RemoteLocalAIStateFile, data)
}

// PollCommandOnce checks paragrav-desktop-localai-cmd.json via os.Stat and, if
// a new command file is present, validates, executes, and writes the correlated
// response atomically to paragrav-desktop-localai-res.json.
func (b *RemoteLocalAIBridge) PollCommandOnce(ctx context.Context) bool {
	if b == nil || b.opts.Paths == nil {
		return false
	}
	cmdPath := strings.TrimSpace(b.opts.Paths.RemoteLocalAICmdFile)
	resPath := strings.TrimSpace(b.opts.Paths.RemoteLocalAIResFile)
	if cmdPath == "" || resPath == "" {
		return false
	}

	info, err := os.Stat(cmdPath)
	if err != nil {
		if os.IsNotExist(err) {
			b.cmdMu.Lock()
			b.lastMtime = 0
			b.lastSize = 0
			b.cmdMu.Unlock()
		}
		return false
	}
	if info.IsDir() {
		return false
	}

	mtime := info.ModTime().UnixNano()
	size := info.Size()

	b.cmdMu.Lock()
	if b.lastMtime != 0 && mtime == b.lastMtime && size == b.lastSize {
		b.cmdMu.Unlock()
		return false
	}
	b.cmdMu.Unlock()

	if size > maxRemoteLocalAICmdBytes {
		rmErr := os.Remove(cmdPath)
		b.cmdMu.Lock()
		if rmErr == nil || os.IsNotExist(rmErr) {
			b.lastMtime = 0
			b.lastSize = 0
		} else {
			b.lastMtime = mtime
			b.lastSize = size
		}
		b.cmdMu.Unlock()
		b.writeResponse(resPath, RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			RequestID:     "",
			Action:        "",
			OK:            false,
			Error:         "Remote command payload exceeds 64 KiB limit",
			AmbientTheme:  b.currentAmbientTheme(),
			RespondedAtMs: time.Now().UnixMilli(),
		})
		return true
	}

	raw, readErr := os.ReadFile(cmdPath)
	if readErr != nil {
		// Transient Windows sharing violation or concurrent write: do not latch
		// lastMtime/lastSize so the next poll tick retries cleanly.
		return false
	}
	// Immediately remove cmd file after reading so commands (and any optional hfToken)
	// never linger on disk in scratch/.
	rmErr := os.Remove(cmdPath)
	b.cmdMu.Lock()
	if rmErr == nil || os.IsNotExist(rmErr) {
		// File was unlinked cleanly; reset latch so a subsequent same-size command
		// written within the same Windows timestamp tick is never skipped.
		b.lastMtime = 0
		b.lastSize = 0
	} else {
		// Only latch when Remove failed (e.g. locked file) so we avoid spinning.
		b.lastMtime = mtime
		b.lastSize = size
	}
	b.cmdMu.Unlock()

	if len(raw) > maxRemoteLocalAICmdBytes {
		b.writeResponse(resPath, RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			OK:            false,
			Error:         "Remote command payload exceeds 64 KiB limit",
			AmbientTheme:  b.currentAmbientTheme(),
			RespondedAtMs: time.Now().UnixMilli(),
		})
		return true
	}

	var cmd RemoteLocalAICommand
	if err := json.Unmarshal(raw, &cmd); err != nil {
		b.writeResponse(resPath, RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			OK:            false,
			Error:         "Malformed remote command JSON",
			AmbientTheme:  b.currentAmbientTheme(),
			RespondedAtMs: time.Now().UnixMilli(),
		})
		return true
	}

	resp := b.ExecuteCommand(ctx, cmd)
	_ = b.PublishState(ctx)
	b.writeResponse(resPath, resp)
	return true
}

func (b *RemoteLocalAIBridge) writeResponse(resPath string, resp RemoteLocalAIResponse) {
	data, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	if wErr := config.WriteSecretFileAtomic(resPath, data); wErr != nil {
		b.logf("[remote-localai] write response warning: %v", wErr)
	}
}

func (b *RemoteLocalAIBridge) currentAmbientTheme() config.AmbientThemePrefs {
	if b.opts.Dispatcher != nil {
		return b.opts.Dispatcher.GetAmbientTheme()
	}
	return config.DefaultAmbientThemePrefs()
}

func (b *RemoteLocalAIBridge) markAndCheckReplay(reqID string) bool {
	b.cmdMu.Lock()
	defer b.cmdMu.Unlock()
	if _, exists := b.seenSet[reqID]; exists {
		return true
	}
	if len(b.seenRing) >= maxRemoteReqIDRing {
		oldest := b.seenRing[0]
		delete(b.seenSet, oldest)
		copy(b.seenRing, b.seenRing[1:])
		b.seenRing[len(b.seenRing)-1] = reqID
	} else {
		b.seenRing = append(b.seenRing, reqID)
	}
	b.seenSet[reqID] = struct{}{}
	return false
}

// ExecuteCommand validates and executes one RemoteLocalAICommand against Desktop's
// real localai.Service and bridge.Dispatcher using a strict action allowlist.
func (b *RemoteLocalAIBridge) ExecuteCommand(ctx context.Context, cmd RemoteLocalAICommand) RemoteLocalAIResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	reqID := strings.TrimSpace(cmd.RequestID)
	action := strings.TrimSpace(cmd.Action)
	fail := func(errMsg string) RemoteLocalAIResponse {
		return RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			RequestID:     reqID,
			Action:        action,
			OK:            false,
			Error:         errMsg,
			AmbientTheme:  b.currentAmbientTheme(),
			RespondedAtMs: time.Now().UnixMilli(),
		}
	}

	if !validRemoteRequestIDRe.MatchString(reqID) {
		return fail("Invalid or missing requestId")
	}
	if cmd.Format != "" && cmd.Format != RemoteLocalAICmdFormat {
		return fail("Unsupported remote command format")
	}
	if cmd.TimestampMs > 0 {
		ageMs := time.Now().UnixMilli() - cmd.TimestampMs
		if ageMs > maxRemoteCmdAgeMs || ageMs < -maxRemoteCmdAgeMs {
			return fail("Stale remote command rejected")
		}
	}
	if b.markAndCheckReplay(reqID) {
		return fail("Duplicate or replayed requestId rejected")
	}
	if !remoteLocalAIAllowlist[action] {
		return fail(fmt.Sprintf("Unsupported remote Local AI action: %q", action))
	}

	params := cmd.Params
	if params == nil {
		params = map[string]any{}
	}

	// Ambient Theme actions (work even if LocalAI is nil).
	switch action {
	case "getAmbientTheme":
		amb := b.currentAmbientTheme()
		return RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			RequestID:     reqID,
			Action:        action,
			OK:            true,
			Data:          map[string]any{"ambientTheme": amb},
			AmbientTheme:  amb,
			RespondedAtMs: time.Now().UnixMilli(),
		}

	case "setAmbientTheme":
		if b.opts.Dispatcher == nil {
			return fail("Desktop bridge dispatcher unavailable")
		}
		cur := b.opts.Dispatcher.GetAmbientTheme()
		desired := cur
		if v, ok := params["enabled"].(bool); ok {
			desired.Enabled = v
		}
		if v, ok := params["color"].(string); ok && strings.TrimSpace(v) != "" {
			desired.Color = v
		}
		if v, ok := params["glass"].(string); ok && strings.TrimSpace(v) != "" {
			desired.Glass = v
		}
		if v, ok := params["glow"].(string); ok && strings.TrimSpace(v) != "" {
			desired.Glow = v
		}
		saved, ok := b.opts.Dispatcher.ApplyAmbientTheme(desired)
		if !ok {
			return fail("Failed to persist Desktop Ambient Theme")
		}
		if b.opts.OnMetadataRefresh != nil {
			b.opts.OnMetadataRefresh()
		}
		return RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			RequestID:     reqID,
			Action:        action,
			OK:            true,
			Data:          map[string]any{"ambientTheme": saved},
			AmbientTheme:  saved,
			RespondedAtMs: time.Now().UnixMilli(),
		}
	}

	if b.opts.LocalAI == nil {
		return fail("Local AI service unavailable on Desktop")
	}

	okResp := func(data map[string]any, byokSynced bool) RemoteLocalAIResponse {
		snap := b.BuildStateSnapshot(ctx)
		st, _ := snap["state"].(map[string]any)
		return RemoteLocalAIResponse{
			Format:        RemoteLocalAIResFormat,
			RequestID:     reqID,
			Action:        action,
			OK:            true,
			ByokSynced:    byokSynced,
			Data:          data,
			State:         st,
			AmbientTheme:  b.currentAmbientTheme(),
			RespondedAtMs: time.Now().UnixMilli(),
		}
	}

	switch action {
	case "status", "refresh":
		return okResp(map[string]any{"refreshed": true}, false)

	case "toggleModel":
		modelID := strings.TrimSpace(mapString(params, "modelId"))
		if !localai.IsSafeModelID(modelID) {
			return fail("Invalid local model ID")
		}
		enabled, hasEnabled := params["enabled"].(bool)
		if !hasEnabled {
			return fail("Missing boolean 'enabled' parameter")
		}
		ext, ok := b.opts.LocalAI.(remoteLocalAIServiceExt)
		if !ok {
			return fail("Desktop Local AI service does not support model toggling")
		}
		raw := ext.SetModelEnabledJSON(modelID, enabled)
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to toggle model"))
		}
		if b.opts.Dispatcher != nil {
			b.opts.Dispatcher.SyncExternalBYOKChange()
		}
		return okResp(map[string]any{
			"modelId": modelID,
			"enabled": enabled,
		}, true)

	case "startModel", "startRuntime":
		modelID := strings.TrimSpace(mapString(params, "modelId"))
		if modelID != "" && !localai.IsSafeModelID(modelID) {
			return fail("Invalid local model ID")
		}
		runtimeMode := strings.ToLower(strings.TrimSpace(mapString(params, "runtimeMode")))
		if runtimeMode != "" && !localai.IsValidBackend(runtimeMode) {
			return fail(fmt.Sprintf("Unsupported runtime backend: %q", runtimeMode))
		}
		ctxOverride := 0
		if v, ok := paramInt(params, "ctxOverride"); ok && v > 0 {
			ctxOverride = localai.ClampContextSize(v)
		}
		raw := b.opts.LocalAI.StartServerAsync(context.Background(), modelID, runtimeMode, ctxOverride)
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to start local model server"))
		}
		return okResp(parsed, false)

	case "stopModel", "unloadModel", "stopRuntime":
		raw := b.opts.LocalAI.StopServerAsync()
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to stop local model server"))
		}
		return okResp(parsed, false)

	case "installRuntime":
		backend := strings.ToLower(strings.TrimSpace(mapString(params, "backend")))
		switch backend {
		case "", "auto", "cuda", "vulkan", "cpu":
		default:
			return fail(fmt.Sprintf("Unsupported Desktop llama.cpp backend: %q", backend))
		}
		b.opts.LocalAI.InstallRuntimeAsync(context.Background(), backend)
		return okResp(map[string]any{
			"installing": true,
			"backend":    backend,
		}, false)

	case "updateSettings":
		sanitized, errMsg := sanitizeRemoteSettingsPatch(params)
		if errMsg != "" {
			return fail(errMsg)
		}
		patchBytes, err := json.Marshal(sanitized)
		if err != nil {
			return fail("Failed to encode settings patch")
		}
		raw := b.opts.LocalAI.SaveSettingsJSON(string(patchBytes))
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to update Local AI settings"))
		}
		if b.opts.Dispatcher != nil {
			b.opts.Dispatcher.SyncExternalBYOKChange()
		}
		outData := map[string]any{
			"saved": true,
		}
		if rr, ok := parsed["restartRequired"].(bool); ok {
			outData["restartRequired"] = rr
		}
		return okResp(outData, true)

	case "searchHuggingFace":
		query := strings.TrimSpace(mapString(params, "query"))
		if len(query) > 200 {
			return fail("Search query exceeds 200 characters")
		}
		format := strings.ToLower(strings.TrimSpace(mapString(params, "format")))
		if format != "" && format != "all" && format != "gguf" {
			return fail("Unsupported model format filter (Desktop supports GGUF)")
		}
		sCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		defer cancel()
		raw := b.opts.LocalAI.SearchHuggingFace(sCtx, query, "gguf")
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Hugging Face search failed"))
		}
		return okResp(parsed, false)

	case "listRepoFiles":
		repoID := strings.TrimSpace(mapString(params, "repoId"))
		if !localai.ValidateRepoID(repoID) {
			return fail("Invalid Hugging Face repository ID")
		}
		fCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		defer cancel()
		raw := b.opts.LocalAI.ListHuggingFaceRepoFiles(fCtx, repoID)
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to list repository files"))
		}
		return okResp(parsed, false)

	case "downloadModel":
		// Strictly reject raw URL parameters; download URLs are ALWAYS built from
		// validated repoId + filename against https://huggingface.co inside localai.HFClient.
		if _, hasRawURL := params["url"]; hasRawURL {
			return fail("Direct download URLs are not permitted; provide repoId and filename")
		}
		if _, hasDlURL := params["downloadUrl"]; hasDlURL {
			return fail("Direct download URLs are not permitted; provide repoId and filename")
		}
		repoID := strings.TrimSpace(mapString(params, "repoId"))
		filename := strings.TrimSpace(mapString(params, "filename"))
		if !localai.ValidateRepoID(repoID) {
			return fail("Invalid Hugging Face repository ID")
		}
		if !localai.ValidateGGUFFilename(filename) {
			return fail("Invalid GGUF filename")
		}
		modelID, err := localai.MakeLocalModelID(repoID, filename)
		if err != nil {
			return fail(err.Error())
		}
		spec := map[string]any{
			"repoId":   repoID,
			"filename": filename,
		}
		if disp := strings.TrimSpace(mapString(params, "displayName")); disp != "" {
			if len(disp) > 120 {
				disp = disp[:120]
			}
			spec["displayName"] = disp
		}
		if v, ok := params["thinking"].(bool); ok {
			spec["thinking"] = v
		}
		if v, ok := params["vision"].(bool); ok {
			spec["vision"] = v
		}
		specBytes, _ := json.Marshal(spec)
		b.opts.LocalAI.DownloadModelAsync(context.Background(), string(specBytes))
		return okResp(map[string]any{
			"started":  true,
			"modelId":  modelID,
			"repoId":   repoID,
			"filename": filename,
		}, false)

	case "cancelDownload":
		modelID := strings.TrimSpace(mapString(params, "modelId"))
		if !localai.IsSafeModelID(modelID) {
			return fail("Invalid local model ID")
		}
		cancelled := b.opts.LocalAI.CancelDownload(modelID)
		return okResp(map[string]any{
			"cancelled": cancelled,
			"modelId":   modelID,
		}, false)

	case "scanModels", "discoverOllama", "discoverStrata":
		scCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		raw := b.opts.LocalAI.ScanLocalModels(scCtx)
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Local model scan failed"))
		}
		return okResp(parsed, false)

	case "installStrataRuntime":
		ext, ok := b.opts.LocalAI.(remoteLocalAIStrataExt)
		if !ok {
			return fail("Headless Strata engine installation is unavailable")
		}
		shape := strings.TrimSpace(mapString(params, "shape"))
		backend := strings.TrimSpace(mapString(params, "backend"))
		ext.InstallStrataAsync(context.Background(), shape, backend)
		return okResp(map[string]any{
			"installing": true,
			"shape":      localai.NormalizeStrataShape(shape),
			"backend":    backend,
		}, false)

	case "startStrataRuntime":
		ext, ok := b.opts.LocalAI.(remoteLocalAIStrataExt)
		if !ok {
			return fail("Headless Strata engine control is unavailable")
		}
		shape := strings.TrimSpace(mapString(params, "shape"))
		port := 0
		if pv, has := params["port"].(float64); has {
			port = int(pv)
		}
		raw := ext.StartStrataServerAsync(context.Background(), "", shape, port)
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to start Strata engine"))
		}
		return okResp(parsed, false)

	case "stopStrataRuntime":
		ext, ok := b.opts.LocalAI.(remoteLocalAIStrataExt)
		if !ok {
			return fail("Headless Strata engine control is unavailable")
		}
		ext.StopStrataServer()
		return okResp(map[string]any{"stopped": true}, false)

	case "checkStrataConnection":
		ext, ok := b.opts.LocalAI.(remoteLocalAIStrataExt)
		if !ok {
			return fail("Headless Strata connection check is unavailable")
		}
		cCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		baseURL := strings.TrimSpace(mapString(params, "baseUrl"))
		raw := ext.CheckStrataConnection(cCtx, baseURL, "")
		parsed := unmarshalJSONMap(raw)
		return okResp(parsed, false)

	case "importScannedModel":
		filePath := strings.TrimSpace(mapString(params, "path"))
		if filePath == "" {
			return fail("Model path is required")
		}
		ext, ok := b.opts.LocalAI.(remoteLocalAIServiceExt)
		if !ok || !ext.IsPathInAllowedScanDirs(filePath) {
			return fail("Path is outside allowed Desktop model scan directories or not a valid .gguf file")
		}
		raw := b.opts.LocalAI.ImportLocalModelPath(filePath)
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to import local model"))
		}
		if b.opts.Dispatcher != nil {
			b.opts.Dispatcher.SyncExternalBYOKChange()
		}
		return okResp(parsed, true)

	case "deleteModel":
		// Strictly accept modelId ONLY — never accept arbitrary filesystem paths.
		if _, hasPath := params["path"]; hasPath {
			return fail("Direct file path deletion is not permitted; provide modelId")
		}
		if _, hasFilePath := params["filePath"]; hasFilePath {
			return fail("Direct file path deletion is not permitted; provide modelId")
		}
		modelID := strings.TrimSpace(mapString(params, "modelId"))
		if !localai.IsSafeModelID(modelID) {
			return fail("Invalid local model ID")
		}
		var raw string
		if ext, ok := b.opts.LocalAI.(remoteLocalAIServiceExt); ok {
			raw = ext.DeleteModelSync(modelID)
		} else {
			raw = b.opts.LocalAI.DeleteModelAsync(modelID)
		}
		parsed := unmarshalJSONMap(raw)
		if okVal, _ := parsed["ok"].(bool); !okVal {
			return fail(firstNonEmpty(mapString(parsed, "error"), "Failed to delete local model"))
		}
		if b.opts.Dispatcher != nil {
			b.opts.Dispatcher.SyncExternalBYOKChange()
		}
		return okResp(parsed, true)
	}

	return fail(fmt.Sprintf("Unsupported remote Local AI action: %q", action))
}

func sanitizeRemoteSettingsPatch(params map[string]any) (map[string]any, string) {
	out := make(map[string]any)
	for k, v := range params {
		switch k {
		case "backend":
			s, ok := v.(string)
			if !ok {
				return nil, "Invalid backend value"
			}
			norm := strings.ToLower(strings.TrimSpace(s))
			if !localai.IsValidBackend(norm) {
				return nil, fmt.Sprintf("Unsupported backend: %q", s)
			}
			out["backend"] = norm
		case "gpuLayers":
			n, ok := anyToInt(v)
			if !ok {
				return nil, "Invalid gpuLayers value"
			}
			out["gpuLayers"] = localai.ClampGPULayers(n)
		case "contextSize":
			n, ok := anyToInt(v)
			if !ok {
				return nil, "Invalid contextSize value"
			}
			out["contextSize"] = localai.ClampContextSize(n)
		case "threads":
			n, ok := anyToInt(v)
			if !ok || n < 1 || n > 64 {
				return nil, "Invalid threads value (expected 1..64)"
			}
			out["threads"] = n
		case "kvCacheQuant":
			s, ok := v.(string)
			if !ok {
				return nil, "Invalid kvCacheQuant value"
			}
			norm := strings.ToLower(strings.TrimSpace(s))
			if norm != "f16" && norm != "q8_0" && norm != "q4_0" {
				return nil, fmt.Sprintf("Unsupported kvCacheQuant: %q", s)
			}
			out["kvCacheQuant"] = norm
		case "idleTimeoutSec":
			n, ok := anyToInt(v)
			if !ok || n < 0 || n > 86400 {
				return nil, "Invalid idleTimeoutSec value"
			}
			out["idleTimeoutSec"] = n
		case "flashAttn":
			b, ok := v.(bool)
			if !ok {
				return nil, "Invalid flashAttn value"
			}
			out["flashAttn"] = b
		case "perfPreset":
			s, ok := v.(string)
			if !ok {
				return nil, "Invalid perfPreset value"
			}
			norm := strings.ToLower(strings.TrimSpace(s))
			if !localai.IsValidPerfPreset(norm) {
				return nil, fmt.Sprintf("Unsupported perfPreset: %q", s)
			}
			out["perfPreset"] = norm
		case "threadsBatch":
			n, ok := anyToInt(v)
			if !ok || n < 0 || n > 64 {
				return nil, "Invalid threadsBatch value (expected 0..64)"
			}
			out["threadsBatch"] = n
		case "batchSize":
			n, ok := anyToInt(v)
			if !ok || n < 64 || n > 4096 {
				return nil, "Invalid batchSize value (expected 64..4096)"
			}
			out["batchSize"] = localai.ClampBatchSize(n)
		case "ubatchSize":
			n, ok := anyToInt(v)
			if !ok || n < 32 || n > 2048 {
				return nil, "Invalid ubatchSize value (expected 32..2048)"
			}
			out["ubatchSize"] = n
		case "flashAttnMode":
			s, ok := v.(string)
			if !ok {
				return nil, "Invalid flashAttnMode value"
			}
			norm := strings.ToLower(strings.TrimSpace(s))
			if !localai.IsValidFlashAttnMode(norm) {
				return nil, fmt.Sprintf("Unsupported flashAttnMode: %q", s)
			}
			out["flashAttnMode"] = norm
		case "cacheReuse":
			n, ok := anyToInt(v)
			if !ok || n < 0 || n > 4096 {
				return nil, "Invalid cacheReuse value (expected 0..4096)"
			}
			out["cacheReuse"] = localai.ClampCacheReuse(n)
		case "mmapMode":
			s, ok := v.(string)
			if !ok {
				return nil, "Invalid mmapMode value"
			}
			norm := strings.ToLower(strings.TrimSpace(s))
			if !localai.IsValidMmapMode(norm) {
				return nil, fmt.Sprintf("Unsupported mmapMode: %q", s)
			}
			out["mmapMode"] = norm
		case "mlock":
			b, ok := v.(bool)
			if !ok {
				return nil, "Invalid mlock value"
			}
			out["mlock"] = b
		case "compactLocalPrompt":
			b, ok := v.(bool)
			if !ok {
				return nil, "Invalid compactLocalPrompt value"
			}
			out["compactLocalPrompt"] = b
		case "maxLocalTools":
			n, ok := anyToInt(v)
			if !ok || n < 4 || n > 128 {
				return nil, "Invalid maxLocalTools value"
			}
			out["maxLocalTools"] = n
		case "reasoningBudget":
			n, ok := anyToInt(v)
			if !ok {
				return nil, "Invalid reasoningBudget value"
			}
			out["reasoningBudget"] = localai.ClampReasoningBudget(n)
		case "activeModelId":
			s, ok := v.(string)
			if !ok {
				return nil, "Invalid activeModelId value"
			}
			trimmed := strings.TrimSpace(s)
			if trimmed != "" && !localai.IsSafeModelID(trimmed) {
				return nil, "Invalid activeModelId"
			}
			out["activeModelId"] = trimmed
		case "autoRestart":
			b, ok := v.(bool)
			if !ok {
				return nil, "Invalid autoRestart value"
			}
			out["autoRestart"] = b
		case "clearHfToken":
			b, ok := v.(bool)
			if !ok {
				return nil, "Invalid clearHfToken value"
			}
			out["clearHfToken"] = b
		case "hfToken":
			s, ok := v.(string)
			if !ok || len(s) > 512 {
				return nil, "Invalid hfToken value"
			}
			trimmed := strings.TrimSpace(s)
			for i := 0; i < len(trimmed); i++ {
				if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
					return nil, "Invalid control character in hfToken"
				}
			}
			if trimmed != "" {
				out["hfToken"] = trimmed
			}
		case "port", "extraScanDirs":
			return nil, fmt.Sprintf("Setting %q cannot be modified remotely", k)
		default:
			return nil, fmt.Sprintf("Unsupported setting key: %q", k)
		}
	}
	if len(out) == 0 {
		return nil, "No settings specified"
	}
	return out, ""
}

func unmarshalJSONMap(raw string) map[string]any {
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return map[string]any{"ok": false, "error": "Invalid JSON response"}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func paramInt(m map[string]any, key string) (int, bool) {
	v, exists := m[key]
	if !exists {
		return 0, false
	}
	return anyToInt(v)
}

func anyToInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

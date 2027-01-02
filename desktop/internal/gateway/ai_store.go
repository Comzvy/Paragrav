package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/contracts"
)

func (s *Server) recordAIConfigFileStat() {
	s.aiMu.Lock()
	cfgPath := s.aiConfigFilePath
	s.aiMu.Unlock()
	if cfgPath == "" {
		return
	}
	exists, mtimeNs, size := statAIConfigFile(cfgPath)
	s.aiMu.Lock()
	s.aiConfigExists = exists
	s.aiConfigMtimeNs = mtimeNs
	s.aiConfigSize = size
	s.aiMu.Unlock()
}

func statAIConfigFile(path string) (exists bool, mtimeNs int64, size int64) {
	if strings.TrimSpace(path) == "" {
		return false, 0, 0
	}
	info, err := os.Stat(path)
	if err != nil || info == nil || info.IsDir() {
		return false, 0, 0
	}
	return true, info.ModTime().UnixNano(), info.Size()
}

func canonicalConfigBytes(cfg map[string]any) []byte {
	if cfg == nil {
		return nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil
	}
	return b
}

// syncAIConfigFromDiskIfChanged reloads byok-config.json when it was updated
// externally on disk (for example via an authenticated Remote Control session
// writing <DataDir>/config/byok-config.json). When tryOnly is true, it skips
// reloading if an in-process write already holds aiWriteMu (preventing
// re-entrant deadlock inside HybridProxyServer.GetState).
func (s *Server) syncAIConfigFromDiskIfChanged(tryOnly bool) (reloaded bool, configChanged bool, err error) {
	s.aiMu.RLock()
	cfgPath := s.aiConfigFilePath
	lastExists := s.aiConfigExists
	lastMtimeNs := s.aiConfigMtimeNs
	lastSize := s.aiConfigSize
	s.aiMu.RUnlock()

	if cfgPath == "" {
		return false, false, nil
	}
	curExists, curMtimeNs, curSize := statAIConfigFile(cfgPath)
	if curExists == lastExists && curMtimeNs == lastMtimeNs && curSize == lastSize {
		return false, false, nil
	}

	if tryOnly {
		if !s.aiWriteMu.TryLock() {
			return false, false, nil
		}
	} else {
		s.aiWriteMu.Lock()
	}
	defer s.aiWriteMu.Unlock()

	// Re-check under aiWriteMu to avoid duplicate reloads across concurrent callers.
	s.aiMu.RLock()
	lastExists = s.aiConfigExists
	lastMtimeNs = s.aiConfigMtimeNs
	lastSize = s.aiConfigSize
	s.aiMu.RUnlock()
	curExists, curMtimeNs, curSize = statAIConfigFile(cfgPath)
	if curExists == lastExists && curMtimeNs == lastMtimeNs && curSize == lastSize {
		return false, false, nil
	}

	loaded, loadErr := byok.LoadStoredState(cfgPath)
	if loadErr != nil {
		return false, false, fmt.Errorf("auto-reload BYOK config: %w", loadErr)
	}
	if loaded == nil || loaded.Config == nil {
		return false, false, nil
	}

	if curExists {
		_ = os.Chmod(cfgPath, 0o600)
		byok.EnforceWindowsUserOnlyACL(cfgPath, false)
		curExists, curMtimeNs, curSize = statAIConfigFile(cfgPath)
	}

	next := byok.MigrateAndNormalizeConfig(loaded.Config)
	s.aiMu.Lock()
	prev := s.aiConfig
	configChanged = !bytes.Equal(canonicalConfigBytes(prev), canonicalConfigBytes(next))
	if configChanged {
		s.clearHealthForChangedProfiles(prev, next)
		s.aiExternalSyncPending = true
	}
	s.aiConfig = next
	if loaded.SlotMap != nil {
		smCopy := make(map[string]int, len(loaded.SlotMap))
		for k, v := range loaded.SlotMap {
			smCopy[k] = v
		}
		s.pendingSlotMap = smCopy
	}
	s.aiConfigExists = curExists
	s.aiConfigMtimeNs = curMtimeNs
	s.aiConfigSize = curSize
	s.aiMu.Unlock()

	if configChanged && s.logs != nil {
		s.logs.Append("byok", "INFO", "Hot-reloaded BYOK configuration updated on disk")
	}
	return true, configChanged, nil
}

// MaybeReloadAIConfigFromDisk checks whether byok-config.json changed on disk,
// reloads it into Gateway + HybridProxyServer, and reports whether an external
// BYOK configuration change still needs Desktop core synchronization (including
// changes already picked up earlier by GetAIConfig / snapshotStateForHybrid).
func (s *Server) MaybeReloadAIConfigFromDisk() (bool, error) {
	reloaded, configChanged, err := s.syncAIConfigFromDiskIfChanged(false)
	if err != nil {
		return false, err
	}
	s.aiMu.Lock()
	pending := s.aiExternalSyncPending
	s.aiExternalSyncPending = false
	s.aiMu.Unlock()
	if (reloaded || pending) && s.hybridProxy != nil {
		_, _, _ = s.hybridProxy.GetState()
	}
	return configChanged || pending, nil
}

// snapshotStateForHybrid is passed to byok.HybridProxyServer as ServerOptions.GetState.
// It returns a fresh clone of the live AI config (auto-reloading if byok-config.json
// changed externally on disk) and, when a reload loaded a new slotMap from disk,
// returns that slotMap once (otherwise nil so HybridProxyServer keeps its own
// dynamically allocated placeholder slots).
func (s *Server) snapshotStateForHybrid() (map[string]any, map[string]int) {
	_, _, _ = s.syncAIConfigFromDiskIfChanged(true)
	s.aiMu.Lock()
	defer s.aiMu.Unlock()
	cfgCopy := cloneMap(s.aiConfig)
	var sm map[string]int
	if s.pendingSlotMap != nil {
		sm = make(map[string]int, len(s.pendingSlotMap))
		for k, v := range s.pendingSlotMap {
			sm[k] = v
		}
		s.pendingSlotMap = nil
	}
	return cfgCopy, sm
}

// GetAIConfig returns a defensive clone of the active normalized v2 AI config,
// automatically reloading if byok-config.json was modified externally on disk.
func (s *Server) GetAIConfig() map[string]any {
	_, _, _ = s.syncAIConfigFromDiskIfChanged(true)
	s.aiMu.RLock()
	defer s.aiMu.RUnlock()
	return cloneMap(s.aiConfig)
}

// ensureCapabilitiesSyncedOnce backfills legacy supportedEfforts on the saved
// Desktop BYOK config before fetchAvailableModels injects BYOK models.
// Runs outside HybridProxyServer stateMu; capSyncMu serializes concurrent
// catalog refreshes and syncedCapKeys prevents repeat provider fetches.
func (s *Server) ensureCapabilitiesSyncedOnce(ctx context.Context) {
	s.capSyncMu.Lock()
	defer s.capSyncMu.Unlock()
	if s.syncedCapKeys == nil {
		s.syncedCapKeys = map[string]bool{}
	}
	snap := s.GetAIConfig()
	if !byok.EnsureConfigCapabilitiesSynced(ctx, snap, s.syncedCapKeys) {
		return
	}
	updated := map[string]map[string]any{}
	if profs, ok := snap["profiles"].([]any); ok {
		for _, raw := range profs {
			prof, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if id, _ := prof["id"].(string); strings.TrimSpace(id) != "" {
				updated[strings.TrimSpace(id)] = prof
			}
		}
	}
	if len(updated) == 0 {
		return
	}
	s.aiWriteMu.Lock()
	defer s.aiWriteMu.Unlock()
	fresh := s.GetAIConfig()
	if profs, ok := fresh["profiles"].([]any); ok {
		for _, raw := range profs {
			prof, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			id, _ := prof["id"].(string)
			upd, found := updated[strings.TrimSpace(id)]
			if !found {
				continue
			}
			if v, has := upd["capabilitiesSchemaVersion"]; has {
				prof["capabilitiesSchemaVersion"] = v
			}
			updModels := map[string]map[string]any{}
			if ums, ok := upd["models"].([]any); ok {
				for _, uraw := range ums {
					um, ok := uraw.(map[string]any)
					if !ok {
						continue
					}
					if mid, _ := um["modelId"].(string); strings.TrimSpace(mid) != "" {
						updModels[strings.TrimSpace(mid)] = um
					}
				}
			}
			if fms, ok := prof["models"].([]any); ok {
				for _, fraw := range fms {
					fm, ok := fraw.(map[string]any)
					if !ok {
						continue
					}
					mid, _ := fm["modelId"].(string)
					um, found := updModels[strings.TrimSpace(mid)]
					if !found {
						continue
					}
					for _, k := range []string{"supportedEfforts", "defaultEffort", "supportsThinking", "maxTokens", "maxOutputTokens"} {
						if v, has := um[k]; has {
							fm[k] = v
						} else if k == "defaultEffort" {
							delete(fm, k)
						}
					}
				}
			}
		}
	}
	merged := byok.MigrateAndNormalizeConfig(fresh)
	_ = s.applyAndPersistAIConfigLocked(merged, nil)
	if s.logs != nil {
		s.logs.Append("byok", "INFO", "Backfilled legacy BYOK supportedEfforts from provider catalogs")
	}
}

// GetAIConfigJSON serializes the active AI config to JSON.
func (s *Server) GetAIConfigJSON() string {
	cfg := s.GetAIConfig()
	b, err := json.Marshal(cfg)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// SaveAIConfigJSON validates, normalizes, persists, and hot-reloads a BYOK AI config JSON blob.
func (s *Server) SaveAIConfigJSON(rawJSON string) (bool, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return false, errors.New("empty AI config JSON")
	}

	var rawVal any
	if err := json.Unmarshal([]byte(trimmed), &rawVal); err != nil {
		return false, fmt.Errorf("invalid AI config JSON: %w", err)
	}
	sanitized, err := byok.SanitizeJSONTree(rawVal, 0)
	if err != nil {
		return false, fmt.Errorf("unsafe AI config JSON: %w", err)
	}
	incoming, ok := sanitized.(map[string]any)
	if !ok || incoming == nil {
		return false, errors.New("AI config must be a JSON object")
	}

	s.aiWriteMu.Lock()
	merged := byok.MigrateAndNormalizeConfig(incoming)
	persistErr := s.applyAndPersistAIConfigLocked(merged, nil)
	s.aiWriteMu.Unlock()
	if persistErr != nil {
		return false, persistErr
	}
	if s.hybridProxy != nil {
		_, _, _ = s.hybridProxy.GetState()
	}
	return true, nil
}

// ReloadConfig reloads BYOK config + slotMap from disk (if configured) and
// refreshes the embedded HybridProxyServer immediately.
func (s *Server) ReloadConfig() error {
	s.aiWriteMu.Lock()
	if s.aiConfigFilePath != "" {
		loaded, err := byok.LoadStoredState(s.aiConfigFilePath)
		if err != nil {
			s.aiWriteMu.Unlock()
			return fmt.Errorf("reload BYOK config: %w", err)
		}
		curExists, curMtimeNs, curSize := statAIConfigFile(s.aiConfigFilePath)
		if loaded != nil && loaded.Config != nil {
			s.aiMu.Lock()
			prev := s.aiConfig
			next := byok.MigrateAndNormalizeConfig(loaded.Config)
			s.clearHealthForChangedProfiles(prev, next)
			s.aiConfig = next
			if loaded.SlotMap != nil {
				smCopy := make(map[string]int, len(loaded.SlotMap))
				for k, v := range loaded.SlotMap {
					smCopy[k] = v
				}
				s.pendingSlotMap = smCopy
			}
			s.aiConfigExists = curExists
			s.aiConfigMtimeNs = curMtimeNs
			s.aiConfigSize = curSize
			s.aiMu.Unlock()
		}
	}
	s.aiWriteMu.Unlock()
	if s.hybridProxy != nil {
		_, _, _ = s.hybridProxy.GetState()
	}
	return nil
}

// GetAIProfileHealthJSON returns the serialized AiProfileHealth snapshot.
func (s *Server) GetAIProfileHealthJSON() string {
	cfg := s.GetAIConfig()
	activeID, _ := cfg["activeProfileId"].(string)
	snap := s.health.ToStatusJSON(time.Now().UnixMilli(), activeID)
	b, err := json.Marshal(snap)
	if err != nil {
		return `{"ok":false,"profiles":{},"recentSwitches":[]}`
	}
	return string(b)
}

// ResetAIProfileHealth clears cooldown/error state for profileID (or all profiles if blank).
func (s *Server) ResetAIProfileHealth(profileID string) {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		s.health.ClearAll()
		return
	}
	s.health.ClearProfile(pid)
}

// GetAITelemetryJSON returns the filtered real-time and 30-day persistent telemetry snapshot.
func (s *Server) GetAITelemetryJSON(queryJSON string) string {
	var q byok.TelemetryQuery
	if strings.TrimSpace(queryJSON) != "" {
		_ = json.Unmarshal([]byte(queryJSON), &q)
	}
	var store *byok.TelemetryStore
	if s.hybridProxy != nil {
		store = s.hybridProxy.Telemetry()
	}
	if store == nil {
		store = byok.NewTelemetryStore("")
	}
	snap := store.Query(q)
	b, err := json.Marshal(snap)
	if err != nil {
		return `{"ok":false,"error":"failed to serialize telemetry"}`
	}
	return string(b)
}

// ResetAITelemetry clears recorded AI telemetry history and live counters.
func (s *Server) ResetAITelemetry() {
	if s.hybridProxy != nil && s.hybridProxy.Telemetry() != nil {
		s.hybridProxy.Telemetry().Reset()
	}
}

// FetchAIModelsJSON discovers models from an AI provider endpoint.
func (s *Server) FetchAIModelsJSON(ctx context.Context, providerID, baseURL, apiKey, wireProtocol string) string {
	res := byok.FetchModelsFromProvider(ctx, providerID, baseURL, apiKey, wireProtocol)
	return byok.MarshalFetchModelsResult(res)
}

// TestAIProfileJSON tests an AI profile against its provider and updates AiProfileHealth.
func (s *Server) TestAIProfileJSON(ctx context.Context, profileID, providerID, baseURL, apiKey, wireProtocol string) string {
	cfg := s.GetAIConfig()
	res := byok.TestProfileAndFetchModels(ctx, s.health, cfg, profileID, providerID, baseURL, apiKey, wireProtocol)
	return byok.MarshalFetchModelsResult(res)
}

// SyncLocalAIProfile upserts or removes the managed `local-huggingface` profile
// in the BYOK config so Local AI models appear in /v1/models and Hybrid CloudCode.
func (s *Server) SyncLocalAIProfile(localBaseURL string, models []contracts.LocalModelSummary) error {
	s.aiWriteMu.Lock()
	defer s.aiWriteMu.Unlock()

	baseURL := byok.TrimTrailingSlashes(localBaseURL)
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d/v1", s.localAIPort)
	}

	cfg := s.GetAIConfig()
	oldProfiles, _ := cfg["profiles"].([]any)
	newProfiles := make([]any, 0, len(oldProfiles)+1)
	hadLocalProfile := false
	for _, item := range oldProfiles {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := p["id"].(string); id == LocalHFProfileID {
			hadLocalProfile = true
			continue
		}
		newProfiles = append(newProfiles, p)
	}

	modelsArr := make([]any, 0, len(models))
	anyModelEnabled := false
	for _, m := range models {
		mid := strings.TrimSpace(m.ModelID)
		if mid == "" {
			continue
		}
		if m.Enabled {
			anyModelEnabled = true
		}
		disp := strings.TrimSpace(m.DisplayName)
		if disp == "" {
			disp = mid
		}
		maxTok := m.MaxTokens
		if maxTok <= 0 {
			maxTok = 8192
		}
		maxOut := m.MaxOutputTokens
		if maxOut <= 0 {
			maxOut = maxTok / 2
			if maxOut < 512 {
				maxOut = 512
			}
			if maxOut > 4096 {
				maxOut = 4096
			}
		}
		modelsArr = append(modelsArr, map[string]any{
			"modelId":          mid,
			"displayName":      disp,
			"supportsThinking": m.SupportsThinking,
			"supportsImages":   m.SupportsImages,
			"enabled":          m.Enabled,
			"maxTokens":        maxTok,
			"maxOutputTokens":  maxOut,
			"supportedEfforts": []any{},
		})
	}

	if len(modelsArr) > 0 {
		probeOther := map[string]any{"profiles": newProfiles}
		otherUsable := byok.FilterUsableSpecs(byok.ExtractSpecs(probeOther))
		hasOtherUsable := len(otherUsable) > 0

		localProfile := map[string]any{
			"id":                 LocalHFProfileID,
			"name":               LocalHFProfileName,
			"providerId":         "custom",
			"apiKey":             "",
			"baseUrl":            baseURL,
			"wireProtocol":       "openai",
			"customHeaders":      map[string]any{},
			"enabled":            anyModelEnabled,
			"managedLocalLlm":    true,
			"compactLocalPrompt": true,
			"maxLocalTools":      24,
			"models":             modelsArr,
		}
		newProfiles = append(newProfiles, localProfile)

		if anyModelEnabled {
			cfg["enabled"] = true
			if hasOtherUsable {
				cfg["multiProviderMode"] = true
			} else {
				cfg["activeProfileId"] = LocalHFProfileID
			}
		} else if !hasOtherUsable {
			if curActive, _ := cfg["activeProfileId"].(string); curActive == LocalHFProfileID {
				cfg["activeProfileId"] = ""
			}
		}
	} else {
		if curActive, _ := cfg["activeProfileId"].(string); curActive == LocalHFProfileID {
			cfg["activeProfileId"] = ""
		}
		if hadLocalProfile && len(newProfiles) == 0 {
			cfg["enabled"] = false
		}
	}
	cfg["profiles"] = newProfiles

	merged := byok.MigrateAndNormalizeConfig(cfg)
	s.health.ClearProfile(LocalHFProfileID)
	err := s.applyAndPersistAIConfigLocked(merged, nil)
	return err
}

func (s *Server) persistXaiTokens(profileID, accessToken, refreshToken, expiresAt string) error {
	profileID = strings.TrimSpace(profileID)
	accessToken = strings.TrimSpace(accessToken)
	if profileID == "" || accessToken == "" {
		return nil
	}
	s.aiWriteMu.Lock()
	defer s.aiWriteMu.Unlock()
	cfg := s.GetAIConfig()
	profs, ok := cfg["profiles"].([]any)
	if !ok {
		return nil
	}
	updated := false
	for _, item := range profs {
		p, ok := item.(map[string]any)
		if !ok || strings.TrimSpace(asStringValue(p["id"])) != profileID {
			continue
		}
		p["apiKey"] = accessToken
		if strings.TrimSpace(refreshToken) != "" {
			p["xaiRefreshToken"] = strings.TrimSpace(refreshToken)
		}
		if strings.TrimSpace(expiresAt) != "" {
			p["xaiTokenExpiresAt"] = strings.TrimSpace(expiresAt)
		}
		updated = true
		break
	}
	if !updated {
		return nil
	}
	merged := byok.MigrateAndNormalizeConfig(cfg)
	return s.applyAndPersistAIConfigLocked(merged, nil)
}

func (s *Server) persistChatGptTokens(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error {
	profileID = strings.TrimSpace(profileID)
	accessToken = strings.TrimSpace(accessToken)
	if profileID == "" || accessToken == "" {
		return nil
	}
	s.aiWriteMu.Lock()
	defer s.aiWriteMu.Unlock()
	cfg := s.GetAIConfig()
	profs, ok := cfg["profiles"].([]any)
	if !ok {
		return nil
	}
	updated := false
	for _, item := range profs {
		p, ok := item.(map[string]any)
		if !ok || strings.TrimSpace(asStringValue(p["id"])) != profileID {
			continue
		}
		p["apiKey"] = accessToken
		if strings.TrimSpace(refreshToken) != "" {
			p["chatgptRefreshToken"] = strings.TrimSpace(refreshToken)
		}
		if strings.TrimSpace(expiresAt) != "" {
			p["chatgptTokenExpiresAt"] = strings.TrimSpace(expiresAt)
		}
		if earliestRefreshAt > 0 {
			p["chatgptEarliestRefreshAt"] = fmt.Sprintf("%d", earliestRefreshAt)
		}
		updated = true
		break
	}
	if !updated {
		return nil
	}
	merged := byok.MigrateAndNormalizeConfig(cfg)
	return s.applyAndPersistAIConfigLocked(merged, nil)
}

func asStringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func (s *Server) applyAndPersistAIConfigLocked(merged map[string]any, explicitSlotMap map[string]int) error {
	var slotMap map[string]int
	if explicitSlotMap != nil {
		slotMap = explicitSlotMap
	} else if s.hybridProxy != nil {
		_, slotMap, _ = s.hybridProxy.GetState()
	}
	if slotMap == nil {
		slotMap = map[string]int{}
	}

	s.aiMu.Lock()
	prev := s.aiConfig
	s.clearHealthForChangedProfiles(prev, merged)
	s.aiConfig = cloneMap(merged)
	s.aiExternalSyncPending = false
	if explicitSlotMap != nil {
		smCopy := make(map[string]int, len(explicitSlotMap))
		for k, v := range explicitSlotMap {
			smCopy[k] = v
		}
		s.pendingSlotMap = smCopy
	}
	cfgPath := s.aiConfigFilePath
	s.aiMu.Unlock()

	if cfgPath != "" {
		if _, err := byok.SaveStoredState(cfgPath, merged, slotMap); err != nil {
			return fmt.Errorf("persist BYOK config: %w", err)
		}
		s.recordAIConfigFileStat()
	}

	// Trigger immediate hot-reload inside the embedded HybridProxyServer.
	if s.hybridProxy != nil {
		_, _, _ = s.hybridProxy.GetState()
	}
	return nil
}

func (s *Server) clearHealthForChangedProfiles(prevCfg, nextCfg map[string]any) {
	prevSpecs := byok.ExtractSpecs(prevCfg)
	prevByID := make(map[string]byok.ProfileSpec, len(prevSpecs))
	for _, sp := range prevSpecs {
		prevByID[sp.ID] = sp
	}
	nextSpecs := byok.ExtractSpecs(nextCfg)
	nextIDs := make(map[string]bool, len(nextSpecs))
	for _, n := range nextSpecs {
		nextIDs[n.ID] = true
		prev, exists := prevByID[n.ID]
		if !exists ||
			prev.APIKey != n.APIKey ||
			prev.BaseURL != n.BaseURL ||
			prev.WireProtocol != n.WireProtocol ||
			prev.Enabled != n.Enabled ||
			prev.ProviderID != n.ProviderID {
			s.health.ClearProfile(n.ID)
		}
	}
	for oldID := range prevByID {
		if !nextIDs[oldID] {
			s.health.ClearProfile(oldID)
		}
	}
}

func (s *Server) promoteActiveProfileOnFailover(from, to *byok.ProfileSpec, reason, modelUsed string) {
	if to == nil {
		return
	}
	nowMs := time.Now().UnixMilli()

	s.aiWriteMu.Lock()
	cfg := s.GetAIConfig()
	cfg["activeProfileId"] = to.ID
	if multi, _ := cfg["multiProviderMode"].(bool); !multi {
		cfg["activeProvider"] = to.ProviderID
	}
	byok.SyncLegacyProvidersFromProfiles(cfg)
	_ = s.applyAndPersistAIConfigLocked(byok.MigrateAndNormalizeConfig(cfg), nil)
	s.aiWriteMu.Unlock()

	fromID := ""
	fromName := ""
	if from != nil {
		fromID = from.ID
		fromName = from.Name
	}
	ev := byok.SwitchEvent{
		TimestampMs: nowMs,
		FromID:      fromID,
		FromName:    fromName,
		ToID:        to.ID,
		ToName:      to.Name,
		Reason:      reason,
		ModelUsed:   modelUsed,
	}
	s.health.RecordSwitchEvent(ev)
	s.logs.Append("byok", "INFO", fmt.Sprintf("Auto-failover switched active profile: %s -> %s (%s)", fromName, to.Name, reason))

	if s.events != nil {
		s.events.Publish(contracts.BridgeEvent{
			Callback: "__onAgAiProfileSwitched",
			Args: []any{
				map[string]any{
					"timestampMs": ev.TimestampMs,
					"fromId":      ev.FromID,
					"fromName":    ev.FromName,
					"toId":        ev.ToID,
					"toName":      ev.ToName,
					"reason":      ev.Reason,
					"modelUsed":   ev.ModelUsed,
				},
			},
		})
	}
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneMap(tv)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = cloneValue(item)
		}
		return out
	case []string:
		out := make([]string, len(tv))
		copy(out, tv)
		return out
	case map[string]string:
		out := make(map[string]string, len(tv))
		for k, s := range tv {
			out[k] = s
		}
		return out
	default:
		return v
	}
}

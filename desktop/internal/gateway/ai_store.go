package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/contracts"
)

// snapshotStateForHybrid is passed to byok.HybridProxyServer as ServerOptions.GetState.
// It returns a fresh clone of the live AI config and, when ReloadConfig loaded a new
// slotMap from disk, returns that slotMap once (otherwise nil so HybridProxyServer keeps
// its own dynamically allocated placeholder slots).
func (s *Server) snapshotStateForHybrid() (map[string]any, map[string]int) {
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

// GetAIConfig returns a defensive clone of the active normalized v2 AI config.
func (s *Server) GetAIConfig() map[string]any {
	s.aiMu.RLock()
	defer s.aiMu.RUnlock()
	return cloneMap(s.aiConfig)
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
	defer s.aiWriteMu.Unlock()

	merged := byok.MigrateAndNormalizeConfig(incoming)
	if err := s.applyAndPersistAIConfigLocked(merged, nil); err != nil {
		return false, err
	}
	return true, nil
}

// ReloadConfig reloads BYOK config + slotMap from disk (if configured) and
// refreshes the embedded HybridProxyServer immediately.
func (s *Server) ReloadConfig() error {
	s.aiWriteMu.Lock()
	defer s.aiWriteMu.Unlock()

	if s.aiConfigFilePath != "" {
		loaded, err := byok.LoadStoredState(s.aiConfigFilePath)
		if err != nil {
			return fmt.Errorf("reload BYOK config: %w", err)
		}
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
			s.aiMu.Unlock()
		}
	}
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
	for _, m := range models {
		mid := strings.TrimSpace(m.ModelID)
		if mid == "" {
			continue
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
			"supportsImages":   false,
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
			"enabled":            true,
			"managedLocalLlm":    true,
			"compactLocalPrompt": true,
			"maxLocalTools":      24,
			"models":             modelsArr,
		}
		newProfiles = append(newProfiles, localProfile)

		cfg["enabled"] = true
		if hasOtherUsable {
			cfg["multiProviderMode"] = true
		} else {
			cfg["activeProfileId"] = LocalHFProfileID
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
	return s.applyAndPersistAIConfigLocked(merged, nil)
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
	b, err := json.Marshal(src)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

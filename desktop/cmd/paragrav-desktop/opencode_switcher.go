package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/localai"
	"paragrav-desktop/internal/opencode"
)

type engineCore interface {
	Stop() error
	Start(ctx context.Context) error
	Status() contracts.CoreStatus
}

type openCodeEngineSwitcher struct {
	mu           sync.Mutex
	prefs        *config.PrefsStore
	coreSup      engineCore
	ocSup        *opencode.Supervisor
	ocInstallDir string
	exeDir       string
	homeDir      string
	ocPort       int
	gwToken      string
	gwPort       int
	localPort    int
	syncConfig   func() string
	ctx          context.Context
	logger       func(string, ...any)
	onSupervisor func(*opencode.Supervisor)
}

func (s *openCodeEngineSwitcher) ActiveEngine() string {
	if s.prefs != nil {
		return s.prefs.Get().ActiveEngineOrDefault()
	}
	return "antigravity"
}

func (s *openCodeEngineSwitcher) EngineStatusJSON() string {
	s.mu.Lock()
	ocSup := s.ocSup
	coreSup := s.coreSup
	s.mu.Unlock()
	payload := map[string]any{
		"ok":           true,
		"activeEngine": s.ActiveEngine(),
		"isRunning":    ocSup != nil && ocSup.Port() > 0,
		"openCodePort": 0,
	}
	if ocSup != nil {
		payload["openCode"] = ocSup.Status()
		if ocSup.Port() > 0 {
			payload["openCodePort"] = ocSup.Port()
		}
	}
	if coreSup != nil {
		payload["core"] = coreSup.Status()
	}
	if s.prefs != nil {
		p := s.prefs.Get()
		payload["autoSyncByok"] = p.OpenCodeAutoSyncBYOKEnabled()
		payload["lastSyncAt"] = p.OpenCodeLastSyncAt
		ws := p.WorkspaceRoot
		if len(p.OpenCodeRecentWorkspaces) > 0 && strings.TrimSpace(p.OpenCodeRecentWorkspaces[0]) != "" {
			ws = p.OpenCodeRecentWorkspaces[0]
		}
		payload["activeWorkspace"] = ws
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func (s *openCodeEngineSwitcher) OpenCode() contracts.OpenCodeService {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ocSup == nil {
		return nil
	}
	return s.ocSup
}

func (s *openCodeEngineSwitcher) StopOpenCode() {
	s.mu.Lock()
	ocSup := s.ocSup
	s.mu.Unlock()
	if ocSup != nil {
		ocSup.Stop()
	}
}

func (s *openCodeEngineSwitcher) supervisorOptions(binPath string) opencode.SupervisorOptions {
	return opencode.SupervisorOptions{
		BinaryPath:   binPath,
		Port:         s.ocPort,
		HomeDir:      s.homeDir,
		GatewayToken: s.gwToken,
		GatewayPort:  s.gwPort,
		LocalAIPort:  s.localPort,
		ConfigSync: func() {
			if s.syncConfig != nil {
				s.syncConfig()
			}
		},
		Logger: s.logger,
	}
}

func (s *openCodeEngineSwitcher) SwitchEngine(engineID string) error {
	target := "antigravity"
	if strings.EqualFold(strings.TrimSpace(engineID), "opencode") {
		target = "opencode"
	}

	s.mu.Lock()
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	prevOC := s.ocSup
	coreSup := s.coreSup
	ocInstallDir := s.ocInstallDir
	exeDir := s.exeDir
	prefs := s.prefs
	prevEngine := "antigravity"
	savedBin := ""
	if prefs != nil {
		p := prefs.Get()
		prevEngine = p.ActiveEngineOrDefault()
		savedBin = p.OpenCodeBinaryPath
	}
	if target == "opencode" {
		if prevEngine == "opencode" && prevOC != nil && prevOC.Port() > 0 {
			s.mu.Unlock()
			return nil
		}
		binPath, found := opencode.DiscoverBinary(opencode.DownloaderOptions{
			InstallDir:  ocInstallDir,
			ExeDir:      exeDir,
			SavedBinary: savedBin,
		})
		if !found {
			s.mu.Unlock()
			return fmt.Errorf("OpenCode binary not installed; download or import opencode.exe first")
		}
		opts := s.supervisorOptions(binPath)
		ocSup := prevOC
		if ocSup == nil {
			ocSup = opencode.NewSupervisor(opts)
			s.ocSup = ocSup
		} else {
			ocSup.SetOptions(opts)
		}
		onSup := s.onSupervisor
		s.mu.Unlock()

		if onSup != nil {
			onSup(ocSup)
		}
		// Mutually exclusive: stop Antigravity core before starting OpenCode (without holding s.mu).
		if coreSup != nil {
			_ = coreSup.Stop()
		}
		if err := ocSup.Start(ctx); err != nil {
			if prevEngine != "opencode" && coreSup != nil {
				if startErr := coreSup.Start(ctx); startErr != nil {
					s.logf("core restart after OpenCode start failure: %v", startErr)
				}
			}
			return err
		}
		if prefs != nil {
			if _, err := prefs.Update(func(p *config.DesktopPrefs) {
				p.ActiveEngine = "opencode"
				p.OpenCodeBinaryPath = binPath
			}); err != nil {
				s.logf("prefs update warning: %v", err)
			}
		}
		return nil
	}
	s.mu.Unlock()

	// Switch back to Antigravity without holding s.mu across blocking stop/start calls.
	if prevOC != nil {
		prevOC.Stop()
	}
	if coreSup != nil {
		if err := coreSup.Start(ctx); err != nil {
			return err
		}
	}
	if prefs != nil {
		if _, err := prefs.Update(func(p *config.DesktopPrefs) {
			p.ActiveEngine = "antigravity"
		}); err != nil {
			s.logf("prefs update warning: %v", err)
		}
	}
	return nil
}

func (s *openCodeEngineSwitcher) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger(format, args...)
	}
}

// Compile-time interface check.
var _ contracts.OpenCodeSwitcher = (*openCodeEngineSwitcher)(nil)

func loadDesktopByokModelEntries(byokFile string) []opencode.ModelEntry {
	raw, err := os.ReadFile(byokFile)
	if err != nil || len(raw) == 0 {
		return nil
	}
	type profile struct {
		ID               string            `json:"id"`
		Name             string            `json:"name"`
		ProviderID       string            `json:"providerId"`
		Enabled          *bool             `json:"enabled"`
		BaseURL          string            `json:"baseUrl"`
		APIKey           string            `json:"apiKey"`
		HasCustomHeaders bool              `json:"hasCustomHeaders"`
		CustomHeaders    map[string]string `json:"customHeaders"`
		WireProtocol     string            `json:"wireProtocol"`
		EnabledModelIDs  []string          `json:"enabledModelIds"`
		AllModelIDs      []string          `json:"allModelIds"`
		Models           []struct {
			ModelID string `json:"modelId"`
			ID      string `json:"id"`
			Enabled *bool  `json:"enabled"`
		} `json:"models"`
	}
	// Unwrap LocalStateEnvelope {"state": {...}} when present.
	var top map[string]any
	if json.Unmarshal(raw, &top) == nil && top != nil {
		if state, ok := top["state"].(map[string]any); ok && state != nil {
			if stateBytes, mErr := json.Marshal(state); mErr == nil {
				raw = stateBytes
			}
		}
	}
	var cfg struct {
		Enabled           *bool              `json:"enabled"`
		ActiveProfileID   string             `json:"activeProfileId"`
		ActiveProvider    string             `json:"activeProvider"`
		MultiProviderMode bool               `json:"multiProviderMode"`
		Profiles          []profile          `json:"profiles"`
		Providers         map[string]profile `json:"providers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil
	}
	if cfg.Enabled != nil && !*cfg.Enabled {
		return nil
	}
	collect := []profile{}
	seenProf := map[string]bool{}
	addCandidate := func(p profile) {
		if p.Enabled != nil && !*p.Enabled {
			return
		}
		usable := strings.TrimSpace(p.APIKey) != "" || p.HasCustomHeaders || len(p.CustomHeaders) > 0
		if !usable && (p.ProviderID == "custom" || p.ProviderID == "custom_anthropic") && strings.TrimSpace(p.BaseURL) != "" {
			usable = true
		}
		if !usable {
			return
		}
		pid := strings.TrimSpace(p.ID)
		if pid == "" {
			pid = strings.TrimSpace(p.ProviderID)
		}
		if pid == "" {
			return
		}
		p.ID = pid
		if seenProf[pid] {
			return
		}
		seenProf[pid] = true
		collect = append(collect, p)
	}
	for _, p := range cfg.Profiles {
		addCandidate(p)
	}
	for _, p := range cfg.Providers {
		addCandidate(p)
	}
	if len(collect) == 0 {
		return nil
	}

	modelIDsFor := func(p profile) []string {
		ids := []string{}
		seen := map[string]bool{}
		add := func(id string) {
			id = strings.TrimSpace(id)
			if id == "" || strings.Contains(id, "::effort=") || seen[id] {
				return
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if len(p.EnabledModelIDs) > 0 {
			for _, mid := range p.EnabledModelIDs {
				add(mid)
			}
		} else if len(p.AllModelIDs) > 0 {
			for _, mid := range p.AllModelIDs {
				add(mid)
			}
		} else if len(p.Models) > 0 {
			for _, m := range p.Models {
				if m.Enabled != nil && !*m.Enabled {
					continue
				}
				mid := m.ModelID
				if mid == "" {
					mid = m.ID
				}
				add(mid)
			}
		}
		return ids
	}
	labelFor := func(p profile) string {
		lbl := strings.TrimSpace(p.Name)
		if lbl == "" {
			lbl = strings.TrimSpace(p.ProviderID)
		}
		return lbl
	}

	out := []opencode.ModelEntry{}
	seenOut := map[string]bool{}
	appendEntry := func(e opencode.ModelEntry) {
		if e.ID == "" || seenOut[e.ID] {
			return
		}
		seenOut[e.ID] = true
		out = append(out, e)
	}

	appendEntry(opencode.ModelEntry{ID: "gemini-pro-orchestrator-hybrid", Name: "Hybrid Orchestrator"})

	multiMode := cfg.MultiProviderMode || strings.EqualFold(strings.TrimSpace(cfg.ActiveProvider), "multi")
	activeID := strings.TrimSpace(cfg.ActiveProfileID)
	if multiMode || activeID == "auto" {
		for _, p := range collect {
			lbl := labelFor(p)
			for _, mid := range modelIDsFor(p) {
				key := p.ID + "::" + mid
				appendEntry(opencode.ModelEntry{ID: key, Name: lbl + ": " + mid})
			}
		}
		return out
	}

	activeProf := collect[0]
	if activeID != "" {
		for _, p := range collect {
			if p.ID == activeID {
				activeProf = p
				break
			}
		}
	}
	lbl := labelFor(activeProf)
	for _, mid := range modelIDsFor(activeProf) {
		appendEntry(opencode.ModelEntry{ID: mid, Name: mid + " (" + lbl + ")"})
	}
	return out
}

func loadDesktopLocalModelEntries(svc *localai.Service) []opencode.ModelEntry {
	if svc == nil || svc.Store() == nil {
		return nil
	}
	recs := svc.Store().ListValidModels(0)
	if len(recs) == 0 {
		return nil
	}
	out := make([]opencode.ModelEntry, 0, len(recs))
	for _, r := range recs {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(r.DisplayName)
		if name == "" {
			name = id
		}
		out = append(out, opencode.ModelEntry{ID: id, Name: name})
	}
	return out
}

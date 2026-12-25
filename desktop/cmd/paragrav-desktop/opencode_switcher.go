package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/core"
	"paragrav-desktop/internal/localai"
	"paragrav-desktop/internal/opencode"
)

type openCodeEngineSwitcher struct {
	mu           sync.Mutex
	prefs        *config.PrefsStore
	coreSup      *core.Supervisor
	ocSup        *opencode.Supervisor
	ocInstallDir string
	exeDir       string
	ocPort       int
	gwToken      string
	gwPort       int
	localPort    int
	syncConfig   func() string
	ctx          context.Context
	logger       func(string, ...any)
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
	}
	if ocSup != nil {
		payload["openCode"] = ocSup.Status()
	}
	if coreSup != nil {
		payload["core"] = coreSup.Status()
	}
	if s.prefs != nil {
		p := s.prefs.Get()
		payload["autoSyncByok"] = p.OpenCodeAutoSyncBYOKEnabled()
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func (s *openCodeEngineSwitcher) SwitchEngine(engineID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	target := "antigravity"
	if strings.EqualFold(strings.TrimSpace(engineID), "opencode") {
		target = "opencode"
	}
	if target == "opencode" {
		if prefs := s.prefs.Get(); prefs.ActiveEngineOrDefault() == "opencode" && s.ocSup != nil && s.ocSup.Port() > 0 {
			return nil
		}
		binPath, found := opencode.DiscoverBinary(opencode.DownloaderOptions{
			InstallDir:  s.ocInstallDir,
			ExeDir:      s.exeDir,
			SavedBinary: s.prefs.Get().OpenCodeBinaryPath,
		})
		if !found {
			return fmt.Errorf("OpenCode binary not installed; download or import opencode.exe first")
		}
		// Mutually exclusive: stop Antigravity core before starting OpenCode.
		if s.coreSup != nil {
			_ = s.coreSup.Stop()
		}
		if _, err := s.prefs.Update(func(p *config.DesktopPrefs) {
			p.ActiveEngine = "opencode"
			p.OpenCodeBinaryPath = binPath
		}); err != nil {
			s.logf("prefs update warning: %v", err)
		}
		if s.ocSup == nil {
			s.ocSup = opencode.NewSupervisor(opencode.SupervisorOptions{
				BinaryPath:   binPath,
				Port:         s.ocPort,
				HomeDir:      filepath.Dir(filepath.Dir(filepath.Dir(s.ocInstallDir))),
				GatewayToken: s.gwToken,
				GatewayPort:  s.gwPort,
				LocalAIPort:  s.localPort,
				ConfigSync: func() {
					if s.syncConfig != nil {
						s.syncConfig()
					}
				},
				Logger: s.logger,
			})
		} else {
			s.ocSup.SetOptions(opencode.SupervisorOptions{
				BinaryPath:   binPath,
				Port:         s.ocPort,
				HomeDir:      filepath.Dir(filepath.Dir(filepath.Dir(s.ocInstallDir))),
				GatewayToken: s.gwToken,
				GatewayPort:  s.gwPort,
				LocalAIPort:  s.localPort,
				ConfigSync: func() {
					if s.syncConfig != nil {
						s.syncConfig()
					}
				},
				Logger: s.logger,
			})
		}
		return s.ocSup.Start(ctx)
	}

	// Switch back to Antigravity.
	if s.ocSup != nil {
		s.ocSup.Stop()
	}
	if _, err := s.prefs.Update(func(p *config.DesktopPrefs) {
		p.ActiveEngine = "antigravity"
	}); err != nil {
		s.logf("prefs update warning: %v", err)
	}
	if s.coreSup != nil {
		return s.coreSup.Start(ctx)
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
	var cfg struct {
		Profiles []struct {
			ID                string   `json:"id"`
			Name              string   `json:"name"`
			ProviderID        string   `json:"providerId"`
			Enabled           *bool    `json:"enabled"`
			WireProtocol      string   `json:"wireProtocol"`
			EnabledModelIDs   []string `json:"enabledModelIds"`
			AllModelIDs       []string `json:"allModelIds"`
		} `json:"profiles"`
		Providers []struct {
			ID                string   `json:"id"`
			Name              string   `json:"name"`
			ProviderID        string   `json:"providerId"`
			Enabled           *bool    `json:"enabled"`
			WireProtocol      string   `json:"wireProtocol"`
			EnabledModelIDs   []string `json:"enabledModelIds"`
			AllModelIDs       []string `json:"allModelIds"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil
	}
	out := []opencode.ModelEntry{}
	seen := map[string]bool{}
	addProfile := func(id, name, providerID, proto string, enabled *bool, enabledIDs, allIDs []string) {
		if enabled != nil && !*enabled {
			return
		}
		if proto != "" && proto != "openai" {
			return
		}
		if id == "" {
			id = providerID
		}
		label := name
		if label == "" {
			label = providerID
		}
		for _, mid := range append(append([]string{}, enabledIDs...), allIDs...) {
			mid = strings.TrimSpace(mid)
			if mid == "" || strings.Contains(mid, "::effort=") {
				continue
			}
			key := id + "::" + mid
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, opencode.ModelEntry{ID: key, Name: label + ": " + mid})
		}
	}
	for _, p := range cfg.Profiles {
		addProfile(p.ID, p.Name, p.ProviderID, p.WireProtocol, p.Enabled, p.EnabledModelIDs, p.AllModelIDs)
	}
	for _, p := range cfg.Providers {
		addProfile(p.ID, p.Name, p.ProviderID, p.WireProtocol, p.Enabled, p.EnabledModelIDs, p.AllModelIDs)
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

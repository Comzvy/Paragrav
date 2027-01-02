package opencode

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	ProviderBYOKID   = "paragrav-byok"
	ProviderLocalID  = "paragrav-local"
	GatewayTokenText = "{env:PARAGRAV_GATEWAY_TOKEN}"
)

var safeMCPIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ModelEntry describes one model exposed through an OpenAI-compatible provider.
type ModelEntry struct {
	ID               string   `json:"id"`
	Name             string   `json:"name,omitempty"`
	ContextLimit     int      `json:"contextLimit,omitempty"`
	OutputLimit      int      `json:"outputLimit,omitempty"`
	Reasoning        bool     `json:"reasoning,omitempty"`
	Vision           bool     `json:"vision,omitempty"`
	SupportedEfforts []string `json:"supportedEfforts,omitempty"`
}

// ConfigSyncOptions supplies runtime loopback URLs and discovered model lists.
type ConfigSyncOptions struct {
	ConfigFile  string
	GatewayPort int
	LocalAIPort int
	ByokModels  []ModelEntry
	LocalModels []ModelEntry
	MCPServers  map[string]any
}

// SyncFile non-destructively merges paragrav-byok and paragrav-local providers
// (and optional Paragrav MCP servers) into <HomeDir>/.config/opencode/opencode.json
// while preserving user keys.
func SyncFile(opts ConfigSyncOptions) (bool, error) {
	if opts.ConfigFile == "" {
		return false, nil
	}
	var existing map[string]any
	if raw, err := os.ReadFile(opts.ConfigFile); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &existing)
	}
	if existing == nil {
		existing = map[string]any{}
	}
	merged := MergeConfig(existing, opts.GatewayPort, opts.LocalAIPort, opts.ByokModels, opts.LocalModels)
	if len(opts.MCPServers) > 0 {
		MergeMCP(merged, opts.MCPServers)
	}
	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(opts.ConfigFile), 0o700); err != nil {
		return false, err
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(filepath.Dir(opts.ConfigFile), fmt.Sprintf(".%s.%s.tmp", filepath.Base(opts.ConfigFile), hex.EncodeToString(rnd[:])))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, opts.ConfigFile); err != nil {
		_ = os.Remove(opts.ConfigFile)
		if err2 := os.Rename(tmp, opts.ConfigFile); err2 != nil {
			_ = os.Remove(tmp)
			return false, err2
		}
	}
	return true, nil
}

// MergeConfig returns a non-destructive merged opencode.json map.
func MergeConfig(existing map[string]any, gatewayPort, localAIPort int, byokModels, localModels []ModelEntry) map[string]any {
	out := map[string]any{}
	for k, v := range existing {
		out[k] = v
	}
	if _, ok := out["$schema"]; !ok {
		out["$schema"] = "https://opencode.ai/config.json"
	}
	providers := map[string]any{}
	if rawProv, ok := out["provider"].(map[string]any); ok {
		for k, v := range rawProv {
			providers[k] = v
		}
	}
	if len(byokModels) > 0 {
		if gatewayPort <= 0 {
			gatewayPort = 45260
		}
		providers[ProviderBYOKID] = map[string]any{
			"npm":  "@ai-sdk/openai-compatible",
			"name": "Paragrav BYOK",
			"options": map[string]any{
				"baseURL": "http://127.0.0.1:" + itoa(gatewayPort) + "/v1",
				"apiKey":  GatewayTokenText,
			},
			"models": buildModelsMap(byokModels),
		}
	}
	if len(localModels) > 0 {
		// Route paragrav-local through the Gateway port when available so local requests
		// benefit from compaction, auto-start, and unified telemetry.
		localPort := gatewayPort
		localKey := GatewayTokenText
		if localPort <= 0 {
			localPort = localAIPort
			if localPort <= 0 {
				localPort = 45272
			}
			localKey = "local"
		}
		providers[ProviderLocalID] = map[string]any{
			"npm":  "@ai-sdk/openai-compatible",
			"name": "Paragrav Local AI",
			"options": map[string]any{
				"baseURL": "http://127.0.0.1:" + itoa(localPort) + "/v1",
				"apiKey":  localKey,
			},
			"models": buildModelsMap(localModels),
		}
	}
	out["provider"] = providers
	return out
}

// MergeMCP non-destructively translates Paragrav mcp_config.json mcpServers entries
// into OpenCode's mcp map, preserving existing OpenCode-only entries.
func MergeMCP(out map[string]any, mcpConfigServers map[string]any) {
	if out == nil || len(mcpConfigServers) == 0 {
		return
	}
	mcp := map[string]any{}
	if raw, ok := out["mcp"].(map[string]any); ok {
		for k, v := range raw {
			mcp[k] = v
		}
	}
	for name, rawEntry := range mcpConfigServers {
		if !safeMCPIDRe.MatchString(name) {
			continue
		}
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			continue
		}
		enabled := true
		if disabled, has := entry["disabled"]; has {
			if b, ok := disabled.(bool); ok {
				enabled = !b
			}
		}
		remoteURL := strings.TrimSpace(safeString(entry["serverUrl"]))
		if remoteURL == "" {
			remoteURL = strings.TrimSpace(safeString(entry["url"]))
		}
		if remoteURL != "" {
			if !isAllowedMCPURL(remoteURL) {
				continue
			}
			obj := map[string]any{
				"type":    "remote",
				"url":     remoteURL,
				"enabled": enabled,
			}
			if hdrs, ok := entry["headers"].(map[string]any); ok && len(hdrs) > 0 {
				obj["headers"] = cloneMap(hdrs)
			}
			mcp[name] = obj
			continue
		}
		cmd := strings.TrimSpace(safeString(entry["command"]))
		if cmd == "" {
			continue
		}
		cmdArr := []any{cmd}
		switch args := entry["args"].(type) {
		case []any:
			for _, a := range args {
				cmdArr = append(cmdArr, safeString(a))
			}
		case []string:
			for _, a := range args {
				cmdArr = append(cmdArr, a)
			}
		}
		obj := map[string]any{
			"type":    "local",
			"command": cmdArr,
			"enabled": enabled,
		}
		if env, ok := entry["env"].(map[string]any); ok && len(env) > 0 {
			obj["environment"] = cloneMap(env)
		}
		mcp[name] = obj
	}
	if len(mcp) > 0 {
		out["mcp"] = mcp
	}
}

// ExtractMCPServers reads mcpServers from Paragrav's mcp_config.json.
func ExtractMCPServers(mcpConfigFile string) (map[string]any, error) {
	if mcpConfigFile == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(mcpConfigFile)
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	servers, _ := root["mcpServers"].(map[string]any)
	return servers, nil
}

// ImportMCPFromOpenCode non-destructively imports OpenCode `mcp` entries into
// Paragrav mcp_config.json when the server ID is not already present.
func ImportMCPFromOpenCode(openCodeFile, mcpConfigFile string) (int, error) {
	if openCodeFile == "" || mcpConfigFile == "" {
		return 0, nil
	}
	rawOC, err := os.ReadFile(openCodeFile)
	if err != nil {
		return 0, nil
	}
	var ocRoot map[string]any
	if err := json.Unmarshal(rawOC, &ocRoot); err != nil {
		return 0, nil
	}
	ocMcp, _ := ocRoot["mcp"].(map[string]any)
	if len(ocMcp) == 0 {
		return 0, nil
	}

	root := map[string]any{}
	if rawMCP, err := os.ReadFile(mcpConfigFile); err == nil && len(rawMCP) > 0 {
		_ = json.Unmarshal(rawMCP, &root)
	}
	servers := map[string]any{}
	if existing, ok := root["mcpServers"].(map[string]any); ok {
		for k, v := range existing {
			servers[k] = v
		}
	}

	imported := 0
	for name, rawEntry := range ocMcp {
		if !safeMCPIDRe.MatchString(name) {
			continue
		}
		if _, exists := servers[name]; exists {
			continue
		}
		src, ok := rawEntry.(map[string]any)
		if !ok {
			continue
		}
		enabled := true
		if b, ok := src["enabled"].(bool); ok {
			enabled = b
		}
		typ := strings.ToLower(strings.TrimSpace(safeString(src["type"])))
		urlStr := strings.TrimSpace(safeString(src["url"]))
		if typ == "remote" || urlStr != "" {
			if urlStr == "" || !isAllowedMCPURL(urlStr) {
				continue
			}
			dst := map[string]any{"serverUrl": urlStr}
			if !enabled {
				dst["disabled"] = true
			}
			if hdrs, ok := src["headers"].(map[string]any); ok && len(hdrs) > 0 {
				dst["headers"] = cloneMap(hdrs)
			}
			servers[name] = dst
			imported++
			continue
		}
		exe, args := commandFromOpenCode(src["command"])
		if exe == "" {
			continue
		}
		dst := map[string]any{"command": exe}
		if len(args) > 0 {
			dst["args"] = args
		}
		if !enabled {
			dst["disabled"] = true
		}
		env, ok := src["environment"].(map[string]any)
		if !ok {
			env, _ = src["env"].(map[string]any)
		}
		if len(env) > 0 {
			dst["env"] = cloneMap(env)
		}
		servers[name] = dst
		imported++
	}
	if imported == 0 {
		return 0, nil
	}
	root["mcpServers"] = servers
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(mcpConfigFile), 0o700); err != nil {
		return 0, err
	}
	tmp := filepath.Join(filepath.Dir(mcpConfigFile), "."+filepath.Base(mcpConfigFile)+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, mcpConfigFile); err != nil {
		_ = os.Remove(mcpConfigFile)
		if err2 := os.Rename(tmp, mcpConfigFile); err2 != nil {
			_ = os.Remove(tmp)
			return 0, err2
		}
	}
	return imported, nil
}

func commandFromOpenCode(raw any) (string, []string) {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v), nil
	case []any:
		if len(v) == 0 {
			return "", nil
		}
		exe := strings.TrimSpace(safeString(v[0]))
		args := make([]string, 0, len(v)-1)
		for _, a := range v[1:] {
			args = append(args, safeString(a))
		}
		return exe, args
	case []string:
		if len(v) == 0 {
			return "", nil
		}
		return strings.TrimSpace(v[0]), append([]string{}, v[1:]...)
	default:
		return "", nil
	}
}

func isAllowedMCPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if scheme == "https" {
		return host != ""
	}
	if scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1") {
		return true
	}
	return false
}

func safeString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func buildModelsMap(models []ModelEntry) map[string]any {
	m := map[string]any{}
	for _, entry := range models {
		if entry.ID == "" {
			continue
		}
		name := entry.Name
		if name == "" {
			name = entry.ID
		}
		modelCfg := map[string]any{"name": name, "includeUsage": true}
		if entry.ContextLimit > 0 || entry.OutputLimit > 0 {
			lim := map[string]any{}
			if entry.ContextLimit > 0 {
				lim["context"] = entry.ContextLimit
			}
			if entry.OutputLimit > 0 {
				lim["output"] = entry.OutputLimit
			}
			modelCfg["limit"] = lim
		}
		if entry.Reasoning || len(entry.SupportedEfforts) > 0 {
			modelCfg["reasoning"] = entry.Reasoning
		}
		if entry.Vision {
			modelCfg["modalities"] = map[string]any{
				"input":  []string{"text", "image", "pdf"},
				"output": []string{"text"},
			}
		}
		m[entry.ID] = modelCfg
	}
	return m
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

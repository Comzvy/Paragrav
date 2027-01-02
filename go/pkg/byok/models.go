package byok

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	ib "agy/internal/byok"
)

const (
	maxModelsResponseBytes = 8 * 1024 * 1024
	defaultModelsTimeout   = 15 * time.Second
)

var modelsDiscoveryHTTPClient = &http.Client{
	Timeout:   defaultModelsTimeout,
	Transport: ib.NewSSRFGuardedTransport(nil, false, defaultModelsTimeout),
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return ib.CheckSSRFRedirect(r, via, 5, 0)
	},
}

// DiscoveredModel represents a model entry returned to the Paragrav AI Models UI.
type DiscoveredModel struct {
	ModelID          string   `json:"modelId"`
	DisplayName      string   `json:"displayName"`
	SupportsThinking bool     `json:"supportsThinking"`
	Enabled          bool     `json:"enabled"`
	MaxTokens        int      `json:"maxTokens"`
	MaxOutputTokens  int      `json:"maxOutputTokens"`
	DefaultEffort    string   `json:"defaultEffort,omitempty"`
	SupportedEfforts []string `json:"supportedEfforts"`
}

// FetchModelsResult matches the JSON payload expected by web/src/patches/ai_models_menu/.
type FetchModelsResult struct {
	OK               bool              `json:"ok"`
	Status           int               `json:"status,omitempty"`
	Error            string            `json:"error,omitempty"`
	VerifiedViaProbe bool              `json:"verifiedViaProbe,omitempty"`
	Models           []DiscoveredModel `json:"models,omitempty"`
}

func hasSuffixFold(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

func trimSuffixFold(s, suffix string) string {
	if hasSuffixFold(s, suffix) {
		return s[:len(s)-len(suffix)]
	}
	return s
}

func resolveModelsURLPath(p, proto string) string {
	p = strings.TrimRight(p, "/")
	switch proto {
	case "commandcode":
		if hasSuffixFold(p, "/provider/v1/models") {
			return p + "?view=client"
		}
		if hasSuffixFold(p, "/generate") {
			p = strings.TrimRight(trimSuffixFold(p, "/v1/generate"), "/")
			p = strings.TrimRight(trimSuffixFold(p, "/generate"), "/")
		}
		return p + "/provider/v1/models?view=client"
	case "genai":
		if hasSuffixFold(p, "/openai") {
			return p + "/models"
		}
		if hasSuffixFold(p, "/models") {
			return p
		}
		if hasSuffixFold(p, "/v1beta") || hasSuffixFold(p, "/v1") {
			return p + "/models"
		}
		return p + "/v1beta/models"
	case "anthropic":
		if hasSuffixFold(p, "/messages") {
			p = strings.TrimRight(trimSuffixFold(p, "/messages"), "/")
		}
		if hasSuffixFold(p, "/models") {
			return p
		}
		if hasSuffixFold(p, "/v1") {
			return p + "/models"
		}
		return p + "/v1/models"
	default:
		if hasSuffixFold(p, "/chat/completions") {
			p = strings.TrimRight(trimSuffixFold(p, "/chat/completions"), "/")
		}
		if hasSuffixFold(p, "/models") {
			return p
		}
		return p + "/models"
	}
}

// ResolveModelsEndpointURL resolves the GET models discovery URL for OpenAI,
// Anthropic, or Google GenAI wire protocols.
func ResolveModelsEndpointURL(rawBaseURL, providerID, wireProtocol string) (string, error) {
	clean := TrimTrailingSlashes(rawBaseURL)
	if clean == "" {
		return "", fmt.Errorf("base URL cannot be empty")
	}
	parsed, err := ValidateUpstreamURL(clean, 0)
	if err != nil {
		return "", err
	}
	proto := NormalizeWireProtocol(wireProtocol, providerID)
	if strings.EqualFold(providerID, "opencode") && (clean == OpenCodeAPIBaseURL || clean == "https://opencode.ai/zen/v1") {
		return OpenCodeModelsURL, nil
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		cloned := *parsed
		cloned.Fragment = ""
		cloned.RawPath = ""
		resolvedPath := resolveModelsURLPath(parsed.Path, proto)
		if u, uErr := url.Parse(resolvedPath); uErr == nil && u.RawQuery != "" {
			cloned.Path = u.Path
			cloned.RawQuery = u.RawQuery
		} else {
			cloned.Path = resolvedPath
		}
		return cloned.String(), nil
	}
	return resolveModelsURLPath(clean, proto), nil
}

// FetchModelsFromProvider queries an AI provider's models listing endpoint and
// normalizes the result for the Paragrav BYOK UI.
func FetchModelsFromProvider(
	ctx context.Context,
	providerID string,
	baseURL string,
	apiKey string,
	wireProtocol string,
) FetchModelsResult {
	cleanURL := TrimTrailingSlashes(baseURL)
	if cleanURL == "" {
		return FetchModelsResult{OK: false, Error: "Base URL cannot be empty"}
	}
	targetURL, err := ResolveModelsEndpointURL(cleanURL, providerID, wireProtocol)
	if err != nil {
		return FetchModelsResult{OK: false, Error: RedactSecrets(err.Error(), apiKey)}
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), defaultModelsTimeout)
		defer cancel()
	}

	proto := NormalizeWireProtocol(wireProtocol, providerID)
	cleanPath := cleanURL
	if u, uErr := url.Parse(cleanURL); uErr == nil && u != nil {
		cleanPath = strings.TrimRight(u.Path, "/")
	}
	isGenAI := proto == "genai" && !hasSuffixFold(cleanPath, "/openai")
	isAnthropic := proto == "anthropic" ||
		strings.EqualFold(providerID, "anthropic") ||
		strings.EqualFold(providerID, "custom_anthropic")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return FetchModelsResult{OK: false, Error: RedactSecrets(err.Error(), apiKey)}
	}
	req.Header.Set("Accept", "application/json")
	key := strings.TrimSpace(apiKey)
	if ib.IsOpenCodeHost(targetURL) && !isGenAI && !isAnthropic {
		// OpenCode's hosted gateway requires OpenCode client headers.
		ib.ApplyOpenCodeCompatHeaders(req.Header, key)
	} else if proto == "commandcode" {
		req.Header.Set("User-Agent", "cli")
		req.Header.Set("x-command-code-version", ib.CommandCodeCLIVersion)
		req.Header.Set("x-cli-environment", "production")
		req.Header.Set("x-cli-surface", "desktop")
		req.Header.Set("x-cli-surface-version", ib.CommandCodeSurfaceVersion)
	} else {
		req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
	}

	switch {
	case isGenAI:
		if key != "" {
			req.Header.Set("x-goog-api-key", key)
		}
	case isAnthropic:
		req.Header.Set("anthropic-version", "2023-06-01")
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
	default:
		if key != "" && !ib.IsOpenCodeHost(targetURL) {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}

	resp, err := modelsDiscoveryHTTPClient.Do(req)
	if err != nil {
		return FetchModelsResult{OK: false, Error: RedactSecrets(err.Error(), apiKey)}
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxModelsResponseBytes+1))
	if err != nil {
		return FetchModelsResult{OK: false, Status: resp.StatusCode, Error: RedactSecrets(err.Error(), apiKey)}
	}
	if len(bodyBytes) > maxModelsResponseBytes {
		return FetchModelsResult{OK: false, Status: resp.StatusCode, Error: "Provider models response exceeded 8 MiB limit"}
	}
	bodyText := strings.TrimSpace(string(bodyBytes))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := RedactSecrets(bodyText, apiKey)
		runes := []rune(preview)
		if len(runes) > 200 {
			preview = string(runes[:200]) + "..."
		}
		return FetchModelsResult{
			OK:     false,
			Status: resp.StatusCode,
			Error:  fmt.Sprintf("HTTP %d: %s", resp.StatusCode, preview),
		}
	}

	models := parseDiscoveredModelsWithOptions(bodyText, isAnthropic, ib.IsLoopbackBaseURL(cleanURL))
	return FetchModelsResult{
		OK:     true,
		Status: resp.StatusCode,
		Models: models,
	}
}

// TestProfileAndFetchModels fetches models for a profile and updates the
// AiProfileHealth tracker without clearing hard exhaustion unless verified.
func TestProfileAndFetchModels(
	ctx context.Context,
	health *AiProfileHealth,
	cfg map[string]any,
	profileID string,
	providerID string,
	baseURL string,
	apiKey string,
	wireProtocol string,
) FetchModelsResult {
	res := FetchModelsFromProvider(ctx, providerID, baseURL, apiKey, wireProtocol)
	pid := strings.TrimSpace(profileID)
	if health == nil || pid == "" {
		return res
	}
	nowMs := time.Now().UnixMilli()
	if res.OK {
		if res.VerifiedViaProbe {
			health.RecordSuccess(pid, nowMs)
		} else {
			health.ClearTransientIfNotExhausted(pid)
		}
		return res
	}
	if res.Status > 0 {
		cooldownSec := int64(DefaultCooldownSeconds)
		if cfg != nil {
			if raw, ok := cfg["failoverCooldownSeconds"]; ok {
				switch v := raw.(type) {
				case float64:
					if !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 30 {
						if v > 86400 {
							cooldownSec = 86400
						} else {
							cooldownSec = int64(v)
						}
					}
				case int:
					if v >= 30 {
						cooldownSec = int64(v)
					}
				case int64:
					if v >= 30 {
						cooldownSec = v
					}
				}
				if cooldownSec > 86400 {
					cooldownSec = 86400
				}
			}
		}
		decision := ClassifyHTTPFailure(res.Status, res.Error, "", cooldownSec*1000, nowMs, []string{apiKey})
		if decision.ShouldFailover {
			health.RecordFailure(pid, decision, nowMs)
		}
	}
	return res
}

// MarshalFetchModelsResult serializes a FetchModelsResult to compact JSON.
func MarshalFetchModelsResult(res FetchModelsResult) string {
	b, err := json.Marshal(res)
	if err != nil {
		return `{"ok":false,"error":"failed to serialize models result"}`
	}
	return string(b)
}

func isNonChatModel(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	if low == "" {
		return true
	}
	for _, needle := range []string{
		"embedding", "embed-", "text-embedding", "bge-", "rerank",
		"whisper", "tts-", "dall-e", "imagen", "veo-", "moderation",
		"audio-", "transcribe", "aqa", "bisheng",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func capPublishedMaxOutputTokens(outTok, inTok int) int {
	if outTok <= 0 {
		outTok = 16384
	}
	if inTok > 0 && outTok > inTok {
		outTok = inTok
	}
	return outTok
}

func defaultDiscoveredAnthropicMaxOutputTokens(modelID string) int {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if strings.Contains(m, "claude-3-5-haiku") || strings.Contains(m, "claude-3.5-haiku") {
		return 8192
	}
	if strings.Contains(m, "claude") {
		if strings.Contains(m, "sonnet-4") || strings.Contains(m, "opus-4") || strings.Contains(m, "claude-4") ||
			strings.Contains(m, "sonnet-5") || strings.Contains(m, "opus-5") || strings.Contains(m, "claude-5") ||
			strings.Contains(m, "fable") {
			return 64000
		}
	}
	return 16384
}

func parseDiscoveredModels(bodyText string, isAnthropic bool) []DiscoveredModel {
	return parseDiscoveredModelsWithOptions(bodyText, isAnthropic, false)
}

func parseDiscoveredModelsWithOptions(bodyText string, isAnthropic bool, isLoopback bool) []DiscoveredModel {
	out := make([]DiscoveredModel, 0)
	if bodyText == "" {
		return out
	}

	if strings.HasPrefix(bodyText, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(bodyText), &arr); err == nil {
			return appendOpenAIOrAnthropicModels(out, arr, isAnthropic, isLoopback)
		}
		return out
	}

	var obj map[string]any
	if err := json.Unmarshal([]byte(bodyText), &obj); err != nil || obj == nil {
		return out
	}

	if rawModels, ok := obj["models"].([]any); ok {
		seen := make(map[string]bool, len(rawModels))
		for _, item := range rawModels {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name := firstNonEmptyString(m, "name", "id")
			name = strings.TrimPrefix(name, "models/")
			if name == "" || seen[name] || isNonChatModel(name) {
				continue
			}
			seen[name] = true
			if methods, ok := m["supportedGenerationMethods"].([]any); ok && len(methods) > 0 {
				supportsGen := false
				for _, rawMethod := range methods {
					ms, _ := rawMethod.(string)
					if ms == "generateContent" || ms == "streamGenerateContent" {
						supportsGen = true
						break
					}
				}
				if !supportsGen {
					continue
				}
			}
			disp := firstNonEmptyString(m, "displayName", "display_name")
			if disp == "" {
				disp = name
			}
			thinking := boolField(m, "thinking") || IsReasoningModelID(name)
			inLimit := intField(m, 1048576, "inputTokenLimit", "context_length")
			outLimit := capPublishedMaxOutputTokens(intField(m, 65536, "outputTokenLimit", "max_output_tokens"), inLimit)
			explicitEfforts, explicitDisabled := extractDiscoveredModelEfforts(m)
			thinking = thinking && !explicitDisabled
			efforts := []string{}
			defEffort := ""
			if len(explicitEfforts) > 0 {
				efforts = explicitEfforts
				defEffort = PickDefaultEffort(efforts, extractDiscoveredDefaultEffort(m))
			} else if thinking && !isLoopback {
				nl := strings.ToLower(name)
				if strings.Contains(nl, "flash") || (strings.Contains(nl, "2.5") && !strings.Contains(nl, "pro")) {
					efforts = append(efforts, "none")
				}
				efforts = append(efforts, "low", "medium", "high")
				defEffort = "medium"
			}
			out = append(out, DiscoveredModel{
				ModelID:          name,
				DisplayName:      disp,
				SupportsThinking: thinking,
				Enabled:          true,
				MaxTokens:        inLimit,
				MaxOutputTokens:  outLimit,
				DefaultEffort:    defEffort,
				SupportedEfforts: efforts,
			})
		}
		return out
	}

	if rawData, ok := obj["data"].([]any); ok {
		return appendOpenAIOrAnthropicModels(out, rawData, isAnthropic, isLoopback)
	}
	return out
}

func appendOpenAIOrAnthropicModels(out []DiscoveredModel, rawArr []any, isAnthropic bool, isLoopback bool) []DiscoveredModel {
	seen := make(map[string]bool, len(rawArr))
	for _, item := range rawArr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := firstNonEmptyString(m, "id", "model", "name")
		if id == "" || seen[id] || isNonChatModel(id) {
			continue
		}
		if rawType, _ := m["type"].(string); isNonChatModelType(rawType) {
			continue
		}
		seen[id] = true
		disp := firstNonEmptyString(m, "display_name", "displayName", "name")
		if disp == "" {
			disp = id
		}
		defaultCtx := 128000
		if isAnthropic {
			defaultCtx = 200000
		}
		defaultOut := 32768
		if isAnthropic {
			defaultOut = defaultDiscoveredAnthropicMaxOutputTokens(id)
		}
		inLimit := intField(m, defaultCtx, "context_length", "context_window", "max_context_length", "maxTokens", "input_token_limit")
		outLimit := intField(m, defaultOut, "max_output_tokens", "maxOutputTokens", "max_completion_tokens", "output_token_limit")
		if topProv, ok := m["top_provider"].(map[string]any); ok {
			if tpCtx := intField(topProv, 0, "context_length"); tpCtx > 0 {
				inLimit = tpCtx
			}
			if tpOut := intField(topProv, 0, "max_completion_tokens"); tpOut > 0 {
				outLimit = tpOut
			}
		}
		// OpenCode-style model catalog: {"limit":{"context":...,"input":...,"output":...}}
		// and {"capabilities":{"reasoning":{"supported":true,"effort":[...]}}}.
		if limitObj, ok := m["limit"].(map[string]any); ok {
			if limCtx := intField(limitObj, 0, "context", "input"); limCtx > 0 {
				inLimit = limCtx
			}
			if limOut := intField(limitObj, 0, "output"); limOut > 0 {
				outLimit = limOut
			}
		}
		efforts, explicitDisabled := extractDiscoveredModelEfforts(m)
		if efforts == nil {
			efforts = []string{}
		}
		apiSupportsReasoning := hasAPISupportedReasoning(m, efforts)
		thinking := apiSupportsReasoning || (!explicitDisabled && IsReasoningModelID(id))
		if len(efforts) == 0 && thinking && !explicitDisabled && !isLoopback {
			if isAnthropic {
				if isClaudeAdaptiveModelID(id) {
					if MapEffortToAnthropicOutputEffort("xhigh", id) == "xhigh" {
						efforts = []string{"none", "low", "medium", "high", "xhigh", "max"}
					} else {
						efforts = []string{"none", "low", "medium", "high", "max"}
					}
				} else {
					efforts = []string{"none", "low", "medium", "high"}
				}
			} else {
				nl := strings.ToLower(strings.TrimSpace(id))
				if idx := strings.LastIndex(nl, "/"); idx >= 0 {
					nl = nl[idx+1:]
				}
				isKnownEffortFamily := IsReasoningModelID(id) ||
					strings.Contains(nl, "claude") ||
					strings.Contains(nl, "gemini-2.5") ||
					strings.Contains(nl, "gemini-3") ||
					strings.Contains(nl, "grok-3-mini") ||
					strings.Contains(nl, "grok-4")
				if isKnownEffortFamily {
					if !modelRejectsNoneFallback(nl) {
						efforts = []string{"none", "low", "medium", "high"}
					} else {
						efforts = []string{"low", "medium", "high"}
					}
				}
			}
		}
		defEffort := PickDefaultEffort(efforts, extractDiscoveredDefaultEffort(m))
		out = append(out, DiscoveredModel{
			ModelID:          id,
			DisplayName:      disp,
			SupportsThinking: thinking,
			Enabled:          true,
			MaxTokens:        inLimit,
			MaxOutputTokens:  capPublishedMaxOutputTokens(outLimit, inLimit),
			DefaultEffort:    defEffort,
			SupportedEfforts: efforts,
		})
	}
	return out
}

func isClaudeAdaptiveModelID(id string) bool {
	return ib.IsAnthropicAdaptiveThinkingModel(id)
}

func modelRejectsNoneFallback(basenameLower string) bool {
	if ib.IsAnthropicAdaptiveThinkingModel(basenameLower) {
		return false
	}
	if strings.Contains(basenameLower, "deepseek-reasoner") || strings.Contains(basenameLower, "deepseek-r1") {
		return true
	}
	if strings.Contains(basenameLower, "gemini-") && strings.Contains(basenameLower, "pro") {
		return true
	}
	for _, prefix := range []string{"o1", "o3", "o4", "gpt-5", "gpt-6"} {
		if basenameLower == prefix || strings.HasPrefix(basenameLower, prefix+"-") || strings.HasPrefix(basenameLower, prefix+".") {
			return true
		}
	}
	return false
}

func isNonChatModelType(rawType string) bool {
	switch strings.ToLower(strings.TrimSpace(rawType)) {
	case "", "chat", "language", "model":
		return false
	case "image", "video", "embedding", "speech", "transcription", "audio", "decision", "rerank":
		return true
	default:
		return false
	}
}

func hasOpenCodeReasoning(m map[string]any) bool {
	caps, ok := m["capabilities"].(map[string]any)
	if !ok {
		return false
	}
	switch r := caps["reasoning"].(type) {
	case bool:
		return r
	case map[string]any:
		if supported, ok := r["supported"].(bool); ok && !supported {
			return false
		}
		if _, has := r["supported"]; has {
			return true
		}
		return true
	}
	return false
}

func extractOpenCodeModelEfforts(m map[string]any) []string {
	caps, ok := m["capabilities"].(map[string]any)
	if !ok {
		return nil
	}
	r, ok := caps["reasoning"].(map[string]any)
	if !ok {
		return nil
	}
	raw, ok := r["effort"].([]any)
	if !ok {
		return nil
	}
	efforts := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			if t := strings.TrimSpace(s); t != "" {
				efforts = append(efforts, t)
			}
		}
	}
	return CanonicalizeEfforts(efforts)
}

// extractEffortListFromAny canonicalizes an effort list supplied either as
// plain strings ("high", "off", "extra_high") or as objects
// ({"id":"high"}, {"value":"low"}, {"level":"max"}, {"name":"medium"}).
func extractEffortListFromAny(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	raw := make([]string, 0, len(arr))
	for _, item := range arr {
		switch t := item.(type) {
		case string:
			if s := strings.TrimSpace(t); s != "" {
				raw = append(raw, s)
			}
		case map[string]any:
			for _, k := range []string{"id", "value", "level", "name"} {
				if s, ok := t[k].(string); ok && strings.TrimSpace(s) != "" {
					raw = append(raw, strings.TrimSpace(s))
					break
				}
			}
		}
	}
	return CanonicalizeEfforts(raw)
}

var discoveredEffortListKeys = []string{
	"supportedEfforts", "supported_efforts",
	"reasoningEfforts", "reasoning_efforts",
	"effortLevels", "effort_levels",
	"reasoningEffortLevels", "reasoning_effort_levels",
	"efforts", "effort",
}

var discoveredEffortLevelKeys = []string{"levels"}

// extractDiscoveredModelEfforts extracts explicit reasoning effort tiers from
// any provider /models schema variant (CommandCode "reasoningEfforts",
// OpenRouter/OpenAI "supportedEfforts", OpenCode "capabilities.reasoning.effort",
// and common snake_case aliases). explicitDisabled is true when the provider
// explicitly declares "no effort support" (null/empty effort list, or
// reasoning:false / reasoning.supported:false) so callers never fabricate a
// fallback tier set for such models.
func extractDiscoveredModelEfforts(m map[string]any) (efforts []string, explicitDisabled bool) {
	if m == nil {
		return nil, false
	}
	seenEmpty := false
	scan := func(obj map[string]any, keys []string) {
		if obj == nil {
			return
		}
		for _, k := range keys {
			v, has := obj[k]
			if !has {
				continue
			}
			if v == nil {
				seenEmpty = true
				continue
			}
			if lst := extractEffortListFromAny(v); len(lst) > 0 {
				if efforts == nil {
					efforts = lst
				}
			} else if arr, isArr := v.([]any); isArr && len(arr) == 0 {
				seenEmpty = true
			}
		}
	}
	scan(m, discoveredEffortListKeys)
	if caps, ok := m["capabilities"].(map[string]any); ok {
		scan(caps, discoveredEffortListKeys)
		if r, ok := caps["reasoning"].(map[string]any); ok {
			scan(r, append(append([]string{}, discoveredEffortListKeys...), discoveredEffortLevelKeys...))
		}
	}
	if r, ok := m["reasoning"].(map[string]any); ok {
		scan(r, append(append([]string{}, discoveredEffortListKeys...), discoveredEffortLevelKeys...))
	}
	if t, ok := m["thinking"].(map[string]any); ok {
		scan(t, append(append([]string{}, discoveredEffortListKeys...), discoveredEffortLevelKeys...))
	}
	if caps, ok := m["capabilities"].(map[string]any); ok {
		if b, ok := caps["reasoning"].(bool); ok && !b {
			explicitDisabled = true
		}
		if b, ok := caps["reasoning_text"].(bool); ok && !b {
			explicitDisabled = true
		}
		if r, ok := caps["reasoning"].(map[string]any); ok {
			if sup, ok := r["supported"].(bool); ok && !sup {
				explicitDisabled = true
			}
		}
	}
	if r, ok := m["reasoning"].(map[string]any); ok {
		if sup, ok := r["supported"].(bool); ok && !sup {
			explicitDisabled = true
		}
	}
	if len(efforts) == 0 && seenEmpty && hasAnyEffortListKey(m) {
		explicitDisabled = true
	}
	if len(efforts) > 0 {
		explicitDisabled = false
	}
	return efforts, explicitDisabled
}

func hasAnyEffortListKey(m map[string]any) bool {
	for _, k := range discoveredEffortListKeys {
		if _, has := m[k]; has {
			return true
		}
	}
	if caps, ok := m["capabilities"].(map[string]any); ok {
		for _, k := range discoveredEffortListKeys {
			if _, has := caps[k]; has {
				return true
			}
		}
		if r, ok := caps["reasoning"].(map[string]any); ok {
			for _, k := range discoveredEffortListKeys {
				if _, has := r[k]; has {
					return true
				}
			}
		}
	}
	if r, ok := m["reasoning"].(map[string]any); ok {
		for _, k := range discoveredEffortListKeys {
			if _, has := r[k]; has {
				return true
			}
		}
	}
	if t, ok := m["thinking"].(map[string]any); ok {
		for _, k := range discoveredEffortListKeys {
			if _, has := t[k]; has {
				return true
			}
		}
	}
	return false
}

// extractDiscoveredDefaultEffort reads the provider-declared default effort
// tier across all supported schema locations.
func extractDiscoveredDefaultEffort(m map[string]any) string {
	if m == nil {
		return ""
	}
	keys := []string{"defaultEffort", "default_effort", "defaultReasoningEffort", "default_reasoning_effort", "default"}
	scan := func(obj map[string]any) string {
		if obj == nil {
			return ""
		}
		for _, k := range keys {
			if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		return ""
	}
	if d := scan(m); d != "" {
		return d
	}
	if caps, ok := m["capabilities"].(map[string]any); ok {
		if d := scan(caps); d != "" {
			return d
		}
		if r, ok := caps["reasoning"].(map[string]any); ok {
			if d := scan(r); d != "" {
				return d
			}
		}
	}
	if r, ok := m["reasoning"].(map[string]any); ok {
		if d := scan(r); d != "" {
			return d
		}
	}
	if t, ok := m["thinking"].(map[string]any); ok {
		if d := scan(t); d != "" {
			return d
		}
	}
	return ""
}

// hasAPISupportedReasoning reports whether the catalog entry itself declares
// reasoning support (independent of the model-ID heuristic).
func hasAPISupportedReasoning(m map[string]any, efforts []string) bool {
	for _, e := range efforts {
		if e != "none" {
			return true
		}
	}
	if boolField(m, "supportsThinking") || boolField(m, "thinking") {
		return true
	}
	if hasOpenCodeReasoning(m) {
		return true
	}
	if caps, ok := m["capabilities"].(map[string]any); ok {
		if boolField(caps, "reasoning_text") || boolField(caps, "reasoning") {
			return true
		}
	}
	if r, ok := m["reasoning"].(map[string]any); ok {
		if boolField(r, "mandatory") || boolField(r, "supported") {
			return true
		}
	}
	if params, ok := m["supported_parameters"].([]any); ok {
		for _, p := range params {
			if s, ok := p.(string); ok {
				low := strings.ToLower(strings.TrimSpace(s))
				if low == "reasoning" || low == "reasoning_effort" {
					return true
				}
			}
		}
	}
	return false
}

// EnsureConfigCapabilitiesSynced backfills supportedEfforts/defaultEffort (and
// thinking/context metadata) onto an existing saved BYOK config from each
// profile's provider /models catalog, stamping capabilitiesSchemaVersion.
// It is a no-op for managed/local profiles and for providers already synced
// (tracked via syncedKeys, keyed "baseUrl|providerId|wireProtocol"). Returns
// true when cfg was mutated.
func EnsureConfigCapabilitiesSynced(ctx context.Context, cfg map[string]any, syncedKeys map[string]bool) bool {
	if cfg == nil {
		return false
	}
	profilesRaw, ok := cfg["profiles"].([]any)
	if !ok || len(profilesRaw) == 0 {
		return false
	}
	if syncedKeys == nil {
		syncedKeys = map[string]bool{}
	}
	changed := false
	for _, rawProf := range profilesRaw {
		prof, ok := rawProf.(map[string]any)
		if !ok {
			continue
		}
		spec := ProfileSpec{
			ID:           firstNonEmptyString(prof, "id"),
			ProviderID:   strings.TrimSpace(asString(prof["providerId"])),
			BaseURL:      strings.TrimSpace(asString(prof["baseUrl"])),
			WireProtocol: strings.TrimSpace(asString(prof["wireProtocol"])),
			RawJSON:      prof,
		}
		if spec.ProviderID == "" {
			spec.ProviderID = "custom"
		}
		if spec.WireProtocol == "" {
			spec.WireProtocol = NormalizeWireProtocol("", spec.ProviderID)
		}
		// Local LLM servers never receive synthetic efforts.
		if ib.IsManagedLocalProfile(&spec) || ib.IsLocalProfile(&spec) {
			continue
		}
		key := TrimTrailingSlashes(spec.BaseURL) + "|" + spec.ProviderID + "|" + spec.WireProtocol
		if syncedKeys[key] {
			continue
		}
		modelsRaw, ok := prof["models"].([]any)
		if !ok || len(modelsRaw) == 0 {
			syncedKeys[key] = true
			continue
		}
		schemaVer := 0
		if n, ok2 := asInt(prof["capabilitiesSchemaVersion"]); ok2 {
			schemaVer = n
		}
		needsSync := false
		for _, rawM := range modelsRaw {
			mm, ok3 := rawM.(map[string]any)
			if !ok3 {
				continue
			}
			if enabled, has := mm["enabled"].(bool); has && !enabled {
				continue
			}
			if _, hasEfforts := mm["supportedEfforts"]; !hasEfforts {
				needsSync = true
				break
			}
			if schemaVer < ib.CapabilitiesSchemaVersion {
				if strings.EqualFold(spec.ProviderID, "commandcode") {
					needsSync = true
					break
				}
				if asBool(mm["supportsThinking"], false) {
					if arr, ok4 := mm["supportedEfforts"].([]any); !ok4 || len(arr) == 0 {
						needsSync = true
						break
					}
				}
			}
		}
		if !needsSync {
			continue
		}
		syncCtx := ctx
		var cancel context.CancelFunc
		if syncCtx == nil {
			syncCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		}
		res := FetchModelsFromProvider(syncCtx, spec.ProviderID, spec.BaseURL, strings.TrimSpace(asString(prof["apiKey"])), spec.WireProtocol)
		if cancel != nil {
			cancel()
		}
		if !res.OK || len(res.Models) == 0 {
			// Retry on a later catalog refresh instead of permanently skipping.
			continue
		}
		byID := make(map[string]DiscoveredModel, len(res.Models))
		for _, dm := range res.Models {
			byID[strings.ToLower(strings.TrimSpace(dm.ModelID))] = dm
		}
		for _, rawM := range modelsRaw {
			mm, ok3 := rawM.(map[string]any)
			if !ok3 {
				continue
			}
			mid := strings.TrimSpace(asString(mm["modelId"]))
			if mid == "" {
				continue
			}
			dm, found := byID[strings.ToLower(mid)]
			if !found {
				continue
			}
			// Preserve the user's enabled flag and display name.
			efforts := dm.SupportedEfforts
			if efforts == nil {
				efforts = []string{}
			}
			anyEfforts := make([]any, len(efforts))
			for i, e := range efforts {
				anyEfforts[i] = e
			}
			if cur, ok4 := mm["supportedEfforts"].([]any); !ok4 || len(cur) != len(anyEfforts) || !anyEffortsEqual(cur, anyEfforts) {
				mm["supportedEfforts"] = anyEfforts
				changed = true
			}
			if dm.DefaultEffort != "" && asString(mm["defaultEffort"]) != dm.DefaultEffort {
				mm["defaultEffort"] = dm.DefaultEffort
				changed = true
			}
			if cur, ok4 := mm["supportedEfforts"].([]any); ok4 && len(cur) == 0 {
				if _, hasDef := mm["defaultEffort"]; hasDef {
					delete(mm, "defaultEffort")
					changed = true
				}
			}
			if b, has := mm["supportsThinking"].(bool); !has || b != dm.SupportsThinking {
				// Only raise to true automatically; never clobber an explicit user toggle to false
				// when discovery still reports thinking (user may have disabled it deliberately).
				if dm.SupportsThinking && !has {
					mm["supportsThinking"] = true
					changed = true
				} else if dm.SupportsThinking && !b && len(efforts) > 0 {
					mm["supportsThinking"] = true
					changed = true
				}
			}
			if dm.MaxTokens > 0 && asIntVal(mm["maxTokens"]) != dm.MaxTokens {
				mm["maxTokens"] = dm.MaxTokens
				changed = true
			}
			if dm.MaxOutputTokens > 0 && asIntVal(mm["maxOutputTokens"]) != dm.MaxOutputTokens {
				mm["maxOutputTokens"] = dm.MaxOutputTokens
				changed = true
			}
		}
		if schemaVer != ib.CapabilitiesSchemaVersion {
			prof["capabilitiesSchemaVersion"] = ib.CapabilitiesSchemaVersion
			changed = true
		}
		syncedKeys[key] = true
	}
	return changed
}

func anyEffortsEqual(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		as, aok := a[i].(string)
		bs, bok := b[i].(string)
		if !aok || !bok || as != bs {
			return false
		}
	}
	return true
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asBool(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return int(n), true
		}
	case float32:
		return int(n), true
	case int:
		return n, true
	case int64:
		if n >= math.MinInt && n <= math.MaxInt {
			return int(n), true
		}
	case uint64:
		if n <= uint64(math.MaxInt) {
			return int(n), true
		}
	case uint:
		if uint64(n) <= uint64(math.MaxInt) {
			return int(n), true
		}
	case json.Number:
		if iv, err := n.Int64(); err == nil {
			return int(iv), true
		}
	}
	return 0, false
}

func asIntVal(v any) int {
	n, _ := asInt(v)
	return n
}

func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

func intField(m map[string]any, fallback int, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 && v < float64(math.MaxInt) {
				return int(v)
			}
		case int:
			if v > 0 {
				return v
			}
		case int64:
			if v > 0 && v <= math.MaxInt {
				return int(v)
			}
		}
	}
	return fallback
}

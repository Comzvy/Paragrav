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
		// OpenCode's hosted gateway requires OpenCode client headers, and accepts
		// the anonymous "public" key for its free-tier models.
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

	models := parseDiscoveredModels(bodyText, isAnthropic)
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
	if outTok > 32768 {
		outTok = 32768
	}
	return outTok
}

func parseDiscoveredModels(bodyText string, isAnthropic bool) []DiscoveredModel {
	out := make([]DiscoveredModel, 0)
	if bodyText == "" {
		return out
	}

	if strings.HasPrefix(bodyText, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(bodyText), &arr); err == nil {
			return appendOpenAIOrAnthropicModels(out, arr, isAnthropic)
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
			efforts := []string{}
			defEffort := ""
			if thinking {
				nl := strings.ToLower(name)
				if strings.Contains(nl, "2.5") || strings.Contains(nl, "3") || strings.Contains(nl, "flash") {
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
		return appendOpenAIOrAnthropicModels(out, rawData, isAnthropic)
	}
	return out
}

func appendOpenAIOrAnthropicModels(out []DiscoveredModel, rawArr []any, isAnthropic bool) []DiscoveredModel {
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
		inLimit := intField(m, defaultCtx, "context_length", "context_window", "max_context_length", "maxTokens", "input_token_limit")
		outLimit := intField(m, 16384, "max_output_tokens", "maxOutputTokens", "max_completion_tokens")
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
		efforts := ExtractCanonicalEfforts(m)
		if efforts == nil {
			efforts = extractOpenCodeModelEfforts(m)
		}
		if efforts == nil {
			efforts = []string{}
		}
		thinking := boolField(m, "supportsThinking") || len(efforts) > 0 || IsReasoningModelID(id) || hasOpenCodeReasoning(m)
		out = append(out, DiscoveredModel{
			ModelID:          id,
			DisplayName:      disp,
			SupportsThinking: thinking,
			Enabled:          true,
			MaxTokens:        inLimit,
			MaxOutputTokens:  capPublishedMaxOutputTokens(outLimit, inLimit),
			SupportedEfforts: efforts,
		})
	}
	return out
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
		if supported, ok := r["supported"].(bool); ok {
			return supported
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

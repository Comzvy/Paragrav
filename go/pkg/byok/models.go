package byok

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	maxModelsResponseBytes = 8 * 1024 * 1024
	defaultModelsTimeout   = 15 * time.Second
)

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

// ResolveModelsEndpointURL resolves the GET models discovery URL for OpenAI,
// Anthropic, or Google GenAI wire protocols.
func ResolveModelsEndpointURL(rawBaseURL, providerID, wireProtocol string) (string, error) {
	clean := TrimTrailingSlashes(rawBaseURL)
	if clean == "" {
		return "", fmt.Errorf("base URL cannot be empty")
	}
	if _, err := ValidateUpstreamURL(clean, 0); err != nil {
		return "", err
	}
	proto := NormalizeWireProtocol(wireProtocol, providerID)
	lower := strings.ToLower(clean)

	switch proto {
	case "genai":
		if strings.HasSuffix(lower, "/openai") {
			return clean + "/models", nil
		}
		if strings.HasSuffix(lower, "/models") {
			return clean, nil
		}
		if strings.HasSuffix(lower, "/v1beta") || strings.HasSuffix(lower, "/v1") {
			return clean + "/models", nil
		}
		return clean + "/v1beta/models", nil
	case "anthropic":
		if strings.HasSuffix(lower, "/messages") {
			clean = TrimTrailingSlashes(clean[:len(clean)-len("/messages")])
			lower = strings.ToLower(clean)
		}
		if strings.HasSuffix(lower, "/models") {
			return clean, nil
		}
		if strings.HasSuffix(lower, "/v1") {
			return clean + "/models", nil
		}
		return clean + "/v1/models", nil
	default:
		if strings.HasSuffix(lower, "/chat/completions") {
			clean = TrimTrailingSlashes(clean[:len(clean)-len("/chat/completions")])
			lower = strings.ToLower(clean)
		}
		if strings.HasSuffix(lower, "/models") {
			return clean, nil
		}
		return clean + "/models", nil
	}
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
	isGenAI := proto == "genai" && !strings.HasSuffix(strings.ToLower(cleanURL), "/openai")
	isAnthropic := proto == "anthropic" ||
		strings.EqualFold(providerID, "anthropic") ||
		strings.EqualFold(providerID, "custom_anthropic")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return FetchModelsResult{OK: false, Error: RedactSecrets(err.Error(), apiKey)}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")

	key := strings.TrimSpace(apiKey)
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
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}

	client := &http.Client{
		Timeout: defaultModelsTimeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if _, vErr := ValidateUpstreamURL(r.URL.String(), 0); vErr != nil {
				return vErr
			}
			return nil
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		return FetchModelsResult{OK: false, Error: RedactSecrets(err.Error(), apiKey)}
	}
	defer resp.Body.Close()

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
		if len(preview) > 200 {
			preview = preview[:200] + "..."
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
					if v >= 30 {
						cooldownSec = int64(v)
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
		for _, item := range rawModels {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name := firstNonEmptyString(m, "name", "id")
			name = strings.TrimPrefix(name, "models/")
			if name == "" || isNonChatModel(name) {
				continue
			}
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
		efforts := ExtractCanonicalEfforts(m)
		if efforts == nil {
			efforts = []string{}
		}
		thinking := boolField(m, "supportsThinking") || len(efforts) > 0 || IsReasoningModelID(id)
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
			if v > 0 {
				return int(v)
			}
		case int:
			if v > 0 {
				return v
			}
		case int64:
			if v > 0 {
				return int(v)
			}
		}
	}
	return fallback
}

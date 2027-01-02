package byok

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Schema, prefix, effort, and placeholder slot constants matching
// Android AiProfileStore.java / AiModelManager.java and desktop-byok-proxy.
const (
	CurrentSchemaVersion    = 2
	DefaultCooldownSeconds  = 300
	ByokModelPrefix         = "agy-byok::"
	AutoProfileID           = "auto"
	ByokEffortMarker        = "::effort="
	ByokPlaceholderStart    = 1500
	ByokPlaceholderMax      = 1650
	ByokOrchestratorSlot    = 1650
	ByokOrchestratorModelID = "gemini-pro-orchestrator-hybrid"
	ByokSetupError          = "No API key configured yet. Import your Android BYOK bundle (`agy-byok-proxy import <bundle.json>`) to enable Custom API Key models."
	ByokRemoteSetupError    = "No API key configured yet. Enable Remote BYOK from the Paragrav Android app (Remote Desktop -> BYOK -> Enable) so the proxy receives its config.json and API keys automatically."
	MaxJSONNestingDepth     = 16
	// CapabilitiesSchemaVersion is bumped whenever the discovery/static effort
	// metadata interpretation changes so saved profiles re-sync their
	// supportedEfforts automatically.
	CapabilitiesSchemaVersion = 2
)

// CanonicalEffortOrder defines the canonical ascending reasoning effort tiers.
var CanonicalEffortOrder = []string{
	"none",
	"minimal",
	"low",
	"medium",
	"high",
	"xhigh",
	"max",
}

// ProviderOrder defines the deterministic v1->v2 migration order across all 10 built-in providers.
var ProviderOrder = []string{
	"gemini",
	"openrouter",
	"openai",
	"chatgpt",
	"anthropic",
	"custom_anthropic",
	"deepseek",
	"groq",
	"xai",
	"mistral",
	"commandcode",
	"opencode",
	"custom",
}

// ProfileSpec is the normalized runtime view of a BYOK API profile.
type ProfileSpec struct {
	ID               string
	Name             string
	ProviderID       string
	APIKey           string
	BaseURL          string
	WireProtocol     string
	Enabled          bool
	Priority         int
	HasCustomHeaders bool
	EnabledModelIDs  []string
	AllModelIDs      []string
	ThinkingModelIDs []string
	RawJSON          map[string]any
}

func makeDefaultModel(modelID, displayName string, supportsThinking, enabled bool, maxTokens, maxOutputTokens int) map[string]any {
	return makeDefaultModelWithEfforts(modelID, displayName, supportsThinking, enabled, maxTokens, maxOutputTokens, nil, "")
}

func makeDefaultModelWithEfforts(modelID, displayName string, supportsThinking, enabled bool, maxTokens, maxOutputTokens int, efforts []string, defaultEffort string) map[string]any {
	m := map[string]any{
		"modelId":          modelID,
		"displayName":      displayName,
		"supportsThinking": supportsThinking,
		"enabled":          enabled,
		"maxTokens":        maxTokens,
		"maxOutputTokens":  maxOutputTokens,
	}
	if len(efforts) > 0 {
		anyEff := make([]any, len(efforts))
		for i, e := range efforts {
			anyEff[i] = e
		}
		m["supportedEfforts"] = anyEff
		if defaultEffort != "" {
			m["defaultEffort"] = defaultEffort
		}
	}
	return m
}

func makeDefaultProvider(name, description, baseURL, wireProtocol string, models []any) map[string]any {
	return map[string]any{
		"name":          name,
		"description":   description,
		"apiKey":        "",
		"baseUrl":       baseURL,
		"wireProtocol":  wireProtocol,
		"customHeaders": map[string]any{},
		"models":        models,
	}
}

// BuildDefaultConfig constructs a fresh schemaVersion=2 BYOK config with all 10 default providers.
func BuildDefaultConfig() map[string]any {
	return map[string]any{
		"schemaVersion":           CurrentSchemaVersion,
		"enabled":                 false,
		"activeProvider":          "gemini",
		"activeProfileId":         "",
		"autoFailover":            true,
		"failoverCooldownSeconds": DefaultCooldownSeconds,
		"multiProviderMode":       false,
		"profiles":                []any{},
		"providers": map[string]any{
			"gemini": makeDefaultProvider(
				"Google Gemini API",
				"Use an API Key from Google AI Studio (aistudio.google.com)",
				"https://generativelanguage.googleapis.com",
				"genai",
				[]any{
					makeDefaultModelWithEfforts("gemini-2.5-pro", "Gemini 2.5 Pro", true, true, 1048576, 65536, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("gemini-2.5-flash", "Gemini 2.5 Flash", true, true, 1048576, 65536, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("gemini-2.5-flash-lite-preview-06-17", "Gemini 2.5 Flash-Lite", true, true, 1048576, 65536, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModel("gemini-2.0-flash", "Gemini 2.0 Flash", false, true, 1048576, 8192),
				},
			),
			"openai": makeDefaultProvider(
				"OpenAI",
				"GPT-4.1, GPT-4o, o3, and o4-mini using your OpenAI API Key",
				"https://api.openai.com/v1",
				"openai",
				[]any{
					makeDefaultModel("gpt-4.1", "GPT-4.1", false, true, 1047576, 32768),
					makeDefaultModel("gpt-4.1-mini", "GPT-4.1 Mini", false, true, 1047576, 32768),
					makeDefaultModel("gpt-4o", "GPT-4o", false, true, 128000, 16384),
					makeDefaultModelWithEfforts("o4-mini", "OpenAI o4-mini (Reasoning)", true, true, 200000, 100000, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("o3", "OpenAI o3 (Reasoning)", true, true, 200000, 100000, []string{"low", "medium", "high"}, "medium"),
				},
			),
			"chatgpt": makeDefaultProvider(
				"ChatGPT Account",
				"Sign in with ChatGPT (OAuth 2.0 + PKCE plan usage) or OpenAI API Key",
				ChatGptAPIBaseURL,
				"openai_responses",
				ChatGptDefaultModels(),
			),
			"anthropic": makeDefaultProvider(
				"Anthropic Claude",
				"Claude 4.5 / 4 Sonnet, Opus 4 & Claude 3.7 via Anthropic Messages API (/v1/messages)",
				"https://api.anthropic.com/v1",
				"anthropic",
				[]any{
					makeDefaultModelWithEfforts("claude-sonnet-4-5-20250929", "Claude 4.5 Sonnet", true, true, 200000, 64000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("claude-sonnet-4-20250514", "Claude 4 Sonnet", true, true, 200000, 64000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("claude-opus-4-20250514", "Claude 4 Opus", true, true, 200000, 32000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("claude-3-7-sonnet-latest", "Claude 3.7 Sonnet", true, true, 200000, 64000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModel("claude-3-5-haiku-latest", "Claude 3.5 Haiku", false, true, 200000, 8192),
				},
			),
			"custom_anthropic": makeDefaultProvider(
				"Custom Anthropic Endpoint",
				"Any Anthropic Messages API (/v1/messages) compatible endpoint, proxy, or relay",
				"https://api.anthropic.com/v1",
				"anthropic",
				[]any{
					makeDefaultModelWithEfforts("claude-sonnet-4-5-20250929", "Claude 4.5 Sonnet (Custom)", true, true, 200000, 64000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("claude-sonnet-4-20250514", "Claude 4 Sonnet (Custom)", true, true, 200000, 64000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("claude-opus-4-20250514", "Claude 4 Opus (Custom)", true, true, 200000, 32000, []string{"none", "low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("claude-3-7-sonnet-latest", "Claude 3.7 Sonnet (Custom)", true, true, 200000, 64000, []string{"none", "low", "medium", "high"}, "medium"),
				},
			),
			"openrouter": makeDefaultProvider(
				"OpenRouter (All AI Models)",
				"Access hundreds of AI models (Claude, Gemini, GPT, DeepSeek, Llama, Qwen) with a single API Key",
				"https://openrouter.ai/api/v1",
				"openai",
				[]any{
					makeDefaultModelWithEfforts("anthropic/claude-sonnet-4", "Claude 4 Sonnet (OpenRouter)", true, true, 200000, 64000, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("anthropic/claude-3.7-sonnet", "Claude 3.7 Sonnet (OpenRouter)", true, true, 200000, 64000, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("google/gemini-2.5-pro-preview", "Gemini 2.5 Pro (OpenRouter)", true, true, 1048576, 65536, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("google/gemini-2.5-flash-preview", "Gemini 2.5 Flash (OpenRouter)", true, true, 1048576, 65536, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModel("openai/gpt-4.1", "GPT-4.1 (OpenRouter)", false, true, 1047576, 32768),
					makeDefaultModelWithEfforts("deepseek/deepseek-r1", "DeepSeek R1 (OpenRouter)", true, true, 128000, 32768, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModel("deepseek/deepseek-chat-v3-0324", "DeepSeek V3 (OpenRouter)", false, true, 128000, 32768),
					makeDefaultModelWithEfforts("qwen/qwq-32b", "Qwen QwQ 32B (OpenRouter)", true, true, 128000, 32768, []string{"low", "medium", "high"}, "medium"),
				},
			),
			"deepseek": makeDefaultProvider(
				"DeepSeek",
				"Official DeepSeek V3 (Chat) & DeepSeek R1 (Reasoner) API",
				"https://api.deepseek.com/v1",
				"openai",
				[]any{
					makeDefaultModel("deepseek-chat", "DeepSeek V3 (Chat)", false, true, 128000, 32768),
					makeDefaultModelWithEfforts("deepseek-reasoner", "DeepSeek R1 (Reasoner)", true, true, 128000, 65536, []string{"low", "medium", "high"}, "medium"),
				},
			),
			"groq": makeDefaultProvider(
				"Groq Cloud",
				"Ultra-fast LPU inference for Llama 3.3, DeepSeek R1 Distill, and Qwen QwQ",
				"https://api.groq.com/openai/v1",
				"openai",
				[]any{
					makeDefaultModel("llama-3.3-70b-versatile", "Llama 3.3 70B Versatile", false, true, 128000, 32768),
					makeDefaultModelWithEfforts("deepseek-r1-distill-llama-70b", "DeepSeek R1 Distill Llama 70B", true, true, 128000, 32768, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModelWithEfforts("qwen-qwq-32b", "Qwen QwQ 32B", true, true, 128000, 32768, []string{"low", "medium", "high"}, "medium"),
					makeDefaultModel("llama-3.1-8b-instant", "Llama 3.1 8B Instant", false, true, 128000, 8192),
				},
			),
			"xai": makeDefaultProvider(
				"xAI (Grok)",
				"Sign in with official xAI API key or OAuth 2.0 + PKCE (console.x.ai)",
				XaiAPIBaseURL,
				"openai",
				XaiDefaultModels(),
			),
			"mistral": makeDefaultProvider(
				"Mistral AI / Codestral",
				"Codestral & Mistral Large using your Mistral API Key",
				"https://api.mistral.ai/v1",
				"openai",
				[]any{
					makeDefaultModel("codestral-latest", "Codestral (Coding)", false, true, 256000, 32768),
					makeDefaultModel("mistral-large-latest", "Mistral Large", false, true, 128000, 32768),
				},
			),
			"commandcode": makeDefaultProvider(
				"CommandCode Account",
				"Sign in with your CommandCode account (commandcode.ai) to use included AI models",
				CommandCodeAPIBaseURL,
				"commandcode",
				[]any{
					makeDefaultModelWithEfforts("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash", true, true, 1048576, 32768, []string{"none", "low", "high", "max"}, "high"),
					makeDefaultModelWithEfforts("deepseek/deepseek-v4-pro", "DeepSeek V4 Pro", true, true, 1048576, 32768, []string{"none", "high", "max"}, "high"),
					makeDefaultModelWithEfforts("moonshotai/Kimi-K3.1-Pro", "Kimi K3.1 Pro", true, true, 1048576, 32768, []string{"low", "high", "max"}, "high"),
					makeDefaultModelWithEfforts("z-ai/glm-5.3-flash", "GLM-5.3 Flash", true, true, 1048576, 32768, []string{"low", "high", "max"}, "high"),
					makeDefaultModelWithEfforts("claude-sonnet-5-5", "Claude Sonnet 5.5", true, true, 1048576, 32768, []string{"low", "medium", "high", "xhigh", "max"}, "medium"),
					makeDefaultModelWithEfforts("gpt-6.2-sol", "GPT-6.2 Sol", true, true, 1048576, 32768, []string{"low", "medium", "high", "xhigh", "max"}, "medium"),
				},
			),
			"opencode": makeDefaultProvider(
				"OpenCode Account",
				"Sign in with an OpenCode Console API key (opencode.ai/console)",
				OpenCodeAPIBaseURL,
				"openai",
				OpenCodeDefaultModels(),
			),
			"custom": makeDefaultProvider(
				"Custom Endpoint / Local LLM",
				"Any OpenAI-, Anthropic-, or Gemini-compatible endpoint (Ollama, vLLM, LiteLLM, Together, Fireworks, etc.)",
				"http://127.0.0.1:11434/v1",
				"openai",
				[]any{
					makeDefaultModel("qwen2.5-coder:7b", "Qwen 2.5 Coder 7B (Local)", false, true, 128000, 8192),
				},
			),
		},
	}
}

// TrimTrailingSlashes trims whitespace and all trailing forward slashes.
func TrimTrailingSlashes(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	for strings.HasSuffix(s, "/") {
		s = s[:len(s)-1]
	}
	return s
}

// IsKeylessAllowed returns true for local/custom providers that may operate without an API key.
func IsKeylessAllowed(providerID string) bool {
	return providerID == "custom" || providerID == "custom_anthropic"
}

// NormalizeWireProtocol resolves protocol aliases ("google-genai", "gemini", "messages", etc.).
func NormalizeWireProtocol(rawProtocol, providerID string) string {
	p := strings.ToLower(strings.TrimSpace(rawProtocol))
	if p == "genai" || p == "gemini" || p == "google-genai" {
		return "genai"
	}
	if p == "anthropic" || p == "messages" {
		return "anthropic"
	}
	if p == "commandcode" || p == "command-code" {
		return "commandcode"
	}
	if p == "openai_responses" || p == "responses" {
		return "openai_responses"
	}
	if p == "openai" {
		return "openai"
	}
	pid := strings.ToLower(strings.TrimSpace(providerID))
	if pid == "commandcode" || pid == "command-code" {
		return "commandcode"
	}
	if pid == "chatgpt" {
		return "openai_responses"
	}
	if pid == "gemini" {
		return "genai"
	}
	if pid == "anthropic" || pid == "custom_anthropic" {
		return "anthropic"
	}
	return "openai"
}

// IsUsableProfile reports whether a profile is enabled and has credentials or keyless permission.
func IsUsableProfile(p *ProfileSpec) bool {
	if p == nil || !p.Enabled {
		return false
	}
	if len(p.APIKey) > 0 || p.HasCustomHeaders {
		return true
	}
	return IsKeylessAllowed(p.ProviderID) && len(p.BaseURL) > 0
}

// FilterUsableSpecs returns only the usable profiles from allSpecs.
func FilterUsableSpecs(allSpecs []ProfileSpec) []ProfileSpec {
	out := make([]ProfileSpec, 0, len(allSpecs))
	for i := range allSpecs {
		if IsUsableProfile(&allSpecs[i]) {
			out = append(out, allSpecs[i])
		}
	}
	return out
}

func hasShortOpenAIReasoningToken(lower string) bool {
	for start := 0; start < len(lower); {
		i := strings.Index(lower[start:], "o")
		if i < 0 {
			return false
		}
		pos := start + i
		prevOK := pos == 0 || !isAlphaNumByte(lower[pos-1])
		if prevOK && pos+1 < len(lower) {
			d := lower[pos+1]
			if (d == '1' || d == '3' || d == '4') && (pos+2 == len(lower) || !isAlphaNumByte(lower[pos+2])) {
				return true
			}
		}
		start = pos + 1
	}
	return false
}

func isAlphaNumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// IsReasoningModelID identifies reasoning/thinking models by ID heuristic.
func IsReasoningModelID(id string) bool {
	if id == "" {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(id))
	if strings.Contains(lower, "-non-reasoning") ||
		strings.Contains(lower, "non-reasoning") ||
		strings.Contains(lower, "qwen3-coder") ||
		strings.Contains(lower, "instruct") ||
		strings.Contains(lower, "chat-latest") ||
		strings.Contains(lower, "-image") ||
		strings.Contains(lower, "-audio") ||
		strings.Contains(lower, "-tts") {
		return false
	}
	return hasShortOpenAIReasoningToken(lower) ||
		strings.Contains(lower, "reasoner") ||
		strings.Contains(lower, "-r1") ||
		strings.Contains(lower, "/r1") ||
		strings.Contains(lower, "qwq") ||
		strings.Contains(lower, "thinking") ||
		strings.Contains(lower, "claude-3-7") ||
		strings.Contains(lower, "claude-sonnet-4") ||
		strings.Contains(lower, "claude-opus-4") ||
		strings.Contains(lower, "claude-haiku-4-5") ||
		strings.Contains(lower, "claude-haiku-4.5") ||
		strings.Contains(lower, "claude-4") ||
		strings.Contains(lower, "gemini-2.5") ||
		strings.Contains(lower, "gemini-3") ||
		strings.Contains(lower, "grok-3-mini") ||
		strings.Contains(lower, "gpt-5") ||
		strings.Contains(lower, "gpt-6") ||
		strings.Contains(lower, "claude-sonnet-5") ||
		strings.Contains(lower, "claude-opus-5") ||
		strings.Contains(lower, "claude-5") ||
		strings.Contains(lower, "claude-fable") ||
		strings.Contains(lower, "grok-4") ||
		strings.Contains(lower, "qwen3") ||
		strings.Contains(lower, "deepseek-v3.1") ||
		strings.Contains(lower, "deepseek-v3.2") ||
		strings.Contains(lower, "deepseek-v4") ||
		strings.Contains(lower, "kimi-k2.5") ||
		strings.Contains(lower, "kimi-k3") ||
		strings.Contains(lower, "glm-4.5") ||
		strings.Contains(lower, "glm-4.6") ||
		strings.Contains(lower, "glm-4.7") ||
		strings.Contains(lower, "glm-5") ||
		strings.Contains(lower, "minimax-m1") ||
		strings.Contains(lower, "minimax-m2") ||
		strings.Contains(lower, "magistral")
}

// DefaultEffortsForProtocol returns the mandatory reasoning-effort fallback tiers
// for a remote (non-loopback) wire protocol when the provider /models catalog
// exposes reasoning support but no explicit effort list.
func DefaultEffortsForProtocol(wireProtocol string) []string {
	switch strings.TrimSpace(strings.ToLower(wireProtocol)) {
	case "anthropic", "genai":
		return []string{"none", "low", "medium", "high"}
	default:
		return []string{"low", "medium", "high"}
	}
}

// NormalizeEffortValue maps user/API effort strings into canonical tiers.
func NormalizeEffortValue(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if s == "off" || s == "disabled" {
		return "none"
	}
	if s == "extra_high" || s == "extra high" || s == "extra-high" {
		return "xhigh"
	}
	for _, c := range CanonicalEffortOrder {
		if s == c {
			return s
		}
	}
	return ""
}

// CanonicalizeEfforts deduplicates and orders efforts by CanonicalEffortOrder.
func CanonicalizeEfforts(rawEfforts []string) []string {
	if len(rawEfforts) == 0 {
		return nil
	}
	present := make(map[string]bool, len(rawEfforts))
	for _, r := range rawEfforts {
		if norm := NormalizeEffortValue(r); norm != "" {
			present[norm] = true
		}
	}
	if len(present) == 0 {
		return nil
	}
	out := make([]string, 0, len(present))
	for _, c := range CanonicalEffortOrder {
		if present[c] {
			out = append(out, c)
		}
	}
	return out
}

// PickDefaultEffort picks the default effort tier from a canonicalized list.
func PickDefaultEffort(canonicalEfforts []string, apiDefault string) string {
	if len(canonicalEfforts) == 0 {
		return ""
	}
	normDef := NormalizeEffortValue(apiDefault)
	if normDef != "" && sliceContainsString(canonicalEfforts, normDef) {
		return normDef
	}
	if sliceContainsString(canonicalEfforts, "medium") {
		return "medium"
	}
	if sliceContainsString(canonicalEfforts, "high") {
		return "high"
	}
	for _, c := range canonicalEfforts {
		if c != "none" {
			return c
		}
	}
	return canonicalEfforts[0]
}

// FormatEffortDisplayName returns the human-readable UI suffix for an effort tier.
func FormatEffortDisplayName(effort string) string {
	switch NormalizeEffortValue(effort) {
	case "none":
		return "Off"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "Extra High"
	case "max":
		return "Max"
	default:
		return ""
	}
}

// ClampEffortForSupported clamps requestedEffort against a model's supportedEfforts.
// When hasSupported is false (model did not declare supportedEfforts), returns normalized requestedEffort.
// When hasSupported is true and supportedEfforts is empty, returns "".
func ClampEffortForSupported(requestedEffort string, supportedEfforts []string, hasSupported bool) string {
	normReq := NormalizeEffortValue(requestedEffort)
	if normReq == "" {
		return ""
	}
	if !hasSupported {
		return normReq
	}
	if len(supportedEfforts) == 0 {
		return ""
	}
	canonical := CanonicalizeEfforts(supportedEfforts)
	if len(canonical) == 0 {
		return ""
	}
	if sliceContainsString(canonical, normReq) {
		return normReq
	}
	reqIdx := effortIndex(normReq)
	if reqIdx < 0 {
		return PickDefaultEffort(canonical, "")
	}
	best := canonical[0]
	bestDist := math.MaxInt
	for _, cand := range canonical {
		candIdx := effortIndex(cand)
		dist := candIdx - reqIdx
		if dist < 0 {
			dist = -dist
		}
		if dist < bestDist {
			bestDist = dist
			best = cand
		}
	}
	return best
}

func effortIndex(norm string) int {
	for i, c := range CanonicalEffortOrder {
		if c == norm {
			return i
		}
	}
	return -1
}

// MakeByokModelKey builds `agy-byok::<profileId>::<rawModelId>[::effort=<tier>]`.
func MakeByokModelKey(profileID, rawModelID, effort string) string {
	pid := strings.TrimSpace(profileID)
	mid := strings.TrimSpace(rawModelID)
	base := ByokModelPrefix + pid + "::" + mid
	eff := NormalizeEffortValue(effort)
	if eff != "" {
		return base + ByokEffortMarker + eff
	}
	return base
}

func byokModelCostTier(modelID string) int {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	if m == "" {
		return 2
	}
	for _, cheap := range []string{"flash-lite", "nano", "haiku", "mini", "lite"} {
		if strings.Contains(m, cheap) {
			return 0
		}
	}
	for _, heavyAlways := range []string{"reasoner", "thinking", "-r1", "pro", "opus", "max"} {
		if strings.Contains(m, heavyAlways) {
			return 2
		}
	}
	for _, fast := range []string{"flash", "small", "fast"} {
		if strings.Contains(m, fast) {
			return 1
		}
	}
	return 2
}

func byokModelVendorPrefix(modelID string) string {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx > 0 {
		return m[:idx]
	}
	return ""
}

// PickCheaperTitleModel selects a cheaper, faster enabled model from the same profile
// for lightweight title-generation requests. Returns "" when no switch is warranted
// (local profiles, already-cheap models, or no cheaper enabled candidate).
func PickCheaperTitleModel(cand *ProfileSpec, currentModelID string) string {
	if cand == nil || IsLocalProfile(cand) {
		return ""
	}
	if byokModelCostTier(currentModelID) < 2 {
		return ""
	}
	curTrim := strings.TrimSpace(currentModelID)
	curVendor := byokModelVendorPrefix(curTrim)
	bestTier := 2
	bestSameVendor := false
	bestID := ""
	for _, mid := range cand.EnabledModelIDs {
		trimmed := strings.TrimSpace(mid)
		if trimmed == "" || trimmed == curTrim {
			continue
		}
		tier := byokModelCostTier(trimmed)
		if tier >= 2 {
			continue
		}
		sameVendor := curVendor != "" && byokModelVendorPrefix(trimmed) == curVendor
		if tier < bestTier || (tier == bestTier && sameVendor && !bestSameVendor) {
			bestTier = tier
			bestSameVendor = sameVendor
			bestID = trimmed
		}
	}
	return bestID
}

// ParseByokModelEffort extracts the normalized effort suffix from a BYOK model key, or "".
func ParseByokModelEffort(key string) string {
	if !strings.HasPrefix(key, ByokModelPrefix) {
		return ""
	}
	markerIdx := strings.LastIndex(key, ByokEffortMarker)
	if markerIdx < 0 {
		return ""
	}
	return NormalizeEffortValue(key[markerIdx+len(ByokEffortMarker):])
}

// StripEffortSuffix strips a trailing `::effort=<tier>` suffix from any model key
// (prefixed or bare). Only strips when the trailing segment normalizes to a valid
// canonical effort tier.
func StripEffortSuffix(modelKey string) (cleanKey string, effort string) {
	if modelKey == "" {
		return "", ""
	}
	markerIdx := strings.LastIndex(modelKey, ByokEffortMarker)
	if markerIdx < 0 {
		return modelKey, ""
	}
	effort = NormalizeEffortValue(modelKey[markerIdx+len(ByokEffortMarker):])
	if effort == "" {
		return modelKey, ""
	}
	return modelKey[:markerIdx], effort
}

// ParseByokModelKey parses `agy-byok::<profileId>::<rawModelId>[::effort=<tier>]`.
// Returns (profileId, rawModelId, ok).
func ParseByokModelKey(key string) (string, string, bool) {
	if !strings.HasPrefix(key, ByokModelPrefix) {
		return "", "", false
	}
	trimmed := key
	if markerIdx := strings.LastIndex(trimmed, ByokEffortMarker); markerIdx >= 0 {
		trimmed = trimmed[:markerIdx]
	}
	rest := trimmed[len(ByokModelPrefix):]
	sep := strings.Index(rest, "::")
	if sep <= 0 || sep+2 >= len(rest) {
		return "", "", false
	}
	pid := strings.TrimSpace(rest[:sep])
	mid := strings.TrimSpace(rest[sep+2:])
	if pid == "" || mid == "" {
		return "", "", false
	}
	return pid, mid, true
}

// IsDangerousPropKey returns true for prototype-pollution keys.
func IsDangerousPropKey(key string) bool {
	return key == "__proto__" || key == "constructor" || key == "prototype"
}

// SanitizeJSONTree recursively strips dangerous keys and enforces max nesting depth <= 16.
func SanitizeJSONTree(val any, depth int) (any, error) {
	if depth > MaxJSONNestingDepth {
		return nil, errors.New("Bundle nesting depth exceeded")
	}
	if val == nil {
		return nil, nil
	}
	switch typed := val.(type) {
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			clean, err := SanitizeJSONTree(item, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = clean
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			if IsDangerousPropKey(k) {
				continue
			}
			clean, err := SanitizeJSONTree(v, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = clean
		}
		return out, nil
	default:
		return val, nil
	}
}

func deepCloneJSONValue(val any) any {
	return deepCloneJSONValueRec(val, 0)
}

func deepCloneJSONValueRec(val any, depth int) any {
	if val == nil || depth > 128 {
		return nil
	}
	switch v := val.(type) {
	case bool, string,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return v
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			if IsDangerousPropKey(k) {
				continue
			}
			out[k] = deepCloneJSONValueRec(item, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = deepCloneJSONValueRec(item, depth+1)
		}
		return out
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	case map[string]int:
		out := make(map[string]int, len(v))
		for k, item := range v {
			if IsDangerousPropKey(k) {
				continue
			}
			out[k] = item
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(v))
		for k, item := range v {
			if IsDangerousPropKey(k) {
				continue
			}
			out[k] = item
		}
		return out
	default:
		raw, err := marshalJSONNoEscape(val)
		if err != nil {
			return nil
		}
		var out any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil
		}
		sanitized, err := SanitizeJSONTree(out, 0)
		if err != nil {
			return out
		}
		return sanitized
	}
}

func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	cloned, ok := deepCloneJSONValue(m).(map[string]any)
	if !ok || cloned == nil {
		return map[string]any{}
	}
	return cloned
}

func deepCloneSlice(s []any) []any {
	if s == nil {
		return []any{}
	}
	cloned, ok := deepCloneJSONValue(s).([]any)
	if !ok || cloned == nil {
		return []any{}
	}
	return cloned
}

// marshalJSONNoEscape marshals v without escaping HTML characters (<, >, &) to match JS JSON.stringify.
func marshalJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

// marshalJSONIndentNoEscape pretty-prints v with 2-space indentation without HTML escaping.
func marshalJSONIndentNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// IsValidModelID validates a model identifier against path/query/control injection.
func IsValidModelID(modelID string, allowSlash bool) bool {
	s := strings.TrimSpace(modelID)
	if s == "" || len(s) > 256 {
		return false
	}
	if strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x1f || c == 0x7f || c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\\' || c == '?' || c == '#' {
			return false
		}
		if !allowSlash && (c == '/' || c == '%' || c == '@' || c == ':') {
			return false
		}
	}
	return true
}

// ValidateGenAIModelID ensures a model ID is safe to embed in a GenAI URL path segment.
func ValidateGenAIModelID(modelID string) (string, error) {
	s := strings.TrimSpace(modelID)
	if !IsValidModelID(s, false) {
		return "", fmt.Errorf("Invalid GenAI model ID: %q", modelID)
	}
	return s, nil
}

// IsOfficialAnthropicURL performs an exact hostname check against api.anthropic.com.
func IsOfficialAnthropicURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Hostname(), "api.anthropic.com")
}

// parseFlexibleIPv4 parses WHATWG-style IPv4 hostnames including dotted-quad,
// shorthand (127.1), decimal integer (2852039166), hex (0xa9fea9fe), and octal forms.
func parseFlexibleIPv4(host string) ([4]byte, bool) {
	var out [4]byte
	if host == "" {
		return out, false
	}
	parts := strings.Split(host, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return out, false
	}
	nums := make([]uint64, len(parts))
	for i, part := range parts {
		if part == "" {
			return out, false
		}
		var base int
		var digits string
		if len(part) >= 2 && (strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X")) {
			base = 16
			digits = part[2:]
			if digits == "" {
				return out, false
			}
		} else if len(part) > 1 && part[0] == '0' {
			base = 8
			digits = part[1:]
		} else {
			base = 10
			digits = part
		}
		// Reject sign characters or underscores that strconv might or might not allow.
		for j := 0; j < len(digits); j++ {
			c := digits[j]
			if c == '_' || c == '+' || c == '-' {
				return out, false
			}
		}
		val, err := strconv.ParseUint(digits, base, 64)
		if err != nil {
			return out, false
		}
		nums[i] = val
	}
	lastIdx := len(nums) - 1
	for i := 0; i < lastIdx; i++ {
		if nums[i] > 255 {
			return out, false
		}
	}
	maxLast := uint64(1) << (8 * uint(5-len(nums)))
	if nums[lastIdx] >= maxLast {
		return out, false
	}
	ipv4 := nums[lastIdx]
	for i := 0; i < lastIdx; i++ {
		ipv4 += nums[i] << (8 * uint(3-i))
	}
	out[0] = byte((ipv4 >> 24) & 0xff)
	out[1] = byte((ipv4 >> 16) & 0xff)
	out[2] = byte((ipv4 >> 8) & 0xff)
	out[3] = byte(ipv4 & 0xff)
	return out, true
}

func parseIPv6Groups(rawHost string) ([8]uint16, bool) {
	var groups [8]uint16
	host := rawHost
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if zoneIdx := strings.IndexByte(host, '%'); zoneIdx >= 0 {
		host = host[:zoneIdx]
	}
	if !strings.ContainsRune(host, ':') {
		return groups, false
	}

	// Handle embedded IPv4 suffix (e.g. ::ffff:169.254.169.254 or octal/hex variants)
	lastColon := strings.LastIndexByte(host, ':')
	tail := host[lastColon+1:]
	if strings.ContainsRune(tail, '.') {
		octs, ok := parseFlexibleIPv4(tail)
		if !ok {
			return groups, false
		}
		hi := strconv.FormatInt(int64((int(octs[0])<<8)|int(octs[1])), 16)
		lo := strconv.FormatInt(int64((int(octs[2])<<8)|int(octs[3])), 16)
		host = host[:lastColon+1] + hi + ":" + lo
	}

	parts := strings.Split(host, "::")
	if len(parts) > 2 {
		return groups, false
	}
	var left, right []string
	if parts[0] != "" {
		left = strings.Split(parts[0], ":")
	}
	if len(parts) == 2 && parts[1] != "" {
		right = strings.Split(parts[1], ":")
	}
	missing := 8 - (len(left) + len(right))
	if len(parts) == 1 && missing != 0 {
		return groups, false
	}
	if len(parts) == 2 && missing < 1 {
		return groups, false
	}

	full := make([]string, 0, 8)
	full = append(full, left...)
	for i := 0; i < missing; i++ {
		full = append(full, "0")
	}
	full = append(full, right...)
	if len(full) != 8 {
		return groups, false
	}
	for i, seg := range full {
		if len(seg) < 1 || len(seg) > 4 {
			return groups, false
		}
		for j := 0; j < len(seg); j++ {
			c := seg[j]
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			if !isHex {
				return groups, false
			}
		}
		v, err := strconv.ParseUint(seg, 16, 16)
		if err != nil {
			return groups, false
		}
		groups[i] = uint16(v)
	}
	return groups, true
}

// ValidateUpstreamURL enforces SSRF, scheme, link-local, IMDS (IPv4 + IPv6 + NAT64 + hex/octal),
// cloud metadata hostname, and self-proxy loopback port guards.
func ValidateUpstreamURL(rawURL string, selfPort int) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, errors.New("Upstream URL is empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("Invalid upstream URL: %q", rawURL)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("Refusing unsupported upstream URL scheme %q (only http: and https: allowed)", parsed.Scheme+":")
	}
	rawHost := strings.ToLower(parsed.Hostname())
	if rawHost == "" {
		return nil, errors.New("Upstream URL is missing hostname")
	}
	if portStr := parsed.Port(); portStr != "" {
		p, pErr := strconv.Atoi(portStr)
		if pErr != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("Invalid upstream URL port %q", portStr)
		}
	}

	bareHost := rawHost
	if strings.HasPrefix(bareHost, "[") && strings.HasSuffix(bareHost, "]") {
		bareHost = bareHost[1 : len(bareHost)-1]
	}
	hostNoTrailingDot := strings.TrimRight(bareHost, ".")

	if hostNoTrailingDot == "metadata.google.internal" ||
		hostNoTrailingDot == "metadata.goog" ||
		hostNoTrailingDot == "metadata" ||
		hostNoTrailingDot == "instance-data" ||
		strings.HasSuffix(hostNoTrailingDot, ".metadata.google.internal") {
		return nil, fmt.Errorf("Refusing blocked cloud metadata upstream host %q", rawHost)
	}

	isLoopback := hostNoTrailingDot == "localhost" || strings.HasSuffix(hostNoTrailingDot, ".localhost")

	if octs, ok := parseFlexibleIPv4(hostNoTrailingDot); ok {
		a, b, c, d := octs[0], octs[1], octs[2], octs[3]
		if a == 169 && b == 254 {
			return nil, fmt.Errorf("Refusing blocked link-local/IMDS upstream address %q", rawHost)
		}
		if a == 100 && b == 100 && c == 100 && d == 200 {
			return nil, fmt.Errorf("Refusing blocked cloud metadata/IMDS upstream address %q", rawHost)
		}
		if a == 127 || a == 0 {
			isLoopback = true
		}
	} else if strings.ContainsRune(hostNoTrailingDot, ':') {
		groups, ok := parseIPv6Groups(hostNoTrailingDot)
		if !ok {
			return nil, fmt.Errorf("Refusing invalid IPv6 upstream address %q", rawHost)
		}
		// Link-local fe80::/10
		if (groups[0] & 0xffc0) == 0xfe80 {
			return nil, fmt.Errorf("Refusing blocked link-local IPv6 upstream address %q", rawHost)
		}
		// AWS IPv6 IMDS fd00:ec2::254
		if groups[0] == 0xfd00 &&
			groups[1] == 0x0ec2 &&
			groups[2] == 0 &&
			groups[3] == 0 &&
			groups[4] == 0 &&
			groups[5] == 0 &&
			groups[6] == 0 &&
			groups[7] == 0x0254 {
			return nil, fmt.Errorf("Refusing blocked cloud metadata IPv6 upstream address %q", rawHost)
		}
		// Embedded IPv4 in IPv6:
		// - IPv4-mapped ::ffff:0:0/96
		// - IPv4-translated ::ffff:0:0:0/96
		// - IPv4-compatible ::a.b.c.d (excluding :: and ::1)
		// - NAT64 well-known 64:ff9b::/96 and local-use 64:ff9b:1::/48
		// - 6to4 2002::/16 (embeds IPv4 in groups[1] and groups[2])
		isIPv4Mapped := groups[0] == 0 && groups[1] == 0 && groups[2] == 0 && groups[3] == 0 && groups[4] == 0 && groups[5] == 0xffff
		isIPv4Translated := groups[0] == 0 && groups[1] == 0 && groups[2] == 0 && groups[3] == 0 && groups[4] == 0xffff && groups[5] == 0
		isIPv4Compatible := groups[0] == 0 && groups[1] == 0 && groups[2] == 0 && groups[3] == 0 && groups[4] == 0 && groups[5] == 0 &&
			!(groups[6] == 0 && (groups[7] == 0 || groups[7] == 1))
		isNAT64WellKnown := groups[0] == 0x0064 && groups[1] == 0xff9b && groups[2] == 0 && groups[3] == 0 && groups[4] == 0 && groups[5] == 0
		isNAT64Local := groups[0] == 0x0064 && groups[1] == 0xff9b && groups[2] == 1
		if isIPv4Mapped || isIPv4Translated || isIPv4Compatible || isNAT64WellKnown || isNAT64Local {
			a := byte((groups[6] >> 8) & 0xff)
			b := byte(groups[6] & 0xff)
			c := byte((groups[7] >> 8) & 0xff)
			d := byte(groups[7] & 0xff)
			if a == 169 && b == 254 {
				return nil, fmt.Errorf("Refusing blocked link-local/IMDS IPv4-mapped upstream address %q", rawHost)
			}
			if a == 100 && b == 100 && c == 100 && d == 200 {
				return nil, fmt.Errorf("Refusing blocked cloud metadata/IMDS IPv4-mapped upstream address %q", rawHost)
			}
			if a == 127 || a == 0 {
				isLoopback = true
			}
		}
		if groups[0] == 0x2002 {
			a := byte((groups[1] >> 8) & 0xff)
			b := byte(groups[1] & 0xff)
			c := byte((groups[2] >> 8) & 0xff)
			d := byte(groups[2] & 0xff)
			if a == 169 && b == 254 {
				return nil, fmt.Errorf("Refusing blocked link-local/IMDS 6to4 upstream address %q", rawHost)
			}
			if a == 100 && b == 100 && c == 100 && d == 200 {
				return nil, fmt.Errorf("Refusing blocked cloud metadata/IMDS 6to4 upstream address %q", rawHost)
			}
			if a == 127 || a == 0 {
				isLoopback = true
			}
		}
		// IPv6 loopback ::1 or unspecified ::
		allZeroPrefix := groups[0] == 0 && groups[1] == 0 && groups[2] == 0 && groups[3] == 0 && groups[4] == 0 && groups[5] == 0 && groups[6] == 0
		if allZeroPrefix && (groups[7] == 1 || groups[7] == 0) {
			isLoopback = true
		}
	}

	if selfPort > 0 && isLoopback {
		effectivePort := 80
		if scheme == "https" {
			effectivePort = 443
		}
		if portStr := parsed.Port(); portStr != "" {
			if p, pErr := strconv.Atoi(portStr); pErr == nil {
				effectivePort = p
			}
		}
		if effectivePort == selfPort {
			return nil, fmt.Errorf("Refusing self-proxy loopback upstream target on port %d", selfPort)
		}
	}

	return parsed, nil
}

func normalizeProfileJSON(src map[string]any, defProviders map[string]any, index int) map[string]any {
	providerID := strings.TrimSpace(asString(src["providerId"]))
	if providerID == "" || providerID == "multi" || IsDangerousPropKey(providerID) {
		providerID = "custom"
	}
	var defProv map[string]any
	if defProviders != nil {
		if m, ok := defProviders[providerID].(map[string]any); ok {
			defProv = m
		}
	}

	id := strings.TrimSpace(asString(src["id"]))
	if id == "" {
		id = fmt.Sprintf("prof_%d_%s", index, providerID)
	}

	defName := providerID
	if defProv != nil {
		if dn := asString(defProv["name"]); dn != "" {
			defName = dn
		}
	}
	name := strings.TrimSpace(asString(src["name"]))
	if name == "" {
		name = defName
	}

	baseURL := strings.TrimSpace(asString(src["baseUrl"]))
	if baseURL == "" && defProv != nil {
		baseURL = asString(defProv["baseUrl"])
	}

	rawProto := strings.TrimSpace(asString(src["wireProtocol"]))
	if rawProto == "" && defProv != nil {
		rawProto = asString(defProv["wireProtocol"])
	}
	if rawProto == "" {
		rawProto = "openai"
	}
	wireProtocol := NormalizeWireProtocol(rawProto, providerID)

	customHeaders := map[string]any{}
	if ch, ok := src["customHeaders"].(map[string]any); ok {
		customHeaders = deepCloneMap(ch)
	}

	var models []any
	if mSlice, ok := src["models"].([]any); ok && len(mSlice) > 0 {
		models = deepCloneSlice(mSlice)
	} else if defProv != nil {
		if dm, ok := defProv["models"].([]any); ok {
			models = deepCloneSlice(dm)
		}
	}
	if models == nil {
		models = []any{}
	}

	enabled := true
	if b, ok := src["enabled"].(bool); ok {
		enabled = b
	}
	priority := index
	if n, ok := asInt(src["priority"]); ok {
		priority = n
	}

	out := map[string]any{
		"id":            id,
		"name":          name,
		"providerId":    providerID,
		"apiKey":        strings.TrimSpace(asString(src["apiKey"])),
		"baseUrl":       baseURL,
		"wireProtocol":  wireProtocol,
		"customHeaders": customHeaders,
		"models":        models,
		"enabled":       enabled,
		"priority":      priority,
	}
	if b, ok := src["disablePromptCaching"].(bool); ok {
		out["disablePromptCaching"] = b
	}
	if b, ok := src["managedLocalLlm"].(bool); ok {
		out["managedLocalLlm"] = b
	}
	if b, ok := src["compactLocalPrompt"].(bool); ok {
		out["compactLocalPrompt"] = b
	}
	if n, ok := asInt(src["maxLocalTools"]); ok && n > 0 {
		out["maxLocalTools"] = n
	}
	if n, ok := asInt(src["capabilitiesSchemaVersion"]); ok && n > 0 {
		out["capabilitiesSchemaVersion"] = n
	}
	// Preserve CommandCode, OpenCode & xAI multi-account identity metadata across config normalization.
	for _, metaKey := range []string{
		"commandCodeEmail",
		"commandCodeUserId",
		"commandCodeUserName",
		"commandCodeKeyName",
		"commandCodeAuthenticatedAt",
		"commandCodePlanId",
		"openCodeEmail",
		"openCodeUserId",
		"openCodeUserName",
		"openCodeKeyName",
		"openCodeAuthenticatedAt",
		"xaiAuthMode",
		"xaiEmail",
		"xaiUserId",
		"xaiUserName",
		"xaiKeyName",
		"xaiAuthenticatedAt",
		"xaiRefreshToken",
		"xaiTokenExpiresAt",
		"xaiOAuthClientId",
		"xaiOAuthClientSecret",
		"xaiOAuthIssuer",
		"xaiOAuthAuthorizeUrl",
		"xaiOAuthTokenUrl",
		"xaiOAuthUserinfoUrl",
		"xaiOAuthScopes",
		"xaiTeamId",
		"xaiManagementKey",
		"chatgptAuthMode",
		"chatgptEmail",
		"chatgptUserId",
		"chatgptUserName",
		"chatgptKeyName",
		"chatgptPlanType",
		"chatgptAuthenticatedAt",
		"chatgptRefreshToken",
		"chatgptTokenExpiresAt",
		"chatgptEarliestRefreshAt",
		"chatgptOAuthClientId",
		"anthropicEmail",
		"anthropicKeyName",
		"anthropicAuthenticatedAt",
		"anthropicOrgId",
	} {
		if v := strings.TrimSpace(asString(src[metaKey])); v != "" {
			out[metaKey] = v
		}
	}
	return out
}

func findProfileJSONInSlice(arr []any, profileID string) map[string]any {
	if profileID == "" {
		return nil
	}
	for _, item := range arr {
		if p, ok := item.(map[string]any); ok && asString(p["id"]) == profileID {
			return p
		}
	}
	return nil
}

func pickFirstEnabledProfileID(arr []any) string {
	if len(arr) == 0 {
		return ""
	}
	for _, item := range arr {
		if p, ok := item.(map[string]any); ok {
			if b, has := p["enabled"].(bool); !has || b {
				return asString(p["id"])
			}
		}
	}
	if p, ok := arr[0].(map[string]any); ok {
		return asString(p["id"])
	}
	return ""
}

// SyncLegacyProvidersFromProfiles mirrors active/first profiles back into cfg["providers"] and activeProvider.
func SyncLegacyProvidersFromProfiles(cfg map[string]any) {
	if cfg == nil {
		return
	}
	profiles, _ := cfg["profiles"].([]any)
	providers, ok := cfg["providers"].(map[string]any)
	if !ok || providers == nil {
		providers = map[string]any{}
		cfg["providers"] = providers
	}
	activeProfileID := asString(cfg["activeProfileId"])
	multiMode := asBool(cfg["multiProviderMode"], false)

	activeProf := findProfileJSONInSlice(profiles, activeProfileID)
	if activeProf == nil && len(profiles) > 0 {
		activeProf, _ = profiles[0].(map[string]any)
	}
	if multiMode {
		cfg["activeProvider"] = "multi"
	} else if activeProf != nil {
		if pid := asString(activeProf["providerId"]); pid != "" {
			cfg["activeProvider"] = pid
		}
	}

	for _, item := range profiles {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		pid := strings.TrimSpace(asString(p["providerId"]))
		if pid == "" || IsDangerousPropKey(pid) {
			continue
		}
		target, ok := providers[pid].(map[string]any)
		if !ok || target == nil {
			target = map[string]any{}
			providers[pid] = target
		}
		isActive := activeProf != nil && asString(p["id"]) == asString(activeProf["id"]) && p["providerId"] == activeProf["providerId"]
		if isActive || strings.TrimSpace(asString(target["apiKey"])) == "" {
			target["apiKey"] = asString(p["apiKey"])
			target["baseUrl"] = asString(p["baseUrl"])
			wp := asString(p["wireProtocol"])
			if wp == "" {
				wp = "openai"
			}
			target["wireProtocol"] = wp
			if ch, ok := p["customHeaders"].(map[string]any); ok {
				target["customHeaders"] = deepCloneMap(ch)
			} else {
				target["customHeaders"] = map[string]any{}
			}
			if ms, ok := p["models"].([]any); ok && len(ms) > 0 {
				target["models"] = deepCloneSlice(ms)
			}
		}
	}
}

// MigrateAndNormalizeConfig upgrades v1 provider-map configs to v2 profiles and normalizes all fields.
func MigrateAndNormalizeConfig(saved map[string]any) map[string]any {
	return MigrateAndNormalizeConfigWithDefaults(saved, nil)
}

// MigrateAndNormalizeConfigWithDefaults mirrors migrateAndNormalizeConfig(saved, defaultsInput).
func MigrateAndNormalizeConfigWithDefaults(saved, defaultsInput map[string]any) map[string]any {
	var defaults map[string]any
	if defaultsInput != nil {
		defaults = deepCloneMap(defaultsInput)
	} else {
		defaults = BuildDefaultConfig()
	}
	src := saved
	if src == nil {
		src = map[string]any{}
	}

	if b, ok := src["enabled"].(bool); ok {
		defaults["enabled"] = b
	}

	rawActiveProvider := strings.TrimSpace(asString(src["activeProvider"]))
	if rawActiveProvider == "" {
		rawActiveProvider = asString(defaults["activeProvider"])
		if rawActiveProvider == "" {
			rawActiveProvider = "gemini"
		}
	}
	savedActiveProvider := rawActiveProvider
	if IsDangerousPropKey(savedActiveProvider) {
		savedActiveProvider = "gemini"
	}
	defaults["activeProvider"] = savedActiveProvider

	if b, ok := src["multiProviderMode"].(bool); ok {
		defaults["multiProviderMode"] = b
	} else {
		defaults["multiProviderMode"] = savedActiveProvider == "multi"
	}

	if b, ok := src["autoFailover"].(bool); ok {
		defaults["autoFailover"] = b
	} else {
		defaults["autoFailover"] = true
	}

	cooldownSec := DefaultCooldownSeconds
	if n, ok := asInt(src["failoverCooldownSeconds"]); ok {
		cooldownSec = n
	}
	if cooldownSec < 30 {
		cooldownSec = 30
	}
	if cooldownSec > 86400 {
		cooldownSec = 86400
	}
	defaults["failoverCooldownSeconds"] = cooldownSec

	defProviders, _ := defaults["providers"].(map[string]any)
	if srcProviders, ok := src["providers"].(map[string]any); ok && defProviders != nil {
		for k, rawProv := range srcProviders {
			if IsDangerousPropKey(k) {
				continue
			}
			sProv, ok := rawProv.(map[string]any)
			if !ok {
				continue
			}
			dProv, exists := defProviders[k].(map[string]any)
			if !exists || dProv == nil {
				defProviders[k] = deepCloneMap(sProv)
				continue
			}
			if key, ok := sProv["apiKey"].(string); ok {
				dProv["apiKey"] = key
			}
			if bu := strings.TrimSpace(asString(sProv["baseUrl"])); bu != "" {
				dProv["baseUrl"] = bu
			}
			if sp := strings.TrimSpace(asString(sProv["wireProtocol"])); sp != "" {
				if k == "anthropic" && sp == "openai" && IsOfficialAnthropicURL(asString(dProv["baseUrl"])) {
					sp = "anthropic"
				}
				dProv["wireProtocol"] = sp
			}
			if ch, ok := sProv["customHeaders"].(map[string]any); ok {
				dProv["customHeaders"] = deepCloneMap(ch)
			}
			if ms, ok := sProv["models"].([]any); ok && len(ms) > 0 {
				dProv["models"] = deepCloneSlice(ms)
			}
		}
	}

	normalizedProfiles := make([]any, 0)
	if srcProfiles, ok := src["profiles"].([]any); ok && len(srcProfiles) > 0 {
		for i, raw := range srcProfiles {
			sp, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			normalizedProfiles = append(normalizedProfiles, normalizeProfileJSON(sp, defProviders, i))
		}
	} else if defProviders != nil {
		// Auto-migrate legacy v1 providers into v2 profiles
		isEnabled := asBool(defaults["enabled"], false)
		orderedPids := make([]string, 0, len(ProviderOrder)+1)
		if savedActiveProvider != "multi" {
			if _, ok := defProviders[savedActiveProvider]; ok {
				orderedPids = append(orderedPids, savedActiveProvider)
			}
		}
		for _, pid := range ProviderOrder {
			if !sliceContainsString(orderedPids, pid) {
				orderedPids = append(orderedPids, pid)
			}
		}
		prio := 0
		for _, pid := range orderedPids {
			if IsDangerousPropKey(pid) {
				continue
			}
			prov, ok := defProviders[pid].(map[string]any)
			if !ok || prov == nil {
				continue
			}
			key := strings.TrimSpace(asString(prov["apiKey"]))
			ch, _ := prov["customHeaders"].(map[string]any)
			hasCh := len(ch) > 0
			baseURL := asString(prov["baseUrl"])
			isActiveCustom := isEnabled && pid == savedActiveProvider && IsKeylessAllowed(pid) && strings.TrimSpace(baseURL) != ""
			if key == "" && !hasCh && !isActiveCustom {
				continue
			}
			name := asString(prov["name"])
			if name == "" {
				name = pid
			}
			wp := asString(prov["wireProtocol"])
			if wp == "" {
				wp = "openai"
			}
			var models []any
			if ms, ok := prov["models"].([]any); ok {
				models = deepCloneSlice(ms)
			} else {
				models = []any{}
			}
			normalizedProfiles = append(normalizedProfiles, map[string]any{
				"id":            "migrated_" + pid,
				"name":          name,
				"providerId":    pid,
				"apiKey":        key,
				"baseUrl":       baseURL,
				"wireProtocol":  NormalizeWireProtocol(wp, pid),
				"customHeaders": deepCloneMap(ch),
				"models":        models,
				"enabled":       true,
				"priority":      prio,
			})
			prio++
		}
	}

	for i, item := range normalizedProfiles {
		if p, ok := item.(map[string]any); ok {
			p["priority"] = i
		}
	}

	activeProfileID := strings.TrimSpace(asString(src["activeProfileId"]))
	if activeProfileID == "" || findProfileJSONInSlice(normalizedProfiles, activeProfileID) == nil {
		activeProfileID = pickFirstEnabledProfileID(normalizedProfiles)
	}

	defaults["schemaVersion"] = CurrentSchemaVersion
	defaults["profiles"] = normalizedProfiles
	defaults["activeProfileId"] = activeProfileID
	SyncLegacyProvidersFromProfiles(defaults)
	return defaults
}

// ExtractSpecs builds typed ProfileSpec slices from a normalized config map.
func ExtractSpecs(cfg map[string]any) []ProfileSpec {
	if cfg == nil {
		return nil
	}
	profiles, ok := cfg["profiles"].([]any)
	if !ok {
		return nil
	}
	out := make([]ProfileSpec, 0, len(profiles))
	for i, item := range profiles {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(asString(p["id"]))
		if id == "" {
			id = fmt.Sprintf("prof_%d", i)
		}
		providerID := strings.TrimSpace(asString(p["providerId"]))
		if providerID == "" {
			providerID = "custom"
		}
		name := strings.TrimSpace(asString(p["name"]))
		if name == "" {
			name = providerID
		}
		apiKey := strings.TrimSpace(asString(p["apiKey"]))
		baseURL := TrimTrailingSlashes(asString(p["baseUrl"]))
		wp := asString(p["wireProtocol"])
		if wp == "" {
			wp = "openai"
		}
		wireProtocol := NormalizeWireProtocol(wp, providerID)
		enabled := asBool(p["enabled"], true)
		priority := i
		if n, ok := asInt(p["priority"]); ok {
			priority = n
		}
		ch, _ := p["customHeaders"].(map[string]any)
		hasCustomHeaders := len(ch) > 0

		var enabledModelIDs []string
		var allModelIDs []string
		var thinkingModelIDs []string
		if ms, ok := p["models"].([]any); ok {
			for _, mItem := range ms {
				m, ok := mItem.(map[string]any)
				if !ok {
					continue
				}
				mid := strings.TrimSpace(asString(m["modelId"]))
				if mid == "" {
					continue
				}
				allModelIDs = append(allModelIDs, mid)
				if mEnabled, has := m["enabled"].(bool); !has || mEnabled {
					enabledModelIDs = append(enabledModelIDs, mid)
					if asBool(m["supportsThinking"], false) || IsReasoningModelID(mid) {
						thinkingModelIDs = append(thinkingModelIDs, mid)
					}
				}
			}
		}

		out = append(out, ProfileSpec{
			ID:               id,
			Name:             name,
			ProviderID:       providerID,
			APIKey:           apiKey,
			BaseURL:          baseURL,
			WireProtocol:     wireProtocol,
			Enabled:          enabled,
			Priority:         priority,
			HasCustomHeaders: hasCustomHeaders,
			EnabledModelIDs:  enabledModelIDs,
			AllModelIDs:      allModelIDs,
			ThinkingModelIDs: thinkingModelIDs,
			RawJSON:          p,
		})
	}
	return out
}

func findSpecByID(list []ProfileSpec, id string) *ProfileSpec {
	if id == "" {
		return nil
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func findFirstSpecByProvider(list []ProfileSpec, providerID string) *ProfileSpec {
	if providerID == "" {
		return nil
	}
	target := strings.ToLower(providerID)
	for i := range list {
		if strings.ToLower(list[i].ProviderID) == target {
			return &list[i]
		}
	}
	return nil
}

// SelectFirstHealthyProfile selects the active profile if not hard-blocked, else first healthy by priority.
func SelectFirstHealthyProfile(usable []ProfileSpec, activeProfileID string, health *AiProfileHealth, nowMs int64) *ProfileSpec {
	if len(usable) == 0 {
		return nil
	}
	sorted := make([]ProfileSpec, len(usable))
	copy(sorted, usable)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Priority < sorted[j].Priority
	})
	active := findSpecByID(sorted, activeProfileID)
	if active != nil && (health == nil || !health.IsHardBlocked(active.ID, nowMs)) {
		return active
	}
	for i := range sorted {
		if health == nil || !health.IsHardBlocked(sorted[i].ID, nowMs) {
			return &sorted[i]
		}
	}
	if active != nil {
		return active
	}
	return &sorted[0]
}

// ResolveActiveSpec locates the active profile in usable, then enabled allSpecs, else first available.
func ResolveActiveSpec(usable, allSpecs []ProfileSpec, activeProfileID string) *ProfileSpec {
	if activeProfileID != "" {
		if inUsable := findSpecByID(usable, activeProfileID); inUsable != nil {
			return inUsable
		}
		for i := range allSpecs {
			if allSpecs[i].ID == activeProfileID && allSpecs[i].Enabled {
				return &allSpecs[i]
			}
		}
	}
	if len(usable) > 0 {
		return &usable[0]
	}
	if len(allSpecs) > 0 {
		return &allSpecs[0]
	}
	return nil
}

// GetUsableProfilesForHybrid returns the ordered usable profiles exposed to the CloudCode catalog.
func GetUsableProfilesForHybrid(cfg map[string]any, health *AiProfileHealth, nowMs int64) []ProfileSpec {
	allSpecs := ExtractSpecs(cfg)
	usable := FilterUsableSpecs(allSpecs)
	if len(usable) == 0 {
		return nil
	}
	activeID := asString(cfg["activeProfileId"])
	multiMode := asBool(cfg["multiProviderMode"], false) || asString(cfg["activeProvider"]) == "multi"
	if !multiMode {
		picked := SelectFirstHealthyProfile(usable, activeID, health, nowMs)
		if picked == nil {
			return nil
		}
		return []ProfileSpec{*picked}
	}
	active := ResolveActiveSpec(usable, allSpecs, activeID)
	out := make([]ProfileSpec, 0, len(usable))
	if active != nil {
		out = append(out, *active)
	}
	for i := range usable {
		if active == nil || active.ID != usable[i].ID {
			out = append(out, usable[i])
		}
	}
	return out
}

// BuildCandidateChain constructs the failover candidate sequence:
// primary -> same-provider healthy -> cross-provider healthy -> transient cooled-down (NEVER hard-blocked).
func BuildCandidateChain(
	allProfiles []ProfileSpec,
	activeProfileID string,
	preferredProfileID string,
	preferredProviderID string,
	autoFailover bool,
	health *AiProfileHealth,
	nowMs int64,
) []ProfileSpec {
	usable := FilterUsableSpecs(allProfiles)
	if len(usable) == 0 {
		return nil
	}
	sort.SliceStable(usable, func(i, j int) bool {
		return usable[i].Priority < usable[j].Priority
	})

	effPreferredID := preferredProfileID
	if effPreferredID == AutoProfileID {
		effPreferredID = ""
	}
	primary := findSpecByID(usable, effPreferredID)
	if primary == nil && preferredProviderID != "" {
		primary = findFirstSpecByProvider(usable, preferredProviderID)
	}
	if primary == nil {
		primary = findSpecByID(usable, activeProfileID)
	}
	if primary == nil {
		primary = &usable[0]
	}

	if !autoFailover {
		if health != nil && health.IsHardBlocked(primary.ID, nowMs) {
			return nil
		}
		return []ProfileSpec{*primary}
	}

	chain := make([]ProfileSpec, 0, len(usable))
	addedIDs := make(map[string]bool, len(usable))

	primaryHardBlocked := health != nil && health.IsHardBlocked(primary.ID, nowMs)
	primaryInCooldown := health != nil && health.IsInCooldown(primary.ID, nowMs)
	if !primaryHardBlocked && !primaryInCooldown {
		chain = append(chain, *primary)
		addedIDs[primary.ID] = true
	}

	// Same-provider healthy backups first
	primaryProvLower := strings.ToLower(primary.ProviderID)
	for i := range usable {
		p := usable[i]
		if addedIDs[p.ID] {
			continue
		}
		if strings.ToLower(p.ProviderID) == primaryProvLower &&
			(health == nil || (!health.IsHardBlocked(p.ID, nowMs) && !health.IsInCooldown(p.ID, nowMs))) {
			chain = append(chain, p)
			addedIDs[p.ID] = true
		}
	}

	// Cross-provider healthy backups next
	for i := range usable {
		p := usable[i]
		if addedIDs[p.ID] {
			continue
		}
		if health == nil || (!health.IsHardBlocked(p.ID, nowMs) && !health.IsInCooldown(p.ID, nowMs)) {
			chain = append(chain, p)
			addedIDs[p.ID] = true
		}
	}

	// Last-resort recovery: ONLY transient cooled-down profiles (NEVER hard-blocked keys)
	var transientCooled []ProfileSpec
	for i := range usable {
		p := usable[i]
		if addedIDs[p.ID] {
			continue
		}
		if health != nil && health.IsHardBlocked(p.ID, nowMs) {
			continue
		}
		transientCooled = append(transientCooled, p)
	}
	sort.SliceStable(transientCooled, func(i, j int) bool {
		var ca, cb int64
		if health != nil {
			ca = health.GetCooldownUntilMs(transientCooled[i].ID)
			cb = health.GetCooldownUntilMs(transientCooled[j].ID)
		}
		if ca != cb {
			return ca < cb
		}
		return transientCooled[i].Priority < transientCooled[j].Priority
	})
	for _, p := range transientCooled {
		chain = append(chain, p)
		addedIDs[p.ID] = true
	}

	return chain
}

func normalizeModelKey(modelID string) string {
	s := strings.ToLower(strings.TrimSpace(modelID))
	if s == "" {
		return ""
	}
	if slash := strings.LastIndexByte(s, '/'); slash >= 0 && slash+1 < len(s) {
		s = s[slash+1:]
	}
	s = strings.ReplaceAll(s, "-latest", "")
	s = strings.ReplaceAll(s, "-preview", "")
	s = strings.ReplaceAll(s, "-beta", "")
	// Strip trailing -20YYYYMM / -20YYMMDD date suffix (-20\d{6}$)
	if len(s) > 9 && s[len(s)-9] == '-' && s[len(s)-8] == '2' && s[len(s)-7] == '0' {
		allDigits := true
		for i := len(s) - 6; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			s = s[:len(s)-9]
		}
	}
	return s
}

// ResolveModelForProfile maps a requested model ID onto the best matching model for a target failover profile.
func ResolveModelForProfile(target *ProfileSpec, requestedModelID, originProviderID string, requestedIsReasoning bool) string {
	if target == nil {
		return requestedModelID
	}
	req := strings.TrimSpace(requestedModelID)
	reqLower := strings.ToLower(req)

	// 1. Exact case-insensitive match
	if req != "" {
		for _, m := range target.EnabledModelIDs {
			if strings.ToLower(m) == reqLower {
				return m
			}
		}
		for _, m := range target.AllModelIDs {
			if strings.ToLower(m) == reqLower {
				return m
			}
		}
	}

	// 2. Normalized vendor/date-suffix match (exact normalized first, then closest-length substring)
	reqNorm := normalizeModelKey(req)
	if reqNorm != "" {
		for _, m := range target.EnabledModelIDs {
			if normalizeModelKey(m) == reqNorm {
				return m
			}
		}
		for _, m := range target.AllModelIDs {
			if normalizeModelKey(m) == reqNorm {
				return m
			}
		}
		findClosestSubstring := func(cands []string) string {
			best := ""
			bestDiff := math.MaxInt
			for _, m := range cands {
				candNorm := normalizeModelKey(m)
				if candNorm == "" {
					continue
				}
				if strings.Contains(candNorm, reqNorm) || strings.Contains(reqNorm, candNorm) {
					diff := len(candNorm) - len(reqNorm)
					if diff < 0 {
						diff = -diff
					}
					if diff < bestDiff {
						bestDiff = diff
						best = m
					}
				}
			}
			return best
		}
		if m := findClosestSubstring(target.EnabledModelIDs); m != "" {
			return m
		}
		if m := findClosestSubstring(target.AllModelIDs); m != "" {
			return m
		}
	}

	// 3. Same provider family passthrough (only for validated model IDs)
	allowSlash := target.WireProtocol != "genai"
	if req != "" && IsValidModelID(req, allowSlash) && originProviderID != "" && strings.EqualFold(originProviderID, target.ProviderID) {
		return req
	}

	// 4. Cross-provider fallback
	if requestedIsReasoning && len(target.ThinkingModelIDs) > 0 {
		return target.ThinkingModelIDs[0]
	}
	if len(target.EnabledModelIDs) > 0 {
		return target.EnabledModelIDs[0]
	}
	if len(target.AllModelIDs) > 0 {
		return target.AllModelIDs[0]
	}
	if IsValidModelID(req, allowSlash) {
		return req
	}
	return ""
}

// ExtractCanonicalEfforts extracts and canonicalizes supportedEfforts from a model JSON object.
func ExtractCanonicalEfforts(modelJSON map[string]any) []string {
	if modelJSON == nil {
		return nil
	}
	switch arr := modelJSON["supportedEfforts"].(type) {
	case []string:
		return CanonicalizeEfforts(arr)
	case []any:
		raw := make([]string, 0, len(arr))
		for _, x := range arr {
			if s, ok := x.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					raw = append(raw, t)
				}
			}
		}
		return CanonicalizeEfforts(raw)
	default:
		return nil
	}
}

// FindModelSupportedEfforts locates supportedEfforts for modelID on spec.
// Returns (efforts, true) if supportedEfforts key exists on the matched model, else (nil, false).
func FindModelSupportedEfforts(spec *ProfileSpec, modelID string) ([]string, bool) {
	if spec == nil || spec.RawJSON == nil || modelID == "" {
		return nil, false
	}
	mArr, ok := spec.RawJSON["models"].([]any)
	if !ok {
		return nil, false
	}
	target := strings.ToLower(strings.TrimSpace(modelID))
	for _, item := range mArr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if strings.ToLower(strings.TrimSpace(asString(m["modelId"]))) == target {
			if _, hasKey := m["supportedEfforts"]; !hasKey {
				return nil, false
			}
			return ExtractCanonicalEfforts(m), true
		}
	}
	return nil, false
}

// ParsePlaceholderSlot extracts the slot number from `MODEL_PLACEHOLDER_M15xx` (or M1650), or -1.
func ParsePlaceholderSlot(model string) int {
	m := strings.TrimSpace(model)
	if slash := strings.LastIndexByte(m, '/'); slash >= 0 {
		m = m[slash+1:]
	}
	m = strings.ToUpper(m)
	const prefix = "MODEL_PLACEHOLDER_M"
	if !strings.HasPrefix(m, prefix) {
		return -1
	}
	numStr := strings.TrimSpace(m[len(prefix):])
	if numStr == "" {
		return -1
	}
	slot, err := strconv.Atoi(numStr)
	if err != nil {
		return -1
	}
	if (slot < ByokPlaceholderStart || slot >= ByokPlaceholderMax) && slot != ByokOrchestratorSlot {
		return -1
	}
	return slot
}

// ResolvePlaceholderModelKey maps a catalog placeholder enum back to its `agy-byok::` model key.
func ResolvePlaceholderModelKey(model string, slotMap map[string]int) (string, bool) {
	slot := ParsePlaceholderSlot(model)
	if slot < 0 || slotMap == nil {
		return "", false
	}
	// Deterministic lookup order for stable behavior.
	keys := make([]string, 0, len(slotMap))
	for k := range slotMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if slotMap[k] == slot {
			return k, true
		}
	}
	return "", false
}

// SanitizeSlotMap sanitizes a raw slotMap JSON object, keeping unique integer slots in [1500, 1650).
func SanitizeSlotMap(rawSlotMap map[string]any) map[string]int {
	clean := make(map[string]int)
	if rawSlotMap == nil {
		return clean
	}
	keys := make([]string, 0, len(rawSlotMap))
	for k := range rawSlotMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	used := make(map[int]bool)
	for _, k := range keys {
		if k == "" || len(k) > 512 || IsDangerousPropKey(k) {
			continue
		}
		slot, ok := asExactInt(rawSlotMap[k])
		if !ok {
			continue
		}
		if slot < ByokPlaceholderStart || slot >= ByokPlaceholderMax {
			continue
		}
		if used[slot] {
			continue
		}
		clean[k] = slot
		used[slot] = true
	}
	return clean
}

// SanitizeSlotMapInt sanitizes an already-typed map[string]int slotMap.
func SanitizeSlotMapInt(rawSlotMap map[string]int) map[string]int {
	clean := make(map[string]int)
	if rawSlotMap == nil {
		return clean
	}
	keys := make([]string, 0, len(rawSlotMap))
	for k := range rawSlotMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	used := make(map[int]bool)
	for _, k := range keys {
		if k == "" || len(k) > 512 || IsDangerousPropKey(k) {
			continue
		}
		slot := rawSlotMap[k]
		if slot < ByokPlaceholderStart || slot >= ByokPlaceholderMax {
			continue
		}
		if used[slot] {
			continue
		}
		clean[k] = slot
		used[slot] = true
	}
	return clean
}

// AllocateStableByokSlot deterministically allocates a slot in [1500, 1650),
// matching Android AiModelManager.allocateStableByokSlot.
func AllocateStableByokSlot(slotMap map[string]int, modelKey string, activeKeys map[string]bool) (int, bool) {
	if slotMap == nil || modelKey == "" || IsDangerousPropKey(modelKey) {
		return ByokPlaceholderStart, false
	}
	if existing, ok := slotMap[modelKey]; ok && existing >= ByokPlaceholderStart && existing < ByokPlaceholderMax {
		return existing, false
	}

	used := make(map[int]bool, len(slotMap))
	for _, v := range slotMap {
		if v >= ByokPlaceholderStart && v < ByokPlaceholderMax {
			used[v] = true
		}
	}

	chosen := -1
	for s := ByokPlaceholderStart; s < ByokPlaceholderMax; s++ {
		if !used[s] {
			chosen = s
			break
		}
	}

	if chosen < 0 {
		keys := make([]string, 0, len(slotMap))
		for k := range slotMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		victimKey := ""
		victimSlot := -1
		for _, k := range keys {
			if activeKeys == nil || !activeKeys[k] {
				v := slotMap[k]
				if v >= ByokPlaceholderStart && v < ByokPlaceholderMax {
					victimKey = k
					victimSlot = v
					break
				}
			}
		}
		if victimKey != "" {
			delete(slotMap, victimKey)
			chosen = victimSlot
		} else {
			chosen = ByokPlaceholderStart
			for _, k := range keys {
				if slotMap[k] == chosen {
					delete(slotMap, k)
				}
			}
		}
	}

	slotMap[modelKey] = chosen
	return chosen, true
}

func hasSuffixFoldASCII(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

func trimSuffixFoldASCII(s, suffix string) string {
	if hasSuffixFoldASCII(s, suffix) {
		return s[:len(s)-len(suffix)]
	}
	return s
}

func rebuildEndpointURL(parsed *url.URL, newPath string, extraQuery string) string {
	cloned := *parsed
	cloned.Fragment = ""
	cloned.RawPath = ""
	cloned.Path = newPath
	if extraQuery != "" {
		if cloned.RawQuery == "" {
			cloned.RawQuery = extraQuery
		} else {
			cloned.RawQuery = cloned.RawQuery + "&" + extraQuery
		}
	}
	return cloned.String()
}

// ResolveOpenAIChatURL resolves the OpenAI-compatible `/chat/completions` endpoint URL.
func ResolveOpenAIChatURL(rawBaseURL, providerID, wireProtocol string) (string, error) {
	baseURL := TrimTrailingSlashes(rawBaseURL)
	parsed, err := ValidateUpstreamURL(baseURL, 0)
	if err != nil {
		return "", err
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		p := strings.TrimRight(parsed.Path, "/")
		if hasSuffixFoldASCII(p, "/chat/completions") {
			return rebuildEndpointURL(parsed, p, ""), nil
		}
		if hasSuffixFoldASCII(p, "/messages") {
			p = trimSuffixFoldASCII(p, "/messages")
		}
		if (strings.EqualFold(providerID, "gemini") || strings.EqualFold(wireProtocol, "genai")) && !strings.Contains(strings.ToLower(p), "/openai") {
			if hasSuffixFoldASCII(p, "/v1beta") {
				return rebuildEndpointURL(parsed, p+"/openai/chat/completions", ""), nil
			}
			return rebuildEndpointURL(parsed, p+"/v1beta/openai/chat/completions", ""), nil
		}
		if hasSuffixFoldASCII(p, "/v1") || hasSuffixFoldASCII(p, "/openai") || hasSuffixFoldASCII(p, "/v1beta") {
			return rebuildEndpointURL(parsed, p+"/chat/completions", ""), nil
		}
		return rebuildEndpointURL(parsed, p+"/v1/chat/completions", ""), nil
	}
	if hasSuffixFoldASCII(baseURL, "/chat/completions") {
		return baseURL, nil
	}
	if hasSuffixFoldASCII(baseURL, "/messages") {
		baseURL = trimSuffixFoldASCII(baseURL, "/messages")
	}
	if (strings.EqualFold(providerID, "gemini") || strings.EqualFold(wireProtocol, "genai")) && !strings.Contains(strings.ToLower(baseURL), "/openai") {
		if hasSuffixFoldASCII(baseURL, "/v1beta") {
			return baseURL + "/openai/chat/completions", nil
		}
		return baseURL + "/v1beta/openai/chat/completions", nil
	}
	if hasSuffixFoldASCII(baseURL, "/v1") || hasSuffixFoldASCII(baseURL, "/openai") || hasSuffixFoldASCII(baseURL, "/v1beta") {
		return baseURL + "/chat/completions", nil
	}
	return baseURL + "/v1/chat/completions", nil
}

// ResolveAnthropicMessagesURL resolves the Anthropic Messages API `/messages` endpoint URL.
func ResolveAnthropicMessagesURL(rawBaseURL string) (string, error) {
	if strings.TrimSpace(rawBaseURL) == "" {
		rawBaseURL = "https://api.anthropic.com/v1"
	}
	baseURL := TrimTrailingSlashes(rawBaseURL)
	parsed, err := ValidateUpstreamURL(baseURL, 0)
	if err != nil {
		return "", err
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		p := strings.TrimRight(parsed.Path, "/")
		if hasSuffixFoldASCII(p, "/messages") {
			return rebuildEndpointURL(parsed, p, ""), nil
		}
		if hasSuffixFoldASCII(p, "/chat/completions") {
			p = trimSuffixFoldASCII(p, "/chat/completions")
		}
		if hasSuffixFoldASCII(p, "/v1") || hasSuffixFoldASCII(p, "/v1beta") || hasSuffixFoldASCII(p, "/anthropic") {
			return rebuildEndpointURL(parsed, p+"/messages", ""), nil
		}
		return rebuildEndpointURL(parsed, p+"/v1/messages", ""), nil
	}
	if hasSuffixFoldASCII(baseURL, "/messages") {
		return baseURL, nil
	}
	if hasSuffixFoldASCII(baseURL, "/chat/completions") {
		baseURL = trimSuffixFoldASCII(baseURL, "/chat/completions")
	}
	if hasSuffixFoldASCII(baseURL, "/v1") || hasSuffixFoldASCII(baseURL, "/v1beta") || hasSuffixFoldASCII(baseURL, "/anthropic") {
		return baseURL + "/messages", nil
	}
	return baseURL + "/v1/messages", nil
}

// ResolveGenAIURL resolves the native Google GenAI generateContent / streamGenerateContent URL.
func ResolveGenAIURL(rawBaseURL, actualModelID string, isStream bool) (string, error) {
	if strings.TrimSpace(rawBaseURL) == "" {
		rawBaseURL = "https://generativelanguage.googleapis.com"
	}
	baseURL := TrimTrailingSlashes(rawBaseURL)
	parsed, err := ValidateUpstreamURL(baseURL, 0)
	if err != nil {
		return "", err
	}
	safeModelID, err := ValidateGenAIModelID(actualModelID)
	if err != nil {
		return "", err
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		p := strings.TrimRight(parsed.Path, "/")
		if hasSuffixFoldASCII(p, "/v1beta") {
			p = trimSuffixFoldASCII(p, "/v1beta")
		}
		action := "generateContent"
		extraQuery := ""
		if isStream {
			action = "streamGenerateContent"
			extraQuery = "alt=sse"
		}
		return rebuildEndpointURL(parsed, p+"/v1beta/models/"+url.PathEscape(safeModelID)+":"+action, extraQuery), nil
	}
	if hasSuffixFoldASCII(baseURL, "/v1beta") {
		baseURL = trimSuffixFoldASCII(baseURL, "/v1beta")
	}
	action := "generateContent"
	if isStream {
		action = "streamGenerateContent?alt=sse"
	}
	return baseURL + "/v1beta/models/" + url.PathEscape(safeModelID) + ":" + action, nil
}

// FormatDurationHuman formats a millisecond duration like `2h 15m`, `45s`, or `now`.
func FormatDurationHuman(ms int64) string {
	if ms <= 0 {
		return "now"
	}
	totalSec := (ms + 999) / 1000
	if totalSec < 1 {
		totalSec = 1
	}
	hours := totalSec / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	if hours > 0 {
		if mins > 0 {
			return fmt.Sprintf("%dh %dm", hours, mins)
		}
		return fmt.Sprintf("%dh", hours)
	}
	if mins > 0 {
		if secs > 0 {
			return fmt.Sprintf("%dm %ds", mins, secs)
		}
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%ds", secs)
}

// BuildExhaustedPoolErrorMessage constructs a user-facing message when no usable candidate remains.
func BuildExhaustedPoolErrorMessage(usable []ProfileSpec, health *AiProfileHealth, nowMs int64, setupErr string) string {
	if len(usable) == 0 {
		if setupErr != "" {
			return setupErr
		}
		return ByokSetupError
	}
	ids := make([]string, 0, len(usable))
	for i := range usable {
		ids = append(ids, usable[i].ID)
	}
	var earliestResetMs int64
	if health != nil {
		earliestResetMs = health.GetEarliestHardBlockResetMs(ids, nowMs)
	}
	if earliestResetMs > 0 {
		return fmt.Sprintf(
			"All %d enabled API key profile(s) are exhausted or invalid (next reset in %s). Re-import a fresh key or restart the proxy.",
			len(usable),
			FormatDurationHuman(earliestResetMs),
		)
	}
	return fmt.Sprintf(
		"All %d enabled API key profile(s) are exhausted or invalid. Re-import a fresh key or restart the proxy.",
		len(usable),
	)
}

// Internal type-conversion helpers shared across the package.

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

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func floatFitsInt(n float64) bool {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return false
	}
	// On 64-bit platforms float64(math.MaxInt) rounds up to 2^63, so require strict <.
	return n >= float64(math.MinInt) && n < float64(math.MaxInt)
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		if n < math.MinInt || n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case int32:
		return int(n), true
	case float64:
		tr := math.Trunc(n)
		if !floatFitsInt(tr) {
			return 0, false
		}
		return int(tr), true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			if i < math.MinInt || i > math.MaxInt {
				return 0, false
			}
			return int(i), true
		}
		if f, err := n.Float64(); err == nil {
			tr := math.Trunc(f)
			if floatFitsInt(tr) {
				return int(tr), true
			}
		}
		return 0, false
	default:
		return 0, false
	}
}

func asExactInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		if n < math.MinInt || n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case int32:
		return int(n), true
	case float64:
		if !floatFitsInt(n) || math.Trunc(n) != n {
			return 0, false
		}
		return int(n), true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			if i < math.MinInt || i > math.MaxInt {
				return 0, false
			}
			return int(i), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func sliceContainsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

package byok

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Local AI / small-context BYOK constants matching Android CloudCodeHybridProxy.kt
// and GeminiWireTranslator.kt.
const (
	LocalHFProfileID = "local-huggingface"

	// CompactLocalCatalogMaxTokensFloor is the minimum catalog context window
	// published to language_server.exe on fetchAvailableModels for compact local
	// and small-context BYOK models. language_server computes
	// MaxTokenLimit = maxTokens - 40000 for API_PROVIDER_GOOGLE_EVERGREEN; any
	// model advertising maxTokens <= 40000 causes agentexecutor to fail with
	// "serializing trajectory: maxMessageTokens must be positive, got 0".
	CompactLocalCatalogMaxTokensFloor = 131072

	// MinEvergreenCatalogMaxTokens is the hard safety floor below which an
	// EVERGREEN catalog entry risks negative/zero MaxTokenLimit (maxTokens - 40000).
	MinEvergreenCatalogMaxTokens = 65536

	propsCacheTTL        = 10 * time.Second
	localOverflowReserve = 128

	defaultLocalContextTokens     = 8192
	defaultMaxLocalTools          = 24
	minLocalTools                 = 4
	maxLocalToolsCap              = 64
	localBaseTemplateTokens       = 48
	localPerMessageOverheadTokens = 12
	localPerToolOverheadTokens    = 28
	omittedMediaNote              = "[Image omitted: active model does not support image input]"
	localTruncationMarker         = "\n[... truncated for local context ...]"
	localTailTruncationMarker     = "\n[... earlier context truncated for local context ...]\n"
	propsProbeTimeout             = 2 * time.Second
	maxPropsResponseBytes         = 256 * 1024
)

var localPriorityToolKeys = []string{
	"read_file", "write_file", "edit_file", "run_command",
	"grep", "search", "find", "list", "view", "replace", "command",
}

var localCompactStripTags = []string{
	"skills",
	"featured_plugins",
	"slash_commands",
	"artifacts",
	"conversation_transcript",
	"subagents",
	"messaging",
	"mcp_servers",
}

// ContextOverflowInfo captures llama.cpp / OpenAI HTTP 400 context overflow metadata.
type ContextOverflowInfo struct {
	NCtx          int
	NPromptTokens int
}

// IsLoopbackBaseURL reports whether rawURL targets a local loopback HTTP(S) host (127.0.0.0/8, localhost, ::1).
func IsLoopbackBaseURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") && len(h) >= 2 {
		h = h[1 : len(h)-1]
	}
	h = strings.TrimRight(h, ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.IsLoopback()
	}
	return false
}

// IsManagedLocalProfile reports whether spec is the Paragrav-managed Local AI profile
// (`local-huggingface` or `managedLocalLlm: true`).
func IsManagedLocalProfile(spec *ProfileSpec) bool {
	if spec == nil {
		return false
	}
	if spec.ID == LocalHFProfileID {
		return true
	}
	if spec.RawJSON != nil && asBool(spec.RawJSON["managedLocalLlm"], false) {
		return true
	}
	return false
}

// IsLocalProfile reports whether spec targets a local LLM runtime (managed `local-huggingface`
// or a `custom` provider pointing at loopback such as Ollama / llama-server / LM Studio).
func IsLocalProfile(spec *ProfileSpec) bool {
	if spec == nil {
		return false
	}
	if IsManagedLocalProfile(spec) {
		return true
	}
	return strings.EqualFold(spec.ProviderID, "custom") && IsLoopbackBaseURL(spec.BaseURL)
}

// ShouldCompactLocalPrompt reports whether outbound requests for spec should be compacted
// to fit a small local n_ctx budget.
func ShouldCompactLocalPrompt(spec *ProfileSpec) bool {
	if spec == nil {
		return false
	}
	if spec.RawJSON != nil {
		if v, has := spec.RawJSON["compactLocalPrompt"]; has {
			if b, ok := v.(bool); ok {
				return b
			}
		}
	}
	return IsManagedLocalProfile(spec)
}

// ResolveMaxLocalTools returns the configured maximum tool count for a local profile.
func ResolveMaxLocalTools(spec *ProfileSpec) int {
	if spec != nil && spec.RawJSON != nil {
		if n, ok := asInt(spec.RawJSON["maxLocalTools"]); ok && n > 0 {
			if n < minLocalTools {
				return minLocalTools
			}
			if n > maxLocalToolsCap {
				return maxLocalToolsCap
			}
			return n
		}
	}
	return defaultMaxLocalTools
}

// ResolveCatalogMaxTokens computes the safe `maxTokens` value advertised in
// CloudCode `v1internal:fetchAvailableModels` so language_server.exe's
// `MaxTokenLimit = maxTokens - 40000` is strictly positive (> 0).
func ResolveCatalogMaxTokens(modelMaxTokens int, isLocalProfile, compactLocalPrompt bool) int {
	effective := modelMaxTokens
	if effective <= 0 {
		if isLocalProfile {
			effective = defaultLocalContextTokens
		} else {
			effective = 128000
		}
	}
	if isLocalProfile && compactLocalPrompt && effective < CompactLocalCatalogMaxTokensFloor {
		return CompactLocalCatalogMaxTokensFloor
	}
	// Defensive floor for ANY EVERGREEN BYOK model: language_server subtracts
	// 40,000 checkpoint/output reserve tokens from maxTokens.
	if effective < MinEvergreenCatalogMaxTokens {
		return CompactLocalCatalogMaxTokensFloor
	}
	return effective
}

// FindModelEntry locates the raw model JSON entry matching modelID inside spec.RawJSON["models"].
func FindModelEntry(spec *ProfileSpec, modelID string) map[string]any {
	if spec == nil || spec.RawJSON == nil {
		return nil
	}
	mArr, ok := spec.RawJSON["models"].([]any)
	if !ok || len(mArr) == 0 {
		return nil
	}
	target := strings.ToLower(strings.TrimSpace(modelID))
	var firstEnabled map[string]any
	for _, rawM := range mArr {
		m, ok := rawM.(map[string]any)
		if !ok {
			continue
		}
		if en, has := m["enabled"].(bool); has && !en {
			continue
		}
		if firstEnabled == nil {
			firstEnabled = m
		}
		mid := strings.ToLower(strings.TrimSpace(asString(m["modelId"])))
		if target != "" && mid == target {
			return m
		}
	}
	if target == "" {
		return firstEnabled
	}
	return nil
}

// ResolveModelSupportsImages returns whether the model supports image/multimodal inputs.
// Defaults to false for local profiles unless explicitly enabled on the model entry.
func ResolveModelSupportsImages(spec *ProfileSpec, modelID string) bool {
	isLocal := IsLocalProfile(spec)
	if m := FindModelEntry(spec, modelID); m != nil {
		if v, has := m["supportsImages"]; has {
			if b, ok := v.(bool); ok {
				return b
			}
		}
	}
	return !isLocal
}

// ResolveConfiguredLocalContextTokens returns the real (un-floored) configured context
// window in tokens from byok-config.json for a local model (default 8192).
func ResolveConfiguredLocalContextTokens(spec *ProfileSpec, modelID string) int {
	if m := FindModelEntry(spec, modelID); m != nil {
		if ctx, ok := asInt(m["maxTokens"]); ok && ctx > 0 {
			return ctx
		}
	}
	return defaultLocalContextTokens
}

var defaultLocalPropsClient = &http.Client{
	Timeout: propsProbeTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("too many redirects")
		}
		if !IsLoopbackBaseURL(req.URL.String()) {
			return fmt.Errorf("refusing non-loopback redirect for local props probe")
		}
		return nil
	},
}

type localPropsCacheEntry struct {
	ctx      int
	expires  time.Time
	fallback int
}

var (
	localPropsCacheMu sync.Mutex
	localPropsCache   = make(map[string]localPropsCacheEntry)
)

func shouldSkipPropsProbe(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u == nil {
		return false
	}
	port := u.Port()
	switch port {
	case "11434", "1234":
		return true
	}
	return false
}

// QueryLiveLocalContextTokens probes llama-server's GET /props endpoint on loopback
// to discover the active server's real n_ctx, falling back to fallbackCtx.
// Results are cached per loopback origin for propsCacheTTL to avoid per-turn probes.
func QueryLiveLocalContextTokens(ctx context.Context, client *http.Client, baseURL string, fallbackCtx int) int {
	if fallbackCtx <= 0 {
		fallbackCtx = defaultLocalContextTokens
	}
	if !IsLoopbackBaseURL(baseURL) || shouldSkipPropsProbe(baseURL) {
		return fallbackCtx
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u == nil || u.Host == "" {
		return fallbackCtx
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return fallbackCtx
	}
	originKey := scheme + "://" + u.Host
	now := time.Now()
	localPropsCacheMu.Lock()
	if ent, ok := localPropsCache[originKey]; ok && now.Before(ent.expires) {
		cached := ent.ctx
		localPropsCacheMu.Unlock()
		if cached > 0 {
			return cached
		}
		return fallbackCtx
	}
	localPropsCacheMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	propsURL := originKey + "/props"
	probeCtx, cancel := context.WithTimeout(ctx, propsProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, propsURL, nil)
	if err != nil {
		return fallbackCtx
	}
	req.Header.Set("Accept", "application/json")

	httpClient := client
	if httpClient == nil {
		httpClient = defaultLocalPropsClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		localPropsCacheMu.Lock()
		localPropsCache[originKey] = localPropsCacheEntry{ctx: 0, expires: now.Add(3 * time.Second)}
		localPropsCacheMu.Unlock()
		return fallbackCtx
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		localPropsCacheMu.Lock()
		localPropsCache[originKey] = localPropsCacheEntry{ctx: 0, expires: now.Add(propsCacheTTL)}
		localPropsCacheMu.Unlock()
		return fallbackCtx
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPropsResponseBytes))
	if err != nil || len(raw) == 0 {
		return fallbackCtx
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed == nil {
		return fallbackCtx
	}
	foundCtx := 0
	if dgs, ok := parsed["default_generation_settings"].(map[string]any); ok && dgs != nil {
		if nCtx, ok := asInt(dgs["n_ctx"]); ok && nCtx >= 512 {
			foundCtx = nCtx
		}
	}
	if foundCtx == 0 {
		if nCtx, ok := asInt(parsed["n_ctx"]); ok && nCtx >= 512 {
			foundCtx = nCtx
		}
	}
	localPropsCacheMu.Lock()
	localPropsCache[originKey] = localPropsCacheEntry{ctx: foundCtx, expires: now.Add(propsCacheTTL)}
	localPropsCacheMu.Unlock()
	if foundCtx > 0 {
		return foundCtx
	}
	return fallbackCtx
}

// ClampLocalMaxTokens clamps outbound OpenAI `max_tokens` to fit the real local
// model's `maxOutputTokens` and live context window.
func ClampLocalMaxTokens(oaiReq map[string]any, spec *ProfileSpec, modelID string, liveContextTokens int) {
	if oaiReq == nil || spec == nil || !IsLocalProfile(spec) {
		return
	}
	requested, okReq := asInt(oaiReq["max_tokens"])
	if !okReq || requested <= 0 {
		return
	}
	m := FindModelEntry(spec, modelID)
	ctx := liveContextTokens
	if ctx <= 0 {
		ctx = ResolveConfiguredLocalContextTokens(spec, modelID)
	}
	if ctx <= 0 {
		ctx = defaultLocalContextTokens
	}
	maxOut := 0
	if m != nil {
		maxOut, _ = asInt(m["maxOutputTokens"])
	}
	capTok := ctx
	if maxOut > 0 && maxOut < capTok {
		capTok = maxOut
	}
	if capTok > 0 && requested > capTok {
		oaiReq["max_tokens"] = capTok
	}
}

// ParseContextOverflowError inspects an upstream HTTP 400 error body for llama.cpp /
// local server context-size overflow errors.
func ParseContextOverflowError(httpStatus int, errBody string) *ContextOverflowInfo {
	if httpStatus != http.StatusBadRequest || strings.TrimSpace(errBody) == "" {
		return nil
	}
	lower := strings.ToLower(errBody)
	if !strings.Contains(lower, "exceed_context_size_error") &&
		!strings.Contains(lower, "exceeds the available context size") &&
		!strings.Contains(lower, "context_length_exceeded") &&
		!strings.Contains(lower, "maximum context length") &&
		!strings.Contains(lower, "prompt is too long") &&
		!strings.Contains(lower, "context window") &&
		!strings.Contains(lower, "too many tokens") &&
		!strings.Contains(lower, "exceeds context") &&
		!strings.Contains(lower, "n_prompt_tokens") {
		return nil
	}
	var info ContextOverflowInfo
	var obj map[string]any
	if json.Unmarshal([]byte(errBody), &obj) == nil && obj != nil {
		src := obj
		if inner, ok := obj["error"].(map[string]any); ok && inner != nil {
			src = inner
		}
		if v, ok := asInt(src["n_ctx"]); ok && v > 0 {
			info.NCtx = v
		} else if v, ok := asInt(obj["n_ctx"]); ok && v > 0 {
			info.NCtx = v
		}
		if v, ok := asInt(src["n_prompt_tokens"]); ok && v > 0 {
			info.NPromptTokens = v
		} else if v, ok := asInt(obj["n_prompt_tokens"]); ok && v > 0 {
			info.NPromptTokens = v
		}
	}
	if info.NCtx <= 0 {
		info.NCtx = parseIntAfterMarker(lower, "available context size (")
	}
	if info.NCtx <= 0 {
		info.NCtx = parseIntAfterMarker(lower, "n_ctx")
	}
	if info.NPromptTokens <= 0 {
		info.NPromptTokens = parseIntAfterMarker(lower, "request (")
	}
	if info.NPromptTokens <= 0 {
		info.NPromptTokens = parseIntAfterMarker(lower, "maximum context length is ")
	}
	return &info
}

func parseIntAfterMarker(text, marker string) int {
	idx := strings.Index(text, marker)
	if idx < 0 {
		return 0
	}
	start := idx + len(marker)
	end := start
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end <= start {
		return 0
	}
	v, err := strconv.Atoi(text[start:end])
	if err != nil {
		return 0
	}
	return v
}

// ComputeTighterRetryContextBudget computes a reduced context budget for a single
// adaptive retry after a local HTTP 400 context overflow.
func ComputeTighterRetryContextBudget(info *ContextOverflowInfo, previousCtx int) int {
	baseCtx := 4096
	if info != nil && info.NCtx > 0 {
		baseCtx = info.NCtx
	} else if previousCtx > 0 {
		baseCtx = previousCtx
	}
	tightened := int(float64(baseCtx) * 0.72)
	if previousCtx > 0 && tightened >= previousCtx {
		tightened = previousCtx / 2
	}
	if info != nil && info.NCtx > 0 && info.NPromptTokens > info.NCtx {
		ratioTarget := int((int64(info.NCtx) * int64(info.NCtx) * 75) / (100 * int64(info.NPromptTokens)))
		if ratioTarget > 0 && ratioTarget < tightened {
			tightened = ratioTarget
		}
	}
	upperCap := baseCtx - 256
	if upperCap < 1024 {
		upperCap = 1024
	}
	if tightened > upperCap {
		tightened = upperCap
	}
	if tightened < 1024 {
		tightened = 1024
	}
	return tightened
}

// ---------------------------------------------------------------------------
// Text-Only Media Stripping, OpenAI Message Sanitization & Local Compaction
// ---------------------------------------------------------------------------

// StripUnsupportedMediaForTextOnlyModel strips image/audio/file content parts from
// OpenAI messages arrays for text-only local models.
func StripUnsupportedMediaForTextOnlyModel(oaiReq map[string]any) {
	if oaiReq == nil {
		return
	}
	messages, ok := oaiReq["messages"].([]any)
	if !ok || len(messages) == 0 {
		return
	}
	for _, rawMsg := range messages {
		msg, ok := rawMsg.(map[string]any)
		if !ok || msg == nil {
			continue
		}
		blocks, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		var textOut strings.Builder
		strippedMedia := false
		for _, rawBlock := range blocks {
			if s, ok := rawBlock.(string); ok {
				if s != "" {
					if textOut.Len() > 0 {
						textOut.WriteByte('\n')
					}
					textOut.WriteString(s)
				}
				continue
			}
			block, ok := rawBlock.(map[string]any)
			if !ok || block == nil {
				continue
			}
			typ := strings.ToLower(strings.TrimSpace(asString(block["type"])))
			_, hasText := block["text"]
			if typ == "text" || (typ == "" && hasText) {
				if txt := asString(block["text"]); txt != "" {
					if textOut.Len() > 0 {
						textOut.WriteByte('\n')
					}
					textOut.WriteString(txt)
				}
			} else if typ == "image_url" || typ == "input_image" || typ == "input_audio" || typ == "image" || typ == "file" ||
				block["image_url"] != nil || block["inlineData"] != nil || block["inline_data"] != nil ||
				block["fileData"] != nil || block["file_data"] != nil {
				strippedMedia = true
			}
		}
		if strippedMedia {
			if textOut.Len() > 0 {
				textOut.WriteByte('\n')
			}
			textOut.WriteString(omittedMediaNote)
		}
		msg["content"] = textOut.String()
	}
}

// SanitizeOpenAIMessages repairs OpenAI chat/completions messages arrays: drops
// orphan `role:"tool"` entries, injects synthetic outputs for dangling `tool_calls`,
// ensures non-empty tool content, and normalizes tool call `arguments` to valid JSON objects.
func SanitizeOpenAIMessages(req map[string]any) {
	if req == nil {
		return
	}
	messages, ok := req["messages"].([]any)
	if !ok || len(messages) == 0 {
		return
	}

	sanitized := make([]any, 0, len(messages))
	pendingOrder := make([]string, 0)
	pendingSet := make(map[string]bool)

	flushPending := func() {
		for _, missingID := range pendingOrder {
			if !pendingSet[missingID] {
				continue
			}
			sanitized = append(sanitized, map[string]any{
				"role":         "tool",
				"tool_call_id": missingID,
				"content":      "Tool execution did not return output (interrupted or failed).",
			})
			delete(pendingSet, missingID)
		}
		pendingOrder = pendingOrder[:0]
	}

	for i, rawMsg := range messages {
		msg, ok := rawMsg.(map[string]any)
		if !ok || msg == nil {
			continue
		}
		role := strings.TrimSpace(asString(msg["role"]))
		if role == "tool" {
			tcID := strings.TrimSpace(asString(msg["tool_call_id"]))
			if tcID == "" || !pendingSet[tcID] {
				continue
			}
			delete(pendingSet, tcID)
			if isEmptyToolContent(msg["content"]) {
				msg["content"] = "(no output)"
			}
			sanitized = append(sanitized, msg)
			continue
		}

		if len(pendingSet) > 0 {
			flushPending()
		}

		if role == "assistant" {
			if rawTCs, has := msg["tool_calls"]; has {
				tcs, ok := rawTCs.([]any)
				if !ok || len(tcs) == 0 {
					delete(msg, "tool_calls")
				} else {
					if _, hasContent := msg["content"]; !hasContent || msg["content"] == nil {
						msg["content"] = ""
					}
					cleaned := make([]any, 0, len(tcs))
					for j, rawTC := range tcs {
						tc, ok := rawTC.(map[string]any)
						if !ok || tc == nil {
							continue
						}
						id := strings.TrimSpace(asString(tc["id"]))
						if id == "" {
							id = fmt.Sprintf("call_sanitized_%d_%d", i, j)
							tc["id"] = id
						}
						if !pendingSet[id] {
							pendingSet[id] = true
							pendingOrder = append(pendingOrder, id)
						}
						if fn, ok := tc["function"].(map[string]any); ok && fn != nil {
							switch rawArgs := fn["arguments"].(type) {
							case map[string]any:
								if b, err := marshalJSONNoEscape(rawArgs); err == nil {
									fn["arguments"] = string(b)
								} else {
									fn["arguments"] = "{}"
								}
							case string:
								trimmedArgs := strings.TrimSpace(rawArgs)
								var parsed map[string]any
								if trimmedArgs == "" || json.Unmarshal([]byte(trimmedArgs), &parsed) != nil || parsed == nil {
									fn["arguments"] = "{}"
								}
							default:
								fn["arguments"] = "{}"
							}
						}
						cleaned = append(cleaned, tc)
					}
					if len(cleaned) == 0 {
						delete(msg, "tool_calls")
					} else {
						msg["tool_calls"] = cleaned
					}
				}
			}
		}

		sanitized = append(sanitized, msg)
	}

	if len(pendingSet) > 0 {
		flushPending()
	}

	req["messages"] = sanitized
}

func isEmptyToolContent(v any) bool {
	if v == nil {
		return true
	}
	switch c := v.(type) {
	case string:
		return c == ""
	case []any:
		return len(c) == 0
	default:
		return false
	}
}

// CompactOpenAIRequestForLocal compacts an OpenAI chat request for small-context
// local models (Stage A XML catalog stripping, Stage A2 deterministic system cap,
// Stage B prioritized tool pruning & schema description truncation, Stage C complete
// turn-group trimming preserving <USER_REQUEST>, Stage C4 max_tokens clamping).
func CompactOpenAIRequestForLocal(oaiReq map[string]any, maxTools, contextWindowTokens int) {
	if oaiReq == nil {
		return
	}

	messages, _ := oaiReq["messages"].([]any)
	// Stage 0: strip historical reasoning_content for local models to save KV/tokens.
	for _, rawMsg := range messages {
		if msg, ok := rawMsg.(map[string]any); ok && msg != nil {
			if strings.TrimSpace(asString(msg["role"])) == "assistant" {
				delete(msg, "reasoning_content")
				delete(msg, "reasoning_details")
			}
		}
	}

	// Stage A: strip heavy non-essential XML catalog blocks from system/developer messages.
	if len(messages) > 0 {
		stripXMLTagsFromSystemMessages(messages, localCompactStripTags)
	}

	promptBudget := 0
	if contextWindowTokens > 0 {
		stableOutputReserve := contextWindowTokens / 4
		if stableOutputReserve < 512 {
			stableOutputReserve = 512
		}
		if stableOutputReserve > 2048 {
			stableOutputReserve = 2048
		}
		safetyMargin := contextWindowTokens / 8
		if safetyMargin < 384 {
			safetyMargin = 384
		}
		promptBudget = contextWindowTokens - stableOutputReserve - safetyMargin
		if promptBudget < 512 {
			promptBudget = 512
		}
	}

	// Stage A2: deterministic system char cap for KV-cache prefix stability.
	if contextWindowTokens > 0 && len(messages) > 0 {
		stableSysMaxChars := int((int64(promptBudget) * 30 / 100) * 5 / 2)
		if stableSysMaxChars < 900 {
			stableSysMaxChars = 900
		}
		if countSystemMessageChars(messages) > stableSysMaxChars {
			stripXMLTagsFromSystemMessages(messages, []string{"user_rules"})
			if countSystemMessageChars(messages) > stableSysMaxChars {
				truncateSystemMessages(messages, stableSysMaxChars)
			}
		}
	}

	// Stage B: compact & cap tool definitions deterministically.
	forcedToolName := ""
	if tcObj, ok := oaiReq["tool_choice"].(map[string]any); ok && tcObj != nil {
		if tcFn, ok := tcObj["function"].(map[string]any); ok && tcFn != nil {
			forcedToolName = strings.TrimSpace(asString(tcFn["name"]))
		}
	}

	tools, _ := oaiReq["tools"].([]any)
	toolTokenCache := make([]int, 0, len(tools))
	totalToolTokens := 0
	if len(tools) > 0 {
		descLimit := 160
		if contextWindowTokens > 0 && contextWindowTokens <= 8192 {
			descLimit = 64
		} else if contextWindowTokens > 0 && contextWindowTokens <= 16384 {
			descLimit = 96
		}
		limit := maxTools
		if limit <= 0 {
			limit = defaultMaxLocalTools
		}
		if limit < 8 {
			limit = 8
		}

		var forced, prioritized, others []any
		hadNil := false
		for _, rawT := range tools {
			t, ok := rawT.(map[string]any)
			if !ok || t == nil {
				hadNil = true
				continue
			}
			fn, _ := t["function"].(map[string]any)
			if fn != nil {
				truncateSchemaDescriptions(fn, descLimit, 0)
			} else {
				truncateSchemaDescriptions(t, descLimit, 0)
			}
			name := strings.TrimSpace(asString(t["name"]))
			if fn != nil {
				name = strings.TrimSpace(asString(fn["name"]))
			}
			if forcedToolName != "" && forcedToolName == name {
				forced = append(forced, t)
			} else if isPriorityLocalTool(name) {
				prioritized = append(prioritized, t)
			} else {
				others = append(others, t)
			}
		}

		sortedTools := make([]any, 0, len(forced)+len(prioritized)+len(others))
		sortedTools = append(sortedTools, forced...)
		sortedTools = append(sortedTools, prioritized...)
		sortedTools = append(sortedTools, others...)
		totalValid := len(sortedTools)
		if totalValid > limit {
			tools = sortedTools[:limit]
			oaiReq["tools"] = tools
		} else if hadNil || len(sortedTools) != len(tools) {
			tools = sortedTools
			oaiReq["tools"] = tools
		}

		if contextWindowTokens > 0 {
			stableToolsBudget := promptBudget * 35 / 100
			if stableToolsBudget < 256 {
				stableToolsBudget = 256
			}
			for _, rawT := range tools {
				tok := estimateSingleToolTokens(rawT)
				toolTokenCache = append(toolTokenCache, tok)
				totalToolTokens += tok
			}
			if totalToolTokens > stableToolsBudget {
				toolTokenCache = toolTokenCache[:0]
				totalToolTokens = 0
				for _, rawT := range tools {
					if t, ok := rawT.(map[string]any); ok && t != nil {
						if fn, ok := t["function"].(map[string]any); ok && fn != nil {
							truncateSchemaDescriptions(fn, 48, 0)
						} else {
							truncateSchemaDescriptions(t, 48, 0)
						}
					}
					tok := estimateSingleToolTokens(rawT)
					toolTokenCache = append(toolTokenCache, tok)
					totalToolTokens += tok
				}
				for totalToolTokens > stableToolsBudget && len(tools) > 0 {
					if isSingleForcedTool(tools, forcedToolName) && totalToolTokens <= promptBudget*55/100 {
						break
					}
					lastIdx := len(tools) - 1
					tools = tools[:lastIdx]
					totalToolTokens -= toolTokenCache[lastIdx]
					toolTokenCache = toolTokenCache[:lastIdx]
				}
				if len(tools) == 0 {
					cleanupToolChoiceAfterEmptyTools(oaiReq)
					tools = nil
					totalToolTokens = 0
				} else {
					oaiReq["tools"] = tools
					if forcedToolName != "" && !isSingleForcedTool(tools, forcedToolName) {
						if tcObj, ok := oaiReq["tool_choice"].(map[string]any); ok {
							if tcFn, ok := tcObj["function"].(map[string]any); ok && strings.TrimSpace(asString(tcFn["name"])) == forcedToolName {
								oaiReq["tool_choice"] = "auto"
							}
						}
					}
				}
			}
		}
	}

	// Stage C: enforce context window budget when caller supplies real n_ctx.
	if contextWindowTokens <= 0 {
		return
	}

	messages, _ = oaiReq["messages"].([]any)
	var sysMsgs, convMsgs []map[string]any
	totalSysTokens := 0
	totalConvTokens := 0
	var lastUserSnapshot map[string]any
	seenConv := false
	for _, rawM := range messages {
		m, ok := rawM.(map[string]any)
		if !ok || m == nil {
			continue
		}
		role := strings.TrimSpace(asString(m["role"]))
		if !seenConv && isSystemOrDeveloperRole(role) {
			sysMsgs = append(sysMsgs, m)
			totalSysTokens += estimateSingleMessageTokens(m)
		} else {
			seenConv = true
			convMsgs = append(convMsgs, m)
			totalConvTokens += estimateSingleMessageTokens(m)
			if role == "user" {
				lastUserSnapshot = m
			}
		}
	}

	hadConvOriginally := len(convMsgs) > 0
	totalPromptTokens := localBaseTemplateTokens + totalSysTokens + totalToolTokens + totalConvTokens

	if totalPromptTokens > promptBudget && len(convMsgs) > 0 {
		var turnGroups [][]map[string]any
		var groupTokens []int
		var curGroup []map[string]any
		curTok := 0
		for _, m := range convMsgs {
			role := strings.TrimSpace(asString(m["role"]))
			if role == "user" || len(curGroup) == 0 {
				if len(curGroup) > 0 {
					turnGroups = append(turnGroups, curGroup)
					groupTokens = append(groupTokens, curTok)
				}
				curGroup = nil
				curTok = 0
			}
			curGroup = append(curGroup, m)
			curTok += estimateSingleMessageTokens(m)
		}
		if len(curGroup) > 0 {
			turnGroups = append(turnGroups, curGroup)
			groupTokens = append(groupTokens, curTok)
		}

		for totalPromptTokens > promptBudget && len(turnGroups) > 1 {
			dropped := groupTokens[0]
			turnGroups = turnGroups[1:]
			groupTokens = groupTokens[1:]
			totalConvTokens -= dropped
			totalPromptTokens -= dropped
		}

		if totalPromptTokens > promptBudget && len(turnGroups) == 1 {
			lastGroup := turnGroups[0]
			for totalPromptTokens > promptBudget && len(lastGroup) > 3 {
				dropStart := 0
				if strings.TrimSpace(asString(lastGroup[0]["role"])) == "user" {
					dropStart = 1
				}
				if dropStart >= len(lastGroup)-1 {
					break
				}
				dropEnd := dropStart + 1
				for dropEnd < len(lastGroup) && strings.TrimSpace(asString(lastGroup[dropEnd]["role"])) == "tool" {
					dropEnd++
				}
				if dropEnd >= len(lastGroup) {
					break
				}
				droppedToks := 0
				for k := dropStart; k < dropEnd; k++ {
					droppedToks += estimateSingleMessageTokens(lastGroup[k])
				}
				lastGroup = append(lastGroup[:dropStart], lastGroup[dropEnd:]...)
				totalConvTokens -= droppedToks
				totalPromptTokens -= droppedToks
			}
			turnGroups[0] = lastGroup

			// Truncate large tool outputs inside the surviving turn group.
			if totalPromptTokens > promptBudget {
				for _, m := range lastGroup {
					if totalPromptTokens <= promptBudget {
						break
					}
					if strings.TrimSpace(asString(m["role"])) == "tool" {
						before := estimateSingleMessageTokens(m)
						excess := totalPromptTokens - promptBudget
						targetToks := before - excess
						if targetToks < 96 {
							targetToks = 96
						}
						maxChars := (targetToks - localPerMessageOverheadTokens) * 5 / 2
						if maxChars < 200 {
							maxChars = 200
						}
						truncateSingleMessageContent(m, maxChars, false)
						after := estimateSingleMessageTokens(m)
						totalConvTokens -= (before - after)
						totalPromptTokens -= (before - after)
					}
				}
			}

			// Truncate surviving user message while preserving <USER_REQUEST>.
			if totalPromptTokens > promptBudget {
				for k := len(lastGroup) - 1; k >= 0; k-- {
					if totalPromptTokens <= promptBudget {
						break
					}
					m := lastGroup[k]
					if strings.TrimSpace(asString(m["role"])) == "user" {
						before := estimateSingleMessageTokens(m)
						otherToks := totalPromptTokens - before
						if otherToks < 0 {
							otherToks = 0
						}
						availToks := promptBudget - otherToks
						if availToks < 128 {
							availToks = 128
						}
						maxChars := (availToks - localPerMessageOverheadTokens - 24) * 5 / 2
						if maxChars < 128 {
							maxChars = 128
						}
						truncateSingleMessageContent(m, maxChars, true)
						after := estimateSingleMessageTokens(m)
						totalConvTokens -= (before - after)
						totalPromptTokens -= (before - after)
					}
				}
			}
		}

		convMsgs = convMsgs[:0]
		for _, g := range turnGroups {
			convMsgs = append(convMsgs, g...)
		}

		// Emergency fallback: drop tools if system + tools alone leave < 256 tokens of room.
		if totalPromptTokens > promptBudget &&
			(localBaseTemplateTokens+totalSysTokens+totalToolTokens+256 > promptBudget) &&
			len(tools) > 0 {
			for totalPromptTokens > promptBudget && len(tools) > 0 {
				lastIdx := len(tools) - 1
				tools = tools[:lastIdx]
				popped := 0
				if lastIdx < len(toolTokenCache) {
					popped = toolTokenCache[lastIdx]
					toolTokenCache = toolTokenCache[:lastIdx]
				}
				totalToolTokens -= popped
				totalPromptTokens -= popped
			}
			if len(tools) == 0 {
				cleanupToolChoiceAfterEmptyTools(oaiReq)
				tools = nil
			} else {
				oaiReq["tools"] = tools
				if forcedToolName != "" && !isSingleForcedTool(tools, forcedToolName) {
					if tcObj, ok := oaiReq["tool_choice"].(map[string]any); ok {
						if tcFn, ok := tcObj["function"].(map[string]any); ok && strings.TrimSpace(asString(tcFn["name"])) == forcedToolName {
							oaiReq["tool_choice"] = "auto"
						}
					}
				}
			}
		}
	}

	if hadConvOriginally {
		for len(convMsgs) > 1 && strings.TrimSpace(asString(convMsgs[0]["role"])) != "user" {
			convMsgs = convMsgs[1:]
		}
		if len(convMsgs) == 0 {
			if lastUserSnapshot != nil {
				convMsgs = append(convMsgs, lastUserSnapshot)
			} else {
				convMsgs = append(convMsgs, map[string]any{"role": "user", "content": "Continue."})
			}
		} else if strings.TrimSpace(asString(convMsgs[0]["role"])) != "user" {
			convMsgs = append([]map[string]any{{"role": "user", "content": "Continue."}}, convMsgs...)
		}
	}

	if messages != nil {
		rebuilt := make([]any, 0, len(sysMsgs)+len(convMsgs))
		for _, m := range sysMsgs {
			rebuilt = append(rebuilt, m)
		}
		for _, m := range convMsgs {
			rebuilt = append(rebuilt, m)
		}
		oaiReq["messages"] = rebuilt
		SanitizeOpenAIMessages(oaiReq)
		if hadConvOriginally {
			afterSan, _ := oaiReq["messages"].([]any)
			nonSysCount := 0
			firstNonSysIdx := -1
			for i, raw := range afterSan {
				if m, ok := raw.(map[string]any); ok && !isSystemOrDeveloperRole(strings.TrimSpace(asString(m["role"]))) {
					if firstNonSysIdx < 0 {
						firstNonSysIdx = i
					}
					nonSysCount++
				}
			}
			if nonSysCount == 0 {
				fallback := lastUserSnapshot
				if fallback == nil {
					fallback = map[string]any{"role": "user", "content": "Continue."}
				}
				oaiReq["messages"] = append(afterSan, fallback)
			} else if firstNonSysIdx >= 0 {
				if m, ok := afterSan[firstNonSysIdx].(map[string]any); ok && strings.TrimSpace(asString(m["role"])) != "user" {
					fixed := make([]any, 0, len(afterSan)+1)
					fixed = append(fixed, afterSan[:firstNonSysIdx]...)
					fixed = append(fixed, map[string]any{"role": "user", "content": "Continue."})
					fixed = append(fixed, afterSan[firstNonSysIdx:]...)
					oaiReq["messages"] = fixed
				}
			}
		}
	}

	// Stage C4: always clamp max_tokens so llama-server never overflows n_ctx.
	requestedOut, _ := asInt(oaiReq["max_tokens"])
	finalEst := estimateOpenAIPromptTokens(oaiReq)
	remainingCtx := contextWindowTokens - finalEst - localOverflowReserve
	minOutFloor := 256
	if contextWindowTokens >= 4096 {
		minOutFloor = 512
	}
	if remainingCtx < minOutFloor {
		remainingCtx = minOutFloor
	}
	defaultOutCap := contextWindowTokens / 4
	if defaultOutCap < 256 {
		defaultOutCap = 256
	}
	if defaultOutCap > 4096 {
		defaultOutCap = 4096
	}
	if requestedOut > 0 {
		if remainingCtx < requestedOut {
			oaiReq["max_tokens"] = remainingCtx
		}
	} else {
		capOut := defaultOutCap
		if remainingCtx < capOut {
			capOut = remainingCtx
		}
		oaiReq["max_tokens"] = capOut
	}
}

// EstimateCompactedLocalGeminiTokens estimates tokens for a CloudCode countTokens
// request targeting a compacted local model.
func EstimateCompactedLocalGeminiTokens(reqObj map[string]any, localCtx int) int {
	if reqObj == nil {
		return 1
	}
	inner := reqObj
	if sub, ok := reqObj["request"].(map[string]any); ok && sub != nil {
		inner = sub
	}
	ctx := localCtx
	if ctx <= 0 {
		ctx = defaultLocalContextTokens
	}
	sysCap := ctx * 30 / 100
	if sysCap < 256 {
		sysCap = 256
	}
	toolsCap := ctx * 35 / 100
	if toolsCap < 256 {
		toolsCap = 256
	}

	sysTokens := 0
	sysNode := inner["systemInstruction"]
	if sysNode == nil {
		sysNode = inner["system_instruction"]
	}
	if sysNode != nil {
		sysChars := estimateStrippedSystemChars(sysNode, 0)
		if sysChars > 0 {
			sysTokens = (sysChars + 3) / 4
			if sysTokens < 1 {
				sysTokens = 1
			}
			if sysTokens > sysCap {
				sysTokens = sysCap
			}
		}
	}

	toolTokens := 0
	if toolsNode := inner["tools"]; toolsNode != nil {
		rawTools := EstimateApproxPromptTokens(toolsNode)
		toolTokens = rawTools
		if toolTokens > toolsCap {
			toolTokens = toolsCap
		}
	}

	contentTokens := 0
	if contentsNode := inner["contents"]; contentsNode != nil {
		contentTokens = EstimateApproxPromptTokens(contentsNode)
	} else if sysNode == nil && inner["tools"] == nil {
		contentTokens = EstimateApproxPromptTokens(inner)
	}

	total := sysTokens + toolTokens + contentTokens
	if total < 1 {
		return 1
	}
	return total
}

// ---------------------------------------------------------------------------
// Internal Local Compaction Helpers
// ---------------------------------------------------------------------------

func isSystemOrDeveloperRole(role string) bool {
	return role == "system" || role == "developer"
}

func isPriorityLocalTool(toolName string) bool {
	if toolName == "" {
		return false
	}
	lower := strings.ToLower(toolName)
	for _, key := range localPriorityToolKeys {
		if lower == key || strings.Contains(lower, key) {
			return true
		}
	}
	return false
}

func stripXMLBlock(text, tag string) string {
	if text == "" || tag == "" {
		return text
	}
	openPrefix := "<" + tag
	closeTag := "</" + tag + ">"
	var sb strings.Builder
	modified := false
	pos := 0
	n := len(text)
	for pos < n {
		rel := strings.Index(text[pos:], openPrefix)
		if rel < 0 {
			break
		}
		start := pos + rel
		afterName := start + len(openPrefix)
		if afterName >= n {
			break
		}
		next := text[afterName]
		if next != '>' && next != ' ' && next != '\t' && next != '\n' && next != '\r' {
			if !modified {
				sb.Grow(n)
				modified = true
			}
			sb.WriteString(text[pos:afterName])
			pos = afterName
			continue
		}
		openRel := strings.IndexByte(text[afterName:], '>')
		if openRel < 0 {
			break
		}
		openEnd := afterName + openRel
		closeRel := strings.Index(text[openEnd+1:], closeTag)
		if closeRel < 0 {
			break
		}
		closeIdx := openEnd + 1 + closeRel
		if !modified {
			sb.Grow(n)
			modified = true
		}
		sb.WriteString(text[pos:start])
		pos = closeIdx + len(closeTag)
	}
	if !modified {
		return text
	}
	sb.WriteString(text[pos:])
	out := sb.String()
	for strings.Contains(out, "\n\n\n") {
		out = strings.ReplaceAll(out, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(out)
}

func applySystemTagStrip(text string, tags []string) string {
	cur := text
	for _, tag := range tags {
		cur = stripXMLBlock(cur, tag)
	}
	return cur
}

func stripXMLTagsFromSystemMessages(messages []any, tags []string) {
	for _, rawMsg := range messages {
		msg, ok := rawMsg.(map[string]any)
		if !ok || msg == nil || !isSystemOrDeveloperRole(strings.TrimSpace(asString(msg["role"]))) {
			continue
		}
		switch content := msg["content"].(type) {
		case string:
			if updated := applySystemTagStrip(content, tags); updated != content {
				msg["content"] = updated
			}
		case []any:
			for _, rawPart := range content {
				if part, ok := rawPart.(map[string]any); ok {
					if orig, ok := part["text"].(string); ok {
						if updated := applySystemTagStrip(orig, tags); updated != orig {
							part["text"] = updated
						}
					}
				}
			}
		}
	}
}

func estimateStrippedSystemChars(node any, depth int) int {
	if node == nil || depth > 64 {
		return 0
	}
	switch v := node.(type) {
	case string:
		return utf8.RuneCountInString(applySystemTagStrip(v, localCompactStripTags))
	case map[string]any:
		sum := 0
		for _, val := range v {
			sum += estimateStrippedSystemChars(val, depth+1)
		}
		return sum
	case []any:
		sum := 0
		for _, item := range v {
			sum += estimateStrippedSystemChars(item, depth+1)
		}
		return sum
	default:
		return 0
	}
}

func truncateSchemaDescriptions(node any, maxLen, depth int) {
	if node == nil || maxLen < 4 || depth > 64 {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		if d, ok := v["description"].(string); ok && len(d) > maxLen {
			v["description"] = truncateASCIIPrefix(d, maxLen-3) + "..."
		}
		for k, val := range v {
			if k != "description" {
				truncateSchemaDescriptions(val, maxLen, depth+1)
			}
		}
	case []any:
		for _, item := range v {
			truncateSchemaDescriptions(item, maxLen, depth+1)
		}
	}
}

func truncateASCIIPrefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	// Walk back to a valid UTF-8 rune boundary.
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

func truncateWithMarker(text string, maxChars int) string {
	if maxChars <= 0 || len(text) <= maxChars {
		return text
	}
	if maxChars <= len(localTruncationMarker) {
		return truncateASCIIPrefix(text, maxChars)
	}
	return truncateASCIIPrefix(text, maxChars-len(localTruncationMarker)) + localTruncationMarker
}

func truncateUserTextPreservingRequest(text string, maxChars int) string {
	if maxChars <= 0 || len(text) <= maxChars {
		return text
	}
	reqIdx := strings.LastIndex(text, "<USER_REQUEST>")
	if reqIdx < 0 {
		lower := strings.ToLower(text)
		if len(lower) == len(text) {
			reqIdx = strings.LastIndex(lower, "<user_request>")
		}
	}
	if reqIdx < 0 {
		return truncateWithMarker(text, maxChars)
	}
	tail := text[reqIdx:]
	if len(tail)+len(localTailTruncationMarker) <= maxChars {
		headBudget := maxChars - len(tail) - len(localTailTruncationMarker)
		if headBudget >= 48 {
			return truncateASCIIPrefix(text, headBudget) + localTailTruncationMarker + tail
		}
		return strings.TrimSpace(localTailTruncationMarker) + "\n" + tail
	}
	if len(tail) <= maxChars {
		return tail
	}
	tagPrefix := "<USER_REQUEST>\n[... truncated ...]\n"
	if maxChars <= len(tagPrefix)+16 {
		start := len(tail) - maxChars
		for start < len(tail) && !utf8.RuneStart(tail[start]) {
			start++
		}
		return tail[start:]
	}
	keepTail := maxChars - len(tagPrefix)
	start := len(tail) - keepTail
	for start < len(tail) && !utf8.RuneStart(tail[start]) {
		start++
	}
	return tagPrefix + tail[start:]
}

func countSystemMessageChars(messages []any) int {
	total := 0
	for _, rawMsg := range messages {
		msg, ok := rawMsg.(map[string]any)
		if !ok || msg == nil || !isSystemOrDeveloperRole(strings.TrimSpace(asString(msg["role"]))) {
			continue
		}
		switch c := msg["content"].(type) {
		case string:
			total += len(c)
		case []any:
			for _, rawP := range c {
				if p, ok := rawP.(map[string]any); ok {
					if s, ok := p["text"].(string); ok {
						total += len(s)
					}
				}
			}
		}
	}
	return total
}

func truncateSystemMessages(messages []any, maxTotalChars int) {
	if maxTotalChars <= 0 {
		return
	}
	remaining := maxTotalChars
	for _, rawMsg := range messages {
		msg, ok := rawMsg.(map[string]any)
		if !ok || msg == nil || !isSystemOrDeveloperRole(strings.TrimSpace(asString(msg["role"]))) {
			continue
		}
		switch c := msg["content"].(type) {
		case string:
			if remaining <= 0 {
				msg["content"] = ""
			} else if len(c) > remaining {
				msg["content"] = truncateWithMarker(c, remaining)
				remaining = 0
			} else {
				remaining -= len(c)
			}
		case []any:
			for _, rawP := range c {
				if p, ok := rawP.(map[string]any); ok {
					if s, ok := p["text"].(string); ok {
						if remaining <= 0 {
							p["text"] = ""
						} else if len(s) > remaining {
							p["text"] = truncateWithMarker(s, remaining)
							remaining = 0
						} else {
							remaining -= len(s)
						}
					}
				}
			}
		}
	}
}

func truncateSingleMessageContent(msg map[string]any, maxChars int, preserveUserRequest bool) {
	if msg == nil || maxChars <= 0 {
		return
	}
	switch c := msg["content"].(type) {
	case string:
		if len(c) > maxChars {
			if preserveUserRequest {
				msg["content"] = truncateUserTextPreservingRequest(c, maxChars)
			} else {
				msg["content"] = truncateWithMarker(c, maxChars)
			}
		}
	case []any:
		reqPartIdx := -1
		if preserveUserRequest {
			for p := len(c) - 1; p >= 0; p-- {
				if part, ok := c[p].(map[string]any); ok {
					if s, ok := part["text"].(string); ok {
						if strings.Contains(s, "<USER_REQUEST>") || strings.Contains(strings.ToLower(s), "<user_request>") {
							reqPartIdx = p
							break
						}
					}
				}
			}
		}
		if reqPartIdx >= 0 {
			for p := range c {
				if part, ok := c[p].(map[string]any); ok {
					if s, ok := part["text"].(string); ok {
						if p == reqPartIdx {
							if len(s) > maxChars {
								part["text"] = truncateUserTextPreservingRequest(s, maxChars)
							}
						} else {
							part["text"] = ""
						}
					}
				}
			}
			return
		}
		remaining := maxChars
		for _, rawP := range c {
			if part, ok := rawP.(map[string]any); ok {
				if s, ok := part["text"].(string); ok {
					if remaining <= 0 {
						part["text"] = ""
					} else if len(s) > remaining {
						part["text"] = truncateWithMarker(s, remaining)
						remaining = 0
					} else {
						remaining -= len(s)
					}
				}
			}
		}
	}
}

func estimateJSONSerializedChars(node any, depth int) int {
	if node == nil || depth > 64 {
		return 4
	}
	switch v := node.(type) {
	case string:
		return len(v) + 2
	case map[string]any:
		sum := 2
		for k, val := range v {
			sum += len(k) + 4 + estimateJSONSerializedChars(val, depth+1)
		}
		return sum
	case []any:
		sum := 2
		for _, item := range v {
			sum += 1 + estimateJSONSerializedChars(item, depth+1)
		}
		return sum
	default:
		return 6
	}
}

func charsToLocalTokens(chars int) int {
	if chars <= 0 {
		return 0
	}
	// Calibrated ~3.5 chars/token for mixed prose/code/JSON so prompts aren't crushed.
	return (chars*2 + 6) / 7
}

func estimateSingleMessageTokens(msg any) int {
	if msg == nil {
		return 0
	}
	return localPerMessageOverheadTokens + charsToLocalTokens(estimateJSONSerializedChars(msg, 0))
}

func estimateSingleToolTokens(tool any) int {
	if tool == nil {
		return 0
	}
	return localPerToolOverheadTokens + charsToLocalTokens(estimateJSONSerializedChars(tool, 0))
}

func estimateOpenAIPromptTokens(oaiReq map[string]any) int {
	if oaiReq == nil {
		return 0
	}
	tokens := localBaseTemplateTokens
	if msgs, ok := oaiReq["messages"].([]any); ok {
		for _, m := range msgs {
			tokens += estimateSingleMessageTokens(m)
		}
	}
	if tools, ok := oaiReq["tools"].([]any); ok {
		for _, t := range tools {
			tokens += estimateSingleToolTokens(t)
		}
	}
	return tokens
}

func isSingleForcedTool(tools []any, forcedToolName string) bool {
	if len(tools) != 1 || forcedToolName == "" {
		return false
	}
	only, ok := tools[0].(map[string]any)
	if !ok || only == nil {
		return false
	}
	name := strings.TrimSpace(asString(only["name"]))
	if fn, ok := only["function"].(map[string]any); ok && fn != nil {
		name = strings.TrimSpace(asString(fn["name"]))
	}
	return forcedToolName == name
}

func cleanupToolChoiceAfterEmptyTools(oaiReq map[string]any) {
	delete(oaiReq, "tools")
	switch tc := oaiReq["tool_choice"].(type) {
	case string:
		if tc == "auto" || tc == "required" {
			delete(oaiReq, "tool_choice")
		}
	case map[string]any:
		delete(oaiReq, "tool_choice")
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

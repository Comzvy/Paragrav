package byok

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	// DefaultCloudMaxOutputTokens is the standard outbound max output token budget for
	// remote cloud models when a profile catalog holds a stale or unset limit.
	DefaultCloudMaxOutputTokens = 32768
	// MaxPublishedCatalogOutputTokens is the hard cap published to language_server's
	// fetchAvailableModels catalog (MaxTokenLimit = contextWindow - 40000 <= ctx - maxOutput).
	MaxPublishedCatalogOutputTokens = 32768
	// DefaultCommandCodeOutputTokens matches CommandCode's default outbound output budget.
	DefaultCommandCodeOutputTokens = 64000
	// MaxCloudOutboundOutputTokens bounds outbound remote output token requests.
	MaxCloudOutboundOutputTokens = 65536

	OutputLimitRecoveryMarker   = "[Output Limit Recovery]"
	OutputLimitRecoveryReminder = "\n\n[Output Limit Recovery] Your previous response attempt was discarded because combined reasoning and output exceeded the output token limit. Keep reasoning concise and do NOT batch multiple large write_file/edit_file calls in parallel in a single turn. Write or edit at most ONE file per turn (or split a very large file into smaller chunks across turns) so the complete tool call fits within the output limit."
)

// OutputLimitTracker remembers provider-rejected outbound max-output caps per profile+model
// so subsequent turns clamp directly instead of triggering repeated HTTP 400 retries.
type OutputLimitTracker struct {
	mu   sync.RWMutex
	caps map[string]int
}

func NewOutputLimitTracker() *OutputLimitTracker {
	return &OutputLimitTracker{caps: make(map[string]int)}
}

func outputLimitKey(profileID, modelID string) string {
	return strings.ToLower(strings.TrimSpace(profileID)) + "::" + strings.ToLower(strings.TrimSpace(modelID))
}

func (t *OutputLimitTracker) Get(profileID, modelID string) int {
	if t == nil {
		return 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.caps[outputLimitKey(profileID, modelID)]
}

func (t *OutputLimitTracker) RecordCap(profileID, modelID string, capTokens int) {
	if t == nil || capTokens < 256 {
		return
	}
	key := outputLimitKey(profileID, modelID)
	t.mu.Lock()
	defer t.mu.Unlock()
	prev, exists := t.caps[key]
	if !exists || capTokens < prev {
		t.caps[key] = capTokens
	}
}

// KnownMaxOutputCap returns a conservative known maximum output token limit for legacy
// provider models that reject larger requests, or 0 for modern models.
func KnownMaxOutputCap(modelID string) int {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	if m == "" {
		return 0
	}
	switch {
	case m == "gpt-4o" || strings.HasPrefix(m, "gpt-4o-") || m == "chatgpt-4o-latest":
		return 16384
	case strings.HasPrefix(m, "gpt-4-turbo") ||
		strings.HasPrefix(m, "gpt-4-0125") ||
		strings.HasPrefix(m, "gpt-4-1106") ||
		strings.HasPrefix(m, "gpt-4-vision") ||
		m == "gpt-4-0613" ||
		m == "gpt-4" ||
		strings.HasPrefix(m, "gpt-3.5-turbo"):
		return 4096
	case strings.HasPrefix(m, "claude-3-5-") || strings.HasPrefix(m, "claude-3.5-"):
		return 8192
	case strings.HasPrefix(m, "claude-3-opus") ||
		strings.HasPrefix(m, "claude-3-sonnet") ||
		strings.HasPrefix(m, "claude-3-haiku"):
		return 4096
	case m == "claude-opus-4-20250514" ||
		strings.HasPrefix(m, "claude-opus-4-0") ||
		strings.HasPrefix(m, "claude-opus-4-1"):
		return 32000
	default:
		return 0
	}
}

// ResolveEffectiveOutboundMaxTokens computes the effective outbound max output tokens
// for a remote candidate, preventing both starvation (stale 16384 discovery caps) and
// upstream validation rejections (context or known model caps).
func ResolveEffectiveOutboundMaxTokens(cand *ProfileSpec, actualModelID string, geminiReq map[string]any, learnedCap int) int {
	inner := geminiReq
	if geminiReq != nil {
		if reqMap, ok := geminiReq["request"].(map[string]any); ok && reqMap != nil {
			inner = reqMap
		}
	}

	reqMax := 0
	if inner != nil {
		if genCfg := firstMap(inner["generationConfig"], inner["generation_config"]); genCfg != nil {
			if v, ok := asInt(genCfg["maxOutputTokens"]); ok && v > 0 {
				reqMax = v
			} else if v, ok := asInt(genCfg["max_output_tokens"]); ok && v > 0 {
				reqMax = v
			}
		}
	}

	modelMax := 0
	modelCtx := 0
	if cand != nil && cand.RawJSON != nil {
		if models, ok := cand.RawJSON["models"].([]any); ok {
			target := strings.ToLower(strings.TrimSpace(actualModelID))
			for _, rawM := range models {
				m, ok := rawM.(map[string]any)
				if !ok {
					continue
				}
				if strings.ToLower(strings.TrimSpace(asString(m["modelId"]))) == target {
					if mt, ok := asInt(m["maxOutputTokens"]); ok && mt > 0 {
						modelMax = mt
					}
					if ctxTok, ok := asInt(m["maxTokens"]); ok && ctxTok > 0 {
						modelCtx = ctxTok
					}
					break
				}
			}
		}
	}

	desired := reqMax
	if modelMax > desired {
		desired = modelMax
	}

	proto := ""
	if cand != nil {
		proto = strings.ToLower(strings.TrimSpace(cand.WireProtocol))
	}
	floor := DefaultCloudMaxOutputTokens
	ceil := MaxCloudOutboundOutputTokens
	switch proto {
	case "commandcode":
		floor = DefaultCommandCodeOutputTokens
		ceil = commandCodeMaxResponseTokens
	case "anthropic":
		floor = DefaultCloudMaxOutputTokens
		ceil = 64000
	case "genai":
		floor = DefaultCloudMaxOutputTokens
		ceil = MaxCloudOutboundOutputTokens
	default:
		floor = DefaultCloudMaxOutputTokens
		ceil = MaxCloudOutboundOutputTokens
	}

	if desired < floor {
		desired = floor
	}
	if desired > ceil {
		desired = ceil
	}

	if modelCtx > 0 {
		ctxCap := modelCtx / 2
		if ctxCap < 4096 {
			ctxCap = 4096
		}
		if desired > ctxCap {
			desired = ctxCap
		}
	}

	if knownCap := KnownMaxOutputCap(actualModelID); knownCap > 0 && desired > knownCap {
		desired = knownCap
	}
	if learnedCap > 0 && desired > learnedCap {
		desired = learnedCap
	}
	return desired
}

// ApplyOutboundMaxOutputTokens clones geminiReq and sets generationConfig.maxOutputTokens
// (or snake_case equivalent) to maxOut without mutating the caller's map.
func ApplyOutboundMaxOutputTokens(geminiReq map[string]any, maxOut int) map[string]any {
	if geminiReq == nil || maxOut <= 0 {
		return geminiReq
	}
	cloned := make(map[string]any, len(geminiReq)+1)
	for k, v := range geminiReq {
		cloned[k] = v
	}
	cfgKey := "generationConfig"
	if _, hasSnake := cloned["generation_config"]; hasSnake {
		if _, hasCamel := cloned["generationConfig"]; !hasCamel {
			cfgKey = "generation_config"
		}
	}
	genCfg, ok := cloned[cfgKey].(map[string]any)
	if !ok || genCfg == nil {
		genCfg = map[string]any{}
	} else {
		clonedCfg := make(map[string]any, len(genCfg)+1)
		for k, v := range genCfg {
			clonedCfg[k] = v
		}
		genCfg = clonedCfg
	}
	cloned[cfgKey] = genCfg
	key := "maxOutputTokens"
	if cfgKey == "generation_config" {
		key = "max_output_tokens"
	}
	genCfg[key] = maxOut
	return cloned
}

// GetPayloadOutputTokenCap reads the current outbound max output tokens from a
// protocol-specific upstream payload.
func GetPayloadOutputTokenCap(proto string, payload map[string]any) int {
	if payload == nil {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "commandcode":
		if params := firstMap(payload["params"], nil); params != nil {
			if v, ok := asInt(params["max_tokens"]); ok && v > 0 {
				return v
			}
		}
		return 0
	case "openai_responses":
		if v, ok := asInt(payload["max_output_tokens"]); ok && v > 0 {
			return v
		}
		if v, ok := asInt(payload["max_tokens"]); ok && v > 0 {
			return v
		}
		return 0
	case "genai":
		if genCfg := firstMap(payload["generationConfig"], payload["generation_config"]); genCfg != nil {
			if v, ok := asInt(genCfg["maxOutputTokens"]); ok && v > 0 {
				return v
			}
			if v, ok := asInt(genCfg["max_output_tokens"]); ok && v > 0 {
				return v
			}
		}
		return 0
	case "anthropic":
		if v, ok := asInt(payload["max_tokens"]); ok && v > 0 {
			return v
		}
		return 0
	default:
		if v, ok := asInt(payload["max_completion_tokens"]); ok && v > 0 {
			return v
		}
		if v, ok := asInt(payload["max_tokens"]); ok && v > 0 {
			return v
		}
		return 0
	}
}

// ApplyPayloadOutputTokenCap updates outbound max output tokens on a protocol payload and
// adjusts Anthropic thinking.budget_tokens if needed so the retry remains valid.
func ApplyPayloadOutputTokenCap(proto string, payload map[string]any, newCap int) (prevCap int, changed bool) {
	if payload == nil || newCap <= 0 {
		return 0, false
	}
	prevCap = GetPayloadOutputTokenCap(proto, payload)
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "commandcode":
		params := firstMap(payload["params"], nil)
		if params == nil {
			params = map[string]any{}
			payload["params"] = params
		}
		params["max_tokens"] = newCap
	case "openai_responses":
		payload["max_output_tokens"] = newCap
		delete(payload, "max_tokens")
	case "genai":
		cfgKey := "generationConfig"
		if _, hasSnake := payload["generation_config"]; hasSnake {
			if _, hasCamel := payload["generationConfig"]; !hasCamel {
				cfgKey = "generation_config"
			}
		}
		genCfg := firstMap(payload[cfgKey], nil)
		if genCfg == nil {
			genCfg = map[string]any{}
			payload[cfgKey] = genCfg
		}
		if cfgKey == "generation_config" {
			genCfg["max_output_tokens"] = newCap
		} else {
			genCfg["maxOutputTokens"] = newCap
		}
	case "anthropic":
		payload["max_tokens"] = newCap
		if think := firstMap(payload["thinking"], nil); think != nil {
			if strings.EqualFold(asString(think["type"]), "enabled") {
				budget, _ := asInt(think["budget_tokens"])
				if budget >= newCap {
					if newCap <= 1024 {
						delete(payload, "thinking")
					} else {
						shrink := newCap / 2
						if shrink > 4096 {
							shrink = 4096
						}
						newBudget := newCap - shrink
						if newBudget < 1024 {
							newBudget = 1024
						}
						if newBudget >= newCap {
							delete(payload, "thinking")
						} else {
							clonedThink := make(map[string]any, len(think))
							for k, v := range think {
								clonedThink[k] = v
							}
							clonedThink["budget_tokens"] = newBudget
							payload["thinking"] = clonedThink
						}
					}
				}
			}
		}
	default:
		if _, hasComp := payload["max_completion_tokens"]; hasComp {
			payload["max_completion_tokens"] = newCap
			delete(payload, "max_tokens")
		} else {
			payload["max_tokens"] = newCap
			delete(payload, "max_completion_tokens")
		}
	}
	return prevCap, prevCap != newCap
}

var (
	outputTokenIntRe     = regexp.MustCompile(`(?:\d{1,3}(?:,\d{3})+|\d+)`)
	outputCapExplicitRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:<=|less than or equal to|at most|up to|max(?:imum)?(?:\s+(?:allowed|value|tokens?|limit|is|of))*\s*(?:[:=]\s*)?(?:is\s+)?)\s*(\d{1,3}(?:,\d{3})+|\d+)`),
		regexp.MustCompile(`(?i)(?:>|greater than|more than|above|exceed(?:s|ed)?|cannot exceed|must not exceed|higher than)\s+(\d{1,3}(?:,\d{3})+|\d+)`),
		regexp.MustCompile(`(?i)(?:range|between)\s*[\[\(]?\s*\d+\s*(?:,|and|\.\.)\s*(\d{1,3}(?:,\d{3})+|\d+)\s*[\]\)]?`),
		regexp.MustCompile(`(?i)limit(?:ed)?\s+to\s+(\d{1,3}(?:,\d{3})+|\d+)`),
		regexp.MustCompile(`(?i)supports?\s+(?:up to|at most)\s+(\d{1,3}(?:,\d{3})+|\d+)`),
		regexp.MustCompile(`(?i)(?:max_tokens|max_completion_tokens|max_output_tokens|maxoutputtokens|max output tokens|output tokens?|completion tokens?)[^0-9]{0,30}(?:is|of|=|:)\s*(\d{1,3}(?:,\d{3})+|\d+)`),
		regexp.MustCompile(`(?i)remaining context[^0-9]{0,40}(\d{1,3}(?:,\d{3})+|\d+)`),
		regexp.MustCompile(`(?i)context length[^0-9]{0,40}(?:\([^)]*?(\d{1,3}(?:,\d{3})+|\d+)\s+in[^)]*\)|(\d{1,3}(?:,\d{3})+|\d+))`),
	}
)

func parseOutputTokenNumber(s string) int {
	clean := strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if clean == "" {
		return 0
	}
	n, err := strconv.Atoi(clean)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// IsMaxOutputTokensValidationError reports whether an HTTP 400/422 response body describes
// an outbound max-output-token validation rejection rather than auth/quota/unsupported feature.
func IsMaxOutputTokensValidationError(status int, body string) bool {
	if status != 400 && status != 422 {
		return false
	}
	lower := strings.ToLower(body)
	hasMarker := false
	for _, marker := range []string{
		"max_tokens",
		"max_completion_tokens",
		"max_output_tokens",
		"maxoutputtokens",
		"max output tokens",
		"output token",
		"output_tokens",
		"completion tokens",
		"completion_tokens",
	} {
		if strings.Contains(lower, marker) {
			hasMarker = true
			break
		}
	}
	if !hasMarker {
		return false
	}
	for _, exclude := range []string{"required", "unsupported", "unknown parameter"} {
		if strings.Contains(lower, exclude) {
			return false
		}
	}
	return true
}

// ParseMaxOutputTokensLimitError inspects a 400/422 upstream error body and extracts a
// lower max-output-token limit, falling back to standard step-down tiers when the cap is
// clearly rejected as excessive.
func ParseMaxOutputTokensLimitError(status int, body string, currentMax int) (newLimit int, ok bool) {
	if !IsMaxOutputTokensValidationError(status, body) {
		return 0, false
	}
	if currentMax <= 0 {
		currentMax = MaxCloudOutboundOutputTokens
	}
	lower := strings.ToLower(body)

	// Pass 1: look for an explicit numeric cap in structured error phrasing.
	for _, re := range outputCapExplicitRes {
		matches := re.FindAllStringSubmatch(lower, -1)
		for _, m := range matches {
			for i := 1; i < len(m); i++ {
				if m[i] == "" {
					continue
				}
				n := parseOutputTokenNumber(m[i])
				if n >= 256 && n < currentMax {
					return n, true
				}
			}
		}
	}

	// Pass 2: find any standalone integer in the body that looks like a valid smaller cap
	// only when the message indicates max/output token limit rejection.
	limitRejected := false
	for _, cue := range []string{
		"too large",
		"too high",
		"exceed",
		"maximum",
		"greater than",
		"above",
		"more than",
		"out of range",
	} {
		if strings.Contains(lower, cue) {
			limitRejected = true
			break
		}
	}
	if !limitRejected {
		return 0, false
	}

	for _, matchStr := range outputTokenIntRe.FindAllString(lower, -1) {
		n := parseOutputTokenNumber(matchStr)
		if n >= 256 && n < currentMax {
			// Prefer values that match the output cap ceiling rather than tiny request fields.
			if n == 4096 || n == 8192 || n == 16384 || n == 32000 || n == 32768 || n == 64000 || n == 65536 || n < currentMax/2 {
				return n, true
			}
		}
	}

	// Pass 3: bounded step-down across standard tiers.
	if currentMax > 4096 {
		for _, tier := range []int{32768, 16384, 8192, 4096} {
			if tier < currentMax {
				return tier, true
			}
		}
	}
	return 0, false
}

var retriesRemainingRe = regexp.MustCompile(`(?i)retries remaining:\s*(\d+)`)

// DetectOutputTokenLimitRetry checks whether the latest turn in geminiReq is an engine
// retry caused by an output-token-limit discard. Only scans consecutive trailing
// non-"model" entries so historical recovered retries do not affect later turns.
func DetectOutputTokenLimitRetry(geminiReq map[string]any) (isRetry bool, retriesRemaining int) {
	if geminiReq == nil {
		return false, -1
	}
	inner := geminiReq
	if reqMap, ok := geminiReq["request"].(map[string]any); ok && reqMap != nil {
		inner = reqMap
	}
	contents, ok := inner["contents"].([]any)
	if !ok || len(contents) == 0 {
		return false, -1
	}
	retriesRemaining = -1
	for i := len(contents) - 1; i >= 0; i-- {
		turn, ok := contents[i].(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
		if role == "model" {
			break
		}
		parts, ok := turn["parts"].([]any)
		if !ok {
			continue
		}
		for _, rawPart := range parts {
			part, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			txt := strings.ToLower(asString(part["text"]))
			if txt == "" {
				continue
			}
			matched := strings.Contains(txt, "exceeded the output token limit") ||
				strings.Contains(txt, "please keep your reasoning and response shorter")
			if !matched {
				continue
			}
			isRetry = true
			if m := retriesRemainingRe.FindStringSubmatch(txt); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil {
					retriesRemaining = n
				}
			}
			return true, retriesRemaining
		}
	}
	return false, -1
}

// StepDownEffortForOutputRetry lowers reasoning effort during engine output-limit retries
// so reasoning tokens leave enough room for tool-call and response payloads.
func StepDownEffortForOutputRetry(effort string, retriesRemaining int, supported []string, hasSupported bool) string {
	norm := NormalizeEffortValue(effort)
	if norm == "" || norm == "none" {
		return norm
	}

	lowestAvailable := func() string {
		if hasSupported {
			canonical := CanonicalizeEfforts(supported)
			if len(canonical) == 0 {
				return ""
			}
			return canonical[0]
		}
		return "none"
	}

	stepDownOne := func(tier string) string {
		switch NormalizeEffortValue(tier) {
		case "max", "xhigh":
			return "high"
		case "high":
			return "medium"
		case "medium":
			return "low"
		case "low":
			if !hasSupported {
				return "none"
			}
			for _, s := range CanonicalizeEfforts(supported) {
				if s == "none" {
					return "none"
				}
			}
			return lowestAvailable()
		default:
			return lowestAvailable()
		}
	}

	target := norm
	switch {
	case retriesRemaining >= 3:
		target = stepDownOne(norm)
	case retriesRemaining == 2:
		// Cap at "low" (or lower if currently already below low).
		order := map[string]int{"none": 0, "minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6}
		if order[norm] > order["low"] {
			target = "low"
			if hasSupported && !containsEffort(supported, target) {
				target = lowestAvailable()
			}
		}
	case retriesRemaining <= 1: // includes -1 when unknown
		if !hasSupported || containsEffort(supported, "none") {
			target = "none"
		} else {
			target = lowestAvailable()
		}
	}

	if target == "" {
		return ""
	}
	if hasSupported {
		return ClampEffortForSupported(target, supported, true)
	}
	return NormalizeEffortValue(target)
}

func containsEffort(list []string, want string) bool {
	for _, item := range list {
		if NormalizeEffortValue(item) == want {
			return true
		}
	}
	return false
}

// ApplyOutputLimitRecoveryReminder clones geminiReq (and wrapped request map if present)
// and appends the recovery reminder to systemInstruction/system_instruction idempotently.
func ApplyOutputLimitRecoveryReminder(geminiReq map[string]any) map[string]any {
	if geminiReq == nil {
		return nil
	}
	clonedOuter := make(map[string]any, len(geminiReq)+1)
	for k, v := range geminiReq {
		clonedOuter[k] = v
	}
	target := clonedOuter
	if inner, ok := clonedOuter["request"].(map[string]any); ok && inner != nil {
		clonedInner := make(map[string]any, len(inner)+1)
		for k, v := range inner {
			clonedInner[k] = v
		}
		clonedOuter["request"] = clonedInner
		target = clonedInner
	}

	sysKey := "systemInstruction"
	if _, hasSnake := target["system_instruction"]; hasSnake {
		if _, hasCamel := target["systemInstruction"]; !hasCamel {
			sysKey = "system_instruction"
		}
	}

	sysMap, ok := target[sysKey].(map[string]any)
	if !ok || sysMap == nil {
		target[sysKey] = map[string]any{
			"parts": []any{
				map[string]any{"text": strings.TrimSpace(OutputLimitRecoveryReminder)},
			},
		}
		return clonedOuter
	}

	clonedSys := make(map[string]any, len(sysMap)+1)
	for k, v := range sysMap {
		clonedSys[k] = v
	}
	target[sysKey] = clonedSys

	rawParts, _ := clonedSys["parts"].([]any)
	parts := make([]any, len(rawParts))
	copy(parts, rawParts)

	// Deduplicate if marker already present.
	for _, rawPart := range parts {
		if part, ok := rawPart.(map[string]any); ok {
			if strings.Contains(asString(part["text"]), OutputLimitRecoveryMarker) {
				return clonedOuter
			}
		}
	}

	// Append to last text part if available, otherwise add a new text part.
	for i := len(parts) - 1; i >= 0; i-- {
		if part, ok := parts[i].(map[string]any); ok {
			if txt, hasText := part["text"]; hasText && txt != nil {
				clonedPart := make(map[string]any, len(part)+1)
				for k, v := range part {
					clonedPart[k] = v
				}
				clonedPart["text"] = asString(txt) + OutputLimitRecoveryReminder
				parts[i] = clonedPart
				clonedSys["parts"] = parts
				return clonedOuter
			}
		}
	}

	parts = append(parts, map[string]any{"text": strings.TrimSpace(OutputLimitRecoveryReminder)})
	clonedSys["parts"] = parts
	return clonedOuter
}

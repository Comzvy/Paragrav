package byok

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Wire translation limits and vision estimation constants.
const (
	MaxSSELineBytes           = 16 * 1024 * 1024
	MaxSchemaNestingDepth     = 32
	visionImageFlatTokens     = 258
	maxPendingStreamToolCalls = 1024
	maxStreamToolArgsBytes    = MaxSSELineBytes
)

// StreamOptions configures SSE translation stream limits and fallback token synthesis.
type StreamOptions struct {
	ApproxPromptTokens int
	MaxLineBytes       int
}

// EventEmitter receives translated CloudCode SSE event wrappers (`{"response": ...}`).
type EventEmitter func(event map[string]any) error

type toolCallIDTracker struct {
	queues map[string][]string
	latest map[string]string
}

func newToolCallIDTracker() *toolCallIDTracker {
	return &toolCallIDTracker{
		queues: make(map[string][]string),
		latest: make(map[string]string),
	}
}

func (t *toolCallIDTracker) recordCall(name, callID string) {
	if name == "" || callID == "" {
		return
	}
	t.queues[name] = append(t.queues[name], callID)
	t.latest[name] = callID
}

func (t *toolCallIDTracker) resolveResponseID(name, explicitID string) string {
	if explicitID != "" {
		if q := t.queues[name]; len(q) > 0 {
			for i, id := range q {
				if id == explicitID {
					t.queues[name] = append(q[:i], q[i+1:]...)
					break
				}
			}
		}
		return explicitID
	}
	if q := t.queues[name]; len(q) > 0 {
		head := q[0]
		t.queues[name] = q[1:]
		return head
	}
	return t.latest[name]
}

// EstimateApproxPromptTokens estimates prompt tokens for fallback usage synthesis and countTokens,
// excluding raw base64 image payloads (charging a flat 258 vision tokens per image).
func EstimateApproxPromptTokens(payload any) int {
	if payload == nil {
		return 0
	}
	textChars := 0
	denseChars := 0
	imageTokens := 0

	var walk func(node any, depth int)
	walk = func(node any, depth int) {
		if node == nil || depth > 64 {
			return
		}
		switch v := node.(type) {
		case string:
			if strings.HasPrefix(v, "data:image/") && strings.Contains(v, ";base64,") {
				imageTokens += visionImageFlatTokens
			} else {
				runes := utf8.RuneCountInString(v)
				textChars += runes
				if v != "" {
					for _, r := range v {
						if r > 127 || (r < 32 && r != '\n' && r != '\r' && r != '\t') {
							denseChars += 2
						} else if strings.ContainsRune("{}[]()<>\";\\=|&!?", r) {
							denseChars++
						}
					}
				}
			}
		case bool:
			if v {
				textChars += 4
			} else {
				textChars += 5
			}
		case float64, float32, int, int64, int32, uint, uint64, json.Number:
			textChars += len(fmt.Sprint(v))
		case []any:
			for _, item := range v {
				walk(item, depth+1)
			}
		case map[string]any:
			// Gemini inlineData / inline_data base64 blob
			_, hasMime := v["mimeType"].(string)
			_, hasMimeSnake := v["mime_type"].(string)
			if (hasMime || hasMimeSnake) && len(asString(v["data"])) > 0 {
				imageTokens += visionImageFlatTokens
				return
			}
			// Anthropic base64 image source
			if asString(v["type"]) == "base64" && len(asString(v["data"])) > 0 {
				imageTokens += visionImageFlatTokens
				return
			}
			// OpenAI image_url with data: base64 URI
			if asString(v["type"]) == "image_url" {
				if imgURL, ok := v["image_url"].(map[string]any); ok {
					if strings.HasPrefix(asString(imgURL["url"]), "data:") {
						imageTokens += visionImageFlatTokens
						return
					}
				}
			}
			for k, val := range v {
				if k == "inlineData" || k == "inline_data" {
					if m, ok := val.(map[string]any); ok && len(asString(m["data"])) > 0 {
						imageTokens += visionImageFlatTokens
						continue
					}
				}
				walk(val, depth+1)
			}
		}
	}

	// Match metadata or envelope fields only; skip large base64 blobs. If both
	// systemInstruction and tools/contents exist, only count the inner request payload
	// to avoid inflating rough estimates with wrapper keys.
	walk(payload, 0)
	if textChars == 0 && imageTokens == 0 {
		return 1
	}
	base := (textChars + 3) / 4
	if textChars > 0 {
		// Add a modest extra allowance for dense code/JSON punctuation and non-ASCII UTF-8 characters
		// (typically ~2.5-3.5 chars/token) while preserving plain ASCII prose at ~4 chars/token.
		denseRatio := float64(denseChars) / float64(textChars)
		if denseRatio > 0.12 {
			factor := 1.0 + math.Min(0.35, (denseRatio-0.12)*0.5)
			adj := int(math.Round(float64(base) * factor))
			if adj > base {
				base = adj
			}
		}
	}
	est := base + imageTokens
	if est < 1 {
		return 1
	}
	return est
}

func isPDFMime(mime string) bool {
	m := strings.ToLower(strings.TrimSpace(mime))
	return m == "application/pdf" || strings.HasSuffix(m, "/pdf")
}

func normalizeOpenAIReasoningEffort(effort, modelID string) string {
	norm := NormalizeEffortValue(effort)
	if norm == "" {
		return ""
	}
	if isOpenAIOSeriesStrictModel(modelID) {
		switch norm {
		case "minimal":
			return "low"
		case "xhigh", "max":
			return "high"
		}
	}
	if norm == "max" {
		return "high"
	}
	if norm == "none" && modelRejectsNoneEffort(modelID) {
		return ""
	}
	return norm
}

func extractOpenRouterReasoningDetails(msg map[string]any) []any {
	if msg == nil {
		return nil
	}
	if rd, ok := msg["reasoning_details"].([]any); ok && len(rd) > 0 {
		return rd
	}
	return nil
}

// NormalizeJSONSchemaType converts Gemini uppercase schema types into JSON Schema lowercase types.
func NormalizeJSONSchemaType(rawType string) string {
	t := strings.TrimSpace(rawType)
	if t == "" {
		return ""
	}
	switch strings.ToUpper(t) {
	case "OBJECT":
		return "object"
	case "STRING":
		return "string"
	case "NUMBER":
		return "number"
	case "INTEGER":
		return "integer"
	case "BOOLEAN":
		return "boolean"
	case "ARRAY":
		return "array"
	case "NULL":
		return "null"
	case "TYPE_UNSPECIFIED":
		return "string"
	default:
		return strings.ToLower(t)
	}
}

const (
	schemaMinInt64Float = -9223372036854775808.0 // -2^63
	schemaMaxInt64Float = 9223372036854775808.0  //  2^63 (strict upper bound for float64 -> int64)
)

// NormalizeSchemaTypes recursively normalizes Gemini protobuf JSON Schema nodes for
// strict OpenAI/Anthropic/llama.cpp validators: lowercases schema types, strips Gemini-only
// keys (`nullable`, `propertyOrdering`) and proto numeric/enum `format` values, coerces
// proto3-stringified int64/numeric bounds (`maxItems`, `minItems`, `maxLength`, `minLength`,
// `maxProperties`, `minProperties`, `minimum`, `maximum`, `exclusiveMinimum`,
// `exclusiveMaximum`, `multipleOf`), drops conflicting `min > max` bounds, strips
// prototype-polluting keys, and enforces MaxSchemaNestingDepth (32).
func NormalizeSchemaTypes(node any, depth int) (any, error) {
	return normalizeSchemaTypesRec(node, false, depth)
}

func normalizeSchemaTypesRec(node any, isPropertiesMap bool, depth int) (any, error) {
	if depth > MaxSchemaNestingDepth {
		return nil, fmt.Errorf("Tool schema nesting depth exceeded %d", MaxSchemaNestingDepth)
	}
	switch v := node.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			norm, err := normalizeSchemaTypesRec(item, false, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = norm
		}
		return out, nil
	case map[string]any:
		dst := make(map[string]any, len(v))
		for k, val := range v {
			if IsDangerousPropKey(k) {
				continue
			}
			if isPropertiesMap {
				norm, err := normalizeSchemaTypesRec(val, false, depth+1)
				if err != nil {
					return nil, err
				}
				dst[k] = norm
				continue
			}
			switch k {
			case "type":
				if s, ok := val.(string); ok {
					dst[k] = NormalizeJSONSchemaType(s)
					continue
				}
			case "nullable", "propertyOrdering", "property_ordering":
				// Omit Gemini-specific schema flags when forwarding to strict OpenAI/Anthropic/llama.cpp schemas.
				continue
			case "format":
				if s, ok := val.(string); ok {
					switch strings.ToLower(strings.TrimSpace(s)) {
					case "enum", "int32", "int64", "uint32", "uint64", "float", "double":
						continue
					}
					dst[k] = s
					continue
				}
			case "maxItems", "minItems", "maxLength", "minLength", "maxProperties", "minProperties":
				if parsed, ok := parseSchemaNonNegativeInt64(val); ok {
					dst[k] = parsed
				}
				continue
			case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf":
				if parsed, fVal, ok := parseSchemaFiniteNumber(val); ok {
					if k != "multipleOf" || fVal > 0 {
						dst[k] = parsed
					}
				}
				continue
			case "properties", "$defs", "definitions":
				if sub, ok := val.(map[string]any); ok {
					norm, err := normalizeSchemaTypesRec(sub, true, depth+1)
					if err != nil {
						return nil, err
					}
					dst[k] = norm
					continue
				}
			}
			norm, err := normalizeSchemaTypesRec(val, false, depth+1)
			if err != nil {
				return nil, err
			}
			dst[k] = norm
		}
		if !isPropertiesMap {
			dropConflictingSchemaMaxIntBound(dst, "minItems", "maxItems")
			dropConflictingSchemaMaxIntBound(dst, "minLength", "maxLength")
			dropConflictingSchemaMaxIntBound(dst, "minProperties", "maxProperties")
			dropConflictingSchemaMaxFloatBound(dst, "minimum", "maximum")
		}
		return dst, nil
	default:
		return node, nil
	}
}

func dropConflictingSchemaMaxIntBound(obj map[string]any, minKey, maxKey string) {
	minRaw, hasMin := obj[minKey]
	maxRaw, hasMax := obj[maxKey]
	if !hasMin || !hasMax {
		return
	}
	minVal, okMin := minRaw.(int64)
	maxVal, okMax := maxRaw.(int64)
	if okMin && okMax && minVal > maxVal {
		delete(obj, maxKey)
	}
}

func dropConflictingSchemaMaxFloatBound(obj map[string]any, minKey, maxKey string) {
	minRaw, hasMin := obj[minKey]
	maxRaw, hasMax := obj[maxKey]
	if !hasMin || !hasMax {
		return
	}
	_, minVal, okMin := parseSchemaFiniteNumber(minRaw)
	_, maxVal, okMax := parseSchemaFiniteNumber(maxRaw)
	if okMin && okMax && minVal > maxVal {
		delete(obj, maxKey)
	}
}

func parseSchemaNonNegativeInt64(v any) (int64, bool) {
	if v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		if n >= 0 {
			return int64(n), true
		}
		return 0, false
	case int8:
		if n >= 0 {
			return int64(n), true
		}
		return 0, false
	case int16:
		if n >= 0 {
			return int64(n), true
		}
		return 0, false
	case int32:
		if n >= 0 {
			return int64(n), true
		}
		return 0, false
	case int64:
		if n >= 0 {
			return n, true
		}
		return 0, false
	case uint:
		if uint64(n) <= math.MaxInt64 {
			return int64(n), true
		}
		return 0, false
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	case uint64:
		if n <= math.MaxInt64 {
			return int64(n), true
		}
		return 0, false
	case float32:
		d := float64(n)
		if math.IsNaN(d) || math.IsInf(d, 0) || d < 0 || d >= schemaMaxInt64Float || math.Trunc(d) != d {
			return 0, false
		}
		return int64(d), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n >= schemaMaxInt64Float || math.Trunc(n) != n {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		return parseSchemaNonNegativeInt64String(n.String())
	case string:
		return parseSchemaNonNegativeInt64String(n)
	default:
		return 0, false
	}
}

func parseSchemaNonNegativeInt64String(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n >= 0 {
			return n, true
		}
		return 0, false
	}
	d, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(d) || math.IsInf(d, 0) || d < 0 || d >= schemaMaxInt64Float || math.Trunc(d) != d {
		return 0, false
	}
	return int64(d), true
}

func parseSchemaFiniteNumber(v any) (any, float64, bool) {
	if v == nil {
		return nil, 0, false
	}
	switch n := v.(type) {
	case int:
		return int64(n), float64(n), true
	case int8:
		return int64(n), float64(n), true
	case int16:
		return int64(n), float64(n), true
	case int32:
		return int64(n), float64(n), true
	case int64:
		return n, float64(n), true
	case uint:
		if uint64(n) <= math.MaxInt64 {
			return int64(n), float64(n), true
		}
		return float64(n), float64(n), true
	case uint8:
		return int64(n), float64(n), true
	case uint16:
		return int64(n), float64(n), true
	case uint32:
		return int64(n), float64(n), true
	case uint64:
		if n <= math.MaxInt64 {
			return int64(n), float64(n), true
		}
		return float64(n), float64(n), true
	case float32:
		d := float64(n)
		if math.IsNaN(d) || math.IsInf(d, 0) {
			return nil, 0, false
		}
		if math.Trunc(d) == d && d >= schemaMinInt64Float && d < schemaMaxInt64Float {
			return int64(d), d, true
		}
		return d, d, true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, 0, false
		}
		if math.Trunc(n) == n && n >= schemaMinInt64Float && n < schemaMaxInt64Float {
			return int64(n), n, true
		}
		return n, n, true
	case json.Number:
		return parseSchemaFiniteNumberString(n.String())
	case string:
		return parseSchemaFiniteNumberString(n)
	default:
		return nil, 0, false
	}
}

func parseSchemaFiniteNumberString(raw string) (any, float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, 0, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, float64(n), true
	}
	d, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(d) || math.IsInf(d, 0) {
		return nil, 0, false
	}
	if math.Trunc(d) == d && d >= schemaMinInt64Float && d < schemaMaxInt64Float {
		return int64(d), d, true
	}
	return d, d, true
}

func extractPartsText(parts []any) string {
	if len(parts) == 0 {
		return ""
	}
	var pieces []string
	for _, item := range parts {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if asBool(p["thought"], false) {
			continue
		}
		if txt, ok := p["text"].(string); ok && txt != "" {
			pieces = append(pieces, txt)
		}
	}
	return strings.Join(pieces, "\n")
}

func sanitizeToolCallID(rawID, fallbackPrefix string, seq int) string {
	id := strings.TrimSpace(rawID)
	var cleaned string
	if id == "" {
		cleaned = fmt.Sprintf("%s_%d", fallbackPrefix, seq)
	} else {
		var b strings.Builder
		b.Grow(len(id))
		for i := 0; i < len(id); i++ {
			c := id[i]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
				b.WriteByte(c)
			} else {
				b.WriteByte('_')
			}
		}
		cleaned = b.String()
		if cleaned == "" {
			cleaned = fmt.Sprintf("%s_%d", fallbackPrefix, seq)
		}
	}
	// OpenAI API enforces a 40-character maximum on tool_call_id.
	if len(cleaned) > 40 {
		sum := sha256.Sum256([]byte(cleaned))
		cleaned = cleaned[:31] + "_" + hex.EncodeToString(sum[:4])
	}
	return cleaned
}

func stringifyToolResponse(respObj any) string {
	if respObj == nil {
		return "{}"
	}
	if s, ok := respObj.(string); ok {
		return s
	}
	b, err := marshalJSONNoEscape(respObj)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func safeParseJSONObject(rawStr string) map[string]any {
	if strings.TrimSpace(rawStr) == "" {
		return map[string]any{}
	}
	var parsed any
	if err := json.Unmarshal([]byte(rawStr), &parsed); err != nil {
		return map[string]any{}
	}
	if m, ok := parsed.(map[string]any); ok && m != nil {
		return m
	}
	return map[string]any{}
}

// parseStrictJSONObject parses raw tool-call arguments as a JSON object. Empty input is treated
// as an empty object; malformed non-empty JSON returns ok=false so callers can avoid invoking
// tools with bogus empty arguments.
func parseStrictJSONObject(rawStr string) (map[string]any, bool) {
	trimmed := strings.TrimSpace(rawStr)
	if trimmed == "" {
		return map[string]any{}, true
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return nil, false
	}
	m, ok := parsed.(map[string]any)
	if !ok || m == nil {
		return nil, false
	}
	return m, true
}

func geminiToOpenAIToolChoice(req map[string]any) any {
	if req == nil {
		return nil
	}
	toolCfg := firstMap(req["toolConfig"], req["tool_config"])
	if toolCfg == nil {
		return nil
	}
	fcc := firstMap(toolCfg["functionCallingConfig"], toolCfg["function_calling_config"])
	if fcc == nil {
		return nil
	}
	switch strings.ToUpper(strings.TrimSpace(asString(fcc["mode"]))) {
	case "NONE":
		return "none"
	case "AUTO":
		return "auto"
	case "ANY":
		allowed := firstSlice(fcc["allowedFunctionNames"], fcc["allowed_function_names"])
		if len(allowed) == 1 {
			if onlyFn := strings.TrimSpace(asString(allowed[0])); onlyFn != "" {
				return map[string]any{
					"type":     "function",
					"function": map[string]any{"name": onlyFn},
				}
			}
		}
		return "required"
	default:
		return nil
	}
}

func geminiToAnthropicToolChoice(req map[string]any) any {
	if req == nil {
		return nil
	}
	toolCfg := firstMap(req["toolConfig"], req["tool_config"])
	if toolCfg == nil {
		return nil
	}
	fcc := firstMap(toolCfg["functionCallingConfig"], toolCfg["function_calling_config"])
	if fcc == nil {
		return nil
	}
	switch strings.ToUpper(strings.TrimSpace(asString(fcc["mode"]))) {
	case "NONE":
		return map[string]any{"type": "none"}
	case "AUTO":
		return map[string]any{"type": "auto"}
	case "ANY":
		allowed := firstSlice(fcc["allowedFunctionNames"], fcc["allowed_function_names"])
		if len(allowed) == 1 {
			if onlyFn := strings.TrimSpace(asString(allowed[0])); onlyFn != "" {
				return map[string]any{"type": "tool", "name": onlyFn}
			}
		}
		return map[string]any{"type": "any"}
	default:
		return nil
	}
}

func geminiToOpenAIResponseFormat(req map[string]any) map[string]any {
	if req == nil {
		return nil
	}
	genCfg := firstMap(req["generationConfig"], req["generation_config"])
	if genCfg == nil {
		return nil
	}
	mime := strings.TrimSpace(asString(genCfg["responseMimeType"]))
	if mime == "" {
		mime = strings.TrimSpace(asString(genCfg["response_mime_type"]))
	}
	if !strings.EqualFold(mime, "application/json") {
		return nil
	}
	if respSchema := firstMap(genCfg["responseSchema"], genCfg["response_schema"]); respSchema != nil {
		if normSchema, err := NormalizeSchemaTypes(respSchema, 0); err == nil {
			return map[string]any{
				"type": "json_schema",
				"json_schema": map[string]any{
					"name":   "response",
					"schema": normSchema,
				},
			}
		}
	}
	return map[string]any{"type": "json_object"}
}

func epochCacheControl() map[string]any {
	return map[string]any{"type": "ephemeral"}
}

func shouldCacheAnthropicRequest(profileJSON map[string]any, modelID string) bool {
	if profileJSON != nil && asBool(profileJSON["disablePromptCaching"], false) {
		return false
	}
	m := strings.ToLower(strings.TrimSpace(modelID))
	if strings.Contains(m, "claude-2") || strings.Contains(m, "claude-instant") {
		return false
	}
	return true
}

func shouldCacheOpenRouterAnthropic(providerID, modelID string, profileJSON map[string]any) bool {
	if !strings.EqualFold(strings.TrimSpace(providerID), "openrouter") {
		return false
	}
	if profileJSON != nil && asBool(profileJSON["disablePromptCaching"], false) {
		return false
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), "anthropic/") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), "claude-")
}

func blockSupportsCacheControl(block map[string]any) bool {
	if block == nil {
		return false
	}
	switch asString(block["type"]) {
	case "text", "tool_use", "tool_result", "image", "document":
		return true
	default:
		return false
	}
}

func attachCacheControlToLastBlock(messages []any, msgIndex int) bool {
	if msgIndex < 0 || msgIndex >= len(messages) {
		return false
	}
	msg, ok := messages[msgIndex].(map[string]any)
	if !ok || msg == nil {
		return false
	}
	blocks, ok := msg["content"].([]any)
	if !ok {
		return false
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		b, ok := blocks[i].(map[string]any)
		if ok && blockSupportsCacheControl(b) {
			b["cache_control"] = epochCacheControl()
			return true
		}
	}
	return false
}

func attachCacheControlToLastOpenRouterTextBlock(messages []any, msgIndex int) bool {
	if msgIndex < 0 || msgIndex >= len(messages) {
		return false
	}
	msg, ok := messages[msgIndex].(map[string]any)
	if !ok || msg == nil {
		return false
	}
	switch content := msg["content"].(type) {
	case string:
		if content == "" {
			return false
		}
		msg["content"] = []any{map[string]any{
			"type":          "text",
			"text":          content,
			"cache_control": epochCacheControl(),
		}}
		return true
	case []any:
		for i := len(content) - 1; i >= 0; i-- {
			b, ok := content[i].(map[string]any)
			if ok && asString(b["type"]) == "text" {
				b["cache_control"] = epochCacheControl()
				return true
			}
		}
	}
	return false
}

func attachAnthropicRollingBreakpoints(messages []any) {
	if len(messages) == 0 {
		return
	}
	// Primary breakpoint: latest message (len-1), walking backward past thinking/redacted blocks.
	for i := len(messages) - 1; i >= 0; i-- {
		if attachCacheControlToLastBlock(messages, i) {
			// Optional rolling 2nd history breakpoint (uses Anthropic's 4th cache slot) at len-2
			// to keep multi-turn tool loops warm without exceeding the 4-breakpoint limit.
			if i >= 1 {
				_ = attachCacheControlToLastBlock(messages, i-1)
			}
			return
		}
	}
}

func isOpenRouterReasoningReplayModel(modelID, providerID string) bool {
	if strings.EqualFold(strings.TrimSpace(providerID), "openrouter") {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	return strings.Contains(m, "deepseek") || strings.Contains(m, "kimi") ||
		strings.Contains(m, "glm") || strings.Contains(m, "qwen3") ||
		strings.Contains(m, "qwq") || strings.Contains(m, "magistral") ||
		strings.Contains(m, "k2") || strings.Contains(m, "thinking")
}

func parseClaudeMajorMinor(modelID string) (major int, minor int, ok bool) {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	if !strings.Contains(m, "claude") {
		return 0, 0, false
	}
	fields := strings.FieldsFunc(m, func(r rune) bool {
		return r == '-' || r == '.' || r == '_' || r == ':' || r == '@'
	})
	seenClaude := false
	gotMajor := false
	for _, tok := range fields {
		if !seenClaude {
			if strings.Contains(tok, "claude") {
				seenClaude = true
			}
			continue
		}
		if tok == "" {
			continue
		}
		allDigits := true
		for _, ch := range tok {
			if ch < '0' || ch > '9' {
				allDigits = false
				break
			}
		}
		if !allDigits {
			continue
		}
		n := 0
		for _, ch := range tok {
			n = n*10 + int(ch-'0')
		}
		if !gotMajor {
			major = n
			gotMajor = true
			continue
		}
		// Dates like 20250514 (8 digits) follow the major version on Claude 4.0 IDs.
		if len(tok) <= 2 && n < 100 {
			minor = n
		}
		break
	}
	return major, minor, gotMajor
}

// IsAnthropicAdaptiveThinkingModel reports whether an Anthropic model supports
// adaptive thinking (`thinking.type="adaptive"` + `output_config.effort`),
// i.e. Claude 4.6+ (major == 4 && minor >= 6) or Claude 5+.
func IsAnthropicAdaptiveThinkingModel(modelID string) bool {
	major, minor, ok := parseClaudeMajorMinor(modelID)
	if !ok {
		return false
	}
	return major >= 5 || (major == 4 && minor >= 6)
}

// MapEffortToAnthropicOutputEffort maps canonical reasoning effort to Anthropic
// `output_config.effort` for adaptive thinking models.
func MapEffortToAnthropicOutputEffort(effort, modelID string) string {
	norm := NormalizeEffortValue(effort)
	if norm == "" || norm == "none" {
		return ""
	}
	if norm == "minimal" {
		norm = "low"
	}
	if major, minor, ok := parseClaudeMajorMinor(modelID); ok && major == 4 && minor == 6 && norm == "xhigh" {
		return "high"
	}
	return norm
}

// MapEffortToAnthropicBudget maps canonical reasoning effort into an Anthropic thinking budget_tokens value.
func MapEffortToAnthropicBudget(effort string, maxTokens int) int {
	norm := NormalizeEffortValue(effort)
	if norm == "" || norm == "none" {
		return 0
	}
	var budget int
	switch norm {
	case "minimal":
		budget = 1024
	case "low":
		budget = 2048
	case "medium":
		budget = 8192
	case "high":
		budget = 16384
	case "xhigh":
		budget = 24576
	case "max":
		budget = 32768
	default:
		return 0
	}
	if maxTokens > 0 {
		capVal := maxTokens - 1024
		if capVal < 1024 {
			capVal = 1024
		}
		if budget > capVal {
			budget = capVal
		}
	}
	return budget
}

// MapEffortToGeminiLevel maps canonical reasoning effort to Gemini thinking level labels.
func MapEffortToGeminiLevel(effort string) string {
	switch NormalizeEffortValue(effort) {
	case "minimal", "low":
		return "LOW"
	case "medium":
		return "MEDIUM"
	case "high", "xhigh", "max":
		return "HIGH"
	default:
		return ""
	}
}

// OpenAIUsageToGemini maps OpenAI/normalized usage fields into Gemini `usageMetadata`.
func OpenAIUsageToGemini(usage map[string]any) map[string]any {
	if usage == nil {
		return nil
	}
	prompt, ok := asInt(usage["prompt_tokens"])
	if !ok {
		prompt, _ = asInt(usage["input_tokens"])
	}
	comp, ok := asInt(usage["completion_tokens"])
	if !ok {
		comp, _ = asInt(usage["output_tokens"])
	}
	total, ok := asInt(usage["total_tokens"])
	if !ok || total == 0 {
		total = prompt + comp
	}
	out := map[string]any{
		"promptTokenCount":     prompt,
		"candidatesTokenCount": comp,
		"totalTokenCount":      total,
	}
	if cached := ccExtractCachedTokens(usage); cached > 0 {
		out["cachedContentTokenCount"] = cached
	}
	if reasoning := ccExtractReasoningTokens(usage); reasoning > 0 {
		out["thoughtsTokenCount"] = reasoning
	}
	return out
}

func ccExtractReasoningTokens(usage map[string]any) int {
	if usage == nil {
		return 0
	}
	for _, key := range []string{"reasoning_tokens", "reasoningTokens", "thoughtsTokenCount"} {
		if v := ccAsInt(usage[key]); v > 0 {
			return v
		}
	}
	for _, detailsKey := range []string{"completion_tokens_details", "output_tokens_details", "outputTokenDetails"} {
		if details, ok := usage[detailsKey].(map[string]any); ok && details != nil {
			for _, key := range []string{"reasoning_tokens", "reasoningTokens", "thinking_tokens", "thinkingTokens"} {
				if v := ccAsInt(details[key]); v > 0 {
					return v
				}
			}
		}
	}
	if raw, ok := usage["raw"].(map[string]any); ok && raw != nil {
		if v := ccExtractReasoningTokens(raw); v > 0 {
			return v
		}
	}
	return 0
}

func ccExtractLocalCacheTokens(usage map[string]any) int {
	if usage == nil {
		return 0
	}
	if timings, ok := usage["timings"].(map[string]any); ok && timings != nil {
		if v := ccAsInt(timings["cache_n"]); v > 0 {
			return v
		}
	}
	return 0
}

func hasPositiveUsage(usage map[string]any) bool {
	um := OpenAIUsageToGemini(usage)
	if um == nil {
		return false
	}
	p, _ := asInt(um["promptTokenCount"])
	c, _ := asInt(um["candidatesTokenCount"])
	return p > 0 || c > 0
}

// MapOpenAIFinishReason maps OpenAI finish_reason to Gemini finishReason.
func MapOpenAIFinishReason(reason string) string {
	if reason == "length" {
		return "MAX_TOKENS"
	}
	if reason == "content_filter" {
		return "SAFETY"
	}
	return "STOP"
}

// MapAnthropicStopReason maps Anthropic stop_reason to Gemini finishReason.
func MapAnthropicStopReason(reason string) string {
	if reason == "max_tokens" {
		return "MAX_TOKENS"
	}
	return "STOP"
}

// BuildCloudCodeResponseObject constructs an inner CloudCode/Gemini response candidate object.
func BuildCloudCodeResponseObject(parts []any, finishReason string, usage map[string]any) map[string]any {
	if parts == nil {
		parts = []any{}
	}
	cand := map[string]any{
		"index": 0,
		"content": map[string]any{
			"role":  "model",
			"parts": parts,
		},
	}
	if finishReason != "" {
		cand["finishReason"] = finishReason
	}
	resp := map[string]any{
		"candidates": []any{cand},
	}
	if usage != nil {
		resp["usageMetadata"] = OpenAIUsageToGemini(usage)
	}
	return resp
}

// ---------------------------------------------------------------------------
// Gemini -> OpenAI
// ---------------------------------------------------------------------------

const updateStepsReminderMarker = "[Checklist Discipline]"
const updateStepsReminder = "\n\n[Checklist Discipline] When calling update_steps, update it incrementally one step at a time: call update_steps immediately as each individual step transitions to in_progress or done. Never batch multiple steps from pending/in_progress straight to done in a single call after doing all the work."

func hasGeminiToolDeclaration(req map[string]any, toolName string) bool {
	if req == nil {
		return false
	}
	rawTools, _ := req["tools"].([]any)
	for _, rawTool := range rawTools {
		gt, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		decls := firstSlice(gt["functionDeclarations"], gt["function_declarations"])
		for _, rawDecl := range decls {
			decl, ok := rawDecl.(map[string]any)
			if !ok {
				continue
			}
			if strings.TrimSpace(asString(decl["name"])) == toolName {
				return true
			}
		}
	}
	return false
}

func appendUpdateStepsReminder(sysText string, req map[string]any) string {
	if !hasGeminiToolDeclaration(req, "update_steps") || strings.Contains(sysText, updateStepsReminderMarker) {
		return sysText
	}
	if strings.TrimSpace(sysText) == "" {
		return strings.TrimSpace(updateStepsReminder)
	}
	return sysText + updateStepsReminder
}

// GeminiToOpenAIRequest translates a Gemini GenerateContentRequest into an OpenAI Chat Completions payload.
func GeminiToOpenAIRequest(
	geminiReq map[string]any,
	actualModelID string,
	stream bool,
	reasoningEffort string,
	providerID string,
) (map[string]any, error) {
	return GeminiToOpenAIRequestWithProfile(geminiReq, actualModelID, nil, stream, reasoningEffort, providerID)
}

// GeminiToOpenAIRequestWithProfile translates a Gemini GenerateContentRequest into an
// OpenAI Chat Completions payload while honoring profile flags (e.g. disablePromptCaching
// for OpenRouter Anthropic models).
func GeminiToOpenAIRequestWithProfile(
	geminiReq map[string]any,
	actualModelID string,
	profileJSON map[string]any,
	stream bool,
	reasoningEffort string,
	providerID string,
) (map[string]any, error) {
	req := geminiReq
	if req == nil {
		req = map[string]any{}
	}
	out := map[string]any{
		"model":  actualModelID,
		"stream": stream,
	}
	if stream {
		if !strings.Contains(strings.ToLower(actualModelID), "mistral") {
			out["stream_options"] = map[string]any{"include_usage": true}
		}
	}

	if normEffort := normalizeOpenAIReasoningEffort(reasoningEffort, actualModelID); normEffort != "" {
		if !strings.EqualFold(providerID, "openrouter") && strings.Contains(strings.ToLower(actualModelID), "deepseek") {
			// api.deepseek.com ignores/does not use OpenAI reasoning_effort.
		} else if strings.EqualFold(providerID, "openrouter") {
			out["reasoning"] = map[string]any{"effort": normEffort}
		} else {
			out["reasoning_effort"] = normEffort
		}
	}

	// Honor explicit generationConfig.thinkingConfig when no effort suffix was provided.
	if NormalizeEffortValue(reasoningEffort) == "" {
		if genCfg := firstMap(req["generationConfig"], req["generation_config"]); genCfg != nil {
			if tc := firstMap(genCfg["thinkingConfig"], genCfg["thinking_config"]); tc != nil {
				budget, hasBudget := asInt(tc["thinkingBudget"])
				if !hasBudget {
					budget, hasBudget = asInt(tc["thinking_budget"])
				}
				if hasBudget {
					inferred := ""
					switch {
					case budget == 0:
						inferred = "none"
					case budget <= 2048:
						inferred = "low"
					case budget <= 8192:
						inferred = "medium"
					default:
						inferred = "high"
					}
					if eff := normalizeOpenAIReasoningEffort(inferred, actualModelID); eff != "" && (strings.EqualFold(providerID, "openrouter") || !strings.Contains(strings.ToLower(actualModelID), "deepseek")) {
						if strings.EqualFold(providerID, "openrouter") {
							out["reasoning"] = map[string]any{"effort": eff}
						} else {
							out["reasoning_effort"] = eff
						}
					}
				} else if tl := strings.ToLower(strings.TrimSpace(asString(tc["thinkingLevel"]))); tl != "" {
					inferred := NormalizeEffortValue(tl)
					if eff := normalizeOpenAIReasoningEffort(inferred, actualModelID); eff != "" && (strings.EqualFold(providerID, "openrouter") || !strings.Contains(strings.ToLower(actualModelID), "deepseek")) {
						if strings.EqualFold(providerID, "openrouter") {
							out["reasoning"] = map[string]any{"effort": eff}
						} else {
							out["reasoning_effort"] = eff
						}
					}
				}
			}
		}
	}

	messages := make([]any, 0)
	sysText := ""
	if sysInst := firstMap(req["systemInstruction"], req["system_instruction"]); sysInst != nil {
		if parts, ok := sysInst["parts"].([]any); ok {
			sysText = extractPartsText(parts)
		}
	}
	sysText = appendUpdateStepsReminder(sysText, req)
	if sysText != "" {
		messages = append(messages, map[string]any{
			"role":    "system",
			"content": sysText,
		})
	}

	canReplayReasoning := !strings.EqualFold(providerID, "openai") && isOpenRouterReasoningReplayModel(actualModelID, providerID)
	contents, _ := req["contents"].([]any)
	// Only replay reasoning_content / reasoning_details inside the active tool-call loop
	// (turns strictly after the last user message) to avoid burning 30K+ tokens/turn
	// replaying obsolete historical chain-of-thought.
	lastUserTurnIdx := -1
	for i, rawTurn := range contents {
		if turn, ok := rawTurn.(map[string]any); ok {
			role := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
			if role == "" || role == "user" {
				lastUserTurnIdx = i
			}
		}
	}
	tracker := newToolCallIDTracker()
	toolSeq := 0

	for turnIdx, rawTurn := range contents {
		turn, ok := rawTurn.(map[string]any)
		if !ok {
			continue
		}
		parts, ok := turn["parts"].([]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
		if role == "" {
			role = "user"
		}

		if role == "model" || role == "assistant" {
			var textBuf strings.Builder
			var reasoningBuf strings.Builder
			var reasoningDetails []any
			var toolCalls []any
			var toolResponses []any
			inActiveToolLoop := lastUserTurnIdx >= 0 && turnIdx > lastUserTurnIdx
			replayThisTurn := canReplayReasoning && inActiveToolLoop
			for _, rawPart := range parts {
				p, ok := rawPart.(map[string]any)
				if !ok {
					continue
				}
				if asBool(p["thought"], false) {
					if replayThisTurn {
						if th := asString(p["text"]); th != "" {
							reasoningBuf.WriteString(th)
						}
						if rd, ok := p["reasoningDetails"].([]any); ok && len(rd) > 0 {
							reasoningDetails = append(reasoningDetails, rd...)
						}
					}
					continue
				}
				if txt, ok := p["text"].(string); ok {
					textBuf.WriteString(txt)
				}
				// Preserve CloudCode tool-result turns even when labeled role:"model"
				if fr := firstMap(p["functionResponse"], p["function_response"]); fr != nil {
					frName := strings.TrimSpace(asString(fr["name"]))
					frCallID := tracker.resolveResponseID(frName, strings.TrimSpace(asString(fr["id"])))
					toolSeq++
					frCallID = sanitizeToolCallID(frCallID, "call_"+frName, toolSeq)
					toolMsg := map[string]any{
						"role":         "tool",
						"tool_call_id": frCallID,
						"content":      stringifyToolResponse(fr["response"]),
					}
					if frName != "" {
						toolMsg["name"] = frName
					}
					toolResponses = append(toolResponses, toolMsg)
					continue
				}
				if fc := firstMap(p["functionCall"], p["function_call"]); fc != nil {
					name := strings.TrimSpace(asString(fc["name"]))
					if name == "" {
						continue
					}
					toolSeq++
					callID := sanitizeToolCallID(asString(fc["id"]), "call_"+name, toolSeq)
					tracker.recordCall(name, callID)
					argsObj, ok := fc["args"].(map[string]any)
					if !ok || argsObj == nil {
						argsObj = map[string]any{}
					}
					argsBytes, err := marshalJSONNoEscape(argsObj)
					argsStr := "{}"
					if err == nil {
						argsStr = string(argsBytes)
					}
					toolCalls = append(toolCalls, map[string]any{
						"id":   callID,
						"type": "function",
						"function": map[string]any{
							"name":      name,
							"arguments": argsStr,
						},
					})
				}
			}
			if textBuf.Len() > 0 || len(toolCalls) > 0 || reasoningBuf.Len() > 0 {
				var contentVal any
				if textBuf.Len() > 0 {
					contentVal = textBuf.String()
				} else if len(toolCalls) > 0 {
					contentVal = ""
				}
				asst := map[string]any{
					"role":    "assistant",
					"content": contentVal,
				}
				if len(toolCalls) > 0 {
					asst["tool_calls"] = toolCalls
				}
				if reasoningBuf.Len() > 0 && replayThisTurn {
					asst["reasoning_content"] = reasoningBuf.String()
				}
				if len(reasoningDetails) > 0 && replayThisTurn {
					asst["reasoning_details"] = reasoningDetails
				}
				messages = append(messages, asst)
			}
			messages = append(messages, toolResponses...)
		} else {
			var contentBlocks []any
			var toolResponses []any
			hasMedia := false
			var plainText strings.Builder

			for _, rawPart := range parts {
				p, ok := rawPart.(map[string]any)
				if !ok {
					continue
				}
				if fr := firstMap(p["functionResponse"], p["function_response"]); fr != nil {
					name := strings.TrimSpace(asString(fr["name"]))
					callID := tracker.resolveResponseID(name, strings.TrimSpace(asString(fr["id"])))
					toolSeq++
					callID = sanitizeToolCallID(callID, "call_"+name, toolSeq)
					toolMsg := map[string]any{
						"role":         "tool",
						"tool_call_id": callID,
						"content":      stringifyToolResponse(fr["response"]),
					}
					if name != "" {
						toolMsg["name"] = name
					}
					toolResponses = append(toolResponses, toolMsg)
					continue
				}
				if inline := firstMap(p["inlineData"], p["inline_data"]); inline != nil {
					mime := asString(inline["mimeType"])
					if mime == "" {
						mime = asString(inline["mime_type"])
					}
					if mime == "" {
						mime = "image/png"
					}
					data := asString(inline["data"])
					if data != "" {
						hasMedia = true
						contentBlocks = append(contentBlocks, map[string]any{
							"type": "image_url",
							"image_url": map[string]any{
								"url": "data:" + mime + ";base64," + data,
							},
						})
					}
					continue
				}
				if fileData := firstMap(p["fileData"], p["file_data"]); fileData != nil {
					uri := strings.TrimSpace(asString(fileData["fileUri"]))
					if uri == "" {
						uri = strings.TrimSpace(asString(fileData["file_uri"]))
					}
					mime := strings.TrimSpace(asString(fileData["mimeType"]))
					if mime == "" {
						mime = strings.TrimSpace(asString(fileData["mime_type"]))
					}
					if uri != "" {
						if (strings.HasPrefix(mime, "image/") || mime == "") && (strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "data:")) {
							hasMedia = true
							contentBlocks = append(contentBlocks, map[string]any{
								"type": "image_url",
								"image_url": map[string]any{
									"url": uri,
								},
							})
						} else {
							note := "[Attached file: " + uri
							if mime != "" {
								note += " (" + mime + ")"
							}
							note += "]"
							plainText.WriteString(note)
							contentBlocks = append(contentBlocks, map[string]any{"type": "text", "text": note})
						}
					}
					continue
				}
				if txt, ok := p["text"].(string); ok && txt != "" {
					plainText.WriteString(txt)
					contentBlocks = append(contentBlocks, map[string]any{
						"type": "text",
						"text": txt,
					})
				}
			}

			messages = append(messages, toolResponses...)
			if hasMedia {
				messages = append(messages, map[string]any{
					"role":    "user",
					"content": contentBlocks,
				})
			} else if plainText.Len() > 0 {
				messages = append(messages, map[string]any{
					"role":    "user",
					"content": plainText.String(),
				})
			}
		}
	}

	if shouldCacheOpenRouterAnthropic(providerID, actualModelID, profileJSON) {
		for i := range messages {
			if m, ok := messages[i].(map[string]any); ok && asString(m["role"]) == "system" {
				if sysStr := asString(m["content"]); sysStr != "" {
					m["content"] = []any{map[string]any{
						"type":          "text",
						"text":          sysStr,
						"cache_control": epochCacheControl(),
					}}
				}
				break
			}
		}
		for i := len(messages) - 1; i >= 0; i-- {
			if m, ok := messages[i].(map[string]any); ok && asString(m["role"]) == "system" {
				continue
			}
			if attachCacheControlToLastOpenRouterTextBlock(messages, i) {
				break
			}
		}
	}
	out["messages"] = messages

	// Tools
	if rawTools, ok := req["tools"].([]any); ok {
		var openAITools []any
		for _, rawGT := range rawTools {
			gt, ok := rawGT.(map[string]any)
			if !ok {
				continue
			}
			decls := firstSlice(gt["functionDeclarations"], gt["function_declarations"])
			for _, rawFD := range decls {
				fd, ok := rawFD.(map[string]any)
				if !ok {
					continue
				}
				fnName := strings.TrimSpace(asString(fd["name"]))
				if fnName == "" {
					continue
				}
				fnObj := map[string]any{"name": fnName}
				if desc := asString(fd["description"]); desc != "" {
					fnObj["description"] = desc
				}
				params := firstMap(fd["parameters"], firstMap(fd["parametersJsonSchema"], fd["parameters_json_schema"]))
				if params != nil {
					normParams, err := NormalizeSchemaTypes(params, 0)
					if err != nil {
						return nil, err
					}
					fnObj["parameters"] = normParams
				} else {
					fnObj["parameters"] = map[string]any{
						"type":       "object",
						"properties": map[string]any{},
					}
				}
				openAITools = append(openAITools, map[string]any{
					"type":     "function",
					"function": fnObj,
				})
			}
		}
		if len(openAITools) > 0 {
			if shouldCacheOpenRouterAnthropic(providerID, actualModelID, profileJSON) {
				if lastTool, ok := openAITools[len(openAITools)-1].(map[string]any); ok && lastTool != nil {
					lastTool["cache_control"] = epochCacheControl()
				}
			}
			out["tools"] = openAITools
		}
	}

	// ToolConfig -> tool_choice
	if tc := geminiToOpenAIToolChoice(req); tc != nil {
		out["tool_choice"] = tc
	}

	// GenerationConfig
	isDirectOpenAIReasoning := isOpenAIOSeriesReasoningModel(actualModelID)
	if respFmt := geminiToOpenAIResponseFormat(req); respFmt != nil {
		out["response_format"] = respFmt
	}
	if genCfg := firstMap(req["generationConfig"], req["generation_config"]); genCfg != nil {
		if !isDirectOpenAIReasoning {
			if temp, ok := asFloat(genCfg["temperature"]); ok {
				out["temperature"] = temp
			}
			if topP, ok := asFloat(genCfg["topP"]); ok {
				out["top_p"] = topP
			} else if topP, ok := asFloat(genCfg["top_p"]); ok {
				out["top_p"] = topP
			}
		}
		maxOut, okMax := asInt(genCfg["maxOutputTokens"])
		if !okMax || maxOut <= 0 {
			maxOut, okMax = asInt(genCfg["max_output_tokens"])
		}
		if okMax && maxOut > 0 {
			if isDirectOpenAIReasoning {
				out["max_completion_tokens"] = maxOut
			} else {
				out["max_tokens"] = maxOut
			}
		}
		if stops := firstSlice(genCfg["stopSequences"], genCfg["stop_sequences"]); len(stops) > 0 {
			out["stop"] = stops
		}
	}

	return out, nil
}

func isOpenAIOSeriesReasoningModel(modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	return m == "o1" || strings.HasPrefix(m, "o1-") ||
		m == "o3" || strings.HasPrefix(m, "o3-") ||
		m == "o4" || strings.HasPrefix(m, "o4-") ||
		m == "gpt-5" || strings.HasPrefix(m, "gpt-5-") || strings.HasPrefix(m, "gpt-5.") ||
		m == "gpt-6" || strings.HasPrefix(m, "gpt-6-") || strings.HasPrefix(m, "gpt-6.")
}

func isOpenAIOSeriesStrictModel(modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	return m == "o1" || strings.HasPrefix(m, "o1-") ||
		m == "o3" || strings.HasPrefix(m, "o3-") ||
		m == "o4" || strings.HasPrefix(m, "o4-")
}

func modelRejectsNoneEffort(modelID string) bool {
	if isOpenAIOSeriesReasoningModel(modelID) {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	return strings.Contains(m, "deepseek-reasoner") || strings.Contains(m, "deepseek-r1")
}

// ConvertOpenAIJSONToCloudCode converts a non-streaming OpenAI Chat Completions JSON response into CloudCode format.
func ConvertOpenAIJSONToCloudCode(openAIResp map[string]any, approxPromptTokens int) map[string]any {
	resp := openAIResp
	if resp == nil {
		resp = map[string]any{}
	}
	parts := make([]any, 0)
	finishReason := "STOP"
	approxOutputChars := 0

	if choices, ok := resp["choices"].([]any); ok && len(choices) > 0 {
		if ch, ok := choices[0].(map[string]any); ok {
			fr := asString(ch["finish_reason"])
			if fr == "" {
				fr = "stop"
			}
			finishReason = MapOpenAIFinishReason(fr)
			if msg, ok := ch["message"].(map[string]any); ok {
				reasoning := asString(msg["reasoning_content"])
				if reasoning == "" {
					reasoning = asString(msg["reasoning"])
				}
				if reasoning != "" {
					approxOutputChars += utf8.RuneCountInString(reasoning)
					parts = append(parts, map[string]any{
						"text":    reasoning,
						"thought": true,
					})
				}
				if content := asString(msg["content"]); content != "" {
					approxOutputChars += utf8.RuneCountInString(content)
					parts = append(parts, map[string]any{
						"text": content,
					})
				}
				if toolCalls, ok := msg["tool_calls"].([]any); ok {
					for i, rawTC := range toolCalls {
						tc, ok := rawTC.(map[string]any)
						if !ok {
							continue
						}
						fn, ok := tc["function"].(map[string]any)
						if !ok {
							continue
						}
						name := asString(fn["name"])
						var argsObj map[string]any
						if argMap, ok := fn["arguments"].(map[string]any); ok && argMap != nil {
							argsObj = argMap
							if b, err := marshalJSONNoEscape(argMap); err == nil {
								approxOutputChars += utf8.RuneCount(b)
							}
						} else {
							rawArgs, hasArgs := fn["arguments"].(string)
							if !hasArgs {
								rawArgs = "{}"
							}
							approxOutputChars += utf8.RuneCountInString(rawArgs)
							parsedObj, okParse := parseStrictJSONObject(rawArgs)
							if !okParse {
								warn := fmt.Sprintf("[Skipped malformed tool call %q: invalid JSON arguments]", name)
								approxOutputChars += utf8.RuneCountInString(warn)
								parts = append(parts, map[string]any{"text": warn})
								continue
							}
							argsObj = parsedObj
						}
						tcID := asString(tc["id"])
						if tcID == "" {
							tcID = fmt.Sprintf("call_%d", i)
						}
						parts = append(parts, map[string]any{
							"functionCall": map[string]any{
								"id":   tcID,
								"name": name,
								"args": argsObj,
							},
						})
					}
				}
			}
		}
	}

	usage, _ := resp["usage"].(map[string]any)
	if (usage == nil || !hasPositiveUsage(usage)) && approxPromptTokens > 0 {
		estComp := 0
		if approxOutputChars > 0 {
			estComp = (approxOutputChars + 3) / 4
			if estComp < 1 {
				estComp = 1
			}
		}
		usage = map[string]any{
			"prompt_tokens":     approxPromptTokens,
			"completion_tokens": estComp,
			"total_tokens":      approxPromptTokens + estComp,
		}
	}

	return map[string]any{
		"response": BuildCloudCodeResponseObject(parts, finishReason, usage),
	}
}

// readSSELines reads newline-delimited SSE lines with a hard per-line byte limit.
func readSSELines(r io.Reader, maxLineBytes int, onLine func(line string) (bool, error)) error {
	if r == nil {
		return errors.New("nil SSE stream reader")
	}
	if maxLineBytes <= 0 {
		maxLineBytes = MaxSSELineBytes
	}
	br := bufio.NewReaderSize(r, 32*1024)
	var accum []byte

	for {
		frag, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(accum)+len(frag) > maxLineBytes {
				return fmt.Errorf("SSE line exceeds maximum allowed size (%d bytes)", maxLineBytes)
			}
			accum = append(accum, frag...)
			continue
		}

		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}

		var lineBytes []byte
		dropAccum := false
		if len(accum) > 0 {
			if len(accum)+len(frag) > maxLineBytes+2 {
				return fmt.Errorf("SSE line exceeds maximum allowed size (%d bytes)", maxLineBytes)
			}
			accum = append(accum, frag...)
			lineBytes = accum
			if cap(accum) > 256*1024 {
				dropAccum = true
			} else {
				accum = accum[:0]
			}
		} else {
			lineBytes = frag
		}

		if len(lineBytes) > 0 || !errors.Is(err, io.EOF) {
			if len(lineBytes) > 0 && lineBytes[len(lineBytes)-1] == '\n' {
				lineBytes = lineBytes[:len(lineBytes)-1]
			}
			if len(lineBytes) > 0 && lineBytes[len(lineBytes)-1] == '\r' {
				lineBytes = lineBytes[:len(lineBytes)-1]
			}
			if len(lineBytes) > maxLineBytes {
				return fmt.Errorf("SSE line exceeds maximum allowed size (%d bytes)", maxLineBytes)
			}
			lineStr := string(lineBytes)
			if dropAccum {
				accum = nil
			}
			stop, cbErr := onLine(lineStr)
			if cbErr != nil {
				return cbErr
			}
			if stop {
				return nil
			}
		} else if dropAccum {
			accum = nil
		}

		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// StreamOpenAISSEToCloudCode translates an OpenAI Chat Completions SSE stream into CloudCode SSE frames.
func StreamOpenAISSEToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	if upstream == nil {
		return errors.New("nil upstream reader")
	}
	if emit == nil {
		return errors.New("nil event emitter")
	}
	maxLineBytes := opts.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = MaxSSELineBytes
	}
	approxPromptTokens := opts.ApproxPromptTokens
	if approxPromptTokens < 0 {
		approxPromptTokens = 0
	}

	tcIDs := make(map[int]string)
	tcNames := make(map[int]string)
	tcArgs := make(map[int]*strings.Builder)
	totalToolArgBytes := 0
	toolCallsFlushed := false
	emittedUsage := false
	approxOutputChars := 0
	sawTerminator := false

	flushPendingToolCalls := func(finishReason string, usage map[string]any) error {
		indices := make([]int, 0, len(tcNames))
		for idx := range tcNames {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		parts := make([]any, 0, len(indices))
		for _, idx := range indices {
			name := tcNames[idx]
			id, ok := tcIDs[idx]
			if !ok || id == "" {
				id = fmt.Sprintf("call_%d", idx)
			}
			rawArgs := "{}"
			if sb := tcArgs[idx]; sb != nil && sb.Len() > 0 {
				rawArgs = sb.String()
			}
			parsedObj, okParse := parseStrictJSONObject(rawArgs)
			if !okParse {
				warn := fmt.Sprintf("[Skipped malformed tool call %q: invalid JSON arguments]", name)
				approxOutputChars += utf8.RuneCountInString(warn)
				parts = append(parts, map[string]any{"text": warn})
				continue
			}
			parts = append(parts, map[string]any{
				"functionCall": map[string]any{
					"id":   id,
					"name": name,
					"args": parsedObj,
				},
			})
		}
		return emit(map[string]any{
			"response": BuildCloudCodeResponseObject(parts, finishReason, usage),
		})
	}

	err := readSSELines(upstream, maxLineBytes, func(line string) (bool, error) {
		if !strings.HasPrefix(line, "data:") {
			return false, nil
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			return false, nil
		}
		if data == "[DONE]" {
			sawTerminator = true
			if !toolCallsFlushed && len(tcNames) > 0 {
				if err := flushPendingToolCalls("STOP", nil); err != nil {
					return false, err
				}
				toolCallsFlushed = true
			}
			return true, nil
		}
		var chunk map[string]any
		if err := json.Unmarshal([]byte(data), &chunk); err != nil || chunk == nil {
			return false, nil
		}

		usage, _ := chunk["usage"].(map[string]any)
		choices, _ := chunk["choices"].([]any)
		if len(choices) == 0 {
			if errVal, hasErr := chunk["error"]; hasErr && errVal != nil {
				msg := ""
				if errObj, ok := errVal.(map[string]any); ok {
					msg = asString(errObj["message"])
				} else if s, ok := errVal.(string); ok {
					msg = s
				}
				if strings.TrimSpace(msg) == "" {
					msg = "OpenAI SSE stream error"
				}
				return false, errors.New(msg)
			}
			if usage != nil {
				if err := emit(map[string]any{
					"response": map[string]any{
						"usageMetadata": OpenAIUsageToGemini(usage),
					},
				}); err != nil {
					return false, err
				}
				if hasPositiveUsage(usage) {
					emittedUsage = true
				}
			}
			return false, nil
		}

		ch, ok := choices[0].(map[string]any)
		if !ok || ch == nil {
			return false, nil
		}
		delta, _ := ch["delta"].(map[string]any)
		finishReason := asString(ch["finish_reason"])

		if delta != nil {
			reasoning := asString(delta["reasoning_content"])
			if reasoning == "" {
				reasoning = asString(delta["reasoning"])
			}
			// OpenRouter may deliver reasoning via reasoning_details array.
			if reasoning == "" {
				if rds, ok := delta["reasoning_details"].([]any); ok {
					var sb strings.Builder
					for _, rawRD := range rds {
						if rd, ok := rawRD.(map[string]any); ok {
							if s := asString(rd["text"]); s != "" {
								sb.WriteString(s)
							} else if s := asString(rd["summary"]); s != "" {
								sb.WriteString(s)
							}
						}
					}
					reasoning = sb.String()
				}
			}
			if reasoning != "" {
				approxOutputChars += utf8.RuneCountInString(reasoning)
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject([]any{map[string]any{"text": reasoning, "thought": true}}, "", usage),
				}); err != nil {
					return false, err
				}
				if usage != nil {
					if hasPositiveUsage(usage) {
						emittedUsage = true
					}
					usage = nil
				}
			}
			if text := asString(delta["content"]); text != "" {
				approxOutputChars += utf8.RuneCountInString(text)
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject([]any{map[string]any{"text": text}}, "", usage),
				}); err != nil {
					return false, err
				}
				if usage != nil {
					if hasPositiveUsage(usage) {
						emittedUsage = true
					}
					usage = nil
				}
			}
			if toolCalls, ok := delta["tool_calls"].([]any); ok {
				for i, rawTC := range toolCalls {
					tc, ok := rawTC.(map[string]any)
					if !ok {
						continue
					}
					idx, okIdx := asExactInt(tc["index"])
					if !okIdx {
						idx = i
					}
					_, known := tcNames[idx]
					if !known {
						_, known = tcIDs[idx]
					}
					if !known && tcArgs[idx] == nil && len(tcNames)+len(tcIDs) >= maxPendingStreamToolCalls*2 {
						return false, fmt.Errorf("SSE stream exceeded maximum pending tool calls (%d)", maxPendingStreamToolCalls)
					}
					if id := asString(tc["id"]); id != "" {
						tcIDs[idx] = id
					}
					if fn, ok := tc["function"].(map[string]any); ok {
						if name := asString(fn["name"]); name != "" {
							tcNames[idx] += name
						}
						if args := asString(fn["arguments"]); args != "" {
							totalToolArgBytes += len(args)
							if totalToolArgBytes > maxStreamToolArgsBytes {
								return false, fmt.Errorf("SSE tool call arguments exceeded maximum allowed size (%d bytes)", maxStreamToolArgsBytes)
							}
							approxOutputChars += utf8.RuneCountInString(args)
							sb := tcArgs[idx]
							if sb == nil {
								sb = &strings.Builder{}
								tcArgs[idx] = sb
							}
							sb.WriteString(args)
						}
					}
				}
			}
		}

		if finishReason != "" && finishReason != "null" {
			sawTerminator = true
			gFinish := MapOpenAIFinishReason(finishReason)
			if len(tcNames) > 0 && !toolCallsFlushed {
				if err := flushPendingToolCalls(gFinish, usage); err != nil {
					return false, err
				}
				toolCallsFlushed = true
			} else {
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject([]any{}, gFinish, usage),
				}); err != nil {
					return false, err
				}
			}
			if usage != nil {
				if hasPositiveUsage(usage) {
					emittedUsage = true
				}
				usage = nil
			}
		} else if usage != nil {
			if err := emit(map[string]any{
				"response": map[string]any{
					"usageMetadata": OpenAIUsageToGemini(usage),
				},
			}); err != nil {
				return false, err
			}
			if hasPositiveUsage(usage) {
				emittedUsage = true
			}
			usage = nil
		}

		return false, nil
	})
	if err != nil {
		return err
	}
	if !sawTerminator {
		return errors.New("OpenAI SSE stream ended without a finish reason or [DONE]")
	}

	if !toolCallsFlushed && len(tcNames) > 0 {
		if err := flushPendingToolCalls("STOP", nil); err != nil {
			return err
		}
		toolCallsFlushed = true
	}

	if !emittedUsage && approxPromptTokens > 0 {
		estComp := 0
		if approxOutputChars > 0 {
			estComp = (approxOutputChars + 3) / 4
			if estComp < 1 {
				estComp = 1
			}
		}
		return emit(map[string]any{
			"response": map[string]any{
				"usageMetadata": OpenAIUsageToGemini(map[string]any{
					"prompt_tokens":     approxPromptTokens,
					"completion_tokens": estComp,
					"total_tokens":      approxPromptTokens + estComp,
				}),
			},
		})
	}
	return nil
}

// ---------------------------------------------------------------------------
// Gemini -> Anthropic
// ---------------------------------------------------------------------------

func appendAnthropicMessage(messages *[]any, role string, newBlocks []any) {
	if len(*messages) > 0 {
		if prev, ok := (*messages)[len(*messages)-1].(map[string]any); ok {
			if asString(prev["role"]) == role {
				if prevContent, ok := prev["content"].([]any); ok {
					prev["content"] = append(prevContent, newBlocks...)
					return
				}
			}
		}
	}
	*messages = append(*messages, map[string]any{
		"role":    role,
		"content": newBlocks,
	})
}

// GeminiToAnthropicRequest translates a Gemini GenerateContentRequest into an Anthropic `/v1/messages` payload.
func GeminiToAnthropicRequest(
	geminiReq map[string]any,
	actualModelID string,
	profileJSON map[string]any,
	stream bool,
	reasoningEffort string,
) (map[string]any, error) {
	req := geminiReq
	if req == nil {
		req = map[string]any{}
	}
	out := map[string]any{
		"model":  actualModelID,
		"stream": stream,
	}

	maxTokens := 0
	reqMaxTokens := 0
	if genCfg := firstMap(req["generationConfig"], req["generation_config"]); genCfg != nil {
		if maxOut, ok := asInt(genCfg["maxOutputTokens"]); ok && maxOut > 0 {
			maxTokens = maxOut
		} else if maxOut, ok := asInt(genCfg["max_output_tokens"]); ok && maxOut > 0 {
			maxTokens = maxOut
		}
		reqMaxTokens = maxTokens
		if temp, ok := asFloat(genCfg["temperature"]); ok {
			out["temperature"] = temp
		}
		if topP, ok := asFloat(genCfg["topP"]); ok {
			if _, hasTemp := out["temperature"]; !hasTemp {
				out["top_p"] = topP
			}
		} else if topP, ok := asFloat(genCfg["top_p"]); ok {
			if _, hasTemp := out["temperature"]; !hasTemp {
				out["top_p"] = topP
			}
		}
		if stops := firstSlice(genCfg["stopSequences"], genCfg["stop_sequences"]); len(stops) > 0 {
			out["stop_sequences"] = stops
		}
	}

	modelMaxOutput := 0
	if profileJSON != nil {
		if models, ok := profileJSON["models"].([]any); ok {
			for _, rawM := range models {
				m, ok := rawM.(map[string]any)
				if !ok {
					continue
				}
				if asString(m["modelId"]) == actualModelID {
					if mt, ok := asInt(m["maxOutputTokens"]); ok && mt > 0 {
						modelMaxOutput = mt
					} else {
						modelMaxOutput = DefaultCloudMaxOutputTokens
					}
					break
				}
			}
		}
	}
	if maxTokens <= 0 && modelMaxOutput > 0 {
		maxTokens = modelMaxOutput
	}
	if maxTokens <= 0 {
		maxTokens = DefaultCloudMaxOutputTokens
	}

	normEffort := NormalizeEffortValue(reasoningEffort)
	if normEffort == "" {
		if genCfg := firstMap(req["generationConfig"], req["generation_config"]); genCfg != nil {
			if tc := firstMap(genCfg["thinkingConfig"], genCfg["thinking_config"]); tc != nil {
				budget, hasBudget := asInt(tc["thinkingBudget"])
				if !hasBudget {
					budget, hasBudget = asInt(tc["thinking_budget"])
				}
				if hasBudget {
					switch {
					case budget == 0:
						normEffort = "none"
					case budget <= 2048:
						normEffort = "low"
					case budget <= 8192:
						normEffort = "medium"
					default:
						normEffort = "high"
					}
				} else if tl := strings.ToLower(strings.TrimSpace(asString(tc["thinkingLevel"]))); tl != "" {
					normEffort = NormalizeEffortValue(tl)
				}
			}
		}
	}
	if normEffort != "" && normEffort != "none" {
		if IsAnthropicAdaptiveThinkingModel(actualModelID) {
			if mapped := MapEffortToAnthropicOutputEffort(normEffort, actualModelID); mapped != "" {
				out["thinking"] = map[string]any{"type": "adaptive"}
				out["output_config"] = map[string]any{"effort": mapped}
				if maxTokens < 16384 {
					ceiling := 64000
					if modelMaxOutput > 0 && modelMaxOutput < ceiling {
						ceiling = modelMaxOutput
					}
					if ceiling > maxTokens {
						maxTokens = ceiling
					}
				}
				delete(out, "temperature")
				delete(out, "top_p")
			}
		} else {
			var budget int
			if reqMaxTokens > 0 && reqMaxTokens <= 4096 && profileJSON == nil {
				// Preserve legacy clamping when a small explicit request budget is used without profile metadata.
				budget = MapEffortToAnthropicBudget(normEffort, maxTokens)
			} else {
				desiredBudget := MapEffortToAnthropicBudget(normEffort, 0)
				ceiling := 64000
				if modelMaxOutput > 0 {
					ceiling = modelMaxOutput
				}
				headroom := 4096
				if desiredBudget >= 16384 && ceiling >= desiredBudget+8192 {
					headroom = 8192
				}
				if maxTokens < desiredBudget+headroom {
					maxTokens = desiredBudget + headroom
					if maxTokens > ceiling {
						maxTokens = ceiling
					}
				}
				budget = desiredBudget
				if maxTokens-budget < 4096 {
					maxHeadroom := maxTokens / 2
					if maxHeadroom > 4096 || maxHeadroom <= 0 {
						maxHeadroom = 4096
					}
					clamped := maxTokens - maxHeadroom
					if clamped < 1024 {
						clamped = 1024
					}
					budget = clamped
				}
			}
			if budget > 0 {
				if maxTokens <= budget {
					maxTokens = budget + 4096
				}
				out["thinking"] = map[string]any{
					"type":          "enabled",
					"budget_tokens": budget,
				}
				delete(out, "temperature")
				delete(out, "top_p")
			}
		}
	}
	out["max_tokens"] = maxTokens

	sysText := ""
	if sysInst := firstMap(req["systemInstruction"], req["system_instruction"]); sysInst != nil {
		if parts, ok := sysInst["parts"].([]any); ok {
			sysText = extractPartsText(parts)
		}
	}
	sysText = appendUpdateStepsReminder(sysText, req)
	cacheEnabled := shouldCacheAnthropicRequest(profileJSON, actualModelID)
	if sysText != "" {
		if cacheEnabled {
			out["system"] = []any{map[string]any{
				"type":          "text",
				"text":          sysText,
				"cache_control": epochCacheControl(),
			}}
		} else {
			out["system"] = sysText
		}
	}

	contents, _ := req["contents"].([]any)
	anthMessages := make([]any, 0)
	tracker := newToolCallIDTracker()
	toolSeq := 0

	for _, rawTurn := range contents {
		turn, ok := rawTurn.(map[string]any)
		if !ok {
			continue
		}
		parts, ok := turn["parts"].([]any)
		if !ok {
			continue
		}
		rawRole := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
		anthRole := "user"
		if rawRole == "model" || rawRole == "assistant" {
			anthRole = "assistant"
		}
		var blocks []any
		var toolResultBlocks []any

		for _, rawPart := range parts {
			p, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			if asBool(p["thought"], false) {
				if asBool(p["redactedThinking"], false) {
					sig := strings.TrimSpace(asString(p["thoughtSignature"]))
					if sig != "" {
						blocks = append(blocks, map[string]any{
							"type": "redacted_thinking",
							"data": sig,
						})
					}
					continue
				}
				if sig := strings.TrimSpace(asString(p["thoughtSignature"])); sig != "" {
					blocks = append(blocks, map[string]any{
						"type":      "thinking",
						"thinking":  asString(p["text"]),
						"signature": sig,
					})
				}
				continue
			}

			if fc := firstMap(p["functionCall"], p["function_call"]); fc != nil {
				name := strings.TrimSpace(asString(fc["name"]))
				if name == "" {
					continue
				}
				toolSeq++
				callID := sanitizeToolCallID(asString(fc["id"]), "toolu_"+name, toolSeq)
				tracker.recordCall(name, callID)
				inputObj, ok := fc["args"].(map[string]any)
				if !ok || inputObj == nil {
					inputObj = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    callID,
					"name":  name,
					"input": inputObj,
				})
				continue
			}

			if fr := firstMap(p["functionResponse"], p["function_response"]); fr != nil {
				name := strings.TrimSpace(asString(fr["name"]))
				callID := tracker.resolveResponseID(name, strings.TrimSpace(asString(fr["id"])))
				toolSeq++
				callID = sanitizeToolCallID(callID, "toolu_"+name, toolSeq)
				toolResultBlocks = append(toolResultBlocks, map[string]any{
					"type":        "tool_result",
					"tool_use_id": callID,
					"content":     stringifyToolResponse(fr["response"]),
				})
				continue
			}

			if inline := firstMap(p["inlineData"], p["inline_data"]); inline != nil {
				mime := asString(inline["mimeType"])
				if mime == "" {
					mime = asString(inline["mime_type"])
				}
				if mime == "" {
					mime = "image/png"
				}
				if data := asString(inline["data"]); data != "" {
					blockType := "image"
					if isPDFMime(mime) {
						blockType = "document"
					}
					blocks = append(blocks, map[string]any{
						"type": blockType,
						"source": map[string]any{
							"type":       "base64",
							"media_type": mime,
							"data":       data,
						},
					})
				}
				continue
			}

			if fileData := firstMap(p["fileData"], p["file_data"]); fileData != nil {
				uri := strings.TrimSpace(asString(fileData["fileUri"]))
				if uri == "" {
					uri = strings.TrimSpace(asString(fileData["file_uri"]))
				}
				mime := strings.TrimSpace(asString(fileData["mimeType"]))
				if mime == "" {
					mime = strings.TrimSpace(asString(fileData["mime_type"]))
				}
				if uri != "" {
					note := "[Attached file: " + uri
					if mime != "" {
						note += " (" + mime + ")"
					}
					note += "]"
					blocks = append(blocks, map[string]any{
						"type": "text",
						"text": note,
					})
				}
				continue
			}

			if txt, ok := p["text"].(string); ok && txt != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": txt,
				})
			}
		}

		if anthRole == "assistant" {
			if len(blocks) > 0 {
				appendAnthropicMessage(&anthMessages, "assistant", blocks)
			}
			if len(toolResultBlocks) > 0 {
				appendAnthropicMessage(&anthMessages, "user", toolResultBlocks)
			}
		} else {
			combined := make([]any, 0, len(toolResultBlocks)+len(blocks))
			combined = append(combined, toolResultBlocks...)
			combined = append(combined, blocks...)
			if len(combined) > 0 {
				appendAnthropicMessage(&anthMessages, "user", combined)
			}
		}
	}
	if cacheEnabled && len(anthMessages) > 0 {
		attachAnthropicRollingBreakpoints(anthMessages)
	}
	out["messages"] = anthMessages

	// Tools
	if rawTools, ok := req["tools"].([]any); ok {
		var anthTools []any
		for _, rawGT := range rawTools {
			gt, ok := rawGT.(map[string]any)
			if !ok {
				continue
			}
			decls := firstSlice(gt["functionDeclarations"], gt["function_declarations"])
			for _, rawFD := range decls {
				fd, ok := rawFD.(map[string]any)
				if !ok {
					continue
				}
				fnName := strings.TrimSpace(asString(fd["name"]))
				if fnName == "" {
					continue
				}
				toolObj := map[string]any{"name": fnName}
				if desc := asString(fd["description"]); desc != "" {
					toolObj["description"] = desc
				}
				params := firstMap(fd["parameters"], firstMap(fd["parametersJsonSchema"], fd["parameters_json_schema"]))
				if params != nil {
					normParams, err := NormalizeSchemaTypes(params, 0)
					if err != nil {
						return nil, err
					}
					toolObj["input_schema"] = normParams
				} else {
					toolObj["input_schema"] = map[string]any{
						"type":       "object",
						"properties": map[string]any{},
					}
				}
				anthTools = append(anthTools, toolObj)
			}
		}
		if len(anthTools) > 0 {
			if cacheEnabled {
				if lastTool, ok := anthTools[len(anthTools)-1].(map[string]any); ok && lastTool != nil {
					lastTool["cache_control"] = epochCacheControl()
				}
			}
			out["tools"] = anthTools
		}
	}

	if tc := geminiToAnthropicToolChoice(req); tc != nil {
		// Anthropic rejects forced tool_choice (any/tool) while extended thinking is enabled.
		if _, hasThinking := out["thinking"]; hasThinking {
			if tcMap, ok := tc.(map[string]any); ok {
				tcType := asString(tcMap["type"])
				if tcType == "any" || tcType == "tool" {
					tc = map[string]any{"type": "auto"}
				}
			}
		}
		out["tool_choice"] = tc
	}

	return out, nil
}

// ConvertAnthropicJSONToCloudCode converts a non-streaming Anthropic Messages JSON response into CloudCode format.
func ConvertAnthropicJSONToCloudCode(anthResp map[string]any, approxPromptTokens int) map[string]any {
	resp := anthResp
	if resp == nil {
		resp = map[string]any{}
	}
	parts := make([]any, 0)
	approxOutputChars := 0

	if content, ok := resp["content"].([]any); ok {
		for i, rawBlock := range content {
			b, ok := rawBlock.(map[string]any)
			if !ok {
				continue
			}
			bType := asString(b["type"])
			switch bType {
			case "thinking":
				thinking := asString(b["thinking"])
				sig := strings.TrimSpace(asString(b["signature"]))
				if thinking != "" || sig != "" {
					approxOutputChars += utf8.RuneCountInString(thinking)
					part := map[string]any{
						"text":    thinking,
						"thought": true,
					}
					if sig != "" {
						part["thoughtSignature"] = sig
					}
					parts = append(parts, part)
				}
			case "redacted_thinking":
				if data := strings.TrimSpace(asString(b["data"])); data != "" {
					parts = append(parts, map[string]any{
						"text":             "",
						"thought":          true,
						"thoughtSignature": data,
						"redactedThinking": true,
					})
				}
			case "text":
				if txt := asString(b["text"]); txt != "" {
					approxOutputChars += utf8.RuneCountInString(txt)
					parts = append(parts, map[string]any{
						"text": txt,
					})
				}
			case "tool_use":
				inputObj, ok := b["input"].(map[string]any)
				if !ok || inputObj == nil {
					inputObj = map[string]any{}
				}
				if rawIn, err := marshalJSONNoEscape(inputObj); err == nil {
					approxOutputChars += utf8.RuneCount(rawIn)
				}
				id := asString(b["id"])
				if id == "" {
					id = fmt.Sprintf("toolu_%d", i)
				}
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{
						"id":   id,
						"name": asString(b["name"]),
						"args": inputObj,
					},
				})
			}
		}
	}

	var normUsage map[string]any
	if u, ok := resp["usage"].(map[string]any); ok && u != nil {
		baseIn, _ := asInt(u["input_tokens"])
		cacheCreate, _ := asInt(u["cache_creation_input_tokens"])
		cacheRead, _ := asInt(u["cache_read_input_tokens"])
		inTok := baseIn + cacheCreate + cacheRead
		if inTok <= 0 && approxPromptTokens > 0 {
			inTok = approxPromptTokens
		}
		outTok, _ := asInt(u["output_tokens"])
		if outTok <= 0 && approxOutputChars > 0 && approxPromptTokens > 0 && inTok == approxPromptTokens {
			outTok = (approxOutputChars + 3) / 4
			if outTok < 1 {
				outTok = 1
			}
		}
		normUsage = map[string]any{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
			"total_tokens":      inTok + outTok,
		}
		if cacheRead > 0 {
			normUsage["cached_content_tokens"] = cacheRead
		}
	} else if approxPromptTokens > 0 {
		estOut := 0
		if approxOutputChars > 0 {
			estOut = (approxOutputChars + 3) / 4
			if estOut < 1 {
				estOut = 1
			}
		}
		normUsage = map[string]any{
			"prompt_tokens":     approxPromptTokens,
			"completion_tokens": estOut,
			"total_tokens":      approxPromptTokens + estOut,
		}
	}

	stopReason := asString(resp["stop_reason"])
	if stopReason == "" {
		stopReason = "end_turn"
	}
	return map[string]any{
		"response": BuildCloudCodeResponseObject(parts, MapAnthropicStopReason(stopReason), normUsage),
	}
}

// StreamAnthropicSSEToCloudCode translates an Anthropic Messages SSE stream into CloudCode SSE frames.
func StreamAnthropicSSEToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	if upstream == nil {
		return errors.New("nil upstream reader")
	}
	if emit == nil {
		return errors.New("nil event emitter")
	}
	maxLineBytes := opts.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = MaxSSELineBytes
	}
	approxPromptTokens := opts.ApproxPromptTokens
	if approxPromptTokens < 0 {
		approxPromptTokens = 0
	}

	toolIDs := make(map[int]string)
	toolNames := make(map[int]string)
	toolInputJSON := make(map[int]*strings.Builder)
	toolInitialInput := make(map[int]map[string]any)
	thinkingSigs := make(map[int]*strings.Builder)
	totalToolInputBytes := 0
	inputTokens := 0
	cacheReadTokens := 0
	outputTokens := 0
	approxOutputChars := 0
	emittedUsage := false
	sawTerminator := false

	resolveToolArgs := func(idx int) (map[string]any, bool) {
		if sb := toolInputJSON[idx]; sb != nil && sb.Len() > 0 {
			return parseStrictJSONObject(sb.String())
		}
		if initMap := toolInitialInput[idx]; initMap != nil {
			return initMap, true
		}
		return map[string]any{}, true
	}

	flushPendingToolBlocks := func() error {
		if len(toolNames) == 0 {
			return nil
		}
		indices := make([]int, 0, len(toolNames))
		for idx := range toolNames {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		for _, idx := range indices {
			name := toolNames[idx]
			id := toolIDs[idx]
			argsObj, okParse := resolveToolArgs(idx)
			delete(toolNames, idx)
			delete(toolIDs, idx)
			delete(toolInputJSON, idx)
			delete(toolInitialInput, idx)
			var outPart map[string]any
			if !okParse {
				warn := fmt.Sprintf("[Skipped malformed tool call %q: invalid JSON arguments]", name)
				approxOutputChars += utf8.RuneCountInString(warn)
				outPart = map[string]any{"text": warn}
			} else {
				outPart = map[string]any{
					"functionCall": map[string]any{
						"id":   id,
						"name": name,
						"args": argsObj,
					},
				}
			}
			if err := emit(map[string]any{
				"response": BuildCloudCodeResponseObject(
					[]any{outPart},
					"",
					nil,
				),
			}); err != nil {
				return err
			}
		}
		return nil
	}

	err := readSSELines(upstream, maxLineBytes, func(line string) (bool, error) {
		if !strings.HasPrefix(line, "data:") {
			return false, nil
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			return false, nil
		}
		if data == "[DONE]" {
			sawTerminator = true
			return false, nil
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil || ev == nil {
			return false, nil
		}

		evType := asString(ev["type"])
		if evType == "message_stop" {
			sawTerminator = true
		}
		switch evType {
		case "error":
			msg := ""
			if errObj, ok := ev["error"].(map[string]any); ok {
				msg = asString(errObj["message"])
			}
			if msg == "" {
				msg = asString(ev["message"])
			}
			if msg == "" {
				msg = "Anthropic SSE stream error"
			}
			return false, errors.New(msg)

		case "message_start":
			if msgObj, ok := ev["message"].(map[string]any); ok {
				if u, ok := msgObj["usage"].(map[string]any); ok {
					baseIn, _ := asInt(u["input_tokens"])
					cacheCreate, _ := asInt(u["cache_creation_input_tokens"])
					cacheRead, _ := asInt(u["cache_read_input_tokens"])
					inputTokens = baseIn + cacheCreate + cacheRead
					cacheReadTokens = cacheRead
				}
			}

		case "content_block_start":
			idx, okIdx := asExactInt(ev["index"])
			if !okIdx {
				idx = 0
			}
			if cb, ok := ev["content_block"].(map[string]any); ok {
				switch asString(cb["type"]) {
				case "thinking":
					sb := &strings.Builder{}
					if sig := strings.TrimSpace(asString(cb["signature"])); sig != "" {
						sb.WriteString(sig)
					}
					thinkingSigs[idx] = sb
				case "redacted_thinking":
					if data := strings.TrimSpace(asString(cb["data"])); data != "" {
						if err := emit(map[string]any{
							"response": BuildCloudCodeResponseObject([]any{map[string]any{
								"text":             "",
								"thought":          true,
								"thoughtSignature": data,
								"redactedThinking": true,
							}}, "", nil),
						}); err != nil {
							return false, err
						}
					}
				case "tool_use":
					if _, exists := toolNames[idx]; !exists && len(toolNames) >= maxPendingStreamToolCalls {
						return false, fmt.Errorf("Anthropic SSE exceeded maximum pending tool blocks (%d)", maxPendingStreamToolCalls)
					}
					id := asString(cb["id"])
					if id == "" {
						id = fmt.Sprintf("toolu_%d", idx)
					}
					toolIDs[idx] = id
					toolNames[idx] = asString(cb["name"])
					toolInputJSON[idx] = &strings.Builder{}
					if initMap, ok := cb["input"].(map[string]any); ok && len(initMap) > 0 {
						toolInitialInput[idx] = initMap
					} else {
						delete(toolInitialInput, idx)
					}
				}
			}

		case "content_block_delta":
			idx, okIdx := asExactInt(ev["index"])
			if !okIdx {
				idx = 0
			}
			delta, ok := ev["delta"].(map[string]any)
			if !ok || delta == nil {
				return false, nil
			}
			switch asString(delta["type"]) {
			case "thinking_delta":
				if thinking := asString(delta["thinking"]); thinking != "" {
					approxOutputChars += utf8.RuneCountInString(thinking)
					if err := emit(map[string]any{
						"response": BuildCloudCodeResponseObject([]any{map[string]any{"text": thinking, "thought": true}}, "", nil),
					}); err != nil {
						return false, err
					}
				}
			case "signature_delta":
				if sig := asString(delta["signature"]); sig != "" {
					sb := thinkingSigs[idx]
					if sb == nil {
						sb = &strings.Builder{}
						thinkingSigs[idx] = sb
					}
					sb.WriteString(sig)
				}
			case "text_delta":
				if text := asString(delta["text"]); text != "" {
					approxOutputChars += utf8.RuneCountInString(text)
					if err := emit(map[string]any{
						"response": BuildCloudCodeResponseObject([]any{map[string]any{"text": text}}, "", nil),
					}); err != nil {
						return false, err
					}
				}
			case "input_json_delta":
				if partial := asString(delta["partial_json"]); partial != "" {
					if sb, exists := toolInputJSON[idx]; exists && sb != nil {
						totalToolInputBytes += len(partial)
						if totalToolInputBytes > maxStreamToolArgsBytes {
							return false, fmt.Errorf("Anthropic SSE tool input exceeded maximum allowed size (%d bytes)", maxStreamToolArgsBytes)
						}
						approxOutputChars += utf8.RuneCountInString(partial)
						sb.WriteString(partial)
					}
				}
			}

		case "content_block_stop":
			idx, okIdx := asExactInt(ev["index"])
			if !okIdx {
				idx = 0
			}
			if sb := thinkingSigs[idx]; sb != nil {
				if sb.Len() > 0 {
					if err := emit(map[string]any{
						"response": BuildCloudCodeResponseObject([]any{map[string]any{
							"text":             "",
							"thought":          true,
							"thoughtSignature": sb.String(),
						}}, "", nil),
					}); err != nil {
						return false, err
					}
				}
				delete(thinkingSigs, idx)
			}
			if name, exists := toolNames[idx]; exists {
				id := toolIDs[idx]
				argsObj, okParse := resolveToolArgs(idx)
				delete(toolNames, idx)
				delete(toolIDs, idx)
				delete(toolInputJSON, idx)
				delete(toolInitialInput, idx)
				var outPart map[string]any
				if !okParse {
					warn := fmt.Sprintf("[Skipped malformed tool call %q: invalid JSON arguments]", name)
					approxOutputChars += utf8.RuneCountInString(warn)
					outPart = map[string]any{"text": warn}
				} else {
					outPart = map[string]any{
						"functionCall": map[string]any{
							"id":   id,
							"name": name,
							"args": argsObj,
						},
					}
				}
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject(
						[]any{outPart},
						"",
						nil,
					),
				}); err != nil {
					return false, err
				}
			}

		case "message_delta":
			delta, _ := ev["delta"].(map[string]any)
			if u, ok := ev["usage"].(map[string]any); ok && u != nil {
				_, hasIn := u["input_tokens"]
				_, hasCC := u["cache_creation_input_tokens"]
				_, hasCR := u["cache_read_input_tokens"]
				if (hasIn && u["input_tokens"] != nil) || (hasCC && u["cache_creation_input_tokens"] != nil) || (hasCR && u["cache_read_input_tokens"] != nil) {
					baseIn, _ := asInt(u["input_tokens"])
					cc, _ := asInt(u["cache_creation_input_tokens"])
					cr, _ := asInt(u["cache_read_input_tokens"])
					deltaIn := baseIn + cc + cr
					if deltaIn > inputTokens {
						inputTokens = deltaIn
					}
					if cr > cacheReadTokens {
						cacheReadTokens = cr
					}
				}
				if outVal, ok := asInt(u["output_tokens"]); ok && outVal > 0 {
					outputTokens = outVal
				}
			}
			stopReason := ""
			if delta != nil {
				stopReason = asString(delta["stop_reason"])
			}
			if stopReason != "" && stopReason != "null" {
				sawTerminator = true
				if err := flushPendingToolBlocks(); err != nil {
					return false, err
				}
				effIn := inputTokens
				if effIn <= 0 {
					effIn = approxPromptTokens
				}
				effOut := outputTokens
				if effOut <= 0 && approxOutputChars > 0 {
					effOut = (approxOutputChars + 3) / 4
					if effOut < 1 {
						effOut = 1
					}
				}
				var uObj map[string]any
				if effIn > 0 || effOut > 0 {
					uObj = map[string]any{
						"prompt_tokens":     effIn,
						"completion_tokens": effOut,
						"total_tokens":      effIn + effOut,
					}
					if cacheReadTokens > 0 {
						uObj["cached_content_tokens"] = cacheReadTokens
					}
					emittedUsage = true
				}
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject([]any{}, MapAnthropicStopReason(stopReason), uObj),
				}); err != nil {
					return false, err
				}
			}
		}

		return false, nil
	})
	if err != nil {
		return err
	}
	if !sawTerminator {
		return errors.New("Anthropic SSE stream ended without message_stop or stop_reason")
	}

	// Flush any pending Anthropic tool_use blocks if stream reached EOF before content_block_stop
	if err := flushPendingToolBlocks(); err != nil {
		return err
	}

	if !emittedUsage && (inputTokens > 0 || approxPromptTokens > 0) {
		effIn := inputTokens
		if effIn <= 0 {
			effIn = approxPromptTokens
		}
		effOut := outputTokens
		if effOut <= 0 && approxOutputChars > 0 {
			effOut = (approxOutputChars + 3) / 4
			if effOut < 1 {
				effOut = 1
			}
		}
		uObj := map[string]any{
			"prompt_tokens":     effIn,
			"completion_tokens": effOut,
			"total_tokens":      effIn + effOut,
		}
		if cacheReadTokens > 0 {
			uObj["cached_content_tokens"] = cacheReadTokens
		}
		return emit(map[string]any{
			"response": map[string]any{
				"usageMetadata": OpenAIUsageToGemini(uObj),
			},
		})
	}

	return nil
}

// ---------------------------------------------------------------------------
// Native GenAI Helpers
// ---------------------------------------------------------------------------

// ApplyGenAIThinkingEffort injects thinkingConfig.thinkingBudget onto a cloned Gemini request.
func ApplyGenAIThinkingEffort(innerGeminiReq map[string]any, effectiveEffort string) map[string]any {
	normEffort := NormalizeEffortValue(effectiveEffort)
	if normEffort == "" {
		return innerGeminiReq
	}
	genReq := deepCloneMap(innerGeminiReq)
	cfgKey := "generationConfig"
	if _, hasSnake := genReq["generation_config"]; hasSnake {
		if _, hasCamel := genReq["generationConfig"]; !hasCamel {
			cfgKey = "generation_config"
		}
	}
	genCfg, ok := genReq[cfgKey].(map[string]any)
	if !ok || genCfg == nil {
		genCfg = map[string]any{}
		genReq[cfgKey] = genCfg
	}
	thinkKey := "thinkingConfig"
	if _, hasSnake := genCfg["thinking_config"]; hasSnake {
		if _, hasCamel := genCfg["thinkingConfig"]; !hasCamel {
			thinkKey = "thinking_config"
		}
	}
	thinkCfg, ok := genCfg[thinkKey].(map[string]any)
	if !ok || thinkCfg == nil {
		thinkCfg = map[string]any{}
		genCfg[thinkKey] = thinkCfg
	}
	budgetKey := "thinkingBudget"
	if thinkKey == "thinking_config" {
		budgetKey = "thinking_budget"
	}
	if normEffort == "none" {
		thinkCfg[budgetKey] = 0
	} else if budget := MapEffortToAnthropicBudget(normEffort, 65536); budget > 0 {
		thinkCfg[budgetKey] = budget
	}
	return genReq
}

// ApplyGenAIThinkingEffortForModel injects model-appropriate Gemini thinking config
// (thinkingLevel for Gemini 3 models, minimum valid thinkingBudget for Gemini 2.5 Pro when off,
// and standard thinkingBudget otherwise).
func ApplyGenAIThinkingEffortForModel(innerGeminiReq map[string]any, effectiveEffort string, actualModelID string) map[string]any {
	normEffort := NormalizeEffortValue(effectiveEffort)
	if normEffort == "" {
		return innerGeminiReq
	}
	m := strings.ToLower(strings.TrimSpace(actualModelID))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	isGemini3 := strings.HasPrefix(m, "gemini-3")
	isGemini25Pro := strings.Contains(m, "gemini-2.5-pro")
	if !isGemini3 && !isGemini25Pro {
		return ApplyGenAIThinkingEffort(innerGeminiReq, effectiveEffort)
	}
	genReq := deepCloneMap(innerGeminiReq)
	if genReq == nil {
		genReq = map[string]any{}
	}
	cfgKey := "generationConfig"
	if _, hasSnake := genReq["generation_config"]; hasSnake {
		if _, hasCamel := genReq["generationConfig"]; !hasCamel {
			cfgKey = "generation_config"
		}
	}
	genCfg, ok := genReq[cfgKey].(map[string]any)
	if !ok || genCfg == nil {
		genCfg = map[string]any{}
		genReq[cfgKey] = genCfg
	}
	thinkKey := "thinkingConfig"
	if _, hasSnake := genCfg["thinking_config"]; hasSnake {
		if _, hasCamel := genCfg["thinkingConfig"]; !hasCamel {
			thinkKey = "thinking_config"
		}
	}
	thinkCfg, ok := genCfg[thinkKey].(map[string]any)
	if !ok || thinkCfg == nil {
		thinkCfg = map[string]any{}
		genCfg[thinkKey] = thinkCfg
	}
	if isGemini3 {
		level := MapEffortToGeminiLevel(normEffort)
		if level == "" {
			// Gemini 3 Pro does not permit disabling thinking (budget=0); LOW is universally accepted.
			level = "LOW"
		}
		levelKey := "thinkingLevel"
		if thinkKey == "thinking_config" {
			levelKey = "thinking_level"
		}
		thinkCfg[levelKey] = level
		delete(thinkCfg, "thinkingBudget")
		delete(thinkCfg, "thinking_budget")
		return genReq
	}
	// Gemini 2.5 Pro cannot disable thinking (thinkingBudget=0 returns HTTP 400).
	budgetKey := "thinkingBudget"
	if thinkKey == "thinking_config" {
		budgetKey = "thinking_budget"
	}
	if normEffort == "none" {
		thinkCfg[budgetKey] = 128
		delete(thinkCfg, "thinkingLevel")
		delete(thinkCfg, "thinking_level")
		return genReq
	}
	return ApplyGenAIThinkingEffort(innerGeminiReq, effectiveEffort)
}

// WrapGenAISSEToCloudCode wraps raw Google GenAI SSE frames in CloudCode `{"response": ...}` envelopes.
func WrapGenAISSEToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	if upstream == nil {
		return errors.New("nil upstream reader")
	}
	if emit == nil {
		return errors.New("nil event emitter")
	}
	maxLineBytes := opts.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = MaxSSELineBytes
	}
	sawTerminator := false
	err := readSSELines(upstream, maxLineBytes, func(line string) (bool, error) {
		if !strings.HasPrefix(line, "data:") {
			return false, nil
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			return false, nil
		}
		if data == "[DONE]" {
			sawTerminator = true
			return false, nil
		}
		var genResp any
		if err := json.Unmarshal([]byte(data), &genResp); err != nil {
			return false, nil
		}
		if genMap, ok := genResp.(map[string]any); ok {
			if msg := ExtractProviderJSONError(genMap); msg != "" {
				return false, errors.New(msg)
			}
			if genAIResponseHasFinish(genMap) {
				sawTerminator = true
			}
		}
		if err := emit(map[string]any{"response": genResp}); err != nil {
			return false, err
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if !sawTerminator {
		return errors.New("GenAI SSE stream ended without a finish reason")
	}
	return nil
}

func genAIResponseHasFinish(genMap map[string]any) bool {
	cands, _ := genMap["candidates"].([]any)
	if len(cands) == 0 {
		return false
	}
	cand, _ := cands[0].(map[string]any)
	if cand == nil {
		return false
	}
	fr := asString(cand["finishReason"])
	if fr == "" {
		fr = asString(cand["finish_reason"])
	}
	return fr != "" && fr != "null"
}

// ExtractProviderJSONError returns a provider error message from an HTTP 200 JSON body, if present.
func ExtractProviderJSONError(parsed map[string]any) string {
	if parsed == nil {
		return ""
	}
	if errVal, ok := parsed["error"]; ok && errVal != nil {
		switch e := errVal.(type) {
		case string:
			if strings.TrimSpace(e) != "" {
				return e
			}
		case map[string]any:
			if m := asString(e["message"]); strings.TrimSpace(m) != "" {
				return m
			}
			return "Provider returned an error object"
		default:
			return "Provider returned an error"
		}
	}
	if strings.EqualFold(asString(parsed["type"]), "error") {
		if m := asString(parsed["message"]); strings.TrimSpace(m) != "" {
			return m
		}
		return "Provider returned an error"
	}
	return ""
}

func firstMap(a, b any) map[string]any {
	if m, ok := a.(map[string]any); ok && m != nil {
		return m
	}
	if m, ok := b.(map[string]any); ok && m != nil {
		return m
	}
	return nil
}

func firstSlice(a, b any) []any {
	if s, ok := a.([]any); ok && s != nil {
		return s
	}
	if s, ok := b.([]any); ok && s != nil {
		return s
	}
	return nil
}

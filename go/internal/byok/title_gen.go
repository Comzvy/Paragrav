package byok

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxConversationTitleRunes limits auto-generated conversation titles so they
	// fit cleanly in mobile and desktop headers without ellipsis truncation.
	MaxConversationTitleRunes = 28

	// TitlePolicyMarker marks requests already rewritten by the title policy.
	TitlePolicyMarker = "[Paragrav Title Policy]"

	titleGenSystemMarker1  = "You are a conversation title generator."
	titleGenSystemMarker2  = "Respond with ONLY a short conversation title"
	titleGenContentsPrefix = "You are a conversation title generator. The message provided is a transcript of a USER's request"

	maxTitleResponseBufferBytes = 128 * 1024
)

var (
	titlePolicyReplacement = fmt.Sprintf(
		`Respond with ONLY a short, accurate conversation title describing the core topic or goal of the USER's request: 2-4 words, strictly %d characters or fewer (including spaces), title-cased, no quotes, no trailing punctuation, and no prefix or explanation. Focus on the specific subject, feature, or problem instead of generic verbs or filler words (avoid "Help", "Please", "Request", "Question", "Fix the", "Create a", "Tolong", "Bantu", "Buat"). Do not repeat the project, repository, or app name when obvious from context — prefer the concrete topic (e.g. "UI Redesign Concepts" instead of "Redesign My App UI Concepts"). Match the language of the USER's request while keeping technical terms, file names, abbreviations, and acronyms as-is. Do not include markdown headers or syntax in your response.`,
		MaxConversationTitleRunes,
	)

	titleWeakTrailingWords = map[string]bool{
		"and": true, "or": true, "for": true, "the": true, "a": true, "an": true,
		"of": true, "in": true, "on": true, "to": true, "with": true, "by": true,
		"at": true, "from": true, "dan": true, "atau": true, "untuk": true,
		"di": true, "ke": true, "dari": true, "yang": true, "dengan": true,
		"&": true, "-": true, "/": true, ":": true, "+": true, "vs": true,
	}

	titleFillerPrefixes = []string{
		"please",
		"help me",
		"tolong",
		"bantu",
	}
)

func extractPartsTextJoined(parts []any) string {
	var sb strings.Builder
	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if thought, _ := part["thought"].(bool); thought {
			continue
		}
		if txt := asString(part["text"]); txt != "" {
			sb.WriteString(txt)
		}
	}
	return sb.String()
}

func extractSystemInstructionText(req map[string]any) string {
	if req == nil {
		return ""
	}
	sysInst := firstMap(req["systemInstruction"], req["system_instruction"])
	if sysInst == nil {
		return ""
	}
	parts, _ := sysInst["parts"].([]any)
	return extractPartsTextJoined(parts)
}

// IsConversationTitleRequest reports whether a Gemini/CloudCode generateContent
// request came from the upstream conversation title generator. Supports both bare
// Gemini requests and CloudCode `{"model":..., "request":{...}}` envelopes.
func IsConversationTitleRequest(req map[string]any) bool {
	if req == nil {
		return false
	}
	inner := req
	if sub, ok := req["request"].(map[string]any); ok && sub != nil {
		if extractSystemInstructionText(sub) != "" || sub["contents"] != nil {
			inner = sub
		}
	}
	return isConversationTitleInner(inner)
}

func isConversationTitleInner(req map[string]any) bool {
	if req == nil {
		return false
	}
	sysText := extractSystemInstructionText(req)
	if strings.Contains(sysText, TitlePolicyMarker) {
		return true
	}
	if strings.Contains(sysText, titleGenSystemMarker1) &&
		strings.Contains(sysText, titleGenSystemMarker2) {
		return true
	}
	// Fallback: single-turn user request carrying the upstream title prompt.
	if contents, ok := req["contents"].([]any); ok && len(contents) == 1 {
		turn, ok := contents[0].(map[string]any)
		if !ok {
			return false
		}
		role := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
		if role != "" && role != "user" {
			return false
		}
		parts, _ := turn["parts"].([]any)
		text := extractPartsTextJoined(parts)
		if strings.Contains(text, titleGenContentsPrefix) {
			return true
		}
	}
	return false
}

func rewriteTitleInstructionText(sys string) string {
	if strings.Contains(sys, TitlePolicyMarker) {
		return sys
	}
	base := strings.TrimSpace(sys)
	if idx := strings.Index(base, titleGenSystemMarker2); idx >= 0 {
		base = strings.TrimSpace(base[:idx])
	}
	if base == "" {
		return TitlePolicyMarker + " " + titlePolicyReplacement
	}
	return base + " " + TitlePolicyMarker + " " + titlePolicyReplacement
}

func cloneJSONMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneJSONValue(v)
	}
	return out
}

func cloneJSONValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneJSONMap(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = cloneJSONValue(item)
		}
		return cp
	default:
		return v
	}
}

func rewriteSystemInstructionMap(sysInst map[string]any) map[string]any {
	out := cloneJSONMap(sysInst)
	parts, _ := out["parts"].([]any)
	if len(parts) == 0 {
		out["parts"] = []any{map[string]any{"text": TitlePolicyMarker + " " + titlePolicyReplacement}}
		return out
	}
	var fullText strings.Builder
	firstTextIdx := -1
	for i, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if txt, hasText := part["text"]; hasText {
			if s, ok := txt.(string); ok {
				if firstTextIdx == -1 {
					firstTextIdx = i
				}
				fullText.WriteString(s)
			}
		}
	}
	rewritten := rewriteTitleInstructionText(fullText.String())
	if firstTextIdx == -1 {
		out["parts"] = append(parts, map[string]any{"text": rewritten})
		return out
	}
	newParts := make([]any, 0, len(parts))
	for i, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			newParts = append(newParts, raw)
			continue
		}
		if _, hasText := part["text"]; hasText {
			if i == firstTextIdx {
				partCopy := cloneJSONMap(part)
				partCopy["text"] = rewritten
				newParts = append(newParts, partCopy)
			}
			continue
		}
		newParts = append(newParts, cloneJSONValue(part))
	}
	out["parts"] = newParts
	return out
}

// RewriteConversationTitleRequest rewrites the upstream title-generation prompt
// in-place on a cloned request map without mutating req. It returns (out, true)
// when req is a conversation title generation request. Unwraps CloudCode
// `{"request": ...}` envelopes, strips unused tools/toolConfig, and truncates
// oversized first-turn user text to save tokens.
func RewriteConversationTitleRequest(req map[string]any) (map[string]any, bool) {
	if !IsConversationTitleRequest(req) {
		return req, false
	}
	out := cloneJSONMap(req)
	target := out
	if sub, ok := out["request"].(map[string]any); ok && sub != nil {
		if extractSystemInstructionText(sub) != "" || sub["contents"] != nil {
			target = sub
		}
	}
	delete(target, "tools")
	delete(target, "toolConfig")
	delete(target, "tool_config")
	truncateTitleContents(target)

	if sysKey := "systemInstruction"; target[sysKey] != nil {
		if sysInst, ok := target[sysKey].(map[string]any); ok {
			target[sysKey] = rewriteSystemInstructionMap(sysInst)
			return out, true
		}
	}
	if sysKey := "system_instruction"; target[sysKey] != nil {
		if sysInst, ok := target[sysKey].(map[string]any); ok {
			target[sysKey] = rewriteSystemInstructionMap(sysInst)
			return out, true
		}
	}

	// Fallback: rewrite the first text part inside single-turn contents.
	if contents, ok := target["contents"].([]any); ok && len(contents) > 0 {
		if turn, ok := contents[0].(map[string]any); ok {
			if parts, ok := turn["parts"].([]any); ok {
				for i, raw := range parts {
					part, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					if s, ok := part["text"].(string); ok {
						part["text"] = rewriteTitleInstructionText(s)
						parts[i] = part
						turn["parts"] = parts
						break
					}
				}
			}
		}
	}
	return out, true
}

func truncateTitleContents(target map[string]any) {
	if target == nil {
		return
	}
	contents, ok := target["contents"].([]any)
	if !ok || len(contents) == 0 {
		return
	}
	turn, ok := contents[0].(map[string]any)
	if !ok || turn == nil {
		return
	}
	parts, ok := turn["parts"].([]any)
	if !ok {
		return
	}
	const maxTitleContentRunes = 6000
	budget := maxTitleContentRunes
	kept := make([]any, 0, len(parts))
	for _, rawPart := range parts {
		p, ok := rawPart.(map[string]any)
		if !ok || p == nil {
			continue
		}
		txt, hasText := p["text"].(string)
		if !hasText {
			kept = append(kept, p)
			continue
		}
		runes := []rune(txt)
		if len(runes) > budget {
			pCopy := cloneJSONMap(p)
			pCopy["text"] = string(runes[:budget]) + "\n[... transcript truncated ...]"
			kept = append(kept, pCopy)
			budget = 0
			break
		}
		budget -= len(runes)
		kept = append(kept, p)
	}
	if len(kept) > 0 {
		turn["parts"] = kept
	}
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func stripTrailingTitlePunct(s string) string {
	s = strings.TrimRightFunc(s, func(r rune) bool {
		switch r {
		case '.', ',', ':', ';', '!', '?', '-', '–', '—', '…', '/', '&', '"', '\'', '“', '”', '‘', '’', '`':
			return true
		}
		return unicode.IsSpace(r)
	})
	return strings.TrimSpace(s)
}

func stripLeadingLabelPrefix(s string) string {
	prefixes := []string{
		"conversation title:",
		"conversation title：",
		"title:",
		"title：",
		"judul:",
		"judul：",
		"topic:",
		"topic：",
		"topik:",
		"topik：",
		"summary:",
		"summary：",
		"ringkasan:",
		"ringkasan：",
		"subject:",
		"subject：",
		"subjek:",
		"subjek：",
	}
	for pass := 0; pass < 2; pass++ {
		low := strings.ToLower(s)
		changed := false
		for _, pref := range prefixes {
			if strings.HasPrefix(low, pref) {
				s = strings.TrimSpace(s[len(pref):])
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return s
}

func stripSymmetricUnderscoreToken(s string) string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return ""
	}
	for i, w := range words {
		if len(w) >= 3 && strings.HasPrefix(w, "_") && strings.HasSuffix(w, "_") {
			inner := w[1 : len(w)-1]
			if !strings.Contains(inner, "_") {
				words[i] = inner
			}
		}
	}
	return strings.Join(words, " ")
}

func stripMarkdownAndQuotes(s string) string {
	s = strings.TrimSpace(s)
	// Strip leading markdown header hashes and list bullets.
	for {
		prev := s
		s = strings.TrimSpace(s)
		s = strings.TrimLeft(s, "#")
		s = strings.TrimSpace(s)
		for _, bullet := range []string{"- ", "* ", "• ", "· ", "– ", "— "} {
			if strings.HasPrefix(s, bullet) {
				s = strings.TrimSpace(s[len(bullet):])
				break
			}
		}
		s = stripLeadingLabelPrefix(s)
		s = strings.TrimSpace(s)
		// Strip inline markdown markers (keep underscores inside words like snake_case).
		s = strings.ReplaceAll(s, "**", "")
		s = strings.ReplaceAll(s, "~~", "")
		s = strings.ReplaceAll(s, "`", "")
		s = strings.Trim(s, "*")
		s = stripSymmetricUnderscoreToken(s)
		// Unwrap surrounding/dangling quotes.
		for {
			qPrev := s
			s = strings.TrimSpace(s)
			s = strings.TrimLeftFunc(s, func(r rune) bool {
				return r == '"' || r == '\'' || r == '“' || r == '”' || r == '‘' || r == '’' || r == '`'
			})
			s = strings.TrimRightFunc(s, func(r rune) bool {
				return r == '"' || r == '\'' || r == '“' || r == '”' || r == '‘' || r == '’' || r == '`'
			})
			s = strings.TrimSpace(s)
			if s == qPrev {
				break
			}
		}
		s = collapseWhitespace(s)
		if s == prev {
			break
		}
	}
	return s
}

func stripRedundantWorkspaceHints(title string, hints []string) string {
	cur := title
	for _, rawHint := range hints {
		hint := strings.TrimSpace(rawHint)
		if utf8.RuneCountInString(hint) < 3 {
			continue
		}
		words := strings.Fields(cur)
		if len(words) < 2 {
			continue
		}
		lowHint := strings.ToLower(hint)
		var kept []string
		removed := false
		for _, w := range words {
			clean := strings.Trim(w, `"'()[]{}.,:;!?-–—/\\`)
			if strings.ToLower(clean) == lowHint {
				removed = true
				continue
			}
			kept = append(kept, w)
		}
		if !removed || len(kept) == 0 {
			continue
		}
		// Require at least 2 words or 1 meaningful word >= 3 runes remaining.
		if len(kept) == 1 && utf8.RuneCountInString(stripTrailingTitlePunct(kept[0])) < 3 {
			continue
		}
		cur = collapseWhitespace(strings.Join(kept, " "))
		cur = trimWeakEdges(cur)
	}
	return cur
}

func trimWeakEdges(s string) string {
	words := strings.Fields(s)
	for len(words) > 1 {
		last := strings.ToLower(strings.Trim(words[len(words)-1], `"'()[]{}.,:;!?`))
		if titleWeakTrailingWords[last] {
			words = words[:len(words)-1]
			continue
		}
		break
	}
	for len(words) > 1 {
		first := strings.ToLower(strings.Trim(words[0], `"'()[]{}.,:;!?`))
		if titleWeakTrailingWords[first] {
			words = words[1:]
			continue
		}
		break
	}
	return collapseWhitespace(strings.Join(words, " "))
}

func stripLeadingFillerPrefixes(title string) string {
	cur := title
	for pass := 0; pass < 2; pass++ {
		words := strings.Fields(cur)
		if len(words) < 2 {
			break
		}
		matched := false
		for _, pref := range titleFillerPrefixes {
			prefWords := strings.Fields(pref)
			if len(words)-len(prefWords) < 2 {
				continue
			}
			ok := true
			for i, pw := range prefWords {
				clean := strings.ToLower(strings.Trim(words[i], `"'()[]{}.,:;!?`))
				if clean != pw {
					ok = false
					break
				}
			}
			if ok {
				cur = collapseWhitespace(strings.Join(words[len(prefWords):], " "))
				matched = true
				break
			}
		}
		if !matched {
			break
		}
	}
	return cur
}

func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

func clampTitleToMaxRunes(s string, maxRunes int) string {
	if runeLen(s) <= maxRunes {
		return stripTrailingTitlePunct(s)
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return ""
	}
	var kept []string
	total := 0
	for _, w := range words {
		wLen := runeLen(w)
		add := wLen
		if len(kept) > 0 {
			add++ // space
		}
		if total+add > maxRunes {
			break
		}
		kept = append(kept, w)
		total += add
	}
	if len(kept) == 0 {
		firstRunes := []rune(words[0])
		if len(firstRunes) > maxRunes {
			firstRunes = firstRunes[:maxRunes]
		}
		return stripTrailingTitlePunct(string(firstRunes))
	}
	clamped := strings.Join(kept, " ")
	clamped = trimWeakEdges(clamped)
	clamped = stripTrailingTitlePunct(clamped)
	if clamped == "" {
		// Fallback to first kept word if trimWeakEdges dropped everything.
		clamped = stripTrailingTitlePunct(kept[0])
	}
	return clamped
}

// SanitizeGeneratedTitle cleans and word-boundary-clamps an auto-generated
// conversation title to maxRunes Unicode code points.
func SanitizeGeneratedTitle(raw string, maxRunes int, workspaceHints ...string) string {
	if maxRunes <= 0 {
		maxRunes = MaxConversationTitleRunes
	}
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	line := ""
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			continue
		}
		low := strings.ToLower(trimmed)
		if strings.HasPrefix(low, "```") {
			continue
		}
		line = trimmed
		break
	}
	if line == "" {
		return ""
	}
	// Strip closing fence if title ended with one on the same line.
	if idx := strings.Index(line, "```"); idx > 0 {
		line = strings.TrimSpace(line[:idx])
	}
	cleaned := stripMarkdownAndQuotes(line)
	if cleaned == "" {
		return ""
	}
	cleaned = stripRedundantWorkspaceHints(cleaned, workspaceHints)
	cleaned = stripLeadingFillerPrefixes(cleaned)
	cleaned = collapseWhitespace(cleaned)
	cleaned = stripTrailingTitlePunct(cleaned)
	if cleaned == "" {
		// Fallback to basic collapse of first line clamped to maxRunes.
		fallback := collapseWhitespace(line)
		return clampTitleToMaxRunes(fallback, maxRunes)
	}
	return clampTitleToMaxRunes(cleaned, maxRunes)
}

func sanitizeGeminiParts(parts []any, maxRunes int, workspaceHints []string) ([]any, bool) {
	var textBuf strings.Builder
	hasNonThoughtText := false
	hasNonTextNonThought := false
	firstThoughtSigKey := ""
	var firstThoughtSig any

	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			hasNonTextNonThought = true
			continue
		}
		thought, _ := part["thought"].(bool)
		txt, hasText := part["text"].(string)
		if thought {
			continue
		}
		if hasText {
			hasNonThoughtText = true
			textBuf.WriteString(txt)
			if firstThoughtSigKey == "" {
				if sig, ok := part["thoughtSignature"]; ok {
					firstThoughtSigKey = "thoughtSignature"
					firstThoughtSig = sig
				}
			}
			continue
		}
		hasNonTextNonThought = true
	}
	if !hasNonThoughtText || hasNonTextNonThought {
		return parts, false
	}
	sanitized := SanitizeGeneratedTitle(textBuf.String(), maxRunes, workspaceHints...)
	if sanitized == "" {
		return parts, false
	}

	// Preserve thought parts in order, replace non-thought text parts with a single sanitized text part.
	outParts := make([]any, 0, len(parts))
	inserted := false
	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			outParts = append(outParts, raw)
			continue
		}
		thought, _ := part["thought"].(bool)
		if thought {
			outParts = append(outParts, part)
			continue
		}
		if _, hasText := part["text"].(string); hasText {
			if !inserted {
				newPart := map[string]any{"text": sanitized}
				if firstThoughtSigKey != "" {
					newPart[firstThoughtSigKey] = firstThoughtSig
				}
				outParts = append(outParts, newPart)
				inserted = true
			}
			continue
		}
		outParts = append(outParts, part)
	}
	if !inserted {
		outParts = append(outParts, map[string]any{"text": sanitized})
	}
	return outParts, true
}

// SanitizeGeminiTitleResponseJSON sanitizes a non-streaming Gemini/CloudCode JSON
// response body from a title-generation call. Supports both direct GenAI and
// CloudCode {"response": ...} envelopes.
func SanitizeGeminiTitleResponseJSON(body []byte, maxRunes int, workspaceHints ...string) []byte {
	if maxRunes <= 0 {
		maxRunes = MaxConversationTitleRunes
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return body
	}
	var parsed map[string]any
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return body
	}
	target := parsed
	if inner, ok := parsed["response"].(map[string]any); ok && inner != nil {
		target = inner
	}
	candidates, _ := target["candidates"].([]any)
	if len(candidates) == 0 {
		return body
	}
	cand, ok := candidates[0].(map[string]any)
	if !ok || cand == nil {
		return body
	}
	content, ok := cand["content"].(map[string]any)
	if !ok || content == nil {
		return body
	}
	parts, ok := content["parts"].([]any)
	if !ok || len(parts) == 0 {
		return body
	}
	newParts, changed := sanitizeGeminiParts(parts, maxRunes, workspaceHints)
	if !changed {
		return body
	}
	content["parts"] = newParts
	out, err := marshalJSONNoEscape(parsed)
	if err != nil {
		return body
	}
	return out
}

// SanitizeGeminiTitleSSEBytes sanitizes a streaming Gemini/CloudCode SSE
// response body from a title-generation call by merging text deltas across
// chunks, preserving any thought parts, sanitizing the combined title once, and
// emitting a compact final SSE event. Supports both direct GenAI and CloudCode
// {"response": ...} envelopes.
func SanitizeGeminiTitleSSEBytes(body []byte, maxRunes int, workspaceHints ...string) []byte {
	if maxRunes <= 0 {
		maxRunes = MaxConversationTitleRunes
	}
	normalized := strings.ReplaceAll(string(body), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	blocks := strings.Split(normalized, "\n\n")

	var accumulatedText strings.Builder
	var preservedThoughtEvents []string
	var lastThought []any
	var finishReason string
	var usageMetadata any
	var modelVersion string
	var responseID string
	var createTime string
	var promptFeedback any
	var safetyRatings any
	var groundingMetadata any
	usedCloudCodeEnvelope := false
	sawAnyEnvelope := false
	sawDone := false
	badLanguage := false
	hasNonTextPart := false

	for _, blk := range blocks {
		blk = strings.TrimSpace(blk)
		if blk == "" {
			continue
		}
		var dataLines []string
		var otherLines []string
		for _, ln := range strings.Split(blk, "\n") {
			ln = strings.TrimSpace(ln)
			if strings.HasPrefix(ln, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(ln, "data:")))
			} else if ln != "" && !strings.HasPrefix(ln, ":") {
				otherLines = append(otherLines, ln)
			}
		}
		if len(dataLines) == 0 {
			continue
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			sawDone = true
			continue
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
			badLanguage = true
			break
		}
		target := parsed
		if inner, ok := parsed["response"].(map[string]any); ok && inner != nil {
			target = inner
			usedCloudCodeEnvelope = true
			sawAnyEnvelope = true
		} else {
			sawAnyEnvelope = true
		}
		if mv := asString(target["modelVersion"]); mv != "" {
			modelVersion = mv
		}
		if rid := asString(target["responseId"]); rid != "" {
			responseID = rid
		}
		if ct := asString(target["createTime"]); ct != "" {
			createTime = ct
		}
		if pf, ok := target["promptFeedback"]; ok && pf != nil {
			promptFeedback = pf
		}
		if um, ok := target["usageMetadata"]; ok && um != nil {
			usageMetadata = um
		}
		if um, ok := target["usage_metadata"]; ok && um != nil {
			usageMetadata = um
		}
		candidates, _ := target["candidates"].([]any)
		if len(candidates) == 0 {
			continue
		}
		cand, ok := candidates[0].(map[string]any)
		if !ok || cand == nil {
			continue
		}
		if fr := asString(cand["finishReason"]); fr != "" {
			finishReason = fr
		}
		if fr := asString(cand["finish_reason"]); fr != "" {
			finishReason = fr
		}
		if sr, ok := cand["safetyRatings"]; ok && sr != nil {
			safetyRatings = sr
		}
		if gm, ok := cand["groundingMetadata"]; ok && gm != nil {
			groundingMetadata = gm
		}
		content, ok := cand["content"].(map[string]any)
		if !ok || content == nil {
			continue
		}
		parts, ok := content["parts"].([]any)
		if !ok {
			continue
		}
		hasThoughtPart := false
		for _, rawPart := range parts {
			part, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			thought, _ := part["thought"].(bool)
			txt, hasText := part["text"].(string)
			if thought {
				hasThoughtPart = true
				continue
			}
			if hasText {
				accumulatedText.WriteString(txt)
			} else {
				hasNonTextPart = true
			}
		}
		if hasThoughtPart {
			lastThought = parts // keep exact thought parts for preservation
			preservedThoughtEvents = append(preservedThoughtEvents, "data: "+payload+"\n\n")
		}
		if len(otherLines) > 0 {
			badLanguage = true
			break
		}
	}

	if badLanguage || !sawAnyEnvelope || hasNonTextPart || accumulatedText.Len() == 0 {
		return body
	}
	sanitized := SanitizeGeneratedTitle(accumulatedText.String(), maxRunes, workspaceHints...)
	if sanitized == "" {
		return body
	}

	finalParts := make([]any, 0, 2)
	if len(lastThought) > 0 {
		// Keep only thought parts (strip any trailing non-thought duplicated text).
		for _, rawPart := range lastThought {
			part, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			if thought, _ := part["thought"].(bool); thought {
				finalParts = append(finalParts, part)
			}
		}
	}
	finalParts = append(finalParts, map[string]any{"text": sanitized})

	if finishReason == "" {
		finishReason = "STOP"
	}
	candObj := map[string]any{
		"content": map[string]any{
			"role":  "model",
			"parts": finalParts,
		},
		"finishReason": finishReason,
	}
	if safetyRatings != nil {
		candObj["safetyRatings"] = safetyRatings
	}
	if groundingMetadata != nil {
		candObj["groundingMetadata"] = groundingMetadata
	}
	innerObj := map[string]any{
		"candidates": []any{candObj},
	}
	if modelVersion != "" {
		innerObj["modelVersion"] = modelVersion
	}
	if responseID != "" {
		innerObj["responseId"] = responseID
	}
	if createTime != "" {
		innerObj["createTime"] = createTime
	}
	if promptFeedback != nil {
		innerObj["promptFeedback"] = promptFeedback
	}
	if usageMetadata != nil {
		innerObj["usageMetadata"] = usageMetadata
	}

	var finalPayload any = innerObj
	if usedCloudCodeEnvelope {
		finalPayload = map[string]any{"response": innerObj}
	}
	mergedBytes, err := marshalJSONNoEscape(finalPayload)
	if err != nil {
		return body
	}

	var out bytes.Buffer
	for _, ev := range preservedThoughtEvents {
		out.WriteString(ev)
	}
	out.WriteString("data: ")
	out.Write(mergedBytes)
	out.WriteString("\n\n")
	if sawDone {
		out.WriteString("data: [DONE]\n\n")
	}
	return out.Bytes()
}

func gunzipTitleResponseBytes(raw []byte) ([]byte, bool) {
	gr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, false
	}
	defer gr.Close()
	out, err := io.ReadAll(io.LimitReader(gr, maxTitleResponseBufferBytes+1))
	if err != nil || len(out) > maxTitleResponseBufferBytes {
		return nil, false
	}
	return out, true
}

// titleSanitizingResponseWriter buffers 2xx responses (up to 128 KiB) for a
// title-generation request and sanitizes the generated title in Finish().
// Non-2xx statuses and oversized responses pass through untouched.
type titleSanitizingResponseWriter struct {
	w             http.ResponseWriter
	isStream      bool
	maxRunes      int
	header        http.Header
	status        int
	headerWritten bool
	passThrough   bool
	buf           bytes.Buffer
}

// NewTitleSanitizingResponseWriter wraps w so that 2xx title-generation
// responses are sanitized and clamped to maxRunes.
func NewTitleSanitizingResponseWriter(w http.ResponseWriter, isStream bool, maxRunes int) *titleSanitizingResponseWriter {
	if maxRunes <= 0 {
		maxRunes = MaxConversationTitleRunes
	}
	return &titleSanitizingResponseWriter{
		w:        w,
		isStream: isStream,
		maxRunes: maxRunes,
		header:   make(http.Header),
		status:   http.StatusOK,
	}
}

func (r *titleSanitizingResponseWriter) Header() http.Header {
	return r.header
}

func (r *titleSanitizingResponseWriter) WriteHeader(code int) {
	if r.headerWritten {
		return
	}
	r.status = code
	if code < 200 || code > 299 {
		r.passThrough = true
		r.commitHeaders(code, r.header, true, false)
		r.headerWritten = true
	}
}

func (r *titleSanitizingResponseWriter) commitHeaders(code int, hdr http.Header, keepContentEncoding bool, rewriteLength bool) {
	dst := r.w.Header()
	for k := range dst {
		delete(dst, k)
	}
	for k, vals := range hdr {
		lk := strings.ToLower(k)
		if !keepContentEncoding && lk == "content-encoding" {
			continue
		}
		if rewriteLength && lk == "content-length" {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		dst[k] = cp
	}
	r.w.WriteHeader(code)
}

func (r *titleSanitizingResponseWriter) Write(p []byte) (int, error) {
	if r.headerWritten {
		return r.w.Write(p)
	}
	if r.passThrough || r.status < 200 || r.status > 299 {
		r.passThrough = true
		r.commitHeaders(r.status, r.header, true, false)
		r.headerWritten = true
		return r.w.Write(p)
	}
	if r.buf.Len()+len(p) > maxTitleResponseBufferBytes {
		r.passThrough = true
		r.commitHeaders(r.status, r.header, true, false)
		r.headerWritten = true
		if r.buf.Len() > 0 {
			if _, err := r.w.Write(r.buf.Bytes()); err != nil {
				r.buf.Reset()
				return 0, err
			}
			r.buf.Reset()
		}
		return r.w.Write(p)
	}
	return r.buf.Write(p)
}

func (r *titleSanitizingResponseWriter) Flush() {
	if r.headerWritten || r.passThrough {
		if flusher, ok := r.w.(http.Flusher); ok {
			flusher.Flush()
		}
	}
}

func (r *titleSanitizingResponseWriter) Unwrap() http.ResponseWriter {
	return r.w
}

// Finish flushes the buffered response, sanitizing 2xx title-generation output
// when applicable.
func (r *titleSanitizingResponseWriter) Finish() {
	if r.headerWritten {
		return
	}
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if r.passThrough || r.status < 200 || r.status > 299 {
		r.commitHeaders(r.status, r.header, true, false)
		r.headerWritten = true
		if r.buf.Len() > 0 {
			_, _ = r.w.Write(r.buf.Bytes())
			r.buf.Reset()
		}
		return
	}
	raw := r.buf.Bytes()
	if len(raw) == 0 {
		r.commitHeaders(r.status, r.header, true, false)
		r.headerWritten = true
		return
	}
	ce := r.header.Get("Content-Encoding")
	wasGzip := strings.Contains(strings.ToLower(ce), "gzip")
	plain := raw
	if wasGzip {
		decompressed, ok := gunzipTitleResponseBytes(raw)
		if !ok {
			r.commitHeaders(r.status, r.header, true, false)
			r.headerWritten = true
			_, _ = r.w.Write(raw)
			return
		}
		plain = decompressed
	}
	ct := strings.ToLower(r.header.Get("Content-Type"))
	isSSE := r.isStream || strings.Contains(ct, "text/event-stream")
	var out []byte
	if isSSE {
		out = SanitizeGeminiTitleSSEBytes(plain, r.maxRunes)
	} else {
		out = SanitizeGeminiTitleResponseJSON(plain, r.maxRunes)
	}
	if bytes.Equal(out, plain) {
		// Nothing changed; emit original bytes and headers intact.
		r.commitHeaders(r.status, r.header, true, false)
		r.headerWritten = true
		_, _ = r.w.Write(raw)
		return
	}
	// Sanitized output is uncompressed plain UTF-8; update length for non-SSE.
	r.header.Set("Content-Length", strconv.Itoa(len(out)))
	r.commitHeaders(r.status, r.header, false, true)
	if isSSE {
		// Keep Content-Type text/event-stream if upstream left it empty.
		if r.w.Header().Get("Content-Type") == "" {
			r.w.Header().Set("Content-Type", "text/event-stream")
		}
	}
	r.headerWritten = true
	_, _ = r.w.Write(out)
	if flusher, ok := r.w.(http.Flusher); ok {
		flusher.Flush()
	}
}

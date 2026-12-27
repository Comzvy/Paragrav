package gateway

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agy/pkg/byok"
)

// sanitizeOpenAIMessages ensures messages arrays have valid string/array content
// and non-empty tool results before forwarding to OpenAI-compatible upstreams.
func sanitizeOpenAIMessages(req map[string]any) {
	if req == nil {
		return
	}
	msgs, ok := req["messages"].([]any)
	if !ok {
		return
	}
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok || m == nil {
			continue
		}
		role, _ := m["role"].(string)
		if role == "tool" {
			if c, has := m["content"]; !has || c == nil {
				m["content"] = "(no output)"
			} else if s, ok := c.(string); ok && s == "" {
				m["content"] = "(no output)"
			}
		} else if role == "user" {
			if c, has := m["content"]; !has || c == nil {
				m["content"] = " "
			}
		}
	}
}

func sanitizeAnthropicToolID(rawID string) string {
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" {
		return fmt.Sprintf("toolu_%d", time.Now().UnixMilli())
	}
	var sb strings.Builder
	sb.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if ok {
			sb.WriteByte(c)
		} else {
			sb.WriteByte('_')
		}
	}
	if sb.Len() == 0 {
		return "toolu_0"
	}
	return sb.String()
}

func extractOpenAITextContent(content any) string {
	if content == nil {
		return ""
	}
	if s, ok := content.(string); ok {
		return s
	}
	if arr, ok := content.([]any); ok {
		var sb strings.Builder
		for _, elem := range arr {
			switch v := elem.(type) {
			case string:
				sb.WriteString(v)
			case map[string]any:
				typ, _ := v["type"].(string)
				if typ == "" || typ == "text" {
					if t, ok := v["text"].(string); ok {
						sb.WriteString(t)
					}
				} else if t, ok := v["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	}
	return fmt.Sprint(content)
}

func convertOpenAIUserContentToAnthropicBlocks(content any) []any {
	blocks := make([]any, 0, 2)
	if content == nil {
		return append(blocks, map[string]any{"type": "text", "text": " "})
	}
	if s, ok := content.(string); ok {
		if s == "" {
			s = " "
		}
		return append(blocks, map[string]any{"type": "text", "text": s})
	}
	if arr, ok := content.([]any); ok {
		for _, item := range arr {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := part["type"].(string)
			if typ == "" {
				typ = "text"
			}
			switch typ {
			case "text":
				if txt, _ := part["text"].(string); txt != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": txt})
				}
			case "image_url":
				var imgURL string
				if obj, ok := part["image_url"].(map[string]any); ok {
					imgURL, _ = obj["url"].(string)
				} else if s, ok := part["image_url"].(string); ok {
					imgURL = s
				}
				if strings.HasPrefix(imgURL, "data:") {
					if commaIdx := strings.IndexByte(imgURL, ','); commaIdx > 5 {
						meta := imgURL[5:commaIdx]
						data := imgURL[commaIdx+1:]
						mediaType := meta
						if semiIdx := strings.IndexByte(meta, ';'); semiIdx >= 0 {
							mediaType = meta[:semiIdx]
						}
						mediaType = strings.TrimSpace(mediaType)
						if mediaType == "" {
							mediaType = "image/png"
						}
						blocks = append(blocks, map[string]any{
							"type": "image",
							"source": map[string]any{
								"type":       "base64",
								"media_type": mediaType,
								"data":       data,
							},
						})
					}
				} else if strings.HasPrefix(imgURL, "http://") || strings.HasPrefix(imgURL, "https://") {
					blocks = append(blocks, map[string]any{
						"type": "image",
						"source": map[string]any{
							"type": "url",
							"url":  imgURL,
						},
					})
				}
			}
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": " "})
	}
	return blocks
}

func appendOrMergeAnthropicMessage(messages *[]any, role string, newBlocks []any) {
	if len(newBlocks) == 0 {
		return
	}
	if len(*messages) > 0 {
		if last, ok := (*messages)[len(*messages)-1].(map[string]any); ok {
			if lastRole, _ := last["role"].(string); lastRole == role {
				existing, _ := last["content"].([]any)
				if role == "user" {
					// Anthropic requires tool_result blocks to precede text/other blocks in user messages.
					var toolResults, others []any
					for _, raw := range existing {
						if m, ok := raw.(map[string]any); ok && m["type"] == "tool_result" {
							toolResults = append(toolResults, m)
						} else {
							others = append(others, raw)
						}
					}
					for _, raw := range newBlocks {
						if m, ok := raw.(map[string]any); ok && m["type"] == "tool_result" {
							toolResults = append(toolResults, m)
						} else {
							others = append(others, raw)
						}
					}
					combined := make([]any, 0, len(toolResults)+len(others))
					combined = append(combined, toolResults...)
					combined = append(combined, others...)
					last["content"] = combined
				} else {
					last["content"] = append(existing, newBlocks...)
				}
				return
			}
		}
	}
	*messages = append(*messages, map[string]any{
		"role":    role,
		"content": newBlocks,
	})
}

// convertOpenAIToAnthropicRequest translates an OpenAI /v1/chat/completions payload
// into an Anthropic /v1/messages payload (matching Android AiModelManager parity).
func convertOpenAIToAnthropicRequest(openAIReq map[string]any, actualModelID string, profileJSON map[string]any) map[string]any {
	model := strings.TrimSpace(actualModelID)
	if model == "" {
		model, _ = openAIReq["model"].(string)
	}
	if model == "" {
		model = "claude-sonnet-4-20250514"
	}

	stream, _ := openAIReq["stream"].(bool)
	maxTokens := jsonInt(openAIReq["max_completion_tokens"])
	if maxTokens <= 0 {
		maxTokens = jsonInt(openAIReq["max_tokens"])
	}
	if maxTokens <= 0 && profileJSON != nil {
		if mArr, ok := profileJSON["models"].([]any); ok {
			for _, raw := range mArr {
				if m, ok := raw.(map[string]any); ok {
					if mid, _ := m["modelId"].(string); mid == model {
						maxTokens = jsonInt(m["maxOutputTokens"])
						break
					}
				}
			}
		}
	}
	if maxTokens <= 0 {
		maxTokens = 16384
	}

	out := map[string]any{
		"model":      model,
		"stream":     stream,
		"max_tokens": maxTokens,
	}

	var sysBuilder strings.Builder
	anthropicMsgs := make([]any, 0)
	if rawMsgs, ok := openAIReq["messages"].([]any); ok {
		for i, raw := range rawMsgs {
			msg, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			role, _ := msg["role"].(string)
			if role == "" {
				role = "user"
			}
			switch role {
			case "system", "developer":
				if txt := extractOpenAITextContent(msg["content"]); txt != "" {
					if sysBuilder.Len() > 0 {
						sysBuilder.WriteString("\n\n")
					}
					sysBuilder.WriteString(txt)
				}
			case "tool":
				tcID, _ := msg["tool_call_id"].(string)
				if tcID == "" {
					tcID = "call_0"
				}
				toolContent := extractOpenAITextContent(msg["content"])
				if toolContent == "" {
					toolContent = "(no output)"
				}
				block := map[string]any{
					"type":        "tool_result",
					"tool_use_id": sanitizeAnthropicToolID(tcID),
					"content":     toolContent,
				}
				appendOrMergeAnthropicMessage(&anthropicMsgs, "user", []any{block})
			case "assistant":
				blocks := make([]any, 0)
				if txt := extractOpenAITextContent(msg["content"]); txt != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": txt})
				}
				if toolCalls, ok := msg["tool_calls"].([]any); ok {
					for t, rawTC := range toolCalls {
						tc, ok := rawTC.(map[string]any)
						if !ok {
							continue
						}
						fn, ok := tc["function"].(map[string]any)
						if !ok {
							continue
						}
						fnName, _ := fn["name"].(string)
						fnName = strings.TrimSpace(fnName)
						if fnName == "" {
							continue
						}
						tcID, _ := tc["id"].(string)
						if tcID == "" {
							tcID = fmt.Sprintf("toolu_%d_%d", i, t)
						}
						var inputObj map[string]any
						if rawArgs, ok := fn["arguments"].(string); ok && strings.TrimSpace(rawArgs) != "" {
							_ = json.Unmarshal([]byte(rawArgs), &inputObj)
						}
						if inputObj == nil {
							inputObj = map[string]any{}
						}
						blocks = append(blocks, map[string]any{
							"type":  "tool_use",
							"id":    sanitizeAnthropicToolID(tcID),
							"name":  fnName,
							"input": inputObj,
						})
					}
				}
				appendOrMergeAnthropicMessage(&anthropicMsgs, "assistant", blocks)
			default:
				blocks := convertOpenAIUserContentToAnthropicBlocks(msg["content"])
				appendOrMergeAnthropicMessage(&anthropicMsgs, "user", blocks)
			}
		}
	}

	// Anthropic requires >= 1 message and the first message must have role="user".
	if len(anthropicMsgs) == 0 {
		anthropicMsgs = append(anthropicMsgs, map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "text", "text": "Hello"}},
		})
	} else if first, ok := anthropicMsgs[0].(map[string]any); ok && first["role"] != "user" {
		shifted := make([]any, 0, len(anthropicMsgs)+1)
		shifted = append(shifted, map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "text", "text": "Continue."}},
		})
		shifted = append(shifted, anthropicMsgs...)
		anthropicMsgs = shifted
	}

	if sysBuilder.Len() > 0 {
		out["system"] = sysBuilder.String()
	}
	out["messages"] = anthropicMsgs

	// Convert OpenAI tools -> Anthropic tools.
	if openAITools, ok := openAIReq["tools"].([]any); ok && len(openAITools) > 0 {
		anthTools := make([]any, 0, len(openAITools))
		for _, rawT := range openAITools {
			tObj, ok := rawT.(map[string]any)
			if !ok {
				continue
			}
			fn, ok := tObj["function"].(map[string]any)
			if !ok {
				continue
			}
			name, _ := fn["name"].(string)
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			at := map[string]any{"name": name}
			if desc, _ := fn["description"].(string); desc != "" {
				at["description"] = desc
			}
			if params, ok := fn["parameters"].(map[string]any); ok && params != nil {
				schema := cloneMap(params)
				if _, has := schema["type"]; !has {
					schema["type"] = "object"
				}
				if normalized, err := byok.NormalizeSchemaTypes(schema, 0); err == nil {
					at["input_schema"] = normalized
				} else {
					at["input_schema"] = schema
				}
			} else {
				at["input_schema"] = map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				}
			}
			anthTools = append(anthTools, at)
		}
		if len(anthTools) > 0 {
			out["tools"] = anthTools
			switch tc := openAIReq["tool_choice"].(type) {
			case string:
				switch strings.ToLower(strings.TrimSpace(tc)) {
				case "auto":
					out["tool_choice"] = map[string]any{"type": "auto"}
				case "required":
					out["tool_choice"] = map[string]any{"type": "any"}
				case "none":
					delete(out, "tools")
				}
			case map[string]any:
				if fn, ok := tc["function"].(map[string]any); ok {
					if fnName, _ := fn["name"].(string); strings.TrimSpace(fnName) != "" {
						out["tool_choice"] = map[string]any{"type": "tool", "name": strings.TrimSpace(fnName)}
					}
				}
			}
		}
	}

	if temp, ok := openAIReq["temperature"].(float64); ok {
		out["temperature"] = temp
	}
	if topP, ok := openAIReq["top_p"].(float64); ok {
		out["top_p"] = topP
	}
	rawEffort, _ := openAIReq["reasoning_effort"].(string)
	if strings.TrimSpace(rawEffort) == "" {
		if rObj, ok := openAIReq["reasoning"].(map[string]any); ok {
			rawEffort, _ = rObj["effort"].(string)
		}
	}
	normEffort := byok.NormalizeEffortValue(rawEffort)
	if normEffort != "" && normEffort != "none" {
		applyEffortToAnthropicRequest(out, normEffort)
	}
	return out
}

// convertAnthropicToOpenAIResponse converts a non-streaming Anthropic Messages
// response JSON into an OpenAI chat.completion JSON object.
func convertAnthropicToOpenAIResponse(anthResp map[string]any, fallbackModel string) map[string]any {
	msgID, _ := anthResp["id"].(string)
	if msgID == "" {
		msgID = fmt.Sprintf("chatcmpl-%d", time.Now().UnixMilli())
	}
	model, _ := anthResp["model"].(string)
	if model == "" {
		model = fallbackModel
	}

	var textBuf, reasoningBuf strings.Builder
	toolCalls := make([]any, 0)
	if contentArr, ok := anthResp["content"].([]any); ok {
		for i, rawBlock := range contentArr {
			block, ok := rawBlock.(map[string]any)
			if !ok {
				continue
			}
			switch block["type"] {
			case "text":
				if s, ok := block["text"].(string); ok {
					textBuf.WriteString(s)
				}
			case "thinking":
				if s, ok := block["thinking"].(string); ok {
					reasoningBuf.WriteString(s)
				}
			case "tool_use":
				argsJSON := "{}"
				if inp, ok := block["input"]; ok && inp != nil {
					if b, err := json.Marshal(inp); err == nil {
						argsJSON = string(b)
					}
				}
				tcID, _ := block["id"].(string)
				if tcID == "" {
					tcID = fmt.Sprintf("call_%d", i)
				}
				fnName, _ := block["name"].(string)
				toolCalls = append(toolCalls, map[string]any{
					"id":   tcID,
					"type": "function",
					"function": map[string]any{
						"name":      fnName,
						"arguments": argsJSON,
					},
				})
			}
		}
	}

	message := map[string]any{
		"role": "assistant",
	}
	if textBuf.Len() > 0 || len(toolCalls) == 0 {
		message["content"] = textBuf.String()
	} else {
		message["content"] = nil
	}
	if reasoningBuf.Len() > 0 {
		message["reasoning_content"] = reasoningBuf.String()
	}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}

	stopReason, _ := anthResp["stop_reason"].(string)
	finishReason := "stop"
	switch {
	case stopReason == "tool_use" || len(toolCalls) > 0:
		finishReason = "tool_calls"
	case stopReason == "max_tokens":
		finishReason = "length"
	}

	var inTok, outTok int
	if usage, ok := anthResp["usage"].(map[string]any); ok {
		inTok = jsonInt(usage["input_tokens"])
		outTok = jsonInt(usage["output_tokens"])
	}

	return map[string]any{
		"id":      msgID,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"message":       message,
				"finish_reason": finishReason,
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
			"total_tokens":      inTok + outTok,
		},
	}
}

func streamAnthropicSSEToOpenAI(w http.ResponseWriter, upstream io.Reader, fallbackModel string) {
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, hasFlusher := w.(http.Flusher)
	if hasFlusher {
		flusher.Flush()
	}

	msgID := fmt.Sprintf("chatcmpl-%d", time.Now().UnixMilli())
	modelName := fallbackModel
	created := time.Now().Unix()
	currentToolIdx := -1
	inputTokens := 0
	outputTokens := 0
	sentRole := false

	emitChunk := func(delta map[string]any, finishReason any, usage map[string]any) {
		chunk := map[string]any{
			"id":      msgID,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   modelName,
			"choices": []any{
				map[string]any{
					"index":         0,
					"delta":         delta,
					"finish_reason": finishReason,
				},
			},
		}
		if usage != nil {
			chunk["usage"] = usage
		}
		b, err := json.Marshal(chunk)
		if err != nil {
			return
		}
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(b)
		_, _ = w.Write([]byte("\n\n"))
		if hasFlusher {
			flusher.Flush()
		}
	}

	reader := bufio.NewReaderSize(upstream, 32*1024)
	for {
		line, err := readBoundedLine(reader, byok.MaxSSELineBytes)
		if err != nil && len(line) == 0 {
			break
		}
		trimmed := strings.TrimSpace(string(line))
		if strings.HasPrefix(trimmed, "data:") {
			dataStr := strings.TrimSpace(trimmed[5:])
			if dataStr != "" && dataStr != "[DONE]" {
				var ev map[string]any
				if json.Unmarshal([]byte(dataStr), &ev) == nil && ev != nil {
					switch ev["type"] {
					case "message_start":
						if msg, ok := ev["message"].(map[string]any); ok {
							if id, _ := msg["id"].(string); id != "" {
								msgID = id
							}
							if m, _ := msg["model"].(string); m != "" {
								modelName = m
							}
							if u, ok := msg["usage"].(map[string]any); ok {
								inputTokens = jsonInt(u["input_tokens"])
							}
						}
						if !sentRole {
							sentRole = true
							emitChunk(map[string]any{"role": "assistant", "content": ""}, nil, nil)
						}
					case "content_block_start":
						if blk, ok := ev["content_block"].(map[string]any); ok && blk["type"] == "tool_use" {
							currentToolIdx++
							tcID, _ := blk["id"].(string)
							if tcID == "" {
								tcID = fmt.Sprintf("call_%d", currentToolIdx)
							}
							fnName, _ := blk["name"].(string)
							delta := map[string]any{
								"tool_calls": []any{
									map[string]any{
										"index": currentToolIdx,
										"id":    tcID,
										"type":  "function",
										"function": map[string]any{
											"name":      fnName,
											"arguments": "",
										},
									},
								},
							}
							if !sentRole {
								sentRole = true
								delta["role"] = "assistant"
							}
							emitChunk(delta, nil, nil)
						}
					case "content_block_delta":
						if d, ok := ev["delta"].(map[string]any); ok {
							switch d["type"] {
							case "text_delta":
								if txt, _ := d["text"].(string); txt != "" {
									delta := map[string]any{"content": txt}
									if !sentRole {
										sentRole = true
										delta["role"] = "assistant"
									}
									emitChunk(delta, nil, nil)
								}
							case "thinking_delta":
								if th, _ := d["thinking"].(string); th != "" {
									delta := map[string]any{"reasoning_content": th}
									if !sentRole {
										sentRole = true
										delta["role"] = "assistant"
									}
									emitChunk(delta, nil, nil)
								}
							case "input_json_delta":
								if partial, _ := d["partial_json"].(string); partial != "" {
									idx := currentToolIdx
									if idx < 0 {
										idx = 0
									}
									delta := map[string]any{
										"tool_calls": []any{
											map[string]any{
												"index":    idx,
												"function": map[string]any{"arguments": partial},
											},
										},
									}
									emitChunk(delta, nil, nil)
								}
							}
						}
					case "message_delta":
						if u, ok := ev["usage"].(map[string]any); ok {
							if ot := jsonInt(u["output_tokens"]); ot > 0 {
								outputTokens = ot
							}
						}
						stopReason := "end_turn"
						if d, ok := ev["delta"].(map[string]any); ok {
							if sr, _ := d["stop_reason"].(string); sr != "" {
								stopReason = sr
							}
						}
						finishReason := "stop"
						if stopReason == "tool_use" || currentToolIdx >= 0 {
							finishReason = "tool_calls"
						} else if stopReason == "max_tokens" {
							finishReason = "length"
						}
						emitChunk(map[string]any{}, finishReason, map[string]any{
							"prompt_tokens":     inputTokens,
							"completion_tokens": outputTokens,
							"total_tokens":      inputTokens + outputTokens,
						})
					case "error":
						errMsg := "Anthropic stream error"
						if errObj, ok := ev["error"].(map[string]any); ok {
							if m, _ := errObj["message"].(string); m != "" {
								errMsg = m
							}
						}
						emitChunk(map[string]any{"content": fmt.Sprintf("\n\n[Anthropic Error: %s]", errMsg)}, "stop", nil)
					}
				}
			}
		}
		if err != nil {
			break
		}
	}

	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if hasFlusher {
		flusher.Flush()
	}
}

func writeAnthropicJSONAsOpenAISSE(w http.ResponseWriter, body []byte, fallbackModel string) {
	var anthResp map[string]any
	_ = json.Unmarshal(bytes.TrimSpace(body), &anthResp)
	oaiResp := convertAnthropicToOpenAIResponse(anthResp, fallbackModel)

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, hasFlusher := w.(http.Flusher)

	msgID, _ := oaiResp["id"].(string)
	created := jsonInt64(oaiResp["created"])
	model, _ := oaiResp["model"].(string)
	usage, _ := oaiResp["usage"].(map[string]any)

	if choices, ok := oaiResp["choices"].([]any); ok && len(choices) > 0 {
		if c0, ok := choices[0].(map[string]any); ok {
			finishReason, _ := c0["finish_reason"].(string)
			if finishReason == "" {
				finishReason = "stop"
			}
			if msg, ok := c0["message"].(map[string]any); ok {
				delta := map[string]any{"role": "assistant"}
				if c, ok := msg["content"].(string); ok {
					delta["content"] = c
				}
				if tcs, ok := msg["tool_calls"].([]any); ok && len(tcs) > 0 {
					for i, raw := range tcs {
						if m, ok := raw.(map[string]any); ok {
							m["index"] = i
						}
					}
					delta["tool_calls"] = tcs
				}
				writeSingleOpenAISSEChunk(w, msgID, created, model, delta, nil, nil)
				writeSingleOpenAISSEChunk(w, msgID, created, model, map[string]any{}, finishReason, usage)
			}
		}
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if hasFlusher {
		flusher.Flush()
	}
}

func writeSingleOpenAISSEChunk(w http.ResponseWriter, id string, created int64, model string, delta map[string]any, finishReason any, usage map[string]any) {
	chunk := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         delta,
				"finish_reason": finishReason,
			},
		},
	}
	if usage != nil {
		chunk["usage"] = usage
	}
	if b, err := json.Marshal(chunk); err == nil {
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(b)
		_, _ = w.Write([]byte("\n\n"))
	}
}

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	for {
		frag, isPrefix, err := r.ReadLine()
		if len(frag) > 0 {
			if maxBytes > 0 && len(buf)+len(frag) > maxBytes {
				remain := maxBytes - len(buf)
				if remain > 0 {
					buf = append(buf, frag[:remain]...)
				}
				// Drain remainder of overlong line cleanly.
				for isPrefix && err == nil {
					_, isPrefix, err = r.ReadLine()
				}
				return buf, err
			}
			buf = append(buf, frag...)
		}
		if !isPrefix || err != nil {
			return buf, err
		}
	}
}

func jsonInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return 0
}

func jsonInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	return 0
}

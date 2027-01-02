package byok

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

func clampResponsesEffort(effort string) string {
	norm := NormalizeEffortValue(effort)
	switch norm {
	case "", "none":
		return ""
	case "max":
		return "xhigh"
	default:
		return norm
	}
}

// GeminiToOpenAIResponsesRequest translates a Gemini GenerateContentRequest into an
// OpenAI Responses API (/v1/responses) request payload. Always sets stream=true and store=false
// as required by Sign in with ChatGPT plan-usage tokens.
func GeminiToOpenAIResponsesRequest(
	geminiReq map[string]any,
	modelID string,
	effort string,
	sessionKey string,
) (map[string]any, error) {
	req := geminiReq
	if req == nil {
		req = map[string]any{}
	}
	out := map[string]any{
		"model":  modelID,
		"stream": true,
		"store":  false,
	}

	if sysInst := firstMap(req["systemInstruction"], req["system_instruction"]); sysInst != nil {
		if parts, ok := sysInst["parts"].([]any); ok {
			sysText := appendUpdateStepsReminder(extractPartsText(parts), req)
			if strings.TrimSpace(sysText) != "" {
				out["instructions"] = sysText
			}
		}
	} else if sysText := appendUpdateStepsReminder("", req); strings.TrimSpace(sysText) != "" {
		out["instructions"] = strings.TrimSpace(sysText)
	}

	input := make([]any, 0)
	contents, _ := req["contents"].([]any)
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
		role := strings.ToLower(strings.TrimSpace(asString(turn["role"])))
		if role == "" {
			role = "user"
		}
		if role == "model" || role == "assistant" {
			var contentBlocks []any
			var pendingOutputs []any
			for _, rawPart := range parts {
				p, ok := rawPart.(map[string]any)
				if !ok || asBool(p["thought"], false) {
					continue
				}
				if txt, ok := p["text"].(string); ok && txt != "" {
					contentBlocks = append(contentBlocks, map[string]any{
						"type": "output_text",
						"text": txt,
					})
				}
				if fc := firstMap(p["functionCall"], p["function_call"]); fc != nil {
					if len(contentBlocks) > 0 {
						input = append(input, map[string]any{
							"type":    "message",
							"role":    "assistant",
							"content": contentBlocks,
						})
						contentBlocks = nil
					}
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
					argsStr := "{}"
					if b, err := marshalJSONNoEscape(argsObj); err == nil {
						argsStr = string(b)
					}
					input = append(input, map[string]any{
						"type":      "function_call",
						"call_id":   callID,
						"name":      name,
						"arguments": argsStr,
					})
					continue
				}
				if fr := firstMap(p["functionResponse"], p["function_response"]); fr != nil {
					name := strings.TrimSpace(asString(fr["name"]))
					callID := tracker.resolveResponseID(name, strings.TrimSpace(asString(fr["id"])))
					toolSeq++
					callID = sanitizeToolCallID(callID, "call_"+name, toolSeq)
					pendingOutputs = append(pendingOutputs, map[string]any{
						"type":    "function_call_output",
						"call_id": callID,
						"output":  stringifyToolResponse(fr["response"]),
					})
				}
			}
			if len(contentBlocks) > 0 {
				input = append(input, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": contentBlocks,
				})
			}
			input = append(input, pendingOutputs...)
			continue
		}

		var userBlocks []any
		var toolOutputs []any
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
				toolOutputs = append(toolOutputs, map[string]any{
					"type":    "function_call_output",
					"call_id": callID,
					"output":  stringifyToolResponse(fr["response"]),
				})
				continue
			}
			if inline := firstMap(p["inlineData"], p["inline_data"]); inline != nil {
				mime := firstNonEmptyMapString(inline, "mimeType", "mime_type")
				if mime == "" {
					mime = "image/png"
				}
				if data := asString(inline["data"]); data != "" {
					userBlocks = append(userBlocks, map[string]any{
						"type":      "input_image",
						"image_url": "data:" + mime + ";base64," + data,
					})
				}
				continue
			}
			if fileData := firstMap(p["fileData"], p["file_data"]); fileData != nil {
				uri := firstNonEmptyMapString(fileData, "fileUri", "file_uri")
				mime := firstNonEmptyMapString(fileData, "mimeType", "mime_type")
				if uri != "" {
					if (strings.HasPrefix(mime, "image/") || mime == "") &&
						(strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "data:")) {
						userBlocks = append(userBlocks, map[string]any{
							"type":      "input_image",
							"image_url": uri,
						})
					} else {
						note := "[Attached file: " + uri
						if mime != "" {
							note += " (" + mime + ")"
						}
						note += "]"
						userBlocks = append(userBlocks, map[string]any{"type": "input_text", "text": note})
					}
				}
				continue
			}
			if txt, ok := p["text"].(string); ok && txt != "" {
				userBlocks = append(userBlocks, map[string]any{
					"type": "input_text",
					"text": txt,
				})
			}
		}
		input = append(input, toolOutputs...)
		if len(userBlocks) > 0 {
			input = append(input, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": userBlocks,
			})
		}
	}
	out["input"] = input

	if rawTools, ok := req["tools"].([]any); ok {
		var tools []any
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
				toolObj := map[string]any{
					"type": "function",
					"name": fnName,
				}
				if desc := asString(fd["description"]); desc != "" {
					toolObj["description"] = desc
				}
				params := firstMap(fd["parameters"], firstMap(fd["parametersJsonSchema"], fd["parameters_json_schema"]))
				if params != nil {
					normParams, err := NormalizeSchemaTypes(params, 0)
					if err != nil {
						return nil, err
					}
					toolObj["parameters"] = normParams
				} else {
					toolObj["parameters"] = map[string]any{
						"type":       "object",
						"properties": map[string]any{},
					}
				}
				tools = append(tools, toolObj)
			}
		}
		if len(tools) > 0 {
			out["tools"] = tools
		}
	}

	if tc := geminiToOpenAIToolChoice(req); tc != nil {
		if m, ok := tc.(map[string]any); ok {
			if fn, ok := m["function"].(map[string]any); ok {
				if name := strings.TrimSpace(asString(fn["name"])); name != "" {
					out["tool_choice"] = map[string]any{"type": "function", "name": name}
				}
			}
		} else {
			out["tool_choice"] = tc
		}
	}

	if genCfg := firstMap(req["generationConfig"], req["generation_config"]); genCfg != nil {
		if maxOut, ok := asInt(genCfg["maxOutputTokens"]); ok && maxOut > 0 {
			out["max_output_tokens"] = maxOut
		} else if maxOut, ok := asInt(genCfg["max_output_tokens"]); ok && maxOut > 0 {
			out["max_output_tokens"] = maxOut
		}
		if !isOpenAIOSeriesReasoningModel(modelID) {
			if temp, ok := asFloat(genCfg["temperature"]); ok {
				out["temperature"] = temp
			}
			if topP, ok := asFloat(genCfg["topP"]); ok {
				out["top_p"] = topP
			} else if topP, ok := asFloat(genCfg["top_p"]); ok {
				out["top_p"] = topP
			}
		}
	}

	if eff := clampResponsesEffort(effort); eff != "" {
		out["reasoning"] = map[string]any{
			"effort":  eff,
			"summary": "auto",
		}
	}
	if sk := strings.TrimSpace(sessionKey); sk != "" {
		if len(sk) > 32 {
			sk = sk[:32]
		}
		out["prompt_cache_key"] = sk
	}
	return out, nil
}

type respPendingCall struct {
	callID  string
	name    string
	args    strings.Builder
	emitted bool
}

func extractResponsesUsage(respObj map[string]any) map[string]any {
	if respObj == nil {
		return nil
	}
	u, ok := respObj["usage"].(map[string]any)
	if !ok || u == nil {
		return nil
	}
	inTok, _ := asInt(u["input_tokens"])
	outTok, _ := asInt(u["output_tokens"])
	totalTok, _ := asInt(u["total_tokens"])
	if totalTok <= 0 {
		totalTok = inTok + outTok
	}
	out := map[string]any{
		"input_tokens":      inTok,
		"output_tokens":     outTok,
		"prompt_tokens":     inTok,
		"completion_tokens": outTok,
		"total_tokens":      totalTok,
	}
	if id, ok := u["input_tokens_details"].(map[string]any); ok && id != nil {
		if cached, ok := asInt(id["cached_tokens"]); ok && cached > 0 {
			out["input_tokens_details"] = map[string]any{"cached_tokens": cached}
			out["cached_content_tokens"] = cached
		}
	}
	if od, ok := u["output_tokens_details"].(map[string]any); ok && od != nil {
		if reason, ok := asInt(od["reasoning_tokens"]); ok && reason > 0 {
			out["output_tokens_details"] = map[string]any{"reasoning_tokens": reason}
		}
	}
	return out
}

// StreamOpenAIResponsesToGemini translates an OpenAI Responses API SSE stream into CloudCode frames.
func StreamOpenAIResponsesToGemini(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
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

	calls := make(map[string]*respPendingCall)
	var currentEvent string
	totalArgBytes := 0
	approxOutputChars := 0
	emittedUsage := false
	sawTerminator := false

	emitCall := func(key string, call *respPendingCall, finalArgs string) error {
		if call == nil || call.emitted {
			return nil
		}
		call.emitted = true
		rawArgs := finalArgs
		if strings.TrimSpace(rawArgs) == "" {
			rawArgs = call.args.String()
		}
		parsedObj, okParse := parseStrictJSONObject(rawArgs)
		var part map[string]any
		if !okParse {
			warn := fmt.Sprintf("[Skipped malformed tool call %q: invalid JSON arguments]", call.name)
			approxOutputChars += utf8.RuneCountInString(warn)
			part = map[string]any{"text": warn}
		} else {
			cid := call.callID
			if cid == "" {
				cid = key
			}
			part = map[string]any{
				"functionCall": map[string]any{
					"id":   cid,
					"name": call.name,
					"args": parsedObj,
				},
			}
		}
		return emit(map[string]any{
			"response": BuildCloudCodeResponseObject([]any{part}, "", nil),
		})
	}

	resolveCall := func(ev map[string]any) (string, *respPendingCall) {
		key := firstNonEmptyMapString(ev, "item_id", "id", "call_id")
		if key == "" {
			if idx, ok := asExactInt(ev["output_index"]); ok {
				key = fmt.Sprintf("idx_%d", idx)
			}
		}
		if key == "" {
			key = "call_0"
		}
		c := calls[key]
		if c == nil {
			if len(calls) >= maxPendingStreamToolCalls {
				return key, nil
			}
			c = &respPendingCall{callID: firstNonEmptyMapString(ev, "call_id", "item_id")}
			calls[key] = c
		}
		return key, c
	}

	err := readSSELines(upstream, maxLineBytes, func(line string) (bool, error) {
		if line == "" {
			currentEvent = ""
			return false, nil
		}
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(line[6:])
			return false, nil
		}
		if !strings.HasPrefix(line, "data:") {
			return false, nil
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			return false, nil
		}
		if data == "[DONE]" {
			sawTerminator = true
			return true, nil
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil || ev == nil {
			return false, nil
		}
		evType := firstNonEmptyMapString(ev, "type")
		if evType == "" {
			evType = currentEvent
		}

		switch evType {
		case "response.output_text.delta":
			if delta := asString(ev["delta"]); delta != "" {
				approxOutputChars += utf8.RuneCountInString(delta)
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject([]any{map[string]any{"text": delta}}, "", nil),
				}); err != nil {
					return false, err
				}
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if delta := asString(ev["delta"]); delta != "" {
				approxOutputChars += utf8.RuneCountInString(delta)
				if err := emit(map[string]any{
					"response": BuildCloudCodeResponseObject([]any{map[string]any{"text": delta, "thought": true}}, "", nil),
				}); err != nil {
					return false, err
				}
			}
		case "response.output_item.added":
			if item, ok := ev["item"].(map[string]any); ok && asString(item["type"]) == "function_call" {
				key := firstNonEmptyMapString(item, "id", "call_id")
				if key == "" {
					if idx, ok := asExactInt(ev["output_index"]); ok {
						key = fmt.Sprintf("idx_%d", idx)
					} else {
						key = "call_0"
					}
				}
				c := calls[key]
				if c == nil && len(calls) < maxPendingStreamToolCalls {
					c = &respPendingCall{}
					calls[key] = c
				}
				if c != nil {
					if cid := firstNonEmptyMapString(item, "call_id", "id"); cid != "" {
						c.callID = cid
					}
					if name := strings.TrimSpace(asString(item["name"])); name != "" {
						c.name = name
					}
				}
			}
		case "response.function_call_arguments.delta":
			delta := asString(ev["delta"])
			if delta == "" {
				return false, nil
			}
			_, c := resolveCall(ev)
			if c == nil {
				return false, fmt.Errorf("SSE stream exceeded maximum pending tool calls (%d)", maxPendingStreamToolCalls)
			}
			totalArgBytes += len(delta)
			if totalArgBytes > maxStreamToolArgsBytes {
				return false, fmt.Errorf("Responses SSE tool arguments exceeded %d bytes", maxStreamToolArgsBytes)
			}
			approxOutputChars += utf8.RuneCountInString(delta)
			c.args.WriteString(delta)
		case "response.function_call_arguments.done":
			key, c := resolveCall(ev)
			if c != nil {
				if name := strings.TrimSpace(asString(ev["name"])); name != "" && c.name == "" {
					c.name = name
				}
				if cid := strings.TrimSpace(asString(ev["call_id"])); cid != "" && c.callID == "" {
					c.callID = cid
				}
				if c.name != "" {
					if err := emitCall(key, c, asString(ev["arguments"])); err != nil {
						return false, err
					}
				}
			}
		case "response.output_item.done":
			if item, ok := ev["item"].(map[string]any); ok && asString(item["type"]) == "function_call" {
				key := firstNonEmptyMapString(item, "id", "call_id")
				if key == "" {
					if idx, ok := asExactInt(ev["output_index"]); ok {
						key = fmt.Sprintf("idx_%d", idx)
					} else {
						key = "call_0"
					}
				}
				c := calls[key]
				if c == nil && len(calls) < maxPendingStreamToolCalls {
					c = &respPendingCall{}
					calls[key] = c
				}
				if c != nil {
					if cid := firstNonEmptyMapString(item, "call_id", "id"); cid != "" {
						c.callID = cid
					}
					if name := strings.TrimSpace(asString(item["name"])); name != "" {
						c.name = name
					}
					if c.name != "" {
						if err := emitCall(key, c, asString(item["arguments"])); err != nil {
							return false, err
						}
					}
				}
			}
		case "response.completed", "response.incomplete":
			sawTerminator = true
			respObj, _ := ev["response"].(map[string]any)
			usage := extractResponsesUsage(respObj)
			if usage != nil && hasPositiveUsage(usage) {
				emittedUsage = true
			} else if approxPromptTokens > 0 {
				estOut := 0
				if approxOutputChars > 0 {
					estOut = (approxOutputChars + 3) / 4
					if estOut < 1 {
						estOut = 1
					}
				}
				usage = map[string]any{
					"prompt_tokens":     approxPromptTokens,
					"completion_tokens": estOut,
					"total_tokens":      approxPromptTokens + estOut,
				}
				emittedUsage = true
			}
			finish := "STOP"
			if evType == "response.incomplete" {
				finish = "MAX_TOKENS"
			}
			if err := emit(map[string]any{
				"response": BuildCloudCodeResponseObject([]any{}, finish, usage),
			}); err != nil {
				return false, err
			}
			return true, nil
		case "response.failed":
			respObj, _ := ev["response"].(map[string]any)
			msg := ExtractProviderJSONError(respObj)
			if msg == "" {
				msg = "OpenAI Responses stream failed"
			}
			return false, errors.New(msg)
		case "error":
			msg := ExtractProviderJSONError(ev)
			if msg == "" {
				msg = firstNonEmptyMapString(ev, "message")
			}
			if msg == "" {
				msg = "OpenAI Responses stream error"
			}
			return false, errors.New(msg)
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if !sawTerminator {
		return errors.New("OpenAI Responses SSE stream ended without response.completed")
	}
	if !emittedUsage && approxPromptTokens > 0 {
		estOut := 0
		if approxOutputChars > 0 {
			estOut = (approxOutputChars + 3) / 4
			if estOut < 1 {
				estOut = 1
			}
		}
		return emit(map[string]any{
			"response": map[string]any{
				"usageMetadata": OpenAIUsageToGemini(map[string]any{
					"prompt_tokens":     approxPromptTokens,
					"completion_tokens": estOut,
					"total_tokens":      approxPromptTokens + estOut,
				}),
			},
		})
	}
	return nil
}

// CollectOpenAIResponsesToGemini consumes a Responses SSE stream into one CloudCode JSON envelope.
func CollectOpenAIResponsesToGemini(upstream io.Reader, opts StreamOptions) (map[string]any, error) {
	parts := make([]any, 0)
	finish := "STOP"
	var usageMeta map[string]any
	err := StreamOpenAIResponsesToGemini(upstream, func(event map[string]any) error {
		resp, _ := event["response"].(map[string]any)
		if resp == nil {
			return nil
		}
		if um, ok := resp["usageMetadata"].(map[string]any); ok && um != nil {
			usageMeta = um
		}
		if cands, ok := resp["candidates"].([]any); ok && len(cands) > 0 {
			cand, _ := cands[0].(map[string]any)
			if cand != nil {
				if fr := asString(cand["finishReason"]); fr != "" {
					finish = fr
				}
				if content, ok := cand["content"].(map[string]any); ok && content != nil {
					if cp, ok := content["parts"].([]any); ok {
						for _, raw := range cp {
							p, ok := raw.(map[string]any)
							if !ok {
								continue
							}
							if txt, ok := p["text"].(string); ok {
								isThought := asBool(p["thought"], false)
								if len(parts) > 0 {
									if prev, ok := parts[len(parts)-1].(map[string]any); ok {
										if prevTxt, ok := prev["text"].(string); ok && asBool(prev["thought"], false) == isThought {
											prev["text"] = prevTxt + txt
											continue
										}
									}
								}
							}
							parts = append(parts, p)
						}
					}
				}
			}
		}
		return nil
	}, opts)
	if err != nil {
		return nil, err
	}
	respObj := BuildCloudCodeResponseObject(parts, finish, nil)
	if usageMeta != nil {
		respObj["usageMetadata"] = usageMeta
	}
	return map[string]any{"response": respObj}, nil
}
